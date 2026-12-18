package cutscene_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nsource: intro.mp4\nloop: true\n")
		_, err := cutscene.Parse(data)
		loaderrtest.Expect(t, err, "", 3)
	})

	t.Run("unknown fit", func(t *testing.T) {
		data := []byte("version: 1\nsource: intro.mp4\nfit: zoom\n")
		_, err := cutscene.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "fit")
	})

	t.Run("unknown track kind", func(t *testing.T) {
		data := []byte("version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: lights\n")
		_, err := cutscene.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "tracks[0].kind")
	})

	t.Run("unknown animation blend", func(t *testing.T) {
		data := []byte("version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - start: 0s\n        duration: 1s\n        animation: anim.yaml\n        blend: multiply\n")
		_, err := cutscene.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "tracks[0].clips[0].blend")
	})
}

// blend belongs to animation clips only: every other track kind refuses it on the clip's blend field.
func TestParseRefusesBlendOutsideAnimationClips(t *testing.T) {
	ensureTestLightsRegistered(t)
	for _, track := range []string{
		"kind: camera",
		"kind: actor\n    target: hero",
		"kind: dialogue",
		"kind: sound",
		"kind: music",
		"kind: activation\n    target: hero",
		"kind: control",
		"kind: ik\n    upper: a\n    lower: b\n    end: c",
		"kind: aim\n    target: hero",
		"kind: splineik\n    chain: [a, b]",
		"kind: ragdoll\n    target: hero",
		"kind: copy\n    target: hero",
		"kind: driver\n    target: hero\n    property: rotZ\n    expr: \"1\"",
		"kind: testgame.lights",
	} {
		t.Run(track, func(t *testing.T) {
			data := []byte("version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - " + track + "\n    clips:\n      - start: 0s\n        duration: 1s\n        blend: add\n")
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, "tracks[0].clips[0].blend")
		})
	}
}

func TestParseDurationErrorsNameTheirField(t *testing.T) {
	cases := []struct {
		name, data, field string
		line, column      int
	}{
		{"length", "version: 2\nkind: timeline\nlength: soon\n", "length", 3, 9},
		{"length that is not a string", "version: 2\nkind: timeline\nlength: 5\n", "length", 3, 9},
		{"skipAfter", "version: 1\nsource: intro.mp4\nskippable: true\nskipAfter: later\n", "skipAfter", 4, 12},
		{"clip duration", "version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n      - start: 1s\n        duration: soon\n", "tracks[0].clips[1].duration", 10, 19},
		{"clip duration in a flow mapping", "version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: camera\n    clips: [{start: 0s, duration: soon}]\n", "tracks[0].clips[0].duration", 6, 35},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.data)
			_, err := cutscene.Parse(data)
			e := loaderrtest.Expect(t, err, "", tc.line)
			if e.Field != tc.field || e.Column != tc.column {
				t.Fatalf("Parse = %+v, want field %q at %d:%d", e, tc.field, tc.line, tc.column)
			}
		})
	}
}
