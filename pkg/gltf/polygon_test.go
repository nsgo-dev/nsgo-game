package gltf

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// testPolygon is one planar face in the XY plane and the area it covers.
type testPolygon struct {
	name string
	pts  [][2]float64
	area float64
}

func gearOutline(teeth int, inner, outer float64) testPolygon {
	var pts [][2]float64
	for i := range teeth {
		for k, r := range []float64{inner, outer, outer, inner} {
			a := 2 * math.Pi * (float64(i) + float64(k)/4) / float64(teeth)
			pts = append(pts, [2]float64{r * math.Cos(a), r * math.Sin(a)})
		}
	}
	return newTestPolygon(fmt.Sprintf("gear of %d teeth", teeth), pts)
}

// newTestPolygon takes the area from the outline by the shoelace formula, which holds for outlines that touch themselves along a bridge too.
func newTestPolygon(name string, pts [][2]float64) testPolygon {
	area := 0.0
	for i, a := range pts {
		b := pts[(i+1)%len(pts)]
		area += (a[0]*b[1] - b[0]*a[1]) / 2
	}
	return testPolygon{name: name, pts: pts, area: area}
}

// bridgedWasher is a gear with a round bore, joined to its outline by an edge walked twice.
func bridgedWasher() testPolygon {
	pts := gearOutline(12, 2, 2.4).pts
	pts = append(pts, pts[0])
	const n = 24
	for i := range n + 1 {
		a := -2 * math.Pi * float64(i) / n
		pts = append(pts, [2]float64{math.Cos(a), math.Sin(a)})
	}
	return newTestPolygon("washer with a bridge to its bore", pts)
}

func concavePolygons() []testPolygon {
	return []testPolygon{
		newTestPolygon("L", [][2]float64{{0, 0}, {2, 0}, {2, 1}, {1, 1}, {1, 2}, {0, 2}}),
		newTestPolygon("L with corners in the middle of its edges", [][2]float64{{0, 0}, {1, 0}, {2, 0}, {2, 0.5}, {2, 1}, {1.5, 1}, {1, 1}, {1, 1.5}, {1, 2}, {0.5, 2}, {0, 2}, {0, 1}}),
		newTestPolygon("arrowhead", [][2]float64{{0, 0}, {2, 2}, {0, 1}, {-2, 2}}),
		newTestPolygon("plus", [][2]float64{{1, 0}, {2, 0}, {2, 1}, {3, 1}, {3, 2}, {2, 2}, {2, 3}, {1, 3}, {1, 2}, {0, 2}, {0, 1}, {1, 1}}),
		newTestPolygon("comb", [][2]float64{{0, 0}, {7, 0}, {7, 3}, {6, 3}, {6, 1}, {5, 1}, {5, 3}, {4, 3}, {4, 1}, {3, 1}, {3, 3}, {2, 3}, {2, 1}, {1, 1}, {1, 3}, {0, 3}}),
		gearOutline(24, 2, 2.4),
		gearOutline(300, 2, 2.4),
		bridgedWasher(),
	}
}

// facePlane places XY points in a tilted plane, scaled and moved, and rounds them to the values a file holds.
type facePlane struct {
	name  string
	scale float64
	shift float64
}

func (p facePlane) at(v [2]float64) [3]float32 {
	// Two orthonormal axes of a plane that lies in none of the coordinate planes.
	u, w := [3]float64{2.0 / 3, -1.0 / 3, 2.0 / 3}, [3]float64{2.0 / 3, 2.0 / 3, -1.0 / 3}
	var out [3]float32
	for k := range 3 {
		out[k] = float32(p.shift + p.scale*(v[0]*u[k]+v[1]*w[k]))
	}
	return out
}

func objPolygon(pts [][3]float32, corners []int) string {
	var b strings.Builder
	for _, p := range pts {
		fmt.Fprintf(&b, "v %g %g %g\n", p[0], p[1], p[2])
	}
	b.WriteString("f")
	for _, c := range corners {
		fmt.Fprintf(&b, " %d", c+1)
	}
	b.WriteString("\n")
	return b.String()
}

// plyPolygon writes the face before or after the vertices it refers to: a PLY header may declare its elements in either order.
func plyPolygon(pts [][3]float32, corners []int, faceFirst bool) string {
	vertexHead := fmt.Sprintf("element vertex %d\nproperty float x\nproperty float y\nproperty float z\n", len(pts))
	faceHead := "element face 1\nproperty list int int vertex_indices\n"
	var vertices strings.Builder
	for _, p := range pts {
		fmt.Fprintf(&vertices, "%g %g %g\n", p[0], p[1], p[2])
	}
	face := fmt.Sprint(len(corners))
	for _, c := range corners {
		face += fmt.Sprintf(" %d", c)
	}
	face += "\n"
	if faceFirst {
		return "ply\nformat ascii 1.0\n" + faceHead + vertexHead + "end_header\n" + face + vertices.String()
	}
	return "ply\nformat ascii 1.0\n" + vertexHead + faceHead + "end_header\n" + vertices.String() + face
}

