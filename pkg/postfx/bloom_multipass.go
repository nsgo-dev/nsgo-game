package postfx

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	bloomDefaultMipLevels = 4
	bloomMaxMipLevels     = 6
	bloomMaxRadius        = 16.0
	bloomMaxIntensity     = 1000.0
)

// BloomConfig configures a multi-pass mip-chain 2D bloom pipeline:
// threshold extract -> downsampled blur mip pyramid -> upsample accumulation ->
// additive composite over the original scene.
type BloomConfig struct {
	// Threshold is the Rec. 709 luminance in [0, 1] above which pixels emit bloom.
	// NaN or negative values clamp to 0; values > 1 clamp to 1.
	Threshold float32
	// SoftKnee softens the luminance knee in [0, 1] (0 = hard threshold).
	SoftKnee float32
	// Intensity scales the accumulated bloom added over the original scene.
	// Values <= 0 or NaN disable bloom (exact identity); values > 1000 clamp to 1000.
	Intensity float32
	// Radius scales the downsample/upsample blur tap offset in pixels (<= 0 or NaN defaults to 1; clamped to [0.25, 16]).
	Radius float32
	// Scatter weights lower-mip contributions during pyramid upsampling in [0, 1] (<= 0 or NaN defaults to 0.65).
	Scatter float32
	// MipLevels is the number of downsampled mip levels in [1, 6] (<= 0 defaults to 4).
	MipLevels int
}

// DefaultBloomConfig returns a balanced multi-pass 2D bloom preset.
func DefaultBloomConfig() BloomConfig {
	return BloomConfig{
		Threshold: 0.7,
		SoftKnee:  0.15,
		Intensity: 1.0,
		Radius:    1.0,
		Scatter:   0.65,
		MipLevels: bloomDefaultMipLevels,
	}
}

func sanitizeBloomConfig(cfg BloomConfig) BloomConfig {
	if !(cfg.Threshold > 0) {
		cfg.Threshold = 0
	} else if cfg.Threshold > 1 {
		cfg.Threshold = 1
	}
	if !(cfg.SoftKnee > 0) {
		cfg.SoftKnee = 0
	} else if cfg.SoftKnee > 1 {
		cfg.SoftKnee = 1
	}
	if !(cfg.Intensity > 0) {
		cfg.Intensity = 0
	} else if cfg.Intensity > bloomMaxIntensity {
		cfg.Intensity = bloomMaxIntensity
	}
	if !(cfg.Radius > 0) || math.IsInf(float64(cfg.Radius), 0) {
		cfg.Radius = 1
	} else if cfg.Radius < 0.25 {
		cfg.Radius = 0.25
	} else if cfg.Radius > bloomMaxRadius {
		cfg.Radius = bloomMaxRadius
	}
	if !(cfg.Scatter > 0) || math.IsInf(float64(cfg.Scatter), 0) {
		cfg.Scatter = 0.65
	} else if cfg.Scatter > 1 {
		cfg.Scatter = 1
	}
	if cfg.MipLevels <= 0 {
		cfg.MipLevels = bloomDefaultMipLevels
	} else if cfg.MipLevels > bloomMaxMipLevels {
		cfg.MipLevels = bloomMaxMipLevels
	}
	return cfg
}

