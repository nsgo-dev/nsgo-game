package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

const polygonStep = time.Second / 60

// cupOutline is a U-shaped cup 100 wide and 100 tall whose 60 by 80 hollow opens upward (Y grows down).
var cupOutline = [][2]float64{{0, 0}, {20, 0}, {20, 80}, {80, 80}, {80, 0}, {100, 0}, {100, 100}, {0, 100}}

func cupPoints() []any {
	out := make([]any, len(cupOutline))
	for i, p := range cupOutline {
		out[i] = []any{p[0], p[1]}
	}
	return out
}

// insideOutline reports whether (x, y) lies inside the closed outline pts by the even-odd rule.
func insideOutline(pts [][2]float64, x, y float64) bool {
	in := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		a, b := pts[i], pts[j]
		if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

func buildPolygonScene(t *testing.T, gravity float32, objs ...sceneformat.ObjectDoc) (*sceneformat.BuiltScene, *sceneformat.PhysicsScene) {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objs}}}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	settings := &sceneformat.PhysicsSettings{HasGravity2D: true, Gravity2D: math2d.Vec2{Y: gravity}}
	ps, err := sceneformat.BuildPhysics(built, settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	return built, ps
}

func taggedRigids(ps *sceneformat.PhysicsScene, tag string) []*physics.RigidBody {
	var out []*physics.RigidBody
	for _, rb := range ps.Rigid2D.Bodies {
		if rb.Tag == tag {
			out = append(out, rb)
		}
	}
	return out
}

func taggedBodies(ps *sceneformat.PhysicsScene, tag string) []*physics.Body {
	var out []*physics.Body
	for _, b := range ps.World2D.Bodies {
		if b.Tag == tag {
			out = append(out, b)
		}
	}
	return out
}

func ballObject(id string, x, y, vx float32) sceneformat.ObjectDoc {
	return sceneformat.ObjectDoc{
		ID: id, X: x, Y: y,
		Components: map[string]any{
			"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "vx": float64(vx)},
			"collider2d": map[string]any{"version": 1, "shape": "circle", "radius": 8.0},
		},
	}
}

func TestCollider2DConcavePolygonSplitsIntoConvexPiecesCoveringTheOutline(t *testing.T) {
	cup := sceneformat.ObjectDoc{ID: "cup", X: 100, Y: 200, Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
	}}
	if err := sceneformat.PhysicsComponentRegistry().CheckComponent("collider2d", cup.Components["collider2d"]); err != nil {
		t.Fatalf("CheckComponent: %v", err)
	}
	_, ps := buildPolygonScene(t, 0, cup)
	rigids := taggedRigids(ps, "cup")
	bodies := taggedBodies(ps, "cup")
	if len(rigids) < 2 || len(bodies) != len(rigids) {
		t.Fatalf("cup has %d rigid and %d query parts, want the same number above 1", len(rigids), len(bodies))
	}
	var area float64
	for i, rb := range rigids {
		if !rb.Static || rb.Shape.Kind != physics.ShapePolygon || rb.Shape.Polygon.Count > physics.MaxPolygonVertices {
			t.Fatalf("part %d = %+v, want a static convex polygon of at most %d vertices", i, rb.Shape, physics.MaxPolygonVertices)
		}
		area += float64(rb.Shape.Area())
	}
	if !(math.Abs(area-5200) <= 0.01) {
		t.Fatalf("parts cover %v square points, want the outline's 5200", area)
	}
	for y := 2.5; y < 100; y += 5 {
		for x := 2.5; x < 100; x += 5 {
			want := insideOutline(cupOutline, x, y)
			var rigidHit, queryHit bool
			for i := range rigids {
				rigidHit = rigidHit || rigids[i].Shape.Contains(float32(100+x), float32(200+y))
				queryHit = queryHit || bodies[i].Shape.Contains(float32(100+x), float32(200+y))
			}
			if rigidHit != want || queryHit != want {
				t.Fatalf("(%v, %v): rigid parts contain it %v, query parts %v, outline %v", x, y, rigidHit, queryHit, want)
			}
		}
	}
}

