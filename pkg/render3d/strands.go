package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// StrandSet holds static fur or hair strand polylines packed in flat slices for camera-facing ribbon expansion.
// Each strand has Segments+1 consecutive vertices in Points (from root at t=0 to tip at t=1) and one surface normal in Normals.
type StrandSet struct {
	// Points stores Count*(Segments+1) polyline vertex positions, strand by strand from root to tip.
	Points []math3d.Vec3
	// Normals stores Count unit surface normals (one per strand at its root) used to shade the expanded ribbon.
	Normals []math3d.Vec3
	// Segments is the number of polyline segments per strand (>= 1).
	Segments int
	// RootWidth is the ribbon width at the root (t=0) in meters.
	RootWidth float32
	// TipWidth is the ribbon width at the tip (t=1) in meters; 0 tapers to a pointed tip.
	TipWidth float32
}

// Count returns the number of complete strands in s, or 0 when s is empty or malformed.
func (s StrandSet) Count() int {
	if s.Segments < 1 || len(s.Normals) == 0 {
		return 0
	}
	ptsPerStrand := s.Segments + 1
	if len(s.Points) < len(s.Normals)*ptsPerStrand {
		return 0
	}
	return len(s.Normals)
}

// StrandRibbonVertexCount returns the number of vertices [AppendStrandRibbons] writes for count strands of segments each.
func StrandRibbonVertexCount(count, segments int) int {
	if count <= 0 || segments < 1 {
		return 0
	}
	return count * (segments + 1) * 2
}

// StrandRibbonIndexCount returns the number of indices [AppendStrandRibbonIndices] writes for count strands of segments each.
func StrandRibbonIndexCount(count, segments int) int {
	if count <= 0 || segments < 1 {
		return 0
	}
	return count * segments * 6
}

// AppendStrandRibbonIndices appends the static triangle-list indices matching [AppendStrandRibbons] and [AppendTransformedStrandRibbons] (CCW facing the camera) and returns the extended slice.
func AppendStrandRibbonIndices(dst []uint32, count, segments int) []uint32 {
	n := StrandRibbonIndexCount(count, segments)
	if n == 0 {
		return dst
	}
	start := len(dst)
	if cap(dst)-start < n {
		next := make([]uint32, start, start+n)
		copy(next, dst)
		dst = next
	}
	dst = dst[:start+n]
	out := dst[start:]
	vertsPerStrand := uint32((segments + 1) * 2)
	off := 0
	for s := range count {
		sBase := uint32(s) * vertsPerStrand
		for k := range segments {
			base := sBase + uint32(k*2)
			// CCW winding toward camera: (prevL, curL, prevR) and (curL, curR, prevR).
			out[off+0] = base
			out[off+1] = base + 2
			out[off+2] = base + 1
			out[off+3] = base + 2
			out[off+4] = base + 3
			out[off+5] = base + 1
			off += 6
		}
	}
	return dst
}

