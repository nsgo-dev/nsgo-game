package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/ui"
)

// page is one of the app's pages, the routes of its navigation stack.
type page uint8

const (
	pageHome page = iota
	pagePlay
	pageSettings
	pageStats
	pageCredits
)

// route is a page of the navigation stack. The play page's resume continues the run kept in the save slot instead of starting a new one; tab selects the initial tab of the Settings page.
type route struct {
	page   page
	resume bool
	tab    settingsTab
}

const (
	// storagePrefix names the app's keys in its storage: the settings under shell2d.settings, and the stats and the run left in progress in the save store's slots.
	storagePrefix = "shell2d"
	statsSlot     = "stats"
	runSlot       = "run"
	// saveVersion is the version of the stats and run slots; raise it and register a save.WithMigration when what they hold changes.
	saveVersion = 1
	// stepRate is the game's fixed steps a second.
	stepRate = 60
	// firstFrameBackground is the page background of NSGo's dark theme, which the app always shows (game.yaml's window appearance), and which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
	firstFrameBackground = 0x1f1f1f
)

// The mixer groups, which game.yaml's audio buses configure.
const (
	musicGroup = "music"
	sfxGroup   = "sfx"
)

// Action names, which game.yaml's input map binds to keys and controller buttons.
const (
	actionLeft     = "left"
	actionRight    = "right"
	actionBack     = "back"
	actionSettings = "settings"
	// axisMove is the controller's left stick, steering the ship.
	axisMove = "moveX"
)

// rebindable are the actions the Controls tab rebinds, in its order, with the string that names each. Their defaults are game.yaml's bindings.
var rebindable = []struct{ name, label string }{
	{actionLeft, "action.left"},
	{actionRight, "action.right"},
	{actionSettings, "action.settings"},
	{actionBack, "action.back"},
}

// stats is the Stats page, kept in the save store and updated when a run ends.
type stats struct {
	Best int `json:"best"`
	Runs int `json:"runs"`
	// PlayMillis is the total time of every finished run, in milliseconds.
	PlayMillis int64 `json:"playMillis"`
}

func (s stats) playTime() time.Duration { return time.Duration(s.PlayMillis) * time.Millisecond }

// shell is the app around the game: its navigation stack and what every page shares, the settings, the mixer, the input actions, the strings and the save store.
type shell struct {
	cx   *core.Scope
	nav  *base.Nav[route]
	text *l10n.Localizer

	settingsStore   *save.DefaultSettingsStore
	settings        *core.Signal[save.Settings]
	defaults        save.Settings
	assist          *a11y.Assist
	firstLaunch     *gameui.FirstLaunchSettings
	firstLaunchOpen *core.Signal[bool]
	mixer           *sound.Mixer
	actions         *input.Actions

	// store keeps the stats and the run in progress; statsReadable is false when the stats slot could not be read, so it is not overwritten.
	store         *save.Store
	statsReadable bool
	stats         *core.Signal[stats]
	hasRun        *core.Signal[bool]
	saveFailed    *core.Signal[bool]
	creditsView   *core.Signal[gameui.CreditsOverlayView]

	// newSeed seeds each new run; onPlay, when set, receives each play page as it mounts, as the tests do to look inside it.
	newSeed func() uint64
	onPlay  func(*play)
}

// Root is the app's root component: a navigation stack of NSGo pages with the game as one of them.
func Root(cx *core.Scope) core.Node { return root(cx, nil) }

// root is Root, handing the shell to onReady before any page mounts when it is not nil, as the tests do to look inside it.
func root(cx *core.Scope, onReady func(*shell)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationPortrait)
	s := newShell(cx)
	if onReady != nil {
		onReady(s)
	}
	// A controller moves the focus between the pages' controls, presses with South and goes back with East; the play page takes the controller for the game while it is on top.
	gamepad.EnableFocusNavigation(cx)
	return core.View{
		Style: core.Style{FlexGrow: 1},
		Children: []core.Node{
			s.nav.Stack(core.Style{FlexGrow: 1}, s.page),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     s.creditsView.Get,
				OnChange: s.creditsView.Set,
				Credits:  s.appCredits(),
			}),
			s.firstLaunch.View(cx),
		},
	}
}

