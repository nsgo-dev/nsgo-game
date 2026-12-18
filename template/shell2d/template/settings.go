package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/ui"
)

// settingsTab is a tab of the Settings page.
type settingsTab uint8

const (
	tabAudio settingsTab = iota
	tabLanguage
	tabControls
	tabAccessibility
)

// device is what a binding is for: the keyboard or a controller.
type device uint8

const (
	deviceNone device = iota
	deviceKeyboard
	deviceController
)

// matches reports whether a binding token is the device's: key: and keycode: are the keyboard's, gamepad: a controller's.
func (d device) matches(token string) bool {
	switch d {
	case deviceKeyboard:
		return strings.HasPrefix(token, "key:") || strings.HasPrefix(token, "keycode:")
	case deviceController:
		return strings.HasPrefix(token, "gamepad:")
	}
	return false
}

// listenTarget is the binding the Controls tab waits for a key or button for, if any.
type listenTarget struct {
	action string
	device device
}

// padButton is one button of one controller.
type padButton struct {
	pad    int
	button gamepad.Button
}

// settingsPage is the Settings page: tabs for audio, language, controls and accessibility. Every change goes through shell.change, which applies it to the game's mixer, actions, language and assists and saves it at once.
func (s *shell) settingsPage(cx *core.Scope, initial settingsTab) base.NavPage {
	tab := core.NewSignal(cx, initial)
	r := newRebinder(cx, s)
	tabOption := func(v settingsTab, key, id string) ui.Option[settingsTab] {
		return ui.Option[settingsTab]{Value: v, LabelFunc: s.tf(key), TestID: id}
	}
	section := func(v settingsTab, rows ...core.Node) core.Node {
		return core.Show{When: func() bool { return tab.Get() == v }, Then: func(*core.Scope) core.Node {
			return ui.FormSection{Children: rows}
		}}
	}
	p := s.navPage(cx, "settings.title", "settings", nil, core.View{
		Style: core.Style{FlexGrow: 1},
		Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Top: 8, Left: 16, Right: 16}}, Children: []core.Node{ui.Tabs[settingsTab]{
				TestID:    "settings-tabs",
				LabelFunc: s.tf("settings.tabs"),
				Equal:     true,
				Value:     tab.Get,
				OnChange:  tab.Set,
				Options: []ui.Option[settingsTab]{
					tabOption(tabAudio, "tab.audio", "tab-audio"),
					tabOption(tabLanguage, "tab.language", "tab-language"),
					tabOption(tabControls, "tab.controls", "tab-controls"),
					tabOption(tabAccessibility, "tab.accessibility", "tab-accessibility"),
				},
			}}},
			ui.ScrollView{
				Style:        core.Style{FlexGrow: 1},
				ContentStyle: core.Style{Padding: core.All(16)},
				Children: []core.Node{
					section(tabAudio, s.audioRows()...),
					section(tabLanguage, s.languageRows()...),
					section(tabControls, r.rows()...),
					section(tabAccessibility, s.accessibilityRows(cx)...),
				},
			},
		},
	})
	// Escape, or a phone's back, stops waiting for a binding instead of leaving the page.
	p.NoPopOnBackFunc = func() bool { return r.listening.Get().action != "" }
	p.OnBackPress = func() {
		if r.listening.GetUntracked().action != "" {
			r.stop()
		}
	}
	return p
}

// audioRows are the master, music and effects volumes and the mute switch.
func (s *shell) audioRows() []core.Node {
	percent := func(v float64) string { return fmt.Sprintf("%d%%", int(v*100+0.5)) }
	slider := func(id, key string, get func(save.AudioSettings) float64, set func(*save.AudioSettings, float64)) core.Node {
		return ui.FormRow{TitleFunc: s.tf(key), Control: ui.Slider{
			TestID:    id,
			LabelFunc: s.tf(key),
			Min:       0,
			Max:       1,
			Step:      0.05,
			Value:     func() float64 { return get(s.settings.Get().Audio) },
			OnChange:  func(v float64) { s.change(func(st *save.Settings) { set(&st.Audio, v) }) },
			ValueText: percent,
			Style:     core.Style{Width: core.Pt(150)},
		}}
	}
	group := func(name string) (func(save.AudioSettings) float64, func(*save.AudioSettings, float64)) {
		return func(a save.AudioSettings) float64 { return a.Groups[name] },
			func(a *save.AudioSettings, v float64) { a.Groups[name] = v }
	}
	musicGet, musicSet := group(musicGroup)
	sfxGet, sfxSet := group(sfxGroup)
	return []core.Node{
		slider("volume-master", "audio.master", func(a save.AudioSettings) float64 { return a.Master }, func(a *save.AudioSettings, v float64) { a.Master = v }),
		slider("volume-music", "audio.music", musicGet, musicSet),
		slider("volume-effects", "audio.effects", sfxGet, sfxSet),
		ui.FormRow{TitleFunc: s.tf("audio.mute"), Control: ui.Switch{
			TestID:    "mute",
			LabelFunc: s.tf("audio.mute"),
			Checked:   func() bool { return s.settings.Get().Audio.Muted },
			OnChange:  func(v bool) { s.change(func(st *save.Settings) { st.Audio.Muted = v }) },
		}},
	}
}

