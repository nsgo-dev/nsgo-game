package cutscene_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const signalEventsCutsceneYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: cube
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 0, 0], toPos: [0, 1, 0]}
  - kind: signal
    markers:
      - {at: 0.25s, name: footstep_l}
      - {at: 1.5s, name: hit, args: {power: 2.5, crit: true, bone: hand_r}}
  - kind: control
    clips:
      - {start: 0.5s, duration: 1s, cutscene: cutscenes/steps.cutscene.yaml}
`

const signalEventsNestedYAML = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: signal
    markers:
      - {at: 0s, name: footstep_r}
      - {at: 1s, name: hit}
      - {at: 2s, name: after_clip}
`

// TestSampleGLTFAnimationSignalEvents samples a cutscene whose signal track and nested cutscene fire markers, and requires GLBAnimation.Events to hold every marker that fires at its time from the start, args as data and none of the nested clip's markers past its end, no skip entry for the signal track, and anim3d.ClipFromGLTF to read the same events back from the exported GLB (#3874).
func TestSampleGLTFAnimationSignalEvents(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(spinSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	player, err := cutscene.NewTimelinePlayer(parseCutscene(t, signalEventsCutsceneYAML), cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadCutscene: func(string) (cutscene.Cutscene, error) {
			return parseCutscene(t, signalEventsNestedYAML), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	anim, err := cutscene.SampleGLTFAnimation(player, built, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []anim3d.ClipEvent{
		{Time: 0.25, Name: "footstep_l"},
		{Time: 0.5, Name: "footstep_r"},
		{Time: 1.5, Name: "hit", Data: map[string]any{"power": 2.5, "crit": true, "bone": "hand_r"}},
		{Time: 1.5, Name: "hit"},
	}
	got := append([]anim3d.ClipEvent(nil), anim.Events...)
	anim3d.SortClipEvents(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Events = %+v, want %+v", got, want)
	}
	for _, s := range anim.Skipped {
		t.Errorf("unexpected skip %+v", s)
	}

	var buf bytes.Buffer
	if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := gltf.Load(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Animations) != 1 {
		t.Fatalf("%d animations, want 1", len(loaded.Animations))
	}
	clip, err := anim3d.ClipFromGLTF(loaded, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(clip.Events, want) {
		t.Fatalf("ClipFromGLTF events = %+v, want %+v", clip.Events, want)
	}

	bare := anim
	bare.Events = nil
	var bareBuf, noEventsBuf bytes.Buffer
	if err := scenemodel.ExportGLB(built, &bareBuf, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{bare}}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bareBuf.Bytes(), []byte("extras\":{\"nsgo_events")) || bytes.Equal(bareBuf.Bytes(), buf.Bytes()) {
		t.Fatal("a clip without events writes nsgo_events, or events change nothing")
	}
	bare.Events = []anim3d.ClipEvent{}
	if err := scenemodel.ExportGLB(built, &noEventsBuf, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{bare}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bareBuf.Bytes(), noEventsBuf.Bytes()) {
		t.Fatal("an empty Events slice changes the exported bytes")
	}
}
