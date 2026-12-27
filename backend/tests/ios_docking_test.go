package tests

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zeebo/blake3"
	"golang.org/x/image/webp"

	"luminavault/backend/internal/api"
	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/mediapipe"
	"luminavault/backend/internal/repo"
	"luminavault/backend/internal/service"
	"luminavault/backend/internal/storage"
	"luminavault/backend/internal/teststore"
	"luminavault/backend/internal/watermark"
)

const (
	apiRoot      = "/api/v1"
	testSecret   = "docking-test-secret-for-signed-streams"
	uploadSource = "iPhone 16 Pro"
	chunkSize    = 65536
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func dockingStore(t *testing.T, primaryRoot string) service.Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Log("Using the in-memory store and filesystem staging")
		return teststore.New(t, primaryRoot)
	}
	// Each run owns a schema, including its admin and storage roots. Never
	// truncate or reuse any pre-existing application tables.
	t.Log("Using PostgreSQL in an isolated test schema")
	cfg, err := pgxpool.ParseConfig(dsn)
	check(t, err)
	schema := "ios_docking_" + strings.ToLower(rand.Text())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+schema)
	check(t, err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	check(t, repo.RunMigrations(ctx, pool, filepath.Join("..", "..", "contracts", "schema.sql")))
	check(t, repo.Bootstrap(ctx, pool, repo.BootstrapOptions{
		AdminUsername: "admin", AdminPassword: "admin-secret", LocalStorageRoot: primaryRoot,
	}))
	return repo.NewStore(pool)
}

type mobileClient struct {
	t      *testing.T
	server *httptest.Server
	token  string
}

func newDockingServer(t *testing.T) (mobileClient, map[string]string, string) {
	t.Helper()
	primary, secondary, staging := t.TempDir(), t.TempDir(), t.TempDir()
	store := dockingStore(t, primary)
	ctx := t.Context()
	endpoints, err := store.ListEndpoints(ctx)
	check(t, err)
	if len(endpoints) != 1 {
		t.Fatalf("expected a clean primary endpoint, got %d", len(endpoints))
	}
	backup, err := store.CreateEndpoint(ctx, domain.StorageEndpoint{
		Name: "local-backup", DriverType: domain.EndpointLocal, IsEnabled: true, ReadPriority: 20,
		Config: map[string]any{"root_path": secondary},
	})
	check(t, err)
	roots := map[string]string{endpoints[0].ID: primary, backup.ID: secondary}
	derivatives, err := cache.NewDerivativeStore(t.TempDir())
	check(t, err)
	lru, err := cache.OpenDiskLRU(t.TempDir(), 32<<20)
	check(t, err)
	cfg := &config.Config{JWTSecret: testSecret, JWTAccessTTL: 15 * time.Minute, JWTRefreshTTL: 24 * time.Hour, UploadTmpDir: staging, ShareUnlockTTL: time.Hour}
	processor := mediapipe.New()
	deps := service.Dependencies{
		Config: cfg, Store: store, Tokens: auth.NewManager(cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL),
		ShareCache: cache.NewTTLCache[string](128), ShareLRU: lru, Derivatives: derivatives,
		LoginLimiter: cache.NewRateLimiter(20, time.Minute), ShareLimiter: cache.NewRateLimiter(20, time.Minute),
		MediaProcessor: processor, LivePhotoPairer: mediapipe.NewLivePhotoPairer(), Watermarker: watermark.New(),
		DriverBuilder: storage.NewDriver, PathResolver: storage.RelativePathResolver{},
	}
	server := httptest.NewServer(api.NewRouter(api.Dependencies{Service: deps}))
	t.Cleanup(server.Close)
	return mobileClient{t: t, server: server}, roots, staging
}

type reply struct {
	header http.Header
	body   []byte
}

// httptest's client has no cookie jar. Only the authenticated copy of the
// client attaches a Bearer token, including after a simulated disconnect.
func (c mobileClient) send(method, path, contentType string, data []byte, byteRange string, want int) reply {
	t := c.t
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.server.URL+path, bytes.NewReader(data))
	check(t, err)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	res, err := c.server.Client().Do(req)
	check(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	check(t, err)
	if res.StatusCode != want {
		t.Fatalf("%s %s returned %d, want %d, body %.320s", method, req.URL.Path, res.StatusCode, want, body)
	}
	return reply{res.Header, body}
}

