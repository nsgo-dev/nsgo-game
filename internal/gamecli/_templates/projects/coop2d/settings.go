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

const (
	settingsKey = "coop2d.settings"
	captionTime = 2 * time.Second
)

var rebindable = []gameui.SettingsAction{
	{Name: actionLeft, Label: "Move Left", Group: "play"},
	{Name: actionRight, Label: "Move Right", Group: "play"},
	{Name: actionUp, Label: "Move Up", Group: "play"},
	{Name: actionDown, Label: "Move Down", Group: "play"},
	{Name: actionPause, Label: "Menu / Pause", Group: "play"},
	{Name: actionSettings, Label: "Settings", Group: "play"},
}

func (c *roomClient) settingsActions() []gameui.SettingsAction {
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range c.actions.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

func (c *roomClient) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		s.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return s
}

func (c *roomClient) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		ApplyDisplay: func(d save.DisplaySettings) error {
			return c.video.Apply(d)
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(c.actions, b, true)
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return c.assist.ApplySettings(a)
		},
	}
}

func (c *roomClient) initSettings(cx *core.Scope) {
	c.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	c.assist = a11y.NewAssistFromSettings(cx, c.settingsStore)
	c.captions = a11y.NewCaptionTrack(cx)
	c.paused = core.NewSignal(cx, false)
	c.settingsOpen = core.NewSignal(cx, false)
	c.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	c.video = &screen.Video{
		Loop:             c.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
		OnWindowChanged: func(d save.DisplaySettings) {
			s := c.settingsMenu.Settings()
			s.Display.Fullscreen = d.Fullscreen
			c.settingsMenu.SetSettings(s)
			c.bumpSettings()
		},
	}
	c.video.Run(cx)

	actions := c.settingsActions()
	defaults := c.defaultSettings(actions)
	c.settingsMenu = gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		Store:    c.settingsStore,
		Targets:  c.settingsTargets(),
		Video:    c.video,
		Env:      cx.Env(),
		Scope:    cx,
		Initial:  &defaults,
		Defaults: &defaults,
		Actions:  actions,
		Locales:  []gameui.SettingsLocale{{Tag: ""}, {Tag: "en", Label: "English"}},
		AutoSave: true,
		OnBack:   c.closeSettings,
	})
	if c.settingsStore.Exists() {
		_ = save.Apply(c.settingsMenu.Settings(), c.settingsTargets())
	}

	c.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   c.settingsStore,
		Initial: &defaults,
		OnMoreOptions: func() {
			if c.completeFirstLaunch() {
				c.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		},
		OnComplete: func(s save.Settings) error {
			next := c.settingsMenu.Settings()
			next.Accessibility = s.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := c.settingsStore.Save(next); err != nil {
				return err
			}
			c.settingsMenu.SetSettings(next)
			if err := c.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			c.firstLaunchOpen.Set(false)
			return nil
		},
	})
	c.firstLaunchOpen = core.NewSignal(cx, c.firstLaunch.Required())
	c.watchSettingsKeys(cx)
}

func (c *roomClient) watchSettingsKeys(cx *core.Scope) {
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
				if c.settingsOpen.GetUntracked() && c.settingsMenu.OnKeyDown(core.KeyEvent{Key: k}) {
					c.bumpSettings()
				}
			}
		})
	})
}

func (c *roomClient) completeFirstLaunch() bool {
	if err := c.firstLaunch.Complete(); err != nil {
		s := c.settingsMenu.Settings()
		s.Accessibility.Captions = true
		s.Accessibility.SFXCaptions = true
		c.settingsMenu.SetSettings(s)
		_ = c.assist.ApplySettings(s.Accessibility)
		c.firstLaunchOpen.Set(false)
	}
	c.actions.Reset()
	return true
}

func (c *roomClient) openSettings() { c.openSettingsTab(c.settingsMenu.Tab()) }

func (c *roomClient) openSettingsTab(tab gameui.SettingsTab) {
	if c.settingsOpen.GetUntracked() {
		return
	}
	pads := c.actions.Gamepads()
	c.actions.Reset()
	c.settingsMenu.SetTab(tab)
	c.settingsMenu.SyncGamepad(pads)
	c.settingsOpen.Set(true)
	c.bumpSettings()
}

func (c *roomClient) closeSettings() {
	if !c.settingsOpen.GetUntracked() {
		return
	}
	c.settingsOpen.Set(false)
	c.actions.Reset()
}

func (c *roomClient) bumpSettings() { c.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

func (c *roomClient) settingsView() core.Node {
	return core.Show{
		When: c.settingsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			var ref core.Ref
			focused := false
			handled := func(ok bool) {
				if ok {
					c.bumpSettings()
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
				OnMouseMove: func(ev core.MouseEvent) { handled(c.settingsMenu.OnPointerMove(ev.Position)) },
				OnPressDown: func(ev core.PressEvent) { handled(c.settingsMenu.OnPointerDown(ev.Position)) },
				OnPressUp:   func(ev core.PressEvent) { handled(c.settingsMenu.OnPointerUp(ev.Position)) },
				OnTouch: func(ev core.TouchEvent) {
					handled(c.settingsMenu.OnTouch(ev))
					ev.StopPropagation()
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "settings-canvas",
						Label:  "Settings",
						Style:  core.Style{FlexGrow: 1},
						Draw: func(d *core.Drawing, size core.Size) {
							_ = c.frame.Get()
							_ = c.settingsTick.Get()
							c.settingsMenu.Draw(d, core.Bounds{Size: size})
						},
					},
				},
			}
		},
	}
}

func (c *roomClient) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(24), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, c.captions, a11y.CaptionStyle{Assist: c.assist, MaxWidth: 360})},
	}
}