// languageRows are the system language and each language of the string tables.
func (s *shell) languageRows() []core.Node {
	row := func(id, tag string, title func() string) core.Node {
		return ui.FormRow{
			TestID:    id,
			TitleFunc: title,
			Checked:   func() bool { return s.settings.Get().Locale == tag },
			OnPress:   func() { s.change(func(st *save.Settings) { st.Locale = tag }) },
		}
	}
	rows := []core.Node{row("language-system", "", s.tf("language.system"))}
	for _, loc := range locales {
		rows = append(rows, row("language-"+loc.tag, loc.tag, func() string { return loc.name }))
	}
	return rows
}

// accessibilityRows are reduce motion, high contrast and captions; each follows the system's setting until the player sets it.
func (s *shell) accessibilityRows(cx *core.Scope) []core.Node {
	toggle := func(id, key string, get func(save.AccessibilitySettings, *core.Env) bool, set func(*save.AccessibilitySettings, bool)) core.Node {
		return ui.FormRow{TitleFunc: s.tf(key), Control: ui.Switch{
			TestID:    id,
			LabelFunc: s.tf(key),
			Checked:   func() bool { return get(s.settings.Get().Accessibility, cx.Env()) },
			OnChange:  func(v bool) { s.change(func(st *save.Settings) { set(&st.Accessibility, v) }) },
		}}
	}
	return []core.Node{
		toggle("reduce-motion", "a11y.reduceMotion", save.AccessibilitySettings.EffectiveReduceMotion, (*save.AccessibilitySettings).SetReduceMotion),
		toggle("high-contrast", "a11y.highContrast", save.AccessibilitySettings.EffectiveHighContrast, (*save.AccessibilitySettings).SetHighContrast),
		toggle("captions", "a11y.captions", save.AccessibilitySettings.EffectiveCaptions, func(a *save.AccessibilitySettings, v bool) {
			a.SetCaptions(v)
			a.SFXCaptions = v
		}),
	}
}

// rebinder is the Controls tab: a button per action and device showing its binding, which waits for the next key or controller button when pressed.
type rebinder struct {
	cx        *core.Scope
	s         *shell
	listening *core.Signal[listenTarget]
	// heldKeys are the keys down at the last change; ignoredKeys and ignoredPads were held as waiting began, such as the Return or South that pressed the button, and do not bind until let go.
	heldKeys    []string
	ignoredKeys []string
	ignoredPads map[padButton]bool
	armed       bool
	// heldCodes are the physical keys down at the last change, which tell where a newly pressed key is; bound is the action a key was bound to at the last change, whose position may follow at the next.
	heldCodes []string
	bound     string
	// release gives the controller back to focus navigation; stopFrame cancels the next poll.
	release   func()
	stopFrame func()
}

func newRebinder(cx *core.Scope, s *shell) *rebinder {
	r := &rebinder{cx: cx, s: s, listening: core.NewSignal(cx, listenTarget{})}
	cx.Effect(func() {
		keys, codes := core.KeysDown(cx), core.KeyCodesDown(cx)
		cx.Untrack(func() { r.keysChanged(keys, codes) })
	})
	cx.Cleanup(func() {
		if r.stopFrame != nil {
			r.stopFrame()
		}
	})
	return r
}

// rows are a row per rebindable action, with its keyboard and controller buttons below its name, and the reset row.
func (r *rebinder) rows() []core.Node {
	s := r.s
	var rows []core.Node
	for _, a := range rebindable {
		rows = append(rows, ui.FormRow{
			TitleFunc: s.tf(a.label),
			Below: core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
				r.button(a.name, a.label, deviceKeyboard),
				r.button(a.name, a.label, deviceController),
			}},
		})
	}
	rows = append(rows, ui.FormRow{
		TestID:    "reset-controls",
		TitleFunc: s.tf("controls.reset"),
		Variant:   ui.FormRowAccent,
		OnPress: func() {
			r.stop()
			s.change(func(st *save.Settings) {
				for _, a := range rebindable {
					st.Bindings[a.name] = slices.Clone(s.defaults.Bindings[a.name])
				}
			})
		},
	})
	return rows
}

// button shows action's binding for d and waits for a new one when pressed.
func (r *rebinder) button(action, label string, d device) core.Node {
	s := r.s
	target := listenTarget{action, d}
	deviceKey, listenKey, id := "controls.keyboard", "controls.listenKey", "bind-"+action+"-keyboard"
	if d == deviceController {
		deviceKey, listenKey, id = "controls.controller", "controls.listenButton", "bind-"+action+"-controller"
	}
	binding := func() string {
		for _, tok := range s.settings.Get().Bindings[action] {
			if d.matches(tok) {
				return gameui.FormatBindingLabel(tok)
			}
		}
		return s.t("controls.unbound")
	}
	return ui.Button{
		TestID:  id,
		Variant: ui.ButtonSecondary,
		Size:    ui.SizeSmall,
		Flex:    1,
		TextFunc: func() string {
			if r.listening.Get() == target {
				return s.t(listenKey)
			}
			return binding()
		},
		LabelFunc: func() string {
			return s.t("controls.bind", l10n.Param("action", s.t(label)), l10n.Param("device", s.t(deviceKey)), l10n.Param("binding", binding()))
		},
		// The button is off while it waits, so the key or button that binds does not press it again.
		Disabled: func() bool { return r.listening.Get() == target },
		OnPress:  func() { r.start(target) },
	}
}

