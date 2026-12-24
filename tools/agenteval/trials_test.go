package main

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAggregateTaskReports(t *testing.T) {
	got := AggregateTaskReports([]TaskReport{
		{ID: "x", Score: 100, Passed: true, DurationMS: 10, AgentTurns: 1, AgentPromptTokens: 5, Criteria: []CriterionResult{{Name: "ok", Passed: true}}},
		{ID: "x", Score: 80, Passed: false, DurationMS: 20, AgentTurns: 2, AgentPromptTokens: 7, AgentTimedOut: true, Criteria: []CriterionResult{{Name: "broken", Passed: false}}},
		{ID: "x", Score: 90, Passed: true, DurationMS: 30, AgentTurns: 3, AgentPromptTokens: 9},
	})
	if got.Trials != 3 || got.PassRate != 2.0/3.0 || got.MeanScore != 90 || got.Score != 90 || !(math.Abs(got.StdDev-math.Sqrt(200.0/3.0)) <= 1e-9) {
		t.Fatalf("aggregate = %+v", got)
	}
	if got.Passed {
		t.Fatal("partial pass rate should not pass")
	}
	if len(got.Criteria) != 1 || got.Criteria[0].Name != "broken" || !got.AgentTimedOut {
		t.Fatalf("criteria should come from the failing trial: %+v", got)
	}
	if got.DurationMS != 60 || got.AgentTurns != 6 || got.AgentPromptTokens != 21 {
		t.Fatalf("duration and agent counters should be summed: %+v", got)
	}
}

func TestAggregateTaskReportsSingleTrial(t *testing.T) {
	got := AggregateTaskReports([]TaskReport{{ID: "x", Score: 75, Passed: true, DurationMS: 4}})
	if got.Trials != 1 || got.PassRate != 1 || got.MeanScore != 75 || got.StdDev != 0 || got.Score != 75 || !got.Passed || got.DurationMS != 4 {
		t.Fatalf("single trial aggregate = %+v", got)
	}
}

func TestRenderMarkdownShowsTrialStatistics(t *testing.T) {
	rep := BuildSuiteReport(ModeReference, []TaskReport{AggregateTaskReports([]TaskReport{{ID: "x", Score: 100, Passed: true}, {ID: "x", Score: 50}})})
	md := rep.RenderMarkdown()
	if !strings.Contains(md, "2 trials: pass rate 50%, mean score 75.0, standard deviation 25.0") {
		t.Fatalf("markdown lacks trial statistics:\n%s", md)
	}
}

// TestCommandModeTrialsRunInFreshWorkspaces fails the second trial if it sees the marker the first trial left, so it passes only when every trial is staged anew.
func TestCommandModeTrialsRunInFreshWorkspaces(t *testing.T) {
	root := testRepoRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ref := filepath.Join(root, "tools", "agenteval", "testdata", "fixtures", "add-menu", "reference")
	report, err := RunSuite(ctx, RunOptions{
		RepoRoot:         root,
		TasksDir:         filepath.Join(root, "tools", "agenteval", "tasks"),
		Mode:             ModeCommand,
		AgentCmd:         `test ! -e .trial-marker && touch .trial-marker && cp -R '` + ref + `/.' .`,
		TaskFilter:       []string{"add-menu"},
		MinScoreOverride: 100,
		Timeout:          2 * time.Minute,
		Trials:           2,
	})
	if err != nil {
		t.Fatalf("RunSuite: %v", err)
	}
	tr := report.Tasks[0]
	if tr.Trials != 2 || tr.PassRate != 1 || !tr.Passed || tr.StdDev != 0 {
		t.Fatalf("trials did not run in fresh workspaces:\n%s", report.RenderMarkdown())
	}
}