// bloomExtractSource extracts bright highlights above Threshold (with optional SoftKnee)
// using a symmetric 4-tap ±0.5 box pre-filter so half-resolution extraction lands on exact
// source pixel centers (avoiding integer-boundary rounding drift on 1-2px highlights).
const bloomExtractSource = `package main

var Threshold float
var SoftKnee float

func extractBright(c vec4, t float, knee float) vec4 {
	l := dot(c.rgb, vec3(0.2126, 0.7152, 0.0722))
	contrib := 0.0
	if knee > 0.0001 {
		soft := clamp(l-t+knee, 0.0, 2.0*knee)
		soft = (soft * soft) / (4.0*knee + 0.00001)
		contrib = max(soft, l-t) / max(l, 0.0001)
	} else {
		contrib = max(l-t, 0.0) / max(l, 0.0001)
	}
	contrib = clamp(contrib, 0.0, 1.0)
	return c * contrib
}

func Effect(pos vec2) vec4 {
	t := Threshold
	if !(t > 0.0) {
		t = 0.0
	}
	if t > 1.0 {
		t = 1.0
	}
	sk := SoftKnee
	if !(sk > 0.0) {
		sk = 0.0
	}
	if sk > 1.0 {
		sk = 1.0
	}
	knee := sk * t
	size := InputSize()
	if !(size.x > 0.0 && size.y > 0.0) {
		return vec4(0.0)
	}
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	sum := extractBright(Input(clamp(pos+vec2(-0.5, -0.5), lo, hi)), t, knee)
	sum += extractBright(Input(clamp(pos+vec2(0.5, -0.5), lo, hi)), t, knee)
	sum += extractBright(Input(clamp(pos+vec2(-0.5, 0.5), lo, hi)), t, knee)
	sum += extractBright(Input(clamp(pos+vec2(0.5, 0.5), lo, hi)), t, knee)
	out := sum * 0.25
	alpha := clamp(out.a, 0.0, 1.0)
	return vec4(clamp(out.rgb, vec3(0.0), vec3(alpha)), alpha)
}
`

// bloomUpsampleSource upsamples the lower mip (Input) with a 9-tap [1,2,1]x[1,2,1]/16
// tent filter and accumulates it into the sibling higher-res mip (Texture).
const bloomUpsampleSource = `package main

var Offset float
var Scatter float

func Effect(pos vec2) vec4 {
	size := InputSize()
	if !(size.x > 0.0 && size.y > 0.0) {
		return vec4(0.0)
	}
	off := Offset
	if !(off > 0.0) || !(off < 1e30) {
		off = 1.0
	}
	if off > 16.0 {
		off = 16.0
	}
	sc := Scatter
	if !(sc > 0.0) || !(sc < 1e30) {
		sc = 0.65
	}
	if sc > 1.0 {
		sc = 1.0
	}
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	sum := Input(clamp(pos, lo, hi)) * 4.0
	sum += Input(clamp(pos+vec2(-off, 0.0), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(off, 0.0), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(0.0, -off), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(0.0, off), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(-off, -off), lo, hi))
	sum += Input(clamp(pos+vec2(off, -off), lo, hi))
	sum += Input(clamp(pos+vec2(-off, off), lo, hi))
	sum += Input(clamp(pos+vec2(off, off), lo, hi))
	up := sum * 0.0625

	tsize := TextureSize()
	base := vec4(0.0)
	if tsize.x > 0.0 && tsize.y > 0.0 {
		tlo := vec2(0.5, 0.5)
		thi := max(tsize-vec2(0.5, 0.5), tlo)
		tp := clamp((pos/size)*tsize, tlo, thi)
		base = Texture(tp)
	}
	comb := base + up*sc
	alpha := clamp(comb.a, 0.0, 1.0)
	return vec4(clamp(comb.rgb, vec3(0.0), vec3(alpha)), alpha)
}
`

// bloomCompositeSource bilinearly samples the final blurred bloom texture (Texture)
// and additively composites it over the original scene (Input), keeping colors premultiplied.
const bloomCompositeSource = `package main

var Intensity float

func sampleTexBilinear(p vec2, tsize vec2) vec4 {
	tlo := vec2(0.5, 0.5)
	thi := max(tsize-vec2(0.5, 0.5), tlo)
	shifted := p - vec2(0.5, 0.5)
	p0 := floor(shifted)
	f := shifted - p0
	c00 := Texture(clamp(p0+vec2(0.5, 0.5), tlo, thi))
	c10 := Texture(clamp(p0+vec2(1.5, 0.5), tlo, thi))
	c01 := Texture(clamp(p0+vec2(0.5, 1.5), tlo, thi))
	c11 := Texture(clamp(p0+vec2(1.5, 1.5), tlo, thi))
	top := c00 + (c10-c00)*f.x
	bot := c01 + (c11-c01)*f.x
	return top + (bot-top)*f.y
}

func Effect(pos vec2) vec4 {
	c := Input(pos)
	intensity := Intensity
	if !(intensity > 0.0) {
		return c
	}
	if intensity > 1000.0 {
		intensity = 1000.0
	}
	size := InputSize()
	tsize := TextureSize()
	if !(size.x > 0.0 && size.y > 0.0) || !(tsize.x > 0.0 && tsize.y > 0.0) {
		return c
	}
	glow := sampleTexBilinear((pos/size)*tsize, tsize) * intensity
	alpha := clamp(c.a+glow.a, 0.0, 1.0)
	return vec4(min(c.rgb+glow.rgb, vec3(alpha)), alpha)
}
`

