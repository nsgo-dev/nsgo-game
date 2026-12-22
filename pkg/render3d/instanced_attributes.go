package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Default conservative WebGPU vertex buffer limits used when validating layouts
// without an active [gpu.Device] or when a device reports a zero limit.
const (
	DefaultMaxVertexBuffers           uint32 = 8
	DefaultMaxVertexAttributes        uint32 = 16
	DefaultMaxVertexBufferArrayStride uint64 = 2048

	defaultInstancedAttrCapacity    = 64
	instancedAttrUnframedRetiredCap = 8
)

// ErrInvalidInstanceAttribute is wrapped by every validation error returned for
// [InstanceAttributeDesc], [InstanceStreamLayout], [InstancedAttributeBuffer],
// [InstancedBufferGeometry], and instanced [CustomMaterial] draws.
var ErrInvalidInstanceAttribute = errors.New("render3d: invalid instance attribute")

// VertexFormatByteSize returns the byte width of one attribute element for f,
// or 0 if f is not a supported [gpu.VertexFormat].
func VertexFormatByteSize(f gpu.VertexFormat) uint64 {
	switch f {
	case gpu.VertexFloat32, gpu.VertexSint32, gpu.VertexUint32, gpu.VertexUnorm8x4:
		return 4
	case gpu.VertexFloat32x2, gpu.VertexSint32x2, gpu.VertexUint32x2:
		return 8
	case gpu.VertexFloat32x3, gpu.VertexSint32x3, gpu.VertexUint32x3:
		return 12
	case gpu.VertexFloat32x4, gpu.VertexSint32x4, gpu.VertexUint32x4:
		return 16
	default:
		return 0
	}
}

// VertexFormatAlignment returns the required WebGPU byte alignment for an
// attribute offset of format f, or 0 if f is not a supported [gpu.VertexFormat].
// All portable NSGo vertex formats are 4-byte aligned (min(4, byteSize) == 4).
func VertexFormatAlignment(f gpu.VertexFormat) uint64 {
	sz := VertexFormatByteSize(f)
	if sz == 0 {
		return 0
	}
	if sz < 4 {
		return sz
	}
	return 4
}

// InstanceAttributeDesc describes one typed per-instance vertex attribute
// inside an [InstanceStreamLayout].
type InstanceAttributeDesc struct {
	Name     string           // optional human-readable label
	Location uint32           // shader @location(N)
	Format   gpu.VertexFormat // attribute element format
	Offset   uint64           // byte offset within one instance record (4-byte aligned)
}

// InstanceStreamLayout describes one [gpu.StepInstance] vertex buffer slot.
type InstanceStreamLayout struct {
	Stride     uint64
	StepRate   uint32 // 0 defaults to 1 instance per step
	Attributes []InstanceAttributeDesc
}

// DefaultInstanceStreamLayout returns the 84-byte [InstanceStreamLayout]
// matching [InstancedMeshLayout] and [InstanceBuffer]: column-major mat4x4 at
// locations 3..6 (offsets 0..48), RGBA8 unorm color at location 7 (offset 64),
// and custom vec4<f32> at location 8 (offset 68).
func DefaultInstanceStreamLayout() InstanceStreamLayout {
	return InstanceStreamLayout{
		Stride: InstanceStride,
		Attributes: []InstanceAttributeDesc{
			{Name: "model_col0", Location: InstanceModelLocation, Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset},
			{Name: "model_col1", Location: InstanceModelLocation + 1, Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 16},
			{Name: "model_col2", Location: InstanceModelLocation + 2, Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 32},
			{Name: "model_col3", Location: InstanceModelLocation + 3, Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 48},
			{Name: "color", Location: InstanceColorLocation, Format: gpu.VertexUnorm8x4, Offset: InstanceColorOffset},
			{Name: "custom", Location: InstanceCustomLocation, Format: gpu.VertexFloat32x4, Offset: InstanceCustomOffset},
		},
	}
}

// Mat4InstanceAttributes returns four consecutive [gpu.VertexFloat32x4]
// attributes at startLocation..startLocation+3 and startOffset..startOffset+48
// representing a column-major mat4x4<f32>.
func Mat4InstanceAttributes(startLocation uint32, startOffset uint64) []InstanceAttributeDesc {
	return []InstanceAttributeDesc{
		{Name: "col0", Location: startLocation, Format: gpu.VertexFloat32x4, Offset: startOffset},
		{Name: "col1", Location: startLocation + 1, Format: gpu.VertexFloat32x4, Offset: startOffset + 16},
		{Name: "col2", Location: startLocation + 2, Format: gpu.VertexFloat32x4, Offset: startOffset + 32},
		{Name: "col3", Location: startLocation + 3, Format: gpu.VertexFloat32x4, Offset: startOffset + 48},
	}
}

// PackInstanceStreamLayout builds a tightly-packed, 4-byte-aligned
// [InstanceStreamLayout] from attrs in declaration order. Any input Offset
// values are ignored and recomputed sequentially starting at byte 0, and Stride
// is set to the total packed record size.
func PackInstanceStreamLayout(attrs ...InstanceAttributeDesc) (InstanceStreamLayout, error) {
	if len(attrs) == 0 {
		return InstanceStreamLayout{}, fmt.Errorf("%w: instance stream layout requires at least one attribute", ErrInvalidInstanceAttribute)
	}
	packed := make([]InstanceAttributeDesc, len(attrs))
	var offset uint64
	for i, a := range attrs {
		sz := VertexFormatByteSize(a.Format)
		if sz == 0 {
			return InstanceStreamLayout{}, fmt.Errorf("%w: attribute %d (location %d) has unsupported vertex format %d", ErrInvalidInstanceAttribute, i, a.Location, a.Format)
		}
		align := VertexFormatAlignment(a.Format)
		if rem := offset % align; rem != 0 {
			offset += align - rem
		}
		a.Offset = offset
		packed[i] = a
		if offset > math.MaxUint64-sz {
			return InstanceStreamLayout{}, fmt.Errorf("%w: packed stride overflows uint64", ErrInvalidInstanceAttribute)
		}
		offset += sz
	}
	if rem := offset % 4; rem != 0 {
		offset += 4 - rem
	}
	layout := InstanceStreamLayout{
		Stride:     offset,
		Attributes: packed,
	}
	if err := layout.Validate(); err != nil {
		return InstanceStreamLayout{}, err
	}
	return layout, nil
}

// Validate checks l against conservative portable WebGPU vertex buffer limits
// ([DefaultMaxVertexAttributes], [DefaultMaxVertexBufferArrayStride]).
func (l InstanceStreamLayout) Validate() error {
	return l.ValidateWithLimits(gpu.Limits{})
}

// ValidateWithLimits checks l against limits (falling back to conservative
// portable WebGPU defaults for any zero limit field).
func (l InstanceStreamLayout) ValidateWithLimits(limits gpu.Limits) error {
	if len(l.Attributes) == 0 {
		return fmt.Errorf("%w: instance stream layout requires at least one attribute", ErrInvalidInstanceAttribute)
	}
	if l.Stride == 0 {
		return fmt.Errorf("%w: instance stream stride must be greater than zero", ErrInvalidInstanceAttribute)
	}
	if l.Stride%4 != 0 {
		return fmt.Errorf("%w: instance stream stride %d must be a multiple of 4", ErrInvalidInstanceAttribute, l.Stride)
	}
	if l.Stride > DefaultMaxVertexBufferArrayStride {
		return fmt.Errorf("%w: instance stream stride %d exceeds maximum %d", ErrInvalidInstanceAttribute, l.Stride, DefaultMaxVertexBufferArrayStride)
	}
	maxAttrs := limits.MaxVertexAttributes
	if maxAttrs == 0 {
		maxAttrs = DefaultMaxVertexAttributes
	}
	if uint32(len(l.Attributes)) > maxAttrs {
		return fmt.Errorf("%w: instance stream has %d attributes, exceeding limit %d", ErrInvalidInstanceAttribute, len(l.Attributes), maxAttrs)
	}
	for i, a := range l.Attributes {
		if a.Location >= maxAttrs {
			return fmt.Errorf("%w: attribute %d @location(%d) exceeds MaxVertexAttributes %d (valid range [0, %d))", ErrInvalidInstanceAttribute, i, a.Location, maxAttrs, maxAttrs)
		}
		sz := VertexFormatByteSize(a.Format)
		if sz == 0 {
			return fmt.Errorf("%w: attribute %d (location %d) has unsupported vertex format %d", ErrInvalidInstanceAttribute, i, a.Location, a.Format)
		}
		align := VertexFormatAlignment(a.Format)
		if a.Offset%align != 0 {
			return fmt.Errorf("%w: attribute %d (location %d) offset %d is not %d-byte aligned", ErrInvalidInstanceAttribute, i, a.Location, a.Offset, align)
		}
		if a.Offset > l.Stride || sz > l.Stride-a.Offset {
			return fmt.Errorf("%w: attribute %d (location %d) offset %d + size %d exceeds stride %d", ErrInvalidInstanceAttribute, i, a.Location, a.Offset, sz, l.Stride)
		}
		for j := range i {
			if l.Attributes[j].Location == a.Location {
				return fmt.Errorf("%w: duplicate shader @location(%d) within instance stream", ErrInvalidInstanceAttribute, a.Location)
			}
		}
	}
	return nil
}

