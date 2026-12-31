// Package teststore provides the shared in-memory repository for HTTP tests.
// It deliberately omits the optional PostgreSQL batch and session interfaces.
package teststore

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
)

type Store struct {
	mu         sync.Mutex
	admin      *domain.AdminUser
	eps        map[string]domain.StorageEndpoint
	policies   map[string]domain.StoragePolicy
	folders    map[string]domain.Folder
	tags       map[string]domain.Tag
	assets     map[string]*domain.Asset
	batches    map[string]*domain.UploadBatch
	albums     map[string]domain.Album
	shares     map[string]*domain.ShareLink
	shareItems map[string][]string
	logs       []domain.ShareAccessLog
	seq        int
}

func New(t testing.TB, root string) *Store {
	t.Helper()
	hash, err := auth.HashPassword("admin-secret")
	if err != nil {
		t.Fatal(err)
	}
	epID := "ep-local-1"
	return &Store{
		admin: &domain.AdminUser{ID: "admin-1", Username: "admin", PasswordHash: hash, RefreshTokenVersion: 1},
		eps: map[string]domain.StorageEndpoint{
			epID: {ID: epID, Name: "local-primary", DriverType: domain.EndpointLocal, IsDefaultWrite: true, IsEnabled: true, ReadPriority: 10, Status: domain.EndpointStatusHealthy, Config: map[string]any{"root_path": root}},
		},
		policies: map[string]domain.StoragePolicy{
			"pol-1": {ID: "pol-1", Name: "default", SyncEndpointIDs: []string{epID}, IsDefault: true},
		},
		folders:    map[string]domain.Folder{},
		tags:       map[string]domain.Tag{},
		assets:     map[string]*domain.Asset{},
		batches:    map[string]*domain.UploadBatch{},
		albums:     map[string]domain.Album{},
		shares:     map[string]*domain.ShareLink{},
		shareItems: map[string][]string{},
	}
}

func (m *Store) nextID(prefix string) string {
	m.seq++
	return fmt.Sprintf("%s-%d", prefix, m.seq)
}

