package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// gpuPickUniformSize is the byte size of PickUniform:
	// view_proj (64) + model (64) + alpha_params (16) + uv_transform (16) +
	// displace_params (16) + id_info (16) = 192 bytes.
	gpuPickUniformSize uint64 = 192
	// gpuPickDefaultMaxDraws is the initial dynamic uniform ring slot capacity.
	gpuPickDefaultMaxDraws = 256
	// gpuPickMaxRectPixels bounds a single GPU pick render target to avoid OOM.
	gpuPickMaxRectPixels = 4096 * 4096
)

// GPUPickOptions configures [NewGPUPicker].
type GPUPickOptions struct {
	// Label names GPU resources owned by the picker. Defaults to "scenemodel.gpu_picker".
	Label string
	// Retained preserves owned GPU resources across device loss.
	Retained bool
	// MaxDrawsPerFrame sets the initial uniform ring slot capacity per frame (grows as needed).
	MaxDrawsPerFrame int
}

// GPUPickHit identifies the exact geometry element rasterized at a picked pixel.
type GPUPickHit struct {
	// ID is the monotonic non-zero 32-bit pick ID assigned during the pick pass.
	ID uint32
	// Drawable is the source drawable (nil for standalone custom/instanced entries).
	Drawable *Drawable
	// DrawableIndex is the index into the submitted drawables/entries slice, or -1 if unset.
	DrawableIndex int
	// PartIndex is the part index within Drawable.Parts (0 for standalone entries).
	PartIndex int
	// InstanceID is the 0-based instance index for instanced entries, or -1 for non-instanced entries.
	InstanceID int
	// ObjectID is the owning object identifier (Drawable.Object or GPUPickEntry.ObjectID).
	ObjectID string
	// UserData carries optional caller-provided metadata attached to a GPUPickEntry.
	UserData any
}

// GPUPickRect specifies a top-left-origin pixel rectangle [X, X+Width) x [Y, Y+Height)
// inside a viewport for [GPUPicker.PickRect] and [GPUPicker.EncodePickRect].
type GPUPickRect struct {
	X      int
	Y      int
	Width  int
	Height int
}

// GPUPickVertexDisplacement attaches a custom WGSL local-space vertex
// displacement function to a [GPUPickEntry] so GPU-displaced geometry (wind,
// waves, procedural shaders) picks at its live displaced silhouette.
type GPUPickVertexDisplacement struct {
	// WGSL defines:
	//   fn displace_vertex(pos: vec3<f32>, normal: vec3<f32>, uv: vec2<f32>, params: vec4<f32>) -> vec3<f32>
	// returning the displaced local-space position. When empty, positions pass through unchanged.
	WGSL string
	// Params is passed as the fourth argument to displace_vertex.
	Params math3d.Vec4
}

// GPUPickEntry describes one pickable item for [GPUPicker].
//
// Set Drawable to pick all parts of a [*Drawable] (applying live morph targets,
// skinning, cloth geometry, alpha-mask cutouts, and culling state), or leave
// Drawable nil and supply Mesh / GPUMesh (with optional Instances /
// InstanceBuffer, AlphaMask, and Displacement) for standalone or instanced
// geometry.
type GPUPickEntry struct {
	// Drawable is an optional scenemodel drawable. When set, all its parts are
	// picked (or only PartIndex when SinglePart is true) using live posed geometry.
	Drawable *Drawable
	// DrawableIndex optionally overrides the reported DrawableIndex when HasDrawableIndex is true.
	DrawableIndex    int
	HasDrawableIndex bool
	// SinglePart restricts Drawable picking to PartIndex when true.
	SinglePart bool
	// PartIndex identifies the part index (for SinglePart or standalone entries).
	PartIndex int
	// ObjectID overrides the reported ObjectID (defaults to Drawable.Object).
	ObjectID string

	// Standalone / custom geometry (used when Drawable == nil, or GPUMesh overrides upload):
	Mesh        *render3d.Mesh
	GPUMesh     *render3d.GPUMesh
	Model       math3d.Mat4
	HasModel    bool
	DoubleSided bool
	CullFront   bool

	// Instancing: when len(Instances) > 0 or InstanceBuffer != nil, each instance
	// receives a unique monotonic ID = baseID + @builtin(instance_index).
	Instances      []math3d.Mat4
	InstanceBuffer *render3d.InstanceBuffer
	InstanceCount  uint32

	// Alpha-mask cutout (for standalone geometry, or overriding Drawable part material when AlphaMask is true):
	AlphaMask       bool
	AlphaCutoff     float32
	HasAlphaCutoff  bool // When true, overrides AlphaCutoff verbatim (allowing explicit 0).
	AlphaFactor     float32
	HasAlphaFactor  bool // When true, overrides AlphaFactor verbatim (allowing explicit 0).
	AlphaTexture    *Texture
	AlphaGPUTexture *render3d.GPUTexture
	UVTransform     render3d.UVTransform

	// Displacement optionally runs custom WGSL vertex displacement before projection.
	Displacement *GPUPickVertexDisplacement

	// UserData is copied verbatim onto returned GPUPickHit values.
	UserData any
}

// GPUPickEntriesFromBuilt builds a [GPUPickEntry] slice from every visible,
// enabled drawable in b, preserving each drawable's index in b.Drawables.
func GPUPickEntriesFromBuilt(b *Built) []GPUPickEntry {
	if b == nil || len(b.Drawables) == 0 {
		return nil
	}
	out := make([]GPUPickEntry, 0, len(b.Drawables))
	for i, d := range b.Drawables {
		if d == nil || len(d.Parts) == 0 || d.LODLevel() > 0 {
			continue
		}
		if d.Node != nil && (!d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled()) {
			continue
		}
		out = append(out, GPUPickEntry{
			Drawable:         d,
			DrawableIndex:    i,
			HasDrawableIndex: true,
			ObjectID:         d.Object,
		})
	}
	return out
}

// GPUPickEntryFromMultiMesh constructs an instanced [GPUPickEntry] from mm's
// visible prefix (mm.Transforms[:mm.Count()]) and parent model matrix.
func GPUPickEntryFromMultiMesh(objectID string, mm render3d.MultiMesh, model math3d.Mat4) GPUPickEntry {
	n := mm.Count()
	var transforms []math3d.Mat4
	if n > 0 {
		transforms = mm.Transforms[:n]
	}
	return GPUPickEntry{
		ObjectID:  objectID,
		GPUMesh:   mm.Mesh,
		Model:     model,
		HasModel:  true,
		Instances: transforms,
	}
}

type gpuPickRange struct {
	baseID        uint32
	count         uint32
	instanced     bool
	drawable      *Drawable
	drawableIndex int
	partIndex     int
	objectID      string
	userData      any
}

// GPUPickPlan holds the collision-free ID lookup table and target readback
// region produced by [GPUPicker.EncodePickRect] for callers driving their own
// command submission and texture readback.
type GPUPickPlan struct {
	ranges []gpuPickRange
	region render3d.ReadPixelsRegion
	target *render3d.RenderTexture
}

// Target returns the offscreen RGBA8Unorm pick [*render3d.RenderTexture] written
// by the encoded pass, or nil when nothing was encoded.
func (pl *GPUPickPlan) Target() *render3d.RenderTexture {
	if pl == nil {
		return nil
	}
	return pl.target
}

// Region returns the [render3d.ReadPixelsRegion] covering the encoded pick rect
// inside Target.
func (pl *GPUPickPlan) Region() render3d.ReadPixelsRegion {
	if pl == nil {
		return render3d.ReadPixelsRegion{}
	}
	return pl.region
}

