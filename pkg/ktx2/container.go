package ktx2

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

// Safety bounds enforced when decoding untrusted KTX2 containers, so a few kilobytes of Zstandard RLE blocks cannot make the decoder allocate gigabytes. maxUncompressedLevelBytes bounds every decoded level, both its de-supercompressed payload (every layer of a texture array) and the RGBA image DecodeLayerRGBA builds from one layer of it. maxDecodedTextureBytes bounds a whole texture: the sum of the Zstandard or ZLIB payloads Decode inflates across its levels, and the sum of the levels Transcode encodes to another format. maxLayerCount is the largest layerCount a texture array may have, the array size Direct3D 11 and Metal allow.
const (
	maxTextureDimension       = 16384
	maxLevelCount             = 16
	maxLayerCount             = 2048
	maxUncompressedLevelBytes = 256 * 1024 * 1024
	maxDecodedTextureBytes    = 256 * 1024 * 1024
)

// kvdBinaryKeys are the keys the KTX2 specification (§3.11) defines with binary values, which carry no NUL terminator: buildKVD writes them and DecodeKVD reads them back byte for byte, while every other value is a string whose one terminating NUL is added on write and dropped on read.
var kvdBinaryKeys = map[string]bool{
	"KTXcubemapIncomplete": true,
	"KTXglFormat":          true,
	"KTXdxgiFormat__":      true,
	"KTXmetalPixelFormat":  true,
	"KTXanimData":          true,
}

// Options configures KTX2 texture encoding.
type Options struct {
	// Format selects pixel, universal, or block compression (default FormatRGBA8).
	Format Format
	// Mipmaps generates a complete mipmap chain down to 1x1 when true.
	Mipmaps bool
	// SRGB marks the texture as color data: it encodes using the corresponding Vulkan sRGB format, the sRGB DFD transfer function with BT.709 primaries, and sRGB-aware linear-light mipmap filtering. Without it the texture is linear data, written with the linear transfer function and unspecified primaries.
	SRGB bool
	// Supercompression selects an optional KTX2 supercompression scheme (SupercompressionNone default, or SupercompressionZLIB).
	Supercompression uint32
	// KVD adds optional key/value metadata pairs to the KTX2 Key/Value Data section. Standard keys KTXorientation and KTXwriter are populated automatically if absent.
	KVD map[string]string
}

// Header represents the 80-byte KTX2 v2.0 file header (including index offsets).
type Header struct {
	VkFormat               uint32
	TypeSize               uint32
	PixelWidth             uint32
	PixelHeight            uint32
	PixelDepth             uint32
	LayerCount             uint32
	FaceCount              uint32
	LevelCount             uint32
	SupercompressionScheme uint32
	DFDByteOffset          uint32
	DFDByteLength          uint32
	KVDByteOffset          uint32
	KVDByteLength          uint32
	SGDByteOffset          uint64
	SGDByteLength          uint64
}

// LevelIndex describes one mip level entry in the KTX2 level index array.
type LevelIndex struct {
	ByteOffset             uint64
	ByteLength             uint64
	UncompressedByteLength uint64
}

// DFDSample describes one sample block inside a KTX2 Basic Data Format Descriptor.
type DFDSample struct {
	BitOffset      uint16
	BitLength      uint8 // stored as bit_length - 1 per Khronos DFD v1.3
	ChannelType    uint8
	SamplePosition [4]uint8
	SampleLower    uint32
	SampleUpper    uint32
}

// DFD represents a parsed KTX2 Basic Data Format Descriptor block.
type DFD struct {
	TotalSize            uint32
	VendorID             uint32
	DescriptorType       uint32
	VersionNumber        uint32
	DescriptorBlockSize  uint32
	ColorModel           uint8
	ColorPrimaries       uint8
	TransferFunction     uint8
	Flags                uint8
	TexelBlockDimensions [4]uint8 // stored as dim - 1 per Khronos DFD v1.3
	BytesPlane           [8]uint8
	Samples              []DFDSample
}

// Level holds one mip level's dimensions and de-supercompressed payload bytes: for a cubemap, the level's six faces one after another in +X, -X, +Y, -Y, +Z, -Z order, each [Format.LevelByteSize] bytes; in a texture array, the level's image of every layer back to back, layer 0 first, as KTX2 stores them.
type Level struct {
	Width  int
	Height int
	Data   []byte
}

// Texture holds a fully parsed and validated KTX2 v2.0 container of a 2D texture, a 2D texture array or a cubemap.
type Texture struct {
	Header   Header
	DFD      DFD
	KVD      map[string][]byte
	Format   Format
	SRGB     bool
	HasAlpha bool
	Width    int
	Height   int
	// Faces is 6 for a cubemap from [DecodeCubemap] and 1 (or 0 in a Texture built by hand) for a 2D texture.
	Faces int
	// Layers is the header's layerCount: 0 for a texture that is not an array, otherwise the number of layers of the texture array, whose images every Level holds.
	Layers int
	Levels []Level
	SGD    []byte
	etc1s  *basisLZGlobalData
}

// LayerCount returns the number of images each level holds: Layers for a texture array and 1 for a texture that is not one.
func (t *Texture) LayerCount() int {
	return max(1, t.Layers)
}

// faceCount returns t's number of faces, treating zero as a 2D texture's one.
func (t *Texture) faceCount() int {
	return max(t.Faces, 1)
}

// errCubemapLevel is returned by the whole-level decoding and transcoding methods for a cubemap, whose faces decode one at a time.
var errCubemapLevel = errors.New("ktx2: a cubemap decodes one face at a time with DecodeFaceRGBA or DecodeFaceFloat")

// Encode encodes img into a spec-compliant KTX2 v2.0 byte slice. With Options.Mipmaps it encodes the chain GenerateMipmaps builds, exactly as EncodeLevels would.
func Encode(img image.Image, opts Options) ([]byte, error) {
	if img == nil {
		return nil, errors.New("ktx2: nil image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("ktx2: invalid image dimensions %dx%d", w, h)
	}
	format, vkFmt, err := encodeFormat(opts)
	if err != nil {
		return nil, err
	}

	var mips []*image.NRGBA
	if opts.Mipmaps {
		mips = GenerateMipmaps(img, opts.SRGB)
	} else {
		mips = []*image.NRGBA{ToNRGBA(img)}
	}
	return encodeMips([][]*image.NRGBA{mips}, 0, format, vkFmt, opts)
}

// EncodeArray encodes layers, images of one size, into a spec-compliant KTX2 v2.0 2D texture array with layerCount = len(layers), from 1 to 2048. With opts.Mipmaps each layer gets its own mipmap chain, and every level stores the image of each layer back to back, layer 0 first, as the KTX2 specification lays out the mip levels of an array.
func EncodeArray(layers []image.Image, opts Options) ([]byte, error) {
	if len(layers) == 0 {
		return nil, errors.New("ktx2: texture array has no layers")
	}
	if len(layers) > maxLayerCount {
		return nil, fmt.Errorf("ktx2: texture array has %d layers, over the maximum %d", len(layers), maxLayerCount)
	}
	for i, img := range layers {
		if img == nil {
			return nil, fmt.Errorf("ktx2: nil image for layer %d", i)
		}
	}
	b := layers[0].Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("ktx2: invalid image dimensions %dx%d", w, h)
	}
	for i, img := range layers[1:] {
		if s := img.Bounds().Size(); s.X != w || s.Y != h {
			return nil, fmt.Errorf("ktx2: layer %d is %dx%d, want %dx%d like layer 0", i+1, s.X, s.Y, w, h)
		}
	}
	format, vkFmt, err := encodeFormat(opts)
	if err != nil {
		return nil, err
	}

	// chains[layer][level] is the image of one layer at one mip level.
	chains := make([][]*image.NRGBA, len(layers))
	for i, img := range layers {
		if opts.Mipmaps {
			chains[i] = GenerateMipmaps(img, opts.SRGB)
		} else {
			chains[i] = []*image.NRGBA{ToNRGBA(img)}
		}
	}
	return encodeMips(chains, len(layers), format, vkFmt, opts)
}

