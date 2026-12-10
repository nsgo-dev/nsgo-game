package render3d

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// --- OpenEXR scanline panoramas ---

// exrMagic is the little-endian OpenEXR magic number 20000630.
var exrMagic = []byte{0x76, 0x2f, 0x31, 0x01}

const (
	// maxEXRFileBytes bounds how much of a stream DecodeEXR reads; EXR chunks are located by an offset table, so the file is held in memory.
	maxEXRFileBytes = 1 << 30

	exrFlagTiled     = 0x200
	exrFlagDeep      = 0x800
	exrFlagMultipart = 0x1000

	exrUint  = 0
	exrHalf  = 1
	exrFloat = 2

	exrNone = 0
	exrRLE  = 1
	exrZIPS = 2
	exrZIP  = 3
	exrPIZ  = 4
)

var exrCompressionNames = []string{"NONE", "RLE", "ZIPS", "ZIP", "PIZ", "PXR24", "B44", "B44A", "DWAA", "DWAB"}

func exrCompressionName(c byte) string {
	if int(c) < len(exrCompressionNames) {
		return exrCompressionNames[c]
	}
	return fmt.Sprintf("%d", c)
}

type exrChannel struct {
	name      string
	pixelType int32
}

func (c exrChannel) bytes() int {
	if c.pixelType == exrHalf {
		return 2
	}
	return 4
}

// isEXR reports whether data starts with the OpenEXR magic number.
func isEXR(data []byte) bool {
	return bytes.HasPrefix(data, exrMagic)
}

// DecodeEXR decodes a single-part scanline OpenEXR image (such as an equirectangular HDRI panorama) into linear floating-point RGB radiance from its R, G and B channels, which may be HALF or FLOAT. It supports NONE, RLE, ZIPS, ZIP and PIZ compression; tiled, deep and multi-part files, subsampled channels and other compressions return an error naming the feature. Negative and NaN samples become 0 and +Inf becomes 65504, the largest half-float. Malformed or truncated streams return an error wrapping [ErrInvalidCubemap] without allocating the declared resolution before the file proves it can hold it. [DecodeHDR] also accepts OpenEXR, detected by its magic number.
func DecodeEXR(r io.Reader) (*HDRImage, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil EXR reader", ErrInvalidCubemap)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxEXRFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read EXR: %w", ErrInvalidCubemap, err)
	}
	if len(data) > maxEXRFileBytes {
		return nil, fmt.Errorf("%w: EXR file exceeds %d bytes", ErrInvalidCubemap, maxEXRFileBytes)
	}
	img, err := decodeEXR(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
	}
	return img, nil
}

// exrReader reads little-endian EXR header fields from data, failing instead of reading past its end.
type exrReader struct {
	data []byte
	pos  int
}

