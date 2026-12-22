package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Interleaved vertex layout written by [Mesh.AppendVertexData] and described by [MeshVertexLayout]. Every mesh uses the same layout, so one pipeline draws any [GPUMesh]; a missing normal or UV is written as zeros.
const (
	// MeshVertexStride is the byte size of one interleaved vertex: position (12 bytes), normal (12 bytes) and UV (8 bytes).
	MeshVertexStride = mesh3d.VertexStride

	// MeshPositionOffset is the byte offset of the float32x3 position inside a vertex.
	MeshPositionOffset = mesh3d.PositionOffset
	// MeshNormalOffset is the byte offset of the float32x3 normal inside a vertex.
	MeshNormalOffset = mesh3d.NormalOffset
	// MeshUVOffset is the byte offset of the float32x2 texture coordinate inside a vertex.
	MeshUVOffset = mesh3d.UVOffset

	// MeshPositionLocation is the shader @location of the position attribute.
	MeshPositionLocation = 0
	// MeshNormalLocation is the shader @location of the normal attribute.
	MeshNormalLocation = 1
	// MeshUVLocation is the shader @location of the texture coordinate attribute.
	MeshUVLocation = 2
)

// maxUint16Vertices is the largest vertex count whose indices are written as uint16, as in [mesh3d]. Index 0xFFFF is left unused because WebGL 2 always treats it as a primitive restart.
const maxUint16Vertices = math.MaxUint16

// ErrInvalidMesh is wrapped by every error [Mesh.Validate] and [UploadMesh] return for malformed geometry. It is [mesh3d.ErrInvalidMesh].
var ErrInvalidMesh = mesh3d.ErrInvalidMesh

// Mesh is indexed or non-indexed triangle-list geometry kept on the CPU, ready to upload to the GPU view's buffers with [UploadMesh]. It is [mesh3d.Mesh], which holds the CPU geometry operations, so packages that only build or process meshes do not link the renderer.
type Mesh = mesh3d.Mesh

// MeshGroup describes a contiguous triangle-list draw range assigned to a single material slot inside a [Mesh], [GPUMesh], [ColoredMesh], or [GPUColoredMesh]. It is [mesh3d.MeshGroup].
type MeshGroup = mesh3d.MeshGroup

// VertexAttribute is an application-specific per-vertex attribute of a [Mesh]. It is [mesh3d.VertexAttribute].
type VertexAttribute = mesh3d.VertexAttribute

// VertexAttributeFormat is the component type a [VertexAttribute] is stored as when written to a file. It is [mesh3d.VertexAttributeFormat].
type VertexAttributeFormat = mesh3d.VertexAttributeFormat

// Vertex attribute formats, as [mesh3d] defines them.
const (
	// VertexAttributeFloat stores each component as a 32-bit float.
	VertexAttributeFloat = mesh3d.VertexAttributeFloat
	// VertexAttributeUnorm8 stores each component, which must be in [0, 1], as a normalized unsigned byte.
	VertexAttributeUnorm8 = mesh3d.VertexAttributeUnorm8
	// VertexAttributeUnorm16 stores each component, which must be in [0, 1], as a normalized unsigned short.
	VertexAttributeUnorm16 = mesh3d.VertexAttributeUnorm16
)

// MeshIndexFormat returns the index width [Mesh.AppendIndexData] writes for m: [gpu.IndexUint32] when [Mesh.Uses32BitIndices] reports true, otherwise [gpu.IndexUint16].
func MeshIndexFormat(m Mesh) gpu.IndexFormat {
	if m.Uses32BitIndices() {
		return gpu.IndexUint32
	}
	return gpu.IndexUint16
}

// MeshVertexLayout returns the vertex buffer layout of every [GPUMesh] for [gpu.PipelineDesc].VertexBuffers: one per-vertex buffer of [MeshVertexStride] bytes with the position at [MeshPositionLocation], the normal at [MeshNormalLocation] and the UV at [MeshUVLocation]. Each call returns a fresh Attributes slice.
func MeshVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   MeshVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: MeshPositionOffset, Location: MeshPositionLocation},
			{Format: gpu.VertexFloat32x3, Offset: MeshNormalOffset, Location: MeshNormalLocation},
			{Format: gpu.VertexFloat32x2, Offset: MeshUVOffset, Location: MeshUVLocation},
		},
	}
}

// MeshUpload configures [UploadMesh].
type MeshUpload struct {
	// Label names the buffers in GPU capture tools; the vertex buffer gets the suffix " vertices" and the index buffer " indices".
	Label string
	// Retained keeps a CPU copy of the buffers so NSGo recreates them after a device loss (see [gpu.BufferDesc].Retained). Leave it false when the game re-uploads its meshes from OnReady instead.
	Retained bool
}

