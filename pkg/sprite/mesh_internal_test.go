package sprite

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

func polygonSignedArea(pts []math2d.Vec2) float64 {
	sum := 0.0
	for i := range pts {
		a := pts[i]
		b := pts[(i+1)%len(pts)]
		sum += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
	}
	return 0.5 * sum
}

func trianglesTotalArea(pts []math2d.Vec2, tris []int) float64 {
	total := 0.0
	for i := 0; i+2 < len(tris); i += 3 {
		a, b, c := pts[tris[i]], pts[tris[i+1]], pts[tris[i+2]]
		area := 0.5 * math.Abs(float64(b.X-a.X)*float64(c.Y-a.Y)-float64(b.Y-a.Y)*float64(c.X-a.X))
		total += area
	}
	return total
}

func TestTriangulateConcaveAndSelfTouching(t *testing.T) {
	cases := []struct {
		name     string
		pts      []math2d.Vec2
		wantArea float64
	}{
		{
			name: "concave_L_shape_CW",
			pts: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 30},
				{X: 30, Y: 30}, {X: 30, Y: 100}, {X: 0, Y: 100},
			},
			wantArea: 100*30 + 30*70,
		},
		{
			name: "concave_L_shape_CCW",
			pts: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 0, Y: 100}, {X: 30, Y: 100},
				{X: 30, Y: 30}, {X: 100, Y: 30}, {X: 100, Y: 0},
			},
			wantArea: 100*30 + 30*70,
		},
		{
			name: "concave_star_5_point",
			pts: func() []math2d.Vec2 {
				var out []math2d.Vec2
				for i := range 10 {
					ang := float64(i) * math.Pi / 5
					r := 50.0
					if i%2 == 1 {
						r = 20.0
					}
					out = append(out, math2d.Vec2{
						X: float32(50 + r*math.Cos(ang)),
						Y: float32(50 + r*math.Sin(ang)),
					})
				}
				return out
			}(),
			wantArea: -1, // compare against |polygonSignedArea|
		},
		{
			name: "concave_C_comb",
			pts: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 20},
				{X: 20, Y: 20}, {X: 20, Y: 40}, {X: 80, Y: 40},
				{X: 80, Y: 60}, {X: 20, Y: 60}, {X: 20, Y: 80},
				{X: 100, Y: 80}, {X: 100, Y: 100}, {X: 0, Y: 100},
			},
			wantArea: 100*100 - 80*20 - 80*20 - 20*20,
		},
		{
			name: "self_touching_pinch_two_lobes",
			// Two triangles touching at vertex (50, 50) with same CW winding.
			pts: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 50, Y: 50},
				{X: 100, Y: 100}, {X: 0, Y: 100}, {X: 50, Y: 50},
			},
			wantArea: 0.5*100*50 + 0.5*100*50,
		},
		{
			name: "self_touching_keyhole_box",
			// Outer 100x100 square with a 40x40 inner square hole bridged at (70, 30) -> (100, 0).
			pts: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 100, Y: 0},
				{X: 70, Y: 30}, {X: 30, Y: 30}, {X: 30, Y: 70}, {X: 70, Y: 70}, {X: 70, Y: 30},
				{X: 100, Y: 0}, {X: 100, Y: 100}, {X: 0, Y: 100},
			},
			wantArea: 100*100 - 40*40,
		},
		{
			name: "collinear_and_duplicate_vertices",
			pts: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 0, Y: 0}, {X: 50, Y: 0}, {X: 100, Y: 0},
				{X: 100, Y: 50}, {X: 100, Y: 100}, {X: 0, Y: 100}, {X: 0, Y: 0},
			},
			wantArea: 10000,
		},
		{
			name: "concave_crescent_many_reflex_vertices",
			// 50 reflex vertices along an inner concave arc: regresses earcutRing's
			// former global step cap that stopped before finishing the ring.
			pts: func() []math2d.Vec2 {
				out := []math2d.Vec2{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 100}}
				const steps = 50
				for i := 0; i <= steps; i++ {
					ang := float64(i) * math.Pi / float64(steps)
					out = append(out, math2d.Vec2{
						X: float32(100 + 80*math.Cos(ang)),
						Y: float32(100 - 60*math.Sin(ang)),
					})
				}
				out = append(out, math2d.Vec2{X: 0, Y: 100})
				return out
			}(),
			wantArea: -1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tris := triangulatePolygon(tc.pts, nil)
			if len(tris) < 3 || len(tris)%3 != 0 {
				t.Fatalf("triangulatePolygon returned %d indices, want positive multiple of 3", len(tris))
			}
			want := tc.wantArea
			if want < 0 {
				want = math.Abs(polygonSignedArea(tc.pts))
			}
			got := trianglesTotalArea(tc.pts, tris)
			if !(math.Abs(got-want) <= 1e-2) {
				t.Fatalf("triangulated area = %v, want %v (tris=%v)", got, want, tris)
			}
		})
	}
}

