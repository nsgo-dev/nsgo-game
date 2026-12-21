package postfx

import (
	"fmt"
	"image"
	"maps"
	"math"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// postfxOffscreenIDBase places postfx offscreen target IDs in a disjoint upper
	// namespace from core.OffscreenImage (starting at 1) and lights2d (1 << 62).
	postfxOffscreenIDBase uint64 = 1 << 61
)

var nextPostfxOffscreenID atomic.Uint64

type stageSpec struct {
	effects    []Effect
	scale      float32
	inputStage int // -1 = original input frame; >= 0 = output of stage inputStage
	auxStage   int // -1 = none; -2 = original input frame; >= 0 = output of stage auxStage
}

type pipelineStage struct {
	chain      *Chain
	start, end int
	scale      float32
	inputStage int
	auxStage   int
}

type maskedProgramKey struct {
	stage int
	mask  uint8
}

// Pipeline executes a single-pass or multi-pass sequence of post-processing stages
// using reusable core.OffscreenCanvas intermediate targets and Drawing.DrawShader,
// with exact CPU parity via Reference and ReferenceWithTextures.
//
// Each intermediate stage keeps a persistent offscreen target ID reused across frames
// and across resizes by incrementing Version, preventing platform offscreenCache leaks
// and avoiding cycle conflicts in platforms that guard recursive OffscreenCanvas
// evaluation by ID. Call Dispose when the pipeline is no longer needed.
type Pipeline struct {
	effects        []Effect
	stages         []pipelineStage
	uniforms       []map[string]bool
	hasTex         []bool
	slotIDs        []uint64
	maskedPrograms map[maskedProgramKey]*core.ShaderProgram
	version        uint64
	lastW          int
	lastH          int
	resizeCount    int
	cpuFallback    *image.RGBA
	cpuVersion     uint64
	disposed       bool
}

// CompilePipeline compiles effects into a reusable multi-pass Pipeline.
// Effects without Barrier or ResolutionScale < 1 fuse into a single zero-overhead stage;
// effects with Barrier == true (for index > 0) or a distinct ResolutionScale in (0, 1]
// start a new stage backed by an intermediate offscreen target.
func CompilePipeline(effects ...Effect) (*Pipeline, error) {
	c, err := Compile(effects...)
	if err != nil {
		return nil, err
	}
	return NewPipeline(c), nil
}

// MustCompilePipeline is CompilePipeline for effects that are part of the program:
// it panics when compilation fails.
func MustCompilePipeline(effects ...Effect) *Pipeline {
	p, err := CompilePipeline(effects...)
	if err != nil {
		panic(err)
	}
	return p
}

// NewPipeline wraps a compiled Chain (single-pass or multi-pass) in a Pipeline runner
// with reusable offscreen targets and Dispose lifecycle. A nil chain creates a
// passthrough pipeline that draws the input image unchanged.
func NewPipeline(c *Chain) *Pipeline {
	if c == nil {
		return &Pipeline{}
	}
	p := &Pipeline{
		effects:  slices.Clone(c.effects),
		uniforms: make([]map[string]bool, len(c.uniforms)),
		hasTex:   make([]bool, len(c.effects)),
	}
	copy(p.uniforms, c.uniforms)
	for i := range c.effects {
		p.hasTex[i] = c.HasTexture(i)
	}
	if len(c.stages) == 0 {
		p.stages = []pipelineStage{{
			chain:      c,
			start:      0,
			end:        len(c.effects),
			scale:      1,
			inputStage: -1,
			auxStage:   -1,
		}}
		return p
	}
	p.stages = make([]pipelineStage, len(c.stages))
	for i, st := range c.stages {
		inIdx := i - 1
		if i == 0 {
			inIdx = -1
		}
		p.stages[i] = pipelineStage{
			chain:      st.chain,
			start:      st.start,
			end:        st.end,
			scale:      st.scale,
			inputStage: inIdx,
			auxStage:   -1,
		}
	}
	return p
}

