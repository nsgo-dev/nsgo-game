package assetcheck_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// pngBytes returns a blank PNG image of the given size.
func pngBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const (
	roomScene = `version: 1
name: Room
tilemaps:
  grid:
    tileWidth: 16
    tileHeight: 16
    width: 2
    height: 1
    tileset: tiles
    data: [1, 2]
layers:
  - name: floor
    tilemap:
      ref: grid
  - name: level
    tilemap:
      source: maps/level.tmj
  - name: actors
    objects:
      - id: hero
        sprite:
          atlas: actors
          frame: hero
        material: materials/stone.material.yaml
`
	actorsAtlas = `{
  "frames": {
    "hero": {
      "frame": {"x": 0, "y": 0, "w": 16, "h": 16},
      "sourceSize": {"w": 16, "h": 16}
    }
  },
  "meta": {
    "image": "actors.png",
    "scale": "1"
  }
}
`
	tilesAtlas = `{
  "frames": [
    {"filename": "1", "frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}},
    {"filename": "2", "frame": {"x": 16, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
  ],
  "meta": {
    "image": "tiles.png"
  }
}
`
	levelMap = `{
  "width": 2,
  "height": 1,
  "tilewidth": 16,
  "tileheight": 16,
  "orientation": "orthogonal",
  "tilesets": [
    {
      "firstgid": 1,
      "source": "tiles.tsj"
    }
  ],
  "layers": [
    {"type": "tilelayer", "name": "ground", "width": 2, "height": 1, "data": [1, 2]},
    {
      "type": "group",
      "name": "bg",
      "layers": [
        {
          "type": "imagelayer",
          "name": "sky",
          "image": "../art/sky.png"
        }
      ]
    }
  ]
}
`
	tilesTileset = `{
  "name": "tiles",
  "tilewidth": 16,
  "tileheight": 16,
  "tilecount": 2,
  "columns": 2,
  "imagewidth": 32,
  "imageheight": 16,
  "image": "../atlases/tiles.png"
}
`
	worldLDtk = `{
  "defaultGridSize": 16,
  "defs": {
    "tilesets": [
      {
        "uid": 1,
        "identifier": "Tiles",
        "relPath": "atlases/tiles.png",
        "pxWid": 32,
        "pxHei": 16,
        "tileGridSize": 16
      }
    ],
    "layers": []
  },
  "levels": [
    {
      "identifier": "Level_0",
      "uid": 2,
      "pxWid": 32,
      "pxHei": 16,
      "layerInstances": []
    }
  ]
}
`
	stoneMaterial = `type: material
version: 1
name: Stone
texture: art/stone.png
opacity: 0.75
`
)

// project returns a small game project in which every reference resolves.
func project(t testing.TB) fstest.MapFS {
	return fstest.MapFS{
		"nsgo.yaml":                     {Data: []byte("name: Test\n")},
		"scenes/room.scene.yaml":        {Data: []byte(roomScene)},
		"atlases/actors.json":           {Data: []byte(actorsAtlas)},
		"atlases/actors.png":            {Data: pngBytes(t, 32, 16)},
		"atlases/tiles.json":            {Data: []byte(tilesAtlas)},
		"atlases/tiles.png":             {Data: pngBytes(t, 32, 16)},
		"maps/level.tmj":                {Data: []byte(levelMap)},
		"maps/tiles.tsj":                {Data: []byte(tilesTileset)},
		"art/sky.png":                   {Data: pngBytes(t, 64, 32)},
		"art/stone.png":                 {Data: pngBytes(t, 8, 8)},
		"world.ldtk":                    {Data: []byte(worldLDtk)},
		"materials/stone.material.yaml": {Data: []byte(stoneMaterial)},
		"config.json":                   {Data: []byte(`{"volume": 1}`)},
		"broken.json":                   {Data: []byte(`{"not": json`)},
	}
}

func mustCheck(t *testing.T, fsys fstest.MapFS) *assetcheck.Report {
	t.Helper()
	r, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCleanProject(t *testing.T) {
	r := mustCheck(t, project(t))
	if !r.OK() {
		t.Fatalf("problems in a clean project:\n%s", problems(r))
	}
	if r.Scenes != 1 || r.Maps != 2 || r.Tilesets != 1 || r.Atlases != 2 {
		t.Fatalf("counted %d scenes, %d maps, %d tilesets, %d atlases; want 1, 2, 1, 2", r.Scenes, r.Maps, r.Tilesets, r.Atlases)
	}
	if got, want := r.Summary(), "1 scene, 2 maps, 1 tileset, 2 atlases: no problems"; got != want {
		t.Fatalf("Summary() = %q, want %q", got, want)
	}
}

func problems(r *assetcheck.Report) string {
	var b strings.Builder
	for _, p := range r.Problems {
		b.WriteString(p.String())
		b.WriteByte('\n')
	}
	return b.String()
}

// lineOf returns the 1-based line of the first line of text containing marker.
func lineOf(t *testing.T, text, marker string) int {
	t.Helper()
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, marker) {
			return i + 1
		}
	}
	t.Fatalf("marker %q not in text", marker)
	return 0
}

// lfsPointerText is a strict Git LFS pointer for a file of size bytes.
func lfsPointerText(size int) string {
	return fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", strings.Repeat("1", 64), size)
}

func TestCheckReportsUnfetchedLFSPointer(t *testing.T) {
	fsys := project(t)
	fsys["art/stone.png"] = &fstest.MapFile{Data: []byte(lfsPointerText(64))}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 {
		t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
	}
	p := r.Problems[0]
	if p.File != "materials/stone.material.yaml" {
		t.Fatalf("problem file = %q, want materials/stone.material.yaml", p.File)
	}
	for _, want := range []string{"Git LFS pointer, content not fetched", `run "git lfs pull" to fetch the content`} {
		if !strings.Contains(p.Message, want) {
			t.Fatalf("problem %q does not contain %q", p.Message, want)
		}
	}
}

// countingFS records how many bytes each file's readers returned, so a test can prove a check streams a file's header instead of reading the whole file.
type countingFS struct {
	fstest.MapFS
	read map[string]int64
}

func (c *countingFS) Open(name string) (fs.File, error) {
	f, err := c.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	return &countingFile{File: f, name: name, read: c.read}, nil
}

type countingFile struct {
	fs.File
	name string
	read map[string]int64
}

