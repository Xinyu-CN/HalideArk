package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"luminavault/backend/internal/domain"
)

const photoPath = "2026川西/DCIM/100MEDIA/DSC04821.JPG"

func testDriver(t *testing.T, typ domain.EndpointType, config map[string]any) domain.StorageDriver {
	t.Helper()
	driver, err := NewDriver(domain.StorageEndpoint{DriverType: typ, Config: config})
	if err != nil || driver.Type() != typ {
		t.Fatalf("build %s driver: %v", typ, err)
	}
	return driver
}

func putString(t *testing.T, driver domain.StorageDriver, name, data string) {
	t.Helper()
	if err := driver.Put(t.Context(), name, strings.NewReader(data), int64(len(data)), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
}

func expectRead(t *testing.T, r io.ReadCloser, err error, expected string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err := errors.Join(err, r.Close()); err != nil || string(b) != expected {
		t.Fatalf("read %q, expected %q: %v", b, expected, err)
	}
}

func TestLocalDriver(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	d := testDriver(t, domain.EndpointLocal, map[string]any{"root_path": root})
	if err := d.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	putString(t, d, photoPath, "0123456789")
	if b, err := os.ReadFile(filepath.Join(root, photoPath)); err != nil || string(b) != "0123456789" {
		t.Fatalf("stored %q: %v", b, err)
	}
	info, err := d.Stat(ctx, photoPath)
	if err != nil || !info.Exists || info.Size != 10 || info.Path != photoPath || info.ModTime.IsZero() {
		t.Fatalf("stat %+v: %v", info, err)
	}
	for _, tc := range []struct {
		start, end int64
		want       string
	}{
		{0, 0, "0"}, {1, 4, "1234"}, {9, 9, "9"}, {6, -1, "6789"}, {3, -3, "3456789"},
	} {
		r, size, err := d.OpenRange(ctx, photoPath, tc.start, tc.end)
		expectRead(t, r, err, tc.want)
		if size != 10 {
			t.Fatalf("total size %d", size)
		}
	}
	for _, pair := range [][2]int64{{-1, 1}, {2, 1}, {10, -1}, {0, 10}} {
		if _, _, err := d.OpenRange(ctx, photoPath, pair[0], pair[1]); err == nil {
			t.Errorf("accepted invalid range %v", pair)
		}
	}
	f, size, err := d.(domain.ReadSeekDriver).OpenReadSeeker(ctx, photoPath)
	if _, ok := f.(*os.File); !ok || err != nil || size != 10 {
		t.Fatalf("file %T, size %d: %v", f, size, err)
	}
	if _, err := f.Seek(-2, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	expectRead(t, f, nil, "89")
	if url, ok, err := d.PresignGet(ctx, photoPath, 0); err != nil || ok || url != "" {
		t.Error("unexpected local redirect")
	}
	if url, ok := d.PublicURL(photoPath); ok || url != "" {
		t.Error("unexpected local public URL")
	}
	if err := d.Delete(ctx, photoPath); err != nil {
		t.Fatal(err)
	}
	if info, err := d.Stat(ctx, photoPath); err != nil || info.Exists {
		t.Fatalf("stat after deletion %+v: %v", info, err)
	}
}

func TestLocalIsolationAndAtomicFailure(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	d := testDriver(t, domain.EndpointLocal, map[string]any{"root": root})
	ctx := t.Context()
	if err := os.Symlink(other, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", ".", "..", "../file", "a/../../file", `a\..\..\file`, "/file", `C:\file`, "a\x00b", "out/file"} {
		if err := d.Put(ctx, name, strings.NewReader("X"), 1, ""); err == nil {
			t.Errorf("accepted path %q", name)
		}
		if _, err := d.Open(ctx, name); err == nil {
			t.Errorf("opened path %q", name)
		}
	}
	if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected outside files %+v: %v", entries, err)
	}
	putString(t, d, "dir/photo", "original")
	if err := d.Put(ctx, "dir/photo", strings.NewReader("short"), 30, ""); err == nil {
		t.Fatal("accepted short stream")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := d.Put(canceled, "dir/photo", strings.NewReader("new"), 3, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	r, err := d.Open(ctx, "dir/photo")
	expectRead(t, r, err, "original")
	if entries, err := os.ReadDir(filepath.Join(root, "dir")); err != nil || len(entries) != 1 {
		t.Fatalf("staging files %+v: %v", entries, err)
	}
	unmounted := testDriver(t, domain.EndpointLocal, map[string]any{"root_path": filepath.Join(root, "missing")})
	if err := unmounted.Ping(ctx); err == nil {
		t.Error("ping passed on a missing mount")
	}
}

func TestInvalidEndpoint(t *testing.T) {
	for _, ep := range []domain.StorageEndpoint{
		{}, {DriverType: domain.EndpointLocal}, {DriverType: domain.EndpointS3},
		{DriverType: domain.EndpointAList, Config: map[string]any{"base_url": "file:///tmp"}},
		{DriverType: domain.EndpointAList, Config: map[string]any{"base_url": "https://example.org", "mode": "unknown"}},
	} {
		if d, err := NewDriver(ep); err == nil || d != nil {
			t.Errorf("accepted invalid endpoint %s", ep.DriverType)
		}
	}
}
