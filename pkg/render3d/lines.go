package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidLine is wrapped by validation and lifecycle errors returned by
// [LineMesh], [UploadLineMesh], [LinePipeline], and [FatLinePipeline].
var ErrInvalidLine = errors.New("render3d: invalid line mesh")

// LineMode selects how vertices of a [LineMesh] assemble into line segments.
type LineMode uint8

const (
	// LineModeSegments pairs consecutive vertices (0,1), (2,3), ... as
	// independent segments ([gpu.TopologyLineList]).
	LineModeSegments LineMode = iota
	// LineModeStrip connects consecutive vertices (0,1), (1,2), ... as a
	// polyline ([gpu.TopologyLineStrip]).
	LineModeStrip
	// LineModeLoop connects consecutive vertices (0,1), (1,2), ..., (n-1,0) as
	// a closed polyline.
	LineModeLoop
)

// String returns a human-readable line mode name.
func (m LineMode) String() string {
	switch m {
	case LineModeSegments:
		return "segments"
	case LineModeStrip:
		return "strip"
	case LineModeLoop:
		return "loop"
	default:
		return fmt.Sprintf("LineMode(%d)", uint8(m))
	}
}

// Interleaved vertex layout for 1 px [LinePipeline] draws.
const (
	// LineVertexStride is the byte size of one packed 1 px line vertex:
	// position (12 bytes), cumulative arc distance (4 bytes), linear RGBA color (16 bytes).
	LineVertexStride = 32

	LinePositionOffset = 0
	LineDistanceOffset = 12
	LineColorOffset    = 16

	LinePositionLocation = 0
	LineDistanceLocation = 1
	LineColorLocation    = 2
)

// LineVertexLayout returns the slot-0 vertex buffer layout for [LinePipeline]
// matching [LinePipelineWGSL].
func LineVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   LineVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: LinePositionOffset, Location: LinePositionLocation},
			{Format: gpu.VertexFloat32, Offset: LineDistanceOffset, Location: LineDistanceLocation},
			{Format: gpu.VertexFloat32x4, Offset: LineColorOffset, Location: LineColorLocation},
		},
	}
}

// LineMesh holds CPU-side 3D line geometry ready to upload via [UploadLineMesh].
//
// Positions is required. Colors (sRGB 8-bit RGBA), LinearColors (linear float32
// RGBA, taking precedence over Colors when non-empty), Distances (cumulative arc
// length for dashed patterns), and Indices are optional. When Distances is
// empty, [UploadLineMesh] computes cumulative arc lengths automatically.
type LineMesh struct {
	Mode         LineMode
	Positions    []math3d.Vec3
	Colors       []color.RGBA
	LinearColors [][4]float32
	Distances    []float32
	Indices      []uint32
}

// Validate checks that m has valid mode, non-empty finite positions, matching
// optional attribute lengths, finite attribute values, in-range indices, and at
// least one complete line segment. Every error wraps [ErrInvalidLine].
func (m LineMesh) Validate() error {
	if m.Mode > LineModeLoop {
		return fmt.Errorf("%w: unsupported mode %d", ErrInvalidLine, m.Mode)
	}
	n := len(m.Positions)
	if n == 0 {
		return fmt.Errorf("%w: no positions", ErrInvalidLine)
	}
	if uint64(n) > math.MaxUint32 {
		return fmt.Errorf("%w: %d positions exceed uint32 range", ErrInvalidLine, n)
	}
	for i, p := range m.Positions {
		if !finite3(p) {
			return fmt.Errorf("%w: position %d is not finite", ErrInvalidLine, i)
		}
	}
	if len(m.Colors) != 0 && len(m.Colors) != n {
		return fmt.Errorf("%w: %d colors for %d positions", ErrInvalidLine, len(m.Colors), n)
	}
	if len(m.LinearColors) != 0 && len(m.LinearColors) != n {
		return fmt.Errorf("%w: %d linear colors for %d positions", ErrInvalidLine, len(m.LinearColors), n)
	}
	for i, c := range m.LinearColors {
		if !finite(c[0]) || !finite(c[1]) || !finite(c[2]) || !finite(c[3]) {
			return fmt.Errorf("%w: linear color %d is not finite", ErrInvalidLine, i)
		}
	}
	if len(m.Distances) != 0 && len(m.Distances) != n {
		return fmt.Errorf("%w: %d distances for %d positions", ErrInvalidLine, len(m.Distances), n)
	}
	for i, d := range m.Distances {
		if !finite(d) {
			return fmt.Errorf("%w: distance %d is not finite", ErrInvalidLine, i)
		}
	}

	count := n
	if len(m.Indices) != 0 {
		count = len(m.Indices)
		if uint64(count) > math.MaxUint32 {
			return fmt.Errorf("%w: %d indices exceed uint32 range", ErrInvalidLine, count)
		}
		for i, idx := range m.Indices {
			if uint64(idx) >= uint64(n) {
				return fmt.Errorf("%w: index %d is %d, out of range for %d positions", ErrInvalidLine, i, idx, n)
			}
		}
	}
	switch m.Mode {
	case LineModeSegments:
		if count < 2 || count%2 != 0 {
			return fmt.Errorf("%w: segment mode requires a positive even vertex/index count, got %d", ErrInvalidLine, count)
		}
	case LineModeStrip, LineModeLoop:
		if count < 2 {
			return fmt.Errorf("%w: %s mode requires at least 2 vertices/indices, got %d", ErrInvalidLine, m.Mode, count)
		}
	}
	return nil
}

// Bounds returns the axis-aligned bounding box enclosing m's finite positions,
// or [math3d.AABBEmpty] when m has none.
func (m LineMesh) Bounds() math3d.AABB {
	box := math3d.AABBEmpty()
	for _, p := range m.Positions {
		if finite3(p) {
			box = box.ExpandPoint(p)
		}
	}
	return box
}

