package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// modelLightsLampJSON is a glTF whose single node "bulb" carries a spot light of intensity 5.
const modelLightsLampJSON = `{
  "asset": {"version": "2.0"},
  "extensionsUsed": ["KHR_lights_punctual"],
  "extensions": {"KHR_lights_punctual": {"lights": [{"name": "bulb", "type": "spot", "intensity": 5, "spot": {"outerConeAngle": 0.5}}]}},
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [{"name": "bulb", "extensions": {"KHR_lights_punctual": {"light": 0}}}]
}`

type modelLightsResolver struct{ doc *gltf.Document }

func (r modelLightsResolver) Model(string) (*gltf.Document, error) { return r.doc, nil }

// The live light sync copies an object's light field into its own built light only, never into the lights imported from its model.
func TestSyncBuilt3DLeavesModelLightsAlone(t *testing.T) {
	model, err := gltf.Load([]byte(modelLightsLampJSON), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	intensity := float32(2)
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
		ID: "lamp", Model: "models/lamp.gltf", ModelLights: true,
		Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ffffff", Intensity: &intensity, Range: 4},
	}}}}}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), modelLightsResolver{model})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Lights) != 2 {
		t.Fatalf("built lights = %d, want the lamp's own light and its model's bulb", len(built.Lights))
	}
	ed := &Editor{Doc: doc}
	*doc.Layers[0].Objects[0].Light.Intensity = 7
	ed.syncBuilt3D(built)
	for _, l := range built.Lights {
		switch l.ModelNode {
		case "":
			if got := l.Doc.EffectiveIntensity(); got != 7 {
				t.Errorf("own light intensity = %v, want the edited 7", got)
			}
		case "bulb":
			if l.Doc.Kind != sceneformat.LightSpot || l.Doc.EffectiveIntensity() != 5 {
				t.Errorf("model light = %+v, want the glTF spot light of intensity 5", l.Doc)
			}
		default:
			t.Errorf("unexpected light on model node %q", l.ModelNode)
		}
	}
}