// VertexBufferLayout converts l to a [gpu.VertexBufferLayout] with
// [gpu.StepInstance]. Each call returns a fresh Attributes slice.
func (l InstanceStreamLayout) VertexBufferLayout() gpu.VertexBufferLayout {
	attrs := make([]gpu.VertexAttribute, len(l.Attributes))
	for i, a := range l.Attributes {
		attrs[i] = gpu.VertexAttribute{
			Format:   a.Format,
			Offset:   a.Offset,
			Location: a.Location,
		}
	}
	return gpu.VertexBufferLayout{
		Stride:     l.Stride,
		StepMode:   gpu.StepInstance,
		StepRate:   l.StepRate,
		Attributes: attrs,
	}
}

// Clone returns a deep copy of l with an independent Attributes slice.
func (l InstanceStreamLayout) Clone() InstanceStreamLayout {
	return InstanceStreamLayout{
		Stride:     l.Stride,
		StepRate:   l.StepRate,
		Attributes: slices.Clone(l.Attributes),
	}
}

// Equal reports whether l and other describe the same GPU vertex layout
// (identical stride, effective step rate, and attribute locations, formats, and
// offsets in order; optional Name labels are ignored).
func (l InstanceStreamLayout) Equal(other InstanceStreamLayout) bool {
	if l.Stride != other.Stride || effectiveStepRate(l.StepRate) != effectiveStepRate(other.StepRate) {
		return false
	}
	if len(l.Attributes) != len(other.Attributes) {
		return false
	}
	for i, a := range l.Attributes {
		b := other.Attributes[i]
		if a.Location != b.Location || a.Format != b.Format || a.Offset != b.Offset {
			return false
		}
	}
	return true
}

func effectiveStepRate(r uint32) uint32 {
	if r == 0 {
		return 1
	}
	return r
}

func cloneVertexBufferLayout(vb gpu.VertexBufferLayout) gpu.VertexBufferLayout {
	vb.Attributes = slices.Clone(vb.Attributes)
	return vb
}

func vertexBufferLayoutEqual(a, b gpu.VertexBufferLayout) bool {
	if a.Stride != b.Stride || a.StepMode != b.StepMode || len(a.Attributes) != len(b.Attributes) {
		return false
	}
	if a.StepMode == gpu.StepInstance && effectiveStepRate(a.StepRate) != effectiveStepRate(b.StepRate) {
		return false
	}
	for i, aa := range a.Attributes {
		ba := b.Attributes[i]
		if aa.Location != ba.Location || aa.Format != ba.Format || aa.Offset != ba.Offset {
			return false
		}
	}
	return true
}

// CombineVertexLayouts validates meshLayout (slot 0, [gpu.StepVertex]) together
// with zero or more [InstanceStreamLayout] streams (slots 1..N,
// [gpu.StepInstance]) against conservative portable WebGPU limits and returns a
// fresh slice suitable for [gpu.PipelineDesc].VertexBuffers.
func CombineVertexLayouts(meshLayout gpu.VertexBufferLayout, instanceStreams ...InstanceStreamLayout) ([]gpu.VertexBufferLayout, error) {
	return CombineVertexLayoutsWithLimits(gpu.Limits{}, meshLayout, instanceStreams...)
}

// CombineVertexLayoutsWithLimits validates meshLayout and instanceStreams
// against limits (falling back to conservative WebGPU defaults for zero fields)
// and rejects invalid strides/offsets/formats, duplicate @location slots across
// slot 0 and all instance streams, and vertex buffer or attribute limit
// overflows.
func CombineVertexLayoutsWithLimits(limits gpu.Limits, meshLayout gpu.VertexBufferLayout, instanceStreams ...InstanceStreamLayout) ([]gpu.VertexBufferLayout, error) {
	maxBufs := limits.MaxVertexBuffers
	if maxBufs == 0 {
		maxBufs = DefaultMaxVertexBuffers
	}
	maxAttrs := limits.MaxVertexAttributes
	if maxAttrs == 0 {
		maxAttrs = DefaultMaxVertexAttributes
	}
	totalBufs := uint32(1 + len(instanceStreams))
	if totalBufs > maxBufs {
		return nil, fmt.Errorf("%w: %d vertex buffers (1 mesh + %d instance streams) exceed limit %d", ErrInvalidInstanceAttribute, totalBufs, len(instanceStreams), maxBufs)
	}

	if meshLayout.StepMode != gpu.StepVertex {
		return nil, fmt.Errorf("%w: mesh vertex layout at slot 0 must use StepVertex", ErrInvalidInstanceAttribute)
	}
	if meshLayout.StepRate > 1 {
		return nil, fmt.Errorf("%w: mesh vertex layout at slot 0 cannot set StepRate %d", ErrInvalidInstanceAttribute, meshLayout.StepRate)
	}
	if meshLayout.Stride == 0 {
		return nil, fmt.Errorf("%w: mesh vertex layout stride must be greater than zero", ErrInvalidInstanceAttribute)
	}
	if meshLayout.Stride%4 != 0 {
		return nil, fmt.Errorf("%w: mesh vertex layout stride %d must be a multiple of 4", ErrInvalidInstanceAttribute, meshLayout.Stride)
	}
	if meshLayout.Stride > DefaultMaxVertexBufferArrayStride {
		return nil, fmt.Errorf("%w: mesh vertex layout stride %d exceeds maximum %d", ErrInvalidInstanceAttribute, meshLayout.Stride, DefaultMaxVertexBufferArrayStride)
	}

	seenLoc := make(map[uint32]int, len(meshLayout.Attributes)+len(instanceStreams)*4)
	var totalAttrs uint32
	for i, a := range meshLayout.Attributes {
		if a.Location >= maxAttrs {
			return nil, fmt.Errorf("%w: mesh attribute %d @location(%d) exceeds MaxVertexAttributes %d (valid range [0, %d))", ErrInvalidInstanceAttribute, i, a.Location, maxAttrs, maxAttrs)
		}
		sz := VertexFormatByteSize(a.Format)
		if sz == 0 {
			return nil, fmt.Errorf("%w: mesh attribute %d (location %d) has unsupported vertex format %d", ErrInvalidInstanceAttribute, i, a.Location, a.Format)
		}
		align := VertexFormatAlignment(a.Format)
		if a.Offset%align != 0 {
			return nil, fmt.Errorf("%w: mesh attribute %d (location %d) offset %d is not %d-byte aligned", ErrInvalidInstanceAttribute, i, a.Location, a.Offset, align)
		}
		if a.Offset > meshLayout.Stride || sz > meshLayout.Stride-a.Offset {
			return nil, fmt.Errorf("%w: mesh attribute %d (location %d) offset %d + size %d exceeds stride %d", ErrInvalidInstanceAttribute, i, a.Location, a.Offset, sz, meshLayout.Stride)
		}
		if prevSlot, dup := seenLoc[a.Location]; dup {
			return nil, fmt.Errorf("%w: duplicate shader @location(%d) in vertex buffer slot %d", ErrInvalidInstanceAttribute, a.Location, prevSlot)
		}
		seenLoc[a.Location] = 0
		totalAttrs++
	}

	out := make([]gpu.VertexBufferLayout, 1+len(instanceStreams))
	out[0] = cloneVertexBufferLayout(meshLayout)

	for sIdx, stream := range instanceStreams {
		if err := stream.ValidateWithLimits(limits); err != nil {
			return nil, fmt.Errorf("%w: instance stream %d: %v", ErrInvalidInstanceAttribute, sIdx, err)
		}
		slot := sIdx + 1
		for _, a := range stream.Attributes {
			if prevSlot, dup := seenLoc[a.Location]; dup {
				return nil, fmt.Errorf("%w: duplicate shader @location(%d) collides between vertex buffer slot %d and slot %d", ErrInvalidInstanceAttribute, a.Location, prevSlot, slot)
			}
			seenLoc[a.Location] = slot
			totalAttrs++
		}
		out[slot] = stream.VertexBufferLayout()
	}

	if totalAttrs > maxAttrs {
		return nil, fmt.Errorf("%w: %d total vertex attributes exceed limit %d", ErrInvalidInstanceAttribute, totalAttrs, maxAttrs)
	}
	return out, nil
}

// InstancedAttributeBufferOptions configures [NewInstancedAttributeBufferWithOptions].
type InstancedAttributeBufferOptions struct {
	Label       string
	Capacity    int  // initial instance capacity; 0 defaults to 64
	MaxCapacity int  // optional upper cap in instances; 0 defaults to device MaxBufferSize / Stride
	Retained    bool // opt in to automatic restoration across device loss
}

