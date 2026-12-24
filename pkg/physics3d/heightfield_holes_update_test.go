package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestHeightfieldHolesRaycastShapeCastClosestPointAndOverlap(t *testing.T) {
	const (
		cols     = 9
		rows     = 9
		cellSize = float32(2.0)
	)
	heights := make([]float32, cols*rows)
	for i := range heights {
		heights[i] = 5.0
	}
	hf := physics3d.NewHeightfieldCollider(cols, rows, cellSize, physics3d.Vec3{}, heights)
	// Carve a 2x2 cave opening in cells (3,3), (4,3), (3,4), (4,4) -> world X,Z in [6, 10].
	for cz := 3; cz <= 4; cz++ {
		for cx := 3; cx <= 4; cx++ {
			hf.SetHole(cx, cz, true)
		}
	}
	if !hf.HasHoles() {
		t.Fatal("expected HasHoles() == true after carving holes")
	}
	// Out-of-bounds SetHole/IsHole must be safe no-ops.
	hf.SetHole(-1, 0, true)
	hf.SetHole(cols-1, 0, true)
	if hf.IsHole(-1, 0) || hf.IsHole(cols-1, 0) {
		t.Fatal("out-of-bounds IsHole returned true")
	}

	// HeightAt and NormalAt inside hole vs adjacent solid cell, plus NaN safety.
	if _, ok := hf.HeightAt(8.0, 8.0); ok {
		t.Fatal("HeightAt inside carved hole returned ok=true, want false")
	}
	if _, ok := hf.HeightAt(float32(math.NaN()), 4.0); ok {
		t.Fatal("HeightAt(NaN, 4) returned ok=true, want false")
	}
	if _, ok := hf.HeightAt(4.0, float32(math.NaN())); ok {
		t.Fatal("HeightAt(4, NaN) returned ok=true, want false")
	}
	if y, ok := hf.HeightAt(5.0, 8.0); !ok || !approx(y, 5.0, 1e-5) {
		t.Fatalf("HeightAt on adjacent solid cell = (%v, %v), want (5.0, true)", y, ok)
	}

	// Vertical ray straight through hole misses terrain.
	downHole := physics3d.Ray{
		Origin:  physics3d.Vec3{X: 8.0, Y: 12.0, Z: 8.0},
		Dir:     physics3d.Vec3{Y: -1},
		MaxDist: 30.0,
	}
	if hit, ok := hf.Raycast(downHole); ok {
		t.Fatalf("vertical ray through hole hit terrain unexpectedly: %+v", hit)
	}

	// Angled ray passes through the hole and hits solid terrain floor in a World beneath it.
	w := physics3d.NewWorld()
	w.AddHeightfield(hf)
	caveFloor := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{X: 8, Y: 0.0, Z: 8},
	))
	caveFloor.Tag = "cave_floor"

	hit, ok := w.RaycastFirst(physics3d.Vec3{X: 8, Y: 12, Z: 8}, physics3d.Vec3{X: 8, Y: -2, Z: 8})
	if !ok || hit.Body != caveFloor || !approx(hit.Point.Y, 0.5, 1e-3) {
		t.Fatalf("ray through hole hit (%+v, %v), want caveFloor at Y=0.5", hit, ok)
	}

	// Angled ray starting above hole and aimed into solid cell beyond hole hits heightfield.
	angledHit, angledOK := hf.Raycast(physics3d.Ray{
		Origin:  physics3d.Vec3{X: 8.0, Y: 7.0, Z: 8.0},
		Dir:     physics3d.Vec3{X: 4.0, Y: -3.0, Z: 0.0},
		MaxDist: 20.0,
	})
	if !angledOK || !(angledHit.Point.X >= 10.0-1e-3) || !approx(angledHit.Point.Y, 5.0, 1e-3) {
		t.Fatalf("angled ray past hole = (%+v, %v), want hit on solid terrain X>=10 Y=5", angledHit, angledOK)
	}

	// ShapeCast (sphere, capsule, box) straight through hole misses heightfield and hits caveFloor.
	probes := []struct {
		name  string
		shape physics3d.Shape
	}{
		{"sphere", physics3d.SphereShape(physics3d.Sphere{Radius: 0.4})},
		{"capsule", physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.35, 1.2))},
		{"box", physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}})},
	}
	for _, p := range probes {
		if h, hit := hf.ShapeCast(p.shape.Translated(physics3d.Vec3{X: 8, Y: 9, Z: 8}), physics3d.Vec3{Y: -8}); hit {
			t.Fatalf("hf.ShapeCast(%s) through hole hit unexpectedly: %+v", p.name, h)
		}
		wh, hit := w.ShapeCast(p.shape, physics3d.Vec3{X: 8, Y: 9, Z: 8}, physics3d.QuatIdentity(), physics3d.Vec3{Y: -10})
		if !hit || wh.Body != caveFloor {
			t.Fatalf("w.ShapeCast(%s) through hole = (%+v, %v), want caveFloor", p.name, wh, hit)
		}
		// Adjacent solid cell must hit heightfield.
		sh, sHit := hf.ShapeCast(p.shape.Translated(physics3d.Vec3{X: 4, Y: 9, Z: 4}), physics3d.Vec3{Y: -8})
		if !sHit || !(sh.Point.Y >= 4.9) {
			t.Fatalf("hf.ShapeCast(%s) onto solid cell = (%+v, %v), want hit at Y=5", p.name, sh, sHit)
		}
	}

	// TestShape and OverlapLayer inside hole report no heightfield contact.
	holeSphere := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 8, Y: 5, Z: 8}, Radius: 0.5})
	if c := hf.TestShape(holeSphere); c.Hit {
		t.Fatalf("TestShape inside carved hole hit unexpectedly: %+v", c)
	}
	if len(hf.CollectContacts(holeSphere, nil)) != 0 {
		t.Fatal("CollectContacts inside carved hole returned contacts")
	}
	for _, ov := range w.OverlapLayer(holeSphere, physics3d.LayerAll) {
		if ov.Heightfield == hf {
			t.Fatalf("OverlapLayer inside hole unexpectedly hit heightfield: %+v", ov)
		}
	}

	// ClosestPoint from center of 4x4m hole at Y=5.0 must land on rim (~2.0m away), not at distance 0!
	cp, ok := hf.ClosestPoint(physics3d.Vec3{X: 8, Y: 5, Z: 8}, 10)
	if !ok || !approx(cp.Distance, 2.0, 1e-3) {
		t.Fatalf("ClosestPoint at hole center = (%+v, %v), want distance ~2.0 to solid rim", cp, ok)
	}

	// All-hole heightfield returns no closest point.
	allHoles := make([]bool, (cols-1)*(rows-1))
	for i := range allHoles {
		allHoles[i] = true
	}
	hf.SetHoleMask(allHoles)
	if _, ok := hf.ClosestPoint(physics3d.Vec3{X: 8, Y: 5, Z: 8}, 50); ok {
		t.Fatal("all-hole Heightfield.ClosestPoint unexpectedly returned hit")
	}

	// HoleMask / ClearHoles round-trip.
	gotMask := hf.HoleMask()
	if len(gotMask) != (cols-1)*(rows-1) || !gotMask[0] || !gotMask[len(gotMask)-1] {
		t.Fatalf("HoleMask mismatch: len=%d", len(gotMask))
	}
	hf.ClearHoles()
	if hf.HasHoles() {
		t.Fatal("expected HasHoles() == false after ClearHoles")
	}
}

