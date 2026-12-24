package scenemodel

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// A part whose sheen or subsurface samples textures, whose base color has a tint mask, or that has a specular layer (Material.HasSpecularLayer), draws with the lobe-mapped variant of its feature pipeline, which adds one texture array and its sampler after the feature uniform: @group(3) @binding(9) and (10), or (14) and (15) next to a normal map. One array keeps the lit fragment stage within WebGPU's 16 sampled textures per stage, which the normal-mapped feature variant with lit decals already nearly fills, and the variant is compiled only for parts that need it, so other feature parts keep their bindings and cost.

// The lobe textures of a Material, in the order lobeTextures returns them.
const (
	lobeTexSheenColor = iota
	lobeTexSheenRoughness
	lobeTexSubsurface
	lobeTexSubsurfaceColor
	lobeTexThickness
	lobeTexTintMask
	lobeTexSpecular
	lobeTexSpecularColor
	lobeTexIridescence
	lobeTexIridescenceThickness
	lobeTexCount
)

// The layers of a lobe map array, each RGBA8 sRGB so color sits in RGB and linear data in alpha: sheen color and roughness, subsurface color and amount, thickness in alpha, the tint mask, whose linear red, green and blue are stored sRGB encoded (lobeMaskSRGB) so the array's decoding gives them back, specular color and factor, the iridescence factor in alpha and the iridescence thickness in alpha.
const (
	lobeLayerSheen = iota
	lobeLayerSubsurface
	lobeLayerThickness
	lobeLayerTint
	lobeLayerSpecular
	lobeLayerIridescence
	lobeLayerIridescenceThickness
	lobeLayerCount
)

// lobeTextures returns the sheen color, sheen roughness, subsurface, subsurface color, thickness, tint mask, specular, specular color, iridescence and iridescence thickness textures Renderer samples for m: those of the lobes m shades on its feature pipeline and its tint mask, nil for the rest. A thickness map only matters to a solid subsurface, and the specular and iridescence maps only to a part with a specular layer (drawsSpecularLayer), the specular ones with Specular.Enabled and the iridescence ones with a film.
func lobeTextures(m *Material) [lobeTexCount]*Texture {
	var ts [lobeTexCount]*Texture
	if !drawsFeatures(m) {
		return ts
	}
	if (render3d.MaterialLobeUniform{Sheen: m.Sheen}).Enabled() {
		ts[lobeTexSheenColor], ts[lobeTexSheenRoughness] = m.SheenColorTexture, m.SheenRoughnessTexture
	}
	if (render3d.MaterialLobeUniform{Subsurface: m.Subsurface}).Enabled() {
		ts[lobeTexSubsurface], ts[lobeTexSubsurfaceColor] = m.SubsurfaceTexture, m.SubsurfaceColorTexture
		if r := m.Subsurface.Radius; r > 0 && r <= math.MaxFloat32 {
			ts[lobeTexThickness] = m.ThicknessTexture
		}
	}
	ts[lobeTexTintMask] = m.TintMaskTexture
	if drawsSpecularLayer(m) {
		if m.Specular.Enabled {
			ts[lobeTexSpecular], ts[lobeTexSpecularColor] = m.SpecularTexture, m.SpecularColorTexture
		}
		if hasFilm(m) {
			ts[lobeTexIridescence], ts[lobeTexIridescenceThickness] = m.IridescenceTexture, m.IridescenceThicknessTexture
		}
	}
	return ts
}

// drawsSpecularLayer reports whether Renderer draws m with the specular-layer variant of its lobe-mapped feature pipeline: the gate between the pipelines that know KHR_materials_specular and KHR_materials_iridescence and those that do not, so a part without a specular layer keeps the shader, uniform layout and output it has without the extensions.
func drawsSpecularLayer(m *Material) bool {
	return drawsFeatures(m) && hasSpecularLayer(m)
}