type instancedAttrRetiredBuf struct {
	buf     *gpu.Buffer
	scope   *core.Scope
	trackID uint64
}

func (r *instancedAttrRetiredBuf) dispose() error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.buf != nil {
		err = r.buf.Close()
		r.buf = nil
	}
	disposeScope(r.scope)
	r.scope = nil
	return err
}

// InstancedAttributeBuffer owns a single [gpu.StepInstance] GPU vertex buffer
// described by an [InstanceStreamLayout]. It maintains a CPU mirror with
// dirty-range tracking so [InstancedAttributeBuffer.Upload] issues zero GPU
// writes when clean, partial [gpu.Device.WriteBuffer] updates when only a
// subset of instances changed, transactional buffer growth with deferred
// retirement on [InstancedAttributeBuffer.BeginFrame], and safe same-encoder
// multi-draw updates without clobbering earlier draws.
//
// Use it from the engine goroutine, like the [gpu.Device] it came from.
type InstancedAttributeBuffer struct {
	cx       *core.Scope
	dev      *gpu.Device
	layout   InstanceStreamLayout
	stride   int
	label    string
	retained bool

	buf      *gpu.Buffer
	bufScope *core.Scope
	trackID  uint64
	capacity int
	maxCap   int
	count    int

	data         []byte
	dirty        bool
	dirtyStart   int
	dirtyEnd     int
	uploadedOnce bool

	uploadCount      uint64
	lastUploadOffset uint64
	lastUploadSize   uint64

	boundInFrame bool
	frameStarted bool
	retired      []instancedAttrRetiredBuf
	closed       bool
}

// NewInstancedAttributeBuffer creates a growable per-instance vertex buffer for
// layout on dev, scoped to cx, with initial capacity for initialCap instances
// (0 defaults to 64).
func NewInstancedAttributeBuffer(cx *core.Scope, dev *gpu.Device, layout InstanceStreamLayout, initialCap int) (*InstancedAttributeBuffer, error) {
	return NewInstancedAttributeBufferWithOptions(cx, dev, layout, InstancedAttributeBufferOptions{
		Capacity: initialCap,
	})
}

// NewInstancedAttributeBufferWithOptions creates a growable per-instance vertex
// buffer for layout on dev, scoped to cx.
func NewInstancedAttributeBufferWithOptions(cx *core.Scope, dev *gpu.Device, layout InstanceStreamLayout, opts InstancedAttributeBufferOptions) (*InstancedAttributeBuffer, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidInstanceAttribute)
	}
	if err := layout.ValidateWithLimits(dev.Limits()); err != nil {
		return nil, err
	}
	if opts.Capacity < 0 {
		return nil, fmt.Errorf("%w: initial capacity %d must be non-negative", ErrInvalidInstanceAttribute, opts.Capacity)
	}
	if opts.MaxCapacity < 0 {
		return nil, fmt.Errorf("%w: max capacity %d must be non-negative", ErrInvalidInstanceAttribute, opts.MaxCapacity)
	}
	capWant := opts.Capacity
	if capWant == 0 {
		capWant = defaultInstancedAttrCapacity
		if opts.MaxCapacity > 0 && capWant > opts.MaxCapacity {
			capWant = opts.MaxCapacity
		}
	}
	if opts.MaxCapacity > 0 && capWant > opts.MaxCapacity {
		return nil, fmt.Errorf("%w: initial capacity %d exceeds MaxCapacity %d", ErrInvalidInstanceAttribute, capWant, opts.MaxCapacity)
	}
	byteSize, err := checkedInstanceByteSizeLimit(effectiveMaxBufferBytes(dev, opts.MaxCapacity, layout.Stride), capWant, layout.Stride)
	if err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "instanced attributes"
	}

	buf, bufScope, trackID, err := allocInstancedAttrBuffer(cx, dev, label, byteSize, opts.Retained)
	if err != nil {
		return nil, err
	}

	return &InstancedAttributeBuffer{
		cx:       cx,
		dev:      dev,
		layout:   layout.Clone(),
		stride:   int(layout.Stride),
		label:    label,
		retained: opts.Retained,
		buf:      buf,
		bufScope: bufScope,
		trackID:  trackID,
		capacity: capWant,
		maxCap:   opts.MaxCapacity,
		data:     make([]byte, 0, int(byteSize)),
	}, nil
}

func effectiveMaxBufferBytes(dev *gpu.Device, maxCap int, stride uint64) uint64 {
	var maxBuf uint64
	if dev != nil {
		maxBuf = dev.Limits().MaxBufferSize
	}
	if maxCap > 0 && stride > 0 {
		capU := uint64(maxCap)
		if capU <= math.MaxUint64/stride {
			capBytes := capU * stride
			if maxBuf == 0 || capBytes < maxBuf {
				maxBuf = capBytes
			}
		}
	}
	return maxBuf
}

func checkedInstanceByteSizeLimit(maxBuf uint64, capacity int, stride uint64) (uint64, error) {
	if capacity <= 0 || stride == 0 {
		return 0, fmt.Errorf("%w: capacity %d and stride %d must be positive", ErrInvalidInstanceAttribute, capacity, stride)
	}
	capU := uint64(capacity)
	if capU > math.MaxUint64/stride {
		return 0, fmt.Errorf("%w: buffer byte size overflows uint64", ErrInvalidInstanceAttribute)
	}
	byteSize := capU * stride
	if byteSize > uint64(math.MaxInt) {
		return 0, fmt.Errorf("%w: buffer byte size %d exceeds addressable memory", ErrInvalidInstanceAttribute, byteSize)
	}
	if maxBuf > 0 && byteSize > maxBuf {
		return 0, fmt.Errorf("%w: buffer byte size %d exceeds max buffer size %d", ErrInvalidInstanceAttribute, byteSize, maxBuf)
	}
	return byteSize, nil
}

func allocInstancedAttrBuffer(parent *core.Scope, dev *gpu.Device, label string, byteSize uint64, retained bool) (*gpu.Buffer, *core.Scope, uint64, error) {
	bufScope := ownedChildScope(parent)
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(bufScope, func() {
		buf, err = dev.CreateBuffer(bufScope, gpu.BufferDesc{
			Label:    label,
			Size:     byteSize,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: retained,
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(bufScope, GPUResource{
			Label: label,
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: "instanced_attr",
		})
	})
	if err != nil {
		disposeScope(bufScope)
		return nil, nil, 0, err
	}
	return buf, bufScope, trackID, nil
}

func (b *InstancedAttributeBuffer) checkOpen() error {
	if b == nil || b.closed {
		return fmt.Errorf("%w: instanced attribute buffer is nil or closed", ErrInvalidInstanceAttribute)
	}
	if b.cx != nil && b.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidInstanceAttribute)
	}
	if b.buf == nil || !b.buf.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instanced attribute buffer is not valid"}
	}
	return nil
}

func (b *InstancedAttributeBuffer) markDirtyRange(start, end int) {
	if end <= start {
		return
	}
	if !b.dirty {
		b.dirty = true
		b.dirtyStart = start
		b.dirtyEnd = end
		return
	}
	if start < b.dirtyStart {
		b.dirtyStart = start
	}
	if end > b.dirtyEnd {
		b.dirtyEnd = end
	}
}

func (b *InstancedAttributeBuffer) findAttr(location uint32) (InstanceAttributeDesc, bool) {
	for _, a := range b.layout.Attributes {
		if a.Location == location {
			return a, true
		}
	}
	return InstanceAttributeDesc{}, false
}

func (b *InstancedAttributeBuffer) checkIndex(index int) error {
	if index < 0 || index >= b.count {
		return fmt.Errorf("%w: instance index %d out of range [0, %d)", ErrInvalidInstanceAttribute, index, b.count)
	}
	return nil
}

// SetData replaces the buffer's CPU contents with data. len(data) must be a
// multiple of the layout stride. Backing storage is reused when capacity
// suffices.
func (b *InstancedAttributeBuffer) SetData(data []byte) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if len(data)%b.stride != 0 {
		return fmt.Errorf("%w: byte length %d is not a multiple of stride %d", ErrInvalidInstanceAttribute, len(data), b.stride)
	}
	n := len(data) / b.stride
	if n > 0 {
		if _, err := checkedInstanceByteSizeLimit(effectiveMaxBufferBytes(b.dev, b.maxCap, b.layout.Stride), n, b.layout.Stride); err != nil {
			return err
		}
	}
	if b.uploadedOnce && len(data) == len(b.data) && bytes.Equal(b.data, data) {
		return nil
	}
	if cap(b.data) < len(data) {
		b.data = make([]byte, len(data))
	} else {
		b.data = b.data[:len(data)]
	}
	copy(b.data, data)
	b.count = n
	if len(data) == 0 {
		b.dirty = false
		b.dirtyStart = 0
		b.dirtyEnd = 0
		return nil
	}
	b.dirty = true
	b.dirtyStart = 0
	b.dirtyEnd = len(data)
	return nil
}

