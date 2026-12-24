package render3d

import (
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	autoExpMipBase    = 64
	autoExpMipLevels  = 7 // 64, 32, 16, 8, 4, 2, 1
	autoExpLogMin     = -14.0
	autoExpLogMax     = 14.0
	autoExpLogRange   = autoExpLogMax - autoExpLogMin
	autoExpEVMin      = -16.0
	autoExpEVMax      = 16.0
	autoExpEVRange    = autoExpEVMax - autoExpEVMin
	autoExpKeyMiddle  = 0.18
	autoExpLogUniSize = 16
	autoExpAdpUniSize = 32
)

// AutoExposure configures automatic eye-adaptation exposure driven by the log-average luminance of an HDR scene target (#1389).
type AutoExposure struct {
	// Enabled turns automatic exposure adaptation on.
	Enabled bool
	// MinEV is the minimum adapted exposure value in photographic stops (finite, <= MaxEV). Default: -4.0.
	MinEV float32
	// MaxEV is the maximum adapted exposure value in photographic stops (finite, >= MinEV). Default: 4.0.
	MaxEV float32
	// Speed is the exponential adaptation rate in reciprocal seconds (>= 0). Higher values adapt faster; 0 freezes adaptation after initialization. Default: 2.0.
	Speed float32
	// Scale multiplies the middle-gray (0.18) luminance target (>= 0). Values above 1.0 target a brighter image; 0 defaults to 1.0 when normalized.
	Scale float32
}

// DefaultAutoExposure returns balanced auto-exposure defaults covering [-4, +4] EV with a 2.0/s adaptation rate and 1.0 middle-gray scale.
func DefaultAutoExposure() AutoExposure {
	return AutoExposure{
		Enabled: true,
		MinEV:   -4.0,
		MaxEV:   4.0,
		Speed:   2.0,
		Scale:   1.0,
	}
}

// Validate checks that every field of a is finite and within its valid range. Every error wraps [ErrInvalidPostProcess].
func (a AutoExposure) Validate() error {
	if !finite(a.MinEV) {
		return fmt.Errorf("%w: auto exposure MinEV %v must be finite", ErrInvalidPostProcess, a.MinEV)
	}
	if !finite(a.MaxEV) {
		return fmt.Errorf("%w: auto exposure MaxEV %v must be finite", ErrInvalidPostProcess, a.MaxEV)
	}
	if a.MinEV > a.MaxEV {
		return fmt.Errorf("%w: auto exposure MinEV %v must be <= MaxEV %v", ErrInvalidPostProcess, a.MinEV, a.MaxEV)
	}
	if !finite(a.Speed) || a.Speed < 0 {
		return fmt.Errorf("%w: auto exposure Speed %v must be finite and >= 0", ErrInvalidPostProcess, a.Speed)
	}
	if !finite(a.Scale) || a.Scale < 0 {
		return fmt.Errorf("%w: auto exposure Scale %v must be finite and >= 0", ErrInvalidPostProcess, a.Scale)
	}
	return nil
}

func (a AutoExposure) normalized() AutoExposure {
	if !finite(a.MinEV) {
		a.MinEV = -4.0
	}
	if !finite(a.MaxEV) {
		a.MaxEV = 4.0
	}
	if a.MinEV > a.MaxEV {
		a.MinEV, a.MaxEV = a.MaxEV, a.MinEV
	}
	a.MinEV = min(max(a.MinEV, autoExpEVMin), autoExpEVMax)
	a.MaxEV = min(max(a.MaxEV, autoExpEVMin), autoExpEVMax)
	if a.MinEV > a.MaxEV {
		a.MinEV = a.MaxEV
	}
	if !finite(a.Speed) || a.Speed < 0 {
		a.Speed = 0
	}
	if !finite(a.Scale) || a.Scale <= 0 {
		a.Scale = 1.0
	}
	return a
}

