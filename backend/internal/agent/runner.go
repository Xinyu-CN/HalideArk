package agent

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/mediapipe"
	"luminavault/backend/internal/service"
	"luminavault/backend/internal/storage"
)

// Options configures a direct-storage agent run (one-shot push or daemon).
type Options struct {
	ServerURL         string
	Token             string
	AgentName         string
	Version           string
	StateFile         string
	LocalMounts       map[string]string // endpoint id or name -> remapped local root_path
	UploadSource      string
	FlattenCameraDirs bool
	IsPublic          bool
	ComputeMode       string // "local" (default) or "defer"
	EndpointFilter    []string
	SettleSeconds     int
	PollInterval      time.Duration
	WatchDir          string
	ComputeWorker     bool
}

// PushSummary reports the outcome of one folder push pass.
type PushSummary struct {
	Discovered int
	Skipped    int
	Uploaded   int
	LivePairs  int
	Failed     int
}

// Runner executes direct-to-storage uploads, local derivative compression, and offloaded task execution.
type Runner struct {
	opts     Options
	client   *ControlClient
	journal  *Journal
	media    domain.MediaProcessor
	pairer   domain.LivePhotoPairer
	resolver domain.PathResolver
	boot     *service.AgentBootstrapResponse
	drivers  map[string]domain.StorageDriver
	epByID   map[string]domain.StorageEndpoint
	processed int
	errors    int
}

// NewRunner builds an initialized Runner.
func NewRunner(opts Options) (*Runner, error) {
	if opts.AgentName == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "halideark-agent"
		}
		opts.AgentName = host
	}
	if opts.Version == "" {
		opts.Version = "1.0.0"
	}
	if opts.ComputeMode == "" {
		opts.ComputeMode = "local"
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 10 * time.Second
	}
	journal, err := OpenJournal(opts.StateFile)
	if err != nil {
		return nil, err
	}
	return &Runner{
		opts:     opts,
		client:   NewControlClient(opts.ServerURL, opts.Token),
		journal:  journal,
		media:    mediapipe.New(),
		pairer:   mediapipe.NewLivePhotoPairer(),
		resolver: storage.RelativePathResolver{},
		drivers:  make(map[string]domain.StorageDriver),
		epByID:   make(map[string]domain.StorageEndpoint),
	}, nil
}

// RefreshBootstrap pulls fresh storage credentials and builds direct storage drivers.
func (r *Runner) RefreshBootstrap(ctx context.Context) error {
	boot, err := r.client.Bootstrap(ctx)
	if err != nil {
		return err
	}
	drivers := make(map[string]domain.StorageDriver, len(boot.Endpoints))
	epByID := make(map[string]domain.StorageEndpoint, len(boot.Endpoints))
	for _, ep := range boot.Endpoints {
		if !ep.IsEnabled {
			continue
		}
		cloned := ep
		if ep.DriverType == domain.EndpointLocal {
			if override, ok := r.opts.LocalMounts[ep.ID]; ok {
				cfg := cloneMap(ep.Config)
				cfg["root_path"] = override
				cloned.Config = cfg
			} else if override, ok := r.opts.LocalMounts[ep.Name]; ok {
				cfg := cloneMap(ep.Config)
				cfg["root_path"] = override
				cloned.Config = cfg
			}
		}
		drv, derr := storage.NewDriver(cloned)
		if derr != nil {
			slog.Warn("skipping storage endpoint driver init", "endpoint", ep.Name, "err", derr)
			continue
		}
		drivers[ep.ID] = drv
		epByID[ep.ID] = cloned
	}
	r.boot = boot
	r.drivers = drivers
	r.epByID = epByID
	return nil
}

func (r *Runner) sendHeartbeat(ctx context.Context, currentTask string) {
	host, _ := os.Hostname()
	caps := map[string]any{
		"direct_storage": true,
		"compute_mode":   r.opts.ComputeMode,
		"compute_worker": r.opts.ComputeWorker,
		"endpoints":      len(r.drivers),
	}
	_ = r.client.Heartbeat(ctx, domain.AgentNode{
		Name:           r.opts.AgentName,
		Hostname:       host,
		Version:        r.opts.Version,
		Capabilities:   caps,
		Status:         "ONLINE",
		ProcessedCount: r.processed,
		ErrorCount:     r.errors,
		CurrentTask:    currentTask,
	})
}