func (f *countingFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	f.read[f.name] += int64(n)
	return n, err
}

// TestCheckStreamsImageHeaders checks that an image check reads only the file's header, so game check's I/O does not scale with the total image bytes.
func TestCheckStreamsImageHeaders(t *testing.T) {
	fsys := &countingFS{MapFS: project(t), read: map[string]int64{}}
	// A noisy 512x512 PNG compresses poorly, so its file is far larger than the prefix and header the check reads.
	noise := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	seed := uint32(1)
	for i := 0; i < len(noise.Pix); i += 4 {
		seed = seed*1664525 + 1013904223
		v := uint8(seed >> 24)
		noise.Pix[i], noise.Pix[i+1], noise.Pix[i+2], noise.Pix[i+3] = v, v/2, v/3, 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, noise); err != nil {
		t.Fatal(err)
	}
	fsys.MapFS["art/stone.png"] = &fstest.MapFile{Data: buf.Bytes()}
	if len(buf.Bytes()) <= lfs.PointerPrefixSize*8 {
		t.Fatalf("test image is only %d bytes; it must dwarf the prefix the check reads", len(buf.Bytes()))
	}
	r, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() {
		t.Fatalf("problems with a large image:\n%s", problems(r))
	}
	if got := fsys.read["art/stone.png"]; got >= int64(len(buf.Bytes())/4) {
		t.Fatalf("check read %d of art/stone.png's %d bytes; it should stream the header, not load the file", got, len(buf.Bytes()))
	}
}

func TestBrokenReferencesNameFileAndLine(t *testing.T) {
	cases := []struct {
		name string
		// file is changed by replacing old with new, or removed when new is "-" and old is empty.
		file, old, new string
		// wantFile is where the problem is reported, at the line holding marker in its final text (0 when marker is empty), with a message containing msg.
		wantFile, marker, msg string
	}{
		{"unknown atlas", "scenes/room.scene.yaml", "atlas: actors", "atlas: heroes", "scenes/room.scene.yaml", "atlas: heroes", `atlas "heroes" not found: no atlas JSON named heroes.json in the checked directory`},
		{"missing frame", "scenes/room.scene.yaml", "frame: hero", "frame: villain", "scenes/room.scene.yaml", "frame: villain", `frame "villain" is not in atlas "actors" (atlases/actors.json)`},
		{"child missing frame", "scenes/room.scene.yaml", "        material: materials/stone.material.yaml\n", "        material: materials/stone.material.yaml\n        children:\n          - id: hat\n            sprite:\n              atlas: actors\n              frame: hat\n", "scenes/room.scene.yaml", "frame: hat", `frame "hat" is not in atlas "actors" (atlases/actors.json)`},
		{"tile without frame", "scenes/room.scene.yaml", "data: [1, 2]", "data: [1, 7]", "scenes/room.scene.yaml", "data: [1, 7]", `tile 7 has no frame "7" in tileset atlas "tiles" (atlases/tiles.json)`},
		{"unknown tileset atlas", "scenes/room.scene.yaml", "tileset: tiles", "tileset: cave", "scenes/room.scene.yaml", "tileset: cave", `tileset atlas "cave" not found`},
		{"missing material", "materials/stone.material.yaml", "", "-", "scenes/room.scene.yaml", "material:", `material "materials/stone.material.yaml": not found`},
		{"invalid material", "materials/stone.material.yaml", "opacity: 0.75", "opacity: 3", "materials/stone.material.yaml", "", "opacity"},
		{"material unknown field", "materials/stone.material.yaml", "name: Stone", "name: Stone\nshine: 1", "materials/stone.material.yaml", "shine: 1", "field shine not found"},
		{"missing material texture", "art/stone.png", "", "-", "materials/stone.material.yaml", "texture:", `texture "art/stone.png": not found`},
		{"missing tilemap source", "maps/level.tmj", "", "-", "scenes/room.scene.yaml", "source: maps/level.tmj", `tilemap source "maps/level.tmj": not found`},
		{"tilemap source not a map", "scenes/room.scene.yaml", "source: maps/level.tmj", "source: maps/level.json", "scenes/room.scene.yaml", "source: maps/level.json", "is not a Tiled map (.tmj, .tmx) or LDtk project (.ldtk)"},
		{"tilemap source outside", "scenes/room.scene.yaml", "source: maps/level.tmj", "source: ../level.tmj", "scenes/room.scene.yaml", "source: ../level.tmj", "leads outside the checked directory"},
		{"scene validation", "scenes/room.scene.yaml", "  - name: actors", "  - name: actors\n    space: sky", "scenes/room.scene.yaml", "space: sky", `invalid space "sky"`},
		{"scene unknown field", "scenes/room.scene.yaml", "        sprite:", "        sprit: 1\n        sprite:", "scenes/room.scene.yaml", "sprit: 1", "field sprit not found"},
		{"scene syntax", "scenes/room.scene.yaml", "name: Room", "name: [Room", "scenes/room.scene.yaml", "", "did not find expected"},
		{"missing external tileset", "maps/tiles.tsj", "", "-", "maps/level.tmj", `"source": "tiles.tsj"`, `external tileset "tiles.tsj": not found`},
		{"tsx tileset", "maps/level.tmj", `"source": "tiles.tsj"`, `"source": "tiles.tsx"`, "maps/level.tmj", `"source": "tiles.tsx"`, "not a JSON tileset"},
		{"missing tileset image", "maps/tiles.tsj", `"image": "../atlases/tiles.png"`, `"image": "../atlases/tile.png"`, "maps/tiles.tsj", `"image"`, `tileset image "../atlases/tile.png": not found`},
		{"missing image layer", "art/sky.png", "", "-", "maps/level.tmj", `"image": "../art/sky.png"`, `image layer "../art/sky.png": not found`},
		{"map syntax", "maps/level.tmj", `"height": 1,`, `"height": 1,,`, "maps/level.tmj", `"height": 1,,`, "invalid JSON"},
		{"map does not load", "maps/level.tmj", `"orientation": "orthogonal"`, `"orientation": "round"`, "maps/level.tmj", "", "orientation"},
		{"ldtk tileset image", "world.ldtk", `"relPath": "atlases/tiles.png"`, `"relPath": "atlases/tile.png"`, "world.ldtk", `"relPath"`, `tileset image "atlases/tile.png": not found`},
		{"ldtk external level", "world.ldtk", `"identifier": "Level_0",`, `"identifier": "Level_0",` + "\n" + `"externalRelPath": "world/Level_0.ldtkl",`, "world.ldtk", `"externalRelPath"`, `external level "world/Level_0.ldtkl": not found`},
		{"ldtk background", "world.ldtk", `"identifier": "Level_0",`, `"identifier": "Level_0",` + "\n" + `"bgRelPath": "C:/art/bg.png",`, "world.ldtk", `"bgRelPath"`, "is an absolute path"},
		{"atlas image", "atlases/actors.png", "", "-", "atlases/actors.json", `"image": "actors.png"`, `meta.image "actors.png": not found`},
		{"atlas image URI", "atlases/actors.json", `"image": "actors.png"`, `"image": "asset:actors.png"`, "atlases/actors.json", `"image": "asset:actors.png"`, "is a URI"},
		{"frame outside image", "atlases/actors.json", `"x": 0, "y": 0, "w": 16`, `"x": 24, "y": 0, "w": 16`, "atlases/actors.json", `"x": 24`, `frame "hero" at (24, 0) size 16x16 lies outside its 32x16 image`},
		{"rotated frame outside image", "atlases/actors.json", "\"frame\": {\"x\": 0, \"y\": 0, \"w\": 16, \"h\": 16},\n      \"sourceSize\": {\"w\": 16, \"h\": 16}", "\"frame\": {\"x\": 20, \"y\": 0, \"w\": 8, \"h\": 16}, \"rotated\": true,\n      \"sourceSize\": {\"w\": 8, \"h\": 16}", "atlases/actors.json", `"x": 20`, `rotated frame "hero" at (20, 0) stored 16x8 lies outside its 32x16 image`},
		{"array frame outside image", "atlases/tiles.json", `"x": 16, "y": 0`, `"x": 16, "y": 8`, "atlases/tiles.json", `"x": 16, "y": 8`, `frame "2" at (16, 8)`},
		{"image does not decode", "atlases/actors.png", "", "not a png", "atlases/actors.json", `"image": "actors.png"`, "does not decode"},
		{"atlas does not load", "atlases/actors.json", `"scale": "1"`, `"scale": "0"`, "atlases/actors.json", "", "meta.scale"},
		{"atlas shape of nine vertices", "atlases/actors.json", `"sourceSize": {"w": 16, "h": 16}`, `"sourceSize": {"w": 16, "h": 16}, "shapes": [[{"x": 4, "y": 0}, {"x": 8, "y": 0}, {"x": 11, "y": 2}, {"x": 12, "y": 6}, {"x": 11, "y": 10}, {"x": 8, "y": 12}, {"x": 4, "y": 12}, {"x": 1, "y": 10}, {"x": 0, "y": 6}]]`, "atlases/actors.json", "", `frame "hero" shape 0 has 9 vertices, more than 8`},
		{"concave atlas shape", "atlases/actors.json", `"sourceSize": {"w": 16, "h": 16}`, `"sourceSize": {"w": 16, "h": 16}, "shapes": [[{"x": 0, "y": 0}, {"x": 8, "y": 0}, {"x": 8, "y": 8}, {"x": 0, "y": 8}], [{"x": 0, "y": 0}, {"x": 10, "y": 0}, {"x": 10, "y": 4}, {"x": 4, "y": 4}, {"x": 4, "y": 10}, {"x": 0, "y": 10}]]`, "atlases/actors.json", "", `frame "hero" shape 1 is concave at vertex 3`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			switch {
			case tc.new == "-":
				delete(fsys, tc.file)
			case tc.old == "":
				fsys[tc.file] = &fstest.MapFile{Data: []byte(tc.new)}
			default:
				text := string(fsys[tc.file].Data)
				if !strings.Contains(text, tc.old) {
					t.Fatalf("%s does not contain %q", tc.file, tc.old)
				}
				fsys[tc.file] = &fstest.MapFile{Data: []byte(strings.Replace(text, tc.old, tc.new, 1))}
			}
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 {
				t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
			}
			p := r.Problems[0]
			wantLine := 0
			if tc.marker != "" {
				wantLine = lineOf(t, string(fsys[tc.wantFile].Data), tc.marker)
			}
			if p.File != tc.wantFile || (tc.marker != "" && p.Line != wantLine) || !strings.Contains(p.Message, tc.msg) {
				t.Fatalf("problem %q, want %s:%d with %q", p, tc.wantFile, wantLine, tc.msg)
			}
			if tc.marker == "" && p.File == "scenes/room.scene.yaml" && p.Line == 0 {
				t.Fatalf("scene problem %q has no line", p)
			}
		})
	}
}

