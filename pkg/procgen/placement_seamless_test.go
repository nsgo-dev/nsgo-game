package procgen_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// seamlessPlacement runs poisson and grid samplers through distanceTo filters (both minDistance and maxDistance), a density filter with noise, every per-point transform, jitter across cell borders and a weighted spawn list.
const seamlessPlacement = `version: 1
seed: 11
steps:
  - id: rocks
    sampler: poisson
    minDistance: 3
    prefab: rock
  - id: scatter
    sampler: poisson
    minDistance: 1.5
  - id: clear
    filter: distanceTo
    input: scatter
    to: rocks
    minDistance: 2
  - id: bushes
    filter: density
    input: clear
    density: 0.7
    noiseFrequency: 0.15
    rotation: [0, 360]
    scale: [0.8, 1.2]
    tilt: [0, 10]
    heightOffset: [-0.2, 0]
    spawn:
      - prefab: oak
      - prefab: pine
        weight: 2
  - id: posts
    sampler: grid
    spacing: 5
    jitter: 0.8
    rotation: [0, 90]
    prefab: post
  - id: lamps
    filter: distanceTo
    input: posts
    to: scatter
    maxDistance: 1.2
    prefab: lamp
`

// cellRuns runs p over n × n cells of side size tiling [0, n*size)² and returns their points by ID, failing on a duplicate ID or a point outside its cell.
func cellRuns(t *testing.T, p *procgen.Placement, in procgen.PlacementInput, n int, size float64) map[string]procgen.PlacementPoint {
	t.Helper()
	out := make(map[string]procgen.PlacementPoint)
	for cy := range n {
		for cx := range n {
			cell := procgen.PlacementCell{X: cx, Y: cy, MinX: float64(cx) * size, MinY: float64(cy) * size, MaxX: float64(cx+1) * size, MaxY: float64(cy+1) * size}
			pts, err := p.PointsForCell(in, cell)
			if err != nil {
				t.Fatalf("cell (%d, %d): %v", cx, cy, err)
			}
			for _, pt := range pts {
				if x, y := float64(pt.X), float64(pt.Y); !(x >= cell.MinX) || !(x < cell.MaxX) || !(y >= cell.MinY) || !(y < cell.MaxY) {
					t.Errorf("cell (%d, %d) returned %s at (%v, %v), outside it", cx, cy, pt.ID, pt.X, pt.Y)
				}
				if _, dup := out[pt.ID]; dup {
					t.Errorf("point ID %s returned by two cells", pt.ID)
				}
				out[pt.ID] = pt
			}
		}
	}
	return out
}

func TestPlacementCellsMatchWholeArea(t *testing.T) {
	p := parsePlacementT(t, seamlessPlacement)
	in := procgen.PlacementInput{Width: 40, Height: 40}
	whole := pointsT(t, p, 40, 40)
	byID := make(map[string]procgen.PlacementPoint, len(whole))
	for _, pt := range whole {
		if _, dup := byID[pt.ID]; dup {
			t.Fatalf("Points returned ID %s twice", pt.ID)
		}
		byID[pt.ID] = pt
	}
	for _, step := range []string{"rocks", "bushes", "posts", "lamps"} {
		if len(byStep(whole, step)) == 0 {
			t.Fatalf("step %s returned no points over the whole area", step)
		}
	}
	for _, grid := range []struct {
		n    int
		size float64
	}{{2, 20}, {4, 10}, {5, 8}} {
		cells := cellRuns(t, p, in, grid.n, grid.size)
		if len(cells) != len(byID) {
			t.Errorf("%d×%d cells returned %d points, Points %d", grid.n, grid.n, len(cells), len(byID))
		}
		for id, want := range byID {
			got, ok := cells[id]
			if !ok {
				t.Errorf("%d×%d cells lack %s at (%v, %v)", grid.n, grid.n, id, want.X, want.Y)
				continue
			}
			if got != want {
				t.Errorf("%d×%d cells give %s as %+v, Points as %+v", grid.n, grid.n, id, got, want)
			}
		}
	}

	rocks := byStep(whole, "rocks")
	for i, a := range rocks {
		for _, b := range rocks[i+1:] {
			if d := dist(a, b); !(d >= 3-1e-4) {
				t.Errorf("rocks %s and %s are %v apart, want at least 3", a.ID, b.ID, d)
			}
		}
	}
	for _, b := range byStep(whole, "bushes") {
		for _, r := range rocks {
			if d := dist(b, r); !(d >= 2-1e-4) {
				t.Errorf("bush %s is %v from rock %s, want at least 2", b.ID, d, r.ID)
			}
		}
	}
}