func TestCollider2DConcavePolygonCollidesLikeConvexPiecesBuiltInGo(t *testing.T) {
	// The Go cup is the same outline built from three convex rectangles.
	rect := func(x0, y0, x1, y1 float32) *physics.RigidBody {
		p, ok := physics.NewPolygon([]core.Point{{X: core.Points(x0), Y: core.Points(y0)}, {X: core.Points(x1), Y: core.Points(y0)}, {X: core.Points(x1), Y: core.Points(y1)}, {X: core.Points(x0), Y: core.Points(y1)}}, 0)
		if !ok {
			t.Fatal("NewPolygon failed")
		}
		return physics.NewStaticRigidBody(physics.PolygonShape(p))
	}
	goBall := physics.NewRigidCircle(130, 210, 8, 1)
	goBall.VX = 250
	w := &physics.RigidWorld{GravityY: 600}
	w.AddBody(rect(100, 200, 120, 300), rect(180, 200, 200, 300), rect(120, 280, 180, 300), goBall)

	cup := sceneformat.ObjectDoc{ID: "cup", X: 100, Y: 200, Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
	}}
	built, ps := buildPolygonScene(t, 600, cup, ballObject("ball", 130, 210, 250))
	ball := ps.RigidBodies2D["ball"]
	for i := range 300 {
		w.Step(polygonStep)
		ps.Step(polygonStep)
		if dx, dy := ball.X-goBall.X, ball.Y-goBall.Y; !(dx*dx+dy*dy <= 0.25) {
			t.Fatalf("step %d: scene ball at (%v, %v), Go ball at (%v, %v)", i, ball.X, ball.Y, goBall.X, goBall.Y)
		}
	}
	if p := built.Object("ball").Doc; !(p.X >= 120) || !(p.X <= 180) || !(p.Y >= 265) || !(p.Y <= 273) {
		t.Fatalf("ball object at (%v, %v), want it resting inside the cup on its floor at y = 272", p.X, p.Y)
	}
}

