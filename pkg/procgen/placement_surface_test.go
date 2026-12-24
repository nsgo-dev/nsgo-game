package procgen_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
)

// hillsideHeightmap returns a deterministic 17×17 heightmap (world XZ [0, 32] × [0, 32], CellSize 2, HeightScale 10) with a smooth slope rising across X and a steeper cliff near the east edge, plus a forest density map attached.
func hillsideHeightmap() *world3d.Heightmap {
	hm := world3d.NewHeightmap(17, 17, 2, 10)
	for r := range hm.Rows {
		for c := range hm.Cols {
			u := float32(c) / float32(hm.Cols-1)
			v := float32(r) / float32(hm.Rows-1)
			// Gentle hill across most of the map, steep rise on the right quarter (explicit float32 conversions avoid FMA differences in the fixture itself).
			h := float32(u*0.6) + float32(v*0.2)
			if c >= 12 {
				h += float32(float32(c-11) * 0.35)
			}
			hm.Heights[r*hm.Cols+c] = h
		}
	}
	dm := &world3d.DensityMap{Width: 4, Height: 4, Data: make([]float32, 16)}
	for r := range 4 {
		for c := range 4 {
			// Denser in the middle and north, sparse in the far south-east.
			val := float32(1.0) - float32(float32(c)*0.15) - float32(float32(r)*0.1)
			if val < 0.1 {
				val = 0.1
			}
			dm.Data[r*4+c] = val
		}
	}
	hm.FoliageDensity = map[string]*world3d.DensityMap{"forest": dm}
	return hm
}

func hillsideRoadPath() *tween.BezierPath {
	return tween.NewBezierPath([]tween.BezierPoint{
		{Pos: core.Point{X: 2, Y: 4}, Out: core.Point{X: 8, Y: 2}},
		{Pos: core.Point{X: 16, Y: 14}, In: core.Point{X: -4, Y: -4}, Out: core.Point{X: 4, Y: 4}},
		{Pos: core.Point{X: 28, Y: 26}, In: core.Point{X: -6, Y: -2}},
	}, false)
}

func formatFullPoints(points []procgen.PlacementPoint) string {
	var b strings.Builder
	for _, pt := range points {
		target := pt.Prefab
		if pt.Mesh != "" {
			target = "mesh:" + pt.Mesh
		} else if pt.Tile != 0 {
			target = fmt.Sprintf("tile:%d", pt.Tile)
		}
		fmt.Fprintf(&b, "%s %s x=%08x y=%08x h=%08x rot=%08x scale=%08x n=(%08x,%08x,%08x)",
			pt.ID, target,
			math.Float32bits(pt.X), math.Float32bits(pt.Y), math.Float32bits(pt.Height),
			math.Float32bits(pt.Rotation), math.Float32bits(pt.Scale),
			math.Float32bits(pt.Normal.X), math.Float32bits(pt.Normal.Y), math.Float32bits(pt.Normal.Z),
		)
		// Tilt and height offset are written only when set, so fixtures without them keep their lines.
		if pt.Tilt != 0 || pt.TiltAxis != 0 || pt.HeightOffset != 0 {
			fmt.Fprintf(&b, " tilt=%08x axis=%08x dh=%08x", math.Float32bits(pt.Tilt), math.Float32bits(pt.TiltAxis), math.Float32bits(pt.HeightOffset))
		}
		fmt.Fprintf(&b, " # %.3f %.3f %.3f %.2f %.3f\n", pt.X, pt.Y, pt.Height, pt.Rotation, pt.Scale)
	}
	return b.String()
}