// SegmentCount returns the number of individual line segments in m.
func (m LineMesh) SegmentCount() int {
	count := len(m.Positions)
	if len(m.Indices) != 0 {
		count = len(m.Indices)
	}
	switch m.Mode {
	case LineModeSegments:
		if count < 2 {
			return 0
		}
		return count / 2
	case LineModeStrip:
		if count < 2 {
			return 0
		}
		return count - 1
	case LineModeLoop:
		if count < 2 {
			return 0
		}
		return count
	default:
		return 0
	}
}

func (m LineMesh) indexCount() int {
	if len(m.Indices) != 0 {
		return len(m.Indices)
	}
	return len(m.Positions)
}

func (m LineMesh) vertexIndexAt(i int) uint32 {
	if len(m.Indices) != 0 {
		return m.Indices[i]
	}
	return uint32(i)
}

func (m LineMesh) vertexLinearColor(idx uint32) [4]float32 {
	if len(m.LinearColors) == len(m.Positions) && uint64(idx) < uint64(len(m.LinearColors)) {
		return m.LinearColors[idx]
	}
	if len(m.Colors) == len(m.Positions) && uint64(idx) < uint64(len(m.Colors)) {
		c := m.Colors[idx]
		return [4]float32{
			srgbToLinear32(float32(c.R) / 255.0),
			srgbToLinear32(float32(c.G) / 255.0),
			srgbToLinear32(float32(c.B) / 255.0),
			float32(c.A) / 255.0,
		}
	}
	return [4]float32{1, 1, 1, 1}
}

// ComputeLineDistances populates m.Distances with cumulative arc lengths along
// the segments, strip, or loop and returns the resulting slice. For
// [LineModeLoop], m.Distances holds cumulative lengths for vertices 0..n-1,
// while the closing segment from vertex n-1 back to vertex 0 is accounted for
// automatically in [LineMesh.TotalLength] and [UploadLineMesh].
//
// For indexed meshes whose Indices reuse vertices across multiple segments,
// leave m.Distances nil so [UploadLineMesh] unrolls exact monotonic per-segment
// arc lengths instead of storing a single overwritten distance per shared vertex.
func (m *LineMesh) ComputeLineDistances() []float32 {
	if m == nil || len(m.Positions) == 0 {
		return nil
	}
	n := len(m.Positions)
	if cap(m.Distances) < n {
		m.Distances = make([]float32, n)
	} else {
		m.Distances = m.Distances[:n]
		clear(m.Distances)
	}
	count := m.indexCount()
	if count < 2 {
		return m.Distances
	}
	var acc float32
	switch m.Mode {
	case LineModeSegments:
		for i := 0; i+1 < count; i += 2 {
			a := m.vertexIndexAt(i)
			b := m.vertexIndexAt(i + 1)
			if uint64(a) >= uint64(n) || uint64(b) >= uint64(n) {
				continue
			}
			m.Distances[a] = acc
			acc += m.Positions[a].Dist(m.Positions[b])
			m.Distances[b] = acc
		}
	case LineModeStrip, LineModeLoop:
		first := m.vertexIndexAt(0)
		if uint64(first) < uint64(n) {
			m.Distances[first] = 0
		}
		for i := 1; i < count; i++ {
			prev := m.vertexIndexAt(i - 1)
			cur := m.vertexIndexAt(i)
			if uint64(prev) >= uint64(n) || uint64(cur) >= uint64(n) {
				continue
			}
			acc += m.Positions[prev].Dist(m.Positions[cur])
			m.Distances[cur] = acc
		}
	}
	return m.Distances
}

// TotalLength returns the total cumulative arc length of m, including the
// closing segment when m.Mode is [LineModeLoop].
func (m LineMesh) TotalLength() float32 {
	count := m.indexCount()
	n := len(m.Positions)
	if count < 2 || n == 0 {
		return 0
	}
	var total float32
	switch m.Mode {
	case LineModeSegments:
		for i := 0; i+1 < count; i += 2 {
			a, b := m.vertexIndexAt(i), m.vertexIndexAt(i+1)
			if uint64(a) < uint64(n) && uint64(b) < uint64(n) {
				total += m.Positions[a].Dist(m.Positions[b])
			}
		}
	case LineModeStrip:
		for i := 1; i < count; i++ {
			a, b := m.vertexIndexAt(i-1), m.vertexIndexAt(i)
			if uint64(a) < uint64(n) && uint64(b) < uint64(n) {
				total += m.Positions[a].Dist(m.Positions[b])
			}
		}
	case LineModeLoop:
		for i := 1; i < count; i++ {
			a, b := m.vertexIndexAt(i-1), m.vertexIndexAt(i)
			if uint64(a) < uint64(n) && uint64(b) < uint64(n) {
				total += m.Positions[a].Dist(m.Positions[b])
			}
		}
		last, first := m.vertexIndexAt(count-1), m.vertexIndexAt(0)
		if uint64(last) < uint64(n) && uint64(first) < uint64(n) {
			total += m.Positions[last].Dist(m.Positions[first])
		}
	}
	return total
}

// LineUpload configures [UploadLineMesh].
type LineUpload struct {
	// Label names GPU buffers and render3d.Resources() entries.
	Label string
	// Retained opts allocated GPU buffers into automatic restoration across
	// GPU device loss.
	Retained bool
}

// GPULineMesh holds GPU vertex/index buffers for 1 px hardware line draws
// ([LinePipeline]) alongside a per-segment instance buffer for portable
// screen-space fat lines ([FatLinePipeline]).
//
// Use GPULineMesh from the engine goroutine, like the [gpu.Device] it came from.
type GPULineMesh struct {
	scope       *core.Scope
	mode        LineMode
	topology    gpu.PrimitiveTopology
	vertices    *gpu.Buffer
	indices     *gpu.Buffer
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
	segments    *gpu.Buffer
	segCount    uint32
	bounds      math3d.AABB
	vbTrackID   uint64
	ibTrackID   uint64
	segTrackID  uint64
	closed      bool
}