func TestCollider2DChainsMatchChainShapesBuiltInGo(t *testing.T) {
	src := `
version: 2
layers:
  - name: main
    objects:
      - id: ledge
        x: 10
        "y": 20
        scaleX: 2
        components:
          collider2d: {version: 1, shape: chain, offsetY: 5, points: [[0, 0], [30, 10], [60, 0]]}
      - id: room
        x: 100
        "y": 100
        components:
          collider2d: {version: 1, shape: chain, loop: true, points: [[0, 0], [200, 0], [200, 200], [0, 200]]}
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id   string
		want physics.Shape
	}{
		{"ledge", physics.ChainShape([]core.Point{{X: 10, Y: 25}, {X: 70, Y: 35}, {X: 130, Y: 25}}, false)},
		{"room", physics.ChainShape([]core.Point{{X: 100, Y: 100}, {X: 300, Y: 100}, {X: 300, Y: 300}, {X: 100, Y: 300}}, true)},
	} {
		for name, got := range map[string]physics.Shape{"rigid": ps.RigidBodies2D[tc.id].Shape, "query": ps.Bodies2D[tc.id].Shape} {
			if got.Kind != physics.ShapeChain || got.Chain.Loop != tc.want.Chain.Loop || len(got.Chain.Points) != len(tc.want.Chain.Points) {
				t.Fatalf("%s %s shape = %+v, want %+v", tc.id, name, got, tc.want)
			}
			for i, p := range got.Chain.Points {
				if q := tc.want.Chain.Points[i]; !(math.Abs(float64(p.X-q.X)) <= 1e-3) || !(math.Abs(float64(p.Y-q.Y)) <= 1e-3) {
					t.Fatalf("%s %s point %d = %v, want %v", tc.id, name, i, p, q)
				}
			}
		}
		if !ps.RigidBodies2D[tc.id].Static {
			t.Fatalf("%s rigid body is not static", tc.id)
		}
	}

	// A ball inside the looped room bounces around without escaping it, as with a Go-built chain.
	ball := ballObject("ball", 200, 200, 400)
	ball.Components["body2d"].(map[string]any)["vy"] = -300.0
	_, ps2 := buildPolygonScene(t, 600, doc.Layers[0].Objects[1], ball)
	rb := ps2.RigidBodies2D["ball"]
	rb.Restitution = 0.8
	for i := range 600 {
		ps2.Step(polygonStep)
		if !(rb.X >= 100) || !(rb.X <= 300) || !(rb.Y >= 100) || !(rb.Y <= 300) {
			t.Fatalf("step %d: ball escaped the looped chain to (%v, %v)", i, rb.X, rb.Y)
		}
	}
}

// groundLoop returns a looped chain outlining a slab whose top edge runs along y = 100 from x = -100 to 2000 in segments of length seg.
func groundLoop(seg float64) []any {
	var pts []any
	for x := -100.0; x <= 2000; x += seg {
		pts = append(pts, []any{x, 100.0})
	}
	return append(pts, []any{2000.0, 200.0}, []any{-100.0, 200.0})
}

func TestCollider2DBallRollsAlongLoopedChainWithoutCatching(t *testing.T) {
	roll := func(seg float64) []float32 {
		ground := sceneformat.ObjectDoc{ID: "ground", Components: map[string]any{
			"collider2d": map[string]any{"version": 1, "shape": "chain", "loop": true, "points": groundLoop(seg)},
		}}
		_, ps := buildPolygonScene(t, 600, ground, ballObject("ball", 20, 92, 200))
		ball := ps.RigidBodies2D["ball"]
		var xs []float32
		for i := range 180 {
			ps.Step(polygonStep)
			if i > 10 && (!(ball.Y >= 91.8) || !(ball.Y <= 92.2) || !(ball.VY >= -5)) {
				t.Fatalf("segments of %v: step %d: ball hopped at x=%v y=%v vy=%v", seg, i, ball.X, ball.Y, ball.VY)
			}
			xs = append(xs, ball.X)
		}
		if !(ball.AngularVel > 0) {
			t.Fatalf("segments of %v: ball is not rolling: angular velocity %v", seg, ball.AngularVel)
		}
		return xs
	}
	seamless := roll(2100)
	seamed := roll(10)
	for i := range seamless {
		if d := seamed[i] - seamless[i]; !(d <= 0.5) || !(d >= -0.5) {
			t.Fatalf("step %d: ball on a chain of short segments at x=%v, on one long segment at %v", i, seamed[i], seamless[i])
		}
	}
	if last := seamed[len(seamed)-1]; !(last >= 300) {
		t.Fatalf("ball only rolled to x=%v", last)
	}
}

func TestCollider2DPolygonAndChainRefuseBadPoints(t *testing.T) {
	pts := func(xy ...float64) []any {
		out := make([]any, 0, len(xy)/2)
		for i := 0; i < len(xy); i += 2 {
			out = append(out, []any{xy[i], xy[i+1]})
		}
		return out
	}
	dynamic := map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0}
	for _, tc := range []struct {
		name  string
		comps map[string]any
		comp  string
		field string
		msg   string
	}{
		{"polygon of two points", map[string]any{"collider2d": map[string]any{"shape": "polygon", "points": pts(0, 0, 10, 0)}}, "collider2d", "points", "at least 3 points"},
		{"polygon without points", map[string]any{"trigger2d": map[string]any{"shape": "polygon"}}, "trigger2d", "points", "at least 3 points"},
		{"collinear polygon", map[string]any{"collider2d": map[string]any{"shape": "polygon", "points": pts(0, 0, 10, 0, 20, 0)}}, "collider2d", "points", "no area"},
		{"self-crossing polygon", map[string]any{"collider2d": map[string]any{"shape": "polygon", "points": pts(0, 0, 10, 10, 10, 0, 0, 10)}}, "collider2d", "points", "cross"},
		{"polygon repeating a point", map[string]any{"collider2d": map[string]any{"shape": "polygon", "points": pts(0, 0, 10, 0, 10, 0, 0, 10)}}, "collider2d", "points", "repeats"},
		{"open chain of one point", map[string]any{"collider2d": map[string]any{"shape": "chain", "points": pts(0, 0)}}, "collider2d", "points", "at least 2 points"},
		{"looped chain of two points", map[string]any{"collider2d": map[string]any{"shape": "chain", "loop": true, "points": pts(0, 0, 10, 0)}}, "collider2d", "points", "at least 3 points"},
		{"chain repeating a point", map[string]any{"collider2d": map[string]any{"shape": "chain", "points": pts(0, 0, 10, 0, 10, 0)}}, "collider2d", "points", "repeats"},
		{"looped chain closing on its first point", map[string]any{"collider2d": map[string]any{"shape": "chain", "loop": true, "points": pts(0, 0, 10, 0, 10, 10, 0, 0)}}, "collider2d", "points", "repeats"},
		{"concave polygon on a dynamic body", map[string]any{"body2d": dynamic, "collider2d": map[string]any{"shape": "polygon", "points": cupPoints()}}, "collider2d", "points", "dynamic body"},
		{"chain on a dynamic body", map[string]any{"body2d": dynamic, "collider2d": map[string]any{"shape": "chain", "points": pts(0, 0, 10, 0)}}, "collider2d", "shape", "dynamic body"},
		{"chain trigger", map[string]any{"collider2d": map[string]any{"shape": "chain", "isTrigger": true, "points": pts(0, 0, 10, 0)}}, "collider2d", "isTrigger", "cannot be a trigger"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "s", Components: tc.comps}}}}}
			if err := sceneformat.ValidateComponents(doc, sceneformat.PhysicsComponentRegistry()); err != nil {
				t.Fatalf("ValidateComponents: %v", err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = sceneformat.BuildPhysics(built, nil, nil)
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.Object != "s" || ce.Component != tc.comp || ce.Field != tc.field || !strings.Contains(ce.Msg, tc.msg) {
				t.Fatalf("BuildPhysics error = %v, want object s component %s field %s saying %q", err, tc.comp, tc.field, tc.msg)
			}
		})
	}

	// Coordinates that are not finite fail the field check, before any scene is built.
	src := `
version: 2
layers:
  - name: main
    objects:
      - id: ground
        components:
          collider2d: {version: 1, shape: chain, points: [[0, 0], [.nan, 4], [10, 0]]}
`
	_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{File: "level.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()})
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Object != "ground" || ce.Component != "collider2d" || ce.Field != "points" || ce.Line == 0 || !strings.Contains(ce.Msg, "point 1") {
		t.Fatalf("ParseWith error = %v, want collider2d field points naming point 1 with a line", err)
	}
	if err := sceneformat.PhysicsComponentRegistry().CheckComponent("trigger2d", map[string]any{"shape": "chain"}); err == nil {
		t.Fatal(`trigger2d accepted shape "chain"`)
	}
}

func TestTrigger2DConcavePolygonFiresOncePerBody(t *testing.T) {
	cup := sceneformat.ObjectDoc{ID: "cup", X: 100, Y: 200, Components: map[string]any{
		"trigger2d": map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
	}}
	// A box over the cup's bottom left corner overlaps the wall and the floor.
	crate := sceneformat.ObjectDoc{ID: "crate", X: 115, Y: 285, Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "box", "width": 20.0, "height": 20.0},
	}}
	_, ps := buildPolygonScene(t, 0, cup, crate)
	overlapping := 0
	parts := 0
	for _, tr := range ps.World2D.Triggers {
		if tr.Tag != "cup" {
			continue
		}
		parts++
		if physics.TestShapes(tr.Shape, ps.Bodies2D["crate"].Shape).Hit {
			overlapping++
		}
	}
	if parts < 2 || overlapping < 2 {
		t.Fatalf("crate overlaps %d of the cup's %d trigger parts, want at least 2 of several", overlapping, parts)
	}
	ps.Step(polygonStep)
	var enters int
	for _, ev := range ps.TriggerEvents() {
		if ev.TriggerID == "cup" && ev.BodyID == "crate" && ev.Kind == sceneformat.TriggerEnter {
			enters++
		}
	}
	if enters != 1 {
		t.Fatalf("crate entered the cup %d times, want once: %+v", enters, ps.TriggerEvents())
	}
}

func TestCollider2DConcavePolygonFollowsKinematicAndRotatedObjects(t *testing.T) {
	cup := sceneformat.ObjectDoc{ID: "cup", X: 100, Y: 200, Components: map[string]any{
		"body2d":     map[string]any{"version": 1, "kind": "kinematic", "vx": 60.0},
		"collider2d": map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
	}}
	built, ps := buildPolygonScene(t, 0, cup)
	before := make([]float32, 0)
	for _, b := range taggedBodies(ps, "cup") {
		before = append(before, b.Shape.Bounds().X)
	}
	for range 60 {
		ps.Step(polygonStep)
	}
	moved := built.Object("cup").Doc.X - 100
	if !(math.Abs(float64(moved-60)) <= 0.01) {
		t.Fatalf("cup moved %v, want 60", moved)
	}
	for i, b := range taggedBodies(ps, "cup") {
		if d := b.Shape.Bounds().X - before[i]; !(math.Abs(float64(d-moved)) <= 0.01) {
			t.Fatalf("query part %d moved %v, want %v with the object", i, d, moved)
		}
	}
	for y := 2.5; y < 100; y += 5 {
		for x := 2.5; x < 100; x += 5 {
			hit := false
			for _, rb := range taggedRigids(ps, "cup") {
				hit = hit || rb.Shape.Contains(float32(100+float64(moved)+x), float32(200+y))
			}
			if want := insideOutline(cupOutline, x, y); hit != want {
				t.Fatalf("(%v, %v) after moving: rigid parts contain it %v, outline %v", x, y, hit, want)
			}
		}
	}

	// A static cup turned a quarter turn keeps its rigid parts together, turned about the outline's centroid.
	turned := sceneformat.ObjectDoc{ID: "turned", X: 100, Y: 200, Rotation: math.Pi / 2, Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
	}}
	_, ps = buildPolygonScene(t, 0, turned)
	ps.Step(polygonStep)
	rigids := taggedRigids(ps, "turned")
	var area, cx, cy float64
	for _, rb := range rigids {
		a := float64(rb.Shape.Area())
		x, y := rb.Shape.Centroid()
		area += a
		cx += a * float64(x)
		cy += a * float64(y)
	}
	cx, cy = cx/area, cy/area
	// The outline's centroid relative to its origin.
	var a2, sx, sy float64
	for i := range cupOutline {
		p, q := cupOutline[i], cupOutline[(i+1)%len(cupOutline)]
		c := p[0]*q[1] - q[0]*p[1]
		a2 += c
		sx += (p[0] + q[0]) * c
		sy += (p[1] + q[1]) * c
	}
	ocx, ocy := sx/(3*a2), sy/(3*a2)
	for y := -140.0; y < 140; y += 5 {
		for x := -140.0; x < 140; x += 5 {
			px, py := cx+x+1.25, cy+y+1.25
			// Undo the quarter turn about the centroid to test the point against the unturned outline.
			lx, ly := (py-cy)+ocx, -(px-cx)+ocy
			want := insideOutline(cupOutline, lx, ly)
			hit := false
			for _, rb := range rigids {
				hit = hit || rb.Shape.Contains(float32(px), float32(py))
			}
			if hit != want {
				t.Fatalf("(%v, %v): turned rigid parts contain it %v, turned outline %v", px, py, hit, want)
			}
		}
	}
}

func TestCollider2DPolygonPointsRoundTripInFlowForm(t *testing.T) {
	src := `version: 2
layers:
  - name: main
    objects:
      - id: cup
        components:
          collider2d:
            points: [[0, 0], [20, 0], [20, 80], [80, 80], [80, 0], [100, 0], [100, 100], [0, 100]]
            shape: polygon
            version: 1
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "points: [[0, 0], [20, 0], [20, 80], [80, 80], [80, 0], [100, 0], [100, 100], [0, 100]]") {
		t.Fatalf("encoded points are not in flow form:\n%s", out)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if out2, err := sceneformat.Encode(again); err != nil || string(out2) != string(out) {
		t.Fatalf("second encode differs (err %v):\n%s\nvs\n%s", err, out2, out)
	}
}

