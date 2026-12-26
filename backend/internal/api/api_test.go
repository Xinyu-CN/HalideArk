package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
	"luminavault/backend/internal/service"
)

type memStore struct {
	mu       sync.Mutex
	admin    *domain.AdminUser
	eps      map[string]domain.StorageEndpoint
	policies map[string]domain.StoragePolicy
	folders  map[string]domain.Folder
	tags     map[string]domain.Tag
	assets   map[string]*domain.Asset
	batches  map[string]*domain.UploadBatch
	albums   map[string]domain.Album
	shares   map[string]*domain.ShareLink
	logs     []domain.ShareAccessLog
	seq      int
}

func newMemStore(t *testing.T) *memStore {
	t.Helper()
	hash, err := auth.HashPassword("admin-secret")
	if err != nil {
		t.Fatal(err)
	}
	epID := "ep-local-1"
	return &memStore{
		admin: &domain.AdminUser{ID: "admin-1", Username: "admin", PasswordHash: hash, RefreshTokenVersion: 1},
		eps: map[string]domain.StorageEndpoint{
			epID: {ID: epID, Name: "local-primary", DriverType: domain.EndpointLocal, IsDefaultWrite: true, IsEnabled: true, ReadPriority: 10, Status: domain.EndpointStatusHealthy, Config: map[string]any{}},
		},
		policies: map[string]domain.StoragePolicy{
			"pol-1": {ID: "pol-1", Name: "default", SyncEndpointIDs: []string{epID}, IsDefault: true},
		},
		folders: map[string]domain.Folder{},
		tags:    map[string]domain.Tag{},
		assets:  map[string]*domain.Asset{},
		batches: map[string]*domain.UploadBatch{},
		albums:  map[string]domain.Album{},
		shares:  map[string]*domain.ShareLink{},
	}
}

func (m *memStore) nextID(prefix string) string {
	m.seq++
	return fmt.Sprintf("%s-%d", prefix, m.seq)
}