// start waits for a binding for target. What is held now is ignored until let go, from the next frame, by which the key or button that pressed the binding's button is among what is held.
func (r *rebinder) start(target listenTarget) {
	r.stop()
	r.listening.Set(target)
	r.armed = false
	if target.device == deviceController {
		// The controller binds instead of moving the focus while the tab waits.
		r.release = gamepad.CaptureInput(r.cx)
	}
	r.stopFrame = r.cx.RequestAnimationFrame(r.frame)
}

// frame arms the wait on its first frame and polls the controllers while it waits for one.
func (r *rebinder) frame(time.Time) {
	t := r.listening.GetUntracked()
	if t.action == "" {
		return
	}
	pads := gamepad.Pads(r.cx)
	if !r.armed {
		r.armed = true
		r.ignoredKeys = slices.Clone(r.heldKeys)
		r.ignoredPads = map[padButton]bool{}
		for _, p := range pads {
			for b := range gamepad.Button(gamepad.ButtonCount) {
				if p.Pressed(b) {
					r.ignoredPads[padButton{p.ID, b}] = true
				}
			}
		}
		if t.device != deviceController {
			return
		}
	}
	if t.device == deviceController {
		for _, p := range pads {
			for b := range gamepad.Button(gamepad.ButtonCount) {
				key := padButton{p.ID, b}
				switch {
				case !p.Pressed(b):
					delete(r.ignoredPads, key)
				case !r.ignoredPads[key]:
					if tok := gameui.GamepadButtonToken(b); tok != "" {
						r.bind(t, tok)
						return
					}
				}
			}
		}
	}
	r.stopFrame = r.cx.RequestAnimationFrame(r.frame)
}

// keysChanged binds the first key newly down while the tab waits for a keyboard binding. Escape is left to go back, which stops waiting.
//
// The binding is by name (key:a), and game.yaml binds some actions by position too (keycode:KeyA), so the position of the key just bound is taken from every other action as well. The platform reports a key's name before its position, so the position may only arrive at the next change, which bound remembers the action for.
func (r *rebinder) keysChanged(keys, codes []string) {
	var at []string
	for _, c := range codes {
		if !slices.Contains(r.heldCodes, c) {
			at = append(at, "keycode:"+c)
		}
	}
	r.heldCodes = slices.Clone(codes)
	if r.bound != "" && len(at) > 0 {
		r.takeFromOthers(r.bound, at)
	}
	r.bound = ""
	var pressed []string
	for _, k := range keys {
		if !slices.Contains(r.heldKeys, k) {
			pressed = append(pressed, k)
		}
	}
	r.heldKeys = slices.Clone(keys)
	r.ignoredKeys = slices.DeleteFunc(r.ignoredKeys, func(k string) bool { return !slices.Contains(keys, k) })
	t := r.listening.GetUntracked()
	if t.device != deviceKeyboard || !r.armed {
		return
	}
	for _, k := range pressed {
		if k != "escape" && !slices.Contains(r.ignoredKeys, k) {
			r.bind(t, "key:"+k)
			r.takeFromOthers(t.action, at)
			r.bound = t.action
			return
		}
	}
}

// bind makes token target's only binding on its device and takes it from any other action, so one key or button never does two things.
func (r *rebinder) bind(target listenTarget, token string) {
	r.stop()
	r.s.change(func(st *save.Settings) {
		for name, tokens := range st.Bindings {
			st.Bindings[name] = slices.DeleteFunc(tokens, func(t string) bool { return t == token || (name == target.action && target.device.matches(t)) })
		}
		st.Bindings[target.action] = append([]string{token}, st.Bindings[target.action]...)
	})
}

// takeFromOthers removes tokens from every action but action.
func (r *rebinder) takeFromOthers(action string, tokens []string) {
	if len(tokens) == 0 {
		return
	}
	r.s.change(func(st *save.Settings) {
		for name, bound := range st.Bindings {
			if name != action {
				st.Bindings[name] = slices.DeleteFunc(bound, func(t string) bool { return slices.Contains(tokens, t) })
			}
		}
	})
}

// stop stops waiting, giving the controller back to focus navigation.
func (r *rebinder) stop() {
	if r.stopFrame != nil {
		r.stopFrame()
		r.stopFrame = nil
	}
	if r.release != nil {
		r.release()
		r.release = nil
	}
	r.listening.Set(listenTarget{})
}
