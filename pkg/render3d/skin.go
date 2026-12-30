package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/loopsubdiv"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Portable GPU skinning limits, uniform layout, bind group slots, and interleaved vertex layout.
const (
	// MaxSkinJoints is the maximum number of joint matrices stored in one legacy uniform-buffer [GPUSkinPalette]. 128 mat4x4<f32> entries occupy 8192 bytes ([SkinUniformSize]), staying comfortably below WebGL 2 and OpenGL ES 3.0's 16 KiB minimum MAX_UNIFORM_BLOCK_SIZE. For skeletons exceeding 128 joints (up to [MaxBoneTextureJoints]), use [GPUBoneTexture].
	MaxSkinJoints = 128

	// MaxBoneTextureJoints is the maximum number of joints accepted by [SkinnedMesh], [SkinnedMeshFromGLTF], [SkinJointMatricesWithTransform], and [GPUBoneTexture]. 4096 joints cover detailed humanoid, VRM, facial, and cloth/hair rigs inside a 2D FormatRGBA32Float bone texture on backends supporting FormatRGBA32Float (WebGPU, Metal, Vulkan, WebGL 2, GLES 3.0 with float texture support, and the software GPU); backends without FormatRGBA32Float fall back to CPU skinning.
	MaxBoneTextureJoints = 4096

	// SkinUniformSize is the byte size of the skin uniform block that [AppendJointMatrices] writes and [SkinWGSL] declares: MaxSkinJoints * 64 = 8192 bytes.
	SkinUniformSize = MaxSkinJoints * 64

	// SkinGroup is the bind group index of the joint palette ([GPUSkinPalette.BindGroup]) in [SkinWGSL] and the unlit [NewSkinnedMeshPipeline], which binds only [CameraGroup] and the palette. Lit and material pipelines keep group 1 for lights and materials, so they bind the palette at [LitPBRSkinGroup] or [MaterialSkinGroup] instead.
	SkinGroup = 1

	// LitPBRSkinGroup is the bind group index of the joint palette in [LitPBRSkinnedWGSL] ([LitPBRPipelineOptions].SkinLayout), after [CameraGroup], [LightGroup] and [PBRDrawGroup]. It is the slot [FogGroup] and [IBLGroup] use, the last of the four bind groups WebGPU and WebGL 2 guarantee, so a skinned lit PBR draw has neither fog nor IBL.
	LitPBRSkinGroup = 3

	// MaterialSkinGroup is the bind group index of the joint palette in [MaterialSkinnedWGSL] ([MaterialPipelineOptions].SkinLayout), after [CameraGroup] and [MaterialGroup]. It is the slot [MaterialFogGroup] uses, so a skinned material draw has no fog.
	MaterialSkinGroup = 2

	// SkinnedVertexStride is the byte size of one interleaved skinned vertex: position (12 bytes), normal (12 bytes), UV (8 bytes), four joint indices (16 bytes), and four normalized weights (16 bytes).
	SkinnedVertexStride = 64

	// SkinnedPositionOffset is the byte offset of the float32x3 position inside a skinned vertex.
	SkinnedPositionOffset = 0
	// SkinnedNormalOffset is the byte offset of the float32x3 normal inside a skinned vertex.
	SkinnedNormalOffset = 12
	// SkinnedUVOffset is the byte offset of the float32x2 texture coordinate inside a skinned vertex.
	SkinnedUVOffset = 24
	// SkinnedJointsOffset is the byte offset of the uint32x4 joint indices inside a skinned vertex.
	SkinnedJointsOffset = 32
	// SkinnedWeightsOffset is the byte offset of the float32x4 joint weights inside a skinned vertex.
	SkinnedWeightsOffset = 48

	// SkinnedPositionLocation is the shader @location of the position attribute.
	SkinnedPositionLocation = MeshPositionLocation
	// SkinnedNormalLocation is the shader @location of the normal attribute.
	SkinnedNormalLocation = MeshNormalLocation
	// SkinnedUVLocation is the shader @location of the texture coordinate attribute.
	SkinnedUVLocation = MeshUVLocation
	// SkinnedJointsLocation is the shader @location of the uint32x4 joint indices attribute.
	SkinnedJointsLocation = 3
	// SkinnedWeightsLocation is the shader @location of the float32x4 joint weights attribute.
	SkinnedWeightsLocation = 4
)

// ErrInvalidSkin is wrapped by errors returned for malformed skinning attributes, out-of-range joint indices, invalid glTF skin definitions, or oversized joint palettes.
var ErrInvalidSkin = errors.New("render3d: invalid skin")

// SkinWGSL declares the portable joint palette uniform block at @group(1) @binding(0) ([SkinGroup]) and linear blend skinning helpers matching CPU [SkinVertex]. Prepend [CameraWGSL] and SkinWGSL to a custom skinned vertex shader that binds nothing else at group 1, or use [SkinnedMeshWGSL] via [NewSkinnedMeshPipeline]. To draw a skinned mesh with lights or a material, use [LitPBRPipelineOptions].SkinLayout or [MaterialPipelineOptions].SkinLayout, which declare the same helpers at [LitPBRSkinGroup] and [MaterialSkinGroup].
//
// Blending is evaluated per influence as sum_i (skin.joints[j_i] * v) * w_i rather than summing scaled 4x4 matrices first, which is both fewer scalar operations on GPU hardware and exact across every NSGo backend (Metal, D3D11, OpenGL 3.3, WebGPU, WebGL 2, OpenGL ES 3.0, and the software rasterizer).
const SkinWGSL = skinPaletteStructWGSL + "@group(1) @binding(0) var<uniform> skin: SkinPalette;\n" + skinFunctionsWGSL

// skinPaletteStructWGSL declares the joint palette uniform block type; each module that skins adds the binding at its own group.
const skinPaletteStructWGSL = `struct SkinPalette {
	joints: array<mat4x4<f32>, 128>,
}

`

// skinFunctionsWGSL holds the skin_position and skin_normal helpers, which read the palette through the module's skin binding.
const skinFunctionsWGSL = `
fn skin_position(pos: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>) -> vec3<f32> {
	let p = vec4<f32>(pos, 1.0);
	let blended = (skin.joints[joints.x] * p) * weights.x
		+ (skin.joints[joints.y] * p) * weights.y
		+ (skin.joints[joints.z] * p) * weights.z
		+ (skin.joints[joints.w] * p) * weights.w;
	return blended.xyz;
}

fn skin_normal(normal: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>) -> vec3<f32> {
	let n = vec4<f32>(normal, 0.0);
	let blended = (skin.joints[joints.x] * n).xyz * weights.x
		+ (skin.joints[joints.y] * n).xyz * weights.y
		+ (skin.joints[joints.z] * n).xyz * weights.z
		+ (skin.joints[joints.w] * n).xyz * weights.w;
	let len_sq = dot(blended, blended);
	if (len_sq > 1e-12) {
		return normalize(blended);
	}
	return blended;
}
`

// skinnedVertexInWGSL declares the [SkinnedVertexLayout] vertex input every skinned vertex stage reads.
const skinnedVertexInWGSL = `
struct SkinnedVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
}
`

// SkinnedMeshWGSL is the default ready-to-use WGSL module compiled by [NewSkinnedMeshPipeline]. It binds [CameraBuffer] at [CameraGroup] (group 0) and [GPUSkinPalette] at [SkinGroup] (group 1), skins positions and normals with [SkinWGSL], and applies view-aligned shading with normal-based coloring. It has no lights or materials; use [LitPBRSkinnedWGSL] or [MaterialSkinnedWGSL] for those.
const SkinnedMeshWGSL = CameraWGSL + "\n" + SkinWGSL + skinnedVertexInWGSL + `
struct SkinnedVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: SkinnedVertexIn) -> SkinnedVertexOut {
	var out: SkinnedVertexOut;
	let world_pos = skin_position(in.pos, in.joints, in.weights);
	let world_nrm = skin_normal(in.normal, in.joints, in.weights);
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.world = world_pos;
	out.normal = world_nrm;
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: SkinnedVertexOut) -> @location(0) vec4<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.normal, in.normal) > 1e-12) {
		n = normalize(in.normal);
	}
	let v = normalize(camera.eye.xyz - in.world * camera.eye.w);
	let ndotl = max(dot(n, v), 0.0);
	let shade = 0.25 + 0.75 * ndotl;
	let base = vec3<f32>(0.55 + 0.25 * n.x, 0.55 + 0.25 * n.y, 0.6 + 0.25 * n.z);
	return vec4<f32>(base * shade, 1.0);
}
`

