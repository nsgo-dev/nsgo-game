package gamewidget_test

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLabelMeasuresRealTextAndCachesPerStringFontAndWidth(t *testing.T) {
	t.Run("platform drawing measures proportional Latin and wide CJK instead of 0.6 estimate", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("nsgo windows.PlatformTextEngine().Prepare passes nil *window and panics in (*preparedText).Layout")
		}
		engine := nsgotest.PlatformTextEngine()
		if engine == nil {
			t.Skip("no windowless platform text engine on this target")
		}
		d := core.NewDrawing(engine)
		narrow := &gamewidget.Label{Text: "iiiiii", Font: core.Font{Size: 16}}
		wide := &gamewidget.Label{Text: "WWWWWW", Font: core.Font{Size: 16}}
		cjk := &gamewidget.Label{Text: "日本語の会話", Font: core.Font{Size: 16}}
		root := gamewidget.NewRoot(&gamewidget.VBox{
			Align:    gamewidget.AlignStart,
			Children: []gamewidget.Widget{narrow, wide, cjk},
		})
		root.Draw(d, core.Bounds{Size: core.Size{Width: 400, Height: 200}})

		if !(narrow.Bounds().Size.Width < wide.Bounds().Size.Width) {
			t.Fatalf("proportional narrow width %v >= wide width %v (still using per-rune estimate?)", narrow.Bounds().Size.Width, wide.Bounds().Size.Width)
		}
		if !(cjk.Bounds().Size.Width > narrow.Bounds().Size.Width) {
			t.Fatalf("CJK width %v <= narrow Latin width %v", cjk.Bounds().Size.Width, narrow.Bounds().Size.Width)
		}
	})

	t.Run("bitmap and SDF font measurers report real font metrics", func(t *testing.T) {
		bm := &text.Font{
			Face:       "prop",
			Size:       16,
			LineHeight: 18,
			Base:       14,
			Glyphs: map[rune]text.Glyph{
				'i': {XAdvance: 4},
				'W': {XAdvance: 15},
			},
			Kernings: map[text.KerningPair]float32{
				{First: 'W', Second: 'i'}: -2,
			},
		}
		th := gamewidget.DefaultTheme()
		th.TextMeasurer = gamewidget.BitmapFontMeasurer(bm)
		lbl := &gamewidget.Label{Text: "Wi", Font: core.Font{Size: 16}}
		root := gamewidget.NewRoot(&gamewidget.Panel{Align: gamewidget.AlignStart, Child: lbl})
		root.Theme = &th
		root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 100}})
		// "Wi" = 15 - 2 + 4 = 17pt, height = 18pt.
		if lbl.Bounds().Size.Width != 17 || lbl.Bounds().Size.Height != 18 {
			t.Fatalf("bitmap measured label size = %+v, want {17 18}", lbl.Bounds().Size)
		}

		sdf := &text.SDFFont{
			Face:       "sdf-prop",
			Size:       32,
			LineHeight: 40,
			Base:       30,
			Glyphs: map[rune]text.Glyph{
				'W': {XAdvance: 24},
				'i': {XAdvance: 8},
			},
		}
		thSDF := gamewidget.DefaultTheme()
		thSDF.TextMeasurer = gamewidget.SDFFontMeasurer(sdf)
		lblSDF := &gamewidget.Label{Text: "Wi", Font: core.Font{Size: 16}} // 0.5x scale => width 16, height 20
		rootSDF := gamewidget.NewRoot(&gamewidget.Panel{Align: gamewidget.AlignStart, Child: lblSDF})
		rootSDF.Theme = &thSDF
		rootSDF.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 100}})
		if lblSDF.Bounds().Size.Width != 16 || lblSDF.Bounds().Size.Height != 20 {
			t.Fatalf("SDF measured label size = %+v, want {16 20}", lblSDF.Bounds().Size)
		}
	})

	t.Run("caches measurements per string, font, and width across frames", func(t *testing.T) {
		calls := 0
		th := gamewidget.DefaultTheme()
		th.TextMeasurer = func(s string, font core.Font) (float32, float32) {
			calls++
			return float32(len([]rune(s))) * float32(font.Size) * 0.5, float32(font.Size) * 1.25
		}
		lbl := &gamewidget.Label{
			Text:     "Welcome back adventurer",
			Font:     core.Font{Size: 16},
			Wrap:     text.WrapWordSmart,
			Overrun:  text.OverrunEllipsis,
			MaxLines: 2,
		}
		root := gamewidget.NewRoot(&gamewidget.Panel{Width: 140, Child: lbl})
		root.Theme = &th

		bounds := core.Bounds{Size: core.Size{Width: 140, Height: 120}}
		root.Layout(bounds)
		afterFirst := calls
		if afterFirst == 0 {
			t.Fatal("expected TextMeasurer to be invoked on first layout")
		}
		// Second layout with identical string, font, and width must hit the cache.
		root.Layout(bounds)
		if calls != afterFirst {
			t.Fatalf("expected cache hit on second layout: calls went from %d to %d", afterFirst, calls)
		}
		// Changing width invalidates that key and measures again.
		root.Child.(*gamewidget.Panel).Width = 100
		root.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 120}})
		if calls <= afterFirst {
			t.Fatalf("expected re-measurement when width changed, calls stayed %d", calls)
		}
		afterWidth := calls
		// Changing font size measures again.
		lbl.Font.Size = 20
		root.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 120}})
		if calls <= afterWidth {
			t.Fatalf("expected re-measurement when font size changed, calls stayed %d", calls)
		}
		afterFont := calls
		// Changing text measures again.
		lbl.Text = "A different dialogue line"
		root.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 120}})
		if calls <= afterFont {
			t.Fatalf("expected re-measurement when text changed, calls stayed %d", calls)
		}
	})

	t.Run("bounded cache handles thousands of dynamic strings without unbounded growth", func(t *testing.T) {
		calls := 0
		th := gamewidget.DefaultTheme()
		th.TextMeasurer = func(s string, font core.Font) (float32, float32) {
			calls++
			return float32(len([]rune(s))) * 8, 16
		}
		lbl := &gamewidget.Label{Text: "Score: 0", Font: core.Font{Size: 16}}
		root := gamewidget.NewRoot(&gamewidget.Panel{Width: 200, Child: lbl})
		root.Theme = &th
		bounds := core.Bounds{Size: core.Size{Width: 200, Height: 60}}
		for i := 0; i < 2500; i++ {
			lbl.Text = fmt.Sprintf("Score: %d", i)
			root.Layout(bounds)
		}
		// After eviction triggered past 2048 entries, repeating the latest key hits the cache.
		beforeRepeat := calls
		root.Layout(bounds)
		if calls != beforeRepeat {
			t.Fatalf("expected cache hit after dynamic string rollover, calls went %d -> %d", beforeRepeat, calls)
		}
	})

	t.Run("ScreenCanvas FixedWidth wraps auto-height Label", func(t *testing.T) {
		th := gamewidget.DefaultTheme()
		th.TextMeasurer = func(s string, font core.Font) (float32, float32) {
			return float32(len([]rune(s))) * 10, 20
		}
		lbl := &gamewidget.Label{
			Text: "one two three four",
			Font: core.Font{Size: 16},
			Wrap: text.WrapWordSmart,
		}
		canvas := &gamewidget.ScreenCanvas{
			Items: []gamewidget.AnchoredItem{
				{ID: "wrapped", Widget: lbl, Anchor: gamewidget.AnchorTopLeft, FixedWidth: 80},
			},
		}
		root := gamewidget.NewRoot(canvas)
		root.Theme = &th
		root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 180}})
		if !(lbl.Bounds().Size.Height >= 40) {
			t.Fatalf("ScreenCanvas FixedWidth wrapped label height = %v, want >= 40", lbl.Bounds().Size.Height)
		}
	})
}

