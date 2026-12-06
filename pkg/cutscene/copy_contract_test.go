package cutscene

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/loaderr"
)

const copyContractYAML = `version: 2
kind: timeline
length: 4s
tracks:
  - id: lamp_rides_cart
    kind: copy
    target: lamp
    clips:
      - id: ride
        start: 1s
        duration: 3s
        target: cart
        location: xz
        rotation: "y"
        scale: zyx
        mix: add
        offset: [0, 1.5, 0]
        influence: 0.5
        easeIn: 500ms
        easeOut: 500ms
`

func TestCopyTrackContractParses(t *testing.T) {
	c, err := Parse([]byte(copyContractYAML))
	if err != nil {
		t.Fatal(err)
	}
	tr := c.Tracks[0]
	if tr.Kind != TrackCopy || tr.Target != "lamp" {
		t.Fatalf("track = %+v, want a copy track on lamp", tr)
	}
	cl := tr.Clips[0]
	if cl.Target != "cart" || cl.Location != "xz" || cl.Rotation != "y" || cl.Scale != "zyx" || cl.Mix != "add" {
		t.Fatalf("clip channels = %+v", cl)
	}
	if cl.Influence == nil || *cl.Influence != 0.5 || cl.Offset == nil || cl.Offset[1] != 1.5 {
		t.Fatalf("clip influence/offset = %v/%v", cl.Influence, cl.Offset)
	}
}

func TestCopyTrackContractRoundTrip(t *testing.T) {
	c, err := Parse([]byte(copyContractYAML))
	if err != nil {
		t.Fatal(err)
	}
	first, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(first)
	if err != nil {
		t.Fatalf("re-parse encoded cutscene: %v\n%s", err, first)
	}
	second, err := Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("encode is not stable:\n%s\n---\n%s", first, second)
	}
	for _, want := range []string{"kind: copy", "location: xz", "rotation: \"y\"", "scale: zyx", "mix: add", "influence: 0.5"} {
		if !strings.Contains(string(first), want) {
			t.Fatalf("encoded cutscene lacks %q:\n%s", want, first)
		}
	}
}

func TestCopyTrackIsBuiltin(t *testing.T) {
	if !IsBuiltinTrackKind(TrackCopy) {
		t.Fatal("copy is not a built-in track kind")
	}
	found := false
	for _, k := range TrackKinds() {
		found = found || k == TrackCopy
	}
	if !found {
		t.Fatal("TrackKinds does not list copy")
	}
}

func TestCopyTrackPlayerRefusesUntilEvaluated(t *testing.T) {
	c, err := Parse([]byte(copyContractYAML))
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewTimelinePlayer(c, TimelineTarget{})
	var fe *TimelineFieldError
	if !errors.As(err, &fe) || fe.Field != "tracks[0].kind" || !strings.Contains(err.Error(), "does not evaluate copy tracks") {
		t.Fatalf("NewTimelinePlayer error = %v, want a tracks[0].kind refusal of the copy track", err)
	}
}

