package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidBatchedMesh is wrapped by validation and lifecycle errors returned
// by [NewBatchedMesh] and [BatchedMesh].
var ErrInvalidBatchedMesh = errors.New("render3d: invalid batched mesh")

const (
	batchedMeshResourceOwner   = "batched_mesh"
	defaultBatchedMaxVertices  = 4096
	defaultBatchedMaxIndices   = 12288
	defaultBatchedMaxInstances = 256
	batchedMeshUnframedRetire  = 8
)

// BatchedMeshOptions configures [NewBatchedMesh].
type BatchedMeshOptions struct {
	// Label prefixes debug labels on GPU buffers and render3d.Resources() entries.
	Label string
	// MaxVertices is the initial vertex arena capacity in vertices (default 4096).
	// The arena grows dynamically when additional geometries exceed capacity.
	MaxVertices int
	// MaxIndices is the initial index arena capacity in indices (default 12288).
	// The arena grows dynamically when additional geometries exceed capacity.
	MaxIndices int
	// MaxInstances is the initial instance capacity (default 256).
	// The instance buffer grows dynamically when visible instances exceed capacity.
	MaxInstances int
	// IndexFormat selects the initial index arena width: gpu.IndexUint16 (the
	// zero value and compact default) or gpu.IndexUint32. When gpu.IndexUint16
	// is active and a geometry exceeds 65535 vertices, the arena automatically
	// promotes to gpu.IndexUint32 without rebuilding caller state.
	IndexFormat gpu.IndexFormat
	// Retained opts allocated GPU buffers into automatic restoration across device loss.
	Retained bool
}

type arenaSpan struct {
	start uint32
	count uint32
}

type arenaAllocator struct {
	used uint32
	free []arenaSpan
}

func (a *arenaAllocator) alloc(n uint32) (uint32, bool) {
	if n == 0 {
		return 0, true
	}
	for i := range a.free {
		if a.free[i].count >= n {
			start := a.free[i].start
			if a.free[i].count == n {
				copy(a.free[i:], a.free[i+1:])
				a.free = a.free[:len(a.free)-1]
			} else {
				a.free[i].start += n
				a.free[i].count -= n
			}
			return start, true
		}
	}
	if n > math.MaxUint32-a.used {
		return 0, false
	}
	start := a.used
	a.used += n
	return start, true
}

func (a *arenaAllocator) freeSpan(start, count uint32) {
	if count == 0 {
		return
	}
	// Insert in sorted order by start and coalesce with neighbors.
	idx := len(a.free)
	for i := range a.free {
		if start < a.free[i].start {
			idx = i
			break
		}
	}
	a.free = append(a.free, arenaSpan{})
	copy(a.free[idx+1:], a.free[idx:])
	a.free[idx] = arenaSpan{start: start, count: count}

	// Merge with next span if adjacent.
	if idx+1 < len(a.free) && a.free[idx].start+a.free[idx].count == a.free[idx+1].start {
		a.free[idx].count += a.free[idx+1].count
		copy(a.free[idx+1:], a.free[idx+2:])
		a.free = a.free[:len(a.free)-1]
	}
	// Merge with previous span if adjacent.
	if idx > 0 && a.free[idx-1].start+a.free[idx-1].count == a.free[idx].start {
		a.free[idx-1].count += a.free[idx].count
		copy(a.free[idx:], a.free[idx+1:])
		a.free = a.free[:len(a.free)-1]
	}
	// Reclaim trailing free space back into high-water mark.
	if n := len(a.free); n > 0 && a.free[n-1].start+a.free[n-1].count == a.used {
		a.used = a.free[n-1].start
		a.free = a.free[:n-1]
	}
}

type batchedGeometry struct {
	active      bool
	vertexStart uint32
	vertexCount uint32
	vertexAlloc uint32
	indexStart  uint32
	indexCount  uint32
	indexAlloc  uint32
	bounds      math3d.AABB
}

type batchedInstance struct {
	active  bool
	visible bool
	geomID  int
	matrix  math3d.Mat4
	color   [4]float32
	custom  [4]float32
}

type batchedDrawRange struct {
	geomID        int
	firstInstance uint32
	instanceCount uint32
	mirrored      bool
}

// BatchedMesh packs multiple distinct geometries sharing a material and vertex
// layout ([MeshVertexLayout] at slot 0 and [InstancedMeshLayout] at slot 1) into
// shared growable vertex and index arenas paired with a dynamic [InstanceBuffer].
//
// Individual instances can move, recolor, carry custom vec4 data, toggle
// visibility, or be added and deleted dynamically without rebuilding the
// geometry arenas. Calling [BatchedMesh.Prepare] or [BatchedMesh.CullFrustum]
// frustum-culls visible active instances using their transformed geometry AABBs,
// compacts surviving instances grouped by geometry and winding sign (normal
// front-CCW before mirrored front-CW), and emits one indexed instanced draw per
// visible geometry via [BatchedMesh.DrawPrepared] or [BatchedMesh.Draw].
//
// Call [BatchedMesh.BeginFrame] once per frame (after the previous frame's
// command encoder has been submitted) to release GPU buffers retired by arena or
// instance-buffer growth. Use BatchedMesh from the engine goroutine, like the
// [gpu.Device] it came from.
type BatchedMesh struct {
	cx       *core.Scope
	dev      *gpu.Device
	label    string
	retained bool
	closed   bool

	indexFormat gpu.IndexFormat
	vb          *gpu.Buffer
	vbScope     *core.Scope
	vbTrackID   uint64
	vbCap       int // in vertices
	vbAlloc     arenaAllocator
	vbShadow    []byte

	ib        *gpu.Buffer
	ibScope   *core.Scope
	ibTrackID uint64
	ibCap     int // in indices
	ibAlloc   arenaAllocator
	ibShadow  []byte

	instBuf         *InstanceBuffer
	retiredInstBufs []*InstanceBuffer
	retired         []retiredInstanceBuf
	instCursor      int
	lastBaseInst    uint32
	frameStarted    bool

	geoms       []batchedGeometry
	freeGeoms   []int
	activeGeoms int

	instances   []batchedInstance
	freeInsts   []int
	activeInsts int

	// Reusable culling and upload scratch (zero steady-state allocations).
	vertStaging       []byte
	idxStaging        []byte
	geomCounts        []uint32
	geomCursor        []uint32
	visibleList       []int
	visibleBucket     []int
	drawRanges        []batchedDrawRange
	instScratch       []byte
	lastUploaded      []byte
	lastUploadedValid bool
	lastVisibleCount  int
	lastMirroredCount int
	hasPrepared       bool
}

