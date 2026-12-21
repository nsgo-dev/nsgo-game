package ktx2

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
)

// maxHalf is the largest finite IEEE 754 binary16 value.
const maxHalf = 65504

// FloatImage is a linear floating-point RGBA image: Pix holds Width*Height texels in row-major order, four float32 channels (R, G, B, A) each.
type FloatImage struct {
	Width  int
	Height int
	Pix    []float32
}

// NewFloatImage returns a zeroed width x height [FloatImage].
func NewFloatImage(width, height int) *FloatImage {
	return &FloatImage{Width: width, Height: height, Pix: make([]float32, width*height*4)}
}

// FloatOptions configures [EncodeFloat] and [EncodeFloatCubemap].
type FloatOptions struct {
	// Format is [FormatRGBA16F] (the default) or [FormatRGBA32F].
	Format Format
	// Supercompression selects an optional KTX2 supercompression scheme (SupercompressionNone default, or SupercompressionZLIB).
	Supercompression uint32
	// KVD adds optional key/value metadata pairs to the KTX2 Key/Value Data section. Standard keys KTXorientation and KTXwriter are populated automatically if absent.
	KVD map[string]string
}

// EncodeFloat encodes levels, the mip chain of a linear float 2D texture from its base level, as a KTX2 v2.0 file in opts.Format. Level i must measure [MipDimensions] of the base level at i, and every channel must be finite; RGBA16F saturates magnitudes above 65504, the largest finite half float.
func EncodeFloat(levels []*FloatImage, opts FloatOptions) ([]byte, error) {
	faces := make([][]*FloatImage, len(levels))
	for i, img := range levels {
		faces[i] = []*FloatImage{img}
	}
	return encodeFloat(faces, opts)
}

// EncodeFloatCubemap encodes levels, the mip chain of a linear float cubemap from its base level, as a KTX2 v2.0 cubemap (faceCount 6) in opts.Format, each level's faces in +X, -X, +Y, -Y, +Z, -Z order. The base faces must be square, level i must measure [MipDimensions] of the base level at i, and every channel must be finite; RGBA16F saturates magnitudes above 65504, the largest finite half float.
func EncodeFloatCubemap(levels [][6]*FloatImage, opts FloatOptions) ([]byte, error) {
	faces := make([][]*FloatImage, len(levels))
	for i := range levels {
		faces[i] = levels[i][:]
	}
	return encodeFloat(faces, opts)
}

func encodeFloat(levels [][]*FloatImage, opts FloatOptions) ([]byte, error) {
	format := opts.Format
	if format == "" {
		format = FormatRGBA16F
	}
	if !format.IsFloat() {
		return nil, fmt.Errorf("ktx2: EncodeFloat format %s is not a float format (want rgba16f or rgba32f)", format)
	}
	vkFmt, err := format.VkFormat(false)
	if err != nil {
		return nil, err
	}
	if len(levels) == 0 || len(levels[0]) == 0 || levels[0][0] == nil {
		return nil, errors.New("ktx2: no levels to encode")
	}
	faces := len(levels[0])
	w, h := levels[0][0].Width, levels[0][0].Height
	if w <= 0 || h <= 0 || w > maxTextureDimension || h > maxTextureDimension {
		return nil, fmt.Errorf("ktx2: invalid image dimensions %dx%d", w, h)
	}
	if faces == 6 && w != h {
		return nil, fmt.Errorf("ktx2: cubemap faces must be square, not %dx%d", w, h)
	}
	if maxMips := MipLevelCount(w, h); len(levels) > maxMips {
		return nil, fmt.Errorf("ktx2: %d levels exceed the %d a %dx%d texture has", len(levels), maxMips, w, h)
	}
	var total uint64
	for lvl := range levels {
		lw, lh := MipDimensions(w, h, lvl)
		total += uint64(format.LevelByteSize(lw, lh)) * uint64(faces)
	}
	if total > maxDecodedTextureBytes {
		return nil, fmt.Errorf("ktx2: levels total %d bytes, over the %d-byte texture limit", total, maxDecodedTextureBytes)
	}

	raw := make([][]byte, len(levels))
	for lvl, imgs := range levels {
		lw, lh := MipDimensions(w, h, lvl)
		faceBytes := format.LevelByteSize(lw, lh)
		data := make([]byte, faceBytes*faces)
		for face, img := range imgs {
			if img == nil || img.Width != lw || img.Height != lh || len(img.Pix) != lw*lh*4 {
				return nil, fmt.Errorf("ktx2: level %d face %d must be a %dx%d image with %d channels", lvl, face, lw, lh, lw*lh*4)
			}
			if err := putFloatTexels(data[face*faceBytes:(face+1)*faceBytes], format, img.Pix); err != nil {
				return nil, fmt.Errorf("ktx2: level %d face %d: %w", lvl, face, err)
			}
		}
		raw[lvl] = data
	}
	return assembleContainer(containerSpec{
		format:           format,
		vkFormat:         vkFmt,
		typeSize:         uint32(format.BlockBytes() / 4), // the byte size of one channel
		width:            w,
		height:           h,
		faces:            faces,
		supercompression: opts.Supercompression,
		dfd:              buildFloatDFD(format),
		kvd:              buildKVD(opts.KVD),
	}, raw)
}

