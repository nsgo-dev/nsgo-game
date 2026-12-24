package physics_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

func almostEqual32(a, b, tol float32) bool {
	return math.Abs(float64(a)-float64(b)) <= float64(tol)
}

func TestCompoundShapeFlatteningAndValidation(t *testing.T) {
	if !physics.CompoundShape().Empty() {
		t.Fatal("empty CompoundShape must report Empty() == true")
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	invalidOnly := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 0, H: 10})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 10, H: 10}), OffsetX: nan},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 10, H: 10}), Angle: inf},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 10, H: 10}), Mass: -1},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 10, H: 10}), Density: -2},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 10, H: 10}), HasFriction: true, Friction: -0.1},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{W: 10, H: 10}), HasRestitution: true, Restitution: nan},
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: nan, Y: 0, R: 5})},
	)
	if !invalidOnly.Empty() {
		t.Fatalf("CompoundShape with only invalid children should be empty, got %d children", len(invalidOnly.Compound.Children))
	}

	// Nested flattening with transform composition and inherited attributes.
	inner := physics.CompoundShape(
		physics.CompoundChild{
			Shape:   physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 4}),
			OffsetX: 10, OffsetY: 0,
		},
	)
	outer := physics.CompoundShape(
		physics.CompoundChild{
			Shape:          inner,
			OffsetX:        20,
			OffsetY:        30,
			Angle:          float32(math.Pi * 0.5), // 90 deg CW: (10, 0) -> (0, 10)
			Sensor:         true,
			Layer:          physics.LayerBit(3),
			Mask:           physics.LayerBit(4),
			HasFriction:    true,
			Friction:       0.15,
			HasRestitution: true,
			Restitution:    0.75,
			Density:        2.5,
		},
	)
	if outer.Kind != physics.ShapeCompound || outer.Compound == nil || len(outer.Compound.Children) != 1 {
		t.Fatalf("expected 1 flattened child, got %+v", outer)
	}
	ch := outer.Compound.Children[0]
	if ch.Shape.Kind != physics.ShapeCircle {
		t.Fatalf("expected flattened Circle child, got %v", ch.Shape.Kind)
	}
	if !almostEqual32(ch.OffsetX, 20, 1e-4) || !almostEqual32(ch.OffsetY, 40, 1e-4) {
		t.Fatalf("flattened offset = (%v, %v), want (20, 40)", ch.OffsetX, ch.OffsetY)
	}
	if !ch.Sensor || ch.Layer != physics.LayerBit(3) || ch.Mask != physics.LayerBit(4) ||
		!ch.HasFriction || ch.Friction != 0.15 || !ch.HasRestitution || ch.Restitution != 0.75 || ch.Density != 2.5 {
		t.Fatalf("inherited child metadata mismatch: %+v", ch)
	}

	// Cyclic compound must terminate safely at MaxCompoundDepth without hanging.
	cyclic := &physics.Compound{}
	cyclic.Children = []physics.CompoundChild{
		{Shape: physics.Shape{Kind: physics.ShapeCompound, Compound: cyclic}},
	}
	flatCyclic := physics.CompoundShape(physics.CompoundChild{
		Shape: physics.Shape{Kind: physics.ShapeCompound, Compound: cyclic},
	})
	if !flatCyclic.Empty() {
		t.Fatal("pure cyclic compound without leaf shapes must flatten to empty")
	}

	// Child count cap.
	many := make([]physics.CompoundChild, physics.MaxCompoundChildren+20)
	for i := range many {
		many[i] = physics.CompoundChild{
			Shape:   physics.CircleShape(physics.Circle{R: 2}),
			OffsetX: float32(i * 5),
		}
	}
	capped := physics.CompoundShape(many...)
	if len(capped.Compound.Children) != physics.MaxCompoundChildren {
		t.Fatalf("flattened child count = %d, want cap %d", len(capped.Compound.Children), physics.MaxCompoundChildren)
	}

	// Shape comparability with == must continue to work.
	same := outer
	if same != outer {
		t.Fatal("Shape value equality failed for identical ShapeCompound")
	}
}

func TestComputeCompoundMassPropertiesParallelAxis(t *testing.T) {
	// L-shape made of two boxes:
	// Box 0: [0, 20] x [0, 60]  -> area=1200, c=(10, 30), I_local = m0*(20^2 + 60^2)/12
	// Box 1: [20, 60] x [40, 60] -> area=800,  c=(40, 50), I_local = m1*(40^2 + 20^2)/12
	// Plus a huge Sensor child far away with explicit Mass: 5000 that MUST be ignored!
	b0 := physics.Box{X: 0, Y: 0, W: 20, H: 60}
	b1 := physics.Box{X: 20, Y: 40, W: 40, H: 20}
	sensor := physics.Box{X: 0, Y: 0, W: 200, H: 200}

	children := []physics.CompoundChild{
		{Shape: physics.BoxShape(b0)},
		{Shape: physics.BoxShape(b1)},
		{Shape: physics.BoxShape(sensor), OffsetX: 500, OffsetY: -300, Mass: 5000, Density: 100, Sensor: true},
	}

	const density = 0.01
	props := physics.ComputeCompoundMassProperties(children, density)

	m0 := float64(1200) * density
	m1 := float64(800) * density
	wantM := m0 + m1
	wantCX := (m0*10 + m1*40) / wantM
	wantCY := (m0*30 + m1*50) / wantM
	i0 := m0 * (20*20 + 60*60) / 12.0
	i1 := m1 * (40*40 + 20*20) / 12.0
	d0Sq := (10-wantCX)*(10-wantCX) + (30-wantCY)*(30-wantCY)
	d1Sq := (40-wantCX)*(40-wantCX) + (50-wantCY)*(50-wantCY)
	wantI := (i0 + m0*d0Sq) + (i1 + m1*d1Sq)

	if !almostEqual32(props.Mass, float32(wantM), 1e-4) {
		t.Fatalf("Mass = %v, want %v", props.Mass, wantM)
	}
	if !almostEqual32(props.Area, 2000, 1e-3) {
		t.Fatalf("Area = %v, want 2000 (sensor must be excluded)", props.Area)
	}
	if !almostEqual32(float32(props.CenterOfMass.X), float32(wantCX), 1e-4) ||
		!almostEqual32(float32(props.CenterOfMass.Y), float32(wantCY), 1e-4) {
		t.Fatalf("CenterOfMass = (%v, %v), want (%v, %v)", props.CenterOfMass.X, props.CenterOfMass.Y, wantCX, wantCY)
	}
	if !almostEqual32(props.Inertia, float32(wantI), 1e-2) {
		t.Fatalf("Inertia = %v, want %v", props.Inertia, wantI)
	}

	// Verify Shape.Centroid and Shape.MomentOfInertia match for uniform mass.
	comp := physics.CompoundShape(children...)
	cx, cy := comp.Centroid()
	if !almostEqual32(cx, float32(wantCX), 1e-4) || !almostEqual32(cy, float32(wantCY), 1e-4) {
		t.Fatalf("Shape.Centroid = (%v, %v), want (%v, %v)", cx, cy, wantCX, wantCY)
	}
	inertia := comp.MomentOfInertia(float32(wantM))
	if !almostEqual32(inertia, float32(wantI), 1e-2) {
		t.Fatalf("Shape.MomentOfInertia = %v, want %v", inertia, wantI)
	}

	// Explicit child masses override density and defaultDensity.
	expChildren := []physics.CompoundChild{
		{Shape: physics.CircleShape(physics.Circle{R: 5}), OffsetX: -10, Mass: 3},
		{Shape: physics.CircleShape(physics.Circle{R: 5}), OffsetX: 10, Mass: 1},
	}
	ep := physics.ComputeCompoundMassProperties(expChildren, 99)
	// comX = (3*(-10) + 1*(10)) / 4 = -5
	// I = (0.5*3*25 + 3*5^2) + (0.5*1*25 + 1*15^2) = (37.5 + 75) + (12.5 + 225) = 350
	if !almostEqual32(ep.Mass, 4, 1e-4) || !almostEqual32(float32(ep.CenterOfMass.X), -5, 1e-4) || !almostEqual32(ep.Inertia, 350, 1e-3) {
		t.Fatalf("explicit mass props = %+v, want Mass=4 CoM=(-5,0) Inertia=350", ep)
	}
}