func TestRotatedAtlasFrameMeasuredTurned(t *testing.T) {
	// A rotated frame 16 wide and 32 high is stored 32 wide and 16 high, which fits the 32x16 image.
	fsys := project(t)
	text := string(fsys["atlases/actors.json"].Data)
	old := "\"frame\": {\"x\": 0, \"y\": 0, \"w\": 16, \"h\": 16},\n      \"sourceSize\": {\"w\": 16, \"h\": 16}"
	if !strings.Contains(text, old) {
		t.Fatalf("actors.json does not contain %q", old)
	}
	text = strings.Replace(text, old, "\"frame\": {\"x\": 0, \"y\": 0, \"w\": 16, \"h\": 32}, \"rotated\": true,\n      \"sourceSize\": {\"w\": 16, \"h\": 32}", 1)
	fsys["atlases/actors.json"] = &fstest.MapFile{Data: []byte(text)}
	if r := mustCheck(t, fsys); len(r.Problems) != 0 {
		t.Fatalf("problems with a rotated frame inside its image:\n%s", problems(r))
	}
}

func TestProblemString(t *testing.T) {
	if got := (assetcheck.Problem{File: "a/b.tmj", Line: 3, Column: 7, Message: "bad"}).String(); got != "a/b.tmj:3: bad" {
		t.Fatalf("String() = %q", got)
	}
	if got := (assetcheck.Problem{File: "a/b.tmj", Message: "bad"}).String(); got != "a/b.tmj: bad" {
		t.Fatalf("String() without a line = %q", got)
	}
	if got := (assetcheck.Problem{File: "a/b.scene.yaml", Line: 42, Column: 7, Message: "bad"}).Location(); got != "a/b.scene.yaml:42:7" {
		t.Fatalf("Location() with column = %q", got)
	}
	if got := (assetcheck.Problem{File: "a/b.scene.yaml", Line: 42, Message: "bad"}).Location(); got != "a/b.scene.yaml:42" {
		t.Fatalf("Location() without column = %q", got)
	}
	if got := (assetcheck.Problem{File: "a/b.scene.yaml", Message: "bad"}).Location(); got != "a/b.scene.yaml" {
		t.Fatalf("Location() without line = %q", got)
	}
}

