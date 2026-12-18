package gamewidget_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func boolPtr(v bool) *bool      { return &v }
func strPtr(v string) *string   { return &v }
func f32Ptr(v float32) *float32 { return &v }

type spyScreenClip struct {
	restarts int
	playing  bool
	done     bool
}

func (c *spyScreenClip) Play()              { c.playing = true }
func (c *spyScreenClip) Pause()             { c.playing = false }
func (c *spyScreenClip) Restart()           { c.restarts++; c.playing = true; c.done = false }
func (c *spyScreenClip) Seek(time.Duration) {}
func (c *spyScreenClip) Update(dt time.Duration) {
	if c.playing && dt > 0 {
		c.done = true
		c.playing = false
	}
}
func (c *spyScreenClip) Playing() bool { return c.playing }
func (c *spyScreenClip) Done() bool    { return c.done }

func TestScreenStatesParseValidateRoundTrip(t *testing.T) {
	const raw = `version: 1
name: mail
designWidth: 640
designHeight: 360
animations:
  mail_read: anims/mail_read.animation.yaml
nodes:
  - id: mail_row
    type: hbox
    anchor: center
    width: 360
    height: 44
    background: "#1c2230"
    states:
      read:
        default: unread
        transition: mail_read
        values:
          unread: {}
          read:
            dot: {visible: false}
            title: {textColor: "#8a8a8a"}
      reward:
        default: unclaimed
        values:
          unclaimed:
            claimed_tag: {visible: false}
          claimed:
            claim_button: {visible: false}
            claimed_tag: {visible: true, textKey: mail.claimed.done}
    children:
      - id: dot
        type: color_rect
        width: 8
        height: 8
        background: "#f5b82e"
      - id: title
        type: label
        width: 160
        height: 20
        textKey: mail.title
        textColor: "#ffffff"
      - id: claim_button
        type: button
        width: 72
        height: 24
        textKey: mail.claim
      - id: claimed_tag
        type: label
        width: 72
        height: 20
        textKey: mail.claimed
  - id: banner
    type: image
    anchor: top_center
    offset: {x: 0, y: 10}
    width: 120
    height: 32
    sprite: art/ui/banners.json
    spriteFrame: gold
    background: "#202430"
    states:
      outcome:
        default: win
        values:
          win: {}
          lose:
            banner:
              sprite: art/ui/banners.json
              spriteFrame: red
              background: "#441418"
              offset: {x: 4, y: 18}
              width: 140
              height: 40
`

	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}

	sets := doc.StateSets()
	if len(sets) != 3 {
		t.Fatalf("StateSets count = %d, want 3", len(sets))
	}
	if sets[0].NodeID != "mail_row" || sets[0].Set != "read" || sets[0].Default != "unread" || sets[0].Transition != "mail_read" {
		t.Fatalf("unexpected sets[0]: %+v", sets[0])
	}
	if !slices.Equal(sets[0].Values, []string{"read", "unread"}) {
		t.Fatalf("sets[0].Values = %v, want [read unread]", sets[0].Values)
	}
	if sets[1].NodeID != "mail_row" || sets[1].Set != "reward" || sets[1].Default != "unclaimed" {
		t.Fatalf("unexpected sets[1]: %+v", sets[1])
	}
	if sets[2].NodeID != "banner" || sets[2].Set != "outcome" || sets[2].Default != "win" {
		t.Fatalf("unexpected sets[2]: %+v", sets[2])
	}

	// Deterministic lossless round-trip.
	enc1, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen(1): %v", err)
	}
	doc2, err := gamewidget.ParseScreen(enc1)
	if err != nil {
		t.Fatalf("ParseScreen(enc1): %v", err)
	}
	enc2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("EncodeScreen(2): %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// Deep clone isolation.
	cloned := doc.Clone()
	*cloned.Nodes[0].States["read"].Values["read"]["title"].TextColor = "#000000"
	if got := *doc.Nodes[0].States["read"].Values["read"]["title"].TextColor; got != "#8a8a8a" {
		t.Fatalf("Clone aliased TextColor pointer: got %q, want #8a8a8a", got)
	}

	// Backward compatibility: screen without states emits no states key.
	plain, err := gamewidget.EncodeScreen(&gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{ID: "lbl", Type: gamewidget.NodeLabel, TextKey: "k"},
		},
	})
	if err != nil {
		t.Fatalf("EncodeScreen plain: %v", err)
	}
	if bytes.Contains(plain, []byte("states:")) {
		t.Fatalf("plain screen unexpectedly emitted states key:\n%s", plain)
	}
}

func TestScreenStatesValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{
			name: "unknown_node_id",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: hbox
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            ghost: {visible: false}
`,
			wantSub: `unknown node id "ghost"`,
		},
		{
			name: "target_outside_subtree",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: outsider
    type: label
    textKey: a
  - id: row
    type: hbox
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            outsider: {visible: false}
`,
			wantSub: `outside its subtree`,
		},
		{
			name: "unknown_override_field",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            row: {fontSize: 16}
`,
			wantSub: `fontSize`,
		},
		{
			name: "conflicting_sets_same_node",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: hbox
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            title: {textColor: "#8a8a8a"}
      highlight:
        default: off
        values:
          off: {}
          on:
            title: {textColor: "#ffcc00"}
    children:
      - id: title
        type: label
        textKey: a
`,
			wantSub: `conflicts with`,
		},
		{
			name: "conflicting_sets_ancestor_and_descendant",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: outer
    type: vbox
    states:
      theme:
        default: normal
        values:
          normal: {}
          muted:
            title: {textColor: "#777777"}
    children:
      - id: inner
        type: hbox
        states:
          read:
            default: unread
            values:
              unread: {}
              read:
                title: {textColor: "#8a8a8a"}
        children:
          - id: title
            type: label
            textKey: a
`,
			wantSub: `conflicts with`,
		},
		{
			name: "missing_default",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: label
    textKey: a
    states:
      s:
        values:
          a: {}
`,
			wantSub: `missing default`,
		},
		{
			name: "unknown_default_value",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: label
    textKey: a
    states:
      s:
        default: missing
        values:
          a: {}
`,
			wantSub: `not defined in values`,
		},
		{
			name: "empty_values",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: label
    textKey: a
    states:
      s:
        default: a
        values: {}
`,
			wantSub: `has no values`,
		},
		{
			name: "unknown_transition_clip",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: label
    textKey: a
    states:
      s:
        default: a
        transition: missing_clip
        values:
          a: {}
`,
			wantSub: `not declared in animations`,
		},
		{
			name: "unsupported_textKey_on_color_rect",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: box
    type: color_rect
    states:
      s:
        default: a
        values:
          a: {}
          b:
            box: {textKey: foo}
`,
			wantSub: `does not support textKey`,
		},
		{
			name: "unsupported_sprite_on_label",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            lbl: {sprite: art/x.png}
`,
			wantSub: `does not support sprite`,
		},
		{
			name: "spriteFrame_without_sprite",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: img
    type: image
    states:
      s:
        default: a
        values:
          a: {}
          b:
            img: {spriteFrame: red}
`,
			wantSub: `without sprite`,
		},
		{
			name: "unsupported_background_on_image_progress",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: bar
    type: image_progress
    states:
      s:
        default: a
        values:
          a: {}
          b:
            bar: {background: "#ff0000"}
`,
			wantSub: `does not support background`,
		},
		{
			name: "invalid_textColor",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            lbl: {textColor: "not-a-color"}
`,
			wantSub: `invalid textColor`,
		},
		{
			name: "invalid_background_empty",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            lbl: {background: ""}
`,
			wantSub: `invalid background`,
		},
		{
			name: "negative_width",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            lbl: {width: -4}
`,
			wantSub: `width must be non-negative`,
		},
		{
			name: "nan_height",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            lbl: {height: .nan}
`,
			wantSub: `height must be non-negative`,
		},
		{
			name: "inf_offset",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    textKey: a
    states:
      s:
        default: a
        values:
          a: {}
          b:
            lbl: {offset: {x: .inf, y: 0}}
`,
			wantSub: `offset.x must be finite`,
		},
		{
			name: "states_on_controller_reconnect",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: rc
    type: controller_reconnect
    states:
      s:
        default: a
        values:
          a: {}
`,
			wantSub: `does not support states`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}

	// Disjoint fields from two sets on the same node are allowed.
	const disjointYAML = `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: hbox
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            title: {textColor: "#8a8a8a"}
      compact:
        default: full
        values:
          full: {}
          narrow:
            title: {width: 100}
    children:
      - id: title
        type: label
        width: 180
        textKey: mail.title
`
	if _, err := gamewidget.ParseScreen([]byte(disjointYAML)); err != nil {
		t.Fatalf("expected disjoint state sets on same node to succeed, got: %v", err)
	}

	// Direct ValidateScreen NaN check.
	nan := float32(math.NaN())
	if err := gamewidget.ValidateScreen(&gamewidget.ScreenDoc{
		Version:      1,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:   "box",
				Type: gamewidget.NodeColorRect,
				States: map[string]gamewidget.ScreenStateSetDoc{
					"s": {
						Default: "a",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"a": {},
							"b": {"box": {Width: &nan}},
						},
					},
				},
			},
		},
	}); err == nil {
		t.Fatal("expected ValidateScreen to refuse NaN width override")
	}
}

func TestBuiltScreenSetStateAppliesAndRevertsAllFields(t *testing.T) {
	doc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:           "mail_row",
				Type:         gamewidget.NodeHBox,
				Anchor:       gamewidget.AnchorTopLeft,
				Offset:       &gamewidget.ScreenOffsetDoc{X: 20, Y: 30},
				Width:        300,
				Height:       40,
				Background:   "#1c2230",
				CornerRadius: 6,
				States: map[string]gamewidget.ScreenStateSetDoc{
					"read": {
						Default: "unread",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"unread": {},
							"read": {
								"mail_row": {
									Background: strPtr("#141820"),
									Offset:     &gamewidget.ScreenOffsetDoc{X: 28, Y: 34},
									Width:      f32Ptr(320),
									Height:     f32Ptr(48),
								},
								"dot": {
									Visible: boolPtr(false),
								},
								"title": {
									TextKey:   strPtr("mail.title.read"),
									TextColor: strPtr("#8a8a8a"),
									Offset:    &gamewidget.ScreenOffsetDoc{X: 6, Y: 2},
								},
								"icon": {
									Sprite:      strPtr("art/ui/mail.json"),
									SpriteFrame: strPtr("open"),
								},
							},
						},
					},
					"reward": {
						Default: "unclaimed",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"unclaimed": {
								"claimed_tag": {Visible: boolPtr(false)},
							},
							"claimed": {
								"claim_button": {Visible: boolPtr(false)},
								"claimed_tag":  {Visible: boolPtr(true)},
							},
						},
					},
				},
				Children: []gamewidget.ScreenNodeDoc{
					{ID: "dot", Type: gamewidget.NodeColorRect, Width: 8, Height: 8, Background: "#f5b82e"},
					{ID: "icon", Type: gamewidget.NodeImage, Width: 16, Height: 16, Sprite: "art/ui/mail.json", SpriteFrame: "sealed"},
					{ID: "title", Type: gamewidget.NodeLabel, Width: 140, Height: 20, TextKey: "mail.title.unread", TextColor: "#ffffff"},
					{ID: "claim_button", Type: gamewidget.NodeButton, Width: 60, Height: 24, TextKey: "mail.claim"},
					{ID: "claimed_tag", Type: gamewidget.NodeLabel, Width: 60, Height: 20, TextKey: "mail.claimed"},
				},
			},
		},
	}

	sprites := map[string]core.Bounds{
		"art/ui/mail.json#sealed": {Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 16, Height: 16}},
		"art/ui/mail.json#open":   {Origin: core.Point{X: 16, Y: 0}, Size: core.Size{Width: 16, Height: 16}},
	}
	cat := l10n.NewCatalog("en")
	cat.Set("en", "mail.title.unread", "Welcome Gift!")
	cat.Set("en", "mail.title.read", "Welcome Gift (Read)")
	cat.Set("en", "mail.claim", "Claim")
	cat.Set("en", "mail.claimed", "Claimed")
	cat.Set("zh-Hans", "mail.title.unread", "欢迎礼包！")
	cat.Set("zh-Hans", "mail.title.read", "欢迎礼包（已读）")
	cat.Set("zh-Hans", "mail.claim", "领取")
	cat.Set("zh-Hans", "mail.claimed", "已领取")

	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Catalog: cat,
		Locale:  "en",
		Sprites: func(path, frame string) (core.ImageSource, core.Bounds, bool) {
			b, ok := sprites[path+"#"+frame]
			return core.ImageSource{}, b, ok
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}

	viewportBounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	screen.Layout(viewportBounds)

	row := screen.Widget("mail_row").(*gamewidget.HBox)
	dot := screen.Widget("dot").(*gamewidget.ColorRect)
	icon := screen.Widget("icon").(*gamewidget.Image)
	title := screen.Widget("title").(*gamewidget.Label)
	claimBtn := screen.Widget("claim_button").(*gamewidget.Button)
	claimedTag := screen.Widget("claimed_tag").(*gamewidget.Label)

	// Initial defaults: read=unread, reward=unclaimed (so claimed_tag is hidden by default override!).
	if got := screen.State("mail_row", "read"); got != "unread" {
		t.Fatalf("initial read state = %q, want unread", got)
	}
	if got := screen.State("mail_row", "reward"); got != "unclaimed" {
		t.Fatalf("initial reward state = %q, want unclaimed", got)
	}
	if dot.Hidden {
		t.Fatal("dot should be visible in unread state")
	}
	if !claimedTag.Hidden {
		t.Fatal("claimed_tag should be hidden in default unclaimed state")
	}
	if claimBtn.Hidden {
		t.Fatal("claim_button should be visible in unclaimed state")
	}
	if title.Text != "Welcome Gift!" {
		t.Fatalf("initial title.Text = %q, want Welcome Gift!", title.Text)
	}
	wantWhite, _ := core.ParseColor("#ffffff")
	if title.Color != wantWhite {
		t.Fatalf("initial title.Color = %v, want %v", title.Color, wantWhite)
	}
	if icon.SpriteFrame != "sealed" || icon.Src.Origin.X != 0 {
		t.Fatalf("initial icon = (%q, x=%v), want (sealed, 0)", icon.SpriteFrame, icon.Src.Origin.X)
	}
	baseRowBounds := row.Bounds()
	if baseRowBounds.Origin.X != 20 || baseRowBounds.Origin.Y != 30 || baseRowBounds.Size.Width != 300 || baseRowBounds.Size.Height != 40 {
		t.Fatalf("initial row bounds = %+v, want (20,30,300,40)", baseRowBounds)
	}

	// Switch read -> read.
	if err := screen.SetState("mail_row", "read", "read"); err != nil {
		t.Fatalf("SetState read=read: %v", err)
	}
	screen.Layout(viewportBounds)

	if screen.State("mail_row", "read") != "read" {
		t.Fatalf("read state = %q, want read", screen.State("mail_row", "read"))
	}
	if !dot.Hidden {
		t.Fatal("dot should be hidden in read state")
	}
	if title.Text != "Welcome Gift (Read)" {
		t.Fatalf("title.Text in read state = %q, want Welcome Gift (Read)", title.Text)
	}
	wantGrey, _ := core.ParseColor("#8a8a8a")
	if title.Color != wantGrey {
		t.Fatalf("title.Color in read state = %v, want %v", title.Color, wantGrey)
	}
	if title.Transform.X != 6 || title.Transform.Y != 2 {
		t.Fatalf("title transform offset = (%v,%v), want (6,2)", title.Transform.X, title.Transform.Y)
	}
	if icon.SpriteFrame != "open" || icon.Src.Origin.X != 16 {
		t.Fatalf("icon in read state = (%q, x=%v), want (open, 16)", icon.SpriteFrame, icon.Src.Origin.X)
	}
	readRowBounds := row.Bounds()
	if readRowBounds.Origin.X != 28 || readRowBounds.Origin.Y != 34 || readRowBounds.Size.Width != 320 || readRowBounds.Size.Height != 48 {
		t.Fatalf("row bounds in read state = %+v, want (28,34,320,48)", readRowBounds)
	}
	// reward state remained independent!
	if claimBtn.Hidden || !claimedTag.Hidden {
		t.Fatal("switching read state must not alter reward-controlled nodes")
	}

	// Switching locale while in read state must resolve the active state's textKey!
	screen.ApplyCatalog(cat, "zh-Hans")
	if title.Text != "欢迎礼包（已读）" {
		t.Fatalf("ApplyCatalog while in read state gave %q, want 欢迎礼包（已读）", title.Text)
	}
	screen.ApplyCatalog(cat, "en")

	// Switch reward -> claimed independently.
	if err := screen.SetState("mail_row", "reward", "claimed"); err != nil {
		t.Fatalf("SetState reward=claimed: %v", err)
	}
	if !claimBtn.Hidden || claimedTag.Hidden {
		t.Fatal("reward=claimed should hide claim_button and show claimed_tag")
	}
	if !dot.Hidden || title.Color != wantGrey {
		t.Fatal("switching reward must preserve active read overrides")
	}

	// Revert read -> unread: every read override must revert cleanly while reward stays claimed!
	if err := screen.SetState("mail_row", "read", "unread"); err != nil {
		t.Fatalf("SetState read=unread: %v", err)
	}
	screen.Layout(viewportBounds)

	if dot.Hidden {
		t.Fatal("dot should revert to visible in unread state")
	}
	if title.Text != "Welcome Gift!" {
		t.Fatalf("title.Text after revert = %q, want Welcome Gift!", title.Text)
	}
	if title.Color != wantWhite {
		t.Fatalf("title.Color after revert = %v, want %v", title.Color, wantWhite)
	}
	if title.Transform.X != 0 || title.Transform.Y != 0 {
		t.Fatalf("title transform offset after revert = (%v,%v), want (0,0)", title.Transform.X, title.Transform.Y)
	}
	if icon.SpriteFrame != "sealed" || icon.Src.Origin.X != 0 {
		t.Fatalf("icon after revert = (%q, x=%v), want (sealed, 0)", icon.SpriteFrame, icon.Src.Origin.X)
	}
	if got := row.Bounds(); got != baseRowBounds {
		t.Fatalf("row bounds after revert = %+v, want %+v", got, baseRowBounds)
	}
	if !claimBtn.Hidden || claimedTag.Hidden {
		t.Fatal("reverting read must preserve reward=claimed")
	}

	// Unknown node / set / value errors.
	if err := screen.SetState("missing", "read", "read"); err == nil {
		t.Fatal("expected error for unknown node")
	}
	if err := screen.SetState("mail_row", "missing", "read"); err == nil {
		t.Fatal("expected error for unknown state set")
	}
	if err := screen.SetState("mail_row", "read", "missing"); err == nil {
		t.Fatal("expected error for unknown state value")
	}
	if got := screen.State("mail_row", "missing"); got != "" {
		t.Fatalf("State for unknown set = %q, want empty", got)
	}
	var nilScreen *gamewidget.BuiltScreen
	if err := nilScreen.SetState("mail_row", "read", "read"); err == nil {
		t.Fatal("expected error on nil BuiltScreen")
	}
	if nilScreen.State("mail_row", "read") != "" {
		t.Fatal("expected empty State on nil BuiltScreen")
	}
}

func TestBuiltScreenSetStateCoexistsWithDeviceClass(t *testing.T) {
	doc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:   "hud_root",
				Type: gamewidget.NodeContainer,
				States: map[string]gamewidget.ScreenStateSetDoc{
					"combat": {
						Default: "idle",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"idle":   {"attack_btn": {Visible: boolPtr(false)}},
							"active": {"attack_btn": {Visible: boolPtr(true)}},
						},
					},
				},
				Children: []gamewidget.ScreenNodeDoc{
					{
						ID:            "attack_btn",
						Type:          gamewidget.NodeTouchButton,
						Anchor:        gamewidget.AnchorBottomRight,
						Width:         52,
						Height:        52,
						TouchHitSize:  56,
						DeviceClasses: []gamewidget.DeviceClass{gamewidget.DevicePhone},
					},
				},
			},
		},
	}

	// Start on desktop: attack_btn is filtered out by deviceClasses.
	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{DeviceClass: gamewidget.DeviceDesktop})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	btn := screen.Widget("attack_btn").(*gamewidget.TouchButton)
	if !btn.Hidden {
		t.Fatal("attack_btn must start hidden on desktop")
	}

	// Switching combat -> active sets visible: true, but MUST NOT unhide on desktop!
	if err := screen.SetState("hud_root", "combat", "active"); err != nil {
		t.Fatalf("SetState active: %v", err)
	}
	if !btn.Hidden {
		t.Fatal("SetState visible=true must never unhide a device-filtered node on desktop")
	}

	// Moving to phone should now show attack_btn because combat state is active.
	screen.SetDeviceClass(gamewidget.DevicePhone)
	if btn.Hidden {
		t.Fatal("attack_btn should become visible on phone while combat=active")
	}

	// Switching to idle hides it on phone.
	if err := screen.SetState("hud_root", "combat", "idle"); err != nil {
		t.Fatalf("SetState idle: %v", err)
	}
	if !btn.Hidden {
		t.Fatal("attack_btn should be hidden on phone while combat=idle")
	}

	// Round-trip through desktop and back to phone keeps combat=idle hidden.
	screen.SetDeviceClass(gamewidget.DeviceDesktop)
	screen.SetDeviceClass(gamewidget.DevicePhone)
	if !btn.Hidden {
		t.Fatal("attack_btn must remain hidden on phone while combat=idle")
	}
}

func TestBuiltScreenSetStateTransitionClip(t *testing.T) {
	doc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Animations: map[string]string{
			"mail_read": "anims/mail_read.animation.yaml",
		},
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:   "mail_row",
				Type: gamewidget.NodeHBox,
				States: map[string]gamewidget.ScreenStateSetDoc{
					"read": {
						Default:    "unread",
						Transition: "mail_read",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"unread": {},
							"read":   {"dot": {Visible: boolPtr(false)}},
						},
					},
				},
				Children: []gamewidget.ScreenNodeDoc{
					{ID: "dot", Type: gamewidget.NodeColorRect, Width: 8, Height: 8, Background: "#f5b82e"},
				},
			},
		},
	}

	// Without registered clip, SetState switches instantly without error.
	instant, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen instant: %v", err)
	}
	if err := instant.SetState("mail_row", "read", "read"); err != nil {
		t.Fatalf("SetState instant: %v", err)
	}
	if !instant.Widget("dot").(*gamewidget.ColorRect).Hidden {
		t.Fatal("instant SetState should apply override")
	}

	// With registered clip, SetState plays transition only when state value actually changes.
	spy := &spyScreenClip{}
	animated, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Animations: func(_ *gamewidget.BuiltScreen, name, _ string) (gamewidget.ScreenClip, error) {
			if name == "mail_read" {
				return spy, nil
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen animated: %v", err)
	}
	if spy.restarts != 0 {
		t.Fatalf("default state init must not play transition, restarts=%d", spy.restarts)
	}
	if err := animated.SetState("mail_row", "read", "unread"); err != nil {
		t.Fatalf("SetState no-op: %v", err)
	}
	if spy.restarts != 0 {
		t.Fatalf("no-op SetState must not play transition, restarts=%d", spy.restarts)
	}
	if err := animated.SetState("mail_row", "read", "read"); err != nil {
		t.Fatalf("SetState read: %v", err)
	}
	if spy.restarts != 1 || !spy.Playing() {
		t.Fatalf("SetState change should play transition once, restarts=%d playing=%v", spy.restarts, spy.Playing())
	}
}

func TestCheckScreenNamedStates(t *testing.T) {
	safeFalse := false
	doc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:         "unrelated_overflow",
				Type:       gamewidget.NodeLabel,
				Anchor:     gamewidget.AnchorBottomLeft,
				Width:      30,
				Height:     18,
				TextKey:    "common.long",
				TextColor:  "#ffffff",
				Background: "#101216",
			},
			{
				ID:         "mail_row",
				Type:       gamewidget.NodeHBox,
				Anchor:     gamewidget.AnchorCenter,
				Width:      320,
				Height:     44,
				Background: "#1c2230",
				States: map[string]gamewidget.ScreenStateSetDoc{
					"read": {
						Default: "unread",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"unread": {},
							"read": {
								"title": {
									TextKey:   strPtr("mail.read.long"),
									TextColor: strPtr("#303848"),
								},
							},
						},
					},
					"reward": {
						Default: "unclaimed",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"unclaimed": {
								"claimed_tag": {Visible: boolPtr(false)},
							},
							"claimed": {
								"claimed_tag": {Visible: boolPtr(true)},
								"missing_lbl": {TextKey: strPtr("mail.missing.key")},
							},
						},
					},
				},
				Children: []gamewidget.ScreenNodeDoc{
					{ID: "title", Type: gamewidget.NodeLabel, Width: 100, Height: 20, TextKey: "mail.short", TextColor: "#ffffff"},
					{ID: "claimed_tag", Type: gamewidget.NodeLabel, Width: 40, Height: 20, TextKey: "mail.claimed.overflow", TextColor: "#ffffff"},
					{ID: "missing_lbl", Type: gamewidget.NodeLabel, Width: 120, Height: 20, TextKey: "mail.ok", TextColor: "#ffffff"},
				},
			},
			{
				ID:         "banner",
				Type:       gamewidget.NodeLabel,
				Anchor:     gamewidget.AnchorTopLeft,
				SafeArea:   &safeFalse,
				Offset:     &gamewidget.ScreenOffsetDoc{X: 120, Y: 60},
				Width:      80,
				Height:     20,
				TextKey:    "mail.ok",
				TextColor:  "#ffffff",
				Background: "#101216",
				States: map[string]gamewidget.ScreenStateSetDoc{
					"alert": {
						Default: "off",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"off": {},
							"on": {
								"banner": {Offset: &gamewidget.ScreenOffsetDoc{X: 4, Y: 4}},
							},
						},
					},
				},
			},
		},
	}

	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {
				"common.long":           "Overflowing in default state",
				"mail.short":            "Hi",
				"mail.read.long":        "This read state title definitely overflows 100 points",
				"mail.claimed.overflow": "Claimed reward badge",
				"mail.ok":               "OK",
			},
		},
	})

	var (
		unrelatedCount   int
		readOverflow     *gamewidget.ScreenIssue
		readLowContrast  *gamewidget.ScreenIssue
		claimedOverflow  *gamewidget.ScreenIssue
		missingStateKey  *gamewidget.ScreenIssue
		alertTitleBarHit *gamewidget.ScreenIssue
	)
	for i := range issues {
		iss := &issues[i]
		switch {
		case iss.NodeID == "unrelated_overflow" && iss.Code == gamewidget.IssueTextOverflow:
			unrelatedCount++
		case iss.NodeID == "title" && iss.Code == gamewidget.IssueTextOverflow && iss.State == "mail_row.read=read":
			readOverflow = iss
		case iss.NodeID == "title" && iss.Code == gamewidget.IssueLowContrast && iss.State == "mail_row.read=read":
			readLowContrast = iss
		case iss.NodeID == "claimed_tag" && iss.Code == gamewidget.IssueTextOverflow && iss.State == "mail_row.reward=claimed":
			claimedOverflow = iss
		case iss.NodeID == "missing_lbl" && iss.Code == gamewidget.IssueMissingTextKey && iss.State == "mail_row.reward=claimed":
			missingStateKey = iss
		case iss.NodeID == "banner" && iss.Code == gamewidget.IssueTitleBarOverlap && iss.State == "banner.alert=on":
			alertTitleBarHit = iss
		}
	}

	if unrelatedCount != 1 {
		t.Fatalf("unrelated_overflow reported %d times, want exactly 1 (no duplication across non-default states)", unrelatedCount)
	}
	if readOverflow == nil {
		t.Fatalf("expected text overflow in state mail_row.read=read; got issues: %+v", issues)
	}
	if !slices.Contains(readOverflow.NodePath, "states") || !slices.Contains(readOverflow.NodePath, "textKey") {
		t.Fatalf("readOverflow.NodePath = %v, want path into states...textKey", readOverflow.NodePath)
	}
	if readLowContrast == nil {
		t.Fatalf("expected low contrast in state mail_row.read=read; got issues: %+v", issues)
	}
	if !slices.Contains(readLowContrast.NodePath, "textColor") {
		t.Fatalf("readLowContrast.NodePath = %v, want textColor", readLowContrast.NodePath)
	}
	if claimedOverflow == nil {
		t.Fatalf("expected text overflow on claimed_tag when unhidden in mail_row.reward=claimed; got issues: %+v", issues)
	}
	if missingStateKey == nil {
		t.Fatalf("expected missing_text_key in mail_row.reward=claimed; got issues: %+v", issues)
	}
	if alertTitleBarHit == nil {
		t.Fatalf("expected title_bar_overlap in banner.alert=on; got issues: %+v", issues)
	}
}

func TestCheckScreenNamedStatesRevertedBaseMissingTextKey(t *testing.T) {
	doc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:         "unrelated_missing",
				Type:       gamewidget.NodeLabel,
				Anchor:     gamewidget.AnchorBottomLeft,
				Width:      120,
				Height:     20,
				TextKey:    "common.missing",
				TextColor:  "#ffffff",
				Background: "#101216",
			},
			{
				ID:         "title",
				Type:       gamewidget.NodeLabel,
				Anchor:     gamewidget.AnchorCenter,
				Width:      120,
				Height:     20,
				TextKey:    "mail.missing.base",
				TextColor:  "#ffffff",
				Background: "#101216",
				States: map[string]gamewidget.ScreenStateSetDoc{
					"read": {
						Default: "read",
						Values: map[string]map[string]gamewidget.ScreenNodeOverrideDoc{
							"read":   {"title": {TextKey: strPtr("mail.ok")}},
							"unread": {},
						},
					},
				},
			},
		},
	}

	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {"mail.ok": "OK"},
		},
	})

	var unrelatedCount int
	var revertedMissing *gamewidget.ScreenIssue
	for i := range issues {
		iss := &issues[i]
		if iss.Code != gamewidget.IssueMissingTextKey {
			continue
		}
		if iss.NodeID == "unrelated_missing" {
			unrelatedCount++
		}
		if iss.NodeID == "title" && iss.State == "title.read=unread" {
			revertedMissing = iss
		}
	}
	if unrelatedCount != 1 {
		t.Fatalf("unrelated_missing reported %d times, want 1", unrelatedCount)
	}
	if revertedMissing == nil {
		t.Fatalf("expected missing_text_key when non-default state reverts to missing base textKey; got issues: %+v", issues)
	}
	if !strings.Contains(revertedMissing.Message, "mail.missing.base") {
		t.Fatalf("revertedMissing.Message = %q, want mail.missing.base", revertedMissing.Message)
	}
}

func TestScreenStatesScreenshots(t *testing.T) {
	screenYAML := []byte(`version: 1
name: mail_inbox
designWidth: 640
designHeight: 360
nodes:
  - id: bg
    type: color_rect
    anchor: fill
    background: "#0f172a"
  - id: header
    type: label
    anchor: top_center
    offset:
      "y": 42
    width: 440
    height: 28
    textKey: mail.header
    fontSize: 18
    textColor: "#f8fafc"
  - id: mail_row
    type: hbox
    anchor: center
    width: 460
    height: 64
    padding:
      top: 14
      right: 18
      bottom: 14
      left: 18
    spacing: 14
    background: "#1e293b"
    cornerRadius: 10
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            mail_row:
              background: "#141b29"
            dot:
              visible: false
            title:
              textColor: "#8a94a6"
      reward:
        default: unclaimed
        values:
          unclaimed:
            claimed_tag:
              visible: false
          claimed:
            claim_button:
              visible: false
            claimed_tag:
              visible: true
    children:
      - id: dot
        type: color_rect
        width: 10
        height: 10
        background: "#f5b82e"
        cornerRadius: 5
      - id: title
        type: label
        width: 260
        height: 26
        textKey: mail.welcome.title
        fontSize: 15
        textColor: "#f8fafc"
      - id: claim_button
        type: button
        width: 110
        height: 32
        textKey: mail.claim
        fontSize: 13
        textColor: "#ffffff"
        background: "#2563eb"
        cornerRadius: 6
      - id: claimed_tag
        type: label
        width: 110
        height: 26
        textKey: mail.claimed
        fontSize: 13
        textColor: "#86efac"
        background: "#14532d"
        cornerRadius: 6
        padding:
          top: 4
          right: 10
          bottom: 4
          left: 10
  - id: caption
    type: label
    anchor: bottom_center
    offset:
      "y": 44
    width: 460
    height: 22
    textKey: mail.state.unread
    fontSize: 12
    textColor: "#94a3b8"
    states:
      mode:
        default: unread
        values:
          unread: {}
          read:
            caption:
              textKey: mail.state.read
`)

	doc, err := gamewidget.ParseScreen(screenYAML)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	texts := map[string]string{
		"mail.header":        "INBOX · NAMED NODE STATES",
		"mail.welcome.title": "Guild Raid Rewards",
		"mail.claim":         "Claim",
		"mail.claimed":       "Claimed ✓",
		"mail.state.unread":  "State: read=unread · reward=unclaimed",
		"mail.state.read":    "State: read=read · reward=claimed",
	}
	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return texts[k] },
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}

	var redrawSig *core.Signal[int]
	const w, h = 640, 360
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "screen-states-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				screen.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("screen-states/before")

	app.Post(func() {
		if err := screen.SetState("mail_row", "read", "read"); err != nil {
			t.Errorf("SetState read: %v", err)
		}
		if err := screen.SetState("mail_row", "reward", "claimed"); err != nil {
			t.Errorf("SetState reward: %v", err)
		}
		if err := screen.SetState("caption", "mode", "read"); err != nil {
			t.Errorf("SetState caption: %v", err)
		}
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("screen-states/after")
}

func TestCheckScreenNamedStatesOutsideSafeArea(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: badge
    type: label
    anchor: top_left
    offset: {x: 16, y: 12}
    width: 120
    height: 30
    textKey: ui.badge
    states:
      mode:
        default: normal
        values:
          normal: {}
          pushed:
            badge:
              offset: {x: -40, y: 12}
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Devices: []gamewidget.DeviceProfile{
			{
				Name:     "Phone",
				Class:    gamewidget.DevicePhone,
				Width:    844,
				Height:   390,
				SafeArea: core.Edges{Left: 44, Right: 44, Top: 0, Bottom: 21},
			},
		},
	})
	var safeIssues []gamewidget.ScreenIssue
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueOutsideSafeArea {
			safeIssues = append(safeIssues, iss)
		}
	}
	if len(safeIssues) != 1 {
		t.Fatalf("got %d outside_safe_area issues (%+v), want 1 (only in non-default state)", len(safeIssues), safeIssues)
	}
	if safeIssues[0].State != "badge.mode=pushed" {
		t.Fatalf("State = %q, want %q", safeIssues[0].State, "badge.mode=pushed")
	}
	wantPath := []string{"nodes", "0", "states", "mode", "values", "pushed", "badge", "offset"}
	if !slices.Equal(safeIssues[0].NodePath, wantPath) {
		t.Fatalf("NodePath = %v, want %v", safeIssues[0].NodePath, wantPath)
	}
}

func TestBuiltScreenStateOverridesOnScrollList(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: mail_list
    type: list
    item: rows/mail_item.screen.yaml
    width: 240
    height: 180
    background: "#111111"
    states:
      mode:
        default: compact
        values:
          compact: {}
          expanded:
            mail_list:
              width: 360
              height: 280
              background: "#223344"
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	fsys := fstest.MapFS{
		"rows/mail_item.screen.yaml": &fstest.MapFile{
			Data: []byte("version: 1\ndesignWidth: 200\ndesignHeight: 32\nnodes:\n  - id: title\n    type: label\n    textKey: row.title\n"),
		},
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	sl, ok := built.Widget("mail_list").(*gamewidget.ScrollList)
	if !ok {
		t.Fatalf("mail_list widget = %T, want *gamewidget.ScrollList", built.Widget("mail_list"))
	}
	if sl.Width != 240 || sl.Height != 180 {
		t.Fatalf("initial size = (%v, %v), want (240, 180)", sl.Width, sl.Height)
	}
	if err := built.SetState("mail_list", "mode", "expanded"); err != nil {
		t.Fatalf("SetState expanded: %v", err)
	}
	if sl.Width != 360 || sl.Height != 280 {
		t.Fatalf("expanded size = (%v, %v), want (360, 280)", sl.Width, sl.Height)
	}
	wantBG, _ := core.ParseColor("#223344")
	if sl.Background != wantBG {
		t.Fatalf("expanded background = %v, want %v", sl.Background, wantBG)
	}
	if err := built.SetState("mail_list", "mode", "compact"); err != nil {
		t.Fatalf("SetState compact: %v", err)
	}
	wantBaseBG, _ := core.ParseColor("#111111")
	if sl.Width != 240 || sl.Height != 180 || sl.Background != wantBaseBG {
		t.Fatalf("reverted = (%v, %v, %v), want (240, 180, %v)", sl.Width, sl.Height, sl.Background, wantBaseBG)
	}
}

func TestBuiltScreenStateOverridesOnProgressBarSliderAndToggle(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: controls
    type: vbox
    width: 320
    height: 200
    states:
      mode:
        default: normal
        values:
          normal: {}
          boosted:
            hp:
              textKey: hud.hp_boost
              textColor: "#00ff00"
              background: "#223344"
              width: 260
              height: 28
            vol:
              textKey: hud.vol_boost
              textColor: "#ffcc00"
              background: "#334455"
              width: 240
              height: 36
            mute:
              textKey: hud.mute_boost
              textColor: "#ff6666"
              background: "#442222"
              width: 220
              height: 34
    children:
      - id: hp
        type: progress_bar
        width: 200
        height: 20
        textKey: hud.hp
        textColor: "#ffffff"
        background: "#111111"
      - id: vol
        type: slider
        width: 180
        height: 28
        textKey: hud.vol
        textColor: "#eeeeee"
        background: "#181818"
      - id: mute
        type: toggle
        width: 160
        height: 24
        textKey: hud.mute
        textColor: "#dddddd"
        background: "#202020"
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}

	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return "en:" + k },
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	hp := built.Widget("hp").(*gamewidget.ProgressBar)
	vol := built.Widget("vol").(*gamewidget.Slider)
	mute := built.Widget("mute").(*gamewidget.Toggle)

	if err := built.SetState("controls", "mode", "boosted"); err != nil {
		t.Fatalf("SetState boosted: %v", err)
	}
	wantGreen, _ := core.ParseColor("#00ff00")
	wantTrack, _ := core.ParseColor("#223344")
	if hp.Label != "en:hud.hp_boost" || hp.TextColor != wantGreen || hp.TrackColor != wantTrack || hp.Width != 260 || hp.Height != 28 {
		t.Fatalf("boosted hp = %+v", hp)
	}
	wantYellow, _ := core.ParseColor("#ffcc00")
	wantVolBG, _ := core.ParseColor("#334455")
	if vol.Label != "en:hud.vol_boost" || vol.TextColor != wantYellow || vol.Background != wantVolBG || vol.Width != 240 || vol.Height != 36 {
		t.Fatalf("boosted vol = %+v", vol)
	}
	wantRed, _ := core.ParseColor("#ff6666")
	wantMuteBG, _ := core.ParseColor("#442222")
	if mute.Label != "en:hud.mute_boost" || mute.TextColor != wantRed || mute.Background != wantMuteBG || mute.Width != 220 || mute.Height != 34 {
		t.Fatalf("boosted mute = %+v", mute)
	}

	// Locale switch preserves active state textKey overrides.
	built.SetTextLookup(func(k string) string { return "zh:" + k })
	if hp.Label != "zh:hud.hp_boost" || vol.Label != "zh:hud.vol_boost" || mute.Label != "zh:hud.mute_boost" {
		t.Fatalf("after locale switch: hp=%q vol=%q mute=%q", hp.Label, vol.Label, mute.Label)
	}

	// Reverting back to default restores base labels, colors, and sizes.
	if err := built.SetState("controls", "mode", "normal"); err != nil {
		t.Fatalf("SetState normal: %v", err)
	}
	wantBaseHPText, _ := core.ParseColor("#ffffff")
	wantBaseHPBG, _ := core.ParseColor("#111111")
	if hp.Label != "zh:hud.hp" || hp.TextColor != wantBaseHPText || hp.TrackColor != wantBaseHPBG || hp.Width != 200 || hp.Height != 20 {
		t.Fatalf("reverted hp = %+v", hp)
	}
	wantBaseVolText, _ := core.ParseColor("#eeeeee")
	wantBaseVolBG, _ := core.ParseColor("#181818")
	if vol.Label != "zh:hud.vol" || vol.TextColor != wantBaseVolText || vol.Background != wantBaseVolBG || vol.Width != 180 || vol.Height != 28 {
		t.Fatalf("reverted vol = %+v", vol)
	}
	wantBaseMuteText, _ := core.ParseColor("#dddddd")
	wantBaseMuteBG, _ := core.ParseColor("#202020")
	if mute.Label != "zh:hud.mute" || mute.TextColor != wantBaseMuteText || mute.Background != wantBaseMuteBG || mute.Width != 160 || mute.Height != 24 {
		t.Fatalf("reverted mute = %+v", mute)
	}
}

type dummyStateCustomWidget struct{}

func (dummyStateCustomWidget) Measure(gamewidget.MeasureContext) core.Size {
	return core.Size{Width: 48, Height: 48}
}

func (dummyStateCustomWidget) Draw(*core.Drawing, core.Bounds, gamewidget.WidgetState, *gamewidget.Theme) {
}

func TestBuiltScreenAndCheckScreenNamedStatesCustomNode(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: hud
    type: container
    anchor: fill
    states:
      zoom:
        default: compact
        values:
          compact: {}
          expanded:
            radar:
              width: 120
              height: 120
              offset:
                x: -40
                "y": 0
          hidden:
            radar:
              visible: false
    children:
      - id: radar
        type: custom
        kind: minimap
        anchor: top_left
        width: 48
        height: 48
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}

	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Custom: map[string]func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget{
			"minimap": func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget { return dummyStateCustomWidget{} },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	radar := built.Widget("radar").(*gamewidget.Custom)
	if radar.Hidden || radar.Width != 48 || radar.Height != 48 {
		t.Fatalf("compact radar = %+v", radar)
	}

	if err := built.SetState("hud", "zoom", "expanded"); err != nil {
		t.Fatalf("SetState expanded: %v", err)
	}
	if radar.Hidden || radar.Width != 120 || radar.Height != 120 {
		t.Fatalf("expanded radar = %+v", radar)
	}

	if err := built.SetState("hud", "zoom", "hidden"); err != nil {
		t.Fatalf("SetState hidden: %v", err)
	}
	if !radar.Hidden {
		t.Fatal("hidden state should hide custom widget")
	}

	if err := built.SetState("hud", "zoom", "compact"); err != nil {
		t.Fatalf("SetState compact: %v", err)
	}
	if radar.Hidden || radar.Width != 48 || radar.Height != 48 {
		t.Fatalf("reverted radar = %+v", radar)
	}

	// CheckScreen reports IssueUnknownCustomKind once (not per state pass) and catches non-default safe-area violations on custom nodes.
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Custom: map[string]func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget{},
	})
	unknownCount := 0
	expandedSafeArea := false
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueUnknownCustomKind {
			unknownCount++
			if iss.State != "" {
				t.Errorf("IssueUnknownCustomKind should have empty State, got %q", iss.State)
			}
		}
		if iss.Code == gamewidget.IssueOutsideSafeArea && iss.NodeID == "radar" && iss.State == "hud.zoom=expanded" {
			expandedSafeArea = true
		}
	}
	if unknownCount != 1 {
		t.Fatalf("unknown custom kind count = %d, want 1; issues = %+v", unknownCount, issues)
	}
	if !expandedSafeArea {
		t.Fatalf("expected outside_safe_area for radar in state hud.zoom=expanded, got: %+v", issues)
	}
}
