package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"luminavault/backend/internal/domain"
)

const (
	secretMask        = "********"
	UnsetReadPriority = -1 << 30
)

var secretConfigKeys = map[string]struct{}{
	"secret_key":        {},
	"secret_access_key": {},
	"access_key_secret": {},
	"password":          {},
	"token":             {},
	"api_token":         {},
	"session_token":     {},
	"bearer_token":      {},
}

func isSecretConfigKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if _, ok := secretConfigKeys[lower]; ok {
		return true
	}
	return strings.HasSuffix(lower, "_secret") ||
		strings.HasSuffix(lower, "_password") ||
		strings.HasSuffix(lower, "_token")
}

func maskEndpointSecrets(ep domain.StorageEndpoint) domain.StorageEndpoint {
	if len(ep.Config) == 0 {
		return ep
	}
	cloned := make(map[string]any, len(ep.Config))
	for k, v := range ep.Config {
		if isSecretConfigKey(k) {
			if s, ok := v.(string); ok && s != "" {
				cloned[k] = secretMask
				continue
			}
		}
		cloned[k] = v
	}
	ep.Config = cloned
	return ep
}

// StorageTestResult matches the OpenAPI connectivity check response.
type StorageTestResult struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Message   string `json:"message"`
}

// ScrubTriggerInput configures an on-demand or scheduled scrub pass.
type ScrubTriggerInput struct {
	JobType    domain.ScrubJobType
	EndpointID *string
	SampleRate float64
}

// HealInput selects anomalous replicas for cross-replica repair.
type HealInput struct {
	ReplicaIDs []string
	EndpointID *string
}

// StorageService manages storage endpoints, routing policies, async replication callbacks,
// dual-layer scrubbing, and cross-replica healing.
type StorageService struct {
	store     Store
	build     domain.DriverBuilder
	scrubber  domain.Scrubber
	jobMu     sync.Mutex
	activeJob map[string]bool
}

// NewStorageService constructs a StorageService.
func NewStorageService(store Store, build domain.DriverBuilder, scrubber domain.Scrubber) *StorageService {
	return &StorageService{
		store:     store,
		build:     build,
		scrubber:  scrubber,
		activeJob: make(map[string]bool),
	}
}

func (s *StorageService) acquireEndpointJob(scope string) bool {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	if s.activeJob == nil {
		s.activeJob = make(map[string]bool)
	}
	if s.activeJob[scope] {
		return false
	}
	s.activeJob[scope] = true
	return true
}

func (s *StorageService) releaseEndpointJob(scope string) {
	s.jobMu.Lock()
	delete(s.activeJob, scope)
	s.jobMu.Unlock()
}

// ListEndpoints returns all storage endpoints with secret configuration fields masked.
func (s *StorageService) ListEndpoints(ctx context.Context) ([]domain.StorageEndpoint, error) {
	list, err := s.store.ListEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i] = maskEndpointSecrets(list[i])
	}
	return list, nil
}

// CreateEndpoint validates and creates a storage endpoint.
func (s *StorageService) CreateEndpoint(ctx context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, fmt.Errorf("%w: endpoint name is required", domain.ErrBadRequest)
	}
	if in.DriverType != domain.EndpointLocal && in.DriverType != domain.EndpointS3 && in.DriverType != domain.EndpointAList {
		return nil, fmt.Errorf("%w: unsupported driver type", domain.ErrBadRequest)
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	created, err := s.store.CreateEndpoint(ctx, in)
	if err != nil {
		return nil, err
	}
	masked := maskEndpointSecrets(*created)
	return &masked, nil
}

// EndpointPatchInput carries partial updates for PATCH /storage/endpoints/{endpointId}.
type EndpointPatchInput struct {
	ID             string
	Name           string
	DriverType     domain.EndpointType
	Config         map[string]any
	IsPublicEdge   *bool
	IsDefaultWrite *bool
	IsEnabled      *bool
	ReadPriority   *int
}

