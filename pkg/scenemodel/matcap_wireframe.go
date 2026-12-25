package scenemodel

import (
	"errors"
	"image"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const perMatUnframedRetiredWiresCap = 16

// perMatRendererPipeKey holds only constructor-immutable pipeline state for
// cached render3d.MatcapPipeline and render3d.WireframePipeline instances.
// Per-draw state (AlphaMode, DoubleSided, model mirroring, DepthWrite, NoDepthTest)
// is cached internally inside each pipeline so instances share one uniform ring
// buffer, fallback textures, and texture bind-group cache.
type perMatRendererPipeKey struct {
	colorFmt     gpu.TextureFormat
	depthFmt     gpu.TextureFormat
	sampleCount  int
	linearOutput bool
	blend        MaterialBlend // non-zero only when AlphaBlend with non-normal blend state
	cullFront    bool
	extraMirror  bool
	reversedZ    bool
}

type perMatPipeKey struct {
	colorFmt     gpu.TextureFormat
	depthFmt     gpu.TextureFormat
	sampleCount  int
	linearOutput bool
	blend        MaterialBlend
	alphaBlend   bool
	doubleSided  bool
	cullFront    bool
	mirrored     bool
	noDepth      bool
	depthWrite   bool
	reversedZ    bool
}

type perMatAuxPipeKey struct {
	shading Shading
	colored bool
	pipe    perMatPipeKey
}

type wireframeMeshKey struct {
	part     *Part
	lodIndex int
}

type cachedWireframeMesh struct {
	gpu          *render3d.GPUWireframeMesh
	clothRev     uint64
	morphGen     uint64
	skinPosed    []math3d.Mat4
	skinMorphGen uint64
}

type cachedMatcapImage struct {
	tex  *render3d.GPUTexture
	refs int
}

type partMatcapImgBinding struct {
	comparable bool
	key        any // comparable image.Image when comparable == true
	ownedTex   *render3d.GPUTexture
}

type perMaterialShadingState struct {
	frameStarted       bool
	matcapPipes        map[perMatRendererPipeKey]*render3d.MatcapPipeline
	wirePipes          map[perMatRendererPipeKey]*render3d.WireframePipeline
	shadowCatcherPipes map[perMatRendererPipeKey]*render3d.ShadowCatcherPipeline
	auxPipes           map[perMatAuxPipeKey]*gpu.Pipeline
	matcapImages       map[any]*cachedMatcapImage
	partMatcapImgs     map[*Part]partMatcapImgBinding
	retiredTex         []*render3d.GPUTexture
	wireMeshes         map[wireframeMeshKey]*cachedWireframeMesh
	retiredWires       []*render3d.GPUWireframeMesh
}

func hasPerMaterialShading(m *Material) bool {
	if m == nil {
		return false
	}
	return m.Wireframe ||
		m.ShadowCatcher ||
		m.Shading == MaterialShadingMatcap ||
		m.Shading == MaterialShadingNormal ||
		m.Shading == MaterialShadingDepth
}

func perMatDet3(m math3d.Mat4) float32 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Cross(c1).Dot(c2)
}

func sanitizePerMatColor(c [4]float32, defaultAlpha float32) [4]float32 {
	var out [4]float32
	for i := range 3 {
		if isFinite32(c[i]) && c[i] > 0 {
			out[i] = c[i]
		}
	}
	if !isFinite32(c[3]) {
		out[3] = defaultAlpha
	} else {
		out[3] = min(max(c[3], 0), 1)
	}
	return out
}

func sanitizePerMatWireframeWidth(w float32) float32 {
	if !isFinite32(w) || w <= 0 {
		return 0
	}
	return w
}

func imageIsComparable(img image.Image) bool {
	if img == nil {
		return false
	}
	t := reflect.TypeOf(img)
	return t != nil && t.Comparable()
}

func (r *Renderer) perMatLinearOutput() bool {
	return r.opts.LinearOutput && (r.bloomPost == nil || r.shading == ShadingLit)
}

func (r *Renderer) perMatDepthFormat() gpu.TextureFormat {
	if r.opts.DepthFormat != gpu.FormatUndefined {
		return r.opts.DepthFormat
	}
	return gpu.FormatDepth24Plus
}

