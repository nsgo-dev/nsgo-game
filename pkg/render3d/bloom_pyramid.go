package render3d

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	postMaxBloomMipLevels        = 8
	postDefaultBloomMipLevels    = 5
	postDefaultBloomFilterRadius = float32(1.0)
	postMaxBloomFilterRadius     = float32(8.0)

	postBloomPyrPrefilterUniformSize = 32 // 2 * vec4<f32>
	postBloomPyrStepUniformSize      = 16 // 1 * vec4<f32>
	postBloomPyrRingDefaultCap       = 32
	postBloomMaxUnframedRetired      = 32
)

// BloomMode selects the blur algorithm used by [BloomPass].
type BloomMode uint8

const (
	// BloomModeGaussian runs a single-resolution (full or half-res) 9-tap
	// separable Gaussian blur repeated BlurPasses times (the zero-value default
	// for backward compatibility).
	BloomModeGaussian BloomMode = iota
	// BloomModePyramid runs a progressive mip-chain 13-tap downsample pyramid
	// (1/2 .. 1/32+) with optional Karis firefly suppression on mip 0 followed
	// by a 3x3 tent-filter additive upsample chain for wide, ring-free HDR glow.
	BloomModePyramid
)

// String returns the canonical lowercase name of m ("gaussian", "pyramid", or "unknown").
func (m BloomMode) String() string {
	switch m {
	case BloomModeGaussian:
		return "gaussian"
	case BloomModePyramid:
		return "pyramid"
	default:
		return "unknown"
	}
}

// DefaultPyramidBloomConfig returns balanced progressive mip-chain bloom defaults
// (5 mip levels, Karis firefly suppression enabled, tent FilterRadius 1.0).
func DefaultPyramidBloomConfig() BloomConfig {
	cfg := DefaultBloomConfig()
	cfg.Mode = BloomModePyramid
	cfg.MipLevels = postDefaultBloomMipLevels
	cfg.FilterRadius = postDefaultBloomFilterRadius
	cfg.KarisAverage = true
	return cfg
}

// 13-tap Jimenez (CoD:AW) prefilter + first downsample with soft-knee threshold,
// optional selective bloom mask, per-channel NaN/Inf scrubbing, and optional
// two-stage Karis luminance-weighted averaging (per-2x2-box Karis weighting
// followed by 5-group Karis combination, preserving uniform bright fields at 100%
// while strongly suppressing single-pixel HDR specular fireflies even when a
// firefly lands on the center mip texel shared by all four outer boxes).
const postBloomPyrPrefilterWGSL = postFullscreenVertexWGSL + `
struct BloomPyrPrefilterUniform {
	texel: vec4<f32>,  // x=1/srcW, y=1/srcH, z=karis_avg (0 or 1), w=use_mask (0 or 1)
	params: vec4<f32>, // x=threshold, y=soft_knee, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: BloomPyrPrefilterUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var mask_tex: texture_2d<f32>;
@group(0) @binding(3) var samp: sampler;

fn bloom_scrub(c: vec3<f32>) -> vec3<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	return vec3<f32>(r, g, b);
}

fn bloom_karis_weight(c: vec3<f32>) -> f32 {
	let luma = dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
	return 1.0 / (1.0 + max(luma, 0.0));
}

fn bloom_karis_box(t0: vec3<f32>, t1: vec3<f32>, t2: vec3<f32>, t3: vec3<f32>) -> vec3<f32> {
	let w0 = bloom_karis_weight(t0);
	let w1 = bloom_karis_weight(t1);
	let w2 = bloom_karis_weight(t2);
	let w3 = bloom_karis_weight(t3);
	let wsum = max(w0 + w1 + w2 + w3, 1e-5);
	return (t0 * w0 + t1 * w1 + t2 * w2 + t3 * w3) / wsum;
}

fn bloom_prefilter_tap(uv: vec2<f32>) -> vec3<f32> {
	let c = bloom_scrub(textureSampleLevel(src_tex, samp, uv, 0.0).rgb);
	let threshold = u.params.x;
	let soft_knee = u.params.y;
	let br = max(c.r, max(c.g, c.b));
	let knee = threshold * soft_knee;
	var contrib: f32 = 0.0;
	if (knee > 0.0001) {
		let soft = clamp(br - threshold + knee, 0.0, 2.0 * knee);
		let soft_c = (soft * soft) / (4.0 * knee);
		contrib = max(soft_c, br - threshold) / max(br, 0.0001);
	} else if (br > threshold) {
		contrib = (br - threshold) / max(br, 0.0001);
	}
	var bright = c * max(contrib, 0.0);
	if (u.texel.w > 0.5) {
		let m = bloom_scrub(textureSampleLevel(mask_tex, samp, uv, 0.0).rgb);
		let mw = clamp(max(m.r, max(m.g, m.b)), 0.0, 1.0);
		bright = bright * mw;
	}
	return bright;
}

@fragment
fn fs_bloom_pyr_prefilter(in: PostVertexOut) -> @location(0) vec4<f32> {
	let tx = u.texel.x;
	let ty = u.texel.y;
	let uv = in.uv;

	let a = bloom_prefilter_tap(uv + vec2<f32>(-2.0 * tx, -2.0 * ty));
	let b = bloom_prefilter_tap(uv + vec2<f32>( 0.0,      -2.0 * ty));
	let c = bloom_prefilter_tap(uv + vec2<f32>( 2.0 * tx, -2.0 * ty));

	let d = bloom_prefilter_tap(uv + vec2<f32>(-tx, -ty));
	let e = bloom_prefilter_tap(uv + vec2<f32>( tx, -ty));

	let f = bloom_prefilter_tap(uv + vec2<f32>(-2.0 * tx, 0.0));
	let g = bloom_prefilter_tap(uv);
	let h = bloom_prefilter_tap(uv + vec2<f32>( 2.0 * tx, 0.0));

	let i = bloom_prefilter_tap(uv + vec2<f32>(-tx, ty));
	let j = bloom_prefilter_tap(uv + vec2<f32>( tx, ty));

	let k = bloom_prefilter_tap(uv + vec2<f32>(-2.0 * tx, 2.0 * ty));
	let l = bloom_prefilter_tap(uv + vec2<f32>( 0.0,      2.0 * ty));
	let m = bloom_prefilter_tap(uv + vec2<f32>( 2.0 * tx, 2.0 * ty));

	var out_rgb: vec3<f32>;
	if (u.texel.z > 0.5) {
		let g0 = bloom_karis_box(d, e, i, j);
		let g1 = bloom_karis_box(a, b, f, g);
		let g2 = bloom_karis_box(b, c, g, h);
		let g3 = bloom_karis_box(f, g, k, l);
		let g4 = bloom_karis_box(g, h, l, m);
		let w0 = bloom_karis_weight(g0) * 0.5;
		let w1 = bloom_karis_weight(g1) * 0.125;
		let w2 = bloom_karis_weight(g2) * 0.125;
		let w3 = bloom_karis_weight(g3) * 0.125;
		let w4 = bloom_karis_weight(g4) * 0.125;
		let wsum = max(w0 + w1 + w2 + w3 + w4, 1e-5);
		out_rgb = (g0 * w0 + g1 * w1 + g2 * w2 + g3 * w3 + g4 * w4) / wsum;
	} else {
		let g0 = (d + e + i + j) * 0.25;
		let g1 = (a + b + f + g) * 0.25;
		let g2 = (b + c + g + h) * 0.25;
		let g3 = (f + g + k + l) * 0.25;
		let g4 = (g + h + l + m) * 0.25;
		out_rgb = g0 * 0.5 + (g1 + g2 + g3 + g4) * 0.125;
	}
	return vec4<f32>(bloom_scrub(out_rgb), 1.0);
}
`

