package cutscene

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const ragdollDoc = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - start: 0s
        duration: 1s
        velocity: [0, 0, -1.5]
        easeIn: 100ms
        hold: true
`

func TestRagdollTrackFormat(t *testing.T) {
	c, err := Parse([]byte(ragdollDoc))
	if err != nil {
		t.Fatalf("Parse ragdoll: %v", err)
	}
	cl := c.Tracks[0].Clips[0]
	if cl.Velocity == nil || *cl.Velocity != [3]float32{0, 0, -1.5} {
		t.Fatalf("velocity = %v, want [0 0 -1.5]", cl.Velocity)
	}
	out, err := Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Contains(out, []byte("velocity: [0, 0, -1.5]")) {
		t.Fatalf("Encode wrote velocity outside flow form:\n%s", out)
	}
	again, err := Parse(out)
	if err != nil {
		t.Fatalf("Parse encoded: %v", err)
	}
	out2, err := Encode(again)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("round trip changed the file:\n%s\n---\n%s", out, out2)
	}
}

func TestParseRefusesBadRagdollTracks(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	const rag = "  - kind: ragdoll\n    target: hips\n    clips:\n      - "
	for _, tc := range []struct {
		name, tracks, want string
	}{
		{"missing target", "  - kind: ragdoll\n    clips:\n      - {start: 0s, duration: 1s}\n", "ragdoll): requires target"},
		{"blank target", "  - kind: ragdoll\n    target: \" \"\n    clips:\n      - {start: 0s, duration: 1s}\n", "ragdoll): requires target"},
		{"non-finite velocity", rag + "{start: 0s, duration: 1s, velocity: [0, .nan, 0]}\n", "velocity[1] must be finite"},
		{"ease longer than clip", rag + "{start: 0s, duration: 1s, easeIn: 600ms, easeOut: 600ms}\n", "easeIn"},
		{"actor action", rag + "{start: 0s, duration: 1s, action: move3d}\n", "fields belonging to another track kind"},
		{"3D actor field", rag + "{start: 0s, duration: 1s, toPos: [0, 0, 0]}\n", "fields belonging to another track kind"},
		{"crossfade", rag + "{start: 0s, duration: 1s, crossfade: 100ms}\n", "fields belonging to another track kind"},
		{"2D camera field", rag + "{start: 0s, duration: 1s, zoom: 2}\n", "fields belonging to another track kind"},
		{"ik field", rag + "{start: 0s, duration: 1s, pole: [0, 1, 0]}\n", "fields belonging to another track kind"},
		{"clip target", rag + "{start: 0s, duration: 1s, target: head}\n", "fields belonging to another track kind"},
		{"after 2D action", "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 4}\n" + rag + "{start: 0s, duration: 1s}\n", "ragdoll tracks are 3D only"},
		{"before 2D action", rag + "{start: 0s, duration: 1s}\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 4}\n", "mixes 2D action"},
		{"velocity on animation", "  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, animation: a.yaml, velocity: [0, 0, 1]}\n", "fields belonging to another track kind"},
		{"velocity on camera", "  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: hold, target: hero, velocity: [0, 0, 1]}\n", "(camera): uses fields belonging to another track kind"},
		{"velocity on ik", "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0], pole: [0, 1, 0], velocity: [0, 0, 1]}\n", "fields belonging to another track kind"},
		{"velocity on aim", "  - kind: aim\n    target: head\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0], velocity: [0, 0, 1]}\n", "fields belonging to another track kind"},
		{"velocity on splineik", "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: spine, velocity: [0, 0, 1]}\n", "fields belonging to another track kind"},
		{"splineik distance on ragdoll", rag + "{start: 0s, duration: 1s, distance: 1}\n", "(ragdoll): uses fields belonging to another track kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(head + tc.tracks))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestNewTimelinePlayerRefusesInvalidRagdollScenes(t *testing.T) {
	c, err := Parse([]byte(ragdollDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	t.Run("missing ragdoll3d component", func(t *testing.T) {
		_, err := NewTimelinePlayer(c, TimelineTarget{
			Scene3D: &Scene3DTarget{
				Doc: &sceneformat.SceneDoc{
					Version: 4,
					Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "hips", Mesh: "sphere"}}}},
				},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "no ragdoll3d component") {
			t.Fatalf("NewTimelinePlayer error = %v, want missing ragdoll3d component error", err)
		}
	})
	t.Run("2D scene", func(t *testing.T) {
		_, err := NewTimelinePlayer(c, TimelineTarget{Doc: &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "hips"}}}}}})
		if err == nil || !strings.Contains(err.Error(), "ragdoll tracks") {
			t.Fatalf("NewTimelinePlayer error = %v, want a ragdoll dimension error", err)
		}
	})
}
