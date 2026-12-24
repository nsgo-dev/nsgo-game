package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func buildSplitFloorTriMesh(y float32) (*physics3d.TriMeshCollider, []physics3d.Vec3, []uint32) {
	// Two adjacent rectangular lanes spanning Z in [-10, 80]:
	// Left lane (asphalt, material 0): X in [-12, 0]
	// Right lane (ice, material 1): X in [0, 12]
	verts := []physics3d.Vec3{
		{X: -12, Y: y, Z: -10}, // 0
		{X: 0, Y: y, Z: -10},   // 1
		{X: 12, Y: y, Z: -10},  // 2
		{X: -12, Y: y, Z: 80},  // 3
		{X: 0, Y: y, Z: 80},    // 4
		{X: 12, Y: y, Z: 80},   // 5
	}
	indices := []uint32{
		// Asphalt lane (triangles 0, 1) — CCW with +Y normal
		0, 3, 4,
		0, 4, 1,
		// Ice lane (triangles 2, 3) — CCW with +Y normal
		1, 4, 5,
		1, 5, 2,
	}
	tm := physics3d.NewTriMeshCollider(verts, indices)
	return tm, verts, indices
}

func TestTriMeshPerTriangleMaterialsFrictionRestitutionAndQueries(t *testing.T) {
	tm, _, _ := buildSplitFloorTriMesh(0)
	asphalt := &physics3d.PhysicsMaterial{Friction: 0.95, Restitution: 0.0}
	ice := &physics3d.PhysicsMaterial{Friction: 0.02, Restitution: 0.9}
	tm.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
	tm.TriangleMaterials = []uint16{0, 0, 1, 1}

	w := physics3d.NewWorld()
	w.AddTriMesh(tm)

	// Static body placed off to the side to confirm non-mesh hits report MaterialIndex == -1.
	sideBox := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}),
		physics3d.Vec3{X: 30, Y: 1, Z: 0},
	))

	// 1. Raycast, ShapeCast, ClosestPoint, TestMotion, OverlapLayer report exact MaterialIndex.
	for _, tc := range []struct {
		name    string
		x       float32
		wantMat int
		isBody  bool
	}{
		{"asphalt", -6, 0, false},
		{"ice", 6, 1, false},
		{"body", 30, -1, true},
	} {
		from := physics3d.Vec3{X: tc.x, Y: 5, Z: 5}
		to := physics3d.Vec3{X: tc.x, Y: -5, Z: 5}
		if tc.isBody {
			from.Z, to.Z = 0, 0
		}

		// World.RaycastFirst & World.Raycast
		h, ok := w.RaycastFirst(from, to)
		if !ok || h.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.RaycastFirst: ok=%v MaterialIndex=%d, want true, %d", tc.name, ok, h.MaterialIndex, tc.wantMat)
		}
		all := w.Raycast(from, to)
		if len(all) == 0 || all[0].MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.Raycast: len=%d first=%+v, want MaterialIndex=%d", tc.name, len(all), all, tc.wantMat)
		}

		// World.ShapeCast & World.ShapeCastAll
		probe := physics3d.SphereShape(physics3d.Sphere{Radius: 0.4})
		sh, ok := w.ShapeCast(probe, from, physics3d.QuatIdentity(), to.Sub(from))
		if !ok || sh.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.ShapeCast: ok=%v MaterialIndex=%d, want true, %d", tc.name, ok, sh.MaterialIndex, tc.wantMat)
		}
		allSC := w.ShapeCastAll(probe, from, physics3d.QuatIdentity(), to.Sub(from))
		if len(allSC) == 0 || allSC[0].MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.ShapeCastAll: got %+v, want MaterialIndex=%d", tc.name, allSC, tc.wantMat)
		}

		// World.ClosestPoint
		cp, ok := w.ClosestPoint(physics3d.Vec3{X: tc.x, Y: 2.5, Z: from.Z}, 10)
		if !ok || cp.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.ClosestPoint: ok=%v MaterialIndex=%d, want true, %d", tc.name, ok, cp.MaterialIndex, tc.wantMat)
		}

		// World.TestMotion (sweep hit)
		mr := w.TestMotion(probe, from, physics3d.QuatIdentity(), to.Sub(from), physics3d.TestMotionOptions{})
		if !mr.Hit || mr.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.TestMotion sweep: hit=%v MaterialIndex=%d, want true, %d", tc.name, mr.Hit, mr.MaterialIndex, tc.wantMat)
		}

		// World.OverlapLayer & TestMotion initial overlap
		ovPos := physics3d.Vec3{X: tc.x, Y: 0.1, Z: from.Z}
		if tc.isBody {
			ovPos.Y = 1.0
		}
		ovShape := physics3d.SphereShape(physics3d.Sphere{Center: ovPos, Radius: 0.4})
		ovs := w.OverlapLayer(ovShape, physics3d.LayerAll)
		if len(ovs) == 0 || ovs[0].MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.OverlapLayer: got %+v, want MaterialIndex=%d", tc.name, ovs, tc.wantMat)
		}
		mrOv := w.TestMotion(physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}), ovPos, physics3d.QuatIdentity(), physics3d.Vec3{Y: -1}, physics3d.TestMotionOptions{})
		if !mrOv.Hit || mrOv.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.TestMotion overlap: hit=%v MaterialIndex=%d, want true, %d", tc.name, mrOv.Hit, mrOv.MaterialIndex, tc.wantMat)
		}

		if !tc.isBody {
			// Standalone TriMeshCollider queries
			ray := physics3d.Ray{Origin: from, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10}
			th, ok := tm.Raycast(ray)
			if !ok || th.MaterialIndex != tc.wantMat {
				t.Fatalf("%s TriMesh.Raycast: ok=%v MaterialIndex=%d, want %d", tc.name, ok, th.MaterialIndex, tc.wantMat)
			}
			tsh, ok := tm.ShapeCast(physics3d.SphereShape(physics3d.Sphere{Center: from, Radius: 0.4}), to.Sub(from))
			if !ok || tsh.MaterialIndex != tc.wantMat {
				t.Fatalf("%s TriMesh.ShapeCast: ok=%v MaterialIndex=%d, want %d", tc.name, ok, tsh.MaterialIndex, tc.wantMat)
			}
			tcp, ok := tm.ClosestPoint(physics3d.Vec3{X: tc.x, Y: 2.5, Z: 5}, 10)
			if !ok || tcp.MaterialIndex != tc.wantMat {
				t.Fatalf("%s TriMesh.ClosestPoint: ok=%v MaterialIndex=%d, want %d", tc.name, ok, tcp.MaterialIndex, tc.wantMat)
			}
		}
	}
	_ = sideBox

	// 2. Sliding boxes on asphalt vs ice decelerate at distinct rates.
	makeSlider := func(x float32) *physics3d.Body {
		b := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: x, Y: 0.5, Z: 0},
			1.0,
		)
		b.LockRotation = true
		b.Friction = 0.8
		b.LinearDamping = 0
		b.Vel = physics3d.Vec3{Z: 10}
		return w.AddBody(b)
	}
	asphaltBox := makeSlider(-6)
	iceBox := makeSlider(6)

	const dt = time.Second / 60
	for range 90 {
		w.Step(dt)
	}
	if !(iceBox.Pos.Z > asphaltBox.Pos.Z+3.0) {
		t.Fatalf("ice box should slide significantly farther than asphalt box on same TriMesh: ice.Z=%v asphalt.Z=%v", iceBox.Pos.Z, asphaltBox.Pos.Z)
	}
	if !(iceBox.Vel.Z > asphaltBox.Vel.Z+2.0) {
		t.Fatalf("ice box should retain significantly higher speed than asphalt box: ice.Vel.Z=%v asphalt.Vel.Z=%v", iceBox.Vel.Z, asphaltBox.Vel.Z)
	}

	// 3. Restitution (including fast CCD impact) differs across asphalt (0.0) vs ice (0.9) triangles.
	dropBall := func(x float32, bullet bool) float32 {
		dw := physics3d.NewWorld()
		dtm, _, _ := buildSplitFloorTriMesh(0)
		dtm.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
		dtm.TriangleMaterials = []uint16{0, 0, 1, 1}
		dw.AddTriMesh(dtm)

		ball := physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}),
			physics3d.Vec3{X: x, Y: 5.0, Z: 5},
			1.0,
		)
		ball.Restitution = 0
		ball.Bullet = bullet
		if bullet {
			ball.Vel = physics3d.Vec3{Y: -40}
		}
		b := dw.AddBody(ball)
		hitFloor := false
		maxAfter := float32(0)
		for range 120 {
			dw.Step(dt)
			if b.Pos.Y <= 0.7 {
				hitFloor = true
			}
			if hitFloor && b.Pos.Y > maxAfter {
				maxAfter = b.Pos.Y
			}
		}
		return maxAfter
	}

	lowBounce := dropBall(-6, false)
	highBounce := dropBall(6, false)
	if !(highBounce > lowBounce+1.5) {
		t.Fatalf("TriMesh high-restitution region should bounce higher: high=%v low=%v", highBounce, lowBounce)
	}
	ccdLow := dropBall(-6, true)
	ccdHigh := dropBall(6, true)
	if !(ccdHigh > ccdLow+2.0) {
		t.Fatalf("TriMesh CCD high-restitution region should bounce higher: high=%v low=%v", ccdHigh, ccdLow)
	}
}

