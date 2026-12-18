package gamewidget_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
)

const themedScreenYAML = `version: 2
name: pause
theme: themes/forest.theme.yaml
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    type: vbox
    anchor: center
    width: 200
    children:
      - id: title
        type: label
        textKey: pause.title
        variation: title
      - id: resume
        type: button
        textKey: pause.resume
        states:
          armed:
            default: idle
            values:
              idle: {}
              armed:
                resume: {variation: danger_button}
      - id: quit
        type: button
        textKey: pause.quit
        variation: danger_button
`

// forestTheme is a theme with a style per widget type and two variations, as resource.Theme.Apply builds one from a theme file.
func forestTheme() *gamewidget.Theme {
	th := gamewidget.DefaultTheme()
	normal := &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0x2b3a2e)}
	danger := &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0x7a1f1f)}
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeButton: {Normal: gamewidget.StateStyle{Box: normal, TextColor: core.RGB(0xe8f0e0)}},
		gamewidget.StyleTypeLabel:  {Normal: gamewidget.StateStyle{TextColor: core.RGB(0xe8f0e0)}},
		"danger_button":            {Base: gamewidget.StyleTypeButton, Normal: gamewidget.StateStyle{Box: danger}},
		"title":                    {Base: gamewidget.StyleTypeLabel, Font: core.Font{Size: 20}},
	}
	return &th
}

func TestScreenThemeAndVariationRoundTrip(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(themedScreenYAML))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	if doc.Theme != "themes/forest.theme.yaml" {
		t.Fatalf("Theme = %q", doc.Theme)
	}
	quit := doc.Nodes[0].Children[2]
	if quit.Variation != "danger_button" {
		t.Fatalf("quit variation = %q", quit.Variation)
	}
	first, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	for _, want := range []string{"theme: themes/forest.theme.yaml\n", "variation: danger_button\n", "variation: title\n"} {
		if !strings.Contains(string(first), want) {
			t.Fatalf("encoded screen lacks %q:\n%s", want, first)
		}
	}
	again, err := gamewidget.ParseScreen(first)
	if err != nil {
		t.Fatalf("ParseScreen(encoded): %v", err)
	}
	second, err := gamewidget.EncodeScreen(again)
	if err != nil {
		t.Fatalf("EncodeScreen(again): %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("round trip changed the file:\n%s\n---\n%s", first, second)
	}
}

func TestScreenVariationRefused(t *testing.T) {
	const head = "version: 1\ndesignWidth: 640\ndesignHeight: 360\n"
	cases := map[string]struct {
		yaml string
		want string
	}{
		"variation on a color_rect": {
			yaml: head + "nodes:\n  - id: dim\n    type: color_rect\n    variation: wide\n",
			want: `does not support variation`,
		},
		"blank variation": {
			yaml: head + "nodes:\n  - id: ok\n    type: button\n    variation: ' danger'\n",
			want: `invalid variation`,
		},
		"theme outside the project": {
			yaml: head + "theme: ../themes/forest.theme.yaml\nnodes:\n  - id: ok\n    type: button\n",
			want: `invalid theme path`,
		},
		"state variation on a color_rect": {
			yaml: head + "nodes:\n  - id: dim\n    type: color_rect\n    states:\n      mode:\n        default: a\n        values:\n          a: {}\n          b:\n            dim: {variation: wide}\n",
			want: `does not support variation`,
		},
		"unknown field": {
			yaml: head + "nodes:\n  - id: ok\n    type: button\n    themeStyle: danger\n",
			want: `themeStyle`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseScreen error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestResolveScreenVariationOverride(t *testing.T) {
	fsys := fstest.MapFS{
		"screens/parts/menu_button.screen.yaml": {Data: []byte("version: 1\ndesignWidth: 200\ndesignHeight: 40\nnodes:\n  - id: button\n    type: button\n    textKey: menu.item\n  - id: hint\n    type: sprite_row\n")},
	}
	host := func(target string) string {
		return "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: quit\n    screen: screens/parts/menu_button.screen.yaml\n    overrides:\n      " + target + ": {variation: danger_button}\n"
	}
	doc, err := gamewidget.ParseScreen([]byte(host("button")))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{Theme: forestTheme()})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if got := built.Nodes["quit/button"].(*gamewidget.Button).Variation; got != "danger_button" {
		t.Fatalf("instanced button variation = %q, want danger_button", got)
	}

	doc, err = gamewidget.ParseScreen([]byte(host("hint")))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	if _, err := gamewidget.ResolveScreen(doc, fsys); err == nil || !strings.Contains(err.Error(), "does not support variation") {
		t.Fatalf("ResolveScreen error = %v, want a variation on a sprite_row refused", err)
	}
}

func TestBuildScreenLoadsTheme(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(themedScreenYAML))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	var loaded []string
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Themes: func(path string) (*gamewidget.Theme, error) {
			loaded = append(loaded, path)
			return forestTheme(), nil
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if !slices.Equal(loaded, []string{"themes/forest.theme.yaml"}) {
		t.Fatalf("Themes called with %q", loaded)
	}
	if _, ok := built.Root.Theme.Styles["danger_button"]; !ok {
		t.Fatalf("Root.Theme lacks the loaded theme's styles: %v", built.Root.Theme.Styles)
	}
	if got := built.Nodes["title"].(*gamewidget.Label).Variation; got != "title" {
		t.Fatalf("title variation = %q", got)
	}
	resume := built.Nodes["resume"].(*gamewidget.Button)
	if resume.Variation != "" {
		t.Fatalf("resume variation = %q before its state changes", resume.Variation)
	}
	if err := built.SetState("resume", "armed", "armed"); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if resume.Variation != "danger_button" {
		t.Fatalf("resume variation = %q in state armed, want danger_button", resume.Variation)
	}
	if err := built.SetState("resume", "armed", "idle"); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if resume.Variation != "" {
		t.Fatalf("resume variation = %q back in state idle, want none", resume.Variation)
	}

	// Without a loader, the screen draws with ScreenBuildOptions.Theme.
	base := gamewidget.DefaultTheme()
	base.Accent = core.RGB(0x123456)
	built, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Theme: &base})
	if err != nil {
		t.Fatalf("BuildScreen without Themes: %v", err)
	}
	if built.Root.Theme.Accent != base.Accent || len(built.Root.Theme.Styles) != 0 {
		t.Fatalf("Root.Theme = %+v, want ScreenBuildOptions.Theme", built.Root.Theme)
	}

	errMissing := errors.New("no such theme")
	_, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Themes: func(string) (*gamewidget.Theme, error) { return nil, errMissing }})
	if !errors.Is(err, errMissing) || !strings.Contains(err.Error(), "themes/forest.theme.yaml") {
		t.Fatalf("BuildScreen error = %v, want the loader's error naming the theme path", err)
	}
}