func (c mobileClient) json(method, path string, in any, want int, out any) {
	c.t.Helper()
	var data []byte
	if in != nil {
		var err error
		data, err = json.Marshal(in)
		check(c.t, err)
	}
	res := c.send(method, apiRoot+path, "application/json", data, "", want)
	if out != nil {
		check(c.t, json.Unmarshal(res.body, out))
	}
}

func (c mobileClient) multipart(path string, fields map[string]string, filename string, file, motion []byte, want int, out any) {
	t := c.t
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for key, val := range fields {
		check(t, writer.WriteField(key, val))
	}
	add := func(key, name string, data []byte) {
		w, err := writer.CreateFormFile(key, name)
		check(t, err)
		_, err = w.Write(data)
		check(t, err)
	}
	add("file", filename, file)
	if motion != nil {
		add("motion_file", "IMG_2048.MOV", motion)
	}
	check(t, writer.Close())
	res := c.send("POST", apiRoot+path, writer.FormDataContentType(), buf.Bytes(), "", want)
	check(t, json.Unmarshal(res.body, out))
}

func jpegBytes(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	check(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}))
	return buf.Bytes()
}

func makePhoto(t *testing.T) []byte {
	// Smooth color ramps and textured areas exercise the watermark at
	// different local contrast levels after two lossy JPEG encodes.
	const w, h = 2048, 1536
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			grain := (x*y + x*17 + y*13) % 19
			img.SetNRGBA(x, y, color.NRGBA{R: byte(32 + 180*x/w + grain), G: byte(44 + 156*y/h + grain), B: byte(208 - 100*x/w + grain), A: 255})
		}
	}
	return jpegBytes(t, img, 95)
}

func makeMOV(t *testing.T, source string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "capture.MOV")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", source,
		"-c:v", "mpeg4", "-q:v", "3", "-pix_fmt", "yuv420p", "-movflags", "+faststart", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate MOV: %v: %s", err, output)
	}
	data, err := os.ReadFile(path)
	check(t, err)
	return data
}

func digest(data []byte) string { return fmt.Sprintf("%x", blake3.Sum256(data)) }

func requireTags(t *testing.T, asset domain.Asset, want ...string) {
	t.Helper()
	var names []string
	for _, tag := range asset.Tags {
		names = append(names, tag.Name)
	}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("tags %q, want %q", names, want)
	}
}

func verifyReplicas(t *testing.T, asset domain.Asset, roots map[string]string, files map[domain.ComponentType]string, data map[domain.ComponentType][]byte) {
	t.Helper()
	if len(asset.Replicas) != len(roots)*len(files) {
		t.Fatalf("unexpected replica count %d", len(asset.Replicas))
	}
	for id, root := range roots {
		for component, rel := range files {
			if !slices.ContainsFunc(asset.Replicas, func(r domain.AssetReplica) bool {
				return r.EndpointID == id && r.ComponentType == component && r.Status == domain.ReplicaStatusHealthy && r.StorageRelPath == rel && r.ExpectedBlake3 == digest(data[component])
			}) {
				t.Fatalf("missing healthy %s replica on %s at %s", component, id, rel)
			}
			stored, err := os.ReadFile(filepath.Join(root, rel))
			check(t, err)
			if !bytes.Equal(stored, data[component]) {
				t.Fatalf("%s on %s has different bytes", rel, id)
			}
		}
	}
}

func requireWebP(t *testing.T, res reply) {
	t.Helper()
	if res.header.Get("Content-Type") != "image/webp" {
		t.Fatalf("unexpected image type %q", res.header.Get("Content-Type"))
	}
	_, err := webp.DecodeConfig(bytes.NewReader(res.body))
	check(t, err)
}