// TargetEV computes the target exposure value (in EV stops) for a scene with geometric-mean linear luminance avgLuminance, matching [AutoExposurePass].
func (a AutoExposure) TargetEV(avgLuminance float32) float32 {
	n := a.normalized()
	lum := float64(avgLuminance)
	minLum := math.Exp2(autoExpLogMin)
	maxLum := math.Exp2(autoExpLogMax)
	if math.IsNaN(lum) || lum < minLum {
		lum = minLum
	} else if lum > maxLum {
		lum = maxLum
	}
	keyLog2 := math.Log2(autoExpKeyMiddle * float64(n.Scale))
	ev := float32(keyLog2 - math.Log2(lum))
	if ev < n.MinEV {
		ev = n.MinEV
	}
	if ev > n.MaxEV {
		ev = n.MaxEV
	}
	return ev
}

// AdaptEV advances currentEV toward targetEV over dt seconds using exponential eye adaptation (1 - exp(-dt * Speed)), clamped to [MinEV, MaxEV]. Non-positive or non-finite dt leaves currentEV clamped without moving it.
func (a AutoExposure) AdaptEV(currentEV, targetEV, dt float32) float32 {
	n := a.normalized()
	if !finite(targetEV) {
		targetEV = 0
	}
	targetEV = min(max(targetEV, n.MinEV), n.MaxEV)
	if !finite(currentEV) {
		return targetEV
	}
	currentEV = min(max(currentEV, n.MinEV), n.MaxEV)
	if !finite(dt) || dt <= 0 || n.Speed <= 0 {
		return currentEV
	}
	alpha := float32(1.0 - math.Exp(-float64(dt)*float64(n.Speed)))
	ev := currentEV + (targetEV-currentEV)*alpha
	return min(max(ev, n.MinEV), n.MaxEV)
}

// AutoExposureState holds the adapted exposure decoded from an [AutoExposurePass] 1×1 state target.
type AutoExposureState struct {
	// EV is the adapted exposure value in photographic stops.
	EV float32
	// Exposure is the linear exposure multiplier 2^EV.
	Exposure float32
}

const autoExpLogLumWGSL = postFullscreenVertexWGSL + `
struct AutoExpStepUniform {
	params: vec4<f32>, // x=dx, y=dy, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: AutoExpStepUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

fn ae_sanitize(x: f32) -> f32 {
	if (x > 0.0) {
		return min(x, 65504.0);
	}
	return 0.0;
}

fn ae_sample_norm_log(uv: vec2<f32>) -> f32 {
	let c = textureSampleLevel(src_tex, src_samp, clamp(uv, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rgb;
	let r = ae_sanitize(c.r);
	let g = ae_sanitize(c.g);
	let b = ae_sanitize(c.b);
	let lum = 0.2126 * r + 0.7152 * g + 0.0722 * b;
	let l2 = log2(clamp(lum, 0.000061035156, 16384.0));
	return clamp((l2 + 14.0) / 28.0, 0.0, 1.0);
}

@fragment
fn fs_ae_loglum(in: PostVertexOut) -> @location(0) vec4<f32> {
	let d = u.params.xy;
	let s0 = ae_sample_norm_log(in.uv + vec2<f32>(-d.x, -d.y));
	let s1 = ae_sample_norm_log(in.uv + vec2<f32>( d.x, -d.y));
	let s2 = ae_sample_norm_log(in.uv + vec2<f32>(-d.x,  d.y));
	let s3 = ae_sample_norm_log(in.uv + vec2<f32>( d.x,  d.y));
	let avg = 0.25 * (s0 + s1 + s2 + s3);
	return vec4<f32>(avg, avg, avg, 1.0);
}
`

const autoExpDownsampleWGSL = postFullscreenVertexWGSL + `
struct AutoExpStepUniform {
	params: vec4<f32>, // x=dx, y=dy, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: AutoExpStepUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

@fragment
fn fs_ae_down(in: PostVertexOut) -> @location(0) vec4<f32> {
	let d = u.params.xy;
	let s0 = textureSampleLevel(src_tex, src_samp, clamp(in.uv + vec2<f32>(-d.x, -d.y), vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).r;
	let s1 = textureSampleLevel(src_tex, src_samp, clamp(in.uv + vec2<f32>( d.x, -d.y), vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).r;
	let s2 = textureSampleLevel(src_tex, src_samp, clamp(in.uv + vec2<f32>(-d.x,  d.y), vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).r;
	let s3 = textureSampleLevel(src_tex, src_samp, clamp(in.uv + vec2<f32>( d.x,  d.y), vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).r;
	let avg = 0.25 * (s0 + s1 + s2 + s3);
	return vec4<f32>(avg, avg, avg, 1.0);
}
`

