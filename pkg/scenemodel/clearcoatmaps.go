package scenemodel

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// A part whose clearcoat samples clearcoatTexture, clearcoatRoughnessTexture, or clearcoatNormalTexture draws with the clearcoat-mapped variant of the lit pipeline, packing the linear clearcoat maps into a single 2D array texture plus sampler and a 16-byte parameter uniform so the fragment stage stays within WebGPU's 16 sampled texture limit and materials without clearcoat maps incur zero cost.

const (
	clearcoatTexFactor = iota
	clearcoatTexRoughness
	clearcoatTexNormal
	clearcoatTexCount
)

const (
	clearcoatLayerFactor = iota
	clearcoatLayerNormal
	clearcoatLayerCount
)

const clearcoatParamsSize = 16

// clearcoatMapTextures returns the clearcoat factor, roughness, and normal textures Renderer samples for m, or all nils when m does not draw clearcoat maps.
func clearcoatMapTextures(m *Material) [clearcoatTexCount]*Texture {
	var ts [clearcoatTexCount]*Texture
	if m == nil || m.Clearcoat <= 0 || m.Unlit || drawsToon(m) || drawsTransmission(m) || drawsFeatures(m) || m.Shader != nil || m.ShaderGraph != nil {
		return ts
	}
	ts[clearcoatTexFactor] = m.ClearcoatTexture
	ts[clearcoatTexRoughness] = m.ClearcoatRoughnessTexture
	if m.ClearcoatNormalTexture != nil && effectiveNormalScale(m.ClearcoatNormalScale) != 0 {
		ts[clearcoatTexNormal] = m.ClearcoatNormalTexture
	}
	return ts
}

// drawsClearcoatMaps reports whether Renderer draws m with the clearcoat-mapped lit pipeline.
func drawsClearcoatMaps(m *Material) bool {
	for _, t := range clearcoatMapTextures(m) {
		if t != nil {
			return true
		}
	}
	return false
}

// clearcoatMapArray holds the packed linear 2D array texture, sampler, and uniform buffer for a material's clearcoat maps.
type clearcoatMapArray struct {
	tex     *gpu.Texture
	sampler *sharedSampler
	params  *gpu.Buffer
	bytes   uint64
}