func TestHeightfieldPerCellMaterialsFrictionRestitutionAndQueries(t *testing.T) {
	// 17x17 flat terrain, CellSize=4, Origin=(-32, 0, -8) -> X in [-32, 32], Z in [-8, 56].
	// 16x16 cells: cx in [0, 7] (X < 0) = asphalt (0), cx in [8, 15] (X >= 0) = ice (1).
	const cols, rows = 17, 17
	heights := make([]float32, cols*rows)
	hf := physics3d.NewHeightfieldCollider(cols, rows, 4, physics3d.Vec3{X: -32, Y: 0, Z: -8}, heights)
	asphalt := &physics3d.PhysicsMaterial{Friction: 0.95, Restitution: 0.0}
	ice := &physics3d.PhysicsMaterial{Friction: 0.02, Restitution: 0.85}
	hf.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
	hf.CellMaterials = make([]uint16, (cols-1)*(rows-1))
	for cz := 0; cz < rows-1; cz++ {
		for cx := 0; cx < cols-1; cx++ {
			if cx >= 8 {
				hf.CellMaterials[cz*(cols-1)+cx] = 1
			}
		}
	}

	w := physics3d.NewWorld()
	w.AddHeightfield(hf)

	// 1. Queries report exact cell MaterialIndex.
	for _, tc := range []struct {
		name    string
		x       float32
		wantMat int
	}{
		{"asphalt-cell", -10, 0},
		{"ice-cell", 10, 1},
	} {
		from := physics3d.Vec3{X: tc.x, Y: 5, Z: 6}
		to := physics3d.Vec3{X: tc.x, Y: -5, Z: 6}
		h, ok := w.RaycastFirst(from, to)
		if !ok || h.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.RaycastFirst: ok=%v MaterialIndex=%d, want %d", tc.name, ok, h.MaterialIndex, tc.wantMat)
		}
		all := w.Raycast(from, to)
		if len(all) == 0 || all[0].MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.Raycast: got %+v, want MaterialIndex=%d", tc.name, all, tc.wantMat)
		}
		probe := physics3d.SphereShape(physics3d.Sphere{Radius: 0.4})
		sh, ok := w.ShapeCast(probe, from, physics3d.QuatIdentity(), to.Sub(from))
		if !ok || sh.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.ShapeCast: ok=%v MaterialIndex=%d, want %d", tc.name, ok, sh.MaterialIndex, tc.wantMat)
		}
		cp, ok := w.ClosestPoint(physics3d.Vec3{X: tc.x, Y: 2, Z: 6}, 10)
		if !ok || cp.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.ClosestPoint: ok=%v MaterialIndex=%d, want %d", tc.name, ok, cp.MaterialIndex, tc.wantMat)
		}
		mr := w.TestMotion(probe, from, physics3d.QuatIdentity(), to.Sub(from), physics3d.TestMotionOptions{})
		if !mr.Hit || mr.MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.TestMotion: hit=%v MaterialIndex=%d, want %d", tc.name, mr.Hit, mr.MaterialIndex, tc.wantMat)
		}
		ovs := w.OverlapLayer(physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: tc.x, Y: 0.1, Z: 6}, Radius: 0.4}), physics3d.LayerAll)
		if len(ovs) == 0 || ovs[0].MaterialIndex != tc.wantMat {
			t.Fatalf("%s World.OverlapLayer: got %+v, want MaterialIndex=%d", tc.name, ovs, tc.wantMat)
		}
		// Standalone HeightfieldCollider queries
		hh, ok := hf.Raycast(physics3d.Ray{Origin: from, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
		if !ok || hh.MaterialIndex != tc.wantMat {
			t.Fatalf("%s Heightfield.Raycast: ok=%v MaterialIndex=%d, want %d", tc.name, ok, hh.MaterialIndex, tc.wantMat)
		}
		hsh, ok := hf.ShapeCast(physics3d.SphereShape(physics3d.Sphere{Center: from, Radius: 0.4}), to.Sub(from))
		if !ok || hsh.MaterialIndex != tc.wantMat {
			t.Fatalf("%s Heightfield.ShapeCast: ok=%v MaterialIndex=%d, want %d", tc.name, ok, hsh.MaterialIndex, tc.wantMat)
		}
		hcp, ok := hf.ClosestPoint(physics3d.Vec3{X: tc.x, Y: 2, Z: 6}, 10)
		if !ok || hcp.MaterialIndex != tc.wantMat {
			t.Fatalf("%s Heightfield.ClosestPoint: ok=%v MaterialIndex=%d, want %d", tc.name, ok, hcp.MaterialIndex, tc.wantMat)
		}
	}

	// 2. Sliding behavior differs on asphalt vs ice cells.
	makeSlider := func(x float32) *physics3d.Body {
		b := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: x, Y: 0.5, Z: 0},
			1.0,
		)
		b.LockRotation = true
		b.Friction = 0.8
		b.LinearDamping = 0
		b.Vel = physics3d.Vec3{Z: 10}
		return w.AddBody(b)
	}
	asphaltBox := makeSlider(-10)
	iceBox := makeSlider(10)

	const dt = time.Second / 60
	for range 90 {
		w.Step(dt)
	}
	if !(iceBox.Pos.Z > asphaltBox.Pos.Z+3.0) {
		t.Fatalf("ice box should slide significantly farther than asphalt box on same Heightfield: ice.Z=%v asphalt.Z=%v", iceBox.Pos.Z, asphaltBox.Pos.Z)
	}

	// 3. Restitution (normal & CCD) differs across cells.
	dropBall := func(x float32, bullet bool) float32 {
		dw := physics3d.NewWorld()
		dhf := physics3d.NewHeightfieldCollider(cols, rows, 4, physics3d.Vec3{X: -32, Y: 0, Z: -8}, heights)
		dhf.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
		dhf.CellMaterials = hf.CellMaterials
		dw.AddHeightfield(dhf)

		ball := physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}),
			physics3d.Vec3{X: x, Y: 5.0, Z: 6},
			1.0,
		)
		ball.Restitution = 0
		ball.Bullet = bullet
		if bullet {
			ball.Vel = physics3d.Vec3{Y: -40}
		}
		b := dw.AddBody(ball)
		hitFloor := false
		maxAfter := float32(0)
		for range 120 {
			dw.Step(dt)
			if b.Pos.Y <= 0.7 {
				hitFloor = true
			}
			if hitFloor && b.Pos.Y > maxAfter {
				maxAfter = b.Pos.Y
			}
		}
		return maxAfter
	}
	if hi, lo := dropBall(10, false), dropBall(-10, false); !(hi > lo+1.5) {
		t.Fatalf("Heightfield high-restitution cell should bounce higher: high=%v low=%v", hi, lo)
	}
	if hi, lo := dropBall(10, true), dropBall(-10, true); !(hi > lo+2.0) {
		t.Fatalf("Heightfield CCD high-restitution cell should bounce higher: high=%v low=%v", hi, lo)
	}
}

