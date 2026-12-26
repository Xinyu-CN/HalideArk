package watermark

import (
	"encoding/binary"
	"errors"
	"strings"

	"github.com/klauspost/reedsolomon"
)

const (
	alphabet  = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	magic     = 0x5a
	dataBytes = 7
	wordBytes = 16
)

type codeword [wordBytes]byte

var codec = func() reedsolomon.Encoder {
	rs, err := reedsolomon.New(dataBytes, wordBytes-dataBytes)
	if err != nil {
		panic(err) // Fixed, valid shard counts.
	}
	return rs
}()

// CRC-16/CCITT-FALSE, including the magic byte.
func checksum(p []byte) uint16 {
	crc := uint16(0xffff)
	for _, b := range p {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func (w *codeword) shards() [][]byte {
	s := make([][]byte, wordBytes)
	for i := range w {
		s[i] = w[i : i+1 : i+1]
	}
	return s
}

func encode(code string) (codeword, error) {
	var w codeword
	code = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(code)), "SH-")
	if len(code) < 1 || len(code) > 6 {
		return w, errors.New("share code must contain 1 to 6 characters")
	}
	var n uint32
	for i := range code {
		digit := strings.IndexByte(alphabet, code[i]) + 1
		if digit == 0 {
			return w, errors.New("share code must be alphanumeric ASCII")
		}
		n = n*37 + uint32(digit)
	}
	w[0] = magic
	binary.BigEndian.PutUint32(w[1:5], n)
	binary.BigEndian.PutUint16(w[5:7], checksum(w[:5]))
	err := codec.Encode(w.shards())
	return w, err
}

func decode(w codeword) (string, int) {
	corrected := repair(&w)
	if corrected < 0 || w[0] != magic || binary.BigEndian.Uint16(w[5:7]) != checksum(w[:5]) {
		return "", 0
	}
	var digits [6]byte
	i := len(digits)
	n := binary.BigEndian.Uint32(w[1:5])
	if n == 0 {
		return "", 0
	}
	for ; n > 0; n /= 37 {
		if n%37 == 0 || i == 0 {
			return "", 0
		}
		i--
		digits[i] = alphabet[n%37-1]
	}
	return "SH-" + string(digits[i:]), corrected
}

// Field multiplication for the default Vandermonde encoder (polynomial 0x11d).
var product, reciprocal = func() ([256][256]byte, [256]byte) {
	var p [256][256]byte
	var inv [256]byte
	for a := range p {
		for b := range p[a] {
			for x, y := a, b; y != 0; y >>= 1 {
				if y&1 != 0 {
					p[a][b] ^= byte(x)
				}
				x <<= 1
				if x >= 256 {
					x ^= 0x11d
				}
			}
			if p[a][b] == 1 {
				inv[a] = byte(b)
			}
		}
	}
	return p, inv
}()

// The systematic code still evaluates a degree <= 6 polynomial at 0..15.
// These points form an additive subgroup, so their Lagrange denominators
// are identical. The first nine power sums of a valid word are therefore zero.
func repair(w *codeword) int {
	var s [wordBytes - dataBytes]byte
	for x, v := range w {
		for j := range s {
			s[j] ^= v
			v = product[x][v]
		}
	}
	if s == [wordBytes - dataBytes]byte{} {
		return 0
	}
	// Locate unknown symbol errors before asking the erasure decoder to
	// reconstruct. Nine checks uniquely determine up to four bad symbols.
	for n := 1; n <= 4; n++ {
		p, ok := locator(s, n)
		if !ok {
			continue
		}
		shards := w.shards()
		count := 0
		for x := range w {
			v := byte(1)
			for j := n - 1; j >= 0; j-- {
				v = product[x][v] ^ p[j]
			}
			if v == 0 {
				shards[x] = shards[x][:0]
				count++
			}
		}
		if count != n || codec.Reconstruct(shards) != nil {
			return -1
		}
		if valid, err := codec.Verify(shards); err != nil || !valid {
			return -1
		}
		for i, shard := range shards {
			w[i] = shard[0]
		}
		return n
	}
	return -1
}

// Solve sum_j p[j]*s[i+j] = s[i+n] for the monic error locator and
// check the recurrence against all remaining syndromes.
func locator(s [9]byte, n int) ([4]byte, bool) {
	var a [4][5]byte
	var p [4]byte
	for i := range n {
		copy(a[i][:], s[i:i+n+1])
	}
	for j := range n {
		k := j
		for k < n && a[k][j] == 0 {
			k++
		}
		if k == n {
			return p, false
		}
		a[j], a[k] = a[k], a[j]
		inv := reciprocal[a[j][j]]
		for i := j; i <= n; i++ {
			a[j][i] = product[inv][a[j][i]]
		}
		for r := range n {
			if r != j {
				m := a[r][j]
				for i := j; i <= n; i++ {
					a[r][i] ^= product[m][a[j][i]]
				}
			}
		}
	}
	for i := range n {
		p[i] = a[i][n]
	}
	for i := n; i+n < len(s); i++ {
		v := s[i+n]
		for j := range n {
			v ^= product[p[j]][s[i+j]]
		}
		if v != 0 {
			return p, false
		}
	}
	return p, true
}