func (m *Store) Ping(context.Context) error { return nil }
func (m *Store) GetAdminByUsername(_ context.Context, u string) (*domain.AdminUser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.admin.Username != u {
		return nil, domain.ErrNotFound
	}
	c := *m.admin
	return &c, nil
}
func (m *Store) GetAdminByID(_ context.Context, id string) (*domain.AdminUser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.admin.ID != id {
		return nil, domain.ErrNotFound
	}
	c := *m.admin
	return &c, nil
}
func (m *Store) UpdateAdminLastLogin(_ context.Context, _ string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.admin.LastLoginAt = &at
	return nil
}
func (m *Store) BumpRefreshTokenVersion(context.Context, string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.admin.RefreshTokenVersion++
	return nil
}
func (m *Store) ListEndpoints(context.Context) ([]domain.StorageEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.StorageEndpoint, 0, len(m.eps))
	for _, ep := range m.eps {
		out = append(out, ep)
	}
	return out, nil
}
func (m *Store) GetEndpoint(_ context.Context, id string) (*domain.StorageEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ep, ok := m.eps[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &ep, nil
}
func (m *Store) GetPublicEdgeEndpoint(context.Context) (*domain.StorageEndpoint, error) {
	return nil, domain.ErrNotFound
}
func (m *Store) CreateEndpoint(_ context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in.ID = m.nextID("ep")
	m.eps[in.ID] = in
	return &in, nil
}
func (m *Store) UpdateEndpoint(_ context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eps[in.ID] = in
	return &in, nil
}
func (m *Store) DeleteEndpoint(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.eps, id)
	return nil
}
func (m *Store) UpdateEndpointStatus(context.Context, string, domain.EndpointStatus, *string, time.Time) error {
	return nil
}
func (m *Store) ListPolicies(context.Context) ([]domain.StoragePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.StoragePolicy, 0, len(m.policies))
	for _, p := range m.policies {
		out = append(out, p)
	}
	return out, nil
}
func (m *Store) GetPolicy(_ context.Context, id string) (*domain.StoragePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.policies[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &p, nil
}
func (m *Store) GetDefaultPolicy(context.Context) (*domain.StoragePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.policies {
		if p.IsDefault {
			c := p
			return &c, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *Store) CreatePolicy(_ context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in.ID = m.nextID("pol")
	m.policies[in.ID] = in
	return &in, nil
}
func (m *Store) UpdatePolicy(_ context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policies[in.ID] = in
	return &in, nil
}
func (m *Store) DeletePolicy(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.policies, id)
	return nil
}
func (m *Store) UpsertReplica(_ context.Context, r domain.AssetReplica) (*domain.AssetReplica, error) {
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
func (m *Store) UpdateReplicaStatusByKey(context.Context, string, string, domain.ComponentType, domain.ReplicaStatus, *int64, string) error {
	return nil
}
func (m *Store) UpdateReplicaScrubStatus(context.Context, string, domain.ReplicaStatus, *int64, bool, string) error {
	return nil
}
func (m *Store) UpdateReplicaPath(context.Context, string, string) error { return nil }
func (m *Store) ListAnomalies(context.Context, *string, *domain.ReplicaStatus) ([]domain.AssetReplica, error) {
	return []domain.AssetReplica{}, nil
}
func (m *Store) ListReplicasForScrub(context.Context, *string) ([]domain.ScrubReplicaTarget, error) {
	return nil, nil
}
func (m *Store) ListReplicasForHeal(context.Context, []string, *string) ([]domain.AssetReplica, error) {
	return nil, nil
}
func (m *Store) ListReplicasByAsset(_ context.Context, id string) ([]domain.AssetReplica, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assets[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return slices.Clone(a.Replicas), nil
}
func (m *Store) LookupStoragePathHash(_ context.Context, endpointID, rel string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.assets {
		for _, r := range a.Replicas {
			if r.EndpointID == endpointID && r.StorageRelPath == rel {
				return r.ExpectedBlake3, true, nil
			}
		}
	}
	return "", false, nil
}
func (m *Store) CreateScrubJob(_ context.Context, j domain.ScrubJob) (*domain.ScrubJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j.ID = m.nextID("job")
	return &j, nil
}
func (m *Store) UpdateScrubJob(context.Context, domain.ScrubJob) error { return nil }
func (m *Store) ListScrubJobs(context.Context, int) ([]domain.ScrubJob, error) {
	return []domain.ScrubJob{}, nil
}
func (m *Store) ListFolders(context.Context) ([]domain.Folder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.Folder, 0, len(m.folders))
	for _, f := range m.folders {
		out = append(out, f)
	}
	return out, nil
}
func (m *Store) GetFolder(_ context.Context, id string) (*domain.Folder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.folders[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &f, nil
}
func (m *Store) GetFolderByDisplayPath(_ context.Context, dp string) (*domain.Folder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.folders {
		if f.DisplayPath == dp {
			c := f
			return &c, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *Store) GetFolderTree(context.Context) ([]*domain.FolderNode, error) {
	return []*domain.FolderNode{}, nil
}
func (m *Store) EnsureFolderPath(_ context.Context, raw string) (*domain.Folder, error) {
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
func (m *Store) CreateFolder(ctx context.Context, raw string) (*domain.FolderNode, error) {
	f, err := m.EnsureFolderPath(ctx, raw)
	if err != nil {
		return nil, err
	}
	return &domain.FolderNode{ID: f.ID, Name: f.Name, DisplayPath: f.DisplayPath, TreePath: f.TreePath, Children: []*domain.FolderNode{}}, nil
}
func (m *Store) RenameFolder(_ context.Context, id, name string) (*domain.FolderNode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.folders[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	f.Name = name
	f.DisplayPath = name
	m.folders[id] = f
	return &domain.FolderNode{ID: f.ID, Name: f.Name, DisplayPath: f.DisplayPath, TreePath: f.TreePath, Children: []*domain.FolderNode{}}, nil
}
func (m *Store) DeleteFolder(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.folders, id)
	return nil
}
func (m *Store) BatchTagSubtree(context.Context, string, []string, []string) (int, error) {
	return 0, nil
}
func (m *Store) ListSubtreeAssets(context.Context, string) ([]domain.Asset, error) {
	return nil, nil
}
func (m *Store) ListTags(context.Context) ([]domain.Tag, error) { return []domain.Tag{}, nil }
func (m *Store) CreateTag(_ context.Context, name string) (*domain.Tag, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := domain.Tag{ID: m.nextID("tag"), Name: name}
	m.tags[name] = t
	return &t, nil
}
func (m *Store) DeleteTag(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, tag := range m.tags {
		if tag.ID == id {
			delete(m.tags, name)
		}
	}
	return nil
}
func (m *Store) CreateUploadBatch(_ context.Context, b domain.UploadBatch) (*domain.UploadBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b.ID = m.nextID("batch")
	b.Status = "OPEN"
	cp := b
	m.batches[b.ID] = &cp
	out := cp
	return &out, nil
}
func (m *Store) GetUploadBatch(_ context.Context, id string) (*domain.UploadBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.batches[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *b
	return &cp, nil
}
func (m *Store) IncrementUploadBatchFiles(_ context.Context, id string, fd, pd int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.batches[id]; ok {
		b.TotalFiles += fd
		b.PairedLivePhotos += pd
	}
	return nil
}
func (m *Store) FinalizeUploadBatch(_ context.Context, id, st string, paired int, at *time.Time) (*domain.UploadBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.batches[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	b.Status = st
	b.PairedLivePhotos = paired
	b.FinalizedAt = at
	cp := *b
	return &cp, nil
}
func (m *Store) ListBatchAssets(context.Context, string) ([]domain.Asset, error) {
	return nil, nil
}
func (m *Store) PrecheckBlake3(_ context.Context, hashes []string) (map[string]string, error) {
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
func (m *Store) CreateAsset(_ context.Context, a domain.Asset) (*domain.Asset, error) {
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
	return copyAsset(&cp), nil
}
func copyAsset(a *domain.Asset) *domain.Asset {
	cp := *a
	cp.Replicas = slices.Clone(a.Replicas)
	cp.Tags = slices.Clone(a.Tags)
	return &cp
}

func (m *Store) GetAsset(_ context.Context, id string) (*domain.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.assets[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return copyAsset(a), nil
}
func (m *Store) GetAssetByPrimaryBlake3(_ context.Context, h string) (*domain.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.assets {
		if a.PrimaryBlake3 == h {
			return copyAsset(a), nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *Store) UpdateAsset(_ context.Context, id string, _ repo.UpdateAssetFields) (*domain.Asset, error) {
	return m.GetAsset(context.Background(), id)
}
func (m *Store) UpdateAssetDerivatives(_ context.Context, id, th string, tr, pr bool, w, h int, _, _ *string) error {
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
func (m *Store) UpdateAssetEdgeURLs(context.Context, string, *string, *string) error { return nil }
func (m *Store) UpdateAssetRelPath(context.Context, string, domain.ComponentType, string) error {
	return nil
}
func (m *Store) PromoteAssetToLivePhoto(_ context.Context, photoID, motionID string, duration *int, codec *string, fps *float64) (*domain.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	photo, motion := m.assets[photoID], m.assets[motionID]
	if photo == nil || motion == nil {
		return nil, domain.ErrNotFound
	}
	photo.MediaType = domain.MediaTypeLivePhoto
	photo.LiveVideoBlake3, photo.LiveVideoSize = &motion.PrimaryBlake3, &motion.FileSize
	photo.LiveVideoFilename, photo.LiveVideoRelPath = &motion.OriginalFilename, &motion.OriginalRelPath
	photo.LiveVideoMimeType = &motion.MimeType
	if photo.LiveContentID == nil {
		photo.LiveContentID = motion.LiveContentID
	}
	photo.DurationMS, photo.VideoCodec, photo.FPS = duration, codec, fps
	for _, rep := range motion.Replicas {
		rep.AssetID, rep.ComponentType = photoID, domain.ComponentLiveVideo
		photo.Replicas = append(photo.Replicas, rep)
	}
	delete(m.assets, motionID)
	return copyAsset(photo), nil
}
func (m *Store) DeleteAsset(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.assets, id)
	return nil
}
func (m *Store) ListUploadSources(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sources := []string{}
	for _, a := range m.assets {
		if a.UploadSource != "" && !slices.Contains(sources, a.UploadSource) {
			sources = append(sources, a.UploadSource)
		}
	}
	slices.Sort(sources)
	return sources, nil
}
func (m *Store) ListAssets(context.Context, domain.AssetFilter) ([]domain.Asset, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.Asset, 0, len(m.assets))
	for _, a := range m.assets {
		out = append(out, *copyAsset(a))
	}
	return out, len(out), nil
}
func (m *Store) BatchTagAssets(_ context.Context, ids, add, remove []string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	affected := 0
	for _, id := range ids {
		a := m.assets[id]
		if a == nil {
			continue
		}
		affected++
		for _, name := range add {
			if slices.ContainsFunc(a.Tags, func(tag domain.Tag) bool { return tag.Name == name }) {
				continue
			}
			tag, ok := m.tags[name]
			if !ok {
				tag = domain.Tag{ID: m.nextID("tag"), Name: name}
				m.tags[name] = tag
			}
			a.Tags = append(a.Tags, tag)
		}
		a.Tags = slices.DeleteFunc(a.Tags, func(tag domain.Tag) bool { return slices.Contains(remove, tag.Name) })
	}
	return affected, nil
}
func (m *Store) BatchUpdateAssets(context.Context, []string, *bool, *string, bool, *string) (int, error) {
	return 0, nil
}
func (m *Store) ListPublicGalleryAssets(context.Context, *domain.MediaType, int, int) ([]domain.Asset, int, error) {
	return []domain.Asset{}, 0, nil
}
func (m *Store) FindPublicAlbumForAsset(context.Context, string, string) (*domain.Album, error) {
	return nil, domain.ErrNotFound
}
func (m *Store) ListAlbums(context.Context, bool) ([]domain.Album, error) {
	return []domain.Album{}, nil
}
func (m *Store) GetAlbum(_ context.Context, id string) (*domain.Album, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	al, ok := m.albums[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &al, nil
}
func (m *Store) GetAlbumBySlug(context.Context, string, bool) (*domain.Album, error) {
	return nil, domain.ErrNotFound
}
func (m *Store) CreateAlbum(_ context.Context, in domain.Album) (*domain.Album, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in.ID = m.nextID("alb")
	m.albums[in.ID] = in
	return &in, nil
}
func (m *Store) UpdateAlbum(_ context.Context, in domain.Album) (*domain.Album, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.albums[in.ID] = in
	return &in, nil
}
func (m *Store) DeleteAlbum(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.albums, id)
	return nil
}
func (m *Store) AddAlbumItems(context.Context, string, []string) (int, error) {
	return 0, nil
}
func (m *Store) RemoveAlbumItems(context.Context, string, []string) error { return nil }
func (m *Store) ListAlbumAssets(context.Context, string) ([]domain.Asset, error) {
	return []domain.Asset{}, nil
}
func (m *Store) CreateShare(_ context.Context, in domain.ShareLink, assetIDs []string) (*domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in.ID = m.nextID("sh")
	in.Token, _ = repo.GenerateShareToken()
	in.ShareCode, _ = repo.GenerateShareCode()
	in.HasPassword = in.PasswordHash != nil && *in.PasswordHash != ""
	in.AssetCount = len(assetIDs)
	m.shareItems[in.ID] = slices.Clone(assetIDs)
	cp := in
	m.shares[in.ID] = &cp
	return &cp, nil
}
func (m *Store) ListShares(context.Context) ([]domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.ShareLink, 0, len(m.shares))
	for _, s := range m.shares {
		out = append(out, *s)
	}
	return out, nil
}
func (m *Store) GetShareByID(_ context.Context, id string) (*domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.shares[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *s
	return &cp, nil
}
func (m *Store) GetShareByToken(_ context.Context, token string) (*domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.shares {
		if s.Token == token {
			cp := *s
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *Store) GetShareByCode(_ context.Context, code string) (*domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.shares {
		if strings.EqualFold(s.ShareCode, code) {
			cp := *s
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (m *Store) UpdateShare(_ context.Context, id string, in repo.UpdateShareFields) (*domain.ShareLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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
func (m *Store) DeleteShare(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.shares, id)
	return nil
}
func (m *Store) IncrementShareViewCount(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.shares[id]; ok {
		s.ViewCount++
	}
	return nil
}
func (m *Store) IsAssetInShare(_ context.Context, sh *domain.ShareLink, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assets[id]
	if a == nil {
		return false, nil
	}
	if sh.SourceType == domain.ShareSourceFolder && sh.FolderID != nil && sh.FolderMode != nil && *sh.FolderMode == domain.ShareFolderDynamic {
		root, ok := m.folders[*sh.FolderID]
		return ok && a.FolderPath != nil && (*a.FolderPath == root.DisplayPath || strings.HasPrefix(*a.FolderPath, root.DisplayPath+"/")), nil
	}
	return slices.Contains(m.shareItems[sh.ID], id), nil
}
func (m *Store) ListShareAssets(context.Context, *domain.ShareLink, *string, *domain.MediaType, int, int) ([]domain.Asset, int, []domain.SubfolderSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.Asset, 0, len(m.assets))
	for _, a := range m.assets {
		out = append(out, *copyAsset(a))
	}
	return out, len(out), []domain.SubfolderSummary{}, nil
}
func (m *Store) AppendShareAccessLog(_ context.Context, e domain.ShareAccessLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = m.nextID("log")
	e.CreatedAt = time.Now()
	m.logs = append(m.logs, e)
	return nil
}
func (m *Store) ListShareAccessLogs(_ context.Context, shareID string, _ int) ([]domain.ShareAccessLog, error) {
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
