package gamewidget_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
)

// creditsTexts returns the text of every label in the credits screen's scroll body, in order.
func creditsTexts(t *testing.T, s *gamewidget.CreditsScreen) []string {
	t.Helper()
	body, ok := s.Content().ChildWidgets()[0].(*gamewidget.VBox)
	if !ok {
		t.Fatalf("credits body is %T, want *gamewidget.VBox", s.Content().ChildWidgets()[0])
	}
	var out []string
	for _, c := range body.Children {
		if l, ok := c.(*gamewidget.Label); ok {
			out = append(out, l.Text)
		}
	}
	return out
}

func TestCreditsScreenSortsEntriesAndShowsEmptyNotices(t *testing.T) {
	s := gamewidget.NewCreditsScreen(gamewidget.CreditsScreenConfig{
		Credits: gamewidget.Credits{Title: "Demo", Version: "1.2", Entries: []gamewidget.CreditEntry{{Name: "zeta"}, {Name: "alpha", Author: "Ann", License: "MIT"}}},
	})
	texts := creditsTexts(t, s)
	alpha, zeta := slices.Index(texts, "alpha — Ann (MIT)"), slices.Index(texts, "zeta")
	if alpha < 0 || zeta < 0 || alpha > zeta {
		t.Fatalf("entries not shown in name order: %q", texts)
	}
	if !slices.Contains(texts, gamewidget.DefaultCreditsText().NoNotices) {
		t.Fatalf("empty notices should show the placeholder line, got %q", texts)
	}
}

func TestCreditsScreenFallsBackToAppMetadata(t *testing.T) {
	app := core.App()
	s := gamewidget.NewCreditsScreen(gamewidget.CreditsScreenConfig{})
	texts := creditsTexts(t, s)
	if texts[0] != app.Name {
		t.Fatalf("title = %q, want core.App().Name %q", texts[0], app.Name)
	}
	if !strings.HasPrefix(texts[1], "Version "+app.Version) {
		t.Fatalf("version line = %q, want core.App().Version %q", texts[1], app.Version)
	}
}

func TestCreditsScreenNavigationReachesEndOfLongNotices(t *testing.T) {
	var notices strings.Builder
	for range 200 {
		notices.WriteString("Copyright (c) 2009 The Go Authors. All rights reserved. Redistribution and use in source and binary forms, with or without modification, are permitted.\n")
	}
	back := false
	s := gamewidget.NewCreditsScreen(gamewidget.CreditsScreenConfig{
		Credits: gamewidget.Credits{Title: "Demo", Version: "1.2"},
		Notices: notices.String(),
		OnBack:  func() { back = true },
	})
	s.Layout(core.Bounds{Size: core.Size{Width: 360, Height: 640}})
	sc := s.Content()
	if !(sc.MaxScrollY() > 0) {
		t.Fatalf("long notices should be scrollable, got max scroll %v", sc.MaxScrollY())
	}
	if !s.Root().SetFocus(sc) {
		t.Fatal("the notice scroll should be focusable")
	}
	for i := 0; i < 10000 && sc.ScrollOffsetY() < sc.MaxScrollY(); i++ {
		if !s.HandleAction(gamewidget.NavDown) {
			t.Fatalf("NavDown stopped at offset %v of %v", sc.ScrollOffsetY(), sc.MaxScrollY())
		}
	}
	if sc.ScrollOffsetY() != sc.MaxScrollY() {
		t.Fatalf("NavDown never reached the end: offset %v of %v", sc.ScrollOffsetY(), sc.MaxScrollY())
	}
	if !s.HandleAction(gamewidget.NavDown) || s.Root().Focused() != s.BackButton() {
		t.Fatalf("NavDown past the end should focus Back, focused %T", s.Root().Focused())
	}
	if !s.HandleAction(gamewidget.NavBack) || !back {
		t.Fatal("NavBack should run OnBack")
	}
}

