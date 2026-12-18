package sceneformat_test

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

// noMaterials resolves no material file, as a project without it on disk would.
type noMaterials struct{ sceneformat.AtlasMap }

func (noMaterials) Material(p string) (*resource.Material, error) {
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

func TestObjectErrors(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:actors.png", "hero")
	resolver := sceneformat.AtlasMap{"actors": atlas}
	missingFrame := func(layer, id string) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: layer, Objects: []sceneformat.ObjectDoc{
			{ID: "ok", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
			{ID: id, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "gone"}},
		}}}}
	}
	cases := []struct {
		name   string
		run    func(t *testing.T) error
		layer  string
		object string
		inner  string   // the message of ObjectError.Err
		is     error    // a cause errors.Is must still find, if any
		path   []string // the path of the *FieldError errors.As must still find, if any
	}{
		{
			name: "build missing atlas frame",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(missingFrame(`lay"er`, `b"ad`), resolver)
				return err
			},
			layer:  `lay"er`,
			object: `b"ad`,
			inner:  `atlas "actors" has no frame "gone"`,
		},
		{
			name: "instantiate missing atlas frame",
			run: func(t *testing.T) error {
				built, err := sceneformat.Build(&sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "actors"}}}, resolver)
				if err != nil {
					t.Fatal(err)
				}
				_, err = built.Instantiate(missingFrame("main", "bad"), resolver, sceneformat.InstanceOptions{Layer: "actors", Prefix: "enemy"})
				return err
			},
			layer:  "actors",
			object: "enemy/bad",
			inner:  `atlas "actors" has no frame "gone"`,
		},
		{
			name: "instance pool missing atlas frame",
			run: func(t *testing.T) error {
				built, err := sceneformat.Build(&sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "actors"}}}, resolver)
				if err != nil {
					t.Fatal(err)
				}
				_, err = built.NewInstancePool(missingFrame("main", "bad"), resolver, sceneformat.InstanceOptions{Layer: "actors"})
				return err
			},
			layer:  "actors",
			object: "bad",
			inner:  `atlas "actors" has no frame "gone"`,
		},
		{
			name: "build missing material file",
			run: func(t *testing.T) error {
				doc := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "p", Material: "materials/gone.material.yaml"}}}}}
				_, err := sceneformat.Build(doc, noMaterials{})
				return err
			},
			layer:  "a",
			object: "p",
			is:     fs.ErrNotExist,
		},
		{
			name: "validate sheared sprite",
			run: func(t *testing.T) error {
				return sceneformat.Validate(&sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
					{ID: "parent", ScaleX: sceneformat.Float32(2), Children: []sceneformat.ObjectDoc{
						{ID: "child", Rotation: 0.5, Sprite: &sceneformat.SpriteRef{Atlas: "a", Frame: "f"}},
					}},
				}}}})
			},
			layer:  "main",
			object: "child",
			path:   []string{"layers", "0", "objects", "0", "children", "0"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(t)
			var oe *sceneformat.ObjectError
			if !errors.As(err, &oe) {
				t.Fatalf("error = %v, want ObjectError", err)
			}
			if oe.Layer != tc.layer || oe.Object != tc.object {
				t.Fatalf("ObjectError = {Layer: %q, Object: %q}, want {%q, %q}", oe.Layer, oe.Object, tc.layer, tc.object)
			}
			if tc.inner != "" && oe.Err.Error() != tc.inner {
				t.Fatalf("ObjectError.Err = %q, want %q", oe.Err, tc.inner)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Fatalf("error = %v, want errors.Is %v", err, tc.is)
			}
			if tc.path != nil {
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) || !slices.Equal(fe.Path, tc.path) {
					t.Fatalf("error = %v, want FieldError at %q", err, tc.path)
				}
			}
			if want := fmt.Errorf("sceneformat: layer %q object %q: %w", tc.layer, tc.object, oe.Err).Error(); err.Error() != want {
				t.Fatalf("error text = %q, want the fmt.Errorf form %q", err.Error(), want)
			}
		})
	}
}

