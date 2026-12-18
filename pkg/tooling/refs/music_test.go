package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndPlanMoveFollowsMusicSourcesAndStems(t *testing.T) {
	const musicYAML = `type: music
version: 1
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/drums.wav
      - music/lead.wav
    loop: true
  - name: sting
    source: music/sting.wav
    next: combat
transitions:
  - from: explore
    to: combat
    at: bar
    fadeOut: 0.5
    via: sting
`
	fsys := fstest.MapFS{
		"game.yaml":               {Data: []byte("version: 1\nname: MusicMove\nid: dev.nsgo.musicmove\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
		"music/level1.music.yaml": {Data: []byte(musicYAML)},
		"music/explore.wav":       {Data: []byte("explore-wav")},
		"music/drums.wav":         {Data: []byte("drums-wav")},
		"music/lead.wav":          {Data: []byte("lead-wav")},
		"music/sting.wav":         {Data: []byte("sting-wav")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := proj.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}

	// Move single-track source file: game mv rewrites source in place.
	plan, err := refs.PlanMove(fsys, "music/explore.wav", "audio/bgm/explore.wav")
	if err != nil {
		t.Fatalf("PlanMove source: %v", err)
	}
	var updated string
	for _, w := range plan.Writes {
		if w.Path == "music/level1.music.yaml" {
			updated = string(w.Data)
		}
	}
	if !strings.Contains(updated, "source: audio/bgm/explore.wav") {
		t.Fatalf("PlanMove did not rewrite music source:\n%s", updated)
	}

	// Move stem file: game mv rewrites stem entry in place.
	plan2, err := refs.PlanMove(fsys, "music/lead.wav", "audio/stems/lead.wav")
	if err != nil {
		t.Fatalf("PlanMove stem: %v", err)
	}
	var updated2 string
	for _, w := range plan2.Writes {
		if w.Path == "music/level1.music.yaml" {
			updated2 = string(w.Data)
		}
	}
	if !strings.Contains(updated2, "- audio/stems/lead.wav") || !strings.Contains(updated2, "- music/drums.wav") {
		t.Fatalf("PlanMove did not rewrite music stem:\n%s", updated2)
	}
}
