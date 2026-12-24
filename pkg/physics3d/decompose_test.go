package physics3d_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func appendBoxMesh(pos []math3d.Vec3, idx []uint32, mn, mx math3d.Vec3) ([]math3d.Vec3, []uint32) {
	base := uint32(len(pos))
	pos = append(pos,
		math3d.Vec3{X: mn.X, Y: mn.Y, Z: mn.Z}, // 0
		math3d.Vec3{X: mx.X, Y: mn.Y, Z: mn.Z}, // 1
		math3d.Vec3{X: mx.X, Y: mx.Y, Z: mn.Z}, // 2
		math3d.Vec3{X: mn.X, Y: mx.Y, Z: mn.Z}, // 3
		math3d.Vec3{X: mn.X, Y: mn.Y, Z: mx.Z}, // 4
		math3d.Vec3{X: mx.X, Y: mn.Y, Z: mx.Z}, // 5
		math3d.Vec3{X: mx.X, Y: mx.Y, Z: mx.Z}, // 6
		math3d.Vec3{X: mn.X, Y: mx.Y, Z: mx.Z}, // 7
	)
	quads := [][6]uint32{
		{4, 5, 6, 4, 6, 7}, // +Z
		{1, 0, 3, 1, 3, 2}, // -Z
		{5, 1, 2, 5, 2, 6}, // +X
		{0, 4, 7, 0, 7, 3}, // -X
		{7, 6, 2, 7, 2, 3}, // +Y
		{0, 1, 5, 0, 5, 4}, // -Y
	}
	for _, q := range quads {
		for _, k := range q {
			idx = append(idx, base+k)
		}
	}
	return pos, idx
}

// makeLBracketMesh builds an L-shaped bracket occupying [0,2]x[0,0.5]x[0,1]
// union [0,0.5]x[0,2]x[0,1], leaving [0.5,2]x[0.5,2]x[0,1] open.
func makeLBracketMesh() ([]math3d.Vec3, []uint32) {
	pos, idx := appendBoxMesh(nil, nil, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 2.0, Y: 0.5, Z: 1.0})
	return appendBoxMesh(pos, idx, math3d.Vec3{X: 0, Y: 0.5, Z: 0}, math3d.Vec3{X: 0.5, Y: 2.0, Z: 1.0})
}

// makeArchwayMesh builds an archway with two pillars [-2,-1]x[0,2] and [1,2]x[0,2]
// and a lintel [-2,2]x[2,3] (depth [-0.5, 0.5]), leaving (-1, 1)x[0, 2] open.
func makeArchwayMesh() ([]math3d.Vec3, []uint32) {
	pos, idx := appendBoxMesh(nil, nil, math3d.Vec3{X: -2, Y: 0, Z: -0.5}, math3d.Vec3{X: -1, Y: 2, Z: 0.5})
	pos, idx = appendBoxMesh(pos, idx, math3d.Vec3{X: 1, Y: 0, Z: -0.5}, math3d.Vec3{X: 2, Y: 2, Z: 0.5})
	return appendBoxMesh(pos, idx, math3d.Vec3{X: -2, Y: 2, Z: -0.5}, math3d.Vec3{X: 2, Y: 3, Z: 0.5})
}

// makeHollowBowlMesh builds a closed watertight hollow cylindrical bowl open at +Y:
// outer radius R, inner radius r, total height H, floor thickness floorH.
func makeHollowBowlMesh(outerR, innerR, height, floorH float32, segs int) ([]math3d.Vec3, []uint32) {
	// Ring 0: bottom outer (y=0, outerR)
	// Ring 1: top outer    (y=height, outerR)
	// Ring 2: top inner    (y=height, innerR)
	// Ring 3: floor inner  (y=floorH, innerR)
	var pos []math3d.Vec3
	var idx []uint32
	ringY := [4]float32{0, height, height, floorH}
	ringR := [4]float32{outerR, outerR, innerR, innerR}
	for r := range 4 {
		for i := range segs {
			ang := 2 * math.Pi * float64(i) / float64(segs)
			pos = append(pos, math3d.Vec3{
				X: ringR[r] * float32(math.Cos(ang)),
				Y: ringY[r],
				Z: ringR[r] * float32(math.Sin(ang)),
			})
		}
	}
	botCenter := uint32(len(pos))
	pos = append(pos, math3d.Vec3{Y: 0})
	floorCenter := uint32(len(pos))
	pos = append(pos, math3d.Vec3{Y: floorH})

	ring := func(r, i int) uint32 { return uint32(r*segs + (i % segs)) }
	for i := range segs {
		// Outer wall (ring 0 -> ring 1)
		a, b, c, d := ring(0, i), ring(0, i+1), ring(1, i+1), ring(1, i)
		idx = append(idx, a, c, b, a, d, c)
		// Top rim (ring 1 -> ring 2)
		a, b, c, d = ring(1, i), ring(1, i+1), ring(2, i+1), ring(2, i)
		idx = append(idx, a, c, b, a, d, c)
		// Inner wall (ring 2 -> ring 3)
		a, b, c, d = ring(2, i), ring(2, i+1), ring(3, i+1), ring(3, i)
		idx = append(idx, a, c, b, a, d, c)
		// Inner floor (floorCenter + ring 3)
		idx = append(idx, floorCenter, ring(3, i+1), ring(3, i))
		// Outer bottom (botCenter + ring 0)
		idx = append(idx, botCenter, ring(0, i), ring(0, i+1))
	}
	return pos, idx
}

