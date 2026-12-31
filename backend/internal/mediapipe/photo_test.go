package mediapipe

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"os"
	"testing"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/watermark"
)

const liveUUID = "E31C24EF-EF80-41DA-A7C1-CEB5C65D0437"

func testImage(w, h int) *image.NRGBA {
	rng := rand.New(rand.NewSource(4))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := 36 + int(45*math.Sin(float64(x+y)/120)) + rng.Intn(33)
			if y < h/3 {
				v = 14 + y*40/h
			}
			img.SetNRGBA(x, y, color.NRGBA{R: byte(35 + v + x*105/w), G: byte(68 + v + y*60/h), B: byte(141 + v), A: 255})
		}
	}
	return img
}

func asJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 94}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func asPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func segment(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xff, marker, byte(n >> 8), byte(n)}, payload...)
}

// An RGB matrix profile with D50 white point and shared gamma 2.2 curves.
// Keep this fixture independent of system color profiles and libpng defaults.
func syntheticICC() []byte {
	be := binary.BigEndian
	p := make([]byte, 132+9*12)
	p[8], p[9] = 2, 0x10
	copy(p[12:], "mntrRGB XYZ ")
	copy(p[24:], []byte{7, 232, 0, 1, 0, 1})
	copy(p[36:], "acsp")
	d50 := []byte{0, 0, 0xf6, 0xd6, 0, 1, 0, 0, 0, 0, 0xd3, 0x2d}
	copy(p[68:], d50)
	be.PutUint32(p[128:], 9)
	index := 132
	add := func(name string, data []byte) {
		copy(p[index:], name)
		be.PutUint32(p[index+4:], uint32(len(p)))
		be.PutUint32(p[index+8:], uint32(len(data)))
		index += 12
		p = append(p, data...)
		for len(p)%4 != 0 {
			p = append(p, 0)
		}
	}
	desc := make([]byte, 108)
	copy(desc, "desc")
	be.PutUint32(desc[8:], 9)
	copy(desc[12:], "Test RGB")
	add("desc", desc)
	add("cprt", []byte("text\x00\x00\x00\x00Test fixture\x00"))
	add("wtpt", append([]byte("XYZ \x00\x00\x00\x00"), d50...))
	for i, row := range [][3]uint32{{28579, 14582, 913}, {25236, 46981, 6364}, {9377, 3973, 46804}} {
		xyz := []byte("XYZ \x00\x00\x00\x00")
		for _, c := range row {
			xyz = be.AppendUint32(xyz, c)
		}
		add(string("rgb"[i])+"XYZ", xyz)
		add(string("rgb"[i])+"TRC", []byte("curv\x00\x00\x00\x00\x00\x00\x00\x01\x02\x33"))
	}
	be.PutUint32(p, uint32(len(p)))
	return p
}

// Construct a JPEG with actual TIFF GPS and Exif subdirectories, Apple
// MakerNote, orientation 6, XMP, body/lens serials and an APP2 ICC profile.
func taggedJPEG(t *testing.T, icc []byte) []byte {
	t.Helper()
	le, be := binary.LittleEndian, binary.BigEndian
	maker := make([]byte, 32)
	copy(maker, "Apple iOS\x00\x00\x01MM")
	be.PutUint16(maker[14:], 1)
	be.PutUint16(maker[16:], 0x11)
	be.PutUint16(maker[18:], 2)
	be.PutUint32(maker[20:], 37)
	be.PutUint32(maker[24:], 32)
	maker = append(maker, liveUUID+"\x00"...)
	const exifOff = 8 + 2 + 5*12 + 4
	const gpsOff = exifOff + 2 + 9*12 + 4
	raw := make([]byte, gpsOff+2+4*12+4)
	copy(raw, "II*\x00\x08")
	le.PutUint16(raw[8:], 5)
	le.PutUint16(raw[exifOff:], 9)
	le.PutUint16(raw[gpsOff:], 4)
	field := func(dir, index int, id, kind uint16, count uint32, value []byte) {
		pos := dir + 2 + 12*index
		le.PutUint16(raw[pos:], id)
		le.PutUint16(raw[pos+2:], kind)
		le.PutUint32(raw[pos+4:], count)
		if len(value) <= 4 {
			copy(raw[pos+8:], value)
		} else {
			le.PutUint32(raw[pos+8:], uint32(len(raw)))
			raw = append(raw, value...)
		}
	}
	str := func(dir, i int, id uint16, v string) {
		field(dir, i, id, 2, uint32(len(v)+1), []byte(v+"\x00"))
	}
	nums := func(v ...uint32) []byte {
		var data []byte
		for _, n := range v {
			data = le.AppendUint32(data, n)
		}
		return data
	}
	str(8, 0, 0x10f, "Apple")
	str(8, 1, 0x110, "Test Camera")
	field(8, 2, 0x112, 3, 1, []byte{6, 0})
	field(8, 3, 0x8769, 4, 1, nums(exifOff))
	field(8, 4, 0x8825, 4, 1, nums(gpsOff))
	field(exifOff, 0, 0x829a, 5, 1, nums(1, 125))
	field(exifOff, 1, 0x829d, 5, 1, nums(28, 10))
	field(exifOff, 2, 0x8827, 3, 1, []byte{200, 0})
	str(exifOff, 3, 0x9003, "2025:03:02 12:34:56")
	field(exifOff, 4, 0x920a, 5, 1, nums(50, 1))
	field(exifOff, 5, 0x927c, 7, uint32(len(maker)), maker)
	str(exifOff, 6, 0xa431, "BodySerialNumber-123456")
	str(exifOff, 7, 0xa434, "Test Lens")
	str(exifOff, 8, 0xa435, "LensSerialNumber-67890")
	str(gpsOff, 0, 1, "N")
	field(gpsOff, 1, 2, 5, 3, nums(31, 1, 30, 1, 0, 1))
	str(gpsOff, 2, 3, "W")
	field(gpsOff, 3, 4, 5, 3, nums(120, 1, 15, 1, 0, 1))
	src := asJPEG(t, testImage(900, 600))
	out := append([]byte{0xff, 0xd8}, segment(0xe1, append([]byte("Exif\x00\x00"), raw...))...)
	out = append(out, segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta GPSLatitude=\"31.5\"/>"))...)
	out = append(out, segment(0xe2, append([]byte("ICC_PROFILE\x00\x01\x01"), icc...))...)
	return append(out, src[2:]...)
}

