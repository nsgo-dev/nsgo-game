package render3d

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultMaxTessellateTriangles is the default safety cap on output triangle count for
// [TessellateMesh] and [TessellateMeshWithOptions], preventing exponential blowup on
// very small maxEdgeLength values.
const DefaultMaxTessellateTriangles = MaxSubdivideTriangles

// TessellateOptions configures [TessellateMeshWithOptions].
type TessellateOptions struct {
	// MaxEdgeLength is the target upper bound on output triangle edge lengths (must be finite and > 0).
	MaxEdgeLength float32
	// MaxIterations limits the number of refinement passes (must be >= 0; 0 returns a copy of m unchanged).
	MaxIterations int
	// MaxTriangles caps the output triangle count so small MaxEdgeLength values cannot exhaust memory.
	// When 0, DefaultMaxTessellateTriangles is used; negative values are rejected.
	// Passes are only executed if the entire pass fits within MaxTriangles, preserving watertightness.
	MaxTriangles int
}

// TessellateMesh flatly subdivides m's triangles without smoothing or corner rounding
// until every output edge length is <= maxEdgeLength, maxIterations passes have run,
// or the next pass would exceed [DefaultMaxTessellateTriangles].
//
// Every inserted vertex lies strictly on the midpoint of its parent edge (zero deviation
// from the original triangle planes), preserving sharp corners and all vertex attributes
// (normals, UVs, UV2s, ExtraUVs, tangents, colors, linear colors, ExtraColors, custom attributes) across
// seams without welding across seam boundaries. Because the split predicate depends only on
// geometric edge length and midpoint calculation is commutative, adjacent triangles sharing
// either an indexed edge or a geometric seam edge split consistently without T-junction cracks.
// m is never mutated.
func TessellateMesh(m Mesh, maxEdgeLength float32, maxIterations int) (Mesh, error) {
	return TessellateMeshWithOptions(m, TessellateOptions{
		MaxEdgeLength: maxEdgeLength,
		MaxIterations: maxIterations,
		MaxTriangles:  DefaultMaxTessellateTriangles,
	})
}

