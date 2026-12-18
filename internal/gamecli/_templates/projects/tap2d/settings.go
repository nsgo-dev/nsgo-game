package main

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

const settingsKey = "tap2d.settings"

var rebindable = []gameui.SettingsAction{
	{Name: actionTap, Label: "Tap / Dash", Group: "play"},
	{Name: actionPause, Label: "Pause", Group: "play"},
	{Name: actionSettings, Label: "Settings", Group: "play"},
}

func (g *tapGame) settingsActions() []gameui.SettingsAction {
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

func (g *tapGame) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		s.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return s
}

func (g *tapGame) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		ApplyDisplay: func(d save.DisplaySettings) error {
			if err := g.video.Apply(d); err != nil {
				return err
			}
			return g.quality.SetSetting(d.Quality)
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(g.actions, b, true)
			return nil
		},
		ApplyLocale: func(tag string) error {
			if tag == "" {
				tag = g.cx.Env().Locale()
			}
			g.locale.Set(l10n.TemplateLocale(tag, []string{"en", "zh"}))
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return g.assist.ApplySettings(a)
		},
	}
}

func (g *tapGame) initSettings(cx *core.Scope) {
	g.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	g.assist = a11y.NewAssistFromSettings(cx, g.settingsStore)
	g.captions = a11y.NewCaptionTrack(cx)
	g.settingsOpen = core.NewSignal(cx, false)
	g.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	g.video = &screen.Video{
		Loop:             g.loop,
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
		Store:          g.settingsStore,
		Targets:        g.settingsTargets(),
		Video:          g.video,
		Env:            cx.Env(),
		Scope:          cx,
		Initial:        &defaults,
		Defaults:       &defaults,
		HideResolution: true,
		Actions:        actions,
		Locales: []gameui.SettingsLocale{
			{Tag: ""},
			{Tag: "en", Label: "English"},
			{Tag: "zh", Label: "简体中文"},
		},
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
}

func (g *tapGame) watchSettingsKeys(cx *core.Scope) {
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

func (g *tapGame) completeFirstLaunch() bool {
	if err := g.firstLaunch.Complete(); err != nil {
		// If storage is full or unavailable, apply captions in memory and let the player continue.
		s := g.firstLaunch.Settings()
		s.Accessibility.Captions = true
		s.Accessibility.SFXCaptions = true
		g.settingsMenu.SetSettings(s)
		_ = g.assist.ApplySettings(s.Accessibility)
		g.firstLaunchOpen.Set(false)
	}
	g.actions.Reset()
	return true
}

func (g *tapGame) openSettings() { g.openSettingsTab(g.settingsMenu.Tab()) }

func (g *tapGame) openSettingsTab(tab gameui.SettingsTab) {
	if g.settingsOpen.GetUntracked() {
		return
	}
	pads := g.actions.Gamepads()
	g.actions.Reset()
	g.settingsMenu.SetTab(tab)
	g.settingsMenu.SyncGamepad(pads)
	g.settingsOpen.Set(true)
	g.bumpSettings()
}

func (g *tapGame) closeSettings() {
	if !g.settingsOpen.GetUntracked() {
		return
	}
	g.settingsOpen.Set(false)
	g.actions.Reset()
}

func (g *tapGame) bumpSettings() { g.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

func (g *tapGame) settingsView() core.Node {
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

func (g *tapGame) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(28), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, g.captions, a11y.CaptionStyle{Assist: g.assist, MaxWidth: 300})},
	}
}
