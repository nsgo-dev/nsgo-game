package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// litModelJSON is a glTF with a "rig" root holding a point light ("bulb", whose linear color exceeds 1) and a spot light ("spot", turned to point down), and a directional light ("sun") on a second root.
const litModelJSON = `{
  "asset": {"version": "2.0"},
  "extensionsUsed": ["KHR_lights_punctual"],
  "extensionsRequired": ["KHR_lights_punctual"],
  "extensions": {"KHR_lights_punctual": {"lights": [
    {"name": "bulb", "type": "point", "color": [2, 1, 0.5], "intensity": 4, "range": 6},
    {"name": "spot", "type": "spot", "color": [1, 1, 1], "intensity": 3, "spot": {"innerConeAngle": 0.2, "outerConeAngle": 0.5}},
    {"name": "sun", "type": "directional", "intensity": 0.5}
  ]}},
  "scene": 0,
  "scenes": [{"nodes": [0, 3]}],
  "nodes": [
    {"name": "rig", "children": [1, 2]},
    {"name": "bulb", "translation": [1, 2, 0], "extensions": {"KHR_lights_punctual": {"light": 0}}},
    {"name": "spot", "translation": [0, 3, 0], "rotation": [-0.70710677, 0, 0, 0.70710677], "extensions": {"KHR_lights_punctual": {"light": 1}}},
    {"name": "sun", "extensions": {"KHR_lights_punctual": {"light": 2}}}
  ]
}`

func litModel(t *testing.T) *gltf.Document {
	t.Helper()
	doc, err := gltf.Load([]byte(litModelJSON), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return doc
}

// litModelDoc is a version 4 scene with the lamp object o drawing models/lamp.glb at (5, 0, -2).
func litModelDoc(o sceneformat.ObjectDoc) *sceneformat.SceneDoc {
	o.ID, o.Model, o.X, o.PosZ = "lamp", "models/lamp.glb", 5, -2
	return &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{o}}}}
}

func buildLitModel(t *testing.T, doc *sceneformat.SceneDoc, model *gltf.Document) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/lamp.glb": model}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }

func nearLightVec(a, b math3d.Vec3) bool { return near(a.X, b.X) && near(a.Y, b.Y) && near(a.Z, b.Z) }

func TestModelLightsAreOptIn(t *testing.T) {
	built := buildLitModel(t, litModelDoc(sceneformat.ObjectDoc{}), litModel(t))
	if len(built.Lights) != 0 {
		t.Fatalf("Build without modelLights made %d lights, want none", len(built.Lights))
	}
}

func TestModelLightsFollowTheirNodes(t *testing.T) {
	built := buildLitModel(t, litModelDoc(sceneformat.ObjectDoc{ModelLights: true, ModelLightIntensity: sceneformat.Float32(0.5)}), litModel(t))
	if len(built.Lights) != 3 {
		t.Fatalf("Build made %d lights, want 3", len(built.Lights))
	}
	obj := built.Objects["lamp"]
	byName := map[string]*scenemodel.Light{}
	for _, l := range built.Lights {
		if l.Object != "lamp" || l.Node == nil || l.Node.Name != l.ModelNode {
			t.Fatalf("light %+v: want object lamp on the node named after its glTF node", l)
		}
		for p := l.Node; p != obj; p = p.Parent() {
			if p == nil {
				t.Fatalf("light %q node is not under the object's node", l.ModelNode)
			}
		}
		byName[l.ModelNode] = l
	}

	bulb := byName["bulb"]
	// The color's peak channel 2 moves into the intensity: 4 * 2 * 0.5.
	if bulb.Doc.Kind != sceneformat.LightPoint || bulb.Doc.Color != "#ffbc89" || !near(bulb.Doc.EffectiveIntensity(), 4) || bulb.Doc.Range != 6 || bulb.Doc.Shadows {
		t.Fatalf("bulb doc = %+v (intensity %v), want point #ffbc89 at 4 with range 6 and no shadows", bulb.Doc, bulb.Doc.EffectiveIntensity())
	}
	spot := byName["spot"]
	if spot.Doc.Kind != sceneformat.LightSpot || !near(spot.Doc.InnerCone, 0.2*180/math.Pi) || !near(spot.Doc.EffectiveOuterCone(), 0.5*180/math.Pi) || !near(spot.Doc.EffectiveIntensity(), 1.5) || spot.Doc.Color != "#ffffff" {
		t.Fatalf("spot doc = %+v, want a spot of 1.5 with cones in degrees", spot.Doc)
	}
	sun := byName["sun"]
	if sun.Doc.Kind != sceneformat.LightDirectional || !near(sun.Doc.EffectiveIntensity(), 0.25) || sun.Doc.Range != 0 {
		t.Fatalf("sun doc = %+v, want a directional light of 0.25", sun.Doc)
	}

	if got := bulb.Node.WorldTransform().Pos; !nearLightVec(got, math3d.Vec3{X: 6, Y: 2, Z: -2}) {
		t.Fatalf("bulb world position = %v, want the object's (5, 0, -2) plus (1, 2, 0)", got)
	}
	if got := spot.Node.WorldTransform().Rot.RotateVec3(math3d.Vec3Forward()); !nearLightVec(got, math3d.Vec3{Y: -1}) {
		t.Fatalf("spot direction = %v, want straight down", got)
	}
	local := obj.Local
	local.Pos = math3d.Vec3{X: -1, Y: 4}
	local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	obj.SetLocal(local)
	// Turning the object a quarter turn about +Y takes the bulb's (1, 2, 0) offset to (0, 2, -1).
	if got := bulb.Node.WorldTransform().Pos; !nearLightVec(got, math3d.Vec3{X: -1, Y: 6, Z: -1}) {
		t.Fatalf("bulb world position after moving the object = %v, want (-1, 6, -1)", got)
	}
}

