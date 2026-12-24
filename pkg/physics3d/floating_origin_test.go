package physics3d

import (
	"math"
	"testing"
	"time"
)

func vec3Near(a, b Vec3, tol float32) bool {
	return abs32(a.X-b.X) <= tol && abs32(a.Y-b.Y) <= tol && abs32(a.Z-b.Z) <= tol
}

type simpleVoxelGrid struct {
	size   float32
	blocks map[[3]int]bool
}

func (g *simpleVoxelGrid) VoxelSize() float32 { return g.size }
func (g *simpleVoxelGrid) IsSolid(x, y, z int) bool {
	return g.blocks[[3]int{x, y, z}]
}

func TestWorldShiftOriginGuards(t *testing.T) {
	var nilWorld *World
	nilWorld.ShiftOrigin(Vec3{X: 10, Y: 20, Z: 30})

	w := NewWorld()
	b := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.5}), Vec3{X: 1, Y: 2, Z: 3}, 1))
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	for _, d := range []Vec3{
		{},
		{X: nan, Y: 0, Z: 0},
		{X: 0, Y: inf, Z: 0},
		{X: 0, Y: 0, Z: ninf},
	} {
		w.ShiftOrigin(d)
		if b.Pos != (Vec3{X: 1, Y: 2, Z: 3}) {
			t.Fatalf("delta %v unexpectedly mutated body pos to %v", d, b.Pos)
		}
	}
}

