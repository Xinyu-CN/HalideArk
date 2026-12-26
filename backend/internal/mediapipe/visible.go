package mediapipe

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"luminavault/backend/internal/domain"
)

var sans = sync.OnceValues(func() (*opentype.Font, error) {
	return opentype.Parse(goregular.TTF)
})

func textMask(text string, height, maxWidth int) (*image.Alpha, error) {
	f, err := sans()
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(height), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer face.Close()
	bounds, _ := font.BoundString(face, text)
	w, h := (bounds.Max.X - bounds.Min.X).Ceil(), (bounds.Max.Y - bounds.Min.Y).Ceil()
	if w <= 0 || h <= 0 {
		return nil, errors.New("watermark text is empty")
	}
	if w > maxWidth && height > 1 {
		return textMask(text, max(1, height*maxWidth/w), maxWidth)
	}
	mask := image.NewAlpha(image.Rect(0, 0, min(maxWidth, w), h))
	d := font.Drawer{Dst: mask, Src: image.White, Face: face, Dot: fixed.Point26_6{X: -bounds.Min.X, Y: -bounds.Min.Y}}
	d.DrawString(text)
	return mask, nil
}

func overlay(img *image.NRGBA, opts *domain.VisibleWatermarkOptions) error {
	if opts == nil || (strings.TrimSpace(opts.Text) == "" && len(opts.LogoPNG) == 0) {
		return nil
	}
	ratio, opacity := opts.SizeRatio, opts.Opacity
	if ratio == 0 {
		ratio = .022
	}
	if opacity == 0 {
		opacity = .58
	}
	if !(ratio > 0 && ratio <= 1 && opacity > 0 && opacity <= 1) {
		return errors.New("invalid watermark size or opacity")
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	edge := float64(max(w, h))
	margin := min(int(math.Round(.024*edge)), min(w, h)/4)
	maxWidth := w - 2*margin
	size := min(h-2*margin, max(1, int(math.Round(edge*ratio))))
	var mark image.Image
	if len(opts.LogoPNG) != 0 {
		logo, err := png.Decode(bytes.NewReader(opts.LogoPNG))
		if err != nil {
			return err
		}
		b := logo.Bounds()
		scale := min(float64(size)/float64(b.Dy()), float64(maxWidth)/float64(b.Dx()))
		dst := image.NewNRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(b.Dx())*scale))), max(1, int(math.Round(float64(b.Dy())*scale)))))
		draw.CatmullRom.Scale(dst, dst.Bounds(), logo, b, draw.Src, nil)
		mark = dst
	} else {
		mask, err := textMask(strings.TrimSpace(opts.Text), size, maxWidth)
		if err != nil {
			return err
		}
		mark = mask
	}
	x, y := w-margin-mark.Bounds().Dx(), h-margin-mark.Bounds().Dy()
	switch opts.Corner {
	case "", "bottom-right":
	case "bottom-left":
		x = margin
	case "top-right":
		y = margin
	case "top-left":
		x, y = margin, margin
	default:
		return errors.New("invalid watermark corner")
	}
	rect := mark.Bounds().Add(image.Pt(x, y))
	alpha := byte(math.Round(255 * opacity))
	if len(opts.LogoPNG) > 0 {
		draw.DrawMask(img, rect, mark, image.Point{}, image.NewUniform(color.Alpha{A: alpha}), image.Point{}, draw.Over)
		return nil
	}
	var sum float64
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			sum += .299*float64(c.R) + .587*float64(c.G) + .114*float64(c.B)
		}
	}
	ink := byte(255)
	if sum >= 128*float64(rect.Dx()*rect.Dy()) {
		ink = 0
	}
	paint := func(r image.Rectangle, v, a byte) {
		draw.DrawMask(img, r, image.NewUniform(color.NRGBA{R: v, G: v, B: v, A: a}), image.Point{}, mark, image.Point{}, draw.Over)
	}
	paint(rect.Add(image.Pt(1, 1)), 255-ink, alpha/4)
	paint(rect, ink, alpha)
	return nil
}