func TestHeightfieldHolesRigidBodyCharacterAndSoftBodyFallThrough(t *testing.T) {
	const (
		cols     = 9
		rows     = 9
		cellSize = float32(2.0)
	)
	heights := make([]float32, cols*rows)
	for i := range heights {
		heights[i] = 5.0
	}
	hf := physics3d.NewHeightfieldCollider(cols, rows, cellSize, physics3d.Vec3{}, heights)
	// Carve 2x2 hole in world X,Z in [6, 10].
	for cz := 3; cz <= 4; cz++ {
		for cx := 3; cx <= 4; cx++ {
			hf.SetHole(cx, cz, true)
		}
	}

	w := physics3d.NewWorld()
	w.AddHeightfield(hf)

	ballHole := w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
		physics3d.Vec3{X: 8.0, Y: 7.0, Z: 8.0},
		1.0,
	))
	ballSolid := w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
		physics3d.Vec3{X: 4.0, Y: 7.0, Z: 4.0},
		1.0,
	))

	ccHole := physics3d.NewCharacterController(physics3d.Vec3{X: 8.0, Y: 6.0, Z: 8.0}, 0.35, 1.6)
	ccSolid := physics3d.NewCharacterController(physics3d.Vec3{X: 4.0, Y: 6.0, Z: 4.0}, 0.35, 1.6)

	sw := physics3d.NewSoftWorld()
	sw.World = w
	pHole := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 8.0, Y: 6.5, Z: 8.0}, InvMass: 1.0, Radius: 0.2})
	pSolid := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 2.0, Y: 6.5, Z: 2.0}, InvMass: 1.0, Radius: 0.2})

	dt := time.Second / 60
	for range 120 {
		w.Step(dt)
		ccHole.Move(w, physics3d.Vec3{}, dt)
		ccSolid.Move(w, physics3d.Vec3{}, dt)
		sw.Step(dt)
	}

	if !(ballHole.Pos.Y <= 0.0) {
		t.Fatalf("dynamic body over carved hole did not fall through: Y=%v", ballHole.Pos.Y)
	}
	if !approx(ballSolid.Pos.Y, 5.4, 0.08) {
		t.Fatalf("dynamic body on solid terrain settled at Y=%v, want ~5.4", ballSolid.Pos.Y)
	}
	if !(ccHole.Pos.Y <= 0.0) || ccHole.Grounded {
		t.Fatalf("CharacterController over carved hole did not fall through: Y=%v grounded=%v", ccHole.Pos.Y, ccHole.Grounded)
	}
	if !ccSolid.Grounded || !approx(ccSolid.Pos.Y, 5.0, 0.08) {
		t.Fatalf("CharacterController on solid terrain: Y=%v grounded=%v, want ~5.0 grounded", ccSolid.Pos.Y, ccSolid.Grounded)
	}
	if !(sw.Particles[pHole].Pos.Y <= 0.0) {
		t.Fatalf("soft-body particle over carved hole did not fall through: Y=%v", sw.Particles[pHole].Pos.Y)
	}
	if !(sw.Particles[pSolid].Pos.Y >= 4.9) {
		t.Fatalf("soft-body particle on solid terrain fell through: Y=%v, want >= 4.9", sw.Particles[pSolid].Pos.Y)
	}
}