// EncodeLevels encodes levels, base level first, as the mip chain of one KTX2 v2.0 texture, through the same format, transfer and supercompression paths as Encode; Options.Mipmaps is ignored. Level i must be MipDimensions(w, h, i) for a w x h base level, and there may be at most MipLevelCount(w, h) levels; a shorter chain is a partial mip chain. Use it for mips computed deliberately rather than box-filtered, such as roughness raised from normal-map variance, renormalised normal maps or alpha-coverage-preserving cutouts.
func EncodeLevels(levels []image.Image, opts Options) ([]byte, error) {
	if len(levels) == 0 {
		return nil, errors.New("ktx2: no levels")
	}
	if levels[0] == nil {
		return nil, errors.New("ktx2: level 0 is a nil image")
	}
	b := levels[0].Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("ktx2: invalid image dimensions %dx%d", w, h)
	}
	if maxLevels := MipLevelCount(w, h); len(levels) > maxLevels {
		return nil, fmt.Errorf("ktx2: %d levels exceed the %d mip levels of base level %dx%d", len(levels), maxLevels, w, h)
	}
	format, vkFmt, err := encodeFormat(opts)
	if err != nil {
		return nil, err
	}
	mips := make([]*image.NRGBA, len(levels))
	for i, lvl := range levels {
		if lvl == nil {
			return nil, fmt.Errorf("ktx2: level %d is a nil image", i)
		}
		wantW, wantH := MipDimensions(w, h, i)
		if lb := lvl.Bounds(); lb.Dx() != wantW || lb.Dy() != wantH {
			return nil, fmt.Errorf("ktx2: level %d is %dx%d, want %dx%d for base level %dx%d", i, lb.Dx(), lb.Dy(), wantW, wantH, w, h)
		}
		mips[i] = levelNRGBA(lvl)
	}
	return encodeMips([][]*image.NRGBA{mips}, 0, format, vkFmt, opts)
}

// levelNRGBA returns img as a 0-origin *image.NRGBA, the layout the level encoders index, copying only when it is not one already.
func levelNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	return ToNRGBA(img)
}

// encodeFormat resolves opts' format and Vulkan format and refuses the encodings Encode, EncodeArray, EncodeLevels and EncodeCubemap do not write: ETC1S, and the float formats EncodeFloat and EncodeFloatCubemap write.
func encodeFormat(opts Options) (Format, uint32, error) {
	format := opts.Format
	if format == "" {
		format = FormatRGBA8
	}
	if format == FormatETC1S {
		return "", 0, errors.New("ktx2: encoding FormatETC1S is not supported (use FormatUASTC)")
	}
	if format.IsFloat() {
		return "", 0, fmt.Errorf("ktx2: %s holds float data; encode it with EncodeFloat or EncodeFloatCubemap", format)
	}
	vkFmt, err := format.VkFormat(opts.SRGB)
	if err != nil {
		return "", 0, err
	}
	if opts.Supercompression != SupercompressionNone && opts.Supercompression != SupercompressionZLIB {
		return "", 0, fmt.Errorf("ktx2: unsupported encode supercompression scheme %d", opts.Supercompression)
	}
	return format, vkFmt, nil
}

// encodeMips writes chains, one mip chain per layer with the base level first and each level 0-origin, as one KTX2 container whose header holds layerCount: 0 for a texture that is not an array, which then has one chain. Encode, EncodeArray and EncodeLevels all end here, so equal chains encode to equal bytes.
func encodeMips(chains [][]*image.NRGBA, layerCount int, format Format, vkFmt uint32, opts Options) ([]byte, error) {
	w, h := chains[0][0].Bounds().Dx(), chains[0][0].Bounds().Dy()
	// A deliberately computed chain may fade to transparent below an opaque base level, so alpha is looked for in every level; a box-filtered chain of an opaque base stays opaque, so Encode's answer is the base level's.
	hasAlpha := slices.ContainsFunc(chains, func(mips []*image.NRGBA) bool { return slices.ContainsFunc(mips, imageHasAlpha) })
	raw := make([][]byte, len(chains[0]))
	for lvl := range raw {
		raw[lvl] = encodeLevel(chains[0][lvl], format, opts.SRGB)
		for _, mips := range chains[1:] {
			raw[lvl] = append(raw[lvl], encodeLevel(mips[lvl], format, opts.SRGB)...)
		}
	}
	return assembleContainer(containerSpec{
		format:           format,
		vkFormat:         vkFmt,
		typeSize:         1, // 1 for RGBA8, UASTC, and all _BLOCK formats
		width:            w,
		height:           h,
		faces:            1,
		layers:           layerCount,
		supercompression: opts.Supercompression,
		dfd:              buildDFD(format, opts.SRGB, hasAlpha),
		kvd:              buildKVD(opts.KVD),
	}, raw)
}

// containerSpec describes the header fields and descriptor blocks assembleContainer writes around a texture's level payloads.
type containerSpec struct {
	format           Format
	vkFormat         uint32
	typeSize         uint32
	width, height    int
	faces            int
	layers           int // the header's layerCount: 0 for a texture that is not an array
	supercompression uint32
	dfd, kvd         []byte
}