func TestModelLightsWithModelNodeAndModelMesh(t *testing.T) {
	built := buildLitModel(t, litModelDoc(sceneformat.ObjectDoc{ModelLights: true, ModelNode: "rig"}), litModel(t))
	var names []string
	for _, l := range built.Lights {
		names = append(names, l.ModelNode)
	}
	if len(names) != 2 || names[0] != "bulb" || names[1] != "spot" {
		t.Fatalf("modelNode rig lights = %v, want [bulb spot] (its subtree only)", names)
	}

	model := litModel(t)
	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	model.Meshes = append(model.Meshes, gltfMeshFromRender3D("Shade", box))
	model.Nodes[1].Mesh = 0
	built = buildLitModel(t, litModelDoc(sceneformat.ObjectDoc{ModelLights: true, ModelMesh: "Shade"}), model)
	if len(built.Lights) != 0 {
		t.Fatalf("modelMesh made %d lights, want none", len(built.Lights))
	}
}

// TestModelLightsRenderLikeDeclaredLights renders a floor lit by the model's lights and by the same lights declared as light objects, on the software GPU.
func TestModelLightsRenderLikeDeclaredLights(t *testing.T) {
	scene := func(objects ...sceneformat.ObjectDoc) *sceneformat.SceneDoc {
		base := []sceneformat.ObjectDoc{
			{ID: "floor", ScaleX: sceneformat.Float32(12), ScaleZ: sceneformat.Float32(12), Mesh: sceneformat.MeshPlane},
			{ID: "cam", Y: 6, PosZ: 7, RotX: -0.7, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(60), Current: true}},
		}
		return &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: append(base, objects...)}}}
	}
	fromModel := scene(sceneformat.ObjectDoc{ID: "lamp", Model: "models/lamp.glb", ModelLights: true, ModelNode: "rig"})
	declared := scene(
		sceneformat.ObjectDoc{ID: "bulb", X: 1, Y: 2, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ffbc89", Intensity: sceneformat.Float32(8), Range: 6}},
		sceneformat.ObjectDoc{ID: "spot", Y: 3, RotX: -math.Pi / 2, Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, Intensity: sceneformat.Float32(3), InnerCone: 0.2 * 180 / math.Pi, OuterCone: sceneformat.Float32(0.5 * 180 / math.Pi)}},
	)
	assets := &mapModelResolver{models: map[string]*gltf.Document{"models/lamp.glb": litModel(t)}}
	got := renderImage(t, fromModel, assets, scenemodel.RenderImageOptions{})
	want := renderImage(t, declared, nil, scenemodel.RenderImageOptions{})
	if d, x, y := maxChannelDiff(got, want); d > 1 {
		t.Fatalf("model lights differ from declared lights by %d at (%d, %d)", d, x, y)
	}
	if c := got.RGBAAt(postW/2, postH/2); c.R == 0 && c.G == 0 && c.B == 0 {
		t.Fatalf("center pixel = %v, want the floor lit by the model's lights", c)
	}
}