func TestPerTriangleAndCellMaterialFallbacksAndNonFiniteGuards(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	// 1. No material table -> MaterialIndex == -1 and scalar fallback.
	tmPlain, _, _ := buildSplitFloorTriMesh(0)
	h, ok := tmPlain.Raycast(physics3d.Ray{Origin: physics3d.Vec3{X: -6, Y: 5, Z: 5}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
	if !ok || h.MaterialIndex != -1 {
		t.Fatalf("plain TriMesh.Raycast: ok=%v MaterialIndex=%d, want true, -1", ok, h.MaterialIndex)
	}
	hfPlain := physics3d.NewHeightfieldCollider(3, 3, 2, physics3d.Vec3{}, make([]float32, 9))
	hh, ok := hfPlain.Raycast(physics3d.Ray{Origin: physics3d.Vec3{X: 1, Y: 5, Z: 1}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
	if !ok || hh.MaterialIndex != -1 {
		t.Fatalf("plain Heightfield.Raycast: ok=%v MaterialIndex=%d, want true, -1", ok, hh.MaterialIndex)
	}

	// 2. Surface-ID-only mode (Materials empty, TriangleMaterials / CellMaterials populated).
	tmPlain.TriangleMaterials = []uint16{7, 7, 12, 12}
	h, ok = tmPlain.Raycast(physics3d.Ray{Origin: physics3d.Vec3{X: 6, Y: 5, Z: 5}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
	if !ok || h.MaterialIndex != 12 {
		t.Fatalf("surface-ID-only TriMesh.Raycast: ok=%v MaterialIndex=%d, want 12", ok, h.MaterialIndex)
	}
	hfPlain.CellMaterials = []uint16{3, 4, 5, 6}
	hh, ok = hfPlain.Raycast(physics3d.Ray{Origin: physics3d.Vec3{X: 3, Y: 5, Z: 3}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
	if !ok || hh.MaterialIndex != 6 {
		t.Fatalf("surface-ID-only Heightfield.Raycast: ok=%v MaterialIndex=%d, want 6", ok, hh.MaterialIndex)
	}

	// 3. Out-of-range index, nil slot, and non-finite/negative Friction/Restitution values.
	tmBad, _, _ := buildSplitFloorTriMesh(0)
	tmBad.Friction = 0.6
	tmBad.Restitution = 0.2
	tmBad.Materials = []*physics3d.PhysicsMaterial{
		nil,
		{Friction: nan, Restitution: posInf},
		{Friction: -5, Restitution: negInf},
		{Friction: posInf, Restitution: 3.5},
	}
	// Tri 0: nil entry (fallback), Tri 1: out-of-range 99 (fallback), Tri 2: NaN/+Inf (clamped to 0, 0), Tri 3: -5/-Inf (clamped to 0, 0).
	tmBad.TriangleMaterials = []uint16{0, 99, 1, 2}

	// Nil slot reports MaterialIndex == -1 when Materials is populated.
	hNil, ok := tmBad.Raycast(physics3d.Ray{Origin: physics3d.Vec3{X: -10, Y: 5, Z: 70}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
	if !ok || hNil.MaterialIndex != -1 {
		t.Fatalf("nil material slot should report MaterialIndex=-1, got ok=%v idx=%d", ok, hNil.MaterialIndex)
	}
	// Out-of-range slot reports MaterialIndex == -1 when Materials is populated.
	hOOR, ok := tmBad.Raycast(physics3d.Ray{Origin: physics3d.Vec3{X: -2, Y: 5, Z: 0}, Dir: physics3d.Vec3{Y: -1}, MaxDist: 10})
	if !ok || hOOR.MaterialIndex != -1 {
		t.Fatalf("out-of-range material slot should report MaterialIndex=-1, got ok=%v idx=%d", ok, hOOR.MaterialIndex)
	}

	w := physics3d.NewWorld()
	w.AddTriMesh(tmBad)
	for _, x := range []float32{-6, 6} {
		b := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: x, Y: 1.0, Z: 5},
			1.0,
		)
		b.Vel = physics3d.Vec3{Z: 5}
		w.AddBody(b)
	}
	const dt = time.Second / 60
	for range 60 {
		w.Step(dt)
	}
	for i, b := range w.Bodies() {
		if math.IsNaN(float64(b.Pos.X)) || math.IsNaN(float64(b.Pos.Y)) || math.IsNaN(float64(b.Pos.Z)) ||
			math.IsInf(float64(b.Pos.X), 0) || math.IsInf(float64(b.Pos.Y), 0) || math.IsInf(float64(b.Pos.Z), 0) {
			t.Fatalf("body[%d] became non-finite under guarded materials: pos=%v vel=%v", i, b.Pos, b.Vel)
		}
	}
}

func TestPerTriangleAndCellMaterialsSnapshotAndChecksum(t *testing.T) {
	makeWorld := func(iceFriction float32) (*physics3d.World, *physics3d.PhysicsMaterial) {
		w := physics3d.NewWorld()
		asphalt := &physics3d.PhysicsMaterial{Friction: 0.95, Restitution: 0.0}
		ice := &physics3d.PhysicsMaterial{Friction: iceFriction, Restitution: 0.1}

		tm, _, _ := buildSplitFloorTriMesh(0)
		tm.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
		tm.TriangleMaterials = []uint16{0, 0, 1, 1}
		w.AddTriMesh(tm)

		hf := physics3d.NewHeightfieldCollider(5, 5, 2, physics3d.Vec3{X: 20, Y: 0, Z: 0}, make([]float32, 25))
		hf.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
		hf.CellMaterials = make([]uint16, 16)
		for i := range hf.CellMaterials {
			hf.CellMaterials[i] = uint16(i % 2)
		}
		w.AddHeightfield(hf)

		box := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: 6, Y: 0.5, Z: 0},
			1.0,
		)
		box.LockRotation = true
		box.Material = ice
		box.Vel = physics3d.Vec3{Z: 8}
		w.AddBody(box)
		return w, ice
	}

	w1, _ := makeWorld(0.02)
	w2, _ := makeWorld(0.5)
	if w1.Checksum() == w2.Checksum() {
		t.Fatal("Checksum must distinguish TriMesh/Heightfield per-triangle/cell materials")
	}

	const dt = time.Second / 60
	for range 20 {
		w1.Step(dt)
	}
	snap := w1.Save()
	sum := w1.Checksum()

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	fresh := physics3d.NewWorld()
	if err := fresh.Restore(decoded); err != nil {
		t.Fatalf("Restore into fresh world: %v", err)
	}
	if fresh.Checksum() != sum {
		t.Fatalf("restored checksum = %#x, want %#x", fresh.Checksum(), sum)
	}
	// Shared *PhysicsMaterial pointer identity must survive across Body, TriMesh, and Heightfield.
	bodyMat := fresh.Bodies()[0].Material
	tmMat := fresh.TriMeshes()[0].Materials[1]
	hfMat := fresh.Heightfields()[0].Materials[1]
	if bodyMat == nil || bodyMat != tmMat || bodyMat != hfMat {
		t.Fatalf("shared PhysicsMaterial pointer identity lost across Body/TriMesh/Heightfield: %p vs %p vs %p", bodyMat, tmMat, hfMat)
	}

	for range 60 {
		w1.Step(dt)
		fresh.Step(dt)
	}
	if w1.Checksum() != fresh.Checksum() {
		t.Fatalf("post-restore trajectory diverged: orig=%#x fresh=%#x", w1.Checksum(), fresh.Checksum())
	}

	// Out-of-range MaterialIndices must be rejected by Restore.
	bad := decoded
	bad.TriMeshes = append([]physics3d.TriMeshSnapshot(nil), decoded.TriMeshes...)
	bad.TriMeshes[0].MaterialIndices = []int{99}
	if err := physics3d.NewWorld().Restore(bad); err == nil {
		t.Fatal("expected Restore to reject out-of-range TriMeshSnapshot.MaterialIndices")
	}
	badHF := decoded
	badHF.Heightfields = append([]physics3d.HeightfieldSnapshot(nil), decoded.Heightfields...)
	badHF.Heightfields[0].MaterialIndices = []int{-2}
	if err := physics3d.NewWorld().Restore(badHF); err == nil {
		t.Fatal("expected Restore to reject negative out-of-range HeightfieldSnapshot.MaterialIndices")
	}
}

func TestTriMeshUpdateVerticesAndRefitWakesSleepingBodies(t *testing.T) {
	verts := []physics3d.Vec3{
		{X: -6, Y: 0, Z: -6},
		{X: 6, Y: 0, Z: -6},
		{X: 6, Y: 0, Z: 6},
		{X: -6, Y: 0, Z: 6},
	}
	indices := []uint32{0, 2, 1, 0, 3, 2}
	tm := physics3d.NewTriMeshCollider(verts, indices)

	w := physics3d.NewWorld()
	w.AddTriMesh(tm)

	// Distant static platform and sleeping box that must NOT be woken by the mesh refit.
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
		physics3d.Vec3{X: 40, Y: -0.5, Z: 0},
	))
	distant := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 40, Y: 0.55, Z: 0},
		1.0,
	))

	// Two stacked boxes resting on the TriMesh floor.
	bottom := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 0, Y: 0.55, Z: 0},
		1.0,
	))
	top := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 0, Y: 1.56, Z: 0},
		1.0,
	))

	const dt = time.Second / 60
	for range 240 {
		w.Step(dt)
		if bottom.Sleeping && top.Sleeping && distant.Sleeping {
			break
		}
	}
	if !bottom.Sleeping || !top.Sleeping || !distant.Sleeping {
		t.Fatalf("bodies failed to settle to sleep: bottom=%v top=%v distant=%v", bottom.Sleeping, top.Sleeping, distant.Sleeping)
	}

	// Drop the TriMesh floor to Y = -3.0 via UpdateVertices.
	dropped := make([]physics3d.Vec3, len(verts))
	for i, v := range verts {
		dropped[i] = physics3d.Vec3{X: v.X, Y: -3.0, Z: v.Z}
	}
	if err := tm.UpdateVertices(dropped); err != nil {
		t.Fatalf("UpdateVertices: %v", err)
	}

	if bottom.Sleeping || top.Sleeping {
		t.Fatalf("UpdateVertices + Refit should wake sleeping stack on floor: bottom.Sleeping=%v top.Sleeping=%v", bottom.Sleeping, top.Sleeping)
	}
	if !distant.Sleeping {
		t.Fatal("UpdateVertices + Refit woke unrelated distant sleeping body")
	}

	// Step forward and confirm stack falls onto the dropped floor at Y = -3.
	for range 120 {
		w.Step(dt)
	}
	if !(bottom.Pos.Y <= -2.0) || !(bottom.Pos.Y >= -2.7) {
		t.Fatalf("bottom box did not settle on dropped floor at Y=-3: Pos.Y=%v", bottom.Pos.Y)
	}
	if !(top.Pos.Y <= -1.0) || !(top.Pos.Y >= -1.7) {
		t.Fatalf("top box did not follow bottom box onto dropped floor: Pos.Y=%v", top.Pos.Y)
	}
	if !distant.Sleeping {
		t.Fatal("distant sleeping body should remain asleep throughout")
	}
}