func TestMultiLineLabelAndButtonLayoutAndDraw(t *testing.T) {
	th := gamewidget.DefaultTheme()
	th.TextMeasurer = func(s string, font core.Font) (float32, float32) {
		return float32(len([]rune(s))) * 10, 20
	}
	lbl := &gamewidget.Label{
		Text:     "one two three four five",
		Font:     core.Font{Size: 16},
		Wrap:     text.WrapWordSmart,
		MaxLines: 2,
		Overrun:  text.OverrunEllipsis,
	}
	btn := &gamewidget.Button{
		Text:     "Confirm selection now",
		Font:     core.Font{Size: 16},
		Wrap:     text.WrapWordSmart,
		MaxLines: 2,
		Overrun:  text.OverrunWordEllipsis,
		Width:    110,
	}
	root := gamewidget.NewRoot(&gamewidget.VBox{
		Width:    110,
		Spacing:  8,
		Children: []gamewidget.Widget{lbl, btn},
	})
	root.Theme = &th

	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 110, Height: 200}})

	// Wrapped label capped to 2 lines * 20pt = 40pt tall.
	if lbl.Bounds().Size.Height != 40 {
		t.Fatalf("wrapped label height = %v, want 40", lbl.Bounds().Size.Height)
	}
	// Wrapped button with default padding (12pt vertical) grows to fit 2 lines (40 + 12 = 52pt).
	if !(btn.Bounds().Size.Height >= 50) {
		t.Fatalf("wrapped button height = %v, want >= 50", btn.Bounds().Size.Height)
	}

	// Verify drawn FillText operations contain ellipsized multi-line output.
	var texts []string
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText {
			texts = append(texts, d.OpText(&op))
		}
	}
	joined := strings.Join(texts, "|")
	if !strings.Contains(joined, "…") {
		t.Fatalf("expected ellipsized text in FillText ops, got %q", texts)
	}
}