func TestWorldShiftOriginPreservesSleepingStackAndContacts(t *testing.T) {
	w := NewWorld()
	w.Gravity = Vec3{Y: -9.81}

	const baseX float32 = 100_000
	const baseZ float32 = -100_000

	// Static floor + kinematic platform + resting stack of 4 dynamic boxes.
	floor := w.AddBody(NewStaticBody(BoxShape(Box{HalfExtents: Vec3{X: 20, Y: 0.5, Z: 20}}), Vec3{X: baseX, Y: -0.5, Z: baseZ}))
	kin := w.AddBody(Body{
		Shape:     BoxShape(Box{HalfExtents: Vec3{X: 1, Y: 0.5, Z: 1}}),
		Pos:       Vec3{X: baseX + 6, Y: 0.5, Z: baseZ},
		Rot:       QuatIdentity(),
		Kinematic: true,
		Mass:      5,
	})

	stack := make([]*Body, 4)
	for i := range stack {
		stack[i] = w.AddBody(NewDynamicBody(
			BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			Vec3{X: baseX, Y: 0.5 + float32(i)*1.0, Z: baseZ},
			1,
		))
	}

	dt := time.Second / 60
	// Step until all dynamic boxes settle and fall asleep.
	for step := range 240 {
		w.Step(dt)
		allAsleep := true
		for _, b := range stack {
			if !b.Sleeping {
				allAsleep = false
				break
			}
		}
		if allAsleep && step >= 60 {
			break
		}
	}
	for i, b := range stack {
		if !b.Sleeping {
			t.Fatalf("box %d did not fall asleep before ShiftOrigin (vel=%v, angVel=%v)", i, b.Vel, b.AngVel)
		}
	}

	prePos := make([]Vec3, len(stack))
	for i, b := range stack {
		prePos[i] = b.Pos
	}
	preFloor := floor.Pos
	preKin := kin.Pos

	// Capture OnContact ContactStay events on a step after ShiftOrigin to verify
	// cached contact points shifted too (including via trySkipSleepingStep).
	var stayEvents []ContactEvent
	w.OnContact = func(ev ContactEvent) {
		if ev.Kind == ContactStay {
			stayEvents = append(stayEvents, ev)
		}
	}

	delta := Vec3{X: -baseX, Y: 0, Z: -baseZ} // (-100_000, 0, +100_000)
	w.ShiftOrigin(delta)

	// Verify immediate positions and sleeping state.
	if !vec3Near(floor.Pos, preFloor.Add(delta), 1e-4) {
		t.Fatalf("floor pos = %v, want %v", floor.Pos, preFloor.Add(delta))
	}
	if !vec3Near(kin.Pos, preKin.Add(delta), 1e-4) {
		t.Fatalf("kinematic pos = %v, want %v", kin.Pos, preKin.Add(delta))
	}
	for i, b := range stack {
		if !b.Sleeping {
			t.Fatalf("box %d woke immediately on ShiftOrigin", i)
		}
		want := prePos[i].Add(delta)
		if !vec3Near(b.Pos, want, 1e-4) {
			t.Fatalf("box %d pos = %v, want %v", i, b.Pos, want)
		}
	}

	// Step 30 more frames: every box must stay asleep with zero chatter, and
	// ContactStay points must lie near the rebased origin (around X=0, Z=0).
	for step := range 30 {
		stayEvents = stayEvents[:0]
		w.Step(dt)
		for i, b := range stack {
			if !b.Sleeping {
				t.Fatalf("box %d woke on step %d after ShiftOrigin (pos=%v vel=%v)", i, step, b.Pos, b.Vel)
			}
			want := prePos[i].Add(delta)
			if !vec3Near(b.Pos, want, 1e-4) {
				t.Fatalf("box %d drifted on step %d: pos=%v, want=%v", i, step, b.Pos, want)
			}
		}
		if len(stayEvents) == 0 {
			t.Fatalf("expected ContactStay events on step %d", step)
		}
		for _, ev := range stayEvents {
			if !(abs32(ev.Point.X) <= 2) || !(abs32(ev.Point.Z) <= 2) {
				t.Fatalf("ContactStay point not rebased: got %v, expected near (0, y, 0)", ev.Point)
			}
		}
	}

	// Broadphase raycast must hit at rebased coordinates and miss old coordinates.
	hit, ok := w.RaycastFirst(Vec3{X: 0, Y: 10, Z: 0}, Vec3{X: 0, Y: -5, Z: 0})
	if !ok || hit.Body != stack[len(stack)-1] {
		t.Fatalf("rebased raycast hit = (%v, %v), want top box %v", hit.Body, ok, stack[len(stack)-1])
	}
	if _, oldOK := w.RaycastFirst(Vec3{X: baseX, Y: 10, Z: baseZ}, Vec3{X: baseX, Y: -5, Z: baseZ}); oldOK {
		t.Fatalf("raycast at old pre-rebase coordinates unexpectedly hit")
	}

	// Dropping an awake dynamic sphere onto the rebased stack wakes and collides cleanly.
	ball := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.4}), Vec3{X: 0, Y: 6, Z: 0}, 2))
	ball.Vel = Vec3{Y: -8}
	for range 45 {
		w.Step(dt)
	}
	if !stack[len(stack)-1].Sleeping && !(ball.Pos.Y >= 0) {
		t.Fatalf("dropped ball tunnelled through rebased stack: pos=%v", ball.Pos)
	}
	if stack[len(stack)-1].Sleeping {
		t.Fatalf("expected impact from dropped ball to wake the rebased stack")
	}
}