func TestTriMeshUpdateVerticesValidationAndEdgeCases(t *testing.T) {
	// 1. Nil collider.
	var nilTM *physics3d.TriMeshCollider
	if err := nilTM.UpdateVertices(nil); err == nil {
		t.Fatal("expected error calling UpdateVertices on nil TriMeshCollider")
	}
	nilTM.Refit() // must not panic

	// 2. Empty mesh.
	empty := physics3d.NewTriMeshCollider(nil, nil)
	if err := empty.UpdateVertices(nil); err != nil {
		t.Fatalf("empty.UpdateVertices(nil) = %v, want nil", err)
	}
	if err := empty.UpdateVertices([]physics3d.Vec3{{X: 1}}); err == nil {
		t.Fatal("empty.UpdateVertices(non-empty) should fail")
	}

	// 3. Wrong vertex count and non-finite coordinates must reject without mutating.
	verts := []physics3d.Vec3{
		{X: -2, Y: 0, Z: -2},
		{X: 2, Y: 0, Z: -2},
		{X: 2, Y: 0, Z: 2},
		{X: -2, Y: 0, Z: 2},
	}
	indices := []uint32{0, 2, 1, 0, 3, 2}
	tm := physics3d.NewTriMeshCollider(verts, indices)
	origTris := append([]physics3d.Triangle(nil), tm.Triangles...)
	origBounds := tm.Bounds

	if err := tm.UpdateVertices(verts[:3]); err == nil {
		t.Fatal("expected error for wrong vertex count")
	}
	if tm.Bounds != origBounds || len(tm.Triangles) != len(origTris) || tm.Triangles[0] != origTris[0] {
		t.Fatal("wrong vertex count mutated TriMeshCollider")
	}

	for _, badVal := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		badVerts := append([]physics3d.Vec3(nil), verts...)
		badVerts[0].Y = 99 // valid mutation before bad vertex must not be applied
		badVerts[3].X = badVal
		if err := tm.UpdateVertices(badVerts); err == nil {
			t.Fatalf("expected error for non-finite vertex %v", badVal)
		}
		if tm.Bounds != origBounds || tm.Triangles[0] != origTris[0] || tm.Triangles[1] != origTris[1] {
			t.Fatalf("non-finite vertex %v mutated TriMeshCollider before rejecting", badVal)
		}
	}

	// 4. Single-leaf BVH (<= 4 triangles) attached to multiple worlds + RemoveTriMesh cleanup.
	w1 := physics3d.NewWorld()
	w2 := physics3d.NewWorld()
	w1.AddTriMesh(tm)
	w2.AddTriMesh(tm)

	b1 := w1.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{Y: 0.52}, 1))
	b2 := w2.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{Y: 0.52}, 1))
	const dt = time.Second / 60
	for range 240 {
		w1.Step(dt)
		w2.Step(dt)
		if b1.Sleeping && b2.Sleeping {
			break
		}
	}
	if !b1.Sleeping || !b2.Sleeping {
		t.Fatalf("expected both world spheres to sleep: b1=%v b2=%v", b1.Sleeping, b2.Sleeping)
	}

	// Move mesh cleanly to Y = -2; both worlds must update broadphase and wake their sphere.
	moved := make([]physics3d.Vec3, len(verts))
	for i, v := range verts {
		moved[i] = physics3d.Vec3{X: v.X + 10, Y: -2, Z: v.Z}
	}
	if err := tm.UpdateVertices(moved); err != nil {
		t.Fatalf("UpdateVertices on multi-world mesh: %v", err)
	}
	if b1.Sleeping || b2.Sleeping {
		t.Fatalf("expected both attached worlds to wake: b1=%v b2=%v", b1.Sleeping, b2.Sleeping)
	}
	// Raycast at new X = 10 must hit in both worlds.
	for wi, w := range []*physics3d.World{w1, w2} {
		h, ok := w.RaycastFirst(physics3d.Vec3{X: 10, Y: 5, Z: 0}, physics3d.Vec3{X: 10, Y: -5, Z: 0})
		if !ok || h.TriMesh != tm || !(math.Abs(float64(h.Point.Y-(-2))) <= 1e-4) {
			t.Fatalf("world[%d] raycast after refit: ok=%v hit=%+v", wi, ok, h)
		}
	}

	// Remove from w1, let w2 settle, then refit again: w2 still wakes & updates, w1 no longer hits tm.
	if !w1.RemoveTriMesh(tm.ID) {
		t.Fatal("w1.RemoveTriMesh returned false")
	}
	if _, ok := w1.RaycastFirst(physics3d.Vec3{X: 10, Y: 5, Z: 0}, physics3d.Vec3{X: 10, Y: -5, Z: 0}); ok {
		t.Fatal("w1 still hit removed TriMesh")
	}
	for range 240 {
		w2.Step(dt)
		if b2.Sleeping {
			break
		}
	}
	movedAgain := make([]physics3d.Vec3, len(verts))
	for i, v := range verts {
		movedAgain[i] = physics3d.Vec3{X: v.X - 10, Y: 1, Z: v.Z}
	}
	if err := tm.UpdateVertices(movedAgain); err != nil {
		t.Fatalf("second UpdateVertices: %v", err)
	}
	h2, ok := w2.RaycastFirst(physics3d.Vec3{X: -10, Y: 5, Z: 0}, physics3d.Vec3{X: -10, Y: -5, Z: 0})
	if !ok || h2.TriMesh != tm || !(math.Abs(float64(h2.Point.Y-1)) <= 1e-4) {
		t.Fatalf("w2 raycast after second refit: ok=%v hit=%+v", ok, h2)
	}
}

