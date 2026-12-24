package physics_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

// makeSlopeRampWorld builds a world with a flat floor at Y=200 and a ramp of the
// given angle in degrees rising to the right from (60, 200) to (260, 200 - 200*tan(deg)).
func makeSlopeRampWorld(t *testing.T, deg float64) (*physics.World, float64) {
	t.Helper()
	rad := deg * math.Pi / 180
	rise := 200 * math.Tan(rad)
	ramp, ok := physics.NewPolygon([]core.Point{
		{X: 60, Y: 200},
		{X: 260, Y: 200},
		{X: 260, Y: core.Points(200 - rise)},
	}, 0)
	if !ok {
		t.Fatalf("failed to build %.1f-degree ramp polygon", deg)
	}
	w := &physics.World{}
	w.Add(
		physics.NewBoxBody(-40, 200, 340, 20),
		&physics.Body{Tag: "ramp", Shape: physics.PolygonShape(ramp)},
	)
	return w, rad
}

func TestMoveAndSlideFloorStopOnSlope(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// Place a 12x16 box resting on a 30-degree ramp (rising right from x=60, y=200).
	// At x=140, right edge is 152, so ramp height under right edge is 200 - (152-60)*tan(30°).
	runStand := func(stopOnSlope bool) (startX, startY, endX, endY float32, grounded bool) {
		w, rad := makeSlopeRampWorld(t, 30)
		x := float32(140)
		rampY := float32(200 - (float64(x+12)-60)*math.Tan(rad))
		mover := physics.NewBoxBody(x, rampY-16-2, 12, 16)
		w.Add(mover)

		opts := physics.MoveOptions{FloorStopOnSlope: stopOnSlope}
		// Settle onto the ramp first.
		for range 15 {
			mover.VX = 0
			mover.VY += 600 * dtSec
			w.MoveAndSlideWith(mover, dt, opts)
		}
		startX, startY = mover.Shape.Box.X, mover.Shape.Box.Y

		// Stand on the 30-degree ramp for 60 frames with zero horizontal input and gravity.
		for range 60 {
			mover.VX = 0
			mover.VY += 600 * dtSec
			w.MoveAndSlideWith(mover, dt, opts)
		}
		return startX, startY, mover.Shape.Box.X, mover.Shape.Box.Y, mover.Grounded
	}

	sxStop, syStop, exStop, eyStop, gStop := runStand(true)
	if !gStop {
		t.Fatal("FloorStopOnSlope=true: expected body to remain grounded on 30-degree slope")
	}
	if !(math.Abs(float64(exStop-sxStop)) <= 1e-3) || !(math.Abs(float64(eyStop-syStop)) <= 1e-3) {
		t.Fatalf("FloorStopOnSlope=true drifted on 30-degree slope: start=(%v,%v) end=(%v,%v)", sxStop, syStop, exStop, eyStop)
	}

	sxSlide, _, exSlide, _, _ := runStand(false)
	if !(exSlide < sxSlide-5) {
		t.Fatalf("FloorStopOnSlope=false expected downhill slide on 30-degree slope: startX=%v endX=%v", sxSlide, exSlide)
	}

	// Nonzero horizontal input still moves cleanly uphill and downhill with FloorStopOnSlope=true.
	w, rad := makeSlopeRampWorld(t, 30)
	x := float32(130)
	rampY := float32(200 - (float64(x+12)-60)*math.Tan(rad))
	mover := physics.NewBoxBody(x, rampY-16, 12, 16)
	mover.Grounded = true
	w.Add(mover)
	opts := physics.MoveOptions{FloorStopOnSlope: true, FloorSnapLength: 8}
	for range 30 {
		mover.VX = 120
		mover.VY += 600 * dtSec
		w.MoveAndSlideWith(mover, dt, opts)
	}
	if !(mover.Shape.Box.X > x+30) || !mover.Grounded {
		t.Fatalf("FloorStopOnSlope=true blocked uphill input: startX=%v endX=%v grounded=%v", x, mover.Shape.Box.X, mover.Grounded)
	}
	peakX := mover.Shape.Box.X
	for range 30 {
		mover.VX = -120
		mover.VY += 600 * dtSec
		w.MoveAndSlideWith(mover, dt, opts)
	}
	if !(mover.Shape.Box.X < peakX-30) || !mover.Grounded {
		t.Fatalf("FloorStopOnSlope=true blocked downhill input: peakX=%v endX=%v grounded=%v", peakX, mover.Shape.Box.X, mover.Grounded)
	}

	// Compound mover also stays stationary on a 30-degree slope when FloorStopOnSlope=true.
	wc, radC := makeSlopeRampWorld(t, 30)
	cx := float32(140)
	cy := float32(200-(float64(cx+12)-60)*math.Tan(radC)) - 16
	comp := &physics.Body{
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: cx, Y: cy, W: 12, H: 16})},
		),
	}
	wc.Add(comp)
	for range 10 {
		comp.VX = 0
		comp.VY += 600 * dtSec
		wc.MoveAndSlideWith(comp, dt, physics.MoveOptions{FloorStopOnSlope: true})
	}
	startB := comp.Bounds()
	for range 45 {
		comp.VX = 0
		comp.VY += 600 * dtSec
		wc.MoveAndSlideWith(comp, dt, physics.MoveOptions{FloorStopOnSlope: true})
	}
	endB := comp.Bounds()
	if !comp.Grounded || !(math.Abs(float64(endB.X-startB.X)) <= 1e-3) || !(math.Abs(float64(endB.Y-startB.Y)) <= 1e-3) {
		t.Fatalf("compound FloorStopOnSlope=true drifted: grounded=%v start=%+v end=%+v", comp.Grounded, startB, endB)
	}
}

func TestMoveAndSlideFloorConstantSpeed(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())
	const speed = float32(120) // 2 px/step; 30 steps = 60 px surface distance

	measureRamp := func(vx float32, constSpeed bool, snap float32) (dist float64, allGrounded bool) {
		w, rad := makeSlopeRampWorld(t, 30)
		startX := float32(100)
		if vx < 0 {
			startX = 200
		}
		rampY := float32(200 - (float64(startX+12)-60)*math.Tan(rad))
		mover := physics.NewBoxBody(startX, rampY-16, 12, 16)
		mover.Grounded = true
		w.Add(mover)

		opts := physics.MoveOptions{
			FloorConstantSpeed: constSpeed,
			FloorSnapLength:    snap,
		}
		// Prime one resting step so body starts flush on the ramp.
		mover.VX = 0
		mover.VY = 60
		w.MoveAndSlideWith(mover, dt, physics.MoveOptions{FloorStopOnSlope: true})
		p0X, p0Y := float64(mover.Shape.Box.X), float64(mover.Shape.Box.Y)

		allGrounded = true
		for range 30 {
			mover.VX = vx
			if constSpeed {
				mover.VY += 600 * dtSec
			} else {
				mover.VY = 600 * dtSec
			}
			res := w.MoveAndSlideWith(mover, dt, opts)
			if !res.OnFloor {
				allGrounded = false
			}
		}
		p1X, p1Y := float64(mover.Shape.Box.X), float64(mover.Shape.Box.Y)
		return math.Hypot(p1X-p0X, p1Y-p0Y), allGrounded
	}

	// Flat ground reference: 30 steps * 2 px/step = 60 px.
	flatW := &physics.World{}
	flatW.Add(physics.NewBoxBody(0, 200, 400, 20))
	flatMover := physics.NewBoxBody(20, 184, 12, 16)
	flatMover.Grounded = true
	flatW.Add(flatMover)
	for range 30 {
		flatMover.VX = speed
		flatMover.VY += 600 * dtSec
		flatW.MoveAndSlideWith(flatMover, dt, physics.MoveOptions{FloorConstantSpeed: true, FloorSnapLength: 8})
	}
	flatDist := float64(flatMover.Shape.Box.X - 20)

	upConst, upGrounded := measureRamp(speed, true, 8)
	downConst, downGrounded := measureRamp(-speed, true, 8)
	if !upGrounded || !downGrounded {
		t.Fatalf("FloorConstantSpeed=true lost ground: up=%v down=%v", upGrounded, downGrounded)
	}
	if !(math.Abs(upConst-flatDist) <= 0.5) || !(math.Abs(downConst-flatDist) <= 0.5) {
		t.Fatalf("FloorConstantSpeed=true surface distances: flat=%.3f up=%.3f down=%.3f, want ~%.3f", flatDist, upConst, downConst, flatDist)
	}

	// Even with FloorSnapLength=0, steady uphill and downhill walks remain grounded at constant speed.
	upNoSnap, upNSGrounded := measureRamp(speed, true, 0)
	downNoSnap, downNSGrounded := measureRamp(-speed, true, 0)
	if !upNSGrounded || !downNSGrounded || !(math.Abs(upNoSnap-flatDist) <= 0.5) || !(math.Abs(downNoSnap-flatDist) <= 0.5) {
		t.Fatalf("FloorConstantSpeed=true without snap: up=(%.3f,%v) down=(%.3f,%v), want ~(%.3f,true)", upNoSnap, upNSGrounded, downNoSnap, downNSGrounded, flatDist)
	}

	// With FloorConstantSpeed=false, uphill is slower and downhill with snap is faster.
	upVar, _ := measureRamp(speed, false, 8)
	downVar, _ := measureRamp(-speed, false, 8)
	if !(upVar < upConst-3) {
		t.Fatalf("FloorConstantSpeed=false uphill (%.3f) should be noticeably slower than constant speed (%.3f)", upVar, upConst)
	}
	if !(downVar > downConst+3) {
		t.Fatalf("FloorConstantSpeed=false downhill (%.3f) should be noticeably faster than constant speed (%.3f)", downVar, downConst)
	}

	// CharacterBody on Slope segments also honors MoveOptions.FloorConstantSpeed.
	rad30 := math.Pi / 6
	slope := physics.Slope{
		A: core.Point{X: 0, Y: 200},
		B: core.Point{X: 300, Y: core.Points(200 - 300*math.Tan(rad30))},
	}
	ch := physics.NewCharacterBody(physics.NewBoxBody(60, float32(200-72*math.Tan(rad30))-16, 12, 16))
	ch.MoveOptions.FloorConstantSpeed = true
	// Settle one step to record slope GroundNormal.
	ch.Body.VX = 0
	ch.Body.VY = 60
	ch.Move(nil, []physics.Slope{slope}, nil, dt)
	c0X, c0Y := float64(ch.Body.Shape.Box.X), float64(ch.Body.Shape.Box.Y)
	for range 30 {
		ch.Body.VX = speed
		ch.Body.VY += 600 * dtSec
		ch.Move(nil, []physics.Slope{slope}, nil, dt)
	}
	cDist := math.Hypot(float64(ch.Body.Shape.Box.X)-c0X, float64(ch.Body.Shape.Box.Y)-c0Y)
	if !ch.Grounded || !(math.Abs(cDist-flatDist) <= 0.8) {
		t.Fatalf("CharacterBody FloorConstantSpeed slope dist=%.3f grounded=%v, want ~%.3f", cDist, ch.Grounded, flatDist)
	}
}

