package gamewidget_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestTextFieldNativeDriverTypingFilterMaxLengthSubmitPaste(t *testing.T) {
	var submitted string
	var changes []string
	var field *gamewidget.TextField
	var root *gamewidget.Root

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		field = &gamewidget.TextField{
			TestID:      "player_name",
			Placeholder: "Enter name",
			MaxLength:   8,
			Keyboard:    gamewidget.KeyboardASCII,
			Filter:      gamewidget.FilterAlphanumeric,
			Width:       260,
			Height:      40,
			OnChange:    func(s string) { changes = append(changes, s) },
			OnSubmit:    func(s string) { submitted = s },
		}
		panel := &gamewidget.Panel{
			Padding: core.All(24),
			Child:   field,
		}
		root = gamewidget.NewRoot(panel)

		return core.View{
			Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
			Children: []core.Node{
				core.Canvas{
					TestID: "ui-canvas",
					Style:  core.Style{Width: core.Pt(640), Height: core.Pt(360)},
					Draw: func(d *core.Drawing, size core.Size) {
						root.Draw(d, core.Bounds{Size: size})
					},
					OnPress: func(ev core.PressEvent) {
						root.OnPress(ev)
					},
				},
				root.AttachInput(cx),
			},
		}
	})
	app.Resize(640, 360)

	// Layout and focus the field via pointer press inside its bounds.
	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
		b := field.Bounds()
		root.OnPress(core.PressEvent{
			Position: core.Point{
				X: b.Origin.X + b.Size.Width/2,
				Y: b.Origin.Y + b.Size.Height/2,
			},
		})
	})
	app.Settle()

	if root.Focused() != field {
		t.Fatalf("expected field to be focused, got %T", root.Focused())
	}

	// Typing filters out punctuation/spaces and keeps alphanumeric runes.
	app.Type("id:player_name", "Ada! 9")
	if got := field.Value(); got != "Ada9" {
		t.Fatalf("after filtered Type got %q, want %q", got, "Ada9")
	}

	// Paste appends filtered text and caps at MaxLength (8 runes).
	app.Paste("id:player_name", core.PasteEvent{Text: "-BCDEFGH"})
	if got := field.Value(); got != "Ada9BCDE" {
		t.Fatalf("after Paste with MaxLength got %q, want %q", got, "Ada9BCDE")
	}

	// Further typing past MaxLength is dropped.
	app.Type("id:player_name", "ZZ")
	if got := field.Value(); got != "Ada9BCDE" {
		t.Fatalf("after typing past MaxLength got %q, want %q", got, "Ada9BCDE")
	}

	// Submit triggers OnSubmit with the current value.
	app.Submit("id:player_name")
	if submitted != "Ada9BCDE" {
		t.Fatalf("OnSubmit got %q, want %q", submitted, "Ada9BCDE")
	}
	if len(changes) == 0 || changes[len(changes)-1] != "Ada9BCDE" {
		t.Fatalf("OnChange history = %v, want last %q", changes, "Ada9BCDE")
	}
}

func TestTextFieldJapaneseIMEComposition(t *testing.T) {
	var field *gamewidget.TextField
	var root *gamewidget.Root

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		field = &gamewidget.TextField{
			TestID:      "jp_name",
			Placeholder: "名前を入力",
			MaxLength:   4,
			Keyboard:    gamewidget.KeyboardText,
			Filter:      gamewidget.FilterPrintable,
			Width:       260,
			Height:      40,
		}
		root = gamewidget.NewRoot(&gamewidget.Panel{Padding: core.All(20), Child: field})
		return core.View{
			Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
			Children: []core.Node{
				core.Canvas{
					TestID: "canvas",
					Style:  core.Style{Width: core.Pt(640), Height: core.Pt(360)},
					Draw:   func(d *core.Drawing, size core.Size) { root.Draw(d, core.Bounds{Size: size}) },
				},
				root.AttachInput(cx),
			},
		}
	})
	app.Resize(640, 360)

	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
		root.SetFocus(field)
	})
	app.Settle()

	// Start Japanese IME composition ("にほん").
	app.Compose("id:jp_name", "にほん")
	if !field.Composing() {
		t.Fatalf("expected field.Composing() == true during IME composition")
	}
	if got := field.Composition().Text; got != "にほん" {
		t.Fatalf("composition text = %q, want %q", got, "にほん")
	}

	// Render while composing to verify canvas draws the underlined composition without panic.
	d := new(core.Drawing)
	root.Draw(d, core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	// Commit Japanese kanji ("日本").
	app.Commit("id:jp_name", "日本")
	if field.Composing() {
		t.Fatalf("expected field.Composing() == false after Commit")
	}
	if got := field.Value(); got != "日本" {
		t.Fatalf("after Commit got %q, want %q", got, "日本")
	}

	// Compose & commit another phrase exceeding MaxLength (4 runes total).
	app.Compose("id:jp_name", "ごたいけん")
	app.Commit("id:jp_name", "語体験")
	if got := field.Value(); got != "日本語体" {
		t.Fatalf("after second Commit capped at 4 runes got %q, want %q", got, "日本語体")
	}
}

