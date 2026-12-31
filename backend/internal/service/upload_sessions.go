package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
)

const (
	defaultChunkSize = 8 << 20  // 8 MiB
	minChunkSize     = 64 << 10 // 64 KiB
	maxChunkSize     = 64 << 20 // 64 MiB
	sessionTTL       = 48 * time.Hour
)

// InitUploadSessionInput carries initialization parameters for a resumable chunked upload session.
type InitUploadSessionInput struct {
	Filename          string   `json:"filename"`
	RelPath           string   `json:"rel_path"`
	MimeType          string   `json:"mime_type"`
	Blake3            string   `json:"blake3"`
	TotalSize         int64    `json:"total_size"`
	ChunkSize         int      `json:"chunk_size"`
	UploadSource      string   `json:"upload_source"`
	FlattenCameraDirs *bool    `json:"flatten_camera_dirs"`
	PolicyID          *string  `json:"policy_id"`
	EndpointIDs       []string `json:"endpoint_ids"`
	Tags              []string `json:"tags"`
	BatchID           *string  `json:"batch_id"`
	LivePhotoPairKey  string   `json:"live_photo_pair_key"`
	PairAssetID       *string  `json:"pair_asset_id"`
	IsPublic          bool     `json:"is_public"`
}

// UploadSessionStatus is the public JSON view for upload session creation, resume, and status queries.
type UploadSessionStatus struct {
	SessionID      string    `json:"session_id"`
	Status         string    `json:"status"`
	ChunkSize      int       `json:"chunk_size"`
	TotalChunks    int       `json:"total_chunks"`
	UploadedChunks []int     `json:"uploaded_chunks"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// UploadSessionPartResult reports the stored size and updated chunk bitmap after uploading one part.
type UploadSessionPartResult struct {
	SessionID      string `json:"session_id"`
	PartNumber     int    `json:"part_number"`
	ReceivedBytes  int64  `json:"received_bytes"`
	UploadedChunks []int  `json:"uploaded_chunks"`
}

// Keys serialize competing initializations, writes of the same part, and
// session state transitions. Unrelated parts can stream concurrently.
type sessionLock struct {
	mu   sync.Mutex
	refs int
}

func (s *UploadService) lockSession(key string) func() {
	s.sessionMu.Lock()
	lock := s.sessionLocks[key]
	if lock == nil {
		lock = &sessionLock{}
		s.sessionLocks[key] = lock
	}
	lock.refs++
	s.sessionMu.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		s.sessionMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.sessionLocks, key)
		}
		s.sessionMu.Unlock()
	}
}

func (s *UploadService) uploadTmpDir() string {
	if s.cfg != nil && strings.TrimSpace(s.cfg.UploadTmpDir) != "" {
		return s.cfg.UploadTmpDir
	}
	return "./data/tmp"
}

func (s *UploadService) sessionStagingDir(sessionID string) string {
	return filepath.Join(s.uploadTmpDir(), "sessions", sessionID)
}

func partBinPath(sessionDir string, partNumber int) string {
	return filepath.Join(sessionDir, fmt.Sprintf("part_%d.bin", partNumber))
}

func partTmpPath(sessionDir string, partNumber int) string {
	return filepath.Join(sessionDir, fmt.Sprintf("part_%d.tmp", partNumber))
}

func expectedPartSize(totalSize int64, chunkSize, totalChunks, partNumber int) int64 {
	if partNumber < totalChunks-1 {
		return int64(chunkSize)
	}
	return totalSize - int64(totalChunks-1)*int64(chunkSize)
}

func isValidBlake3Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func isValidSessionUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

func clampChunkSize(size int) int {
	if size == 0 {
		return defaultChunkSize
	}
	if size < minChunkSize {
		return minChunkSize
	}
	if size > maxChunkSize {
		return maxChunkSize
	}
	return size
}

func toSessionStatus(sess *domain.UploadSession) *UploadSessionStatus {
	chunks := make([]int, len(sess.UploadedChunks))
	copy(chunks, sess.UploadedChunks)
	sort.Ints(chunks)
	return &UploadSessionStatus{
		SessionID:      sess.ID,
		Status:         sess.Status,
		ChunkSize:      sess.ChunkSize,
		TotalChunks:    sess.TotalChunks,
		UploadedChunks: chunks,
		ExpiresAt:      sess.ExpiresAt,
	}
}

// Reconcile from committed files only. Work is proportional to the parts
// actually received, even when a client declares a very large total_size.
func (s *UploadService) reconcileSession(ctx context.Context, sess *domain.UploadSession) (*domain.UploadSession, error) {
	dir := s.sessionStagingDir(sess.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	present := make([]int, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "part_") || !strings.HasSuffix(name, ".bin") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "part_"), ".bin"))
		if err != nil || n < 0 || n >= sess.TotalChunks || name != filepath.Base(partBinPath(dir, n)) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() && info.Size() == expectedPartSize(sess.TotalSize, sess.ChunkSize, sess.TotalChunks, n) {
			present = append(present, n)
		}
	}
	sort.Ints(present)
	if slices.Equal(present, sess.UploadedChunks) {
		return sess, nil
	}
	return s.sessions.UpdateUploadSessionChunks(ctx, sess.ID, present)
}

func normalizeStringsUnique(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// InitUploadSession creates a new chunked upload session or resumes an existing OPEN session
// matching (expected_blake3, total_size). The second return value is true when resuming.
func (s *UploadService) InitUploadSession(ctx context.Context, in InitUploadSessionInput) (*UploadSessionStatus, bool, error) {
	filename := strings.TrimSpace(in.Filename)
	if filename == "" {
		return nil, false, fmt.Errorf("%w: filename is required", domain.ErrBadRequest)
	}
	hash := strings.ToLower(strings.TrimSpace(in.Blake3))
	if !isValidBlake3Hex(hash) {
		return nil, false, fmt.Errorf("%w: blake3 must be a 64-character hex string", domain.ErrBadRequest)
	}
	if in.TotalSize <= 0 {
		return nil, false, fmt.Errorf("%w: total_size must be positive", domain.ErrBadRequest)
	}
	maxTotalBytes := int64(32 << 30)
	if s.cfg != nil && s.cfg.MaxSessionTotalBytes > 0 {
		maxTotalBytes = s.cfg.MaxSessionTotalBytes
	}
	if in.TotalSize > maxTotalBytes {
		return nil, false, fmt.Errorf("%w: total_size exceeds maximum allowed session size", domain.ErrBadRequest)
	}
	chunkSize := clampChunkSize(in.ChunkSize)
	// Keep lookup and creation atomic for competing retries on this server.
	unlockInit := s.lockSession("init:" + hash)
	defer unlockInit()
	now := time.Now().UTC()
	existing, err := s.sessions.FindActiveUploadSession(ctx, hash, in.TotalSize, now)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, false, err
	}
	if existing != nil {
		unlock := s.lockSession(existing.ID)
		defer unlock()
		fresh, err := s.sessions.GetUploadSession(ctx, existing.ID)
		if err != nil {
			return nil, false, err
		}
		if fresh.Status == "OPEN" && time.Now().Before(fresh.ExpiresAt) {
			fresh, err = s.reconcileSession(ctx, fresh)
			if err != nil {
				return nil, false, err
			}
			return toSessionStatus(fresh), true, nil
		}
	}

	// The repository uses PostgreSQL INT for part numbers.
	totalChunks := 1 + (in.TotalSize-1)/int64(chunkSize)
	if totalChunks > math.MaxInt32 {
		return nil, false, fmt.Errorf("%w: too many upload parts", domain.ErrBadRequest)
	}
	flatten := true
	if in.FlattenCameraDirs != nil {
		flatten = *in.FlattenCameraDirs
	}
	relPath := strings.TrimSpace(in.RelPath)
	if relPath == "" {
		relPath = filepath.Base(filename)
	}
	mimeType := strings.TrimSpace(in.MimeType)
	if mimeType == "" {
		mimeType = resolveMIMEType(filename, "", nil)
	}

	created, err := s.sessions.CreateUploadSession(ctx, domain.UploadSession{
		Filename:          filename,
		RelPath:           relPath,
		MimeType:          mimeType,
		ExpectedBlake3:    hash,
		TotalSize:         in.TotalSize,
		ChunkSize:         chunkSize,
		TotalChunks:       int(totalChunks),
		UploadedChunks:    []int{},
		UploadSource:      strings.TrimSpace(in.UploadSource),
		FlattenCameraDirs: flatten,
		PolicyID:          in.PolicyID,
		EndpointIDs:       normalizeStringsUnique(in.EndpointIDs),
		Tags:              normalizeStringsUnique(in.Tags),
		BatchID:           in.BatchID,
		LivePhotoPairKey:  strings.TrimSpace(in.LivePhotoPairKey),
		PairAssetID:       in.PairAssetID,
		IsPublic:          in.IsPublic,
		Status:            "OPEN",
		ExpiresAt:         now.Add(sessionTTL),
	})
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(s.sessionStagingDir(created.ID), 0o700); err != nil {
		return nil, false, fmt.Errorf("create upload session staging dir: %w", err)
	}
	return toSessionStatus(created), false, nil
}

// GetUploadSession returns the current status and uploaded part list for a session.
func (s *UploadService) GetUploadSession(ctx context.Context, sessionID string) (*UploadSessionStatus, error) {
	sessionID = strings.TrimSpace(sessionID)
	if !isValidSessionUUID(sessionID) {
		return nil, fmt.Errorf("%w: invalid upload session id", domain.ErrBadRequest)
	}
	unlock := s.lockSession(strings.ToLower(sessionID))
	defer unlock()
	sess, err := s.sessions.GetUploadSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status == "OPEN" {
		if !time.Now().Before(sess.ExpiresAt) {
			sess, err = s.sessions.UpdateUploadSessionStatus(ctx, sess.ID, "EXPIRED", nil)
			_ = os.RemoveAll(s.sessionStagingDir(sess.ID))
		} else {
			sess, err = s.reconcileSession(ctx, sess)
		}
		if err != nil {
			return nil, err
		}
	}
	return toSessionStatus(sess), nil
}

// PutUploadSessionPart streams one 0-indexed part to disk, verifies exact expected byte length,
// and atomically records completion in the session's uploaded_chunks array.
func (s *UploadService) PutUploadSessionPart(ctx context.Context, sessionID string, partNumber int, body io.Reader) (*UploadSessionPartResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if !isValidSessionUUID(sessionID) {
		return nil, fmt.Errorf("%w: invalid upload session id", domain.ErrBadRequest)
	}
	if body == nil {
		return nil, fmt.Errorf("%w: part body is required", domain.ErrBadRequest)
	}
	// Retry requests must never truncate a concurrent writer's temporary file.
	unlockPart := s.lockSession(fmt.Sprintf("part:%s:%d", strings.ToLower(sessionID), partNumber))
	defer unlockPart()
	sess, err := s.sessions.GetUploadSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status != "OPEN" {
		return nil, domain.ErrConflict
	}
	if !time.Now().Before(sess.ExpiresAt) {
		return nil, fmt.Errorf("%w: upload session has expired", domain.ErrBadRequest)
	}
	if partNumber < 0 || partNumber >= sess.TotalChunks {
		return nil, fmt.Errorf("%w: part number out of range", domain.ErrBadRequest)
	}
	expected := expectedPartSize(sess.TotalSize, sess.ChunkSize, sess.TotalChunks, partNumber)
	dir := s.sessionStagingDir(sess.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create upload session dir: %w", err)
	}
	tmpPath := partTmpPath(dir, partNumber)
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open upload part: %w", err)
	}
	defer os.Remove(tmpPath)
	written, copyErr := io.Copy(f, io.LimitReader(body, expected+1))
	closeErr := f.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("write upload part: %w", copyErr)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if written != expected {
		return nil, fmt.Errorf("%w: part %d size mismatch (got %d, expected %d)", domain.ErrPayloadInvalid, partNumber, written, expected)
	}

	unlock := s.lockSession(sess.ID)
	defer unlock()
	fresh, err := s.sessions.GetUploadSession(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	if fresh.Status != "OPEN" || !time.Now().Before(fresh.ExpiresAt) {
		return nil, domain.ErrConflict
	}
	if err := os.Rename(tmpPath, partBinPath(dir, partNumber)); err != nil {
		return nil, fmt.Errorf("commit upload part: %w", err)
	}
	updated, err := s.sessions.AddUploadSessionChunk(ctx, sess.ID, partNumber)
	if err != nil {
		return nil, err
	}
	chunks := make([]int, len(updated.UploadedChunks))
	copy(chunks, updated.UploadedChunks)
	sort.Ints(chunks)
	return &UploadSessionPartResult{
		SessionID:      updated.ID,
		PartNumber:     partNumber,
		ReceivedBytes:  written,
		UploadedChunks: chunks,
	}, nil
}

// CompleteUploadSession validates all parts, stream-assembles and verifies BLAKE3 and total_size,
// ingests the asset through UploadService.Upload, optionally promotes pair_asset_id to LIVE_PHOTO,
// marks the session COMPLETED, and cleans up staging files.
func (s *UploadService) CompleteUploadSession(ctx context.Context, sessionID string) (*domain.Asset, error) {
	sessionID = strings.TrimSpace(sessionID)
	if !isValidSessionUUID(sessionID) {
		return nil, fmt.Errorf("%w: invalid upload session id", domain.ErrBadRequest)
	}
	unlock := s.lockSession(strings.ToLower(sessionID))
	defer unlock()
	sess, err := s.sessions.GetUploadSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status == "COMPLETED" && sess.AssetID != nil && *sess.AssetID != "" {
		return s.store.GetAsset(ctx, *sess.AssetID)
	}
	if sess.Status != "OPEN" {
		return nil, fmt.Errorf("%w: upload session cannot be completed from status %s", domain.ErrConflict, sess.Status)
	}
	if !time.Now().UTC().Before(sess.ExpiresAt) {
		_, _ = s.sessions.UpdateUploadSessionStatus(ctx, sess.ID, "EXPIRED", nil)
		_ = os.RemoveAll(s.sessionStagingDir(sess.ID))
		return nil, fmt.Errorf("%w: upload session has expired", domain.ErrBadRequest)
	}

	sessionDir := s.sessionStagingDir(sess.ID)
	for i := 0; i < sess.TotalChunks; i++ {
		p := partBinPath(sessionDir, i)
		fi, serr := os.Lstat(p)
		if serr != nil || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: missing part %d", domain.ErrPayloadInvalid, i)
		}
		exp := expectedPartSize(sess.TotalSize, sess.ChunkSize, sess.TotalChunks, i)
		if fi.Size() != exp {
			return nil, fmt.Errorf("%w: part %d size mismatch (got %d, expected %d)", domain.ErrPayloadInvalid, i, fi.Size(), exp)
		}
	}

	if _, err := s.sessions.UpdateUploadSessionStatus(ctx, sess.ID, "COMPLETING", nil); err != nil {
		return nil, err
	}
	completed := false
	defer func() {
		if !completed {
			// A disconnected client must be able to retry completion.
			resetCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_, _ = s.sessions.UpdateUploadSessionStatus(resetCtx, sess.ID, "OPEN", nil)
		}
	}()

	tmpDir := s.uploadTmpDir()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create upload temp dir: %w", err)
	}
	assembledFile, err := os.CreateTemp(tmpDir, "lv-assembled-*")
	if err != nil {
		return nil, fmt.Errorf("create assembled temp file: %w", err)
	}
	assembledPath := assembledFile.Name()
	defer func() { _ = os.Remove(assembledPath) }()

	hasher := blake3.New()
	mw := io.MultiWriter(assembledFile, hasher)
	var totalWritten int64
	buf := make([]byte, 128<<10)
	for i := 0; i < sess.TotalChunks; i++ {
		if err := ctx.Err(); err != nil {
			_ = assembledFile.Close()
			return nil, err
		}
		pf, oerr := os.Open(partBinPath(sessionDir, i))
		if oerr != nil {
			_ = assembledFile.Close()
			return nil, fmt.Errorf("%w: failed to open part %d", domain.ErrPayloadInvalid, i)
		}
		n, cerr := io.CopyBuffer(mw, io.LimitReader(pf, expectedPartSize(sess.TotalSize, sess.ChunkSize, sess.TotalChunks, i)+1), buf)
		_ = pf.Close()
		if cerr != nil {
			_ = assembledFile.Close()
			return nil, fmt.Errorf("assemble part %d: %w", i, cerr)
		}
		totalWritten += n
	}
	if err := assembledFile.Close(); err != nil {
		return nil, err
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if totalWritten != sess.TotalSize || !strings.EqualFold(actualHash, sess.ExpectedBlake3) {
		return nil, fmt.Errorf("%w: assembled file hash or size mismatch", domain.ErrPayloadInvalid)
	}

	flatten := sess.FlattenCameraDirs
	var uploadSource *string
	if strings.TrimSpace(sess.UploadSource) != "" {
		us := sess.UploadSource
		uploadSource = &us
	}
	if sess.PairAssetID != nil {
		photo, err := s.store.GetAsset(ctx, *sess.PairAssetID)
		if err != nil {
			return nil, err
		}
		if photo.MediaType != domain.MediaTypePhoto || !IsVideoFilename(sess.Filename, sess.MimeType) {
			return nil, fmt.Errorf("%w: pairing requires a photo and a video", domain.ErrBadRequest)
		}
	}
	asset, err := s.Upload(ctx, UploadInput{
		verified:          &verifiedUpload{path: assembledPath, hash: actualHash, size: totalWritten},
		Filename:          sess.Filename,
		ContentType:       sess.MimeType,
		RelPath:           sess.RelPath,
		BatchID:           sess.BatchID,
		UploadSource:      uploadSource,
		FlattenCameraDirs: &flatten,
		PolicyID:          sess.PolicyID,
		EndpointIDs:       sess.EndpointIDs,
		LivePhotoPairKey:  sess.LivePhotoPairKey,
		Tags:              sess.Tags,
		IsPublic:          sess.IsPublic,
	})
	if err != nil {
		return nil, err
	}

	if sess.PairAssetID != nil {
		if asset.MediaType != domain.MediaTypeVideo || asset.ID == *sess.PairAssetID {
			return nil, domain.ErrBadRequest
		}
		promoted, perr := s.store.PromoteAssetToLivePhoto(ctx, *sess.PairAssetID, asset.ID, asset.DurationMS, asset.VideoCodec, asset.FPS)
		if perr != nil {
			return nil, perr
		}
		asset = promoted
		if len(sess.Tags) > 0 {
			asset, err = s.tagAndGetAsset(ctx, asset.ID, sess.Tags)
			if err != nil {
				return nil, err
			}
		}
	}

	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.sessions.UpdateUploadSessionStatus(finishCtx, sess.ID, "COMPLETED", &asset.ID); err != nil {
		return nil, err
	}
	completed = true
	_ = os.RemoveAll(sessionDir)
	return asset, nil
}

type staleSessionReaperStore interface {
	ExpireStaleUploadSessions(ctx context.Context, now time.Time) ([]string, error)
}

// SweepExpiredSessions transitions expired upload sessions to EXPIRED and deletes orphaned staging directories.
func (s *UploadService) SweepExpiredSessions(ctx context.Context) {
	now := time.Now().UTC()
	if reaper, ok := s.sessions.(staleSessionReaperStore); ok {
		if ids, err := reaper.ExpireStaleUploadSessions(ctx, now); err == nil {
			for _, id := range ids {
				if isValidSessionUUID(id) {
					_ = os.RemoveAll(s.sessionStagingDir(id))
				}
			}
		}
	}
	sessionsRoot := filepath.Join(s.uploadTmpDir(), "sessions")
	entries, err := os.ReadDir(sessionsRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if !isValidSessionUUID(id) {
			continue
		}
		sess, gerr := s.sessions.GetUploadSession(ctx, id)
		if errors.Is(gerr, domain.ErrNotFound) {
			if info, ierr := entry.Info(); ierr == nil && now.Sub(info.ModTime()) > sessionTTL {
				_ = os.RemoveAll(filepath.Join(sessionsRoot, id))
			}
			continue
		}
		if gerr == nil && (sess.Status == "EXPIRED" || sess.Status == "COMPLETED" || now.Sub(sess.ExpiresAt) > time.Hour) {
			_ = os.RemoveAll(filepath.Join(sessionsRoot, id))
		}
	}
}

// StartSessionReaper runs SweepExpiredSessions on startup and periodically until ctx is canceled.
func (s *UploadService) StartSessionReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	go func() {
		s.SweepExpiredSessions(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.SweepExpiredSessions(ctx)
			}
		}
	}()
}

// memUploadSessionStore provides a concurrent-safe in-memory UploadSessionStore fallback
// when the configured Store does not implement UploadSessionStore (such as lightweight test mocks).
type memUploadSessionStore struct {
	mu       sync.Mutex
	sessions map[string]*domain.UploadSession
}

func newMemUploadSessionStore() *memUploadSessionStore {
	return &memUploadSessionStore{
		sessions: make(map[string]*domain.UploadSession),
	}
}

func newRandomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func cloneUploadSession(s *domain.UploadSession) *domain.UploadSession {
	cp := *s
	cp.UploadedChunks = append([]int{}, s.UploadedChunks...)
	cp.EndpointIDs = append([]string{}, s.EndpointIDs...)
	cp.Tags = append([]string{}, s.Tags...)
	return &cp
}

func (m *memUploadSessionStore) FindActiveUploadSession(_ context.Context, expectedBlake3 string, totalSize int64, now time.Time) (*domain.UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hash := strings.ToLower(strings.TrimSpace(expectedBlake3))
	var best *domain.UploadSession
	for _, s := range m.sessions {
		if s.ExpectedBlake3 == hash && s.TotalSize == totalSize && s.Status == "OPEN" && s.ExpiresAt.After(now) {
			if best == nil || s.ExpiresAt.After(best.ExpiresAt) {
				best = s
			}
		}
	}
	if best == nil {
		return nil, domain.ErrNotFound
	}
	return cloneUploadSession(best), nil
}

func (m *memUploadSessionStore) CreateUploadSession(_ context.Context, in domain.UploadSession) (*domain.UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if in.ID == "" {
		in.ID = newRandomUUID()
	}
	in.ExpectedBlake3 = strings.ToLower(strings.TrimSpace(in.ExpectedBlake3))
	if in.Status == "" {
		in.Status = "OPEN"
	}
	in.CreatedAt = now
	in.UpdatedAt = now
	stored := cloneUploadSession(&in)
	m.sessions[stored.ID] = stored
	return cloneUploadSession(stored), nil
}

func (m *memUploadSessionStore) GetUploadSession(_ context.Context, sessionID string) (*domain.UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneUploadSession(s), nil
}

func (m *memUploadSessionStore) AddUploadSessionChunk(_ context.Context, sessionID string, partNumber int) (*domain.UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if s.Status != "OPEN" {
		return nil, domain.ErrConflict
	}
	if i, exists := slices.BinarySearch(s.UploadedChunks, partNumber); !exists {
		s.UploadedChunks = slices.Insert(s.UploadedChunks, i, partNumber)
	}
	s.UpdatedAt = time.Now().UTC()
	return cloneUploadSession(s), nil
}

func (m *memUploadSessionStore) UpdateUploadSessionChunks(_ context.Context, sessionID string, uploadedChunks []int) (*domain.UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	chunks := slices.Clone(uploadedChunks)
	sort.Ints(chunks)
	s.UploadedChunks = slices.Compact(chunks)
	s.UpdatedAt = time.Now().UTC()
	return cloneUploadSession(s), nil
}

func (m *memUploadSessionStore) UpdateUploadSessionStatus(_ context.Context, sessionID, status string, assetID *string) (*domain.UploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if status == "COMPLETING" && s.Status != "OPEN" {
		return nil, domain.ErrConflict
	}
	s.Status = status
	if assetID != nil {
		id := *assetID
		s.AssetID = &id
	}
	s.UpdatedAt = time.Now().UTC()
	return cloneUploadSession(s), nil
}

func (m *memUploadSessionStore) ExpireStaleUploadSessions(_ context.Context, now time.Time) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, s := range m.sessions {
		if (s.Status == "OPEN" && !now.Before(s.ExpiresAt)) ||
			(s.Status == "COMPLETING" && !now.Add(-time.Hour).Before(s.ExpiresAt)) {
			s.Status = "EXPIRED"
			s.UpdatedAt = now
			ids = append(ids, id)
		}
	}
	return ids, nil
}
