package dialogue_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestParseYarnJumpValidation(t *testing.T) {
	t.Run("minimal reproduction", func(t *testing.T) {
		s, err := dialogue.ParseYarn("title: Start\n---\n<<jump Nope>>\n===\n")
		if s != nil {
			t.Fatalf("ParseYarn returned non-nil Script on unknown jump: %+v", s)
		}
		if !errors.Is(err, dialogue.ErrUnknownNode) {
			t.Fatalf("err = %v, want errors.Is(_, ErrUnknownNode)", err)
		}
		le := loaderrtest.Expect(t, loaderr.WithFile(err, "story.yarn"), "story.yarn", 3)
		if !strings.Contains(le.Problem, `"Start"`) || !strings.Contains(le.Problem, `"Nope"`) {
			t.Fatalf("Problem = %q, want node \"Start\" and target \"Nope\"", le.Problem)
		}
	})

	cases := []struct {
		name     string
		src      string
		wantLine int
		wantFrom string
		wantTo   string
	}{
		{
			name:     "missing target in elseif",
			src:      "title: Start\n---\n<<if $a>>\n    <<jump End>>\n<<elseif $b>>\n    <<jump Farwell>>\n<<else>>\n    <<jump End>>\n<<endif>>\n===\ntitle: End\n---\nDone.\n===\n",
			wantLine: 6,
			wantFrom: "Start",
			wantTo:   "Farwell",
		},
		{
			name:     "missing target in else",
			src:      "title: Start\n---\n<<if $a>>\n    Hi.\n<<else>>\n    <<jump MissingElse>>\n<<endif>>\n===\n",
			wantLine: 6,
			wantFrom: "Start",
			wantTo:   "MissingElse",
		},
		{
			name:     "missing target in nested choice inside if",
			src:      "title: Start\n---\n<<if $ok>>\n    -> Outer\n        -> Inner\n            <<jump DeepMissing>>\n<<endif>>\n===\n",
			wantLine: 6,
			wantFrom: "Start",
			wantTo:   "DeepMissing",
		},
		{
			name:     "missing target in second node with comments and CRLF",
			src:      "// header comment\r\ntitle: First\r\n---\r\n<<jump Second>>\r\n===\r\n\r\ntitle: Second\r\n---\r\n// body comment\r\n<<jump Third>>\r\n===\r\n",
			wantLine: 10,
			wantFrom: "Second",
			wantTo:   "Third",
		},
		{
			name:     "case sensitive node target",
			src:      "title: Start\n---\n<<jump farewell>>\n===\ntitle: Farewell\n---\nBye.\n===\n",
			wantLine: 3,
			wantFrom: "Start",
			wantTo:   "farewell",
		},
		{
			name:     "multiple missing targets reports first in source order",
			src:      "title: Start\n---\n-> A\n    <<jump MissingA>>\n-> B\n    <<jump MissingB>>\n===\n",
			wantLine: 4,
			wantFrom: "Start",
			wantTo:   "MissingA",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := dialogue.ParseYarn(tc.src)
			if s != nil {
				t.Fatalf("ParseYarn returned non-nil Script: %+v", s)
			}
			if !errors.Is(err, dialogue.ErrUnknownNode) {
				t.Fatalf("err = %v, want errors.Is(_, ErrUnknownNode)", err)
			}
			le := loaderrtest.Expect(t, loaderr.WithFile(err, "test.yarn"), "test.yarn", tc.wantLine)
			if !strings.Contains(le.Problem, tc.wantFrom) || !strings.Contains(le.Problem, tc.wantTo) {
				t.Fatalf("Problem = %q, want %q and %q", le.Problem, tc.wantFrom, tc.wantTo)
			}
		})
	}

	t.Run("self jump and forward/backward jumps are valid", func(t *testing.T) {
		const src = `title: Start
---
<<if $retry>>
    <<jump Start>>
<<else>>
    <<jump Next>>
<<endif>>
===
title: Next
---
<<jump Start>>
===
`
		script, err := dialogue.ParseYarn(src)
		if err != nil {
			t.Fatalf("ParseYarn failed on valid jumps: %v", err)
		}
		want := []dialogue.JumpRef{
			{From: "Start", Target: "Start", Line: 4},
			{From: "Start", Target: "Next", Line: 6},
			{From: "Next", Target: "Start", Line: 11},
		}
		if got := script.Jumps(); !slices.Equal(got, want) {
			t.Fatalf("Jumps() = %+v, want %+v", got, want)
		}
	})
}