// NewStrandRibbonMesh allocates a [GPUMesh] sized for count static fur or hair strands of segments each: a writable [MeshVertexLayout] vertex buffer updated each frame via [AppendStrandRibbons] or [AppendTransformedStrandRibbons] and a static triangle-list index buffer.
func NewStrandRibbonMesh(cx *core.Scope, dev *gpu.Device, count, segments int, opts MeshUpload) (*GPUMesh, error) {
	if count <= 0 || segments < 1 {
		return nil, fmt.Errorf("%w: strand ribbon mesh requires count > 0 and segments >= 1 (got %d, %d)", ErrInvalidMesh, count, segments)
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	vertsPerStrand64 := uint64(segments+1) * 2
	indicesPerStrand64 := uint64(segments) * 6
	if uint64(count) > math.MaxUint32/vertsPerStrand64 || uint64(count) > math.MaxUint32/indicesPerStrand64 {
		return nil, fmt.Errorf("%w: strand ribbon mesh exceeds uint32 range", ErrInvalidMesh)
	}
	vertCount := StrandRibbonVertexCount(count, segments)
	idxCount := StrandRibbonIndexCount(count, segments)
	idxFmt := gpu.IndexUint32
	if vertCount <= maxUint16Vertices {
		idxFmt = gpu.IndexUint16
	}
	var idxBytes []byte
	if idxFmt == gpu.IndexUint16 {
		padded := (idxCount*2 + 3) &^ 3
		idxBytes = make([]byte, padded)
		vertsPerStrand := uint16((segments + 1) * 2)
		off := 0
		for s := range count {
			sBase := uint16(s) * vertsPerStrand
			for k := range segments {
				base := sBase + uint16(k*2)
				binary.LittleEndian.PutUint16(idxBytes[off+0:], base)
				binary.LittleEndian.PutUint16(idxBytes[off+2:], base+2)
				binary.LittleEndian.PutUint16(idxBytes[off+4:], base+1)
				binary.LittleEndian.PutUint16(idxBytes[off+6:], base+2)
				binary.LittleEndian.PutUint16(idxBytes[off+8:], base+3)
				binary.LittleEndian.PutUint16(idxBytes[off+10:], base+1)
				off += 12
			}
		}
	} else {
		idxBytes = make([]byte, idxCount*4)
		vertsPerStrand := uint32((segments + 1) * 2)
		off := 0
		for s := range count {
			sBase := uint32(s) * vertsPerStrand
			for k := range segments {
				base := sBase + uint32(k*2)
				binary.LittleEndian.PutUint32(idxBytes[off+0:], base)
				binary.LittleEndian.PutUint32(idxBytes[off+4:], base+2)
				binary.LittleEndian.PutUint32(idxBytes[off+8:], base+1)
				binary.LittleEndian.PutUint32(idxBytes[off+12:], base+2)
				binary.LittleEndian.PutUint32(idxBytes[off+16:], base+3)
				binary.LittleEndian.PutUint32(idxBytes[off+20:], base+1)
				off += 24
			}
		}
	}

	g := &GPUMesh{
		vertexCount: uint32(vertCount),
		indexCount:  uint32(idxCount),
		indexFormat: idxFmt,
	}
	var err error
	g.vertices, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    bufferLabel(opts.Label, "vertices"),
		Size:     uint64(vertCount) * MeshVertexStride,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	g.indices, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    bufferLabel(opts.Label, "indices"),
		Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
		Data:     idxBytes,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = g.vertices.Close()
		return nil, err
	}
	g.track(cx, opts.Label)
	return g, nil
}

// AppendStrandRibbons expands every polyline in strands into a camera-facing ribbon and appends packed [MeshVertexStride] (32-byte) vertices to dst in indexed ribbon order (left edge, right edge for each polyline vertex from root to tip), with each vertex carrying its world position, the strand's root surface normal, and UV (t, 0.5). It allocates only when dst lacks capacity.
func AppendStrandRibbons(dst []byte, strands StrandSet, camPos, camRight, camUp math3d.Vec3) []byte {
	return AppendTransformedStrandRibbons(dst, strands, math3d.Mat4Identity(), camPos, camRight, camUp)
}