func TestCompoundShapeGeometryAndDebugDraw(t *testing.T) {
	// U-shaped compound with open cavity in the middle:
	// Left wall: [0, 10] x [0, 40], Bottom: [0, 40] x [30, 40], Right wall: [30, 40] x [0, 40]
	u := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 40})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 30, W: 40, H: 10})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 30, Y: 0, W: 10, H: 40})},
	)

	b := u.Bounds()
	if b != (physics.Box{X: 0, Y: 0, W: 40, H: 40}) {
		t.Fatalf("Bounds = %+v, want {0 0 40 40}", b)
	}
	if !u.Contains(5, 15) || !u.Contains(20, 35) || !u.Contains(35, 15) {
		t.Fatal("Contains returned false for points inside U arms")
	}
	if u.Contains(20, 15) {
		t.Fatal("Contains returned true for point inside concave cavity")
	}

	// Small ball inside the cavity must NOT overlap the U shape!
	ballInCavity := physics.CircleShape(physics.Circle{X: 20, Y: 15, R: 6})
	if c := physics.TestShapes(ballInCavity, u); c.Hit {
		t.Fatalf("ball inside concave U cavity reported overlap: %+v", c)
	}
	// Small ball overlapping bottom arm MUST hit.
	ballOnBottom := physics.CircleShape(physics.Circle{X: 20, Y: 27, R: 6})
	if c := physics.TestShapes(ballOnBottom, u); !c.Hit || !(c.NormalY < 0) {
		t.Fatalf("ball on U bottom arm: got %+v, want hit with upward normal", c)
	}

	// Raycast downward through cavity hits the bottom arm at y=30, not the bounding-box top y=0!
	hit, ok := physics.RaycastShape(core.Point{X: 20, Y: -10}, core.Point{X: 20, Y: 50}, u)
	if !ok || !almostEqual32(float32(hit.Point.Y), 30, 1e-3) || !almostEqual32(hit.NormalY, -1, 1e-3) {
		t.Fatalf("RaycastShape through cavity = (%+v, %v), want y=30 ny=-1", hit, ok)
	}

	// ShapeCast downward through cavity stops at y=30!
	probe := physics.CircleShape(physics.Circle{X: 20, Y: 5, R: 4})
	sc, ok := physics.ShapeCastShape(probe, 0, 40, u)
	if !ok || !almostEqual32(float32(sc.Point.Y), 30, 1e-2) || !almostEqual32(sc.NormalY, -1, 1e-3) {
		t.Fatalf("ShapeCastShape through cavity = (%+v, %v), want y=30 ny=-1", sc, ok)
	}

	// DebugDraw renders all 3 children without mutating drawing state.
	var drawing core.Drawing
	physics.DrawShape(&drawing, u, physics.DefaultDebugStyle())
	strokes := 0
	for _, op := range drawing.Ops {
		if op.Kind == core.DrawStroke {
			strokes++
		}
	}
	if strokes != 3 {
		t.Fatalf("DrawShape emitted %d strokes for 3-child compound, want 3", strokes)
	}
}

func TestRigidBodyConcaveUAdmitsCavityAndLSettlesStably(t *testing.T) {
	const dt = time.Second / 60

	// 1. Dynamic U-shaped cup (via ConcavePolygonShape) settles on a static floor
	// and admits a smaller dynamic circle inside its concave cavity.
	uPts := []core.Point{
		{X: 0, Y: 0},
		{X: 14, Y: 0},
		{X: 14, Y: 36},
		{X: 46, Y: 36},
		{X: 46, Y: 0},
		{X: 60, Y: 0},
		{X: 60, Y: 50},
		{X: 0, Y: 50},
	}
	uShape, ok := physics.ConcavePolygonShape(uPts, 0)
	if !ok || uShape.Kind != physics.ShapeCompound {
		t.Fatalf("ConcavePolygonShape(U) = (%v, %v), want ShapeCompound", uShape.Kind, ok)
	}

	w := &physics.RigidWorld{GravityY: 600}
	floor := physics.NewStaticRigidBox(100, 220, 400, 20)
	cup := physics.NewRigidBody(uShape.Translated(70, 155), 8)
	ball := physics.NewRigidCircle(100, 120, 7, 1)
	w.AddBody(floor, cup, ball)

	for range 240 {
		w.Step(dt)
	}

	// Floor top is at y=210. Cup bottom should rest near y=210 (top rim near y=160,
	// inner floor near y=196). The ball (radius 7) must drop INTO the cavity so
	// its center sits below the rim (y > 175) and rests on the cup's inner floor (~189).
	cupBounds := cup.WorldShape().Bounds()
	if !(cupBounds.Bottom() <= 212) || !(cupBounds.Bottom() >= 208) {
		t.Fatalf("cup bottom = %v, want near floor top 210", cupBounds.Bottom())
	}
	rimY := cupBounds.Top()
	if !(ball.Y > rimY+15) {
		t.Fatalf("ball stayed on rim (ball.Y=%v, rimY=%v); concave cavity failed to admit ball", ball.Y, rimY)
	}
	if !(ball.Y < cupBounds.Bottom()) {
		t.Fatalf("ball fell through cup floor (ball.Y=%v, cupBottom=%v)", ball.Y, cupBounds.Bottom())
	}
	if !(math.Abs(float64(cup.VX)) <= 5) || !(math.Abs(float64(cup.VY)) <= 5) {
		t.Fatalf("cup did not settle stably: vel=(%v, %v)", cup.VX, cup.VY)
	}

	// 2. Dynamic L-shaped body balanced on an edge tilts realistically about its true CoM
	// and settles stably on a floor.
	lShape := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 16, H: 60})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 16, Y: 44, W: 44, H: 16})},
	)
	w2 := &physics.RigidWorld{GravityY: 600}
	floor2 := physics.NewStaticRigidBox(100, 220, 400, 20)
	lBody := physics.NewRigidBody(lShape.Translated(70, 130), 5)
	lBody.Angle = 0.25
	w2.AddBody(floor2, lBody)
	for range 240 {
		w2.Step(dt)
	}
	if !(math.Abs(float64(lBody.VX)) <= 3) || !(math.Abs(float64(lBody.VY)) <= 3) || !(math.Abs(float64(lBody.AngularVel)) <= 0.2) {
		t.Fatalf("L-body did not settle stably: vel=(%v,%v) av=%v", lBody.VX, lBody.VY, lBody.AngularVel)
	}
	lBounds := lBody.WorldShape().Bounds()
	if !(lBounds.Bottom() <= 212) || !(lBounds.Bottom() >= 207) {
		t.Fatalf("L-body bottom = %v, want near 210", lBounds.Bottom())
	}
}

