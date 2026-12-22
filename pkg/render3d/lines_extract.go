package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

type quantizedPos [3]int64

type canonicalEdgeKey struct {
	a, b quantizedPos
}

func posLess(a, b quantizedPos) bool {
	if a[0] != b[0] {
		return a[0] < b[0]
	}
	if a[1] != b[1] {
		return a[1] < b[1]
	}
	return a[2] < b[2]
}

func makeEdgeKey(a, b quantizedPos) (canonicalEdgeKey, bool) {
	if a == b {
		return canonicalEdgeKey{}, false
	}
	if posLess(b, a) {
		a, b = b, a
	}
	return canonicalEdgeKey{a: a, b: b}, true
}

// lineWeldFrame computes the float64 bounding-box origin and inverse
// quantization tolerance for welding coincident vertex positions across
// hard-edge normal splits without float32 AABB overflow or int64 overflow on
// extreme coordinate ranges (from 1e-7 CAD meshes up to +/-3.4e38).
func lineWeldFrame(positions []math3d.Vec3) (minX, minY, minZ, invTol float64, ok bool) {
	var maxX, maxY, maxZ float64
	found := false
	for _, p := range positions {
		if !finite3(p) {
			continue
		}
		x, y, z := float64(p.X), float64(p.Y), float64(p.Z)
		if !found {
			minX, maxX = x, x
			minY, maxY = y, y
			minZ, maxZ = z, z
			found = true
			continue
		}
		minX = min(minX, x)
		maxX = max(maxX, x)
		minY = min(minY, y)
		maxY = max(maxY, y)
		minZ = min(minZ, z)
		maxZ = max(maxZ, z)
	}
	if !found {
		return 0, 0, 0, 1, false
	}
	extent := max(maxX-minX, max(maxY-minY, maxZ-minZ))
	if !(extent > 0) || math.IsInf(extent, 0) || math.IsNaN(extent) {
		return minX, minY, minZ, 1, true
	}
	// Quantizing relative to (minX, minY, minZ) with tol = extent * 1e-5 keeps
	// integer coordinates bounded in [0, 100000] across every finite float32 scale.
	tol := extent * 1e-5
	if tol == 0 {
		return minX, minY, minZ, 1, true
	}
	return minX, minY, minZ, 1.0 / tol, true
}

func quantizePosition(p math3d.Vec3, minX, minY, minZ, invTol float64) quantizedPos {
	return quantizedPos{
		int64(math.Round((float64(p.X) - minX) * invTol)),
		int64(math.Round((float64(p.Y) - minY) * invTol)),
		int64(math.Round((float64(p.Z) - minZ) * invTol)),
	}
}

// triangleNormalF64 computes a scale-invariant unit face normal in float64 so
// both tiny CAD triangles (~1e-7) and huge coordinates (~1e38) avoid float32
// cross-product underflow and overflow.
func triangleNormalF64(p0, p1, p2 math3d.Vec3) ([3]float64, bool) {
	e1x := float64(p1.X) - float64(p0.X)
	e1y := float64(p1.Y) - float64(p0.Y)
	e1z := float64(p1.Z) - float64(p0.Z)
	e2x := float64(p2.X) - float64(p0.X)
	e2y := float64(p2.Y) - float64(p0.Y)
	e2z := float64(p2.Z) - float64(p0.Z)

	scale := max(
		max(math.Abs(e1x), max(math.Abs(e1y), math.Abs(e1z))),
		max(math.Abs(e2x), max(math.Abs(e2y), math.Abs(e2z))),
	)
	if !(scale > 0) || math.IsInf(scale, 0) || math.IsNaN(scale) {
		return [3]float64{}, false
	}
	invScale := 1.0 / scale
	e1x *= invScale
	e1y *= invScale
	e1z *= invScale
	e2x *= invScale
	e2y *= invScale
	e2z *= invScale

	cx := e1y*e2z - e1z*e2y
	cy := e1z*e2x - e1x*e2z
	cz := e1x*e2y - e1y*e2x
	lenSq := cx*cx + cy*cy + cz*cz
	if !(lenSq > 1e-24) || math.IsInf(lenSq, 0) || math.IsNaN(lenSq) {
		return [3]float64{}, false
	}
	invLen := 1.0 / math.Sqrt(lenSq)
	return [3]float64{cx * invLen, cy * invLen, cz * invLen}, true
}