// litPBRSkinnedPreludeWGSL is [LitPBRWGSL]'s declarations with the joint palette at [LitPBRSkinGroup] and a vertex stage that skins each vertex before applying the per-draw model and normal matrices.
const litPBRSkinnedPreludeWGSL = litPBRDeclarationsWGSL + "\n" + skinPaletteStructWGSL + "@group(3) @binding(0) var<uniform> skin: SkinPalette;\n" + skinFunctionsWGSL + skinnedVertexInWGSL + `
@vertex
fn vs_main(in: SkinnedVertexIn) -> PBRVertexOut {
	var out: PBRVertexOut;
	let skinned = skin_position(in.pos, in.joints, in.weights);
	let world = pbr_draw.model * vec4<f32>(skinned, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(skin_normal(in.normal, in.joints, in.weights), 0.0)).xyz;
	return out;
}
`

// LitPBRSkinnedWGSL is [LitPBRWGSL] for [GPUSkinnedMesh] vertices ([SkinnedVertexLayout]): it binds the joint palette at [LitPBRSkinGroup] (group 3) and shades with the scene lights at [LightGroup] and the per-draw [PBRDrawUniform] at [PBRDrawGroup]. [NewLitPBRPipelineWithOptions] compiles it when [LitPBRPipelineOptions].SkinLayout is set.
const LitPBRSkinnedWGSL = litPBRSkinnedPreludeWGSL + litPBRFragmentHeadWGSL + litPBRSRGBEndingWGSL

// litPBRSkinnedLinearWGSL is [LitPBRSkinnedWGSL] writing the lit linear color without sRGB encoding, for [LitPBRPipelineOptions].LinearOutput.
const litPBRSkinnedLinearWGSL = litPBRSkinnedPreludeWGSL + litPBRFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

// materialSkinnedHeadWGSL is [MaterialWGSL]'s declarations and fragment head with the joint palette at [MaterialSkinGroup] and a vertex stage that skins each vertex into world space.
const materialSkinnedHeadWGSL = CameraWGSL + MaterialBindingsWGSL + "\n" + skinPaletteStructWGSL + "@group(2) @binding(0) var<uniform> skin: SkinPalette;\n" + skinFunctionsWGSL + skinnedVertexInWGSL + materialVertexOutWGSL + `
@vertex
fn vs_main(in: SkinnedVertexIn) -> MaterialVertexOut {
	var out: MaterialVertexOut;
	let world_pos = skin_position(in.pos, in.joints, in.weights);
	out.clip_pos = mat_apply_depth_layer(camera.view_proj * vec4<f32>(world_pos, 1.0), camera.proj, bitcast<f32>(material.visibility.w));
	out.world_pos = world_pos;
	out.world_normal = skin_normal(in.normal, in.joints, in.weights);
	out.uv = in.uv;
	return out;
}
` + materialFragmentHeadWGSL

// MaterialSkinnedWGSL is [MaterialWGSL] for [GPUSkinnedMesh] vertices ([SkinnedVertexLayout]): it binds the joint palette at [MaterialSkinGroup] (group 2) next to a [GPUMaterial] at [MaterialGroup], so a skinned glTF character draws with its textures. [NewMaterialPipeline] compiles it when [MaterialPipelineOptions].SkinLayout is set.
const MaterialSkinnedWGSL = materialSkinnedHeadWGSL + `	let srgb_rgb = material_tonemap_srgb(linear_rgb);
` + materialStagesTailWGSL

// materialSkinnedLinearWGSL is [MaterialSkinnedWGSL] writing the linear radiance, for [MaterialPipelineOptions].LinearOutput.
const materialSkinnedLinearWGSL = materialSkinnedHeadWGSL + `	let srgb_rgb = linear_rgb;
` + materialStagesTailWGSL

// SkinnedMesh is indexed or non-indexed triangle-list geometry with up to four joint influences per vertex, ready to upload with [UploadSkinnedMesh].
//
// Positions, Joints, and Weights are required and must have equal length. Normals, UVs, Colors, LinearColors, Tangents, UV2s and each set of ExtraUVs and ExtraColors are optional (empty or one entry per position). Indices is optional (empty for non-indexed triangle lists). JointCount optionally records the skin's joint count; when > 0, [SkinnedMesh.Validate] enforces that every joint index is strictly less than JointCount (and JointCount <= [MaxBoneTextureJoints]). When JointCount == 0, every joint index must be strictly less than [MaxBoneTextureJoints]. Meshes with more than [MaxSkinJoints] joints render via [GPUBoneTexture] (and [UploadFullSkinnedMesh] or [UploadSkinnedMesh]).
type SkinnedMesh struct {
	Positions  []math3d.Vec3
	Normals    []math3d.Vec3
	UVs        []math3d.Vec2
	Joints     [][4]uint16
	Weights    []math3d.Vec4
	Indices    []uint32
	JointCount int
	// Colors, LinearColors, Tangents and UV2s are optional per-vertex data for CPU mesh operations (such as [SimplifySkinnedMesh] and [SubdivideSkinned]) and future extended layouts. As in [Mesh], Colors holds 8-bit packed sRGB colors and LinearColors linear RGBA float32 colors (glTF COLOR_0).
	Colors       []core.Color
	LinearColors []math3d.Vec4
	Tangents     []math3d.Vec4
	UV2s         []math3d.Vec2
	// ExtraUVs holds the UV sets after UVs and UV2s, ExtraUVs[i] being glTF TEXCOORD_(i+2), as in [Mesh]. [SimplifySkinnedMesh] and [SubdivideSkinned] drop them.
	ExtraUVs [][]math3d.Vec2
	// ExtraColors holds the linear RGBA vertex color sets after LinearColors (COLOR_0), ExtraColors[i] being glTF COLOR_(i+1), as in [Mesh]. [SimplifySkinnedMesh] and [SubdivideSkinned] drop them.
	ExtraColors [][]math3d.Vec4
}

// NormalizeSkinWeights normalizes non-negative joint weights so their sum equals 1. The weights are divided by their largest component before summing, so large finite weights such as 4 x 3e38 normalize to (0.25, 0.25, 0.25, 0.25) instead of overflowing. If a weight is not finite or the sum is zero or negative, it falls back to (1, 0, 0, 0) so vertices stay rigidly attached to their first joint instead of collapsing to the origin.
func NormalizeSkinWeights(w math3d.Vec4) math3d.Vec4 {
	return loopsubdiv.NormalizeWeights(w)
}

// MaxSkinInfluences is the number of joint influences a skinned vertex keeps: one glTF JOINTS_n / WEIGHTS_n set.
const MaxSkinInfluences = 4

// SkinInfluenceLoss summarizes the weight dropped when skinned vertices with more than [MaxSkinInfluences] non-zero joint influences keep only their largest ones.
type SkinInfluenceLoss struct {
	// Vertices counts the vertices that had more than MaxSkinInfluences non-zero influences.
	Vertices int
	// MaxDropped is the largest share of one vertex's total weight that was dropped, in [0, 1).
	MaxDropped float32
}

// Add counts one vertex that dropped share dropped of its weight, as [GLTFSkinInfluences] returns it; a dropped share of 0 counts nothing.
func (l *SkinInfluenceLoss) Add(dropped float32) {
	if dropped <= 0 {
		return
	}
	l.Vertices++
	l.MaxDropped = max(l.MaxDropped, dropped)
}

