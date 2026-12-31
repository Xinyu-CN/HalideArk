package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
)

// AgentTokenIssued is returned once when creating a new agent machine token.
type AgentTokenIssued struct {
	Token     domain.AgentToken `json:"token"`
	Plaintext string            `json:"plaintext"`
}

// AgentBootstrapResponse gives an authenticated agent full storage configs for direct uploads.
type AgentBootstrapResponse struct {
	Endpoints      []domain.StorageEndpoint `json:"endpoints"`
	Policies       []domain.StoragePolicy   `json:"policies"`
	PublicEdgeID   *string                  `json:"public_edge_id,omitempty"`
	DefaultPolicy  *string                  `json:"default_policy_id,omitempty"`
}

// AgentPrecheckResult extends BLAKE3 dedup with existing replica endpoints and hashes.
type AgentPrecheckResult struct {
	Blake3      string   `json:"blake3"`
	Exists      bool     `json:"exists"`
	AssetID     *string  `json:"asset_id,omitempty"`
	EndpointIDs []string `json:"endpoint_ids"`
}

// AgentReplicaCommit records one physical replica uploaded directly by an agent.
type AgentReplicaCommit struct {
	EndpointID     string               `json:"endpoint_id"`
	ComponentType  domain.ComponentType `json:"component_type"`
	StorageRelPath string               `json:"storage_rel_path"`
	ExpectedBlake3 string               `json:"expected_blake3"`
	ExpectedSize   int64                `json:"expected_size"`
}

// AgentIngestManifest carries metadata and pre-uploaded replica records for ingest-commit.
type AgentIngestManifest struct {
	RelPath           string               `json:"rel_path"`
	FlattenCameraDirs bool                 `json:"flatten_camera_dirs"`
	UploadSource      string               `json:"upload_source"`
	MediaType         domain.MediaType     `json:"media_type"`
	OriginalFilename  string               `json:"original_filename"`
	PrimaryBlake3     string               `json:"primary_blake3"`
	MimeType          string               `json:"mime_type"`
	FileSize          int64                `json:"file_size"`
	LiveVideoBlake3   *string              `json:"live_video_blake3,omitempty"`
	LiveContentID     *string              `json:"live_content_id,omitempty"`
	LiveVideoFilename *string              `json:"live_video_filename,omitempty"`
	LiveVideoRelPath  *string              `json:"live_video_rel_path,omitempty"`
	LiveVideoMimeType *string              `json:"live_video_mime_type,omitempty"`
	LiveVideoSize     *int64               `json:"live_video_size,omitempty"`
	Width             int                  `json:"width"`
	Height            int                  `json:"height"`
	DurationMS        *int                 `json:"duration_ms,omitempty"`
	VideoCodec        *string              `json:"video_codec,omitempty"`
	FPS               *float64             `json:"fps,omitempty"`
	ThumbHash         string               `json:"thumbhash"`
	CapturedAt        *time.Time           `json:"captured_at,omitempty"`
	CameraMake        *string              `json:"camera_make,omitempty"`
	CameraModel       *string              `json:"camera_model,omitempty"`
	LensModel         *string              `json:"lens_model,omitempty"`
	FocalLengthMM     *float64             `json:"focal_length_mm,omitempty"`
	Aperture          *float64             `json:"aperture,omitempty"`
	ShutterSpeed      *string              `json:"shutter_speed,omitempty"`
	ShutterSeconds    *float64             `json:"shutter_seconds,omitempty"`
	ISO               *int                 `json:"iso,omitempty"`
	GPSLat            *float64             `json:"gps_lat,omitempty"`
	GPSLon            *float64             `json:"gps_lon,omitempty"`
	ExifRaw           map[string]any       `json:"exif_raw,omitempty"`
	IsPublic          bool                 `json:"is_public"`
	PublicEdgeURL     *string              `json:"public_edge_url,omitempty"`
	PublicEdgeThumb   *string              `json:"public_edge_thumb_url,omitempty"`
	DeferDerivatives  bool                 `json:"defer_derivatives"`
	Replicas          []AgentReplicaCommit `json:"replicas"`
	ThumbWebP         []byte               `json:"-"`
	PreviewWebP       []byte               `json:"-"`
	PosterPNG         []byte               `json:"-"`
}

