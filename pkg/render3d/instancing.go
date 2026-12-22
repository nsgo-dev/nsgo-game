package render3d

import (
	"encoding/binary"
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

// InstanceBuffer owns a dynamic vertex buffer containing mesh instance data.
type InstanceBuffer struct {
	cx       *core.Scope
	dev      *gpu.Device
	buf      *gpu.Buffer
	capacity int
	count    uint32
	label    string
	retained bool
	scratch  []byte
	trackID  uint64
}

// InstancedMeshLayout returns the per-instance vertex layout for slot 1. Slot 0
// remains [MeshVertexLayout].
func InstancedMeshLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   InstanceStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset, Location: InstanceModelLocation},
			{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 16, Location: InstanceModelLocation + 1},
			{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 32, Location: InstanceModelLocation + 2},
			{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 48, Location: InstanceModelLocation + 3},
			{Format: gpu.VertexUnorm8x4, Offset: InstanceColorOffset, Location: InstanceColorLocation},
			{Format: gpu.VertexFloat32x4, Offset: InstanceCustomOffset, Location: InstanceCustomLocation},
		},
	}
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
// colors and zero custom values are packed.
type MultiMesh struct {
	Mesh                 *GPUMesh
	Transforms           []math3d.Mat4
	Colors               []core.Color
	CustomData           []math3d.Vec4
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
	start := len(dst)
	dst = grow(dst, len(transforms)*InstanceStride)
	for i, m := range transforms {
		rec := dst[start+i*InstanceStride:]
		for j, v := range m {
			binary.LittleEndian.PutUint32(rec[j*4:], math.Float32bits(v))
		}
		c := uint32(0xffffffff)
		if len(colors) == len(transforms) {
			c = uint32(colors[i])
		}
		rec[InstanceColorOffset+0] = byte(c >> 24)
		rec[InstanceColorOffset+1] = byte(c >> 16)
		rec[InstanceColorOffset+2] = byte(c >> 8)
		rec[InstanceColorOffset+3] = byte(c)
		if len(custom) == len(transforms) {
			for j, v := range [4]float32{custom[i].X, custom[i].Y, custom[i].Z, custom[i].W} {
				binary.LittleEndian.PutUint32(rec[InstanceCustomOffset+j*4:], math.Float32bits(v))
			}
		} else {
			clear(rec[InstanceCustomOffset : InstanceCustomOffset+16])
		}
	}
	return dst
}

// NewInstanceBuffer creates a growable mesh instance vertex buffer.
func NewInstanceBuffer(cx *core.Scope, dev *gpu.Device, opts InstanceBufferOptions) (*InstanceBuffer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = 256
	}
	label := opts.Label
	if label == "" {
		label = "mesh instances"
	}
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{Label: label, Size: uint64(capWant) * InstanceStride, Usage: gpu.UsageVertex | gpu.UsageCopyDst, Retained: opts.Retained})
	if err != nil {
		return nil, err
	}
	trackID := trackGPUResource(cx, GPUResource{
		Label: label,
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "instancing",
	})
	return &InstanceBuffer{cx: cx, dev: dev, buf: buf, capacity: capWant, label: label, retained: opts.Retained, scratch: make([]byte, 0, capWant*InstanceStride), trackID: trackID}, nil
}

// Write packs and uploads instance data. It is an alias for [InstanceBuffer.Upload].
func (b *InstanceBuffer) Write(transforms []math3d.Mat4, colors []core.Color, custom []math3d.Vec4) error {
	return b.Upload(transforms, colors, custom)
}

// WriteMultiMesh packs and uploads the visible prefix described by m.
func (b *InstanceBuffer) WriteMultiMesh(m MultiMesh) error {
	if err := m.Validate(); err != nil {
		return err
	}
	n := m.Count()
	colors, custom := m.Colors, m.CustomData
	if len(colors) != 0 {
		colors = colors[:n]
	}
	if len(custom) != 0 {
		custom = custom[:n]
	}
	return b.Upload(m.Transforms[:n], colors, custom)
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

// UploadBytes uploads pre-packed instance records.
func (b *InstanceBuffer) UploadBytes(data []byte) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	if len(data)%InstanceStride != 0 {
		return fmt.Errorf("render3d: instance byte length %d is not a multiple of %d", len(data), InstanceStride)
	}
	n := len(data) / InstanceStride
	if n > b.capacity {
		newCap := b.capacity * 2
		if newCap < n {
			newCap = n
		}
		next, err := b.dev.CreateBuffer(b.cx, gpu.BufferDesc{Label: b.label, Size: uint64(newCap) * InstanceStride, Usage: gpu.UsageVertex | gpu.UsageCopyDst, Retained: b.retained})
		if err != nil {
			return err
		}
		_ = b.buf.Close()
		b.buf = next
		b.capacity = newCap
		updateGPUResource(b.trackID, GPUResource{
			Label: b.label,
			Kind:  GPUResourceBuffer,
			Bytes: next.Size(),
			Owner: "instancing",
		})
	}
	if n > 0 {
		b.dev.WriteBuffer(b.buf, 0, data)
	}
	b.count = uint32(n)
	return nil
}

// Valid reports whether the buffer holds a live GPU buffer.
func (b *InstanceBuffer) Valid() bool { return b != nil && b.buf != nil && b.buf.Valid() }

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

// ByteSize returns the GPU memory held by the instance vertex buffer.
func (b *InstanceBuffer) ByteSize() uint64 {
	if b == nil || b.buf == nil {
		return 0
	}
	return b.buf.Size()
}

// Close releases the GPU buffer; the buffer holds no instances afterwards.
func (b *InstanceBuffer) Close() error {
	if b == nil || b.buf == nil {
		return nil
	}
	untrackGPUResource(b.trackID)
	b.trackID = 0
	b.count = 0
	return b.buf.Close()
}