// Merge adds the vertices of o to l.
func (l *SkinInfluenceLoss) Merge(o SkinInfluenceLoss) {
	l.Vertices += o.Vertices
	l.MaxDropped = max(l.MaxDropped, o.MaxDropped)
}

// GLTFSkinInfluences returns the joint influences of vertex v of prim, which must index prim.Joints0 and prim.Weights0, with the weights normalized as [NormalizeSkinWeights] does, and the share of the vertex's total weight it dropped.
//
// When no other complete skinning set (prim.Joints[n] and prim.Weights[n], n >= 1, each with one entry per position) gives v a positive weight, the result is JOINTS_0 and the normalized WEIGHTS_0 unchanged and nothing is dropped. Otherwise the positive influences of every complete set are merged, weights of the same joint added, and the [MaxSkinInfluences] largest are kept (ties keep set and slot order) and renormalized; dropped is the weight of the rest divided by the vertex's total weight, so it is positive exactly when the vertex had more than MaxSkinInfluences influences.
func GLTFSkinInfluences(prim *gltf.Primitive, v int) (joints [4]uint16, weights math3d.Vec4, dropped float32) {
	n := len(prim.Positions)
	extra := false
	for set := 1; set < len(prim.Joints) && set < len(prim.Weights); set++ {
		if len(prim.Joints[set]) == n && len(prim.Weights[set]) == n {
			w := prim.Weights[set][v]
			if w.X > 0 || w.Y > 0 || w.Z > 0 || w.W > 0 {
				extra = true
				break
			}
		}
	}
	if !extra {
		return prim.Joints0[v], NormalizeSkinWeights(prim.Weights0[v]), 0
	}
	type influence struct {
		joint  uint16
		weight float64
	}
	var buf [16]influence
	list := buf[:0]
	add := func(js [4]uint16, w math3d.Vec4) {
		ws := [4]float32{w.X, w.Y, w.Z, w.W}
		for k, wk := range ws {
			// A negative or non-finite weight is invalid glTF; it carries no influence here.
			if !(wk > 0) || !finite(wk) {
				continue
			}
			found := false
			for i := range list {
				if list[i].joint == js[k] {
					list[i].weight += float64(wk)
					found = true
					break
				}
			}
			if !found {
				list = append(list, influence{joint: js[k], weight: float64(wk)})
			}
		}
	}
	add(prim.Joints0[v], prim.Weights0[v])
	for set := 1; set < len(prim.Joints) && set < len(prim.Weights); set++ {
		if len(prim.Joints[set]) == n && len(prim.Weights[set]) == n {
			add(prim.Joints[set][v], prim.Weights[set][v])
		}
	}
	// A stable insertion sort by descending weight keeps equal weights in set and slot order.
	for i := 1; i < len(list); i++ {
		for k := i; k > 0 && list[k].weight > list[k-1].weight; k-- {
			list[k], list[k-1] = list[k-1], list[k]
		}
	}
	var total, kept float64
	var ws [4]float32
	for i, in := range list {
		total += in.weight
		if i < MaxSkinInfluences {
			kept += in.weight
			joints[i] = in.joint
			ws[i] = float32(in.weight)
		}
	}
	if total > 0 {
		dropped = float32((total - kept) / total)
	}
	return joints, NormalizeSkinWeights(math3d.Vec4{X: ws[0], Y: ws[1], Z: ws[2], W: ws[3]}), dropped
}

// GLTFSkinInfluenceLoss returns the weight [GLTFSkinInfluences] drops over every vertex of prim, or none when prim has no JOINTS_0 and WEIGHTS_0 entry per position.
func GLTFSkinInfluenceLoss(prim *gltf.Primitive) SkinInfluenceLoss {
	var loss SkinInfluenceLoss
	n := len(prim.Positions)
	if len(prim.Joints0) != n || len(prim.Weights0) != n {
		return loss
	}
	for v := range n {
		_, _, dropped := GLTFSkinInfluences(prim, v)
		loss.Add(dropped)
	}
	return loss
}

// SkinnedMeshFromGLTF extracts and validates a [SkinnedMesh] from a glTF 2.0 triangle primitive and its associated skin, normalizing vertex weights so their four components sum to 1. A vertex with more than four influences across the primitive's JOINTS_n / WEIGHTS_n sets keeps its four largest, as [GLTFSkinInfluences] selects them. TEXCOORD_1 becomes UV2s, TEXCOORD_2 and up ExtraUVs, COLOR_0 LinearColors, and COLOR_1 and up ExtraColors. Geometry errors wrap [ErrInvalidMesh] and skinning errors wrap [ErrInvalidSkin].
func SkinnedMeshFromGLTF(prim gltf.Primitive, skin gltf.Skin) (SkinnedMesh, error) {
	if prim.Mode != gltf.ModeTriangles {
		return SkinnedMesh{}, fmt.Errorf("%w: glTF primitive mode %d is not triangles", ErrInvalidMesh, prim.Mode)
	}
	if len(skin.Joints) == 0 {
		return SkinnedMesh{}, fmt.Errorf("%w: glTF skin has no joints", ErrInvalidSkin)
	}
	if len(skin.Joints) > MaxBoneTextureJoints {
		return SkinnedMesh{}, fmt.Errorf("%w: glTF skin has %d joints, exceeding MaxBoneTextureJoints (%d)", ErrInvalidSkin, len(skin.Joints), MaxBoneTextureJoints)
	}
	n := len(prim.Positions)
	if len(prim.Weights0) != n {
		return SkinnedMesh{}, fmt.Errorf("%w: %d WEIGHTS_0 entries for %d positions", ErrInvalidSkin, len(prim.Weights0), n)
	}
	for set := 1; set < len(prim.Weights); set++ {
		for i, w := range prim.Weights[set] {
			if err := validateWeights(i, w); err != nil {
				return SkinnedMesh{}, fmt.Errorf("WEIGHTS_%d: %w", set, err)
			}
		}
	}
	normWeights := make([]math3d.Vec4, n)
	joints, copied := prim.Joints0, false
	for i, w := range prim.Weights0 {
		if err := validateWeights(i, w); err != nil {
			return SkinnedMesh{}, err
		}
		if len(prim.Joints0) != n {
			// Validate reports the joint count mismatch.
			normWeights[i] = NormalizeSkinWeights(w)
			continue
		}
		j, nw, _ := GLTFSkinInfluences(&prim, i)
		if j != prim.Joints0[i] && !copied {
			// Merging moved an influence, so the primitive's own JOINTS_0 is copied before it is changed.
			joints, copied = slices.Clone(prim.Joints0), true
		}
		joints[i], normWeights[i] = j, nw
	}
	sm := SkinnedMesh{
		Positions:    prim.Positions,
		Normals:      prim.Normals,
		UVs:          prim.TexCoords0,
		Joints:       joints,
		Weights:      normWeights,
		Indices:      prim.Indices,
		JointCount:   len(skin.Joints),
		Tangents:     prim.Tangents,
		UV2s:         prim.TexCoords1,
		ExtraUVs:     gltfExtraUVs(prim),
		LinearColors: prim.Colors0,
		ExtraColors:  gltfExtraColors(prim),
	}
	if err := sm.Validate(); err != nil {
		return SkinnedMesh{}, err
	}
	return sm, nil
}

