package scenemodel

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type planarProbeState struct {
	pass            *render3d.PlanarReflectionPass
	captured        bool
	scale           float32
	clipBias        float32
	colorFormat     gpu.TextureFormat
	sampleCount     uint32
	mainSampleCount uint32
}

func (s *planarProbeState) close() error {
	if s == nil {
		return nil
	}
	s.captured = false
	if s.pass == nil {
		return nil
	}
	err := s.pass.Close()
	s.pass = nil
	return err
}

func (r *Renderer) hasActivePlanarReflections() bool {
	if r == nil || r.closed || r.opts.DisableProbes || r.activeOverrideMaterial() != nil || r.shading.auxiliary() {
		return false
	}
	for _, p := range r.planarProbes {
		if p == nil || p.Doc.EffectiveOpacity() <= 0 {
			continue
		}
		if p.Node != nil && (!p.Node.EffectiveVisible() || !p.Node.EffectiveEnabled()) {
			continue
		}
		return true
	}
	return false
}

// drawsInPlanarReflections reports whether the planar reflection passes draw it in a view of layer mask viewMask: they draw every opaque, cutout and alpha-hashed item the main pass may draw, unculled.
func drawsInPlanarReflections(it *render3d.DrawItem, viewMask uint32) bool {
	return (it.Blend == render3d.BlendOpaque || it.Blend == render3d.BlendAlphaMask) && it.Shadow.DrawsMain() && it.EffectiveLayer()&viewMask != 0
}

// HasPlanarReflections reports whether the renderer has at least one visible, enabled planar reflection probe to capture and draw in the current shading mode.
func (r *Renderer) HasPlanarReflections() bool {
	return r.hasActivePlanarReflections()
}