// drawsLobeMaps reports whether Renderer draws m with the lobe-mapped feature pipeline: with lobe textures, or with a specular layer, whose variant always binds a lobe map array.
func drawsLobeMaps(m *Material) bool {
	if drawsSpecularLayer(m) {
		return true
	}
	for _, t := range lobeTextures(m) {
		if t != nil {
			return true
		}
	}
	return false
}

// lobeMapArray is the texture array of a lobe-mapped material: its layers, the sampler of its first source texture, and which layer each lobe reads.
type lobeMapArray struct {
	tex     *gpu.Texture
	sampler *sharedSampler
	// layers is each lobe's layer plus one, 0 when the lobe has no map, as SceneMaterialFeatures.subsurface_radius.yzw carries the sheen, subsurface and thickness layers, backlight.w the tint mask's, and spec_layer.params.yzw the specular, iridescence and iridescence thickness layers.
	layers [lobeLayerCount]float32
	bytes  uint64
	// specularLayer is set for a material drawn with the specular-layer variant (drawsSpecularLayer), whose feature uniform carries its SpecularLayerUniform.
	specularLayer bool
}

// lobeLayerSources returns which layer each lobe texture of ts goes to, -1 for none, and how many layers the array has.
func lobeLayerSources(ts [lobeTexCount]*Texture) (layers [lobeLayerCount]int, n int) {
	present := [lobeLayerCount]bool{
		lobeLayerSheen:                ts[lobeTexSheenColor] != nil || ts[lobeTexSheenRoughness] != nil,
		lobeLayerSubsurface:           ts[lobeTexSubsurface] != nil || ts[lobeTexSubsurfaceColor] != nil,
		lobeLayerThickness:            ts[lobeTexThickness] != nil,
		lobeLayerTint:                 ts[lobeTexTintMask] != nil,
		lobeLayerSpecular:             ts[lobeTexSpecular] != nil || ts[lobeTexSpecularColor] != nil,
		lobeLayerIridescence:          ts[lobeTexIridescence] != nil,
		lobeLayerIridescenceThickness: ts[lobeTexIridescenceThickness] != nil,
	}
	for i, p := range present {
		layers[i] = -1
		if p {
			layers[i] = n
			n++
		}
	}
	return layers, n
}

