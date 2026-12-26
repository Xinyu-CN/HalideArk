package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"luminavault/backend/internal/domain"
)

func TestRelativePathResolver(t *testing.T) {
	ctx := t.Context()
	d := testDriver(t, domain.EndpointLocal, map[string]any{"root": t.TempDir()})
	resolver := RelativePathResolver{}
	hash := "A8F3BC" + strings.Repeat("1", 58)
	known := map[string]string{}
	lookup := func(ctx context.Context, name string) (string, bool, error) {
		val, ok := known[name]
		return val, ok, nil
	}
	check := func(want string, reuse bool) {
		t.Helper()
		got, reused, err := resolver.ResolvePath(ctx, d, `2026川西\DCIM//./100MEDIA/DSC04821.JPG`, hash, lookup)
		if err != nil || got != want || reused != reuse {
			t.Fatalf("resolved %q, reused %v: %v", got, reused, err)
		}
	}
	check(photoPath, false)
	putString(t, d, photoPath, "previous")
	collision := "2026川西/DCIM/100MEDIA/DSC04821_a8f3.JPG"
	check(collision, false)
	putString(t, d, collision, "different")
	known[collision] = strings.Repeat("a", 64)
	check("2026川西/DCIM/100MEDIA/DSC04821_a8f3bc.JPG", false)
	known[collision] = hash
	check(collision, true)
	known[photoPath] = strings.ToLower(hash)
	check(photoPath, true)
	if _, _, err := resolver.ResolvePath(ctx, d, "../escaped", hash, lookup); err == nil {
		t.Fatal("accepted traversal")
	}
	fail := func(context.Context, string) (string, bool, error) { return "", false, domain.ErrForbidden }
	if _, _, err := resolver.ResolvePath(ctx, d, photoPath, hash, fail); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("lookup failure: %v", err)
	}
}

func TestLivePhotoPair(t *testing.T) {
	const photo, motion = "DCIM/IMG_1024.HEIC", "DCIM/IMG_1024.MOV"
	for _, occupied := range []string{photo, motion} {
		t.Run(occupied, func(t *testing.T) {
			d := testDriver(t, domain.EndpointLocal, map[string]any{"root": t.TempDir()})
			check := func(suffix string) {
				t.Helper()
				a, b, err := (RelativePathResolver{}).ResolvePairPath(t.Context(), d, photo, "a8f3cc44", motion, "abcd1234", nil)
				base := "DCIM/IMG_1024" + suffix
				if err != nil || a != base+".HEIC" || b != base+".MOV" {
					t.Fatalf("pair %q, %q: %v", a, b, err)
				}
			}
			check("")
			putString(t, d, occupied, "old")
			check("_a8f3")
			putString(t, d, "DCIM/IMG_1024_a8f3.MOV", "other")
			check("_a8f3cc")
		})
	}
}