// 13-tap Jimenez energy-preserving downsample for mip levels 1..N-1.
const postBloomPyrDownWGSL = postFullscreenVertexWGSL + `
struct BloomPyrStepUniform {
	params: vec4<f32>, // x=1/srcW, y=1/srcH, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: BloomPyrStepUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var samp: sampler;

fn down_scrub(c: vec3<f32>) -> vec3<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	return vec3<f32>(r, g, b);
}

@fragment
fn fs_bloom_pyr_down(in: PostVertexOut) -> @location(0) vec4<f32> {
	let tx = u.params.x;
	let ty = u.params.y;
	let uv = in.uv;

	let a = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>(-2.0 * tx, -2.0 * ty), 0.0).rgb);
	let b = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( 0.0,      -2.0 * ty), 0.0).rgb);
	let c = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( 2.0 * tx, -2.0 * ty), 0.0).rgb);

	let d = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>(-tx, -ty), 0.0).rgb);
	let e = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( tx, -ty), 0.0).rgb);

	let f = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>(-2.0 * tx, 0.0), 0.0).rgb);
	let g = down_scrub(textureSampleLevel(src_tex, samp, uv, 0.0).rgb);
	let h = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( 2.0 * tx, 0.0), 0.0).rgb);

	let i = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>(-tx, ty), 0.0).rgb);
	let j = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( tx, ty), 0.0).rgb);

	let k = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>(-2.0 * tx, 2.0 * ty), 0.0).rgb);
	let l = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( 0.0,      2.0 * ty), 0.0).rgb);
	let m = down_scrub(textureSampleLevel(src_tex, samp, uv + vec2<f32>( 2.0 * tx, 2.0 * ty), 0.0).rgb);

	let g0 = (d + e + i + j) * 0.25;
	let g1 = (a + b + f + g) * 0.25;
	let g2 = (b + c + g + h) * 0.25;
	let g3 = (f + g + k + l) * 0.25;
	let g4 = (g + h + l + m) * 0.25;

	let out_rgb = g0 * 0.5 + (g1 + g2 + g3 + g4) * 0.125;
	return vec4<f32>(down_scrub(out_rgb), 1.0);
}
`

// 3x3 tent-filter upsample accumulating the coarser mip onto the finer mip in
// shader code (avoiding hardware float blending for WebGL 2 / GLES 3.0 portability).
const postBloomPyrUpWGSL = postFullscreenVertexWGSL + `
struct BloomPyrStepUniform {
	params: vec4<f32>, // x=filterRadius/lowW, y=filterRadius/lowH, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: BloomPyrStepUniform;
@group(0) @binding(1) var high_tex: texture_2d<f32>;
@group(0) @binding(2) var low_tex: texture_2d<f32>;
@group(0) @binding(3) var samp: sampler;

fn up_scrub(c: vec3<f32>) -> vec3<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	return vec3<f32>(r, g, b);
}

@fragment
fn fs_bloom_pyr_up(in: PostVertexOut) -> @location(0) vec4<f32> {
	let dx = u.params.x;
	let dy = u.params.y;
	let uv = in.uv;

	let a = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>(-dx, -dy), 0.0).rgb);
	let b = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>(0.0, -dy), 0.0).rgb);
	let c = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>( dx, -dy), 0.0).rgb);

	let d = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>(-dx, 0.0), 0.0).rgb);
	let e = up_scrub(textureSampleLevel(low_tex, samp, uv, 0.0).rgb);
	let f = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>( dx, 0.0), 0.0).rgb);

	let g = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>(-dx,  dy), 0.0).rgb);
	let h = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>(0.0,  dy), 0.0).rgb);
	let i = up_scrub(textureSampleLevel(low_tex, samp, uv + vec2<f32>( dx,  dy), 0.0).rgb);

	let tent = (a + c + g + i) * (1.0 / 16.0) +
		(b + d + f + h) * (2.0 / 16.0) +
		e * (4.0 / 16.0);

	let high = up_scrub(textureSampleLevel(high_tex, samp, uv, 0.0).rgb);
	return vec4<f32>(up_scrub(high + tent), 1.0);
}
`

type bloomPyrRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	rt    *gpu.RenderTarget
	bg    *gpu.BindGroup
	ids   []uint64
}

type bloomPyrRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
	align   uint64
	cap     int
	cursor  int
}

