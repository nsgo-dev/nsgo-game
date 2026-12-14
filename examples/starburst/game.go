package main

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/online/leaderboard"
	"github.com/nsgo-dev/game/pkg/postfx"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/sessionstats"
	"github.com/nsgo-dev/game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// arenaPostFX compiles the canvas post-processing chain (screen shake followed by hit/Nova flash) once per process.
var arenaPostFX = sync.OnceValue(func() *postfx.Chain {
	return postfx.MustCompile(postfx.ShakeEffect(), postfx.FlashEffect())
})

// GameController connects the deterministic Arena simulation to NSGo's reactive view tree,
// fixed-step gameloop.Loop, input.Actions, and on-screen input.TouchControls.
type GameController struct {
	Arena   *Arena
	Actions *input.Actions
	// Touch is the on-screen twin-stick and Nova overlay loaded from controls.touch.yaml.
	Touch *input.TouchControls
	Loop  *gameloop.Loop
	// Shake and Flash animate the postfx.Over chain over the arena canvas on the platform's frame clock.
	Shake *postfx.Shake
	Flash *postfx.Flash
	// Boards submits each finished run's score and opens the platform's leaderboard.
	Boards *leaderboard.Service
	// Quality picks the arena's preset from the device and the loop's frame times, or holds the player's choice.
	Quality *quality.Selector
	// Session records release-safe frame and runtime metrics for this play session.
	Session *sessionstats.Recorder
	// Debug is the development overlay (F3 toggles it) showing frame times, draw calls, and batch-break reasons; release builds compile it out.
	Debug       *gamedebug.Overlay
	drawCounter gamedebug.DrawCounter

	settings       *save.DefaultSettingsStore
	frameSig       *core.Signal[uint64]
	hudSig         *core.Signal[HUDState]
	qualitySig     *core.Signal[string]
	canvasScale    *core.Signal[float32]
	canvasSampling *core.Signal[core.ImageSampling]
	boardStatus    *core.Signal[string]
	touchVisible   *core.Signal[bool]
	// runID counts runs left after a game over, so a submission or sign-in answered after the next run started does not label that run.
	runID uint64

	viewSize     core.Size
	hasPointer   bool
	pointerView  core.Point
	lastHUDState HUDState
}

// Root is Starburst's NSGo root view.
func Root(cx *core.Scope) core.Node {
	desktop.SetTitle(cx, gameProject.Title())
	_, node := NewGameView(cx, DefaultSeed)
	gamedebug.MarkPlayable()
	return node
}