const autoExpAdaptWGSL = postFullscreenVertexWGSL + `
struct AutoExpAdaptUniform {
	params0: vec4<f32>, // x=min_ev, y=max_ev, z=alpha, w=key_log2
	params1: vec4<f32>, // x=mode (0=snap, 1=adapt_prev, 2=adapt_override), y=override_ev, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: AutoExpAdaptUniform;
@group(0) @binding(1) var lum_tex: texture_2d<f32>;
@group(0) @binding(2) var prev_tex: texture_2d<f32>;
@group(0) @binding(3) var samp: sampler;

fn ae_decode_ev(s: vec4<f32>) -> f32 {
	let hi = floor(clamp(s.r, 0.0, 1.0) * 255.0 + 0.5);
	let lo = floor(clamp(s.g, 0.0, 1.0) * 255.0 + 0.5);
	let norm = clamp((hi * 256.0 + lo) / 65534.0, 0.0, 1.0);
	return norm * 32.0 - 16.0;
}

@fragment
fn fs_ae_adapt(in: PostVertexOut) -> @location(0) vec4<f32> {
	let lum_norm = clamp(textureSampleLevel(lum_tex, samp, vec2<f32>(0.5, 0.5), 0.0).r, 0.0, 1.0);
	let avg_log2 = lum_norm * 28.0 - 14.0;
	let min_ev = u.params0.x;
	let max_ev = u.params0.y;
	let alpha = clamp(u.params0.z, 0.0, 1.0);
	let key_log2 = u.params0.w;
	let target_ev = clamp(key_log2 - avg_log2, min_ev, max_ev);

	var adapted_ev = target_ev;
	let mode = u.params1.x;
	if (mode >= 0.5 && mode < 1.5) {
		let prev_s = textureSampleLevel(prev_tex, samp, vec2<f32>(0.5, 0.5), 0.0);
		let prev_ev = clamp(ae_decode_ev(prev_s), min_ev, max_ev);
		adapted_ev = clamp(mix(prev_ev, target_ev, alpha), min_ev, max_ev);
	} else if (mode >= 1.5) {
		let start_ev = clamp(u.params1.y, min_ev, max_ev);
		adapted_ev = clamp(mix(start_ev, target_ev, alpha), min_ev, max_ev);
	}

	let norm = clamp((adapted_ev + 16.0) / 32.0, 0.0, 1.0);
	let q = floor(norm * 65534.0 + 0.5);
	let hi = floor(q / 256.0);
	let lo = q - hi * 256.0;
	return vec4<f32>(hi / 255.0, lo / 255.0, norm, 1.0);
}
`

type autoExpShaderCache struct {
	once   sync.Once
	err    error
	logLum *gpu.ShaderModule
	down   *gpu.ShaderModule
	adapt  *gpu.ShaderModule
}

var autoExpShaders autoExpShaderCache

func getAutoExpShaders() (*autoExpShaderCache, error) {
	autoExpShaders.once.Do(func() {
		compile := func(label, src string) *gpu.ShaderModule {
			if autoExpShaders.err != nil {
				return nil
			}
			m, err := gpu.CompileShader(gpu.ShaderDesc{Label: label, Source: src})
			if err != nil {
				autoExpShaders.err = fmt.Errorf("render3d: compile %s shader: %w", label, err)
				return nil
			}
			return m
		}
		autoExpShaders.logLum = compile("render3d.autoexp.loglum", autoExpLogLumWGSL)
		autoExpShaders.down = compile("render3d.autoexp.down", autoExpDownsampleWGSL)
		autoExpShaders.adapt = compile("render3d.autoexp.adapt", autoExpAdaptWGSL)
	})
	if autoExpShaders.err != nil {
		return nil, autoExpShaders.err
	}
	return &autoExpShaders, nil
}

