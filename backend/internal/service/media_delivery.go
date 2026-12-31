package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
)

// MediaRequest describes a media delivery call independent of HTTP routing.
type MediaRequest struct {
	AssetID   string
	Variant   domain.MediaVariant
	Component domain.ComponentType
	Download  bool
	AlbumSlug string
	IPAddress string
	UserAgent string
}

type renderedImageResult struct {
	data        []byte
	contentType string
}

type renderFlightCall struct {
	done chan struct{}
	res  renderedImageResult
	err  error
}

type renderFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*renderFlightCall
}

func (g *renderFlightGroup) do(key string, fn func() (renderedImageResult, error)) (renderedImageResult, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*renderFlightCall)
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done
		return c.res, c.err
	}
	c := &renderFlightCall{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	c.res, c.err = fn()

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
	close(c.done)
	return c.res, c.err
}

// MediaDeliveryService enforces strict traffic isolation between private originals,
// Public Edge CDN derivatives, and dynamically blind-watermarked share derivatives.
type MediaDeliveryService struct {
	cfg         *config.Config
	store       Store
	media       domain.MediaProcessor
	build       domain.DriverBuilder
	derivatives *cache.DerivativeStore
	shareLRU    *cache.DiskLRU
	shares      *ShareAlbumService
	renderGroup renderFlightGroup
}

// NewMediaDeliveryService constructs a MediaDeliveryService.
func NewMediaDeliveryService(d Dependencies, shares *ShareAlbumService) *MediaDeliveryService {
	return &MediaDeliveryService{
		cfg:         d.Config,
		store:       d.Store,
		media:       d.MediaProcessor,
		build:       d.DriverBuilder,
		derivatives: d.Derivatives,
		shareLRU:    d.ShareLRU,
		shares:      shares,
	}
}

func normalizeSignedStreamTarget(component domain.ComponentType, variant domain.MediaVariant) (domain.ComponentType, domain.MediaVariant) {
	if component == "" {
		component = domain.ComponentPrimary
	}
	if variant == "" {
		variant = domain.MediaVariantPreview
	}
	return component, variant
}

func (s *MediaDeliveryService) computeStreamHMAC(assetID string, component domain.ComponentType, variant domain.MediaVariant, download bool, expUnix int64) ([]byte, bool) {
	if s.cfg == nil || s.cfg.JWTSecret == "" || assetID == "" {
		return nil, false
	}
	// Derive a domain-separated subkey so signed media URLs never reuse the raw JWT key.
	kdf := hmac.New(sha256.New, []byte(s.cfg.JWTSecret))
	_, _ = kdf.Write([]byte("halideark-stream-hmac-v1"))
	streamKey := kdf.Sum(nil)

	component, variant = normalizeSignedStreamTarget(component, variant)
	payload := fmt.Sprintf("%s|%s|%s|%t|%d", assetID, component, variant, download, expUnix)
	mac := hmac.New(sha256.New, streamKey)
	_, _ = mac.Write([]byte(payload))
	return mac.Sum(nil), true
}

func formatContentDisposition(filename string) string {
	clean := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return -1
		}
		return r
	}, filename)
	if clean == "" {
		clean = "download"
	}
	var ascii strings.Builder
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		if c >= 0x20 && c < 0x7f && c != '"' && c != '\\' && c != ';' {
			ascii.WriteByte(c)
		} else {
			ascii.WriteByte('_')
		}
	}
	fallback := strings.TrimSpace(ascii.String())
	if fallback == "" {
		fallback = "download"
	}
	encoded := url.PathEscape(clean)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, encoded)
}

