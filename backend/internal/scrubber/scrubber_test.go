package scrubber

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/storage"
)

func local(t *testing.T, id string, priority int) domain.StorageEndpoint {
	t.Helper()
	return domain.StorageEndpoint{ID: id, DriverType: domain.EndpointLocal, ReadPriority: priority, Config: map[string]any{"root_path": t.TempDir()}}
}

func save(t *testing.T, ep domain.StorageEndpoint, name, data string) {
	t.Helper()
	d, err := storage.NewDriver(ep)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Put(t.Context(), name, strings.NewReader(data), int64(len(data)), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
}

func hash(data string) string {
	return fmt.Sprintf("%x", blake3.Sum256([]byte(data)))
}

func TestLightAndDeepScrub(t *testing.T) {
	const original = "0123456789"
	ep := local(t, "archive", 1)
	save(t, ep, "original.jpg", original)
	save(t, ep, "short.jpg", "012")
	save(t, ep, "replaced.jpg", "XXXXXXXXXX")
	var targets []domain.ScrubReplicaTarget
	for _, name := range []string{"original", "missing", "short", "replaced", "offline"} {
		targets = append(targets, domain.ScrubReplicaTarget{ReplicaID: name, EndpointID: ep.ID, StorageRelPath: name + ".jpg", ExpectedBlake3: hash(original), ExpectedSize: 10})
	}
	targets[4].EndpointID = "unknown"
	for _, job := range []domain.ScrubJobType{domain.ScrubJobLightMetadata, domain.ScrubJobDeepBlake3} {
		t.Run(string(job), func(t *testing.T) {
			res, err := New(nil).RunScrub(t.Context(), domain.ScrubOptions{JobType: job, SampleRate: 1}, targets, map[string]domain.StorageEndpoint{ep.ID: ep})
			if err != nil {
				t.Fatal(err)
			}
			deep := job == domain.ScrubJobDeepBlake3
			want := []domain.ReplicaStatus{domain.ReplicaStatusHealthy, domain.ReplicaStatusMissing, domain.ReplicaStatusSizeMismatch, domain.ReplicaStatusHealthy, domain.ReplicaStatusFailed}
			anomalies := 2
			if deep {
				want[3] = domain.ReplicaStatusHashCorrupted
				anomalies++
			}
			if res.TotalReplicas != 5 || res.CheckedReplicas != 5 || res.FailedCount != 1 || res.AnomalyCount != anomalies || res.HealthyCount != 4-anomalies || len(res.Updates) != 5 {
				t.Fatalf("summary %+v", res)
			}
			for i, u := range res.Updates {
				if u.ReplicaID != targets[i].ReplicaID || u.Status != want[i] || u.DeepCheck != (deep && (i == 0 || i == 3)) {
					t.Errorf("update %d %+v", i, u)
				}
				size := []int64{10, -1, 3, 10, -1}[i]
				if size < 0 && u.ActualSize != nil || size >= 0 && (u.ActualSize == nil || *u.ActualSize != size) {
					t.Errorf("incorrect actual size for %s", u.ReplicaID)
				}
			}
		})
	}
}

type generatedDriver struct {
	domain.StorageDriver
	size, actual int64
	first        *byte
	reads, opens int
}

func (d *generatedDriver) Stat(context.Context, string) (*domain.StorageObjectInfo, error) {
	return &domain.StorageObjectInfo{Exists: true, Size: d.size}, nil
}

func (d *generatedDriver) Open(context.Context, string) (io.ReadCloser, error) {
	d.opens++
	return &generatedReader{driver: d, left: d.actual}, nil
}

type generatedReader struct {
	driver *generatedDriver
	left   int64
}

func (r *generatedReader) Read(p []byte) (int, error) {
	d := r.driver
	if len(p) != 256<<10 {
		return 0, fmt.Errorf("read buffer has %d bytes", len(p))
	}
	if d.first == nil {
		d.first = &p[0]
	} else if d.first != &p[0] {
		return 0, errors.New("read buffer was not reused")
	}
	if r.left == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.left)
	clear(p[:n])
	r.left -= n
	d.reads++
	return int(n), nil
}
func (*generatedReader) WriteTo(io.Writer) (int64, error) {
	return 0, errors.New("WriterTo bypassed the bounded buffer")
}
func (*generatedReader) Close() error { return nil }

