package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
)

// PublicShareInfo mirrors the OpenAPI PublicShareInfo schema.
type PublicShareInfo struct {
	Token                  string                    `json:"token"`
	Title                  string                    `json:"title"`
	SourceType             domain.ShareSourceType    `json:"source_type"`
	FolderPath             *string                   `json:"folder_path,omitempty"`
	RequiresPassword       bool                      `json:"requires_password"`
	Unlocked               bool                      `json:"unlocked"`
	ExpiresAt              *time.Time                `json:"expires_at,omitempty"`
	AllowOriginal          bool                      `json:"allow_original"`
	AllowDownload          bool                      `json:"allow_download"`
	EnableVisibleWatermark bool                      `json:"enable_visible_watermark"`
	EnableBlindWatermark   bool                      `json:"enable_blind_watermark"`
	AssetCount             int                       `json:"asset_count"`
	Subfolders             []domain.SubfolderSummary `json:"subfolders"`
}

// CreateShareInput carries share creation fields.
type CreateShareInput struct {
	Title                  string
	Remark                 string
	SourceType             domain.ShareSourceType
	FolderID               *string
	FolderMode             *domain.ShareFolderMode
	AlbumID                *string
	AssetIDs               []string
	Password               *string
	ExpiresAt              *time.Time
	MaxViews               *int
	EnableVisibleWatermark bool
	WatermarkText          string
	EnableBlindWatermark   bool
	AllowOriginal          bool
	AllowDownload          bool
}

// ShareAlbumService manages virtual albums, public gallery projections, and share links.
type ShareAlbumService struct {
	store        Store
	shareCache   *cache.TTLCache[string]
	shareLimiter *cache.RateLimiter
	cfg          *config.Config
	uploader     *UploadService
}

// NewShareAlbumService constructs a ShareAlbumService.
func NewShareAlbumService(store Store, shareCache *cache.TTLCache[string], shareLimiter *cache.RateLimiter, cfg *config.Config, uploader *UploadService) *ShareAlbumService {
	return &ShareAlbumService{
		store:        store,
		shareCache:   shareCache,
		shareLimiter: shareLimiter,
		cfg:          cfg,
		uploader:     uploader,
	}
}

// ListAlbums lists all albums.
func (s *ShareAlbumService) ListAlbums(ctx context.Context) ([]domain.Album, error) {
	return s.store.ListAlbums(ctx, false)
}

// GetAlbumDetail returns an album and its hydrated assets.
func (s *ShareAlbumService) GetAlbumDetail(ctx context.Context, albumID string) (*domain.Album, []domain.Asset, error) {
	al, err := s.store.GetAlbum(ctx, albumID)
	if err != nil {
		return nil, nil, err
	}
	assets, err := s.store.ListAlbumAssets(ctx, al.ID)
	if err != nil {
		return nil, nil, err
	}
	return al, assets, nil
}

// CreateAlbum validates and inserts a virtual album.
func (s *ShareAlbumService) CreateAlbum(ctx context.Context, in domain.Album) (*domain.Album, error) {
	in.Slug = strings.TrimSpace(in.Slug)
	in.Title = strings.TrimSpace(in.Title)
	if in.Slug == "" || in.Title == "" {
		return nil, fmt.Errorf("%w: album slug and title are required", domain.ErrBadRequest)
	}
	return s.store.CreateAlbum(ctx, in)
}

// UpdateAlbum updates a virtual album and syncs public edge derivatives when public.
func (s *ShareAlbumService) UpdateAlbum(ctx context.Context, in domain.Album) (*domain.Album, error) {
	in.Slug = strings.TrimSpace(in.Slug)
	in.Title = strings.TrimSpace(in.Title)
	if in.Slug == "" || in.Title == "" {
		return nil, fmt.Errorf("%w: album slug and title are required", domain.ErrBadRequest)
	}
	al, err := s.store.UpdateAlbum(ctx, in)
	if err != nil {
		return nil, err
	}
	if al.IsPublic && s.uploader != nil {
		if assets, err := s.store.ListAlbumAssets(ctx, al.ID); err == nil {
			var wm *domain.VisibleWatermarkOptions
			if al.EnableVisibleWatermark && al.WatermarkText != "" {
				wm = &domain.VisibleWatermarkOptions{Text: al.WatermarkText}
			}
			for _, a := range assets {
				_ = s.uploader.SyncAssetToPublicEdge(ctx, a.ID, wm)
			}
		}
	}
	return al, nil
}