// AutoExposurePassOptions configures [NewAutoExposurePass].
type AutoExposurePassOptions struct {
	Label    string
	Retained bool
	Config   AutoExposure
}

// AutoExposurePass performs fragment-only log-average luminance reduction over a 64×64 -> 1×1 power-of-two mip chain and adapts exposure over time inside a GPU-resident 1×1 ping-pong render target (#1389).
//
// Because it uses only fragment shaders and standard 2D textures (no compute shaders or storage buffers), it runs identically on desktop, mobile, WebGL 2, OpenGL ES 3.0, and [nsgotest.NoGPUCompute] profiles with zero steady-state heap allocations. Pass it in [ToneMapOptions].AutoExposure to apply the adapted exposure directly on the GPU without a CPU readback stall.
type AutoExposurePass struct {
	cx        *core.Scope
	label     string
	mipFormat gpu.TextureFormat
	retained  bool
	cfg       AutoExposure

	vb          *gpu.Buffer
	linearSamp  *gpu.Sampler
	nearestSamp *gpu.Sampler

	stepBufs [autoExpMipLevels]*gpu.Buffer
	adaptBuf *gpu.Buffer

	stepLayout  *gpu.BindGroupLayout
	adaptLayout *gpu.BindGroupLayout

	logLumPipe *gpu.Pipeline
	downPipe   *gpu.Pipeline
	adaptPipe  *gpu.Pipeline

	mipRTs   [autoExpMipLevels]*gpu.RenderTarget // 64, 32, 16, 8, 4, 2, 1
	adaptRTs [2]*gpu.RenderTarget                // 1x1 FormatRGBA8Unorm ping-pong

	downBGs  [autoExpMipLevels - 1]*gpu.BindGroup // reads mipRTs[0..5]
	adaptBGs [2]*gpu.BindGroup                    // [0] reads adaptRTs[0], [1] reads adaptRTs[1]

	cachedSrcTex *gpu.Texture
	cachedSrcBG  *gpu.BindGroup

	currIdx    int
	mode       uint8 // 0 = snap on next frame, 1 = adapt from adaptRTs[currIdx], 2 = adapt from overrideEV
	overrideEV float32
	hasState   bool

	logLumLabel   string
	downLabel     string
	adaptLabel    string
	colorAtt      [1]gpu.ColorAttachment
	adaptScratch  [autoExpAdpUniSize]byte
	lastAdapt     [autoExpAdpUniSize]byte
	lastDev       *gpu.Device
	lastEpoch     uint32
	adaptUploaded bool
	closed        bool
}

