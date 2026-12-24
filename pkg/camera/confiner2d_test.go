package camera_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func pt(x, y float32) core.Point { return core.Point{X: core.Points(x), Y: core.Points(y)} }

func rect(x, y, w, h float32) *core.Bounds {
	return &core.Bounds{Origin: pt(x, y), Size: core.Size{Width: core.Points(w), Height: core.Points(h)}}
}

// viewCorners returns the world corners of a viewW by viewH view centered on pose, at its zoom and rotation, as tilemap.Camera maps it.
func viewCorners(pose camera.Pose2D, viewW, viewH float32) []core.Point {
	cam := tilemap.Camera{X: pose.X, Y: pose.Y, Zoom: pose.Zoom, Rotation: pose.Rotation, Width: viewW, Height: viewH}
	return []core.Point{
		cam.ViewToWorld(pt(0, 0)),
		cam.ViewToWorld(pt(viewW, 0)),
		cam.ViewToWorld(pt(viewW, viewH)),
		cam.ViewToWorld(pt(0, viewH)),
	}
}

// insideConvex reports whether p lies inside the convex polygon poly (either winding) within tol.
func insideConvex(poly []core.Point, p core.Point, tol float64) bool {
	var area float64
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		area += float64(a.X)*float64(b.Y) - float64(a.Y)*float64(b.X)
	}
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		ex, ey := float64(b.X-a.X), float64(b.Y-a.Y)
		l := math.Hypot(ex, ey)
		cross := (ex*float64(p.Y-a.Y) - ey*float64(p.X-a.X)) / l
		if area < 0 {
			cross = -cross
		}
		if cross < -tol {
			return false
		}
	}
	return true
}

func TestNewPolygonConfiner2DRejectsDegeneratePoints(t *testing.T) {
	for name, pts := range map[string][]core.Point{
		"two points":  {pt(0, 0), pt(10, 0)},
		"collinear":   {pt(0, 0), pt(5, 5), pt(10, 10), pt(2, 2)},
		"duplicates":  {pt(1, 1), pt(1, 1), pt(1, 1)},
		"non-finite":  {pt(0, 0), pt(10, 0), pt(float32(math.NaN()), 5)},
		"empty input": nil,
	} {
		if _, err := camera.NewPolygonConfiner2D(pts); !errors.Is(err, camera.ErrDegenerateConfiner2D) {
			t.Errorf("%s: err = %v, want ErrDegenerateConfiner2D", name, err)
		}
	}
	c, err := camera.NewPolygonConfiner2D([]core.Point{pt(0, 0), pt(100, 0), pt(50, 50), pt(100, 100), pt(0, 100)})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Polygon) != 4 {
		t.Fatalf("hull of a square with an interior point has %d vertices, want 4: %v", len(c.Polygon), c.Polygon)
	}
}

func TestConfiner2DBoundsMatchesTilemapClamp(t *testing.T) {
	c := &camera.Confiner2D{Bounds: rect(0, 0, 400, 300)}
	for _, pose := range []camera.Pose2D{
		{X: -50, Y: 500, Zoom: 1},
		{X: 200, Y: 150, Zoom: 2},
		{X: 1000, Y: -1000, Zoom: 0.5, Rotation: 0.3},
	} {
		got := c.Clamp(pose, 320, 180)
		cam := tilemap.Camera{X: pose.X, Y: pose.Y, Zoom: pose.Zoom, Rotation: pose.Rotation, Width: 320, Height: 180, Bounds: c.Bounds}
		cam.Clamp()
		if got.X != cam.X || got.Y != cam.Y {
			t.Errorf("Clamp(%+v) = (%v, %v), want tilemap's (%v, %v)", pose, got.X, got.Y, cam.X, cam.Y)
		}
		if got.Zoom != pose.Zoom || got.Rotation != pose.Rotation {
			t.Errorf("Clamp changed zoom or rotation: %+v -> %+v", pose, got)
		}
	}
}

func TestConfiner2DPolygonKeepsWholeViewInside(t *testing.T) {
	// A convex pentagonal room.
	poly := []core.Point{pt(0, 0), pt(600, 0), pt(800, 300), pt(400, 500), pt(-200, 300)}
	c, err := camera.NewPolygonConfiner2D(poly)
	if err != nil {
		t.Fatal(err)
	}
	const viewW, viewH = 160, 90
	for _, pose := range []camera.Pose2D{
		{X: -500, Y: -500, Zoom: 1},
		{X: 1200, Y: 250, Zoom: 1},
		{X: 400, Y: 900, Zoom: 1.5},
		{X: 700, Y: 450, Zoom: 1, Rotation: 0.6},
		{X: -150, Y: 320, Zoom: 2, Rotation: -1.1},
	} {
		got := c.Clamp(pose, viewW, viewH)
		for _, corner := range viewCorners(got, viewW, viewH) {
			if !insideConvex(poly, corner, 1e-2) {
				t.Fatalf("Clamp(%+v) = (%v, %v) leaves view corner %v outside the polygon", pose, got.X, got.Y, corner)
			}
		}
		if !c.Contains(got, viewW, viewH) {
			t.Fatalf("Contains(Clamp(%+v)) = false", pose)
		}
	}

	// A view already inside is not moved.
	in := camera.Pose2D{X: 300, Y: 250, Zoom: 1}
	if got := c.Clamp(in, viewW, viewH); got.X != in.X || got.Y != in.Y {
		t.Fatalf("Clamp moved an inside view: %+v -> %+v", in, got)
	}

	// With no view size the center is projected onto the nearest edge: (300, -100) lands on the bottom edge y = 0.
	if got := c.Clamp(camera.Pose2D{X: 300, Y: -100, Zoom: 1}, 0, 0); !(math.Abs(float64(got.X-300)) <= 1e-3) || !(math.Abs(float64(got.Y)) <= 1e-3) {
		t.Fatalf("point clamp = (%v, %v), want (300, 0)", got.X, got.Y)
	}
}