func TestIOSMobileDockingEndToEnd(t *testing.T) {
	anonymous, roots, staging := newDockingServer(t)
	var ids []string
	for id := range roots {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	type tokens struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Kind    string `json:"token_type"`
	}
	var login, rotated tokens
	anonymous.json("POST", "/auth/login", map[string]string{"username": "admin", "password": "admin-secret"}, 200, &login)
	if login.Kind != "Bearer" || login.Access == "" || login.Refresh == "" {
		t.Fatal("missing Bearer token pair")
	}
	refresh := map[string]string{"refresh_token": login.Refresh}
	anonymous.json("POST", "/auth/refresh", refresh, 200, &rotated)
	if rotated.Kind != "Bearer" || rotated.Access == "" || rotated.Refresh == "" || rotated.Access == login.Access || rotated.Refresh == login.Refresh {
		t.Fatal("token pair did not rotate")
	}
	anonymous.json("POST", "/auth/refresh", refresh, 401, nil)
	admin := anonymous
	admin.token = rotated.Access
	var user domain.AdminUser
	admin.json("GET", "/auth/me", nil, 200, &user)
	if user.Username != "admin" {
		t.Fatalf("unexpected user %q", user.Username)
	}
	anonymous.json("POST", "/auth/refresh", map[string]string{"refresh_token": rotated.Refresh}, 200, nil)

	photo := makePhoto(t)
	motion := makeMOV(t, "testsrc2=size=320x180:rate=24:duration=0.75")
	video := makeMOV(t, "testsrc2=size=640x360:rate=24:duration=1.5")
	items := make([]service.PrecheckItem, 60)
	for i := range items {
		items[i].Blake3 = digest([]byte(fmt.Sprintf("missing-%d", i)))
	}
	for i, data := range [][]byte{photo, motion, video} {
		items[i].Blake3, items[i].Size = digest(data), int64(len(data))
	}
	precheck := func(matches ...string) {
		t.Helper()
		var resp struct {
			Results []service.PrecheckResult `json:"results"`
		}
		admin.json("POST", "/assets/precheck", map[string]any{"items": items}, 200, &resp)
		if len(resp.Results) != len(items) {
			t.Fatalf("got %d precheck results", len(resp.Results))
		}
		for i, r := range resp.Results {
			if r.Blake3 != items[i].Blake3 || r.EndpointIDs == nil {
				t.Fatalf("invalid precheck at %d: %+v", i, r)
			}
			if i >= len(matches) {
				if r.Exists || r.AssetID != nil || r.ReplicaComplete || r.TotalReplicas != 0 || r.HealthyReplicas != 0 || len(r.EndpointIDs) != 0 {
					t.Fatalf("unexpected precheck match %d: %+v", i, r)
				}
				continue
			}
			if !r.Exists || r.AssetID == nil || *r.AssetID != matches[i] || !r.ReplicaComplete || r.HealthyReplicas < 2 || r.HealthyReplicas != r.TotalReplicas || !slices.Equal(r.EndpointIDs, ids) {
				t.Fatalf("incomplete precheck result %d: %+v", i, r)
			}
		}
	}
	precheck()
	const contentID = "AC7EC3CA-81B9-4E36-85B2-B3A0E8B2CCF3"
	fields := map[string]string{
		"rel_path": "2026Trip/DCIM/100APPLE/IMG_2048.JPG", "upload_source": uploadSource,
		"flatten_camera_dirs": "true", "tags": "iPhone,Live", "endpoint_ids": strings.Join(ids, ","),
		"live_content_id": contentID,
	}
	var live domain.Asset
	admin.multipart("/assets/upload", fields, "IMG_2048.JPG", photo, motion, 201, &live)
	if live.ID == "" || live.MediaType != domain.MediaTypeLivePhoto || live.FolderID == nil || live.FolderPath == nil || *live.FolderPath != "2026Trip" || live.UploadSource != uploadSource ||
		live.LiveContentID == nil || *live.LiveContentID != contentID || live.LiveVideoBlake3 == nil || *live.LiveVideoBlake3 != digest(motion) || live.PrimaryBlake3 != digest(photo) {
		t.Fatalf("invalid Live Photo %s, path %q, source %q", live.MediaType, live.OriginalRelPath, live.UploadSource)
	}
	requireTags(t, live, "iPhone", "Live")
	verifyReplicas(t, live, roots, map[domain.ComponentType]string{domain.ComponentPrimary: "2026Trip/IMG_2048.JPG", domain.ComponentLiveVideo: "2026Trip/IMG_2048.MOV"},
		map[domain.ComponentType][]byte{domain.ComponentPrimary: photo, domain.ComponentLiveVideo: motion})
	precheck(live.ID, live.ID)
	var duplicate domain.Asset
	admin.multipart("/assets/upload", map[string]string{"tags": "Live, Trip, "}, "IMG_2048.JPG", photo, nil, 201, &duplicate)
	if duplicate.ID != live.ID {
		t.Fatal("duplicate created a second asset")
	}
	requireTags(t, duplicate, "iPhone", "Live", "Trip")

	movie := admin.uploadVideo(video, ids, staging)
	verifyReplicas(t, movie, roots, map[domain.ComponentType]string{domain.ComponentPrimary: "2026Trip/IMG_8899.MOV"}, map[domain.ComponentType][]byte{domain.ComponentPrimary: video})
	precheck(live.ID, live.ID, movie.ID)
	var sources []string
	admin.json("GET", "/upload-sources", nil, 200, &sources)
	if !slices.Contains(sources, uploadSource) {
		t.Fatalf("missing upload source in %v", sources)
	}

	admin.checkStream(anonymous, live.ID, "LIVE_VIDEO", motion)
	admin.checkStream(anonymous, movie.ID, "PRIMARY", video)
	media := apiRoot + "/assets/" + live.ID + "/media?variant="
	requireWebP(t, admin.send("GET", media+"preview", "", nil, "", 200))
	original := admin.send("GET", media+"original", "", nil, "", 200)
	if original.header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(original.body, photo) {
		t.Fatal("original JPEG was modified or mislabeled")
	}

	var share domain.ShareLink
	admin.json("POST", "/shares", map[string]any{
		"title": "Trip proofs", "source_type": "FOLDER", "folder_id": *live.FolderID, "folder_mode": "DYNAMIC",
		"enable_visible_watermark": false, "enable_blind_watermark": true, "allow_original": false, "allow_download": true,
	}, 201, &share)
	if share.ID == "" || share.ShareCode == "" || !share.EnableBlindWatermark || share.AllowOriginal || share.FolderMode == nil || *share.FolderMode != domain.ShareFolderDynamic {
		t.Fatal("unexpected share policy")
	}
	shared := anonymous.send("GET", apiRoot+"/public/shares/"+share.Token+"/assets/"+live.ID+"/media?download=true", "", nil, "", 200)
	if shared.header.Get("Content-Type") != "image/jpeg" || bytes.Equal(shared.body, photo) {
		t.Fatal("expected a protected JPEG download")
	}
	img, err := jpeg.Decode(bytes.NewReader(shared.body))
	check(t, err)
	var trace service.WatermarkTraceResult
	admin.multipart("/watermark/extract", nil, "recompressed.jpg", jpegBytes(t, img, 78), nil, 200, &trace)
	if !trace.Found || trace.ShareCode == nil || *trace.ShareCode != share.ShareCode || trace.ShareLink == nil || trace.ShareLink.ID != share.ID {
		t.Fatalf("watermark trace did not identify share %s: %+v", share.ID, trace)
	}
	if !slices.ContainsFunc(trace.AccessLogs, func(log domain.ShareAccessLog) bool { return log.ShareID == share.ID && log.Action == "TRACE_HIT" }) {
		t.Fatalf("missing TRACE_HIT log: %+v", trace.AccessLogs)
	}

	// A separately uploaded motion resource must promote the existing still.
	admin.pairMotion(ids, roots)
}

