package sceneformat_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// objectScene returns a scene of the given version with one object "o" whose fields are fields, one "key: value" per line.
func objectScene(version string, fields ...string) string {
	var b strings.Builder
	b.WriteString("version: " + version + "\nlayers:\n  - name: a\n    objects:\n      - id: o\n")
	for _, f := range fields {
		b.WriteString("        " + f + "\n")
	}
	return b.String()
}

func TestModelFieldsAreValidated(t *testing.T) {
	obj := []string{"layers", "0", "objects", "0"}
	cases := []struct {
		name, yaml string
		// field is the last step of the path the error names, and marker a text on the line it is reported at.
		field, marker, msg string
	}{
		{"v1_model", objectScene("1", "model: m.glb"), "model", "model: m.glb", "need version 2"},
		{"v1_model_node_alone", objectScene("1", "modelNode: Lid"), "modelNode", "modelNode: Lid", "need version 2"},
		{"v1_model_mesh_alone", objectScene("1", "modelMesh: LidMesh"), "modelMesh", "modelMesh: LidMesh", "need version 2"},
		{"v1_mesh_not_primitive", objectScene("1", "mesh: models/tree.glb"), "mesh", "mesh: models/tree.glb", "move the scene to version 2 and name the file in model"},
		{"mesh_not_primitive", objectScene("2", "mesh: cube"), "mesh", "mesh: cube", "name a glTF file in model instead"},
		{"mesh_and_model", objectScene("2", "mesh: box", "model: m.glb"), "mesh", "mesh: box", `names both mesh "box" and model "m.glb"`},
		{"csg_and_mesh", objectScene("4", "mesh: box", "csg: {shape: box, size: [1, 1, 1]}"), "csg", "csg: {", `names both csg and mesh "box"`},
		{"csg_and_model", objectScene("4", "model: m.glb", "csg: {shape: box, size: [1, 1, 1]}"), "csg", "csg: {", `names both csg and model "m.glb"`},
		{"csg_and_grid_map", objectScene("4", "gridMap: g.gridmap.yaml", "csg: {shape: box, size: [1, 1, 1]}"), "csg", "csg: {", `names both csg and gridMap "g.gridmap.yaml"`},
		{"csg_and_terrain", objectScene("4", "terrain: t.terrain.yaml", "csg: {shape: box, size: [1, 1, 1]}"), "csg", "csg: {", `names both csg and terrain "t.terrain.yaml"`},
		{"node_and_mesh", objectScene("2", "model: m.glb", "modelNode: Lid", "modelMesh: LidMesh"), "modelMesh", "modelMesh: LidMesh", "names both modelNode"},
		{"node_without_model", objectScene("2", "modelNode: Lid"), "modelNode", "modelNode: Lid", `modelNode "Lid" requires model`},
		{"mesh_without_model", objectScene("2", "modelMesh: LidMesh"), "modelMesh", "modelMesh: LidMesh", `modelMesh "LidMesh" requires model`},
		{"v3_model_lights", objectScene("3", "model: m.glb", "modelLights: true"), "modelLights", "modelLights: true", "model lights need version 4"},
		{"v3_model_light_intensity", objectScene("3", "model: m.glb", "modelLightIntensity: 2"), "modelLightIntensity", "modelLightIntensity: 2", "model lights need version 4"},
		{"lights_without_model", objectScene("4", "modelLights: true"), "modelLights", "modelLights: true", "modelLights requires model"},
		{"light_intensity_without_model", objectScene("4", "modelLightIntensity: 2"), "modelLightIntensity", "modelLightIntensity: 2", "modelLightIntensity requires model"},
		{"negative_model_light_intensity", objectScene("4", "model: m.glb", "modelLights: true", "modelLightIntensity: -2"), "modelLightIntensity", "modelLightIntensity: -2", "must be finite and non-negative"},
		{"infinite_model_light_intensity", objectScene("4", "model: m.glb", "modelLights: true", "modelLightIntensity: .inf"), "modelLightIntensity", "modelLightIntensity: .inf", "must be finite and non-negative"},
		{"model_escapes_root", objectScene("2", "model: ../x.glb"), "model", "model: ../x.glb", "must be a slash-separated path"},
		{"model_absolute", objectScene("2", "model: /x.glb"), "model", "model: /x.glb", "must be a slash-separated path"},
		{"model_not_gltf", objectScene("2", "model: x.ply"), "model", "model: x.ply", "must be a model file ending in .gltf, .glb, .obj or .stl"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.msg)
			}
			fe, ok := errors.AsType[*sceneformat.FieldError](err)
			if !ok || !slices.Equal(fe.Path, append(slices.Clip(obj), tc.field)) {
				t.Fatalf("Parse error %v, want a *FieldError at %q", err, append(slices.Clip(obj), tc.field))
			}
			le, ok := loaderr.As(err)
			if want := lineOf(tc.yaml, tc.marker); !ok || le.Line != want {
				t.Fatalf("Parse error %v reported at line %d, want %d", err, le.Line, want)
			}
		})
	}
}

