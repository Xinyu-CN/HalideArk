package mediapipe

import (
	"bytes"
	"encoding/binary"
	"image/jpeg"
)

// TIFF-based RAW formats store JPEG preview offsets relative to the TIFF
// header. Follow both the IFD chain and SubIFDs, bounding malformed cycles.
func tiffOrder(data []byte) binary.ByteOrder {
	if len(data) >= 8 {
		switch string(data[:4]) {
		case "II*\x00":
			return binary.LittleEndian
		case "MM\x00*":
			return binary.BigEndian
		}
	}
	return nil
}

func tiffPreviews(data []byte, visit func([]byte)) {
	order := tiffOrder(data)
	if order == nil {
		return
	}
	queue := []int{int(order.Uint32(data[4:]))}
	seen := make(map[int]bool)
	for len(queue) > 0 && len(seen) < 128 {
		off := queue[0]
		queue = queue[1:]
		if off == 0 || seen[off] || off+2 > len(data) {
			continue
		}
		seen[off] = true
		count := int(order.Uint16(data[off:]))
		end := off + 2 + count*12
		if end+4 > len(data) {
			continue
		}
		queue = append(queue, int(order.Uint32(data[end:])))
		var start, length int
		for i := off + 2; i < end; i += 12 {
			tag := order.Uint16(data[i:])
			n := int(order.Uint32(data[i+4:]))
			v := int(order.Uint32(data[i+8:]))
			switch tag {
			case 0x0201:
				start = v
			case 0x0202:
				length = v
			case 0x014a:
				if len(queue)+n > 128 {
					continue
				}
				if n == 1 {
					queue = append(queue, v)
				} else if v+4*n <= len(data) {
					for j := range n {
						queue = append(queue, int(order.Uint32(data[v+4*j:])))
					}
				}
			}
		}
		if length > 0 && start+length <= len(data) {
			visit(data[start : start+length])
		}
	}
}

// Skip APP segments (which may contain their own JPEG thumbnails) before
// looking for the end marker in the entropy-coded data.
func jpegLength(data []byte) int {
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return 0
	}
	for i := 2; i+4 <= len(data) && data[i] == 0xff; {
		marker := data[i+1]
		if marker == 0xff {
			i++
			continue
		}
		n := int(binary.BigEndian.Uint16(data[i+2:]))
		if n < 2 || i+2+n > len(data) {
			return 0
		}
		i += 2 + n
		if marker == 0xda {
			if end := bytes.Index(data[i:], []byte{0xff, 0xd9}); end >= 0 {
				return i + end + 2
			}
			break
		}
	}
	return 0
}

func embeddedJPEG(data []byte) []byte {
	var best []byte
	area := 0
	consider := func(p []byte) {
		if n := jpegLength(p); n != 0 {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(p[:n]))
			if err == nil && cfg.Width*cfg.Height > area {
				best, area = p[:n], cfg.Width*cfg.Height
			}
		}
	}
	tiffPreviews(data, consider)
	for len(data) > 3 {
		i := bytes.Index(data, []byte{0xff, 0xd8, 0xff})
		if i < 0 {
			break
		}
		data = data[i:]
		n := jpegLength(data)
		if n > 0 {
			consider(data[:n])
		}
		data = data[max(3, n):]
	}
	return best
}