// MintSignedStreamURL creates a short-lived HMAC-SHA256 signed media stream URL suitable for
// iOS AVPlayer and AVURLAsset range requests without custom Authorization headers.
func (s *MediaDeliveryService) MintSignedStreamURL(assetID string, component domain.ComponentType, variant domain.MediaVariant, download bool, ttl time.Duration) (string, time.Time) {
	if ttl <= 0 {
		ttl = 900 * time.Second
	}
	ttl = max(time.Minute, min(time.Hour, ttl))
	component, variant = normalizeSignedStreamTarget(component, variant)
	expiresAt := time.Now().UTC().Add(ttl).Truncate(time.Second)
	expUnix := expiresAt.Unix()
	sum, _ := s.computeStreamHMAC(assetID, component, variant, download, expUnix)
	sigHex := hex.EncodeToString(sum)
	q := url.Values{}
	q.Set("component", string(component))
	q.Set("variant", string(variant))
	q.Set("download", strconv.FormatBool(download))
	q.Set("exp", strconv.FormatInt(expUnix, 10))
	q.Set("sig", sigHex)
	signedURL := fmt.Sprintf("/api/v1/media/stream/%s?%s", url.PathEscape(assetID), q.Encode())
	return signedURL, expiresAt
}

// VerifySignedStreamParams validates expiry and constant-time HMAC-SHA256 signature for a signed media stream request.
func (s *MediaDeliveryService) VerifySignedStreamParams(assetID string, component domain.ComponentType, variant domain.MediaVariant, download bool, expUnix int64, sigHex string) bool {
	if len(sigHex) != 2*sha256.Size || time.Now().Unix() >= expUnix {
		return false
	}
	gotSig, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	expectedSig, ok := s.computeStreamHMAC(assetID, component, variant, download, expUnix)
	if !ok {
		return false
	}
	return hmac.Equal(gotSig, expectedSig)
}

// ServeAdminThumb serves the local 600px WebP thumbnail (or video poster) to the authenticated admin.
func (s *MediaDeliveryService) ServeAdminThumb(ctx context.Context, w http.ResponseWriter, r *http.Request, assetID string) error {
	asset, err := s.store.GetAsset(ctx, assetID)
	if err != nil {
		return err
	}
	return s.serveLocalThumb(w, r, asset, "private, max-age=300")
}

// ServeAdminMedia delivers previews, posters, Live Photo videos, or originals to the authenticated admin.
func (s *MediaDeliveryService) ServeAdminMedia(ctx context.Context, w http.ResponseWriter, r *http.Request, req MediaRequest) error {
	asset, err := s.store.GetAsset(ctx, req.AssetID)
	if err != nil {
		return err
	}
	if req.Variant == "" {
		req.Variant = domain.MediaVariantPreview
	}
	if req.Component == "" {
		req.Component = domain.ComponentPrimary
	}
	if req.Variant == domain.MediaVariantPoster {
		return s.serveDerivative(w, r, asset.ID, cache.DerivativePoster, "image/webp", "private, max-age=300", false, asset.OriginalFilename+".webp")
	}
	if req.Variant == domain.MediaVariantOriginal || req.Component == domain.ComponentLiveVideo || asset.MediaType == domain.MediaTypeVideo {
		return s.streamOriginal(ctx, w, r, asset, req.Component, req.Download, "private, no-store")
	}
	// Default preview variant for photos/Live Photos: prefer 2048px WebP derivative.
	err = s.serveDerivative(w, r, asset.ID, cache.DerivativePreview, "image/webp", "private, max-age=300", req.Download, asset.OriginalFilename+".webp")
	if errors.Is(err, cache.ErrDerivativeMissing) || errors.Is(err, domain.ErrNotFound) {
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentPrimary, req.Download, "private, no-store")
	}
	return err
}

// ServePublicThumb serves a public gallery thumbnail, redirecting to the Public Edge CDN when configured.
func (s *MediaDeliveryService) ServePublicThumb(ctx context.Context, w http.ResponseWriter, r *http.Request, assetID string) error {
	asset, _, err := s.authorizePublicAsset(ctx, assetID, "")
	if err != nil {
		return err
	}
	if asset.PublicEdgeThumbURL != nil && *asset.PublicEdgeThumbURL != "" {
		w.Header().Set("Cache-Control", "public, max-age=300")
		http.Redirect(w, r, *asset.PublicEdgeThumbURL, http.StatusFound)
		return nil
	}
	return s.serveLocalThumb(w, r, asset, "public, max-age=3600")
}

