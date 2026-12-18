package main

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

const captionTime = 2 * time.Second

var rebindable = []gameui.SettingsAction{
	{Name: actionAdvance, Label: "Advance / Confirm", Group: "play"},
	{Name: actionUp, Label: "Up", Group: "menu"},
	{Name: actionDown, Label: "Down", Group: "menu"},
	{Name: actionAuto, Label: "Auto", Group: "play"},
	{Name: actionSkip, Label: "Skip", Group: "play"},
	{Name: actionLog, Label: "Backlog", Group: "play"},
	{Name: actionMenu, Label: "Pause Menu", Group: "play"},
	{Name: actionBack, Label: "Back", Group: "menu"},
	{Name: actionSettings, Label: "Settings", Group: "menu"},
}

func (n *novel) settingsActions() []gameui.SettingsAction {
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range n.actions.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

func (n *novel) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Locale = n.prefs.Locale
	s.Custom = n.prefs.Custom
	s.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		s.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return s
}

func (n *novel) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		ApplyDisplay: func(d save.DisplaySettings) error {
			if err := n.video.Apply(d); err != nil {
				return err
			}
			return n.quality.SetSetting(d.Quality)
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(n.actions, b, true)
			return nil
		},
		ApplyLocale: func(tag string) error {
			if tag == "" {
				tag = n.cx.Env().Locale()
			}
			loc := pickLanguage(tag)
			if loc != n.locale.GetUntracked() {
				n.setLocale(loc)
			}
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return n.assist.ApplySettings(a)
		},
	}
}

func (n *novel) initSettings(cx *core.Scope) {
	n.assist = a11y.NewAssistFromSettings(cx, n.settings)
	n.captions = a11y.NewCaptionTrack(cx)
	n.settingsOpen = core.NewSignal(cx, false)
	n.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	n.video = &screen.Video{
		Loop:             n.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
		OnWindowChanged: func(d save.DisplaySettings) {
			s := n.settingsMenu.Settings()
			s.Display.Fullscreen = d.Fullscreen
			n.settingsMenu.SetSettings(s)
			n.bumpSettings()
		},
	}
	n.video.Run(cx)

	actions := n.settingsActions()
	defaults := n.defaultSettings(actions)
	n.settingsMenu = gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		Store:    n.settings,
		Targets:  n.settingsTargets(),
		Video:    n.video,
		Env:      cx.Env(),
		Scope:    cx,
		Initial:  &defaults,
		Defaults: &defaults,
		Actions:  actions,
		Locales: []gameui.SettingsLocale{
			{Tag: ""},
			{Tag: "en", Label: "English"},
			{Tag: "zh-Hans", Label: "简体中文"},
		},
		AutoSave: true,
		OnBack:   n.closeSettings,
	})
	if n.settings.Exists() {
		_ = save.Apply(n.settingsMenu.Settings(), n.settingsTargets())
	}

	n.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   n.settings,
		Initial: &defaults,
		OnMoreOptions: func() {
			if n.completeFirstLaunch() {
				n.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		},
		OnComplete: func(s save.Settings) error {
			next := n.settingsMenu.Settings()
			next.Accessibility = s.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := n.settings.Save(next); err != nil {
				return err
			}
			n.prefs = next
			n.settingsMenu.SetSettings(next)
			if err := n.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			n.firstLaunchOpen.Set(false)
			return nil
		},
	})
	n.firstLaunchOpen = core.NewSignal(cx, n.firstLaunch.Required())
	n.watchSettingsKeys(cx)
}

func (n *novel) watchSettingsKeys(cx *core.Scope) {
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
				if n.settingsOpen.GetUntracked() && n.settingsMenu.OnKeyDown(core.KeyEvent{Key: k}) {
					n.bumpSettings()
				}
			}
		})
	})
}

func (n *novel) completeFirstLaunch() bool {
	if err := n.firstLaunch.Complete(); err != nil {
		s := n.settingsMenu.Settings()
		s.Accessibility.Captions = true
		s.Accessibility.SFXCaptions = true
		n.settingsMenu.SetSettings(s)
		_ = n.assist.ApplySettings(s.Accessibility)
		n.firstLaunchOpen.Set(false)
	}
	n.actions.Reset()
	return true
}

func (n *novel) openSettings() { n.openSettingsTab(n.settingsMenu.Tab()) }

func (n *novel) openSettingsTab(tab gameui.SettingsTab) {
	if n.settingsOpen.GetUntracked() {
		return
	}
	pads := n.actions.Gamepads()
	n.actions.Reset()
	n.settingsMenu.SetTab(tab)
	n.settingsMenu.SyncGamepad(pads)
	n.settingsOpen.Set(true)
	n.bumpSettings()
}

func (n *novel) closeSettings() {
	if !n.settingsOpen.GetUntracked() {
		return
	}
	n.prefs = n.settingsMenu.Settings()
	n.settingsOpen.Set(false)
	n.actions.Reset()
}

func (n *novel) bumpSettings() {
	n.settingsTick.Update(func(v uint64) uint64 { return v + 1 })
}

func (n *novel) settingsView() core.Node {
	return core.Show{
		When: n.settingsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			var ref core.Ref
			focused := false
			handled := func(ok bool) {
				if ok {
					n.bumpSettings()
				}
			}
			return core.View{
				TestID:    "settings-menu",
				Ref:       &ref,
				Focusable: func() bool { return true },
				Style:     core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(0x0b1026, 0.94), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
				OnLayout: func(core.Bounds) {
					if !focused {
						focused = true
						cx.Post(func() { ref.Focus() })
					}
				},
				OnMouseMove: func(ev core.MouseEvent) { handled(n.settingsMenu.OnPointerMove(ev.Position)) },
				OnPressDown: func(ev core.PressEvent) { handled(n.settingsMenu.OnPointerDown(ev.Position)) },
				OnPressUp:   func(ev core.PressEvent) { handled(n.settingsMenu.OnPointerUp(ev.Position)) },
				OnTouch: func(ev core.TouchEvent) {
					handled(n.settingsMenu.OnTouch(ev))
					ev.StopPropagation()
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "settings-canvas",
						Label:  "Settings",
						Style:  core.Style{FlexGrow: 1},
						Draw: func(d *core.Drawing, size core.Size) {
							_ = n.frame.Get()
							_ = n.settingsTick.Get()
							n.settingsMenu.Draw(d, core.Bounds{Size: size})
						},
					},
				},
			}
		},
	}
}

func (n *novel) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(24), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, n.captions, a11y.CaptionStyle{Assist: n.assist, MaxWidth: 360})},
	}
}