func TestTriangulateDegenerateAndSelfIntersectingTerminate(t *testing.T) {
	cases := []struct {
		name string
		pts  []math2d.Vec2
	}{
		{name: "empty", pts: nil},
		{name: "two_points", pts: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 10}}},
		{name: "all_collinear", pts: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 20, Y: 0}, {X: 30, Y: 0}}},
		{name: "all_identical", pts: []math2d.Vec2{{X: 5, Y: 5}, {X: 5, Y: 5}, {X: 5, Y: 5}, {X: 5, Y: 5}}},
		{name: "nan_point", pts: []math2d.Vec2{{X: 0, Y: 0}, {X: float32(math.NaN()), Y: 10}, {X: 10, Y: 10}}},
		{name: "inf_point", pts: []math2d.Vec2{{X: 0, Y: 0}, {X: float32(math.Inf(1)), Y: 10}, {X: 10, Y: 10}}},
		{name: "bowtie_self_intersecting", pts: []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 100}, {X: 100, Y: 0}, {X: 0, Y: 100}}},
		{name: "twisted_star", pts: []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 50}, {X: 0, Y: 100}, {X: 80, Y: 0}, {X: 80, Y: 100}}},
		{name: "over_max_points", pts: make([]math2d.Vec2, maxMeshPoints+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tris := triangulatePolygon(tc.pts, nil)
			if len(tris)%3 != 0 {
				t.Fatalf("indices length %d not divisible by 3", len(tris))
			}
		})
	}
}

func TestLineAndPolygonCacheInvalidationCounts(t *testing.T) {
	l := &Line{
		Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 50, Y: 0}, {X: 100, Y: 50}},
		Width:  10,
	}
	d := core.NewDrawing(nil)
	l.Draw(d)
	if l.cache.rebuilds != 1 {
		t.Fatalf("initial rebuilds = %d, want 1", l.cache.rebuilds)
	}
	l.Draw(d)
	_ = l.Vertices()
	_ = l.Bounds()
	if l.cache.rebuilds != 1 {
		t.Fatalf("unchanged rebuilds = %d, want 1", l.cache.rebuilds)
	}
	// Mutating a point in place must invalidate the cache.
	l.Points[1].Y = 20
	l.Draw(d)
	if l.cache.rebuilds != 2 {
		t.Fatalf("after in-place point mutation rebuilds = %d, want 2", l.cache.rebuilds)
	}
	// Changing styling must invalidate.
	l.Joint = LineJointRound
	l.Draw(d)
	if l.cache.rebuilds != 3 {
		t.Fatalf("after joint change rebuilds = %d, want 3", l.cache.rebuilds)
	}

	p := &Polygon{
		Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
		Color:  core.RGB(0x44aa88),
	}
	p.Draw(d)
	if p.cache.rebuilds != 1 {
		t.Fatalf("polygon initial rebuilds = %d, want 1", p.cache.rebuilds)
	}
	p.Draw(d)
	_ = p.Vertices()
	_ = p.Bounds()
	if p.cache.rebuilds != 1 {
		t.Fatalf("polygon unchanged rebuilds = %d, want 1", p.cache.rebuilds)
	}
	p.Points[2].X = 60
	p.Draw(d)
	if p.cache.rebuilds != 2 {
		t.Fatalf("polygon after point mutation rebuilds = %d, want 2", p.cache.rebuilds)
	}
	p.Invert = true
	p.Draw(d)
	if p.cache.rebuilds != 3 {
		t.Fatalf("polygon after invert toggle rebuilds = %d, want 3", p.cache.rebuilds)
	}
	p.Invert = false
	p.Holes = [][]math2d.Vec2{{{X: 10, Y: 10}, {X: 20, Y: 10}, {X: 20, Y: 20}, {X: 10, Y: 20}}}
	p.Draw(d)
	if p.cache.rebuilds != 4 {
		t.Fatalf("polygon after holes set rebuilds = %d, want 4", p.cache.rebuilds)
	}
	// In-place hole mutation invalidates cache.
	p.Holes[0][1].X = 25
	p.Draw(d)
	if p.cache.rebuilds != 5 {
		t.Fatalf("polygon after in-place hole mutation rebuilds = %d, want 5", p.cache.rebuilds)
	}

	// Line dash/offset/AA mutations invalidate cache.
	l.Dash = []float32{10, 5}
	l.Draw(d)
	if l.cache.rebuilds != 4 {
		t.Fatalf("line after dash set rebuilds = %d, want 4", l.cache.rebuilds)
	}
	l.Dash[0] = 12
	l.Draw(d)
	if l.cache.rebuilds != 5 {
		t.Fatalf("line after in-place dash mutation rebuilds = %d, want 5", l.cache.rebuilds)
	}
	l.TextureOffset = 4
	l.Draw(d)
	if l.cache.rebuilds != 6 {
		t.Fatalf("line after textureOffset change rebuilds = %d, want 6", l.cache.rebuilds)
	}
	l.Antialiased = true
	l.Draw(d)
	if l.cache.rebuilds != 7 {
		t.Fatalf("line after antialiased toggle rebuilds = %d, want 7", l.cache.rebuilds)
	}
}

