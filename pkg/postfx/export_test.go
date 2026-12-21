package postfx

import (
	"image"

	"github.com/nsgo-dev/nsgo/core"
)

// RenderPipelineStagesForTest executes each stage of p through renderStage (which
// wraps nsgotest.Render in tests) using the exact same stageDims, uniform/texture
// slicing, auxStage routing, and resolveStagePaintInputs logic as Pipeline.Draw.
//
// Workaround for https://github.com/nsgo-dev/nsgo/issues/5272: on macOS windowless
// nsgotest.Render, nested OffscreenCanvas DrawShader inputs drop host.image and fall
// back to the unlocked main-thread canvasFrames cache, racing with OnMain(endCanvasPass)
// under -race. Rendering each stage's DrawShader into a real GPU-rendered *image.RGBA
// exercises every compiled stage shader and Draw wiring without triggering #5272.
func RenderPipelineStagesForTest(
	p *Pipeline,
	frame *image.RGBA,
	w, h int,
	perEffect []core.Uniforms,
	textures []core.ImageSource,
	renderStage func(d *core.Drawing, sw, sh int) (*image.RGBA, error),
) (*image.RGBA, error) {
	srcSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	src := core.ImageSource{Pixels: frame, Size: srcSize, Version: 1}

	// Verify real Pipeline.Draw succeeds and records the multi-pass OffscreenCanvas DAG.
	checkDraw := &core.Drawing{}
	p.Draw(checkDraw, src, core.Bounds{Size: srcSize}, perEffect, textures)

	if len(p.stages) == 1 && p.stages[0].scale == 1 {
		return renderStage(checkDraw, w, h)
	}

	outputs := make([]*image.RGBA, len(p.stages))
	for i, st := range p.stages {
		sw, sh := stageDims(w, h, st.scale)
		inSrc := src
		if st.inputStage >= 0 {
			inImg := outputs[st.inputStage]
			inSrc = core.ImageSource{
				Pixels:  inImg,
				Size:    core.Size{Width: core.Points(inImg.Rect.Dx()), Height: core.Points(inImg.Rect.Dy())},
				Version: uint64(i + 1),
			}
		}
		su := sliceUniforms(perEffect, st.start, st.end)
		stex := sliceTextures(textures, st.start, st.end)
		if st.auxStage != -1 {
			auxSrc := src
			if st.auxStage >= 0 {
				auxImg := outputs[st.auxStage]
				auxSrc = core.ImageSource{
					Pixels:  auxImg,
					Size:    core.Size{Width: core.Points(auxImg.Rect.Dx()), Height: core.Points(auxImg.Rect.Dy())},
					Version: uint64(i + 100),
				}
			}
			stex = bindStageAuxTexture(st.chain, stex, auxSrc)
		}
		u := st.chain.Uniforms(su)
		prog, imgs := p.resolveStagePaintInputs(i, st, st.chain.Images(inSrc, stex))
		d := &core.Drawing{}
		d.DrawShader(prog.Paint(u, imgs...), 0, 0, float32(sw), float32(sh))
		out, err := renderStage(d, sw, sh)
		if err != nil {
			return nil, err
		}
		outputs[i] = out
	}

	finalImg := outputs[len(outputs)-1]
	if finalImg.Rect.Dx() != w || finalImg.Rect.Dy() != h {
		d := &core.Drawing{}
		finalSrc := core.ImageSource{
			Pixels:  finalImg,
			Size:    core.Size{Width: core.Points(finalImg.Rect.Dx()), Height: core.Points(finalImg.Rect.Dy())},
			Version: uint64(len(p.stages) + 200),
		}
		d.DrawShader(plain().program.Paint(nil, finalSrc), 0, 0, float32(w), float32(h))
		return renderStage(d, w, h)
	}
	return finalImg, nil
}

// RenderBloomStagesForTest runs BloomPipeline's real stages through RenderPipelineStagesForTest.
func RenderBloomStagesForTest(
	b *BloomPipeline,
	frame *image.RGBA,
	w, h int,
	renderStage func(d *core.Drawing, sw, sh int) (*image.RGBA, error),
) (*image.RGBA, error) {
	return RenderPipelineStagesForTest(b.pipeline, frame, w, h, b.uniforms, nil, renderStage)
}