// SkinnedMeshesFromGLTFNode extracts every triangle primitive of doc's skinned mesh node at nodeIndex against its referenced skin.
func SkinnedMeshesFromGLTFNode(doc *gltf.Document, nodeIndex int) ([]SkinnedMesh, error) {
	if doc == nil {
		return nil, fmt.Errorf("%w: nil glTF document", ErrInvalidSkin)
	}
	if nodeIndex < 0 || nodeIndex >= len(doc.Nodes) {
		return nil, fmt.Errorf("%w: node index %d out of range for %d nodes", ErrInvalidSkin, nodeIndex, len(doc.Nodes))
	}
	node := doc.Nodes[nodeIndex]
	if node.Mesh < 0 || node.Mesh >= len(doc.Meshes) {
		return nil, fmt.Errorf("%w: node %d has no valid mesh (%d)", ErrInvalidSkin, nodeIndex, node.Mesh)
	}
	if node.Skin < 0 || node.Skin >= len(doc.Skins) {
		return nil, fmt.Errorf("%w: node %d has no valid skin (%d)", ErrInvalidSkin, nodeIndex, node.Skin)
	}
	mesh := doc.Meshes[node.Mesh]
	skin := doc.Skins[node.Skin]
	if len(mesh.Primitives) == 0 {
		return nil, fmt.Errorf("%w: mesh %d has no primitives", ErrInvalidMesh, node.Mesh)
	}
	out := make([]SkinnedMesh, 0, len(mesh.Primitives))
	for i, prim := range mesh.Primitives {
		sm, err := SkinnedMeshFromGLTF(prim, skin)
		if err != nil {
			return nil, fmt.Errorf("primitive %d: %w", i, err)
		}
		out = append(out, sm)
	}
	return out, nil
}

// Validate checks both the triangle geometry and optional per-vertex attributes (wrapping [ErrInvalidMesh]) and the skinning attributes (wrapping [ErrInvalidSkin]): matching Joints and Weights counts, JointCount in [0, MaxBoneTextureJoints], finite non-negative weights, and every joint index strictly below JointCount (or [MaxBoneTextureJoints] when JointCount == 0).
func (m SkinnedMesh) Validate() error {
	base := Mesh{
		Positions:    m.Positions,
		Normals:      m.Normals,
		UVs:          m.UVs,
		Indices:      m.Indices,
		Colors:       m.Colors,
		LinearColors: m.LinearColors,
		Tangents:     m.Tangents,
		UV2s:         m.UV2s,
		ExtraUVs:     m.ExtraUVs,
		ExtraColors:  m.ExtraColors,
	}
	if err := base.Validate(); err != nil {
		return err
	}
	if m.JointCount < 0 {
		return fmt.Errorf("%w: negative joint count %d", ErrInvalidSkin, m.JointCount)
	}
	if m.JointCount > MaxBoneTextureJoints {
		return fmt.Errorf("%w: joint count %d exceeds MaxBoneTextureJoints (%d)", ErrInvalidSkin, m.JointCount, MaxBoneTextureJoints)
	}
	n := len(m.Positions)
	if len(m.Joints) != n {
		return fmt.Errorf("%w: %d joint entries for %d positions", ErrInvalidSkin, len(m.Joints), n)
	}
	if len(m.Weights) != n {
		return fmt.Errorf("%w: %d weight entries for %d positions", ErrInvalidSkin, len(m.Weights), n)
	}
	limit := MaxBoneTextureJoints
	if m.JointCount > 0 {
		limit = m.JointCount
	}
	for i, js := range m.Joints {
		for k, j := range js {
			if int(j) >= limit {
				return fmt.Errorf("%w: vertex %d joint[%d] = %d out of range [0, %d)", ErrInvalidSkin, i, k, j, limit)
			}
		}
	}
	for i, w := range m.Weights {
		if err := validateWeights(i, w); err != nil {
			return err
		}
	}
	return nil
}

func validateWeights(vertex int, w math3d.Vec4) error {
	if !finite(w.X) || !finite(w.Y) || !finite(w.Z) || !finite(w.W) {
		return fmt.Errorf("%w: vertex %d weights are not finite", ErrInvalidSkin, vertex)
	}
	if w.X < 0 || w.Y < 0 || w.Z < 0 || w.W < 0 {
		return fmt.Errorf("%w: vertex %d has negative weight %v", ErrInvalidSkin, vertex, w)
	}
	return nil
}

// VertexCount returns the number of vertices, len(m.Positions).
func (m SkinnedMesh) VertexCount() int { return len(m.Positions) }

// Indexed reports whether m has an index list.
func (m SkinnedMesh) Indexed() bool { return len(m.Indices) != 0 }

// IndexFormat returns [gpu.IndexUint16] when every vertex fits below 0xFFFF (avoiding WebGL 2's fixed primitive restart index), otherwise [gpu.IndexUint32].
func (m SkinnedMesh) IndexFormat() gpu.IndexFormat {
	if len(m.Positions) <= maxUint16Vertices {
		return gpu.IndexUint16
	}
	return gpu.IndexUint32
}

// Bounds returns the axis-aligned box around the unskinned m.Positions in the mesh's own space, or [math3d.AABBEmpty] when m has none. It is not where the mesh is drawn: the skinned pipelines place vertices with the joint matrices, which move, rotate and animate them, so cull and frame a skinned mesh with [SkinnedBounds] instead.
func (m SkinnedMesh) Bounds() math3d.AABB {
	if len(m.Positions) == 0 {
		return math3d.AABBEmpty()
	}
	minV := m.Positions[0]
	maxV := m.Positions[0]
	for _, p := range m.Positions[1:] {
		if p.X < minV.X {
			minV.X = p.X
		}
		if p.Y < minV.Y {
			minV.Y = p.Y
		}
		if p.Z < minV.Z {
			minV.Z = p.Z
		}
		if p.X > maxV.X {
			maxV.X = p.X
		}
		if p.Y > maxV.Y {
			maxV.Y = p.Y
		}
		if p.Z > maxV.Z {
			maxV.Z = p.Z
		}
	}
	return math3d.AABB{Min: minV, Max: maxV}
}

// SkinnedBounds returns a conservative axis-aligned box around a skinned mesh drawn with joints: the union of bind (the mesh's [SkinnedMesh.Bounds] or [GPUSkinnedMesh.Bounds]) transformed by every joint matrix. Each skinned vertex is a weighted average of the vertex under its joints' matrices, so it lies inside that union for any pose. With an empty joints slice it returns bind unchanged, matching how [GPUSkinPalette] pads unused slots with identity matrices. It does not allocate.
func SkinnedBounds(bind math3d.AABB, joints []math3d.Mat4) math3d.AABB {
	if bind.Empty() || len(joints) == 0 {
		return bind
	}
	out := math3d.AABBEmpty()
	for i := range joints {
		out = out.Union(bind.Transform(joints[i]))
	}
	return out
}

// VertexDataSize returns the byte length [SkinnedMesh.AppendVertexData] appends.
func (m SkinnedMesh) VertexDataSize() int { return len(m.Positions) * SkinnedVertexStride }

// IndexDataSize returns the 4-byte-padded byte length [SkinnedMesh.AppendIndexData] appends, or zero for a non-indexed mesh.
func (m SkinnedMesh) IndexDataSize() int {
	n := len(m.Indices)
	if m.IndexFormat() == gpu.IndexUint32 {
		return n * 4
	}
	return (n*2 + 3) &^ 3
}