func TestAggregateTaskReportsWithThreshold(t *testing.T) {
	failTranscript := &Transcript{TaskID: "x", Trial: 2, Mode: ModeAgent}
	trials := []TaskReport{
		{ID: "x", Score: 100, Passed: true, DurationMS: 10, Criteria: []CriterionResult{{Name: "ok", Passed: true}}},
		{ID: "x", Score: 60, Passed: false, DurationMS: 20, Criteria: []CriterionResult{{Name: "broken", Passed: false}}, failingTranscript: failTranscript},
		{ID: "x", Score: 100, Passed: true, DurationMS: 30, Criteria: []CriterionResult{{Name: "ok", Passed: true}}},
	}

	gotPass := AggregateTaskReportsWithThreshold(trials, 0.66)
	if !gotPass.Passed || gotPass.MinPassRate != 0.66 {
		t.Fatalf("expected 2/3 pass rate to meet 0.66 threshold: %+v", gotPass)
	}
	if gotPass.failingTranscript != failTranscript {
		t.Fatalf("expected failing trial transcript to be preserved even when threshold passes")
	}

	gotFail := AggregateTaskReportsWithThreshold(trials, 0.70)
	if gotFail.Passed {
		t.Fatalf("expected 2/3 pass rate to fail 0.70 threshold: %+v", gotFail)
	}

	allPass := AggregateTaskReportsWithThreshold([]TaskReport{trials[0], trials[2]}, 0.5)
	if !allPass.Passed || allPass.failingTranscript != nil {
		t.Fatalf("all-passing task should pass without a failing transcript: %+v", allPass)
	}

	md := BuildSuiteReport(ModeAgent, []TaskReport{gotPass}).RenderMarkdown()
	if !strings.Contains(md, "min pass rate 66%") {
		t.Fatalf("expected markdown to show min pass rate threshold:\n%s", md)
	}

	// NaN minPassRate clamps to 1.0 (strictest) instead of propagating NaN into JSON reports.
	gotNaN := AggregateTaskReportsWithThreshold(trials, math.NaN())
	if math.IsNaN(gotNaN.MinPassRate) || gotNaN.MinPassRate != 1.0 || gotNaN.Passed {
		t.Fatalf("AggregateTaskReportsWithThreshold(NaN) = %+v, want MinPassRate=1.0 Passed=false", gotNaN)
	}
	nan := math.NaN()
	if _, err := RunSuite(context.Background(), RunOptions{MinPassRate: &nan}); err == nil {
		t.Fatal("RunSuite accepted NaN MinPassRate, want error")
	}
	inf := math.Inf(1)
	if _, err := RunSuite(context.Background(), RunOptions{MinPassRate: &inf}); err == nil {
		t.Fatal("RunSuite accepted +Inf MinPassRate, want error")
	}
}

func TestTaskMinPassRateYAMLValidation(t *testing.T) {
	root := testRepoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "tools", "agenteval", "tasks", "add-menu.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	withRate := bytes.Replace(data, []byte("min_score: 100"), []byte("min_score: 100\nmin_pass_rate: 0.75"), 1)
	task, err := ParseTask(withRate)
	if err != nil {
		t.Fatalf("ParseTask(min_pass_rate: 0.75): %v", err)
	}
	if got := task.EffectiveMinPassRate(1.0); got != 0.75 {
		t.Fatalf("EffectiveMinPassRate = %v, want 0.75", got)
	}
	enc, err := EncodeTask(task)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(enc, []byte("min_pass_rate: 0.75")) {
		t.Fatalf("EncodeTask dropped min_pass_rate:\n%s", enc)
	}

	zeroRate := bytes.Replace(data, []byte("min_score: 100"), []byte("min_score: 100\nmin_pass_rate: 0"), 1)
	taskZero, err := ParseTask(zeroRate)
	if err != nil {
		t.Fatalf("ParseTask(min_pass_rate: 0): %v", err)
	}
	if got := taskZero.EffectiveMinPassRate(1.0); got != 0 {
		t.Fatalf("EffectiveMinPassRate(0) = %v, want 0", got)
	}

	for _, bad := range []string{"min_pass_rate: -0.1", "min_pass_rate: 1.1", "min_pass_rate: .nan", "min_pass_rate: .inf"} {
		mutated := bytes.Replace(data, []byte("min_score: 100"), []byte("min_score: 100\n"+bad), 1)
		if _, err := ParseTask(mutated); err == nil {
			t.Errorf("ParseTask accepted invalid %q, want error", bad)
		}
	}
}