func TestMoveAndSlideFloorBlockOnWall(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Grounded character on flat floor walks right into a 60-degree steep wall (> default 45° FloorMaxAngle).
	runSteepWall := func(blockOnWall bool) (startY, minY, endX float32, hitWall, grounded bool) {
		w, _ := makeSlopeRampWorld(t, 60)
		// Use a Circle mover so it contacts the 60-degree sloped face directly (normal (-sin60, -cos60))
		// rather than catching on the sharp bottom corner vertex with a horizontal normal.
		mover := physics.NewCircleBody(40, 192, 8) // bottom=200 on flat floor, right=48 approaching wall base at x=60
		mover.Grounded = true
		w.Add(mover)
		startY = mover.Shape.Circle.Y
		minY = startY
		opts := physics.MoveOptions{FloorBlockOnWall: blockOnWall}
		for range 45 {
			mover.VX = 120
			mover.VY += 600 * dtSec
			res := w.MoveAndSlideWith(mover, dt, opts)
			minY = min(minY, mover.Shape.Circle.Y)
			if res.OnRightWall {
				hitWall = true
			}
			grounded = res.OnFloor
		}
		return startY, minY, mover.Shape.Circle.X + mover.Shape.Circle.R, hitWall, grounded
	}

	sYBlock, minYBlock, rightBlock, wallBlock, gBlock := runSteepWall(true)
	if !wallBlock || !gBlock {
		t.Fatalf("FloorBlockOnWall=true: expected wall and floor contact, got wall=%v grounded=%v", wallBlock, gBlock)
	}
	if !(sYBlock-minYBlock <= 1e-2) {
		t.Fatalf("FloorBlockOnWall=true climbed 60-degree wall: startY=%v minY=%v", sYBlock, minYBlock)
	}
	if !(rightBlock <= 65) {
		t.Fatalf("FloorBlockOnWall=true penetrated 60-degree wall: right=%v", rightBlock)
	}

	sYSlide, minYSlide, _, _, _ := runSteepWall(false)
	if !(sYSlide-minYSlide >= 5) {
		t.Fatalf("FloorBlockOnWall=false expected upward slide along 60-degree wall: startY=%v minY=%v", sYSlide, minYSlide)
	}

	// 2. Grounded character walking uphill on a 30-degree slope into a 90-degree vertical wall does not climb the wall.
	w2, rad := makeSlopeRampWorld(t, 30)
	w2.Add(physics.NewBoxBody(160, 40, 16, 160)) // vertical wall at x=160
	x2 := float32(130)
	y2 := float32(200-(float64(x2+12)-60)*math.Tan(rad)) - 16
	m2 := physics.NewBoxBody(x2, y2, 12, 16)
	m2.Grounded = true
	w2.Add(m2)
	opts2 := physics.MoveOptions{FloorConstantSpeed: true, FloorBlockOnWall: true}
	wallHitY := float32(0)
	hitVertWall := false
	for range 60 {
		m2.VX = 120
		m2.VY += 600 * dtSec
		res := w2.MoveAndSlideWith(m2, dt, opts2)
		if res.OnRightWall {
			if !hitVertWall {
				hitVertWall = true
				wallHitY = m2.Shape.Box.Y
			}
		}
	}
	if !hitVertWall {
		t.Fatal("expected uphill mover to hit vertical wall")
	}
	if !(wallHitY-m2.Shape.Box.Y <= 0.25) {
		t.Fatalf("FloorBlockOnWall=true climbed vertical wall from 30-degree slope: hitY=%v finalY=%v", wallHitY, m2.Shape.Box.Y)
	}

	// 3. Jumping upward next to a steep wall is NOT blocked by FloorBlockOnWall.
	w3, _ := makeSlopeRampWorld(t, 60)
	jumper := physics.NewCircleBody(52, 192, 8) // flush against base of 60-degree wall
	jumper.Grounded = true
	w3.Add(jumper)
	jumper.VX = 120
	jumper.VY = -240
	res := w3.MoveAndSlideWith(jumper, dt, physics.MoveOptions{FloorBlockOnWall: true})
	if !(jumper.Shape.Circle.Y < 192-1.5) || res.OnFloor {
		t.Fatalf("FloorBlockOnWall=true blocked jump next to steep wall: Y=%v onFloor=%v", jumper.Shape.Circle.Y, res.OnFloor)
	}
}

func TestMoveAndSlideSafeMargin(t *testing.T) {
	const dt = time.Second / 60

	w := &physics.World{}
	wall := physics.NewBoxBody(100, 0, 16, 120)
	w.Add(wall)

	// SafeMargin = 1.5 keeps a 1.5 px gap from wall at X=100, matching TestMotion.
	mover := physics.NewBoxBody(60, 40, 12, 16) // right=72
	w.Add(mover)
	tmRes, tmHit := w.TestMotion(mover, 60, 0, physics.MoveOptions{SafeMargin: 1.5})
	if !tmHit || !near(float32(tmRes.Travel.X), 26.5, 1e-3) {
		t.Fatalf("TestMotion SafeMargin=1.5 = (%+v, %v), want travel X=26.5", tmRes, tmHit)
	}

	mover.VX = 3600 // 60 px in 1/60 s
	res := w.MoveAndSlideWith(mover, dt, physics.MoveOptions{SafeMargin: 1.5})
	if !res.OnRightWall || !near(mover.Shape.Box.Right(), 98.5, 1e-3) {
		t.Fatalf("MoveAndSlideWith SafeMargin=1.5: right=%v onRightWall=%v, want right=98.5", mover.Shape.Box.Right(), res.OnRightWall)
	}
	w.Remove(mover)

	// Negative / NaN / Inf SafeMargin values are guarded cleanly as 0.
	for _, bad := range []float32{-2, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		b := physics.NewBoxBody(60, 40, 12, 16)
		b.VX = 3600
		r := w.MoveAndSlideWith(b, dt, physics.MoveOptions{SafeMargin: bad})
		if !r.OnRightWall || !near(b.Shape.Box.Right(), 100, 1e-3) || math.IsNaN(float64(b.Shape.Box.X)) {
			t.Fatalf("SafeMargin=%v: right=%v onRightWall=%v, want flush 100", bad, b.Shape.Box.Right(), r.OnRightWall)
		}
	}
}

func TestMoveAndSlidePlatformOnLeaveModes(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Jump off a kinematic RigidBody moving with (pvx, pvy).
	runJump := func(mode physics.PlatformLeaveMode, pvx, pvy float32) (vxOnTakeoff, vyOnTakeoff, vxAfterAir, vyAfterAir float32) {
		rw := &physics.RigidWorld{}
		plat := physics.NewRigidBox(100, 120, 160, 16, 1) // top at y=112
		plat.Kinematic = true
		plat.VX = pvx
		plat.VY = pvy
		rw.AddBody(plat)

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(94, 96, 12, 16) // bottom=112 flush on plat
		player.Grounded = true
		w.Add(player)

		opts := physics.MoveOptions{
			CollideKinematicRigid: true,
			FloorSnapLength:       8,
			PlatformOnLeave:       mode,
		}
		// Ride for 6 frames; Body.VX must stay 0 while grounded (never accumulated per grounded frame!).
		for range 6 {
			rw.Step(dt)
			player.VX = 0
			player.VY += 600 * dtSec
			res := w.MoveAndSlideWith(player, dt, opts)
			if !res.OnFloor {
				t.Fatalf("lost kinematic platform while riding (mode=%d pv=(%v,%v))", mode, pvx, pvy)
			}
			if !near(player.VX, 0, 1e-2) {
				t.Fatalf("PlatformOnLeave=%d mutated Body.VX=%v while still grounded", mode, player.VX)
			}
		}

		// Jump upward on takeoff frame!
		rw.Step(dt)
		player.VX = 0
		player.VY = -240
		takeoffRes := w.MoveAndSlideWith(player, dt, opts)
		if takeoffRes.OnFloor {
			t.Fatalf("player failed to leave platform on jump (mode=%d pv=(%v,%v))", mode, pvx, pvy)
		}
		vxOnTakeoff, vyOnTakeoff = player.VX, player.VY

		// Coast 5 airborne frames with zero gravity to confirm velocity is NEVER applied twice!
		for range 5 {
			rw.Step(dt)
			w.MoveAndSlideWith(player, dt, opts)
		}
		return vxOnTakeoff, vyOnTakeoff, player.VX, player.VY
	}

	// Horizontal + rising platform (120, -60).
	vxNone, vyNone, vxNone2, vyNone2 := runJump(physics.PlatformLeaveDoNothing, 120, -60)
	if !near(vxNone, 0, 1e-3) || !near(vyNone, -240, 1e-3) || vxNone2 != vxNone || vyNone2 != vyNone {
		t.Fatalf("DoNothing rising: takeoff=(%v,%v) air=(%v,%v), want (0,-240)", vxNone, vyNone, vxNone2, vyNone2)
	}

	vxAdd, vyAdd, vxAdd2, vyAdd2 := runJump(physics.PlatformLeaveAddVelocity, 120, -60)
	if !near(vxAdd, 120, 1e-2) || !near(vyAdd, -300, 1e-2) || !near(vxAdd2, vxAdd, 1e-3) || !near(vyAdd2, vyAdd, 1e-3) {
		t.Fatalf("AddVelocity rising: takeoff=(%v,%v) air=(%v,%v), want (120,-300) once", vxAdd, vyAdd, vxAdd2, vyAdd2)
	}

	vxUp, vyUp, vxUp2, vyUp2 := runJump(physics.PlatformLeaveAddUpwardVelocity, 120, -60)
	if !near(vxUp, 120, 1e-2) || !near(vyUp, -300, 1e-2) || !near(vxUp2, vxUp, 1e-3) || !near(vyUp2, vyUp, 1e-3) {
		t.Fatalf("AddUpwardVelocity rising: takeoff=(%v,%v) air=(%v,%v), want (120,-300) once", vxUp, vyUp, vxUp2, vyUp2)
	}

	// Horizontal + descending platform (120, +60).
	vxAddD, vyAddD, _, _ := runJump(physics.PlatformLeaveAddVelocity, 120, 60)
	if !near(vxAddD, 120, 1e-2) || !near(vyAddD, -180, 1e-2) {
		t.Fatalf("AddVelocity descending: takeoff=(%v,%v), want (120,-180)", vxAddD, vyAddD)
	}
	vxUpD, vyUpD, _, _ := runJump(physics.PlatformLeaveAddUpwardVelocity, 120, 60)
	if !near(vxUpD, 120, 1e-2) || !near(vyUpD, -240, 1e-2) {
		t.Fatalf("AddUpwardVelocity descending: takeoff=(%v,%v), want (120,-240) (downward clamped)", vxUpD, vyUpD)
	}

	// 2. Walk off the edge of a conveyor Body (VX=90) and verify one-shot velocity transfer.
	wWalk := &physics.World{}
	belt := physics.NewBoxBody(0, 100, 80, 16)
	belt.VX = 90
	wWalk.Add(belt)
	walker := physics.NewBoxBody(62, 84, 12, 16) // near right edge x=80
	wWalk.Add(walker)
	walkOpts := physics.MoveOptions{PlatformOnLeave: physics.PlatformLeaveAddVelocity}
	leftEdge := false
	for range 20 {
		if !leftEdge {
			walker.VX = 60
		}
		walker.VY += 600 * dtSec
		res := wWalk.MoveAndSlideWith(walker, dt, walkOpts)
		if !res.OnFloor && !leftEdge {
			leftEdge = true
			if !near(walker.VX, 150, 1e-2) {
				t.Fatalf("walk-off PlatformLeaveAddVelocity VX=%v, want 150 (60 + 90)", walker.VX)
			}
		} else if leftEdge {
			if !near(walker.VX, 150, 1e-2) {
				t.Fatalf("airborne after walk-off VX=%v, want constant 150 (no double-apply)", walker.VX)
			}
		}
	}
	if !leftEdge {
		t.Fatal("walker never walked off belt edge")
	}

	// 3. Stepping from moving belt onto static floor clears stale platform velocity before jumping.
	wClear := &physics.World{}
	b1 := physics.NewBoxBody(0, 100, 60, 16)
	b1.VX = 100
	staticFloor := physics.NewBoxBody(60, 100, 100, 16)
	wClear.Add(b1, staticFloor)
	runner := physics.NewBoxBody(40, 84, 12, 16)
	wClear.Add(runner)
	for range 15 {
		runner.VX = 120
		runner.VY = 60
		wClear.MoveAndSlideWith(runner, dt, walkOpts)
	}
	// Now well on staticFloor (X > 70). Jump with VX=0 -> must NOT inherit b1's VX=100!
	runner.VX = 0
	runner.VY = -200
	wClear.MoveAndSlideWith(runner, dt, walkOpts)
	if !near(runner.VX, 0, 1e-3) {
		t.Fatalf("jumping off static floor inherited stale platform VX=%v, want 0", runner.VX)
	}

	// 4. Conveyor tile (TileGridSurface) with PlatformLeaveAddVelocity transfers velocity once on jump.
	{
		grid := &layeredSurfaceGrid{
			Grid: physics.NewGrid(10, 8, 16, 16),
			surfaces: map[[2]int]physics.TileSurface{
				{2, 6}: {VelocityX: 80},
				{3, 6}: {VelocityX: 80},
				{4, 6}: {VelocityX: 80},
			},
		}
		grid.FillRect(0, 6, 10, 2, physics.TileSolid) // floor top at y=96
		wTile := &physics.World{Tiles: grid}
		b := physics.NewBoxBody(40, 80, 12, 16)
		wTile.Add(b)
		tileOpts := physics.MoveOptions{PlatformOnLeave: physics.PlatformLeaveAddVelocity}
		for range 5 {
			b.VX = 0
			b.VY = 60
			res := wTile.MoveAndSlideWith(b, dt, tileOpts)
			if !res.OnFloor || !near(float32(res.PlatformVelocity.X), 80, 1e-2) {
				t.Fatalf("conveyor tile ride: onFloor=%v pv=%+v", res.OnFloor, res.PlatformVelocity)
			}
		}
		b.VX = 0
		b.VY = -220
		res := wTile.MoveAndSlideWith(b, dt, tileOpts)
		if res.OnFloor || !near(b.VX, 80, 1e-2) {
			t.Fatalf("conveyor tile jump: onFloor=%v VX=%v, want 80", res.OnFloor, b.VX)
		}
		wTile.MoveAndSlideWith(b, dt, tileOpts)
		if !near(b.VX, 80, 1e-2) {
			t.Fatalf("conveyor tile airborne VX=%v, want constant 80", b.VX)
		}
	}
}