func TestSpriteFieldErrors(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:actors.png", "hero")
	resolver := sceneformat.AtlasMap{"actors": atlas}
	// sceneDoc puts the failing sprite in the second layer, as the first child of the second object, after an object a data layer leaves unloaded, so the path must count objects as the scene lists them.
	sceneDoc := func(sp *sceneformat.SpriteRef) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version:    4,
			DataLayers: []sceneformat.DataLayerDoc{{Name: "night", State: sceneformat.DataLayerUnloaded}},
			Layers: []sceneformat.LayerDoc{
				{Name: "bg"},
				{Name: "main", Objects: []sceneformat.ObjectDoc{
					{ID: "lamp", DataLayers: []string{"night"}, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
					{ID: "parent", Children: []sceneformat.ObjectDoc{{ID: "bad", Sprite: sp}}},
				}},
			},
		}
	}
	instanceDoc := func(sp *sceneformat.SpriteRef) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{
			{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "ok", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}}}},
			{Name: "b", Objects: []sceneformat.ObjectDoc{{ID: "parent", Children: []sceneformat.ObjectDoc{{ID: "bad", Sprite: sp}}}}},
		}}
	}
	host := func(t *testing.T) *sceneformat.BuiltScene {
		built, err := sceneformat.Build(&sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "actors"}}}, resolver)
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	missingFrame := &sceneformat.SpriteRef{Atlas: "actors", Frame: "gone"}
	missingAtlas := &sceneformat.SpriteRef{Atlas: "props", Frame: "hero"}
	const (
		frameInner = `atlas "actors" has no frame "gone"`
		atlasInner = `sceneformat: resolve atlas "props": atlas "props" not found`
	)
	cases := []struct {
		name   string
		run    func(t *testing.T) error
		layer  string
		object string
		inner  string
		path   []string
		is     error
	}{
		{
			name: "build missing frame",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(sceneDoc(missingFrame), resolver)
				return err
			},
			layer: "main", object: "bad", inner: frameInner, is: sceneformat.ErrMissingFrame,
			path: []string{"layers", "1", "objects", "1", "children", "0", "sprite", "frame"},
		},
		{
			name: "build atlas load failure",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(sceneDoc(missingAtlas), resolver)
				return err
			},
			layer: "main", object: "bad", inner: atlasInner,
			path: []string{"layers", "1", "objects", "1", "children", "0", "sprite", "atlas"},
		},
		{
			name: "instantiate missing frame",
			run: func(t *testing.T) error {
				_, err := host(t).Instantiate(instanceDoc(missingFrame), resolver, sceneformat.InstanceOptions{Layer: "actors", Prefix: "enemy"})
				return err
			},
			layer: "actors", object: "enemy/bad", inner: frameInner, is: sceneformat.ErrMissingFrame,
			path: []string{"layers", "1", "objects", "0", "children", "0", "sprite", "frame"},
		},
		{
			name: "instantiate atlas load failure",
			run: func(t *testing.T) error {
				_, err := host(t).Instantiate(instanceDoc(missingAtlas), resolver, sceneformat.InstanceOptions{Layer: "actors", Prefix: "enemy"})
				return err
			},
			layer: "actors", object: "enemy/bad", inner: atlasInner,
			path: []string{"layers", "1", "objects", "0", "children", "0", "sprite", "atlas"},
		},
		{
			name: "instance pool missing frame",
			run: func(t *testing.T) error {
				_, err := host(t).NewInstancePool(instanceDoc(missingFrame), resolver, sceneformat.InstanceOptions{Layer: "actors"})
				return err
			},
			layer: "actors", object: "bad", inner: frameInner, is: sceneformat.ErrMissingFrame,
			path: []string{"layers", "1", "objects", "0", "children", "0", "sprite", "frame"},
		},
		{
			name: "instance pool atlas load failure",
			run: func(t *testing.T) error {
				_, err := host(t).NewInstancePool(instanceDoc(missingAtlas), resolver, sceneformat.InstanceOptions{Layer: "actors"})
				return err
			},
			layer: "actors", object: "bad", inner: atlasInner,
			path: []string{"layers", "1", "objects", "0", "children", "0", "sprite", "atlas"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(t)
			oe, ok := errors.AsType[*sceneformat.ObjectError](err)
			if !ok {
				t.Fatalf("error = %v, want ObjectError", err)
			}
			if oe.Layer != tc.layer || oe.Object != tc.object {
				t.Fatalf("ObjectError = {Layer: %q, Object: %q}, want {%q, %q}", oe.Layer, oe.Object, tc.layer, tc.object)
			}
			fe, ok := oe.Err.(*sceneformat.FieldError)
			if !ok {
				t.Fatalf("ObjectError.Err = %T %v, want *FieldError", oe.Err, oe.Err)
			}
			if !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, tc.path)
			}
			if fe.Error() != tc.inner {
				t.Fatalf("FieldError message = %q, want %q", fe.Error(), tc.inner)
			}
			if want := "sceneformat: layer " + fmt.Sprintf("%q object %q: ", tc.layer, tc.object) + tc.inner; err.Error() != want {
				t.Fatalf("error text = %q, want %q", err.Error(), want)
			}
			if got := errors.Is(err, sceneformat.ErrMissingFrame); got != (tc.is == sceneformat.ErrMissingFrame) {
				t.Fatalf("errors.Is(err, ErrMissingFrame) = %v", got)
			}
		})
	}
}

