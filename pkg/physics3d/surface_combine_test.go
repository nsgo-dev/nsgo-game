package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

const surfaceStep = time.Second / 60

// slideDistance launches a rotation-locked box at 4 m/s across a wide static floor and returns how far it slides before it stops.
func slideDistance(t *testing.T, floorFriction, boxFriction float32, boxCombine physics3d.CombineMode) float32 {
	t.Helper()
	w := physics3d.NewWorld()
	floor := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 100, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5})
	floor.Friction = floorFriction
	w.AddBody(floor)
	box := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5}, 1)
	box.LockRotation = true
	box.LinearDamping = 0
	box.Friction = boxFriction
	box.FrictionCombine = boxCombine
	box.Vel = physics3d.Vec3{X: 4}
	b := w.AddBody(box)
	for range 600 {
		w.Step(surfaceStep)
	}
	if v := b.Vel.Len(); !(v <= 0.05) {
		t.Fatalf("box still moving at %v m/s after 10 s", v)
	}
	return b.Pos.X
}

func TestFrictionCombineModes(t *testing.T) {
	const v0, g = 4.0, 9.81
	want := func(mu float64) float32 { return float32(v0 * v0 / (2 * mu * g)) }

	minDist := slideDistance(t, 1.0, 0.1, physics3d.CombineMin)
	defaultDist := slideDistance(t, 1.0, 0.1, physics3d.CombineDefault)
	maxDist := slideDistance(t, 1.0, 0.1, physics3d.CombineMax)

	// min slides with the smaller coefficient, 0.1.
	if w := want(0.1); !(math.Abs(float64(minDist-w)) <= 0.15*float64(w)) {
		t.Fatalf("frictionCombine min slid %v m, want about %v m (mu 0.1)", minDist, w)
	}
	// The default geometric mean is sqrt(0.1) ~ 0.316.
	if w := want(math.Sqrt(0.1)); !(math.Abs(float64(defaultDist-w)) <= 0.15*float64(w)) {
		t.Fatalf("default combine slid %v m, want about %v m (mu sqrt(0.1))", defaultDist, w)
	}
	if w := want(1.0); !(math.Abs(float64(maxDist-w)) <= 0.2*float64(w)) {
		t.Fatalf("frictionCombine max slid %v m, want about %v m (mu 1)", maxDist, w)
	}
}

func TestFrictionCombinePriorityAndMaterial(t *testing.T) {
	// The floor asks for average and the box for min: min ranks above average, so the pair uses min.
	w := physics3d.NewWorld()
	floor := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 100, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5})
	floor.Material = &physics3d.PhysicsMaterial{Friction: 1, FrictionCombine: physics3d.CombineAverage}
	w.AddBody(floor)
	box := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5}, 1)
	box.LockRotation = true
	box.LinearDamping = 0
	box.ApplyMaterial(physics3d.PhysicsMaterial{Friction: 0.1, FrictionCombine: physics3d.CombineMin})
	box.Vel = physics3d.Vec3{X: 4}
	b := w.AddBody(box)
	for range 600 {
		w.Step(surfaceStep)
	}
	if want := float32(16 / (2 * 0.1 * 9.81)); !(math.Abs(float64(b.Pos.X-want)) <= 0.15*float64(want)) {
		t.Fatalf("min over average slid %v m, want about %v m", b.Pos.X, want)
	}
}

func TestRestitutionCombineMin(t *testing.T) {
	bounce := func(mode physics3d.CombineMode) float32 {
		w := physics3d.NewWorld()
		floor := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5})
		w.AddBody(floor)
		ball := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{Y: 5}, 1)
		ball.Restitution = 0.9
		ball.RestitutionCombine = mode
		b := w.AddBody(ball)
		hit := false
		peak := float32(0)
		for range 120 {
			w.Step(surfaceStep)
			if b.Pos.Y <= 0.65 {
				hit = true
			}
			if hit && b.Pos.Y > peak {
				peak = b.Pos.Y
			}
		}
		return peak
	}
	high := bounce(physics3d.CombineDefault)
	low := bounce(physics3d.CombineMin)
	if !(high >= 3) || !(low <= 1) {
		t.Fatalf("rebound peak default (max) = %v, min = %v; want a high bounce and almost none", high, low)
	}
}