type bloomPyrState struct {
	prefilterLayout *gpu.BindGroupLayout // dynamic uniform + 2 tex + samp
	downLayout      *gpu.BindGroupLayout // dynamic uniform + 1 tex + samp
	upLayout        *gpu.BindGroupLayout // dynamic uniform + 2 tex + samp
	prefilterPipe   *gpu.Pipeline
	downPipe        *gpu.Pipeline
	upPipe          *gpu.Pipeline
	compPipe        *gpu.Pipeline
	compOutPipe     *gpu.Pipeline
	pipeScope       *core.Scope
	pipeTrack       trackedResourceSet

	ring         bloomPyrRing
	frameStarted bool

	mipScope *core.Scope
	downRT   []*gpu.RenderTarget
	upRT     []*gpu.RenderTarget // len = max(0, len(downRT)-1); upRT[i] matches downRT[i]
	downW    []uint32
	downH    []uint32
	downBGs  []*gpu.BindGroup // len = max(0, len(downRT)-1); downBGs[i] reads downRT[i] -> downRT[i+1]
	upBGs    []*gpu.BindGroup // len = max(0, len(downRT)-1); upBGs[i] reads downRT[i] + coarser -> upRT[i]
	mipTrack trackedResourceSet

	cachedPrefSrc    *gpu.Texture
	cachedPrefSrcEp  uint32
	cachedPrefMask   *gpu.Texture
	cachedPrefMaskEp uint32
	cachedPrefBuf    *gpu.Buffer
	cachedPrefBufEp  uint32
	cachedPrefBG     *gpu.BindGroup
	cachedPrefSc     *core.Scope

	cachedCompSrc    *gpu.Texture
	cachedCompSrcEp  uint32
	cachedCompGlow   *gpu.Texture
	cachedCompGlowEp uint32
	cachedCompBuf    *gpu.Buffer
	cachedCompBufEp  uint32
	cachedCompBG     *gpu.BindGroup
	cachedCompSc     *core.Scope

	retired []bloomPyrRetired
}

func bloomComputeMipDims(width, height uint32, requested int) ([]uint32, []uint32) {
	if requested <= 0 {
		requested = postDefaultBloomMipLevels
	}
	if requested > postMaxBloomMipLevels {
		requested = postMaxBloomMipLevels
	}
	ws := make([]uint32, 0, requested)
	hs := make([]uint32, 0, requested)
	mw := max(uint32(1), width/2)
	mh := max(uint32(1), height/2)
	for lvl := range requested {
		ws = append(ws, mw)
		hs = append(hs, mh)
		if lvl+1 < requested && mw == 1 && mh == 1 {
			break
		}
		mw = max(uint32(1), mw/2)
		mh = max(uint32(1), mh/2)
	}
	return ws, hs
}

func bloomValidateMaskTexture(tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid bloom mask texture", ErrInvalidPostProcess)
	}
	d := tex.Desc()
	if d.Dimension != gpu.Dim2D && d.Dimension != 0 {
		return fmt.Errorf("%w: bloom mask texture must be 2D", ErrInvalidPostProcess)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: bloom mask texture must be single-sampled (got %d)", ErrInvalidPostProcess, d.SampleCount)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: bloom mask texture missing TextureSampled usage", ErrInvalidPostProcess)
	}
	if d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: bloom mask texture must be a color format (got %s)", ErrInvalidPostProcess, d.Format)
	}
	if d.Width == 0 || d.Height == 0 {
		return fmt.Errorf("%w: bloom mask texture has zero dimensions", ErrInvalidPostProcess)
	}
	return nil
}

func (p *BloomPass) retirePyr(r bloomPyrRetired) {
	if r.buf == nil && r.rt == nil && r.bg == nil && r.scope == nil && len(r.ids) == 0 {
		return
	}
	p.pyr.retired = append(p.pyr.retired, r)
	if !p.pyr.frameStarted && len(p.pyr.retired) > postBloomMaxUnframedRetired {
		drain := len(p.pyr.retired) / 2
		for i := range drain {
			_ = closeBloomPyrRetired(&p.pyr.retired[i])
			p.pyr.retired[i] = bloomPyrRetired{}
		}
		rem := copy(p.pyr.retired, p.pyr.retired[drain:])
		for i := rem; i < len(p.pyr.retired); i++ {
			p.pyr.retired[i] = bloomPyrRetired{}
		}
		p.pyr.retired = p.pyr.retired[:rem]
	}
}

func closeBloomPyrRetired(r *bloomPyrRetired) error {
	var err error
	for _, id := range r.ids {
		untrackGPUResource(id)
	}
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	return err
}

func (p *BloomPass) drainPyrRetired() error {
	var err error
	for i := range p.pyr.retired {
		err = errors.Join(err, closeBloomPyrRetired(&p.pyr.retired[i]))
		p.pyr.retired[i] = bloomPyrRetired{}
	}
	p.pyr.retired = p.pyr.retired[:0]
	return err
}

