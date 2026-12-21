package project_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

// solidPNG returns a w by h PNG filled with c.
func solidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

const greenTMX = `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" renderorder="right-down" width="1" height="1" tilewidth="16" tileheight="16" infinite="0">
 <tileset firstgid="1" name="green" tilewidth="16" tileheight="16" tilecount="1" columns="1">
  <image source="../art/green.png" width="16" height="16"/>
 </tileset>
 <layer id="1" name="ground" width="1" height="1">
  <data encoding="csv">1</data>
 </layer>
</map>
`

const blueLDtk = `{
	"defaultGridSize": 16,
	"defs": {
		"tilesets": [{"uid": 10, "identifier": "Blue", "relPath": "blue.png", "pxWid": 16, "pxHei": 16, "tileGridSize": 16, "spacing": 0, "padding": 0, "__cWid": 1, "__cHei": 1}],
		"layers": [{"uid": 20, "identifier": "Ground", "type": "Tiles", "gridSize": 16, "tilesetDefUid": 10}]
	},
	"levels": [
		{"identifier": "Level_0", "uid": 0, "worldX": 0, "worldY": 0, "pxWid": 16, "pxHei": 16, "layerInstances": [
			{"__identifier": "Ground", "__type": "Tiles", "__cWid": 1, "__cHei": 1, "__gridSize": 16, "__opacity": 1, "__tilesetDefUid": 10, "layerDefUid": 20, "visible": true,
			 "gridTiles": [{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}]}
		]}
	]
}`

func TestResolverImagesDrawInAHeadlessRender(t *testing.T) {
	red, green, blue := color.RGBA{R: 0xff, A: 0xff}, color.RGBA{G: 0xff, A: 0xff}, color.RGBA{B: 0xff, A: 0xff}
	fsys := fstest.MapFS{
		"tilesets/red.tileset.yaml": file("version: 1\ntileWidth: 16\ntileHeight: 16\nimage: tiles/red.png\ncolumns: 1\ntileCount: 1\n"),
		"tiles/red.png":             {Data: solidPNG(t, 16, 16, red)},
		"maps/green.tmx":            file(greenTMX),
		"art/green.png":             {Data: solidPNG(t, 16, 16, green)},
		"maps/blue.ldtk":            file(blueLDtk),
		"maps/blue.png":             {Data: solidPNG(t, 16, 16, blue)},
	}
	for _, tc := range []struct {
		name string
		tm   *sceneformat.TilemapDoc
		want color.RGBA
	}{
		{"yaml tileset", &sceneformat.TilemapDoc{TileWidth: 16, TileHeight: 16, Width: 1, Height: 1, TilesetFile: "tilesets/red.tileset.yaml", TileLayers: []sceneformat.TileLayerDoc{{Name: "floor", Rows: []string{"0"}}}}, red},
		{"tiled tmx", &sceneformat.TilemapDoc{Source: "maps/green.tmx"}, green},
		{"ldtk", &sceneformat.TilemapDoc{Source: "maps/blue.ldtk"}, blue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "map", Tilemap: tc.tm}}}
			built, err := sceneformat.Build(doc, project.NewResolver(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			var d core.Drawing
			built.Draw(&d)
			img, skipped := softraster.Rasterize(&d, 16, 16, 0)
			if skipped.Images != 0 {
				t.Fatalf("Skipped.Images = %d, want 0", skipped.Images)
			}
			if got := img.RGBAAt(8, 8); got != tc.want {
				t.Fatalf("pixel (8, 8) = %v, want the tile's %v", got, tc.want)
			}
		})
	}
}

func TestResolverImage(t *testing.T) {
	fsys := fstest.MapFS{"tiles/a.png": {Data: []byte("first"), ModTime: time.Unix(1, 0)}}
	r := project.NewResolver(fsys)

	first, err := r.Image("tiles/a.png")
	if err != nil || first.URI != "tiles/a.png" || string(first.Data) != "first" {
		t.Fatalf("Image = %+v, %v", first, err)
	}
	// An unchanged file is served from what was read, the same bytes, so the renderer does not decode it again.
	again, err := r.ForScene("scenes/level.scene.yaml").Image("tiles/a.png")
	if err != nil || len(again.Data) == 0 || &again.Data[0] != &first.Data[0] {
		t.Fatalf("Image of an unchanged file = %+v, %v; want the bytes read before", again, err)
	}

	// A file saved since, with a new modification time, is read again, even at the same size.
	fsys["tiles/a.png"] = &fstest.MapFile{Data: []byte("again"), ModTime: time.Unix(2, 0)}
	if got, err := r.Image("tiles/a.png"); err != nil || string(got.Data) != "again" {
		t.Fatalf("Image after the file changed = %q, %v", got.Data, err)
	}
	// Refresh forgets what was read.
	fsys["tiles/a.png"] = &fstest.MapFile{Data: []byte("third"), ModTime: time.Unix(2, 0)}
	r.Refresh()
	if got, err := r.Image("tiles/a.png"); err != nil || string(got.Data) != "third" {
		t.Fatalf("Image after Refresh = %q, %v", got.Data, err)
	}

	// A path that names no file of the project is left as a URI, as without an ImageResolver.
	for _, p := range []string{"tiles/missing.png", "../outside.png", "/abs.png"} {
		if got, err := r.Image(p); err != nil || got.URI != p || got.Data != nil {
			t.Errorf("Image(%q) = %+v, %v; want a bare URI", p, got, err)
		}
	}
	// A path that cannot be read as a file is an error.
	fsys["tiles/dir/x.png"] = file("x")
	if _, err := r.Image("tiles/dir"); err == nil {
		t.Error("Image of a directory succeeded")
	}
}
