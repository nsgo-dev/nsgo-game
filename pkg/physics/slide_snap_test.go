package physics_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
)

// stepDownWorld has an upper floor with its top at Y=128 for X < 160 and a lower floor 16 below it, top at Y=144, for X >= 160.
func stepDownWorld() *physics.World {
	grid := physics.NewGrid(20, 12, 16, 16)
	grid.FillRect(0, 8, 10, 4, physics.TileSolid)
	grid.FillRect(10, 9, 10, 3, physics.TileSolid)
	return &physics.World{Tiles: grid}
}

// walkOffStep walks a grounded 12x12 box right off the upper floor with no gravity, so only floor snapping can bring it down.
func walkOffStep(t *testing.T, snap float32) (*physics.Body, physics.SlideResult) {
	t.Helper()
	const dt = time.Second / 60
	w := stepDownWorld()
	body := physics.NewBoxBody(141, 116, 12, 12)
	body.Grounded = true
	w.Add(body)
	var res physics.SlideResult
	for range 4 {
		body.VX, body.VY = 600, 0
		res = w.MoveAndSlideWith(body, dt, physics.MoveOptions{FloorSnapLength: snap})
	}
	return body, res
}

func TestFloorSnapFollowsAStepDown(t *testing.T) {
	body, res := walkOffStep(t, 20)
	if !near(body.Shape.Box.Bottom(), 144, 1e-3) || !body.Grounded || !res.OnFloor {
		t.Fatalf("snap 20 over a 16 drop: bottom=%v grounded=%v res=%+v, want bottom 144 on the floor", body.Shape.Box.Bottom(), body.Grounded, res)
	}
	if !near(float32(res.LastMotion.X), 10, 1e-3) || res.LastMotion != res.Travel {
		t.Fatalf("LastMotion=%+v Travel=%+v, want the step's 10 px plus the snap", res.LastMotion, res.Travel)
	}
	if res.RealVelocity.X != 600 || res.RealVelocity.Y != 0 {
		t.Fatalf("RealVelocity=%+v, want (600, 0)", res.RealVelocity)
	}
}

func TestFloorSnapIgnoresAFloorFartherThanItsLength(t *testing.T) {
	// The snap is measured from where the step ends: a short snap must not find the upper floor the body has already left.
	body, res := walkOffStep(t, 4)
	if !near(body.Shape.Box.Bottom(), 128, 1e-3) || body.Grounded || res.OnFloor {
		t.Fatalf("snap 4 over a 16 drop: bottom=%v grounded=%v res=%+v, want the body left in the air", body.Shape.Box.Bottom(), body.Grounded, res)
	}
	if len(res.Collisions) != 0 {
		t.Fatalf("a probe that found no floor recorded collisions: %+v", res.Collisions)
	}
}

func TestFloorSnapOffKeepsTheOldBehavior(t *testing.T) {
	body, res := walkOffStep(t, 0)
	if !near(body.Shape.Box.Bottom(), 128, 1e-3) || body.Grounded || res.OnFloor {
		t.Fatalf("no snap: bottom=%v grounded=%v", body.Shape.Box.Bottom(), body.Grounded)
	}
}

func TestFloorSnapDoesNotCancelAJump(t *testing.T) {
	const dt = time.Second / 60
	w := stepDownWorld()
	body := physics.NewBoxBody(40, 116, 12, 12)
	body.Grounded = true
	w.Add(body)
	body.VY = -300
	res := w.MoveAndSlideWith(body, dt, physics.MoveOptions{FloorSnapLength: 20})
	if !near(body.Shape.Box.Bottom(), 123, 1e-3) || body.Grounded || res.OnFloor {
		t.Fatalf("jump with snap: bottom=%v grounded=%v res=%+v, want 5 px up and airborne", body.Shape.Box.Bottom(), body.Grounded, res)
	}
}

func TestFloorSnapNeedsAGroundedBody(t *testing.T) {
	const dt = time.Second / 60
	w := stepDownWorld()
	body := physics.NewBoxBody(40, 110, 12, 12) // 6 px above the floor, falling slowly
	w.Add(body)
	body.VY = 60
	w.MoveAndSlideWith(body, dt, physics.MoveOptions{FloorSnapLength: 20})
	if !near(body.Shape.Box.Bottom(), 123, 1e-3) || body.Grounded {
		t.Fatalf("airborne body with snap: bottom=%v grounded=%v, want it to fall 1 px without snapping", body.Shape.Box.Bottom(), body.Grounded)
	}
}

func TestFloorSnapFollowsInvertedUp(t *testing.T) {
	const dt = time.Second / 60
	// Up is (0, 1): the "floor" is a ceiling slab whose underside is at Y=16, and the body hangs 6 px below it.
	w := &physics.World{}
	w.Add(physics.NewBoxBody(0, 0, 200, 16))
	body := physics.NewBoxBody(50, 22, 12, 12)
	body.Grounded = true
	w.Add(body)
	body.VX = 60
	res := w.MoveAndSlideWith(body, dt, physics.MoveOptions{UpX: 0, UpY: 1, FloorSnapLength: 8})
	if !near(body.Shape.Box.Top(), 16, 1e-3) || !body.Grounded || !res.OnFloor {
		t.Fatalf("inverted up snap: top=%v grounded=%v res=%+v, want top 16 on the floor", body.Shape.Box.Top(), body.Grounded, res)
	}
}
