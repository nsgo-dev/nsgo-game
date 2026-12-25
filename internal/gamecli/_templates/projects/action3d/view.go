package main

import (
	"cmp"
	"fmt"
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
	"github.com/nsgo-dev/nsgo/gpu"
)

// The input map's action and axis names, which game.yaml binds to keys and game controller buttons and sticks, and the on-screen controls bind to touch.
const (
	actJump     = "jump"
	actAttack   = "attack"
	actRestart  = "restart"
	actPause    = "pause"
	actSettings = "settings"
	axisMoveX   = "moveX"
	axisMoveY   = "moveY"
	axisTurn    = "turn"
	axisStickX  = "stickX"
	axisStickY  = "stickY"
	axisLookX   = "lookX"
)

// resumeGraceSteps is how many steps after resuming ignore the hero's controls, so a key or stick still held through the pause does not move the hero before the player has let go.
const resumeGraceSteps = 30

// dragTurn is how far dragging the view with the mouse turns the camera, in radians per point.
const dragTurn = 0.008

// Root is the game's root NSGo component: the 3D view, the HUD and the on-screen touch controls.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	_, node := newPlay(cx)
	return node
}

// play is the running game on screen: the simulation, the fixed-step loop that drives it, the input it reads and the renderer that draws it.
type play struct {
	env     *core.Env
	g       *game
	actions *input.Actions
	touch   *input.TouchControls
	render  renderer
	loop    *gameloop.Loop
	alpha   float32

	hud         *core.Signal[hudState]
	paused      *core.Signal[bool]
	padTick     *core.Signal[int]
	frame       *core.Signal[uint64]
	gpuStatus   *core.Signal[string]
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

	// grace is how many steps left in which resuming ignores the hero's controls, and lossPaused whether the pause menu was opened by a controller loss, so a still-lost controller does not reopen it.
	grace      int
	lossPaused bool

	wasTouchVisible bool
	lastTouchAlpha  float32

	dragging  bool
	lastMouse core.Point
}

// newPlay loads the game's content and builds its view, returning the play so tests can watch it.
func newPlay(cx *core.Scope) (*play, core.Node) {
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationLandscape)
	c, err := loadContent()
	if err != nil {
		return nil, errorView(err)
	}
	g, err := newGame(c.actors, c.level, c.reg)
	if err != nil {
		return nil, errorView(err)
	}
	touch, err := input.NewTouchControls(cx, touchLayout)
	if err != nil {
		return nil, errorView(err)
	}
	p := &play{
		env:         cx.Env(),
		g:           g,
		actions:     input.NewActions(),
		touch:       touch,
		hud:         core.NewSignal(cx, g.hud()),
		paused:      core.NewSignal(cx, false),
		padTick:     core.NewSignal(cx, 0),
		frame:       core.NewSignal(cx, uint64(0)),
		gpuStatus:   core.NewSignal(cx, ""),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	g.onChange = func() { p.hud.Set(g.hud()) }
	Project.BindInput(p.actions)
	p.actions.WatchKeys(cx)
	p.actions.WatchGamepads(cx)
	p.actions.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true, AcceptOtherController: true, AcceptKeyboard: true})
	p.touch.BindActions(p.actions)
	p.touch.Haptics = input.NewHaptics(cx)
	p.wasTouchVisible = p.touch.Visible()
	p.lastTouchAlpha = p.touch.Alpha()

	p.loop = &gameloop.Loop{
		Rate:   stepRate,
		Update: p.update,
		// Losing the window or sending the app to the background opens the same pause menu, and the run stays stopped until Resume.
		OnLeave: func(bool) { p.pauseFromLeave() },
		Draw: func(alpha float64) {
			p.alpha = float32(alpha)
			p.frame.Update(func(n uint64) uint64 { return n + 1 })
			visible, touchAlpha := p.touch.Visible(), p.touch.Alpha()
			if visible || p.wasTouchVisible || touchAlpha != p.lastTouchAlpha {
				p.wasTouchVisible, p.lastTouchAlpha = visible, touchAlpha
				p.padTick.Update(func(n int) int { return n + 1 })
			}
		},
	}
	p.initSettings(cx)
	p.loop.Run(cx)
	return p, p.view(cx)
}

