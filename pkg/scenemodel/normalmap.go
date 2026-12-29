package scenemodel

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Normal maps on Renderer's lit path (#3213). A part whose material has a NormalTexture and whose mesh has UVs gets one tangent per vertex at Build; Renderer uploads them as a second vertex buffer and draws the part with a pipeline variant that binds the normal map next to the PBR maps and perturbs the shading normal with the interpolated tangent frame. The frame comes from vertex data only, never from dpdx/dpdy: on NSGo's software GPU derivatives are always zero. Parts without a normal map keep their meshes, pipelines and bind groups exactly as before.

// Parallax height maps (#3872) ride on the same pipelines: they need the same tangent frame, so a part with a HeightTexture draws normal-mapped, with r.white and a zero normal scale standing in for a missing normal map and r.white (height 1, no relief) for a missing height map. The fragment stage marches the view ray through the height field (render3d.ParallaxOcclusionWGSL) before any texture lookup, and every lookup, the normal map's included, reads the shifted UVs.

// normalMapPipelineBit is set in the render3d.DrawItem PipelineID of a part Renderer draws with its normal map; the bits below it are DrawPipeline's (bits 0-2, 4-6) and mirroredPipeline (bit 3).
const normalMapPipelineBit uint32 = 128

// normalMapTangentLocation is the shader @location of the tangent attribute in the uncolored normal-mapped pipelines' second vertex buffer.
const normalMapTangentLocation = 3

// coloredNormalMapTangentLocation is the shader @location of the tangent attribute in the vertex-colored normal-mapped pipelines' second vertex buffer (location 3 carries COLOR_0 in render3d.ColoredVertexLayout).
const coloredNormalMapTangentLocation = 4

// normalMapTangentStride is the byte size of one tangent, a vec4 whose W is the handedness.
const normalMapTangentStride = 16

// normalMapParamsSize is the byte size of the normal-mapped material uniform: the normal scale, the parallax depth and its minimum and maximum layer counts.
const normalMapParamsSize = 16

// effectiveNormalScale returns s when it is finite and non-zero, or 0 otherwise, so NaN, Inf, -0 and 0 all disable normal perturbation safely.
func effectiveNormalScale(s float32) float32 {
	if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s == 0 {
		return 0
	}
	return s
}

// effectiveHeightScale returns mat's parallax depth when Renderer draws its height map, or 0 otherwise.
func effectiveHeightScale(mat *Material) float32 {
	s := mat.Height.Scale
	if mat.HeightTexture == nil || math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s <= 0 {
		return 0
	}
	return s
}

// heightLayers returns the layer counts mat's height map is marched with, the defaults standing in for zeros and the maximum raised to the minimum.
func heightLayers(mat *Material) (minLayers, maxLayers uint32) {
	minLayers, maxLayers = mat.Height.MinLayers, mat.Height.MaxLayers
	if minLayers == 0 {
		minLayers = render3d.DefaultHeightMinLayers
	}
	if maxLayers == 0 {
		maxLayers = render3d.DefaultHeightMaxLayers
	}
	return min(minLayers, 256), min(max(maxLayers, minLayers), 256)
}

// needsTangents reports whether mat samples a map in tangent space (a base normal map, parallax height map, vector displacement map, clearcoat normal map, detail normal map, or anisotropy flow map) or is anisotropic, so its parts with UVs get tangents. glTF requires a tangent space for KHR_materials_anisotropy, so ExportGLB writes these tangents with it.
func needsTangents(mat *Material) bool {
	return mat.NormalTexture != nil ||
		mat.HeightTexture != nil ||
		(mat.DisplacementTexture != nil && mat.Displacement.Vector) ||
		(mat.Clearcoat > 0 && mat.ClearcoatNormalTexture != nil) ||
		mat.DetailNormalTexture != nil ||
		mat.AnisotropyFlowMap != nil ||
		anisotropic(mat)
}