// ResolveID maps a raw 32-bit pick ID back to its exact [GPUPickHit]. ID 0 is
// background/miss and always returns (GPUPickHit{}, false).
func (pl *GPUPickPlan) ResolveID(id uint32) (GPUPickHit, bool) {
	if pl == nil || id == 0 || len(pl.ranges) == 0 {
		return GPUPickHit{}, false
	}
	idx, found := slices.BinarySearchFunc(pl.ranges, id, func(r gpuPickRange, target uint32) int {
		if target < r.baseID {
			return 1
		}
		if target-r.baseID >= r.count {
			return -1
		}
		return 0
	})
	if !found {
		return GPUPickHit{}, false
	}
	r := pl.ranges[idx]
	instID := -1
	if r.instanced {
		instID = int(id - r.baseID)
	}
	return GPUPickHit{
		ID:            id,
		Drawable:      r.drawable,
		DrawableIndex: r.drawableIndex,
		PartIndex:     r.partIndex,
		InstanceID:    instID,
		ObjectID:      r.objectID,
		UserData:      r.userData,
	}, true
}

// DecodeNRGBA extracts all unique visible [GPUPickHit] entries from a straight
// RGBA8 image read back from [GPUPickPlan.Target] at [GPUPickPlan.Region],
// sorted deterministically by ascending ID.
func (pl *GPUPickPlan) DecodeNRGBA(img *image.NRGBA) []GPUPickHit {
	if pl == nil || img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	seen := make(map[uint32]struct{})
	var ids []uint32
	for y := range h {
		row := y * img.Stride
		for x := range w {
			off := row + x*4
			id := unpackPickIDRGBA(img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3])
			if id == 0 {
				continue
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	hits := make([]GPUPickHit, 0, len(ids))
	for _, id := range ids {
		if hit, ok := pl.ResolveID(id); ok {
			hits = append(hits, hit)
		}
	}
	return hits
}

func unpackPickIDRGBA(r, g, b, a byte) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16 | uint32(a)<<24
}

type gpuPickPipelineKey struct {
	instanced    bool
	reversedZ    bool
	cullMode     gpu.CullMode
	frontFace    gpu.FrontFace
	displaceWGSL string
}

type gpuPickPartKey struct {
	drawable  *Drawable
	partIndex int
	// uvSet is the UV set of the vertex UVs (withVertexUVs).
	uvSet uint8
}

type gpuPickTexEntry struct {
	gpuTex  *render3d.GPUTexture // owned when from *Texture
	sampler render3d.SamplerOptions
	bg      *gpu.BindGroup
}

type gpuPickDraw struct {
	mesh       *render3d.GPUMesh
	instBuf    *render3d.InstanceBuffer
	instCount  uint32
	instanced  bool
	model      math3d.Mat4
	alphaMask  bool
	alphaFac   float32
	alphaCut   float32
	uvTrans    render3d.UVTransform
	texBG      *gpu.BindGroup
	cullMode   gpu.CullMode
	frontFace  gpu.FrontFace
	displace   *GPUPickVertexDisplacement
	baseID     uint32
	uniformOff uint64
}

// GPUPicker renders monotonic, collision-free 32-bit pick IDs into a compact
// offscreen RGBA8Unorm + Depth32Float render target using a tight sub-frustum
// crop projection matrix focused strictly on the cursor pixel (1x1) or pick
// rectangle.
//
// It supports static meshes, instanced meshes (assigning unique per-instance
// IDs via @builtin(instance_index)), alpha-masked cutouts (respecting
// Material.AlphaCutoff, Material.BaseColor.W, Material.UVTransform, and
// Texture.Sampler), live morphed/skinned/cloth drawables, custom WGSL vertex
// displacement, and both forward-Z and reversed-Z cameras.
//
// Notes and caveats:
//   - Alpha-mask sampling uses the UVs of the base color texture; Material.Triplanar projection
//     and per-vertex COLOR_0 alpha modulation are not evaluated in the ID pass.
//   - Instanced draws share a single pipeline FrontFace derived from the entry
//     Model matrix; if individual instance transforms mix positive and negative
//     determinants, set DoubleSided: true on the entry to avoid culling flipped
//     instances.
//   - Call [GPUPicker.BeginFrame] once per frame when batching multiple
//     [GPUPicker.EncodePickRect] passes to reset the dynamic uniform ring and
//     release retired GPU objects. Standalone synchronous [GPUPicker.PickID] and
//     [GPUPicker.PickRect] calls automatically reclaim transient resources once
//     readback finishes when no unsubmitted [GPUPicker.EncodePickRect] pass is
//     pending.
//   - Call [GPUPicker.Close] (or dispose the owning [*core.Scope]) when done.
type GPUPicker struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	retained   bool
	closed     bool

	slotAlign     uint64
	uniformBuf    *gpu.Buffer
	uniformBG     *gpu.BindGroup
	uniformCap    int
	uniformCursor int

	drawLayout     *gpu.BindGroupLayout
	texLayout      *gpu.BindGroupLayout
	defaultSampler *render3d.GPUSampler
	whiteTex       *render3d.GPUTexture
	whiteTexBG     *gpu.BindGroup

	rt *render3d.RenderTexture

	pipelines         map[gpuPickPipelineKey]*gpu.Pipeline
	partMeshes        map[gpuPickPartKey]*render3d.GPUMesh
	partUsedFrame     map[gpuPickPartKey]uint64
	samplers          map[render3d.SamplerOptions]*render3d.GPUSampler
	texCache          map[*Texture]gpuPickTexEntry
	extTexBGs         map[*render3d.GPUTexture]*gpu.BindGroup
	instBufs          []*render3d.InstanceBuffer
	instCursor        int
	frameGen          uint64
	hasPendingEncoded bool
	vertScratch       []byte
	lastPlan          *GPUPickPlan

	retiredRTs      []*render3d.RenderTexture
	retiredBufs     []*gpu.Buffer
	retiredBGs      []*gpu.BindGroup
	retiredMeshes   []*render3d.GPUMesh
	retiredTextures []*render3d.GPUTexture
	retiredInstBufs []*render3d.InstanceBuffer
	retiredPipes    []*gpu.Pipeline
	retiredSamplers []*render3d.GPUSampler
}

// NewGPUPicker allocates a collision-free GPU ID-buffer picker on dev, owned by
// cx (nil allowed for headless tests closed explicitly via [GPUPicker.Close]).
func NewGPUPicker(cx *core.Scope, dev *gpu.Device, opts GPUPickOptions) (*GPUPicker, error) {
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: owning scope is disposed"}
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	label := opts.Label
	if label == "" {
		label = "scenemodel.gpu_picker"
	}
	maxDraws := opts.MaxDrawsPerFrame
	if maxDraws <= 0 {
		maxDraws = gpuPickDefaultMaxDraws
	}

	var baseScope *core.Scope
	if cx != nil {
		cx.Run(func() {
			baseScope = cx.Child()
		})
	}

	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	slotAlign := alignUpPick(gpuPickUniformSize, minAlign)

	p := &GPUPicker{
		ownerScope:    cx,
		baseScope:     baseScope,
		dev:           dev,
		label:         label,
		retained:      opts.Retained,
		slotAlign:     slotAlign,
		frameGen:      1,
		pipelines:     make(map[gpuPickPipelineKey]*gpu.Pipeline),
		partMeshes:    make(map[gpuPickPartKey]*render3d.GPUMesh),
		partUsedFrame: make(map[gpuPickPartKey]uint64),
		samplers:      make(map[render3d.SamplerOptions]*render3d.GPUSampler),
		texCache:      make(map[*Texture]gpuPickTexEntry),
		extTexBGs:     make(map[*render3d.GPUTexture]*gpu.BindGroup),
	}

	ok := false
	defer func() {
		if !ok {
			_ = p.Close()
		}
	}()

	var err error
	p.runBase(func() {
		p.drawLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".draw_layout",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageVertex | gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		})
		if err != nil {
			return
		}
		p.texLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".tex_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:    0,
					Visibility: gpu.StageFragment,
					Type:       gpu.BindingTexture,
				},
				{
					Binding:    1,
					Visibility: gpu.StageFragment,
					Type:       gpu.BindingSampler,
				},
			},
		})
		if err != nil {
			return
		}
		p.defaultSampler, err = render3d.NewGPUSampler(baseScope, dev, render3d.SamplerOptions{
			Label:     label + ".sampler",
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressRepeat,
			AddressV:  gpu.AddressRepeat,
			AddressW:  gpu.AddressRepeat,
			Retained:  opts.Retained,
		})
		if err != nil {
			return
		}
		whiteImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		whiteImg.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		p.whiteTex, err = render3d.UploadTexture(baseScope, dev, whiteImg, render3d.TextureUpload{
			Label:    label + ".white",
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.whiteTexBG, err = dev.CreateBindGroupDesc(baseScope, gpu.BindGroupDesc{
			Label:  label + ".white_bg",
			Layout: p.texLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: p.whiteTex.Texture()},
				{Binding: 1, Sampler: p.defaultSampler.Sampler()},
			},
		})
	})
	if err != nil {
		return nil, err
	}

	if err := p.allocUniformRing(maxDraws); err != nil {
		return nil, err
	}

	// Register cleanup on baseScope (child of cx) so explicit Close() disposes
	// baseScope and unlinks the closure immediately from long-lived parent scopes.
	if p.baseScope != nil {
		p.runBase(func() {
			p.baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	ok = true
	return p, nil
}

func (p *GPUPicker) runBase(fn func()) {
	if p.baseScope == nil {
		fn()
		return
	}
	p.baseScope.Run(fn)
}

func (p *GPUPicker) allocUniformRing(capacity int) error {
	var (
		buf *gpu.Buffer
		bg  *gpu.BindGroup
		err error
	)
	p.runBase(func() {
		buf, err = p.dev.CreateBuffer(p.baseScope, gpu.BufferDesc{
			Label:    p.label + ".uniforms",
			Size:     uint64(capacity) * p.slotAlign,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		bg, err = p.dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
			Label:  p.label + ".uniform_bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  buf,
				Offset:  0,
				Size:    gpuPickUniformSize,
			}},
		})
		if err != nil {
			_ = buf.Close()
			buf = nil
		}
	})
	if err != nil {
		return err
	}
	if p.uniformBuf != nil {
		p.retiredBufs = append(p.retiredBufs, p.uniformBuf)
	}
	if p.uniformBG != nil {
		p.retiredBGs = append(p.retiredBGs, p.uniformBG)
	}
	p.uniformBuf = buf
	p.uniformBG = bg
	p.uniformCap = capacity
	p.uniformCursor = 0
	return nil
}

