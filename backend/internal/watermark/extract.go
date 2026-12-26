package watermark

import (
	"errors"
	"image"
	"math"

	"luminavault/backend/internal/domain"
)

// Precompute the two locations for each bit at every cyclic tile origin.
// A search phase only needs one grid of projections for all 256 origins.
var shifts = func() [256][bits][2]uint8 {
	var table [256][bits][2]uint8
	for shift := range table {
		for pos, bit := range positions {
			x, y := (pos+shift)&15, (pos/16+shift/16)&15
			table[shift][bit%bits][bit/bits] = uint8(y*16 + x)
		}
	}
	return table
}()

type grid struct {
	votes [256]float64
	count int
}

func measure(plane []float64, stride, w, h int) grid {
	var g grid
	for y := range h / block {
		for x := range w / block {
			diff, _ := projection(plane[block*(y*stride+x):], stride, false)
			// A strong natural edge must not dominate repeated weaker votes.
			g.votes[y%16*16+x%16] += min(40, max(-40, diff))
			g.count++
		}
	}
	return g
}

func (g *grid) read(shift int, method string, scale float64, x, y int) *domain.WatermarkExtractResult {
	var word codeword
	var margin float64
	for i, p := range &shifts[shift] {
		v := g.votes[p[0]] + g.votes[p[1]]
		if v > 0 {
			word[i/8] |= 0x80 >> (i % 8)
		}
		margin += math.Abs(v)
	}
	if margin < float64(g.count) {
		return nil
	}
	code, corrected := decode(word)
	if code == "" {
		return nil
	}
	return &domain.WatermarkExtractResult{
		Found: true, ShareCode: code, CorrectedSymbols: corrected,
		Confidence: margin / (40 * float64(g.count)), Method: method, Scale: scale,
		OffsetX: (x + block*(shift%16)) % tile, OffsetY: (y + block*(shift/16)) % tile,
	}
}

func (g *grid) best() [3]int {
	var scores [3]float64
	var best [3]int
	for i := range shifts {
		var score float64
		for _, p := range &shifts[i] {
			score += math.Abs(g.votes[p[0]] + g.votes[p[1]])
		}
		if score > scores[2] {
			k := 2
			for k > 0 && score > scores[k-1] {
				scores[k], best[k] = scores[k-1], best[k-1]
				k--
			}
			scores[k], best[k] = score, i
		}
	}
	return best
}

func (e *Engine) Extract(img image.Image) (*domain.WatermarkExtractResult, error) {
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("image is empty")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if min(w, h) < 180 {
		return &domain.WatermarkExtractResult{}, nil
	}
	plane := luminance(pixels(img))
	if min(w, h) >= tile {
		g := measure(plane, w, w/tile*tile, h/tile*tile)
		if hit := g.read(0, "aligned", 1, 0, 0); hit != nil {
			return hit, nil
		}
	}

	scales := []float64{1}
	if s := 2048 / float64(max(w, h)); s != 1 && s >= .75 && s <= 1.35 {
		scales = append(scales, s)
	}
	scales = append(scales, 1/.85, 1/1.15, 1.174, 1.179)
	for i := 30; i <= 54; i++ {
		if i != 40 {
			scales = append(scales, float64(i)/40)
		}
	}
	for _, scale := range scales {
		window, rect := centralWindow(plane, w, h, scale)
		// Try multiples of four first, then the remaining even phases.
		// At native scale, include exact odd-pixel crop origins as well.
		for step := 4; step >= 1; step /= 2 {
			if step == 1 && scale != 1 {
				break
			}
			for py := 0; py < block; py += step {
				for px := 0; px < block; px += step {
					if step < 4 && px%(step*2) == 0 && py%(step*2) == 0 {
						continue
					}
					g := measure(window[py*rect.Dx()+px:], rect.Dx(), rect.Dx()-px, rect.Dy()-py)
					for _, shift := range g.best() {
						if hit := g.read(shift, "resync", scale, rect.Min.X+px, rect.Min.Y+py); hit != nil {
							return refineOrigin(window, rect, hit), nil
						}
					}
				}
			}
		}
	}
	return &domain.WatermarkExtractResult{}, nil
}

// A coarse phase can already recover the word several pixels off-center.
// Refine just that origin, without another search over cyclic shifts. The
// reported offsets are the first tile boundary in the rescaled image.
func refineOrigin(window []float64, rect image.Rectangle, hit *domain.WatermarkExtractResult) *domain.WatermarkExtractResult {
	best := hit
	for dy := -3; dy <= 3; dy++ {
		for dx := -3; dx <= 3; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			x, y := (hit.OffsetX-rect.Min.X+dx)&255, (hit.OffsetY-rect.Min.Y+dy)&255
			shift := y/block*16 + x/block
			px, py := x%block, y%block
			g := measure(window[py*rect.Dx()+px:], rect.Dx(), rect.Dx()-px, rect.Dy()-py)
			candidate := g.read(shift, hit.Method, hit.Scale, rect.Min.X+px, rect.Min.Y+py)
			if candidate != nil && candidate.ShareCode == hit.ShareCode && candidate.Confidence > best.Confidence {
				best = candidate
			}
		}
	}
	return best
}

// Bilinear sampling in scaled image coordinates. Only the central window
// is allocated, and rect.Min keeps offsets relative to the full image.
func centralWindow(src []float64, w, h int, scale float64) ([]float64, image.Rectangle) {
	const size = 640
	sw, sh := int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))
	x0, y0 := max(0, (sw-size)/2), max(0, (sh-size)/2)
	rect := image.Rect(0, 0, min(sw, size), min(sh, size)).Add(image.Pt(x0, y0))
	dst := make([]float64, rect.Dx()*rect.Dy())
	coord := func(i, n, m int) (int, float64) {
		v := max(0, (float64(i)+.5)*float64(n)/float64(m)-.5)
		j := min(int(v), n-2)
		return j, min(1, v-float64(j))
	}
	var indices [size]int
	var weights [size]float64
	for x := range rect.Dx() {
		indices[x], weights[x] = coord(x+x0, w, sw)
	}
	for y := range rect.Dy() {
		j, fy := coord(y+y0, h, sh)
		row, next := src[j*w:], src[(j+1)*w:]
		for x := range rect.Dx() {
			i, fx := indices[x], weights[x]
			a := row[i] + fx*(row[i+1]-row[i])
			b := next[i] + fx*(next[i+1]-next[i])
			dst[y*rect.Dx()+x] = a + fy*(b-a)
		}
	}
	return dst, rect
}