// anisotropic reports whether mat has an anisotropy ExportGLB writes as KHR_materials_anisotropy: a non-zero Anisotropy.Strength or an AnisotropyTexture.
func anisotropic(mat *Material) bool {
	return mat.Anisotropy.Strength != 0 || mat.AnisotropyTexture != nil
}

// shadesNormalMap reports whether Renderer draws mat on the normal-mapped pipelines: it is lit and has a normal map at a finite non-zero scale, a height map at a positive depth, or an active clearcoat normal map.
func shadesNormalMap(mat *Material) bool {
	return !mat.Unlit && (mat.NormalTexture != nil && effectiveNormalScale(mat.NormalScale) != 0 || effectiveHeightScale(mat) != 0 || clearcoatMapTextures(mat)[clearcoatTexNormal] != nil)
}

// withNormalMapTangents returns m with the tangents mat's normal map is shaded with, and whether it has them: tangents as written when there is one per position (a glTF primitive's TANGENT), MikkTSpace tangents generated from m's positions, normals and the UV set the map reads (tangentUVSet) otherwise, as glTF specifies, so normal maps baked by other tools shade without seams. m comes back as it is when mat has no normal map or m has no UVs; that part draws unperturbed.
func withNormalMapTangents(m render3d.Mesh, mat *Material, written []math3d.Vec4) (render3d.Mesh, bool, error) {
	if !needsTangents(mat) || len(m.UVs) == 0 || len(m.UVs) != len(m.Positions) {
		return m, false, nil
	}
	if len(written) == len(m.Positions) && len(m.Normals) == len(m.Positions) {
		m.Tangents = written[:len(written):len(written)]
		return m, true, nil
	}
	m.Tangents = nil
	if err := generateTangents(&m, tangentUVSet(mat)); err != nil {
		return render3d.Mesh{}, false, err
	}
	return m, true, nil
}

// tangentUVSet returns the UV set the tangents of mat's parts are for: the one its normal map reads, or without one its vector displacement map, its clear coat's normal map or its height map.
func tangentUVSet(mat *Material) uint8 {
	slots := resolveMaterialSlotUVs(mat)
	switch {
	case mat.NormalTexture != nil:
	case mat.DisplacementTexture != nil && mat.Displacement.Vector:
		return slots.Displacement.UVSet
	case mat.ClearcoatNormalTexture != nil && !hasSurfaceExtras(mat):
		uvs, _ := slotTextureUVs(mat)
		return uvs[slotUVClearcoatNormal].UVSet
	case mat.HeightTexture != nil && !hasSurfaceExtras(mat):
		return vertexUVSet(mat)
	}
	return slots.Normal.UVSet
}

// generateTangents gives m MikkTSpace tangents for its UV set set, or for its UVs when it does not have that set.
func generateTangents(m *render3d.Mesh, set uint8) error {
	uvs := m.UVs
	if set == 1 && len(m.UV2s) == len(m.Positions) {
		m.UVs = m.UV2s
	}
	err := m.GenerateMikkTSpaceTangents()
	m.UVs = uvs
	return err
}

// withPrimitiveTangents returns a glTF primitive's mesh m with its tangents, and whether it has them: those withNormalMapTangents gives mat, or, when mat has no normal or height map, written, the primitive's TANGENT, as written when there is one per position and m has a normal and UV per position, so a load/export round trip keeps the attribute (#4101). Renderer uploads and skins tangents only for parts whose material needsTangents, so the kept ones cost no GPU memory.
func withPrimitiveTangents(m render3d.Mesh, mat *Material, written []math3d.Vec4) (render3d.Mesh, bool, error) {
	m, ok, err := withNormalMapTangents(m, mat, written)
	if err != nil || ok || needsTangents(mat) {
		return m, ok, err
	}
	if n := len(m.Positions); n == 0 || len(written) != n || len(m.Normals) != n || len(m.UVs) != n {
		return m, false, nil
	}
	m.Tangents = written[:len(written):len(written)]
	return m, true, nil
}