func clearcoatLayerSources(ts [clearcoatTexCount]*Texture) (layers [clearcoatLayerCount]int, n int) {
	present := [clearcoatLayerCount]bool{
		clearcoatLayerFactor: ts[clearcoatTexFactor] != nil || ts[clearcoatTexRoughness] != nil,
		clearcoatLayerNormal: ts[clearcoatTexNormal] != nil,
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

func (r *Renderer) createClearcoatMaps(obj string, m *Material) (*clearcoatMapArray, error) {
	ts := clearcoatMapTextures(m)
	layerOf, n := clearcoatLayerSources(ts)
	if n == 0 {
		return nil, nil
	}
	var imgs [clearcoatTexCount]image.Image
	var first *Texture
	w, h, mips := 1, 1, false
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
	layers := make([][]byte, n)
	for i := range layers {
		layers[i] = make([]byte, w*h*4)
	}
	if l := layerOf[clearcoatLayerFactor]; l >= 0 {
		out := layers[l]
		for j := range out {
			out[j] = 255
		}
		if imgs[clearcoatTexFactor] != nil {
			pix := lobeMapPixels(imgs[clearcoatTexFactor], w, h)
			for p := 0; p < len(out); p += 4 {
				out[p+0] = pix[p+0]
			}
		}
		if imgs[clearcoatTexRoughness] != nil {
			pix := lobeMapPixels(imgs[clearcoatTexRoughness], w, h)
			for p := 0; p < len(out); p += 4 {
				out[p+1] = pix[p+1]
			}
		}
	}
	if l := layerOf[clearcoatLayerNormal]; l >= 0 {
		out := layers[l]
		for p := 0; p < len(out); p += 4 {
			out[p+0], out[p+1], out[p+2], out[p+3] = 128, 128, 255, 255
		}
		if imgs[clearcoatTexNormal] != nil {
			pix := lobeMapPixels(imgs[clearcoatTexNormal], w, h)
			for p := 0; p < len(out); p += 4 {
				out[p+0], out[p+1], out[p+2] = pix[p+0], pix[p+1], pix[p+2]
			}
		}
	}
	levels := uint32(1)
	if mips {
		levels = gpu.MaxMipLevels(uint32(w), uint32(h))
	}
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     fmt.Sprintf("%s.clearcoatmaps.%s", r.label, obj),
		Dimension: gpu.Dim2DArray,
		Width:     uint32(w),
		Height:    uint32(h),
		Layers:    uint32(n),
		MipLevels: levels,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: object %q clearcoat maps: %w", obj, err)
	}
	var texBytes uint64
	for l, pix := range layers {
		chain := gpu.GenerateMipChainRGBA(&image.RGBA{Pix: pix, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}, levels)
		for mip, img := range chain {
			r.dev.WriteTextureMip(tex, uint32(mip), uint32(l), img.Pix, uint32(img.Stride))
			texBytes += uint64(len(img.Pix))
		}
	}
	ss, err := r.acquireSampler(first.Sampler)
	if err != nil {
		_ = tex.Close()
		return nil, fmt.Errorf("scenemodel: object %q texture %s sampler: %w", obj, first.Name, err)
	}
	var enc [clearcoatParamsSize]byte
	binary.LittleEndian.PutUint32(enc[0:], math.Float32bits(float32(layerOf[clearcoatLayerFactor]+1)))
	binary.LittleEndian.PutUint32(enc[4:], math.Float32bits(float32(layerOf[clearcoatLayerNormal]+1)))
	binary.LittleEndian.PutUint32(enc[8:], math.Float32bits(effectiveNormalScale(m.ClearcoatNormalScale)))
	params, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    fmt.Sprintf("%s.clearcoatparams.%s", r.label, obj),
		Size:     clearcoatParamsSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     enc[:],
		Retained: r.opts.Retained,
	})
	if err != nil {
		_ = tex.Close()
		r.releaseSampler(ss)
		return nil, fmt.Errorf("scenemodel: object %q clearcoat params buffer: %w", obj, err)
	}
	r.residentTextureBytes += texBytes
	r.residentBufferBytes += clearcoatParamsSize
	return &clearcoatMapArray{tex: tex, sampler: ss, params: params, bytes: texBytes}, nil
}

func (r *Renderer) releaseClearcoatMaps(sm *sharedMaterial) {
	cm := sm.clearcoatMaps
	if cm == nil {
		return
	}
	sm.clearcoatMaps = nil
	if cm.tex != nil {
		_ = cm.tex.Close()
	}
	if cm.params != nil {
		_ = cm.params.Close()
		r.residentBufferBytes -= min(r.residentBufferBytes, clearcoatParamsSize)
	}
	if cm.sampler != nil {
		r.releaseSampler(cm.sampler)
	}
	r.residentTextureBytes -= min(r.residentTextureBytes, cm.bytes)
}

func clearcoatMapBinding(normalMapped bool) uint32 {
	baseCount := uint32(2 * (1 + materialMapCount))
	if normalMapped {
		return baseCount + 5
	}
	return baseCount
}