func (p *BloomPass) ensurePyrPipelines(dev *gpu.Device) error {
	if p.pyr.prefilterPipe.Valid() && p.pyr.downPipe.Valid() && p.pyr.upPipe.Valid() &&
		p.pyr.compPipe.Valid() && (p.pyr.compOutPipe == nil || p.pyr.compOutPipe.Valid()) &&
		p.pyr.prefilterLayout.Valid() && p.pyr.downLayout.Valid() && p.pyr.upLayout.Valid() {
		return nil
	}
	prefMod, err := compileCachedWGSL(postBloomPyrPrefilterWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile bloom pyramid prefilter shader: %w", err)
	}
	downMod, err := compileCachedWGSL(postBloomPyrDownWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile bloom pyramid downsample shader: %w", err)
	}
	upMod, err := compileCachedWGSL(postBloomPyrUpWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile bloom pyramid upsample shader: %w", err)
	}
	compShaders, err := getPostBloomShaders()
	if err != nil {
		return err
	}

	nextScope := ownedChildScope(p.baseScope)
	var (
		prefLayout  *gpu.BindGroupLayout
		downLayout  *gpu.BindGroupLayout
		upLayout    *gpu.BindGroupLayout
		prefPipe    *gpu.Pipeline
		downPipe    *gpu.Pipeline
		upPipe      *gpu.Pipeline
		compPipe    *gpu.Pipeline
		compOutPipe *gpu.Pipeline
	)
	runInScope(nextScope, func() {
		prefLayout, err = dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
			Label: p.label + ".pyr.pref.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		downLayout, err = dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
			Label: p.label + ".pyr.down.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		upLayout, err = dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
			Label: p.label + ".pyr.up.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		prefPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".pyr.pref.pipe", prefMod, "fs_bloom_pyr_prefilter", prefLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		downPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".pyr.down.pipe", downMod, "fs_bloom_pyr_down", downLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		upPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".pyr.up.pipe", upMod, "fs_bloom_pyr_up", upLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		compPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".pyr.comp.pipe", compShaders.bloomComposite, "fs_bloom_composite", upLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		if p.outputFormat != p.colorFormat {
			compOutPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".pyr.comp.out", compShaders.bloomComposite, "fs_bloom_composite", upLayout, p.outputFormat, p.retained)
		}
	})
	if err != nil {
		_ = postCloseAll(compOutPipe, compPipe, upPipe, downPipe, prefPipe, upLayout, downLayout, prefLayout)
		disposeScope(nextScope)
		return err
	}

	p.pyr.pipeTrack.release()
	_ = postCloseAll(p.pyr.compOutPipe, p.pyr.compPipe, p.pyr.prefilterPipe, p.pyr.downPipe, p.pyr.upPipe, p.pyr.prefilterLayout, p.pyr.downLayout, p.pyr.upLayout)
	disposeScope(p.pyr.pipeScope)

	p.pyr.pipeScope = nextScope
	p.pyr.prefilterLayout = prefLayout
	p.pyr.downLayout = downLayout
	p.pyr.upLayout = upLayout
	p.pyr.prefilterPipe = prefPipe
	p.pyr.downPipe = downPipe
	p.pyr.upPipe = upPipe
	p.pyr.compPipe = compPipe
	p.pyr.compOutPipe = compOutPipe
	runInScope(nextScope, func() {
		p.pyr.pipeTrack.addPipeline(nextScope, p.label+".pyr.pref.pipe", "post_process")
		p.pyr.pipeTrack.addPipeline(nextScope, p.label+".pyr.down.pipe", "post_process")
		p.pyr.pipeTrack.addPipeline(nextScope, p.label+".pyr.up.pipe", "post_process")
		p.pyr.pipeTrack.addPipeline(nextScope, p.label+".pyr.comp.pipe", "post_process")
		if compOutPipe != nil {
			p.pyr.pipeTrack.addPipeline(nextScope, p.label+".pyr.comp.out", "post_process")
		}
	})
	if p.pyr.cachedPrefBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedPrefBG, scope: p.pyr.cachedPrefSc})
		p.pyr.cachedPrefBG = nil
		p.pyr.cachedPrefSc = nil
		p.pyr.cachedPrefSrc = nil
		p.pyr.cachedPrefMask = nil
		p.pyr.cachedPrefBuf = nil
	}
	if p.pyr.cachedCompBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedCompBG, scope: p.pyr.cachedCompSc})
		p.pyr.cachedCompBG = nil
		p.pyr.cachedCompSc = nil
		p.pyr.cachedCompSrc = nil
		p.pyr.cachedCompGlow = nil
		p.pyr.cachedCompBuf = nil
	}
	for i := range p.pyr.downBGs {
		if p.pyr.downBGs[i] != nil {
			p.retirePyr(bloomPyrRetired{bg: p.pyr.downBGs[i]})
			p.pyr.downBGs[i] = nil
		}
	}
	for i := range p.pyr.upBGs {
		if p.pyr.upBGs[i] != nil {
			p.retirePyr(bloomPyrRetired{bg: p.pyr.upBGs[i]})
			p.pyr.upBGs[i] = nil
		}
	}
	p.pyr.downBGs = nil
	p.pyr.upBGs = nil
	return nil
}

func (p *BloomPass) ensurePyrRing(dev *gpu.Device) error {
	if p.pyr.ring.buf != nil && p.pyr.ring.buf.Valid() {
		return nil
	}
	// Cleanly release any previous invalid ring buffer/tracking before replacing.
	if p.pyr.ring.trackID != 0 {
		untrackGPUResource(p.pyr.ring.trackID)
		p.pyr.ring.trackID = 0
	}
	if p.pyr.ring.buf != nil || p.pyr.ring.scope != nil {
		p.retirePyr(bloomPyrRetired{buf: p.pyr.ring.buf, scope: p.pyr.ring.scope})
		p.pyr.ring.buf = nil
		p.pyr.ring.scope = nil
	}
	if p.pyr.cachedPrefBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedPrefBG, scope: p.pyr.cachedPrefSc})
		p.pyr.cachedPrefBG = nil
		p.pyr.cachedPrefSc = nil
		p.pyr.cachedPrefSrc = nil
		p.pyr.cachedPrefMask = nil
		p.pyr.cachedPrefBuf = nil
	}
	if p.pyr.cachedCompBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedCompBG, scope: p.pyr.cachedCompSc})
		p.pyr.cachedCompBG = nil
		p.pyr.cachedCompSc = nil
		p.pyr.cachedCompSrc = nil
		p.pyr.cachedCompGlow = nil
		p.pyr.cachedCompBuf = nil
	}
	for i := range p.pyr.downBGs {
		if p.pyr.downBGs[i] != nil {
			p.retirePyr(bloomPyrRetired{bg: p.pyr.downBGs[i]})
			p.pyr.downBGs[i] = nil
		}
	}
	for i := range p.pyr.upBGs {
		if p.pyr.upBGs[i] != nil {
			p.retirePyr(bloomPyrRetired{bg: p.pyr.upBGs[i]})
			p.pyr.upBGs[i] = nil
		}
	}
	p.pyr.downBGs = nil
	p.pyr.upBGs = nil

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	capSlots := postBloomPyrRingDefaultCap
	total := uint64(capSlots) * align
	sc := ownedChildScope(p.baseScope)
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(sc, func() {
		buf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".pyr.ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	var trackID uint64
	runInScope(p.baseScope, func() {
		trackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".pyr.ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: "post_process",
		})
	})
	p.pyr.ring = bloomPyrRing{
		scope:   sc,
		buf:     buf,
		trackID: trackID,
		align:   align,
		cap:     capSlots,
		cursor:  0,
	}
	return nil
}

