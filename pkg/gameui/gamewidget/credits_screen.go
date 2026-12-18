package gamewidget

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultNoticesPageLines = 100

// CreditsText holds the user-visible strings of CreditsScreen, AboutPanel and CreditsOverlay, so a game can localize them.
// Partial structs inherit unset fields from DefaultCreditsText. To change locale, build the screen again with the new text.
type CreditsText struct {
	Version  string
	Build    string
	Platform string
	OS       string
	Team     string
	Assets   string
	// OtherLicense labels the asset group for entries without a license when other entries have one.
	OtherLicense string
	Notices      string
	// NoNotices replaces the notices when core.ThirdPartyNotices() is empty, as it is in development builds.
	NoNotices   string
	Development string
	Credits     string
	Copy        string
	Copied      string
	PrevPage    string
	NextPage    string
	Page        string
	Back        string
}

// DefaultCreditsText returns the English strings used by CreditsScreen, AboutPanel and CreditsOverlay.
func DefaultCreditsText() CreditsText {
	return CreditsText{
		Version:      "Version",
		Build:        "Build",
		Platform:     "Platform",
		OS:           "OS",
		Team:         "Team",
		Assets:       "Assets",
		OtherLicense: "Other",
		Notices:      "Third-party notices",
		NoNotices:    "Third-party notices are unavailable in development builds.",
		Development:  "Development",
		Credits:      "Credits",
		Copy:         "Copy",
		Copied:       "Copied",
		PrevPage:     "Previous",
		NextPage:     "Next",
		Page:         "Page",
		Back:         "Back",
	}
}

func resolveCreditsText(in CreditsText) CreditsText {
	def := DefaultCreditsText()
	for _, f := range []struct {
		dst *string
		def string
	}{
		{&in.Version, def.Version}, {&in.Build, def.Build}, {&in.Platform, def.Platform}, {&in.OS, def.OS},
		{&in.Team, def.Team}, {&in.Assets, def.Assets}, {&in.OtherLicense, def.OtherLicense},
		{&in.Notices, def.Notices}, {&in.NoNotices, def.NoNotices},
		{&in.Development, def.Development}, {&in.Credits, def.Credits},
		{&in.Copy, def.Copy}, {&in.Copied, def.Copied},
		{&in.PrevPage, def.PrevPage}, {&in.NextPage, def.NextPage}, {&in.Page, def.Page},
		{&in.Back, def.Back},
	} {
		if *f.dst == "" {
			*f.dst = f.def
		}
	}
	return in
}

// withAppDefaults fills an empty title, version and build from core.App().
func withAppDefaults(c Credits) Credits {
	app := core.App()
	if c.Title == "" {
		c.Title = app.Name
	}
	if c.Version == "" {
		c.Version = app.Version
	}
	if c.Build == "" {
		c.Build = app.Build
	}
	return c
}

// creditsLine is a wrapping label that takes the width of its column, so long lines never clip on narrow screens.
func creditsLine(s string, size core.Points) *Label {
	return &Label{Text: s, Font: core.Font{Size: size}, Wrap: text.WrapWordSmart, Align: AlignStretch, TextAlign: core.TextAlignStart}
}

type assetCreditGroup struct {
	License string
	Entries []CreditEntry
}

// groupAssetCredits groups asset entries by license (sorted lexicographically, with unlicensed entries placed last) and stably sorts entries within each group by name.
func groupAssetCredits(entries []CreditEntry, otherLabel string) []assetCreditGroup {
	if len(entries) == 0 {
		return nil
	}
	sorted := (Credits{Entries: entries}).Sorted()
	byLicense := map[string][]CreditEntry{}
	var licenses []string
	for _, e := range sorted {
		lic := strings.TrimSpace(e.License)
		if _, seen := byLicense[lic]; !seen {
			licenses = append(licenses, lic)
		}
		byLicense[lic] = append(byLicense[lic], e)
	}
	hasLicensed := false
	for _, lic := range licenses {
		if lic != "" {
			hasLicensed = true
			break
		}
	}
	slices.SortFunc(licenses, func(a, b string) int {
		if a == b {
			return 0
		}
		if a == "" {
			return 1
		}
		if b == "" {
			return -1
		}
		return strings.Compare(a, b)
	})
	groups := make([]assetCreditGroup, 0, len(licenses))
	for _, lic := range licenses {
		label := lic
		if label == "" && hasLicensed {
			label = otherLabel
		}
		groups = append(groups, assetCreditGroup{License: label, Entries: byLicense[lic]})
	}
	return groups
}