func TestTriangulatePolygonWithMultipleHolesExactArea(t *testing.T) {
	outer := []math2d.Vec2{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 100}, {X: 0, Y: 100}}
	holes := [][]math2d.Vec2{
		{{X: 15, Y: 20}, {X: 45, Y: 20}, {X: 45, Y: 80}, {X: 15, Y: 80}},   // 30*60 = 1800
		{{X: 80, Y: 20}, {X: 120, Y: 20}, {X: 120, Y: 80}, {X: 80, Y: 80}}, // 40*60 = 2400
		{{X: 150, Y: 30}, {X: 180, Y: 30}, {X: 165, Y: 70}},                // 0.5*30*40 = 600
	}
	allPts, tris := triangulatePolygonWithHoles(outer, holes, nil, nil)
	if len(tris) < 3 || len(tris)%3 != 0 {
		t.Fatalf("triangulatePolygonWithHoles returned %d indices", len(tris))
	}
	want := 200.0*100.0 - 1800.0 - 2400.0 - 600.0
	got := trianglesTotalArea(allPts, tris)
	if !(math.Abs(got-want) <= 1e-2) {
		t.Fatalf("multi-hole triangulated area = %v, want %v", got, want)
	}
}

func TestLocallyInsideCWConvexAndReflex(t *testing.T) {
	// CW square (0,0) -> (10,0) -> (10,10) -> (0,10) in Y-down coordinates.
	sq := []earNode{
		{idx: 0, x: 0, y: 0, prev: 3, next: 1},
		{idx: 1, x: 10, y: 0, prev: 0, next: 2},
		{idx: 2, x: 10, y: 10, prev: 1, next: 3},
		{idx: 3, x: 0, y: 10, prev: 2, next: 0},
		{idx: 4, x: 5, y: 5},   // interior
		{idx: 5, x: -5, y: -5}, // exterior
	}
	if !locallyInsideCW(sq, 0, 4) {
		t.Fatal("expected interior point (5,5) to be locally inside convex corner (0,0)")
	}
	if locallyInsideCW(sq, 0, 5) {
		t.Fatal("expected exterior point (-5,-5) NOT to be locally inside convex corner (0,0)")
	}

	// Reflex corner at node 1: (10,0) -> (10,10) -> (20,10) in CW Y-down ring
	// (exterior notch is x>10, y<10; interior is everywhere else).
	reflex := []earNode{
		{idx: 0, x: 10, y: 0, prev: 2, next: 1},
		{idx: 1, x: 10, y: 10, prev: 0, next: 2},
		{idx: 2, x: 20, y: 10, prev: 1, next: 0},
		{idx: 3, x: 15, y: 5},  // exterior notch
		{idx: 4, x: 5, y: 15},  // interior
		{idx: 5, x: 15, y: 15}, // interior below
	}
	if locallyInsideCW(reflex, 1, 3) {
		t.Fatal("expected exterior notch (15,5) NOT to be locally inside reflex corner (10,10)")
	}
	if !locallyInsideCW(reflex, 1, 4) || !locallyInsideCW(reflex, 1, 5) {
		t.Fatal("expected interior points to be locally inside reflex corner (10,10)")
	}
}