// createLobeMaps packs m's lobe textures into one array, resampling each to the largest width and height among them (halved until the device takes it), and acquires the sampler of the first. It returns nil when m has none, except that a material with a specular layer, whose pipeline always binds an array, gets one white 1 by 1 layer that no lobe reads.
func (r *Renderer) createLobeMaps(obj string, m *Material) (*lobeMapArray, error) {
	ts := lobeTextures(m)
	layerOf, n := lobeLayerSources(ts)
	specLayer := drawsSpecularLayer(m)
	if n == 0 && !specLayer {
		return nil, nil
	}
	var imgs [lobeTexCount]image.Image
	var first *Texture
	w, h, mips, layerCount := 1, 1, false, max(n, 1)
	for i, t := range ts {
		if t == nil {
			continue
		}
		img := t.Image
		if img == nil && t.KTX2 != nil {
			dec, err := ktx2.DecodeRGBA(t.KTX2.Bytes, 0)
			if err != nil {
				return nil, fmt.Errorf("scenemodel: object %q texture %s: decode KTX2: %w", obj, t.Name, err)
			}
			img = dec
		}
		if img == nil || img.Bounds().Empty() {
			return nil, fmt.Errorf("scenemodel: object %q texture %s: no image", obj, t.Name)
		}
		imgs[i] = img
		w, h = max(w, img.Bounds().Dx()), max(h, img.Bounds().Dy())
		mips = mips || t.Mipmaps
		if first == nil {
			first = t
		}
	}
	if maxSide := int(r.dev.Limits().MaxTextureDimension2D); maxSide > 0 {
		for w > maxSide || h > maxSide {
			w, h = max(w/2, 1), max(h/2, 1)
		}
	}
	layers := make([][]byte, layerCount)
	for i := range layers {
		layers[i] = make([]byte, w*h*4)
		for j := range layers[i] {
			layers[i][j] = 255
		}
	}
	// copyChannel writes channel src of image i, resampled, into channel dst of layer l.
	copyChannel := func(i, l, src, dst int) {
		if imgs[i] == nil {
			return
		}
		pix := lobeMapPixels(imgs[i], w, h)
		out := layers[l]
		for p := 0; p < len(out); p += 4 {
			out[p+dst] = pix[p+src]
		}
	}
	if l := layerOf[lobeLayerSheen]; l >= 0 {
		copyChannel(lobeTexSheenColor, l, 0, 0)
		copyChannel(lobeTexSheenColor, l, 1, 1)
		copyChannel(lobeTexSheenColor, l, 2, 2)
		copyChannel(lobeTexSheenRoughness, l, 3, 3)
	}
	if l := layerOf[lobeLayerSubsurface]; l >= 0 {
		copyChannel(lobeTexSubsurfaceColor, l, 0, 0)
		copyChannel(lobeTexSubsurfaceColor, l, 1, 1)
		copyChannel(lobeTexSubsurfaceColor, l, 2, 2)
		copyChannel(lobeTexSubsurface, l, 3, 3)
	}
	if l := layerOf[lobeLayerThickness]; l >= 0 {
		copyChannel(lobeTexThickness, l, 1, 3)
	}
	if l := layerOf[lobeLayerTint]; l >= 0 {
		for c := range 4 {
			copyChannel(lobeTexTintMask, l, c, c)
		}
	}
	if l := layerOf[lobeLayerSpecular]; l >= 0 {
		copyChannel(lobeTexSpecularColor, l, 0, 0)
		copyChannel(lobeTexSpecularColor, l, 1, 1)
		copyChannel(lobeTexSpecularColor, l, 2, 2)
		copyChannel(lobeTexSpecular, l, 3, 3)
	}
	if l := layerOf[lobeLayerIridescence]; l >= 0 {
		copyChannel(lobeTexIridescence, l, 0, 3)
	}
	if l := layerOf[lobeLayerIridescenceThickness]; l >= 0 {
		copyChannel(lobeTexIridescenceThickness, l, 1, 3)
	}
	levels := uint32(1)
	if mips {
		levels = gpu.MaxMipLevels(uint32(w), uint32(h))
	}
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     fmt.Sprintf("%s.lobemaps.%s", r.label, obj),
		Dimension: gpu.Dim2DArray,
		Width:     uint32(w),
		Height:    uint32(h),
		Layers:    uint32(layerCount),
		MipLevels: levels,
		Format:    gpu.FormatRGBA8UnormSRGB,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: object %q lobe maps: %w", obj, err)
	}
	var bytes uint64
	for l, pix := range layers {
		chain := lobeMapMipChain(pix, w, h, levels, l == layerOf[lobeLayerTint])
		for mip, img := range chain {
			r.dev.WriteTextureMip(tex, uint32(mip), uint32(l), img.Pix, uint32(img.Stride))
			bytes += uint64(len(img.Pix))
		}
	}
	samp, sampName := render3d.SamplerLinearRepeat(), "lobe maps"
	if first != nil {
		samp, sampName = first.Sampler, first.Name
	}
	ss, err := r.acquireSampler(samp)
	if err != nil {
		_ = tex.Close()
		return nil, fmt.Errorf("scenemodel: object %q texture %s sampler: %w", obj, sampName, err)
	}
	lm := &lobeMapArray{tex: tex, sampler: ss, bytes: bytes, specularLayer: specLayer}
	for i, l := range layerOf {
		lm.layers[i] = float32(l + 1)
	}
	r.residentTextureBytes += bytes
	return lm, nil
}

