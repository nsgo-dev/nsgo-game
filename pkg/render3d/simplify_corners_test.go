package render3d

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// addHardQuad appends the quad a, b, c, d with vertices of its own, normals na at a and b and nb at c and d, UVs that span uv0 to uv1, and part as the _PART attribute, which tells the attribute sides of one position apart.
func addHardQuad(m *Mesh, a, b, c, d, na, nb math3d.Vec3, uv0, uv1 math3d.Vec2, part float32) {
	base := uint32(len(m.Positions))
	m.Positions = append(m.Positions, a, b, c, d)
	m.Normals = append(m.Normals, na, na, nb, nb)
	m.UVs = append(m.UVs, uv0, math3d.Vec2{X: uv0.X, Y: uv1.Y}, uv1, math3d.Vec2{X: uv1.X, Y: uv0.Y})
	m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	if m.Custom == nil {
		m.Custom = map[string]VertexAttribute{"_PART": {Format: VertexAttributeFloat, Components: 1}}
	}
	at := m.Custom["_PART"]
	at.Data = append(at.Data, part, part, part, part)
	m.Custom["_PART"] = at
}

// addHardBox appends a box around c with half extents h, a normal per face and faces of n by n quads. The _PART of face f is part + f.
func addHardBox(m *Mesh, c, h math3d.Vec3, n int, part float32) {
	axes := [3]math3d.Vec3{{X: h.X}, {Y: h.Y}, {Z: h.Z}}
	for f := range 6 {
		out, u, v := axes[f/2], axes[(f/2+1)%3], axes[(f/2+2)%3]
		if f%2 == 1 {
			out, u, v = out.Scale(-1), v, u
		}
		normal := out.Norm()
		at := func(i, j int) math3d.Vec3 {
			return c.Add(out).Add(u.Scale(2*float32(i)/float32(n) - 1)).Add(v.Scale(2*float32(j)/float32(n) - 1))
		}
		for i := range n {
			for j := range n {
				uv := func(i, j int) math3d.Vec2 {
					return math3d.Vec2{X: part + float32(f) + float32(j)/float32(n), Y: float32(i) / float32(n)}
				}
				addHardQuad(m, at(i, j), at(i+1, j), at(i+1, j+1), at(i, j+1), normal, normal, uv(i, j), uv(i+1, j+1), part+float32(f))
			}
		}
	}
}

// makeHardBoxes builds count separate boxes in a grid, of 12, 48 and 108 triangles in turn.
func makeHardBoxes(count int) Mesh {
	var m Mesh
	side := int(math.Ceil(math.Sqrt(float64(count))))
	for i := range count {
		h := 0.5 + float32(i%7)*0.1
		addHardBox(&m, math3d.Vec3{X: float32(i%side) * 3, Z: float32(i/side) * 3}, math3d.Vec3{X: h, Y: h, Z: h}, 1+i%3, 0)
	}
	return m
}

// addRevolved revolves the profile of (radius, height) points around the Y axis in segs segments, each stretch of it a hard-edged strip with _PART part + its index: normals run smoothly around the axis, or are one per quad when flat.
func addRevolved(m *Mesh, profile [][2]float64, segs int, flat bool, part float32) {
	at := func(i int, p [2]float64) math3d.Vec3 {
		a := 2 * math.Pi * float64(i%segs) / float64(segs)
		return math3d.Vec3{X: float32(p[0] * math.Cos(a)), Y: float32(p[1]), Z: float32(p[0] * math.Sin(a))}
	}
	for k := range len(profile) - 1 {
		p, q := profile[k], profile[k+1]
		dr, dy := q[0]-p[0], q[1]-p[1]
		l := math.Hypot(dr, dy)
		normal := func(i float64) math3d.Vec3 {
			a := 2 * math.Pi * i / float64(segs)
			return math3d.Vec3{X: float32(dy / l * math.Cos(a)), Y: float32(-dr / l), Z: float32(dy / l * math.Sin(a))}
		}
		for i := range segs {
			na, nb := normal(float64(i)), normal(float64((i+1)%segs))
			if flat {
				na = normal(float64(i) + 0.5)
				nb = na
			}
			// The UVs run once around the axis, with a seam where they meet.
			u := part + float32(k)
			addHardQuad(m, at(i, p), at(i, q), at(i+1, q), at(i+1, p), na, nb, math3d.Vec2{X: u + float32(i)/float32(segs)}, math3d.Vec2{X: u + float32(i+1)/float32(segs), Y: 1}, part+float32(k))
		}
	}
}