func TestCreditsScreenWrapsLongLinesOnNarrowScreens(t *testing.T) {
	long := strings.Repeat("https://example.com/a/very/long/module/path ", 4)
	s := gamewidget.NewCreditsScreen(gamewidget.CreditsScreenConfig{
		Credits: gamewidget.Credits{Title: "Demo", Version: "1.2"},
		Notices: long,
	})
	const width = 320
	s.Layout(core.Bounds{Size: core.Size{Width: width, Height: 480}})
	body := s.Content().ChildWidgets()[0].(*gamewidget.VBox)
	for _, c := range body.Children {
		l := c.(*gamewidget.Label)
		if r := l.Bounds().Origin.X + l.Bounds().Size.Width; !(r <= width) {
			t.Fatalf("label %q ends at x=%v, past the %v-wide screen", l.Text, r, width)
		}
	}
	last := body.Children[len(body.Children)-1].(*gamewidget.Label)
	if last.Text != strings.TrimSpace(long) {
		t.Fatalf("last line = %q", last.Text)
	}
	if h := last.Bounds().Size.Height; !(h >= 2*body.Children[1].Bounds().Size.Height) {
		t.Fatalf("long notice line height %v: expected it to wrap onto several lines", h)
	}
}

func TestAboutPanelButtonsInvokeCallbacks(t *testing.T) {
	var credits, back bool
	a := gamewidget.NewAboutPanel(gamewidget.AboutPanelConfig{
		Credits:   gamewidget.Credits{Title: "Demo", Version: "1.2", Build: "42"},
		Platform:  "web",
		OS:        "browser",
		OnCredits: func() { credits = true },
		OnBack:    func() { back = true },
	})
	a.CreditsButton().OnClick()
	if !credits {
		t.Fatal("Credits callback was not invoked")
	}
	a.Layout(core.Bounds{Size: core.Size{Width: 800, Height: 600}})
	if !a.HandleAction(gamewidget.NavBack) || !back {
		t.Fatal("NavBack should run OnBack")
	}
	want := []string{"Demo", "Version 1.2", "Build 42", "Platform web", "OS browser"}
	if got := a.Lines(); !slices.Equal(got, want) {
		t.Fatalf("Lines() = %q, want %q", got, want)
	}
}

func TestAboutPanelShowsAppMetadataAndLocalizedText(t *testing.T) {
	app := core.App()
	a := gamewidget.NewAboutPanel(gamewidget.AboutPanelConfig{Platform: "web", Text: gamewidget.CreditsText{Version: "バージョン", Back: "戻る"}})
	lines := a.Lines()
	if len(lines) != 4 {
		t.Fatalf("Lines() = %q: the OS row should be hidden when OS is empty", lines)
	}
	if lines[0] != app.Name || lines[1] != "バージョン "+app.Version {
		t.Fatalf("Lines() = %q, want core.App() name %q and version %q", lines, app.Name, app.Version)
	}
	if a.BackButton().Text != "戻る" || a.CreditsButton().Text != "Credits" {
		t.Fatalf("buttons = %q, %q: partial text should keep defaults for unset fields", a.BackButton().Text, a.CreditsButton().Text)
	}
}

func TestSettingsMenuOptionalAboutButton(t *testing.T) {
	called := false
	m := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{OnAbout: func() { called = true }})
	if m.AboutButton() == nil {
		t.Fatal("expected optional About button")
	}
	m.AboutButton().OnClick()
	if !called {
		t.Fatal("About callback was not invoked")
	}
	if gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{}).AboutButton() != nil {
		t.Fatal("About button should be absent without OnAbout")
	}
}

func TestSettingsMenuAboutButtonReachableByNavigation(t *testing.T) {
	m := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{OnAbout: func() {}})
	m.Layout(core.Bounds{Size: core.Size{Width: 1280, Height: 720}})
	_, _, reset, back := m.FooterButtons()
	if !m.Root().SetFocus(reset) {
		t.Fatal("could not focus Reset")
	}
	m.HandleAction(gamewidget.NavRight)
	if m.Root().Focused() != m.AboutButton() {
		t.Fatalf("NavRight from Reset focused %v, want About", m.Root().Focused())
	}
	m.HandleAction(gamewidget.NavRight)
	if m.Root().Focused() != back {
		t.Fatalf("NavRight from About focused %v, want Back", m.Root().Focused())
	}
	m.HandleAction(gamewidget.NavLeft)
	if m.Root().Focused() != m.AboutButton() {
		t.Fatalf("NavLeft from Back focused %v, want About", m.Root().Focused())
	}
}