// update runs one fixed step: it reads the devices into controls and steps the game.
func (p *play) update(dt time.Duration) {
	a := p.actions
	a.Step()
	if p.settingsOpen.GetUntracked() {
		if p.settingsMenu.StepGamepad(a.Gamepads()) {
			p.bumpSettings()
		}
		return
	}
	if p.firstLaunchOpen.GetUntracked() {
		switch {
		case a.JustPressed(actSettings):
			if p.completeFirstLaunch() {
				p.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case a.JustPressed(actJump), a.JustPressed(actAttack), a.JustPressed(actPause):
			p.completeFirstLaunch()
		}
		return
	}
	p.captions.Update(dt)
	p.touch.Update(dt)
	waiting := a.PausedByControllerLoss()
	if waiting && !p.lossPaused && p.g.phase == phasePlaying {
		p.lossPaused = true
		p.setPaused(true)
	}
	if !waiting {
		p.lossPaused = false
	}
	if p.paused.GetUntracked() {
		switch {
		case a.JustPressed(actPause):
			p.setPaused(false)
		case a.JustPressed(actSettings):
			p.openSettings()
		}
		return
	}
	if a.JustPressed(actSettings) {
		p.openSettings()
		return
	}
	if a.JustPressed(actPause) && p.g.phase == phasePlaying {
		p.setPaused(true)
		return
	}
	if a.JustPressed(actRestart) {
		p.restart()
		return
	}
	if p.grace > 0 {
		// Resuming holds the hero's controls still for a moment, so a movement key or stick still held from before the pause does not make the hero lurch.
		p.grace--
		p.g.step(controls{}, dt)
		return
	}
	prevHUD := p.g.hud()
	p.g.step(controls{
		moveX:  float32(clamp1(a.Axis(axisMoveX) + a.Axis(axisStickX))),
		moveY:  float32(clamp1(a.Axis(axisMoveY) + a.Axis(axisStickY))),
		turn:   float32(clamp1(a.Axis(axisTurn) + a.Axis(axisLookX))),
		jump:   a.JustPressed(actJump),
		attack: a.JustPressed(actAttack),
	}, dt)
	curHUD := p.g.hud()
	switch {
	case curHUD.phase == phaseWon && prevHUD.phase != phaseWon:
		p.captions.ShowSFX("Shrine chime", captionTime)
	case curHUD.phase == phaseLost && prevHUD.phase != phaseLost:
		p.captions.ShowSFX("Hero fallen", captionTime)
	case curHUD.key && !prevHUD.key:
		p.captions.ShowSFX("Key chime", captionTime)
	case curHUD.enemies < prevHUD.enemies:
		p.captions.ShowSFX("Enemy defeated", captionTime)
	case curHUD.health < prevHUD.health:
		p.captions.ShowSFX("Took hit", captionTime)
	}
}

// setPaused pauses or resumes the run, resetting the devices so nothing held on the menu reaches the hero.
func (p *play) setPaused(paused bool) {
	if paused && p.g.phase != phasePlaying {
		return
	}
	if p.paused.GetUntracked() == paused {
		return
	}
	p.paused.Set(paused)
	p.actions.Reset()
	p.touch.Reset()
	p.dragging = false
	if paused {
		return
	}
	p.grace = resumeGraceSteps
	p.touch.Wake()
}

// pauseFromLeave pauses a run in progress when the app leaves the foreground, so returning shows the pause menu instead of gameplay already running.
func (p *play) pauseFromLeave() {
	if p.g != nil && p.g.phase == phasePlaying && !p.firstLaunchOpen.GetUntracked() && !p.settingsOpen.GetUntracked() {
		p.setPaused(true)
	}
}

// restart starts the run over.
func (p *play) restart() {
	// The level has already been built once, so reset cannot fail.
	_ = p.g.reset()
	p.paused.Set(false)
	p.grace = 0
	p.actions.Reset()
	p.touch.Reset()
	p.touch.Wake()
	p.hud.Set(p.g.hud())
}

func (p *play) onMouseDown(ev core.MouseButtonEvent) {
	if p.paused.GetUntracked() {
		return
	}
	if ev.Button == core.MouseButtonLeft {
		p.dragging, p.lastMouse = true, ev.Position
	}
}

func (p *play) onMouseMove(ev core.MouseEvent) {
	if p.paused.GetUntracked() {
		p.dragging = false
		return
	}
	// A button released outside the window sends this view no mouse up, so a move without the left button held ends the drag.
	if p.dragging && ev.PressedButton != core.MouseButtonLeft {
		p.dragging = false
	}
	if p.dragging {
		p.g.orbit(-float32(ev.Position.X-p.lastMouse.X) * dragTurn)
		p.lastMouse = ev.Position
	}
}

func (p *play) onMouseUp(ev core.MouseButtonEvent) {
	if ev.Button == core.MouseButtonLeft {
		p.dragging = false
	}
}

func (p *play) view(cx *core.Scope) core.Node {
	root := core.View{
		TestID:      "game-view",
		Style:       core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: skyColor, Overflow: core.Hidden},
		OnMouseDown: p.onMouseDown,
		OnMouseMove: p.onMouseMove,
		OnMouseUp:   p.onMouseUp,
		OnLayout:    func(b core.Bounds) { p.touch.Resize(b.Size, core.Untracked(cx, p.env.SafeArea)) },
		Children: []core.Node{
			gpu.View(cx, gpu.ViewProps{
				TestID:          "game-gpu",
				DepthFormat:     gpu.FormatDepth24Plus,
				RetainResources: true,
				Style:           fill(),
				OnReady: func(dev *gpu.Device) {
					if err := p.render.setup(cx, dev, p.g); err != nil {
						p.gpuStatus.Set(fmt.Sprintf("The 3D view could not start: %v", err))
						return
					}
					// A device that came back after a failure or a lost device draws again, so the panel saying it could not goes away.
					p.gpuStatus.Set("")
				},
				OnFrame: func(frame *gpu.Frame) {
					if err := p.render.draw(frame, p.g, p.alpha); err != nil {
						p.gpuStatus.Set(fmt.Sprintf("The 3D view stopped drawing: %v", err))
					}
				},
				OnError: func(err gpu.Error) {
					if err.Code == gpu.ErrUnsupported {
						p.gpuStatus.Set("This device has no GPU the 3D view can draw with.")
						return
					}
					p.gpuStatus.Set(fmt.Sprintf("GPU error: %v", err))
				},
			}),
			core.View{PointerEvents: core.PointerEventsNone, Style: fill(), Children: []core.Node{core.Canvas{
				TestID: "touch-controls",
				Label:  "Touch controls",
				Style:  fill(),
				Draw: func(d *core.Drawing, size core.Size) {
					_ = p.padTick.Get()
					p.touch.Resize(size, p.env.SafeArea())
					if p.hud.Get().phase == phasePlaying {
						p.touch.Draw(d)
					}
				},
			}}},
		},
	}
	p.actions.Attach(&root)
	// After actions, so a touch shows the on-screen controls before they hear it.
	p.touch.Attach(&root)
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: skyColor, Overflow: core.Hidden},
		Children: []core.Node{
			root,
			// Beside root rather than in it, as root's touch controls claim fingers in their frames even while they are not drawn, which cancels the press of a button inside root.
			p.hudView(),
			p.pauseView(),
			p.captionsView(cx),
			p.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     p.creditsView.Get,
				OnChange: p.creditsView.Set,
				Credits:  p.appCredits(),
			}),
			core.Show{When: p.firstLaunchOpen.Get, Then: p.firstLaunch.View},
		},
	}
}

