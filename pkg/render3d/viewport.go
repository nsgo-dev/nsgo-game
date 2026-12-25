package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidRenderTexture is wrapped by errors returned by [RenderTextureDesc.Validate], [NewRenderTexture], [RenderTexture.Resize], and [ViewportRenderer] when an offscreen render texture descriptor or handle is invalid.
var ErrInvalidRenderTexture = errors.New("render3d: invalid render texture")

// ErrInvalidViewport is wrapped by errors returned by [ViewportRect.Validate] and [ViewportRenderer] when a viewport rectangle, surface size, or camera view is invalid.
var ErrInvalidViewport = errors.New("render3d: invalid viewport")

// RenderTextureDesc configures an offscreen render-to-texture target created by [NewRenderTexture] (for mirrors, minimaps, portals, security cameras, layered passes, or post-processing).
type RenderTextureDesc struct {
	// Label names the offscreen target's GPU attachments in capture tools.
	Label string
	// Width and Height are the texture dimensions in pixels; both must be positive.
	Width  uint32
	Height uint32
	// ColorFormat selects the color attachment format for single-attachment targets. Zero ([gpu.FormatUndefined]) defaults to [gpu.FormatRGBA8Unorm]. Depth/stencil, compressed, and import-only formats are rejected. Cannot be combined with ColorAttachments.
	ColorFormat gpu.TextureFormat
	// ColorAttachments optionally configures one or more color attachments for Multiple Render Targets (MRT), each with its own format, label, and optional sampler. Leave empty to allocate a single color attachment configured by ColorFormat. Cannot be combined with a non-zero ColorFormat.
	ColorAttachments []RenderAttachmentDesc
	// DepthFormat optionally allocates a matching depth (or depth/stencil) attachment for 3D depth testing, such as [gpu.FormatDepth24Plus] or [gpu.FormatDepth32Float]. Leave zero ([gpu.FormatUndefined]) for a color-only render texture (or to default to [gpu.FormatDepth32Float] when DepthOnly is true).
	DepthFormat gpu.TextureFormat
	// DepthOnly allocates only the depth attachment (no color attachments) with sampleable usage ([gpu.TextureRenderAttachment] | [gpu.TextureSampled] | [gpu.TextureCopySrc]) for shadow maps, depth prepasses, or custom depth-sampling shaders. When true, ColorFormat must be [gpu.FormatUndefined], ColorAttachments must be empty, SampleCount must be 0 or 1, MipLevels must be 0 or 1 (with GenerateMipmaps false), and Layers must be 0 or 1; if DepthFormat is [gpu.FormatUndefined], it defaults to [gpu.FormatDepth32Float].
	DepthOnly bool
	// SampleCount sets MSAA sample count: 0 or 1 for single-sampled, or 4 for 4x MSAA with an automatic single-sampled resolve texture exposed via [RenderTexture.Texture] and [RenderTexture.GPUTexture].
	SampleCount int
	// MipLevels sets the number of mipmap levels allocated for the sampleable color texture. Zero defaults to 1 (or the full chain [gpu.MaxMipLevels](Width, Height) when GenerateMipmaps is true). Values exceeding [gpu.MaxMipLevels](Width, Height) are rejected.
	MipLevels uint32
	// GenerateMipmaps allocates a full mipmap chain when MipLevels is 0 and selects trilinear mipmap filtering by default in [RenderTexture.SamplerOptions] and [RenderTexture.Sampler]. Call [RenderTexture.GenerateMipmaps] or [RenderTexture.GenerateMipmapsPass] after rendering mip 0 to populate levels 1..MipLevels-1.
	GenerateMipmaps bool
	// Layers sets the array layer count: 0 or 1 creates a [gpu.Dim2D] target, and values > 1 create a [gpu.Dim2DArray] target (incompatible with SampleCount > 1 and bounded by [gpu.Limits].MaxTextureArrayLayers).
	Layers uint32
	// Sampler optionally overrides the default [SamplerOptions] returned by [RenderTexture.SamplerOptions] and [RenderTexture.Sampler]. When nil, [SamplerLinearClamp] (with linear mipmap filtering) is used.
	Sampler *SamplerOptions
	// Retained opts into automatic attachment recreation by NSGo after a GPU device loss so the RenderTexture and any [BindTexture] bind group built from [RenderTexture.GPUTexture] (with a retained sampler) stay valid.
	Retained bool
}

// Validate checks that d specifies positive dimensions, valid color attachment format(s) (or a valid depth-only configuration when DepthOnly is true), an optional depth/stencil format, a supported MSAA sample count (0, 1, or 4), valid mipmap level count, valid array layer configuration, and optional sampler options. Every error wraps [ErrInvalidRenderTexture].
func (d RenderTextureDesc) Validate() error {
	if d.Width == 0 || d.Height == 0 {
		return fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidRenderTexture, d.Width, d.Height)
	}
	if d.DepthOnly {
		if d.ColorFormat != gpu.FormatUndefined {
			return fmt.Errorf("%w: DepthOnly cannot be combined with ColorFormat %s", ErrInvalidRenderTexture, d.ColorFormat)
		}
		if len(d.ColorAttachments) > 0 {
			return fmt.Errorf("%w: DepthOnly cannot be combined with ColorAttachments", ErrInvalidRenderTexture)
		}
		depthFmt := d.effectiveDepthFormat()
		if !depthFmt.IsDepth() {
			return fmt.Errorf("%w: DepthOnly depth format %s must carry a depth aspect", ErrInvalidRenderTexture, depthFmt)
		}
		if d.SampleCount < 0 || (d.SampleCount > 1 && d.SampleCount != 4) {
			return fmt.Errorf("%w: sample count %d must be 0, 1, or 4", ErrInvalidRenderTexture, d.SampleCount)
		}
		if d.effectiveSampleCount() > 1 {
			return fmt.Errorf("%w: DepthOnly render texture requires SampleCount 1 (multisampled depth cannot resolve for sampling)", ErrInvalidRenderTexture)
		}
		if d.MipLevels > 1 || d.GenerateMipmaps {
			return fmt.Errorf("%w: DepthOnly render texture does not support mipmaps", ErrInvalidRenderTexture)
		}
		if d.Layers > 1 {
			return fmt.Errorf("%w: DepthOnly render texture does not support multiple array layers (%d)", ErrInvalidRenderTexture, d.Layers)
		}
		if d.Sampler != nil {
			if err := d.Sampler.Validate(); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidRenderTexture, err)
			}
		}
		return nil
	}
	if len(d.ColorAttachments) > 0 {
		if d.ColorFormat != gpu.FormatUndefined {
			return fmt.Errorf("%w: cannot specify both ColorFormat (%s) and ColorAttachments", ErrInvalidRenderTexture, d.ColorFormat)
		}
		for i, att := range d.ColorAttachments {
			if err := att.Validate(); err != nil {
				return fmt.Errorf("color attachment %d: %w", i, err)
			}
		}
	} else if d.ColorFormat != gpu.FormatUndefined {
		if err := validateRenderableColorFormat(d.ColorFormat); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRenderTexture, err)
		}
	}
	if d.DepthFormat != gpu.FormatUndefined && !d.DepthFormat.IsDepthStencil() {
		return fmt.Errorf("%w: depth format %s must be a depth/stencil format", ErrInvalidRenderTexture, d.DepthFormat)
	}
	if d.SampleCount < 0 || (d.SampleCount > 1 && d.SampleCount != 4) {
		return fmt.Errorf("%w: sample count %d must be 0, 1, or 4", ErrInvalidRenderTexture, d.SampleCount)
	}
	if maxMips := gpu.MaxMipLevels(d.Width, d.Height); d.MipLevels > maxMips {
		return fmt.Errorf("%w: mip levels %d exceed maximum %d for %dx%d", ErrInvalidRenderTexture, d.MipLevels, maxMips, d.Width, d.Height)
	}
	if d.Layers > 1 && d.effectiveSampleCount() > 1 {
		return fmt.Errorf("%w: array render texture with %d layers does not support %dx MSAA", ErrInvalidRenderTexture, d.Layers, d.effectiveSampleCount())
	}
	if samples := d.effectiveSampleCount(); samples > 1 {
		if len(d.ColorAttachments) > 0 {
			for i, att := range d.ColorAttachments {
				if f := att.effectiveFormat(); isFloat32ColorFormat(f) {
					return fmt.Errorf("%w: color attachment %d format %s does not support %dx MSAA", ErrInvalidRenderTexture, i, f, samples)
				}
			}
		} else if f := d.effectiveColorFormat(); isFloat32ColorFormat(f) {
			return fmt.Errorf("%w: color format %s does not support %dx MSAA", ErrInvalidRenderTexture, f, samples)
		}
	}
	if d.Sampler != nil {
		if err := d.Sampler.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRenderTexture, err)
		}
	}
	return nil
}

func (d RenderTextureDesc) effectiveColorFormat() gpu.TextureFormat {
	if d.DepthOnly {
		return gpu.FormatUndefined
	}
	if d.ColorFormat == gpu.FormatUndefined {
		return gpu.FormatRGBA8Unorm
	}
	return d.ColorFormat
}

func (d RenderTextureDesc) effectiveDepthFormat() gpu.TextureFormat {
	if d.DepthOnly && d.DepthFormat == gpu.FormatUndefined {
		return gpu.FormatDepth32Float
	}
	return d.DepthFormat
}

func (d RenderTextureDesc) effectiveSampleCount() int {
	if d.SampleCount <= 1 {
		return 1
	}
	return d.SampleCount
}

func (d RenderTextureDesc) effectiveLayers() uint32 {
	if d.Layers <= 1 {
		return 1
	}
	return d.Layers
}

func effectiveRenderTextureMipLevels(w, h, requested uint32, autoMips bool) uint32 {
	maxMips := gpu.MaxMipLevels(w, h)
	if requested == 0 {
		if autoMips {
			return maxMips
		}
		return 1
	}
	return min(requested, maxMips)
}

func (d RenderTextureDesc) effectiveMipLevels() uint32 {
	return effectiveRenderTextureMipLevels(d.Width, d.Height, d.MipLevels, d.GenerateMipmaps)
}

