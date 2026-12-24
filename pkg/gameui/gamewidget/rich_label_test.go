package gamewidget

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestRichLabelActivate(t *testing.T) {
	var got string
	r := RichLabel{Markup: "[link=a]A[/link]", OnLink: func(id string) { got = id }}
	r.Parse()
	r.Activate(0)
	if got != "a" {
		t.Fatal(got)
	}
}

func TestRichLabelScreenNodeBuildsAndActivatesLink(t *testing.T) {
	doc, err := ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: lore\n    type: rich_label\n    width: 240\n    height: 32\n    textKey: lore.entry\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got string
	built, err := BuildScreen(doc, ScreenBuildOptions{
		OnLink: map[string]func(string){"lore": func(id string) { got = id }},
		Text:   func(string) string { return "See [link=codex.burn]Burn[/link]" },
	})
	if err != nil {
		t.Fatal(err)
	}
	label, ok := built.Widget("lore").(*RichLabel)
	if !ok || len(label.Links) != 1 {
		t.Fatalf("widget = %T, links = %+v", built.Widget("lore"), label.Links)
	}
	if !built.Root.SetFocus(label) || !built.Root.Activate() || got != "codex.burn" {
		t.Fatalf("focus activation got %q", got)
	}
}

func TestRichLabelScreenNodeRelocalizesAndValidates(t *testing.T) {
	const src = "version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: lore\n    type: rich_label\n    textKey: lore.entry\n    fontSize: 14\n    textColor: \"#ffffff\"\n    focusOrder: 1\n  - id: play\n    type: button\n    textKey: play\n"
	doc, err := ParseScreen([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	built, err := BuildScreen(doc, ScreenBuildOptions{Text: func(string) string { return "plain" }})
	if err != nil {
		t.Fatal(err)
	}
	label := built.Widget("lore").(*RichLabel)
	if len(label.Links) != 0 || label.focusable() {
		t.Fatalf("plain markup: links = %+v, focusable = %v", label.Links, label.focusable())
	}
	built.SetTextLookup(func(string) string { return "[link=a]A[/link] and [link=b]B[/link]" })
	if len(label.Links) != 2 || label.Links[1].ID != "b" || !label.focusable() {
		t.Fatalf("relocalized links = %+v", label.Links)
	}

	if _, err := BuildScreen(doc, ScreenBuildOptions{OnLink: map[string]func(string){"play": func(string) {}}}); err == nil || !strings.Contains(err.Error(), "does not accept link callbacks") {
		t.Fatalf("OnLink on a button: err = %v", err)
	}
	if _, err := ParseScreen([]byte(strings.Replace(src, "    fontSize: 14\n", "    outline: 2\n", 1))); err == nil || !strings.Contains(err.Error(), "outline") {
		t.Fatalf("outline on rich_label: err = %v", err)
	}
}

func TestRichLabelMultiLinkPointerHitTestHoverAndKeyboardCycling(t *testing.T) {
	var clicked []string
	var hovered []string
	rl := &RichLabel{
		Markup:      "See [link=burn]Burn[/link] or [link=freeze]Freeze[/link] status",
		Font:        core.Font{Size: 10},
		Width:       260,
		OnLink:      func(id string) { clicked = append(clicked, id) },
		OnLinkHover: func(id string) { hovered = append(hovered, id) },
	}
	rl.Parse()
	nextBtn := &Button{Text: "Next", Width: 80, Height: 24}
	root := NewRoot(&VBox{
		Padding:  core.All(10),
		Spacing:  8,
		Align:    AlignStart,
		Children: []Widget{rl, nextBtn},
	})
	root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 120}})

	b0 := rl.lastLayout.LinkBounds(0)
	b1 := rl.lastLayout.LinkBounds(1)
	if len(b0) != 1 || len(b1) != 1 {
		t.Fatalf("expected 1 rect per link, got b0=%+v b1=%+v", b0, b1)
	}
	pt0 := core.Point{
		X: rl.lastOrigin.X + b0[0].Origin.X + b0[0].Size.Width/2,
		Y: rl.lastOrigin.Y + b0[0].Origin.Y + b0[0].Size.Height/2,
	}
	pt1 := core.Point{
		X: rl.lastOrigin.X + b1[0].Origin.X + b1[0].Size.Width/2,
		Y: rl.lastOrigin.Y + b1[0].Origin.Y + b1[0].Size.Height/2,
	}
	ptGap := core.Point{
		X: rl.lastOrigin.X + 2,
		Y: rl.lastOrigin.Y + 4,
	}

	// Hover link 0 -> gap -> link 1 -> outside.
	root.OnPointerMove(pt0)
	if rl.HoveredLink() != 0 {
		t.Fatalf("HoveredLink on link 0 = %d, want 0", rl.HoveredLink())
	}
	root.OnPointerMove(ptGap)
	if rl.HoveredLink() != -1 {
		t.Fatalf("HoveredLink on non-link = %d, want -1", rl.HoveredLink())
	}
	root.OnPointerMove(pt1)
	if rl.HoveredLink() != 1 {
		t.Fatalf("HoveredLink on link 1 = %d, want 1", rl.HoveredLink())
	}
	root.OnPointerMove(core.Point{X: 290, Y: 110})
	if rl.HoveredLink() != -1 {
		t.Fatalf("HoveredLink outside = %d, want -1", rl.HoveredLink())
	}
	if !slices.Equal(hovered, []string{"burn", "", "freeze", ""}) {
		t.Fatalf("hover events = %v, want [burn \"\" freeze \"\"]", hovered)
	}

	// Clicking non-link text must NOT activate link 0.
	root.OnPointerDown(ptGap)
	root.OnPointerUp(ptGap)
	if len(clicked) != 0 {
		t.Fatalf("clicking non-link text activated %v", clicked)
	}

	// Clicking link 1 activates "freeze"; clicking link 0 activates "burn".
	root.OnPointerDown(pt1)
	root.OnPointerUp(pt1)
	root.OnPointerDown(pt0)
	root.OnPointerUp(pt0)
	if !slices.Equal(clicked, []string{"freeze", "burn"}) {
		t.Fatalf("clicked = %v, want [freeze burn]", clicked)
	}

	// OnPress tap on link 1 activates "freeze" and on gap activates nothing.
	clicked = nil
	root.OnPress(core.PressEvent{Position: pt1})
	root.OnPress(core.PressEvent{Position: ptGap})
	if !slices.Equal(clicked, []string{"freeze"}) {
		t.Fatalf("OnPress clicked = %v, want [freeze]", clicked)
	}

	// Keyboard FocusNext / FocusPrev cycles through every link before leaving RichLabel.
	clicked = nil
	root.ClearFocus()
	root.FocusNext()
	if root.Focused() != rl || rl.FocusedLink != 0 {
		t.Fatalf("first FocusNext: focused=%v link=%d", root.Focused(), rl.FocusedLink)
	}
	root.Activate()
	root.FocusNext()
	if root.Focused() != rl || rl.FocusedLink != 1 {
		t.Fatalf("second FocusNext: focused=%v link=%d", root.Focused(), rl.FocusedLink)
	}
	root.Activate()
	root.FocusNext()
	if root.Focused() != nextBtn {
		t.Fatalf("third FocusNext should advance to nextBtn, got %v", root.Focused())
	}
	root.FocusPrev()
	if root.Focused() != rl || rl.FocusedLink != 1 {
		t.Fatalf("FocusPrev into RichLabel should land on last link (1), got %v link=%d", root.Focused(), rl.FocusedLink)
	}
	root.FocusPrev()
	if root.Focused() != rl || rl.FocusedLink != 0 {
		t.Fatalf("second FocusPrev should step to link 0, got %v link=%d", root.Focused(), rl.FocusedLink)
	}
	if !slices.Equal(clicked, []string{"burn", "freeze"}) {
		t.Fatalf("keyboard activations = %v, want [burn freeze]", clicked)
	}
}

