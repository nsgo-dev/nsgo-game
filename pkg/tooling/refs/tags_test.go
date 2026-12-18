package refs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestPlanRenameTagAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"tags.yaml": `# Project gameplay tags
version: 1
tags:
  - name: status.debuff.poison
    description: Deals damage over time
  - name: status.debuff.stun
  - name: ability.fire
`,
		"data/items.yaml": `version: 1
items:
  - id: vial
    tags: [status.debuff.poison, ability.fire]
`,
		"data/board.yaml": `version: 1
card_size:
  w: 63
  h: 88
slots:
  - id: afflictions
    rect: {x: 0, y: 0, w: 100, h: 100}
    layout:
      stack: {}
    accepts:
      - status.debuff
      - status.debuff.poison
`,
		"data/cues.yaml": `version: 1
cues:
  - tag: status.debuff.poison
    whileActive: true
    animation: poison_loop
`,
		"data/stats.yaml": `version: 1
stats:
  - name: hp
    base: 100
effects:
  - name: venom
    kind: timed
    steps: 30
    grantTags: [status.debuff.poison]
    immuneTo: [status.debuff.stun]
    modifiers:
      - stat: hp
        op: add
        value: -2
`,
		"data/filter.query.yaml": `all:
  - status.debuff
  - any:
      - status.debuff.poison
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Rename leaf tag status.debuff.poison -> status.debuff.venom.
	plan, err := refs.PlanRenameTag(os.DirFS(dir), "status.debuff.poison", "status.debuff.venom")
	if err != nil {
		t.Fatalf("PlanRenameTag: %v", err)
	}
	if len(plan.UpdatedTags) != 6 || len(plan.Writes) != 6 {
		t.Fatalf("updated %d tags across %d files, want 6 across 6", len(plan.UpdatedTags), len(plan.Writes))
	}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	tagsData, err := os.ReadFile(filepath.Join(dir, "tags.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tagsData), "# Project gameplay tags") || !strings.Contains(string(tagsData), "name: status.debuff.venom") || strings.Contains(string(tagsData), "status.debuff.poison") {
		t.Fatalf("tags.yaml not rewritten cleanly:\n%s", tagsData)
	}
	itemsData, err := os.ReadFile(filepath.Join(dir, "data/items.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(itemsData), "tags: [status.debuff.venom, ability.fire]") {
		t.Fatalf("items.yaml unexpected:\n%s", itemsData)
	}

	// Rename parent prefix status.debuff -> status.ailment across all descendants.
	plan2, err := refs.PlanRenameTag(os.DirFS(dir), "status.debuff", "status.ailment")
	if err != nil {
		t.Fatalf("PlanRenameTag parent prefix: %v", err)
	}
	if err := plan2.Apply(dir); err != nil {
		t.Fatalf("Apply parent prefix: %v", err)
	}
	queryData, err := os.ReadFile(filepath.Join(dir, "data/filter.query.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(queryData), "- status.ailment\n") || !strings.Contains(string(queryData), "- status.ailment.venom\n") {
		t.Fatalf("filter.query.yaml unexpected:\n%s", queryData)
	}
}

func TestPlanRenameTagRejectsCollisionAndInvalidNames(t *testing.T) {
	fsys := fstest.MapFS{
		"tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: status.debuff.poison\n  - name: status.debuff.venom\n")},
	}
	if _, err := refs.PlanRenameTag(fsys, "status.debuff.poison", "status.debuff.venom"); err == nil {
		t.Fatal("expected collision error")
	}
	if _, err := refs.PlanRenameTag(fsys, "bad..name", "status.ok"); err == nil {
		t.Fatal("expected invalid from tag error")
	}
	if _, err := refs.PlanRenameTag(fsys, "status.debuff.poison", "status.debuff.poison"); err == nil {
		t.Fatal("expected no-op error")
	}
	if _, err := refs.PlanRenameTag(fsys, "status.missing", "status.other"); err == nil {
		t.Fatal("expected not-found error")
	}

	// Cross-file registry collision within the same project is refused.
	multiReg := fstest.MapFS{
		"a.tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: status.debuff.poison\n")},
		"b.tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: status.debuff.venom\n")},
	}
	if _, err := refs.PlanRenameTag(multiReg, "status.debuff.poison", "status.debuff.venom"); err == nil {
		t.Fatal("expected cross-file collision error")
	}

	// Descendant rename exceeding MaxNameLength is refused.
	longPrefix := strings.Repeat("a", 250)
	tooLong := fstest.MapFS{
		"tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: s.childname\n")},
	}
	if _, err := refs.PlanRenameTag(tooLong, "s", longPrefix); err == nil {
		t.Fatal("expected error when renamed descendant exceeds MaxNameLength")
	}
}

func TestPlanRenameTagIncludesDataTableItemsCuesAndPreservesSiblings(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"icons/potion.png": "png",
		"sfx/hit.wav":      "wav",
		"tags.yaml": `version: 1
tags:
  - name: status.debuff.poison
  - name: status.debuff-alt
  - name: status.debuffed
`,
		// Inventory catalog with an existing icon path (scanned as KindDataTable by refs).
		"data/items.yaml": `version: 1
items:
  - id: vial
    icon: icons/potion.png
    tags: [status.debuff.poison, status.debuff-alt, status.debuffed]
`,
		// Cue file with an existing sound file path (scanned as KindDataTable by refs).
		"data/cues.yaml": `version: 1