// hudView is the health, key and enemy count at the top, what to do next, and the banner and restart button at the end of a run.
func (p *play) hudView() core.Node {
	label := func(id string, content func() string, size core.Points) core.Node {
		return core.Text{TestID: id, ContentFunc: content, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: size, FontWeight: core.FontWeightSemibold}}
	}
	panel := core.Style{Background: core.RGBA(0x0f172a, 0.72), CornerRadius: 10, Padding: core.Symmetric(8, 12), Gap: 4}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Padding: core.All(12), PaddingEnv: core.EnvAll(core.EnvSafeArea), Gap: 10},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignStart, Gap: 10},
				Children: []core.Node{
					core.View{
						PointerEvents: core.PointerEventsNone,
						Style:         core.Style{Direction: core.Row, Gap: 10, AlignItems: core.AlignStart},
						Children: []core.Node{
							core.View{Style: panel, Children: []core.Node{
								label("health", func() string {
									return fmt.Sprintf("Health %d/%d", p.hud.Get().health, p.g.actors.Hero.Health)
								}, 16),
								label("key", func() string {
									if p.hud.Get().key {
										return "Key found"
									}
									return "No key"
								}, 13),
								label("enemies", func() string { return fmt.Sprintf("Enemies %d", p.hud.Get().enemies) }, 13),
							}},
							core.View{Style: panel, Children: []core.Node{
								label("objective", func() string {
									_ = p.hud.Get()
									return p.g.objective()
								}, 14),
							}},
						},
					},
					core.View{
						PointerEvents: core.PointerEventsBoxNone,
						Style:         core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							base.Button{
								TestID:   "pause-button",
								Label:    "Pause",
								OnPress:  func(core.PressEvent) { p.setPaused(true) },
								Disabled: func() bool { return p.hud.Get().phase != phasePlaying },
								Style:    core.Style{Background: core.RGB(0x0284c7), CornerRadius: 10, Padding: core.Symmetric(8, 16), Active: &core.Style{Opacity: core.Alpha(0.8)}},
								Children: []core.Node{label("pause-label", func() string { return "Pause" }, 15)},
							},
							base.Button{
								TestID:   "title-settings",
								Label:    "Settings",
								OnPress:  func(core.PressEvent) { p.openSettings() },
								Style:    core.Style{Background: core.RGB(0x1e293b), CornerRadius: 10, Padding: core.Symmetric(8, 16), Active: &core.Style{Opacity: core.Alpha(0.8)}},
								Children: []core.Node{label("settings-label", func() string { return "Settings" }, 15)},
							},
						},
					},
				},
			},
			core.Dynamic(func(*core.Scope) core.Node {
				if msg := p.gpuStatus.Get(); msg != "" {
					return core.View{PointerEvents: core.PointerEventsNone, Style: panel, Children: []core.Node{label("gpu-status", func() string { return msg }, 13)}}
				}
				return nil
			}),
			core.Dynamic(func(*core.Scope) core.Node {
				ph := p.hud.Get().phase
				if ph == phasePlaying {
					return nil
				}
				title := "Victory"
				if ph == phaseLost {
					title = "Defeated"
				}
				return core.View{
					PointerEvents: core.PointerEventsBoxNone,
					Style:         core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
					Children: []core.Node{core.View{
						TestID: "banner",
						Style:  core.Style{Background: core.RGBA(0x0f172a, 0.85), CornerRadius: 14, Padding: core.Symmetric(18, 28), Gap: 12, AlignItems: core.AlignCenter},
						Children: []core.Node{
							label("banner-title", func() string { return title }, 28),
							base.Button{
								OnPress:  func(core.PressEvent) { p.restart() },
								Label:    "Play again",
								Style:    core.Style{Background: core.RGB(0x0284c7), CornerRadius: 10, Padding: core.Symmetric(10, 18), Active: &core.Style{Opacity: core.Alpha(0.8)}},
								Children: []core.Node{core.Text{Content: "Play again", Style: core.Style{Color: core.RGB(0xffffff), FontSize: 15, FontWeight: core.FontWeightBold}}},
							},
						},
					}},
				}
			}),
		},
	}
}

