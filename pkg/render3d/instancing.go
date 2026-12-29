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

// InstanceStride is the byte size of one mesh instance. It contains a column-major
// model matrix, an RGBA8 color and four float32 custom values.
const InstanceStride = 84

const (
	InstanceModelOffset    = 0
	InstanceColorOffset    = 64
	InstanceCustomOffset   = 68
	InstanceModelLocation  = 3
	InstanceColorLocation  = 7
	InstanceCustomLocation = 8
)

// InstanceBufferOptions configures a growable GPU instance buffer.
type InstanceBufferOptions struct {
	Label    string
	Capacity int
	Retained bool
}

type retiredInstanceBuf struct {
	buf     *gpu.Buffer
	scope   *core.Scope
	trackID uint64
}

func (r *retiredInstanceBuf) dispose() error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.buf != nil {
		err = r.buf.Close()
		r.buf = nil
	}
	if r.scope != nil {
		r.scope.Dispose()
		r.scope = nil
	}
	return err
}

// InstanceBuffer owns a dynamic vertex buffer containing mesh instance data.
type InstanceBuffer struct {
	cx       *core.Scope
	bufScope *core.Scope
	dev      *gpu.Device
	buf      *gpu.Buffer
	capacity int
	count    uint32
	label    string
	retained bool
	closed   bool
	scratch  []byte
	trackID  uint64
	retired  []retiredInstanceBuf
}

// InstancedMeshLayout returns the per-instance vertex layout for slot 1. Slot 0
// remains [MeshVertexLayout]. It is the [gpu.VertexBufferLayout] form of
// [DefaultInstanceStreamLayout].
func InstancedMeshLayout() gpu.VertexBufferLayout {
	return DefaultInstanceStreamLayout().VertexBufferLayout()
}

// MeshInstanceWGSL declares the instance inputs used by an instanced mesh
// vertex shader. Include it after the camera and material declarations, then
// multiply instance.model by the object-space position and read color/custom.
const MeshInstanceWGSL = `struct MeshInstance {
  model: mat4x4<f32>,
  color: vec4<f32>,
  custom: vec4<f32>,
}

fn instance_model(model: mat4x4<f32>) -> mat4x4<f32> { return model; }
`

// MultiMesh is the CPU description of copies of one mesh. Colors and CustomData may be empty, in which case white
// colors and zero custom values are packed. Visible is optional per-instance visibility; when empty or shorter than
// Transforms, omitted entries default to visible.
type MultiMesh struct {
	Mesh                 *GPUMesh
	Transforms           []math3d.Mat4
	Colors               []core.Color
	CustomData           []math3d.Vec4
	Visible              []bool
	VisibleInstanceCount int
}

// Validate checks per-instance array lengths and the visible prefix.
func (m MultiMesh) Validate() error {
	n := len(m.Transforms)
	if len(m.Colors) != 0 && len(m.Colors) != n {
		return fmt.Errorf("render3d: MultiMesh has %d colors for %d transforms", len(m.Colors), n)
	}
	if len(m.CustomData) != 0 && len(m.CustomData) != n {
		return fmt.Errorf("render3d: MultiMesh has %d custom values for %d transforms", len(m.CustomData), n)
	}
	if m.VisibleInstanceCount < 0 {
		return fmt.Errorf("render3d: MultiMesh visible instance count %d is negative", m.VisibleInstanceCount)
	}
	return nil
}

// Count returns the visible prefix, or all transforms when VisibleInstanceCount
// is zero.
func (m MultiMesh) Count() int {
	if m.VisibleInstanceCount > 0 {
		return min(m.VisibleInstanceCount, len(m.Transforms))
	}
	return len(m.Transforms)
}

func (m MultiMesh) isVisible(i int) bool {
	return len(m.Visible) == 0 || i >= len(m.Visible) || m.Visible[i]
}