func (r *Runner) targetEndpoints() []domain.StorageEndpoint {
	var out []domain.StorageEndpoint
	seen := make(map[string]bool)
	if len(r.opts.EndpointFilter) > 0 {
		for _, raw := range r.opts.EndpointFilter {
			key := strings.TrimSpace(raw)
			for _, ep := range r.epByID {
				if (ep.ID == key || ep.Name == key) && !seen[ep.ID] {
					out = append(out, ep)
					seen[ep.ID] = true
				}
			}
		}
		return out
	}
	if r.boot != nil && r.boot.DefaultPolicy != nil {
		for _, p := range r.boot.Policies {
			if p.ID == *r.boot.DefaultPolicy {
				for _, id := range append(append([]string{}, p.SyncEndpointIDs...), p.AsyncEndpointIDs...) {
					if ep, ok := r.epByID[id]; ok && !seen[id] {
						out = append(out, ep)
						seen[id] = true
					}
				}
			}
		}
	}
	if len(out) == 0 {
		for _, ep := range r.epByID {
			if !ep.IsPublicEdge && !seen[ep.ID] {
				out = append(out, ep)
				seen[ep.ID] = true
			}
		}
	}
	return out
}

type localFile struct {
	absPath   string
	relPath   string
	name      string
	size      int64
	modTimeNS int64
	blake3    string
	mimeType  string
	isVideo   bool
	journal   JournalEntry
	photoMeta *domain.PhotoMetadata
	videoMeta *domain.VideoMetadata
}