// lineOf returns the 1-based line of src holding marker, or 0 when none does.
func lineOf(src, marker string) int {
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, marker) {
			return i + 1
		}
	}
	return 0
}

func TestOverrideTurnsOnModelLights(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"room.scene.yaml": objectScene("4", "model: models/lamp.glb"),
	})
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: a\n    objects:\n      - id: lamp\n        scene: room.scene.yaml\n        overrides:\n          o: {modelLights: true, modelLightIntensity: 0.5}\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	resolved, err := sceneformat.Resolve(doc, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	o := resolved.Layers[0].Objects[0].Children[0]
	if !o.ModelLights || o.ModelLightIntensity == nil || *o.ModelLightIntensity != 0.5 || o.Model != "models/lamp.glb" {
		t.Fatalf("resolved object modelLights %v intensity %v model %q, want the override on the instanced model", o.ModelLights, o.ModelLightIntensity, o.Model)
	}

	for _, field := range []string{"modelLights: true", "modelLightIntensity: 2"} {
		_, err := sceneformat.Parse([]byte("version: 3\ninherits: room.scene.yaml\noverrides:\n  o:\n    " + field + "\n"))
		key := strings.Split(field, ":")[0]
		if err == nil || !strings.Contains(err.Error(), key+" needs version 4") {
			t.Fatalf("Parse v3 override %q error = %v, want %q", field, err, key+" needs version 4")
		}
	}
	_, err = sceneformat.Parse([]byte("version: 4\ninherits: room.scene.yaml\noverrides:\n  o:\n    modelLightIntensity: -1\n"))
	if err == nil || !strings.Contains(err.Error(), "must be finite and non-negative") {
		t.Fatalf("Parse negative override intensity error = %v", err)
	}
}