// ServePublicMedia serves public previews (or authorized originals/videos) with strict original blocking.
func (s *MediaDeliveryService) ServePublicMedia(ctx context.Context, w http.ResponseWriter, r *http.Request, req MediaRequest) error {
	asset, album, err := s.authorizePublicAsset(ctx, req.AssetID, req.AlbumSlug)
	if err != nil {
		return err
	}
	if req.Component == "" {
		req.Component = domain.ComponentPrimary
	}
	allowOriginal := album != nil && album.AllowOriginal

	// Videos and Live Photo motion clips are never transcoded and never have frame watermarks burned in.
	if req.Component == domain.ComponentLiveVideo {
		if asset.MediaType != domain.MediaTypeLivePhoto {
			return domain.ErrNotFound
		}
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentLiveVideo, false, "public, max-age=300")
	}
	if asset.MediaType == domain.MediaTypeVideo {
		if req.Download && !allowOriginal {
			return domain.ErrForbidden
		}
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentPrimary, req.Download, "public, max-age=300")
	}

	// Block unauthorized original photo downloads or explicit original requests.
	if (req.Download || req.Variant == domain.MediaVariantOriginal) && !allowOriginal {
		return domain.ErrForbidden
	}
	if allowOriginal && (req.Download || req.Variant == domain.MediaVariantOriginal) {
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentPrimary, req.Download, "private, no-store")
	}

	// Preview path: prefer Public Edge CDN URL when available.
	if asset.PublicEdgeURL != nil && *asset.PublicEdgeURL != "" {
		w.Header().Set("Cache-Control", "public, max-age=300")
		http.Redirect(w, r, *asset.PublicEdgeURL, http.StatusFound)
		return nil
	}
	// Apply visible watermark if the public album requires one.
	if album != nil && album.EnableVisibleWatermark && strings.TrimSpace(album.WatermarkText) != "" && s.media != nil && s.shareLRU != nil {
		key := fmt.Sprintf("public:%s:album:%s:wm:%s:upd:%d", asset.ID, album.ID, album.WatermarkText, asset.UpdatedAt.UnixNano())
		if hit, ok := s.shareLRU.Open(key); ok {
			defer hit.File.Close()
			w.Header().Set("X-Lumina-Cache", "HIT")
			w.Header().Set("Content-Type", hit.ContentType)
			w.Header().Set("Cache-Control", "public, max-age=3600")
			http.ServeContent(w, r, asset.OriginalFilename, hit.ModTime, hit.File)
			return nil
		}
		if s.derivatives != nil {
			res, rerr := s.renderGroup.do(key, func() (renderedImageResult, error) {
				if hit, ok := s.shareLRU.Open(key); ok {
					data, err := io.ReadAll(hit.File)
					_ = hit.File.Close()
					if err == nil && len(data) > 0 {
						return renderedImageResult{data: data, contentType: hit.ContentType}, nil
					}
				}
				previewData, derr := s.derivatives.Read(asset.ID, cache.DerivativePreview)
				if derr != nil {
					return renderedImageResult{}, derr
				}
				wmData, werr := s.media.ApplyVisibleWatermark(context.WithoutCancel(ctx), previewData, domain.VisibleWatermarkOptions{Text: album.WatermarkText})
				if werr != nil || len(wmData) == 0 {
					return renderedImageResult{}, fmt.Errorf("visible watermark failed: %w", werr)
				}
				ct := detectImageContentType(wmData, "image/webp")
				_ = s.shareLRU.Put(key, wmData, ct)
				return renderedImageResult{data: wmData, contentType: ct}, nil
			})
			if rerr == nil && len(res.data) > 0 {
				w.Header().Set("X-Lumina-Cache", "MISS")
				w.Header().Set("Content-Type", res.contentType)
				w.Header().Set("Cache-Control", "public, max-age=3600")
				http.ServeContent(w, r, asset.OriginalFilename, asset.UpdatedAt, bytes.NewReader(res.data))
				return nil
			}
		}
	}
	err = s.serveDerivative(w, r, asset.ID, cache.DerivativePreview, "image/webp", "public, max-age=3600", false, asset.OriginalFilename+".webp")
	if errors.Is(err, cache.ErrDerivativeMissing) {
		// Never fall back to serving an original photo publicly.
		return domain.ErrNotFound
	}
	return err
}

