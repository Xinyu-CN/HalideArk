package watermark

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

const (
	iccMarker  = "ICC_PROFILE\x00"
	jpegPart   = 65535 - 2 - len(iccMarker) - 2
	maxProfile = 255 * jpegPart
)

// Go's image decoders discard container metadata. Carry only the color
// profile across EmbedBytes, including when converting between formats.
func readProfile(data []byte, format string) ([]byte, error) {
	invalid := errors.New("invalid embedded ICC profile")
	switch format {
	case "jpeg":
		var parts [][]byte
		for b := data[2:]; len(b) >= 4 && b[0] == 0xff && b[1] != 0xda; {
			if b[1] == 0xff {
				b = b[1:]
				continue
			}
			n := int(binary.BigEndian.Uint16(b[2:])) + 2
			if n < 4 || n > len(b) {
				break
			}
			p := b[4:n]
			if b[1] == 0xe2 && bytes.HasPrefix(p, []byte(iccMarker)) {
				if len(p) < 14 {
					return nil, invalid
				}
				i, count := int(p[12])-1, int(p[13])
				if parts == nil {
					parts = make([][]byte, count)
				}
				if i < 0 || i >= count || count != len(parts) || parts[i] != nil {
					return nil, invalid
				}
				parts[i] = p[14:]
			}
			b = b[n:]
		}
		for _, p := range parts {
			if p == nil {
				return nil, invalid
			}
		}
		return bytes.Join(parts, nil), nil
	case "png":
		for b := data[8:]; len(b) >= 12; {
			n := int(binary.BigEndian.Uint32(b))
			if n+12 > len(b) || string(b[4:8]) == "IDAT" {
				break
			}
			if string(b[4:8]) == "iCCP" {
				p := b[8 : 8+n]
				i := bytes.IndexByte(p, 0)
				if i < 1 || i+2 >= len(p) || p[i+1] != 0 {
					return nil, invalid
				}
				z, err := zlib.NewReader(bytes.NewReader(p[i+2:]))
				if err != nil {
					return nil, invalid
				}
				defer z.Close()
				return io.ReadAll(io.LimitReader(z, int64(maxProfile+1)))
			}
			b = b[n+12:]
		}
	case "webp":
		for b := data[12:]; len(b) >= 8; {
			n := int(binary.LittleEndian.Uint32(b[4:]))
			if 8+n+n%2 > len(b) {
				break
			}
			if string(b[:4]) == "ICCP" {
				return b[8 : 8+n], nil
			}
			b = b[8+n+n%2:]
		}
	}
	return nil, nil
}

func attachProfile(encoded, profile []byte, pngOutput bool) ([]byte, error) {
	if len(profile) == 0 {
		return encoded, nil
	}
	if len(profile) > maxProfile {
		return nil, errors.New("ICC profile is too large")
	}
	offset := 2
	var header []byte
	if pngOutput {
		offset = 33 // after signature and IHDR
		var buf bytes.Buffer
		buf.WriteString("iCCPICC\x00\x00")
		z := zlib.NewWriter(&buf)
		if _, err := z.Write(profile); err != nil {
			return nil, err
		}
		if err := z.Close(); err != nil {
			return nil, err
		}
		header = binary.BigEndian.AppendUint32(header, uint32(buf.Len()-4))
		header = append(header, buf.Bytes()...)
		header = binary.BigEndian.AppendUint32(header, crc32.ChecksumIEEE(buf.Bytes()))
	} else {
		count := (len(profile) + jpegPart - 1) / jpegPart
		for i := 1; i <= count; i++ {
			n := min(jpegPart, len(profile))
			header = append(header, 0xff, 0xe2)
			header = binary.BigEndian.AppendUint16(header, uint16(n+16))
			header = append(header, iccMarker...)
			header = append(header, byte(i), byte(count))
			header = append(header, profile[:n]...)
			profile = profile[n:]
		}
	}
	out := make([]byte, 0, len(encoded)+len(header))
	out = append(out, encoded[:offset]...)
	out = append(out, header...)
	return append(out, encoded[offset:]...), nil
}