// TestPlacementHillsideGolden pins every float32 bit of the hillside fixture (path, surface, height, slope, distanceTo, densityMap+noise, alignToNormal, tilt, heightOffset, mesh spawn, tile spawn).
func TestPlacementHillsideGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/canonical/hillside.placement.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := procgen.ParsePlacement(data)
	if err != nil {
		t.Fatal(err)
	}
	in := procgen.PlacementInput{
		Width:     32,
		Height:    32,
		Heightmap: hillsideHeightmap(),
		Paths:     map[string]*tween.BezierPath{"road": hillsideRoadPath()},
	}
	points, err := p.Points(in)
	if err != nil {
		t.Fatal(err)
	}
	got := formatFullPoints(points)
	const golden = "testdata/hillside.points.txt"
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
		t.Fatalf("hillside points changed; run with -update-placement if intended. Got:\n%s", got)
	}
	if len(byStep(points, "road-posts")) == 0 || len(byStep(points, "trees")) == 0 || len(byStep(points, "flowers")) != 4 {
		t.Errorf("unexpected step counts: road-posts=%d trees=%d flowers=%d", len(byStep(points, "road-posts")), len(byStep(points, "trees")), len(byStep(points, "flowers")))
	}
	for _, pt := range byStep(points, "trees") {
		if pt.Mesh != "models/pine.glb" && pt.Mesh != "models/oak.glb" {
			t.Errorf("tree %s mesh = %q, want pine or oak", pt.ID, pt.Mesh)
		}
		if !(pt.Height >= 1.5) || !(pt.Height <= 8.5) {
			t.Errorf("tree %s height %v outside [1.5, 8.5]", pt.ID, pt.Height)
		}
		if !(pt.Normal.Y > 0) || !(pt.Normal.Y <= 1.0001) {
			t.Errorf("tree %s normal %v invalid", pt.ID, pt.Normal)
		}
	}
	for _, pt := range byStep(points, "flowers") {
		if pt.Tile != 7 {
			t.Errorf("flower %s tile = %d, want 7", pt.ID, pt.Tile)
		}
	}
}

func TestPlacementSurfaceSamplers(t *testing.T) {
	hm := hillsideHeightmap()

	t.Run("density", func(t *testing.T) {
		p := parsePlacementT(t, "version: 1\nseed: 3\nsteps:\n  - id: s\n    sampler: surface\n    density: 0.2\n    mesh: box\n")
		pts, err := p.Points(procgen.PlacementInput{Heightmap: hm})
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) < 100 {
			t.Fatalf("got %d surface points on 32x32 at density 0.2, expected ~200", len(pts))
		}
		for _, pt := range pts {
			h, ok := hm.HeightAt(pt.X, pt.Y)
			if !ok {
				t.Fatalf("point (%v, %v) outside heightmap", pt.X, pt.Y)
			}
			if !(math.Abs(float64(pt.Height-h)) <= 1e-4) {
				t.Fatalf("point (%v, %v) height = %v, want %v", pt.X, pt.Y, pt.Height, h)
			}
			// alignToNormal omitted -> upright (0, 1, 0).
			if pt.Normal != (math3d.Vec3{X: 0, Y: 1, Z: 0}) {
				t.Fatalf("default normal = %v, want (0,1,0)", pt.Normal)
			}
		}
	})

	t.Run("spacing", func(t *testing.T) {
		p := parsePlacementT(t, "version: 1\nseed: 3\nsteps:\n  - id: s\n    sampler: surface\n    spacing: 2.5\n    mesh: box\n")
		pts, err := p.Points(procgen.PlacementInput{Heightmap: hm})
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) < 80 {
			t.Fatalf("got %d surface points at spacing 2.5, expected ~160", len(pts))
		}
	})

	t.Run("minDistance", func(t *testing.T) {
		p := parsePlacementT(t, "version: 1\nseed: 3\nsteps:\n  - id: s\n    sampler: surface\n    minDistance: 4\n    mesh: box\n")
		pts, err := p.Points(procgen.PlacementInput{Heightmap: hm})
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) < 20 {
			t.Fatalf("got %d poisson surface points, want >= 20", len(pts))
		}
		for i := range pts {
			for j := i + 1; j < len(pts); j++ {
				if d := dist(pts[i], pts[j]); !(d >= 4-1e-4) {
					t.Fatalf("surface poisson points %d and %d are %v apart, below 4", i, j, d)
				}
			}
		}
	})

	t.Run("count", func(t *testing.T) {
		p := parsePlacementT(t, "version: 1\nseed: 3\nsteps:\n  - id: s\n    sampler: surface\n    density: 0.5\n    count: 10\n    mesh: box\n")
		pts, err := p.Points(procgen.PlacementInput{Heightmap: hm})
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) != 10 {
			t.Fatalf("got %d points, want 10", len(pts))
		}
	})
}