// SetCount resizes the logical instance count to n. Newly added records are
// zero-initialized and marked dirty; shrinking clamps any pending dirty range.
func (b *InstancedAttributeBuffer) SetCount(n int) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if n < 0 {
		return fmt.Errorf("%w: instance count %d must be non-negative", ErrInvalidInstanceAttribute, n)
	}
	if n == b.count {
		return nil
	}
	if n > 0 {
		if _, err := checkedInstanceByteSizeLimit(effectiveMaxBufferBytes(b.dev, b.maxCap, b.layout.Stride), n, b.layout.Stride); err != nil {
			return err
		}
	}
	oldLen := len(b.data)
	newLen := n * b.stride
	if newLen > oldLen {
		if cap(b.data) < newLen {
			next := make([]byte, newLen)
			copy(next, b.data)
			b.data = next
		} else {
			b.data = b.data[:newLen]
			clear(b.data[oldLen:newLen])
		}
		b.markDirtyRange(oldLen, newLen)
	} else {
		b.data = b.data[:newLen]
		if b.dirty {
			if b.dirtyStart >= newLen {
				b.dirty = false
				b.dirtyStart = 0
				b.dirtyEnd = 0
			} else if b.dirtyEnd > newLen {
				b.dirtyEnd = newLen
			}
		}
	}
	b.count = n
	return nil
}

// UpdateRange overwrites a contiguous range of existing instances starting at
// startInstance and expands the dirty upload window to cover only the modified
// bytes.
func (b *InstancedAttributeBuffer) UpdateRange(startInstance int, data []byte) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if startInstance < 0 {
		return fmt.Errorf("%w: start instance %d must be non-negative", ErrInvalidInstanceAttribute, startInstance)
	}
	if len(data)%b.stride != 0 {
		return fmt.Errorf("%w: range byte length %d is not a multiple of stride %d", ErrInvalidInstanceAttribute, len(data), b.stride)
	}
	n := len(data) / b.stride
	if n == 0 {
		if startInstance > b.count {
			return fmt.Errorf("%w: start instance %d exceeds count %d", ErrInvalidInstanceAttribute, startInstance, b.count)
		}
		return nil
	}
	if startInstance > b.count || n > b.count-startInstance {
		return fmt.Errorf("%w: range [%d, %d) exceeds instance count %d", ErrInvalidInstanceAttribute, startInstance, uint64(startInstance)+uint64(n), b.count)
	}
	byteStart := startInstance * b.stride
	byteEnd := byteStart + len(data)
	if b.uploadedOnce && bytes.Equal(b.data[byteStart:byteEnd], data) {
		return nil
	}
	copy(b.data[byteStart:byteEnd], data)
	b.markDirtyRange(byteStart, byteEnd)
	return nil
}

// SetElement overwrites the single instance record at index (len(data) must
// equal the layout stride) and marks only that instance's byte range dirty.
func (b *InstancedAttributeBuffer) SetElement(index int, data []byte) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	if len(data) != b.stride {
		return fmt.Errorf("%w: element byte length %d does not match stride %d", ErrInvalidInstanceAttribute, len(data), b.stride)
	}
	byteStart := index * b.stride
	byteEnd := byteStart + b.stride
	if b.uploadedOnce && bytes.Equal(b.data[byteStart:byteEnd], data) {
		return nil
	}
	copy(b.data[byteStart:byteEnd], data)
	b.markDirtyRange(byteStart, byteEnd)
	return nil
}

func (b *InstancedAttributeBuffer) putUint32At(byteOff int, v uint32) {
	if !b.uploadedOnce || binary.LittleEndian.Uint32(b.data[byteOff:]) != v {
		binary.LittleEndian.PutUint32(b.data[byteOff:], v)
		b.markDirtyRange(byteOff, byteOff+4)
	}
}

func (b *InstancedAttributeBuffer) lookupAttrForWrite(location uint32, want gpu.VertexFormat) (int, error) {
	a, ok := b.findAttr(location)
	if !ok {
		return 0, fmt.Errorf("%w: no attribute declared at @location(%d)", ErrInvalidInstanceAttribute, location)
	}
	if a.Format != want {
		return 0, fmt.Errorf("%w: attribute at @location(%d) has format %d, want %d", ErrInvalidInstanceAttribute, location, a.Format, want)
	}
	return int(a.Offset), nil
}

// SetFloat32 writes one [gpu.VertexFloat32] attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetFloat32(index int, location uint32, v float32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32)
	if err != nil {
		return err
	}
	b.putUint32At(index*b.stride+attrOff, math.Float32bits(v))
	return nil
}

// SetVec2 writes one [gpu.VertexFloat32x2] attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetVec2(index int, location uint32, v math3d.Vec2) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32x2)
	if err != nil {
		return err
	}
	off := index*b.stride + attrOff
	b.putUint32At(off, math.Float32bits(v.X))
	b.putUint32At(off+4, math.Float32bits(v.Y))
	return nil
}

// SetVec3 writes one [gpu.VertexFloat32x3] attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetVec3(index int, location uint32, v math3d.Vec3) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32x3)
	if err != nil {
		return err
	}
	off := index*b.stride + attrOff
	b.putUint32At(off, math.Float32bits(v.X))
	b.putUint32At(off+4, math.Float32bits(v.Y))
	b.putUint32At(off+8, math.Float32bits(v.Z))
	return nil
}

// SetVec4 writes one [gpu.VertexFloat32x4] attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetVec4(index int, location uint32, v math3d.Vec4) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32x4)
	if err != nil {
		return err
	}
	off := index*b.stride + attrOff
	b.putUint32At(off, math.Float32bits(v.X))
	b.putUint32At(off+4, math.Float32bits(v.Y))
	b.putUint32At(off+8, math.Float32bits(v.Z))
	b.putUint32At(off+12, math.Float32bits(v.W))
	return nil
}

// SetUint32 writes one [gpu.VertexUint32] attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetUint32(index int, location uint32, v uint32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexUint32)
	if err != nil {
		return err
	}
	b.putUint32At(index*b.stride+attrOff, v)
	return nil
}

// SetSint32 writes one [gpu.VertexSint32] attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetSint32(index int, location uint32, v int32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexSint32)
	if err != nil {
		return err
	}
	b.putUint32At(index*b.stride+attrOff, uint32(v))
	return nil
}

// SetColor writes one [core.Color] into a [gpu.VertexUnorm8x4] (RGBA8 bytes) or
// [gpu.VertexFloat32x4] (normalized float4) attribute at location for instance index.
func (b *InstancedAttributeBuffer) SetColor(index int, location uint32, c core.Color) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	a, ok := b.findAttr(location)
	if !ok {
		return fmt.Errorf("%w: no attribute declared at @location(%d)", ErrInvalidInstanceAttribute, location)
	}
	off := index*b.stride + int(a.Offset)
	switch a.Format {
	case gpu.VertexUnorm8x4:
		var u uint32
		if c != core.Transparent {
			u = uint32(c)
		}
		packed := [4]byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)}
		if !b.uploadedOnce || b.data[off] != packed[0] || b.data[off+1] != packed[1] || b.data[off+2] != packed[2] || b.data[off+3] != packed[3] {
			copy(b.data[off:off+4], packed[:])
			b.markDirtyRange(off, off+4)
		}
		return nil
	case gpu.VertexFloat32x4:
		v := colorToVec4(c)
		b.putUint32At(off, math.Float32bits(v.X))
		b.putUint32At(off+4, math.Float32bits(v.Y))
		b.putUint32At(off+8, math.Float32bits(v.Z))
		b.putUint32At(off+12, math.Float32bits(v.W))
		return nil
	default:
		return fmt.Errorf("%w: attribute at @location(%d) has format %d, want VertexUnorm8x4 or VertexFloat32x4", ErrInvalidInstanceAttribute, location, a.Format)
	}
}

func (b *InstancedAttributeBuffer) lookupMat4Offsets(startLocation uint32) ([4]int, error) {
	var offs [4]int
	for col := range uint32(4) {
		off, err := b.lookupAttrForWrite(startLocation+col, gpu.VertexFloat32x4)
		if err != nil {
			return [4]int{}, err
		}
		offs[col] = off
	}
	return offs, nil
}

// SetMat4 writes a column-major [math3d.Mat4] across four consecutive
// [gpu.VertexFloat32x4] attributes at startLocation..startLocation+3 for
// instance index.
func (b *InstancedAttributeBuffer) SetMat4(index int, startLocation uint32, m math3d.Mat4) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.checkIndex(index); err != nil {
		return err
	}
	offs, err := b.lookupMat4Offsets(startLocation)
	if err != nil {
		return err
	}
	base := index * b.stride
	for col := range 4 {
		off := base + offs[col]
		b.putUint32At(off, math.Float32bits(m[col*4+0]))
		b.putUint32At(off+4, math.Float32bits(m[col*4+1]))
		b.putUint32At(off+8, math.Float32bits(m[col*4+2]))
		b.putUint32At(off+12, math.Float32bits(m[col*4+3]))
	}
	return nil
}

