package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
)

// TriggerScanInput configures an in-place storage scan and adoption job.
type TriggerScanInput struct {
	EndpointID         string
	Prefix             string
	UploadSource       string
	FlattenCameraDirs  bool
	TriggerReplication bool
	OffloadCompute     bool
	MinAgeSeconds      int
}

// ScanService enumerates an existing storage endpoint, incrementally adopts newly placed
// media files in-place without moving them, pairs Live Photos, and optionally replicates
// adopted assets to peer endpoints or offloads derivative compute to remote agents.
type ScanService struct {
	cfg         *config.Config
	store       Store
	ext         AgentScanStore
	build       domain.DriverBuilder
	media       domain.MediaProcessor
	pairer      domain.LivePhotoPairer
	replicator  domain.ReplicationManager
	derivatives *cache.DerivativeStore
	upload      *UploadService
	activeMu    sync.Mutex
	activeScans map[string]bool
}

// NewScanService creates a ScanService.
func NewScanService(d Dependencies, ext AgentScanStore, upload *UploadService) *ScanService {
	return &ScanService{
		cfg:         d.Config,
		store:       d.Store,
		ext:         ext,
		build:       d.DriverBuilder,
		media:       d.MediaProcessor,
		pairer:      d.LivePhotoPairer,
		replicator:  d.Replicator,
		derivatives: d.Derivatives,
		upload:      upload,
		activeScans: make(map[string]bool),
	}
}

func isSupportedMediaExt(relPath string) bool {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".avif", ".heic", ".heif", ".dng", ".cr2", ".cr3", ".nef", ".arw", ".raf", ".rw2", ".orf", ".mov", ".mp4", ".m4v":
		return true
	default:
		return false
	}
}

// ListJobs returns recent in-place scan job rows.
func (s *ScanService) ListJobs(ctx context.Context, limit int) ([]domain.StorageScanJob, error) {
	if s.ext == nil {
		return []domain.StorageScanJob{}, nil
	}
	return s.ext.ListScanJobs(ctx, limit)
}

// TriggerScan creates a scan job record and runs adoption asynchronously.
func (s *ScanService) TriggerScan(ctx context.Context, in TriggerScanInput) (*domain.StorageScanJob, error) {
	if s.ext == nil {
		return nil, errors.New("storage scan store is not configured")
	}
	ep, err := s.store.GetEndpoint(ctx, in.EndpointID)
	if err != nil {
		return nil, err
	}
	s.activeMu.Lock()
	if s.activeScans == nil {
		s.activeScans = make(map[string]bool)
	}
	if s.activeScans[ep.ID] {
		s.activeMu.Unlock()
		return nil, fmt.Errorf("%w: a scan job is already running for this endpoint", domain.ErrConflict)
	}
	s.activeScans[ep.ID] = true
	s.activeMu.Unlock()

	now := time.Now()
	uploadSrc := strings.TrimSpace(in.UploadSource)
	if uploadSrc == "" {
		uploadSrc = "scan:" + ep.Name
	}
	job, err := s.ext.CreateScanJob(ctx, domain.StorageScanJob{
		EndpointID:         ep.ID,
		Prefix:             strings.Trim(strings.TrimSpace(in.Prefix), "/"),
		UploadSource:       uploadSrc,
		FlattenCameraDirs:  in.FlattenCameraDirs,
		TriggerReplication: in.TriggerReplication,
		OffloadCompute:     in.OffloadCompute,
		Status:             "RUNNING",
		Summary:            "Scanning storage endpoint.",
		StartedAt:          &now,
	})
	if err != nil {
		s.activeMu.Lock()
		delete(s.activeScans, ep.ID)
		s.activeMu.Unlock()
		return nil, err
	}
	job.EndpointName = ep.Name
	go func(j domain.StorageScanJob, endpoint domain.StorageEndpoint, minAge int) {
		defer func() {
			s.activeMu.Lock()
			delete(s.activeScans, endpoint.ID)
			s.activeMu.Unlock()
		}()
		bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		s.executeScan(bgCtx, j, endpoint, minAge)
	}(*job, *ep, in.MinAgeSeconds)
	return job, nil
}

