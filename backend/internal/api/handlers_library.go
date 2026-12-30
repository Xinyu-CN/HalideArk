package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
	"luminavault/backend/internal/service"
)

func (s *server) handleGetFolderTree(w http.ResponseWriter, r *http.Request) {
	tree, err := s.svc.Library.GetFolderTree(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tree)
}

func (s *server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	node, err := s.svc.Library.CreateFolder(r.Context(), req.Path)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, node)
}

func (s *server) handleRenameFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	node, err := s.svc.Library.RenameFolder(r.Context(), chi.URLParam(r, "folderId"), req.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *server) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Library.DeleteFolder(r.Context(), chi.URLParam(r, "folderId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleBatchTagFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AddTags    []string `json:"add_tags"`
		RemoveTags []string `json:"remove_tags"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	affected, err := s.svc.Library.BatchTagFolder(r.Context(), chi.URLParam(r, "folderId"), req.AddTags, req.RemoveTags)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"affected_assets": affected})
}

func (s *server) handleSyncFolderPhysical(w http.ResponseWriter, r *http.Request) {
	res, err := s.svc.Library.SyncFolderPhysicalPath(r.Context(), chi.URLParam(r, "folderId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleListUploadSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Library.ListUploadSources(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleListTags(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Library.ListTags(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateTag(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	tag, err := s.svc.Library.CreateTag(r.Context(), req.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, tag)
}

func (s *server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Library.DeleteTag(r.Context(), chi.URLParam(r, "tagId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handlePrecheckAssets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []service.PrecheckItem `json:"items"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	results, err := s.svc.Upload.Precheck(r.Context(), req.Items)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *server) handleCreateUploadBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UploadSource      string   `json:"upload_source"`
		FlattenCameraDirs bool     `json:"flatten_camera_dirs"`
		PolicyID          *string  `json:"policy_id"`
		EndpointIDs       []string `json:"endpoint_ids"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	batch, err := s.svc.Upload.CreateBatch(r.Context(), service.CreateBatchInput{
		UploadSource:      req.UploadSource,
		FlattenCameraDirs: req.FlattenCameraDirs,
		PolicyID:          req.PolicyID,
		EndpointIDs:       req.EndpointIDs,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, batch)
}

func (s *server) handleFinalizeUploadBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.svc.Upload.FinalizeBatch(r.Context(), chi.URLParam(r, "batchId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *server) handleUploadAsset(w http.ResponseWriter, r *http.Request) {
	maxBytes := int64(512 << 20)
	if s.cfg != nil && s.cfg.MaxUploadBytes > 0 {
		maxBytes = s.cfg.MaxUploadBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, domain.ErrBadRequest)
		return
	}

	var stagedPrimary *service.StagedUploadFile
	var stagedMotion *service.StagedUploadFile
	defer func() {
		stagedPrimary.Cleanup()
		stagedMotion.Cleanup()
	}()

	fields := make(map[string]string, 10)
	var in service.UploadInput
	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(perr, &maxBytesErr) {
				writeError(w, perr)
				return
			}
			writeError(w, domain.ErrBadRequest)
			return
		}
		formName := part.FormName()
		fileName := part.FileName()
		switch {
		case formName == "file" && fileName != "":
			stagedPrimary.Cleanup()
			staged, serr := s.svc.Upload.StageUploadPart(part, fileName, part.Header.Get("Content-Type"))
			_ = part.Close()
			if serr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(serr, &maxBytesErr) {
					writeError(w, serr)
					return
				}
				writeError(w, serr)
				return
			}
			stagedPrimary = staged
			in.StagedFile = staged
			in.Filename = fileName
			in.ContentType = part.Header.Get("Content-Type")
		case formName == "motion_file" && fileName != "":
			stagedMotion.Cleanup()
			staged, serr := s.svc.Upload.StageUploadPart(part, fileName, part.Header.Get("Content-Type"))
			_ = part.Close()
			if serr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(serr, &maxBytesErr) {
					writeError(w, serr)
					return
				}
				writeError(w, serr)
				return
			}
			stagedMotion = staged
			in.StagedMotionFile = staged
			in.MotionFilename = fileName
			in.MotionContentType = part.Header.Get("Content-Type")
		case formName != "" && fileName == "":
			raw, rerr := io.ReadAll(io.LimitReader(part, 64<<10))
			_ = part.Close()
			if rerr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(rerr, &maxBytesErr) {
					writeError(w, rerr)
					return
				}
				writeError(w, domain.ErrBadRequest)
				return
			}
			fields[formName] = string(raw)
		default:
			_ = part.Close()
		}
	}

	if stagedPrimary == nil || strings.TrimSpace(in.Filename) == "" {
		writeError(w, domain.ErrBadRequest)
		return
	}

	in.RelPath = fields["rel_path"]
	in.LivePhotoPairKey = fields["live_photo_pair_key"]
	in.LiveContentID = strings.TrimSpace(fields["live_content_id"])
	if v := strings.TrimSpace(fields["batch_id"]); v != "" {
		in.BatchID = &v
	}
	if v := strings.TrimSpace(fields["upload_source"]); v != "" {
		in.UploadSource = &v
	}
	if v := strings.TrimSpace(fields["flatten_camera_dirs"]); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			in.FlattenCameraDirs = &b
		}
	}
	if v := strings.TrimSpace(fields["policy_id"]); v != "" {
		in.PolicyID = &v
	}
	if v := strings.TrimSpace(fields["endpoint_ids"]); v != "" {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				in.EndpointIDs = append(in.EndpointIDs, id)
			}
		}
	}
	if v := strings.TrimSpace(fields["tags"]); v != "" {
		for _, tag := range strings.Split(v, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				in.Tags = append(in.Tags, tag)
			}
		}
	}
	if v := strings.TrimSpace(fields["is_public"]); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			in.IsPublic = b
		}
	}

	asset, err := s.svc.Upload.Upload(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}

func (s *server) handleListAssets(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	pageSize := queryInt(r, "page_size", 60)
	filter := domain.AssetFilter{
		FolderID:          queryOptionalString(r, "folder_id"),
		IncludeSubfolders: r.URL.Query().Get("include_subfolders") == "true",
		UploadSource:      queryOptionalString(r, "upload_source"),
		CameraModel:       queryOptionalString(r, "camera_model"),
		LensModel:         queryOptionalString(r, "lens_model"),
		FocalMin:          queryOptionalFloat(r, "focal_min"),
		FocalMax:          queryOptionalFloat(r, "focal_max"),
		ISOMin:            queryOptionalInt(r, "iso_min"),
		ISOMax:            queryOptionalInt(r, "iso_max"),
		CapturedFrom:      queryOptionalTime(r, "captured_from"),
		CapturedTo:        queryOptionalTime(r, "captured_to"),
		Query:             queryOptionalString(r, "q"),
		IsPublic:          queryOptionalBool(r, "is_public"),
		Page:              page,
		PageSize:          pageSize,
	}
	if mt := queryOptionalString(r, "media_type"); mt != nil {
		v := domain.MediaType(*mt)
		filter.MediaType = &v
	}
	if tagsRaw := strings.TrimSpace(r.URL.Query().Get("tags")); tagsRaw != "" {
		for _, t := range strings.Split(tagsRaw, ",") {
			if t = strings.TrimSpace(t); t != "" {
				filter.Tags = append(filter.Tags, t)
			}
		}
	}
	items, total, err := s.svc.Library.ListAssets(r.Context(), filter)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (s *server) handleBatchTagAssets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AssetIDs   []string `json:"asset_ids"`
		AddTags    []string `json:"add_tags"`
		RemoveTags []string `json:"remove_tags"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	affected, err := s.svc.Library.BatchTagAssets(r.Context(), req.AssetIDs, req.AddTags, req.RemoveTags)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"affected_assets": affected})
}