// NewBatchedMesh allocates a [BatchedMesh] with growable vertex, index, and
// instance buffers scoped to cx on dev.
func NewBatchedMesh(cx *core.Scope, dev *gpu.Device, opts BatchedMeshOptions) (*BatchedMesh, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidBatchedMesh)
	}
	idxFmt := opts.IndexFormat
	if idxFmt != gpu.IndexUint16 && idxFmt != gpu.IndexUint32 {
		return nil, fmt.Errorf("%w: unsupported index format %d", ErrInvalidBatchedMesh, idxFmt)
	}
	maxVerts := opts.MaxVertices
	if maxVerts <= 0 {
		maxVerts = defaultBatchedMaxVertices
	}
	maxIndices := opts.MaxIndices
	if maxIndices <= 0 {
		maxIndices = defaultBatchedMaxIndices
	}
	if idxFmt == gpu.IndexUint16 && maxIndices%2 != 0 {
		maxIndices++
	}
	maxInsts := opts.MaxInstances
	if maxInsts <= 0 {
		maxInsts = defaultBatchedMaxInstances
	}
	label := opts.Label
	if label == "" {
		label = "render3d.batched_mesh"
	}

	if maxVerts > math.MaxInt/MeshVertexStride || maxVerts > math.MaxInt32 {
		return nil, fmt.Errorf("%w: initial vertex capacity %d overflows arena bounds", ErrInvalidBatchedMesh, maxVerts)
	}
	elemBytes := indexFormatBytes(idxFmt)
	if maxIndices > math.MaxInt/int(elemBytes) {
		return nil, fmt.Errorf("%w: initial index capacity %d overflows arena bounds", ErrInvalidBatchedMesh, maxIndices)
	}
	vbBytes := uint64(maxVerts) * MeshVertexStride
	ibBytes := uint64(maxIndices) * elemBytes
	if lim := dev.Limits().MaxBufferSize; lim > 0 {
		if vbBytes > lim {
			return nil, fmt.Errorf("%w: initial vertex arena size %d exceeds MaxBufferSize %d", ErrInvalidBatchedMesh, vbBytes, lim)
		}
		if ibBytes > lim {
			return nil, fmt.Errorf("%w: initial index arena size %d exceeds MaxBufferSize %d", ErrInvalidBatchedMesh, ibBytes, lim)
		}
	}

	b := &BatchedMesh{
		cx:          cx,
		dev:         dev,
		label:       label,
		retained:    opts.Retained,
		indexFormat: idxFmt,
		vbCap:       maxVerts,
		ibCap:       maxIndices,
	}

	var err error
	b.vb, b.vbScope, b.vbTrackID, err = b.createArenaBuffer(label+".vertices", vbBytes, gpu.UsageVertex|gpu.UsageCopyDst)
	if err != nil {
		return nil, err
	}
	b.ib, b.ibScope, b.ibTrackID, err = b.createArenaBuffer(label+".indices", ibBytes, gpu.UsageIndex|gpu.UsageCopyDst)
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	b.instBuf, err = NewInstanceBuffer(cx, dev, InstanceBufferOptions{
		Label:    label + ".instances",
		Capacity: maxInsts,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	return b, nil
}

func indexFormatBytes(f gpu.IndexFormat) uint64 {
	if f == gpu.IndexUint16 {
		return 2
	}
	return 4
}

func (b *BatchedMesh) createArenaBuffer(label string, size uint64, usage gpu.BufferUsage) (*gpu.Buffer, *core.Scope, uint64, error) {
	if lim := b.dev.Limits().MaxBufferSize; lim > 0 && size > lim {
		return nil, nil, 0, fmt.Errorf("%w: arena buffer size %d exceeds MaxBufferSize %d", ErrInvalidBatchedMesh, size, lim)
	}
	sc := ownedChildScope(b.cx)
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(sc, func() {
		buf, err = b.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    label,
			Size:     size,
			Usage:    usage,
			Retained: b.retained,
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(sc, GPUResource{
			Label: label,
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: batchedMeshResourceOwner,
		})
	})
	if err != nil {
		if sc != nil {
			sc.Dispose()
		}
		return nil, nil, 0, err
	}
	return buf, sc, trackID, nil
}

func (b *BatchedMesh) checkOpen() error {
	if b == nil || b.closed {
		return fmt.Errorf("%w: batched mesh is nil or closed", ErrInvalidBatchedMesh)
	}
	if b.dev == nil || b.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if b.cx != nil && b.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidBatchedMesh)
	}
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: batched mesh GPU buffers are not valid"}
	}
	return nil
}

// Valid reports whether b is open and all of its GPU buffers are live.
func (b *BatchedMesh) Valid() bool {
	if b == nil || b.closed || b.dev == nil || b.dev.IsLost() {
		return false
	}
	if b.cx != nil && b.cx.Disposed() {
		return false
	}
	return b.vb != nil && b.vb.Valid() && b.ib != nil && b.ib.Valid() && b.instBuf != nil && b.instBuf.Valid()
}

func (b *BatchedMesh) alignedIndexCount(n uint32) uint32 {
	if b.indexFormat == gpu.IndexUint16 && n%2 != 0 {
		return n + 1
	}
	return n
}

func (b *BatchedMesh) validateGeometryMesh(mesh *mesh3d.Mesh) error {
	if mesh == nil {
		return fmt.Errorf("%w: nil mesh", ErrInvalidBatchedMesh)
	}
	if err := mesh.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidBatchedMesh, err)
	}
	if len(mesh.Positions) > math.MaxInt32 {
		return fmt.Errorf("%w: vertex count %d exceeds int32 baseVertex range", ErrInvalidBatchedMesh, len(mesh.Positions))
	}
	return nil
}

