package main

import (
	"cmp"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/gpu"
)

// session is the running game: the match, the devices feeding it, the 60 Hz loop and the renderer. Play again replaces the match and keeps the rest.
type session struct {
	env               *core.Env
	match             *match
	actions           *input.Actions
	touch             *input.TouchControls
	loop              *gameloop.Loop
	renderer          renderer
	viewRef           core.Ref
	alpha             float64
	paused            bool
	controllerWaiting *core.Signal[bool]
	quit              core.Node

	hud         *core.Signal[hudState]
	tick        *core.Signal[uint64]
	gpuErr      *core.Signal[string]
	creditsView *core.Signal[gameui.CreditsOverlayView]

	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]
}

// hudState is everything the HUD shows; it changes only when one of its fields does, so the HUD rebuilds rarely.
type hudState struct {
	health       int
	weapon       string
	mag, reserve int
	reloading    bool
	wave, waves  int
	enemies      int
	phase        phase
	countdown    int
	paused       bool
}

// Root is the game's root component: the 3D arena on a GPU view, the touch controls and crosshair drawn over it, and a native HUD on top.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	return newSession(cx).view(cx)
}

// newSession starts a match on cx with its devices and its loop.
func newSession(cx *core.Scope) *session {
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationLandscape)
	touch, err := input.NewTouchControls(cx, touchLayout)
	if err != nil {
		panic(fmt.Sprintf("fps3d: controls.touch.yaml: %v", err))
	}
	s := &session{
		env:               cx.Env(),
		match:             newMatch(arena),
		actions:           newActions(),
		touch:             touch,
		controllerWaiting: core.NewSignal(cx, false),
		hud:               core.NewSignal(cx, hudState{}),
		tick:              core.NewSignal(cx, uint64(0)),
		gpuErr:            core.NewSignal(cx, ""),
		creditsView:       core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	s.touch.BindActions(s.actions)
	s.touch.Haptics = input.NewHaptics(cx)
	// Keys count wherever the keyboard focus is, and every connected controller plays.
	s.actions.WatchKeys(cx)
	s.actions.WatchGamepads(cx)
	s.actions.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true, AcceptOtherController: true, AcceptKeyboard: true})
	s.publish()
	// Immersive hides a phone's system bars while the game plays.
	s.loop = &gameloop.Loop{
		Rate:      60,
		Immersive: true,
		Update:    s.update,
		Draw: func(alpha float64) {
			s.alpha = alpha
			s.tick.Update(func(n uint64) uint64 { return n + 1 })
		},
	}
	s.initSettings(cx)
	pending := core.NewSignal(cx, false)
	var answer func(bool)
	gameui.GuardQuit(cx, gameui.QuitGuardOptions{
		Guard: save.QuitGuard{Unsaved: func() bool { return !s.match.over() }},
		Ask:   func(reply func(bool)) { answer = reply },
		Pause: func(paused bool) {
			s.actions.UnlockPointer()
			s.actions.OnGamepads(gamepad.Pads(cx))
			s.actions.Reset()
			s.touch.Reset()
			s.loop.SetPaused(paused)
			pending.Set(paused)
		},
	})
	s.quit = core.Group{
		core.Show{When: pending.Get, Then: func(cx *core.Scope) core.Node {
			gamepad.EnableFocusNavigation(cx)
			return core.Group{}
		}},
		gameui.QuitConfirmation{
			Open: pending.Get, OnAnswer: func(proceed bool) { answer(proceed) },
			Title: "Quit this match?", Description: "The current match will end.",
		},
	}
	s.loop.Run(cx)
	return s
}

// view is the session's component tree.
func (s *session) view(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(skyHex)},
		Children: []core.Node{
			s.arenaView(cx),
			s.hudView(),
			s.captionsView(cx),
			s.pausePanel(),
			s.endPanel(),
			reconnectPanel(cx, s.controllerWaiting),
			s.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     s.creditsView.Get,
				OnChange: s.creditsView.Set,
				Credits:  s.appCredits(),
			}),
			core.Show{When: s.firstLaunchOpen.Get, Then: s.firstLaunch.View},
			s.quit,
		},
	}
}

