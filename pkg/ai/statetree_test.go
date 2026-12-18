package ai_test

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestStateTreeFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*ai.StateTreeDoc]{
		Decode: ai.ParseStateTree,
		Encode: ai.EncodeStateTree,
		Files:  []string{"testdata/statetree/*.statetree.yaml"},
		Doc:    "ai#statetree",
	})
}

func TestStateTreeBossTestdata(t *testing.T) {
	data, err := os.ReadFile("testdata/statetree/boss.statetree.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ai.ParseStateTree(data)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range doc.States {
		ids = append(ids, s.ID)
	}
	if got := strings.Join(ids, ","); got != "idle,phase_one,phase_two" {
		t.Fatalf("root states = %s", got)
	}
	phaseOne := doc.States[1]
	if len(phaseOne.Children) != 2 || phaseOne.Children[0].CompleteWhen != ai.StateCompleteAny {
		t.Fatalf("phase_one = %+v", phaseOne)
	}
	if tr := phaseOne.Transitions[1]; tr.Trigger != ai.StateTriggerEvent || tr.Event != "player_fled" || tr.To != "idle" {
		t.Fatalf("phase_one event transition = %+v", tr)
	}
	if got := doc.States[2].Select; got != ai.StateSelectRandom {
		t.Fatalf("phase_two select = %q", got)
	}
}

func TestStateTreeEncodeRoundTrip(t *testing.T) {
	visible := any(false)
	hp := any(0)
	doc := &ai.StateTreeDoc{
		Version:    ai.StateTreeFormatVersion,
		Parameters: map[string]any{"radius": 8},
		States: []ai.StateDoc{{
			ID:           "idle",
			Enter:        []ai.StateConditionDoc{{Key: "enemy_visible", Op: ai.BBOpEq, Value: &visible}},
			Tasks:        []ai.StateTaskDoc{{Action: "watch", Params: map[string]any{"radius": "${radius}"}}},
			CompleteWhen: ai.StateCompleteAny,
			Transitions: []ai.StateTransitionDoc{
				{Trigger: ai.StateTriggerEvent, Event: "alarm", To: "patrol", Priority: 3, Delay: 2, Restart: true},
				{Trigger: ai.StateTriggerCondition, Conditions: []ai.StateConditionDoc{{Key: "hp", Op: ai.BBOpLte, Value: &hp}}, To: ai.StateTargetFail},
			},
			Children: []ai.StateDoc{{ID: "patrol", Tasks: []ai.StateTaskDoc{{Action: "walk"}}}},
		}},
	}
	encoded, err := ai.EncodeStateTree(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(encoded, []byte(ai.StateTreeSchemaComment+"\n")) {
		t.Fatalf("missing schema comment:\n%s", encoded)
	}
	// A false or zero comparison value must survive the save, or the reloaded condition would lose its operand.
	for _, want := range []string{"value: false", "value: 0"} {
		if !bytes.Contains(encoded, []byte(want)) {
			t.Fatalf("encoded tree lacks %q:\n%s", want, encoded)
		}
	}
	parsed, err := ai.ParseStateTree(encoded)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ai.EncodeStateTree(parsed)
	if err != nil || !bytes.Equal(encoded, again) {
		t.Fatalf("round trip changed bytes: %v\n%s\n%s", err, encoded, again)
	}
	loaded, err := ai.LoadStateTreeFS(fstest.MapFS{"ai/guard.statetree.yaml": &fstest.MapFile{Data: encoded}}, "ai/guard.statetree.yaml")
	if err != nil || len(loaded.States) != 1 || loaded.States[0].Children[0].ID != "patrol" {
		t.Fatalf("LoadStateTreeFS = %+v, %v", loaded, err)
	}
	if _, err := ai.LoadStateTreeFS(fstest.MapFS{}, "missing.statetree.yaml"); err == nil {
		t.Fatal("LoadStateTreeFS read a missing file")
	}
}

func TestStateTreeRejectsInvalidDocuments(t *testing.T) {
	const head = "version: 1\nstates:\n  - id: idle\n"
	for _, tc := range []struct {
		name, data, field string
	}{
		{"empty", "", ""},
		{"unknown field", head + "    nope: true\n", ""},
		{"trailing document", head + "---\nversion: 1\nstates:\n  - id: other\n", ""},
		{"version 2", "version: 2\nstates:\n  - id: idle\n", "version"},
		{"no states", "version: 1\nstates: []\n", "states"},
		{"duplicate id", head + "  - id: idle\n", "states[1].id"},
		{"nested duplicate id", head + "    children:\n      - id: idle\n", "states[0].children[0].id"},
		{"slash in id", "version: 1\nstates:\n  - id: a/b\n", "states[0].id"},
		{"reserved id", "version: 1\nstates:\n  - id: parent\n", "states[0].id"},
		{"bad operator", head + "    enter:\n      - {key: hp, op: between, value: 1}\n", "states[0].enter[0].op"},
		{"missing value", head + "    enter:\n      - {key: hp, op: eq}\n", "states[0].enter[0].value"},
		{"value on set", head + "    enter:\n      - {key: hp, op: set, value: 1}\n", "states[0].enter[0].value"},
		{"ordering a bool", head + "    enter:\n      - {key: hp, op: lt, value: true}\n", "states[0].enter[0].op"},
		{"wrong declared type", "version: 1\nblackboard:\n  - {key: hp, type: int}\nstates:\n  - id: idle\n    enter:\n      - {key: hp, op: eq, value: high}\n", "states[0].enter[0].value"},
		{"select without children", head + "    select: first\n", "states[0].select"},
		{"unknown select", head + "    select: best\n    children:\n      - id: a\n", "states[0].select"},
		{"completeWhen without tasks", head + "    completeWhen: any\n", "states[0].completeWhen"},
		{"unknown completeWhen", head + "    tasks:\n      - action: a\n    completeWhen: most\n", "states[0].completeWhen"},
		{"empty task action", head + "    tasks:\n      - action: \"\"\n", "states[0].tasks[0].action"},
		{"nested task params", head + "    tasks:\n      - action: a\n        params:\n          m: {x: 1}\n", "states[0].tasks[0].params.m"},
		{"unknown trigger", head + "    transitions:\n      - {trigger: timeout, to: idle}\n", "states[0].transitions[0].trigger"},
		{"event without name", head + "    transitions:\n      - {trigger: event, to: idle}\n", "states[0].transitions[0].event"},
		{"event on completion", head + "    transitions:\n      - {trigger: completed, event: x, to: idle}\n", "states[0].transitions[0].event"},
		{"condition without conditions", head + "    transitions:\n      - {trigger: condition, to: idle}\n", "states[0].transitions[0].conditions"},
		{"negative delay", head + "    transitions:\n      - {trigger: completed, to: idle, delay: -1}\n", "states[0].transitions[0].delay"},
		{"restart to succeed", head + "    transitions:\n      - {trigger: completed, to: succeed, restart: true}\n", "states[0].transitions[0].restart"},
		{"unknown target", head + "    transitions:\n      - {trigger: completed, to: combat}\n", "states[0].transitions[0].to"},
		{"wrong target path", head + "    children:\n      - id: a\n        transitions:\n          - {trigger: completed, to: a/idle}\n", "states[0].children[0].transitions[0].to"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ai.ParseStateTree([]byte(tc.data))
			if err == nil {
				t.Fatal("ParseStateTree accepted an invalid document")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %v is not a *loaderr.Error", err)
			}
			if tc.field != "" && le.Field != tc.field {
				t.Fatalf("Field = %q, want %q (%v)", le.Field, tc.field, err)
			}
		})
	}
}