const lineResourceOwner = "lines"

// UploadLineMesh validates m and uploads both its 1 px line buffers and its
// fat-line segment-instance buffer on dev, scoped to cx. All GPU bytes are
// tracked in [Resources] under owner "lines".
func UploadLineMesh(cx *core.Scope, dev *gpu.Device, m LineMesh, opts LineUpload) (*GPULineMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLine)
	}

	vData, iData, iFmt, vCount, iCount, topo := packLineVertices(m)
	segData, segCount := packFatLineSegments(m)

	label := opts.Label
	if label == "" {
		label = "render3d.lines"
	}

	sc := ownedChildScope(cx)
	g := &GPULineMesh{
		scope:       sc,
		mode:        m.Mode,
		topology:    topo,
		indexFormat: iFmt,
		vertexCount: vCount,
		indexCount:  iCount,
		segCount:    segCount,
		bounds:      m.Bounds(),
	}

	var err error
	runInScope(sc, func() {
		g.vertices, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    label + ".vertices",
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     vData,
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		g.vbTrackID = trackGPUResource(sc, GPUResource{
			Label: label + ".vertices",
			Kind:  GPUResourceBuffer,
			Bytes: g.vertices.Size(),
			Owner: lineResourceOwner,
		})

		if len(iData) > 0 {
			g.indices, err = dev.CreateBuffer(sc, gpu.BufferDesc{
				Label:    label + ".indices",
				Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
				Data:     iData,
				Retained: opts.Retained,
			})
			if err != nil {
				return
			}
			g.ibTrackID = trackGPUResource(sc, GPUResource{
				Label: label + ".indices",
				Kind:  GPUResourceBuffer,
				Bytes: g.indices.Size(),
				Owner: lineResourceOwner,
			})
		}

		if len(segData) > 0 {
			g.segments, err = dev.CreateBuffer(sc, gpu.BufferDesc{
				Label:    label + ".segments",
				Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
				Data:     segData,
				Retained: opts.Retained,
			})
			if err != nil {
				return
			}
			g.segTrackID = trackGPUResource(sc, GPUResource{
				Label: label + ".segments",
				Kind:  GPUResourceBuffer,
				Bytes: g.segments.Size(),
				Owner: lineResourceOwner,
			})
		}
	})
	if err != nil {
		_ = g.Close()
		return nil, err
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = g.Close()
			})
		})
	}
	return g, nil
}

// packLineVertices encodes the 1 px hardware line vertex (and optional index)
// buffers. Loops and indexed meshes with reused vertices without explicit
// per-vertex distances are unrolled so cumulative arc-length distances remain
// strictly monotonic across closing and shared segments.
func packLineVertices(m LineMesh) (vData, iData []byte, iFmt gpu.IndexFormat, vCount, iCount uint32, topo gpu.PrimitiveTopology) {
	topo = gpu.TopologyLineList
	if m.Mode == LineModeStrip || m.Mode == LineModeLoop {
		topo = gpu.TopologyLineStrip
	}

	explicitDist := len(m.Distances) == len(m.Positions)
	indexed := len(m.Indices) != 0
	count := m.indexCount()

	// Check whether an indexed mesh can keep its index buffer without corrupting
	// monotonic cumulative arc distances on reused vertices.
	canKeepIndexed := indexed && m.Mode != LineModeLoop
	if canKeepIndexed && !explicitDist {
		seen := make([]bool, len(m.Positions))
		for _, idx := range m.Indices {
			if seen[idx] {
				canKeepIndexed = false
				break
			}
			seen[idx] = true
		}
	}

	if canKeepIndexed {
		dists := m.Distances
		if !explicitDist {
			tmp := m
			tmp.Distances = nil
			dists = tmp.ComputeLineDistances()
		}
		vCount = uint32(len(m.Positions))
		vData = make([]byte, len(m.Positions)*LineVertexStride)
		for i, p := range m.Positions {
			putLineVertex(vData[i*LineVertexStride:], p, dists[i], m.vertexLinearColor(uint32(i)))
		}
		iCount = uint32(len(m.Indices))
		if len(m.Positions) > maxUint16Vertices {
			iFmt = gpu.IndexUint32
			iData = make([]byte, len(m.Indices)*4)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint32(iData[i*4:], idx)
			}
		} else {
			iFmt = gpu.IndexUint16
			padded := (len(m.Indices)*2 + 3) &^ 3
			iData = make([]byte, padded)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint16(iData[i*2:], uint16(idx))
			}
		}
		return vData, iData, iFmt, vCount, iCount, topo
	}

	// Non-indexed (or unrolled indexed/loop) emission with exact monotonic distances.
	outCount := count
	if m.Mode == LineModeLoop {
		outCount = count + 1
	}
	vCount = uint32(outCount)
	vData = make([]byte, outCount*LineVertexStride)

	switch m.Mode {
	case LineModeSegments:
		var acc float32
		for i := 0; i+1 < count; i += 2 {
			a, b := m.vertexIndexAt(i), m.vertexIndexAt(i+1)
			pa, pb := m.Positions[a], m.Positions[b]
			var da, db float32
			if explicitDist {
				da, db = m.Distances[a], m.Distances[b]
			} else {
				da = acc
				acc += pa.Dist(pb)
				db = acc
			}
			putLineVertex(vData[i*LineVertexStride:], pa, da, m.vertexLinearColor(a))
			putLineVertex(vData[(i+1)*LineVertexStride:], pb, db, m.vertexLinearColor(b))
		}
	case LineModeStrip, LineModeLoop:
		var acc float32
		var prevPos math3d.Vec3
		for i := range count {
			idx := m.vertexIndexAt(i)
			p := m.Positions[idx]
			if i > 0 {
				acc += prevPos.Dist(p)
			}
			d := acc
			if explicitDist {
				d = m.Distances[idx]
			}
			putLineVertex(vData[i*LineVertexStride:], p, d, m.vertexLinearColor(idx))
			prevPos = p
		}
		if m.Mode == LineModeLoop {
			firstIdx := m.vertexIndexAt(0)
			firstPos := m.Positions[firstIdx]
			lastDist := acc
			if explicitDist {
				lastDist = m.Distances[m.vertexIndexAt(count-1)]
			}
			closeDist := lastDist + prevPos.Dist(firstPos)
			putLineVertex(vData[count*LineVertexStride:], firstPos, closeDist, m.vertexLinearColor(firstIdx))
		}
	}
	return vData, nil, gpu.IndexUint16, vCount, 0, topo
}