func TestDecomposeMeshLBracketAdmitsBodyIntoConcaveCorner(t *testing.T) {
	pos, idx := makeLBracketMesh()
	opts := physics3d.DecomposeOptions{MaxHulls: 8, MaxVerticesPerHull: 32, Resolution: 24}

	hulls, err := physics3d.DecomposeMesh(pos, idx, opts)
	if err != nil {
		t.Fatalf("DecomposeMesh L-bracket: %v", err)
	}
	if len(hulls) < 2 || len(hulls) > opts.MaxHulls {
		t.Fatalf("L-bracket hull count = %d, want in [2, %d]", len(hulls), opts.MaxHulls)
	}
	for i, h := range hulls {
		if h.NumVertices() > opts.MaxVerticesPerHull {
			t.Errorf("hull %d has %d vertices, want <= %d", i, h.NumVertices(), opts.MaxVerticesPerHull)
		}
	}

	single, err := physics3d.ConvexHullFromMesh(pos, idx, 32)
	if err != nil {
		t.Fatal(err)
	}
	comp, err := physics3d.CompoundFromMesh(pos, idx, opts)
	if err != nil {
		t.Fatal(err)
	}

	// Probe sphere inside the concave corner: single hull seals it, decomposed compound admits it.
	cavitySphere := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 1.25, Y: 1.25, Z: 0.5}, Radius: 0.35})
	if !physics3d.TestShapes(physics3d.ConvexHullShape(single), cavitySphere).Hit {
		t.Fatal("sanity check: single convex hull should seal L-bracket corner")
	}
	if c := physics3d.TestShapes(comp, cavitySphere); c.Hit {
		t.Fatalf("decomposed L-bracket sealed concave corner: %+v", c)
	}

	// Dynamic ball dropped into the concave corner lands on the lower arm (Y=0.5 + r=0.25 => Y~0.75).
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(comp, physics3d.Vec3{}))
	ball := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 1.3, Y: 1.5, Z: 0.5}, 1.0))
	for range 90 {
		w.Step(time.Second / 60)
	}
	if !(ball.Pos.Y >= 0.65) || !(ball.Pos.Y <= 0.90) {
		t.Fatalf("ball resting in L-bracket corner Y = %v, want ~0.75", ball.Pos.Y)
	}
}

func TestDecomposeMeshArchwayAdmitsBodyThroughOpening(t *testing.T) {
	pos, idx := makeArchwayMesh()
	opts := physics3d.DecomposeOptions{MaxHulls: 8, MaxVerticesPerHull: 32, Resolution: 24}

	hulls, err := physics3d.DecomposeMesh(pos, idx, opts)
	if err != nil {
		t.Fatalf("DecomposeMesh archway: %v", err)
	}
	if len(hulls) < 3 || len(hulls) > opts.MaxHulls {
		t.Fatalf("archway hull count = %d, want in [3, %d]", len(hulls), opts.MaxHulls)
	}
	comp, err := physics3d.CompoundFromMesh(pos, idx, opts)
	if err != nil {
		t.Fatal(err)
	}

	// Opening probe at (0, 1.0, 0) with r=0.5 must fit freely.
	openingProbe := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 0, Y: 1.0, Z: 0}, Radius: 0.5})
	if c := physics3d.TestShapes(comp, openingProbe); c.Hit {
		t.Fatalf("decomposed archway sealed opening: %+v", c)
	}

	// Dynamic ball launched through the archway opening passes straight through to Z > 2,
	// while a ball aimed at the left pillar bounces back (Z < 0).
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}
	w.AddBody(physics3d.NewStaticBody(comp, physics3d.Vec3{}))
	through := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 0, Y: 1.0, Z: -2.0}, 1.0))
	through.Vel = physics3d.Vec3{Z: 6.0}
	blocked := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -1.5, Y: 1.0, Z: -2.0}, 1.0))
	blocked.Vel = physics3d.Vec3{Z: 6.0}
	blocked.Restitution = 0.8
	for range 60 {
		w.Step(time.Second / 60)
	}
	if !(through.Pos.Z >= 2.0) {
		t.Fatalf("ball through archway Z = %v, want > 2.0", through.Pos.Z)
	}
	if !(blocked.Pos.Z <= -0.5) {
		t.Fatalf("ball hitting archway pillar Z = %v, want < -0.5 (blocked)", blocked.Pos.Z)
	}
}

