// Package mediapipe implements LuminaVault's photo and video pipeline.
package mediapipe

import (
	"context"
	"errors"
	"strings"

	"golang.org/x/image/draw"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/watermark"
)

type Processor struct {
	Pairer
	Watermarker domain.BlindWatermarker
}

func New() *Processor { return &Processor{Watermarker: watermark.New()} }

var _ domain.MediaProcessor = (*Processor)(nil)

func positive(n, fallback int) int {
	if n <= 0 {
		return fallback
	}
	return n
}

func (p *Processor) GenerateDerivatives(ctx context.Context, data []byte, opts domain.DerivativeOptions) (*domain.DerivativeResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src, err := readPhoto(data, positive(opts.ThumbMaxEdge, 600), positive(opts.PreviewMaxEdge, 2048))
	if err != nil {
		return nil, err
	}
	thumb, preview := src.images[0], src.images[1]
	result := &domain.DerivativeResult{
		Width: src.width, Height: src.height,
		ThumbWidth: thumb.Rect.Dx(), ThumbHeight: thumb.Rect.Dy(),
		PreviewWidth: preview.Rect.Dx(), PreviewHeight: preview.Rect.Dy(),
	}
	for _, img := range src.images {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := overlay(img, opts.VisibleWatermark); err != nil {
			return nil, err
		}
	}
	result.ThumbHash = thumbHash(thumb)
	result.ThumbWebP, err = save(thumb, src.icc, "webp", positive(opts.ThumbQuality, 78))
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result.PreviewWebP, err = save(preview, src.icc, "webp", positive(opts.PreviewQuality, 84))
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (p *Processor) RenderShareImage(ctx context.Context, data []byte, opts domain.ShareRenderOptions) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	format := strings.ToLower(opts.OutputFormat)
	switch format {
	case "":
		format = "webp"
	case "jpg":
		format = "jpeg"
	case "webp", "jpeg":
	default:
		return nil, "", errors.New("share format must be WebP or JPEG")
	}
	src, err := readPhoto(data, positive(opts.MaxEdge, 2048))
	if err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	img := src.images[0]
	quality := positive(opts.Quality, 85)
	if opts.BlindShareCode != "" {
		quality = positive(opts.Quality, 90)
		engine := p.Watermarker
		if engine == nil {
			engine = watermark.New()
		}
		marked, _, err := engine.Embed(img, opts.BlindShareCode)
		if err != nil {
			return nil, "", err
		}
		draw.Draw(img, img.Bounds(), marked, marked.Bounds().Min, draw.Src)
	}
	if err := overlay(img, opts.VisibleWatermark); err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	out, err := save(img, src.icc, format, quality)
	if err != nil {
		return nil, "", err
	}
	return out, "image/" + format, nil
}

// ApplyVisibleWatermark returns a lossless PNG at the oriented source size.
func (p *Processor) ApplyVisibleWatermark(ctx context.Context, data []byte, opts domain.VisibleWatermarkOptions) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src, err := readPhoto(data, 0)
	if err != nil {
		return nil, err
	}
	if err := overlay(src.images[0], &opts); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return save(src.images[0], src.icc, "png", 0)
}