// drawsNormalMap reports whether Renderer draws p with its material's normal or height map: shadesNormalMap, and p's mesh has tangents.
func drawsNormalMap(p *Part) bool {
	return shadesNormalMap(&p.Material) && hasTangents(p)
}

// drawsVertexColors reports whether Renderer draws p with its glTF COLOR_0 or envelope-skinned vertex colors: it has VertexColors, is not transmissive (the transmissive shader reads the plain vertex layout, so glass draws without vertex colors) and has no custom Shader (render3d.CustomMaterial reads the plain vertex layout too).
func drawsVertexColors(p *Part) bool {
	return (len(p.VertexColors) > 0 || p.dropped != nil && p.dropped.colors) && !drawsTransmission(&p.Material) && p.Material.Shader == nil
}

// partPipeline is the render3d.DrawItem PipelineID Renderer gives p: DrawPipeline of its material, with toonPipelineBit when it draws with cel shading (and then never its normal map), normalMapPipelineBit when it draws its normal map and coloredPipelineBit when it draws vertex colors.
func partPipeline(p *Part) uint32 {
	id := DrawPipeline(p.Material)
	if drawsToon(&p.Material) {
		id |= toonPipelineBit
	} else if drawsNormalMap(p) {
		id |= normalMapPipelineBit
	}
	if drawsVertexColors(p) {
		id |= coloredPipelineBit
	}
	return id
}