func (b *BatchedMesh) encodeIndices(mesh *mesh3d.Mesh) (idxCount, idxAlloc uint32, raw []byte) {
	if mesh.Indexed() {
		idxCount = uint32(len(mesh.Indices))
	} else {
		idxCount = uint32(len(mesh.Positions))
	}
	idxAlloc = b.alignedIndexCount(idxCount)
	elemBytes := int(indexFormatBytes(b.indexFormat))
	byteLen := int(idxAlloc) * elemBytes
	b.idxStaging = grow(b.idxStaging[:0], byteLen)
	out := b.idxStaging[:byteLen]
	if b.indexFormat == gpu.IndexUint32 {
		if mesh.Indexed() {
			for i, idx := range mesh.Indices {
				binary.LittleEndian.PutUint32(out[i*4:], idx)
			}
		} else {
			for i := range idxCount {
				binary.LittleEndian.PutUint32(out[int(i)*4:], i)
			}
		}
		return idxCount, idxAlloc, out
	}
	if mesh.Indexed() {
		for i, idx := range mesh.Indices {
			binary.LittleEndian.PutUint16(out[i*2:], uint16(idx))
		}
	} else {
		for i := range idxCount {
			binary.LittleEndian.PutUint16(out[int(i)*2:], uint16(i))
		}
	}
	clear(out[int(idxCount)*2:])
	return idxCount, idxAlloc, out
}

// promoteIndexArena32 upgrades an IndexUint16 index arena to IndexUint32
// transactionally, sizing the 32-bit buffer to at least minCap indices in a
// single allocation, preserving every active geometry's index range, and
// retiring the previous 16-bit GPU buffer until BeginFrame/Close.
func (b *BatchedMesh) promoteIndexArena32(minCap int) error {
	if b.indexFormat == gpu.IndexUint32 {
		return nil
	}
	const maxIdxCap = math.MaxInt / 4
	usedIndices := int(b.ibAlloc.used)
	want := max(b.ibCap, usedIndices, minCap)
	if want > maxIdxCap {
		return fmt.Errorf("%w: promoted index arena capacity %d overflows byte size", ErrInvalidBatchedMesh, want)
	}
	newCap := b.ibCap
	if want > newCap {
		if newCap > maxIdxCap/2 {
			newCap = maxIdxCap
		} else {
			newCap *= 2
		}
		if newCap < want {
			newCap = want
		}
		if lim := b.dev.Limits().MaxBufferSize; lim > 0 {
			limCap := int(min(lim/4, uint64(maxIdxCap)))
			if want > limCap {
				return fmt.Errorf("%w: promoted index arena size %d exceeds MaxBufferSize %d", ErrInvalidBatchedMesh, uint64(want)*4, lim)
			}
			if newCap > limCap {
				newCap = limCap
			}
		}
	}
	newBytes := uint64(newCap) * 4
	nextBuf, nextScope, nextTrackID, err := b.createArenaBuffer(b.label+".indices", newBytes, gpu.UsageIndex|gpu.UsageCopyDst)
	if err != nil {
		return err
	}
	newShadow := make([]byte, usedIndices*4)
	for i := range usedIndices {
		off16 := i * 2
		var idx uint32
		if off16+2 <= len(b.ibShadow) {
			idx = uint32(binary.LittleEndian.Uint16(b.ibShadow[off16:]))
		}
		binary.LittleEndian.PutUint32(newShadow[i*4:], idx)
	}
	if len(newShadow) > 0 {
		b.dev.WriteBuffer(nextBuf, 0, newShadow)
	}
	b.retired = append(b.retired, retiredInstanceBuf{buf: b.ib, scope: b.ibScope, trackID: b.ibTrackID})
	b.ib = nextBuf
	b.ibScope = nextScope
	b.ibTrackID = nextTrackID
	b.ibCap = newCap
	b.ibShadow = newShadow
	b.indexFormat = gpu.IndexUint32
	return nil
}

func (b *BatchedMesh) ensureVertexCapacity(needVerts uint32) (grew bool, err error) {
	const maxVertCap = min(math.MaxInt32, math.MaxInt/MeshVertexStride)
	if uint64(needVerts) > maxVertCap {
		return false, fmt.Errorf("%w: vertex arena size %d exceeds int32 baseVertex limit", ErrInvalidBatchedMesh, needVerts)
	}
	if int(needVerts) <= b.vbCap {
		return false, nil
	}
	var newCap int
	if b.vbCap > maxVertCap/2 {
		newCap = maxVertCap
	} else {
		newCap = b.vbCap * 2
	}
	if newCap < int(needVerts) {
		newCap = int(needVerts)
	}
	if lim := b.dev.Limits().MaxBufferSize; lim > 0 {
		limCap := int(min(lim/MeshVertexStride, uint64(maxVertCap)))
		if int(needVerts) > limCap {
			return false, fmt.Errorf("%w: vertex arena size %d exceeds MaxBufferSize %d", ErrInvalidBatchedMesh, uint64(needVerts)*MeshVertexStride, lim)
		}
		if newCap > limCap {
			newCap = limCap
		}
	}
	nextBuf, nextScope, nextTrackID, err := b.createArenaBuffer(b.label+".vertices", uint64(newCap)*MeshVertexStride, gpu.UsageVertex|gpu.UsageCopyDst)
	if err != nil {
		return false, err
	}
	b.retired = append(b.retired, retiredInstanceBuf{buf: b.vb, scope: b.vbScope, trackID: b.vbTrackID})
	b.vb = nextBuf
	b.vbScope = nextScope
	b.vbTrackID = nextTrackID
	b.vbCap = newCap
	return true, nil
}

func (b *BatchedMesh) ensureIndexCapacity(needIndices uint32) (grew bool, err error) {
	elemBytes := indexFormatBytes(b.indexFormat)
	maxIdxCap := math.MaxInt / int(elemBytes)
	if uint64(needIndices) > uint64(maxIdxCap) {
		return false, fmt.Errorf("%w: index arena size %d overflows byte size", ErrInvalidBatchedMesh, needIndices)
	}
	if int(needIndices) <= b.ibCap {
		return false, nil
	}
	var newCap int
	if b.ibCap > maxIdxCap/2 {
		newCap = maxIdxCap
	} else {
		newCap = b.ibCap * 2
	}
	if newCap < int(needIndices) {
		newCap = int(needIndices)
	}
	if b.indexFormat == gpu.IndexUint16 && newCap%2 != 0 && newCap < maxIdxCap {
		newCap++
	}
	if lim := b.dev.Limits().MaxBufferSize; lim > 0 {
		limCap := int(min(lim/elemBytes, uint64(maxIdxCap)))
		if b.indexFormat == gpu.IndexUint16 && limCap%2 != 0 {
			limCap--
		}
		if int(needIndices) > limCap {
			return false, fmt.Errorf("%w: index arena size %d exceeds MaxBufferSize %d", ErrInvalidBatchedMesh, uint64(needIndices)*elemBytes, lim)
		}
		if newCap > limCap {
			newCap = limCap
		}
	}
	nextBuf, nextScope, nextTrackID, err := b.createArenaBuffer(b.label+".indices", uint64(newCap)*elemBytes, gpu.UsageIndex|gpu.UsageCopyDst)
	if err != nil {
		return false, err
	}
	b.retired = append(b.retired, retiredInstanceBuf{buf: b.ib, scope: b.ibScope, trackID: b.ibTrackID})
	b.ib = nextBuf
	b.ibScope = nextScope
	b.ibTrackID = nextTrackID
	b.ibCap = newCap
	return true, nil
}

