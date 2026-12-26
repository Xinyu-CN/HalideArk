package mediapipe

import (
	"encoding/base64"
	"image"
	"math"

	"golang.org/x/image/draw"
)

// ThumbHash uses Evan Wallace's LPQA encoding and triangular DCT layout.
// https://evanw.github.io/thumbhash/
func thumbHash(img *image.NRGBA) string {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if longest := max(w, h); longest > 100 {
		w, h = max(1, (w*100+longest/2)/longest), max(1, (h*100+longest/2)/longest)
		small := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	var avg [3]float64
	var weight float64
	for i := 0; i < len(img.Pix); i += 4 {
		a := float64(img.Pix[i+3]) / 255
		weight += a
		for c := range avg {
			avg[c] += a / 255 * float64(img.Pix[i+c])
		}
	}
	if weight != 0 {
		for c := range avg {
			avg[c] /= weight
		}
	}
	transparent := weight < float64(w*h)
	limit := 7
	if transparent {
		limit = 5
	}
	dim := func(n int) int {
		return max(1, int(math.Round(float64(n*limit)/float64(max(w, h)))))
	}
	lx, ly := dim(w), dim(h)
	channels := make([][4]float64, w*h)
	for i := range channels {
		a := float64(img.Pix[i*4+3]) / 255
		composite := func(c int) float64 { return (1-a)*avg[c] + a/255*float64(img.Pix[i*4+c]) }
		r, g, b := composite(0), composite(1), composite(2)
		channels[i] = [4]float64{(r + g + b) / 3, (r+g)/2 - b, r - g, a}
	}
	var ac []byte
	encode := func(c, nx, ny int) (dc, scale float64) {
		var terms []float64
		var fx [100]float64
		for cy := range ny {
			for cx := 0; cx*ny < nx*(ny-cy); cx++ {
				for x := range w {
					fx[x] = math.Cos(math.Pi / float64(w) * float64(cx) * (float64(x) + .5))
				}
				var f float64
				for y := range h {
					fy := math.Cos(math.Pi / float64(h) * float64(cy) * (float64(y) + .5))
					for x := range w {
						f += channels[y*w+x][c] * fx[x] * fy
					}
				}
				f /= float64(w * h)
				if cx == 0 && cy == 0 {
					dc = f
				} else {
					terms = append(terms, f)
					scale = max(scale, math.Abs(f))
				}
			}
		}
		for _, v := range terms {
			if scale != 0 {
				v = .5 + .5/scale*v
			}
			ac = append(ac, byte(math.Round(15*v)))
		}
		return dc, scale
	}
	l, ls := encode(0, max(3, lx), max(3, ly))
	p, ps := encode(1, 3, 3)
	q, qs := encode(2, 3, 3)
	round := func(v float64) int { return int(math.Round(v)) }
	header := round(63*l) | round(31.5+31.5*p)<<6 | round(31.5+31.5*q)<<12 | round(31*ls)<<18
	chroma := min(lx, ly) | round(63*ps)<<3 | round(63*qs)<<9
	if w > h {
		chroma |= 1 << 15
	}
	if transparent {
		header |= 1 << 23
	}
	out := []byte{byte(header), byte(header >> 8), byte(header >> 16), byte(chroma), byte(chroma >> 8)}
	if transparent {
		a, as := encode(3, 5, 5)
		out = append(out, byte(round(15*a)|round(15*as)<<4))
	}
	for i, v := range ac {
		if i%2 == 0 {
			out = append(out, v)
		} else {
			out[len(out)-1] |= v << 4
		}
	}
	return base64.StdEncoding.EncodeToString(out)
}
