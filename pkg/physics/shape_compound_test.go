package physics_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

// lShape returns an L whose 60x10 bar runs along the top from (x, y) and whose 10x30 leg hangs from the bar's right end, leaving a 50x30 notch under the bar to the left of the leg.
func lShape(t testing.TB, x, y float32) physics.Shape {
	t.Helper()
	bar := mustPolygon(t, 0, x, y, x+60, y, x+60, y+10, x, y+10)
	leg := mustPolygon(t, 0, x+50, y+10, x+60, y+10, x+60, y+40, x+50, y+40)
	return physics.CompoundShape(bar, leg)
}

func TestCompoundShapeGeometry(t *testing.T) {
	s := lShape(t, 100, 50)
	if s.Empty() {
		t.Fatal("L compound reports Empty")
	}
	if got, want := s.Bounds(), (physics.Box{X: 100, Y: 50, W: 60, H: 40}); got != want {
		t.Fatalf("Bounds = %+v, want %+v", got, want)
	}
	if !s.Contains(110, 55) || !s.Contains(155, 85) {
		t.Fatal("Contains misses a point of the bar or the leg")
	}
	if s.Contains(120, 75) {
		t.Fatal("Contains reports a point in the notch")
	}
	if got := s.Area(); math.Abs(float64(got)-900) > 1e-3 {
		t.Fatalf("Area = %v, want 900", got)
	}
	// Bar: area 600 at (130, 55); leg: area 300 at (155, 75).
	wantX, wantY := (600*130+300*155)/900.0, (600*55+300*75)/900.0
	if cx, cy := s.Centroid(); math.Abs(float64(cx)-wantX) > 1e-3 || math.Abs(float64(cy)-wantY) > 1e-3 {
		t.Fatalf("Centroid = (%v, %v), want (%v, %v)", cx, cy, wantX, wantY)
	}
	// Each rectangle's inertia about its own center at its share of the mass, moved to the centroid by the parallel-axis theorem.
	const mass = 9
	barM, legM := mass*600/900.0, mass*300/900.0
	wantI := barM*(60*60+10*10)/12 + barM*(math.Pow(130-wantX, 2)+math.Pow(55-wantY, 2)) +
		legM*(10*10+30*30)/12 + legM*(math.Pow(155-wantX, 2)+math.Pow(75-wantY, 2))
	if got := s.MomentOfInertia(mass); math.Abs(float64(got)-wantI) > 1e-2 {
		t.Fatalf("MomentOfInertia = %v, want %v", got, wantI)
	}

	moved := s.Translated(5, -5)
	if moved.Compound == s.Compound {
		t.Fatal("Translated shares the Compound")
	}
	if got := moved.Bounds(); got != (physics.Box{X: 105, Y: 45, W: 60, H: 40}) {
		t.Fatalf("Translated Bounds = %+v", got)
	}
	if s.Bounds().X != 100 {
		t.Fatal("Translated changed the original compound")
	}

	for name, c := range map[string]physics.Shape{
		"no parts":    physics.CompoundShape(),
		"empty part":  physics.CompoundShape(mustPolygon(t, 0, 0, 0, 10, 0, 10, 10), physics.Polygon{}),
		"nil pointer": {Kind: physics.ShapeCompound},
	} {
		if !c.Empty() || c.Contains(5, 5) || c.Bounds() != (physics.Box{}) || c.Area() != 0 {
			t.Fatalf("%s: want an empty compound with no area, bounds or inside", name)
		}
	}
}