func TestHeightfieldDiagonalModesAndSnapshotRoundTrip(t *testing.T) {
	// Single non-planar saddle cell: (0,0)=0, (1,0)=4, (0,1)=4, (1,1)=0.
	// Anti-diagonal (1,0)-(0,1) ridge gives center (0.5, 0.5) height = 4.0.
	// Main-diagonal (0,0)-(1,1) valley gives center (0.5, 0.5) height = 0.0.
	heights := []float32{
		0, 4,
		4, 0,
	}
	hfAnti := physics3d.NewHeightfieldCollider(2, 2, 1.0, physics3d.Vec3{}, heights)
	if hfAnti.Diagonal != physics3d.HeightfieldDiagonalAnti {
		t.Fatalf("default Diagonal = %v, want HeightfieldDiagonalAnti", hfAnti.Diagonal)
	}
	hfMain := physics3d.NewHeightfieldCollider(2, 2, 1.0, physics3d.Vec3{}, heights)
	hfMain.Diagonal = physics3d.HeightfieldDiagonalMain

	yAnti, okA := hfAnti.HeightAt(0.5, 0.5)
	yMain, okM := hfMain.HeightAt(0.5, 0.5)
	if !okA || !approx(yAnti, 4.0, 1e-5) {
		t.Fatalf("HeightfieldDiagonalAnti center HeightAt = (%v, %v), want (4.0, true)", yAnti, okA)
	}
	if !okM || !approx(yMain, 0.0, 1e-5) {
		t.Fatalf("HeightfieldDiagonalMain center HeightAt = (%v, %v), want (0.0, true)", yMain, okM)
	}

	// Verify Raycast matches HeightAt across both diagonals at interior sample points.
	samples := [][2]float32{{0.25, 0.25}, {0.75, 0.75}, {0.25, 0.75}, {0.75, 0.25}, {0.5, 0.5}}
	for _, tc := range []struct {
		name string
		hf   *physics3d.HeightfieldCollider
	}{{"anti", hfAnti}, {"main", hfMain}} {
		for _, pt := range samples {
			wantY, ok := tc.hf.HeightAt(pt[0], pt[1])
			if !ok {
				t.Fatalf("%s: HeightAt(%v) failed", tc.name, pt)
			}
			hit, hitOK := tc.hf.Raycast(physics3d.Ray{
				Origin:  physics3d.Vec3{X: pt[0], Y: 10, Z: pt[1]},
				Dir:     physics3d.Vec3{Y: -1},
				MaxDist: 20,
			})
			if !hitOK || !approx(hit.Point.Y, wantY, 1e-4) {
				t.Fatalf("%s: Raycast(%v) = (%+v, %v), want Y=%v", tc.name, pt, hit, hitOK, wantY)
			}
		}
	}

	// Verify Snapshot Save/Restore and Checksum preserve Diagonal and Holes.
	w1 := physics3d.NewWorld()
	hf1 := physics3d.NewHeightfieldCollider(4, 4, 1.0, physics3d.Vec3{}, make([]float32, 16))
	hf1.Diagonal = physics3d.HeightfieldDiagonalMain
	hf1.SetHole(1, 1, true)
	hf1.SetHole(2, 0, true)
	w1.AddHeightfield(hf1)

	w2 := physics3d.NewWorld()
	hf2 := physics3d.NewHeightfieldCollider(4, 4, 1.0, physics3d.Vec3{}, make([]float32, 16))
	w2.AddHeightfield(hf2)

	if w1.Checksum() == w2.Checksum() {
		t.Fatal("Checksum failed to distinguish heightfield Diagonal/Holes")
	}

	snap := w1.Save()
	if snap.Version != physics3d.SnapshotVersion || physics3d.SnapshotVersion < 9 {
		t.Fatalf("SnapshotVersion = %d (const %d), want >= 9", snap.Version, physics3d.SnapshotVersion)
	}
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
		t.Fatalf("Restore: %v", err)
	}
	if fresh.Checksum() != w1.Checksum() {
		t.Fatalf("restored Checksum = %#x, want %#x", fresh.Checksum(), w1.Checksum())
	}
	restoredHF := fresh.Heightfields()[0]
	if restoredHF.Diagonal != physics3d.HeightfieldDiagonalMain || !restoredHF.IsHole(1, 1) || !restoredHF.IsHole(2, 0) || restoredHF.IsHole(0, 0) {
		t.Fatalf("restored heightfield Diagonal/Holes mismatch: diag=%v holes=%v", restoredHF.Diagonal, restoredHF.HoleMask())
	}

	// Restore must reject invalid HeightfieldDiagonal enum values.
	badSnap := decoded
	badSnap.Heightfields = append([]physics3d.HeightfieldSnapshot(nil), decoded.Heightfields...)
	badSnap.Heightfields[0].Diagonal = physics3d.HeightfieldDiagonal(99)
	if err := physics3d.NewWorld().Restore(badSnap); err == nil {
		t.Fatal("expected Restore to reject invalid HeightfieldSnapshot.Diagonal value 99")
	}
}

