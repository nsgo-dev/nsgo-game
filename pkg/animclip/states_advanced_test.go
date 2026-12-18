package animclip_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"strings"
	"testing"
)

func TestAdvancedStateFieldsRoundTrip(t *testing.T) {
	d, err := animclip.ParseStateMachine([]byte("version: 1\nentry: walk\nparameters: [{name: face.x, type: float}, {name: face.y, type: float}]\nstates:\n  - {name: idle, clip: idle.animation.yaml}\n  - {name: walk, blend2d: {x: face.x, y: face.y, mode: discrete, samples: [{x: 0, y: 1, clip: walk_down}]}}\ntransitions:\n  - {from: walk, to: idle, onEnd: true, switch: sync, xfade: 0.1, priority: 1}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.States[1].Blend2D == nil || d.Transitions[0].Switch != "sync" {
		t.Fatal("advanced fields missing")
	}
}

func TestAdvancedStateFieldsValidation(t *testing.T) {
	base := "version: 1\nentry: idle\nparameters: [{name: axis, type: float}]\nstates:\n  - {name: idle, clip: idle}\n  - {name: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}\ntransitions:\n  - {from: idle, to: walk, switch: atEnd}\n"
	if _, err := animclip.ParseStateMachine([]byte(base)); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"mixed state source":      "  - {name: walk, clip: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}",
		"unknown blend parameter": "  - {name: walk, blend2d: {x: missing, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}",
		"invalid blend mode":      "  - {name: walk, blend2d: {x: axis, y: axis, mode: nearest, samples: [{x: 0, y: 0, clip: walk}]}}",
		"invalid switch":          "  - {from: idle, to: walk, switch: later, when: axis > 0}",
	}
	for name, replacement := range cases {
		t.Run(name, func(t *testing.T) {
			var data []byte
			if name == "invalid switch" {
				data = []byte(strings.Replace(base, "  - {from: idle, to: walk, switch: atEnd}", replacement, 1))
			} else {
				data = []byte(strings.Replace(base, "  - {name: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}", replacement, 1))
			}
			if _, err := animclip.ParseStateMachine(data); err == nil {
				t.Fatal("accepted invalid advanced state field")
			}
		})
	}
}

func TestNewStateMachineRefusesMetadataOnlyStates(t *testing.T) {
	d, err := animclip.ParseStateMachine([]byte("version: 1\nentry: idle\nparameters: [{name: axis, type: float}]\nstates:\n  - {name: idle, clip: idle}\n  - {name: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = animclip.NewStateMachine(d, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `state "walk" is a blend2d or nested state`) {
		t.Fatalf("NewStateMachine error = %v, want one naming the blend2d state", err)
	}
}
