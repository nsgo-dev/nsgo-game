package gamewidget_test

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

func TestScreenV2ParseValidationAndRoundTrip(t *testing.T) {
	const v2YAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v2.json
version: 2
name: menu
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    anchor: bottom_center
    offset:
      "y": 24
    overrides:
      frame:
        width: 220
        background: '#2b3344'
      label:
        textKey: menu.play
        deviceClasses:
          - phone
          - desktop
`
	doc, err := gamewidget.ParseScreen([]byte(v2YAML))
	if err != nil {
		t.Fatalf("ParseScreen v2: %v", err)
	}
	if doc.Version != 2 || !doc.RefersToScreens() {
		t.Fatalf("version=%d refers=%v, want 2, true", doc.Version, doc.RefersToScreens())
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen v2: %v", err)
	}
	if string(encoded) != v2YAML {
		t.Fatalf("v2 round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, v2YAML)
	}
	// Second round-trip is byte-for-byte identical.
	doc2, err := gamewidget.ParseScreen(encoded)
	if err != nil {
		t.Fatalf("re-parse v2: %v", err)
	}
	encoded2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("re-encode v2: %v", err)
	}
	if !bytes.Equal(encoded, encoded2) {
		t.Fatalf("second round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded2, encoded)
	}

	invalid := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "slash in authored id v1",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play/label\n    type: label\n",
			want: "cannot contain '/'",
		},
		{
			name: "slash in authored id v2",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a/b\n    screen: screens/parts/btn.screen.yaml\n",
			want: "cannot contain '/'",
		},
		{
			name: "screen in version 1",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n",
			want: "requires version 2",
		},
		{
			name: "empty overrides in version 1",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    type: container\n    overrides: {}\n",
			want: "requires screen version 2",
		},
		{
			name: "both type and screen",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    type: button\n    screen: screens/parts/btn.screen.yaml\n",
			want: "cannot set both type",
		},
		{
			name: "overrides without screen",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    type: container\n    overrides:\n      label:\n        textKey: menu.play\n",
			want: "overrides without screen",
		},
		{
			name: "type inside override refused",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      label:\n        type: button\n",
			want: `unknown field "type"`,
		},
		{
			name: "children inside override refused",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      label:\n        children:\n          - id: x\n            type: label\n",
			want: `unknown field "children"`,
		},
		{
			name: "invalid screen path traversal",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: ../outside.screen.yaml\n",
			want: "invalid screen path",
		},
		{
			name: "invalid override target id with empty segment",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      /label:\n        textKey: menu.play\n",
			want: "invalid override target id",
		},
		{
			name: "invalid override color",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      label:\n        textColor: notacolor\n",
			want: "invalid textColor",
		},
		{
			name: "empty override scale refused",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      img:\n        scale: \"\"\n",
			want: "unknown scale",
		},
		{
			name: "negative override width",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      frame:\n        width: -10\n",
			want: "width must be non-negative",
		},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("ParseScreen accepted invalid YAML:\n%s", tc.yaml)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
		})
	}
}

func TestResolveScreenNestedInstancesOverridesBuildAndCheck(t *testing.T) {
	badgeYAML := `version: 1
designWidth: 24
designHeight: 24
nodes:
  - id: bg
    type: color_rect
    anchor: fill
    width: 24
    height: 24
    background: '#d9534f'
    cornerRadius: 6
  - id: count
    type: label
    anchor: center
    height: 16
    textKey: badge.default
    textColor: '#ffffff'
`
	bigButtonYAML := `version: 2
designWidth: 200
designHeight: 48
nodes:
  - id: frame
    type: button
    anchor: fill
    width: 180
    height: 44
    background: '#22304a'
    cornerRadius: 6
  - id: label
    type: label
    anchor: center
    width: 160
    height: 20
    textKey: ui.ok
    textColor: '#ffffff'
  - id: badge
    screen: screens/parts/badge.screen.yaml
    anchor: top_right
    offset:
      x: 4
      "y": 4
    overrides:
      count:
        textKey: badge.new
`
	menuYAML := `version: 2
name: menu
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    anchor: bottom_center
    offset:
      "y": 24
    overrides:
      frame:
        width: 220
        focusOrder: 1
      label:
        textKey: menu.play
        width: 200
      badge/count:
        textKey: menu.play_badge
  - id: quit
    screen: screens/parts/big_button.screen.yaml
    anchor: bottom_right
    offset:
      x: 16
      "y": 24
    overrides:
      frame:
        focusOrder: 2
      label:
        textKey: menu.quit
`
	fsys := fstest.MapFS{
		"screens/parts/badge.screen.yaml":      {Data: []byte(badgeYAML)},
		"screens/parts/big_button.screen.yaml": {Data: []byte(bigButtonYAML)},
		"screens/menu.screen.yaml":             {Data: []byte(menuYAML)},
	}

	doc, err := gamewidget.LoadScreenFS(fsys, "screens/menu.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS: %v", err)
	}
	// Unresolved screen is refused by BuildScreen.
	if _, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{}); !errors.Is(err, gamewidget.ErrUnresolvedScreen) {
		t.Fatalf("BuildScreen on unresolved doc = %v, want ErrUnresolvedScreen", err)
	}

	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	if resolved.RefersToScreens() {
		t.Fatal("resolved screen still refers to screen fragments")
	}
	// Original authored doc was not mutated and still round-trips with screen + overrides.
	if !doc.RefersToScreens() || doc.Nodes[0].Screen != "screens/parts/big_button.screen.yaml" {
		t.Fatalf("ResolveScreen mutated input doc: %+v", doc.Nodes[0])
	}

	var clicked []string
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{
		Text: func(key string) string {
			switch key {
			case "menu.play":
				return "Play Game"
			case "menu.quit":
				return "Quit"
			case "menu.play_badge":
				return "NEW"
			case "badge.new":
				return "!"
			default:
				return key
			}
		},
		OnClick: map[string]func(){
			"play/frame": func() { clicked = append(clicked, "play") },
			"quit/frame": func() { clicked = append(clicked, "quit") },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen on resolved doc: %v", err)
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	for _, id := range []string{
		"play", "play/frame", "play/label", "play/badge", "play/badge/bg", "play/badge/count",
		"quit", "quit/frame", "quit/label", "quit/badge", "quit/badge/bg", "quit/badge/count",
	} {
		if built.Widget(id) == nil {
			t.Fatalf("missing widget %q in BuiltScreen.Nodes", id)
		}
	}

	playLabel := built.Widget("play/label").(*gamewidget.Label)
	if playLabel.Text != "Play Game" {
		t.Fatalf("play/label text = %q, want %q", playLabel.Text, "Play Game")
	}
	playBadgeCount := built.Widget("play/badge/count").(*gamewidget.Label)
	if playBadgeCount.Text != "NEW" {
		t.Fatalf("play/badge/count text = %q, want %q", playBadgeCount.Text, "NEW")
	}
	quitBadgeCount := built.Widget("quit/badge/count").(*gamewidget.Label)
	if quitBadgeCount.Text != "!" {
		t.Fatalf("quit/badge/count text = %q, want %q", quitBadgeCount.Text, "!")
	}

	// Overridden width=220 on play/frame should size play container and play/frame to 220 pt wide, centered at bottom_center.
	playBounds := built.Widget("play").Bounds()
	if got := float32(playBounds.Size.Width); got != 220 {
		t.Fatalf("play container width = %v, want 220", got)
	}
	if got := float32(playBounds.Origin.X); got != (640-220)/2 {
		t.Fatalf("play container X = %v, want %v", got, float32(640-220)/2)
	}
	if got := float32(playBounds.Origin.Y); got != 360-24-44 {
		t.Fatalf("play container Y = %v, want %v", got, float32(360-24-44))
	}

	// OnClick wired by full prefixed ID.
	playBtn := built.Widget("play/frame").(*gamewidget.Button)
	if playBtn.OnClick == nil {
		t.Fatal("play/frame OnClick is nil")
	}
	playBtn.OnClick()
	if len(clicked) != 1 || clicked[0] != "play" {
		t.Fatalf("clicked = %v, want [play]", clicked)
	}

	// CheckScreen passes on clean resolved doc and reports missing keys on overridden text keys.
	cleanIssues := gamewidget.CheckScreen(resolved, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {
				"menu.play":       "Play",
				"menu.quit":       "Quit",
				"menu.play_badge": "3",
				"badge.new":       "!",
			},
		},
	})
	if len(cleanIssues) != 0 {
		t.Fatalf("expected no CheckScreen issues, got %+v", cleanIssues)
	}

	missingIssues := gamewidget.CheckScreen(resolved, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {
				"menu.quit": "Quit",
				"badge.new": "!",
			},
		},
	})
	foundPlayMissing := false
	foundBadgeMissing := false
	for _, iss := range missingIssues {
		if iss.Code == gamewidget.IssueMissingTextKey && iss.NodeID == "play/label" {
			foundPlayMissing = true
		}
		if iss.Code == gamewidget.IssueMissingTextKey && iss.NodeID == "play/badge/count" {
			foundBadgeMissing = true
		}
	}
	if !foundPlayMissing || !foundBadgeMissing {
		t.Fatalf("expected missing key issues for play/label and play/badge/count, got %+v", missingIssues)
	}

	// Resolved docs cannot be encoded as authored YAML because instanced IDs contain "/".
	if _, err := gamewidget.EncodeScreen(resolved); err == nil {
		t.Fatal("EncodeScreen accepted resolved doc containing '/' in node IDs")
	}
}

func TestResolveScreenErrors(t *testing.T) {
	t.Run("direct self cycle", func(t *testing.T) {
		selfYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    screen: screens/self.screen.yaml\n"
		fsys := fstest.MapFS{"screens/self.screen.yaml": {Data: []byte(selfYAML)}}
		doc, err := gamewidget.LoadScreenFS(fsys, "screens/self.screen.yaml")
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fsys)
		if err == nil || !strings.Contains(err.Error(), "screen cycle") {
			t.Fatalf("err = %v, want screen cycle", err)
		}
	})

	t.Run("indirect cycle", func(t *testing.T) {
		aYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: b\n    screen: screens/b.screen.yaml\n"
		bYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    screen: screens/a.screen.yaml\n"
		fsys := fstest.MapFS{
			"screens/a.screen.yaml": {Data: []byte(aYAML)},
			"screens/b.screen.yaml": {Data: []byte(bYAML)},
		}
		doc, err := gamewidget.LoadScreenFS(fsys, "screens/a.screen.yaml")
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fsys)
		if err == nil || !strings.Contains(err.Error(), "screen cycle") {
			t.Fatalf("err = %v, want screen cycle", err)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		mainYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/missing.screen.yaml\n"
		doc, err := gamewidget.ParseScreen([]byte(mainYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fstest.MapFS{})
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("err = %v, want fs.ErrNotExist", err)
		}
	})

	t.Run("unknown override ID", func(t *testing.T) {
		fragYAML := "version: 1\ndesignWidth: 100\ndesignHeight: 40\nnodes:\n  - id: label\n    type: label\n"
		mainYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      nonexistent:\n        textKey: menu.play\n"
		fsys := fstest.MapFS{"screens/parts/btn.screen.yaml": {Data: []byte(fragYAML)}}
		doc, err := gamewidget.ParseScreen([]byte(mainYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fsys)
		if err == nil || !strings.Contains(err.Error(), `overrides unknown node "nonexistent"`) {
			t.Fatalf("err = %v, want unknown node override error", err)
		}
		le, ok := loaderr.As(err)
		if !ok || le.Field != "nodes[0].overrides.nonexistent" {
			t.Fatalf("loaderr = %+v, want Field=nodes[0].overrides.nonexistent", le)
		}
	})

	t.Run("incompatible override field for target type", func(t *testing.T) {
		fragYAML := "version: 1\ndesignWidth: 100\ndesignHeight: 40\nnodes:\n  - id: bg\n    type: color_rect\n"
		mainYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      bg:\n        textKey: menu.play\n"
		fsys := fstest.MapFS{"screens/parts/btn.screen.yaml": {Data: []byte(fragYAML)}}
		doc, err := gamewidget.ParseScreen([]byte(mainYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fsys)
		if err == nil || !strings.Contains(err.Error(), "does not support textKey") {
			t.Fatalf("err = %v, want textKey unsupported error", err)
		}
		le, ok := loaderr.As(err)
		if !ok || le.Field != "nodes[0].overrides.bg.textKey" {
			t.Fatalf("loaderr = %+v, want Field=nodes[0].overrides.bg.textKey", le)
		}
	})

	t.Run("incompatible zero-value override field for target type", func(t *testing.T) {
		fragYAML := "version: 1\ndesignWidth: 100\ndesignHeight: 40\nnodes:\n  - id: bg\n    type: color_rect\n"
		cases := []struct {
			name      string
			override  string
			wantField string
			wantMsg   string
		}{
			{"empty textKey", "textKey: \"\"", "nodes[0].overrides.bg.textKey", "does not support textKey"},
			{"zero fontSize", "fontSize: 0", "nodes[0].overrides.bg.fontSize", "does not support fontSize"},
			{"false underline", "underline: false", "nodes[0].overrides.bg.underline", "does not support underline"},
			{"zero value", "value: 0", "nodes[0].overrides.bg.value", "does not support value"},
			{"empty titleKey", "titleKey: \"\"", "nodes[0].overrides.bg.titleKey", "does not support titleKey"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mainYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      bg:\n        " + tc.override + "\n"
				fsys := fstest.MapFS{"screens/parts/btn.screen.yaml": {Data: []byte(fragYAML)}}
				doc, err := gamewidget.ParseScreen([]byte(mainYAML))
				if err != nil {
					t.Fatal(err)
				}
				_, err = gamewidget.ResolveScreen(doc, fsys)
				if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
					t.Fatalf("err = %v, want %q", err, tc.wantMsg)
				}
				le, ok := loaderr.As(err)
				if !ok || le.Field != tc.wantField {
					t.Fatalf("loaderr = %+v, want Field=%s", le, tc.wantField)
				}
			})
		}
	})

	t.Run("disjoint deviceClasses via override", func(t *testing.T) {
		fragYAML := "version: 1\ndesignWidth: 100\ndesignHeight: 40\nnodes:\n  - id: label\n    type: label\n"
		mainYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    deviceClasses: [phone]\n    overrides:\n      label:\n        deviceClasses: [desktop]\n"
		fsys := fstest.MapFS{"screens/parts/btn.screen.yaml": {Data: []byte(fragYAML)}}
		doc, err := gamewidget.ParseScreen([]byte(mainYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fsys)
		if err == nil || !strings.Contains(err.Error(), "do not overlap parent deviceClasses") {
			t.Fatalf("err = %v, want disjoint deviceClasses error", err)
		}
	})

	t.Run("duplicate focusOrder across two instances", func(t *testing.T) {
		fragYAML := "version: 1\ndesignWidth: 100\ndesignHeight: 40\nnodes:\n  - id: btn\n    type: button\n    focusOrder: 1\n"
		mainYAML := "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    screen: screens/parts/btn.screen.yaml\n  - id: b\n    screen: screens/parts/btn.screen.yaml\n"
		fsys := fstest.MapFS{"screens/parts/btn.screen.yaml": {Data: []byte(fragYAML)}}
		doc, err := gamewidget.ParseScreen([]byte(mainYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = gamewidget.ResolveScreen(doc, fsys)
		if err == nil || !strings.Contains(err.Error(), "repeats focusOrder 1") {
			t.Fatalf("err = %v, want duplicate focusOrder error", err)
		}
	})
}

func TestResolveScreenPrefixesFragmentStateTargets(t *testing.T) {
	rowYAML := `version: 1
designWidth: 200
designHeight: 40
nodes:
  - id: row
    type: hbox
    anchor: center
    width: 200
    height: 40
    states:
      read:
        default: unread
        values:
          read:
            dot:
              visible: false
          unread: {}
    children:
      - id: dot
        type: color_rect
        width: 8
        height: 8
        background: '#f5b82e'
`
	menuYAML := `version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: first
    screen: screens/parts/row.screen.yaml
    anchor: center
`
	fsys := fstest.MapFS{
		"screens/parts/row.screen.yaml": {Data: []byte(rowYAML)},
		"screens/menu.screen.yaml":      {Data: []byte(menuYAML)},
	}
	doc, err := gamewidget.LoadScreenFS(fsys, "screens/menu.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS: %v", err)
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen with a stateful fragment: %v", err)
	}
	screen, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	screen.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	dot := screen.Widget("first/dot").(*gamewidget.ColorRect)
	if dot.Hidden {
		t.Fatal("first/dot should be visible in the default unread state")
	}
	if err := screen.SetState("first/row", "read", "read"); err != nil {
		t.Fatalf("SetState first/row read=read: %v", err)
	}
	if !dot.Hidden {
		t.Fatal("first/dot should be hidden after first/row read=read")
	}
}