func TestProblemNamesSceneObject(t *testing.T) {
	// Missing sprite frame on a scene object attaches Object ID.
	fsys := project(t)
	fsys["scenes/room.scene.yaml"].Data = []byte(strings.Replace(roomScene, "frame: hero", "frame: ghost_frame", 1))
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 || r.Problems[0].Object != "hero" {
		t.Fatalf("missing sprite frame problem = %+v, want Object=%q", r.Problems, "hero")
	}

	// Missing material on a scene object attaches Object ID (not on external non-scene files).
	fsys = project(t)
	fsys["scenes/room.scene.yaml"].Data = []byte(strings.Replace(roomScene, "material: materials/stone.material.yaml", "material: materials/missing.material.yaml", 1))
	r = mustCheck(t, fsys)
	if len(r.Problems) != 1 || r.Problems[0].Object != "hero" {
		t.Fatalf("missing material problem = %+v, want Object=%q", r.Problems, "hero")
	}

	// Broken texture inside the external material file has empty Object (file-scoped, not a scene object).
	fsys = project(t)
	delete(fsys, "art/stone.png")
	r = mustCheck(t, fsys)
	if len(r.Problems) == 0 {
		t.Fatal("expected problem for missing art/stone.png")
	}
	for _, p := range r.Problems {
		if p.File != "scenes/room.scene.yaml" && p.Object != "" {
			t.Fatalf("non-scene problem %+v unexpectedly set Object=%q", p, p.Object)
		}
	}
}

func TestProblemsAreSortedAndCounted(t *testing.T) {
	fsys := project(t)
	delete(fsys, "art/sky.png")
	delete(fsys, "atlases/actors.png")
	fsys["scenes/room.scene.yaml"].Data = []byte(strings.Replace(roomScene, "frame: hero", "frame: villain", 1))
	r := mustCheck(t, fsys)
	var files []string
	for _, p := range r.Problems {
		files = append(files, p.File)
	}
	// The atlas whose image is missing still loads, so the scene's frame is still checked.
	want := []string{"atlases/actors.json", "maps/level.tmj", "scenes/room.scene.yaml"}
	if !slices.Equal(files, want) {
		t.Fatalf("problems in %q, want %q:\n%s", files, want, problems(r))
	}
	if got := r.Summary(); got != "1 scene, 2 maps, 1 tileset, 2 atlases: 3 problems" {
		t.Fatalf("Summary() = %q", got)
	}
}

func TestBrokenAtlasIsReportedOnce(t *testing.T) {
	fsys := project(t)
	fsys["atlases/actors.json"].Data = []byte(strings.Replace(actorsAtlas, `"scale": "1"`, `"scale": "-1"`, 1))
	fsys["scenes/room.scene.yaml"].Data = []byte(strings.Replace(roomScene, "frame: hero", "frame: villain", 1))
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 || r.Problems[0].File != "atlases/actors.json" {
		t.Fatalf("want only the atlas's own problem:\n%s", problems(r))
	}
}

func TestBrokenTilesetSkipsMapLoader(t *testing.T) {
	fsys := project(t)
	fsys["maps/tiles.tsj"].Data = []byte(strings.Replace(tilesTileset, `"name": "tiles",`, `"name": "tiles",,`, 1))
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 || r.Problems[0].File != "maps/tiles.tsj" || r.Problems[0].Line != 2 {
		t.Fatalf("want only the tileset's syntax error on line 2:\n%s", problems(r))
	}
}

func TestNearestAtlasWins(t *testing.T) {
	fsys := project(t)
	// A second project in a subdirectory has its own actors atlas, without the hero frame.
	fsys["other/nsgo.yaml"] = &fstest.MapFile{Data: []byte("name: Other\n")}
	fsys["other/actors.json"] = &fstest.MapFile{Data: []byte(strings.Replace(actorsAtlas, `"hero"`, `"villain"`, 1))}
	fsys["other/actors.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 16)}
	fsys["other/room.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nlayers:\n  - name: a\n    objects:\n      - id: v\n        sprite:\n          atlas: actors\n          frame: villain\n")}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("each scene should find its own project's atlas:\n%s", problems(r))
	}

	// Within one project, two atlases named alike at the same distance are ambiguous until named by path.
	fsys = project(t)
	fsys["sprites/actors.json"] = &fstest.MapFile{Data: []byte(actorsAtlas)}
	fsys["sprites/actors.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 16)}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, "is ambiguous: atlases/actors.json, sprites/actors.json") {
		t.Fatalf("want an ambiguous atlas:\n%s", problems(r))
	}
	fsys["scenes/room.scene.yaml"].Data = []byte(strings.Replace(roomScene, "atlas: actors", "atlas: sprites/actors", 1))
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("an atlas named by its path should resolve:\n%s", problems(r))
	}

	// An atlas beside the scene beats one elsewhere in the project.
	fsys = project(t)
	fsys["scenes/actors.json"] = &fstest.MapFile{Data: []byte(strings.Replace(actorsAtlas, `"hero"`, `"villain"`, 1))}
	fsys["scenes/actors.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 16)}
	r = mustCheck(t, fsys)
	if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, `(scenes/actors.json)`) {
		t.Fatalf("want the scene's sibling atlas to be used:\n%s", problems(r))
	}
}