// GPUMesh is a [Mesh] uploaded to a GPU view's vertex and, when indexed, index buffers. Its buffers belong to the scope passed to [UploadMesh] and are released when that scope is disposed or when [GPUMesh.Close] is called. Use it from the engine goroutine, like the [gpu.Device] it came from.
type GPUMesh struct {
	vertices    *gpu.Buffer
	indices     *gpu.Buffer
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
	bounds      math3d.AABB
	groups      []MeshGroup
	vbTrackID   uint64
	ibTrackID   uint64
}

// UploadMesh validates m and creates its vertex buffer and, when m is indexed, its index buffer on dev, scoped to cx. A malformed mesh returns an error wrapping [ErrInvalidMesh] before anything is created; a device error (such as [gpu.ErrDeviceLost] or a buffer size over [gpu.Limits].MaxBufferSize) is returned as the [gpu.Error] NSGo reports, with no buffer left behind.
func UploadMesh(cx *core.Scope, dev *gpu.Device, m Mesh, opts MeshUpload) (*GPUMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	g, err := uploadMesh(m, opts, func(desc gpu.BufferDesc) (*gpu.Buffer, error) {
		return dev.CreateBuffer(cx, desc)
	})
	if err != nil {
		return nil, err
	}
	g.track(cx, opts.Label)
	return g, nil
}

func (g *GPUMesh) track(cx *core.Scope, label string) {
	if g == nil {
		return
	}
	if g.vertices != nil {
		g.vbTrackID = trackGPUResource(cx, GPUResource{
			Label: bufferLabel(label, "vertices"),
			Kind:  GPUResourceBuffer,
			Bytes: g.vertices.Size(),
			Owner: "mesh",
		})
	}
	if g.indices != nil {
		g.ibTrackID = trackGPUResource(cx, GPUResource{
			Label: bufferLabel(label, "indices"),
			Kind:  GPUResourceBuffer,
			Bytes: g.indices.Size(),
			Owner: "mesh",
		})
	}
}

var meshStagingPool = sync.Pool{
	New: func() any {
		return new([]byte)
	},
}

// uploadMesh creates a validated mesh's buffers through create, closing the vertex buffer again when the index buffer cannot be created.
func uploadMesh(m Mesh, opts MeshUpload, create func(gpu.BufferDesc) (*gpu.Buffer, error)) (*GPUMesh, error) {
	g := &GPUMesh{
		vertexCount: uint32(len(m.Positions)),
		indexCount:  uint32(len(m.Indices)),
		indexFormat: MeshIndexFormat(m),
		bounds:      m.Bounds(),
		groups:      slices.Clone(m.Groups),
	}
	bp := meshStagingPool.Get().(*[]byte)
	staging := m.AppendVertexData((*bp)[:0])
	var err error
	g.vertices, err = create(gpu.BufferDesc{
		Label:    bufferLabel(opts.Label, "vertices"),
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     staging,
		Retained: opts.Retained,
	})
	if err != nil {
		if cap(staging) <= maxPooledStagingBytes {
			*bp = staging[:0]
			meshStagingPool.Put(bp)
		}
		return nil, err
	}
	if m.Indexed() {
		staging = m.AppendIndexData(staging[:0])
		g.indices, err = create(gpu.BufferDesc{
			Label:    bufferLabel(opts.Label, "indices"),
			Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
			Data:     staging,
			Retained: opts.Retained,
		})
		if err != nil {
			if cap(staging) <= maxPooledStagingBytes {
				*bp = staging[:0]
				meshStagingPool.Put(bp)
			}
			_ = g.vertices.Close()
			return nil, err
		}
	}
	if cap(staging) <= maxPooledStagingBytes {
		*bp = staging[:0]
		meshStagingPool.Put(bp)
	}
	return g, nil
}

// VertexBuffer returns the interleaved vertex buffer, laid out as [MeshVertexLayout] describes.
func (g *GPUMesh) VertexBuffer() *gpu.Buffer { return g.vertices }

// IndexBuffer returns the index buffer, or nil for a non-indexed mesh.
func (g *GPUMesh) IndexBuffer() *gpu.Buffer { return g.indices }

// IndexFormat returns the width of the index buffer's entries.
func (g *GPUMesh) IndexFormat() gpu.IndexFormat { return g.indexFormat }

// Indexed reports whether the mesh draws through an index buffer.
func (g *GPUMesh) Indexed() bool { return g.indices != nil }