func TestInstancePoolRefusesPolygonOfSeveralPieces(t *testing.T) {
	host := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main"}}}
	built, err := sceneformat.Build(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.BuildPhysics(built, nil, nil); err != nil {
		t.Fatal(err)
	}
	prefab := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "cup", Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
	}}}}}}
	_, err = built.NewInstancePool(prefab, nil, sceneformat.InstanceOptions{Layer: "main"})
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Field != "points" || !strings.Contains(ce.Msg, "InstancePool") {
		t.Fatalf("NewInstancePool error = %v, want a collider2d points error about the pool", err)
	}
}

func TestCollider2DLongWavyPolygonSplitsIntoPiecesCoveringItsArea(t *testing.T) {
	var outline [][2]float64
	for x := 0.0; x <= 2000; x += 4 {
		outline = append(outline, [2]float64{x, 20 * math.Sin(x/15)})
	}
	outline = append(outline, [2]float64{2000, 200}, [2]float64{0, 200})
	pts := make([]any, len(outline))
	var a2 float64
	for i, p := range outline {
		pts[i] = []any{p[0], p[1]}
		q := outline[(i+1)%len(outline)]
		a2 += p[0]*q[1] - q[0]*p[1]
	}
	ground := sceneformat.ObjectDoc{ID: "ground", Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "polygon", "points": pts},
	}}
	_, ps := buildPolygonScene(t, 0, ground)
	var area float64
	for _, rb := range taggedRigids(ps, "ground") {
		if rb.Shape.Kind != physics.ShapePolygon || rb.Shape.Polygon.Count > physics.MaxPolygonVertices {
			t.Fatalf("part %+v is not a convex polygon of at most %d vertices", rb.Shape, physics.MaxPolygonVertices)
		}
		area += float64(rb.Shape.Area())
	}
	if want := math.Abs(a2) / 2; !(math.Abs(area-want) <= want*1e-4) {
		t.Fatalf("parts cover %v square points, want the outline's %v", area, want)
	}
}