func loadPolygonFile(t *testing.T, name, src string) *Primitive {
	t.Helper()
	doc, err := LoadModelFS(fstest.MapFS{name: {Data: []byte(src)}}, name)
	if err != nil {
		t.Fatal(err)
	}
	return &doc.Meshes[0].Primitives[0]
}

// primitiveAreas returns the sum of the triangles' areas and the length of the sum of their area vectors. The two differ when some triangles face the other way.
func primitiveAreas(p *Primitive) (total, net float64) {
	var sum [3]float64
	for i := 0; i+2 < len(p.Indices); i += 3 {
		a, b, c := p.Positions[p.Indices[i]], p.Positions[p.Indices[i+1]], p.Positions[p.Indices[i+2]]
		u := [3]float64{float64(b.X) - float64(a.X), float64(b.Y) - float64(a.Y), float64(b.Z) - float64(a.Z)}
		v := [3]float64{float64(c.X) - float64(a.X), float64(c.Y) - float64(a.Y), float64(c.Z) - float64(a.Z)}
		n := [3]float64{(u[1]*v[2] - u[2]*v[1]) / 2, (u[2]*v[0] - u[0]*v[2]) / 2, (u[0]*v[1] - u[1]*v[0]) / 2}
		total += math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
		for k := range 3 {
			sum[k] += n[k]
		}
	}
	return total, math.Sqrt(sum[0]*sum[0] + sum[1]*sum[1] + sum[2]*sum[2])
}

// TestConcavePolygonsKeepTheirArea loads concave faces from every corner they can start at, in both windings, and at sizes and places where absolute tolerances fail.
func TestConcavePolygonsKeepTheirArea(t *testing.T) {
	planes := []facePlane{{"unit", 1, 0}, {"tiny", 1e-6, 0}, {"large", 1e5, 0}, {"far from the origin", 1, 5000}}
	for _, poly := range concavePolygons() {
		for _, plane := range planes {
			t.Run(poly.name+"/"+plane.name, func(t *testing.T) {
				pts := make([][3]float32, len(poly.pts))
				for i, p := range poly.pts {
					pts[i] = plane.at(p)
				}
				n := len(pts)
				step := max(1, n/60|1)
				for k := 0; k < 2*n; k += step {
					start, turn := k/2, 1-2*(k%2)
					corners := make([]int, n)
					for i := range corners {
						corners[i] = (start + turn*i + n) % n
					}
					for name, src := range map[string]string{"m.obj": objPolygon(pts, corners), "m.ply": plyPolygon(pts, corners, false), "f.ply": plyPolygon(pts, corners, true)} {
						p := loadPolygonFile(t, name, src)
						if len(p.Indices) != 3*(n-2) {
							t.Fatalf("%s from corner %d, turning %d: %d indices, want %d", name, start, turn, len(p.Indices), 3*(n-2))
						}
						total, net := primitiveAreas(p)
						total, net = total/(plane.scale*plane.scale), net/(plane.scale*plane.scale)
						if !(math.Abs(total-poly.area) <= 2e-3*poly.area && math.Abs(net-poly.area) <= 2e-3*poly.area) {
							t.Fatalf("%s from corner %d, turning %d: triangles cover %.4f (net %.4f), want %.4f", name, start, turn, total, net, poly.area)
						}
					}
				}
			})
		}
	}
}

// TestConcaveOBJFaceKeepsCornerAttributes checks that every corner keeps its texture coordinate, its normal and the face's smoothing.
func TestConcaveOBJFaceKeepsCornerAttributes(t *testing.T) {
	src := `v 0 0 0
v 2 0 0
v 2 1 0
v 1 1 0
v 1 2 0
v 0 2 0
v 0 0 1
v 2 0 1
vt 0 0
vt 1 0
vt 1 0.5
vt 0.5 0.5
vt 0.5 1
vt 0 1
`
	corners := []int{5, 4, 3, 2, 1, 6}
	face := "f"
	for _, c := range corners {
		face += fmt.Sprintf(" %d/%d", c, c)
	}
	p := loadPolygonFile(t, "m.obj", src+"s 1\n"+face+"\nf 1/1 2/2 8/2 7/1\n")
	if len(p.Indices) != 3*(4+2) {
		t.Fatalf("%d indices, want 18", len(p.Indices))
	}
	for i, v := range p.Indices[:12] {
		pos, uv, n := p.Positions[v], p.TexCoords0[v], p.Normals[v]
		if uv != (math3d.Vec2{X: pos.X / 2, Y: 1 - pos.Y/2}) {
			t.Fatalf("index %d: corner at %v has UV %v", i, pos, uv)
		}
		// The face's winding faces -Z; the corners on the shared edge y = 0 also lean along the quad's -Y.
		if pos.Y > 0 {
			if n != (math3d.Vec3{Z: -1}) {
				t.Fatalf("index %d: corner at %v has normal %v, want -Z", i, pos, n)
			}
		}
		if pos.Y == 0 && !(n.Y < -0.1 && n.Z < -0.1) {
			t.Fatalf("index %d: corner at %v has normal %v, want one smoothed with the next face", i, pos, n)
		}
	}
}

