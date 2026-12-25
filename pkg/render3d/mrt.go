package render3d

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// renderTextureUnframedRetiredCap bounds retired attachment sets when a caller
// resizes after pass recording without calling [RenderTexture.BeginFrame],
// mirroring [CustomMaterial]'s unframed bind group cap.
const renderTextureUnframedRetiredCap = 4

// RenderAttachmentDesc configures one color attachment of a multi-attachment
// [RenderTexture] created via [NewRenderTexture] with [RenderTextureDesc.ColorAttachments].
type RenderAttachmentDesc struct {
	// Label optionally names this color attachment in GPU capture tools and
	// [Resources] (defaults to "<rt.label>.color<index>").
	Label string
	// Format selects the color attachment texture format. Zero
	// ([gpu.FormatUndefined]) defaults to [gpu.FormatRGBA8Unorm]. Depth/stencil,
	// compressed, and import-only formats are rejected.
	Format gpu.TextureFormat
	// Sampler optionally overrides the default [SamplerOptions] returned by
	// [RenderTexture.ColorSamplerOptions] and [RenderTexture.ColorSampler] for
	// this attachment. When nil, the parent [RenderTextureDesc.Sampler] (or
	// [SamplerLinearClamp]) is used.
	Sampler *SamplerOptions
}

// Clone returns a deep copy of a with an independent Sampler pointer.
func (a RenderAttachmentDesc) Clone() RenderAttachmentDesc {
	out := a
	if a.Sampler != nil {
		s := *a.Sampler
		out.Sampler = &s
	}
	return out
}

// Validate checks that a specifies a renderable color format (or
// [gpu.FormatUndefined] for the default) and valid optional sampler options.
// Every error wraps [ErrInvalidRenderTexture].
func (a RenderAttachmentDesc) Validate() error {
	if a.Format != gpu.FormatUndefined {
		if err := validateRenderableColorFormat(a.Format); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRenderTexture, err)
		}
	}
	if a.Sampler != nil {
		if err := a.Sampler.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRenderTexture, err)
		}
	}
	return nil
}

func (a RenderAttachmentDesc) effectiveFormat() gpu.TextureFormat {
	if a.Format == gpu.FormatUndefined {
		return gpu.FormatRGBA8Unorm
	}
	return a.Format
}

func isFloat32ColorFormat(format gpu.TextureFormat) bool {
	return format == gpu.FormatR32Float || format == gpu.FormatRGBA32Float
}

func defaultSamplerForFormat(format gpu.TextureFormat) SamplerOptions {
	if isFloat32ColorFormat(format) {
		return SamplerNearestClamp()
	}
	return SamplerLinearClamp()
}

func validateRenderableColorFormat(format gpu.TextureFormat) error {
	if format.IsDepthStencil() {
		return fmt.Errorf("color format %s must not be depth/stencil", format)
	}
	if format.IsCompressed() {
		return fmt.Errorf("color format %s is compressed and cannot be used as a render attachment", format)
	}
	if format == gpu.FormatR16Unorm || format == gpu.FormatRG16Unorm {
		return fmt.Errorf("color format %s is import-only and cannot be used as a render attachment", format)
	}
	if format.String() == "Unknown" {
		return fmt.Errorf("color format %d is unknown", format)
	}
	return nil
}

type renderTextureAttachmentSpec struct {
	label          string
	format         gpu.TextureFormat
	hasSamplerOpts bool
	samplerOpts    SamplerOptions
}

type renderTextureAttachment struct {
	color   *gpu.Texture
	resolve *gpu.Texture
	gpuTex  *GPUTexture
	trackID uint64
	mipGen  *mipDownsampler
}

func (a renderTextureAttachment) sampleTexture() *gpu.Texture {
	if a.resolve != nil {
		return a.resolve
	}
	return a.color
}

func (a renderTextureAttachment) valid() bool {
	if a.color == nil || !a.color.Valid() {
		return false
	}
	if a.resolve != nil && !a.resolve.Valid() {
		return false
	}
	return true
}

