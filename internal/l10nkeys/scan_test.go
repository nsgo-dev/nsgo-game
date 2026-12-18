package l10nkeys_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/l10nkeys"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

func TestScanAllSourcesMissingAndUnused(t *testing.T) {
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte(`version: 1
locale: en
strings:
  hud.score: "Score: {score}"
  item.sword: Iron Sword
  quest.req: "Requires {@item.sword}"
  menu.play: Play
  cutscene.intro: Welcome!
  npc.sign.title: Town Square
  item.potion.name: Potion
  obsolete.unused: Never used anywhere
plurals:
  coins:
    one: "{count} coin"
    other: "{count} coins"
`)},
		"main.go": {Data: []byte(`package main

import (
	"time"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

type Item struct {
	ID   string ` + "`table:\"id,key\"`" + `
	Name string ` + "`table:\"name,textkey\"`" + `
}

type game struct {
	loc *l10n.Localizer
	cat *l10n.Catalog
}

func (g *game) draw(now time.Time) {
	_ = now.Format("2006-01-02")
	_ = g.loc.T("hud.score", l10n.Param("score", 10))
	_ = g.loc.T("hud.scroe")
	_ = g.loc.Plural("coins", 3)
	_ = g.cat.T("en", "quest.req")
	_ = g.loc.Format("missing.fmt")
}
`)},
		"main_test.go": {Data: []byte(`package main

func TestFake() {
	_ = T("only.in.test")
}
`)},
		"screens/title.screen.yaml": {Data: []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: play
    type: button
    textKey: menu.play
  - id: bad
    type: label
    textKey: screen.missing
`)},
		"cutscenes/intro.cutscene.yaml": {Data: []byte(`version: 2
kind: timeline
scene: scenes/town.scene.yaml
length: 5s
tracks:
  - kind: dialogue
    clips:
      - start: 0s
        duration: 2s
        line: cutscene.intro
      - start: 2s
        duration: 2s
        line: cutscene.missing
`)},
		"scenes/town.scene.yaml": {Data: []byte(`version: 2
name: town
layers:
  - name: world
    objects:
      - id: sign
        components:
          interactable:
            titleKey: npc.sign.title
            promptKey: scene.missing
`)},
		"data/items.yaml": {Data: []byte(`version: 1
rows:
  - id: potion
    name: item.potion.name
  - id: broken
    name: item.missing.name
`)},
	}

	rep, err := l10nkeys.Scan(fsys, l10nkeys.Options{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	// Verify missing keys include every missing source with exact files & lines,
	// and exclude time.Format ("2006-01-02") and *_test.go ("only.in.test").
	gotMissing := make([]string, 0, len(rep.Missing))
	for _, m := range rep.Missing {
		gotMissing = append(gotMissing, m.Key+"@"+m.File)
	}
	wantMissing := []string{
		"cutscene.missing@cutscenes/intro.cutscene.yaml",
		"item.missing.name@data/items.yaml",
		"hud.scroe@main.go",
		"missing.fmt@main.go",
		"scene.missing@scenes/town.scene.yaml",
		"screen.missing@screens/title.screen.yaml",
	}
	if !slices.Equal(gotMissing, wantMissing) {
		t.Fatalf("Missing =\n  %v\nwant:\n  %v", gotMissing, wantMissing)
	}

	// Verify "hud.scroe" is reported on line 21 of main.go.
	for _, m := range rep.Missing {
		if m.Key == "hud.scroe" && m.Line != 21 {
			t.Errorf("hud.scroe line = %d, want 21", m.Line)
		}
	}

	// Verify unused keys: obsolete.unused is unused, while item.sword is REACHABLE
	// via {@item.sword} from quest.req and must NOT be reported unused!
	gotUnused := make([]string, 0, len(rep.Unused))
	for _, u := range rep.Unused {
		gotUnused = append(gotUnused, u.Key)
	}
	wantUnused := []string{"obsolete.unused"}
	if !slices.Equal(gotUnused, wantUnused) {
		t.Fatalf("Unused = %v, want %v", gotUnused, wantUnused)
	}
}

func TestScanWithExplicitDataTableRegistry(t *testing.T) {
	type Item struct {
		ID   string   `table:"id,key"`
		Name string   `table:"name,textkey"`
		Tags []string `table:"tags,textkey"`
	}
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[Item](reg, "data/items.yaml"); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte("version: 1\nlocale: en\nstrings:\n  item.a: A\n")},
		"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: a\n    name: item.a\n    tags:\n      - tag.missing\n")},
	}
	rep, err := l10nkeys.Scan(fsys, l10nkeys.Options{DataTables: reg})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rep.Missing) != 1 || rep.Missing[0].Key != "tag.missing" || rep.Missing[0].Kind != l10nkeys.KindDataTable {
		t.Fatalf("Missing = %+v, want [tag.missing (datatable)]", rep.Missing)
	}
}

func TestScanShadowedIdentifiersNestedBranchRefsAndCycles(t *testing.T) {
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte(`version: 1
locale: en
strings:
  hud.title: "{g, select, female {{@title.queen}} other {{@title.ruler}}}"
  title.queen: Queen
  title.ruler: Ruler
  literal.esc: "Example: {{@not.a.ref}}"
  not.a.ref: Unused despite escaped brace
  chain.a: "A {@chain.b}"
  chain.b: "B"
  chained.call: OK
  cat.call: CatOK
`)},
		// Cross-locale ref back from chain.b -> chain.a creates a cycle in the
		// merged reachability graph while each individual table stays acyclic.
		"locales/ja.yaml": {Data: []byte(`version: 1
locale: ja
strings:
  chain.a: "A"
  chain.b: "B {@chain.a}"
`)},
		"game.go": {Data: []byte(`package main

import (
	"time"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

func draw(t *l10n.Localizer, cat *l10n.Catalog) {
	const dynConst = "ignored.const"
	dynVar := "ignored.var"
	_ = t.T("hud.title")
	_ = t.T("chain.a")
	_ = t.T("literal.esc")
	_ = t.T(dynConst)
	_ = t.T(dynVar)
	_ = l10n.NewLocalizer(nil, cat).T("chained.call")
	_ = t.Catalog().T("en", "cat.call")
	{
		t := time.Now()
		_ = t.Format("15:04:05")
	}
}

func formatDate(t time.Time) string {
	return t.Format("2006-01-02")
}
`)},
	}

	rep, err := l10nkeys.Scan(fsys, l10nkeys.Options{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rep.Missing) != 0 {
		t.Fatalf("expected 0 missing keys (shadowed time.Format and non-literal vars ignored), got %+v", rep.Missing)
	}
	// title.queen and title.ruler are reachable inside nested select branches ({{@title.queen}}),
	// chain.b is reachable via cyclic cross-locale refs (must terminate!),
	// and not.a.ref is escaped ({{@not.a.ref}}) so it must remain unused.
	var unused []string
	for _, u := range rep.Unused {
		unused = append(unused, u.Key)
	}
	if !slices.Equal(unused, []string{"not.a.ref"}) {
		t.Fatalf("Unused = %v, want [not.a.ref]", unused)
	}
}