func writeShadowBytes(shadow []byte, byteOff int, data []byte) []byte {
	end := byteOff + len(data)
	if end > len(shadow) {
		if end <= cap(shadow) {
			oldLen := len(shadow)
			shadow = shadow[:end]
			if byteOff > oldLen {
				clear(shadow[oldLen:byteOff])
			}
		} else {
			newCap := cap(shadow) * 2
			if newCap < end {
				newCap = end
			}
			next := make([]byte, end, newCap)
			copy(next, shadow)
			shadow = next
		}
	}
	copy(shadow[byteOff:end], data)
	return shadow
}

func (b *BatchedMesh) writeGeometrySpans(vStart, iStart uint32, vBytes, iBytes []byte) error {
	needVerts := b.vbAlloc.used
	needIndices := b.ibAlloc.used
	vGrew, err := b.ensureVertexCapacity(needVerts)
	if err != nil {
		return err
	}
	iGrew, err := b.ensureIndexCapacity(needIndices)
	if err != nil {
		// If VB already grew above, upload its existing shadow so it stays consistent.
		if vGrew && len(b.vbShadow) > 0 {
			b.dev.WriteBuffer(b.vb, 0, b.vbShadow)
		}
		return err
	}

	vOff := int(vStart) * MeshVertexStride
	b.vbShadow = writeShadowBytes(b.vbShadow, vOff, vBytes)
	if vGrew {
		b.dev.WriteBuffer(b.vb, 0, b.vbShadow)
	} else {
		b.dev.WriteBuffer(b.vb, uint64(vOff), vBytes)
	}

	elemBytes := int(indexFormatBytes(b.indexFormat))
	iOff := int(iStart) * elemBytes
	b.ibShadow = writeShadowBytes(b.ibShadow, iOff, iBytes)
	if iGrew {
		b.dev.WriteBuffer(b.ib, 0, b.ibShadow)
	} else {
		b.dev.WriteBuffer(b.ib, uint64(iOff), iBytes)
	}
	return nil
}

// AddGeometry validates mesh, uploads its vertices and indices into b's shared
// arenas without rebuilding unaffected geometries, and returns its geometry ID.
// Non-indexed meshes are automatically assigned sequential local indices so all
// geometries draw through a single indexed arena.
func (b *BatchedMesh) AddGeometry(mesh *mesh3d.Mesh) (int, error) {
	if err := b.checkOpen(); err != nil {
		return -1, err
	}
	if err := b.validateGeometryMesh(mesh); err != nil {
		return -1, err
	}
	if b.indexFormat == gpu.IndexUint16 && mesh.Uses32BitIndices() {
		idxNeed := len(mesh.Positions)
		if mesh.Indexed() {
			idxNeed = len(mesh.Indices)
		}
		if err := b.promoteIndexArena32(int(b.ibAlloc.used) + idxNeed); err != nil {
			return -1, err
		}
	}

	vCount := uint32(len(mesh.Positions))
	b.vertStaging = mesh.AppendVertexData(b.vertStaging[:0])
	iCount, iAlloc, iBytes := b.encodeIndices(mesh)

	vStart, ok := b.vbAlloc.alloc(vCount)
	if !ok || uint64(vStart) > math.MaxInt32 {
		if ok {
			b.vbAlloc.freeSpan(vStart, vCount)
		}
		return -1, fmt.Errorf("%w: vertex base offset overflows int32 baseVertex range", ErrInvalidBatchedMesh)
	}
	iStart, ok := b.ibAlloc.alloc(iAlloc)
	if !ok {
		b.vbAlloc.freeSpan(vStart, vCount)
		return -1, fmt.Errorf("%w: index arena offset overflows uint32 range", ErrInvalidBatchedMesh)
	}
	if err := b.writeGeometrySpans(vStart, iStart, b.vertStaging, iBytes); err != nil {
		b.vbAlloc.freeSpan(vStart, vCount)
		b.ibAlloc.freeSpan(iStart, iAlloc)
		return -1, err
	}

	g := batchedGeometry{
		active:      true,
		vertexStart: vStart,
		vertexCount: vCount,
		vertexAlloc: vCount,
		indexStart:  iStart,
		indexCount:  iCount,
		indexAlloc:  iAlloc,
		bounds:      mesh.Bounds(),
	}
	var geomID int
	if n := len(b.freeGeoms); n > 0 {
		geomID = b.freeGeoms[n-1]
		b.freeGeoms = b.freeGeoms[:n-1]
		b.geoms[geomID] = g
	} else {
		geomID = len(b.geoms)
		b.geoms = append(b.geoms, g)
	}
	b.activeGeoms++
	return geomID, nil
}

