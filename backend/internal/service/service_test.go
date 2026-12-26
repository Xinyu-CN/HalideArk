package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
)

func TestFlattenCameraRelPath(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		flatten bool
		want    string
	}{
		{"flatten dcim and 100media", "2026川西/DCIM/100MEDIA/DSC04821.JPG", true, "2026川西/DSC04821.JPG"},
		{"preserve when false", "2026川西/DCIM/100MEDIA/DSC04821.JPG", false, "2026川西/DCIM/100MEDIA/DSC04821.JPG"},
		{"flatten apple root", "DCIM/100APPLE/IMG_1234.HEIC", true, "IMG_1234.HEIC"},
		{"flatten sony video shells", "2026川西/PRIVATE/M4ROOT/CLIP/C0001.MP4", true, "2026川西/C0001.MP4"},
		{"flatten regex camera dir", "Trip/102FUJI/DSCF0001.RAF", true, "Trip/DSCF0001.RAF"},
		{"keep normal subfolder", "2026川西/理塘/格聂/IMG_0001.JPG", true, "2026川西/理塘/格聂/IMG_0001.JPG"},
		{"windows separators and traversal", `2026川西\..\DCIM\100CANON\IMG.JPG`, true, "2026川西/IMG.JPG"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FlattenCameraRelPath(tc.in, tc.flatten); got != tc.want {
				t.Fatalf("FlattenCameraRelPath(%q, %v) = %q, want %q", tc.in, tc.flatten, got, tc.want)
			}
		})
	}
}

type fakeReadSeekCloser struct {
	*bytes.Reader
}

func (fakeReadSeekCloser) Close() error { return nil }

type fakeStorageDriver struct {
	epType     domain.EndpointType
	data       map[string][]byte
	presignURL string
}