func (p *GPUPicker) ensureWhiteBindGroup() (*gpu.BindGroup, error) {
	if p.whiteTexBG != nil && p.whiteTexBG.Valid() && p.whiteTex != nil && p.whiteTex.Valid() && p.defaultSampler != nil && p.defaultSampler.Valid() {
		return p.whiteTexBG, nil
	}
	var err error
	p.runBase(func() {
		if p.defaultSampler == nil || !p.defaultSampler.Valid() {
			if p.defaultSampler != nil {
				p.retiredSamplers = append(p.retiredSamplers, p.defaultSampler)
			}
			p.defaultSampler, err = render3d.NewGPUSampler(p.baseScope, p.dev, render3d.SamplerOptions{
				Label:     p.label + ".sampler",
				MinFilter: gpu.FilterNearest,
				MagFilter: gpu.FilterNearest,
				AddressU:  gpu.AddressRepeat,
				AddressV:  gpu.AddressRepeat,
				AddressW:  gpu.AddressRepeat,
				Retained:  p.retained,
			})
			if err != nil {
				return
			}
		}
		if p.whiteTex == nil || !p.whiteTex.Valid() {
			if p.whiteTex != nil {
				p.retiredTextures = append(p.retiredTextures, p.whiteTex)
			}
			whiteImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
			whiteImg.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			p.whiteTex, err = render3d.UploadTexture(p.baseScope, p.dev, whiteImg, render3d.TextureUpload{
				Label:    p.label + ".white",
				Retained: p.retained,
			})
			if err != nil {
				return
			}
		}
		if p.whiteTexBG != nil {
			p.retiredBGs = append(p.retiredBGs, p.whiteTexBG)
		}
		p.whiteTexBG, err = p.dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
			Label:  p.label + ".white_bg",
			Layout: p.texLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: p.whiteTex.Texture()},
				{Binding: 1, Sampler: p.defaultSampler.Sampler()},
			},
		})
	})
	if err != nil {
		return nil, err
	}
	return p.whiteTexBG, nil
}

func (p *GPUPicker) acquireSampler(opts render3d.SamplerOptions) (*render3d.GPUSampler, error) {
	key := opts
	key.Label = ""
	key.Retained = p.retained
	if cached, ok := p.samplers[key]; ok {
		if cached != nil && cached.Valid() {
			return cached, nil
		}
		if cached != nil {
			p.retiredSamplers = append(p.retiredSamplers, cached)
		}
		delete(p.samplers, key)
	}
	createOpts := key
	createOpts.Label = p.label + ".tex_sampler"
	var (
		gs  *render3d.GPUSampler
		err error
	)
	p.runBase(func() {
		gs, err = render3d.NewGPUSampler(p.baseScope, p.dev, createOpts)
	})
	if err != nil {
		return nil, err
	}
	p.samplers[key] = gs
	return gs, nil
}

func (p *GPUPicker) ensureRenderTarget(w, h uint32) error {
	if p.rt != nil && p.rt.Valid() && p.rt.Width() >= w && p.rt.Height() >= h {
		return nil
	}
	targetW, targetH := w, h
	if p.rt != nil && p.rt.Valid() {
		if p.rt.Width() > targetW {
			targetW = p.rt.Width()
		}
		if p.rt.Height() > targetH {
			targetH = p.rt.Height()
		}
	}
	var (
		next *render3d.RenderTexture
		err  error
	)
	p.runBase(func() {
		next, err = render3d.NewRenderTexture(p.baseScope, p.dev, render3d.RenderTextureDesc{
			Label:       p.label + ".target",
			Width:       targetW,
			Height:      targetH,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			Retained:    p.retained,
		})
	})
	if err != nil {
		return err
	}
	if p.rt != nil {
		p.retiredRTs = append(p.retiredRTs, p.rt)
	}
	p.rt = next
	return nil
}

// Valid reports whether p is open and backed by a live GPU device.
func (p *GPUPicker) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() {
		return false
	}
	if p.ownerScope != nil && p.ownerScope.Disposed() {
		return false
	}
	return p.uniformBuf != nil && p.uniformBuf.Valid() && p.uniformBG != nil && p.uniformBG.Valid()
}

// BeginFrame resets the dynamic-offset uniform ring cursor and instance buffer
// cursor, advances the internal frame generation, and closes any GPU resources
// retired during prior frames.
func (p *GPUPicker) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameGen++
	p.uniformCursor = 0
	p.instCursor = 0
	p.hasPendingEncoded = false
	p.flushRetired()
}

func (p *GPUPicker) reclaimSyncFrameIfIdle() {
	if p == nil || p.closed || p.hasPendingEncoded {
		return
	}
	p.frameGen++
	p.uniformCursor = 0
	p.instCursor = 0
	p.flushRetired()
}

func (p *GPUPicker) flushRetired() {
	for i, rt := range p.retiredRTs {
		if rt != nil {
			_ = rt.Close()
		}
		p.retiredRTs[i] = nil
	}
	p.retiredRTs = p.retiredRTs[:0]

	for i, bg := range p.retiredBGs {
		if bg != nil {
			_ = bg.Close()
		}
		p.retiredBGs[i] = nil
	}
	p.retiredBGs = p.retiredBGs[:0]

	for i, buf := range p.retiredBufs {
		if buf != nil {
			_ = buf.Close()
		}
		p.retiredBufs[i] = nil
	}
	p.retiredBufs = p.retiredBufs[:0]

	for i, m := range p.retiredMeshes {
		if m != nil {
			_ = m.Close()
		}
		p.retiredMeshes[i] = nil
	}
	p.retiredMeshes = p.retiredMeshes[:0]

	for i, gt := range p.retiredTextures {
		if gt != nil {
			_ = gt.Close()
		}
		p.retiredTextures[i] = nil
	}
	p.retiredTextures = p.retiredTextures[:0]

	for i, ib := range p.retiredInstBufs {
		if ib != nil {
			_ = ib.Close()
		}
		p.retiredInstBufs[i] = nil
	}
	p.retiredInstBufs = p.retiredInstBufs[:0]

	for i, pipe := range p.retiredPipes {
		if pipe != nil {
			_ = pipe.Close()
		}
		p.retiredPipes[i] = nil
	}
	p.retiredPipes = p.retiredPipes[:0]

	for i, s := range p.retiredSamplers {
		if s != nil {
			_ = s.Close()
		}
		p.retiredSamplers[i] = nil
	}
	p.retiredSamplers = p.retiredSamplers[:0]
}

