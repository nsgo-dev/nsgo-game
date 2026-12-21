package cues_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\ncues:\n  - tag: cue.x\n    once: true\n    partcles: {file: fx/x.yaml}\n")
		_, err := cues.Parse(data)
		loaderrtest.Expect(t, err, "", 5)
	})

	t.Run("duplicate tag", func(t *testing.T) {
		data := []byte("version: 1\ncues:\n  - tag: cue.x\n    once: true\n    animation: a\n  - tag: cue.x\n    once: true\n    animation: a\n")
		_, err := cues.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "cues[1].tag")
	})

	t.Run("particles duration on whileActive", func(t *testing.T) {
		data := []byte("version: 1\ncues:\n  - tag: cue.x\n    whileActive: true\n    particles:\n      file: fx/x.yaml\n      duration: 1s\n")
		_, err := cues.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "cues[0].particles.duration")
	})

	t.Run("negative amplitude", func(t *testing.T) {
		data := []byte("version: 1\ncues:\n  - tag: cue.x\n    once: true\n    shake:\n      amplitude: -1\n      duration: 1s\n")
		_, err := cues.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "cues[0].shake.amplitude")
	})
}
