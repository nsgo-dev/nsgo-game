package sceneformat_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// wantFieldError checks that err carries a *FieldError at path, that its message is msg, and, when object is not empty, that the FieldError sits directly inside the *ObjectError for that object.
func wantFieldError(t *testing.T, err error, object string, path []string, msg string) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil")
	}
	if err.Error() != msg {
		t.Fatalf("error text = %q, want %q", err.Error(), msg)
	}
	fe, ok := errors.AsType[*sceneformat.FieldError](err)
	if !ok {
		t.Fatalf("error = %v, want a FieldError", err)
	}
	if !slices.Equal(fe.Path, path) {
		t.Fatalf("FieldError.Path = %q, want %q", fe.Path, path)
	}
	if object != "" {
		oe, ok := errors.AsType[*sceneformat.ObjectError](err)
		if !ok || oe.Object != object || oe.Err != error(fe) {
			t.Fatalf("error = %v, want the FieldError inside object %q's ObjectError", err, object)
		}
	}
}

func TestSkeletalFieldErrors(t *testing.T) {
	assets := sceneformat.FSAssets{
		FS:      fstest.MapFS{"rigs/hero.skel.yaml": &fstest.MapFile{Data: []byte(testRigYAML)}},
		Atlases: sceneformat.AtlasMap{"hero": testRigAtlas()},
	}
	// sceneDoc puts the rigged object in the second layer, as the first child of the second object.
	sceneDoc := func(comp map[string]any) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{
			{Name: "bg"},
			{Name: "main", Objects: []sceneformat.ObjectDoc{
				{ID: "ok"},
				{ID: "parent", Children: []sceneformat.ObjectDoc{{ID: "hero", Components: map[string]any{sceneformat.SkeletalComponentName: comp}}}},
			}},
		}}
	}
	comp := func(kv ...any) map[string]any {
		m := map[string]any{"version": 1, "rig": "rigs/hero.skel.yaml", "atlas": "hero"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	base := []string{"layers", "1", "objects", "1", "children", "0", "components", "skeletal"}
	cases := []struct {
		name  string
		comp  map[string]any
		field string
		msg   string
	}{
		{"atlas load failure", comp("atlas", "gone"), "atlas", `sceneformat: layer "main" object "hero": sceneformat: resolve atlas "gone": atlas "gone" not found`},
		{"rig read failure", comp("rig", "rigs/gone.skel.yaml"), "rig", `sceneformat: layer "main" object "hero": read skeletal rig "rigs/gone.skel.yaml": open rigs/gone.skel.yaml: file does not exist`},
		{"rig path", comp("rig", "../hero.skel.yaml"), "rig", `sceneformat: layer "main" object "hero": skeletal rig "../hero.skel.yaml" must be a slash-separated path relative to the project root`},
		{"unknown skin", comp("skin", "missing"), "skin", `sceneformat: layer "main" object "hero": skeletal: unknown skin "missing"`},
		{"unknown animation", comp("animation", "fly"), "animation", `sceneformat: layer "main" object "hero": skeletal: unknown animation "fly"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Build(sceneDoc(tc.comp), assets)
			wantFieldError(t, err, "hero", append(slices.Clone(base), tc.field), tc.msg)
		})
	}
	t.Run("instantiate atlas load failure", func(t *testing.T) {
		host, err := sceneformat.Build(&sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "actors"}}}, assets)
		if err != nil {
			t.Fatal(err)
		}
		_, err = host.Instantiate(sceneDoc(comp("atlas", "gone")), assets, sceneformat.InstanceOptions{Layer: "actors", Prefix: "enemy"})
		wantFieldError(t, err, "enemy/hero", append(slices.Clone(base), "atlas"), `sceneformat: layer "actors" object "enemy/hero": sceneformat: resolve atlas "gone": atlas "gone" not found`)
	})
}

// atlasTileset is a YAML tileset of two frames of the atlas "tiles".
const atlasTileset = "version: 1\ntileWidth: 16\ntileHeight: 16\natlas: tiles\nframes: [a, b]\n"

func TestTilesetFileFieldErrors(t *testing.T) {
	atlases := sceneformat.AtlasMap{"tiles": makeInstanceTestAtlas(t, "asset:tiles.png", "a", "b")}
	files := func(tileset string) sceneformat.FSAssets {
		fsys := fstest.MapFS{}
		if tileset != "" {
			fsys["tiles/t.tileset.yaml"] = &fstest.MapFile{Data: []byte(tileset)}
		}
		return sceneformat.FSAssets{FS: fsys, Atlases: atlases}
	}
	layered := func(rows ...string) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "bg"}, {Name: "ground", Tilemap: &sceneformat.TilemapDoc{
			TileWidth: 16, TileHeight: 16, Width: 2, Height: 2, TilesetFile: "tiles/t.tileset.yaml",
			TileLayers: []sceneformat.TileLayerDoc{{Name: "floor", Rows: []string{"0 1", "1 0"}}, {Name: "deco", Rows: rows}},
		}}}}
	}
	single := func(data ...int) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 2, Tilemaps: map[string]*sceneformat.TilemapDoc{"cave": {
			TileWidth: 16, TileHeight: 16, Width: 2, Height: 2, TilesetFile: "tiles/t.tileset.yaml", Data: data,
		}}, Layers: []sceneformat.LayerDoc{{Name: "ground", Tilemap: &sceneformat.TilemapDoc{Ref: "cave"}}}}
	}
	lp := []string{"layers", "1", "tilemap"}
	sp := []string{"tilemaps", "cave"}
	cases := []struct {
		name     string
		doc      *sceneformat.SceneDoc
		res      sceneformat.FSAssets
		path     []string
		msg      string
		loadFile string // the file a *loaderr.Error in the chain must name, if any
	}{
		{"layered tileset read failure", layered(". .", ". ."), files(""), at(lp, "tilesetFile"), `sceneformat: layer "ground" tilemap: read "tiles/t.tileset.yaml": open tiles/t.tileset.yaml: file does not exist`, ""},
		{"layered tileset parse failure", layered(". .", ". ."), files("version: 1\ntileWidth: 0\n"), at(lp, "tilesetFile"), "", "tiles/t.tileset.yaml"},
		{"layered tileset atlas failure", layered(". .", ". ."), files("version: 1\ntileWidth: 16\ntileHeight: 16\natlas: gone\nframes: [a]\n"), at(lp, "tilesetFile"), `sceneformat: layer "ground" tilemap tileset "tiles/t.tileset.yaml": tilemap: tileset "": atlas "gone": sceneformat: resolve atlas "gone": atlas "gone" not found`, ""},
		{"layered tile out of range", layered(". .", ". 5"), files(atlasTileset), at(lp, "tileLayers", "1", "rows", "1"), `sceneformat: layer "ground" tilemap tile layer "deco" row 1 column 1 places tile 5, but tileset "tiles/t.tileset.yaml" has 2 tiles`, ""},
		{"single tileset atlas failure", single(1, 2, 0, 1), files("version: 1\ntileWidth: 16\ntileHeight: 16\natlas: gone\nframes: [a]\n"), at(sp, "tilesetFile"), `sceneformat: layer "ground" tilemap tileset "tiles/t.tileset.yaml": tilemap: tileset "": atlas "gone": sceneformat: resolve atlas "gone": atlas "gone" not found`, ""},
		{"single tileset read failure", single(1, 2, 0, 1), files(""), at(sp, "tilesetFile"), `sceneformat: layer "ground" tilemap: read "tiles/t.tileset.yaml": open tiles/t.tileset.yaml: file does not exist`, ""},
		{"single tile out of range", single(1, 2, 0, 7), files(atlasTileset), at(sp, "data", "3"), `sceneformat: layer "ground" tilemap row 1 column 1 places tile 6, but tileset "tiles/t.tileset.yaml" has 2 tiles`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Build(tc.doc, tc.res)
			msg := tc.msg
			if msg == "" && err != nil {
				msg = err.Error()
			}
			wantFieldError(t, err, "", tc.path, msg)
			if tc.loadFile != "" {
				le, ok := errors.AsType[*loaderr.Error](err)
				if !ok || le.File != tc.loadFile {
					t.Fatalf("error = %v, want a loaderr.Error naming %s", err, tc.loadFile)
				}
			}
		})
	}
}

func TestTilemapSourceFieldErrors(t *testing.T) {
	atlases := sceneformat.AtlasMap{"tiles": makeInstanceTestAtlas(t, "asset:tiles.png", "1")}
	scene := func(src string) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "bg"}, {Name: "ground", Tilemap: &sceneformat.TilemapDoc{Source: src}}}}
	}
	refScene := &sceneformat.SceneDoc{Version: 2, Tilemaps: map[string]*sceneformat.TilemapDoc{"cave": {Source: "maps/level.tmj"}}, Layers: []sceneformat.LayerDoc{{Name: "ground", Tilemap: &sceneformat.TilemapDoc{Ref: "cave"}}}}
	fsAssets := sceneformat.FSAssets{FS: fstest.MapFS{
		"maps/bad.tmj":  &fstest.MapFile{Data: []byte("{")},
		"maps/bad.ldtk": &fstest.MapFile{Data: []byte("{}")},
	}, Atlases: atlases}
	loaded := externalResolver{AtlasMap: atlases, maps: map[string]*sceneformat.TilemapDoc{
		"maps/level.tmj":   {TileWidth: 16, TileHeight: 16, Width: 1, Height: 1, Tileset: "gone", Data: []int{1}},
		"maps/frames.tmj":  {TileWidth: 16, TileHeight: 16, Width: 2, Height: 1, Tileset: "tiles", Data: []int{1, 4}},
		"maps/invalid.tmj": {TileWidth: 0, TileHeight: 16, Width: 1, Height: 1, Tileset: "tiles", Data: []int{1}},
		"maps/nil.tmj":     nil,
	}}
	lp := []string{"layers", "1", "tilemap", "source"}
	cases := []struct {
		name string
		doc  *sceneformat.SceneDoc
		res  sceneformat.AssetResolver
		path []string
		msg  string
	}{
		{"file read failure", scene("maps/gone.tmj"), fsAssets, lp, `sceneformat: layer "ground" tilemap source "maps/gone.tmj": read "maps/gone.tmj": open maps/gone.tmj: file does not exist`},
		{"tiled parse failure", scene("maps/bad.tmj"), fsAssets, lp, ""},
		{"ldtk parse failure", scene("maps/bad.ldtk"), fsAssets, lp, ""},
		{"resolver failure", scene("maps/gone.tmj"), loaded, lp, `sceneformat: layer "ground" tilemap source "maps/gone.tmj": tilemap "maps/gone.tmj" not found`},
		{"resolver nil", scene("maps/nil.tmj"), loaded, lp, `sceneformat: layer "ground" tilemap source "maps/nil.tmj" returned nil`},
		{"resolver invalid grid", scene("maps/invalid.tmj"), loaded, lp, `sceneformat: layer "ground" tilemap "maps/invalid.tmj" tileWidth (0) and tileHeight (16) must be positive`},
		{"loaded grid atlas failure", scene("maps/level.tmj"), loaded, lp, `sceneformat: layer "ground" tilemap: sceneformat: resolve atlas "gone": atlas "gone" not found`},
		{"loaded grid missing frame", scene("maps/frames.tmj"), loaded, lp, `sceneformat: layer "ground" tilemap tileset "tiles" has no frame "4"`},
		{"ref source", refScene, loaded, []string{"tilemaps", "cave", "source"}, `sceneformat: layer "ground" tilemap: sceneformat: resolve atlas "gone": atlas "gone" not found`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Build(tc.doc, tc.res)
			msg := tc.msg
			if msg == "" && err != nil {
				msg = err.Error()
			}
			wantFieldError(t, err, "", tc.path, msg)
		})
	}
}

func at(base []string, steps ...string) []string { return append(slices.Clone(base), steps...) }

func TestStreamerCellFieldErrors(t *testing.T) {
	missing := &sceneformat.SpriteRef{Atlas: "main", Frame: "missing"}
	// The cell at (0, 0) holds, in its world layer, an object, then a parent whose second child lacks its frame; the night data layer starts unloaded and holds an object whose frame is missing too.
	doc := &sceneformat.SceneDoc{
		Version:    4,
		Partition:  &sceneformat.Partition{CellSize: 100, LoadRadius: 1, UnloadRadius: 1},
		DataLayers: []sceneformat.DataLayerDoc{{Name: "night", State: sceneformat.DataLayerUnloaded}},
		Layers: []sceneformat.LayerDoc{
			{Name: "bg", Objects: []sceneformat.ObjectDoc{{ID: "far", X: 950, Y: 950}}},
			{Name: "world", Objects: []sceneformat.ObjectDoc{
				{ID: "ok", X: 10, Y: 10, Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "tile"}},
				{ID: "lamp", X: 30, Y: 30, DataLayers: []string{"night"}, Sprite: missing},
				{ID: "parent", X: 50, Y: 50, Children: []sceneformat.ObjectDoc{{ID: "c1"}, {ID: "broken", Sprite: missing}}},
			}},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	key := sceneformat.CellKey{Coord: sceneformat.CellCoord{X: 0, Y: 0}}
	var entryFile string
	for _, e := range res.Manifest.Cells {
		if e.Key() == key {
			entryFile = e.File
		}
	}
	if entryFile == "" {
		t.Fatalf("manifest has no cell %+v", key)
	}
	dir := t.TempDir()
	if _, err := sceneformat.WritePartition(res, filepath.Join(dir, "world")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		cfg  sceneformat.StreamerConfig
		file string
	}{
		{"result", sceneformat.StreamerConfig{Result: res}, entryFile},
		{"files", sceneformat.StreamerConfig{FS: os.DirFS(dir), ManifestPath: "world/" + sceneformat.DefaultPartitionManifestFile}, path.Join("world", entryFile)},
	}
	const msg = `sceneformat: layer "world" object "%s": atlas "main" has no frame "missing"`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// cellPath finds the object in the fragment as written, so the test checks the path against the file a tool would open.
			fragment := res.Cells[key]
			if tc.cfg.FS != nil {
				data, err := fs.ReadFile(tc.cfg.FS, tc.file)
				if err != nil {
					t.Fatal(err)
				}
				if fragment, err = sceneformat.Parse(data); err != nil {
					t.Fatal(err)
				}
			}
			var errs []error
			cfg := tc.cfg
			cfg.Resolver = sceneformat.AtlasMap{"main": makeStreamTestAtlas("tile")}
			cfg.OnError = func(_ sceneformat.CellKey, err error) { errs = append(errs, err) }
			st, err := sceneformat.NewStreamer(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			check := func(err error, object string, field ...string) {
				t.Helper()
				ce, ok := errors.AsType[*sceneformat.CellError](err)
				if !ok || ce.Key != key || ce.File != tc.file {
					t.Fatalf("error = %v, want a CellError for %+v in %s", err, key, tc.file)
				}
				oe, ok := errors.AsType[*sceneformat.ObjectError](err)
				if !ok || oe.Object != object {
					t.Fatalf("error = %v, want object %q's ObjectError", err, object)
				}
				fe, ok := oe.Err.(*sceneformat.FieldError)
				if !ok {
					t.Fatalf("ObjectError.Err = %T %v, want *FieldError", oe.Err, oe.Err)
				}
				n := len(fe.Path) - len(field)
				if n < 0 || !slices.Equal(fe.Path[n:], field) || objectAt(fragment, fe.Path[:n]) != object {
					t.Fatalf("FieldError.Path = %q, want object %q's %q in %s", fe.Path, object, field, tc.file)
				}
				if want := fmt.Sprintf(msg, object); err.Error() != want {
					t.Fatalf("error text = %q, want %q", err.Error(), want)
				}
			}

			st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50}})
			if len(errs) != 1 {
				t.Fatalf("OnError got %v, want one failure", errs)
			}
			check(errs[0], "broken", "sprite", "frame")
		})
	}
	t.Run("read failure", func(t *testing.T) {
		gone := t.TempDir()
		if _, err := sceneformat.WritePartition(res, gone); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(gone, filepath.FromSlash(entryFile))); err != nil {
			t.Fatal(err)
		}
		var errs []error
		st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
			FS:       os.DirFS(gone),
			Resolver: sceneformat.AtlasMap{"main": makeStreamTestAtlas("tile")},
			OnError:  func(_ sceneformat.CellKey, err error) { errs = append(errs, err) },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50}})
		if len(errs) != 1 {
			t.Fatalf("OnError got %v, want one failure", errs)
		}
		ce, ok := errors.AsType[*sceneformat.CellError](errs[0])
		if !ok || ce.Key != key || ce.File != entryFile || !errors.Is(errs[0], fs.ErrNotExist) {
			t.Fatalf("error = %v, want a CellError for %+v in %s wrapping fs.ErrNotExist", errs[0], key, entryFile)
		}
		// The OS words the missing file differently, so check the reader's prefix and that the CellError adds nothing to the message.
		if prefix := fmt.Sprintf("sceneformat: read cell %q: ", entryFile); !strings.HasPrefix(errs[0].Error(), prefix) || errs[0].Error() != ce.Err.Error() {
			t.Fatalf("error text = %q, want the reader's own message starting %q", errs[0].Error(), prefix)
		}
	})
	t.Run("set data layer", func(t *testing.T) {
		healthy := res.Cells[key].Clone()
		// Fix the parent's child so the cell commits, leaving the night lamp to fail when its data layer loads.
		for li := range healthy.Layers {
			for oi := range healthy.Layers[li].Objects {
				if o := &healthy.Layers[li].Objects[oi]; o.ID == "parent" {
					o.Children[1].Sprite = &sceneformat.SpriteRef{Atlas: "main", Frame: "tile"}
				}
			}
		}
		fixed := *res
		fixed.Cells = maps.Clone(res.Cells)
		fixed.Cells[key] = healthy
		var errs []error
		st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
			Result:   &fixed,
			Resolver: sceneformat.AtlasMap{"main": makeStreamTestAtlas("tile")},
			OnError:  func(_ sceneformat.CellKey, err error) { errs = append(errs, err) },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50}})
		if len(errs) != 0 {
			t.Fatalf("OnError got %v", errs)
		}
		err = st.SetDataLayer("night", sceneformat.DataLayerActive)
		ce, ok := errors.AsType[*sceneformat.CellError](err)
		if !ok || ce.Key != key || ce.File != entryFile {
			t.Fatalf("SetDataLayer = %v, want a CellError for %+v in %s", err, key, entryFile)
		}
		fe, ok := errors.AsType[*sceneformat.FieldError](err)
		if !ok || len(fe.Path) < 2 || !slices.Equal(fe.Path[len(fe.Path)-2:], []string{"sprite", "frame"}) || objectAt(healthy, fe.Path[:len(fe.Path)-2]) != "lamp" {
			t.Fatalf("SetDataLayer = %v, want a FieldError at the lamp's sprite.frame in the fragment", err)
		}
		if want := fmt.Sprintf(msg, "lamp"); err.Error() != want {
			t.Fatalf("error text = %q, want %q", err.Error(), want)
		}
	})
}

// objectAt returns the ID of the object at the document path p in doc, such as ["layers", "0", "objects", "1", "children", "0"], or "" when p leads to no object.
func objectAt(doc *sceneformat.SceneDoc, p []string) string {
	if len(p) < 4 || p[0] != "layers" || p[2] != "objects" {
		return ""
	}
	li, err1 := strconv.Atoi(p[1])
	oi, err2 := strconv.Atoi(p[3])
	if err1 != nil || err2 != nil || li >= len(doc.Layers) || oi >= len(doc.Layers[li].Objects) {
		return ""
	}
	o := &doc.Layers[li].Objects[oi]
	for rest := p[4:]; len(rest) > 0; rest = rest[2:] {
		if len(rest) < 2 || rest[0] != "children" {
			return ""
		}
		ci, err := strconv.Atoi(rest[1])
		if err != nil || ci >= len(o.Children) {
			return ""
		}
		o = &o.Children[ci]
	}
	return o.ID
}

func TestLDtkLevelFieldErrors(t *testing.T) {
	fsAssets := sceneformat.FSAssets{FS: fstest.MapFS{
		"maps/caves.ldtk": &fstest.MapFile{Data: []byte(caveLDtk)},
		"maps/bad.ldtk":   &fstest.MapFile{Data: []byte(`{"levels": [{"identifier": "Level_0", "pxWid": 32, "pxHei": 16}]}`)},
	}}
	layer := func(src, level string) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "bg"}, {Name: "ground", Tilemap: &sceneformat.TilemapDoc{Source: src, Level: level}}}}
	}
	ref := &sceneformat.SceneDoc{Version: 2, Tilemaps: map[string]*sceneformat.TilemapDoc{"cave": {Source: "maps/caves.ldtk", Level: "Level_9"}}, Layers: []sceneformat.LayerDoc{{Name: "ground", Tilemap: &sceneformat.TilemapDoc{Ref: "cave"}}}}
	lp := []string{"layers", "1", "tilemap"}
	missing := `sceneformat: layer "ground" tilemap source "maps/caves.ldtk": maps/caves.ldtk:7:2: levels: level "Level_9" not found; fix: pass the identifier of a level in the project, or an empty one for the first level`
	cases := []struct {
		name     string
		doc      *sceneformat.SceneDoc
		path     []string
		msg      string
		notFound bool
	}{
		{"missing level", layer("maps/caves.ldtk", "Level_9"), at(lp, "level"), missing, true},
		{"ref missing level", ref, []string{"tilemaps", "cave", "level"}, missing, true},
		{"level that does not build", layer("maps/bad.ldtk", "Level_0"), at(lp, "source"), "", false},
		{"missing source", layer("maps/gone.ldtk", "Level_9"), at(lp, "source"), `sceneformat: layer "ground" tilemap source "maps/gone.ldtk": read "maps/gone.ldtk": open maps/gone.ldtk: file does not exist`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Build(tc.doc, fsAssets)
			msg := tc.msg
			if msg == "" && err != nil {
				msg = err.Error()
			}
			wantFieldError(t, err, "", tc.path, msg)
			if got := errors.Is(err, tilemap.ErrLevelNotFound); got != tc.notFound {
				t.Fatalf("errors.Is(%v, tilemap.ErrLevelNotFound) = %v, want %v", err, got, tc.notFound)
			}
		})
	}
}