// AppendVertexData appends m's skinned vertices to dst in the little-endian interleaved layout of [SkinnedVertexLayout] and returns the extended slice. Missing normals and UVs are written as zeros; joint weights are normalized via [NormalizeSkinWeights] so every vertex sums to 1. It allocates only when dst lacks capacity for [SkinnedMesh.VertexDataSize] more bytes. Call [SkinnedMesh.Validate] before encoding untrusted data.
func (m SkinnedMesh) AppendVertexData(dst []byte) []byte {
	n := len(m.Positions)
	if n == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, n*SkinnedVertexStride)
	out := dst[start:]
	pos := m.Positions
	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n
	hasJoints := len(m.Joints) == n
	hasWeights := len(m.Weights) == n

	if hasNormals && hasUVs && hasJoints && hasWeights {
		nrm := m.Normals[:n]
		uvs := m.UVs[:n]
		jnts := m.Joints[:n]
		wgts := m.Weights[:n]
		_ = out[n*SkinnedVertexStride-1]
		for i, p := range pos {
			nr := nrm[i]
			uv := uvs[i]
			j := jnts[i]
			w := NormalizeSkinWeights(wgts[i])
			v := out[:SkinnedVertexStride:SkinnedVertexStride]
			_ = v[63]
			binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint32(v[12:16], math.Float32bits(nr.X))
			binary.LittleEndian.PutUint32(v[16:20], math.Float32bits(nr.Y))
			binary.LittleEndian.PutUint32(v[20:24], math.Float32bits(nr.Z))
			binary.LittleEndian.PutUint32(v[24:28], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:32], math.Float32bits(uv.Y))
			binary.LittleEndian.PutUint32(v[32:36], uint32(j[0]))
			binary.LittleEndian.PutUint32(v[36:40], uint32(j[1]))
			binary.LittleEndian.PutUint32(v[40:44], uint32(j[2]))
			binary.LittleEndian.PutUint32(v[44:48], uint32(j[3]))
			binary.LittleEndian.PutUint32(v[48:52], math.Float32bits(w.X))
			binary.LittleEndian.PutUint32(v[52:56], math.Float32bits(w.Y))
			binary.LittleEndian.PutUint32(v[56:60], math.Float32bits(w.Z))
			binary.LittleEndian.PutUint32(v[60:64], math.Float32bits(w.W))
			out = out[SkinnedVertexStride:]
		}
		return dst
	}

	_ = out[n*SkinnedVertexStride-1]
	for i, p := range pos {
		v := out[:SkinnedVertexStride:SkinnedVertexStride]
		_ = v[63]
		binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
		if hasNormals {
			nr := m.Normals[i]
			binary.LittleEndian.PutUint32(v[12:16], math.Float32bits(nr.X))
			binary.LittleEndian.PutUint32(v[16:20], math.Float32bits(nr.Y))
			binary.LittleEndian.PutUint32(v[20:24], math.Float32bits(nr.Z))
		} else {
			clear(v[SkinnedNormalOffset:SkinnedUVOffset])
		}
		if hasUVs {
			uv := m.UVs[i]
			binary.LittleEndian.PutUint32(v[24:28], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:32], math.Float32bits(uv.Y))
		} else {
			clear(v[SkinnedUVOffset:SkinnedJointsOffset])
		}
		if hasJoints {
			j := m.Joints[i]
			binary.LittleEndian.PutUint32(v[32:36], uint32(j[0]))
			binary.LittleEndian.PutUint32(v[36:40], uint32(j[1]))
			binary.LittleEndian.PutUint32(v[40:44], uint32(j[2]))
			binary.LittleEndian.PutUint32(v[44:48], uint32(j[3]))
		} else {
			clear(v[SkinnedJointsOffset:SkinnedWeightsOffset])
		}
		w := math3d.Vec4{X: 1}
		if hasWeights {
			w = NormalizeSkinWeights(m.Weights[i])
		}
		binary.LittleEndian.PutUint32(v[48:52], math.Float32bits(w.X))
		binary.LittleEndian.PutUint32(v[52:56], math.Float32bits(w.Y))
		binary.LittleEndian.PutUint32(v[56:60], math.Float32bits(w.Z))
		binary.LittleEndian.PutUint32(v[60:64], math.Float32bits(w.W))
		out = out[SkinnedVertexStride:]
	}
	return dst
}

// AppendIndexData appends m's indices to dst at [SkinnedMesh.IndexFormat] width, little-endian and zero-padded to a 4-byte multiple, allocating only when dst lacks capacity.
func (m SkinnedMesh) AppendIndexData(dst []byte) []byte {
	return Mesh{Positions: m.Positions, Indices: m.Indices}.AppendIndexData(dst)
}

// SkinnedVertexLayout returns the vertex buffer layout of every [GPUSkinnedMesh] for [gpu.PipelineDesc].VertexBuffers: one per-vertex buffer of [SkinnedVertexStride] (64) bytes with position (@location(0)), normal (@location(1)), UV (@location(2)), joint indices (@location(3), uint32x4), and normalized weights (@location(4), float32x4). Each call returns a fresh Attributes slice.
func SkinnedVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   SkinnedVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: SkinnedPositionOffset, Location: SkinnedPositionLocation},
			{Format: gpu.VertexFloat32x3, Offset: SkinnedNormalOffset, Location: SkinnedNormalLocation},
			{Format: gpu.VertexFloat32x2, Offset: SkinnedUVOffset, Location: SkinnedUVLocation},
			{Format: gpu.VertexUint32x4, Offset: SkinnedJointsOffset, Location: SkinnedJointsLocation},
			{Format: gpu.VertexFloat32x4, Offset: SkinnedWeightsOffset, Location: SkinnedWeightsLocation},
		},
	}
}

// GPUSkinnedMesh is a [SkinnedMesh] uploaded to GPU vertex and optional index buffers scoped to the [*core.Scope] passed to [UploadSkinnedMesh].
type GPUSkinnedMesh struct {
	vertices    *gpu.Buffer
	indices     *gpu.Buffer
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
	jointCount  int
	bounds      math3d.AABB
}

// UploadSkinnedMesh validates m and uploads its interleaved skinned vertex buffer and optional index buffer to dev, owned by cx. Set opts.Retained to keep a CPU copy so NSGo recreates the buffers automatically after a device loss.
func UploadSkinnedMesh(cx *core.Scope, dev *gpu.Device, m SkinnedMesh, opts MeshUpload) (*GPUSkinnedMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	return uploadSkinnedMesh(m, opts, func(desc gpu.BufferDesc) (*gpu.Buffer, error) {
		return dev.CreateBuffer(cx, desc)
	})
}

func uploadSkinnedMesh(m SkinnedMesh, opts MeshUpload, create func(gpu.BufferDesc) (*gpu.Buffer, error)) (*GPUSkinnedMesh, error) {
	g := &GPUSkinnedMesh{
		vertexCount: uint32(len(m.Positions)),
		indexCount:  uint32(len(m.Indices)),
		indexFormat: m.IndexFormat(),
		jointCount:  m.JointCount,
		bounds:      m.Bounds(),
	}
	label := opts.Label
	if label == "" {
		label = "skinned mesh"
	}
	bp := meshStagingPool.Get().(*[]byte)
	staging := m.AppendVertexData((*bp)[:0])
	var err error
	g.vertices, err = create(gpu.BufferDesc{
		Label:    label + " vertices",
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     staging,
		Retained: opts.Retained,
	})
	if err != nil {
		if cap(staging) <= maxPooledStagingBytes {
			*bp = staging[:0]
			meshStagingPool.Put(bp)
		}
		return nil, err
	}
	if m.Indexed() {
		staging = m.AppendIndexData(staging[:0])
		g.indices, err = create(gpu.BufferDesc{
			Label:    label + " indices",
			Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
			Data:     staging,
			Retained: opts.Retained,
		})
		if err != nil {
			if cap(staging) <= maxPooledStagingBytes {
				*bp = staging[:0]
				meshStagingPool.Put(bp)
			}
			_ = g.vertices.Close()
			return nil, err
		}
	}
	if cap(staging) <= maxPooledStagingBytes {
		*bp = staging[:0]
		meshStagingPool.Put(bp)
	}
	return g, nil
}

// VertexBuffer returns the interleaved skinned vertex buffer described by [SkinnedVertexLayout].
func (g *GPUSkinnedMesh) VertexBuffer() *gpu.Buffer { return g.vertices }

// IndexBuffer returns the index buffer, or nil for a non-indexed skinned mesh.
func (g *GPUSkinnedMesh) IndexBuffer() *gpu.Buffer { return g.indices }

// IndexFormat returns the width of the index buffer's entries.
func (g *GPUSkinnedMesh) IndexFormat() gpu.IndexFormat { return g.indexFormat }

// Indexed reports whether the skinned mesh draws through an index buffer.
func (g *GPUSkinnedMesh) Indexed() bool { return g.indices != nil }