// assembleContainer writes a KTX2 v2.0 file holding raw, one uncompressed payload per mip level from level 0, each the level's layers and faces in order, compressing every level with spec.supercompression (SupercompressionNone or SupercompressionZLIB).
func assembleContainer(spec containerSpec, raw [][]byte) ([]byte, error) {
	if spec.supercompression != SupercompressionNone && spec.supercompression != SupercompressionZLIB {
		return nil, fmt.Errorf("ktx2: unsupported encode supercompression scheme %d", spec.supercompression)
	}
	levelCount := len(raw)
	encodedLevels := make([][]byte, levelCount)
	uncompressedLens := make([]uint64, levelCount)
	for i, data := range raw {
		uncompressedLens[i] = uint64(len(data))
		if spec.supercompression == SupercompressionZLIB {
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			if _, err := zw.Write(data); err != nil {
				return nil, fmt.Errorf("ktx2: zlib compress level %d: %w", i, err)
			}
			if err := zw.Close(); err != nil {
				return nil, fmt.Errorf("ktx2: zlib close level %d: %w", i, err)
			}
			encodedLevels[i] = zbuf.Bytes()
		} else {
			encodedLevels[i] = data
		}
	}

	dfd, kvd := spec.dfd, spec.kvd
	levelIndexOffset := uint64(HeaderSize)
	dfdOffset := levelIndexOffset + uint64(levelCount)*LevelIndexEntrySize
	kvdOffset := dfdOffset + uint64(len(dfd))
	if len(kvd) == 0 {
		kvdOffset = 0
	}

	dataCursor := dfdOffset + uint64(len(dfd)) + uint64(len(kvd))
	align := spec.format.levelAlignment()
	if spec.supercompression != SupercompressionNone {
		// Per KTX2 spec §3.6, supercompressed levels require no padding (alignment 1).
		align = 1
	}

	levels := make([]LevelIndex, levelCount)
	// KTX2 spec §3.6 stores mip levels from smallest (levelCount-1) to largest (0).
	for lvl := levelCount - 1; lvl >= 0; lvl-- {
		dataCursor = alignUp(dataCursor, align)
		n := uint64(len(encodedLevels[lvl]))
		levels[lvl] = LevelIndex{
			ByteOffset:             dataCursor,
			ByteLength:             n,
			UncompressedByteLength: uncompressedLens[lvl],
		}
		dataCursor += n
	}

	out := make([]byte, dataCursor)

	// 1. Magic identifier (12 bytes)
	copy(out[0:12], Identifier[:])

	// 2. Header + Index (68 bytes, offsets 12..79)
	binary.LittleEndian.PutUint32(out[12:16], spec.vkFormat)
	binary.LittleEndian.PutUint32(out[16:20], spec.typeSize)
	binary.LittleEndian.PutUint32(out[20:24], uint32(spec.width))
	binary.LittleEndian.PutUint32(out[24:28], uint32(spec.height))
	binary.LittleEndian.PutUint32(out[28:32], 0)                   // pixelDepth = 0 (2D or cubemap)
	binary.LittleEndian.PutUint32(out[32:36], uint32(spec.layers)) // 0 for a texture that is not an array
	binary.LittleEndian.PutUint32(out[36:40], uint32(spec.faces))
	binary.LittleEndian.PutUint32(out[40:44], uint32(levelCount))
	binary.LittleEndian.PutUint32(out[44:48], spec.supercompression)
	binary.LittleEndian.PutUint32(out[48:52], uint32(dfdOffset))
	binary.LittleEndian.PutUint32(out[52:56], uint32(len(dfd)))
	binary.LittleEndian.PutUint32(out[56:60], uint32(kvdOffset))
	binary.LittleEndian.PutUint32(out[60:64], uint32(len(kvd)))
	binary.LittleEndian.PutUint64(out[64:72], 0) // sgdByteOffset
	binary.LittleEndian.PutUint64(out[72:80], 0) // sgdByteLength

	// 3. Level Index array
	for lvl, entry := range levels {
		off := int(levelIndexOffset) + lvl*LevelIndexEntrySize
		binary.LittleEndian.PutUint64(out[off+0:off+8], entry.ByteOffset)
		binary.LittleEndian.PutUint64(out[off+8:off+16], entry.ByteLength)
		binary.LittleEndian.PutUint64(out[off+16:off+24], entry.UncompressedByteLength)
	}

	// 4. DFD
	copy(out[dfdOffset:dfdOffset+uint64(len(dfd))], dfd)

	// 5. KVD
	if len(kvd) > 0 {
		copy(out[kvdOffset:kvdOffset+uint64(len(kvd))], kvd)
	}

	// 6. Level payloads (written at their precomputed aligned offsets)
	for lvl := levelCount - 1; lvl >= 0; lvl-- {
		entry := levels[lvl]
		copy(out[entry.ByteOffset:entry.ByteOffset+entry.ByteLength], encodedLevels[lvl])
	}

	return out, nil
}

func imageHasAlpha(img *image.NRGBA) bool {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := range h {
		row := y * img.Stride
		for x := range w {
			if img.Pix[row+x*4+3] != 255 {
				return true
			}
		}
	}
	return false
}

// EncodeWriter encodes img as KTX2 and writes it to w.
func EncodeWriter(w io.Writer, img image.Image, opts Options) error {
	data, err := Encode(img, opts)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// EncodeLevelsWriter encodes levels as KTX2, as EncodeLevels does, and writes it to w.
func EncodeLevelsWriter(w io.Writer, levels []image.Image, opts Options) error {
	data, err := EncodeLevels(levels, opts)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// EncodeFile reads a PNG or JPEG image from inPath and writes a KTX2 texture to outPath.
func EncodeFile(inPath, outPath string, opts Options) error {
	f, err := os.Open(inPath)
	if err != nil {
		return fmt.Errorf("ktx2: open %q: %w", inPath, err)
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return fmt.Errorf("ktx2: decode image %q: %w", inPath, err)
	}

	data, err := Encode(img, opts)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(outPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("ktx2: mkdir %q: %w", dir, err)
		}
	}
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return fmt.Errorf("ktx2: write %q: %w", outPath, err)
	}
	return nil
}

func encodeLevel(mip *image.NRGBA, format Format, srgb bool) []byte {
	switch format {
	case FormatBC1:
		return encodeBC1(mip)
	case FormatBC3:
		return encodeBC3(mip)
	case FormatBC4:
		return encodeBC4(mip)
	case FormatBC5:
		return encodeBC5(mip)
	case FormatEACR11:
		return encodeEACR11(mip)
	case FormatEACRG11:
		return encodeEACRG11(mip)
	case FormatBC7:
		return encodeBC7(mip)
	case FormatETC2:
		return encodeETC2RGB8(mip)
	case FormatETC2RGBA:
		return encodeETC2RGBA8(mip)
	case FormatASTC4x4:
		return encodeASTC4x4(mip)
	case FormatUASTC:
		return encodeUASTC(mip, srgb)
	default:
		w, h := mip.Bounds().Dx(), mip.Bounds().Dy()
		out := make([]byte, w*h*4)
		for y := range h {
			copy(out[y*w*4:(y+1)*w*4], mip.Pix[y*mip.Stride:y*mip.Stride+w*4])
		}
		return out
	}
}

