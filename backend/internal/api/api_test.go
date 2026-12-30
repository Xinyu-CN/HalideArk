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
	"luminavault/backend/internal/service"
	"luminavault/backend/internal/teststore"
)

type memStore = teststore.Store

func newMemStore(t *testing.T) *memStore {
	return teststore.New(t, t.TempDir())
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
func (d *memDriver) OpenRange(_ context.Context, rel string, start, end int64) (io.ReadCloser, int64, error) {
	d.mu.Lock()
	b, ok := d.objs[rel]
	d.mu.Unlock()
	if !ok {
		return nil, 0, domain.ErrNotFound
	}
	size := int64(len(b))
	if start < 0 || start >= size {
		return nil, size, domain.ErrBadRequest
	}
	if end < 0 || end >= size {
		end = size - 1
	}
	if end < start {
		return nil, size, domain.ErrBadRequest
	}
	return io.NopCloser(bytes.NewReader(b[start : end+1])), size, nil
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
			case "get", "head", "post", "put", "patch", "delete":
				key := strings.ToUpper(verb) + " " + curPath
				if !registered[key] {
					missing = append(missing, key)
				}
				delete(registered, key)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(registered) > 0 {
		t.Errorf("routes missing from openapi.yaml: %v", registered)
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

func TestConcurrentRefreshKeepsWebSession(t *testing.T) {
	router, _, _, _ := newTestRouter(t)
	login := func() *http.Cookie {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"admin-secret"}`)))
		for _, cookie := range rec.Result().Cookies() {
			if cookie.Name == auth.RefreshCookie && cookie.HttpOnly {
				return cookie
			}
		}
		t.Fatalf("missing refresh cookie, login status %d", rec.Code)
		return nil
	}
	mobile, web := login(), login()
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 8 {
		wg.Go(func() {
			body := fmt.Sprintf(`{"refresh_token":%q}`, mobile.Value)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/auth/refresh", strings.NewReader(body)))
			switch rec.Code {
			case 200:
				accepted.Add(1)
			case 401:
			default:
				t.Errorf("unexpected refresh response %d", rec.Code)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d refreshes for one token", accepted.Load())
	}
	req := httptest.NewRequest("POST", "/api/v1/auth/refresh", nil)
	req.AddCookie(web)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 200 || len(rec.Result().Cookies()) != 2 {
		t.Fatalf("sibling web session failed to refresh: %d", rec.Code)
	}
}

func TestEndpointSecretMaskingMaxBytesAndShareMaxViews(t *testing.T) {
	router, store, _, _ := newTestRouter(t)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"admin-secret"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d", rec.Code)
	}
	var loginResp struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)
	authz := "Bearer " + loginResp.AccessToken

	// 1. Endpoint secret masking, read_priority=0, and non-secret key deletion.
	createBody := `{"name":"R2 Edge","driver_type":"s3","is_public_edge":true,"is_enabled":true,"read_priority":10,"config":{"bucket":"edge","access_key_id":"AKIA","secret_access_key":"TOPSECRET-R2","public_cdn_url":"https://cdn.example.com"}}`
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/storage/endpoints", strings.NewReader(createBody))
	req.Header.Set("Authorization", authz)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create endpoint failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "TOPSECRET-R2") {
		t.Fatalf("create endpoint leaked secret_access_key: %s", rec.Body.String())
	}
	var created domain.StorageEndpoint
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Config["secret_access_key"] != "********" {
		t.Fatalf("expected masked secret_access_key, got %v", created.Config["secret_access_key"])
	}

	// Update with masked placeholder, read_priority=0, and clear public_cdn_url.
	patchBody := `{"read_priority":0,"config":{"secret_access_key":"********","public_cdn_url":""}}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/storage/endpoints/"+created.ID, strings.NewReader(patchBody))
	req.Header.Set("Authorization", authz)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch endpoint failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "TOPSECRET-R2") {
		t.Fatalf("patch endpoint leaked secret_access_key: %s", rec.Body.String())
	}
	var updated domain.StorageEndpoint
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.ReadPriority != 0 || !updated.IsPublicEdge {
		t.Fatalf("expected read_priority 0 and preserved is_public_edge=true, got priority=%d public_edge=%t", updated.ReadPriority, updated.IsPublicEdge)
	}
	if _, exists := updated.Config["public_cdn_url"]; exists {
		t.Fatalf("expected empty public_cdn_url to be deleted, got %v", updated.Config["public_cdn_url"])
	}
	rawEP, err := store.GetEndpoint(t.Context(), created.ID)
	if err != nil || rawEP.Config["secret_access_key"] != "TOPSECRET-R2" {
		t.Fatalf("expected underlying store to preserve secret_access_key, got %+v err=%v", rawEP, err)
	}

	// GET /storage/endpoints must also mask secrets.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/storage/endpoints", nil)
	req.Header.Set("Authorization", authz)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "TOPSECRET-R2") {
		t.Fatalf("list endpoints leaked secret_access_key: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Oversized JSON request (> 4 MiB) returns 413.
	hugeJSON := `{"path":"` + strings.Repeat("a", (4<<20)+1024) + `"}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/folders", strings.NewReader(hugeJSON))
	req.Header.Set("Authorization", authz)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized JSON body, got %d", rec.Code)
	}

	// 3. Share max_views=1 is not exhausted by locked crawlers, and enforces limit on /assets.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "ONCE.JPG")
	_, _ = fw.Write([]byte("jpeg-bytes"))
	_ = mw.Close()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/assets/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", authz)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var asset domain.Asset
	_ = json.Unmarshal(rec.Body.Bytes(), &asset)

	shReq := fmt.Sprintf(`{"title":"One View","source_type":"ASSETS","asset_ids":[%q],"password":"pw","max_views":1}`, asset.ID)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/shares", strings.NewReader(shReq))
	req.Header.Set("Authorization", authz)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create share failed: %d %s", rec.Code, rec.Body.String())
	}
	var share domain.ShareLink
	_ = json.Unmarshal(rec.Body.Bytes(), &share)

	// Simulate 3 social link-preview crawler hits before password unlock.
	for range 3 {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+share.Token, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("locked share info failed: %d %s", rec.Code, rec.Body.String())
		}
	}

	// Two concurrent recipients unlock before either fetches /assets (view_count == 0).
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+share.Token+"/unlock", strings.NewReader(`{"password":"pw"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("first unlock failed: %d", rec.Code)
	}
	var unlock1 struct {
		UnlockToken string `json:"unlock_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &unlock1)

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+share.Token+"/unlock", strings.NewReader(`{"password":"pw"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("second concurrent unlock failed: %d", rec.Code)
	}
	var unlock2 struct {
		UnlockToken string `json:"unlock_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &unlock2)

	// First recipient calls /assets directly (consumes 1st and only view).
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+share.Token+"/assets", nil)
	req.Header.Set(auth.ShareTokenHeader, unlock1.UnlockToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first unlocked /assets failed: %d %s", rec.Code, rec.Body.String())
	}

	// Second distinct visitor session calling /assets directly must hit 410 Gone.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+share.Token+"/assets", nil)
	req.Header.Set(auth.ShareTokenHeader, unlock2.UnlockToken)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone after max_views=1 exhausted, got %d %s", rec.Code, rec.Body.String())
	}

	// Any subsequent unlock attempt must also return 410 Gone.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/public/shares/"+share.Token+"/unlock", strings.NewReader(`{"password":"pw"}`)))
	if rec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone on unlock after max_views exhausted, got %d", rec.Code)
	}
}