func TestOverrideSwapsPrimitiveForModel(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"yard.scene.yaml": objectScene("2", "mesh: box"),
	})
	swap := "version: 2\ninherits: yard.scene.yaml\noverrides:\n  o:\n    mesh: \"\"\n    model: models/crate.glb\n"
	doc, err := sceneformat.Parse([]byte(swap))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	resolved, err := sceneformat.Resolve(doc, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if o := resolved.Layers[0].Objects[0]; o.Mesh != "" || o.Model != "models/crate.glb" {
		t.Fatalf("resolved object mesh %q model %q, want the model alone", o.Mesh, o.Model)
	}
	if out, err := sceneformat.Encode(doc); err != nil || !strings.HasSuffix(string(out), "\n"+swap) {
		t.Fatalf("Encode = %q, %v; want the override kept as written:\n%s", out, err, swap)
	}

	// Without clearing mesh the merged object names both, which Resolve refuses at the override.
	kept, err := sceneformat.Parse([]byte("version: 2\ninherits: yard.scene.yaml\noverrides:\n  o:\n    model: models/crate.glb\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Resolve(kept, scenes); err == nil || !strings.Contains(err.Error(), "names both mesh") {
		t.Fatalf("Resolve of an override that keeps the primitive = %v, want it refused", err)
	}
}

func TestCSGWithOtherGeometryIsRefused(t *testing.T) {
	// A combiner with a mesh of its own: Build would keep the CSG result and drop the box.
	combiner := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: both\n        mesh: box\n        csg: {op: union}\n        children:\n          - {id: a, csg: {shape: box, size: [1, 1, 1]}}\n"
	_, err := sceneformat.Parse([]byte(combiner))
	fe, ok := errors.AsType[*sceneformat.FieldError](err)
	if want := []string{"layers", "0", "objects", "0", "csg"}; !ok || !slices.Equal(fe.Path, want) || !strings.Contains(err.Error(), `names both csg and mesh "box"`) {
		t.Fatalf("Parse of a combiner with a mesh = %v, want a *FieldError at %q", err, want)
	}

	// An override that gives a CSG object of another file a model is refused on the merged object.
	scenes := newMemScenes(map[string]string{
		"yard.scene.yaml": objectScene("4", "csg: {shape: box, size: [1, 1, 1]}"),
	})
	doc, err := sceneformat.Parse([]byte("version: 4\ninherits: yard.scene.yaml\noverrides:\n  o:\n    model: models/crate.glb\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Resolve(doc, scenes); err == nil || !strings.Contains(err.Error(), `names both csg and model "models/crate.glb"`) {
		t.Fatalf("Resolve of an override that adds a model to a CSG object = %v, want it refused", err)
	}
}

func TestMeshOccluderFieldsAreValidatedAndRoundTrip(t *testing.T) {
	valid := `version: 4
layers:
  - name: world
    objects:
      - id: tower
        model: models/tower.glb
        occluder:
          mode: mesh
          node: TowerOccluder
          doubleSided: true
      - id: hall
        model: models/hall.glb
        occluder:
          mode: mesh
          model: models/hall_occluder.glb
      - id: cliff
        occluder:
          mode: mesh
          model: models/cliff.glb
          node: Proxy
`
	doc, err := sceneformat.Parse([]byte(valid))
	if err != nil {
		t.Fatalf("Parse valid mesh occluders: %v", err)
	}
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if want := sceneformat.SchemaCommentV4 + "\n" + valid; string(enc) != want {
		t.Fatalf("Encode mismatch:\n--- got ---\n%s\n--- want ---\n%s", enc, want)
	}
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	var models []string
	for _, d := range deps {
		if d.Kind == sceneformat.DependencyModel {
			models = append(models, d.Path)
		}
	}
	if want := []string{"models/cliff.glb", "models/hall.glb", "models/hall_occluder.glb", "models/tower.glb"}; !slices.Equal(models, want) {
		t.Fatalf("model dependencies = %v, want %v", models, want)
	}

	cases := []struct {
		name, yaml, msg string
	}{
		{"v3_mesh", objectScene("3", "model: models/a.glb", "occluder: {mode: mesh, node: Occ}"), `occluder mode "mesh" needs version 4`},
		{"mesh_without_source", objectScene("4", "model: models/a.glb", "occluder: {mode: mesh}"), `needs node or model`},
		{"node_without_model", objectScene("4", "mesh: box", "occluder: {mode: mesh, node: Occ}"), `requires model or occluder model`},
		{"own_model_without_node", objectScene("4", "model: models/a.glb", "occluder: {mode: mesh, model: models/a.glb}"), `is the model the object draws`},
		{"bad_model_ext", objectScene("4", "occluder: {mode: mesh, model: models/a.png}"), `must be a model file`},
		{"bad_model_path", objectScene("4", "occluder: {mode: mesh, model: ../a.glb}"), `slash-separated path`},
		{"mesh_with_size", objectScene("4", "model: models/a.glb", "occluder: {mode: mesh, node: Occ, size: [1, 1, 1]}"), `size requires mode "box"`},
		{"mesh_with_center", objectScene("4", "model: models/a.glb", "occluder: {mode: mesh, node: Occ, center: [0, 1, 0]}"), `center requires mode "box"`},
		{"model_with_node", objectScene("4", "model: models/a.glb", "occluder: {mode: model, node: Occ}"), `node requires mode "mesh"`},
		{"box_with_model", objectScene("4", "occluder: {mode: box, model: models/a.glb}"), `model requires mode "mesh"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.msg)
			}
		})
	}
}

func TestOccluderFieldsAreValidatedAndRoundTrip(t *testing.T) {
	valid := `version: 2
layers:
  - name: world
    objects:
      - id: wall_mesh
        mesh: box
        occluder:
          mode: model
          doubleSided: true
      - id: wall_box
        occluder:
          mode: box
          center: [0, 1.5, 0]
          size: [6, 3, 0.5]
      - id: unit_box
        occluder:
          mode: box
`
	doc, err := sceneformat.Parse([]byte(valid))
	if err != nil {
		t.Fatalf("Parse valid occluders: %v", err)
	}
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if want := sceneformat.SchemaCommentV2 + "\n" + valid; string(enc) != want {
		t.Fatalf("Encode mismatch:\n--- got ---\n%s\n--- want ---\n%s", enc, want)
	}
	lo, hi := doc.Layers[0].Objects[1].Occluder.LocalBounds()
	if lo != ([3]float32{-3, 0, -0.25}) || hi != ([3]float32{3, 3, 0.25}) {
		t.Fatalf("LocalBounds = (%v, %v), want ([-3 0 -0.25], [3 3 0.25])", lo, hi)
	}
	if sz := doc.Layers[0].Objects[2].Occluder.EffectiveSize(); sz != ([3]float32{1, 1, 1}) {
		t.Fatalf("default EffectiveSize = %v, want [1 1 1]", sz)
	}

	cases := []struct {
		name, yaml, msg string
	}{
		{"v1_occluder", objectScene("1", "mesh: box", "occluder: {mode: box}"), "needs version 2"},
		{"bad_mode", objectScene("2", "occluder: {mode: sphere}"), `must be "model", "box" or "mesh"`},
		{"model_without_geom", objectScene("2", "occluder: {mode: model}"), `requires mesh or model`},
		{"model_with_size", objectScene("2", "mesh: box", "occluder: {mode: model, size: [1, 1, 1]}"), `size requires mode "box"`},
		{"model_with_center", objectScene("2", "mesh: box", "occluder: {mode: model, center: [0, 1, 0]}"), `center requires mode "box"`},
		{"box_partial_zero_size", objectScene("2", "occluder: {mode: box, size: [4, 0, 1]}"), "all positive axes or all zero"},
		{"box_negative_size", objectScene("2", "occluder: {mode: box, size: [4, -1, 1]}"), "all positive axes or all zero"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.msg)
			}
		})
	}
}
