package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// MaxTintColors is the number of regions a [TintMaskFeature] recolours, one per channel of its mask: red, green, blue and alpha.
const MaxTintColors = 4

// MaterialTintUniformSize is the byte size of the tint colour uniform [EncodeTintColors] writes: one vec4 per region, its RGB the linear tint colour.
const MaterialTintUniformSize = 16 * MaxTintColors

// TintMaskFeature recolours regions of the base colour at runtime, for team colours, dyes, paint and character customisation, from one channel-packed mask and up to four colours instead of one recoloured texture per palette.
//
// Channel i of the mask (red, green, blue, alpha; linear, sample it with an RGBA8 unorm texture) weights how much Colors[i] tints a texel: the base colour's RGB is multiplied by the product over the regions of lerp(1, Colors[i], mask_i), written 1 + mask_i * (Colors[i] - 1) so white colours leave it exactly unchanged, before alpha testing and lighting ([ApplyTintMask], apply_tint_mask in [TintMaskWGSL]). Author the base colour greyscale where the mask is set. A mask image without an alpha channel reads alpha 1, so its fourth colour then tints every texel: leave Colors[3] white or author an RGBA mask.
//
// [GPUMaterial] shades it in [MaterialWGSL] and every variant [NewMaterialPipeline], [NewMaterialIBLPipeline] and the lightmapped pipelines build from [MaterialBindingsWGSL]; [GPUExtendedMaterial] does not. [GPUMaterial.Update] changes Colors without rebuilding the bind group.
type TintMaskFeature struct {
	// Texture is the RGBA mask; nil tints nothing.
	Texture *GPUTexture
	// Sampler samples Texture; nil uses [MaterialDefaults.Sampler].
	Sampler *GPUSampler
	// Colors are the linear RGB tint colours of the four regions, each channel in [0, 1]. The zero value is black; [WhiteTintColors] leaves every region untinted.
	Colors [MaxTintColors][3]float32
}

// WhiteTintColors returns tint colours that leave every region of a [TintMaskFeature] untinted.
func WhiteTintColors() [MaxTintColors][3]float32 {
	return [MaxTintColors][3]float32{{1, 1, 1}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1}}
}

// validate reports an error wrapping [ErrInvalidMaterial] when a colour channel is not finite in [0, 1] or a handle is not valid.
func (f *TintMaskFeature) validate() error {
	for i, c := range f.Colors {
		for j, v := range c {
			if !finite(v) || v < 0 || v > 1 {
				return fmt.Errorf("%w: tint mask Colors[%d][%d] = %v must be finite in [0, 1]", ErrInvalidMaterial, i, j, v)
			}
		}
	}
	return validFeatureHandles(f.Texture, f.Sampler, "tint mask")
}

// ApplyTintMask returns base, a linear RGB base colour, multiplied by the tint of each region: the product over i of 1 + mask[i] * (colors[i] - 1), with each mask weight clamped to [0, 1]. It is the CPU reference of apply_tint_mask in [TintMaskWGSL], evaluated in the same float32 order, so white colours return base exactly.
func ApplyTintMask(base math3d.Vec3, mask [MaxTintColors]float32, colors [MaxTintColors][3]float32) math3d.Vec3 {
	f := [3]float32{1, 1, 1}
	for i, c := range colors {
		m := mask[i]
		if !(m > 0) {
			m = 0
		} else if m > 1 {
			m = 1
		}
		for ch := range f {
			// The explicit conversion rounds the product before the sum, so no fused multiply-add changes the result between architectures.
			f[ch] *= 1 + float32(m*(c[ch]-1))
		}
	}
	return math3d.Vec3{X: base.X * f[0], Y: base.Y * f[1], Z: base.Z * f[2]}
}

// EncodeTintColors writes colors into dst as the [MaterialTintUniformSize]-byte uniform block apply_tint_mask's callers read (four vec4s, RGB the colour and W zero) and returns dst[:MaterialTintUniformSize] without allocating. A channel that is not finite encodes as 1, so NaN and Inf never reach the GPU and leave that channel untinted. It panics if len(dst) < MaterialTintUniformSize.
func EncodeTintColors(dst []byte, colors [MaxTintColors][3]float32) []byte {
	if len(dst) < MaterialTintUniformSize {
		panic("render3d: EncodeTintColors: dst shorter than MaterialTintUniformSize")
	}
	dst = dst[:MaterialTintUniformSize]
	for i, c := range colors {
		for ch, v := range c {
			if !finite(v) {
				v = 1
			}
			binary.LittleEndian.PutUint32(dst[16*i+4*ch:], math.Float32bits(v))
		}
		binary.LittleEndian.PutUint32(dst[16*i+12:], 0)
	}
	return dst
}

// TintMaskWGSL declares apply_tint_mask(base, mask, c0, c1, c2, c3), which returns the linear RGB base colour tinted by a [TintMaskFeature]: base times the product over the regions of 1 + mask_i * (c_i - 1), mask clamped to [0, 1], matching [ApplyTintMask].
const TintMaskWGSL = `
fn apply_tint_mask(base: vec3<f32>, mask: vec4<f32>, c0: vec3<f32>, c1: vec3<f32>, c2: vec3<f32>, c3: vec3<f32>) -> vec3<f32> {
	let m = clamp(mask, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec4<f32>(1.0, 1.0, 1.0, 1.0));
	let one = vec3<f32>(1.0, 1.0, 1.0);
	let f = (one + m.x * (c0 - one)) * (one + m.y * (c1 - one)) * (one + m.z * (c2 - one)) * (one + m.w * (c3 - one));
	return base * f;
}
`