const (
	bandCylinderRadius = 0.32
	bandHeight         = 0.3
)

// makeBandedCylinder builds an open cylinder of 8 rows (_PART 0 to 7) with a band 0.01 thick around it (_PART from 8), whose hard-edged sides start on the cylinder. A closed band has an inner side too.
func makeBandedCylinder(flat, closed bool) Mesh {
	var m Mesh
	var body [][2]float64
	for i := range 9 {
		body = append(body, [2]float64{bandCylinderRadius, 0.6 * float64(i) / 8})
	}
	// The body is one smooth surface: a single strip per row, whose normals agree across rows.
	addRevolved(&m, body, 32, false, 0)
	at := m.Custom["_PART"]
	clear(at.Data)
	clear(m.UVs)
	const outer = bandCylinderRadius + 0.01
	profile := [][2]float64{{bandCylinderRadius, 0.27}, {outer, 0.27}, {outer, 0.33}, {bandCylinderRadius, 0.33}}
	if closed {
		profile = append(profile, profile[0])
	}
	addRevolved(&m, profile, 32, flat, 8)
	return m
}

// splitWrap moves the end of every strip addRevolved closed a hair off its start, as sin(2 Pi) does in a mesh that does not reuse the first column, so that each strip is a sheet with two more open borders.
func splitWrap(m *Mesh) {
	for q := 0; q+3 < len(m.Positions); q += 4 {
		for _, k := range [2]int{2, 3} {
			if p := &m.Positions[q+k]; p.Z == 0 && p.X > 0 {
				p.Z = -1e-16
			}
		}
	}
}

// makeChartedTorus builds a smooth torus of 48 by 24 quads unwrapped into charts of 2 by 2, so that four charts meet at every other vertex.
func makeChartedTorus() Mesh {
	const a, b = 48, 24
	var m Mesh
	vertex := func(i, j int) (pos, normal math3d.Vec3) {
		su, cu := math.Sincos(2 * math.Pi * float64(i%a) / a)
		sv, cv := math.Sincos(2 * math.Pi * float64(j%b) / b)
		r := 1 + 0.4*cv
		return math3d.Vec3{X: float32(r * cu), Y: float32(0.4 * sv), Z: float32(r * su)}, math3d.Vec3{X: float32(cv * cu), Y: float32(sv), Z: float32(cv * su)}
	}
	for i := range a {
		for j := range b {
			chart := float32(i/2*b + j/2)
			base := uint32(len(m.Positions))
			for _, c := range [4][2]int{{0, 0}, {0, 1}, {1, 1}, {1, 0}} {
				p, n := vertex(i+c[0], j+c[1])
				m.Positions = append(m.Positions, p)
				m.Normals = append(m.Normals, n)
				m.UVs = append(m.UVs, math3d.Vec2{X: chart + float32(i%2+c[0])/4, Y: float32(j%2+c[1]) / 4})
			}
			m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
		}
	}
	return m
}

func simplifyPositionIDs(m Mesh) []int32 {
	ids := make(map[posKey]int32)
	out := make([]int32, len(m.Positions))
	for i, p := range m.Positions {
		k := makePosKey(p)
		id, ok := ids[k]
		if !ok {
			id = int32(len(ids))
			ids[k] = id
		}
		out[i] = id
	}
	return out
}

