package physics_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

func assertRigidWorldsBitIdentical(t *testing.T, label string, got, want *physics.RigidWorld) {
	t.Helper()
	if got.Checksum() != want.Checksum() {
		t.Fatalf("%s: checksum %#x != %#x", label, got.Checksum(), want.Checksum())
	}
	if len(got.Bodies) != len(want.Bodies) {
		t.Fatalf("%s: body count %d != %d", label, len(got.Bodies), len(want.Bodies))
	}
	for i := range want.Bodies {
		gb, wb := got.Bodies[i], want.Bodies[i]
		if (gb == nil) != (wb == nil) {
			t.Fatalf("%s: body %d nil mismatch", label, i)
		}
		if gb == nil {
			continue
		}
		if math.Float32bits(gb.X) != math.Float32bits(wb.X) ||
			math.Float32bits(gb.Y) != math.Float32bits(wb.Y) ||
			math.Float32bits(gb.Angle) != math.Float32bits(wb.Angle) ||
			math.Float32bits(gb.VX) != math.Float32bits(wb.VX) ||
			math.Float32bits(gb.VY) != math.Float32bits(wb.VY) ||
			math.Float32bits(gb.AngularVel) != math.Float32bits(wb.AngularVel) ||
			gb.Sleeping() != wb.Sleeping() {
			t.Fatalf("%s: body %d differs:\ngot  pos=(%g,%g) ang=%g vel=(%g,%g) av=%g sleep=%v\nwant pos=(%g,%g) ang=%g vel=(%g,%g) av=%g sleep=%v",
				label, i,
				gb.X, gb.Y, gb.Angle, gb.VX, gb.VY, gb.AngularVel, gb.Sleeping(),
				wb.X, wb.Y, wb.Angle, wb.VX, wb.VY, wb.AngularVel, wb.Sleeping(),
			)
		}
	}
	if len(got.ContactEvents()) != len(want.ContactEvents()) {
		t.Fatalf("%s: contact events %d != %d", label, len(got.ContactEvents()), len(want.ContactEvents()))
	}
	if len(got.SensorEvents()) != len(want.SensorEvents()) {
		t.Fatalf("%s: sensor events %d != %d", label, len(got.SensorEvents()), len(want.SensorEvents()))
	}
	if len(got.JointBreakEvents()) != len(want.JointBreakEvents()) {
		t.Fatalf("%s: joint break events %d != %d", label, len(got.JointBreakEvents()), len(want.JointBreakEvents()))
	}
	gb, err := json.Marshal(got.Save())
	if err != nil {
		t.Fatal(err)
	}
	wb, err := json.Marshal(want.Save())
	if err != nil {
		t.Fatal(err)
	}
	if string(gb) != string(wb) {
		t.Fatalf("%s: serialized snapshot differs", label)
	}
}