func TestMovingPlatformRotatingCarryAndLeave(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())
	const (
		pivotX = 100.0
		pivotY = 100.0
		radius = 50.0
		omega  = 1.2 // rad/s clockwise
	)
	dAngle := omega * dt.Seconds()

	// Orbiting horizontal platform gondola whose top-center starts at (pivotX+radius, pivotY) = (150, 100).
	plat := &physics.MovingPlatform{
		Body:   physics.NewBoxBody(130, 100, 40, 10),
		PivotX: pivotX,
		PivotY: pivotY,
		OneWay: true,
	}
	ch := physics.NewCharacterBody(physics.NewBoxBody(144, 84, 12, 16)) // foot center at (150, 100)
	ch.MoveOptions.PlatformOnLeave = physics.PlatformLeaveAddVelocity

	// Settle onto platform on frame 0.
	ch.Body.VY = 60
	ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
	if !ch.Grounded || ch.Riding != plat {
		t.Fatalf("failed to land on rotating platform: grounded=%v riding=%v", ch.Grounded, ch.Riding)
	}

	angle := 0.0
	var lastRes physics.MoveResult
	for step := range 30 {
		prevAngle := angle
		angle += dAngle
		// Orbit the gondola top-center along the circle of radius 50 around (100, 100).
		newTopX := pivotX + radius*math.Cos(angle)
		newTopY := pivotY + radius*math.Sin(angle)
		plat.Body.Shape.Box.X = float32(newTopX - 20)
		plat.Body.Shape.Box.Y = float32(newTopY)
		plat.DeltaX = 0
		plat.DeltaY = 0
		plat.DeltaAngle = float32(angle - prevAngle)
		plat.PivotX = pivotX
		plat.PivotY = pivotY

		ch.Body.VX = 0
		ch.Body.VY += 600 * dtSec
		lastRes = ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
		if !ch.Grounded || ch.Riding != plat {
			t.Fatalf("step %d: lost rotating platform: grounded=%v riding=%v", step, ch.Grounded, ch.Riding)
		}
	}

	// Verify character foot followed the exact circular arc around (pivotX, pivotY).
	footX := float64(ch.Body.Shape.Box.X) + 6
	footY := float64(ch.Body.Shape.Box.Bottom())
	wantFootX := pivotX + radius*math.Cos(angle)
	wantFootY := pivotY + radius*math.Sin(angle)
	if !(math.Abs(footX-wantFootX) <= 0.25) || !(math.Abs(footY-wantFootY) <= 0.25) {
		t.Fatalf("rotating carry foot=(%.3f, %.3f), want (%.3f, %.3f)", footX, footY, wantFootX, wantFootY)
	}

	// Verify PlatformVelocity matches tangential velocity v = omega x r = (-omega*ry, +omega*rx).
	wantVX := -omega * (wantFootY - pivotY)
	wantVY := omega * (wantFootX - pivotX)
	if !(math.Abs(float64(ch.PlatformVelocity.X)-wantVX) <= 0.5) || !(math.Abs(float64(ch.PlatformVelocity.Y)-wantVY) <= 0.5) {
		t.Fatalf("PlatformVelocity=(%v,%v), want (~%.2f, ~%.2f)", ch.PlatformVelocity.X, ch.PlatformVelocity.Y, wantVX, wantVY)
	}
	if lastRes.PlatformVelocity != ch.PlatformVelocity {
		t.Fatalf("MoveResult.PlatformVelocity=%+v != CharacterBody.PlatformVelocity=%+v", lastRes.PlatformVelocity, ch.PlatformVelocity)
	}

	// Jump off the rotating platform: inherits exact tangential velocity once on takeoff!
	ch.Body.VX = 0
	ch.Body.VY = -260
	ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
	if ch.Grounded {
		t.Fatal("expected character to detach on jump from rotating platform")
	}
	if !(math.Abs(float64(ch.Body.VX)-wantVX) <= 0.5) || !(math.Abs(float64(ch.Body.VY)-(-260+wantVY)) <= 0.5) {
		t.Fatalf("takeoff velocity=(%v,%v), want (~%.2f, ~%.2f)", ch.Body.VX, ch.Body.VY, wantVX, -260+wantVY)
	}
	takeoffVX := ch.Body.VX
	// Subsequent airborne step must NOT double-apply platform velocity.
	ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
	if ch.Body.VX != takeoffVX {
		t.Fatalf("airborne VX changed from %v to %v (double-applied platform velocity)", takeoffVX, ch.Body.VX)
	}

	// Non-finite DeltaAngle / PivotX / PivotY are guarded cleanly.
	plat.DeltaAngle = float32(math.NaN())
	plat.PivotX = float32(math.Inf(1))
	ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
	if math.IsNaN(float64(ch.Body.Shape.Box.X)) || math.IsNaN(float64(ch.Body.VX)) {
		t.Fatalf("non-finite rotating platform corrupted character: %+v", ch.Body)
	}
}