// normalMapWGSLEdits turn the lit scene shader into its normal-mapped variant. Each old string must occur in the source.
var normalMapWGSLEdits = []struct{ old, new string }{
	{
		"@group(3) @binding(7) var emissive_samp: sampler;\n",
		`@group(3) @binding(7) var emissive_samp: sampler;

struct NormalMapParams {
	params: vec4<f32>, // x=normal scale, y=parallax depth, z=min layers, w=max layers
}

@group(3) @binding(8) var normal_tex: texture_2d<f32>;
@group(3) @binding(9) var normal_samp: sampler;
@group(3) @binding(10) var<uniform> normal_map: NormalMapParams;
@group(3) @binding(11) var height_tex: texture_2d<f32>;
@group(3) @binding(12) var height_samp: sampler;

fn parallax_height(uv: vec2<f32>) -> f32 {
	return textureSampleLevel(height_tex, height_samp, uv, 0.0).r;
}
` + render3d.ParallaxOcclusionWGSL,
	},
	{
		"\t@location(2) uv: vec2<f32>,\n}\n\nstruct VertexOut {",
		"\t@location(2) uv: vec2<f32>,\n\t@location(3) tangent: vec4<f32>,\n}\n\nstruct VertexOut {",
	},
	{
		"\t@location(4) local_normal: vec3<f32>,\n}\n\n@vertex",
		"\t@location(4) local_normal: vec3<f32>,\n\t@location(5) world_tangent: vec4<f32>,\n}\n\n@vertex",
	},
	{
		"\tout.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;\n",
		`	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	// The tangent follows U and the bitangent V of the UVs the map is sampled at: a negative uv_transform scale on U reverses the tangent, and one on either axis flips the bitangent. A model matrix with a negative determinant (a mirrored part) flips cross(N, T) against the transformed bitangent, so it flips the handedness too.
	let u_sign = select(1.0, -1.0, pbr_draw.uv_transform.x < 0.0);
	let v_sign = select(1.0, -1.0, pbr_draw.uv_transform.y < 0.0);
	let m0 = pbr_draw.model[0].xyz;
	let m1 = pbr_draw.model[1].xyz;
	let m2 = pbr_draw.model[2].xyz;
	let det_sign = select(1.0, -1.0, dot(cross(m0, m1), m2) < 0.0);
	out.world_tangent = vec4<f32>((pbr_draw.model * vec4<f32>(in.tangent.xyz * u_sign, 0.0)).xyz, in.tangent.w * u_sign * v_sign * det_sign);
`,
	},
	{
		"\tlet texel = sample_base_color(in.uv, in.local_pos, in.local_normal);\n",
		`	// Parallax occlusion: march the view ray through the height map in the vertex tangent frame and read every texture at the UVs where it meets the relief. Triplanar parts skip it.
	var p_uv = in.uv;
	if (normal_map.params.y > 0.0 && (pbr_draw.visibility.y & 131072u) == 0u && dot(in.world_normal, in.world_normal) > 1e-12) {
		var pn = normalize(in.world_normal);
		if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
			pn = -pn;
		}
		let pt = in.world_tangent.xyz - pn * dot(pn, in.world_tangent.xyz);
		if (dot(pt, pt) > 1e-12) {
			let ptn = normalize(pt);
			// world_tangent.w points cross(N, T) up the image, against increasing V.
			let pbv = cross(normalize(in.world_normal), ptn) * select(-1.0, 1.0, in.world_tangent.w < 0.0);
			let pv = camera.eye.xyz - in.world_pos * camera.eye.w;
			p_uv = parallax_occlusion_uv(in.uv, vec3<f32>(dot(pv, ptn), dot(pv, pbv), dot(pv, pn)), normal_map.params.y, normal_map.params.z, normal_map.params.w);
		}
	}
	let texel = sample_base_color(p_uv, in.local_pos, in.local_normal);
`,
	},
	{
		"\tlet emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);\n",
		`	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	var normal_texel: vec4<f32>;
	var normal_texel_x: vec4<f32>;
	var normal_texel_y: vec4<f32>;
	var normal_texel_z: vec4<f32>;
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let n_scale = pbr_draw.uv_transform.xy;
		let n_offset = pbr_draw.uv_transform.zw;
		let n_uv_x = vec2<f32>(in.local_pos.z, -in.local_pos.y) * n_scale + n_offset;
		let n_uv_y = vec2<f32>(in.local_pos.x, in.local_pos.z) * n_scale + n_offset;
		let n_uv_z = vec2<f32>(in.local_pos.x, -in.local_pos.y) * n_scale + n_offset;
		normal_texel_x = textureSample(normal_tex, normal_samp, n_uv_x);
		normal_texel_y = textureSample(normal_tex, normal_samp, n_uv_y);
		normal_texel_z = textureSample(normal_tex, normal_samp, n_uv_z);
	} else {
		normal_texel = textureSample(normal_tex, normal_samp, p_uv);
	}
`,
	},
	{
		`	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	let geom_n = n;
`,
		`	// Tangent frame from the vertex tangent (or object-space Whiteout blending for triplanar), never from derivatives, which the software GPU does not have.
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.world_normal, in.world_normal) > 1e-12) {
		n = normalize(in.world_normal);
	}
	// The clear coat keeps the geometric normal: the base normal map does not apply to it.
	var geom_n = n;
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		geom_n = -geom_n;
	}
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		var ln = vec3<f32>(0.0, 1.0, 0.0);
		let ln_len2 = dot(in.local_normal, in.local_normal);
		if (ln_len2 > 1e-12 && ln_len2 < 1e30) {
			ln = in.local_normal / sqrt(ln_len2);
		}
		let tw = triplanar_weights(ln, 4.0);
		let u_sign = select(1.0, -1.0, pbr_draw.uv_transform.x < 0.0);
		let v_sign = select(1.0, -1.0, pbr_draw.uv_transform.y < 0.0);
		let ns = normal_map.params.x;
		let tx = vec3<f32>((normal_texel_x.xy * 2.0 - 1.0) * ns, normal_texel_x.z * 2.0 - 1.0);
		let ty = vec3<f32>((normal_texel_y.xy * 2.0 - 1.0) * ns, normal_texel_y.z * 2.0 - 1.0);
		let tz = vec3<f32>((normal_texel_z.xy * 2.0 - 1.0) * ns, normal_texel_z.z * 2.0 - 1.0);
		let nx = vec3<f32>(tx.z * ln.x, ln.y + tx.y * v_sign, ln.z + tx.x * u_sign);
		let ny = vec3<f32>(ln.x + ty.x * u_sign, ty.z * ln.y, ln.z - ty.y * v_sign);
		let nz = vec3<f32>(ln.x + tz.x * u_sign, ln.y + tz.y * v_sign, tz.z * ln.z);
		let obj_n = nx * tw.x + ny * tw.y + nz * tw.z;
		let wn = (pbr_draw.normal_matrix * vec4<f32>(obj_n, 0.0)).xyz;
		if (dot(wn, wn) > 1e-12) {
			n = normalize(wn);
		}
		if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
			n = -n;
		}
	} else {
		var t = in.world_tangent.xyz - n * dot(n, in.world_tangent.xyz);
		if (dot(t, t) > 1e-12) {
			t = normalize(t);
			var b = cross(n, t) * select(1.0, -1.0, in.world_tangent.w < 0.0);
			if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
				n = -n;
				t = -t;
				b = -b;
			}
			let tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * normal_map.params.x, normal_texel.z * 2.0 - 1.0);
			let perturbed = t * tn.x + b * tn.y + n * tn.z;
			if (dot(perturbed, perturbed) > 1e-12) {
				n = normalize(perturbed);
			}
		} else if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
			n = -n;
		}
	}
`,
	},
}