// DeleteAlbum deletes an album by ID.
func (s *ShareAlbumService) DeleteAlbum(ctx context.Context, albumID string) error {
	return s.store.DeleteAlbum(ctx, albumID)
}

// AddAlbumItems appends assets to an album and syncs public edge derivatives when album is public.
func (s *ShareAlbumService) AddAlbumItems(ctx context.Context, albumID string, assetIDs []string) (int, error) {
	al, err := s.store.GetAlbum(ctx, albumID)
	if err != nil {
		return 0, err
	}
	added, err := s.store.AddAlbumItems(ctx, albumID, assetIDs)
	if err != nil {
		return 0, err
	}
	if al.IsPublic && s.uploader != nil {
		var wm *domain.VisibleWatermarkOptions
		if al.EnableVisibleWatermark && al.WatermarkText != "" {
			wm = &domain.VisibleWatermarkOptions{Text: al.WatermarkText}
		}
		for _, id := range assetIDs {
			_ = s.uploader.SyncAssetToPublicEdge(ctx, id, wm)
		}
	}
	return added, nil
}

// RemoveAlbumItems removes assets from an album.
func (s *ShareAlbumService) RemoveAlbumItems(ctx context.Context, albumID string, assetIDs []string) error {
	return s.store.RemoveAlbumItems(ctx, albumID, assetIDs)
}

type batchPublicAlbumStore interface {
	FindPublicAlbumsForAssets(ctx context.Context, assetIDs []string) (map[string]domain.Album, error)
}

// GetPublicGallery returns public albums and safe projected public assets.
func (s *ShareAlbumService) GetPublicGallery(ctx context.Context, mediaType *domain.MediaType, page, pageSize int) ([]domain.Album, []domain.PublicAsset, int, error) {
	albums, err := s.store.ListAlbums(ctx, true)
	if err != nil {
		return nil, nil, 0, err
	}
	assets, total, err := s.store.ListPublicGalleryAssets(ctx, mediaType, page, pageSize)
	if err != nil {
		return nil, nil, 0, err
	}
	var batchAlbums map[string]domain.Album
	if bs, ok := s.store.(batchPublicAlbumStore); ok && len(assets) > 0 {
		ids := make([]string, len(assets))
		for i, a := range assets {
			ids[i] = a.ID
		}
		if res, berr := bs.FindPublicAlbumsForAssets(ctx, ids); berr == nil {
			batchAlbums = res
		}
	}
	projected := make([]domain.PublicAsset, 0, len(assets))
	for _, a := range assets {
		allowOrig := false
		albumSlug := ""
		if batchAlbums != nil {
			if al, ok := batchAlbums[a.ID]; ok {
				allowOrig = al.AllowOriginal
				albumSlug = al.Slug
			}
		} else if al, err := s.store.FindPublicAlbumForAsset(ctx, a.ID, ""); err == nil && al != nil {
			allowOrig = al.AllowOriginal
			albumSlug = al.Slug
		}
		projected = append(projected, repo.PublicGalleryAssetProjection(a, albumSlug, allowOrig))
	}
	return albums, projected, total, nil
}

// GetPublicAlbum returns a public album and its safe projected assets.
func (s *ShareAlbumService) GetPublicAlbum(ctx context.Context, slug string) (*domain.Album, []domain.PublicAsset, error) {
	al, err := s.store.GetAlbumBySlug(ctx, slug, true)
	if err != nil {
		return nil, nil, err
	}
	assets, err := s.store.ListAlbumAssets(ctx, al.ID)
	if err != nil {
		return nil, nil, err
	}
	projected := make([]domain.PublicAsset, 0, len(assets))
	for _, a := range assets {
		projected = append(projected, repo.PublicGalleryAssetProjection(a, al.Slug, al.AllowOriginal))
	}
	return al, projected, nil
}

// ListShares returns all share links.
func (s *ShareAlbumService) ListShares(ctx context.Context) ([]domain.ShareLink, error) {
	return s.store.ListShares(ctx)
}