// NewAutoExposurePass creates a scope-owned fragment-only [AutoExposurePass] on dev.
func NewAutoExposurePass(cx *core.Scope, dev *gpu.Device, opts AutoExposurePassOptions) (*AutoExposurePass, error) {
	cfg := opts.Config
	if cfg == (AutoExposure{}) {
		cfg = DefaultAutoExposure()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	shaders, err := getAutoExpShaders()
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.autoexp"
	}

	p := &AutoExposurePass{
		cx:          cx,
		label:       label,
		logLumLabel: label + ".loglum",
		downLabel:   label + ".down",
		adaptLabel:  label + ".adapt",
		mipFormat:   PreferredHDRFormat(dev),
		retained:    opts.Retained,
		cfg:         cfg.normalized(),
	}

	if p.vb, err = createPostFullscreenVB(cx, dev, opts.Retained); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.linearSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + ".linear",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Retained:  opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.nearestSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + ".nearest",
		MinFilter: gpu.FilterNearest,
		MagFilter: gpu.FilterNearest,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Retained:  opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	// Precompute constant half-texel step offsets for each reduction level.
	var stepBytes [autoExpLogUniSize]byte
	for i := range autoExpMipLevels {
		var dx float32
		if i == 0 {
			// 4-tap stratified offsets within each 64x64 cell.
			dx = 0.25 / float32(autoExpMipBase)
		} else {
			// Exact centers of the 4 child texels in the previous power-of-two level.
			srcSize := uint32(autoExpMipBase) >> uint32(i-1)
			dx = 0.5 / float32(srcSize)
		}
		postPutFloat32(stepBytes[:], 0, dx)
		postPutFloat32(stepBytes[:], 4, dx)
		postPutFloat32(stepBytes[:], 8, 0)
		postPutFloat32(stepBytes[:], 12, 0)
		buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.step.%d", label, i),
			Size:     autoExpLogUniSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     stepBytes[:],
			Retained: opts.Retained,
		})
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.stepBufs[i] = buf
	}

	if p.adaptBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".adapt.uni",
		Size:     autoExpAdpUniSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.buildPipelines(dev, shaders); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.rebuildStaticBindGroups(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *AutoExposurePass) buildPipelines(dev *gpu.Device, shaders *autoExpShaderCache) error {
	stepLayout, err := dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".step.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		return err
	}
	adaptLayout, err := dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".adapt.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = stepLayout.Close()
		return err
	}
	logLumPipe, err := createPostPipeline(p.cx, dev, p.label+".loglum", shaders.logLum, "fs_ae_loglum", stepLayout, p.mipFormat)
	if err != nil {
		_ = postCloseAll(stepLayout, adaptLayout)
		return err
	}
	downPipe, err := createPostPipeline(p.cx, dev, p.label+".down", shaders.down, "fs_ae_down", stepLayout, p.mipFormat)
	if err != nil {
		_ = postCloseAll(logLumPipe, stepLayout, adaptLayout)
		return err
	}
	adaptPipe, err := createPostPipeline(p.cx, dev, p.label+".adapt", shaders.adapt, "fs_ae_adapt", adaptLayout, gpu.FormatRGBA8Unorm)
	if err != nil {
		_ = postCloseAll(downPipe, logLumPipe, stepLayout, adaptLayout)
		return err
	}

	p.closeBindGroups()
	_ = postCloseAll(p.logLumPipe, p.downPipe, p.adaptPipe, p.stepLayout, p.adaptLayout)
	p.stepLayout = stepLayout
	p.adaptLayout = adaptLayout
	p.logLumPipe = logLumPipe
	p.downPipe = downPipe
	p.adaptPipe = adaptPipe
	return nil
}

func (p *AutoExposurePass) allocTargets(dev *gpu.Device) error {
	var mips [autoExpMipLevels]*gpu.RenderTarget
	for i := range autoExpMipLevels {
		sz := uint32(autoExpMipBase) >> uint32(i)
		rt, err := dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
			Label:       fmt.Sprintf("%s.mip.%d", p.label, sz),
			Width:       sz,
			Height:      sz,
			ColorFormat: p.mipFormat,
			Retained:    p.retained,
		})
		if err != nil {
			for j := range i {
				_ = mips[j].Close()
			}
			return err
		}
		mips[i] = rt
	}
	var adapts [2]*gpu.RenderTarget
	for i := range 2 {
		rt, err := dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
			Label:       fmt.Sprintf("%s.adapt.%d", p.label, i),
			Width:       1,
			Height:      1,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			for _, rt := range mips {
				_ = rt.Close()
			}
			for j := range i {
				_ = adapts[j].Close()
			}
			return err
		}
		adapts[i] = rt
	}

	p.closeBindGroups()
	for i := range p.mipRTs {
		if p.mipRTs[i] != nil {
			_ = p.mipRTs[i].Close()
		}
		p.mipRTs[i] = mips[i]
	}
	for i := range p.adaptRTs {
		if p.adaptRTs[i] != nil {
			_ = p.adaptRTs[i].Close()
		}
		p.adaptRTs[i] = adapts[i]
	}
	p.currIdx = 0
	p.mode = 0
	p.hasState = false
	return nil
}

func (p *AutoExposurePass) closeBindGroups() {
	_ = postCloseAll(p.cachedSrcBG)
	p.cachedSrcBG = nil
	p.cachedSrcTex = nil
	for i := range p.downBGs {
		_ = postCloseAll(p.downBGs[i])
		p.downBGs[i] = nil
	}
	for i := range p.adaptBGs {
		_ = postCloseAll(p.adaptBGs[i])
		p.adaptBGs[i] = nil
	}
}