// NewGameView constructs a complete playable Starburst view backed by a seeded Arena.
func NewGameView(cx *core.Scope, seed uint64) (*GameController, core.Node) {
	arena := NewArena(seed)
	actions := input.NewActions()

	// Bind game.yaml's mouse buttons and axes into input.Actions, and wire the twin-stick touch overlay into the same Actions.
	gameProject.BindInput(actions)
	touch, err := input.NewTouchControls(cx, touchLayout)
	if err != nil {
		panic(err) // controls.touch.yaml is validated by TestTouchLayoutIsCanonical.
	}
	touch.BindActions(actions)
	touch.Haptics = input.NewHaptics(cx)

	// The device places the starting preset: a low-end Android phone starts on low. A stored player setting other than auto holds its level instead.
	config := quality.DefaultConfig()
	config.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	sel, err := quality.NewSelector(config, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err) // This example's fixed config is validated by its tests.
	}
	settings := save.NewStorageSettingsStore(cx.Storage(), "starburst")
	if stored, err := settings.Load(); err == nil {
		// Load validates the setting, so SetSetting accepts it.
		_ = sel.SetSetting(stored.Display.Quality)
	}
	arena.ApplyQuality(sel.Preset())

	initialHUD := arena.HUD()
	gc := &GameController{
		Arena:          arena,
		Actions:        actions,
		Touch:          touch,
		Shake:          postfx.NewShake(cx, postfx.ShakeConfig{Seed: seed ^ 0x51A4E}),
		Flash:          postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0x38BDF8)}),
		Quality:        sel,
		Session:        sessionstats.New(time.Second / StepRate),
		settings:       settings,
		frameSig:       core.NewSignal(cx, uint64(0)),
		hudSig:         core.NewSignal(cx, initialHUD),
		boardStatus:    core.NewSignal(cx, ""),
		Boards:         newLeaderboards(cx),
		qualitySig:     core.NewSignal(cx, qualityLabel(sel)),
		canvasScale:    core.NewSignal(cx, sel.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qualityview.CanvasSampling(sel)),
		touchVisible:   core.NewSignal(cx, touch.Visible()),
		viewSize:       core.Size{Width: core.Points(VirtualWidth), Height: core.Points(VirtualHeight)},
		lastHUDState:   initialHUD,
	}
	arena.OnShake = func(amplitude float64, d time.Duration) {
		if amplitude <= 0 || d <= 0 {
			gc.Shake.Stop()
			return
		}
		if gc.Arena.Quality.Effects {
			gc.Shake.Trigger(amplitude, d)
		}
	}
	arena.OnFlash = func(peak float64, fade time.Duration) {
		if peak <= 0 || fade <= 0 {
			gc.Flash.Stop()
			return
		}
		if gc.Arena.Quality.Effects {
			gc.Flash.Trigger(peak, fade)
		}
	}
	sel.OnChange = func(_ quality.Level, p quality.Preset) {
		gc.Arena.ApplyQuality(p)
		if !p.Effects {
			gc.Shake.Stop()
			gc.Flash.Stop()
		}
		gc.qualitySig.Set(qualityLabel(gc.Quality))
	}
	sel.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		gc.canvasScale.Set(scale)
		gc.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}

	actions.MapPoint = func(pt core.Point) (core.Point, bool) {
		return arena.Viewport.ViewToGame(gc.currentViewSize(cx), pt)
	}

	actions.WatchLifecycle(cx)

	gc.bindKeys(cx)

	gc.Loop = &gameloop.Loop{
		Rate: StepRate,
		FrameTime: func(dt time.Duration) {
			if !gc.Arena.Paused && !gc.Arena.GameOver {
				gc.Session.Observe(dt)
			}
			// Paused and game-over frames simulate nothing, so they are cheap and would step the level up toward one gameplay cannot hold.
			if !gc.Arena.Paused && !gc.Arena.GameOver {
				gc.Quality.Observe(dt)
			}
		},
		Update: func(dt time.Duration) {
			gc.stepInput(cx, dt)
			gc.Arena.Step(dt)
		},
		Draw: func(float64) {
			gc.syncUI()
		},
	}
	gc.Arena.batch.Stats = &gc.drawCounter
	gc.Debug = gamedebug.New(gamedebug.Options{
		DrawCounter: &gc.drawCounter,
	})
	gc.Debug.WrapLoop(gc.Loop)
	gc.Loop.Run(cx)

	return gc, gc.buildView(cx)
}

func (gc *GameController) currentViewSize(cx *core.Scope) core.Size {
	if gc.viewSize.Width > 0 && gc.viewSize.Height > 0 {
		return gc.viewSize
	}
	if w := cx.Env().Window(); w.Width > 0 && w.Height > 0 {
		return w
	}
	return core.Size{Width: core.Points(VirtualWidth), Height: core.Points(VirtualHeight)}
}

func (gc *GameController) bindKeys(cx *core.Scope) {
	moveOpts := core.KeyOptions{When: core.KeyAlways, Repeat: true}
	for _, key := range []string{"w", "a", "s", "d", "up", "down", "left", "right"} {
		k := key
		cx.OnKeyWith(k, moveOpts, func() {
			gc.Touch.Tracker().OnKey(core.KeyEvent{Key: k})
			gc.Arena.PressMoveKey(k)
		})
	}
	actionOpts := core.KeyOptions{When: core.KeyAlways}
	cx.OnKeyWith("space", actionOpts, func() {
		gc.Touch.Tracker().OnKey(core.KeyEvent{Key: "space"})
		gc.Arena.TriggerNova()
	})
	cx.OnKeyWith("p", actionOpts, func() {
		gc.Touch.Tracker().OnKey(core.KeyEvent{Key: "p"})
		gc.TogglePause()
	})
	cx.OnKeyWith("r", actionOpts, func() {
		gc.Touch.Tracker().OnKey(core.KeyEvent{Key: "r"})
		gc.Restart()
	})
	cx.OnKeyWith("t", actionOpts, func() {
		gc.Touch.Tracker().OnKey(core.KeyEvent{Key: "t"})
		gc.ToggleStress()
	})
}