// GetShareDetail returns a share link and its recent access logs.
func (s *ShareAlbumService) GetShareDetail(ctx context.Context, shareID string) (*domain.ShareLink, []domain.ShareAccessLog, error) {
	sh, err := s.store.GetShareByID(ctx, shareID)
	if err != nil {
		return nil, nil, err
	}
	logs, err := s.store.ListShareAccessLogs(ctx, sh.ID, 50)
	if err != nil {
		return nil, nil, err
	}
	return sh, logs, nil
}

// CreateShare creates a share link, hashing any password and snapping folder items when SNAPSHOT.
func (s *ShareAlbumService) CreateShare(ctx context.Context, in CreateShareInput) (*domain.ShareLink, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fmt.Errorf("%w: share title is required", domain.ErrBadRequest)
	}
	switch in.SourceType {
	case domain.ShareSourceAssets:
		if len(in.AssetIDs) == 0 {
			return nil, fmt.Errorf("%w: asset_ids are required for ASSETS share", domain.ErrBadRequest)
		}
	case domain.ShareSourceAlbum:
		if in.AlbumID == nil || *in.AlbumID == "" {
			return nil, fmt.Errorf("%w: album_id is required for ALBUM share", domain.ErrBadRequest)
		}
	case domain.ShareSourceFolder:
		if in.FolderID == nil || *in.FolderID == "" {
			return nil, fmt.Errorf("%w: folder_id is required for FOLDER share", domain.ErrBadRequest)
		}
		if in.FolderMode == nil {
			dm := domain.ShareFolderDynamic
			in.FolderMode = &dm
		}
	default:
		return nil, fmt.Errorf("%w: unsupported share source_type", domain.ErrBadRequest)
	}
	if in.MaxViews != nil && *in.MaxViews <= 0 {
		return nil, fmt.Errorf("%w: max_views must be positive", domain.ErrBadRequest)
	}
	var passwordHash *string
	if in.Password != nil && *in.Password != "" {
		h, err := auth.HashPassword(*in.Password)
		if err != nil {
			return nil, err
		}
		passwordHash = &h
	}
	sh := domain.ShareLink{
		Title:                  title,
		Remark:                 strings.TrimSpace(in.Remark),
		SourceType:             in.SourceType,
		FolderID:               in.FolderID,
		FolderMode:             in.FolderMode,
		AlbumID:                in.AlbumID,
		PasswordHash:           passwordHash,
		ExpiresAt:              in.ExpiresAt,
		MaxViews:               in.MaxViews,
		EnableVisibleWatermark: in.EnableVisibleWatermark,
		WatermarkText:          strings.TrimSpace(in.WatermarkText),
		EnableBlindWatermark:   in.EnableBlindWatermark,
		AllowOriginal:          in.AllowOriginal,
		AllowDownload:          in.AllowDownload,
	}
	return s.store.CreateShare(ctx, sh, in.AssetIDs)
}

// UpdateShare updates mutable share properties.
func (s *ShareAlbumService) UpdateShare(ctx context.Context, shareID string, fields repo.UpdateShareFields) (*domain.ShareLink, error) {
	return s.store.UpdateShare(ctx, shareID, fields)
}

// DeleteShare deletes a share link.
func (s *ShareAlbumService) DeleteShare(ctx context.Context, shareID string) error {
	return s.store.DeleteShare(ctx, shareID)
}

// ValidatePublicShare verifies revocation, expiry, view limits, and unlock session state.
func (s *ShareAlbumService) ValidatePublicShare(ctx context.Context, token, unlockToken string) (*domain.ShareLink, bool, error) {
	sh, err := s.store.GetShareByToken(ctx, token)
	if err != nil {
		return nil, false, err
	}
	if sh.IsRevoked {
		return nil, false, domain.ErrShareExpired
	}
	if sh.ExpiresAt != nil && !time.Now().Before(*sh.ExpiresAt) {
		return nil, false, domain.ErrShareExpired
	}
	if sh.MaxViews != nil && sh.ViewCount >= *sh.MaxViews {
		return nil, false, domain.ErrShareExpired
	}
	unlocked := !sh.HasPassword
	if sh.HasPassword && unlockToken != "" && s.shareCache != nil {
		if expectedShareID, ok := s.shareCache.Get(shareUnlockCacheKey(token, unlockToken)); ok && expectedShareID == sh.ID {
			unlocked = true
		}
	}
	return sh, unlocked, nil
}