// SetGeometryAt replaces the mesh data of active geometry geomID. When the new
// vertex and index counts fit inside the existing arena spans, it overwrites
// them in place (returning any unused tail to the free list); otherwise it
// relocates only the spans that grew without disturbing other geometries or
// existing instances referencing geomID.
func (b *BatchedMesh) SetGeometryAt(geomID int, mesh *mesh3d.Mesh) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if geomID < 0 || geomID >= len(b.geoms) || !b.geoms[geomID].active {
		return fmt.Errorf("%w: geometry %d is not active", ErrInvalidBatchedMesh, geomID)
	}
	if err := b.validateGeometryMesh(mesh); err != nil {
		return err
	}
	if b.indexFormat == gpu.IndexUint16 && mesh.Uses32BitIndices() {
		idxNeed := len(mesh.Positions)
		if mesh.Indexed() {
			idxNeed = len(mesh.Indices)
		}
		if err := b.promoteIndexArena32(int(b.ibAlloc.used) + idxNeed); err != nil {
			return err
		}
	}

	old := b.geoms[geomID]
	vCount := uint32(len(mesh.Positions))
	b.vertStaging = mesh.AppendVertexData(b.vertStaging[:0])
	iCount, iAlloc, iBytes := b.encodeIndices(mesh)

	vStart := old.vertexStart
	vRelocated := false
	if vCount > old.vertexAlloc {
		var ok bool
		vStart, ok = b.vbAlloc.alloc(vCount)
		if !ok || uint64(vStart) > math.MaxInt32 {
			if ok {
				b.vbAlloc.freeSpan(vStart, vCount)
			}
			return fmt.Errorf("%w: vertex base offset overflows int32 baseVertex range", ErrInvalidBatchedMesh)
		}
		vRelocated = true
	}

	iStart := old.indexStart
	iRelocated := false
	if iAlloc > old.indexAlloc {
		var ok bool
		iStart, ok = b.ibAlloc.alloc(iAlloc)
		if !ok {
			if vRelocated {
				b.vbAlloc.freeSpan(vStart, vCount)
			}
			return fmt.Errorf("%w: index arena offset overflows uint32 range", ErrInvalidBatchedMesh)
		}
		iRelocated = true
	}

	if err := b.writeGeometrySpans(vStart, iStart, b.vertStaging, iBytes); err != nil {
		if vRelocated {
			b.vbAlloc.freeSpan(vStart, vCount)
		}
		if iRelocated {
			b.ibAlloc.freeSpan(iStart, iAlloc)
		}
		return err
	}

	if vRelocated {
		b.vbAlloc.freeSpan(old.vertexStart, old.vertexAlloc)
	} else if old.vertexAlloc > vCount {
		b.vbAlloc.freeSpan(old.vertexStart+vCount, old.vertexAlloc-vCount)
	}

	if iRelocated {
		b.ibAlloc.freeSpan(old.indexStart, old.indexAlloc)
	} else if old.indexAlloc > iAlloc {
		b.ibAlloc.freeSpan(old.indexStart+iAlloc, old.indexAlloc-iAlloc)
	}

	b.geoms[geomID] = batchedGeometry{
		active:      true,
		vertexStart: vStart,
		vertexCount: vCount,
		vertexAlloc: vCount,
		indexStart:  iStart,
		indexCount:  iCount,
		indexAlloc:  iAlloc,
		bounds:      mesh.Bounds(),
	}
	return nil
}

// DeleteGeometry frees the vertex and index arena spans belonging to geomID,
// marks geomID inactive, and deterministically invalidates every active instance
// that referenced geomID.
func (b *BatchedMesh) DeleteGeometry(geomID int) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if geomID < 0 || geomID >= len(b.geoms) || !b.geoms[geomID].active {
		return fmt.Errorf("%w: geometry %d is not active", ErrInvalidBatchedMesh, geomID)
	}
	g := b.geoms[geomID]
	b.vbAlloc.freeSpan(g.vertexStart, g.vertexAlloc)
	b.ibAlloc.freeSpan(g.indexStart, g.indexAlloc)
	b.geoms[geomID] = batchedGeometry{}
	b.freeGeoms = append(b.freeGeoms, geomID)
	b.activeGeoms--

	for i := range b.instances {
		if b.instances[i].active && b.instances[i].geomID == geomID {
			b.instances[i] = batchedInstance{}
			b.freeInsts = append(b.freeInsts, i)
			b.activeInsts--
		}
	}
	b.lastUploadedValid = false
	b.hasPrepared = false
	return nil
}

// GeometryCount returns the number of active geometries stored in b.
func (b *BatchedMesh) GeometryCount() int {
	if b == nil {
		return 0
	}
	return b.activeGeoms
}

// GeometryBounds returns the object-space AABB of active geometry geomID.
func (b *BatchedMesh) GeometryBounds(geomID int) (math3d.AABB, bool) {
	if b == nil || geomID < 0 || geomID >= len(b.geoms) || !b.geoms[geomID].active {
		return math3d.AABBEmpty(), false
	}
	return b.geoms[geomID].bounds, true
}

// AddInstance creates a new visible instance referencing active geometry geomID
// with an identity model matrix, opaque white color, and zero custom data.
func (b *BatchedMesh) AddInstance(geomID int) (int, error) {
	if err := b.checkOpen(); err != nil {
		return -1, err
	}
	if geomID < 0 || geomID >= len(b.geoms) || !b.geoms[geomID].active {
		return -1, fmt.Errorf("%w: geometry %d is not active", ErrInvalidBatchedMesh, geomID)
	}
	inst := batchedInstance{
		active:  true,
		visible: true,
		geomID:  geomID,
		matrix:  math3d.Mat4Identity(),
		color:   [4]float32{1, 1, 1, 1},
	}
	var instID int
	if n := len(b.freeInsts); n > 0 {
		instID = b.freeInsts[n-1]
		b.freeInsts = b.freeInsts[:n-1]
		b.instances[instID] = inst
	} else {
		instID = len(b.instances)
		b.instances = append(b.instances, inst)
	}
	b.activeInsts++
	return instID, nil
}

// DeleteInstance marks instanceID inactive and reclaims its slot for future
// [BatchedMesh.AddInstance] calls.
func (b *BatchedMesh) DeleteInstance(instanceID int) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if instanceID < 0 || instanceID >= len(b.instances) || !b.instances[instanceID].active {
		return fmt.Errorf("%w: instance %d is not active", ErrInvalidBatchedMesh, instanceID)
	}
	b.instances[instanceID] = batchedInstance{}
	b.freeInsts = append(b.freeInsts, instanceID)
	b.activeInsts--
	return nil
}

// SetMatrixAt sets the world transform of active instance instanceID.
func (b *BatchedMesh) SetMatrixAt(instanceID int, m math3d.Mat4) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if instanceID < 0 || instanceID >= len(b.instances) || !b.instances[instanceID].active {
		return fmt.Errorf("%w: instance %d is not active", ErrInvalidBatchedMesh, instanceID)
	}
	if !mat4Finite(m) {
		return fmt.Errorf("%w: instance %d matrix contains non-finite value", ErrInvalidBatchedMesh, instanceID)
	}
	b.instances[instanceID].matrix = m
	return nil
}