func TestTiledLineAndPolygonAdversarialCoordinatesTerminate(t *testing.T) {
	tex := core.ImageSource{URI: "test.png", Size: core.Size{Width: 16, Height: 16}}

	// Large coordinates where d0/tileLen > 2^53 previously looped forever in float64 k++.
	hugeLine := &Line{
		Points:      []math2d.Vec2{{X: 0, Y: 0}, {X: 1e17, Y: 0}, {X: 1e17, Y: 1e17}},
		Width:       10,
		Texture:     tex,
		TextureMode: LineTextureTile,
	}
	if v := hugeLine.Vertices(); len(v) == 0 || len(v) > maxMeshVertices {
		t.Fatalf("huge tiled line verts = %d, want in (0, %d]", len(v), maxMeshVertices)
	}

	// Huge UV offset / tiny scale on Polygon previously overflowed int and looped on arm64.
	hugePoly := &Polygon{
		Points:        []math2d.Vec2{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 20, Y: 20}},
		Texture:       tex,
		TextureOffset: math2d.Vec2{X: 1e25, Y: 1e25},
		TextureScale:  1e-30,
	}
	if v := hugePoly.Vertices(); len(v) == 0 || len(v) > maxMeshVertices {
		t.Fatalf("huge tiled polygon verts = %d, want in (0, %d]", len(v), maxMeshVertices)
	}

	// WidthCurve stop within dedup epsilon of a tile boundary must not streak the next tile.
	nearBoundary := &Line{
		Points:      []math2d.Vec2{{X: 0, Y: 10}, {X: 32, Y: 10}},
		Width:       16,
		WidthCurve:  []CurveStop{{T: 0, Value: 1}, {T: float32((16.0 - 5e-7) / 32.0), Value: 1}, {T: 1, Value: 1}},
		Texture:     tex,
		TextureMode: LineTextureTile,
	}
	nbVerts := nearBoundary.Vertices()
	if len(nbVerts) != 12 {
		t.Fatalf("nearBoundary verts = %d, want 12 (2 tiles)", len(nbVerts))
	}
	// Second tile quad (verts 6..11) should span U from ~0 to 16, not 16 to 16.
	minU2, maxU2 := float32(1e9), float32(-1e9)
	for _, v := range nbVerts[6:] {
		minU2 = min(minU2, float32(v.TexCoord.X))
		maxU2 = max(maxU2, float32(v.TexCoord.X))
	}
	if !(minU2 <= 1e-2) || !(maxU2 >= 15.99) {
		t.Fatalf("second tile U range = [%v, %v], want [0, 16]", minU2, maxU2)
	}

	// Over-cap stop slices must return empty without panic or caching unbounded copies.
	overStops := &Line{
		Points:     []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}},
		Width:      10,
		WidthCurve: make([]CurveStop, maxMeshStops+1),
	}
	if len(overStops.Vertices()) != 0 {
		t.Fatal("expected over-cap WidthCurve to emit 0 vertices")
	}
}