func (s *shell) appCredits() gameui.Credits {
	app := core.App()
	var team []gameui.CreditPerson
	for _, g := range gameCredits.Groups {
		for _, e := range g.Entries {
			team = append(team, gameui.CreditPerson{Name: e.Name, Role: e.Role.in(s.text.Locale())})
		}
	}
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
		Team:    team,
	}
}

// newShell loads the settings and applies them before anything plays, and loads the stats.
func newShell(cx *core.Scope) *shell {
	s := &shell{
		cx:          cx,
		nav:         base.NewNav(cx, route{page: pageHome}),
		text:        l10n.NewLocalizer(cx, catalog),
		actions:     input.NewActions(),
		mixer:       sound.NewMixer(cx, storagePrefix+".sound"),
		store:       save.NewStorageStore(cx.Storage(), storagePrefix, save.WithVersion(saveVersion)),
		stats:       core.NewSignal(cx, stats{}),
		hasRun:      core.NewSignal(cx, false),
		saveFailed:  core.NewSignal(cx, false),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
		newSeed:     func() uint64 { return uint64(cx.WallTime().UnixNano()) },
	}
	Project.BindInput(s.actions)
	s.actions.SetStepRate(stepRate)
	Project.ConfigureMixer(s.mixer)
	s.settingsStore = save.NewStorageSettingsStore(cx.Storage(), storagePrefix)
	s.assist = a11y.NewAssistFromSettings(cx, s.settingsStore)
	s.defaults = s.defaultSettings()

	current := cloneSettings(s.defaults)
	if s.settingsStore.Exists() {
		loaded, err := s.settingsStore.Load()
		if err != nil {
			s.saveFailed.Set(true)
		} else {
			current = loaded
			// An action the saved file does not name, such as one added after it was written, keeps its default bindings.
			for _, a := range rebindable {
				if _, ok := current.Bindings[a.name]; !ok {
					if current.Bindings == nil {
						current.Bindings = map[string][]string{}
					}
					current.Bindings[a.name] = slices.Clone(s.defaults.Bindings[a.name])
				}
			}
		}
	}
	// Every change is a new value, so the views reading the settings follow each one.
	s.settings = core.NewSignalFunc(cx, current, func(a, b save.Settings) bool { return false })
	_ = save.Apply(current, s.targets())

	s.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   s.settingsStore,
		Initial: &current,
		OnMoreOptions: func() {
			if err := s.firstLaunch.Complete(); err == nil {
				s.pushSettingsTab(tabAccessibility)
			}
		},
		OnComplete: func(st save.Settings) error {
			next := cloneSettings(s.settings.GetUntracked())
			next.Accessibility = st.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := s.settingsStore.Save(next); err != nil {
				return err
			}
			s.settings.Set(next)
			if err := s.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			s.firstLaunchOpen.Set(false)
			return nil
		},
	})
	s.firstLaunchOpen = core.NewSignal(cx, s.firstLaunch.Required())
	s.watchShellShortcuts(cx)

	var st stats
	switch err := s.store.LoadChecked(statsSlot, &st, st.check); {
	case err == nil:
		s.stats.Set(st)
		s.statsReadable = true
	case errors.Is(err, save.ErrNotFound):
		s.statsReadable = true
	default:
		s.saveFailed.Set(true)
	}
	s.hasRun.Set(s.store.Exists(runSlot))
	return s
}

// check refuses stats no run could have written.
func (s *stats) check() error {
	if s.Best < 0 || s.Runs < 0 || s.PlayMillis < 0 {
		return fmt.Errorf("stats %+v below zero: %w", *s, save.ErrCorrupt)
	}
	return nil
}

