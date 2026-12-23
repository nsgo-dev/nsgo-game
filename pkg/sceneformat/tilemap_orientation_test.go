package sceneformat_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// projectedScene places an inline 4 by 3 layered grid of caveTileset beside a Tiled map of the same size; %s is the inline grid's orientation fields.
const projectedScene = `version: 4
name: Projected
layers:
  - name: inline
    tilemap:
      tileWidth: 32
      tileHeight: 24
      width: 4
      height: 3
%s      tilesetFile: tilesets/cave.tileset.yaml
      tileLayers:
        - name: floor
          rows:
            - 0 0 0 0
            - 0 . 1 0
            - 0 0 0 0
  - name: single
    tilemap:
      tileWidth: 32
      tileHeight: 24
      width: 4
      height: 3
%s      tilesetFile: tilesets/cave.tileset.yaml
      data: [1, 1, 1, 1, 1, 0, 2, 1, 1, 1, 1, 1]
  - name: source
    tilemap:
      source: maps/level.tmx
`

// projectedTMX is a 4 by 3 Tiled map with no tilesets; %s is its orientation attributes.
const projectedTMX = `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" tiledversion="1.10.2" %s renderorder="right-down" width="4" height="3" tilewidth="32" tileheight="24" infinite="0" nextlayerid="2" nextobjectid="1">
 <layer id="1" name="floor" width="4" height="3">
  <data encoding="csv">
0,0,0,0,
0,0,0,0,
0,0,0,0
</data>
 </layer>
</map>
`

func TestInlineTilemapOrientationMatchesTiled(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, tmx string
		want            tilemap.Orientation
	}{
		{"isometric", "orientation: isometric", `orientation="isometric"`, tilemap.OrientationIsometric},
		{"staggered_y_odd", "orientation: staggered\nstaggerAxis: y\nstaggerIndex: odd", `orientation="staggered" staggeraxis="y" staggerindex="odd"`, tilemap.OrientationStaggered},
		{"staggered_x_even", "orientation: staggered\nstaggerAxis: x\nstaggerIndex: even", `orientation="staggered" staggeraxis="x" staggerindex="even"`, tilemap.OrientationStaggered},
		{"hexagonal_y_odd", "orientation: hexagonal\nstaggerAxis: y\nhexSideLength: 10", `orientation="hexagonal" staggeraxis="y" staggerindex="odd" hexsidelength="10"`, tilemap.OrientationHexagonal},
		{"hexagonal_x_even", "orientation: hexagonal\nstaggerAxis: x\nstaggerIndex: even\nhexSideLength: 14", `orientation="hexagonal" staggeraxis="x" staggerindex="even" hexsidelength="14"`, tilemap.OrientationHexagonal},
		{"hexagonal_defaults", "orientation: hexagonal", `orientation="hexagonal" staggeraxis="y" staggerindex="odd"`, tilemap.OrientationHexagonal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields strings.Builder
			for line := range strings.SplitSeq(tc.yaml, "\n") {
				fields.WriteString("      " + line + "\n")
			}
			src := fmt.Sprintf(projectedScene, fields.String(), fields.String())
			doc, err := sceneformat.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			encoded, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			reparsed, err := sceneformat.Parse(encoded)
			if err != nil {
				t.Fatalf("Parse of encoded scene: %v", err)
			}
			for i := range 2 {
				if got, want := reparsed.Layers[i].Tilemap, doc.Layers[i].Tilemap; !reflect.DeepEqual(got, want) {
					t.Fatalf("layer %d tilemap after Encode = %+v, want %+v", i, got, want)
				}
			}
			fsys := layeredProject()
			fsys["maps/level.tmx"] = &fstest.MapFile{Data: fmt.Appendf(nil, projectedTMX, tc.tmx)}
			built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			want := built.Layer("source").Map
			if want.Orientation != tc.want {
				t.Fatalf("Tiled map orientation = %v, want %v", want.Orientation, tc.want)
			}
			in, err := sceneformat.ExtractPlacementInput(doc, sceneformat.PlacementSceneOptions{FS: fsys})
			if err != nil {
				t.Fatalf("ExtractPlacementInput: %v", err)
			}
			if got := in.Tilemap; got == nil || got.Orientation != want.Orientation || got.StaggerAxis != want.StaggerAxis || got.StaggerIndex != want.StaggerIndex || got.HexSideLength != want.HexSideLength {
				t.Fatal("placement tilemap does not carry the inline grid's orientation fields")
			}
			for _, layer := range []string{"inline", "single"} {
				got := built.Layer(layer).Map
				if got == nil {
					t.Fatalf("layer %s built no tilemap.Tilemap", layer)
				}
				if got.Orientation != want.Orientation || got.StaggerAxis != want.StaggerAxis || got.StaggerIndex != want.StaggerIndex || got.HexSideLength != want.HexSideLength {
					t.Fatalf("layer %s projection = (%v, %v, %v, %v), want (%v, %v, %v, %v)", layer, got.Orientation, got.StaggerAxis, got.StaggerIndex, got.HexSideLength, want.Orientation, want.StaggerAxis, want.StaggerIndex, want.HexSideLength)
				}
				if g, w := got.WorldBounds(), want.WorldBounds(); g != w {
					t.Fatalf("layer %s WorldBounds = %+v, want %+v", layer, g, w)
				}
				for row := -1; row <= 3; row++ {
					for col := -1; col <= 4; col++ {
						if g, w := got.TileToWorld(col, row), want.TileToWorld(col, row); g != w {
							t.Fatalf("layer %s TileToWorld(%d, %d) = %+v, want %+v", layer, col, row, g, w)
						}
						p := want.TileOrigin(col, row)
						gc, gr := got.WorldToTile(p)
						if wc, wr := want.WorldToTile(p); gc != wc || gr != wr {
							t.Fatalf("layer %s WorldToTile(%+v) = (%d, %d), want (%d, %d)", layer, p, gc, gr, wc, wr)
						}
						if tc.want == tilemap.OrientationHexagonal && got.HexNeighbors(col, row) != want.HexNeighbors(col, row) {
							t.Fatalf("layer %s HexNeighbors(%d, %d) = %v, want %v", layer, col, row, got.HexNeighbors(col, row), want.HexNeighbors(col, row))
						}
					}
				}
			}
		})
	}
}

