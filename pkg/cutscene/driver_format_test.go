package cutscene_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/loaderr"
)

const driverTrackDoc = `version: 2
kind: timeline
length: 4s
tracks:
  - id: wheel_spin
    kind: driver
    target: wheel
    property: rotZ
    expr: "-cart.x / 0.5 + hub"
    vars:
      hub: front-hub.rotY
    clips:
      - start: 0s
        duration: 4s
        easeIn: 200ms
        easeOut: 200ms
        easing: easeInOut
        hold: true
`

func TestDriverTrackParses(t *testing.T) {
	c, err := cutscene.Parse([]byte(driverTrackDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tr := c.Tracks[0]
	if tr.Kind != cutscene.TrackDriver || tr.Target != "wheel" || tr.Property != "rotZ" || tr.Expr != "-cart.x / 0.5 + hub" || tr.Vars["hub"] != "front-hub.rotY" {
		t.Fatalf("driver track = %+v", tr)
	}
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackDriver) {
		t.Fatal("IsBuiltinTrackKind(driver) = false, want true")
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := cutscene.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v\n%s", err, out)
	}
	out2, err := cutscene.Encode(again)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("round trip changed the document:\n%s\n---\n%s", out, out2)
	}
}

func TestDriverTrackComponentProperty(t *testing.T) {
	doc := strings.Replace(driverTrackDoc, "property: rotZ", "property: light.intensity", 1)
	if _, err := cutscene.Parse([]byte(doc)); err != nil {
		t.Fatalf("Parse with component.field property: %v", err)
	}
}

func TestDriverTrackValidation(t *testing.T) {
	cases := []struct {
		name, old, new, field, msg string
	}{
		{"missing target", "    target: wheel\n", "", "tracks[0].target", "requires target"},
		{"blank target", "    target: wheel\n", "    target: \" \"\n", "tracks[0].target", "requires target"},
		{"missing property", "    property: rotZ\n", "", "tracks[0].property", "requires property"},
		{"unknown property", "    property: rotZ\n", "    property: spin\n", "tracks[0].property", `unknown property "spin"`},
		{"half component property", "    property: rotZ\n", "    property: light.\n", "tracks[0].property", `unknown property "light."`},
		{"missing expr", "    expr: \"-cart.x / 0.5 + hub\"\n", "", "tracks[0].expr", "requires expr"},
		{"bad expr", "    expr: \"-cart.x / 0.5 + hub\"\n", "    expr: \"cart.x +\"\n", "tracks[0].expr", "column"},
		{"alias not an identifier", "      hub: front-hub.rotY\n", "      front-hub: front-hub.rotY\n", "tracks[0].vars.front-hub", "is not an identifier"},
		{"reserved alias", "      hub: front-hub.rotY\n", "      self: front-hub.rotY\n", "tracks[0].vars.self", "is reserved"},
		{"blank alias value", "      hub: front-hub.rotY\n", "      hub: \"\"\n", "tracks[0].vars.hub", "is not an <objectID>.<channel> reference"},
		{"alias without channel", "      hub: front-hub.rotY\n", "      hub: front-hub\n", "tracks[0].vars.hub", "is not an <objectID>.<channel> reference"},
		{"alias with unknown channel", "      hub: front-hub.rotY\n", "      hub: front-hub.spin\n", "tracks[0].vars.hub", "is not an <objectID>.<channel> reference"},
		{"markers", "    clips:\n", "    markers:\n      - at: 1s\n        name: ping\n    clips:\n", "tracks[0].markers", "markers are only valid on signal tracks"},
		{"clip animation", "        hold: true\n", "        hold: true\n        animation: a.animation.yaml\n", "tracks[0].clips[0]", "uses fields belonging to another track kind"},
		{"clip cutscene", "        hold: true\n", "        hold: true\n        cutscene: b.cutscene.yaml\n", "tracks[0].clips[0]", "uses fields belonging to another track kind"},
		{"clip target", "        hold: true\n", "        hold: true\n        target: cart\n", "tracks[0].clips[0]", "uses fields belonging to another track kind"},
		{"clip velocity", "        hold: true\n", "        hold: true\n        velocity: [0, 1, 0]\n", "tracks[0].clips[0]", "uses fields belonging to another track kind"},
		{"clip location", "        hold: true\n", "        hold: true\n        location: xz\n", "tracks[0].clips[0]", "uses fields belonging to another track kind"},
		{"clip influence", "        hold: true\n", "        hold: true\n        influence: 0.5\n", "tracks[0].clips[0]", "uses fields belonging to another track kind"},
		{"ease too long", "        easeOut: 200ms\n", "        easeOut: 4s\n", "tracks[0].clips[0].easeOut", "exceeds duration"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(driverTrackDoc, tc.old) {
				t.Fatalf("fixture has no %q", tc.old)
			}
			doc := strings.Replace(driverTrackDoc, tc.old, tc.new, 1)
			_, err := cutscene.Parse([]byte(doc))
			if err == nil {
				t.Fatalf("Parse accepted:\n%s", doc)
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field {
				t.Fatalf("error field = %+v, want %q (err: %v)", le, tc.field, err)
			}
			if !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.msg)
			}
		})
	}
}

func TestDriverFieldsRefusedOnOtherKinds(t *testing.T) {
	for _, tc := range []struct{ name, extra, field string }{
		{"property", "    property: x\n", "tracks[0].property"},
		{"expr", "    expr: \"1 + 1\"\n", "tracks[0].expr"},
		{"vars", "    vars:\n      a: b.x\n", "tracks[0].vars"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: activation\n    target: w\n" + tc.extra + "    clips:\n      - start: 0s\n        duration: 1s\n"
			_, err := cutscene.Parse([]byte(doc))
			if err == nil {
				t.Fatalf("Parse accepted:\n%s", doc)
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field || !strings.Contains(err.Error(), "only valid on driver tracks") {
				t.Fatalf("err = %v (field %+v), want %q refused as driver-only", err, le, tc.field)
			}
		})
	}
}

func TestDriverTrackPlayerRefusesUntilEvaluated(t *testing.T) {
	c, err := cutscene.Parse([]byte(driverTrackDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{})
	if err == nil {
		t.Fatal("NewTimelinePlayer accepted a driver track it cannot evaluate")
	}
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("err = %v, want errors.ErrUnsupported", err)
	}
	var fe *cutscene.TimelineFieldError
	if !errors.As(err, &fe) || fe.Field != "tracks[0].kind" {
		t.Fatalf("err = %v, want a TimelineFieldError at tracks[0].kind", err)
	}
	if strings.Contains(err.Error(), "not registered") {
		t.Fatalf("err = %v, driver must not be treated as a custom kind", err)
	}
}
