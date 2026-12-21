package scenemodel_test

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBAnimationEvents checks ExportGLB and EncodeGLB write GLBAnimation.Events, sorted by time, to extras.nsgo_events where anim3d.ClipFromGLTF reads them back, that a clip without channels reports its events as "animation_events", and that a non-finite or negative time or an empty name is an error (#3874).
func TestExportGLBAnimationEvents(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	clip := func(events []anim3d.ClipEvent) scenemodel.GLBAnimation {
		return scenemodel.GLBAnimation{
			Name:  "walk",
			Times: []float32{0, 1},
			Channels: []scenemodel.GLBChannel{{
				NodeName:     "arm",
				Path:         scenemodel.GLBPathTranslation,
				Translations: []math3d.Vec3{{}, {X: 1}},
			}},
			Events: events,
		}
	}
	events := []anim3d.ClipEvent{
		{Time: 0.75, Duration: 0.125, Name: "footstep_r", Payload: "stone"},
		{Time: 0.25, Name: "footstep_l", Data: map[string]any{"volume": 0.5}},
	}
	want := []anim3d.ClipEvent{events[1], events[0]}

	encoded, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{clip(events)}})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"ExportGLB": exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{clip(events)}}),
		"EncodeGLB": encoded,
	} {
		doc, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c, err := anim3d.ClipFromGLTF(doc, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(c.Events, want) {
			t.Fatalf("%s events = %+v, want %+v", name, c.Events, want)
		}
	}
	if events[0].Name != "footstep_r" {
		t.Fatal("export sorted the caller's events")
	}

	var report scenemodel.ExportReport
	exportBytes(t, built, scenemodel.ExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{{Name: "marks", Events: events}}})
	if len(report.Skipped) != 1 || report.Skipped[0].Kind != "animation_events" || report.Skipped[0].Target != "marks" {
		t.Fatalf("Skipped = %+v, want one animation_events entry for marks", report.Skipped)
	}

	for _, c := range []struct {
		ev   anim3d.ClipEvent
		want string
	}{
		{anim3d.ClipEvent{Time: float32(math.NaN()), Name: "x"}, "event 0"},
		{anim3d.ClipEvent{Time: -1, Name: "x"}, "non-negative"},
		{anim3d.ClipEvent{Time: 1}, "no name"},
		{anim3d.ClipEvent{Time: 1, Duration: -0.5, Name: "x"}, "duration -0.5 must be non-negative"},
		{anim3d.ClipEvent{Time: 1, Duration: float32(math.Inf(1)), Name: "x"}, "event duration"},
	} {
		opts := scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{clip([]anim3d.ClipEvent{c.ev})}}
		if err := scenemodel.ExportGLB(built, &strings.Builder{}, opts); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("ExportGLB with event %+v: err = %v, want one containing %q", c.ev, err, c.want)
		}
		if _, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: opts.Animations}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("EncodeGLB with event %+v: err = %v, want one containing %q", c.ev, err, c.want)
		}
	}
}