func (s *session) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// update runs one fixed step: read the devices, handle pause and play again, then step the match.
func (s *session) update(dt time.Duration) {
	if s.settingsOpen.GetUntracked() {
		s.actions.Step()
		s.actions.UnlockPointer()
		if s.settingsMenu.StepGamepad(s.actions.Gamepads()) {
			s.bumpSettings()
		}
		return
	}
	if s.firstLaunchOpen.GetUntracked() {
		s.actions.Step()
		s.actions.UnlockPointer()
		switch {
		case s.actions.JustPressed(actionSettings):
			if s.completeFirstLaunch() {
				s.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case s.actions.JustPressed(actionJump), s.actions.JustPressed(actionPause):
			s.completeFirstLaunch()
		}
		return
	}
	s.captions.Update(dt)
	wasWaiting := s.controllerWaiting.GetUntracked()
	s.actions.Step()
	waiting := !s.match.over() && s.actions.PausedByControllerLoss()
	s.controllerWaiting.Set(waiting)
	// The input that clears the reconnect alert also ends this step.
	if waiting || wasWaiting {
		s.actions.UnlockPointer()
		return
	}
	s.touch.Update(dt)
	if s.actions.JustPressed(actionSettings) {
		s.openSettings()
		return
	}
	if s.actions.JustPressed(actionPause) {
		if s.match.over() {
			s.restart()
		} else {
			s.paused = !s.paused
			if !s.paused {
				s.touch.Wake()
			}
		}
	}
	if !s.paused {
		m := s.match
		prevPhase := m.phase
		prevReloading := m.player.reloading > 0
		prevHurt := m.player.hurtFlash
		prevHit := m.hitFlash
		prevWeapon := m.player.weapon
		prevMag := m.player.weapons[prevWeapon].mag
		m.step(readControls(s.actions, dt), dt)
		if m.hitFlash > prevHit {
			s.captions.ShowSFX("Target hit", captionTime)
		}
		if m.player.hurtFlash > prevHurt {
			s.captions.ShowSFX("Took fire", captionTime)
		}
		if !prevReloading && m.player.reloading > 0 {
			s.captions.ShowSFX("Reloading weapon", captionTime)
		}
		if m.player.weapon == prevWeapon && m.player.weapons[prevWeapon].mag < prevMag {
			s.captions.ShowSFX("Weapon fired", captionTime)
		}
		if m.phase != prevPhase {
			switch m.phase {
			case phaseFight:
				s.captions.ShowSFX(fmt.Sprintf("Wave %d started", m.wave+1), captionTime)
			case phaseIntermission:
				s.captions.ShowSFX("Wave cleared", captionTime)
			case phaseWon:
				s.captions.ShowSFX("Victory chime", captionTime)
			case phaseLost:
				s.captions.ShowSFX("Defeat tone", captionTime)
			}
		}
	}
	// Give the pointer back while the game is paused or over, so the mouse reaches the end panel's button.
	if s.paused || s.match.over() {
		s.actions.UnlockPointer()
	}
	s.publish()
}

// restart starts a new match from the countdown.
func (s *session) restart() {
	s.match = newMatch(arena)
	s.paused = false
	s.actions.Reset()
	s.touch.Wake()
	s.publish()
}

// publish copies the match into the HUD signal.
func (s *session) publish() {
	m := s.match
	w := m.player.weapons[m.player.weapon]
	s.hud.Set(hudState{
		health:    m.player.health,
		weapon:    w.cfg.Name,
		mag:       w.mag,
		reserve:   w.reserve,
		reloading: m.player.reloading > 0,
		wave:      m.wave + 1,
		waves:     len(m.arena.Waves),
		enemies:   len(m.enemies) + len(m.pending),
		phase:     m.phase,
		countdown: int(math.Ceil(float64(m.timer))),
		paused:    s.paused,
	})
}

// arenaView is the game view: the GPU view and the overlay canvas. A left click locks the pointer for mouselook, touches drive the touch pad, and the mouse fires.
func (s *session) arenaView(cx *core.Scope) core.Node {
	v := core.View{
		TestID: "arena",
		Label:  "Arena",
		Ref:    &s.viewRef,
		Style:  fill(),
		// Not OnPress: the mouse is a finger too, and the touch controls claim the ones in their frames even while hidden, which cancels the press.
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if ev.Button == core.MouseButtonLeft && !s.actions.PointerLocked() {
				s.actions.LockPointer(cx, &s.viewRef)
			}
		},
		OnLayout: func(b core.Bounds) {
			s.touch.Resize(b.Size, core.Untracked(cx, s.env.SafeArea))
		},
		Children: []core.Node{
			gpu.View(cx, gpu.ViewProps{
				TestID:          "arena-gpu",
				DepthFormat:     gpu.FormatDepth24Plus,
				RetainResources: true,
				Style:           fill(),
				OnReady: func(dev *gpu.Device) {
					s.reportGPU(s.renderer.setup(cx, dev, s.match))
				},
				OnDeviceRestored: func(dev *gpu.Device) {
					s.reportGPU(s.renderer.setup(cx, dev, s.match))
				},
				OnFrame: func(frame *gpu.Frame) {
					s.reportGPU(s.renderer.frame(frame, s.match, float32(s.alpha)))
				},
				OnError: func(err gpu.Error) {
					if err.Code == gpu.ErrUnsupported {
						s.gpuErr.Set("This device has no GPU backend for the 3D view.")
						return
					}
					s.gpuErr.Set(fmt.Sprintf("GPU error: %v", err))
				},
				Children: []core.Node{
					core.Text{
						TestID:      "gpu-message",
						ContentFunc: s.gpuErr.Get,
						Style:       core.Style{Color: core.RGB(0xcbd5e1), FontSize: 14, Margin: core.All(24)},
					},
				},
			}),
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style:         fill(),
				Children: []core.Node{core.Canvas{
					TestID: "overlay",
					Style:  fill(),
					Draw: func(d *core.Drawing, size core.Size) {
						_ = s.tick.Get()
						s.drawOverlay(d, size)
					},
				}},
			},
		},
	}
	s.actions.Attach(&v)
	// After actions, so a touch shows the on-screen controls before they hear it.
	s.touch.Attach(&v)
	return v
}

