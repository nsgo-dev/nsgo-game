package scenemodel

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// OpaqueBatchStats reports the GPU draw-call breakdown emitted for planned
// opaque and alpha-mask parts during the most recent [Renderer.DrawOpaque]
// (or [Renderer.Draw] / [Renderer.RecordScene]) call.
type OpaqueBatchStats struct {
	// DrawCalls is the total number of GPU draw calls emitted for planned opaque
	// and alpha-mask parts (InstancedDraws + UnbatchedDraws).
	DrawCalls int
	// InstancedDraws is the number of instanced draw calls submitted via
	// [render3d.GPUMesh.DrawInstanced] for multi-instance [render3d.RenderPlan.Batches].
	InstancedDraws int
	// InstancedInstances is the total number of object instances submitted across
	// InstancedDraws.
	InstancedInstances int
	// UnbatchedDraws is the number of individual [render3d.GPUMesh.Draw] calls
	// submitted for single-instance or non-instanceable parts.
	UnbatchedDraws int
}

const (
	batchInstDefaultCapacity   = 256
	batchInstUnframedRetireCap = 8
)

type batchInstPipeKey struct {
	shading Shading
	pipeID  uint32
}

type opaqueDrawOp struct {
	instanced bool
	opaqueIdx int
	first     uint32
	count     uint32
}

// batchInstCompatKey captures every per-draw uniform scalar, texture binding,
// and decal-owner tag that must match across all instances sharing one
// PBRDrawUniform bind group inside an automatic instanced batch.
type batchInstCompatKey struct {
	renderOrder        int
	pipelineID         uint32
	materialID         uint32
	meshID             uint32
	blend              render3d.BlendMode
	layer              uint32
	fadeBits           uint32
	invertDither       bool
	baseColor          [4]uint32
	metallic           uint32
	roughness          uint32
	alphaCutoff        uint32
	doubleSided        bool
	emissive           [3]uint32
	clearcoat          uint32
	clearcoatRoughness uint32
	occlusionStrength  uint32
	depthLayer         uint32
	alphaHash          bool
	triplanar          bool
	noReceiveShadow    bool
	uvTransform        [4]uint32
	uvRotation         uint32
	renderQueueOffset  int
	decalOwner         uint32
	tex0               *gpu.Texture
	tex1               *gpu.Texture
	texSky             *gpu.Texture
}

type batchInstancingState struct {
	disabled     bool
	pipes        map[batchInstPipeKey]*gpu.Pipeline
	buf          *render3d.InstanceBuffer
	retiredBufs  []*render3d.InstanceBuffer
	cursor       int
	lastPlanSeq  uint64
	frameStarted bool
	transforms   []math3d.Mat4
	ops          []opaqueDrawOp
	stats        OpaqueBatchStats
	// removed is set by Renderer.Remove until the next Prepare checks whether buf can go (releaseUnbatchableInstances).
	removed bool
}

var (
	instancedPreludeOnce [2]sync.Once
	instancedPreludeVal  [2]string
)

const standardSceneVertexStageWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) local_pos: vec3<f32>,
	@location(4) local_normal: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
`

const instancedSceneVertexStageWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) local_pos: vec3<f32>,
	@location(4) local_normal: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = in.inst_m0 * in.pos.x + in.inst_m1 * in.pos.y + in.inst_m2 * in.pos.z + in.inst_m3;
	out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);
	out.world_pos = world.xyz;
	let nx = cross(in.inst_m1.xyz, in.inst_m2.xyz);
	let ny = cross(in.inst_m2.xyz, in.inst_m0.xyz);
	let nz = cross(in.inst_m0.xyz, in.inst_m1.xyz);
	let det = dot(in.inst_m0.xyz, nx);
	if (abs(det) > 1e-12) {
		out.world_normal = (nx * in.normal.x + ny * in.normal.y + nz * in.normal.z) / det;
	} else {
		out.world_normal = in.normal;
	}
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
`