// TessellateMeshWithOptions performs flat edge-length tessellation of m with explicit
// safety cap control. See [TessellateMesh] for geometry and seam guarantees.
func TessellateMeshWithOptions(m Mesh, opts TessellateOptions) (Mesh, error) {
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	if !finite(opts.MaxEdgeLength) || !(opts.MaxEdgeLength > 0) {
		return Mesh{}, fmt.Errorf("%w: tessellate maxEdgeLength %v must be finite and > 0", ErrInvalidMesh, opts.MaxEdgeLength)
	}
	if opts.MaxIterations < 0 {
		return Mesh{}, fmt.Errorf("%w: tessellate maxIterations %d must be >= 0", ErrInvalidMesh, opts.MaxIterations)
	}
	if opts.MaxTriangles < 0 {
		return Mesh{}, fmt.Errorf("%w: tessellate maxTriangles %d must be >= 0", ErrInvalidMesh, opts.MaxTriangles)
	}

	maxTris := opts.MaxTriangles
	if maxTris == 0 {
		maxTris = DefaultMaxTessellateTriangles
	}

	out := cloneMeshFull(m)
	if opts.MaxIterations == 0 {
		return out, nil
	}
	ensureIndexed(&out)

	maxLenSq := float64(opts.MaxEdgeLength) * float64(opts.MaxEdgeLength)

	type edgeKey struct{ a, b uint32 }

	for range opts.MaxIterations {
		idx := out.Indices
		triCount := len(idx) / 3

		// Pre-count the pass output size without mutating out, so stopping for the
		// triangle safety cap always happens between complete conformal passes
		// (never leaving partial-pass T-junction cracks).
		nextTris := 0
		anySplit := false
		for t := range triCount {
			base := t * 3
			v0, v1, v2 := idx[base], idx[base+1], idx[base+2]
			splits := 0
			if edgeDistSq64(out.Positions[v0], out.Positions[v1]) > maxLenSq {
				splits++
			}
			if edgeDistSq64(out.Positions[v1], out.Positions[v2]) > maxLenSq {
				splits++
			}
			if edgeDistSq64(out.Positions[v2], out.Positions[v0]) > maxLenSq {
				splits++
			}
			if splits > 0 {
				anySplit = true
			}
			nextTris += splits + 1
		}
		if !anySplit || nextTris > maxTris {
			break
		}

		midCache := make(map[edgeKey]uint32, nextTris)
		midpoint := func(a, b uint32) uint32 {
			if a > b {
				a, b = b, a
			}
			key := edgeKey{a, b}
			if v, ok := midCache[key]; ok {
				return v
			}
			v := appendMidpointMeshVertex(&out, a, b)
			midCache[key] = v
			return v
		}

		nextIdx := make([]uint32, 0, nextTris*3)
		for t := range triCount {
			base := t * 3
			v0, v1, v2 := idx[base], idx[base+1], idx[base+2]
			s0 := edgeDistSq64(out.Positions[v0], out.Positions[v1]) > maxLenSq
			s1 := edgeDistSq64(out.Positions[v1], out.Positions[v2]) > maxLenSq
			s2 := edgeDistSq64(out.Positions[v2], out.Positions[v0]) > maxLenSq

			mask := 0
			if s0 {
				mask |= 1
			}
			if s1 {
				mask |= 2
			}
			if s2 {
				mask |= 4
			}

			switch mask {
			case 0:
				nextIdx = append(nextIdx, v0, v1, v2)

			case 7: // All 3 edges split: uniform 1-to-4 flat split.
				m01 := midpoint(v0, v1)
				m12 := midpoint(v1, v2)
				m20 := midpoint(v2, v0)
				nextIdx = append(nextIdx,
					v0, m01, m20,
					m01, v1, m12,
					m20, m12, v2,
					m01, m12, m20,
				)

			case 1, 2, 4: // Exactly 1 edge split: rotate so split edge is (v0, v1).
				switch mask {
				case 2:
					v0, v1, v2 = v1, v2, v0
				case 4:
					v0, v1, v2 = v2, v0, v1
				}
				m01 := midpoint(v0, v1)
				nextIdx = append(nextIdx,
					v0, m01, v2,
					m01, v1, v2,
				)

			case 3, 5, 6: // Exactly 2 edges split: rotate so unsplit edge is (v1, v2).
				switch mask {
				case 3: // unsplit is (v2, v0) -> rotate so v1,v2 = old v2,v0
					v0, v1, v2 = v1, v2, v0
				case 6: // unsplit is (v0, v1) -> rotate so v1,v2 = old v0,v1
					v0, v1, v2 = v2, v0, v1
				}
				// Split edges are (v0, v1) and (v2, v0); unsplit edge is (v1, v2).
				m01 := midpoint(v0, v1)
				m20 := midpoint(v2, v0)
				// Split the quad (m01, v1, v2, m20) along its shorter diagonal for triangle quality.
				if edgeDistSq64(out.Positions[m01], out.Positions[v2]) <= edgeDistSq64(out.Positions[m20], out.Positions[v1]) {
					nextIdx = append(nextIdx,
						v0, m01, m20,
						m01, v1, v2,
						m01, v2, m20,
					)
				} else {
					nextIdx = append(nextIdx,
						v0, m01, m20,
						m01, v1, m20,
						v1, v2, m20,
					)
				}
			}
		}
		out.Indices, out.Faces = nextIdx, nil
	}

	return out, nil
}

// edgeDistSq64 computes |a - b|^2 in float64. Because (a - b) == -(b - a) exactly in
// IEEE-754 floating point, edgeDistSq64(a, b) == edgeDistSq64(b, a) bit-for-bit.
func edgeDistSq64(a, b math3d.Vec3) float64 {
	dx := float64(a.X) - float64(b.X)
	dy := float64(a.Y) - float64(b.Y)
	dz := float64(a.Z) - float64(b.Z)
	return dx*dx + dy*dy + dz*dz
}