func (r *exrReader) take(n int) ([]byte, error) {
	if n < 0 || n > len(r.data)-r.pos {
		return nil, fmt.Errorf("truncated EXR header at byte %d", r.pos)
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b, nil
}

func (r *exrReader) cstring() (string, error) {
	end := bytes.IndexByte(r.data[r.pos:], 0)
	if end < 0 || end > 255 {
		return "", fmt.Errorf("unterminated EXR header string at byte %d", r.pos)
	}
	s := string(r.data[r.pos : r.pos+end])
	r.pos += end + 1
	return s, nil
}

func (r *exrReader) int32() (int32, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return int32(binary.LittleEndian.Uint32(b)), nil
}

func parseEXRChannels(v []byte) ([]exrChannel, error) {
	r := &exrReader{data: v}
	var chans []exrChannel
	for {
		name, err := r.cstring()
		if err != nil {
			return nil, fmt.Errorf("EXR channels: %w", err)
		}
		if name == "" {
			break
		}
		pt, err := r.int32()
		if err != nil {
			return nil, fmt.Errorf("EXR channels: %w", err)
		}
		if _, err := r.take(4); err != nil { // pLinear and reserved bytes
			return nil, fmt.Errorf("EXR channels: %w", err)
		}
		xs, err := r.int32()
		if err != nil {
			return nil, fmt.Errorf("EXR channels: %w", err)
		}
		ys, err := r.int32()
		if err != nil {
			return nil, fmt.Errorf("EXR channels: %w", err)
		}
		if pt < exrUint || pt > exrFloat {
			return nil, fmt.Errorf("EXR channel %q has unknown pixel type %d", name, pt)
		}
		if xs != 1 || ys != 1 {
			return nil, fmt.Errorf("EXR channel %q is subsampled (%d, %d), which is not supported", name, xs, ys)
		}
		chans = append(chans, exrChannel{name: name, pixelType: pt})
	}
	if len(chans) == 0 {
		return nil, fmt.Errorf("EXR image has no channels")
	}
	return chans, nil
}

func decodeEXR(data []byte) (*HDRImage, error) {
	if len(data) < 8 || !isEXR(data) {
		return nil, fmt.Errorf("missing OpenEXR magic number")
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	if version&0xff != 2 {
		return nil, fmt.Errorf("unsupported OpenEXR version %d", version&0xff)
	}
	switch {
	case version&exrFlagMultipart != 0:
		return nil, fmt.Errorf("multi-part OpenEXR files are not supported")
	case version&exrFlagDeep != 0:
		return nil, fmt.Errorf("deep OpenEXR images are not supported")
	case version&exrFlagTiled != 0:
		return nil, fmt.Errorf("tiled OpenEXR images are not supported")
	}

	r := &exrReader{data: data, pos: 8}
	var (
		chans                  []exrChannel
		compression            = -1
		xMin, yMin, xMax, yMax int32
		haveWindow             bool
	)
	for {
		name, err := r.cstring()
		if err != nil {
			return nil, err
		}
		if name == "" {
			break
		}
		typ, err := r.cstring()
		if err != nil {
			return nil, err
		}
		size, err := r.int32()
		if err != nil {
			return nil, err
		}
		v, err := r.take(int(size))
		if err != nil {
			return nil, fmt.Errorf("EXR attribute %q: %w", name, err)
		}
		switch name {
		case "channels":
			if typ != "chlist" {
				return nil, fmt.Errorf("EXR channels attribute has type %q, want chlist", typ)
			}
			if chans, err = parseEXRChannels(v); err != nil {
				return nil, err
			}
		case "compression":
			if len(v) != 1 {
				return nil, fmt.Errorf("EXR compression attribute has %d bytes, want 1", len(v))
			}
			compression = int(v[0])
		case "dataWindow":
			if len(v) != 16 {
				return nil, fmt.Errorf("EXR dataWindow attribute has %d bytes, want 16", len(v))
			}
			xMin = int32(binary.LittleEndian.Uint32(v[0:]))
			yMin = int32(binary.LittleEndian.Uint32(v[4:]))
			xMax = int32(binary.LittleEndian.Uint32(v[8:]))
			yMax = int32(binary.LittleEndian.Uint32(v[12:]))
			haveWindow = true
		case "type":
			if s := string(bytes.TrimRight(v, "\x00")); s != "scanlineimage" {
				return nil, fmt.Errorf("OpenEXR part type %q is not supported", s)
			}
		}
	}
	if chans == nil || compression < 0 || !haveWindow {
		return nil, fmt.Errorf("EXR header lacks a channels, compression or dataWindow attribute")
	}
	var linesPerChunk int
	switch compression {
	case exrNone, exrRLE, exrZIPS:
		linesPerChunk = 1
	case exrZIP:
		linesPerChunk = 16
	case exrPIZ:
		linesPerChunk = 32
	default:
		return nil, fmt.Errorf("OpenEXR compression %s is not supported", exrCompressionName(byte(compression)))
	}
	w64 := int64(xMax) - int64(xMin) + 1
	h64 := int64(yMax) - int64(yMin) + 1
	if w64 <= 0 || h64 <= 0 || w64 > maxHDRImageDim || h64 > maxHDRImageDim {
		return nil, fmt.Errorf("invalid EXR dataWindow (%d, %d)-(%d, %d)", xMin, yMin, xMax, yMax)
	}
	width, height := int(w64), int(h64)
	if err := validateHDRDimensions(width, height); err != nil {
		return nil, err
	}

	rgbIndex := [3]int{-1, -1, -1}
	lineBytes := 0
	for i, c := range chans {
		lineBytes += width * c.bytes()
		slot := -1
		switch c.name {
		case "R":
			slot = 0
		case "G":
			slot = 1
		case "B":
			slot = 2
		}
		if slot >= 0 {
			if c.pixelType == exrUint {
				return nil, fmt.Errorf("EXR channel %q is UINT; R, G and B must be HALF or FLOAT", c.name)
			}
			rgbIndex[slot] = i
		}
	}
	if rgbIndex[0] < 0 || rgbIndex[1] < 0 || rgbIndex[2] < 0 {
		names := make([]string, len(chans))
		for i, c := range chans {
			names[i] = c.name
		}
		return nil, fmt.Errorf("EXR image needs R, G and B channels, has %v", names)
	}

	chunks := (height + linesPerChunk - 1) / linesPerChunk
	tableEnd := int64(r.pos) + int64(chunks)*8
	if tableEnd > int64(len(data)) {
		return nil, fmt.Errorf("truncated EXR offset table: need %d chunk offsets", chunks)
	}
	// Bound both the decoded image and the uncompressed samples of every channel, so neither a huge window nor many unused channels allocate more than the file could plausibly expand to.
	decoded := max(int64(width)*int64(height)*hdrPixelBytes, int64(lineBytes)*int64(height))
	if decoded > hdrExpansionFloorBytes && decoded > int64(len(data))*hdrMaxExpansionRatio {
		return nil, fmt.Errorf("EXR expansion ratio exceeds %dx (%d bytes decoded from %d bytes)", hdrMaxExpansionRatio, decoded, len(data))
	}
	table := data[r.pos:tableEnd]
	rgb := make([][3]float32, width*height)
	raw := make([]byte, lineBytes*min(linesPerChunk, height))
	var scratch []byte
	var piz *pizDecoder
	for ci := range chunks {
		off := binary.LittleEndian.Uint64(table[ci*8:])
		if off < uint64(tableEnd) || off > uint64(len(data))-8 {
			return nil, fmt.Errorf("EXR chunk %d offset %d is outside the file", ci, off)
		}
		y := int32(binary.LittleEndian.Uint32(data[off:]))
		size := int32(binary.LittleEndian.Uint32(data[off+4:]))
		row := ci * linesPerChunk
		if int64(y) != int64(yMin)+int64(row) {
			return nil, fmt.Errorf("EXR chunk %d starts at line %d, want %d", ci, y, int64(yMin)+int64(row))
		}
		lines := min(linesPerChunk, height-row)
		out := raw[:lineBytes*lines]
		if size < 0 || int64(size) > int64(len(data))-int64(off)-8 {
			return nil, fmt.Errorf("truncated EXR chunk %d: %d bytes declared", ci, size)
		}
		payload := data[off+8 : off+8+uint64(size)]
		switch {
		case len(payload) == len(out):
			copy(out, payload)
		case len(payload) > len(out) || compression == exrNone:
			return nil, fmt.Errorf("EXR chunk %d holds %d bytes, want %d", ci, len(payload), len(out))
		case compression == exrPIZ:
			if piz == nil {
				piz = &pizDecoder{}
			}
			if err := piz.decode(payload, out, chans, width, lines); err != nil {
				return nil, fmt.Errorf("EXR chunk %d: PIZ: %w", ci, err)
			}
		default:
			if cap(scratch) < len(out) {
				scratch = make([]byte, len(raw))
			}
			tmp := scratch[:len(out)]
			var err error
			if compression == exrRLE {
				err = exrUnRLE(payload, tmp)
			} else {
				err = exrUnzip(payload, tmp)
			}
			if err != nil {
				return nil, fmt.Errorf("EXR chunk %d: %s: %w", ci, exrCompressionName(byte(compression)), err)
			}
			exrUnpredict(tmp, out)
		}
		for l := range lines {
			line := out[l*lineBytes:]
			dst := rgb[(row+l)*width : (row+l+1)*width]
			for i, c := range chans {
				n := width * c.bytes()
				samples := line[:n]
				line = line[n:]
				slot := -1
				for s, idx := range rgbIndex {
					if idx == i {
						slot = s
					}
				}
				if slot < 0 {
					continue
				}
				for x := range dst {
					var v float32
					if c.pixelType == exrHalf {
						v = float16ToFloat32(binary.LittleEndian.Uint16(samples[x*2:]))
					} else {
						v = math.Float32frombits(binary.LittleEndian.Uint32(samples[x*4:]))
					}
					dst[x][slot] = exrRadiance(v)
				}
			}
		}
	}
	return &HDRImage{Width: width, Height: height, RGB: rgb}, nil
}

// exrRadiance maps an EXR sample to the finite non-negative radiance HDRImage requires.
func exrRadiance(v float32) float32 {
	switch {
	case !(v > 0):
		return 0
	case math.IsInf(float64(v), 1):
		return maxHDRChannel
	}
	return v
}

func exrUnzip(in, out []byte) error {
	zr, err := zlib.NewReader(bytes.NewReader(in))
	if err != nil {
		return err
	}
	if _, err := io.ReadFull(zr, out); err != nil {
		return fmt.Errorf("inflate %d bytes: %w", len(out), err)
	}
	return nil
}

func exrUnRLE(in, out []byte) error {
	o := 0
	for len(in) > 0 {
		n := int(int8(in[0]))
		in = in[1:]
		if n < 0 {
			n = -n
			if n > len(in) || n > len(out)-o {
				return fmt.Errorf("run of %d literal bytes overflows", n)
			}
			copy(out[o:], in[:n])
			in = in[n:]
		} else {
			n++
			if len(in) == 0 || n > len(out)-o {
				return fmt.Errorf("run of %d bytes overflows", n)
			}
			for i := range n {
				out[o+i] = in[0]
			}
			in = in[1:]
		}
		o += n
	}
	if o != len(out) {
		return fmt.Errorf("decoded %d bytes, want %d", o, len(out))
	}
	return nil
}

// exrUnpredict reverses the byte delta predictor and the split into even and odd bytes that RLE and ZIP apply before compressing.
func exrUnpredict(t, out []byte) {
	for i := 1; i < len(t); i++ {
		t[i] = t[i-1] + t[i] - 128
	}
	half := (len(t) + 1) / 2
	for i := range out {
		if i&1 == 0 {
			out[i] = t[i/2]
		} else {
			out[i] = t[half+i/2]
		}
	}
}

// float16ToFloat32 widens an IEEE 754 half-precision value; EXR decoding needs it in release builds and frame capture in development builds.
func float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign << 31)
		}
		for mant&0x400 == 0 {
			mant <<= 1
			exp--
		}
		mant &= 0x3ff
		exp = 127 - 15 + 1 + exp
	case 31:
		exp = 255
	default:
		exp = exp + (127 - 15)
	}
	return math.Float32frombits((sign << 31) | (exp << 23) | (mant << 13))
}
