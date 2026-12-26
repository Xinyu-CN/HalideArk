package mediapipe

import (
	"encoding/binary"
	"errors"
)

// Even for a fresh pixel image, some libvips versions synthesize an EXIF
// directory on save when retaining ICC. Remove these container records
// without re-encoding the image or touching its profile or pixel payload.
func cleanHeaders(data []byte, format string) ([]byte, error) {
	invalid := errors.New("invalid encoded image header")
	switch format {
	case "jpeg":
		if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
			return nil, invalid
		}
		out := data[:2]
		for rest := data[2:]; len(rest) >= 4 && rest[0] == 0xff; {
			tag := rest[1]
			if tag == 0xda {
				return append(out, rest...), nil
			}
			n := int(binary.BigEndian.Uint16(rest[2:])) + 2
			if n < 4 || n > len(rest) {
				return nil, invalid
			}
			if tag != 0xe1 && tag != 0xed {
				out = append(out, rest[:n]...)
			}
			rest = rest[n:]
		}
		return nil, invalid
	case "webp":
		if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			return nil, invalid
		}
		out := data[:12]
		for rest := data[12:]; len(rest) > 0; {
			if len(rest) < 8 {
				return nil, invalid
			}
			n := int(binary.LittleEndian.Uint32(rest[4:])) + 8
			n += n % 2
			if n > len(rest) {
				return nil, invalid
			}
			switch string(rest[:4]) {
			case "EXIF", "XMP ":
			case "VP8X":
				if n < 18 {
					return nil, invalid
				}
				rest[8] &^= 0x0c // Clear EXIF and XMP flags.
				out = append(out, rest[:n]...)
			default:
				out = append(out, rest[:n]...)
			}
			rest = rest[n:]
		}
		binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
		return out, nil
	case "png":
		if len(data) < 8 {
			return nil, invalid
		}
		out := data[:8]
		for rest := data[8:]; len(rest) > 0; {
			if len(rest) < 12 {
				return nil, invalid
			}
			n := int(binary.BigEndian.Uint32(rest)) + 12
			if n > len(rest) {
				return nil, invalid
			}
			if string(rest[4:8]) != "eXIf" {
				out = append(out, rest[:n]...)
			}
			rest = rest[n:]
		}
		return out, nil
	}
	return nil, invalid
}
