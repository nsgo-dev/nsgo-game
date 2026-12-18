package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

// settingsKey is where the player's settings live in the app's storage: volumes, display, key bindings, language and accessibility, all in one versioned settings file.
const settingsKey = "fighting2d.settings"

// actionSettings opens the settings from the title and pause screens; game.yaml binds it to O and a controller's Back button.
const actionSettings = "settings"

// captionTime is how long a sound's caption stays on screen.
const captionTime = 2 * time.Second

// captions are what the sounds that carry meaning say to a player who cannot hear them. Hits and blocks land several times a second and would flood the caption area, so they have none.
var captions = map[eventKind]string{
	evRound: "Round bell",
	evFight: "Fight chime",
	evCombo: "Combo chime",
	evKO:    "Knockout crash",
}

// rebindable are the actions the Controls tab lets the player rebind, in the order it lists them. Their defaults are game.yaml's bindings. Each player is a group of its own, as both players' actions share controller buttons, each player holding a controller of their own; pause and settings are both players'. The menu checks conflicts only within a group, while both players share one keyboard, so it does not catch a key bound to both players or to a player and pause or settings: such a key acts for each of them.
var rebindable = []gameui.SettingsAction{
	{Name: "p1_up", Label: "P1 Up", Group: "p1"},
	{Name: "p1_down", Label: "P1 Down", Group: "p1"},
	{Name: "p1_left", Label: "P1 Left", Group: "p1"},
	{Name: "p1_right", Label: "P1 Right", Group: "p1"},
	{Name: "p1_light", Label: "P1 Light", Group: "p1"},
	{Name: "p1_heavy", Label: "P1 Heavy", Group: "p1"},
	{Name: "p1_start", Label: "P1 Start", Group: "p1"},
	{Name: "p2_up", Label: "P2 Up", Group: "p2"},
	{Name: "p2_down", Label: "P2 Down", Group: "p2"},
	{Name: "p2_left", Label: "P2 Left", Group: "p2"},
	{Name: "p2_right", Label: "P2 Right", Group: "p2"},
	{Name: "p2_light", Label: "P2 Light", Group: "p2"},
	{Name: "p2_heavy", Label: "P2 Heavy", Group: "p2"},
	{Name: "p2_start", Label: "P2 Start", Group: "p2"},
	{Name: "pause", Label: "Pause", Group: "game"},
	{Name: actionSettings, Label: "Settings", Group: "game"},
}

// settingsActions returns rebindable with each action's defaults read from game.yaml's bindings, as Project.BindInput set them on both players' actions.
func (g *fightingGame) settingsActions() []gameui.SettingsAction {
	a := g.controls.players.Player(0).Actions()
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range a.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

// defaultSettings are the settings a new player starts with: game.yaml's bus volume, viewport and bindings, and the save package's defaults for everything else.
func (g *fightingGame) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Audio.Groups = map[string]float64{"sfx": float64(g.mixer.Volume("sfx"))}
	s.Display.ScaleMode = g.viewport.Mode.String()
	s.Display.IntegerScale = g.viewport.IntegerScale
	s.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		s.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return s
}

// settingsTargets are where saved or applied settings go: the mixer, the window and frame cap, the canvas quality, the viewport, both players' key bindings and the accessibility assists that captions read.
func (g *fightingGame) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		Sound: g.mixer,
		ApplyDisplay: func(d save.DisplaySettings) error {
			if err := g.video.Apply(d); err != nil {
				return err
			}
			if err := g.quality.SetSetting(d.Quality); err != nil {
				return err
			}
			g.viewport.Mode = parseScaleMode(d.ScaleMode)
			g.viewport.IntegerScale = d.IntegerScale
			return nil
		},
		ApplyBindings: func(b map[string][]string) error {
			for i := range 2 {
				gameui.ApplyBindingsToActions(g.controls.players.Player(i).Actions(), b, true)
			}
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return g.assist.ApplySettings(a)
		},
	}
}

// parseScaleMode is the viewport mode a settings file names, fit for a name it does not know.
func parseScaleMode(name string) screen.Mode {
	for _, m := range []screen.Mode{screen.ModeFit, screen.ModeFill, screen.ModeStretch, screen.ModeExpand} {
		if strings.EqualFold(strings.TrimSpace(name), m.String()) {
			return m
		}
	}
	return screen.ModeFit
}