func TestTestShapesAndRaycastCompound(t *testing.T) {
	l := lShape(t, 100, 50)
	if c := physics.TestShapes(physics.BoxShape(physics.Box{X: 110, Y: 70, W: 10, H: 10}), l); c.Hit {
		t.Fatalf("box in the notch hits the L: %+v", c)
	}
	// A box pressed 2 into the leg's left face and 1 into the bar's underside reports the deeper leg contact, pushed out to the left.
	c := physics.TestShapes(physics.BoxShape(physics.Box{X: 142, Y: 59, W: 10, H: 10}), l)
	if !c.Hit || c.NormalX != -1 || c.NormalY != 0 || math.Abs(float64(c.Depth)-2) > 1e-4 {
		t.Fatalf("box against the leg = %+v, want normal (-1, 0) depth 2", c)
	}
	// Swapped, the normal points from the box toward the L.
	if c := physics.TestShapes(l, physics.BoxShape(physics.Box{X: 142, Y: 59, W: 10, H: 10})); !c.Hit || c.NormalX != 1 {
		t.Fatalf("L against the box = %+v, want normal (1, 0)", c)
	}
	if c := physics.TestShapes(l, lShape(t, 150, 80)); !c.Hit {
		t.Fatal("overlapping compounds report no hit")
	}

	// A ray up through the notch passes the leg and stops at the bar's underside.
	hit, ok := physics.RaycastShape(core.Point{X: 120, Y: 120}, core.Point{X: 120, Y: 0}, l)
	if !ok || math.Abs(float64(hit.Point.Y)-60) > 1e-3 || hit.NormalY != 1 {
		t.Fatalf("ray through the notch = %+v, %v, want the bar's underside at y 60", hit, ok)
	}
	// A ray from the left through the notch reaches the leg, not the hull's slanted edge.
	hit, ok = physics.RaycastShape(core.Point{X: 0, Y: 80}, core.Point{X: 200, Y: 80}, l)
	if !ok || math.Abs(float64(hit.Point.X)-150) > 1e-3 || hit.NormalX != -1 {
		t.Fatalf("ray into the notch = %+v, %v, want the leg's face at x 150", hit, ok)
	}
}

// pegWorld returns a world with a floor whose top is y 200 and a 10x30 peg standing on it from x 110 to 120, and a dynamic L of mass 1 placed lift above the pose where its bar rests on the peg and its leg on the floor.
func pegWorld(t testing.TB, lift float32) (*physics.RigidWorld, *physics.RigidBody) {
	t.Helper()
	floor := physics.NewStaticRigidBox(150, 210, 400, 20)
	peg := physics.NewStaticRigidBox(115, 185, 10, 30)
	l := physics.NewRigidBody(lShape(t, 100, 160-lift), 1)
	w := &physics.RigidWorld{GravityY: 600}
	w.AddBody(floor, peg, l)
	return w, l
}

// assertRestsOnPeg checks that l, built by lShape, rests level with its bar on the peg's top at y 170 and its leg on the floor at y 200, which only the exact outline allows: on its hull the slanted edge across the notch would land on the peg's corner.
func assertRestsOnPeg(t *testing.T, l *physics.RigidBody) {
	t.Helper()
	// Resting, the L's top is at y 160, which puts its centroid 160 + 11.667 and its left end at x 100.
	wantY := 160 + (600*5+300*25)/900.0
	if math.Abs(float64(l.Y)-wantY) > 0.5 || math.Abs(float64(l.Angle)) > 0.01 {
		t.Fatalf("L at (%v, %v) angle %v, want resting level with centroid y %v", l.X, l.Y, l.Angle, wantY)
	}
	if b := l.WorldShape().Bounds(); b.X > 112 || b.X+50 < 120 {
		t.Fatalf("L bounds %+v do not put the peg (x 110..120) under the bar inside the notch", b)
	}
	if !l.Sleeping() && math.Hypot(float64(l.VX), float64(l.VY)) > 1 {
		t.Fatalf("L still moving at (%v, %v)", l.VX, l.VY)
	}
}

func TestRigidCompoundLRestsOnPegInNotch(t *testing.T) {
	w, l := pegWorld(t, 5)
	if want := l.Shape.MomentOfInertia(1); l.Inertia != want {
		t.Fatalf("Inertia = %v, want the compound's %v", l.Inertia, want)
	}
	for range 180 {
		w.Step(step)
	}
	assertRestsOnPeg(t, l)
}

func TestRigidCompoundLRestsOnTilePegInNotch(t *testing.T) {
	grid := physics.NewGrid(40, 25, 10, 10)
	grid.FillRect(0, 20, 40, 1, physics.TileSolid)
	grid.FillRect(11, 17, 1, 3, physics.TileSolid)
	l := physics.NewRigidBody(lShape(t, 100, 155), 1)
	w := &physics.RigidWorld{GravityY: 600, Tiles: grid}
	w.AddBody(l)
	for range 180 {
		w.Step(step)
	}
	assertRestsOnPeg(t, l)
}