func buildDFD(format Format, srgb, hasAlpha bool) []byte {
	// Linear data (normal, metallic-roughness, occlusion maps) carries no color primaries, as KTX2 and KHR_texture_basisu require; only sRGB color data is tagged BT.709.
	transfer, primaries := DFDTransferLinear, DFDPrimariesUnspecified
	if srgb {
		transfer, primaries = DFDTransferSRGB, DFDPrimariesBT709
	}

	var (
		colorModel uint8
		blockDim   [4]uint8
		bytesPlane [8]uint8
		samples    []DFDSample
	)

	switch format {
	case FormatBC1:
		colorModel = DFDModelBC1A
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 8
		// FormatBC1 is written as VK_FORMAT_BC1_RGBA_*, whose punch-through alpha KTX-Software's createDFDCompressed labels BC1A_ALPHAPRESENT; BC1A_COLOR belongs to the RGB-only vkFormats.
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelBC1AAlphaPresent, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatBC3:
		colorModel = DFDModelBC3
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelBC3Alpha, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
			{BitOffset: 64, BitLength: 63, ChannelType: DFDChannelBC3Color, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatBC4:
		colorModel = DFDModelBC4
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 8
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelBC4Data, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatBC5:
		colorModel = DFDModelBC5
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelBC5Red, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
			{BitOffset: 64, BitLength: 63, ChannelType: DFDChannelBC5Green, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatEACR11:
		colorModel = DFDModelETC2
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 8
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelETC2Red, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatEACRG11:
		colorModel = DFDModelETC2
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelETC2Red, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
			{BitOffset: 64, BitLength: 63, ChannelType: DFDChannelETC2Green, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatBC7:
		colorModel = DFDModelBC7
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 127, ChannelType: DFDChannelBC7Color, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatETC2:
		colorModel = DFDModelETC2
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 8
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelETC2Color, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatETC2RGBA:
		colorModel = DFDModelETC2
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 63, ChannelType: DFDChannelETC2Alpha, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
			{BitOffset: 64, BitLength: 63, ChannelType: DFDChannelETC2Color, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatASTC4x4:
		colorModel = DFDModelASTC
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 127, ChannelType: DFDChannelASTCData, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	case FormatUASTC:
		colorModel = DFDModelUASTC
		blockDim = [4]uint8{3, 3, 0, 0}
		bytesPlane[0] = 16
		ch := DFDChannelUASTCRGB
		if hasAlpha {
			ch = DFDChannelUASTCRGBA
		}
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 127, ChannelType: ch, SampleLower: 0, SampleUpper: 0xFFFFFFFF},
		}
	default: // FormatRGBA8
		colorModel = DFDModelRGBSDA
		blockDim = [4]uint8{0, 0, 0, 0}
		bytesPlane[0] = 4
		samples = []DFDSample{
			{BitOffset: 0, BitLength: 7, ChannelType: DFDChannelRGBSDARed, SampleLower: 0, SampleUpper: 255},
			{BitOffset: 8, BitLength: 7, ChannelType: DFDChannelRGBSDAGreen, SampleLower: 0, SampleUpper: 255},
			{BitOffset: 16, BitLength: 7, ChannelType: DFDChannelRGBSDABlue, SampleLower: 0, SampleUpper: 255},
			{BitOffset: 24, BitLength: 7, ChannelType: DFDChannelRGBSDAAlpha, SampleLower: 0, SampleUpper: 255},
		}
	}

	// The sRGB transfer function covers colour only, so for an sRGB vkFormat KTX-Software's createDFD qualifies the alpha sample (channel 15 in the RGBSDA, BC3 and ETC2 models) as linear, and ktx validate requires it.
	if srgb {
		for i := range samples {
			if samples[i].ChannelType == DFDChannelRGBSDAAlpha {
				samples[i].ChannelType |= DFDQualifierLinear
			}
		}
	}

	return writeDFD(colorModel, primaries, transfer, blockDim, bytesPlane, samples)
}

// writeDFD serializes a Khronos Basic Data Format Descriptor v1.3 block, prefixed by its total size, with the given color model, primaries, transfer function, texel block dimensions (each minus one), bytes per plane and samples.
func writeDFD(colorModel, primaries, transfer uint8, blockDim [4]uint8, bytesPlane [8]uint8, samples []DFDSample) []byte {
	blockSize := uint32(24 + 16*len(samples))
	totalSize := 4 + blockSize
	buf := make([]byte, totalSize)

	binary.LittleEndian.PutUint32(buf[0:4], totalSize)
	// Word 0: vendorId (bits 0..16) | descriptorType (bits 17..31)
	binary.LittleEndian.PutUint32(buf[4:8], (DFDVendorKhronos&0x1FFFF)|((DFDDescriptorBasicFormat&0x7FFF)<<17))
	// Word 1: versionNumber (bits 0..15) | descriptorBlockSize (bits 16..31)
	binary.LittleEndian.PutUint32(buf[8:12], (DFDVersionNumber&0xFFFF)|(blockSize<<16))
	// Word 2: colorModel, colorPrimaries, transferFunction, flags
	buf[12] = colorModel
	buf[13] = primaries
	buf[14] = transfer
	buf[15] = 0
	// Word 3: texelBlockDimension0..3
	copy(buf[16:20], blockDim[:])
	// Words 4..5: bytesPlane0..7
	copy(buf[20:28], bytesPlane[:])

	for i, s := range samples {
		off := 28 + i*16
		binary.LittleEndian.PutUint16(buf[off+0:off+2], s.BitOffset)
		buf[off+2] = s.BitLength
		buf[off+3] = s.ChannelType
		copy(buf[off+4:off+8], s.SamplePosition[:])
		binary.LittleEndian.PutUint32(buf[off+8:off+12], s.SampleLower)
		binary.LittleEndian.PutUint32(buf[off+12:off+16], s.SampleUpper)
	}
	return buf
}

func buildKVD(extra map[string]string) []byte {
	kv := make(map[string]string, len(extra)+2)
	kv["KTXorientation"] = "rd"
	kv["KTXwriter"] = "nsgo game tex"
	for k, v := range extra {
		if k != "" {
			kv[k] = v
		}
	}
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	// KTX2 spec §3.4 requires KVD entries to be sorted lexicographically by UTF-8 key bytes.
	sort.Strings(keys)

	var buf bytes.Buffer
	var lenBuf [4]byte
	for _, k := range keys {
		val := kv[k]
		term := 1 // string values end in one NUL, binary values in none
		if kvdBinaryKeys[k] {
			term = 0
		}
		entryLen := uint32(len(k) + 1 + len(val) + term)
		binary.LittleEndian.PutUint32(lenBuf[:], entryLen)
		buf.Write(lenBuf[:])
		buf.WriteString(k)
		buf.WriteByte(0)
		buf.WriteString(val)
		if term == 1 {
			buf.WriteByte(0)
		}
		if rem := int(entryLen % 4); rem != 0 {
			for range 4 - rem {
				buf.WriteByte(0)
			}
		}
	}
	return buf.Bytes()
}

func rangeInBounds(off, length uint64, total int) bool {
	uTotal := uint64(total)
	return off <= uTotal && length <= uTotal-off
}

// DecodeHeader parses the KTX2 identifier, header, and level index array.
func DecodeHeader(data []byte) (Header, []LevelIndex, error) {
	if len(data) < HeaderSize {
		return Header{}, nil, fmt.Errorf("ktx2: truncated file (%d bytes, need at least %d)", len(data), HeaderSize)
	}
	if !bytes.Equal(data[0:12], Identifier[:]) {
		return Header{}, nil, errors.New("ktx2: invalid KTX2 magic identifier")
	}

	h := Header{
		VkFormat:               binary.LittleEndian.Uint32(data[12:16]),
		TypeSize:               binary.LittleEndian.Uint32(data[16:20]),
		PixelWidth:             binary.LittleEndian.Uint32(data[20:24]),
		PixelHeight:            binary.LittleEndian.Uint32(data[24:28]),
		PixelDepth:             binary.LittleEndian.Uint32(data[28:32]),
		LayerCount:             binary.LittleEndian.Uint32(data[32:36]),
		FaceCount:              binary.LittleEndian.Uint32(data[36:40]),
		LevelCount:             binary.LittleEndian.Uint32(data[40:44]),
		SupercompressionScheme: binary.LittleEndian.Uint32(data[44:48]),
		DFDByteOffset:          binary.LittleEndian.Uint32(data[48:52]),
		DFDByteLength:          binary.LittleEndian.Uint32(data[52:56]),
		KVDByteOffset:          binary.LittleEndian.Uint32(data[56:60]),
		KVDByteLength:          binary.LittleEndian.Uint32(data[60:64]),
		SGDByteOffset:          binary.LittleEndian.Uint64(data[64:72]),
		SGDByteLength:          binary.LittleEndian.Uint64(data[72:80]),
	}

	lvlCount := int(h.LevelCount)
	if lvlCount == 0 {
		lvlCount = 1
	}
	if lvlCount > maxLevelCount {
		return Header{}, nil, fmt.Errorf("ktx2: levelCount %d exceeds maximum %d", h.LevelCount, maxLevelCount)
	}
	indexEnd := uint64(HeaderSize) + uint64(lvlCount)*LevelIndexEntrySize
	if uint64(len(data)) < indexEnd {
		return Header{}, nil, fmt.Errorf("ktx2: truncated level index (file %d bytes, need %d)", len(data), indexEnd)
	}

	levels := make([]LevelIndex, lvlCount)
	for i := range lvlCount {
		off := HeaderSize + i*LevelIndexEntrySize
		levels[i] = LevelIndex{
			ByteOffset:             binary.LittleEndian.Uint64(data[off+0 : off+8]),
			ByteLength:             binary.LittleEndian.Uint64(data[off+8 : off+16]),
			UncompressedByteLength: binary.LittleEndian.Uint64(data[off+16 : off+24]),
		}
	}
	return h, levels, nil
}

// ParseDFD decodes the Basic Data Format Descriptor block from raw DFD bytes.
func ParseDFD(dfdBytes []byte) (DFD, error) {
	if len(dfdBytes) < 28 {
		return DFD{}, fmt.Errorf("ktx2: truncated DFD (%d bytes)", len(dfdBytes))
	}
	totalSize := binary.LittleEndian.Uint32(dfdBytes[0:4])
	if uint64(totalSize) != uint64(len(dfdBytes)) {
		return DFD{}, fmt.Errorf("ktx2: DFD totalSize %d does not match byte length %d", totalSize, len(dfdBytes))
	}
	w0 := binary.LittleEndian.Uint32(dfdBytes[4:8])
	w1 := binary.LittleEndian.Uint32(dfdBytes[8:12])
	blockSize := w1 >> 16
	if blockSize < 24 || 4+uint64(blockSize) > uint64(totalSize) || (blockSize-24)%16 != 0 {
		return DFD{}, fmt.Errorf("ktx2: invalid DFD descriptorBlockSize %d", blockSize)
	}

	numSamples := int((blockSize - 24) / 16)
	samples := make([]DFDSample, numSamples)
	for i := range numSamples {
		off := 28 + i*16
		var pos [4]uint8
		copy(pos[:], dfdBytes[off+4:off+8])
		samples[i] = DFDSample{
			BitOffset:      binary.LittleEndian.Uint16(dfdBytes[off+0 : off+2]),
			BitLength:      dfdBytes[off+2],
			ChannelType:    dfdBytes[off+3],
			SamplePosition: pos,
			SampleLower:    binary.LittleEndian.Uint32(dfdBytes[off+8 : off+12]),
			SampleUpper:    binary.LittleEndian.Uint32(dfdBytes[off+12 : off+16]),
		}
	}

	var dim [4]uint8
	copy(dim[:], dfdBytes[16:20])
	var bp [8]uint8
	copy(bp[:], dfdBytes[20:28])

	return DFD{
		TotalSize:            totalSize,
		VendorID:             w0 & 0x1FFFF,
		DescriptorType:       (w0 >> 17) & 0x7FFF,
		VersionNumber:        w1 & 0xFFFF,
		DescriptorBlockSize:  blockSize,
		ColorModel:           dfdBytes[12],
		ColorPrimaries:       dfdBytes[13],
		TransferFunction:     dfdBytes[14],
		Flags:                dfdBytes[15],
		TexelBlockDimensions: dim,
		BytesPlane:           bp,
		Samples:              samples,
	}, nil
}

// DecodeKVD parses the Key/Value Data section of a KTX2 file and verifies lexicographical key order.
func DecodeKVD(kvdBytes []byte) (map[string][]byte, error) {
	out := make(map[string][]byte)
	pos := 0
	var prevKey string
	for pos < len(kvdBytes) {
		if pos+4 > len(kvdBytes) {
			return nil, errors.New("ktx2: truncated KVD entry length")
		}
		n64 := uint64(binary.LittleEndian.Uint32(kvdBytes[pos : pos+4]))
		pos += 4
		if n64 == 0 || n64 > uint64(len(kvdBytes)-pos) {
			return nil, fmt.Errorf("ktx2: invalid KVD entry length %d", n64)
		}
		n := int(n64)
		entry := kvdBytes[pos : pos+n]
		nul := bytes.IndexByte(entry, 0)
		if nul <= 0 {
			return nil, errors.New("ktx2: KVD entry missing NUL key terminator")
		}
		key := string(entry[:nul])
		if prevKey != "" && key <= prevKey {
			return nil, fmt.Errorf("ktx2: KVD keys not strictly sorted (%q after %q)", key, prevKey)
		}
		prevKey = key
		val := make([]byte, len(entry)-(nul+1))
		copy(val, entry[nul+1:])
		// A string value ends in one NUL terminator, which is dropped; any zero bytes before it are part of the value. A binary value the specification defines has no terminator and is kept byte for byte.
		if !kvdBinaryKeys[key] && len(val) > 0 && val[len(val)-1] == 0 {
			val = val[:len(val)-1]
		}
		out[key] = val

		pos += n
		if rem := n % 4; rem != 0 {
			pad := 4 - rem
			if pos+pad > len(kvdBytes) {
				return nil, errors.New("ktx2: truncated KVD padding")
			}
			pos += pad
		}
	}
	return out, nil
}

// Validate checks a KTX2 buffer for structural compliance (magic, header, DFD, KVD, SGD bounds, level index bounds, and mip level byte sizes).
func Validate(data []byte) error {
	h, levels, err := DecodeHeader(data)
	if err != nil {
		return err
	}
	if h.PixelWidth == 0 || h.PixelHeight == 0 {
		return fmt.Errorf("ktx2: invalid texture dimensions %dx%d", h.PixelWidth, h.PixelHeight)
	}
	if h.PixelWidth > maxTextureDimension || h.PixelHeight > maxTextureDimension {
		return fmt.Errorf("ktx2: texture dimensions %dx%d exceed maximum %d", h.PixelWidth, h.PixelHeight, maxTextureDimension)
	}
	if h.FaceCount != 1 && h.FaceCount != 6 {
		return fmt.Errorf("ktx2: faceCount %d must be 1 or 6", h.FaceCount)
	}
	if h.FaceCount == 6 && (h.PixelWidth != h.PixelHeight || h.PixelDepth != 0) {
		return fmt.Errorf("ktx2: cubemap faces must be square 2D images, not %dx%dx%d", h.PixelWidth, h.PixelHeight, h.PixelDepth)
	}
	if h.LayerCount > maxLayerCount {
		return fmt.Errorf("ktx2: layerCount %d exceeds maximum %d", h.LayerCount, maxLayerCount)
	}
	if maxMips := MipLevelCount(int(h.PixelWidth), int(h.PixelHeight)); len(levels) > maxMips {
		return fmt.Errorf("ktx2: levelCount %d exceeds max %d for %dx%d", len(levels), maxMips, h.PixelWidth, h.PixelHeight)
	}
	if h.DFDByteOffset == 0 || h.DFDByteLength == 0 {
		return errors.New("ktx2: missing DFD section")
	}
	if !rangeInBounds(uint64(h.DFDByteOffset), uint64(h.DFDByteLength), len(data)) {
		return errors.New("ktx2: DFD section out of bounds")
	}
	dfd, err := ParseDFD(data[h.DFDByteOffset : h.DFDByteOffset+h.DFDByteLength])
	if err != nil {
		return err
	}
	if dfd.VersionNumber != DFDVersionNumber {
		return fmt.Errorf("ktx2: unsupported DFD version %d", dfd.VersionNumber)
	}

	if h.KVDByteLength > 0 {
		if !rangeInBounds(uint64(h.KVDByteOffset), uint64(h.KVDByteLength), len(data)) {
			return errors.New("ktx2: KVD section out of bounds")
		}
		if _, err := DecodeKVD(data[h.KVDByteOffset : h.KVDByteOffset+h.KVDByteLength]); err != nil {
			return err
		}
	}
	if h.SGDByteLength > 0 {
		if !rangeInBounds(h.SGDByteOffset, h.SGDByteLength, len(data)) {
			return errors.New("ktx2: SGD section out of bounds")
		}
	}

	format, srgb, _, known := FormatFromHeaderDFD(h, dfd)
	if known && h.VkFormat != VkFormatUndefined {
		wantTransfer := DFDTransferLinear
		if srgb {
			wantTransfer = DFDTransferSRGB
		}
		if dfd.TransferFunction != wantTransfer {
			return fmt.Errorf("ktx2: DFD transfer function %d does not match vkFormat %d", dfd.TransferFunction, h.VkFormat)
		}
	}

	// Every level holds each layer's faces one after another.
	images := uint64(h.FaceCount) * uint64(max(h.LayerCount, 1))
	for lvl, entry := range levels {
		if !rangeInBounds(entry.ByteOffset, entry.ByteLength, len(data)) {
			return fmt.Errorf("ktx2: level %d payload out of bounds", lvl)
		}
		if known && format != FormatETC1S {
			w, ht := MipDimensions(int(h.PixelWidth), int(h.PixelHeight), lvl)
			wantBytes := uint64(format.LevelByteSize(w, ht)) * images
			switch h.SupercompressionScheme {
			case SupercompressionNone:
				if entry.ByteLength != wantBytes {
					return fmt.Errorf("ktx2: level %d byteLength=%d, want %d for %dx%d %s", lvl, entry.ByteLength, wantBytes, w, ht, format)
				}
				if align := format.levelAlignment(); entry.ByteOffset%align != 0 {
					return fmt.Errorf("ktx2: level %d byteOffset=%d is not aligned to %d", lvl, entry.ByteOffset, align)
				}
			case SupercompressionZstandard, SupercompressionZLIB:
				if entry.UncompressedByteLength != wantBytes {
					return fmt.Errorf("ktx2: level %d uncompressedByteLength=%d, want %d for %dx%d %s", lvl, entry.UncompressedByteLength, wantBytes, w, ht, format)
				}
			}
		}
	}
	return nil
}

// Decode parses, validates, and de-supercompresses a KTX2 v2.0 container of a 2D texture or a 2D texture array (layerCount > 0), whose levels then hold the image of every layer. Supports SupercompressionNone (0), SupercompressionBasisLZ (1), SupercompressionZstandard (2), and SupercompressionZLIB (3) across RGBA8, RGBA16F, RGBA32F, BC1, BC3, BC4, BC5, BC7, ETC2 RGB8/RGBA8, EAC R11/RG11, ASTC 4x4, Basis Universal UASTC 4x4, and BasisLZ/ETC1S. A Zstandard or ZLIB texture whose levels inflate to more than 256 MiB in total is refused from its header, before anything is decompressed. A cubemap is refused; read one with [DecodeCubemap].
func Decode(data []byte) (*Texture, error) {
	return decode(data, -1, 1)
}

// DecodeCubemap parses, validates, and de-supercompresses a KTX2 v2.0 cubemap (faceCount 6) as [Decode] does a 2D texture, in any format and supercompression Decode supports except BasisLZ/ETC1S. Each returned level holds its six faces one after another; read one face with [Texture.FaceData], [Texture.DecodeFaceRGBA] or [Texture.DecodeFaceFloat].
func DecodeCubemap(data []byte) (*Texture, error) {
	return decode(data, -1, 6)
}

// decode is Decode for a texture of faces faces (1 or 6), de-supercompressing only level only when only is not negative: the other levels keep their dimensions and no data, so DecodeRGBA neither inflates nor budgets levels it does not return.
func decode(data []byte, only, faces int) (*Texture, error) {
	if err := Validate(data); err != nil {
		return nil, err
	}
	h, levelEntries, err := DecodeHeader(data)
	if err != nil {
		return nil, err
	}
	if h.PixelDepth > 1 {
		return nil, fmt.Errorf("ktx2: 3D textures (pixelDepth=%d) are not supported", h.PixelDepth)
	}
	if int(h.FaceCount) != faces {
		if faces == 1 {
			return nil, fmt.Errorf("ktx2: cubemap/multi-face textures (faceCount=%d) are not supported by Decode (use DecodeCubemap)", h.FaceCount)
		}
		return nil, fmt.Errorf("ktx2: faceCount %d is not a cubemap", h.FaceCount)
	}
	if faces > 1 && h.LayerCount > 1 {
		return nil, fmt.Errorf("ktx2: cubemap arrays (layerCount=%d) are not supported", h.LayerCount)
	}

	dfd, err := ParseDFD(data[h.DFDByteOffset : h.DFDByteOffset+h.DFDByteLength])
	if err != nil {
		return nil, err
	}
	var kvd map[string][]byte
	if h.KVDByteLength > 0 {
		kvd, err = DecodeKVD(data[h.KVDByteOffset : h.KVDByteOffset+h.KVDByteLength])
		if err != nil {
			return nil, err
		}
	}
	var sgd []byte
	if h.SGDByteLength > 0 {
		sgd = slices.Clone(data[h.SGDByteOffset : h.SGDByteOffset+h.SGDByteLength])
	}

	format, srgb, hasAlpha, ok := FormatFromHeaderDFD(h, dfd)
	if !ok {
		return nil, fmt.Errorf("ktx2: unsupported texture format (vkFormat=%d, dfdColorModel=%d)", h.VkFormat, dfd.ColorModel)
	}
	if faces > 1 && format == FormatETC1S {
		return nil, errors.New("ktx2: BasisLZ/ETC1S cubemaps are not supported")
	}
	// Every level holds each layer's faces one after another.
	images := faces * max(1, int(h.LayerCount))

	if h.SupercompressionScheme == SupercompressionZstandard || h.SupercompressionScheme == SupercompressionZLIB {
		// Payloads copied from data are bounded by the file the caller already holds; inflated ones are bounded here, from the header, before any is decompressed.
		var total uint64
		for lvl := range levelEntries {
			if only >= 0 && lvl != only {
				continue
			}
			w, ht := MipDimensions(int(h.PixelWidth), int(h.PixelHeight), lvl)
			total += uint64(format.LevelByteSize(w, ht)) * uint64(images)
		}
		if total > maxDecodedTextureBytes {
			return nil, fmt.Errorf("ktx2: levels inflate to %d bytes, over the %d-byte texture limit", total, maxDecodedTextureBytes)
		}
	}

	levels := make([]Level, len(levelEntries))
	for lvl, entry := range levelEntries {
		w, ht := MipDimensions(int(h.PixelWidth), int(h.PixelHeight), lvl)
		if only >= 0 && lvl != only {
			levels[lvl] = Level{Width: w, Height: ht}
			continue
		}
		rawSlice := data[entry.ByteOffset : entry.ByteOffset+entry.ByteLength]

		var payload []byte
		switch h.SupercompressionScheme {
		case SupercompressionNone:
			payload = slices.Clone(rawSlice)
		case SupercompressionBasisLZ:
			if format != FormatETC1S {
				return nil, fmt.Errorf("ktx2: BasisLZ supercompression requires ETC1S DFD model, got %s", format)
			}
			payload = slices.Clone(rawSlice)
		case SupercompressionZstandard:
			want := uint64(format.LevelByteSize(w, ht)) * uint64(images)
			if want == 0 || want > maxUncompressedLevelBytes {
				return nil, fmt.Errorf("ktx2: level %d uncompressed size %d out of range", lvl, want)
			}
			dec, err := decompressZstd(rawSlice, want)
			if err != nil {
				return nil, fmt.Errorf("ktx2: level %d zstd: %w", lvl, err)
			}
			if uint64(len(dec)) != want {
				return nil, fmt.Errorf("ktx2: level %d zstd decoded %d bytes, want %d", lvl, len(dec), want)
			}
			payload = dec
		case SupercompressionZLIB:
			want := uint64(format.LevelByteSize(w, ht)) * uint64(images)
			if want == 0 || want > maxUncompressedLevelBytes {
				return nil, fmt.Errorf("ktx2: level %d uncompressed size %d out of range", lvl, want)
			}
			dec, err := decompressZLIB(rawSlice, want)
			if err != nil {
				return nil, fmt.Errorf("ktx2: level %d zlib: %w", lvl, err)
			}
			if uint64(len(dec)) != want {
				return nil, fmt.Errorf("ktx2: level %d zlib decoded %d bytes, want %d", lvl, len(dec), want)
			}
			payload = dec
		default:
			return nil, fmt.Errorf("ktx2: unsupported supercompression scheme %d", h.SupercompressionScheme)
		}

		levels[lvl] = Level{
			Width:  w,
			Height: ht,
			Data:   payload,
		}
	}

	var etc1sGD *basisLZGlobalData
	if format == FormatETC1S {
		if h.SupercompressionScheme != SupercompressionBasisLZ {
			return nil, fmt.Errorf("ktx2: ETC1S requires BasisLZ supercompression, got %d", h.SupercompressionScheme)
		}
		etc1sGD, err = parseBasisLZSGD(sgd, len(levels)*images, hasAlpha)
		if err != nil {
			return nil, err
		}
	}

	return &Texture{
		Header:   h,
		DFD:      dfd,
		KVD:      kvd,
		Format:   format,
		SRGB:     srgb,
		HasAlpha: hasAlpha,
		Width:    int(h.PixelWidth),
		Height:   int(h.PixelHeight),
		Faces:    faces,
		Layers:   int(h.LayerCount),
		Levels:   levels,
		SGD:      sgd,
		etc1s:    etc1sGD,
	}, nil
}

// ReadLevel returns the raw (on-disk) bytes and pixel dimensions for mip level (0 = base level); the bytes of a texture array's level hold every layer.
func ReadLevel(data []byte, level int) (raw []byte, width, height int, err error) {
	h, levels, err := DecodeHeader(data)
	if err != nil {
		return nil, 0, 0, err
	}
	if h.PixelWidth == 0 || h.PixelHeight == 0 {
		return nil, 0, 0, fmt.Errorf("ktx2: invalid texture dimensions %dx%d", h.PixelWidth, h.PixelHeight)
	}
	if level < 0 || level >= len(levels) {
		return nil, 0, 0, fmt.Errorf("ktx2: level %d out of range [0, %d)", level, len(levels))
	}
	entry := levels[level]
	if !rangeInBounds(entry.ByteOffset, entry.ByteLength, len(data)) {
		return nil, 0, 0, fmt.Errorf("ktx2: level %d out of bounds", level)
	}
	w, ht := MipDimensions(int(h.PixelWidth), int(h.PixelHeight), level)
	out := make([]byte, entry.ByteLength)
	copy(out, data[entry.ByteOffset:entry.ByteOffset+entry.ByteLength])
	return out, w, ht, nil
}

// DecodeLevelRGBA decodes mip level (0 = base) of the 2D texture t, of its layer 0 when t is a texture array, into *image.NRGBA, clamping a float format's linear channels to [0, 1]. A cubemap returns an error; decode its faces with [Texture.DecodeFaceRGBA].
func (t *Texture) DecodeLevelRGBA(level int) (*image.NRGBA, error) {
	return t.DecodeLayerRGBA(level, 0)
}

// DecodeLayerRGBA decodes mip level (0 = base) of layer (0 to [Texture.LayerCount] - 1) of t into *image.NRGBA.
func (t *Texture) DecodeLayerRGBA(level, layer int) (*image.NRGBA, error) {
	if t == nil {
		return nil, errors.New("ktx2: nil texture")
	}
	if t.faceCount() > 1 {
		return nil, errCubemapLevel
	}
	if level < 0 || level >= len(t.Levels) {
		return nil, fmt.Errorf("ktx2: level %d out of range [0, %d)", level, len(t.Levels))
	}
	if layer < 0 || layer >= t.LayerCount() {
		return nil, fmt.Errorf("ktx2: layer %d out of range [0, %d)", layer, t.LayerCount())
	}
	lvl := t.Levels[level]
	if err := checkRGBALevelSize(lvl.Width, lvl.Height); err != nil {
		return nil, err
	}
	if t.Format == FormatETC1S {
		return t.decodeETC1SImageRGBA(level, layer)
	}
	return decodeLevelToRGBA(t.Format, t.layerData(level, layer), lvl.Width, lvl.Height, t.SRGB)
}

// layerData returns the bytes of layer's image in level, or as many of them as the level holds, which decodeLevelToRGBA refuses as truncated. It does not apply to BasisLZ/ETC1S, whose images are variable-length slices.
func (t *Texture) layerData(level, layer int) []byte {
	lvl := t.Levels[level]
	n := t.Format.LevelByteSize(lvl.Width, lvl.Height)
	start := min(layer*n, len(lvl.Data))
	return lvl.Data[start:min(start+n, len(lvl.Data))]
}

// Transcode converts every mip level of t, with every layer of a texture array, to target format. When t.Format already equals target (and target is a concrete GPU/pixel format), level payloads are cloned directly without pixel decoding or re-encoding. For Basis Universal sources (UASTC and BasisLZ/ETC1S), block targets (ASTC 4x4, BC7, ETC2 RGB8/RGBA8, BC1, BC3) use direct block-to-block transcoders; other combinations fall back to decoding and re-encoding. Transcoding to another format refuses a texture whose levels would total more than 256 MiB in target, or any level larger than 8192x8192, before decoding anything.
func (t *Texture) Transcode(target Format) ([]Level, error) {
	if t == nil {
		return nil, errors.New("ktx2: nil texture")
	}
	if t.faceCount() > 1 {
		return nil, errCubemapLevel
	}
	target, err := validateTargetFormat(target)
	if err != nil {
		return nil, err
	}
	if t.Format == target {
		out := make([]Level, len(t.Levels))
		for i, lvl := range t.Levels {
			out[i] = Level{
				Width:  lvl.Width,
				Height: lvl.Height,
				Data:   slices.Clone(lvl.Data),
			}
		}
		return out, nil
	}

	var total uint64
	for i, lvl := range t.Levels {
		if err := checkRGBALevelSize(lvl.Width, lvl.Height); err != nil {
			return nil, fmt.Errorf("ktx2: transcode level %d: %w", i, err)
		}
		total += uint64(target.LevelByteSize(lvl.Width, lvl.Height)) * uint64(t.LayerCount())
	}
	if total > maxDecodedTextureBytes {
		return nil, fmt.Errorf("ktx2: transcode to %s produces %d bytes, over the %d-byte texture limit", target, total, maxDecodedTextureBytes)
	}
	out := make([]Level, len(t.Levels))
	for i := range t.Levels {
		level, err := t.TranscodeLevel(i, target)
		if err != nil {
			return nil, err
		}
		out[i] = level
	}
	return out, nil
}

// TranscodeLevel converts one mip level, with every layer of a texture array, allowing callers without parallel workers to spread a texture across several frames. It applies the same format and bounds checks as Transcode and uses the direct block-to-block transcoders for UASTC and BasisLZ/ETC1S when target allows.
func (t *Texture) TranscodeLevel(level int, target Format) (Level, error) {
	if t == nil {
		return Level{}, errors.New("ktx2: nil texture")
	}
	if t.faceCount() > 1 {
		return Level{}, errCubemapLevel
	}
	if level < 0 || level >= len(t.Levels) {
		return Level{}, fmt.Errorf("ktx2: transcode level %d out of range", level)
	}
	target, err := validateTargetFormat(target)
	if err != nil {
		return Level{}, err
	}
	lvl := t.Levels[level]
	if t.Format == target {
		return Level{Width: lvl.Width, Height: lvl.Height, Data: slices.Clone(lvl.Data)}, nil
	}
	if err := checkRGBALevelSize(lvl.Width, lvl.Height); err != nil {
		return Level{}, fmt.Errorf("ktx2: transcode level %d: %w", level, err)
	}
	if uint64(target.LevelByteSize(lvl.Width, lvl.Height))*uint64(t.LayerCount()) > maxDecodedTextureBytes {
		return Level{}, fmt.Errorf("ktx2: transcode level %d exceeds texture limit", level)
	}
	if canDirectTranscode(t.Format, target) {
		return t.transcodeLevelDirect(level, target)
	}
	var data []byte
	for layer := range t.LayerCount() {
		rgba, err := t.DecodeLayerRGBA(level, layer)
		if err != nil {
			return Level{}, fmt.Errorf("ktx2: transcode level %d: %w", level, err)
		}
		if layer == 0 {
			data = encodeLevel(rgba, target, t.SRGB)
		} else {
			data = append(data, encodeLevel(rgba, target, t.SRGB)...)
		}
	}
	return Level{Width: lvl.Width, Height: lvl.Height, Data: data}, nil
}

func decodeLevelToRGBA(format Format, raw []byte, w, ht int, srgb bool) (*image.NRGBA, error) {
	if format == FormatETC1S {
		return nil, errors.New("ktx2: BasisLZ/ETC1S decoding is not supported (use UASTC, BC1/BC3/BC4/BC5/BC7, ETC2, EAC, ASTC 4x4, or RGBA8)")
	}
	wantLen := format.LevelByteSize(w, ht)
	if len(raw) < wantLen {
		return nil, fmt.Errorf("ktx2: level truncated (%d bytes, need %d for %dx%d %s)", len(raw), wantLen, w, ht, format)
	}
	switch format {
	case FormatRGBA8:
		img := image.NewNRGBA(image.Rect(0, 0, w, ht))
		copy(img.Pix, raw[:w*ht*4])
		return img, nil
	case FormatBC1:
		return decodeBC1(raw, w, ht), nil
	case FormatBC3:
		return decodeBC3(raw, w, ht), nil
	case FormatBC4:
		return decodeBC4(raw, w, ht), nil
	case FormatBC5:
		return decodeBC5(raw, w, ht), nil
	case FormatEACR11:
		return decodeEACR11(raw, w, ht), nil
	case FormatEACRG11:
		return decodeEACRG11(raw, w, ht), nil
	case FormatBC7:
		return decodeBC7(raw, w, ht), nil
	case FormatETC2:
		return decodeETC2RGB8(raw, w, ht), nil
	case FormatETC2RGBA:
		return decodeETC2RGBA8(raw, w, ht), nil
	case FormatASTC4x4:
		return decodeASTC4x4(raw, w, ht, srgb)
	case FormatUASTC:
		return decodeUASTC(raw, w, ht, srgb), nil
	case FormatRGBA16F, FormatRGBA32F:
		return floatLevelToNRGBA(format, raw, w, ht), nil
	default:
		return nil, fmt.Errorf("ktx2: unsupported format %q", format)
	}
}

// DecodeRGBA decodes the specified mip level (0 = base) of a 2D KTX2 texture, of its layer 0 when it is a texture array, into *image.NRGBA. Supports RGBA8, RGBA16F and RGBA32F (clamped to [0, 1]), BC1, BC3, BC4, BC5, BC7, ETC2 RGB8/RGBA8, EAC R11/RG11, ASTC 4x4, Basis Universal UASTC 4x4, and BasisLZ/ETC1S with uncompressed, BasisLZ, Zstandard, or ZLIB supercompression.
func DecodeRGBA(data []byte, level int) (*image.NRGBA, error) {
	if level < 0 {
		return nil, fmt.Errorf("ktx2: level %d out of range", level)
	}
	// Refuse an oversized level from the header alone, before anything is decompressed, and decompress only the requested level.
	if h, levels, err := DecodeHeader(data); err == nil && level >= 0 && level < len(levels) {
		w, ht := MipDimensions(int(h.PixelWidth), int(h.PixelHeight), level)
		if err := checkRGBALevelSize(w, ht); err != nil {
			return nil, err
		}
	}
	tex, err := decode(data, level, 1)
	if err != nil {
		return nil, err
	}
	return tex.DecodeLevelRGBA(level)
}

// checkRGBALevelSize refuses a w x ht level whose RGBA image would exceed maxUncompressedLevelBytes, that is one larger than 8192x8192.
func checkRGBALevelSize(w, ht int) error {
	if w < 0 || ht < 0 {
		return fmt.Errorf("ktx2: invalid level dimensions %dx%d", w, ht)
	}
	if n := uint64(w) * uint64(ht) * 4; n > maxUncompressedLevelBytes {
		return fmt.Errorf("ktx2: %dx%d level decodes to %d RGBA bytes, over the %d-byte limit", w, ht, n, maxUncompressedLevelBytes)
	}
	return nil
}

func alignUp(v, align uint64) uint64 {
	if align <= 1 {
		return v
	}
	rem := v % align
	if rem == 0 {
		return v
	}
	return v + (align - rem)
}