func TestCheckScreenVariations(t *testing.T) {
	const raw = `version: 1
theme: themes/forest.theme.yaml
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    type: vbox
    anchor: center
    width: 240
    background: "#10141c"
    children:
      - id: caption
        type: label
        textKey: pause.title
        variation: danger_button
      - id: missing
        type: button
        textKey: pause.quit
        variation: huge_button
      - id: typed
        type: button
        textKey: pause.quit
        variation: button
      - id: fine
        type: button
        textKey: pause.quit
        variation: danger_button
        states:
          mode:
            default: a
            values:
              a: {}
              b:
                fine: {variation: ghost_button}
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	if issues := variationIssues(gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{})); len(issues) != 0 {
		t.Fatalf("CheckScreen without a theme reported variations: %v", issues)
	}
	issues := variationIssues(gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{Theme: forestTheme()}))
	want := map[string]string{
		"caption": `variation "danger_button" extends button, not label`,
		"missing": `the theme defines no variation "huge_button"`,
		"typed":   `variation "button" is a widget type`,
		"fine":    `the theme defines no variation "ghost_button"`,
	}
	if len(issues) != len(want) {
		t.Fatalf("got %d variation issues, want %d: %v", len(issues), len(want), issues)
	}
	for _, is := range issues {
		if !strings.Contains(is.Message, want[is.NodeID]) {
			t.Errorf("node %q: message %q, want it to contain %q", is.NodeID, is.Message, want[is.NodeID])
		}
		if last := is.NodePath[len(is.NodePath)-1]; last != "variation" {
			t.Errorf("node %q: path %v, want it to end at variation", is.NodeID, is.NodePath)
		}
	}
	for _, is := range issues {
		if is.NodeID == "fine" && (is.State != "fine.mode=b" || !slices.Contains(is.NodePath, "states")) {
			t.Errorf("state override issue = %+v, want it in state fine.mode=b at the override", is)
		}
	}
}

func variationIssues(issues []gamewidget.ScreenIssue) []gamewidget.ScreenIssue {
	var out []gamewidget.ScreenIssue
	for _, is := range issues {
		if is.Code == gamewidget.IssueUnknownVariation {
			out = append(out, is)
		}
	}
	return out
}

func TestCheckScreenContrastPerState(t *testing.T) {
	const raw = `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    type: vbox
    anchor: center
    width: 240
    background: "#10141c"
    children:
      - id: plain
        type: button
        textKey: pause.resume
      - id: ghost
        type: button
        textKey: pause.quit
        variation: ghost_button
      - id: title
        type: label
        textKey: pause.title
        variation: faint_title
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeButton: {
			Normal: gamewidget.StateStyle{Box: &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0x2b3a2e)}, TextColor: core.RGB(0xf0f0f0)},
		},
		// A light hover box under the button's light text: readable at rest, not under the pointer.
		"ghost_button": {Base: gamewidget.StyleTypeButton, Hover: gamewidget.StateStyle{Box: &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0xe0e0e0)}}},
		"faint_title":  {Base: gamewidget.StyleTypeLabel, Normal: gamewidget.StateStyle{TextColor: core.RGB(0x222831)}},
	}
	var contrast []gamewidget.ScreenIssue
	for _, is := range gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{Theme: &th}) {
		if is.Code == gamewidget.IssueLowContrast {
			contrast = append(contrast, is)
		}
	}
	byNode := make(map[string]gamewidget.ScreenIssue)
	for _, is := range contrast {
		byNode[is.NodeID] = is
	}
	if len(contrast) != 2 {
		t.Fatalf("got %d contrast issues, want ghost and title: %v", len(contrast), contrast)
	}
	if is := byNode["ghost"]; !strings.Contains(is.Message, "against hover fill") || is.NodePath[len(is.NodePath)-1] != "variation" {
		t.Errorf("ghost issue = %+v, want its hover look at its variation", is)
	}
	if is := byNode["title"]; !strings.Contains(is.Message, "against fill") || is.NodePath[len(is.NodePath)-1] != "variation" {
		t.Errorf("title issue = %+v, want its normal look at its variation", is)
	}
}