func TestRigidFastCompoundStopsOnThinPlatform(t *testing.T) {
	for _, speed := range []float32{3000, 20000} {
		w := &physics.RigidWorld{GravityY: 600}
		platform := physics.NewStaticRigidBox(130, 300, 200, 2)
		l := physics.NewRigidBody(lShape(t, 100, 0), 1)
		l.VY = speed
		w.AddBody(platform, l)
		for i := range 60 {
			w.Step(step)
			if bottom := l.WorldShape().Bounds(); bottom.Y+bottom.H > 299+0.5 {
				t.Fatalf("speed %v: the L's leg reached y %v past the platform's top 299 at step %d", speed, bottom.Y+bottom.H, i)
			}
		}
	}
}

func TestRigidFastCircleStopsAtThinCompoundWall(t *testing.T) {
	// Two thin stacked parts make the wall; the ball aims at the lower one.
	wall := physics.NewStaticRigidBody(physics.CompoundShape(
		physics.NewBoxPolygon(400, 50, 4, 100, 0),
		physics.NewBoxPolygon(400, 150, 4, 100, 0),
	))
	w := &physics.RigidWorld{}
	ball := physics.NewRigidCircle(100, 150, 6, 1)
	ball.VX = 20000
	w.AddBody(wall, ball)
	for i := range 60 {
		w.Step(step)
		if ball.X > 398-6+0.5 {
			t.Fatalf("ball at x %v past the compound wall's face at step %d", ball.X, i)
		}
	}
}

func TestRigidCompoundSaveRestoreBitIdentical(t *testing.T) {
	w, _ := pegWorld(t, 20)
	for range 20 {
		w.Step(step)
	}
	raw, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var snap physics.RigidWorldSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if snap.Version != physics.SnapshotVersion {
		t.Fatalf("snapshot version %d, want %d", snap.Version, physics.SnapshotVersion)
	}
	parts := false
	for _, c := range snap.Contacts {
		parts = parts || c.PartA != 0 || c.PartB != 0
	}
	if !parts {
		t.Fatal("the snapshot's contacts name no compound part, though the L's leg should touch")
	}
	for range 40 {
		w.Step(step)
	}
	want := w.Checksum()
	if err := w.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for range 40 {
		w.Step(step)
	}
	if got := w.Checksum(); got != want {
		t.Fatalf("checksum after restore and 40 steps = %#x, want %#x", got, want)
	}
}

func TestWorldMoveAndSlideThroughCompoundNotch(t *testing.T) {
	// A static L in a World: a small box sliding right under the bar passes the hull's slanted edge and stops at the leg.
	w := &physics.World{}
	w.Add(&physics.Body{Shape: lShape(t, 100, 50)})
	box := physics.NewBoxBody(60, 78, 8, 8)
	box.VX = 600
	for range 10 {
		w.MoveAndSlide(box, 100*time.Millisecond)
	}
	if right := box.Shape.Box.X + box.Shape.Box.W; math.Abs(float64(right)-150) > 1 {
		t.Fatalf("box's right edge at %v, want stopped by the leg at 150", right)
	}
}

func TestRigidCompoundSurvivesShapeSwap(t *testing.T) {
	// Assigning a new compound between steps keeps its world pose and rederives the center of mass and inertia.
	w, l := pegWorld(t, 0)
	w.Step(step)
	l.Shape = lShape(t, 100, 100)
	l.AngularVel, l.VX, l.VY = 0, 0, 0
	cx, cy := l.Shape.Centroid()
	w.Step(step)
	if math.Abs(float64(l.X-cx)) > 0.5 || math.Abs(float64(l.Y-cy)) > 2 {
		t.Fatalf("L at (%v, %v) after the swap, want near its new centroid (%v, %v)", l.X, l.Y, cx, cy)
	}
	if want := l.Shape.MomentOfInertia(l.Mass); math.Abs(float64(l.Inertia-want)) > 1e-3*float64(want) {
		t.Fatalf("Inertia = %v, want %v", l.Inertia, want)
	}
}