// assertConsistentWinding checks that no triangle is degenerate and no two triangles run along an edge in the same direction, which a flipped triangle would.
func assertConsistentWinding(t *testing.T, m Mesh) {
	t.Helper()
	ids := simplifyPositionIDs(m)
	seen := make(map[[2]int32]bool, len(m.Indices))
	for i := 0; i+2 < len(m.Indices); i += 3 {
		tri := [3]int32{ids[m.Indices[i]], ids[m.Indices[i+1]], ids[m.Indices[i+2]]}
		if tri[0] == tri[1] || tri[1] == tri[2] || tri[2] == tri[0] {
			t.Fatalf("triangle %d is degenerate", i/3)
		}
		for k := range 3 {
			e := [2]int32{tri[k], tri[(k+1)%3]}
			if seen[e] {
				t.Fatalf("triangle %d runs along edge %v in the direction another one does", i/3, e)
			}
			seen[e] = true
		}
	}
}

// signedVolume is the volume the triangles of a closed mesh enclose, negative when they face inwards.
func signedVolume(m Mesh) float64 {
	v := 0.0
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := vec3ToD(m.Positions[m.Indices[i]]), vec3ToD(m.Positions[m.Indices[i+1]]), vec3ToD(m.Positions[m.Indices[i+2]])
		v += a.dot(b.cross(c)) / 6
	}
	return v
}

// maxSurfaceDistance returns the largest distance to the surface of b from the centroids and vertices of the triangles of a.
func maxSurfaceDistance(a, b Mesh) float64 {
	worst := 0.0
	for i := 0; i+2 < len(a.Indices); i += 3 {
		p := [3]vec3d{vec3ToD(a.Positions[a.Indices[i]]), vec3ToD(a.Positions[a.Indices[i+1]]), vec3ToD(a.Positions[a.Indices[i+2]])}
		for _, q := range [4]vec3d{p[0], p[1], p[2], p[0].add(p[1]).add(p[2]).scale(1.0 / 3)} {
			best := math.Inf(1)
			for j := 0; j+2 < len(b.Indices); j += 3 {
				best = min(best, pointTriangleDistSq(q, vec3ToD(b.Positions[b.Indices[j]]), vec3ToD(b.Positions[b.Indices[j+1]]), vec3ToD(b.Positions[b.Indices[j+2]])))
			}
			worst = max(worst, best)
		}
	}
	return math.Sqrt(worst)
}

// outerRadius returns how far from the Y axis the triangles whose _PART passes keep reach at height y in the direction of angle a, or -1 where they leave a gap.
func outerRadius(m Mesh, y, a float64, keep func(part float32) bool) float64 {
	dir := vec3d{math.Cos(a), 0, math.Sin(a)}
	best := -1.0
	for i := 0; i+2 < len(m.Indices); i += 3 {
		if !keep(m.Custom["_PART"].Data[m.Indices[i]]) {
			continue
		}
		p := vec3ToD(m.Positions[m.Indices[i]])
		e1, e2 := vec3ToD(m.Positions[m.Indices[i+1]]).sub(p), vec3ToD(m.Positions[m.Indices[i+2]]).sub(p)
		h := dir.cross(e2)
		det := e1.dot(h)
		if math.Abs(det) < 1e-15 {
			continue
		}
		s := vec3d{0, y, 0}.sub(p)
		u := s.dot(h) / det
		q := s.cross(e1)
		v := dir.dot(q) / det
		if u >= -1e-6 && v >= -1e-6 && u+v <= 1+1e-6 {
			best = max(best, e2.dot(q)/det)
		}
	}
	return best
}