// AppendTransformedStrandRibbons transforms every polyline in strands by world (and its root normal by the inverse-transpose of world's 3x3 part, scaling ribbon width by world's average axis scale), expands it into a camera-facing ribbon, and appends packed [MeshVertexStride] (32-byte) vertices to dst. It allocates only when dst lacks capacity (and for strands with more than 16 segments).
func AppendTransformedStrandRibbons(dst []byte, strands StrandSet, world math3d.Mat4, camPos, camRight, camUp math3d.Vec3) []byte {
	count := strands.Count()
	if count == 0 {
		return dst
	}
	segs := strands.Segments
	nPts := segs + 1
	vertBytes := count * nPts * 2 * MeshVertexStride
	start := len(dst)
	dst = grow(dst, vertBytes)
	out := dst[start:]

	cRight, cUp, cFwd := orthonormalStrandCameraAxes(camRight, camUp)

	isIdentity := world == math3d.Mat4Identity()
	var nm [9]float32
	widthScale := float32(1)
	if !isIdentity {
		if m, ok := math3d.NormalMatrix(world); ok {
			nm = m
		} else {
			nm = math3d.Mat3Identity()
		}
		sx := float32(math.Sqrt(float64(world[0]*world[0] + world[1]*world[1] + world[2]*world[2])))
		sy := float32(math.Sqrt(float64(world[4]*world[4] + world[5]*world[5] + world[6]*world[6])))
		sz := float32(math.Sqrt(float64(world[8]*world[8] + world[9]*world[9] + world[10]*world[10])))
		widthScale = (sx + sy + sz) / 3
	}

	if math.IsNaN(float64(widthScale)) || math.IsInf(float64(widthScale), 0) || widthScale < 0 {
		widthScale = 0
	}
	rootW := sanitizeRibbonWidth(strands.RootWidth) * widthScale
	tipW := sanitizeRibbonWidth(strands.TipWidth) * widthScale
	dW := tipW - rootW
	invSegs := float32(1) / float32(segs)

	var tStack [17]uint32
	var hwStack [17]float32
	var ptStack [17]math3d.Vec3
	var tBits []uint32
	var halfW []float32
	var ptsBuf []math3d.Vec3
	if nPts <= len(tStack) {
		tBits = tStack[:nPts]
		halfW = hwStack[:nPts]
		ptsBuf = ptStack[:nPts]
	} else {
		tBits = make([]uint32, nPts)
		halfW = make([]float32, nPts)
		ptsBuf = make([]math3d.Vec3, nPts)
	}
	const halfVBits uint32 = 0x3f000000 // math.Float32bits(0.5)
	for i := range nPts {
		t := float32(i) * invSegs
		if i == segs {
			t = 1
		}
		tBits[i] = math.Float32bits(t)
		halfW[i] = 0.5 * (rootW + dW*t)
	}

	m0, m1, m2 := world[0], world[1], world[2]
	m4, m5, m6 := world[4], world[5], world[6]
	m8, m9, m10 := world[8], world[9], world[10]
	m12, m13, m14 := world[12], world[13], world[14]

	off := 0
	for s := range count {
		srcPts := strands.Points[s*nPts : (s+1)*nPts]
		var pts []math3d.Vec3
		if isIdentity {
			pts = srcPts
		} else {
			for i := range nPts {
				p := srcPts[i]
				ptsBuf[i] = math3d.Vec3{
					X: m0*p.X + m4*p.Y + m8*p.Z + m12,
					Y: m1*p.X + m5*p.Y + m9*p.Z + m13,
					Z: m2*p.X + m6*p.Y + m10*p.Z + m14,
				}
			}
			pts = ptsBuf
		}

		nrm := strands.Normals[s]
		if !isIdentity {
			nrm = math3d.Vec3{
				X: nm[0]*nrm.X + nm[3]*nrm.Y + nm[6]*nrm.Z,
				Y: nm[1]*nrm.X + nm[4]*nrm.Y + nm[7]*nrm.Z,
				Z: nm[2]*nrm.X + nm[5]*nrm.Y + nm[8]*nrm.Z,
			}
		}
		nrm, okN := strandUnitVec3(nrm)
		if !okN {
			nrm = math3d.Vec3{Y: 1}
		}
		nxBits := math.Float32bits(nrm.X)
		nyBits := math.Float32bits(nrm.Y)
		nzBits := math.Float32bits(nrm.Z)

		prevTang := nrm
		var prevSide math3d.Vec3
		for i := range nPts {
			p := pts[i]
			var rawTang math3d.Vec3
			switch {
			case i == 0:
				rawTang = pts[1].Sub(p)
			case i == nPts-1:
				rawTang = p.Sub(pts[i-1])
			default:
				rawTang = pts[i+1].Sub(pts[i-1])
				if rawTang.LenSq() <= 1e-12 {
					rawTang = p.Sub(pts[i-1])
					if rawTang.LenSq() <= 1e-12 {
						rawTang = pts[i+1].Sub(p)
					}
				}
			}
			tang, okT := strandUnitVec3(rawTang)
			if !okT {
				tang = prevTang
			}
			prevTang = tang

			toCam := math3d.Vec3{X: camPos.X - p.X, Y: camPos.Y - p.Y, Z: camPos.Z - p.Z}
			if toCam.X*toCam.X+toCam.Y*toCam.Y+toCam.Z*toCam.Z <= 1e-12 {
				toCam = cFwd
			}
			side, okS := strandUnitVec3(math3d.Vec3{
				X: tang.Y*toCam.Z - tang.Z*toCam.Y,
				Y: tang.Z*toCam.X - tang.X*toCam.Z,
				Z: tang.X*toCam.Y - tang.Y*toCam.X,
			})
			if !okS {
				side, okS = strandUnitVec3(prevSide.Sub(tang.Scale(prevSide.Dot(tang))))
				if !okS {
					side, okS = strandUnitVec3(cUp.Sub(tang.Scale(cUp.Dot(tang))))
				}
				if !okS {
					side, _ = strandUnitVec3(cRight.Sub(tang.Scale(cRight.Dot(tang))))
				}
			}
			prevSide = side

			hw := halfW[i]
			hx, hy, hz := side.X*hw, side.Y*hw, side.Z*hw
			tb := tBits[i]

			// Left edge vertex: p + side*hw
			l := out[off : off+MeshVertexStride]
			binary.LittleEndian.PutUint32(l[0:], math.Float32bits(p.X+hx))
			binary.LittleEndian.PutUint32(l[4:], math.Float32bits(p.Y+hy))
			binary.LittleEndian.PutUint32(l[8:], math.Float32bits(p.Z+hz))
			binary.LittleEndian.PutUint32(l[12:], nxBits)
			binary.LittleEndian.PutUint32(l[16:], nyBits)
			binary.LittleEndian.PutUint32(l[20:], nzBits)
			binary.LittleEndian.PutUint32(l[24:], tb)
			binary.LittleEndian.PutUint32(l[28:], halfVBits)

			// Right edge vertex: p - side*hw
			r := out[off+MeshVertexStride : off+2*MeshVertexStride]
			binary.LittleEndian.PutUint32(r[0:], math.Float32bits(p.X-hx))
			binary.LittleEndian.PutUint32(r[4:], math.Float32bits(p.Y-hy))
			binary.LittleEndian.PutUint32(r[8:], math.Float32bits(p.Z-hz))
			binary.LittleEndian.PutUint32(r[12:], nxBits)
			binary.LittleEndian.PutUint32(r[16:], nyBits)
			binary.LittleEndian.PutUint32(r[20:], nzBits)
			binary.LittleEndian.PutUint32(r[24:], tb)
			binary.LittleEndian.PutUint32(r[28:], halfVBits)
			off += 2 * MeshVertexStride
		}
	}
	return dst
}