// defaultSettings are a new player's settings: game.yaml's bus volumes and bindings, and the save package's defaults for everything else.
func (s *shell) defaultSettings() save.Settings {
	d := save.DefaultSettings()
	d.Audio.Groups = map[string]float64{
		musicGroup: float64(s.mixer.Volume(musicGroup)),
		sfxGroup:   float64(s.mixer.Volume(sfxGroup)),
	}
	d.Bindings = map[string][]string{}
	for _, a := range rebindable {
		var tokens []string
		for _, in := range s.actions.Bindings(a.name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				tokens = append(tokens, tok)
			}
		}
		d.Bindings[a.name] = tokens
	}
	return d
}

// targets are where the settings go: the mixer, the game's input actions, the strings' language and the accessibility assists the game reads.
func (s *shell) targets() save.SettingsTargets {
	return save.SettingsTargets{
		Sound: s.mixer,
		ApplyBindings: func(b map[string][]string) error {
			// Regions are not kept, so an action whose last key or button went to another action is left unbound rather than keeping its old ones.
			gameui.ApplyBindingsToActions(s.actions, b, false)
			return nil
		},
		ApplyLocale: func(locale string) error {
			s.text.SetLocale(locale)
			return nil
		},
		ApplyAccessibility: s.assist.ApplySettings,
	}
}

// change edits a copy of the settings, applies it to the mixer, the actions, the language and the assists at once, and saves it, so a change made over a paused game holds when the game resumes and after a relaunch.
func (s *shell) change(edit func(*save.Settings)) {
	next := cloneSettings(s.settings.GetUntracked())
	edit(&next)
	next.Validate()
	_ = save.Apply(next, s.targets())
	s.settings.Set(next)
	s.saveFailed.Set(s.settingsStore.Save(next) != nil)
}

// cloneSettings copies s with its own maps, which change edits.
func cloneSettings(s save.Settings) save.Settings {
	s.Audio.Groups = maps.Clone(s.Audio.Groups)
	b := make(map[string][]string, len(s.Bindings))
	for k, v := range s.Bindings {
		b[k] = slices.Clone(v)
	}
	s.Bindings = b
	return s
}

// recordRun adds a finished run to the stats and saves them.
func (s *shell) recordRun(r *run) {
	st := s.stats.GetUntracked()
	st.Runs++
	st.Best = max(st.Best, r.Score)
	st.PlayMillis += r.elapsed(stepRate).Milliseconds()
	s.stats.Set(st)
	if !s.statsReadable {
		return
	}
	if err := s.store.Save(statsSlot, st); err != nil {
		s.saveFailed.Set(true)
	}
}

// t is the text of key in the app's language.
func (s *shell) t(key string, args ...l10n.Arg) string { return s.text.T(key, args...) }

// tf is t as a function, for the views' text that follows the language.
func (s *shell) tf(key string) func() string { return func() string { return s.t(key) } }

// page builds the page of route r; depth is its place in the stack.
func (s *shell) page(cx *core.Scope, r route, depth func() int) base.NavPage {
	switch r.page {
	case pagePlay:
		return s.playPage(cx, r.resume, depth)
	case pageSettings:
		return s.settingsPage(cx, r.tab)
	case pageStats:
		return s.statsPage(cx)
	case pageCredits:
		return s.creditsPage(cx)
	default:
		return s.homePage(cx)
	}
}

// navPage is a page of the stack under a header titled by titleKey, with a back button on every page but Home and trailing at the header's end.
func (s *shell) navPage(cx *core.Scope, titleKey, testID string, trailing []core.Node, children ...core.Node) base.NavPage {
	header := ui.NavHeader{TestID: testID + "-header", Trailing: trailing}
	if testID != "home" {
		header.OnBack = func() { s.nav.Pop(1) }
		header.BackLabel = s.t("nav.back")
	}
	return ui.NavPage(cx, base.NavPage{TitleFunc: s.tf(titleKey), TestID: testID, Children: children}, header)
}

