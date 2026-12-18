package assetcheck_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckMapEventsAndVarsCrossCheck(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte("version: 1\nid: dev.example.game\nname: test\nappVersion: \"1.0.0\"\nwindow:\n  width: 800\n  height: 600\n")},
		"vars.yaml": {Data: []byte("version: 1\nvars:\n  - name: opened_gate\n    kind: bool\n")},
		"events/valid.event.yaml": {Data: []byte(`version: 1
pages:
  - when:
      switches:
        opened_gate: false
    trigger: action
    commands:
      - set: {name: opened_gate, value: true}
`)},
		"events/bad_var.event.yaml": {Data: []byte(`version: 1
pages:
  - trigger: action
    commands:
      - set: {name: typo_flag, value: true}
`)},
		"scenes/town.scene.yaml": {Data: []byte(`version: 1
layers:
  - name: world
    objects:
      - id: chest
        components:
          map_event:
            version: 1
            pages:
              - trigger: action
                commands:
                  - set: {name: missing_scene_var, value: 1}
      - id: sign
        components:
          map_event:
            version: 1
            source: events/bad_var.event.yaml
`)},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.MapEvents != 2 {
		t.Fatalf("MapEvents = %d, want 2", rep.MapEvents)
	}
	if len(rep.Problems) != 2 {
		t.Fatalf("Problems = %v, want 2 undeclared variable problems", rep.Problems)
	}
}
