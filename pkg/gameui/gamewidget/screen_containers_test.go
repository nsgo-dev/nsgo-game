package gamewidget_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

func TestScreenContainersParseEncodeRoundTripV1AndV2(t *testing.T) {
	v1 := `version: 1
name: loadout
designWidth: 640
designHeight: 360
nodes:
  - id: main_tabs
    type: tabs
    anchor: fill
    tabHeight: 36
    tabSpacing: 8
    spacing: 10
    selected: 1
    focusOrder: 1
    padding:
      top: 8
      right: 8
      bottom: 8
      left: 8
    tabs:
      - textKey: loadout.tab.grid
        child:
          id: grid_scroll
          type: scroll
          vertical: true
          horizontal: true
          inertia: true
          scrollbarVisible: always
          focusOrder: 2
          child:
            id: items_grid
            type: grid
            columns: 3
            hSpacing: 10
            vSpacing: 14
            children:
              - id: badge_box
                type: aspect_box
                ratio: 1.5
                stretch: cover
                child:
                  id: badge_art
                  type: color_rect
                  background: '#336699'
      - textKey: loadout.tab.tags
        child:
          id: tag_flow
          type: flow
          direction: vertical
          spacing: 6
          lineSpacing: 12
          justify: space_between
          children:
            - id: tag_one
              type: button
              textKey: loadout.tag.one
              focusOrder: 3
`
	for _, ver := range []string{"version: 1", "version: 2"} {
		src := strings.Replace(v1, "version: 1", ver, 1)
		doc, err := gamewidget.ParseScreen([]byte(src))
		if err != nil {
			t.Fatalf("%s ParseScreen: %v", ver, err)
		}
		enc1, err := gamewidget.EncodeScreen(doc)
		if err != nil {
			t.Fatalf("%s EncodeScreen: %v", ver, err)
		}
		doc2, err := gamewidget.ParseScreen(enc1)
		if err != nil {
			t.Fatalf("%s ParseScreen(enc1): %v", ver, err)
		}
		enc2, err := gamewidget.EncodeScreen(doc2)
		if err != nil {
			t.Fatalf("%s EncodeScreen(doc2): %v", ver, err)
		}
		if string(enc1) != string(enc2) {
			t.Fatalf("%s round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", ver, enc1, enc2)
		}
	}
}

func TestScreenContainersValidationErrors(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name: "invalid justify",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: f
    type: flow
    justify: around
`,
			wantField: "nodes[0].justify",
		},
		{
			name: "invalid stretch",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: ab
    type: aspect_box
    stretch: stretch_xy
`,
			wantField: "nodes[0].stretch",
		},
		{
			name: "negative ratio",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: ab
    type: aspect_box
    ratio: -1
`,
			wantField: "nodes[0].ratio",
		},
		{
			name: "scroll vertical false without horizontal",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: sc
    type: scroll
    vertical: false
`,
			wantField: "nodes[0].vertical",
		},
		{
			name: "invalid scrollbarVisible",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: sc
    type: scroll
    scrollbarVisible: hover
`,
			wantField: "nodes[0].scrollbarVisible",
		},
		{
			name: "tabs missing tabs array",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: tb
    type: tabs
`,
			wantField: "nodes[0].tabs",
		},
		{
			name: "tab entry missing textKey",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: tb
    type: tabs
    tabs:
      - child:
          id: pg
          type: color_rect
`,
			wantField: "nodes[0].tabs[0].textKey",
		},
		{
			name: "tabs selected out of range",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: tb
    type: tabs
    selected: 2
    tabs:
      - textKey: a
`,
			wantField: "nodes[0].selected",
		},
		{
			name: "tabs child invalid field",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: tb
    type: tabs
    tabs:
      - textKey: a
        child:
          id: pg
          type: color_rect
          columns: 2
`,
			wantField: "nodes[0].tabs[0].child.columns",
		},
		{
			name: "aspect_box child invalid field",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: ab
    type: aspect_box
    child:
      id: inner
      type: label
      columns: 3
`,
			wantField: "nodes[0].child.columns",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatal("expected ParseScreen error, got nil")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if le.Field != tc.wantField {
				t.Fatalf("Field = %q, want %q (err=%v)", le.Field, tc.wantField, err)
			}
		})
	}
}

