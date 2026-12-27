package render3d

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	afterimageResourceOwner  = "post_afterimage"
	afterimageDefaultDamp    = float32(0.96)
	afterimageUniformSize    = 16 // vec4<f32>
	afterimageRingDefaultCap = 32
	afterimageMaxUnframedRet = 32
	afterimageMaxCachedBGs   = 12
)

// AfterimageBlendMode selects how [AfterimagePass] combines the current frame with the
// exponentially damped previous frame.
type AfterimageBlendMode uint8

const (
	// AfterimageBlendMax computes max(src, damp * prev) per channel, producing bright
	// glowing persistence trails without darkening active foreground pixels (default).
	AfterimageBlendMax AfterimageBlendMode = iota
	// AfterimageBlendMix computes mix(src, prev, damp) for smooth exponential persistence blending.
	AfterimageBlendMix
)

// String returns the canonical name of m ("max", "mix", or "unknown").
func (m AfterimageBlendMode) String() string {
	switch m {
	case AfterimageBlendMax:
		return "max"
	case AfterimageBlendMix:
		return "mix"
	default:
		return "unknown"
	}
}

// AfterimageConfig configures [AfterimagePass] temporal exponential feedback trails (#4280).
type AfterimageConfig struct {
	// Damp is the per-frame trail persistence factor in [0, 1). Higher values keep trails
	// visible longer (e.g. 0.8..0.96); 0 disables trails completely.
	Damp float32
	// Mode selects max-trail (default) or exponential mix blending.
	Mode AfterimageBlendMode
}

// DefaultAfterimageConfig returns the standard persistence defaults (Damp: 0.96, Mode: AfterimageBlendMax).
func DefaultAfterimageConfig() AfterimageConfig {
	return AfterimageConfig{
		Damp: afterimageDefaultDamp,
		Mode: AfterimageBlendMax,
	}
}

// Validate checks every field of c and returns an error wrapping [ErrInvalidPostProcess] on invalid values.
func (c AfterimageConfig) Validate() error {
	if !finite(c.Damp) || c.Damp < 0 || c.Damp >= 1 {
		return fmt.Errorf("%w: afterimage Damp %v must be finite and in [0, 1)", ErrInvalidPostProcess, c.Damp)
	}
	if c.Mode != AfterimageBlendMax && c.Mode != AfterimageBlendMix {
		return fmt.Errorf("%w: invalid afterimage Mode %d", ErrInvalidPostProcess, c.Mode)
	}
	return nil
}

// AfterimagePassOptions configures [NewAfterimagePass].
type AfterimagePassOptions struct {
	// Label prefixes GPU debug labels and Resources() entries.
	Label string
	// Width and Height specify the target dimensions in physical pixels (both > 0).
	Width  uint32
	Height uint32
	// ColorFormat selects the internal ping-pong history format (FormatUndefined defaults
	// to FormatRGBA16Float when supported by dev, else FormatRGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// TargetFormat selects the default output format when drawing to the swapchain (nil dstColor).
	// FormatUndefined defaults to dev.SurfaceFormat() or FormatRGBA8Unorm.
	TargetFormat gpu.TextureFormat
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config configures trail damping and blend mode. A zero-valued Config defaults to [DefaultAfterimageConfig].
	Config AfterimageConfig
}

const afterimageAccumWGSL = postFullscreenVertexWGSL + `
struct AfterimageUniform {
	params: vec4<f32>, // x=damp [0, 1), y=has_history (0/1), z=mode (0=max, 1=mix), w=srgb_to_linear
}

@group(0) @binding(0) var<uniform> u: AfterimageUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var prev_tex: texture_2d<f32>;
@group(0) @binding(3) var nearest_samp: sampler;

fn ai_scrub(c: vec4<f32>) -> vec4<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	let a = select(1.0, c.a, c.a >= -1e20 && c.a < 1e20);
	return vec4<f32>(r, g, b, clamp(a, 0.0, 1.0));
}

@fragment
fn fs_afterimage_accum(in: PostVertexOut) -> @location(0) vec4<f32> {
	let src = ai_scrub(textureSampleLevel(src_tex, nearest_samp, in.uv, 0.0));
	if (u.params.y < 0.5) {
		return src;
	}
	let damp = clamp(u.params.x, 0.0, 0.9999);
	if (damp <= 1e-6) {
		return src;
	}
	let prev = ai_scrub(textureSampleLevel(prev_tex, nearest_samp, in.uv, 0.0));
	if (u.params.z > 0.5) {
		return vec4<f32>(mix(src.rgb, prev.rgb, damp), mix(src.a, prev.a, damp));
	}
	let decayed_rgb = prev.rgb * damp;
	let decayed_a = prev.a * damp;
	return vec4<f32>(max(src.rgb, decayed_rgb), max(src.a, decayed_a));
}
`