func putLineVertex(dst []byte, pos math3d.Vec3, dist float32, col [4]float32) {
	binary.LittleEndian.PutUint32(dst[0:], math.Float32bits(pos.X))
	binary.LittleEndian.PutUint32(dst[4:], math.Float32bits(pos.Y))
	binary.LittleEndian.PutUint32(dst[8:], math.Float32bits(pos.Z))
	binary.LittleEndian.PutUint32(dst[12:], math.Float32bits(dist))
	binary.LittleEndian.PutUint32(dst[16:], math.Float32bits(col[0]))
	binary.LittleEndian.PutUint32(dst[20:], math.Float32bits(col[1]))
	binary.LittleEndian.PutUint32(dst[24:], math.Float32bits(col[2]))
	binary.LittleEndian.PutUint32(dst[28:], math.Float32bits(col[3]))
}

// packFatLineSegments encodes one 64-byte segment-instance record per segment
// for [FatLinePipeline] (and the software GPU 1 px fallback).
func packFatLineSegments(m LineMesh) ([]byte, uint32) {
	segCount := m.SegmentCount()
	if segCount == 0 {
		return nil, 0
	}
	explicitDist := len(m.Distances) == len(m.Positions)
	count := m.indexCount()
	out := make([]byte, segCount*FatLineInstanceStride)
	segIdx := 0

	emit := func(a, b uint32, da, db float32) {
		putFatLineSegment(
			out[segIdx*FatLineInstanceStride:],
			m.Positions[a], da, m.vertexLinearColor(a),
			m.Positions[b], db, m.vertexLinearColor(b),
		)
		segIdx++
	}

	switch m.Mode {
	case LineModeSegments:
		var acc float32
		for i := 0; i+1 < count; i += 2 {
			a, b := m.vertexIndexAt(i), m.vertexIndexAt(i+1)
			var da, db float32
			if explicitDist {
				da, db = m.Distances[a], m.Distances[b]
			} else {
				da = acc
				acc += m.Positions[a].Dist(m.Positions[b])
				db = acc
			}
			emit(a, b, da, db)
		}
	case LineModeStrip, LineModeLoop:
		var acc float32
		for i := 0; i+1 < count; i++ {
			a, b := m.vertexIndexAt(i), m.vertexIndexAt(i+1)
			var da, db float32
			if explicitDist {
				da, db = m.Distances[a], m.Distances[b]
			} else {
				da = acc
				acc += m.Positions[a].Dist(m.Positions[b])
				db = acc
			}
			emit(a, b, da, db)
		}
		if m.Mode == LineModeLoop {
			last := m.vertexIndexAt(count - 1)
			first := m.vertexIndexAt(0)
			da := acc
			if explicitDist {
				da = m.Distances[last]
			}
			db := da + m.Positions[last].Dist(m.Positions[first])
			emit(last, first, da, db)
		}
	}
	return out, uint32(segIdx)
}

func putFatLineSegment(dst []byte, pa math3d.Vec3, da float32, ca [4]float32, pb math3d.Vec3, db float32, cb [4]float32) {
	binary.LittleEndian.PutUint32(dst[0:], math.Float32bits(pa.X))
	binary.LittleEndian.PutUint32(dst[4:], math.Float32bits(pa.Y))
	binary.LittleEndian.PutUint32(dst[8:], math.Float32bits(pa.Z))
	binary.LittleEndian.PutUint32(dst[12:], math.Float32bits(da))
	binary.LittleEndian.PutUint32(dst[16:], math.Float32bits(pb.X))
	binary.LittleEndian.PutUint32(dst[20:], math.Float32bits(pb.Y))
	binary.LittleEndian.PutUint32(dst[24:], math.Float32bits(pb.Z))
	binary.LittleEndian.PutUint32(dst[28:], math.Float32bits(db))
	binary.LittleEndian.PutUint32(dst[32:], math.Float32bits(ca[0]))
	binary.LittleEndian.PutUint32(dst[36:], math.Float32bits(ca[1]))
	binary.LittleEndian.PutUint32(dst[40:], math.Float32bits(ca[2]))
	binary.LittleEndian.PutUint32(dst[44:], math.Float32bits(ca[3]))
	binary.LittleEndian.PutUint32(dst[48:], math.Float32bits(cb[0]))
	binary.LittleEndian.PutUint32(dst[52:], math.Float32bits(cb[1]))
	binary.LittleEndian.PutUint32(dst[56:], math.Float32bits(cb[2]))
	binary.LittleEndian.PutUint32(dst[60:], math.Float32bits(cb[3]))
}

// Mode returns the [LineMode] the mesh was uploaded with.
func (g *GPULineMesh) Mode() LineMode {
	if g == nil {
		return LineModeSegments
	}
	return g.mode
}

// VertexBuffer returns the 1 px interleaved line vertex buffer.
func (g *GPULineMesh) VertexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.vertices
}

// IndexBuffer returns the index buffer, or nil when non-indexed.
func (g *GPULineMesh) IndexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.indices
}

// IndexFormat returns the index format for [GPULineMesh.IndexBuffer].
func (g *GPULineMesh) IndexFormat() gpu.IndexFormat {
	if g == nil {
		return gpu.IndexUint16
	}
	return g.indexFormat
}

