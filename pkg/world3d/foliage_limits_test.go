package world3d_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// coastHeightmap is 32 m square: flat sea floor at -2 m, a slope up to a flat 0 m shore, then a hill rising to 6 m, all exactly representable.
func coastHeightmap() *world3d.Heightmap {
	hm := world3d.NewHeightmap(33, 33, 1, 1)
	for r := range hm.Rows {
		for c := range hm.Cols {
			var h float32
			switch {
			case c <= 10:
				h = -2
			case c <= 14:
				h = -2 + float32(c-10)*0.5
			case c <= 20:
				h = 0
			default:
				h = float32(c-20) * 0.5
			}
			hm.Heights[r*hm.Cols+c] = h
		}
	}
	return hm
}

// foliagePositions returns the pivots of every instance in f, in its stored order.
func foliagePositions(t *testing.T, f *world3d.FoliageField) []math3d.Vec3 {
	t.Helper()
	view := math3d.LookAt(math3d.Vec3{X: 50, Y: 200, Z: 50}, math3d.Vec3{X: 50, Y: 0, Z: 50}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	proj := math3d.Ortho(-120, 120, -120, 120, 1, 400)
	frustum := math3d.FrustumFromMat4(proj.Mul(view))
	vis := f.CollectVisible(math3d.Vec3{X: 50, Y: 1, Z: 50}, frustum, world3d.QualityProfile{DensityScale: 1, FadeStartRatio: 1}, nil)
	if len(vis) != f.TotalCount() {
		t.Fatalf("collected %d of %d instances", len(vis), f.TotalCount())
	}
	out := make([]math3d.Vec3, len(vis))
	for i, inst := range vis {
		out[i] = math3d.Vec3{X: inst.Transform[12], Y: inst.Transform[13], Z: inst.Transform[14]}
	}
	return out
}

func keepPositions(all []math3d.Vec3, keep func(math3d.Vec3) bool) []math3d.Vec3 {
	var out []math3d.Vec3
	for _, p := range all {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

func samePositions(t *testing.T, name string, got, want []math3d.Vec3) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d instances, want %d", name, len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: instance %d at %v, want %v", name, i, got[i], want[i])
		}
	}
}

func TestScatterLimitsAtZeroAreBounds(t *testing.T) {
	hm := coastHeightmap()
	base := world3d.FoliageLayer{Density: 2, Seed: 11}
	all := foliagePositions(t, world3d.Scatter(hm, base, math3d.AABB{}))
	if len(keepPositions(all, func(p math3d.Vec3) bool { return p.Y > 1 })) == 0 || len(keepPositions(all, func(p math3d.Vec3) bool { return p.Y < -1 })) == 0 {
		t.Fatalf("omitted limits should place instances on the hill and the sea floor")
	}

	below := base
	below.MaxHeight = new(float32(0))
	want := keepPositions(all, func(p math3d.Vec3) bool { return p.Y <= 0 })
	if len(want) == 0 || len(want) == len(all) {
		t.Fatalf("fixture places %d of %d instances at or below 0, want some but not all", len(want), len(all))
	}
	samePositions(t, "maxHeight 0", foliagePositions(t, world3d.Scatter(hm, below, math3d.AABB{})), want)

	shore := base
	shore.MinHeight, shore.MaxHeight = new(float32(0)), new(float32(0))
	want = keepPositions(all, func(p math3d.Vec3) bool { return p.Y == 0 })
	if len(want) == 0 {
		t.Fatal("fixture places no instance on the 0 m shore")
	}
	samePositions(t, "minHeight 0, maxHeight 0", foliagePositions(t, world3d.Scatter(hm, shore, math3d.AABB{})), want)

	flat := base
	flat.MaxSlopeDeg = new(float32(0))
	want = keepPositions(all, func(p math3d.Vec3) bool { return hm.NormalAt(p.X, p.Z).Y >= 1-1e-6 })
	if len(want) == 0 || len(want) == len(all) {
		t.Fatalf("fixture places %d of %d instances on flat ground, want some but not all", len(want), len(all))
	}
	samePositions(t, "maxSlopeDeg 0", foliagePositions(t, world3d.Scatter(hm, flat, math3d.AABB{})), want)

	open := base
	open.MinSlopeDeg = new(float32(0))
	samePositions(t, "minSlopeDeg 0", foliagePositions(t, world3d.Scatter(hm, open, math3d.AABB{})), all)
}