// PatchEndpoint applies partial updates to a storage endpoint, preserving omitted fields and masked secrets.
func (s *StorageService) PatchEndpoint(ctx context.Context, in EndpointPatchInput) (*domain.StorageEndpoint, error) {
	existing, err := s.store.GetEndpoint(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	target := domain.StorageEndpoint{
		ID:             in.ID,
		Name:           in.Name,
		DriverType:     in.DriverType,
		Config:         in.Config,
		IsPublicEdge:   existing.IsPublicEdge,
		IsDefaultWrite: existing.IsDefaultWrite,
		IsEnabled:      existing.IsEnabled,
		ReadPriority:   UnsetReadPriority,
	}
	if in.IsPublicEdge != nil {
		target.IsPublicEdge = *in.IsPublicEdge
	}
	if in.IsDefaultWrite != nil {
		target.IsDefaultWrite = *in.IsDefaultWrite
	}
	if in.IsEnabled != nil {
		target.IsEnabled = *in.IsEnabled
	}
	if in.ReadPriority != nil {
		target.ReadPriority = *in.ReadPriority
	}
	return s.UpdateEndpoint(ctx, target)
}

// UpdateEndpoint updates a storage endpoint, preserving existing secrets if masked or omitted.
func (s *StorageService) UpdateEndpoint(ctx context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	existing, err := s.store.GetEndpoint(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = existing.Name
	}
	if in.DriverType == "" {
		in.DriverType = existing.DriverType
	}
	if in.DriverType != domain.EndpointLocal && in.DriverType != domain.EndpointS3 && in.DriverType != domain.EndpointAList {
		return nil, fmt.Errorf("%w: unsupported driver type", domain.ErrBadRequest)
	}
	merged := make(map[string]any, len(existing.Config)+len(in.Config))
	for k, v := range existing.Config {
		merged[k] = v
	}
	for k, v := range in.Config {
		if isSecretConfigKey(k) {
			if v == nil {
				continue
			}
			if str, ok := v.(string); ok && (str == "" || str == secretMask) {
				continue
			}
			merged[k] = v
			continue
		}
		if v == nil {
			delete(merged, k)
			continue
		}
		if str, ok := v.(string); ok && strings.TrimSpace(str) == "" {
			delete(merged, k)
			continue
		}
		merged[k] = v
	}
	in.Config = merged
	if in.ReadPriority == UnsetReadPriority {
		in.ReadPriority = existing.ReadPriority
	}
	updated, err := s.store.UpdateEndpoint(ctx, in)
	if err != nil {
		return nil, err
	}
	masked := maskEndpointSecrets(*updated)
	return &masked, nil
}

// DeleteEndpoint deletes a storage endpoint by ID.
func (s *StorageService) DeleteEndpoint(ctx context.Context, id string) error {
	return s.store.DeleteEndpoint(ctx, id)
}

// TestEndpoint checks live connectivity to a configured storage endpoint.
func (s *StorageService) TestEndpoint(ctx context.Context, id string) (*StorageTestResult, error) {
	ep, err := s.store.GetEndpoint(ctx, id)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	now := start
	if s.build == nil {
		msg := "Storage driver builder is not configured."
		_ = s.store.UpdateEndpointStatus(ctx, ep.ID, domain.EndpointStatusOffline, &msg, now)
		return &StorageTestResult{OK: false, LatencyMS: 0, Message: msg}, nil
	}
	drv, err := s.build(*ep)
	if err != nil {
		msg := err.Error()
		_ = s.store.UpdateEndpointStatus(ctx, ep.ID, domain.EndpointStatusOffline, &msg, now)
		return &StorageTestResult{OK: false, LatencyMS: time.Since(start).Milliseconds(), Message: msg}, nil
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := drv.Ping(pingCtx); err != nil {
		msg := err.Error()
		_ = s.store.UpdateEndpointStatus(ctx, ep.ID, domain.EndpointStatusOffline, &msg, now)
		return &StorageTestResult{OK: false, LatencyMS: time.Since(start).Milliseconds(), Message: msg}, nil
	}
	_ = s.store.UpdateEndpointStatus(ctx, ep.ID, domain.EndpointStatusHealthy, nil, now)
	return &StorageTestResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   "Endpoint is reachable.",
	}, nil
}

// ListPolicies returns all storage write routing policies.
func (s *StorageService) ListPolicies(ctx context.Context) ([]domain.StoragePolicy, error) {
	return s.store.ListPolicies(ctx)
}

// CreatePolicy validates and creates a storage routing policy.
func (s *StorageService) CreatePolicy(ctx context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.SyncEndpointIDs) == 0 {
		return nil, fmt.Errorf("%w: policy name and sync_endpoint_ids are required", domain.ErrBadRequest)
	}
	return s.store.CreatePolicy(ctx, in)
}