type noticeLine struct {
	Text    string
	Heading bool
}

func isNoticeUnderline(line string) bool {
	s := strings.TrimSpace(line)
	if len(s) < 3 {
		return false
	}
	for i := range len(s) {
		if s[i] != '-' {
			return false
		}
	}
	return true
}

// parseThirdPartyNotices turns the text returned by core.ThirdPartyNotices() into lines, recognizing NSGo's "<module>\n---..." headings so each module renders as a distinct heading without raw underline dashes.
func parseThirdPartyNotices(raw string) ([]noticeLine, []string) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if trimmed == "" {
		return nil, nil
	}
	rawLines := strings.Split(trimmed, "\n")
	lines := make([]noticeLine, 0, len(rawLines))
	var headings []string
	for i := 0; i < len(rawLines); i++ {
		line := rawLines[i]
		textLine := strings.TrimSpace(line)
		if textLine != "" && i+1 < len(rawLines) && isNoticeUnderline(rawLines[i+1]) {
			lines = append(lines, noticeLine{Text: textLine, Heading: true})
			headings = append(headings, textLine)
			i++ // skip the underline row
			continue
		}
		if textLine == "" {
			lines = append(lines, noticeLine{Text: " "})
			continue
		}
		lines = append(lines, noticeLine{Text: line})
	}
	return lines, headings
}

// paginateNoticeLines splits notice lines into pages of at most pageSize lines, preferring to start a new page at a module heading rather than orphaning a heading near the bottom of a page.
func paginateNoticeLines(lines []noticeLine, pageSize int) [][]noticeLine {
	if pageSize <= 0 {
		pageSize = defaultNoticesPageLines
	}
	if len(lines) == 0 {
		return nil
	}
	if len(lines) <= pageSize {
		return [][]noticeLine{lines}
	}
	minBeforeHeading := max(1, pageSize*3/4)
	var pages [][]noticeLine
	start := 0
	for start < len(lines) {
		end := min(start+pageSize, len(lines))
		if end < len(lines) {
			for i := end - 1; i >= start+minBeforeHeading; i-- {
				if lines[i].Heading {
					end = i
					break
				}
			}
		}
		if end <= start {
			end = min(start+pageSize, len(lines))
		}
		pages = append(pages, lines[start:end])
		start = end
	}
	return pages
}

func formatCreditEntryLine(entry CreditEntry) string {
	line := entry.Name
	if entry.Author != "" {
		line += " — " + entry.Author
	}
	if entry.License != "" {
		line += " (" + entry.License + ")"
	}
	return line
}

func creditEntrySource(entry CreditEntry) string {
	if entry.Source != "" {
		return entry.Source
	}
	return entry.URL
}

// CreditsScreenConfig configures a CreditsScreen. Team members keep their authored order, assets are grouped by license and sorted by name within each group, and third-party notices collected by nsgo build are split into module headings and paged so long notices are not laid out all at once.
type CreditsScreenConfig struct {
	// Credits supplies the title, version, team and asset entries. An empty title, version or build falls back to core.App().
	Credits Credits
	// Notices is the third-party notice text, normally core.ThirdPartyNotices().
	Notices string
	// NoticesPageLines sets the maximum number of notice lines laid out per page. Values <= 0 use the default (100).
	NoticesPageLines int
	// Text localizes the screen's strings.
	Text  CreditsText
	Theme *Theme
	// OnBack runs when Back is activated or NavBack is handled.
	OnBack func()
}