// BloomExtractEffect returns the bright-pass threshold extraction effect used as stage 0 of BloomPipeline.
func BloomExtractEffect() Effect {
	return Effect{
		Name:      "bloom-extract",
		Source:    bloomExtractSource,
		Reference: bloomExtractReference,
	}
}

// BloomUpsampleEffect returns the pyramid upsample-and-accumulate effect used in BloomPipeline.
func BloomUpsampleEffect() Effect {
	return Effect{
		Name:      "bloom-upsample",
		Source:    bloomUpsampleSource,
		Reference: bloomUpsampleReference,
	}
}

// BloomCompositeEffect returns the final additive bloom composite effect (Input = scene, Texture = bloom map).
func BloomCompositeEffect() Effect {
	return Effect{
		Name:      "bloom-composite",
		Source:    bloomCompositeSource,
		Reference: bloomCompositeReference,
	}
}

// BloomPipeline executes true multi-pass mip-chain 2D bloom:
// bright threshold extract -> downsampled blur mip pyramid -> upsample accumulation ->
// bilinear additive composite over the original scene.
//
// Unlike the single-pass star approximation in Bloom(), BloomPipeline produces smooth,
// wide isotropic glows with O(N) taps per pass and zero dark-region lift.
type BloomPipeline struct {
	pipeline *Pipeline
	config   BloomConfig
	uniforms []core.Uniforms
}

// NewBloomPipeline compiles a multi-pass mip-chain 2D bloom pipeline for cfg.
func NewBloomPipeline(cfg BloomConfig) (*BloomPipeline, error) {
	sc := sanitizeBloomConfig(cfg)
	levels := sc.MipLevels

	// Build stages:
	// 0: extract @ 0.5 (input: scene)
	// 1..levels-1: KawaseDown @ 0.5^(m+1) (input: m-1)
	// levels .. 2*levels-2: BloomUpsample @ 0.5^(m+1) for m = levels-2 down to 0
	//   (input: previous stage, aux: downsample stage m)
	// final: BloomComposite @ 1.0 (input: scene, aux: last bloom stage)
	specs := make([]stageSpec, 0, levels*2)
	specs = append(specs, stageSpec{
		effects:    []Effect{BloomExtractEffect()},
		scale:      0.5,
		inputStage: -1,
		auxStage:   -1,
	})
	for m := 1; m < levels; m++ {
		scale := float32(math.Pow(0.5, float64(m+1)))
		if scale < 1.0/64.0 {
			scale = 1.0 / 64.0
		}
		specs = append(specs, stageSpec{
			effects:    []Effect{KawaseDownEffect()},
			scale:      scale,
			inputStage: m - 1,
			auxStage:   -1,
		})
	}
	lastBloomStage := levels - 1
	for m := levels - 2; m >= 0; m-- {
		scale := float32(math.Pow(0.5, float64(m+1)))
		if scale < 1.0/64.0 {
			scale = 1.0 / 64.0
		}
		specs = append(specs, stageSpec{
			effects:    []Effect{BloomUpsampleEffect()},
			scale:      scale,
			inputStage: lastBloomStage,
			auxStage:   m,
		})
		lastBloomStage = len(specs) - 1
	}
	specs = append(specs, stageSpec{
		effects:    []Effect{BloomCompositeEffect()},
		scale:      1.0,
		inputStage: -1,
		auxStage:   lastBloomStage,
	})

	p, err := compileStagesPipeline(specs)
	if err != nil {
		return nil, err
	}
	bp := &BloomPipeline{
		pipeline: p,
		config:   sc,
	}
	bp.rebuildUniforms()
	return bp, nil
}

// MustNewBloomPipeline is NewBloomPipeline for configurations that are part of the program.
func MustNewBloomPipeline(cfg BloomConfig) *BloomPipeline {
	bp, err := NewBloomPipeline(cfg)
	if err != nil {
		panic(err)
	}
	return bp
}