func TestCompoundMixedSolidAndSensorFixtures(t *testing.T) {
	const dt = time.Second / 60

	// Dynamic compound body with a solid box [0,20]x[0,20] and an attached Sensor box
	// extending to the right [20,60]x[0,20] with a huge Mass that must NOT affect CoM/Inertia!
	solidBox := physics.Box{X: 0, Y: 0, W: 20, H: 20}
	sensorBox := physics.Box{X: 20, Y: 0, W: 40, H: 20}
	mixed := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(solidBox)},
		physics.CompoundChild{Shape: physics.BoxShape(sensorBox), Mass: 10000, Sensor: true},
	)

	carrier := physics.NewRigidBody(mixed.Translated(100, 100), 4)
	// Centroid must be (110, 110) (solid box center only!), NOT pulled right by sensor!
	if !almostEqual32(carrier.X, 110, 1e-4) || !almostEqual32(carrier.Y, 110, 1e-4) {
		t.Fatalf("carrier CoM = (%v, %v), want (110, 110)", carrier.X, carrier.Y)
	}
	wantI := float32(4.0 * (20*20 + 20*20) / 12.0)
	if !almostEqual32(carrier.Inertia, wantI, 1e-3) {
		t.Fatalf("carrier Inertia = %v, want %v (sensor must add zero inertia)", carrier.Inertia, wantI)
	}

	w := &physics.RigidWorld{GravityY: 0}
	floor := physics.NewStaticRigidBox(110, 130, 100, 20) // top at y=120
	// Visitor starts inside the sensor zone (x=140, y=110) and moves out to the right.
	visitor := physics.NewRigidCircle(140, 110, 6, 1)
	visitor.VX = 120
	// Give carrier slight downward velocity so its solid box contacts the floor.
	carrier.VY = 30
	w.AddBody(floor, carrier, visitor)

	var beginSensors, endSensors int
	var beginContacts int
	w.OnSensor = func(ev physics.SensorEvent) {
		if ev.Sensor == carrier && ev.Visitor == visitor {
			if ev.Kind == physics.ContactBegin {
				beginSensors++
			} else {
				endSensors++
			}
		}
	}
	w.OnContact = func(ev physics.ContactEvent) {
		if ev.Kind == physics.ContactBegin && ((ev.BodyA == floor && ev.BodyB == carrier) || (ev.BodyA == carrier && ev.BodyB == floor)) {
			beginContacts++
		}
	}

	for range 60 {
		w.Step(dt)
	}

	if beginContacts == 0 {
		t.Fatal("solid child of mixed compound body failed to generate floor contact")
	}
	if beginSensors != 1 || endSensors != 1 {
		t.Fatalf("sensor events = (begin:%d, end:%d), want (1, 1)", beginSensors, endSensors)
	}
	// Visitor should pass unimpeded through the sensor fixture (no collision impulse!).
	if !almostEqual32(visitor.VX, 120, 1e-2) {
		t.Fatalf("sensor child altered visitor velocity: VX=%v, want 120", visitor.VX)
	}

	// Static compound body with solid wall + sensor trigger also fires SensorEvents.
	w2 := &physics.RigidWorld{}
	gate := physics.NewStaticRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 40})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 10, Y: 0, W: 30, H: 40}), Sensor: true},
	))
	runner := physics.NewRigidCircle(25, 20, 5, 1)
	runner.VX = 60
	w2.AddBody(gate, runner)
	staticBegins := 0
	staticEnds := 0
	w2.OnSensor = func(ev physics.SensorEvent) {
		if ev.Sensor == gate && ev.Visitor == runner {
			if ev.Kind == physics.ContactBegin {
				staticBegins++
			} else {
				staticEnds++
			}
		}
	}
	for range 45 {
		w2.Step(dt)
	}
	if staticBegins != 1 || staticEnds != 1 {
		t.Fatalf("static compound sensor events = (begin:%d, end:%d), want (1, 1)", staticBegins, staticEnds)
	}
}

func TestCompoundPerFixtureMaterialAndLayerOverrides(t *testing.T) {
	const dt = time.Second / 60

	// 1. Per-fixture Friction override (including explicit 0 overriding high body friction).
	runSlide := func(childFriction float32) float32 {
		w := &physics.RigidWorld{GravityY: 600}
		floor := physics.NewStaticRigidBox(200, 120, 800, 20)
		floor.Friction = 1.0
		sled := physics.NewRigidBody(physics.CompoundShape(
			physics.CompoundChild{
				Shape:       physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20}),
				HasFriction: true,
				Friction:    childFriction,
			},
		), 2)
		sled.X, sled.Y = 50, 99.5
		sled.Friction = 1.0 // body default is high friction; child overrides it!
		sled.VX = 200
		w.AddBody(floor, sled)
		for range 60 {
			w.Step(dt)
		}
		return sled.X
	}
	iceX := runSlide(0)
	grippyX := runSlide(1.0)
	if !(iceX > grippyX+60) {
		t.Fatalf("zero-friction fixture override did not slide farther than high-friction fixture: iceX=%v grippyX=%v", iceX, grippyX)
	}

	// 2. Per-fixture Restitution override (explicit 0 vs high restitution).
	runBounce := func(bodyRest, childRest float32) float32 {
		w := &physics.RigidWorld{GravityY: 600}
		floor := physics.NewStaticRigidBox(100, 200, 400, 20)
		floor.Restitution = 0
		ball := physics.NewRigidBody(physics.CompoundShape(
			physics.CompoundChild{
				Shape:          physics.CircleShape(physics.Circle{R: 10}),
				HasRestitution: true,
				Restitution:    childRest,
			},
		), 1)
		ball.X, ball.Y = 100, 120
		ball.Restitution = bodyRest
		w.AddBody(floor, ball)
		minYAfterBounce := float32(1000)
		bounced := false
		for range 90 {
			prevVY := ball.VY
			w.Step(dt)
			if prevVY > 20 && ball.VY < -20 {
				bounced = true
			}
			if bounced && ball.Y < minYAfterBounce {
				minYAfterBounce = ball.Y
			}
		}
		if !bounced {
			return ball.Y
		}
		return minYAfterBounce
	}
	deadPeakY := runBounce(0.95, 0)   // body=0.95 overridden to 0 -> stays near floor (y~180)
	bouncyPeakY := runBounce(0, 0.95) // body=0 overridden to 0.95 -> bounces back up (y<150)
	if !(deadPeakY >= 170) {
		t.Fatalf("zero-restitution child override still bounced to y=%v", deadPeakY)
	}
	if !(bouncyPeakY <= 155) {
		t.Fatalf("high-restitution child override failed to bounce high: peakY=%v", bouncyPeakY)
	}

	// 3. Per-fixture Layer/Mask override:
	// Body default is LayerBit(0)/Mask=LayerBit(0).
	// Child 0 (top, inherits LayerBit(0)) passes through LayerBit(2) bar.
	// Child 1 (bottom, overrides LayerBit(2)/Mask=LayerBit(2)) collides with LayerBit(2) bar!
	w := &physics.RigidWorld{GravityY: 0}
	comp := physics.CompoundShape(
		physics.CompoundChild{
			Shape:   physics.BoxShape(physics.Box{X: -10, Y: -20, W: 20, H: 16}),
			OffsetX: 0, OffsetY: 0,
		},
		physics.CompoundChild{
			Shape:   physics.BoxShape(physics.Box{X: -10, Y: 4, W: 20, H: 16}),
			OffsetX: 0, OffsetY: 0,
			Layer: physics.LayerBit(2),
			Mask:  physics.LayerBit(2),
		},
	)
	mover := physics.NewRigidBody(comp, 2)
	mover.X, mover.Y = 50, 100
	mover.Layer = physics.LayerBit(0)
	mover.Mask = physics.LayerBit(0)
	mover.VX = 120

	// Wall A on LayerBit(2) blocks ONLY child 1 (at y=112); Wall B on LayerBit(2) placed at y=88 should NOT block child 0.
	wallTop := physics.NewStaticRigidBox(100, 88, 10, 16)
	wallTop.Layer = physics.LayerBit(2)
	wallTop.Mask = physics.LayerBit(2)
	w.AddBody(mover, wallTop)
	for range 60 {
		w.Step(dt)
	}
	if !(mover.X >= 130) {
		t.Fatalf("child 0 (LayerBit(0)) was wrongly blocked by LayerBit(2) top wall: mover.X=%v", mover.X)
	}

	// Now place a LayerBit(2) wall in child 1's path (y=112): child 1 MUST be blocked!
	mover2 := physics.NewRigidBody(comp, 2)
	mover2.X, mover2.Y = 50, 100
	mover2.Layer = physics.LayerBit(0)
	mover2.Mask = physics.LayerBit(0)
	mover2.VX = 120
	wallBot := physics.NewStaticRigidBox(100, 112, 10, 16)
	wallBot.Layer = physics.LayerBit(2)
	wallBot.Mask = physics.LayerBit(2)
	w2 := &physics.RigidWorld{}
	w2.AddBody(mover2, wallBot)
	for range 60 {
		w2.Step(dt)
	}
	if !(mover2.X <= 95) {
		t.Fatalf("child 1 (LayerBit(2) override) passed through LayerBit(2) wall: mover2.X=%v", mover2.X)
	}
}