// restOnTiltedGravity rests a box on a flat floor under gravity tilted 25 degrees from vertical, which pulls it along the floor like a 25 degree slope, and returns how far it slid in 2 s of steps of length step.
func restOnTiltedGravity(friction, staticFriction float32, step time.Duration) float32 {
	w := physics3d.NewWorld()
	angle := 25 * math.Pi / 180
	w.Gravity = physics3d.Vec3{X: float32(9.81 * math.Sin(angle)), Y: float32(-9.81 * math.Cos(angle))}
	floor := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 100, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5})
	floor.Friction = friction
	floor.StaticFriction = staticFriction
	w.AddBody(floor)
	box := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5}, 1)
	box.LockRotation = true
	box.LinearDamping = 0
	box.Friction = friction
	box.StaticFriction = staticFriction
	b := w.AddBody(box)
	for elapsed := time.Duration(0); elapsed < 2*time.Second; elapsed += step {
		w.Step(step)
	}
	return b.Pos.X
}

func TestStaticFrictionHoldsBelowItsLimit(t *testing.T) {
	// tan(25 deg) ~ 0.47 lies between the dynamic coefficient 0.3 and the static 0.6.
	for _, step := range []time.Duration{time.Second / 120, surfaceStep, time.Second / 30} {
		if moved := restOnTiltedGravity(0.3, 0.6, step); !(math.Abs(float64(moved)) <= 0.01) {
			t.Fatalf("box with static friction 0.6 slid %v m on a 25 degree slope with %v steps, want it held", moved, step)
		}
	}
	if moved := restOnTiltedGravity(0.3, 0, surfaceStep); !(moved >= 1) {
		t.Fatalf("box with friction 0.3 and no static friction slid %v m on a 25 degree slope, want it to slide", moved)
	}
	// Once the slope beats static friction the box slides with the dynamic coefficient: compare with a box whose single coefficient is 0.3.
	if steep, plain := restOnTiltedGravity(0.3, 0.4, surfaceStep), restOnTiltedGravity(0.3, 0, surfaceStep); !(math.Abs(float64(steep-plain)) <= 0.05*float64(plain)) {
		t.Fatalf("box past its static limit slid %v m, want about the %v m of dynamic friction alone", steep, plain)
	}
}

func TestIgnoreStaticCollision(t *testing.T) {
	type v3 = physics3d.Vec3
	w := physics3d.NewWorld()
	floor := w.AddTriMesh(physics3d.NewTriMeshCollider([]v3{{X: -5, Z: -5}, {X: -5, Z: 5}, {X: 5, Z: 5}, {X: 5, Z: -5}}, []uint32{0, 1, 2, 0, 2, 3}))
	box := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: v3{X: 0.5, Y: 0.5, Z: 0.5}}), v3{Y: 2}, 1))
	w.IgnoreStaticCollision(box, floor.ID)
	if !w.IsStaticCollisionIgnored(box, floor.ID) {
		t.Fatal("IsStaticCollisionIgnored = false after IgnoreStaticCollision")
	}

	snap := w.Save()
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.IgnoredStaticPairs) != 1 || decoded.IgnoredStaticPairs[0] != (physics3d.PairKeySnapshot{A: box.ID, B: floor.ID}) {
		t.Fatalf("IgnoredStaticPairs = %v, want [{%d %d}]", decoded.IgnoredStaticPairs, box.ID, floor.ID)
	}
	restored := physics3d.NewWorld()
	if err := restored.Restore(decoded); err != nil {
		t.Fatal(err)
	}
	if restored.Checksum() != w.Checksum() {
		t.Fatal("restored world checksum differs")
	}

	for range 60 {
		w.Step(surfaceStep)
	}
	if !(box.Pos.Y <= -1) {
		t.Fatalf("box ignoring the floor mesh stopped at y=%v, want it to fall through", box.Pos.Y)
	}

	w.AllowStaticCollision(box, floor.ID)
	box.Pos = v3{Y: 2}
	box.Vel = v3{}
	for range 120 {
		w.Step(surfaceStep)
	}
	if !(box.Pos.Y >= 0.4) || !(box.Pos.Y <= 0.6) {
		t.Fatalf("box allowed to hit the floor mesh rests at y=%v, want 0.5", box.Pos.Y)
	}

	w.IgnoreStaticCollision(box, floor.ID)
	w.RemoveTriMesh(floor.ID)
	if w.IsStaticCollisionIgnored(box, floor.ID) {
		t.Fatal("RemoveTriMesh kept the ignored pair")
	}
}