// Push scans targetPath, skips already-committed journal entries, pairs Live Photos,
// uploads directly to all target storage pools, compresses derivatives locally, and commits metadata.
func (r *Runner) Push(ctx context.Context, targetPath string) (PushSummary, error) {
	var sum PushSummary
	if r.boot == nil {
		if err := r.RefreshBootstrap(ctx); err != nil {
			return sum, err
		}
	}
	targets := r.targetEndpoints()
	if len(targets) == 0 {
		return sum, fmt.Errorf("no target storage endpoints available")
	}

	absRoot, err := filepath.Abs(targetPath)
	if err != nil {
		return sum, err
	}
	rootInfo, err := os.Stat(absRoot)
	if err != nil {
		return sum, err
	}
	baseDir := absRoot
	if !rootInfo.IsDir() {
		baseDir = filepath.Dir(absRoot)
	}
	minAge := time.Duration(r.opts.SettleSeconds) * time.Second

	var files []*localFile
	err = filepath.WalkDir(absRoot, func(full string, entry fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		if shouldSkipLocal(entry.Name()) || !isSupportedMedia(entry.Name()) {
			return nil
		}
		fi, err := entry.Info()
		if err != nil {
			return err
		}
		if minAge > 0 && time.Since(fi.ModTime()) < minAge {
			return nil
		}
		rel, err := filepath.Rel(baseDir, full)
		if err != nil {
			return err
		}
		if !rootInfo.IsDir() {
			rel = filepath.Base(full)
		}
		slashRel := filepath.ToSlash(rel)
		sum.Discovered++
		je, ok := r.journal.Lookup(full, fi.Size(), fi.ModTime().UnixNano())
		if ok && je.Committed {
			sum.Skipped++
			return nil
		}
		if je.Uploaded == nil {
			je.Uploaded = make(map[string]string)
		}
		lf := &localFile{
			absPath:   full,
			relPath:   slashRel,
			name:      filepath.Base(slashRel),
			size:      fi.Size(),
			modTimeNS: fi.ModTime().UnixNano(),
			blake3:    je.Blake3,
			mimeType:  guessMIME(slashRel),
			isVideo:   service.IsVideoFilename(filepath.Base(slashRel), guessMIME(slashRel)),
			journal:   je,
		}
		files = append(files, lf)
		return nil
	})
	if err != nil {
		return sum, err
	}
	if len(files) == 0 {
		r.sendHeartbeat(ctx, "idle")
		return sum, nil
	}

	r.sendHeartbeat(ctx, fmt.Sprintf("hashing %d files", len(files)))
	hashes := make([]string, 0, len(files))
	for _, lf := range files {
		if lf.blake3 == "" {
			h, herr := hashFileBlake3(lf.absPath)
			if herr != nil {
				sum.Failed++
				r.errors++
				slog.Warn("hash failed", "path", lf.absPath, "err", herr)
				continue
			}
			lf.blake3 = h
			lf.journal.Size = lf.size
			lf.journal.ModTimeNS = lf.modTimeNS
			lf.journal.Blake3 = h
			_ = r.journal.Update(lf.absPath, lf.journal)
		}
		hashes = append(hashes, lf.blake3)
	}

	precheck, err := r.client.Precheck(ctx, hashes)
	if err != nil {
		return sum, err
	}

	// Inspect metadata upfront for Live Photo pairing.
	candidates := make([]domain.LivePhotoCandidate, 0, len(files))
	byPath := make(map[string]*localFile, len(files))
	for _, lf := range files {
		if lf.blake3 == "" {
			continue
		}
		byPath[lf.absPath] = lf
		dur := 0
		cid := ""
		if lf.isVideo {
			if vm, verr := r.media.InspectVideo(ctx, lf.absPath); verr == nil && vm != nil {
				lf.videoMeta = vm
				dur = vm.DurationMS
				if vm.LiveContentID != nil {
					cid = *vm.LiveContentID
				}
			}
		} else if data, rerr := os.ReadFile(lf.absPath); rerr == nil {
			if pm, perr := r.media.InspectPhoto(ctx, data, lf.name); perr == nil && pm != nil {
				lf.photoMeta = pm
				if pm.LiveContentID != nil {
					cid = *pm.LiveContentID
				}
			}
		}
		candidates = append(candidates, domain.LivePhotoCandidate{
			Key:           lf.absPath,
			RelPath:       lf.relPath,
			Filename:      lf.name,
			IsVideo:       lf.isVideo,
			DurationMS:    dur,
			LiveContentID: cid,
		})
	}

	pairs, unpaired := r.pairer.PairCandidates(candidates)
	for _, p := range pairs {
		photo := byPath[p.PhotoKey]
		motion := byPath[p.MotionKey]
		if photo == nil || motion == nil {
			continue
		}
		r.sendHeartbeat(ctx, "uploading live photo "+photo.name)
		if err := r.processAndCommit(ctx, photo, motion, targets, precheck); err != nil {
			sum.Failed++
			r.errors++
			slog.Warn("agent live photo ingest failed", "photo", photo.relPath, "err", err)
			continue
		}
		sum.Uploaded++
		sum.LivePairs++
		r.processed++
	}
	for _, u := range unpaired {
		lf := byPath[u.Key]
		if lf == nil {
			continue
		}
		r.sendHeartbeat(ctx, "uploading "+lf.name)
		if err := r.processAndCommit(ctx, lf, nil, targets, precheck); err != nil {
			sum.Failed++
			r.errors++
			slog.Warn("agent ingest failed", "file", lf.relPath, "err", err)
			continue
		}
		sum.Uploaded++
		r.processed++
	}

	r.sendHeartbeat(ctx, "idle")
	return sum, nil
}