func TestCompoundWarmStartAndSleep(t *testing.T) {
	const dt = time.Second / 60

	// Two-legged table (child 0 left foot, child 1 right foot) resting on one static floor:
	// both feet contact the same static floor body and must keep distinct warm-start cache entries.
	table := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: -30, Y: 0, W: 12, H: 20})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 18, Y: 0, W: 12, H: 20})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: -35, Y: -10, W: 70, H: 10})},
	)
	w := &physics.RigidWorld{GravityY: 600}
	floor := physics.NewStaticRigidBox(100, 200, 400, 20)
	body := physics.NewRigidBody(table.Translated(100, 150), 4)
	w.AddBody(floor, body)

	for range 180 {
		w.Step(dt)
	}
	snap := w.Save()
	// Expect distinct cached contact entries for child 0 and child 1 against floor!
	seenChildren := map[int]bool{}
	for _, c := range snap.Contacts {
		if (c.BodyAIndex == 1 && c.BodyBIndex == 0) || (c.BodyAIndex == 0 && c.BodyBIndex == 1) {
			if c.BodyAIndex == 1 {
				seenChildren[c.ChildA] = true
			} else {
				seenChildren[c.ChildB] = true
			}
		}
	}
	if !seenChildren[0] || !seenChildren[1] {
		t.Fatalf("expected distinct warm-start cache entries for child 0 and child 1, got %v (contacts=%+v)", seenChildren, snap.Contacts)
	}
	if !body.Sleeping() {
		t.Fatal("settled compound table should fall asleep")
	}
}

func TestCompoundCCDAndTiles(t *testing.T) {
	const dt = time.Second / 60

	// Fast compound Bullet with leading sensor nose and trailing solid core fired at thin wall.
	w := &physics.RigidWorld{}
	wall := physics.NewStaticRigidBox(120, 100, 4, 100)
	bulletShape := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 30, Y: 0, R: 6}), Sensor: true},
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 6})},
	)
	bullet := physics.NewRigidBody(bulletShape.Translated(20, 100), 1)
	bullet.Bullet = true
	bullet.VX = 9000 // moves 150 px in one step, well past x=120!
	w.AddBody(wall, bullet)

	w.Step(dt)
	// Solid core (centered at bullet.X, radius 6) must stop on the left side of the wall (x=118),
	// NOT tunnel through AND NOT stop prematurely at x=88 because of the leading sensor!
	if !(bullet.X <= 118) || !(bullet.X >= 100) {
		t.Fatalf("compound bullet stopped at X=%v, want near wall face ~112 (sensor must not block CCD, solid must not tunnel)", bullet.X)
	}

	// Dynamic compound body landing on a TileGrid.
	grid := physics.NewGrid(20, 10, 16, 16)
	grid.FillRect(0, 8, 20, 2, physics.TileSolid) // top at y=128
	tw := &physics.RigidWorld{GravityY: 600, Tiles: grid}
	lShape := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 16, H: 32})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 16, Y: 16, W: 24, H: 16})},
	)
	lBody := physics.NewRigidBody(lShape.Translated(100, 60), 3)
	tw.AddBody(lBody)
	for range 120 {
		tw.Step(dt)
	}
	b := lBody.WorldShape().Bounds()
	if !(b.Bottom() <= 130) || !(b.Bottom() >= 126) {
		t.Fatalf("compound on TileGrid bottom = %v, want near 128", b.Bottom())
	}
}

func TestCompoundRigidWorldQueries(t *testing.T) {
	w := &physics.RigidWorld{}
	comp := physics.CompoundShape(
		// Left solid arm on LayerBit(0)
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 40}), Layer: physics.LayerBit(0)},
		// Right solid arm on LayerBit(1)
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 30, Y: 0, W: 10, H: 40}), Layer: physics.LayerBit(1)},
		// Middle sensor zone on LayerBit(2)
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 10, Y: 10, W: 20, H: 20}), Sensor: true, Layer: physics.LayerBit(2)},
	)
	body := physics.NewStaticRigidBody(comp)
	w.AddBody(body)

	// QueryPoint: solid left arm matches QueryBodies+LayerBit(0), not LayerBit(1).
	if got := w.QueryPoint(5, 20, physics.QueryBodies, physics.LayerBit(0)); len(got) != 1 || got[0] != body {
		t.Fatalf("QueryPoint left arm = %v, want [body]", got)
	}
	if got := w.QueryPoint(5, 20, physics.QueryBodies, physics.LayerBit(1)); len(got) != 0 {
		t.Fatalf("QueryPoint left arm wrong layer = %v, want empty", got)
	}
	// Middle sensor zone: excluded from QueryBodies, included in QuerySensors!
	if got := w.QueryPoint(20, 20, physics.QueryBodies, 0); len(got) != 0 {
		t.Fatalf("QueryPoint sensor zone with QueryBodies = %v, want empty", got)
	}
	if got := w.QueryPoint(20, 20, physics.QuerySensors, physics.LayerBit(2)); len(got) != 1 || got[0] != body {
		t.Fatalf("QueryPoint sensor zone with QuerySensors = %v, want [body]", got)
	}

	// Raycast through cavity (x=20) with QueryBodies misses sensor and hits nothing.
	if _, ok := w.RaycastFirst(core.Point{X: 20, Y: -10}, core.Point{X: 20, Y: 50}, physics.QueryBodies, 0); ok {
		t.Fatal("RaycastFirst with QueryBodies wrongly hit sensor child in cavity")
	}
	// Raycast through cavity with QuerySensors hits sensor top at y=10!
	if h, ok := w.RaycastFirst(core.Point{X: 20, Y: -10}, core.Point{X: 20, Y: 50}, physics.QuerySensors, 0); !ok || !almostEqual32(float32(h.Point.Y), 10, 1e-3) {
		t.Fatalf("RaycastFirst with QuerySensors = (%+v, %v), want y=10", h, ok)
	}

	// QueryOverlap and ShapeCast against solid right arm on LayerBit(1).
	probe := physics.CircleShape(physics.Circle{X: 35, Y: 20, R: 3})
	if hits := w.QueryOverlap(probe, physics.QueryBodies, physics.LayerBit(1)); len(hits) != 1 || hits[0].RigidBody != body {
		t.Fatalf("QueryOverlap right arm = %+v, want [body]", hits)
	}
	sweep := physics.CircleShape(physics.Circle{X: 55, Y: 20, R: 4})
	if h, ok := w.ShapeCast(sweep, -40, 0, physics.LayerBit(1)); !ok || h.RigidBody != body || !almostEqual32(float32(h.Point.X), 40, 1e-2) {
		t.Fatalf("ShapeCast right arm = (%+v, %v), want hit at x=40", h, ok)
	}
}

func buildCompoundDeterminismWorld(workers int) *physics.RigidWorld {
	w := &physics.RigidWorld{GravityY: 500, Workers: workers}

	// Create 4 independent islands so parallel island solver exercises multiple workers.
	for isl := range 4 {
		ox := float32(isl * 200)
		floor := physics.NewStaticRigidBox(ox+60, 200, 140, 20)
		floor.ID = isl*10 + 1

		uPts := []core.Point{
			{X: 0, Y: 0}, {X: 12, Y: 0}, {X: 12, Y: 28}, {X: 38, Y: 28},
			{X: 38, Y: 0}, {X: 50, Y: 0}, {X: 50, Y: 40}, {X: 0, Y: 40},
		}
		uShape, _ := physics.ConcavePolygonShape(uPts, 0)
		cup := physics.NewRigidBody(uShape.Translated(ox+35, 120), 6)
		cup.ID = isl*10 + 2
		cup.Angle = float32(isl) * 0.05

		// Mixed solid + sensor dynamic body dropping into the cup!
		dropper := physics.NewRigidBody(physics.CompoundShape(
			physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{R: 6}), HasRestitution: true, Restitution: 0.3},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: -12, Y: -12, W: 24, H: 24}), Sensor: true},
		).Translated(ox+60, 90), 1.5)
		dropper.ID = isl*10 + 3

		w.AddBody(floor, cup, dropper)
	}
	return w
}