func TestDeepScrubReusesFixedBuffer(t *testing.T) {
	const size = 12 << 20
	d := &generatedDriver{size: size, actual: size}
	h := blake3.New()
	var zeros [4096]byte
	for range size / len(zeros) {
		h.Write(zeros[:])
	}
	build := func(domain.StorageEndpoint) (domain.StorageDriver, error) { return d, nil }
	s := New(build)
	target := domain.ScrubReplicaTarget{ExpectedSize: size, ExpectedBlake3: fmt.Sprintf("%x", h.Sum(nil)), EndpointID: "cloud"}
	endpoints := map[string]domain.StorageEndpoint{"cloud": {}}
	opts := domain.ScrubOptions{JobType: domain.ScrubJobDeepBlake3, Concurrency: 1}
	res, err := s.RunScrub(t.Context(), opts, []domain.ScrubReplicaTarget{target, target}, endpoints)
	if err != nil || res.HealthyCount != 2 || d.reads != 96 || d.opens != 2 {
		t.Fatalf("reads %d, opens %d, result %+v: %v", d.reads, d.opens, res, err)
	}
	// A provider can report the original length on HEAD and serve a truncated GET.
	d.first = nil
	d.actual = size - 123
	res, err = s.RunScrub(t.Context(), opts, []domain.ScrubReplicaTarget{target}, endpoints)
	if err != nil || res.Updates[0].Status != domain.ReplicaStatusSizeMismatch || *res.Updates[0].ActualSize != d.actual {
		t.Fatalf("short read %+v: %v", res, err)
	}
}

func TestEndpointSamplingAndValidation(t *testing.T) {
	ep := local(t, "selected", 0)
	save(t, ep, "file", "x")
	var targets []domain.ScrubReplicaTarget
	for i := range 100 {
		for _, id := range []string{ep.ID, "ignored"} {
			targets = append(targets, domain.ScrubReplicaTarget{EndpointID: id, ReplicaID: fmt.Sprintf("%s-%d", id, i), StorageRelPath: "file", ExpectedSize: 1})
		}
	}
	s := New(nil)
	endpoints := map[string]domain.StorageEndpoint{ep.ID: ep}
	opts := domain.ScrubOptions{JobType: domain.ScrubJobLightMetadata, EndpointID: &ep.ID, SampleRate: .5}
	first, err := s.RunScrub(t.Context(), opts, targets, endpoints)
	if err != nil || first.TotalReplicas != 100 || first.CheckedReplicas == 0 || first.CheckedReplicas >= 100 || first.HealthyCount != first.CheckedReplicas {
		t.Fatalf("sample %+v: %v", first, err)
	}
	opts.Concurrency = 1
	second, err := s.RunScrub(t.Context(), opts, targets, endpoints)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Errorf("sample changed: %v", err)
	}
	for _, bad := range []domain.ScrubOptions{{JobType: domain.ScrubJobHeal}, {JobType: opts.JobType, SampleRate: 1.1}, {JobType: opts.JobType, SampleRate: -1}} {
		if _, err := s.RunScrub(t.Context(), bad, targets, endpoints); !errors.Is(err, domain.ErrBadRequest) {
			t.Errorf("accepted %+v: %v", bad, err)
		}
	}
}

type blockingDriver struct {
	domain.StorageDriver
	started chan struct{}
}

func (d blockingDriver) Stat(ctx context.Context, _ string) (*domain.StorageObjectInfo, error) {
	d.started <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestScrubWorkerLimitAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 20)
	var builds atomic.Int32
	s := New(func(domain.StorageEndpoint) (domain.StorageDriver, error) {
		builds.Add(1)
		return blockingDriver{started: started}, nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := s.RunScrub(ctx, domain.ScrubOptions{JobType: domain.ScrubJobLightMetadata}, make([]domain.ScrubReplicaTarget, 20), map[string]domain.StorageEndpoint{"": {}})
		done <- err
	}()
	for range 4 {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("workers did not start")
		}
	}
	if builds.Load() != 1 || len(started) != 0 {
		t.Fatalf("builds %d, extra workers %d", builds.Load(), len(started))
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("scrub canceled: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled scrub did not stop")
	}
}