func TestScriptJumps(t *testing.T) {
	t.Run("nil script", func(t *testing.T) {
		var s *dialogue.Script
		if got := s.Jumps(); got != nil {
			t.Fatalf("nil Script.Jumps() = %+v, want nil", got)
		}
	})

	t.Run("script without jumps", func(t *testing.T) {
		s, err := dialogue.ParseYarn("title: Start\n---\nHello.\n===\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Jumps(); len(got) != 0 {
			t.Fatalf("Jumps() = %+v, want empty", got)
		}
	})

	t.Run("source order across nested branches choices and nodes", func(t *testing.T) {
		const src = `title: Hub
---
<<if $a>>
    <<jump Alpha>>
<<elseif $b>>
    -> Nested in elseif
        <<if $c>>
            <<jump Beta>>
        <<else>>
            <<jump Hub>>
        <<endif>>
<<else>>
    <<jump End>>
<<endif>>
-> Choice one
    -> Deep choice
        <<jump Alpha>>
    <<jump Beta>>
-> Choice two
    <<jump End>>
===

title: Alpha
---
Alpha line.
<<jump Beta>>
===

title: Beta
---
Beta line.
<<jump End>>
===

title: End
---
Goodbye.
===
`
		script, err := dialogue.ParseYarn(src)
		if err != nil {
			t.Fatalf("ParseYarn: %v", err)
		}
		want := []dialogue.JumpRef{
			{From: "Hub", Target: "Alpha", Line: 4},
			{From: "Hub", Target: "Beta", Line: 8},
			{From: "Hub", Target: "Hub", Line: 10},
			{From: "Hub", Target: "End", Line: 13},
			{From: "Hub", Target: "Alpha", Line: 17},
			{From: "Hub", Target: "Beta", Line: 18},
			{From: "Hub", Target: "End", Line: 20},
			{From: "Alpha", Target: "Beta", Line: 26},
			{From: "Beta", Target: "End", Line: 32},
		}
		got := script.Jumps()
		if !slices.Equal(got, want) {
			t.Fatalf("Jumps() =\n%#v\nwant\n%#v", got, want)
		}

		// Mutating the returned slice must not affect subsequent calls or runner execution.
		got[0] = dialogue.JumpRef{From: "Tampered", Target: "Missing", Line: 999}
		_ = append(got, dialogue.JumpRef{From: "Extra", Target: "Nowhere", Line: 1})

		gotAgain := script.Jumps()
		if !slices.Equal(gotAgain, want) {
			t.Fatalf("Jumps() after mutation = %+v, want %+v", gotAgain, want)
		}

		r := dialogue.NewRunner(script, dialogue.Options{})
		r.SetVar("a", true)
		step, err := r.Start("Hub")
		if err != nil || step.Kind != dialogue.StepLine || step.Line.Text != "Alpha line." {
			t.Fatalf("Runner.Start(Hub) after slice mutation = (%+v, %v), want Alpha line.", step, err)
		}
	})

	t.Run("CRLF preserves 1-based line numbers", func(t *testing.T) {
		src := "title: Start\r\n---\r\nHi.\r\n<<jump End>>\r\n===\r\ntitle: End\r\n---\r\nBye.\r\n===\r\n"
		script, err := dialogue.ParseYarn(src)
		if err != nil {
			t.Fatal(err)
		}
		want := []dialogue.JumpRef{
			{From: "Start", Target: "End", Line: 4},
		}
		if got := script.Jumps(); !slices.Equal(got, want) {
			t.Fatalf("Jumps() = %+v, want %+v", got, want)
		}
	})
}