func (c mobileClient) pairMotion(ids []string, roots map[string]string) {
	t := c.t
	t.Helper()
	still := jpegBytes(t, image.NewGray(image.Rect(0, 0, 640, 480)), 90)
	var photo domain.Asset
	c.multipart("/assets/upload", map[string]string{"endpoint_ids": strings.Join(ids, ",")}, "IMG_3000.JPG", still, nil, 201, &photo)
	motion := makeMOV(t, "testsrc2=size=320x180:rate=24:duration=0.5")
	var session service.UploadSessionStatus
	c.json("POST", "/assets/upload-sessions", map[string]any{
		"filename": "IMG_3000.MOV", "blake3": digest(motion), "total_size": len(motion),
		"pair_asset_id": photo.ID, "endpoint_ids": ids, "tags": []string{"Paired"},
	}, 201, &session)
	path := "/assets/upload-sessions/" + session.SessionID
	c.send("PUT", apiRoot+path+"/parts/0", "application/octet-stream", motion, "", 200)
	var live domain.Asset
	c.json("POST", path+"/complete", nil, 201, &live)
	if live.ID != photo.ID || live.MediaType != domain.MediaTypeLivePhoto || live.LiveVideoBlake3 == nil || *live.LiveVideoBlake3 != digest(motion) {
		t.Fatal("motion did not promote the original still")
	}
	requireTags(t, live, "Paired")
	verifyReplicas(t, live, roots, map[domain.ComponentType]string{domain.ComponentPrimary: "IMG_3000.JPG", domain.ComponentLiveVideo: "IMG_3000.MOV"},
		map[domain.ComponentType][]byte{domain.ComponentPrimary: still, domain.ComponentLiveVideo: motion})
}