func buildMixedIslands2D(workers int) (*physics.RigidWorld, []*physics.RigidBody) {
	w := &physics.RigidWorld{GravityY: 600, Workers: workers}
	w.AddBody(
		physics.NewStaticRigidBox(1200, 610, 2600, 20),
		physics.NewStaticRigidBody(physics.ChainShape([]core.Point{{X: 0, Y: 580}, {X: 200, Y: 600}, {X: 400, Y: 600}}, false)),
	)

	// Island group 1: 8 independent stacks of boxes, circles, polygons, and capsules.
	for col := range 8 {
		cx := float32(100 + col*90)
		for row := range 5 {
			y := float32(590 - row*22)
			var b *physics.RigidBody
			switch (col + row) % 4 {
			case 0:
				b = physics.NewRigidBox(cx, y, 20, 20, 1)
			case 1:
				b = physics.NewRigidCircle(cx, y, 10, 1)
			case 2:
				b = physics.NewRigidBody(physics.PolygonShape(physics.NewBoxPolygon(cx, y, 18, 18, 0.05)), 1)
			default:
				b = physics.NewRigidBody(physics.CapsuleShape(physics.Capsule{X1: cx - 6, Y1: y, X2: cx + 6, Y2: y, R: 5}), 1)
			}
			w.AddBody(b)
		}
	}

	// Island group 2: two pinched high-mass-ratio (100:1) sandwiches.
	for i := range 2 {
		x := float32(900 + i*100)
		w.AddBody(
			physics.NewRigidBox(x, 590, 20, 20, 1),
			physics.NewRigidBox(x, 570, 20, 20, 100),
		)
	}

	// Island group 3: four articulated joint islands (revolute chain, soft distance, prismatic, breakable rope).
	for i := range 4 {
		anchorX := float32(1200 + i*140)
		pivot := physics.NewStaticRigidBox(anchorX, 200, 10, 10)
		w.AddBody(pivot)
		prev := pivot
		for link := range 4 {
			b := physics.NewRigidBox(anchorX+float32(link+1)*24, 200, 20, 10, 1)
			w.AddBody(b)
			mid := core.Point{X: core.Points(anchorX + float32(link)*24 + 12), Y: 200}
			switch i {
			case 0:
				rj := physics.NewRevoluteJoint(prev, b, mid)
				if link == 0 {
					rj.EnableMotor = true
					rj.MotorSpeed = 1.5
					rj.MaxMotorTorque = 500
				}
				w.AddJoint(rj)
			case 1:
				dj := physics.NewDistanceJoint(prev, b, core.Point{}, core.Point{}, 24)
				dj.Softness = physics.JointSoftness{Hertz: 6, DampingRatio: 0.7}
				w.AddJoint(dj)
			case 2:
				if link == 0 {
					pj := physics.NewPrismaticJoint(prev, b, mid, core.Point{X: 1, Y: 0})
					pj.EnableLimit = true
					pj.LowerTranslation = -10
					pj.UpperTranslation = 40
					w.AddJoint(pj)
				} else {
					w.AddJoint(physics.NewWeldJoint(prev, b, mid))
				}
			default:
				rj := physics.NewRopeJoint(prev, b, core.Point{}, core.Point{}, 26)
				if link == 0 {
					rj.BreakForce = 2500
				}
				w.AddJoint(rj)
			}
			prev = b
		}
	}

	// Area trigger + sensor + free falling bodies + bullet.
	tr := &physics.Trigger{
		Shape: physics.BoxShape(physics.Box{X: 50, Y: 400, W: 300, H: 220}),
		Area: physics.AreaSettings{
			GravityMode: physics.AreaOverrideCombine,
			GravityY:    -200,
		},
	}
	w.Triggers = append(w.Triggers, tr)
	sensor := physics.NewStaticRigidBox(300, 560, 160, 80)
	sensor.Sensor = true
	w.AddBody(sensor)

	// Free bodies with zero contacts/joints.
	for i := range 6 {
		w.AddBody(physics.NewRigidBox(float32(1900+i*40), 100, 12, 12, 1))
	}

	// Bullet projectile aimed at column 0.
	bullet := physics.NewRigidCircle(20, 575, 4, 0.5)
	bullet.Bullet = true
	bullet.VX = 1400
	w.AddBody(bullet)

	// Two kinematic platforms carrying separate islands.
	var kins []*physics.RigidBody
	for i := range 2 {
		kx := float32(2150 + i*160)
		plat := physics.NewRigidBox(kx, 520, 80, 14, 1)
		plat.Kinematic = true
		if i == 0 {
			plat.VX = 40
		}
		crate1 := physics.NewRigidBox(kx, 502, 20, 20, 1)
		crate2 := physics.NewRigidBox(kx, 482, 20, 20, 1)
		w.AddBody(plat, crate1, crate2)
		kins = append(kins, plat)
	}
	return w, kins
}

func TestRigidWorldWorkersBitIdentical(t *testing.T) {
	t.Run("2000_box_pile", func(t *testing.T) {
		run := func(workers int) *physics.RigidWorld {
			w := boxPile2000Scene()
			w.Workers = workers
			for range 20 {
				w.Step(step)
			}
			return w
		}
		ref := run(1)
		for _, workers := range []int{-1, 0, 2, 4, 8, 1 << 20} {
			got := run(workers)
			assertRigidWorldsBitIdentical(t, "2000_box_pile", got, ref)
		}
	})

	t.Run("mixed_shapes_joints_areas_sensors_kinematic_ccd", func(t *testing.T) {
		run := func(workers int) *physics.RigidWorld {
			w, kins := buildMixedIslands2D(workers)
			for i := range 90 {
				kins[1].SetTargetPose(2310+float32(i)*0.75, 520-float32(i%10)*0.4, 0)
				w.Step(step)
			}
			return w
		}
		ref := run(1)
		for _, workers := range []int{2, 4, 8} {
			got := run(workers)
			assertRigidWorldsBitIdentical(t, "mixed_2d", got, ref)
		}
	})

	t.Run("sleeping_and_waking_islands", func(t *testing.T) {
		run := func(workers int) *physics.RigidWorld {
			w := &physics.RigidWorld{GravityY: 600, Workers: workers}
			w.AddBody(physics.NewStaticRigidBox(500, 410, 1200, 20))
			for col := range 6 {
				x := float32(100 + col*120)
				for row := range 4 {
					w.AddBody(physics.NewRigidBox(x, float32(390-row*20), 20, 20, 1))
				}
			}
			// Let all 6 islands fall asleep.
			for range 120 {
				w.Step(step)
			}
			// Drop a dynamic box onto island 2 only; islands 0,1,3,4,5 must stay asleep.
			striker := physics.NewRigidBox(340, 260, 20, 20, 2)
			striker.VY = 200
			w.AddBody(striker)
			for range 60 {
				w.Step(step)
			}
			return w
		}
		ref := run(1)
		for _, workers := range []int{2, 8} {
			got := run(workers)
			assertRigidWorldsBitIdentical(t, "sleeping_waking_2d", got, ref)
		}
	})
}