func (gc *GameController) stepInput(cx *core.Scope, dt time.Duration) {
	gc.Actions.Step()
	gc.Touch.Update(dt)

	// TouchControls sticks report AxisY positive upward; negate Y for the Arena's screen-down coordinates.
	aimX := float32(gc.Actions.Axis("aim_x"))
	aimY := float32(-gc.Actions.Axis("aim_y"))
	aimActive := aimX != 0 || aimY != 0

	ctrl := ControlInput{
		MoveX:     float32(gc.Actions.Axis("move_x")),
		MoveY:     float32(-gc.Actions.Axis("move_y")),
		AimStickX: aimX,
		AimStickY: aimY,
		Fire:      gc.Actions.Pressed("fire") || aimActive,
		Nova:      gc.Actions.JustPressed("nova"),
	}

	if gc.hasPointer {
		if gamePt, ok := gc.Arena.Viewport.ViewToGame(gc.currentViewSize(cx), gc.pointerView); ok {
			worldPt := gc.Arena.Camera.ViewToWorld(gamePt)
			ctrl.AimWorldX = float32(worldPt.X)
			ctrl.AimWorldY = float32(worldPt.Y)
			ctrl.HasWorldAim = true
		}
	}

	gc.Arena.Control = ctrl
}

func (gc *GameController) syncUI() {
	gc.frameSig.Set(gc.frameSig.GetUntracked() + 1)
	if vis := gc.Touch.Visible(); vis != gc.touchVisible.GetUntracked() {
		gc.touchVisible.Set(vis)
	}
	next := gc.Arena.HUD()
	if next != gc.lastHUDState {
		if next.GameOver && !gc.lastHUDState.GameOver {
			gc.Actions.Reset()
			if !next.StressMode {
				gc.submitScore(next.Score)
			}
		}
		if gc.lastHUDState.GameOver && !next.GameOver {
			// A new run starts however the game-over screen is left (PLAY AGAIN, RESTART or the stress toggle), so the previous run's leaderboard result must not carry over.
			gc.runID++
			gc.boardStatus.Set("")
		}
		gc.lastHUDState = next
		gc.hudSig.Set(next)
	}
}

// ToggleStress toggles the 1000-sprite stress benchmark mode and refreshes the HUD.
func (gc *GameController) ToggleStress() {
	gc.Arena.ToggleStressMode()
	gc.syncUI()
}

// qualitySettings is the order the HUD's quality button steps through.
var qualitySettings = []string{quality.SettingAuto, "low", "medium", "high"}

// CycleQuality steps the quality setting from auto through low, medium and high and back to auto, applies it, and stores it in the player's settings. The setting applies for this run even when storing it fails, and the error is returned. Settings that cannot be read, such as ones a newer build wrote, are left as they are rather than overwritten with defaults.
func (gc *GameController) CycleQuality() error {
	current := gc.Quality.Setting()
	next := qualitySettings[0]
	for i, s := range qualitySettings {
		if s == current {
			next = qualitySettings[(i+1)%len(qualitySettings)]
			break
		}
	}
	if err := gc.Quality.SetSetting(next); err != nil {
		return err
	}
	gc.qualitySig.Set(qualityLabel(gc.Quality))
	// Load returns the defaults with a nil error when nothing is stored yet.
	stored, err := gc.settings.Load()
	if err != nil {
		return err
	}
	stored.Display.Quality = gc.Quality.Setting()
	return gc.settings.Save(stored)
}

// qualityLabel is the HUD's quality button text, such as "AUTO: LOW" or "HIGH".
func qualityLabel(s *quality.Selector) string {
	level := strings.ToUpper(s.Level().String())
	if s.Auto() {
		return "AUTO: " + level
	}
	return level
}

