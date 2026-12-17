package scenemodel

import (
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// deformObject applies o.Deform to the geometry built for o: every part of the drawables from startDrawables on, each of their LOD levels, and the CSG collision meshes queued from startColliders on. Every deform measures its bounds once over the parts' finest meshes, so all parts, LOD levels and colliders of the object bend as one shape. Each deformed mesh is a fresh copy with its own MeshID and no canonical mesh key, so the shared primitive and CSG caches, and the GPU meshes the renderer shares through them, are never changed.
func (b *builder) deformObject(o *sceneformat.ObjectDoc, startDrawables, startColliders int) {
	drawables := b.built.Drawables[startDrawables:]
	colliders := b.pendingCSGColliders[startColliders:]
	if len(drawables) == 0 && len(colliders) == 0 {
		return
	}
	for _, doc := range o.Deform {
		bounds := math3d.AABBEmpty()
		for _, d := range drawables {
			for i := range d.Parts {
				bounds = bounds.Union(d.Parts[i].Mesh.Bounds())
			}
		}
		if len(drawables) == 0 {
			for i := range colliders {
				bounds = bounds.Union(colliders[i].mesh.Bounds())
			}
		}
		df, ok := newMeshDeform(doc, bounds)
		if !ok {
			continue
		}
		for _, d := range drawables {
			for i := range d.Parts {
				p := &d.Parts[i]
				if len(p.Mesh.LinearColors) == 0 && len(p.VertexColors) > 0 {
					p.Mesh.LinearColors = p.VertexColors
				}
				p.Mesh = df.apply(p.Mesh)
				if len(p.Mesh.LinearColors) > 0 {
					p.VertexColors = p.Mesh.LinearColors
				}
				for k := 1; k < len(p.LODs); k++ {
					if len(p.LODs[k].Mesh.LinearColors) == 0 && len(p.LODs[k].VertexColors) > 0 {
						p.LODs[k].Mesh.LinearColors = p.LODs[k].VertexColors
					}
					p.LODs[k].Mesh = df.apply(p.LODs[k].Mesh)
					if len(p.LODs[k].Mesh.LinearColors) > 0 {
						p.LODs[k].VertexColors = p.LODs[k].Mesh.LinearColors
					}
				}
			}
		}
		for i := range colliders {
			colliders[i].mesh = df.apply(colliders[i].mesh)
		}
	}
	for _, d := range drawables {
		bounds := math3d.AABBEmpty()
		for i := range d.Parts {
			p := &d.Parts[i]
			p.MeshID = b.allocUniqueMeshID()
			p.meshKey = meshKey{}
			for k := range p.LODs {
				lv := &p.LODs[k]
				if k == 0 {
					lv.Mesh, lv.MeshID, lv.VertexColors = p.Mesh, p.MeshID, p.VertexColors
				} else {
					lv.MeshID = b.allocUniqueMeshID()
				}
				lv.meshKey = meshKey{}
				lv.Triangles, lv.Vertices = meshTriCount(lv.Mesh), uint32(len(lv.Mesh.Positions))
				if k < len(p.lodLevels) {
					p.lodLevels[k].MeshID, p.lodLevels[k].Triangles, p.lodLevels[k].Vertices = lv.MeshID, lv.Triangles, lv.Vertices
				}
			}
			bounds = bounds.Union(p.Mesh.Bounds())
		}
		if d.Node != nil {
			d.Node.SetLocalBounds(bounds)
		}
	}
}

// meshDeform is one sceneformat.DeformDoc resolved against the bounds of the mesh it deforms.
type meshDeform struct {
	kind string
	// axis is the deform axis (0 x, 1 y, 2 z); side and other are the other two axes in right-handed cyclic order after axis, so a positive twist turns side towards other. dir is the axis a bend curves towards.
	axis, side, other, dir int
	// lo and length are the low end and the extent of the bounds along axis; from and to are the deformed range along axis, in the same units as lo.
	lo, length, from, to float64
	// slices is how many bands the mesh is cut into along axis before deforming.
	slices int
	// angle is the twist or bend in radians across the deformed range; factor is the taper.
	angle, factor float64
}

// newMeshDeform resolves d against bounds, reporting false when it cannot change the mesh: empty or flat bounds along its axis, or a zero angle or factor.
func newMeshDeform(d sceneformat.DeformDoc, bounds math3d.AABB) (meshDeform, bool) {
	axis := 1
	switch d.Axis {
	case "x":
		axis = 0
	case "z":
		axis = 2
	}
	lo, hi := float64(vecAxis(bounds.Min, axis)), float64(vecAxis(bounds.Max, axis))
	length := hi - lo
	if !(length > 0) || math.IsInf(length, 0) {
		return meshDeform{}, false
	}
	limLo, limHi := 0.0, 1.0
	if d.Limits != nil {
		limLo, limHi = float64(d.Limits[0]), float64(d.Limits[1])
	}
	slices := d.Slices
	if slices == 0 {
		slices = sceneformat.DefaultDeformSlices
	}
	// A bend curves the y axis and the z axis towards +X, and the x axis towards +Y.
	dir := 0
	if axis == 0 {
		dir = 1
	}
	m := meshDeform{
		kind:   d.Kind,
		axis:   axis,
		side:   (axis + 1) % 3,
		other:  (axis + 2) % 3,
		dir:    dir,
		lo:     lo,
		length: length,
		from:   lo + limLo*length,
		to:     lo + limHi*length,
		slices: slices,
		angle:  float64(d.Angle) * math.Pi / 180,
		factor: float64(d.Factor),
	}
	switch d.Kind {
	case sceneformat.DeformTwist, sceneformat.DeformBend:
		return m, m.angle != 0
	case sceneformat.DeformTaper:
		return m, m.factor != 0
	}
	return meshDeform{}, false
}

// apply returns a deformed copy of mesh: cut into bands along the axis, then each vertex moved, its normal transformed by the inverse transpose of the deform's Jacobian and its tangent by the Jacobian. The input mesh is not changed.
func (m meshDeform) apply(mesh render3d.Mesh) render3d.Mesh {
	out := cloneMesh(mesh)
	if len(out.Indices) == 0 {
		out.Indices = make([]uint32, len(out.Positions)/3*3)
		for i := range out.Indices {
			out.Indices[i] = uint32(i)
		}
	}
	for k := 1; k < m.slices; k++ {
		out = slicePlane(out, m.axis, float32(m.lo+m.length*float64(k)/float64(m.slices)))
	}
	h := m.length * 1e-4
	for i, p := range out.Positions {
		v := [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
		out.Positions[i] = vec3From(m.point(v))
		if len(out.Normals) == 0 && len(out.Tangents) == 0 {
			continue
		}
		var jac [3][3]float64 // jac[r][c] is d(out_r)/d(in_c).
		for c := 0; c < 3; c++ {
			a, b := v, v
			a[c] += h
			b[c] -= h
			pa, pb := m.point(a), m.point(b)
			for r := 0; r < 3; r++ {
				jac[r][c] = (pa[r] - pb[r]) / (2 * h)
			}
		}
		var n [3]float64
		if len(out.Normals) > 0 {
			nv := out.Normals[i]
			n = transformNormal(jac, [3]float64{float64(nv.X), float64(nv.Y), float64(nv.Z)})
			out.Normals[i] = vec3From(n)
		}
		if len(out.Tangents) > 0 {
			t := out.Tangents[i]
			tv := mulMat(jac, [3]float64{float64(t.X), float64(t.Y), float64(t.Z)})
			if len(out.Normals) > 0 {
				d := dot3(tv, n)
				tv = [3]float64{tv[0] - n[0]*d, tv[1] - n[1]*d, tv[2] - n[2]*d}
			}
			if tv, ok := normalize3(tv); ok {
				out.Tangents[i] = math3d.Vec4{X: float32(tv[0]), Y: float32(tv[1]), Z: float32(tv[2]), W: t.W}
			}
		}
	}
	return out
}

// point returns where the deform moves the object-space point p.
func (m meshDeform) point(p [3]float64) [3]float64 {
	u := p[m.axis]
	span := m.to - m.from
	clamped := min(max(u, m.from), m.to)
	t := (clamped - m.from) / span
	switch m.kind {
	case sceneformat.DeformTwist:
		s, c := math.Sincos(m.angle * t)
		a, b := p[m.side], p[m.other]
		p[m.side], p[m.other] = a*c-b*s, a*s+b*c
	case sceneformat.DeformTaper:
		k := 1 + m.factor*t
		p[m.side] *= k
		p[m.other] *= k
	case sceneformat.DeformBend:
		// The deformed range becomes a circular arc of radius r that keeps its length, starting at from and curving towards +dir; beyond the range the mesh follows the arc's end tangent.
		r := span / m.angle
		phi := m.angle * t
		s, c := math.Sincos(phi)
		w := p[m.dir]
		p[m.dir] = r - (r-w)*c
		p[m.axis] = m.from + (r-w)*s
		if extra := u - clamped; extra != 0 {
			p[m.dir] += extra * s
			p[m.axis] += extra * c
		}
	}
	return p
}

// transformNormal returns the unit normal n transformed by the cofactor matrix of jac, which is the inverse transpose scaled by the determinant and stays defined where the deform collapses a direction. It keeps n when the result has no length.
func transformNormal(jac [3][3]float64, n [3]float64) [3]float64 {
	col := func(c int) [3]float64 { return [3]float64{jac[0][c], jac[1][c], jac[2][c]} }
	c0, c1, c2 := col(0), col(1), col(2)
	// The cofactor matrix's columns are the cross products of the Jacobian's columns.
	k0, k1, k2 := cross3(c1, c2), cross3(c2, c0), cross3(c0, c1)
	out := [3]float64{
		k0[0]*n[0] + k1[0]*n[1] + k2[0]*n[2],
		k0[1]*n[0] + k1[1]*n[1] + k2[1]*n[2],
		k0[2]*n[0] + k1[2]*n[1] + k2[2]*n[2],
	}
	if v, ok := normalize3(out); ok {
		return v
	}
	return n
}

// slicePlane returns mesh with every triangle that crosses the plane where the axis coordinate equals at split along it. A new vertex interpolates every attribute of its edge's two vertices, and a triangle edge shared by two triangles gets one new vertex, so smooth shading stays smooth.
func slicePlane(mesh render3d.Mesh, axis int, at float32) render3d.Mesh {
	eps := float32(1e-6) * max(1, abs32(at))
	side := func(i uint32) int {
		d := vecAxis(mesh.Positions[i], axis) - at
		switch {
		case d > eps:
			return 1
		case d < -eps:
			return -1
		}
		return 0
	}
	type edge struct{ a, b uint32 }
	cut := make(map[edge]uint32)
	split := func(a, b uint32) uint32 {
		if a > b {
			a, b = b, a
		}
		if v, ok := cut[edge{a, b}]; ok {
			return v
		}
		pa, pb := vecAxis(mesh.Positions[a], axis), vecAxis(mesh.Positions[b], axis)
		v := appendLerpVertex(&mesh, a, b, (at-pa)/(pb-pa))
		cut[edge{a, b}] = v
		return v
	}
	idx := mesh.Indices
	out := make([]uint32, 0, len(idx))
	for t := 0; t+2 < len(idx); t += 3 {
		v := [3]uint32{idx[t], idx[t+1], idx[t+2]}
		s := [3]int{side(v[0]), side(v[1]), side(v[2])}
		pos, neg := 0, 0
		for _, x := range s {
			if x > 0 {
				pos++
			} else if x < 0 {
				neg++
			}
		}
		if pos == 0 || neg == 0 {
			out = append(out, v[0], v[1], v[2])
			continue
		}
		// Rotate the triangle, keeping its winding, so v0 is the vertex on the plane, or else the one alone on its side.
		onPlane := pos+neg == 2
		for r := 0; r < 2; r++ {
			if (onPlane && s[0] == 0) || (!onPlane && s[0] != s[1] && s[0] != s[2]) {
				break
			}
			v = [3]uint32{v[1], v[2], v[0]}
			s = [3]int{s[1], s[2], s[0]}
		}
		if s[0] == 0 {
			p12 := split(v[1], v[2])
			out = append(out, v[0], v[1], p12, v[0], p12, v[2])
			continue
		}
		p01, p02 := split(v[0], v[1]), split(v[0], v[2])
		out = append(out, v[0], p01, p02, p01, v[1], v[2], p01, v[2], p02)
	}
	mesh.Indices = out
	return mesh
}

// appendLerpVertex appends to mesh the vertex a fraction f of the way from vertex a to vertex b, interpolating every attribute the mesh has, and returns its index.
func appendLerpVertex(mesh *render3d.Mesh, a, b uint32, f float32) uint32 {
	lerp := func(x, y float32) float32 { return x + (y-x)*f }
	lerp3 := func(x, y math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: lerp(x.X, y.X), Y: lerp(x.Y, y.Y), Z: lerp(x.Z, y.Z)}
	}
	lerp2 := func(x, y math3d.Vec2) math3d.Vec2 { return math3d.Vec2{X: lerp(x.X, y.X), Y: lerp(x.Y, y.Y)} }
	i := uint32(len(mesh.Positions))
	mesh.Positions = append(mesh.Positions, lerp3(mesh.Positions[a], mesh.Positions[b]))
	if len(mesh.Normals) > 0 {
		n := lerp3(mesh.Normals[a], mesh.Normals[b])
		if v, ok := normalize3([3]float64{float64(n.X), float64(n.Y), float64(n.Z)}); ok {
			n = vec3From(v)
		} else {
			n = mesh.Normals[a]
		}
		mesh.Normals = append(mesh.Normals, n)
	}
	if len(mesh.UVs) > 0 {
		mesh.UVs = append(mesh.UVs, lerp2(mesh.UVs[a], mesh.UVs[b]))
	}
	if len(mesh.UV2s) > 0 {
		mesh.UV2s = append(mesh.UV2s, lerp2(mesh.UV2s[a], mesh.UV2s[b]))
	}
	if len(mesh.Tangents) > 0 {
		ta, tb := mesh.Tangents[a], mesh.Tangents[b]
		t := math3d.Vec4{X: lerp(ta.X, tb.X), Y: lerp(ta.Y, tb.Y), Z: lerp(ta.Z, tb.Z), W: ta.W}
		if v, ok := normalize3([3]float64{float64(t.X), float64(t.Y), float64(t.Z)}); ok {
			t.X, t.Y, t.Z = float32(v[0]), float32(v[1]), float32(v[2])
		} else {
			t = ta
		}
		mesh.Tangents = append(mesh.Tangents, t)
	}
	if len(mesh.Colors) > 0 {
		ca, cb := uint32(mesh.Colors[a]), uint32(mesh.Colors[b])
		var c uint32
		for shift := 0; shift < 32; shift += 8 {
			x, y := float32(ca>>shift&0xff), float32(cb>>shift&0xff)
			c |= uint32(min(max(lerp(x, y)+0.5, 0), 255)) << shift
		}
		mesh.Colors = append(mesh.Colors, core.Color(c))
	}
	if len(mesh.LinearColors) > 0 {
		ca, cb := mesh.LinearColors[a], mesh.LinearColors[b]
		mesh.LinearColors = append(mesh.LinearColors, math3d.Vec4{
			X: lerp(ca.X, cb.X),
			Y: lerp(ca.Y, cb.Y),
			Z: lerp(ca.Z, cb.Z),
			W: lerp(ca.W, cb.W),
		})
	}
	for name, attr := range mesh.Custom {
		c := attr.Components
		for k := range c {
			attr.Data = append(attr.Data, lerp(attr.Data[int(a)*c+k], attr.Data[int(b)*c+k]))
		}
		mesh.Custom[name] = attr
	}
	return i
}

// cloneMesh returns a copy of m that shares no slice with it.
func cloneMesh(m render3d.Mesh) render3d.Mesh {
	return render3d.Mesh{
		Positions:    append([]math3d.Vec3(nil), m.Positions...),
		Normals:      append([]math3d.Vec3(nil), m.Normals...),
		UVs:          append([]math3d.Vec2(nil), m.UVs...),
		Indices:      append([]uint32(nil), m.Indices...),
		Colors:       append([]core.Color(nil), m.Colors...),
		LinearColors: append([]math3d.Vec4(nil), m.LinearColors...),
		Tangents:     append([]math3d.Vec4(nil), m.Tangents...),
		UV2s:         append([]math3d.Vec2(nil), m.UV2s...),
		Custom:       cloneCustom(m.Custom),
	}
}

func vecAxis(v math3d.Vec3, axis int) float32 {
	switch axis {
	case 0:
		return v.X
	case 2:
		return v.Z
	}
	return v.Y
}

func vec3From(v [3]float64) math3d.Vec3 {
	return math3d.Vec3{X: float32(v[0]), Y: float32(v[1]), Z: float32(v[2])}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func mulMat(m [3][3]float64, v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

func normalize3(v [3]float64) ([3]float64, bool) {
	l := math.Sqrt(dot3(v, v))
	if !(l > 1e-12) {
		return v, false
	}
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}, true
}