func TestSimplifyMeshHardCorners(t *testing.T) {
	box := func(n int) Mesh {
		var m Mesh
		addHardBox(&m, math3d.Vec3{}, math3d.Vec3{X: 1, Y: 1, Z: 1}, n, 0)
		return m
	}
	cases := []struct {
		name string
		mesh Mesh
		// ratio to want triangles, the count SimplifyMesh reaches.
		levels map[float32]int
		// exact levels stay on the source surface.
		exact []float32
	}{
		{"box", box(1), map[float32]int{0.5: 6, 0.34: 4, 0.1: 4}, nil},
		{"grid-faced cube", box(8), map[float32]int{0.5: 384, 0.25: 192, 0.1: 77, 0.0157: 12, 0.01: 8}, []float32{0.5, 0.25, 0.1, 0.0157}},
		{"many small boxes", makeHardBoxes(36), map[float32]int{0.5: 1008, 0.25: 504, 0.1: 202}, []float32{0.5, 0.25}},
	}
	for _, tc := range cases {
		for ratio, want := range tc.levels {
			t.Run(fmt.Sprintf("%s/%v", tc.name, ratio), func(t *testing.T) {
				out, err := SimplifyMesh(tc.mesh, SimplifyOptions{Ratio: ratio})
				if err != nil {
					t.Fatal(err)
				}
				// A collapse takes two triangles, so an odd target is missed by one.
				if got := len(out.Indices) / 3; got > want || got < want-1 {
					t.Errorf("%d of %d triangles, want %d", got, len(tc.mesh.Indices)/3, want)
				}
				assertClosedManifold(t, tc.name, out)
				assertConsistentWinding(t, out)
				if v := signedVolume(out); !(v > 0) {
					t.Errorf("signed volume %v, want the faces to look outwards", v)
				}
				for i, n := range out.Normals {
					// Face f of every box has _PART f and one axis as its normal.
					f := int(out.Custom["_PART"].Data[i])
					var want math3d.Vec3
					s := float32(1 - f%2*2)
					switch f / 2 {
					case 0:
						want.X = s
					case 1:
						want.Y = s
					default:
						want.Z = s
					}
					if n != want {
						t.Fatalf("vertex %d of face %d has normal %v, want %v", i, f, n, want)
					}
				}
				if slices.Contains(tc.exact, ratio) {
					if d := max(maxSurfaceDistance(tc.mesh, out), maxSurfaceDistance(out, tc.mesh)); !(d <= 1e-6) {
						t.Errorf("surface moved by %v, want it kept", d)
					}
				}
			})
		}
	}
}

func TestSimplifyMeshHardEdgedBand(t *testing.T) {
	for _, tc := range []struct{ flat, closed, split bool }{
		{flat: false}, {flat: true}, {closed: true}, {flat: true, closed: true}, {split: true}, {flat: true, split: true},
	} {
		flat, closed := tc.flat, tc.closed
		src := makeBandedCylinder(flat, closed)
		if tc.split {
			splitWrap(&src)
		}
		for _, ratio := range []float32{0.5, 0.25} {
			t.Run(fmt.Sprintf("flat=%v/closed=%v/split=%v/%v", flat, closed, tc.split, ratio), func(t *testing.T) {
				out, err := SimplifyMesh(src, SimplifyOptions{Ratio: ratio})
				if err != nil {
					t.Fatal(err)
				}
				srcTris := len(src.Indices) / 3
				want := int(math.Round(float64(srcTris) * float64(ratio)))
				if got := len(out.Indices) / 3; got > want || got < want-1 {
					t.Errorf("%d of %d triangles, want %d", got, srcTris, want)
				}
				assertConsistentWinding(t, out)
				for deg := range 360 {
					if tc.split && deg == 0 {
						continue // the two borders meet here
					}
					a := float64(deg) * math.Pi / 180
					for _, y := range []float64{bandHeight - 0.02, bandHeight, bandHeight + 0.02} {
						band := outerRadius(out, y, a, func(p float32) bool { return p >= 8 })
						body := outerRadius(out, y, a, func(p float32) bool { return p < 8 })
						if !(band >= 0) || !(body >= 0) {
							t.Fatalf("gap at %d degrees, height %v: band %v, cylinder %v", deg, y, band, body)
						}
						if !(band > body) {
							t.Fatalf("band at %v lies inside the cylinder at %v, %d degrees, height %v", band, body, deg, y)
						}
					}
				}
				for i, n := range out.Normals {
					// The sides of the band face along the axis and everything else away from it.
					part := out.Custom["_PART"].Data[i]
					if side := part == 8 || part == 10; side && !(math.Abs(float64(n.Y)) >= 0.999) || !side && !(math.Abs(float64(n.Y)) <= 0.001) {
						t.Fatalf("vertex %d of part %v has normal %v, averaged across a hard edge", i, part, n)
					}
				}
			})
		}
	}
}

