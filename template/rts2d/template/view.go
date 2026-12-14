package main

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/mcp"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// firstFrameBackground is the color behind the battlefield, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x0b1120

// Root is the game's root NSGo component: a HUD bar, the battlefield drawn on a Canvas and driven by a fixed-step gameloop.Loop, and the command bar, with the pause and result screens over them.
func Root(cx *core.Scope) core.Node { return rootWith(cx, nil) }

// rootWith is Root, handing the skirmish it starts to started when that is set, as the tests do.
func rootWith(cx *core.Scope, started func(*rootSkirmish)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	// The 480x264 battlefield is wide: a phone turns sideways while the game runs.
	cx.RequestOrientation(core.OrientationLandscape)
	g := newRootSkirmish(cx)
	if started != nil {
		started(g)
	}
	return g.view(cx)
}

// rootSkirmish is the skirmish Root shows, with the signals its HUD reads.
type rootSkirmish struct {
	*skirmish
	loop           *gameloop.Loop
	quality        *quality.Selector
	frame          *core.Signal[uint64]
	version        *core.Signal[uint64]
	canvasScale    *core.Signal[float32]
	canvasSampling *core.Signal[core.ImageSampling]
	creditsView    *core.Signal[gameui.CreditsOverlayView]
	state          hudState
	quit           core.Node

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

// newRootSkirmish starts a skirmish with game.yaml's input bindings, a keyboard watch and the game controllers, on a 60 Hz loop.
func newRootSkirmish(cx *core.Scope) *rootSkirmish {
	actions := input.NewActions()
	Project.BindInput(actions)
	actions.WatchKeys(cx)
	actions.WatchGamepads(cx)
	viewport, _ := Project.Viewport()
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	g := &rootSkirmish{
		skirmish:       newSkirmish(mustLoadGameData(), actions, viewport),
		quality:        qual,
		frame:          core.NewSignal(cx, uint64(0)),
		version:        core.NewSignal(cx, uint64(0)),
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qualityview.CanvasSampling(qual)),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		g.canvasScale.Set(scale)
		g.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}
	g.state = g.hud()
	g.changed = func() {
		g.state = g.hud()
		g.version.Update(func(n uint64) uint64 { return n + 1 })
	}
	// The world is drawn as of its last step: units move a fraction of a point a step, so Draw's alpha is not needed to look smooth.
	g.loop = &gameloop.Loop{
		Rate:   stepRate,
		Update: g.stepLoop,
		FrameTime: func(dt time.Duration) {
			if !g.w.over && !g.paused && !g.firstLaunchOpen.GetUntracked() && !g.settingsOpen.GetUntracked() {
				g.quality.Observe(dt)
			}
		},
		Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.initSettings(cx)
	pending := core.NewSignal(cx, false)
	var answer func(bool)
	gameui.GuardQuit(cx, gameui.QuitGuardOptions{
		Guard: save.QuitGuard{Unsaved: func() bool { return !g.w.over }},
		Ask:   func(reply func(bool)) { answer = reply },
		Pause: func(paused bool) {
			g.actions.OnGamepads(gamepad.Pads(cx))
			g.actions.Reset()
			g.box.Cancel()
			g.ghost = nil
			g.cursorPick, g.mouseLeft, g.touching, g.touchDrag = false, false, false, false
			g.notify()
			g.loop.SetPaused(paused)
			pending.Set(paused)
		},
	})
	g.quit = core.Group{
		core.Show{When: pending.Get, Then: func(cx *core.Scope) core.Node {
			gamepad.EnableFocusNavigation(cx)
			return core.Group{}
		}},
		gameui.QuitConfirmation{
			Open: pending.Get, OnAnswer: func(proceed bool) { answer(proceed) },
			Title: "Quit this skirmish?", Description: "The current skirmish will end.",
		},
	}
	g.loop.Run(cx)
	return g
}

func (g *rootSkirmish) stepLoop(dt time.Duration) {
	if g.settingsOpen.GetUntracked() {
		g.actions.Step()
		if g.settingsMenu.StepGamepad(g.actions.Gamepads()) {
			g.bumpSettings()
		}
		return
	}
	if g.firstLaunchOpen.GetUntracked() {
		g.actions.Step()
		switch {
		case g.actions.JustPressed(actSettings):
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case g.actions.JustPressed(actPick), g.actions.JustPressed(actCommand), g.actions.JustPressed(actPause):
			g.completeFirstLaunch()
		}
		return
	}
	g.captions.Update(dt)
	// Peek before g.update steps actions so we can open settings on O, or on Back when paused or nothing is selected.
	g.actions.Step()
	if g.actions.JustPressed(actSettings) && (g.paused || g.sel.Len() == 0 || !g.actions.JustPressed(actDeselect)) {
		g.openSettings()
		return
	}
	g.ticks++
	g.readActions(dt)
	if g.focus > 0 {
		g.focus--
	}
	if g.paused || g.w.over {
		return
	}
	prevOver := g.w.over
	g.cpu.step(g.w)
	g.w.step(dt)
	if !prevOver && g.w.over {
		switch s := g.hud(); {
		case s.won:
			g.captions.ShowSFX("Skirmish won", captionTime)
		case s.drawn:
			g.captions.ShowSFX("Skirmish drawn", captionTime)
		default:
			g.captions.ShowSFX("Skirmish lost", captionTime)
		}
	}
	if g.w.steps%10 == 0 || g.w.over {
		g.notify()
	}
}

// hudNow returns the HUD's numbers, subscribing to their changes.
func (g *rootSkirmish) hudNow() hudState {
	_ = g.version.Get()
	return g.state
}

func (g *rootSkirmish) view(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(firstFrameBackground), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children: []core.Node{
			g.topBar(),
			g.battlefield(),
			g.commandBar(),
			g.overlay(),
			g.captionsView(cx),
			g.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     g.creditsView.Get,
				OnChange: g.creditsView.Set,
				Credits:  g.appCredits(),
			}),
			core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
			g.quit,
		},
	}
}