func TestMoveAndSlideCollideKinematicRigid(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Default (CollideKinematicRigid: false) skips kinematic rigid bodies (legacy behavior).
	{
		rw := &physics.RigidWorld{}
		kWall := physics.NewRigidBox(80, 50, 16, 80, 1)
		kWall.Kinematic = true
		rw.AddBody(kWall)

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(30, 40, 12, 16)
		w.Add(player)
		for range 30 {
			player.VX = 200
			w.MoveAndSlide(player, dt)
		}
		if !(player.Shape.Box.X >= 100) {
			t.Fatalf("legacy MoveAndSlide was blocked by kinematic rigid body: X=%v", player.Shape.Box.X)
		}
	}

	// 2. Linear moving kinematic RigidBody platform (horizontal + rising + descending).
	{
		rw := &physics.RigidWorld{}
		plat := physics.NewRigidBox(100, 120, 80, 16, 1) // top at y=112
		plat.Kinematic = true
		rw.AddBody(plat)

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(94, 96, 12, 16) // bottom=112
		w.Add(player)
		opts := physics.MoveOptions{CollideKinematicRigid: true, FloorSnapLength: 8}

		// Horizontal ride (+90 px/s for 30 frames = +45 px).
		plat.VX, plat.VY = 90, 0
		for range 30 {
			rw.Step(dt)
			player.VX = 0
			player.VY += 600 * dtSec
			res := w.MoveAndSlideWith(player, dt, opts)
			if !res.OnFloor || !near(float32(res.PlatformVelocity.X), 90, 1e-2) {
				t.Fatalf("horizontal kinematic ride: onFloor=%v pv=%+v", res.OnFloor, res.PlatformVelocity)
			}
		}
		if !near(player.Shape.Box.X+6, plat.X, 0.25) {
			t.Fatalf("horizontal kinematic drift: playerCenterX=%v platX=%v", player.Shape.Box.X+6, plat.X)
		}

		// Rising ride (-60 px/s for 20 frames = -20 px): must stay flush without liftoff!
		plat.VX, plat.VY = 0, -60
		for range 20 {
			rw.Step(dt)
			player.VX = 0
			player.VY += 600 * dtSec
			res := w.MoveAndSlideWith(player, dt, opts)
			if !res.OnFloor || !near(float32(res.PlatformVelocity.Y), -60, 1e-2) {
				t.Fatalf("rising kinematic ride: onFloor=%v pv=%+v", res.OnFloor, res.PlatformVelocity)
			}
		}
		if !near(player.Shape.Box.Bottom(), plat.Y-8, 0.25) {
			t.Fatalf("rising kinematic liftoff: playerBottom=%v platTop=%v", player.Shape.Box.Bottom(), plat.Y-8)
		}

		// Descending ride (+60 px/s for 20 frames = +20 px) with FloorSnapLength.
		plat.VX, plat.VY = 0, 60
		for range 20 {
			rw.Step(dt)
			player.VX = 0
			player.VY += 600 * dtSec
			res := w.MoveAndSlideWith(player, dt, opts)
			if !res.OnFloor {
				t.Fatalf("descending kinematic ride lost floor: playerBottom=%v platTop=%v", player.Shape.Box.Bottom(), plat.Y-8)
			}
		}
		if !near(player.Shape.Box.Bottom(), plat.Y-8, 0.25) {
			t.Fatalf("descending kinematic gap: playerBottom=%v platTop=%v", player.Shape.Box.Bottom(), plat.Y-8)
		}
	}

	// 3. Rotating kinematic RigidBody platform: rides both rising and descending sides with exact v + omega x r.
	for _, tc := range []struct {
		name    string
		offsetX float32
	}{
		{"DescendingSide", 40},
		{"RisingSide", -40},
	} {
		t.Run("RotatingKinematic_"+tc.name, func(t *testing.T) {
			rw := &physics.RigidWorld{}
			beam := physics.NewRigidBox(120, 140, 160, 16, 1) // top at y=132
			beam.Kinematic = true
			beam.AngularVel = 0.4 // clockwise: right side drops, left side rises
			rw.AddBody(beam)

			w := &physics.World{RigidWorld: rw}
			player := physics.NewCircleBody(120+tc.offsetX, 132-6, 6) // bottom touches y=132
			player.Grounded = true
			w.Add(player)

			opts := physics.MoveOptions{
				CollideKinematicRigid: true,
				FloorStopOnSlope:      true,
				FloorSnapLength:       8,
				PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
			}

			var lastRes physics.SlideResult
			for step := range 25 {
				rw.Step(dt)
				player.VX = 0
				player.VY += 600 * dtSec
				lastRes = w.MoveAndSlideWith(player, dt, opts)
				if !lastRes.OnFloor {
					t.Fatalf("step %d (%s): lost rotating beam floor (angle=%v pos=(%v,%v))", step, tc.name, beam.Angle, player.Shape.Circle.X, player.Shape.Circle.Y)
				}
			}

			// Verify PlatformVelocity matches omega x r about (beam.X, beam.Y).
			contactX := float64(player.Shape.Circle.X) - float64(lastRes.FloorNormal.X)*6
			contactY := float64(player.Shape.Circle.Y) - float64(lastRes.FloorNormal.Y)*6
			wantPVX := -float64(beam.AngularVel) * (contactY - float64(beam.Y))
			wantPVY := float64(beam.AngularVel) * (contactX - float64(beam.X))
			if !(math.Abs(float64(lastRes.PlatformVelocity.X)-wantPVX) <= 2.0) || !(math.Abs(float64(lastRes.PlatformVelocity.Y)-wantPVY) <= 2.0) {
				t.Fatalf("%s PlatformVelocity=(%v,%v), want (~%.2f, ~%.2f)", tc.name, lastRes.PlatformVelocity.X, lastRes.PlatformVelocity.Y, wantPVX, wantPVY)
			}

			// Jump off rotating beam and confirm tangential PlatformOnLeave transfer!
			rw.Step(dt)
			player.VX = 0
			player.VY = -260
			jumpRes := w.MoveAndSlideWith(player, dt, opts)
			if jumpRes.OnFloor {
				t.Fatalf("%s failed to jump off rotating beam", tc.name)
			}
			if !(math.Abs(float64(player.VY)-(-260+float64(lastRes.PlatformVelocity.Y))) <= 1.5) {
				t.Fatalf("%s takeoff VY=%v, want ~%.2f", tc.name, player.VY, -260+float64(lastRes.PlatformVelocity.Y))
			}
		})
	}

	// 4. Filtering: Layer/Mask, Sensor, OneWay (+ OneWayDrop), ExcludeRigidBodies.
	{
		layerPlayer := physics.LayerBit(0)
		layerSolid := physics.LayerBit(1)
		layerIgnored := physics.LayerBit(2)

		rw := &physics.RigidWorld{}
		sensor := physics.NewRigidBox(40, 50, 12, 60, 1)
		sensor.Kinematic = true
		sensor.Sensor = true
		sensor.Layer = layerSolid

		wrongLayer := physics.NewRigidBox(60, 50, 12, 60, 1)
		wrongLayer.Kinematic = true
		wrongLayer.Layer = layerIgnored

		excluded := physics.NewRigidBox(80, 50, 12, 60, 1)
		excluded.Kinematic = true
		excluded.Layer = layerSolid

		blocker := physics.NewRigidBox(110, 50, 12, 60, 1) // left edge at 104
		blocker.Kinematic = true
		blocker.Layer = layerSolid

		rw.AddBody(sensor, wrongLayer, excluded, blocker)
		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(10, 42, 12, 16)
		player.Layer = layerPlayer
		player.Mask = layerSolid
		w.Add(player)

		opts := physics.MoveOptions{
			CollideKinematicRigid: true,
			ExcludeRigidBodies:    []*physics.RigidBody{excluded},
		}
		for range 45 {
			player.VX = 200
			w.MoveAndSlideWith(player, dt, opts)
		}
		if !near(player.Shape.Box.Right(), 104, 1e-2) {
			t.Fatalf("kinematic filtering: right=%v, want 104 (skipping sensor, wrong layer, excluded)", player.Shape.Box.Right())
		}

		// One-way kinematic platform: supports from above, drops through when OneWayDrop is set.
		rw2 := &physics.RigidWorld{}
		owPlat := physics.NewRigidBox(100, 100, 80, 10, 1) // top at y=95
		owPlat.Kinematic = true
		owPlat.OneWay = true
		rw2.AddBody(owPlat)
		w2 := &physics.World{RigidWorld: rw2}
		p2 := physics.NewBoxBody(94, 70, 12, 16)
		w2.Add(p2)
		for range 20 {
			p2.VY += 600 * dtSec
			w2.MoveAndSlideWith(p2, dt, physics.MoveOptions{CollideKinematicRigid: true})
		}
		if !p2.Grounded || !near(p2.Shape.Box.Bottom(), 95, 1e-2) {
			t.Fatalf("one-way kinematic landing: grounded=%v bottom=%v, want 95", p2.Grounded, p2.Shape.Box.Bottom())
		}
		p2.OneWayDrop = true
		for range 15 {
			p2.VY += 600 * dtSec
			w2.MoveAndSlideWith(p2, dt, physics.MoveOptions{CollideKinematicRigid: true})
		}
		if !(p2.Shape.Box.Bottom() > 110) {
			t.Fatalf("one-way kinematic drop-through failed: bottom=%v", p2.Shape.Box.Bottom())
		}
	}
}