// SetColorAt sets the normalized RGBA color of active instance instanceID.
func (b *BatchedMesh) SetColorAt(instanceID int, c [4]float32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if instanceID < 0 || instanceID >= len(b.instances) || !b.instances[instanceID].active {
		return fmt.Errorf("%w: instance %d is not active", ErrInvalidBatchedMesh, instanceID)
	}
	if !finite(c[0]) || !finite(c[1]) || !finite(c[2]) || !finite(c[3]) {
		return fmt.Errorf("%w: instance %d color contains non-finite value", ErrInvalidBatchedMesh, instanceID)
	}
	b.instances[instanceID].color = c
	return nil
}

// SetCustomAt sets the per-instance custom vec4 payload of active instance instanceID.
func (b *BatchedMesh) SetCustomAt(instanceID int, custom [4]float32) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if instanceID < 0 || instanceID >= len(b.instances) || !b.instances[instanceID].active {
		return fmt.Errorf("%w: instance %d is not active", ErrInvalidBatchedMesh, instanceID)
	}
	if !finite(custom[0]) || !finite(custom[1]) || !finite(custom[2]) || !finite(custom[3]) {
		return fmt.Errorf("%w: instance %d custom data contains non-finite value", ErrInvalidBatchedMesh, instanceID)
	}
	b.instances[instanceID].custom = custom
	return nil
}

// SetVisibleAt toggles visibility for active instance instanceID.
func (b *BatchedMesh) SetVisibleAt(instanceID int, visible bool) error {
	if err := b.checkOpen(); err != nil {
		return err
	}
	if instanceID < 0 || instanceID >= len(b.instances) || !b.instances[instanceID].active {
		return fmt.Errorf("%w: instance %d is not active", ErrInvalidBatchedMesh, instanceID)
	}
	b.instances[instanceID].visible = visible
	return nil
}

// InstanceCount returns the number of active instances in b.
func (b *BatchedMesh) InstanceCount() int {
	if b == nil {
		return 0
	}
	return b.activeInsts
}

// Bounds returns the union world-space [math3d.AABB] enclosing all active
// visible instances whose geometry bounds and transforms produce finite boxes.
// Returns [math3d.AABBEmpty] when no visible finite instances exist.
func (b *BatchedMesh) Bounds() math3d.AABB {
	if b == nil || b.activeInsts == 0 {
		return math3d.AABBEmpty()
	}
	out := math3d.AABBEmpty()
	for i := range b.instances {
		inst := &b.instances[i]
		if !inst.active || !inst.visible {
			continue
		}
		if inst.geomID < 0 || inst.geomID >= len(b.geoms) || !b.geoms[inst.geomID].active {
			continue
		}
		if !mat4Finite(inst.matrix) {
			continue
		}
		wb := b.geoms[inst.geomID].bounds.Transform(inst.matrix)
		if !aabbFinite(wb) {
			continue
		}
		out = out.Union(wb)
	}
	return out
}

func upper3x3Det(m math3d.Mat4) float32 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Cross(c1).Dot(c2)
}

