package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckGameplayTagsAcrossFormats(t *testing.T) {
	const validRegistry = `version: 1
tags:
  - name: card.spell.fire
  - name: cue.hit.fire
  - name: item.consumable.healing
  - name: status.debuff.poison
  - name: status.debuff.stun
  - name: status.immune.stun
`

	t.Run("declared tags and implied parents pass across all YAML formats", func(t *testing.T) {
		fsys := fstest.MapFS{
			"tags.yaml": {Data: []byte(validRegistry)},
			"data/items.yaml": {Data: []byte(`version: 1
items:
  - id: potion
    tags: [item.consumable.healing, item.consumable]
`)},
			"data/board.yaml": {Data: []byte(`version: 1
card_size:
  w: 63
  h: 88
slots:
  - id: spells
    rect: {x: 0, y: 0, w: 200, h: 100}
    layout:
      stack: {}
    accepts:
      - card.spell
`)},
			"data/cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.hit.fire
    once: true
    animation: hit
`)},
			"data/stats.yaml": {Data: []byte(`version: 1
stats:
  - name: hp
    base: 100
effects:
  - name: poison
    kind: timed
    steps: 60
    grantTags:
      - status.debuff.poison
    immuneTo:
      - status.immune.stun
    modifiers:
      - stat: hp
        op: add
        value: -1
`)},
			"data/filter.query.yaml": {Data: []byte(`all:
  - status.debuff
  - any:
      - card.spell.fire
none:
  - status.immune
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems: %+v", rep.Problems)
		}
		if rep.Tags != 1 {
			t.Fatalf("rep.Tags = %d, want 1", rep.Tags)
		}
	})

	t.Run("undeclared tag in inventory catalog reports file, line, field path and suggestion", func(t *testing.T) {
		itemsYAML := `version: 1
items:
  - id: elixir
    tags:
      - item.consumable.healing
      - poisoned
`
		fsys := fstest.MapFS{
			"tags.yaml":       {Data: []byte(validRegistry)},
			"data/items.yaml": {Data: []byte(itemsYAML)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("Problems = %+v, want 1", rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "data/items.yaml" || p.Line != 6 {
			t.Errorf("location = %s:%d, want data/items.yaml:6", p.File, p.Line)
		}
		if !strings.Contains(p.Message, "items[0].tags[1]") {
			t.Errorf("message %q lacks loaderr path items[0].tags[1]", p.Message)
		}
		if !strings.Contains(p.Message, `did you mean "status.debuff.poison"`) {
			t.Errorf("message %q lacks nearest-name suggestion", p.Message)
		}
	})

	t.Run("game.yaml tags.file locates registry outside root", func(t *testing.T) {
		gameYAML := `version: 2
name: Tag Game
id: dev.example.taggame
appVersion: 0.1.0
window:
  width: 640
  height: 360
tags:
  file: config/mytags.yaml
`
		itemsYAML := "version: 1\nitems:\n  - id: bomb\n    tags: [status.debuff.stunn]\n"
		fsys := fstest.MapFS{
			"game.yaml":          {Data: []byte(gameYAML)},
			"config/mytags.yaml": {Data: []byte(validRegistry)},
			"data/items.yaml":    {Data: []byte(itemsYAML)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("Problems = %+v, want 1", rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "data/items.yaml" || p.Line != 4 || !strings.Contains(p.Message, "status.debuff.stun") {
			t.Errorf("problem = %+v, want data/items.yaml:4 suggesting status.debuff.stun", p)
		}
	})

	t.Run("inventory catalog without tag registry still passes", func(t *testing.T) {
		fsys := fstest.MapFS{
			"data/items.yaml": {Data: []byte("version: 1\nitems:\n  - id: apple\n    tags: [anything]\n")},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems without tags.yaml: %+v", rep.Problems)
		}
	})

	t.Run("malformed tags.yaml reports file and line", func(t *testing.T) {
		fsys := fstest.MapFS{
			"tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: status\n    extra: true\n")},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "tags.yaml" || rep.Problems[0].Line != 4 {
			t.Fatalf("Problems = %+v, want tags.yaml:4", rep.Problems)
		}
	})
	t.Run("stats v2 and ability v2 tags and queries are checked", func(t *testing.T) {
		fsys := fstest.MapFS{
			"tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: status.debuff.poison\n  - name: status.debuff.stun\n  - name: ability.spell\n")},
			"data/stats.yaml": {Data: []byte(`version: 2
stats:
  - name: hp
    base: 100
effects:
  - name: poison
    kind: timed
    steps: 10
    period: 5
    grantTags: [status.debuff.poison]
    require:
      none: [status.debuff.stunn]
    immuneTo:
      any: [status.debuff]
    modifiers:
      - stat: hp
        op: add
        value: -2
`)},
			"data/abilities.yaml": {Data: []byte(`version: 2
abilities:
  - id: bolt
    tags: [ability.spell]
    blockedBy:
      any: [status.debuff.stunn]
    cancels:
      any: [ability.spell]
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 2 {
			t.Fatalf("got %d problems, want 2: %+v", len(rep.Problems), rep.Problems)
		}
		for _, p := range rep.Problems {
			if !strings.Contains(p.Message, "status.debuff.stun") {
				t.Errorf("problem %+v missing suggestion status.debuff.stun", p)
			}
		}
	})

	t.Run("undeclared smart_object tag in scene reports line and suggestion", func(t *testing.T) {
		fsys := fstest.MapFS{
			"tags.yaml": {Data: []byte("version: 1\ntags:\n  - name: activity.rest.sit\n")},
			"scenes/town.scene.yaml": {Data: []byte(`version: 1
layers:
  - name: world
    objects:
      - id: bench
        components:
          smart_object:
            version: 1
            tags:
              - activity.rest
            slots:
              - id: left
                tags:
                  - activity.rest.sitt
                behavior: sit
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("Problems = %+v, want 1 undeclared smart_object slot tag problem", rep.Problems)
		}
		pr := rep.Problems[0]
		if pr.File != "scenes/town.scene.yaml" || pr.Line != 14 {
			t.Fatalf("problem location = %s:%d, want scenes/town.scene.yaml:14 (%s)", pr.File, pr.Line, pr.Message)
		}
		if !strings.Contains(pr.Message, "activity.rest.sitt") || !strings.Contains(pr.Message, "activity.rest.sit") {
			t.Fatalf("problem message = %q, want typo and suggestion", pr.Message)
		}
	})
}