// CreditsScreen displays attribution and bundled third-party license notices in a focusable,
// scrollable view that fills the bounds it is laid out in. Long notices are split into pages of
// wrapping lines so a full notice file is never laid out at once.
type CreditsScreen struct {
	root           *Root
	nav            *SpatialNavigator
	onBack         func()
	back           *Button
	prevBtn        *Button
	nextBtn        *Button
	pageLabel      *Label
	content        *Scroll
	body           *VBox
	txt            CreditsText
	credits        Credits
	assetGroups    []assetCreditGroup
	noticePages    [][]noticeLine
	noticeHeadings []string
	page           int
}

// NewCreditsScreen constructs a CreditsScreen ready for layout and input.
func NewCreditsScreen(cfg CreditsScreenConfig) *CreditsScreen {
	txt := resolveCreditsText(cfg.Text)
	credits := withAppDefaults(cfg.Credits)
	groups := groupAssetCredits(credits.Entries, txt.OtherLicense)
	noticeLines, headings := parseThirdPartyNotices(cfg.Notices)
	pages := paginateNoticeLines(noticeLines, cfg.NoticesPageLines)

	s := &CreditsScreen{
		onBack:         cfg.OnBack,
		txt:            txt,
		credits:        credits,
		assetGroups:    groups,
		noticePages:    pages,
		noticeHeadings: headings,
	}
	s.body = &VBox{Spacing: 4, Padding: core.Edges{Top: 8, Right: 12, Bottom: 8, Left: 12}, Align: AlignStretch}
	s.content = &Scroll{Child: s.body, Vertical: true, Inertia: true, Flex: 1, Align: AlignStretch, Padding: core.Edges{Top: 4, Right: 4, Bottom: 4, Left: 4}}
	s.back = &Button{Text: txt.Back, Width: 120, Height: 36, Align: AlignStart, OnClick: s.Back}

	var footer Widget = s.back
	if len(pages) > 1 {
		s.prevBtn = &Button{Text: txt.PrevPage, Width: 108, Height: 36, Align: AlignCenter, OnClick: s.PrevPage}
		s.pageLabel = &Label{Flex: 1, Align: AlignCenter, TextAlign: core.TextAlignCenter}
		s.nextBtn = &Button{Text: txt.NextPage, Width: 108, Height: 36, Align: AlignCenter, OnClick: s.NextPage}
		footer = &HBox{
			Children: []Widget{s.back, s.prevBtn, s.pageLabel, s.nextBtn},
			Spacing:  8,
			Height:   36,
			Align:    AlignStretch,
		}
	}

	rootChild := &VBox{Children: []Widget{s.content, footer}, Spacing: 8, Padding: core.Edges{Top: 12, Right: 12, Bottom: 12, Left: 12}, Align: AlignStretch}
	s.root = NewRoot(rootChild)
	s.root.Theme = cfg.Theme
	s.nav = NewSpatialNavigator(s.root)
	s.nav.OnBack = s.Back
	s.rebuildBody()
	s.wireNav()
	return s
}