func (b *BloomPipeline) rebuildUniforms() {
	sc := b.config
	levels := sc.MipLevels
	u := make([]core.Uniforms, 0, levels*2)
	u = append(u, core.Uniforms{"Threshold": sc.Threshold, "SoftKnee": sc.SoftKnee})
	for m := 1; m < levels; m++ {
		u = append(u, core.Uniforms{"Offset": sc.Radius})
	}
	for m := levels - 2; m >= 0; m-- {
		u = append(u, core.Uniforms{"Offset": sc.Radius, "Scatter": sc.Scatter})
	}
	u = append(u, core.Uniforms{"Intensity": sc.Intensity})
	b.uniforms = u
}

// Pipeline returns the underlying multi-pass Pipeline.
func (b *BloomPipeline) Pipeline() *Pipeline {
	if b == nil {
		return nil
	}
	return b.pipeline
}

// Config returns the active sanitized BloomConfig.
func (b *BloomPipeline) Config() BloomConfig {
	if b == nil {
		return BloomConfig{}
	}
	return b.config
}

// SetConfig updates runtime bloom parameters (Threshold, SoftKnee, Intensity, Radius, Scatter)
// without recompiling shaders. MipLevels remains fixed to the compiled pyramid depth.
func (b *BloomPipeline) SetConfig(cfg BloomConfig) {
	if b == nil {
		return
	}
	levels := b.config.MipLevels
	sc := sanitizeBloomConfig(cfg)
	sc.MipLevels = levels
	b.config = sc
	b.rebuildUniforms()
}