// reportGPU shows a renderer error over the arena, or clears the last one.
func (s *session) reportGPU(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if s.gpuErr.GetUntracked() != msg {
		s.gpuErr.Set(msg)
	}
}

// drawOverlay draws the crosshair, the red edge of a hit taken and, on touch, the touch controls.
func (s *session) drawOverlay(d *core.Drawing, size core.Size) {
	w, h := float32(size.Width), float32(size.Height)
	m := s.match
	if m.player.hurtFlash > 0 && s.showFlash() {
		a := m.player.hurtFlash / hurtFlashTime * 0.35
		d.SetStrokeColor(core.RGBA(0xef4444, a)).SetLineWidth(28).BeginPath().Rect(0, 0, w, h).Stroke()
	}
	cx, cy := w/2, h/2
	color := core.RGBA(0xf8fafc, 0.85)
	if m.hitFlash > 0 && s.showFlash() {
		color = core.RGB(0xfacc15)
	}
	d.SetStrokeColor(color).SetLineWidth(2).BeginPath().
		MoveTo(cx-10, cy).LineTo(cx-4, cy).MoveTo(cx+4, cy).LineTo(cx+10, cy).
		MoveTo(cx, cy-10).LineTo(cx, cy-4).MoveTo(cx, cy+4).LineTo(cx, cy+10).Stroke()
	s.touch.Resize(size, s.env.SafeArea())
	if !s.paused && !s.match.over() {
		s.touch.Draw(d)
	}
}

// hudView shows health, ammunition, the wave and the status line; non-interactive panels pass pointer events through so presses reach the arena.
func (s *session) hudView() core.Node {
	text := func(id string, size core.Points, content func(hudState) string) core.Node {
		return core.Text{
			TestID:      id,
			ContentFunc: func() string { return content(s.hud.Get()) },
			Style:       core.Style{Color: core.RGB(0xf8fafc), FontSize: size, FontWeight: core.FontWeightBold},
		}
	}
	panel := func(children ...core.Node) core.Node {
		return core.View{
			PointerEvents: core.PointerEventsNone,
			Style:         core.Style{Background: core.RGBA(0x0f172a, 0.7), CornerRadius: 10, Padding: core.Symmetric(8, 14), Gap: 2},
			Children:      children,
		}
	}
	hudBtn := func(id, label string, onPress func()) core.Node {
		return base.Button{
			TestID:  id,
			Label:   label,
			OnPress: func(core.PressEvent) { onPress() },
			Style: core.Style{
				Background:   core.RGBA(0x0f172a, 0.85),
				CornerRadius: 10,
				Padding:      core.Symmetric(8, 12),
				Active:       &core.Style{Opacity: core.Alpha(0.8)},
			},
			Children: []core.Node{
				core.Text{Content: label, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 13, FontWeight: core.FontWeightBold}},
			},
		}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Direction:      core.Row,
			Wrap:           core.Wrap,
			JustifyContent: core.JustifySpaceBetween,
			AlignItems:     core.AlignStart,
			Gap:            8,
			Padding:        core.All(16),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			panel(
				text("health", 18, func(h hudState) string { return fmt.Sprintf("Health %d", h.health) }),
				text("ammo", 14, func(h hudState) string {
					if h.reloading {
						return fmt.Sprintf("%s reloading", h.weapon)
					}
					return fmt.Sprintf("%s %d / %d", h.weapon, h.mag, h.reserve)
				}),
			),
			core.View{
				PointerEvents: core.PointerEventsNone,
				Children:      []core.Node{text("status", 20, statusLine)},
			},
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
				Children: []core.Node{
					hudBtn("title-settings", "Settings", s.openSettings),
					hudBtn("pause-button", "Pause", func() {
						if !s.match.over() {
							s.paused = !s.paused
							if s.paused {
								s.actions.UnlockPointer()
							} else {
								s.touch.Wake()
							}
							s.publish()
						}
					}),
					panel(
						text("wave", 18, func(h hudState) string { return fmt.Sprintf("Wave %d / %d", h.wave, h.waves) }),
						text("enemies", 14, func(h hudState) string { return fmt.Sprintf("Enemies %d", h.enemies) }),
					),
				},
			},
		},
	}
}