func TestTextFieldClipboardEditMenuUndoRedoAndSecret(t *testing.T) {
	var field *gamewidget.TextField
	var secretField *gamewidget.TextField
	var root *gamewidget.Root
	var scope *core.Scope

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		field = &gamewidget.TextField{
			TestID:      "editable",
			Placeholder: "Text",
			Width:       260,
			Height:      40,
		}
		secretField = &gamewidget.TextField{
			TestID:      "secret_code",
			Placeholder: "Password",
			Secret:      true,
			Width:       260,
			Height:      40,
		}
		root = gamewidget.NewRoot(&gamewidget.VBox{
			Spacing:  12,
			Padding:  core.All(20),
			Children: []gamewidget.Widget{field, secretField},
		})
		return core.View{
			Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
			Children: []core.Node{
				core.Canvas{
					TestID: "canvas",
					Style:  core.Style{Width: core.Pt(640), Height: core.Pt(360)},
					Draw:   func(d *core.Drawing, size core.Size) { root.Draw(d, core.Bounds{Size: size}) },
				},
				root.AttachInput(cx),
			},
		}
	})
	app.Resize(640, 360)

	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
		root.SetFocus(field)
	})
	app.Settle()

	// Insert two edits and test Ctrl/Cmd+Z undo and redo.
	app.Post(func() {
		field.Insert("Hello")
		field.Insert(" World")
	})
	app.Settle()
	if got := field.Value(); got != "Hello World" {
		t.Fatalf("value = %q, want %q", got, "Hello World")
	}

	app.Key("mod+z")
	if got := field.Value(); got != "Hello" {
		t.Fatalf("after mod+z got %q, want %q", got, "Hello")
	}

	app.Key("mod+shift+z")
	if got := field.Value(); got != "Hello World" {
		t.Fatalf("after mod+shift+z got %q, want %q", got, "Hello World")
	}

	// Select all, open touch edit menu, and copy via EditCopy.
	app.Post(func() {
		field.SelectAll()
		field.OpenEditMenu()
	})
	app.Settle()

	items := app.EditMenuItems()
	if len(items) == 0 {
		t.Fatalf("expected edit menu items to be visible")
	}
	app.ChooseEditAction(core.EditCopy)

	var copied string
	app.Post(func() {
		scope.ReadClipboard(func(s string) { copied = s })
	})
	app.Settle()
	if copied != "Hello World" {
		t.Fatalf("clipboard after EditCopy = %q, want %q", copied, "Hello World")
	}

	// Cut removes selection and updates clipboard.
	app.Post(func() {
		field.SetSelection(0, 5)
		field.OpenEditMenu()
	})
	app.Settle()
	app.ChooseEditAction(core.EditCut)
	if got := field.Value(); got != " World" {
		t.Fatalf("after EditCut got %q, want %q", got, " World")
	}

	// Secret field masks rendering and refuses copy/cut.
	app.Post(func() {
		root.SetFocus(secretField)
	})
	app.Settle()
	app.Type("id:secret_code", "hunter2")
	if got := secretField.Value(); got != "hunter2" {
		t.Fatalf("secret value = %q, want %q", got, "hunter2")
	}
	app.Post(func() {
		secretField.SelectAll()
		if secretField.Copy(scope) {
			t.Errorf("Secret field Copy should return false")
		}
		if secretField.Cut(scope) {
			t.Errorf("Secret field Cut should return false")
		}
	})
	app.Settle()

	// Drawing secret field renders masked glyphs, never plaintext.
	var drawnTexts []string
	secretField.TextDrawer = func(_ *core.Drawing, p gamewidget.TextDrawParams) {
		drawnTexts = append(drawnTexts, p.Text)
	}
	root.Draw(new(core.Drawing), core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	if len(drawnTexts) != 1 || drawnTexts[0] != "•••••••" {
		t.Fatalf("secret drawn text = %v, want [•••••••]", drawnTexts)
	}
}