// push opens a page over the current one.
func (s *shell) push(p page) { s.nav.Push(route{page: p}) }

// pushSettingsTab opens the Settings page on tab.
func (s *shell) pushSettingsTab(tab settingsTab) {
	s.nav.Push(route{page: pageSettings, tab: tab})
}

// watchShellShortcuts handles keyboard and controller shortcuts while the first-launch prompt is up or Home is on top: Return/Space/Start continues past first launch, O/Back opens More options or Settings from Home.
func (s *shell) watchShellShortcuts(cx *core.Scope) {
	var heldKeys []string
	cx.Effect(func() {
		keys := core.KeysDown(cx)
		cx.Untrack(func() {
			var pressed []string
			for _, k := range keys {
				if !slices.Contains(heldKeys, k) {
					pressed = append(pressed, k)
				}
			}
			heldKeys = slices.Clone(keys)
			for _, k := range pressed {
				if s.firstLaunchOpen.GetUntracked() {
					switch k {
					case "enter", "space":
						_ = s.firstLaunch.Complete()
					case "o":
						if err := s.firstLaunch.Complete(); err == nil {
							s.pushSettingsTab(tabAccessibility)
						}
					}
					continue
				}
				if s.creditsView.GetUntracked() != gameui.CreditsOverlayNone {
					continue
				}
				routes := s.nav.Routes()
				if len(routes) > 0 && routes[len(routes)-1].page == pageHome && k == "o" {
					s.push(pageSettings)
				}
			}
		})
	})

	heldPads := map[padButton]bool{}
	var poll func(time.Time)
	var stop func()
	poll = func(time.Time) {
		pads := gamepad.Pads(cx)
		cur := map[padButton]bool{}
		for _, p := range pads {
			for _, b := range []gamepad.Button{gamepad.ButtonStart, gamepad.ButtonSouth, gamepad.ButtonBack} {
				if p.Pressed(b) {
					pb := padButton{p.ID, b}
					cur[pb] = true
					if !heldPads[pb] {
						if s.firstLaunchOpen.GetUntracked() {
							switch b {
							case gamepad.ButtonStart, gamepad.ButtonSouth:
								_ = s.firstLaunch.Complete()
							case gamepad.ButtonBack:
								if err := s.firstLaunch.Complete(); err == nil {
									s.pushSettingsTab(tabAccessibility)
								}
							}
						} else if s.creditsView.GetUntracked() == gameui.CreditsOverlayNone {
							if routes := s.nav.Routes(); len(routes) > 0 && routes[len(routes)-1].page == pageHome && b == gamepad.ButtonBack {
								s.push(pageSettings)
							}
						}
					}
				}
			}
		}
		heldPads = cur
		stop = cx.RequestAnimationFrame(poll)
	}
	stop = cx.RequestAnimationFrame(poll)
	cx.Cleanup(func() {
		if stop != nil {
			stop()
		}
	})
}