func TestMeshTintMultipliesVertexColorsWithoutRebuilding(t *testing.T) {
	line := &Line{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}}, Width: 10, Color: core.Color(0x808080ff)}
	poly := &Polygon{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}}
	meshes := []struct {
		name     string
		draw     func(*core.Drawing)
		vertices func() []core.CanvasVertex
		setTint  func(core.Color)
		rebuilds func() int
		want     core.Color
	}{
		{"line", line.Draw, line.Vertices, func(c core.Color) { line.Tint = c }, func() int { return line.cache.rebuilds }, core.Color(0x80000080)},
		{"polygon", poly.Draw, poly.Vertices, func(c core.Color) { poly.Tint = c }, func() int { return poly.cache.rebuilds }, core.Color(0xff000080)},
	}
	for _, m := range meshes {
		t.Run(m.name, func(t *testing.T) {
			m.draw(core.NewDrawing(nil))
			before := m.rebuilds()

			m.setTint(core.Color(0xff000080))
			d := core.NewDrawing(nil)
			m.draw(d)
			if len(d.Vertices) == 0 {
				t.Fatal("tinted mesh drew no vertices")
			}
			for i, v := range d.Vertices {
				if v.Color != m.want {
					t.Fatalf("tinted vertex %d color = %#x, want %#x", i, uint32(v.Color), uint32(m.want))
				}
			}
			for i, v := range m.vertices() {
				if v.Color == m.want {
					t.Fatalf("Vertices()[%d] carries the tint, want the untinted mesh", i)
				}
			}
			if got := m.rebuilds(); got != before {
				t.Fatalf("rebuilds = %d after changing Tint, want %d", got, before)
			}

			m.setTint(core.Transparent)
			d = core.NewDrawing(nil)
			m.draw(d)
			if len(d.Vertices) != 0 {
				t.Fatalf("Tint with alpha 0 drew %d vertices, want none", len(d.Vertices))
			}

			for _, untinted := range []core.Color{0, core.RGB(0xffffff)} {
				m.setTint(untinted)
				d = core.NewDrawing(nil)
				m.draw(d)
				if len(d.Vertices) == 0 {
					t.Fatalf("Tint %#x drew no vertices", uint32(untinted))
				}
				for i, v := range d.Vertices {
					if v.Color != m.vertices()[0].Color {
						t.Fatalf("Tint %#x drew vertex %d color %#x, want the untinted %#x", uint32(untinted), i, uint32(v.Color), uint32(m.vertices()[0].Color))
					}
				}
			}
		})
	}
}

func TestMeshTransparentColorStaysTransparent(t *testing.T) {
	pts := []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}}
	line := &Line{Points: pts, Width: 10, Color: core.Transparent}
	for i, v := range line.Vertices() {
		if v.Color&0xff != 0 {
			t.Fatalf("core.Transparent line vertex %d color = %#x, want alpha 0", i, uint32(v.Color))
		}
	}
	fade := &Line{Points: pts, Width: 10, Gradient: []ColorStop{{T: 0, Color: core.RGB(0xffffff)}, {T: 1, Color: core.Transparent}}}
	for i, v := range fade.Vertices() {
		if v.Position.X == 100 && v.Color&0xff != 0 {
			t.Fatalf("gradient end vertex %d color = %#x, want alpha 0", i, uint32(v.Color))
		}
	}
	poly := &Polygon{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}, VertexColors: []core.Color{core.Transparent}}
	for i, v := range poly.Vertices() {
		if v.Color&0xff != 0 {
			t.Fatalf("core.Transparent polygon vertex %d color = %#x, want alpha 0", i, uint32(v.Color))
		}
	}
}

func TestLineDrawsOneStopPerPointUpToMaxLineStops(t *testing.T) {
	grad := make([]ColorStop, 2000)
	for i := range grad {
		grad[i] = ColorStop{T: float32(i) / float32(len(grad)-1), Color: core.RGB(0xff0000)}
	}
	line := &Line{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}}, Width: 10, Gradient: grad}
	if len(line.Vertices()) == 0 {
		t.Fatal("a 2000-stop gradient line drew nothing")
	}
	line.Gradient = make([]ColorStop, MaxLineStops+1)
	if len(line.Vertices()) != 0 {
		t.Fatal("a gradient over MaxLineStops drew vertices")
	}
}

func TestMeshTintAppliesOnTheBlendPath(t *testing.T) {
	tint := core.Color(0xff000080)
	line := &Line{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}}, Width: 10, Blend: core.CompositeMultiply, Tint: tint}
	poly := &Polygon{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}, Blend: core.CompositeMultiply, Tint: tint}
	for name, draw := range map[string]func(*core.Drawing){"line": line.Draw, "polygon": poly.Draw} {
		d := core.NewDrawing(nil)
		draw(d)
		if len(d.Vertices) == 0 {
			t.Fatalf("%s with Blend drew no vertices", name)
		}
		for i, v := range d.Vertices {
			if v.Color != tint {
				t.Fatalf("%s with Blend drew vertex %d color %#x, want the tint %#x", name, i, uint32(v.Color), uint32(tint))
			}
		}
	}
}
