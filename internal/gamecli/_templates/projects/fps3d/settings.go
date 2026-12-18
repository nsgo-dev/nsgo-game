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
	settingsKey = "fps3d.settings"
	captionTime = 2 * time.Second
)

var rebindable = []gameui.SettingsAction{
	{Name: "forward", Label: "Move Forward", Group: "play"},
	{Name: "back", Label: "Move Back", Group: "play"},
	{Name: "left", Label: "Strafe Left", Group: "play"},
	{Name: "right", Label: "Strafe Right", Group: "play"},
	{Name: actionJump, Label: "Jump", Group: "play"},
	{Name: actionFire, Label: "Fire", Group: "play"},
	{Name: actionReload, Label: "Reload", Group: "play"},
	{Name: actionNext, Label: "Next Weapon", Group: "play"},
	{Name: actionPause, Label: "Pause", Group: "play"},
	{Name: actionSettings, Label: "Settings", Group: "play"},
}

func (s *session) settingsActions() []gameui.SettingsAction {
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range s.actions.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

func (s *session) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	st := save.DefaultSettings()
	st.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		st.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return st
}

func (s *session) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		ApplyDisplay: func(d save.DisplaySettings) error {
			return s.video.Apply(d)
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(s.actions, b, true)
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return s.assist.ApplySettings(a)
		},
	}
}

func (s *session) initSettings(cx *core.Scope) {
	s.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	s.assist = a11y.NewAssistFromSettings(cx, s.settingsStore)
	s.captions = a11y.NewCaptionTrack(cx)
	s.settingsOpen = core.NewSignal(cx, false)
	s.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	s.video = &screen.Video{
		Loop:             s.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
		OnWindowChanged: func(d save.DisplaySettings) {
			st := s.settingsMenu.Settings()
			st.Display.Fullscreen = d.Fullscreen
			s.settingsMenu.SetSettings(st)
			s.bumpSettings()
		},
	}
	s.video.Run(cx)

	actions := s.settingsActions()
	defaults := s.defaultSettings(actions)
	s.settingsMenu = gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		Store:    s.settingsStore,
		Targets:  s.settingsTargets(),
		Video:    s.video,
		Env:      cx.Env(),
		Scope:    cx,
		Initial:  &defaults,
		Defaults: &defaults,
		Actions:  actions,
		Locales:  []gameui.SettingsLocale{{Tag: ""}, {Tag: "en", Label: "English"}},
		AutoSave: true,
		OnBack:   s.closeSettings,
	})
	if s.settingsStore.Exists() {
		_ = save.Apply(s.settingsMenu.Settings(), s.settingsTargets())
	}

	s.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   s.settingsStore,
		Initial: &defaults,
		OnMoreOptions: func() {
			if s.completeFirstLaunch() {
				s.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		},
		OnComplete: func(st save.Settings) error {
			next := s.settingsMenu.Settings()
			next.Accessibility = st.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := s.settingsStore.Save(next); err != nil {
				return err
			}
			s.settingsMenu.SetSettings(next)
			if err := s.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			s.firstLaunchOpen.Set(false)
			return nil
		},
	})
	s.firstLaunchOpen = core.NewSignal(cx, s.firstLaunch.Required())
	s.watchSettingsKeys(cx)
}

func (s *session) watchSettingsKeys(cx *core.Scope) {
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
				if s.settingsOpen.GetUntracked() && s.settingsMenu.OnKeyDown(core.KeyEvent{Key: k}) {
					s.bumpSettings()
				}
			}
		})
	})
}

func (s *session) showFlash() bool {
	return s.assist == nil || !s.assist.ReduceFlashes()
}

func (s *session) completeFirstLaunch() bool {
	if err := s.firstLaunch.Complete(); err != nil {
		st := s.settingsMenu.Settings()
		st.Accessibility.Captions = true
		st.Accessibility.SFXCaptions = true
		s.settingsMenu.SetSettings(st)
		_ = s.assist.ApplySettings(st.Accessibility)
		s.firstLaunchOpen.Set(false)
	}
	s.actions.Reset()
	s.touch.Reset()
	return true
}

func (s *session) openSettings() { s.openSettingsTab(s.settingsMenu.Tab()) }

func (s *session) openSettingsTab(tab gameui.SettingsTab) {
	if s.settingsOpen.GetUntracked() {
		return
	}
	pads := s.actions.Gamepads()
	s.actions.UnlockPointer()
	s.actions.Reset()
	s.touch.Reset()
	s.settingsMenu.SetTab(tab)
	s.settingsMenu.SyncGamepad(pads)
	s.settingsOpen.Set(true)
	s.bumpSettings()
}

func (s *session) closeSettings() {
	if !s.settingsOpen.GetUntracked() {
		return
	}
	s.settingsOpen.Set(false)
	s.actions.Reset()
	s.touch.Reset()
}

func (s *session) bumpSettings() { s.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

func (s *session) settingsView() core.Node {
	return core.Show{
		When: s.settingsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			var ref core.Ref
			focused := false
			handled := func(ok bool) {
				if ok {
					s.bumpSettings()
				}
			}
			return core.View{
				TestID:    "settings-menu",
				Ref:       &ref,
				Focusable: func() bool { return true },
				Style:     core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(0x0f172a, 0.94), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
				OnLayout: func(core.Bounds) {
					if !focused {
						focused = true
						cx.Post(func() { ref.Focus() })
					}
				},
				OnMouseMove: func(ev core.MouseEvent) { handled(s.settingsMenu.OnPointerMove(ev.Position)) },
				OnPressDown: func(ev core.PressEvent) { handled(s.settingsMenu.OnPointerDown(ev.Position)) },
				OnPressUp:   func(ev core.PressEvent) { handled(s.settingsMenu.OnPointerUp(ev.Position)) },
				OnTouch: func(ev core.TouchEvent) {
					handled(s.settingsMenu.OnTouch(ev))
					ev.StopPropagation()
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "settings-canvas",
						Label:  "Settings",
						Style:  core.Style{FlexGrow: 1},
						Draw: func(d *core.Drawing, size core.Size) {
							_ = s.tick.Get()
							_ = s.settingsTick.Get()
							s.settingsMenu.Draw(d, core.Bounds{Size: size})
						},
					},
				},
			}
		},
	}
}

func (s *session) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(24), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, s.captions, a11y.CaptionStyle{Assist: s.assist, MaxWidth: 360})},
	}
}