func TestNearestAtlasCountsDirectories(t *testing.T) {
	villain := strings.Replace(actorsAtlas, `"hero"`, `"villain"`, 1)
	scene := "version: 1\nlayers:\n  - name: a\n    objects:\n      - id: v\n        sprite:\n          atlas: actors\n          frame: villain\n"
	cases := []struct {
		name string
		// scene is where the scene is; near holds the atlas it must find, which has the villain frame, and far one at a greater distance, which does not.
		scene, near, far string
	}{
		{"sibling beats subdirectory", "lv/lv.scene.yaml", "lv/actors.json", "lv/sub/actors.json"},
		{"root sibling beats subdirectory", "root.scene.yaml", "actors.json", "lv/actors.json"},
		{"parent beats cousin", "lv/a/a.scene.yaml", "lv/actors.json", "other/b/actors.json"},
		{"subdirectory beats cousin", "lv/lv.scene.yaml", "lv/sub/actors.json", "other/actors.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"nsgo.yaml": {Data: []byte("name: Test\n")},
				tc.scene:    {Data: []byte(scene)},
				tc.near:     {Data: []byte(villain)},
				tc.far:      {Data: []byte(actorsAtlas)},
				path.Join(path.Dir(tc.near), "actors.png"): {Data: pngBytes(t, 32, 16)},
				path.Join(path.Dir(tc.far), "actors.png"):  {Data: pngBytes(t, 32, 16)},
			}
			if r := mustCheck(t, fsys); !r.OK() || r.Atlases != 2 {
				t.Fatalf("want %s used for %s (%d atlases):\n%s", tc.near, tc.scene, r.Atlases, problems(r))
			}
		})
	}
}

func TestUnusableAtlasIsReported(t *testing.T) {
	sceneLine := lineOf(t, roomScene, "atlas: actors")
	cases := []struct {
		name, old, new string
		// line and msg are the problem expected in atlases/actors.json besides the scene's.
		line int
		msg  string
	}{
		{"syntax error", `"frames": {`, `"frames": {,`, 2, "invalid JSON"},
		{"not an atlas", `"meta": {`, `"info": {`, 0, "not an atlas: want top-level frames and meta objects"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			fsys["atlases/actors.json"].Data = []byte(strings.Replace(actorsAtlas, tc.old, tc.new, 1))
			r := mustCheck(t, fsys)
			if len(r.Problems) != 2 {
				t.Fatalf("%d problems, want 2:\n%s", len(r.Problems), problems(r))
			}
			a, s := r.Problems[0], r.Problems[1]
			if a.File != "atlases/actors.json" || a.Line != tc.line || !strings.Contains(a.Message, tc.msg) {
				t.Fatalf("atlas problem %q, want atlases/actors.json:%d with %q", a, tc.line, tc.msg)
			}
			if s.File != "scenes/room.scene.yaml" || s.Line != sceneLine || s.Message != `atlas "actors": atlases/actors.json is not a usable atlas` {
				t.Fatalf("scene problem %q", s)
			}
		})
	}

	// A JSON file no scene names as an atlas is none of the check's business.
	fsys := project(t)
	fsys["data/broken.json"] = &fstest.MapFile{Data: []byte("{,")}
	fsys["data/config.json"] = &fstest.MapFile{Data: []byte(`{"debug": true}`)}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("reported JSON files no scene uses:\n%s", problems(r))
	}
}

// A project that saves levels in separate .ldtkl files checks clean, including a scene naming one of those levels, and the check reads the .ldtkl file itself.
func TestLDtkExternalLevelLoads(t *testing.T) {
	withExternal := func(t *testing.T, ldtkl string) fstest.MapFS {
		fsys := tilesetProject(t)
		text := string(fsys["world.ldtk"].Data)
		if !strings.Contains(text, `"layerInstances": []`) {
			t.Fatal(`world.ldtk does not contain "layerInstances": []`)
		}
		fsys["world.ldtk"].Data = []byte(strings.Replace(text, `"layerInstances": []`, `"externalRelPath": "world/Level_0.ldtkl",`+"\n"+`      "layerInstances": null`, 1))
		fsys["world/Level_0.ldtkl"] = &fstest.MapFile{Data: []byte(ldtkl)}
		return fsys
	}
	if r := mustCheck(t, withExternal(t, `{"identifier": "Level_0", "pxWid": 32, "pxHei": 16, "layerInstances": []}`)); !r.OK() {
		t.Fatalf("problems in a project with an external level:\n%s", problems(r))
	}
	r := mustCheck(t, withExternal(t, `{"identifier": "Level_0", "layerInstances": [`))
	if r.OK() || !strings.Contains(problems(r), "Level_0.ldtkl") {
		t.Fatalf("want the malformed external level reported:\n%s", problems(r))
	}
}

// A malformed external level file is reported once, at its own line, rather than against the .ldtk project.
func TestLDtkMalformedExternalLevelReportedInItsFile(t *testing.T) {
	fsys := tilesetProject(t)
	text := string(fsys["world.ldtk"].Data)
	fsys["world.ldtk"].Data = []byte(strings.Replace(text, `"layerInstances": []`, `"externalRelPath": "world/Level_0.ldtkl",`+"\n"+`      "layerInstances": null`, 1))
	fsys["world/Level_0.ldtkl"] = &fstest.MapFile{Data: []byte("{\n\"identifier\": \"Level_0\",,\n}")}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 || r.Problems[0].File != "world/Level_0.ldtkl" || r.Problems[0].Line != 2 {
		t.Fatalf("want one problem at world/Level_0.ldtkl:2:\n%s", problems(r))
	}
}

// The levels of a multi-world LDtk project (worlds[*].levels) have their external level files and backgrounds checked at their own lines.
func TestLDtkMultiWorldLevelReferences(t *testing.T) {
	const multiWorld = `{
  "defaultGridSize": 16,
  "defs": {"tilesets": [], "layers": []},
  "levels": [],
  "worlds": [
    {
      "identifier": "Overworld",
      "levels": [
        {
          "identifier": "Level_0",
          "pxWid": 32,
          "pxHei": 16,
          "externalRelPath": "world/Level_0.ldtkl",
          "layerInstances": null
        }
      ]
    },
    {
      "identifier": "Caves",
      "levels": [
        {
          "identifier": "Cave_0",
          "pxWid": 32,
          "pxHei": 16,
          "bgRelPath": "art/cave_bg.png",
          "layerInstances": []
        }
      ]
    }
  ]
}`
	for _, tc := range []struct{ name, marker, msg string }{
		{"external level", `"externalRelPath"`, `external level "world/Level_0.ldtkl": not found`},
		{"background", `"bgRelPath"`, `level background "art/cave_bg.png": not found`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			fsys["world.ldtk"] = &fstest.MapFile{Data: []byte(multiWorld)}
			if tc.name == "background" {
				fsys["world/Level_0.ldtkl"] = &fstest.MapFile{Data: []byte(`{"identifier": "Level_0", "pxWid": 32, "pxHei": 16, "layerInstances": []}`)}
			} else {
				fsys["art/cave_bg.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 16)}
			}
			r := mustCheck(t, fsys)
			want := lineOf(t, multiWorld, tc.marker)
			if len(r.Problems) != 1 || r.Problems[0].File != "world.ldtk" || r.Problems[0].Line != want || !strings.Contains(r.Problems[0].Message, tc.msg) {
				t.Fatalf("want one problem at world.ldtk:%d with %q:\n%s", want, tc.msg, problems(r))
			}
		})
	}
}