// ServeShareThumb serves a thumbnail for an asset belonging to an unlocked, valid share link.
func (s *MediaDeliveryService) ServeShareThumb(ctx context.Context, w http.ResponseWriter, r *http.Request, token, unlockToken, assetID string) error {
	if _, err := s.shares.VerifyShareAsset(ctx, token, unlockToken, assetID); err != nil {
		return err
	}
	asset, err := s.store.GetAsset(ctx, assetID)
	if err != nil {
		return err
	}
	return s.serveLocalThumb(w, r, asset, "private, max-age=300")
}

// ServeShareMedia serves authorized originals or dynamically blind-watermarked derivatives
// backed by the bounded on-disk LRU cache.
func (s *MediaDeliveryService) ServeShareMedia(ctx context.Context, w http.ResponseWriter, r *http.Request, token, unlockToken string, req MediaRequest) error {
	sh, err := s.shares.VerifyShareAsset(ctx, token, unlockToken, req.AssetID)
	if err != nil {
		return err
	}
	if req.Download && !sh.AllowDownload {
		return domain.ErrForbidden
	}
	asset, err := s.store.GetAsset(ctx, req.AssetID)
	if err != nil {
		return err
	}
	if req.Component == "" {
		req.Component = domain.ComponentPrimary
	}
	action := "VIEW_ASSET"
	if req.Download {
		action = "DOWNLOAD"
	}
	assetIDCopy := asset.ID
	s.shares.LogShareAccess(ctx, sh.ID, action, &assetIDCopy, req.IPAddress, req.UserAgent)

	// Videos and Live Photo motion clips are never transcoded or frame-watermarked.
	if req.Component == domain.ComponentLiveVideo {
		if asset.MediaType != domain.MediaTypeLivePhoto {
			return domain.ErrNotFound
		}
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentLiveVideo, false, "private, no-store")
	}
	if asset.MediaType == domain.MediaTypeVideo {
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentPrimary, req.Download, "private, no-store")
	}

	// Authorized original download (or preview when no watermarks are required and originals are enabled).
	if sh.AllowOriginal && req.Download {
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentPrimary, true, "private, no-store")
	}
	if sh.AllowOriginal && !sh.EnableBlindWatermark && !sh.EnableVisibleWatermark && req.Variant == domain.MediaVariantOriginal {
		return s.streamOriginal(ctx, w, r, asset, domain.ComponentPrimary, false, "private, no-store")
	}

	// Protected photo preview or download: synthesize via LRU-cached dynamic watermark pipeline.
	variantLabel := "preview"
	outFormat := "webp"
	quality := 86
	maxEdge := 2048
	if req.Download {
		variantLabel = "download"
		outFormat = "jpeg"
		quality = 92
		maxEdge = 0
	}
	wmText := ""
	if sh.EnableVisibleWatermark {
		wmText = sh.WatermarkText
	}
	blindCode := ""
	if sh.EnableBlindWatermark {
		blindCode = sh.ShareCode
	}
	cacheKey := fmt.Sprintf("share:%s:asset:%s:v:%s:vis:%t:%s:blind:%t:%s:upd:%d",
		sh.ID, asset.ID, variantLabel, sh.EnableVisibleWatermark, wmText, sh.EnableBlindWatermark, blindCode, asset.UpdatedAt.UnixNano())

	if s.shareLRU != nil {
		if hit, ok := s.shareLRU.Open(cacheKey); ok {
			defer hit.File.Close()
			w.Header().Set("X-Lumina-Cache", "HIT")
			w.Header().Set("Content-Type", hit.ContentType)
			w.Header().Set("Cache-Control", "private, max-age=300")
			if req.Download {
				w.Header().Set("Content-Disposition", formatContentDisposition(safeDownloadName(asset.OriginalFilename, hit.ContentType)))
			}
			http.ServeContent(w, r, asset.OriginalFilename, hit.ModTime, hit.File)
			return nil
		}
	}

	if !sh.EnableVisibleWatermark && !sh.EnableBlindWatermark && !req.Download {
		// No watermarks requested: serve stripped local preview derivative directly.
		err = s.serveDerivative(w, r, asset.ID, cache.DerivativePreview, "image/webp", "private, max-age=300", false, asset.OriginalFilename+".webp")
		if err == nil {
			return nil
		}
	}

	if s.media == nil {
		return fmt.Errorf("media processor is not configured")
	}
	res, err := s.renderGroup.do(cacheKey, func() (renderedImageResult, error) {
		if s.shareLRU != nil {
			if hit, ok := s.shareLRU.Open(cacheKey); ok {
				data, rerr := io.ReadAll(hit.File)
				_ = hit.File.Close()
				if rerr == nil && len(data) > 0 {
					return renderedImageResult{data: data, contentType: hit.ContentType}, nil
				}
			}
		}
		renderCtx := context.WithoutCancel(ctx)
		srcData, rerr := s.readPhotoSourceBytes(renderCtx, asset)
		if rerr != nil {
			return renderedImageResult{}, rerr
		}
		var visOpts *domain.VisibleWatermarkOptions
		if sh.EnableVisibleWatermark && wmText != "" {
			visOpts = &domain.VisibleWatermarkOptions{Text: wmText}
		}
		rendered, contentType, rerr := s.media.RenderShareImage(renderCtx, srcData, domain.ShareRenderOptions{
			MaxEdge:          maxEdge,
			OutputFormat:     outFormat,
			Quality:          quality,
			VisibleWatermark: visOpts,
			BlindShareCode:   blindCode,
		})
		if rerr != nil {
			return renderedImageResult{}, rerr
		}
		if contentType == "" {
			contentType = detectImageContentType(rendered, "image/"+outFormat)
		}
		if s.shareLRU != nil {
			_ = s.shareLRU.Put(cacheKey, rendered, contentType)
		}
		return renderedImageResult{data: rendered, contentType: contentType}, nil
	})
	if err != nil {
		return err
	}
	w.Header().Set("X-Lumina-Cache", "MISS")
	w.Header().Set("Content-Type", res.contentType)
	w.Header().Set("Cache-Control", "private, max-age=300")
	if req.Download {
		w.Header().Set("Content-Disposition", formatContentDisposition(safeDownloadName(asset.OriginalFilename, res.contentType)))
	}
	http.ServeContent(w, r, asset.OriginalFilename, asset.UpdatedAt, bytes.NewReader(res.data))
	return nil
}