func TestPlacementSlopeAndHeightFilters(t *testing.T) {
	// Ramp heightmap along X: cols 0..4 flat (h=-5), cols 4..8 gentle (slope ~14 deg), cols 8..12 steep (slope ~63 deg).
	hm := world3d.NewHeightmap(13, 5, 1, 1)
	hm.Origin = math3d.Vec3{X: 0, Y: -5, Z: 0}
	for r := range hm.Rows {
		for c := range hm.Cols {
			var h float32
			switch {
			case c <= 4:
				h = 0
			case c <= 8:
				h = float32(c-4) * 0.25 // dy/dx = 0.25 -> ~14.04 deg
			default:
				h = 1.0 + float32(c-8)*2.0 // dy/dx = 2.0 -> ~63.43 deg
			}
			hm.Heights[r*hm.Cols+c] = h
		}
	}

	p := parsePlacementT(t, `version: 1
seed: 1
steps:
  - id: all
    sampler: grid
    spacing: 1
  - id: flat
    filter: slope
    input: all
    maxSlope: 1
    prefab: flat
  - id: gentle
    filter: slope
    input: all
    minSlope: 10
    maxSlope: 30
    prefab: gentle
  - id: steep
    filter: slope
    input: all
    minSlope: 45
    prefab: steep
  - id: underwater
    filter: height
    input: all
    minHeight: -6
    maxHeight: -4.5
    prefab: kelp
  - id: high
    filter: height
    input: all
    minHeight: 0
    prefab: snow
`)
	pts, err := p.Points(procgen.PlacementInput{Width: 12, Height: 4, Heightmap: hm})
	if err != nil {
		t.Fatal(err)
	}
	if len(byStep(pts, "flat")) == 0 || len(byStep(pts, "gentle")) == 0 || len(byStep(pts, "steep")) == 0 {
		t.Fatalf("expected non-empty flat/gentle/steep sets, got %d/%d/%d", len(byStep(pts, "flat")), len(byStep(pts, "gentle")), len(byStep(pts, "steep")))
	}
	for _, pt := range byStep(pts, "flat") {
		if !(pt.X < 4) {
			t.Errorf("flat point at x=%v should be in [0, 4)", pt.X)
		}
	}
	for _, pt := range byStep(pts, "gentle") {
		if !(pt.X >= 4) || !(pt.X < 8) {
			t.Errorf("gentle point at x=%v should be in [4, 8)", pt.X)
		}
	}
	for _, pt := range byStep(pts, "steep") {
		if !(pt.X >= 8) {
			t.Errorf("steep point at x=%v should be >= 8", pt.X)
		}
	}
	for _, pt := range byStep(pts, "underwater") {
		if !(pt.Height >= -6) || !(pt.Height <= -4.5) {
			t.Errorf("underwater point height %v out of [-6, -4.5]", pt.Height)
		}
	}
	for _, pt := range byStep(pts, "high") {
		if !(pt.Height >= 0) {
			t.Errorf("high point height %v < 0", pt.Height)
		}
	}
}

