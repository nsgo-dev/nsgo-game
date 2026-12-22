package scenemodel

import (
	"errors"
	"image"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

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

type cachedWireframeMesh struct {
	gpu      *render3d.GPUWireframeMesh
	clothRev uint64
}

type perMaterialShadingState struct {
	frameStarted bool
	matcapPipes  map[perMatPipeKey]*render3d.MatcapPipeline
	wirePipes    map[perMatPipeKey]*render3d.WireframePipeline
	auxPipes     map[perMatAuxPipeKey]*gpu.Pipeline
	matcapImages map[image.Image]*render3d.GPUTexture
	wireMeshes   map[*Part]*cachedWireframeMesh
	retiredWires []*render3d.GPUWireframeMesh
}

func hasPerMaterialShading(m *Material) bool {
	if m == nil {
		return false
	}
	return m.Wireframe ||
		m.Shading == MaterialShadingMatcap ||
		m.Shading == MaterialShadingNormal ||
		m.Shading == MaterialShadingDepth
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

func (r *Renderer) perMatKeyFor(m *Material, rd render3d.ResolvedDraw) perMatPipeKey {
	alphaBlend := m.AlphaMode == render3d.AlphaBlend
	depthWrite := !alphaBlend
	switch m.DepthWrite {
	case DepthWriteOn:
		depthWrite = true
	case DepthWriteOff:
		depthWrite = false
	}
	return perMatPipeKey{
		colorFmt:     r.colorFormatFor(r.shading),
		depthFmt:     r.perMatDepthFormat(),
		sampleCount:  r.sampleCountFor(r.shading),
		linearOutput: r.perMatLinearOutput(),
		blend:        m.Blend,
		alphaBlend:   alphaBlend,
		doubleSided:  m.DoubleSided,
		cullFront:    m.CullFront,
		mirrored:     rd.PipelineID&mirroredPipeline != 0,
		noDepth:      m.NoDepthTest,
		depthWrite:   depthWrite,
		reversedZ:    false,
	}
}

func (r *Renderer) matcapPipelineFor(key perMatPipeKey) *render3d.MatcapPipeline {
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
	alphaMode := render3d.AlphaOpaque
	if key.alphaBlend {
		alphaMode = render3d.AlphaBlend
		blendState = key.blend.blendState()
	}
	dw := key.depthWrite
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
			AlphaMode:    alphaMode,
			BlendState:   blendState,
			DoubleSided:  key.doubleSided,
			CullFront:    key.cullFront,
			Mirrored:     key.mirrored,
			DepthWrite:   &dw,
			NoDepthTest:  key.noDepth,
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
		r.perMat.matcapPipes = make(map[perMatPipeKey]*render3d.MatcapPipeline)
	}
	r.perMat.matcapPipes[key] = pipe
	return pipe
}

func (r *Renderer) wireframePipelineFor(key perMatPipeKey) *render3d.WireframePipeline {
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
	if key.alphaBlend {
		blendState = key.blend.blendState()
	}
	dw := key.depthWrite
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
			DoubleSided:  key.doubleSided,
			CullFront:    key.cullFront,
			Mirrored:     key.mirrored,
			DepthWrite:   &dw,
			NoDepthTest:  key.noDepth,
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
		r.perMat.wirePipes = make(map[perMatPipeKey]*render3d.WireframePipeline)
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
	}
	fallback := r.clustered != nil && r.clustered.IsFallback()
	src, suffix, _, _ := sceneShaders(key.shading, fallback, key.pipe.linearOutput, key.colored)
	mod, err := compileCachedWGSL(src)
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

	var pipe *gpu.Pipeline
	runInScopeScenemodel(r.cx, func() {
		pipe, err = r.dev.CreatePipeline(nil, gpu.PipelineDesc{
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
		})
	})
	if err != nil || pipe == nil {
		return nil
	}
	if r.perMat.auxPipes == nil {
		r.perMat.auxPipes = make(map[perMatAuxPipeKey]*gpu.Pipeline)
	}
	r.perMat.auxPipes[key] = pipe
	return pipe
}

func (r *Renderer) matcapImageTexture(img image.Image) *render3d.GPUTexture {
	if img == nil || r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	if tex := r.perMat.matcapImages[img]; tex != nil {
		if tex.Valid() {
			return tex
		}
		_ = tex.Close()
		delete(r.perMat.matcapImages, img)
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
		r.perMat.matcapImages = make(map[image.Image]*render3d.GPUTexture)
	}
	r.perMat.matcapImages[img] = tex
	return tex
}