func (s *MediaDeliveryService) authorizePublicAsset(ctx context.Context, assetID, albumSlug string) (*domain.Asset, *domain.Album, error) {
	asset, err := s.store.GetAsset(ctx, assetID)
	if err != nil {
		return nil, nil, err
	}
	album, aerr := s.store.FindPublicAlbumForAsset(ctx, asset.ID, albumSlug)
	if aerr != nil && !errors.Is(aerr, domain.ErrNotFound) {
		return nil, nil, aerr
	}
	if !asset.IsPublic && album == nil {
		return nil, nil, domain.ErrForbidden
	}
	return asset, album, nil
}

func (s *MediaDeliveryService) serveLocalThumb(w http.ResponseWriter, r *http.Request, asset *domain.Asset, cacheControl string) error {
	primaryName := cache.DerivativeThumb
	fallbackName := cache.DerivativePoster
	if asset.MediaType == domain.MediaTypeVideo {
		primaryName = cache.DerivativePoster
		fallbackName = cache.DerivativeThumb
	}
	err := s.serveDerivative(w, r, asset.ID, primaryName, "image/webp", cacheControl, false, asset.ID+".webp")
	if errors.Is(err, cache.ErrDerivativeMissing) {
		return s.serveDerivative(w, r, asset.ID, fallbackName, "image/webp", cacheControl, false, asset.ID+".webp")
	}
	return err
}