func TestRichLabelWrappedMeasurementInVBoxAndScroll(t *testing.T) {
	iconImg := core.ImageSource{Size: core.Size{Width: 24, Height: 24}}
	icons := func(name string) (text.Icon, bool) {
		if name == "gem" {
			return text.Icon{Image: iconImg, Width: 24, Height: 24}, true
		}
		return text.Icon{}, false
	}

	rl := &RichLabel{
		Markup: "[scale=2]Heading[/scale]\n[icon=gem] Collect five rare crystals across the sunken cavern to unlock the ancient seal.",
		Font:   core.Font{Size: 12},
		Icons:  icons,
	}
	vbox := &VBox{
		Spacing:  4,
		Children: []Widget{rl, &Label{Text: "Footer", Height: 16}},
	}
	scroll := &Scroll{
		Width:  140,
		Height: 80,
		Child:  vbox,
	}
	root := NewRoot(scroll)
	root.Layout(core.Bounds{Size: core.Size{Width: 140, Height: 80}})

	narrowH := float32(rl.Bounds().Size.Height)
	if !(narrowH > 60) {
		t.Fatalf("expected wrapped RichLabel height > 60 at 140pt width, got %v", narrowH)
	}
	if !(scroll.MaxScrollY() > 0) {
		t.Fatalf("expected Scroll to become vertically scrollable for tall wrapped RichLabel, MaxScrollY=%v", scroll.MaxScrollY())
	}

	// Widening should reduce wrapped height.
	scroll.Width = 600
	root.Layout(core.Bounds{Size: core.Size{Width: 600, Height: 80}})
	wideH := float32(rl.Bounds().Size.Height)
	if !(wideH < narrowH) {
		t.Fatalf("expected wider RichLabel height (%v) < narrow height (%v)", wideH, narrowH)
	}
}