func (r *Renderer) ensurePlanarMesh() (*render3d.GPUMesh, error) {
	if r.planarMesh != nil && r.planarMesh.Valid() {
		return r.planarMesh, nil
	}
	planeMesh, err := PrimitiveMesh("plane")
	if err != nil {
		return nil, fmt.Errorf("scenemodel: planar reflection plane mesh: %w", err)
	}
	gm, err := render3d.UploadMesh(nil, r.dev, planeMesh, render3d.MeshUpload{
		Label:    r.label + ".planar_reflection.mesh",
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: upload planar reflection mesh: %w", err)
	}
	if r.planarMesh != nil {
		_ = r.planarMesh.Close()
	}
	r.planarMesh = gm
	return gm, nil
}

func (r *Renderer) ensurePlanarPass(idx int, w, h uint32, p *PlanarReflectionProbe) (*render3d.PlanarReflectionPass, error) {
	for len(r.planarStates) <= idx {
		r.planarStates = append(r.planarStates, planarProbeState{})
	}
	st := &r.planarStates[idx]
	scale := p.Doc.EffectiveResolutionScale()
	clipBias := p.Doc.ClipOffset
	colorFmt := r.colorFormatFor(r.shading)
	samples := uint32(r.sampleCountFor(r.shading))
	if samples == 0 {
		samples = 1
	}
	reflSamples := samples
	if reflSamples != 1 && reflSamples != 4 {
		reflSamples = 1
	}
	if st.pass != nil && st.pass.Valid() && st.scale == scale && st.clipBias == clipBias && st.colorFormat == colorFmt && st.sampleCount == reflSamples && st.mainSampleCount == samples {
		if _, err := st.pass.Resize(r.dev, w, h); err != nil {
			return nil, fmt.Errorf("scenemodel: resize planar reflection %q: %w", p.Object, err)
		}
		return st.pass, nil
	}
	_ = st.close()
	pass, err := render3d.NewPlanarReflectionPass(nil, r.dev, render3d.PlanarReflectionOptions{
		Label:           fmt.Sprintf("%s.planar.%s", r.label, p.Object),
		Width:           w,
		Height:          h,
		Scale:           scale,
		ColorFormat:     colorFmt,
		DepthFormat:     r.effectiveDepthFormat(),
		MainColorFormat: colorFmt,
		MainDepthFormat: r.effectiveDepthFormat(),
		SampleCount:     reflSamples,
		MainSampleCount: samples,
		ClipBias:        clipBias,
		Retained:        r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: planar reflection %q: %w", p.Object, err)
	}
	st.pass = pass
	st.scale = scale
	st.clipBias = clipBias
	st.colorFormat = colorFmt
	st.sampleCount = reflSamples
	st.mainSampleCount = samples
	return pass, nil
}

// RecordPlanarReflections records offscreen reflected passes into target (a *gpu.Frame or *gpu.Encoder) for every visible, enabled planar reflection probe in the scene. Call it after Prepare and RecordShadows and before the main render pass that calls Draw or DrawPlanarReflections; RecordScene, CaptureFrame, and ImageRenderer call it automatically.
func (r *Renderer) RecordPlanarReflections(target render3d.ShadowPassTarget, clear core.Color, drawSky func(*gpu.RenderPass)) error {
	if r == nil {
		return nil
	}
	for i := range r.planarStates {
		r.planarStates[i].captured = false
	}
	if target == nil || r.cam == nil || !r.hasPreparedCam || !r.hasActivePlanarReflections() {
		return nil
	}
	vw, vh := r.effectiveViewport()
	w, h := uint32(max(vw, 1)), uint32(max(vh, 1))
	for i, p := range r.planarProbes {
		if p == nil || p.Doc.EffectiveOpacity() <= 0 {
			continue
		}
		if p.Node != nil && (!p.Node.EffectiveVisible() || !p.Node.EffectiveEnabled()) {
			continue
		}
		prp, err := r.ensurePlanarPass(i, w, h, p)
		if err != nil {
			return err
		}
		prp.BeginFrame()
		pass, active, err := prp.BeginReflectionPass(target, &r.preparedCam, p.WorldPlane(), clear)
		if err != nil {
			return fmt.Errorf("scenemodel: planar reflection %q pass: %w", p.Object, err)
		}
		if !active {
			continue
		}
		if drawSky != nil {
			drawSky(pass)
		}
		savedCam := r.cam
		r.cam = prp.CameraBuffer()
		r.planarReflectPass = true
		r.planarSkipObject = p.Object
		r.drawList(pass, r.planarOpaqueDraws, false)
		r.planarSkipObject = ""
		r.planarReflectPass = false
		r.cam = savedCam
		pass.End()
		r.planarStates[i].captured = true
	}
	return nil
}

// DrawPlanarReflections draws every planar reflection probe captured by RecordPlanarReflections in the current frame into pass. Draw calls it automatically after DrawOpaque.
func (r *Renderer) DrawPlanarReflections(pass *gpu.RenderPass) {
	if r == nil || pass == nil || !r.hasPreparedCam || !r.hasActivePlanarReflections() {
		return
	}
	mesh, err := r.ensurePlanarMesh()
	if err != nil || mesh == nil {
		return
	}
	pass.PushDebugGroup("render3d.planar_reflections")
	defer pass.PopDebugGroup()
	for i, p := range r.planarProbes {
		if p == nil || p.Doc.EffectiveOpacity() <= 0 || i >= len(r.planarStates) {
			continue
		}
		st := &r.planarStates[i]
		if !st.captured || st.pass == nil || !st.pass.Valid() {
			continue
		}
		_ = st.pass.DrawReflector(pass, &r.preparedCam, mesh, p.WorldMatrix(), p.ReflectorOptions())
	}
}

func (r *Renderer) closePlanarReflections() error {
	if r == nil {
		return nil
	}
	var err error
	for i := range r.planarStates {
		err = errors.Join(err, r.planarStates[i].close())
	}
	r.planarStates = nil
	if r.planarMesh != nil {
		err = errors.Join(err, r.planarMesh.Close())
		r.planarMesh = nil
	}
	r.planarOpaqueDraws = nil
	return err
}