// appendMidpointMeshVertex appends the exact midpoint of vertices a and b (with a <= b
// guaranteed by caller) to mesh, interpolating every attribute symmetrically.
// Position uses 0.5*(a+b) in float64 so coincident geometric seam edges with opposite
// vertex orderings produce bit-identical midpoint coordinates.
func appendMidpointMeshVertex(mesh *Mesh, a, b uint32) uint32 {
	midF := func(x, y float32) float32 { return float32(0.5 * (float64(x) + float64(y))) }
	mid3 := func(x, y math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: midF(x.X, y.X), Y: midF(x.Y, y.Y), Z: midF(x.Z, y.Z)}
	}
	mid2 := func(x, y math3d.Vec2) math3d.Vec2 {
		return math3d.Vec2{X: midF(x.X, y.X), Y: midF(x.Y, y.Y)}
	}

	i := uint32(len(mesh.Positions))
	mesh.Positions = append(mesh.Positions, mid3(mesh.Positions[a], mesh.Positions[b]))

	if len(mesh.Normals) > 0 {
		na, nb := mesh.Normals[a], mesh.Normals[b]
		n := [3]float64{
			0.5 * (float64(na.X) + float64(nb.X)),
			0.5 * (float64(na.Y) + float64(nb.Y)),
			0.5 * (float64(na.Z) + float64(nb.Z)),
		}
		if v, ok := normalize3d(n); ok {
			mesh.Normals = append(mesh.Normals, vec3From64(v))
		} else {
			mesh.Normals = append(mesh.Normals, na)
		}
	}
	if len(mesh.UVs) > 0 {
		mesh.UVs = append(mesh.UVs, mid2(mesh.UVs[a], mesh.UVs[b]))
	}
	if len(mesh.UV2s) > 0 {
		mesh.UV2s = append(mesh.UV2s, mid2(mesh.UV2s[a], mesh.UV2s[b]))
	}
	for k, set := range mesh.ExtraUVs {
		if len(set) > 0 {
			mesh.ExtraUVs[k] = append(set, mid2(set[a], set[b]))
		}
	}
	if len(mesh.Tangents) > 0 {
		ta, tb := mesh.Tangents[a], mesh.Tangents[b]
		t := [3]float64{
			0.5 * (float64(ta.X) + float64(tb.X)),
			0.5 * (float64(ta.Y) + float64(tb.Y)),
			0.5 * (float64(ta.Z) + float64(tb.Z)),
		}
		outT := math3d.Vec4{X: ta.X, Y: ta.Y, Z: ta.Z, W: ta.W}
		if v, ok := normalize3d(t); ok {
			outT.X, outT.Y, outT.Z = float32(v[0]), float32(v[1]), float32(v[2])
		}
		mesh.Tangents = append(mesh.Tangents, outT)
	}
	if len(mesh.Colors) > 0 {
		ca, cb := uint32(mesh.Colors[a]), uint32(mesh.Colors[b])
		var c uint32
		for shift := 0; shift < 32; shift += 8 {
			x, y := ca>>shift&0xff, cb>>shift&0xff
			c |= ((x + y + 1) >> 1) << shift
		}
		mesh.Colors = append(mesh.Colors, core.Color(c))
	}
	if len(mesh.LinearColors) > 0 {
		ca, cb := mesh.LinearColors[a], mesh.LinearColors[b]
		mesh.LinearColors = append(mesh.LinearColors, math3d.Vec4{
			X: midF(ca.X, cb.X),
			Y: midF(ca.Y, cb.Y),
			Z: midF(ca.Z, cb.Z),
			W: midF(ca.W, cb.W),
		})
	}
	for k, set := range mesh.ExtraColors {
		if len(set) > 0 {
			ca, cb := set[a], set[b]
			mesh.ExtraColors[k] = append(set, math3d.Vec4{
				X: midF(ca.X, cb.X),
				Y: midF(ca.Y, cb.Y),
				Z: midF(ca.Z, cb.Z),
				W: midF(ca.W, cb.W),
			})
		}
	}
	for name, attr := range mesh.Custom {
		c := attr.Components
		for k := range c {
			attr.Data = append(attr.Data, midF(attr.Data[int(a)*c+k], attr.Data[int(b)*c+k]))
		}
		mesh.Custom[name] = attr
	}
	return i
}