// normalMappedWGSL returns the normal-mapped variant of the lit scene shader src.
func normalMappedWGSL(src string) (string, error) {
	return applyNormalMapWGSLEdits(src, false)
}

// normalMappedColoredWGSL returns the normal-mapped variant of a vertex-colored lit scene shader src, placing the tangent at @location(4) after @location(3) color.
func normalMappedColoredWGSL(src string) (string, error) {
	return applyNormalMapWGSLEdits(src, true)
}

func applyNormalMapWGSLEdits(src string, colored bool) (string, error) {
	for i, e := range normalMapWGSLEdits {
		old, repl := e.old, e.new
		if i == 5 {
			// The rest of the fragment stage reads its maps at the parallax-shifted UVs too.
			src = strings.ReplaceAll(src, "(in.uv, in.local_pos, in.local_normal)", "(p_uv, in.local_pos, in.local_normal)")
			old = strings.ReplaceAll(old, "in.uv", "p_uv")
			repl = strings.ReplaceAll(repl, "in.uv", "p_uv")
		}
		if colored {
			switch i {
			case 1:
				old = "\t@location(3) color: vec4<f32>,\n}\n\nstruct VertexOut {"
				repl = "\t@location(3) color: vec4<f32>,\n\t@location(4) tangent: vec4<f32>,\n}\n\nstruct VertexOut {"
			case 2:
				old = "\t@location(5) local_normal: vec3<f32>,\n}\n\n@vertex"
				repl = "\t@location(5) local_normal: vec3<f32>,\n\t@location(6) world_tangent: vec4<f32>,\n}\n\n@vertex"
			}
		}
		if !strings.Contains(src, old) {
			return "", fmt.Errorf("scenemodel: normal-mapped shader: the lit shader has no %q", old)
		}
		src = strings.Replace(src, old, repl, 1)
	}
	return src, nil
}

// normalMapTangentLayoutAt is the second vertex buffer of a normal-mapped pipeline: one tangent per vertex at the given shader @location.
func normalMapTangentLayoutAt(location uint32) gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:     normalMapTangentStride,
		StepMode:   gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{{Format: gpu.VertexFloat32x4, Offset: 0, Location: location}},
	}
}

// normalMapTangentLayout is the second vertex buffer of the uncolored normal-mapped pipelines: one tangent per vertex.
func normalMapTangentLayout() gpu.VertexBufferLayout {
	return normalMapTangentLayoutAt(normalMapTangentLocation)
}

