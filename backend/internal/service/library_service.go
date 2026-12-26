package service

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"strings"

	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
)

// SyncPhysicalResult summarizes a folder physical path realignment run.
type SyncPhysicalResult struct {
	SyncedReplicas  int `json:"synced_replicas"`
	SkippedReplicas int `json:"skipped_replicas"`
}

// LibraryService manages folders, tags, asset queries, updates, deletion, and physical sync.
type LibraryService struct {
	store       Store
	derivatives *cache.DerivativeStore
	build       domain.DriverBuilder
	resolver    domain.PathResolver
	uploader    *UploadService
}

// NewLibraryService constructs a LibraryService.
func NewLibraryService(store Store, derivatives *cache.DerivativeStore, build domain.DriverBuilder, resolver domain.PathResolver, uploader *UploadService) *LibraryService {
	return &LibraryService{
		store:       store,
		derivatives: derivatives,
		build:       build,
		resolver:    resolver,
		uploader:    uploader,
	}
}

// GetFolderTree returns the full nested folder tree with recursive asset counts.
func (s *LibraryService) GetFolderTree(ctx context.Context) ([]*domain.FolderNode, error) {
	return s.store.GetFolderTree(ctx)
}

// CreateFolder creates a folder path (including missing intermediate segments).
func (s *LibraryService) CreateFolder(ctx context.Context, rawPath string) (*domain.FolderNode, error) {
	return s.store.CreateFolder(ctx, rawPath)
}

// RenameFolder renames a folder and updates descendant display paths and ltree labels.
func (s *LibraryService) RenameFolder(ctx context.Context, folderID, name string) (*domain.FolderNode, error) {
	return s.store.RenameFolder(ctx, folderID, name)
}

// DeleteFolder deletes a folder.
func (s *LibraryService) DeleteFolder(ctx context.Context, folderID string) error {
	return s.store.DeleteFolder(ctx, folderID)
}

// BatchTagFolder applies tags to every asset in a folder's ltree subtree.
func (s *LibraryService) BatchTagFolder(ctx context.Context, folderID string, addTags, removeTags []string) (int, error) {
	return s.store.BatchTagSubtree(ctx, folderID, addTags, removeTags)
}

// SyncFolderPhysicalPath aligns physical replica paths beneath a folder's display_path.
func (s *LibraryService) SyncFolderPhysicalPath(ctx context.Context, folderID string) (*SyncPhysicalResult, error) {
	if s.build == nil {
		return nil, fmt.Errorf("%w: storage driver builder is not configured", domain.ErrBadRequest)
	}
	assets, err := s.store.ListSubtreeAssets(ctx, folderID)
	if err != nil {
		return nil, err
	}
	endpoints, err := s.store.ListEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	epMap := make(map[string]domain.StorageEndpoint, len(endpoints))
	for _, ep := range endpoints {
		epMap[ep.ID] = ep
	}
	res := &SyncPhysicalResult{}
	for _, asset := range assets {
		if asset.FolderPath == nil || *asset.FolderPath == "" {
			res.SkippedReplicas += len(asset.Replicas)
			continue
		}
		dir := *asset.FolderPath
		for _, r := range asset.Replicas {
			ep, ok := epMap[r.EndpointID]
			if !ok || !ep.IsEnabled || r.Status != domain.ReplicaStatusHealthy {
				res.SkippedReplicas++
				continue
			}
			base := path.Base(r.StorageRelPath)
			desired := dir + "/" + base
			if r.StorageRelPath == desired {
				res.SkippedReplicas++
				continue
			}
			drv, err := s.build(ep)
			if err != nil {
				res.SkippedReplicas++
				continue
			}
			target := desired
			if s.resolver != nil {
				lookup := func(lctx context.Context, rel string) (string, bool, error) {
					return s.store.LookupStoragePathHash(lctx, ep.ID, rel)
				}
				resolved, _, err := s.resolver.ResolvePath(ctx, drv, desired, r.ExpectedBlake3, lookup)
				if err != nil {
					res.SkippedReplicas++
					continue
				}
				target = resolved
			}
			if target == r.StorageRelPath {
				res.SkippedReplicas++
				continue
			}
			rc, err := drv.Open(ctx, r.StorageRelPath)
			if err != nil {
				res.SkippedReplicas++
				continue
			}
			contentType := asset.MimeType
			if r.ComponentType == domain.ComponentLiveVideo && asset.LiveVideoMimeType != nil {
				contentType = *asset.LiveVideoMimeType
			}
			putErr := drv.Put(ctx, target, rc, r.ExpectedSize, contentType)
			_ = rc.Close()
			if putErr != nil {
				res.SkippedReplicas++
				continue
			}
			if err := s.store.UpdateReplicaPath(ctx, r.ID, target); err != nil {
				res.SkippedReplicas++
				continue
			}
			_ = s.store.UpdateAssetRelPath(ctx, asset.ID, r.ComponentType, target)
			if err := drv.Delete(ctx, r.StorageRelPath); err != nil {
				slog.Warn("delete old replica path after sync failed", "path", r.StorageRelPath, "err", err)
			}
			res.SyncedReplicas++
		}
	}
	return res, nil
}