func clearcoatMapLayoutEntries(normalMapped bool) []gpu.BindGroupLayoutEntry {
	b := clearcoatMapBinding(normalMapped)
	return []gpu.BindGroupLayoutEntry{
		{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: b + 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
	}
}

func clearcoatMapEntries(cm *clearcoatMapArray, normalMapped bool) []gpu.BindGroupEntry {
	b := clearcoatMapBinding(normalMapped)
	return []gpu.BindGroupEntry{
		{Binding: b, Texture: cm.tex},
		{Binding: b + 1, Sampler: cm.sampler.gpu.Sampler()},
		{Binding: b + 2, Buffer: cm.params, Size: clearcoatParamsSize},
	}
}

func (r *Renderer) ensureClearcoatTexLayout(normalMapped bool) (*gpu.BindGroupLayout, error) {
	dst, label := &r.clearcoatTexLayout, ".material.clearcoatmaps"
	if normalMapped {
		dst, label = &r.clearcoatNormalTexLayout, ".normalmap.clearcoatmaps"
	}
	if *dst != nil {
		return *dst, nil
	}
	var entries []gpu.BindGroupLayoutEntry
	if normalMapped {
		entries = normalMapLayoutEntries(false)
	} else {
		baseCount := uint32(2 * (1 + materialMapCount))
		for b := uint32(0); b < baseCount; b += 2 {
			entries = append(entries,
				gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler})
		}
	}
	l, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   r.label + label,
		Entries: append(entries, clearcoatMapLayoutEntries(normalMapped)...),
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: clearcoat-mapped texture layout: %w", err)
	}
	*dst = l
	return l, nil
}

func (r *Renderer) bindMaterialClearcoat(sm *sharedMaterial) error {
	if sm == nil || sm.clearcoatMaps == nil {
		return nil
	}
	layout, err := r.ensureClearcoatTexLayout(false)
	if err != nil {
		return err
	}
	entries := append(r.materialBaseEntries(sm), clearcoatMapEntries(sm.clearcoatMaps, false)...)
	bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   r.label + ".material.clearcoatmaps",
		Layout:  layout,
		Entries: entries,
	})
	if err != nil {
		return err
	}
	if sm.normal != nil {
		nLayout, err := r.ensureClearcoatTexLayout(true)
		if err != nil {
			_ = bg.Close()
			return err
		}
		nEntries := append(append(r.materialBaseEntries(sm), r.normalMapEntries(sm.normal)...), clearcoatMapEntries(sm.clearcoatMaps, true)...)
		nbg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   r.label + ".normalmap.clearcoatmaps",
			Layout:  nLayout,
			Entries: nEntries,
		})
		if err != nil {
			_ = bg.Close()
			return err
		}
		sm.clearcoatNormalGroup = nbg
	}
	sm.clearcoatGroup = bg
	return nil
}

const clearcoatMapParamsWGSL = `struct ClearcoatMapParams {
	params: vec4<f32>, // x=factor/roughness layer+1, y=normal layer+1, z=normal scale, w=unused
}
`

const clearcoatMapHelpersWGSL = `struct SceneClearcoatMaps {
	factor: vec4<f32>,
	normal: vec4<f32>,
}

fn sample_cc_layer(layer: f32, uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	let i = max(i32(layer + 0.5) - 1, 0);
	var s: vec4<f32>;
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let t = triplanar_sample(local_pos, local_normal);
		s = textureSample(cc_maps_tex, cc_maps_samp, t.uv_x, i) * t.tw.x + textureSample(cc_maps_tex, cc_maps_samp, t.uv_y, i) * t.tw.y + textureSample(cc_maps_tex, cc_maps_samp, t.uv_z, i) * t.tw.z;
	} else {
		s = textureSample(cc_maps_tex, cc_maps_samp, uv, i);
	}
	return select(vec4<f32>(1.0), s, layer > 0.5);
}

fn sample_cc_maps(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> SceneClearcoatMaps {
	return SceneClearcoatMaps(
		sample_cc_layer(cc_params.params.x, uv, local_pos, local_normal),
		sample_cc_layer(cc_params.params.y, uv, local_pos, local_normal),
	);
}
`