func TestCompoundSnapshotRestoreAndParallelDeterminism(t *testing.T) {
	const dt = time.Second / 60

	wSeq := buildCompoundDeterminismWorld(1)
	wPar := buildCompoundDeterminismWorld(4)

	for range 60 {
		wSeq.Step(dt)
		wPar.Step(dt)
	}
	if wSeq.Checksum() != wPar.Checksum() {
		t.Fatalf("step 60 checksum mismatch: Workers=1 %#016x != Workers=4 %#016x", wSeq.Checksum(), wPar.Checksum())
	}

	// Snapshot + JSON round-trip at step 60.
	snap := wSeq.Save()
	if snap.Version != physics.SnapshotVersion {
		t.Fatalf("SnapshotVersion = %d, want %d", snap.Version, physics.SnapshotVersion)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded physics.RigidWorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// Step original and parallel worlds from 60 to 120.
	for range 60 {
		wSeq.Step(dt)
		wPar.Step(dt)
	}
	wantHash := wSeq.Checksum()
	if wPar.Checksum() != wantHash {
		t.Fatalf("step 120 checksum mismatch: Workers=1 %#016x != Workers=4 %#016x", wantHash, wPar.Checksum())
	}

	// Restore into wSeq and re-step 60..120 -> must match bit-identically!
	if err := wSeq.Restore(decoded); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for range 60 {
		wSeq.Step(dt)
	}
	if got := wSeq.Checksum(); got != wantHash {
		t.Fatalf("post-restore checksum = %#016x, want %#016x", got, wantHash)
	}

	// Pre-mutation validation: invalid compound snapshots must fail WITHOUT mutating live world!
	beforeInvalid := wSeq.Checksum()
	badCases := []struct {
		name   string
		mutate func(*physics.RigidWorldSnapshot)
	}{
		{
			name: "nan child offset",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].OffsetX = float32(math.NaN())
			},
		},
		{
			name: "negative child mass",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].Mass = -5
			},
		},
		{
			name: "negative child friction",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].HasFriction = true
				s.Bodies[1].Shape.Compound.Children[0].Friction = -0.5
			},
		},
		{
			name: "unknown shape kind",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].Shape.Kind = physics.ShapeKind(99)
			},
		},
		{
			name: "negative contact childA",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Contacts = append(s.Contacts, physics.RigidContactSnapshot{
					BodyAIndex: 0, BodyBIndex: 1, ChildA: -1,
				})
			},
		},
		{
			name: "exceeds max children",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children = make([]physics.CompoundChild, physics.MaxCompoundChildren+1)
				for i := range s.Bodies[1].Shape.Compound.Children {
					s.Bodies[1].Shape.Compound.Children[i] = physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{R: 2})}
				}
			},
		},
	}
	for _, tc := range badCases {
		var bad physics.RigidWorldSnapshot
		if err := json.Unmarshal(raw, &bad); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		tc.mutate(&bad)
		if err := wSeq.Restore(bad); err == nil {
			t.Fatalf("%s: expected Restore error, got nil", tc.name)
		}
		if wSeq.Checksum() != beforeInvalid {
			t.Fatalf("%s: failed Restore mutated live RigidWorld!", tc.name)
		}
	}
}

func TestCompoundKinematicWorldQueriesAndMoveAndSlide(t *testing.T) {
	const dt = time.Second / 60

	// Static concave U-shaped obstacle in World.
	uObstacle := &physics.Body{
		ID: 1,
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 100, Y: 50, W: 10, H: 60})},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 100, Y: 100, W: 60, H: 10})},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 150, Y: 50, W: 10, H: 60})},
		),
	}
	// Moving L-shaped kinematic body.
	mover := &physics.Body{
		ID: 2,
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 120, Y: 10, W: 12, H: 12})},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 126, Y: 22, W: 12, H: 8})},
		),
		VY: 600,
	}

	w := &physics.World{}
	w.Add(uObstacle, mover)

	// Queries on World with compound shapes.
	if pts := w.QueryPoint(105, 70); len(pts) != 1 || pts[0] != uObstacle {
		t.Fatalf("World.QueryPoint left wall = %v, want [uObstacle]", pts)
	}
	if pts := w.QueryPoint(130, 70); len(pts) != 0 {
		t.Fatalf("World.QueryPoint inside cavity = %v, want empty", pts)
	}
	if hit, ok := w.RaycastFirst(core.Point{X: 130, Y: 40}, core.Point{X: 130, Y: 120}, physics.QueryBodies); !ok || hit.Body != uObstacle || !almostEqual32(float32(hit.Point.Y), 100, 1e-2) {
		t.Fatalf("World.RaycastFirst through cavity = (%+v, %v), want hit at y=100", hit, ok)
	}

	// MoveAndSlide drops the compound mover INTO the U cavity and stops cleanly on the bottom bar at y=100!
	for range 30 {
		mover.VY = 600
		w.MoveAndSlide(mover, dt)
	}
	mb := mover.Shape.Bounds()
	if !mover.Grounded || !almostEqual32(mb.Bottom(), 100, 0.5) {
		t.Fatalf("compound mover after MoveAndSlide: Grounded=%v bottom=%v, want Grounded=true bottom~100", mover.Grounded, mb.Bottom())
	}

	// World Save/Restore/Checksum round-trip with compound shapes.
	snap := w.Save()
	wantHash := w.Checksum()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("World json.Marshal: %v", err)
	}
	var decoded physics.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("World json.Unmarshal: %v", err)
	}
	w2 := &physics.World{}
	if err := w2.Restore(decoded); err != nil {
		t.Fatalf("World.Restore: %v", err)
	}
	if w2.Checksum() != wantHash {
		t.Fatalf("World restored checksum = %#016x, want %#016x", w2.Checksum(), wantHash)
	}
	// Invalid World snapshot rejected without mutating w2.
	decoded.Bodies[0].Shape.Compound.Children[0].OffsetY = float32(math.NaN())
	if err := w2.Restore(decoded); err == nil {
		t.Fatal("expected World.Restore error for NaN compound child offset")
	}
	if w2.Checksum() != wantHash {
		t.Fatal("failed World.Restore mutated live World")
	}
}