// Bounds returns the union world-space [math3d.AABB] enclosing all active visible
// instances in m (within m.Count()) whose transforms and transformed boxes are
// finite. Returns [math3d.AABBEmpty] when localBounds is empty or no visible
// finite instances exist.
func (m MultiMesh) Bounds(localBounds math3d.AABB) math3d.AABB {
	n := m.Count()
	if n == 0 || localBounds.Empty() || !aabbFinite(localBounds) {
		return math3d.AABBEmpty()
	}
	out := math3d.AABBEmpty()
	for i := range n {
		if !m.isVisible(i) {
			continue
		}
		xf := m.Transforms[i]
		if !mat4Finite(xf) {
			continue
		}
		wb := localBounds.Transform(xf)
		if !aabbFinite(wb) {
			continue
		}
		out = out.Union(wb)
	}
	return out
}

// CullFrustum appends the indices of visible instances in m (within m.Count())
// whose transformed localBounds intersect frustum into outIndices[:0] and returns
// the resulting slice. Hidden instances (Visible[i] == false) and instances with
// non-finite transforms or transformed bounds are skipped. Steady-state calls
// perform zero allocations once outIndices has sufficient capacity.
func (m MultiMesh) CullFrustum(frustum math3d.Frustum, localBounds math3d.AABB, outIndices []int) []int {
	outIndices = outIndices[:0]
	n := m.Count()
	if n == 0 || localBounds.Empty() || !aabbFinite(localBounds) {
		return outIndices
	}
	fc := newFrustumCullerFromFrustum(frustum)
	vis := m.Visible
	hasVis := len(vis) > 0
	transforms := m.Transforms[:n]
	lc := localBounds.Center()
	le := localBounds.HalfExtents()
	for i := range n {
		if hasVis && i < len(vis) && !vis[i] {
			continue
		}
		xf := &transforms[i]
		if xf[3] == 0 && xf[7] == 0 && xf[11] == 0 && xf[15] == 1 {
			m0, m1, m2 := xf[0], xf[1], xf[2]
			m4, m5, m6 := xf[4], xf[5], xf[6]
			m8, m9, m10 := xf[8], xf[9], xf[10]
			m12, m13, m14 := xf[12], xf[13], xf[14]
			if !finite(m0) || !finite(m1) || !finite(m2) ||
				!finite(m4) || !finite(m5) || !finite(m6) ||
				!finite(m8) || !finite(m9) || !finite(m10) ||
				!finite(m12) || !finite(m13) || !finite(m14) {
				continue
			}
			cx := m0*lc.X + m4*lc.Y + m8*lc.Z + m12
			cy := m1*lc.X + m5*lc.Y + m9*lc.Z + m13
			cz := m2*lc.X + m6*lc.Y + m10*lc.Z + m14
			ex := math.Float32frombits(math.Float32bits(m0)&0x7fffffff)*le.X +
				math.Float32frombits(math.Float32bits(m4)&0x7fffffff)*le.Y +
				math.Float32frombits(math.Float32bits(m8)&0x7fffffff)*le.Z
			ey := math.Float32frombits(math.Float32bits(m1)&0x7fffffff)*le.X +
				math.Float32frombits(math.Float32bits(m5)&0x7fffffff)*le.Y +
				math.Float32frombits(math.Float32bits(m9)&0x7fffffff)*le.Z
			ez := math.Float32frombits(math.Float32bits(m2)&0x7fffffff)*le.X +
				math.Float32frombits(math.Float32bits(m6)&0x7fffffff)*le.Y +
				math.Float32frombits(math.Float32bits(m10)&0x7fffffff)*le.Z
			if !finite(cx+ex) || !finite(cx-ex) || !finite(cy+ey) || !finite(cy-ey) || !finite(cz+ez) || !finite(cz-ez) {
				continue
			}
			if fc.intersectsCenterExtents(cx, cy, cz, ex, ey, ez) {
				outIndices = append(outIndices, i)
			}
			continue
		}
		if !mat4Finite(*xf) {
			continue
		}
		wb := localBounds.Transform(*xf)
		if !aabbFinite(wb) {
			continue
		}
		if fc.intersectsAABB(wb) {
			outIndices = append(outIndices, i)
		}
	}
	return outIndices
}