func TestRigidWorldSteadyStateZeroAllocs(t *testing.T) {
	t.Run("packed_pile", func(t *testing.T) {
		w := boxPile2000Scene()
		for range 30 {
			w.Step(step)
		}
		allocs := testing.AllocsPerRun(5, func() {
			w.Step(step)
		})
		if !(allocs <= 0) {
			t.Fatalf("packed 2000-box pile allocated %.1f allocs/step, want 0", allocs)
		}
	})

	t.Run("sleeping_world", func(t *testing.T) {
		w := &physics.RigidWorld{GravityY: 600}
		w.AddBody(physics.NewStaticRigidBox(500, 410, 1200, 20))
		for col := range 20 {
			x := float32(50 + col*40)
			for row := range 5 {
				w.AddBody(physics.NewRigidBox(x, float32(390-row*20), 20, 20, 1))
			}
		}
		for range 120 {
			w.Step(step)
		}
		for i := 1; i < len(w.Bodies); i++ {
			if !w.Bodies[i].Sleeping() {
				t.Fatalf("body %d did not fall asleep", i)
			}
		}
		allocs := testing.AllocsPerRun(10, func() {
			w.Step(step)
		})
		if !(allocs <= 0) {
			t.Fatalf("sleeping world allocated %.1f allocs/step, want 0", allocs)
		}
	})

	t.Run("static_world", func(t *testing.T) {
		w := &physics.RigidWorld{}
		for i := range 2000 {
			w.AddBody(physics.NewStaticRigidBox(float32(i%50)*40, float32(i/50)*40, 10, 10))
		}
		for range 5 {
			w.Step(step)
		}
		allocs := testing.AllocsPerRun(10, func() {
			w.Step(step)
		})
		if !(allocs <= 0) {
			t.Fatalf("static world allocated %.1f allocs/step, want 0", allocs)
		}
	})
}