func TestCompoundMassPropertiesExtended(t *testing.T) {
	// 1. Rotated box child (90 degrees): offset (10, 0), box 20x4 rotated 90 deg ->
	// inertia about its own center is invariant: m*(20^2 + 4^2)/12.
	rotChild := physics.CompoundChild{
		Shape:   physics.BoxShape(physics.Box{X: -10, Y: -2, W: 20, H: 4}),
		OffsetX: 10,
		OffsetY: 5,
		Angle:   float32(math.Pi * 0.5),
		Mass:    6,
	}
	rotProps := physics.ComputeCompoundMassProperties([]physics.CompoundChild{rotChild}, 0)
	wantRotI := float32(6.0 * (20.0*20.0 + 4.0*4.0) / 12.0)
	if !almostEqual32(rotProps.Mass, 6, 1e-4) ||
		!almostEqual32(float32(rotProps.CenterOfMass.X), 10, 1e-3) ||
		!almostEqual32(float32(rotProps.CenterOfMass.Y), 5, 1e-3) ||
		!almostEqual32(rotProps.Inertia, wantRotI, 1e-2) {
		t.Fatalf("rotated box props = %+v, want mass=6 com=(10,5) I=%v", rotProps, wantRotI)
	}

	// Two rotated capsules at +/- 20 on X: verify parallel-axis inertia matches capsule MomentOfInertia + m*d^2.
	capShape := physics.CapsuleShape(physics.Capsule{X1: -8, Y1: 0, X2: 8, Y2: 0, R: 4})
	capProps := physics.ComputeCompoundMassProperties([]physics.CompoundChild{
		{Shape: capShape, OffsetX: -20, Angle: float32(math.Pi * 0.25), Mass: 3},
		{Shape: capShape, OffsetX: 20, Angle: float32(-math.Pi * 0.25), Mass: 3},
	}, 0)
	wantCapI := 2 * (capShape.MomentOfInertia(3) + 3*20*20)
	if !almostEqual32(capProps.Mass, 6, 1e-4) || !almostEqual32(capProps.Inertia, wantCapI, 1e-1) {
		t.Fatalf("rotated capsules props = %+v, want mass=6 I=%v", capProps, wantCapI)
	}

	// 2. Rounded polygon (Radius > 0) child matches PolygonShape.MomentOfInertia + parallel-axis shift.
	tri, ok := physics.NewPolygon([]core.Point{{X: -10, Y: -6}, {X: 10, Y: -6}, {X: 0, Y: 12}}, 3)
	if !ok {
		t.Fatal("NewPolygon failed")
	}
	triShape := physics.PolygonShape(tri)
	tcx, tcy := triShape.Centroid()
	polyProps := physics.ComputeCompoundMassProperties([]physics.CompoundChild{
		{Shape: triShape, OffsetX: -tcx - 15, OffsetY: -tcy, Mass: 4},
		{Shape: triShape, OffsetX: -tcx + 15, OffsetY: -tcy, Mass: 4},
	}, 0)
	wantPolyI := 2 * (triShape.MomentOfInertia(4) + 4*15*15)
	if !almostEqual32(polyProps.Inertia, wantPolyI, 1e-1) {
		t.Fatalf("rounded polygon props I = %v, want %v", polyProps.Inertia, wantPolyI)
	}

	// 3. ShapeSegment rod inertia (m * L^2 / 12) + parallel-axis shift, and ShapeChain rod sum.
	seg := physics.SegmentShape(physics.Segment{X1: -12, Y1: 0, X2: 12, Y2: 0}) // L = 24
	segProps := physics.ComputeCompoundMassProperties([]physics.CompoundChild{
		{Shape: seg, OffsetY: 5, Mass: 12},
	}, 0)
	wantSegI := float32(12.0 * (24.0 * 24.0) / 12.0) // 576
	if !almostEqual32(segProps.Mass, 12, 1e-4) || !almostEqual32(segProps.Inertia, wantSegI, 1e-2) {
		t.Fatalf("segment rod props = %+v, want mass=12 I=%v", segProps, wantSegI)
	}
	// Two equal collinear segments in a Chain of total length 24 -> same rod inertia 576.
	chain := physics.ChainShape([]core.Point{{X: -12, Y: 0}, {X: 0, Y: 0}, {X: 12, Y: 0}}, false)
	chainProps := physics.ComputeCompoundMassProperties([]physics.CompoundChild{
		{Shape: chain, Mass: 12},
	}, 0)
	if !almostEqual32(chainProps.Inertia, wantSegI, 1e-1) {
		t.Fatalf("chain rod props = %+v, want I=%v", chainProps, wantSegI)
	}

	// 4. Nested ShapeCompound with explicit Mass distributes proportionally by solid area.
	sub := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10})},  // area 100, center (5, 5)
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 10, Y: 0, W: 30, H: 10})}, // area 300, center (25, 5)
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 200, H: 200}), Sensor: true},
	)
	rawNested := []physics.CompoundChild{{Shape: sub, Mass: 20}}
	flatShape := physics.CompoundShape(rawNested...)
	rawProps := physics.ComputeCompoundMassProperties(rawNested, 0)
	flatProps := physics.ComputeCompoundMassProperties(flatShape.Compound.Children, 0)
	// Weighted CoM X = (5*5 + 15*25)/20 = 400/20 = 20.
	if !almostEqual32(rawProps.Mass, 20, 1e-3) || !almostEqual32(flatProps.Mass, 20, 1e-3) {
		t.Fatalf("nested explicit Mass: raw=%v flat=%v, want 20", rawProps.Mass, flatProps.Mass)
	}
	if !almostEqual32(float32(flatProps.CenterOfMass.X), 20, 1e-3) || !almostEqual32(rawProps.Inertia, flatProps.Inertia, 1e-2) {
		t.Fatalf("nested explicit Mass mismatch: raw=%+v flat=%+v", rawProps, flatProps)
	}

	// 5. All-Sensor compound: zero solid mass properties, NewRigidBody stays valid/finite and fires SensorEvent.
	allSensor := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20}), Sensor: true},
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 30, Y: 10, R: 8}), Sensor: true},
	)
	sp := physics.ComputeCompoundMassProperties(allSensor.Compound.Children, 1)
	if sp.Mass != 0 || sp.Inertia != 0 || sp.Area != 0 {
		t.Fatalf("all-sensor mass props = %+v, want zero", sp)
	}
	sb := physics.NewRigidBody(allSensor, 5)
	if sb.Inertia != 0 || sb.InvInertia != 0 || math.IsNaN(float64(sb.X)) || math.IsNaN(float64(sb.Y)) {
		t.Fatalf("NewRigidBody(allSensor, 5): X=%v Y=%v I=%v InvI=%v", sb.X, sb.Y, sb.Inertia, sb.InvInertia)
	}
	solid := physics.NewStaticRigidBox(10, 10, 16, 16)
	rw := &physics.RigidWorld{}
	rw.AddBody(sb, solid)
	rw.Step(time.Second / 60)
	if len(rw.SensorEvents()) == 0 || rw.SensorEvents()[0].Kind != physics.ContactBegin {
		t.Fatalf("all-sensor compound SensorEvents = %+v, want ContactBegin", rw.SensorEvents())
	}
}

func TestCompoundPartialWeightConsistency(t *testing.T) {
	// Child 0 has explicit Mass=10 (area 100 -> density 0.1) at x=-20;
	// Child 1 has unspecified Mass/Density (area 200 -> filled at average explicit density 0.1 -> mass 20) at x=+25.
	comp := physics.CompoundShape(
		physics.CompoundChild{
			Shape:   physics.BoxShape(physics.Box{X: -5, Y: -5, W: 10, H: 10}),
			OffsetX: -20,
			Mass:    10,
		},
		physics.CompoundChild{
			Shape:   physics.BoxShape(physics.Box{X: -10, Y: -5, W: 20, H: 10}),
			OffsetX: 25,
		},
	)
	wantCX, wantCY := comp.Centroid()
	wantMass := float32(30) // 10 + 0.1*200
	wantI := comp.MomentOfInertia(wantMass)

	// Struct literal with Mass=0, Inertia=0 triggers ensureLocal + prepareMass on Step.
	rb := &physics.RigidBody{Shape: comp}
	rw := &physics.RigidWorld{}
	rw.AddBody(rb)
	rw.Step(time.Second / 60)

	if !almostEqual32(rb.Mass, wantMass, 1e-3) {
		t.Fatalf("partial-weight RigidBody Mass = %v, want %v", rb.Mass, wantMass)
	}
	if !almostEqual32(rb.X, wantCX, 1e-3) || !almostEqual32(rb.Y, wantCY, 1e-3) {
		t.Fatalf("partial-weight RigidBody CoM = (%v, %v), want (%v, %v)", rb.X, rb.Y, wantCX, wantCY)
	}
	if !almostEqual32(rb.Inertia, wantI, 1e-2) {
		t.Fatalf("partial-weight RigidBody Inertia = %v, want %v", rb.Inertia, wantI)
	}
}