func TestMoveAndSlidePushDynamicRigid(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Default (PushDynamicRigid: false) skips dynamic rigid bodies.
	{
		rw := &physics.RigidWorld{}
		crate := physics.NewRigidBox(80, 90, 20, 20, 2)
		rw.AddBody(crate)
		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(40, 82, 12, 16)
		w.Add(player)
		for range 30 {
			player.VX = 180
			w.MoveAndSlide(player, dt)
		}
		if !(player.Shape.Box.X >= 100) || crate.VX != 0 {
			t.Fatalf("legacy MoveAndSlide interacted with dynamic crate: playerX=%v crateVX=%v", player.Shape.Box.X, crate.VX)
		}
	}

	// 2. Smoothly push an awake dynamic crate across a static floor without interpenetration or explosion.
	{
		rw := &physics.RigidWorld{GravityY: 600}
		floor := physics.NewStaticRigidBox(200, 160, 400, 20) // top at y=150
		crate := physics.NewRigidBox(100, 140, 20, 20, 2)     // bottom at y=150, left at x=90
		crate.Friction = 0.25
		crate.LockRotation = true
		rw.AddBody(floor, crate)

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(60, 134, 12, 16) // bottom at y=150, right at x=72
		w.Add(player)
		opts := physics.MoveOptions{
			PushDynamicRigid: true,
			MaxPushImpulse:   300,
			PushMassRatio:    1.0,
		}

		for step := range 60 {
			player.VX = 120
			player.VY += 600 * dtSec
			w.MoveAndSlideWith(player, dt, opts)
			rw.Step(dt)

			crateLeft := crate.X - 10
			if !(player.Shape.Box.Right() <= crateLeft+0.5) {
				t.Fatalf("step %d: player interpenetrated dynamic crate: playerRight=%v crateLeft=%v", step, player.Shape.Box.Right(), crateLeft)
			}
			if !(math.Abs(float64(crate.VX)) <= 250) || math.IsNaN(float64(crate.X)) {
				t.Fatalf("step %d: dynamic crate exploded: X=%v VX=%v", step, crate.X, crate.VX)
			}
			if crate.AngularVel != 0 {
				t.Fatalf("step %d: LockRotation crate gained AngularVel=%v", step, crate.AngularVel)
			}
		}
		if !(crate.X > 135) {
			t.Fatalf("crate was not pushed across floor: X=%v, want > 135", crate.X)
		}
	}

	// 3. Pushing a SLEEPING dynamic crate wakes it cleanly and slides it across the floor.
	{
		rw := &physics.RigidWorld{GravityY: 600}
		floor := physics.NewStaticRigidBox(200, 160, 400, 20)
		crate := physics.NewRigidBox(100, 140, 20, 20, 2)
		crate.Friction = 0.2
		crate.LockRotation = true
		rw.AddBody(floor, crate)

		// Let crate fall asleep naturally.
		for range 120 {
			rw.Step(dt)
		}
		if !crate.Sleeping() {
			t.Fatal("expected crate to fall asleep before push test")
		}

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(70, 134, 12, 16)
		w.Add(player)
		opts := physics.MoveOptions{PushDynamicRigid: true}

		woke := false
		for range 45 {
			player.VX = 120
			player.VY += 600 * dtSec
			w.MoveAndSlideWith(player, dt, opts)
			if !crate.Sleeping() {
				woke = true
			}
			rw.Step(dt)
		}
		if !woke || !(crate.X > 120) {
			t.Fatalf("pushing sleeping crate failed: woke=%v sleeping=%v X=%v", woke, crate.Sleeping(), crate.X)
		}
	}

	// 4. MaxPushImpulse and PushMassRatio strictly bound impulse; off-center push rotates unlocked crate.
	{
		singleImpact := func(maxImp, massRatio float32, lockRot bool, playerY float32) (vx, angVel float32) {
			rw := &physics.RigidWorld{}
			crate := physics.NewRigidBox(100, 100, 20, 40, 4) // left=90, y=80..120
			crate.LockRotation = lockRot
			rw.AddBody(crate)
			w := &physics.World{RigidWorld: rw}
			player := physics.NewBoxBody(77, playerY, 12, 10) // right=89, hits at x=90
			player.VX = 200
			w.Add(player)
			w.MoveAndSlideWith(player, dt, physics.MoveOptions{
				PushDynamicRigid: true,
				MaxPushImpulse:   maxImp,
				PushMassRatio:    massRatio,
			})
			return crate.VX, crate.AngularVel
		}

		vxCapped, _ := singleImpact(40, 2.0, true, 95)
		// Impulse capped at 40 on mass 4 -> VX <= 10.
		if !(vxCapped > 0) || !(vxCapped <= 10.01) {
			t.Fatalf("MaxPushImpulse=40 on mass 4 gave VX=%v, want (0, 10]", vxCapped)
		}

		vxLightRatio, _ := singleImpact(0, 0.25, true, 95)
		vxHeavyRatio, _ := singleImpact(0, 4.0, true, 95)
		if !(vxLightRatio > 0 && vxHeavyRatio > vxLightRatio*2) {
			t.Fatalf("PushMassRatio scaling: ratio=0.25 gave VX=%v, ratio=4.0 gave VX=%v", vxLightRatio, vxHeavyRatio)
		}

		// Off-center impact near top of tall crate: unlocked rotates, locked stays at 0 AngularVel.
		_, avUnlocked := singleImpact(0, 1.0, false, 81)
		_, avLocked := singleImpact(0, 1.0, true, 81)
		if avUnlocked == 0 || avLocked != 0 {
			t.Fatalf("LockRotation torque check: unlocked=%v (want !=0), locked=%v (want 0)", avUnlocked, avLocked)
		}

		// Non-finite / negative MaxPushImpulse and PushMassRatio stay finite and bounded.
		for _, bad := range []float32{-5, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
			vxBad, avBad := singleImpact(bad, bad, false, 95)
			if math.IsNaN(float64(vxBad)) || math.IsInf(float64(vxBad), 0) || !(vxBad > 0) || !(vxBad <= 200) ||
				math.IsNaN(float64(avBad)) || math.IsInf(float64(avBad), 0) {
				t.Fatalf("non-finite/negative push params (%v): VX=%v AV=%v", bad, vxBad, avBad)
			}
		}
	}

	// 5. Filtering for dynamic rigid bodies: Layer/Mask, Sensor, ExcludeRigidBodies.
	{
		layerP := physics.LayerBit(0)
		layerBox := physics.LayerBit(1)
		layerOther := physics.LayerBit(2)

		rw := &physics.RigidWorld{}
		sensorCrate := physics.NewRigidBox(40, 50, 16, 16, 2)
		sensorCrate.Sensor = true
		sensorCrate.Layer = layerBox

		wrongLayer := physics.NewRigidBox(65, 50, 16, 16, 2)
		wrongLayer.Layer = layerOther

		excluded := physics.NewRigidBox(90, 50, 16, 16, 2)
		excluded.Layer = layerBox

		target := physics.NewRigidBox(120, 50, 16, 16, 2)
		target.Layer = layerBox

		rw.AddBody(sensorCrate, wrongLayer, excluded, target)
		w := &physics.World{RigidWorld: rw}
		p := physics.NewBoxBody(10, 42, 12, 16)
		p.Layer = layerP
		p.Mask = layerBox
		w.Add(p)

		opts := physics.MoveOptions{
			PushDynamicRigid:   true,
			ExcludeRigidBodies: []*physics.RigidBody{excluded},
		}
		for range 45 {
			p.VX = 200
			w.MoveAndSlideWith(p, dt, opts)
		}
		if sensorCrate.VX != 0 || wrongLayer.VX != 0 || excluded.VX != 0 {
			t.Fatalf("filtered dynamic crates were pushed: sensor=%v wrongLayer=%v excluded=%v", sensorCrate.VX, wrongLayer.VX, excluded.VX)
		}
		if !(target.VX > 0) {
			t.Fatalf("target dynamic crate was not pushed: VX=%v", target.VX)
		}
	}
}

func TestMoveAndSlidePlatformVelSnapshotRoundTrip(t *testing.T) {
	const dt = time.Second / 60

	w := &physics.World{}
	belt := physics.NewBoxBody(0, 100, 120, 16)
	belt.ID = 1
	belt.VX = 85
	player := physics.NewBoxBody(40, 84, 12, 16)
	player.ID = 2
	w.Add(belt, player)

	// Step once on moving belt so player records lastPlatformVX = 85.
	player.VY = 60
	w.MoveAndSlideWith(player, dt, physics.MoveOptions{PlatformOnLeave: physics.PlatformLeaveAddVelocity})
	hBefore := w.Checksum()

	raw, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var snap physics.WorldSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if snap.Version != physics.SnapshotVersion {
		t.Fatalf("snap.Version = %d, want %d", snap.Version, physics.SnapshotVersion)
	}

	restored := &physics.World{}
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Checksum() != hBefore {
		t.Fatalf("restored checksum = %#x, want %#x", restored.Checksum(), hBefore)
	}

	// Jumping off after Restore must still transfer the saved platform velocity!
	rp := restored.Bodies[1]
	rp.VX = 0
	rp.VY = -220
	restored.MoveAndSlideWith(rp, dt, physics.MoveOptions{PlatformOnLeave: physics.PlatformLeaveAddVelocity})
	if !near(rp.VX, 85, 1e-2) {
		t.Fatalf("post-Restore takeoff VX=%v, want 85", rp.VX)
	}

	// Backward compatibility: Version 9 WorldSnapshot still restores cleanly.
	snapV9 := physics.WorldSnapshot{
		Version: 9,
		Bodies: []physics.BodySnapshot{
			{ID: 1, Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10})},
		},
	}
	if err := (&physics.World{}).Restore(snapV9); err != nil {
		t.Fatalf("Restore v9 snapshot failed: %v", err)
	}
}

func TestMoveAndSlideAndCharacterBodyZeroAllocsNewOptions(t *testing.T) {
	const dt = time.Second / 60

	t.Run("MoveAndSlideWithInto_AllOptions", func(t *testing.T) {
		rw := &physics.RigidWorld{GravityY: 600}
		kinPlat := physics.NewRigidBox(120, 160, 200, 16, 1) // top=152
		kinPlat.Kinematic = true
		kinPlat.VX = 40
		crate := physics.NewRigidBox(150, 142, 20, 20, 2) // left=140
		crate.LockRotation = true
		rw.AddBody(kinPlat, crate)

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(127, 136, 12, 16) // right=139, bottom=152
		w.Add(player)

		opts := physics.MoveOptions{
			FloorSnapLength:       8,
			FloorStopOnSlope:      true,
			FloorConstantSpeed:    true,
			FloorBlockOnWall:      true,
			SafeMargin:            0.5,
			PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
			CollideKinematicRigid: true,
			PushDynamicRigid:      true,
			MaxPushImpulse:        200,
			PushMassRatio:         1.0,
		}
		var res physics.SlideResult
		step := func() {
			player.Shape.Box.X = 127
			player.Shape.Box.Y = 136
			player.VX = 120
			player.VY = 60
			player.Grounded = true
			crate.X, crate.Y = 150, 142
			crate.VX, crate.VY = 0, 0
			w.MoveAndSlideWithInto(player, dt, opts, &res)
		}
		step()
		if !res.OnFloor || len(res.Collisions) == 0 || !(crate.VX > 0) {
			t.Fatalf("unexpected warmup state: onFloor=%v cols=%d crateVX=%v", res.OnFloor, len(res.Collisions), crate.VX)
		}
		if allocs := testing.AllocsPerRun(100, step); allocs != 0 {
			t.Fatalf("MoveAndSlideWithInto allocated %.2f times/run, want 0", allocs)
		}
		gamedebug.AssertZeroAllocs(t, 100, step)
	})

	t.Run("CharacterBody_MoveWorldInto_FastPathRigidPush", func(t *testing.T) {
		rw := &physics.RigidWorld{}
		kinPlat := physics.NewRigidBox(120, 160, 200, 16, 1)
		kinPlat.Kinematic = true
		kinPlat.VX = 30
		crate := physics.NewRigidBox(150, 142, 20, 20, 2)
		crate.LockRotation = true
		rw.AddBody(kinPlat, crate)

		w := &physics.World{RigidWorld: rw}
		ch := physics.NewCharacterBody(physics.NewBoxBody(127, 136, 12, 16))
		ch.MoveOptions = physics.MoveOptions{
			FloorSnapLength:       8,
			FloorStopOnSlope:      true,
			FloorConstantSpeed:    true,
			FloorBlockOnWall:      true,
			SafeMargin:            0.5,
			PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
			CollideKinematicRigid: true,
			PushDynamicRigid:      true,
			MaxPushImpulse:        200,
			PushMassRatio:         1.0,
		}
		w.Add(ch.Body)

		var res physics.MoveResult
		step := func() {
			ch.Body.Shape.Box.X = 127
			ch.Body.Shape.Box.Y = 136
			ch.Body.VX = 120
			ch.Body.VY = 60
			ch.Grounded = true
			crate.X, crate.Y = 150, 142
			crate.VX, crate.VY = 0, 0
			ch.MoveWorldInto(w, nil, nil, dt, &res)
		}
		step()
		if !res.Grounded || !(crate.VX > 0) {
			t.Fatalf("unexpected CharacterBody fast-path warmup: grounded=%v crateVX=%v", res.Grounded, crate.VX)
		}
		if allocs := testing.AllocsPerRun(100, step); allocs != 0 {
			t.Fatalf("CharacterBody.MoveWorldInto (fast path) allocated %.2f times/run, want 0", allocs)
		}
		gamedebug.AssertZeroAllocs(t, 100, step)
	})

	t.Run("CharacterBody_MoveWorldInto_RotatingPlatformAndSlopes", func(t *testing.T) {
		rw := &physics.RigidWorld{}
		crate := physics.NewRigidBox(220, 142, 20, 20, 2)
		rw.AddBody(crate)
		w := &physics.World{RigidWorld: rw}
		plat := &physics.MovingPlatform{
			Body:       physics.NewBoxBody(130, 100, 40, 10),
			DeltaAngle: 0.02,
			PivotX:     100,
			PivotY:     100,
			OneWay:     true,
		}
		// Place platform at the rotated arc position matching DeltaAngle = 0.02 about (100, 100).
		rotTopX := float32(100 + 50*math.Cos(0.02))
		rotTopY := float32(100 + 50*math.Sin(0.02))
		plat.Body.Shape.Box.X = rotTopX - 20
		plat.Body.Shape.Box.Y = rotTopY
		slopes := []physics.Slope{{A: core.Point{X: 0, Y: 160}, B: core.Point{X: 80, Y: 130}}}
		platforms := []*physics.MovingPlatform{plat}
		ch := physics.NewCharacterBody(physics.NewBoxBody(144, 84, 12, 16))
		ch.MoveOptions = physics.MoveOptions{
			FloorConstantSpeed:    true,
			PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
			CollideKinematicRigid: true,
			PushDynamicRigid:      true,
		}
		w.Add(plat.Body, ch.Body)

		var res physics.MoveResult
		step := func() {
			ch.Body.Shape.Box.X = 144
			ch.Body.Shape.Box.Y = 84
			ch.Body.VX = 0
			ch.Body.VY = 60
			ch.Grounded = true
			ch.Riding = plat
			ch.MoveWorldInto(w, slopes, platforms, dt, &res)
		}
		step()
		if !res.Grounded || ch.Riding != plat {
			t.Fatalf("unexpected rotating platform warmup: grounded=%v riding=%v", res.Grounded, ch.Riding)
		}
		if allocs := testing.AllocsPerRun(100, step); allocs != 0 {
			t.Fatalf("CharacterBody.MoveWorldInto (combined path) allocated %.2f times/run, want 0", allocs)
		}
		gamedebug.AssertZeroAllocs(t, 100, step)
	})
}