// homePage is the title and the app's menu: Continue while a run is kept, Play, Settings, Stats and Credits.
func (s *shell) homePage(cx *core.Scope) base.NavPage {
	colors := ui.ColorsOf(cx)
	button := func(id, key string, variant ui.ButtonVariant, onPress func()) core.Node {
		return ui.Button{TestID: id, TextFunc: s.tf(key), Variant: variant, Size: ui.SizeLarge, OnPress: onPress}
	}
	return s.navPage(cx, "app.title", "home", nil, core.View{
		Style: core.Style{FlexGrow: 1, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.All(24), Gap: 32},
		Children: []core.Node{
			core.Text{TestID: "home-title", ContentFunc: s.tf("app.title"), Role: core.RoleHeader, Style: core.Style{FontSize: 34, FontWeight: ui.Semibold}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
			core.View{
				Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(320), Gap: 12},
				Children: []core.Node{
					core.Show{When: s.hasRun.Get, Then: func(*core.Scope) core.Node {
						return button("continue", "home.continue", ui.ButtonPrimary, func() { s.nav.Push(route{page: pagePlay, resume: true}) })
					}},
					core.Show{
						When: s.hasRun.Get,
						Then: func(*core.Scope) core.Node {
							return button("play", "home.play", ui.ButtonSecondary, func() { s.nav.Push(route{page: pagePlay}) })
						},
						Else: func(*core.Scope) core.Node {
							return button("play", "home.play", ui.ButtonPrimary, func() { s.nav.Push(route{page: pagePlay}) })
						},
					},
					button("open-settings", "home.settings", ui.ButtonSecondary, func() { s.push(pageSettings) }),
					button("open-stats", "home.stats", ui.ButtonSecondary, func() { s.push(pageStats) }),
					button("open-credits", "home.credits", ui.ButtonSecondary, func() { s.push(pageCredits) }),
					button("open-about", "home.about", ui.ButtonSecondary, func() { s.creditsView.Set(gameui.CreditsOverlayAbout) }),
				},
			},
			core.Show{When: s.saveFailed.Get, Then: func(*core.Scope) core.Node {
				return core.Text{TestID: "save-failed", ContentFunc: s.tf("save.failed"), Style: core.Style{FontSize: 13, TextAlign: core.TextAlignCenter}, StyleFunc: func() core.Style { return core.Style{Color: colors.Danger()} }}
			}},
		},
	})
}

// statsPage is the best score, the runs played and the total play time.
func (s *shell) statsPage(cx *core.Scope) base.NavPage {
	row := func(id, key string, value func(stats) string) core.Node {
		return ui.FormRow{TestID: id, TitleFunc: s.tf(key), Value: func() string { return value(s.stats.Get()) }}
	}
	return s.navPage(cx, "stats.title", "stats", nil, ui.ScrollView{
		Style:        core.Style{FlexGrow: 1},
		ContentStyle: core.Style{Padding: core.All(16)},
		Children: []core.Node{ui.FormSection{Children: []core.Node{
			row("stats-best", "stats.best", func(st stats) string { return fmt.Sprint(st.Best) }),
			row("stats-runs", "stats.runs", func(st stats) string { return fmt.Sprint(st.Runs) }),
			row("stats-time", "stats.time", func(st stats) string { return formatPlayTime(st.playTime()) }),
		}}},
	})
}

// creditsPage scrolls through data/credits.yaml's groups and NSGo's bundled third-party notices.
func (s *shell) creditsPage(cx *core.Scope) base.NavPage {
	var sections []core.Node
	for _, g := range gameCredits.Groups {
		var rows []core.Node
		for _, e := range g.Entries {
			rows = append(rows, ui.FormRow{Title: e.Name, DetailFunc: func() string { return e.Role.in(s.text.Locale()) }})
		}
		sections = append(sections, ui.FormSection{TitleFunc: func() string { return g.Title.in(s.text.Locale()) }, Children: rows})
	}
	notices := strings.TrimSpace(core.ThirdPartyNotices())
	if notices == "" {
		notices = gameui.DefaultCreditsText().NoNotices
	}
	sections = append(sections, ui.FormSection{
		Title: gameui.DefaultCreditsText().Notices,
		Children: []core.Node{
			core.Text{TestID: "credits-notices", Content: notices, Style: core.Style{FontSize: 13, Padding: core.All(12)}},
		},
	})
	return s.navPage(cx, "credits.title", "credits", nil, ui.ScrollView{
		TestID:       "credits-list",
		Style:        core.Style{FlexGrow: 1},
		ContentStyle: core.Style{Padding: core.All(16), Gap: 20},
		Children:     sections,
	})
}
