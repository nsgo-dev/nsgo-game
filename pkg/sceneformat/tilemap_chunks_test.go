package sceneformat_test

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// wideInlineScene is an 8 by 4 layered grid of caveTileset tiles in two layers, seen through a 32 by 16 virtual viewport whose camera shows cells (2, 1) to (3, 1).
const wideInlineScene = `version: 2
name: Wide
virtualWidth: 32
virtualHeight: 16
camera:
  x: 48
  "y": 24
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 8
      height: 4
      tilesetFile: tilesets/cave.tileset.yaml
      tileLayers:
        - name: floor
          rows:
            - 0 0 0 0 0 0 0 0
            - . 1 1h 1v 0 . . 3
            - 4 5 6 7 . 2 . .
            - 0 . 0 . 0 . 0 .
        - name: deco
          opacity: 0.5
          rows:
            - . . . . . . . .
            - . . 7 2hvd . . . .
            - . . . . . . . .
            - . . . . . . 5 .
`

// wideStreamedScene is wideInlineScene with its tile layers streamed from chunk files of 2 by 2 tiles.
const wideStreamedScene = `version: 2
name: Wide
virtualWidth: 32
virtualHeight: 16
camera:
  x: 48
  "y": 24
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      tilesetFile: tilesets/cave.tileset.yaml
      chunks:
        dir: maps/wide.chunks
        size: 2
      tileLayers:
        - name: floor
        - name: deco
          opacity: 0.5
`

// writeChunkFiles writes the tiles and alternative tile IDs of every tile layer of m, a bounded map, into fsys as chunk files of size by size tiles under dir, one folder per layer, as a tool such as Kiln writes them with tilemap.DirChunkStore. Chunks with no tile get no file.
func writeChunkFiles(t *testing.T, fsys fstest.MapFS, m *tilemap.Tilemap, dir string, size int, format tilemap.ChunkFormat) {
	t.Helper()
	for li, l := range m.Layers {
		chunks := map[tilemap.ChunkCoord]*tilemap.Chunk{}
		for row := range m.Height {
			for col := range m.Width {
				cell := m.TileCellAt(li, col, row)
				if cell.GID == 0 {
					continue
				}
				coord, lx, ly := tilemap.TileToChunk(col, row, size)
				ch := chunks[coord]
				if ch == nil {
					ch = tilemap.NewChunk(coord, size)
					chunks[coord] = ch
				}
				ch.SetTileAlt(lx, ly, cell.GID, cell.Alt)
			}
		}
		for coord, ch := range chunks {
			data, err := tilemap.EncodeChunk(ch, format)
			if err != nil {
				t.Fatal(err)
			}
			fsys[path.Join(dir, l.Name, tilemap.ChunkFileName(coord, format))] = &fstest.MapFile{Data: data}
		}
	}
}

// wideProject holds both wide scenes, the tileset and the chunk files of the inline scene's map.
func wideProject(t *testing.T) fstest.MapFS {
	t.Helper()
	fsys := fstest.MapFS{
		"tilesets/cave.tileset.yaml": {Data: []byte(caveTileset)},
		"inline.scene.yaml":          {Data: []byte(wideInlineScene)},
		"streamed.scene.yaml":        {Data: []byte(wideStreamedScene)},
	}
	inline := buildScene(t, fsys, "inline.scene.yaml")
	writeChunkFiles(t, fsys, inline.Layer("ground").Map, "maps/wide.chunks", 2, tilemap.ChunkFormatYAML)
	return fsys
}

func buildScene(t *testing.T, fsys fstest.MapFS, file string) *sceneformat.BuiltScene {
	t.Helper()
	doc, err := sceneformat.Parse(fsys[file].Data)
	if err != nil {
		t.Fatalf("Parse %s: %v", file, err)
	}
	built, err := sceneformat.Build(doc, &imageAssets{FSAssets: sceneformat.FSAssets{FS: fsys}})
	if err != nil {
		t.Fatalf("Build %s: %v", file, err)
	}
	return built
}