func TestFoliageDocLimitsAtZero(t *testing.T) {
	src := []byte(`version: 1
layers:
  - name: shore
    mesh: m.glb
    density: 2
    minHeight: 0
    maxHeight: 0
    seed: 11
  - name: flat
    mesh: m.glb
    density: 2
    maxSlopeDeg: 0
    seed: 11
  - name: open
    mesh: m.glb
    density: 2
    seed: 11
`)
	doc, err := world3d.ParseFoliage(src)
	if err != nil {
		t.Fatal(err)
	}
	hm := coastHeightmap()
	fields, err := doc.ScatterAll(hm, math3d.AABB{}, world3d.FoliageBuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	all := foliagePositions(t, fields[2])
	samePositions(t, "shore", foliagePositions(t, fields[0]), keepPositions(all, func(p math3d.Vec3) bool { return p.Y == 0 }))
	samePositions(t, "flat", foliagePositions(t, fields[1]), keepPositions(all, func(p math3d.Vec3) bool { return hm.NormalAt(p.X, p.Z).Y >= 1-1e-6 }))
	if fields[0].TotalCount() >= fields[2].TotalCount() || fields[1].TotalCount() >= fields[2].TotalCount() {
		t.Fatalf("explicit 0 limits placed %d and %d of %d instances", fields[0].TotalCount(), fields[1].TotalCount(), fields[2].TotalCount())
	}

	// An explicit 0 survives FoliageLayerToDoc and encoding.
	doc.Layers[0] = world3d.FoliageLayerToDoc(fields[0].Layer, "m.glb", "", "")
	doc.Layers[1] = world3d.FoliageLayerToDoc(fields[1].Layer, "m.glb", "", "")
	out, err := world3d.EncodeFoliage(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"minHeight: 0\n", "maxHeight: 0\n", "maxSlopeDeg: 0\n"} {
		if !bytes.Contains(out, []byte(line)) {
			t.Errorf("encoded foliage lacks %q:\n%s", line, out)
		}
	}
	if bytes.Contains(out, []byte("minSlopeDeg")) {
		t.Errorf("encoded foliage writes an omitted minSlopeDeg:\n%s", out)
	}
}

func TestFoliageCandidatesMatchScatter(t *testing.T) {
	hm := world3d.NewHeightmap(97, 97, 1, 1)
	for i := range hm.Heights {
		hm.Heights[i] = float32(i%97) * 0.05
	}
	dm := world3d.NewDensityMap(4, 4)
	for i := range dm.Data {
		dm.Data[i] = float32(i%4) / 3
	}
	layer := world3d.FoliageLayer{Density: 0.5, MinScale: 0.5, MaxScale: 2, DensityMap: dm, Seed: 3}

	field := world3d.Scatter(hm, layer, math3d.AABB{})
	cands := world3d.FoliageCandidates(hm, layer, math3d.AABB{})
	got := make([]math3d.Vec3, len(cands))
	for i, c := range cands {
		y, _ := hm.HeightAt(c.X, c.Z)
		got[i] = math3d.Vec3{X: c.X, Y: y, Z: c.Z}
	}
	samePositions(t, "candidates", got, foliagePositions(t, field))

	inside := func(c world3d.FoliageCandidate) bool { return c.X >= 40 && c.X < 56 && c.Z >= 40 && c.Z < 56 }
	clipped := world3d.FoliageCandidates(hm, layer, math3d.AABB{Min: math3d.Vec3{X: 40, Z: 40}, Max: math3d.Vec3{X: 56, Z: 56}})
	if len(clipped) >= len(cands) {
		t.Fatalf("clipped run drew %d candidates, want fewer than the full %d", len(clipped), len(cands))
	}
	var want, have []world3d.FoliageCandidate
	for _, c := range cands {
		if inside(c) {
			want = append(want, c)
		}
	}
	for _, c := range clipped {
		if inside(c) {
			have = append(have, c)
		}
	}
	if len(want) == 0 || len(have) != len(want) {
		t.Fatalf("clipped run has %d candidates inside the clip, want %d", len(have), len(want))
	}
	for i := range want {
		if have[i] != want[i] {
			t.Fatalf("clipped candidate %d = %+v, want %+v", i, have[i], want[i])
		}
	}
}