// VertexCount returns the number of vertices in the vertex buffer.
func (g *GPUSkinnedMesh) VertexCount() uint32 { return g.vertexCount }

// IndexCount returns the number of indices, or zero for a non-indexed mesh.
func (g *GPUSkinnedMesh) IndexCount() uint32 { return g.indexCount }

// JointCount returns the joint count recorded on the source [SkinnedMesh] (0 if unspecified).
func (g *GPUSkinnedMesh) JointCount() int { return g.jointCount }

// Triangles returns the number of triangles one draw of the mesh rasterizes.
func (g *GPUSkinnedMesh) Triangles() uint32 {
	if g.indices != nil {
		return g.indexCount / 3
	}
	return g.vertexCount / 3
}

// Bounds returns the unskinned box [SkinnedMesh.Bounds] computed at upload. Pass it to [SkinnedBounds] with the frame's joint matrices to get a box around the drawn mesh for culling.
func (g *GPUSkinnedMesh) Bounds() math3d.AABB { return g.bounds }

// ByteSize returns the GPU memory held by the mesh's buffers, or 0 for a nil mesh.
func (g *GPUSkinnedMesh) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	n := g.vertices.Size()
	if g.indices != nil {
		n += g.indices.Size()
	}
	return n
}

// Valid reports whether the skinned mesh's buffers are open and belong to a live device.
func (g *GPUSkinnedMesh) Valid() bool {
	if g == nil || !g.vertices.Valid() {
		return false
	}
	return g.indices == nil || g.indices.Valid()
}

// Bind binds the vertex buffer to slot 0 and, for an indexed mesh, the index buffer to pass. It binds nothing when the mesh is not [GPUSkinnedMesh.Valid].
func (g *GPUSkinnedMesh) Bind(pass *gpu.RenderPass) {
	if !g.Valid() {
		return
	}
	pass.SetVertexBuffer(0, g.vertices, 0)
	if g.indices != nil {
		pass.SetIndexBuffer(g.indices, g.indexFormat, 0)
	}
}

// Draw binds the skinned mesh to pass and issues one draw call. The pass must already have a pipeline whose vertex buffer 0 is [SkinnedVertexLayout] and a [GPUSkinPalette] bound at the pipeline's skin group ([SkinGroup], [LitPBRSkinGroup] or [MaterialSkinGroup]). When the mesh is not valid it records nothing.
func (g *GPUSkinnedMesh) Draw(pass *gpu.RenderPass) {
	if !g.Valid() {
		return
	}
	g.Bind(pass)
	if g.indices != nil {
		pass.DrawIndexed(g.indexCount, 0, 0)
		return
	}
	pass.Draw(g.vertexCount, 0)
}

// Close releases the mesh's GPU buffers immediately. It is safe to call more than once.
func (g *GPUSkinnedMesh) Close() error {
	if g == nil {
		return nil
	}
	err := g.vertices.Close()
	if g.indices != nil {
		err = errors.Join(err, g.indices.Close())
	}
	return err
}

// SkinVertex evaluates linear blend skinning on the CPU, matching [SkinWGSL]'s skin_position and skin_normal helpers. Weights are normalized via [NormalizeSkinWeights]; any joint index at or beyond len(matrices) evaluates as the identity matrix, matching how [GPUSkinPalette] pads unused slots.
func SkinVertex(pos, normal math3d.Vec3, joints [4]uint16, weights math3d.Vec4, matrices []math3d.Mat4) (skinnedPos, skinnedNormal math3d.Vec3) {
	w := NormalizeSkinWeights(weights)
	ws := [4]float32{w.X, w.Y, w.Z, w.W}
	p4 := pos.Vec4(1)
	n4 := normal.Vec4(0)
	var outP math3d.Vec4
	var outN math3d.Vec3
	for k := range 4 {
		wk := ws[k]
		if wk == 0 {
			continue
		}
		var m math3d.Mat4
		if idx := int(joints[k]); idx < len(matrices) {
			m = matrices[idx]
		} else {
			m = math3d.Mat4Identity()
		}
		tp := m.MulVec4(p4)
		outP.X += tp.X * wk
		outP.Y += tp.Y * wk
		outP.Z += tp.Z * wk
		tn := m.MulVec4(n4)
		outN.X += tn.X * wk
		outN.Y += tn.Y * wk
		outN.Z += tn.Z * wk
	}
	if outN.LenSq() > 1e-12 {
		outN = outN.Norm()
	}
	return math3d.Vec3{X: outP.X, Y: outP.Y, Z: outP.Z}, outN
}

// SkinJointMatrices computes glTF 2.0 world-space joint skinning matrices for doc.Skins[skinIndex] as jointNode.WorldMatrix * InverseBindMatrices[i] (with identity when InverseBindMatrices is omitted). Per glTF 2.0 section 3.7.3.2, only joint transforms apply to a skinned mesh and the mesh node's own transform is ignored. Call [gltf.Document.ComputeWorldMatrices] before calling SkinJointMatrices after modifying node transforms or applying an animation with [gltf.Animation.Apply]. anim3d's Player keeps its own world matrices instead of writing doc.Nodes[].WorldMatrix, and its SkinMatricesForNode returns mesh-local matrices (inverse(meshWorld) * jointWorld * inverseBind); upload those with [GPUSkinPalette.UpdateWithTransform] and the mesh node's world matrix, or draw them through [LitPBRPipelineOptions].SkinLayout with that matrix as the model.
//
// Results are appended to dst[:0]; when cap(dst) >= len(skin.Joints), this function performs zero heap allocations.
func SkinJointMatrices(doc *gltf.Document, skinIndex int, dst []math3d.Mat4) ([]math3d.Mat4, error) {
	return SkinJointMatricesWithTransform(doc, skinIndex, math3d.Mat4Identity(), dst)
}

// SkinJointMatricesWithTransform is like [SkinJointMatrices] but pre-multiplies each joint matrix by worldTransform so the skinned character can be placed anywhere in the scene. It performs zero heap allocations when cap(dst) >= len(skin.Joints).
func SkinJointMatricesWithTransform(doc *gltf.Document, skinIndex int, worldTransform math3d.Mat4, dst []math3d.Mat4) ([]math3d.Mat4, error) {
	if doc == nil {
		return dst, fmt.Errorf("%w: nil glTF document", ErrInvalidSkin)
	}
	if skinIndex < 0 || skinIndex >= len(doc.Skins) {
		return dst, fmt.Errorf("%w: skin index %d out of range for %d skins", ErrInvalidSkin, skinIndex, len(doc.Skins))
	}
	skin := &doc.Skins[skinIndex]
	n := len(skin.Joints)
	if n == 0 {
		return dst, fmt.Errorf("%w: skin %d has no joints", ErrInvalidSkin, skinIndex)
	}
	if n > MaxBoneTextureJoints {
		return dst, fmt.Errorf("%w: skin %d has %d joints, exceeding MaxBoneTextureJoints (%d)", ErrInvalidSkin, skinIndex, n, MaxBoneTextureJoints)
	}
	for i, nodeIdx := range skin.Joints {
		if nodeIdx < 0 || nodeIdx >= len(doc.Nodes) {
			return dst, fmt.Errorf("%w: skin %d joint %d references out-of-range node %d", ErrInvalidSkin, skinIndex, i, nodeIdx)
		}
	}
	if cap(dst) < n {
		dst = make([]math3d.Mat4, n)
	} else {
		dst = dst[:n]
	}
	ident := math3d.Mat4Identity()
	hasWorld := worldTransform != ident
	worldAffine := hasWorld && isSkinAffineMat4(&worldTransform)
	ibms := skin.InverseBindMatrices
	nIBM := len(ibms)
	nodes := doc.Nodes
	for i, nodeIdx := range skin.Joints {
		wm := &nodes[nodeIdx].WorldMatrix
		var m math3d.Mat4
		if i < nIBM {
			ibm := &ibms[i]
			if isSkinAffineMat4(wm) && isSkinAffineMat4(ibm) {
				mulSkinAffineMat4Into(&m, wm, ibm)
			} else {
				m = (*wm).Mul(*ibm)
			}
		} else {
			m = *wm
		}
		if hasWorld {
			if worldAffine && isSkinAffineMat4(&m) {
				mulSkinAffineMat4Into(&dst[i], &worldTransform, &m)
			} else {
				dst[i] = worldTransform.Mul(m)
			}
		} else {
			dst[i] = m
		}
	}
	return dst, nil
}