func instancedShaderPreludeWGSL(fallback bool) string {
	idx := 0
	if fallback {
		idx = 1
	}
	instancedPreludeOnce[idx].Do(func() {
		base := shaderPreludeWGSL(fallback, false)
		if !strings.Contains(base, standardSceneVertexStageWGSL) {
			panic("scenemodel: instanced shader prelude missing standard vertex stage anchor")
		}
		instancedPreludeVal[idx] = strings.Replace(base, standardSceneVertexStageWGSL, instancedSceneVertexStageWGSL, 1)
	})
	return instancedPreludeVal[idx]
}

func sceneInstancedShader(s Shading, unlitMat, fallback, linearOutput bool) (src, suffix string) {
	prelude := instancedShaderPreludeWGSL(fallback)
	if s != ShadingLit {
		var body string
		switch s {
		case ShadingUnlit:
			body = unlitFragmentBodyWGSL
		case ShadingDepth:
			body = depthFragmentBodyWGSL
		case ShadingNormal:
			body = normalFragmentBodyWGSL
		default:
			return "", ""
		}
		if fallback {
			return prelude + body, ".instanced.fallback." + s.String()
		}
		return prelude + body, ".instanced." + s.String()
	}
	tail := litFragmentTailWGSL
	if linearOutput {
		tail = linearFragmentTailWGSL
	}
	body := litFragmentBodyWGSL
	matSuffix := ""
	if unlitMat {
		body = materialUnlitFragmentBodyWGSL
		matSuffix = ".mat_unlit"
	}
	switch {
	case fallback && linearOutput:
		suffix = ".instanced.fallback.linear" + matSuffix
	case fallback:
		suffix = ".instanced.fallback" + matSuffix
	case linearOutput:
		suffix = ".instanced.linear" + matSuffix
	default:
		suffix = ".instanced" + matSuffix
	}
	return prelude + body + tail, suffix
}

// OpaqueBatchStats returns the opaque draw-call breakdown from the most recent
// [Renderer.DrawOpaque] (or [Renderer.Draw] / [Renderer.RecordScene]) call.
func (r *Renderer) OpaqueBatchStats() OpaqueBatchStats {
	if r == nil {
		return OpaqueBatchStats{}
	}
	return r.batchInst.stats
}

// SetDisableBatchInstancing disables or re-enables automatic GPU instancing of
// multi-instance [render3d.RenderPlan.Batches] in [Renderer.DrawOpaque].
func (r *Renderer) SetDisableBatchInstancing(disable bool) {
	if r == nil {
		return
	}
	r.batchInst.disabled = disable
}

// BeginFrame resets per-frame instancing ring offsets and releases any GPU
// instance buffers retired by earlier mid-frame capacity growth. Call once per
// frame after the previous frame's command encoder has been submitted.
//
// Callers submitting multiple [Renderer.Prepare] / [Renderer.DrawOpaque] pairs
// into the same command encoder (such as multi-view or split-screen passes)
// must call BeginFrame once per submitted frame/encoder so each pass appends at
// its own ring offset rather than overwriting earlier draws in the same encoder.
func (r *Renderer) BeginFrame() {
	if r == nil || r.closed {
		return
	}
	r.batchInst.frameStarted = true
	r.batchInst.cursor = 0
	if r.batchInst.buf != nil {
		r.batchInst.buf.BeginFrame()
	}
	_ = r.flushRetiredBatchBuffers()
	r.beginFrameLines()
	r.beginFramePerMaterialShading()
	r.beginSkyPMREMFrame()
	r.beginFramePointClouds()
	r.beginSurfaceMapsFrame()
	r.beginFrameClip()
}

func (r *Renderer) flushRetiredBatchBuffers() error {
	var err error
	for i, b := range r.batchInst.retiredBufs {
		if b != nil {
			err = errors.Join(err, b.Close())
			r.batchInst.retiredBufs[i] = nil
		}
	}
	r.batchInst.retiredBufs = r.batchInst.retiredBufs[:0]
	return err
}

