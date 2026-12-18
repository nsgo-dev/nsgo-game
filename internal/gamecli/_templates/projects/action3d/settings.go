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
	settingsKey = "action3d.settings"
	captionTime = 2 * time.Second
)

var rebindable = []gameui.SettingsAction{
	{Name: "left", Label: "Move Left", Group: "play"},
	{Name: "right", Label: "Move Right", Group: "play"},
	{Name: "forward", Label: "Move Forward", Group: "play"},
	{Name: "back", Label: "Move Back", Group: "play"},
	{Name: "turnLeft", Label: "Turn Left", Group: "play"},
	{Name: "turnRight", Label: "Turn Right", Group: "play"},
	{Name: actJump, Label: "Jump", Group: "play"},
	{Name: actAttack, Label: "Attack", Group: "play"},
	{Name: actPause, Label: "Pause", Group: "play"},
	{Name: actRestart, Label: "Restart", Group: "play"},
	{Name: actSettings, Label: "Settings", Group: "play"},
}

func (p *play) settingsActions() []gameui.SettingsAction {
	out := slices.Clone(rebindable)
	for i := range out {
		out[i].Defaults = nil
		for _, in := range p.actions.Bindings(out[i].Name) {
			if tok := gameui.FormatBindingToken(in); tok != "" {
				out[i].Defaults = append(out[i].Defaults, tok)
			}
		}
	}
	return out
}

func (p *play) defaultSettings(actions []gameui.SettingsAction) save.Settings {
	s := save.DefaultSettings()
	s.Bindings = make(map[string][]string, len(actions))
	for _, a := range actions {
		s.Bindings[a.Name] = slices.Clone(a.Defaults)
	}
	return s
}

func (p *play) settingsTargets() save.SettingsTargets {
	return save.SettingsTargets{
		ApplyDisplay: func(d save.DisplaySettings) error {
			return p.video.Apply(d)
		},
		ApplyBindings: func(b map[string][]string) error {
			gameui.ApplyBindingsToActions(p.actions, b, true)
			return nil
		},
		ApplyAccessibility: func(a save.AccessibilitySettings) error {
			return p.assist.ApplySettings(a)
		},
	}
}

func (p *play) initSettings(cx *core.Scope) {
	p.settingsStore = save.NewStorageSettingsStore(cx.Storage(), settingsKey)
	p.assist = a11y.NewAssistFromSettings(cx, p.settingsStore)
	p.captions = a11y.NewCaptionTrack(cx)
	p.settingsOpen = core.NewSignal(cx, false)
	p.settingsTick = core.NewSignal(cx, uint64(0))
	w, h := Project.WindowSize()
	p.video = &screen.Video{
		Loop:             p.loop,
		NativeWindowSize: core.Size{Width: w, Height: h},
		OnWindowChanged: func(d save.DisplaySettings) {
			s := p.settingsMenu.Settings()
			s.Display.Fullscreen = d.Fullscreen
			p.settingsMenu.SetSettings(s)
			p.bumpSettings()
		},
	}
	p.video.Run(cx)

	actions := p.settingsActions()
	defaults := p.defaultSettings(actions)
	p.settingsMenu = gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		Store:    p.settingsStore,
		Targets:  p.settingsTargets(),
		Video:    p.video,
		Env:      cx.Env(),
		Scope:    cx,
		Initial:  &defaults,
		Defaults: &defaults,
		Actions:  actions,
		Locales:  []gameui.SettingsLocale{{Tag: ""}, {Tag: "en", Label: "English"}},
		AutoSave: true,
		OnBack:   p.closeSettings,
	})
	if p.settingsStore.Exists() {
		_ = save.Apply(p.settingsMenu.Settings(), p.settingsTargets())
	}

	p.firstLaunch = gameui.NewFirstLaunchSettings(gameui.FirstLaunchSettingsConfig{
		Store:   p.settingsStore,
		Initial: &defaults,
		OnMoreOptions: func() {
			if p.completeFirstLaunch() {
				p.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		},
		OnComplete: func(s save.Settings) error {
			next := p.settingsMenu.Settings()
			next.Accessibility = s.Accessibility
			if !next.Accessibility.Caption.SoundsSet && !next.Accessibility.SFXCaptions {
				next.Accessibility.SFXCaptions = true
			}
			gameui.SetFirstLaunchComplete(&next, true)
			if err := p.settingsStore.Save(next); err != nil {
				return err
			}
			p.settingsMenu.SetSettings(next)
			if err := p.assist.ApplySettings(next.Accessibility); err != nil {
				return err
			}
			p.firstLaunchOpen.Set(false)
			return nil
		},
	})
	p.firstLaunchOpen = core.NewSignal(cx, p.firstLaunch.Required())
	p.watchSettingsKeys(cx)
}

func (p *play) watchSettingsKeys(cx *core.Scope) {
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
				if p.settingsOpen.GetUntracked() && p.settingsMenu.OnKeyDown(core.KeyEvent{Key: k}) {
					p.bumpSettings()
				}
			}
		})
	})
}

func (p *play) completeFirstLaunch() bool {
	if err := p.firstLaunch.Complete(); err != nil {
		s := p.settingsMenu.Settings()
		s.Accessibility.Captions = true
		s.Accessibility.SFXCaptions = true
		p.settingsMenu.SetSettings(s)
		_ = p.assist.ApplySettings(s.Accessibility)
		p.firstLaunchOpen.Set(false)
	}
	p.actions.Reset()
	return true
}

func (p *play) openSettings() { p.openSettingsTab(p.settingsMenu.Tab()) }

func (p *play) openSettingsTab(tab gameui.SettingsTab) {
	if p.settingsOpen.GetUntracked() {
		return
	}
	pads := p.actions.Gamepads()
	p.actions.Reset()
	p.dragging = false
	p.settingsMenu.SetTab(tab)
	p.settingsMenu.SyncGamepad(pads)
	p.settingsOpen.Set(true)
	p.bumpSettings()
}

func (p *play) closeSettings() {
	if !p.settingsOpen.GetUntracked() {
		return
	}
	p.settingsOpen.Set(false)
	p.actions.Reset()
}

func (p *play) bumpSettings() { p.settingsTick.Update(func(n uint64) uint64 { return n + 1 }) }

func (p *play) settingsView() core.Node {
	return core.Show{
		When: p.settingsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			var ref core.Ref
			focused := false
			handled := func(ok bool) {
				if ok {
					p.bumpSettings()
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
				OnMouseMove: func(ev core.MouseEvent) { handled(p.settingsMenu.OnPointerMove(ev.Position)) },
				OnPressDown: func(ev core.PressEvent) { handled(p.settingsMenu.OnPointerDown(ev.Position)) },
				OnPressUp:   func(ev core.PressEvent) { handled(p.settingsMenu.OnPointerUp(ev.Position)) },
				OnTouch: func(ev core.TouchEvent) {
					handled(p.settingsMenu.OnTouch(ev))
					ev.StopPropagation()
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "settings-canvas",
						Label:  "Settings",
						Style:  core.Style{FlexGrow: 1},
						Draw: func(d *core.Drawing, size core.Size) {
							_ = p.frame.Get()
							_ = p.settingsTick.Get()
							p.settingsMenu.Draw(d, core.Bounds{Size: size})
						},
					},
				},
			}
		},
	}
}

func (p *play) captionsView(cx *core.Scope) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(24), AlignItems: core.AlignCenter, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children:      []core.Node{a11y.CaptionsView(cx, p.captions, a11y.CaptionStyle{Assist: p.assist, MaxWidth: 360})},
	}
}