// failingAtlases fails every atlas load with cause.
type failingAtlases struct{ cause error }

func (f failingAtlases) Atlas(string) (*sprite.Atlas, error) { return nil, f.cause }

func TestSpriteAtlasLoadKeepsCause(t *testing.T) {
	cause := &fs.PathError{Op: "open", Path: "atlases/actors.json", Err: fs.ErrNotExist}
	doc := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "first", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
		{ID: "second", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
	}}}}
	_, err := sceneformat.Build(doc, failingAtlases{cause})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want errors.Is fs.ErrNotExist", err)
	}
	if errors.Is(err, sceneformat.ErrMissingFrame) {
		t.Fatalf("error = %v, an atlas load failure is not ErrMissingFrame", err)
	}
	fe, ok := errors.AsType[*sceneformat.FieldError](err)
	if !ok || !slices.Equal(fe.Path, []string{"layers", "0", "objects", "0", "sprite", "atlas"}) {
		t.Fatalf("error = %v, want FieldError at the first object's sprite.atlas", err)
	}
	if want := `sceneformat: layer "main" object "first": sceneformat: resolve atlas "actors": open atlases/actors.json: file does not exist`; err.Error() != want {
		t.Fatalf("error text = %q, want %q", err.Error(), want)
	}
}

// effectAtlases resolves atlases from a map and every other project file from files.
type effectAtlases struct {
	sceneformat.AtlasMap
	files map[string]string
}