// clearcoatMappedWGSL turns a lit scene shader into its clearcoat-mapped variant, before applyNormalMapWGSLEdits when normalMapped is true so parallax occlusion shifts clearcoat map UVs as well.
func clearcoatMappedWGSL(src string, normalMapped bool) (string, error) {
	const declAnchor = "@group(3) @binding(7) var emissive_samp: sampler;\n"
	const fragAnchor = "\n@fragment\n"
	const sampleAnchor = "\tlet emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);\n"
	const oldShade = `	// The coat is not normal mapped (glTF KHR_materials_clearcoat without clearcoatNormalTexture), so its lobe and Fresnel use the geometric normal geom_n.
	var lit = shade_pbr_clustered_clearcoat_layered_shadows(in.world_pos, n, geom_n, view_dir, base.rgb, metallic, roughness, pbr_draw.ext_params.x, pbr_draw.ext_params.y, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x, ao) + emissive;
	if (probe_ibl.params.x > 0.0) {
		lit = lit + evaluate_probe_ibl_clearcoat(in.world_pos, n, geom_n, view_dir, base.rgb, metallic, roughness, ao, pbr_draw.ext_params.x, pbr_draw.ext_params.y);
	}`
	for _, s := range []string{declAnchor, fragAnchor, sampleAnchor, oldShade} {
		if !strings.Contains(src, s) {
			return "", fmt.Errorf("scenemodel: clearcoat-mapped shader: missing %q", s)
		}
	}
	b := clearcoatMapBinding(normalMapped)
	decl := fmt.Sprintf("%s%s@group(3) @binding(%d) var cc_maps_tex: texture_2d_array<f32>;\n@group(3) @binding(%d) var cc_maps_samp: sampler;\n@group(3) @binding(%d) var<uniform> cc_params: ClearcoatMapParams;\n", declAnchor, clearcoatMapParamsWGSL, b, b+1, b+2)
	src = strings.Replace(src, declAnchor, decl, 1)
	// Emit helper functions after triplanar_sample and resource bindings so MSL compiles without forward declarations.
	src = strings.Replace(src, fragAnchor, "\n"+clearcoatMapHelpersWGSL+fragAnchor, 1)

	const sampleRepl = sampleAnchor + "\tlet cc_maps = sample_cc_maps(in.uv, in.local_pos, in.local_normal);\n"
	src = strings.Replace(src, sampleAnchor, sampleRepl, 1)

	var coatNormalWGSL string
	if normalMapped {
		coatNormalWGSL = `	var coat_n = geom_n;
	if (cc_params.params.y > 0.5 && cc_params.params.z != 0.0 && (pbr_draw.visibility.y & 131072u) == 0u) {
		var cc_n0 = vec3<f32>(0.0, 1.0, 0.0);
		if (dot(in.world_normal, in.world_normal) > 1e-12) {
			cc_n0 = normalize(in.world_normal);
		}
		var cc_t = in.world_tangent.xyz - cc_n0 * dot(cc_n0, in.world_tangent.xyz);
		if (dot(cc_t, cc_t) > 1e-12) {
			cc_t = normalize(cc_t);
			var cc_b = cross(cc_n0, cc_t) * select(1.0, -1.0, in.world_tangent.w < 0.0);
			if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
				cc_n0 = -cc_n0;
				cc_t = -cc_t;
				cc_b = -cc_b;
			}
			let cc_tn = vec3<f32>((cc_maps.normal.xy * 2.0 - 1.0) * cc_params.params.z, cc_maps.normal.z * 2.0 - 1.0);
			let cc_perturbed = cc_t * cc_tn.x + cc_b * cc_tn.y + cc_n0 * cc_tn.z;
			if (dot(cc_perturbed, cc_perturbed) > 1e-12) {
				coat_n = normalize(cc_perturbed);
			}
		}
	}
`
	} else {
		coatNormalWGSL = "\tlet coat_n = geom_n;\n"
	}
	newShade := "\tlet cc_factor = clamp(pbr_draw.ext_params.x * cc_maps.factor.r, 0.0, 1.0);\n" +
		"\tlet cc_roughness = clamp(pbr_draw.ext_params.y * cc_maps.factor.g, 0.0, 1.0);\n" +
		coatNormalWGSL +
		"\tvar lit = shade_pbr_clustered_clearcoat_layered_shadows(in.world_pos, n, coat_n, view_dir, base.rgb, metallic, roughness, cc_factor, cc_roughness, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x, ao) + emissive;\n" +
		"\tif (probe_ibl.params.x > 0.0) {\n" +
		"\t\tlit = lit + evaluate_probe_ibl_clearcoat(in.world_pos, n, coat_n, view_dir, base.rgb, metallic, roughness, ao, cc_factor, cc_roughness);\n" +
		"\t}"
	return strings.Replace(src, oldShade, newShade, 1), nil
}