func TestDecomposeMeshHollowBowlAdmitsAndHoldsBall(t *testing.T) {
	pos, idx := makeHollowBowlMesh(1.5, 1.1, 1.4, 0.3, 24)
	opts := physics3d.DecomposeOptions{MaxHulls: 16, MaxVerticesPerHull: 32, Resolution: 24}

	hulls, err := physics3d.DecomposeMesh(pos, idx, opts)
	if err != nil {
		t.Fatalf("DecomposeMesh hollow bowl: %v", err)
	}
	if len(hulls) < 4 || len(hulls) > opts.MaxHulls {
		t.Fatalf("hollow bowl hull count = %d, want in [4, %d]", len(hulls), opts.MaxHulls)
	}
	comp, err := physics3d.CompoundFromMesh(pos, idx, opts)
	if err != nil {
		t.Fatal(err)
	}

	// Single hull seals the bowl interior; decomposed compound leaves it open.
	single, err := physics3d.ConvexHullFromMesh(pos, idx, 32)
	if err != nil {
		t.Fatal(err)
	}
	innerProbe := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{Y: 0.9}, Radius: 0.35})
	if !physics3d.TestShapes(physics3d.ConvexHullShape(single), innerProbe).Hit {
		t.Fatal("sanity check: single convex hull should seal hollow bowl cavity")
	}
	if c := physics3d.TestShapes(comp, innerProbe); c.Hit {
		t.Fatalf("decomposed hollow bowl sealed cavity: %+v", c)
	}

	// Drop a dynamic ball from above the bowl: it must fall inside the rim (Y < 1.0)
	// and come to rest on the inner floor (Y ~ floorH + r = 0.3 + 0.25 = 0.55).
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(comp, physics3d.Vec3{}))
	ball := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 0.1, Y: 2.2, Z: -0.05}, 1.0))
	for range 120 {
		w.Step(time.Second / 60)
	}
	if !(ball.Pos.Y >= 0.40) || !(ball.Pos.Y <= 0.85) {
		t.Fatalf("ball dropped into hollow bowl Y = %v, want in [0.40, 0.85] (inside cavity resting on floor)", ball.Pos.Y)
	}
	if horiz := float32(math.Hypot(float64(ball.Pos.X), float64(ball.Pos.Z))); !(horiz <= 0.9) {
		t.Fatalf("ball escaped hollow bowl walls: radial dist = %v", horiz)
	}
}

func TestDecomposeMeshConvexFastPathAndDeterminism(t *testing.T) {
	// Convex box should return 1 exact hull.
	boxPos, boxIdx := appendBoxMesh(nil, nil, math3d.Vec3{X: -1, Y: -1, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1})
	boxHulls, err := physics3d.DecomposeMesh(boxPos, boxIdx, physics3d.DecomposeOptions{})
	if err != nil {
		t.Fatalf("DecomposeMesh box: %v", err)
	}
	if len(boxHulls) != 1 {
		t.Fatalf("convex box decomposed into %d hulls, want 1", len(boxHulls))
	}
	if !approxF32(boxHulls[0].Volume(), 8.0, 1e-4) {
		t.Fatalf("box hull volume = %v, want 8.0", boxHulls[0].Volume())
	}

	// Determinism: two independent decompositions + dynamic simulation + Snapshot/Restore.
	pos, idx := makeLBracketMesh()
	opts := physics3d.DecomposeOptions{MaxHulls: 8, MaxVerticesPerHull: 24, Resolution: 20}
	c1, err := physics3d.CompoundFromMesh(pos, idx, opts)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := physics3d.CompoundFromMesh(pos, idx, opts)
	if err != nil {
		t.Fatal(err)
	}
	m1 := physics3d.ComputeCompoundMassProperties(c1.Children, 5.0)
	m2 := physics3d.ComputeCompoundMassProperties(c2.Children, 5.0)
	if m1 != m2 {
		t.Fatalf("non-deterministic mass properties: %+v != %+v", m1, m2)
	}

	simWorld := func(comp physics3d.Shape) *physics3d.World {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5}))
		w.AddBody(physics3d.NewDynamicBody(comp, physics3d.Vec3{Y: 2.0}, 5.0))
		return w
	}
	w1 := simWorld(c1)
	w2 := simWorld(c2)
	dt := time.Second / 60
	for range 30 {
		w1.Step(dt)
		w2.Step(dt)
	}
	if w1.Checksum() != w2.Checksum() {
		t.Fatalf("world checksum mismatch across identical decompositions: %#x != %#x", w1.Checksum(), w2.Checksum())
	}

	// Snapshot/Restore JSON round-trip determinism.
	raw, err := json.Marshal(w1.Save())
	if err != nil {
		t.Fatal(err)
	}
	var snap physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	wRestored := physics3d.NewWorld()
	if err := wRestored.Restore(snap); err != nil {
		t.Fatal(err)
	}
	for range 45 {
		w1.Step(dt)
		wRestored.Step(dt)
	}
	if w1.Checksum() != wRestored.Checksum() {
		t.Fatalf("restored decomposed world checksum = %#x, want %#x", wRestored.Checksum(), w1.Checksum())
	}
}

