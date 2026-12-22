package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// HalftoneUniformSize is the byte size of the uniform block read by [HalftoneWGSL] (4 vec4<f32> = 64 bytes).
	HalftoneUniformSize = 64
	// DotScreenUniformSize is the byte size of the uniform block read by [DotScreenWGSL] (2 vec4<f32> = 32 bytes).
	DotScreenUniformSize = 32
	// GlitchUniformSize is the byte size of the uniform block read by [GlitchWGSL] (3 vec4<f32> = 48 bytes).
	GlitchUniformSize = 48

	stylizedMaxUniformSize  = 64
	stylizedDefaultRingCap  = 16
	stylizedMaxCachedBGs    = 8
	stylizedMaxUnframedRet  = 32
	stylizedMinHalftoneRad  = 1.0
	stylizedMaxHalftoneRad  = 256.0
	stylizedMinGlitchBlock  = 1.0
	stylizedMaxGlitchBlock  = 512.0
	stylizedMaxChromaticShf = 0.25
)

// ============================================================================
// Shared Zero-Allocation Single-Input Stylized PostPass Base
// ============================================================================

type stylizedPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type stylizedBGEntry struct {
	src   *gpu.Texture
	epoch uint32
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
}

type stylizedRetired struct {
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
	bytes uint64
}

type stylizedBase struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	debugLabel  string
	owner       string
	vertexEntry string
	fragEntry   string
	retained    bool
	enabled     bool
	uniformSize uint64

	shaderMod *gpu.ShaderModule
	sampler   *gpu.Sampler
	layout    *gpu.BindGroupLayout
	pipes     []stylizedPipeEntry

	paramScope   *core.Scope
	paramBuf     *gpu.Buffer
	paramTrackID uint64
	paramAlign   uint64
	paramCap     int
	paramCursor  int
	frameStarted bool

	bgCache        []stylizedBGEntry
	retired        []stylizedRetired
	retiredBytes   uint64
	retiredTrackID uint64

	scratch    [stylizedMaxUniformSize]byte
	slot0Bytes [stylizedMaxUniformSize]byte
	slot0Dev   *gpu.Device
	slot0Buf   *gpu.Buffer
	slot0Epoch uint32
	slot0Valid bool
	dynOff     [1]uint32
	colorAtt   [1]gpu.ColorAttachment
	closed     bool
}

func (b *stylizedBase) init(
	cx *core.Scope,
	dev *gpu.Device,
	label, owner, wgsl, vertexEntry, fragEntry string,
	uniformSize uint64,
	targetFormat gpu.TextureFormat,
	retained bool,
) error {
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if cx != nil && cx.Disposed() {
		return fmt.Errorf("%w: scope is already disposed", ErrInvalidPostProcess)
	}
	mod, err := compileCachedWGSL(wgsl)
	if err != nil {
		return fmt.Errorf("render3d: compile %s shader: %w", label, err)
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((uniformSize + align - 1) / align) * align

	baseScope := postChildScope(cx)
	paramScope := postChildScope(baseScope)

	b.cx = cx
	b.baseScope = baseScope
	b.dev = dev
	b.label = label
	b.debugLabel = "render3d.post." + label
	b.owner = owner
	b.vertexEntry = vertexEntry
	b.fragEntry = fragEntry
	b.retained = retained
	b.enabled = true
	b.uniformSize = uniformSize
	b.shaderMod = mod
	b.paramScope = paramScope
	b.paramAlign = align
	b.paramCap = stylizedDefaultRingCap

	postRunInScope(baseScope, func() {
		b.sampler, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     label + ".sampler",
			MinFilter: gpu.FilterLinear,
			MagFilter: gpu.FilterLinear,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  retained,
		})
	})
	if err != nil {
		_ = b.close()
		return err
	}

	postRunInScope(baseScope, func() {
		b.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		_ = b.close()
		return err
	}

	paramBytes := uint64(b.paramCap) * b.paramAlign
	postRunInScope(paramScope, func() {
		b.paramBuf, err = dev.CreateBuffer(paramScope, gpu.BufferDesc{
			Label:    label + ".params",
			Size:     paramBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: retained,
		})
	})
	if err != nil {
		_ = b.close()
		return err
	}
	postRunInScope(baseScope, func() {
		b.paramTrackID = trackGPUResource(baseScope, GPUResource{
			Label: label + ".params",
			Kind:  GPUResourceBuffer,
			Bytes: paramBytes,
			Owner: owner,
		})
	})

	if targetFormat != gpu.FormatUndefined {
		if _, err := b.pipelineForFormat(dev, targetFormat); err != nil {
			_ = b.close()
			return err
		}
	}

	if baseScope != nil {
		postRunInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = b.close()
			})
		})
	}
	return nil
}

func (b *stylizedBase) valid() bool {
	return !b.closed && b.dev != nil && !b.dev.IsLost() && b.sampler.Valid() && b.layout.Valid() && b.paramBuf.Valid()
}

func (b *stylizedBase) beginFrame() {
	if b.closed {
		return
	}
	b.frameStarted = true
	b.paramCursor = 0
	_ = b.drainRetired()
}