// Close releases every GPU resource owned by p and disposes its internal child
// scope. It is safe to call more than once.
func (p *GPUPicker) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.flushRetired()

	if p.rt != nil {
		_ = p.rt.Close()
		p.rt = nil
	}
	for k, pipe := range p.pipelines {
		if pipe != nil {
			_ = pipe.Close()
		}
		delete(p.pipelines, k)
	}
	for k, gm := range p.partMeshes {
		if gm != nil {
			_ = gm.Close()
		}
		delete(p.partMeshes, k)
	}
	clear(p.partUsedFrame)
	for k, te := range p.texCache {
		if te.bg != nil {
			_ = te.bg.Close()
		}
		if te.gpuTex != nil {
			_ = te.gpuTex.Close()
		}
		delete(p.texCache, k)
	}
	for k, bg := range p.extTexBGs {
		if bg != nil {
			_ = bg.Close()
		}
		delete(p.extTexBGs, k)
	}
	for k, gs := range p.samplers {
		if gs != nil {
			_ = gs.Close()
		}
		delete(p.samplers, k)
	}
	for i, ib := range p.instBufs {
		if ib != nil {
			_ = ib.Close()
		}
		p.instBufs[i] = nil
	}
	p.instBufs = nil
	if p.whiteTexBG != nil {
		_ = p.whiteTexBG.Close()
		p.whiteTexBG = nil
	}
	if p.whiteTex != nil {
		_ = p.whiteTex.Close()
		p.whiteTex = nil
	}
	if p.defaultSampler != nil {
		_ = p.defaultSampler.Close()
		p.defaultSampler = nil
	}
	if p.uniformBG != nil {
		_ = p.uniformBG.Close()
		p.uniformBG = nil
	}
	if p.uniformBuf != nil {
		_ = p.uniformBuf.Close()
		p.uniformBuf = nil
	}
	if p.drawLayout != nil {
		_ = p.drawLayout.Close()
		p.drawLayout = nil
	}
	if p.texLayout != nil {
		_ = p.texLayout.Close()
		p.texLayout = nil
	}
	if p.baseScope != nil {
		scope := p.baseScope
		p.baseScope = nil
		scope.Dispose()
	}
	p.lastPlan = nil
	return nil
}

// ResolveID looks up id in the ID table from the most recent pick pass.
func (p *GPUPicker) ResolveID(id uint32) (GPUPickHit, bool) {
	if p == nil || p.lastPlan == nil {
		return GPUPickHit{}, false
	}
	return p.lastPlan.ResolveID(id)
}

// EncodePickRect records the collision-free ID-buffer render pass for rect onto
// enc without calling dev.Submit, returning a [*GPUPickPlan] whose Target,
// Region, ResolveID, and DecodeNRGBA decode the readback bytes after submission.
func (p *GPUPicker) EncodePickRect(enc *gpu.Encoder, cam *scene3d.Camera, rect GPUPickRect, viewW, viewH float32, entries []GPUPickEntry) (*GPUPickPlan, error) {
	if enc == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: nil command encoder"}
	}
	if !p.Valid() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: GPU picker is closed or device is lost"}
	}
	if cam == nil {
		return nil, errors.New("scenemodel: nil camera")
	}
	if !isFinitePosPick(viewW) || !isFinitePosPick(viewH) {
		return nil, fmt.Errorf("scenemodel: invalid viewport size (%g, %g)", viewW, viewH)
	}
	clamped, ok := clampPickRect(rect, viewW, viewH)
	if !ok {
		p.lastPlan = nil
		return &GPUPickPlan{}, nil
	}
	minX := float32(clamped.X) / viewW
	maxX := float32(clamped.X+clamped.Width) / viewW
	minY := float32(clamped.Y) / viewH
	maxY := float32(clamped.Y+clamped.Height) / viewH
	plan, err := p.encodePickSubFrustum(enc, cam, minX, minY, maxX, maxY, uint32(clamped.Width), uint32(clamped.Height), entries)
	if err != nil {
		return nil, err
	}
	p.hasPendingEncoded = true
	return plan, nil
}

func (p *GPUPicker) encodePickSubFrustum(enc *gpu.Encoder, cam *scene3d.Camera, minX, minY, maxX, maxY float32, targetW, targetH uint32, entries []GPUPickEntry) (*GPUPickPlan, error) {
	if uint64(targetW)*uint64(targetH) > gpuPickMaxRectPixels {
		return nil, fmt.Errorf("scenemodel: pick rect %dx%d exceeds maximum %d pixels", targetW, targetH, gpuPickMaxRectPixels)
	}
	if err := p.ensureRenderTarget(targetW, targetH); err != nil {
		return nil, err
	}
	whiteBG, err := p.ensureWhiteBindGroup()
	if err != nil {
		return nil, err
	}

	cropVP := buildCropViewProj(cam.ViewProj(), minX, minY, maxX, maxY)
	reversedZ := cam.Projection.ReversedZ

	draws, ranges, err := p.prepareDraws(entries, reversedZ)
	if err != nil {
		return nil, err
	}

	// Pre-resolve every pipeline before opening the render pass so invalid
	// Displacement.WGSL fails cleanly without leaving a partial pass recorded.
	drawPipes := make([]*gpu.Pipeline, len(draws))
	for i := range draws {
		d := &draws[i]
		dispWGSL := ""
		if d.displace != nil {
			dispWGSL = d.displace.WGSL
		}
		pipe, err := p.pipelineFor(gpuPickPipelineKey{
			instanced:    d.instanced,
			reversedZ:    reversedZ,
			cullMode:     d.cullMode,
			frontFace:    d.frontFace,
			displaceWGSL: dispWGSL,
		})
		if err != nil {
			return nil, err
		}
		drawPipes[i] = pipe
	}

	if len(draws) > 0 {
		if p.uniformCursor+len(draws) > p.uniformCap || p.uniformBuf == nil || !p.uniformBuf.Valid() || p.uniformBG == nil || !p.uniformBG.Valid() {
			newCap := max(p.uniformCap*2, len(draws))
			if err := p.allocUniformRing(newCap); err != nil {
				return nil, err
			}
		}
		var ubuf [gpuPickUniformSize]byte
		for i := range draws {
			d := &draws[i]
			slot := p.uniformCursor
			p.uniformCursor++
			d.uniformOff = uint64(slot) * p.slotAlign
			encodePickUniform(ubuf[:], cropVP, d)
			p.dev.WriteBuffer(p.uniformBuf, d.uniformOff, ubuf[:])
		}
	}

	clearDepth := float32(1.0)
	if reversedZ {
		clearDepth = 0.0
	}
	rt := p.rt.Target()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rt.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0x000000, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      rt.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   clearDepth,
		},
	})
	pass.SetViewport(0, 0, float32(targetW), float32(targetH), 0, 1)
	pass.SetScissor(0, 0, int32(targetW), int32(targetH))

	for i := range draws {
		d := &draws[i]
		pass.SetPipeline(drawPipes[i])
		pass.SetBindGroup(0, p.uniformBG, uint32(d.uniformOff))
		texBG := d.texBG
		if texBG == nil {
			texBG = whiteBG
		}
		pass.SetBindGroup(1, texBG)
		if d.instanced {
			d.mesh.DrawInstanced(pass, d.instBuf, 0, d.instCount)
		} else {
			d.mesh.Draw(pass)
		}
	}
	pass.End()

	plan := &GPUPickPlan{
		ranges: ranges,
		target: p.rt,
		region: render3d.ReadPixelsRegion{
			X:      0,
			Y:      0,
			Width:  int(targetW),
			Height: int(targetH),
		},
	}
	p.lastPlan = plan
	return plan, nil
}