// RenderTexture is a scope-owned offscreen GPU render target whose color output is directly sampleable as a material texture via [RenderTexture.GPUTexture] and [BindTexture].
//
// Its underlying [*gpu.RenderTarget] belongs to the [*core.Scope] passed to [NewRenderTexture] and is released when that scope is disposed or earlier via [RenderTexture.Close]. Use it from the engine goroutine, like the [gpu.Device] it came from.
type RenderTexture struct {
	cx *core.Scope
	// owner is a child of cx that owns the current target set (the target with its attachments and depth texture and their mip downsamplers) so Resize can retire or dispose the whole old set with one scope. It is nil when cx is nil.
	owner          *core.Scope
	target         *gpu.RenderTarget
	specs          []renderTextureAttachmentSpec
	attachments    []renderTextureAttachment
	depth          *gpu.Texture
	depthGPUTex    *GPUTexture
	depthOnly      bool
	label          string
	width          uint32
	height         uint32
	colorFormat    gpu.TextureFormat
	depthFormat    gpu.TextureFormat
	sampleCount    int
	mipLevels      uint32
	requestedMips  uint32
	autoMips       bool
	layers         uint32
	retained       bool
	hasSamplerOpts bool
	samplerOpts    SamplerOptions
	sampler        *GPUSampler
	depthSampler   *GPUSampler
	attSamplers    []*GPUSampler
	generation     uint64
	depthTrackID   uint64
	retired        []retiredRenderTextureSet
	usedInFrame    bool
	frameStarted   bool
	closed         bool
}

func createRenderTextureTarget(owner *core.Scope, dev *gpu.Device, label string, w, h, mipLevels, layers uint32, colorFmt, depthFmt gpu.TextureFormat, samples int, retained bool) (*gpu.RenderTarget, error) {
	if mipLevels <= 1 && layers <= 1 {
		return dev.CreateRenderTarget(owner, gpu.RenderTargetDesc{
			Label:       label,
			Width:       w,
			Height:      h,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
			SampleCount: samples,
			Retained:    retained,
		})
	}
	var colorTex, resolveTex, depthTex *gpu.Texture
	closeAll := func() {
		for _, t := range []*gpu.Texture{colorTex, resolveTex, depthTex} {
			if t != nil {
				_ = t.Close()
			}
		}
	}
	dim := gpu.Dim2D
	if layers > 1 {
		dim = gpu.Dim2DArray
	}
	var err error
	if samples > 1 {
		colorTex, err = dev.CreateTexture(owner, gpu.TextureDesc{
			Label:       label + ".color",
			Dimension:   gpu.Dim2D,
			Width:       w,
			Height:      h,
			Layers:      1,
			MipLevels:   1,
			SampleCount: samples,
			Format:      colorFmt,
			Usage:       gpu.TextureRenderAttachment,
			Retained:    retained,
		})
		if err != nil {
			return nil, err
		}
		resolveTex, err = dev.CreateTexture(owner, gpu.TextureDesc{
			Label:     label + ".resolve",
			Dimension: gpu.Dim2D,
			Width:     w,
			Height:    h,
			Layers:    1,
			MipLevels: mipLevels,
			Format:    colorFmt,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
			Retained:  retained,
		})
		if err != nil {
			closeAll()
			return nil, err
		}
	} else {
		colorTex, err = dev.CreateTexture(owner, gpu.TextureDesc{
			Label:     label + ".color",
			Dimension: dim,
			Width:     w,
			Height:    h,
			Layers:    layers,
			MipLevels: mipLevels,
			Format:    colorFmt,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
			Retained:  retained,
		})
		if err != nil {
			return nil, err
		}
	}
	if depthFmt != gpu.FormatUndefined {
		depthUsage := gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc
		if samples > 1 {
			depthUsage = gpu.TextureRenderAttachment
		}
		depthTex, err = dev.CreateTexture(owner, gpu.TextureDesc{
			Label:       label + ".depth",
			Dimension:   gpu.Dim2D,
			Width:       w,
			Height:      h,
			Layers:      1,
			MipLevels:   1,
			SampleCount: samples,
			Format:      depthFmt,
			Usage:       depthUsage,
			Retained:    retained,
		})
		if err != nil {
			closeAll()
			return nil, err
		}
	}
	return &gpu.RenderTarget{
		Color:   colorTex,
		Resolve: resolveTex,
		Depth:   depthTex,
		Width:   w,
		Height:  h,
	}, nil
}

// NewRenderTexture validates desc and allocates an offscreen [RenderTexture] on dev, scoped to cx (nil for headless tests closed explicitly). Invalid descriptors return an error wrapping [ErrInvalidRenderTexture] before creating any GPU resource; a nil or lost device returns [gpu.ErrDeviceLost].
func NewRenderTexture(cx *core.Scope, dev *gpu.Device, desc RenderTextureDesc) (*RenderTexture, error) {
	if err := desc.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidRenderTexture)
	}
	limits := dev.Limits()
	if maxDim := limits.MaxTextureDimension2D; maxDim > 0 && (desc.Width > maxDim || desc.Height > maxDim) {
		return nil, fmt.Errorf("%w: dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidRenderTexture, desc.Width, desc.Height, maxDim)
	}
	layers := desc.effectiveLayers()
	if layers > 1 {
		if maxLayers := limits.MaxTextureArrayLayers; maxLayers > 0 && layers > maxLayers {
			return nil, fmt.Errorf("%w: array layers %d exceed device limit %d", ErrInvalidRenderTexture, layers, maxLayers)
		}
	}
	label := desc.Label
	if label == "" {
		label = "render3d.render_texture"
	}
	specs := desc.resolveAttachmentSpecs(label)
	maxColor := max(limits.MaxColorAttachments, 1)
	if uint32(len(specs)) > maxColor {
		return nil, fmt.Errorf("%w: %d color attachments exceed device MaxColorAttachments %d", ErrInvalidRenderTexture, len(specs), maxColor)
	}
	samples := desc.effectiveSampleCount()
	if samples == 4 && !dev.Features().MSAA4x {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: 4x MSAA render textures are not supported on this device"}
	}
	for i, spec := range specs {
		if !dev.SupportsFormat(spec.format) {
			return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: color attachment %d format %s is not supported on this device", i, spec.format)}
		}
	}
	depthFmt := desc.effectiveDepthFormat()
	if depthFmt != gpu.FormatUndefined && !dev.SupportsFormat(depthFmt) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: depth format %s is not supported on this device", depthFmt)}
	}
	mipLevels := desc.effectiveMipLevels()
	if desc.DepthOnly {
		mipLevels = 1
	}
	owner := ownedChildScope(cx)
	target, attachments, depthTex, depthID, err := allocateRenderTextureSet(owner, dev, label, desc.Width, desc.Height, mipLevels, layers, specs, depthFmt, samples, desc.Retained)
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	var colorFmt gpu.TextureFormat
	if len(specs) > 0 {
		colorFmt = specs[0].format
	}
	rt := &RenderTexture{
		cx:            cx,
		owner:         owner,
		target:        target,
		specs:         specs,
		attachments:   attachments,
		depth:         depthTex,
		depthOnly:     desc.DepthOnly,
		label:         label,
		width:         desc.Width,
		height:        desc.Height,
		colorFormat:   colorFmt,
		depthFormat:   depthFmt,
		sampleCount:   samples,
		mipLevels:     mipLevels,
		requestedMips: desc.MipLevels,
		autoMips:      desc.GenerateMipmaps,
		layers:        layers,
		retained:      desc.Retained,
		generation:    1,
		depthTrackID:  depthID,
	}
	if desc.Sampler != nil {
		rt.hasSamplerOpts = true
		rt.samplerOpts = *desc.Sampler
	}
	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = rt.Close()
			})
		})
	}
	return rt, nil
}

func childScope(cx *core.Scope) *core.Scope {
	if cx == nil {
		return nil
	}
	return cx.Child()
}

func disposeScope(cx *core.Scope) {
	if cx != nil {
		cx.Dispose()
	}
}

func wrapRenderTargetSampleTexture(target *gpu.RenderTarget, w, h, mipLevels, layers uint32, format gpu.TextureFormat) *GPUTexture {
	if target == nil {
		return nil
	}
	sampleTex := target.Color
	if target.Resolve != nil {
		sampleTex = target.Resolve
	}
	if sampleTex == nil {
		return nil
	}
	return &GPUTexture{
		tex:       sampleTex,
		width:     w,
		height:    h,
		mipLevels: max(mipLevels, 1),
		layers:    max(layers, 1),
		format:    format,
		label:     sampleTex.Desc().Label,
		nonOwning: true,
	}
}

// Target returns the underlying [*gpu.RenderTarget], or nil for a nil receiver.
func (rt *RenderTexture) Target() *gpu.RenderTarget {
	if rt == nil {
		return nil
	}
	return rt.target
}

// Texture returns the single-sampled [*gpu.Texture] suitable for shader sampling (the MSAA resolve texture when SampleCount > 1, otherwise the color texture), or nil for a nil receiver.
func (rt *RenderTexture) Texture() *gpu.Texture {
	if rt == nil || rt.target == nil {
		return nil
	}
	if rt.target.Resolve != nil {
		return rt.target.Resolve
	}
	return rt.target.Color
}

// ColorTexture returns the renderable color attachment [*gpu.Texture], or nil for a nil receiver.
func (rt *RenderTexture) ColorTexture() *gpu.Texture {
	if rt == nil || rt.target == nil {
		return nil
	}
	return rt.target.Color
}

// DepthOnly reports whether rt was allocated as a depth-only render target without color attachments.
func (rt *RenderTexture) DepthOnly() bool {
	return rt != nil && rt.depthOnly
}

// DepthTexture returns the optional depth/stencil attachment [*gpu.Texture], or nil when created without a depth format or for a nil receiver.
func (rt *RenderTexture) DepthTexture() *gpu.Texture {
	if rt == nil || rt.closed {
		return nil
	}
	if rt.depth != nil {
		return rt.depth
	}
	if rt.target == nil {
		return nil
	}
	return rt.target.Depth
}

// DepthGPUTexture returns a non-owning [*GPUTexture] view of rt's single-sampled depth attachment so it can be passed directly to [CustomMaterial.SetDepthTexture] or [BindDepthTexture].
//
// Returns nil when rt is nil/closed, has no depth attachment, or is multisampled (SampleCount > 1). The returned handle is borrowed from rt; calling [GPUTexture.Close] detaches the shared wrapper without closing the underlying GPU depth texture, and a subsequent call to DepthGPUTexture re-wraps the live texture. After a [RenderTexture.Resize] that returns resized == true, re-fetch DepthGPUTexture and rebind any material or bind group referencing the previous handle.
func (rt *RenderTexture) DepthGPUTexture() *GPUTexture {
	if rt == nil || rt.closed || rt.depth == nil || rt.sampleCount > 1 {
		return nil
	}
	if !rt.depthFormat.IsDepth() || rt.depth.Desc().Usage&gpu.TextureSampled == 0 {
		return nil
	}
	if rt.depthGPUTex == nil || rt.depthGPUTex.tex == nil {
		lbl := rt.depth.Desc().Label
		if lbl == "" {
			lbl = rt.label + ".depth"
		}
		rt.depthGPUTex = wrapSampleGPUTexture(rt.depth, lbl, rt.width, rt.height, 1, 1, rt.depthFormat)
	}
	return rt.depthGPUTex
}

