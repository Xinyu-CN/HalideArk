package mediapipe

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"luminavault/backend/internal/domain"
)

func TestThumbHashVectors(t *testing.T) {
	// Independently calculated JavaScript reference vectors for the same
	// row-major RGBA samples, including alpha and both orientation flags.
	for _, tc := range []struct {
		width, height int
		alpha         bool
		want          string
	}{
		{17, 11, false, "3wcGFYSEiHhxiHcWiJoFpj1wifZ3"},
		{11, 17, true, "3weCCwIYhICM11YfAaXwpneKaIDoeIU="},
		{13, 13, false, "3wcGFwRnS3SAl3dWZmeGaWZ2hgaGaX8H"},
	} {
		img := image.NewNRGBA(image.Rect(0, 0, tc.width, tc.height))
		for i := range tc.width * tc.height {
			a := byte(255)
			if tc.alpha {
				a = byte(i*11 + 67)
			}
			img.SetNRGBA(i%tc.width, i/tc.width, color.NRGBA{R: byte(i*27 + 2), G: byte(i*171 + 7), B: byte(i*13 + 51), A: a})
		}
		if got := thumbHash(img); got != tc.want {
			t.Errorf("ThumbHash %dx%d: got %q, want %q", tc.width, tc.height, got, tc.want)
		}
	}
}

func TestEmbeddedPreview(t *testing.T) {
	small := asJPEG(t, testImage(80, 60))
	large := asJPEG(t, testImage(420, 280))
	// IFD0 -> SubIFD -> JPEGInterchangeFormat and length.
	raw := make([]byte, 56)
	copy(raw, "II*\x00\x08")
	le := binary.LittleEndian
	le.PutUint16(raw[8:], 1)
	le.PutUint16(raw[26:], 2)
	field := func(i int, tag uint16, v int) {
		le.PutUint16(raw[i:], tag)
		le.PutUint16(raw[i+2:], 4)
		le.PutUint32(raw[i+4:], 1)
		le.PutUint32(raw[i+8:], uint32(v))
	}
	field(10, 0x14a, 26)
	field(28, 0x201, len(raw)+len(small))
	field(40, 0x202, len(large))
	raw = append(raw, small...)
	raw = append(raw, large...)
	var sub []byte
	tiffPreviews(raw, func(p []byte) { sub = p })
	if !bytes.Equal(sub, large) || !bytes.Equal(embeddedJPEG(raw), large) {
		t.Fatal("largest embedded JPEG not selected")
	}
	field(10, 0x14a, 8)
	if !bytes.Equal(embeddedJPEG(raw), large) {
		t.Fatal("cyclic directory prevented JPEG fallback")
	}
	unknown := append([]byte("RAW-camera-header"), raw[56:]...)
	metadata, err := New().InspectPhoto(context.Background(), unknown, "take.DNG")
	if err != nil || metadata.MimeType != "image/x-adobe-dng" || metadata.Width != 420 || metadata.Height != 280 {
		t.Fatalf("RAW inspection %+v, %v", metadata, err)
	}
	d, err := New().GenerateDerivatives(context.Background(), unknown, domain.DerivativeOptions{})
	if err != nil || d.ThumbWidth != 420 || d.ThumbHeight != 280 || d.PreviewWidth != 420 || d.PreviewHeight != 280 {
		t.Fatalf("RAW processing failed or upscaled the preview: %v", err)
	}
}

func TestXMPAndLogo(t *testing.T) {
	src := asJPEG(t, testImage(512, 320))
	xmp := []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta apple:ContentIdentifier=\"" + liveUUID + "\"/>")
	data := append(append([]byte{0xff, 0xd8}, segment(0xe1, xmp)...), src[2:]...)
	ctx, p := context.Background(), New()
	m, err := p.InspectPhoto(ctx, data, "IMG_1532.JPG")
	if err != nil || m.LiveContentID == nil || *m.LiveContentID != liveUUID {
		t.Fatalf("XMP content identifier missing: %+v, %v", m, err)
	}
	logo := image.NewNRGBA(image.Rect(0, 0, 60, 30))
	draw.Draw(logo, logo.Bounds(), image.White, image.Point{}, draw.Src)
	out, err := p.ApplyVisibleWatermark(ctx, data, domain.VisibleWatermarkOptions{LogoPNG: asPNG(t, logo), Opacity: 1, SizeRatio: .1, Corner: "top-left"})
	if err != nil {
		t.Fatal(err)
	}
	im, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "webp" {
		t.Fatalf("expected webp visible watermark (%s): %v", format, err)
	}
	r, g, b, _ := im.At(30, 30).RGBA()
	if r < 60000 || g < 60000 || b < 60000 || bytes.Contains(out, []byte(liveUUID)) {
		t.Fatalf("logo or metadata removal failed: rgb=(%d,%d,%d)", r, g, b)
	}
}

func TestInvalidInputs(t *testing.T) {
	p, ctx := New(), context.Background()
	if _, err := p.InspectPhoto(ctx, []byte("not an image"), "bad.jpg"); err == nil {
		t.Fatal("accepted invalid photo")
	}
	if _, _, err := p.RenderShareImage(ctx, asPNG(t, testImage(200, 300)), domain.ShareRenderOptions{BlindShareCode: "ABC"}); err == nil {
		t.Fatal("returned an unprotected share for an undersized image")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.GenerateDerivatives(cancelled, nil, domain.DerivativeOptions{}); err != context.Canceled {
		t.Fatal("ignored context cancellation")
	}
}

func TestHEIFAndAVIF(t *testing.T) {
	encoder, err := exec.LookPath("heif-enc")
	if err != nil {
		t.Skip("heif-enc is unavailable for fixture generation")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "input.png")
	if err := os.WriteFile(input, asPNG(t, testImage(320, 240)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"heic", "avif"} {
		t.Run(format, func(t *testing.T) {
			output := filepath.Join(dir, "photo."+format)
			if log, err := exec.Command(encoder, "-q", "75", "-o", output, input).CombinedOutput(); err != nil {
				t.Fatalf("creating %s: %v: %s", format, err, log)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			p, ctx := New(), context.Background()
			meta, err := p.InspectPhoto(ctx, data, output)
			if err != nil || meta.Width != 320 || meta.Height != 240 || meta.MimeType != "image/"+format {
				t.Fatalf("incorrect metadata %+v, %v", meta, err)
			}
			d, err := p.GenerateDerivatives(ctx, data, domain.DerivativeOptions{ThumbMaxEdge: 160})
			if err != nil || d.ThumbWidth != 160 || d.ThumbHeight != 120 || d.PreviewWidth != 320 || d.PreviewHeight != 240 {
				t.Fatalf("failed %s derivative sizing: %v", format, err)
			}
		})
	}
}
