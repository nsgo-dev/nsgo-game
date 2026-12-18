package gametime_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/quest"
)

func TestClockBindVarsDialogueAndQuestConditions(t *testing.T) {
	cal := gametime.DefaultCalendar()
	clk, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}

	doc := gametime.AppendVarDecls(&flow.VarsDoc{
		Version: flow.VarsFormatVersion,
		Vars: []flow.VarDecl{
			{Name: "festival_announced", Kind: flow.VarBool, Default: false},
		},
	})
	vars, err := flow.NewVars(doc)
	if err != nil {
		t.Fatalf("flow.NewVars: %v", err)
	}

	unbind, err := clk.BindVars(vars)
	if err != nil {
		t.Fatalf("BindVars: %v", err)
	}
	defer unbind()

	// Initial state: Year 1, spring, Day 1, mon, 00:00.
	if s, err := vars.String(gametime.VarSeason); err != nil || s != "spring" {
		t.Fatalf("initial season = (%q, %v), want spring", s, err)
	}
	if d, err := vars.Int(gametime.VarDay); err != nil || d != 1 {
		t.Fatalf("initial day = (%d, %v), want 1", d, err)
	}

	// Parse a Yarn dialogue script that branches on "day 3 of summer, 18:00".
	script, err := dialogue.ParseYarn(`title: FestivalCheck
---
<<if $time_season == "summer" && $time_day == 3 && $time_hour >= 18>>
Mayor: The summer festival starts tonight!
<<else>>
Mayor: Come back on summer day 3 at 18:00.
<<endif>>
===
`)
	if err != nil {
		t.Fatalf("ParseYarn: %v", err)
	}

	runLine := func() string {
		r := dialogue.NewRunner(script, dialogue.Options{Vars: vars})
		step, err := r.Start("FestivalCheck")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if step.Kind != dialogue.StepLine {
			t.Fatalf("expected StepLine, got %+v", step)
		}
		return step.Line.Text
	}

	// Before summer day 3 -> fallback branch.
	if got := runLine(); got != "Come back on summer day 3 at 18:00." {
		t.Fatalf("early dialogue line = %q", got)
	}

	// Advance to Summer Day 3, 18:00: 28 days of spring + 2 days into summer = 30 days, then SkipTo(18).
	clk.SkipDays(30)
	clk.SkipTo(18)

	if s, _ := vars.String(gametime.VarSeason); s != "summer" {
		t.Fatalf("season = %q, want summer", s)
	}
	if d, _ := vars.Int(gametime.VarDay); d != 3 {
		t.Fatalf("day = %d, want 3", d)
	}
	if h, _ := vars.Int(gametime.VarHour); h != 18 {
		t.Fatalf("hour = %d, want 18", h)
	}

	// Yarn dialogue now takes the festival branch.
	if got := runLine(); got != "The summer festival starts tonight!" {
		t.Fatalf("festival dialogue line = %q", got)
	}

	// Quest log gating using flow.Vars time condition.
	qBook, err := quest.Parse([]byte(`version: 1
quests:
  - id: summer_festival
    title: Summer Festival
    objectives:
      - id: talk_mayor
        kind: talk
        target: mayor
`))
	if err != nil {
		t.Fatalf("quest.Parse: %v", err)
	}
	qLog, err := quest.NewLog(qBook)
	if err != nil {
		t.Fatalf("quest.NewLog: %v", err)
	}
	canStartFestival := func(v *flow.Vars) bool {
		season, _ := v.String(gametime.VarSeason)
		day, _ := v.Int(gametime.VarDay)
		hour, _ := v.Int(gametime.VarHour)
		return season == "summer" && day == 3 && hour >= 18
	}
	if !canStartFestival(vars) {
		t.Fatal("expected festival quest condition to hold on summer day 3 at 18:00")
	}
	if err := qLog.Start("summer_festival"); err != nil {
		t.Fatalf("qLog.Start: %v", err)
	}

	// Unbinding stops future syncs.
	unbind()
	clk.Step(60 * time.Second) // +1 hour -> 19:00
	if h, _ := vars.Int(gametime.VarHour); h != 18 {
		t.Fatalf("hour after unbind = %d, want unchanged 18", h)
	}

	// Date.VarsMap returns all 8 variables directly.
	m := clk.Now().VarsMap()
	if m[gametime.VarHour] != 19 || m[gametime.VarSeason] != "summer" || m[gametime.VarDay] != 3 {
		t.Fatalf("VarsMap = %+v", m)
	}
}
