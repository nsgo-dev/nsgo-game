package scenemodel

import (
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const contactShadowUnframedRetiredCap = 8

type contactShadowState struct {
	pass        *render3d.ContactShadowPass
	colorFmt    gpu.TextureFormat
	depthFmt    gpu.TextureFormat
	sampleCount int
	linearOut   bool
	retired     []*render3d.ContactShadowPass
}

// SetContactShadows enables, updates, or disables orthographic ground contact
// shadows on r (#4269). Passing nil disables contact shadows and retires the
// internal [render3d.ContactShadowPass] safely.
//
// Contact shadows capture upward-looking orthographic depth within cfg.Far
// above cfg.Center.Y, apply a separable Gaussian blur, and project an
// alpha-blended ground quad in [Renderer.Draw] / [Renderer.RecordScene]. They
// work in IBL-only scenes with zero directional lights, in both static bake
// and dynamic per-frame update modes.
func (r *Renderer) SetContactShadows(cfg *render3d.ContactShadowConfig) error {
	if r == nil || r.closed || r.dev == nil || r.dev.IsLost() || r.cam == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: renderer is not valid"}
	}
	if cfg == nil {
		if r.contact.pass != nil {
			r.retireContactShadowPass(r.contact.pass)
			r.contact.pass = nil
		}
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	colorFmt := r.colorFormatFor(r.shading)
	depthFmt := r.perMatDepthFormat()
	sampleCount := r.sampleCountFor(r.shading)
	linearOut := r.perMatLinearOutput()
	if r.contact.pass != nil && r.contact.pass.Valid() &&
		r.contact.colorFmt == colorFmt &&
		r.contact.depthFmt == depthFmt &&
		r.contact.sampleCount == sampleCount &&
		r.contact.linearOut == linearOut {
		return r.contact.pass.SetConfig(*cfg)
	}
	p, err := render3d.NewContactShadowPass(r.cx, r.dev, r.cam.Layout(), render3d.ContactShadowOptions{
		Label:        r.label + ".contact_shadows",
		Config:       *cfg,
		ColorFormat:  colorFmt,
		DepthFormat:  depthFmt,
		SampleCount:  sampleCount,
		LinearOutput: linearOut,
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return err
	}
	if r.perMat.frameStarted {
		p.BeginFrame()
	}
	if r.contact.pass != nil {
		r.retireContactShadowPass(r.contact.pass)
	}
	r.contact.pass = p
	r.contact.colorFmt = colorFmt
	r.contact.depthFmt = depthFmt
	r.contact.sampleCount = sampleCount
	r.contact.linearOut = linearOut
	return nil
}

// ContactShadows returns the active [render3d.ContactShadowPass], or nil when
// contact shadows are disabled or r is nil/closed.
func (r *Renderer) ContactShadows() *render3d.ContactShadowPass {
	if r == nil || r.closed {
		return nil
	}
	return r.contact.pass
}

// InvalidateContactShadows marks a static/framed contact-shadow bake dirty so
// the next [Renderer.RecordContactShadows] or [Renderer.RecordShadows] pass
// re-bakes depth and blur.
func (r *Renderer) InvalidateContactShadows() {
	if r == nil || r.closed || r.contact.pass == nil {
		return
	}
	r.contact.pass.Invalidate()
}

// BakeContactShadows is an alias for [Renderer.InvalidateContactShadows] that
// schedules a fresh bake on the next capture pass.
func (r *Renderer) BakeContactShadows() {
	r.InvalidateContactShadows()
}

func (r *Renderer) hasContactShadows() bool {
	return r != nil && !r.closed && r.contact.pass != nil && r.contact.pass.Valid()
}

// RecordContactShadows records the orthographic depth capture and separable
// blur passes for active contact shadows into target. [Renderer.RecordShadows]
// and [Renderer.RecordScene] call this automatically.
func (r *Renderer) RecordContactShadows(target render3d.ShadowPassTarget) {
	if !r.hasContactShadows() || target == nil || r.shading.auxiliary() {
		return
	}
	_ = r.contact.pass.Record(target, func(pass *gpu.RenderPass) {
		for i := range r.items {
			it := &r.items[i]
			if it.PipelineID == fogVolumePipelineID || !it.Shadow.CastsShadow() {
				continue
			}
			hSlot, pIdx := splitDrawItemID(it.ID)
			if hSlot < 0 || hSlot >= len(r.handles) {
				continue
			}
			he := &r.handles[hSlot]
			if !he.alive || !he.ready || he.preparedSeq != r.planSeq || pIdx >= len(he.parts) {
				continue
			}
			pr := &he.parts[pIdx]
			if pr.part != nil && pr.part.Material.ShadowCatcher {
				continue
			}
			if pr.skin != nil && (pr.skin.culled || pr.skin.gpuActive()) {
				continue
			}
			blend := it.Blend
			if pr.trans && pr.part != nil {
				blend = drawBlendMode(pr.part.Material)
			}
			if blend == render3d.BlendAlphaBlend {
				continue
			}
			if int(it.MeshID) >= len(r.meshes) || r.meshes[it.MeshID] == nil {
				continue
			}
			sm := r.meshes[it.MeshID]
			if sm.colored != nil && pr.part != nil && drawsVertexColors(pr.part) {
				r.contact.pass.DrawColoredCaster(pass, sm.colored, it.Transform)
			} else if sm.gpu != nil {
				r.contact.pass.DrawCaster(pass, sm.gpu, it.Transform)
			}
		}
	})
}

// DrawContactShadows projects the blurred contact-shadow ground quad into pass.
// [Renderer.Draw], [Renderer.DrawTransparent], and [Renderer.RecordScene] call
// this automatically.
func (r *Renderer) DrawContactShadows(pass *gpu.RenderPass) {
	if !r.hasContactShadows() || pass == nil || r.cam == nil || r.shading.auxiliary() {
		return
	}
	r.drawContactShadowsInPass(pass)
}

func (r *Renderer) drawContactShadowsInPass(pass *gpu.RenderPass) {
	if !r.hasContactShadows() || pass == nil || r.cam == nil {
		return
	}
	_ = r.contact.pass.Draw(pass, r.cam)
}

func (r *Renderer) retireContactShadowPass(p *render3d.ContactShadowPass) {
	if p == nil {
		return
	}
	r.contact.retired = append(r.contact.retired, p)
	if !r.perMat.frameStarted && len(r.contact.retired) > contactShadowUnframedRetiredCap {
		drop := len(r.contact.retired) - contactShadowUnframedRetiredCap
		for i := range drop {
			if r.contact.retired[i] != nil {
				_ = r.contact.retired[i].Close()
				r.contact.retired[i] = nil
			}
		}
		r.contact.retired = r.contact.retired[drop:]
	}
}

func (r *Renderer) beginFrameContactShadows() {
	if r.contact.pass != nil {
		r.contact.pass.BeginFrame()
	}
	for i, p := range r.contact.retired {
		if p != nil {
			_ = p.Close()
			r.contact.retired[i] = nil
		}
	}
	r.contact.retired = r.contact.retired[:0]
}

func (r *Renderer) closeContactShadows() error {
	var err error
	if r.contact.pass != nil {
		err = errors.Join(err, r.contact.pass.Close())
		r.contact.pass = nil
	}
	for i, p := range r.contact.retired {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.contact.retired[i] = nil
		}
	}
	r.contact.retired = nil
	return err
}