func TestMoveAndSlideFloorBlockOnWallWithFloorSnapAndBodyOrder(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	rad60 := 60 * math.Pi / 180
	rise60 := 200 * math.Tan(rad60)
	ramp60, ok := physics.NewPolygon([]core.Point{
		{X: 60, Y: 200},
		{X: 260, Y: 200},
		{X: 260, Y: core.Points(200 - rise60)},
	}, 0)
	if !ok {
		t.Fatal("failed to build 60-degree ramp")
	}

	// Subtest 1: 60-degree ramp precedes floor in World.Bodies + FloorSnapLength: 8.
	t.Run("RampBeforeFloorInBodies", func(t *testing.T) {
		w := &physics.World{}
		w.Add(
			&physics.Body{Tag: "steep-ramp", Shape: physics.PolygonShape(ramp60)},
			physics.NewBoxBody(-40, 200, 340, 20),
		)
		mover := physics.NewCircleBody(40, 192, 8)
		mover.Grounded = true
		w.Add(mover)

		opts := physics.MoveOptions{
			FloorSnapLength:  8,
			FloorBlockOnWall: true,
		}
		startY := mover.Shape.Circle.Y
		for step := range 45 {
			mover.VX = 120
			mover.VY += 600 * dtSec
			res := w.MoveAndSlideWith(mover, dt, opts)
			if !res.OnFloor {
				t.Fatalf("step %d: lost Grounded against 60-deg wall with FloorSnapLength=8 (pos=(%v,%v))", step, mover.Shape.Circle.X, mover.Shape.Circle.Y)
			}
			if !(startY-mover.Shape.Circle.Y <= 1e-2) {
				t.Fatalf("step %d: climbed 60-deg wall: startY=%v curY=%v", step, startY, mover.Shape.Circle.Y)
			}
		}
	})

	// Subtest 2: Floor is a TileGrid (tested after World.Bodies ramp) + FloorSnapLength: 8.
	t.Run("TileGridFloorWithRampBody", func(t *testing.T) {
		grid := physics.NewGrid(20, 16, 16, 16)
		grid.FillRect(0, 13, 20, 3, physics.TileSolid) // floor top at Y=208
		rampOnTiles, ok := physics.NewPolygon([]core.Point{
			{X: 60, Y: 208},
			{X: 260, Y: 208},
			{X: 260, Y: core.Points(208 - rise60)},
		}, 0)
		if !ok {
			t.Fatal("failed to build rampOnTiles")
		}
		w := &physics.World{Tiles: grid}
		w.Add(&physics.Body{Tag: "steep-ramp", Shape: physics.PolygonShape(rampOnTiles)})
		mover := physics.NewCircleBody(40, 200, 8) // bottom=208
		mover.Grounded = true
		w.Add(mover)

		opts := physics.MoveOptions{
			FloorSnapLength:  8,
			FloorBlockOnWall: true,
		}
		startY := mover.Shape.Circle.Y
		for step := range 45 {
			mover.VX = 120
			mover.VY += 600 * dtSec
			res := w.MoveAndSlideWith(mover, dt, opts)
			if !res.OnFloor {
				t.Fatalf("step %d: lost Grounded on TileGrid floor against 60-deg wall (pos=(%v,%v))", step, mover.Shape.Circle.X, mover.Shape.Circle.Y)
			}
			if !(startY-mover.Shape.Circle.Y <= 1e-2) {
				t.Fatalf("step %d: climbed 60-deg wall on TileGrid floor: startY=%v curY=%v", step, startY, mover.Shape.Circle.Y)
			}
		}
	})
}

func TestJumpOffFastDescendingPlatformDoesNotReSnap(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. World.MoveAndSlideWith: fast descending kinematic platform (pvy = +300) + jump (VY = -200) -> net VY = +100.
	t.Run("WorldMoveAndSlideWith", func(t *testing.T) {
		rw := &physics.RigidWorld{}
		plat := physics.NewRigidBox(100, 120, 160, 16, 1) // top at y=112
		plat.Kinematic = true
		plat.VY = 300 // +5 px/frame downward
		rw.AddBody(plat)

		w := &physics.World{RigidWorld: rw}
		player := physics.NewBoxBody(94, 96, 12, 16) // bottom=112
		player.Grounded = true
		w.Add(player)

		opts := physics.MoveOptions{
			CollideKinematicRigid: true,
			FloorSnapLength:       8,
			PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
		}
		// Ride for 5 frames so lastPlatformVY = +300.
		for range 5 {
			rw.Step(dt)
			player.VX = 0
			player.VY += 600 * dtSec
			res := w.MoveAndSlideWith(player, dt, opts)
			if !res.OnFloor {
				t.Fatal("lost fast descending platform while riding")
			}
		}

		// Jump upward with VY = -200 (< 300 downward platform speed -> post-leave VY = +100).
		rw.Step(dt)
		player.VX = 0
		player.VY = -200
		res := w.MoveAndSlideWith(player, dt, opts)
		if res.OnFloor || player.Grounded {
			t.Fatalf("jumping off fast descending platform re-snapped onto floor: onFloor=%v bottom=%v platTop=%v", res.OnFloor, player.Shape.Box.Bottom(), plat.Y-8)
		}
		if !near(player.VY, 100, 1e-2) {
			t.Fatalf("takeoff VY = %v, want +100 (-200 + 300)", player.VY)
		}
		if !(player.Shape.Box.Bottom() < plat.Y-8-2.0) {
			t.Fatalf("expected clear gap above descending platform: bottom=%v platTop=%v", player.Shape.Box.Bottom(), plat.Y-8)
		}
	})

	// 2. CharacterBody.MoveWorld (fast path) with fast descending kinematic platform.
	t.Run("CharacterBodyMoveWorldFastPath", func(t *testing.T) {
		rw := &physics.RigidWorld{}
		plat := physics.NewRigidBox(100, 120, 160, 16, 1)
		plat.Kinematic = true
		plat.VY = 300
		rw.AddBody(plat)

		w := &physics.World{RigidWorld: rw}
		ch := physics.NewCharacterBody(physics.NewBoxBody(94, 96, 12, 16))
		ch.Grounded = true
		ch.MoveOptions = physics.MoveOptions{
			CollideKinematicRigid: true,
			FloorSnapLength:       8,
			PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
		}
		w.Add(ch.Body)

		for range 5 {
			rw.Step(dt)
			ch.Body.VX = 0
			ch.Body.VY += 600 * dtSec
			res := ch.MoveWorld(w, nil, nil, dt)
			if !res.Grounded {
				t.Fatal("CharacterBody fast path lost descending platform while riding")
			}
		}
		rw.Step(dt)
		ch.Body.VX = 0
		ch.Body.VY = -200
		res := ch.MoveWorld(w, nil, nil, dt)
		if res.Grounded || ch.Grounded || !near(ch.Body.VY, 100, 1e-2) {
			t.Fatalf("CharacterBody fast path re-snapped on descending jump: grounded=%v VY=%v", ch.Grounded, ch.Body.VY)
		}
	})

	// 3. CharacterBody.Move with fast descending MovingPlatform (combined path).
	t.Run("CharacterBodyMovingPlatform", func(t *testing.T) {
		plat := &physics.MovingPlatform{
			Body:   physics.NewBoxBody(40, 100, 120, 12),
			OneWay: true,
		}
		ch := physics.NewCharacterBody(physics.NewBoxBody(94, 84, 12, 16))
		ch.Grounded = true
		ch.Riding = plat
		ch.MoveOptions.PlatformOnLeave = physics.PlatformLeaveAddVelocity

		for range 5 {
			plat.Move(0, 5) // +300 px/s downward
			ch.Body.VX = 0
			ch.Body.VY += 600 * dtSec
			res := ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
			if !res.Grounded || ch.Riding != plat {
				t.Fatal("CharacterBody lost descending MovingPlatform while riding")
			}
		}
		plat.Move(0, 5)
		ch.Body.VX = 0
		ch.Body.VY = -200
		res := ch.Move(nil, nil, []*physics.MovingPlatform{plat}, dt)
		if res.Grounded || ch.Grounded || ch.Riding != nil || !near(ch.Body.VY, 100, 1e-2) {
			t.Fatalf("CharacterBody MovingPlatform re-snapped on descending jump: grounded=%v riding=%v VY=%v", ch.Grounded, ch.Riding, ch.Body.VY)
		}
	})
}

func TestFloorConstantSpeedIntoVerticalWallWithoutFloorBlockOnWall(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	w, rad := makeSlopeRampWorld(t, 30)
	w.Add(physics.NewBoxBody(160, 40, 16, 160)) // vertical 90-degree wall at x=160
	startX := float32(140)
	startY := float32(200-(float64(startX+12)-60)*math.Tan(rad)) - 16
	mover := physics.NewBoxBody(startX, startY, 12, 16)
	mover.Grounded = true
	w.Add(mover)

	opts := physics.MoveOptions{
		FloorConstantSpeed: true,
		FloorBlockOnWall:   false,
		FloorSnapLength:    0,
	}
	hitWall := false
	wallY := float32(0)
	for step := range 60 {
		mover.VX = 120
		mover.VY += 600 * dtSec
		res := w.MoveAndSlideWith(mover, dt, opts)
		if res.OnRightWall {
			if !hitWall {
				hitWall = true
				wallY = mover.Shape.Box.Y
			}
			if !(wallY-mover.Shape.Box.Y <= 0.25) {
				t.Fatalf("step %d: FloorConstantSpeed=true climbed vertical wall with FloorBlockOnWall=false: wallY=%v curY=%v", step, wallY, mover.Shape.Box.Y)
			}
		}
	}
	if !hitWall {
		t.Fatal("expected mover on 30-degree slope to reach vertical wall")
	}
}

