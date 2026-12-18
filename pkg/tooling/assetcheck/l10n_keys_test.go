package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckReportsMissingGoAndSceneLocalizationKeys(t *testing.T) {
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte(`version: 1
locale: en
strings:
  hud.score: "Score: {score}"
  npc.sign: Town Square
plurals:
  coins:
    one: "{count} coin"
    other: "{count} coins"
`)},
		"hud.go": {Data: []byte(`package main

import "github.com/nsgo-dev/nsgo-game/pkg/l10n"

func draw(loc *l10n.Localizer) {
	_ = loc.T("hud.score", l10n.Param("score", 10))
	_ = loc.T("hud.scroe")
	_ = loc.Plural("coins", 2)
	_ = loc.Plural("gems", 2)
}
`)},
		"scenes/town.scene.yaml": {Data: []byte(`version: 2
name: town
virtualWidth: 640
virtualHeight: 360
layers:
  - name: world
    objects:
      - id: sign
        components:
          interactable:
            titleKey: npc.sign
            promptKey: npc.missing
`)},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("expected missing localization key problems, got none")
	}

	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		`hud.go:7: localization key "hud.scroe"`,
		`hud.go:9: localization key "gems"`,
		`scenes/town.scene.yaml:12: localization key "npc.missing"`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, `"hud.score"`) || strings.Contains(joined, `"coins"`) || strings.Contains(joined, `"npc.sign"`) {
		t.Errorf("defined keys reported as missing:\n%s", joined)
	}
}

func TestCheckSkipsGoL10nKeysWithoutStringTables(t *testing.T) {
	fsys := fstest.MapFS{
		"hud.go": {Data: []byte(`package main

import "github.com/nsgo-dev/nsgo-game/pkg/l10n"

func draw(cat *l10n.Catalog) {
	_ = cat.T("en", "inline.key")
}
`)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected no problems without YAML string tables, got: %v", rep.Problems)
	}
}