// WorldBounds appends the world-space [math3d.AABB] for each visible instance in
// m (transformed from m.Mesh.Bounds() by m.Transforms[:m.Count()]) to dst and
// returns the extended slice. Returns dst unchanged when m.Mesh is nil or
// m.Count() == 0.
func (m MultiMesh) WorldBounds(dst []math3d.AABB) []math3d.AABB {
	n := m.Count()
	if m.Mesh == nil || n == 0 {
		return dst
	}
	local := m.Mesh.Bounds()
	for i := range n {
		if !m.isVisible(i) {
			continue
		}
		dst = append(dst, local.Transform(m.Transforms[i]))
	}
	return dst
}

// DrawCulled binds m.Mesh and the GPU-compacted instance buffer and indirect
// arguments produced by [GPUCuller.CullMultiMesh] (or [GPUCuller.CullInstances])
// and submits an indirect instanced draw on pass.
func (m MultiMesh) DrawCulled(pass *gpu.RenderPass, culled GPUCullResult) error {
	if m.Mesh == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: MultiMesh has nil Mesh"}
	}
	return culled.DrawMesh(pass, m.Mesh)
}

// AppendInstanceData appends deterministic little-endian instance records to dst.
func AppendInstanceData(dst []byte, transforms []math3d.Mat4, colors []core.Color, custom []math3d.Vec4) []byte {
	n := len(transforms)
	if n == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, n*InstanceStride)
	hasColors := len(colors) == n
	hasCustom := len(custom) == n
	for i := range n {
		m := &transforms[i]
		rec := dst[start+i*InstanceStride : start+(i+1)*InstanceStride]
		_ = rec[InstanceStride-1]
		putMat4(rec[:64], m)
		if hasColors {
			c := uint32(colors[i])
			rec[InstanceColorOffset+0] = byte(c >> 24)
			rec[InstanceColorOffset+1] = byte(c >> 16)
			rec[InstanceColorOffset+2] = byte(c >> 8)
			rec[InstanceColorOffset+3] = byte(c)
		} else {
			rec[InstanceColorOffset+0] = 0xff
			rec[InstanceColorOffset+1] = 0xff
			rec[InstanceColorOffset+2] = 0xff
			rec[InstanceColorOffset+3] = 0xff
		}
		if hasCustom {
			v := custom[i]
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+4:], math.Float32bits(v.Y))
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+8:], math.Float32bits(v.Z))
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+12:], math.Float32bits(v.W))
		} else {
			clear(rec[InstanceCustomOffset : InstanceCustomOffset+16])
		}
	}
	return dst
}

func aabbFinite(b math3d.AABB) bool {
	return finite3(b.Min) && finite3(b.Max)
}

func floatToUnorm8(v float32) byte {
	if !finite(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return byte(v*255.0 + 0.5)
}

func writeInstanceRecordRGBA(rec []byte, m math3d.Mat4, color [4]float32, hasColor bool, custom [4]float32, hasCustom bool) {
	_ = rec[InstanceStride-1]
	encodeMat4Into(rec[:64], m)
	if hasColor {
		rec[InstanceColorOffset+0] = floatToUnorm8(color[0])
		rec[InstanceColorOffset+1] = floatToUnorm8(color[1])
		rec[InstanceColorOffset+2] = floatToUnorm8(color[2])
		rec[InstanceColorOffset+3] = floatToUnorm8(color[3])
	} else {
		rec[InstanceColorOffset+0] = 0xff
		rec[InstanceColorOffset+1] = 0xff
		rec[InstanceColorOffset+2] = 0xff
		rec[InstanceColorOffset+3] = 0xff
	}
	if hasCustom {
		binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+0:], math.Float32bits(custom[0]))
		binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+4:], math.Float32bits(custom[1]))
		binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+8:], math.Float32bits(custom[2]))
		binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+12:], math.Float32bits(custom[3]))
	} else {
		clear(rec[InstanceCustomOffset : InstanceCustomOffset+16])
	}
}

func appendInstanceDataRGBA(dst []byte, transforms []math3d.Mat4, colors [][4]float32, custom [][4]float32) []byte {
	start := len(dst)
	dst = grow(dst, len(transforms)*InstanceStride)
	hasColors := len(colors) == len(transforms) && len(transforms) > 0
	hasCustom := len(custom) == len(transforms) && len(transforms) > 0
	var zero4 [4]float32
	for i, m := range transforms {
		rec := dst[start+i*InstanceStride:]
		c := zero4
		if hasColors {
			c = colors[i]
		}
		cu := zero4
		if hasCustom {
			cu = custom[i]
		}
		writeInstanceRecordRGBA(rec, m, c, hasColors, cu, hasCustom)
	}
	return dst
}