// TestSimplifyMeshBandLimits covers the options that stop a band's sides from dissolving.
func TestSimplifyMeshBandLimits(t *testing.T) {
	src := makeBandedCylinder(false, false)
	border := func(m Mesh) map[posKey]struct{} {
		ps, _ := collectParallelOpenBorders(m.Positions, m.Indices)
		return ps
	}
	locked, err := SimplifyMesh(src, SimplifyOptions{Ratio: 0.1, LockBorder: true})
	if err != nil {
		t.Fatal(err)
	}
	if want, got := border(src), border(locked); len(got) != len(want) {
		t.Errorf("LockBorder left %d of %d border vertices", len(got), len(want))
	} else {
		for p := range want {
			if _, ok := got[p]; !ok {
				t.Fatalf("LockBorder moved border vertex %v", p)
			}
		}
	}
	const maxError = 0.004
	bounded, err := SimplifyMesh(src, SimplifyOptions{Ratio: 0.01, MaxError: maxError})
	if err != nil {
		t.Fatal(err)
	}
	if d := maxSurfaceDistance(src, bounded); !(d <= 2*maxError) {
		t.Errorf("MaxError %v gave up surface %v away", maxError, d)
	}
	if got, all := len(bounded.Indices), len(src.Indices); got >= all*3/4 {
		t.Errorf("MaxError %v kept %d of %d triangles", maxError, got/3, all/3)
	}
	var box Mesh
	addHardBox(&box, math3d.Vec3{}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 4, 0)
	cube, err := SimplifyMesh(box, SimplifyOptions{Ratio: 0.01, MaxError: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(cube.Indices) / 3; got != 12 {
		t.Errorf("a box within MaxError has %d triangles, want its 12", got)
	}
}

// TestSimplifyMeshChartCorners checks that a smooth surface cut into small charts reaches its ratio, and that its charts stay apart.
func TestSimplifyMeshChartCorners(t *testing.T) {
	src := makeChartedTorus()
	for _, ratio := range []float32{0.5, 0.25, 0.1} {
		out, err := SimplifyMesh(src, SimplifyOptions{Ratio: ratio})
		if err != nil {
			t.Fatal(err)
		}
		want := int(math.Round(float64(len(src.Indices)/3) * float64(ratio)))
		if got := len(out.Indices) / 3; got > want || got < want-1 {
			t.Errorf("ratio %v: %d triangles, want %d", ratio, got, want)
		}
		assertClosedManifold(t, "charted torus", out)
		assertConsistentWinding(t, out)
		for i := 0; i+2 < len(out.Indices); i += 3 {
			var chart [3]float64
			for k := range 3 {
				uv := out.UVs[out.Indices[i+k]]
				chart[k] = math.Floor(float64(uv.X))
				if fx := float64(uv.X) - chart[k]; !(fx <= 0.5) || !(uv.Y >= 0) || !(uv.Y <= 0.5) {
					t.Fatalf("ratio %v: UV %v lies outside every chart", ratio, uv)
				}
			}
			if chart[0] != chart[1] || chart[1] != chart[2] {
				t.Fatalf("ratio %v: triangle %d spans charts %v", ratio, i/3, chart)
			}
		}
	}
}

// TestSimplifyMeshTouchingParts checks that boxes that share only a corner position stay two closed boxes.
func TestSimplifyMeshTouchingParts(t *testing.T) {
	var src Mesh
	one := math3d.Vec3{X: 1, Y: 1, Z: 1}
	addHardBox(&src, one, one, 3, 0)
	addHardBox(&src, one.Scale(-1), one, 3, 6)
	out, err := SimplifyMesh(src, SimplifyOptions{Ratio: 0.01})
	if err != nil {
		t.Fatal(err)
	}
	assertClosedManifold(t, "touching boxes", out)
	assertConsistentWinding(t, out)
	if !slices.Contains(out.Positions, math3d.Vec3{}) {
		t.Error("the corner the boxes share moved")
	}
	if got := len(out.Indices) / 3; got != 8 {
		t.Errorf("%d triangles, want two tetrahedra", got)
	}
}

func TestSimplifySkinnedMeshHardCorners(t *testing.T) {
	src := makeHardBoxes(36)
	skin := SkinnedMesh{Positions: src.Positions, Normals: src.Normals, UVs: src.UVs, Indices: src.Indices, JointCount: 3}
	for _, p := range src.Positions {
		// The weights follow the height, so the corners of a box differ and every side of a position agrees.
		w := min(max(0.5+0.4*p.Y, 0), 1)
		skin.Joints = append(skin.Joints, [4]uint16{0, 1, 2, 0})
		skin.Weights = append(skin.Weights, math3d.Vec4{X: w, Y: 1 - w})
	}
	out, err := SimplifySkinnedMesh(skin, SimplifyOptions{Ratio: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(out.Indices)/3, 202; got > want || got < want-1 {
		t.Errorf("%d triangles, want %d", got, want)
	}
	ids := simplifyPositionIDs(Mesh{Positions: out.Positions})
	first := make(map[int32]int)
	for i, id := range ids {
		j, ok := first[id]
		if !ok {
			first[id] = i
			continue
		}
		if out.Joints[i] != out.Joints[j] || out.Weights[i] != out.Weights[j] {
			t.Fatalf("sides of position %v follow different joints and would tear open: %v %v, %v %v", out.Positions[i], out.Joints[i], out.Weights[i], out.Joints[j], out.Weights[j])
		}
	}
	for i, n := range out.Normals {
		if ax, ay, az := math.Abs(float64(n.X)), math.Abs(float64(n.Y)), math.Abs(float64(n.Z)); max(ax, ay, az) != 1 || ax+ay+az != 1 {
			t.Fatalf("vertex %d has normal %v, averaged across a hard edge", i, n)
		}
	}
}

// TestSimplifyMeshParallelHardCorners runs hard-surface meshes dense enough for the clustered path.
func TestSimplifyMeshParallelHardCorners(t *testing.T) {
	boxes := makeHardBoxes(900)
	// Boxes above a rolling ground that has most of the triangles to spare.
	var mixed Mesh
	height := func(i, j int) math3d.Vec3 {
		return math3d.Vec3{X: float32(i), Y: float32(3*math.Sin(float64(i)*0.1)*math.Cos(float64(j)*0.13)) - 8, Z: float32(j)}
	}
	up := math3d.Vec3{Y: 1}
	for i := range 100 {
		for j := range 100 {
			addHardQuad(&mixed, height(i, j), height(i, j+1), height(i+1, j+1), height(i+1, j), up, up, math3d.Vec2{}, math3d.Vec2{}, 0)
		}
	}
	for i := range 100 {
		addHardBox(&mixed, math3d.Vec3{X: float32(i%10) * 10, Z: float32(i/10) * 10}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 2, 1)
	}
	for _, tc := range []struct {
		name  string
		mesh  Mesh
		ratio float32
		boxes int
	}{
		{"boxes", boxes, 0.1, 0},
		{"boxes over ground", mixed, 0.25, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srcTris := len(tc.mesh.Indices) / 3
			if srcTris < simplifyParallelMinTris {
				t.Fatalf("setup: %d triangles stay on the single-pass path", srcTris)
			}
			in := simplifyInput{positions: tc.mesh.Positions, normals: tc.mesh.Normals, uvs: tc.mesh.UVs, custom: tc.mesh.Custom, indices: tc.mesh.Indices}
			opts := SimplifyOptions{Ratio: tc.ratio}
			ref, err := simplifyCoreWithWorkers(in, opts, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, workers := range []int{2, 4, 8} {
				got, err := simplifyCoreWithWorkers(in, opts, workers)
				if err != nil {
					t.Fatal(err)
				}
				assertSimplifyOutputsEqual(t, fmt.Sprintf("workers=%d", workers), ref, got)
			}
			out := Mesh{Positions: ref.positions, Normals: ref.normals, UVs: ref.uvs, Custom: ref.custom, Indices: ref.indices}
			if err := out.Validate(); err != nil {
				t.Fatal(err)
			}
			want := int(math.Round(float64(srcTris) * float64(tc.ratio)))
			if got := len(out.Indices) / 3; got > want || got < want-1 {
				t.Errorf("%d of %d triangles, want %d", got, srcTris, want)
			}
			assertConsistentWinding(t, out)
			if tc.boxes == 0 {
				assertClosedManifold(t, tc.name, out)
				return
			}
			corners := make(map[posKey]struct{})
			for i, p := range out.Positions {
				if out.Custom["_PART"].Data[i] > 0 {
					corners[makePosKey(p)] = struct{}{}
				}
			}
			for i := range tc.boxes {
				for c := range 8 {
					p := math3d.Vec3{X: float32(i%10)*10 + float32(c&1*2-1), Y: float32(c>>1&1*2 - 1), Z: float32(i/10)*10 + float32(c>>2*2-1)}
					if _, ok := corners[makePosKey(p)]; !ok {
						t.Fatalf("box %d lost its corner %v while the ground had triangles to spare", i, p)
					}
				}
			}
		})
	}
}

// makeSheet builds an open sheet of n by n cells over [0, n] x [0, n] with waves of the given amplitude, either faceted, with one normal per triangle, or welded without normals.
func makeSheet(n int, amp float64, faceted bool) Mesh {
	at := func(i, j int) math3d.Vec3 {
		x, z := float64(i), float64(j)
		return math3d.Vec3{X: float32(x), Y: float32(amp * (math.Sin(0.9*x)*math.Cos(0.7*z) + 0.5*math.Sin(0.37*x+0.53*z))), Z: float32(z)}
	}
	var m Mesh
	if !faceted {
		for i := range n + 1 {
			for j := range n + 1 {
				m.Positions = append(m.Positions, at(i, j))
			}
		}
	}
	for i := range n {
		for j := range n {
			for _, t := range [2][3][2]int{{{i, j}, {i, j + 1}, {i + 1, j + 1}}, {{i, j}, {i + 1, j + 1}, {i + 1, j}}} {
				if !faceted {
					for _, c := range t {
						m.Indices = append(m.Indices, uint32(c[0]*(n+1)+c[1]))
					}
					continue
				}
				a, b, c := at(t[0][0], t[0][1]), at(t[1][0], t[1][1]), at(t[2][0], t[2][1])
				addHardTriangle(&m, a, b, c)
			}
		}
	}
	return m
}

// addHardTriangle appends the triangle a, b, c with vertices and a normal of its own.
func addHardTriangle(m *Mesh, a, b, c math3d.Vec3) {
	base := uint32(len(m.Positions))
	normal := b.Sub(a).Cross(c.Sub(a)).Norm()
	m.Positions = append(m.Positions, a, b, c)
	m.Normals = append(m.Normals, normal, normal, normal)
	m.Indices = append(m.Indices, base, base+1, base+2)
}

// TestSimplifyMeshKeepsSheetOutline checks that an open sheet covers the same ground at every ratio, although each of its cells looks like the side of a band where every edge is hard, and that it does so without normals.
func TestSimplifyMeshKeepsSheetOutline(t *testing.T) {
	for _, faceted := range []bool{true, false} {
		for _, n := range []int{40, 100} {
			for _, amp := range []float64{0.5, 1.5} {
				src := makeSheet(n, amp, faceted)
				if clustered := len(src.Indices)/3 >= simplifyParallelMinTris; clustered != (n == 100) {
					t.Fatalf("setup: %d triangles, clustered %v", len(src.Indices)/3, clustered)
				}
				for _, ratio := range []float32{0.9, 0.5, 0.25, 0.1} {
					t.Run(fmt.Sprintf("faceted=%v/%d/%v/%v", faceted, n, amp, ratio), func(t *testing.T) {
						out, err := SimplifyMesh(src, SimplifyOptions{Ratio: ratio})
						if err != nil {
							t.Fatal(err)
						}
						if got, want := len(out.Indices)/3, int(math.Round(float64(len(src.Indices)/3)*float64(ratio))); got > want+want/50 {
							t.Errorf("%d triangles, want about %d", got, want)
						}
						area := 0.0
						corners := make(map[[2]float32]bool)
						for i := 0; i+2 < len(out.Indices); i += 3 {
							a, b, c := out.Positions[out.Indices[i]], out.Positions[out.Indices[i+1]], out.Positions[out.Indices[i+2]]
							area += float64(b.Sub(a).Cross(c.Sub(a)).Y) / 2
							for _, p := range [3]math3d.Vec3{a, b, c} {
								if (p.X == 0 || p.X == float32(n)) && (p.Z == 0 || p.Z == float32(n)) {
									corners[[2]float32{p.X, p.Z}] = true
								}
							}
						}
						if want := float64(n * n); !(math.Abs(area-want) <= 1e-4*want) {
							t.Errorf("covers %.2f%% of its ground", 100*area/want)
						}
						if len(corners) != 4 {
							t.Errorf("%d of its 4 corners left", len(corners))
						}
					})
				}
			}
		}
	}
}

// makeCone builds a closed cone with one normal per triangle: two fans of segs triangles, around the apex and around the middle of the base.
func makeCone(segs int, shuffled bool) Mesh {
	at := func(i int) math3d.Vec3 {
		sin, cos := math.Sincos(2 * math.Pi * float64(i%segs) / float64(segs))
		return math3d.Vec3{X: float32(cos), Z: float32(sin)}
	}
	var tris [][3]math3d.Vec3
	for i := range segs {
		tris = append(tris, [3]math3d.Vec3{{Y: 1}, at(i + 1), at(i)}, [3]math3d.Vec3{{}, at(i), at(i + 1)})
	}
	if shuffled {
		rand.New(rand.NewPCG(1, 2)).Shuffle(len(tris), func(i, j int) { tris[i], tris[j] = tris[j], tris[i] })
	}
	var m Mesh
	for _, t := range tris {
		addHardTriangle(&m, t[0], t[1], t[2])
	}
	return m
}

// TestSimplifyMeshLargeFan checks how the work grows with the size of a fan. Every collapse at its rim looks at all of it a few times, so twice the fan is four times the work; searching the fan for each of its triangles would make that eight times.
func TestSimplifyMeshLargeFan(t *testing.T) {
	visits := func(segs int, shuffled bool) float64 {
		m := makeCone(segs, shuffled)
		out, err := simplifyCoreWithWorkers(simplifyInput{positions: m.Positions, normals: m.Normals, indices: m.Indices}, SimplifyOptions{Ratio: 0.25}, 1)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(out.indices) / 3; got > segs/2 {
			t.Errorf("%d segments: %d of %d triangles left, want %d", segs, got, 2*segs, segs/2)
		}
		return float64(out.visits)
	}
	ordered := visits(256, false)
	for _, shuffled := range []bool{false, true} {
		small, large := visits(256, shuffled), visits(512, shuffled)
		if !(large <= 5*small) {
			t.Errorf("shuffled %v: %.0f visits for 256 segments and %.0f for 512, %.1f times as many", shuffled, small, large, large/small)
		}
		if !(small <= 1.5*ordered) {
			t.Errorf("shuffled %v: %.0f visits against %.0f in order", shuffled, small, ordered)
		}
	}
}