// VertexCount returns the number of vertices in the vertex buffer.
func (g *GPUMesh) VertexCount() uint32 { return g.vertexCount }

// IndexCount returns the number of indices, or zero for a non-indexed mesh.
func (g *GPUMesh) IndexCount() uint32 { return g.indexCount }

// Triangles returns the number of triangles one draw of the mesh rasterizes.
func (g *GPUMesh) Triangles() uint32 {
	if g.indices != nil {
		return g.indexCount / 3
	}
	return g.vertexCount / 3
}

// Bounds returns the object-space box around the mesh's positions, as [Mesh.Bounds] computed it at upload or the most recent [GPUMesh.UpdateVertices] call.
func (g *GPUMesh) Bounds() math3d.AABB { return g.bounds }

// Groups returns a defensive copy of the draw groups uploaded with the mesh, or nil when none were defined or g is nil.
func (g *GPUMesh) Groups() []MeshGroup {
	if g == nil || len(g.groups) == 0 {
		return nil
	}
	return slices.Clone(g.groups)
}

// UpdateVertices rewrites g's vertex buffer in place from m's positions, normals, and UVs
// and refreshes g's cached object-space bounds without reallocating GPU buffers.
// m must pass [Mesh.Validate] and have the same vertex count as g (g.VertexCount()).
// scratch is reused as the interleaved staging buffer when its capacity is sufficient and is returned for caller reuse.
func (g *GPUMesh) UpdateVertices(dev *gpu.Device, m Mesh, scratch []byte) ([]byte, error) {
	if !g.Valid() {
		return scratch, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
	}
	if dev == nil {
		return scratch, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := m.Validate(); err != nil {
		return scratch, err
	}
	if uint32(len(m.Positions)) != g.vertexCount {
		return scratch, fmt.Errorf("%w: vertex count %d does not match uploaded mesh count %d", ErrInvalidMesh, len(m.Positions), g.vertexCount)
	}
	scratch = m.AppendVertexData(scratch[:0])
	dev.WriteBuffer(g.vertices, 0, scratch)
	g.bounds = m.Bounds()
	return scratch, nil
}

// ByteSize returns the GPU memory the mesh's buffers hold, for [RenderStats] and [Budget] accounting. It is zero for a nil mesh.
func (g *GPUMesh) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	n := g.vertices.Size()
	if g.indices != nil {
		n += g.indices.Size()
	}
	return n
}

// Valid reports whether the mesh's buffers are open and belong to a live device, so it can be drawn.
func (g *GPUMesh) Valid() bool {
	if g == nil || !g.vertices.Valid() {
		return false
	}
	return g.indices == nil || g.indices.Valid()
}

// Bind binds the vertex buffer to slot 0 and, for an indexed mesh, the index buffer to pass, so a caller can issue its own draw (for example an instanced one) after setting a pipeline built with [MeshVertexLayout]. It binds nothing when the mesh is not [GPUMesh.Valid] (nil, closed, its scope disposed, or not retained across a device loss), so check Valid before issuing a draw of your own.
func (g *GPUMesh) Bind(pass *gpu.RenderPass) {
	if !g.Valid() {
		return
	}
	pass.SetVertexBuffer(0, g.vertices, 0)
	if g.indices != nil {
		pass.SetIndexBuffer(g.indices, g.indexFormat, 0)
	}
}

// Draw binds the mesh to pass and draws all of its triangles once. The pass must already have a pipeline whose vertex buffer 0 is [MeshVertexLayout] and whose bind groups are set. When the mesh is not [GPUMesh.Valid] it records nothing, so it never draws with buffers an earlier mesh left bound: NSGo skips binding an invalid buffer but still records the draw (nsgo-dev/nsgo#2253).
func (g *GPUMesh) Draw(pass *gpu.RenderPass) {
	if !g.Valid() {
		return
	}
	g.Bind(pass)
	if g.indices != nil {
		pass.DrawIndexed(g.indexCount, 0, 0)
		return
	}
	pass.Draw(g.vertexCount, 0)
}

// DrawRange binds the mesh to pass and draws a contiguous sub-range of indices (when indexed)
// or vertices (when non-indexed) starting at first for up to count elements. If count exceeds
// the remaining elements from first, it is clamped to the mesh end. Nil pass, invalid mesh,
// zero count, or first at or past the mesh end records nothing.
func (g *GPUMesh) DrawRange(pass *gpu.RenderPass, first, count uint32) {
	if pass == nil || !g.Valid() || count == 0 {
		return
	}
	total := g.vertexCount
	if g.indices != nil {
		total = g.indexCount
	}
	if first >= total {
		return
	}
	if count > total-first {
		count = total - first
	}
	g.Bind(pass)
	if g.indices != nil {
		pass.DrawIndexed(count, first, 0)
		return
	}
	pass.Draw(count, first)
}