func (d *fakeStorageDriver) Type() domain.EndpointType { return d.epType }
func (d *fakeStorageDriver) Put(_ context.Context, rel string, r io.Reader, _ int64, _ string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.data[rel] = b
	return nil
}
func (d *fakeStorageDriver) Open(_ context.Context, rel string) (io.ReadCloser, error) {
	b, ok := d.data[rel]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (d *fakeStorageDriver) OpenRange(_ context.Context, rel string, start, end int64) (io.ReadCloser, int64, error) {
	b, ok := d.data[rel]
	if !ok {
		return nil, 0, domain.ErrNotFound
	}
	if end < 0 || end >= int64(len(b)) {
		end = int64(len(b)) - 1
	}
	return io.NopCloser(bytes.NewReader(b[start : end+1])), int64(len(b)), nil
}
func (d *fakeStorageDriver) Stat(_ context.Context, rel string) (*domain.StorageObjectInfo, error) {
	b, ok := d.data[rel]
	if !ok {
		return &domain.StorageObjectInfo{Path: rel, Exists: false}, nil
	}
	return &domain.StorageObjectInfo{Path: rel, Size: int64(len(b)), Exists: true}, nil
}
func (d *fakeStorageDriver) Delete(_ context.Context, rel string) error {
	delete(d.data, rel)
	return nil
}
func (d *fakeStorageDriver) PresignGet(_ context.Context, _ string, _ time.Duration) (string, bool, error) {
	if d.presignURL != "" {
		return d.presignURL, true, nil
	}
	return "", false, nil
}
func (d *fakeStorageDriver) PublicURL(string) (string, bool) { return "", false }
func (d *fakeStorageDriver) Ping(context.Context) error      { return nil }
func (d *fakeStorageDriver) OpenReadSeeker(_ context.Context, rel string) (io.ReadSeekCloser, int64, error) {
	b, ok := d.data[rel]
	if !ok {
		return nil, 0, domain.ErrNotFound
	}
	return fakeReadSeekCloser{bytes.NewReader(b)}, int64(len(b)), nil
}

type fakeMediaProcessor struct {
	renderCalls atomic.Int32
}

func (f *fakeMediaProcessor) InspectPhoto(context.Context, []byte, string) (*domain.PhotoMetadata, error) {
	return &domain.PhotoMetadata{Width: 100, Height: 100, MimeType: "image/jpeg"}, nil
}
func (f *fakeMediaProcessor) InspectVideo(context.Context, string) (*domain.VideoMetadata, error) {
	return &domain.VideoMetadata{Width: 100, Height: 100, DurationMS: 2000, VideoCodec: "h264", FPS: 30, MimeType: "video/mp4"}, nil
}
func (f *fakeMediaProcessor) ExtractVideoPoster(context.Context, string) ([]byte, int, int, error) {
	return []byte("RIFF\x00\x00\x00\x00WEBP"), 100, 100, nil
}
func (f *fakeMediaProcessor) GenerateDerivatives(context.Context, []byte, domain.DerivativeOptions) (*domain.DerivativeResult, error) {
	return &domain.DerivativeResult{ThumbWebP: []byte("RIFF\x00\x00\x00\x00WEBP"), PreviewWebP: []byte("RIFF\x00\x00\x00\x00WEBP-PREV")}, nil
}
func (f *fakeMediaProcessor) RenderShareImage(_ context.Context, _ []byte, opts domain.ShareRenderOptions) ([]byte, string, error) {
	f.renderCalls.Add(1)
	return []byte("RIFF\x00\x00\x00\x00WEBP-WM-" + opts.BlindShareCode), "image/webp", nil
}
func (f *fakeMediaProcessor) ApplyVisibleWatermark(_ context.Context, data []byte, _ domain.VisibleWatermarkOptions) ([]byte, error) {
	return append([]byte("WM:"), data...), nil
}

type minimalMediaStore struct {
	Store
	assets    map[string]*domain.Asset
	endpoints []domain.StorageEndpoint
	albums    map[string]*domain.Album
	shares    map[string]*domain.ShareLink
	inShare   bool
}

func (m *minimalMediaStore) GetAsset(_ context.Context, id string) (*domain.Asset, error) {
	a, ok := m.assets[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return a, nil
}
func (m *minimalMediaStore) ListEndpoints(context.Context) ([]domain.StorageEndpoint, error) {
	return m.endpoints, nil
}
func (m *minimalMediaStore) FindPublicAlbumForAsset(_ context.Context, id, _ string) (*domain.Album, error) {
	if al, ok := m.albums[id]; ok {
		return al, nil
	}
	return nil, domain.ErrNotFound
}
func (m *minimalMediaStore) GetShareByToken(_ context.Context, token string) (*domain.ShareLink, error) {
	if sh, ok := m.shares[token]; ok {
		return sh, nil
	}
	return nil, domain.ErrNotFound
}
func (m *minimalMediaStore) IsAssetInShare(context.Context, *domain.ShareLink, string) (bool, error) {
	return m.inShare, nil
}
func (m *minimalMediaStore) AppendShareAccessLog(context.Context, domain.ShareAccessLog) error {
	return nil
}

func TestMediaDeliveryTrafficIsolation(t *testing.T) {
	ctx := context.Background()
	assetID := "11111111-1111-1111-1111-111111111111"
	privateID := "22222222-2222-2222-2222-222222222222"
	localEP := domain.StorageEndpoint{ID: "ep-local", Name: "local", DriverType: domain.EndpointLocal, IsEnabled: true, ReadPriority: 20}
	s3EP := domain.StorageEndpoint{ID: "ep-s3", Name: "s3", DriverType: domain.EndpointS3, IsEnabled: true, ReadPriority: 5}
	payload := []byte("abcdefghijklmnopqrstuvwxyz")

	localDrv := &fakeStorageDriver{epType: domain.EndpointLocal, data: map[string][]byte{"a.mp4": payload, "p.jpg": payload}}
	s3Drv := &fakeStorageDriver{epType: domain.EndpointS3, data: map[string][]byte{"a.mp4": payload}, presignURL: "https://s3.example.test/signed/a.mp4"}

	derivs, err := cache.NewDerivativeStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := derivs.Put(assetID, cache.DerivativePreview, []byte("preview-bytes")); err != nil {
		t.Fatal(err)
	}
	lru, err := cache.OpenDiskLRU(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	mediaProc := &fakeMediaProcessor{}

	store := &minimalMediaStore{
		assets: map[string]*domain.Asset{
			assetID: {
				ID: assetID, MediaType: domain.MediaTypePhoto, OriginalFilename: "p.jpg", MimeType: "image/jpeg",
				IsPublic: true, UpdatedAt: time.Now(),
				Replicas: []domain.AssetReplica{
					{ID: "r1", AssetID: assetID, EndpointID: localEP.ID, ComponentType: domain.ComponentPrimary, StorageRelPath: "p.jpg", ExpectedSize: int64(len(payload)), Status: domain.ReplicaStatusHealthy},
				},
			},
			privateID: {
				ID: privateID, MediaType: domain.MediaTypeVideo, OriginalFilename: "a.mp4", MimeType: "video/mp4",
				IsPublic: false, UpdatedAt: time.Now(),
				Replicas: []domain.AssetReplica{
					{ID: "r2", AssetID: privateID, EndpointID: localEP.ID, ComponentType: domain.ComponentPrimary, StorageRelPath: "a.mp4", ExpectedSize: int64(len(payload)), Status: domain.ReplicaStatusHealthy},
				},
			},
		},
		endpoints: []domain.StorageEndpoint{localEP},
		albums:    map[string]*domain.Album{},
		shares: map[string]*domain.ShareLink{
			"tok": {
				ID: "sh-1", Token: "tok", ShareCode: "SH-ABC123", SourceType: domain.ShareSourceAssets,
				EnableBlindWatermark: true, EnableVisibleWatermark: true, WatermarkText: "Lumina",
				AllowOriginal: false, AllowDownload: true,
			},
		},
		inShare: true,
	}

	deps := Dependencies{
		Config:         &config.Config{AllowOriginalPresignTTL: 10 * time.Minute},
		Store:          store,
		MediaProcessor: mediaProc,
		Derivatives:    derivs,
		ShareLRU:       lru,
		DriverBuilder: func(ep domain.StorageEndpoint) (domain.StorageDriver, error) {
			if ep.ID == s3EP.ID {
				return s3Drv, nil
			}
			return localDrv, nil
		},
	}
	shareSvc := NewShareAlbumService(store, cache.NewTTLCache[string](64), cache.NewRateLimiter(10, time.Minute), deps.Config, nil)
	delivery := NewMediaDeliveryService(deps, shareSvc)

	// 1. Local ReadSeekDriver serves HTTP 206 Partial Content.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assets/"+privateID+"/media?variant=original", nil)
	req.Header.Set("Range", "bytes=0-9")
	rec := httptest.NewRecorder()
	if err := delivery.ServeAdminMedia(ctx, rec, req, MediaRequest{AssetID: privateID, Variant: domain.MediaVariantOriginal}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rec.Code)
	}
	if got := rec.Body.String(); got != "abcdefghij" {
		t.Fatalf("unexpected range body: %q", got)
	}
	if cr := rec.Header().Get("Content-Range"); cr != "bytes 0-9/26" {
		t.Fatalf("unexpected Content-Range: %q", cr)
	}

	// 2. S3 endpoint with higher priority redirects 302 with presigned URL.
	store.endpoints = []domain.StorageEndpoint{localEP, s3EP}
	store.assets[privateID].Replicas = append(store.assets[privateID].Replicas, domain.AssetReplica{
		ID: "r3", AssetID: privateID, EndpointID: s3EP.ID, ComponentType: domain.ComponentPrimary, StorageRelPath: "a.mp4", ExpectedSize: int64(len(payload)), Status: domain.ReplicaStatusHealthy,
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/assets/"+privateID+"/media?variant=original", nil)
	if err := delivery.ServeAdminMedia(ctx, rec, req, MediaRequest{AssetID: privateID, Variant: domain.MediaVariantOriginal}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != s3Drv.presignURL {
		t.Fatalf("expected 302 to presign URL, got %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// 3. Public endpoint blocks private asset AND blocks original download when allow_original=false.
	rec = httptest.NewRecorder()
	if err := delivery.ServePublicMedia(ctx, rec, httptest.NewRequest(http.MethodGet, "/", nil), MediaRequest{AssetID: privateID}); err != domain.ErrForbidden {
		t.Fatalf("expected ErrForbidden for private asset, got %v", err)
	}
	rec = httptest.NewRecorder()
	if err := delivery.ServePublicMedia(ctx, rec, httptest.NewRequest(http.MethodGet, "/", nil), MediaRequest{AssetID: assetID, Download: true}); err != domain.ErrForbidden {
		t.Fatalf("expected ErrForbidden for disallowed original download, got %v", err)
	}
	rec = httptest.NewRecorder()
	if err := delivery.ServePublicMedia(ctx, rec, httptest.NewRequest(http.MethodGet, "/", nil), MediaRequest{AssetID: assetID}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "preview-bytes" {
		t.Fatalf("expected stripped preview, got %d %q", rec.Code, rec.Body.String())
	}

	// 4. Share dynamic blind watermark: first call MISS, second call HIT from DiskLRU.
	rec1 := httptest.NewRecorder()
	if err := delivery.ServeShareMedia(ctx, rec1, httptest.NewRequest(http.MethodGet, "/", nil), "tok", "", MediaRequest{AssetID: assetID}); err != nil {
		t.Fatal(err)
	}
	if rec1.Header().Get("X-Lumina-Cache") != "MISS" || !strings.Contains(rec1.Body.String(), "SH-ABC123") {
		t.Fatalf("expected cache MISS with share code, got header=%q body=%q", rec1.Header().Get("X-Lumina-Cache"), rec1.Body.String())
	}
	rec2 := httptest.NewRecorder()
	if err := delivery.ServeShareMedia(ctx, rec2, httptest.NewRequest(http.MethodGet, "/", nil), "tok", "", MediaRequest{AssetID: assetID}); err != nil {
		t.Fatal(err)
	}
	if rec2.Header().Get("X-Lumina-Cache") != "HIT" || mediaProc.renderCalls.Load() != 1 {
		t.Fatalf("expected cache HIT with 1 render call, got header=%q calls=%d", rec2.Header().Get("X-Lumina-Cache"), mediaProc.renderCalls.Load())
	}

	// 5. Public helper keeps UpdateAssetFields reference clean.
	_ = repo.UpdateAssetFields{}
}