func verifyPrivacy(t *testing.T, b, icc []byte, format string, w, h int) {
	t.Helper()
	for _, marker := range []string{"Exif\x00\x00", "EXIF", "GPS", "SerialNumber", "XMP ", liveUUID, "Test Camera", "Test Lens"} {
		if bytes.Contains(b, []byte(marker)) {
			t.Errorf("%s retains %q at byte %d", format, marker, bytes.Index(b, []byte(marker)))
		}
	}
	key := "ICCP"
	if format == "jpeg" {
		key = "ICC_PROFILE\x00"
	}
	if !bytes.Contains(b, []byte(key)) || !bytes.Contains(b, icc) {
		t.Errorf("%s dropped or changed the profile", format)
	}
	cfg, got, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || got != format || cfg.Width != w || cfg.Height != h {
		t.Fatalf("expected %s %dx%d, got %s %dx%d: %v", format, w, h, got, cfg.Width, cfg.Height, err)
	}
}

func TestInspectAndSanitize(t *testing.T) {
	t.Run("synthetic", func(t *testing.T) { checkSanitization(t, syntheticICC()) })
	if p, err := os.ReadFile("/System/Library/ColorSync/Profiles/Display P3.icc"); err == nil {
		t.Run("DisplayP3", func(t *testing.T) { checkSanitization(t, p) })
	}
}