// DrawGroup binds the mesh to pass and draws the [MeshGroup] at groupIdx via [GPUMesh.DrawRange].
// Nil pass, invalid mesh, or an out-of-range groupIdx records nothing.
func (g *GPUMesh) DrawGroup(pass *gpu.RenderPass, groupIdx int) {
	if pass == nil || !g.Valid() || groupIdx < 0 || groupIdx >= len(g.groups) {
		return
	}
	grp := g.groups[groupIdx]
	g.DrawRange(pass, grp.Start, grp.Count)
}

// DrawRangeInstanced binds the mesh at slot 0 (and its index buffer when indexed) without
// modifying instance vertex slots, then draws instanceCount instances of the sub-range
// [first, first+count). Count is clamped to the remaining mesh elements. Nil pass, invalid
// mesh, zero count, zero instanceCount, or first at or past the mesh end records nothing.
func (g *GPUMesh) DrawRangeInstanced(pass *gpu.RenderPass, first, count, instanceCount uint32) {
	if pass == nil || !g.Valid() || count == 0 || instanceCount == 0 {
		return
	}
	total := g.vertexCount
	if g.indices != nil {
		total = g.indexCount
	}
	if first >= total {
		return
	}
	if count > total-first {
		count = total - first
	}
	g.Bind(pass)
	if g.indices != nil {
		pass.DrawIndexedInstanced(count, instanceCount, first, 0, 0)
		return
	}
	pass.DrawInstanced(count, instanceCount, first, 0)
}

// DrawGroupInstanced binds the mesh at slot 0 (and its index buffer when indexed) and draws
// instanceCount instances of the [MeshGroup] at groupIdx via [GPUMesh.DrawRangeInstanced].
// Nil pass, invalid mesh, zero instanceCount, or an out-of-range groupIdx records nothing.
func (g *GPUMesh) DrawGroupInstanced(pass *gpu.RenderPass, groupIdx int, instanceCount uint32) {
	if pass == nil || !g.Valid() || groupIdx < 0 || groupIdx >= len(g.groups) || instanceCount == 0 {
		return
	}
	grp := g.groups[groupIdx]
	g.DrawRangeInstanced(pass, grp.Start, grp.Count, instanceCount)
}

// DrawInstanced binds the mesh at slot 0 and an [InstanceBuffer] at slot 1,
// then draws count instances starting at first. The pass must already have a
// pipeline whose vertex layouts are [MeshVertexLayout] and [InstancedMeshLayout].
// Invalid or empty resources record no draw.
func (g *GPUMesh) DrawInstanced(pass *gpu.RenderPass, instances *InstanceBuffer, first, count uint32) {
	if pass == nil || !g.Valid() || instances == nil || !instances.Valid() || count == 0 {
		return
	}
	if first >= instances.count || count > instances.count-first {
		return
	}
	g.Bind(pass)
	pass.SetVertexBuffer(1, instances.buf, 0)
	if g.indices != nil {
		pass.DrawIndexedInstanced(g.indexCount, count, 0, 0, first)
		return
	}
	pass.DrawInstanced(g.vertexCount, count, 0, first)
}

// DrawIndirect binds a non-indexed mesh at slot 0 and records a
// [gpu.RenderPass.DrawIndirect] reading four little-endian uint32 arguments
// (vertexCount, instanceCount, firstVertex, firstInstance; 16 bytes) from
// indirectBuf at byte offset. It validates that pass and indirectBuf are live
// with [gpu.UsageIndirect], g is valid and non-indexed, and offset is 4-byte
// aligned with at least 16 bytes remaining before mutating pass bindings.
func (g *GPUMesh) DrawIndirect(pass *gpu.RenderPass, indirectBuf *gpu.Buffer, offset uint64) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
	}
	if g.Indexed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: DrawIndirect requires a non-indexed GPUMesh; use DrawIndexedIndirect"}
	}
	if err := g.validateIndirectArg(indirectBuf, offset, 16, "DrawIndirect"); err != nil {
		return err
	}
	g.Bind(pass)
	return pass.DrawIndirect(indirectBuf, offset)
}