func TestTextAreaMultilineReusesBackingInput(t *testing.T) {
	var title *gamewidget.TextField
	var notes *gamewidget.TextArea
	var root *gamewidget.Root

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		title = &gamewidget.TextField{TestID: "title_field", Placeholder: "Title", Width: 300, Height: 36}
		notes = &gamewidget.TextArea{TestID: "notes_area", Placeholder: "Quest notes", Width: 300, Rows: 4}
		root = gamewidget.NewRoot(&gamewidget.VBox{
			Spacing:  12,
			Padding:  core.All(16),
			Children: []gamewidget.Widget{title, notes},
		})
		return core.View{
			Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
			Children: []core.Node{
				core.Canvas{
					TestID: "canvas",
					Style:  core.Style{Width: core.Pt(640), Height: core.Pt(360)},
					Draw:   func(d *core.Drawing, size core.Size) { root.Draw(d, core.Bounds{Size: size}) },
				},
				root.AttachInput(cx),
			},
		}
	})
	app.Resize(640, 360)

	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
		root.SetFocus(title)
	})
	app.Settle()
	app.Type("id:title_field", "Chapter 1")
	if got := title.Value(); got != "Chapter 1" {
		t.Fatalf("title = %q, want %q", got, "Chapter 1")
	}

	// Switch focus to TextArea; the same backing input layer switches to multiline.
	app.Post(func() {
		root.SetFocus(notes)
	})
	app.Settle()

	inView := app.Find("id:notes_area")
	if !inView.Input.Multiline {
		t.Fatalf("expected backing core.Input for TextArea to have Multiline=true")
	}

	app.Type("id:notes_area", "Line 1\nLine 2")
	if got := notes.Value(); got != "Line 1\nLine 2" {
		t.Fatalf("notes = %q, want %q", got, "Line 1\nLine 2")
	}

	// Draw multiline text area and verify both lines render cleanly.
	var lines []string
	notes.TextDrawer = func(_ *core.Drawing, p gamewidget.TextDrawParams) {
		lines = append(lines, p.Text)
	}
	root.Draw(new(core.Drawing), core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	if len(lines) != 2 || lines[0] != "Line 1" || lines[1] != "Line 2" {
		t.Fatalf("rendered multiline text = %v, want [Line 1, Line 2]", lines)
	}
}

func TestTextFieldKeyboardAvoidanceAcrossPlatforms(t *testing.T) {
	cases := []struct {
		name       string
		env        core.Environment
		wantShift  bool
		winW, winH core.Points
	}{
		{
			name:      "ios",
			env:       core.Environment{OS: core.OSIOS, SafeArea: core.Edges{Top: 44, Bottom: 34}, KeyboardHeight: 300},
			wantShift: true,
			winW:      390,
			winH:      844,
		},
		{
			name:      "android",
			env:       core.Environment{OS: core.OSAndroid, SafeArea: core.Edges{Top: 24, Bottom: 16}, KeyboardHeight: 280},
			wantShift: true,
			winW:      412,
			winH:      915,
		},
		{
			name:      "web",
			env:       core.Environment{OS: core.OSWeb, KeyboardHeight: 260},
			wantShift: true,
			winW:      400,
			winH:      700,
		},
		{
			name:      "desktop",
			env:       core.Environment{OS: core.OSMacOS, KeyboardHeight: 0},
			wantShift: false,
			winW:      1280,
			winH:      720,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var field *gamewidget.TextField
			var root *gamewidget.Root

			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				field = &gamewidget.TextField{
					TestID:      "bottom_input",
					Placeholder: "Chat",
					Height:      44,
				}
				root = gamewidget.NewRoot(&gamewidget.VBox{
					Padding: core.All(16),
					Justify: gamewidget.JustifyEnd,
					Children: []gamewidget.Widget{
						&gamewidget.Label{Text: "Bottom Form", Height: 24},
						field,
					},
				})
				return core.View{
					Style: core.Style{Width: core.Pt(tc.winW), Height: core.Pt(tc.winH)},
					Children: []core.Node{
						core.Canvas{
							TestID: "canvas",
							Style:  core.Style{Width: core.Pt(tc.winW), Height: core.Pt(tc.winH)},
							Draw:   func(d *core.Drawing, size core.Size) { root.Draw(d, core.Bounds{Size: size}) },
						},
						root.AttachInput(cx),
					},
				}
			})

			app.Resize(tc.winW, tc.winH)
			app.SetEnvironment(tc.env)
			app.Post(func() {
				root.Layout(core.Bounds{Size: core.Size{Width: tc.winW, Height: tc.winH}})
				root.SetFocus(field)
			})
			app.Settle()

			offset := root.KeyboardOffset()
			if tc.wantShift && !(offset > 0) {
				t.Fatalf("%s: expected positive KeyboardOffset when keyboard covers field, got %v", tc.name, offset)
			}
			if !tc.wantShift && offset != 0 {
				t.Fatalf("%s: expected KeyboardOffset == 0 on desktop, got %v", tc.name, offset)
			}

			winRect := root.FieldWindowBounds(field)
			fieldBottom := winRect.Origin.Y + winRect.Size.Height
			keyboardTop := tc.winH - tc.env.KeyboardHeight
			if !(fieldBottom <= keyboardTop+0.5) {
				t.Fatalf("%s: focused field bottom (%v) covered by system keyboard top (%v)", tc.name, fieldBottom, keyboardTop)
			}
			if !(winRect.Origin.Y >= tc.env.SafeArea.Top-0.5) {
				t.Fatalf("%s: focused field top (%v) pushed above top safe area (%v)", tc.name, winRect.Origin.Y, tc.env.SafeArea.Top)
			}

			// Native input frame matches the keyboard-avoided field bounds.
			inView := app.Find("id:bottom_input")
			nativeBottom := inView.Frame.Origin.Y + inView.Frame.Size.Height
			if !(nativeBottom <= keyboardTop+0.5) {
				t.Fatalf("%s: native input bottom (%v) covered by keyboard top (%v)", tc.name, nativeBottom, keyboardTop)
			}

			// Verify drawing succeeds with keyboard avoidance applied.
			root.Draw(new(core.Drawing), core.Bounds{Size: core.Size{Width: tc.winW, Height: tc.winH}})

			// When system keyboard closes, offset returns to zero.
			if tc.wantShift {
				closedEnv := tc.env
				closedEnv.KeyboardHeight = 0
				app.SetEnvironment(closedEnv)
				app.Settle()
				if got := root.KeyboardOffset(); got != 0 {
					t.Fatalf("%s: after keyboard dismiss offset = %v, want 0", tc.name, got)
				}
			}
		})
	}
}