func (r *Runner) processAndCommit(ctx context.Context, primary, motion *localFile, targets []domain.StorageEndpoint, precheck map[string]service.AgentPrecheckResult) error {
	cleanPrimaryRel := service.FlattenCameraRelPath(primary.relPath, r.opts.FlattenCameraDirs)
	if cleanPrimaryRel == "" {
		cleanPrimaryRel = primary.name
	}
	cleanMotionRel := ""
	if motion != nil {
		dirPart, _ := service.SplitRelPath(cleanPrimaryRel)
		stem := strings.TrimSuffix(path.Base(cleanPrimaryRel), path.Ext(cleanPrimaryRel))
		ext := path.Ext(motion.name)
		if ext == "" {
			ext = ".MOV"
		}
		if dirPart == "" {
			cleanMotionRel = stem + ext
		} else {
			cleanMotionRel = dirPart + "/" + stem + ext
		}
	}

	existing := precheck[primary.blake3]
	existingEPs := make(map[string]bool, len(existing.EndpointIDs))
	for _, id := range existing.EndpointIDs {
		existingEPs[id] = true
	}

	var replicas []service.AgentReplicaCommit
	resolvedPrimary := cleanPrimaryRel
	resolvedMotion := cleanMotionRel

	for _, ep := range targets {
		drv := r.drivers[ep.ID]
		if drv == nil {
			continue
		}
		if existingEPs[ep.ID] && motion == nil {
			continue
		}
		rp := primary.journal.Uploaded[ep.ID]
		mp := ""
		if motion != nil {
			mp = motion.journal.Uploaded[ep.ID]
		}
		if rp == "" {
			if motion != nil {
				var rerr error
				rp, mp, rerr = r.resolver.ResolvePairPath(ctx, drv, cleanPrimaryRel, primary.blake3, cleanMotionRel, motion.blake3, nil)
				if rerr != nil {
					return rerr
				}
			} else {
				var rerr error
				rp, _, rerr = r.resolver.ResolvePath(ctx, drv, cleanPrimaryRel, primary.blake3, nil)
				if rerr != nil {
					return rerr
				}
			}
			if err := putLocalFile(ctx, drv, rp, primary.absPath, primary.size, primary.mimeType); err != nil {
				return fmt.Errorf("direct upload to %s: %w", ep.Name, err)
			}
			primary.journal.Uploaded[ep.ID] = rp
			_ = r.journal.Update(primary.absPath, primary.journal)
		}
		resolvedPrimary = rp
		replicas = append(replicas, service.AgentReplicaCommit{
			EndpointID:     ep.ID,
			ComponentType:  domain.ComponentPrimary,
			StorageRelPath: rp,
			ExpectedBlake3: primary.blake3,
			ExpectedSize:   primary.size,
		})

		if motion != nil {
			if mp == "" {
				pDir, pFile := service.SplitRelPath(rp)
				pStem := strings.TrimSuffix(pFile, path.Ext(pFile))
				mExt := path.Ext(cleanMotionRel)
				if pDir == "" {
					mp = pStem + mExt
				} else {
					mp = pDir + "/" + pStem + mExt
				}
				if err := putLocalFile(ctx, drv, mp, motion.absPath, motion.size, motion.mimeType); err != nil {
					return fmt.Errorf("direct motion upload to %s: %w", ep.Name, err)
				}
			}
			motion.journal.Uploaded[ep.ID] = mp
			_ = r.journal.Update(motion.absPath, motion.journal)
			resolvedMotion = mp
			replicas = append(replicas, service.AgentReplicaCommit{
				EndpointID:     ep.ID,
				ComponentType:  domain.ComponentLiveVideo,
				StorageRelPath: mp,
				ExpectedBlake3: motion.blake3,
				ExpectedSize:   motion.size,
			})
		}
	}

	if len(replicas) == 0 && existing.Exists {
		primary.journal.Committed = true
		_ = r.journal.Update(primary.absPath, primary.journal)
		return nil
	}

	mediaType := domain.MediaTypePhoto
	if primary.isVideo {
		mediaType = domain.MediaTypeVideo
	} else if motion != nil {
		mediaType = domain.MediaTypeLivePhoto
	}

	manifest := service.AgentIngestManifest{
		RelPath:           resolvedPrimary,
		FlattenCameraDirs: false, // already flattened above for logical & physical consistency
		UploadSource:      r.opts.UploadSource,
		MediaType:         mediaType,
		OriginalFilename:  path.Base(resolvedPrimary),
		PrimaryBlake3:     primary.blake3,
		MimeType:          primary.mimeType,
		FileSize:          primary.size,
		IsPublic:          r.opts.IsPublic,
		DeferDerivatives:  r.opts.ComputeMode == "defer",
		Replicas:          replicas,
		ExifRaw:           map[string]any{},
	}

	if primary.photoMeta != nil {
		pm := primary.photoMeta
		manifest.Width, manifest.Height = pm.Width, pm.Height
		if pm.MimeType != "" {
			manifest.MimeType = pm.MimeType
		}
		manifest.CapturedAt = pm.CapturedAt
		manifest.CameraMake = pm.CameraMake
		manifest.CameraModel = pm.CameraModel
		manifest.LensModel = pm.LensModel
		manifest.FocalLengthMM = pm.FocalLengthMM
		manifest.Aperture = pm.Aperture
		manifest.ShutterSpeed = pm.ShutterSpeed
		manifest.ShutterSeconds = pm.ShutterSeconds
		manifest.ISO = pm.ISO
		manifest.GPSLat = pm.GPSLat
		manifest.GPSLon = pm.GPSLon
		manifest.LiveContentID = pm.LiveContentID
		if pm.ExifRaw != nil {
			manifest.ExifRaw = pm.ExifRaw
		}
	}
	if primary.videoMeta != nil {
		vm := primary.videoMeta
		manifest.Width, manifest.Height = vm.Width, vm.Height
		if vm.DurationMS > 0 {
			d := vm.DurationMS
			manifest.DurationMS = &d
		}
		if vm.VideoCodec != "" {
			vc := vm.VideoCodec
			manifest.VideoCodec = &vc
		}
		if vm.FPS > 0 {
			fps := vm.FPS
			manifest.FPS = &fps
		}
		if vm.MimeType != "" {
			manifest.MimeType = vm.MimeType
		}
		manifest.CapturedAt = vm.CapturedAt
		manifest.CameraMake = vm.CameraMake
		manifest.CameraModel = vm.CameraModel
		manifest.LiveContentID = vm.LiveContentID
		if vm.RawMetadata != nil {
			manifest.ExifRaw = vm.RawMetadata
		}
	}
	if motion != nil {
		mh := motion.blake3
		mf := path.Base(resolvedMotion)
		mr := resolvedMotion
		mm := motion.mimeType
		ms := motion.size
		manifest.LiveVideoBlake3 = &mh
		manifest.LiveVideoFilename = &mf
		manifest.LiveVideoRelPath = &mr
		manifest.LiveVideoMimeType = &mm
		manifest.LiveVideoSize = &ms
		if motion.videoMeta != nil {
			if motion.videoMeta.DurationMS > 0 {
				d := motion.videoMeta.DurationMS
				manifest.DurationMS = &d
			}
			if motion.videoMeta.VideoCodec != "" {
				vc := motion.videoMeta.VideoCodec
				manifest.VideoCodec = &vc
			}
			if motion.videoMeta.FPS > 0 {
				fps := motion.videoMeta.FPS
				manifest.FPS = &fps
			}
		}
	}

	var thumbWebP, previewWebP, posterPNG []byte
	if r.opts.ComputeMode != "defer" && r.media != nil {
		if primary.isVideo {
			if pb, pw, ph, err := r.media.ExtractVideoPoster(ctx, primary.absPath); err == nil && len(pb) > 0 {
				if manifest.Width == 0 {
					manifest.Width, manifest.Height = pw, ph
				}
				if dr, derr := r.media.GenerateDerivatives(ctx, pb, domain.DerivativeOptions{ThumbMaxEdge: 600, PreviewMaxEdge: 2048}); derr == nil && dr != nil {
					thumbWebP, previewWebP = dr.ThumbWebP, dr.PreviewWebP
					posterPNG = dr.PreviewWebP
					manifest.ThumbHash = dr.ThumbHash
				}
			}
		} else if data, err := os.ReadFile(primary.absPath); err == nil {
			if dr, derr := r.media.GenerateDerivatives(ctx, data, domain.DerivativeOptions{ThumbMaxEdge: 600, PreviewMaxEdge: 2048}); derr == nil && dr != nil {
				thumbWebP, previewWebP = dr.ThumbWebP, dr.PreviewWebP
				manifest.ThumbHash = dr.ThumbHash
				if manifest.Width == 0 {
					manifest.Width, manifest.Height = dr.Width, dr.Height
				}
			}
		}
	}

	// Upload public edge derivatives directly when configured and asset is public.
	if manifest.IsPublic && r.boot != nil && r.boot.PublicEdgeID != nil {
		if edgeDrv := r.drivers[*r.boot.PublicEdgeID]; edgeDrv != nil {
			if len(thumbWebP) > 0 {
				rel := "public/thumbs/" + primary.blake3 + ".webp"
				if err := edgeDrv.Put(ctx, rel, bytes.NewReader(thumbWebP), int64(len(thumbWebP)), "image/webp"); err == nil {
					if u, ok := edgeDrv.PublicURL(rel); ok {
						manifest.PublicEdgeThumb = &u
					}
				}
			}
			if len(previewWebP) > 0 {
				rel := "public/previews/" + primary.blake3 + ".webp"
				if err := edgeDrv.Put(ctx, rel, bytes.NewReader(previewWebP), int64(len(previewWebP)), "image/webp"); err == nil {
					if u, ok := edgeDrv.PublicURL(rel); ok {
						manifest.PublicEdgeURL = &u
					}
				}
			}
		}
	}

	if _, err := r.client.IngestCommit(ctx, manifest, thumbWebP, previewWebP, posterPNG); err != nil {
		return err
	}
	primary.journal.Committed = true
	_ = r.journal.Update(primary.absPath, primary.journal)
	if motion != nil {
		motion.journal.Committed = true
		_ = r.journal.Update(motion.absPath, motion.journal)
	}
	return nil
}