// compileStagesPipeline builds a Pipeline from explicit stage specifications,
// supporting both linear chains and DAGs (such as mip-chain bloom) where later
// stages read earlier stage outputs or the original scene via auxStage.
func compileStagesPipeline(specs []stageSpec) (*Pipeline, error) {
	if len(specs) == 0 {
		return &Pipeline{}, nil
	}
	total := 0
	for _, sp := range specs {
		total += len(sp.effects)
	}
	p := &Pipeline{
		effects:  make([]Effect, 0, total),
		stages:   make([]pipelineStage, 0, len(specs)),
		uniforms: make([]map[string]bool, 0, total),
		hasTex:   make([]bool, 0, total),
	}
	offset := 0
	for i, sp := range specs {
		if sp.inputStage >= i || sp.inputStage < -1 {
			return nil, fmt.Errorf("postfx: stage %d: invalid inputStage %d", i, sp.inputStage)
		}
		if sp.auxStage >= i || sp.auxStage < -2 {
			return nil, fmt.Errorf("postfx: stage %d: invalid auxStage %d", i, sp.auxStage)
		}
		sc, err := compileFused(sp.effects, offset)
		if err != nil {
			return nil, err
		}
		scale := sanitizeResolutionScale(sp.scale)
		p.stages = append(p.stages, pipelineStage{
			chain:      sc,
			start:      offset,
			end:        offset + len(sp.effects),
			scale:      scale,
			inputStage: sp.inputStage,
			auxStage:   sp.auxStage,
		})
		p.effects = append(p.effects, sp.effects...)
		p.uniforms = append(p.uniforms, sc.uniforms...)
		for j := range sp.effects {
			p.hasTex = append(p.hasTex, sc.HasTexture(j))
		}
		offset += len(sp.effects)
	}
	return p, nil
}

// Len returns the total number of effects in the pipeline.
func (p *Pipeline) Len() int {
	if p == nil {
		return 0
	}
	return len(p.effects)
}

// PassCount returns the number of render passes in the pipeline.
func (p *Pipeline) PassCount() int {
	if p == nil {
		return 0
	}
	return len(p.stages)
}

// PassSource returns the compiled Kage source of pass i, or empty if out of range.
func (p *Pipeline) PassSource(i int) string {
	if p == nil || i < 0 || i >= len(p.stages) {
		return ""
	}
	return p.stages[i].chain.source
}

// PassProgram returns the compiled shader program of pass i, or nil if out of range
// or built without shader compilation (nsgo_noshader).
func (p *Pipeline) PassProgram(i int) *core.ShaderProgram {
	if p == nil || i < 0 || i >= len(p.stages) {
		return nil
	}
	return p.stages[i].chain.program
}

// PassScale returns the sanitized resolution scale of pass i in (0, 1], or 0 if out of range.
func (p *Pipeline) PassScale(i int) float32 {
	if p == nil || i < 0 || i >= len(p.stages) {
		return 0
	}
	return p.stages[i].scale
}

// HasShaders reports whether every stage in the pipeline has a compiled GPU shader program.
func (p *Pipeline) HasShaders() bool {
	if p == nil || len(p.stages) == 0 {
		return false
	}
	for _, st := range p.stages {
		if st.chain == nil || st.chain.program == nil {
			return false
		}
	}
	return true
}

// Disposed reports whether Dispose has been called on p.
func (p *Pipeline) Disposed() bool {
	return p == nil || p.disposed
}

// Dispose releases cached offscreen target metadata and CPU fallback buffers.
// Calling Dispose more than once is safe and idempotent.
func (p *Pipeline) Dispose() {
	if p == nil || p.disposed {
		return
	}
	p.disposed = true
	p.slotIDs = nil
	p.maskedPrograms = nil
	p.cpuFallback = nil
	p.lastW = 0
	p.lastH = 0
}

// ResizeCount reports how many times the pipeline recreated its intermediate targets
// due to output dimension changes (excluding the initial sizing).
func (p *Pipeline) ResizeCount() int {
	if p == nil {
		return 0
	}
	return p.resizeCount
}

func stageDims(targetW, targetH int, scale float32) (int, int) {
	s := float64(sanitizeResolutionScale(scale))
	sw := max(1, int(math.Round(float64(targetW)*s)))
	sh := max(1, int(math.Round(float64(targetH)*s)))
	return sw, sh
}

func (p *Pipeline) ensureSlots(w, h int) {
	if len(p.stages) == 1 && p.stages[0].scale == 1 {
		return
	}
	resized := p.lastW != 0 && p.lastH != 0 && (p.lastW != w || p.lastH != h)
	if resized {
		p.resizeCount++
	}
	p.lastW, p.lastH = w, h
	// Keep existing slotIDs across resizes: bumping Version replaces the cached
	// offscreen bitmap in place without leaking orphaned IDs in offscreenCache.
	if len(p.slotIDs) != len(p.stages) {
		p.slotIDs = make([]uint64, len(p.stages))
		for i := range p.slotIDs {
			p.slotIDs[i] = postfxOffscreenIDBase | nextPostfxOffscreenID.Add(1)
		}
	}
}