func sanitizeRibbonWidth(w float32) float32 {
	if math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) || w <= 0 {
		return 0
	}
	return w
}

func strandUnitVec3(v math3d.Vec3) (math3d.Vec3, bool) {
	lsq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
	if !(lsq > 1e-12) || math.IsNaN(float64(lsq)) || math.IsInf(float64(lsq), 0) {
		return math3d.Vec3{}, false
	}
	inv := float32(1 / math.Sqrt(float64(lsq)))
	return math3d.Vec3{X: v.X * inv, Y: v.Y * inv, Z: v.Z * inv}, true
}

// orthonormalStrandCameraAxes builds an orthonormal right/up/back basis from camRight and camUp, matching particles/trail3d.go.
func orthonormalStrandCameraAxes(camRight, camUp math3d.Vec3) (right, up, back math3d.Vec3) {
	var ok bool
	right, ok = strandUnitVec3(camRight)
	if !ok {
		right = math3d.Vec3{X: 1}
	}
	upProj := camUp.Sub(right.Scale(camUp.Dot(right)))
	up, ok = strandUnitVec3(upProj)
	if !ok {
		alt := math3d.Vec3{Y: 1}
		if math.Abs(float64(right.Y)) > 0.9 {
			alt = math3d.Vec3{Z: 1}
		}
		up, _ = strandUnitVec3(alt.Sub(right.Scale(alt.Dot(right))))
	}
	back = right.Cross(up)
	return right, up, back
}
