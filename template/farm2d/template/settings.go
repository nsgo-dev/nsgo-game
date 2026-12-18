package main

import (
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	settingsKey = "farm2d.settings"
	captionTime = 2 * time.Second
)

var rebindable = []gameui.SettingsAction{
	{Name: actionUp, Label: "Move Up", Group: "play"},
	{Name: actionDown, Label: "Move Down", Group: "play"},
	{Name: actionLeft, Label: "Move Left", Group: "play"},
	{Name: actionRight, Label: "Move Right", Group: "play"},
	{Name: actionUse, Label: "Use / Interact", Group: "play"},
	{Name: actionCancel, Label: "Cancel / Back", Group: "play"},
	{Name: actionNext, Label: "Next Item", Group: "play"},
	{Name: actionPrev, Label: "Previous Item", Group: "play"},
	{Name: actionPause, Label: "Pause", Group: "play"},
	{Name: actionSettings, Label: "Settings", Group: "play"},
}

func (a *app) settingsActions() []gameui.SettingsAction {
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range a.actions.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

func (a *app) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Display.ScaleMode = a.viewport.Mode.String()
	s.Display.IntegerScale = a.viewport.IntegerScale
	s.Bindings = make(map[string][]string, len(actions))
	for _, act := range actions {
		s.Bindings[act.Name] = slices.Clone(act.Defaults)
	}
	return s
}

func (a *app) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		ApplyDisplay: func(d save.DisplaySettings) error {
			if err := a.video.Apply(d); err != nil {
				return err
			}
			if err := a.quality.SetSetting(d.Quality); err != nil {
				return err
			}
			a.viewport.Mode = parseScaleMode(d.ScaleMode)
			a.viewport.IntegerScale = d.IntegerScale
			return nil
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(a.actions, b, true)
			return nil
		},
		ApplyAccessibility: func(acc save.AccessibilitySettings) error {
			return a.assist.ApplySettings(acc)
		},
	}
}

func parseScaleMode(name string) screen.Mode {
	for _, m := range []screen.Mode{screen.ModeFit, screen.ModeFill, screen.ModeStretch, screen.ModeExpand} {
		if strings.EqualFold(strings.TrimSpace(name), m.String()) {
			return m
		}
	}
	return screen.ModeFit
}

func (a *app) initSettings(cx *core.Scope) {
	a.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	a.assist = a11y.NewAssistFromSettings(cx, a.settingsStore)
	a.captions = a11y.NewCaptionTrack(cx)
	a.settingsOpen = core.NewSignal(cx, false)
	a.settingsTick = core.NewSignal(cx, uint64(0))
	a.g.onCaption = func(text string) {
		a.captions.ShowSFX(text, captionTime)
	}

	w, h := Project.WindowSize()
	a.video = &screen.Video{
		Loop:             a.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
		OnWindowChanged: func(d save.DisplaySettings) {
			s := a.settingsMenu.Settings()
			s.Display.Fullscreen = d.Fullscreen
			a.settingsMenu.SetSettings(s)
			a.bumpSettings()
		},
	}
	a.video.Run(cx)

	actions := a.settingsActions()
	defaults := a.defaultSettings(actions)
	a.settingsMenu = gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		Store:    a.settingsStore,
		Targets:  a.settingsTargets(),
		Video:    a.video,
		Env:      cx.Env(),
		Scope:    cx,
		Initial:  &defaults,
		Defaults: &defaults,
		Actions:  actions,
		Locales:  []gameui.SettingsLocale{{Tag: ""}, {Tag: "en", Label: "English"}},
		AutoSave: true,
		OnBack:   a.closeSettings,
	})
	if a.settingsStore.Exists() {
		_ = save.Apply(a.settingsMenu.Settings(), a.settingsTargets())
	}

	a.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   a.settingsStore,
		Initial: &defaults,
		OnMoreOptions: func() {
			if a.completeFirstLaunch() {
				a.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		},
		OnComplete: func(s save.Settings) error {
			next := a.settingsMenu.Settings()
			next.Accessibility = s.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := a.settingsStore.Save(next); err != nil {
				return err
			}
			a.settingsMenu.SetSettings(next)
			if err := a.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			a.firstLaunchOpen.Set(false)
			return nil
		},
	})
	a.firstLaunchOpen = core.NewSignal(cx, a.firstLaunch.Required())
	a.watchSettingsKeys(cx)
}

func (a *app) watchSettingsKeys(cx *core.Scope) {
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
				if a.settingsOpen.GetUntracked() && a.settingsMenu.OnKeyDown(core.KeyEvent{Key: k}) {
					a.bumpSettings()
				}
			}
		})
	})
}

func (a *app) completeFirstLaunch() bool {
	if err := a.firstLaunch.Complete(); err != nil {
		s := a.settingsMenu.Settings()
		s.Accessibility.Captions = true
		s.Accessibility.SFXCaptions = true
		a.settingsMenu.SetSettings(s)
		_ = a.assist.ApplySettings(s.Accessibility)
		a.firstLaunchOpen.Set(false)
	}
	a.actions.Reset()
	a.prev, a.tap = dirNone, nil
	return true
}

func (a *app) openSettings() { a.openSettingsTab(a.settingsMenu.Tab()) }

func (a *app) openSettingsTab(tab gameui.SettingsTab) {
	if a.settingsOpen.GetUntracked() {
		return
	}
	pads := a.actions.Gamepads()
	a.actions.Reset()
	a.prev, a.tap = dirNone, nil
	a.settingsMenu.SetTab(tab)
	a.settingsMenu.SyncGamepad(pads)
	a.settingsOpen.Set(true)
	a.bumpSettings()
}

func (a *app) closeSettings() {
	if !a.settingsOpen.GetUntracked() {
		return
	}
	a.settingsOpen.Set(false)
	a.actions.Reset()
	a.prev, a.tap = dirNone, nil
}

func (a *app) bumpSettings() { a.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

func (a *app) settingsView() core.Node {
	return core.Show{
		When: a.settingsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			var ref core.Ref
			focused := false
			handled := func(ok bool) {
				if ok {
					a.bumpSettings()
				}
			}
			return core.View{
				TestID:    "settings-menu",
				Ref:       &ref,
				Focusable: func() bool { return true },
				Style:     core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(firstFrameBackground, 0.94), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
				OnLayout: func(core.Bounds) {
					if !focused {
						focused = true
						cx.Post(func() { ref.Focus() })
					}
				},
				OnMouseMove: func(ev core.MouseEvent) { handled(a.settingsMenu.OnPointerMove(ev.Position)) },
				OnPressDown: func(ev core.PressEvent) { handled(a.settingsMenu.OnPointerDown(ev.Position)) },
				OnPressUp:   func(ev core.PressEvent) { handled(a.settingsMenu.OnPointerUp(ev.Position)) },
				OnTouch: func(ev core.TouchEvent) {
					handled(a.settingsMenu.OnTouch(ev))
					ev.StopPropagation()
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "settings-canvas",
						Label:  "Settings",
						Style:  core.Style{FlexGrow: 1},
						Draw: func(d *core.Drawing, size core.Size) {
							_ = a.frame.Get()
							_ = a.settingsTick.Get()
							a.settingsMenu.Draw(d, core.Bounds{Size: size})
						},
					},
				},
			}
		},
	}
}

func (a *app) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(24), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, a.captions, a11y.CaptionStyle{Assist: a.assist, MaxWidth: 360})},
	}
}