type atomicShareViewStore interface {
	ConsumeShareView(ctx context.Context, shareID string) (bool, error)
}

func (s *ShareAlbumService) consumeShareView(ctx context.Context, sh *domain.ShareLink) error {
	if atomicStore, ok := s.store.(atomicShareViewStore); ok {
		allowed, err := atomicStore.ConsumeShareView(ctx, sh.ID)
		if err != nil {
			return err
		}
		if !allowed {
			return domain.ErrShareExpired
		}
		return nil
	}
	if sh.MaxViews != nil && sh.ViewCount >= *sh.MaxViews {
		return domain.ErrShareExpired
	}
	return s.store.IncrementShareViewCount(ctx, sh.ID)
}

func shareViewInfoDedupKey(shareID, unlockToken, ip string) string {
	actor := strings.TrimSpace(unlockToken)
	if actor == "" {
		actor = strings.TrimSpace(ip)
	}
	return "share-info-viewed:" + shareID + ":" + actor
}

// GetPublicShareInfo returns metadata, unlock status, and subfolder summaries for a public share link.
func (s *ShareAlbumService) GetPublicShareInfo(ctx context.Context, token, unlockToken, ip, ua string) (*PublicShareInfo, error) {
	sh, unlocked, err := s.ValidatePublicShare(ctx, token, unlockToken)
	if err != nil {
		return nil, err
	}
	// Do not allow unauthenticated link-preview bots to exhaust max_views on password-protected shares.
	if unlocked {
		if err := s.consumeShareView(ctx, sh); err != nil {
			return nil, err
		}
		if s.shareCache != nil {
			s.shareCache.Set(shareViewInfoDedupKey(sh.ID, unlockToken, ip), sh.ID, 15*time.Second)
		}
		_ = s.store.AppendShareAccessLog(ctx, domain.ShareAccessLog{
			ShareID:   sh.ID,
			Action:    "VIEW",
			IPAddress: ip,
			UserAgent: ua,
		})
	}
	info := &PublicShareInfo{
		Token:                  sh.Token,
		Title:                  sh.Title,
		SourceType:             sh.SourceType,
		FolderPath:             sh.FolderPath,
		RequiresPassword:       sh.HasPassword,
		Unlocked:               unlocked,
		ExpiresAt:              sh.ExpiresAt,
		AllowOriginal:          sh.AllowOriginal,
		AllowDownload:          sh.AllowDownload,
		EnableVisibleWatermark: sh.EnableVisibleWatermark,
		EnableBlindWatermark:   sh.EnableBlindWatermark,
		AssetCount:             sh.AssetCount,
		Subfolders:             []domain.SubfolderSummary{},
	}
	if unlocked && sh.SourceType == domain.ShareSourceFolder {
		if _, _, subs, err := s.store.ListShareAssets(ctx, sh, nil, nil, 1, 1); err == nil {
			info.Subfolders = subs
		}
	}
	return info, nil
}

// UnlockPublicShare validates the share password with rate limiting and creates a session token.
func (s *ShareAlbumService) UnlockPublicShare(ctx context.Context, token, password, ip, ua string) (string, time.Duration, error) {
	ipKey := ip + ":" + token
	targetKey := "share-target:" + token
	if s.shareLimiter != nil {
		if !s.shareLimiter.Allow(ipKey) || !s.shareLimiter.Allow(targetKey) {
			return "", 0, domain.ErrRateLimited
		}
	}
	sh, _, err := s.ValidatePublicShare(ctx, token, "")
	if err != nil {
		return "", 0, err
	}
	if !sh.HasPassword {
		return "", 0, nil
	}
	if sh.PasswordHash == nil || !auth.VerifyPassword(*sh.PasswordHash, password) {
		return "", 0, domain.ErrUnauthorized
	}
	if s.shareLimiter != nil {
		s.shareLimiter.Reset(ipKey)
		s.shareLimiter.Reset(targetKey)
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", 0, err
	}
	unlockToken := base64.RawURLEncoding.EncodeToString(buf)
	ttl := 12 * time.Hour
	if s.cfg != nil && s.cfg.ShareUnlockTTL > 0 {
		ttl = s.cfg.ShareUnlockTTL
	}
	if s.shareCache != nil {
		s.shareCache.Set(shareUnlockCacheKey(token, unlockToken), sh.ID, ttl)
	}
	_ = s.store.AppendShareAccessLog(ctx, domain.ShareAccessLog{
		ShareID:   sh.ID,
		Action:    "UNLOCK",
		IPAddress: ip,
		UserAgent: ua,
	})
	return unlockToken, ttl, nil
}