// TestPlacementPoissonSeamlessAcrossBorders checks minDistance between points that different cells return, beyond the area any single run covers.
func TestPlacementPoissonSeamlessAcrossBorders(t *testing.T) {
	p := parsePlacementT(t, "version: 1\nseed: 4\nsteps:\n  - id: s\n    sampler: poisson\n    minDistance: 2\n    prefab: p\n")
	var all []procgen.PlacementPoint
	for _, pt := range cellRuns(t, p, procgen.PlacementInput{}, 3, 7) {
		all = append(all, pt)
	}
	if len(all) < 60 {
		t.Fatalf("3×3 cells of 7 at minDistance 2 gave %d points, want a filled area", len(all))
	}
	for i, a := range all {
		for _, b := range all[i+1:] {
			if d := dist(a, b); !(d >= 2-1e-4) {
				t.Errorf("%s and %s are %v apart, want at least 2", a.ID, b.ID, d)
			}
		}
	}
	// No hole wider than twice minDistance away from the outer edge.
	for y := 4.5; y < 17; y++ {
		for x := 4.5; x < 17; x++ {
			probe := procgen.PlacementPoint{X: float32(x), Y: float32(y)}
			near := false
			for _, q := range all {
				if dist(probe, q) <= 4 {
					near = true
					break
				}
			}
			if !near {
				t.Fatalf("no point within 4 of (%v, %v)", x, y)
			}
		}
	}
}

