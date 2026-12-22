package assetcheck_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestCheckSoundBlendFilesAndSources checks that game check reports a soundBlend file that does not validate at the line of the field at fault, and a layer source that does not exist (#4143).
func TestCheckSoundBlendFilesAndSources(t *testing.T) {
	fsys := fstest.MapFS{
		"sounds/engine/idle.wav": {Data: []byte("RIFF")},
		"sounds/engine/high.wav": {Data: []byte("RIFF")},
		"sounds/engine/ok.soundblend.yaml": {Data: []byte(`type: soundBlend
version: 1
pitch: true
sets:
  - layers:
      - source: sounds/engine/idle.wav
        value: 1000
      - source: sounds/engine/high.wav
        value: 3000
`)},
		"sounds/engine/missing.soundblend.yml": {Data: []byte(`type: soundBlend
version: 1
sets:
  - layers:
      - source: sounds/engine/gone.wav
        value: 1000
`)},
		"sounds/engine/invalid.soundblend.yaml": {Data: []byte(`type: soundBlend
version: 1
sets:
  - layers:
      - source: sounds/engine/idle.wav
        value: 1000
        range: [1200, 800]
`)},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	got := make([]string, len(report.Problems))
	for i, p := range report.Problems {
		got[i] = p.String()
	}
	want := []string{
		`sounds/engine/invalid.soundblend.yaml:7: resource: sound blend: range [1200, 800] must be finite with min below max`,
		`sounds/engine/missing.soundblend.yml:5: sound blend source "sounds/engine/gone.wav": not found`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\ngot:  %v\nwant: %v", got, want)
	}
}
