package cutscene_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// litLampSceneYAML has a lamp that declares its own point light and also imports its model's glTF light.
const litLampSceneYAML = `version: 4
name: LitLamp
layers:
  - name: main
    objects:
      - id: lamp
        "y": 2
        model: models/lamp.gltf
        modelLights: true
        light: {kind: point, color: "#ffffff", intensity: 0, range: 4}
`

// litLampModelJSON is a glTF whose single node "bulb" carries a point light of intensity 5.
const litLampModelJSON = `{
  "asset": {"version": "2.0"},
  "extensionsUsed": ["KHR_lights_punctual"],
  "extensions": {"KHR_lights_punctual": {"lights": [{"name": "bulb", "type": "point", "intensity": 5, "range": 3}]}},
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [{"name": "bulb", "extensions": {"KHR_lights_punctual": {"light": 0}}}]
}`

// A light track drives the object's own light and leaves the lights imported from its model alone.
func TestTimeline3DLightTrackSkipsModelLights(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(litLampSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	model, err := gltf.Load([]byte(litLampModelJSON), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), oneModelResolver{path: "models/lamp.gltf", doc: model})
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}
	var own, bulb *scenemodel.Light
	for _, l := range built.Lights {
		switch {
		case l.Object == "lamp" && l.ModelNode == "":
			own = l
		case l.Object == "lamp" && l.ModelNode == "bulb":
			bulb = l
		}
	}
	if own == nil || bulb == nil || len(built.Lights) != 2 {
		t.Fatalf("built lights = %d (own %v, bulb %v), want the lamp's own light and its model's bulb", len(built.Lights), own != nil, bulb != nil)
	}
	anim := newLinearAnim(2, resource.Track{Property: "light.intensity", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 6}}})
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, lampCutsceneYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(1500 * time.Millisecond)
	if got := own.Doc.EffectiveIntensity(); !near32(got, 6, 1e-4) {
		t.Errorf("own light intensity = %v, want 6", got)
	}
	if got := bulb.Doc.EffectiveIntensity(); !near32(got, 5, 1e-4) {
		t.Errorf("model light intensity = %v, want 5 (the track must not write the object's light into it)", got)
	}
	if bulb.Doc.Kind != sceneformat.LightPoint || bulb.Doc.Range != 3 {
		t.Errorf("model light = %+v, want its glTF point light of range 3", bulb.Doc)
	}
}