func buildGridMesh(nx, nz int, spacing float32, deform func(ix, iz int, x, z float32) physics3d.Vec3) ([]physics3d.Vec3, []uint32, []uint16) {
	verts := make([]physics3d.Vec3, 0, (nx+1)*(nz+1))
	for iz := 0; iz <= nz; iz++ {
		for ix := 0; ix <= nx; ix++ {
			x := float32(ix-nx/2) * spacing
			z := float32(iz-nz/2) * spacing
			verts = append(verts, deform(ix, iz, x, z))
		}
	}
	indices := make([]uint32, 0, nx*nz*6)
	triMats := make([]uint16, 0, nx*nz*2)
	stride := nx + 1
	for iz := 0; iz < nz; iz++ {
		for ix := 0; ix < nx; ix++ {
			v00 := uint32(iz*stride + ix)
			v10 := v00 + 1
			v01 := v00 + uint32(stride)
			v11 := v01 + 1
			indices = append(indices, v00, v01, v11, v00, v11, v10)
			mat := uint16((ix + iz) % 3)
			triMats = append(triMats, mat, mat)
		}
	}
	return verts, indices, triMats
}

func TestTriMeshRefitMatchesFreshBVHAcrossQueriesAndDynamics(t *testing.T) {
	const nx, nz = 6, 6
	mats := []*physics3d.PhysicsMaterial{
		{Friction: 0.9, Restitution: 0.0},
		{Friction: 0.3, Restitution: 0.4},
		{Friction: 0.05, Restitution: 0.7},
	}

	initVerts, indices, triMats := buildGridMesh(nx, nz, 1.5, func(ix, iz int, x, z float32) physics3d.Vec3 {
		return physics3d.Vec3{X: x, Y: 0, Z: z}
	})
	refitTM := physics3d.NewTriMeshCollider(initVerts, indices)
	refitTM.Materials = mats
	refitTM.TriangleMaterials = triMats

	wRefit := physics3d.NewWorld()
	wRefit.AddTriMesh(refitTM)

	deformations := []func(ix, iz int, x, z float32) physics3d.Vec3{
		// 1. Wave + elevation shift.
		func(ix, iz int, x, z float32) physics3d.Vec3 {
			y := float32(math.Sin(float64(x)*0.7)*0.8 + math.Cos(float64(z)*0.5)*0.6)
			return physics3d.Vec3{X: x, Y: y, Z: z}
		},
		// 2. Large translation + non-uniform stretch (forces broadphase AABB move).
		func(ix, iz int, x, z float32) physics3d.Vec3 {
			y := float32(0.15*float64(ix*ix-iz) - 2.0)
			return physics3d.Vec3{X: x*1.8 + 12.0, Y: y, Z: z*0.7 - 5.0}
		},
		// 3. Shrink back into a compact bowl near the origin.
		func(ix, iz int, x, z float32) physics3d.Vec3 {
			r2 := float64(x*x + z*z)
			return physics3d.Vec3{X: x * 0.6, Y: float32(r2 * 0.04), Z: z * 0.6}
		},
	}

	// Deterministic LCG for randomized parity tests.
	seed := uint64(0x5eed12349abcdef1)
	nextF := func() float32 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return float32((seed>>33)&0x7fffffff) / float32(0x7fffffff)
	}
	rangeF := func(lo, hi float32) float32 {
		return lo + (hi-lo)*nextF()
	}

	for di, deform := range deformations {
		newVerts, _, _ := buildGridMesh(nx, nz, 1.5, deform)
		if err := refitTM.UpdateVertices(newVerts); err != nil {
			t.Fatalf("deform[%d] UpdateVertices: %v", di, err)
		}

		freshTM := physics3d.NewTriMeshCollider(newVerts, indices)
		freshTM.Materials = mats
		freshTM.TriangleMaterials = triMats
		wFresh := physics3d.NewWorld()
		wFresh.AddTriMesh(freshTM)

		// Tight world bounds must match.
		bMinR, bMaxR := refitTM.Bounds.Min(), refitTM.Bounds.Max()
		bMinF, bMaxF := freshTM.Bounds.Min(), freshTM.Bounds.Max()
		if !(bMinR.Sub(bMinF).Len() <= 1e-4) || !(bMaxR.Sub(bMaxF).Len() <= 1e-4) {
			t.Fatalf("deform[%d] Bounds mismatch: refit=[%v,%v] fresh=[%v,%v]", di, bMinR, bMaxR, bMinF, bMaxF)
		}

		// 120 randomized Raycasts.
		for ri := range 120 {
			from := physics3d.Vec3{
				X: rangeF(bMinF.X-3, bMaxF.X+3),
				Y: rangeF(bMaxF.Y+2, bMaxF.Y+8),
				Z: rangeF(bMinF.Z-3, bMaxF.Z+3),
			}
			to := physics3d.Vec3{
				X: rangeF(bMinF.X-2, bMaxF.X+2),
				Y: rangeF(bMinF.Y-6, bMinF.Y-1),
				Z: rangeF(bMinF.Z-2, bMaxF.Z+2),
			}
			hR, okR := wRefit.RaycastFirst(from, to)
			hF, okF := wFresh.RaycastFirst(from, to)
			if okR != okF {
				t.Fatalf("deform[%d] ray[%d] hit mismatch: refit=%v fresh=%v", di, ri, okR, okF)
			}
			if okR {
				if !(math.Abs(float64(hR.Distance-hF.Distance)) <= 1e-4) ||
					!(hR.Point.Sub(hF.Point).Len() <= 1e-4) ||
					!(hR.Normal.Sub(hF.Normal).Len() <= 1e-4) ||
					hR.MaterialIndex != hF.MaterialIndex {
					t.Fatalf("deform[%d] ray[%d] mismatch:\nrefit=%+v\nfresh=%+v", di, ri, hR, hF)
				}
			}
		}

		// 60 randomized ShapeCasts (spheres and boxes).
		for si := range 60 {
			from := physics3d.Vec3{
				X: rangeF(bMinF.X-1, bMaxF.X+1),
				Y: bMaxF.Y + 4,
				Z: rangeF(bMinF.Z-1, bMaxF.Z+1),
			}
			delta := physics3d.Vec3{X: rangeF(-1, 1), Y: -10, Z: rangeF(-1, 1)}
			var sh physics3d.Shape
			if si%2 == 0 {
				sh = physics3d.SphereShape(physics3d.Sphere{Radius: 0.35})
			} else {
				sh = physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}})
			}
			hR, okR := wRefit.ShapeCast(sh, from, physics3d.QuatIdentity(), delta)
			hF, okF := wFresh.ShapeCast(sh, from, physics3d.QuatIdentity(), delta)
			if okR != okF {
				t.Fatalf("deform[%d] shapecast[%d] hit mismatch: refit=%v fresh=%v", di, si, okR, okF)
			}
			if okR {
				if !(math.Abs(float64(hR.T-hF.T)) <= 1e-4) ||
					!(hR.Point.Sub(hF.Point).Len() <= 1e-3) ||
					hR.MaterialIndex != hF.MaterialIndex {
					t.Fatalf("deform[%d] shapecast[%d] mismatch:\nrefit=%+v\nfresh=%+v", di, si, hR, hF)
				}
			}
		}

		// 60 randomized ClosestPoint queries.
		for ci := range 60 {
			p := physics3d.Vec3{
				X: rangeF(bMinF.X-2, bMaxF.X+2),
				Y: rangeF(bMinF.Y-2, bMaxF.Y+3),
				Z: rangeF(bMinF.Z-2, bMaxF.Z+2),
			}
			cR, okR := wRefit.ClosestPoint(p, 20)
			cF, okF := wFresh.ClosestPoint(p, 20)
			if okR != okF {
				t.Fatalf("deform[%d] closest[%d] hit mismatch: refit=%v fresh=%v", di, ci, okR, okF)
			}
			if okR {
				if !(math.Abs(float64(cR.Distance-cF.Distance)) <= 1e-4) ||
					cR.TriangleIndex != cF.TriangleIndex ||
					cR.MaterialIndex != cF.MaterialIndex ||
					!(cR.Point.Sub(cF.Point).Len() <= 1e-4) {
					t.Fatalf("deform[%d] closest[%d] mismatch:\nrefit=%+v\nfresh=%+v", di, ci, cR, cF)
				}
			}
		}

		// Rigid-body drop & slide parity on the final bowl deformation.
		if di == len(deformations)-1 {
			spawn := func(w *physics3d.World) []*physics3d.Body {
				var out []*physics3d.Body
				for k := range 4 {
					b := physics3d.NewDynamicBody(
						physics3d.SphereShape(physics3d.Sphere{Radius: 0.35}),
						physics3d.Vec3{X: float32(k-1) * 0.9, Y: bMaxF.Y + 1.5, Z: float32(k%2)*0.8 - 0.4},
						1.0,
					)
					b.Vel = physics3d.Vec3{X: 0.5, Z: -0.3}
					out = append(out, w.AddBody(b))
				}
				return out
			}
			bodiesR := spawn(wRefit)
			bodiesF := spawn(wFresh)
			const dt = time.Second / 60
			for range 90 {
				wRefit.Step(dt)
				wFresh.Step(dt)
			}
			for i := range bodiesR {
				if bodiesR[i].Pos != bodiesF[i].Pos || bodiesR[i].Vel != bodiesF[i].Vel {
					t.Fatalf("body[%d] diverged after refit vs fresh BVH: refit=(pos=%v vel=%v) fresh=(pos=%v vel=%v)",
						i, bodiesR[i].Pos, bodiesR[i].Vel, bodiesF[i].Pos, bodiesF[i].Vel)
				}
			}
			if wRefit.Checksum() != wFresh.Checksum() {
				t.Fatalf("bit-exact Checksum mismatch between refit and fresh BVH worlds: refit=%#016x fresh=%#016x",
					wRefit.Checksum(), wFresh.Checksum())
			}
		}
	}
}

