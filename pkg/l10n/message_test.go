package l10n_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCatalogFormatTwoInlinePluralsAndExactMatches(t *testing.T) {
	cat := l10n.NewCatalog("en")
	enYAML := []byte(`version: 1
locale: en
strings:
  loot.found: "{player} found {coins, plural, =0 {no coins} one {# coin} other {# coins}} and {gems, plural, =0 {no gems} one {# gem} other {# gems}}"
  mail.inbox: "{count, plural, =0 {No mail} one {# letter} other {# letters}}"
  party.guests: "{count, plural, offset:1 =0 {Nobody came} =1 {{host} came alone} one {{host} and # other} other {{host} and # others}}"
`)
	ruYAML := []byte(`version: 1
locale: ru
strings:
  mail.inbox: "{count, plural, =0 {Нет писем} one {# письмо} few {# письма} many {# писем} other {# писем}}"
`)
	arYAML := []byte(`version: 1
locale: ar
strings:
  mail.inbox: "{count, plural, zero {لا رسائل} one {رسالة واحدة} two {رسالتان} few {# رسائل} many {# رسالة} other {# رسالة}}"
`)
	jaYAML := []byte(`version: 1
locale: ja
strings:
  loot.found: "{player}はコイン{coins}枚と宝石{gems}個を見つけた"
`)
	for _, raw := range [][]byte{enYAML, ruYAML, arYAML, jaYAML} {
		if err := cat.LoadYAML(raw); err != nil {
			t.Fatalf("LoadYAML: %v", err)
		}
	}

	cases := []struct {
		locale, key string
		args        []l10n.Arg
		want        string
	}{
		{
			"en", "loot.found",
			[]l10n.Arg{l10n.Param("player", "Ada"), l10n.Param("coins", 0), l10n.Param("gems", 0)},
			"Ada found no coins and no gems",
		},
		{
			"en", "loot.found",
			[]l10n.Arg{l10n.Param("player", "Ada"), l10n.Param("coins", 1), l10n.Param("gems", 3)},
			"Ada found 1 coin and 3 gems",
		},
		{
			"en", "loot.found",
			[]l10n.Arg{l10n.Param("player", "Ada"), l10n.Param("coins", 1200), l10n.Param("gems", 1)},
			"Ada found 1,200 coins and 1 gem",
		},
		{
			"ja", "loot.found",
			[]l10n.Arg{l10n.Param("player", "アリス"), l10n.Param("coins", 5), l10n.Param("gems", 2)},
			"アリスはコイン5枚と宝石2個を見つけた",
		},
		{"en", "mail.inbox", []l10n.Arg{l10n.Param("count", 0)}, "No mail"},
		{"en", "mail.inbox", []l10n.Arg{l10n.Param("count", 1)}, "1 letter"},
		{"en", "mail.inbox", []l10n.Arg{l10n.Param("count", 4)}, "4 letters"},
		{"ru", "mail.inbox", []l10n.Arg{l10n.Param("count", 0)}, "Нет писем"},
		{"ru", "mail.inbox", []l10n.Arg{l10n.Param("count", 1)}, "1 письмо"},
		{"ru", "mail.inbox", []l10n.Arg{l10n.Param("count", 2)}, "2 письма"},
		{"ru", "mail.inbox", []l10n.Arg{l10n.Param("count", 5)}, "5 писем"},
		{"ru", "mail.inbox", []l10n.Arg{l10n.Param("count", 21)}, "21 письмо"},
		{"ar", "mail.inbox", []l10n.Arg{l10n.Param("count", 0)}, "لا رسائل"},
		{"ar", "mail.inbox", []l10n.Arg{l10n.Param("count", 1)}, "رسالة واحدة"},
		{"ar", "mail.inbox", []l10n.Arg{l10n.Param("count", 2)}, "رسالتان"},
		{"ar", "mail.inbox", []l10n.Arg{l10n.Param("count", 5)}, "٥ رسائل"},
		{"ar", "mail.inbox", []l10n.Arg{l10n.Param("count", 15)}, "١٥ رسالة"},
		{"en", "party.guests", []l10n.Arg{l10n.Param("host", "Ada"), l10n.Param("count", 0)}, "Nobody came"},
		{"en", "party.guests", []l10n.Arg{l10n.Param("host", "Ada"), l10n.Param("count", 1)}, "Ada came alone"},
		{"en", "party.guests", []l10n.Arg{l10n.Param("host", "Ada"), l10n.Param("count", 2)}, "Ada and 1 other"},
		{"en", "party.guests", []l10n.Arg{l10n.Param("host", "Ada"), l10n.Param("count", 5)}, "Ada and 4 others"},
	}

	for _, tc := range cases {
		if got := cat.Format(tc.locale, tc.key, tc.args...); got != tc.want {
			t.Errorf("Format(%q, %q, %v) = %q, want %q", tc.locale, tc.key, tc.args, got, tc.want)
		}
		if got := cat.T(tc.locale, tc.key, tc.args...); got != tc.want {
			t.Errorf("T(%q, %q, %v) = %q, want %q", tc.locale, tc.key, tc.args, got, tc.want)
		}
	}

	// Catalog.Plural also evaluates inline plural templates when count is passed.
	if got := cat.Plural("en", "mail.inbox", 0); got != "No mail" {
		t.Errorf("Plural(mail.inbox, 0) = %q, want No mail", got)
	}
	if got := cat.Plural("en", "mail.inbox", 1); got != "1 letter" {
		t.Errorf("Plural(mail.inbox, 1) = %q, want 1 letter", got)
	}

	// LatinDigits affects '#' formatting in native-digit locales.
	cat.SetLatinDigits(true)
	if got := cat.Format("ar", "mail.inbox", l10n.Param("count", 5)); got != "5 رسائل" {
		t.Errorf("ar mail.inbox with LatinDigits = %q, want %q", got, "5 رسائل")
	}
}

