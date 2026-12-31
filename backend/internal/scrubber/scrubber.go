// Package scrubber checks replica metadata and contents and repairs damaged copies.
package scrubber

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
	"sync"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/storage"
)

const bufferSize = 256 << 10

type Scrubber struct {
	build   domain.DriverBuilder
	tempDir string
}

var _ domain.Scrubber = (*Scrubber)(nil)

// New uses the storage factory by default. The builder is injectable for
// deployments that share clients between jobs.
func New(build domain.DriverBuilder) *Scrubber {
	if build == nil {
		build = storage.NewDriver
	}
	return &Scrubber{build: build}
}

// WithTempDir configures the directory used to stage healed replicas during verification.
func (s *Scrubber) WithTempDir(dir string) *Scrubber {
	s.tempDir = strings.TrimSpace(dir)
	return s
}

// Use the high 53 bits for a stable sample independent of worker scheduling
// and input order. Re-running the same rate checks the same replica IDs.
func sampled(id string, rate float64) bool {
	if rate == 1 {
		return true
	}
	hash := blake3.Sum256([]byte(id))
	return float64(binary.BigEndian.Uint64(hash[:])>>11) < rate*(1<<53)
}

// TotalReplicas counts endpoint-eligible rows before sampling. Updates retain
// input order and contain only the rows submitted to the worker pool.
func (s *Scrubber) RunScrub(ctx context.Context, opts domain.ScrubOptions, targets []domain.ScrubReplicaTarget, endpoints map[string]domain.StorageEndpoint) (*domain.ScrubResult, error) {
	if opts.JobType != domain.ScrubJobLightMetadata && opts.JobType != domain.ScrubJobDeepBlake3 {
		return nil, fmt.Errorf("%w: invalid scrub job type", domain.ErrBadRequest)
	}
	if opts.SampleRate == 0 {
		opts.SampleRate = 1
	}
	if opts.SampleRate < 0 || opts.SampleRate > 1 || math.IsNaN(opts.SampleRate) {
		return nil, fmt.Errorf("%w: invalid scrub sample rate", domain.ErrBadRequest)
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}
	result := &domain.ScrubResult{}
	var selected []int
	drivers := make(map[string]func() (domain.StorageDriver, error))
	for i, t := range targets {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if opts.EndpointID != nil && t.EndpointID != *opts.EndpointID {
			continue
		}
		result.TotalReplicas++
		if !sampled(t.ReplicaID, opts.SampleRate) {
			continue
		}
		selected = append(selected, i)
		if drivers[t.EndpointID] == nil {
			ep, ok := endpoints[t.EndpointID]
			drivers[t.EndpointID] = sync.OnceValues(func() (domain.StorageDriver, error) {
				if !ok {
					return nil, errors.New("storage endpoint not found")
				}
				return s.build(ep)
			})
		}
	}
	updates := make([]domain.ScrubUpdate, len(selected))
	jobs := make(chan int)
	var wg sync.WaitGroup
	deep := opts.JobType == domain.ScrubJobDeepBlake3
	for range min(opts.Concurrency, len(selected)) {
		wg.Go(func() {
			var buf []byte
			if deep {
				buf = make([]byte, bufferSize)
			}
			for i := range jobs {
				target := targets[selected[i]]
				d, err := drivers[target.EndpointID]()
				if err != nil {
					updates[i] = failed(target.ReplicaID, err)
					continue
				}
				updates[i] = check(ctx, d, target, buf)
			}
		})
	}
	sent := 0
dispatch:
	for i := range selected {
		select {
		case <-ctx.Done():
			break dispatch
		case jobs <- i:
			sent++
		}
	}
	close(jobs)
	wg.Wait()
	result.Updates = updates[:sent]
	result.CheckedReplicas = sent
	for _, u := range result.Updates {
		switch u.Status {
		case domain.ReplicaStatusHealthy:
			result.HealthyCount++
		case domain.ReplicaStatusFailed:
			result.FailedCount++
		default:
			result.AnomalyCount++
		}
	}
	return result, ctx.Err()
}

func failed(id string, err error) domain.ScrubUpdate {
	return domain.ScrubUpdate{ReplicaID: id, Status: domain.ReplicaStatusFailed, ErrMessage: err.Error()}
}

func missing(err error) bool {
	return errors.Is(err, domain.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}

func check(ctx context.Context, d domain.StorageDriver, t domain.ScrubReplicaTarget, buf []byte) domain.ScrubUpdate {
	u := domain.ScrubUpdate{ReplicaID: t.ReplicaID, Status: domain.ReplicaStatusHealthy}
	info, err := d.Stat(ctx, t.StorageRelPath)
	switch {
	case missing(err) || (err == nil && !info.Exists):
		u.Status = domain.ReplicaStatusMissing
		return u
	case err != nil:
		return failed(t.ReplicaID, err)
	}
	u.ActualSize = &info.Size
	if info.Size != t.ExpectedSize {
		u.Status = domain.ReplicaStatusSizeMismatch
		return u
	}
	if buf == nil {
		return u
	}
	n, sum, err := readAndHash(ctx, d, t.StorageRelPath, nil, t.ExpectedSize, buf)
	switch {
	case missing(err):
		u.Status = domain.ReplicaStatusMissing
		u.ActualSize = nil
	case err != nil && !(errors.Is(err, io.ErrUnexpectedEOF) && n != t.ExpectedSize):
		return failed(t.ReplicaID, err)
	default:
		u.ActualSize = &n
		u.DeepCheck = true
		if n != t.ExpectedSize {
			u.Status = domain.ReplicaStatusSizeMismatch
		} else if !strings.EqualFold(sum, t.ExpectedBlake3) {
			u.Status = domain.ReplicaStatusHashCorrupted
		}
	}
	return u
}

// Hide WriterTo so even *os.File reads go through the worker's reusable buffer
// and check cancellation between chunks.
type chunkReader struct {
	ctx context.Context
	src io.Reader
}

func (r chunkReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

func readAndHash(ctx context.Context, d domain.StorageDriver, name string, stage io.Writer, expected int64, buf []byte) (int64, string, error) {
	src, err := d.Open(ctx, name)
	if err != nil {
		return 0, "", err
	}
	h := blake3.New()
	var dst io.Writer = h
	var input io.Reader = chunkReader{ctx, src}
	if stage != nil {
		dst = io.MultiWriter(stage, h)
		// One extra byte detects excess data without filling temporary storage
		// if a provider serves an unexpectedly large or endless response.
		if expected < math.MaxInt64 {
			input = io.LimitReader(input, expected+1)
		}
	}
	n, err := io.CopyBuffer(dst, input, buf)
	if err = errors.Join(err, src.Close()); err != nil {
		return n, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}