type retiredRenderTextureSet struct {
	owner        *core.Scope
	target       *gpu.RenderTarget
	attachments  []renderTextureAttachment
	depth        *gpu.Texture
	depthTrackID uint64
}

func (d RenderTextureDesc) resolveAttachmentSpecs(baseLabel string) []renderTextureAttachmentSpec {
	if d.DepthOnly {
		return nil
	}
	if len(d.ColorAttachments) == 0 {
		return []renderTextureAttachmentSpec{{
			label:  baseLabel,
			format: d.effectiveColorFormat(),
		}}
	}
	specs := make([]renderTextureAttachmentSpec, len(d.ColorAttachments))
	for i, att := range d.ColorAttachments {
		lbl := att.Label
		if lbl == "" {
			lbl = fmt.Sprintf("%s.color%d", baseLabel, i)
		}
		spec := renderTextureAttachmentSpec{
			label:  lbl,
			format: att.effectiveFormat(),
		}
		if att.Sampler != nil {
			spec.hasSamplerOpts = true
			spec.samplerOpts = *att.Sampler
		}
		specs[i] = spec
	}
	return specs
}

func wrapSampleGPUTexture(sampleTex *gpu.Texture, label string, w, h, mipLevels, layers uint32, format gpu.TextureFormat) *GPUTexture {
	if sampleTex == nil {
		return nil
	}
	lbl := sampleTex.Desc().Label
	if lbl == "" {
		lbl = label
	}
	return &GPUTexture{
		tex:       sampleTex,
		width:     w,
		height:    h,
		mipLevels: max(mipLevels, 1),
		layers:    max(layers, 1),
		format:    format,
		label:     lbl,
		nonOwning: true,
	}
}

func renderTextureColorBytes(w, h, mipLevels, layers uint32, colorFmt gpu.TextureFormat, sampleCount int) uint64 {
	colorBytes, _ := renderTextureAttachmentBytes(w, h, mipLevels, layers, colorFmt, gpu.FormatUndefined, sampleCount)
	return colorBytes
}

func renderTextureDepthBytes(w, h uint32, depthFmt gpu.TextureFormat, sampleCount int) uint64 {
	_, depthBytes := renderTextureAttachmentBytes(w, h, 1, 1, gpu.FormatUndefined, depthFmt, sampleCount)
	return depthBytes
}