func TestStateTreeAcceptsTargetsByIDPathAndControl(t *testing.T) {
	data := "version: 1\nstates:\n  - id: combat\n    children:\n      - id: attack\n        transitions:\n          - {trigger: completed, to: next}\n          - {trigger: failed, to: parent}\n      - id: reposition\n        transitions:\n          - {trigger: succeeded, to: combat/attack}\n          - {trigger: failed, to: attack}\n          - {trigger: completed, to: succeed}\n"
	if _, err := ai.ParseStateTree([]byte(data)); err != nil {
		t.Fatal(err)
	}
}

func FuzzParseStateTree(f *testing.F) {
	if data, err := os.ReadFile("testdata/statetree/boss.statetree.yaml"); err == nil {
		f.Add(data)
	}
	f.Add([]byte("version: 1\nstates:\n  - id: idle\n"))
	f.Add([]byte("not yaml"))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := ai.ParseStateTree(data)
		if err != nil {
			return
		}
		// Whatever parses must save and load back to the same bytes.
		encoded, err := ai.EncodeStateTree(doc)
		if err != nil {
			t.Fatalf("EncodeStateTree refused a parsed tree: %v", err)
		}
		again, err := ai.ParseStateTree(encoded)
		if err != nil {
			t.Fatalf("ParseStateTree refused its own output: %v\n%s", err, encoded)
		}
		reencoded, err := ai.EncodeStateTree(again)
		if err != nil || !bytes.Equal(encoded, reencoded) {
			t.Fatalf("round trip changed bytes: %v\n%s\n%s", err, encoded, reencoded)
		}
	})
}