func TestScreenFormatWrapOverrunMaxLinesRoundTripValidationAndOverrides(t *testing.T) {
	const raw = `version: 1
name: dialogue-box
designWidth: 640
designHeight: 360
nodes:
  - id: body
    type: label
    anchor: bottom_center
    width: 360
    height: 72
    textKey: dialogue.body
    fontSize: 14
    wrap: word_smart
    overrun: ellipsis
    maxLines: 3
  - id: confirm
    type: button
    anchor: bottom_right
    width: 140
    height: 44
    textKey: dialogue.next
    wrap: word
    overrun: word_ellipsis
    maxLines: 2
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen failed: %v", err)
	}
	enc1, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	doc2, err := gamewidget.ParseScreen(enc1)
	if err != nil {
		t.Fatalf("ParseScreen(EncodeScreen) failed: %v", err)
	}
	enc2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("EncodeScreen second pass failed: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("screen round-trip not deterministic:\n--- first\n%s\n--- second\n%s", enc1, enc2)
	}

	built, err := gamewidget.BuildScreen(doc2, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return k },
	})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}
	lbl := built.Widget("body").(*gamewidget.Label)
	if lbl.Wrap != text.WrapWordSmart || lbl.Overrun != text.OverrunEllipsis || lbl.MaxLines != 3 {
		t.Fatalf("built label wrap/overrun/maxLines = (%v, %v, %d), want (WrapWordSmart, OverrunEllipsis, 3)", lbl.Wrap, lbl.Overrun, lbl.MaxLines)
	}
	btn := built.Widget("confirm").(*gamewidget.Button)
	if btn.Wrap != text.WrapWord || btn.Overrun != text.OverrunWordEllipsis || btn.MaxLines != 2 {
		t.Fatalf("built button wrap/overrun/maxLines = (%v, %v, %d), want (WrapWord, OverrunWordEllipsis, 2)", btn.Wrap, btn.Overrun, btn.MaxLines)
	}

	// Reject unknown wrap, unknown overrun, negative maxLines, and unsupported node types.
	badCases := []struct {
		name string
		yaml string
	}{
		{"unknown_wrap", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    textKey: k\n    wrap: hyphenate\n"},
		{"unknown_overrun", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    textKey: k\n    overrun: fade\n"},
		{"negative_maxLines", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    textKey: k\n    maxLines: -1\n"},
		{"wrap_on_container", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: container\n    wrap: word\n"},
		{"overrun_on_slider", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: slider\n    overrun: ellipsis\n"},
		{"maxLines_on_image", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: image\n    sprite: ui.png\n    maxLines: 2\n"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gamewidget.ParseScreen([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected ParseScreen to reject %s", tc.name)
			}
		})
	}
}

func TestCheckScreenWrapMaxLinesAndOverrunWarningVsOverflowError(t *testing.T) {
	// Scenario from issue #1419:
	// 1. status_ok: wraps to 2 lines within maxLines: 2 -> 0 errors, 0 warnings.
	// 2. status_cut: has overrun: ellipsis and needs 3+ lines -> Warning (IssueTextOverrun), NOT an error.
	// 3. status_overflow: no overrun and exceeds box width / maxLines -> Error (IssueTextOverflow).
	const raw = `version: 1
name: leaderboard-status
designWidth: 390
designHeight: 844
nodes:
  - id: status_ok
    type: label
    anchor: top_center
    width: 340
    textKey: lb.offline
    fontSize: 14
    wrap: word_smart
    maxLines: 2
  - id: status_cut
    type: label
    anchor: center
    width: 140
    textKey: lb.offline
    fontSize: 14
    wrap: word_smart
    maxLines: 2
    overrun: ellipsis
  - id: status_overflow
    type: label
    anchor: bottom_center
    width: 140
    textKey: lb.offline
    fontSize: 14
    wrap: word_smart
    maxLines: 2
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	locales := map[string]map[string]string{
		"en": {"lb.offline": "Offline: showing cached scores."},
		"ja": {"lb.offline": "オフラインです。保存済みのランキングを表示しています。"},
		"id": {"lb.offline": "Offline: menampilkan skor papan peringkat yang tersimpan di perangkat."},
	}
	devices := []gamewidget.DeviceProfile{
		{Name: "Phone Portrait", Class: gamewidget.DevicePhone, Width: 390, Height: 844, Touch: true},
	}

	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: locales,
		Devices: devices,
	})

	var sawOKIssue, sawCutWarning, sawCutError, sawOverflowError bool
	for _, iss := range issues {
		switch iss.NodeID {
		case "status_ok":
			sawOKIssue = true
		case "status_cut":
			if iss.Code == gamewidget.IssueTextOverrun && iss.Severity == gamewidget.SeverityWarning {
				sawCutWarning = true
			} else {
				sawCutError = true
			}
		case "status_overflow":
			if iss.Code == gamewidget.IssueTextOverflow && iss.Severity == gamewidget.SeverityError {
				sawOverflowError = true
			}
		}
	}
	if sawOKIssue {
		t.Fatalf("status_ok should fit within wrap + maxLines: 2 without issues, got: %+v", issues)
	}
	if !sawCutWarning || sawCutError {
		t.Fatalf("status_cut should emit SeverityWarning IssueTextOverrun only, got: %+v", issues)
	}
	if !sawOverflowError {
		t.Fatalf("status_overflow should emit SeverityError IssueTextOverflow, got: %+v", issues)
	}

	// Verify CheckScreen honors custom Theme.TextMeasurer (bitmap font metrics).
	wideFont := &text.Font{
		Face:       "wide",
		Size:       14,
		LineHeight: 16,
		Glyphs:     map[rune]text.Glyph{'A': {XAdvance: 40}},
	}
	narrowDoc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: tag\n    type: label\n    width: 100\n    textKey: k\n    fontSize: 14\n"))
	if err != nil {
		t.Fatal(err)
	}
	th := gamewidget.DefaultTheme()
	th.TextMeasurer = gamewidget.BitmapFontMeasurer(wideFont)
	measuredIssues := gamewidget.CheckScreen(narrowDoc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{"en": {"k": "AAA"}}, // 3 * 40 = 120 > 100
		Devices: devices,
		Theme:   &th,
	})
	foundMeasuredOverflow := false
	for _, iss := range measuredIssues {
		if iss.NodeID == "tag" && iss.Code == gamewidget.IssueTextOverflow {
			foundMeasuredOverflow = true
		}
	}
	if !foundMeasuredOverflow {
		t.Fatalf("expected CheckScreen with BitmapFontMeasurer to report overflow for 120pt text in 100pt box, got %+v", measuredIssues)
	}
}

