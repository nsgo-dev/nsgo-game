package editor_test

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func TestRegisterPluginFieldDrawerValidation(t *testing.T) {
	noopView := func(_ *core.Scope, _ *editor.Editor, _ *core.Signal[uint64], _ editor.FieldRef) core.Node {
		return core.Text{Content: "ok"}
	}
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		plugin editor.Plugin
	}{
		{
			name: "empty drawer name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "", Kinds: []sceneformat.FieldKind{sceneformat.FieldString}, View: noopView}},
			},
		},
		{
			name: "missing plugin prefix",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "bar", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
			},
		},
		{
			name: "wrong plugin prefix",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "other.bar", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
			},
		},
		{
			name: "empty suffix after plugin dot",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
			},
		},
		{
			name: "space in drawer name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.bad name", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
			},
		},
		{
			name: "colon in drawer name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.bar:arg", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
			},
		},
		{
			name: "control char in drawer name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.bar\x00x", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
			},
		},
		{
			name: "empty kinds",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.bar", Kinds: nil, View: noopView}},
			},
		},
		{
			name: "unknown field kind",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.bar", Kinds: []sceneformat.FieldKind{sceneformat.FieldKind(99)}, View: noopView}},
			},
		},
		{
			name: "nil view",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{{Name: "p.bar", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: nil}},
			},
		},
		{
			name: "duplicate drawer within plugin",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				FieldDrawers: []editor.FieldDrawer{
					{Name: "p.bar", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView},
					{Name: "p.bar", Kinds: []sceneformat.FieldKind{sceneformat.FieldFloat}, View: noopView},
				},
			},
		},
	}

	for _, tc := range cases {
		if err := ed.RegisterPlugin(tc.plugin); err == nil {
			t.Errorf("%s: RegisterPlugin succeeded, want error", tc.name)
		}
	}

	// Valid registration succeeds and refuses a second plugin colliding on the same drawer name.
	kinds := []sceneformat.FieldKind{sceneformat.FieldInt, sceneformat.FieldVec3List}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "a", API: gameplugin.APIVersion,
		FieldDrawers: []editor.FieldDrawer{{Name: "a.b.c", Kinds: kinds, View: noopView}},
	}); err != nil {
		t.Fatalf("RegisterPlugin valid drawer: %v", err)
	}
	kinds[0] = sceneformat.FieldString // Mutating caller's slice must not affect registered drawer.
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "a.b", API: gameplugin.APIVersion,
		FieldDrawers: []editor.FieldDrawer{{Name: "a.b.c", Kinds: []sceneformat.FieldKind{sceneformat.FieldInt}, View: noopView}},
	}); err == nil {
		t.Fatal("RegisterPlugin allowed cross-plugin field drawer name collision")
	}
}