func (s *server) handleBatchUpdateAssets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AssetIDs     []string              `json:"asset_ids"`
		IsPublic     *bool                 `json:"is_public"`
		FolderID     nullableField[string] `json:"folder_id"`
		UploadSource *string               `json:"upload_source"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	affected, err := s.svc.Library.BatchUpdateAssets(r.Context(), req.AssetIDs, req.IsPublic, req.FolderID.Value, req.FolderID.Set, req.UploadSource)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"affected_assets": affected})
}

func (s *server) handleGetAsset(w http.ResponseWriter, r *http.Request) {
	asset, err := s.svc.Library.GetAsset(r.Context(), chi.URLParam(r, "assetId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, asset)
}

func (s *server) handleUpdateAsset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title        *string               `json:"title"`
		Description  *string               `json:"description"`
		UploadSource *string               `json:"upload_source"`
		FolderID     nullableField[string] `json:"folder_id"`
		IsPublic     *bool                 `json:"is_public"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	asset, err := s.svc.Library.UpdateAsset(r.Context(), chi.URLParam(r, "assetId"), repo.UpdateAssetFields{
		Title:        req.Title,
		Description:  req.Description,
		UploadSource: req.UploadSource,
		SetFolder:    req.FolderID.Set,
		FolderID:     req.FolderID.Value,
		IsPublic:     req.IsPublic,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, asset)
}