func (p *BloomPass) allocPyrSlot(dev *gpu.Device) (*gpu.Buffer, uint32, error) {
	if err := p.ensurePyrRing(dev); err != nil {
		return nil, 0, err
	}
	r := &p.pyr.ring
	if r.cursor >= r.cap {
		if !p.pyr.frameStarted && r.cap >= 256 {
			r.cursor = 0
		} else {
			newCap := r.cap * 2
			if newCap < postBloomPyrRingDefaultCap {
				newCap = postBloomPyrRingDefaultCap
			}
			newBytes := uint64(newCap) * r.align
			nextSc := ownedChildScope(p.baseScope)
			var (
				nextBuf *gpu.Buffer
				err     error
			)
			runInScope(nextSc, func() {
				nextBuf, err = dev.CreateBuffer(nextSc, gpu.BufferDesc{
					Label:    p.label + ".pyr.ring",
					Size:     newBytes,
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Retained: p.retained,
				})
			})
			if err != nil {
				disposeScope(nextSc)
				return nil, 0, err
			}
			// Defer-retire the previous ring buffer and its dependent bind groups so
			// earlier passes already encoded in this command buffer stay valid.
			p.retirePyr(bloomPyrRetired{buf: r.buf, scope: r.scope})
			if p.pyr.cachedPrefBG != nil {
				p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedPrefBG, scope: p.pyr.cachedPrefSc})
				p.pyr.cachedPrefBG = nil
				p.pyr.cachedPrefSc = nil
				p.pyr.cachedPrefSrc = nil
				p.pyr.cachedPrefMask = nil
				p.pyr.cachedPrefBuf = nil
			}
			if p.pyr.cachedCompBG != nil {
				p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedCompBG, scope: p.pyr.cachedCompSc})
				p.pyr.cachedCompBG = nil
				p.pyr.cachedCompSc = nil
				p.pyr.cachedCompSrc = nil
				p.pyr.cachedCompGlow = nil
				p.pyr.cachedCompBuf = nil
			}
			for i := range p.pyr.downBGs {
				if p.pyr.downBGs[i] != nil {
					p.retirePyr(bloomPyrRetired{bg: p.pyr.downBGs[i]})
					p.pyr.downBGs[i] = nil
				}
			}
			for i := range p.pyr.upBGs {
				if p.pyr.upBGs[i] != nil {
					p.retirePyr(bloomPyrRetired{bg: p.pyr.upBGs[i]})
					p.pyr.upBGs[i] = nil
				}
			}
			r.scope = nextSc
			r.buf = nextBuf
			r.cap = newCap
			r.cursor = 0
			updateGPUResource(r.trackID, GPUResource{
				Label: p.label + ".pyr.ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: "post_process",
			})
			if err := p.rebuildPyrLevelBindGroups(dev); err != nil {
				return nil, 0, err
			}
		}
	}
	off := uint32(uint64(r.cursor) * r.align)
	r.cursor++
	return r.buf, off, nil
}

func (p *BloomPass) rebuildPyrLevelBindGroups(dev *gpu.Device) error {
	levels := len(p.pyr.downRT)
	if levels <= 1 {
		return nil
	}
	downBGs := make([]*gpu.BindGroup, levels-1)
	upBGs := make([]*gpu.BindGroup, levels-1)
	var err error
	runInScope(p.pyr.mipScope, func() {
		for i := range levels - 1 {
			downBGs[i], err = dev.CreateBindGroupDesc(p.pyr.mipScope, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.pyr.down.bg.%d", p.label, i),
				Layout: p.pyr.downLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: p.pyr.ring.buf, Size: postBloomPyrStepUniformSize},
					{Binding: 1, Texture: p.pyr.downRT[i].Color},
					{Binding: 2, Sampler: p.linearSamp},
				},
			})
			if err != nil {
				return
			}
		}
		for i := levels - 2; i >= 0; i-- {
			lowTex := p.pyr.downRT[i+1].Color
			if i+1 < levels-1 {
				lowTex = p.pyr.upRT[i+1].Color
			}
			upBGs[i], err = dev.CreateBindGroupDesc(p.pyr.mipScope, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.pyr.up.bg.%d", p.label, i),
				Layout: p.pyr.upLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: p.pyr.ring.buf, Size: postBloomPyrStepUniformSize},
					{Binding: 1, Texture: p.pyr.downRT[i].Color},
					{Binding: 2, Texture: lowTex},
					{Binding: 3, Sampler: p.linearSamp},
				},
			})
			if err != nil {
				return
			}
		}
	})
	if err != nil {
		for _, bg := range downBGs {
			if bg != nil {
				_ = bg.Close()
			}
		}
		for _, bg := range upBGs {
			if bg != nil {
				_ = bg.Close()
			}
		}
		return err
	}
	for _, bg := range p.pyr.downBGs {
		if bg != nil {
			p.retirePyr(bloomPyrRetired{bg: bg})
		}
	}
	for _, bg := range p.pyr.upBGs {
		if bg != nil {
			p.retirePyr(bloomPyrRetired{bg: bg})
		}
	}
	p.pyr.downBGs = downBGs
	p.pyr.upBGs = upBGs
	return nil
}