func TestInlineTilemapWithoutOrientationStaysOrthogonal(t *testing.T) {
	built, _ := buildLayered(t, layeredProject())
	m := built.Layer("ground").Map
	if m.Orientation != tilemap.OrientationOrthogonal || m.StaggerAxis != tilemap.StaggerY || m.StaggerIndex != tilemap.StaggerOdd || m.HexSideLength != 0 {
		t.Fatalf("projection = (%v, %v, %v, %v), want orthogonal defaults", m.Orientation, m.StaggerAxis, m.StaggerIndex, m.HexSideLength)
	}
	if got := m.TileToWorld(1, 1); got.X != 24 || got.Y != 24 {
		t.Fatalf("TileToWorld(1, 1) = %+v, want (24, 24)", got)
	}
}

func TestInlineTilemapOrientationFromTilemapResolver(t *testing.T) {
	// A grid a TilemapResolver loads keeps its orientation fields, as one written inline does.
	res := resolverOf{
		ext: externalResolver{AtlasMap: caveResolver, maps: map[string]*sceneformat.TilemapDoc{
			"maps/level.tmx": {Orientation: "staggered", StaggerAxis: "x", TileWidth: 32, TileHeight: 16, Width: 2, Height: 2, TilesetFile: "tilesets/cave.tileset.yaml", Data: []int{1, 1, 1, 1}},
			"maps/bad.tmx":   {Orientation: "isometric", TileWidth: 32, TileHeight: 16, Width: 1, Height: 1, Tileset: "cave_tiles", Data: []int{1}},
		}},
		fs: sceneformat.FSAssets{FS: layeredProject()},
	}
	doc, err := sceneformat.Parse([]byte("version: 1\nlayers:\n  - name: ground\n    tilemap:\n      source: maps/level.tmx\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatal(err)
	}
	if m := built.Layer("ground").Map; m == nil || m.Orientation != tilemap.OrientationStaggered || m.StaggerAxis != tilemap.StaggerX {
		t.Fatalf("ground map = %+v, want a staggered x map", m)
	}
	doc.Layers[0].Tilemap.Source = "maps/bad.tmx"
	if _, err := sceneformat.Build(doc, res); err == nil || !strings.Contains(err.Error(), "always orthogonal") {
		t.Fatalf("Build of an isometric atlas grid = %v, want an orthogonal-only error", err)
	}
}

func TestInlineTilemapOrientationValidation(t *testing.T) {
	const head = "version: 4\nlayers:\n  - name: a\n    tilemap:\n      tileWidth: 16\n      tileHeight: 16\n      width: 1\n      height: 1\n"
	const layered = "      tilesetFile: t.tileset.yaml\n      tileLayers:\n        - name: f\n          rows: [\".\"]\n"
	const atlas = "      tileset: cave_tiles\n      data: [0]\n"
	cases := []struct {
		name, yaml, want string
		line             int
	}{
		{"version_3", strings.Replace(head, "version: 4", "version: 3", 1) + "      orientation: isometric\n" + layered, "need version 4, not 3", 9},
		{"unknown_orientation", head + "      orientation: diamond\n" + layered, `orientation "diamond" must be orthogonal, isometric, staggered or hexagonal`, 9},
		{"unknown_stagger_axis", head + "      orientation: staggered\n      staggerAxis: z\n" + layered, `staggerAxis "z" must be x or y`, 10},
		{"unknown_stagger_index", head + "      orientation: hexagonal\n      staggerIndex: middle\n" + layered, `staggerIndex "middle" must be odd or even`, 10},
		{"stagger_axis_on_isometric", head + "      orientation: isometric\n      staggerAxis: x\n" + layered, "staggerAxis needs a staggered or hexagonal orientation, not isometric", 10},
		{"stagger_index_on_orthogonal", head + "      staggerIndex: even\n" + layered, "staggerIndex needs a staggered or hexagonal orientation, not orthogonal", 9},
		{"hex_side_on_orthogonal", head + "      orientation: orthogonal\n      hexSideLength: 8\n" + layered, "hexSideLength needs a hexagonal orientation, not orthogonal", 10},
		{"hex_side_on_isometric", head + "      orientation: isometric\n      hexSideLength: 8\n" + layered, "hexSideLength needs a hexagonal orientation, not isometric", 10},
		{"hex_side_on_staggered", head + "      orientation: staggered\n      hexSideLength: 8\n" + layered, "hexSideLength needs a hexagonal orientation, not staggered", 10},
		{"negative_hex_side", head + "      orientation: hexagonal\n      hexSideLength: -1\n" + layered, "hexSideLength -1 must be finite and non-negative", 10},
		{"atlas_grid", head + "      orientation: isometric\n" + atlas, "a grid of atlas frames (tileset) is always orthogonal", 9},
		{"ref", "version: 4\ntilemaps:\n  g:\n    tileWidth: 16\n    tileHeight: 16\n    width: 1\n    height: 1\n    tileset: cave_tiles\n    data: [0]\nlayers:\n  - name: a\n    tilemap:\n      ref: g\n      orientation: isometric\n", "cannot set orientation on a ref tilemap", 14},
		{"source", "version: 4\nlayers:\n  - name: a\n    tilemap:\n      source: maps/level.tmx\n      staggerAxis: x\n", `cannot set staggerAxis on a source tilemap; the map "maps/level.tmx" sets its own orientation`, 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatal("Parse succeeded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
			if le, ok := loaderr.As(err); !ok || le.Line != tc.line {
				t.Fatalf("error %q is not at line %d", err, tc.line)
			}
		})
	}
	// An atlas grid may still name the orthogonal orientation it always has.
	if _, err := sceneformat.Parse([]byte(head + "      orientation: orthogonal\n" + atlas)); err != nil {
		t.Fatalf("Parse of an orthogonal atlas grid: %v", err)
	}
}

func TestInlineTilemapOrientationMerges(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: a\n    tilemap:\n      tileWidth: 16\n      tileHeight: 16\n      width: 1\n      height: 1\n      orientation: hexagonal\n      tilesetFile: t.tileset.yaml\n      tileLayers:\n        - name: f\n          rows: [\".\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	base, ours, theirs := doc.Clone(), doc.Clone(), doc.Clone()
	ours.Layers[0].Tilemap.StaggerAxis = "x"
	theirs.Layers[0].Tilemap.HexSideLength = 6
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected merge conflicts: %+v", res.Conflicts)
	}
	if got := res.Doc.Layers[0].Tilemap; got.Orientation != "hexagonal" || got.StaggerAxis != "x" || got.HexSideLength != 6 {
		t.Fatalf("merged tilemap = %+v, want hexagonal, staggerAxis x, hexSideLength 6", got)
	}
	ours, theirs = doc.Clone(), doc.Clone()
	ours.Layers[0].Tilemap.Orientation = "staggered"
	theirs.Layers[0].Tilemap.Orientation = "isometric"
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !res.HasConflicts() || res.Conflicts[0].Field != "tilemap.orientation" {
		t.Fatalf("conflicts = %+v, want one on tilemap.orientation", res.Conflicts)
	}
}

func TestStreamedTilemapOrientation(t *testing.T) {
	// A grid streamed from chunk files lays its cells out as the same grid held inline does.
	const fields = "      orientation: hexagonal\n      staggerAxis: x\n      staggerIndex: even\n      hexSideLength: 8\n"
	project := func(scene string) string {
		return strings.Replace(strings.Replace(scene, "version: 2", "version: 4", 1), "      tilesetFile:", fields+"      tilesetFile:", 1)
	}
	fsys := wideProject(t)
	fsys["inline.scene.yaml"] = &fstest.MapFile{Data: []byte(project(wideInlineScene))}
	fsys["streamed.scene.yaml"] = &fstest.MapFile{Data: []byte(project(wideStreamedScene))}
	inline := buildScene(t, fsys, "inline.scene.yaml").Layer("ground").Map
	streamed := buildScene(t, fsys, "streamed.scene.yaml").Layer("ground").Map
	if streamed.Orientation != tilemap.OrientationHexagonal || streamed.StaggerAxis != tilemap.StaggerX || streamed.StaggerIndex != tilemap.StaggerEven || streamed.HexSideLength != 8 {
		t.Fatalf("streamed projection = (%v, %v, %v, %v), want hexagonal x even 8", streamed.Orientation, streamed.StaggerAxis, streamed.StaggerIndex, streamed.HexSideLength)
	}
	for row := range 4 {
		for col := range 8 {
			if g, w := streamed.TileToWorld(col, row), inline.TileToWorld(col, row); g != w {
				t.Fatalf("streamed TileToWorld(%d, %d) = %+v, want %+v", col, row, g, w)
			}
		}
	}

	const head = "version: 4\nlayers:\n  - name: a\n    tilemap:\n      tileWidth: 16\n      tileHeight: 16\n      tilesetFile: t.tileset.yaml\n"
	const rest = "      chunks:\n        dir: maps/a.chunks\n        size: 16\n      tileLayers:\n        - name: floor\n"
	for _, tc := range []struct {
		name, yaml, want string
		line             int
	}{
		{"unknown_orientation", head + "      orientation: diamond\n" + rest, `orientation "diamond" must be`, 8},
		{"hex_side_on_isometric", head + "      orientation: isometric\n      hexSideLength: 8\n" + rest, "hexSideLength needs a hexagonal orientation, not isometric", 9},
	} {
		_, err := sceneformat.Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: Parse = %v, want an error mentioning %q", tc.name, err, tc.want)
		}
		if le, ok := loaderr.As(err); !ok || le.Line != tc.line {
			t.Fatalf("%s: error %q is not at line %d", tc.name, err, tc.line)
		}
	}
}