func (p *AutoExposurePass) rebuildStaticBindGroups(dev *gpu.Device) error {
	p.closeBindGroups()
	for i := 0; i < autoExpMipLevels-1; i++ {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  fmt.Sprintf("%s.down.bg.%d", p.label, i),
			Layout: p.stepLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.stepBufs[i+1], Size: autoExpLogUniSize},
				{Binding: 1, Texture: p.mipRTs[i].Color},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
		if err != nil {
			p.closeBindGroups()
			return err
		}
		p.downBGs[i] = bg
	}
	lumTex := p.mipRTs[autoExpMipLevels-1].Color
	for i := range 2 {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  fmt.Sprintf("%s.adapt.bg.%d", p.label, i),
			Layout: p.adaptLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.adaptBuf, Size: autoExpAdpUniSize},
				{Binding: 1, Texture: lumTex},
				{Binding: 2, Texture: p.adaptRTs[i].Color},
				{Binding: 3, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			p.closeBindGroups()
			return err
		}
		p.adaptBGs[i] = bg
	}
	return nil
}

// Config returns the active [AutoExposure] configuration.
func (p *AutoExposurePass) Config() AutoExposure {
	if p == nil {
		return AutoExposure{}
	}
	return p.cfg
}

// SetConfig validates and updates the pass's [AutoExposure] parameters.
func (p *AutoExposurePass) SetConfig(cfg AutoExposure) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: auto exposure pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Reset snaps adaptation on the next [AutoExposurePass.Apply] directly to the measured scene luminance, clearing any prior adapted state.
func (p *AutoExposurePass) Reset() {
	if p == nil {
		return
	}
	p.mode = 0
}

// ResetToEV seeds adaptation so the next [AutoExposurePass.Apply] adapts smoothly starting from initialEV (for example when entering a dark room from a bright exterior). Non-finite initialEV falls back to [AutoExposurePass.Reset].
func (p *AutoExposurePass) ResetToEV(initialEV float32) {
	if p == nil {
		return
	}
	if !finite(initialEV) {
		p.mode = 0
		return
	}
	p.overrideEV = min(max(initialEV, autoExpEVMin), autoExpEVMax)
	p.mode = 2
}

// ExposureTexture returns the current 1×1 [gpu.FormatRGBA8Unorm] adapted exposure texture, suitable for [ToneMapOptions].AutoExposure.
func (p *AutoExposurePass) ExposureTexture() *gpu.Texture {
	if p == nil || p.closed || p.adaptRTs[p.currIdx] == nil {
		return nil
	}
	return p.adaptRTs[p.currIdx].Color
}

// Valid reports whether p's GPU resources are open and live.
func (p *AutoExposurePass) Valid() bool {
	if p == nil || p.closed || !p.vb.Valid() || !p.linearSamp.Valid() || !p.nearestSamp.Valid() ||
		!p.adaptBuf.Valid() || !p.logLumPipe.Valid() || !p.downPipe.Valid() || !p.adaptPipe.Valid() {
		return false
	}
	for i := range p.mipRTs {
		if !p.mipRTs[i].Valid() || !p.stepBufs[i].Valid() {
			return false
		}
	}
	return p.adaptRTs[0].Valid() && p.adaptRTs[1].Valid()
}

func (p *AutoExposurePass) staticBindGroupsValid() bool {
	for i := range p.downBGs {
		if !p.downBGs[i].Valid() {
			return false
		}
	}
	return p.adaptBGs[0].Valid() && p.adaptBGs[1].Valid()
}

func (p *AutoExposurePass) retainedBaseValid() bool {
	if !p.vb.Valid() || !p.linearSamp.Valid() || !p.nearestSamp.Valid() || !p.adaptBuf.Valid() {
		return false
	}
	for i := range p.mipRTs {
		if !p.mipRTs[i].Valid() || !p.stepBufs[i].Valid() {
			return false
		}
	}
	return p.adaptRTs[0].Valid() && p.adaptRTs[1].Valid()
}

