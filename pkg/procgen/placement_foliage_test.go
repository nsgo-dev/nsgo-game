package procgen_test

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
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
				h = -2 + float32(float32(c-10)*0.5)
			case c <= 20:
				h = 0
			default:
				h = float32(float32(c-20) * 0.5)
			}
			hm.Heights[r*hm.Cols+c] = h
		}
	}
	return hm
}

// coastFoliage has three layers with their own seeds: reeds below sea level, stones on flat ground thinned by a density map, and unconstrained grass aligned to the terrain.
func coastFoliage() (*world3d.FoliageDoc, *world3d.DensityMap) {
	dm := world3d.NewDensityMap(4, 4)
	for i := range dm.Data {
		dm.Data[i] = float32(1+i%4) / 4
	}
	return &world3d.FoliageDoc{
		Version: world3d.FoliageFormatVersion,
		Layers: []world3d.FoliageLayerDoc{
			{Name: "reeds", Mesh: "models/reed.glb", Density: 1.2, MinScale: 0.8, MaxScale: 1.2, MaxHeight: new(float32(0)), Seed: 5},
			{Name: "stones", Mesh: "models/stone.glb", Spacing: 1.5, MinScale: 0.9, MaxSlopeDeg: new(float32(0)), DensityMap: "maps/stones.png", Seed: 1234},
			{Name: "grass", Mesh: "models/grass.glb", Density: 0.8, AlignToNormal: 0.5, Seed: 77},
		},
	}, dm
}