// Indexed reports whether 1 px draws use an index buffer.
func (g *GPULineMesh) Indexed() bool { return g != nil && g.indices != nil }

// VertexCount returns the number of vertices in the 1 px line vertex buffer.
func (g *GPULineMesh) VertexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.vertexCount
}

// IndexCount returns the number of indices in the 1 px index buffer, or 0.
func (g *GPULineMesh) IndexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.indexCount
}

// SegmentBuffer returns the per-segment instance buffer used by [FatLinePipeline].
func (g *GPULineMesh) SegmentBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.segments
}

// SegmentCount returns the number of segments in the segment-instance buffer.
func (g *GPULineMesh) SegmentCount() uint32 {
	if g == nil {
		return 0
	}
	return g.segCount
}

// Bounds returns the object-space bounding box of the uploaded line mesh.
func (g *GPULineMesh) Bounds() math3d.AABB {
	if g == nil {
		return math3d.AABBEmpty()
	}
	return g.bounds
}

// ByteSize returns the total GPU buffer memory held by g in bytes.
func (g *GPULineMesh) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	var total uint64
	if g.vertices != nil {
		total += g.vertices.Size()
	}
	if g.indices != nil {
		total += g.indices.Size()
	}
	if g.segments != nil {
		total += g.segments.Size()
	}
	return total
}

// Valid reports whether g's buffers are open and live.
func (g *GPULineMesh) Valid() bool {
	if g == nil || g.closed || !g.vertices.Valid() {
		return false
	}
	if g.indices != nil && !g.indices.Valid() {
		return false
	}
	if g.segments != nil && !g.segments.Valid() {
		return false
	}
	return true
}

// Close releases g's GPU buffers and untracks them from [Resources]. Safe to
// call multiple times.
func (g *GPULineMesh) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	untrackGPUResource(g.vbTrackID)
	untrackGPUResource(g.ibTrackID)
	untrackGPUResource(g.segTrackID)
	g.vbTrackID, g.ibTrackID, g.segTrackID = 0, 0, 0
	var err error
	if g.vertices != nil {
		err = errors.Join(err, g.vertices.Close())
		g.vertices = nil
	}
	if g.indices != nil {
		err = errors.Join(err, g.indices.Close())
		g.indices = nil
	}
	if g.segments != nil {
		err = errors.Join(err, g.segments.Close())
		g.segments = nil
	}
	disposeScope(g.scope)
	g.scope = nil
	return err
}

// ---------------------------------------------------------------------------
// 1 px LinePipeline (gpu.TopologyLineList / gpu.TopologyLineStrip)
// ---------------------------------------------------------------------------

const (
	lineUniformSize        = 128 // mat4 (64) + tint (16) + dash (16) + extra (16) + emissive (16)
	lineDefaultRingCap     = 64
	lineMaxUnframedRingCap = 256
)

// LinePipelineWGSL renders depth-tested 1 px 3D lines with per-vertex linear
// color interpolation, tint & opacity, additive emissive RGB, optional alpha
// cutoff, optional cumulative arc-length dash/gap discarding, and single-gamma
// sRGB encoding (fs_main for UNORM targets, fs_linear for sRGB or HDR/linear
// targets).
const LinePipelineWGSL = CameraWGSL + `
struct LineDrawUniform {
	model: mat4x4<f32>,
	tint: vec4<f32>,     // linear rgb, effective alpha
	dash: vec4<f32>,     // x=dash_size, y=gap_size, z=dash_offset, w=dash_scale
	extra: vec4<f32>,    // x=alpha_cutoff, y=opaque_flag, z=0, w=0
	emissive: vec4<f32>, // additive linear rgb, w=0
}

@group(1) @binding(0) var<uniform> line_draw: LineDrawUniform;

struct LineVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) dist: f32,
	@location(2) color: vec4<f32>,
}

struct LineVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
	@location(1) dist: f32,
}

@vertex
fn vs_main(in: LineVertexIn) -> LineVertexOut {
	var out: LineVertexOut;
	let world = line_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.color = in.color;
	out.dist = in.dist;
	return out;
}

fn line_linear_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(max(v, 1e-5), 1.0 / 2.4) - 0.055;
}

fn line_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		line_linear_to_srgb_ch(rgb.x),
		line_linear_to_srgb_ch(rgb.y),
		line_linear_to_srgb_ch(rgb.z),
	);
}

fn line_eval(in: LineVertexOut) -> vec4<f32> {
	if (line_draw.dash.x > 0.0 && line_draw.dash.y > 0.0) {
		let period = line_draw.dash.x + line_draw.dash.y;
		let scaled_d = in.dist * line_draw.dash.w + line_draw.dash.z;
		let phase = scaled_d - floor(scaled_d / period) * period;
		if (phase > line_draw.dash.x) {
			discard;
		}
	}
	let rgb = max(in.color.rgb * line_draw.tint.rgb + line_draw.emissive.rgb, vec3<f32>(0.0, 0.0, 0.0));
	let alpha = clamp(in.color.a * line_draw.tint.a, 0.0, 1.0);
	if (line_draw.extra.x > 0.0 && alpha < line_draw.extra.x) {
		discard;
	}
	if (line_draw.extra.y > 0.5) {
		return vec4<f32>(rgb, 1.0);
	}
	if (alpha <= 0.0) {
		discard;
	}
	return vec4<f32>(rgb, alpha);
}

@fragment
fn fs_main(in: LineVertexOut) -> @location(0) vec4<f32> {
	let c = line_eval(in);
	return vec4<f32>(line_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: LineVertexOut) -> @location(0) vec4<f32> {
	return line_eval(in);
}
`

// LinePipelineOptions configures [NewLinePipeline].
type LinePipelineOptions struct {
	Label        string
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	ReversedZ    bool
	DepthWrite   *bool
	NoDepthTest  bool
	AlphaBlend   bool
	SampleCount  int
	LinearOutput bool
	CameraLayout *gpu.BindGroupLayout
	Retained     bool
}

