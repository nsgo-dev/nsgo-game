package sceneformat_test

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/sceneformat"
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