// pausePanel offers Resume, Settings, About and Restart while a match is paused.
func (s *session) pausePanel() core.Node {
	return core.Show{
		When: func() bool {
			h := s.hud.Get()
			return h.paused && h.phase != phaseWon && h.phase != phaseLost && !s.settingsOpen.Get()
		},
		Then: func(*core.Scope) core.Node {
			button := func(id, label string, onPress func()) core.Node {
				return base.Button{
					TestID:  id,
					Label:   label,
					OnPress: func(core.PressEvent) { onPress() },
					Style: core.Style{
						Background:   core.RGB(0x0284c7),
						CornerRadius: 10,
						Padding:      core.Symmetric(10, 22),
						Active:       &core.Style{Opacity: core.Alpha(0.8)},
					},
					Children: []core.Node{
						core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 16, FontWeight: core.FontWeightBold}},
					},
				}
			}
			return core.View{
				TestID: "pause-panel",
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					Bottom:         core.Pt(0),
					JustifyContent: core.JustifyCenter,
					AlignItems:     core.AlignCenter,
					Background:     core.RGBA(0x020617, 0.55),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(20, 28), CornerRadius: 14, Background: core.RGBA(0x0f172a, 0.92)},
						Children: []core.Node{
							core.Text{Content: "Match paused", Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 22, FontWeight: core.FontWeightBold}},
							button("pause-resume", "Resume", func() {
								s.paused = false
								s.touch.Wake()
								s.publish()
							}),
							button("pause-settings", "Settings", s.openSettings),
							button("open-about", "About", func() { s.creditsView.Set(gameui.CreditsOverlayAbout) }),
							button("pause-restart", "Restart", s.restart),
						},
					},
				},
			}
		},
	}
}

// statusLine is the line across the top: the countdown, the coming wave, the pause or the result.
func statusLine(h hudState) string {
	switch {
	case h.phase == phaseWon:
		return "Arena cleared"
	case h.phase == phaseLost:
		return "You were downed"
	case h.paused:
		return "Paused"
	case h.phase == phaseCountdown, h.phase == phaseIntermission:
		return fmt.Sprintf("Wave %d in %d", h.wave, h.countdown)
	}
	return ""
}

// endPanel offers another match once this one is won or lost.
func (s *session) endPanel() core.Node {
	return core.Show{
		When: func() bool { p := s.hud.Get().phase; return p == phaseWon || p == phaseLost },
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "end-panel",
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					Bottom:         core.Pt(0),
					JustifyContent: core.JustifyCenter,
					AlignItems:     core.AlignCenter,
					Background:     core.RGBA(0x020617, 0.55),
				},
				Children: []core.Node{
					base.Button{
						Label:     "Play again",
						AutoFocus: true,
						OnPress:   func(core.PressEvent) { s.restart() },
						Style: core.Style{
							Background:   core.RGB(0x0284c7),
							CornerRadius: 10,
							Padding:      core.Symmetric(12, 22),
							Active:       &core.Style{Opacity: core.Alpha(0.8)},
						},
						Children: []core.Node{
							core.Text{Content: "Play again", Style: core.Style{Color: core.RGB(0xffffff), FontSize: 16, FontWeight: core.FontWeightBold}},
						},
					},
				},
			}
		},
	}
}

func fill() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}