func TestDecomposeMeshOptionsAndErrors(t *testing.T) {
	pos, idx := makeArchwayMesh()

	// MaxHulls == 1 returns single hull.
	one, err := physics3d.DecomposeMesh(pos, idx, physics3d.DecomposeOptions{MaxHulls: 1})
	if err != nil || len(one) != 1 {
		t.Fatalf("MaxHulls=1 => (%d hulls, %v), want 1", len(one), err)
	}

	// Non-indexed mesh works identically.
	nonIndexed := make([]math3d.Vec3, len(idx))
	for i, ix := range idx {
		nonIndexed[i] = pos[ix]
	}
	niHulls, err := physics3d.DecomposeMesh(nonIndexed, nil, physics3d.DecomposeOptions{MaxHulls: 6})
	if err != nil || len(niHulls) < 2 {
		t.Fatalf("non-indexed archway => (%d hulls, %v), want >= 2", len(niHulls), err)
	}

	// Error cases.
	if _, err := physics3d.DecomposeMesh(nil, nil, physics3d.DecomposeOptions{}); !errors.Is(err, physics3d.ErrDegenerateHull) {
		t.Fatalf("empty positions err = %v, want ErrDegenerateHull", err)
	}
	if _, err := physics3d.DecomposeMesh(pos, []uint32{0, 1}, physics3d.DecomposeOptions{}); err == nil {
		t.Fatal("non-multiple-of-3 indices succeeded")
	}
	if _, err := physics3d.DecomposeMesh(pos, []uint32{0, 1, 9999}, physics3d.DecomposeOptions{}); err == nil {
		t.Fatal("out-of-range index succeeded")
	}
	if _, err := physics3d.DecomposeMesh(pos, []uint32{0, 1, 1 << 31}, physics3d.DecomposeOptions{}); err == nil {
		t.Fatal("high-bit uint32 index succeeded")
	}
	if _, err := physics3d.DecomposeMesh(pos, []uint32{0, 1, ^uint32(0)}, physics3d.DecomposeOptions{}); err == nil {
		t.Fatal("max uint32 index succeeded")
	}
	badPos := []math3d.Vec3{{X: float32(math.NaN())}, {X: 1}, {Y: 1}, {Z: 1}}
	if _, err := physics3d.DecomposeMesh(badPos, []uint32{0, 1, 2}, physics3d.DecomposeOptions{}); !errors.Is(err, physics3d.ErrDegenerateHull) {
		t.Fatalf("NaN position err = %v, want ErrDegenerateHull", err)
	}
	flatPos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}}
	if _, err := physics3d.DecomposeMesh(flatPos, []uint32{0, 1, 2, 0, 2, 3}, physics3d.DecomposeOptions{}); !errors.Is(err, physics3d.ErrDegenerateHull) {
		t.Fatalf("coplanar mesh err = %v, want ErrDegenerateHull", err)
	}
}