func (s *MediaDeliveryService) serveDerivative(w http.ResponseWriter, r *http.Request, assetID, name, contentType, cacheControl string, download bool, filename string) error {
	if s.derivatives == nil {
		return cache.ErrDerivativeMissing
	}
	f, info, err := s.derivatives.Open(assetID, name)
	if err != nil {
		if errors.Is(err, cache.ErrDerivativeMissing) {
			return domain.ErrNotFound
		}
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	if download {
		w.Header().Set("Content-Disposition", formatContentDisposition(filename))
	}
	http.ServeContent(w, r, filename, info.ModTime(), f)
	return nil
}

func (s *MediaDeliveryService) readPhotoSourceBytes(ctx context.Context, asset *domain.Asset) ([]byte, error) {
	if rep, ep, err := s.pickBestReplica(ctx, asset, domain.ComponentPrimary); err == nil && s.build != nil {
		if drv, derr := s.build(*ep); derr == nil {
			if rc, oerr := drv.Open(ctx, rep.StorageRelPath); oerr == nil {
				data, rerr := io.ReadAll(rc)
				_ = rc.Close()
				if rerr == nil && len(data) > 0 {
					return data, nil
				}
			}
		}
	}
	if s.derivatives != nil {
		if data, err := s.derivatives.Read(asset.ID, cache.DerivativePreview); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (s *MediaDeliveryService) streamOriginal(ctx context.Context, w http.ResponseWriter, r *http.Request, asset *domain.Asset, component domain.ComponentType, download bool, cacheControl string) error {
	if s.build == nil {
		return fmt.Errorf("storage driver builder is not configured")
	}
	rep, ep, err := s.pickBestReplica(ctx, asset, component)
	if err != nil {
		return err
	}
	drv, err := s.build(*ep)
	if err != nil {
		return err
	}
	contentType := asset.MimeType
	filename := asset.OriginalFilename
	if component == domain.ComponentLiveVideo {
		if asset.LiveVideoMimeType != nil && *asset.LiveVideoMimeType != "" {
			contentType = *asset.LiveVideoMimeType
		} else {
			contentType = "video/quicktime"
		}
		if asset.LiveVideoFilename != nil && *asset.LiveVideoFilename != "" {
			filename = *asset.LiveVideoFilename
		}
	}
	contentType = normalizeMediaMIME(filename, contentType)

	// Cloud S3 and AList endpoints return short-lived 302 presigned/direct URLs preserving HTTP Range.
	if ep.DriverType == domain.EndpointS3 || ep.DriverType == domain.EndpointAList {
		ttl := 10 * time.Minute
		if s.cfg != nil && s.cfg.AllowOriginalPresignTTL > 0 {
			ttl = s.cfg.AllowOriginalPresignTTL
		}
		if signedURL, ok, perr := drv.PresignGet(ctx, rep.StorageRelPath, ttl); perr == nil && ok && signedURL != "" {
			w.Header().Set("Cache-Control", "private, no-store")
			http.Redirect(w, r, signedURL, http.StatusFound)
			return nil
		}
	}

	if download {
		w.Header().Set("Content-Disposition", formatContentDisposition(filename))
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Accept-Ranges", "bytes")

	// Local drivers implement ReadSeekDriver for zero-copy http.ServeContent (HTTP 206 Partial Content).
	if rs, ok := drv.(domain.ReadSeekDriver); ok {
		seeker, _, err := rs.OpenReadSeeker(ctx, rep.StorageRelPath)
		if err != nil {
			return err
		}
		defer seeker.Close()
		modTime := asset.UpdatedAt
		if info, serr := drv.Stat(ctx, rep.StorageRelPath); serr == nil && info != nil && !info.ModTime.IsZero() {
			modTime = info.ModTime
		}
		http.ServeContent(w, r, filename, modTime, seeker)
		return nil
	}

	// Fallback byte-range streaming via OpenRange / Open.
	if rng := strings.TrimSpace(r.Header.Get("Range")); rng != "" {
		start, end, ok := parseSingleByteRange(rng, rep.ExpectedSize)
		if ok {
			rc, totalSize, err := drv.OpenRange(ctx, rep.StorageRelPath, start, end)
			if err != nil {
				return err
			}
			defer rc.Close()
			if totalSize <= 0 {
				totalSize = rep.ExpectedSize
			}
			if end < 0 || end >= totalSize {
				end = totalSize - 1
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, totalSize))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.WriteHeader(http.StatusPartialContent)
			if r.Method != http.MethodHead {
				_, _ = io.Copy(w, rc)
			}
			return nil
		}
	}
	if r.Method == http.MethodHead {
		if rep.ExpectedSize > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(rep.ExpectedSize, 10))
		}
		w.WriteHeader(http.StatusOK)
		return nil
	}
	rc, err := drv.Open(ctx, rep.StorageRelPath)
	if err != nil {
		return err
	}
	defer rc.Close()
	if rep.ExpectedSize > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(rep.ExpectedSize, 10))
	}
	_, _ = io.Copy(w, rc)
	return nil
}