func (p *BloomPass) ensurePyrMips(dev *gpu.Device, deferOld bool) error {
	if err := p.ensurePyrPipelines(dev); err != nil {
		return err
	}
	if err := p.ensurePyrRing(dev); err != nil {
		return err
	}
	wantW, wantH := bloomComputeMipDims(p.width, p.height, p.cfg.MipLevels)
	matches := len(p.pyr.downRT) == len(wantW)
	for i := range wantW {
		if !matches {
			break
		}
		if p.pyr.downW[i] != wantW[i] || p.pyr.downH[i] != wantH[i] || !p.pyr.downRT[i].Valid() {
			matches = false
			break
		}
		if i < len(wantW)-1 && (i >= len(p.pyr.upRT) || !p.pyr.upRT[i].Valid()) {
			matches = false
			break
		}
	}
	if matches {
		if len(wantW) > 1 {
			bgsValid := len(p.pyr.downBGs) == len(wantW)-1 && len(p.pyr.upBGs) == len(wantW)-1
			for i := range p.pyr.downBGs {
				if !bgsValid {
					break
				}
				if !p.pyr.downBGs[i].Valid() || !p.pyr.upBGs[i].Valid() {
					bgsValid = false
				}
			}
			if !bgsValid {
				return p.rebuildPyrLevelBindGroups(dev)
			}
		}
		return nil
	}

	levels := len(wantW)
	nextScope := ownedChildScope(p.baseScope)
	downRT := make([]*gpu.RenderTarget, levels)
	upRT := make([]*gpu.RenderTarget, max(0, levels-1))
	var (
		nextTrack trackedResourceSet
		err       error
	)
	runInScope(nextScope, func() {
		for i := range levels {
			downRT[i], err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
				Label:       fmt.Sprintf("%s.pyr.down.%d", p.label, i),
				Width:       wantW[i],
				Height:      wantH[i],
				ColorFormat: p.colorFormat,
				Retained:    p.retained,
			})
			if err != nil {
				return
			}
			nextTrack.addRenderTarget(nextScope, fmt.Sprintf("%s.pyr.down.%d", p.label, i), "post_target", wantW[i], wantH[i], p.colorFormat, gpu.FormatUndefined, 1)
			if i < levels-1 {
				upRT[i], err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
					Label:       fmt.Sprintf("%s.pyr.up.%d", p.label, i),
					Width:       wantW[i],
					Height:      wantH[i],
					ColorFormat: p.colorFormat,
					Retained:    p.retained,
				})
				if err != nil {
					return
				}
				nextTrack.addRenderTarget(nextScope, fmt.Sprintf("%s.pyr.up.%d", p.label, i), "post_target", wantW[i], wantH[i], p.colorFormat, gpu.FormatUndefined, 1)
			}
		}
	})
	if err != nil {
		nextTrack.release()
		for _, rt := range downRT {
			if rt != nil {
				_ = rt.Close()
			}
		}
		for _, rt := range upRT {
			if rt != nil {
				_ = rt.Close()
			}
		}
		disposeScope(nextScope)
		return err
	}

	// Build level bind groups inside nextScope before swapping so allocation is transactional.
	var (
		downBGs []*gpu.BindGroup
		upBGs   []*gpu.BindGroup
	)
	if levels > 1 {
		downBGs = make([]*gpu.BindGroup, levels-1)
		upBGs = make([]*gpu.BindGroup, levels-1)
		runInScope(nextScope, func() {
			for i := range levels - 1 {
				downBGs[i], err = dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
					Label:  fmt.Sprintf("%s.pyr.down.bg.%d", p.label, i),
					Layout: p.pyr.downLayout,
					Entries: []gpu.BindGroupEntry{
						{Binding: 0, Buffer: p.pyr.ring.buf, Size: postBloomPyrStepUniformSize},
						{Binding: 1, Texture: downRT[i].Color},
						{Binding: 2, Sampler: p.linearSamp},
					},
				})
				if err != nil {
					return
				}
			}
			for i := levels - 2; i >= 0; i-- {
				lowTex := downRT[i+1].Color
				if i+1 < levels-1 {
					lowTex = upRT[i+1].Color
				}
				upBGs[i], err = dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
					Label:  fmt.Sprintf("%s.pyr.up.bg.%d", p.label, i),
					Layout: p.pyr.upLayout,
					Entries: []gpu.BindGroupEntry{
						{Binding: 0, Buffer: p.pyr.ring.buf, Size: postBloomPyrStepUniformSize},
						{Binding: 1, Texture: downRT[i].Color},
						{Binding: 2, Texture: lowTex},
						{Binding: 3, Sampler: p.linearSamp},
					},
				})
				if err != nil {
					return
				}
			}
		})
		if err != nil {
			nextTrack.release()
			for _, bg := range downBGs {
				if bg != nil {
					_ = bg.Close()
				}
			}
			for _, bg := range upBGs {
				if bg != nil {
					_ = bg.Close()
				}
			}
			for _, rt := range downRT {
				if rt != nil {
					_ = rt.Close()
				}
			}
			for _, rt := range upRT {
				if rt != nil {
					_ = rt.Close()
				}
			}
			disposeScope(nextScope)
			return err
		}
	}

	// Swap in new pyramid targets; retire or release previous targets safely.
	if p.pyr.mipScope != nil || len(p.pyr.downRT) > 0 {
		if deferOld {
			for _, bg := range p.pyr.downBGs {
				if bg != nil {
					p.retirePyr(bloomPyrRetired{bg: bg})
				}
			}
			for _, bg := range p.pyr.upBGs {
				if bg != nil {
					p.retirePyr(bloomPyrRetired{bg: bg})
				}
			}
			for _, rt := range p.pyr.downRT {
				if rt != nil {
					p.retirePyr(bloomPyrRetired{rt: rt})
				}
			}
			for _, rt := range p.pyr.upRT {
				if rt != nil {
					p.retirePyr(bloomPyrRetired{rt: rt})
				}
			}
			if p.pyr.mipScope != nil {
				p.retirePyr(bloomPyrRetired{scope: p.pyr.mipScope})
			}
			p.pyr.mipTrack.release()
		} else {
			p.pyr.mipTrack.release()
			for _, bg := range p.pyr.downBGs {
				if bg != nil {
					_ = bg.Close()
				}
			}
			for _, bg := range p.pyr.upBGs {
				if bg != nil {
					_ = bg.Close()
				}
			}
			for _, rt := range p.pyr.downRT {
				if rt != nil {
					_ = rt.Close()
				}
			}
			for _, rt := range p.pyr.upRT {
				if rt != nil {
					_ = rt.Close()
				}
			}
			disposeScope(p.pyr.mipScope)
		}
	}

	p.pyr.mipScope = nextScope
	p.pyr.downRT = downRT
	p.pyr.upRT = upRT
	p.pyr.downW = wantW
	p.pyr.downH = wantH
	p.pyr.downBGs = downBGs
	p.pyr.upBGs = upBGs
	p.pyr.mipTrack = nextTrack
	// Invalidate pyramid composite bind group because the final bloom texture handle changed.
	if p.pyr.cachedCompBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedCompBG, scope: p.pyr.cachedCompSc})
		p.pyr.cachedCompBG = nil
		p.pyr.cachedCompSc = nil
		p.pyr.cachedCompSrc = nil
		p.pyr.cachedCompGlow = nil
		p.pyr.cachedCompBuf = nil
	}
	return nil
}