func (s *ScanService) executeScan(ctx context.Context, job domain.StorageScanJob, ep domain.StorageEndpoint, minAgeSec int) {
	finishErr := func(err error) {
		msg := err.Error()
		now := time.Now()
		job.Status = "FAILED"
		job.ErrorMessage = &msg
		job.Summary = "Storage scan failed."
		job.CompletedAt = &now
		_ = s.ext.UpdateScanJob(ctx, job)
	}
	drv, err := s.build(ep)
	if err != nil {
		finishErr(err)
		return
	}
	listable, ok := drv.(domain.ListableStorageDriver)
	if !ok {
		finishErr(fmt.Errorf("storage driver %s does not support listing", ep.DriverType))
		return
	}
	entries, err := listable.ListObjects(ctx, job.Prefix)
	if err != nil {
		finishErr(err)
		return
	}
	known, err := s.ext.ListEndpointReplicaIndex(ctx, ep.ID)
	if err != nil {
		finishErr(err)
		return
	}

	tmpDir := "./data/tmp"
	if s.cfg != nil && s.cfg.UploadTmpDir != "" {
		tmpDir = s.cfg.UploadTmpDir
	}
	_ = os.MkdirAll(tmpDir, 0o755)

	minAge := time.Duration(minAgeSec) * time.Second
	var pending []domain.StorageObjectEntry
	for _, entry := range entries {
		if !isSupportedMediaExt(entry.RelPath) {
			continue
		}
		job.ScannedObjects++
		if expectedSize, exists := known[entry.RelPath]; exists && expectedSize == entry.Size {
			job.SkippedExisting++
			continue
		}
		if minAge > 0 && !entry.ModTime.IsZero() && time.Since(entry.ModTime) < minAge {
			job.SkippedExisting++
			continue
		}
		pending = append(pending, entry)
	}

	// Collect peer endpoints for optional automatic replication.
	var peerEndpoints []domain.StorageEndpoint
	if job.TriggerReplication {
		if pol, perr := s.store.GetDefaultPolicy(ctx); perr == nil && pol != nil {
			all, _ := s.store.ListEndpoints(ctx)
			seen := map[string]bool{ep.ID: true}
			for _, id := range append(append([]string{}, pol.SyncEndpointIDs...), pol.AsyncEndpointIDs...) {
				if seen[id] {
					continue
				}
				for _, cand := range all {
					if cand.ID == id && cand.IsEnabled {
						peerEndpoints = append(peerEndpoints, cand)
						seen[id] = true
						break
					}
				}
			}
		}
	}

	// Group adopted assets created during this scan for batch Live Photo pairing.
	type scannedItem struct {
		asset domain.Asset
		entry domain.StorageObjectEntry
	}
	var newlyAdopted []scannedItem
	now := time.Now()

	for _, entry := range pending {
		if err := ctx.Err(); err != nil {
			break
		}
		rc, err := drv.Open(ctx, entry.RelPath)
		if err != nil {
			job.FailedCount++
			slog.Warn("scan open failed", "endpoint", ep.Name, "path", entry.RelPath, "err", err)
			continue
		}
		tmpPath, digest, actualSize, mimeType, err := streamToTempAndHash(rc, tmpDir, path.Base(entry.RelPath), "")
		_ = rc.Close()
		if err != nil {
			job.FailedCount++
			slog.Warn("scan stream hash failed", "endpoint", ep.Name, "path", entry.RelPath, "err", err)
			continue
		}

		// Check whether an asset with the exact BLAKE3 already exists globally.
		if existing, err := s.store.GetAssetByPrimaryBlake3(ctx, digest); err == nil {
			sz := actualSize
			_, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
				AssetID:        existing.ID,
				EndpointID:     ep.ID,
				ComponentType:  domain.ComponentPrimary,
				StorageRelPath: entry.RelPath,
				ExpectedBlake3: digest,
				ExpectedSize:   actualSize,
				ActualSize:     &sz,
				Status:         domain.ReplicaStatusHealthy,
				LastVerifiedAt: &now,
			})
			_ = os.Remove(tmpPath)
			if rerr != nil {
				job.FailedCount++
				continue
			}
			job.LinkedReplicas++
			continue
		} else if !errors.Is(err, domain.ErrNotFound) {
			_ = os.Remove(tmpPath)
			job.FailedCount++
			continue
		}

		logicalRel := FlattenCameraRelPath(entry.RelPath, job.FlattenCameraDirs)
		dirPart, filePart := SplitRelPath(logicalRel)
		if filePart == "" {
			filePart = path.Base(entry.RelPath)
		}
		var folderID *string
		if dirPart != "" {
			if f, ferr := s.store.EnsureFolderPath(ctx, dirPart); ferr == nil && f != nil {
				idCopy := f.ID
				folderID = &idCopy
			}
		}

		isVideo := IsVideoFilename(filePart, mimeType)
		mediaType := domain.MediaTypePhoto
		if isVideo {
			mediaType = domain.MediaTypeVideo
		}
		asset := domain.Asset{
			FolderID:         folderID,
			MediaType:        mediaType,
			OriginalFilename: filePart,
			OriginalRelPath:  entry.RelPath,
			PrimaryBlake3:    digest,
			MimeType:         mimeType,
			FileSize:         actualSize,
			UploadSource:     job.UploadSource,
			ExifRaw:          map[string]any{},
			IsPublic:         false,
		}

		var thumbBytes, previewBytes, posterBytes []byte
		if !job.OffloadCompute && s.media != nil {
			if isVideo {
				if vm, verr := s.media.InspectVideo(ctx, tmpPath); verr == nil && vm != nil {
					asset.Width, asset.Height = vm.Width, vm.Height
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
				}
				if pb, pw, ph, perr := s.media.ExtractVideoPoster(ctx, tmpPath); perr == nil && len(pb) > 0 {
					if asset.Width == 0 {
						asset.Width, asset.Height = pw, ph
					}
					if dr, derr := s.media.GenerateDerivatives(ctx, pb, domain.DerivativeOptions{ThumbMaxEdge: 600, PreviewMaxEdge: 2048}); derr == nil && dr != nil {
						thumbBytes, previewBytes = dr.ThumbWebP, dr.PreviewWebP
						posterBytes = dr.PreviewWebP
						asset.ThumbHash = dr.ThumbHash
					}
				}
			} else if photoData, rerr := os.ReadFile(tmpPath); rerr == nil {
				if pm, perr := s.media.InspectPhoto(ctx, photoData, filePart); perr == nil && pm != nil {
					asset.Width, asset.Height = pm.Width, pm.Height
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
				}
				if dr, derr := s.media.GenerateDerivatives(ctx, photoData, domain.DerivativeOptions{ThumbMaxEdge: 600, PreviewMaxEdge: 2048}); derr == nil && dr != nil {
					thumbBytes, previewBytes = dr.ThumbWebP, dr.PreviewWebP
					asset.ThumbHash = dr.ThumbHash
					if asset.Width == 0 {
						asset.Width, asset.Height = dr.Width, dr.Height
					}
				}
			}
		}
		_ = os.Remove(tmpPath)

		created, cerr := s.store.CreateAsset(ctx, asset)
		if cerr != nil {
			job.FailedCount++
			slog.Warn("scan asset insert failed", "path", entry.RelPath, "err", cerr)
			continue
		}
		sz := actualSize
		if _, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
			AssetID:        created.ID,
			EndpointID:     ep.ID,
			ComponentType:  domain.ComponentPrimary,
			StorageRelPath: entry.RelPath,
			ExpectedBlake3: digest,
			ExpectedSize:   actualSize,
			ActualSize:     &sz,
			Status:         domain.ReplicaStatusHealthy,
			LastVerifiedAt: &now,
		}); rerr != nil {
			_ = s.store.DeleteAsset(ctx, created.ID)
			job.FailedCount++
			slog.Warn("scan replica insert failed", "path", entry.RelPath, "err", rerr)
			continue
		}

		if job.OffloadCompute {
			if terr := s.ext.EnqueueDerivativeTask(ctx, created.ID); terr == nil {
				job.QueuedDerivatives++
			}
		} else if s.derivatives != nil && (len(thumbBytes) > 0 || len(previewBytes) > 0 || len(posterBytes) > 0) {
			thumbReady, previewReady := false, false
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
				_ = s.derivatives.Put(created.ID, cache.DerivativePoster, posterBytes)
			}
			_ = s.store.UpdateAssetDerivatives(ctx, created.ID, asset.ThumbHash, thumbReady, previewReady, asset.Width, asset.Height, nil, nil)
			created.ThumbReady, created.PreviewReady = thumbReady, previewReady
		}

		if s.replicator != nil {
			for _, peer := range peerEndpoints {
				if _, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
					AssetID:        created.ID,
					EndpointID:     peer.ID,
					ComponentType:  domain.ComponentPrimary,
					StorageRelPath: entry.RelPath,
					ExpectedBlake3: digest,
					ExpectedSize:   actualSize,
					Status:         domain.ReplicaStatusSyncing,
				}); rerr == nil {
					if qerr := s.replicator.Enqueue(domain.ReplicationTask{
						AssetID:        created.ID,
						ComponentType:  domain.ComponentPrimary,
						SourceEndpoint: ep,
						SourceRelPath:  entry.RelPath,
						TargetEndpoint: peer,
						TargetRelPath:  entry.RelPath,
						ExpectedBlake3: digest,
						ExpectedSize:   actualSize,
						ContentType:    created.MimeType,
					}); qerr != nil {
						_ = s.store.UpdateReplicaStatusByKey(ctx, created.ID, peer.ID, domain.ComponentPrimary, domain.ReplicaStatusFailed, nil, qerr.Error())
					}
				}
			}
		}

		newlyAdopted = append(newlyAdopted, scannedItem{asset: *created, entry: entry})
		job.AdoptedAssets++
	}

	// Pair newly adopted Live Photo pairs in-place.
	if s.pairer != nil && len(newlyAdopted) > 1 {
		byID := make(map[string]domain.Asset, len(newlyAdopted))
		candidates := make([]domain.LivePhotoCandidate, 0, len(newlyAdopted))
		for _, item := range newlyAdopted {
			a := item.asset
			byID[a.ID] = a
			dur := 0
			if a.DurationMS != nil {
				dur = *a.DurationMS
			}
			cid := ""
			if a.LiveContentID != nil {
				cid = *a.LiveContentID
			}
			candidates = append(candidates, domain.LivePhotoCandidate{
				Key:           a.ID,
				RelPath:       item.entry.RelPath,
				Filename:      a.OriginalFilename,
				IsVideo:       a.MediaType == domain.MediaTypeVideo,
				DurationMS:    dur,
				LiveContentID: cid,
			})
		}
		pairs, _ := s.pairer.PairCandidates(candidates)
		for _, p := range pairs {
			motion, ok := byID[p.MotionKey]
			if !ok {
				continue
			}
			if _, perr := s.store.PromoteAssetToLivePhoto(ctx, p.PhotoKey, p.MotionKey, motion.DurationMS, motion.VideoCodec, motion.FPS); perr == nil {
				job.PairedLivePhotos++
				// Ensure peer endpoints also replicate the LIVE_VIDEO component.
				if s.replicator != nil {
					for _, peer := range peerEndpoints {
						_, _ = s.store.UpsertReplica(ctx, domain.AssetReplica{
							AssetID:        p.PhotoKey,
							EndpointID:     peer.ID,
							ComponentType:  domain.ComponentLiveVideo,
							StorageRelPath: motion.OriginalRelPath,
							ExpectedBlake3: motion.PrimaryBlake3,
							ExpectedSize:   motion.FileSize,
							Status:         domain.ReplicaStatusSyncing,
						})
						_ = s.replicator.Enqueue(domain.ReplicationTask{
							AssetID:        p.PhotoKey,
							ComponentType:  domain.ComponentLiveVideo,
							SourceEndpoint: ep,
							SourceRelPath:  motion.OriginalRelPath,
							TargetEndpoint: peer,
							TargetRelPath:  motion.OriginalRelPath,
							ExpectedBlake3: motion.PrimaryBlake3,
							ExpectedSize:   motion.FileSize,
							ContentType:    motion.MimeType,
						})
					}
				}
			}
		}
	}

	doneAt := time.Now()
	job.Status = "COMPLETED"
	job.CompletedAt = &doneAt
	job.Summary = fmt.Sprintf(
		"Scanned %d objects: %d skipped, %d adopted, %d linked, %d live pairs, %d queued for agent, %d failed.",
		job.ScannedObjects, job.SkippedExisting, job.AdoptedAssets, job.LinkedReplicas,
		job.PairedLivePhotos, job.QueuedDerivatives, job.FailedCount,
	)
	_ = s.ext.UpdateScanJob(ctx, job)
}

// ComputeStreamBlake3 hashes a reader using a fixed 256 KiB buffer.
func ComputeStreamBlake3(r io.Reader) (string, int64, error) {
	hasher := blake3.New()
	buf := make([]byte, 256*1024)
	n, err := io.CopyBuffer(hasher, r, buf)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), n, nil
}