// ListTags returns all tags with usage counts.
func (s *LibraryService) ListTags(ctx context.Context) ([]domain.Tag, error) {
	return s.store.ListTags(ctx)
}

// CreateTag creates a new tag.
func (s *LibraryService) CreateTag(ctx context.Context, name string) (*domain.Tag, error) {
	return s.store.CreateTag(ctx, name)
}

// DeleteTag removes a tag by ID.
func (s *LibraryService) DeleteTag(ctx context.Context, tagID string) error {
	return s.store.DeleteTag(ctx, tagID)
}

// ListUploadSources returns distinct upload_source labels.
func (s *LibraryService) ListUploadSources(ctx context.Context) ([]string, error) {
	return s.store.ListUploadSources(ctx)
}

// ListAssets queries assets with multi-dimensional filters.
func (s *LibraryService) ListAssets(ctx context.Context, filter domain.AssetFilter) ([]domain.Asset, int, error) {
	return s.store.ListAssets(ctx, filter)
}

// GetAsset fetches one hydrated asset.
func (s *LibraryService) GetAsset(ctx context.Context, assetID string) (*domain.Asset, error) {
	return s.store.GetAsset(ctx, assetID)
}

// UpdateAsset applies partial metadata updates and triggers Public Edge sync if published.
func (s *LibraryService) UpdateAsset(ctx context.Context, assetID string, fields repo.UpdateAssetFields) (*domain.Asset, error) {
	if fields.UploadSource != nil {
		trimmed := strings.TrimSpace(*fields.UploadSource)
		fields.UploadSource = &trimmed
	}
	updated, err := s.store.UpdateAsset(ctx, assetID, fields)
	if err != nil {
		return nil, err
	}
	if fields.IsPublic != nil && *fields.IsPublic && s.uploader != nil {
		_ = s.uploader.SyncAssetToPublicEdge(ctx, updated.ID, nil)
		return s.store.GetAsset(ctx, updated.ID)
	}
	return updated, nil
}

// DeleteAsset removes the database record, cached derivatives, and best-effort physical replicas.
func (s *LibraryService) DeleteAsset(ctx context.Context, assetID string) error {
	asset, err := s.store.GetAsset(ctx, assetID)
	if err != nil {
		return err
	}
	if err := s.store.DeleteAsset(ctx, assetID); err != nil {
		return err
	}
	if s.derivatives != nil {
		_ = s.derivatives.DeleteAsset(assetID)
	}
	if s.build != nil && len(asset.Replicas) > 0 {
		endpoints, err := s.store.ListEndpoints(ctx)
		if err == nil {
			epMap := make(map[string]domain.StorageEndpoint, len(endpoints))
			for _, ep := range endpoints {
				epMap[ep.ID] = ep
			}
			for _, r := range asset.Replicas {
				ep, ok := epMap[r.EndpointID]
				if !ok || !ep.IsEnabled {
					continue
				}
				if drv, err := s.build(ep); err == nil {
					_ = drv.Delete(ctx, r.StorageRelPath)
				}
			}
		}
	}
	return nil
}

// BatchTagAssets updates tags on multiple assets.
func (s *LibraryService) BatchTagAssets(ctx context.Context, assetIDs, addTags, removeTags []string) (int, error) {
	return s.store.BatchTagAssets(ctx, assetIDs, addTags, removeTags)
}

// BatchUpdateAssets updates public flag, folder assignment, or upload_source across multiple assets.
func (s *LibraryService) BatchUpdateAssets(ctx context.Context, assetIDs []string, isPublic *bool, folderID *string, setFolder bool, uploadSource *string) (int, error) {
	affected, err := s.store.BatchUpdateAssets(ctx, assetIDs, isPublic, folderID, setFolder, uploadSource)
	if err != nil {
		return 0, err
	}
	if isPublic != nil && *isPublic && s.uploader != nil {
		for _, id := range assetIDs {
			_ = s.uploader.SyncAssetToPublicEdge(ctx, id, nil)
		}
	}
	return affected, nil
}