// UpdatePolicy validates and updates a storage routing policy.
func (s *StorageService) UpdatePolicy(ctx context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.SyncEndpointIDs) == 0 {
		return nil, fmt.Errorf("%w: policy name and sync_endpoint_ids are required", domain.ErrBadRequest)
	}
	return s.store.UpdatePolicy(ctx, in)
}

// DeletePolicy deletes a storage routing policy.
func (s *StorageService) DeletePolicy(ctx context.Context, id string) error {
	return s.store.DeletePolicy(ctx, id)
}

// ListAnomalies returns replicas currently in an anomalous state.
func (s *StorageService) ListAnomalies(ctx context.Context, endpointID *string, status *domain.ReplicaStatus) ([]domain.AssetReplica, error) {
	return s.store.ListAnomalies(ctx, endpointID, status)
}

// ListScrubJobs returns recent scrub and heal jobs.
func (s *StorageService) ListScrubJobs(ctx context.Context, limit int) ([]domain.ScrubJob, error) {
	return s.store.ListScrubJobs(ctx, limit)
}

// HandleReplicationCallback records async replication outcomes in PostgreSQL.
func (s *StorageService) HandleReplicationCallback(ctx context.Context, task domain.ReplicationTask, status domain.ReplicaStatus, actualSize *int64, errMsg string) error {
	return s.store.UpdateReplicaStatusByKey(ctx, task.AssetID, task.TargetEndpoint.ID, task.ComponentType, status, actualSize, errMsg)
}

// TriggerScrub creates a scrub job and executes it asynchronously with per-endpoint conflict protection.
func (s *StorageService) TriggerScrub(ctx context.Context, in ScrubTriggerInput) (*domain.ScrubJob, error) {
	if in.JobType != domain.ScrubJobLightMetadata && in.JobType != domain.ScrubJobDeepBlake3 {
		return nil, fmt.Errorf("%w: unsupported scrub job type", domain.ErrBadRequest)
	}
	scope := "scrub:all"
	if in.EndpointID != nil && *in.EndpointID != "" {
		scope = "scrub:" + *in.EndpointID
	}
	if !s.acquireEndpointJob(scope) {
		return nil, fmt.Errorf("%w: a scrub job is already running for this target", domain.ErrConflict)
	}
	rate := in.SampleRate
	if rate <= 0 || rate > 1 {
		rate = 1.0
	}
	job, err := s.store.CreateScrubJob(ctx, domain.ScrubJob{
		JobType:    in.JobType,
		EndpointID: in.EndpointID,
		SampleRate: rate,
		Status:     domain.ScrubStatusPending,
		Summary:    "Queued for execution.",
	})
	if err != nil {
		s.releaseEndpointJob(scope)
		return nil, err
	}
	go func() {
		defer s.releaseEndpointJob(scope)
		s.runScrubJob(context.WithoutCancel(ctx), *job)
	}()
	return job, nil
}