func (s *MediaDeliveryService) pickBestReplica(ctx context.Context, asset *domain.Asset, component domain.ComponentType) (*domain.AssetReplica, *domain.StorageEndpoint, error) {
	endpoints, err := s.store.ListEndpoints(ctx)
	if err != nil {
		return nil, nil, err
	}
	epMap := make(map[string]domain.StorageEndpoint, len(endpoints))
	for _, ep := range endpoints {
		if ep.IsEnabled {
			epMap[ep.ID] = ep
		}
	}
	type candidate struct {
		rep domain.AssetReplica
		ep  domain.StorageEndpoint
	}
	var healthy []candidate
	for _, r := range asset.Replicas {
		if r.ComponentType != component || r.Status != domain.ReplicaStatusHealthy {
			continue
		}
		ep, ok := epMap[r.EndpointID]
		if !ok {
			continue
		}
		healthy = append(healthy, candidate{rep: r, ep: ep})
	}
	if len(healthy) == 0 {
		return nil, nil, domain.ErrNotFound
	}
	sort.Slice(healthy, func(i, j int) bool {
		return healthy[i].ep.ReadPriority < healthy[j].ep.ReadPriority
	})
	return &healthy[0].rep, &healthy[0].ep, nil
}

func parseSingleByteRange(header string, size int64) (int64, int64, bool) {
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, 0, false
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 {
		return 0, 0, false
	}
	if parts[1] == "" {
		return start, -1, true
	}
	end, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || end < start {
		return 0, 0, false
	}
	if size > 0 && end >= size {
		end = size - 1
	}
	return start, end, true
}

func detectImageContentType(data []byte, fallback string) string {
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if fallback != "" {
		return fallback
	}
	return http.DetectContentType(data)
}

func normalizeMediaMIME(filename, contentType string) string {
	switch strings.ToLower(path.Ext(filename)) {
	case ".mov":
		return "video/quicktime"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".dng":
		return "image/x-adobe-dng"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	}
	if ct := strings.TrimSpace(contentType); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func safeDownloadName(original, contentType string) string {
	ext := ".webp"
	switch contentType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	}
	dot := strings.LastIndex(original, ".")
	stem := original
	if dot > 0 {
		stem = original[:dot]
	}
	return stem + ext
}