func TestCompoundShapeReassignmentBeforeStep(t *testing.T) {
	c1 := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20})},
	)
	c2 := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 200, Y: 200, W: 20, H: 20})},
	)
	rb := physics.NewStaticRigidBody(c1)
	rw := &physics.RigidWorld{}
	rw.AddBody(rb)
	rw.Step(time.Second / 60) // synchronizes rb.local and rb.synced

	// Reassign Shape without calling Step; queries MUST immediately see c2, not stale c1.
	rb.Shape = c2
	if hits := rw.QueryPoint(10, 10, physics.QueryAll, 0); len(hits) != 0 {
		t.Fatalf("QueryPoint at old c1 location returned %d hits, want 0", len(hits))
	}
	if hits := rw.QueryPoint(210, 210, physics.QueryAll, 0); len(hits) != 1 || hits[0] != rb {
		t.Fatalf("QueryPoint at new c2 location = %v, want [rb]", hits)
	}
	if _, ok := rw.RaycastFirst(core.Point{X: -10, Y: 10}, core.Point{X: 30, Y: 10}, physics.QueryAll, 0); ok {
		t.Fatal("RaycastFirst hit stale c1 geometry after Shape reassignment")
	}
	if hit, ok := rw.RaycastFirst(core.Point{X: 180, Y: 210}, core.Point{X: 230, Y: 210}, physics.QueryAll, 0); !ok || hit.RigidBody != rb {
		t.Fatalf("RaycastFirst at new c2 = (%+v, %v), want hit on rb", hit, ok)
	}
	if hit, ok := rw.ShapeCast(physics.CircleShape(physics.Circle{X: 170, Y: 210, R: 5}), 60, 0, 0); !ok || hit.RigidBody != rb {
		t.Fatalf("ShapeCast at new c2 = (%+v, %v), want hit on rb", hit, ok)
	}
}

func TestCompoundCCDPerChildSupportAndOneWayTile(t *testing.T) {
	const dt = time.Second / 60

	// (a) Upper child slides on a horizontal ledge while lower child flies at a thin vertical wall.
	// Per-child supports ensure upper child's ledge contact does not hide the wall from the lower child.
	rw := &physics.RigidWorld{GravityY: 0}
	ledge := physics.NewStaticRigidBox(100, 105, 400, 10) // top at y=100
	wall := physics.NewStaticRigidBox(120, 130, 8, 40)    // x in [116, 124], y in [110, 150]
	lShape := physics.CompoundShape(
		// Upper child resting right on the ledge (y in [80, 100])
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 80, W: 30, H: 20})},
		// Lower child hanging down at y in [112, 132], directly aimed at wall
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 112, W: 12, H: 20})},
	)
	mover := physics.NewRigidBody(lShape, 2)
	mover.Friction = 0
	mover.VX = 4800 // 80 px per step -> would jump straight through 8px wall without CCD!
	mover.Bullet = true
	rw.AddBody(ledge, wall, mover)

	// Step once to establish resting ledge contact on upper child (while far from wall), then launch.
	mover.VX = 0
	rw.Step(dt)
	mover.VX = 4800
	for range 3 {
		rw.Step(dt)
	}
	lowerBounds := mover.WorldShape().Compound.Children[1].LocalShape().Bounds()
	if !(lowerBounds.Right() <= 116.5) {
		t.Fatalf("compound lower child tunneled through vertical wall at x=116: lowerBounds=%+v", lowerBounds)
	}

	// (b) Compound straddling a TileOneWay row: lower child starts below the one-way top,
	// upper child starts above it -> upper child must catch on the one-way platform.
	grid := physics.NewGrid(20, 20, 16, 16)
	grid.FillRect(0, 6, 20, 1, physics.TileOneWay) // top at y = 96
	rw2 := &physics.RigidWorld{GravityY: 0, Tiles: grid}
	straddle := physics.CompoundShape(
		// Upper child strictly above y=96: y in [60, 80]
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 80, Y: 60, W: 20, H: 20})},
		// Lower child already below y=96: y in [104, 124]
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 110, Y: 104, W: 20, H: 20})},
	)
	b2 := physics.NewRigidBody(straddle, 2)
	b2.VY = 3600 // 60 px/step -> would skip past y=96 without per-child startBottom CCD
	b2.Bullet = true
	rw2.AddBody(b2)
	rw2.Step(dt)

	upperBounds := b2.WorldShape().Compound.Children[0].LocalShape().Bounds()
	if !(upperBounds.Bottom() <= 100) {
		t.Fatalf("upper compound child tunneled past TileOneWay at y=96: upperBounds=%+v", upperBounds)
	}
}

func TestCompoundSleepingMixedSensorWokenByKinematic(t *testing.T) {
	const dt = time.Second / 60
	rw := &physics.RigidWorld{GravityY: 500}
	floor := physics.NewStaticRigidBox(100, 150, 400, 20) // top at y=140
	mixed := physics.NewRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 90, Y: 120, W: 20, H: 20})},
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 100, Y: 110, R: 12}), Sensor: true},
	), 2)
	pusher := physics.NewRigidBox(40, 130, 16, 16, 1)
	pusher.Kinematic = true
	rw.AddBody(floor, mixed, pusher)

	for range 120 {
		rw.Step(dt)
	}
	if !mixed.Sleeping() {
		t.Fatal("expected mixed solid+sensor compound to fall asleep on floor")
	}

	// Move kinematic pusher into mixed's solid box in one step; wakePostStep must wake it immediately!
	pusher.SetTargetPose(84, 130, 0)
	rw.Step(dt)
	if mixed.Sleeping() {
		t.Fatal("sleeping mixed solid+sensor compound was not woken by kinematic contact in one step")
	}
}

func TestCompoundSnapshotValidationAndBackwardCompat(t *testing.T) {
	const dt = time.Second / 60

	// 1. Backward-compatible restore of snapshots tagged with versions 1..6 into version 7.
	base := &physics.RigidWorld{GravityY: 400}
	base.AddBody(
		physics.NewStaticRigidBox(100, 140, 300, 20),
		physics.NewRigidBox(100, 80, 20, 20, 1),
	)
	for range 10 {
		base.Step(dt)
	}
	for v := 1; v <= 6; v++ {
		snap := base.Save()
		snap.Version = v
		if v == 1 {
			snap.Touching = nil
			snap.Sensing = nil
		}
		target := &physics.RigidWorld{}
		if err := target.Restore(snap); err != nil {
			t.Fatalf("Restore version %d snapshot failed: %v", v, err)
		}
	}

	// 2. Atomic rejection of nested ShapeCompound, out-of-range ChildA/ChildB, and NaN inside empty children.
	rw := &physics.RigidWorld{GravityY: 400}
	floor := physics.NewStaticRigidBox(100, 160, 300, 20)
	comp := physics.NewRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 90, Y: 120, W: 20, H: 20})},
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 110, Y: 130, R: 8})},
	), 2)
	rw.AddBody(floor, comp)
	for range 10 {
		rw.Step(dt)
	}
	good := rw.Save()
	raw, err := json.Marshal(good)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	beforeHash := rw.Checksum()

	badCases := []struct {
		name   string
		mutate func(*physics.RigidWorldSnapshot)
	}{
		{
			name: "nested ShapeCompound",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].Shape = physics.Shape{
					Kind:     physics.ShapeCompound,
					Compound: &physics.Compound{Children: []physics.CompoundChild{{Shape: physics.CircleShape(physics.Circle{R: 5})}}},
				}
			},
		},
		{
			name: "ChildA out of range for compound",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Contacts = []physics.RigidContactSnapshot{{BodyAIndex: 1, BodyBIndex: 0, ChildA: 2, ChildB: 0}}
			},
		},
		{
			name: "ChildA nonzero for non-compound",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Contacts = []physics.RigidContactSnapshot{{BodyAIndex: 0, BodyBIndex: 1, ChildA: 1, ChildB: 0}}
			},
		},
		{
			name: "ChildB nonzero for tile contact",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Contacts = []physics.RigidContactSnapshot{{BodyAIndex: 1, BodyBIndex: -1, Tile: true, ChildA: 0, ChildB: 1}}
			},
		},
		{
			name: "NaN in empty Box child",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].Shape = physics.BoxShape(physics.Box{X: float32(math.NaN()), W: 0, H: 0})
			},
		},
		{
			name: "NaN in empty Circle child",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].Shape = physics.CircleShape(physics.Circle{Y: float32(math.NaN()), R: 0})
			},
		},
		{
			name: "NaN in empty 1-point Chain child",
			mutate: func(s *physics.RigidWorldSnapshot) {
				s.Bodies[1].Shape.Compound.Children[0].Shape = physics.Shape{
					Kind:  physics.ShapeChain,
					Chain: &physics.Chain{Points: []core.Point{{X: core.Points(math.NaN()), Y: 0}}},
				}
			},
		},
	}

	for _, tc := range badCases {
		var bad physics.RigidWorldSnapshot
		if err := json.Unmarshal(raw, &bad); err != nil {
			t.Fatalf("%s: Unmarshal: %v", tc.name, err)
		}
		tc.mutate(&bad)
		if err := rw.Restore(bad); err == nil {
			t.Fatalf("%s: expected Restore error, got nil", tc.name)
		}
		if rw.Checksum() != beforeHash {
			t.Fatalf("%s: failed Restore mutated RigidWorld", tc.name)
		}
	}
}