func (b *stylizedBase) pipelineForFormat(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = dev.SurfaceFormat()
		if dstFmt == gpu.FormatUndefined {
			dstFmt = gpu.FormatRGBA8Unorm
		}
	}
	for i := range b.pipes {
		if b.pipes[i].format == dstFmt && b.pipes[i].pipe.Valid() {
			return b.pipes[i].pipe, nil
		}
	}
	pipeLabel := b.label + ".pipeline." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	postRunInScope(b.baseScope, func() {
		pipe, err = dev.CreatePipeline(b.baseScope, gpu.PipelineDesc{
			Label:       pipeLabel,
			Vertex:      gpu.ShaderStage{Module: b.shaderMod, EntryPoint: b.vertexEntry},
			Fragment:    gpu.ShaderStage{Module: b.shaderMod, EntryPoint: b.fragEntry},
			Layouts:     []*gpu.BindGroupLayout{b.layout},
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:     []gpu.ColorTargetState{{Format: dstFmt, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    b.retained,
		})
		if err == nil {
			trackID = trackGPUPipeline(b.baseScope, pipeLabel, b.owner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range b.pipes {
		if b.pipes[i].format == dstFmt {
			untrackGPUResource(b.pipes[i].trackID)
			b.pipes[i] = stylizedPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	b.pipes = append(b.pipes, stylizedPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (b *stylizedBase) allocUniformSlot(dev *gpu.Device) (uint32, error) {
	if b.paramCursor >= b.paramCap {
		if !b.frameStarted && b.paramCap >= 256 {
			b.paramCursor = 0
		} else {
			if err := b.growParamRing(dev); err != nil {
				return 0, err
			}
		}
	}
	off := uint32(uint64(b.paramCursor) * b.paramAlign)
	b.paramCursor++
	return off, nil
}

func (b *stylizedBase) growParamRing(dev *gpu.Device) error {
	newCap := b.paramCap * 2
	if newCap < stylizedDefaultRingCap {
		newCap = stylizedDefaultRingCap
	}
	newBytes := uint64(newCap) * b.paramAlign
	nextScope := postChildScope(b.baseScope)
	var (
		nextBuf *gpu.Buffer
		err     error
	)
	postRunInScope(nextScope, func() {
		nextBuf, err = dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    b.label + ".params",
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: b.retained,
		})
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	oldBytes := uint64(b.paramCap) * b.paramAlign
	b.retireResource(stylizedRetired{buf: b.paramBuf, scope: b.paramScope, bytes: oldBytes})
	for i := range b.bgCache {
		b.retireResource(stylizedRetired{group: b.bgCache[i].group, scope: b.bgCache[i].scope})
		b.bgCache[i] = stylizedBGEntry{}
	}
	b.bgCache = b.bgCache[:0]

	b.paramScope = nextScope
	b.paramBuf = nextBuf
	b.paramCap = newCap
	b.paramCursor = 0
	updateGPUResource(b.paramTrackID, GPUResource{
		Label: b.label + ".params",
		Kind:  GPUResourceBuffer,
		Bytes: newBytes,
		Owner: b.owner,
	})
	return nil
}

func (b *stylizedBase) bindGroupFor(dev *gpu.Device, src *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := src.Epoch()
	for i := range b.bgCache {
		e := &b.bgCache[i]
		if e.src == src && e.epoch == epoch && e.buf == b.paramBuf && e.group.Valid() {
			return e.group, nil
		}
	}
	bgScope := postChildScope(b.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	postRunInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  b.label + ".bg",
			Layout: b.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: b.paramBuf, Size: b.uniformSize},
				{Binding: 1, Texture: src},
				{Binding: 2, Sampler: b.sampler},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	for i := range b.bgCache {
		if b.bgCache[i].src == src {
			b.retireResource(stylizedRetired{group: b.bgCache[i].group, scope: b.bgCache[i].scope})
			b.bgCache[i] = stylizedBGEntry{src: src, epoch: epoch, buf: b.paramBuf, group: bg, scope: bgScope}
			return bg, nil
		}
	}
	if len(b.bgCache) >= stylizedMaxCachedBGs {
		evicted := b.bgCache[0]
		copy(b.bgCache, b.bgCache[1:])
		b.bgCache[len(b.bgCache)-1] = stylizedBGEntry{src: src, epoch: epoch, buf: b.paramBuf, group: bg, scope: bgScope}
		b.retireResource(stylizedRetired{group: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	b.bgCache = append(b.bgCache, stylizedBGEntry{src: src, epoch: epoch, buf: b.paramBuf, group: bg, scope: bgScope})
	return bg, nil
}

func (b *stylizedBase) retireResource(r stylizedRetired) {
	if r.buf == nil && r.group == nil && r.scope == nil {
		return
	}
	b.retired = append(b.retired, r)
	if r.bytes > 0 {
		b.retiredBytes += r.bytes
		if b.retiredTrackID == 0 {
			postRunInScope(b.baseScope, func() {
				b.retiredTrackID = trackGPUResource(b.baseScope, GPUResource{
					Label: b.label + ".retired",
					Kind:  GPUResourceBuffer,
					Bytes: b.retiredBytes,
					Owner: b.owner,
				})
			})
		} else {
			updateGPUResource(b.retiredTrackID, GPUResource{
				Label: b.label + ".retired",
				Kind:  GPUResourceBuffer,
				Bytes: b.retiredBytes,
				Owner: b.owner,
			})
		}
	}
	if !b.frameStarted && len(b.retired) > stylizedMaxUnframedRet {
		drain := len(b.retired) / 2
		for i := range drain {
			b.closeRetiredEntry(b.retired[i])
		}
		rem := copy(b.retired, b.retired[drain:])
		for i := rem; i < len(b.retired); i++ {
			b.retired[i] = stylizedRetired{}
		}
		b.retired = b.retired[:rem]
		b.syncRetiredTracking()
	}
}

func (b *stylizedBase) closeRetiredEntry(r stylizedRetired) error {
	var err error
	if r.group != nil {
		err = errors.Join(err, r.group.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	if r.bytes > 0 {
		if r.bytes >= b.retiredBytes {
			b.retiredBytes = 0
		} else {
			b.retiredBytes -= r.bytes
		}
	}
	return err
}

func (b *stylizedBase) syncRetiredTracking() {
	if b.retiredTrackID == 0 {
		return
	}
	if b.retiredBytes == 0 {
		untrackGPUResource(b.retiredTrackID)
		b.retiredTrackID = 0
		return
	}
	updateGPUResource(b.retiredTrackID, GPUResource{
		Label: b.label + ".retired",
		Kind:  GPUResourceBuffer,
		Bytes: b.retiredBytes,
		Owner: b.owner,
	})
}

func (b *stylizedBase) drainRetired() error {
	var err error
	for i := range b.retired {
		err = errors.Join(err, b.closeRetiredEntry(b.retired[i]))
		b.retired[i] = stylizedRetired{}
	}
	b.retired = b.retired[:0]
	b.retiredBytes = 0
	b.syncRetiredTracking()
	return err
}

func (b *stylizedBase) recordDraw(
	rec RenderPassRecorder,
	ctx *PostContext,
	encode func(encodeLinearForSRGB, isFloatDst bool),
) error {
	if b.closed {
		return fmt.Errorf("%w: %s pass is not valid", ErrInvalidPostProcess, b.label)
	}
	if ctx == nil || ctx.Device == nil || ctx.Device.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := validatePostColorInput("source color", ctx.SrcColor); err != nil {
		return err
	}
	if err := validatePostColorOutput("destination", ctx.DstColor); err != nil {
		return err
	}
	if ctx.DstColor != nil && ctx.DstColor == ctx.SrcColor {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	if !b.valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: " + b.label + " pass GPU resources are not valid"}
	}

	dev := ctx.Device
	b.dev = dev
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = dev.SurfaceFormat()
			if dstFmt == gpu.FormatUndefined {
				dstFmt = gpu.FormatRGBA8Unorm
			}
		}
	}
	pipe, err := b.pipelineForFormat(dev, dstFmt)
	if err != nil {
		return err
	}
	off, err := b.allocUniformSlot(dev)
	if err != nil {
		return err
	}
	bg, err := b.bindGroupFor(dev, ctx.SrcColor)
	if err != nil {
		return err
	}

	srcFmt := ctx.SrcColor.Desc().Format
	encodeLinearForSRGB := dstFmt.IsSRGB() && !srcFmt.IsSRGB() && !srcFmt.IsFloat()
	encode(encodeLinearForSRGB, dstFmt.IsFloat())

	n := int(b.uniformSize)
	epoch := dev.Epoch()
	if off != 0 || !b.slot0Valid || b.slot0Dev != dev || b.slot0Buf != b.paramBuf || b.slot0Epoch != epoch || !bytesEqual(b.slot0Bytes[:n], b.scratch[:n]) {
		dev.WriteBuffer(b.paramBuf, uint64(off), b.scratch[:n])
		if off == 0 {
			copy(b.slot0Bytes[:n], b.scratch[:n])
			b.slot0Dev = dev
			b.slot0Buf = b.paramBuf
			b.slot0Epoch = epoch
			b.slot0Valid = true
		}
	}

	b.colorAtt[0] = gpu.ColorAttachment{
		Texture: ctx.DstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            b.label,
		ColorAttachments: b.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin %s render pass", ErrInvalidPostProcess, b.label)
	}
	pushPassDebugGroup(pass, b.debugLabel)
	pass.SetPipeline(pipe)
	b.dynOff[0] = off
	pass.SetBindGroup(0, bg, b.dynOff[:]...)
	pass.Draw(3, 0)
	popPassDebugGroup(pass)
	pass.End()
	return nil
}

func (b *stylizedBase) standaloneContext(dev *gpu.Device, srcColor, dstColor *gpu.Texture) PostContext {
	var outFmt gpu.TextureFormat
	var w, h uint32
	if srcColor != nil {
		d := srcColor.Desc()
		w, h = d.Width, d.Height
	}
	if dstColor != nil {
		outFmt = dstColor.Desc().Format
	} else if dev != nil {
		outFmt = dev.SurfaceFormat()
	}
	return PostContext{
		Device:       dev,
		SrcColor:     srcColor,
		DstColor:     dstColor,
		SceneColor:   srcColor,
		Width:        w,
		Height:       h,
		OutputFormat: outFmt,
	}
}

func (b *stylizedBase) close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	var err error
	err = errors.Join(err, b.drainRetired())
	for i := range b.bgCache {
		if b.bgCache[i].group != nil {
			err = errors.Join(err, b.bgCache[i].group.Close())
		}
		disposeScope(b.bgCache[i].scope)
		b.bgCache[i] = stylizedBGEntry{}
	}
	b.bgCache = nil
	for i := range b.pipes {
		untrackGPUResource(b.pipes[i].trackID)
		if b.pipes[i].pipe != nil {
			err = errors.Join(err, b.pipes[i].pipe.Close())
		}
	}
	b.pipes = nil
	untrackGPUResource(b.paramTrackID)
	b.paramTrackID = 0
	if b.paramBuf != nil {
		err = errors.Join(err, b.paramBuf.Close())
		b.paramBuf = nil
	}
	disposeScope(b.paramScope)
	b.paramScope = nil
	if b.layout != nil {
		err = errors.Join(err, b.layout.Close())
		b.layout = nil
	}
	if b.sampler != nil {
		err = errors.Join(err, b.sampler.Close())
		b.sampler = nil
	}
	disposeScope(b.baseScope)
	b.baseScope = nil
	return err
}

func stylizedSplitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// ============================================================================
// HalftonePass (RGB / CMYK / Greyscale Print Rosette Halftone)
// ============================================================================

// HalftoneShape selects the geometric dot primitive rendered inside each halftone cell.
type HalftoneShape uint8

const (
	// HalftoneDot renders circular halftone dots.
	HalftoneDot HalftoneShape = iota
	// HalftoneEllipse renders elongated elliptical halftone dots.
	HalftoneEllipse
	// HalftoneLine renders parallel halftone lines.
	HalftoneLine
	// HalftoneSquare renders square halftone cells.
	HalftoneSquare
)

// HalftoneBlendMode selects how [HalftonePass] blends the halftone pattern with the source color.
type HalftoneBlendMode uint8

const (
	// HalftoneBlendLinear interpolates directly between source and halftone color.
	HalftoneBlendLinear HalftoneBlendMode = iota
	// HalftoneBlendMultiply blends toward src * halftone.
	HalftoneBlendMultiply
	// HalftoneBlendAdd blends toward src + halftone.
	HalftoneBlendAdd
	// HalftoneBlendLighter blends toward max(src, halftone).
	HalftoneBlendLighter
	// HalftoneBlendDarker blends toward min(src, halftone).
	HalftoneBlendDarker
)

// HalftoneConfig configures [HalftonePass] (RGB, CMYK, or greyscale rotated halftone screens).
type HalftoneConfig struct {
	// Shape selects the dot primitive ([HalftoneDot], [HalftoneEllipse], [HalftoneLine], [HalftoneSquare]).
	Shape HalftoneShape
	// Radius is the halftone grid cell size in pixels (0 defaults to 4.0; clamped to [1, 256]).
	Radius float32
	// RotateR, RotateG, RotateB set the per-channel screen rotation angles in radians (forming
	// print rosettes; used as C, M, Y angles when CMYK is true, with K fixed at 45 degrees).
	RotateR float32
	RotateG float32
	RotateB float32
	// Scatter applies deterministic per-cell positional jitter in [0, 1].
	Scatter float32
	// Blending controls the effect blend factor over the source color in [0, 1] (0 = source only,
	// 1 = full halftone).
	Blending float32
	// BlendingMode chooses how halftone color combines with the source color.
	BlendingMode HalftoneBlendMode
	// Greyscale renders a single monochrome luminance halftone screen.
	Greyscale bool
	// CMYK renders a 4-channel subtractive print rosette (Cyan, Magenta, Yellow, Key/Black).
	// Ignored when Greyscale is true.
	CMYK bool
	// Seed selects the deterministic scatter jitter pattern.
	Seed uint64
}

// DefaultHalftoneConfig returns a classic print halftone configuration with rosette screen angles.
func DefaultHalftoneConfig() HalftoneConfig {
	return HalftoneConfig{
		Shape:        HalftoneDot,
		Radius:       4.0,
		RotateR:      math3d.DegToRad(15),
		RotateG:      math3d.DegToRad(75),
		RotateB:      0,
		Scatter:      0,
		Blending:     1.0,
		BlendingMode: HalftoneBlendLinear,
	}
}

// Validate checks that all numeric and enum fields of c are finite and within valid bounds.
// Errors wrap [ErrInvalidPostProcess].
func (c HalftoneConfig) Validate() error {
	if c.Shape > HalftoneSquare {
		return fmt.Errorf("%w: halftone Shape %d is invalid", ErrInvalidPostProcess, c.Shape)
	}
	if c.BlendingMode > HalftoneBlendDarker {
		return fmt.Errorf("%w: halftone BlendingMode %d is invalid", ErrInvalidPostProcess, c.BlendingMode)
	}
	if !finite(c.Radius) || c.Radius < 0 {
		return fmt.Errorf("%w: halftone Radius %v must be finite and >= 0", ErrInvalidPostProcess, c.Radius)
	}
	if !finite(c.RotateR) || !finite(c.RotateG) || !finite(c.RotateB) {
		return fmt.Errorf("%w: halftone rotation angles (%v, %v, %v) must be finite", ErrInvalidPostProcess, c.RotateR, c.RotateG, c.RotateB)
	}
	if !finite(c.Scatter) || c.Scatter < 0 || c.Scatter > 1 {
		return fmt.Errorf("%w: halftone Scatter %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.Scatter)
	}
	if !finite(c.Blending) || c.Blending < 0 || c.Blending > 1 {
		return fmt.Errorf("%w: halftone Blending %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.Blending)
	}
	return nil
}

func (c HalftoneConfig) normalized() HalftoneConfig {
	if c.Radius <= 0 {
		c.Radius = 4.0
	} else if c.Radius < stylizedMinHalftoneRad {
		c.Radius = stylizedMinHalftoneRad
	} else if c.Radius > stylizedMaxHalftoneRad {
		c.Radius = stylizedMaxHalftoneRad
	}
	c.Scatter = clamp01(c.Scatter)
	c.Blending = clamp01(c.Blending)
	return c
}

// HalftoneWGSL is the portable fullscreen WGSL shader used by [HalftonePass].
const HalftoneWGSL = `struct HalftoneParams {
	params0: vec4<f32>, // x=radius, y=scatter, z=blending, w=shape
	angles: vec4<f32>,  // x=rot_r, y=rot_g, z=rot_b, w=rot_k
	flags: vec4<f32>,   // x=blend_mode, y=greyscale, z=cmyk, w=encode_linear_for_srgb
	extra: vec4<f32>,   // x=seed0, y=seed1, z=is_float_dst, w=0
}

@group(0) @binding(0) var<uniform> u: HalftoneParams;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

struct StylizedVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_halftone(@builtin(vertex_index) vid: u32) -> StylizedVertexOut {
	var out: StylizedVertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

fn ht_mod(x: f32, m: f32) -> f32 {
	return x - m * floor(x / m);
}

fn ht_mix(h_in: f32) -> f32 {
	var h = ht_mod(h_in * 1669.0 + 1013.0, 4096.0);
	let hi = floor(h / 64.0);
	let lo = h - hi * 64.0;
	let nlo = ht_mod(hi + lo * lo * 7.0 + lo * 19.0 + 11.0, 64.0);
	return lo * 64.0 + nlo;
}

fn ht_hash2(cell: vec2<f32>, ch: f32) -> vec2<f32> {
	let cx = ht_mod(cell.x, 4096.0);
	let cy = ht_mod(cell.y, 4096.0);
	var h1 = ht_mix(cx);
	h1 = ht_mix(ht_mod(h1 + cy + u.extra.x + ch * 17.0, 4096.0));
	var h2 = ht_mix(ht_mod(h1 + u.extra.y + 311.0, 4096.0));
	return vec2<f32>((h1 + 0.5) / 4096.0 - 0.5, (h2 + 0.5) / 4096.0 - 0.5);
}

fn ht_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn ht_rot(p: vec2<f32>, ang: f32) -> vec2<f32> {
	let c = cos(ang);
	let s = sin(ang);
	return vec2<f32>(c * p.x - s * p.y, s * p.x + c * p.y);
}

fn ht_shape_dist(local: vec2<f32>, shape: f32) -> f32 {
	if (shape < 0.5) {
		return length(local);
	}
	if (shape < 1.5) {
		return length(vec2<f32>(local.x * 0.72, local.y * 1.38));
	}
	if (shape < 2.5) {
		return abs(local.y);
	}
	return max(abs(local.x), abs(local.y));
}

fn ht_channel_value(col: vec3<f32>, kind: u32) -> f32 {
	let rgb = clamp(col, vec3<f32>(0.0), vec3<f32>(1.0));
	if (kind == 0u) {
		return rgb.r;
	}
	if (kind == 1u) {
		return rgb.g;
	}
	if (kind == 2u) {
		return rgb.b;
	}
	if (kind == 3u) {
		return dot(rgb, vec3<f32>(0.2126, 0.7152, 0.0722));
	}
	let k = 1.0 - max(rgb.r, max(rgb.g, rgb.b));
	if (kind == 7u) {
		return k;
	}
	if (k >= 0.9999) {
		return 0.0;
	}
	let inv_k = 1.0 / max(1.0 - k, 1e-4);
	if (kind == 4u) {
		return clamp((1.0 - rgb.r - k) * inv_k, 0.0, 1.0);
	}
	if (kind == 5u) {
		return clamp((1.0 - rgb.g - k) * inv_k, 0.0, 1.0);
	}
	return clamp((1.0 - rgb.b - k) * inv_k, 0.0, 1.0);
}

fn ht_coverage(val: f32, d: f32, cell_size: f32, shape: f32) -> f32 {
	let v = clamp(val, 0.0, 1.0);
	if (v <= 0.0001) {
		return 0.0;
	}
	if (v >= 0.9999) {
		return 1.0;
	}
	var r: f32;
	if (shape < 0.5) {
		r = 0.70710678 * sqrt(v);
	} else if (shape < 1.5) {
		r = 0.7782673 * sqrt(v);
	} else if (shape < 2.5) {
		r = 0.5 * v;
	} else {
		r = 0.5 * sqrt(v);
	}
	let aa = clamp(0.75 / max(cell_size, 1.0), 0.01, 0.2);
	return 1.0 - smoothstep(r - aa, r + aa, d);
}

fn ht_eval_cell_cov(q: vec2<f32>, cell_id: vec2<f32>, center: vec2<f32>, size: vec2<f32>, ang: f32, ch: f32, kind: u32) -> f32 {
	let cell_size = max(u.params0.x, 1.0);
	var c_pos = cell_id + vec2<f32>(0.5, 0.5);
	if (u.params0.y > 0.0) {
		c_pos = c_pos + ht_hash2(cell_id, ch) * u.params0.y * 0.45;
	}
	let local = (q / cell_size) - c_pos;
	let sample_p = ht_rot(c_pos * cell_size, -ang) + center;
	let sample_uv = clamp(sample_p / size, vec2<f32>(0.0), vec2<f32>(1.0));
	let col = textureSampleLevel(src_tex, src_samp, sample_uv, 0.0).rgb;
	let val = ht_channel_value(col, kind);
	let d = ht_shape_dist(local, u.params0.w);
	return ht_coverage(val, d, cell_size, u.params0.w);
}

fn ht_eval_screen(p: vec2<f32>, center: vec2<f32>, size: vec2<f32>, ang: f32, ch: f32, kind: u32) -> f32 {
	let cell_size = max(u.params0.x, 1.0);
	let q = ht_rot(p - center, ang);
	let base_id = floor(q / cell_size);
	if (u.params0.y <= 0.0) {
		return ht_eval_cell_cov(q, base_id, center, size, ang, ch, kind);
	}
	// Evaluate 3x3 neighborhood when scatter > 0 so jittered dots never clip at cell borders.
	var best = 0.0;
	for (var oy: i32 = -1; oy <= 1; oy = oy + 1) {
		for (var ox: i32 = -1; ox <= 1; ox = ox + 1) {
			let cid = base_id + vec2<f32>(f32(ox), f32(oy));
			best = max(best, ht_eval_cell_cov(q, cid, center, size, ang, ch, kind));
		}
	}
	return best;
}

@fragment
fn fs_halftone(in: StylizedVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src_tex);
	let size = vec2<f32>(max(f32(dims.x), 1.0), max(f32(dims.y), 1.0));
	let src = textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
	let blending = clamp(u.params0.z, 0.0, 1.0);

	var out_rgb = src.rgb;
	if (blending > 0.0) {
		let p = in.uv * size;
		let center = size * 0.5;
		var ht_rgb = vec3<f32>(0.0);

		if (u.flags.y > 0.5) {
			let cov = ht_eval_screen(p, center, size, u.angles.x, 0.0, 3u);
			ht_rgb = vec3<f32>(cov, cov, cov);
		} else if (u.flags.z > 0.5) {
			let c_dot = ht_eval_screen(p, center, size, u.angles.x, 0.0, 4u);
			let m_dot = ht_eval_screen(p, center, size, u.angles.y, 1.0, 5u);
			let y_dot = ht_eval_screen(p, center, size, u.angles.z, 2.0, 6u);
			let k_dot = ht_eval_screen(p, center, size, u.angles.w, 3.0, 7u);
			ht_rgb = (vec3<f32>(1.0) - vec3<f32>(c_dot, m_dot, y_dot)) * (1.0 - k_dot);
		} else {
			ht_rgb = vec3<f32>(
				ht_eval_screen(p, center, size, u.angles.x, 0.0, 0u),
				ht_eval_screen(p, center, size, u.angles.y, 1.0, 1u),
				ht_eval_screen(p, center, size, u.angles.z, 2.0, 2u),
			);
		}

		let mode = u.flags.x;
		var target_rgb = ht_rgb;
		if (mode >= 0.5 && mode < 1.5) {
			target_rgb = src.rgb * ht_rgb;
		} else if (mode >= 1.5 && mode < 2.5) {
			target_rgb = src.rgb + ht_rgb;
		} else if (mode >= 2.5 && mode < 3.5) {
			target_rgb = max(src.rgb, ht_rgb);
		} else if (mode >= 3.5) {
			target_rgb = min(src.rgb, ht_rgb);
		}
		out_rgb = mix(src.rgb, target_rgb, blending);
	}

	out_rgb = max(out_rgb, vec3<f32>(0.0));
	if (u.extra.z < 0.5) {
		out_rgb = clamp(out_rgb, vec3<f32>(0.0), vec3<f32>(1.0));
	}

	if (u.flags.w > 0.5) {
		if (src.a > 0.0) {
			let a = clamp(src.a, 0.0, 1.0);
			let straight = clamp(out_rgb / max(src.a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
			let lin = vec3<f32>(
				ht_srgb_to_linear(straight.r),
				ht_srgb_to_linear(straight.g),
				ht_srgb_to_linear(straight.b),
			);
			return vec4<f32>(lin * a, a);
		}
		let lin = vec3<f32>(
			ht_srgb_to_linear(out_rgb.r),
			ht_srgb_to_linear(out_rgb.g),
			ht_srgb_to_linear(out_rgb.b),
		);
		return vec4<f32>(lin, 0.0);
	}
	return vec4<f32>(out_rgb, src.a);
}
`

// HalftonePassOptions configures [NewHalftonePass].
type HalftonePassOptions struct {
	// Label names GPU resources and debug groups (defaults to "halftone").
	Label string
	// TargetFormat optionally pre-warms the render pipeline for this output format.
	TargetFormat gpu.TextureFormat
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config sets the initial halftone parameters.
	Config HalftoneConfig
}

// HalftonePass renders rotated RGB, CMYK, or greyscale halftone screens natively on the GPU.
// It implements [PostPass] for [PostComposer] and also supports standalone execution via [Apply].
type HalftonePass struct {
	base stylizedBase
	cfg  HalftoneConfig
}

// NewHalftonePass creates a scope-owned [HalftonePass] on dev.
func NewHalftonePass(cx *core.Scope, dev *gpu.Device, opts HalftonePassOptions) (*HalftonePass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is already disposed", ErrInvalidPostProcess)
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "halftone"
	}
	p := &HalftonePass{
		cfg: opts.Config.normalized(),
	}
	if err := p.base.init(cx, dev, label, "post_halftone", HalftoneWGSL, "vs_halftone", "fs_halftone", HalftoneUniformSize, opts.TargetFormat, opts.Retained); err != nil {
		return nil, err
	}
	return p, nil
}

// Name implements [PostPass].
func (p *HalftonePass) Name() string {
	if p == nil {
		return "halftone"
	}
	return p.base.label
}

// Enabled implements [PostPass].
func (p *HalftonePass) Enabled() bool {
	return p != nil && !p.base.closed && p.base.enabled
}

// SetEnabled implements [PostPass].
func (p *HalftonePass) SetEnabled(enabled bool) {
	if p != nil {
		p.base.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *HalftonePass) RequiredInputs() PostInputMask {
	return PostInputNone
}

// OutputColorSpace preserves the incoming HDR or LDR space inside [PostComposer].
func (p *HalftonePass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// Resize validates w and h (HalftonePass reads source dimensions dynamically in WGSL).
func (p *HalftonePass) Resize(_ *gpu.Device, w, h uint32) error {
	if p == nil || p.base.closed {
		return fmt.Errorf("%w: halftone pass is not valid", ErrInvalidPostProcess)
	}
	return postValidateSize(w, h)
}

// Config returns the active normalized [HalftoneConfig].
func (p *HalftonePass) Config() HalftoneConfig {
	if p == nil {
		return HalftoneConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the halftone settings with zero allocations.
func (p *HalftonePass) SetConfig(cfg HalftoneConfig) error {
	if p == nil || p.base.closed {
		return fmt.Errorf("%w: halftone pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Valid reports whether p's core GPU resources are open and live.
func (p *HalftonePass) Valid() bool {
	return p != nil && p.base.valid()
}

// BeginFrame resets the dynamic uniform ring cursor and releases deferred retired resources.
func (p *HalftonePass) BeginFrame() {
	if p != nil {
		p.base.beginFrame()
	}
}

// Execute implements [PostPass].
func (p *HalftonePass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil {
		return fmt.Errorf("%w: halftone pass is not valid", ErrInvalidPostProcess)
	}
	return p.base.recordDraw(rec, ctx, func(encodeLinearForSRGB, isFloatDst bool) {
		c := p.cfg
		var greyF, cmykF, srgbF, floatDstF float32
		if c.Greyscale {
			greyF = 1
		}
		if c.CMYK {
			cmykF = 1
		}
		if encodeLinearForSRGB {
			srgbF = 1
		}
		if isFloatDst {
			floatDstF = 1
		}
		h := stylizedSplitMix64(c.Seed + 0x51a7)
		seed0 := float32(h & 0xfff)
		seed1 := float32((h >> 12) & 0xfff)
		vals := [16]float32{
			c.Radius, c.Scatter, c.Blending, float32(c.Shape),
			c.RotateR, c.RotateG, c.RotateB, math3d.DegToRad(45),
			float32(c.BlendingMode), greyF, cmykF, srgbF,
			seed0, seed1, floatDstF, 0,
		}
		for i, v := range vals {
			binary.LittleEndian.PutUint32(p.base.scratch[i*4:], math.Float32bits(v))
		}
	})
}

// Apply runs [HalftonePass] standalone from srcColor into dstColor (or swapchain when nil).
func (p *HalftonePass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	if p == nil {
		return fmt.Errorf("%w: halftone pass is not valid", ErrInvalidPostProcess)
	}
	ctx := p.base.standaloneContext(dev, srcColor, dstColor)
	return p.Execute(rec, &ctx)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *HalftonePass) Close() error {
	if p == nil {
		return nil
	}
	return p.base.close()
}

// ============================================================================
// DotScreenPass (Classic Angled Monochrome Halftone Dot Screen)
// ============================================================================

// DotScreenConfig configures [DotScreenPass].
type DotScreenConfig struct {
	// Center is the normalized pattern origin in [0, 1]^2 ((0, 0) defaults to (0.5, 0.5)).
	Center math3d.Vec2
	// Angle is the halftone dot screen rotation angle in radians (default 1.57).
	Angle float32
	// Scale controls dot pattern frequency (0 defaults to 1.0; higher values create finer dots).
	Scale float32
	// Intensity blends the monochrome dot screen over the source color in [0, 1]
	// (0 = source only, 1 = full dot screen).
	Intensity float32
}

// DefaultDotScreenConfig returns the classic angled monochrome dot-screen parameters.
func DefaultDotScreenConfig() DotScreenConfig {
	return DotScreenConfig{
		Center:    math3d.Vec2{X: 0.5, Y: 0.5},
		Angle:     1.57,
		Scale:     1.0,
		Intensity: 1.0,
	}
}

// Validate checks that all fields of c are finite and within valid bounds.
// Errors wrap [ErrInvalidPostProcess].
func (c DotScreenConfig) Validate() error {
	if !finite(c.Center.X) || !finite(c.Center.Y) {
		return fmt.Errorf("%w: dot screen Center %v must be finite", ErrInvalidPostProcess, c.Center)
	}
	if !finite(c.Angle) {
		return fmt.Errorf("%w: dot screen Angle %v must be finite", ErrInvalidPostProcess, c.Angle)
	}
	if !finite(c.Scale) || c.Scale < 0 {
		return fmt.Errorf("%w: dot screen Scale %v must be finite and >= 0", ErrInvalidPostProcess, c.Scale)
	}
	if !finite(c.Intensity) || c.Intensity < 0 || c.Intensity > 1 {
		return fmt.Errorf("%w: dot screen Intensity %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.Intensity)
	}
	return nil
}

func (c DotScreenConfig) normalized() DotScreenConfig {
	if c.Center.X == 0 && c.Center.Y == 0 {
		c.Center = math3d.Vec2{X: 0.5, Y: 0.5}
	}
	if c.Scale <= 0 {
		c.Scale = 1.0
	}
	c.Intensity = clamp01(c.Intensity)
	return c
}

// DotScreenWGSL is the portable fullscreen WGSL shader used by [DotScreenPass].
const DotScreenWGSL = `struct DotScreenParams {
	params0: vec4<f32>, // x=center_x, y=center_y, z=angle, w=scale
	params1: vec4<f32>, // x=intensity, y=encode_linear_for_srgb, z=is_float_dst, w=0
}

@group(0) @binding(0) var<uniform> u: DotScreenParams;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

struct DotVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_dot_screen(@builtin(vertex_index) vid: u32) -> DotVertexOut {
	var out: DotVertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

fn ds_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_dot_screen(in: DotVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src_tex);
	let size = vec2<f32>(max(f32(dims.x), 1.0), max(f32(dims.y), 1.0));
	let src = textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
	let intensity = clamp(u.params1.x, 0.0, 1.0);

	var out_rgb = src.rgb;
	if (intensity > 0.0) {
		let s = sin(u.params0.z);
		let c_ang = cos(u.params0.z);
		let tex = (in.uv - u.params0.xy) * size;
		let pt = vec2<f32>(c_ang * tex.x - s * tex.y, s * tex.x + c_ang * tex.y) * u.params0.w;
		let pattern = (sin(pt.x) * sin(pt.y)) * 4.0;
		let avg = (src.r + src.g + src.b) / 3.0;
		let dot_val = clamp(avg * 10.0 - 5.0 + pattern, 0.0, 1.0);
		out_rgb = mix(src.rgb, vec3<f32>(dot_val, dot_val, dot_val), intensity);
	}

	out_rgb = max(out_rgb, vec3<f32>(0.0));
	if (u.params1.z < 0.5) {
		out_rgb = clamp(out_rgb, vec3<f32>(0.0), vec3<f32>(1.0));
	}

	if (u.params1.y > 0.5) {
		if (src.a > 0.0) {
			let a = clamp(src.a, 0.0, 1.0);
			let straight = clamp(out_rgb / max(src.a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
			let lin = vec3<f32>(
				ds_srgb_to_linear(straight.r),
				ds_srgb_to_linear(straight.g),
				ds_srgb_to_linear(straight.b),
			);
			return vec4<f32>(lin * a, a);
		}
		let lin = vec3<f32>(
			ds_srgb_to_linear(out_rgb.r),
			ds_srgb_to_linear(out_rgb.g),
			ds_srgb_to_linear(out_rgb.b),
		);
		return vec4<f32>(lin, 0.0);
	}
	return vec4<f32>(out_rgb, src.a);
}
`

// DotScreenPassOptions configures [NewDotScreenPass].
type DotScreenPassOptions struct {
	// Label names GPU resources and debug groups (defaults to "dot_screen").
	Label string
	// TargetFormat optionally pre-warms the render pipeline for this output format.
	TargetFormat gpu.TextureFormat
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config sets the initial dot screen parameters.
	Config DotScreenConfig
}

// DotScreenPass renders a classic angled monochrome halftone dot-screen shader.
// It implements [PostPass] for [PostComposer] and also supports standalone execution via [Apply].
type DotScreenPass struct {
	base stylizedBase
	cfg  DotScreenConfig
}

// NewDotScreenPass creates a scope-owned [DotScreenPass] on dev.
func NewDotScreenPass(cx *core.Scope, dev *gpu.Device, opts DotScreenPassOptions) (*DotScreenPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is already disposed", ErrInvalidPostProcess)
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "dot_screen"
	}
	p := &DotScreenPass{
		cfg: opts.Config.normalized(),
	}
	if err := p.base.init(cx, dev, label, "post_dot_screen", DotScreenWGSL, "vs_dot_screen", "fs_dot_screen", DotScreenUniformSize, opts.TargetFormat, opts.Retained); err != nil {
		return nil, err
	}
	return p, nil
}

// Name implements [PostPass].
func (p *DotScreenPass) Name() string {
	if p == nil {
		return "dot_screen"
	}
	return p.base.label
}

// Enabled implements [PostPass].
func (p *DotScreenPass) Enabled() bool {
	return p != nil && !p.base.closed && p.base.enabled
}

// SetEnabled implements [PostPass].
func (p *DotScreenPass) SetEnabled(enabled bool) {
	if p != nil {
		p.base.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *DotScreenPass) RequiredInputs() PostInputMask {
	return PostInputNone
}

// OutputColorSpace preserves the incoming HDR or LDR space inside [PostComposer].
func (p *DotScreenPass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// Resize validates w and h (DotScreenPass reads source dimensions dynamically in WGSL).
func (p *DotScreenPass) Resize(_ *gpu.Device, w, h uint32) error {
	if p == nil || p.base.closed {
		return fmt.Errorf("%w: dot screen pass is not valid", ErrInvalidPostProcess)
	}
	return postValidateSize(w, h)
}

// Config returns the active normalized [DotScreenConfig].
func (p *DotScreenPass) Config() DotScreenConfig {
	if p == nil {
		return DotScreenConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the dot screen settings with zero allocations.
func (p *DotScreenPass) SetConfig(cfg DotScreenConfig) error {
	if p == nil || p.base.closed {
		return fmt.Errorf("%w: dot screen pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Valid reports whether p's core GPU resources are open and live.
func (p *DotScreenPass) Valid() bool {
	return p != nil && p.base.valid()
}

// BeginFrame resets the dynamic uniform ring cursor and releases deferred retired resources.
func (p *DotScreenPass) BeginFrame() {
	if p != nil {
		p.base.beginFrame()
	}
}

// Execute implements [PostPass].
func (p *DotScreenPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil {
		return fmt.Errorf("%w: dot screen pass is not valid", ErrInvalidPostProcess)
	}
	return p.base.recordDraw(rec, ctx, func(encodeLinearForSRGB, isFloatDst bool) {
		c := p.cfg
		var srgbF, floatDstF float32
		if encodeLinearForSRGB {
			srgbF = 1
		}
		if isFloatDst {
			floatDstF = 1
		}
		vals := [8]float32{
			c.Center.X, c.Center.Y, c.Angle, c.Scale,
			c.Intensity, srgbF, floatDstF, 0,
		}
		for i, v := range vals {
			binary.LittleEndian.PutUint32(p.base.scratch[i*4:], math.Float32bits(v))
		}
	})
}

// Apply runs [DotScreenPass] standalone from srcColor into dstColor (or swapchain when nil).
func (p *DotScreenPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	if p == nil {
		return fmt.Errorf("%w: dot screen pass is not valid", ErrInvalidPostProcess)
	}
	ctx := p.base.standaloneContext(dev, srcColor, dstColor)
	return p.Execute(rec, &ctx)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *DotScreenPass) Close() error {
	if p == nil {
		return nil
	}
	return p.base.close()
}

// ============================================================================
// GlitchPass (Deterministic Block Displacement + Chromatic Shift + Scanlines)
// ============================================================================

// GlitchConfig configures [GlitchPass]. Output is 100% deterministic for any given
// (Seed, Time, FrameIndex) tuple across hardware and software GPU backends.
type GlitchConfig struct {
	// Seed selects the deterministic glitch PRNG sequence (0 defaults to 1).
	Seed uint64
	// Time is the elapsed time in seconds quantized to deterministic glitch steps.
	Time float32
	// FrameIndex is an explicit frame counter mixed into the deterministic per-frame hash.
	FrameIndex uint32
	// UseContextFrame reads PostContext.FrameIndex and PostContext.Camera.Time when executed
	// inside [PostComposer].
	UseContextFrame bool
	// Intensity scales overall glitch block displacement and noise strength in [0, 1].
	// 0 cleanly bypasses the effect.
	Intensity float32
	// BlockSize is the vertical height of glitch displacement bands in pixels (0 defaults to 16.0;
	// clamped to [1, 512]).
	BlockSize float32
	// ChromaticShift is the horizontal RGB channel split as a fraction of viewport width in [0, 0.25].
	ChromaticShift float32
	// ScanlineIntensity scales alternating scanline darkening and deterministic static noise in [0, 1].
	ScanlineIntensity float32
	// Wild forces continuous heavy glitch bursts every frame (analogous to Three.js GlitchPass.goWild).
	Wild bool
	// Trigger forces an active burst on the current frame.
	Trigger bool
}

// DefaultGlitchConfig returns balanced deterministic glitch settings.
func DefaultGlitchConfig() GlitchConfig {
	return GlitchConfig{
		Seed:              1,
		Intensity:         0.5,
		BlockSize:         16.0,
		ChromaticShift:    0.02,
		ScanlineIntensity: 0.25,
	}
}

// Validate checks that all fields of c are finite and within valid bounds.
// Errors wrap [ErrInvalidPostProcess].
func (c GlitchConfig) Validate() error {
	if !finite(c.Time) {
		return fmt.Errorf("%w: glitch Time %v must be finite", ErrInvalidPostProcess, c.Time)
	}
	if !finite(c.Intensity) || c.Intensity < 0 || c.Intensity > 1 {
		return fmt.Errorf("%w: glitch Intensity %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.Intensity)
	}
	if !finite(c.BlockSize) || c.BlockSize < 0 {
		return fmt.Errorf("%w: glitch BlockSize %v must be finite and >= 0", ErrInvalidPostProcess, c.BlockSize)
	}
	if !finite(c.ChromaticShift) || c.ChromaticShift < 0 || c.ChromaticShift > stylizedMaxChromaticShf {
		return fmt.Errorf("%w: glitch ChromaticShift %v must be finite and in [0, %v]", ErrInvalidPostProcess, c.ChromaticShift, stylizedMaxChromaticShf)
	}
	if !finite(c.ScanlineIntensity) || c.ScanlineIntensity < 0 || c.ScanlineIntensity > 1 {
		return fmt.Errorf("%w: glitch ScanlineIntensity %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.ScanlineIntensity)
	}
	return nil
}

func (c GlitchConfig) normalized() GlitchConfig {
	if c.Seed == 0 {
		c.Seed = 1
	}
	c.Intensity = clamp01(c.Intensity)
	if c.BlockSize <= 0 {
		c.BlockSize = 16.0
	} else if c.BlockSize < stylizedMinGlitchBlock {
		c.BlockSize = stylizedMinGlitchBlock
	} else if c.BlockSize > stylizedMaxGlitchBlock {
		c.BlockSize = stylizedMaxGlitchBlock
	}
	if c.ChromaticShift < 0 {
		c.ChromaticShift = 0
	} else if c.ChromaticShift > stylizedMaxChromaticShf {
		c.ChromaticShift = stylizedMaxChromaticShf
	}
	c.ScanlineIntensity = clamp01(c.ScanlineIntensity)
	return c
}

// GlitchWGSL is the portable fullscreen WGSL shader used by [GlitchPass].
// All pseudorandom hashes use integer-safe modular arithmetic for cross-backend determinism.
const GlitchWGSL = `struct GlitchParams {
	params0: vec4<f32>, // x=intensity, y=block_size, z=chromatic_shift, w=scanline_intensity
	params1: vec4<f32>, // x=burst, y=band_prob, z=max_disp, w=encode_linear_for_srgb
	seed: vec4<f32>,    // x=seed0, y=seed1, z=global_shift, w=is_float_dst
}

@group(0) @binding(0) var<uniform> u: GlitchParams;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

struct GlitchVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_glitch(@builtin(vertex_index) vid: u32) -> GlitchVertexOut {
	var out: GlitchVertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

fn gl_mod(x: f32, m: f32) -> f32 {
	return x - m * floor(x / m);
}

fn gl_mix(h_in: f32) -> f32 {
	var h = gl_mod(h_in * 1669.0 + 1013.0, 4096.0);
	let hi = floor(h / 64.0);
	let lo = h - hi * 64.0;
	let nlo = gl_mod(hi + lo * lo * 7.0 + lo * 19.0 + 11.0, 64.0);
	return lo * 64.0 + nlo;
}

fn gl_hash01(a: f32, b: f32, salt: f32) -> f32 {
	var h = gl_mix(gl_mod(a, 4096.0));
	h = gl_mix(gl_mod(h + gl_mod(b, 4096.0) + u.seed.x, 4096.0));
	h = gl_mix(gl_mod(h + u.seed.y + salt, 4096.0));
	return (h + 0.5) / 4096.0;
}

fn gl_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_glitch(in: GlitchVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src_tex);
	let size = vec2<f32>(max(f32(dims.x), 1.0), max(f32(dims.y), 1.0));
	let intensity = u.params0.x;

	var out_rgb: vec3<f32>;
	var out_a: f32;

	if (intensity <= 0.0) {
		let src = textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
		out_rgb = src.rgb;
		out_a = src.a;
	} else {
		let pos = in.uv * size;
		let block_size = max(u.params0.y, 1.0);
		let band_y = floor(pos.y / block_size);
		let sub_band_y = floor(pos.y / max(block_size * 0.25, 1.0));
		let burst = u.params1.x;

		let gate = gl_hash01(band_y, 13.0, 101.0);
		let dir = gl_hash01(band_y, 79.0, 307.0) * 2.0 - 1.0;
		let fine_gate = gl_hash01(sub_band_y, 29.0, 521.0);
		let fine_dir = gl_hash01(sub_band_y, 97.0, 733.0) * 2.0 - 1.0;

		var disp = u.seed.z * burst;
		if (gate > (1.0 - u.params1.y)) {
			disp = disp + dir * u.params1.z * burst;
		}
		if (fine_gate > (1.0 - u.params1.y * 0.45)) {
			disp = disp + fine_dir * u.params1.z * 0.35 * burst;
		}

		let uv_g = vec2<f32>(clamp(in.uv.x + disp, 0.0, 1.0), in.uv.y);
		let shift = u.params0.z * burst * (0.45 + 0.55 * abs(dir));
		let uv_r = vec2<f32>(clamp(uv_g.x + shift, 0.0, 1.0), uv_g.y);
		let uv_b = vec2<f32>(clamp(uv_g.x - shift, 0.0, 1.0), uv_g.y);

		let cg = textureSampleLevel(src_tex, src_samp, uv_g, 0.0);
		let cr = textureSampleLevel(src_tex, src_samp, uv_r, 0.0);
		let cb = textureSampleLevel(src_tex, src_samp, uv_b, 0.0);
		out_rgb = vec3<f32>(cr.r, cg.g, cb.b);
		out_a = cg.a;

		let scan_int = u.params0.w;
		if (scan_int > 0.0) {
			let scan_wave = 0.5 + 0.5 * sin(pos.y * 3.14159265);
			let dark = 1.0 - scan_int * 0.35 * (1.0 - scan_wave);
			let px = floor(pos.x);
			let py = floor(pos.y);
			let noise = gl_hash01(px, py, 919.0) * 2.0 - 1.0;
			out_rgb = out_rgb * dark + vec3<f32>(noise * scan_int * 0.14 * burst * clamp(out_a, 0.0, 1.0));
		}
	}

	out_rgb = max(out_rgb, vec3<f32>(0.0));
	if (u.seed.w < 0.5) {
		out_rgb = clamp(out_rgb, vec3<f32>(0.0), vec3<f32>(1.0));
	}

	if (u.params1.w > 0.5) {
		if (out_a > 0.0) {
			let a = clamp(out_a, 0.0, 1.0);
			let straight = clamp(out_rgb / max(out_a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
			let lin = vec3<f32>(
				gl_srgb_to_linear(straight.r),
				gl_srgb_to_linear(straight.g),
				gl_srgb_to_linear(straight.b),
			);
			return vec4<f32>(lin * a, a);
		}
		let lin = vec3<f32>(
			gl_srgb_to_linear(out_rgb.r),
			gl_srgb_to_linear(out_rgb.g),
			gl_srgb_to_linear(out_rgb.b),
		);
		return vec4<f32>(lin, 0.0);
	}
	return vec4<f32>(out_rgb, out_a);
}
`

// GlitchPassOptions configures [NewGlitchPass].
type GlitchPassOptions struct {
	// Label names GPU resources and debug groups (defaults to "glitch").
	Label string
	// TargetFormat optionally pre-warms the render pipeline for this output format.
	TargetFormat gpu.TextureFormat
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config sets the initial glitch parameters.
	Config GlitchConfig
}

// GlitchPass renders deterministic seeded horizontal block displacement, RGB chromatic channel
// separation, and scanline/static modulation. It implements [PostPass] for [PostComposer] and
// also supports standalone execution via [Apply].
type GlitchPass struct {
	base stylizedBase
	cfg  GlitchConfig
}

// NewGlitchPass creates a scope-owned [GlitchPass] on dev.
func NewGlitchPass(cx *core.Scope, dev *gpu.Device, opts GlitchPassOptions) (*GlitchPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is already disposed", ErrInvalidPostProcess)
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "glitch"
	}
	p := &GlitchPass{
		cfg: opts.Config.normalized(),
	}
	if err := p.base.init(cx, dev, label, "post_glitch", GlitchWGSL, "vs_glitch", "fs_glitch", GlitchUniformSize, opts.TargetFormat, opts.Retained); err != nil {
		return nil, err
	}
	return p, nil
}

// Name implements [PostPass].
func (p *GlitchPass) Name() string {
	if p == nil {
		return "glitch"
	}
	return p.base.label
}

// Enabled implements [PostPass].
func (p *GlitchPass) Enabled() bool {
	return p != nil && !p.base.closed && p.base.enabled
}

// SetEnabled implements [PostPass].
func (p *GlitchPass) SetEnabled(enabled bool) {
	if p != nil {
		p.base.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *GlitchPass) RequiredInputs() PostInputMask {
	return PostInputNone
}

// OutputColorSpace preserves the incoming HDR or LDR space inside [PostComposer].
func (p *GlitchPass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// Resize validates w and h (GlitchPass reads source dimensions dynamically in WGSL).
func (p *GlitchPass) Resize(_ *gpu.Device, w, h uint32) error {
	if p == nil || p.base.closed {
		return fmt.Errorf("%w: glitch pass is not valid", ErrInvalidPostProcess)
	}
	return postValidateSize(w, h)
}

// Config returns the active normalized [GlitchConfig].
func (p *GlitchPass) Config() GlitchConfig {
	if p == nil {
		return GlitchConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the glitch settings with zero allocations.
func (p *GlitchPass) SetConfig(cfg GlitchConfig) error {
	if p == nil || p.base.closed {
		return fmt.Errorf("%w: glitch pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// SetTime updates the deterministic glitch time in seconds with zero allocations.
func (p *GlitchPass) SetTime(t float32) {
	if p == nil || p.base.closed || !finite(t) {
		return
	}
	p.cfg.Time = t
}

// SetFrameIndex updates the deterministic glitch frame counter with zero allocations.
func (p *GlitchPass) SetFrameIndex(frame uint32) {
	if p == nil || p.base.closed {
		return
	}
	p.cfg.FrameIndex = frame
}

// SetTrigger toggles the explicit glitch burst trigger with zero allocations.
func (p *GlitchPass) SetTrigger(trigger bool) {
	if p == nil || p.base.closed {
		return
	}
	p.cfg.Trigger = trigger
}

// SetWild toggles continuous heavy glitch bursts with zero allocations.
func (p *GlitchPass) SetWild(wild bool) {
	if p == nil || p.base.closed {
		return
	}
	p.cfg.Wild = wild
}

// Valid reports whether p's core GPU resources are open and live.
func (p *GlitchPass) Valid() bool {
	return p != nil && p.base.valid()
}

// BeginFrame resets the dynamic uniform ring cursor and releases deferred retired resources.
func (p *GlitchPass) BeginFrame() {
	if p != nil {
		p.base.beginFrame()
	}
}

// Execute implements [PostPass].
func (p *GlitchPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil {
		return fmt.Errorf("%w: glitch pass is not valid", ErrInvalidPostProcess)
	}
	return p.base.recordDraw(rec, ctx, func(encodeLinearForSRGB, isFloatDst bool) {
		c := p.cfg
		frame := c.FrameIndex
		t := c.Time
		if c.UseContextFrame && ctx != nil {
			frame = ctx.FrameIndex
			t = ctx.Camera.Time
		}
		if !finite(t) {
			t = 0
		}
		stepF := math.Floor(float64(t) * 60.0)
		if stepF < -9e18 {
			stepF = -9e18
		} else if stepF > 9e18 {
			stepF = 9e18
		}
		timeStep := uint64(int64(stepF))
		h1 := stylizedSplitMix64(c.Seed ^ (uint64(frame) * 0x9e3779b97f4a7c15) ^ (timeStep * 0xbf58476d1ce4e5b9))
		h2 := stylizedSplitMix64(h1 ^ 0x94d049bb133111eb)

		u1 := float32(h1&0xffff) / 65535.0
		u2 := float32((h2>>16)&0xffff)/65535.0*2.0 - 1.0

		burst := c.Intensity * (0.45 + 0.55*u1)
		bandProb := 0.25 + 0.45*c.Intensity
		maxDisp := 0.08 * c.Intensity
		globalShift := float32(0)
		if c.Wild || c.Trigger {
			burst = clamp01(c.Intensity * 1.5)
			bandProb = clamp01(0.35 + 0.60*c.Intensity)
			maxDisp = 0.16 * c.Intensity
			globalShift = u2 * 0.03 * burst
		}

		var srgbF, floatDstF float32
		if encodeLinearForSRGB {
			srgbF = 1
		}
		if isFloatDst {
			floatDstF = 1
		}
		seed0 := float32(h1 & 0xfff)
		seed1 := float32((h2 >> 12) & 0xfff)

		vals := [12]float32{
			c.Intensity, c.BlockSize, c.ChromaticShift, c.ScanlineIntensity,
			burst, bandProb, maxDisp, srgbF,
			seed0, seed1, globalShift, floatDstF,
		}
		for i, v := range vals {
			binary.LittleEndian.PutUint32(p.base.scratch[i*4:], math.Float32bits(v))
		}
	})
}

// Apply runs [GlitchPass] standalone from srcColor into dstColor (or swapchain when nil).
func (p *GlitchPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	if p == nil {
		return fmt.Errorf("%w: glitch pass is not valid", ErrInvalidPostProcess)
	}
	ctx := p.base.standaloneContext(dev, srcColor, dstColor)
	return p.Execute(rec, &ctx)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *GlitchPass) Close() error {
	if p == nil {
		return nil
	}
	return p.base.close()
}
