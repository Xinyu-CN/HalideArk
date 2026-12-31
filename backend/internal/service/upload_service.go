package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
)

// PrecheckItem represents one client-computed BLAKE3 lookup request.
type PrecheckItem struct {
	Blake3   string `json:"blake3"`
	Filename string `json:"filename,omitempty"`
	RelPath  string `json:"rel_path,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// PrecheckResult reports whether a BLAKE3 hash already exists in the library and its replica health.
type PrecheckResult struct {
	Blake3          string   `json:"blake3"`
	Exists          bool     `json:"exists"`
	AssetID         *string  `json:"asset_id,omitempty"`
	HealthyReplicas int      `json:"healthy_replicas"`
	TotalReplicas   int      `json:"total_replicas"`
	EndpointIDs     []string `json:"endpoint_ids"`
	ReplicaComplete bool     `json:"replica_complete"`
}

// CreateBatchInput configures a multi-file upload batch.
type CreateBatchInput struct {
	UploadSource      string
	FlattenCameraDirs bool
	PolicyID          *string
	EndpointIDs       []string
}

// verifiedUpload is produced only after assembling and verifying a session.
// Reuse that file during ingestion instead of staging a second copy of a large video.
type verifiedUpload struct {
	path string
	hash string
	size int64
}

// StagedUploadFile holds a streamed, BLAKE3-hashed upload payload stored inside UploadTmpDir.
type StagedUploadFile struct {
	Path string
	Hash string
	Size int64
	MIME string
}

// Cleanup removes the temporary staged upload file if it still exists.
func (f *StagedUploadFile) Cleanup() {
	if f != nil && f.Path != "" {
		_ = os.Remove(f.Path)
	}
}

// UploadInput carries a streamed upload request.
type UploadInput struct {
	File              io.Reader
	StagedFile        *StagedUploadFile
	verified          *verifiedUpload
	Filename          string
	ContentType       string
	MotionFile        io.Reader
	StagedMotionFile  *StagedUploadFile
	MotionFilename    string
	MotionContentType string
	RelPath           string
	BatchID           *string
	UploadSource      *string
	FlattenCameraDirs *bool
	PolicyID          *string
	EndpointIDs       []string
	LivePhotoPairKey  string
	LiveContentID     string
	Tags              []string
	IsPublic          bool
}

// UploadService handles BLAKE3 precheck, streaming intake, camera path flattening,
// Live Photo dual-track pairing, replica routing, derivative generation, and Public Edge sync.
type UploadService struct {
	cfg          *config.Config
	store        Store
	sessions     UploadSessionStore
	media        domain.MediaProcessor
	pairer       domain.LivePhotoPairer
	build        domain.DriverBuilder
	resolver     domain.PathResolver
	replicator   domain.ReplicationManager
	derivatives  *cache.DerivativeStore
	pairKeys     *cache.TTLCache[string]
	sessionMu    sync.Mutex
	sessionLocks map[string]*sessionLock
}

// NewUploadService constructs an UploadService from Dependencies.
func NewUploadService(d Dependencies) *UploadService {
	sessionStore, ok := d.Store.(UploadSessionStore)
	if !ok {
		sessionStore = newMemUploadSessionStore()
	}
	return &UploadService{
		cfg:          d.Config,
		store:        d.Store,
		sessions:     sessionStore,
		media:        d.MediaProcessor,
		pairer:       d.LivePhotoPairer,
		build:        d.DriverBuilder,
		resolver:     d.PathResolver,
		replicator:   d.Replicator,
		derivatives:  d.Derivatives,
		pairKeys:     cache.NewTTLCache[string](8192),
		sessionLocks: make(map[string]*sessionLock),
	}
}

// Precheck performs instant BLAKE3 deduplication lookup across primary and Live Photo video hashes
// and reports replica completeness per matched asset.
func (s *UploadService) Precheck(ctx context.Context, items []PrecheckItem) ([]PrecheckResult, error) {
	hashes := make([]string, 0, len(items))
	for _, it := range items {
		hashes = append(hashes, strings.ToLower(strings.TrimSpace(it.Blake3)))
	}
	found, err := s.store.PrecheckBlake3(ctx, hashes)
	if err != nil {
		return nil, err
	}

	assetIDSet := make(map[string]struct{}, len(found))
	assetIDs := make([]string, 0, len(found))
	for _, id := range found {
		if _, seen := assetIDSet[id]; !seen {
			assetIDSet[id] = struct{}{}
			assetIDs = append(assetIDs, id)
		}
	}

	summaries := make(map[string]domain.ReplicaHealthSummary, len(assetIDs))
	if len(assetIDs) > 0 {
		if prs, ok := s.store.(PrecheckReplicaStore); ok {
			summaries, err = prs.ListReplicaHealthSummary(ctx, assetIDs)
			if err != nil {
				return nil, err
			}
		} else {
			for _, id := range assetIDs {
				asset, gerr := s.store.GetAsset(ctx, id)
				if errors.Is(gerr, domain.ErrNotFound) {
					continue
				}
				if gerr != nil {
					return nil, gerr
				}
				sum := domain.ReplicaHealthSummary{
					TotalReplicas: len(asset.Replicas),
					EndpointIDs:   []string{},
				}
				epSeen := make(map[string]struct{}, len(asset.Replicas))
				for _, rep := range asset.Replicas {
					if rep.Status == domain.ReplicaStatusHealthy {
						sum.HealthyReplicas++
						if _, seen := epSeen[rep.EndpointID]; !seen {
							epSeen[rep.EndpointID] = struct{}{}
							sum.EndpointIDs = append(sum.EndpointIDs, rep.EndpointID)
						}
					}
				}
				sort.Strings(sum.EndpointIDs)
				summaries[id] = sum
			}
		}
	}

	results := make([]PrecheckResult, 0, len(items))
	for _, it := range items {
		h := strings.ToLower(strings.TrimSpace(it.Blake3))
		r := PrecheckResult{
			Blake3:      h,
			EndpointIDs: []string{},
		}
		if id, ok := found[h]; ok {
			idCopy := id
			r.Exists = true
			r.AssetID = &idCopy
			if sum, ok := summaries[id]; ok {
				r.HealthyReplicas = sum.HealthyReplicas
				r.TotalReplicas = sum.TotalReplicas
				if len(sum.EndpointIDs) > 0 {
					r.EndpointIDs = append([]string{}, sum.EndpointIDs...)
				}
				r.ReplicaComplete = r.Exists && sum.TotalReplicas > 0 && sum.HealthyReplicas == sum.TotalReplicas
			}
		}
		results = append(results, r)
	}
	return results, nil
}

// CreateBatch opens a new multi-file upload batch.
func (s *UploadService) CreateBatch(ctx context.Context, in CreateBatchInput) (*domain.UploadBatch, error) {
	return s.store.CreateUploadBatch(ctx, domain.UploadBatch{
		UploadSource:      strings.TrimSpace(in.UploadSource),
		FlattenCameraDirs: in.FlattenCameraDirs,
		PolicyID:          in.PolicyID,
		EndpointIDs:       in.EndpointIDs,
	})
}

// StageUploadPart streams a single multipart file section directly into UploadTmpDir while computing BLAKE3.
func (s *UploadService) StageUploadPart(r io.Reader, filename, contentType string) (*StagedUploadFile, error) {
	tmpDir := s.uploadTmpDir()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create upload temp dir: %w", err)
	}
	p, h, sz, mimeType, err := streamToTempAndHash(r, tmpDir, filename, contentType)
	if err != nil {
		return nil, err
	}
	return &StagedUploadFile{
		Path: p,
		Hash: h,
		Size: sz,
		MIME: mimeType,
	}, nil
}

// Upload ingests a photo, Live Photo pair, or standalone video with streaming BLAKE3 hashing.
func (s *UploadService) Upload(ctx context.Context, in UploadInput) (*domain.Asset, error) {
	if (in.File == nil && in.StagedFile == nil && in.verified == nil) || strings.TrimSpace(in.Filename) == "" {
		return nil, fmt.Errorf("%w: file is required", domain.ErrBadRequest)
	}
	tmpDir := s.uploadTmpDir()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create upload temp dir: %w", err)
	}

	var primaryPath, primaryHash, detectedMIME string
	var primarySize int64
	var err error
	switch {
	case in.verified != nil:
		primaryPath, primaryHash, primarySize = in.verified.path, in.verified.hash, in.verified.size
		detectedMIME = resolveMIMEType(in.Filename, in.ContentType, nil)
	case in.StagedFile != nil:
		primaryPath, primaryHash, primarySize, detectedMIME = in.StagedFile.Path, in.StagedFile.Hash, in.StagedFile.Size, in.StagedFile.MIME
		defer in.StagedFile.Cleanup()
	default:
		primaryPath, primaryHash, primarySize, detectedMIME, err = streamToTempAndHash(in.File, tmpDir, in.Filename, in.ContentType)
		if err != nil {
			return nil, err
		}
		defer os.Remove(primaryPath)
	}

	var motionPath, motionHash, motionMIME string
	var motionSize int64
	hasMotion := (in.StagedMotionFile != nil || in.MotionFile != nil) && strings.TrimSpace(in.MotionFilename) != ""
	if hasMotion {
		if in.StagedMotionFile != nil {
			motionPath, motionHash, motionSize, motionMIME = in.StagedMotionFile.Path, in.StagedMotionFile.Hash, in.StagedMotionFile.Size, in.StagedMotionFile.MIME
			defer in.StagedMotionFile.Cleanup()
		} else {
			motionPath, motionHash, motionSize, motionMIME, err = streamToTempAndHash(in.MotionFile, tmpDir, in.MotionFilename, in.MotionContentType)
			if err != nil {
				return nil, err
			}
			defer func() { _ = os.Remove(motionPath) }()
		}
	}

	// Return existing asset cleanly if content hash already exists.
	if existing, err := s.store.GetAssetByPrimaryBlake3(ctx, primaryHash); err == nil {
		if hasMotion && existing.MediaType == domain.MediaTypePhoto && existing.LiveVideoBlake3 == nil {
			promoted, perr := s.attachMotionToExisting(ctx, existing, motionPath, motionHash, motionSize, in.MotionFilename, motionMIME, in)
			if perr != nil {
				return nil, perr
			}
			existing = promoted
		}
		if len(in.Tags) > 0 {
			return s.tagAndGetAsset(ctx, existing.ID, in.Tags)
		}
		return existing, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}

	var batch *domain.UploadBatch
	if in.BatchID != nil && *in.BatchID != "" {
		b, err := s.store.GetUploadBatch(ctx, *in.BatchID)
		if err != nil {
			return nil, err
		}
		batch = b
	}

	flatten := false
	uploadSource := ""
	policyID := in.PolicyID
	endpointIDs := in.EndpointIDs
	if batch != nil {
		flatten = batch.FlattenCameraDirs
		uploadSource = batch.UploadSource
		if policyID == nil {
			policyID = batch.PolicyID
		}
		if len(endpointIDs) == 0 {
			endpointIDs = batch.EndpointIDs
		}
	}
	if in.FlattenCameraDirs != nil {
		flatten = *in.FlattenCameraDirs
	}
	if in.UploadSource != nil && strings.TrimSpace(*in.UploadSource) != "" {
		uploadSource = strings.TrimSpace(*in.UploadSource)
	}

	rawRel := strings.TrimSpace(in.RelPath)
	if rawRel == "" {
		rawRel = filepath.Base(in.Filename)
	}
	cleanedRel := FlattenCameraRelPath(rawRel, flatten)
	if cleanedRel == "" {
		cleanedRel = filepath.Base(in.Filename)
	}
	dirPart, filePart := SplitRelPath(cleanedRel)
	if filePart == "" {
		filePart = filepath.Base(in.Filename)
	}
	if dirPart == "" {
		cleanedRel = filePart
	} else {
		cleanedRel = dirPart + "/" + filePart
	}

	var folderID *string
	if dirPart != "" {
		folder, err := s.store.EnsureFolderPath(ctx, dirPart)
		if err != nil {
			return nil, err
		}
		if folder != nil {
			idCopy := folder.ID
			folderID = &idCopy
		}
	}

	syncEndpoints, asyncEndpoints, err := s.resolveEndpoints(ctx, policyID, endpointIDs)
	if err != nil {
		return nil, err
	}
	if len(syncEndpoints) == 0 {
		return nil, fmt.Errorf("%w: no enabled storage endpoint available", domain.ErrBadRequest)
	}

	isVideo := IsVideoFilename(filePart, detectedMIME) && !hasMotion
	mediaType := domain.MediaTypePhoto
	if isVideo {
		mediaType = domain.MediaTypeVideo
	} else if hasMotion {
		mediaType = domain.MediaTypeLivePhoto
	}

	// Build desired motion relative path aligned with the primary file directory and stem.
	motionRelDesired := ""
	motionFileBase := ""
	if hasMotion {
		motionExt := path.Ext(in.MotionFilename)
		if motionExt == "" {
			motionExt = ".MOV"
		}
		stem := strings.TrimSuffix(filePart, path.Ext(filePart))
		motionFileBase = stem + motionExt
		if dirPart == "" {
			motionRelDesired = motionFileBase
		} else {
			motionRelDesired = dirPart + "/" + motionFileBase
		}
	}

	// Resolve collision-safe physical paths against the primary sync endpoint.
	resolvedPrimary := cleanedRel
	resolvedMotion := motionRelDesired
	primaryDriver, drvErr := s.build(syncEndpoints[0])
	if drvErr != nil {
		return nil, drvErr
	}
	if s.resolver != nil {
		lookup := func(lctx context.Context, rel string) (string, bool, error) {
			return s.store.LookupStoragePathHash(lctx, syncEndpoints[0].ID, rel)
		}
		if hasMotion {
			rp, rm, err := s.resolver.ResolvePairPath(ctx, primaryDriver, cleanedRel, primaryHash, motionRelDesired, motionHash, lookup)
			if err != nil {
				return nil, err
			}
			resolvedPrimary, resolvedMotion = rp, rm
		} else {
			rp, _, err := s.resolver.ResolvePath(ctx, primaryDriver, cleanedRel, primaryHash, lookup)
			if err != nil {
				return nil, err
			}
			resolvedPrimary = rp
		}
	}

	// Inspect metadata before database insert.
	asset := domain.Asset{
		FolderID:         folderID,
		UploadBatchID:    in.BatchID,
		MediaType:        mediaType,
		OriginalFilename: filePart,
		OriginalRelPath:  resolvedPrimary,
		PrimaryBlake3:    primaryHash,
		MimeType:         detectedMIME,
		FileSize:         primarySize,
		UploadSource:     uploadSource,
		ExifRaw:          map[string]any{},
		IsPublic:         in.IsPublic,
	}

	var thumbBytes, previewBytes, posterBytes []byte
	if isVideo {
		if s.media != nil {
			if vm, err := s.media.InspectVideo(ctx, primaryPath); err == nil && vm != nil {
				asset.Width = vm.Width
				asset.Height = vm.Height
				if vm.DurationMS > 0 {
					d := vm.DurationMS
					asset.DurationMS = &d
				}
				if vm.VideoCodec != "" {
					vc := vm.VideoCodec
					asset.VideoCodec = &vc
				}
				if vm.FPS > 0 {
					fps := vm.FPS
					asset.FPS = &fps
				}
				if vm.MimeType != "" {
					asset.MimeType = vm.MimeType
				}
				asset.CapturedAt = vm.CapturedAt
				asset.CameraMake = vm.CameraMake
				asset.CameraModel = vm.CameraModel
				asset.LiveContentID = vm.LiveContentID
				if vm.RawMetadata != nil {
					asset.ExifRaw = vm.RawMetadata
				}
			} else if err != nil {
				slog.Warn("video inspection failed", "filename", filePart, "err", err)
			}
			if pb, pw, ph, err := s.media.ExtractVideoPoster(ctx, primaryPath); err == nil && len(pb) > 0 {
				if asset.Width == 0 {
					asset.Width = pw
					asset.Height = ph
				}
				if dr, err := s.media.GenerateDerivatives(ctx, pb, domain.DerivativeOptions{
					ThumbMaxEdge:   600,
					PreviewMaxEdge: 2048,
				}); err == nil && dr != nil {
					thumbBytes = dr.ThumbWebP
					previewBytes = dr.PreviewWebP
					// ffmpeg returns PNG. The poster endpoint and Public Edge serve WebP.
					posterBytes = dr.PreviewWebP
					asset.ThumbHash = dr.ThumbHash
				}
			} else if err != nil {
				slog.Warn("video poster extraction failed", "filename", filePart, "err", err)
			}
		}
	} else {
		photoData, err := os.ReadFile(primaryPath)
		if err != nil {
			return nil, err
		}
		if s.media != nil {
			if pm, err := s.media.InspectPhoto(ctx, photoData, filePart); err == nil && pm != nil {
				asset.Width = pm.Width
				asset.Height = pm.Height
				if pm.MimeType != "" {
					asset.MimeType = pm.MimeType
				}
				asset.CapturedAt = pm.CapturedAt
				asset.CameraMake = pm.CameraMake
				asset.CameraModel = pm.CameraModel
				asset.LensModel = pm.LensModel
				asset.FocalLengthMM = pm.FocalLengthMM
				asset.Aperture = pm.Aperture
				asset.ShutterSpeed = pm.ShutterSpeed
				asset.ShutterSeconds = pm.ShutterSeconds
				asset.ISO = pm.ISO
				asset.GPSLat = pm.GPSLat
				asset.GPSLon = pm.GPSLon
				asset.LiveContentID = pm.LiveContentID
				if pm.ExifRaw != nil {
					asset.ExifRaw = pm.ExifRaw
				}
			} else if err != nil {
				slog.Warn("photo inspection failed", "filename", filePart, "err", err)
			}
			if dr, err := s.media.GenerateDerivatives(ctx, photoData, domain.DerivativeOptions{
				ThumbMaxEdge:   600,
				PreviewMaxEdge: 2048,
			}); err == nil && dr != nil {
				thumbBytes = dr.ThumbWebP
				previewBytes = dr.PreviewWebP
				asset.ThumbHash = dr.ThumbHash
				if asset.Width == 0 {
					asset.Width = dr.Width
					asset.Height = dr.Height
				}
			} else if err != nil {
				slog.Warn("photo derivative generation failed", "filename", filePart, "err", err)
			}
		}
		if hasMotion {
			mh := motionHash
			mf := path.Base(resolvedMotion)
			mr := resolvedMotion
			mm := motionMIME
			ms := motionSize
			asset.LiveVideoBlake3 = &mh
			asset.LiveVideoFilename = &mf
			asset.LiveVideoRelPath = &mr
			asset.LiveVideoMimeType = &mm
			asset.LiveVideoSize = &ms
			if s.media != nil {
				if vm, err := s.media.InspectVideo(ctx, motionPath); err == nil && vm != nil {
					if vm.DurationMS > 0 {
						d := vm.DurationMS
						asset.DurationMS = &d
					}
					if vm.VideoCodec != "" {
						vc := vm.VideoCodec
						asset.VideoCodec = &vc
					}
					if vm.FPS > 0 {
						fps := vm.FPS
						asset.FPS = &fps
					}
					if asset.LiveContentID == nil && vm.LiveContentID != nil {
						asset.LiveContentID = vm.LiveContentID
					}
				} else if err != nil {
					slog.Warn("live photo motion inspection failed", "filename", mf, "err", err)
				}
			}
		}
	}

	if asset.LiveContentID == nil {
		if cid := strings.TrimSpace(in.LiveContentID); cid != "" {
			asset.LiveContentID = &cid
		}
	}

	// Write synchronously to sync endpoints before returning success.
	type syncOutcome struct {
		ep        domain.StorageEndpoint
		component domain.ComponentType
		relPath   string
		hash      string
		size      int64
		status    domain.ReplicaStatus
		errMsg    string
	}
	outcomes := make([]syncOutcome, 0, len(syncEndpoints)*(1+boolToInt(hasMotion)))
	healthyPrimary := 0
	for _, ep := range syncEndpoints {
		drv, err := s.build(ep)
		if err != nil {
			outcomes = append(outcomes, syncOutcome{ep: ep, component: domain.ComponentPrimary, relPath: resolvedPrimary, hash: primaryHash, size: primarySize, status: domain.ReplicaStatusFailed, errMsg: err.Error()})
			continue
		}
		if err := putFile(ctx, drv, resolvedPrimary, primaryPath, primarySize, asset.MimeType); err != nil {
			outcomes = append(outcomes, syncOutcome{ep: ep, component: domain.ComponentPrimary, relPath: resolvedPrimary, hash: primaryHash, size: primarySize, status: domain.ReplicaStatusFailed, errMsg: err.Error()})
		} else {
			healthyPrimary++
			outcomes = append(outcomes, syncOutcome{ep: ep, component: domain.ComponentPrimary, relPath: resolvedPrimary, hash: primaryHash, size: primarySize, status: domain.ReplicaStatusHealthy})
		}
		if hasMotion {
			if err := putFile(ctx, drv, resolvedMotion, motionPath, motionSize, motionMIME); err != nil {
				outcomes = append(outcomes, syncOutcome{ep: ep, component: domain.ComponentLiveVideo, relPath: resolvedMotion, hash: motionHash, size: motionSize, status: domain.ReplicaStatusFailed, errMsg: err.Error()})
			} else {
				outcomes = append(outcomes, syncOutcome{ep: ep, component: domain.ComponentLiveVideo, relPath: resolvedMotion, hash: motionHash, size: motionSize, status: domain.ReplicaStatusHealthy})
			}
		}
	}
	if healthyPrimary == 0 {
		return nil, fmt.Errorf("failed to store primary file on any synchronous endpoint")
	}

	created, err := s.store.CreateAsset(ctx, asset)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	var sourceEP domain.StorageEndpoint
	hasSourceEP := false
	persistedHealthyPrimary := 0
	for _, out := range outcomes {
		var actualSize *int64
		var errPtr *string
		var verifiedAt *time.Time
		if out.status == domain.ReplicaStatusHealthy {
			sz := out.size
			actualSize = &sz
			verifiedAt = &now
		} else if out.errMsg != "" {
			msg := out.errMsg
			errPtr = &msg
		}
		if _, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
			AssetID:        created.ID,
			EndpointID:     out.ep.ID,
			ComponentType:  out.component,
			StorageRelPath: out.relPath,
			ExpectedBlake3: out.hash,
			ExpectedSize:   out.size,
			ActualSize:     actualSize,
			Status:         out.status,
			ErrorMessage:   errPtr,
			LastVerifiedAt: verifiedAt,
		}); rerr != nil {
			slog.Warn("persist sync replica record failed", "asset_id", created.ID, "endpoint_id", out.ep.ID, "err", rerr)
			continue
		}
		if out.status == domain.ReplicaStatusHealthy && out.component == domain.ComponentPrimary {
			persistedHealthyPrimary++
			if !hasSourceEP {
				sourceEP = out.ep
				hasSourceEP = true
			}
		}
	}
	if persistedHealthyPrimary == 0 {
		_ = s.store.DeleteAsset(ctx, created.ID)
		return nil, fmt.Errorf("failed to persist primary replica metadata")
	}

	// Schedule asynchronous replicas.
	if hasSourceEP && s.replicator != nil {
		for _, ep := range asyncEndpoints {
			if _, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
				AssetID:        created.ID,
				EndpointID:     ep.ID,
				ComponentType:  domain.ComponentPrimary,
				StorageRelPath: resolvedPrimary,
				ExpectedBlake3: primaryHash,
				ExpectedSize:   primarySize,
				Status:         domain.ReplicaStatusSyncing,
			}); rerr == nil {
				if qerr := s.replicator.Enqueue(domain.ReplicationTask{
					AssetID:        created.ID,
					ComponentType:  domain.ComponentPrimary,
					SourceEndpoint: sourceEP,
					SourceRelPath:  resolvedPrimary,
					TargetEndpoint: ep,
					TargetRelPath:  resolvedPrimary,
					ExpectedBlake3: primaryHash,
					ExpectedSize:   primarySize,
					ContentType:    created.MimeType,
				}); qerr != nil {
					_ = s.store.UpdateReplicaStatusByKey(ctx, created.ID, ep.ID, domain.ComponentPrimary, domain.ReplicaStatusFailed, nil, qerr.Error())
				}
			}
			if hasMotion {
				if _, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
					AssetID:        created.ID,
					EndpointID:     ep.ID,
					ComponentType:  domain.ComponentLiveVideo,
					StorageRelPath: resolvedMotion,
					ExpectedBlake3: motionHash,
					ExpectedSize:   motionSize,
					Status:         domain.ReplicaStatusSyncing,
				}); rerr == nil {
					if qerr := s.replicator.Enqueue(domain.ReplicationTask{
						AssetID:        created.ID,
						ComponentType:  domain.ComponentLiveVideo,
						SourceEndpoint: sourceEP,
						SourceRelPath:  resolvedMotion,
						TargetEndpoint: ep,
						TargetRelPath:  resolvedMotion,
						ExpectedBlake3: motionHash,
						ExpectedSize:   motionSize,
						ContentType:    motionMIME,
					}); qerr != nil {
						_ = s.store.UpdateReplicaStatusByKey(ctx, created.ID, ep.ID, domain.ComponentLiveVideo, domain.ReplicaStatusFailed, nil, qerr.Error())
					}
				}
			}
		}
	}

	// Persist local derivatives and mark readiness.
	thumbReady := false
	previewReady := false
	if s.derivatives != nil {
		if len(thumbBytes) > 0 {
			if err := s.derivatives.Put(created.ID, cache.DerivativeThumb, thumbBytes); err == nil {
				thumbReady = true
			}
		}
		if len(previewBytes) > 0 {
			if err := s.derivatives.Put(created.ID, cache.DerivativePreview, previewBytes); err == nil {
				previewReady = true
			}
		}
		if len(posterBytes) > 0 {
			if err := s.derivatives.Put(created.ID, cache.DerivativePoster, posterBytes); err == nil {
				if !thumbReady {
					thumbReady = true
				}
			}
		}
	}
	_ = s.store.UpdateAssetDerivatives(ctx, created.ID, created.ThumbHash, thumbReady, previewReady, created.Width, created.Height, nil, nil)

	if batch != nil {
		pairedDelta := 0
		if hasMotion {
			pairedDelta = 1
		}
		_ = s.store.IncrementUploadBatchFiles(ctx, batch.ID, 1, pairedDelta)
		if key := strings.TrimSpace(in.LivePhotoPairKey); key != "" {
			s.pairKeys.Set(batch.ID+":"+created.ID, key, 2*time.Hour)
		}
	}

	if created.IsPublic {
		_ = s.SyncAssetToPublicEdge(ctx, created.ID, nil)
	}
	return s.tagAndGetAsset(ctx, created.ID, in.Tags)
}

func (s *UploadService) tagAndGetAsset(ctx context.Context, id string, tags []string) (*domain.Asset, error) {
	if len(tags) > 0 {
		if _, err := s.store.BatchTagAssets(ctx, []string{id}, tags, nil); err != nil {
			return nil, fmt.Errorf("apply upload tags: %w", err)
		}
	}
	return s.store.GetAsset(ctx, id)
}

func (s *UploadService) attachMotionToExisting(ctx context.Context, existing *domain.Asset, motionPath, motionHash string, motionSize int64, motionFilename, motionMIME string, in UploadInput) (*domain.Asset, error) {
	dirPart, primaryBase := SplitRelPath(existing.OriginalRelPath)
	ext := path.Ext(motionFilename)
	if ext == "" {
		ext = ".MOV"
	}
	stem := strings.TrimSuffix(primaryBase, path.Ext(primaryBase))
	motionRel := stem + ext
	if dirPart != "" {
		motionRel = dirPart + "/" + motionRel
	}
	endpoints, err := s.store.ListEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	var synced []domain.AssetReplica
	now := time.Now()
	for _, ep := range endpoints {
		if !ep.IsEnabled {
			continue
		}
		hasPrimary := false
		for _, r := range existing.Replicas {
			if r.EndpointID == ep.ID && r.ComponentType == domain.ComponentPrimary && r.Status == domain.ReplicaStatusHealthy {
				hasPrimary = true
				break
			}
		}
		if !hasPrimary {
			continue
		}
		drv, err := s.build(ep)
		if err != nil {
			continue
		}
		if err := putFile(ctx, drv, motionRel, motionPath, motionSize, motionMIME); err != nil {
			continue
		}
		sz := motionSize
		rep, err := s.store.UpsertReplica(ctx, domain.AssetReplica{
			AssetID:        existing.ID,
			EndpointID:     ep.ID,
			ComponentType:  domain.ComponentLiveVideo,
			StorageRelPath: motionRel,
			ExpectedBlake3: motionHash,
			ExpectedSize:   motionSize,
			ActualSize:     &sz,
			Status:         domain.ReplicaStatusHealthy,
			LastVerifiedAt: &now,
		})
		if err == nil {
			synced = append(synced, *rep)
		}
	}
	if len(synced) == 0 {
		return existing, nil
	}
	// Promote via a temporary video asset record so replica transfer and metadata stay consistent.
	var durationMS *int
	var codec *string
	var fps *float64
	var liveID *string
	if cid := strings.TrimSpace(in.LiveContentID); cid != "" {
		liveID = &cid
	}
	if s.media != nil {
		if vm, err := s.media.InspectVideo(ctx, motionPath); err == nil && vm != nil {
			if vm.LiveContentID != nil {
				liveID = vm.LiveContentID
			}
			if vm.DurationMS > 0 {
				d := vm.DurationMS
				durationMS = &d
			}
			if vm.VideoCodec != "" {
				vc := vm.VideoCodec
				codec = &vc
			}
			if vm.FPS > 0 {
				f := vm.FPS
				fps = &f
			}
		}
	}
	motionAsset, err := s.store.CreateAsset(ctx, domain.Asset{
		FolderID:         existing.FolderID,
		UploadBatchID:    in.BatchID,
		LiveContentID:    liveID,
		MediaType:        domain.MediaTypeVideo,
		OriginalFilename: path.Base(motionRel),
		OriginalRelPath:  motionRel,
		PrimaryBlake3:    motionHash,
		MimeType:         motionMIME,
		FileSize:         motionSize,
		ExifRaw:          map[string]any{},
	})
	if err != nil {
		return existing, nil
	}
	promoted, perr := s.store.PromoteAssetToLivePhoto(ctx, existing.ID, motionAsset.ID, durationMS, codec, fps)
	if perr != nil {
		_ = s.store.DeleteAsset(ctx, motionAsset.ID)
		return nil, perr
	}
	return promoted, nil
}

// FinalizeBatch pairs cross-file Live Photo candidates within a batch using LivePhotoPairer.
func (s *UploadService) FinalizeBatch(ctx context.Context, batchID string) (*domain.UploadBatch, error) {
	batch, err := s.store.GetUploadBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	assets, err := s.store.ListBatchAssets(ctx, batchID)
	if err != nil {
		return nil, err
	}
	pairedCount := batch.PairedLivePhotos
	if s.pairer != nil && len(assets) > 1 {
		byID := make(map[string]domain.Asset, len(assets))
		candidates := make([]domain.LivePhotoCandidate, 0, len(assets))
		for _, a := range assets {
			if a.MediaType == domain.MediaTypeLivePhoto {
				continue
			}
			byID[a.ID] = a
			explicitKey, _ := s.pairKeys.Get(batchID + ":" + a.ID)
			dur := 0
			if a.DurationMS != nil {
				dur = *a.DurationMS
			}
			contentID := ""
			if a.LiveContentID != nil {
				contentID = *a.LiveContentID
			}
			candidates = append(candidates, domain.LivePhotoCandidate{
				Key:           a.ID,
				RelPath:       a.OriginalRelPath,
				Filename:      a.OriginalFilename,
				IsVideo:       a.MediaType == domain.MediaTypeVideo,
				DurationMS:    dur,
				LiveContentID: contentID,
				ExplicitKey:   explicitKey,
			})
		}
		if len(candidates) > 1 {
			pairs, _ := s.pairer.PairCandidates(candidates)
			for _, p := range pairs {
				motion, ok := byID[p.MotionKey]
				if !ok {
					continue
				}
				if _, err := s.store.PromoteAssetToLivePhoto(ctx, p.PhotoKey, p.MotionKey, motion.DurationMS, motion.VideoCodec, motion.FPS); err == nil {
					pairedCount++
				} else {
					slog.Warn("batch live photo pairing failed", "photo_id", p.PhotoKey, "motion_id", p.MotionKey, "err", err)
				}
			}
		}
	}
	now := time.Now()
	return s.store.FinalizeUploadBatch(ctx, batchID, "COMPLETED", pairedCount, &now)
}

// SyncAssetToPublicEdge uploads compressed (optionally visible-watermarked) derivatives to the
// configured Public Edge S3 pool and persists the resulting CDN URLs.
func (s *UploadService) SyncAssetToPublicEdge(ctx context.Context, assetID string, visibleWM *domain.VisibleWatermarkOptions) error {
	edgeEP, err := s.store.GetPublicEdgeEndpoint(ctx)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if s.build == nil || s.derivatives == nil {
		return nil
	}
	asset, err := s.store.GetAsset(ctx, assetID)
	if err != nil {
		return err
	}
	drv, err := s.build(*edgeEP)
	if err != nil {
		return err
	}
	var edgeURL, edgeThumbURL *string
	if thumbData, err := s.derivatives.Read(asset.ID, cache.DerivativeThumb); err == nil {
		rel := "public/thumbs/" + asset.ID + ".webp"
		if err := drv.Put(ctx, rel, bytes.NewReader(thumbData), int64(len(thumbData)), "image/webp"); err == nil {
			if u, ok := drv.PublicURL(rel); ok && u != "" {
				edgeThumbURL = &u
			}
		}
	}
	previewName := cache.DerivativePreview
	if asset.MediaType == domain.MediaTypeVideo {
		previewName = cache.DerivativePoster
	}
	if previewData, err := s.derivatives.Read(asset.ID, previewName); err == nil {
		if visibleWM != nil && s.media != nil && asset.MediaType != domain.MediaTypeVideo {
			if wmBytes, err := s.media.ApplyVisibleWatermark(ctx, previewData, *visibleWM); err == nil && len(wmBytes) > 0 {
				previewData = wmBytes
			}
		}
		rel := "public/previews/" + asset.ID + ".webp"
		if err := drv.Put(ctx, rel, bytes.NewReader(previewData), int64(len(previewData)), "image/webp"); err == nil {
			if u, ok := drv.PublicURL(rel); ok && u != "" {
				edgeURL = &u
			}
		}
	}
	if edgeURL != nil || edgeThumbURL != nil {
		return s.store.UpdateAssetEdgeURLs(ctx, asset.ID, edgeURL, edgeThumbURL)
	}
	return nil
}

func (s *UploadService) resolveEndpoints(ctx context.Context, policyID *string, manualIDs []string) ([]domain.StorageEndpoint, []domain.StorageEndpoint, error) {
	all, err := s.store.ListEndpoints(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]domain.StorageEndpoint, len(all))
	for _, ep := range all {
		if ep.IsEnabled {
			byID[ep.ID] = ep
		}
	}
	if len(manualIDs) > 0 {
		syncList := make([]domain.StorageEndpoint, 0, len(manualIDs))
		for _, id := range manualIDs {
			if ep, ok := byID[strings.TrimSpace(id)]; ok {
				syncList = append(syncList, ep)
			}
		}
		return syncList, nil, nil
	}
	var policy *domain.StoragePolicy
	if policyID != nil && *policyID != "" {
		policy, err = s.store.GetPolicy(ctx, *policyID)
		if err != nil {
			return nil, nil, err
		}
	} else {
		p, err := s.store.GetDefaultPolicy(ctx)
		if err == nil {
			policy = p
		}
	}
	var syncList, asyncList []domain.StorageEndpoint
	if policy != nil {
		for _, id := range policy.SyncEndpointIDs {
			if ep, ok := byID[id]; ok {
				syncList = append(syncList, ep)
			}
		}
		for _, id := range policy.AsyncEndpointIDs {
			if ep, ok := byID[id]; ok {
				asyncList = append(asyncList, ep)
			}
		}
	}
	if len(syncList) == 0 {
		for _, ep := range all {
			if ep.IsEnabled && ep.IsDefaultWrite {
				syncList = append(syncList, ep)
				break
			}
		}
	}
	if len(syncList) == 0 {
		for _, ep := range all {
			if ep.IsEnabled {
				syncList = append(syncList, ep)
				break
			}
		}
	}
	return syncList, asyncList, nil
}

func streamToTempAndHash(r io.Reader, tmpDir, filename, declaredMIME string) (string, string, int64, string, error) {
	f, err := os.CreateTemp(tmpDir, "lv-upload-*")
	if err != nil {
		return "", "", 0, "", err
	}
	tmpPath := f.Name()
	hasher := blake3.New()
	headBuf := make([]byte, 512)
	headRead := 0

	// Read a small prefix to sniff content type without buffering the entire file.
	for headRead < len(headBuf) {
		n, rerr := r.Read(headBuf[headRead:])
		if n > 0 {
			headRead += n
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return "", "", 0, "", rerr
		}
	}
	var total int64
	mw := io.MultiWriter(f, hasher)
	if headRead > 0 {
		n, err := mw.Write(headBuf[:headRead])
		total += int64(n)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return "", "", 0, "", err
		}
	}
	copied, err := io.Copy(mw, r)
	total += copied
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", "", 0, "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", 0, "", err
	}

	mimeType := resolveMIMEType(filename, declaredMIME, headBuf[:headRead])
	return tmpPath, hex.EncodeToString(hasher.Sum(nil)), total, mimeType, nil
}

func resolveMIMEType(filename, declared string, sniff []byte) string {
	ext := strings.ToLower(path.Ext(filename))
	switch ext {
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".avif":
		return "image/avif"
	case ".webp":
		return "image/webp"
	case ".dng":
		return "image/x-adobe-dng"
	case ".mov":
		return "video/quicktime"
	case ".mp4", ".m4v":
		return "video/mp4"
	}
	if d := strings.TrimSpace(declared); d != "" && d != "application/octet-stream" {
		if mt, _, err := mime.ParseMediaType(d); err == nil {
			return mt
		}
		return d
	}
	if byExt := mime.TypeByExtension(ext); byExt != "" {
		if mt, _, err := mime.ParseMediaType(byExt); err == nil {
			return mt
		}
		return byExt
	}
	if len(sniff) > 0 {
		return http.DetectContentType(sniff)
	}
	return "application/octet-stream"
}

func putFile(ctx context.Context, drv domain.StorageDriver, relPath, filePath string, size int64, contentType string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	return drv.Put(ctx, relPath, f, size, contentType)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