func TestSettingsMenuAboutButtonFollowsText(t *testing.T) {
	m := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{OnAbout: func() {}, Text: gamewidget.SettingsText{About: "关于"}})
	if got := m.AboutButton().Text; got != "关于" {
		t.Fatalf("About label = %q, want 关于", got)
	}
	m.SetText(gamewidget.SettingsText{About: "情報"})
	if got := m.AboutButton().Text; got != "情報" {
		t.Fatalf("About label after SetText = %q, want 情報", got)
	}
	m.SetText(gamewidget.SettingsText{})
	if got := m.AboutButton().Text; got != "About" {
		t.Fatalf("About label with default text = %q, want About", got)
	}
}

func TestCreditsScreenGroupsAssetsByLicenseAndShowsSourceAndNotice(t *testing.T) {
	s := gamewidget.NewCreditsScreen(gamewidget.CreditsScreenConfig{
		Credits: gamewidget.Credits{
			Title:   "Demo",
			Version: "1.0",
			Team:    []gamewidget.CreditPerson{{Name: "Lin", Role: "Design"}},
			Entries: []gamewidget.CreditEntry{
				{Name: "assets/font.ttf", Author: "Ana", License: "OFL-1.1", Source: "https://example.com/font", Notice: "Copyright 2026 Ana"},
				{Name: "assets/hero.png", Author: "Kenney", License: "CC0-1.0"},
				{Name: "assets/sfx.wav", Author: "Bo", License: "CC0-1.0"},
				{Name: "assets/custom.png", Author: "Studio"},
			},
		},
	})
	texts := creditsTexts(t, s)
	idxCC0 := slices.Index(texts, "CC0-1.0")
	idxHero := slices.Index(texts, "assets/hero.png — Kenney (CC0-1.0)")
	idxSFX := slices.Index(texts, "assets/sfx.wav — Bo (CC0-1.0)")
	idxOFL := slices.Index(texts, "OFL-1.1")
	idxFont := slices.Index(texts, "assets/font.ttf — Ana (OFL-1.1)")
	idxSource := slices.Index(texts, "https://example.com/font")
	idxNotice := slices.Index(texts, "Copyright 2026 Ana")
	idxOther := slices.Index(texts, "Other")
	idxCustom := slices.Index(texts, "assets/custom.png — Studio")
	if !(idxCC0 >= 0 && idxCC0 < idxHero && idxHero < idxSFX && idxSFX < idxOFL && idxOFL < idxFont && idxFont < idxSource && idxSource < idxNotice && idxNotice < idxOther && idxOther < idxCustom) {
		t.Fatalf("assets not grouped by license in order: %q", texts)
	}
}

func TestCreditsScreenParsesModuleHeadingsAndPagesLongNotices(t *testing.T) {
	var notices strings.Builder
	notices.WriteString("Third-party license notices\n\n")
	for _, mod := range []string{"Go runtime and standard library (go1.27)", "github.com/ebitengine/purego v0.9.0", "go.yaml.in/yaml/v3 v3.0.4"} {
		notices.WriteString(mod + "\n" + strings.Repeat("-", len(mod)) + "\n\nLICENSE\n\n")
		for i := range 25 {
			notices.WriteString("Notice body line for " + mod + " " + strings.Repeat("x", i%5+1) + "\n")
		}
		notices.WriteString("\n")
	}
	s := gamewidget.NewCreditsScreen(gamewidget.CreditsScreenConfig{
		Credits:          gamewidget.Credits{Title: "Demo", Version: "1.0"},
		Notices:          notices.String(),
		NoticesPageLines: 30,
	})
	wantHeadings := []string{
		"Go runtime and standard library (go1.27)",
		"github.com/ebitengine/purego v0.9.0",
		"go.yaml.in/yaml/v3 v3.0.4",
	}
	if got := s.NoticeHeadings(); !slices.Equal(got, wantHeadings) {
		t.Fatalf("NoticeHeadings() = %q, want %q", got, wantHeadings)
	}
	if s.PageCount() < 2 {
		t.Fatalf("expected multiple pages, got %d", s.PageCount())
	}
	if s.PrevPageButton() == nil || s.NextPageButton() == nil {
		t.Fatal("expected pagination buttons for multi-page notices")
	}
	// Verify only one page is laid out at a time and no raw underline dashes appear.
	page0Texts := creditsTexts(t, s)
	if len(page0Texts) > 40 {
		t.Fatalf("page 0 laid out %d labels; expected single page only", len(page0Texts))
	}
	for _, line := range page0Texts {
		if strings.HasPrefix(line, "---") {
			t.Fatalf("raw underline dash line should not be rendered: %q", line)
		}
	}
	// Verify every module heading appears across the pages and pagination reaches the final page.
	var seenAll []string
	for p := 0; p < s.PageCount(); p++ {
		s.SetPage(p)
		seenAll = append(seenAll, creditsTexts(t, s)...)
	}
	for _, h := range wantHeadings {
		if !slices.Contains(seenAll, h) {
			t.Fatalf("module heading %q not found across pages", h)
		}
	}
	s.SetPage(0)
	s.NextPage()
	if s.Page() != 1 {
		t.Fatalf("Page() after NextPage = %d, want 1", s.Page())
	}
	s.PrevPage()
	if s.Page() != 0 {
		t.Fatalf("Page() after PrevPage = %d, want 0", s.Page())
	}

	// Keyboard/gamepad navigation skips disabled Prev on page 0 and moves focus off disabled Next on the last page.
	s.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 480}})
	s.Root().SetFocus(s.BackButton())
	if !s.HandleAction(gamewidget.NavRight) || s.Root().Focused() != s.NextPageButton() {
		t.Fatalf("NavRight from Back on page 0 focused %T, want NextPageButton", s.Root().Focused())
	}
	for s.Page() < s.PageCount()-1 {
		if !s.HandleAction(gamewidget.NavConfirm) {
			t.Fatalf("NavConfirm failed at page %d", s.Page())
		}
	}
	if s.Root().Focused() != s.PrevPageButton() {
		t.Fatalf("focus after reaching last page = %v, want PrevPageButton", s.Root().Focused())
	}
}