// scatteredTransforms returns every instance transform in f ordered by world Z and then X, the order procgen gives a step's points.
func scatteredTransforms(t *testing.T, f *world3d.FoliageField) []math3d.Mat4 {
	t.Helper()
	view := math3d.LookAt(math3d.Vec3{X: 16, Y: 200, Z: 16}, math3d.Vec3{X: 16, Y: 0, Z: 16}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	proj := math3d.Ortho(-60, 60, -60, 60, 1, 400)
	frustum := math3d.FrustumFromMat4(proj.Mul(view))
	vis := f.CollectVisible(math3d.Vec3{X: 16, Y: 1, Z: 16}, frustum, world3d.QualityProfile{DensityScale: 1, FadeStartRatio: 1}, nil)
	if len(vis) != f.TotalCount() {
		t.Fatalf("collected %d of %d instances", len(vis), f.TotalCount())
	}
	out := make([]math3d.Mat4, len(vis))
	for i, inst := range vis {
		out[i] = inst.Transform
	}
	slices.SortFunc(out, func(a, b math3d.Mat4) int {
		if c := cmp.Compare(a[14], b[14]); c != 0 {
			return c
		}
		return cmp.Compare(a[12], b[12])
	})
	return out
}

func TestPlacementFromFoliageMatchesScatter(t *testing.T) {
	hm := coastHeightmap()
	doc, dm := coastFoliage()
	fields, err := doc.ScatterAll(hm, math3d.AABB{}, world3d.FoliageBuildOptions{
		LoadDensityMap: func(string) (*world3d.DensityMap, error) { return dm, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := procgen.PlacementFromFoliage(doc)
	if err != nil {
		t.Fatal(err)
	}
	pts, err := p.Points(procgen.PlacementInput{Heightmap: hm, DensityMaps: map[string]*world3d.DensityMap{"stones": dm}})
	if err != nil {
		t.Fatal(err)
	}

	for i, l := range doc.Layers {
		want := scatteredTransforms(t, fields[i])
		got := byStep(pts, l.Name)
		if len(want) == 0 || len(got) != len(want) {
			t.Fatalf("layer %q: procgen placed %d instances, world3d.Scatter %d", l.Name, len(got), len(want))
		}
		for j, pt := range got {
			m := want[j]
			if pt.X != m[12] || pt.Y != m[14] {
				t.Fatalf("layer %q instance %d: procgen at (%v, %v), Scatter at (%v, %v)", l.Name, j, pt.X, pt.Y, m[12], m[14])
			}
			if !math3d.ApproxEqual(pt.Height, m[13], 1e-4) {
				t.Errorf("layer %q instance %d: procgen height %v, Scatter %v", l.Name, j, pt.Height, m[13])
			}
			scale := float32(math.Sqrt(float64(m[0]*m[0] + m[1]*m[1] + m[2]*m[2])))
			if !math3d.ApproxEqual(pt.Scale, scale, 1e-4) {
				t.Errorf("layer %q instance %d: procgen scale %v, Scatter %v", l.Name, j, pt.Scale, scale)
			}
			if l.AlignToNormal == 0 {
				rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(float64(pt.Rotation)*math.Pi/180))
				tr := math3d.TRS(math3d.Vec3{X: pt.X, Y: pt.Height, Z: pt.Y}, rot, math3d.Vec3{X: pt.Scale, Y: pt.Scale, Z: pt.Scale})
				if !tr.ApproxEqual(m, 1e-3) {
					t.Errorf("layer %q instance %d: procgen transform %v, Scatter %v", l.Name, j, tr, m)
				}
			}
		}
	}

	for _, pt := range byStep(pts, "reeds") {
		if !(pt.Height <= 0) {
			t.Errorf("reeds point at height %v above maxHeight 0", pt.Height)
		}
	}
	above := 0
	for _, pt := range byStep(pts, "grass") {
		if pt.Height > 0 {
			above++
		}
	}
	if above == 0 {
		t.Error("grass with no height limit placed nothing above 0")
	}
}

func TestPlacementFromFoliageCellsMatchFullRun(t *testing.T) {
	hm := coastHeightmap()
	doc, dm := coastFoliage()
	p, err := procgen.PlacementFromFoliage(doc)
	if err != nil {
		t.Fatal(err)
	}
	in := procgen.PlacementInput{Heightmap: hm, DensityMaps: map[string]*world3d.DensityMap{"stones": dm}}
	full, err := p.Points(in)
	if err != nil {
		t.Fatal(err)
	}
	type key struct {
		step                          string
		x, y, height, rotation, scale float32
	}
	keyOf := func(pt procgen.PlacementPoint) key {
		return key{pt.Step, pt.X, pt.Y, pt.Height, pt.Rotation, pt.Scale}
	}
	want := make(map[key]int, len(full))
	for _, pt := range full {
		want[keyOf(pt)]++
	}
	got := make(map[key]int, len(full))
	// The cells split the map off the 16 m chunk grid on X and on it on Z.
	xs, zs := []float64{0, 10, 40}, []float64{0, 16, 40}
	for cy := range 2 {
		for cx := range 2 {
			cell := procgen.PlacementCell{X: cx, Y: cy, MinX: xs[cx], MaxX: xs[cx+1], MinY: zs[cy], MaxY: zs[cy+1]}
			pts, err := p.PointsForCell(in, cell)
			if err != nil {
				t.Fatal(err)
			}
			for _, pt := range pts {
				got[keyOf(pt)]++
			}
		}
	}
	if len(got) != len(want) {
		t.Fatalf("cells placed %d distinct points, full run %d", len(got), len(want))
	}
	for k, n := range want {
		if got[k] != n {
			t.Fatalf("point %+v appears %d times across cells, %d in the full run", k, got[k], n)
		}
	}
}

// A foliage surface step's candidates carry no world anchor, so its PointsForCell points must still get unique cell-scoped IDs rather than an empty seamless anchor.
func TestPlacementFromFoliageCellIDsUnique(t *testing.T) {
	hm := coastHeightmap()
	doc, dm := coastFoliage()
	p, err := procgen.PlacementFromFoliage(doc)
	if err != nil {
		t.Fatal(err)
	}
	in := procgen.PlacementInput{Heightmap: hm, DensityMaps: map[string]*world3d.DensityMap{"stones": dm}}
	seen := make(map[string]bool)
	for cy := range 2 {
		for cx := range 2 {
			cell := procgen.PlacementCell{X: cx, Y: cy, MinX: float64(cx * 20), MaxX: float64(cx*20 + 20), MinY: float64(cy * 20), MaxY: float64(cy*20 + 20)}
			pts, err := p.PointsForCell(in, cell)
			if err != nil {
				t.Fatal(err)
			}
			for _, pt := range pts {
				if strings.HasSuffix(pt.ID, "@") || seen[pt.ID] {
					t.Fatalf("cell (%d, %d) point %q: want a unique cell-scoped ID", cx, cy, pt.ID)
				}
				seen[pt.ID] = true
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("foliage cells placed no points")
	}
}
