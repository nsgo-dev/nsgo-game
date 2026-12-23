package scenemodel

import (
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func (r *Renderer) shadowCatcherPipelineFor(key perMatRendererPipeKey) *render3d.ShadowCatcherPipeline {
	if r == nil || r.dev == nil || r.dev.IsLost() || r.closed || r.cam == nil {
		return nil
	}
	if r.perMat.shadowCatcherPipes == nil {
		r.perMat.shadowCatcherPipes = make(map[perMatRendererPipeKey]*render3d.ShadowCatcherPipeline)
	}
	if p := r.perMat.shadowCatcherPipes[key]; p != nil {
		if p.Valid() {
			return p
		}
		delete(r.perMat.shadowCatcherPipes, key)
	}
	opts := render3d.ShadowCatcherPipelineOptions{
		Label:        r.label + ".shadow_catcher",
		ColorFormat:  key.colorFmt,
		DepthFormat:  key.depthFmt,
		SampleCount:  key.sampleCount,
		LinearOutput: key.linearOutput,
		ReversedZ:    key.reversedZ,
		CullFront:    key.cullFront,
		Mirrored:     key.extraMirror,
		Retained:     r.opts.Retained,
	}
	if key.blend != MaterialBlendNormal {
		if b := key.blend.blendState(); b != nil {
			bc := *b
			opts.BlendState = &bc
		}
	}
	p, err := render3d.NewShadowCatcherPipeline(r.cx, r.dev, r.cam.Layout(), opts)
	if err != nil {
		return nil
	}
	if r.perMat.frameStarted {
		p.BeginFrame()
	}
	r.perMat.shadowCatcherPipes[key] = p
	return p
}

func (r *Renderer) activeShadowCatcherShadows(noReceive bool, layer uint32) render3d.ShadowCatcherShadows {
	if noReceive {
		return render3d.ShadowCatcherShadows{}
	}
	if layer == 0 {
		layer = 1
	}
	var s render3d.ShadowCatcherShadows
	if r.dirShadowActive && (r.dirLightLayerMask == 0 || layer&r.dirLightLayerMask != 0) {
		if r.csm != nil && r.csm.Valid() && r.csmStrength > 0 {
			s.CSM = r.csm
			s.CSMStrength = r.csmStrength
		} else if r.dirShadow != nil && r.dirShadow.Valid() {
			s.Directional = r.dirShadow
			if r.dirShadowBuf != nil && r.dirShadowBuf.Valid() {
				s.DirectionalUniforms = r.dirShadowBuf
			}
			if r.shadowSampler != nil && r.shadowSampler.Valid() {
				s.DirectionalSampler = r.shadowSampler
			}
		}
	}
	if r.spotShadowActive && r.spotShadow != nil && r.spotShadow.Valid() {
		s.SpotAtlas = r.spotShadow
		if r.spotShadowBuf != nil && r.spotShadowBuf.Valid() {
			s.SpotAtlasUniforms = r.spotShadowBuf
		}
	}
	if r.ptShadowActive && r.pointShadow != nil && r.pointShadow.Valid() && (r.ptLightLayerMask == 0 || layer&r.ptLightLayerMask != 0) {
		s.PointAtlas = r.pointShadow
		if r.ptShadowBuf != nil && r.ptShadowBuf.Valid() {
			s.PointAtlasUniforms = r.ptShadowBuf
		}
	}
	return s
}

func (r *Renderer) drawShadowCatcherPart(pass *gpu.RenderPass, st *drawState, pr *partRecord, rd render3d.ResolvedDraw, rKey perMatRendererPipeKey) {
	if rd.InvertDither || pr == nil || pr.part == nil {
		return
	}
	if int(rd.MeshID) >= len(r.meshes) {
		return
	}
	mesh := r.meshes[rd.MeshID]
	if mesh == nil {
		return
	}
	p := r.shadowCatcherPipelineFor(rKey)
	if p == nil {
		return
	}
	m := &pr.part.Material
	var col [3]float32
	for i := range 3 {
		if isFinite32(m.ShadowColor[i]) && m.ShadowColor[i] > 0 {
			col[i] = m.ShadowColor[i]
		}
	}
	opacity := float32(1)
	if isFinite32(m.ShadowOpacity) && m.ShadowOpacity > 0 {
		opacity = min(m.ShadowOpacity, 1)
	}
	dw := m.DepthWrite == DepthWriteOn
	ab := true
	scMat := render3d.ShadowCatcherMaterial{
		ShadowColor:   col,
		ShadowOpacity: opacity,
		DepthWrite:    &dw,
		DoubleSided:   m.DoubleSided,
		NoDepthTest:   m.NoDepthTest,
		AlphaBlend:    &ab,
	}
	noReceive := pr.part.NoReceiveShadow || m.NoReceiveShadow || (pr.drawable != nil && pr.drawable.NoReceiveShadow)
	shadows := r.activeShadowCatcherShadows(noReceive, rd.EffectiveLightLayer())
	isColored := rd.PipelineID&coloredPipelineBit != 0
	var err error
	if isColored && mesh.colored != nil {
		err = p.DrawColored(pass, mesh.colored, rd.Transform, scMat, shadows)
	} else if mesh.gpu != nil {
		err = p.Draw(pass, mesh.gpu, rd.Transform, scMat, shadows)
	}
	if err == nil {
		// ShadowCatcherPipeline binds its own pipeline, @group(1), and @group(2).
		st.pipe = nil
		st.lightGroup = nil
	}
}

func (r *Renderer) beginFrameShadowCatcher() {
	for _, p := range r.perMat.shadowCatcherPipes {
		if p != nil {
			p.BeginFrame()
		}
	}
}

func (r *Renderer) closeShadowCatcher() error {
	var err error
	for k, p := range r.perMat.shadowCatcherPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.perMat.shadowCatcherPipes, k)
	}
	return err
}