// LineDrawOptions configures a single [LinePipeline.Draw] call.
type LineDrawOptions struct {
	// Model transforms the line mesh from object space to world space; zero value is identity.
	Model math3d.Mat4
	// Color is a linear RGBA tint multiplied with vertex colors; when Color, Emissive, and Opacity are all zero, Color defaults to opaque white (1, 1, 1, 1).
	Color math3d.Vec4
	// Emissive is an additive linear RGB term added after vertex-color * Color tinting (not multiplied by vertex color).
	Emissive math3d.Vec3
	// Opacity scales alpha in [0, 1]; zero value defaults to 1.0 (pass Opacity: 1 with Color.W: 0 for fully transparent lines).
	Opacity float32
	// AlphaCutoff discards fragments whose combined alpha is below AlphaCutoff when > 0.
	AlphaCutoff float32
	// DashSize and GapSize enable cumulative arc-length dashing when both are > 0.
	DashSize float32
	GapSize  float32
	// DashOffset shifts the dash phase along cumulative arc length.
	DashOffset float32
	// DashScale scales vertex arc distance before applying DashSize/GapSize; <= 0 defaults to 1.0.
	DashScale float32
	// Resolution optionally provides the active render target viewport dimensions
	// (width, height) in pixels for the software GPU 1 px fallback.
	Resolution math3d.Vec2
}

// DefaultLineDrawOptions returns [LineDrawOptions] with an identity transform,
// opaque white tint, and solid (undashed) pattern.
func DefaultLineDrawOptions() LineDrawOptions {
	return LineDrawOptions{
		Model:     math3d.Mat4Identity(),
		Color:     math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Opacity:   1,
		DashScale: 1,
	}
}

type lineRetiredRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	bg      *gpu.BindGroup
	trackID uint64
}

// LinePipeline renders 1 px depth-tested 3D lines using hardware
// [gpu.TopologyLineList] and [gpu.TopologyLineStrip] pipelines with a bounded
// dynamic-offset uniform ring buffer.
//
// On NSGo's software GPU backend ([gpu.APISoftware]), which does not yet
// rasterize line topologies (https://github.com/nsgo-dev/nsgo/issues/5324),
// LinePipeline transparently routes draws through an internal 1 px screen-space
// quad fallback with identical depth, blending, color, and dash semantics.
type LinePipeline struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	retained     bool
	alphaBlend   bool
	listPipe     *gpu.Pipeline
	stripPipe    *gpu.Pipeline
	listTrackID  uint64
	stripTrackID uint64
	drawLayout   *gpu.BindGroupLayout

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringBG       *gpu.BindGroup
	ringTrackID  uint64
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	frameStarted bool
	retired      []lineRetiredRing

	// swFallback works around https://github.com/nsgo-dev/nsgo/issues/5324 on gpu.APISoftware.
	swFallback *FatLinePipeline

	scratch [lineUniformSize]byte
	dynOff  [1]uint32
	closed  bool
}