func TestStreamedTilemapDrawsTheSameTilesAsInline(t *testing.T) {
	fsys := wideProject(t)
	inline := buildScene(t, fsys, "inline.scene.yaml")
	streamed := buildScene(t, fsys, "streamed.scene.yaml")
	ground := streamed.Layer("ground")
	m := ground.Map
	if m == nil || len(ground.ChunkStreams) != 2 || len(m.Layers) != 2 || !m.Layers[0].IsChunked() || m.Layers[0].EffectiveChunkSize() != 2 || m.Layers[1].Opacity != 0.5 {
		t.Fatalf("streamed ground = %+v with %d streams", m, len(ground.ChunkStreams))
	}
	// The view covers cells (2, 1) to (3, 1), all in chunk (1, 0); with no radius, only the chunks its edges touch load.
	for li := range m.Layers {
		for row := 0; row <= 1; row++ {
			for col := 2; col <= 3; col++ {
				if got, want := m.TileAt(li, col, row), inline.Layer("ground").Map.TileAt(li, col, row); got != want {
					t.Fatalf("layer %d cell (%d, %d) = %#x, want %#x", li, col, row, got, want)
				}
			}
		}
	}
	if got := m.FlagsAt(2, 0); got != tilemap.TileSolid {
		t.Fatalf("FlagsAt(2, 0) = %v, want solid", got)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "inline", Style: core.Style{Width: core.Pt(32), Height: core.Pt(16)}, Draw: func(d *core.Drawing, _ core.Size) {
				inline.Draw(d)
			}},
			core.Canvas{TestID: "streamed", Style: core.Style{Width: core.Pt(32), Height: core.Pt(16)}, Draw: func(d *core.Drawing, _ core.Size) {
				streamed.Draw(d)
			}},
		}}
	})
	want := app.Find("inline").Drawing
	if countImageDraws(want.Ops) == 0 {
		t.Fatal("the inline scene draws no tile")
	}
	sameOps(t, app.Find("streamed").Drawing, want)
}