func (m MultiMesh) appendVisibleInstanceData(dst []byte) []byte {
	n := m.Count()
	if n == 0 {
		return dst
	}
	if len(m.Visible) == 0 {
		colors, custom := m.Colors, m.CustomData
		if len(colors) != 0 {
			colors = colors[:n]
		}
		if len(custom) != 0 {
			custom = custom[:n]
		}
		return AppendInstanceData(dst, m.Transforms[:n], colors, custom)
	}
	hasColors := len(m.Colors) == len(m.Transforms)
	hasCustom := len(m.CustomData) == len(m.Transforms)
	for i := range n {
		if !m.isVisible(i) {
			continue
		}
		off := len(dst)
		dst = grow(dst, InstanceStride)
		rec := dst[off:]
		for j, v := range m.Transforms[i] {
			binary.LittleEndian.PutUint32(rec[j*4:], math.Float32bits(v))
		}
		c := uint32(0xffffffff)
		if hasColors {
			c = uint32(m.Colors[i])
		}
		rec[InstanceColorOffset+0] = byte(c >> 24)
		rec[InstanceColorOffset+1] = byte(c >> 16)
		rec[InstanceColorOffset+2] = byte(c >> 8)
		rec[InstanceColorOffset+3] = byte(c)
		if hasCustom {
			v := m.CustomData[i]
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+4:], math.Float32bits(v.Y))
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+8:], math.Float32bits(v.Z))
			binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+12:], math.Float32bits(v.W))
		} else {
			clear(rec[InstanceCustomOffset : InstanceCustomOffset+16])
		}
	}
	return dst
}

// NewInstanceBuffer creates a growable mesh instance vertex buffer.
func NewInstanceBuffer(cx *core.Scope, dev *gpu.Device, opts InstanceBufferOptions) (*InstanceBuffer, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: owning scope is disposed"}
	}
	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = 256
	}
	if capWant > math.MaxInt/InstanceStride {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instance buffer capacity overflows byte size"}
	}
	if lim := dev.Limits().MaxBufferSize; lim > 0 && uint64(capWant)*InstanceStride > lim {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instance buffer capacity exceeds MaxBufferSize"}
	}
	label := opts.Label
	if label == "" {
		label = "mesh instances"
	}
	bufScope := ownedChildScope(cx)
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(bufScope, func() {
		buf, err = dev.CreateBuffer(bufScope, gpu.BufferDesc{
			Label:    label,
			Size:     uint64(capWant) * InstanceStride,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(bufScope, GPUResource{
			Label: label,
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: "instancing",
		})
	})
	if err != nil {
		if bufScope != nil {
			bufScope.Dispose()
		}
		return nil, err
	}
	return &InstanceBuffer{
		cx:       cx,
		bufScope: bufScope,
		dev:      dev,
		buf:      buf,
		capacity: capWant,
		label:    label,
		retained: opts.Retained,
		scratch:  make([]byte, 0, capWant*InstanceStride),
		trackID:  trackID,
	}, nil
}

// Write packs and uploads instance data. It is an alias for [InstanceBuffer.Upload].
func (b *InstanceBuffer) Write(transforms []math3d.Mat4, colors []core.Color, custom []math3d.Vec4) error {
	return b.Upload(transforms, colors, custom)
}

// WriteMultiMesh packs and uploads the visible instances within m.Count().
func (b *InstanceBuffer) WriteMultiMesh(m MultiMesh) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	b.scratch = m.appendVisibleInstanceData(b.scratch[:0])
	return b.UploadBytes(b.scratch)
}

// Upload packs and uploads instance data. Optional colors and custom values must
// be empty or match transforms in length.
func (b *InstanceBuffer) Upload(transforms []math3d.Mat4, colors []core.Color, custom []math3d.Vec4) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	if len(colors) != 0 && len(colors) != len(transforms) {
		return fmt.Errorf("render3d: %d colors for %d transforms", len(colors), len(transforms))
	}
	if len(custom) != 0 && len(custom) != len(transforms) {
		return fmt.Errorf("render3d: %d custom values for %d transforms", len(custom), len(transforms))
	}
	b.scratch = AppendInstanceData(b.scratch[:0], transforms, colors, custom)
	return b.UploadBytes(b.scratch)
}