func TestConfiner2DPolygonCentersOversizedView(t *testing.T) {
	// A diamond 200 wide and 100 tall cannot hold a 400 by 300 view anywhere; the view centers on it.
	c, err := camera.NewPolygonConfiner2D([]core.Point{pt(100, 0), pt(200, 50), pt(100, 100), pt(0, 50)})
	if err != nil {
		t.Fatal(err)
	}
	got := c.Clamp(camera.Pose2D{X: 900, Y: -300, Zoom: 1}, 400, 300)
	if !(math.Abs(float64(got.X-100)) <= 0.05) || !(math.Abs(float64(got.Y-50)) <= 0.05) {
		t.Fatalf("oversized view = (%v, %v), want centered at (100, 50)", got.X, got.Y)
	}
}

func TestConfiner2DSmoothing(t *testing.T) {
	c := &camera.Confiner2D{Bounds: rect(0, 0, 400, 400), Smoothing: 10}
	const view = 100
	first := c.Step(camera.Pose2D{X: 200, Y: 200, Zoom: 1}, view, view, 16*time.Millisecond)
	if first.X != 200 || first.Y != 200 {
		t.Fatalf("first Step inside = %+v, want unchanged", first)
	}
	// Inside to inside: no lag.
	if got := c.Step(camera.Pose2D{X: 250, Y: 220, Zoom: 1}, view, view, 16*time.Millisecond); got.X != 250 || got.Y != 220 {
		t.Fatalf("inside Step = %+v, want (250, 220) without lag", got)
	}
	// Leaving the area eases toward the clamped position instead of jumping.
	got := c.Step(camera.Pose2D{X: 600, Y: 220, Zoom: 1}, view, view, 16*time.Millisecond)
	if !(got.X > 250 && got.X < 350) {
		t.Fatalf("smoothed Step X = %v, want between 250 and the limit 350", got.X)
	}
	for range 200 {
		got = c.Step(camera.Pose2D{X: 600, Y: 220, Zoom: 1}, view, view, 16*time.Millisecond)
	}
	if !(math.Abs(float64(got.X-350)) <= 0.01) {
		t.Fatalf("converged X = %v, want 350", got.X)
	}
	if snap := c.Snap(camera.Pose2D{X: -100, Y: -100, Zoom: 1}, view, view); snap.X != 50 || snap.Y != 50 {
		t.Fatalf("Snap = %+v, want (50, 50)", snap)
	}
}

// Two fixed cameras confined to neighbouring rooms blend from one confined view to the other without a jump, and Director.Snap confines the full view.
func TestDirector2DBlendsBetweenConfinedCameras(t *testing.T) {
	cam2d := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	dir := camera.NewDirector2D(cam2d)
	dir.Bounds2D = rect(0, 0, 1280, 360)
	dir.DefaultBlend = camera.BlendDef{Duration: 500 * time.Millisecond, Style: camera.BlendLinear}

	// Both cameras sit on the door at x = 640, so only their confiners keep each view in its own room.
	roomA := camera.NewFixed2D("room_a", 640, 180, 1)
	roomA.Confiner2D = &camera.Confiner2D{Bounds: rect(0, 0, 640, 360)}
	roomB := camera.NewFixed2D("room_b", 640, 180, 1)
	roomB.Confiner2D = &camera.Confiner2D{Bounds: rect(640, 0, 640, 360)}
	dir.Add(roomA, 10)
	dir.Add(roomB, 5)

	dir.Snap()
	if cam2d.X != 480 {
		t.Fatalf("snapped room_a X = %v, want 480 (view right edge on the door)", cam2d.X)
	}

	dir.SetPriority(roomB, 20)
	prev := cam2d.X
	for range 40 {
		dir.Step(16 * time.Millisecond)
		if !(cam2d.X >= prev-1e-3) || !(cam2d.X-prev <= 30) {
			t.Fatalf("blend moved X from %v to %v; want a steady move toward room_b", prev, cam2d.X)
		}
		prev = cam2d.X
	}
	if cam2d.X != 800 {
		t.Fatalf("after blend X = %v, want 800 (view left edge on the door)", cam2d.X)
	}
}

func TestDirector2DPolygonConfinerSteadyStateZeroAllocations(t *testing.T) {
	cam2d := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	dir := camera.NewDirector2D(cam2d)
	conf, err := camera.NewPolygonConfiner2D([]core.Point{pt(0, 0), pt(1000, 0), pt(1200, 400), pt(500, 700), pt(-200, 400)})
	if err != nil {
		t.Fatal(err)
	}
	conf.Smoothing = 8
	v := camera.NewFixed2D("room", 0, 0, 1)
	x := float32(-400)
	v.Fixed2DFn = func() core.Point { return pt(x, 900) }
	v.Confiner2D = conf
	dir.Add(v, 1)
	dir.Snap()
	dir.Step(16 * time.Millisecond)

	allocs := testing.AllocsPerRun(20, func() {
		x += 37
		dir.Step(16 * time.Millisecond)
	})
	if !(allocs <= 0) {
		t.Fatalf("Director2D.Step with a polygon Confiner2D allocates %v times per step, want 0", allocs)
	}
}