func TestStreamedTilemapFollowsTheCamera(t *testing.T) {
	fsys := wideProject(t)
	fsys["streamed.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(wideStreamedScene, "        size: 2\n", "        size: 2\n        radius: 1\n", 1))}
	built := buildScene(t, fsys, "streamed.scene.yaml")
	ground := built.Layer("ground")
	floor := &ground.Map.Layers[0]
	loaded := func() []tilemap.ChunkCoord { return floor.ChunkCoords() }
	// The camera's centre (48, 24) is in chunk (1, 0) and its view reaches chunk (2, 1), one chunk away; radius 1 adds another, so the 5 by 5 chunks around (1, 0) load.
	if got := len(loaded()); ground.ChunkStreams[0].LoadedCount() != 25 || got != 25 {
		t.Fatalf("loaded %d chunks %v, want the 25 within 2 of (1, 0)", got, loaded())
	}
	if floor.Chunk(tilemap.ChunkCoord{X: 3, Y: 1}) == nil || floor.Chunk(tilemap.ChunkCoord{X: 4, Y: 0}) != nil {
		t.Fatalf("loaded chunks %v", loaded())
	}
	if got := built.Layer("ground").Map.TileAt(0, 7, 1); got != 4 {
		t.Fatalf("floor (7, 1) = %d, want tile 3 (GID 4) from chunk (3, 0)", got)
	}

	// Edit a loaded tile, then move the camera far enough that its chunk unloads.
	ground.Map.SetTile(0, 0, 0, 7)
	if got := ground.Map.TileAt(0, 0, 0); got != 7 {
		t.Fatalf("after SetTile, cell (0, 0) = %d, want 7", got)
	}
	built.Camera.X = 48 + 32*10
	built.Update(0)
	if floor.Chunk(tilemap.ChunkCoord{X: 0, Y: 0}) != nil || floor.Chunk(tilemap.ChunkCoord{X: 11, Y: 0}) == nil {
		t.Fatalf("after moving right, loaded chunks are %v", loaded())
	}
	if got := len(loaded()); got != 25 {
		t.Fatalf("after moving right, %d chunks are loaded, want 25", got)
	}
	if err := built.LastChunkError(); err != nil {
		t.Fatalf("LastChunkError = %v", err)
	}

	// A small move keeps every chunk within one chunk of the loaded square.
	before := loaded()
	built.Camera.X += 32
	built.Update(0)
	if floor.Chunk(before[0]) == nil {
		t.Fatalf("a one-chunk move unloaded chunk %v, which is within the unload radius", before[0])
	}

	// Coming back loads the edited chunk as the game left it, not as its file holds it.
	built.Camera.X = 48
	built.Update(0)
	if got := ground.Map.TileAt(0, 0, 0); got != 7 {
		t.Fatalf("edited cell (0, 0) = %d after reloading, want 7", got)
	}
	if got := ground.Map.TileAt(0, 1, 0); got != 1 {
		t.Fatalf("cell (1, 0) = %d after reloading, want 1", got)
	}
}

func TestStreamedTilemapZoomingOutWidensTheStream(t *testing.T) {
	fsys := wideProject(t)
	built := buildScene(t, fsys, "streamed.scene.yaml")
	stream := built.Layer("ground").ChunkStreams[0]
	if load, unload := stream.Radius(); load != 1 || unload != 2 {
		t.Fatalf("radius = %d, %d, want 1, 2", load, unload)
	}
	zoom := float32(0.25)
	built.Camera.Zoom = &zoom
	built.Update(0)
	// At zoom 0.25 the view is 128 by 64 points, from (-16, -8) to (112, 56): chunks (-1, -1) to (3, 1), two chunks from the centre's (1, 0).
	if load, unload := stream.Radius(); load != 2 || unload != 3 {
		t.Fatalf("zoomed out radius = %d, %d, want 2, 3", load, unload)
	}
	inline := buildScene(t, fsys, "inline.scene.yaml").Layer("ground").Map
	for li := range inline.Layers {
		for col := range inline.Width {
			for row := range inline.Height {
				if got, want := built.Layer("ground").Map.TileAt(li, col, row), inline.TileAt(li, col, row); got != want {
					t.Fatalf("zoomed out, layer %d cell (%d, %d) = %d, want %d", li, col, row, got, want)
				}
			}
		}
	}
}

func TestStreamedTilemapFollowsTheLayersCamera(t *testing.T) {
	scene := func(layerFields string) *sceneformat.BuiltScene {
		fsys := wideProject(t)
		fsys["streamed.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(wideStreamedScene, "  - name: ground\n", "  - name: ground\n"+layerFields, 1))}
		return buildScene(t, fsys, "streamed.scene.yaml")
	}

	// A layer that ignores the camera's zoom draws the same tiles however far the camera zooms out, so its stream does not widen.
	built := scene("    ignoreCameraZoom: true\n")
	zoom := float32(0.25)
	built.Camera.Zoom = &zoom
	built.Update(0)
	if load, unload := built.Layer("ground").ChunkStreams[0].Radius(); load != 1 || unload != 2 {
		t.Fatalf("radius with ignoreCameraZoom at zoom 0.25 = %d, %d, want 1, 2", load, unload)
	}

	// A layer whose scroll stops at limitEndX keeps showing, and keeping loaded, the chunks at that limit when the camera moves on.
	built = scene("    limitEndX: 48\n")
	built.Camera.X = 48 + 32*10
	built.Update(0)
	floor := &built.Layer("ground").Map.Layers[0]
	if floor.Chunk(tilemap.ChunkCoord{X: 1, Y: 0}) == nil || floor.Chunk(tilemap.ChunkCoord{X: 11, Y: 0}) != nil {
		t.Fatalf("with limitEndX 48 after moving right, loaded chunks are %v, want those around (1, 0)", floor.ChunkCoords())
	}

	// A screen-space layer that follows the viewport scrolls with the camera, so its chunks follow it too.
	built = scene("    space: screen\n    followViewport: true\n")
	built.Camera.X = 48 + 32*10
	built.Update(0)
	floor = &built.Layer("ground").Map.Layers[0]
	if floor.Chunk(tilemap.ChunkCoord{X: 11, Y: 0}) == nil || floor.Chunk(tilemap.ChunkCoord{X: 1, Y: 0}) != nil {
		t.Fatalf("with followViewport after moving right, loaded chunks are %v, want those around (11, 0)", floor.ChunkCoords())
	}
}

// altTileset is caveTileset in version 2 with an alternative of tile 0.
var altTileset = strings.Replace(strings.Replace(caveTileset, "version: 1", "version: 2", 1), "  - id: 0\n    solid: true\n", "  - id: 0\n    solid: true\n    alternatives:\n      - alt: 1\n        tint: \"#80c0ff\"\n", 1)

func TestStreamedTilemapKeepsTileAlternatives(t *testing.T) {
	fsys := wideProject(t)
	fsys["tilesets/cave.tileset.yaml"] = &fstest.MapFile{Data: []byte(altTileset)}
	fsys["inline.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(wideInlineScene, "            - . 1 1h 1v 0 . . 3\n", "            - . 1 1h 1v 0a1 . . 3\n", 1))}
	inline := buildScene(t, fsys, "inline.scene.yaml")
	writeChunkFiles(t, fsys, inline.Layer("ground").Map, "maps/wide.chunks", 2, tilemap.ChunkFormatYAML)
	if !bytes.Contains(fsys["maps/wide.chunks/floor/chunk_2_0.yaml"].Data, []byte("alts:")) {
		t.Fatalf("chunk (2, 0) holds no alternative:\n%s", fsys["maps/wide.chunks/floor/chunk_2_0.yaml"].Data)
	}
	built := buildScene(t, fsys, "streamed.scene.yaml")
	zoom := float32(0.25)
	built.Camera.Zoom = &zoom
	built.Update(0)
	if got, want := built.Layer("ground").Map.TileCellAt(0, 4, 1), (tilemap.TileCell{GID: 1, Alt: 1}); got != want {
		t.Fatalf("floor (4, 1) = %+v, want %+v", got, want)
	}

	// An alternative the tileset does not define fails the build, as it does in an inline grid.
	fsys["maps/wide.chunks/floor/chunk_1_0.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: 1\n\"y\": 0\nsize: 2\nruns: [\"1*4\"]\nalts:\n  - {index: 0, alt: 2}\n")}
	doc, err := sceneformat.Parse([]byte(wideStreamedScene))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys}); err == nil || !strings.Contains(err.Error(), "chunk_1_0.yaml") || !strings.Contains(err.Error(), "alternative 2") {
		t.Fatalf("Build with an undefined alternative = %v", err)
	}
}