// AgentTaskPayload returns a claimed derivative compute task with healthy replica metadata.
type AgentTaskPayload struct {
	Task     domain.DerivativeTask `json:"task"`
	Asset    domain.Asset          `json:"asset"`
	Replicas []domain.AssetReplica `json:"replicas"`
}

// AgentTaskCompleteInput carries derivatives and optional enriched metadata produced by an agent worker.
type AgentTaskCompleteInput struct {
	TaskID        string         `json:"task_id"`
	ErrorMessage  string         `json:"error_message"`
	ThumbHash     string         `json:"thumbhash"`
	Width         int            `json:"width"`
	Height        int            `json:"height"`
	DurationMS    *int           `json:"duration_ms,omitempty"`
	VideoCodec    *string        `json:"video_codec,omitempty"`
	FPS           *float64       `json:"fps,omitempty"`
	ThumbWebP     []byte         `json:"-"`
	PreviewWebP   []byte         `json:"-"`
	PosterPNG     []byte         `json:"-"`
	PublicEdgeURL *string        `json:"public_edge_url,omitempty"`
	PublicThumb   *string        `json:"public_edge_thumb_url,omitempty"`
}

// AgentService coordinates direct-storage agent tokens, bootstrap configs, heartbeats,
// direct ingest commits, and offloaded derivative compute tasks.
type AgentService struct {
	cfg         *config.Config
	store       Store
	ext         AgentScanStore
	derivatives *cache.DerivativeStore
	upload      *UploadService
}

// NewAgentService constructs an AgentService.
func NewAgentService(d Dependencies, ext AgentScanStore, upload *UploadService) *AgentService {
	return &AgentService{
		cfg:         d.Config,
		store:       d.Store,
		ext:         ext,
		derivatives: d.Derivatives,
		upload:      upload,
	}
}

func hashAgentToken(plaintext string) string {
	sum := blake3.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// AuthenticateToken verifies a bearer token against AGENT_API_TOKEN or DB-stored agent_tokens.
func (s *AgentService) AuthenticateToken(ctx context.Context, rawToken string) (string, bool) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return "", false
	}
	if s.cfg != nil && s.cfg.AgentAPIToken != "" {
		if len(tok) == len(s.cfg.AgentAPIToken) &&
			subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.AgentAPIToken)) == 1 {
			return "env-agent-token", true
		}
	}
	if s.ext == nil {
		return "", false
	}
	name, ok, err := s.ext.ValidateAgentTokenHash(ctx, hashAgentToken(tok))
	if err != nil || !ok {
		return "", false
	}
	return name, true
}

// ListAgents returns registered agent nodes.
func (s *AgentService) ListAgents(ctx context.Context) ([]domain.AgentNode, error) {
	if s.ext == nil {
		return []domain.AgentNode{}, nil
	}
	return s.ext.ListAgentNodes(ctx)
}

// ListTokens returns issued agent tokens without hashes.
func (s *AgentService) ListTokens(ctx context.Context) ([]domain.AgentToken, error) {
	if s.ext == nil {
		return []domain.AgentToken{}, nil
	}
	return s.ext.ListAgentTokens(ctx)
}