// PickID renders a 1x1 sub-frustum crop focused on (screenX, screenY) in a
// viewport of size (viewW, viewH), submits the command buffer, and synchronously
// reads back the single RGBA8 pixel ID.
//
// Synchronous readback succeeds inline on devices whose gpu.Device.ReadTexture
// delivers inline (such as gpu.SoftwareRenderer). On asynchronous GPU backends,
// call [GPUPicker.EncodePickRect] and [render3d.RenderTexture.ReadPixelsAsync].
func (p *GPUPicker) PickID(cam *scene3d.Camera, screenX, screenY, viewW, viewH float32, entries []GPUPickEntry) (GPUPickHit, bool, error) {
	if !p.Valid() {
		return GPUPickHit{}, false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: GPU picker is closed or device is lost"}
	}
	if cam == nil {
		return GPUPickHit{}, false, errors.New("scenemodel: nil camera")
	}
	if !isFinitePosPick(viewW) || !isFinitePosPick(viewH) {
		return GPUPickHit{}, false, fmt.Errorf("scenemodel: invalid viewport size (%g, %g)", viewW, viewH)
	}
	if !finite32PickModel(screenX) || !finite32PickModel(screenY) || screenX < 0 || screenY < 0 || screenX >= viewW || screenY >= viewH {
		p.lastPlan = nil
		return GPUPickHit{}, false, nil
	}
	// Center the 1x1 crop frustum directly on (screenX, screenY) so its single
	// pixel center matches Camera.ScreenRay(screenX, screenY, viewW, viewH).
	minX := (screenX - 0.5) / viewW
	maxX := (screenX + 0.5) / viewW
	minY := (screenY - 0.5) / viewH
	maxY := (screenY + 0.5) / viewH

	enc := p.dev.BeginEncoder()
	plan, err := p.encodePickSubFrustum(enc, cam, minX, minY, maxX, maxY, 1, 1, entries)
	if err != nil {
		return GPUPickHit{}, false, err
	}
	p.dev.Submit(enc.Finish())

	img, err := plan.target.ReadPixels(p.dev, plan.region)
	if err != nil {
		return GPUPickHit{}, false, err
	}
	p.reclaimSyncFrameIfIdle()
	if len(img.Pix) < 4 {
		return GPUPickHit{}, false, nil
	}
	id := unpackPickIDRGBA(img.Pix[0], img.Pix[1], img.Pix[2], img.Pix[3])
	if id == 0 {
		return GPUPickHit{}, false, nil
	}
	hit, ok := plan.ResolveID(id)
	return hit, ok, nil
}

// PickRect renders the exact sub-frustum covering rect inside a viewport of
// size (viewW, viewH), submits the command buffer, synchronously reads back the
// RGBA8 ID buffer, and returns all unique visible [GPUPickHit] entries sorted
// by ascending ID.
func (p *GPUPicker) PickRect(cam *scene3d.Camera, rect GPUPickRect, viewW, viewH float32, entries []GPUPickEntry) ([]GPUPickHit, error) {
	if !p.Valid() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: GPU picker is closed or device is lost"}
	}
	if cam == nil {
		return nil, errors.New("scenemodel: nil camera")
	}
	if !isFinitePosPick(viewW) || !isFinitePosPick(viewH) {
		return nil, fmt.Errorf("scenemodel: invalid viewport size (%g, %g)", viewW, viewH)
	}
	clamped, ok := clampPickRect(rect, viewW, viewH)
	if !ok {
		p.lastPlan = nil
		return nil, nil
	}
	minX := float32(clamped.X) / viewW
	maxX := float32(clamped.X+clamped.Width) / viewW
	minY := float32(clamped.Y) / viewH
	maxY := float32(clamped.Y+clamped.Height) / viewH

	enc := p.dev.BeginEncoder()
	plan, err := p.encodePickSubFrustum(enc, cam, minX, minY, maxX, maxY, uint32(clamped.Width), uint32(clamped.Height), entries)
	if err != nil {
		return nil, err
	}
	if plan.target == nil {
		return nil, nil
	}
	p.dev.Submit(enc.Finish())

	img, err := plan.target.ReadPixels(p.dev, plan.region)
	if err != nil {
		return nil, err
	}
	p.reclaimSyncFrameIfIdle()
	return plan.DecodeNRGBA(img), nil
}

// PickBuiltID is a convenience wrapper calling [GPUPicker.PickID] on every
// visible, enabled drawable in b.
func (p *GPUPicker) PickBuiltID(cam *scene3d.Camera, screenX, screenY, viewW, viewH float32, b *Built) (GPUPickHit, bool, error) {
	return p.PickID(cam, screenX, screenY, viewW, viewH, GPUPickEntriesFromBuilt(b))
}

// PickBuiltRect is a convenience wrapper calling [GPUPicker.PickRect] on every
// visible, enabled drawable in b.
func (p *GPUPicker) PickBuiltRect(cam *scene3d.Camera, rect GPUPickRect, viewW, viewH float32, b *Built) ([]GPUPickHit, error) {
	return p.PickRect(cam, rect, viewW, viewH, GPUPickEntriesFromBuilt(b))
}

// allocPickIDRange allocates a contiguous non-zero 32-bit pick ID range in
// [1, math.MaxUint32] without uint32 wraparound.
func allocPickIDRange(nextID *uint64, count uint32) (uint32, error) {
	if count == 0 {
		return 0, nil
	}
	if *nextID > math.MaxUint32 || uint64(count) > uint64(math.MaxUint32)-*nextID+1 {
		return 0, errors.New("scenemodel: GPU pick ID table overflowed 32-bit ID space")
	}
	base := uint32(*nextID)
	*nextID += uint64(count)
	return base, nil
}