func (p *BloomPass) pyrPrefilterBindGroup(dev *gpu.Device, src, mask *gpu.Texture, ringBuf *gpu.Buffer) (*gpu.BindGroup, error) {
	if mask == nil {
		mask = p.whiteMaskTex
	}
	srcEp := src.Epoch()
	maskEp := mask.Epoch()
	bufEp := ringBuf.Epoch()
	if p.pyr.cachedPrefSrc == src && p.pyr.cachedPrefSrcEp == srcEp &&
		p.pyr.cachedPrefMask == mask && p.pyr.cachedPrefMaskEp == maskEp &&
		p.pyr.cachedPrefBuf == ringBuf && p.pyr.cachedPrefBufEp == bufEp &&
		p.pyr.cachedPrefBG.Valid() {
		return p.pyr.cachedPrefBG, nil
	}
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".pyr.pref.bg",
			Layout: p.pyr.prefilterLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: ringBuf, Size: postBloomPyrPrefilterUniformSize},
				{Binding: 1, Texture: src},
				{Binding: 2, Texture: mask},
				{Binding: 3, Sampler: p.linearSamp},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if p.pyr.cachedPrefBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedPrefBG, scope: p.pyr.cachedPrefSc})
	}
	p.pyr.cachedPrefSrc = src
	p.pyr.cachedPrefSrcEp = srcEp
	p.pyr.cachedPrefMask = mask
	p.pyr.cachedPrefMaskEp = maskEp
	p.pyr.cachedPrefBuf = ringBuf
	p.pyr.cachedPrefBufEp = bufEp
	p.pyr.cachedPrefBG = bg
	p.pyr.cachedPrefSc = sc
	return bg, nil
}

func (p *BloomPass) drawPostFullscreenDyn(rec RenderPassRecorder, label string, dst *gpu.Texture, pipe *gpu.Pipeline, bg *gpu.BindGroup, dynOff uint32) {
	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: p.colorAtt[:],
	})
	pass.SetPipeline(pipe)
	var offs [1]uint32
	offs[0] = dynOff
	pass.SetBindGroup(0, bg, offs[:]...)
	pass.SetVertexBuffer(0, p.vb, 0)
	pass.Draw(3, 0)
	pass.End()
}