// pauseView is the pause menu over the frozen level: Resume or start the run again.
func (p *play) pauseView() core.Node {
	return core.Show{When: p.paused.Get, Then: func(*core.Scope) core.Node {
		button := func(id, label string, press func()) core.Node {
			return base.Button{
				TestID:  id,
				Label:   label,
				OnPress: func(core.PressEvent) { press() },
				Style:   core.Style{Background: core.RGB(0x0284c7), CornerRadius: 10, Padding: core.Symmetric(10, 22), Active: &core.Style{Opacity: core.Alpha(0.8)}},
				Children: []core.Node{
					core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 16, FontWeight: core.FontWeightBold}},
				},
			}
		}
		return core.View{
			TestID: "pause-menu",
			Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x020617, 0.55), Padding: core.All(24)},
			Children: []core.Node{
				core.View{
					Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(20, 28), CornerRadius: 14, Background: core.RGBA(0x0f172a, 0.92)},
					Children: []core.Node{
						core.Text{TestID: "pause-title", Content: "Paused", Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 28, FontWeight: core.FontWeightBold}},
						button("resume", "Resume", func() { p.setPaused(false) }),
						button("pause-settings", "Settings", p.openSettings),
						button("restart", "Restart", p.restart),
						button("open-about", "About", func() { p.creditsView.Set(gameui.CreditsOverlayAbout) }),
					},
				},
			},
		}
	}}
}

func (p *play) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// errorView reports content that failed to load, which the tests keep from happening in a shipped game.
func errorView(err error) core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, Background: skyColor, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)},
		Children: []core.Node{core.Text{
			TestID:  "load-error",
			Content: err.Error(),
			Style:   core.Style{Color: core.RGB(0xfca5a5), FontSize: 14},
		}},
	}
}

func fill() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}

func clamp1(v float64) float64 { return max(-1, min(1, v)) }