func allocateRenderTextureSet(
	owner *core.Scope,
	dev *gpu.Device,
	label string,
	w, h, mipLevels, layers uint32,
	specs []renderTextureAttachmentSpec,
	depthFmt gpu.TextureFormat,
	samples int,
	retained bool,
) (*gpu.RenderTarget, []renderTextureAttachment, *gpu.Texture, uint64, error) {
	if len(specs) == 0 {
		var (
			target  *gpu.RenderTarget
			depthID uint64
			err     error
		)
		runInScope(owner, func() {
			target, err = dev.CreateRenderTarget(owner, gpu.RenderTargetDesc{
				Label:       label,
				Width:       w,
				Height:      h,
				ColorFormat: gpu.FormatUndefined,
				DepthFormat: depthFmt,
				SampleCount: samples,
				Retained:    retained,
			})
			if err != nil {
				return
			}
			_, depthID = trackRenderTextureAttachments(owner, label, "render_target", w, h, 1, 1, gpu.FormatUndefined, depthFmt, samples)
		})
		if err != nil {
			return nil, nil, nil, 0, err
		}
		return target, nil, target.Depth, depthID, nil
	}

	if len(specs) == 1 && specs[0].label == label {
		var (
			target  *gpu.RenderTarget
			colorID uint64
			depthID uint64
			err     error
		)
		runInScope(owner, func() {
			target, err = createRenderTextureTarget(owner, dev, label, w, h, mipLevels, layers, specs[0].format, depthFmt, samples, retained)
			if err != nil {
				return
			}
			colorID, depthID = trackRenderTextureAttachments(owner, label, "render_target", w, h, mipLevels, layers, specs[0].format, depthFmt, samples)
		})
		if err != nil {
			return nil, nil, nil, 0, err
		}
		att := renderTextureAttachment{
			color:   target.Color,
			resolve: target.Resolve,
			gpuTex:  wrapRenderTargetSampleTexture(target, w, h, mipLevels, layers, specs[0].format),
			trackID: colorID,
		}
		return target, []renderTextureAttachment{att}, target.Depth, depthID, nil
	}

	attachments := make([]renderTextureAttachment, len(specs))
	var (
		depthTex     *gpu.Texture
		depthTrackID uint64
		allocErr     error
	)

	dim := gpu.Dim2D
	if layers > 1 {
		dim = gpu.Dim2DArray
	}

	rollback := func(err error) (*gpu.RenderTarget, []renderTextureAttachment, *gpu.Texture, uint64, error) {
		untrackGPUResource(depthTrackID)
		for i := range attachments {
			untrackGPUResource(attachments[i].trackID)
			if attachments[i].resolve != nil {
				_ = attachments[i].resolve.Close()
			}
			if attachments[i].color != nil {
				_ = attachments[i].color.Close()
			}
		}
		if depthTex != nil {
			_ = depthTex.Close()
		}
		return nil, nil, nil, 0, err
	}

	runInScope(owner, func() {
		for i, spec := range specs {
			var colorTex, resolveTex *gpu.Texture
			if samples > 1 {
				colorTex, allocErr = dev.CreateTexture(owner, gpu.TextureDesc{
					Label:       spec.label + ".msaa",
					Dimension:   gpu.Dim2D,
					Width:       w,
					Height:      h,
					Layers:      1,
					MipLevels:   1,
					SampleCount: samples,
					Format:      spec.format,
					Usage:       gpu.TextureRenderAttachment,
					Retained:    retained,
				})
				if allocErr != nil {
					return
				}
				resolveTex, allocErr = dev.CreateTexture(owner, gpu.TextureDesc{
					Label:     spec.label,
					Dimension: gpu.Dim2D,
					Width:     w,
					Height:    h,
					Layers:    1,
					MipLevels: mipLevels,
					Format:    spec.format,
					Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
					Retained:  retained,
				})
				if allocErr != nil {
					_ = colorTex.Close()
					return
				}
			} else {
				colorTex, allocErr = dev.CreateTexture(owner, gpu.TextureDesc{
					Label:     spec.label,
					Dimension: dim,
					Width:     w,
					Height:    h,
					Layers:    layers,
					MipLevels: mipLevels,
					Format:    spec.format,
					Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
					Retained:  retained,
				})
				if allocErr != nil {
					return
				}
			}
			sampleTex := colorTex
			if resolveTex != nil {
				sampleTex = resolveTex
			}
			colorBytes := renderTextureColorBytes(w, h, mipLevels, layers, spec.format, samples)
			trackID := trackGPUResource(owner, GPUResource{
				Label:  spec.label,
				Kind:   GPUResourceTexture,
				Bytes:  colorBytes,
				Format: spec.format.String(),
				Owner:  "render_target",
			})
			attachments[i] = renderTextureAttachment{
				color:   colorTex,
				resolve: resolveTex,
				gpuTex:  wrapSampleGPUTexture(sampleTex, spec.label, w, h, mipLevels, layers, spec.format),
				trackID: trackID,
			}
		}

		if depthFmt != gpu.FormatUndefined {
			depthUsage := gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc
			if samples > 1 {
				depthUsage = gpu.TextureRenderAttachment
			}
			depthTex, allocErr = dev.CreateTexture(owner, gpu.TextureDesc{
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
			if allocErr != nil {
				return
			}
			depthBytes := renderTextureDepthBytes(w, h, depthFmt, samples)
			depthTrackID = trackGPUResource(owner, GPUResource{
				Label:  label + ".depth",
				Kind:   GPUResourceTexture,
				Bytes:  depthBytes,
				Format: depthFmt.String(),
				Owner:  "render_target",
			})
		}
	})
	if allocErr != nil {
		return rollback(allocErr)
	}

	target := &gpu.RenderTarget{
		Color:   attachments[0].color,
		Resolve: attachments[0].resolve,
		Depth:   depthTex,
		Width:   w,
		Height:  h,
	}
	return target, attachments, depthTex, depthTrackID, nil
}

func closeRenderTextureSet(set *retiredRenderTextureSet) error {
	if set == nil {
		return nil
	}
	var err error
	untrackGPUResource(set.depthTrackID)
	set.depthTrackID = 0
	for i := range set.attachments {
		untrackGPUResource(set.attachments[i].trackID)
		set.attachments[i].trackID = 0
		if set.attachments[i].mipGen != nil {
			err = errors.Join(err, set.attachments[i].mipGen.Close())
			set.attachments[i].mipGen = nil
		}
	}
	// Close each GPU texture exactly once: target owns attachment 0 + depth.
	for i := 1; i < len(set.attachments); i++ {
		if set.attachments[i].resolve != nil {
			err = errors.Join(err, set.attachments[i].resolve.Close())
		}
		if set.attachments[i].color != nil {
			err = errors.Join(err, set.attachments[i].color.Close())
		}
	}
	if set.target != nil {
		err = errors.Join(err, set.target.Close())
	} else {
		if len(set.attachments) > 0 {
			if set.attachments[0].resolve != nil {
				err = errors.Join(err, set.attachments[0].resolve.Close())
			}
			if set.attachments[0].color != nil {
				err = errors.Join(err, set.attachments[0].color.Close())
			}
		}
		if set.depth != nil {
			err = errors.Join(err, set.depth.Close())
		}
	}
	disposeScope(set.owner)
	*set = retiredRenderTextureSet{}
	return err
}

// ColorCount returns the number of color attachments allocated by rt (1 for a
// single-attachment render texture, N for an MRT target, or 0 for a nil or
// closed receiver).
func (rt *RenderTexture) ColorCount() int {
	if rt == nil || rt.closed {
		return 0
	}
	return len(rt.attachments)
}

// ColorTextureAt returns the single-sampled [*gpu.Texture] suitable for shader
// sampling for color attachment index (the MSAA resolve texture when
// SampleCount > 1, otherwise the color texture), or nil if rt is nil/closed or
// index is out of range.
func (rt *RenderTexture) ColorTextureAt(index int) *gpu.Texture {
	if rt == nil || rt.closed || index < 0 || index >= len(rt.attachments) {
		return nil
	}
	return rt.attachments[index].sampleTexture()
}

// ColorAttachmentTexture returns the renderable color attachment [*gpu.Texture]
// for color attachment index (the multisampled texture when SampleCount > 1,
// otherwise the single-sampled color texture), or nil if rt is nil/closed or
// index is out of range.
func (rt *RenderTexture) ColorAttachmentTexture(index int) *gpu.Texture {
	if rt == nil || rt.closed || index < 0 || index >= len(rt.attachments) {
		return nil
	}
	return rt.attachments[index].color
}

// ColorGPUTexture returns a non-owning [*GPUTexture] view of color attachment
// index's sampleable output so it can be passed directly to
// [CustomMaterial.SetTexture], [BindTexture], or any material texture slot.
//
// The returned handle is borrowed from rt; do not close it while other
// consumers hold it (calling [GPUTexture.Close] detaches the shared wrapper
// without closing the underlying GPU texture, and a subsequent call to
// ColorGPUTexture or [RenderTexture.GPUTexture] re-wraps the live texture).
// Returns nil if rt is nil/closed or index is out of range. After a
// [RenderTexture.Resize] that returns resized == true, re-fetch
// ColorGPUTexture(index) and rebind any material or bind group referencing the
// previous handle.
func (rt *RenderTexture) ColorGPUTexture(index int) *GPUTexture {
	if rt == nil || rt.closed || index < 0 || index >= len(rt.attachments) {
		return nil
	}
	att := &rt.attachments[index]
	if att.gpuTex == nil || att.gpuTex.tex == nil {
		att.gpuTex = wrapSampleGPUTexture(att.sampleTexture(), rt.specs[index].label, rt.width, rt.height, rt.mipLevels, rt.layers, rt.specs[index].format)
	}
	return att.gpuTex
}

// ColorFormatAt returns the resolved [gpu.TextureFormat] of color attachment
// index, or [gpu.FormatUndefined] if rt is nil or index is out of range.
func (rt *RenderTexture) ColorFormatAt(index int) gpu.TextureFormat {
	if rt == nil || index < 0 || index >= len(rt.specs) {
		return gpu.FormatUndefined
	}
	return rt.specs[index].format
}

// ColorLabelAt returns the resolved label of color attachment index, or "" if
// rt is nil or index is out of range.
func (rt *RenderTexture) ColorLabelAt(index int) string {
	if rt == nil || index < 0 || index >= len(rt.specs) {
		return ""
	}
	return rt.specs[index].label
}

// ColorTargets returns a slice of [gpu.ColorTargetState] matching rt's color
// attachment formats with [gpu.ColorWriteAll], ready to assign directly to
// [CustomShaderDesc.ColorTargets] or [gpu.PipelineDesc.Targets]. Returns nil
// for a nil receiver or a [RenderTextureDesc.DepthOnly] render texture (note
// that [CustomMaterial] requires a fragment output when targeting color
// attachments; use a depth-only [gpu.PipelineDesc] with nil Targets when
// rendering into a DepthOnly target).
func (rt *RenderTexture) ColorTargets() []gpu.ColorTargetState {
	if rt == nil || len(rt.specs) == 0 {
		return nil
	}
	targets := make([]gpu.ColorTargetState, len(rt.specs))
	for i, spec := range rt.specs {
		targets[i] = gpu.ColorTargetState{
			Format:    spec.format,
			WriteMask: gpu.ColorWriteAll,
		}
	}
	return targets
}

// ColorSamplerOptions returns the [SamplerOptions] configured for sampling
// color attachment index. When neither the attachment nor the parent
// [RenderTextureDesc] specifies a sampler, unfilterable 32-bit float formats
// ([gpu.FormatR32Float], [gpu.FormatRGBA32Float]) default to
// [SamplerNearestClamp] and all other formats default to [SamplerLinearClamp].
func (rt *RenderTexture) ColorSamplerOptions(index int) SamplerOptions {
	if rt == nil || index < 0 || index >= len(rt.specs) {
		return SamplerLinearClamp()
	}
	spec := rt.specs[index]
	if spec.hasSamplerOpts {
		opts := spec.samplerOpts
		if opts.Label == "" {
			opts.Label = spec.label + ".sampler"
		}
		if rt.retained {
			opts.Retained = true
		}
		return opts
	}
	if rt.hasSamplerOpts {
		opts := rt.SamplerOptions()
		opts.Label = spec.label + ".sampler"
		return opts
	}
	opts := defaultSamplerForFormat(spec.format)
	opts.Label = spec.label + ".sampler"
	opts.Retained = rt.retained
	return opts
}

// ColorSampler returns a lazily created [*GPUSampler] configured with [RenderTexture.ColorSamplerOptions](index). Attachments sharing the parent sampler configuration reuse [RenderTexture.Sampler]; attachments with an explicit override or a different format-default filter mode cache their own sampler. All samplers are owned by rt and released by [RenderTexture.Close]. It returns [gpu.ErrUnsupported] when dev's samplers cannot read the attachment's format, which can still be drawn to, read back and read with textureLoad.
func (rt *RenderTexture) ColorSampler(dev *gpu.Device, index int) (*GPUSampler, error) {
	if rt == nil || !rt.Valid() {
		return nil, fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if index < 0 || index >= len(rt.specs) {
		return nil, fmt.Errorf("%w: color attachment index %d out of range [0, %d)", ErrInvalidRenderTexture, index, len(rt.specs))
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	spec := rt.specs[index]
	if err := checkRenderTextureSampling(dev, spec.format); err != nil {
		return nil, err
	}
	sharesDefault := !spec.hasSamplerOpts && (rt.hasSamplerOpts || isFloat32ColorFormat(spec.format) == isFloat32ColorFormat(rt.colorFormat))
	if sharesDefault {
		return rt.sharedSampler(dev)
	}
	if len(rt.attSamplers) < len(rt.specs) {
		grown := make([]*GPUSampler, len(rt.specs))
		copy(grown, rt.attSamplers)
		rt.attSamplers = grown
	}
	if s := rt.attSamplers[index]; s != nil && s.Valid() {
		return s, nil
	}
	if s := rt.attSamplers[index]; s != nil {
		_ = s.Close()
		rt.attSamplers[index] = nil
	}
	var (
		samp *GPUSampler
		err  error
	)
	runInScope(rt.cx, func() {
		samp, err = NewGPUSampler(rt.cx, dev, rt.ColorSamplerOptions(index))
	})
	if err != nil {
		return nil, err
	}
	rt.attSamplers[index] = samp
	return samp, nil
}

// BeginFrame marks the start of a new GPU frame/encoder and releases any
// attachments retired by mid-frame [RenderTexture.Resize] calls in previous
// frames so earlier recorded passes never reference closed GPU textures.
func (rt *RenderTexture) BeginFrame() {
	if rt == nil || rt.closed {
		return
	}
	rt.usedInFrame = false
	rt.frameStarted = true
	_ = rt.releaseRetired()
}

func (rt *RenderTexture) releaseRetired() error {
	var err error
	for i := range rt.retired {
		err = errors.Join(err, closeRenderTextureSet(&rt.retired[i]))
	}
	rt.retired = rt.retired[:0]
	return err
}

func (rt *RenderTexture) buildPassDesc(mip, layer uint32, label string, loadOp gpu.LoadOp, clears []core.Color, clearUniform *core.Color, clearDepth float32) (gpu.RenderPassDesc, error) {
	if rt == nil || !rt.Valid() {
		return gpu.RenderPassDesc{}, fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if mip >= rt.mipLevels {
		return gpu.RenderPassDesc{}, fmt.Errorf("%w: mip level %d out of range [0, %d)", ErrInvalidRenderTexture, mip, rt.mipLevels)
	}
	if layer >= rt.layers {
		return gpu.RenderPassDesc{}, fmt.Errorf("%w: array layer %d out of range [0, %d)", ErrInvalidRenderTexture, layer, rt.layers)
	}
	if label == "" {
		label = rt.label
	}
	rt.usedInFrame = true
	var cas []gpu.ColorAttachment
	if len(rt.attachments) > 0 {
		cas = make([]gpu.ColorAttachment, len(rt.attachments))
		for i, att := range rt.attachments {
			colorTex := att.color
			resolveTex := att.resolve
			if mip > 0 {
				colorTex = att.sampleTexture()
				resolveTex = nil
			}
			var clearColor core.Color
			if loadOp == gpu.LoadClear {
				if clearUniform != nil {
					clearColor = *clearUniform
				} else if i < len(clears) {
					clearColor = clears[i]
				} else {
					clearColor = core.Transparent
				}
			}
			cas[i] = gpu.ColorAttachment{
				Texture:       colorTex,
				ResolveTarget: resolveTex,
				MipLevel:      mip,
				ArrayLayer:    layer,
				LoadOp:        loadOp,
				StoreOp:       gpu.StoreStore,
				ClearColor:    clearColor,
			}
		}
	}
	desc := gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: cas,
	}
	if mip == 0 && rt.depth != nil {
		ds := &gpu.DepthStencilAttachment{
			Texture:      rt.depth,
			DepthLoadOp:  loadOp,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   clearDepth,
		}
		if rt.depthFormat.HasStencil() {
			ds.StencilLoadOp = loadOp
			ds.StencilStoreOp = gpu.StoreStore
		}
		desc.DepthStencil = ds
	}
	return desc, nil
}

// ClearPassDesc builds a [gpu.RenderPassDesc] targeting all of rt's color
// attachments (and optional resolve and depth/stencil attachments) at mip 0,
// layer 0, clearing attachment i to clears[i] (or [core.Transparent] when
// i >= len(clears)) and depth to clearDepth.
func (rt *RenderTexture) ClearPassDesc(label string, clears []core.Color, clearDepth float32) gpu.RenderPassDesc {
	if rt == nil || !rt.Valid() {
		return gpu.RenderPassDesc{Label: label}
	}
	desc, err := rt.ClearPassDescFor(0, 0, label, clears, clearDepth)
	if err != nil {
		return gpu.RenderPassDesc{Label: label}
	}
	return desc
}

// ClearPassDescFor builds a [gpu.RenderPassDesc] targeting (mip, layer) across
// all of rt's color attachments, clearing attachment i to clears[i] (or
// [core.Transparent] when i >= len(clears)) and (on mip 0 when a depth
// attachment exists) depth to clearDepth.
func (rt *RenderTexture) ClearPassDescFor(mip, layer uint32, label string, clears []core.Color, clearDepth float32) (gpu.RenderPassDesc, error) {
	return rt.buildPassDesc(mip, layer, label, gpu.LoadClear, clears, nil, clearDepth)
}

// LoadPassDesc builds a [gpu.RenderPassDesc] targeting all of rt's color
// attachments (and optional resolve and depth/stencil attachments) at mip 0,
// layer 0 with [gpu.LoadLoad] and [gpu.StoreStore], preserving prior contents
// across continuation passes.
func (rt *RenderTexture) LoadPassDesc(label string) gpu.RenderPassDesc {
	if rt == nil || !rt.Valid() {
		return gpu.RenderPassDesc{Label: label}
	}
	desc, err := rt.LoadPassDescFor(0, 0, label)
	if err != nil {
		return gpu.RenderPassDesc{Label: label}
	}
	return desc
}

// LoadPassDescFor builds a [gpu.RenderPassDesc] targeting (mip, layer) across
// all of rt's color attachments with [gpu.LoadLoad] and [gpu.StoreStore].
func (rt *RenderTexture) LoadPassDescFor(mip, layer uint32, label string) (gpu.RenderPassDesc, error) {
	return rt.buildPassDesc(mip, layer, label, gpu.LoadLoad, nil, nil, 0)
}

// BeginClearPass begins a [gpu.RenderPass] on enc targeting all color
// attachments of rt (mip 0, layer 0), clearing attachment i to clears[i] (or
// [core.Transparent] when missing) and depth (when present) to clearDepth.
// Returns nil if enc is nil or rt is not valid.
func (rt *RenderTexture) BeginClearPass(enc *gpu.Encoder, clears []core.Color, clearDepth float32) *gpu.RenderPass {
	if enc == nil || !rt.Valid() {
		return nil
	}
	return enc.BeginRenderPass(rt.ClearPassDesc(rt.label, clears, clearDepth))
}

// BeginLoadPass begins a continuation [gpu.RenderPass] on enc targeting all
// color attachments (and optional depth/stencil) of rt with [gpu.LoadLoad] and
// [gpu.StoreStore]. Returns nil if enc is nil or rt is not valid.
func (rt *RenderTexture) BeginLoadPass(enc *gpu.Encoder) *gpu.RenderPass {
	if enc == nil || !rt.Valid() {
		return nil
	}
	return enc.BeginRenderPass(rt.LoadPassDesc(rt.label))
}