func TestStreamedTilemapReadsJSONChunks(t *testing.T) {
	fsys := fstest.MapFS{
		"tilesets/cave.tileset.yaml": {Data: []byte(caveTileset)},
		"inline.scene.yaml":          {Data: []byte(wideInlineScene)},
		"streamed.scene.yaml":        {Data: []byte(strings.Replace(wideStreamedScene, "        size: 2\n", "        size: 2\n        format: json\n", 1))},
	}
	writeChunkFiles(t, fsys, buildScene(t, fsys, "inline.scene.yaml").Layer("ground").Map, "maps/wide.chunks", 2, tilemap.ChunkFormatJSON)
	if _, ok := fsys["maps/wide.chunks/floor/chunk_1_0.json"]; !ok {
		t.Fatal("no JSON chunk file was written")
	}
	built := buildScene(t, fsys, "streamed.scene.yaml")
	if got := built.Layer("ground").Map.TileAt(1, 3, 1); got != 3|tilemap.FlipHorizontal|tilemap.FlipVertical|tilemap.FlipDiagonal {
		t.Fatalf("deco (3, 1) = %#x, want tile 2 flipped every way", got)
	}
}

func TestStreamedTilemapBadChunkFiles(t *testing.T) {
	// Each case's data is a chunk file meant for chunk (X, 0) of the floor layer.
	cases := []struct {
		name, data, want string
	}{
		{"undecodable", "version: 1\nx: X\n\"y\": 0\nsize: 2\nruns: [\"1*3\"]\n", "runs"},
		{"wrong_coord", "version: 1\nx: 99\n\"y\": 0\nsize: 2\nruns: [\"1*4\"]\n", "holds chunk (99, 0), not (X, 0)"},
		{"wrong_size", "version: 1\nx: X\n\"y\": 0\nsize: 4\nruns: [\"1*16\"]\n", "has size 4, but chunks size is 2"},
		{"tile_outside_tileset", "version: 1\nx: X\n\"y\": 0\nsize: 2\nruns: [\"0*3\", \"9\"]\n", "places tile 8, but tileset"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := wideProject(t)
			fsys["maps/wide.chunks/floor/chunk_1_0.yaml"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(tc.data, "X", "1"))}
			doc, err := sceneformat.Parse([]byte(wideStreamedScene))
			if err != nil {
				t.Fatal(err)
			}
			_, err = sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
			if err == nil || !strings.Contains(err.Error(), "chunk_1_0.yaml") || !strings.Contains(err.Error(), strings.ReplaceAll(tc.want, "X", "1")) {
				t.Fatalf("Build = %v, want an error about chunk_1_0.yaml mentioning %q", err, tc.want)
			}
			if fe, ok := err.(*sceneformat.FieldError); !ok || !slices.Equal(fe.Path, []string{"layers", "0", "tilemap", "chunks", "dir"}) {
				t.Fatalf("Build error %v is not at chunks.dir", err)
			}

			// Met while the game runs, a bad file streams in as an empty chunk, and LastChunkError reports it.
			fsys = wideProject(t)
			built := buildScene(t, fsys, "streamed.scene.yaml")
			fsys["maps/wide.chunks/floor/chunk_5_0.yaml"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(tc.data, "X", "5"))}
			built.Camera.X = 48 + 32*4
			built.Update(0)
			if err := built.LastChunkError(); err == nil || !strings.Contains(err.Error(), "chunk_5_0.yaml") || !strings.Contains(err.Error(), strings.ReplaceAll(tc.want, "X", "5")) {
				t.Fatalf("LastChunkError = %v, want the bad chunk_5_0.yaml", err)
			}
			if ch := built.Layer("ground").Map.Layers[0].Chunk(tilemap.ChunkCoord{X: 5, Y: 0}); ch == nil || !ch.Empty() {
				t.Fatalf("bad chunk (5, 0) = %+v, want an empty loaded chunk", ch)
			}
		})
	}
}