// TogglePause toggles pause and refreshes the HUD.
func (gc *GameController) TogglePause() {
	gc.Arena.TogglePaused()
	gc.Actions.Reset()
	gc.Touch.Wake()
	gc.syncUI()
}

// Restart resets the current session and refreshes the HUD.
func (gc *GameController) Restart() {
	gc.Arena.Restart()
	gc.Actions.Reset()
	gc.Touch.Wake()
	gc.syncUI()
}

func (gc *GameController) buildView(cx *core.Scope) core.Node {
	full := core.Style{
		Position: core.Absolute,
		Top:      core.Pt(0),
		Right:    core.Pt(0),
		Bottom:   core.Pt(0),
		Left:     core.Pt(0),
	}

	arenaView := core.View{
		TestID: "arena-view",
		Style:  full,
		OnLayout: func(b core.Bounds) {
			if b.Size.Width > 0 && b.Size.Height > 0 {
				gc.viewSize = b.Size
			}
		},
		OnTouch: func(core.TouchEvent) {
			// Clear mouse world aim on any touch so touch devices fall back to twin-stick or auto-aim instead of aiming at a stale touched point.
			gc.hasPointer = false
		},
		OnMouseMove: func(ev core.MouseEvent) {
			gc.pointerView = ev.Position
			gc.hasPointer = true
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			gc.pointerView = ev.Position
			gc.hasPointer = true
		},
		OnMouseLeave: func(core.MouseEvent) {
			gc.hasPointer = false
		},
		Children: []core.Node{
			core.Canvas{
				TestID:              "arena-canvas",
				Style:               core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				ResolutionScaleFunc: gc.canvasScale.Get,
				SamplingFunc:        gc.canvasSampling.Get,
				Draw: func(d *core.Drawing, size core.Size) {
					_ = gc.frameSig.Get()
					if size.Width > 0 && size.Height > 0 {
						gc.viewSize = size
					}
					gc.drawCounter.Reset()
					gc.Arena.Draw(d, size)
					gc.Touch.Resize(size, cx.Env().SafeArea())
					if !gc.Arena.Paused && !gc.Arena.GameOver {
						gc.Touch.Draw(d)
					}
				},
			},
		},
	}
	gc.Actions.Attach(&arenaView)
	// After Actions.Attach so a touch shows the controls before Actions routes it.
	gc.Touch.Attach(&arenaView)

	arenaOver := postfx.Over{
		TestID:          "arena-postfx",
		Chain:           arenaPostFX(),
		Uniforms:        []core.Uniforms{gc.Shake.Uniforms(), gc.Flash.Uniforms()},
		MaxSampleOffset: 8,
		Style:           full,
		Children:        []core.Node{arenaView},
	}

	return core.View{
		TestID: "starburst-root",
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Background: core.RGB(0x04070E),
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			arenaOver,
			gc.hudOverlay(cx, full),
			gc.Debug.View(cx),
		},
	}
}