func (r *Renderer) wireframeMeshFor(pr *partRecord) *render3d.GPUWireframeMesh {
	if pr == nil || pr.part == nil || r.dev == nil || r.dev.IsLost() || r.closed {
		return nil
	}
	var clothRev uint64
	if pr.cloth != nil {
		clothRev = pr.cloth.revision
	}
	if cached := r.perMat.wireMeshes[pr.part]; cached != nil {
		if cached.gpu.Valid() && cached.clothRev == clothRev {
			return cached.gpu
		}
		if cached.gpu != nil {
			r.perMat.retiredWires = append(r.perMat.retiredWires, cached.gpu)
		}
		delete(r.perMat.wireMeshes, pr.part)
	}
	wm, err := render3d.BuildWireframeMesh(pr.part.Mesh)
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
		r.perMat.wireMeshes = make(map[*Part]*cachedWireframeMesh)
	}
	r.perMat.wireMeshes[pr.part] = &cachedWireframeMesh{
		gpu:      gpuMesh,
		clothRev: clothRev,
	}
	return gpuMesh
}

func (r *Renderer) drawPerMaterialShading(pass *gpu.RenderPass, st *drawState, pr *partRecord, pd *partDraw, rd render3d.ResolvedDraw) {
	if pr == nil || pr.part == nil || r.dev == nil || r.dev.IsLost() || r.closed {
		return
	}
	m := &pr.part.Material
	key := r.perMatKeyFor(m, rd)

	if m.Wireframe {
		wfMesh := r.wireframeMeshFor(pr)
		if wfMesh == nil {
			return
		}
		wp := r.wireframePipelineFor(key)
		if wp == nil {
			return
		}
		col := m.WireframeColor
		if col == ([4]float32{}) {
			if m.BaseColor != (math3d.Vec4{}) {
				a := min(max(m.BaseColor.W, 0), 1)
				if a == 0 {
					a = 1
				}
				col = [4]float32{max(m.BaseColor.X, 0), max(m.BaseColor.Y, 0), max(m.BaseColor.Z, 0), a}
			} else {
				col = [4]float32{1, 1, 1, 1}
			}
		}
		if c, ok := objectColor(pr.drawable.Node); ok {
			col[0] *= c.X
			col[1] *= c.Y
			col[2] *= c.Z
		}
		dw := key.depthWrite
		wfMat := render3d.WireframeMaterial{
			Color:       col,
			LineWidth:   m.WireframeWidth,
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
		mp := r.matcapPipelineFor(key)
		if mp == nil {
			return
		}
		var matcapTex *render3d.GPUTexture
		if m.Matcap != nil && m.Matcap.Valid() {
			matcapTex = m.Matcap
		} else if m.MatcapImage != nil {
			matcapTex = r.matcapImageTexture(m.MatcapImage)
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
			tangentBuf = mesh.tangents
		}
		col := [4]float32{1, 1, 1, 1}
		if m.BaseColor != (math3d.Vec4{}) {
			col = [4]float32{
				max(m.BaseColor.X, 0),
				max(m.BaseColor.Y, 0),
				max(m.BaseColor.Z, 0),
				min(max(m.BaseColor.W, 0), 1),
			}
		}
		if c, ok := objectColor(pr.drawable.Node); ok {
			col[0] *= c.X
			col[1] *= c.Y
			col[2] *= c.Z
		}
		var uvRot float32
		if isFinite32(m.UVRotation) {
			uvRot = m.UVRotation
		}
		dw := key.depthWrite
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
			UVTransform:   sanitizeUVTransform(m.UVTransform),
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
			pipe:    key,
		})
		if pipe == nil {
			return
		}
		st.setLightGroup(pass, r.sceneGroup)
		st.setPipeline(pass, pipe)
		pass.SetBindGroup(render3d.PBRDrawGroup, pd.group)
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
	for i, wf := range r.perMat.retiredWires {
		if wf != nil {
			_ = wf.Close()
			r.perMat.retiredWires[i] = nil
		}
	}
	r.perMat.retiredWires = r.perMat.retiredWires[:0]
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
	for k, p := range r.perMat.auxPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.perMat.auxPipes, k)
	}
	for k, tex := range r.perMat.matcapImages {
		if tex != nil {
			err = errors.Join(err, tex.Close())
		}
		delete(r.perMat.matcapImages, k)
	}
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