func (r effectAtlases) ReadFile(p string) ([]byte, error) {
	if s, ok := r.files[p]; ok {
		return []byte(s), nil
	}
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

func TestParticleAtlasFieldErrors(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:fx.png", "smoke")
	const effectYAML = `version: 1
emitters:
  - config:
      space: world
      rate: 10
      frameNames: [spark]
`
	files := map[string]string{"fx/burst.effect.yaml": effectYAML}
	fileResolver := customParticlesResolver{AtlasMap: sceneformat.AtlasMap{"fx": atlas}, cfg: particles.Config{Rate: 10, FrameNames: []string{"spark"}}}
	effectResolver := effectAtlases{AtlasMap: sceneformat.AtlasMap{"fx": atlas}, files: files}
	// sceneDoc puts the failing emitter in the second layer, as the first child of the second object.
	sceneDoc := func(p *sceneformat.ParticlesRef) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{
			{Name: "bg"},
			{Name: "main", Objects: []sceneformat.ObjectDoc{
				{ID: "ok"},
				{ID: "parent", Children: []sceneformat.ObjectDoc{{ID: "bad", Particles: p}}},
			}},
		}}
	}
	host := func(t *testing.T) *sceneformat.BuiltScene {
		built, err := sceneformat.Build(&sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "actors"}}}, fileResolver)
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	path := []string{"layers", "1", "objects", "1", "children", "0", "particles", "atlas"}
	cases := []struct {
		name   string
		run    func(t *testing.T) error
		object string
		inner  string
	}{
		{
			name: "build emitter atlas load failure",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(sceneDoc(&sceneformat.ParticlesRef{File: "fx/smoke.particles.yaml", Atlas: "gone"}), fileResolver)
				return err
			},
			object: "bad", inner: `particles atlas: sceneformat: resolve atlas "gone": atlas "gone" not found`,
		},
		{
			name: "build emitter atlas missing frame",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(sceneDoc(&sceneformat.ParticlesRef{File: "fx/smoke.particles.yaml", Atlas: "fx"}), fileResolver)
				return err
			},
			object: "bad", inner: `particles atlas "fx" has no frame "spark"`,
		},
		{
			name: "build effect atlas load failure",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(sceneDoc(&sceneformat.ParticlesRef{Effect: "fx/burst.effect.yaml", Atlas: "gone"}), effectResolver)
				return err
			},
			object: "bad", inner: `particles atlas: sceneformat: resolve atlas "gone": atlas "gone" not found`,
		},
		{
			name: "build effect atlas missing frame",
			run: func(t *testing.T) error {
				_, err := sceneformat.Build(sceneDoc(&sceneformat.ParticlesRef{Effect: "fx/burst.effect.yaml", Atlas: "fx"}), effectResolver)
				return err
			},
			object: "bad", inner: `particles: effect emitter 0: atlas has no frame "spark"`,
		},
		{
			name: "instantiate emitter atlas load failure",
			run: func(t *testing.T) error {
				_, err := host(t).Instantiate(sceneDoc(&sceneformat.ParticlesRef{File: "fx/smoke.particles.yaml", Atlas: "gone"}), fileResolver, sceneformat.InstanceOptions{Layer: "actors", Prefix: "enemy"})
				return err
			},
			object: "enemy/bad", inner: `particles atlas: sceneformat: resolve atlas "gone": atlas "gone" not found`,
		},
		{
			name: "instantiate emitter atlas missing frame",
			run: func(t *testing.T) error {
				_, err := host(t).Instantiate(sceneDoc(&sceneformat.ParticlesRef{File: "fx/smoke.particles.yaml", Atlas: "fx"}), fileResolver, sceneformat.InstanceOptions{Layer: "actors", Prefix: "enemy"})
				return err
			},
			object: "enemy/bad", inner: `particles atlas "fx" has no frame "spark"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(t)
			oe, ok := errors.AsType[*sceneformat.ObjectError](err)
			if !ok {
				t.Fatalf("error = %v, want ObjectError", err)
			}
			if oe.Object != tc.object {
				t.Fatalf("ObjectError.Object = %q, want %q", oe.Object, tc.object)
			}
			fe, ok := oe.Err.(*sceneformat.FieldError)
			if !ok {
				t.Fatalf("ObjectError.Err = %T %v, want *FieldError", oe.Err, oe.Err)
			}
			if !slices.Equal(fe.Path, path) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, path)
			}
			if fe.Error() != tc.inner {
				t.Fatalf("FieldError message = %q, want %q", fe.Error(), tc.inner)
			}
			if want := fmt.Sprintf("sceneformat: layer %q object %q: ", oe.Layer, tc.object) + tc.inner; err.Error() != want {
				t.Fatalf("error text = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestTilemapTilesetFieldErrors(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:tiles.png", "1", "2")
	resolver := sceneformat.AtlasMap{"tiles": atlas}
	grid := func(tileset string, data ...int) *sceneformat.TilemapDoc {
		return &sceneformat.TilemapDoc{TileWidth: 16, TileHeight: 16, Width: 2, Height: 2, Tileset: tileset, Data: data}
	}
	inline := func(tm *sceneformat.TilemapDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "bg"}, {Name: "ground", Tilemap: tm}}}
	}
	ref := func(tm *sceneformat.TilemapDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 1, Tilemaps: map[string]*sceneformat.TilemapDoc{"cave": tm}, Layers: []sceneformat.LayerDoc{{Name: "ground", Tilemap: &sceneformat.TilemapDoc{Ref: "cave"}}}}
	}
	cases := []struct {
		name string
		doc  *sceneformat.SceneDoc
		path []string
		msg  string
	}{
		{
			name: "inline atlas load failure",
			doc:  inline(grid("gone", 1, 2, 0, 1)),
			path: []string{"layers", "1", "tilemap", "tileset"},
			msg:  `sceneformat: layer "ground" tilemap: sceneformat: resolve atlas "gone": atlas "gone" not found`,
		},
		{
			name: "ref atlas load failure",
			doc:  ref(grid("gone", 1, 2, 0, 1)),
			path: []string{"tilemaps", "cave", "tileset"},
			msg:  `sceneformat: layer "ground" tilemap: sceneformat: resolve atlas "gone": atlas "gone" not found`,
		},
		{
			name: "inline missing frame",
			doc:  inline(grid("tiles", 1, 2, 0, 3)),
			path: []string{"layers", "1", "tilemap", "data", "3"},
			msg:  `sceneformat: layer "ground" tilemap tileset "tiles" has no frame "3"`,
		},
		{
			name: "ref missing frame",
			doc:  ref(grid("tiles", 1, 3, 0, 1)),
			path: []string{"tilemaps", "cave", "data", "1"},
			msg:  `sceneformat: layer "ground" tilemap tileset "tiles" has no frame "3"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Build(tc.doc, resolver)
			fe, ok := errors.AsType[*sceneformat.FieldError](err)
			if !ok {
				t.Fatalf("error = %v, want FieldError", err)
			}
			if !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, tc.path)
			}
			if err.Error() != tc.msg {
				t.Fatalf("error text = %q, want %q", err.Error(), tc.msg)
			}
		})
	}
}