func TestDecomposeMeshExtremeOptionsIslandsAndTightCaps(t *testing.T) {
	// Extreme/invalid DecomposeOptions clamp cleanly without panicking or OOM.
	lPos, lIdx := makeLBracketMesh()
	extremeOpts := physics3d.DecomposeOptions{
		MaxHulls:           9999,
		MaxVerticesPerHull: 9999,
		Resolution:         9999,
		Concavity:          float32(math.NaN()),
		MinVolumeRatio:     -1,
	}
	hulls, err := physics3d.DecomposeMesh(lPos, lIdx, extremeOpts)
	if err != nil {
		t.Fatalf("DecomposeMesh extreme opts: %v", err)
	}
	if len(hulls) < 2 || len(hulls) > 64 {
		t.Fatalf("extreme opts hull count = %d, want in [2, 64]", len(hulls))
	}

	// Disconnected multi-island mesh splits cleanly with open gap between islands.
	iPos, iIdx := appendBoxMesh(nil, nil, math3d.Vec3{X: -3, Y: 0, Z: 0}, math3d.Vec3{X: -1, Y: 1, Z: 1})
	iPos, iIdx = appendBoxMesh(iPos, iIdx, math3d.Vec3{X: 1, Y: 0, Z: 0}, math3d.Vec3{X: 3, Y: 1, Z: 1})
	islandComp, err := physics3d.CompoundFromMesh(iPos, iIdx, physics3d.DecomposeOptions{MaxHulls: 8, Resolution: 24})
	if err != nil {
		t.Fatalf("CompoundFromMesh disconnected islands: %v", err)
	}
	if len(islandComp.Children) < 2 {
		t.Fatalf("disconnected islands child count = %d, want >= 2", len(islandComp.Children))
	}
	gapProbe := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 0, Y: 0.5, Z: 0.5}, Radius: 0.4})
	if c := physics3d.TestShapes(islandComp, gapProbe); c.Hit {
		t.Fatalf("disconnected islands sealed gap: %+v", c)
	}

	// Tight MaxHulls and MaxVerticesPerHull caps are respected strictly.
	archPos, archIdx := makeArchwayMesh()
	tightOpts := physics3d.DecomposeOptions{MaxHulls: 2, MaxVerticesPerHull: 8, Resolution: 20}
	tightHulls, err := physics3d.DecomposeMesh(archPos, archIdx, tightOpts)
	if err != nil {
		t.Fatalf("DecomposeMesh tight caps: %v", err)
	}
	if len(tightHulls) == 0 || len(tightHulls) > tightOpts.MaxHulls {
		t.Fatalf("tight caps hull count = %d, want in [1, %d]", len(tightHulls), tightOpts.MaxHulls)
	}
	for i, h := range tightHulls {
		if h.NumVertices() > tightOpts.MaxVerticesPerHull {
			t.Errorf("tight hull %d has %d vertices, want <= %d", i, h.NumVertices(), tightOpts.MaxVerticesPerHull)
		}
	}
}

func TestDecomposeMeshKeepsEveryPieceWhenHullBudgetRunsOut(t *testing.T) {
	// Five disjoint unit cubes with MaxHulls 2: the extra cubes must still be covered by a hull.
	var pos []math3d.Vec3
	var idx []uint32
	var centers []physics3d.Vec3
	for i := range 5 {
		x := float32(i) * 3
		pos, idx = appendBoxMesh(pos, idx, math3d.Vec3{X: x}, math3d.Vec3{X: x + 1, Y: 1, Z: 1})
		centers = append(centers, physics3d.Vec3{X: x + 0.5, Y: 0.5, Z: 0.5})
	}
	comp, err := physics3d.CompoundFromMesh(pos, idx, physics3d.DecomposeOptions{MaxHulls: 2})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(comp.Children); n != 2 {
		t.Fatalf("hull count = %d, want 2", n)
	}
	for i, c := range centers {
		probe := physics3d.SphereShape(physics3d.Sphere{Center: c, Radius: 0.05})
		if !physics3d.TestShapes(comp, probe).Hit {
			t.Errorf("cube %d center %v hits no hull", i, c)
		}
	}

	// A comb (base plus three teeth) split with MaxHulls 3: after the cut separates the teeth, every tooth must stay covered.
	pos, idx = appendBoxMesh(nil, nil, math3d.Vec3{}, math3d.Vec3{X: 5, Y: 1, Z: 1})
	var tips []physics3d.Vec3
	for i := range 3 {
		x := float32(i) * 2
		pos, idx = appendBoxMesh(pos, idx, math3d.Vec3{X: x, Y: 1}, math3d.Vec3{X: x + 1, Y: 4, Z: 1})
		tips = append(tips, physics3d.Vec3{X: x + 0.5, Y: 3.5, Z: 0.5})
	}
	comb, err := physics3d.CompoundFromMesh(pos, idx, physics3d.DecomposeOptions{MaxHulls: 3})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range tips {
		probe := physics3d.SphereShape(physics3d.Sphere{Center: c, Radius: 0.05})
		if !physics3d.TestShapes(comb, probe).Hit {
			t.Errorf("comb tooth %d tip %v hits no hull (%d hulls)", i, c, len(comb.Children))
		}
	}
}