// putFloatTexels writes the channels in pix to dst in format, little-endian.
func putFloatTexels(dst []byte, format Format, pix []float32) error {
	for i, v := range pix {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("texel %d channel %d is %v, not finite", i/4, i%4, v)
		}
		if format == FormatRGBA16F {
			binary.LittleEndian.PutUint16(dst[i*2:], float32ToHalf(v))
		} else {
			binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
		}
	}
	return nil
}

// buildFloatDFD returns the Basic Data Format Descriptor of a linear signed-float RGBA format, as the KTX-Software tools write it for VK_FORMAT_R16G16B16A16_SFLOAT and VK_FORMAT_R32G32B32A32_SFLOAT.
func buildFloatDFD(format Format) []byte {
	bits := format.BlockBytes() * 2 // bits per channel: 16 or 32
	const (
		floatMinusOne = 0xBF800000 // sampleLower of a float channel: -1.0 as binary32
		floatOne      = 0x3F800000 // sampleUpper of a float channel: 1.0 as binary32
	)
	channels := []uint8{DFDChannelRGBSDARed, DFDChannelRGBSDAGreen, DFDChannelRGBSDABlue, DFDChannelRGBSDAAlpha}
	samples := make([]DFDSample, len(channels))
	for i, ch := range channels {
		samples[i] = DFDSample{
			BitOffset:   uint16(i * bits),
			BitLength:   uint8(bits - 1),
			ChannelType: ch | DFDSampleFloat | DFDSampleSigned,
			SampleLower: floatMinusOne,
			SampleUpper: floatOne,
		}
	}
	var bytesPlane [8]uint8
	bytesPlane[0] = uint8(format.BlockBytes())
	return writeDFD(DFDModelRGBSDA, DFDPrimariesBT709, DFDTransferLinear, [4]uint8{}, bytesPlane, samples)
}

// FaceData returns the de-supercompressed bytes of face (0 for a 2D texture; 0 to 5 in +X, -X, +Y, -Y, +Z, -Z order for a cubemap) at mip level of t, sharing t's memory. It fails for BasisLZ/ETC1S, whose levels are not split by face.
func (t *Texture) FaceData(level, face int) ([]byte, error) {
	if t == nil {
		return nil, errors.New("ktx2: nil texture")
	}
	if level < 0 || level >= len(t.Levels) {
		return nil, fmt.Errorf("ktx2: level %d out of range [0, %d)", level, len(t.Levels))
	}
	if face < 0 || face >= t.faceCount() {
		return nil, fmt.Errorf("ktx2: face %d out of range [0, %d)", face, t.faceCount())
	}
	if t.Format == FormatETC1S {
		return nil, errors.New("ktx2: BasisLZ/ETC1S levels are not split by face")
	}
	lvl := t.Levels[level]
	n := t.Format.LevelByteSize(lvl.Width, lvl.Height)
	if len(lvl.Data) < n*t.faceCount() {
		return nil, fmt.Errorf("ktx2: level %d holds %d bytes, need %d for %d %dx%d %s faces", level, len(lvl.Data), n*t.faceCount(), t.faceCount(), lvl.Width, lvl.Height, t.Format)
	}
	return lvl.Data[face*n : (face+1)*n], nil
}