// ExtractEdges extracts boundary edges (adjacent to a single triangle), crease
// edges whose adjacent face normals differ by more than creaseAngle radians,
// and non-manifold edges (3+ adjacent triangles) from m, omitting coplanar
// interior diagonals.
//
// Coincident vertex positions across hard-edge normal splits (for example a
// 24-vertex split-face cube) are welded deterministically before matching
// shared edges, so a cube at 15 degrees yields its exact 12 outer edges without
// face diagonals. Works for both indexed and non-indexed meshes.
func ExtractEdges(m Mesh, creaseAngle float32) LineMesh {
	out := LineMesh{Mode: LineModeSegments}
	nPos := len(m.Positions)
	if nPos < 3 {
		return out
	}

	angle := float64(creaseAngle)
	if math.IsNaN(angle) || angle < 0 {
		angle = 0
	} else if angle > math.Pi {
		angle = math.Pi
	}
	cosThreshold := math.Cos(angle)
	if angle == 0 {
		// Tolerance for normal dot products on coplanar triangles.
		cosThreshold = 1.0 - 1e-5
	}

	minX, minY, minZ, invTol, ok := lineWeldFrame(m.Positions)
	if !ok {
		return out
	}
	qPos := make([]quantizedPos, nPos)
	for i, p := range m.Positions {
		if finite3(p) {
			qPos[i] = quantizePosition(p, minX, minY, minZ, invTol)
		}
	}

	type edgeRecord struct {
		pa, pb math3d.Vec3
		normal [3]float64
		count  int
		crease bool
	}

	indexed := len(m.Indices) != 0
	triCount := nPos / 3
	if indexed {
		triCount = len(m.Indices) / 3
	}
	if triCount == 0 {
		return out
	}

	edgeIndex := make(map[canonicalEdgeKey]int, triCount*2)
	records := make([]edgeRecord, 0, triCount*2)

	for t := range triCount {
		var i0, i1, i2 uint32
		if indexed {
			i0, i1, i2 = m.Indices[3*t], m.Indices[3*t+1], m.Indices[3*t+2]
		} else {
			i0, i1, i2 = uint32(3*t), uint32(3*t+1), uint32(3*t+2)
		}
		if uint64(i0) >= uint64(nPos) || uint64(i1) >= uint64(nPos) || uint64(i2) >= uint64(nPos) {
			continue
		}
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		if !finite3(p0) || !finite3(p1) || !finite3(p2) {
			continue
		}
		faceNormal, valid := triangleNormalF64(p0, p1, p2)
		if !valid {
			continue
		}

		triEdges := [3][2]uint32{{i0, i1}, {i1, i2}, {i2, i0}}
		for _, e := range triEdges {
			ea, eb := e[0], e[1]
			key, edgeOK := makeEdgeKey(qPos[ea], qPos[eb])
			if !edgeOK {
				continue
			}
			if idx, exists := edgeIndex[key]; exists {
				rec := &records[idx]
				rec.count++
				if rec.count == 2 {
					dot := rec.normal[0]*faceNormal[0] + rec.normal[1]*faceNormal[1] + rec.normal[2]*faceNormal[2]
					if dot < cosThreshold {
						rec.crease = true
					}
				} else {
					// Non-manifold edge shared by 3+ triangles.
					rec.crease = true
				}
			} else {
				edgeIndex[key] = len(records)
				records = append(records, edgeRecord{
					pa:     m.Positions[ea],
					pb:     m.Positions[eb],
					normal: faceNormal,
					count:  1,
				})
			}
		}
	}

	positions := make([]math3d.Vec3, 0, len(records)*2)
	for _, rec := range records {
		if rec.count == 1 || rec.crease {
			positions = append(positions, rec.pa, rec.pb)
		}
	}
	out.Positions = positions
	computeFiniteLineDistances(&out)
	return out
}

func computeFiniteLineDistances(m *LineMesh) {
	for _, d := range m.ComputeLineDistances() {
		if !finite(d) {
			m.Distances = nil
			return
		}
	}
}

// ExtractWireframe extracts all deduplicated unique triangle edges of m in
// deterministic order as a [LineModeSegments] [LineMesh] with cumulative arc
// distances computed. Coincident positions across hard-edge vertex splits are
// welded so shared edges are emitted once.
func ExtractWireframe(m Mesh) LineMesh {
	out := LineMesh{Mode: LineModeSegments}
	nPos := len(m.Positions)
	if nPos < 3 {
		return out
	}

	minX, minY, minZ, invTol, ok := lineWeldFrame(m.Positions)
	if !ok {
		return out
	}
	qPos := make([]quantizedPos, nPos)
	for i, p := range m.Positions {
		if finite3(p) {
			qPos[i] = quantizePosition(p, minX, minY, minZ, invTol)
		}
	}

	indexed := len(m.Indices) != 0
	triCount := nPos / 3
	if indexed {
		triCount = len(m.Indices) / 3
	}
	if triCount == 0 {
		return out
	}

	seen := make(map[canonicalEdgeKey]struct{}, triCount*2)
	positions := make([]math3d.Vec3, 0, triCount*4)

	for t := range triCount {
		var i0, i1, i2 uint32
		if indexed {
			i0, i1, i2 = m.Indices[3*t], m.Indices[3*t+1], m.Indices[3*t+2]
		} else {
			i0, i1, i2 = uint32(3*t), uint32(3*t+1), uint32(3*t+2)
		}
		if uint64(i0) >= uint64(nPos) || uint64(i1) >= uint64(nPos) || uint64(i2) >= uint64(nPos) {
			continue
		}
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		if !finite3(p0) || !finite3(p1) || !finite3(p2) {
			continue
		}
		triEdges := [3][2]uint32{{i0, i1}, {i1, i2}, {i2, i0}}
		for _, e := range triEdges {
			ea, eb := e[0], e[1]
			key, edgeOK := makeEdgeKey(qPos[ea], qPos[eb])
			if !edgeOK {
				continue
			}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			positions = append(positions, m.Positions[ea], m.Positions[eb])
		}
	}

	out.Positions = positions
	computeFiniteLineDistances(&out)
	return out
}