func (r *Renderer) perMatKeysFor(m *Material, rd render3d.ResolvedDraw) (perMatRendererPipeKey, perMatPipeKey) {
	alphaBlend := m.ShadowCatcher || m.AlphaMode == render3d.AlphaBlend
	depthWrite := !alphaBlend
	switch m.DepthWrite {
	case DepthWriteOn:
		depthWrite = true
	case DepthWriteOff:
		depthWrite = false
	}
	colorFmt := r.colorFormatFor(r.shading)
	depthFmt := r.perMatDepthFormat()
	sampleCount := r.sampleCountFor(r.shading)
	linearOut := r.perMatLinearOutput()
	mirrored := rd.PipelineID&mirroredPipeline != 0
	extraMirror := mirrored != (perMatDet3(rd.Transform) < 0)
	var pipeBlend MaterialBlend
	if alphaBlend && m.Blend != MaterialBlendNormal {
		pipeBlend = m.Blend
	}
	rKey := perMatRendererPipeKey{
		colorFmt:     colorFmt,
		depthFmt:     depthFmt,
		sampleCount:  sampleCount,
		linearOutput: linearOut,
		blend:        pipeBlend,
		cullFront:    m.CullFront,
		extraMirror:  extraMirror,
		reversedZ:    false,
	}
	aKey := perMatPipeKey{
		colorFmt:     colorFmt,
		depthFmt:     depthFmt,
		sampleCount:  sampleCount,
		linearOutput: linearOut,
		blend:        m.Blend,
		alphaBlend:   alphaBlend,
		doubleSided:  m.DoubleSided,
		cullFront:    m.CullFront,
		mirrored:     mirrored,
		noDepth:      m.NoDepthTest,
		depthWrite:   depthWrite,
		reversedZ:    false,
	}
	return rKey, aKey
}

func (r *Renderer) matcapPipelineFor(key perMatRendererPipeKey) *render3d.MatcapPipeline {
	if r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	if p := r.perMat.matcapPipes[key]; p != nil {
		if p.Valid() {
			return p
		}
		_ = p.Close()
		delete(r.perMat.matcapPipes, key)
	}
	var blendState *gpu.BlendState
	if key.blend != MaterialBlendNormal {
		blendState = key.blend.blendState()
	}
	var (
		pipe *render3d.MatcapPipeline
		err  error
	)
	runInScopeScenemodel(r.cx, func() {
		pipe, err = render3d.NewMatcapPipeline(nil, r.dev, r.cam.Layout(), render3d.MatcapPipelineOptions{
			Label:        r.label + ".matcap",
			ColorFormat:  key.colorFmt,
			DepthFormat:  key.depthFmt,
			SampleCount:  key.sampleCount,
			LinearOutput: key.linearOutput,
			ReversedZ:    key.reversedZ,
			BlendState:   blendState,
			CullFront:    key.cullFront,
			Mirrored:     key.extraMirror,
			Retained:     r.opts.Retained,
		})
	})
	if err != nil || pipe == nil {
		return nil
	}
	if r.perMat.frameStarted {
		pipe.BeginFrame()
	}
	if r.perMat.matcapPipes == nil {
		r.perMat.matcapPipes = make(map[perMatRendererPipeKey]*render3d.MatcapPipeline)
	}
	r.perMat.matcapPipes[key] = pipe
	return pipe
}

func (r *Renderer) wireframePipelineFor(key perMatRendererPipeKey) *render3d.WireframePipeline {
	if r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	if p := r.perMat.wirePipes[key]; p != nil {
		if p.Valid() {
			return p
		}
		_ = p.Close()
		delete(r.perMat.wirePipes, key)
	}
	var blendState *gpu.BlendState
	if key.blend != MaterialBlendNormal {
		blendState = key.blend.blendState()
	}
	var (
		pipe *render3d.WireframePipeline
		err  error
	)
	runInScopeScenemodel(r.cx, func() {
		pipe, err = render3d.NewWireframePipeline(nil, r.dev, r.cam.Layout(), render3d.WireframePipelineOptions{
			Label:        r.label + ".wireframe",
			ColorFormat:  key.colorFmt,
			DepthFormat:  key.depthFmt,
			SampleCount:  key.sampleCount,
			LinearOutput: key.linearOutput,
			ReversedZ:    key.reversedZ,
			BlendState:   blendState,
			CullFront:    key.cullFront,
			Mirrored:     key.extraMirror,
			Retained:     r.opts.Retained,
		})
	})
	if err != nil || pipe == nil {
		return nil
	}
	if r.perMat.frameStarted {
		pipe.BeginFrame()
	}
	if r.perMat.wirePipes == nil {
		r.perMat.wirePipes = make(map[perMatRendererPipeKey]*render3d.WireframePipeline)
	}
	r.perMat.wirePipes[key] = pipe
	return pipe
}