func TestTextFieldScreenFileRoundTripBuildCheckAndA11y(t *testing.T) {
	yamlDoc := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: new_game
designWidth: 640
designHeight: 360
nodes:
  - id: hero_name
    type: text_field
    anchor: center
    width: 240
    height: 36
    padding:
      top: 6
      right: 10
      bottom: 6
      left: 10
    placeholderKey: new_game.name_hint
    maxLength: 16
    keyboard: ascii
    onSubmit: start_game
    focusOrder: 1
    cornerRadius: 6
`
	doc, err := gamewidget.ParseScreen([]byte(yamlDoc))
	if err != nil {
		t.Fatalf("ParseScreen failed: %v", err)
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	if string(encoded) != yamlDoc {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", string(encoded), yamlDoc)
	}

	cat := l10n.NewCatalog("en")
	cat.Set("en", "new_game.name_hint", "Hero name")
	cat.Set("ja", "new_game.name_hint", "勇者の名前")

	var submitted string
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Catalog: cat,
		Locale:  "en",
		OnSubmit: map[string]func(string){
			"start_game": func(s string) { submitted = s },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}

	tf, ok := built.Widget("hero_name").(*gamewidget.TextField)
	if !ok {
		t.Fatalf("Widget(hero_name) = %T, want *gamewidget.TextField", built.Widget("hero_name"))
	}
	if tf.Placeholder != "Hero name" {
		t.Fatalf("placeholder = %q, want %q", tf.Placeholder, "Hero name")
	}
	if tf.MaxLength != 16 || tf.Keyboard != gamewidget.KeyboardASCII {
		t.Fatalf("maxLength=%d keyboard=%v, want 16/ascii", tf.MaxLength, tf.Keyboard)
	}

	// Switch locale dynamically.
	built.ApplyCatalog(cat, "ja")
	if tf.Placeholder != "勇者の名前" {
		t.Fatalf("after ApplyCatalog(ja) placeholder = %q, want %q", tf.Placeholder, "勇者の名前")
	}

	// Verify CanvasNodes exposes RoleTextField.
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	nodes := built.CanvasNodes()
	if len(nodes) != 1 || nodes[0].ID != "hero_name" || nodes[0].Role != core.RoleTextField {
		t.Fatalf("CanvasNodes = %+v, want hero_name with RoleTextField", nodes)
	}

	// Verify Submit invokes the callback wired by OnSubmit ID.
	tf.SetText("Link")
	tf.Submit()
	if submitted != "Link" {
		t.Fatalf("OnSubmit callback got %q, want %q", submitted, "Link")
	}

	// Verify CheckScreen catches missing placeholderKey in a locale.
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {"new_game.name_hint": "Hero name"},
			"zh": {},
		},
	})
	foundMissing := false
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueMissingTextKey && iss.Locale == "zh" && strings.Contains(iss.Message, "placeholderKey") {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatalf("expected missing placeholderKey issue for zh, got %+v", issues)
	}

	// Verify uppercase keyboard hint is refused to stay consistent with screen.v1.json schema.
	badKeyboard := strings.ReplaceAll(yamlDoc, "keyboard: ascii", "keyboard: ASCII")
	if _, err := gamewidget.ParseScreen([]byte(badKeyboard)); err == nil {
		t.Fatalf("expected ParseScreen to reject non-canonical keyboard value %q", "ASCII")
	}
}

func TestTextFieldMiddleEditPreservesCaretAndDynamicSecretMasking(t *testing.T) {
	var field *gamewidget.TextField
	var root *gamewidget.Root
	var scope *core.Scope

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		field = &gamewidget.TextField{
			TestID: "mid_edit",
			Text:   "Hello",
			Width:  260,
			Height: 40,
		}
		root = gamewidget.NewRoot(&gamewidget.Panel{Padding: core.All(16), Child: field})
		return core.View{
			Style: core.Style{Width: core.Pt(640), Height: core.Pt(360)},
			Children: []core.Node{
				core.Canvas{
					TestID: "canvas",
					Style:  core.Style{Width: core.Pt(640), Height: core.Pt(360)},
					Draw:   func(d *core.Drawing, size core.Size) { root.Draw(d, core.Bounds{Size: size}) },
				},
				root.AttachInput(cx),
			},
		}
	})
	app.Resize(640, 360)

	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
		root.SetFocus(field)
	})
	app.Settle()

	// Select caret at offset 2 via native selection, draw a frame (must not clobber selection),
	// and paste "X" in the middle -> "HeXllo" with caret at 3.
	app.Select("id:mid_edit", 2, 2)
	app.Post(func() {
		root.Draw(new(core.Drawing), core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	})
	app.Settle()

	if start, end := field.Selection(); start != 2 || end != 2 {
		t.Fatalf("selection after Draw = (%d,%d), want (2,2)", start, end)
	}
	if sel := app.Find("id:mid_edit").Selection; sel.Start != 2 || sel.End != 2 {
		t.Fatalf("native selection after Draw = %+v, want {2 2}", sel)
	}

	app.Paste("id:mid_edit", core.PasteEvent{Text: "X"})
	if got := field.Value(); got != "HeXllo" {
		t.Fatalf("after middle Paste got %q, want %q", got, "HeXllo")
	}
	if start, end := field.Selection(); start != 3 || end != 3 {
		t.Fatalf("caret after middle edit = (%d,%d), want (3,3)", start, end)
	}

	// Dynamically toggle Secret mode and confirm backing native input updates Masked,
	// Ctrl+C/X are consumed without leaking text, and IME composition is masked on canvas.
	app.Post(func() {
		scope.SetClipboard("sentinel")
		field.Secret = true
		root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	})
	app.Settle()

	inView := app.Find("id:mid_edit")
	if !inView.Input.Masked {
		t.Fatalf("expected backing core.Input.Masked=true after toggling Secret")
	}

	app.Post(func() {
		field.SelectAll()
		if !root.OnKeyDown(core.KeyEvent{Key: "c", Modifiers: core.Modifiers{Control: true}}) {
			t.Errorf("Ctrl+C on Secret field should be consumed")
		}
		if !root.OnKeyDown(core.KeyEvent{Key: "x", Modifiers: core.Modifiers{Control: true}}) {
			t.Errorf("Ctrl+X on Secret field should be consumed")
		}
	})
	app.Settle()

	var clip string
	app.Post(func() {
		scope.ReadClipboard(func(s string) { clip = s })
	})
	app.Settle()
	if clip != "sentinel" {
		t.Fatalf("clipboard mutated on Secret field: got %q, want %q", clip, "sentinel")
	}
	if got := field.Value(); got != "HeXllo" {
		t.Fatalf("Secret field text mutated by Ctrl+X: got %q, want %q", got, "HeXllo")
	}

	app.Compose("id:mid_edit", "abc")
	var drawn []string
	field.TextDrawer = func(_ *core.Drawing, p gamewidget.TextDrawParams) {
		drawn = append(drawn, p.Text)
	}
	root.Draw(new(core.Drawing), core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	for _, s := range drawn {
		if strings.Contains(s, "abc") || strings.Contains(s, "HeXllo") {
			t.Fatalf("Secret field leaked plaintext during composition draw: %q", s)
		}
	}
}