func TestRichLabelDrawOptionsIconsBitmapAndEffects(t *testing.T) {
	pix := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			pix.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	page := &sprite.Atlas{Image: core.ImageSource{Pixels: pix, Size: core.Size{Width: 16, Height: 16}}}
	glyphs := map[rune]text.Glyph{' ': {ID: ' ', XAdvance: 8}}
	for _, r := range "HelloWorld!" {
		glyphs[r] = text.Glyph{ID: r, Frame: sprite.Frame{W: 6, H: 10}, XAdvance: 8}
	}
	bmFont := &text.Font{Face: "Demo", Size: 12, LineHeight: 14, Base: 11, Glyphs: glyphs, Pages: map[int]*sprite.Atlas{0: page}}

	rl := &RichLabel{
		Markup:     "[wave]Hello[/wave] [icon=star] [link=go]World![/link]",
		Icons:      func(string) (text.Icon, bool) { return text.Icon{Image: page.Image, Width: 12, Height: 12}, true },
		Elapsed:    0.5,
		Align:      text.AlignCenter,
		Overrun:    text.OverrunEllipsis,
		MaxLines:   2,
		Effects:    text.TextEffects{Outline: 1, OutlineColor: core.RGB(0x000000)},
		BitmapFont: bmFont,
		LinkColor:  core.RGB(0x44aaff),
		Width:      160,
		Height:     40,
	}
	root := NewRoot(rl)
	root.Layout(core.Bounds{Size: core.Size{Width: 160, Height: 40}})
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 160, Height: 40}})
	if len(d.Ops) == 0 {
		t.Fatal("expected draw ops for RichLabel with BitmapFont, Icons, Elapsed, and Effects")
	}
}

func TestRichLabelSelectableGraphemeDragSelectionAndClipboardCopy(t *testing.T) {
	var rl *RichLabel
	var root *Root
	var scope *core.Scope
	var linkClicks []string

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		rl = &RichLabel{
			Markup:     "Cafe\u0301 [link=info]Guide[/link]",
			Font:       core.Font{Size: 10},
			Width:      240,
			Height:     30,
			Selectable: true,
			OnLink:     func(id string) { linkClicks = append(linkClicks, id) },
		}
		rl.Parse()
		root = NewRoot(rl)
		return core.View{
			Style: core.Style{Width: core.Pt(240), Height: core.Pt(30)},
			Children: []core.Node{
				core.Canvas{
					Style: core.Style{Width: core.Pt(240), Height: core.Pt(30)},
					Draw: func(d *core.Drawing, size core.Size) {
						root.Draw(d, core.Bounds{Size: size})
					},
				},
				root.AttachInput(cx),
			},
		}
	})
	app.Settle()

	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 30}})
		// Drag from start of "Cafe\u0301" across the combining cluster into "Guide".
		startPt := core.Point{X: 1, Y: 6}
		endPt := core.Point{X: 50, Y: 6}
		root.OnPointerDown(startPt)
		root.OnPointerMove(endPt)
		root.OnPointerUp(endPt)
	})
	app.Settle()

	if len(linkClicks) != 0 {
		t.Fatalf("dragging selection across link should not click link, got %v", linkClicks)
	}
	sel := rl.SelectedText()
	if !strings.HasPrefix(sel, "Cafe\u0301") {
		t.Fatalf("SelectedText = %q, want prefix Cafe\\u0301 (grapheme-intact)", sel)
	}

	// Copy with Ctrl+C writes SelectedText to clipboard.
	var copied bool
	app.Post(func() {
		copied = root.OnKeyDown(core.KeyEvent{Key: "c", Modifiers: core.Modifiers{Control: true}})
	})
	app.Settle()
	if !copied {
		t.Fatal("Ctrl+C on Selectable RichLabel returned false")
	}
	var clip string
	app.Post(func() {
		scope.ReadClipboard(func(s string) { clip = s })
	})
	app.Settle()
	if clip != sel {
		t.Fatalf("clipboard = %q, want %q", clip, sel)
	}

	// Ctrl+A selects all plain text and Cmd+C copies it.
	app.Post(func() {
		root.OnKeyDown(core.KeyEvent{Key: "a", Modifiers: core.Modifiers{Platform: true}})
		root.OnKeyDown(core.KeyEvent{Key: "c", Modifiers: core.Modifiers{Platform: true}})
	})
	app.Settle()
	app.Post(func() {
		scope.ReadClipboard(func(s string) { clip = s })
	})
	app.Settle()
	if clip != "Cafe\u0301 Guide" {
		t.Fatalf("clipboard after Cmd+A/C = %q, want %q", clip, "Cafe\u0301 Guide")
	}

	// Escape clears selection.
	app.Post(func() {
		root.OnKeyDown(core.KeyEvent{Key: "escape"})
	})
	app.Settle()
	if rl.SelectedText() != "" {
		t.Fatalf("selection not cleared on Escape: %q", rl.SelectedText())
	}
}