func TestSoftWorldPerTriangleAndPerCellMaterials(t *testing.T) {
	asphalt := &physics3d.PhysicsMaterial{Friction: 0.95, Restitution: 0.0}
	ice := &physics3d.PhysicsMaterial{Friction: 0.01, Restitution: 0.85}

	runTriMesh := func(x float32) (posZ, maxBounceY float32) {
		w := physics3d.NewWorld()
		tm, _, _ := buildSplitFloorTriMesh(0)
		tm.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
		tm.TriangleMaterials = []uint16{0, 0, 1, 1}
		w.AddTriMesh(tm)

		sw := physics3d.NewSoftWorld()
		sw.World = w
		sw.Damping = 0
		slideIdx := sw.AddParticle(physics3d.Particle{
			Pos:      physics3d.Vec3{X: x, Y: 0.25, Z: 0},
			Vel:      physics3d.Vec3{Z: 8},
			InvMass:  1,
			Radius:   0.25,
			Friction: 0.9,
		})
		dropIdx := sw.AddParticle(physics3d.Particle{
			Pos:     physics3d.Vec3{X: x, Y: 4.0, Z: 5},
			InvMass: 1,
			Radius:  0.25,
		})
		const dt = time.Second / 60
		hitFloor := false
		for range 90 {
			sw.Step(dt)
			y := sw.Particles[dropIdx].Pos.Y
			if y <= 0.35 {
				hitFloor = true
			}
			if hitFloor && y > maxBounceY {
				maxBounceY = y
			}
		}
		return sw.Particles[slideIdx].Pos.Z, maxBounceY
	}
	asphZ, asphBounce := runTriMesh(-6)
	iceZ, iceBounce := runTriMesh(6)
	if !(iceZ > asphZ+2.0) {
		t.Fatalf("XPBD TriMesh ice particle should slide farther than asphalt: ice.Z=%v asph.Z=%v", iceZ, asphZ)
	}
	if !(iceBounce > asphBounce+0.8) {
		t.Fatalf("XPBD TriMesh high-restitution region should bounce higher: ice=%v asph=%v", iceBounce, asphBounce)
	}

	runHeightfield := func(x float32) (posZ, maxBounceY float32) {
		const cols, rows = 17, 17
		hf := physics3d.NewHeightfieldCollider(cols, rows, 4, physics3d.Vec3{X: -32, Y: 0, Z: -8}, make([]float32, cols*rows))
		hf.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
		hf.CellMaterials = make([]uint16, (cols-1)*(rows-1))
		for cz := 0; cz < rows-1; cz++ {
			for cx := 0; cx < cols-1; cx++ {
				if cx >= 8 {
					hf.CellMaterials[cz*(cols-1)+cx] = 1
				}
			}
		}
		w := physics3d.NewWorld()
		w.AddHeightfield(hf)

		sw := physics3d.NewSoftWorld()
		sw.World = w
		sw.Damping = 0
		slideIdx := sw.AddParticle(physics3d.Particle{
			Pos:      physics3d.Vec3{X: x, Y: 0.25, Z: 0},
			Vel:      physics3d.Vec3{Z: 8},
			InvMass:  1,
			Radius:   0.25,
			Friction: 0.9,
		})
		dropIdx := sw.AddParticle(physics3d.Particle{
			Pos:     physics3d.Vec3{X: x, Y: 4.0, Z: 5},
			InvMass: 1,
			Radius:  0.25,
		})
		const dt = time.Second / 60
		hitFloor := false
		for range 90 {
			sw.Step(dt)
			y := sw.Particles[dropIdx].Pos.Y
			if y <= 0.35 {
				hitFloor = true
			}
			if hitFloor && y > maxBounceY {
				maxBounceY = y
			}
		}
		return sw.Particles[slideIdx].Pos.Z, maxBounceY
	}
	hfAsphZ, hfAsphBounce := runHeightfield(-10)
	hfIceZ, hfIceBounce := runHeightfield(10)
	if !(hfIceZ > hfAsphZ+2.0) {
		t.Fatalf("XPBD Heightfield ice particle should slide farther than asphalt: ice.Z=%v asph.Z=%v", hfIceZ, hfAsphZ)
	}
	if !(hfIceBounce > hfAsphBounce+0.8) {
		t.Fatalf("XPBD Heightfield high-restitution cell should bounce higher: ice=%v asph=%v", hfIceBounce, hfAsphBounce)
	}
}