func (p *GPUPicker) prepareDraws(entries []GPUPickEntry, _ bool) ([]gpuPickDraw, []gpuPickRange, error) {
	var (
		draws  []gpuPickDraw
		ranges []gpuPickRange
		nextID uint64 = 1
	)

	for ei := range entries {
		e := &entries[ei]
		drawIdx := ei
		if e.HasDrawableIndex {
			drawIdx = e.DrawableIndex
		}

		if e.Drawable != nil {
			d := e.Drawable
			if d.Node != nil && (!d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled()) {
				continue
			}
			objID := e.ObjectID
			if objID == "" {
				objID = d.Object
			}
			startPart, endPart := 0, len(d.Parts)
			if e.SinglePart {
				if e.PartIndex < 0 || e.PartIndex >= len(d.Parts) {
					continue
				}
				startPart, endPart = e.PartIndex, e.PartIndex+1
			}
			for pi := startPart; pi < endPart; pi++ {
				part := &d.Parts[pi]
				posed, world := d.PosedMesh(pi)
				if e.HasModel {
					world = e.Model
				}
				if len(posed.Positions) < 3 {
					continue
				}
				dynamic := d.Skin != nil || part.morph != nil || part.cloth != nil || part.softBody != nil
				var uvSet uint8
				if part.Material.AlphaMode == render3d.AlphaMask && e.AlphaTexture == nil && e.AlphaGPUTexture == nil {
					uvSet = vertexUVSet(&part.Material)
				}
				gm, err := p.meshForPart(d, pi, uvSet, posed, dynamic)
				if err != nil {
					return nil, nil, err
				}
				instBuf, instCount, instanced, err := p.resolveInstances(e)
				if err != nil {
					return nil, nil, err
				}
				if instanced && instCount == 0 {
					continue
				}
				idCount := uint32(1)
				if instanced {
					idCount = instCount
				}
				baseID, err := allocPickIDRange(&nextID, idCount)
				if err != nil {
					return nil, nil, err
				}

				alphaMask := part.Material.AlphaMode == render3d.AlphaMask || e.AlphaMask
				alphaFac := part.Material.BaseColor.W
				alphaCut := sanitizeAlphaCutoff(part.Material.AlphaCutoff)
				uvTrans, uvRotation := materialUVTransform(&part.Material)
				uvTrans.Rotation = uvRotation
				var texBG *gpu.BindGroup
				if alphaMask {
					if e.HasAlphaFactor {
						alphaFac = e.AlphaFactor
					} else if e.AlphaMask && e.AlphaFactor > 0 {
						alphaFac = e.AlphaFactor
					} else if e.AlphaMask && part.Material.AlphaMode != render3d.AlphaMask && part.Material.BaseColor == (math3d.Vec4{}) {
						alphaFac = 1
					}
					if e.HasAlphaCutoff {
						alphaCut = sanitizeAlphaCutoff(e.AlphaCutoff)
					} else if e.AlphaMask && e.AlphaCutoff > 0 {
						alphaCut = sanitizeAlphaCutoff(e.AlphaCutoff)
					} else if e.AlphaMask && part.Material.AlphaMode != render3d.AlphaMask {
						alphaCut = 0.5
					}
					if e.AlphaMask && e.UVTransform != (render3d.UVTransform{}) {
						uvTrans = e.UVTransform
					}
					tex := e.AlphaTexture
					if tex == nil {
						tex = part.Material.BaseColorTexture
					}
					texBG, err = p.resolveAlphaBindGroup(tex, e.AlphaGPUTexture)
					if err != nil {
						return nil, nil, err
					}
				}

				doubleSided := part.Material.DoubleSided || e.DoubleSided
				cullFront := part.Material.CullFront || e.CullFront
				cullMode := resolvePickCullMode(doubleSided, cullFront)
				frontFace := gpu.FrontCCW
				if drawablePartMirroredWithModel(d, pi, world, e.HasModel) {
					frontFace = gpu.FrontCW
				}

				draws = append(draws, gpuPickDraw{
					mesh:      gm,
					instBuf:   instBuf,
					instCount: instCount,
					instanced: instanced,
					model:     world,
					alphaMask: alphaMask,
					alphaFac:  alphaFac,
					alphaCut:  alphaCut,
					uvTrans:   uvTrans,
					texBG:     texBG,
					cullMode:  cullMode,
					frontFace: frontFace,
					displace:  e.Displacement,
					baseID:    baseID,
				})
				ranges = append(ranges, gpuPickRange{
					baseID:        baseID,
					count:         idCount,
					instanced:     instanced,
					drawable:      d,
					drawableIndex: drawIdx,
					partIndex:     pi,
					objectID:      objID,
					userData:      e.UserData,
				})
			}
			continue
		}

		// Standalone / custom / instanced entry without a Drawable.
		gm, err := p.resolveStandaloneMesh(e)
		if err != nil {
			return nil, nil, err
		}
		if gm == nil || !gm.Valid() {
			continue
		}
		instBuf, instCount, instanced, err := p.resolveInstances(e)
		if err != nil {
			return nil, nil, err
		}
		if instanced && instCount == 0 {
			continue
		}
		idCount := uint32(1)
		if instanced {
			idCount = instCount
		}
		baseID, err := allocPickIDRange(&nextID, idCount)
		if err != nil {
			return nil, nil, err
		}

		model := math3d.Mat4Identity()
		if e.HasModel {
			model = e.Model
		}
		alphaFac := e.AlphaFactor
		alphaCut := e.AlphaCutoff
		var texBG *gpu.BindGroup
		if e.AlphaMask {
			if !e.HasAlphaFactor && alphaFac <= 0 {
				alphaFac = 1
			}
			if e.HasAlphaCutoff {
				alphaCut = sanitizeAlphaCutoff(e.AlphaCutoff)
			} else if alphaCut <= 0 {
				alphaCut = 0.5
			} else {
				alphaCut = sanitizeAlphaCutoff(alphaCut)
			}
			texBG, err = p.resolveAlphaBindGroup(e.AlphaTexture, e.AlphaGPUTexture)
			if err != nil {
				return nil, nil, err
			}
		}
		cullMode := resolvePickCullMode(e.DoubleSided, e.CullFront)
		frontFace := gpu.FrontCCW
		if model.Mat3().Det() < 0 {
			frontFace = gpu.FrontCW
		}

		draws = append(draws, gpuPickDraw{
			mesh:      gm,
			instBuf:   instBuf,
			instCount: instCount,
			instanced: instanced,
			model:     model,
			alphaMask: e.AlphaMask,
			alphaFac:  alphaFac,
			alphaCut:  alphaCut,
			uvTrans:   e.UVTransform,
			texBG:     texBG,
			cullMode:  cullMode,
			frontFace: frontFace,
			displace:  e.Displacement,
			baseID:    baseID,
		})
		ranges = append(ranges, gpuPickRange{
			baseID:        baseID,
			count:         idCount,
			instanced:     instanced,
			drawable:      nil,
			drawableIndex: drawIdx,
			partIndex:     e.PartIndex,
			objectID:      e.ObjectID,
			userData:      e.UserData,
		})
	}
	return draws, ranges, nil
}

func drawablePartMirroredWithModel(d *Drawable, pi int, world math3d.Mat4, hasModel bool) bool {
	if !hasModel {
		return d.PartMirrored(pi)
	}
	worldMirrored := world.Mat3().Det() < 0
	if d == nil || d.Skin == nil || pi < 0 || pi >= len(d.Parts) {
		return worldMirrored
	}
	part := &d.Parts[pi]
	n := len(part.Mesh.Positions)
	if part.Skin == nil || len(part.Skin.Joints) != n || len(part.Skin.Weights) != n {
		return worldMirrored
	}
	return jointsMirror(skinWeightPerJoint(part.Skin), d.Skin.JointMatrices(nil, d.Node)) != worldMirrored
}

func resolvePickCullMode(doubleSided, cullFront bool) gpu.CullMode {
	if cullFront {
		return gpu.CullFront
	}
	if doubleSided {
		return gpu.CullNone
	}
	return gpu.CullBack
}

func (p *GPUPicker) meshForPart(d *Drawable, pi int, uvSet uint8, posed render3d.Mesh, dynamic bool) (*render3d.GPUMesh, error) {
	posed = withVertexUVs(posed, uvSet)
	key := gpuPickPartKey{drawable: d, partIndex: pi, uvSet: uvSet}
	if cached, ok := p.partMeshes[key]; ok {
		if cached != nil && cached.Valid() {
			if !dynamic {
				return cached, nil
			}
			// Never overwrite a dynamic vertex buffer in-place if it was already
			// referenced earlier in this frame/encoder; retire and allocate fresh.
			if p.partUsedFrame[key] != p.frameGen &&
				uint32(len(posed.Positions)) == cached.VertexCount() &&
				uint32(len(posed.Indices)) == cached.IndexCount() {
				var err error
				p.vertScratch, err = cached.UpdateVertices(p.dev, posed, p.vertScratch)
				if err == nil {
					p.partUsedFrame[key] = p.frameGen
					return cached, nil
				}
			}
		}
		if cached != nil {
			p.retiredMeshes = append(p.retiredMeshes, cached)
		}
		delete(p.partMeshes, key)
	}
	var (
		gm  *render3d.GPUMesh
		err error
	)
	p.runBase(func() {
		gm, err = render3d.UploadMesh(p.baseScope, p.dev, posed, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.part.%s.%d", p.label, d.Object, pi),
			Retained: p.retained,
		})
	})
	if err != nil {
		return nil, err
	}
	p.partMeshes[key] = gm
	p.partUsedFrame[key] = p.frameGen
	return gm, nil
}