func TestWorldShiftOriginJoints(t *testing.T) {
	w := NewWorld()
	w.Gravity = Vec3{Y: -9.81}

	const ox float32 = 50_000
	const oz float32 = -50_000
	delta := Vec3{X: -ox, Y: 0, Z: -oz}

	// 1. World-anchored DistanceJoint (BodyA == nil).
	distBody := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: ox, Y: 3, Z: oz}, 1))
	dj := NewDistanceJoint(nil, distBody, Vec3{X: ox, Y: 5, Z: oz}, Vec3{}, 2, 2)
	w.AddJoint(dj)

	// 2. World-anchored BallJoint (BodyA == nil).
	ballBody := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: ox + 5, Y: 3, Z: oz}, 1))
	bj := NewBallJoint(nil, ballBody, Vec3{X: ox + 5, Y: 4, Z: oz}, Vec3{Y: 1})
	w.AddJoint(bj)

	// 3. World-anchored HingeJoint (BodyA == nil).
	hingeBody := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), Vec3{X: ox + 10, Y: 3, Z: oz}, 1))
	hj := NewHingeJoint(nil, hingeBody, Vec3{X: ox + 10, Y: 4, Z: oz}, Vec3{Y: 1}, Vec3{Z: 1})
	w.AddJoint(hj)

	// 4. World-anchored SliderJoint (BodyA == nil).
	sliderBody := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), Vec3{X: ox + 15, Y: 3, Z: oz}, 1))
	sj := NewSliderJoint(nil, sliderBody, Vec3{X: ox + 15, Y: 3, Z: oz}, Vec3{}, Vec3{X: 1})
	w.AddJoint(sj)

	// 5. World-anchored FixedJoint (BodyA == nil).
	fixedBody := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), Vec3{X: ox + 20, Y: 3, Z: oz}, 1))
	fj := NewFixedJoint(nil, fixedBody, Vec3{X: ox + 20, Y: 3, Z: oz}, Vec3{})
	w.AddJoint(fj)

	// 6. World-anchored SwingTwistJoint & SixDOFJoint.
	stBody := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: ox + 25, Y: 3, Z: oz}, 1))
	stj := NewSwingTwistJoint(nil, stBody, Vec3{X: ox + 25, Y: 4, Z: oz}, Vec3{Y: 1}, Vec3{Y: 1})
	w.AddJoint(stj)

	dofBody := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: ox + 30, Y: 3, Z: oz}, 1))
	dofj := NewSixDOFJoint(nil, dofBody, Vec3{X: ox + 30, Y: 3, Z: oz}, Vec3{})
	for i := range 3 {
		dofj.Linear[i].Mode = AxisLocked
	}
	w.AddJoint(dofj)

	// 7. PulleyJoint (fixed world anchors WorldAnchorA / WorldAnchorB).
	pulleyA := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.3, Y: 0.3, Z: 0.3}}), Vec3{X: ox + 35, Y: 3, Z: oz}, 1))
	pulleyB := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.3, Y: 0.3, Z: 0.3}}), Vec3{X: ox + 38, Y: 3, Z: oz}, 1))
	pj, err := NewPulleyJoint(pulleyA, pulleyB, Vec3{}, Vec3{}, Vec3{X: ox + 35, Y: 6, Z: oz}, Vec3{X: ox + 38, Y: 6, Z: oz}, 1, 6, 6)
	if err != nil {
		t.Fatalf("NewPulleyJoint: %v", err)
	}
	w.AddJoint(pj)

	// 8. World-anchored PathJoint (BodyA == nil).
	pathBody := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: ox + 42, Y: 3, Z: oz}, 1))
	pathJ, err := NewPathJoint(nil, pathBody, Vec3{}, []Vec3{
		{X: ox + 40, Y: 3, Z: oz},
		{X: ox + 46, Y: 3, Z: oz},
	}, false)
	if err != nil {
		t.Fatalf("NewPathJoint: %v", err)
	}
	w.AddJoint(pathJ)

	// 9. RackAndPinionJoint (tracks refPosB in world space).
	pinion := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.5}), Vec3{X: ox + 50, Y: 3, Z: oz}, 1))
	pinion.AllowedDOFs = LockLinearAll | LockAngularX | LockAngularY
	pinion.GravityScale = 0
	rack := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.2, Z: 0.2}}), Vec3{X: ox + 52, Y: 3, Z: oz}, 1))
	rack.AllowedDOFs = LockLinearY | LockLinearZ | LockAngularAll
	rack.GravityScale = 0
	rpj, err := NewRackAndPinionJoint(pinion, rack, Vec3{Z: 1}, Vec3{X: 1}, 0.5)
	if err != nil {
		t.Fatalf("NewRackAndPinionJoint: %v", err)
	}
	w.AddJoint(rpj)

	// Step briefly before shift to initialize joint references.
	dt := time.Second / 60
	for range 5 {
		w.Step(dt)
	}
	preRackTrans := rpj.RackTranslation()
	prePulleyLen := pj.CurrentLength()
	prePathDist := pathJ.pathDistance
	preFixedPos := fixedBody.Pos

	w.ShiftOrigin(delta)

	// Verify world anchors shifted and body-relative anchors stayed untouched.
	if !vec3Near(dj.LocalAnchorA, Vec3{X: 0, Y: 5, Z: 0}, 1e-4) || dj.LocalAnchorB != (Vec3{}) {
		t.Fatalf("DistanceJoint anchors = (%v, %v)", dj.LocalAnchorA, dj.LocalAnchorB)
	}
	if !vec3Near(pj.WorldAnchorA, Vec3{X: 35, Y: 6, Z: 0}, 1e-4) || !vec3Near(pj.WorldAnchorB, Vec3{X: 38, Y: 6, Z: 0}, 1e-4) {
		t.Fatalf("PulleyJoint world anchors = (%v, %v)", pj.WorldAnchorA, pj.WorldAnchorB)
	}
	if !(abs32(pj.CurrentLength()-prePulleyLen) <= 1e-3) {
		t.Fatalf("PulleyJoint length jumped across shift: before=%v after=%v", prePulleyLen, pj.CurrentLength())
	}
	if !(abs32(rpj.RackTranslation()-preRackTrans) <= 1e-3) {
		t.Fatalf("RackAndPinionJoint translation jumped across shift: before=%v after=%v", preRackTrans, rpj.RackTranslation())
	}
	if !(abs32(pathJ.pathDistance-prePathDist) <= 1e-3) {
		t.Fatalf("PathJoint distance jumped across shift: before=%v after=%v", prePathDist, pathJ.pathDistance)
	}

	// Step 20 frames after shift and confirm all constraints remain stable in the rebased frame.
	for range 20 {
		w.Step(dt)
	}
	if !vec3Near(fixedBody.Pos, preFixedPos.Add(delta), 0.05) {
		t.Fatalf("FixedJoint body jumped after ShiftOrigin: got %v, want near %v", fixedBody.Pos, preFixedPos.Add(delta))
	}
	if !(abs32(distBody.Pos.Dist(dj.LocalAnchorA)-2) <= 0.1) {
		t.Fatalf("DistanceJoint drifted after ShiftOrigin: dist=%v, want ~2", distBody.Pos.Dist(dj.LocalAnchorA))
	}
	if !(abs32(pj.CurrentLength()-6) <= 0.1) {
		t.Fatalf("PulleyJoint drifted after ShiftOrigin: len=%v, want ~6", pj.CurrentLength())
	}
	if !(abs32(rpj.PhaseError()) <= 0.05) {
		t.Fatalf("RackAndPinionJoint phase error = %v, want ~0", rpj.PhaseError())
	}
	if !(abs32(pathBody.Pos.Y-3) <= 0.1) || !(abs32(pathBody.Pos.Z) <= 0.1) {
		t.Fatalf("PathJoint body left rebased path: pos=%v", pathBody.Pos)
	}
}