// TestPlacementSurfacePoissonCellsMatchWhole runs a surface step with minDistance, a slope filter and alignToNormal per cell and over the whole heightmap.
func TestPlacementSurfacePoissonCellsMatchWhole(t *testing.T) {
	hm := hillsideHeightmap()
	p := parsePlacementT(t, `version: 1
seed: 23
steps:
  - id: ground
    sampler: surface
    minDistance: 1.5
  - id: trees
    filter: slope
    input: ground
    maxSlope: 30
    rotation: [0, 360]
    alignToNormal: 0.5
    mesh: models/pine.glb
`)
	in := procgen.PlacementInput{Heightmap: hm}
	whole, err := p.Points(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(whole) == 0 {
		t.Fatal("no trees on the hillside")
	}
	cells := cellRuns(t, p, in, 2, 16)
	if len(cells) != len(whole) {
		t.Fatalf("2×2 cells returned %d points, Points %d", len(cells), len(whole))
	}
	for _, want := range whole {
		if got := cells[want.ID]; got != want {
			t.Errorf("cells give %s as %+v, Points as %+v", want.ID, got, want)
		}
	}
}

// TestPlacementDistanceToShapeIsNotSeamless checks that a distanceTo filter whose to step samples each cell on its own is not named as seamless, while its seamless input still keeps each cell's points inside the cell.
func TestPlacementDistanceToShapeIsNotSeamless(t *testing.T) {
	p := parsePlacementT(t, `version: 1
seed: 5
steps:
  - id: ponds
    sampler: shape
    count: 6
    shapes:
      - circle: {x: 10, "y": 10, radius: 9}
  - id: ground
    sampler: poisson
    minDistance: 1.5
  - id: shore
    filter: distanceTo
    input: ground
    to: ponds
    minDistance: 1
    jitter: 0.5
    prefab: reed
`)
	whole := pointsT(t, p, 20, 20)
	if len(whole) == 0 {
		t.Fatal("no reeds over the whole area")
	}
	for i, pt := range whole {
		if want := fmt.Sprintf("shore-%d", i); pt.ID != want {
			t.Fatalf("Points named point %d %s, want %s", i, pt.ID, want)
		}
	}
	cells := cellRuns(t, p, procgen.PlacementInput{Width: 20, Height: 20}, 2, 10)
	if len(cells) == 0 {
		t.Fatal("no reeds in any cell")
	}
	for id := range cells {
		var cx, cy, k int
		if n, err := fmt.Sscanf(id, "shore@%d,%d-%d", &cx, &cy, &k); err != nil || n != 3 {
			t.Errorf("cell point %s is not named by its cell and index", id)
		}
	}
}

// upAngle returns the angle in degrees between world up and the local +Y axis turned by Euler angles in fixed-axis Rz * Ry * Rx order.
func upAngle(rx, ry, rz float32) float64 {
	x, y, z := float64(rx), float64(ry), float64(rz)
	upY := math.Sin(x)*math.Sin(y)*math.Sin(z) + math.Cos(x)*math.Cos(z)
	return math.Acos(max(-1, min(1, upY))) * 180 / math.Pi
}

func TestPlacementTiltAndHeightOffset(t *testing.T) {
	p := parsePlacementT(t, "version: 1\nseed: 2\nsteps:\n  - id: rocks\n    sampler: grid\n    spacing: 2\n    rotation: [0, 360]\n    tilt: [0, 20]\n    heightOffset: [-0.3, -0.1]\n    mesh: rock\n")
	hm := world3d.NewHeightmap(9, 9, 2, 1)
	for i := range hm.Heights {
		hm.Heights[i] = 3
	}
	for _, in := range []procgen.PlacementInput{{Width: 16, Height: 16}, {Width: 16, Height: 16, Heightmap: hm}} {
		pts, err := p.Points(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) != 64 {
			t.Fatalf("got %d points, want 64", len(pts))
		}
		leaning := 0
		for _, pt := range pts {
			if !(pt.Tilt >= 0) || !(pt.Tilt <= 20) || !(pt.TiltAxis >= 0) || !(pt.TiltAxis < 360) {
				t.Errorf("%s tilt %v about %v, want [0, 20] about [0, 360)", pt.ID, pt.Tilt, pt.TiltAxis)
			}
			if !(pt.HeightOffset >= -0.3) || !(pt.HeightOffset <= -0.1) {
				t.Errorf("%s height offset %v, want [-0.3, -0.1]", pt.ID, pt.HeightOffset)
			}
			got := upAngle(pt.Euler3D())
			if !(math.Abs(got-float64(pt.Tilt)) <= 1e-3) {
				t.Errorf("%s leans its up axis %v° from world up, want its tilt %v°", pt.ID, got, pt.Tilt)
			}
			if pt.Tilt > 5 {
				leaning++
			}
		}
		if leaning == 0 {
			t.Error("no point leans more than 5°")
		}
	}

	// A step without tilt keeps an upright up axis.
	flat := parsePlacementT(t, "version: 1\nsteps:\n  - id: a\n    sampler: grid\n    rotation: [0, 360]\n    mesh: rock\n")
	for _, pt := range pointsT(t, flat, 4, 4) {
		if pt.Tilt != 0 || pt.HeightOffset != 0 {
			t.Errorf("%s has tilt %v and height offset %v without either set", pt.ID, pt.Tilt, pt.HeightOffset)
		}
		if a := upAngle(pt.Euler3D()); !(a <= 1e-4) {
			t.Errorf("%s leans %v° without tilt", pt.ID, a)
		}
	}
}

func TestPlacementTiltRelativeToAlignedNormal(t *testing.T) {
	// A plane rising 1 in 1 along X: its normal leans 45° from world up toward -X.
	hm := world3d.NewHeightmap(9, 9, 1, 1)
	for r := range hm.Rows {
		for c := range hm.Cols {
			hm.Heights[r*hm.Cols+c] = float32(c)
		}
	}
	p := parsePlacementT(t, "version: 1\nseed: 9\nsteps:\n  - id: a\n    sampler: grid\n    tilt: [10, 10]\n    alignToNormal: 1\n    mesh: rock\n")
	pts, err := p.Points(procgen.PlacementInput{Width: 8, Height: 8, Heightmap: hm})
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range pts {
		if a := upAngle(pt.Euler3D()); !(a >= 35-1e-3) || !(a <= 55+1e-3) {
			t.Errorf("%s leans %v° from world up, want within 10° of the 45° surface normal", pt.ID, a)
		}
	}
}