func (g *rootSkirmish) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// battlefield is the view the mouse and fingers play on, with the Canvas the world is drawn on filling it.
func (g *rootSkirmish) battlefield() core.Node {
	return core.View{
		TestID:      "battlefield",
		Style:       core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		OnLayout:    func(b core.Bounds) { g.viewSize = b.Size },
		OnMouseDown: g.mouseDown,
		OnMouseMove: g.mouseMove,
		OnMouseUp:   g.mouseUp,
		OnTouch:     g.touch,
		Children: []core.Node{
			core.Canvas{
				TestID:              "battlefield-canvas",
				Label:               "Battlefield",
				ResolutionScaleFunc: g.canvasScale.Get,
				SamplingFunc:        g.canvasSampling.Get,
				Style:               core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = g.frame.Get()
					g.viewSize = size
					g.viewport.Draw(d, size, func(d *core.Drawing, _ core.Size) { g.draw(d) })
				},
			},
		},
	}
}

var (
	textColor  = core.RGB(0xe2e8f0)
	mutedColor = core.RGB(0x94a3b8)
	barColor   = core.RGB(0x111827)
)

// topBar shows the crystals, the units and the selection, and pauses.
func (g *rootSkirmish) topBar() core.Node {
	stat := func(id string, content func() string) core.Node {
		return core.Text{TestID: id, ContentFunc: content, Style: core.Style{Color: textColor, FontSize: 14, FontWeight: core.FontWeightBold}}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16, Padding: core.Symmetric(6, 12), Background: barColor},
		Children: []core.Node{
			stat("crystals", func() string { return fmt.Sprintf("Crystals %d", g.hudNow().crystals) }),
			stat("supply", func() string { s := g.hudNow(); return fmt.Sprintf("Units %d/%d", s.supply, s.maxSupply) }),
			core.Text{
				TestID:      "selected",
				ContentFunc: func() string { return fmt.Sprintf("%d selected", g.hudNow().selected) },
				Style:       core.Style{Color: mutedColor, FontSize: 13, FlexGrow: 1},
			},
			button("Pause", "pause", g.togglePause, nil),
			button("Settings", "title-settings", g.openSettings, nil),
		},
	}
}