// resolveStandaloneMesh returns e.GPUMesh directly when provided, or uploads a
// transient GPU mesh from e.Mesh retired on the next BeginFrame / sync reclaim
// so transient caller-owned *render3d.Mesh structs never alias or leak.
func (p *GPUPicker) resolveStandaloneMesh(e *GPUPickEntry) (*render3d.GPUMesh, error) {
	if e.GPUMesh != nil {
		if !e.GPUMesh.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: invalid GPUMesh in GPUPickEntry"}
		}
		return e.GPUMesh, nil
	}
	if e.Mesh == nil || len(e.Mesh.Positions) < 3 {
		return nil, nil
	}
	var (
		gm  *render3d.GPUMesh
		err error
	)
	p.runBase(func() {
		gm, err = render3d.UploadMesh(p.baseScope, p.dev, *e.Mesh, render3d.MeshUpload{
			Label:    p.label + ".mesh",
			Retained: p.retained,
		})
	})
	if err != nil {
		return nil, err
	}
	p.retiredMeshes = append(p.retiredMeshes, gm)
	return gm, nil
}

func (p *GPUPicker) resolveInstances(e *GPUPickEntry) (*render3d.InstanceBuffer, uint32, bool, error) {
	if e.InstanceBuffer != nil {
		if !e.InstanceBuffer.Valid() {
			return nil, 0, true, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: invalid InstanceBuffer in GPUPickEntry"}
		}
		avail := e.InstanceBuffer.Count()
		cnt := e.InstanceCount
		if cnt == 0 || cnt > avail {
			cnt = avail
		}
		return e.InstanceBuffer, cnt, true, nil
	}
	if len(e.Instances) == 0 {
		return nil, 0, false, nil
	}
	n := len(e.Instances)
	var ib *render3d.InstanceBuffer
	if p.instCursor < len(p.instBufs) {
		cand := p.instBufs[p.instCursor]
		if cand != nil && cand.Valid() && cand.Capacity() >= n {
			ib = cand
		} else if cand != nil {
			p.retiredInstBufs = append(p.retiredInstBufs, cand)
			p.instBufs[p.instCursor] = nil
		}
	}
	if ib == nil {
		capWant := max(n, 64)
		var err error
		p.runBase(func() {
			ib, err = render3d.NewInstanceBuffer(p.baseScope, p.dev, render3d.InstanceBufferOptions{
				Label:    p.label + ".instances",
				Capacity: capWant,
				Retained: p.retained,
			})
		})
		if err != nil {
			return nil, 0, false, err
		}
		if p.instCursor < len(p.instBufs) {
			p.instBufs[p.instCursor] = ib
		} else {
			p.instBufs = append(p.instBufs, ib)
		}
	}
	p.instCursor++
	if err := ib.Upload(e.Instances, nil, nil); err != nil {
		return nil, 0, false, err
	}
	return ib, uint32(n), true, nil
}

func (p *GPUPicker) resolveAlphaBindGroup(tex *Texture, ext *render3d.GPUTexture) (*gpu.BindGroup, error) {
	if ext != nil {
		if !ext.Valid() {
			if prev, ok := p.extTexBGs[ext]; ok {
				if prev != nil {
					p.retiredBGs = append(p.retiredBGs, prev)
				}
				delete(p.extTexBGs, ext)
			}
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "scenemodel: invalid AlphaGPUTexture in GPUPickEntry"}
		}
		if bg, ok := p.extTexBGs[ext]; ok && bg != nil && bg.Valid() && p.defaultSampler != nil && p.defaultSampler.Valid() {
			return bg, nil
		}
		if prev, ok := p.extTexBGs[ext]; ok && prev != nil {
			p.retiredBGs = append(p.retiredBGs, prev)
			delete(p.extTexBGs, ext)
		}
		if _, err := p.ensureWhiteBindGroup(); err != nil {
			return nil, err
		}
		var (
			bg  *gpu.BindGroup
			err error
		)
		p.runBase(func() {
			bg, err = p.dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
				Label:  p.label + ".ext_alpha_bg",
				Layout: p.texLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: ext.Texture()},
					{Binding: 1, Sampler: p.defaultSampler.Sampler()},
				},
			})
		})
		if err != nil {
			return nil, err
		}
		p.extTexBGs[ext] = bg
		return bg, nil
	}
	if tex == nil {
		return p.ensureWhiteBindGroup()
	}
	sampKey := tex.Sampler
	sampKey.Label = ""
	sampKey.Retained = p.retained
	samp, err := p.acquireSampler(tex.Sampler)
	if err != nil {
		return nil, err
	}
	if cached, ok := p.texCache[tex]; ok {
		if cached.gpuTex != nil && cached.gpuTex.Valid() && cached.bg != nil && cached.bg.Valid() && cached.sampler == sampKey {
			return cached.bg, nil
		}
		if cached.bg != nil {
			p.retiredBGs = append(p.retiredBGs, cached.bg)
		}
		if cached.gpuTex != nil {
			p.retiredTextures = append(p.retiredTextures, cached.gpuTex)
		}
		delete(p.texCache, tex)
	}
	var (
		gt *render3d.GPUTexture
		bg *gpu.BindGroup
	)
	p.runBase(func() {
		if tex.KTX2 != nil && len(tex.KTX2.Bytes) > 0 {
			gt, _, err = render3d.LoadKTX2(p.baseScope, p.dev, tex.KTX2.Bytes, render3d.KTX2Upload{
				Label:      p.label + ".alpha." + tex.Name,
				Retained:   p.retained,
				Sampler:    tex.Sampler,
				ColorSpace: render3d.KTX2ColorSpaceLinear,
			})
		} else if tex.Image != nil {
			gt, err = render3d.UploadTexture(p.baseScope, p.dev, tex.Image, render3d.TextureUpload{
				Label:    p.label + ".alpha." + tex.Name,
				Retained: p.retained,
			})
		}
		if err != nil || gt == nil {
			return
		}
		bg, err = p.dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
			Label:  p.label + ".alpha_bg",
			Layout: p.texLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: gt.Texture()},
				{Binding: 1, Sampler: samp.Sampler()},
			},
		})
		if err != nil {
			_ = gt.Close()
			gt = nil
		}
	})
	if err != nil {
		return nil, err
	}
	if gt == nil {
		return p.ensureWhiteBindGroup()
	}
	p.texCache[tex] = gpuPickTexEntry{gpuTex: gt, sampler: sampKey, bg: bg}
	return bg, nil
}

func (p *GPUPicker) pipelineFor(key gpuPickPipelineKey) (*gpu.Pipeline, error) {
	if cached, ok := p.pipelines[key]; ok {
		if cached != nil && cached.Valid() {
			return cached, nil
		}
		if cached != nil {
			p.retiredPipes = append(p.retiredPipes, cached)
		}
		delete(p.pipelines, key)
	}
	src := buildGPUPickWGSL(key.instanced, key.displaceWGSL)
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return nil, err
	}
	vertexLayouts := []gpu.VertexBufferLayout{render3d.MeshVertexLayout()}
	vsEntry := "vs_pick"
	fsEntry := "fs_pick"
	if key.instanced {
		vertexLayouts = append(vertexLayouts, render3d.InstancedMeshLayout())
		vsEntry = "vs_pick_instanced"
		fsEntry = "fs_pick_instanced"
	}
	depthCmp := gpu.CompareLess
	if key.reversedZ {
		depthCmp = gpu.CompareGreater
	}

	var pipe *gpu.Pipeline
	p.runBase(func() {
		pipe, err = p.dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:         p.label + ".pipeline",
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: vsEntry},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fsEntry},
			VertexBuffers: vertexLayouts,
			Layouts:       []*gpu.BindGroupLayout{p.drawLayout, p.texLayout},
			Targets: []gpu.ColorTargetState{{
				Format:    gpu.FormatRGBA8Unorm,
				WriteMask: gpu.ColorWriteAll,
			}},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: key.frontFace,
				CullMode:  key.cullMode,
			},
			DepthStencil: &gpu.DepthStencilState{
				Format:       gpu.FormatDepth32Float,
				DepthWrite:   true,
				DepthCompare: depthCmp,
			},
			Retained: p.retained,
		})
	})
	if err != nil {
		return nil, err
	}
	p.pipelines[key] = pipe
	return pipe, nil
}