func TestPushDynamicRigidSingleStepMaxImpulseBudgetMultiFace(t *testing.T) {
	const dt = time.Second / 60

	// Build an L-shaped compound dynamic crate in world coordinates around (100, 100):
	// vertical arm at X=[100..120], Y=[60..120]; horizontal foot at X=[60..120], Y=[100..120].
	lShape := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 100, Y: 60, W: 20, H: 60})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 60, Y: 100, W: 60, H: 20})},
	)
	crate := physics.NewRigidBody(lShape, 4)
	crate.LockRotation = true
	rw := &physics.RigidWorld{}
	rw.AddBody(crate)

	w := &physics.World{RigidWorld: rw}
	// Approach diagonally into the inner corner (X=100, Y=100) so the mover hits the vertical face (X=100),
	// slides down, and hits the horizontal face (Y=100) of the SAME dynamic RigidBody in a single step.
	player := physics.NewBoxBody(86, 85, 12, 12) // right=98 (2 px from X=100), bottom=97 (3 px from Y=100)
	player.VX = 600                              // +10 px/step
	player.VY = 600                              // +10 px/step
	w.Add(player)

	const maxImp = float32(40)
	res := w.MoveAndSlideWith(player, dt, physics.MoveOptions{
		PushDynamicRigid: true,
		MaxPushImpulse:   maxImp,
		PushMassRatio:    4.0,
		MaxSlides:        4,
	})
	if len(res.Collisions) < 2 {
		t.Fatalf("expected multi-face collision against L-shaped compound crate, got %d collisions", len(res.Collisions))
	}
	totalImpulse := float64(crate.Mass) * math.Hypot(float64(crate.VX), float64(crate.VY))
	if !(totalImpulse <= float64(maxImp)+1e-2) {
		t.Fatalf("multi-face single-step impulse = %.3f, exceeded MaxPushImpulse = %v (cols=%d v=(%v,%v))", totalImpulse, maxImp, len(res.Collisions), crate.VX, crate.VY)
	}
}

func TestTestMotionAndMoveAndCollideDoNotMutateSleepingDynamicRigid(t *testing.T) {
	const dt = time.Second / 60

	rw := &physics.RigidWorld{GravityY: 600}
	floor := physics.NewStaticRigidBox(100, 160, 240, 20)
	crate := physics.NewRigidBox(100, 140, 20, 20, 2) // left=90
	rw.AddBody(floor, crate)
	for range 120 {
		rw.Step(dt)
	}
	if !crate.Sleeping() {
		t.Fatal("expected crate to sleep before TestMotion/MoveAndCollide")
	}

	w := &physics.World{RigidWorld: rw}
	mover := physics.NewBoxBody(60, 134, 12, 16)
	w.Add(mover)
	opts := physics.MoveOptions{PushDynamicRigid: true, MaxPushImpulse: 200}

	tm, hit := w.TestMotion(mover, 50, 0, opts)
	if !hit || tm.RigidBody != crate {
		t.Fatalf("TestMotion PushDynamicRigid = (%+v, %v), want crate hit", tm, hit)
	}
	if !crate.Sleeping() || crate.VX != 0 || crate.VY != 0 || crate.AngularVel != 0 {
		t.Fatalf("TestMotion mutated sleeping dynamic crate: sleeping=%v v=(%v,%v) av=%v", crate.Sleeping(), crate.VX, crate.VY, crate.AngularVel)
	}

	mc, hit := w.MoveAndCollide(mover, 50, 0, opts)
	if !hit || mc.RigidBody != crate {
		t.Fatalf("MoveAndCollide PushDynamicRigid = (%+v, %v), want crate hit", mc, hit)
	}
	if !crate.Sleeping() || crate.VX != 0 || crate.VY != 0 || crate.AngularVel != 0 {
		t.Fatalf("MoveAndCollide mutated sleeping dynamic crate: sleeping=%v v=(%v,%v) av=%v", crate.Sleeping(), crate.VX, crate.VY, crate.AngularVel)
	}
}

func TestSafeMarginTightCorridorAndSlope(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Tight corridor: floor at y=100, ceiling at y=80 (20 px height); 12x16 box with SafeMargin=0.5 fits cleanly (16 + 2*0.5 = 17 < 20).
	w := &physics.World{}
	w.Add(
		physics.NewBoxBody(0, 100, 300, 16), // floor top=100
		physics.NewBoxBody(0, 64, 300, 16),  // ceiling bottom=80
		physics.NewBoxBody(200, 64, 16, 52), // end wall left=200
	)
	mover := physics.NewBoxBody(20, 82, 12, 16) // 2 px below ceiling, 2 px above floor
	w.Add(mover)
	opts := physics.MoveOptions{SafeMargin: 0.5}
	for range 120 {
		mover.VX = 120
		mover.VY += 600 * dtSec
		w.MoveAndSlideWith(mover, dt, opts)
	}
	if !mover.OnRightWall || !mover.Grounded || !near(mover.Shape.Box.Right(), 199.5, 1e-2) || !near(mover.Shape.Box.Bottom(), 99.5, 1e-2) {
		t.Fatalf("tight corridor SafeMargin=0.5: box=%+v grounded=%v rightWall=%v, want right=199.5 bottom=99.5", mover.Shape.Box, mover.Grounded, mover.OnRightWall)
	}

	// 2. 30-degree slope with SafeMargin=0.5 and FloorStopOnSlope + FloorConstantSpeed.
	ws, rad := makeSlopeRampWorld(t, 30)
	x := float32(120)
	rampY := float32(200 - (float64(x+12)-60)*math.Tan(rad))
	sMover := physics.NewBoxBody(x, rampY-16-2, 12, 16)
	ws.Add(sMover)
	sOpts := physics.MoveOptions{SafeMargin: 0.5, FloorStopOnSlope: true, FloorConstantSpeed: true}
	for range 15 {
		sMover.VX = 0
		sMover.VY += 600 * dtSec
		ws.MoveAndSlideWith(sMover, dt, sOpts)
	}
	if !sMover.Grounded {
		t.Fatal("SafeMargin=0.5 on 30-deg slope failed to ground")
	}
	p0X, p0Y := float64(sMover.Shape.Box.X), float64(sMover.Shape.Box.Y)
	for range 30 {
		sMover.VX = 120
		sMover.VY += 600 * dtSec
		res := ws.MoveAndSlideWith(sMover, dt, sOpts)
		if !res.OnFloor {
			t.Fatalf("SafeMargin=0.5 lost 30-deg slope during uphill walk")
		}
	}
	dist := math.Hypot(float64(sMover.Shape.Box.X)-p0X, float64(sMover.Shape.Box.Y)-p0Y)
	if !(math.Abs(dist-60) <= 1.0) {
		t.Fatalf("SafeMargin=0.5 uphill dist=%.3f, want ~60", dist)
	}
}

func TestFloorStopOnSlopeAirborneAndInvertedUpCeilingWalk(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Airborne diagonal fall with FloorStopOnSlope: true preserves horizontal momentum.
	wAir := &physics.World{}
	wAir.Add(physics.NewBoxBody(0, 300, 300, 20))
	air := physics.NewBoxBody(20, 40, 12, 16)
	air.VX = 100
	air.VY = 50
	wAir.Add(air)
	for range 10 {
		air.VY += 600 * dtSec
		res := wAir.MoveAndSlideWith(air, dt, physics.MoveOptions{FloorStopOnSlope: true})
		if res.OnFloor {
			t.Fatal("unexpected floor contact while airborne")
		}
		if !near(air.VX, 100, 1e-3) {
			t.Fatalf("FloorStopOnSlope altered airborne VX=%v, want 100", air.VX)
		}
	}

	// 2. Inverted Up (UpY = +1, ceiling walking):
	//    - FloorStopOnSlope holds stationary on a 30-degree inverted ceiling slope under upward gravity.
	//    - PlatformLeaveAddUpwardVelocity clamps component against Up (+Y) (i.e. clamps -Y, keeps +Y).
	//    - CharacterBody fast-path jump takeoff (VY = +200 along UpY=+1) does not zero VY or re-ground.
	rad30 := 30 * math.Pi / 180
	drop30 := 200 * math.Tan(rad30)
	ceilRamp, ok := physics.NewPolygon([]core.Point{
		{X: 60, Y: 0},
		{X: 260, Y: 0},
		{X: 260, Y: core.Points(drop30)},
	}, 0)
	if !ok {
		t.Fatal("failed to build inverted ceiling ramp")
	}
	wCeil := &physics.World{}
	wCeil.Add(&physics.Body{Shape: physics.PolygonShape(ceilRamp)})
	cx := float32(140)
	rampBot := float32((float64(cx+12) - 60) * math.Tan(rad30))
	cMover := physics.NewBoxBody(cx, rampBot+2, 12, 16)
	wCeil.Add(cMover)
	ceilOpts := physics.MoveOptions{UpX: 0, UpY: 1, FloorStopOnSlope: true}
	for range 15 {
		cMover.VX = 0
		cMover.VY -= 600 * dtSec // gravity toward ceiling (-Y)
		wCeil.MoveAndSlideWith(cMover, dt, ceilOpts)
	}
	sx, sy := cMover.Shape.Box.X, cMover.Shape.Box.Y
	for range 45 {
		cMover.VX = 0
		cMover.VY -= 600 * dtSec
		wCeil.MoveAndSlideWith(cMover, dt, ceilOpts)
	}
	if !cMover.Grounded || !(math.Abs(float64(cMover.Shape.Box.X-sx)) <= 1e-3) || !(math.Abs(float64(cMover.Shape.Box.Y-sy)) <= 1e-3) {
		t.Fatalf("inverted UpY=+1 FloorStopOnSlope drifted: grounded=%v start=(%v,%v) end=(%v,%v)", cMover.Grounded, sx, sy, cMover.Shape.Box.X, cMover.Shape.Box.Y)
	}

	// Inverted UpY=+1 PlatformLeaveAddUpwardVelocity + CharacterBody fast path jump takeoff.
	rw := &physics.RigidWorld{}
	ceilPlat := physics.NewRigidBox(100, 10, 160, 16, 1) // bottom at y=18
	ceilPlat.Kinematic = true
	ceilPlat.VX = 90
	ceilPlat.VY = -60 // moving into -Up (should be clamped in AddUpwardVelocity)
	rw.AddBody(ceilPlat)

	wInv := &physics.World{RigidWorld: rw}
	ch := physics.NewCharacterBody(physics.NewBoxBody(94, 18, 12, 16)) // top=18 flush on underside
	ch.Grounded = true
	ch.MoveOptions = physics.MoveOptions{
		UpX:                   0,
		UpY:                   1,
		CollideKinematicRigid: true,
		FloorSnapLength:       8,
		PlatformOnLeave:       physics.PlatformLeaveAddUpwardVelocity,
	}
	wInv.Add(ch.Body)
	for range 5 {
		rw.Step(dt)
		ch.Body.VX = 0
		ch.Body.VY -= 600 * dtSec
		res := ch.MoveWorld(wInv, nil, nil, dt)
		if !res.Grounded {
			t.Fatal("inverted ceiling kinematic ride lost floor")
		}
	}
	// Jump along +Up (VY = +200): must detach cleanly, keep VY=+200 (not pulled -60), and inherit VX=+90!
	rw.Step(dt)
	ch.Body.VX = 0
	ch.Body.VY = 200
	jRes := ch.MoveWorld(wInv, nil, nil, dt)
	if jRes.Grounded || ch.Grounded {
		t.Fatalf("inverted UpY=+1 CharacterBody jump re-grounded: grounded=%v VY=%v", ch.Grounded, ch.Body.VY)
	}
	if !near(ch.Body.VX, 90, 1e-2) || !near(ch.Body.VY, 200, 1e-2) {
		t.Fatalf("inverted UpY=+1 AddUpwardVelocity takeoff=(%v,%v), want (90, 200)", ch.Body.VX, ch.Body.VY)
	}
}

