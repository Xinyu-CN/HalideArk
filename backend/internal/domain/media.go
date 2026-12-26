package domain

import (
	"context"
	"time"
)

// PhotoMetadata contains parsed EXIF, dimension, and Live Photo pairing identifiers.
type PhotoMetadata struct {
	Width          int
	Height         int
	MimeType       string
	CapturedAt     *time.Time
	CameraMake     *string
	CameraModel    *string
	LensModel      *string
	FocalLengthMM  *float64
	Aperture       *float64
	ShutterSpeed   *string
	ShutterSeconds *float64
	ISO            *int
	GPSLat         *float64
	GPSLon         *float64
	LiveContentID  *string
	ExifRaw        map[string]any
}

// VideoMetadata contains ffprobe output for standalone videos and Live Photo motion clips.
type VideoMetadata struct {
	Width         int
	Height        int
	DurationMS    int
	VideoCodec    string
	FPS           float64
	MimeType      string
	CapturedAt    *time.Time
	CameraMake    *string
	CameraModel   *string
	LiveContentID *string
	RawMetadata   map[string]any
}

// VisibleWatermarkOptions configures adaptive corner text or PNG badge watermarking.
type VisibleWatermarkOptions struct {
	Text      string
	LogoPNG   []byte
	Corner    string // "bottom-right" (default), "bottom-left", "top-right", "top-left"
	Opacity   float64
	SizeRatio float64 // fraction of longest image edge; defaults to ~0.022
}

// DerivativeOptions configures ingest thumb and 2K preview generation.
type DerivativeOptions struct {
	ThumbMaxEdge     int // defaults to 600
	PreviewMaxEdge   int // defaults to 2048
	ThumbQuality     int // defaults to 78
	PreviewQuality   int // defaults to 84
	VisibleWatermark *VisibleWatermarkOptions
}

// DerivativeResult holds generated privacy-stripped WebP derivatives and ThumbHash.
type DerivativeResult struct {
	ThumbWebP     []byte
	PreviewWebP   []byte
	ThumbWidth    int
	ThumbHeight   int
	PreviewWidth  int
	PreviewHeight int
	ThumbHash     string
	Width         int
	Height        int
}

// ShareRenderOptions configures on-demand share derivative synthesis.
type ShareRenderOptions struct {
	MaxEdge          int // defaults to 2048
	OutputFormat     string
	Quality          int
	VisibleWatermark *VisibleWatermarkOptions
	BlindShareCode   string // non-empty enables DWT-DCT blind watermark embedding
}

// LivePhotoCandidate represents a single photo or motion file within an upload batch.
type LivePhotoCandidate struct {
	Key           string
	RelPath       string
	Filename      string
	IsVideo       bool
	DurationMS    int
	LiveContentID string
	ExplicitKey   string
}

// LivePhotoPair links a matched static photo candidate and motion clip candidate.
type LivePhotoPair struct {
	PhotoKey  string
	MotionKey string
	MatchRule string // "CONTENT_ID", "EXPLICIT_KEY", "STEM_DURATION"
}

// MediaProcessor handles libvips image processing, ffprobe/ffmpeg video inspection, and watermarking.
type MediaProcessor interface {
	InspectPhoto(ctx context.Context, data []byte, filename string) (*PhotoMetadata, error)
	InspectVideo(ctx context.Context, filePath string) (*VideoMetadata, error)
	ExtractVideoPoster(ctx context.Context, filePath string) (posterBytes []byte, width int, height int, err error)
	GenerateDerivatives(ctx context.Context, photoData []byte, opts DerivativeOptions) (*DerivativeResult, error)
	RenderShareImage(ctx context.Context, photoData []byte, opts ShareRenderOptions) (output []byte, contentType string, err error)
	ApplyVisibleWatermark(ctx context.Context, photoData []byte, opts VisibleWatermarkOptions) ([]byte, error)
}

// LivePhotoPairer pairs static photos and short motion clips using dual-track matching.
type LivePhotoPairer interface {
	PairCandidates(candidates []LivePhotoCandidate) (pairs []LivePhotoPair, unpaired []LivePhotoCandidate)
}