func isSkinAffineMat4(m *math3d.Mat4) bool {
	return m[3] == 0 && m[7] == 0 && m[11] == 0 && m[15] == 1
}

func mulSkinAffineMat4Into(dst, a, b *math3d.Mat4) {
	a0, a1, a2 := a[0], a[1], a[2]
	a4, a5, a6 := a[4], a[5], a[6]
	a8, a9, a10 := a[8], a[9], a[10]
	a12, a13, a14 := a[12], a[13], a[14]

	b0, b1, b2 := b[0], b[1], b[2]
	b4, b5, b6 := b[4], b[5], b[6]
	b8, b9, b10 := b[8], b[9], b[10]
	b12, b13, b14 := b[12], b[13], b[14]

	dst[0] = a0*b0 + a4*b1 + a8*b2
	dst[1] = a1*b0 + a5*b1 + a9*b2
	dst[2] = a2*b0 + a6*b1 + a10*b2
	dst[3] = 0

	dst[4] = a0*b4 + a4*b5 + a8*b6
	dst[5] = a1*b4 + a5*b5 + a9*b6
	dst[6] = a2*b4 + a6*b5 + a10*b6
	dst[7] = 0

	dst[8] = a0*b8 + a4*b9 + a8*b10
	dst[9] = a1*b8 + a5*b9 + a9*b10
	dst[10] = a2*b8 + a6*b9 + a10*b10
	dst[11] = 0

	dst[12] = a0*b12 + a4*b13 + a8*b14 + a12
	dst[13] = a1*b12 + a5*b13 + a9*b14 + a13
	dst[14] = a2*b12 + a6*b13 + a10*b14 + a14
	dst[15] = 1
}

func mat4AllFinite(m *math3d.Mat4) bool {
	// Sum in float64: 16*MaxFloat32 (~5.4e39) cannot overflow float64 (~1.8e308),
	// whereas any NaN or ±Inf makes s non-finite so s-s != 0.
	s := (float64(m[0]) + float64(m[1]) + float64(m[2]) + float64(m[3])) +
		(float64(m[4]) + float64(m[5]) + float64(m[6]) + float64(m[7])) +
		(float64(m[8]) + float64(m[9]) + float64(m[10]) + float64(m[11])) +
		(float64(m[12]) + float64(m[13]) + float64(m[14]) + float64(m[15]))
	return s-s == 0
}

func firstNonFiniteMat4(m *math3d.Mat4) int {
	for k, f := range m {
		if !finite(f) {
			return k
		}
	}
	return -1
}

var identitySkinUniformBlock [SkinUniformSize]byte

func init() {
	ident := math3d.Mat4Identity()
	for i := range MaxSkinJoints {
		putMat4(identitySkinUniformBlock[i*64:(i+1)*64], &ident)
	}
}

// AppendJointMatrices encodes joints into dst as the fixed [SkinUniformSize] (8192-byte) little-endian uniform block declared by [SkinWGSL], padding slots [len(joints), MaxSkinJoints) with identity matrices. It returns an error wrapping [ErrInvalidSkin] when len(joints) > [MaxSkinJoints] or any matrix entry is non-finite. It performs zero heap allocations when cap(dst)-len(dst) is at least [SkinUniformSize].
func AppendJointMatrices(dst []byte, joints []math3d.Mat4) ([]byte, error) {
	if len(joints) > MaxSkinJoints {
		return dst, fmt.Errorf("%w: %d joints exceed MaxSkinJoints (%d)", ErrInvalidSkin, len(joints), MaxSkinJoints)
	}
	start := len(dst)
	dst = grow(dst, SkinUniformSize)
	out := dst[start : start+SkinUniformSize]
	_ = out[SkinUniformSize-1]
	cur := out
	for i := range joints {
		m := &joints[i]
		if !mat4AllFinite(m) {
			return dst[:start], fmt.Errorf("%w: joint %d matrix element %d is not finite", ErrInvalidSkin, i, firstNonFiniteMat4(m))
		}
		putMat4(cur[:64:64], m)
		cur = cur[64:]
	}
	if padStart := len(joints) * 64; padStart < SkinUniformSize {
		copy(out[padStart:], identitySkinUniformBlock[padStart:])
	}
	return dst, nil
}

func putMat4(dst []byte, m *math3d.Mat4) {
	_ = dst[63]
	binary.LittleEndian.PutUint32(dst[0:4], math.Float32bits(m[0]))
	binary.LittleEndian.PutUint32(dst[4:8], math.Float32bits(m[1]))
	binary.LittleEndian.PutUint32(dst[8:12], math.Float32bits(m[2]))
	binary.LittleEndian.PutUint32(dst[12:16], math.Float32bits(m[3]))
	binary.LittleEndian.PutUint32(dst[16:20], math.Float32bits(m[4]))
	binary.LittleEndian.PutUint32(dst[20:24], math.Float32bits(m[5]))
	binary.LittleEndian.PutUint32(dst[24:28], math.Float32bits(m[6]))
	binary.LittleEndian.PutUint32(dst[28:32], math.Float32bits(m[7]))
	binary.LittleEndian.PutUint32(dst[32:36], math.Float32bits(m[8]))
	binary.LittleEndian.PutUint32(dst[36:40], math.Float32bits(m[9]))
	binary.LittleEndian.PutUint32(dst[40:44], math.Float32bits(m[10]))
	binary.LittleEndian.PutUint32(dst[44:48], math.Float32bits(m[11]))
	binary.LittleEndian.PutUint32(dst[48:52], math.Float32bits(m[12]))
	binary.LittleEndian.PutUint32(dst[52:56], math.Float32bits(m[13]))
	binary.LittleEndian.PutUint32(dst[56:60], math.Float32bits(m[14]))
	binary.LittleEndian.PutUint32(dst[60:64], math.Float32bits(m[15]))
}

// SkinPaletteOptions configures [NewGPUSkinPalette].
type SkinPaletteOptions struct {
	// Label names the uniform buffer, bind group layout, and bind group in GPU capture tools.
	Label string
	// Retained keeps a CPU shadow copy of the palette uniform buffer so NSGo restores it with the latest joint matrices after a device loss.
	Retained bool
}

// GPUSkinPalette holds up to [MaxSkinJoints] joint matrices in a portable uniform buffer ([SkinUniformSize] = 8192 bytes, fitting WebGL 2 and OpenGL ES 3.0's 16 KiB uniform block limit) together with the bind group layout and bind group exposed at [SkinGroup].
//
// Create it once on device readiness, call [GPUSkinPalette.Update] or [GPUSkinPalette.UpdateFromGLTF] when joint poses change, and bind [GPUSkinPalette.BindGroup] at the pipeline's skin group ([SkinGroup], [LitPBRSkinGroup] or [MaterialSkinGroup]). Resources belong to the scope passed to [NewGPUSkinPalette] and are released on scope disposal or Close.
type GPUSkinPalette struct {
	dev        *gpu.Device
	buf        *gpu.Buffer
	layout     *gpu.BindGroupLayout
	group      *gpu.BindGroup
	joints     int
	scratch    [SkinUniformSize]byte
	matScratch [MaxSkinJoints]math3d.Mat4
}