func TestRichLabelHeightForWidthHonorsNarrowerWidth(t *testing.T) {
	rl := &RichLabel{
		Markup: "This is a long rich text sentence that must wrap into multiple lines when constrained narrowly.",
		Font:   core.Font{Size: 12},
		Width:  300,
	}
	th := DefaultTheme()
	wideH := rl.heightForWidth(300, &th)
	narrowH := rl.heightForWidth(120, &th)
	if !(narrowH > wideH) {
		t.Fatalf("expected heightForWidth(120) (%v) > heightForWidth(300) (%v) even when Width=300", narrowH, wideH)
	}
}

func TestRichLabelStaleSelectionCaptureCleared(t *testing.T) {
	rl := &RichLabel{
		Markup:     "Hello world",
		Font:       core.Font{Size: 10},
		Width:      120,
		Height:     24,
		Selectable: true,
	}
	root := NewRoot(&VBox{Children: []Widget{rl}})
	root.Layout(core.Bounds{Size: core.Size{Width: 120, Height: 60}})

	// Start selection drag, then press down outside viewport (simulating missed PointerUp).
	root.OnPointerDown(core.Point{X: 2, Y: 6})
	if !rl.selecting || root.selectingRich != rl {
		t.Fatal("expected active selection drag")
	}
	root.OnPointerDown(core.Point{X: 2, Y: 50}) // hits nothing -> clears selectingRich
	if rl.selecting || root.selectingRich != nil {
		t.Fatalf("stale selection capture not cleared on subsequent OnPointerDown: selecting=%v capture=%v", rl.selecting, root.selectingRich)
	}

	// Start drag again, then clear root.Child.
	root.OnPointerDown(core.Point{X: 2, Y: 6})
	root.Child = nil
	root.Layout(core.Bounds{Size: core.Size{Width: 120, Height: 60}})
	if rl.selecting || root.selectingRich != nil {
		t.Fatalf("stale selection capture not cleared when Child=nil: selecting=%v capture=%v", rl.selecting, root.selectingRich)
	}
}

func TestRichLabelTagOnlyMarkupAndTransparentHoverColor(t *testing.T) {
	// Tag-only markup parses once without repeatedly re-parsing.
	emptyTags := &RichLabel{Markup: "[b][/b]", Width: 80, Height: 20}
	emptyTags.ensureParsed()
	if !emptyTags.parsedOnce || len(emptyTags.parsed.Tokens) != 0 {
		t.Fatalf("parsedOnce=%v tokens=%d", emptyTags.parsedOnce, len(emptyTags.parsed.Tokens))
	}

	// HoverLinkColor: core.Transparent suppresses hover highlight and hover underline rects.
	rl := &RichLabel{
		Markup:         "[link=a]Alpha[/link]",
		Font:           core.Font{Size: 10},
		Width:          100,
		Height:         24,
		HoverLinkColor: core.Transparent,
	}
	rl.Parse()
	root := NewRoot(rl)
	root.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 24}})
	root.OnPointerMove(core.Point{X: 10, Y: 6})
	if rl.HoveredLink() != 0 {
		t.Fatalf("HoveredLink = %d, want 0", rl.HoveredLink())
	}
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 100, Height: 24}})
	for _, op := range d.Ops {
		if op.Kind == core.DrawRect {
			t.Fatalf("HoverLinkColor=core.Transparent should draw no hover rect, got %+v", op)
		}
	}
}