// RunDaemon continuously watches WatchDir (if set), executes claimed compute tasks, and sends heartbeats.
func (r *Runner) RunDaemon(ctx context.Context) error {
	if err := r.RefreshBootstrap(ctx); err != nil {
		return err
	}
	r.sendHeartbeat(ctx, "idle")
	ticker := time.NewTicker(r.opts.PollInterval)
	defer ticker.Stop()

	for {
		if r.opts.WatchDir != "" {
			if _, err := r.Push(ctx, r.opts.WatchDir); err != nil {
				slog.Warn("daemon watch push failed", "err", err)
			}
		}
		if r.opts.ComputeWorker {
			for {
				handled, err := r.ClaimAndProcessOne(ctx)
				if err != nil {
					slog.Warn("compute worker task failed", "err", err)
					r.errors++
					break
				}
				if !handled {
					break
				}
			}
		}
		r.sendHeartbeat(ctx, "idle")
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// ClaimAndProcessOne claims one offloaded derivative task and computes its WebP derivatives locally.
func (r *Runner) ClaimAndProcessOne(ctx context.Context) (bool, error) {
	payload, err := r.client.ClaimTask(ctx, r.opts.AgentName)
	if err != nil || payload == nil {
		return false, err
	}
	asset := payload.Asset
	r.sendHeartbeat(ctx, "computing derivatives for "+asset.OriginalFilename)

	var sourceDrv domain.StorageDriver
	var sourceRel string
	for _, rep := range payload.Replicas {
		if rep.ComponentType == domain.ComponentPrimary && rep.Status == domain.ReplicaStatusHealthy {
			if d := r.drivers[rep.EndpointID]; d != nil {
				sourceDrv = d
				sourceRel = rep.StorageRelPath
				break
			}
		}
	}
	if sourceDrv == nil {
		_ = r.client.CompleteTask(ctx, payload.Task.ID, service.AgentTaskCompleteInput{
			TaskID:       payload.Task.ID,
			ErrorMessage: "no accessible healthy replica on this agent",
		}, nil, nil, nil)
		return true, nil
	}

	rc, err := sourceDrv.Open(ctx, sourceRel)
	if err != nil {
		_ = r.client.CompleteTask(ctx, payload.Task.ID, service.AgentTaskCompleteInput{
			TaskID:       payload.Task.ID,
			ErrorMessage: err.Error(),
		}, nil, nil, nil)
		return true, err
	}
	tmp, err := os.CreateTemp("", "ha-task-*"+path.Ext(asset.OriginalFilename))
	if err != nil {
		_ = rc.Close()
		return true, err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	_, copyErr := io.Copy(tmp, rc)
	_ = rc.Close()
	_ = tmp.Close()
	if copyErr != nil {
		_ = r.client.CompleteTask(ctx, payload.Task.ID, service.AgentTaskCompleteInput{
			TaskID:       payload.Task.ID,
			ErrorMessage: copyErr.Error(),
		}, nil, nil, nil)
		return true, copyErr
	}

	meta := service.AgentTaskCompleteInput{TaskID: payload.Task.ID, Width: asset.Width, Height: asset.Height}
	var thumbWebP, previewWebP, posterPNG []byte
	if asset.MediaType == domain.MediaTypeVideo {
		if vm, verr := r.media.InspectVideo(ctx, tmpPath); verr == nil && vm != nil {
			if vm.Width > 0 && vm.Height > 0 {
				meta.Width, meta.Height = vm.Width, vm.Height
			}
			if vm.DurationMS > 0 {
				d := vm.DurationMS
				meta.DurationMS = &d
			}
			if vm.VideoCodec != "" {
				vc := vm.VideoCodec
				meta.VideoCodec = &vc
			}
			if vm.FPS > 0 {
				fps := vm.FPS
				meta.FPS = &fps
			}
		}
		if pb, pw, ph, perr := r.media.ExtractVideoPoster(ctx, tmpPath); perr == nil && len(pb) > 0 {
			if meta.Width == 0 {
				meta.Width, meta.Height = pw, ph
			}
			if dr, derr := r.media.GenerateDerivatives(ctx, pb, domain.DerivativeOptions{ThumbMaxEdge: 600, PreviewMaxEdge: 2048}); derr == nil && dr != nil {
				thumbWebP, previewWebP = dr.ThumbWebP, dr.PreviewWebP
				posterPNG = dr.PreviewWebP
				meta.ThumbHash = dr.ThumbHash
			}
		} else if perr != nil {
			meta.ErrorMessage = perr.Error()
		}
	} else {
		data, rerr := os.ReadFile(tmpPath)
		if rerr != nil {
			meta.ErrorMessage = rerr.Error()
		} else if dr, derr := r.media.GenerateDerivatives(ctx, data, domain.DerivativeOptions{ThumbMaxEdge: 600, PreviewMaxEdge: 2048}); derr == nil && dr != nil {
			thumbWebP, previewWebP = dr.ThumbWebP, dr.PreviewWebP
			meta.ThumbHash = dr.ThumbHash
			if meta.Width == 0 {
				meta.Width, meta.Height = dr.Width, dr.Height
			}
		} else if derr != nil {
			meta.ErrorMessage = derr.Error()
		}
	}
	if err := r.client.CompleteTask(ctx, payload.Task.ID, meta, thumbWebP, previewWebP, posterPNG); err != nil {
		return true, err
	}
	r.processed++
	return true, nil
}

func putLocalFile(ctx context.Context, drv domain.StorageDriver, relPath, absPath string, size int64, contentType string) error {
	f, err := os.Open(absPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return drv.Put(ctx, relPath, f, size, contentType)
}

func hashFileBlake3(absPath string) (string, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := blake3.New()
	buf := make([]byte, 256*1024)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func shouldSkipLocal(name string) bool {
	switch name {
	case ".DS_Store", "Thumbs.db", "desktop.ini":
		return true
	}
	low := strings.ToLower(name)
	return strings.HasPrefix(name, "._") || strings.HasSuffix(low, ".tmp") || strings.HasSuffix(low, ".part")
}

func isSupportedMedia(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".avif", ".heic", ".heif", ".dng", ".cr2", ".cr3", ".nef", ".arw", ".raf", ".rw2", ".orf", ".mov", ".mp4", ".m4v":
		return true
	default:
		return false
	}
}

func guessMIME(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".dng":
		return "image/x-adobe-dng"
	case ".mov":
		return "video/quicktime"
	case ".mp4", ".m4v":
		return "video/mp4"
	default:
		return "application/octet-stream"
	}
}