func (s *CreditsScreen) rebuildBody() {
	children := []Widget{
		creditsLine(s.credits.Title, 22),
		creditsLine(s.txt.Version+" "+s.credits.Version+buildSuffix(s.credits.Build), 0),
	}
	if s.page == 0 {
		if len(s.credits.Team) > 0 {
			children = append(children, creditsLine(s.txt.Team, 16))
			for _, person := range s.credits.Team {
				line := person.Name
				if person.Role != "" {
					line += " — " + person.Role
				}
				children = append(children, creditsLine(line, 0))
			}
		}
		if len(s.assetGroups) > 0 {
			children = append(children, creditsLine(s.txt.Assets, 16))
			for _, group := range s.assetGroups {
				if group.License != "" {
					children = append(children, creditsLine(group.License, 14))
				}
				for _, entry := range group.Entries {
					children = append(children, creditsLine(formatCreditEntryLine(entry), 0))
					if src := creditEntrySource(entry); src != "" {
						children = append(children, creditsLine(src, 0))
					}
					if notice := strings.TrimSpace(entry.Notice); notice != "" {
						for _, nl := range strings.Split(strings.ReplaceAll(notice, "\r\n", "\n"), "\n") {
							if strings.TrimSpace(nl) == "" {
								nl = " "
							}
							children = append(children, creditsLine(nl, 0))
						}
					}
				}
			}
		}
	}
	children = append(children, creditsLine(s.txt.Notices, 16))
	if len(s.noticePages) == 0 {
		children = append(children, creditsLine(s.txt.NoNotices, 0))
	} else {
		for _, nl := range s.noticePages[s.page] {
			var size core.Points
			if nl.Heading {
				size = 14
			}
			children = append(children, creditsLine(nl.Text, size))
		}
	}
	s.body.Children = children
	s.content.SetScrollOffset(0, 0)
	if s.pageLabel != nil {
		s.pageLabel.Text = fmt.Sprintf("%s %d / %d", s.txt.Page, s.page+1, len(s.noticePages))
	}
	if s.prevBtn != nil {
		s.prevBtn.Disabled = s.page == 0
	}
	if s.nextBtn != nil {
		s.nextBtn.Disabled = s.page >= len(s.noticePages)-1
	}
}

func (s *CreditsScreen) wireNav() {
	if s.prevBtn == nil && s.nextBtn == nil {
		return
	}
	s.back.Nav.Up = s.content
	s.prevBtn.Nav.Up = s.content
	s.nextBtn.Nav.Up = s.content
	s.back.Nav.Right = s.prevBtn
	s.prevBtn.Nav.Left = s.back
	s.prevBtn.Nav.Right = s.nextBtn
	s.nextBtn.Nav.Left = s.prevBtn
}

func buildSuffix(build string) string {
	if build == "" {
		return ""
	}
	return " (" + build + ")"
}

// Root returns the underlying gameui root.
func (s *CreditsScreen) Root() *Root { return s.root }

// Content returns the scroll container used for notices and attributions.
func (s *CreditsScreen) Content() *Scroll { return s.content }

// BackButton returns the screen's Back button.
func (s *CreditsScreen) BackButton() *Button { return s.back }

// PrevPageButton returns the previous-page button when notices span multiple pages, or nil otherwise.
func (s *CreditsScreen) PrevPageButton() *Button { return s.prevBtn }

// NextPageButton returns the next-page button when notices span multiple pages, or nil otherwise.
func (s *CreditsScreen) NextPageButton() *Button { return s.nextBtn }

// Page returns the 0-based active notice page index.
func (s *CreditsScreen) Page() int { return s.page }

// PageCount returns the number of notice pages (always at least 1).
func (s *CreditsScreen) PageCount() int {
	if len(s.noticePages) == 0 {
		return 1
	}
	return len(s.noticePages)
}

// SetPage switches the displayed notice page, clamping index to [0, PageCount()-1], and resets scroll to the top.
func (s *CreditsScreen) SetPage(index int) {
	maxPage := s.PageCount() - 1
	if index < 0 {
		index = 0
	}
	if index > maxPage {
		index = maxPage
	}
	if index == s.page {
		return
	}
	wasFocused := s.root.Focused()
	s.page = index
	s.rebuildBody()
	if b := s.root.Bounds(); b.Size.Width > 0 && b.Size.Height > 0 {
		s.root.Layout(b)
	}
	// If the focused paging button became disabled on the first or last page, move focus to its enabled sibling or Back.
	switch wasFocused {
	case s.nextBtn:
		if s.nextBtn != nil && s.nextBtn.Disabled {
			if s.prevBtn != nil && !s.prevBtn.Disabled {
				s.root.SetFocus(s.prevBtn)
			} else {
				s.root.SetFocus(s.back)
			}
		}
	case s.prevBtn:
		if s.prevBtn != nil && s.prevBtn.Disabled {
			if s.nextBtn != nil && !s.nextBtn.Disabled {
				s.root.SetFocus(s.nextBtn)
			} else {
				s.root.SetFocus(s.back)
			}
		}
	}
}