func TestTriMeshSnapshotRollbackTopologyNilSlotsV6AndDuplicateID(t *testing.T) {
	asphalt := &physics3d.PhysicsMaterial{Friction: 0.9, Restitution: 0.0}
	ice := &physics3d.PhysicsMaterial{Friction: 0.02, Restitution: 0.5}

	tm, verts, _ := buildSplitFloorTriMesh(0)
	// Include a nil slot in Materials to verify -1 MaterialIndices round-trip.
	tm.Materials = []*physics3d.PhysicsMaterial{asphalt, nil, ice}
	tm.TriangleMaterials = []uint16{0, 1, 2, 2}

	w := physics3d.NewWorld()
	w.AddTriMesh(tm)
	box := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 6, Y: 0.55, Z: 5},
		1.0,
	))

	const dt = time.Second / 60
	for range 240 {
		w.Step(dt)
		if box.Sleeping {
			break
		}
	}
	if !box.Sleeping {
		t.Fatal("box did not settle to sleep before snapshot")
	}

	snap := w.Save()
	snapChecksum := w.Checksum()

	// (a) Verify nil slot persisted as -1 and survives JSON round-trip.
	if len(snap.TriMeshes) != 1 || len(snap.TriMeshes[0].MaterialIndices) != 3 || snap.TriMeshes[0].MaterialIndices[1] != -1 {
		t.Fatalf("unexpected TriMeshSnapshot.MaterialIndices: %+v", snap.TriMeshes)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// (b) Deform tm via UpdateVertices, then perform in-place rollback Restore:
	// caller's tm pointer must be preserved in place, attached to w, restored to Y=0,
	// and still accept subsequent UpdateVertices calls!
	dropped := make([]physics3d.Vec3, len(verts))
	for i, v := range verts {
		dropped[i] = physics3d.Vec3{X: v.X, Y: -3, Z: v.Z}
	}
	if err := tm.UpdateVertices(dropped); err != nil {
		t.Fatalf("UpdateVertices drop: %v", err)
	}
	for range 20 {
		w.Step(dt)
	}
	if err := w.Restore(decoded); err != nil {
		t.Fatalf("rollback Restore: %v", err)
	}
	if w.TriMeshes()[0] != tm {
		t.Fatal("in-place rollback Restore replaced caller *TriMeshCollider pointer")
	}
	if w.Checksum() != snapChecksum {
		t.Fatalf("rollback Checksum = %#016x, want %#016x", w.Checksum(), snapChecksum)
	}
	if tm.Materials[1] != nil || tm.Materials[0] == nil || tm.Materials[2] == nil {
		t.Fatalf("nil slot in Materials not preserved on Restore: %+v", tm.Materials)
	}
	if err := tm.UpdateVertices(dropped); err != nil {
		t.Fatalf("UpdateVertices after rollback Restore failed: %v", err)
	}
	if box.Sleeping {
		t.Fatal("UpdateVertices after rollback Restore should still wake sleeping body on w")
	}

	// (c) & (d) Fresh-world Restore preserves indexed topology, supports UpdateVertices + Refit waking sleepers,
	// and produces bit-exact Checksum parity with the original refitted world.
	fresh := physics3d.NewWorld()
	if err := fresh.Restore(decoded); err != nil {
		t.Fatalf("fresh Restore: %v", err)
	}
	if fresh.Checksum() != snapChecksum {
		t.Fatalf("fresh Restore Checksum = %#016x, want %#016x", fresh.Checksum(), snapChecksum)
	}
	freshTM := fresh.TriMeshes()[0]
	if freshTM.Materials[1] != nil {
		t.Fatal("fresh Restore lost nil slot in Materials")
	}
	freshBox := fresh.Bodies()[0]
	if !freshBox.Sleeping {
		t.Fatal("expected restored freshBox to start sleeping")
	}
	if err := freshTM.UpdateVertices(dropped); err != nil {
		t.Fatalf("UpdateVertices on fresh-restored TriMesh failed: %v", err)
	}
	if freshBox.Sleeping {
		t.Fatal("UpdateVertices on fresh-restored TriMesh must wake sleeping body")
	}
	for range 60 {
		w.Step(dt)
		fresh.Step(dt)
	}
	if w.Checksum() != fresh.Checksum() {
		t.Fatalf("post-UpdateVertices Checksum diverged between rollback and fresh-restored worlds: w=%#016x fresh=%#016x",
			w.Checksum(), fresh.Checksum())
	}

	// (e) Restoring a v6 snapshot into v7 works seamlessly.
	v6 := decoded
	v6.Version = 6
	v6.TriMeshes = append([]physics3d.TriMeshSnapshot(nil), decoded.TriMeshes...)
	v6.TriMeshes[0].VertexCount = 0
	v6.TriMeshes[0].Indices = nil
	v6.TriMeshes[0].MaterialIndices = nil
	v6.TriMeshes[0].TriangleMaterials = nil
	wV6 := physics3d.NewWorld()
	if err := wV6.Restore(v6); err != nil {
		t.Fatalf("v6 Restore failed: %v", err)
	}
	if len(wV6.TriMeshes()) != 1 || len(wV6.TriMeshes()[0].Triangles) != 4 {
		t.Fatalf("v6 Restore lost triangles: %+v", wV6.TriMeshes())
	}

	// (f) Duplicate collider IDs in a snapshot must not alias the same pointer.
	dupSnap := decoded
	dupSnap.TriMeshes = []physics3d.TriMeshSnapshot{decoded.TriMeshes[0], decoded.TriMeshes[0]}
	dupSnap.TriMeshes[1].Tag = "second"
	wDup := physics3d.NewWorld()
	wDup.AddTriMesh(physics3d.NewTriMeshCollider(verts, []uint32{0, 3, 4, 0, 4, 1, 1, 4, 5, 1, 5, 2}))
	if err := wDup.Restore(dupSnap); err != nil {
		t.Fatalf("dupSnap Restore: %v", err)
	}
	if len(wDup.TriMeshes()) != 2 || wDup.TriMeshes()[0] == wDup.TriMeshes()[1] {
		t.Fatal("duplicate TriMesh ID in snapshot aliased the same *TriMeshCollider pointer")
	}

	// (g) Validation rejects corrupt VertexCount / Indices without mutating world.
	badNegVC := decoded
	badNegVC.TriMeshes = append([]physics3d.TriMeshSnapshot(nil), decoded.TriMeshes...)
	badNegVC.TriMeshes[0].VertexCount = -1
	if err := physics3d.NewWorld().Restore(badNegVC); err == nil {
		t.Fatal("expected Restore to reject negative VertexCount")
	}
	badIdxLen := decoded
	badIdxLen.TriMeshes = append([]physics3d.TriMeshSnapshot(nil), decoded.TriMeshes...)
	badIdxLen.TriMeshes[0].Indices = []uint32{0, 1}
	if err := physics3d.NewWorld().Restore(badIdxLen); err == nil {
		t.Fatal("expected Restore to reject mismatched Indices length")
	}
	badIdxRange := decoded
	badIdxRange.TriMeshes = append([]physics3d.TriMeshSnapshot(nil), decoded.TriMeshes...)
	badIdxRange.TriMeshes[0].Indices = append([]uint32(nil), decoded.TriMeshes[0].Indices...)
	badIdxRange.TriMeshes[0].Indices[0] = uint32(decoded.TriMeshes[0].VertexCount)
	if err := physics3d.NewWorld().Restore(badIdxRange); err == nil {
		t.Fatal("expected Restore to reject out-of-range vertex index")
	}
}