// createNormalMapLayout creates the BaseColorGroup layout of the normal-mapped pipelines: the PBR material textures and samplers (bindings 0-7), the normal map and its sampler (8-9), the normal map uniform (10), and the height map and its sampler (11-12).
func (r *Renderer) createNormalMapLayout(label string) error {
	var err error
	r.normalTexLayout, err = r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   label + ".normalmap",
		Entries: normalMapLayoutEntries(false),
	})
	if err != nil {
		return fmt.Errorf("scenemodel: normal map layout: %w", err)
	}
	return nil
}

// normalMapLayoutEntries returns the BaseColorGroup layout entries of the normal-mapped pipelines, with the feature uniform at binding 13 when features is set.
func normalMapLayoutEntries(features bool) []gpu.BindGroupLayoutEntry {
	baseCount := uint32(2 * (1 + materialMapCount))
	entries := make([]gpu.BindGroupLayoutEntry, 0, baseCount+6)
	for b := uint32(0); b < baseCount; b += 2 {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler})
	}
	entries = append(entries,
		gpu.BindGroupLayoutEntry{Binding: baseCount, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		gpu.BindGroupLayoutEntry{Binding: baseCount + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		gpu.BindGroupLayoutEntry{Binding: baseCount + 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		gpu.BindGroupLayoutEntry{Binding: baseCount + 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		gpu.BindGroupLayoutEntry{Binding: baseCount + 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	)
	if features {
		entries = append(entries, gpu.BindGroupLayoutEntry{Binding: baseCount + 5, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	}
	return entries
}

// normalMapEntries returns the bind group entries of sm's normal map, its uniform and its height map (bindings 8-12), with r.white and r.defaultSampler standing in for a missing normal or height map.
func (r *Renderer) normalMapEntries(nm *materialNormalMap) []gpu.BindGroupEntry {
	baseCount := uint32(2 * (1 + materialMapCount))
	tex := func(st *sharedTexture, ss *sharedSampler) (*gpu.Texture, *gpu.Sampler) {
		t, s := r.white, r.defaultSampler
		if st != nil {
			t = st.gpu
		}
		if ss != nil {
			s = ss.gpu
		}
		return t.Texture(), s.Sampler()
	}
	nt, ns := tex(nm.tex, nm.sampler)
	ht, hs := tex(nm.heightTex, nm.heightSampler)
	return []gpu.BindGroupEntry{
		{Binding: baseCount, Texture: nt},
		{Binding: baseCount + 1, Sampler: ns},
		{Binding: baseCount + 2, Buffer: nm.params, Size: normalMapParamsSize},
		{Binding: baseCount + 3, Texture: ht},
		{Binding: baseCount + 4, Sampler: hs},
	}
}

// compileNormalMapShader compiles the normal-mapped variant of the lit scene shader src, vertex-colored when colored is set, as its lit decal variant when the renderer has lit decals.
func (r *Renderer) compileNormalMapShader(src string, colored bool) (*gpu.ShaderModule, error) {
	nsrc, err := applyNormalMapWGSLEdits(src, colored)
	if err != nil {
		return nil, err
	}
	mod, err := r.litShaderModule(nsrc)
	if err != nil {
		if colored {
			return nil, fmt.Errorf("scenemodel: compile colored normal-mapped shader: %w", err)
		}
		return nil, fmt.Errorf("scenemodel: compile normal-mapped shader: %w", err)
	}
	return mod, nil
}

// createNormalMapPipeline creates the normal-mapped variant of the lit pipeline desc using the compiled shader module mod and stores it at r.normalPipes[litPipeIndex(uint32(id))].
func (r *Renderer) createNormalMapPipeline(desc gpu.PipelineDesc, mod *gpu.ShaderModule, id int) error {
	desc.Label += ".normalmap"
	desc.Layouts = append(desc.Layouts[:BaseColorGroup:BaseColorGroup], r.normalTexLayout)
	desc.Vertex.Module = mod
	desc.Fragment.Module = mod
	desc.VertexBuffers = []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), normalMapTangentLayout()}
	pipe, err := r.createPartPipeline(desc)
	if err != nil {
		return fmt.Errorf("scenemodel: normal-mapped pipeline %d: %w", id, err)
	}
	r.normalPipes[litPipeIndex(uint32(id))] = pipe
	return nil
}

// createColoredNormalMapPipeline creates the vertex-colored normal-mapped variant of the lit pipeline desc using the compiled shader module mod and stores it at r.normalColoredPipes[litPipeIndex(uint32(id))].
func (r *Renderer) createColoredNormalMapPipeline(desc gpu.PipelineDesc, mod *gpu.ShaderModule, id int) error {
	desc.Label += ".normalmap"
	desc.Layouts = append(desc.Layouts[:BaseColorGroup:BaseColorGroup], r.normalTexLayout)
	desc.Vertex.Module = mod
	desc.Fragment.Module = mod
	desc.VertexBuffers = []gpu.VertexBufferLayout{render3d.ColoredVertexLayout(), normalMapTangentLayoutAt(coloredNormalMapTangentLocation)}
	pipe, err := r.createPartPipeline(desc)
	if err != nil {
		return fmt.Errorf("scenemodel: colored normal-mapped pipeline %d: %w", id, err)
	}
	r.normalColoredPipes[litPipeIndex(uint32(id))] = pipe
	return nil
}

func encodeTangents(tangents []math3d.Vec4) []byte {
	return appendTangentData(make([]byte, 0, len(tangents)*normalMapTangentStride), tangents)
}

// appendTangentData appends tangents to dst in the layout of the normal-mapped pipelines' tangent vertex buffer, four little-endian float32s each, and returns the extended slice.
func appendTangentData(dst []byte, tangents []math3d.Vec4) []byte {
	for _, t := range tangents {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(t.X))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(t.Y))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(t.Z))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(t.W))
	}
	return dst
}

