package render3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/klauspost/compress/zlib"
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

// DecodeEXRImage decodes a single-part scanline OpenEXR image into a [FloatImage] for data textures (vertex animation positions, flow vectors, heightmaps, lookup tables), keeping every sample's sign and magnitude. It reads the R, G, B and A channels, which may be HALF or FLOAT and of which at least one must be present; a missing R, G or B channel reads as 0 and a missing A as 1. It supports the compressions [DecodeEXR] does, and refuses NaN and infinite samples. Every error wraps [ErrInvalidTexture].
func DecodeEXRImage(r io.Reader) (*FloatImage, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil EXR reader", ErrInvalidTexture)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxEXRFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read EXR: %w", ErrInvalidTexture, err)
	}
	if len(data) > maxEXRFileBytes {
		return nil, fmt.Errorf("%w: EXR file exceeds %d bytes", ErrInvalidTexture, maxEXRFileBytes)
	}
	var img *FloatImage
	err = decodeEXRScanlines(data, []string{"R", "G", "B", "A"}, 16, func(width, height int, found []bool, names []string) error {
		if !slices.Contains(found, true) {
			return fmt.Errorf("EXR image needs an R, G, B or A channel, has %v", names)
		}
		img = NewFloatImage(image.Rect(0, 0, width, height))
		if !found[3] {
			for i := 3; i < len(img.Pix); i += 4 {
				img.Pix[i] = 1
			}
		}
		return nil
	}, func(y, slot int, c exrChannel, samples []byte) error {
		row := img.Pix[y*img.Stride : (y+1)*img.Stride]
		w := img.Rect.Dx()
		if w == 0 {
			return nil
		}
		_ = row[(w-1)*4+slot]
		if c.pixelType == exrHalf {
			_ = samples[w*2-1]
			for x := range w {
				v := float16ToFloat32(binary.LittleEndian.Uint16(samples[x*2:]))
				if !finite(v) {
					return fmt.Errorf("EXR channel %q sample at (%d, %d) is %v; data textures need finite values", c.name, x, y, v)
				}
				row[x*4+slot] = v
			}
			return nil
		}
		_ = samples[w*4-1]
		for x := range w {
			v := math.Float32frombits(binary.LittleEndian.Uint32(samples[x*4:]))
			if !finite(v) {
				return fmt.Errorf("EXR channel %q sample at (%d, %d) is %v; data textures need finite values", c.name, x, y, v)
			}
			row[x*4+slot] = v
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	return img, nil
}

func decodeEXR(data []byte) (*HDRImage, error) {
	var img *HDRImage
	err := decodeEXRScanlines(data, []string{"R", "G", "B"}, hdrPixelBytes, func(width, height int, found []bool, names []string) error {
		if !found[0] || !found[1] || !found[2] {
			return fmt.Errorf("EXR image needs R, G and B channels, has %v", names)
		}
		img = &HDRImage{Width: width, Height: height, RGB: make([][3]float32, width*height)}
		return nil
	}, func(y, slot int, c exrChannel, samples []byte) error {
		dst := img.RGB[y*img.Width : (y+1)*img.Width]
		w := len(dst)
		if w == 0 {
			return nil
		}
		_ = dst[w-1]
		if c.pixelType == exrHalf {
			_ = samples[w*2-1]
			for x := range w {
				dst[x][slot] = exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(samples[x*2:])))
			}
			return nil
		}
		_ = samples[w*4-1]
		for x := range w {
			dst[x][slot] = exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(samples[x*4:])))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return img, nil
}

// decodeEXRScanlines decodes the single-part scanline OpenEXR file data and hands the samples of the channels named in want to emit, one scanline of one channel at a time: y counts from the top of the data window and slot is the channel's index in want. Before the first scanline it calls begin with the image size, which of want the file has, and the names of all its channels, after bounding the decoded size at outPixelBytes per pixel. A wanted channel must be HALF or FLOAT.
func decodeEXRScanlines(data []byte, want []string, outPixelBytes int64, begin func(width, height int, found []bool, names []string) error, emit func(y, slot int, c exrChannel, samples []byte) error) error {
	if len(data) < 8 || !isEXR(data) {
		return fmt.Errorf("missing OpenEXR magic number")
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	if version&0xff != 2 {
		return fmt.Errorf("unsupported OpenEXR version %d", version&0xff)
	}
	switch {
	case version&exrFlagMultipart != 0:
		return fmt.Errorf("multi-part OpenEXR files are not supported")
	case version&exrFlagDeep != 0:
		return fmt.Errorf("deep OpenEXR images are not supported")
	case version&exrFlagTiled != 0:
		return fmt.Errorf("tiled OpenEXR images are not supported")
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
			return err
		}
		if name == "" {
			break
		}
		typ, err := r.cstring()
		if err != nil {
			return err
		}
		size, err := r.int32()
		if err != nil {
			return err
		}
		v, err := r.take(int(size))
		if err != nil {
			return fmt.Errorf("EXR attribute %q: %w", name, err)
		}
		switch name {
		case "channels":
			if typ != "chlist" {
				return fmt.Errorf("EXR channels attribute has type %q, want chlist", typ)
			}
			if chans, err = parseEXRChannels(v); err != nil {
				return err
			}
		case "compression":
			if len(v) != 1 {
				return fmt.Errorf("EXR compression attribute has %d bytes, want 1", len(v))
			}
			compression = int(v[0])
		case "dataWindow":
			if len(v) != 16 {
				return fmt.Errorf("EXR dataWindow attribute has %d bytes, want 16", len(v))
			}
			xMin = int32(binary.LittleEndian.Uint32(v[0:]))
			yMin = int32(binary.LittleEndian.Uint32(v[4:]))
			xMax = int32(binary.LittleEndian.Uint32(v[8:]))
			yMax = int32(binary.LittleEndian.Uint32(v[12:]))
			haveWindow = true
		case "type":
			if s := string(bytes.TrimRight(v, "\x00")); s != "scanlineimage" {
				return fmt.Errorf("OpenEXR part type %q is not supported", s)
			}
		}
	}
	if chans == nil || compression < 0 || !haveWindow {
		return fmt.Errorf("EXR header lacks a channels, compression or dataWindow attribute")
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
		return fmt.Errorf("OpenEXR compression %s is not supported", exrCompressionName(byte(compression)))
	}
	w64 := int64(xMax) - int64(xMin) + 1
	h64 := int64(yMax) - int64(yMin) + 1
	if w64 <= 0 || h64 <= 0 || w64 > maxHDRImageDim || h64 > maxHDRImageDim {
		return fmt.Errorf("invalid EXR dataWindow (%d, %d)-(%d, %d)", xMin, yMin, xMax, yMax)
	}
	width, height := int(w64), int(h64)
	if err := validateHDRDimensions(width, height); err != nil {
		return err
	}

	// slots maps each channel of the file to its index in want, or -1.
	slots := make([]int, len(chans))
	found := make([]bool, len(want))
	names := make([]string, len(chans))
	lineBytes := 0
	for i, c := range chans {
		lineBytes += width * c.bytes()
		names[i] = c.name
		slots[i] = slices.Index(want, c.name)
		if slots[i] >= 0 {
			if c.pixelType == exrUint {
				return fmt.Errorf("EXR channel %q is UINT; %s must be HALF or FLOAT", c.name, strings.Join(want, ", "))
			}
			found[slots[i]] = true
		}
	}

	chunks := (height + linesPerChunk - 1) / linesPerChunk
	tableEnd := int64(r.pos) + int64(chunks)*8
	if tableEnd > int64(len(data)) {
		return fmt.Errorf("truncated EXR offset table: need %d chunk offsets", chunks)
	}
	// Bound both the decoded image and the uncompressed samples of every channel, so neither a huge window nor many unused channels allocate more than the file could plausibly expand to.
	decoded := max(int64(width)*int64(height)*outPixelBytes, int64(lineBytes)*int64(height))
	if decoded > hdrExpansionFloorBytes && decoded > int64(len(data))*hdrMaxExpansionRatio {
		return fmt.Errorf("EXR expansion ratio exceeds %dx (%d bytes decoded from %d bytes)", hdrMaxExpansionRatio, decoded, len(data))
	}
	if err := begin(width, height, found, names); err != nil {
		return err
	}
	table := data[r.pos:tableEnd]
	decodeRange := func(lo, hi int) error {
		raw := make([]byte, lineBytes*min(linesPerChunk, height))
		var scratch []byte
		var piz *pizDecoder
		var zr io.ReadCloser
		var zsrc bytes.Reader
		defer func() {
			if zr != nil {
				_ = zr.Close()
			}
		}()
		for ci := lo; ci < hi; ci++ {
			off := binary.LittleEndian.Uint64(table[ci*8:])
			if off < uint64(tableEnd) || off > uint64(len(data))-8 {
				return fmt.Errorf("EXR chunk %d offset %d is outside the file", ci, off)
			}
			y := int32(binary.LittleEndian.Uint32(data[off:]))
			size := int32(binary.LittleEndian.Uint32(data[off+4:]))
			row := ci * linesPerChunk
			if int64(y) != int64(yMin)+int64(row) {
				return fmt.Errorf("EXR chunk %d starts at line %d, want %d", ci, y, int64(yMin)+int64(row))
			}
			lines := min(linesPerChunk, height-row)
			out := raw[:lineBytes*lines]
			if size < 0 || int64(size) > int64(len(data))-int64(off)-8 {
				return fmt.Errorf("truncated EXR chunk %d: %d bytes declared", ci, size)
			}
			payload := data[off+8 : off+8+uint64(size)]
			switch {
			case len(payload) == len(out):
				copy(out, payload)
			case len(payload) > len(out) || compression == exrNone:
				return fmt.Errorf("EXR chunk %d holds %d bytes, want %d", ci, len(payload), len(out))
			case compression == exrPIZ:
				if piz == nil {
					piz = &pizDecoder{}
				}
				if err := piz.decode(payload, out, chans, width, lines); err != nil {
					return fmt.Errorf("EXR chunk %d: PIZ: %w", ci, err)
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
					err = exrUnzipReuse(&zr, &zsrc, payload, tmp)
				}
				if err != nil {
					return fmt.Errorf("EXR chunk %d: %s: %w", ci, exrCompressionName(byte(compression)), err)
				}
				exrUnpredict(tmp, out)
			}
			for l := range lines {
				line := out[l*lineBytes:]
				for i, c := range chans {
					n := width * c.bytes()
					samples := line[:n]
					line = line[n:]
					if slots[i] < 0 {
						continue
					}
					if err := emit(row+l, slots[i], c, samples); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}

	workers := min(runtime.GOMAXPROCS(0), chunks)
	if workers <= 1 || chunks < 8 || compression == exrNone || int64(width)*int64(height) < 32768 {
		return decodeRange(0, chunks)
	}
	// Validate chunk headers sequentially before spawning workers so corrupt
	// or truncated files fail fast without extra allocations.
	for ci := range chunks {
		off := binary.LittleEndian.Uint64(table[ci*8:])
		if off < uint64(tableEnd) || off > uint64(len(data))-8 {
			return fmt.Errorf("EXR chunk %d offset %d is outside the file", ci, off)
		}
		y := int32(binary.LittleEndian.Uint32(data[off:]))
		size := int32(binary.LittleEndian.Uint32(data[off+4:]))
		row := ci * linesPerChunk
		if int64(y) != int64(yMin)+int64(row) {
			return fmt.Errorf("EXR chunk %d starts at line %d, want %d", ci, y, int64(yMin)+int64(row))
		}
		lines := min(linesPerChunk, height-row)
		if size < 0 || int64(size) > int64(len(data))-int64(off)-8 {
			return fmt.Errorf("truncated EXR chunk %d: %d bytes declared", ci, size)
		}
		if int(size) > lineBytes*lines {
			return fmt.Errorf("EXR chunk %d holds %d bytes, want %d", ci, size, lineBytes*lines)
		}
	}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for wi := range workers {
		lo := wi * chunks / workers
		hi := (wi + 1) * chunks / workers
		go func(idx, start, end int) {
			defer wg.Done()
			errs[idx] = decodeRange(start, end)
		}(wi, lo, hi)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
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

func exrUnzipReuse(zr *io.ReadCloser, src *bytes.Reader, in, out []byte) error {
	src.Reset(in)
	if *zr == nil {
		r, err := zlib.NewReader(src)
		if err != nil {
			return err
		}
		*zr = r
	} else {
		if err := (*zr).(zlib.Resetter).Reset(src, nil); err != nil {
			return err
		}
	}
	if _, err := io.ReadFull(*zr, out); err != nil {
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
	n := len(t)
	if n == 0 {
		return
	}
	prev := t[0]
	for i := 1; i < n; i++ {
		prev = prev + t[i] - 128
		t[i] = prev
	}
	half := (n + 1) / 2
	lo := t[:half]
	hi := t[half:]
	pairs := len(hi)
	_ = out[n-1]
	if pairs > 0 {
		_ = lo[pairs-1]
		_ = hi[pairs-1]
		for i := range pairs {
			out[i*2] = lo[i]
			out[i*2+1] = hi[i]
		}
	}
	if n&1 != 0 {
		out[n-1] = lo[pairs]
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