func (g *fightingGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// initSettings loads the player's settings, applies them before anything plays, and builds the settings menu, the first-launch accessibility prompt and the captions they drive. Call it once the mixer, the controls and the loop exist, and before the loop runs.
func (g *fightingGame) initSettings(cx *core.Scope) {
	g.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	g.assist = a11y.NewAssistFromSettings(cx, g.settingsStore)
	g.captions = a11y.NewCaptionTrack(cx)
	g.settingsOpen = core.NewSignal(cx, false)
	g.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	g.video = &screen.Video{
		Loop:             g.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
		// Full screen left with Escape or the system's controls shows in the menu's Window Mode.
		OnWindowChanged: func(d save.DisplaySettings) {
			s := g.settingsMenu.Settings()
			s.Display.Fullscreen = d.Fullscreen
			g.settingsMenu.SetSettings(s)
			g.bumpSettings()
		},
	}
	g.video.Run(cx)

	actions := g.settingsActions()
	defaults := g.defaultSettings(actions)
	g.settingsMenu = gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		Store:      g.settingsStore,
		Targets:    g.settingsTargets(),
		Video:      g.video,
		Env:        cx.Env(),
		Scope:      cx,
		Initial:    &defaults,
		Defaults:   &defaults,
		AudioBuses: []gameui.SettingsAudioBus{{Name: "sfx", Label: "Sound Effects"}},
		Actions:    actions,
		// The game's text is English only; add a locale here with its translations.
		Locales: []gameui.SettingsLocale{{Tag: ""}, {Tag: "en", Label: "English"}},
		// Each change is applied and saved at once, so leaving the menu never loses one.
		AutoSave: true,
		OnBack:   g.closeSettings,
		About: &gameui.AboutPanelConfig{
			Credits: g.appCredits(),
			OnCredits: func() {
				g.closeSettings()
				g.creditsView.Set(gameui.CreditsOverlayCredits)
			},
		},
	})
	// A saved file is applied at once, before the first sound, so its volumes, bindings and assists hold from the title screen on.
	if g.settingsStore.Exists() {
		_ = save.Apply(g.settingsMenu.Settings(), g.settingsTargets())
	}

	g.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   g.settingsStore,
		Initial: &defaults,
		OnMoreOptions: func() {
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		},
		OnComplete: func(s save.Settings) error {
			// Every caption this game shows is a sound's, so continuing turns sound captions on with captions, unless the player already chose.
			if !s.Accessibility.Caption.SoundsSet && !s.Accessibility.SFXCaptions {
				s.Accessibility.SFXCaptions = true
				if err := g.settingsStore.Save(s); err != nil {
					return err
				}
			}
			g.settingsMenu.SetSettings(s)
			if err := g.assist.ApplySettings(s.Accessibility); err != nil {
				return err
			}
			g.firstLaunchOpen.Set(false)
			return nil
		},
	})
	g.firstLaunchOpen = core.NewSignal(cx, g.firstLaunch.Required())
	g.watchSettingsKeys(cx)
}

// watchSettingsKeys hands the settings menu each key pressed while it is open, wherever the keyboard focus is, as the players' controls hear keys. It watches after the controls do, so the input reset that closing the menu runs also covers the key that closed it.
func (g *fightingGame) watchSettingsKeys(cx *core.Scope) {
	var held []string
	cx.Effect(func() {
		keys := core.KeysDown(cx)
		cx.Untrack(func() {
			pressed := make([]string, 0, len(keys))
			for _, k := range keys {
				if !slices.Contains(held, k) {
					pressed = append(pressed, k)
				}
			}
			held = slices.Clone(keys)
			for _, k := range pressed {
				if g.settingsOpen.GetUntracked() && g.settingsMenu.OnKeyDown(core.KeyEvent{Key: k}) {
					g.bumpSettings()
				}
			}
		})
	})
}