const afterimageOutWGSL = postFullscreenVertexWGSL + `
struct AfterimageOutUniform {
	params: vec4<f32>, // x=srgb_to_linear (0/1), y=0, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: AfterimageOutUniform;
@group(0) @binding(1) var hist_tex: texture_2d<f32>;
@group(0) @binding(2) var nearest_samp: sampler;

fn ai_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_afterimage_out(in: PostVertexOut) -> @location(0) vec4<f32> {
	let c = textureSampleLevel(hist_tex, nearest_samp, in.uv, 0.0);
	if (u.params.x > 0.5) {
		return vec4<f32>(
			ai_srgb_to_linear(c.r),
			ai_srgb_to_linear(c.g),
			ai_srgb_to_linear(c.b),
			c.a,
		);
	}
	return c;
}
`

type afterimagePipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type afterimageBGKey struct {
	tex0  *gpu.Texture
	ep0   uint32
	tex1  *gpu.Texture
	ep1   uint32
	buf   *gpu.Buffer
	bufEp uint32
	kind  uint8 // 1 = accum, 2 = output
}

type afterimageBGEntry struct {
	key   afterimageBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

type afterimageRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	rt    *gpu.RenderTarget
	bg    *gpu.BindGroup
}

// AfterimagePass applies a temporal exponential persistence feedback trail across frames
// using ping-pong history render targets (`max(src, damp * prev)` or `mix(src, prev, damp)`)
// with zero steady-state heap allocations (#4280).
//
// AfterimagePass implements [PostPass] for [PostComposer] and supports standalone execution
// via [AfterimagePass.Apply].
type AfterimagePass struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	name         string
	accumLbl     string
	outLbl       string
	accumBGLbl   string
	outBGLbl     string
	width        uint32
	height       uint32
	colorFormat  gpu.TextureFormat
	targetFormat gpu.TextureFormat
	retained     bool
	enabled      bool
	cfg          AfterimageConfig

	vb          *gpu.Buffer
	nearestSamp *gpu.Sampler
	accumLayout *gpu.BindGroupLayout
	outLayout   *gpu.BindGroupLayout
	accumPipe   *gpu.Pipeline
	outMod      *gpu.ShaderModule
	outPipes    []afterimagePipeEntry

	ringScope       *core.Scope
	ringBuf         *gpu.Buffer
	ringTrackID     uint64
	ringAlign       uint64
	ringCap         int
	ringCursor      int
	ringShadow      []byte
	ringShadowValid []bool
	ringShadowEpoch uint32
	frameStarted    bool

	targetScope  *core.Scope
	historyRT    [2]*gpu.RenderTarget
	targetTrack  trackedResourceSet
	historyIdx   int
	hasHistory   bool
	historyEpoch uint32

	bgCache  []afterimageBGEntry
	retired  []afterimageRetired
	baseTrk  trackedResourceSet
	uScratch [afterimageUniformSize]byte
	dynOff   [1]uint32
	colorAtt [1]gpu.ColorAttachment
	closed   bool
}