// DecodeFaceRGBA decodes face (0 for a 2D texture) at mip level of t into *image.NRGBA as [Texture.DecodeLevelRGBA] decodes a whole 2D level, clamping a float format's linear channels to [0, 1].
func (t *Texture) DecodeFaceRGBA(level, face int) (*image.NRGBA, error) {
	if t != nil && t.faceCount() == 1 && face == 0 {
		return t.DecodeLevelRGBA(level)
	}
	raw, err := t.FaceData(level, face)
	if err != nil {
		return nil, err
	}
	lvl := t.Levels[level]
	if err := checkRGBALevelSize(lvl.Width, lvl.Height); err != nil {
		return nil, err
	}
	return decodeLevelToRGBA(t.Format, raw, lvl.Width, lvl.Height, t.SRGB)
}

// DecodeFaceFloat decodes face (0 for a 2D texture) at mip level of an RGBA16F or RGBA32F texture t into a linear [FloatImage], exactly.
func (t *Texture) DecodeFaceFloat(level, face int) (*FloatImage, error) {
	raw, err := t.FaceData(level, face)
	if err != nil {
		return nil, err
	}
	if !t.Format.IsFloat() {
		return nil, fmt.Errorf("ktx2: %s is not a float format", t.Format)
	}
	lvl := t.Levels[level]
	img := NewFloatImage(lvl.Width, lvl.Height)
	for i := range img.Pix {
		img.Pix[i] = floatChannel(t.Format, raw, i)
	}
	return img, nil
}

// floatChannel returns channel i of float-format texel data raw.
func floatChannel(format Format, raw []byte, i int) float32 {
	if format == FormatRGBA16F {
		return halfToFloat32(binary.LittleEndian.Uint16(raw[i*2:]))
	}
	return math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
}

// floatLevelToNRGBA converts a w x ht float-format level to 8-bit RGBA, clamping each linear channel to [0, 1].
func floatLevelToNRGBA(format Format, raw []byte, w, ht int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, ht))
	for i := range w * ht * 4 {
		v := float64(floatChannel(format, raw, i))
		if !(v > 0) {
			img.Pix[i] = 0
			continue
		}
		img.Pix[i] = uint8(math.Round(min(v, 1) * 255))
	}
	return img
}

// float32ToHalf converts a finite float32 to IEEE 754 binary16 with round-to-nearest-even, saturating magnitudes at or above 65504 to the largest finite half float so no texel becomes infinite.
func float32ToHalf(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16(bits>>16) & 0x8000
	a := math.Abs(float64(f))
	if a == 0 {
		return sign
	}
	if a >= maxHalf {
		return sign | 0x7BFF
	}
	exp := int((bits>>23)&0xFF) - 127 + 15
	mant := bits & 0x007FFFFF
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		mant |= 0x00800000
		shift := uint(14 - exp)
		half := uint16(mant >> shift)
		roundBit := uint32(1) << (shift - 1)
		if (mant&roundBit) != 0 && ((mant&(roundBit-1)) != 0 || (half&1) != 0) {
			half++
		}
		return sign | half
	}
	half := uint16(exp<<10) | uint16(mant>>13)
	if (mant&0x1000) != 0 && ((mant&0x0FFF) != 0 || (half&1) != 0) {
		half++
		if half >= 0x7C00 {
			half = 0x7BFF
		}
	}
	return sign | half
}

// halfToFloat32 converts an IEEE 754 binary16 bit pattern to float32 exactly.
func halfToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1F
	mant := uint32(h & 0x03FF)
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		// Subnormal binary16: normalize into binary32.
		e := int32(-14)
		for mant&0x0400 == 0 {
			mant <<= 1
			e--
		}
		mant &= 0x03FF
		return math.Float32frombits(sign | uint32(e+127)<<23 | mant<<13)
	case 31:
		return math.Float32frombits(sign | 0x7F800000 | mant<<13)
	default:
		return math.Float32frombits(sign | (exp+127-15)<<23 | mant<<13)
	}
}