func TestCatalogFormatSelectAndNestedPluralInsideSelect(t *testing.T) {
	cat := l10n.NewCatalog("en")
	enYAML := []byte(`version: 1
locale: en
strings:
  team.join: "{g, select, female {{name} joined her team} male {{name} joined his team} other {{name} joined their team}}"
  quest.reward: "{g, select, female {{name} found {n, plural, =0 {no gems} one {# gem} other {# gems}} for her pack} male {{name} found {n, plural, =0 {no gems} one {# gem} other {# gems}} for his pack} other {{name} found {n, plural, =0 {no gems} one {# gem} other {# gems}} for their pack}}"
  party.arrived: "{n, plural, =0 {Nobody arrived} other {{g, select, female {She brought # allies} male {He brought # allies} other {They brought # allies}}}}"
  styled.nested: "{g, select, female {She won {gold, number} gold} male {He won {gold, number} gold} other {They won {gold, number} gold}}"
plurals:
  top.loot:
    one: "{g, select, female {She} male {He} other {They}} picked up {count} coin and {gems, plural, =0 {no gems} one {# gem} other {# gems}}"
    other: "{g, select, female {She} male {He} other {They}} picked up {count} coins and {gems, plural, =0 {no gems} one {# gem} other {# gems}}"
`)
	if err := cat.LoadYAML(enYAML); err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}

	cases := []struct {
		key  string
		args []l10n.Arg
		want string
	}{
		{"team.join", []l10n.Arg{l10n.Param("g", "female"), l10n.Param("name", "Ada")}, "Ada joined her team"},
		{"team.join", []l10n.Arg{l10n.Param("g", "male"), l10n.Param("name", "Bram")}, "Bram joined his team"},
		{"team.join", []l10n.Arg{l10n.Param("g", "nonbinary"), l10n.Param("name", "Sam")}, "Sam joined their team"},
		{"team.join", []l10n.Arg{l10n.Param("name", "Sam")}, "Sam joined their team"},

		// Plural nested inside select.
		{"quest.reward", []l10n.Arg{l10n.Param("g", "female"), l10n.Param("name", "Ada"), l10n.Param("n", 0)}, "Ada found no gems for her pack"},
		{"quest.reward", []l10n.Arg{l10n.Param("g", "female"), l10n.Param("name", "Ada"), l10n.Param("n", 1)}, "Ada found 1 gem for her pack"},
		{"quest.reward", []l10n.Arg{l10n.Param("g", "male"), l10n.Param("name", "Bram"), l10n.Param("n", 4)}, "Bram found 4 gems for his pack"},
		{"quest.reward", []l10n.Arg{l10n.Param("g", "other"), l10n.Param("name", "Sam"), l10n.Param("n", 2)}, "Sam found 2 gems for their pack"},

		// Select nested inside plural: '#' still refers to the enclosing plural count.
		{"party.arrived", []l10n.Arg{l10n.Param("n", 0), l10n.Param("g", "female")}, "Nobody arrived"},
		{"party.arrived", []l10n.Arg{l10n.Param("n", 3), l10n.Param("g", "female")}, "She brought 3 allies"},
		{"party.arrived", []l10n.Arg{l10n.Param("n", 3), l10n.Param("g", "male")}, "He brought 3 allies"},
		{"party.arrived", []l10n.Arg{l10n.Param("n", 3)}, "They brought 3 allies"},

		// Styled placeholder inside select branch.
		{"styled.nested", []l10n.Arg{l10n.Param("g", "female"), l10n.Param("gold", 12345)}, "She won 12,345 gold"},
	}

	for _, tc := range cases {
		if got := cat.Format("en", tc.key, tc.args...); got != tc.want {
			t.Errorf("Format(en, %q, %v) = %q, want %q", tc.key, tc.args, got, tc.want)
		}
	}

	// Top-level plural form containing both select and a second inline plural.
	if got := cat.Plural("en", "top.loot", 1, l10n.Param("g", "female"), l10n.Param("gems", 2)); got != "She picked up 1 coin and 2 gems" {
		t.Errorf("Plural(top.loot, 1) = %q", got)
	}
	if got := cat.Format("en", "top.loot", l10n.Param("count", 5), l10n.Param("g", "male"), l10n.Param("gems", 0)); got != "He picked up 5 coins and no gems" {
		t.Errorf("Format(top.loot, count=5) = %q", got)
	}
}