func TestCompoundPerChildLayersAndSensorsAcrossSlideAreaTriggerXPBD(t *testing.T) {
	const (
		layer1 physics.LayerMask = 1 << 0
		layer2 physics.LayerMask = 1 << 1
		dt                       = time.Second / 60
	)

	// 1. World.MoveAndSlide: compound mover & compound target honor per-child Layer/Mask and skip Sensor children.
	w := &physics.World{}
	// Target obstacle has: a Sensor box at x=[40, 60] (must be ignored), a Layer 1 box at x=[60, 80], and a Layer 2 box at x=[90, 110].
	target := &physics.Body{
		Layer: layer1,
		Mask:  layer1,
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 40, Y: 0, W: 20, H: 40}), Sensor: true},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 60, Y: 0, W: 20, H: 40}), Layer: layer1, Mask: layer1},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 90, Y: 0, W: 20, H: 40}), Layer: layer2, Mask: layer2},
		),
	}
	// Mover's body layer is layer1, but its only solid child overrides Layer/Mask to layer2!
	mover := &physics.Body{
		Layer: layer1,
		Mask:  layer1,
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 10, W: 20, H: 20}), Layer: layer2, Mask: layer2},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 15, Y: 10, W: 20, H: 20}), Sensor: true, Layer: layer1, Mask: layer1},
		),
		VX: 600,
	}
	w.Add(target, mover)
	for range 20 {
		mover.VX = 600
		w.MoveAndSlide(mover, dt)
	}
	// Solid child started at x=[0,20]; it must pass through Sensor (x=40) and Layer 1 (x=60) and stop cleanly at Layer 2 (x=90).
	solidRight := mover.Shape.Compound.Children[0].LocalShape().Bounds().Right()
	if !almostEqual32(solidRight, 90, 0.5) {
		t.Fatalf("MoveAndSlide compound per-child layer/sensor: solidRight=%v, want ~90", solidRight)
	}

	// 2. World.UpdateTriggers: Sensor child ignored; solid child with Layer 2 triggers Mask 2 trigger even though body Layer is Layer 1.
	wTrig := &physics.World{}
	bodyWithChildLayers := &physics.Body{
		Layer: layer1,
		Mask:  layer1,
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20}), Sensor: true, Layer: layer1, Mask: layer1},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 50, Y: 0, W: 20, H: 20}), Layer: layer2, Mask: layer2},
		),
	}
	var hitSensorTrig, hitLayer2Trig bool
	trSensor := &physics.Trigger{
		Shape:   physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20}),
		Layer:   layer1,
		Mask:    layer1,
		OnEnter: func(*physics.Body) { hitSensorTrig = true },
	}
	trLayer2 := &physics.Trigger{
		Shape:   physics.BoxShape(physics.Box{X: 50, Y: 0, W: 20, H: 20}),
		Layer:   layer2,
		Mask:    layer2,
		OnEnter: func(*physics.Body) { hitLayer2Trig = true },
	}
	wTrig.Add(bodyWithChildLayers)
	wTrig.AddTrigger(trSensor)
	wTrig.AddTrigger(trLayer2)
	wTrig.StepTriggers()
	if hitSensorTrig {
		t.Fatal("World.StepTriggers fired on compound Sensor child")
	}
	if !hitLayer2Trig {
		t.Fatal("World.StepTriggers missed compound solid child with Layer 2 override")
	}

	// 3. RigidWorld Area: skips Sensor child and honors solid child's Layer 2 override.
	rw := &physics.RigidWorld{GravityY: 100}
	rbArea := physics.NewRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20}), Sensor: true, Layer: layer1, Mask: layer1},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 50, Y: 0, W: 20, H: 20}), Layer: layer2, Mask: layer2},
	), 2)
	rbArea.Layer = layer1
	rbArea.Mask = layer1
	rw.AddBody(rbArea)
	// Area on layer1 overlapping only the sensor child must NOT invert gravity.
	rw.AddTrigger(&physics.Trigger{
		Shape: physics.BoxShape(physics.Box{X: -10, Y: -10, W: 40, H: 40}),
		Layer: layer1,
		Mask:  layer1,
		Area:  physics.AreaSettings{GravityMode: physics.AreaOverrideReplace, GravityY: -900},
	})
	rw.Step(dt)
	if !(rbArea.VY > 0) {
		t.Fatalf("Area fired on compound Sensor child: VY=%v, want > 0", rbArea.VY)
	}
	// Area on layer2 overlapping the Layer 2 solid child MUST replace gravity with upward -900.
	rw.AddTrigger(&physics.Trigger{
		Shape: physics.BoxShape(physics.Box{X: 40, Y: -10, W: 40, H: 60}),
		Layer: layer2,
		Mask:  layer2,
		Area:  physics.AreaSettings{GravityMode: physics.AreaOverrideReplace, GravityY: -900},
	})
	rw.Step(dt)
	if !(rbArea.VY < 0) {
		t.Fatalf("Area missed compound solid child Layer 2 override: VY=%v, want < 0", rbArea.VY)
	}

	// 4. SoftWorld (XPBD): particle skips Sensor child, ignores non-matching Layer 1 child,
	// collides with Layer 2 child and honors its per-child Restitution override.
	rwSoft := &physics.RigidWorld{}
	plat := physics.NewStaticRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 30, W: 100, H: 10}), Sensor: true, Layer: layer2, Mask: layer2},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 50, W: 100, H: 10}), Layer: layer1, Mask: layer1},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 80, W: 100, H: 10}), Layer: layer2, Mask: layer2, HasRestitution: true, Restitution: 0.85},
	))
	plat.Layer = layer1
	plat.Mask = layer1
	plat.Restitution = 0
	rwSoft.AddBody(plat)

	sw := physics.NewSoftWorld()
	sw.RigidWorld = rwSoft
	sw.GravityY = 400
	pi := sw.AddParticle(physics.Particle{
		X:           50,
		Y:           10,
		InvMass:     1,
		Radius:      4,
		Layer:       layer2,
		Mask:        layer2,
		Restitution: 0,
	})

	bounced := false
	passedMid := false
	for range 60 {
		sw.Step(dt)
		py := sw.Particles[pi].Y
		if py > 62 {
			passedMid = true
		}
		if passedMid && sw.Particles[pi].VY < -40 {
			bounced = true
			break
		}
		if !(py <= 86) {
			t.Fatalf("XPBD particle tunneled through Layer 2 solid child at y=80: y=%v", py)
		}
	}
	if !passedMid {
		t.Fatalf("XPBD particle was blocked by Sensor or non-matching Layer 1 child: y=%v", sw.Particles[pi].Y)
	}
	if !bounced {
		t.Fatalf("XPBD particle did not bounce with per-child Restitution=0.85: y=%v vy=%v", sw.Particles[pi].Y, sw.Particles[pi].VY)
	}
}
