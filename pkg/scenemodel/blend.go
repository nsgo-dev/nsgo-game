package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Material blend modes on Renderer's built-in part pipelines (#3705). A blended part whose Material.Blend is not MaterialBlendNormal draws with a variant of the alpha-blended pipeline it would otherwise use, identical but for its color target's blend state; the variant is made on the first part drawn with it, so a scene without such parts makes none.

// blendPipeKey names the Material.Blend variant of an alpha-blended part pipeline.
type blendPipeKey struct {
	base  *gpu.Pipeline
	blend MaterialBlend
}

// blendState returns the color target blend state of b for a fragment stage writing straight (not premultiplied) alpha, or nil for MaterialBlendNormal and unknown values, which keep the pipeline's own: MaterialBlendAdd adds src·srcAlpha, MaterialBlendMultiply writes src·dst, and MaterialBlendScreen writes src·(1-dst) + dst. The alpha channel follows the same operation.
func (b MaterialBlend) blendState() *gpu.BlendState {
	switch b {
	case MaterialBlendAdd:
		return gpu.BlendAdditive()
	case MaterialBlendMultiply:
		return gpu.BlendMultiply()
	case MaterialBlendScreen:
		return render3d.BlendScreen()
	case MaterialBlendPremultipliedAlpha:
		return gpu.BlendPremultipliedAlpha()
	case MaterialBlendSubtractive:
		return render3d.BlendSubtractive()
	}
	return nil
}

// createPartPipeline creates the part pipeline desc describes, remembering desc when its one color target blends so blendPipeline can make its Material.Blend variants.
func (r *Renderer) createPartPipeline(desc gpu.PipelineDesc) (*gpu.Pipeline, error) {
	pipe, err := r.dev.CreatePipeline(nil, desc)
	if err != nil {
		return nil, err
	}
	r.clip.recordDesc(pipe, desc)
	r.renderState.record(pipe, desc)
	if len(desc.Targets) == 1 && desc.Targets[0].Blend != nil {
		if r.blendDescs == nil {
			r.blendDescs = make(map[*gpu.Pipeline]gpu.PipelineDesc)
		}
		r.blendDescs[pipe] = desc
	}
	return pipe, nil
}

// blendPipeline returns the pipeline a part with Material.Blend b draws with in place of base: base itself when b is MaterialBlendNormal or base does not blend (createPartPipeline did not make it, or made it opaque), and otherwise base's variant with b's blend state, made on first use. It returns nil when making the variant fails, so the part is not drawn rather than drawn with the wrong blending.
func (r *Renderer) blendPipeline(base *gpu.Pipeline, b MaterialBlend) *gpu.Pipeline {
	state := b.blendState()
	if base == nil || state == nil {
		return base
	}
	key := blendPipeKey{base: base, blend: b}
	if p := r.blendPipes[key]; p != nil {
		return p
	}
	desc, ok := r.blendDescs[base]
	if !ok {
		return base
	}
	target := desc.Targets[0]
	target.Blend = state
	desc.Targets = []gpu.ColorTargetState{target}
	desc.Label += "." + b.String()
	p, err := r.dev.CreatePipeline(nil, desc)
	if err != nil {
		return nil
	}
	if r.blendPipes == nil {
		r.blendPipes = make(map[blendPipeKey]*gpu.Pipeline)
	}
	r.blendPipes[key] = p
	r.clip.recordDesc(p, desc)
	return p
}