func (m *memStore) Ping(context.Context) error { return nil }
func (m *memStore) GetAdminByUsername(_ context.Context, u string) (*domain.AdminUser, error) {
	if m.admin.Username != u {
		return nil, domain.ErrNotFound
	}
	c := *m.admin
	return &c, nil
}
func (m *memStore) GetAdminByID(_ context.Context, id string) (*domain.AdminUser, error) {
	if m.admin.ID != id {
		return nil, domain.ErrNotFound
	}
	c := *m.admin
	return &c, nil
}
func (m *memStore) UpdateAdminLastLogin(_ context.Context, _ string, at time.Time) error {
	m.admin.LastLoginAt = &at
	return nil
}
func (m *memStore) BumpRefreshTokenVersion(context.Context, string) error {
	m.admin.RefreshTokenVersion++
	return nil
}
func (m *memStore) ListEndpoints(context.Context) ([]domain.StorageEndpoint, error) {
	out := make([]domain.StorageEndpoint, 0, len(m.eps))
	for _, ep := range m.eps {
		out = append(out, ep)
	}
	return out, nil
}
func (m *memStore) GetEndpoint(_ context.Context, id string) (*domain.StorageEndpoint, error) {
	ep, ok := m.eps[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &ep, nil
}
func (m *memStore) GetPublicEdgeEndpoint(context.Context) (*domain.StorageEndpoint, error) {
	return nil, domain.ErrNotFound
}
func (m *memStore) CreateEndpoint(_ context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	in.ID = m.nextID("ep")
	m.eps[in.ID] = in
	return &in, nil
}
func (m *memStore) UpdateEndpoint(_ context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	m.eps[in.ID] = in
	return &in, nil
}
func (m *memStore) DeleteEndpoint(_ context.Context, id string) error {
	delete(m.eps, id)
	return nil
}
func (m *memStore) UpdateEndpointStatus(context.Context, string, domain.EndpointStatus, *string, time.Time) error {
	return nil
}
func (m *memStore) ListPolicies(context.Context) ([]domain.StoragePolicy, error) {
	out := make([]domain.StoragePolicy, 0, len(m.policies))
	for _, p := range m.policies {
		out = append(out, p)
	}
	return out, nil
}
func (m *memStore) GetPolicy(_ context.Context, id string) (*domain.StoragePolicy, error) {
	p, ok := m.policies[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &p, nil
}
func (m *memStore) GetDefaultPolicy(context.Context) (*domain.StoragePolicy, error) {
	for _, p := range m.policies {
		if p.IsDefault {
			c := p
			return &c, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *memStore) CreatePolicy(_ context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	in.ID = m.nextID("pol")
	m.policies[in.ID] = in
	return &in, nil
}
func (m *memStore) UpdatePolicy(_ context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	m.policies[in.ID] = in
	return &in, nil
}
func (m *memStore) DeletePolicy(_ context.Context, id string) error {
	delete(m.policies, id)
	return nil
}
func (m *memStore) UpsertReplica(_ context.Context, r domain.AssetReplica) (*domain.AssetReplica, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.ID == "" {
		r.ID = m.nextID("rep")
	}
	a, ok := m.assets[r.AssetID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	for i := range a.Replicas {
		if a.Replicas[i].EndpointID == r.EndpointID && a.Replicas[i].ComponentType == r.ComponentType {
			a.Replicas[i] = r
			return &r, nil
		}
	}
	a.Replicas = append(a.Replicas, r)
	return &r, nil
}
func (m *memStore) UpdateReplicaStatusByKey(context.Context, string, string, domain.ComponentType, domain.ReplicaStatus, *int64, string) error {
	return nil
}
func (m *memStore) UpdateReplicaScrubStatus(context.Context, string, domain.ReplicaStatus, *int64, bool, string) error {
	return nil
}
func (m *memStore) UpdateReplicaPath(context.Context, string, string) error { return nil }
func (m *memStore) ListAnomalies(context.Context, *string, *domain.ReplicaStatus) ([]domain.AssetReplica, error) {
	return []domain.AssetReplica{}, nil
}
func (m *memStore) ListReplicasForScrub(context.Context, *string) ([]domain.ScrubReplicaTarget, error) {
	return nil, nil
}
func (m *memStore) ListReplicasForHeal(context.Context, []string, *string) ([]domain.AssetReplica, error) {
	return nil, nil
}
func (m *memStore) ListReplicasByAsset(_ context.Context, id string) ([]domain.AssetReplica, error) {
	a, ok := m.assets[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return a.Replicas, nil
}
func (m *memStore) LookupStoragePathHash(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}
func (m *memStore) CreateScrubJob(_ context.Context, j domain.ScrubJob) (*domain.ScrubJob, error) {
	j.ID = m.nextID("job")
	return &j, nil
}
func (m *memStore) UpdateScrubJob(context.Context, domain.ScrubJob) error { return nil }
func (m *memStore) ListScrubJobs(context.Context, int) ([]domain.ScrubJob, error) {
	return []domain.ScrubJob{}, nil
}
func (m *memStore) ListFolders(context.Context) ([]domain.Folder, error) {
	out := make([]domain.Folder, 0, len(m.folders))
	for _, f := range m.folders {
		out = append(out, f)
	}
	return out, nil
}
func (m *memStore) GetFolder(_ context.Context, id string) (*domain.Folder, error) {
	f, ok := m.folders[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &f, nil
}
func (m *memStore) GetFolderByDisplayPath(_ context.Context, dp string) (*domain.Folder, error) {
	for _, f := range m.folders {
		if f.DisplayPath == dp {
			c := f
			return &c, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *memStore) GetFolderTree(context.Context) ([]*domain.FolderNode, error) {
	return []*domain.FolderNode{}, nil
}
func (m *memStore) EnsureFolderPath(_ context.Context, raw string) (*domain.Folder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	norm, err := repo.NormalizeDisplayPath(raw)
	if err != nil || norm == "" {
		return nil, err
	}
	for _, f := range m.folders {
		if f.DisplayPath == norm {
			c := f
			return &c, nil
		}
	}
	f := domain.Folder{ID: m.nextID("fld"), Name: repo.BaseName(norm), DisplayPath: norm, TreePath: repo.BuildTreePath(norm)}
	m.folders[f.ID] = f
	return &f, nil
}
func (m *memStore) CreateFolder(ctx context.Context, raw string) (*domain.FolderNode, error) {
	f, err := m.EnsureFolderPath(ctx, raw)
	if err != nil {
		return nil, err
	}
	return &domain.FolderNode{ID: f.ID, Name: f.Name, DisplayPath: f.DisplayPath, TreePath: f.TreePath, Children: []*domain.FolderNode{}}, nil
}
func (m *memStore) RenameFolder(_ context.Context, id, name string) (*domain.FolderNode, error) {
	f, ok := m.folders[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	f.Name = name
	f.DisplayPath = name
	m.folders[id] = f
	return &domain.FolderNode{ID: f.ID, Name: f.Name, DisplayPath: f.DisplayPath, TreePath: f.TreePath, Children: []*domain.FolderNode{}}, nil
}
func (m *memStore) DeleteFolder(_ context.Context, id string) error {
	delete(m.folders, id)
	return nil
}
func (m *memStore) BatchTagSubtree(context.Context, string, []string, []string) (int, error) {
	return 0, nil
}
func (m *memStore) ListSubtreeAssets(context.Context, string) ([]domain.Asset, error) {
	return nil, nil
}
func (m *memStore) ListTags(context.Context) ([]domain.Tag, error) { return []domain.Tag{}, nil }
func (m *memStore) CreateTag(_ context.Context, name string) (*domain.Tag, error) {
	t := domain.Tag{ID: m.nextID("tag"), Name: name}
	m.tags[t.ID] = t
	return &t, nil
}
func (m *memStore) DeleteTag(_ context.Context, id string) error { delete(m.tags, id); return nil }
func (m *memStore) CreateUploadBatch(_ context.Context, b domain.UploadBatch) (*domain.UploadBatch, error) {
	b.ID = m.nextID("batch")
	b.Status = "OPEN"
	m.batches[b.ID] = &b
	return &b, nil
}
func (m *memStore) GetUploadBatch(_ context.Context, id string) (*domain.UploadBatch, error) {
	b, ok := m.batches[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return b, nil
}
func (m *memStore) IncrementUploadBatchFiles(_ context.Context, id string, fd, pd int) error {
	if b, ok := m.batches[id]; ok {
		b.TotalFiles += fd
		b.PairedLivePhotos += pd
	}
	return nil
}
func (m *memStore) FinalizeUploadBatch(_ context.Context, id, st string, paired int, at *time.Time) (*domain.UploadBatch, error) {
	b, ok := m.batches[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	b.Status = st
	b.PairedLivePhotos = paired
	b.FinalizedAt = at
	return b, nil
}
func (m *memStore) ListBatchAssets(context.Context, string) ([]domain.Asset, error) {
	return nil, nil
}
func (m *memStore) PrecheckBlake3(_ context.Context, hashes []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := map[string]string{}
	want := map[string]bool{}
	for _, h := range hashes {
		want[h] = true
	}
	for _, a := range m.assets {
		if want[a.PrimaryBlake3] {
			res[a.PrimaryBlake3] = a.ID
		}
		if a.LiveVideoBlake3 != nil && want[*a.LiveVideoBlake3] {
			res[*a.LiveVideoBlake3] = a.ID
		}
	}
	return res, nil
}
func (m *memStore) CreateAsset(_ context.Context, a domain.Asset) (*domain.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a.ID = m.nextID("asset")
	a.CreatedAt = time.Now()
	a.UpdatedAt = a.CreatedAt
	if a.Tags == nil {
		a.Tags = []domain.Tag{}
	}
	if a.Replicas == nil {
		a.Replicas = []domain.AssetReplica{}
	}
	if a.FolderID != nil {
		if f, ok := m.folders[*a.FolderID]; ok {
			fp := f.DisplayPath
			a.FolderPath = &fp
		}
	}
	cp := a
	m.assets[a.ID] = &cp
	return &cp, nil
}
func (m *memStore) GetAsset(_ context.Context, id string) (*domain.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assets[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *a
	return &cp, nil
}
func (m *memStore) GetAssetByPrimaryBlake3(_ context.Context, h string) (*domain.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.assets {
		if a.PrimaryBlake3 == h {
			cp := *a
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *memStore) UpdateAsset(_ context.Context, id string, _ repo.UpdateAssetFields) (*domain.Asset, error) {
	return m.GetAsset(context.Background(), id)
}
func (m *memStore) UpdateAssetDerivatives(_ context.Context, id, th string, tr, pr bool, w, h int, _, _ *string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.assets[id]; ok {
		a.ThumbHash = th
		a.ThumbReady = tr
		a.PreviewReady = pr
		if w > 0 {
			a.Width = w
			a.Height = h
		}
	}
	return nil
}
func (m *memStore) UpdateAssetEdgeURLs(context.Context, string, *string, *string) error { return nil }
func (m *memStore) UpdateAssetRelPath(context.Context, string, domain.ComponentType, string) error {
	return nil
}
func (m *memStore) PromoteAssetToLivePhoto(context.Context, string, string, *int, *string, *float64) (*domain.Asset, error) {
	return nil, nil
}
func (m *memStore) DeleteAsset(_ context.Context, id string) error { delete(m.assets, id); return nil }
func (m *memStore) ListUploadSources(context.Context) ([]string, error) {
	return []string{}, nil
}
func (m *memStore) ListAssets(context.Context, domain.AssetFilter) ([]domain.Asset, int, error) {
	out := make([]domain.Asset, 0, len(m.assets))
	for _, a := range m.assets {
		out = append(out, *a)
	}
	return out, len(out), nil
}
func (m *memStore) BatchTagAssets(context.Context, []string, []string, []string) (int, error) {
	return 0, nil
}
func (m *memStore) BatchUpdateAssets(context.Context, []string, *bool, *string, bool, *string) (int, error) {
	return 0, nil
}
func (m *memStore) ListPublicGalleryAssets(context.Context, *domain.MediaType, int, int) ([]domain.Asset, int, error) {
	return []domain.Asset{}, 0, nil
}
func (m *memStore) FindPublicAlbumForAsset(context.Context, string, string) (*domain.Album, error) {
	return nil, domain.ErrNotFound
}
func (m *memStore) ListAlbums(context.Context, bool) ([]domain.Album, error) {
	return []domain.Album{}, nil
}
func (m *memStore) GetAlbum(_ context.Context, id string) (*domain.Album, error) {
	al, ok := m.albums[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &al, nil
}
func (m *memStore) GetAlbumBySlug(context.Context, string, bool) (*domain.Album, error) {
	return nil, domain.ErrNotFound
}
func (m *memStore) CreateAlbum(_ context.Context, in domain.Album) (*domain.Album, error) {
	in.ID = m.nextID("alb")
	m.albums[in.ID] = in
	return &in, nil
}
func (m *memStore) UpdateAlbum(_ context.Context, in domain.Album) (*domain.Album, error) {
	m.albums[in.ID] = in
	return &in, nil
}
func (m *memStore) DeleteAlbum(_ context.Context, id string) error { delete(m.albums, id); return nil }
func (m *memStore) AddAlbumItems(context.Context, string, []string) (int, error) {
	return 0, nil
}
func (m *memStore) RemoveAlbumItems(context.Context, string, []string) error { return nil }
func (m *memStore) ListAlbumAssets(context.Context, string) ([]domain.Asset, error) {
	return []domain.Asset{}, nil
}
func (m *memStore) CreateShare(_ context.Context, in domain.ShareLink, assetIDs []string) (*domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in.ID = m.nextID("sh")
	in.Token, _ = repo.GenerateShareToken()
	in.ShareCode, _ = repo.GenerateShareCode()
	in.HasPassword = in.PasswordHash != nil && *in.PasswordHash != ""
	in.AssetCount = len(assetIDs)
	cp := in
	m.shares[in.ID] = &cp
	return &cp, nil
}
func (m *memStore) ListShares(context.Context) ([]domain.ShareLink, error) {
	out := make([]domain.ShareLink, 0, len(m.shares))
	for _, s := range m.shares {
		out = append(out, *s)
	}
	return out, nil
}
func (m *memStore) GetShareByID(_ context.Context, id string) (*domain.ShareLink, error) {
	s, ok := m.shares[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *s
	return &cp, nil
}
func (m *memStore) GetShareByToken(_ context.Context, token string) (*domain.ShareLink, error) {
	for _, s := range m.shares {
		if s.Token == token {
			cp := *s
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *memStore) GetShareByCode(_ context.Context, code string) (*domain.ShareLink, error) {
	for _, s := range m.shares {
		if strings.EqualFold(s.ShareCode, code) {
			cp := *s
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *memStore) UpdateShare(_ context.Context, id string, in repo.UpdateShareFields) (*domain.ShareLink, error) {
	s, ok := m.shares[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if in.IsRevoked != nil {
		s.IsRevoked = *in.IsRevoked
	}
	cp := *s
	return &cp, nil
}
func (m *memStore) DeleteShare(_ context.Context, id string) error { delete(m.shares, id); return nil }
func (m *memStore) IncrementShareViewCount(_ context.Context, id string) error {
	if s, ok := m.shares[id]; ok {
		s.ViewCount++
	}
	return nil
}
func (m *memStore) IsAssetInShare(context.Context, *domain.ShareLink, string) (bool, error) {
	return true, nil
}
func (m *memStore) ListShareAssets(context.Context, *domain.ShareLink, *string, *domain.MediaType, int, int) ([]domain.Asset, int, []domain.SubfolderSummary, error) {
	out := make([]domain.Asset, 0, len(m.assets))
	for _, a := range m.assets {
		out = append(out, *a)
	}
	return out, len(out), []domain.SubfolderSummary{}, nil
}
func (m *memStore) AppendShareAccessLog(_ context.Context, e domain.ShareAccessLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = m.nextID("log")
	e.CreatedAt = time.Now()
	m.logs = append(m.logs, e)
	return nil
}
func (m *memStore) ListShareAccessLogs(_ context.Context, shareID string, _ int) ([]domain.ShareAccessLog, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []domain.ShareAccessLog{}
	for _, l := range m.logs {
		if l.ShareID == shareID {
			out = append(out, l)
		}
	}
	return out, nil
}

type memDriver struct {
	mu   sync.Mutex
	objs map[string][]byte
}

func (d *memDriver) Type() domain.EndpointType { return domain.EndpointLocal }
func (d *memDriver) Put(_ context.Context, rel string, r io.Reader, _ int64, _ string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.objs[rel] = b
	d.mu.Unlock()
	return nil
}
func (d *memDriver) Open(_ context.Context, rel string) (io.ReadCloser, error) {
	d.mu.Lock()
	b, ok := d.objs[rel]
	d.mu.Unlock()
	if !ok {
		return nil, domain.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (d *memDriver) OpenRange(ctx context.Context, rel string, _, _ int64) (io.ReadCloser, int64, error) {
	rc, err := d.Open(ctx, rel)
	return rc, -1, err
}
func (d *memDriver) Stat(_ context.Context, rel string) (*domain.StorageObjectInfo, error) {
	d.mu.Lock()
	b, ok := d.objs[rel]
	d.mu.Unlock()
	if !ok {
		return &domain.StorageObjectInfo{Path: rel, Exists: false}, nil
	}
	return &domain.StorageObjectInfo{Path: rel, Size: int64(len(b)), Exists: true}, nil
}
func (d *memDriver) Delete(_ context.Context, rel string) error {
	d.mu.Lock()
	delete(d.objs, rel)
	d.mu.Unlock()
	return nil
}
func (d *memDriver) PresignGet(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, nil
}
func (d *memDriver) PublicURL(string) (string, bool) { return "", false }
func (d *memDriver) Ping(context.Context) error      { return nil }

type mockMediaProc struct {
	renderCalls atomic.Int32
}

func (m *mockMediaProc) InspectPhoto(context.Context, []byte, string) (*domain.PhotoMetadata, error) {
	lat, lon := 30.5, 101.2
	return &domain.PhotoMetadata{Width: 4000, Height: 3000, MimeType: "image/heic", GPSLat: &lat, GPSLon: &lon, ExifRaw: map[string]any{"SerialNumber": "TOP-SECRET"}}, nil
}
func (m *mockMediaProc) InspectVideo(context.Context, string) (*domain.VideoMetadata, error) {
	return &domain.VideoMetadata{Width: 1920, Height: 1080, DurationMS: 2100, VideoCodec: "hevc", FPS: 30, MimeType: "video/quicktime"}, nil
}
func (m *mockMediaProc) ExtractVideoPoster(context.Context, string) ([]byte, int, int, error) {
	return []byte("poster"), 1920, 1080, nil
}
func (m *mockMediaProc) GenerateDerivatives(context.Context, []byte, domain.DerivativeOptions) (*domain.DerivativeResult, error) {
	return &domain.DerivativeResult{ThumbWebP: []byte("thumb"), PreviewWebP: []byte("preview"), ThumbHash: "abc123", Width: 4000, Height: 3000}, nil
}
func (m *mockMediaProc) RenderShareImage(_ context.Context, _ []byte, opts domain.ShareRenderOptions) ([]byte, string, error) {
	m.renderCalls.Add(1)
	return []byte("WM-IMAGE:" + opts.BlindShareCode), "image/webp", nil
}
func (m *mockMediaProc) ApplyVisibleWatermark(_ context.Context, data []byte, _ domain.VisibleWatermarkOptions) ([]byte, error) {
	return data, nil
}

type mockWatermarker struct {
	code string
}

func (w *mockWatermarker) Embed(img image.Image, _ string) (image.Image, float64, error) {
	return img, 42, nil
}
func (w *mockWatermarker) EmbedBytes(data []byte, _ string, _ string, _ int) ([]byte, float64, error) {
	return data, 42, nil
}
func (w *mockWatermarker) Extract(image.Image) (*domain.WatermarkExtractResult, error) {
	return &domain.WatermarkExtractResult{Found: w.code != "", ShareCode: w.code, Confidence: 0.99, Method: "dwt-dct-rs"}, nil
}
func (w *mockWatermarker) ExtractBytes(data []byte) (*domain.WatermarkExtractResult, error) {
	s := string(data)
	if idx := strings.Index(s, "SH-"); idx >= 0 && len(s) >= idx+9 {
		return &domain.WatermarkExtractResult{Found: true, ShareCode: s[idx : idx+9], Confidence: 0.98, Method: "dwt-dct-rs"}, nil
	}
	return &domain.WatermarkExtractResult{Found: false, Confidence: 0, Method: "dwt-dct-rs"}, nil
}

func newTestRouter(t *testing.T) (http.Handler, *memStore, *mockMediaProc, *memDriver) {
	t.Helper()
	store := newMemStore(t)
	drv := &memDriver{objs: map[string][]byte{}}
	mp := &mockMediaProc{}
	derivs, err := cache.NewDerivativeStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lru, err := cache.OpenDiskLRU(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		HTTPAddr:                ":8080",
		JWTSecret:               "0123456789abcdef0123456789abcdef",
		JWTAccessTTL:            15 * time.Minute,
		JWTRefreshTTL:           24 * time.Hour,
		UploadTmpDir:            t.TempDir(),
		ShareUnlockTTL:          time.Hour,
		AllowOriginalPresignTTL: 10 * time.Minute,
	}
	deps := service.Dependencies{
		Config:         cfg,
		Store:          store,
		Tokens:         auth.NewManager(cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL),
		ShareCache:     cache.NewTTLCache[string](128),
		LoginLimiter:   cache.NewRateLimiter(20, time.Minute),
		ShareLimiter:   cache.NewRateLimiter(20, time.Minute),
		ShareLRU:       lru,
		Derivatives:    derivs,
		MediaProcessor: mp,
		Watermarker:    &mockWatermarker{},
		DriverBuilder:  func(domain.StorageEndpoint) (domain.StorageDriver, error) { return drv, nil },
	}
	return NewRouter(Dependencies{Service: deps}), store, mp, drv
}

func TestOpenAPIRouteCoverage(t *testing.T) {
	router, _, _, _ := newTestRouter(t)
	chiRoutes := router.(chi.Routes)

	registered := map[string]bool{}
	if err := chi.Walk(chiRoutes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		registered[strings.ToUpper(method)+" "+route] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	specPath := filepath.Join("..", "..", "..", "contracts", "openapi.yaml")
	f, err := os.Open(specPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	inPaths := false
	curPath := ""
	var missing []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "paths:" {
			inPaths = true
			continue
		}
		if !inPaths {
			continue
		}
		if len(line) > 0 && line[0] != ' ' {
			break
		}
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			curPath = "/api/v1" + strings.TrimSuffix(strings.TrimSpace(line), ":")
			continue
		}
		if curPath != "" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "      ") {
			verb := strings.TrimSuffix(strings.TrimSpace(line), ":")
			switch verb {
			case "get", "post", "put", "patch", "delete":
				key := strings.ToUpper(verb) + " " + curPath
				if !registered[key] {
					missing = append(missing, key)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(missing) > 0 {
		t.Fatalf("routes declared in openapi.yaml but missing from router: %v", missing)
	}
}

func TestEndToEndAuthUploadShareWatermarkTrace(t *testing.T) {
	router, _, mp, _ := newTestRouter(t)

	// 1. Unauthenticated admin endpoint returns 401.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assets", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /assets, got %d", rec.Code)
	}

	// 2. Login returns Bearer token AND sets HttpOnly cookies.
	loginBody := `{"username":"admin","password":"admin-secret"}`
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginBody))
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	var loginResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &loginResp); err != nil {
		t.Fatal(err)
	}
	if len(rec.Result().Cookies()) < 2 {
		t.Fatalf("expected auth cookies, got %v", rec.Result().Cookies())
	}

	// 3. Upload a Live Photo pair with camera directory flattening enabled.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("rel_path", "2026川西/DCIM/100MEDIA/IMG_1001.HEIC")
	_ = mw.WriteField("flatten_camera_dirs", "true")
	_ = mw.WriteField("upload_source", "iPhone-Air")
	fw, _ := mw.CreateFormFile("file", "IMG_1001.HEIC")
	_, _ = fw.Write([]byte("heic-photo-bytes"))
	mfw, _ := mw.CreateFormFile("motion_file", "IMG_1001.MOV")
	_, _ = mfw.Write([]byte("mov-motion-bytes"))
	_ = mw.Close()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/assets/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var uploaded domain.Asset
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded.MediaType != domain.MediaTypeLivePhoto {
		t.Fatalf("expected LIVE_PHOTO, got %s", uploaded.MediaType)
	}
	if uploaded.OriginalRelPath != "2026川西/IMG_1001.HEIC" {
		t.Fatalf("expected flattened path, got %q", uploaded.OriginalRelPath)
	}
	if len(uploaded.Replicas) != 2 {
		t.Fatalf("expected 2 replicas (PRIMARY + LIVE_VIDEO), got %d", len(uploaded.Replicas))
	}

	// 4. Precheck finds existing BLAKE3.
	preBody := fmt.Sprintf(`{"items":[{"blake3":%q}]}`, uploaded.PrimaryBlake3)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/assets/precheck", strings.NewReader(preBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"exists":true`) {
		t.Fatalf("precheck failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Create password-protected share link with blind watermark enabled.
	shBody := fmt.Sprintf(`{"title":"Client Proof","source_type":"ASSETS","asset_ids":[%q],"password":"secret","enable_blind_watermark":true,"enable_visible_watermark":true,"watermark_text":"PROOF","allow_original":false,"allow_download":true}`, uploaded.ID)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/shares", strings.NewReader(shBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create share failed: %d %s", rec.Code, rec.Body.String())
	}
	var sh domain.ShareLink
	if err := json.Unmarshal(rec.Body.Bytes(), &sh); err != nil {
		t.Fatal(err)
	}

	// Locked share rejects asset listing before unlock.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+sh.Token+"/assets", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 before unlock, got %d", rec.Code)
	}

	// Wrong password fails; right password unlocks.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+sh.Token+"/unlock", strings.NewReader(`{"password":"wrong"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong share password, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+sh.Token+"/unlock", strings.NewReader(`{"password":"secret"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("unlock failed: %d %s", rec.Code, rec.Body.String())
	}
	var unlockResp struct {
		Unlocked    bool   `json:"unlocked"`
		UnlockToken string `json:"unlock_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &unlockResp)

	// Asset listing strips GPS / EXIF / serial numbers.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+sh.Token+"/assets", nil)
	req.Header.Set(auth.ShareTokenHeader, unlockResp.UnlockToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list share assets failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, secret := range []string{"gps_lat", "gps_lon", "exif_raw", "TOP-SECRET"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("share listing leaked %q: %s", secret, rec.Body.String())
		}
	}

	// Dynamic blind watermark LRU cache MISS then HIT.
	rec1 := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+sh.Token+"/assets/"+uploaded.ID+"/media", nil)
	req.Header.Set(auth.ShareTokenHeader, unlockResp.UnlockToken)
	router.ServeHTTP(rec1, req)
	if rec1.Code != http.StatusOK || rec1.Header().Get("X-Lumina-Cache") != "MISS" {
		t.Fatalf("expected 200 MISS, got %d %q", rec1.Code, rec1.Header().Get("X-Lumina-Cache"))
	}
	wmImage := rec1.Body.Bytes()

	rec2 := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+sh.Token+"/assets/"+uploaded.ID+"/media", nil)
	req.Header.Set(auth.ShareTokenHeader, unlockResp.UnlockToken)
	router.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK || rec2.Header().Get("X-Lumina-Cache") != "HIT" || mp.renderCalls.Load() != 1 {
		t.Fatalf("expected 200 HIT (1 render call), got %d %q calls=%d", rec2.Code, rec2.Header().Get("X-Lumina-Cache"), mp.renderCalls.Load())
	}

	// 6. Watermark extract joins share metadata and TRACE_HIT access logs.
	var wmBuf bytes.Buffer
	wmw := multipart.NewWriter(&wmBuf)
	wfw, _ := wmw.CreateFormFile("file", "leaked.webp")
	_, _ = wfw.Write(wmImage)
	_ = wmw.Close()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/watermark/extract", &wmBuf)
	req.Header.Set("Content-Type", wmw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("watermark extract failed: %d %s", rec.Code, rec.Body.String())
	}
	var traceResp service.WatermarkTraceResult
	if err := json.Unmarshal(rec.Body.Bytes(), &traceResp); err != nil {
		t.Fatal(err)
	}
	if !traceResp.Found || traceResp.ShareLink == nil || traceResp.ShareLink.ID != sh.ID {
		t.Fatalf("expected watermark trace match for %s, got %+v", sh.ID, traceResp)
	}
	foundTraceHit := false
	for _, l := range traceResp.AccessLogs {
		if l.Action == "TRACE_HIT" {
			foundTraceHit = true
		}
	}
	if !foundTraceHit {
		t.Fatalf("expected TRACE_HIT access log, got %+v", traceResp.AccessLogs)
	}

	// 7. Logout bumps refresh token version and revokes refresh token.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout failed: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", strings.NewReader(fmt.Sprintf(`{"refresh_token":%q}`, loginResp.RefreshToken)))
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked refresh token to return 401, got %d", rec.Code)
	}
}