func TestAboutPanelCopyButtonInvokesOnCopyWithSupportSummary(t *testing.T) {
	var copied string
	a := gamewidget.NewAboutPanel(gamewidget.AboutPanelConfig{
		Credits:  gamewidget.Credits{Title: "Demo", Version: "1.2", Build: "42"},
		Platform: "macos",
		OS:       "15.1",
		OnCopy:   func(s string) { copied = s },
	})
	if a.CopyButton() == nil {
		t.Fatal("expected Copy button on AboutPanel")
	}
	a.CopyButton().OnClick()
	want := "Demo\nVersion 1.2\nBuild 42\nPlatform macos\nOS 15.1"
	if copied != want {
		t.Fatalf("copied = %q, want %q", copied, want)
	}
	if a.CopyButton().Text != gamewidget.DefaultCreditsText().Copied {
		t.Fatalf("Copy button caption = %q, want %q", a.CopyButton().Text, gamewidget.DefaultCreditsText().Copied)
	}
}

func TestSettingsMenuOptionalAboutTab(t *testing.T) {
	defaultMenu := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{})
	if defaultMenu.TabButton(gamewidget.SettingsTabAbout) != nil {
		t.Fatal("About tab should be absent when SettingsMenuConfig.About is nil")
	}

	var copied string
	var creditsOpened bool
	m := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{
		About: &gamewidget.AboutPanelConfig{
			Credits:   gamewidget.Credits{Title: "Skyline", Version: "2.0.1", Build: "99"},
			Platform:  "linux",
			OS:        "6.12",
			OnCopy:    func(s string) { copied = s },
			OnCredits: func() { creditsOpened = true },
		},
	})
	if m.TabButton(gamewidget.SettingsTabAbout) == nil {
		t.Fatal("expected SettingsTabAbout tab button")
	}
	m.SetTab(gamewidget.SettingsTabAbout)
	if m.Tab() != gamewidget.SettingsTabAbout {
		t.Fatalf("Tab() = %v, want SettingsTabAbout", m.Tab())
	}
	wantLines := []string{"Skyline", "Version 2.0.1", "Build 99", "Platform linux", "OS 6.12"}
	if got := m.AboutLines(); !slices.Equal(got, wantLines) {
		t.Fatalf("AboutLines() = %q, want %q", got, wantLines)
	}
	m.AboutCopyButton().OnClick()
	if copied != strings.Join(wantLines, "\n") {
		t.Fatalf("copied = %q, want %q", copied, strings.Join(wantLines, "\n"))
	}
	m.AboutCreditsButton().OnClick()
	if !creditsOpened {
		t.Fatal("About tab Credits button did not invoke OnCredits")
	}
	m.SetText(gamewidget.SettingsText{About: "关于"})
	if got := m.TabButton(gamewidget.SettingsTabAbout).Text; got != "关于" {
		t.Fatalf("About tab caption = %q, want 关于", got)
	}
}