// DrawIndexedIndirect binds an indexed mesh (vertex buffer at slot 0 and index
// buffer) and records a [gpu.RenderPass.DrawIndexedIndirect] reading five
// little-endian 32-bit arguments (indexCount, instanceCount, firstIndex,
// baseVertex, firstInstance; 20 bytes) from indirectBuf at byte offset. It
// validates that pass and indirectBuf are live with [gpu.UsageIndirect], g is
// valid and indexed, and offset is 4-byte aligned with at least 20 bytes
// remaining before mutating pass bindings.
func (g *GPUMesh) DrawIndexedIndirect(pass *gpu.RenderPass, indirectBuf *gpu.Buffer, offset uint64) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
	}
	if !g.Indexed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: DrawIndexedIndirect requires an indexed GPUMesh; use DrawIndirect"}
	}
	if err := g.validateIndirectArg(indirectBuf, offset, 20, "DrawIndexedIndirect"); err != nil {
		return err
	}
	g.Bind(pass)
	return pass.DrawIndexedIndirect(indirectBuf, offset)
}

// DrawInstancedIndirect binds g at vertex slot 0 (and its index buffer when
// indexed), binds instances (which must carry [gpu.UsageVertex]) at vertex
// slot 1 starting at instanceOffset bytes, and submits either
// [GPUMesh.DrawIndexedIndirect] or [GPUMesh.DrawIndirect] from indirectBuf
// (which must carry [gpu.UsageIndirect]) at indirectOffset.
func (g *GPUMesh) DrawInstancedIndirect(pass *gpu.RenderPass, instances *gpu.Buffer, instanceOffset uint64, indirectBuf *gpu.Buffer, indirectOffset uint64) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
	}
	if instances == nil || !instances.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: DrawInstancedIndirect requires a valid instance buffer"}
	}
	if instances.Usage()&gpu.UsageVertex == 0 {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: DrawInstancedIndirect instance buffer lacks UsageVertex"}
	}
	if instanceOffset%4 != 0 || instanceOffset > instances.Size() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: DrawInstancedIndirect instance offset must be 4-byte aligned and within buffer bounds"}
	}
	if g.Indexed() {
		if err := g.validateIndirectArg(indirectBuf, indirectOffset, 20, "DrawIndexedIndirect"); err != nil {
			return err
		}
		g.Bind(pass)
		pass.SetVertexBuffer(1, instances, instanceOffset)
		return pass.DrawIndexedIndirect(indirectBuf, indirectOffset)
	}
	if err := g.validateIndirectArg(indirectBuf, indirectOffset, 16, "DrawIndirect"); err != nil {
		return err
	}
	g.Bind(pass)
	pass.SetVertexBuffer(1, instances, instanceOffset)
	return pass.DrawIndirect(indirectBuf, indirectOffset)
}

func (g *GPUMesh) validateIndirectArg(indirectBuf *gpu.Buffer, offset, argSize uint64, name string) error {
	if indirectBuf == nil || !indirectBuf.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: %s requires a valid indirect buffer", name)}
	}
	if indirectBuf.Usage()&gpu.UsageIndirect == 0 {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: %s buffer lacks UsageIndirect", name)}
	}
	if offset%4 != 0 || offset > indirectBuf.Size() || indirectBuf.Size()-offset < argSize {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: %s offset must be 4-byte aligned with at least %d bytes remaining", name, argSize)}
	}
	return nil
}

// Close releases the mesh's buffers now instead of when their scope is disposed. It is safe to call more than once.
func (g *GPUMesh) Close() error {
	if g == nil {
		return nil
	}
	untrackGPUResource(g.vbTrackID)
	untrackGPUResource(g.ibTrackID)
	g.vbTrackID = 0
	g.ibTrackID = 0
	err := g.vertices.Close()
	if g.indices != nil {
		err = errors.Join(err, g.indices.Close())
	}
	return err
}

func bufferLabel(label, kind string) string {
	if label == "" {
		return "mesh " + kind
	}
	return label + " " + kind
}

func grow(dst []byte, n int) []byte {
	if cap(dst)-len(dst) < n {
		next := make([]byte, len(dst), len(dst)+n)
		copy(next, dst)
		dst = next
	}
	return dst[:len(dst)+n]
}

func putVec3(b []byte, v math3d.Vec3) {
	binary.LittleEndian.PutUint32(b[0:], math.Float32bits(v.X))
	binary.LittleEndian.PutUint32(b[4:], math.Float32bits(v.Y))
	binary.LittleEndian.PutUint32(b[8:], math.Float32bits(v.Z))
}

func finite(f float32) bool { return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0) }

func finite3(v math3d.Vec3) bool { return finite(v.X) && finite(v.Y) && finite(v.Z) }
