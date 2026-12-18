package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/fighting"
	"github.com/nsgo-dev/nsgo-game/pkg/framedata"
)

// TestDataFilesAreCanonical keeps the frame data and the move set in the form their packages write, so a tool that edits them changes only what it means to.
func TestDataFilesAreCanonical(t *testing.T) {
	raw, err := dataFS.ReadFile("data/moves.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := fighting.Encode(Rules.moves); err != nil || !bytes.Equal(out, raw) {
		t.Errorf("moves.yaml is not canonical (%v):\n%s", err, out)
	}
	for _, k := range Rules.kits {
		raw, err := dataFS.ReadFile("data/" + k.spec.Frames)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := framedata.Encode(k.frames); err != nil || !bytes.Equal(out, raw) {
			t.Errorf("%s is not canonical (%v):\n%s", k.spec.Frames, err, out)
		}
	}
}

func TestVersusYAMLRefusesWhatTheMatchCannotRunWith(t *testing.T) {
	raw, err := dataFS.ReadFile("data/versus.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for name, bad := range map[string]string{
		"unknown field":   doc + "lives: 3\n",
		"version":         strings.Replace(doc, "version: 1", "version: 2", 1),
		"no rollback":     strings.Replace(doc, "maxRollback: 8", "maxRollback: 0", 1),
		"endless delay":   strings.Replace(doc, "inputDelay: 2", "inputDelay: 60", 1),
		"instant timeout": strings.Replace(doc, "disconnectTimeout: 5s", "disconnectTimeout: 10ms", 1),
		"no health":       strings.Replace(doc, "health: 1000", "health: 0", 1),
		"bad color":       strings.Replace(doc, "'#f97316'", "orange-ish", 1),
		"one fighter":     doc[:strings.Index(doc, "  - id: tide")],
	} {
		if _, err := ParseVersusConfig([]byte(bad)); err == nil {
			t.Errorf("%s: ParseVersusConfig accepted it", name)
		}
	}
	if _, err := loadRules(fstest.MapFS{"data/versus.yaml": {Data: raw}}); err == nil {
		t.Error("loadRules accepted data without moves.yaml")
	}
}