func TestHeightfieldUpdateRegionBoundsWakeAndCrater(t *testing.T) {
	const (
		cols     = 17
		rows     = 17
		cellSize = float32(2.0)
	)
	heights := make([]float32, cols*rows)
	for i := range heights {
		heights[i] = 5.0
	}
	hf := physics3d.NewHeightfieldCollider(cols, rows, cellSize, physics3d.Vec3{}, heights)
	w := physics3d.NewWorld()
	w.AddHeightfield(hf)

	// Box A rests above center (cells 7..8, world X,Z = 16.0).
	boxHole := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
		physics3d.Vec3{X: 16.0, Y: 5.45, Z: 16.0},
		1.0,
	))
	// Box B rests above (4, 4) -> world X,Z = 8.0 (will be lifted by raised mound).
	boxLift := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
		physics3d.Vec3{X: 8.0, Y: 5.45, Z: 8.0},
		1.0,
	))
	// Box C rests far away at (14, 14) -> world X,Z = 28.0 (must stay asleep!).
	boxFar := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
		physics3d.Vec3{X: 28.0, Y: 5.45, Z: 28.0},
		1.0,
	))

	dt := time.Second / 60
	for range 120 {
		w.Step(dt)
	}
	if !boxHole.Sleeping || !boxLift.Sleeping || !boxFar.Sleeping {
		t.Fatalf("expected all 3 resting boxes to sleep: hole=%v lift=%v far=%v", boxHole.Sleeping, boxLift.Sleeping, boxFar.Sleeping)
	}

	// 1. Carve hole directly under sleeping boxHole and call UpdateRegion in place.
	for cz := 7; cz <= 8; cz++ {
		for cx := 7; cx <= 8; cx++ {
			hf.SetHole(cx, cz, true)
		}
	}
	hf.UpdateRegion(7, 7, 9, 9)

	if boxHole.Sleeping {
		t.Fatal("UpdateRegion did not wake sleeping body over carved hole")
	}
	if !boxFar.Sleeping {
		t.Fatal("UpdateRegion woke distant sleeping body outside modified region")
	}

	for range 120 {
		w.Step(dt)
	}
	if !(boxHole.Pos.Y <= 0.0) {
		t.Fatalf("woken body did not fall through carved hole: Y=%v", boxHole.Pos.Y)
	}
	if !boxFar.Sleeping {
		t.Fatal("distant body should remain sleeping after hole carving")
	}

	// 2. Raise a plateau around (3..5, 3..5) by 0.5m (from 5.0 to 5.5) via UpdateRegionData
	// so it overlaps boxLift, expands bounds, and lifts sleeping boxLift onto Y~5.9.
	raise := make([]float32, 9)
	for i := range raise {
		raise[i] = 5.5
	}
	if err := hf.UpdateRegionData(3, 3, 5, 5, raise, nil); err != nil {
		t.Fatalf("UpdateRegionData raise: %v", err)
	}
	if !(hf.Bounds.Max().Y >= 5.5) {
		t.Fatalf("Bounds.Max().Y = %v after raising terrain, want >= 5.5", hf.Bounds.Max().Y)
	}
	if boxLift.Sleeping {
		t.Fatal("UpdateRegionData did not wake sleeping body on raised region")
	}
	if !boxFar.Sleeping {
		t.Fatal("UpdateRegionData woke distant sleeping body")
	}
	if hit, ok := w.RaycastFirst(physics3d.Vec3{X: 6.5, Y: 20, Z: 6.5}, physics3d.Vec3{X: 6.5, Y: 0, Z: 6.5}); !ok || hit.Heightfield != hf || !approx(hit.Point.Y, 5.5, 1e-3) {
		t.Fatalf("raycast on raised plateau = (%+v, %v), want Heightfield hit at Y=5.5", hit, ok)
	}
	for range 60 {
		w.Step(dt)
	}
	if !(boxLift.Pos.Y >= 5.8) {
		t.Fatalf("boxLift was not pushed onto raised plateau: Y=%v, want >= 5.8", boxLift.Pos.Y)
	}

	// Raise a tall peak at (1, 1) to 12.0, then lower both back to 5.0 -> Bounds.Max().Y expands then shrinks!
	if err := hf.UpdateRegionData(1, 1, 1, 1, []float32{12.0}, nil); err != nil {
		t.Fatalf("UpdateRegionData peak: %v", err)
	}
	if !(hf.Bounds.Max().Y >= 12.0) {
		t.Fatalf("Bounds.Max().Y = %v after raising peak, want >= 12.0", hf.Bounds.Max().Y)
	}
	if hit, ok := w.RaycastFirst(physics3d.Vec3{X: 2, Y: 20, Z: 2}, physics3d.Vec3{X: 2, Y: 0, Z: 2}); !ok || !approx(hit.Point.Y, 12.0, 1e-3) {
		t.Fatalf("raycast on peak = (%+v, %v), want Y=12.0", hit, ok)
	}

	// 3. Lower peak and plateau back down to 5.0 -> Bounds.Max().Y must shrink accurately!
	lower := make([]float32, 9)
	for i := range lower {
		lower[i] = 5.0
	}
	if err := hf.UpdateRegionData(1, 1, 1, 1, []float32{5.0}, nil); err != nil {
		t.Fatalf("UpdateRegionData lower peak: %v", err)
	}
	if err := hf.UpdateRegionData(3, 3, 5, 5, lower, nil); err != nil {
		t.Fatalf("UpdateRegionData lower plateau: %v", err)
	}
	if !(hf.Bounds.Max().Y <= 5.1) {
		t.Fatalf("Bounds.Max().Y = %v after lowering peak, want ~5.01", hf.Bounds.Max().Y)
	}

	// 4. Edge-case safety: inverted, out-of-range, clamped, and NaN/Inf regions.
	hf.UpdateRegion(8, 8, 2, 2)
	hf.UpdateRegion(-10, -10, -1, -1)
	hf.UpdateRegion(100, 100, 120, 120)
	hf.Heights[0] = float32(math.NaN())
	hf.Heights[1] = float32(math.Inf(1))
	hf.UpdateRegion(-2, -2, 2, 2)
	if math.IsNaN(float64(hf.Bounds.Min().Y)) || math.IsInf(float64(hf.Bounds.Max().Y), 0) {
		t.Fatalf("UpdateRegion left non-finite bounds after NaN/Inf sanitization: %+v", hf.Bounds)
	}

	// UpdateRegionData rejects NaN/Inf and bad slice lengths atomically without mutating hf.
	prevH := hf.Heights[0]
	if err := hf.UpdateRegionData(0, 0, 1, 1, []float32{1, float32(math.NaN()), 1, 1}, nil); err == nil {
		t.Fatal("expected UpdateRegionData to reject NaN height")
	}
	if hf.Heights[0] != prevH {
		t.Fatal("UpdateRegionData mutated hf on error")
	}
	if err := hf.UpdateRegionData(0, 0, 1, 1, []float32{1, 2}, nil); err == nil {
		t.Fatal("expected UpdateRegionData to reject mismatched heights length")
	}
	if err := hf.UpdateRegionData(0, 0, 1, 1, nil, []bool{true, false}); err == nil {
		t.Fatal("expected UpdateRegionData to reject mismatched holes length")
	}

	// 5. Removing heightfield detaches world cleanly (subsequent UpdateRegion does not wake bodies).
	for range 120 {
		w.Step(dt)
	}
	w.RemoveHeightfield(hf.ID)
	// Add a flat static floor so boxFar can go back to sleep after RemoveHeightfield wakes it.
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 50, Y: 0.5, Z: 50}}),
		physics3d.Vec3{X: 16, Y: 4.5, Z: 16},
	))
	for range 120 {
		w.Step(dt)
	}
	if !boxFar.Sleeping {
		t.Fatal("expected boxFar to sleep on replacement floor")
	}
	hf.UpdateRegion(0, 0, cols-1, rows-1)
	if !boxFar.Sleeping {
		t.Fatal("detached HeightfieldCollider.UpdateRegion should not wake bodies in removed World")
	}
}