// NewGPUSkinPalette creates a [GPUSkinPalette] initialized to identity matrices for all [MaxSkinJoints] slots on dev, owned by cx.
func NewGPUSkinPalette(cx *core.Scope, dev *gpu.Device, opts SkinPaletteOptions) (*GPUSkinPalette, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.skin"
	}
	p := &GPUSkinPalette{dev: dev}
	if _, err := AppendJointMatrices(p.scratch[:0], nil); err != nil {
		return nil, err
	}
	var err error
	p.buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label,
		Size:     SkinUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     p.scratch[:],
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	p.layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label,
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		_ = p.buf.Close()
		return nil, err
	}
	p.group, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label,
		Layout: p.layout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  p.buf,
			Size:    SkinUniformSize,
		}},
	})
	if err != nil {
		_ = p.layout.Close()
		_ = p.buf.Close()
		return nil, err
	}
	return p, nil
}

// Update validates and uploads joints into the palette's uniform buffer, filling remaining slots up to [MaxSkinJoints] with identity matrices. If dev is nil, the device passed to [NewGPUSkinPalette] is used. It encodes into internal storage without heap allocations.
func (p *GPUSkinPalette) Update(dev *gpu.Device, joints []math3d.Mat4) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid skin palette"}
	}
	if dev == nil {
		dev = p.dev
	} else {
		p.dev = dev
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if _, err := AppendJointMatrices(p.scratch[:0], joints); err != nil {
		return err
	}
	dev.WriteBuffer(p.buf, 0, p.scratch[:])
	p.joints = len(joints)
	return nil
}

// UpdateWithTransform uploads worldTransform * joints[i] for every joint, like [GPUSkinPalette.Update]. Use it for mesh-local joint matrices, such as anim3d's Player.SkinMatricesForNode (inverse(meshWorld) * jointWorld * inverseBind), with the mesh node's world matrix (Player.WorldTransform), so pipelines without a model matrix ([NewSkinnedMeshPipeline], [MaterialPipelineOptions].SkinLayout) draw the mesh where its node is. It reuses internal storage and does not modify joints.
func (p *GPUSkinPalette) UpdateWithTransform(dev *gpu.Device, worldTransform math3d.Mat4, joints []math3d.Mat4) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid skin palette"}
	}
	if len(joints) > MaxSkinJoints {
		return fmt.Errorf("%w: %d joints exceed MaxSkinJoints (%d)", ErrInvalidSkin, len(joints), MaxSkinJoints)
	}
	mats := p.matScratch[:len(joints)]
	if isSkinAffineMat4(&worldTransform) {
		for i := range joints {
			if isSkinAffineMat4(&joints[i]) {
				mulSkinAffineMat4Into(&mats[i], &worldTransform, &joints[i])
			} else {
				mats[i] = worldTransform.Mul(joints[i])
			}
		}
	} else {
		for i := range joints {
			mats[i] = worldTransform.Mul(joints[i])
		}
	}
	return p.Update(dev, mats)
}

// UpdateFromGLTF computes joint matrices for doc.Skins[skinIndex] into internal scratch storage and uploads them with [GPUSkinPalette.Update], with zero steady-state heap allocations. Call [gltf.Document.ComputeWorldMatrices] first whenever node transforms or animations change.
func (p *GPUSkinPalette) UpdateFromGLTF(dev *gpu.Device, doc *gltf.Document, skinIndex int) error {
	return p.UpdateFromGLTFWithTransform(dev, doc, skinIndex, math3d.Mat4Identity())
}

// UpdateFromGLTFWithTransform computes joint matrices for doc.Skins[skinIndex] pre-multiplied by worldTransform and uploads them into the palette.
func (p *GPUSkinPalette) UpdateFromGLTFWithTransform(dev *gpu.Device, doc *gltf.Document, skinIndex int, worldTransform math3d.Mat4) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid skin palette"}
	}
	if doc != nil && skinIndex >= 0 && skinIndex < len(doc.Skins) && len(doc.Skins[skinIndex].Joints) > MaxSkinJoints {
		return fmt.Errorf("%w: skin %d has %d joints, exceeding MaxSkinJoints (%d); use GPUBoneTexture for >128 joints", ErrInvalidSkin, skinIndex, len(doc.Skins[skinIndex].Joints), MaxSkinJoints)
	}
	mats, err := SkinJointMatricesWithTransform(doc, skinIndex, worldTransform, p.matScratch[:0])
	if err != nil {
		return err
	}
	return p.Update(dev, mats)
}

// Buffer returns the underlying uniform buffer ([SkinUniformSize] bytes).
func (p *GPUSkinPalette) Buffer() *gpu.Buffer {
	if p == nil {
		return nil
	}
	return p.buf
}

// Layout returns the bind group layout a pipeline lists at [SkinGroup].
func (p *GPUSkinPalette) Layout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.layout
}

// BindGroup returns the bind group a render pass sets at [SkinGroup].
func (p *GPUSkinPalette) BindGroup() *gpu.BindGroup {
	if p == nil {
		return nil
	}
	return p.group
}

// JointCount returns the number of active joints uploaded by the last Update.
func (p *GPUSkinPalette) JointCount() int {
	if p == nil {
		return 0
	}
	return p.joints
}

// ByteSize returns the GPU memory held by the uniform buffer, or 0 for a nil palette.
func (p *GPUSkinPalette) ByteSize() uint64 {
	if p == nil || p.buf == nil {
		return 0
	}
	return p.buf.Size()
}

// Valid reports whether the palette's GPU resources are open and live.
func (p *GPUSkinPalette) Valid() bool {
	return p != nil && p.buf.Valid() && p.layout.Valid() && p.group.Valid()
}

// Close releases the bind group, layout, and uniform buffer immediately. Safe to call more than once.
func (p *GPUSkinPalette) Close() error {
	if p == nil {
		return nil
	}
	var err error
	if p.group != nil {
		err = errors.Join(err, p.group.Close())
	}
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
	}
	if p.buf != nil {
		err = errors.Join(err, p.buf.Close())
	}
	return err
}

// SkinnedMeshPipelineOptions configures [NewSkinnedMeshPipeline].
type SkinnedMeshPipelineOptions struct {
	// Label names the render pipeline in GPU capture tools.
	Label string
	// ColorFormat overrides the color attachment format; when FormatUndefined, dev.SurfaceFormat() is used.
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing and depth writes when not FormatUndefined.
	DepthFormat gpu.TextureFormat
	// DoubleSided disables back-face culling when true; by default CCW front faces are kept and back faces are culled.
	DoubleSided bool
	// SampleCount sets the MSAA sample count (0 defaults to 1).
	SampleCount int
	// Retained keeps the pipeline descriptor so NSGo recreates it after device loss.
	Retained bool
}

// NewSkinnedMeshPipeline compiles [SkinnedMeshWGSL] and creates a render pipeline using [SkinnedVertexLayout], camLayout at [CameraGroup] (group 0), and skinLayout at [SkinGroup] (group 1).
func NewSkinnedMeshPipeline(cx *core.Scope, dev *gpu.Device, camLayout, skinLayout *gpu.BindGroupLayout, opts SkinnedMeshPipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if skinLayout == nil || !skinLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid skin bind group layout"}
	}
	mod, err := compileCachedWGSL(SkinnedMeshWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile skinned mesh shader: %w", err)
	}
	colorFormat := opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = dev.SurfaceFormat()
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	samples := opts.SampleCount
	if samples <= 0 {
		samples = 1
	}
	label := opts.Label
	if label == "" {
		label = "render3d.skinned_mesh"
	}
	layouts := make([]*gpu.BindGroupLayout, max(CameraGroup, SkinGroup)+1)
	layouts[CameraGroup] = camLayout
	layouts[SkinGroup] = skinLayout

	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{SkinnedVertexLayout()},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  cull,
		},
		Targets:     []gpu.ColorTargetState{{Format: colorFormat, WriteMask: gpu.ColorWriteAll}},
		SampleCount: samples,
		Retained:    opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		}
	}
	return dev.CreatePipeline(cx, desc)
}