// Prepare culls active visible instances against frustum (when non-nil), groups
// surviving instances by geometry and winding sign (normal front-CCW first, then
// mirrored negative-determinant front-CW), compacts them into b's internal
// [InstanceBuffer], and caches the per-geometry draw ranges for
// [BatchedMesh.DrawPrepared] or [BatchedMesh.DrawPreparedWithPipelines].
//
// Steady-state calls perform zero allocations once internal scratch buffers and
// the instance buffer have warmed up.
func (b *BatchedMesh) Prepare(frustum *math3d.Frustum) (int, error) {
	if err := b.checkOpen(); err != nil {
		return 0, err
	}
	b.drawRanges = b.drawRanges[:0]
	b.visibleList = b.visibleList[:0]
	b.visibleBucket = b.visibleBucket[:0]
	b.lastVisibleCount = 0
	b.lastMirroredCount = 0
	b.hasPrepared = true

	nGeoms := len(b.geoms)
	if nGeoms == 0 || b.activeInsts == 0 {
		b.instScratch = b.instScratch[:0]
		return 0, nil
	}

	buckets := nGeoms * 2
	if cap(b.geomCounts) < buckets {
		b.geomCounts = make([]uint32, buckets)
	} else {
		b.geomCounts = b.geomCounts[:buckets]
		clear(b.geomCounts)
	}
	if cap(b.geomCursor) < buckets {
		b.geomCursor = make([]uint32, buckets)
	} else {
		b.geomCursor = b.geomCursor[:buckets]
	}

	var fc frustumCuller
	hasFrustum := frustum != nil
	if hasFrustum {
		fc = newFrustumCullerFromFrustum(*frustum)
	}

	// Pass 1: frustum-cull active visible instances and count per (geomID, mirrored) bucket.
	for i := range b.instances {
		inst := &b.instances[i]
		if !inst.active || !inst.visible {
			continue
		}
		gid := inst.geomID
		if gid < 0 || gid >= nGeoms || !b.geoms[gid].active {
			continue
		}
		if !mat4Finite(inst.matrix) {
			continue
		}
		wb := b.geoms[gid].bounds.Transform(inst.matrix)
		if !aabbFinite(wb) {
			continue
		}
		if hasFrustum && !fc.intersectsAABB(wb) {
			continue
		}
		bucket := gid * 2
		if upper3x3Det(inst.matrix) < 0 {
			bucket++
			b.lastMirroredCount++
		}
		b.geomCounts[bucket]++
		b.visibleList = append(b.visibleList, i)
		b.visibleBucket = append(b.visibleBucket, bucket)
	}

	totalVisible := len(b.visibleList)
	b.lastVisibleCount = totalVisible
	if totalVisible == 0 {
		b.instScratch = b.instScratch[:0]
		return 0, nil
	}

	// Build prefix sums: all normal (front-CCW) buckets first, then all mirrored (front-CW) buckets.
	var offset uint32
	for gid := range nGeoms {
		bucket := gid * 2
		cnt := b.geomCounts[bucket]
		if cnt == 0 {
			continue
		}
		b.geomCursor[bucket] = offset
		b.drawRanges = append(b.drawRanges, batchedDrawRange{
			geomID:        gid,
			firstInstance: offset,
			instanceCount: cnt,
			mirrored:      false,
		})
		offset += cnt
	}
	for gid := range nGeoms {
		bucket := gid*2 + 1
		cnt := b.geomCounts[bucket]
		if cnt == 0 {
			continue
		}
		b.geomCursor[bucket] = offset
		b.drawRanges = append(b.drawRanges, batchedDrawRange{
			geomID:        gid,
			firstInstance: offset,
			instanceCount: cnt,
			mirrored:      true,
		})
		offset += cnt
	}

	// Pass 2: pack visible instances directly into contiguous compacted slots.
	needBytes := totalVisible * InstanceStride
	b.instScratch = grow(b.instScratch[:0], needBytes)[:needBytes]
	for i, instIdx := range b.visibleList {
		bucket := b.visibleBucket[i]
		slot := b.geomCursor[bucket]
		b.geomCursor[bucket] = slot + 1
		inst := &b.instances[instIdx]
		rec := b.instScratch[int(slot)*InstanceStride : int(slot+1)*InstanceStride]
		writeInstanceRecordRGBA(rec, inst.matrix, inst.color, true, inst.custom, true)
	}

	// Reuse the preceding upload's base instance when the compacted bytes are
	// identical (eliminating redundant WriteBuffer clones in steady state).
	// Otherwise append at instCursor inside the current frame's ring so earlier
	// draws recorded in the same command encoder are never overwritten.
	var baseInstance uint32
	if b.lastUploadedValid && bytes.Equal(b.instScratch, b.lastUploaded) {
		baseInstance = b.lastBaseInst
	} else {
		if b.instCursor+totalVisible > b.instBuf.Capacity() {
			const maxCap = math.MaxInt / InstanceStride
			want := b.instCursor + totalVisible
			if want > maxCap {
				return 0, fmt.Errorf("%w: instance buffer capacity %d overflows byte size", ErrInvalidBatchedMesh, want)
			}
			var nextCap int
			if b.instBuf.Capacity() > maxCap/2 {
				nextCap = maxCap
			} else {
				nextCap = b.instBuf.Capacity() * 2
			}
			if nextCap < want {
				nextCap = want
			}
			next, err := NewInstanceBuffer(b.cx, b.dev, InstanceBufferOptions{
				Label:    b.label + ".instances",
				Capacity: nextCap,
				Retained: b.retained,
			})
			if err != nil {
				return 0, err
			}
			b.retiredInstBufs = append(b.retiredInstBufs, b.instBuf)
			if !b.frameStarted && len(b.retiredInstBufs) > batchedMeshUnframedRetire {
				drop := len(b.retiredInstBufs) - batchedMeshUnframedRetire
				for i := range drop {
					if b.retiredInstBufs[i] != nil {
						_ = b.retiredInstBufs[i].Close()
						b.retiredInstBufs[i] = nil
					}
				}
				copy(b.retiredInstBufs, b.retiredInstBufs[drop:])
				for i := len(b.retiredInstBufs) - drop; i < len(b.retiredInstBufs); i++ {
					b.retiredInstBufs[i] = nil
				}
				b.retiredInstBufs = b.retiredInstBufs[:batchedMeshUnframedRetire]
			}
			b.instBuf = next
			b.instCursor = 0
		}
		if err := b.instBuf.writeBytesAt(b.instCursor, b.instScratch); err != nil {
			b.lastUploadedValid = false
			return 0, err
		}
		baseInstance = uint32(b.instCursor)
		b.instCursor += totalVisible
		b.lastBaseInst = baseInstance
		b.lastUploaded = grow(b.lastUploaded[:0], len(b.instScratch))[:len(b.instScratch)]
		copy(b.lastUploaded, b.instScratch)
		b.lastUploadedValid = true
	}
	if baseInstance != 0 {
		for i := range b.drawRanges {
			b.drawRanges[i].firstInstance += baseInstance
		}
	}
	return totalVisible, nil
}

// CullFrustum culls active visible instances against frustum, compacts and
// uploads the surviving instances, and returns the visible instance count.
// Equivalent to calling [BatchedMesh.Prepare] with &frustum.
func (b *BatchedMesh) CullFrustum(frustum math3d.Frustum) int {
	n, err := b.Prepare(&frustum)
	if err != nil {
		return 0
	}
	return n
}

// DrawPrepared binds b's shared vertex arena at slot 0, its instance buffer at
// slot 1, and its shared index arena once, then emits one DrawIndexedInstanced
// call per visible geometry prepared by the most recent [BatchedMesh.Prepare] or
// [BatchedMesh.CullFrustum] call. Returns the number of draw calls emitted.
//
// Both normal and mirrored (negative-determinant) instances are drawn under the
// currently bound pipeline; for back-face-culled pipelines that require clockwise
// front faces on mirrored transforms, use [BatchedMesh.DrawPreparedWithPipelines]
// or [BatchedMesh.DrawWithPipelines].
func (b *BatchedMesh) DrawPrepared(pass *gpu.RenderPass) int {
	if pass == nil || !b.Valid() || !b.hasPrepared || len(b.drawRanges) == 0 || b.lastVisibleCount == 0 {
		return 0
	}
	pass.SetVertexBuffer(0, b.vb, 0)
	pass.SetVertexBuffer(1, b.instBuf.Buffer(), 0)
	pass.SetIndexBuffer(b.ib, b.indexFormat, 0)
	draws := 0
	for _, dr := range b.drawRanges {
		if dr.instanceCount == 0 || dr.geomID < 0 || dr.geomID >= len(b.geoms) {
			continue
		}
		g := &b.geoms[dr.geomID]
		if !g.active || g.indexCount == 0 {
			continue
		}
		pass.DrawIndexedInstanced(g.indexCount, dr.instanceCount, g.indexStart, int32(g.vertexStart), dr.firstInstance)
		draws++
	}
	return draws
}