// IssueToken creates a new machine token and returns its plaintext once.
func (s *AgentService) IssueToken(ctx context.Context, name string) (*AgentTokenIssued, error) {
	if s.ext == nil {
		return nil, errors.New("agent store is not configured")
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return nil, fmt.Errorf("%w: token name is required", domain.ErrBadRequest)
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	plaintext := "ha_agt_" + base64.RawURLEncoding.EncodeToString(raw)
	prefix := plaintext[:14]
	rec, err := s.ext.CreateAgentToken(ctx, cleanName, prefix, hashAgentToken(plaintext))
	if err != nil {
		return nil, err
	}
	return &AgentTokenIssued{Token: *rec, Plaintext: plaintext}, nil
}

// RevokeToken revokes an existing agent token.
func (s *AgentService) RevokeToken(ctx context.Context, id string) error {
	if s.ext == nil {
		return errors.New("agent store is not configured")
	}
	return s.ext.RevokeAgentToken(ctx, id)
}

// Bootstrap returns full unmasked endpoint configs and storage policies for direct-storage uploads.
func (s *AgentService) Bootstrap(ctx context.Context) (*AgentBootstrapResponse, error) {
	endpoints, err := s.store.ListEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	policies, err := s.store.ListPolicies(ctx)
	if err != nil {
		return nil, err
	}
	resp := &AgentBootstrapResponse{
		Endpoints: endpoints,
		Policies:  policies,
	}
	for _, ep := range endpoints {
		if ep.IsPublicEdge {
			id := ep.ID
			resp.PublicEdgeID = &id
		}
	}
	for _, p := range policies {
		if p.IsDefault {
			id := p.ID
			resp.DefaultPolicy = &id
		}
	}
	return resp, nil
}

// Heartbeat upserts agent health, capabilities, and progress counters.
func (s *AgentService) Heartbeat(ctx context.Context, node domain.AgentNode) (*domain.AgentNode, error) {
	if s.ext == nil {
		return nil, errors.New("agent store is not configured")
	}
	if strings.TrimSpace(node.Name) == "" {
		return nil, fmt.Errorf("%w: agent name is required", domain.ErrBadRequest)
	}
	return s.ext.UpsertAgentHeartbeat(ctx, node)
}

type batchReplicaStore interface {
	ListReplicasForAssets(ctx context.Context, assetIDs []string) (map[string][]domain.AssetReplica, error)
}

// Precheck reports existing assets and which endpoint IDs already hold replicas for each BLAKE3.
func (s *AgentService) Precheck(ctx context.Context, hashes []string) ([]AgentPrecheckResult, error) {
	found, err := s.store.PrecheckBlake3(ctx, hashes)
	if err != nil {
		return nil, err
	}
	var batched map[string][]domain.AssetReplica
	if bs, ok := s.store.(batchReplicaStore); ok && len(found) > 0 {
		ids := make([]string, 0, len(found))
		for _, id := range found {
			ids = append(ids, id)
		}
		if res, berr := bs.ListReplicasForAssets(ctx, ids); berr == nil {
			batched = res
		}
	}
	out := make([]AgentPrecheckResult, 0, len(hashes))
	for _, raw := range hashes {
		h := strings.ToLower(strings.TrimSpace(raw))
		res := AgentPrecheckResult{Blake3: h, EndpointIDs: []string{}}
		if id, ok := found[h]; ok {
			idCopy := id
			res.Exists = true
			res.AssetID = &idCopy
			var reps []domain.AssetReplica
			if batched != nil {
				reps = batched[id]
			} else if fetched, rerr := s.store.ListReplicasByAsset(ctx, id); rerr == nil {
				reps = fetched
			}
			for _, rep := range reps {
				if rep.Status == domain.ReplicaStatusHealthy && rep.ComponentType == domain.ComponentPrimary {
					res.EndpointIDs = append(res.EndpointIDs, rep.EndpointID)
				}
			}
		}
		out = append(out, res)
	}
	return out, nil
}

// IngestCommit records metadata, replicas uploaded directly by the agent, and precomputed derivatives.
func (s *AgentService) IngestCommit(ctx context.Context, m AgentIngestManifest) (*domain.Asset, error) {
	primaryHash := strings.ToLower(strings.TrimSpace(m.PrimaryBlake3))
	if len(primaryHash) != 64 {
		return nil, fmt.Errorf("%w: valid 64-char primary_blake3 is required", domain.ErrBadRequest)
	}
	if len(m.Replicas) == 0 {
		return nil, fmt.Errorf("%w: at least one uploaded replica is required", domain.ErrBadRequest)
	}
	now := time.Now()

	// Idempotent upsert if the asset already exists.
	var asset *domain.Asset
	createdNewAsset := false
	if existing, err := s.store.GetAssetByPrimaryBlake3(ctx, primaryHash); err == nil {
		asset = existing
	} else if errors.Is(err, domain.ErrNotFound) {
		rel := strings.TrimSpace(m.RelPath)
		if rel == "" {
			rel = m.Replicas[0].StorageRelPath
		}
		logicalRel := FlattenCameraRelPath(rel, m.FlattenCameraDirs)
		dirPart, filePart := SplitRelPath(logicalRel)
		if filePart == "" {
			filePart = m.OriginalFilename
		}
		var folderID *string
		if dirPart != "" {
			if f, ferr := s.store.EnsureFolderPath(ctx, dirPart); ferr == nil && f != nil {
				idCopy := f.ID
				folderID = &idCopy
			}
		}
		mt := m.MediaType
		if mt == "" {
			mt = domain.MediaTypePhoto
		}
		exifRaw := m.ExifRaw
		if exifRaw == nil {
			exifRaw = map[string]any{}
		}
		created, cerr := s.store.CreateAsset(ctx, domain.Asset{
			FolderID:          folderID,
			MediaType:         mt,
			OriginalFilename:  filePart,
			OriginalRelPath:   m.Replicas[0].StorageRelPath,
			PrimaryBlake3:     primaryHash,
			LiveVideoBlake3:   m.LiveVideoBlake3,
			LiveContentID:     m.LiveContentID,
			LiveVideoFilename: m.LiveVideoFilename,
			LiveVideoRelPath:  m.LiveVideoRelPath,
			MimeType:          m.MimeType,
			LiveVideoMimeType: m.LiveVideoMimeType,
			FileSize:          m.FileSize,
			LiveVideoSize:     m.LiveVideoSize,
			Width:             m.Width,
			Height:            m.Height,
			DurationMS:        m.DurationMS,
			VideoCodec:        m.VideoCodec,
			FPS:               m.FPS,
			ThumbHash:         m.ThumbHash,
			PublicEdgeURL:     m.PublicEdgeURL,
			PublicEdgeThumbURL: m.PublicEdgeThumb,
			UploadSource:      strings.TrimSpace(m.UploadSource),
			CapturedAt:        m.CapturedAt,
			CameraMake:        m.CameraMake,
			CameraModel:       m.CameraModel,
			LensModel:         m.LensModel,
			FocalLengthMM:     m.FocalLengthMM,
			Aperture:          m.Aperture,
			ShutterSpeed:      m.ShutterSpeed,
			ShutterSeconds:    m.ShutterSeconds,
			ISO:               m.ISO,
			GPSLat:            m.GPSLat,
			GPSLon:            m.GPSLon,
			ExifRaw:           exifRaw,
			IsPublic:          m.IsPublic,
		})
		if cerr != nil {
			return nil, cerr
		}
		asset = created
		createdNewAsset = true
	} else {
		return nil, err
	}

	persistedReplicas := 0
	for _, rep := range m.Replicas {
		comp := rep.ComponentType
		if comp == "" {
			comp = domain.ComponentPrimary
		}
		sz := rep.ExpectedSize
		hash := strings.ToLower(strings.TrimSpace(rep.ExpectedBlake3))
		if hash == "" {
			hash = primaryHash
		}
		if _, rerr := s.store.UpsertReplica(ctx, domain.AssetReplica{
			AssetID:        asset.ID,
			EndpointID:     rep.EndpointID,
			ComponentType:  comp,
			StorageRelPath: rep.StorageRelPath,
			ExpectedBlake3: hash,
			ExpectedSize:   rep.ExpectedSize,
			ActualSize:     &sz,
			Status:         domain.ReplicaStatusHealthy,
			LastVerifiedAt: &now,
		}); rerr == nil {
			persistedReplicas++
		}
	}
	if createdNewAsset && len(m.Replicas) > 0 && persistedReplicas == 0 {
		_ = s.store.DeleteAsset(ctx, asset.ID)
		return nil, fmt.Errorf("failed to persist agent replica records")
	}

	if s.derivatives != nil && (len(m.ThumbWebP) > 0 || len(m.PreviewWebP) > 0 || len(m.PosterPNG) > 0) {
		thumbReady, previewReady := asset.ThumbReady, asset.PreviewReady
		if len(m.ThumbWebP) > 0 {
			if err := s.derivatives.Put(asset.ID, cache.DerivativeThumb, m.ThumbWebP); err == nil {
				thumbReady = true
			}
		}
		if len(m.PreviewWebP) > 0 {
			if err := s.derivatives.Put(asset.ID, cache.DerivativePreview, m.PreviewWebP); err == nil {
				previewReady = true
			}
		}
		posterData := selectWebPPoster(m.PosterPNG, m.PreviewWebP)
		if len(posterData) > 0 {
			_ = s.derivatives.Put(asset.ID, cache.DerivativePoster, posterData)
		}
		_ = s.store.UpdateAssetDerivatives(ctx, asset.ID, m.ThumbHash, thumbReady, previewReady, m.Width, m.Height, m.PublicEdgeURL, m.PublicEdgeThumb)
	} else if m.DeferDerivatives && s.ext != nil && !asset.ThumbReady {
		_ = s.ext.EnqueueDerivativeTask(ctx, asset.ID)
	}

	return s.store.GetAsset(ctx, asset.ID)
}

// ClaimTask atomically assigns the next pending derivative compute task to an agent worker.
func (s *AgentService) ClaimTask(ctx context.Context, agentName string) (*AgentTaskPayload, error) {
	if s.ext == nil {
		return nil, domain.ErrNotFound
	}
	task, err := s.ext.ClaimNextDerivativeTask(ctx, strings.TrimSpace(agentName))
	if err != nil {
		return nil, err
	}
	asset, err := s.store.GetAsset(ctx, task.AssetID)
	if err != nil {
		return nil, err
	}
	replicas, err := s.store.ListReplicasByAsset(ctx, task.AssetID)
	if err != nil {
		return nil, err
	}
	return &AgentTaskPayload{
		Task:     *task,
		Asset:    *asset,
		Replicas: replicas,
	}, nil
}

type derivativeTaskLookupStore interface {
	GetDerivativeTask(ctx context.Context, taskID string) (*domain.DerivativeTask, error)
}

type assetVideoMetaUpdater interface {
	UpdateAssetVideoMetadata(ctx context.Context, assetID string, durationMS *int, videoCodec *string, fps *float64) error
}

func selectWebPPoster(poster, previewWebP []byte) []byte {
	if len(poster) == 0 {
		return previewWebP
	}
	if bytes.HasPrefix(poster, []byte("\x89PNG\r\n\x1a\n")) && len(previewWebP) > 0 {
		return previewWebP
	}
	return poster
}

// CompleteTask stores derivatives generated by a remote agent before marking the task complete.
func (s *AgentService) CompleteTask(ctx context.Context, in AgentTaskCompleteInput) (*domain.DerivativeTask, error) {
	if s.ext == nil {
		return nil, errors.New("agent store is not configured")
	}
	if in.ErrorMessage != "" {
		return s.ext.CompleteDerivativeTask(ctx, in.TaskID, in.ErrorMessage)
	}

	var assetID string
	if lookup, ok := s.ext.(derivativeTaskLookupStore); ok {
		existingTask, err := lookup.GetDerivativeTask(ctx, in.TaskID)
		if err != nil {
			return nil, err
		}
		if existingTask.Status != "CLAIMED" && existingTask.Status != "PENDING" {
			return nil, domain.ErrConflict
		}
		assetID = existingTask.AssetID
	}

	writeDerivatives := func(targetAssetID string) error {
		if s.derivatives != nil {
			thumbReady, previewReady := false, false
			if len(in.ThumbWebP) > 0 {
				if err := s.derivatives.Put(targetAssetID, cache.DerivativeThumb, in.ThumbWebP); err != nil {
					return err
				}
				thumbReady = true
			}
			if len(in.PreviewWebP) > 0 {
				if err := s.derivatives.Put(targetAssetID, cache.DerivativePreview, in.PreviewWebP); err != nil {
					return err
				}
				previewReady = true
			}
			if posterData := selectWebPPoster(in.PosterPNG, in.PreviewWebP); len(posterData) > 0 {
				if err := s.derivatives.Put(targetAssetID, cache.DerivativePoster, posterData); err != nil {
					return err
				}
				if !thumbReady {
					thumbReady = true
				}
			}
			if err := s.store.UpdateAssetDerivatives(ctx, targetAssetID, in.ThumbHash, thumbReady, previewReady, in.Width, in.Height, in.PublicEdgeURL, in.PublicThumb); err != nil {
				return err
			}
		}
		if (in.DurationMS != nil || in.VideoCodec != nil || in.FPS != nil) {
			if vmStore, ok := s.store.(assetVideoMetaUpdater); ok {
				_ = vmStore.UpdateAssetVideoMetadata(ctx, targetAssetID, in.DurationMS, in.VideoCodec, in.FPS)
			}
		}
		return nil
	}

	if assetID != "" {
		if err := writeDerivatives(assetID); err != nil {
			return nil, err
		}
	}

	task, err := s.ext.CompleteDerivativeTask(ctx, in.TaskID, "")
	if err != nil {
		return nil, err
	}
	if assetID == "" {
		if err := writeDerivatives(task.AssetID); err != nil {
			return nil, err
		}
	}
	return task, nil
}