func TestRigidBroadphaseExternalMutations(t *testing.T) {
	// Exercise direct mutations to w.Bodies, poses, shapes, Static/Kinematic/Sensor
	// flags, removals, and re-insertions between steps to verify persistent trees
	// and fatPairs always stay exact.
	w := &physics.RigidWorld{GravityY: 600}
	floor := physics.NewStaticRigidBox(200, 310, 600, 20)
	a := physics.NewRigidBox(100, 290, 20, 20, 1)
	b := physics.NewRigidBox(140, 290, 20, 20, 1)
	c := physics.NewRigidBox(180, 290, 20, 20, 1)
	w.AddBody(floor, a, b, c)
	for range 120 {
		w.Step(time.Second / 60)
	}
	if !a.Sleeping() || !b.Sleeping() || !c.Sleeping() {
		t.Fatal("expected boxes to sleep before mutations")
	}

	// Teleport a directly onto b, resize c's box, remove b, add a sensor, flip Static.
	a.X = 140
	c.Shape = physics.BoxShape(physics.Box{X: c.X - 25, Y: c.Y - 25, W: 50, H: 50})
	c.Wake()
	w.Step(time.Second / 60)
	if b.Sleeping() {
		t.Fatal("b stayed asleep after a was teleported into overlap with it")
	}

	w.RemoveBody(b)
	s := physics.NewStaticRigidBox(100, 290, 60, 60)
	s.Sensor = true
	w.Bodies = append(w.Bodies, s)
	w.Step(time.Second / 60)
	foundSensor := false
	for _, ev := range w.SensorEvents() {
		if ev.Kind == physics.ContactBegin && ev.Sensor == s && ev.Visitor == a {
			foundSensor = true
		}
	}
	if !foundSensor {
		t.Fatalf("sensor added via direct w.Bodies append missed overlap; events=%+v", w.SensorEvents())
	}

	// Flip floor Static off -> on and verify it does not crash or lose contacts.
	floor.Static = false
	floor.Mass = 100
	w.Step(time.Second / 60)
	floor.Static = true
	w.Step(time.Second / 60)

	// Shrink a static body, prune pairs via another moving body, then regrow it
	// back to its original size and verify contacts and Shape.Box.X/Y stay exact.
	w2 := &physics.RigidWorld{GravityY: 0, DisableSleep: true}
	wall := physics.NewStaticRigidBox(100, 100, 100, 20)
	probe := physics.NewRigidBox(145, 100, 10, 10, 1)
	mover := physics.NewRigidBox(500, 100, 10, 10, 1)
	mover.VX = 600
	w2.AddBody(wall, probe, mover)
	w2.Step(step)
	if len(w2.ContactEvents()) == 0 {
		t.Fatal("expected initial contact between wall and probe")
	}

	// Shrink wall so it no longer overlaps probe; mover triggers incremental fatPairs prune.
	wall.Shape.Box.W = 20
	w2.Step(step)
	if wall.Shape.Box.X != wall.X-10 {
		t.Fatalf("static box Shape.Box.X not synced after resize: got %g, want %g", wall.Shape.Box.X, wall.X-10)
	}
	w2.Step(step)

	// Regrow wall back to original width (100) and verify contact resumes.
	wall.Shape.Box.W = 100
	probe.X = 145
	probe.VX = 0
	w2.Step(step)
	if wall.Shape.Box.X != wall.X-50 {
		t.Fatalf("static box Shape.Box.X not synced after regrow: got %g, want %g", wall.Shape.Box.X, wall.X-50)
	}
	regrewContact := false
	for _, ev := range w2.ContactEvents() {
		if ev.Kind == physics.ContactBegin && ((ev.BodyA == wall && ev.BodyB == probe) || (ev.BodyA == probe && ev.BodyB == wall)) {
			regrewContact = true
		}
	}
	if !regrewContact {
		t.Fatalf("expected contact after static wall regrew; events=%+v", w2.ContactEvents())
	}
}

func TestRigidWorldWorkersSharedKinematicJointsRaceFree(t *testing.T) {
	run := func(workers int) *physics.RigidWorld {
		w := &physics.RigidWorld{GravityY: 600, Workers: workers}
		kin := physics.NewRigidBox(300, 200, 400, 20, 1)
		kin.Kinematic = true
		kin.VX = 25
		w.AddBody(kin)

		// Attach independent islands via Revolute, Prismatic, and Wheel joints to the same kinematic body.
		for i := range 3 {
			x := float32(160 + i*140)
			b := physics.NewRigidBox(x, 240, 20, 20, 1)
			w.AddBody(b)
			anchor := core.Point{X: core.Points(x), Y: 210}
			switch i {
			case 0:
				rj := physics.NewRevoluteJoint(kin, b, anchor)
				rj.EnableMotor = true
				rj.MotorSpeed = 2
				rj.MaxMotorTorque = 400
				w.AddJoint(rj)
			case 1:
				pj := physics.NewPrismaticJoint(kin, b, anchor, core.Point{X: 0, Y: 1})
				pj.EnableMotor = true
				pj.MotorSpeed = 30
				pj.MaxMotorForce = 400
				pj.EnableLimit = true
				pj.LowerTranslation = -10
				pj.UpperTranslation = 40
				w.AddJoint(pj)
			default:
				wj := physics.NewWheelJoint(kin, b, anchor, core.Point{X: 0, Y: 1})
				wj.FrequencyHz = 4
				wj.DampingRatio = 0.7
				wj.EnableMotor = true
				wj.MotorSpeed = 3
				wj.MaxMotorTorque = 400
				w.AddJoint(wj)
			}
		}
		for range 40 {
			w.Step(step)
		}
		return w
	}
	ref := run(1)
	got := run(8)
	assertRigidWorldsBitIdentical(t, "shared_kinematic_joints", got, ref)
}