func TestScreenContainersResolveAndBuild(t *testing.T) {
	fsys := fstest.MapFS{
		"screens/parts/badge.screen.yaml": {Data: []byte(`version: 1
designWidth: 120
designHeight: 40
nodes:
  - id: title
    type: label
    textKey: badge.title
`)},
		"screens/parts/row.screen.yaml": {Data: []byte(`version: 1
designWidth: 200
designHeight: 40
nodes:
  - id: row_lbl
    type: label
    textKey: row.item
`)},
		"screens/host.screen.yaml": {Data: []byte(`version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: host_tabs
    type: tabs
    anchor: fill
    tabs:
      - textKey: host.tab1
        child:
          id: sc
          type: scroll
          child:
            id: badge_slot
            screen: screens/parts/badge.screen.yaml
      - textKey: host.tab2
        child:
          id: items_list
          type: list
          item: screens/parts/row.screen.yaml
`)},
	}
	doc, err := gamewidget.ParseScreen(fsys["screens/host.screen.yaml"].Data)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	if !doc.RefersToScreens() {
		t.Fatal("expected RefersToScreens() true for screen fragments inside tabs/scroll")
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return "tr:" + k },
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	tabs, ok := built.Widget("host_tabs").(*gamewidget.Tabs)
	if !ok || tabs.TabCount() != 2 {
		t.Fatalf("host_tabs = %T, want *gamewidget.Tabs with 2 tabs", built.Widget("host_tabs"))
	}
	if tabs.TabButton(0).Text != "tr:host.tab1" || tabs.TabButton(1).Text != "tr:host.tab2" {
		t.Fatalf("tab texts = (%q, %q)", tabs.TabButton(0).Text, tabs.TabButton(1).Text)
	}
	if _, ok := built.Widget("badge_slot/title").(*gamewidget.Label); !ok {
		t.Fatalf("expected resolved fragment label badge_slot/title inside scroll, got %T", built.Widget("badge_slot/title"))
	}
	if built.Widget("items_list") == nil {
		t.Fatal("expected items_list inside second tab page")
	}
}

func TestScreenCheckInspectsInsideContainersAndTabsAndScrollSafeArea(t *testing.T) {
	// 1. Check overflow inside inactive tab page, missing key on tab header, and touch target too small inside scroll.
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: tabs_box
    type: tabs
    anchor: top_left
    width: 300
    height: 220
    tabs:
      - textKey: tab.first
        child:
          id: scroll_box
          type: scroll
          child:
            id: grid_box
            type: grid
            columns: 1
            children:
              - id: tiny_atk
                type: touch_button
                textKey: btn.ok
                width: 30
                height: 30
                touchHitSize: 30
              - id: scrolled_wide
                type: color_rect
                width: 900
                height: 40
      - textKey: tab.missing_key
        child:
          id: inactive_flow
          type: flow
          children:
            - id: inactive_overflow_lbl
              type: label
              textKey: lbl.long
              width: 40
              height: 30
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}

	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {
				"tab.first": "First",
				"btn.ok":    "OK",
				"lbl.long":  "This string definitely overflows forty points",
			},
		},
	})

	codes := make(map[string][]gamewidget.ScreenIssueCode)
	for _, iss := range issues {
		codes[iss.NodeID] = append(codes[iss.NodeID], iss.Code)
	}

	if !slices.Contains(codes["tiny_atk"], gamewidget.IssueTouchAreaTooSmall) {
		t.Errorf("expected touch_area_too_small for tiny_atk inside scroll->grid; issues=%v", issues)
	}
	if !slices.Contains(codes["tabs_box"], gamewidget.IssueMissingTextKey) {
		t.Errorf("expected missing_text_key on tabs_box for tab.missing_key; issues=%v", issues)
	}
	if !slices.Contains(codes["inactive_overflow_lbl"], gamewidget.IssueTextOverflow) {
		t.Errorf("expected text_overflow on inactive tab page child inactive_overflow_lbl; issues=%v", issues)
	}
	if slices.Contains(codes["scrolled_wide"], gamewidget.IssueOutsideSafeArea) {
		t.Errorf("did not expect outside_safe_area for child inside scroll viewport; issues=%v", issues)
	}
}