func (b *InstancedAttributeBuffer) prepareSliceWrite(n, attrCount int) error {
	if len(b.layout.Attributes) == attrCount {
		return b.SetCount(n)
	}
	if b.count == 0 {
		return b.SetCount(n)
	}
	if n != b.count {
		return fmt.Errorf("%w: slice length %d does not match buffer instance count %d", ErrInvalidInstanceAttribute, n, b.count)
	}
	return nil
}

// SetFloat32Slice writes values into the [gpu.VertexFloat32] attribute at location.
func (b *InstancedAttributeBuffer) SetFloat32Slice(location uint32, values []float32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	for i, v := range values {
		b.putUint32At(i*b.stride+attrOff, math.Float32bits(v))
	}
	return nil
}

// SetVec2Slice writes values into the [gpu.VertexFloat32x2] attribute at location.
func (b *InstancedAttributeBuffer) SetVec2Slice(location uint32, values []math3d.Vec2) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32x2)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	for i, v := range values {
		off := i*b.stride + attrOff
		b.putUint32At(off, math.Float32bits(v.X))
		b.putUint32At(off+4, math.Float32bits(v.Y))
	}
	return nil
}

// SetVec3Slice writes values into the [gpu.VertexFloat32x3] attribute at location.
func (b *InstancedAttributeBuffer) SetVec3Slice(location uint32, values []math3d.Vec3) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32x3)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	for i, v := range values {
		off := i*b.stride + attrOff
		b.putUint32At(off, math.Float32bits(v.X))
		b.putUint32At(off+4, math.Float32bits(v.Y))
		b.putUint32At(off+8, math.Float32bits(v.Z))
	}
	return nil
}

// SetVec4Slice writes values into the [gpu.VertexFloat32x4] attribute at location.
func (b *InstancedAttributeBuffer) SetVec4Slice(location uint32, values []math3d.Vec4) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexFloat32x4)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	for i, v := range values {
		off := i*b.stride + attrOff
		b.putUint32At(off, math.Float32bits(v.X))
		b.putUint32At(off+4, math.Float32bits(v.Y))
		b.putUint32At(off+8, math.Float32bits(v.Z))
		b.putUint32At(off+12, math.Float32bits(v.W))
	}
	return nil
}

// SetUint32Slice writes values into the [gpu.VertexUint32] attribute at location.
func (b *InstancedAttributeBuffer) SetUint32Slice(location uint32, values []uint32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexUint32)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	for i, v := range values {
		b.putUint32At(i*b.stride+attrOff, v)
	}
	return nil
}

// SetSint32Slice writes values into the [gpu.VertexSint32] attribute at location.
func (b *InstancedAttributeBuffer) SetSint32Slice(location uint32, values []int32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	attrOff, err := b.lookupAttrForWrite(location, gpu.VertexSint32)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	for i, v := range values {
		b.putUint32At(i*b.stride+attrOff, uint32(v))
	}
	return nil
}

// SetColorSlice writes values into a [gpu.VertexUnorm8x4] or
// [gpu.VertexFloat32x4] attribute at location.
func (b *InstancedAttributeBuffer) SetColorSlice(location uint32, values []core.Color) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	a, ok := b.findAttr(location)
	if !ok {
		return fmt.Errorf("%w: no attribute declared at @location(%d)", ErrInvalidInstanceAttribute, location)
	}
	if a.Format != gpu.VertexUnorm8x4 && a.Format != gpu.VertexFloat32x4 {
		return fmt.Errorf("%w: attribute at @location(%d) has format %d, want VertexUnorm8x4 or VertexFloat32x4", ErrInvalidInstanceAttribute, location, a.Format)
	}
	if err := b.prepareSliceWrite(len(values), 1); err != nil {
		return err
	}
	attrOff := int(a.Offset)
	if a.Format == gpu.VertexUnorm8x4 {
		for i, c := range values {
			var u uint32
			if c != core.Transparent {
				u = uint32(c)
			}
			packed := [4]byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)}
			off := i*b.stride + attrOff
			if !b.uploadedOnce || b.data[off] != packed[0] || b.data[off+1] != packed[1] || b.data[off+2] != packed[2] || b.data[off+3] != packed[3] {
				copy(b.data[off:off+4], packed[:])
				b.markDirtyRange(off, off+4)
			}
		}
		return nil
	}
	for i, c := range values {
		v := colorToVec4(c)
		off := i*b.stride + attrOff
		b.putUint32At(off, math.Float32bits(v.X))
		b.putUint32At(off+4, math.Float32bits(v.Y))
		b.putUint32At(off+8, math.Float32bits(v.Z))
		b.putUint32At(off+12, math.Float32bits(v.W))
	}
	return nil
}

// SetMat4Slice writes column-major matrices into four consecutive
// [gpu.VertexFloat32x4] attributes starting at startLocation.
func (b *InstancedAttributeBuffer) SetMat4Slice(startLocation uint32, values []math3d.Mat4) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	offs, err := b.lookupMat4Offsets(startLocation)
	if err != nil {
		return err
	}
	if err := b.prepareSliceWrite(len(values), 4); err != nil {
		return err
	}
	for i, m := range values {
		base := i * b.stride
		for col := range 4 {
			off := base + offs[col]
			b.putUint32At(off, math.Float32bits(m[col*4+0]))
			b.putUint32At(off+4, math.Float32bits(m[col*4+1]))
			b.putUint32At(off+8, math.Float32bits(m[col*4+2]))
			b.putUint32At(off+12, math.Float32bits(m[col*4+3]))
		}
	}
	return nil
}

// BeginFrame marks the start of a new frame/encoder, resets per-frame bind
// tracking, and releases any GPU buffers retired during earlier frames.
// Callers performing more than 8 same-encoder re-uploads must call BeginFrame
// at the start of each frame so retired buffers are never evicted before
// submission.
func (b *InstancedAttributeBuffer) BeginFrame() {
	if b == nil || b.closed {
		return
	}
	b.boundInFrame = false
	b.frameStarted = true
	_ = b.flushRetired()
}

func (b *InstancedAttributeBuffer) retireActiveLocked() {
	if b.buf == nil {
		return
	}
	b.retired = append(b.retired, instancedAttrRetiredBuf{
		buf:     b.buf,
		scope:   b.bufScope,
		trackID: b.trackID,
	})
	if !b.frameStarted && len(b.retired) > instancedAttrUnframedRetiredCap {
		drop := len(b.retired) - instancedAttrUnframedRetiredCap
		for i := range drop {
			_ = b.retired[i].dispose()
		}
		copy(b.retired, b.retired[drop:])
		for i := len(b.retired) - drop; i < len(b.retired); i++ {
			b.retired[i] = instancedAttrRetiredBuf{}
		}
		b.retired = b.retired[:instancedAttrUnframedRetiredCap]
	}
}

func (b *InstancedAttributeBuffer) flushRetired() error {
	var err error
	for i := range b.retired {
		err = errors.Join(err, b.retired[i].dispose())
		b.retired[i] = instancedAttrRetiredBuf{}
	}
	b.retired = b.retired[:0]
	return err
}

func (b *InstancedAttributeBuffer) reconcileDevice(dev *gpu.Device) error {
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if dev == b.dev {
		return nil
	}
	if b.retained && b.dev != nil && b.dev.IsLost() && b.buf != nil && b.buf.Valid() {
		b.dev = dev
		return nil
	}
	return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: device does not match instanced attribute buffer device"}
}