func TestCopyTrackContractRejects(t *testing.T) {
	cases := []struct {
		name, old, new, field, want string
	}{
		{"missing track target", "    target: lamp\n", "", "tracks[0].target", "requires target"},
		{"missing clip target", "        target: cart\n", "", "tracks[0].clips[0].target", "requires target"},
		{"self source", "        target: cart\n", "        target: lamp\n", "tracks[0].clips[0].target", "the object the track constrains"},
		{"no channel", "        location: xz\n        rotation: \"y\"\n        scale: zyx\n", "", "tracks[0].clips[0]", "at least one of location"},
		{"repeated axis", "location: xz", "location: xxz", "tracks[0].clips[0].location", "distinct letters"},
		{"bad axis letter", "rotation: \"y\"", "rotation: qq", "tracks[0].clips[0].rotation", "distinct letters"},
		{"too many axes", "scale: zyx", "scale: xyzx", "tracks[0].clips[0].scale", "distinct letters"},
		{"unknown mix", "mix: add", "mix: multiply", "tracks[0].clips[0].mix", "unknown mix"},
		{"zero influence", "influence: 0.5", "influence: 0", "tracks[0].clips[0].influence", "must be in (0, 1]"},
		{"negative influence", "influence: 0.5", "influence: -1", "tracks[0].clips[0].influence", "must be in (0, 1]"},
		{"influence above one", "influence: 0.5", "influence: 5", "tracks[0].clips[0].influence", "must be in (0, 1]"},
		{"nan influence", "influence: 0.5", "influence: .nan", "tracks[0].clips[0].influence", "must be finite"},
		{"offset without location", "        location: xz\n", "", "tracks[0].clips[0].offset", "only valid with location"},
		{"hold", "        mix: add\n", "        mix: add\n        hold: true\n", "tracks[0].clips[0].hold", "hold is not valid"},
		{"foreign action", "        mix: add\n", "        mix: add\n        action: move3d\n", "tracks[0].clips[0]", "another track kind"},
		{"foreign line", "        mix: add\n", "        mix: add\n        line: hi\n", "tracks[0].clips[0]", "another track kind"},
		{"foreign fromPos", "        mix: add\n", "        mix: add\n        fromPos: [0, 0, 0]\n", "tracks[0].clips[0]", "another track kind"},
		{"foreign animation", "        mix: add\n", "        mix: add\n        animation: anims/a.anim.yaml\n", "tracks[0].clips[0]", "another track kind"},
		{"foreign axis", "        mix: add\n", "        mix: add\n        axis: yaw\n", "tracks[0].clips[0]", "another track kind"},
		{"foreign distance", "        mix: add\n", "        mix: add\n        distance: 1\n", "tracks[0].clips[0]", "another track kind"},
		{"foreign velocity", "        mix: add\n", "        mix: add\n        velocity: [0, 1, 0]\n", "tracks[0].clips[0]", "another track kind"},
		{"ease longer than clip", "easeOut: 500ms", "easeOut: 3s", "tracks[0].clips[0].easeOut", "exceeds duration"},
		{"2D cutscene", "tracks:\n", "tracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: hold, toX: 0, toY: 0}\n", "tracks[1].kind", "3D only"},
		{"unknown field", "        mix: add\n", "        mix: add\n        bogus: 1\n", "", "bogus"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(copyContractYAML, tc.old) {
				t.Fatalf("fixture lacks %q", tc.old)
			}
			_, err := Parse([]byte(strings.Replace(copyContractYAML, tc.old, tc.new, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if tc.field == "" {
				return
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("error field = %+v, want %q", le, tc.field)
			}
		})
	}
}

func TestCopyClipFieldsRefusedOnOtherKinds(t *testing.T) {
	cases := []struct{ name, track string }{
		{"actor", "  - kind: actor\n    target: cart\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0, 0], %s}\n"},
		{"camera", "  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: shot, pos: [0, 1, 5], lookAt: [0, 0, 0], %s}\n"},
		{"animation", "  - kind: animation\n    target: cart\n    clips:\n      - {start: 0s, duration: 1s, animation: anims/a.anim.yaml, %s}\n"},
		{"ik", "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    clips:\n      - {start: 0s, duration: 1s, target: cart, pole: [0, 0, 1], %s}\n"},
		{"splineik", "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: curve, %s}\n"},
		{"aim", "  - kind: aim\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, %s}\n"},
		{"ragdoll", "  - kind: ragdoll\n    target: cart\n    clips:\n      - {start: 0s, duration: 1s, %s}\n"},
		{"activation", "  - kind: activation\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, %s}\n"},
		{"control", "  - kind: control\n    clips:\n      - {start: 0s, duration: 1s, cutscene: cutscenes/b.cutscene.yaml, %s}\n"},
	}
	for _, tc := range cases {
		for _, field := range []string{"location: xz", "rotation: xyz", "scale: x", "mix: replace", "influence: 0.5"} {
			t.Run(tc.name+"/"+field, func(t *testing.T) {
				raw := "version: 2\nkind: timeline\nlength: 1s\ntracks:\n" + strings.Replace(tc.track, "%s", field, 1)
				_, err := Parse([]byte(raw))
				if err == nil || !strings.Contains(err.Error(), "another track kind") {
					t.Fatalf("error = %v, want a refusal of %q on a %s clip", err, field, tc.name)
				}
			})
		}
	}
}