func (s *StorageService) runScrubJob(ctx context.Context, job domain.ScrubJob) {
	started := time.Now()
	job.Status = domain.ScrubStatusRunning
	job.StartedAt = &started
	job.Summary = "Running integrity check."
	_ = s.store.UpdateScrubJob(ctx, job)

	if s.scrubber == nil {
		msg := "Scrubber is not configured."
		completed := time.Now()
		job.Status = domain.ScrubStatusFailed
		job.ErrorMessage = &msg
		job.Summary = msg
		job.CompletedAt = &completed
		_ = s.store.UpdateScrubJob(ctx, job)
		return
	}

	targets, err := s.store.ListReplicasForScrub(ctx, job.EndpointID)
	if err != nil {
		s.failScrubJob(ctx, job, err)
		return
	}
	endpoints, err := s.store.ListEndpoints(ctx)
	if err != nil {
		s.failScrubJob(ctx, job, err)
		return
	}
	epMap := make(map[string]domain.StorageEndpoint, len(endpoints))
	for _, ep := range endpoints {
		epMap[ep.ID] = ep
	}
	res, err := s.scrubber.RunScrub(ctx, domain.ScrubOptions{
		JobType:     job.JobType,
		EndpointID:  job.EndpointID,
		SampleRate:  job.SampleRate,
		Concurrency: 4,
	}, targets, epMap)
	if err != nil {
		s.failScrubJob(ctx, job, err)
		return
	}
	for _, upd := range res.Updates {
		if err := s.store.UpdateReplicaScrubStatus(ctx, upd.ReplicaID, upd.Status, upd.ActualSize, upd.DeepCheck, upd.ErrMessage); err != nil {
			slog.Warn("update replica scrub status failed", "replica_id", upd.ReplicaID, "err", err)
		}
	}
	completed := time.Now()
	job.Status = domain.ScrubStatusCompleted
	job.TotalReplicas = res.TotalReplicas
	job.CheckedReplicas = res.CheckedReplicas
	job.HealthyCount = res.HealthyCount
	job.AnomalyCount = res.AnomalyCount
	job.FailedCount = res.FailedCount
	job.Summary = fmt.Sprintf("Checked %d of %d replicas: %d healthy, %d anomalies, %d failed.",
		res.CheckedReplicas, res.TotalReplicas, res.HealthyCount, res.AnomalyCount, res.FailedCount)
	job.CompletedAt = &completed
	_ = s.store.UpdateScrubJob(ctx, job)
}

func (s *StorageService) failScrubJob(ctx context.Context, job domain.ScrubJob, err error) {
	completed := time.Now()
	msg := err.Error()
	job.Status = domain.ScrubStatusFailed
	job.ErrorMessage = &msg
	job.Summary = "Job failed."
	job.CompletedAt = &completed
	_ = s.store.UpdateScrubJob(ctx, job)
}

// TriggerHeal creates a cross-replica heal job and executes it asynchronously.
func (s *StorageService) TriggerHeal(ctx context.Context, in HealInput) (*domain.ScrubJob, error) {
	job, err := s.store.CreateScrubJob(ctx, domain.ScrubJob{
		JobType:    domain.ScrubJobHeal,
		EndpointID: in.EndpointID,
		SampleRate: 1.0,
		Status:     domain.ScrubStatusPending,
		Summary:    "Queued for cross-replica heal.",
	})
	if err != nil {
		return nil, err
	}
	go s.runHealJob(context.WithoutCancel(ctx), *job, in)
	return job, nil
}

