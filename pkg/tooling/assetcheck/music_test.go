package assetcheck_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckMusicFilesAndSources(t *testing.T) {
	const baseGame = `version: 1
name: MusicCheck
id: dev.nsgo.musiccheck
appVersion: 0.1.0
window: {width: 640, height: 360}
`
	fsys := fstest.MapFS{
		"game.yaml":              {Data: []byte(baseGame)},
		"music/explore.wav":      {Data: []byte("RIFF")},
		"music/combat_drums.wav": {Data: []byte("RIFF")},
		"music/combat_lead.wav":  {Data: []byte("RIFF")},
		"music/sting.wav":        {Data: []byte("RIFF")},
		"music/level1.music.yaml": {Data: []byte(`type: music
version: 1
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/combat_drums.wav
      - music/combat_lead.wav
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
`)},
		"music/missing.music.yaml": {Data: []byte(`type: music
version: 1
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/gone.wav
  - name: combat
    stems:
      - music/combat_drums.wav
      - music/missing_lead.wav
`)},
		"music/invalid.music.yaml": {Data: []byte(`type: music
version: 1
bpm: -10
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
`)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if report.Music != 3 {
		t.Fatalf("report.Music = %d, want 3", report.Music)
	}
	if !strings.Contains(report.Summary(), "3 music files") {
		t.Fatalf("Summary = %q, want '3 music files'", report.Summary())
	}

	got := make([]string, len(report.Problems))
	for i, p := range report.Problems {
		got[i] = p.String()
	}
	want := []string{
		`music/invalid.music.yaml:3: resource: music bpm -10 must be finite and positive`,
		`music/missing.music.yaml:7: music source "music/gone.wav": not found`,
		`music/missing.music.yaml:11: music stem "music/missing_lead.wav": not found`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\ngot:  %v\nwant: %v", got, want)
	}
}