func TestPlacementDensityMapFilter(t *testing.T) {
	// Left half density 1, right half density 0.
	dm := &world3d.DensityMap{
		Width:  2,
		Height: 2,
		Data: []float32{
			1, 0,
			1, 0,
		},
	}
	p := parsePlacementT(t, `version: 1
seed: 7
steps:
  - id: all
    sampler: grid
    spacing: 1
  - id: masked
    filter: density
    input: all
    density: 1
    densityMap: mask
    prefab: bush
`)
	pts, err := p.Points(procgen.PlacementInput{
		Width:       10,
		Height:      10,
		DensityMaps: map[string]*world3d.DensityMap{"mask": dm},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) == 0 {
		t.Fatal("expected points on left side of density mask")
	}
	var leftCount, rightCount int
	for _, pt := range pts {
		if pt.X < 5 {
			leftCount++
		} else {
			rightCount++
		}
	}
	if leftCount <= rightCount {
		t.Errorf("expected more points on left (%d) than right (%d)", leftCount, rightCount)
	}
}

func TestPlacementAlignToNormalAndEuler3D(t *testing.T) {
	// Constant 45° slope along +X: normal is (-1/sqrt2, 1/sqrt2, 0).
	hm := world3d.NewHeightmap(5, 5, 1, 1)
	for r := range hm.Rows {
		for c := range hm.Cols {
			hm.Heights[r*hm.Cols+c] = float32(c)
		}
	}
	p := parsePlacementT(t, `version: 1
seed: 1
steps:
  - id: upright
    sampler: grid
    spacing: 2
    rotation: [90, 90]
    alignToNormal: 0
    mesh: box
  - id: half
    sampler: grid
    spacing: 2
    rotation: [45, 45]
    alignToNormal: 0.5
    mesh: box
  - id: full
    sampler: grid
    spacing: 2
    rotation: [30, 30]
    alignToNormal: 1
    mesh: box
  - id: gimbal-pos
    sampler: grid
    spacing: 2
    rotation: [90, 90]
    alignToNormal: 1
    mesh: box
  - id: gimbal-neg
    sampler: grid
    spacing: 2
    rotation: [270, 270]
    alignToNormal: 1
    mesh: box
  - id: chained
    filter: height
    input: full
    minHeight: 0
    mesh: box
`)
	pts, err := p.Points(procgen.PlacementInput{Width: 4, Height: 4, Heightmap: hm})
	if err != nil {
		t.Fatal(err)
	}
	up := byStep(pts, "upright")[0]
	half := byStep(pts, "half")[0]
	full := byStep(pts, "full")[0]
	gimbalPos := byStep(pts, "gimbal-pos")[0]
	gimbalNeg := byStep(pts, "gimbal-neg")[0]
	chained := byStep(pts, "chained")[0]

	if up.Normal != (math3d.Vec3{X: 0, Y: 1, Z: 0}) {
		t.Errorf("upright normal = %v, want (0,1,0)", up.Normal)
	}
	invSqrt2 := float32(1 / math.Sqrt2)
	if !(math.Abs(float64(full.Normal.X+invSqrt2)) <= 1e-4) || !(math.Abs(float64(full.Normal.Y-invSqrt2)) <= 1e-4) {
		t.Errorf("full normal = %v, want (%v, %v, 0)", full.Normal, -invSqrt2, invSqrt2)
	}
	if chained.Normal != full.Normal {
		t.Errorf("chained filter lost alignToNormal: got %v, want %v", chained.Normal, full.Normal)
	}
	if !(half.Normal.Y > full.Normal.Y) || !(half.Normal.Y < up.Normal.Y) {
		t.Errorf("half normal Y (%v) should lie strictly between full (%v) and upright (%v)", half.Normal.Y, full.Normal.Y, up.Normal.Y)
	}

	// Verify Euler3D rotates local +Y to pt.Normal (in Rz * Ry * Rx order), including at ±90° gimbal lock.
	for _, tc := range []procgen.PlacementPoint{up, half, full, gimbalPos, gimbalNeg} {
		rx, ry, rz := tc.Euler3D()
		q := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, rz).
			Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, ry)).
			Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rx))
		gotUp := q.RotateVec3(math3d.Vec3Up())
		if !(gotUp.Sub(tc.Normal).Len() <= 1e-4) {
			t.Errorf("%s Euler3D(%v,%v,%v) rotates +Y to %v, want %v", tc.ID, rx, ry, rz, gotUp, tc.Normal)
		}
	}
}

func TestPlacementPathSampler(t *testing.T) {
	// Horizontal line from (0, 10) to (20, 10): tangent is (+1, 0), right-hand normal is (0, +1).
	straight := tween.NewBezierPath([]tween.BezierPoint{
		{Pos: core.Point{X: 0, Y: 10}},
		{Pos: core.Point{X: 20, Y: 10}},
	}, false)
	// Closed square loop of perimeter 40.
	loop := tween.NewBezierPath([]tween.BezierPoint{
		{Pos: core.Point{X: 0, Y: 0}},
		{Pos: core.Point{X: 10, Y: 0}},
		{Pos: core.Point{X: 10, Y: 10}},
		{Pos: core.Point{X: 0, Y: 10}},
	}, true)

	p := parsePlacementT(t, `version: 1
seed: 2
steps:
  - id: posts
    sampler: path
    path: road
    spacing: 5
    offset: 2
    prefab: post
  - id: left
    sampler: path
    path: road
    spacing: 10
    offset: -3
    prefab: post
  - id: ring
    sampler: path
    path: loop
    spacing: 10
    prefab: torch
`)
	pts, err := p.Points(procgen.PlacementInput{
		Paths: map[string]*tween.BezierPath{"road": straight, "loop": loop},
	})
	if err != nil {
		t.Fatal(err)
	}
	posts := byStep(pts, "posts")
	if len(posts) != 5 { // d = 0, 5, 10, 15, 20
		t.Fatalf("got %d posts, want 5", len(posts))
	}
	for i, pt := range posts {
		wantX := float32(i * 5)
		if !(math.Abs(float64(pt.X-wantX)) <= 1e-3) || !(math.Abs(float64(pt.Y-12)) <= 1e-3) {
			t.Errorf("post %d = (%v, %v), want (%v, 12)", i, pt.X, pt.Y, wantX)
		}
	}
	left := byStep(pts, "left")
	if len(left) != 3 || !(math.Abs(float64(left[0].Y-7)) <= 1e-3) {
		t.Errorf("left posts = %+v, want 3 points at y=7", left)
	}
	// Closed perimeter 40 with spacing 10 must produce 4 points (0, 10, 20, 30), NOT a duplicate at 40.
	ring := byStep(pts, "ring")
	if len(ring) != 4 {
		t.Fatalf("closed loop got %d points, want 4: %+v", len(ring), ring)
	}
}

