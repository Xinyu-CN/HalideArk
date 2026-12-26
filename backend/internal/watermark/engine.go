// Package watermark embeds a repeated, error-corrected share code in luminance.
package watermark

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"luminavault/backend/internal/domain"
)

const (
	tile  = 256
	block = 16
	bits  = wordBytes * 8
)

type Engine struct{}

func New() *Engine { return &Engine{} }

var _ domain.BlindWatermarker = (*Engine)(nil)

// Each half of the permutation carries the entire word.
var positions = rand.New(rand.NewSource(0x4c56)).Perm(tile)

// Only two DCT coefficients change. Projecting onto their difference
// and adding that same basis back is exactly the sparse forward/inverse
// transform, without forming the other 62 coefficients.
var basis = func() [64]float64 {
	var b [64]float64
	c := func(x, k int) float64 {
		return .5 * math.Cos(math.Pi*float64((2*x+1)*k)/16)
	}
	for y := range 8 {
		for x := range 8 {
			b[8*y+x] = c(x, 1)*c(y, 2) - c(x, 2)*c(y, 1)
		}
	}
	return b
}()

func pixels(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func luminance(img *image.NRGBA) []float64 {
	y := make([]float64, img.Rect.Dx()*img.Rect.Dy())
	for i := range y {
		p := img.Pix[i*4 : i*4+3]
		y[i] = .299*float64(p[0]) + .587*float64(p[1]) + .114*float64(p[2])
	}
	return y
}

// LL for the orthonormal 2D Haar transform is the 2x2 sum divided by two.
func projection(plane []float64, stride int, stats bool) (diff, sigma float64) {
	var sum, sq float64
	for y := range 8 {
		row := plane[2*y*stride:]
		next := row[stride:]
		for x := range 8 {
			v := .5 * (row[2*x] + row[2*x+1] + next[2*x] + next[2*x+1])
			diff += v * basis[y*8+x]
			if stats {
				sum += v
				sq += v * v
			}
		}
	}
	if stats {
		sigma = math.Sqrt(max(0, sq/64-sum*sum/4096))
	}
	return diff, sigma
}

func (e *Engine) Embed(img image.Image, shareCode string) (image.Image, float64, error) {
	if img == nil || img.Bounds().Dx() < tile || img.Bounds().Dy() < tile {
		return nil, 0, errors.New("watermark requires at least 256 pixels on each edge")
	}
	word, err := encode(shareCode)
	if err != nil {
		return nil, 0, err
	}
	out := pixels(img)
	y := luminance(out)
	width, height := out.Rect.Dx(), out.Rect.Dy()
	cols, rows := width/block, height/block
	adjustments := make([]float64, cols*rows)
	// Also carry the periodic pattern through complete blocks in edge tiles.
	for by := range rows {
		for bx := range cols {
			bit := positions[(by%16)*16+bx%16] % bits
			sign := -1.0
			if word[bit/8]&(0x80>>(bit%8)) != 0 {
				sign = 1
			}
			diff, sigma := projection(y[by*block*width+bx*block:], width, true)
			delta := 38 + 20*min(1, sigma/70)
			adjustments[by*cols+bx] = sign * .5 * max(0, delta-sign*diff)
		}
	}

	limit := distortionLimit(adjustments)
	var squaredError float64
	for i, adj := range adjustments {
		if adj == 0 {
			continue
		}
		adj = min(limit, max(-limit, adj))
		start := ((i/cols)*width + i%cols) * block
		// Inverse Haar distributes the LL difference equally to all four
		// samples. Adding only dY to RGB leaves chroma and alpha untouched.
		for j, b := range basis {
			dy := int(math.Round(.5 * adj * b))
			k := start + (j/8*width+j%8)*2
			for _, offset := range [4]int{0, 1, width, width + 1} {
				p := out.Pix[4*(k+offset):][:3]
				for c, v := range p {
					d := min(255-int(v), max(-int(v), dy))
					p[c] = byte(int(v) + d)
					squaredError += float64(d * d)
				}
			}
		}
	}
	psnr := 10 * math.Log10(255*255*3*float64(width*height)/squaredError)
	return out, psnr, nil
}

// Parseval: changing two coefficients by +/-a contributes 2*a*a to
// squared error over 256 pixels. Budget 2.65 RMS plus <= 0.5 rounding.
// Limit only outliers on images with unusually strong diagonal edges.
func distortionLimit(adj []float64) float64 {
	budget := 2.65 * 2.65 * 128 * float64(len(adj))
	lo, hi := 0.0, 0.0
	var energy float64
	for _, a := range adj {
		hi = max(hi, math.Abs(a))
		energy += a * a
	}
	if energy <= budget {
		return hi
	}
	for range 16 {
		mid := (lo + hi) / 2
		energy = 0
		for _, a := range adj {
			energy += min(a*a, mid*mid)
		}
		if energy <= budget {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

func (e *Engine) EmbedBytes(data []byte, shareCode, format string, quality int) ([]byte, float64, error) {
	src, inputFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	profile, err := readProfile(data, inputFormat)
	if err != nil {
		return nil, 0, err
	}
	dst, psnr, err := e.Embed(src, shareCode)
	if err != nil {
		return nil, 0, err
	}
	var buf bytes.Buffer
	switch strings.ToLower(format) {
	case "jpeg", "jpg", "":
		if quality == 0 {
			quality = 90
		}
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality})
	case "png":
		err = png.Encode(&buf, dst)
	default:
		return nil, 0, errors.New("watermark encoding supports JPEG and PNG only")
	}
	if err != nil {
		return nil, 0, err
	}
	out, err := attachProfile(buf.Bytes(), profile, strings.EqualFold(format, "png"))
	return out, psnr, err
}

func (e *Engine) ExtractBytes(data []byte) (*domain.WatermarkExtractResult, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return e.Extract(src)
}