// Draw renders src through the multi-pass bloom pyramid into d within bounds.
// When Intensity is 0 (disabled), Draw draws src directly without scheduling
// intermediate mip passes.
func (b *BloomPipeline) Draw(d *core.Drawing, src core.ImageSource, bounds core.Bounds) {
	if b == nil || b.pipeline == nil || b.pipeline.disposed || d == nil || isZeroImageSource(src) {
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
	if !(b.config.Intensity > 0) {
		d.DrawImageIn(src, float32(bx), float32(by), float32(bw), float32(bh))
		return
	}
	b.pipeline.Draw(d, src, bounds, b.uniforms, nil)
}

// Reference executes the full multi-pass bloom pyramid on the CPU into a width by height
// RGBA picture, matching GPU Draw output.
func (b *BloomPipeline) Reference(frame *image.RGBA, width, height int) (*image.RGBA, error) {
	if b == nil || b.pipeline == nil || !(b.config.Intensity > 0) {
		return plain().Reference(frame, width, height, nil)
	}
	return b.pipeline.Reference(frame, width, height, b.uniforms)
}

// Dispose releases cached offscreen targets. Safe to call multiple times.
func (b *BloomPipeline) Dispose() {
	if b == nil || b.pipeline == nil {
		return
	}
	b.pipeline.Dispose()
}

// Disposed reports whether Dispose has been called.
func (b *BloomPipeline) Disposed() bool {
	return b == nil || b.pipeline.Disposed()
}

func extractBrightCPU(c [4]float64, t, knee float64) [4]float64 {
	l := 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	var contrib float64
	if knee > 0.0001 {
		soft := clampRange(l-t+knee, 0, 2*knee)
		soft = (soft * soft) / (4*knee + 0.00001)
		contrib = math.Max(soft, l-t) / math.Max(l, 0.0001)
	} else {
		contrib = math.Max(l-t, 0) / math.Max(l, 0.0001)
	}
	contrib = clamp01(contrib)
	return [4]float64{c[0] * contrib, c[1] * contrib, c[2] * contrib, c[3] * contrib}
}

func bloomExtractReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	t := clampRange(Float(u, "Threshold"), 0, 1)
	sk := clampRange(Float(u, "SoftKnee"), 0, 1)
	knee := sk * t
	w, h := in.Size()
	if !(w > 0 && h > 0) {
		return [4]float64{}
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	at := func(px, py float64) [4]float64 {
		return extractBrightCPU(in.At(clampRange(px, 0.5, maxX), clampRange(py, 0.5, maxY)), t, knee)
	}
	s1 := at(x-0.5, y-0.5)
	s2 := at(x+0.5, y-0.5)
	s3 := at(x-0.5, y+0.5)
	s4 := at(x+0.5, y+0.5)
	var out [4]float64
	for ch := range 4 {
		out[ch] = (s1[ch] + s2[ch] + s3[ch] + s4[ch]) * 0.25
	}
	alpha := clamp01(out[3])
	return [4]float64{
		clampRange(out[0], 0, alpha),
		clampRange(out[1], 0, alpha),
		clampRange(out[2], 0, alpha),
		alpha,
	}
}

func bloomUpsampleReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	w, h := in.Size()
	if !(w > 0 && h > 0) {
		return [4]float64{}
	}
	off := Float(u, "Offset")
	if !(off > 0) || !(off < 1e30) {
		off = 1
	}
	if off > bloomMaxRadius {
		off = bloomMaxRadius
	}
	sc := Float(u, "Scatter")
	if !(sc > 0) || !(sc < 1e30) {
		sc = 0.65
	}
	if sc > 1 {
		sc = 1
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	at := func(px, py float64) [4]float64 {
		return in.At(clampRange(px, 0.5, maxX), clampRange(py, 0.5, maxY))
	}
	c0 := at(x, y)
	a0 := at(x-off, y)
	a1 := at(x+off, y)
	a2 := at(x, y-off)
	a3 := at(x, y+off)
	d0 := at(x-off, y-off)
	d1 := at(x+off, y-off)
	d2 := at(x-off, y+off)
	d3 := at(x+off, y+off)
	var up [4]float64
	for ch := range 4 {
		up[ch] = (c0[ch]*4 + (a0[ch]+a1[ch]+a2[ch]+a3[ch])*2 + d0[ch] + d1[ch] + d2[ch] + d3[ch]) * 0.0625
	}

	tw, th := in.TextureSize()
	var base [4]float64
	if tw > 0 && th > 0 {
		tmaxX, tmaxY := math.Max(tw-0.5, 0.5), math.Max(th-0.5, 0.5)
		tx := clampRange((x/w)*tw, 0.5, tmaxX)
		ty := clampRange((y/h)*th, 0.5, tmaxY)
		base = in.TextureAt(tx, ty)
	}
	var comb [4]float64
	for ch := range 4 {
		comb[ch] = base[ch] + up[ch]*sc
	}
	alpha := clamp01(comb[3])
	return [4]float64{
		clampRange(comb[0], 0, alpha),
		clampRange(comb[1], 0, alpha),
		clampRange(comb[2], 0, alpha),
		alpha,
	}
}

func bloomCompositeReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	intensity := Float(u, "Intensity")
	if !(intensity > 0) {
		return c
	}
	if intensity > bloomMaxIntensity {
		intensity = bloomMaxIntensity
	}
	w, h := in.Size()
	tw, th := in.TextureSize()
	if !(w > 0 && h > 0) || !(tw > 0 && th > 0) {
		return c
	}
	tmaxX, tmaxY := math.Max(tw-0.5, 0.5), math.Max(th-0.5, 0.5)
	px := (x / w) * tw
	py := (y / h) * th
	sx, sy := px-0.5, py-0.5
	x0, y0 := math.Floor(sx), math.Floor(sy)
	fx, fy := sx-x0, sy-y0
	sample := func(qx, qy float64) [4]float64 {
		return in.TextureAt(clampRange(qx, 0.5, tmaxX), clampRange(qy, 0.5, tmaxY))
	}
	c00 := sample(x0+0.5, y0+0.5)
	c10 := sample(x0+1.5, y0+0.5)
	c01 := sample(x0+0.5, y0+1.5)
	c11 := sample(x0+1.5, y0+1.5)
	var glow [4]float64
	for ch := range 4 {
		top := c00[ch] + (c10[ch]-c00[ch])*fx
		bot := c01[ch] + (c11[ch]-c01[ch])*fx
		glow[ch] = (top + (bot-top)*fy) * intensity
	}
	alpha := clamp01(c[3] + glow[3])
	return [4]float64{
		math.Min(c[0]+glow[0], alpha),
		math.Min(c[1]+glow[1], alpha),
		math.Min(c[2]+glow[2], alpha),
		alpha,
	}
}