func (p *BloomPass) applyPyramid(dev *gpu.Device, rec RenderPassRecorder, srcColor, maskTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	if err := p.ensurePyrMips(dev, true); err != nil {
		return err
	}
	levels := len(p.pyr.downRT)
	if levels == 0 {
		return fmt.Errorf("%w: bloom pyramid has no mip levels", ErrInvalidPostProcess)
	}

	// 1. Prefilter + first 13-tap downsample (with optional Karis average & selective mask) -> downRT[0].
	prefBuf, prefOff, err := p.allocPyrSlot(dev)
	if err != nil {
		return err
	}
	var prefData [postBloomPyrPrefilterUniformSize]byte
	postPutFloat32(prefData[:], 0, 1.0/float32(p.width))
	postPutFloat32(prefData[:], 4, 1.0/float32(p.height))
	var karisFlag, maskFlag float32
	if p.cfg.KarisAverage {
		karisFlag = 1
	}
	if maskTex != nil {
		maskFlag = 1
	}
	postPutFloat32(prefData[:], 8, karisFlag)
	postPutFloat32(prefData[:], 12, maskFlag)
	postPutFloat32(prefData[:], 16, p.cfg.Threshold)
	postPutFloat32(prefData[:], 20, p.cfg.SoftKnee)
	dev.WriteBuffer(prefBuf, uint64(prefOff), prefData[:])

	prefBG, err := p.pyrPrefilterBindGroup(dev, srcColor, maskTex, prefBuf)
	if err != nil {
		return err
	}
	p.drawPostFullscreenDyn(rec, p.label+".pyr.prefilter", p.pyr.downRT[0].Color, p.pyr.prefilterPipe, prefBG, prefOff)

	// 2. Progressive 13-tap downsample chain: downRT[i] -> downRT[i+1].
	if p.cfg.Intensity > 0 {
		for i := range levels - 1 {
			stepBuf, stepOff, err := p.allocPyrSlot(dev)
			if err != nil {
				return err
			}
			var stepData [postBloomPyrStepUniformSize]byte
			postPutFloat32(stepData[:], 0, 1.0/float32(p.pyr.downW[i]))
			postPutFloat32(stepData[:], 4, 1.0/float32(p.pyr.downH[i]))
			dev.WriteBuffer(stepBuf, uint64(stepOff), stepData[:])
			p.drawPostFullscreenDyn(rec, p.label+".pyr.down", p.pyr.downRT[i+1].Color, p.pyr.downPipe, p.pyr.downBGs[i], stepOff)
		}

		// 3. Progressive 3x3 tent-filter upsample chain: coarsest -> upRT[0].
		filterR := p.cfg.FilterRadius
		for i := levels - 2; i >= 0; i-- {
			stepBuf, stepOff, err := p.allocPyrSlot(dev)
			if err != nil {
				return err
			}
			var stepData [postBloomPyrStepUniformSize]byte
			postPutFloat32(stepData[:], 0, filterR/float32(p.pyr.downW[i+1]))
			postPutFloat32(stepData[:], 4, filterR/float32(p.pyr.downH[i+1]))
			dev.WriteBuffer(stepBuf, uint64(stepOff), stepData[:])
			p.drawPostFullscreenDyn(rec, p.label+".pyr.up", p.pyr.upRT[i].Color, p.pyr.upPipe, p.pyr.upBGs[i], stepOff)
		}
	}

	// 4. Additive composite normalized by mip count so uniform bright fields stay energy-consistent.
	glowTex := p.pyr.downRT[0].Color
	if levels > 1 && p.cfg.Intensity > 0 {
		glowTex = p.pyr.upRT[0].Color
	}
	compBuf, compOff, err := p.allocPyrSlot(dev)
	if err != nil {
		return err
	}
	effIntensity := p.cfg.Intensity / float32(levels)
	var cData [postBloomCompositeUniformSize]byte
	postPutFloat32(cData[:], 0, effIntensity)
	dev.WriteBuffer(compBuf, uint64(compOff), cData[:])

	srcEp := srcColor.Epoch()
	glowEp := glowTex.Epoch()
	compBufEp := compBuf.Epoch()
	if p.pyr.cachedCompSrc != srcColor || p.pyr.cachedCompSrcEp != srcEp ||
		p.pyr.cachedCompGlow != glowTex || p.pyr.cachedCompGlowEp != glowEp ||
		p.pyr.cachedCompBuf != compBuf || p.pyr.cachedCompBufEp != compBufEp ||
		!p.pyr.cachedCompBG.Valid() {
		sc := ownedChildScope(p.baseScope)
		var (
			bg  *gpu.BindGroup
			err error
		)
		runInScope(sc, func() {
			bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
				Label:  p.label + ".pyr.comp.bg",
				Layout: p.pyr.upLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: compBuf, Size: postBloomCompositeUniformSize},
					{Binding: 1, Texture: srcColor},
					{Binding: 2, Texture: glowTex},
					{Binding: 3, Sampler: p.linearSamp},
				},
			})
		})
		if err != nil {
			disposeScope(sc)
			return err
		}
		if p.pyr.cachedCompBG != nil {
			p.retirePyr(bloomPyrRetired{bg: p.pyr.cachedCompBG, scope: p.pyr.cachedCompSc})
		}
		p.pyr.cachedCompSrc = srcColor
		p.pyr.cachedCompSrcEp = srcEp
		p.pyr.cachedCompGlow = glowTex
		p.pyr.cachedCompGlowEp = glowEp
		p.pyr.cachedCompBuf = compBuf
		p.pyr.cachedCompBufEp = compBufEp
		p.pyr.cachedCompBG = bg
		p.pyr.cachedCompSc = sc
	}

	pipe := postPickPipeline(dstFmt, p.colorFormat, p.pyr.compPipe, p.pyr.compOutPipe)
	p.drawPostFullscreenDyn(rec, p.compLbl, dstColor, pipe, p.pyr.cachedCompBG, compOff)
	return nil
}

func (p *BloomPass) closePyramid() error {
	var err error
	err = errors.Join(err, p.drainPyrRetired())
	p.pyr.mipTrack.release()
	p.pyr.pipeTrack.release()
	untrackGPUResource(p.pyr.ring.trackID)
	p.pyr.ring.trackID = 0
	if p.pyr.cachedPrefBG != nil {
		err = errors.Join(err, p.pyr.cachedPrefBG.Close())
		p.pyr.cachedPrefBG = nil
	}
	disposeScope(p.pyr.cachedPrefSc)
	p.pyr.cachedPrefSc = nil
	p.pyr.cachedPrefSrc = nil
	p.pyr.cachedPrefMask = nil
	p.pyr.cachedPrefBuf = nil
	if p.pyr.cachedCompBG != nil {
		err = errors.Join(err, p.pyr.cachedCompBG.Close())
		p.pyr.cachedCompBG = nil
	}
	disposeScope(p.pyr.cachedCompSc)
	p.pyr.cachedCompSc = nil
	p.pyr.cachedCompSrc = nil
	p.pyr.cachedCompGlow = nil
	p.pyr.cachedCompBuf = nil
	for _, bg := range p.pyr.downBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	p.pyr.downBGs = nil
	for _, bg := range p.pyr.upBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	p.pyr.upBGs = nil
	for _, rt := range p.pyr.downRT {
		if rt != nil {
			err = errors.Join(err, rt.Close())
		}
	}
	p.pyr.downRT = nil
	for _, rt := range p.pyr.upRT {
		if rt != nil {
			err = errors.Join(err, rt.Close())
		}
	}
	p.pyr.upRT = nil
	p.pyr.downW = nil
	p.pyr.downH = nil
	disposeScope(p.pyr.mipScope)
	p.pyr.mipScope = nil
	if p.pyr.ring.buf != nil {
		err = errors.Join(err, p.pyr.ring.buf.Close())
		p.pyr.ring.buf = nil
	}
	disposeScope(p.pyr.ring.scope)
	p.pyr.ring.scope = nil
	err = errors.Join(err, postCloseAll(
		p.pyr.compOutPipe, p.pyr.compPipe,
		p.pyr.prefilterPipe, p.pyr.downPipe, p.pyr.upPipe,
		p.pyr.prefilterLayout, p.pyr.downLayout, p.pyr.upLayout,
	))
	p.pyr.compOutPipe = nil
	p.pyr.compPipe = nil
	p.pyr.prefilterPipe = nil
	p.pyr.downPipe = nil
	p.pyr.upPipe = nil
	p.pyr.prefilterLayout = nil
	p.pyr.downLayout = nil
	p.pyr.upLayout = nil
	disposeScope(p.pyr.pipeScope)
	p.pyr.pipeScope = nil
	return err
}