// ListPublicShareAssets returns safe projected assets and subfolder counts for an unlocked share.
func (s *ShareAlbumService) ListPublicShareAssets(ctx context.Context, token, unlockToken, ip string, subfolder *string, mediaType *domain.MediaType, page, pageSize int) ([]domain.PublicAsset, int, []domain.SubfolderSummary, error) {
	sh, unlocked, err := s.ValidatePublicShare(ctx, token, unlockToken)
	if err != nil {
		return nil, 0, nil, err
	}
	if !unlocked {
		return nil, 0, nil, domain.ErrPasswordNeeded
	}
	// Consume a view if the caller bypassed GetPublicShareInfo and called /assets directly.
	dedupKey := shareViewInfoDedupKey(sh.ID, unlockToken, ip)
	alreadyCounted := false
	if s.shareCache != nil {
		if _, ok := s.shareCache.Get(dedupKey); ok {
			alreadyCounted = true
		}
	}
	if !alreadyCounted && page <= 1 {
		if err := s.consumeShareView(ctx, sh); err != nil {
			return nil, 0, nil, err
		}
		if s.shareCache != nil {
			s.shareCache.Set(dedupKey, sh.ID, 15*time.Second)
		}
	}
	assets, total, subfolders, err := s.store.ListShareAssets(ctx, sh, subfolder, mediaType, page, pageSize)
	if err != nil {
		return nil, 0, nil, err
	}
	rootPrefix := ""
	if sh.SourceType == domain.ShareSourceFolder && sh.FolderPath != nil {
		rootPrefix = *sh.FolderPath
	}
	out := make([]domain.PublicAsset, 0, len(assets))
	for _, a := range assets {
		var relPtr *string
		if a.FolderPath != nil {
			rel := *a.FolderPath
			if rootPrefix != "" {
				if rel == rootPrefix {
					rel = ""
				} else if strings.HasPrefix(rel, rootPrefix+"/") {
					rel = strings.TrimPrefix(rel, rootPrefix+"/")
				}
			}
			if rel != "" {
				relCopy := rel
				relPtr = &relCopy
			}
		}
		out = append(out, repo.PublicShareAssetProjection(a, sh.Token, sh.AllowOriginal, sh.AllowDownload, relPtr))
	}
	return out, total, subfolders, nil
}

// VerifyShareAsset checks share validity, unlock status, and membership before serving media.
func (s *ShareAlbumService) VerifyShareAsset(ctx context.Context, token, unlockToken, assetID string) (*domain.ShareLink, error) {
	sh, unlocked, err := s.ValidatePublicShare(ctx, token, unlockToken)
	if err != nil {
		return nil, err
	}
	if !unlocked {
		return nil, domain.ErrPasswordNeeded
	}
	ok, err := s.store.IsAssetInShare(ctx, sh, assetID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, domain.ErrNotFound
	}
	return sh, nil
}

// LogShareAccess writes an access log record (best-effort).
func (s *ShareAlbumService) LogShareAccess(ctx context.Context, shareID, action string, assetID *string, ip, ua string) {
	_ = s.store.AppendShareAccessLog(ctx, domain.ShareAccessLog{
		ShareID:   shareID,
		Action:    action,
		AssetID:   assetID,
		IPAddress: ip,
		UserAgent: ua,
	})
}

func shareUnlockCacheKey(shareToken, unlockToken string) string {
	return shareToken + ":" + unlockToken
}

// Ensure errors package usage remains explicit for future extensions.
var _ = errors.Is
