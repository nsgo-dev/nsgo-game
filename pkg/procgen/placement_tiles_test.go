package procgen_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// Global tile IDs of meadowMap's tileset.
const (
	gidGrass uint32 = 1
	gidSand  uint32 = 2
	gidBloom uint32 = 3
	gidWater uint32 = 4
)

// meadowMap returns an 8 by 6 map whose ground layer has grass, sand, blooming grass and water, empty cells in its bottom left corner and one horizontally flipped grass tile at (4, 4). Its tileset declares a biome string and a fertility float; water has no fertility.
func meadowMap() *tilemap.Tilemap {
	ts := &tilemap.Tileset{
		Name:      "meadow",
		FirstGID:  1,
		TileCount: 4,
		CustomDataLayers: []tilemap.CustomDataLayer{
			{Name: "biome", Type: "string"},
			{Name: "fertility", Type: "float"},
		},
		TileCustomData: map[uint32]map[string]any{
			0: {"biome": "grass", "fertility": 1},
			1: {"biome": "sand", "fertility": 0.25},
			2: {"biome": "grass", "fertility": 2.0},
			3: {"biome": "water"},
		},
	}
	m := tilemap.New(8, 6, 16, 16, ts)
	m.Layers = []tilemap.TileLayer{
		tilemap.NewTileLayer("ground", 8, 6, []uint32{
			1, 1, 1, 2, 2, 4, 4, 4,
			1, 3, 1, 2, 2, 4, 4, 4,
			1, 1, 3, 2, 2, 2, 4, 4,
			0, 1, 1, 1, 2, 2, 2, 4,
			0, 0, 1, 3, 1 | tilemap.FlipHorizontal, 2, 2, 2,
			0, 0, 1, 1, 1, 1, 2, 2,
		}),
		tilemap.NewTileLayer("props", 8, 6, nil),
	}
	return m
}

// cellsOf returns the integer cells of a step's points, in their order.
func cellsOf(points []procgen.PlacementPoint, step string) [][2]int {
	var out [][2]int
	for _, pt := range byStep(points, step) {
		out = append(out, [2]int{int(pt.X), int(pt.Y)})
	}
	return out
}

// mapCells lists the cells of m's ground layer, row by row, whose GID without flip flags is one of gids.
func mapCells(m *tilemap.Tilemap, gids ...uint32) [][2]int {
	var out [][2]int
	for row := range m.Height {
		for col := range m.Width {
			if slices.Contains(gids, m.TileAt(0, col, row)&tilemap.TileIDMask) {
				out = append(out, [2]int{col, row})
			}
		}
	}
	return out
}

func meadowPoints(t *testing.T, src string) []procgen.PlacementPoint {
	t.Helper()
	pts, err := parsePlacementT(t, src).Points(procgen.PlacementInput{Width: 8, Height: 6, Tilemap: meadowMap()})
	if err != nil {
		t.Fatal(err)
	}
	return pts
}

func TestPlacementTilesSampler(t *testing.T) {
	m := meadowMap()
	pts := meadowPoints(t, "version: 1\nsteps:\n  - id: grass\n    sampler: tiles\n    layer: ground\n    tiles: [1, 3]\n    prefab: p\n  - id: any\n    sampler: tiles\n    layer: ground\n    prefab: p\n")
	// The flipped grass tile at (4, 4) counts as grass.
	if got, want := cellsOf(pts, "grass"), mapCells(m, gidGrass, gidBloom); !slices.Equal(got, want) {
		t.Errorf("grass cells = %v, want %v", got, want)
	}
	if !slices.Contains(cellsOf(pts, "grass"), [2]int{4, 4}) {
		t.Error("the flipped grass tile at (4, 4) was not sampled")
	}
	if got, want := cellsOf(pts, "any"), mapCells(m, gidGrass, gidSand, gidBloom, gidWater); !slices.Equal(got, want) || len(want) != 43 {
		t.Errorf("cells with any tile = %v (%d), want the %d non-empty cells", got, len(got), len(want))
	}
}