func (s *StorageService) runHealJob(ctx context.Context, job domain.ScrubJob, in HealInput) {
	started := time.Now()
	job.Status = domain.ScrubStatusRunning
	job.StartedAt = &started
	job.Summary = "Running cross-replica repair."
	_ = s.store.UpdateScrubJob(ctx, job)

	if s.scrubber == nil {
		s.failScrubJob(ctx, job, errors.New("scrubber is not configured"))
		return
	}
	anomalies, err := s.store.ListReplicasForHeal(ctx, in.ReplicaIDs, in.EndpointID)
	if err != nil {
		s.failScrubJob(ctx, job, err)
		return
	}
	endpoints, err := s.store.ListEndpoints(ctx)
	if err != nil {
		s.failScrubJob(ctx, job, err)
		return
	}
	epMap := make(map[string]domain.StorageEndpoint, len(endpoints))
	for _, ep := range endpoints {
		epMap[ep.ID] = ep
	}

	targets := make([]domain.HealTarget, 0, len(anomalies))
	for _, anom := range anomalies {
		targetEP, ok := epMap[anom.EndpointID]
		if !ok {
			continue
		}
		asset, err := s.store.GetAsset(ctx, anom.AssetID)
		if err != nil {
			continue
		}
		contentType := asset.MimeType
		if anom.ComponentType == domain.ComponentLiveVideo && asset.LiveVideoMimeType != nil {
			contentType = *asset.LiveVideoMimeType
		}
		candidates := make([]domain.HealCandidate, 0)
		for _, r := range asset.Replicas {
			if r.ID == anom.ID || r.ComponentType != anom.ComponentType || r.Status != domain.ReplicaStatusHealthy {
				continue
			}
			srcEP, ok := epMap[r.EndpointID]
			if !ok || !srcEP.IsEnabled {
				continue
			}
			candidates = append(candidates, domain.HealCandidate{
				Endpoint:       srcEP,
				StorageRelPath: r.StorageRelPath,
				ExpectedBlake3: r.ExpectedBlake3,
				ExpectedSize:   r.ExpectedSize,
			})
		}
		targets = append(targets, domain.HealTarget{
			ReplicaID:      anom.ID,
			AssetID:        anom.AssetID,
			ComponentType:  anom.ComponentType,
			TargetEndpoint: targetEP,
			TargetRelPath:  anom.StorageRelPath,
			ExpectedBlake3: anom.ExpectedBlake3,
			ExpectedSize:   anom.ExpectedSize,
			ContentType:    contentType,
			Candidates:     candidates,
		})
	}

	res, err := s.scrubber.HealReplicas(ctx, targets)
	if err != nil {
		s.failScrubJob(ctx, job, err)
		return
	}
	for _, upd := range res.Updates {
		if err := s.store.UpdateReplicaScrubStatus(ctx, upd.ReplicaID, upd.NewStatus, upd.ActualSize, upd.Healed, upd.ErrMessage); err != nil {
			slog.Warn("update healed replica status failed", "replica_id", upd.ReplicaID, "err", err)
		}
	}
	completed := time.Now()
	job.Status = domain.ScrubStatusCompleted
	job.TotalReplicas = res.TotalTargets
	job.CheckedReplicas = res.TotalTargets
	job.HealedCount = res.HealedCount
	job.FailedCount = res.FailedCount
	job.Summary = fmt.Sprintf("Processed %d anomalous replicas: %d healed, %d failed.",
		res.TotalTargets, res.HealedCount, res.FailedCount)
	job.CompletedAt = &completed
	_ = s.store.UpdateScrubJob(ctx, job)
}

type staleSyncingReplicaStore interface {
	FailStaleSyncingReplicas(ctx context.Context, olderThan time.Duration) (int64, error)
}

// RecoverStaleSyncingReplicas marks replicas left in SYNCING past maxAge (e.g. after a crash)
// as FAILED so they appear in anomalies and can be repaired by Heal.
func (s *StorageService) RecoverStaleSyncingReplicas(ctx context.Context, maxAge time.Duration) {
	recStore, ok := s.store.(staleSyncingReplicaStore)
	if !ok {
		return
	}
	if count, err := recStore.FailStaleSyncingReplicas(ctx, maxAge); err != nil {
		slog.Warn("failed to recover stale syncing replicas", "err", err)
	} else if count > 0 {
		slog.Info("marked stale syncing replicas as failed for healing", "count", count)
	}
}

// StartLightScrubScheduler recovers stale SYNCING replicas on startup and triggers periodic LIGHT_METADATA scrub passes until ctx is canceled.
func (s *StorageService) StartLightScrubScheduler(ctx context.Context, interval time.Duration) {
	go s.RecoverStaleSyncingReplicas(ctx, 15*time.Minute)
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.RecoverStaleSyncingReplicas(ctx, 15*time.Minute)
				if _, err := s.TriggerScrub(ctx, ScrubTriggerInput{
					JobType:    domain.ScrubJobLightMetadata,
					SampleRate: 1.0,
				}); err != nil {
					slog.Warn("scheduled light scrub failed to queue", "err", err)
				}
			}
		}
	}()
}