func TestTriMeshRefitExpandsIntoSleeperAndDegenerateTriangleCollapse(t *testing.T) {
	// 1. Translating/expanding a TriMesh INTO a sleeping body wakes it.
	verts := []physics3d.Vec3{
		{X: 20, Y: 0, Z: -2},
		{X: 24, Y: 0, Z: -2},
		{X: 24, Y: 0, Z: 2},
		{X: 20, Y: 0, Z: 2},
	}
	indices := []uint32{0, 2, 1, 0, 3, 2}
	tm := physics3d.NewTriMeshCollider(verts, indices)

	w := physics3d.NewWorld()
	w.AddTriMesh(tm)
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}),
		physics3d.Vec3{Y: -0.5},
	))
	sleeper := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 0, Y: 0.55, Z: 0},
		1.0,
	))

	const dt = time.Second / 60
	for range 240 {
		w.Step(dt)
		if sleeper.Sleeping {
			break
		}
	}
	if !sleeper.Sleeping {
		t.Fatal("sleeper did not settle")
	}

	// Move mesh from X=[20,24] directly into X=[-2,2], Y=0.5 overlapping sleeper.
	movedIn := []physics3d.Vec3{
		{X: -2, Y: 0.5, Z: -2},
		{X: 2, Y: 0.5, Z: -2},
		{X: 2, Y: 0.5, Z: 2},
		{X: -2, Y: 0.5, Z: 2},
	}
	if err := tm.UpdateVertices(movedIn); err != nil {
		t.Fatalf("UpdateVertices move-in: %v", err)
	}
	if sleeper.Sleeping {
		t.Fatal("TriMesh expanding/translating into sleeping body must wake it")
	}

	// 2. Collapsing triangles to zero area (degenerate normal) must not produce NaN or panic.
	collapsed := []physics3d.Vec3{
		{X: 0, Y: 0.5, Z: 0},
		{X: 0, Y: 0.5, Z: 0},
		{X: 0, Y: 0.5, Z: 0},
		{X: 0, Y: 0.5, Z: 0},
	}
	if err := tm.UpdateVertices(collapsed); err != nil {
		t.Fatalf("UpdateVertices collapse: %v", err)
	}
	_, _ = w.RaycastFirst(physics3d.Vec3{Y: 5}, physics3d.Vec3{Y: -5})
	_, _ = w.ShapeCast(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{Y: 5}, physics3d.QuatIdentity(), physics3d.Vec3{Y: -10})
	_, _ = w.ClosestPoint(physics3d.Vec3{Y: 2}, 10)
	for range 10 {
		w.Step(dt)
	}
	if math.IsNaN(float64(sleeper.Pos.Y)) || math.IsInf(float64(sleeper.Pos.Y), 0) {
		t.Fatalf("degenerate collapsed triangle produced non-finite body pose: %v", sleeper.Pos)
	}
}

func TestPerTriangleMaterialsAcrossAdditionalShapes(t *testing.T) {
	asphalt := &physics3d.PhysicsMaterial{Friction: 0.95, Restitution: 0.0}
	ice := &physics3d.PhysicsMaterial{Friction: 0.02, Restitution: 0.0}

	hull, err := physics3d.NewConvexHull([]physics3d.Vec3{
		{X: -0.4, Y: -0.4, Z: -0.4}, {X: 0.4, Y: -0.4, Z: -0.4},
		{X: 0.4, Y: -0.4, Z: 0.4}, {X: -0.4, Y: -0.4, Z: 0.4},
		{X: -0.3, Y: 0.4, Z: -0.3}, {X: 0.3, Y: 0.4, Z: -0.3},
		{X: 0.3, Y: 0.4, Z: 0.3}, {X: -0.3, Y: 0.4, Z: 0.3},
	}, 0)
	if err != nil {
		t.Fatalf("NewConvexHull: %v", err)
	}

	shapes := []struct {
		name  string
		shape physics3d.Shape
		y     float32
	}{
		{"capsule", physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.3, 1.0)), 0.55},
		{"cylinder", physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.35, 0.8)), 0.45},
		{"convex_hull", physics3d.ConvexHullShape(hull.Recentered()), 0.45},
		{"compound", physics3d.CompoundShape(
			physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.25, Z: 0.4}}), Offset: physics3d.Vec3{Y: 0.25}, Mass: 1},
			physics3d.CompoundChild{Shape: physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), Offset: physics3d.Vec3{Y: 0.75}, Mass: 0.5},
		), 0.05},
	}

	const dt = time.Second / 60
	for _, tc := range shapes {
		t.Run(tc.name, func(t *testing.T) {
			w := physics3d.NewWorld()
			tm, _, _ := buildSplitFloorTriMesh(0)
			tm.Materials = []*physics3d.PhysicsMaterial{asphalt, ice}
			tm.TriangleMaterials = []uint16{0, 0, 1, 1}
			w.AddTriMesh(tm)

			spawn := func(x float32) *physics3d.Body {
				b := physics3d.NewDynamicBody(tc.shape, physics3d.Vec3{X: x, Y: tc.y, Z: 0}, 1.0)
				b.LockRotation = true
				b.Friction = 0.8
				b.LinearDamping = 0
				b.Vel = physics3d.Vec3{Z: 10}
				return w.AddBody(b)
			}
			asphBody := spawn(-6)
			iceBody := spawn(6)

			for range 90 {
				w.Step(dt)
			}
			if !(iceBody.Pos.Z > asphBody.Pos.Z+2.5) {
				t.Fatalf("%s: ice body should slide significantly farther than asphalt body: ice.Z=%v asph.Z=%v",
					tc.name, iceBody.Pos.Z, asphBody.Pos.Z)
			}
		})
	}
}