// Upload synchronizes pending CPU changes to the GPU buffer. When no bytes are
// dirty it performs zero GPU writes and zero allocations. When only a sub-range
// changed (and the buffer has not already been bound in the current encoder),
// it uploads only the dirty byte slice via [gpu.Device.WriteBuffer]. If the
// buffer must grow or was already bound in the current frame, it allocates a
// replacement buffer transactionally and defers closing the old buffer until
// [InstancedAttributeBuffer.BeginFrame] or [InstancedAttributeBuffer.Close].
func (b *InstancedAttributeBuffer) Upload(dev *gpu.Device) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if err := b.reconcileDevice(dev); err != nil {
		return err
	}
	if !b.dirty {
		return nil
	}
	if b.count == 0 || len(b.data) == 0 {
		b.dirty = false
		b.dirtyStart = 0
		b.dirtyEnd = 0
		return nil
	}

	needGrowth := b.count > b.capacity
	needReplace := needGrowth || b.boundInFrame
	if needReplace {
		newCap := b.capacity
		maxBuf := effectiveMaxBufferBytes(dev, b.maxCap, b.layout.Stride)
		if needGrowth {
			newCap = b.count
			if b.capacity <= math.MaxInt/2 && b.capacity*2 > newCap {
				newCap = b.capacity * 2
			}
			if maxBuf > 0 {
				maxCap := maxBuf / b.layout.Stride
				if uint64(newCap) > maxCap {
					if uint64(b.count) <= maxCap && maxCap <= uint64(math.MaxInt) {
						newCap = int(maxCap)
					} else {
						newCap = b.count
					}
				}
			}
		}
		byteSize, err := checkedInstanceByteSizeLimit(maxBuf, newCap, b.layout.Stride)
		if err != nil {
			return err
		}
		// Transactional allocation: create the new buffer before retiring the old one.
		nextBuf, nextScope, nextTrackID, err := allocInstancedAttrBuffer(b.cx, dev, b.label, byteSize, b.retained)
		if err != nil {
			return err
		}
		b.retireActiveLocked()
		b.buf = nextBuf
		b.bufScope = nextScope
		b.trackID = nextTrackID
		b.capacity = newCap
		b.boundInFrame = false

		dev.WriteBuffer(b.buf, 0, b.data)
		b.uploadCount++
		b.lastUploadOffset = 0
		b.lastUploadSize = uint64(len(b.data))
		b.uploadedOnce = true
		b.dirty = false
		b.dirtyStart = 0
		b.dirtyEnd = 0
		return nil
	}

	start := b.dirtyStart &^ 3
	end := (b.dirtyEnd + 3) &^ 3
	if start < 0 {
		start = 0
	}
	if end > len(b.data) {
		end = len(b.data)
	}
	if end > start {
		dev.WriteBuffer(b.buf, uint64(start), b.data[start:end])
		b.uploadCount++
		b.lastUploadOffset = uint64(start)
		b.lastUploadSize = uint64(end - start)
		b.uploadedOnce = true
	}
	b.dirty = false
	b.dirtyStart = 0
	b.dirtyEnd = 0
	return nil
}

// Bind binds the active GPU vertex buffer to slot on pass and marks the buffer
// as bound in the current frame so subsequent same-encoder uploads never
// overwrite in-flight draw data.
func (b *InstancedAttributeBuffer) Bind(pass *gpu.RenderPass, slot uint32) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if err := b.checkOpen(); err != nil {
		return err
	}
	maxBufs := b.dev.Limits().MaxVertexBuffers
	if maxBufs == 0 {
		maxBufs = DefaultMaxVertexBuffers
	}
	if slot >= maxBufs {
		return fmt.Errorf("%w: vertex buffer slot %d exceeds device MaxVertexBuffers %d", ErrInvalidInstanceAttribute, slot, maxBufs)
	}
	pass.SetVertexBuffer(slot, b.buf, 0)
	b.boundInFrame = true
	return nil
}

// Close releases the active and any retired GPU buffers and untracks all
// entries from [Resources]. It is safe to call on a nil receiver or more than once.
func (b *InstancedAttributeBuffer) Close() error {
	if b == nil || b.closed {
		return nil
	}
	b.closed = true
	b.count = 0
	b.dirty = false
	b.dirtyStart = 0
	b.dirtyEnd = 0
	b.boundInFrame = false

	untrackGPUResource(b.trackID)
	b.trackID = 0
	var err error
	if b.buf != nil {
		err = errors.Join(err, b.buf.Close())
		b.buf = nil
	}
	disposeScope(b.bufScope)
	b.bufScope = nil
	err = errors.Join(err, b.flushRetired())
	return err
}

// Valid reports whether b holds a live, open GPU buffer on a live device and scope.
func (b *InstancedAttributeBuffer) Valid() bool {
	if b == nil || b.closed || b.buf == nil {
		return false
	}
	if b.cx != nil && b.cx.Disposed() {
		return false
	}
	return b.buf.Valid()
}

// Count returns the logical number of instances currently stored in b.
func (b *InstancedAttributeBuffer) Count() uint32 {
	if b == nil || b.closed {
		return 0
	}
	return uint32(b.count)
}

// Capacity returns the number of instances the active GPU buffer holds without growing.
func (b *InstancedAttributeBuffer) Capacity() int {
	if b == nil || b.closed {
		return 0
	}
	return b.capacity
}

// Layout returns a cloned copy of b's [InstanceStreamLayout].
func (b *InstancedAttributeBuffer) Layout() InstanceStreamLayout {
	if b == nil {
		return InstanceStreamLayout{}
	}
	return b.layout.Clone()
}

// Buffer returns the active underlying GPU vertex buffer, or nil if closed.
// Prefer [InstancedAttributeBuffer.Bind] when drawing so same-encoder update
// protection stays active.
func (b *InstancedAttributeBuffer) Buffer() *gpu.Buffer {
	if b == nil || b.closed {
		return nil
	}
	return b.buf
}

// ByteSize returns total GPU memory currently owned by b (active buffer plus
// any buffers awaiting deferred retirement in [InstancedAttributeBuffer.BeginFrame]).
func (b *InstancedAttributeBuffer) ByteSize() uint64 {
	if b == nil || b.closed {
		return 0
	}
	var total uint64
	if b.buf != nil {
		total += b.buf.Size()
	}
	for _, r := range b.retired {
		if r.buf != nil {
			total += r.buf.Size()
		}
	}
	return total
}

// UploadCount returns how many GPU buffer uploads [InstancedAttributeBuffer.Upload]
// has issued over b's lifetime.
func (b *InstancedAttributeBuffer) UploadCount() uint64 {
	if b == nil {
		return 0
	}
	return b.uploadCount
}

// LastUploadRange returns the byte offset and byte length of the most recent
// GPU write performed by [InstancedAttributeBuffer.Upload].
func (b *InstancedAttributeBuffer) LastUploadRange() (offset, size uint64) {
	if b == nil {
		return 0, 0
	}
	return b.lastUploadOffset, b.lastUploadSize
}

// Dirty reports whether CPU mutations are waiting for [InstancedAttributeBuffer.Upload].
func (b *InstancedAttributeBuffer) Dirty() bool {
	if b == nil || b.closed {
		return false
	}
	return b.dirty
}

// DirtyRange returns the pending dirty byte range [startBytes, endBytes), or
// (0, 0) when clean.
func (b *InstancedAttributeBuffer) DirtyRange() (startBytes, endBytes int) {
	if b == nil || b.closed || !b.dirty {
		return 0, 0
	}
	return b.dirtyStart, b.dirtyEnd
}

// Data returns a copy of the current CPU-side instance bytes, or nil if empty.
func (b *InstancedAttributeBuffer) Data() []byte {
	if b == nil || b.closed || len(b.data) == 0 {
		return nil
	}
	return slices.Clone(b.data)
}

// NamedInstanceStream pairs an optional name with an [InstancedAttributeBuffer]
// for [NewNamedInstancedBufferGeometry] and [NewNamedColoredInstancedBufferGeometry].
type NamedInstanceStream struct {
	Name   string
	Buffer *InstancedAttributeBuffer
}

type instancedMeshKind uint8

const (
	instancedMeshStandard instancedMeshKind = iota
	instancedMeshColored
	instancedMeshCustom
)

// InstancedBufferGeometry pairs a per-vertex mesh ([GPUMesh] or
// [GPUColoredMesh], bound at slot 0) with one or more independent
// [InstancedAttributeBuffer] streams bound at slots 1..N.
//
// InstancedBufferGeometry does not own the mesh or attribute buffers; callers
// continue to manage their lifecycles (and may share streams such as static
// transforms across multiple geometries or materials).
type InstancedBufferGeometry struct {
	mesh        *GPUMesh
	coloredMesh *GPUColoredMesh
	meshKind    instancedMeshKind
	meshLayout  gpu.VertexBufferLayout

	streams         []*InstancedAttributeBuffer
	names           []string
	combinedLayouts []gpu.VertexBufferLayout

	drawCount   uint32
	strictCount bool
}

// NewInstancedBufferGeometry pairs mesh (slot 0, [MeshVertexLayout]) with one
// or more [InstancedAttributeBuffer] streams (slots 1..N). It validates that
// mesh and all streams are valid, no shader @location collides across slot 0
// and all streams, and combined vertex buffer and attribute counts fit within
// device limits.
func NewInstancedBufferGeometry(mesh *GPUMesh, streams ...*InstancedAttributeBuffer) (*InstancedBufferGeometry, error) {
	named := make([]NamedInstanceStream, len(streams))
	for i, s := range streams {
		named[i] = NamedInstanceStream{Buffer: s}
	}
	return NewNamedInstancedBufferGeometry(mesh, named...)
}

// NewNamedInstancedBufferGeometry pairs mesh (slot 0, [MeshVertexLayout]) with
// one or more optionally named [InstancedAttributeBuffer] streams (slots 1..N).
func NewNamedInstancedBufferGeometry(mesh *GPUMesh, streams ...NamedInstanceStream) (*InstancedBufferGeometry, error) {
	if mesh == nil || !mesh.Valid() {
		return nil, fmt.Errorf("%w: instanced geometry requires a valid GPUMesh", ErrInvalidInstanceAttribute)
	}
	return newInstancedBufferGeometry(mesh, nil, instancedMeshStandard, MeshVertexLayout(), streams)
}