func TestPlacementTilesSamplerCount(t *testing.T) {
	const src = "version: 1\nseed: 5\nsteps:\n  - id: s\n    sampler: tiles\n    count: 4\n    layer: ground\n    tiles: [2]\n    prefab: p\n"
	got := cellsOf(meadowPoints(t, src), "s")
	if len(got) != 4 {
		t.Fatalf("got %d cells, want 4: %v", len(got), got)
	}
	sand := mapCells(meadowMap(), gidSand)
	for _, c := range got {
		if !slices.Contains(sand, c) {
			t.Errorf("cell %v is not sand", c)
		}
	}
	if again := cellsOf(meadowPoints(t, src), "s"); !slices.Equal(again, got) {
		t.Errorf("second run = %v, want %v", again, got)
	}
	// A count above the number of matching cells keeps them all.
	all := cellsOf(meadowPoints(t, "version: 1\nsteps:\n  - id: s\n    sampler: tiles\n    count: 99\n    layer: ground\n    tiles: [3]\n    prefab: p\n"), "s")
	if want := mapCells(meadowMap(), gidBloom); !slices.Equal(all, want) {
		t.Errorf("count above the matches = %v, want %v", all, want)
	}
}

// TestPlacementTilesSamplerChunkedLayer checks that a chunked layer is sampled from its StartX and StartY, as a Tiled infinite map whose first chunk lies left of and above the origin loads it, so tiles at negative coordinates are placed and none past the layer's extent is missed.
func TestPlacementTilesSamplerChunkedLayer(t *testing.T) {
	m := tilemap.NewInfinite(16, 16, meadowMap().Tilesets...)
	l := tilemap.NewChunkedTileLayer("ground", 16)
	l.StartX, l.StartY, l.Width, l.Height = -16, -16, 32, 32
	m.Layers = []tilemap.TileLayer{l}
	want := [][2]int{{-16, -16}, {5, -3}, {-1, 0}, {15, 15}}
	for _, c := range want {
		m.SetTile(0, c[0], c[1], gidSand)
	}
	m.SetTile(0, 3, 3, gidGrass)
	pts, err := parsePlacementT(t, "version: 1\nsteps:\n  - id: s\n    sampler: tiles\n    layer: ground\n    tiles: [2]\n    prefab: p\n").Points(procgen.PlacementInput{Tilemap: m})
	if err != nil {
		t.Fatal(err)
	}
	if got := cellsOf(pts, "s"); !slices.Equal(got, want) {
		t.Errorf("sand cells = %v, want %v", got, want)
	}
}

func TestPlacementTilesSamplerEmptyLayer(t *testing.T) {
	if pts := meadowPoints(t, "version: 1\nsteps:\n  - id: s\n    sampler: tiles\n    layer: props\n    prefab: p\n"); len(pts) != 0 {
		t.Errorf("empty layer gave %d points", len(pts))
	}
}

func TestPlacementAttributeFilter(t *testing.T) {
	const grid = "version: 1\nsteps:\n  - id: g\n    sampler: grid\n  - id: k\n    filter: attribute\n    input: g\n    layer: ground\n"
	m := meadowMap()
	cases := []struct {
		name, fields string
		want         [][2]int
	}{
		{"string", "    attribute: biome\n    values: [sand]\n", mapCells(m, gidSand)},
		{"any of several", "    attribute: biome\n    values: [water, sand]\n", mapCells(m, gidSand, gidWater)},
		// An int custom data value matches a float in the file and a float one an int, and water, with no fertility, matches nothing.
		{"numbers by value", "    attribute: fertility\n    values: [1.0, 2]\n", mapCells(m, gidGrass, gidBloom)},
		{"fraction", "    attribute: fertility\n    values: [0.25]\n", mapCells(m, gidSand)},
		{"type mismatch", "    attribute: biome\n    values: [1, true]\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := cellsOf(meadowPoints(t, grid+c.fields+"    prefab: p\n"), "k")
			if !slices.Equal(got, c.want) {
				t.Errorf("kept %v, want %v", got, c.want)
			}
		})
	}
}