func writeDrawerProject(t *testing.T, plugins []string, sceneYAML string, extraFiles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("version: 2\nname: DrawerTest\nid: dev.nsgo.game.drawertest\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\n")
	b.WriteString("autoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n")
	if len(plugins) > 0 {
		b.WriteString("plugins:\n")
		for _, p := range plugins {
			b.WriteString("  - name: " + p + "\n    module: example.com/" + p + "\n")
		}
	}
	files := map[string]string{
		"game.yaml":              b.String(),
		"nsgo.yaml":              "name: DrawerTest\nid: dev.nsgo.game.drawertest\nversion: 0.1.0\n",
		"scenes/main.scene.yaml": sceneYAML,
	}
	for k, v := range extraFiles {
		files[k] = v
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
	return dir
}

func TestBuiltinFieldDrawersEditAndSingleUndoStep(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{Name: "marker"})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "card",
		Doc:  "Card details.",
		Fields: []sceneformat.Field{
			{Name: "bio", Kind: sceneformat.FieldString, Default: "initial", Editor: "multiline", Doc: "Card biography."},
			{Name: "tint", Kind: sceneformat.FieldString, Default: "#ffffff", Editor: "color", Doc: "Tint color."},
			{Name: "heading", Kind: sceneformat.FieldFloat, Default: 0.0, Min: sceneformat.Float64(-180), Max: sceneformat.Float64(180), Editor: "angle", Doc: "Facing angle."},
			{Name: "rad", Kind: sceneformat.FieldFloat, Default: 0.0, Editor: "angle:rad", Doc: "Angle in radians."},
			{Name: "icon", Kind: sceneformat.FieldString, Editor: "asset:.png,.atlas.yaml", Doc: "Card icon."},
			{Name: "target", Kind: sceneformat.FieldString, Editor: "object", Doc: "Target object."},
			{Name: "marked", Kind: sceneformat.FieldString, Editor: "object:marker", Doc: "Marked target."},
		},
	})

	sceneYAML := `version: 1
name: Main
layers:
  - name: actors
    objects:
      - id: card_1
        name: Card
        components:
          card: {}
      - id: target_a
        name: Target A
      - id: target_b
        name: Target B
        components:
          marker: {}
`
	dir := writeDrawerProject(t, nil, sceneYAML, map[string]string{
		"art/hero.png":        "pngdata",
		"art/hero.atlas.yaml": "version: 1\n",
		"notes/readme.txt":    "ignored by extension filter",
	})

	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SelectObject("card_1")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 1600))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	// Generic row labels stay intact when drawers replace controls.
	for _, field := range []string{"bio", "tint", "heading", "rad", "icon", "target", "marked"} {
		if !app.Exists("id:inspector-comp-card-" + field + "-label") {
			t.Fatalf("missing generic label for card.%s", field)
		}
	}

	// 1. multiline drawer: edits multi-line text in one undo step on blur.
	steps := ed.History.Index()
	app.Clear("id:inspector-comp-card-bio")
	app.Type("id:inspector-comp-card-bio", "Line one\nLine two")
	// Focus another control to trigger OnBlur commit.
	app.Focus("id:inspector-name")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "bio"); got != "Line one\nLine two" {
		t.Fatalf("multiline bio = %q, want %q", got, "Line one\nLine two")
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("multiline edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "bio"); got != "initial" {
		t.Fatalf("multiline bio after 1 Undo = %q, want initial", got)
	}

	// 2. color drawer: ColorWell picker popup commits one undo step, and hex text input commits one undo step.
	steps = ed.History.Index()
	app.Press("id:inspector-comp-card-tint-well")
	if !app.Exists("id:inspector-comp-card-tint-picker") {
		t.Fatal("expected ColorPicker popup when pressing color drawer well")
	}
	app.Clear("Hex color")
	app.Type("Hex color", "336699")
	app.Submit("Hex color")
	if app.Exists("id:inspector-comp-card-tint-picker") {
		app.Press("id:inspector-comp-card-tint-well")
	}
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "tint"); got != "#336699" {
		t.Fatalf("color after ColorPicker = %q, want #336699", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("color picker edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "tint"); got != "#ffffff" {
		t.Fatalf("color after Undo = %q, want #ffffff", got)
	}

	steps = ed.History.Index()
	app.Clear("id:inspector-comp-card-tint")
	app.Type("id:inspector-comp-card-tint", "#112233")
	app.Submit("id:inspector-comp-card-tint")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "tint"); got != "#112233" {
		t.Fatalf("color after hex input = %q, want #112233", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("color text edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "tint"); got != "#ffffff" {
		t.Fatalf("color text after Undo = %q, want #ffffff", got)
	}

	// Invalid color text is refused without pushing an undo step.
	steps = ed.History.Index()
	app.Clear("id:inspector-comp-card-tint")
	app.Type("id:inspector-comp-card-tint", "not-a-color")
	app.Submit("id:inspector-comp-card-tint")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "tint"); got != "#ffffff" {
		t.Fatalf("invalid color changed tint to %q", got)
	}
	if ed.History.Index() != steps {
		t.Fatalf("invalid color pushed %d undo steps, want 0", ed.History.Index()-steps)
	}

	// 3. angle drawer: dial exists, degrees edit commits one undo step, angle:rad converts degrees <-> radians.
	if !app.Exists("id:inspector-comp-card-heading-dial") {
		t.Fatal("angle drawer did not render dial")
	}
	steps = ed.History.Index()
	app.Clear("id:inspector-comp-card-heading")
	app.Type("id:inspector-comp-card-heading", "45")
	app.Submit("id:inspector-comp-card-heading")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "heading"); got != 45.0 {
		t.Fatalf("angle heading = %v, want 45", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("angle edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "heading"); got != 0.0 {
		t.Fatalf("angle heading after Undo = %v, want 0", got)
	}

	steps = ed.History.Index()
	app.Clear("id:inspector-comp-card-rad")
	app.Type("id:inspector-comp-card-rad", "90")
	app.Submit("id:inspector-comp-card-rad")
	app.Settle()
	if got, ok := ed.ComponentField("card_1", "card", "rad"); !ok || !(math.Abs(got.(float64)-math.Pi/2) <= 1e-6) {
		t.Fatalf("angle:rad = %v, want pi/2", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("angle:rad edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()

	// 4. asset drawer: filters by extensions from hint arg and commits one undo step.
	steps = ed.History.Index()
	app.Press("id:inspector-comp-card-icon")
	if !app.Exists("role:option art/hero.png") || !app.Exists("role:option art/hero.atlas.yaml") {
		t.Fatal("asset drawer missing matching .png / .atlas.yaml project files")
	}
	if app.Exists("role:option notes/readme.txt") {
		t.Fatal("asset drawer listed non-matching .txt file despite .png,.atlas.yaml arg")
	}
	app.Press("role:option art/hero.png")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "icon"); got != "art/hero.png" {
		t.Fatalf("asset icon = %q, want art/hero.png", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("asset edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "icon"); got != "" {
		t.Fatalf("asset icon after Undo = %q, want empty", got)
	}

	// 5. object drawer: lists scene objects, supports optional component filter arg, commits one undo step.
	steps = ed.History.Index()
	app.Press("id:inspector-comp-card-target")
	app.Press("role:option target_a")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "target"); got != "target_a" {
		t.Fatalf("object target = %q, want target_a", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("object edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "target"); got != "" {
		t.Fatalf("object target after Undo = %q, want empty", got)
	}

	app.Press("id:inspector-comp-card-marked")
	if !app.Exists("role:option target_b") {
		t.Fatal("object:marker drawer missing target_b")
	}
	if app.Exists("role:option target_a") {
		t.Fatal("object:marker drawer listed target_a which lacks marker component")
	}
	app.Press("role:option target_b")
	app.Settle()
	if got, _ := ed.ComponentField("card_1", "card", "marked"); got != "target_b" {
		t.Fatalf("object:marker = %q, want target_b", got)
	}

	// Filter matching stays in the generic row when drawers are used.
	app.Post(func() { ed.SetInspectorFilter("bio") })
	app.Settle()
	if !app.Exists("id:inspector-comp-card-bio") || app.Exists("id:inspector-comp-card-tint") {
		t.Fatal("inspector filter did not filter drawer-backed fields")
	}
	app.Post(func() { ed.SetInspectorFilter("") })
	app.Settle()
}

func TestPluginFieldDrawerAndWholeInspectorPrecedence(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "item",
		Fields: []sceneformat.Field{
			{Name: "stars", Kind: sceneformat.FieldInt, Default: 1, Min: sceneformat.Float64(0), Max: sceneformat.Float64(5), Editor: "badge.stars:gold", Doc: "Rating."},
			{Name: "label", Kind: sceneformat.FieldString, Default: "Sword"},
		},
	})

	sceneYAML := `version: 1
name: Shop
layers:
  - name: items
    objects:
      - id: blade
        components:
          item:
            stars: 2
`
	dir := writeDrawerProject(t, []string{"badge"}, sceneYAML, nil)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	var gotArg string
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "badge",
		API:  gameplugin.APIVersion,
		FieldDrawers: []editor.FieldDrawer{{
			Name:  "badge.stars",
			Kinds: []sceneformat.FieldKind{sceneformat.FieldInt},
			View: func(_ *core.Scope, _ *editor.Editor, rev *core.Signal[uint64], f editor.FieldRef) core.Node {
				gotArg = f.Arg
				return ui.Button{
					TestID:   "badge-stars-bump",
					Disabled: f.Disabled,
					TextFunc: func() string {
						_ = rev.Get()
						n, _ := f.Get().(int)
						return strings.Repeat("*", n)
					},
					OnPress: func() {
						n, _ := f.Get().(int)
						f.Set(n + 1)
					},
				}
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "override",
		API:  gameplugin.APIVersion,
		Inspectors: []editor.Inspector{{
			Component: "item",
			View: func(_ *core.Scope, _ *editor.Editor, _ *core.Signal[uint64], _ string) core.Node {
				return core.Text{TestID: "override-whole-inspector", Content: "Whole inspector"}
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SelectObject("blade")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	// Plugin drawer renders for stars while label keeps the generic control.
	if !app.Exists("id:badge-stars-bump") || !app.Exists("id:inspector-comp-item-label") {
		t.Fatal("plugin field drawer did not coexist with generic fields")
	}
	if gotArg != "gold" {
		t.Fatalf("FieldRef.Arg = %q, want gold", gotArg)
	}
	steps := ed.History.Index()
	app.Press("id:badge-stars-bump")
	app.Settle()
	if got, _ := ed.ComponentField("blade", "item", "stars"); got != 3 {
		t.Fatalf("stars after plugin drawer press = %v, want 3", got)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("plugin drawer edit pushed %d undo steps, want 1", ed.History.Index()-steps)
	}

	// Disabling the plugin falls back to the generic int control and reports a problem.
	app.Post(func() {
		if err := ed.SetPluginEnabled("badge", false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if app.Exists("id:badge-stars-bump") || !app.Exists("id:inspector-comp-item-stars") {
		t.Fatal("disabling badge plugin did not fall back to generic stars control")
	}
	if !slices.ContainsFunc(ed.Problems(), func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "badge.stars:gold")
	}) {
		t.Fatalf("disabling badge plugin did not report unknown drawer problem: %+v", ed.Problems())
	}

	// Turning the plugin back on restores the drawer and clears the problem.
	app.Post(func() {
		if err := ed.SetPluginEnabled("badge", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if !app.Exists("id:badge-stars-bump") {
		t.Fatal("re-enabling badge plugin did not restore drawer")
	}
	if slices.ContainsFunc(ed.Problems(), func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "badge.stars")
	}) {
		t.Fatalf("re-enabling badge plugin left stale drawer problem: %+v", ed.Problems())
	}

	// Whole-component Inspector still wins over per-field drawers.
	app.Post(func() {
		if err := ed.SetPluginEnabled("override", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if !app.Exists("id:inspector-plugin-override-item") || !app.Exists("id:override-whole-inspector") {
		t.Fatal("whole-component Inspector did not take precedence over field drawers")
	}
	if app.Exists("id:badge-stars-bump") {
		t.Fatal("per-field drawer still rendered while whole-component Inspector is active")
	}
}

func TestFieldDrawerUnknownAndKindMismatchFallbackAndProblems(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "broken",
		Fields: []sceneformat.Field{
			{Name: "unknown_hint", Kind: sceneformat.FieldString, Default: "hi", Editor: "nope.missing"},
			{Name: "wrong_kind", Kind: sceneformat.FieldInt, Default: 4, Editor: "color"},
		},
	})

	sceneYAML := `version: 1
name: Main
layers:
  - name: actors
    objects:
      - id: obj_a
        components:
          broken: {}
      - id: obj_b
        components:
          broken: {}
`
	dir := writeDrawerProject(t, nil, sceneYAML, nil)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	// Opening a scene with unknown or kind-mismatched hints must never fail.
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject failed on bad Field.Editor hints: %v", err)
	}
	ed.SelectObject("obj_a")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	// Both fields fall back to their default controls and remain editable.
	if !app.Exists("id:inspector-comp-broken-unknown_hint") || !app.Exists("id:inspector-comp-broken-wrong_kind") {
		t.Fatal("unknown or kind-mismatched hints did not fall back to default controls")
	}
	if app.Exists("id:inspector-comp-broken-wrong_kind-well") {
		t.Fatal("color drawer rendered for a FieldInt field")
	}
	app.Clear("id:inspector-comp-broken-wrong_kind")
	app.Type("id:inspector-comp-broken-wrong_kind", "9")
	app.Submit("id:inspector-comp-broken-wrong_kind")
	app.Settle()
	if got, _ := ed.ComponentField("obj_a", "broken", "wrong_kind"); got != 9 {
		t.Fatalf("fallback int control edit = %v, want 9", got)
	}

	// Both problems appear once in ed.Problems() and in the Problems panel.
	probs := ed.Problems()
	var unknownCount, mismatchCount int
	for _, p := range probs {
		if strings.Contains(p.Message, "nope.missing") && strings.Contains(p.Message, "unknown_hint") {
			unknownCount++
		}
		if strings.Contains(p.Message, `"color"`) && strings.Contains(p.Message, "wrong_kind") && strings.Contains(p.Message, "int") {
			mismatchCount++
		}
	}
	if unknownCount != 1 || mismatchCount != 1 {
		t.Fatalf("drawer problems = %+v, want 1 unknown and 1 kind-mismatch", probs)
	}
	if !app.Exists("id:problems-panel") || !app.Exists("id:problems-row-0") || !app.Exists("id:problems-row-1") {
		t.Fatal("Problems panel did not render both drawer fallback warnings")
	}

	// Selecting another object with the same component and re-running CheckProblems still lists each problem only once.
	app.Post(func() {
		ed.SelectObject("obj_b")
		ed.CheckProblems()
	})
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()
	if got := len(ed.Problems()); got != len(probs) {
		t.Fatalf("problem count after second object and CheckProblems = %d, want %d (%+v)", got, len(probs), ed.Problems())
	}
}

func TestConnectionsInspectorUsesFieldDrawers(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "trigger",
		Events: []sceneformat.Event{{Name: "fired"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "fx",
		Handlers: []sceneformat.Handler{{
			Name: "flash",
			Params: []sceneformat.Field{
				{Name: "tint", Kind: sceneformat.FieldString, Default: "#ffffff", Editor: "color"},
				{Name: "target", Kind: sceneformat.FieldString, Editor: "object"},
				{Name: "power", Kind: sceneformat.FieldInt, Default: 1, Editor: "fxp.meter"},
				{Name: "bad", Kind: sceneformat.FieldString, Default: "x", Editor: "fxp.missing"},
			},
		}},
	})

	sceneYAML := `version: 1
name: Main
layers:
  - name: actors
    objects:
      - id: button
        components:
          trigger: {}
      - id: lamp
        components:
          fx: {}
`
	dir := writeDrawerProject(t, []string{"fxp"}, sceneYAML, nil)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "fxp",
		API:  gameplugin.APIVersion,
		FieldDrawers: []editor.FieldDrawer{{
			Name:  "fxp.meter",
			Kinds: []sceneformat.FieldKind{sceneformat.FieldInt},
			View: func(cx *core.Scope, _ *editor.Editor, rev *core.Signal[uint64], f editor.FieldRef) core.Node {
				// Follow edits via rev.Get() + cx.Untrack(f.Get) to verify connections inspector bumps the drawer's rev signal on f.Set.
				syncedVal := core.NewSignal(cx, 0)
				cx.Effect(func() {
					_ = rev.Get()
					cx.Untrack(func() {
						n, _ := f.Get().(int)
						syncedVal.Set(n)
					})
				})
				return ui.Button{
					TestID: "fxp-meter-set",
					TextFunc: func() string {
						return strings.Repeat("+", syncedVal.Get())
					},
					OnPress: func() { f.Set(5) },
				}
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SelectObject("button")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 1400))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	app.Press("id:inspector-conn-event-trigger-fired-connect")
	app.Press("id:inspector-conn-target")
	app.Press("role:option lamp")
	app.Press("id:inspector-conn-handler-opt-flash")
	app.Settle()

	// Built-in color + object drawers, plugin drawer fxp.meter, and fallback for fxp.missing all render.
	for _, id := range []string{
		"id:inspector-conn-param-tint-well",
		"id:inspector-conn-param-tint",
		"id:inspector-conn-param-target",
		"id:fxp-meter-set",
		"id:inspector-conn-param-bad",
	} {
		if !app.Exists(id) {
			t.Fatalf("connections inspector missing expected control %s", id)
		}
	}
	if !slices.ContainsFunc(ed.Problems(), func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "fxp.missing")
	}) {
		t.Fatalf("connections inspector did not report unknown param hint: %+v", ed.Problems())
	}

	// Typing a valid hex color in the connections inspector commits live into draftArgs without requiring Enter/Submit before Save.
	app.Clear("id:inspector-conn-param-tint")
	app.Type("id:inspector-conn-param-tint", "#445566")
	app.Press("id:inspector-conn-param-target")
	app.Press("role:option lamp")
	app.Press("id:fxp-meter-set")
	app.Settle()
	if got := strings.TrimSpace(allText(app.Find("id:fxp-meter-set"))); got != "+++++" {
		t.Fatalf("fxp-meter-set text after f.Set in connections inspector = %q, want +++++", got)
	}
	app.Press("id:inspector-conn-save")
	app.Settle()

	if len(ed.Doc.Connections) != 1 {
		t.Fatalf("connections = %+v, want 1", ed.Doc.Connections)
	}
	args := ed.Doc.Connections[0].Args
	if args["tint"] != "#445566" || args["target"] != "lamp" || args["power"] != 5 {
		t.Fatalf("connection args = %#v, want tint=#445566 target=lamp power=5", args)
	}
}

func TestFieldDrawerEdgeCasesNonFiniteEmptySceneAndPlayMode(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "edge",
		Fields: []sceneformat.Field{
			{Name: "note", Kind: sceneformat.FieldString, Default: "hello", Editor: "multiline"},
			{Name: "tint", Kind: sceneformat.FieldString, Default: "#123456", Editor: "color"},
			{Name: "angle", Kind: sceneformat.FieldFloat, Default: 0.0, Editor: "angle"},
			{Name: "icon", Kind: sceneformat.FieldString, Editor: "asset:.png"},
			{Name: "target", Kind: sceneformat.FieldString, Editor: "object:nonexistent"},
		},
	})

	sceneYAML := `version: 1
name: Main
layers:
  - name: actors
    objects:
      - id: only
        components:
          edge: {}
`
	dir := writeDrawerProject(t, nil, sceneYAML, nil)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	// Inject a non-finite float directly into the in-memory component map to verify angleFieldDrawer degrades safely.
	obj, _, _ := ed.FindObject("only")
	obj.Components["edge"].(map[string]any)["angle"] = math.NaN()
	ed.SelectObject("only")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 1200))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	// Non-finite angle, empty asset list, and empty filtered object list render without panicking.
	for _, id := range []string{
		"id:inspector-comp-edge-angle-dial",
		"id:inspector-comp-edge-angle",
		"id:inspector-comp-edge-icon",
		"id:inspector-comp-edge-target",
	} {
		if !app.Exists(id) {
			t.Fatalf("missing drawer control %s on edge-case scene", id)
		}
	}

	// Opening empty asset and object dropdowns succeeds without crashing.
	app.Press("id:inspector-comp-edge-icon")
	app.Settle()
	app.Press("id:inspector-comp-edge-target")
	app.Settle()

	// Focusing and blurring multiline/color without changing text pushes zero undo steps.
	steps := ed.History.Index()
	app.Focus("id:inspector-comp-edge-note")
	app.Focus("id:inspector-comp-edge-tint")
	app.Focus("id:inspector-name")
	app.Settle()
	if ed.History.Index() != steps {
		t.Fatalf("no-op focus/blur pushed %d undo steps, want 0", ed.History.Index()-steps)
	}

	// Entering play mode disables drawer controls via FieldRef.Disabled.
	if !app.Enabled("id:inspector-comp-edge-note") || !app.Enabled("id:inspector-comp-edge-tint") || !app.Enabled("id:inspector-comp-edge-angle") {
		t.Fatal("built-in field drawers should be enabled in edit mode")
	}
	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	t.Cleanup(func() { _ = ed.Stop() })
	for _, id := range []string{
		"id:inspector-comp-edge-note",
		"id:inspector-comp-edge-tint",
		"id:inspector-comp-edge-angle",
		"id:inspector-comp-edge-icon",
		"id:inspector-comp-edge-target",
	} {
		if app.Exists(id) && app.Enabled(id) {
			t.Fatalf("drawer control %s remained enabled while playing", id)
		}
	}
}

func TestFieldDrawerPluginEnableTransitionsUnknownToKindMismatch(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "mismatch",
		Fields: []sceneformat.Field{
			{Name: "label", Kind: sceneformat.FieldString, Default: "x", Editor: "badge.stars"},
		},
	})

	sceneYAML := `version: 1
name: Main
layers:
  - name: actors
    objects:
      - id: item_1
        components:
          mismatch: {}
`
	dir := writeDrawerProject(t, nil, sceneYAML, nil)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "badge",
		API:  gameplugin.APIVersion,
		FieldDrawers: []editor.FieldDrawer{{
			Name:  "badge.stars",
			Kinds: []sceneformat.FieldKind{sceneformat.FieldInt},
			View: func(_ *core.Scope, _ *editor.Editor, _ *core.Signal[uint64], _ editor.FieldRef) core.Node {
				return core.Text{Content: "stars"}
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SelectObject("item_1")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	// While badge is disabled, hint is reported as unknown.
	if !slices.ContainsFunc(ed.Problems(), func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "unknown editor hint") && strings.Contains(p.Message, "badge.stars")
	}) {
		t.Fatalf("expected unknown hint problem while plugin disabled, got %+v", ed.Problems())
	}

	// Enabling badge must replace the stale "unknown" problem with a kind-mismatch problem.
	app.Post(func() {
		if err := ed.SetPluginEnabled("badge", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	probs := ed.Problems()
	if slices.ContainsFunc(probs, func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "unknown editor hint")
	}) {
		t.Fatalf("enabling plugin left stale unknown hint problem: %+v", probs)
	}
	if !slices.ContainsFunc(probs, func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "does not support kind string") && strings.Contains(p.Message, "badge.stars")
	}) {
		t.Fatalf("enabling plugin did not record kind-mismatch problem: %+v", probs)
	}

	// Disabling badge again must replace kind-mismatch back with unknown hint.
	app.Post(func() {
		if err := ed.SetPluginEnabled("badge", false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	probs = ed.Problems()
	if slices.ContainsFunc(probs, func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "does not support kind")
	}) {
		t.Fatalf("disabling plugin left stale kind-mismatch problem: %+v", probs)
	}
	if !slices.ContainsFunc(probs, func(p assetcheck.Problem) bool {
		return strings.Contains(p.Message, "unknown editor hint") && strings.Contains(p.Message, "badge.stars")
	}) {
		t.Fatalf("disabling plugin did not record unknown hint problem: %+v", probs)
	}
}