func checkSanitization(t *testing.T, icc []byte) {
	data := taggedJPEG(t, icc)
	p, ctx := New(), context.Background()
	m, err := p.InspectPhoto(ctx, data, "camera.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if m.Width != 600 || m.Height != 900 || m.MimeType != "image/jpeg" || m.CapturedAt == nil || m.CapturedAt.Format("2006-01-02 15:04:05") != "2025-03-02 12:34:56" ||
		m.CameraMake == nil || *m.CameraMake != "Apple" || m.CameraModel == nil || *m.CameraModel != "Test Camera" || m.LensModel == nil || *m.LensModel != "Test Lens" ||
		m.FocalLengthMM == nil || *m.FocalLengthMM != 50 || m.Aperture == nil || *m.Aperture != 2.8 || m.ShutterSpeed == nil || *m.ShutterSpeed != "1/125" ||
		m.ShutterSeconds == nil || *m.ShutterSeconds != .008 || m.ISO == nil || *m.ISO != 200 || m.GPSLat == nil || *m.GPSLat != 31.5 || m.GPSLon == nil || *m.GPSLon != -120.25 ||
		m.LiveContentID == nil || *m.LiveContentID != liveUUID || len(m.ExifRaw) == 0 {
		t.Errorf("incorrect photo metadata %+v", m)
	}
	wm := &domain.VisibleWatermarkOptions{Text: "LuminaVault"}
	visible, err := p.ApplyVisibleWatermark(ctx, data, *wm)
	if err != nil {
		t.Fatal(err)
	}
	verifyPrivacy(t, visible, icc, "webp", 600, 900)
	result, err := p.GenerateDerivatives(ctx, data, domain.DerivativeOptions{VisibleWatermark: wm})
	if err != nil {
		t.Fatal(err)
	}
	if result.Width != 600 || result.Height != 900 || result.ThumbWidth != 400 || result.ThumbHeight != 600 || result.PreviewWidth != 600 || result.PreviewHeight != 900 || result.ThumbHash == "" {
		t.Fatal("incorrect derivative sizes or ThumbHash")
	}
	verifyPrivacy(t, result.ThumbWebP, icc, "webp", 400, 600)
	verifyPrivacy(t, result.PreviewWebP, icc, "webp", 600, 900)
	for _, format := range []string{"jpeg", "webp"} {
		out, mime, err := p.RenderShareImage(ctx, data, domain.ShareRenderOptions{MaxEdge: 768, OutputFormat: format, BlindShareCode: "SH-9F2C", VisibleWatermark: wm})
		if err != nil || mime != "image/"+format {
			t.Fatalf("render %s: %s, %v", format, mime, err)
		}
		verifyPrivacy(t, out, icc, format, 512, 768)
		if found, err := watermark.New().ExtractBytes(out); err != nil || !found.Found || found.ShareCode != "SH-9F2C" {
			t.Fatalf("share %s lost code: %+v, %v", format, found, err)
		}
	}
}

func TestWebP75(t *testing.T) {
	data := asJPEG(t, testImage(1280, 960))
	p := New()
	for _, code := range []string{"SH-9F2C", "SH-0001", "SH-ABCD12", "SH-Z9X8Y7"} {
		out, mime, err := p.RenderShareImage(context.Background(), data, domain.ShareRenderOptions{Quality: 75, BlindShareCode: code})
		if err != nil || mime != "image/webp" {
			t.Fatalf("render %s: %v", mime, err)
		}
		got, err := watermark.New().ExtractBytes(out)
		if err != nil || !got.Found || got.ShareCode != code {
			t.Fatalf("WebP Q75 %s: %+v, %v", code, got, err)
		}
		t.Logf("WebP Q75 recovered %+v", got)
	}
}

func TestVisibleContrast(t *testing.T) {
	for _, bg := range []uint8{0, 255} {
		src := image.NewNRGBA(image.Rect(0, 0, 800, 480))
		draw.Draw(src, src.Bounds(), image.NewUniform(color.Gray{Y: bg}), image.Point{}, draw.Src)
		data, err := New().ApplyVisibleWatermark(context.Background(), asPNG(t, src), domain.VisibleWatermarkOptions{Text: "Gallery", SizeRatio: .035})
		if err != nil {
			t.Fatal(err)
		}
		img, fmtName, err := image.Decode(bytes.NewReader(data))
		if err != nil || fmtName != "webp" {
			t.Fatalf("decode visible watermark webp (%s): %v", fmtName, err)
		}
		changed := 0
		for y := range 480 {
			for x := range 800 {
				r, _, _, _ := img.At(x, y).RGBA()
				if math.Abs(float64(r>>8)-float64(bg)) > 50 {
					if x < 600 || y < 410 {
						t.Fatal("watermark escaped the corner")
					}
					changed++
				}
			}
		}
		if changed < 100 {
			t.Fatalf("insufficient contrast on background %d", bg)
		}
	}
}

func TestSmoothWebP(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 768))
	for y := range 768 {
		for x := range 1024 {
			v := byte(40 + x/8 + y/16)
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v + 15, B: v + 20, A: 255})
		}
	}
	out, _, err := New().RenderShareImage(context.Background(), asPNG(t, img), domain.ShareRenderOptions{Quality: 75, BlindShareCode: "SH-001"})
	if err != nil {
		t.Fatal(err)
	}
	found, err := watermark.New().ExtractBytes(out)
	if err != nil || !found.Found || found.ShareCode != "SH-001" {
		t.Fatalf("gradient WebP Q75: %+v, %v", found, err)
	}
}

func TestFullResShareRenderPreservesDimensionsAbove2048(t *testing.T) {
	src := testImage(2600, 1800)
	out, mime, err := New().RenderShareImage(context.Background(), asJPEG(t, src), domain.ShareRenderOptions{
		MaxEdge:        0,
		OutputFormat:   "jpeg",
		Quality:        90,
		BlindShareCode: "SH-FULL",
	})
	if err != nil || mime != "image/jpeg" {
		t.Fatalf("full-res render failed: mime=%s err=%v", mime, err)
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || fmtName != "jpeg" || cfg.Width != 2600 || cfg.Height != 1800 {
		t.Fatalf("expected 2600x1800 jpeg, got %dx%d %s (err=%v)", cfg.Width, cfg.Height, fmtName, err)
	}
}
