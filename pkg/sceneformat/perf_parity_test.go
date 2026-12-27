package sceneformat_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestValidate3DFastPathErrorParity(t *testing.T) {
	v := true
	cases := []struct {
		name string
		doc  *sceneformat.SceneDoc
		want string
	}{
		{
			name: "invalid group name",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", Model: "a.glb", Groups: []string{"1bad"}}},
				}},
			},
			want: "group",
		},
		{
			name: "invalid castShadow",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", Model: "a.glb", CastShadow: "invalid"}},
				}},
			},
			want: "castShadow",
		},
		{
			name: "castShadow needs v4",
			doc: &sceneformat.SceneDoc{
				Version: 3,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", Model: "a.glb", CastShadow: sceneformat.CastShadowOn}},
				}},
			},
			want: "version 4",
		},
		{
			name: "receiveShadow needs v4",
			doc: &sceneformat.SceneDoc{
				Version: 3,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", ReceiveShadow: &v}},
				}},
			},
			want: "receiveShadow",
		},
		{
			name: "model and mesh conflict",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", Model: "a.glb", Mesh: "box"}},
				}},
			},
			want: "both mesh",
		},
		{
			name: "bad model ext",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", Model: "a.png"}},
				}},
			},
			want: ".gltf, .glb",
		},
		{
			name: "bad material path",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "o1", Mesh: "box", Material: "../bad.yaml"}},
				}},
			},
			want: "material",
		},
		{
			name: "dangling skin joint ref caught via seen bitmask",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{{
						ID:   "o1",
						Mesh: "box",
						Skin: &sceneformat.SkinDoc{Joints: []string{"missing_joint"}},
					}},
				}},
			},
			want: "missing_joint",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestEncodeCOWDoesNotMutateInputAndRoundTrips(t *testing.T) {
	doc := buildBench3DSceneDoc(12)
	doc.Layers[0].Objects[0].Groups = []string{"zebra", "alpha", "zebra"}
	origGroups := slices.Clone(doc.Layers[0].Objects[0].Groups)

	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !slices.Equal(doc.Layers[0].Objects[0].Groups, origGroups) {
		t.Fatalf("Encode mutated caller Groups: got %v, want %v", doc.Layers[0].Objects[0].Groups, origGroups)
	}
	parsed, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !slices.Equal(parsed.Layers[0].Objects[0].Groups, []string{"alpha", "zebra"}) {
		t.Fatalf("parsed Groups = %v, want [alpha zebra]", parsed.Layers[0].Objects[0].Groups)
	}
	if v, ok := parsed.Layers[0].Objects[0].Properties["score"].(float64); !ok || v != 10.0 {
		t.Fatalf("parsed whole-number float property = %T(%v), want float64(10)", parsed.Layers[0].Objects[0].Properties["score"], parsed.Layers[0].Objects[0].Properties["score"])
	}
}

func TestPathSuffixHelpersCaseInsensitive(t *testing.T) {
	for _, p := range []string{"a/b.glb", "a/b.GLB", "a/b.GlTf", "a/b.OBJ", "a/b.stl"} {
		if !sceneformat.IsModelPath(p) {
			t.Errorf("IsModelPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"a/b.png", "glb", ".g"} {
		if sceneformat.IsModelPath(p) {
			t.Errorf("IsModelPath(%q) = true, want false", p)
		}
	}
	if !sceneformat.IsGridMapPath("maps/a.GridMap.YAML") || !sceneformat.IsGridMapPath("a.gridmap.YML") || sceneformat.IsGridMapPath("a.yaml") {
		t.Errorf("IsGridMapPath mismatch")
	}
	if !sceneformat.IsTerrainPath("maps/a.TERRAIN.YAML") || !sceneformat.IsTerrainPath("a.terrain.YML") || sceneformat.IsTerrainPath("a.yaml") {
		t.Errorf("IsTerrainPath mismatch")
	}
}