// TestFacesTheFanFitsKeepIt pins the triangles of faces that a fan from the first corner covers: convex ones, ones with corners along an edge, and a concave one that starts at the corner that sees all others.
func TestFacesTheFanFitsKeepIt(t *testing.T) {
	var round [][2]float64
	for i := range 700 {
		a := 2 * math.Pi * float64(i) / 700
		round = append(round, [2]float64{math.Cos(a), math.Sin(a)})
	}
	for _, poly := range []testPolygon{
		newTestPolygon("quad", [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}),
		newTestPolygon("pentagon", [][2]float64{{0, 0}, {1, 0}, {2, 1}, {1, 2}, {0, 1}}),
		newTestPolygon("square with corners along its edges", [][2]float64{{0, 0}, {0.1, 0}, {0.3, 0}, {1, 0}, {1, 0.7}, {1, 1}, {0.4, 1}, {0, 1}, {0, 0.3}}),
		newTestPolygon("L from its inner corner", [][2]float64{{1, 1}, {1, 2}, {0, 2}, {0, 0}, {2, 0}, {2, 1}}),
		newTestPolygon("round", round),
	} {
		for _, plane := range []facePlane{{"unit", 1, 0}, {"tiny", 1e-6, 0}, {"far from the origin", 1, 5000}} {
			t.Run(poly.name+"/"+plane.name, func(t *testing.T) {
				pts := make([][3]float32, len(poly.pts))
				corners := make([]int, len(pts))
				for i, p := range poly.pts {
					pts[i], corners[i] = plane.at(p), i
				}
				checkFan(t, pts, corners)
			})
		}
	}
}

// TestSlightlyCrossingFacesAreClipped takes a comb with one corner pushed just across the next tooth, as rounding does to the narrow parts of a face far from the origin. No triangulation covers it, and the fan covers several times its area.
func TestSlightlyCrossingFacesAreClipped(t *testing.T) {
	poly := newTestPolygon("comb", [][2]float64{{0, 0}, {7, 0}, {7, 3}, {6, 3}, {6, 1}, {5, 1}, {5, 3}, {4, 3}, {4, 1}, {3, 1}, {4.05, 3}, {2, 3}, {2, 1}, {1, 1}, {1, 3}, {0, 3}})
	n := len(poly.pts)
	pts := make([][3]float32, n)
	pts64 := make([][3]float64, n)
	for start := range n {
		corners := make([]int, n)
		for i, p := range poly.pts {
			pts[i], corners[i] = facePlane{"unit", 1, 0}.at(p), (start+i)%n
			pts64[i] = [3]float64{poly.pts[corners[i]][0], poly.pts[corners[i]][1], 0}
		}
		for name, src := range map[string]string{"m.obj": objPolygon(pts, corners), "m.ply": plyPolygon(pts, corners, false)} {
			if total, _ := primitiveAreas(loadPolygonFile(t, name, src)); !(total <= 1.02*poly.area) {
				t.Errorf("%s from corner %d: triangles cover %.4f, want little more than %.4f", name, start, total, poly.area)
			}
		}
		total := 0.0
		for _, tri := range triangulatePolygon(pts64) {
			a, b, c := pts64[tri[0]], pts64[tri[1]], pts64[tri[2]]
			total += math.Abs((b[0]-a[0])*(c[1]-a[1])-(b[1]-a[1])*(c[0]-a[0])) / 2
		}
		if !(total <= 1.02*poly.area) {
			t.Errorf("triangulatePolygon from corner %d: triangles cover %.4f, want little more than %.4f", start, total, poly.area)
		}
	}
}