func TestStreamedTilemapValidation(t *testing.T) {
	const head = "version: 2\nlayers:\n  - name: a\n    tilemap:\n      tileWidth: 16\n      tileHeight: 16\n      tilesetFile: t.tileset.yaml\n"
	const chunks = "      chunks:\n        dir: maps/a.chunks\n        size: 16\n"
	const layers = "      tileLayers:\n        - name: floor\n"
	cases := []struct {
		name, yaml, want string
		line             int
	}{
		{"version_1", strings.Replace(head, "version: 2", "version: 1", 1) + chunks + layers, "need version 2", 7},
		{"width", head + "      width: 4\n" + chunks + layers, "cannot set width or height", 8},
		{"height", head + "      height: 4\n" + chunks + layers, "cannot set width or height", 8},
		{"tileset_atlas", head + "      tileset: cave\n" + chunks + layers, "cannot have a tileset atlas", 8},
		{"data", head + "      data: [1]\n" + chunks + layers, "cannot have data", 8},
		{"no_tileset_file", strings.Replace(head, "      tilesetFile: t.tileset.yaml\n", "", 1) + chunks + layers, "requires a tilesetFile", 4},
		{"no_dir", head + "      chunks:\n        size: 16\n" + layers, "chunks dir \"\"", 8},
		{"bad_dir", head + strings.Replace(chunks, "maps/a.chunks", "../a.chunks", 1) + layers, "slash-separated", 9},
		{"bad_size", head + strings.Replace(chunks, "size: 16", "size: 12", 1) + layers, "power of two", 10},
		{"no_size", head + "      chunks:\n        dir: maps/a.chunks\n" + layers, "power of two", 8},
		{"bad_format", head + chunks + "        format: toml\n" + layers, "format \"toml\"", 11},
		{"negative_radius", head + chunks + "        radius: -1\n" + layers, "radius -1", 11},
		{"large_radius", head + chunks + "        radius: 33\n" + layers, "radius 33", 11},
		{"no_layers", head + chunks, "at least one tile layer", 4},
		{"layer_with_rows", head + chunks + layers + "          rows: [\".\"]\n", "cannot have rows", 13},
		{"layer_with_slash", head + chunks + "      tileLayers:\n        - name: a/b\n", "without slashes", 12},
		{"layer_dot_dot", head + chunks + "      tileLayers:\n        - name: ..\n", "without slashes", 12},
		{"duplicate_layer", head + chunks + layers + "        - name: floor\n", "two tile layers named", 13},
		{"unknown_field", head + chunks + "        tiles: 2\n" + layers, "tiles", 11},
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
	if _, err := sceneformat.Parse([]byte(head + chunks + "        format: json\n        radius: 32\n" + layers)); err != nil {
		t.Fatalf("Parse of a valid streamed tilemap: %v", err)
	}

	// A streamed map is unbounded, so a layer drawing it, inline or by ref, cannot repeat.
	repeats := []struct {
		name, yaml, field string
		line              int
	}{
		{"inline", strings.Replace(strings.Replace(head, "version: 2", "version: 3", 1), "  - name: a\n", "  - name: a\n    repeatX: true\n", 1) + chunks + layers, "repeatX", 4},
		{"ref", "version: 3\ntilemaps:\n  big:\n    tileWidth: 16\n    tileHeight: 16\n    tilesetFile: t.tileset.yaml\n    chunks:\n      dir: maps/a.chunks\n      size: 16\n    tileLayers:\n      - name: floor\nlayers:\n  - name: a\n    repeatY: true\n    tilemap:\n      ref: big\n", "repeatY", 14},
	}
	for _, tc := range repeats {
		t.Run("repeat_"+tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), "cannot repeat") {
				t.Fatalf("Parse = %v, want a streamed layer that cannot repeat", err)
			}
			if le, ok := loaderr.As(err); !ok || le.Line != tc.line || le.Field != "layers[0]."+tc.field {
				t.Fatalf("error %q is at %v, want layers[0].%s on line %d", err, le, tc.field, tc.line)
			}
		})
	}
}