// firstLaunchStep closes the first-launch prompt over the title screen in one action: either player's Start or Light continues, and settings opens More options. It reports whether the prompt is still up, in which case the title screen hears nothing this step.
func (g *fightingGame) firstLaunchStep() bool {
	if !g.firstLaunchOpen.GetUntracked() {
		return false
	}
	c := g.controls
	switch {
	case c.justPressed(actionSettings):
		if g.completeFirstLaunch() {
			g.openSettingsTab(gameui.SettingsTabAccessibility)
		}
	case c.playerJustPressed(0, "start"), c.playerJustPressed(1, "start"), c.playerJustPressed(0, "light"), c.playerJustPressed(1, "light"):
		g.completeFirstLaunch()
	}
	return true
}

// completeFirstLaunch closes the first-launch prompt, turning captions on and keeping that it was shown, and reports whether it closed. Nothing on the title screen acts on the press that closed it.
func (g *fightingGame) completeFirstLaunch() bool {
	if err := g.firstLaunch.Complete(); err != nil {
		return false
	}
	g.controls.reset()
	return true
}

// openSettings opens the settings menu over the title or pause screen.
func (g *fightingGame) openSettings() { g.openSettingsTab(g.settingsMenu.Tab()) }

// openSettingsTab opens the settings menu on tab, such as Accessibility from the first-launch prompt's More options.
func (g *fightingGame) openSettingsTab(tab gameui.SettingsTab) {
	if g.settingsOpen.GetUntracked() {
		return
	}
	// Resetting the controls forgets the controllers' last state, so the menu takes it first: the controller button that opened the menu does not also act in it.
	pads := g.controls.players.Gamepads()
	g.controls.reset()
	g.settingsMenu.SetTab(tab)
	g.settingsMenu.SyncGamepad(pads)
	g.settingsOpen.Set(true)
	g.bumpSettings()
}

// closeSettings closes the settings menu, back to the screen it opened over, which hears nothing of the key or button that closed it.
func (g *fightingGame) closeSettings() {
	if !g.settingsOpen.GetUntracked() {
		return
	}
	g.settingsOpen.Set(false)
	g.controls.reset()
}

// bumpSettings redraws the settings menu after it changed.
func (g *fightingGame) bumpSettings() { g.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

// showCaption shows the caption of an event's sound, when it has one; the player's caption settings decide whether it is seen.
func (g *fightingGame) showCaption(kind eventKind) {
	if text := captions[kind]; text != "" {
		g.captions.ShowSFX(text, captionTime)
	}
}

// settingsView is the settings menu, drawn on a canvas over the whole game while it is open: it hears the mouse and touch, watchSettingsKeys hands it the keyboard and update steps it with the controllers. It takes the focus as it opens, so Return and Space never press a button of the screen under it.
func (g *fightingGame) settingsView() core.Node {
	return core.Show{
		When: g.settingsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			var ref core.Ref
			focused := false
			handled := func(ok bool) {
				if ok {
					g.bumpSettings()
				}
			}
			return core.View{
				TestID:    "settings-menu",
				Ref:       &ref,
				Focusable: func() bool { return true },
				Style:     core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(firstFrameBackground, 0.92), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
				OnLayout: func(core.Bounds) {
					if !focused {
						focused = true
						cx.Post(func() { ref.Focus() })
					}
				},
				OnMouseMove: func(ev core.MouseEvent) { handled(g.settingsMenu.OnPointerMove(ev.Position)) },
				OnPressDown: func(ev core.PressEvent) { handled(g.settingsMenu.OnPointerDown(ev.Position)) },
				OnPressUp:   func(ev core.PressEvent) { handled(g.settingsMenu.OnPointerUp(ev.Position)) },
				OnTouch: func(ev core.TouchEvent) {
					handled(g.settingsMenu.OnTouch(ev))
					ev.StopPropagation()
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "settings-canvas",
						Label:  "Settings",
						Style:  core.Style{FlexGrow: 1},
						Draw: func(d *core.Drawing, size core.Size) {
							_ = g.frame.Get()
							_ = g.settingsTick.Get()
							g.settingsMenu.Draw(d, core.Bounds{Size: size})
						},
					},
				},
			}
		},
	}
}

// captionsView shows the captions of the game's sounds above the bottom of the screen, between the touch controls, styled by the player's caption settings.
func (g *fightingGame) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(24), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, g.captions, a11y.CaptionStyle{Assist: g.assist, MaxWidth: 320})},
	}
}