func TestGermanAndJapaneseDialogueBoxBeforeAfterScreenshots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nsgo windows.PlatformTextEngine().Prepare passes nil *window and panics in (*preparedText).Layout")
	}
	engine := nsgotest.PlatformTextEngine()
	if engine == nil {
		t.Skip("no windowless platform text engine on this target")
	}

	renderDialogue := func(speaker, body, buttonText string, after bool) *image.RGBA {
		d := core.NewDrawing(engine)
		const W, H float32 = 420, 190
		// Dark game scene backdrop so the dialogue frame stands out clearly.
		d.SetFillColor(core.RGB(0x0b1020)).FillRect(0, 0, W, H)

		th := gamewidget.DefaultTheme()
		th.PanelBackground = core.RGBA(0x161f30, 0.96)
		th.PanelBorder = core.RGB(0x475569)
		th.Background = core.RGB(0x2563eb)
		th.Border = core.RGB(0x60a5fa)
		th.Text = core.RGB(0xf8fafc)
		th.Padding = 10
		th.CornerRadius = 8

		titleLbl := &gamewidget.Label{
			Text:  speaker,
			Color: core.RGB(0xfbbf24),
			Font:  core.Font{Size: 13, Weight: core.FontWeightBold},
		}

		bodyLbl := &gamewidget.Label{
			Text:   body,
			Color:  core.RGB(0xf1f5f9),
			Font:   core.Font{Size: 14},
			Width:  320,
			Height: 68,
		}
		btn := &gamewidget.Button{
			Text:   buttonText,
			Font:   core.Font{Size: 13, Weight: core.FontWeightMedium},
			Width:  124,
			Height: 34,
		}
		if after {
			bodyLbl.Wrap = text.WrapWordSmart
			bodyLbl.MaxLines = 3
			bodyLbl.Overrun = text.OverrunWordEllipsis
			btn.Wrap = text.WrapNone
			btn.Overrun = text.OverrunEllipsis
		}

		panel := &gamewidget.Panel{
			Width:   348,
			Height:  152,
			Padding: core.Edges{Left: 14, Right: 14, Top: 12, Bottom: 12},
			Child: &gamewidget.VBox{
				Spacing: 8,
				Align:   gamewidget.AlignStretch,
				Children: []gamewidget.Widget{
					titleLbl,
					bodyLbl,
					&gamewidget.HBox{
						Justify:  gamewidget.JustifyEnd,
						Children: []gamewidget.Widget{btn},
					},
				},
			},
		}
		canvas := &gamewidget.ScreenCanvas{
			Items: []gamewidget.AnchoredItem{
				{ID: "dialogue", Widget: panel, Anchor: gamewidget.AnchorCenter},
			},
		}
		root := gamewidget.NewRoot(canvas)
		root.Theme = &th
		root.Draw(d, core.Bounds{Size: core.Size{Width: core.Points(W), Height: core.Points(H)}})

		img, err := nsgotest.Render(d, core.Size{Width: core.Points(W), Height: core.Points(H)}, 2)
		if err != nil {
			t.Fatalf("nsgotest.Render: %v", err)
		}
		return img
	}

	deSpeaker := "KARTENMEISTERIN"
	deBody := "Willkommen in den Nebelbergen! Deine Ausrüstungsgegenstände wurden sicher im Lagerhaus aufbewahrt und stehen jederzeit für die nächste Expedition bereit."
	deBtn := "Weiterlesen & Ausrüsten"

	jaSpeaker := "案内人"
	jaBody := "霧の山脈へようこそ。「いにしえの鍵」を探し出し、門の封印を解いてください。途中で見つけた道具は拠点の倉庫に保管されます。"
	jaBtn := "次の会話へ進む"

	deBefore := renderDialogue(deSpeaker, deBody, deBtn, false)
	deAfter := renderDialogue(deSpeaker, deBody, deBtn, true)
	jaBefore := renderDialogue(jaSpeaker, jaBody, jaBtn, false)
	jaAfter := renderDialogue(jaSpeaker, jaBody, jaBtn, true)

	// Sanity check: rendered before and after images must visibly differ.
	diffCount := func(a, b *image.RGBA) int {
		n := 0
		for i := 0; i < len(a.Pix) && i < len(b.Pix); i += 4 {
			if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] {
				n++
			}
		}
		return n
	}
	if d := diffCount(deBefore, deAfter); d < 1000 {
		t.Fatalf("German before/after screenshots differ by only %d pixels", d)
	}
	if d := diffCount(jaBefore, jaAfter); d < 1000 {
		t.Fatalf("Japanese before/after screenshots differ by only %d pixels", d)
	}

	if os.Getenv("NSGO_WRITE_SCREENSHOTS") == "1" {
		dir := filepath.Join("..", "..", "..", "docs", "screenshots", "text-wrapping")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		save := func(name string, img *image.RGBA) {
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
		save("german-before.png", deBefore)
		save("german-after.png", deAfter)
		save("japanese-before.png", jaBefore)
		save("japanese-after.png", jaAfter)
	}
}
