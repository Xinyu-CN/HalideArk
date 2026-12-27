package service

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/storage"
	"luminavault/backend/internal/teststore"
)

func TestUploadSessionValidation(t *testing.T) {
	s := NewUploadService(Dependencies{Config: &config.Config{UploadTmpDir: t.TempDir()}})
	ctx := t.Context()
	for _, test := range []struct {
		hash string
		size int64
	}{
		{"ff", 1}, {strings.Repeat("g", 64), 1}, {strings.Repeat("a", 64), 0}, {strings.Repeat("a", 64), math.MaxInt64},
	} {
		_, _, err := s.InitUploadSession(ctx, InitUploadSessionInput{Filename: "clip.MOV", Blake3: test.hash, TotalSize: test.size})
		if !errors.Is(err, domain.ErrBadRequest) {
			t.Fatalf("invalid session input %+v produced %v", test, err)
		}
	}
	for size, want := range map[int]int{0: 8 << 20, 1: 64 << 10, 128 << 20: 64 << 20} {
		in := InitUploadSessionInput{Filename: "clip.MOV", Blake3: fmt.Sprintf("%064x", size), TotalSize: int64(want) * 2, ChunkSize: size}
		status, _, err := s.InitUploadSession(ctx, in)
		if err != nil || status.ChunkSize != want || status.TotalChunks != 2 {
			t.Fatalf("chunk size %d: %+v, %v", size, status, err)
		}
		store := s.sessions.(*memUploadSessionStore)
		store.mu.Lock()
		store.sessions[status.SessionID].ExpiresAt = time.Now().Add(-time.Minute)
		store.mu.Unlock()
		expired, err := s.GetUploadSession(ctx, status.SessionID)
		if err != nil || expired.Status != "EXPIRED" {
			t.Fatalf("expired session: %+v, %v", expired, err)
		}
		fresh, resumed, err := s.InitUploadSession(ctx, in)
		if err != nil || resumed || fresh.SessionID == status.SessionID {
			t.Fatalf("resumed expired session: %+v, %v", fresh, err)
		}
	}
}

func TestUploadSessionRetryAndReconciliation(t *testing.T) {
	ctx := t.Context()
	s := NewUploadService(Dependencies{Config: &config.Config{UploadTmpDir: t.TempDir()}, Store: teststore.New(t, t.TempDir()), DriverBuilder: storage.NewDriver})
	data := bytes.Repeat([]byte("x"), minChunkSize+13)
	in := InitUploadSessionInput{Filename: "clip.MOV", Blake3: fmt.Sprintf("%x", blake3.Sum256(data)), TotalSize: int64(len(data)), ChunkSize: minChunkSize}
	var wg sync.WaitGroup
	var created atomic.Int32
	var ids [8]string
	for i := range ids {
		wg.Go(func() {
			sess, resumed, err := s.InitUploadSession(ctx, in)
			if err != nil {
				t.Error(err)
				return
			}
			if !resumed {
				created.Add(1)
			}
			ids[i] = sess.SessionID
		})
	}
	wg.Wait()
	id := ids[0]
	if created.Load() != 1 || id == "" || len(slices.Compact(ids[:])) != 1 {
		t.Fatal("competing initializations did not converge on one session")
	}
	put := func(n int, b []byte) error {
		_, err := s.PutUploadSessionPart(ctx, id, n, bytes.NewReader(b))
		return err
	}
	for _, n := range []int{-1, 2} {
		if err := put(n, data); !errors.Is(err, domain.ErrBadRequest) {
			t.Fatalf("part %d: %v", n, err)
		}
	}
	for range 4 {
		wg.Go(func() {
			if err := put(0, data[:minChunkSize]); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, n := range []int{minChunkSize - 1, minChunkSize + 1} {
		if err := put(0, data[:n]); !errors.Is(err, domain.ErrPayloadInvalid) {
			t.Fatalf("part length %d: %v", n, err)
		}
	}
	if err := put(1, data[minChunkSize+1:]); !errors.Is(err, domain.ErrPayloadInvalid) {
		t.Fatalf("short final part: %v", err)
	}
	dir := s.sessionStagingDir(id)
	if got, err := os.ReadFile(partBinPath(dir, 0)); err != nil || !bytes.Equal(got, data[:minChunkSize]) {
		t.Fatal("bad retry damaged an accepted part")
	}
	// Simulate an unrecorded rename and a lost file between requests.
	if err := os.WriteFile(partBinPath(dir, 1), data[minChunkSize:], 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(partBinPath(dir, 0)); err != nil {
		t.Fatal(err)
	}
	resumed, ok, err := s.InitUploadSession(ctx, in)
	if err != nil || !ok || !slices.Equal(resumed.UploadedChunks, []int{1}) {
		t.Fatalf("reconciliation failed: %+v, %v", resumed, err)
	}
	if err := put(0, make([]byte, minChunkSize)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteUploadSession(ctx, id); !errors.Is(err, domain.ErrPayloadInvalid) {
		t.Fatalf("corrupt assembly: %v", err)
	}
	if err := put(0, data[:minChunkSize]); err != nil {
		t.Fatal(err)
	}
	asset, err := s.CompleteUploadSession(ctx, id)
	if err != nil || asset.PrimaryBlake3 != in.Blake3 {
		t.Fatalf("completion retry: %+v, %v", asset, err)
	}
	again, err := s.CompleteUploadSession(ctx, id)
	if err != nil || again.ID != asset.ID {
		t.Fatalf("repeated completion: %+v, %v", again, err)
	}
	if err := put(1, data[minChunkSize:]); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("late part: %v", err)
	}
}