func (c mobileClient) uploadVideo(data []byte, ids []string, staging string) domain.Asset {
	t := c.t
	t.Helper()
	const sessions = "/assets/upload-sessions"
	init := map[string]any{
		"filename": "IMG_8899.MOV", "rel_path": "2026Trip/DCIM/100APPLE/IMG_8899.MOV", "mime_type": "video/quicktime",
		"blake3": digest(data), "total_size": len(data), "chunk_size": chunkSize, "upload_source": uploadSource,
		"flatten_camera_dirs": true, "endpoint_ids": ids, "tags": []string{"Trip", "Movie"}, "is_public": false,
	}
	var session service.UploadSessionStatus
	c.json("POST", sessions, init, 201, &session)
	ttl := time.Until(session.ExpiresAt)
	if session.Status != "OPEN" || session.SessionID == "" || session.TotalChunks < 3 ||
		session.TotalChunks != (len(data)+chunkSize-1)/chunkSize || session.ChunkSize != chunkSize ||
		session.UploadedChunks == nil || len(session.UploadedChunks) != 0 || ttl < 47*time.Hour || ttl > 48*time.Hour {
		t.Fatalf("incorrect upload session: %+v", session)
	}
	path := sessions + "/" + session.SessionID
	put := func(i int) {
		t.Helper()
		part := data[i*chunkSize : min((i+1)*chunkSize, len(data))]
		res := c.send("PUT", apiRoot+path+"/parts/"+strconv.Itoa(i), "application/octet-stream", part, "", 200)
		var ack service.UploadSessionPartResult
		check(t, json.Unmarshal(res.body, &ack))
		if ack.SessionID != session.SessionID || ack.PartNumber != i || ack.ReceivedBytes != int64(len(part)) || !slices.Contains(ack.UploadedChunks, i) || !slices.IsSorted(ack.UploadedChunks) {
			t.Fatalf("bad part acknowledgement: %+v", ack)
		}
	}
	c.send("PUT", apiRoot+path+"/parts/0", "application/octet-stream", data[:chunkSize-1], "", 400)
	put(0)
	put(1)
	c.server.Client().CloseIdleConnections()
	var resumed service.UploadSessionStatus
	c.json("POST", sessions, init, 200, &resumed)
	if resumed.SessionID != session.SessionID || !slices.Equal(resumed.UploadedChunks, []int{0, 1}) {
		t.Fatalf("resume lost parts: %+v", resumed)
	}
	c.json("POST", path+"/complete", nil, 400, nil)
	put(1)
	var status service.UploadSessionStatus
	c.json("GET", path, nil, 200, &status)
	if !slices.Equal(status.UploadedChunks, []int{0, 1}) {
		t.Fatalf("duplicated parts: %+v", status)
	}
	for i := session.TotalChunks - 1; i >= 2; i-- {
		put(i)
	}
	corrupt := bytes.Clone(data[:chunkSize])
	corrupt[0] ^= 1
	c.send("PUT", apiRoot+path+"/parts/0", "application/octet-stream", corrupt, "", 200)
	c.json("POST", path+"/complete", nil, 400, nil)
	put(0)
	var video domain.Asset
	c.json("POST", path+"/complete", nil, 201, &video)
	if video.MediaType != domain.MediaTypeVideo || video.PrimaryBlake3 != digest(data) || video.FileSize != int64(len(data)) || video.ThumbHash == "" || !video.ThumbReady || video.UploadSource != uploadSource || video.VideoCodec == nil || video.DurationMS == nil || *video.DurationMS <= 0 {
		t.Fatalf("invalid completed video %s, size %d, thumbhash %q", video.MediaType, video.FileSize, video.ThumbHash)
	}
	requireTags(t, video, "Trip", "Movie")
	requireWebP(t, c.send("GET", apiRoot+"/assets/"+video.ID+"/media?variant=poster", "", nil, "", 200))
	c.json("GET", path, nil, 200, &status)
	if status.Status != "COMPLETED" || len(status.UploadedChunks) != session.TotalChunks {
		t.Fatalf("unexpected final status: %+v", status)
	}
	if _, err := os.Stat(filepath.Join(staging, "sessions", session.SessionID)); !os.IsNotExist(err) {
		t.Fatalf("staging directory not removed: %v", err)
	}
	return video
}