func (r *Renderer) perMatAuxPipelineFor(key perMatAuxPipeKey) *gpu.Pipeline {
	if r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	if p := r.perMat.auxPipes[key]; p != nil {
		if p.Valid() {
			return p
		}
		_ = p.Close()
		delete(r.perMat.auxPipes, key)
		r.clip.prune(p)
	}
	fallback := r.clustered != nil && r.clustered.IsFallback()
	src, suffix, _, _ := sceneShaders(key.shading, fallback, key.pipe.linearOutput, key.colored)
	var (
		mod *gpu.ShaderModule
		err error
	)
	if key.shading == ShadingLit {
		mod, err = r.litShaderModule(src)
	} else {
		mod, err = r.nonLitShaderModule(src)
	}
	if err != nil {
		return nil
	}

	cull := gpu.CullBack
	if key.pipe.cullFront {
		cull = gpu.CullFront
	} else if key.pipe.doubleSided {
		cull = gpu.CullNone
	}
	frontFace := gpu.FrontCCW
	if key.pipe.mirrored {
		frontFace = gpu.FrontCW
	}
	cmp := render3d.DepthCompare(key.pipe.reversedZ)
	if key.pipe.noDepth {
		cmp = gpu.CompareAlways
	}
	target := gpu.ColorTargetState{Format: key.pipe.colorFmt, WriteMask: gpu.ColorWriteAll}
	if key.pipe.alphaBlend {
		if st := key.pipe.blend.blendState(); st != nil {
			target.Blend = st
		} else {
			target.Blend = gpu.BlendAlpha()
		}
	}
	vLayout := render3d.MeshVertexLayout()
	if key.colored {
		vLayout = render3d.ColoredVertexLayout()
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.texLayout

	desc := gpu.PipelineDesc{
		Label:         r.label + ".permat" + suffix,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		DepthStencil: &gpu.DepthStencilState{
			Format:       key.pipe.depthFmt,
			DepthWrite:   key.pipe.depthWrite,
			DepthCompare: cmp,
		},
		Targets:     []gpu.ColorTargetState{target},
		SampleCount: key.pipe.sampleCount,
		Retained:    r.opts.Retained,
	}
	var pipe *gpu.Pipeline
	runInScopeScenemodel(r.cx, func() {
		pipe, err = r.dev.CreatePipeline(nil, desc)
	})
	if err != nil || pipe == nil {
		return nil
	}
	if r.perMat.auxPipes == nil {
		r.perMat.auxPipes = make(map[perMatAuxPipeKey]*gpu.Pipeline)
	}
	r.perMat.auxPipes[key] = pipe
	r.clip.recordDesc(pipe, desc)
	return pipe
}

func (r *Renderer) retireMatcapTex(tex *render3d.GPUTexture) {
	if tex == nil {
		return
	}
	r.perMat.retiredTex = append(r.perMat.retiredTex, tex)
	if !r.perMat.frameStarted && len(r.perMat.retiredTex) > perMatUnframedRetiredWiresCap {
		old := r.perMat.retiredTex[0]
		copy(r.perMat.retiredTex, r.perMat.retiredTex[1:])
		r.perMat.retiredTex[len(r.perMat.retiredTex)-1] = nil
		r.perMat.retiredTex = r.perMat.retiredTex[:len(r.perMat.retiredTex)-1]
		if old != nil {
			_ = old.Close()
		}
	}
}

func (r *Renderer) releasePartMatcapImg(part *Part, immediate bool) {
	if part == nil {
		return
	}
	b, ok := r.perMat.partMatcapImgs[part]
	if !ok {
		return
	}
	delete(r.perMat.partMatcapImgs, part)
	if !b.comparable {
		if b.ownedTex != nil {
			if immediate {
				_ = b.ownedTex.Close()
			} else {
				r.retireMatcapTex(b.ownedTex)
			}
		}
		return
	}
	if entry := r.perMat.matcapImages[b.key]; entry != nil {
		entry.refs--
		if entry.refs <= 0 {
			delete(r.perMat.matcapImages, b.key)
			if entry.tex != nil {
				if immediate {
					_ = entry.tex.Close()
				} else {
					r.retireMatcapTex(entry.tex)
				}
			}
		}
	}
}

func (r *Renderer) matcapImageTexture(part *Part, img image.Image) *render3d.GPUTexture {
	if img == nil || r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	if imageIsComparable(img) {
		var key any = img
		if prev, ok := r.perMat.partMatcapImgs[part]; ok && prev.comparable && prev.key == key {
			if entry := r.perMat.matcapImages[key]; entry != nil && entry.tex.Valid() {
				return entry.tex
			}
		}
		r.releasePartMatcapImg(part, false)

		if entry := r.perMat.matcapImages[key]; entry != nil {
			if entry.tex.Valid() {
				entry.refs++
				if r.perMat.partMatcapImgs == nil {
					r.perMat.partMatcapImgs = make(map[*Part]partMatcapImgBinding)
				}
				r.perMat.partMatcapImgs[part] = partMatcapImgBinding{comparable: true, key: key}
				return entry.tex
			}
			r.retireMatcapTex(entry.tex)
			delete(r.perMat.matcapImages, key)
		}
		var (
			tex *render3d.GPUTexture
			err error
		)
		runInScopeScenemodel(r.cx, func() {
			tex, err = render3d.UploadTexture(nil, r.dev, img, render3d.TextureUpload{
				Label:    r.label + ".matcap.image",
				SRGB:     true,
				Retained: r.opts.Retained,
			})
		})
		if err != nil || tex == nil {
			return nil
		}
		if r.perMat.matcapImages == nil {
			r.perMat.matcapImages = make(map[any]*cachedMatcapImage)
		}
		if r.perMat.partMatcapImgs == nil {
			r.perMat.partMatcapImgs = make(map[*Part]partMatcapImgBinding)
		}
		r.perMat.matcapImages[key] = &cachedMatcapImage{tex: tex, refs: 1}
		r.perMat.partMatcapImgs[part] = partMatcapImgBinding{comparable: true, key: key}
		return tex
	}

	// Non-comparable image.Image implementation: never use as a map key or with ==.
	// Upload once per *Part and release when the part is removed or Renderer is closed.
	if prev, ok := r.perMat.partMatcapImgs[part]; ok && !prev.comparable && prev.ownedTex.Valid() {
		return prev.ownedTex
	}
	r.releasePartMatcapImg(part, false)
	var (
		tex *render3d.GPUTexture
		err error
	)
	runInScopeScenemodel(r.cx, func() {
		tex, err = render3d.UploadTexture(nil, r.dev, img, render3d.TextureUpload{
			Label:    r.label + ".matcap.image",
			SRGB:     true,
			Retained: r.opts.Retained,
		})
	})
	if err != nil || tex == nil {
		return nil
	}
	if r.perMat.partMatcapImgs == nil {
		r.perMat.partMatcapImgs = make(map[*Part]partMatcapImgBinding)
	}
	r.perMat.partMatcapImgs[part] = partMatcapImgBinding{comparable: false, ownedTex: tex}
	return tex
}

func (r *Renderer) retireWireframeMesh(wf *render3d.GPUWireframeMesh) {
	if wf == nil {
		return
	}
	r.perMat.retiredWires = append(r.perMat.retiredWires, wf)
	if !r.perMat.frameStarted && len(r.perMat.retiredWires) > perMatUnframedRetiredWiresCap {
		old := r.perMat.retiredWires[0]
		copy(r.perMat.retiredWires, r.perMat.retiredWires[1:])
		r.perMat.retiredWires[len(r.perMat.retiredWires)-1] = nil
		r.perMat.retiredWires = r.perMat.retiredWires[:len(r.perMat.retiredWires)-1]
		if old != nil {
			_ = old.Close()
		}
	}
}

func (r *Renderer) wireframeMeshFor(pr *partRecord, lodIndex int) *render3d.GPUWireframeMesh {
	if pr == nil || pr.part == nil || r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	effectiveLOD := 0
	srcMesh := pr.part.Mesh
	var morphMesh *render3d.MorphMesh
	if lodIndex > 0 && lodIndex < len(pr.part.LODs) {
		effectiveLOD = lodIndex
		srcMesh = pr.part.LODs[lodIndex].Mesh
		morphMesh = pr.part.LODs[lodIndex].morph
		if morphMesh != nil && pr.drawable != nil && len(morphMesh.Targets) != len(pr.drawable.morphWeights) {
			// The drawable's weights are not for these targets, and the level is drawn in its default shape, which srcMesh holds.
			morphMesh = nil
		}
	} else {
		morphMesh = pr.morph
	}

	var skinState *partSkinState
	if pr.lodSrc != nil || effectiveLOD == 0 {
		skinState = pr.skin
	} else if effectiveLOD < len(pr.lodSkins) {
		skinState = pr.lodSkins[effectiveLOD]
	}

	var clothRev uint64
	if pr.cloth != nil && effectiveLOD == 0 {
		clothRev = pr.cloth.revision
	}
	var morphGen uint64
	if morphMesh != nil && pr.drawable != nil && skinState == nil {
		morphGen = pr.drawable.morphGen
	}

	key := wireframeMeshKey{part: pr.part, lodIndex: effectiveLOD}
	if cached := r.perMat.wireMeshes[key]; cached != nil {
		valid := cached.gpu.Valid() && cached.clothRev == clothRev && cached.morphGen == morphGen
		if valid && skinState != nil && skinState.valid && len(skinState.pos) == len(srcMesh.Positions) {
			valid = cached.skinMorphGen == skinState.morphGen && slices.Equal(cached.skinPosed, skinState.posed)
		}
		if valid {
			return cached.gpu
		}
		r.retireWireframeMesh(cached.gpu)
		delete(r.perMat.wireMeshes, key)
	}

	buildMesh := srcMesh
	var (
		skinPosed    []math3d.Mat4
		skinMorphGen uint64
	)
	if skinState != nil && skinState.valid && len(skinState.pos) == len(srcMesh.Positions) {
		buildMesh.Positions = skinState.pos
		if len(skinState.nrm) == len(srcMesh.Positions) {
			buildMesh.Normals = skinState.nrm
		}
		skinPosed = slices.Clone(skinState.posed)
		skinMorphGen = skinState.morphGen
	} else if morphMesh != nil && pr.drawable != nil && len(pr.drawable.morphWeights) > 0 {
		pos, nrm := evalMorphMeshCPU(morphMesh, pr.drawable.morphWeights, nil, nil)
		if len(pos) == len(srcMesh.Positions) {
			buildMesh.Positions = pos
			if len(nrm) == len(srcMesh.Positions) {
				buildMesh.Normals = nrm
			}
		}
	}

	wm, err := render3d.BuildWireframeMesh(buildMesh)
	if err != nil {
		return nil
	}
	var gpuMesh *render3d.GPUWireframeMesh
	runInScopeScenemodel(r.cx, func() {
		gpuMesh, err = render3d.UploadWireframeMesh(nil, r.dev, wm, render3d.MeshUpload{
			Label:    r.label + ".wireframe.mesh",
			Retained: r.opts.Retained,
		})
	})
	if err != nil || gpuMesh == nil {
		return nil
	}
	if r.perMat.wireMeshes == nil {
		r.perMat.wireMeshes = make(map[wireframeMeshKey]*cachedWireframeMesh)
	}
	r.perMat.wireMeshes[key] = &cachedWireframeMesh{
		gpu:          gpuMesh,
		clothRev:     clothRev,
		morphGen:     morphGen,
		skinPosed:    skinPosed,
		skinMorphGen: skinMorphGen,
	}
	return gpuMesh
}

// releasePerMaterialPart releases cached wireframe meshes and MatcapImage
// texture references belonging to pr when its handle is removed.
func (r *Renderer) releasePerMaterialPart(pr *partRecord) {
	if r == nil || pr == nil || pr.part == nil {
		return
	}
	part := pr.part
	for key, wf := range r.perMat.wireMeshes {
		if key.part == part {
			if wf != nil && wf.gpu != nil {
				_ = wf.gpu.Close()
			}
			delete(r.perMat.wireMeshes, key)
		}
	}
	r.releasePartMatcapImg(part, true)
}

func (r *Renderer) drawPerMaterialShading(pass *gpu.RenderPass, st *drawState, pr *partRecord, pd *partDraw, rd render3d.ResolvedDraw) {
	if pr == nil || pr.part == nil || r.dev == nil || r.dev.IsLost() || r.closed {
		return
	}
	m := &pr.part.Material
	rKey, aKey := r.perMatKeysFor(m, rd)

	if m.Wireframe {
		// WireframePipeline does not implement LOD cross-fade dither discard; skip the secondary draw.
		if rd.LODSecondary {
			return
		}
		wfMesh := r.wireframeMeshFor(pr, rd.LODIndex)
		if wfMesh == nil {
			return
		}
		wp := r.wireframePipelineFor(rKey)
		if wp == nil {
			return
		}
		var col [4]float32
		if m.WireframeColor != ([4]float32{}) {
			col = sanitizePerMatColor(m.WireframeColor, 1)
		} else if m.BaseColor != (math3d.Vec4{}) {
			col = sanitizePerMatColor([4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W}, 1)
			if col[3] == 0 {
				col[3] = 1
			}
		} else {
			col = [4]float32{1, 1, 1, 1}
		}
		if c, ok := objectColor(pr.drawable.Node); ok {
			col[0] *= c.X
			col[1] *= c.Y
			col[2] *= c.Z
			col = sanitizePerMatColor(col, col[3])
		}
		dw := aKey.depthWrite
		wfMat := render3d.WireframeMaterial{
			Color:       col,
			LineWidth:   sanitizePerMatWireframeWidth(m.WireframeWidth),
			DoubleSided: m.DoubleSided,
			DepthWrite:  &dw,
			NoDepthTest: m.NoDepthTest,
		}
		if err := wp.Draw(pass, wfMesh, rd.Transform, wfMat); err == nil {
			// WireframePipeline binds its own pipeline and @group(1) draw uniform.
			st.pipe = nil
			st.lightGroup = nil
		}
		return
	}

	if m.ShadowCatcher {
		r.drawShadowCatcherPart(pass, st, pr, rd, rKey)
		return
	}

	if int(rd.MaterialID) >= len(r.materials) || int(rd.MeshID) >= len(r.meshes) {
		return
	}
	mat := r.materials[rd.MaterialID]
	mesh := r.meshes[rd.MeshID]
	if mat == nil || mesh == nil {
		return
	}
	isColored := rd.PipelineID&coloredPipelineBit != 0

	switch m.Shading {
	case MaterialShadingMatcap:
		// MatcapPipeline does not implement LOD cross-fade dither discard; skip the secondary draw.
		if rd.LODSecondary {
			return
		}
		mp := r.matcapPipelineFor(rKey)
		if mp == nil {
			return
		}
		var matcapTex *render3d.GPUTexture
		if m.Matcap != nil && m.Matcap.Valid() {
			matcapTex = m.Matcap
		} else if m.MatcapImage != nil {
			matcapTex = r.matcapImageTexture(pr.part, m.MatcapImage)
		}
		var (
			normalMap   *render3d.GPUTexture
			normalSamp  *render3d.GPUSampler
			normalScale float32
			tangentBuf  *gpu.Buffer
		)
		if ns := effectiveNormalScale(m.NormalScale); ns != 0 && mat.normal != nil && mat.normal.tex != nil && mat.normal.tex.gpu != nil && mat.normal.tex.gpu.Valid() {
			normalMap = mat.normal.tex.gpu
			if mat.normal.sampler != nil && mat.normal.sampler.gpu != nil && mat.normal.sampler.gpu.Valid() {
				normalSamp = mat.normal.sampler.gpu
			}
			normalScale = ns
			if mesh.tangents != nil && mesh.tangents.Valid() {
				tangentBuf = mesh.tangents
			}
		}
		col := [4]float32{1, 1, 1, 1}
		if m.BaseColor != (math3d.Vec4{}) {
			col = sanitizePerMatColor([4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W}, 1)
		}
		if c, ok := objectColor(pr.drawable.Node); ok {
			col[0] *= c.X
			col[1] *= c.Y
			col[2] *= c.Z
			col = sanitizePerMatColor(col, col[3])
		}
		uvTransform := sanitizeUVTransform(m.UVTransform)
		var uvRot float32
		if isFinite32(m.UVRotation) {
			uvRot = m.UVRotation
		}
		if _, ok := vertexTextureUV(m); ok {
			uvTransform, uvRot = materialUVTransform(m)
		}
		dw := aKey.depthWrite
		mcMat := render3d.MatcapMaterial{
			Texture:       matcapTex,
			NormalMap:     normalMap,
			NormalSampler: normalSamp,
			NormalScale:   normalScale,
			Color:         col,
			AlphaMode:     m.AlphaMode,
			AlphaCutoff:   sanitizeAlphaCutoff(m.AlphaCutoff),
			DoubleSided:   m.DoubleSided,
			DepthWrite:    &dw,
			NoDepthTest:   m.NoDepthTest,
			UVTransform:   uvTransform,
			UVRotation:    uvRot,
		}
		var err error
		if isColored && mesh.colored != nil {
			err = mp.DrawColored(pass, mesh.colored, tangentBuf, rd.Transform, mcMat)
		} else if mesh.gpu != nil {
			err = mp.DrawWithTangents(pass, mesh.gpu, tangentBuf, rd.Transform, mcMat)
		}
		if err == nil {
			// MatcapPipeline binds its own pipeline, @group(1), and @group(2).
			st.pipe = nil
			st.lightGroup = nil
		}

	case MaterialShadingNormal, MaterialShadingDepth:
		if pd == nil || pd.group == nil || mat.group == nil {
			return
		}
		auxShading := ShadingNormal
		if m.Shading == MaterialShadingDepth {
			auxShading = ShadingDepth
		}
		pipe := r.perMatAuxPipelineFor(perMatAuxPipeKey{
			shading: auxShading,
			colored: isColored && mesh.colored != nil,
			pipe:    aKey,
		})
		if pipe == nil {
			return
		}
		drawPipe, drawBG := pipe, pd.group
		if r.partDrawPreparedClip(pd) {
			if pd.clip == nil || pd.clip.group == nil {
				return
			}
			if drawPipe = r.clippedPipeline(pipe); drawPipe == nil {
				return
			}
			drawBG = pd.clip.group
		}
		st.setLightGroup(pass, r.sceneGroup)
		st.setPipeline(pass, drawPipe)
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
		pass.SetBindGroup(BaseColorGroup, mat.group)
		if isColored && mesh.colored != nil {
			mesh.colored.Draw(pass)
		} else if mesh.gpu != nil {
			mesh.gpu.Draw(pass)
		}
	}
}

func (r *Renderer) beginFramePerMaterialShading() {
	r.perMat.frameStarted = true
	for _, p := range r.perMat.matcapPipes {
		if p != nil {
			p.BeginFrame()
		}
	}
	for _, p := range r.perMat.wirePipes {
		if p != nil {
			p.BeginFrame()
		}
	}
	r.beginFrameShadowCatcher()
	r.beginFrameContactShadows()
	for i, wf := range r.perMat.retiredWires {
		if wf != nil {
			_ = wf.Close()
			r.perMat.retiredWires[i] = nil
		}
	}
	r.perMat.retiredWires = r.perMat.retiredWires[:0]
	for i, tex := range r.perMat.retiredTex {
		if tex != nil {
			_ = tex.Close()
			r.perMat.retiredTex[i] = nil
		}
	}
	r.perMat.retiredTex = r.perMat.retiredTex[:0]
}

func (r *Renderer) closePerMaterialShading() error {
	var err error
	for k, p := range r.perMat.matcapPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.perMat.matcapPipes, k)
	}
	for k, p := range r.perMat.wirePipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.perMat.wirePipes, k)
	}
	err = errors.Join(err, r.closeShadowCatcher())
	err = errors.Join(err, r.closeContactShadows())
	for k, p := range r.perMat.auxPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.perMat.auxPipes, k)
	}
	for k, entry := range r.perMat.matcapImages {
		if entry != nil && entry.tex != nil {
			err = errors.Join(err, entry.tex.Close())
		}
		delete(r.perMat.matcapImages, k)
	}
	for k, b := range r.perMat.partMatcapImgs {
		if !b.comparable && b.ownedTex != nil {
			err = errors.Join(err, b.ownedTex.Close())
		}
		delete(r.perMat.partMatcapImgs, k)
	}
	for i, tex := range r.perMat.retiredTex {
		if tex != nil {
			err = errors.Join(err, tex.Close())
			r.perMat.retiredTex[i] = nil
		}
	}
	r.perMat.retiredTex = nil
	for k, wf := range r.perMat.wireMeshes {
		if wf != nil && wf.gpu != nil {
			err = errors.Join(err, wf.gpu.Close())
		}
		delete(r.perMat.wireMeshes, k)
	}
	for i, wf := range r.perMat.retiredWires {
		if wf != nil {
			err = errors.Join(err, wf.Close())
			r.perMat.retiredWires[i] = nil
		}
	}
	r.perMat.retiredWires = nil
	r.perMat.frameStarted = false
	return err
}