func TestRotatingMovingPlatformBlockedBySolidWallAndCeiling(t *testing.T) {
	const dt = time.Second / 60

	// Solid ceiling at row 5 (bottom at Y=96) and solid right wall at col 10 (left at X=160).
	grid := physics.NewGrid(14, 10, 16, 16)
	grid.FillRect(0, 5, 14, 1, physics.TileSolid)  // ceiling bottom Y=96
	grid.FillRect(10, 0, 1, 10, physics.TileSolid) // wall left X=160

	// Platform starts with top at Y=114; character 12x16 stands at X=144..156, Y=98..114 (2 px below ceiling, 4 px left of wall).
	plat := &physics.MovingPlatform{
		Body:   physics.NewBoxBody(130, 114, 40, 10),
		PivotX: 150,
		PivotY: 164, // 50 px below feet; clockwise rotation carries feet right (+X) and slightly up/down; counter-clockwise carries left.
		OneWay: true,
	}
	// Place pivot at (100, 164) so counter-clockwise rotation (DeltaAngle < 0) carries feet UP (-Y) and LEFT,
	// and clockwise rotation (DeltaAngle > 0) carries feet RIGHT (+X) into the wall at X=160!
	plat.PivotX = 150
	plat.PivotY = 164
	ch := physics.NewCharacterBody(physics.NewBoxBody(144, 98, 12, 16))
	ch.Grounded = true
	ch.Riding = plat

	// Push right into wall via clockwise rotation around pivot below feet (rx=0, ry=-50 -> +dAngle moves +X!).
	for range 10 {
		plat.DeltaX, plat.DeltaY = 0, 0
		plat.DeltaAngle = 0.15 // arcDX = +50*sin(0.15) ~ +7.5 px/step right into X=160 wall
		ch.Body.VX = 0
		ch.Body.VY = 0
		ch.Move(grid, nil, []*physics.MovingPlatform{plat}, dt)
		if !(ch.Body.Shape.Box.Right() <= 160.01) {
			t.Fatalf("rotating MovingPlatform pushed character through solid wall: right=%v", ch.Body.Shape.Box.Right())
		}
	}

	// Push upward into ceiling at Y=96 via counter-clockwise rotation around pivot to the left (rx=+50, ry=0 -> -dAngle moves -Y!).
	ch2 := physics.NewCharacterBody(physics.NewBoxBody(120, 98, 12, 16))
	plat2 := &physics.MovingPlatform{
		Body:   physics.NewBoxBody(106, 114, 40, 10),
		PivotX: 76,
		PivotY: 114,
		OneWay: true,
	}
	ch2.Grounded = true
	ch2.Riding = plat2
	for range 10 {
		plat2.DeltaX, plat2.DeltaY = 0, 0
		plat2.DeltaAngle = -0.15 // arcDY = 50*sin(-0.15) ~ -7.5 px/step up into Y=96 ceiling
		ch2.Body.VX = 0
		ch2.Body.VY = 0
		ch2.Move(grid, nil, []*physics.MovingPlatform{plat2}, dt)
		if !(ch2.Body.Shape.Box.Top() >= 95.99) {
			t.Fatalf("rotating MovingPlatform pushed character through solid ceiling: top=%v", ch2.Body.Shape.Box.Top())
		}
	}
}

func TestRestoreV9SnapshotClearsStaleLastPlatformVelocity(t *testing.T) {
	const dt = time.Second / 60

	w := &physics.World{}
	belt := physics.NewBoxBody(0, 100, 120, 16)
	belt.ID = 1
	belt.VX = 110
	player := physics.NewBoxBody(40, 84, 12, 16)
	player.ID = 2
	w.Add(belt, player)

	// Step on belt so live player pointer holds non-zero lastPlatformVX = 110.
	player.VY = 60
	w.MoveAndSlideWith(player, dt, physics.MoveOptions{PlatformOnLeave: physics.PlatformLeaveAddVelocity})

	// Restore a v9 snapshot (which has no LastPlatformVX/VY) reusing the live player pointer (ID=2).
	v9Snap := physics.WorldSnapshot{
		Version: 9,
		Bodies: []physics.BodySnapshot{
			{ID: 1, Shape: physics.BoxShape(physics.Box{X: 0, Y: 100, W: 120, H: 16})},
			{ID: 2, Shape: physics.BoxShape(physics.Box{X: 40, Y: 84, W: 12, H: 16}), Grounded: true},
		},
	}
	if err := w.Restore(v9Snap); err != nil {
		t.Fatalf("Restore v9 onto live world failed: %v", err)
	}
	if w.Bodies[1] != player {
		t.Fatal("expected Restore to reuse live player pointer by ID")
	}

	// Jumping after restoring v9 snapshot must NOT inherit stale VX=110.
	player.VX = 0
	player.VY = -200
	w.MoveAndSlideWith(player, dt, physics.MoveOptions{PlatformOnLeave: physics.PlatformLeaveAddVelocity})
	if !near(player.VX, 0, 1e-3) {
		t.Fatalf("v9 Restore left stale platform velocity: takeoff VX=%v, want 0", player.VX)
	}
}

func TestCharacterBodyTileOnlyOptionsAndCombinedPathKinematicCarry(t *testing.T) {
	const dt = time.Second / 60
	dtSec := float32(dt.Seconds())

	// 1. Tile-only World with CharacterBody.MoveOptions (TileGridSurface conveyor + PlatformLeaveAddVelocity) and 0 allocs!
	t.Run("TileOnlyWorldWithMoveOptions", func(t *testing.T) {
		grid := &layeredSurfaceGrid{
			Grid: physics.NewGrid(12, 8, 16, 16),
			surfaces: map[[2]int]physics.TileSurface{
				{2, 6}: {VelocityX: 75},
				{3, 6}: {VelocityX: 75},
				{4, 6}: {VelocityX: 75},
				{5, 6}: {VelocityX: 75},
			},
		}
		grid.FillRect(0, 6, 12, 2, physics.TileSolid) // floor top Y=96
		w := &physics.World{Tiles: grid}              // NO other bodies, NO RigidWorld!

		ch := physics.NewCharacterBody(physics.NewBoxBody(40, 80, 12, 16))
		ch.MoveOptions = physics.MoveOptions{
			PlatformOnLeave: physics.PlatformLeaveAddVelocity,
			SafeMargin:      0.25,
		}
		w.Add(ch.Body)

		var res physics.MoveResult
		for range 5 {
			ch.Body.VX = 0
			ch.Body.VY = 60
			ch.MoveWorldInto(w, nil, nil, dt, &res)
			if !res.Grounded || !near(float32(res.PlatformVelocity.X), 75, 1e-2) {
				t.Fatalf("tile-only conveyor ride: grounded=%v pv=%+v", res.Grounded, res.PlatformVelocity)
			}
		}

		// Zero steady-state allocations on tile-only MoveWorldInto with MoveOptions!
		allocStep := func() {
			ch.Body.Shape.Box.X = 40
			ch.Body.Shape.Box.Y = 79.75
			ch.Body.VX = 0
			ch.Body.VY = 60
			ch.Grounded = true
			ch.MoveWorldInto(w, nil, nil, dt, &res)
		}
		allocStep()
		if allocs := testing.AllocsPerRun(100, allocStep); allocs != 0 {
			t.Fatalf("tile-only CharacterBody.MoveWorldInto allocated %.2f times/run, want 0", allocs)
		}

		// Jump off tile conveyor -> inherits VX=75 once!
		ch.Body.VX = 0
		ch.Body.VY = -220
		ch.MoveWorldInto(w, nil, nil, dt, &res)
		if res.Grounded || !near(ch.Body.VX, 75, 1e-2) {
			t.Fatalf("tile-only conveyor takeoff: grounded=%v VX=%v, want 75", res.Grounded, ch.Body.VX)
		}
	})

	// 2. Combined path (slopes present) riding a moving kinematic RigidBody (both with gravity and VY=0 resting).
	t.Run("CombinedPathRidesKinematicRigid", func(t *testing.T) {
		rw := &physics.RigidWorld{}
		plat := physics.NewRigidBox(100, 120, 80, 16, 1) // top=112
		plat.Kinematic = true
		plat.VX = 60
		rw.AddBody(plat)

		w := &physics.World{RigidWorld: rw}
		ch := physics.NewCharacterBody(physics.NewBoxBody(94, 96, 12, 16))
		ch.Grounded = true
		ch.MoveOptions = physics.MoveOptions{
			CollideKinematicRigid: true,
			FloorSnapLength:       8,
			PlatformOnLeave:       physics.PlatformLeaveAddVelocity,
		}
		w.Add(ch.Body)
		// Presence of a distant slope forces the combined CharacterBody path.
		slopes := []physics.Slope{{A: core.Point{X: 400, Y: 200}, B: core.Point{X: 500, Y: 170}}}

		var res physics.MoveResult
		// Ride for 15 frames with gravity, then 15 frames with zero VY (resting).
		for step := range 30 {
			rw.Step(dt)
			ch.Body.VX = 0
			if step < 15 {
				ch.Body.VY += 600 * dtSec
			} else {
				ch.Body.VY = 0
			}
			ch.MoveWorldInto(w, slopes, nil, dt, &res)
			if !res.Grounded || !near(float32(res.PlatformVelocity.X), 60, 1e-2) {
				t.Fatalf("step %d combined-path kinematic ride: grounded=%v pv=%+v", step, res.Grounded, res.PlatformVelocity)
			}
		}
		if !near(ch.Body.Shape.Box.X+6, plat.X, 0.5) {
			t.Fatalf("combined-path kinematic carry drifted: charCenterX=%v platX=%v", ch.Body.Shape.Box.X+6, plat.X)
		}

		// Jump off kinematic platform on combined path -> inherits VX=60 once.
		rw.Step(dt)
		ch.Body.VX = 0
		ch.Body.VY = -220
		ch.MoveWorldInto(w, slopes, nil, dt, &res)
		if res.Grounded || !near(ch.Body.VX, 60, 1e-2) {
			t.Fatalf("combined-path kinematic takeoff: grounded=%v VX=%v, want 60", res.Grounded, ch.Body.VX)
		}
	})
}