func (c mobileClient) checkStream(anonymous mobileClient, id, component string, data []byte) {
	t := c.t
	t.Helper()
	path := "/assets/" + id + "/signed-url?component=" + component + "&variant=original"
	anonymous.json("GET", path, nil, 401, nil)
	var signed struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	c.json("GET", path, nil, 200, &signed)
	u, err := url.Parse(signed.URL)
	check(t, err)
	if u.IsAbs() || u.Path != apiRoot+"/media/stream/"+id || u.Query().Get("exp") != strconv.FormatInt(signed.ExpiresAt.Unix(), 10) || time.Until(signed.ExpiresAt) < 890*time.Second || time.Until(signed.ExpiresAt) > 900*time.Second {
		t.Fatal("invalid signed URL or lifetime")
	}
	anonymous.send("GET", u.Path, "", nil, "", 403)
	anonymous.send("GET", signed.URL+"&sig=invalid", "", nil, "", 403)
	anonymous.send("GET", signed.URL+"&exp=0", "", nil, "", 403)
	for key, value := range map[string]string{"component": "OTHER", "variant": "preview", "download": "true", "sig": strings.Repeat("0", 64), "exp": "invalid"} {
		q := u.Query()
		q.Set(key, value)
		anonymous.send("GET", u.Path+"?"+q.Encode(), "", nil, "", 403)
	}
	// Re-sign the past deadline so only the expiration check can reject it.
	expired := u.Query()
	exp := time.Now().Add(-time.Minute).Unix()
	mac := hmac.New(sha256.New, []byte(testSecret))
	fmt.Fprintf(mac, "%s|%s|original|false|%d", id, component, exp)
	expired.Set("exp", strconv.FormatInt(exp, 10))
	expired.Set("sig", hex.EncodeToString(mac.Sum(nil)))
	anonymous.send("HEAD", u.Path+"?"+expired.Encode(), "", nil, "", 403)

	for _, method := range []string{"HEAD", "GET"} {
		for _, span := range [][2]int{{0, 1}, {1024, 4095}, {0, len(data) - 1}} {
			start, end := span[0], span[1]
			byteRange := fmt.Sprintf("bytes=%d-%d", start, end)
			wantRange := fmt.Sprintf("bytes %d-%d/%d", start, end, len(data))
			code := 206
			if end == len(data)-1 {
				byteRange, wantRange, code = "", "", 200
			}
			res := anonymous.send(method, signed.URL, "", nil, byteRange, code)
			for key, want := range map[string]string{"Accept-Ranges": "bytes", "Content-Range": wantRange, "Content-Length": strconv.Itoa(end - start + 1), "Content-Type": "video/quicktime"} {
				if got := res.header.Get(key); got != want {
					t.Fatalf("%s %s %s %s = %q, want %q", component, method, byteRange, key, got, want)
				}
			}
			if method == "HEAD" && len(res.body) != 0 || method == "GET" && !bytes.Equal(res.body, data[start:end+1]) {
				t.Fatalf("incorrect %s response body for %s %s", method, component, byteRange)
			}
		}
	}
}