func TestHealMissingAndCorrupted(t *testing.T) {
	const original = "surviving photo bytes"
	dst := local(t, "target", 0)
	bad := local(t, "silently-replaced", 1)
	good := local(t, "healthy", 2)
	other := local(t, "lower-priority", 3)
	save(t, bad, "bad", strings.Repeat("x", len(original)))
	save(t, good, "good", original)
	save(t, other, "backup", original)
	save(t, dst, "broken.jpg", strings.Repeat("!", len(original)))
	var targets []domain.HealTarget
	for _, name := range []string{"missing.jpg", "broken.jpg"} {
		targets = append(targets, domain.HealTarget{
			ReplicaID: name, TargetEndpoint: dst, TargetRelPath: name,
			ExpectedBlake3: hash(original), ExpectedSize: int64(len(original)), ContentType: "image/jpeg",
			Candidates: []domain.HealCandidate{
				{Endpoint: other, StorageRelPath: "backup"},
				{Endpoint: good, StorageRelPath: "good"},
				{Endpoint: bad, StorageRelPath: "bad"},
			},
		})
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	res, err := New(nil).HealReplicas(t.Context(), targets)
	if err != nil || res.TotalTargets != 2 || res.HealedCount != 2 || res.FailedCount != 0 || len(res.Updates) != 2 {
		t.Fatalf("heal %+v: %v", res, err)
	}
	for i, u := range res.Updates {
		if !u.Healed || u.NewStatus != domain.ReplicaStatusHealthy || u.SourceID != good.ID || u.ActualSize == nil || *u.ActualSize != int64(len(original)) || u.ReplicaID != targets[i].ReplicaID {
			t.Errorf("heal update %+v", u)
		}
		b, err := os.ReadFile(filepath.Join(dst.Config["root_path"].(string), u.ReplicaID))
		if err != nil || string(b) != original {
			t.Errorf("recovered bytes %q: %v", b, err)
		}
		if targets[i].Candidates[0].Endpoint.ID != other.ID {
			t.Error("candidate order mutated")
		}
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatalf("leftover staged files %v: %v", files, err)
	}
}

func TestHealRejectsEveryBadSource(t *testing.T) {
	dst, src := local(t, "target", 0), local(t, "source", 1)
	save(t, dst, "old", "preserve")
	save(t, src, "corrupt", "xxxxx")
	save(t, src, "truncated", "x")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	target := domain.HealTarget{
		ReplicaID: "broken", TargetEndpoint: dst, TargetRelPath: "old", ExpectedBlake3: hash("photo"), ExpectedSize: 5,
		Candidates: []domain.HealCandidate{
			{Endpoint: src, StorageRelPath: "absent"},
			{Endpoint: src, StorageRelPath: "truncated"},
			{Endpoint: src, StorageRelPath: "corrupt", ExpectedBlake3: hash("xxxxx"), ExpectedSize: 5},
		},
	}
	res, err := New(nil).HealReplicas(t.Context(), []domain.HealTarget{target})
	if err != nil || res.FailedCount != 1 || res.Updates[0].Healed || res.Updates[0].ErrMessage == "" {
		t.Fatalf("bad source %+v: %v", res, err)
	}
	b, err := os.ReadFile(filepath.Join(dst.Config["root_path"].(string), "old"))
	if err != nil || string(b) != "preserve" {
		t.Fatalf("target overwritten %q: %v", b, err)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatalf("leftover staged files %v: %v", files, err)
	}
}

// Simulate a provider that acknowledged an upload but retained only a prefix.
type shortDestination struct {
	domain.StorageDriver
}

func (d shortDestination) Put(ctx context.Context, name string, r io.Reader, size int64, contentType string) error {
	return d.StorageDriver.Put(ctx, name, io.LimitReader(r, size-1), size-1, contentType)
}

func TestHealChecksDestinationSize(t *testing.T) {
	src, dst := local(t, "source", 1), local(t, "target", 2)
	save(t, src, "photo", "original")
	s := New(func(ep domain.StorageEndpoint) (domain.StorageDriver, error) {
		d, err := storage.NewDriver(ep)
		if ep.ID == dst.ID {
			return shortDestination{d}, err
		}
		return d, err
	})
	target := domain.HealTarget{
		ReplicaID: "missing", TargetEndpoint: dst, TargetRelPath: "photo", ExpectedSize: 8, ExpectedBlake3: hash("original"),
		Candidates: []domain.HealCandidate{{Endpoint: src, StorageRelPath: "photo"}},
	}
	res, err := s.HealReplicas(t.Context(), []domain.HealTarget{target})
	if err != nil || res.FailedCount != 1 || res.HealedCount != 0 {
		t.Fatalf("heal result %+v: %v", res, err)
	}
	u := res.Updates[0]
	if u.Healed || u.NewStatus != domain.ReplicaStatusSizeMismatch || u.ActualSize == nil || *u.ActualSize != 7 {
		t.Fatalf("short destination %+v", u)
	}
}