func sliceUniforms(perEffect []core.Uniforms, start, end int) []core.Uniforms {
	if start >= len(perEffect) {
		return nil
	}
	if end > len(perEffect) {
		end = len(perEffect)
	}
	return perEffect[start:end]
}

func sliceTextures(textures []core.ImageSource, start, end int) []core.ImageSource {
	if start >= len(textures) {
		return nil
	}
	if end > len(textures) {
		end = len(textures)
	}
	return textures[start:end]
}

// Draw executes all stages of the pipeline over src and draws the final output into d
// within bounds. It reuses offscreen target IDs across frames and recreates them on
// target resize.
//
// Guards: nil/disposed pipeline, nil Drawing, zero ImageSource, and non-positive or
// non-finite bounds are safe no-ops. Empty pipelines draw src directly. On builds
// without shaders (such as nsgo_noshader), Draw runs the CPU Reference fallback when
// src.Pixels is available and non-animated, or draws src directly without shader ops.
func (p *Pipeline) Draw(d *core.Drawing, src core.ImageSource, bounds core.Bounds, perEffect []core.Uniforms, textures []core.ImageSource) {
	if p == nil || p.disposed || d == nil || isZeroImageSource(src) {
		return
	}
	bw := float64(bounds.Size.Width)
	bh := float64(bounds.Size.Height)
	bx := float64(bounds.Origin.X)
	by := float64(bounds.Origin.Y)
	if !(bw > 0) || !(bh > 0) || math.IsInf(bw, 0) || math.IsInf(bh, 0) ||
		math.IsNaN(bx) || math.IsInf(bx, 0) || math.IsNaN(by) || math.IsInf(by, 0) {
		return
	}
	w := int(math.Round(bw))
	h := int(math.Round(bh))
	if w <= 0 || h <= 0 {
		return
	}
	if len(perEffect) > len(p.effects) {
		panic(fmt.Sprintf("postfx: uniforms for %d effects, but the chain has %d", len(perEffect), len(p.effects)))
	}
	if len(textures) > len(p.effects) {
		panic(fmt.Sprintf("postfx: textures for %d effects, but the chain has %d", len(textures), len(p.effects)))
	}

	if len(p.stages) == 0 || (len(p.stages) == 1 && len(p.effects) == 0) {
		d.DrawImageIn(src, float32(bx), float32(by), float32(bw), float32(bh))
		return
	}

	// Clean fallback when shaders are unavailable (e.g. -tags nsgo_noshader).
	if !p.HasShaders() {
		p.drawFallback(d, src, bounds, w, h, perEffect, textures)
		return
	}

	p.ensureSlots(w, h)
	p.version++
	ver := p.version

	stageSources := make([]core.ImageSource, len(p.stages))
	lastIdx := len(p.stages) - 1

	for i, st := range p.stages {
		sw, sh := stageDims(w, h, st.scale)
		inSrc := src
		if st.inputStage >= 0 {
			inSrc = stageSources[st.inputStage]
		}
		su := sliceUniforms(perEffect, st.start, st.end)
		stex := sliceTextures(textures, st.start, st.end)
		if st.auxStage != -1 {
			auxSrc := src
			if st.auxStage >= 0 {
				auxSrc = stageSources[st.auxStage]
			}
			stex = bindStageAuxTexture(st.chain, stex, auxSrc)
		}
		u := st.chain.Uniforms(su)
		prog, imgs := p.resolveStagePaintInputs(i, st, st.chain.Images(inSrc, stex))
		paint := prog.Paint(u, imgs...)

		if i == lastIdx && st.scale == 1 {
			d.DrawShader(paint, float32(bx), float32(by), float32(bw), float32(bh))
			return
		}

		sub := &core.Drawing{}
		sub.DrawShader(paint, 0, 0, float32(sw), float32(sh))
		sz := core.Size{Width: core.Points(sw), Height: core.Points(sh)}
		off := &core.OffscreenCanvas{
			ID:      p.slotIDs[i],
			Version: ver,
			Size:    sz,
			Scale:   1,
			Drawing: sub,
		}
		stageSources[i] = core.ImageSource{
			Offscreen: off,
			Size:      sz,
			Version:   ver,
		}
	}

	// Final stage ran at ResolutionScale < 1; blit it to the output rect using
	// the nearest-texel passthrough shader (matching CPU Reference mapping).
	finalSrc := stageSources[lastIdx]
	if pt := plain(); pt != nil && pt.program != nil {
		d.DrawShader(pt.program.Paint(nil, finalSrc), float32(bx), float32(by), float32(bw), float32(bh))
		return
	}
	d.DrawImageIn(finalSrc, float32(bx), float32(by), float32(bw), float32(bh))
}