func TestStreamedTilemapRoundTripsClonesAndMerges(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(strings.Replace(wideStreamedScene, "        size: 2\n", "        size: 2\n        format: json\n        radius: 3\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("      chunks:\n        dir: maps/wide.chunks\n        size: 2\n        format: json\n        radius: 3\n      tileLayers:\n")) {
		t.Fatalf("encoded:\n%s", out)
	}
	back, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := sceneformat.Encode(back); err != nil || !bytes.Equal(again, out) {
		t.Fatalf("second save differs (%v):\n%s", err, again)
	}
	clone := back.Clone()
	clone.Layers[0].Tilemap.Chunks.Radius = 1
	if back.Layers[0].Tilemap.Chunks.Radius != 3 {
		t.Fatal("Clone shares chunks")
	}

	ours, theirs := back.Clone(), back.Clone()
	ours.Layers[0].Tilemap.Chunks.Dir = "maps/ours.chunks"
	res, err := sceneformat.Merge(back, ours, back.Clone())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 0 || res.Doc.Layers[0].Tilemap.Chunks.Dir != "maps/ours.chunks" {
		t.Fatalf("one-sided merge = %+v, conflicts %+v", res.Doc.Layers[0].Tilemap.Chunks, res.Conflicts)
	}
	theirs.Layers[0].Tilemap.Chunks.Radius = 0
	res, err = sceneformat.Merge(back, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || !strings.HasSuffix(res.Conflicts[0].Field, "chunks") {
		t.Fatalf("two-sided merge conflicts = %+v", res.Conflicts)
	}
}

func TestStreamedTilemapDependencies(t *testing.T) {
	fsys := wideProject(t)
	doc, err := sceneformat.Parse([]byte(wideStreamedScene))
	if err != nil {
		t.Fatal(err)
	}
	deps, err := sceneformat.Dependencies(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatal(err)
	}
	want := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyChunks, Path: "maps/wide.chunks"},
		{Kind: sceneformat.DependencyImage, Path: "tiles/cave.png"},
		{Kind: sceneformat.DependencyTileset, Path: "tilesets/cave.tileset.yaml"},
	}
	if !slices.Equal(deps, want) {
		t.Fatalf("Dependencies = %+v, want %+v", deps, want)
	}
}

func TestStreamedTilemapNeedsAFileResolver(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(wideStreamedScene))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.Build(doc, sceneformat.AtlasMap{}); err == nil || !strings.Contains(err.Error(), "requires a FileResolver") {
		t.Fatalf("Build without a FileResolver: %v", err)
	}
}