func TestSkipsDirectoriesTheGoCommandSkips(t *testing.T) {
	fsys := project(t)
	for _, dir := range []string{"testdata", ".cache", "_old", "maps/testdata"} {
		fsys[dir+"/bad.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 9\n")}
		fsys[dir+"/bad.tmj"] = &fstest.MapFile{Data: []byte("{")}
	}
	if r := mustCheck(t, fsys); !r.OK() || r.Scenes != 1 {
		t.Fatalf("checked skipped directories (%d scenes):\n%s", r.Scenes, problems(r))
	}
}

func TestCheckFailsWithoutRoot(t *testing.T) {
	if _, err := assetcheck.Check(os.DirFS("does-not-exist")); err == nil {
		t.Fatal("Check of a missing directory succeeded")
	}
}

// TestExamples checks the repository's sample games, as the CI workflow does with game check.
func TestExamples(t *testing.T) {
	r, err := assetcheck.Check(os.DirFS("../../../examples"))
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() {
		t.Fatalf("problems in the examples:\n%s", problems(r))
	}
	if r.Maps == 0 || r.Atlases == 0 {
		t.Fatalf("found no maps or atlases in the examples: %s", r.Summary())
	}
}

func FuzzCheckScene(f *testing.F) {
	f.Add([]byte(roomScene))
	f.Add([]byte("version: 1\nlayers:\n  - name: a\n    tilemap:\n      tileWidth: 16\n      tileHeight: 16\n      width: 2\n      height: 1\n      tileset: tiles\n      data: [1, 9]\n"))
	f.Add([]byte("version: 1\nname: [x\n"))
	base := project(f)
	f.Fuzz(func(t *testing.T, scene []byte) {
		fsys := fstest.MapFS{}
		for k, v := range base {
			fsys[k] = v
		}
		fsys["scenes/room.scene.yaml"] = &fstest.MapFile{Data: scene}
		r, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatal(err)
		}
		lines := yamlLines(scene)
		for _, p := range r.Problems {
			if p.Line < 0 || (p.File == "scenes/room.scene.yaml" && p.Line > lines) {
				t.Fatalf("problem %q has line %d outside the %d-line file %q", p, p.Line, lines, scene)
			}
		}
	})
}

func FuzzCheckTiledMap(f *testing.F) {
	f.Add([]byte(levelMap))
	f.Add([]byte(`{"tilesets": [{"source": "../x.tsj"}], "layers": [{"type": "group", "layers": [{"type": "imagelayer", "image": "C:/x.png"}]}]}`))
	f.Add([]byte("[[[[1]]]]"))
	base := project(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		fsys := fstest.MapFS{}
		for k, v := range base {
			fsys[k] = v
		}
		fsys["maps/level.tmj"] = &fstest.MapFile{Data: data}
		r, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatal(err)
		}
		lines := bytes.Count(data, []byte("\n")) + 1
		for _, p := range r.Problems {
			if p.Line < 0 || (p.File == "maps/level.tmj" && p.Line > lines) {
				t.Fatalf("problem %q has line %d outside the %d-line file %q", p, p.Line, lines, data)
			}
		}
	})
}

func BenchmarkCheck(b *testing.B) {
	fsys := project(b)
	for b.Loop() {
		if _, err := assetcheck.Check(fsys); err != nil {
			b.Fatal(err)
		}
	}
}

// yamlLines returns how many lines YAML counts in data: it breaks lines at CR, LF, CRLF, NEL and the Unicode line and paragraph separators, not only at LF.
func yamlLines(data []byte) int {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	return 1 + strings.Count(s, "\n") + strings.Count(s, "\r") + strings.Count(s, "\u0085") + strings.Count(s, "\u2028") + strings.Count(s, "\u2029")
}

// gameHead is the smallest valid game.yaml, which the cases extend.
const gameHead = "version: 2\nname: G\nid: dev.example.g\nappVersion: '1'\nwindow: {width: 1, height: 1}\n"