func (p *Pipeline) drawFallback(d *core.Drawing, src core.ImageSource, bounds core.Bounds, w, h int, perEffect []core.Uniforms, textures []core.ImageSource) {
	bx, by := float32(bounds.Origin.X), float32(bounds.Origin.Y)
	bw, bh := float32(bounds.Size.Width), float32(bounds.Size.Height)
	if src.Pixels != nil {
		if out, err := p.ReferenceWithTextures(src.Pixels, w, h, perEffect, textures); err == nil && out != nil {
			p.cpuFallback = out
			p.cpuVersion++
			d.DrawImageIn(core.ImageSource{
				Pixels:  out,
				Size:    bounds.Size,
				Version: p.cpuVersion,
			}, bx, by, bw, bh)
			return
		}
	}
	d.DrawImageIn(src, bx, by, bw, bh)
}

func bindStageAuxTexture(sc *Chain, existing []core.ImageSource, aux core.ImageSource) []core.ImageSource {
	out := make([]core.ImageSource, len(sc.effects))
	copy(out, existing)
	for j := range sc.effects {
		if sc.HasTexture(j) && isZeroImageSource(out[j]) {
			out[j] = aux
			break
		}
	}
	return out
}

// resolveStagePaintInputs avoids passing zero ImageSource entries in pass.Images.
// Trailing zero auxiliary slots are trimmed so platforms bind a 0x0 blank texture.
// When an interior auxiliary slot is zero while a later slot is bound (workaround for
// https://github.com/nsgo-dev/nsgo/issues/5276, where windowless RenderDrawing fails
// with "imageload: empty source" on interior zero slots), the stage is compiled once
// with a bound-slot mask that compacts active textures into image1..imageK and routes
// unbound Texture/TextureSize calls to exact 0x0 transparent stubs.
func (p *Pipeline) resolveStagePaintInputs(stageIdx int, st pipelineStage, imgs []core.ImageSource) (*core.ShaderProgram, []core.ImageSource) {
	end := len(imgs)
	for end > 1 && isZeroImageSource(imgs[end-1]) {
		end--
	}
	trimmed := imgs[:end]
	hasInteriorZero := false
	for i := 1; i < len(trimmed); i++ {
		if isZeroImageSource(trimmed[i]) {
			hasInteriorZero = true
			break
		}
	}
	if !hasInteriorZero {
		return st.chain.program, trimmed
	}

	var mask uint8
	compact := make([]core.ImageSource, 1, len(trimmed))
	compact[0] = trimmed[0]
	for i := 1; i < len(trimmed); i++ {
		if !isZeroImageSource(trimmed[i]) {
			mask |= 1 << uint(i-1)
			compact = append(compact, trimmed[i])
		}
	}
	key := maskedProgramKey{stage: stageIdx, mask: mask}
	if p.maskedPrograms == nil {
		p.maskedPrograms = map[maskedProgramKey]*core.ShaderProgram{}
	}
	prog, ok := p.maskedPrograms[key]
	if !ok {
		if mc, err := compileFusedWithTexMask(st.chain.effects, st.start, mask); err == nil && mc.program != nil {
			prog = mc.program
			p.maskedPrograms[key] = prog
		} else {
			return st.chain.program, trimmed
		}
	}
	return prog, compact
}

// Reference executes the pipeline on the CPU into a width by height RGBA picture,
// allocating intermediate *image.RGBA buffers across pass barriers for exact parity
// with GPU multi-pass execution.
func (p *Pipeline) Reference(frame *image.RGBA, width, height int, perEffect []core.Uniforms) (*image.RGBA, error) {
	return p.ReferenceWithTextures(frame, width, height, perEffect, nil)
}

