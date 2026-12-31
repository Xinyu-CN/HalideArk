package mediapipe

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rwcarlsen/goexif/exif"
	"github.com/rwcarlsen/goexif/tiff"

	"luminavault/backend/internal/domain"
)

func photoMIME(data []byte, filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".dng":
		return "image/x-adobe-dng"
	case ".nef":
		return "image/x-nikon-nef"
	case ".arw":
		return "image/x-sony-arw"
	case ".cr2", ".cr3":
		return "image/x-canon-" + strings.ToLower(filepath.Ext(filename)[1:])
	case ".raf":
		return "image/x-fuji-raf"
	case ".orf":
		return "image/x-olympus-orf"
	case ".rw2":
		return "image/x-panasonic-rw2"
	case ".raw":
		return "image/x-raw"
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		switch string(data[8:12]) {
		case "avif", "avis":
			return "image/avif"
		case "heic", "heix", "hevc", "hevx":
			return "image/heic"
		case "mif1", "msf1":
			return "image/heif"
		}
	}
	return http.DetectContentType(data)
}

const uuidPattern = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

var (
	uuid   = regexp.MustCompile("(?i)" + uuidPattern)
	liveID = regexp.MustCompile(`(?i)(?:content[._-]?identifier|mediagroupuuid)[\s"':=>\x00{]{1,32}(?:urn:uuid:)?(` + uuidPattern + ")")
)

// The Apple iOS MakerNote IFD starts at byte 14. Tag 0x0011 is the
// content identifier. Other UUIDs can refer to a burst or camera session.
func appleID(note []byte) *string {
	if len(note) < 16 || !bytes.HasPrefix(note, []byte("Apple iOS\x00")) {
		return nil
	}
	var order binary.ByteOrder = binary.BigEndian
	if string(note[12:14]) == "II" {
		order = binary.LittleEndian
	}
	n := int(order.Uint16(note[14:]))
	for i := 16; i+12 <= len(note) && i < 16+12*n; i += 12 {
		if order.Uint16(note[i:]) != 0x11 {
			continue
		}
		size := int(order.Uint32(note[i+4:]))
		off := int(order.Uint32(note[i+8:]))
		if off+size <= len(note) {
			if id := uuid.Find(note[off : off+size]); id != nil {
				v := string(id)
				return &v
			}
		}
	}
	return nil
}

func (p *Processor) InspectPhoto(ctx context.Context, data []byte, filename string) (*domain.PhotoMetadata, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src, err := readPhoto(data)
	if err != nil {
		return nil, err
	}
	meta := &domain.PhotoMetadata{Width: src.width, Height: src.height, MimeType: photoMIME(data, filename), ExifRaw: make(map[string]any)}
	if tiffOrder(data) != nil {
		parseEXIF(meta, data)
	}
	if len(meta.ExifRaw) == 0 && len(src.exif) > 0 {
		parseEXIF(meta, src.exif)
	}
	packets := [][]byte{src.xmp, src.exif}
	const maxRawScan = 2 << 20
	if len(data) <= 2*maxRawScan {
		packets = append(packets, data)
	} else {
		packets = append(packets, data[:maxRawScan], data[len(data)-maxRawScan:])
	}
	for _, packet := range packets {
		if meta.LiveContentID != nil {
			break
		}
		if m := liveID.FindSubmatch(packet); m != nil {
			v := string(m[1])
			meta.LiveContentID = &v
		}
	}
	if meta.LiveContentID != nil {
		meta.ExifRaw["ContentIdentifier"] = *meta.LiveContentID
	}
	return meta, ctx.Err()
}

type rawTags map[string]any

func (m rawTags) Walk(name exif.FieldName, tag *tiff.Tag) error {
	if len(tag.Val) > 65536 {
		return nil
	}
	var value any
	if b, err := tag.MarshalJSON(); err == nil && json.Unmarshal(b, &value) == nil {
		m[string(name)] = value
	}
	return nil
}

func parseEXIF(meta *domain.PhotoMetadata, data []byte) {
	data = bytes.TrimPrefix(data, []byte("Exif\x00\x00"))
	order := tiffOrder(data)
	if order == nil {
		return
	}
	// goexif follows the IFD chain. Validate it first so corrupt cyclic
	// directories cannot keep the decoder busy indefinitely.
	seen := make(map[int]bool)
	for off := int(order.Uint32(data[4:])); off != 0; {
		if off+2 > len(data) || seen[off] || len(seen) >= 128 {
			return
		}
		seen[off] = true
		end := off + 2 + 12*int(order.Uint16(data[off:]))
		if end+4 > len(data) {
			return
		}
		off = int(order.Uint32(data[end:]))
	}
	x, _ := exif.Decode(bytes.NewReader(data))
	if x == nil {
		return
	}
	_ = x.Walk(rawTags(meta.ExifRaw))
	text := func(name exif.FieldName) *string {
		if tag, err := x.Get(name); err == nil {
			if v, err := tag.StringVal(); err == nil && strings.TrimSpace(v) != "" {
				v = strings.TrimSpace(v)
				return &v
			}
		}
		return nil
	}
	rational := func(name exif.FieldName) *float64 {
		if tag, err := x.Get(name); err == nil && tag.Count > 0 {
			if a, b, err := tag.Rat2(0); err == nil && b != 0 {
				v := float64(a) / float64(b)
				return &v
			}
		}
		return nil
	}
	meta.CameraMake, meta.CameraModel, meta.LensModel = text(exif.Make), text(exif.Model), text(exif.LensModel)
	meta.FocalLengthMM = rational(exif.FocalLength)
	meta.Aperture = rational(exif.FNumber)
	if meta.Aperture == nil {
		if av := rational(exif.ApertureValue); av != nil {
			v := math.Exp2(*av / 2)
			meta.Aperture = &v
		}
	}
	meta.ShutterSeconds = rational(exif.ExposureTime)
	if meta.ShutterSeconds == nil {
		if tv := rational(exif.ShutterSpeedValue); tv != nil {
			v := math.Exp2(-*tv)
			meta.ShutterSeconds = &v
		}
	}
	if s := meta.ShutterSeconds; s != nil && *s > 0 {
		label := fmt.Sprintf("%g", *s)
		if *s < 1 && math.Abs(1 / *s - math.Round(1 / *s)) < .01 {
			label = fmt.Sprintf("1/%.0f", 1 / *s)
		}
		meta.ShutterSpeed = &label
	}
	if tag, err := x.Get(exif.ISOSpeedRatings); err == nil && tag.Count > 0 {
		if iso, err := tag.Int(0); err == nil {
			meta.ISO = &iso
		}
	}
	if taken, err := x.DateTime(); err == nil {
		meta.CapturedAt = &taken
	}
	if lat, lon, err := x.LatLong(); err == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 {
		meta.GPSLat, meta.GPSLon = &lat, &lon
	}
	if maker, err := x.Get(exif.MakerNote); err == nil {
		meta.LiveContentID = appleID(maker.Val)
	}
}