// NextPage advances to the next notice page when one exists.
func (s *CreditsScreen) NextPage() { s.SetPage(s.page + 1) }

// PrevPage moves to the previous notice page when one exists.
func (s *CreditsScreen) PrevPage() { s.SetPage(s.page - 1) }

// NoticeHeadings returns the module headings parsed from the third-party notices, in order.
func (s *CreditsScreen) NoticeHeadings() []string { return slices.Clone(s.noticeHeadings) }

// Back activates the screen's Back action.
func (s *CreditsScreen) Back() {
	if s.onBack != nil {
		s.onBack()
	}
}

// Layout lays out the screen inside bounds.
func (s *CreditsScreen) Layout(bounds core.Bounds) { s.root.Layout(bounds) }

// Draw renders the screen inside bounds.
func (s *CreditsScreen) Draw(d *core.Drawing, bounds core.Bounds) { s.root.Draw(d, bounds) }

// OnPointerMove forwards pointer movement.
func (s *CreditsScreen) OnPointerMove(p core.Point) bool { return s.root.OnPointerMove(p) }

// OnPointerDown forwards pointer presses.
func (s *CreditsScreen) OnPointerDown(p core.Point) bool { return s.root.OnPointerDown(p) }

// OnPointerUp forwards pointer releases.
func (s *CreditsScreen) OnPointerUp(p core.Point) bool { return s.root.OnPointerUp(p) }

// OnPress forwards completed press events.
func (s *CreditsScreen) OnPress(ev core.PressEvent) bool { return s.root.OnPress(ev) }

// OnKeyDown forwards keyboard navigation.
func (s *CreditsScreen) OnKeyDown(ev core.KeyEvent) bool { return s.root.OnKeyDown(ev) }

// HandleAction forwards logical navigation actions.
func (s *CreditsScreen) HandleAction(action NavAction) bool { return s.nav.HandleAction(action) }

// OnTouch forwards touch input.
func (s *CreditsScreen) OnTouch(ev core.TouchEvent) bool { return s.root.OnTouch(ev) }

// AboutPanelConfig configures an AboutPanel.
type AboutPanelConfig struct {
	// Credits supplies the title, version and build. Empty values fall back to core.App().
	Credits Credits
	// Platform is the user-facing platform name. It defaults to runtime.GOOS.
	Platform string
	// OS is the operating system and version, such as one built from core.Env.OSVersion(). The row is hidden when empty.
	OS string
	// OnCopy runs when Copy is activated, receiving the formatted multi-line support summary (for example to write to cx.SetClipboard).
	OnCopy    func(summary string)
	OnCredits func()
	// OnBack runs when Back is activated or NavBack is handled.
	OnBack func()
	// Text localizes the panel's strings.
	Text  CreditsText
	Theme *Theme
}

func aboutInfoLines(cfg AboutPanelConfig, txt CreditsText) []string {
	credits := withAppDefaults(cfg.Credits)
	platform := cfg.Platform
	if platform == "" {
		platform = runtime.GOOS
	}
	build := credits.Build
	if build == "" {
		build = txt.Development
	}
	lines := []string{
		credits.Title,
		txt.Version + " " + credits.Version,
		txt.Build + " " + build,
		txt.Platform + " " + platform,
	}
	if cfg.OS != "" {
		lines = append(lines, txt.OS+" "+cfg.OS)
	}
	return lines
}

// AboutPanel displays app identity and build information, a Copy button for support, and a link to Credits.
type AboutPanel struct {
	root    *Root
	nav     *SpatialNavigator
	onCopy  func(string)
	onBack  func()
	txt     CreditsText
	copyBtn *Button
	credits *Button
	back    *Button
	lines   []*Label
}