cues:
  - tag: status.debuff.poison
    once: true
    sound:
      file: sfx/hit.wav
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plan, err := refs.PlanRenameTag(os.DirFS(dir), "status.debuff", "status.ailment")
	if err != nil {
		t.Fatalf("PlanRenameTag: %v", err)
	}
	if len(plan.UpdatedTags) != 3 || len(plan.Writes) != 3 {
		t.Fatalf("updated %d tags across %d files, want 3 across 3 (tags.yaml, items.yaml, cues.yaml)", len(plan.UpdatedTags), len(plan.Writes))
	}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	itemsData, err := os.ReadFile(filepath.Join(dir, "data/items.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wantTags := "tags: [status.ailment.poison, status.debuff-alt, status.debuffed]"
	if !strings.Contains(string(itemsData), wantTags) {
		t.Fatalf("items.yaml tags = %s, want %q", itemsData, wantTags)
	}
	cuesData, err := os.ReadFile(filepath.Join(dir, "data/cues.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cuesData), "tag: status.ailment.poison") {
		t.Fatalf("cues.yaml not rewritten:\n%s", cuesData)
	}
}

func TestPlanRenameTagInStatsV2AndAbilitiesV2(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"tags.yaml": `version: 1
tags:
  - name: status.debuff.poison
  - name: status.debuff.stun
  - name: ability.spell
`,
		"data/stats.yaml": `version: 2
stats:
  - name: hp
    base: 100
effects:
  - name: poison
    kind: timed
    steps: 10
    period: 5
    tags: [status.debuff.poison]
    grantTags: [status.debuff.poison]
    require:
      none: [status.debuff.stun]
    ongoing:
      none: [status.debuff.stun]
    immuneTo:
      any: [status.debuff.poison]
    modifiers:
      - stat: hp
        op: add
        value: -2
`,
		"data/abilities.yaml": `version: 2
abilities:
  - id: bolt
    tags: [ability.spell]
    requires:
      none: [status.debuff.poison]
    blockedBy:
      any: [status.debuff.stun]
    cancels:
      any: [ability.spell]
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plan, err := refs.PlanRenameTag(os.DirFS(dir), "status.debuff", "status.ailment")
	if err != nil {
		t.Fatalf("PlanRenameTag: %v", err)
	}
	if len(plan.Writes) != 3 {
		t.Fatalf("writes = %d, want 3 (tags.yaml, stats.yaml, abilities.yaml)", len(plan.Writes))
	}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	statsOut, _ := os.ReadFile(filepath.Join(dir, "data/stats.yaml"))
	if strings.Contains(string(statsOut), "status.debuff") || !strings.Contains(string(statsOut), "status.ailment.poison") || !strings.Contains(string(statsOut), "status.ailment.stun") {
		t.Fatalf("stats.yaml not fully renamed:\n%s", statsOut)
	}
	abilOut, _ := os.ReadFile(filepath.Join(dir, "data/abilities.yaml"))
	if strings.Contains(string(abilOut), "status.debuff") || !strings.Contains(string(abilOut), "status.ailment.poison") || !strings.Contains(string(abilOut), "status.ailment.stun") {
		t.Fatalf("abilities.yaml not fully renamed:\n%s", abilOut)
	}
}

func TestPlanRenameCueTagsInStatsAbilitiesAndCues(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"tags.yaml": `version: 1
tags:
  - name: cue.hit.fire
  - name: cue.status.burning
`,
		"data/cues.yaml": `version: 1
cues:
  - tag: cue.hit.fire
    once: true
    animation: hit
  - tag: cue.status.burning
    whileActive: true
    animation: burn
`,
		"data/stats.yaml": `version: 2
stats:
  - name: hp
    base: 100
effects:
  - name: burn
    kind: timed
    steps: 4
    cue: cue.status.burning
`,
		"data/abilities.yaml": `version: 2
abilities:
  - id: fireball
    cues: [cue.hit.fire]
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plan, err := refs.PlanRenameTag(os.DirFS(dir), "cue.hit.fire", "cue.impact.flame")
	if err != nil {
		t.Fatalf("PlanRenameTag fire: %v", err)
	}
	if len(plan.Writes) != 3 {
		t.Fatalf("writes = %d, want 3 (tags.yaml, cues.yaml, abilities.yaml)", len(plan.Writes))
	}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply fire: %v", err)
	}

	plan2, err := refs.PlanRenameTag(os.DirFS(dir), "cue.status.burning", "cue.status.ignite")
	if err != nil {
		t.Fatalf("PlanRenameTag burning: %v", err)
	}
	if len(plan2.Writes) != 3 {
		t.Fatalf("writes = %d, want 3 (tags.yaml, cues.yaml, stats.yaml)", len(plan2.Writes))
	}
	if err := plan2.Apply(dir); err != nil {
		t.Fatalf("Apply burning: %v", err)
	}

	abilOut, _ := os.ReadFile(filepath.Join(dir, "data/abilities.yaml"))
	if !strings.Contains(string(abilOut), "cues: [cue.impact.flame]") {
		t.Fatalf("abilities.yaml not rewritten:\n%s", abilOut)
	}
	statsOut, _ := os.ReadFile(filepath.Join(dir, "data/stats.yaml"))
	if !strings.Contains(string(statsOut), "cue: cue.status.ignite") {
		t.Fatalf("stats.yaml not rewritten:\n%s", statsOut)
	}
}
