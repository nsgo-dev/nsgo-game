package mesh3d

import (
	"math"
	"testing"
)

// TestMarchingCubesTablesExhaustiveManifold verifies all 256 lookup table entries
// and exhaustively checks all 12,288 compatible adjacent cell pairs across +X/-X,
// +Y/-Y, and +Z/-Z faces for exact opposite directed boundary half-edge matching.
func TestMarchingCubesTablesExhaustiveManifold(t *testing.T) {
	var edgeMid [12]vec3d
	for e, ep := range mcEdgeEndpoints {
		c0, c1 := mcCornerOffset[ep[0]], mcCornerOffset[ep[1]]
		edgeMid[e] = vec3d{
			x: 0.5 * float64(c0[0]+c1[0]),
			y: 0.5 * float64(c0[1]+c1[1]),
			z: 0.5 * float64(c0[2]+c1[2]),
		}
	}

	trilinearGrad := func(mask int, p vec3d) vec3d {
		var vals [8]float64
		for c := range 8 {
			if (mask>>c)&1 != 0 {
				vals[c] = -1
			} else {
				vals[c] = 1
			}
		}
		x, y, z := p.x, p.y, p.z
		return vec3d{
			x: (vals[1]-vals[0])*(1-y)*(1-z) + (vals[3]-vals[2])*y*(1-z) + (vals[5]-vals[4])*(1-y)*z + (vals[7]-vals[6])*y*z,
			y: (vals[2]-vals[0])*(1-x)*(1-z) + (vals[3]-vals[1])*x*(1-z) + (vals[6]-vals[4])*(1-x)*z + (vals[7]-vals[5])*x*z,
			z: (vals[4]-vals[0])*(1-x)*(1-y) + (vals[5]-vals[1])*x*(1-y) + (vals[6]-vals[2])*(1-x)*y + (vals[7]-vals[3])*x*y,
		}
	}

	type dirEdge struct{ u, v int8 }
	boundary := make([]map[dirEdge]int, 256)
	faceEdgeMasks := [6]uint16{
		(1 << 4) | (1 << 6) | (1 << 8) | (1 << 10),  // -X
		(1 << 5) | (1 << 7) | (1 << 9) | (1 << 11),  // +X
		(1 << 0) | (1 << 2) | (1 << 8) | (1 << 9),   // -Y
		(1 << 1) | (1 << 3) | (1 << 10) | (1 << 11), // +Y
		(1 << 0) | (1 << 1) | (1 << 4) | (1 << 5),   // -Z
		(1 << 2) | (1 << 3) | (1 << 6) | (1 << 7),   // +Z
	}
	shareFace := func(u, v int8) bool {
		pair := uint16(1<<u) | uint16(1<<v)
		for _, fm := range faceEdgeMasks {
			if fm&pair == pair {
				return true
			}
		}
		return false
	}

	for mask := range 256 {
		row := mcTriTable[mask]
		var used uint16
		edges := make(map[dirEdge]int)
		allEdges := make(map[dirEdge]int)

		n := 0
		for n < 16 && row[n] >= 0 {
			n++
		}
		if n%3 != 0 {
			t.Fatalf("mask %d: triangle table length %d is not a multiple of 3", mask, n)
		}
		for i := n; i < 16; i++ {
			if row[i] != -1 {
				t.Fatalf("mask %d: trailing entry at %d is %d, want -1", mask, i, row[i])
			}
		}

		for i := 0; i < n; i += 3 {
			a, b, c := row[i], row[i+1], row[i+2]
			if a < 0 || a >= 12 || b < 0 || b >= 12 || c < 0 || c >= 12 {
				t.Fatalf("mask %d: out-of-range edge indices (%d, %d, %d)", mask, a, b, c)
			}
			if a == b || b == c || c == a {
				t.Fatalf("mask %d: degenerate edge triple (%d, %d, %d)", mask, a, b, c)
			}
			used |= (1 << a) | (1 << b) | (1 << c)

			pa, pb, pc := edgeMid[a], edgeMid[b], edgeMid[c]
			cr := pb.sub(pa).cross(pc.sub(pa))
			area2 := cr.len()
			if !(area2 > 1e-9) || math.IsNaN(area2) {
				t.Fatalf("mask %d: zero-area triangle (%d, %d, %d)", mask, a, b, c)
			}
			nrm := vec3d{x: cr.x / area2, y: cr.y / area2, z: cr.z / area2}
			cen := vec3d{x: (pa.x + pb.x + pc.x) / 3, y: (pa.y + pb.y + pc.y) / 3, z: (pa.z + pb.z + pc.z) / 3}
			g := trilinearGrad(mask, cen)
			if gl := g.len(); gl > 1e-9 {
				align := nrm.dot(g) / gl
				if !(align >= 0.4) {
					t.Fatalf("mask %d: triangle (%d,%d,%d) outward alignment %.4f < 0.4", mask, a, b, c, align)
				}
			}

			for _, de := range [3]dirEdge{{a, b}, {b, c}, {c, a}} {
				allEdges[de]++
				rev := dirEdge{de.v, de.u}
				if edges[rev] > 0 {
					edges[rev]--
					if edges[rev] == 0 {
						delete(edges, rev)
					}
				} else {
					edges[de]++
				}
			}
		}

		if used != mcEdgeTable[mask] {
			t.Fatalf("mask %d: mcEdgeTable=0x%03x, used=0x%03x", mask, mcEdgeTable[mask], used)
		}
		var wantEdgeMask uint16
		for e, ep := range mcEdgeEndpoints {
			if ((mask >> ep[0]) & 1) != ((mask >> ep[1]) & 1) {
				wantEdgeMask |= 1 << e
			}
		}
		if mcEdgeTable[mask] != wantEdgeMask {
			t.Fatalf("mask %d: mcEdgeTable=0x%03x, sign-change mask=0x%03x", mask, mcEdgeTable[mask], wantEdgeMask)
		}
		for de, cnt := range edges {
			if cnt != 1 {
				t.Fatalf("mask %d: non-simple boundary edge %v count=%d", mask, de, cnt)
			}
		}
		// Every internal diagonal (canceled out of boundary) must be strictly interior to the cube
		// so neighboring cells sharing a cube face can never create a 4-triangle non-manifold edge.
		for de := range allEdges {
			if edges[de] == 0 && shareFace(de.u, de.v) {
				t.Fatalf("mask %d: internal diagonal (%d, %d) lies on a cube face", mask, de.u, de.v)
			}
		}
		boundary[mask] = edges
	}

	type axisSpec struct {
		name      string
		posToNeg  map[int8]int8
		negEdges  map[int8]bool
		cornerMap [4][2]uint8 // {posCorner, negCorner}
	}
	axes := []axisSpec{
		{
			name:      "X",
			posToNeg:  map[int8]int8{5: 4, 11: 10, 7: 6, 9: 8},
			negEdges:  map[int8]bool{4: true, 10: true, 6: true, 8: true},
			cornerMap: [4][2]uint8{{1, 0}, {3, 2}, {5, 4}, {7, 6}},
		},
		{
			name:      "Y",
			posToNeg:  map[int8]int8{10: 8, 3: 2, 11: 9, 1: 0},
			negEdges:  map[int8]bool{8: true, 2: true, 9: true, 0: true},
			cornerMap: [4][2]uint8{{2, 0}, {3, 1}, {6, 4}, {7, 5}},
		},
		{
			name:      "Z",
			posToNeg:  map[int8]int8{2: 0, 7: 5, 3: 1, 6: 4},
			negEdges:  map[int8]bool{0: true, 5: true, 1: true, 4: true},
			cornerMap: [4][2]uint8{{4, 0}, {5, 1}, {6, 2}, {7, 3}},
		},
	}

	checkedPairs := 0
	for _, ax := range axes {
		var negMaskBits int
		for _, cm := range ax.cornerMap {
			negMaskBits |= 1 << cm[1]
		}
		for m1 := range 256 {
			reqNeg := 0
			for _, cm := range ax.cornerMap {
				if (m1>>cm[0])&1 != 0 {
					reqNeg |= 1 << cm[1]
				}
			}
			wantTwin := make(map[dirEdge]bool)
			for de := range boundary[m1] {
				nu, okU := ax.posToNeg[de.u]
				nv, okV := ax.posToNeg[de.v]
				if okU && okV {
					wantTwin[dirEdge{nv, nu}] = true
				}
			}
			for m2 := range 256 {
				if (m2 & negMaskBits) != reqNeg {
					continue
				}
				checkedPairs++
				gotNeg := make(map[dirEdge]bool)
				for de := range boundary[m2] {
					if ax.negEdges[de.u] && ax.negEdges[de.v] {
						gotNeg[de] = true
					}
				}
				if len(gotNeg) != len(wantTwin) {
					t.Fatalf("axis %s masks (%d, %d): edge count mismatch got=%v want=%v", ax.name, m1, m2, gotNeg, wantTwin)
				}
				for de := range wantTwin {
					if !gotNeg[de] {
						t.Fatalf("axis %s masks (%d, %d): missing twin edge %v (got=%v)", ax.name, m1, m2, de, gotNeg)
					}
				}
			}
		}
	}
	if checkedPairs != 12288 {
		t.Fatalf("checked %d compatible pairs, want 12288", checkedPairs)
	}
}
