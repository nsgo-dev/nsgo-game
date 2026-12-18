package scenemodel_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// morphTriangleModel returns a one-triangle model whose mesh has two morph targets named in extras.targetNames: "thin" moves the first vertex 1 along +X and "angle" moves the second 1 along +Y. The mesh's default weights are [0.5, 0].
func morphTriangleModel() *gltf.Document {
	v3 := func(x, y, z float32) math3d.Vec3 { return math3d.Vec3{X: x, Y: y, Z: z} }
	prim := gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Material:  -1,
		Positions: []math3d.Vec3{v3(0, 0, 0), v3(1, 0, 0), v3(0, 1, 0)},
		Normals:   []math3d.Vec3{v3(0, 0, 1), v3(0, 0, 1), v3(0, 0, 1)},
		Indices:   []uint32{0, 1, 2},
		Targets: []gltf.MorphTarget{
			{Positions: []math3d.Vec3{v3(1, 0, 0), {}, {}}},
			{Positions: []math3d.Vec3{{}, v3(0, 1, 0), {}}},
		},
	}
	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "Face", Mesh: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{
			Name:       "Face",
			Primitives: []gltf.Primitive{prim},
			Weights:    []float32{0.5, 0},
			Extras:     []byte(`{"targetNames":["thin","angle"]}`),
		}},
	}
}

func TestMorphWeightsChangeBuiltGeometry(t *testing.T) {
	models := &mapModelResolver{models: map[string]*gltf.Document{"models/face.glb": morphTriangleModel()}}
	build := func(t *testing.T, objects ...sceneformat.ObjectDoc) *scenemodel.Built {
		t.Helper()
		doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: objects}}}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built
	}
	positions := func(t *testing.T, built *scenemodel.Built, object string) []math3d.Vec3 {
		t.Helper()
		for _, d := range built.Drawables {
			if d.Object == object {
				return d.Parts[0].Mesh.Positions
			}
		}
		t.Fatalf("no drawable for object %q", object)
		return nil
	}

	cases := []struct {
		name    string
		weights map[string]float32
		// first and second are where the morphed triangle's first two vertices end up.
		first, second math3d.Vec3
	}{
		{"defaults", nil, math3d.Vec3{X: 0.5}, math3d.Vec3{X: 1}},
		{"by name", map[string]float32{"angle": 1}, math3d.Vec3{X: 0.5}, math3d.Vec3{X: 1, Y: 1}},
		{"by name replacing a default", map[string]float32{"thin": 0, "angle": 0.25}, math3d.Vec3{}, math3d.Vec3{X: 1, Y: 0.25}},
		{"by index", map[string]float32{"0": 1, "1": 0.5}, math3d.Vec3{X: 1}, math3d.Vec3{X: 1, Y: 0.5}},
		{"name wins over index", map[string]float32{"0": 1, "thin": 0.25}, math3d.Vec3{X: 0.25}, math3d.Vec3{X: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			built := build(t, sceneformat.ObjectDoc{ID: "face", Model: "models/face.glb", MorphWeights: tc.weights})
			got := positions(t, built, "face")
			if got[0] != tc.first || got[1] != tc.second {
				t.Fatalf("morphed vertices = %v, %v; want %v, %v", got[0], got[1], tc.first, tc.second)
			}
		})
	}

	// Morphed objects get distinct MeshIDs so runtime Drawable.SetMorphWeights on one instance never mutates another.
	built := build(t,
		sceneformat.ObjectDoc{ID: "plain", Model: "models/face.glb"},
		sceneformat.ObjectDoc{ID: "same", Model: "models/face.glb", MorphWeights: map[string]float32{"thin": 0.5}},
		sceneformat.ObjectDoc{ID: "smiling", Model: "models/face.glb", MorphWeights: map[string]float32{"angle": 1}},
	)
	ids := map[string]uint32{}
	for _, d := range built.Drawables {
		ids[d.Object] = d.Parts[0].MeshID
	}
	if ids["plain"] == ids["same"] || ids["plain"] == ids["smiling"] || ids["same"] == ids["smiling"] {
		t.Fatalf("MeshIDs = %v, want distinct per-instance MeshIDs for morphed drawables", ids)
	}
}

func TestMorphWeightsUnknownTargetIsAFieldError(t *testing.T) {
	models := &mapModelResolver{models: map[string]*gltf.Document{"models/face.glb": morphTriangleModel()}}
	for _, key := range []string{"blink", "2"} {
		t.Run(key, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
				{ID: "face", Model: "models/face.glb", MorphWeights: map[string]float32{"thin": 1, key: 1}},
			}}}}
			_, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build error = %v, want a *sceneformat.FieldError", err)
			}
			if want := []string{"layers", "0", "objects", "0", "morphWeights", key}; !slices.Equal(fe.Path, want) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, want)
			}
			if !strings.Contains(err.Error(), `no mesh with morph target "`+key+`"`) {
				t.Fatalf("Build error = %v, want it to name target %q", err, key)
			}
		})
	}
}