// releaseUnbatchableInstances releases the opaque instance buffer once a Remove has left no live mesh shared by two parts, which every multi-instance batch needs, so removing the content that grew the buffer returns its GPU memory. Prepare calls it before planning: the previous frame has been submitted, as the unframed ring reset already assumes, so the buffer closes at once; after BeginFrame it is retired to the next BeginFrame instead, like a buffer outgrown mid-frame. A later batch creates a new buffer.
func (r *Renderer) releaseUnbatchableInstances() {
	if !r.batchInst.removed {
		return
	}
	r.batchInst.removed = false
	if r.batchInst.buf == nil && len(r.batchInst.retiredBufs) == 0 {
		return
	}
	for _, sm := range r.meshes {
		if sm != nil && sm.refs > 1 {
			return
		}
	}
	if r.batchInst.buf != nil {
		r.batchInst.retiredBufs = append(r.batchInst.retiredBufs, r.batchInst.buf)
		r.batchInst.buf = nil
	}
	r.batchInst.cursor = 0
	if !r.batchInst.frameStarted {
		_ = r.flushRetiredBatchBuffers()
	}
}

func (r *Renderer) closeBatchInstancing() error {
	var err error
	if r.batchInst.buf != nil {
		err = errors.Join(err, r.batchInst.buf.Close())
		r.batchInst.buf = nil
	}
	err = errors.Join(err, r.flushRetiredBatchBuffers())
	for k, p := range r.batchInst.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.batchInst.pipes, k)
	}
	r.batchInst.cursor = 0
	r.batchInst.stats = OpaqueBatchStats{}
	return err
}

func (r *Renderer) resetOpaqueBatchStats() {
	r.batchInst.stats = OpaqueBatchStats{}
}

func (r *Renderer) hasSpatialProbes() bool {
	if r.opts.DisableProbes || r.built == nil {
		return false
	}
	return len(r.reflectionProbes) > 0 || r.built.HasBakedLightProbeGrid()
}

func (r *Renderer) hasMultiInstanceBatch() bool {
	// Skip automatic batching when disabled, in ShadingObjectID (per-object ID),
	// or while a FrameCapture debugger pass is armed so draw scrubbing inspects
	// individual scene objects without allocating lazy instance buffers mid-capture.
	if r.batchInst.disabled || r.queue.DisableInstancing || r.shading == ShadingObjectID || r.activeCapture() != nil {
		return false
	}
	if r.shading == ShadingLit && r.hasSpatialProbes() {
		return false
	}
	// Scan r.plan.Opaque directly so items made contiguous by sortByRenderQueueOffset
	// are batched even if RenderPlan.Batches was built prior to RenderQueueOffset sorting.
	draws := r.plan.Opaque
	for i := 1; i < len(draws); i++ {
		a, b := draws[i-1], draws[i]
		if a.PipelineID != fogVolumePipelineID &&
			a.RenderOrder == b.RenderOrder &&
			a.PipelineID == b.PipelineID &&
			a.MaterialID == b.MaterialID &&
			a.MeshID == b.MeshID &&
			a.Blend == b.Blend &&
			a.Layer == b.Layer &&
			a.EffectiveLightLayer() == b.EffectiveLightLayer() &&
			a.Fade == b.Fade &&
			a.InvertDither == b.InvertDither {
			return true
		}
	}
	return false
}

func float32KeyBits(v float32) uint32 {
	if v == 0 {
		return 0
	}
	return math.Float32bits(v)
}

