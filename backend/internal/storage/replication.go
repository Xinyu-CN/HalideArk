package storage

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
)

var (
	ErrQueueFull  = errors.New("replication queue is full")
	ErrNotRunning = errors.New("replication manager is not running")
)

type AsyncReplicationManager struct {
	build       domain.DriverBuilder
	callback    domain.ReplicationCallback
	concurrency int
	queue       chan domain.ReplicationTask

	mu        sync.Mutex
	ctx       context.Context
	stopped   bool
	stopWatch func() bool
	workers   sync.WaitGroup
}

var _ domain.ReplicationManager = (*AsyncReplicationManager)(nil)

// NewAsyncReplicationManager uses NewDriver if build is nil. Start the manager
// before submitting tasks. A full queue returns ErrQueueFull immediately.
func NewAsyncReplicationManager(build domain.DriverBuilder, callback domain.ReplicationCallback, concurrency, queueSize int) *AsyncReplicationManager {
	if build == nil {
		build = NewDriver
	}
	if concurrency <= 0 {
		concurrency = 4
	}
	if queueSize <= 0 {
		queueSize = 128
	}
	return &AsyncReplicationManager{
		build: build, callback: callback, concurrency: concurrency,
		queue: make(chan domain.ReplicationTask, queueSize),
	}
}

func (m *AsyncReplicationManager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx != nil || m.stopped {
		return
	}
	m.ctx = ctx
	m.stopWatch = context.AfterFunc(ctx, m.closeQueue)
	for range m.concurrency {
		m.workers.Go(func() {
			for task := range m.queue {
				m.run(ctx, task)
			}
		})
	}
}

func (m *AsyncReplicationManager) Enqueue(task domain.ReplicationTask) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.stopped {
		return ErrNotRunning
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	select {
	case m.queue <- task:
		return nil
	default:
		return ErrQueueFull
	}
}

func (m *AsyncReplicationManager) closeQueue() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stopped {
		m.stopped = true
		if m.stopWatch != nil {
			m.stopWatch()
		}
		close(m.queue)
	}
}

// Stop drains accepted work. Canceling the Start context instead interrupts
// transfers and reports pending tasks as failed. Both paths are terminal.
func (m *AsyncReplicationManager) Stop() {
	m.closeQueue()
	m.workers.Wait()
}

func (m *AsyncReplicationManager) run(ctx context.Context, task domain.ReplicationTask) {
	size, err := m.replicate(ctx, task)
	status := domain.ReplicaStatusHealthy
	msg := ""
	if err != nil {
		msg = err.Error()
		switch {
		case errors.Is(err, errSize):
			status = domain.ReplicaStatusSizeMismatch
		case errors.Is(err, errHash):
			status = domain.ReplicaStatusHashCorrupted
		default:
			status = domain.ReplicaStatusFailed
		}
	}
	if m.callback != nil {
		// Let persistence record a cancellation even if the transfer timed out.
		report, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := m.callback(report, task, status, size, msg); err != nil {
			slog.ErrorContext(report, "replication callback failed", "asset_id", task.AssetID, "endpoint_id", task.TargetEndpoint.ID, "error", err)
		}
	}
}

func (m *AsyncReplicationManager) replicate(ctx context.Context, task domain.ReplicationTask) (*int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if task.ExpectedSize < 0 {
		return nil, errors.New("invalid expected replica size")
	}
	source, err := m.build(task.SourceEndpoint)
	if err != nil {
		return nil, err
	}
	target, err := m.build(task.TargetEndpoint)
	if err != nil {
		return nil, err
	}
	input, err := source.Open(ctx, task.SourceRelPath)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	stream := &verifiedReader{
		src: contextReader{ctx, input}, h: blake3.New(),
		size: task.ExpectedSize, expected: task.ExpectedBlake3,
	}
	// HTTP transports may never read an empty request body.
	if task.ExpectedSize == 0 {
		if _, err := stream.Read(make([]byte, 1)); err != io.EOF {
			return &stream.n, err
		}
	}
	err = target.Put(ctx, task.TargetRelPath, stream, task.ExpectedSize, task.ContentType)
	if stream.failure != nil {
		return &stream.n, stream.failure
	}
	if err != nil {
		return nil, err
	}
	if !stream.verified {
		return &stream.n, errSize
	}
	return &stream.n, nil
}

var (
	errSize = errors.New("replica size mismatch")
	errHash = errors.New("replica BLAKE3 mismatch")
)

// Hold back the last read until both EOF and the digest are confirmed. This
// also protects targets that commit as soon as Content-Length bytes arrive.
type verifiedReader struct {
	src      io.Reader
	h        *blake3.Hasher
	expected string
	size, n  int64
	failure  error
	verified bool
}

func (r *verifiedReader) Read(p []byte) (int, error) {
	if r.failure != nil {
		return 0, r.failure
	}
	if r.verified {
		return 0, io.EOF
	}
	n, err := r.src.Read(p)
	r.n += int64(n)
	_, _ = r.h.Write(p[:n])
	if err == nil && r.n < r.size {
		return n, nil
	}
	if err == nil && r.n == r.size {
		var extra [1]byte
		var more int
		more, err = io.ReadFull(r.src, extra[:])
		r.n += int64(more)
	}
	switch {
	case err != nil && err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF):
		r.failure = err
	case r.n != r.size:
		r.failure = errSize
	case err != io.EOF:
		r.failure = io.ErrUnexpectedEOF
	case !strings.EqualFold(r.expected, hex.EncodeToString(r.h.Sum(nil))):
		r.failure = errHash
	default:
		r.verified = true
		return n, io.EOF
	}
	return 0, r.failure
}