// UpdateRange packs transforms (with optional normalized RGBA colors and custom
// vec4 payloads) and writes only the modified byte slice starting at byte offset
// uint64(first)*InstanceStride without rewriting the rest of the buffer.
//
// first must be non-negative and first+len(transforms) must fit within
// b.Capacity(). When first+len(transforms) exceeds b.Count(), b.Count() is
// raised to match.
func (b *InstanceBuffer) UpdateRange(first int, transforms []math3d.Mat4, colors [][4]float32, custom [][4]float32) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	if first < 0 {
		return fmt.Errorf("render3d: UpdateRange first index %d is negative", first)
	}
	if len(colors) != 0 && len(colors) != len(transforms) {
		return fmt.Errorf("render3d: %d colors for %d transforms", len(colors), len(transforms))
	}
	if len(custom) != 0 && len(custom) != len(transforms) {
		return fmt.Errorf("render3d: %d custom values for %d transforms", len(custom), len(transforms))
	}
	if first > b.capacity || len(transforms) > b.capacity-first {
		return fmt.Errorf("render3d: UpdateRange [%d, %d) exceeds capacity %d", first, first+len(transforms), b.capacity)
	}
	if len(transforms) == 0 {
		return nil
	}
	byteOffset := uint64(first) * InstanceStride
	byteLen := uint64(len(transforms)) * InstanceStride
	if byteOffset%4 != 0 || byteLen%4 != 0 || byteOffset > b.buf.Size() || byteLen > b.buf.Size()-byteOffset {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: UpdateRange byte range is misaligned or exceeds buffer size"}
	}
	b.scratch = appendInstanceDataRGBA(b.scratch[:0], transforms, colors, custom)
	b.dev.WriteBuffer(b.buf, byteOffset, b.scratch)
	if end := uint32(first + len(transforms)); end > b.count {
		b.count = end
	}
	return nil
}

// writeBytesAt writes pre-packed InstanceStride records at instance index first
// without modifying records outside [first, first+len(data)/InstanceStride).
func (b *InstanceBuffer) writeBytesAt(first int, data []byte) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	if first < 0 {
		return fmt.Errorf("render3d: writeBytesAt first index %d is negative", first)
	}
	if len(data)%InstanceStride != 0 {
		return fmt.Errorf("render3d: instance byte length %d is not a multiple of %d", len(data), InstanceStride)
	}
	n := len(data) / InstanceStride
	if first > b.capacity || n > b.capacity-first {
		return fmt.Errorf("render3d: writeBytesAt [%d, %d) exceeds capacity %d", first, first+n, b.capacity)
	}
	if n == 0 {
		return nil
	}
	byteOffset := uint64(first) * InstanceStride
	byteLen := uint64(len(data))
	if byteOffset%4 != 0 || byteLen%4 != 0 || byteOffset > b.buf.Size() || byteLen > b.buf.Size()-byteOffset {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: writeBytesAt byte range is misaligned or exceeds buffer size"}
	}
	b.dev.WriteBuffer(b.buf, byteOffset, data)
	if end := uint32(first + n); end > b.count {
		b.count = end
	}
	return nil
}