// moveCup drives a static cup with an eight_direction controller in one direction for half a second at 120 points per second next to walls, and returns how far it moved.
func moveCup(t *testing.T, action string, walls ...sceneformat.ObjectDoc) (float32, float32) {
	t.Helper()
	cup := sceneformat.ObjectDoc{ID: "cup", X: 100, Y: 200, Components: map[string]any{
		"collider2d":      map[string]any{"version": 1, "shape": "polygon", "points": cupPoints()},
		"eight_direction": map[string]any{"version": 1, "maxSpeed": 120.0, "acceleration": 1e6, "deceleration": 1e6, "axis": ""},
	}}
	built, ps := buildPolygonScene(t, 0, append([]sceneformat.ObjectDoc{cup}, walls...)...)
	if n := len(taggedBodies(ps, "cup")); n < 2 {
		t.Fatalf("cup has %d query parts, want several", n)
	}
	for range 30 {
		built.SimulateControl("cup", sceneformat.EightDirectionComponentName, action)
		ps.Step(polygonStep)
		built.Step(polygonStep)
	}
	o := built.Object("cup").Doc
	return o.X - 100, o.Y - 200
}

func wallObject(id string, x, y, w, h float64) sceneformat.ObjectDoc {
	return sceneformat.ObjectDoc{ID: id, X: float32(x + w/2), Y: float32(y + h/2), Components: map[string]any{
		"collider2d": map[string]any{"version": 1, "shape": "box", "width": w, "height": h},
	}}
}