func TestScreenVariationsForAllWidgetsAndContainers(t *testing.T) {
	const raw = `version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: root_panel
    type: vbox
    anchor: center
    width: 300
    variation: dialog_panel
    states:
      mode:
        default: normal
        values:
          normal: {}
          alert:
            root_panel: {variation: alert_panel}
            music_toggle: {variation: alert_toggle}
            volume: {variation: alert_slider}
            hp: {variation: alert_bar}
            search: {variation: alert_input}
            items: {variation: alert_list}
            rich: {variation: title}
    children:
      - id: row
        type: hbox
        variation: dialog_panel
        children:
          - id: rich
            type: rich_label
            textKey: menu.title
            variation: subtitle
      - id: music_toggle
        type: toggle
        textKey: menu.music
        variation: compact_toggle
      - id: volume
        type: slider
        textKey: menu.volume
        variation: volume_slider
      - id: hp
        type: progress_bar
        textKey: menu.hp
        variation: health_bar
      - id: search
        type: text_field
        placeholderKey: menu.search
        variation: search_input
      - id: items
        type: list
        height: 60
        item: screens/parts/row.screen.yaml
        variation: inventory_list
      - id: sub_container
        type: container
        width: 100
        height: 40
        variation: dialog_panel
      - id: sub_grid
        type: grid
        columns: 2
        variation: dialog_panel
      - id: sub_flow
        type: flow
        variation: dialog_panel
      - id: sub_aspect
        type: aspect_box
        ratio: 1.5
        variation: dialog_panel
      - id: sub_scroll
        type: scroll
        height: 40
        variation: dialog_panel
      - id: sub_tabs
        type: tabs
        height: 60
        variation: dialog_panel
        tabs:
          - textKey: tab.one
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	fsys := fstest.MapFS{
		"screens/parts/row.screen.yaml": {Data: []byte("version: 1\ndesignWidth: 200\ndesignHeight: 30\nnodes:\n  - id: row_lbl\n    type: label\n    textKey: menu.item\n")},
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}

	checks := []struct {
		name string
		got  string
		want string
	}{
		{"vbox", built.Nodes["root_panel"].(*gamewidget.VBox).Variation, "dialog_panel"},
		{"hbox", built.Nodes["row"].(*gamewidget.HBox).Variation, "dialog_panel"},
		{"rich_label", built.Nodes["rich"].(*gamewidget.RichLabel).Variation, "subtitle"},
		{"toggle", built.Nodes["music_toggle"].(*gamewidget.Toggle).Variation, "compact_toggle"},
		{"slider", built.Nodes["volume"].(*gamewidget.Slider).Variation, "volume_slider"},
		{"progress_bar", built.Nodes["hp"].(*gamewidget.ProgressBar).Variation, "health_bar"},
		{"text_field", built.Nodes["search"].(*gamewidget.TextField).Variation, "search_input"},
		{"list", built.Nodes["items"].(*gamewidget.ScrollList).Variation, "inventory_list"},
		{"container", built.Nodes["sub_container"].(*gamewidget.ScreenCanvas).Variation, "dialog_panel"},
		{"grid", built.Nodes["sub_grid"].(*gamewidget.Grid).Variation, "dialog_panel"},
		{"flow", built.Nodes["sub_flow"].(*gamewidget.Flow).Variation, "dialog_panel"},
		{"aspect_box", built.Nodes["sub_aspect"].(*gamewidget.AspectBox).Variation, "dialog_panel"},
		{"scroll", built.Nodes["sub_scroll"].(*gamewidget.Scroll).Variation, "dialog_panel"},
		{"tabs", built.Nodes["sub_tabs"].(*gamewidget.Tabs).Variation, "dialog_panel"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s variation = %q, want %q", c.name, c.got, c.want)
		}
	}

	if err := built.SetState("root_panel", "mode", "alert"); err != nil {
		t.Fatalf("SetState(alert): %v", err)
	}
	stateChecks := []struct {
		name string
		got  string
		want string
	}{
		{"vbox", built.Nodes["root_panel"].(*gamewidget.VBox).Variation, "alert_panel"},
		{"toggle", built.Nodes["music_toggle"].(*gamewidget.Toggle).Variation, "alert_toggle"},
		{"slider", built.Nodes["volume"].(*gamewidget.Slider).Variation, "alert_slider"},
		{"progress_bar", built.Nodes["hp"].(*gamewidget.ProgressBar).Variation, "alert_bar"},
		{"text_field", built.Nodes["search"].(*gamewidget.TextField).Variation, "alert_input"},
		{"list", built.Nodes["items"].(*gamewidget.ScrollList).Variation, "alert_list"},
		{"rich_label", built.Nodes["rich"].(*gamewidget.RichLabel).Variation, "title"},
	}
	for _, c := range stateChecks {
		if c.got != c.want {
			t.Errorf("alert state %s variation = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestCheckScreenContainerPanelAndControlContrast(t *testing.T) {
	const raw = `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: card
    type: vbox
    anchor: center
    width: 240
    variation: light_card
    children:
      - id: faint_lbl
        type: label
        textKey: menu.title
        variation: light_label
      - id: bad_toggle
        type: toggle
        textKey: menu.music
        variation: ghost_toggle
      - id: wrong_panel
        type: hbox
        variation: ghost_toggle
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		"light_card": {
			Base:   gamewidget.StyleTypePanel,
			Normal: gamewidget.StateStyle{Box: &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0xf0f0f0)}},
		},
		"light_label": {
			Base:   gamewidget.StyleTypeLabel,
			Normal: gamewidget.StateStyle{TextColor: core.RGB(0xd8d8d8)},
		},
		"ghost_toggle": {
			Base:   gamewidget.StyleTypeToggle,
			Normal: gamewidget.StateStyle{Box: &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0x18202c)}, TextColor: core.RGB(0xf0f0f0)},
			Hover:  gamewidget.StateStyle{Box: &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(0xe5e5e5)}},
		},
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{Theme: &th})
	var sawLabelContrast, sawToggleHover, sawWrongPanel bool
	for _, is := range issues {
		switch {
		case is.Code == gamewidget.IssueLowContrast && is.NodeID == "faint_lbl":
			sawLabelContrast = true
		case is.Code == gamewidget.IssueLowContrast && is.NodeID == "bad_toggle" && strings.Contains(is.Message, "against hover fill"):
			sawToggleHover = true
		case is.Code == gamewidget.IssueUnknownVariation && is.NodeID == "wrong_panel" && strings.Contains(is.Message, "extends toggle, not panel"):
			sawWrongPanel = true
		}
	}
	if !sawLabelContrast {
		t.Errorf("expected low contrast on faint_lbl over light_card panel fill, issues = %v", issues)
	}
	if !sawToggleHover {
		t.Errorf("expected hover low contrast on bad_toggle, issues = %v", issues)
	}
	if !sawWrongPanel {
		t.Errorf("expected unknown_variation on wrong_panel extending toggle not panel, issues = %v", issues)
	}
}

func TestBuiltScreenReloadTheme(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(themedScreenYAML))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	accent := core.RGB(0x11aa22)
	var failReload bool
	loader := func(path string) (*gamewidget.Theme, error) {
		if failReload {
			return nil, errors.New("broken yaml")
		}
		th := gamewidget.DefaultTheme()
		th.Accent = accent
		return &th, nil
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Themes: loader})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if built.Root.Theme.Accent != core.RGB(0x11aa22) {
		t.Fatalf("initial accent = %v, want 0x11aa22", built.Root.Theme.Accent)
	}
	accent = core.RGB(0xcc3344)
	if err := built.ReloadTheme(); err != nil {
		t.Fatalf("ReloadTheme: %v", err)
	}
	if built.Root.Theme.Accent != core.RGB(0xcc3344) {
		t.Fatalf("reloaded accent = %v, want 0xcc3344", built.Root.Theme.Accent)
	}
	failReload = true
	if err := built.ReloadTheme(); err == nil {
		t.Fatal("ReloadTheme succeeded on loader error")
	}
	if built.Root.Theme.Accent != core.RGB(0xcc3344) {
		t.Fatalf("accent changed on failed reload = %v, want 0xcc3344", built.Root.Theme.Accent)
	}
}