// UploadBytes uploads pre-packed instance records. When the upload exceeds
// Capacity, a larger GPU buffer is allocated transactionally before retiring the
// previous buffer; call [InstanceBuffer.BeginFrame] once per frame to release
// retired buffers after the previous frame's commands are submitted.
func (b *InstanceBuffer) UploadBytes(data []byte) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	if len(data)%InstanceStride != 0 {
		return fmt.Errorf("render3d: instance byte length %d is not a multiple of %d", len(data), InstanceStride)
	}
	n := len(data) / InstanceStride
	if n > b.capacity {
		const maxCap = math.MaxInt / InstanceStride
		if n > maxCap {
			return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instance count overflows byte size"}
		}
		var newCap int
		if b.capacity > maxCap/2 {
			newCap = maxCap
		} else {
			newCap = b.capacity * 2
		}
		if newCap < n {
			newCap = n
		}
		if lim := b.dev.Limits().MaxBufferSize; lim > 0 {
			limCap := int(min(lim/InstanceStride, uint64(maxCap)))
			if n > limCap {
				return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instance buffer growth exceeds MaxBufferSize"}
			}
			if newCap > limCap {
				newCap = limCap
			}
		}
		nextScope := ownedChildScope(b.cx)
		var (
			next        *gpu.Buffer
			nextTrackID uint64
			err         error
		)
		runInScope(nextScope, func() {
			next, err = b.dev.CreateBuffer(nextScope, gpu.BufferDesc{
				Label:    b.label,
				Size:     uint64(newCap) * InstanceStride,
				Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
				Retained: b.retained,
			})
			if err != nil {
				return
			}
			nextTrackID = trackGPUResource(nextScope, GPUResource{
				Label: b.label,
				Kind:  GPUResourceBuffer,
				Bytes: next.Size(),
				Owner: "instancing",
			})
		})
		if err != nil {
			if nextScope != nil {
				nextScope.Dispose()
			}
			return err
		}
		// Defer closing the previous GPU buffer until BeginFrame or Close so
		// earlier passes in the same encoder never reference a closed buffer.
		b.retired = append(b.retired, retiredInstanceBuf{
			buf:     b.buf,
			scope:   b.bufScope,
			trackID: b.trackID,
		})
		b.buf = next
		b.bufScope = nextScope
		b.trackID = nextTrackID
		b.capacity = newCap
	}
	if n > 0 {
		b.dev.WriteBuffer(b.buf, 0, data)
	}
	b.count = uint32(n)
	return nil
}

// BeginFrame releases any GPU buffers retired by earlier capacity growth. Call
// once per frame after the previous frame's command encoder has been submitted.
func (b *InstanceBuffer) BeginFrame() {
	if b == nil || b.closed {
		return
	}
	_ = b.flushRetired()
}

func (b *InstanceBuffer) flushRetired() error {
	var err error
	for i := range b.retired {
		err = errors.Join(err, b.retired[i].dispose())
		b.retired[i] = retiredInstanceBuf{}
	}
	b.retired = b.retired[:0]
	return err
}

// Valid reports whether the buffer holds a live GPU buffer.
func (b *InstanceBuffer) Valid() bool {
	if b == nil || b.closed || b.dev == nil || b.dev.IsLost() {
		return false
	}
	if b.cx != nil && b.cx.Disposed() {
		return false
	}
	return b.buf != nil && b.buf.Valid()
}

// Buffer returns the GPU vertex buffer holding the instances, or nil.
func (b *InstanceBuffer) Buffer() *gpu.Buffer {
	if b == nil {
		return nil
	}
	return b.buf
}

// Count returns how many instances the last update wrote.
func (b *InstanceBuffer) Count() uint32 {
	if b == nil {
		return 0
	}
	return b.count
}

// Capacity returns how many instances the buffer holds before an update must grow it.
func (b *InstanceBuffer) Capacity() int {
	if b == nil {
		return 0
	}
	return b.capacity
}

// Layout returns the fixed 84-byte [InstanceStreamLayout] used by [InstanceBuffer].
func (b *InstanceBuffer) Layout() InstanceStreamLayout {
	return DefaultInstanceStreamLayout()
}

// ByteSize returns the GPU memory held by the active instance vertex buffer.
func (b *InstanceBuffer) ByteSize() uint64 {
	if b == nil || b.buf == nil {
		return 0
	}
	return b.buf.Size()
}

// Close releases the active and any retired GPU buffers; the buffer holds no
// instances afterwards. It is safe to call more than once.
func (b *InstanceBuffer) Close() error {
	if b == nil {
		return nil
	}
	b.closed = true
	b.count = 0
	err := b.flushRetired()
	untrackGPUResource(b.trackID)
	b.trackID = 0
	if b.buf != nil {
		err = errors.Join(err, b.buf.Close())
		b.buf = nil
	}
	if b.bufScope != nil {
		b.bufScope.Dispose()
		b.bufScope = nil
	}
	return err
}
