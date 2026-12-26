package main

import (
	"context"
	"errors"
	"image"

	"luminavault/backend/internal/domain"
)

var errDriverNotWired = errors.New("phase 1 driver is not wired in this build")

// unconfiguredMediaProcessor satisfies domain.MediaProcessor until Phase 3 wires mediapipe.New().
type unconfiguredMediaProcessor struct{}

func (unconfiguredMediaProcessor) InspectPhoto(context.Context, []byte, string) (*domain.PhotoMetadata, error) {
	return nil, errDriverNotWired
}
func (unconfiguredMediaProcessor) InspectVideo(context.Context, string) (*domain.VideoMetadata, error) {
	return nil, errDriverNotWired
}
func (unconfiguredMediaProcessor) ExtractVideoPoster(context.Context, string) ([]byte, int, int, error) {
	return nil, 0, 0, errDriverNotWired
}
func (unconfiguredMediaProcessor) GenerateDerivatives(context.Context, []byte, domain.DerivativeOptions) (*domain.DerivativeResult, error) {
	return nil, errDriverNotWired
}
func (unconfiguredMediaProcessor) RenderShareImage(context.Context, []byte, domain.ShareRenderOptions) ([]byte, string, error) {
	return nil, "", errDriverNotWired
}
func (unconfiguredMediaProcessor) ApplyVisibleWatermark(context.Context, []byte, domain.VisibleWatermarkOptions) ([]byte, error) {
	return nil, errDriverNotWired
}

// noopPairer satisfies domain.LivePhotoPairer until Phase 3 wires mediapipe.NewLivePhotoPairer().
type noopPairer struct{}

func (noopPairer) PairCandidates(c []domain.LivePhotoCandidate) ([]domain.LivePhotoPair, []domain.LivePhotoCandidate) {
	return nil, c
}

// unconfiguredWatermarker satisfies domain.BlindWatermarker until Phase 3 wires watermark.New().
type unconfiguredWatermarker struct{}

func (unconfiguredWatermarker) Embed(image.Image, string) (image.Image, float64, error) {
	return nil, 0, errDriverNotWired
}
func (unconfiguredWatermarker) EmbedBytes([]byte, string, string, int) ([]byte, float64, error) {
	return nil, 0, errDriverNotWired
}
func (unconfiguredWatermarker) Extract(image.Image) (*domain.WatermarkExtractResult, error) {
	return nil, errDriverNotWired
}
func (unconfiguredWatermarker) ExtractBytes([]byte) (*domain.WatermarkExtractResult, error) {
	return nil, errDriverNotWired
}

func unconfiguredDriverBuilder(domain.StorageEndpoint) (domain.StorageDriver, error) {
	return nil, errDriverNotWired
}

// passthroughPathResolver satisfies domain.PathResolver until Phase 3 wires storage.RelativePathResolver{}.
type passthroughPathResolver struct{}

func (passthroughPathResolver) ResolvePath(_ context.Context, _ domain.StorageDriver, desired, _ string, _ domain.HashLookup) (string, bool, error) {
	return desired, false, nil
}
func (passthroughPathResolver) ResolvePairPath(_ context.Context, _ domain.StorageDriver, primary, _, motion, _ string, _ domain.HashLookup) (string, string, error) {
	return primary, motion, nil
}

// noopReplicator satisfies domain.ReplicationManager until Phase 3 wires storage.NewAsyncReplicationManager().
type noopReplicator struct{}

func (noopReplicator) Enqueue(domain.ReplicationTask) error { return nil }
func (noopReplicator) Start(context.Context)                {}
func (noopReplicator) Stop()                                {}

// unconfiguredScrubber satisfies domain.Scrubber until Phase 3 wires scrubber.New().
type unconfiguredScrubber struct{}

func (unconfiguredScrubber) RunScrub(context.Context, domain.ScrubOptions, []domain.ScrubReplicaTarget, map[string]domain.StorageEndpoint) (*domain.ScrubResult, error) {
	return nil, errDriverNotWired
}
func (unconfiguredScrubber) HealReplicas(context.Context, []domain.HealTarget) (*domain.HealResult, error) {
	return nil, errDriverNotWired
}