// NewAboutPanel constructs an AboutPanel. Platform and OS are supplied by the host because
// projects often expose a user-facing platform name instead of a raw runtime enum.
func NewAboutPanel(cfg AboutPanelConfig) *AboutPanel {
	txt := resolveCreditsText(cfg.Text)
	rawLines := aboutInfoLines(cfg, txt)
	a := &AboutPanel{onCopy: cfg.OnCopy, onBack: cfg.OnBack, txt: txt}
	a.lines = make([]*Label, len(rawLines))
	for i, textLine := range rawLines {
		var size core.Points
		if i == 0 {
			size = 22
		}
		a.lines[i] = creditsLine(textLine, size)
	}
	children := make([]Widget, 0, len(a.lines)+3)
	for _, l := range a.lines {
		children = append(children, l)
	}
	a.copyBtn = &Button{Text: txt.Copy, Width: 140, Height: 36, Align: AlignStart, OnClick: a.Copy}
	a.credits = &Button{Text: txt.Credits, Width: 140, Height: 36, Align: AlignStart, OnClick: cfg.OnCredits}
	a.back = &Button{Text: txt.Back, Width: 120, Height: 36, Align: AlignStart, OnClick: a.Back}
	children = append(children, a.copyBtn, a.credits, a.back)
	a.root = NewRoot(&VBox{Children: children, Spacing: 8, Padding: core.Edges{Top: 16, Right: 16, Bottom: 16, Left: 16}, Align: AlignStretch})
	a.root.Theme = cfg.Theme
	a.nav = NewSpatialNavigator(a.root)
	a.nav.OnBack = a.Back
	return a
}

// Root returns the underlying gameui root.
func (a *AboutPanel) Root() *Root { return a.root }

// CopyButton returns the button that copies the formatted support summary.
func (a *AboutPanel) CopyButton() *Button { return a.copyBtn }

// CreditsButton returns the button linking to the credits screen.
func (a *AboutPanel) CreditsButton() *Button { return a.credits }

// BackButton returns the panel's Back button.
func (a *AboutPanel) BackButton() *Button { return a.back }

// Lines returns the panel's information rows: title, version, build, platform and, when set, OS.
func (a *AboutPanel) Lines() []string {
	out := make([]string, len(a.lines))
	for i, l := range a.lines {
		out[i] = l.Text
	}
	return out
}

// SupportSummary returns the newline-joined identity and environment rows suitable for support tickets.
func (a *AboutPanel) SupportSummary() string {
	return strings.Join(a.Lines(), "\n")
}

// Copy invokes OnCopy with SupportSummary and updates the Copy button caption to CreditsText.Copied.
func (a *AboutPanel) Copy() {
	if a.onCopy != nil {
		a.onCopy(a.SupportSummary())
	}
	a.copyBtn.Text = a.txt.Copied
}

// Back activates the panel's Back action.
func (a *AboutPanel) Back() {
	if a.onBack != nil {
		a.onBack()
	}
}

// Layout lays out the panel inside bounds.
func (a *AboutPanel) Layout(bounds core.Bounds) { a.root.Layout(bounds) }

// Draw renders the panel inside bounds.
func (a *AboutPanel) Draw(d *core.Drawing, bounds core.Bounds) { a.root.Draw(d, bounds) }

// OnPointerMove forwards pointer movement.
func (a *AboutPanel) OnPointerMove(p core.Point) bool { return a.root.OnPointerMove(p) }

// OnPointerDown forwards pointer presses.
func (a *AboutPanel) OnPointerDown(p core.Point) bool { return a.root.OnPointerDown(p) }

// OnPointerUp forwards pointer releases.
func (a *AboutPanel) OnPointerUp(p core.Point) bool { return a.root.OnPointerUp(p) }

// OnPress forwards completed press events.
func (a *AboutPanel) OnPress(ev core.PressEvent) bool { return a.root.OnPress(ev) }

// OnKeyDown forwards keyboard navigation.
func (a *AboutPanel) OnKeyDown(ev core.KeyEvent) bool { return a.root.OnKeyDown(ev) }

// HandleAction forwards logical navigation actions.
func (a *AboutPanel) HandleAction(action NavAction) bool { return a.nav.HandleAction(action) }

// OnTouch forwards touch input.
func (a *AboutPanel) OnTouch(ev core.TouchEvent) bool { return a.root.OnTouch(ev) }