// DrawPreparedWithPipelines records the prepared draws while binding frontCCW
// for positive-determinant instances and switching to frontCW only when visible
// negative-determinant (mirrored) instances exist. If frontCW is nil, mirrored
// instances fall back to frontCCW. Returns the number of draw calls emitted.
func (b *BatchedMesh) DrawPreparedWithPipelines(pass *gpu.RenderPass, frontCCW, frontCW *gpu.Pipeline) int {
	if pass == nil || !b.Valid() || !b.hasPrepared || len(b.drawRanges) == 0 || b.lastVisibleCount == 0 {
		return 0
	}
	pass.SetVertexBuffer(0, b.vb, 0)
	pass.SetVertexBuffer(1, b.instBuf.Buffer(), 0)
	pass.SetIndexBuffer(b.ib, b.indexFormat, 0)
	var curPipe *gpu.Pipeline
	draws := 0
	for _, dr := range b.drawRanges {
		if dr.instanceCount == 0 || dr.geomID < 0 || dr.geomID >= len(b.geoms) {
			continue
		}
		g := &b.geoms[dr.geomID]
		if !g.active || g.indexCount == 0 {
			continue
		}
		want := frontCCW
		if dr.mirrored && frontCW != nil {
			want = frontCW
		}
		if want != nil && want != curPipe {
			pass.SetPipeline(want)
			curPipe = want
		}
		pass.DrawIndexedInstanced(g.indexCount, dr.instanceCount, g.indexStart, int32(g.vertexStart), dr.firstInstance)
		draws++
	}
	return draws
}

// Draw runs [BatchedMesh.Prepare](frustum) and submits all visible geometries on
// pass in one draw call per visible geometry/winding bucket. Passing nil frustum
// draws every active visible instance without frustum culling.
func (b *BatchedMesh) Draw(pass *gpu.RenderPass, frustum *math3d.Frustum) (int, error) {
	if pass == nil {
		return 0, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if _, err := b.Prepare(frustum); err != nil {
		return 0, err
	}
	return b.DrawPrepared(pass), nil
}

// DrawWithPipelines runs [BatchedMesh.Prepare](frustum) and submits the visible
// geometries using frontCCW for normal transforms and frontCW for mirrored
// (negative-determinant) transforms.
func (b *BatchedMesh) DrawWithPipelines(pass *gpu.RenderPass, frontCCW, frontCW *gpu.Pipeline, frustum *math3d.Frustum) (int, error) {
	if pass == nil {
		return 0, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if _, err := b.Prepare(frustum); err != nil {
		return 0, err
	}
	return b.DrawPreparedWithPipelines(pass, frontCCW, frontCW), nil
}

// VisibleInstanceCount returns the number of instances that survived the most
// recent [BatchedMesh.Prepare] or [BatchedMesh.CullFrustum] call.
func (b *BatchedMesh) VisibleInstanceCount() int {
	if b == nil {
		return 0
	}
	return b.lastVisibleCount
}

// DrawCallCount returns the number of per-geometry draw ranges prepared by the
// most recent [BatchedMesh.Prepare] or [BatchedMesh.CullFrustum] call.
func (b *BatchedMesh) DrawCallCount() int {
	if b == nil {
		return 0
	}
	return len(b.drawRanges)
}

// VertexBuffer returns the shared vertex arena GPU buffer, or nil.
func (b *BatchedMesh) VertexBuffer() *gpu.Buffer {
	if b == nil {
		return nil
	}
	return b.vb
}

// IndexBuffer returns the shared index arena GPU buffer, or nil.
func (b *BatchedMesh) IndexBuffer() *gpu.Buffer {
	if b == nil {
		return nil
	}
	return b.ib
}

// IndexFormat returns the current index arena width ([gpu.IndexUint16] or [gpu.IndexUint32]).
func (b *BatchedMesh) IndexFormat() gpu.IndexFormat {
	if b == nil {
		return 0
	}
	return b.indexFormat
}

// InstanceBuffer returns the internal dynamic [InstanceBuffer], or nil.
// The returned buffer is read-only for inspection and binding; do not mutate it
// externally, as [BatchedMesh] manages its ring cursor and compacted layout.
func (b *BatchedMesh) InstanceBuffer() *InstanceBuffer {
	if b == nil {
		return nil
	}
	return b.instBuf
}

// ByteSize returns the active GPU memory held by b's vertex, index, and instance buffers.
func (b *BatchedMesh) ByteSize() uint64 {
	if b == nil {
		return 0
	}
	var total uint64
	if b.vb != nil {
		total += b.vb.Size()
	}
	if b.ib != nil {
		total += b.ib.Size()
	}
	if b.instBuf != nil {
		total += b.instBuf.ByteSize()
	}
	return total
}

// BeginFrame resets the per-frame instance ring cursor and releases any vertex,
// index, or instance GPU buffers retired by earlier growth or index-format
// promotion. Call once per frame after the previous frame's command encoder has
// been submitted.
func (b *BatchedMesh) BeginFrame() {
	if b == nil || b.closed {
		return
	}
	b.frameStarted = true
	b.instCursor = 0
	b.lastBaseInst = 0
	b.lastUploadedValid = false
	_ = b.flushRetired()
	if b.instBuf != nil {
		b.instBuf.BeginFrame()
	}
}

func (b *BatchedMesh) flushRetired() error {
	var err error
	for i := range b.retired {
		err = errors.Join(err, b.retired[i].dispose())
		b.retired[i] = retiredInstanceBuf{}
	}
	b.retired = b.retired[:0]
	for i, ib := range b.retiredInstBufs {
		if ib != nil {
			err = errors.Join(err, ib.Close())
			b.retiredInstBufs[i] = nil
		}
	}
	b.retiredInstBufs = b.retiredInstBufs[:0]
	return err
}

// Close releases all active and retired GPU buffers immediately and untracks
// every resource registered by b. It is safe to call more than once.
func (b *BatchedMesh) Close() error {
	if b == nil {
		return nil
	}
	b.closed = true
	b.hasPrepared = false
	b.lastUploadedValid = false
	var err error
	err = errors.Join(err, b.flushRetired())
	if b.instBuf != nil {
		err = errors.Join(err, b.instBuf.Close())
		b.instBuf = nil
	}
	untrackGPUResource(b.vbTrackID)
	b.vbTrackID = 0
	if b.vb != nil {
		err = errors.Join(err, b.vb.Close())
		b.vb = nil
	}
	if b.vbScope != nil {
		b.vbScope.Dispose()
		b.vbScope = nil
	}
	untrackGPUResource(b.ibTrackID)
	b.ibTrackID = 0
	if b.ib != nil {
		err = errors.Join(err, b.ib.Close())
		b.ib = nil
	}
	if b.ibScope != nil {
		b.ibScope.Dispose()
		b.ibScope = nil
	}
	return err
}