func TestCollider2DConcavePolygonMovesWithEightDirectionAgainstEveryPiece(t *testing.T) {
	near := func(got, want float32) bool { return math.Abs(float64(got-want)) < 0.5 }
	// In open space the cup's pieces do not block each other.
	for _, tc := range []struct {
		action string
		dx, dy float32
	}{{"left", -60, 0}, {"right", 60, 0}, {"up", 0, -60}, {"down", 0, 60}} {
		if dx, dy := moveCup(t, tc.action); !near(dx, tc.dx) || !near(dy, tc.dy) {
			t.Fatalf("cup moving %s in open space moved (%v, %v), want (%v, %v)", tc.action, dx, dy, tc.dx, tc.dy)
		}
	}
	// A wall 30 points away that only one band of the outline reaches stops the cup, whichever piece that band belongs to. The cup spans x 100 to 200 and y 200 to 300.
	for _, tc := range []struct {
		name   string
		action string
		wall   sceneformat.ObjectDoc
		dx, dy float32
	}{
		{"right post top", "right", wallObject("wall", 230, 200, 20, 10), 30, 0},
		{"right floor", "right", wallObject("wall", 230, 290, 20, 10), 30, 0},
		{"left post top", "left", wallObject("wall", 50, 200, 20, 10), -30, 0},
		{"left floor", "left", wallObject("wall", 50, 290, 20, 10), -30, 0},
		{"left post bottom", "down", wallObject("wall", 100, 330, 10, 20), 0, 30},
		{"right post bottom", "down", wallObject("wall", 190, 330, 10, 20), 0, 30},
		{"left post", "up", wallObject("wall", 100, 150, 10, 20), 0, -30},
		{"right post", "up", wallObject("wall", 190, 150, 10, 20), 0, -30},
	} {
		if dx, dy := moveCup(t, tc.action, tc.wall); !near(dx, tc.dx) || !near(dy, tc.dy) {
			t.Fatalf("cup moving %s into a wall at its %s moved (%v, %v), want (%v, %v)", tc.action, tc.name, dx, dy, tc.dx, tc.dy)
		}
	}
}