func (s *server) handleDeleteAsset(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Library.DeleteAsset(r.Context(), chi.URLParam(r, "assetId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleGetAssetThumb(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Media.ServeAdminThumb(r.Context(), w, r, chi.URLParam(r, "assetId")); err != nil {
		writeError(w, err)
	}
}

func (s *server) handleGetAssetMedia(w http.ResponseWriter, r *http.Request) {
	variant := domain.MediaVariant(strings.TrimSpace(r.URL.Query().Get("variant")))
	component := domain.ComponentType(strings.TrimSpace(r.URL.Query().Get("component")))
	download, _ := strconv.ParseBool(r.URL.Query().Get("download"))
	if err := s.svc.Media.ServeAdminMedia(r.Context(), w, r, service.MediaRequest{
		AssetID:   chi.URLParam(r, "assetId"),
		Variant:   variant,
		Component: component,
		Download:  download,
		IPAddress: s.clientIP(r),
		UserAgent: r.UserAgent(),
	}); err != nil {
		writeError(w, err)
	}
}

func (s *server) handleMintSignedMediaURL(w http.ResponseWriter, r *http.Request) {
	assetID := chi.URLParam(r, "assetId")
	asset, err := s.svc.Library.GetAsset(r.Context(), assetID)
	if err != nil {
		writeError(w, err)
		return
	}
	component := domain.ComponentType(strings.TrimSpace(r.URL.Query().Get("component")))
	if component == "" {
		component = domain.ComponentPrimary
	}
	if component != domain.ComponentPrimary && component != domain.ComponentLiveVideo {
		writeError(w, domain.ErrBadRequest)
		return
	}
	variant := domain.MediaVariant(strings.TrimSpace(r.URL.Query().Get("variant")))
	if variant == "" {
		variant = domain.MediaVariantPreview
	}
	if variant != domain.MediaVariantPreview && variant != domain.MediaVariantOriginal && variant != domain.MediaVariantPoster {
		writeError(w, domain.ErrBadRequest)
		return
	}
	download, _ := strconv.ParseBool(r.URL.Query().Get("download"))
	ttlSec := max(60, min(3600, queryInt(r, "ttl", 900)))
	signedURL, expiresAt := s.svc.Media.MintSignedStreamURL(asset.ID, component, variant, download, time.Duration(ttlSec)*time.Second)
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"url":        signedURL,
		"expires_at": expiresAt,
	})
}

func (s *server) handleGetSignedMediaStream(w http.ResponseWriter, r *http.Request) {
	assetID := chi.URLParam(r, "assetId")
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["sig"]) != 1 || len(q["exp"]) != 1 || len(q["component"]) > 1 || len(q["variant"]) > 1 || len(q["download"]) > 1 {
		writeError(w, domain.ErrForbidden)
		return
	}
	component := domain.ComponentType(q.Get("component"))
	variant := domain.MediaVariant(q.Get("variant"))
	download := q.Get("download") == "true"
	if q.Has("download") && q.Get("download") != strconv.FormatBool(download) {
		writeError(w, domain.ErrForbidden)
		return
	}
	expUnix, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if err != nil || strconv.FormatInt(expUnix, 10) != q.Get("exp") ||
		!s.svc.Media.VerifySignedStreamParams(assetID, component, variant, download, expUnix, q.Get("sig")) {
		writeError(w, domain.ErrForbidden)
		return
	}
	if err := s.svc.Media.ServeAdminMedia(r.Context(), w, r, service.MediaRequest{
		AssetID:   assetID,
		Variant:   variant,
		Component: component,
		Download:  download,
		IPAddress: s.clientIP(r),
		UserAgent: r.UserAgent(),
	}); err != nil {
		writeError(w, err)
	}
}