func TestPlacementPointsForCell(t *testing.T) {
	hm := hillsideHeightmap()
	p := parsePlacementT(t, `version: 1
seed: 13
steps:
  - id: trees
    sampler: surface
    density: 0.25
    alignToNormal: 0.5
    mesh: models/pine.glb
`)
	full, err := p.Points(procgen.PlacementInput{Heightmap: hm})
	if err != nil {
		t.Fatal(err)
	}

	// Partition [0, 32) × [0, 32) into four 16×16 streamed cells (aligned with surfaceChunkSize).
	var combined []procgen.PlacementPoint
	seenIDs := make(map[string]bool)
	for cy := range 2 {
		for cx := range 2 {
			cell := procgen.PlacementCell{
				X: cx, Y: cy,
				MinX: float64(cx * 16), MinY: float64(cy * 16),
				MaxX: float64((cx + 1) * 16), MaxY: float64((cy + 1) * 16),
			}
			pts, err := p.PointsForCell(procgen.PlacementInput{Heightmap: hm}, cell)
			if err != nil {
				t.Fatalf("cell (%d,%d): %v", cx, cy, err)
			}
			for _, pt := range pts {
				if !(float64(pt.X) >= cell.MinX) || !(float64(pt.X) < cell.MaxX) || !(float64(pt.Y) >= cell.MinY) || !(float64(pt.Y) < cell.MaxY) {
					t.Errorf("point %s (%v, %v) escaped cell %+v", pt.ID, pt.X, pt.Y, cell)
				}
				if seenIDs[pt.ID] {
					t.Errorf("duplicate point ID %q across cells", pt.ID)
				}
				seenIDs[pt.ID] = true
			}
			combined = append(combined, pts...)
		}
	}
	// Surface density sampling uses world-aligned 16×16 chunks, so the 4 cells together must reproduce the exact same positions as the full run!
	if len(combined) != len(full) {
		t.Fatalf("combined cell points = %d, full run = %d", len(combined), len(full))
	}
	coordsOf := func(list []procgen.PlacementPoint) [][2]uint32 {
		out := make([][2]uint32, len(list))
		for i, pt := range list {
			out[i] = [2]uint32{math.Float32bits(pt.X), math.Float32bits(pt.Y)}
		}
		slices.SortFunc(out, func(a, b [2]uint32) int {
			if a[0] != b[0] {
				if a[0] < b[0] {
					return -1
				}
				return 1
			}
			if a[1] < b[1] {
				return -1
			}
			if a[1] > b[1] {
				return 1
			}
			return 0
		})
		return out
	}
	if !slices.Equal(coordsOf(combined), coordsOf(full)) {
		t.Error("combined cell surface coordinates differ from full-terrain run")
	}

	// Grid and path cells must never duplicate seam points either.
	gp := parsePlacementT(t, "version: 1\nseed: 1\nsteps:\n  - id: g\n    sampler: grid\n    spacing: 2\n    prefab: p\n")
	c0, err := gp.PointsForCell(procgen.PlacementInput{}, procgen.PlacementCell{X: 0, Y: 0, MinX: 0, MinY: 0, MaxX: 4, MaxY: 4})
	if err != nil {
		t.Fatal(err)
	}
	c1, err := gp.PointsForCell(procgen.PlacementInput{}, procgen.PlacementCell{X: 1, Y: 0, MinX: 4, MinY: 0, MaxX: 8, MaxY: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(c0) != 4 || len(c1) != 4 {
		t.Fatalf("grid cells = %d, %d, want 4 each", len(c0), len(c1))
	}
	for _, a := range c0 {
		for _, b := range c1 {
			if a.X == b.X && a.Y == b.Y {
				t.Errorf("seam duplicate at (%v, %v)", a.X, a.Y)
			}
		}
	}

	// Invalid cell bounds must fail.
	if _, err := gp.PointsForCell(procgen.PlacementInput{}, procgen.PlacementCell{MinX: 5, MaxX: 5, MinY: 0, MaxY: 4}); err == nil {
		t.Error("expected error for empty cell bounds")
	}
	if _, err := gp.PointsForCell(procgen.PlacementInput{}, procgen.PlacementCell{MinX: math.NaN(), MaxX: 4, MinY: 0, MaxY: 4}); err == nil {
		t.Error("expected error for NaN cell bounds")
	}
}

func TestPlacementFromFoliage(t *testing.T) {
	minH := float32(1.5)
	maxH := float32(8.0)
	doc := &world3d.FoliageDoc{
		Version: world3d.FoliageFormatVersion,
		Name:    "alpine",
		Terrain: "worlds/alpine.terrain.yaml",
		Layers: []world3d.FoliageLayerDoc{
			{
				Name:          "grass",
				Mesh:          "models/grass.glb",
				Spacing:       2.5,
				AlignToNormal: 0.9,
				Seed:          42,
			},
			{
				Name:          "forest",
				Mesh:          "models/pine.glb",
				Density:       0.2,
				DensityMap:    "maps/forest_density.png",
				MinScale:      0.8,
				MaxScale:      1.3,
				AlignToNormal: 0.3,
				MaxSlopeDeg:   new(float32(30)),
				MinHeight:     &minH,
				MaxHeight:     &maxH,
				Seed:          42,
			},
		},
	}

	p, err := procgen.PlacementFromFoliage(doc)
	if err != nil {
		t.Fatal(err)
	}
	// Must round-trip through EncodePlacement / ParsePlacement byte-for-byte.
	encoded, err := procgen.EncodePlacement(p)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := procgen.ParsePlacement(encoded)
	if err != nil {
		t.Fatal(err)
	}
	again, err := procgen.EncodePlacement(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(encoded) {
		t.Fatalf("foliage placement did not round-trip:\n%s\nvs\n%s", encoded, again)
	}

	pts, err := parsed.Points(procgen.PlacementInput{Heightmap: hillsideHeightmap()})
	if err != nil {
		t.Fatal(err)
	}
	if len(byStep(pts, "grass")) == 0 || len(byStep(pts, "forest")) == 0 {
		t.Fatalf("expected grass and forest points from foliage conversion, got %d and %d", len(byStep(pts, "grass")), len(byStep(pts, "forest")))
	}
	for _, pt := range byStep(pts, "forest") {
		if pt.Mesh != "models/pine.glb" {
			t.Errorf("forest point mesh = %q, want models/pine.glb", pt.Mesh)
		}
		if !(pt.Height >= 1.5) || !(pt.Height <= 8.0) {
			t.Errorf("forest point height %v outside [1.5, 8.0]", pt.Height)
		}
	}
}

func TestParsePlacementSurfaceAndPathErrors(t *testing.T) {
	cases := []struct {
		name  string
		yaml  string
		field string
		line  int
	}{
		{"surface without density/spacing/minDistance", "version: 1\nsteps:\n  - id: s\n    sampler: surface\n    mesh: box\n", "steps[0].density", 3},
		{"surface with density and spacing", "version: 1\nsteps:\n  - id: s\n    sampler: surface\n    density: 0.5\n    spacing: 2\n    mesh: box\n", "steps[0].density", 5},
		{"grid with fractional spacing", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    spacing: 1.5\n    prefab: p\n", "steps[0].spacing", 5},
		{"path without path name", "version: 1\nsteps:\n  - id: s\n    sampler: path\n    spacing: 4\n    prefab: p\n", "steps[0].path", 3},
		{"path without spacing", "version: 1\nsteps:\n  - id: s\n    sampler: path\n    path: road\n    prefab: p\n", "steps[0].spacing", 3},
		{"offset on grid", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    offset: 2\n    prefab: p\n", "steps[0].offset", 5},
		{"offset NaN", "version: 1\nsteps:\n  - id: s\n    sampler: path\n    path: road\n    spacing: 2\n    offset: .nan\n    prefab: p\n", "steps[0].offset", 7},
		{"densityMap on surface without foliageSeed", "version: 1\nsteps:\n  - id: s\n    sampler: surface\n    density: 0.5\n    densityMap: m\n    mesh: box\n", "steps[0].densityMap", 6},
		{"foliageSeed with minDistance", "version: 1\nsteps:\n  - id: s\n    sampler: surface\n    minDistance: 2\n    foliageSeed: 3\n    mesh: box\n", "steps[0].foliageSeed", 6},
		{"foliageSeed with rotation", "version: 1\nsteps:\n  - id: s\n    sampler: surface\n    density: 0.5\n    foliageSeed: 3\n    rotation: [0, 90]\n    mesh: box\n", "steps[0].rotation", 7},
		{"foliageSeed on grid", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    foliageSeed: 3\n    prefab: p\n", "steps[0].foliageSeed", 5},
		{"slope without bounds", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: slope\n    input: a\n    prefab: p\n", "steps[1].maxSlope", 5},
		{"slope over 90", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: slope\n    input: a\n    maxSlope: 95\n    prefab: p\n", "steps[1].maxSlope", 8},
		{"slope reversed", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: slope\n    input: a\n    minSlope: 40\n    maxSlope: 20\n    prefab: p\n", "steps[1].maxSlope", 9},
		{"height without bounds", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: height\n    input: a\n    prefab: p\n", "steps[1].maxHeight", 5},
		{"height reversed", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: height\n    input: a\n    minHeight: 10\n    maxHeight: 5\n    prefab: p\n", "steps[1].maxHeight", 9},
		{"alignToNormal above 1", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    alignToNormal: 1.5\n    prefab: p\n", "steps[0].alignToNormal", 5},
		{"alignToNormal negative", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    alignToNormal: -0.1\n    prefab: p\n", "steps[0].alignToNormal", 5},
		{"prefab and mesh", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    prefab: a\n    mesh: box\n", "steps[0].spawn", 3},
		{"tile with flip flag", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    tile: 2147483649\n", "steps[0].tile", 5},
		{"spawn entry with mesh and tile", "version: 1\nsteps:\n  - id: s\n    sampler: grid\n    spawn:\n      - mesh: box\n        tile: 1\n", "steps[0].spawn[0]", 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := procgen.ParsePlacement(data)
			le := loaderrtest.ExpectField(t, err, "", data, tc.field)
			if tc.line > 0 && le.Line != tc.line {
				t.Errorf("line = %d, want %d (err: %v)", le.Line, tc.line, le)
			}
		})
	}
}

func TestPlacementSurfaceAndPathRunErrors(t *testing.T) {
	cases := []struct {
		name  string
		yaml  string
		in    procgen.PlacementInput
		field string
	}{
		{"surface without heightmap", "version: 1\nsteps:\n  - id: s\n    sampler: surface\n    density: 0.2\n    mesh: box\n", procgen.PlacementInput{}, "steps[0].sampler"},
		{"slope without heightmap", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: slope\n    input: a\n    maxSlope: 30\n    prefab: p\n", procgen.PlacementInput{Width: 4, Height: 4}, "steps[1].filter"},
		{"height without heightmap", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: height\n    input: a\n    minHeight: 0\n    prefab: p\n", procgen.PlacementInput{Width: 4, Height: 4}, "steps[1].filter"},
		{"path without paths map", "version: 1\nsteps:\n  - id: s\n    sampler: path\n    path: road\n    spacing: 2\n    prefab: p\n", procgen.PlacementInput{}, "steps[0].path"},
		{"path missing key", "version: 1\nsteps:\n  - id: s\n    sampler: path\n    path: road\n    spacing: 2\n    prefab: p\n", procgen.PlacementInput{Paths: map[string]*tween.BezierPath{}}, "steps[0].path"},
		{"densityMap missing", "version: 1\nsteps:\n  - id: a\n    sampler: grid\n  - id: b\n    filter: density\n    input: a\n    density: 1\n    densityMap: nope\n    prefab: p\n", procgen.PlacementInput{Width: 4, Height: 4}, "steps[1].densityMap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parsePlacementT(t, tc.yaml).Points(tc.in)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Field != tc.field {
				t.Errorf("field = %q, want %q (err: %v)", le.Field, tc.field, err)
			}
		})
	}
}