// ReferenceWithTextures is Reference with per-effect auxiliary texture overrides.
func (p *Pipeline) ReferenceWithTextures(frame *image.RGBA, width, height int, perEffect []core.Uniforms, textures []core.ImageSource) (*image.RGBA, error) {
	if p == nil {
		return plain().Reference(frame, width, height, nil)
	}
	if len(p.stages) == 0 {
		return plain().Reference(frame, width, height, nil)
	}
	if err := p.validateReferenceArgs(perEffect, textures); err != nil {
		return nil, err
	}
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rect(0, 0, max(width, 0), max(height, 0))), nil
	}
	if len(p.stages) == 1 && p.stages[0].scale == 1 && p.stages[0].inputStage == -1 && p.stages[0].auxStage == -1 {
		return p.stages[0].chain.ReferenceWithTextures(frame, width, height, perEffect, textures)
	}

	outputs := make([]*image.RGBA, len(p.stages))
	for i, st := range p.stages {
		sw, sh := stageDims(width, height, st.scale)
		inImg := frame
		if st.inputStage >= 0 {
			inImg = outputs[st.inputStage]
		}
		su := sliceUniforms(perEffect, st.start, st.end)
		stex := sliceTextures(textures, st.start, st.end)
		if st.auxStage != -1 {
			auxImg := frame
			if st.auxStage >= 0 {
				auxImg = outputs[st.auxStage]
			}
			stex = bindStageAuxTexture(st.chain, stex, core.ImageSource{Pixels: auxImg})
		}
		out, err := st.chain.ReferenceWithTextures(inImg, sw, sh, su, stex)
		if err != nil {
			return nil, err
		}
		outputs[i] = out
	}

	finalImg := outputs[len(outputs)-1]
	if finalImg.Rect.Dx() != width || finalImg.Rect.Dy() != height {
		return resampleNearestRGBA(finalImg, width, height), nil
	}
	return finalImg, nil
}

func (p *Pipeline) validateReferenceArgs(perEffect []core.Uniforms, textures []core.ImageSource) error {
	for i, e := range p.effects {
		if e.Reference == nil {
			return fmt.Errorf("postfx: %s has no Reference", e.label(i))
		}
	}
	if len(perEffect) > len(p.effects) {
		return fmt.Errorf("postfx: uniforms for %d effects, but the chain has %d", len(perEffect), len(p.effects))
	}
	if len(textures) > len(p.effects) {
		return fmt.Errorf("postfx: textures for %d effects, but the chain has %d", len(textures), len(p.effects))
	}
	for i, u := range perEffect {
		allowed := p.uniforms[i]
		for _, name := range slices.Sorted(maps.Keys(u)) {
			if !allowed[name] {
				return fmt.Errorf("postfx: %s has no uniform %s", p.effects[i].label(i), name)
			}
			if animated(u[name]) {
				return fmt.Errorf("postfx: %s: uniform %s follows an animated node, whose value only the platform knows", p.effects[i].label(i), name)
			}
		}
	}
	for i, src := range textures {
		if !isZeroImageSource(src) && !p.hasTex[i] {
			return fmt.Errorf("postfx: %s reads no texture", p.effects[i].label(i))
		}
	}
	return nil
}

// referenceMultiPass executes a multi-pass Chain on the CPU using intermediate *image.RGBA buffers.
func (c *Chain) referenceMultiPass(frame *image.RGBA, width, height int, perEffect []core.Uniforms, textures []core.ImageSource) (*image.RGBA, error) {
	cur := frame
	for _, st := range c.stages {
		sw, sh := stageDims(width, height, st.scale)
		su := sliceUniforms(perEffect, st.start, st.end)
		stex := sliceTextures(textures, st.start, st.end)
		out, err := st.chain.ReferenceWithTextures(cur, sw, sh, su, stex)
		if err != nil {
			return nil, err
		}
		cur = out
	}
	if cur.Rect.Dx() != width || cur.Rect.Dy() != height {
		return resampleNearestRGBA(cur, width, height), nil
	}
	return cur, nil
}

// resampleNearestRGBA maps src into a width by height image using pixel-center
// nearest sampling, matching the passthrough Fragment shader's image0At(pos/rectSize*image0Size).
func resampleNearestRGBA(src *image.RGBA, width, height int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, max(width, 0), max(height, 0)))
	if src == nil || width <= 0 || height <= 0 {
		return out
	}
	fw, fh := float64(src.Rect.Dx()), float64(src.Rect.Dy())
	if fw <= 0 || fh <= 0 {
		return out
	}
	sx, sy := fw/float64(width), fh/float64(height)
	srcPix, srcStride := src.Pix, src.Stride
	outPix, outStride := out.Pix, out.Stride
	for py := range height {
		fy := (float64(py) + 0.5) * sy
		if !(fy >= 0 && fy < fh) {
			continue
		}
		sRow := int(fy) * srcStride
		oRow := py * outStride
		for px := range width {
			fx := (float64(px) + 0.5) * sx
			if !(fx >= 0 && fx < fw) {
				continue
			}
			si := sRow + int(fx)*4
			oi := oRow + px*4
			outPix[oi+0] = srcPix[si+0]
			outPix[oi+1] = srcPix[si+1]
			outPix[oi+2] = srcPix[si+2]
			outPix[oi+3] = srcPix[si+3]
		}
	}
	return out
}