// uploadTangents creates the tangent vertex buffer of the mesh in slot when m has tangents, and returns nil when it has none. Renderer calls it only for parts whose material needsTangents, the only ones whose pipelines read the buffer, so tangents a part keeps for export alone (#4101) take no GPU memory.
func (r *Renderer) uploadTangents(slot uint32, m render3d.Mesh) (*gpu.Buffer, error) {
	if len(m.Tangents) == 0 || len(m.Tangents) != len(m.Positions) {
		return nil, nil
	}
	data := encodeTangents(m.Tangents)
	buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    fmt.Sprintf("%s.mesh.%d tangents", r.label, slot),
		Size:     uint64(len(data)),
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     data,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	r.residentBufferBytes += buf.Size()
	return buf, nil
}

// updateTangents rewrites buf with m's tangents when it has one per position, such as a morph's tangents morphed by their deltas, or tangents generated for m otherwise, when buf is non-nil and matches m's vertex count.
func (r *Renderer) updateTangents(buf *gpu.Buffer, m render3d.Mesh, mat *Material) {
	if buf == nil || mat == nil || len(m.UVs) == 0 || len(m.UVs) != len(m.Positions) {
		return
	}
	nm, ok, err := withNormalMapTangents(m, mat, m.Tangents)
	if err != nil || !ok || len(nm.Tangents) != len(m.Positions) {
		return
	}
	data := encodeTangents(nm.Tangents)
	if uint64(len(data)) != buf.Size() {
		return
	}
	r.dev.WriteBuffer(buf, 0, data)
}

// releaseTangents closes sm's tangent buffer.
func (r *Renderer) releaseTangents(sm *sharedMesh) {
	if sm.tangents == nil {
		return
	}
	r.residentBufferBytes -= min(r.residentBufferBytes, sm.tangents.Size())
	_ = sm.tangents.Close()
	sm.tangents = nil
}