// lobeMapMipChain returns the mip chain of a w by h lobe map layer. A tint mask layer (mask) holds linear red, green and blue, so its chain is box filtered in linear space and each level is sRGB encoded through lobeMaskSRGB afterwards: averaging the encoded bytes would weaken partial coverage, such as a thin region or a region's edge seen from afar, once the GPU decodes it.
func lobeMapMipChain(pix []byte, w, h int, levels uint32, mask bool) []*image.RGBA {
	chain := gpu.GenerateMipChainRGBA(&image.RGBA{Pix: pix, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}, levels)
	if mask {
		for _, img := range chain {
			out := img.Pix
			for p := 0; p+3 < len(out); p += 4 {
				out[p], out[p+1], out[p+2] = lobeMaskSRGB[out[p]], lobeMaskSRGB[out[p+1]], lobeMaskSRGB[out[p+2]]
			}
		}
	}
	return chain
}

// releaseLobeMaps frees sm's lobe map array and releases its sampler.
func (r *Renderer) releaseLobeMaps(sm *sharedMaterial) {
	lm := sm.lobeMaps
	if lm == nil {
		return
	}
	sm.lobeMaps = nil
	_ = lm.tex.Close()
	r.releaseSampler(lm.sampler)
	r.residentTextureBytes -= min(r.residentTextureBytes, lm.bytes)
}

// lobeMapPixels returns img's straight (unpremultiplied) RGBA bytes at w by h, bilinearly resampled with clamped edges when its size differs; straight alpha keeps the color of a texel whose alpha, a packed roughness or amount, is 0.
func lobeMapPixels(img image.Image, w, h int) []byte {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	src := make([]byte, sw*sh*4)
	for y := range sh {
		for x := range sw {
			var c color.NRGBA
			if n, ok := img.(*image.NRGBA); ok {
				o := n.PixOffset(b.Min.X+x, b.Min.Y+y)
				c = color.NRGBA{R: n.Pix[o], G: n.Pix[o+1], B: n.Pix[o+2], A: n.Pix[o+3]}
			} else {
				c = color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			}
			i := (y*sw + x) * 4
			src[i], src[i+1], src[i+2], src[i+3] = c.R, c.G, c.B, c.A
		}
	}
	if sw == w && sh == h {
		return src
	}
	dst := make([]byte, w*h*4)
	for y := range h {
		fy := (float64(y)+0.5)/float64(h)*float64(sh) - 0.5
		y0 := math.Floor(fy)
		ty := fy - y0
		iy0, iy1 := min(max(int(y0), 0), sh-1), min(max(int(y0)+1, 0), sh-1)
		for x := range w {
			fx := (float64(x)+0.5)/float64(w)*float64(sw) - 0.5
			x0 := math.Floor(fx)
			tx := fx - x0
			ix0, ix1 := min(max(int(x0), 0), sw-1), min(max(int(x0)+1, 0), sw-1)
			for c := range 4 {
				top := float64(src[(iy0*sw+ix0)*4+c])*(1-tx) + float64(src[(iy0*sw+ix1)*4+c])*tx
				bot := float64(src[(iy1*sw+ix0)*4+c])*(1-tx) + float64(src[(iy1*sw+ix1)*4+c])*tx
				dst[(y*w+x)*4+c] = uint8(math.Round(min(max(top*(1-ty)+bot*ty, 0), 255)))
			}
		}
	}
	return dst
}