func TestDataLayerObjectFieldErrors(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:actors.png", "hero")
	resolver := sceneformat.AtlasMap{"actors": atlas}
	missingFrame := &sceneformat.SpriteRef{Atlas: "actors", Frame: "gone"}
	// The scene lists, in its second layer: an object of the night layer whose second child fails, after a child of the day layer that stays unloaded; then a parent whose child of the night layer fails.
	doc := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: 4,
			DataLayers: []sceneformat.DataLayerDoc{
				{Name: "night", State: sceneformat.DataLayerUnloaded},
				{Name: "day", State: sceneformat.DataLayerUnloaded},
			},
			Layers: []sceneformat.LayerDoc{
				{Name: "bg"},
				{Name: "main", Objects: []sceneformat.ObjectDoc{
					{ID: "group", DataLayers: []string{"night"}, Children: []sceneformat.ObjectDoc{
						{ID: "sun", DataLayers: []string{"day"}},
						{ID: "bad", Sprite: missingFrame},
					}},
					{ID: "parent", Children: []sceneformat.ObjectDoc{
						{ID: "ok"},
						{ID: "lamp", DataLayers: []string{"day"}, Sprite: missingFrame},
					}},
				}},
			},
		}
	}
	const inner = `atlas "actors" has no frame "gone"`
	cases := []struct {
		name   string
		apply  func(*sceneformat.BuiltScene) error
		object string
		path   []string
	}{
		{
			name:   "set data layer on unloaded top-level object",
			apply:  func(b *sceneformat.BuiltScene) error { return b.SetDataLayer("night", sceneformat.DataLayerActive) },
			object: "bad",
			path:   []string{"layers", "1", "objects", "0", "children", "1", "sprite", "frame"},
		},
		{
			name:   "set data layer on unloaded child",
			apply:  func(b *sceneformat.BuiltScene) error { return b.SetDataLayer("day", sceneformat.DataLayerLoaded) },
			object: "lamp",
			path:   []string{"layers", "1", "objects", "1", "children", "1", "sprite", "frame"},
		},
		{
			name: "apply data layer states",
			apply: func(b *sceneformat.BuiltScene) error {
				return b.ApplyDataLayerStates(map[string]sceneformat.DataLayerState{"night": sceneformat.DataLayerActive})
			},
			object: "bad",
			path:   []string{"layers", "1", "objects", "0", "children", "1", "sprite", "frame"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			built, err := sceneformat.Build(doc(), resolver)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			err = tc.apply(built)
			oe, ok := errors.AsType[*sceneformat.ObjectError](err)
			if !ok {
				t.Fatalf("error = %v, want ObjectError", err)
			}
			if oe.Layer != "main" || oe.Object != tc.object {
				t.Fatalf("ObjectError = {Layer: %q, Object: %q}, want {main, %q}", oe.Layer, oe.Object, tc.object)
			}
			fe, ok := oe.Err.(*sceneformat.FieldError)
			if !ok {
				t.Fatalf("ObjectError.Err = %T %v, want *FieldError", oe.Err, oe.Err)
			}
			if !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, tc.path)
			}
			if !errors.Is(err, sceneformat.ErrMissingFrame) {
				t.Fatalf("error = %v, want errors.Is ErrMissingFrame", err)
			}
			if want := fmt.Sprintf("sceneformat: layer %q object %q: %s", "main", tc.object, inner); err.Error() != want {
				t.Fatalf("error text = %q, want %q", err.Error(), want)
			}
		})
	}
}
