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

// lineWeldInvTolerance derives a scale-aware inverse quantization step for
// welding coincident vertex positions across hard-edge normal splits (such as
// a 24-vertex split-face cube).
func lineWeldInvTolerance(positions []math3d.Vec3) float64 {
	box := math3d.AABBEmpty()
	for _, p := range positions {
		if finite3(p) {
			box = box.ExpandPoint(p)
		}
	}
	if box.Empty() {
		return 1e5
	}
	size := box.Size()
	extent := max(float64(size.X), max(float64(size.Y), float64(size.Z)))
	tol := max(extent*1e-5, 1e-6)
	return 1.0 / tol
}

func quantizePosition(p math3d.Vec3, invTol float64) quantizedPos {
	return quantizedPos{
		int64(math.Round(float64(p.X) * invTol)),
		int64(math.Round(float64(p.Y) * invTol)),
		int64(math.Round(float64(p.Z) * invTol)),
	}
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
	cosThreshold := float32(math.Cos(angle))
	if angle == 0 {
		// Tolerance for float32 normal dot products on coplanar triangles.
		cosThreshold = 1.0 - 1e-5
	}

	invTol := lineWeldInvTolerance(m.Positions)
	qPos := make([]quantizedPos, nPos)
	for i, p := range m.Positions {
		if finite3(p) {
			qPos[i] = quantizePosition(p, invTol)
		}
	}

	type edgeRecord struct {
		pa, pb math3d.Vec3
		normal math3d.Vec3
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
		if int(i0) >= nPos || int(i1) >= nPos || int(i2) >= nPos {
			continue
		}
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		if !finite3(p0) || !finite3(p1) || !finite3(p2) {
			continue
		}
		cross := p1.Sub(p0).Cross(p2.Sub(p0))
		lenSq := cross.LenSq()
		if !finite(lenSq) || lenSq <= 1e-24 {
			continue
		}
		faceNormal := cross.Scale(1.0 / float32(math.Sqrt(float64(lenSq))))

		triEdges := [3][2]uint32{{i0, i1}, {i1, i2}, {i2, i0}}
		for _, e := range triEdges {
			ea, eb := e[0], e[1]
			key, ok := makeEdgeKey(qPos[ea], qPos[eb])
			if !ok {
				continue
			}
			if idx, exists := edgeIndex[key]; exists {
				rec := &records[idx]
				rec.count++
				if rec.count == 2 {
					dot := rec.normal.Dot(faceNormal)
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
	out.ComputeLineDistances()
	return out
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

	invTol := lineWeldInvTolerance(m.Positions)
	qPos := make([]quantizedPos, nPos)
	for i, p := range m.Positions {
		if finite3(p) {
			qPos[i] = quantizePosition(p, invTol)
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
		if int(i0) >= nPos || int(i1) >= nPos || int(i2) >= nPos {
			continue
		}
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		if !finite3(p0) || !finite3(p1) || !finite3(p2) {
			continue
		}
		triEdges := [3][2]uint32{{i0, i1}, {i1, i2}, {i2, i0}}
		for _, e := range triEdges {
			ea, eb := e[0], e[1]
			key, ok := makeEdgeKey(qPos[ea], qPos[eb])
			if !ok {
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
	out.ComputeLineDistances()
	return out
}