func TestHeightfieldUpdateRegionLowerPlateauToCraterWakesSleepingBody(t *testing.T) {
	const (
		cols     = 17
		rows     = 17
		cellSize = float32(2.0)
	)
	heights := make([]float32, cols*rows)
	for i := range heights {
		heights[i] = 10.0 // flat high plateau at Y = 10.0
	}
	hf := physics3d.NewHeightfieldCollider(cols, rows, cellSize, physics3d.Vec3{}, heights)
	w := physics3d.NewWorld()
	w.AddHeightfield(hf)

	// Box resting on plateau center (8, 8) -> world X,Z = 16.0.
	boxCrater := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
		physics3d.Vec3{X: 16.0, Y: 10.45, Z: 16.0},
		1.0,
	))
	// Distant box resting at (14, 14) -> world X,Z = 28.0.
	boxFar := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
		physics3d.Vec3{X: 28.0, Y: 10.45, Z: 28.0},
		1.0,
	))

	dt := time.Second / 60
	for range 120 {
		w.Step(dt)
	}
	if !boxCrater.Sleeping || !boxFar.Sleeping {
		t.Fatalf("expected both plateau boxes to sleep: crater=%v far=%v", boxCrater.Sleeping, boxFar.Sleeping)
	}

	// Lower plateau vertices [7..9]x[7..9] into a crater at Y = 2.0 in place.
	// The wake box must span the union of old (10.0) and new (2.0) bounds so
	// the sleeping body sitting at Y = 10.4 wakes and drops into the crater.
	for r := 7; r <= 9; r++ {
		for c := 7; c <= 9; c++ {
			hf.Heights[r*cols+c] = 2.0
		}
	}
	hf.UpdateRegion(7, 7, 9, 9)

	if boxCrater.Sleeping {
		t.Fatal("UpdateRegion did not wake sleeping body above lowered crater")
	}
	if !boxFar.Sleeping {
		t.Fatal("UpdateRegion woke distant sleeping body outside crater")
	}
	if !(hf.Bounds.Min().Y <= 2.05) {
		t.Fatalf("Bounds.Min().Y = %v after carving crater to Y=2.0, want <= 2.0", hf.Bounds.Min().Y)
	}

	for range 120 {
		w.Step(dt)
	}
	if !(boxCrater.Pos.Y <= 3.0) {
		t.Fatalf("woken body did not drop into lowered crater: Y=%v, want ~2.4", boxCrater.Pos.Y)
	}
}