func buildGPUPickWGSL(instanced bool, displaceWGSL string) string {
	dispFn := `fn displace_vertex(pos: vec3<f32>, normal: vec3<f32>, uv: vec2<f32>, params: vec4<f32>) -> vec3<f32> {
	return pos;
}`
	if displaceWGSL != "" {
		dispFn = displaceWGSL
	}

	common := `struct PickUniform {
	view_proj: mat4x4<f32>,
	model: mat4x4<f32>,
	alpha_params: vec4<f32>,
	uv_transform: vec4<f32>,
	displace_params: vec4<f32>,
	id_info: vec4<u32>,
}

@group(0) @binding(0) var<uniform> u_pick: PickUniform;
@group(1) @binding(0) var t_alpha: texture_2d<f32>;
@group(1) @binding(1) var s_alpha: sampler;

// pick_uv takes a vertex's UVs through the alpha texture's transform, whose rotation is in alpha_params.w.
fn pick_uv(uv: vec2<f32>) -> vec2<f32> {
	let s = uv * u_pick.uv_transform.xy;
	let rot = u_pick.alpha_params.w;
	if (rot != 0.0) {
		let c = cos(rot);
		let sn = sin(rot);
		return vec2<f32>(c * s.x + sn * s.y, -sn * s.x + c * s.y) + u_pick.uv_transform.zw;
	}
	return s + u_pick.uv_transform.zw;
}

fn pack_pick_id(id: u32) -> vec4<f32> {
	let r = f32(id & 255u) / 255.0;
	let g = f32((id >> 8u) & 255u) / 255.0;
	let b = f32((id >> 16u) & 255u) / 255.0;
	let a = f32((id >> 24u) & 255u) / 255.0;
	return vec4<f32>(r, g, b, a);
}

` + dispFn + `
`

	if instanced {
		return common + `
struct PickInstancedOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) @interpolate(flat) color_id: vec4<f32>,
	@location(1) uv: vec2<f32>,
}

struct PickInstancedIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_c0: vec4<f32>,
	@location(4) inst_c1: vec4<f32>,
	@location(5) inst_c2: vec4<f32>,
	@location(6) inst_c3: vec4<f32>,
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

@vertex
fn vs_pick_instanced(in: PickInstancedIn, @builtin(instance_index) inst_idx: u32) -> PickInstancedOut {
	let p = displace_vertex(in.pos, in.normal, in.uv, u_pick.displace_params);
	let inst_mat = mat4x4<f32>(in.inst_c0, in.inst_c1, in.inst_c2, in.inst_c3);
	let world = u_pick.model * (inst_mat * vec4<f32>(p, 1.0));
	var out: PickInstancedOut;
	out.clip = u_pick.view_proj * world;
	out.color_id = pack_pick_id(u_pick.id_info.x + inst_idx);
	out.uv = pick_uv(in.uv);
	return out;
}

@fragment
fn fs_pick_instanced(in: PickInstancedOut) -> @location(0) vec4<f32> {
	if (u_pick.alpha_params.z > 0.5) {
		let texel = textureSampleLevel(t_alpha, s_alpha, in.uv, 0.0);
		let alpha = u_pick.alpha_params.x * texel.a;
		if (alpha < u_pick.alpha_params.y) {
			discard;
		}
	}
	return floor(in.color_id * 255.0 + vec4<f32>(0.5)) / 255.0;
}
`
	}

	return common + `
struct PickOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

struct PickVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_pick(in: PickVertexIn) -> PickOut {
	let p = displace_vertex(in.pos, in.normal, in.uv, u_pick.displace_params);
	let world = u_pick.model * vec4<f32>(p, 1.0);
	var out: PickOut;
	out.clip = u_pick.view_proj * world;
	out.uv = pick_uv(in.uv);
	return out;
}

@fragment
fn fs_pick(in: PickOut) -> @location(0) vec4<f32> {
	if (u_pick.alpha_params.z > 0.5) {
		let texel = textureSampleLevel(t_alpha, s_alpha, in.uv, 0.0);
		let alpha = u_pick.alpha_params.x * texel.a;
		if (alpha < u_pick.alpha_params.y) {
			discard;
		}
	}
	return pack_pick_id(u_pick.id_info.x);
}
`
}

func encodePickUniform(dst []byte, cropVP math3d.Mat4, d *gpuPickDraw) {
	putMat4Pick(dst[0:64], cropVP)
	putMat4Pick(dst[64:128], d.model)

	var useMask float32
	if d.alphaMask {
		useMask = 1
	}
	alphaFac := d.alphaFac
	if !finite32PickModel(alphaFac) {
		alphaFac = 1
	}
	alphaCut := sanitizeAlphaCutoff(d.alphaCut)
	uvt := withoutUVPivot(render3d.TextureUV{Transform: d.uvTrans}).Transform
	putVec4Pick(dst[128:144], math3d.Vec4{X: alphaFac, Y: alphaCut, Z: useMask, W: uvt.Rotation})
	putVec4Pick(dst[144:160], math3d.Vec4{X: uvt.Scale[0], Y: uvt.Scale[1], Z: uvt.Offset[0], W: uvt.Offset[1]})

	var dispParams math3d.Vec4
	if d.displace != nil {
		dispParams = d.displace.Params
	}
	putVec4Pick(dst[160:176], dispParams)

	var instFlag uint32
	if d.instanced {
		instFlag = 1
	}
	binary.LittleEndian.PutUint32(dst[176:180], d.baseID)
	binary.LittleEndian.PutUint32(dst[180:184], instFlag)
	binary.LittleEndian.PutUint32(dst[184:188], 0)
	binary.LittleEndian.PutUint32(dst[188:192], 0)
}

func putMat4Pick(dst []byte, m math3d.Mat4) {
	for i, v := range m {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
}

func putVec4Pick(dst []byte, v math3d.Vec4) {
	binary.LittleEndian.PutUint32(dst[0:4], math.Float32bits(v.X))
	binary.LittleEndian.PutUint32(dst[4:8], math.Float32bits(v.Y))
	binary.LittleEndian.PutUint32(dst[8:12], math.Float32bits(v.Z))
	binary.LittleEndian.PutUint32(dst[12:16], math.Float32bits(v.W))
}

func buildCropViewProj(baseVP math3d.Mat4, minX, minY, maxX, maxY float32) math3d.Mat4 {
	sx := 1 / (maxX - minX)
	sy := 1 / (maxY - minY)
	ox := -(minX + maxX - 1) * sx
	oy := (minY + maxY - 1) * sy
	remap := math3d.Mat4FromCols(
		math3d.Vec4{X: sx},
		math3d.Vec4{Y: sy},
		math3d.Vec4{Z: 1},
		math3d.Vec4{X: ox, Y: oy, W: 1},
	)
	return remap.Mul(baseVP)
}

func clampPickRect(rect GPUPickRect, viewW, viewH float32) (GPUPickRect, bool) {
	if rect.Width <= 0 || rect.Height <= 0 {
		return GPUPickRect{}, false
	}
	const maxCoord = float64(math.MaxInt32)
	maxWF := math.Ceil(float64(viewW))
	if maxWF > maxCoord {
		maxWF = maxCoord
	}
	maxHF := math.Ceil(float64(viewH))
	if maxHF > maxCoord {
		maxHF = maxCoord
	}
	maxW := int64(maxWF)
	maxH := int64(maxHF)
	x0 := max(int64(rect.X), int64(0))
	y0 := max(int64(rect.Y), int64(0))
	x1 := min(int64(rect.X)+int64(rect.Width), maxW)
	y1 := min(int64(rect.Y)+int64(rect.Height), maxH)
	if x1 <= x0 || y1 <= y0 {
		return GPUPickRect{}, false
	}
	return GPUPickRect{X: int(x0), Y: int(y0), Width: int(x1 - x0), Height: int(y1 - y0)}, true
}

func alignUpPick(v, align uint64) uint64 {
	if align == 0 {
		return v
	}
	rem := v % align
	if rem == 0 {
		return v
	}
	return v + (align - rem)
}

func finite32PickModel(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isFinitePosPick(v float32) bool {
	return finite32PickModel(v) && v > 0
}
