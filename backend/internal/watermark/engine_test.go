package watermark

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"testing"
	"time"

	"golang.org/x/image/draw"

	"luminavault/backend/internal/domain"
)

func TestPayload(t *testing.T) {
	if checksum([]byte("123456789")) != 0x29b1 {
		t.Fatal("invalid CRC-16 check value")
	}
	for raw, want := range map[string]string{" sh-9f2c ": "SH-9F2C", "0": "SH-0", "000001": "SH-000001", "zzzzzz": "SH-ZZZZZZ"} {
		w, err := encode(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got, n := decode(w); got != want || n != 0 {
			t.Fatalf("%q decoded to %q with %d corrections", raw, got, n)
		}
	}
	for _, bad := range []string{"", "SH-", "12.3", "1234567", "SH-中文"} {
		if _, err := encode(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// Recompute parity so these failures are caught by the payload checks.
	for _, index := range []int{0, 5} {
		w, _ := encode("9F2C")
		w[index] ^= 1
		if index == 0 {
			w[5], w[6] = byte(checksum(w[:5])>>8), byte(checksum(w[:5]))
		}
		if err := codec.Encode(w.shards()); err != nil {
			t.Fatal(err)
		}
		if got, _ := decode(w); got != "" {
			t.Fatalf("accepted invalid payload %q", got)
		}
	}
}

func TestUnknownSymbolErrors(t *testing.T) {
	rng := rand.New(rand.NewSource(43))
	original, _ := encode("SH-0A1BC2")
	var visit func(codeword, int, int)
	visit = func(w codeword, first, n int) {
		got, count := decode(w)
		if got != "SH-0A1BC2" || count != n {
			t.Fatalf("word %x decoded as %q after %d of %d corrections", w, got, count, n)
		}
		if n == 4 {
			return
		}
		for i := first; i < wordBytes; i++ {
			broken := w
			broken[i] ^= byte(1 + rng.Intn(255))
			visit(broken, i+1, n+1)
		}
	}
	visit(original, 0, 0)
	for i := range 5 {
		original[i] ^= 0x7e
	}
	if got, _ := decode(original); got != "" {
		t.Fatalf("unexpected five-error result %q", got)
	}
}

// Smooth sky, angular ridgelines, high-frequency foliage, rippled water
// and hard-edged buildings exercise very different local contrast levels.
func landscape(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(71))
	for x := range w {
		u := float64(x) / float64(w)
		ridge := .43 + .09*math.Sin(12*u) + .038*math.Sin(49*u) + .012*math.Sin(159*u)
		for y := range h {
			v := float64(y) / float64(h)
			noise := rng.NormFloat64()
			r, g, b := 84+223*v, 146+146*v, 204+72*v
			switch {
			case v > .73:
				ripple := 14*math.Sin(.5*float64(y)+5*math.Cos(8*u)) + 5*noise
				r, g, b = 63+ripple, 96+ripple, 117+ripple
			case v > .57 && u > .22 && u < .36:
				value := 196.0
				if x%37 < 16 && y%50 < 30 {
					value = 42
				}
				r, g, b = value+12, value, value-9
			case v > ridge:
				leaf := 16*noise + 22*math.Cos(58*u+12*v) + 12*math.Sin(83*v)
				r, g, b = 65+leaf, 98+leaf, 46+leaf
			}
			clamp := func(x float64) byte { return byte(min(255, max(0, x))) }
			img.SetNRGBA(x, y, color.NRGBA{clamp(r), clamp(g), clamp(b), 255})
		}
	}
	return img
}

func measuredPSNR(a, b *image.NRGBA) float64 {
	var sum float64
	for i, v := range a.Pix {
		if i%4 != 3 {
			d := float64(v) - float64(b.Pix[i])
			sum += d * d
		}
	}
	return 10 * math.Log10(255*255*float64(len(a.Pix)/4*3)/sum)
}

func checkJPEG(t *testing.T, src image.Image, quality int, code string) *domain.WatermarkExtractResult {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got, err := New().ExtractBytes(buf.Bytes())
	if err != nil || !got.Found || got.ShareCode != code || got.Confidence <= 0 || got.Confidence > 1 {
		t.Fatalf("JPEG Q%d %s: %+v, %v", quality, code, got, err)
	}
	t.Logf("JPEG Q%d recovered %+v in %v", quality, got, time.Since(start))
	return got
}

func TestPhotographicRoundTrip(t *testing.T) {
	for _, size := range []image.Point{{X: 1280, Y: 960}, {X: 1600, Y: 1200}} {
		src := landscape(size.X, size.Y)
		for _, code := range []string{"SH-9F2C", "SH-0001", "SH-ABCD12", "SH-Z9X8Y7"} {
			dst, psnr, err := New().Embed(src, code)
			if err != nil {
				t.Fatal(err)
			}
			actual := measuredPSNR(src, dst.(*image.NRGBA))
			t.Logf("%v %s PSNR %.2f dB", size, code, actual)
			if actual < 38 || math.Abs(actual-psnr) > 1e-6 {
				t.Fatalf("invalid PSNR %v (reported %v)", actual, psnr)
			}
			checkJPEG(t, dst, 70, code)
		}
	}
}

func TestGeometry(t *testing.T) {
	const w, h = 1280, 960
	const code = "SH-0001"
	img, _, err := New().Embed(landscape(w, h), code)
	if err != nil {
		t.Fatal(err)
	}
	for _, scale := range []float64{.85, 1.15} {
		dst := image.NewRGBA(image.Rect(0, 0, int(w*scale), int(h*scale)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
		checkJPEG(t, dst, 80, code)
	}
	for _, rect := range []image.Rectangle{
		image.Rect(64, 48, w-64, h-48),
		image.Rect(65, 67, w-77, h-49),
		image.Rect(123, 73, w-69, h-71),
		image.Rect(191, 143, w, h),
	} {
		hit := checkJPEG(t, img.(*image.NRGBA).SubImage(rect), 80, code)
		if hit.Method != "resync" || hit.Scale != 1 || (rect.Min.X+hit.OffsetX)%tile != 0 || (rect.Min.Y+hit.OffsetY)%tile != 0 {
			t.Fatalf("incorrect tile origin for crop %v: %+v", rect, hit)
		}
	}
}

func TestUnmarked(t *testing.T) {
	clean := landscape(1280, 960)
	gradient := image.NewGray(image.Rect(0, 0, 800, 600))
	for i := range gradient.Pix {
		gradient.Pix[i] = byte((i%800 + i/800) / 6)
	}
	for _, img := range []image.Image{clean, gradient, image.NewGray(image.Rect(0, 0, 512, 512))} {
		start := time.Now()
		got, err := New().Extract(img)
		if err != nil || got.Found {
			t.Fatalf("unmarked image produced %+v, %v", got, err)
		}
		t.Logf("negative search took %v", time.Since(start))
	}
}

func TestByteFormatsAndMinimumSize(t *testing.T) {
	e := New()
	if _, _, err := e.Embed(landscape(255, 300), "9F2C"); err == nil {
		t.Fatal("accepted undersized image")
	}
	oneTile, _, err := e.Embed(landscape(256, 256), "Z")
	if err != nil {
		t.Fatal(err)
	}
	checkJPEG(t, oneTile, 70, "SH-Z")
	var buf bytes.Buffer
	if err := png.Encode(&buf, landscape(512, 512)); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"png", "jpeg"} {
		out, _, err := e.EmbedBytes(buf.Bytes(), " sh-0z ", format, 85)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := e.ExtractBytes(out); err != nil || !got.Found || got.ShareCode != "SH-0Z" {
			t.Fatalf("%s round trip: %+v, %v", format, got, err)
		}
	}
	if _, _, err := e.EmbedBytes(buf.Bytes(), "ABC", "webp", 75); err == nil {
		t.Fatal("unsupported encoder did not report an error")
	}
}

func TestProfileAcrossFormats(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, landscape(320, 320)); err != nil {
		t.Fatal(err)
	}
	profile := bytes.Repeat([]byte("profile-data"), 6000) // spans two APP2 segments
	in, err := attachProfile(buf.Bytes(), profile, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"jpeg", "png"} {
		out, _, err := New().EmbedBytes(in, "SH-0", format, 92)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := image.Decode(bytes.NewReader(out)); err != nil {
			t.Fatal(err)
		}
		got, err := readProfile(out, format)
		if err != nil || !bytes.Equal(got, profile) {
			t.Fatalf("%s did not preserve the profile: %v", format, err)
		}
		in = out
	}
}