// NewAfterimagePass compiles the afterimage shaders and allocates scope-owned ping-pong
// history render targets on dev scoped to cx.
func NewAfterimagePass(cx *core.Scope, dev *gpu.Device, opts AfterimagePassOptions) (*AfterimagePass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (opts.Width > maxDim || opts.Height > maxDim) {
		return nil, fmt.Errorf("%w: afterimage dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidPostProcess, opts.Width, opts.Height, maxDim)
	}
	cfg := opts.Config
	if cfg == (AfterimageConfig{}) {
		cfg = DefaultAfterimageConfig()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	colorFmt, err := taaResolveHistoryFormat(dev, opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	targetFmt, err := postResolveOutputFormat(dev, opts.TargetFormat)
	if err != nil {
		return nil, err
	}

	accumMod, err := compileCachedWGSL(afterimageAccumWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile afterimage accum shader: %w", err)
	}
	outMod, err := compileCachedWGSL(afterimageOutWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile afterimage output shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.afterimage"
	}
	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	ringAlign := ((afterimageUniformSize + minAlign - 1) / minAlign) * minAlign

	baseScope := ownedChildScope(cx)
	p := &AfterimagePass{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		label:        label,
		name:         "afterimage",
		accumLbl:     label + ".accum",
		outLbl:       label + ".output",
		accumBGLbl:   label + ".accum.bg",
		outBGLbl:     label + ".output.bg",
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		targetFormat: targetFmt,
		retained:     opts.Retained,
		enabled:      true,
		cfg:          cfg,
		outMod:       outMod,
		ringAlign:    ringAlign,
		ringCap:      afterimageRingDefaultCap,
	}

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: afterimageResourceOwner})

		p.nearestSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".nearest",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.accumLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".accum.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.outLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".output.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.accumPipe, err = createPostPipelineRetained(baseScope, dev, label+".accum.pipe", accumMod, "fs_afterimage_accum", p.accumLayout, colorFmt, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.addPipeline(baseScope, label+".accum.pipe", afterimageResourceOwner)
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if _, err := p.outPipelineFor(dev, targetFmt); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev, opts.Width, opts.Height, false); err != nil {
		_ = p.Close()
		return nil, err
	}
	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *AfterimagePass) initRing(dev *gpu.Device) error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(sc, func() {
		buf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	runInScope(p.baseScope, func() {
		p.ringTrackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: afterimageResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringCursor = 0
	p.ringShadow = make([]byte, total)
	p.ringShadowValid = make([]bool, p.ringCap)
	p.ringShadowEpoch = buf.Epoch()
	return nil
}

func (p *AfterimagePass) allocRingSlot(dev *gpu.Device) (*gpu.Buffer, uint32, int, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() {
		return nil, 0, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: afterimage uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= 256 {
			p.ringCursor = 0
		} else {
			newCap := p.ringCap * 2
			if newCap < afterimageRingDefaultCap {
				newCap = afterimageRingDefaultCap
			}
			newBytes := uint64(newCap) * p.ringAlign
			nextSc := ownedChildScope(p.baseScope)
			var (
				nextBuf *gpu.Buffer
				err     error
			)
			runInScope(nextSc, func() {
				nextBuf, err = dev.CreateBuffer(nextSc, gpu.BufferDesc{
					Label:    p.label + ".ring",
					Size:     newBytes,
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Retained: p.retained,
				})
			})
			if err != nil {
				disposeScope(nextSc)
				return nil, 0, 0, err
			}
			p.retire(afterimageRetired{buf: p.ringBuf, scope: p.ringScope})
			for i := range p.bgCache {
				p.retire(afterimageRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
				p.bgCache[i] = afterimageBGEntry{}
			}
			p.bgCache = p.bgCache[:0]
			p.ringScope = nextSc
			p.ringBuf = nextBuf
			p.ringCap = newCap
			p.ringCursor = 0
			p.ringShadow = make([]byte, newBytes)
			p.ringShadowValid = make([]bool, newCap)
			p.ringShadowEpoch = nextBuf.Epoch()
			updateGPUResource(p.ringTrackID, GPUResource{
				Label: p.label + ".ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: afterimageResourceOwner,
			})
		}
	}
	if ep := p.ringBuf.Epoch(); ep != p.ringShadowEpoch {
		clear(p.ringShadowValid)
		p.ringShadowEpoch = ep
	}
	slot := p.ringCursor
	off := uint32(uint64(slot) * p.ringAlign)
	p.ringCursor++
	return p.ringBuf, off, slot, nil
}

func (p *AfterimagePass) writeRingSlot(dev *gpu.Device, buf *gpu.Buffer, off uint32, slot int, data []byte) {
	base := uint64(slot) * p.ringAlign
	end := base + uint64(len(data))
	if slot < len(p.ringShadowValid) && p.ringShadowValid[slot] && bytes.Equal(p.ringShadow[base:end], data) {
		return
	}
	dev.WriteBuffer(buf, uint64(off), data)
	if slot < len(p.ringShadowValid) && end <= uint64(len(p.ringShadow)) {
		copy(p.ringShadow[base:end], data)
		p.ringShadowValid[slot] = true
	}
}

func (p *AfterimagePass) allocTargets(dev *gpu.Device, w, h uint32, deferOld bool) error {
	nextScope := ownedChildScope(p.baseScope)
	var (
		hist      [2]*gpu.RenderTarget
		nextTrack trackedResourceSet
		err       error
	)
	runInScope(nextScope, func() {
		for i := range 2 {
			lbl := fmt.Sprintf("%s.history.%d", p.label, i)
			hist[i], err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
				Label:       lbl,
				Width:       w,
				Height:      h,
				ColorFormat: p.colorFormat,
				Retained:    p.retained,
			})
			if err != nil {
				return
			}
			nextTrack.addRenderTarget(nextScope, lbl, afterimageResourceOwner, w, h, p.colorFormat, gpu.FormatUndefined, 1)
		}
	})
	if err != nil {
		nextTrack.release()
		_ = postCloseAll(hist[0], hist[1])
		disposeScope(nextScope)
		return err
	}

	if p.historyRT[0] != nil || p.historyRT[1] != nil {
		if deferOld {
			for i := range 2 {
				if p.historyRT[i] != nil {
					p.retire(afterimageRetired{rt: p.historyRT[i]})
				}
			}
			if p.targetScope != nil {
				p.retire(afterimageRetired{scope: p.targetScope})
			}
			p.targetTrack.release()
		} else {
			p.targetTrack.release()
			_ = postCloseAll(p.historyRT[0], p.historyRT[1])
			disposeScope(p.targetScope)
		}
		for i := range p.bgCache {
			p.retire(afterimageRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = afterimageBGEntry{}
		}
		p.bgCache = p.bgCache[:0]
	}

	p.targetScope = nextScope
	p.historyRT = hist
	p.targetTrack = nextTrack
	p.width = w
	p.height = h
	p.historyIdx = 0
	p.hasHistory = false
	return nil
}

func (p *AfterimagePass) outPipelineFor(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.targetFormat
	}
	for i := range p.outPipes {
		if p.outPipes[i].format == dstFmt && p.outPipes[i].pipe.Valid() {
			return p.outPipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".output.pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = createPostPipelineRetained(p.baseScope, dev, pipeLabel, p.outMod, "fs_afterimage_out", p.outLayout, dstFmt, p.retained)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, afterimageResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.outPipes {
		if p.outPipes[i].format == dstFmt {
			untrackGPUResource(p.outPipes[i].trackID)
			if p.outPipes[i].pipe != nil {
				_ = p.outPipes[i].pipe.Close()
			}
			p.outPipes[i] = afterimagePipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.outPipes = append(p.outPipes, afterimagePipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *AfterimagePass) lookupBG(key afterimageBGKey) (*gpu.BindGroup, int) {
	staleIdx := -1
	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			if p.bgCache[i].group.Valid() {
				return p.bgCache[i].group, -1
			}
			return nil, i
		}
		if staleIdx < 0 && !p.bgCache[i].group.Valid() {
			staleIdx = i
		}
	}
	return nil, staleIdx
}

func (p *AfterimagePass) storeBG(dev *gpu.Device, key afterimageBGKey, staleIdx int, label string, layout *gpu.BindGroupLayout, entries []gpu.BindGroupEntry) (*gpu.BindGroup, error) {
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   label,
			Layout:  layout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if staleIdx >= 0 {
		replaced := p.bgCache[staleIdx]
		p.bgCache[staleIdx] = afterimageBGEntry{key: key, group: bg, scope: sc}
		p.retire(afterimageRetired{bg: replaced.group, scope: replaced.scope})
		return bg, nil
	}
	if len(p.bgCache) >= afterimageMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = afterimageBGEntry{key: key, group: bg, scope: sc}
		p.retire(afterimageRetired{bg: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, afterimageBGEntry{key: key, group: bg, scope: sc})
	return bg, nil
}

func (p *AfterimagePass) retire(r afterimageRetired) {
	if r.buf == nil && r.rt == nil && r.bg == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > afterimageMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			_ = closeAfterimageRetired(&p.retired[i])
			p.retired[i] = afterimageRetired{}
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = afterimageRetired{}
		}
		p.retired = p.retired[:rem]
	}
}

func closeAfterimageRetired(r *afterimageRetired) error {
	var err error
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

func (p *AfterimagePass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeAfterimageRetired(&p.retired[i]))
		p.retired[i] = afterimageRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

// Name implements [PostPass].
func (p *AfterimagePass) Name() string {
	if p == nil {
		return "afterimage"
	}
	return p.name
}

// Enabled implements [PostPass].
func (p *AfterimagePass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *AfterimagePass) SetEnabled(enabled bool) {
	if p != nil {
		p.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *AfterimagePass) RequiredInputs() PostInputMask {
	return PostInputNone
}

// OutputColorSpace reports [PostColorSpaceInherit] for [PostComposer].
func (p *AfterimagePass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// BeginFrame resets the dynamic uniform ring cursor and drains deferred GPU retirements.
func (p *AfterimagePass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// Reset clears the accumulated trail immediately so the next frame starts fresh with no prior ghosting.
func (p *AfterimagePass) Reset() {
	if p == nil {
		return
	}
	p.hasHistory = false
}

// SetDevice updates the active device pointer after a retained device-loss restoration.
func (p *AfterimagePass) SetDevice(dev *gpu.Device) {
	if p != nil && dev != nil {
		p.dev = dev
	}
}

// Config returns the current [AfterimageConfig].
func (p *AfterimagePass) Config() AfterimageConfig {
	if p == nil {
		return DefaultAfterimageConfig()
	}
	return p.cfg
}

// SetConfig validates and updates the afterimage configuration.
func (p *AfterimagePass) SetConfig(cfg AfterimageConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: afterimage pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg
	return nil
}

// SetDamp validates and updates the persistence damping factor in [0, 1).
func (p *AfterimagePass) SetDamp(damp float32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: afterimage pass is not valid", ErrInvalidPostProcess)
	}
	next := p.cfg
	next.Damp = damp
	if err := next.Validate(); err != nil {
		return err
	}
	p.cfg = next
	return nil
}

// Width returns the pass width in pixels.
func (p *AfterimagePass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the pass height in pixels.
func (p *AfterimagePass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// HistoryTexture returns the most recently written trail history texture, or nil when closed.
func (p *AfterimagePass) HistoryTexture() *gpu.Texture {
	if p == nil || p.closed || p.historyRT[p.historyIdx] == nil {
		return nil
	}
	return p.historyRT[p.historyIdx].Color
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *AfterimagePass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.ringBuf.Valid() &&
		p.historyRT[0].Valid() && p.historyRT[1].Valid() &&
		p.accumPipe.Valid()
}

// Resize transactionally reallocates ping-pong history render targets for width x height,
// resetting the trail cleanly on dimension change.
func (p *AfterimagePass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: afterimage pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (width > maxDim || height > maxDim) {
		return fmt.Errorf("%w: afterimage dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidPostProcess, width, height, maxDim)
	}
	if p.width == width && p.height == height && p.historyRT[0].Valid() && p.historyRT[1].Valid() {
		return nil
	}
	p.dev = dev
	return p.allocTargets(dev, width, height, true)
}

// Apply updates the exponential persistence trail from srcColor and writes the result to dstColor
// (nil writes to the swapchain). Steady-state calls perform zero heap allocations.
func (p *AfterimagePass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: afterimage pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt := p.targetFormat
	if dstColor != nil {
		if !dstColor.Valid() {
			return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
		}
		dstFmt = dstColor.Desc().Format
	}
	return p.applyTo(dev, rec, srcColor, dstColor, dstFmt)
}

func (p *AfterimagePass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.afterimage")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: afterimage pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: afterimage pass GPU resources are not valid"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := gtaoValidateColorTex("source color", srcColor, p.width, p.height, false); err != nil {
		return err
	}
	if dstColor != nil {
		if err := gtaoValidateColorTex("destination", dstColor, p.width, p.height, true); err != nil {
			return err
		}
		if dstColor == srcColor {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}

	outPipe, err := p.outPipelineFor(dev, dstFmt)
	if err != nil {
		return err
	}

	readIdx := p.historyIdx
	writeIdx := 1 - readIdx
	histRead := p.historyRT[readIdx].Color
	histWrite := p.historyRT[writeIdx].Color
	if p.hasHistory && histRead.Epoch() != p.historyEpoch {
		p.hasHistory = false
	}

	// Pass 1: Accumulate srcColor with damped histRead -> histWrite.
	ringBuf, accumOff, accumSlot, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}
	var hasHistFlag, modeFlag float32
	if p.hasHistory {
		hasHistFlag = 1
	}
	if p.cfg.Mode == AfterimageBlendMix {
		modeFlag = 1
	}
	postPutFloat32(p.uScratch[:], 0, p.cfg.Damp)
	postPutFloat32(p.uScratch[:], 4, hasHistFlag)
	postPutFloat32(p.uScratch[:], 8, modeFlag)
	postPutFloat32(p.uScratch[:], 12, 0)
	p.writeRingSlot(dev, ringBuf, accumOff, accumSlot, p.uScratch[:])

	accumKey := afterimageBGKey{
		tex0: srcColor, ep0: srcColor.Epoch(),
		tex1: histRead, ep1: histRead.Epoch(),
		buf: ringBuf, bufEp: ringBuf.Epoch(),
		kind: 1,
	}
	accumBG, accumStale := p.lookupBG(accumKey)
	if accumBG == nil {
		accumBG, err = p.storeBG(dev, accumKey, accumStale, p.accumBGLbl, p.accumLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: ringBuf, Size: afterimageUniformSize},
			{Binding: 1, Texture: srcColor},
			{Binding: 2, Texture: histRead},
			{Binding: 3, Sampler: p.nearestSamp},
		})
		if err != nil {
			return err
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: histWrite,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass1 := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.accumLbl,
		ColorAttachments: p.colorAtt[:],
	})
	pass1.SetPipeline(p.accumPipe)
	p.dynOff[0] = accumOff
	pass1.SetBindGroup(0, accumBG, p.dynOff[:]...)
	pass1.SetVertexBuffer(0, p.vb, 0)
	pass1.Draw(3, 0)
	pass1.End()

	// Pass 2: Output histWrite -> dstColor (or swapchain) with single-gamma sRGB handling.
	outRingBuf, outOff, outSlot, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}
	var srgbToLin float32
	srcFmt := srcColor.Desc().Format
	if !srcFmt.IsSRGB() && !srcFmt.IsFloat() && dstFmt.IsSRGB() {
		srgbToLin = 1
	}
	postPutFloat32(p.uScratch[:], 0, srgbToLin)
	postPutFloat32(p.uScratch[:], 4, 0)
	postPutFloat32(p.uScratch[:], 8, 0)
	postPutFloat32(p.uScratch[:], 12, 0)
	p.writeRingSlot(dev, outRingBuf, outOff, outSlot, p.uScratch[:])

	outKey := afterimageBGKey{
		tex0: histWrite, ep0: histWrite.Epoch(),
		buf: outRingBuf, bufEp: outRingBuf.Epoch(),
		kind: 2,
	}
	outBG, outStale := p.lookupBG(outKey)
	if outBG == nil {
		outBG, err = p.storeBG(dev, outKey, outStale, p.outBGLbl, p.outLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: outRingBuf, Size: afterimageUniformSize},
			{Binding: 1, Texture: histWrite},
			{Binding: 2, Sampler: p.nearestSamp},
		})
		if err != nil {
			return err
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: dstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass2 := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.outLbl,
		ColorAttachments: p.colorAtt[:],
	})
	pass2.SetPipeline(outPipe)
	p.dynOff[0] = outOff
	pass2.SetBindGroup(0, outBG, p.dynOff[:]...)
	pass2.SetVertexBuffer(0, p.vb, 0)
	pass2.Draw(3, 0)
	pass2.End()

	p.historyIdx = writeIdx
	p.hasHistory = true
	p.historyEpoch = histWrite.Epoch()
	return nil
}

// Execute implements [PostPass] so [AfterimagePass] plugs directly into [PostComposer].
func (p *AfterimagePass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: afterimage pass is not valid", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Width > 0 && ctx.Height > 0 && (ctx.Width != p.width || ctx.Height != p.height) {
		if err := p.Resize(ctx.Device, ctx.Width, ctx.Height); err != nil {
			return err
		}
	}
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = p.targetFormat
		}
	}
	return p.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.DstColor, dstFmt)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *AfterimagePass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	for i := range p.bgCache {
		if p.bgCache[i].group != nil {
			err = errors.Join(err, p.bgCache[i].group.Close())
		}
		disposeScope(p.bgCache[i].scope)
		p.bgCache[i] = afterimageBGEntry{}
	}
	p.bgCache = nil
	for i := range p.outPipes {
		untrackGPUResource(p.outPipes[i].trackID)
		if p.outPipes[i].pipe != nil {
			err = errors.Join(err, p.outPipes[i].pipe.Close())
		}
	}
	p.outPipes = nil
	p.targetTrack.release()
	p.baseTrk.release()
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	err = errors.Join(err, postCloseAll(
		p.historyRT[0], p.historyRT[1],
		p.ringBuf,
		p.accumPipe,
		p.accumLayout, p.outLayout,
		p.nearestSamp, p.vb,
	))
	p.historyRT = [2]*gpu.RenderTarget{}
	p.ringBuf = nil
	p.accumPipe = nil
	p.accumLayout = nil
	p.outLayout = nil
	p.nearestSamp = nil
	p.vb = nil
	disposeScope(p.targetScope)
	p.targetScope = nil
	disposeScope(p.ringScope)
	p.ringScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
