package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
	"luminavault/backend/internal/service"
)

type albumInput struct {
	Slug                   string  `json:"slug"`
	Title                  string  `json:"title"`
	Description            string  `json:"description"`
	CoverAssetID           *string `json:"cover_asset_id"`
	IsPublic               bool    `json:"is_public"`
	AllowOriginal          bool    `json:"allow_original"`
	EnableVisibleWatermark bool    `json:"enable_visible_watermark"`
	WatermarkText          string  `json:"watermark_text"`
	SortOrder              int     `json:"sort_order"`
}

func (s *server) handleListAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.svc.ShareAlbum.ListAlbums(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, albums)
}

func (s *server) handleCreateAlbum(w http.ResponseWriter, r *http.Request) {
	var req albumInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	al, err := s.svc.ShareAlbum.CreateAlbum(r.Context(), domain.Album{
		Slug:                   req.Slug,
		Title:                  req.Title,
		Description:            req.Description,
		CoverAssetID:           req.CoverAssetID,
		IsPublic:               req.IsPublic,
		AllowOriginal:          req.AllowOriginal,
		EnableVisibleWatermark: req.EnableVisibleWatermark,
		WatermarkText:          req.WatermarkText,
		SortOrder:              req.SortOrder,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, al)
}

func (s *server) handleGetAlbum(w http.ResponseWriter, r *http.Request) {
	al, assets, err := s.svc.ShareAlbum.GetAlbumDetail(r.Context(), chi.URLParam(r, "albumId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"album": al, "assets": assets})
}

func (s *server) handleUpdateAlbum(w http.ResponseWriter, r *http.Request) {
	var req albumInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	al, err := s.svc.ShareAlbum.UpdateAlbum(r.Context(), domain.Album{
		ID:                     chi.URLParam(r, "albumId"),
		Slug:                   req.Slug,
		Title:                  req.Title,
		Description:            req.Description,
		CoverAssetID:           req.CoverAssetID,
		IsPublic:               req.IsPublic,
		AllowOriginal:          req.AllowOriginal,
		EnableVisibleWatermark: req.EnableVisibleWatermark,
		WatermarkText:          req.WatermarkText,
		SortOrder:              req.SortOrder,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, al)
}

func (s *server) handleDeleteAlbum(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.ShareAlbum.DeleteAlbum(r.Context(), chi.URLParam(r, "albumId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleAddAlbumItems(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AssetIDs []string `json:"asset_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	added, err := s.svc.ShareAlbum.AddAlbumItems(r.Context(), chi.URLParam(r, "albumId"), req.AssetIDs)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"added": added})
}

func (s *server) handleRemoveAlbumItems(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AssetIDs []string `json:"asset_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if err := s.svc.ShareAlbum.RemoveAlbumItems(r.Context(), chi.URLParam(r, "albumId"), req.AssetIDs); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleGetPublicGallery(w http.ResponseWriter, r *http.Request) {
	var mt *domain.MediaType
	if raw := queryOptionalString(r, "media_type"); raw != nil {
		v := domain.MediaType(*raw)
		mt = &v
	}
	albums, assets, total, err := s.svc.ShareAlbum.GetPublicGallery(r.Context(), mt, queryInt(r, "page", 1), queryInt(r, "page_size", 60))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"albums": albums,
		"assets": assets,
		"total":  total,
	})
}

func (s *server) handleGetPublicAlbum(w http.ResponseWriter, r *http.Request) {
	al, assets, err := s.svc.ShareAlbum.GetPublicAlbum(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"album": al, "assets": assets})
}

func (s *server) handleGetPublicAssetThumb(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Media.ServePublicThumb(r.Context(), w, r, chi.URLParam(r, "assetId")); err != nil {
		writeError(w, err)
	}
}

func (s *server) handleGetPublicAssetMedia(w http.ResponseWriter, r *http.Request) {
	component := domain.ComponentType(strings.TrimSpace(r.URL.Query().Get("component")))
	download, _ := strconv.ParseBool(r.URL.Query().Get("download"))
	if err := s.svc.Media.ServePublicMedia(r.Context(), w, r, service.MediaRequest{
		AssetID:   chi.URLParam(r, "assetId"),
		Component: component,
		Download:  download,
		AlbumSlug: strings.TrimSpace(r.URL.Query().Get("album")),
		IPAddress: s.clientIP(r),
		UserAgent: r.UserAgent(),
	}); err != nil {
		writeError(w, err)
	}
}

type shareCreateRequest struct {
	Title                  string                  `json:"title"`
	Remark                 string                  `json:"remark"`
	SourceType             domain.ShareSourceType  `json:"source_type"`
	FolderID               *string                 `json:"folder_id"`
	FolderMode             *domain.ShareFolderMode `json:"folder_mode"`
	AlbumID                *string                 `json:"album_id"`
	AssetIDs               []string                `json:"asset_ids"`
	Password               *string                 `json:"password"`
	ExpiresAt              *time.Time              `json:"expires_at"`
	MaxViews               *int                    `json:"max_views"`
	EnableVisibleWatermark *bool                   `json:"enable_visible_watermark"`
	WatermarkText          string                  `json:"watermark_text"`
	EnableBlindWatermark   *bool                   `json:"enable_blind_watermark"`
	AllowOriginal          bool                    `json:"allow_original"`
	AllowDownload          *bool                   `json:"allow_download"`
}

func (s *server) handleListShares(w http.ResponseWriter, r *http.Request) {
	shares, err := s.svc.ShareAlbum.ListShares(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, shares)
}

func (s *server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	var req shareCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	vis := true
	if req.EnableVisibleWatermark != nil {
		vis = *req.EnableVisibleWatermark
	}
	blind := true
	if req.EnableBlindWatermark != nil {
		blind = *req.EnableBlindWatermark
	}
	dl := true
	if req.AllowDownload != nil {
		dl = *req.AllowDownload
	}
	sh, err := s.svc.ShareAlbum.CreateShare(r.Context(), service.CreateShareInput{
		Title:                  req.Title,
		Remark:                 req.Remark,
		SourceType:             req.SourceType,
		FolderID:               req.FolderID,
		FolderMode:             req.FolderMode,
		AlbumID:                req.AlbumID,
		AssetIDs:               req.AssetIDs,
		Password:               req.Password,
		ExpiresAt:              req.ExpiresAt,
		MaxViews:               req.MaxViews,
		EnableVisibleWatermark: vis,
		WatermarkText:          req.WatermarkText,
		EnableBlindWatermark:   blind,
		AllowOriginal:          req.AllowOriginal,
		AllowDownload:          dl,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sh)
}

func (s *server) handleGetShareDetail(w http.ResponseWriter, r *http.Request) {
	sh, logs, err := s.svc.ShareAlbum.GetShareDetail(r.Context(), chi.URLParam(r, "shareId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"share": sh, "access_logs": logs})
}

func (s *server) handleUpdateShare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title         *string                  `json:"title"`
		Remark        *string                  `json:"remark"`
		IsRevoked     *bool                    `json:"is_revoked"`
		ExpiresAt     nullableField[time.Time] `json:"expires_at"`
		MaxViews      nullableField[int]       `json:"max_views"`
		AllowOriginal *bool                    `json:"allow_original"`
		AllowDownload *bool                    `json:"allow_download"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	sh, err := s.svc.ShareAlbum.UpdateShare(r.Context(), chi.URLParam(r, "shareId"), repo.UpdateShareFields{
		Title:         req.Title,
		Remark:        req.Remark,
		IsRevoked:     req.IsRevoked,
		SetExpiresAt:  req.ExpiresAt.Set,
		ExpiresAt:     req.ExpiresAt.Value,
		SetMaxViews:   req.MaxViews.Set,
		MaxViews:      req.MaxViews.Value,
		AllowOriginal: req.AllowOriginal,
		AllowDownload: req.AllowDownload,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sh)
}

func (s *server) handleDeleteShare(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.ShareAlbum.DeleteShare(r.Context(), chi.URLParam(r, "shareId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleGetPublicShareInfo(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	unlock := auth.ExtractShareUnlockToken(r, token)
	info, err := s.svc.ShareAlbum.GetPublicShareInfo(r.Context(), token, unlock, s.clientIP(r), r.UserAgent())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *server) handleUnlockPublicShare(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	unlockToken, ttl, err := s.svc.ShareAlbum.UnlockPublicShare(r.Context(), token, req.Password, s.clientIP(r), r.UserAgent())
	if err != nil {
		writeError(w, err)
		return
	}
	if unlockToken != "" {
		auth.SetShareCookie(w, token, unlockToken, ttl, s.cfg.CookieSecure)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"unlocked":     true,
		"unlock_token": unlockToken,
	})
}

func (s *server) handleListPublicShareAssets(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	unlock := auth.ExtractShareUnlockToken(r, token)
	var mt *domain.MediaType
	if raw := queryOptionalString(r, "media_type"); raw != nil {
		v := domain.MediaType(*raw)
		mt = &v
	}
	items, total, subfolders, err := s.svc.ShareAlbum.ListPublicShareAssets(
		r.Context(), token, unlock, s.clientIP(r),
		queryOptionalString(r, "subfolder"), mt,
		queryInt(r, "page", 1), queryInt(r, "page_size", 60),
	)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"total":      total,
		"subfolders": subfolders,
	})
}

func (s *server) handleGetPublicShareAssetThumb(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	unlock := auth.ExtractShareUnlockToken(r, token)
	if err := s.svc.Media.ServeShareThumb(r.Context(), w, r, token, unlock, chi.URLParam(r, "assetId")); err != nil {
		writeError(w, err)
	}
}

func (s *server) handleGetPublicShareAssetMedia(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	unlock := auth.ExtractShareUnlockToken(r, token)
	component := domain.ComponentType(strings.TrimSpace(r.URL.Query().Get("component")))
	download, _ := strconv.ParseBool(r.URL.Query().Get("download"))
	if err := s.svc.Media.ServeShareMedia(r.Context(), w, r, token, unlock, service.MediaRequest{
		AssetID:   chi.URLParam(r, "assetId"),
		Component: component,
		Download:  download,
		IPAddress: s.clientIP(r),
		UserAgent: r.UserAgent(),
	}); err != nil {
		writeError(w, err)
	}
}

func (s *server) handleExtractWatermark(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, err)
			return
		}
		writeError(w, domain.ErrBadRequest)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, domain.ErrBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64<<20))
	if err != nil {
		writeError(w, domain.ErrBadRequest)
		return
	}
	res, err := s.svc.Watermark.ExtractAndTrace(r.Context(), data, s.clientIP(r), r.UserAgent())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
