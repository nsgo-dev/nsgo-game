package main

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

// settingsKey is where the player's settings live in the app's storage: volumes, display, key bindings, language and accessibility, all in one versioned settings file.
const settingsKey = "survivors2d.settings"

// rebindable are the actions the Controls tab lets the player rebind, in the order it lists them. Their defaults are game.yaml's bindings.
var rebindable = []gameui.SettingsAction{
	{Name: actionLeft, Label: "Move Left", Group: "play"},
	{Name: actionRight, Label: "Move Right", Group: "play"},
	{Name: actionUp, Label: "Move Up", Group: "play"},
	{Name: actionDown, Label: "Move Down", Group: "play"},
	{Name: actionPause, Label: "Pause", Group: "play"},
	{Name: actionSettings, Label: "Settings", Group: "play"},
	{Name: actionConfirm, Label: "Confirm", Group: "menu"},
	{Name: "choice1", Label: "Upgrade 1", Group: "menu"},
	{Name: "choice2", Label: "Upgrade 2", Group: "menu"},
	{Name: "choice3", Label: "Upgrade 3", Group: "menu"},
}

// settingsActions returns rebindable with each action's defaults read from game.yaml's bindings, as Project.BindInput set them on the game's actions.
func (g *survivors) settingsActions() []gameui.SettingsAction {
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range g.actions.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

// defaultSettings are the settings a new player starts with: game.yaml's bus volumes, viewport and bindings, and the save package's defaults for everything else.
func (g *survivors) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Audio.Groups = map[string]float64{
		musicGroup: float64(g.sounds.mixer.Volume(musicGroup)),
		sfxGroup:   float64(g.sounds.mixer.Volume(sfxGroup)),
	}
	s.Display.ScaleMode = viewport.Mode.String()
	s.Display.IntegerScale = viewport.IntegerScale
	s.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		s.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return s
}

// settingsTargets are where saved or applied settings go: the mixer, the window and frame cap, the canvas quality, the viewport, the key bindings and the accessibility assists that captions and enemy hit flashes read.
func (g *survivors) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		Sound: g.sounds.mixer,
		ApplyDisplay: func(d save.DisplaySettings) error {
			if err := g.video.Apply(d); err != nil {
				return err
			}
			if err := g.quality.SetSetting(d.Quality); err != nil {
				return err
			}
			viewport.Mode = parseScaleMode(d.ScaleMode)
			viewport.IntegerScale = d.IntegerScale
			return nil
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(g.actions, b, true)
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return g.assist.ApplySettings(a)
		},
	}
}

// parseScaleMode is the viewport mode a settings file names, expand for a name it does not know.
func parseScaleMode(name string) screen.Mode {
	for _, m := range []screen.Mode{screen.ModeFit, screen.ModeFill, screen.ModeStretch, screen.ModeExpand} {
		if strings.EqualFold(strings.TrimSpace(name), m.String()) {
			return m
		}
	}
	return screen.ModeExpand
}

// initSettings loads the player's settings, applies them before anything plays, and builds the settings menu, the first-launch accessibility prompt and the captions they drive. Call it once the sounds and controls exist.
func (g *survivors) initSettings(cx *core.Scope) {
	g.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	g.assist = a11y.NewAssistFromSettings(cx, g.settingsStore)
	g.captions = a11y.NewCaptionTrack(cx)
	g.sounds.captions = g.captions
	g.settingsOpen = core.NewSignal(cx, false)
	g.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	g.video = &screen.Video{
		Loop:             &g.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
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
		Store:    g.settingsStore,
		Targets:  g.settingsTargets(),
		Video:    g.video,
		Env:      cx.Env(),
		Scope:    cx,
		Initial:  &defaults,
		Defaults: &defaults,
		AudioBuses: []gameui.SettingsAudioBus{
			{Name: musicGroup, Label: "Music"},
			{Name: sfxGroup, Label: "Sound Effects"},
		},
		Actions:  actions,
		Locales:  []gameui.SettingsLocale{{Tag: ""}, {Tag: "en", Label: "English"}},
		AutoSave: true,
		OnBack:   g.closeSettings,
	})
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
			next := g.settingsMenu.Settings()
			next.Accessibility = s.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := g.settingsStore.Save(next); err != nil {
				return err
			}
			g.settingsMenu.SetSettings(next)
			if err := g.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			g.firstLaunchOpen.Set(false)
			return nil
		},
	})
	g.firstLaunchOpen = core.NewSignal(cx, g.firstLaunch.Required())
	g.watchSettingsKeys(cx)
}

// watchSettingsKeys hands the settings menu each key pressed while it is open, wherever the keyboard focus is.
func (g *survivors) watchSettingsKeys(cx *core.Scope) {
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

// completeFirstLaunch closes the first-launch prompt, turning captions on and keeping that it was shown, and reports whether it closed.
func (g *survivors) completeFirstLaunch() bool {
	if err := g.firstLaunch.Complete(); err != nil {
		return false
	}
	g.clearInput()
	return true
}

// openSettings opens the settings menu over the title or pause screen.
func (g *survivors) openSettings() { g.openSettingsTab(g.settingsMenu.Tab()) }

// openSettingsTab opens the settings menu on tab, such as Accessibility from the first-launch prompt's More options.
func (g *survivors) openSettingsTab(tab gameui.SettingsTab) {
	if g.settingsOpen.GetUntracked() {
		return
	}
	g.clearInput()
	g.settingsMenu.SetTab(tab)
	g.settingsMenu.SyncGamepad(g.actions.Gamepads())
	g.settingsOpen.Set(true)
	g.bumpSettings()
}

// closeSettings closes the settings menu, back to the screen it opened over.
func (g *survivors) closeSettings() {
	if !g.settingsOpen.GetUntracked() {
		return
	}
	g.settingsOpen.Set(false)
	g.clearInput()
}

// bumpSettings redraws the settings menu after it changed.
func (g *survivors) bumpSettings() { g.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

// settingsView is the settings menu, drawn on a canvas over the whole game while it is open.
func (g *survivors) settingsView() core.Node {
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

// captionsView shows the captions of the game's sounds near the bottom of the screen, styled by the player's caption settings.
func (g *survivors) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(36), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, g.captions, a11y.CaptionStyle{Assist: g.assist, MaxWidth: 320})},
	}
}