func (p *AutoExposurePass) ensureLive(dev *gpu.Device) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: auto exposure pass is not valid", ErrInvalidPostProcess)
	}
	if p.Valid() && p.staticBindGroupsValid() {
		return nil
	}
	if !p.retained || !p.retainedBaseValid() {
		return fmt.Errorf("%w: auto exposure pass is not valid", ErrInvalidPostProcess)
	}
	shaders, err := getAutoExpShaders()
	if err != nil {
		return err
	}
	if !p.logLumPipe.Valid() || !p.downPipe.Valid() || !p.adaptPipe.Valid() {
		if err := p.buildPipelines(dev, shaders); err != nil {
			return err
		}
	}
	if !p.staticBindGroupsValid() {
		if err := p.rebuildStaticBindGroups(dev); err != nil {
			return err
		}
		p.mode = 0
		p.hasState = false
	}
	return nil
}

// Apply measures the log-average luminance of hdrTex through the 64×64 -> 1×1 fragment mip chain and advances the 1×1 adapted exposure target by dt seconds with zero steady-state allocations.
func (p *AutoExposurePass) Apply(dev *gpu.Device, rec RenderPassRecorder, hdrTex *gpu.Texture, dt float32) error {
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := p.ensureLive(dev); err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if hdrTex == nil || !hdrTex.Valid() {
		return fmt.Errorf("%w: invalid HDR source texture", ErrInvalidPostProcess)
	}

	if p.cachedSrcTex != hdrTex || !p.cachedSrcBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".src.bg",
			Layout: p.stepLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.stepBufs[0], Size: autoExpLogUniSize},
				{Binding: 1, Texture: hdrTex},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
		if err != nil {
			return err
		}
		_ = postCloseAll(p.cachedSrcBG)
		p.cachedSrcTex = hdrTex
		p.cachedSrcBG = bg
	}

	// Compute adaptation alpha on CPU (deterministic, zero shader exp builtins).
	var alpha float32
	if finite(dt) && dt > 0 && p.cfg.Speed > 0 {
		alpha = float32(1.0 - math.Exp(-float64(dt)*float64(p.cfg.Speed)))
	}
	keyLog2 := float32(math.Log2(autoExpKeyMiddle * float64(p.cfg.Scale)))

	prevIdx := p.currIdx
	nextIdx := 1 - prevIdx

	buf := p.adaptScratch[:]
	postPutFloat32(buf, 0, p.cfg.MinEV)
	postPutFloat32(buf, 4, p.cfg.MaxEV)
	postPutFloat32(buf, 8, alpha)
	postPutFloat32(buf, 12, keyLog2)
	postPutFloat32(buf, 16, float32(p.mode))
	postPutFloat32(buf, 20, p.overrideEV)
	postPutFloat32(buf, 24, 0)
	postPutFloat32(buf, 28, 0)
	epoch := dev.Epoch()
	if !p.adaptUploaded || p.lastDev != dev || p.lastEpoch != epoch || p.lastAdapt != p.adaptScratch {
		dev.WriteBuffer(p.adaptBuf, 0, buf)
		p.lastAdapt = p.adaptScratch
		p.lastDev = dev
		p.lastEpoch = epoch
		p.adaptUploaded = true
	}

	// 1. HDR -> 64x64 normalized log2 luminance.
	drawPostFullscreenScratch(rec, p.logLumLabel, p.mipRTs[0].Color, p.logLumPipe, p.cachedSrcBG, p.vb, &p.colorAtt)

	// 2. 64 -> 32 -> 16 -> 8 -> 4 -> 2 -> 1 box-average reduction.
	for i := 0; i < autoExpMipLevels-1; i++ {
		drawPostFullscreenScratch(rec, p.downLabel, p.mipRTs[i+1].Color, p.downPipe, p.downBGs[i], p.vb, &p.colorAtt)
	}

	// 3. Temporal adaptation into 1x1 ping-pong target.
	drawPostFullscreenScratch(rec, p.adaptLabel, p.adaptRTs[nextIdx].Color, p.adaptPipe, p.adaptBGs[prevIdx], p.vb, &p.colorAtt)

	p.currIdx = nextIdx
	p.mode = 1
	p.hasState = true
	return nil
}

