package repo

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"luminavault/backend/internal/domain"
)

var validLtreeLabel = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func TestNormalizeAndBuildTreePath(t *testing.T) {
	norm, err := NormalizeDisplayPath(`/2026川西\九寨沟/日照金山/`)
	if err != nil {
		t.Fatal(err)
	}
	if norm != "2026川西/九寨沟/日照金山" {
		t.Fatalf("unexpected display path: %q", norm)
	}
	tp := BuildTreePath(norm)
	labels := strings.Split(tp, ".")
	if len(labels) != 4 || labels[0] != "root" {
		t.Fatalf("unexpected tree path: %q", tp)
	}
	for _, lbl := range labels {
		if !validLtreeLabel.MatchString(lbl) {
			t.Fatalf("ltree label contains non-ASCII characters: %q", lbl)
		}
	}
	if tp != BuildTreePath(norm) {
		t.Fatal("tree path must be deterministic")
	}
	if _, err := NormalizeDisplayPath("../secret/path"); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
	if got := ParentDisplayPath(norm); got != "2026川西/九寨沟" {
		t.Fatalf("parent display path mismatch: %q", got)
	}
	if got := BaseName(norm); got != "日照金山" {
		t.Fatalf("base name mismatch: %q", got)
	}
}

func TestBuildFolderTreeRollup(t *testing.T) {
	rootID := "f1"
	childID := "f2"
	grandID := "f3"
	folders := []domain.Folder{
		{ID: rootID, Name: "2026川西", DisplayPath: "2026川西", TreePath: "root.f_a"},
		{ID: childID, ParentID: &rootID, Name: "理塘", DisplayPath: "2026川西/理塘", TreePath: "root.f_a.f_b"},
		{ID: grandID, ParentID: &childID, Name: "格聂", DisplayPath: "2026川西/理塘/格聂", TreePath: "root.f_a.f_b.f_c"},
	}
	tree := BuildFolderTree(folders, map[string]int{rootID: 2, childID: 3, grandID: 5})
	if len(tree) != 1 || tree[0].AssetCount != 10 {
		t.Fatalf("expected rolled-up root count 10, got %+v", tree)
	}
	if len(tree[0].Children) != 1 || tree[0].Children[0].AssetCount != 8 {
		t.Fatalf("expected child count 8, got %+v", tree[0].Children)
	}
}

func TestPublicAssetProjectionStripsSecrets(t *testing.T) {
	lat := 30.1234
	lon := 100.5678
	now := time.Now()
	a := domain.Asset{
		ID:               "11111111-1111-1111-1111-111111111111",
		MediaType:        domain.MediaTypeLivePhoto,
		OriginalFilename: "IMG_0001.HEIC",
		Width:            4032,
		Height:           3024,
		FileSize:         12345,
		CapturedAt:       &now,
		GPSLat:           &lat,
		GPSLon:           &lon,
		ExifRaw:          map[string]any{"SerialNumber": "SECRET-999", "LensSerialNumber": "LENS-888"},
	}
	pub := PublicShareAssetProjection(a, "tok123", false, true, nil)
	raw, err := json.Marshal(pub)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, forbidden := range []string{"gps_lat", "gps_lon", "exif_raw", "SECRET-999", "LENS-888"} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("public projection leaked %q: %s", forbidden, s)
		}
	}
	if pub.LiveVideoURL == nil || !strings.Contains(*pub.LiveVideoURL, "component=LIVE_VIDEO") {
		t.Fatalf("expected live video url, got %v", pub.LiveVideoURL)
	}
	if pub.DownloadURL == nil || !strings.Contains(*pub.DownloadURL, "download=true") {
		t.Fatalf("expected download url, got %v", pub.DownloadURL)
	}
}

func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("DATABASE_URL_TEST not set")
	}
	ctx := context.Background()
	pool, err := OpenPool(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := RunMigrations(ctx, pool, "../../../contracts/schema.sql"); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(ctx, pool, BootstrapOptions{
		AdminUsername:    "admin",
		AdminPassword:    "test-pass-123",
		LocalStorageRoot: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	store := NewStore(pool)
	f, err := store.EnsureFolderPath(ctx, "2026川西/九寨沟")
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := store.RenameFolder(ctx, f.ID, "黄龙")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.DisplayPath != "2026川西/黄龙" {
		t.Fatalf("unexpected renamed display path: %s", renamed.DisplayPath)
	}
	_ = store.DeleteFolder(ctx, *f.ParentID)
}