// DepthSamplerOptions returns the default non-filtering [SamplerOptions] ([SamplerNearestClamp]) for sampling rt's depth attachment as a regular texture_depth_2d without hardware comparison (WebGPU and Metal require non-filtering samplers for non-comparison depth texture reads).
func (rt *RenderTexture) DepthSamplerOptions() SamplerOptions {
	opts := SamplerNearestClamp()
	if rt == nil {
		return opts
	}
	if rt.depthOnly && rt.hasSamplerOpts {
		opts = rt.samplerOpts
		if opts.Label == "" {
			opts.Label = rt.label + ".depth.sampler"
		}
		if rt.retained {
			opts.Retained = true
		}
		return opts
	}
	opts.Label = rt.label + ".depth.sampler"
	opts.Retained = rt.retained
	return opts
}

// DepthSampler returns a lazily created [*GPUSampler] configured with [RenderTexture.DepthSamplerOptions] (nearest clamp-to-edge by default) for sampling rt's depth attachment. The sampler is owned by rt and released by [RenderTexture.Close].
func (rt *RenderTexture) DepthSampler(dev *gpu.Device) (*GPUSampler, error) {
	if rt == nil || !rt.Valid() {
		return nil, fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if rt.depth == nil {
		return nil, fmt.Errorf("%w: render texture has no depth attachment", ErrInvalidRenderTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if rt.depthSampler != nil && rt.depthSampler.Valid() {
		return rt.depthSampler, nil
	}
	if rt.depthSampler != nil {
		_ = rt.depthSampler.Close()
		rt.depthSampler = nil
	}
	var (
		samp *GPUSampler
		err  error
	)
	runInScope(rt.cx, func() {
		samp, err = NewGPUSampler(rt.cx, dev, rt.DepthSamplerOptions())
	})
	if err != nil {
		return nil, err
	}
	rt.depthSampler = samp
	return samp, nil
}

// GPUTexture returns a [*GPUTexture] view of rt's sampleable color output so it can be passed directly to [BindTexture] or any material texture slot.
//
// The returned handle is owned by rt; do not close it independently. After a [RenderTexture.Resize] that returns resized == true, re-fetch GPUTexture and recreate any bind groups built from the previous handle.
func (rt *RenderTexture) GPUTexture() *GPUTexture {
	return rt.ColorGPUTexture(0)
}

// Width returns the render texture width in pixels, or zero for a nil receiver.
func (rt *RenderTexture) Width() uint32 {
	if rt == nil {
		return 0
	}
	return rt.width
}

// Height returns the render texture height in pixels, or zero for a nil receiver.
func (rt *RenderTexture) Height() uint32 {
	if rt == nil {
		return 0
	}
	return rt.height
}

// Aspect returns Width / Height, or zero when either dimension is zero.
func (rt *RenderTexture) Aspect() float32 {
	if rt == nil || rt.width == 0 || rt.height == 0 {
		return 0
	}
	return float32(rt.width) / float32(rt.height)
}

// ColorFormat returns the resolved color attachment format, or [gpu.FormatUndefined] for a nil receiver.
func (rt *RenderTexture) ColorFormat() gpu.TextureFormat {
	if rt == nil {
		return gpu.FormatUndefined
	}
	return rt.colorFormat
}

// DepthFormat returns the depth/stencil attachment format, or [gpu.FormatUndefined] if created without a depth attachment or for a nil receiver.
func (rt *RenderTexture) DepthFormat() gpu.TextureFormat {
	if rt == nil {
		return gpu.FormatUndefined
	}
	return rt.depthFormat
}

// SampleCount returns the active MSAA sample count (1 or 4), or zero for a nil receiver.
func (rt *RenderTexture) SampleCount() int {
	if rt == nil {
		return 0
	}
	return rt.sampleCount
}

// MipLevels returns the number of mipmap levels allocated for rt's sampleable color texture, or zero for a nil receiver.
func (rt *RenderTexture) MipLevels() uint32 {
	if rt == nil {
		return 0
	}
	return rt.mipLevels
}

// Layers returns the number of array layers (1 for a 2D target, > 1 for a 2D array target), or zero for a nil receiver.
func (rt *RenderTexture) Layers() uint32 {
	if rt == nil {
		return 0
	}
	return rt.layers
}

// MipSize returns the width and height in pixels of mip level mip, or (0, 0) when rt is nil or mip is out of range.
func (rt *RenderTexture) MipSize(mip uint32) (uint32, uint32) {
	if rt == nil || mip >= rt.mipLevels || rt.width == 0 || rt.height == 0 {
		return 0, 0
	}
	return gpu.MipSize(rt.width, rt.height, mip)
}

// SamplerOptions returns the [SamplerOptions] configured for sampling rt (defaulting to [SamplerNearestClamp] for unfilterable 32-bit float formats and [SamplerLinearClamp] otherwise, which enables linear mipmap filtering when rt has mipmaps).
func (rt *RenderTexture) SamplerOptions() SamplerOptions {
	if rt == nil {
		return SamplerLinearClamp()
	}
	if rt.hasSamplerOpts {
		opts := rt.samplerOpts
		if opts.Label == "" {
			opts.Label = rt.label + ".sampler"
		}
		if rt.retained {
			opts.Retained = true
		}
		return opts
	}
	if rt.depthOnly {
		return rt.DepthSamplerOptions()
	}
	opts := defaultSamplerForFormat(rt.colorFormat)
	opts.Label = rt.label + ".sampler"
	opts.Retained = rt.retained
	return opts
}

// Sampler returns a lazily created [*GPUSampler] configured with [RenderTexture.SamplerOptions] (linear min/mag/mipmap filtering by default so minification samples mip > 0). The sampler is owned by rt and released by [RenderTexture.Close]. It returns [gpu.ErrUnsupported] when dev's samplers cannot read the color format, which can still be drawn to, read back and read with textureLoad.
func (rt *RenderTexture) Sampler(dev *gpu.Device) (*GPUSampler, error) {
	if rt == nil || !rt.Valid() {
		return nil, fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !rt.depthOnly {
		if err := checkRenderTextureSampling(dev, rt.colorFormat); err != nil {
			return nil, err
		}
	}
	return rt.sharedSampler(dev)
}

// checkRenderTextureSampling returns [gpu.ErrUnsupported] when dev's samplers cannot read a color attachment of format.
func checkRenderTextureSampling(dev *gpu.Device, format gpu.TextureFormat) error {
	if samplerReadsFormat(dev, format) {
		return nil
	}
	return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers cannot read render texture format %s on this device", format)}
}

// sharedSampler returns the sampler of [RenderTexture.Sampler], which attachments of other formats may share, without checking a format.
func (rt *RenderTexture) sharedSampler(dev *gpu.Device) (*GPUSampler, error) {
	if rt.sampler != nil && rt.sampler.Valid() {
		return rt.sampler, nil
	}
	if rt.sampler != nil {
		_ = rt.sampler.Close()
		rt.sampler = nil
	}
	var (
		samp *GPUSampler
		err  error
	)
	runInScope(rt.cx, func() {
		samp, err = NewGPUSampler(rt.cx, dev, rt.SamplerOptions())
	})
	if err != nil {
		return nil, err
	}
	rt.sampler = samp
	return samp, nil
}

// Generation returns a monotonic counter starting at 1 that increments whenever [RenderTexture.Resize] replaces the underlying GPU textures, letting callers detect when cached [BindTexture] bind groups must be rebuilt.
func (rt *RenderTexture) Generation() uint64 {
	if rt == nil {
		return 0
	}
	return rt.generation
}

// ByteSize returns the approximate GPU memory occupied by rt's active attachments (all color attachments across mip levels and layers, MSAA resolve textures when present, and optional depth), for [RenderStats] and [Budget] accounting. It is zero for a nil or closed receiver.
func (rt *RenderTexture) ByteSize() uint64 {
	if rt == nil || rt.closed || rt.width == 0 || rt.height == 0 {
		return 0
	}
	var total uint64
	for _, spec := range rt.specs {
		total += renderTextureColorBytes(rt.width, rt.height, rt.mipLevels, rt.layers, spec.format, rt.sampleCount)
	}
	total += renderTextureDepthBytes(rt.width, rt.height, rt.depthFormat, rt.sampleCount)
	return total
}

// Valid reports whether rt is open and all of its underlying GPU attachments belong to a live device.
func (rt *RenderTexture) Valid() bool {
	if rt == nil || rt.closed {
		return false
	}
	if rt.cx != nil && rt.cx.Disposed() {
		return false
	}
	if rt.depthOnly {
		return rt.depth != nil && rt.depth.Valid()
	}
	if len(rt.attachments) == 0 {
		return false
	}
	for _, att := range rt.attachments {
		if !att.valid() {
			return false
		}
	}
	if rt.depth != nil && !rt.depth.Valid() {
		return false
	}
	return true
}

// Resize reallocates all of rt's offscreen attachments (color attachments, MSAA resolve textures, and optional depth) to width x height on dev transactionally, preserving attachment formats, sample count, layer count, mipmap policy, label, retained flag, and owning scope.
//
// When rt is already valid at width x height, Resize is a no-op and returns (false, nil). If allocation of any replacement attachment fails, every previous attachment remains intact. When Resize is called after rendering passes have been recorded into rt in the current frame, prior textures are retired safely until [RenderTexture.BeginFrame] or [RenderTexture.Close] rather than closed mid-encoder; otherwise they are released immediately. On success, Generation increments and (true, nil) is returned so callers know to rebind any [BindTexture] bind groups or [CustomMaterial] textures referencing prior handles.
func (rt *RenderTexture) Resize(dev *gpu.Device, width, height uint32) (bool, error) {
	if rt == nil || rt.closed {
		return false, fmt.Errorf("%w: nil or closed render texture", ErrInvalidRenderTexture)
	}
	if width == 0 || height == 0 {
		return false, fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidRenderTexture, width, height)
	}
	if dev == nil || dev.IsLost() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if rt.cx != nil && rt.cx.Disposed() {
		return false, fmt.Errorf("%w: owning scope is disposed", ErrInvalidRenderTexture)
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (width > maxDim || height > maxDim) {
		return false, fmt.Errorf("%w: dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidRenderTexture, width, height, maxDim)
	}
	if rt.Valid() && rt.width == width && rt.height == height {
		return false, nil
	}
	nextMips := effectiveRenderTextureMipLevels(width, height, rt.requestedMips, rt.autoMips)
	if rt.depthOnly {
		nextMips = 1
	}
	nextOwner := ownedChildScope(rt.cx)
	nextTarget, nextAttachments, nextDepth, nextDepthID, err := allocateRenderTextureSet(nextOwner, dev, rt.label, width, height, nextMips, rt.layers, rt.specs, rt.depthFormat, rt.sampleCount, rt.retained)
	if err != nil {
		disposeScope(nextOwner)
		return false, err
	}
	oldSet := retiredRenderTextureSet{
		owner:        rt.owner,
		target:       rt.target,
		attachments:  rt.attachments,
		depth:        rt.depth,
		depthTrackID: rt.depthTrackID,
	}
	rt.owner = nextOwner
	rt.target = nextTarget
	rt.attachments = nextAttachments
	rt.depth = nextDepth
	rt.depthGPUTex = nil
	rt.depthTrackID = nextDepthID
	rt.width = width
	rt.height = height
	rt.mipLevels = nextMips
	rt.generation++
	wasUsed := rt.usedInFrame
	rt.usedInFrame = false
	if wasUsed {
		rt.retired = append(rt.retired, oldSet)
		if !rt.frameStarted && len(rt.retired) > renderTextureUnframedRetiredCap {
			_ = closeRenderTextureSet(&rt.retired[0])
			rt.retired = slices.Delete(rt.retired, 0, 1)
		}
	} else {
		_ = closeRenderTextureSet(&oldSet)
	}
	return true, nil
}

// PassDesc builds a [gpu.RenderPassDesc] targeting all of rt's color (and optional resolve and depth/stencil) attachments at mip 0, layer 0, clearing every color attachment to clearColor and depth to clearDepth. For per-attachment clear colors on multi-attachment targets, use [RenderTexture.ClearPassDesc].
func (rt *RenderTexture) PassDesc(label string, clearColor core.Color, clearDepth float32) gpu.RenderPassDesc {
	if rt == nil || !rt.Valid() {
		return gpu.RenderPassDesc{Label: label}
	}
	desc, err := rt.PassDescFor(0, 0, label, clearColor, clearDepth)
	if err != nil {
		return gpu.RenderPassDesc{Label: label}
	}
	return desc
}

// PassDescFor builds a [gpu.RenderPassDesc] targeting a specific mip level and array layer across all of rt's color attachments, clearing every color attachment to clearColor and (on mip 0 when a depth attachment exists) depth to clearDepth.
//
// Rendering to mip > 0 targets the single-sampled color/resolve textures and omits any full-resolution depth attachment so attachment dimensions always match. Returns an error wrapping [ErrInvalidRenderTexture] when rt is nil/invalid or mip/layer is out of bounds.
func (rt *RenderTexture) PassDescFor(mip, layer uint32, label string, clearColor core.Color, clearDepth float32) (gpu.RenderPassDesc, error) {
	return rt.buildPassDesc(mip, layer, label, gpu.LoadClear, nil, &clearColor, clearDepth)
}

// BeginPass begins a [gpu.RenderPass] on enc targeting rt (mip 0, layer 0), clearing color to clearColor and depth (when present) to 1. It returns nil if enc is nil or rt is not valid.
func (rt *RenderTexture) BeginPass(enc *gpu.Encoder, clearColor core.Color) *gpu.RenderPass {
	if enc == nil || !rt.Valid() {
		return nil
	}
	return enc.BeginRenderPass(rt.PassDesc(rt.label, clearColor, 1))
}

// BeginPassFor begins a [gpu.RenderPass] on enc targeting (mip, layer) of rt, clearing color to clearColor and (on mip 0 when present) depth to 1.
func (rt *RenderTexture) BeginPassFor(enc *gpu.Encoder, mip, layer uint32, clearColor core.Color) (*gpu.RenderPass, error) {
	if enc == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil encoder"}
	}
	desc, err := rt.PassDescFor(mip, layer, rt.label, clearColor, 1)
	if err != nil {
		return nil, err
	}
	return enc.BeginRenderPass(desc), nil
}

// BeginFramePass begins a [gpu.RenderPass] on frame targeting rt, clearing color to clearColor and depth (when present) to 1. It returns nil if frame is nil or rt is not valid.
func (rt *RenderTexture) BeginFramePass(frame *gpu.Frame, clearColor core.Color) *gpu.RenderPass {
	if frame == nil || !rt.Valid() {
		return nil
	}
	return frame.BeginRenderPass(rt.PassDesc(rt.label, clearColor, 1))
}

// GenerateMipmaps populates mip levels 1..MipLevels-1 from mip 0 across every color attachment and array layer of rt.
//
// When dev supports [gpu.Features].MipmapGeneration, GenerateMipmaps delegates to [gpu.Device.GenerateMipmaps]. Otherwise (or if the backend reports [gpu.ErrUnsupported]), it runs a pass-ordered fullscreen 2x2 box-downsample shader chain via [RenderTexture.GenerateMipmapsPass] and submits it on dev. Call after submitting the pass that rendered mip 0; for mid-encoder pass-ordered mipmap generation within the same submission, call [RenderTexture.GenerateMipmapsPass].
func (rt *RenderTexture) GenerateMipmaps(dev *gpu.Device) error {
	if rt == nil || !rt.Valid() {
		return fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if rt.mipLevels <= 1 {
		return nil
	}
	if dev.Features().MipmapGeneration {
		allSupported := true
		for i := range rt.attachments {
			err := dev.GenerateMipmaps(rt.attachments[i].sampleTexture())
			if err != nil {
				if errors.Is(err, gpu.ErrUnsupported) {
					allSupported = false
					break
				}
				return err
			}
		}
		if allSupported {
			return nil
		}
	}
	enc := dev.BeginEncoder()
	if err := rt.GenerateMipmapsPass(dev, enc); err != nil {
		return err
	}
	dev.Submit(enc.Finish())
	return nil
}

// GenerateMipmapsPass records pass-ordered fullscreen 2x2 box-downsample render passes on target (a [*gpu.Encoder] or [*gpu.Frame]) populating mip levels 1..MipLevels-1 from mip 0 across every color attachment and array layer of rt.
//
// Because each downsample writes through per-mip scratch textures rather than binding rt as both sampled input and color attachment in the same pass, GenerateMipmapsPass works across every GPU backend (including WebGPU, Metal, Direct3D 11, OpenGL, WebGL 2, and the software device) and executes strictly in render-pass order within the same encoder.
func (rt *RenderTexture) GenerateMipmapsPass(dev *gpu.Device, target RenderPassTarget) error {
	if rt == nil || !rt.Valid() {
		return fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if rt.mipLevels <= 1 {
		return nil
	}
	rt.usedInFrame = true
	for i := range rt.attachments {
		if rt.attachments[i].mipGen == nil {
			lbl := rt.specs[i].label + ".mipgen"
			rt.attachments[i].mipGen = newMipDownsampler(rt.owner, lbl, "render_target", rt.retained)
		}
		var err error
		runInScope(rt.owner, func() {
			err = rt.attachments[i].mipGen.Record(dev, target, rt.attachments[i].sampleTexture())
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Close releases rt's underlying GPU attachments, any retired attachments, cached samplers, and mipmap helper resources immediately rather than waiting for its owning scope to dispose. It is safe to call on a nil receiver or more than once.
func (rt *RenderTexture) Close() error {
	if rt == nil || rt.closed {
		return nil
	}
	rt.closed = true
	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	record(rt.releaseRetired())
	if rt.sampler != nil {
		record(rt.sampler.Close())
		rt.sampler = nil
	}
	if rt.depthSampler != nil {
		record(rt.depthSampler.Close())
		rt.depthSampler = nil
	}
	for i, s := range rt.attSamplers {
		if s != nil {
			record(s.Close())
			rt.attSamplers[i] = nil
		}
	}
	rt.attSamplers = nil
	active := retiredRenderTextureSet{
		owner:        rt.owner,
		target:       rt.target,
		attachments:  rt.attachments,
		depth:        rt.depth,
		depthTrackID: rt.depthTrackID,
	}
	rt.owner = nil
	rt.target = nil
	rt.attachments = nil
	rt.depth = nil
	rt.depthGPUTex = nil
	rt.depthTrackID = 0
	record(closeRenderTextureSet(&active))
	return first
}

// ViewportRect describes a normalized sub-rectangle of a render target in [0, 1] top-left coordinates (matching NSGo's GPU viewport and scissor convention), together with its clip-depth range [MinDepth, MaxDepth].
//
// The zero value (Width == 0 && Height == 0) represents the full target [0, 0, 1, 1] with depth range [0, 1]. A depth range of [0, 0] also means [0, 1], so a viewport cannot pin depth to exactly 0.
type ViewportRect struct {
	X        float32
	Y        float32
	Width    float32
	Height   float32
	MinDepth float32
	MaxDepth float32
}

// FullViewport returns a [ViewportRect] covering the entire render target with depth range [0, 1].
func FullViewport() ViewportRect {
	return ViewportRect{X: 0, Y: 0, Width: 1, Height: 1, MinDepth: 0, MaxDepth: 1}
}

// ViewportFromPixels converts a pixel-space top-left rectangle into a normalized [ViewportRect] relative to a target of size targetWidth x targetHeight. Returns the zero ViewportRect if targetWidth or targetHeight is non-positive.
func ViewportFromPixels(x, y, width, height float32, targetWidth, targetHeight int) ViewportRect {
	if targetWidth <= 0 || targetHeight <= 0 {
		return ViewportRect{}
	}
	tw := float32(targetWidth)
	th := float32(targetHeight)
	return ViewportRect{
		X:        x / tw,
		Y:        y / th,
		Width:    width / tw,
		Height:   height / th,
		MinDepth: 0,
		MaxDepth: 1,
	}
}

// SplitScreenSideBySide returns count equal-width full-height [ViewportRect] columns arranged left to right across the target (for example, 2-player side-by-side split screen). Returns nil if count <= 0.
func SplitScreenSideBySide(count int) []ViewportRect {
	if count <= 0 {
		return nil
	}
	out := make([]ViewportRect, count)
	step := float32(1) / float32(count)
	for i := range count {
		x0 := float32(i) / float32(count)
		w := step
		if i == count-1 {
			w = 1 - x0
		}
		out[i] = ViewportRect{X: x0, Y: 0, Width: w, Height: 1, MinDepth: 0, MaxDepth: 1}
	}
	return out
}

// SplitScreenStacked returns count equal-height full-width [ViewportRect] rows arranged top to bottom down the target. Returns nil if count <= 0.
func SplitScreenStacked(count int) []ViewportRect {
	if count <= 0 {
		return nil
	}
	out := make([]ViewportRect, count)
	step := float32(1) / float32(count)
	for i := range count {
		y0 := float32(i) / float32(count)
		h := step
		if i == count-1 {
			h = 1 - y0
		}
		out[i] = ViewportRect{X: 0, Y: y0, Width: 1, Height: h, MinDepth: 0, MaxDepth: 1}
	}
	return out
}

// SplitScreenHorizontal arranges count viewports horizontally side by side across the X axis (alias of [SplitScreenSideBySide]).
func SplitScreenHorizontal(count int) []ViewportRect {
	return SplitScreenSideBySide(count)
}

// SplitScreenVertical arranges count viewports vertically stacked down the Y axis (alias of [SplitScreenStacked]).
func SplitScreenVertical(count int) []ViewportRect {
	return SplitScreenStacked(count)
}

// SplitScreenQuad returns four quadrant [ViewportRect] tiles ordered top-left, top-right, bottom-left, bottom-right for 4-player split screen.
func SplitScreenQuad() [4]ViewportRect {
	return [4]ViewportRect{
		{X: 0, Y: 0, Width: 0.5, Height: 0.5, MinDepth: 0, MaxDepth: 1},
		{X: 0.5, Y: 0, Width: 0.5, Height: 0.5, MinDepth: 0, MaxDepth: 1},
		{X: 0, Y: 0.5, Width: 0.5, Height: 0.5, MinDepth: 0, MaxDepth: 1},
		{X: 0.5, Y: 0.5, Width: 0.5, Height: 0.5, MinDepth: 0, MaxDepth: 1},
	}
}

// Validate checks that r has finite coordinates within [0, 1], valid non-zero dimensions (or an all-zero full-target default), and a valid depth range 0 <= MinDepth <= MaxDepth <= 1. Every error wraps [ErrInvalidViewport].
func (r ViewportRect) Validate() error {
	if !finite(r.X) || !finite(r.Y) || !finite(r.Width) || !finite(r.Height) || !finite(r.MinDepth) || !finite(r.MaxDepth) {
		return fmt.Errorf("%w: viewport contains non-finite values", ErrInvalidViewport)
	}
	const eps = 1e-5
	if r.MinDepth < 0 || r.MinDepth > 1 || r.MaxDepth < 0 || r.MaxDepth > 1 {
		return fmt.Errorf("%w: depth range [%g, %g] outside [0, 1]", ErrInvalidViewport, r.MinDepth, r.MaxDepth)
	}
	maxD := r.MaxDepth
	if r.MinDepth == 0 && maxD == 0 {
		maxD = 1
	}
	if r.MinDepth > maxD {
		return fmt.Errorf("%w: MinDepth %g exceeds MaxDepth %g", ErrInvalidViewport, r.MinDepth, maxD)
	}
	if r.X == 0 && r.Y == 0 && r.Width == 0 && r.Height == 0 {
		return nil
	}
	if r.X < 0 || r.Y < 0 || r.Width <= 0 || r.Height <= 0 {
		return fmt.Errorf("%w: origin (%g, %g) must be >= 0 and size (%g, %g) must be > 0", ErrInvalidViewport, r.X, r.Y, r.Width, r.Height)
	}
	if r.X+r.Width > 1+eps || r.Y+r.Height > 1+eps {
		return fmt.Errorf("%w: rect (%g, %g, %g, %g) exceeds [0, 1] bounds", ErrInvalidViewport, r.X, r.Y, r.Width, r.Height)
	}
	return nil
}

// Normalized returns r with zero defaults filled in: an all-zero spatial rect becomes [0, 0, 1, 1] and a zero depth range becomes [0, 1].
func (r ViewportRect) Normalized() ViewportRect {
	if r.X == 0 && r.Y == 0 && r.Width == 0 && r.Height == 0 {
		r.Width = 1
		r.Height = 1
	}
	if r.MinDepth == 0 && r.MaxDepth == 0 {
		r.MaxDepth = 1
	}
	return r
}

// PixelViewport is a resolved, target-clamped pixel rectangle ready to apply to a [gpu.RenderPass] with [PixelViewport.Apply].
type PixelViewport struct {
	X        int32
	Y        int32
	Width    int32
	Height   int32
	MinDepth float32
	MaxDepth float32
}

// Resolve converts r into clamped pixel coordinates for a render target of size targetWidth x targetHeight. Both left/right and top/bottom edges are rounded independently so adjacent split-screen rects tile seamlessly with zero gaps and zero pixel overlap across seams. Returns (zero, false) if r is invalid, target dimensions are non-positive, or the resolved pixel area is empty.
func (r ViewportRect) Resolve(targetWidth, targetHeight int) (PixelViewport, bool) {
	if targetWidth <= 0 || targetHeight <= 0 || r.Validate() != nil {
		return PixelViewport{}, false
	}
	n := r.Normalized()
	tw := float64(targetWidth)
	th := float64(targetHeight)

	x0 := clampInt32(int(math.Round(float64(n.X)*tw)), 0, targetWidth)
	x1 := clampInt32(int(math.Round(float64(n.X+n.Width)*tw)), 0, targetWidth)
	y0 := clampInt32(int(math.Round(float64(n.Y)*th)), 0, targetHeight)
	y1 := clampInt32(int(math.Round(float64(n.Y+n.Height)*th)), 0, targetHeight)
	w := x1 - x0
	h := y1 - y0
	if w <= 0 || h <= 0 {
		return PixelViewport{}, false
	}
	return PixelViewport{
		X:        x0,
		Y:        y0,
		Width:    w,
		Height:   h,
		MinDepth: n.MinDepth,
		MaxDepth: n.MaxDepth,
	}, true
}

func (r ViewportRect) validateScissor() error {
	if !finite(r.X) || !finite(r.Y) || !finite(r.Width) || !finite(r.Height) {
		return fmt.Errorf("%w: scissor contains non-finite values", ErrInvalidViewport)
	}
	if r.Width < 0 || r.Height < 0 {
		return fmt.Errorf("%w: scissor size (%g, %g) must be >= 0", ErrInvalidViewport, r.Width, r.Height)
	}
	return nil
}

// ResolveScissor converts r into pixel coordinates clamped strictly to [0, targetWidth] x [0, targetHeight] for use with [gpu.RenderPass.SetScissor]. Unlike [ViewportRect.Resolve], r may lie partially or completely outside [0, 1] or have zero width/height; if the clamped pixel intersection is empty (or target dimensions are non-positive or r has non-finite or negative size), ResolveScissor returns (zero, false) so callers can safely skip drawing instead of passing an out-of-bounds or zero-area rect to the GPU.
func (r ViewportRect) ResolveScissor(targetWidth, targetHeight int) (PixelViewport, bool) {
	if targetWidth <= 0 || targetHeight <= 0 || r.validateScissor() != nil {
		return PixelViewport{}, false
	}
	if r.Width == 0 || r.Height == 0 {
		return PixelViewport{}, false
	}
	tw := float64(targetWidth)
	th := float64(targetHeight)
	clampF64 := func(v, hi float64) float64 {
		if v < 0 {
			return 0
		}
		if v > hi {
			return hi
		}
		return v
	}

	x0 := int32(math.Round(clampF64(float64(r.X)*tw, tw)))
	x1 := int32(math.Round(clampF64((float64(r.X)+float64(r.Width))*tw, tw)))
	y0 := int32(math.Round(clampF64(float64(r.Y)*th, th)))
	y1 := int32(math.Round(clampF64((float64(r.Y)+float64(r.Height))*th, th)))
	w := x1 - x0
	h := y1 - y0
	if w <= 0 || h <= 0 {
		return PixelViewport{}, false
	}
	return PixelViewport{
		X:      x0,
		Y:      y0,
		Width:  w,
		Height: h,
	}, true
}

// Aspect returns the resolved pixel aspect ratio (width / height) of r inside a target of size targetWidth x targetHeight, or zero if resolution fails.
func (r ViewportRect) Aspect(targetWidth, targetHeight int) float32 {
	pv, ok := r.Resolve(targetWidth, targetHeight)
	if !ok {
		return 0
	}
	return pv.Aspect()
}

// Aspect returns Width / Height, or zero when Width or Height is non-positive.
func (p PixelViewport) Aspect() float32 {
	if p.Width <= 0 || p.Height <= 0 {
		return 0
	}
	return float32(p.Width) / float32(p.Height)
}

// Apply sets both the rasterizer viewport and the matching pixel scissor rect on pass so draws stay strictly inside p with zero bleed across split seams.
func (p PixelViewport) Apply(pass *gpu.RenderPass) {
	if pass == nil || p.Width <= 0 || p.Height <= 0 {
		return
	}
	pass.SetViewport(float32(p.X), float32(p.Y), float32(p.Width), float32(p.Height), p.MinDepth, p.MaxDepth)
	pass.SetScissor(p.X, p.Y, p.Width, p.Height)
}

// ApplyViewport sets only the rasterizer viewport rectangle and depth range on pass without modifying the active scissor rect.
func (p PixelViewport) ApplyViewport(pass *gpu.RenderPass) {
	if pass == nil || p.Width <= 0 || p.Height <= 0 {
		return
	}
	pass.SetViewport(float32(p.X), float32(p.Y), float32(p.Width), float32(p.Height), p.MinDepth, p.MaxDepth)
}

// ApplyScissor sets only the pixel scissor rectangle on pass without modifying the active viewport.
func (p PixelViewport) ApplyScissor(pass *gpu.RenderPass) {
	if pass == nil || p.Width <= 0 || p.Height <= 0 {
		return
	}
	pass.SetScissor(p.X, p.Y, p.Width, p.Height)
}

// ApplyWithScissor sets the rasterizer viewport to p and the scissor rectangle independently to scissor on pass.
func (p PixelViewport) ApplyWithScissor(pass *gpu.RenderPass, scissor PixelViewport) {
	if pass == nil || p.Width <= 0 || p.Height <= 0 || scissor.Width <= 0 || scissor.Height <= 0 {
		return
	}
	pass.SetViewport(float32(p.X), float32(p.Y), float32(p.Width), float32(p.Height), p.MinDepth, p.MaxDepth)
	pass.SetScissor(scissor.X, scissor.Y, scissor.Width, scissor.Height)
}

// Bounds converts p from physical pixels to a [core.Bounds] in logical points for 2D overlay helpers such as [DebugDraw.Flush], [Gizmo.DrawGizmo], and [BillboardRenderer.Draw], which draw into a [*core.Drawing] measured in points. pixelsPerPoint is the surface's content scale: its width in pixels (frame.Size) divided by the view's width in points. A non-positive or non-finite pixelsPerPoint is treated as 1.
func (p PixelViewport) Bounds(pixelsPerPoint float32) core.Bounds {
	s := pixelsPerPoint
	if !(s > 0) || !finite(s) {
		s = 1
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(float32(p.X) / s), Y: core.Points(float32(p.Y) / s)},
		Size:   core.Size{Width: core.Points(float32(p.Width) / s), Height: core.Points(float32(p.Height) / s)},
	}
}

func clampInt32(v, lo, hi int) int32 {
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	return int32(v)
}

// LayerMatches reports whether an object's layer bitmask intersects a camera's layer mask, using the same bitmask convention as [scene3d.Node.Layer].
func LayerMatches(objectLayer, cameraMask uint32) bool {
	return objectLayer&cameraMask != 0
}

// LayeredDrawItem pairs a [DrawItem] with a 32-bit layer bitmask matching [scene3d.Node.Layer] for per-camera layer filtering before [Queue.Build].
type LayeredDrawItem struct {
	Item  DrawItem
	Layer uint32
}

// FilterLayeredItems appends every item in src whose Layer intersects mask to dst and returns the extended slice. A zero mask matches nothing, unlike a zero [CameraView.LayerMask]; pass [ViewportContext.LayerMask]. Pass dst[:0] with preallocated capacity for zero steady-state allocations per camera view.
func FilterLayeredItems(src []LayeredDrawItem, mask uint32, dst []DrawItem) []DrawItem {
	if mask == 0 {
		return dst
	}
	for i := range src {
		if src[i].Layer&mask != 0 {
			dst = append(dst, src[i].Item)
		}
	}
	return dst
}

// FilterNodesByLayer appends every non-nil node in src whose Layer intersects mask to dst and returns the extended slice. It tests the layer only: hidden or disabled nodes (Visible or Enabled false on the node or an ancestor) are included, so skip them yourself as the scene3d decal path does. A zero mask matches nothing, unlike a zero [CameraView.LayerMask]; pass [ViewportContext.LayerMask]. Pass dst[:0] with preallocated capacity for zero steady-state allocations per camera view.
func FilterNodesByLayer(src []*scene3d.Node, mask uint32, dst []*scene3d.Node) []*scene3d.Node {
	if mask == 0 {
		return dst
	}
	for _, n := range src {
		if n != nil && n.Layer&mask != 0 {
			dst = append(dst, n)
		}
	}
	return dst
}

// CameraView describes one camera pass rendered by [ViewportRenderer]: either an offscreen render-to-texture pass (Target != nil) or a viewport on the main surface (Target == nil).
type CameraView struct {
	// Name is an optional label used in GPU pass labels and diagnostics.
	Name string
	// Camera supplies the viewpoint and projection. Required for active views.
	Camera *scene3d.Camera
	// Target directs this camera into an offscreen [RenderTexture]. Offscreen views always execute before main-surface views (Target == nil) so their textures are ready to sample as material textures in the same frame.
	Target *RenderTexture
	// Viewport selects the normalized sub-rectangle of Target (or the main surface) to render into. The zero value covers the entire target.
	Viewport ViewportRect
	// Scissor optionally sets an independent normalized scissor rectangle in [0, 1] top-left coordinates, decoupled from Viewport. When nil, the scissor matches the resolved Viewport. Coordinates are clamped to target pixel bounds [0, W] x [0, H]; if the clamped pixel rect is empty (zero area or outside the target), the view's draw callback is skipped safely without passing an invalid scissor rect to the GPU.
	Scissor *ViewportRect
	// LayerMask selects which [scene3d.Node.Layer] bits this camera sees. Zero defaults to Camera.EffectiveLayerMask() (which itself defaults zero to [scene3d.LayerAll]) via [CameraView.EffectiveLayerMask] so struct literals inherit the camera's layer mask or render all layers unless restricted; to render nothing, set Disabled. This differs from [FilterLayeredItems], [FilterNodesByLayer] and [scene3d.Decal.LayerMask], where a zero mask matches nothing, so filter with [ViewportContext.LayerMask], which is already the effective mask.
	LayerMask uint32
	// Priority orders views ascending within the offscreen phase and within the main-surface phase; ties preserve input slice order.
	Priority int
	// ClearColor sets the clear color when this view opens a clearing pass. Only the view that opens a pass clears: a view that shares the pass of the view before it (consecutive viewports on one target, such as split-screen players) or continues it with ResetDepth/ResetStencil keeps the color already there, so give such views distinct backgrounds by drawing a full-viewport quad first. On the main surface, zero falls back to [SurfaceDesc.ClearColor] unless HasClearColor is true.
	ClearColor core.Color
	// HasClearColor forces ClearColor to be used verbatim (including transparent black, core.Color(0)) instead of falling back to [SurfaceDesc.ClearColor] on the main surface.
	HasClearColor bool
	// ClearDepth sets the depth clear value for a pass this view opens, or for the depth clear ResetDepth requests. When zero and HasClearDepth is false, defaults to [SurfaceDesc.ClearDepth] (on the main surface when set), otherwise 0.0 when Camera.Projection.ReversedZ is true and 1.0 otherwise. Set HasClearDepth to true to clear to an explicit 0.0 regardless of SurfaceDesc or Camera.Projection.ReversedZ.
	ClearDepth float32
	// HasClearDepth forces ClearDepth to be used verbatim (including 0.0 for reversed-Z passes) without falling back to [SurfaceDesc.ClearDepth] or 1.0.
	HasClearDepth bool
	// ClearStencil sets the stencil clear value when this view clears stencil (initial pass with LoadStencil == gpu.LoadClear or continuation pass with ResetStencil == true).
	ClearStencil uint32
	// LoadColor controls whether the first pass targeting this view's target in a frame clears color ([gpu.LoadClear], the zero default) or preserves existing contents ([gpu.LoadLoad]). A later view that returns to an offscreen target after views on another target always loads color and depth, so what the earlier views drew is kept; set ResetDepth or ResetStencil on it to clear depth or stencil instead.
	LoadColor gpu.LoadOp
	// LoadDepth controls whether the first pass targeting this view's target in a frame clears depth ([gpu.LoadClear], the zero default) or preserves existing depth ([gpu.LoadLoad]).
	LoadDepth gpu.LoadOp
	// LoadStencil controls whether the first pass targeting this view's target in a frame clears stencil ([gpu.LoadClear], the zero default) or preserves existing stencil ([gpu.LoadLoad]).
	LoadStencil gpu.LoadOp
	// ResetDepth forces a continuation pass with preserved color ([gpu.LoadLoad]) and a fresh depth clear ([gpu.LoadClear]) when this view shares a target with a preceding view (for example, an overlapping picture-in-picture 3D minimap drawn over a full-screen 3D view). Stencil is preserved unless ResetStencil is also true. Leave false for non-overlapping split-screen viewports so they share a single GPU render pass.
	ResetDepth bool
	// ResetStencil forces a continuation pass with preserved color ([gpu.LoadLoad]) and a fresh stencil clear ([gpu.LoadClear] using ClearStencil) when this view shares a target with a preceding view. Depth is preserved unless ResetDepth is also true.
	ResetStencil bool
	// PreserveAspect keeps Camera.Projection.Aspect unchanged instead of adjusting a per-view copy of the camera to match the resolved viewport's pixel aspect ratio.
	PreserveAspect bool
	// Disabled skips this view when true.
	Disabled bool
}

// NewCameraView returns a [CameraView] targeting the full main surface with ClearDepth initialized for cam's depth convention (0 with HasClearDepth for reversed-Z cameras, 1 otherwise) and LayerMask initialized from cam.EffectiveLayerMask() (or [scene3d.LayerAll] when cam is nil).
func NewCameraView(cam *scene3d.Camera) CameraView {
	mask := scene3d.LayerAll
	clearDepth := float32(1)
	hasClearDepth := false
	if cam != nil {
		mask = cam.EffectiveLayerMask()
		if cam.Projection.ReversedZ {
			clearDepth = 0
			hasClearDepth = true
		}
	}
	return CameraView{
		Camera:        cam,
		Viewport:      FullViewport(),
		LayerMask:     mask,
		ClearDepth:    clearDepth,
		HasClearDepth: hasClearDepth,
	}
}

// EffectiveLayerMask returns v.LayerMask, defaulting zero to v.Camera.EffectiveLayerMask() (or [scene3d.LayerAll] when v.Camera is nil).
func (v CameraView) EffectiveLayerMask() uint32 {
	if v.LayerMask == 0 {
		if v.Camera != nil {
			return v.Camera.EffectiveLayerMask()
		}
		return scene3d.LayerAll
	}
	return v.LayerMask
}

func effectiveViewClearColor(v CameraView, surface SurfaceDesc) core.Color {
	if v.HasClearColor {
		return v.ClearColor
	}
	if v.Target == nil && v.ClearColor == 0 {
		return surface.ClearColor
	}
	return v.ClearColor
}

func effectiveViewClearDepth(v CameraView, surface SurfaceDesc) float32 {
	if v.HasClearDepth {
		return v.ClearDepth
	}
	if v.ClearDepth != 0 {
		return v.ClearDepth
	}
	if v.Target == nil {
		if surface.HasClearDepth {
			return surface.ClearDepth
		}
		if surface.ClearDepth != 0 {
			return surface.ClearDepth
		}
	}
	if v.Camera != nil && v.Camera.Projection.ReversedZ {
		return 0
	}
	return 1
}

// OrderCameraViews appends the indices of active (non-disabled) views from views to dst in deterministic execution order: offscreen views (Target != nil) first, then main-surface views (Target == nil), each ordered stably by ascending Priority. Passing dst[:0] with capacity len(views) allocates nothing.
func OrderCameraViews(views []CameraView, dst []int) []int {
	start := len(dst)
	for i := range views {
		if views[i].Disabled {
			continue
		}
		dst = append(dst, i)
	}
	slices.SortStableFunc(dst[start:], func(a, b int) int {
		aOff := views[a].Target != nil
		bOff := views[b].Target != nil
		if aOff != bOff {
			if aOff {
				return -1
			}
			return 1
		}
		return cmp.Compare(views[a].Priority, views[b].Priority)
	})
	return dst
}

// SurfaceDesc describes the main on-screen render surface passed to [ViewportRenderer.RenderEncoder] or [ViewportRenderer.RenderFrame].
type SurfaceDesc struct {
	// Width and Height in pixels. In [ViewportRenderer.RenderFrame], leaving either non-positive fills both from frame.Size().
	Width  int
	Height int
	// HasDepth attaches the surface's depth buffer when true (set true when gpu.ViewProps.DepthFormat or gpu.NewSoftwareRenderer's depth format is set).
	HasDepth bool
	// ClearColor is the fallback clear color for the main surface when the first main-surface view has a zero ClearColor and HasClearColor is false.
	ClearColor core.Color
	// ClearDepth is the fallback depth clear value for the main surface (0 defaults to 1 unless HasClearDepth is true or the view's camera uses ReversedZ).
	ClearDepth float32
	// HasClearDepth forces ClearDepth (including 0.0 for reversed-Z) to be used as the main surface's fallback depth clear value.
	HasClearDepth bool
}

// ViewportContext carries the resolved camera, layer mask, pixel viewport, per-view camera bind group, and active [gpu.RenderPass] for one view rendered by [ViewportRenderer].
type ViewportContext struct {
	// ViewIndex is the index of this view in the caller's original views slice.
	ViewIndex int
	// View is the CameraView being rendered.
	View CameraView
	// Camera is a per-view copy of View.Camera with Projection.Aspect matched to Viewport (unless View.PreserveAspect is true) and LayerMask set to View.EffectiveLayerMask(). View.Camera is never mutated.
	Camera scene3d.Camera
	// Uniform is the [CameraUniform] uploaded into CameraBindGroup for this view.
	Uniform CameraUniform
	// LayerMask is View.EffectiveLayerMask().
	LayerMask uint32
	// Viewport is the resolved, clamped pixel rectangle already applied to Pass via SetViewport.
	Viewport PixelViewport
	// Scissor is the resolved, clamped pixel scissor rectangle already applied to Pass via SetScissor. When View.Scissor is nil, Scissor equals Viewport.
	Scissor PixelViewport
	// CameraBindGroup is the per-view uniform bind group already bound at [CameraGroup] on Pass.
	CameraBindGroup *gpu.BindGroup
	// Pass is the active [gpu.RenderPass]. Do not call Pass.End(); the renderer ends passes automatically when switching targets or finishing the frame.
	Pass *gpu.RenderPass
	// FrameCapture is the active [FrameCapture] attached to the [ViewportRenderer] when armed for this frame, or nil when no capture is active.
	FrameCapture *FrameCapture
}

type viewportCameraSlot struct {
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

type resolvedCameraView struct {
	origIndex    int
	view         CameraView
	cam          scene3d.Camera
	uniform      CameraUniform
	pixelVP      PixelViewport
	pixelScissor PixelViewport
	skipDraw     bool
	layerMask    uint32
}

// ViewportRenderer orchestrates multi-camera frames combining offscreen render-to-texture passes ([RenderTexture]) and multiple viewports on the same target (such as side-by-side split screen or picture-in-picture overlays).
//
// Each active view receives its own retained camera uniform buffer bound at [CameraGroup] so multiple cameras rendered within one [gpu.Encoder] or [gpu.Frame] never overwrite each other's uniform data before GPU execution. Adjacent views targeting the same surface share a single [gpu.RenderPass] unless a view requests [CameraView.ResetDepth] or [CameraView.ResetStencil].
//
// The uniform slots are reused by every call, so call [ViewportRenderer.RenderFrame] or [ViewportRenderer.RenderEncoder] at most once per submitted frame or command buffer: a second call on the same renderer before submission overwrites the first call's camera uniforms before the GPU runs its passes. Use a separate ViewportRenderer for each call that shares one submission.
type ViewportRenderer struct {
	cx         *core.Scope
	dev        *gpu.Device
	camLayout  *gpu.BindGroupLayout
	ownsLayout bool
	slots      []viewportCameraSlot
	order      []int
	resolved   []resolvedCameraView
	started    []*RenderTexture
	scratch    [CameraUniformSize]byte
	capture    *FrameCapture
	closed     bool
}

// SetFrameCapture attaches fc to r so that whenever fc is armed, [ViewportRenderer.RenderFrame] and [ViewportRenderer.RenderEncoder] record each render pass and pass target metadata into fc and expose fc via [ViewportContext.FrameCapture]. Passing nil detaches capture.
func (r *ViewportRenderer) SetFrameCapture(fc *FrameCapture) {
	if r == nil {
		return
	}
	r.capture = fc
}

// FrameCapture returns the [FrameCapture] attached to r, or nil.
func (r *ViewportRenderer) FrameCapture() *FrameCapture {
	if r == nil {
		return nil
	}
	return r.capture
}

// NewViewportRenderer creates a [ViewportRenderer] on dev scoped to cx, with a shared camera bind group layout matching [CameraGroup] and [CameraWGSL]. Pipelines rendering through the renderer list [ViewportRenderer.CameraLayout] at [CameraGroup].
func NewViewportRenderer(cx *core.Scope, dev *gpu.Device) (*ViewportRenderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	layout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.camera",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		return nil, err
	}
	return &ViewportRenderer{
		cx:         cx,
		dev:        dev,
		camLayout:  layout,
		ownsLayout: true,
	}, nil
}

// NewViewportRendererWithLayout creates a [ViewportRenderer] that binds its per-view camera uniform buffers against an existing camera bind group layout (for example, [CameraBuffer.Layout]). Closing the renderer does not close camLayout.
func NewViewportRendererWithLayout(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout) (*ViewportRenderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	return &ViewportRenderer{
		cx:         cx,
		dev:        dev,
		camLayout:  camLayout,
		ownsLayout: false,
	}, nil
}

// CameraLayout returns the bind group layout pipelines list at [CameraGroup] when drawing through r, or nil for a nil receiver.
func (r *ViewportRenderer) CameraLayout() *gpu.BindGroupLayout {
	if r == nil {
		return nil
	}
	return r.camLayout
}

// Valid reports whether r is open and its camera bind group layout belongs to a live device.
func (r *ViewportRenderer) Valid() bool {
	return r != nil && !r.closed && r.camLayout.Valid()
}

// Close releases all GPU resources owned by r (its per-view uniform buffers, bind groups, and camera layout when created by [NewViewportRenderer]). Safe to call on a nil receiver or more than once.
func (r *ViewportRenderer) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true
	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for i := range r.slots {
		untrackGPUResource(r.slots[i].trackID)
		r.slots[i].trackID = 0
		if r.slots[i].group != nil {
			record(r.slots[i].group.Close())
		}
		if r.slots[i].buf != nil {
			record(r.slots[i].buf.Close())
		}
	}
	r.slots = nil
	if r.ownsLayout && r.camLayout != nil {
		record(r.camLayout.Close())
	}
	return first
}

// RenderFrame renders all active views in execution order (offscreen [RenderTexture] views first, then main-surface viewports) into frame. When surface.Width or surface.Height is non-positive, both default to frame.Size(). It does not call frame.Submit(); the caller submits once all work is recorded.
func (r *ViewportRenderer) RenderFrame(frame *gpu.Frame, surface SurfaceDesc, views []CameraView, draw func(ViewportContext)) error {
	if frame == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil frame"}
	}
	if surface.Width <= 0 || surface.Height <= 0 {
		surface.Width, surface.Height = frame.Size()
	}
	frame.PushDebugGroup("render3d.viewport")
	defer frame.PopDebugGroup()
	return r.renderWith(frame.Device(), surface, views, frame.BeginRenderPass, draw)
}

// RenderEncoder renders all active views in execution order (offscreen [RenderTexture] views first, then main-surface viewports) into enc (for example on [gpu.NewSoftwareRenderer]), creating per-view camera bind groups on the device enc records for. The caller submits enc.Finish().
func (r *ViewportRenderer) RenderEncoder(enc *gpu.Encoder, surface SurfaceDesc, views []CameraView, draw func(ViewportContext)) error {
	if enc == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil encoder"}
	}
	enc.PushDebugGroup("render3d.viewport")
	defer enc.PopDebugGroup()
	return r.renderWith(enc.Device(), surface, views, enc.BeginRenderPass, draw)
}

func (r *ViewportRenderer) ensureSlot(dev *gpu.Device, index int) (viewportCameraSlot, error) {
	if index < len(r.slots) {
		s := r.slots[index]
		if s.buf.Valid() && s.group.Valid() {
			return s, nil
		}
		untrackGPUResource(s.trackID)
		if s.group != nil {
			_ = s.group.Close()
		}
		if s.buf != nil {
			_ = s.buf.Close()
		}
	} else {
		for len(r.slots) <= index {
			r.slots = append(r.slots, viewportCameraSlot{})
		}
	}

	buf, err := dev.CreateBuffer(r.cx, gpu.BufferDesc{
		Label:    "render3d.viewport.camera",
		Size:     CameraUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: true,
	})
	if err != nil {
		return viewportCameraSlot{}, err
	}
	group, err := dev.CreateBindGroupDesc(r.cx, gpu.BindGroupDesc{
		Label:   "render3d.viewport.camera",
		Layout:  r.camLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: CameraUniformSize}},
	})
	if err != nil {
		_ = buf.Close()
		return viewportCameraSlot{}, err
	}
	trackID := trackGPUResource(r.cx, GPUResource{
		Label: "render3d.viewport.camera",
		Kind:  GPUResourceBuffer,
		Bytes: CameraUniformSize,
		Owner: "viewport",
	})
	slot := viewportCameraSlot{buf: buf, group: group, trackID: trackID}
	r.slots[index] = slot
	return slot, nil
}

func (r *ViewportRenderer) renderWith(
	dev *gpu.Device,
	surface SurfaceDesc,
	views []CameraView,
	beginPass func(gpu.RenderPassDesc) *gpu.RenderPass,
	draw func(ViewportContext),
) error {
	if r == nil || r.closed {
		return fmt.Errorf("%w: viewport renderer is closed", ErrInvalidViewport)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: viewport renderer device is nil or lost"}
	}
	r.dev = dev
	if !r.camLayout.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: viewport renderer device or camera layout is not valid"}
	}

	r.order = OrderCameraViews(views, r.order[:0])
	if len(r.order) == 0 {
		return nil
	}

	// Phase 1: Validate every active view and resolve pixel viewports & uniforms before recording any GPU commands so errors leave the encoder untouched.
	r.resolved = r.resolved[:0]
	for _, idx := range r.order {
		v := views[idx]
		if v.Camera == nil {
			return fmt.Errorf("%w: view %d (%q) has nil camera", ErrInvalidViewport, idx, v.Name)
		}
		if err := v.Viewport.Validate(); err != nil {
			return fmt.Errorf("%w: view %d (%q): %v", ErrInvalidViewport, idx, v.Name, err)
		}
		if v.Scissor != nil {
			if err := v.Scissor.validateScissor(); err != nil {
				return fmt.Errorf("%w: view %d (%q): %v", ErrInvalidViewport, idx, v.Name, err)
			}
		}
		var targetW, targetH int
		if v.Target != nil {
			if !v.Target.Valid() {
				return fmt.Errorf("%w: view %d (%q) target is not valid", ErrInvalidRenderTexture, idx, v.Name)
			}
			targetW = int(v.Target.Width())
			targetH = int(v.Target.Height())
		} else {
			if surface.Width <= 0 || surface.Height <= 0 {
				return fmt.Errorf("%w: main surface dimensions %dx%d must be positive", ErrInvalidViewport, surface.Width, surface.Height)
			}
			targetW = surface.Width
			targetH = surface.Height
		}
		pv, ok := v.Viewport.Resolve(targetW, targetH)
		if !ok {
			return fmt.Errorf("%w: view %d (%q) resolves to empty pixel viewport on %dx%d target", ErrInvalidViewport, idx, v.Name, targetW, targetH)
		}
		pixelScissor := pv
		skipDraw := false
		if v.Scissor != nil {
			var scOK bool
			pixelScissor, scOK = v.Scissor.ResolveScissor(targetW, targetH)
			if !scOK {
				skipDraw = true
			}
		}
		camCopy := *v.Camera
		if !v.PreserveAspect {
			camCopy.SetViewport(float32(pv.Width), float32(pv.Height))
		}
		layerMask := v.EffectiveLayerMask()
		camCopy.LayerMask = layerMask
		r.resolved = append(r.resolved, resolvedCameraView{
			origIndex:    idx,
			view:         v,
			cam:          camCopy,
			uniform:      NewCameraUniform(&camCopy),
			pixelVP:      pv,
			pixelScissor: pixelScissor,
			skipDraw:     skipDraw,
			layerMask:    layerMask,
		})
	}

	// Phase 2: Ensure one uniform buffer slot per active view and upload every camera uniform up front so passes submitted in one command buffer never clobber each other's camera data.
	for i := range r.resolved {
		slot, err := r.ensureSlot(dev, i)
		if err != nil {
			return err
		}
		dev.WriteBuffer(slot.buf, 0, r.resolved[i].uniform.Encode(r.scratch[:]))
	}

	// Phase 3: Record render passes, sharing a pass across consecutive views on the same target unless ResetDepth or ResetStencil is set.
	var capture *FrameCapture
	if r.capture != nil && r.capture.Armed() {
		capture = r.capture
		capture.BeginFrame(surface.Width, surface.Height)
	}

	var (
		activePass   *gpu.RenderPass
		hasTarget    bool
		activeTarget *RenderTexture
	)
	// started records the offscreen targets this call has already rendered into, so a view that returns to one after another target keeps what the earlier views drew instead of clearing it again.
	r.started = r.started[:0]
	defer func() { clear(r.started); r.started = r.started[:0] }()
	closePass := func() {
		if activePass != nil {
			activePass.End()
			activePass = nil
			if capture != nil {
				capture.EndPass()
			}
		}
	}
	defer closePass()

	recordPassBegin := func(desc gpu.RenderPassDesc, target *RenderTexture) {
		if capture == nil {
			return
		}
		var (
			readTex *gpu.Texture
			isDepth bool
			meta    CapturedTarget
		)
		meta.Label = desc.Label
		if len(desc.ColorAttachments) > 0 {
			meta.LoadColor = loadOpString(desc.ColorAttachments[0].LoadOp)
		}
		if desc.DepthStencil != nil {
			meta.LoadDepth = loadOpString(desc.DepthStencil.DepthLoadOp)
		}
		if target != nil {
			if target.DepthOnly() {
				readTex = target.DepthTexture()
				isDepth = true
			} else {
				readTex = target.Texture()
			}
			meta.Width = int(target.Width())
			meta.Height = int(target.Height())
			if target.ColorFormat() != gpu.FormatUndefined {
				meta.ColorFormat = target.ColorFormat().String()
			}
			if target.DepthFormat() != gpu.FormatUndefined {
				meta.DepthFormat = target.DepthFormat().String()
			}
			meta.SampleCount = target.SampleCount()
		} else {
			meta.Width = surface.Width
			meta.Height = surface.Height
			meta.ColorFormat = "surface"
			if surface.HasDepth {
				meta.DepthFormat = "surface.depth"
			}
			meta.SampleCount = 1
		}
		capture.BeginPass(desc.Label, "viewport", meta, readTex, isDepth)
	}

	for i := range r.resolved {
		rv := &r.resolved[i]
		v := rv.view
		sameTarget := hasTarget && v.Target == activeTarget

		if !sameTarget {
			closePass()
			var desc gpu.RenderPassDesc
			if v.Target != nil && slices.Contains(r.started, v.Target) {
				desc = buildReopenPassDesc(v)
			} else {
				desc = buildInitialPassDesc(v, surface)
				if v.Target != nil {
					r.started = append(r.started, v.Target)
				}
			}
			activePass = beginPass(desc)
			activeTarget = v.Target
			hasTarget = true
			recordPassBegin(desc, v.Target)
		} else if v.ResetDepth || v.ResetStencil {
			closePass()
			desc := buildContinuationPassDesc(v, surface)
			activePass = beginPass(desc)
			recordPassBegin(desc, v.Target)
		}

		if rv.skipDraw {
			continue
		}
		rv.pixelVP.ApplyWithScissor(activePass, rv.pixelScissor)
		camBG := r.slots[i].group
		activePass.SetBindGroup(CameraGroup, camBG)

		if draw != nil {
			viewLabel := v.Name
			if viewLabel == "" {
				viewLabel = "viewport.view"
			}
			pushPassDebugGroup(activePass, viewLabel)
			draw(ViewportContext{
				ViewIndex:       rv.origIndex,
				View:            v,
				Camera:          rv.cam,
				Uniform:         rv.uniform,
				LayerMask:       rv.layerMask,
				Viewport:        rv.pixelVP,
				Scissor:         rv.pixelScissor,
				CameraBindGroup: camBG,
				Pass:            activePass,
				FrameCapture:    capture,
			})
			popPassDebugGroup(activePass)
		}
	}

	closePass()
	return nil
}

func loadOpString(op gpu.LoadOp) string {
	switch op {
	case gpu.LoadLoad:
		return "load"
	default:
		return "clear"
	}
}

func buildInitialPassDesc(v CameraView, surface SurfaceDesc) gpu.RenderPassDesc {
	label := v.Name
	clearColor := effectiveViewClearColor(v, surface)
	clearDepth := effectiveViewClearDepth(v, surface)
	if v.Target != nil {
		if label == "" {
			label = v.Target.label
		}
		desc := v.Target.PassDesc(label, clearColor, clearDepth)
		for i := range desc.ColorAttachments {
			desc.ColorAttachments[i].LoadOp = v.LoadColor
		}
		if desc.DepthStencil != nil {
			desc.DepthStencil.DepthLoadOp = v.LoadDepth
			desc.DepthStencil.DepthStoreOp = gpu.StoreStore
			desc.DepthStencil.ClearDepth = clearDepth
			if v.Target.depthFormat.HasStencil() {
				desc.DepthStencil.StencilLoadOp = v.LoadStencil
				desc.DepthStencil.StencilStoreOp = gpu.StoreStore
				desc.DepthStencil.ClearStencil = v.ClearStencil
			}
		}
		return desc
	}
	if label == "" {
		label = "render3d.viewport.main"
	}
	desc := gpu.RenderPassDesc{
		Label: label,
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     v.LoadColor,
			StoreOp:    gpu.StoreStore,
			ClearColor: clearColor,
		}},
	}
	if surface.HasDepth {
		desc.DepthStencil = &gpu.DepthStencilAttachment{
			DepthLoadOp:    v.LoadDepth,
			DepthStoreOp:   gpu.StoreStore,
			ClearDepth:     clearDepth,
			StencilLoadOp:  v.LoadStencil,
			StencilStoreOp: gpu.StoreStore,
			ClearStencil:   v.ClearStencil,
		}
	}
	return desc
}

// buildReopenPassDesc continues an offscreen target that an earlier, non-adjacent view already rendered into this frame: color, depth, and stencil are loaded, and depth/stencil are cleared only when the view sets ResetDepth or ResetStencil.
func buildReopenPassDesc(v CameraView) gpu.RenderPassDesc {
	label := v.Name
	if label == "" {
		label = v.Target.label
	}
	clearDepth := effectiveViewClearDepth(v, SurfaceDesc{})
	desc := v.Target.PassDesc(label, 0, clearDepth)
	for i := range desc.ColorAttachments {
		desc.ColorAttachments[i].LoadOp = gpu.LoadLoad
	}
	if desc.DepthStencil != nil {
		if v.ResetDepth {
			desc.DepthStencil.DepthLoadOp = gpu.LoadClear
		} else {
			desc.DepthStencil.DepthLoadOp = gpu.LoadLoad
		}
		desc.DepthStencil.DepthStoreOp = gpu.StoreStore
		if v.Target.depthFormat.HasStencil() {
			if v.ResetStencil {
				desc.DepthStencil.StencilLoadOp = gpu.LoadClear
			} else {
				desc.DepthStencil.StencilLoadOp = gpu.LoadLoad
			}
			desc.DepthStencil.StencilStoreOp = gpu.StoreStore
			desc.DepthStencil.ClearStencil = v.ClearStencil
		}
	}
	return desc
}

func buildContinuationPassDesc(v CameraView, surface SurfaceDesc) gpu.RenderPassDesc {
	label := v.Name
	clearDepth := effectiveViewClearDepth(v, surface)
	depthLoad := gpu.LoadLoad
	if v.ResetDepth {
		depthLoad = gpu.LoadClear
	}
	stencilLoad := gpu.LoadLoad
	if v.ResetStencil {
		stencilLoad = gpu.LoadClear
	}
	if v.Target != nil {
		if label == "" {
			label = v.Target.label
		}
		desc := v.Target.PassDesc(label, 0, clearDepth)
		for i := range desc.ColorAttachments {
			desc.ColorAttachments[i].LoadOp = gpu.LoadLoad
		}
		if desc.DepthStencil != nil {
			desc.DepthStencil.DepthLoadOp = depthLoad
			desc.DepthStencil.DepthStoreOp = gpu.StoreStore
			desc.DepthStencil.ClearDepth = clearDepth
			if v.Target.depthFormat.HasStencil() {
				desc.DepthStencil.StencilLoadOp = stencilLoad
				desc.DepthStencil.StencilStoreOp = gpu.StoreStore
				desc.DepthStencil.ClearStencil = v.ClearStencil
			}
		}
		return desc
	}
	if label == "" {
		label = "render3d.viewport.overlay"
	}
	desc := gpu.RenderPassDesc{
		Label: label,
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
	}
	if surface.HasDepth {
		desc.DepthStencil = &gpu.DepthStencilAttachment{
			DepthLoadOp:    depthLoad,
			DepthStoreOp:   gpu.StoreStore,
			ClearDepth:     clearDepth,
			StencilLoadOp:  stencilLoad,
			StencilStoreOp: gpu.StoreStore,
			ClearStencil:   v.ClearStencil,
		}
	}
	return desc
}