// commandBar holds the production and selection buttons, or the Place and Cancel buttons while positioning a barracks ghost.
func (g *rootSkirmish) commandBar() core.Node {
	cost := func(unit string) string {
		u := g.data.rules.unit(unit)
		return fmt.Sprintf("%s %d", title(u.Name), u.Cost)
	}
	trainLabel := func(unit string) func() string {
		return func() string {
			if n := g.hudNow().queued[unit]; n > 0 {
				return fmt.Sprintf("%s ×%d", cost(unit), n)
			}
			return cost(unit)
		}
	}
	can := func(unit string) func() bool { return func() bool { return !g.hudNow().canTrain[unit] } }
	barStyle := core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8, Padding: core.Symmetric(8, 12), Background: barColor, JustifyContent: core.JustifyCenter}
	return core.Show{
		When: func() bool { return g.hudNow().placing },
		Then: func(*core.Scope) core.Node {
			return core.View{
				Style: barStyle,
				Children: []core.Node{
					accentButton(func() string {
						return fmt.Sprintf("Place Barracks %d", g.data.rules.building(barracksName).Cost)
					}, "confirm-build", func() { g.confirmBuild() }, func() bool { return !g.hudNow().canConfirm }),
					button("Cancel", "cancel-build", g.cancelBuild, nil),
				},
			}
		},
		Else: func(*core.Scope) core.Node {
			return core.View{
				Style: barStyle,
				Children: []core.Node{
					labelButton(trainLabel(workerName), "train-worker", g.trainWorker, can(workerName)),
					labelButton(func() string {
						return fmt.Sprintf("Barracks %d", g.data.rules.building(barracksName).Cost)
					}, "build-barracks", g.buildBarracks, func() bool { return !g.hudNow().canBuild }),
					labelButton(trainLabel(soldierName), "train-soldier", func() { g.train(soldierName) }, can(soldierName)),
					labelButton(trainLabel(rangerName), "train-ranger", func() { g.train(rangerName) }, can(rangerName)),
					button("Army", "select-army", g.selectArmy, nil),
					button("Workers", "select-workers", g.selectWorkers, nil),
					button("Clear", "deselect", g.deselect, func() bool { return g.hudNow().selected == 0 }),
				},
			}
		},
	}
}

// overlay is the pause screen and the result screen.
func (g *rootSkirmish) overlay() core.Node {
	return core.Show{
		When: func() bool { s := g.hudNow(); return s.paused || s.over },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "overlay",
				Style: core.Style{
					Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x020617, 0.7),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Background: barColor, CornerRadius: 12, Padding: core.Symmetric(20, 28), Gap: 14, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Text{
								TestID: "result",
								ContentFunc: func() string {
									switch s := g.hudNow(); {
									case s.won:
										return "Victory"
									case s.drawn:
										return "Draw"
									case s.over:
										return "Defeat"
									}
									return "Paused"
								},
								Style: core.Style{Color: textColor, FontSize: 28, FontWeight: core.FontWeightBold},
							},
							labelButton(func() string {
								if g.hudNow().over {
									return "Play again"
								}
								return "Resume"
							}, "overlay-action", func() {
								if g.w.over {
									g.restart()
								} else {
									g.togglePause()
								}
							}, nil),
							button("Settings", "pause-settings", g.openSettings, nil),
							button("About", "open-about", func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }, nil),
						},
					},
				},
			}
		},
	}
}

// title returns name with its first letter upper-cased, as the command bar shows a type's name.
func title(name string) string {
	if name == "" {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func button(label, id string, press func(), disabled func() bool) core.Node {
	return labelButton(func() string { return label }, id, press, disabled)
}

// labelButton is a HUD button whose label follows label; disabled, when set, turns it off while it reports true.
func labelButton(label func() string, id string, press func(), disabled func() bool) core.Node {
	return styledButton(label, id, core.RGB(0x1e3a5f), press, disabled)
}

func accentButton(label func() string, id string, press func(), disabled func() bool) core.Node {
	return styledButton(label, id, core.RGB(0x15803d), press, disabled)
}

func styledButton(label func() string, id string, bg core.Color, press func(), disabled func() bool) core.Node {
	return base.Button{
		TestID:    id,
		LabelFunc: label,
		OnPress:   func(core.PressEvent) { press() },
		Disabled:  disabled,
		Style: core.Style{
			Background: bg, CornerRadius: 8, Padding: core.Symmetric(8, 12),
			Active:   &core.Style{Opacity: core.Alpha(0.75)},
			Disabled: &core.Style{Opacity: core.Alpha(0.45)},
		},
		Children: []core.Node{
			core.Text{ContentFunc: label, Style: core.Style{Color: textColor, FontSize: 13, FontWeight: core.FontWeightBold}},
		},
	}
}
