package project_test

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestAssetsPlanRoundTripAndDeterministic(t *testing.T) {
	plan := &project.AssetsPlan{Version: project.AssetsPlanVersion, Batches: []project.AssetsPlanBatch{{ID: "characters", Approval: "ana", ApprovalState: "approved", Assets: []project.AssetsPlanItem{{ID: "hero", Kind: "model", Target: "art/hero.glb", Priority: "high", Placeholder: "art/hero-placeholder.png", Notes: "full-body rig", Status: "planned", Generator: "kiln mesh -o art/hero.glb", MaxRetries: 2, Attempts: 1, Reuse: 1, FallbackReason: "placeholder until rig is ready"}}}}}
	raw, err := project.EncodeAssetsPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := project.ParseAssetsPlan(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := project.EncodeAssetsPlan(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, again) {
		t.Fatal("assets plan encoding is not deterministic")
	}
	if !strings.HasPrefix(string(raw), project.AssetsPlanSchemaComment+"\n") {
		t.Fatal("missing schema comment")
	}
}

func TestAssetsPlanRejectsInvalidDocuments(t *testing.T) {
	cases := []struct{ name, data, want string }{
		{"unknown field", "version: 1\nextra: true\n", "extra"},
		{"duplicate item", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n  - id: b\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: b.png\n        priority: low\n", "duplicate"},
		{"absolute target", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: /tmp/a.png\n        priority: high\n", "project-relative"},
		{"unknown status", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n        status: waiting\n", "unsupported assets plan status"},
		{"negative retries", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n        maxRetries: -1\n", "non-negative"},
		{"negative attempts", planWithItemFields("attempts: -1"), "non-negative"},
		{"attempts over retries", planWithItemFields("maxRetries: 1\n        attempts: 3"), "more than maxRetries + 1"},
		{"attempts without retries", planWithItemFields("attempts: 2"), "more than maxRetries + 1"},
		{"unknown generator tool", planWithItemFields("generator: mesh-gen --seed 3"), "does not start with kiln, editor or plugin"},
		{"generator tool as prefix", planWithItemFields("generator: kilnx texwood"), "does not start with kiln, editor or plugin"},
		{"quoted generator tool", planWithItemFields("generator: \"'kiln' texwood\""), "does not start with kiln, editor or plugin"},
		{"generator shell syntax", planWithItemFields("generator: \"kiln texwood > a.png\""), "shell syntax"},
		{"kiln without command", planWithItemFields("generator: kiln"), "names no kiln command"},
		{"editor with two words", planWithItemFields("generator: editor pixel gen"), "exactly one editor generator server"},
		{"plugin without id", planWithItemFields("generator: plugin"), "names no plugin id"},
		{"unknown approval state", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    approvalState: maybe\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n", "unsupported assets plan approval state"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := project.ParseAssetsPlan([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func planWithItemFields(fields string) string {
	return "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n        " + fields + "\n"
}

func TestParseAssetsPlanGenerator(t *testing.T) {
	cases := []struct {
		line string
		want project.AssetsPlanGenerator
	}{
		{"kiln texwood -seed 3", project.AssetsPlanGenerator{Tool: "kiln", Args: []string{"texwood", "-seed", "3"}}},
		{`kiln sprite -prompt 'ice slime' -o "art/a b.png"`, project.AssetsPlanGenerator{Tool: "kiln", Args: []string{"sprite", "-prompt", "ice slime", "-o", "art/a b.png"}}},
		{"kiln\tsfx  -o 'a|b'", project.AssetsPlanGenerator{Tool: "kiln", Args: []string{"sfx", "-o", "a|b"}}},
		{"editor pixel-gen", project.AssetsPlanGenerator{Tool: "editor", Args: []string{"pixel-gen"}}},
		{"editor 'pixel gen'", project.AssetsPlanGenerator{Tool: "editor", Args: []string{"pixel gen"}}},
		{`plugin dev.example.voice --voice ana\ b`, project.AssetsPlanGenerator{Tool: "plugin", Args: []string{"dev.example.voice", "--voice", "ana b"}}},
	}
	for _, tc := range cases {
		got, err := project.ParseAssetsPlanGenerator(tc.line)
		if err != nil {
			t.Fatalf("ParseAssetsPlanGenerator(%q): %v", tc.line, err)
		}
		if got.Tool != tc.want.Tool || !slices.Equal(got.Args, tc.want.Args) {
			t.Fatalf("ParseAssetsPlanGenerator(%q) = %#v, want %#v", tc.line, got, tc.want)
		}
	}
	for _, bad := range []string{"", " kiln texwood", "Kiln texwood", "mesh-gen", "kiln-texwood", "kiln 'open", "kiln texwood $HOME", "editor", "editor a b", "plugin ''"} {
		if _, err := project.ParseAssetsPlanGenerator(bad); err == nil {
			t.Fatalf("ParseAssetsPlanGenerator(%q) = nil error", bad)
		}
	}
	re := regexp.MustCompile(project.AssetsPlanGeneratorPattern)
	for _, line := range []string{"kiln texwood", "editor x", "plugin p", "kiln"} {
		if !re.MatchString(line) {
			t.Fatalf("pattern refuses %q", line)
		}
	}
	for _, line := range []string{"kilnx", "mesh-gen", " kiln x", "'kiln' x"} {
		if re.MatchString(line) {
			t.Fatalf("pattern accepts %q", line)
		}
	}
}

func TestAssetsPlanBatchApproved(t *testing.T) {
	for state, want := range map[string]bool{"": true, "approved": true, "pending": false, "rejected": false} {
		if got := (project.AssetsPlanBatch{ApprovalState: state}).Approved(); got != want {
			t.Fatalf("Approved() with state %q = %v, want %v", state, got, want)
		}
	}
}

const commentedAssetsPlan = `# yaml-language-server: $schema=https://nsgo.games/schemas/assets-plan.v1.json
# Art for the first floor; ask Ana before adding paid work.
version: 1
batches:
  # Characters share one approval.
  - id: characters
    approval: ana # signed off on Monday
    assets:
      # The hero comes first.
      - id: hero
        kind: model
        target: art/hero.glb
        priority: high # blocks the demo
        notes: "full-body rig"
        status: planned # nobody has started
        generator: kiln mesh -o art/hero.glb
        maxRetries: 2
        # Why the placeholder still ships.
        fallbackReason: rig not ready
        # Trailing note about the hero.
      - id: slime
        kind: image
        target: art/slime.png
        priority: normal
        fallbackReason: style undecided # revisit
# End of plan.
`

func TestUpdateAssetsPlanItemKeepsComments(t *testing.T) {
	out, err := project.UpdateAssetsPlanItem([]byte(commentedAssetsPlan), "hero", func(it *project.AssetsPlanItem) {
		it.Status = "picked"
		it.Attempts = 1
		it.FallbackReason = ""
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, c := range []string{
		"# yaml-language-server: $schema=https://nsgo.games/schemas/assets-plan.v1.json",
		"# Art for the first floor; ask Ana before adding paid work.",
		"# Characters share one approval.",
		"# signed off on Monday",
		"# The hero comes first.",
		"# blocks the demo",
		"# nobody has started",
		"# Why the placeholder still ships.",
		"# Trailing note about the hero.",
		"# revisit",
		"# End of plan.",
	} {
		if !strings.Contains(text, c) {
			t.Errorf("updated plan lost comment %q:\n%s", c, text)
		}
	}
	for _, line := range []string{"        status: picked # nobody has started\n", `        notes: "full-body rig"` + "\n", "        # Why the placeholder still ships.\n", "        attempts: 1\n"} {
		if !strings.Contains(text, line) {
			t.Errorf("updated plan misses line %q:\n%s", line, text)
		}
	}
	if strings.Contains(text, "rig not ready") {
		t.Errorf("cleared fallbackReason is still written:\n%s", text)
	}
	if i, j := strings.Index(text, "status: picked"), strings.Index(text, "generator:"); i < 0 || j < i {
		t.Errorf("key order changed:\n%s", text)
	}
	plan, err := project.ParseAssetsPlan(out)
	if err != nil {
		t.Fatalf("updated plan does not parse: %v\n%s", err, text)
	}
	hero := plan.Batches[0].Assets[0]
	if hero.Status != "picked" || hero.Attempts != 1 || hero.FallbackReason != "" || hero.Generator != "kiln mesh -o art/hero.glb" || hero.Notes != "full-body rig" {
		t.Fatalf("hero = %+v", hero)
	}
	if slime := plan.Batches[0].Assets[1]; slime.FallbackReason != "style undecided" || slime.Status != "" {
		t.Fatalf("slime changed: %+v", slime)
	}

	// Clearing the last field of an item keeps its comments below the item.
	slimeOut, err := project.UpdateAssetsPlanItem([]byte(commentedAssetsPlan), "slime", func(it *project.AssetsPlanItem) { it.FallbackReason = "" })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(slimeOut), "# revisit") || strings.Contains(string(slimeOut), "style undecided") {
		t.Fatalf("clearing slime's fallbackReason:\n%s", slimeOut)
	}
	if _, err := project.ParseAssetsPlan(slimeOut); err != nil {
		t.Fatalf("updated plan does not parse: %v\n%s", err, slimeOut)
	}

	again, err := project.UpdateAssetsPlanItem(out, "hero", func(*project.AssetsPlanItem) {})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, again) {
		t.Fatalf("a no-op update rewrote the plan:\n%s\n---\n%s", out, again)
	}
}

func TestUpdateAssetsPlanItemRefusesInvalidResults(t *testing.T) {
	if _, err := project.UpdateAssetsPlanItem([]byte(commentedAssetsPlan), "missing", func(*project.AssetsPlanItem) {}); err == nil || !strings.Contains(err.Error(), "no item") {
		t.Fatalf("missing item error = %v", err)
	}
	if _, err := project.UpdateAssetsPlanItem([]byte(commentedAssetsPlan), "hero", func(it *project.AssetsPlanItem) { it.Attempts = 4 }); err == nil || !strings.Contains(err.Error(), "more than maxRetries + 1") {
		t.Fatalf("attempts error = %v", err)
	}
	if _, err := project.UpdateAssetsPlanItem([]byte(commentedAssetsPlan), "hero", func(it *project.AssetsPlanItem) { it.Generator = "make-it" }); err == nil || !strings.Contains(err.Error(), "kiln, editor or plugin") {
		t.Fatalf("generator error = %v", err)
	}
	if _, err := project.UpdateAssetsPlanItem([]byte("version: 1\nextra: true\n"), "hero", func(*project.AssetsPlanItem) {}); err == nil {
		t.Fatal("UpdateAssetsPlanItem accepted an invalid plan")
	}
}

func TestUpdateAssetsPlanItemKeepsUntouchedZeroAndNonCanonicalValues(t *testing.T) {
	const plan = "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: crate\n        kind: texture\n        target: art/crate.png\n        priority: 'low'\n        maxRetries: 0x2 # two retries\n        reuse: 0 # not placed yet\n        status: planned\n"
	out, err := project.UpdateAssetsPlanItem([]byte(plan), "crate", func(it *project.AssetsPlanItem) { it.Status = "generating" })
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(plan, "status: planned", "status: generating", 1)
	if string(out) != want {
		t.Fatalf("updating status touched other fields:\n%s\nwant:\n%s", out, want)
	}
}
