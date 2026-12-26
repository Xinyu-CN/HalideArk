package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
)

func localEndpoint(t *testing.T, id string) domain.StorageEndpoint {
	t.Helper()
	return domain.StorageEndpoint{ID: id, DriverType: domain.EndpointLocal, Config: map[string]any{"root": t.TempDir()}}
}

func digest(data string) string {
	return fmt.Sprintf("%x", blake3.Sum256([]byte(data)))
}

type report struct {
	task   domain.ReplicationTask
	status domain.ReplicaStatus
	size   *int64
	msg    string
}

func collect(t *testing.T, reports chan<- report) domain.ReplicationCallback {
	return func(ctx context.Context, task domain.ReplicationTask, status domain.ReplicaStatus, size *int64, msg string) error {
		if ctx.Err() != nil {
			t.Error("callback cannot persist result with canceled context")
		}
		reports <- report{task, status, size, msg}
		return nil
	}
}

func TestAsyncReplication(t *testing.T) {
	src := localEndpoint(t, "source")
	source := testDriver(t, src.DriverType, src.Config)
	payload := strings.Repeat("motion", 100000)
	putString(t, source, "source.mov", payload)
	putString(t, source, "empty", "")
	reports := make(chan report, 8)
	m := NewAsyncReplicationManager(nil, collect(t, reports), 2, 8)
	m.Start(t.Context())
	m.Start(t.Context())
	expected := map[string]domain.ReplicaStatus{
		"a": domain.ReplicaStatusHealthy, "b": domain.ReplicaStatusHealthy,
		"bad": domain.ReplicaStatusHashCorrupted, "short": domain.ReplicaStatusSizeMismatch,
		"long": domain.ReplicaStatusSizeMismatch, "missing": domain.ReplicaStatusFailed,
		"empty": domain.ReplicaStatusHealthy,
	}
	for id := range expected {
		dst := localEndpoint(t, id)
		task := domain.ReplicationTask{
			AssetID: "asset", ComponentType: domain.ComponentLiveVideo, SourceEndpoint: src, SourceRelPath: "source.mov",
			TargetEndpoint: dst, TargetRelPath: "川西/copy.mov", ExpectedBlake3: digest(payload),
			ExpectedSize: int64(len(payload)), ContentType: "video/quicktime",
		}
		switch id {
		case "bad":
			task.ExpectedBlake3 = digest("other")
			putString(t, testDriver(t, dst.DriverType, dst.Config), task.TargetRelPath, "previous")
		case "short":
			task.ExpectedSize++
		case "long":
			task.ExpectedSize--
		case "missing":
			task.SourceRelPath = "absent"
		case "empty":
			task.SourceRelPath = "empty"
			task.ExpectedSize = 0
			task.ExpectedBlake3 = digest("")
		}
		if err := m.Enqueue(task); err != nil {
			t.Fatal(err)
		}
	}
	m.Stop()
	m.Stop()
	close(reports)
	for result := range reports {
		task := result.task
		id := task.TargetEndpoint.ID
		if result.status != expected[id] {
			t.Fatalf("%s: %s, %s", id, result.status, result.msg)
		}
		delete(expected, id)
		d := testDriver(t, task.TargetEndpoint.DriverType, task.TargetEndpoint.Config)
		if result.status == domain.ReplicaStatusHealthy {
			if result.size == nil || *result.size != task.ExpectedSize || result.msg != "" {
				t.Errorf("invalid healthy result %+v", result)
			}
			want := payload
			if id == "empty" {
				want = ""
			}
			r, err := d.Open(t.Context(), task.TargetRelPath)
			expectRead(t, r, err, want)
		} else {
			if result.msg == "" {
				t.Errorf("failure without message for %s", id)
			}
			if id == "bad" {
				r, err := d.Open(t.Context(), task.TargetRelPath)
				expectRead(t, r, err, "previous")
			}
		}
	}
	if len(expected) != 0 {
		t.Fatalf("missing callbacks %v", expected)
	}
	if err := m.Enqueue(domain.ReplicationTask{}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("enqueue after stop: %v", err)
	}
}

type blockingSource struct {
	domain.StorageDriver
	started chan struct{}
}

func (d blockingSource) Open(ctx context.Context, _ string) (io.ReadCloser, error) {
	close(d.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestBoundedQueueCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	reports := make(chan report, 2)
	build := func(ep domain.StorageEndpoint) (domain.StorageDriver, error) {
		return blockingSource{started: started}, nil
	}
	m := NewAsyncReplicationManager(build, collect(t, reports), 1, 1)
	task := domain.ReplicationTask{}
	if err := m.Enqueue(task); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("enqueue before start: %v", err)
	}
	m.Start(ctx)
	if err := m.Enqueue(task); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	if err := m.Enqueue(task); err != nil {
		t.Fatal(err)
	}
	if err := m.Enqueue(task); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("full queue: %v", err)
	}
	cancel()
	m.Stop()
	if len(reports) != 2 {
		t.Fatalf("reported %d tasks", len(reports))
	}
	for range 2 {
		if result := <-reports; result.status != domain.ReplicaStatusFailed || result.msg != context.Canceled.Error() {
			t.Errorf("canceled report %+v", result)
		}
	}
}