// TestDegenerateAndCrossingFacesLoad checks that faces no triangulation can cover load with as many triangles as a fan has.
func TestDegenerateAndCrossingFacesLoad(t *testing.T) {
	for name, pts := range map[string][][3]float32{
		"bow tie":           {{0, 0, 0}, {1, 1, 0}, {1, 0, 0}, {0, 1, 0}},
		"uneven bow tie":    {{0, 0, 0}, {3, 3, 0}, {3, 0, 0}, {0, 1, 0}},
		"pentagram":         {{0, 1, 0}, {-0.59, -0.81, 0}, {0.95, 0.31, 0}, {-0.95, 0.31, 0}, {0.59, -0.81, 0}},
		"all in one point":  {{1, 2, 3}, {1, 2, 3}, {1, 2, 3}, {1, 2, 3}, {1, 2, 3}},
		"all on one line":   {{0, 0, 0}, {1, 1, 1}, {3, 3, 3}, {2, 2, 2}, {0.5, 0.5, 0.5}},
		"overflowing range": {{0, 0, 0}, {3e38, 0, 0}, {-3e38, 1, 0}, {3e38, 3e38, 0}, {-3e38, -3e38, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			corners := make([]int, len(pts))
			for i := range corners {
				corners[i] = i
			}
			for file, src := range map[string]string{"m.obj": objPolygon(pts, corners), "m.ply": plyPolygon(pts, corners, false)} {
				if p := loadPolygonFile(t, file, src); len(p.Indices) != 3*(len(pts)-2) {
					t.Fatalf("%s: %d indices, want %d", file, len(p.Indices), 3*(len(pts)-2))
				}
			}
		})
	}
	// A face may name a vertex twice.
	checkFan(t, [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}}, []int{0, 1, 1, 2, 2})
}

// TestDroppedFaceIsAnError checks that a face gwob drops never leaves the faces after it out of step with the index list, even where its text looks like the message of a smoothing group, which is ignored.
func TestDroppedFaceIsAnError(t *testing.T) {
	src := "v 0 0 0\nv 1 0 0\nv 1 1 0\nv 0 1 0\nf bad boolean smooth=[ x\nf 1 2 3 4\n"
	if _, err := LoadModelFS(fstest.MapFS{"m.obj": {Data: []byte(src)}}, "m.obj"); err == nil || !strings.Contains(err.Error(), "line=5 bad face") {
		t.Fatalf("error %v, want the face on line 5", err)
	}
}

func checkFan(t *testing.T, pts [][3]float32, corners []int) {
	t.Helper()
	ply := loadPolygonFile(t, "m.ply", plyPolygon(pts, corners, false))
	obj := loadPolygonFile(t, "m.obj", objPolygon(pts, corners))
	var plyWant []uint32
	var objWant []math3d.Vec3
	for i := 1; i+1 < len(corners); i++ {
		plyWant = append(plyWant, uint32(corners[0]), uint32(corners[i]), uint32(corners[i+1]))
		tri := []int{i, i + 1, 0}
		if i == 1 {
			tri = []int{0, 1, 2}
		}
		for _, k := range tri {
			p := pts[corners[k]]
			objWant = append(objWant, math3d.Vec3{X: p[0], Y: p[1], Z: p[2]})
		}
	}
	if !slices.Equal(ply.Indices, plyWant) {
		t.Fatalf("PLY indices = %v, want the fan %v", ply.Indices, plyWant)
	}
	var objGot []math3d.Vec3
	for _, v := range obj.Indices {
		objGot = append(objGot, obj.Positions[v])
	}
	if !slices.Equal(objGot, objWant) {
		t.Fatalf("OBJ corners = %v, want the fan %v", objGot, objWant)
	}
}

// TestTriangulatePolygonLargeConcave covers the outlines the FBX, Collada and USD importers hand over that once ran out of the ear clipper's budget or its corner limit and came out as a fan.
func TestTriangulatePolygonLargeConcave(t *testing.T) {
	for _, poly := range concavePolygons() {
		n := len(poly.pts)
		for start := 0; start < n; start += max(1, n/40) {
			pts := make([][3]float64, n)
			for i := range pts {
				p := poly.pts[(start+i)%n]
				pts[i] = [3]float64{p[0], 0, -p[1]}
			}
			tris := triangulatePolygon(pts)
			if len(tris) != n-2 {
				t.Fatalf("%s from corner %d: %d triangles, want %d", poly.name, start, len(tris), n-2)
			}
			total := 0.0
			for _, tri := range tris {
				a, b, c := pts[tri[0]], pts[tri[1]], pts[tri[2]]
				total += math.Abs((b[0]-a[0])*(c[2]-a[2])-(b[2]-a[2])*(c[0]-a[0])) / 2
			}
			if !(math.Abs(total-poly.area) <= 1e-6*poly.area) {
				t.Fatalf("%s from corner %d: triangles cover %.4f, want %.4f", poly.name, start, total, poly.area)
			}
		}
	}
}