func (gc *GameController) hudOverlay(cx *core.Scope, full core.Style) core.Node {
	hudPanelStyle := core.Style{
		Direction:    core.Row,
		AlignItems:   core.AlignCenter,
		Gap:          12,
		Padding:      core.Edges{Top: 6, Right: 12, Bottom: 6, Left: 12},
		Background:   core.RGBA(0x0B1221, 0.84),
		CornerRadius: 8,
		BorderWidth:  1,
		BorderColor:  core.RGBA(0x38BDF8, 0.35),
	}

	metricStyle := core.Style{
		FontFamily:  core.FontMonospace,
		FontSize:    12,
		FontWeight:  core.FontWeightSemibold,
		FontVariant: core.FontTabularNums,
		Color:       core.RGB(0xE2E8F0),
	}

	hudBtn := func(testID string, label func() string, active func() bool, onPress func()) core.Node {
		return core.View{
			TestID: testID,
			Role:   core.RoleButton,
			OnPress: func(core.PressEvent) {
				onPress()
			},
			StyleFunc: func() core.Style {
				bg := core.RGBA(0x0F172A, 0.88)
				border := core.RGBA(0x38BDF8, 0.45)
				if active != nil && active() {
					bg = core.RGBA(0x0284C7, 0.92)
					border = core.RGB(0x7DD3FC)
				}
				return core.Style{
					Padding:      core.Edges{Top: 6, Right: 10, Bottom: 6, Left: 10},
					Background:   bg,
					CornerRadius: 6,
					BorderWidth:  1,
					BorderColor:  border,
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					Style: core.Style{
						FontFamily: core.FontMonospace,
						FontSize:   11,
						FontWeight: core.FontWeightSemibold,
						Color:      core.RGB(0xF8FAFC),
					},
				},
			},
		}
	}

	return core.View{
		TestID:        "hud-layer",
		PointerEvents: core.PointerEventsBoxNone,
		StyleFunc: func() core.Style {
			safe := cx.Env().SafeArea()
			s := full
			s.Padding = core.Edges{
				Top:    max(core.Points(10), safe.Top+6),
				Right:  max(core.Points(12), safe.Right+8),
				Bottom: max(core.Points(10), safe.Bottom+6),
				Left:   max(core.Points(12), safe.Left+8),
			}
			s.JustifyContent = core.JustifySpaceBetween
			return s
		},
		Children: []core.Node{
			// Top telemetry & control bar.
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifySpaceBetween,
					AlignItems:     core.AlignCenter,
					Gap:            8,
				},
				Children: []core.Node{
					core.View{
						TestID: "hud-stats",
						Style:  hudPanelStyle,
						Children: []core.Node{
							core.Text{
								TestID: "hud-wave",
								Style:  metricStyle.Merge(core.Style{Color: core.RGB(0x38BDF8)}),
								ContentFunc: func() string {
									h := gc.hudSig.Get()
									if h.StressMode {
										return "STRESS"
									}
									return fmt.Sprintf("WAVE %d", h.Wave)
								},
							},
							core.Text{
								TestID: "hud-score",
								Style:  metricStyle,
								ContentFunc: func() string {
									return fmt.Sprintf("SCORE %06d", gc.hudSig.Get().Score)
								},
							},
							core.Text{
								TestID: "hud-combo",
								StyleFunc: func() core.Style {
									c := core.RGB(0x94A3B8)
									if gc.hudSig.Get().Combo > 1 {
										c = core.RGB(0xFBBF24)
									}
									return metricStyle.Merge(core.Style{Color: c})
								},
								ContentFunc: func() string {
									return fmt.Sprintf("x%d", gc.hudSig.Get().Combo)
								},
							},
							core.Text{
								TestID: "hud-hp",
								StyleFunc: func() core.Style {
									h := gc.hudSig.Get()
									c := core.RGB(0x34D399)
									if h.HP <= 2 && !h.StressMode {
										c = core.RGB(0xF87171)
									}
									return metricStyle.Merge(core.Style{Color: c})
								},
								ContentFunc: func() string {
									h := gc.hudSig.Get()
									if h.StressMode {
										return "SHIELD ∞"
									}
									return fmt.Sprintf("HP %d/%d", h.HP, h.MaxHP)
								},
							},
							core.Text{
								TestID: "hud-sprites",
								Style:  metricStyle.Merge(core.Style{Color: core.RGB(0xC084FC)}),
								ContentFunc: func() string {
									return fmt.Sprintf("SPRITES %d", gc.hudSig.Get().ActiveSprites)
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							hudBtn(
								"btn-stress",
								func() string {
									if gc.hudSig.Get().StressMode {
										return "STRESS: ON"
									}
									return "STRESS 1000"
								},
								func() bool { return gc.hudSig.Get().StressMode },
								gc.ToggleStress,
							),
							hudBtn(
								"btn-quality",
								func() string { return gc.qualitySig.Get() },
								nil,
								func() {
									// The new setting applies even when storing it fails; the next run starts from the last setting stored.
									_ = gc.CycleQuality()
								},
							),
							hudBtn(
								"btn-pause",
								func() string {
									if gc.hudSig.Get().Paused {
										return "RESUME"
									}
									return "PAUSE"
								},
								func() bool { return gc.hudSig.Get().Paused },
								gc.TogglePause,
							),
							hudBtn(
								"btn-restart",
								func() string { return "RESTART" },
								nil,
								gc.Restart,
							),
						},
					},
				},
			},

			// Center Pause / Game Over banner.
			core.Show{
				When: func() bool {
					h := gc.hudSig.Get()
					return h.Paused || h.GameOver
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "overlay-status",
						Style: core.Style{
							AlignSelf:    core.AlignCenter,
							AlignItems:   core.AlignCenter,
							Gap:          10,
							Padding:      core.Edges{Top: 18, Right: 28, Bottom: 18, Left: 28},
							Background:   core.RGBA(0x070B16, 0.92),
							CornerRadius: 12,
							BorderWidth:  1,
							BorderColor:  core.RGBA(0x38BDF8, 0.6),
						},
						Children: []core.Node{
							core.Text{
								TestID: "overlay-title",
								ContentFunc: func() string {
									if gc.hudSig.Get().GameOver {
										return "GAME OVER"
									}
									return "PAUSED"
								},
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   22,
									FontWeight: core.FontWeightBold,
									Color:      core.RGB(0xF8FAFC),
								},
							},
							core.Text{
								TestID: "overlay-subtitle",
								ContentFunc: func() string {
									h := gc.hudSig.Get()
									return fmt.Sprintf("WAVE %d  •  SCORE %06d", h.Wave, h.Score)
								},
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   12,
									Color:      core.RGB(0x94A3B8),
								},
							},
							core.Show{
								When: func() bool { return gc.hudSig.Get().GameOver && gc.boardStatus.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										TestID:      "overlay-board-status",
										ContentFunc: gc.boardStatus.Get,
										Style: core.Style{
											FontFamily: core.FontMonospace,
											FontSize:   11,
											Color:      core.RGB(0x7DD3FC),
										},
									}
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									hudBtn(
										"btn-overlay-action",
										func() string {
											if gc.hudSig.Get().GameOver {
												return "PLAY AGAIN"
											}
											return "RESUME"
										},
										func() bool { return true },
										func() {
											if gc.Arena.GameOver {
												gc.Restart()
											} else {
												gc.TogglePause()
											}
										},
									),
									core.Show{
										When: func() bool {
											return gc.hudSig.Get().GameOver && gc.Boards.SignedIn() && gc.Boards.Supports(highScoreBoard)
										},
										Then: func(*core.Scope) core.Node {
											return hudBtn("btn-leaderboard", func() string { return "LEADERBOARD" }, nil, gc.ShowLeaderboard)
										},
									},
									core.Show{
										When: func() bool {
											return gc.hudSig.Get().GameOver && !gc.Boards.SignedIn() && gc.Boards.Supports(highScoreBoard)
										},
										Then: func(*core.Scope) core.Node {
											return hudBtn("btn-sign-in", func() string { return "SIGN IN" }, nil, gc.SignInAndSubmit)
										},
									},
								},
							},
						},
					}
				},
			},

			// Bottom compact control legend (hidden while on-screen touch controls are shown).
			core.Show{
				When: func() bool { return !gc.touchVisible.Get() },
				Then: func(*core.Scope) core.Node {
					return core.View{
						PointerEvents: core.PointerEventsNone,
						Style: core.Style{
							AlignSelf:    core.AlignCenter,
							Padding:      core.Edges{Top: 4, Right: 10, Bottom: 4, Left: 10},
							Background:   core.RGBA(0x0B1221, 0.72),
							CornerRadius: 6,
						},
						Children: []core.Node{
							core.Text{
								TestID:  "hud-controls",
								Content: "WASD/Arrows: Move • Mouse/Auto-Aim: Fire • Space/Right-Click: Nova • T: Stress 1000 • P: Pause • R: Restart",
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   10,
									Color:      core.RGB(0x94A3B8),
								},
							},
						},
					}
				},
			},
		},
	}
}