func TestCatalogFormatKeyReferencesAndCycles(t *testing.T) {
	cat := l10n.NewCatalog("en")
	enYAML := []byte(`version: 1
locale: en
strings:
  item.sword.name: Iron Sword
  item.shield.name: Oak Shield
  quest.req: "Requires {@item.sword.name}"
  quest.dual: "Equip {@item.sword.name} and {@item.sword.name} or {@item.shield.name}"
  title.role: "{g, select, female {Heroine} male {Hero} other {Champion}}"
  welcome: "Welcome, {@title.role} {name}!"
  loot.sword: "{n, plural, one {Found 1 {@item.sword.name}} other {Found # {@item.sword.name}s}}"
  missing.ref: "Needs {@item.unknown}"
`)
	zhYAML := []byte(`version: 1
locale: zh-Hans
strings:
  item.sword.name: 铁剑
  quest.req: "需要 {@item.sword.name}"
  quest.fallback_ref: "携带 {@item.shield.name}"
`)
	if err := cat.LoadYAML(enYAML); err != nil {
		t.Fatalf("LoadYAML en: %v", err)
	}
	if err := cat.LoadYAML(zhYAML); err != nil {
		t.Fatalf("LoadYAML zh-Hans: %v", err)
	}

	checks := []struct {
		locale, key string
		args        []l10n.Arg
		want        string
	}{
		{"en", "quest.req", nil, "Requires Iron Sword"},
		{"zh-Hans", "quest.req", nil, "需要 铁剑"},
		// Diamond reference (same key referenced twice) is valid, not a cycle.
		{"en", "quest.dual", nil, "Equip Iron Sword and Iron Sword or Oak Shield"},
		// Referenced key evaluated with outer args.
		{"en", "welcome", []l10n.Arg{l10n.Param("g", "female"), l10n.Param("name", "Ada")}, "Welcome, Heroine Ada!"},
		// Reference inside inline plural branch.
		{"en", "loot.sword", []l10n.Arg{l10n.Param("n", 3)}, "Found 3 Iron Swords"},
		// Reference falls back along BCP-47 chain when target isn't in zh-Hans yet.
		{"zh-Hans", "quest.fallback_ref", nil, "携带 Oak Shield"},
		// Missing referenced key stays visible as {@key}.
		{"en", "missing.ref", nil, "Needs {@item.unknown}"},
	}
	for _, tc := range checks {
		if got := cat.Format(tc.locale, tc.key, tc.args...); got != tc.want {
			t.Errorf("Format(%q, %q) = %q, want %q", tc.locale, tc.key, got, tc.want)
		}
	}

	// Self-cycle and mutual cycle are refused by ParseYAML.
	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "self cycle",
			yaml: "version: 1\nlocale: en\nstrings:\n  a: 'Loop {@a}'\n",
			want: "a -> a",
		},
		{
			name: "mutual cycle",
			yaml: "version: 1\nlocale: en\nstrings:\n  a: 'Go {@b}'\n  b: 'Back {@a}'\n",
			want: "a -> b -> a",
		},
		{
			name: "cycle through plural branch",
			yaml: "version: 1\nlocale: en\nstrings:\n  a: '{n, plural, one {{@b}} other {ok}}'\nplurals:\n  b:\n    other: '{@a}'\n",
			want: "a -> b -> a",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := l10n.ParseYAML([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("ParseYAML accepted %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	// Cycle introduced across two LoadYAML calls into the same locale is refused atomically.
	mergeCat := l10n.NewCatalog("en")
	if err := mergeCat.LoadYAML([]byte("version: 1\nlocale: en\nstrings:\n  a: '{@b}'\n")); err != nil {
		t.Fatalf("LoadYAML 1: %v", err)
	}
	if err := mergeCat.LoadYAML([]byte("version: 1\nlocale: en\nstrings:\n  b: '{@a}'\n")); err == nil {
		t.Fatal("LoadYAML 2 accepted cross-file cycle")
	} else if !strings.Contains(err.Error(), "a -> b -> a") {
		t.Fatalf("cross-file cycle error = %q, want a -> b -> a", err.Error())
	}
	if mergeCat.Has("en", "b") {
		t.Fatal("failed cyclic LoadYAML mutated catalog")
	}

	// Cycle in LoadJSON is refused atomically.
	jsonCat := l10n.NewCatalog("en")
	err := jsonCat.LoadJSON("en", []byte(`{"a": "{@b}", "b": "{@a}"}`))
	if err == nil {
		t.Fatal("LoadJSON accepted cycle")
	}
	if !strings.Contains(err.Error(), "a -> b -> a") {
		t.Fatalf("LoadJSON cycle error = %q, want a -> b -> a", err.Error())
	}
	if jsonCat.Has("en", "a") {
		t.Fatal("failed cyclic LoadJSON mutated catalog")
	}

	// Runtime cycle guard via Catalog.Set never infinite-loops and leaves the cyclic ref literal.
	setCat := l10n.NewCatalog("en")
	setCat.Set("en", "a", "A->{@b}")
	setCat.Set("en", "b", "B->{@a}")
	if got := setCat.Format("en", "a"); got != "A->B->{@a}" {
		t.Errorf("runtime cycle Format(a) = %q, want %q", got, "A->B->{@a}")
	}
}

func TestParseErrorsReportFileKeyLineAndColumn(t *testing.T) {
	yamlCases := []struct {
		name    string
		yaml    string
		field   string
		wantCol int
		wantSub string
	}{
		{
			name:    "unclosed brace",
			yaml:    "version: 1\nlocale: en\nstrings:\n  hud.msg: 'Hello {name'\n",
			field:   `strings["hud.msg"]`,
			wantCol: 7,
			wantSub: "unclosed",
		},
		{
			name:    "stray closing brace",
			yaml:    "version: 1\nlocale: en\nstrings:\n  hud.msg: 'Hello } world'\n",
			field:   `strings["hud.msg"]`,
			wantCol: 7,
			wantSub: "unexpected '}'",
		},
		{
			name:    "empty placeholder",
			yaml:    "version: 1\nlocale: en\nstrings:\n  hud.msg: 'Hi {}'\n",
			field:   `strings["hud.msg"]`,
			wantCol: 4,
			wantSub: "empty placeholder",
		},
		{
			name:    "missing other in plural",
			yaml:    "version: 1\nlocale: en\nstrings:\n  mail: 'You have {n, plural, =0 {none} one {# letter}}'\n",
			field:   "strings.mail",
			wantCol: 10,
			wantSub: `missing required "other" branch`,
		},
		{
			name:    "missing other in select",
			yaml:    "version: 1\nlocale: en\nstrings:\n  team: '{g, select, female {her} male {his}}'\n",
			field:   "strings.team",
			wantCol: 1,
			wantSub: `missing required "other" branch`,
		},
		{
			name:    "unknown plural selector",
			yaml:    "version: 1\nlocale: en\nstrings:\n  mail: '{n, plural, singular {#} other {#}}'\n",
			field:   "strings.mail",
			wantCol: 13,
			wantSub: `unknown plural selector "singular"`,
		},
		{
			name:    "duplicate select key",
			yaml:    "version: 1\nlocale: en\nstrings:\n  team: '{g, select, female {a} female {b} other {c}}'\n",
			field:   "strings.team",
			wantCol: 24,
			wantSub: `duplicate select key "female"`,
		},
		{
			name:    "empty key reference",
			yaml:    "version: 1\nlocale: en\nstrings:\n  req: 'Need {@}'\n",
			field:   "strings.req",
			wantCol: 6,
			wantSub: "empty key reference",
		},
		{
			name:    "utf8 column before syntax error",
			yaml:    "version: 1\nlocale: zh-Hans\nstrings:\n  mail: '得分：{n, plural, one {#}}'\n",
			field:   "strings.mail",
			wantCol: 4,
			wantSub: `missing required "other" branch`,
		},
		{
			name:    "broken plural form template",
			yaml:    "version: 1\nlocale: en\nplurals:\n  loot:\n    one: '{g, select, female {a}}'\n    other: ok\n",
			field:   "plurals.loot.one",
			wantCol: 1,
			wantSub: `missing required "other" branch`,
		},
	}

	for _, tc := range yamlCases {
		t.Run("YAML/"+tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := l10n.ParseYAML(data)
			e := loaderrtest.ExpectField(t, loaderr.WithFile(err, "locales/en.yaml"), "locales/en.yaml", data, tc.field)
			if e.Column <= 0 {
				t.Errorf("loaderr.Error.Column = %d, want > 0", e.Column)
			}
			var te *l10n.TemplateError
			if !errors.As(err, &te) {
				t.Fatalf("error %v does not wrap *l10n.TemplateError", err)
			}
			if te.Column != tc.wantCol {
				t.Errorf("TemplateError.Column = %d, want %d (err: %v)", te.Column, tc.wantCol, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}

	// LoadJSON also parses templates strictly and reports file, key, line, and column.
	jsonCases := []struct {
		name    string
		json    string
		field   string
		wantCol int
		wantSub string
	}{
		{
			name:    "unclosed brace in json",
			json:    `{"hud": {"msg": "Score: {score"}}`,
			field:   "hud.msg",
			wantCol: 8,
			wantSub: "unclosed",
		},
		{
			name:    "missing other in json plural",
			json:    `{"mail": "{n, plural, one {# letter}}"}`,
			field:   "mail",
			wantCol: 1,
			wantSub: `missing required "other" branch`,
		},
		{
			name:    "broken plural form in json",
			json:    `{"coins": {"one": "{g, select, female {a}}", "other": "{count} coins"}}`,
			field:   "coins.one",
			wantCol: 1,
			wantSub: `missing required "other" branch`,
		},
	}
	for _, tc := range jsonCases {
		t.Run("JSON/"+tc.name, func(t *testing.T) {
			data := loaderrtest.Indent(tc.json)
			cat := l10n.NewCatalog("en")
			err := cat.LoadJSON("en", data)
			e := loaderrtest.ExpectField(t, loaderr.WithFile(err, "locales/en.json"), "locales/en.json", data, tc.field)
			if e.Column <= 0 {
				t.Errorf("loaderr.Error.Column = %d, want > 0", e.Column)
			}
			var te *l10n.TemplateError
			if !errors.As(err, &te) {
				t.Fatalf("error %v does not wrap *l10n.TemplateError", err)
			}
			if te.Column != tc.wantCol {
				t.Errorf("TemplateError.Column = %d, want %d (err: %v)", te.Column, tc.wantCol, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}

	// Deep nesting beyond cap is refused cleanly.
	var deep strings.Builder
	for range 40 {
		deep.WriteString("{g, select, other {")
	}
	deep.WriteString("x")
	for range 40 {
		deep.WriteString("}}")
	}
	if err := l10n.ValidateTemplate(deep.String()); err == nil || !strings.Contains(err.Error(), "maximum depth") {
		t.Fatalf("ValidateTemplate(deep) = %v, want maximum depth error", err)
	}
}

func TestLocalizerFormatReactive(t *testing.T) {
	cat := l10n.NewCatalog("en")
	if err := cat.LoadYAML([]byte(`version: 1
locale: en
strings:
  item.sword: Iron Sword
  found: "{g, select, female {She} male {He} other {They}} found {n, plural, one {# {@item.sword}} other {# {@item.sword}s}}"
`)); err != nil {
		t.Fatal(err)
	}
	if err := cat.LoadYAML([]byte(`version: 1
locale: ja
strings:
  item.sword: 鉄の剣
  found: "{g, select, female {彼女} male {彼} other {彼ら}}は{@item.sword}を{n}本見つけた"
`)); err != nil {
		t.Fatal(err)
	}

	var loc *l10n.Localizer
	var seen []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loc = l10n.NewLocalizer(cx, cat)
		cx.Effect(func() {
			seen = append(seen, loc.Format("found", l10n.Param("g", "female"), l10n.Param("n", 2)))
		})
		return core.View{}
	})
	if len(seen) != 1 || seen[0] != "She found 2 Iron Swords" {
		t.Fatalf("initial seen = %v", seen)
	}
	app.Post(func() { loc.SetLocale("ja") })
	app.Settle()
	if len(seen) != 2 || seen[1] != "彼女は鉄の剣を2本見つけた" {
		t.Fatalf("after SetLocale(ja) seen = %v", seen)
	}
}

func TestMessageHelpersStripPseudoAndValidate(t *testing.T) {
	tmpl := "{g, select, female {{name} found {n, plural, =0 {no mail} one {# letter} other {# letters}}} other {{name} got {@item.box}}}"

	// StripPlaceholders keeps visible literal text across branches and drops markup/refs/placeholders.
	stripped := l10n.StripPlaceholders(tmpl)
	for _, want := range []string{"found", "no mail", "letter", "letters", "got"} {
		if !strings.Contains(stripped, want) {
			t.Errorf("StripPlaceholders = %q, missing %q", stripped, want)
		}
	}
	for _, unwanted := range []string{"select", "female", "plural", "other", "item.box", "#"} {
		if strings.Contains(stripped, unwanted) {
			t.Errorf("StripPlaceholders = %q, unexpectedly contains %q", stripped, unwanted)
		}
	}

	// PseudoLocale preserves ICU structure so the result still formats cleanly.
	pseudo := l10n.PseudoLocale(tmpl)
	if err := l10n.ValidateTemplate(pseudo); err != nil {
		t.Fatalf("PseudoLocale produced invalid template %q: %v", pseudo, err)
	}
	cat := l10n.NewCatalog("en")
	cat.Set("en", "item.box", "[bÖx]")
	cat.Set("en", "msg", pseudo)
	got := cat.Format("en", "msg", l10n.Param("g", "female"), l10n.Param("name", "Ada"), l10n.Param("n", 1))
	if got != "[Ada fÖÜnd 1 lËttËr]" {
		t.Errorf("formatted PseudoLocale = %q, want %q", got, "[Ada fÖÜnd 1 lËttËr]")
	}

	// ValidatePlaceholders accepts locale-appropriate plural branch differences and rejects missing/extra placeholders or select keys.
	en := "{g, select, female {{name} found {n, plural, =0 {no gems} one {# gem} other {# gems}}} male {{name} found {n, plural, =0 {no gems} one {# gem} other {# gems}}} other {{name} found {n, plural, =0 {no gems} one {# gem} other {# gems}}}}"
	ja := "{g, select, female {{name}は宝石を{n}個見つけた} male {{name}は宝石を{n}個見つけた} other {{name}は宝石を{n}個見つけた}}"
	if err := l10n.ValidatePlaceholders(en, ja); err != nil {
		t.Errorf("ValidatePlaceholders(en, ja) unexpected error: %v", err)
	}
	badSelect := "{g, select, female {{name} {n}} other {{name} {n}}}"
	if err := l10n.ValidatePlaceholders(en, badSelect); err == nil {
		t.Error("ValidatePlaceholders accepted missing select key 'male'")
	}

	// Round-trip YAML determinism with new message syntax.
	tbl := &l10n.StringTable{
		Version: l10n.StringTableVersion,
		Locale:  "en",
		Strings: map[string]string{
			"item.sword": "Iron Sword",
			"loot":       "{player} found {coins, plural, =0 {no coins} one {# coin} other {# coins}} and {@item.sword}",
			"team":       "{g, select, female {{name} joined her team} male {{name} joined his team} other {{name} joined their team}}",
		},
	}
	b, err := l10n.EncodeYAML(tbl)
	if err != nil {
		t.Fatalf("EncodeYAML: %v", err)
	}
	parsed, err := l10n.ParseYAML(b)
	if err != nil {
		t.Fatalf("ParseYAML: %v", err)
	}
	again, err := l10n.EncodeYAML(parsed)
	if err != nil {
		t.Fatalf("EncodeYAML 2: %v", err)
	}
	if !bytes.Equal(again, b) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", again, b)
	}
}

func TestCheckMessagesAndCheckMessageRefs(t *testing.T) {
	en := &l10n.StringTable{
		Version: l10n.StringTableVersion,
		Locale:  "en",
		Strings: map[string]string{
			"item.sword": "Iron Sword",
			"loot":       "{player} found {coins, plural, =0 {no coins} one {# coin} other {# coins}} and {gems, plural, one {# gem} other {# gems}}",
			"team":       "{g, select, female {{name} joined her team} male {{name} joined his team} other {{name} joined their team}}",
			"req":        "Requires {@item.sword}",
		},
	}
	ja := &l10n.StringTable{
		Version: l10n.StringTableVersion,
		Locale:  "ja",
		Strings: map[string]string{
			// Valid: ja uses plain {coins} and {gems} without inline plural.
			"loot": "{player}はコイン{coins}枚と宝石{gems}個を見つけた",
			// Valid: matching select keys.
			"team": "{g, select, female {{name}が参加} male {{name}が参加} other {{name}が参加}}",
		},
	}
	fr := &l10n.StringTable{
		Version: l10n.StringTableVersion,
		Locale:  "fr",
		Strings: map[string]string{
			// Missing "gems", extra "bonus".
			"loot": "{player} a trouvé {coins, plural, one {# pièce} other {# pièces}} et {bonus}",
			// Missing select key "male", extra select key "neuter".
			"team": "{g, select, female {{name} a rejoint} neuter {{name} a rejoint} other {{name} a rejoint}}",
			// References unknown key.
			"req": "Nécessite {@item.missing}",
		},
	}

	mismatches := l10n.CheckMessages(en, ja, fr)
	if len(mismatches) != 4 {
		t.Fatalf("CheckMessages returned %d mismatches, want 4: %+v", len(mismatches), mismatches)
	}
	wantMismatches := []l10n.MessageMismatch{
		{Kind: l10n.MismatchExtraPlaceholder, Key: "loot", BaseLocale: "en", Locale: "fr", Placeholder: "bonus"},
		{Kind: l10n.MismatchMissingPlaceholder, Key: "loot", BaseLocale: "en", Locale: "fr", Placeholder: "gems"},
		{Kind: l10n.MismatchExtraSelectKey, Key: "team", BaseLocale: "en", Locale: "fr", Placeholder: "g", SelectKey: "neuter"},
		{Kind: l10n.MismatchMissingSelectKey, Key: "team", BaseLocale: "en", Locale: "fr", Placeholder: "g", SelectKey: "male"},
	}
	for i, w := range wantMismatches {
		if mismatches[i] != w {
			t.Errorf("mismatch[%d] = %+v, want %+v", i, mismatches[i], w)
		}
	}

	refIssues := l10n.CheckMessageRefs(en, ja, fr)
	if len(refIssues) != 1 {
		t.Fatalf("CheckMessageRefs returned %d issues, want 1: %+v", len(refIssues), refIssues)
	}
	if refIssues[0].Kind != l10n.RefIssueMissingTarget || refIssues[0].Locale != "fr" || refIssues[0].Key != "req" || refIssues[0].Target != "item.missing" {
		t.Errorf("refIssues[0] = %+v", refIssues[0])
	}
}

func TestCatalogFormatRefDAGAmplificationBounded(t *testing.T) {
	// Acyclic DAG with 4^14 (>268M) potential expansions must stay bounded in
	// both expansion count and output size without hanging or OOMing.
	var sb strings.Builder
	sb.WriteString("version: 1\nlocale: en\nstrings:\n  k0: \"XXXXXXXXXX\"\n")
	for i := 1; i <= 14; i++ {
		fmt.Fprintf(&sb, "  k%d: \"{@k%d}{@k%d}{@k%d}{@k%d}\"\n", i, i-1, i-1, i-1, i-1)
	}
	cat := l10n.NewCatalog("en")
	if err := cat.LoadYAML([]byte(sb.String())); err != nil {
		t.Fatalf("LoadYAML DAG: %v", err)
	}
	got := cat.Format("en", "k14")
	if len(got) == 0 {
		t.Fatal("Format(k14) returned empty output")
	}
	if len(got) > 2<<20 {
		t.Fatalf("Format(k14) output length = %d, exceeded safety bound", len(got))
	}
	if !strings.Contains(got, "{@k") {
		t.Errorf("Format(k14) did not stop expanding after reaching expansion budget")
	}
}

func TestInlinePluralNumericAndSyntaxEdgeCases(t *testing.T) {
	cat := l10n.NewCatalog("en")
	if err := cat.LoadYAML([]byte(`version: 1
locale: en
strings:
  coins: "{n, plural, =0 {no coins} one {# coin} other {# coins}}"
  guests: "{n, plural, offset:2 =0 {none} =1 {one} one {# extra} other {# extras}}"
  pound_outside: "Item #1: {n, plural, one {# unit} other {# units}}"
`)); err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}

	cases := []struct {
		name string
		key  string
		args []l10n.Arg
		want string
	}{
		{"fractional 1.5 uses other", "coins", []l10n.Arg{l10n.Param("n", 1.5)}, "1.5 coins"},
		{"exact float 1.0 matches one", "coins", []l10n.Arg{l10n.Param("n", 1.0)}, "1 coin"},
		{"exact float 0.0 matches =0", "coins", []l10n.Arg{l10n.Param("n", 0.0)}, "no coins"},
		{"negative count with offset", "guests", []l10n.Arg{l10n.Param("n", -1)}, "-3 extras"},
		{"count less than offset matches =1 before offset", "guests", []l10n.Arg{l10n.Param("n", 1)}, "one"},
		{"count equal offset gives 0 extras", "guests", []l10n.Arg{l10n.Param("n", 2)}, "0 extras"},
		{"count offset+1 gives 1 extra", "guests", []l10n.Arg{l10n.Param("n", 3)}, "1 extra"},
		{"NaN falls back to other", "coins", []l10n.Arg{l10n.Param("n", math.NaN())}, "NaN coins"},
		{"+Inf falls back to other", "coins", []l10n.Arg{l10n.Param("n", math.Inf(1))}, "∞ coins"},
		{"-Inf falls back to other", "coins", []l10n.Arg{l10n.Param("n", math.Inf(-1))}, "-∞ coins"},
		{"2^63 float avoids int64 overflow", "coins", []l10n.Arg{l10n.Param("n", float64(math.MaxInt64))}, "9,223,372,036,854,775,808 coins"},
		{"MinInt64 with offset avoids int64 underflow wrap", "guests", []l10n.Arg{l10n.Param("n", int64(math.MinInt64))}, "-9,223,372,036,854,775,808 extras"},
		{"literal # outside plural preserved", "pound_outside", []l10n.Arg{l10n.Param("n", 1)}, "Item #1: 1 unit"},
		{"non-numeric string falls back to other", "coins", []l10n.Arg{l10n.Param("n", "many")}, "many coins"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cat.Format("en", tc.key, tc.args...); got != tc.want {
				t.Errorf("Format(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}

	// Whitespace before '@' in key reference must be rejected instead of treated as a placeholder named "@key".
	if err := l10n.ValidateTemplate("Need { @item.sword }"); err == nil {
		t.Fatal("ValidateTemplate accepted leading whitespace before '@' in key reference")
	}
}
