package procgen_test

import (
	"flag"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
)

var updatePlacement = flag.Bool("update-placement", false, "rewrite testdata/village.points.txt from the current output")

func parsePlacementT(t *testing.T, src string) *procgen.Placement {
	t.Helper()
	p, err := procgen.ParsePlacement([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// pointsT runs p over a width by height area with no tilemap and fails the test on an error.
func pointsT(t *testing.T, p *procgen.Placement, width, height int) []procgen.PlacementPoint {
	t.Helper()
	pts, err := p.Points(procgen.PlacementInput{Width: width, Height: height})
	if err != nil {
		t.Fatal(err)
	}
	return pts
}

func byStep(points []procgen.PlacementPoint, step string) []procgen.PlacementPoint {
	var out []procgen.PlacementPoint
	for _, pt := range points {
		if pt.Step == step {
			out = append(out, pt)
		}
	}
	return out
}

func dist(a, b procgen.PlacementPoint) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

// formatPoints writes one line per point with each float's exact bits, so the golden file pins the output bit for bit.
func formatPoints(points []procgen.PlacementPoint) string {
	var b strings.Builder
	for _, pt := range points {
		fmt.Fprintf(&b, "%s %s x=%08x y=%08x rot=%08x scale=%08x # %.3f %.3f %.2f %.3f\n", pt.ID, pt.Prefab, math.Float32bits(pt.X), math.Float32bits(pt.Y), math.Float32bits(pt.Rotation), math.Float32bits(pt.Scale), pt.X, pt.Y, pt.Rotation, pt.Scale)
	}
	return b.String()
}

// TestPlacementPipelineGolden pins every point of the village fixture, which runs each sampler, filter, transform and a weighted spawn list. The test runs on amd64 and arm64 in CI, so a fused multiply-add or any other architecture-dependent rounding that moves a point fails it.
func TestPlacementPipelineGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/canonical/village.placement.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := procgen.ParsePlacement(data)
	if err != nil {
		t.Fatal(err)
	}
	got := formatPoints(pointsT(t, p, 40, 30))
	const golden = "testdata/village.points.txt"
	if *updatePlacement {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v; run with -update-placement to create it. Current output:\n%s", err, got)
	}
	if got != string(want) {
		t.Fatalf("village points changed; run with -update-placement if intended. Got:\n%s", got)
	}
	points := pointsT(t, p, 40, 30)
	for _, step := range []string{"scatter", "off-road", "wild"} {
		if n := len(byStep(points, step)); n != 0 {
			t.Errorf("step %s spawns nothing but returned %d points", step, n)
		}
	}
	for _, step := range []string{"road", "trees", "roadside-rocks"} {
		if len(byStep(points, step)) == 0 {
			t.Errorf("step %s returned no points", step)
		}
	}
}

func TestPlacementPoissonKeepsMinimumDistance(t *testing.T) {
	p := parsePlacementT(t, "version: 1\nseed: 3\nsteps:\n  - id: s\n    sampler: poisson\n    minDistance: 1.5\n    prefab: p\n")
	pts := pointsT(t, p, 30, 20)
	if len(pts) < 100 {
		t.Fatalf("poisson gave %d points over 30x20 at distance 1.5, want a filled area", len(pts))
	}
	for i, a := range pts {
		if !(a.X >= 0) || !(a.X < 30) || !(a.Y >= 0) || !(a.Y < 20) {
			t.Fatalf("point %v outside the area", a)
		}
		for _, b := range pts[i+1:] {
			if d := dist(a, b); !(d >= 1.5-1e-4) {
				t.Fatalf("points %v and %v are %v apart, want at least 1.5", a, b, d)
			}
		}
	}
	// Bridson's algorithm leaves no gap wider than twice the distance.
	for y := 0.5; y < 20; y++ {
		for x := 0.5; x < 30; x++ {
			probe := procgen.PlacementPoint{X: float32(x), Y: float32(y)}
			if !slices.ContainsFunc(pts, func(q procgen.PlacementPoint) bool { return dist(probe, q) <= 3 }) {
				t.Fatalf("no point within 3 of (%v, %v): the area is not filled", x, y)
			}
		}
	}
	for i := 1; i < len(pts); i++ {
		if a, b := pts[i-1], pts[i]; !(b.Y >= a.Y) || (b.Y == a.Y && !(b.X >= a.X)) {
			t.Fatalf("points not ordered by Y then X at %d: %v then %v", i, a, b)
		}
	}
}

func TestPlacementShapeSampler(t *testing.T) {
	p := parsePlacementT(t, `version: 1
seed: 9
steps:
  - id: s
    sampler: shape
    count: 40
    minDistance: 0.5
    shapes:
      - polygon: [[0, 0], [10, 0], [10, 10], [5, 3], [0, 10]]
      - circle: {x: 20, y: 5, radius: 2}
    prefab: p
`)
	pts := pointsT(t, p, 1, 1)
	if len(pts) != 40 {
		t.Fatalf("got %d points, want the count of 40", len(pts))
	}
	inCircle := 0
	for i, a := range pts {
		x, y := float64(a.X), float64(a.Y)
		circle := math.Hypot(x-20, y-5) <= 2+1e-4
		// The polygon is a square with a notch cut from its top edge down to (5, 3).
		notched := y > 3 && math.Abs(x-5) < (y-3)*5/7
		polygon := x >= 0 && x <= 10 && y >= 0 && y <= 10 && !notched
		if !circle && !polygon {
			t.Fatalf("point %v is outside both shapes", a)
		}
		if circle {
			inCircle++
		}
		for _, b := range pts[i+1:] {
			if !(dist(a, b) >= 0.5-1e-4) {
				t.Fatalf("points %v and %v are closer than 0.5", a, b)
			}
		}
	}
	if inCircle == 0 || inCircle == len(pts) {
		t.Fatalf("%d of %d points in the circle, want points in both shapes", inCircle, len(pts))
	}
}

func TestPlacementShapeSamplerStopsWhenFull(t *testing.T) {
	p := parsePlacementT(t, "version: 1\nsteps:\n  - id: s\n    sampler: shape\n    count: 500\n    minDistance: 1\n    shapes:\n      - circle: {x: 0, y: 0, radius: 2}\n    prefab: p\n")
	pts := pointsT(t, p, 0, 0)
	if len(pts) == 0 || len(pts) >= 500 {
		t.Fatalf("got %d points in a radius-2 circle at distance 1, want a few", len(pts))
	}
}

const filterBase = `version: 1
seed: 5
steps:
  - id: all
    sampler: grid
  - id: hub
    sampler: grid
    spacing: 20
`

func TestPlacementDensityFilter(t *testing.T) {
	full := parsePlacementT(t, filterBase+"  - id: d\n    filter: density\n    input: all\n    density: 1\n    prefab: p\n")
	if got := len(pointsT(t, full, 20, 20)); got != 400 {
		t.Fatalf("density 1 kept %d of 400 points", got)
	}
	half := parsePlacementT(t, filterBase+"  - id: d\n    filter: density\n    input: all\n    density: 0.5\n    prefab: p\n")
	if got := len(pointsT(t, half, 20, 20)); got < 160 || got > 240 {
		t.Fatalf("density 0.5 kept %d of 400 points, want about 200", got)
	}
	noisy := parsePlacementT(t, filterBase+"  - id: d\n    filter: density\n    input: all\n    density: 1\n    noiseFrequency: 0.15\n    prefab: p\n")
	got := pointsT(t, noisy, 20, 20)
	if len(got) == 0 || len(got) == 400 {
		t.Fatalf("noise kept %d of 400 points, want some", len(got))
	}
}

func TestPlacementDistanceToFilter(t *testing.T) {
	near := parsePlacementT(t, filterBase+"  - id: d\n    filter: distanceTo\n    input: all\n    to: hub\n    maxDistance: 2\n    prefab: p\n")
	// hub has one point at (0, 0); maxDistance 2 includes the boundary.
	want := [][2]float32{{0, 0}, {1, 0}, {2, 0}, {0, 1}, {1, 1}, {0, 2}}
	var got [][2]float32
	for _, pt := range pointsT(t, near, 10, 10) {
		got = append(got, [2]float32{pt.X, pt.Y})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("maxDistance 2 kept %v, want %v", got, want)
	}
	far := parsePlacementT(t, filterBase+"  - id: d\n    filter: distanceTo\n    input: all\n    to: hub\n    minDistance: 2\n    prefab: p\n")
	pts := pointsT(t, far, 10, 10)
	if len(pts) != 100-4 {
		t.Fatalf("minDistance 2 kept %d points, want 96", len(pts))
	}
	for _, pt := range pts {
		if !(math.Hypot(float64(pt.X), float64(pt.Y)) >= 2) {
			t.Fatalf("minDistance 2 kept %v", pt)
		}
	}
	empty := parsePlacementT(t, "version: 1\nsteps:\n  - id: all\n    sampler: grid\n  - id: none\n    sampler: shape\n    count: 1\n    shapes:\n      - circle: {x: 0, y: 0, radius: 1}\n  - id: gone\n    filter: subtract\n    input: none\n    shapes:\n      - circle: {x: 0, y: 0, radius: 2}\n  - id: d\n    filter: distanceTo\n    input: all\n    to: gone\n    maxDistance: 5\n    prefab: p\n  - id: e\n    filter: distanceTo\n    input: all\n    to: gone\n    minDistance: 5\n    prefab: q\n")
	pts = pointsT(t, empty, 4, 4)
	if n := len(byStep(pts, "d")); n != 0 {
		t.Fatalf("maxDistance to an empty set kept %d points, want none", n)
	}
	if n := len(byStep(pts, "e")); n != 16 {
		t.Fatalf("minDistance to an empty set kept %d points, want all 16", n)
	}
}

func TestPlacementSubtractFilter(t *testing.T) {
	p := parsePlacementT(t, filterBase+"  - id: d\n    filter: subtract\n    input: all\n    shapes:\n      - circle: {x: 5, y: 5, radius: 2}\n      - polygon: [[0, 0], [3, 0], [0, 3]]\n    prefab: p\n")
	pts := pointsT(t, p, 10, 10)
	for _, pt := range pts {
		x, y := float64(pt.X), float64(pt.Y)
		if !(math.Hypot(x-5, y-5) > 2) {
			t.Fatalf("kept %v inside the circle", pt)
		}
		if !(x+y >= 3) {
			t.Fatalf("kept %v inside the triangle", pt)
		}
	}
	// 13 lattice points lie in the circle and 6 strictly inside the triangle.
	if len(pts) != 100-13-6 {
		t.Fatalf("kept %d points, want 81", len(pts))
	}
}

func TestPlacementTransformAndSpawn(t *testing.T) {
	plain := parsePlacementT(t, "version: 1\nseed: 11\nsteps:\n  - id: s\n    sampler: poisson\n    minDistance: 2\n    prefab: p\n")
	styled := parsePlacementT(t, `version: 1
seed: 11
steps:
  - id: s
    sampler: poisson
    minDistance: 2
    rotation: [-45, 45]
    scale: [0.5, 2]
    spawn:
      - prefab: a
        weight: 3
      - prefab: b
`)
	base := pointsT(t, plain, 20, 20)
	got := pointsT(t, styled, 20, 20)
	if len(got) != len(base) {
		t.Fatalf("rotation, scale and spawn changed the point count from %d to %d", len(base), len(got))
	}
	counts := map[string]int{}
	for i, pt := range got {
		if pt.X != base[i].X || pt.Y != base[i].Y {
			t.Fatalf("rotation, scale and spawn moved point %d from %v to %v", i, base[i], pt)
		}
		if !(pt.Rotation >= -45) || !(pt.Rotation <= 45) || !(pt.Scale >= 0.5) || !(pt.Scale <= 2) {
			t.Fatalf("point %v outside the rotation or scale range", pt)
		}
		counts[pt.Prefab]++
	}
	if counts["a"] <= counts["b"] || counts["b"] == 0 {
		t.Fatalf("weights 3:1 spawned %v", counts)
	}
	for _, pt := range base {
		if pt.Rotation != 0 || pt.Scale != 1 || pt.Prefab != "p" {
			t.Fatalf("untransformed point %v, want rotation 0, scale 1 and prefab p", pt)
		}
	}
	jittered := parsePlacementT(t, "version: 1\nseed: 11\nsteps:\n  - id: s\n    sampler: grid\n    spacing: 5\n    jitter: 1\n    prefab: p\n")
	for _, pt := range pointsT(t, jittered, 20, 20) {
		cx, cy := math.Round(float64(pt.X)/5)*5, math.Round(float64(pt.Y)/5)*5
		if !(math.Hypot(float64(pt.X)-cx, float64(pt.Y)-cy) <= 1) {
			t.Fatalf("jitter 1 moved %v more than 1 from its lattice point", pt)
		}
	}
}

func TestPlacementPipelineStepsAreIndependent(t *testing.T) {
	data, err := os.ReadFile("testdata/canonical/village.placement.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := procgen.ParsePlacement(data)
	if err != nil {
		t.Fatal(err)
	}
	want := byStep(pointsT(t, p, 40, 30), "roadside-rocks")
	// Dropping the trees branch must leave the rocks where they were.
	pruned := &procgen.Placement{Version: 1, Seed: p.Seed}
	for _, s := range p.Steps {
		if s.ID != "trees" && s.ID != "wild" {
			pruned.Steps = append(pruned.Steps, s)
		}
	}
	if got := byStep(pointsT(t, pruned, 40, 30), "roadside-rocks"); !slices.Equal(got, want) {
		t.Fatalf("removing the trees steps moved the rocks")
	}
}

func TestParsePlacementPipelineErrors(t *testing.T) {
	const grid = "version: 1\nsteps:\n  - id: g\n    sampler: grid\n"
	cases := []struct {
		name, data, field string
	}{
		{"sampler and filter", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    filter: density\n    prefab: p\n", "steps[0].filter"},
		{"neither", "version: 1\nsteps:\n  - id: a\n    prefab: p\n", "steps[0].sampler"},
		{"unknown filter", grid + "  - id: a\n    filter: blur\n    input: g\n    prefab: p\n", "steps[1].filter"},
		{"field the sampler ignores", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    minDistance: 2\n    prefab: p\n", "steps[0].minDistance"},
		{"input on a sampler", grid + "  - id: a\n    sampler: grid\n    input: g\n    prefab: p\n", "steps[1].input"},
		{"poisson without distance", "version: 1\nsteps:\n  - id: a\n    sampler: poisson\n    prefab: p\n", "steps[0].minDistance"},
		{"shape without count", "version: 1\nsteps:\n  - id: a\n    sampler: shape\n    shapes:\n      - circle: {x: 0, y: 0, radius: 1}\n    prefab: p\n", "steps[0].count"},
		{"shape without shapes", "version: 1\nsteps:\n  - id: a\n    sampler: shape\n    count: 3\n    prefab: p\n", "steps[0].shapes"},
		{"filter without input", "version: 1\nsteps:\n  - id: a\n    filter: density\n    density: 0.5\n    prefab: p\n", "steps[0].input"},
		{"input names a later step", "version: 1\nsteps:\n  - id: a\n    filter: density\n    input: g\n    density: 0.5\n    prefab: p\n  - id: g\n    sampler: grid\n", "steps[0].input"},
		{"input names itself", grid + "  - id: a\n    filter: density\n    input: a\n    density: 0.5\n    prefab: p\n", "steps[1].input"},
		{"density above 1", grid + "  - id: a\n    filter: density\n    input: g\n    density: 1.5\n    prefab: p\n", "steps[1].density"},
		{"density missing", grid + "  - id: a\n    filter: density\n    input: g\n    prefab: p\n", "steps[1].density"},
		{"distanceTo without to", grid + "  - id: a\n    filter: distanceTo\n    input: g\n    maxDistance: 2\n    prefab: p\n", "steps[1].to"},
		{"distanceTo unknown to", grid + "  - id: a\n    filter: distanceTo\n    input: g\n    to: road\n    maxDistance: 2\n    prefab: p\n", "steps[1].to"},
		{"distanceTo without distances", grid + "  - id: a\n    filter: distanceTo\n    input: g\n    to: g\n    prefab: p\n", "steps[1].maxDistance"},
		{"max below min", grid + "  - id: a\n    filter: distanceTo\n    input: g\n    to: g\n    minDistance: 3\n    maxDistance: 2\n    prefab: p\n", "steps[1].maxDistance"},
		{"negative distance", grid + "  - id: a\n    filter: distanceTo\n    input: g\n    to: g\n    minDistance: -1\n    prefab: p\n", "steps[1].minDistance"},
		{"not finite", "version: 1\nsteps:\n  - id: a\n    sampler: poisson\n    minDistance: .inf\n    prefab: p\n", "steps[0].minDistance"},
		{"subtract without shapes", grid + "  - id: a\n    filter: subtract\n    input: g\n    prefab: p\n", "steps[1].shapes"},
		{"empty shape", grid + "  - id: a\n    filter: subtract\n    input: g\n    shapes:\n      - {}\n    prefab: p\n", "steps[1].shapes[0]"},
		{"circle and polygon", grid + "  - id: a\n    filter: subtract\n    input: g\n    shapes:\n      - circle: {x: 0, y: 0, radius: 1}\n        polygon: [[0, 0], [1, 0], [0, 1]]\n    prefab: p\n", "steps[1].shapes[0]"},
		{"zero radius", grid + "  - id: a\n    filter: subtract\n    input: g\n    shapes:\n      - circle: {x: 0, y: 0, radius: 0}\n    prefab: p\n", "steps[1].shapes[0].circle.radius"},
		{"two-vertex polygon", grid + "  - id: a\n    filter: subtract\n    input: g\n    shapes:\n      - polygon: [[0, 0], [1, 0]]\n    prefab: p\n", "steps[1].shapes[0].polygon"},
		{"rotation of one value", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    rotation: [90]\n    prefab: p\n", "steps[0].rotation"},
		{"rotation reversed", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    rotation: [90, 0]\n    prefab: p\n", "steps[0].rotation"},
		{"zero scale", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    scale: [0, 1]\n    prefab: p\n", "steps[0].scale"},
		{"negative jitter", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    jitter: -1\n    prefab: p\n", "steps[0].jitter"},
		{"negative tilt", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    tilt: [-5, 10]\n    prefab: p\n", "steps[0].tilt"},
		{"tilt above 180", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    tilt: [0, 190]\n    prefab: p\n", "steps[0].tilt"},
		{"tilt reversed", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    tilt: [20, 10]\n    prefab: p\n", "steps[0].tilt"},
		{"height offset reversed", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    heightOffset: [-0.1, -0.3]\n    prefab: p\n", "steps[0].heightOffset"},
		{"height offset not finite", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    heightOffset: [0, .inf]\n    prefab: p\n", "steps[0].heightOffset"},
		{"prefab and spawn", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    prefab: p\n    spawn:\n      - prefab: q\n", "steps[0].spawn"},
		{"spawn without prefab", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    spawn:\n      - weight: 2\n", "steps[0].spawn[0].prefab"},
		{"negative weight", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    spawn:\n      - prefab: q\n        weight: -1\n", "steps[0].spawn[0].weight"},
		{"weights overflow", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    spawn:\n      - prefab: q\n        weight: 1e308\n      - prefab: r\n        weight: 1e308\n", "steps[0].spawn[1].weight"},
		{"tiles without layer", "version: 1\nsteps:\n  - id: a\n    sampler: tiles\n    prefab: p\n", "steps[0].layer"},
		{"tile ID zero", "version: 1\nsteps:\n  - id: a\n    sampler: tiles\n    layer: ground\n    tiles: [3, 0]\n    prefab: p\n", "steps[0].tiles[1]"},
		{"tile ID with flip flags", "version: 1\nsteps:\n  - id: a\n    sampler: tiles\n    layer: ground\n    tiles: [2147483651]\n    prefab: p\n", "steps[0].tiles[0]"},
		{"tiles on a grid", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    tiles: [1]\n    prefab: p\n", "steps[0].tiles"},
		{"layer on a density filter", grid + "  - id: a\n    filter: density\n    input: g\n    density: 0.5\n    layer: ground\n    prefab: p\n", "steps[1].layer"},
		{"attribute without layer", grid + "  - id: a\n    filter: attribute\n    input: g\n    attribute: biome\n    values: [grass]\n    prefab: p\n", "steps[1].layer"},
		{"attribute without attribute", grid + "  - id: a\n    filter: attribute\n    input: g\n    layer: ground\n    values: [grass]\n    prefab: p\n", "steps[1].attribute"},
		{"attribute without values", grid + "  - id: a\n    filter: attribute\n    input: g\n    layer: ground\n    attribute: biome\n    prefab: p\n", "steps[1].values"},
		{"attribute value null", grid + "  - id: a\n    filter: attribute\n    input: g\n    layer: ground\n    attribute: biome\n    values: [grass, null]\n    prefab: p\n", "steps[1].values[1]"},
		{"attribute value list", grid + "  - id: a\n    filter: attribute\n    input: g\n    layer: ground\n    attribute: biome\n    values: [[grass]]\n    prefab: p\n", "steps[1].values[0]"},
		{"attribute value not finite", grid + "  - id: a\n    filter: attribute\n    input: g\n    layer: ground\n    attribute: height\n    values: [.nan]\n    prefab: p\n", "steps[1].values[0]"},
		{"nothing spawns", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n", "steps"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := []byte(c.data)
			_, err := procgen.ParsePlacement(data)
			loaderrtest.ExpectField(t, err, "", data, c.field)
		})
	}
}

func TestPlacementPointsRefusesInvalidPlacement(t *testing.T) {
	// A poisson step without a minDistance would add points forever; Points refuses it instead.
	p := &procgen.Placement{Version: 1, Steps: []procgen.PlacementStep{{ID: "s", Sampler: procgen.SamplerPoisson, Prefab: "p"}}}
	if pts, err := p.Points(procgen.PlacementInput{Width: 10, Height: 10}); err == nil {
		t.Fatalf("Points on a poisson step without minDistance returned %d points and no error", len(pts))
	}
}