func TestWorldShiftOriginStaticCollidersAndSoftWorld(t *testing.T) {
	w := NewWorld()
	w.Gravity = Vec3{Y: -9.81}

	const ox float32 = 100_000
	const oz float32 = -100_000
	delta := Vec3{X: -ox, Y: 0, Z: -oz}

	// 1. TriMeshCollider floor at (ox, 0, oz).
	tm := NewTriMeshCollider([]Vec3{
		{X: ox - 10, Y: 0, Z: oz - 10},
		{X: ox - 10, Y: 0, Z: oz + 10},
		{X: ox + 10, Y: 0, Z: oz + 10},
		{X: ox + 10, Y: 0, Z: oz - 10},
	}, []uint32{0, 1, 2, 0, 2, 3})
	w.AddTriMesh(tm)

	// 2. HeightfieldCollider at (ox + 30, 0, oz).
	const cols, rows = 5, 5
	heights := make([]float32, cols*rows)
	for i := range heights {
		heights[i] = 1.0
	}
	hf := NewHeightfieldCollider(cols, rows, 2, Vec3{X: ox + 30, Y: 0, Z: oz}, heights)
	w.AddHeightfield(hf)

	// 3. VoxelCollider at (ox + 60, 0, oz).
	grid := &simpleVoxelGrid{
		size: 1,
		blocks: map[[3]int]bool{
			{0, 0, 0}: true,
			{1, 0, 0}: true,
		},
	}
	vc := NewVoxelCollider(grid)
	vc.Origin = Vec3{X: ox + 60, Y: 0, Z: oz}
	w.AddVoxelCollider(vc)

	// Resting dynamic boxes on the TriMesh and Heightfield.
	tmBox := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), Vec3{X: ox, Y: 0.5, Z: oz}, 1))
	hfBox := w.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), Vec3{X: ox + 34, Y: 1.5, Z: oz + 4}, 1))

	dt := time.Second / 60
	for range 180 {
		w.Step(dt)
		if tmBox.Sleeping && hfBox.Sleeping {
			break
		}
	}
	if !tmBox.Sleeping || !hfBox.Sleeping {
		t.Fatalf("expected boxes on trimesh/heightfield to sleep before shift: tm=%v hf=%v", tmBox.Sleeping, hfBox.Sleeping)
	}

	// SoftWorld hanging rope at (ox, 5, oz) with world-anchored attachment.
	sw := NewSoftWorld()
	sw.World = w
	p0 := sw.AddParticle(Particle{Pos: Vec3{X: ox, Y: 5, Z: oz}, InvMass: 0, Pinned: true})
	p1 := sw.AddParticle(Particle{Pos: Vec3{X: ox, Y: 4, Z: oz}, InvMass: 1})
	sw.AddDistance(p0, p1, 1, 0)
	sw.Attachments = append(sw.Attachments, RigidAttachment{Particle: p0, Body: nil, LocalAnchor: Vec3{X: ox, Y: 5, Z: oz}})
	sw.Step(dt)
	historyBefore := make(map[*Body]vec3d)
	for _, b := range []*Body{tmBox, hfBox} {
		h, ok := sw.findBodyHistory(b)
		if !ok {
			t.Fatalf("soft world has no pose history for body %d before shift", b.ID)
		}
		historyBefore[b] = h.pos
	}

	// Shift both rigid and soft worlds by (-100_000, 0, +100_000) in two cumulative steps.
	delta1 := Vec3{X: -60_000, Y: 25, Z: 40_000}
	delta2 := Vec3{X: -40_000, Y: -25, Z: 60_000}
	w.ShiftOrigin(delta1)
	sw.ShiftOrigin(delta1)
	w.ShiftOrigin(delta2)
	sw.ShiftOrigin(delta2)

	// The soft world's cached rigid-body poses move with the origin, so the next substep interpolation does not see a 100 km jump.
	for b, before := range historyBefore {
		h, ok := sw.findBodyHistory(b)
		if !ok {
			t.Fatalf("soft world lost pose history for body %d after shift", b.ID)
		}
		want := before.add(toVec3d(delta1)).add(toVec3d(delta2))
		if d := h.pos.sub(want); !(math.Abs(d.x) <= 1e-9) || !(math.Abs(d.y) <= 1e-9) || !(math.Abs(d.z) <= 1e-9) {
			t.Fatalf("body %d history pos after shift = %+v, want %+v", b.ID, h.pos, want)
		}
	}

	// Resting boxes must stay asleep across subsequent steps.
	for step := range 20 {
		w.Step(dt)
		if !tmBox.Sleeping || !hfBox.Sleeping {
			t.Fatalf("step %d: sleeping box woke after shift: tm=%v hf=%v", step, tmBox.Sleeping, hfBox.Sleeping)
		}
	}

	// Verify rebased Heightfield HeightAt & Raycast.
	h, ok := hf.HeightAt(34, 4)
	if !ok || !(abs32(h-1.0) <= 1e-4) {
		t.Fatalf("rebased HeightAt(34, 4) = (%v, %v), want (1, true)", h, ok)
	}
	if _, oldOK := hf.HeightAt(ox+34, oz+4); oldOK {
		t.Fatalf("HeightAt at old pre-rebase coord unexpectedly succeeded")
	}

	// Verify world raycasts hit TriMesh, Heightfield, and Voxel at rebased coords.
	hitTM, okTM := w.RaycastFirst(Vec3{X: 3, Y: 5, Z: 3}, Vec3{X: 3, Y: -5, Z: 3})
	if !okTM || hitTM.TriMesh != tm || !(abs32(hitTM.Point.Y) <= 1e-3) {
		t.Fatalf("rebased trimesh raycast = (%+v, %v), want hit at y=0", hitTM, okTM)
	}
	hitHF, okHF := w.RaycastFirst(Vec3{X: 32, Y: 5, Z: 2}, Vec3{X: 32, Y: -5, Z: 2})
	if !okHF || hitHF.Heightfield != hf || !(abs32(hitHF.Point.Y-1) <= 1e-3) {
		t.Fatalf("rebased heightfield raycast = (%+v, %v), want hit at y=1", hitHF, okHF)
	}
	hitVC, okVC := w.RaycastFirst(Vec3{X: 60.5, Y: 5, Z: 0.5}, Vec3{X: 60.5, Y: -5, Z: 0.5})
	if !okVC || hitVC.Voxel != vc || !(abs32(hitVC.Point.Y-1) <= 1e-3) {
		t.Fatalf("rebased voxel raycast = (%+v, %v), want hit at y=1", hitVC, okVC)
	}

	// Dropping an awake sphere onto the rebased voxel block collides at y >= 1.
	drop := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: 60.5, Y: 2.0, Z: 0.5}, 1))
	for range 60 {
		w.Step(dt)
	}
	if !(drop.Pos.Y >= 1.15) || !(drop.Pos.Y <= 1.4) {
		t.Fatalf("sphere dropped onto rebased voxel settled at y=%v, want ~1.25", drop.Pos.Y)
	}

	// Verify SoftWorld particles and world attachment rebased cleanly.
	if !vec3Near(sw.Particles[p0].Pos, Vec3{X: 0, Y: 5, Z: 0}, 1e-4) {
		t.Fatalf("soft pinned particle pos = %v, want (0, 5, 0)", sw.Particles[p0].Pos)
	}
	if !vec3Near(sw.Attachments[0].LocalAnchor, Vec3{X: 0, Y: 5, Z: 0}, 1e-4) {
		t.Fatalf("soft world attachment = %v, want (0, 5, 0)", sw.Attachments[0].LocalAnchor)
	}
	sw.Step(dt)
	if !(abs32(sw.Particles[p1].Pos.Dist(sw.Particles[p0].Pos)-1) <= 0.1) {
		t.Fatalf("soft rope length drifted after ShiftOrigin: dist=%v", sw.Particles[p1].Pos.Dist(sw.Particles[p0].Pos))
	}
	_ = delta
}