// NewLinePipeline compiles the 1 px line list and line strip pipelines on dev,
// scoped to cx.
func NewLinePipeline(cx *core.Scope, dev *gpu.Device, opts LinePipelineOptions) (*LinePipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLine)
	}
	if opts.CameraLayout == nil || !opts.CameraLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: LinePipeline requires a valid CameraLayout"}
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	sampleCount := 1
	if opts.SampleCount > 1 {
		sampleCount = ClampSampleCount(dev, opts.SampleCount)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.lines"
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((lineUniformSize + align - 1) / align) * align

	mod, err := compileCachedWGSL(LinePipelineWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile line shader: %w", ErrInvalidLine, err)
	}

	fragEntry := "fs_main"
	if opts.LinearOutput || colorFmt.IsSRGB() {
		fragEntry = "fs_linear"
	}

	var depthState *gpu.DepthStencilState
	if opts.DepthFormat != gpu.FormatUndefined {
		depthWrite := !opts.AlphaBlend
		if opts.DepthWrite != nil {
			depthWrite = *opts.DepthWrite
		}
		cmp := DepthCompareEqual(opts.ReversedZ)
		if opts.NoDepthTest {
			cmp = gpu.CompareAlways
		}
		depthState = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   depthWrite,
			DepthCompare: cmp,
		}
	}

	target := gpu.ColorTargetState{
		Format:    colorFmt,
		WriteMask: gpu.ColorWriteAll,
	}
	if opts.AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}

	baseScope := ownedChildScope(cx)
	p := &LinePipeline{
		cx:         cx,
		baseScope:  baseScope,
		dev:        dev,
		label:      label,
		retained:   opts.Retained,
		alphaBlend: opts.AlphaBlend,
		ringAlign:  align,
		ringCap:    lineDefaultRingCap,
	}

	fail := func(err error) (*LinePipeline, error) {
		_ = p.Close()
		return nil, err
	}

	runInScope(baseScope, func() {
		p.drawLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".draw.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:          0,
					Visibility:       gpu.StageVertex | gpu.StageFragment,
					Type:             gpu.BindingUniform,
					HasDynamicOffset: true,
				},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		makePipe := func(suffix string, topo gpu.PrimitiveTopology) (*gpu.Pipeline, uint64, error) {
			pipeLabel := label + "." + suffix
			pipe, perr := dev.CreatePipeline(baseScope, gpu.PipelineDesc{
				Label:         pipeLabel,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
				Layouts:       []*gpu.BindGroupLayout{opts.CameraLayout, p.drawLayout},
				VertexBuffers: []gpu.VertexBufferLayout{LineVertexLayout()},
				Primitive:     gpu.PrimitiveState{Topology: topo, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				DepthStencil:  depthState,
				Targets:       []gpu.ColorTargetState{target},
				SampleCount:   sampleCount,
				Retained:      opts.Retained,
			})
			if perr != nil {
				return nil, 0, perr
			}
			tid := trackGPUPipeline(baseScope, pipeLabel, lineResourceOwner)
			return pipe, tid, nil
		}

		p.listPipe, p.listTrackID, err = makePipe("list", gpu.TopologyLineList)
		if err != nil {
			return
		}
		p.stripPipe, p.stripTrackID, err = makePipe("strip", gpu.TopologyLineStrip)
	})
	if err != nil {
		return fail(err)
	}

	if err := p.allocRing(lineDefaultRingCap, false); err != nil {
		return fail(err)
	}

	// Workaround for https://github.com/nsgo-dev/nsgo/issues/5324: NSGo's software
	// GPU backend ignores GPUTopologyLineList / GPUTopologyLineStrip and treats
	// them as triangles. Route draws on gpu.APISoftware through a 1 px screen-space
	// quad fallback with identical depth, blend, color, and dash semantics.
	if dev.Capabilities().Adapter.API == gpu.APISoftware {
		p.swFallback, err = NewFatLinePipeline(baseScope, dev, FatLinePipelineOptions{
			Label:        label + ".sw1px",
			ColorFormat:  colorFmt,
			DepthFormat:  opts.DepthFormat,
			ReversedZ:    opts.ReversedZ,
			DepthWrite:   opts.DepthWrite,
			NoDepthTest:  opts.NoDepthTest,
			AlphaBlend:   opts.AlphaBlend,
			SampleCount:  sampleCount,
			LinearOutput: opts.LinearOutput,
			CameraLayout: opts.CameraLayout,
			Retained:     opts.Retained,
		})
		if err != nil {
			return fail(err)
		}
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *LinePipeline) allocRing(capSlots int, deferRetire bool) error {
	nextScope := ownedChildScope(p.baseScope)
	sizeBytes := uint64(capSlots) * p.ringAlign
	var (
		nextBuf *gpu.Buffer
		nextBG  *gpu.BindGroup
		trackID uint64
		err     error
	)
	runInScope(nextScope, func() {
		nextBuf, err = p.dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".uniforms",
			Size:     sizeBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		nextBG, err = p.dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  p.label + ".uniforms.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: nextBuf, Size: lineUniformSize},
			},
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(nextScope, GPUResource{
			Label: p.label + ".uniforms",
			Kind:  GPUResourceBuffer,
			Bytes: nextBuf.Size(),
			Owner: lineResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(trackID)
		if nextBG != nil {
			_ = nextBG.Close()
		}
		if nextBuf != nil {
			_ = nextBuf.Close()
		}
		disposeScope(nextScope)
		return err
	}

	if p.ringBuf != nil {
		old := lineRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			bg:      p.ringBG,
			trackID: p.ringTrackID,
		}
		if deferRetire {
			p.retired = append(p.retired, old)
		} else {
			_ = closeLineRetiredRing(&old)
		}
	}

	p.ringScope = nextScope
	p.ringBuf = nextBuf
	p.ringBG = nextBG
	p.ringTrackID = trackID
	p.ringCap = capSlots
	p.ringCursor = 0
	return nil
}

func closeLineRetiredRing(r *lineRetiredRing) error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
		r.bg = nil
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
		r.buf = nil
	}
	disposeScope(r.scope)
	r.scope = nil
	return err
}

func (p *LinePipeline) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeLineRetiredRing(&p.retired[i]))
	}
	p.retired = p.retired[:0]
	return err
}

func (p *LinePipeline) allocSlot() (*gpu.BindGroup, uint32, error) {
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= lineMaxUnframedRingCap {
			p.ringCursor = 0
		} else {
			nextCap := p.ringCap * 2
			if nextCap < lineDefaultRingCap {
				nextCap = lineDefaultRingCap
			}
			if err := p.allocRing(nextCap, true); err != nil {
				return nil, 0, err
			}
		}
	}
	off := uint32(uint64(p.ringCursor) * p.ringAlign)
	p.ringCursor++
	return p.ringBG, off, nil
}

// BeginFrame resets the dynamic uniform ring cursor and releases any ring
// buffers retired during earlier mid-encoder growth. Call once per frame after
// submitting the previous frame's commands.
func (p *LinePipeline) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
	if p.swFallback != nil {
		p.swFallback.BeginFrame()
	}
}

// SetDevice updates the active GPU device reference after a device-loss
// restoration (in OnReady) when p was created with Retained: true.
func (p *LinePipeline) SetDevice(dev *gpu.Device) {
	if p == nil || p.closed || dev == nil {
		return
	}
	p.dev = dev
	if p.swFallback != nil {
		p.swFallback.SetDevice(dev)
	}
}

// Valid reports whether p's pipelines and uniform resources are live.
func (p *LinePipeline) Valid() bool {
	if p == nil || p.closed {
		return false
	}
	if !p.listPipe.Valid() || !p.stripPipe.Valid() || !p.ringBuf.Valid() || !p.ringBG.Valid() {
		return false
	}
	if p.swFallback != nil && !p.swFallback.Valid() {
		return false
	}
	return true
}