// NewColoredInstancedBufferGeometry pairs mesh (slot 0, [ColoredVertexLayout])
// with one or more [InstancedAttributeBuffer] streams (slots 1..N).
func NewColoredInstancedBufferGeometry(mesh *GPUColoredMesh, streams ...*InstancedAttributeBuffer) (*InstancedBufferGeometry, error) {
	named := make([]NamedInstanceStream, len(streams))
	for i, s := range streams {
		named[i] = NamedInstanceStream{Buffer: s}
	}
	return NewNamedColoredInstancedBufferGeometry(mesh, named...)
}

// NewNamedColoredInstancedBufferGeometry pairs mesh (slot 0,
// [ColoredVertexLayout]) with one or more optionally named
// [InstancedAttributeBuffer] streams (slots 1..N).
func NewNamedColoredInstancedBufferGeometry(mesh *GPUColoredMesh, streams ...NamedInstanceStream) (*InstancedBufferGeometry, error) {
	if mesh == nil || !mesh.Valid() {
		return nil, fmt.Errorf("%w: instanced geometry requires a valid GPUColoredMesh", ErrInvalidInstanceAttribute)
	}
	return newInstancedBufferGeometry(nil, mesh, instancedMeshColored, ColoredVertexLayout(), streams)
}

func newInstancedBufferGeometry(mesh *GPUMesh, colored *GPUColoredMesh, kind instancedMeshKind, meshLayout gpu.VertexBufferLayout, named []NamedInstanceStream) (*InstancedBufferGeometry, error) {
	if len(named) == 0 {
		return nil, fmt.Errorf("%w: instanced geometry requires at least one instance attribute stream", ErrInvalidInstanceAttribute)
	}
	bufs := make([]*InstancedAttributeBuffer, len(named))
	names := make([]string, len(named))
	streamLayouts := make([]InstanceStreamLayout, len(named))
	var (
		limits    gpu.Limits
		streamDev *gpu.Device
	)
	seenNames := make(map[string]struct{}, len(named))
	for i, ns := range named {
		if ns.Buffer == nil || !ns.Buffer.Valid() {
			return nil, fmt.Errorf("%w: instance stream %d is nil or invalid", ErrInvalidInstanceAttribute, i)
		}
		if streamDev == nil {
			streamDev = ns.Buffer.dev
		} else if ns.Buffer.dev != streamDev {
			return nil, fmt.Errorf("%w: instance stream %d belongs to a different GPU device than stream 0", ErrInvalidInstanceAttribute, i)
		}
		if ns.Name != "" {
			if _, dup := seenNames[ns.Name]; dup {
				return nil, fmt.Errorf("%w: duplicate instance stream name %q", ErrInvalidInstanceAttribute, ns.Name)
			}
			seenNames[ns.Name] = struct{}{}
		}
		if limits.MaxVertexBuffers == 0 && ns.Buffer.dev != nil {
			limits = ns.Buffer.dev.Limits()
		}
		bufs[i] = ns.Buffer
		names[i] = ns.Name
		streamLayouts[i] = ns.Buffer.layout
	}

	combined, err := CombineVertexLayoutsWithLimits(limits, meshLayout, streamLayouts...)
	if err != nil {
		return nil, err
	}

	return &InstancedBufferGeometry{
		mesh:            mesh,
		coloredMesh:     colored,
		meshKind:        kind,
		meshLayout:      cloneVertexBufferLayout(meshLayout),
		streams:         bufs,
		names:           names,
		combinedLayouts: combined,
	}, nil
}

// Valid reports whether the geometry's mesh and every bound instance stream are
// live and valid.
func (g *InstancedBufferGeometry) Valid() bool {
	if g == nil || len(g.streams) == 0 {
		return false
	}
	switch g.meshKind {
	case instancedMeshStandard:
		if g.mesh == nil || !g.mesh.Valid() {
			return false
		}
	case instancedMeshColored:
		if g.coloredMesh == nil || !g.coloredMesh.Valid() {
			return false
		}
	default:
		return false
	}
	for _, s := range g.streams {
		if s == nil || !s.Valid() {
			return false
		}
	}
	return true
}

// Mesh returns the standard [GPUMesh], or nil if g was created with a [GPUColoredMesh].
func (g *InstancedBufferGeometry) Mesh() *GPUMesh {
	if g == nil {
		return nil
	}
	return g.mesh
}

// ColoredMesh returns the [GPUColoredMesh], or nil if g was created with a [GPUMesh].
func (g *InstancedBufferGeometry) ColoredMesh() *GPUColoredMesh {
	if g == nil {
		return nil
	}
	return g.coloredMesh
}

// MeshVertexLayout returns a copy of the slot 0 per-vertex layout.
func (g *InstancedBufferGeometry) MeshVertexLayout() gpu.VertexBufferLayout {
	if g == nil {
		return gpu.VertexBufferLayout{}
	}
	return cloneVertexBufferLayout(g.meshLayout)
}

// StreamCount returns the number of bound instance attribute streams.
func (g *InstancedBufferGeometry) StreamCount() int {
	if g == nil {
		return 0
	}
	return len(g.streams)
}

// Stream returns the instance attribute buffer at stream index i (bound at
// vertex buffer slot i+1), or nil if out of range.
func (g *InstancedBufferGeometry) Stream(i int) *InstancedAttributeBuffer {
	if g == nil || i < 0 || i >= len(g.streams) {
		return nil
	}
	return g.streams[i]
}

// StreamByName returns the named instance attribute stream, or nil if absent.
func (g *InstancedBufferGeometry) StreamByName(name string) *InstancedAttributeBuffer {
	if g == nil || name == "" {
		return nil
	}
	for i, n := range g.names {
		if n == name {
			return g.streams[i]
		}
	}
	return nil
}

// SetStreamName assigns or clears the lookup name for stream index i.
func (g *InstancedBufferGeometry) SetStreamName(index int, name string) error {
	if g == nil {
		return fmt.Errorf("%w: nil instanced geometry", ErrInvalidInstanceAttribute)
	}
	if index < 0 || index >= len(g.streams) {
		return fmt.Errorf("%w: stream index %d out of range [0, %d)", ErrInvalidInstanceAttribute, index, len(g.streams))
	}
	if name != "" {
		for i, existing := range g.names {
			if i != index && existing == name {
				return fmt.Errorf("%w: duplicate instance stream name %q", ErrInvalidInstanceAttribute, name)
			}
		}
	}
	g.names[index] = name
	return nil
}

// Streams returns a fresh slice of all bound instance attribute streams in slot order.
func (g *InstancedBufferGeometry) Streams() []*InstancedAttributeBuffer {
	if g == nil {
		return nil
	}
	return slices.Clone(g.streams)
}

// InstanceLayouts returns cloned [InstanceStreamLayout] descriptors for every
// bound stream, suitable for [CustomShaderDesc].InstanceLayouts.
func (g *InstancedBufferGeometry) InstanceLayouts() []InstanceStreamLayout {
	if g == nil || len(g.streams) == 0 {
		return nil
	}
	out := make([]InstanceStreamLayout, len(g.streams))
	for i, s := range g.streams {
		out[i] = s.layout.Clone()
	}
	return out
}

// VertexLayouts returns a fresh copy of the combined vertex buffer layouts
// (slot 0 mesh + slots 1..N instance streams) for [gpu.PipelineDesc].VertexBuffers.
func (g *InstancedBufferGeometry) VertexLayouts() []gpu.VertexBufferLayout {
	if g == nil || len(g.combinedLayouts) == 0 {
		return nil
	}
	out := make([]gpu.VertexBufferLayout, len(g.combinedLayouts))
	for i, vb := range g.combinedLayouts {
		out[i] = cloneVertexBufferLayout(vb)
	}
	return out
}

// SetDrawCount sets an explicit instance draw count. When zero (default),
// [InstancedBufferGeometry.Draw] requires all streams to report the same
// [InstancedAttributeBuffer.Count] and draws that count. When non-zero,
// Draw draws count instances (requiring count <= min(stream.Count()), and also
// requiring identical stream counts when [InstancedBufferGeometry.StrictCount]
// is enabled).
func (g *InstancedBufferGeometry) SetDrawCount(count uint32) {
	if g == nil {
		return
	}
	g.drawCount = count
}

// DrawCount returns the explicit draw count override (0 means derive from streams).
func (g *InstancedBufferGeometry) DrawCount() uint32 {
	if g == nil {
		return 0
	}
	return g.drawCount
}

// SetStrictCount controls whether non-zero [InstancedBufferGeometry.DrawCount]
// and [InstancedBufferGeometry.DrawRange] also require every bound stream to
// have identical [InstancedAttributeBuffer.Count].
func (g *InstancedBufferGeometry) SetStrictCount(strict bool) {
	if g == nil {
		return
	}
	g.strictCount = strict
}

// StrictCount reports whether strict stream count matching is enabled.
func (g *InstancedBufferGeometry) StrictCount() bool {
	if g == nil {
		return false
	}
	return g.strictCount
}