func TestWorldShiftOriginPointGravityAreaCharacterRagdollAndLargePathJoint(t *testing.T) {
	const ox float32 = 100_000
	const oz float32 = -100_000
	delta := Vec3{X: -ox, Y: 0, Z: -oz}
	dt := time.Second / 60

	// 1. Body.Area.PointGravity shifts GravityPoint so planet gravity pulls toward
	// the rebased center instead of the stale pre-rebase coordinate.
	w := NewWorld()
	w.Gravity = Vec3{}
	planet := NewStaticBody(SphereShape(Sphere{Radius: 50}), Vec3{X: ox, Y: 0, Z: oz})
	planet.IsTrigger = true
	planet.Area = AreaSettings{
		GravityMode:     AreaOverrideReplace,
		PointGravity:    true,
		GravityPoint:    Vec3{X: ox, Y: 0, Z: oz},
		GravityStrength: 20,
	}
	planetBody := w.AddBody(planet)
	probe := w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.5}), Vec3{X: ox + 10, Y: 0, Z: oz}, 1))

	w.ShiftOrigin(delta)
	if !vec3Near(planetBody.Area.GravityPoint, Vec3{}, 1e-4) {
		t.Fatalf("planet Area.GravityPoint = %v, want (0, 0, 0)", planetBody.Area.GravityPoint)
	}
	g := w.GravityAt(probe.Pos)
	if !(g.X < -19) || !(abs32(g.Y) <= 1e-3) || !(abs32(g.Z) <= 1e-3) {
		t.Fatalf("rebased point gravity at %v = %v, want (-20, 0, 0)", probe.Pos, g)
	}

	// 2. CharacterController standing on a moving kinematic platform does not receive
	// a bogus platform displacement across ShiftOrigin, and stays grounded cleanly.
	cw := NewWorld()
	cw.Gravity = Vec3{Y: -9.81}
	platDef := Body{
		Shape:     BoxShape(Box{HalfExtents: Vec3{X: 4, Y: 0.5, Z: 4}}),
		Pos:       Vec3{X: ox, Y: 0, Z: oz},
		Rot:       QuatIdentity(),
		Kinematic: true,
		Mass:      100,
	}
	plat := cw.AddBody(platDef)
	cc := NewCharacterController(Vec3{X: ox, Y: 0.52, Z: oz}, 0.3, 1.8)
	cc.Mass = 70
	for range 5 {
		plat.Pos.X += 0.1
		cw.Step(dt)
		cc.Move(cw, Vec3{}, dt)
	}
	if !cc.Grounded || cc.GroundBody != plat {
		t.Fatalf("expected character grounded on platform before shift: grounded=%v body=%v", cc.Grounded, cc.GroundBody)
	}

	// Guard check on nil / zero / NaN CharacterController.ShiftOrigin.
	var nilCC *CharacterController
	nilCC.ShiftOrigin(delta)
	preCC := cc.Pos
	cc.ShiftOrigin(Vec3{})
	cc.ShiftOrigin(Vec3{X: float32(math.NaN())})
	if cc.Pos != preCC {
		t.Fatalf("invalid CharacterController.ShiftOrigin mutated Pos")
	}

	cw.ShiftOrigin(delta)
	cc.ShiftOrigin(delta)
	expectedPos := preCC.Add(delta)
	if !vec3Near(cc.Pos, expectedPos, 1e-4) {
		t.Fatalf("cc.Pos after shift = %v, want %v", cc.Pos, expectedPos)
	}
	// Advance platform by +0.1 on X after shift; character must carry by ~+0.1, NOT by +100_000!
	plat.Pos.X += 0.1
	cw.Step(dt)
	res := cc.Move(cw, Vec3{}, dt)
	if !res.Grounded || res.GroundBody != plat {
		t.Fatalf("character lost moving platform after ShiftOrigin: grounded=%v body=%v", res.Grounded, res.GroundBody)
	}
	if !(abs32(cc.Pos.X-(expectedPos.X+0.1)) <= 0.05) || !(abs32(cc.Pos.Z-expectedPos.Z) <= 0.05) {
		t.Fatalf("character suffered bogus platform displacement after ShiftOrigin: pos=%v, want near (%v, %v, %v)", cc.Pos, expectedPos.X+0.1, expectedPos.Y, expectedPos.Z)
	}

	// 2b. CharacterController standing on a sleeping dynamic floor keeps the floor
	// asleep across ShiftOrigin (weightPoint shifts in lockstep).
	dw := NewWorld()
	dw.Gravity = Vec3{Y: -9.81}
	dw.AddBody(NewStaticBody(BoxShape(Box{HalfExtents: Vec3{X: 10, Y: 0.5, Z: 10}}), Vec3{X: ox, Y: -0.5, Z: oz}))
	dynFloor := dw.AddBody(NewDynamicBody(BoxShape(Box{HalfExtents: Vec3{X: 2, Y: 0.5, Z: 2}}), Vec3{X: ox, Y: 0.5, Z: oz}, 200))
	ccDyn := NewCharacterController(Vec3{X: ox, Y: 1.02, Z: oz}, 0.3, 1.8)
	ccDyn.Mass = 60
	for step := range 240 {
		ccDyn.Move(dw, Vec3{}, dt)
		dw.Step(dt)
		if dynFloor.Sleeping && step >= 60 {
			break
		}
	}
	if !dynFloor.Sleeping || !ccDyn.Grounded || ccDyn.GroundBody != dynFloor {
		t.Fatalf("expected sleeping dynamic floor under character before shift: sleeping=%v grounded=%v body=%v", dynFloor.Sleeping, ccDyn.Grounded, ccDyn.GroundBody)
	}
	dw.ShiftOrigin(delta)
	ccDyn.ShiftOrigin(delta)
	for step := range 20 {
		ccDyn.Move(dw, Vec3{}, dt)
		dw.Step(dt)
		if !dynFloor.Sleeping {
			t.Fatalf("step %d: sleeping dynamic floor woke under CharacterController after ShiftOrigin", step)
		}
	}

	// 3. Ragdoll.ShiftOrigin shifts cached animPos cleanly with zero/NaN guards.
	rw := NewWorld()
	rw.Gravity = Vec3{Y: -9.81}
	skel := []SkeletonJoint{
		{Name: "hips", Parent: -1, LocalPos: Vec3{}, Length: 0.4, Radius: 0.15, Mass: 10},
		{Name: "chest", Parent: 0, LocalPos: Vec3{Y: 0.4}, Length: 0.4, Radius: 0.15, Mass: 8},
	}
	rd := BuildRagdoll(rw, skel, Vec3{X: ox, Y: 2, Z: oz}, QuatIdentity())
	rd.SetMode(RagdollActive)
	rd.SyncFromPose([]Vec3{{X: ox, Y: 2, Z: oz}, {X: ox, Y: 2.4, Z: oz}}, []Quat{QuatIdentity(), QuatIdentity()})
	var nilRD *Ragdoll
	nilRD.ShiftOrigin(delta)
	rd.ShiftOrigin(Vec3{})
	rd.ShiftOrigin(Vec3{Y: float32(math.Inf(1))})
	rw.ShiftOrigin(delta)
	rd.ShiftOrigin(delta)
	if !vec3Near(rd.animPos[0], Vec3{X: 0, Y: 2, Z: 0}, 1e-4) || !vec3Near(rd.animPos[1], Vec3{X: 0, Y: 2.4, Z: 0}, 1e-4) {
		t.Fatalf("Ragdoll.animPos after ShiftOrigin = %v, want [(0,2,0) (0,2.4,0)]", rd.animPos)
	}

	// 4. PathJoint with BodyA == nil at (100_000, 0, -100_000) shifts Points in place
	// (leaving LocalAnchorA at zero, avoiding catastrophic cancellation).
	pw := NewWorld()
	pw.Gravity = Vec3{}
	rider := pw.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.25}), Vec3{X: ox + 2, Y: 3, Z: oz}, 1))
	pj, err := NewPathJoint(nil, rider, Vec3{}, []Vec3{
		{X: ox, Y: 3, Z: oz},
		{X: ox + 10, Y: 3, Z: oz},
	}, false)
	if err != nil {
		t.Fatalf("NewPathJoint: %v", err)
	}
	pw.AddJoint(pj)
	pw.Step(dt)
	pw.ShiftOrigin(delta)
	if pj.LocalAnchorA != (Vec3{}) {
		t.Fatalf("PathJoint.LocalAnchorA = %v, want zero (Points should shift in place)", pj.LocalAnchorA)
	}
	if !vec3Near(pj.Points[0], Vec3{X: 0, Y: 3, Z: 0}, 1e-4) || !vec3Near(pj.Points[1], Vec3{X: 10, Y: 3, Z: 0}, 1e-4) {
		t.Fatalf("PathJoint.Points after ShiftOrigin = %v, want [(0,3,0) (10,3,0)]", pj.Points)
	}
	for range 10 {
		pw.Step(dt)
	}
	if !(abs32(rider.Pos.Y-3) <= 0.05) || !(abs32(rider.Pos.Z) <= 0.05) {
		t.Fatalf("PathJoint rider left rebased track: pos=%v", rider.Pos)
	}
}