// Draw records a 1 px line draw for mesh into pass using cameraGroup at
// [CameraGroup]. Draw never calls dev.Submit.
func (p *LinePipeline) Draw(pass *gpu.RenderPass, cameraGroup *gpu.BindGroup, mesh *GPULineMesh, opts LineDrawOptions) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: LinePipeline is not valid"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if dev := pass.Device(); dev != nil && !dev.IsLost() {
		p.dev = dev
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if cameraGroup == nil || !cameraGroup.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group"}
	}
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPULineMesh"}
	}
	if mesh.SegmentCount() == 0 {
		return nil
	}

	if p.swFallback != nil {
		// Workaround for https://github.com/nsgo-dev/nsgo/issues/5324 on gpu.APISoftware:
		// draw a crisp 1.15 px butt-capped quad so horizontal, vertical, and diagonal
		// 1 px lines reliably hit pixel centers without dropping fragments.
		noAA := false
		return p.swFallback.Draw(pass, cameraGroup, mesh, FatLineDrawOptions{
			Model:       opts.Model,
			Color:       opts.Color,
			Emissive:    opts.Emissive,
			Opacity:     opts.Opacity,
			AlphaCutoff: opts.AlphaCutoff,
			Width:       1.15,
			WorldUnits:  false,
			Resolution:  opts.Resolution,
			Cap:         LineCapButt,
			Antialias:   &noAA,
			DashSize:    opts.DashSize,
			GapSize:     opts.GapSize,
			DashOffset:  opts.DashOffset,
			DashScale:   opts.DashScale,
		})
	}

	ringBG, off, err := p.allocSlot()
	if err != nil {
		return err
	}
	encodeLineUniform(p.scratch[:], opts, !p.alphaBlend)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), p.scratch[:])

	pipe := p.listPipe
	if mesh.topology == gpu.TopologyLineStrip {
		pipe = p.stripPipe
	}
	p.dynOff[0] = off
	pass.SetPipeline(pipe)
	pass.SetBindGroup(CameraGroup, cameraGroup)
	pass.SetBindGroup(1, ringBG, p.dynOff[:]...)
	pass.SetVertexBuffer(0, mesh.vertices, 0)
	if mesh.indices != nil {
		pass.SetIndexBuffer(mesh.indices, mesh.indexFormat, 0)
		pass.DrawIndexed(mesh.indexCount, 0, 0)
		return nil
	}
	pass.Draw(mesh.vertexCount, 0)
	return nil
}

// Close releases all GPU pipelines, buffers, and bind groups owned by p and
// untracks them from [Resources]. Safe to call multiple times.
func (p *LinePipeline) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	if p.swFallback != nil {
		err = errors.Join(err, p.swFallback.Close())
		p.swFallback = nil
	}
	err = errors.Join(err, p.drainRetired())
	if p.ringBuf != nil || p.ringBG != nil || p.ringTrackID != 0 {
		cur := lineRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			bg:      p.ringBG,
			trackID: p.ringTrackID,
		}
		err = errors.Join(err, closeLineRetiredRing(&cur))
		p.ringScope, p.ringBuf, p.ringBG, p.ringTrackID = nil, nil, nil, 0
	}
	untrackGPUResource(p.listTrackID)
	untrackGPUResource(p.stripTrackID)
	p.listTrackID, p.stripTrackID = 0, 0
	if p.listPipe != nil {
		err = errors.Join(err, p.listPipe.Close())
		p.listPipe = nil
	}
	if p.stripPipe != nil {
		err = errors.Join(err, p.stripPipe.Close())
		p.stripPipe = nil
	}
	if p.drawLayout != nil {
		err = errors.Join(err, p.drawLayout.Close())
		p.drawLayout = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

func normalizeLineModel(m math3d.Mat4) math3d.Mat4 {
	if m == (math3d.Mat4{}) {
		return math3d.Mat4Identity()
	}
	for i := range m {
		if !finite(m[i]) {
			return math3d.Mat4Identity()
		}
	}
	return m
}

func normalizeLineTint(col math3d.Vec4, emissive math3d.Vec3, opacity float32) math3d.Vec4 {
	if col == (math3d.Vec4{}) && emissive == (math3d.Vec3{}) && opacity == 0 {
		col = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	}
	r := sanitizeNonNeg32(col.X)
	g := sanitizeNonNeg32(col.Y)
	b := sanitizeNonNeg32(col.Z)
	a := clamp01(sanitizeFloat32(col.W, 1))
	op := float32(1)
	if opacity != 0 {
		op = clamp01(sanitizeFloat32(opacity, 1))
	}
	return math3d.Vec4{X: r, Y: g, Z: b, W: clamp01(a * op)}
}

func normalizeLineEmissive(e math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: sanitizeNonNeg32(e.X),
		Y: sanitizeNonNeg32(e.Y),
		Z: sanitizeNonNeg32(e.Z),
	}
}

func normalizeDashParams(dashSize, gapSize, dashOffset, dashScale float32) [4]float32 {
	ds := sanitizeNonNeg32(dashSize)
	gs := sanitizeNonNeg32(gapSize)
	if ds <= 0 || gs <= 0 {
		return [4]float32{0, 0, 0, 1}
	}
	off := sanitizeFloat32(dashOffset, 0)
	sc := sanitizeFloat32(dashScale, 1)
	if sc <= 0 {
		sc = 1
	}
	return [4]float32{ds, gs, off, sc}
}

func sanitizeFloat32(v, fallback float32) float32 {
	if !finite(v) {
		return fallback
	}
	return v
}

func sanitizeNonNeg32(v float32) float32 {
	if !finite(v) || v < 0 {
		return 0
	}
	return v
}

func encodeLineUniform(dst []byte, opts LineDrawOptions, opaque bool) {
	model := normalizeLineModel(opts.Model)
	emissive := normalizeLineEmissive(opts.Emissive)
	tint := normalizeLineTint(opts.Color, emissive, opts.Opacity)
	dash := normalizeDashParams(opts.DashSize, opts.GapSize, opts.DashOffset, opts.DashScale)
	cutoff := clamp01(sanitizeNonNeg32(opts.AlphaCutoff))
	var opaqueFlag float32
	if opaque {
		opaqueFlag = 1
	}

	off := 0
	put := func(v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
		off += 4
	}
	for _, f := range model {
		put(f)
	}
	put(tint.X)
	put(tint.Y)
	put(tint.Z)
	put(tint.W)
	put(dash[0])
	put(dash[1])
	put(dash[2])
	put(dash[3])
	put(cutoff)
	put(opaqueFlag)
	put(0)
	put(0)
	put(emissive.X)
	put(emissive.Y)
	put(emissive.Z)
	put(0)
}