// decodeAutoExpBytes decodes the 16-bit EV written by fs_ae_adapt into an [AutoExposureState].
func decodeAutoExpBytes(rgba []byte) (AutoExposureState, error) {
	if len(rgba) < 4 {
		return AutoExposureState{}, fmt.Errorf("%w: auto exposure readback returned %d bytes, want 4", ErrInvalidPostProcess, len(rgba))
	}
	q := uint32(rgba[0])*256 + uint32(rgba[1])
	if q > 65534 {
		q = 65534
	}
	norm := float64(q) / 65534.0
	ev := float32(norm*autoExpEVRange + autoExpEVMin)
	return AutoExposureState{
		EV:       ev,
		Exposure: ExposureFromEV(ev),
	}, nil
}

// encodeAutoExpBytes encodes ev in [autoExpEVMin, autoExpEVMax] into the 4-byte RGBA8 pixel format shared by [AutoExposurePass] and [ToneMapWGSL].
func encodeAutoExpBytes(ev float32) [4]byte {
	if !finite(ev) {
		ev = 0
	}
	c := min(max(ev, autoExpEVMin), autoExpEVMax)
	norm := (float64(c) - autoExpEVMin) / autoExpEVRange
	q := uint32(math.Round(norm * 65534.0))
	if q > 65534 {
		q = 65534
	}
	return [4]byte{byte(q >> 8), byte(q & 0xFF), byte(math.Round(norm * 255.0)), 255}
}

// ReadStateAsync queues a 1×1 readback of the current adapted exposure target on dev and invokes fn on the engine goroutine with the decoded [AutoExposureState].
func (p *AutoExposurePass) ReadStateAsync(dev *gpu.Device, fn func(AutoExposureState, error)) {
	if fn == nil {
		return
	}
	if dev == nil {
		fn(AutoExposureState{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"})
		return
	}
	tex := p.ExposureTexture()
	if tex == nil || !tex.Valid() {
		fn(AutoExposureState{}, fmt.Errorf("%w: auto exposure pass is not valid", ErrInvalidPostProcess))
		return
	}
	dev.ReadTexture(tex, gpu.TextureRegion{Width: 1, Height: 1}, func(rgba []byte, err error) {
		if err != nil {
			fn(AutoExposureState{}, err)
			return
		}
		st, decErr := decodeAutoExpBytes(rgba)
		fn(st, decErr)
	})
}

// ReadState reads the 1×1 adapted exposure state synchronously (for headless [gpu.SoftwareRenderer] tests where [gpu.Device.ReadTexture] runs immediately). Inside a live [gpu.View], use [AutoExposurePass.ReadStateAsync] or bind p directly to [ToneMapOptions].AutoExposure.
func (p *AutoExposurePass) ReadState(dev *gpu.Device) (AutoExposureState, error) {
	var (
		got  AutoExposureState
		rerr error
		done bool
	)
	p.ReadStateAsync(dev, func(st AutoExposureState, err error) {
		got, rerr, done = st, err, true
	})
	if !done {
		return AutoExposureState{}, fmt.Errorf("%w: auto exposure readback did not complete synchronously", ErrInvalidPostProcess)
	}
	return got, rerr
}

// Close releases all GPU resources owned by p. It is safe to call on a nil receiver or more than once.
func (p *AutoExposurePass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.closeBindGroups()
	var closers []interface{ Close() error }
	for i := range p.mipRTs {
		if p.mipRTs[i] != nil {
			closers = append(closers, p.mipRTs[i])
		}
	}
	for i := range p.adaptRTs {
		if p.adaptRTs[i] != nil {
			closers = append(closers, p.adaptRTs[i])
		}
	}
	for i := range p.stepBufs {
		if p.stepBufs[i] != nil {
			closers = append(closers, p.stepBufs[i])
		}
	}
	closers = append(closers,
		p.adaptBuf,
		p.logLumPipe, p.downPipe, p.adaptPipe,
		p.stepLayout, p.adaptLayout,
		p.linearSamp, p.nearestSamp, p.vb,
	)
	return postCloseAll(closers...)
}