func (r *Renderer) ensureClearcoatPipelineGroups(groups uint16, colored, normalMapped bool) error {
	dst := &r.clearcoatPipes[featurePipeVariant(colored, normalMapped)]
	var missing uint16
	for g := range pipelineIDs >> 3 {
		if groups&(1<<g) != 0 && dst[g<<2] == nil {
			missing |= 1 << g
		}
	}
	if missing == 0 {
		return nil
	}
	matLayout, err := r.ensureClearcoatTexLayout(normalMapped)
	if err != nil {
		return err
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	src, suffix, _, _ := sceneShaders(ShadingLit, fallback, opts.LinearOutput, colored)
	src, err = clearcoatMappedWGSL(src, normalMapped)
	if err != nil {
		return err
	}
	suffix += ".clearcoatmaps"
	if normalMapped {
		src, err = applyNormalMapWGSLEdits(src, colored)
		if err != nil {
			return err
		}
		suffix += ".normalmap"
	}
	mod, err := r.litShaderModule(src)
	if err != nil {
		return fmt.Errorf("scenemodel: compile clearcoat-mapped shader: %w", err)
	}
	colorFormat := r.colorFormatFor(ShadingLit)
	sampleCount := r.sampleCountFor(ShadingLit)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = matLayout
	var vbufs []gpu.VertexBufferLayout
	switch {
	case colored && normalMapped:
		vbufs = []gpu.VertexBufferLayout{render3d.ColoredVertexLayout(), normalMapTangentLayoutAt(coloredNormalMapTangentLocation)}
	case colored:
		vbufs = []gpu.VertexBufferLayout{render3d.ColoredVertexLayout()}
	case normalMapped:
		vbufs = []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), normalMapTangentLayout()}
	default:
		vbufs = []gpu.VertexBufferLayout{render3d.MeshVertexLayout()}
	}
	for g := range pipelineIDs >> 3 {
		if missing&(1<<g) == 0 {
			continue
		}
		base, frontFace := g<<3, gpu.FrontCCW
		if base&mirroredPipeline != 0 {
			frontFace = gpu.FrontCW
		}
		for sub := range 4 {
			id := base | sub
			idx := g<<2 | sub
			blend := id&2 != 0
			cull, depth := pipelineState(id, depthFormat)
			target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
			if blend {
				target.Blend = gpu.BlendAlpha()
			}
			pipe, err := r.createPartPipeline(gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.pipeline.%d%s", label, id, suffix),
				Layouts:       layouts,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				VertexBuffers: vbufs,
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
				DepthStencil:  depth,
				Targets:       []gpu.ColorTargetState{target},
				SampleCount:   sampleCount,
				Retained:      opts.Retained,
			})
			if err != nil {
				for cid := g << 2; cid < g<<2+4; cid++ {
					if p := dst[cid]; p != nil {
						_ = p.Close()
						dst[cid] = nil
					}
				}
				return fmt.Errorf("scenemodel: clearcoat-mapped pipeline %d: %w", id, err)
			}
			dst[idx] = pipe
		}
	}
	return nil
}