func requiredStreamElements(firstInstance, instanceCount, stepRate uint32) uint64 {
	if instanceCount == 0 {
		return 0
	}
	sr := uint64(effectiveStepRate(stepRate))
	stepped := (uint64(instanceCount) + sr - 1) / sr
	return uint64(firstInstance) + stepped
}

// resolveStreamsInstanceCount determines the common instance count across
// streams, accounting for each stream's effective StepRate. When every stream
// has StepRate 1, all streams must report the same Count. When some streams
// have StepRate > 1, all StepRate-1 streams must share a common Count N and
// every StepRate > 1 stream must hold at least ceil(N / stepRate) elements
// (or exactly ceil(N / stepRate) when strict is true). If every stream has
// StepRate > 1, their spanned capacities (count * stepRate) must match.
func resolveStreamsInstanceCount(streams []*InstancedAttributeBuffer, strict bool) (uint32, error) {
	hasRate1 := false
	var rate1Count uint32
	rate1Idx := -1
	for i, s := range streams {
		if effectiveStepRate(s.layout.StepRate) == 1 {
			c := s.Count()
			if !hasRate1 {
				hasRate1 = true
				rate1Count = c
				rate1Idx = i
			} else if c != rate1Count {
				return 0, fmt.Errorf("%w: instance stream %d count %d does not match stream %d count %d", ErrInvalidInstanceAttribute, i, c, rate1Idx, rate1Count)
			}
		}
	}
	if hasRate1 {
		for i, s := range streams {
			sr := effectiveStepRate(s.layout.StepRate)
			if sr == 1 {
				continue
			}
			req := requiredStreamElements(0, rate1Count, sr)
			have := uint64(s.Count())
			if have < req {
				return 0, fmt.Errorf("%w: instance stream %d (StepRate %d) has %d elements, need at least %d for %d instances", ErrInvalidInstanceAttribute, i, sr, have, req, rate1Count)
			}
			if strict && have != req {
				return 0, fmt.Errorf("%w: instance stream %d (StepRate %d) count %d does not match required %d for %d instances", ErrInvalidInstanceAttribute, i, sr, have, req, rate1Count)
			}
		}
		return rate1Count, nil
	}

	// All streams have StepRate > 1: compare spanned instance counts (count * stepRate).
	firstSpan := uint64(streams[0].Count()) * uint64(effectiveStepRate(streams[0].layout.StepRate))
	for i := 1; i < len(streams); i++ {
		span := uint64(streams[i].Count()) * uint64(effectiveStepRate(streams[i].layout.StepRate))
		if span != firstSpan {
			return 0, fmt.Errorf("%w: instance stream %d spans %d instances (count %d * StepRate %d), does not match stream 0 span %d", ErrInvalidInstanceAttribute, i, span, streams[i].Count(), effectiveStepRate(streams[i].layout.StepRate), firstSpan)
		}
	}
	if firstSpan > math.MaxUint32 {
		return 0, fmt.Errorf("%w: spanned instance count %d exceeds uint32", ErrInvalidInstanceAttribute, firstSpan)
	}
	return uint32(firstSpan), nil
}

func validateStreamsRangeAndCapacity(streams []*InstancedAttributeBuffer, firstInstance, instanceCount uint32) error {
	if instanceCount == 0 {
		return nil
	}
	for i, s := range streams {
		req := requiredStreamElements(firstInstance, instanceCount, s.layout.StepRate)
		if req > uint64(s.Count()) {
			return fmt.Errorf("%w: draw range [%d, %d) requires %d elements, exceeding stream %d count %d", ErrInvalidInstanceAttribute, firstInstance, uint64(firstInstance)+uint64(instanceCount), req, i, s.Count())
		}
		if req > uint64(s.capacity) {
			return fmt.Errorf("%w: draw range [%d, %d) requires %d elements on GPU, exceeding stream %d uploaded capacity %d (call Upload first)", ErrInvalidInstanceAttribute, firstInstance, uint64(firstInstance)+uint64(instanceCount), req, i, s.capacity)
		}
	}
	return nil
}

// InstanceCount resolves the instance count that [InstancedBufferGeometry.Draw]
// will submit, returning an error wrapping [ErrInvalidInstanceAttribute] on
// mismatched stream counts or when DrawCount exceeds any stream's Count.
func (g *InstancedBufferGeometry) InstanceCount() (uint32, error) {
	if g == nil || len(g.streams) == 0 {
		return 0, fmt.Errorf("%w: instanced geometry has no streams", ErrInvalidInstanceAttribute)
	}
	if g.drawCount == 0 {
		return resolveStreamsInstanceCount(g.streams, false)
	}
	if g.strictCount {
		if _, err := resolveStreamsInstanceCount(g.streams, true); err != nil {
			return 0, err
		}
	}
	for i, s := range g.streams {
		req := requiredStreamElements(0, g.drawCount, s.layout.StepRate)
		if req > uint64(s.Count()) {
			return 0, fmt.Errorf("%w: DrawCount %d requires %d elements, exceeding stream %d count %d", ErrInvalidInstanceAttribute, g.drawCount, req, i, s.Count())
		}
	}
	return g.drawCount, nil
}

// BeginFrame forwards [InstancedAttributeBuffer.BeginFrame] to every bound stream.
func (g *InstancedBufferGeometry) BeginFrame() {
	if g == nil {
		return
	}
	for _, s := range g.streams {
		s.BeginFrame()
	}
}

// Upload uploads only dirty streams to dev; clean streams incur zero GPU writes.
func (g *InstancedBufferGeometry) Upload(dev *gpu.Device) error {
	if !g.Valid() {
		return fmt.Errorf("%w: instanced geometry is not valid", ErrInvalidInstanceAttribute)
	}
	for _, s := range g.streams {
		if err := s.Upload(dev); err != nil {
			return err
		}
	}
	return nil
}

// Bind binds the mesh vertex (and optional index) buffer at slot 0 and every
// bound instance attribute stream at slots 1..N.
func (g *InstancedBufferGeometry) Bind(pass *gpu.RenderPass) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !g.Valid() {
		return fmt.Errorf("%w: instanced geometry is not valid", ErrInvalidInstanceAttribute)
	}
	g.bindUnchecked(pass)
	return nil
}

func (g *InstancedBufferGeometry) bindUnchecked(pass *gpu.RenderPass) {
	switch g.meshKind {
	case instancedMeshStandard:
		g.mesh.Bind(pass)
	case instancedMeshColored:
		g.coloredMesh.Bind(pass)
	}
	for i, s := range g.streams {
		pass.SetVertexBuffer(uint32(i+1), s.buf, 0)
		s.boundInFrame = true
	}
}

// Draw validates stream counts and uploaded GPU buffer capacity, binds slot 0
// and slots 1..N, and issues one instanced draw call on pass. If the resolved
// count is 0 it returns nil without recording a draw.
func (g *InstancedBufferGeometry) Draw(pass *gpu.RenderPass) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !g.Valid() {
		return fmt.Errorf("%w: instanced geometry is not valid", ErrInvalidInstanceAttribute)
	}
	count, err := g.InstanceCount()
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	if err := validateStreamsRangeAndCapacity(g.streams, 0, count); err != nil {
		return err
	}
	g.bindUnchecked(pass)
	g.drawUnchecked(pass, 0, count)
	return nil
}

// DrawRange validates that [firstInstance, firstInstance+instanceCount) fits
// within every bound stream's logical count and uploaded GPU buffer capacity
// (and checks consistent stream counts when StrictCount is enabled), binds slot
// 0 and slots 1..N, and issues one instanced draw call.
func (g *InstancedBufferGeometry) DrawRange(pass *gpu.RenderPass, firstInstance, instanceCount uint32) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !g.Valid() {
		return fmt.Errorf("%w: instanced geometry is not valid", ErrInvalidInstanceAttribute)
	}
	if g.strictCount {
		if _, err := resolveStreamsInstanceCount(g.streams, true); err != nil {
			return err
		}
	}
	if err := validateStreamsRangeAndCapacity(g.streams, firstInstance, instanceCount); err != nil {
		return err
	}
	if instanceCount == 0 {
		return nil
	}
	g.bindUnchecked(pass)
	g.drawUnchecked(pass, firstInstance, instanceCount)
	return nil
}

func (g *InstancedBufferGeometry) drawUnchecked(pass *gpu.RenderPass, firstInstance, instanceCount uint32) {
	switch g.meshKind {
	case instancedMeshStandard:
		if g.mesh.indices != nil {
			pass.DrawIndexedInstanced(g.mesh.indexCount, instanceCount, 0, 0, firstInstance)
			return
		}
		pass.DrawInstanced(g.mesh.vertexCount, instanceCount, 0, firstInstance)
	case instancedMeshColored:
		if g.coloredMesh.indices != nil {
			pass.DrawIndexedInstanced(g.coloredMesh.indexCount, instanceCount, 0, 0, firstInstance)
			return
		}
		pass.DrawInstanced(g.coloredMesh.vertexCount, instanceCount, 0, firstInstance)
	}
}
