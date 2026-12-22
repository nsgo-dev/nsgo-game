package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

const (
	caveTilesetYAML = `version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 2
tileCount: 4
tiles:
  - id: 0
    solid: true
`
	propsTilesetYAML = `version: 1
tileWidth: 16
tileHeight: 16
atlas: actors
frames:
  - hero
`
	layeredScene = `version: 2
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 3
      height: 1
      tilesetFile: tilesets/cave.tileset.yaml
      tileLayers:
        - name: floor
          rows:
            - 0 1h 3
  - name: props
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/props.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0"
  - name: world
    tilemap:
      source: world.ldtk
      level: Level_0
`
)

// tilesetProject is project with YAML tilesets, one cut from a grid image and one of atlas frames, and a scene that places their tiles in layered grids beside an LDtk level.
func tilesetProject(t *testing.T) fstest.MapFS {
	fsys := project(t)
	fsys["tilesets/cave.tileset.yaml"] = &fstest.MapFile{Data: []byte(caveTilesetYAML)}
	fsys["tilesets/props.tileset.yaml"] = &fstest.MapFile{Data: []byte(propsTilesetYAML)}
	fsys["tiles/cave.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 32)}
	fsys["scenes/layered.scene.yaml"] = &fstest.MapFile{Data: []byte(layeredScene)}
	return fsys
}

func TestYAMLTilesetsAndLayeredTilemaps(t *testing.T) {
	r := mustCheck(t, tilesetProject(t))
	if !r.OK() {
		t.Fatalf("problems in a clean project:\n%s", problems(r))
	}
	if r.Scenes != 2 || r.Tilesets != 3 {
		t.Fatalf("counted %d scenes and %d tilesets, want 2 and 3", r.Scenes, r.Tilesets)
	}

	cases := []struct {
		name, file, old, new  string
		wantFile, marker, msg string
	}{
		{"tile outside the tileset", "scenes/layered.scene.yaml", "- 0 1h 3", "- 0 1h 4", "scenes/layered.scene.yaml", "- 0 1h 4", `tile layer "floor" row 0 column 2 places tile 4, but tileset "tilesets/cave.tileset.yaml" (tilesets/cave.tileset.yaml) has 4 tiles`},
		{"missing tileset file", "scenes/layered.scene.yaml", "tilesetFile: tilesets/cave.tileset.yaml", "tilesetFile: tilesets/rock.tileset.yaml", "scenes/layered.scene.yaml", "tilesets/rock.tileset.yaml", `tileset file "tilesets/rock.tileset.yaml": not found`},
		{"invalid tileset", "tilesets/cave.tileset.yaml", "columns: 2", "columns: 0", "tilesets/cave.tileset.yaml", "columns: 0", "columns 0 must be positive"},
		{"tileset unknown field", "tilesets/cave.tileset.yaml", "name: cave", "name: cave\nsize: 3", "tilesets/cave.tileset.yaml", "size: 3", "field size not found"},
		{"missing tileset image", "tilesets/cave.tileset.yaml", "image: tiles/cave.png", "image: tiles/rock.png", "tilesets/cave.tileset.yaml", "image:", `tileset image "tiles/rock.png": not found`},
		{"tileset image too small", "tilesets/cave.tileset.yaml", "tileCount: 4", "tileCount: 6", "tilesets/cave.tileset.yaml", "image:", `tileset image "tiles/cave.png" is 32x32, smaller than the 32x48`},
		{"tileset frame not in atlas", "tilesets/props.tileset.yaml", "  - hero", "  - hero\n  - villain", "tilesets/props.tileset.yaml", "- villain", `frame "villain" is not in tileset atlas "actors" (atlases/actors.json)`},
		{"unknown tileset atlas", "tilesets/props.tileset.yaml", "atlas: actors", "atlas: heroes", "tilesets/props.tileset.yaml", "atlas: heroes", `tileset atlas "heroes" not found`},
		{"unknown ldtk level", "scenes/layered.scene.yaml", "level: Level_0", "level: Level_9", "scenes/layered.scene.yaml", "level: Level_9", `tilemap level "Level_9"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := tilesetProject(t)
			text := string(fsys[tc.file].Data)
			if !strings.Contains(text, tc.old) {
				t.Fatalf("%s does not contain %q", tc.file, tc.old)
			}
			fsys[tc.file] = &fstest.MapFile{Data: []byte(strings.Replace(text, tc.old, tc.new, 1))}
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 {
				t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
			}
			p := r.Problems[0]
			want := lineOf(t, string(fsys[tc.wantFile].Data), tc.marker)
			if p.File != tc.wantFile || p.Line != want || !strings.Contains(p.Message, tc.msg) {
				t.Fatalf("problem %q, want %s:%d with %q", p, tc.wantFile, want, tc.msg)
			}
		})
	}
}

func TestInlineTilesetFileChecksBrokenRefAndOutOfRangeTile(t *testing.T) {
	const inlineScene = `version: 2
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tilesetFile: tilesets/cave.tileset.yaml
      data: [1, 4]
`
	fsys := tilesetProject(t)
	fsys["scenes/inline_ts.scene.yaml"] = &fstest.MapFile{Data: []byte(inlineScene)}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("clean inline tilesetFile scene reported problems:\n%s", problems(r))
	}

	// Broken tilesetFile reference reports file and line.
	broken := tilesetProject(t)
	broken["scenes/inline_ts.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(inlineScene, "tilesets/cave.tileset.yaml", "tilesets/missing.tileset.yaml", 1))}
	r := mustCheck(t, broken)
	if len(r.Problems) != 1 {
		t.Fatalf("broken tilesetFile: got %d problems, want 1:\n%s", len(r.Problems), problems(r))
	}
	wantLine := lineOf(t, string(broken["scenes/inline_ts.scene.yaml"].Data), "tilesets/missing.tileset.yaml")
	if p := r.Problems[0]; p.File != "scenes/inline_ts.scene.yaml" || p.Line != wantLine || !strings.Contains(p.Message, `tileset file "tilesets/missing.tileset.yaml": not found`) {
		t.Fatalf("broken tilesetFile problem = %q, want scenes/inline_ts.scene.yaml:%d", p, wantLine)
	}

	// Out-of-range tile ID in flat data reports file and line.
	oob := tilesetProject(t)
	oob["scenes/inline_ts.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(inlineScene, "[1, 4]", "[1, 9]", 1))}
	r2 := mustCheck(t, oob)
	if len(r2.Problems) != 1 {
		t.Fatalf("out-of-range data tile: got %d problems, want 1:\n%s", len(r2.Problems), problems(r2))
	}
	wantDataLine := lineOf(t, string(oob["scenes/inline_ts.scene.yaml"].Data), "data:")
	if p := r2.Problems[0]; p.File != "scenes/inline_ts.scene.yaml" || p.Line != wantDataLine || !strings.Contains(p.Message, "outside tileset") {
		t.Fatalf("out-of-range problem = %q, want scenes/inline_ts.scene.yaml:%d", p, wantDataLine)
	}
}

const (
	caveTMX = `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" renderorder="right-down" width="2" height="1" tilewidth="16" tileheight="16" infinite="0">
 <tileset firstgid="1" source="tilesets/cave.tsx"/>
 <layer id="1" name="ground" width="2" height="1">
  <data encoding="csv">1,2</data>
 </layer>
</map>
`
	caveTSX = `<?xml version="1.0" encoding="UTF-8"?>
<tileset version="1.10" name="cave" tilewidth="16" tileheight="16" tilecount="2" columns="2">
 <image source="../art/cave.png" width="32" height="16"/>
</tileset>
`
)

func TestTMXTilemapSources(t *testing.T) {
	tmxProject := func() fstest.MapFS {
		fsys := project(t)
		fsys["maps/cave.tmx"] = &fstest.MapFile{Data: []byte(caveTMX)}
		fsys["maps/tilesets/cave.tsx"] = &fstest.MapFile{Data: []byte(caveTSX)}
		fsys["maps/art/cave.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 16)}
		fsys["scenes/cave.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nlayers:\n  - name: ground\n    tilemap:\n      source: maps/cave.tmx\n")}
		return fsys
	}
	r := mustCheck(t, tmxProject())
	if !r.OK() {
		t.Fatalf("problems in a clean project:\n%s", problems(r))
	}
	if r.Maps != 3 {
		t.Fatalf("counted %d maps, want 3", r.Maps)
	}

	for _, tc := range []struct {
		name, file, old, new, msg string
	}{
		{"missing external tileset", "maps/cave.tmx", "tilesets/cave.tsx", "tilesets/rock.tsx", "rock.tsx"},
		{"missing tileset image", "maps/tilesets/cave.tsx", "../art/cave.png", "../art/rock.png", `image "art/rock.png": not found`},
		{"not a map", "maps/cave.tmx", "<map ", "<mop ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := tmxProject()
			text := string(fsys[tc.file].Data)
			if !strings.Contains(text, tc.old) {
				t.Fatalf("%s does not contain %q", tc.file, tc.old)
			}
			fsys[tc.file] = &fstest.MapFile{Data: []byte(strings.Replace(text, tc.old, tc.new, 1))}
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 || r.Problems[0].File != "maps/cave.tmx" || !strings.Contains(r.Problems[0].Message, tc.msg) {
				t.Fatalf("want one problem in maps/cave.tmx with %q:\n%s", tc.msg, problems(r))
			}
		})
	}
}

func TestYAMLTilesetV2SceneTilesAndAlternatives(t *testing.T) {
	v2Tileset := `version: 2
name: dungeon
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 2
tileCount: 4
customData:
  - {name: damage, type: int, default: 0}
scenes:
  - {id: 200, scene: scenes/torch.scene.yaml}
tiles:
  - id: 0
    data: {damage: 2}
    alternatives:
      - {alt: 1, tint: "#a0c0ff", z: 1}
`
	torchScene := `version: 4
layers:
  - name: main
    objects:
      - id: flame
        x: 8
        y: 8
`
	roomScene := `version: 4
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 3
      height: 1
      tilesetFile: tilesets/dungeon.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0 0a1 200"
`
	baseFS := func() fstest.MapFS {
		fsys := project(t)
		fsys["tiles/cave.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 32)}
		fsys["tilesets/dungeon.tileset.yaml"] = &fstest.MapFile{Data: []byte(v2Tileset)}
		fsys["scenes/torch.scene.yaml"] = &fstest.MapFile{Data: []byte(torchScene)}
		fsys["scenes/dungeon.scene.yaml"] = &fstest.MapFile{Data: []byte(roomScene)}
		return fsys
	}
	r := mustCheck(t, baseFS())
	if !r.OK() {
		t.Fatalf("clean v2 tileset project reported problems:\n%s", problems(r))
	}
	if r.Scenes != 3 {
		t.Fatalf("r.Scenes = %d, want 3 (scene tiles must not be double-counted)", r.Scenes)
	}

	// Missing scene tile target reports file and line in tileset.
	missingSceneFS := baseFS()
	delete(missingSceneFS, "scenes/torch.scene.yaml")
	r = mustCheck(t, missingSceneFS)
	if len(r.Problems) != 1 || r.Problems[0].File != "tilesets/dungeon.tileset.yaml" || !strings.Contains(r.Problems[0].Message, `scene tile "scenes/torch.scene.yaml": not found`) {
		t.Fatalf("missing scene tile problems:\n%s", problems(r))
	}

	// Fault in a scene tile's scene file is reported once, not duplicated.
	badTileSceneFS := baseFS()
	badTileSceneFS["scenes/torch.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: flame\n        sprite:\n          atlas: missing_atlas\n          frame: spark\n")}
	r = mustCheck(t, badTileSceneFS)
	if len(r.Problems) != 1 || r.Problems[0].File != "scenes/torch.scene.yaml" {
		t.Fatalf("expected 1 problem in scenes/torch.scene.yaml:\n%s", problems(r))
	}

	// Unknown alternative suffix reports file and line in scene.
	badAltFS := baseFS()
	badAltFS["scenes/dungeon.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(roomScene, "0a1", "0a9", 1))}
	r = mustCheck(t, badAltFS)
	if len(r.Problems) != 1 || r.Problems[0].File != "scenes/dungeon.scene.yaml" || !strings.Contains(r.Problems[0].Message, "alternative 9") {
		t.Fatalf("unknown alternative problems:\n%s", problems(r))
	}
}

// streamedScene streams the floor and deco layers of caveTilesetYAML tiles from 2 by 2 chunk files in maps/cave.chunks.
const streamedScene = `version: 2
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      tilesetFile: tilesets/cave.tileset.yaml
      chunks:
        dir: maps/cave.chunks
        size: 2
      tileLayers:
        - name: floor
        - name: deco
`

// streamedProject is tilesetProject with streamedScene and its chunk files.
func streamedProject(t *testing.T) fstest.MapFS {
	fsys := tilesetProject(t)
	fsys["scenes/streamed.scene.yaml"] = &fstest.MapFile{Data: []byte(streamedScene)}
	fsys["maps/cave.chunks/floor/chunk_0_0.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: 0\n\"y\": 0\nsize: 2\nruns:\n  - 1*2\n  - 0\n  - 4\n")}
	fsys["maps/cave.chunks/floor/chunk_-1_3.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: -1\n\"y\": 3\nsize: 2\nruns:\n  - 2*4\n")}
	fsys["maps/cave.chunks/floor/notes.txt"] = &fstest.MapFile{Data: []byte("not a chunk")}
	fsys["maps/cave.chunks/deco/chunk_0_0.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: 0\n\"y\": 0\nsize: 2\nruns:\n  - 0*4\n")}
	return fsys
}

func TestStreamedTilemapChunkFiles(t *testing.T) {
	r := mustCheck(t, streamedProject(t))
	if !r.OK() || len(r.Warnings) != 0 {
		t.Fatalf("problems in a clean project:\n%s", problems(r))
	}

	cases := []struct {
		name, file, old, new  string
		wantFile, marker, msg string
	}{
		{"missing chunks dir", "scenes/streamed.scene.yaml", "dir: maps/cave.chunks", "dir: maps/rock.chunks", "scenes/streamed.scene.yaml", "dir: maps/rock.chunks", `chunks dir "maps/rock.chunks": not found`},
		{"chunks dir is a file", "scenes/streamed.scene.yaml", "dir: maps/cave.chunks", "dir: maps/cave.chunks/floor/notes.txt", "scenes/streamed.scene.yaml", "dir: maps/cave.chunks", `is not a folder`},
		{"tile outside the tileset", "maps/cave.chunks/floor/chunk_0_0.yaml", "  - 4\n", "  - 5\n", "maps/cave.chunks/floor/chunk_0_0.yaml", "runs:", `chunk row 1 column 1 places tile 4, but tileset "tilesets/cave.tileset.yaml" (tilesets/cave.tileset.yaml) has 4 tiles`},
		{"alternative outside the tileset", "maps/cave.chunks/floor/chunk_0_0.yaml", "  - 4\n", "  - 4\nalts:\n  - {index: 0, alt: 9}\n", "maps/cave.chunks/floor/chunk_0_0.yaml", "alts:", `chunk row 0 column 0 places tile 0 alternative 9, which tileset "tilesets/cave.tileset.yaml" (tilesets/cave.tileset.yaml) does not define`},
		{"chunk named for another coordinate", "maps/cave.chunks/floor/chunk_-1_3.yaml", "x: -1", "x: 7", "maps/cave.chunks/floor/chunk_-1_3.yaml", "x: 7", `chunk file holds chunk (7, 3), but its name says (-1, 3)`},
		{"chunk of another size", "maps/cave.chunks/deco/chunk_0_0.yaml", "size: 2\nruns:\n  - 0*4", "size: 4\nruns:\n  - 0*16", "maps/cave.chunks/deco/chunk_0_0.yaml", "size: 4", `chunk size 4 is not the scene's chunks size 2`},
		{"undecodable chunk", "maps/cave.chunks/deco/chunk_0_0.yaml", "  - 0*4", "  - 0*3", "maps/cave.chunks/deco/chunk_0_0.yaml", "", `runs`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := streamedProject(t)
			text := string(fsys[tc.file].Data)
			if !strings.Contains(text, tc.old) {
				t.Fatalf("%s does not contain %q", tc.file, tc.old)
			}
			fsys[tc.file] = &fstest.MapFile{Data: []byte(strings.Replace(text, tc.old, tc.new, 1))}
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 {
				t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
			}
			p := r.Problems[0]
			want := 0
			if tc.marker != "" {
				want = lineOf(t, string(fsys[tc.wantFile].Data), tc.marker)
			}
			if p.File != tc.wantFile || (tc.marker != "" && p.Line != want) || !strings.Contains(p.Message, tc.msg) {
				t.Fatalf("problem %q, want %s:%d with %q", p, tc.wantFile, want, tc.msg)
			}
		})
	}

	fsys := streamedProject(t)
	delete(fsys, "maps/cave.chunks/deco/chunk_0_0.yaml")
	r = mustCheck(t, fsys)
	if !r.OK() || len(r.Warnings) != 1 || r.Warnings[0].File != "scenes/streamed.scene.yaml" || r.Warnings[0].Line != lineOf(t, streamedScene, "- name: deco") || !strings.Contains(r.Warnings[0].Message, `tile layer "deco" has no folder`) {
		t.Fatalf("a layer with no folder: problems %s, warnings %+v", problems(r), r.Warnings)
	}
}