func TestSurfaceFieldsSurviveSnapshot(t *testing.T) {
	w := physics3d.NewWorld()
	body := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{Y: 1}, 1)
	body.StaticFriction = 0.8
	body.FrictionCombine = physics3d.CombineMultiply
	body.RestitutionCombine = physics3d.CombineMax
	b := w.AddBody(body)
	shared := &physics3d.PhysicsMaterial{Friction: 0.2, StaticFriction: 0.5, FrictionCombine: physics3d.CombineMin, RestitutionCombine: physics3d.CombineAverage}
	other := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 3, Y: 1}, 1)
	other.Material = shared
	o := w.AddBody(other)
	before := w.Checksum()

	data, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatal(err)
	}
	var snap physics3d.WorldSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	fresh := physics3d.NewWorld()
	if err := fresh.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if fresh.Checksum() != before {
		t.Fatal("checksum changed across save and restore")
	}
	byID := map[int]*physics3d.Body{}
	for _, fb := range fresh.Bodies() {
		byID[fb.ID] = fb
	}
	rb := byID[b.ID]
	if rb.StaticFriction != 0.8 || rb.FrictionCombine != physics3d.CombineMultiply || rb.RestitutionCombine != physics3d.CombineMax {
		t.Fatalf("restored body surface = %v %v %v", rb.StaticFriction, rb.FrictionCombine, rb.RestitutionCombine)
	}
	if m := byID[o.ID].Material; m == nil || *m != *shared {
		t.Fatalf("restored material = %+v, want %+v", m, *shared)
	}

	b.StaticFriction = 0.9
	if w.Checksum() == before {
		t.Fatal("checksum ignores StaticFriction")
	}
}

func TestParseCombineMode(t *testing.T) {
	for _, m := range []physics3d.CombineMode{physics3d.CombineDefault, physics3d.CombineAverage, physics3d.CombineMin, physics3d.CombineMultiply, physics3d.CombineMax} {
		got, ok := physics3d.ParseCombineMode(m.String())
		if !ok || got != m {
			t.Fatalf("ParseCombineMode(%q) = %v, %v", m.String(), got, ok)
		}
	}
	if _, ok := physics3d.ParseCombineMode("geometric"); ok {
		t.Fatal("ParseCombineMode accepted an unknown mode")
	}
}

func TestPreSolveFrictionOverrideReplacesStaticFriction(t *testing.T) {
	// Static friction 0.6 holds the box on the 25 degree slope until a PreSolve hook lowers the contact's friction to 0.2, which must then bound static friction too.
	w := physics3d.NewWorld()
	angle := 25 * math.Pi / 180
	w.Gravity = physics3d.Vec3{X: float32(9.81 * math.Sin(angle)), Y: float32(-9.81 * math.Cos(angle))}
	floor := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 100, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5})
	floor.Friction, floor.StaticFriction = 0.3, 0.6
	w.AddBody(floor)
	box := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5}, 1)
	box.LockRotation = true
	box.LinearDamping = 0
	box.Friction, box.StaticFriction = 0.3, 0.6
	b := w.AddBody(box)
	w.PreSolve = func(c *physics3d.PreSolveContact) { c.Friction = 0.2 }
	for range 120 {
		w.Step(surfaceStep)
	}
	if !(b.Pos.X >= 1) {
		t.Fatalf("box whose PreSolve hook set friction 0.2 slid %v m on a 25 degree slope, want it to slide", b.Pos.X)
	}
}

func TestTriangleMaterialCombineMode(t *testing.T) {
	// The floor's per-triangle material asks for frictionCombine min, so a box with friction 0.1 slides with 0.1 rather than the geometric mean sqrt(0.1).
	type v3 = physics3d.Vec3
	w := physics3d.NewWorld()
	ice := &physics3d.PhysicsMaterial{Friction: 1, FrictionCombine: physics3d.CombineMin}
	tm := physics3d.NewTriMeshColliderWithMaterials([]v3{{X: -100, Z: -10}, {X: -100, Z: 10}, {X: 100, Z: 10}, {X: 100, Z: -10}}, []uint32{0, 1, 2, 0, 2, 3}, []*physics3d.PhysicsMaterial{ice}, []uint16{0, 0})
	tm.Friction = 1
	w.AddTriMesh(tm)
	box := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: v3{X: 0.5, Y: 0.5, Z: 0.5}}), v3{Y: 0.5}, 1)
	box.LockRotation = true
	box.LinearDamping = 0
	box.Friction = 0.1
	box.Vel = v3{X: 4}
	b := w.AddBody(box)
	for range 600 {
		w.Step(surfaceStep)
	}
	if want := float32(16 / (2 * 0.1 * 9.81)); !(math.Abs(float64(b.Pos.X-want)) <= 0.15*float64(want)) {
		t.Fatalf("box on a min-combine triangle material slid %v m, want about %v m", b.Pos.X, want)
	}
}