func (r *Renderer) batchCompatKeyFor(rd render3d.ResolvedDraw) (batchInstCompatKey, *partRecord, *partDraw, *sharedMesh, *sharedMaterial, bool) {
	if rd.PipelineID == fogVolumePipelineID {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if rd.Blend != render3d.BlendOpaque && rd.Blend != render3d.BlendAlphaMask {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	// Vertex-colored parts use ColoredVertexLayout (location 3 = color), which
	// collides with InstancedMeshLayout's model matrix starting at location 3.
	if rd.PipelineID&coloredPipelineBit != 0 {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if r.shading == ShadingLit {
		if rd.PipelineID&(normalMapPipelineBit|toonPipelineBit|featurePipelineBit) != 0 {
			return batchInstCompatKey{}, nil, nil, nil, nil, false
		}
	}
	pr := r.partRecordFor(rd.ID)
	if pr == nil || pr.part == nil || pr.drawable == nil || pr.trans {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if pr.part.Material.hasCustomRenderFlags() {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if !r.shading.auxiliary() && hasPerMaterialShading(&pr.part.Material) {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if drawsSurfaceMaps(&pr.part.Material) {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if pr.draw.lm != nil && r.shading == ShadingLit && !pr.part.Material.Unlit {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if pr.skin != nil && pr.skin.gpuActive() && !pr.isUnskinnedLOD(rd.LODIndex) {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if int(rd.MaterialID) >= len(r.materials) || int(rd.MeshID) >= len(r.meshes) {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	mat := r.materials[rd.MaterialID]
	mesh := r.meshes[rd.MeshID]
	if mat == nil || mat.group == nil || mat.custom != nil || mesh == nil || mesh.gpu == nil || !mesh.gpu.Valid() {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	if r.shading == ShadingLit && mat.clearcoatMaps != nil && rd.PipelineID&unlitPipeline == 0 {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}
	pd := r.partDrawFor(pr, rd)
	if pd == nil || pd.group == nil || !pd.group.Valid() || r.partDrawPreparedClip(pd) {
		return batchInstCompatKey{}, nil, nil, nil, nil, false
	}

	m := &pr.part.Material
	bc := m.BaseColor
	bc.W = min(max(bc.W, 0), 1)
	if c, ok := objectColor(pr.drawable.Node); ok {
		bc.X *= c.X
		bc.Y *= c.Y
		bc.Z *= c.Z
	}
	var alphaCutoff float32
	if m.AlphaMode == render3d.AlphaMask {
		alphaCutoff = sanitizeAlphaCutoff(m.AlphaCutoff)
	}
	var occStrength float32
	if m.OcclusionTexture != nil && !math.IsNaN(float64(m.OcclusionStrength)) {
		occStrength = min(max(m.OcclusionStrength, 0), 1)
	}
	uvT := sanitizeUVTransform(m.UVTransform)
	var uvRot float32
	if isFinite32(m.UVRotation) && m.UVRotation != 0 {
		uvRot = m.UVRotation
	} else if isFinite32(m.UVTransform.Rotation) {
		uvRot = m.UVTransform.Rotation
	}
	var decalOwner uint32
	if r.litDecals && r.decalOwners != nil {
		hSlot, _ := splitDrawItemID(rd.ID)
		if hSlot >= 0 && hSlot < len(r.handles) && r.handles[hSlot].isBase {
			decalOwner = r.decalOwners[pr.drawable.Object]
		}
	}

	key := batchInstCompatKey{
		renderOrder:        rd.RenderOrder,
		pipelineID:         rd.PipelineID,
		materialID:         rd.MaterialID,
		meshID:             rd.MeshID,
		blend:              rd.Blend,
		layer:              rd.EffectiveLightLayer(),
		fadeBits:           float32KeyBits(rd.Fade),
		invertDither:       rd.InvertDither,
		baseColor:          [4]uint32{float32KeyBits(bc.X), float32KeyBits(bc.Y), float32KeyBits(bc.Z), float32KeyBits(bc.W)},
		metallic:           float32KeyBits(m.Metallic),
		roughness:          float32KeyBits(m.Roughness),
		alphaCutoff:        float32KeyBits(alphaCutoff),
		doubleSided:        m.DoubleSided,
		emissive:           [3]uint32{float32KeyBits(m.Emissive.X), float32KeyBits(m.Emissive.Y), float32KeyBits(m.Emissive.Z)},
		clearcoat:          float32KeyBits(m.Clearcoat),
		clearcoatRoughness: float32KeyBits(m.ClearcoatRoughness),
		occlusionStrength:  float32KeyBits(occStrength),
		depthLayer:         float32KeyBits(render3d.ClampDepthLayer(m.DepthLayer)),
		alphaHash:          m.AlphaHash && m.AlphaMode != render3d.AlphaBlend,
		triplanar:          m.Triplanar,
		noReceiveShadow:    rd.NoReceiveShadow,
		uvTransform:        [4]uint32{float32KeyBits(uvT.Scale[0]), float32KeyBits(uvT.Scale[1]), float32KeyBits(uvT.Offset[0]), float32KeyBits(uvT.Offset[1])},
		uvRotation:         float32KeyBits(uvRot),
		renderQueueOffset:  m.RenderQueueOffset,
		decalOwner:         decalOwner,
		tex0:               pd.tex0,
		tex1:               pd.tex1,
		texSky:             pd.texSky,
	}
	return key, pr, pd, mesh, mat, true
}

func (r *Renderer) instancedPipelineFor(s Shading, id uint32) *gpu.Pipeline {
	if s == ShadingObjectID || r.dev == nil || r.dev.IsLost() {
		return nil
	}
	cleanID := id &^ (normalMapPipelineBit | coloredPipelineBit | toonPipelineBit | featurePipelineBit)
	key := batchInstPipeKey{shading: s, pipeID: cleanID}
	if p := r.batchInst.pipes[key]; p != nil {
		if p.Valid() {
			return p
		}
		delete(r.batchInst.pipes, key)
	}
	fallback := r.clustered != nil && r.clustered.IsFallback()
	unlitMat := s == ShadingLit && cleanID&unlitPipeline != 0
	src, suffix := sceneInstancedShader(s, unlitMat, fallback, r.opts.LinearOutput)
	if src == "" {
		return nil
	}
	var (
		mod *gpu.ShaderModule
		err error
	)
	if s == ShadingLit && !unlitMat {
		mod, err = r.litShaderModule(src)
	} else {
		mod, err = r.nonLitShaderModule(src)
	}
	if err != nil {
		return nil
	}
	colorFormat := r.colorFormatFor(s)
	sampleCount := r.sampleCountFor(s)
	depthFormat := r.opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.texLayout

	frontFace := gpu.FrontCCW
	if cleanID&mirroredPipeline != 0 {
		frontFace = gpu.FrontCW
	}
	cull, depth := pipelineState(int(cleanID), depthFormat)
	target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
	if cleanID&2 != 0 {
		target.Blend = gpu.BlendAlpha()
	}
	desc := gpu.PipelineDesc{
		Label:         fmt.Sprintf("%s.pipeline.%d%s", r.label, cleanID, suffix),
		Layouts:       layouts,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		DepthStencil:  depth,
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   sampleCount,
		Retained:      r.opts.Retained,
	}
	var pipe *gpu.Pipeline
	runInScopeScenemodel(r.cx, func() {
		pipe, err = r.dev.CreatePipeline(nil, desc)
	})
	if err != nil || pipe == nil {
		return nil
	}
	if r.batchInst.pipes == nil {
		r.batchInst.pipes = make(map[batchInstPipeKey]*gpu.Pipeline, 8)
	}
	r.batchInst.pipes[key] = pipe
	return pipe
}

func runInScopeScenemodel(sc *core.Scope, fn func()) {
	if sc == nil {
		fn()
		return
	}
	sc.Run(fn)
}

func (r *Renderer) uploadBatchInstances(transforms []math3d.Mat4) (uint32, bool) {
	need := len(transforms)
	if need == 0 {
		return 0, true
	}
	if r.dev == nil || r.dev.IsLost() {
		return 0, false
	}
	// Reset cursor on a new prepared frame when BeginFrame is not called explicitly.
	if !r.batchInst.frameStarted && r.planSeq != r.batchInst.lastPlanSeq {
		r.batchInst.cursor = 0
		if len(r.batchInst.retiredBufs) > batchInstUnframedRetireCap {
			drop := len(r.batchInst.retiredBufs) - batchInstUnframedRetireCap
			for i := range drop {
				if r.batchInst.retiredBufs[i] != nil {
					_ = r.batchInst.retiredBufs[i].Close()
					r.batchInst.retiredBufs[i] = nil
				}
			}
			copy(r.batchInst.retiredBufs, r.batchInst.retiredBufs[drop:])
			for i := len(r.batchInst.retiredBufs) - drop; i < len(r.batchInst.retiredBufs); i++ {
				r.batchInst.retiredBufs[i] = nil
			}
			r.batchInst.retiredBufs = r.batchInst.retiredBufs[:batchInstUnframedRetireCap]
		}
	}
	r.batchInst.lastPlanSeq = r.planSeq

	if r.batchInst.buf == nil || !r.batchInst.buf.Valid() {
		capWant := max(batchInstDefaultCapacity, need)
		var (
			ib  *render3d.InstanceBuffer
			err error
		)
		runInScopeScenemodel(r.cx, func() {
			ib, err = render3d.NewInstanceBuffer(nil, r.dev, render3d.InstanceBufferOptions{
				Label:    r.label + ".opaque.instances",
				Capacity: capWant,
				Retained: r.opts.Retained,
			})
		})
		if err != nil {
			return 0, false
		}
		if r.batchInst.buf != nil {
			r.batchInst.retiredBufs = append(r.batchInst.retiredBufs, r.batchInst.buf)
		}
		r.batchInst.buf = ib
		r.batchInst.cursor = 0
	}

	if r.batchInst.cursor+need > r.batchInst.buf.Capacity() {
		capWant := max(r.batchInst.buf.Capacity()*2, r.batchInst.cursor+need)
		var (
			next *render3d.InstanceBuffer
			err  error
		)
		runInScopeScenemodel(r.cx, func() {
			next, err = render3d.NewInstanceBuffer(nil, r.dev, render3d.InstanceBufferOptions{
				Label:    r.label + ".opaque.instances",
				Capacity: capWant,
				Retained: r.opts.Retained,
			})
		})
		if err != nil {
			return 0, false
		}
		// Never close the previously bound buffer mid-encoder; retire until BeginFrame or Close.
		r.batchInst.retiredBufs = append(r.batchInst.retiredBufs, r.batchInst.buf)
		r.batchInst.buf = next
		r.batchInst.cursor = 0
	}

	base := r.batchInst.cursor
	if err := r.batchInst.buf.UpdateRange(base, transforms, nil, nil); err != nil {
		return 0, false
	}
	r.batchInst.cursor = base + need
	return uint32(base), true
}

// drawOpaqueBatched submits r.plan.Opaque (filtered by overlays), collapsing
// eligible multi-instance runs from r.plan.Batches into GPUMesh.DrawInstanced
// calls while falling back to drawResolved for single or ineligible parts.
func (r *Renderer) drawOpaqueBatched(pass *gpu.RenderPass, overlays bool) {
	draws := r.plan.Opaque
	if len(draws) == 0 {
		return
	}
	if !r.hasMultiInstanceBatch() {
		r.drawOpaqueUnbatched(pass, draws, overlays)
		return
	}

	r.batchInst.ops = r.batchInst.ops[:0]
	r.batchInst.transforms = r.batchInst.transforms[:0]

	for i := 0; i < len(draws); {
		rd := draws[i]
		if rd.PipelineID == fogVolumePipelineID || isOverlay(rd) != overlays {
			i++
			continue
		}
		key, _, _, _, _, ok := r.batchCompatKeyFor(rd)
		if !ok {
			r.batchInst.ops = append(r.batchInst.ops, opaqueDrawOp{instanced: false, opaqueIdx: i})
			i++
			continue
		}
		end := i + 1
		for end < len(draws) {
			next := draws[end]
			if next.PipelineID == fogVolumePipelineID || isOverlay(next) != overlays {
				break
			}
			nextKey, _, _, _, _, nextOK := r.batchCompatKeyFor(next)
			if !nextOK || nextKey != key {
				break
			}
			end++
		}
		runLen := end - i
		if runLen >= 2 {
			firstLocal := uint32(len(r.batchInst.transforms))
			for j := i; j < end; j++ {
				r.batchInst.transforms = append(r.batchInst.transforms, draws[j].Transform)
			}
			r.batchInst.ops = append(r.batchInst.ops, opaqueDrawOp{
				instanced: true,
				opaqueIdx: i,
				first:     firstLocal,
				count:     uint32(runLen),
			})
		} else {
			r.batchInst.ops = append(r.batchInst.ops, opaqueDrawOp{instanced: false, opaqueIdx: i})
		}
		i = end
	}

	if len(r.batchInst.ops) == 0 {
		return
	}

	var (
		baseInstance uint32
		uploadedOK   bool
	)
	if len(r.batchInst.transforms) > 0 {
		baseInstance, uploadedOK = r.uploadBatchInstances(r.batchInst.transforms)
	}

	fc := r.activeCapture()
	boundCam := false
	var st drawState

	emitSingle := func(rd render3d.ResolvedDraw) {
		if fc != nil && !fc.RecordDraw(r.capturedSceneDraw(rd)) {
			return
		}
		if !boundCam {
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			boundCam = true
		}
		r.drawResolved(pass, &st, rd)
		r.batchInst.stats.UnbatchedDraws++
		r.batchInst.stats.DrawCalls++
	}

	for _, op := range r.batchInst.ops {
		if !op.instanced || !uploadedOK {
			if op.instanced {
				for j := range int(op.count) {
					emitSingle(draws[op.opaqueIdx+j])
				}
			} else {
				emitSingle(draws[op.opaqueIdx])
			}
			continue
		}
		rep := draws[op.opaqueIdx]
		pipe := r.instancedPipelineFor(r.shading, rep.PipelineID)
		if pipe == nil {
			for j := range int(op.count) {
				emitSingle(draws[op.opaqueIdx+j])
			}
			continue
		}
		pr := r.partRecordFor(rep.ID)
		if pr == nil || int(rep.MaterialID) >= len(r.materials) || int(rep.MeshID) >= len(r.meshes) {
			continue
		}
		pd := r.partDrawFor(pr, rep)
		mat := r.materials[rep.MaterialID]
		mesh := r.meshes[rep.MeshID]
		if pd == nil || pd.group == nil || mat == nil || mat.group == nil || mesh == nil || mesh.gpu == nil || !mesh.gpu.Valid() {
			continue
		}
		if !boundCam {
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			boundCam = true
		}
		// A custom shader material drawn through emitSingle leaves its camera and frame group at render3d.CameraGroup; the instanced scene pipeline reads the camera group there.
		st.unbindFrameGroup(pass, r.cam.BindGroup())
		st.setLightGroup(pass, r.sceneGroup)
		st.setPipeline(pass, pipe)
		pass.SetBindGroup(render3d.PBRDrawGroup, pd.group)
		pass.SetBindGroup(BaseColorGroup, mat.group)
		mesh.gpu.DrawInstanced(pass, r.batchInst.buf, baseInstance+op.first, op.count)
		r.batchInst.stats.InstancedDraws++
		r.batchInst.stats.InstancedInstances += int(op.count)
		r.batchInst.stats.DrawCalls++
	}
	st.unbindFrameGroup(pass, r.cam.BindGroup())
}

func (r *Renderer) drawOpaqueUnbatched(pass *gpu.RenderPass, draws []render3d.ResolvedDraw, overlays bool) {
	fc := r.activeCapture()
	boundCam := false
	var st drawState
	for _, rd := range draws {
		if rd.PipelineID == fogVolumePipelineID || isOverlay(rd) != overlays {
			continue
		}
		if fc != nil && !fc.RecordDraw(r.capturedSceneDraw(rd)) {
			continue
		}
		if !boundCam {
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			boundCam = true
		}
		r.drawResolved(pass, &st, rd)
		r.batchInst.stats.UnbatchedDraws++
		r.batchInst.stats.DrawCalls++
	}
	st.unbindFrameGroup(pass, r.cam.BindGroup())
}
