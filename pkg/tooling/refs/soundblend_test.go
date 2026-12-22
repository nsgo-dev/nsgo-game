package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndPlanMoveFollowSoundBlendLayerSources(t *testing.T) {
	const blendYAML = `type: soundBlend
version: 1
pitch: true
sets:
  - name: off
    layers:
      - source: sounds/engine/off-1000.wav
        value: 1000
      - source: sounds/engine/off-3000.wav
        value: 3000
  - name: on
    layers:
      - source: sounds/engine/on-1000.wav
        value: 1000
      - source: sounds/engine/on-3000.wav
        value: 3000
`
	fsys := fstest.MapFS{
		"game.yaml":                        {Data: []byte("version: 1\nname: BlendMove\nid: dev.nsgo.blendmove\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
		"sounds/engine/v8.soundblend.yaml": {Data: []byte(blendYAML)},
		"sounds/engine/off-1000.wav":       {Data: []byte("off-1000")},
		"sounds/engine/off-3000.wav":       {Data: []byte("off-3000")},
		"sounds/engine/on-1000.wav":        {Data: []byte("on-1000")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	probs := proj.Check()
	if len(probs) != 1 || !strings.Contains(probs[0].String(), "sounds/engine/on-3000.wav") {
		t.Fatalf("Check problems = %v, want one naming the missing on-3000.wav layer", probs)
	}

	plan, err := refs.PlanMove(fsys, "sounds/engine/off-3000.wav", "audio/engine/off-3000.wav")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	var updated string
	for _, w := range plan.Writes {
		if w.Path == "sounds/engine/v8.soundblend.yaml" {
			updated = string(w.Data)
		}
	}
	if !strings.Contains(updated, "source: audio/engine/off-3000.wav") || !strings.Contains(updated, "source: sounds/engine/off-1000.wav") {
		t.Fatalf("PlanMove did not rewrite the layer source:\n%s", updated)
	}
}