// TestPlacementAttributeFilterCells checks that a point between cells reads the cell its coordinates round down to, and that points off the map or over empty cells are dropped.
func TestPlacementAttributeFilterCells(t *testing.T) {
	const src = "version: 1\nsteps:\n  - id: s\n    sampler: shape\n    count: 400\n    shapes:\n      - polygon: [[-2, -2], [10, -2], [10, 8], [-2, 8]]\n  - id: k\n    filter: attribute\n    input: s\n    layer: ground\n    attribute: biome\n    values: [sand]\n    prefab: p\n"
	m := meadowMap()
	sand := mapCells(m, gidSand)
	pts := meadowPoints(t, src)
	kept := byStep(pts, "k")
	if len(kept) == 0 {
		t.Fatal("no point kept")
	}
	for _, pt := range kept {
		c := [2]int{int(pt.X), int(pt.Y)}
		if !(pt.X >= 0) || !(pt.Y >= 0) || !slices.Contains(sand, c) {
			t.Errorf("kept point (%v, %v) is not on sand", pt.X, pt.Y)
		}
	}
}

func fieldOf(err error) string {
	var le *loaderr.Error
	if errors.As(err, &le) {
		return le.Field
	}
	return ""
}

func TestPlacementTilemapRunErrors(t *testing.T) {
	unbounded := tilemap.New(0, 0, 16, 16)
	unbounded.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("ground", 16)}
	cases := []struct {
		name, src, field string
		m                *tilemap.Tilemap
	}{
		{"tiles without a tilemap", "version: 1\nsteps:\n  - id: s\n    sampler: tiles\n    layer: ground\n    prefab: p\n", "steps[0].layer", nil},
		{"attribute without a tilemap", "version: 1\nsteps:\n  - id: g\n    sampler: grid\n  - id: k\n    filter: attribute\n    input: g\n    layer: ground\n    attribute: biome\n    values: [grass]\n    prefab: p\n", "steps[1].layer", nil},
		{"missing layer", "version: 1\nsteps:\n  - id: s\n    sampler: tiles\n    layer: cliffs\n    prefab: p\n", "steps[0].layer", meadowMap()},
		{"undeclared attribute", "version: 1\nsteps:\n  - id: g\n    sampler: grid\n  - id: k\n    filter: attribute\n    input: g\n    layer: ground\n    attribute: biomes\n    values: [grass]\n    prefab: p\n", "steps[1].attribute", meadowMap()},
		{"unbounded layer", "version: 1\nsteps:\n  - id: s\n    sampler: tiles\n    layer: ground\n    prefab: p\n", "steps[0].layer", unbounded},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pts, err := parsePlacementT(t, c.src).Points(procgen.PlacementInput{Width: 8, Height: 6, Tilemap: c.m})
			if err == nil {
				t.Fatalf("got %d points and no error", len(pts))
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != c.field || le.Fix == "" {
				t.Fatalf("error %v names field %q, want %q with a fix", err, fieldOf(err), c.field)
			}
		})
	}
}

// TestPlacementTilesGolden pins every point of the meadow fixture over meadowMap, which runs the tiles sampler with and without a count and the attribute filter after a poisson step; CI runs it on amd64 and arm64.
func TestPlacementTilesGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/canonical/meadow.placement.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := procgen.ParsePlacement(data)
	if err != nil {
		t.Fatal(err)
	}
	pts, err := p.Points(procgen.PlacementInput{Width: 8, Height: 6, Tilemap: meadowMap()})
	if err != nil {
		t.Fatal(err)
	}
	got := formatPoints(pts)
	const golden = "testdata/meadow.points.txt"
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
		t.Fatalf("meadow points changed; run with -update-placement if intended. Got:\n%s", got)
	}
	for _, step := range []string{"flowers", "bushes", "beach"} {
		if len(byStep(pts, step)) == 0 {
			t.Errorf("step %s returned no points", step)
		}
	}
}
