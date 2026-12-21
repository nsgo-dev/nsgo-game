package dialogue_test

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
)

const linesScript = `title: Start
tags: intro
---
// comment
Narration with no speaker. #line:start_0
Guard: Halt, {$name}! #line:start_1 #loud
<<if $met>>
    Guard: Back again? #line:start_2
<<elseif $gold > 5>>
    Guard: You look rich. #line:start_3
<<else>>
    Guard: Who are you? #line:start_4 #sus
<<endif>>
-> Ask about the gate #line:opt_gate
    Guard: It stays shut at 12:30. #line:gate_0
    -> Thank him #line:opt_thanks
        Thanks\: really. #line:thanks_0
    -> Leave
-> Bribe him <<if $gold >= 10>> #line:opt_bribe #costly
    <<set $gold -= 10>>
    <<jump Gate>>
===
title: Gate
---
The gate opens \{slowly\} \#1. #line:gate_open
===
`

func TestScriptLines(t *testing.T) {
	s, err := dialogue.ParseYarn(linesScript)
	if err != nil {
		t.Fatal(err)
	}
	want := []dialogue.ScriptLine{
		{Node: "Start", Text: "Narration with no speaker.", LineID: "start_0", Line: 5},
		{Node: "Start", Speaker: "Guard", Text: "Halt, {$name}!", LineID: "start_1", Tags: []string{"loud"}, Line: 6},
		{Node: "Start", Speaker: "Guard", Text: "Back again?", LineID: "start_2", Line: 8},
		{Node: "Start", Speaker: "Guard", Text: "You look rich.", LineID: "start_3", Line: 10},
		{Node: "Start", Speaker: "Guard", Text: "Who are you?", LineID: "start_4", Tags: []string{"sus"}, Line: 12},
		{Node: "Start", Text: "Ask about the gate", LineID: "opt_gate", Option: true, Line: 14},
		{Node: "Start", Speaker: "Guard", Text: "It stays shut at 12:30.", LineID: "gate_0", Line: 15},
		{Node: "Start", Text: "Thank him", LineID: "opt_thanks", Option: true, Line: 16},
		{Node: "Start", Text: "Thanks: really.", LineID: "thanks_0", Line: 17},
		{Node: "Start", Text: "Leave", Option: true, Line: 18},
		{Node: "Start", Text: "Bribe him", LineID: "opt_bribe", Tags: []string{"costly"}, Option: true, Line: 19},
		{Node: "Gate", Text: `The gate opens \{slowly\} #1.`, LineID: "gate_open", Line: 25},
	}
	got := s.Lines()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Lines() =\n%+v\nwant\n%+v", got, want)
	}

	got[1].Tags[0] = "mutated"
	if again := s.Lines(); again[1].Tags[0] != "loud" {
		t.Fatalf("mutating a returned Tags slice changed the Script: Tags = %v", again[1].Tags)
	}
}

func TestScriptLinesNil(t *testing.T) {
	var s *dialogue.Script
	if got := s.Lines(); got != nil {
		t.Fatalf("nil Script Lines() = %v, want nil", got)
	}
	empty, err := dialogue.ParseYarn("title: Start\n---\n<<set $x = 1>>\n===\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := empty.Lines(); len(got) != 0 {
		t.Fatalf("Lines() of a node with no lines = %v, want none", got)
	}
}

// TestScriptLinesMatchRunner plays every branch and choice of linesScript and checks that each text a Runner hands its StringResolver is a listed line with the same id, speaker and text, and that every listed line is reached by some playthrough.
func TestScriptLinesMatchRunner(t *testing.T) {
	s, err := dialogue.ParseYarn(linesScript)
	if err != nil {
		t.Fatal(err)
	}
	type key struct{ id, text string }
	listed := make(map[key]dialogue.ScriptLine)
	for _, l := range s.Lines() {
		listed[key{l.LineID, l.Text}] = l
	}
	reached := make(map[key]bool)
	var last key
	resolver := func(lineID, fallback string, _ map[string]any) string {
		last = key{lineID, fallback}
		if _, ok := listed[last]; !ok {
			t.Errorf("Runner resolved %q (id %q), which Lines does not list", fallback, lineID)
		}
		reached[last] = true
		return fallback
	}

	var explore func(vars map[string]any, picks []int)
	explore = func(vars map[string]any, picks []int) {
		r := dialogue.NewRunner(s, dialogue.Options{StringResolver: resolver})
		for name, v := range vars {
			r.SetVar(name, v)
		}
		step, err := r.Start("Start")
		depth := 0
		for err == nil {
			switch step.Kind {
			case dialogue.StepLine:
				if l := listed[last]; l.Option || l.Speaker != step.Line.Speaker {
					t.Errorf("Runner line %q has speaker %q, Lines lists %+v", step.Line.Text, step.Line.Speaker, l)
				}
				step, err = r.Continue()
			case dialogue.StepChoices:
				if depth < len(picks) {
					step, err = r.Choose(picks[depth])
					depth++
					continue
				}
				for _, c := range step.Choices {
					if c.Available {
						explore(vars, append(append([]int(nil), picks...), c.Index))
					}
				}
				return
			default:
				return
			}
		}
		t.Fatalf("playthrough %v with %v: %v", picks, vars, err)
	}
	for _, vars := range []map[string]any{
		{"name": "Ana", "met": true, "gold": 0},
		{"name": "Ana", "met": false, "gold": 0},
		{"name": "Ana", "met": false, "gold": 6},
		{"name": "Ana", "met": false, "gold": 20},
	} {
		explore(vars, nil)
	}

	for k, l := range listed {
		if !reached[k] {
			t.Errorf("no playthrough reached listed line %+v", l)
		}
	}
}