// materialNormalMap is what a sharedMaterial drawn with its normal or height map holds besides its plain material group: the linear normal map texture and its sampler (nil without a normal map), the linear height map texture and its sampler (nil without a height map), the uniform of their scales and the normal-mapped BaseColorGroup.
type materialNormalMap struct {
	tex           *sharedTexture
	sampler       *sharedSampler
	heightTex     *sharedTexture
	heightSampler *sharedSampler
	params        *gpu.Buffer
	group         *gpu.BindGroup
}

// acquireNormalMap acquires mat's normal and height maps as linear data (shared through Renderer.textures and uploaded asynchronously when allowAsync and an Uploader are set) with their samplers and scale uniform, or returns nil when Renderer draws neither.
func (r *Renderer) acquireNormalMap(obj string, mat *Material, allowAsync bool) (*materialNormalMap, error) {
	if !shadesNormalMap(mat) {
		return nil, nil
	}
	nm := &materialNormalMap{}
	var err error
	var params [normalMapParamsSize]byte
	label := r.label + ".normalmap"
	if t, scale := mat.NormalTexture, effectiveNormalScale(mat.NormalScale); t != nil && scale != 0 {
		if nm.tex, nm.sampler, err = r.acquireMaterialTexture(obj, t, false, 0, allowAsync); err != nil {
			return nil, err
		}
		binary.LittleEndian.PutUint32(params[0:], math.Float32bits(scale))
		label += " " + t.Name
	}
	if depth := effectiveHeightScale(mat); depth != 0 {
		t := mat.HeightTexture
		if nm.heightTex, nm.heightSampler, err = r.acquireMaterialTexture(obj, t, false, 0, allowAsync); err != nil {
			r.releaseNormalMap(nm)
			return nil, err
		}
		minLayers, maxLayers := heightLayers(mat)
		binary.LittleEndian.PutUint32(params[4:], math.Float32bits(depth))
		binary.LittleEndian.PutUint32(params[8:], math.Float32bits(float32(minLayers)))
		binary.LittleEndian.PutUint32(params[12:], math.Float32bits(float32(maxLayers)))
		label += " " + t.Name
	}
	if nm.params, err = r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    label,
		Size:     normalMapParamsSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     params[:],
		Retained: r.opts.Retained,
	}); err != nil {
		r.releaseNormalMap(nm)
		return nil, fmt.Errorf("scenemodel: object %q normal map uniform: %w", obj, err)
	}
	r.residentBufferBytes += normalMapParamsSize
	return nm, nil
}

// bindNormalMap creates sm.normal's BaseColorGroup over sm's base/PBR textures and samplers plus the normal map, its sampler, the scale uniform and the height map with its sampler. It does nothing when sm.normal is nil.
func (r *Renderer) bindNormalMap(sm *sharedMaterial) error {
	nm := sm.normal
	if nm == nil {
		return nil
	}
	entries := append(r.materialBaseEntries(sm), r.normalMapEntries(nm)...)
	bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   r.label + ".normalmap",
		Layout:  r.normalTexLayout,
		Entries: entries,
	})
	if err != nil {
		return err
	}
	nm.group = bg
	return nil
}

// releaseNormalMap closes what acquireNormalMap and bindNormalMap made for nm. It does nothing for a nil nm.
func (r *Renderer) releaseNormalMap(nm *materialNormalMap) {
	if nm == nil {
		return
	}
	if nm.group != nil {
		_ = nm.group.Close()
		nm.group = nil
	}
	if nm.params != nil {
		r.residentBufferBytes -= min(r.residentBufferBytes, normalMapParamsSize)
		_ = nm.params.Close()
		nm.params = nil
	}
	if nm.tex != nil {
		r.releaseTexture(nm.tex)
		nm.tex = nil
	}
	if nm.sampler != nil {
		r.releaseSampler(nm.sampler)
		nm.sampler = nil
	}
	if nm.heightTex != nil {
		r.releaseTexture(nm.heightTex)
		nm.heightTex = nil
	}
	if nm.heightSampler != nil {
		r.releaseSampler(nm.heightSampler)
		nm.heightSampler = nil
	}
}