func TestReferencesBetweenProjectFiles(t *testing.T) {
	const enemy = "version: 2\nuid: enemy00000001\nlayers:\n  - name: a\n    objects:\n      - id: body\n"
	const index = `version: 1
files:
  - path: art/stone.png
    sha256: SHA
  - path: materials/stone.material.yaml
    uid: mat0000000001
  - path: scenes/enemy.yaml
    uid: enemy00000001
`
	base := func(t *testing.T) fstest.MapFS {
		fsys := project(t)
		fsys["game.yaml"] = &fstest.MapFile{Data: []byte(gameHead + "autoload:\n  scenes:\n    - name: room\n      path: scenes/room.scene.yaml\n  resources:\n    - name: stone\n      path: materials/stone.material.yaml\n")}
		fsys["scenes/enemy.yaml"] = &fstest.MapFile{Data: []byte(enemy)}
		fsys["scenes/room.scene.yaml"].Data = []byte(strings.Replace(roomScene, "version: 1", "version: 2", 1) + "      - id: foe\n        scene: scenes/enemy.yaml\n")
		fsys["materials/stone.material.yaml"].Data = []byte(strings.Replace(stoneMaterial, "version: 1\n", "version: 1\nuid: mat0000000001\n", 1))
		sum := sha256.Sum256(fsys["art/stone.png"].Data)
		fsys["game.index.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(index, "SHA", hex.EncodeToString(sum[:]), 1))}
		return fsys
	}
	if r := mustCheck(t, base(t)); !r.OK() {
		t.Fatalf("problems in a clean project:\n%s", problems(r))
	}
	cases := []struct {
		name   string
		change func(fsys fstest.MapFS)
		want   []string
	}{
		{"missing instanced scene", func(fsys fstest.MapFS) { delete(fsys, "scenes/enemy.yaml") }, []string{
			`scenes/room.scene.yaml:%d: scene "scenes/enemy.yaml": not found`,
		}},
		{"missing autoload", func(fsys fstest.MapFS) {
			fsys["game.yaml"].Data = []byte(strings.Replace(string(fsys["game.yaml"].Data), "room.scene.yaml", "hall.scene.yaml", 1))
		}, []string{`game.yaml:9: autoload scene "scenes/hall.scene.yaml": not found`}},
		{"moved scene", func(fsys fstest.MapFS) {
			fsys["actors/enemy.yaml"] = fsys["scenes/enemy.yaml"]
			delete(fsys, "scenes/enemy.yaml")
		}, []string{`scenes/room.scene.yaml:%d: scene "scenes/enemy.yaml": not found; it moved to "actors/enemy.yaml"; run game index to update the reference`}},
		{"moved material", func(fsys fstest.MapFS) {
			fsys["materials/rock/stone.material.yaml"] = fsys["materials/stone.material.yaml"]
			delete(fsys, "materials/stone.material.yaml")
		}, []string{
			`game.yaml:12: autoload resource "materials/stone.material.yaml": not found; it moved to "materials/rock/stone.material.yaml"; run game index to update the reference`,
			`scenes/room.scene.yaml:%d: material "materials/stone.material.yaml": not found; it moved to "materials/rock/stone.material.yaml"; run game index to update the reference`,
		}},
		{"moved texture", func(fsys fstest.MapFS) {
			fsys["art/stones/stone.png"] = fsys["art/stone.png"]
			delete(fsys, "art/stone.png")
		}, []string{`materials/stone.material.yaml:5: texture "art/stone.png": not found; it moved to "art/stones/stone.png"; run game index to update the reference`}},
		{"shared uid", func(fsys fstest.MapFS) { fsys["scenes/copy.scene.yaml"] = fsys["scenes/enemy.yaml"] }, nil},
		{"uid shared with another project", func(fsys fstest.MapFS) {
			fsys["other/go.mod"] = &fstest.MapFile{Data: []byte("module other\n")}
			fsys["other/enemy.scene.yaml"] = fsys["scenes/enemy.yaml"]
		}, nil},
		{"missing override material", func(fsys fstest.MapFS) {
			fsys["scenes/room.scene.yaml"].Data = append(fsys["scenes/room.scene.yaml"].Data, "        overrides:\n          body:\n            material: materials/gone.material.yaml\n"...)
		}, []string{`scenes/room.scene.yaml:%d: material "materials/gone.material.yaml": not found`}},
		{"missing layer override tilemap", func(fsys fstest.MapFS) {
			fsys["scenes/derived.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 2\ninherits: scenes/enemy.yaml\nlayerOverrides:\n  a:\n    tilemap:\n      source: maps/gone.tmj\n")}
		}, []string{`scenes/derived.scene.yaml:6: tilemap source "maps/gone.tmj": not found`}},
		{"missing material in an instanced scene", func(fsys fstest.MapFS) {
			fsys["scenes/enemy.yaml"].Data = []byte(enemy + "        material: materials/gone.material.yaml\n")
		}, []string{`scenes/enemy.yaml:7: material "materials/gone.material.yaml": not found`}},
		{"missing texture of an autoloaded material", func(fsys fstest.MapFS) {
			fsys["materials/extra.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Extra\ntexture: art/gone.png\n")}
			fsys["game.yaml"].Data = append(fsys["game.yaml"].Data, "    - name: extra\n      path: materials/extra.material.yaml\n"...)
		}, []string{`materials/extra.material.yaml:4: texture "art/gone.png": not found`}},
		{"assets", func(fsys fstest.MapFS) {
			fsys["game.yaml"].Data = append(fsys["game.yaml"].Data, "assets:\n  atlases:\n    - name: ui\n      in: art/ui\n      out: gen/atlases\n    - name: hud\n      in: art\n      out: gen/atlases\n  textures:\n    - in: art/stone.png\n      out: gen/stone.ktx2\n"...)
		}, []string{`game.yaml:16: assets atlas in "art/ui": not found`}},
		{"invalid game.yaml", func(fsys fstest.MapFS) { fsys["game.yaml"].Data = []byte("version: 2\n") }, nil},
		{"broken index", func(fsys fstest.MapFS) {
			fsys["game.index.yaml"].Data = append(fsys["game.index.yaml"].Data, "    size: 3\n"...)
		}, []string{`game.index.yaml:9: field size not found in type refs.IndexEntry`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := base(t)
			tc.change(fsys)
			r := mustCheck(t, fsys)
			var got []string
			for _, p := range r.Problems {
				got = append(got, p.String())
			}
			var want []string
			for _, w := range tc.want {
				if strings.Contains(w, "%d") {
					marker := `scene: scenes/enemy.yaml`
					switch {
					case strings.Contains(w, "gone.material"):
						marker = "material: materials/gone"
					case strings.Contains(w, "material"):
						marker = "material: materials"
					}
					w = fmt.Sprintf(w, lineOf(t, string(fsys["scenes/room.scene.yaml"].Data), marker))
				}
				want = append(want, w)
			}
			switch tc.name {
			case "uid shared with another project":
				if len(got) != 0 {
					t.Fatalf("problems:\n%s", strings.Join(got, "\n"))
				}
				return
			case "invalid game.yaml":
				if len(got) != 1 || !strings.HasPrefix(got[0], "game.yaml:1: project: ") {
					t.Fatalf("problems:\n%s", strings.Join(got, "\n"))
				}
				return
			}
			if tc.name == "shared uid" {
				// A copy is reported where it is read; which of the two files is the copy is for game index to decide.
				if len(got) != 1 || !strings.Contains(got[0], `scenes/enemy.yaml:2: uid "enemy00000001" is also the uid of scenes/copy.scene.yaml`) {
					t.Fatalf("problems:\n%s", strings.Join(got, "\n"))
				}
				return
			}
			if !slices.Equal(got, want) {
				t.Fatalf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

func TestCheckReportsMalformedObjectGroupWithFileAndLine(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/ok.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: world
    objects:
      - id: door_a
        groups: [doors, interactable]
`)},
		"scenes/bad_group.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: world
    objects:
      - id: door_a
        groups:
          - doors
          - bad group
`)},
		"scenes/bad_override_group.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
inherits: scenes/ok.scene.yaml
overrides:
  door_a:
    groups:
      - 1invalid
`)},
	}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 2 {
		t.Fatalf("expected 2 problems, got %d: %+v", len(r.Problems), r.Problems)
	}
	want := []struct {
		file string
		line int
		sub  string
	}{
		{"scenes/bad_group.scene.yaml", 8, `group "bad group"`},
		{"scenes/bad_override_group.scene.yaml", 6, `group "1invalid"`},
	}
	for i, w := range want {
		p := r.Problems[i]
		if p.File != w.file || p.Line != w.line || !strings.Contains(p.Message, w.sub) {
			t.Fatalf("problem[%d] = %s:%d %q, want %s:%d containing %q", i, p.File, p.Line, p.Message, w.file, w.line, w.sub)
		}
	}
}

func TestCheckVerifiesScaledAtlasVariants(t *testing.T) {
	png32 := pngBytes(t, 32, 32)
	png16 := pngBytes(t, 16, 16)
	gameYAML := `version: 2
name: Scaled
id: dev.example.scaled
appVersion: '1'
window: {width: 320, height: 240}
assets:
  atlases:
    - name: actors
      in: art/actors
      out: assets/atlases
      scales: [1, 0.5]
`
	fullJSON := `{
  "frames": {
    "hero.png": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}},
    "slime.png": {"frame": {"x": 16, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
  },
  "meta": {"image": "actors.png", "size": {"w": 32, "h": 32}, "scale": "1"}
}`
	halfJSON := `{
  "frames": {
    "hero.png": {"frame": {"x": 0, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}},
    "slime.png": {"frame": {"x": 8, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}}
  },
  "meta": {"image": "actors@0.5x.png", "size": {"w": 16, "h": 16}, "scale": "0.5"}
}`
	base := func() fstest.MapFS {
		return fstest.MapFS{
			"game.yaml":                       {Data: []byte(gameYAML)},
			"art/actors/hero.png":             {Data: png32},
			"assets/atlases/actors.json":      {Data: []byte(fullJSON)},
			"assets/atlases/actors.png":       {Data: png32},
			"assets/atlases/actors@0.5x.json": {Data: []byte(halfJSON)},
			"assets/atlases/actors@0.5x.png":  {Data: png16},
		}
	}

	t.Run("matching variants pass", func(t *testing.T) {
		r := mustCheck(t, base())
		if !r.OK() {
			t.Fatalf("unexpected problems: %v", r.Problems)
		}
	})

	t.Run("unbuilt outputs pass", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":           {Data: []byte(gameYAML)},
			"art/actors/hero.png": {Data: png32},
		}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("unexpected problems: %v", r.Problems)
		}
	})

	t.Run("missing frame in variant", func(t *testing.T) {
		fsys := base()
		fsys["assets/atlases/actors@0.5x.json"] = &fstest.MapFile{Data: []byte(`{
  "frames": {
    "hero.png": {"frame": {"x": 0, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}}
  },
  "meta": {"image": "actors@0.5x.png", "size": {"w": 16, "h": 16}, "scale": "0.5"}
}`)}
		r := mustCheck(t, fsys)
		if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, "missing frames") || !strings.Contains(r.Problems[0].Message, "slime.png") {
			t.Fatalf("problems = %v, want missing slime.png", r.Problems)
		}
	})

	t.Run("extra frame in variant", func(t *testing.T) {
		fsys := base()
		fsys["assets/atlases/actors@0.5x.json"] = &fstest.MapFile{Data: []byte(`{
  "frames": {
    "hero.png": {"frame": {"x": 0, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}},
    "slime.png": {"frame": {"x": 8, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}},
    "ghost.png": {"frame": {"x": 0, "y": 8, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}}
  },
  "meta": {"image": "actors@0.5x.png", "size": {"w": 16, "h": 16}, "scale": "0.5"}
}`)}
		r := mustCheck(t, fsys)
		if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, "extra frames") || !strings.Contains(r.Problems[0].Message, "ghost.png") {
			t.Fatalf("problems = %v, want extra ghost.png", r.Problems)
		}
	})

	t.Run("mismatched meta.scale", func(t *testing.T) {
		fsys := base()
		fsys["assets/atlases/actors@0.5x.json"] = &fstest.MapFile{Data: []byte(strings.Replace(halfJSON, `"0.5"`, `"1"`, 1))}
		r := mustCheck(t, fsys)
		if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, "meta.scale") {
			t.Fatalf("problems = %v, want meta.scale mismatch", r.Problems)
		}
	})

	t.Run("missing declared scale variant", func(t *testing.T) {
		fsys := base()
		delete(fsys, "assets/atlases/actors@0.5x.json")
		delete(fsys, "assets/atlases/actors@0.5x.png")
		r := mustCheck(t, fsys)
		if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, "missing scale 0.5 variant") {
			t.Fatalf("problems = %v, want missing scale 0.5 variant", r.Problems)
		}
	})

	t.Run("multi-page 1x matches single-page 0.5x", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":                       {Data: []byte(gameYAML)},
			"art/actors/hero.png":             {Data: png32},
			"assets/atlases/actors-0.json":    {Data: []byte(`{"frames":{"hero.png":{"frame":{"x":0,"y":0,"w":16,"h":16},"sourceSize":{"w":16,"h":16}}},"meta":{"image":"actors-0.png","size":{"w":32,"h":32},"scale":"1"}}`)},
			"assets/atlases/actors-0.png":     {Data: png32},
			"assets/atlases/actors-1.json":    {Data: []byte(`{"frames":{"slime.png":{"frame":{"x":0,"y":0,"w":16,"h":16},"sourceSize":{"w":16,"h":16}}},"meta":{"image":"actors-1.png","size":{"w":32,"h":32},"scale":"1"}}`)},
			"assets/atlases/actors-1.png":     {Data: png32},
			"assets/atlases/actors@0.5x.json": {Data: []byte(halfJSON)},
			"assets/atlases/actors@0.5x.png":  {Data: png16},
		}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("unexpected problems: %v", r.Problems)
		}
	})
}