// encodeLobeMapLayers writes lm's sheen, subsurface and thickness layer numbers into the y, z and w of SceneMaterialFeatures.subsurface_radius in the feature uniform enc, which render3d.MaterialLobeUniform.Encode leaves zero, its tint mask layer into backlight.w, which render3d.MaterialFeatureUniform.Encode leaves zero, and, for a specular-layer material, its specular, iridescence and iridescence thickness layers into spec_layer.params.yzw, which render3d.SpecularLayerUniform.Encode leaves zero.
func encodeLobeMapLayers(enc []byte, lm *lobeMapArray) {
	if lm == nil {
		return
	}
	off := render3d.MaterialFeatureUniformSize + 36
	for i, l := range lm.layers[:lobeLayerTint] {
		binary.LittleEndian.PutUint32(enc[off+4*i:], math.Float32bits(l))
	}
	binary.LittleEndian.PutUint32(enc[28:], math.Float32bits(lm.layers[lobeLayerTint]))
	if lm.specularLayer {
		off := featureUniformSize + 36
		for i, l := range lm.layers[lobeLayerSpecular:] {
			binary.LittleEndian.PutUint32(enc[off+4*i:], math.Float32bits(l))
		}
	}
}

// lobeMaskSRGB maps a linear mask byte to the sRGB-encoded byte whose decoded value is nearest to it, so a tint mask stored in a lobe map array's sRGB red, green and blue samples back as its linear weights: exactly at 0 and 1, and within half an sRGB step between them.
var lobeMaskSRGB = func() (lut [256]uint8) {
	var decoded [256]float64
	for e := range decoded {
		c := float64(e) / 255
		if c <= 0.04045 {
			decoded[e] = c / 12.92
		} else {
			decoded[e] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	e := 0
	for v := range lut {
		want := float64(v) / 255
		for e < 255 && math.Abs(decoded[e+1]-want) <= math.Abs(decoded[e]-want) {
			e++
		}
		lut[v] = uint8(e)
	}
	return lut
}()

// lobeMapBinding returns the binding of the lobe map array in a feature layout, its sampler following it: after the feature uniform, which follows the normal and height maps on a normal-mapped layout.
func lobeMapBinding(normalMapped bool) uint32 {
	baseCount := uint32(2 * (1 + materialMapCount))
	if normalMapped {
		return baseCount + 6
	}
	return baseCount + 1
}

// lobeMapLayoutEntries returns the layout entries of the lobe map array and its sampler.
func lobeMapLayoutEntries(normalMapped bool) []gpu.BindGroupLayoutEntry {
	b := lobeMapBinding(normalMapped)
	return []gpu.BindGroupLayoutEntry{
		{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	}
}

// lobeMapEntries returns the bind group entries of lm and its sampler.
func lobeMapEntries(lm *lobeMapArray, normalMapped bool) []gpu.BindGroupEntry {
	b := lobeMapBinding(normalMapped)
	return []gpu.BindGroupEntry{
		{Binding: b, Texture: lm.tex},
		{Binding: b + 1, Sampler: lm.sampler.gpu.Sampler()},
	}
}

// ensureFeatureLobeTexLayout creates the lobe-mapped feature layout, normal-mapped or not, on first use.
func (r *Renderer) ensureFeatureLobeTexLayout(normalMapped bool) (*gpu.BindGroupLayout, error) {
	dst, label := &r.featureLobeTexLayout, ".material.features.lobemaps"
	if normalMapped {
		dst, label = &r.featureLobeNormalTexLayout, ".normalmap.features.lobemaps"
	}
	if *dst != nil {
		return *dst, nil
	}
	var entries []gpu.BindGroupLayoutEntry
	if normalMapped {
		entries = normalMapLayoutEntries(true)
	} else {
		baseCount := uint32(2 * (1 + materialMapCount))
		for b := uint32(0); b < baseCount; b += 2 {
			entries = append(entries,
				gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler})
		}
		entries = append(entries, gpu.BindGroupLayoutEntry{Binding: baseCount, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	}
	l, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   r.label + label,
		Entries: append(entries, lobeMapLayoutEntries(normalMapped)...),
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: lobe-mapped feature texture layout: %w", err)
	}
	*dst = l
	return l, nil
}

// featurePipeVariant indexes r.clearcoatPipes, and with featureLobeVariant r.featureLobePipes, by vertex colors and normal map.
func featurePipeVariant(colored, normalMapped bool) int {
	v := 0
	if colored {
		v |= 1
	}
	if normalMapped {
		v |= 2
	}
	return v
}

// featureLobeVariant indexes r.featureLobePipes by vertex colors, normal map and specular layer.
func featureLobeVariant(colored, normalMapped, specularLayer bool) int {
	v := featurePipeVariant(colored, normalMapped)
	if specularLayer {
		v |= 4
	}
	return v
}

// featurePipe returns the lit feature pipeline at lit index i for a part drawn with mat: the lobe-mapped variant when mat has lobe maps, with a specular layer when mat has one.
func (r *Renderer) featurePipe(mat *sharedMaterial, colored, normalMapped bool, i int) *gpu.Pipeline {
	if lm := mat.lobeMaps; lm != nil {
		return r.featureLobePipes[featureLobeVariant(colored, normalMapped, lm.specularLayer)][i]
	}
	switch {
	case colored && normalMapped:
		return r.featureNormalColoredPipes[i]
	case colored:
		return r.featureColoredPipes[i]
	case normalMapped:
		return r.featureNormalPipes[i]
	}
	return r.featurePipes[i]
}

const lobeMapsWGSL = `struct SceneLobeMaps {
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	thickness: f32,
	tint: vec4<f32>,
}

// sample_lobe_layer reads layer - 1 of the lobe map array at the UVs or by the triplanar projection the other maps use, or white when layer is 0.
fn sample_lobe_layer(layer: f32, uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	let i = max(i32(layer + 0.5) - 1, 0);
	var s: vec4<f32>;
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let t = triplanar_sample(local_pos, local_normal);
		s = textureSample(lobe_maps_tex, lobe_maps_samp, t.uv_x, i) * t.tw.x + textureSample(lobe_maps_tex, lobe_maps_samp, t.uv_y, i) * t.tw.y + textureSample(lobe_maps_tex, lobe_maps_samp, t.uv_z, i) * t.tw.z;
	} else {
		s = textureSample(lobe_maps_tex, lobe_maps_samp, uv, i);
	}
	return select(vec4<f32>(1.0), s, layer > 0.5);
}

// sample_lobe_maps reads every lobe layer, and the tint mask, which is 0 (no tint) when the material has none.
fn sample_lobe_maps(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> SceneLobeMaps {
	let l = mat_features.subsurface_radius;
	let tint_layer = mat_features.backlight.w;
	let tint = select(vec4<f32>(0.0), sample_lobe_layer(tint_layer, uv, local_pos, local_normal), tint_layer > 0.5);
	return SceneLobeMaps(sample_lobe_layer(l.y, uv, local_pos, local_normal), sample_lobe_layer(l.z, uv, local_pos, local_normal), sample_lobe_layer(l.w, uv, local_pos, local_normal).a, tint);
}
`

// lobeMappedFeaturesWGSL turns a lit feature shader from featureLitShader into its lobe-mapped variant, before normalMappedFeaturesWGSL when the part is also normal-mapped: it declares the lobe map array at lobeMapBinding(normalMapped), multiplies the sheen and subsurface uniforms by their maps and the solid subsurface radius by the thickness map, and tints the base color texel by the tint mask layer and the per-draw tint colors, which it declares after the PBR draw uniform (tintDrawUniformSize).
func lobeMappedFeaturesWGSL(src string, normalMapped bool) (string, error) {
	const binding = "@group(3) @binding(8) var<uniform> mat_features: SceneMaterialFeatures;\n"
	const oldWrap = "\tlet ss_wrap = material_subsurface_wrap_curved(mat_features.subsurface_radius.x, ss_curvature);\n"
	const newWrap = `	// Sample the lobe maps in uniform control flow too: sheen color and roughness, subsurface color and amount, the thickness that makes a solid subsurface thin where it is 0, and the tint mask.
	let lobe_maps = sample_lobe_maps(in.uv, in.local_pos, in.local_normal);
	let lobe_sheen = mat_features.sheen * lobe_maps.sheen;
	let lobe_subsurface = mat_features.subsurface * lobe_maps.subsurface;
	let ss_wrap = material_subsurface_wrap_curved(mat_features.subsurface_radius.x * lobe_maps.thickness, ss_curvature);
`
	const oldLobes = "mat_features.sheen, mat_features.subsurface, ss_wrap"
	const oldBase = "\tlet base = pbr_draw.base_color * texel"
	const newBase = "\tlet tinted_texel = vec4<f32>(apply_tint_mask(texel.rgb, lobe_maps.tint, pbr_draw.tint[0].rgb, pbr_draw.tint[1].rgb, pbr_draw.tint[2].rgb, pbr_draw.tint[3].rgb), texel.a);\n\tlet base = pbr_draw.base_color * tinted_texel"
	for _, s := range []string{binding, oldWrap, oldLobes} {
		if !strings.Contains(src, s) {
			return "", fmt.Errorf("scenemodel: lobe-mapped feature shader: missing %q", s)
		}
	}
	for _, s := range []string{drawUniformTailWGSL, oldBase} {
		if strings.Count(src, s) != 1 {
			return "", fmt.Errorf("scenemodel: lobe-mapped feature shader: %q occurs %d times, not once", s, strings.Count(src, s))
		}
	}
	b := lobeMapBinding(normalMapped)
	decl := fmt.Sprintf("@group(3) @binding(%d) var lobe_maps_tex: texture_2d_array<f32>;\n@group(3) @binding(%d) var lobe_maps_samp: sampler;\n", b, b+1)
	src = strings.Replace(src, drawUniformTailWGSL, tintDrawUniformTailWGSL, 1)
	src = strings.Replace(src, binding, binding+decl+lobeMapsWGSL+render3d.TintMaskWGSL, 1)
	src = strings.Replace(src, oldWrap, newWrap, 1)
	src = strings.Replace(src, oldBase, newBase, 1)
	return strings.ReplaceAll(src, oldLobes, "lobe_sheen, lobe_subsurface, ss_wrap"), nil
}

// drawUniformTailWGSL closes the PBRDrawUniform struct every lit scene shader declares; tintDrawUniformTailWGSL adds the four tint colors of a lobe-mapped part after draw_ext, at sceneDrawUniformSize, where encodeTintDrawUniform writes them.
const (
	drawUniformTailWGSL     = "\tuv_transform: vec4<f32>,\n\text_params: vec4<f32>,\n\tdraw_ext: vec4<f32>,\n}\n"
	tintDrawUniformTailWGSL = "\tuv_transform: vec4<f32>,\n\text_params: vec4<f32>,\n\tdraw_ext: vec4<f32>,\n\ttint: array<vec4<f32>, 4>,\n}\n"
)

// tintDrawUniformSize is the byte size of a lobe-mapped part's draw uniform: the scene draw uniform (draw_ext included) followed by its tint colors.
const tintDrawUniformSize = sceneDrawUniformSize + render3d.MaterialTintUniformSize

// tintColors returns the tint colors Renderer draws m with: its TintMask colors when it has a TintMaskTexture, white otherwise.
func tintColors(m *Material) [render3d.MaxTintColors][3]float32 {
	if m.TintMaskTexture == nil {
		return render3d.WhiteTintColors()
	}
	return m.TintMask.Colors
}

// encodeTintDrawUniform encodes u into dst as encodePartDrawUniform does, followed by m's tint colors, and returns dst[:tintDrawUniformSize].
func encodeTintDrawUniform(dst []byte, u *render3d.PBRDrawUniform, m *Material, faceNode *scene3d.Node) []byte {
	encodePartDrawUniform(u, m, faceNode, dst[:sceneDrawUniformSize])
	render3d.EncodeTintColors(dst[sceneDrawUniformSize:tintDrawUniformSize], tintColors(m))
	return dst[:tintDrawUniformSize]
}
