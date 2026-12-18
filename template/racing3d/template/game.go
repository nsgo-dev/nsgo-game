package main

import (
	"cmp"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ghostKey is the storage key the best lap's ghost is saved under, as the YAML vehicle3d.EncodeGhost writes.
const ghostKey = "racing.bestLap"

// actionPause is the input map's pause action: Escape or P, the controller's Start, or a press of the HUD's Pause button.
const actionPause = "pause"

// actionSettings is the input map's settings action: O or the controller's Back button.
const actionSettings = "settings"

// resumeGraceSteps is how many steps after resuming ignore the player's controls, so a key or trigger still held through the pause does not send the car off before the player has let go.
const resumeGraceSteps = 30

// racingGame is the running game: the race, the input that drives it, the chase camera and the signals the HUD reads.
type racingGame struct {
	cx       *core.Scope
	env      *core.Env
	track    *Track
	cfg      vehicle3d.Config
	race     *Race
	renderer *renderer
	store    core.Storage

	actions  *input.Actions
	controls vehicle3d.Controls
	touch    *input.TouchControls

	// cam is the chase camera after the last step and prevCam before it; drawing interpolates between them.
	cam, prevCam scene3d.Camera
	alpha        float32

	lap, place, lapTime, best, countdown *core.Signal[string]
	over                                 *core.Signal[bool]
	errText                              *core.Signal[string]
	paused                               *core.Signal[bool]
	creditsView                          *core.Signal[gameui.CreditsOverlayView]
	ghostReadOnly                        bool
	padTick                              *core.Signal[int]

	// grace is how many steps left in which resuming ignores the player's controls, and lossPaused whether the pause menu was opened by a controller loss, so a still-lost controller does not reopen it.
	grace      int
	lossPaused bool

	wasTouchVisible bool
	lastTouchAlpha  float32

	loop            *gameloop.Loop
	frame           *core.Signal[uint64]
	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]
	lastCountdown   int
	lastLap         int
	lastPhase       phase
}

// Root is the game's root NSGo component: the race on a GPU view, the HUD, the results screen and the touch controls over it, run by a fixed-step gameloop.Loop.
func Root(cx *core.Scope) core.Node { return root(cx, nil) }

// root builds Root, handing the game to started first when it is set, as the tests do to watch the race.
func root(cx *core.Scope, started func(*racingGame)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationLandscape)
	g, err := newRacingGame(cx)
	if err != nil {
		return core.Text{Content: fmt.Sprintf("Could not start the race: %v", err), Style: core.Style{Color: core.RGB(0xffffff), Padding: core.All(24)}}
	}
	g.loop = &gameloop.Loop{
		Rate:      stepRate,
		Immersive: true,
		// Losing the window or sending the app to the background opens the same pause menu, and the race stays stopped until Resume.
		OnLeave: func(bool) { g.pauseFromLeave() },
		Update:  g.update,
		Draw: func(alpha float64) {
			g.alpha = float32(alpha)
			g.frame.Update(func(n uint64) uint64 { return n + 1 })
			visible, touchAlpha := g.touch.Visible(), g.touch.Alpha()
			if visible || g.wasTouchVisible || touchAlpha != g.lastTouchAlpha {
				g.wasTouchVisible, g.lastTouchAlpha = visible, touchAlpha
				g.padTick.Update(func(n int) int { return n + 1 })
			}
		},
	}
	g.initSettings(cx)
	if started != nil {
		started(g)
	}
	g.loop.Run(cx)

	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(skyColor)},
		Children: []core.Node{
			gpu.View(cx, gpu.ViewProps{
				TestID:           "race-view",
				Label:            "Race track",
				DepthFormat:      gpu.FormatDepth24Plus,
				RetainResources:  true,
				Style:            core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
				OnReady:          func(dev *gpu.Device) { g.setupGPU(cx, dev) },
				OnDeviceRestored: func(dev *gpu.Device) { g.setupGPU(cx, dev) },
				OnFrame: func(frame *gpu.Frame) {
					cam := g.prevCam.Lerp(&g.cam, g.alpha)
					g.renderer.draw(frame, g.race, cam, g.alpha)
				},
				Children: []core.Node{g.touchLayer(), g.hudView(), g.countdownView(), g.resultsView(), g.pauseView()},
			}),
			g.captionsView(cx),
			g.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     g.creditsView.Get,
				OnChange: g.creditsView.Set,
				Credits:  g.appCredits(),
			}),
			core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
		},
	}
}

func (g *racingGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// newRacingGame loads the track, the car and the saved ghost, builds the scene's meshes and binds the input map of game.yaml.
func newRacingGame(cx *core.Scope) (*racingGame, error) {
	track, cfg, err := LoadRace()
	if err != nil {
		return nil, err
	}
	touch, err := input.NewTouchControls(cx, touchLayout)
	if err != nil {
		return nil, err
	}
	g := &racingGame{
		cx:          cx,
		env:         cx.Env(),
		track:       track,
		cfg:         cfg,
		store:       cx.Storage(),
		actions:     input.NewActions(),
		controls:    vehicle3d.DefaultControls(),
		touch:       touch,
		lap:         core.NewSignal(cx, ""),
		place:       core.NewSignal(cx, ""),
		lapTime:     core.NewSignal(cx, ""),
		best:        core.NewSignal(cx, ""),
		countdown:   core.NewSignal(cx, ""),
		over:        core.NewSignal(cx, false),
		errText:     core.NewSignal(cx, ""),
		paused:      core.NewSignal(cx, false),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
		padTick:     core.NewSignal(cx, 0),
		frame:       core.NewSignal(cx, uint64(0)),
	}
	Project.BindInput(g.actions)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.actions.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true, AcceptOtherController: true, AcceptKeyboard: true})
	g.touch.BindActions(g.actions)
	g.touch.Haptics = input.NewHaptics(cx)
	g.wasTouchVisible = g.touch.Visible()
	g.lastTouchAlpha = g.touch.Alpha()
	if err := g.restart(); err != nil {
		return nil, err
	}
	meshes, static, err := sceneMeshes(g.race.course)
	if err != nil {
		return nil, err
	}
	g.renderer = newRenderer(meshes, static)
	return g, nil
}

// loadGhost returns the best lap saved for this exact track at this step rate, or nil when there is none, it does not parse, or it was recorded on a different layout or rate.
func (g *racingGame) loadGhost() *vehicle3d.Ghost {
	data, ok := g.store.GetItem(ghostKey)
	if !ok {
		return nil
	}
	ghost, err := parseGhostForTrack([]byte(data), trackID(g.track), stepRate)
	if err != nil {
		g.ghostReadOnly = true
		g.errText.Set(err.Error())
		return nil
	}
	return ghost
}

func parseGhostForTrack(data []byte, track string, rate int) (*vehicle3d.Ghost, error) {
	ghost, err := vehicle3d.ParseGhost(data)
	if err != nil {
		return nil, fmt.Errorf("The saved best lap could not be opened: %v", err)
	}
	if ghost.Name != track || ghost.Rate != rate {
		return nil, fmt.Errorf("The saved best lap belongs to another track or build")
	}
	return ghost, nil
}

// saveGhost keeps a new best lap for the next race and the next launch.
func (g *racingGame) saveGhost(ghost *vehicle3d.Ghost) {
	if !ghostSaveAllowed(g.ghostReadOnly) {
		return
	}
	data, err := vehicle3d.EncodeGhost(ghost)
	if err == nil {
		err = g.store.SetItem(ghostKey, string(data))
	}
	if err != nil {
		g.errText.Set(fmt.Sprintf("Could not save the best lap: %v", err))
	}
}

func ghostSaveAllowed(readOnly bool) bool { return !readOnly }

// restart lines the cars up on the grid for a new race, keeping the best lap's ghost.
func (g *racingGame) restart() error {
	ghost := g.loadGhost()
	if g.race != nil && g.race.Ghost() != nil {
		ghost = g.race.Ghost()
	}
	race, err := newRace(g.track, g.cfg, ghost)
	if err != nil {
		return err
	}
	race.onBestLap = g.saveGhost
	g.race = race
	g.lastCountdown = race.Countdown()
	g.lastLap = race.Lap()
	g.lastPhase = race.phase
	g.snapCamera()
	g.actions.Reset()
	g.touch.Reset()
	g.touch.Wake()
	g.grace = 0
	g.paused.Set(false)
	g.over.Set(false)
	g.syncHUD()
	return nil
}

// setupGPU creates the renderer's GPU resources on dev, reporting a failure on screen.
func (g *racingGame) setupGPU(cx *core.Scope, dev *gpu.Device) {
	if err := g.renderer.setup(cx, dev, len(g.race.cars)); err != nil {
		g.errText.Set(fmt.Sprintf("Could not set up 3D drawing: %v", err))
	}
}

// update runs one fixed step: the input, the race, the camera and the HUD.
func (g *racingGame) update(dt time.Duration) {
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
		case g.actions.JustPressed(actionSettings):
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case g.actions.JustPressed("throttle"), g.actions.JustPressed("confirm"), g.actions.JustPressed(actionPause):
			g.completeFirstLaunch()
		}
		return
	}
	g.captions.Update(dt)
	g.actions.Step()
	g.touch.Update(dt)
	waiting := g.actions.PausedByControllerLoss()
	if waiting && !g.lossPaused && g.race.phase != phaseFinished {
		g.lossPaused = true
		g.setPaused(true)
	}
	if !waiting {
		g.lossPaused = false
	}
	if g.race.phase == phaseFinished && g.actions.JustPressed("confirm") {
		g.again()
		return
	}
	if g.paused.GetUntracked() {
		if g.actions.JustPressed(actionSettings) {
			g.openSettings()
			return
		}
		if g.actions.JustPressed(actionPause) {
			g.setPaused(false)
		}
		return
	}
	if g.actions.JustPressed(actionSettings) {
		g.openSettings()
		return
	}
	if g.actions.JustPressed(actionPause) && g.race.phase != phaseFinished {
		g.setPaused(true)
		return
	}
	if g.grace > 0 {
		// Resuming holds the car's controls still for a moment, so a throttle or steering input still held from before the pause does not lurch it.
		g.grace--
		g.race.Step(vehicle3d.Input{}, false)
		g.followCamera(g.cameraSmooth())
		g.syncHUD()
		return
	}
	respawn := g.actions.JustPressed("respawn")
	g.race.Step(g.controls.Read(g.actions), respawn)
	if respawn {
		g.captions.ShowSFX("Track reset", captionTime)
	}
	if n := g.race.Countdown(); n > 0 && n != g.lastCountdown {
		g.lastCountdown = n
		g.captions.ShowSFX("Countdown beep", captionTime)
	}
	if g.race.phase != g.lastPhase {
		g.lastPhase = g.race.phase
		switch g.race.phase {
		case phaseRacing:
			g.captions.ShowSFX("Race start horn", captionTime)
		case phaseFinished:
			g.captions.ShowSFX("Checkered flag", captionTime)
		}
	}
	if lap := g.race.Lap(); lap > g.lastLap {
		g.lastLap = lap
		g.captions.ShowSFX("Lap chime", captionTime)
	}
	g.followCamera(g.cameraSmooth())
	g.syncHUD()
}

// setPaused pauses or resumes the race and its clock, resetting the devices so nothing held on the menu reaches the car.
func (g *racingGame) setPaused(paused bool) {
	if paused && g.race.phase == phaseFinished {
		return
	}
	if g.paused.GetUntracked() == paused {
		return
	}
	g.paused.Set(paused)
	g.actions.Reset()
	g.touch.Reset()
	if paused {
		return
	}
	g.grace = resumeGraceSteps
	g.touch.Wake()
}

// pauseFromLeave pauses a race in progress when the app leaves the foreground, so returning shows the pause menu instead of gameplay already running.
func (g *racingGame) pauseFromLeave() {
	if g.firstLaunchOpen.GetUntracked() || g.settingsOpen.GetUntracked() {
		return
	}
	if g.race != nil && g.race.phase != phaseFinished {
		g.setPaused(true)
	}
}

// again starts the next race from the results screen or pause menu.
func (g *racingGame) again() {
	if err := g.restart(); err != nil {
		g.paused.Set(false)
		g.errText.Set(fmt.Sprintf("Could not restart the race: %v", err))
	}
}

// followCamera moves the chase camera smooth of the way toward its place behind and above the player's car.
func (g *racingGame) followCamera(smooth float32) {
	g.prevCam = g.cam
	pos := fromPhys(g.race.player.v.Body.Pos)
	fwd := flat(fromPhys(g.race.player.v.Forward())).Norm()
	want := pos.Sub(fwd.Scale(8)).Add(math3d.Vec3{Y: 3.4})
	g.cam.Pos = g.cam.Pos.Lerp(want, smooth)
	g.cam.LookAt(pos.Add(fwd.Scale(4)).Add(math3d.Vec3{Y: 1}), math3d.Vec3Up())
}

// snapCamera puts the chase camera straight in its place, as at the start of a race.
func (g *racingGame) snapCamera() {
	g.cam = *scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 500)
	g.followCamera(1)
	g.prevCam = g.cam
}

// syncHUD copies the race's state into the HUD's signals, which only redraw what changed.
func (g *racingGame) syncHUD() {
	r := g.race
	g.lap.Set(fmt.Sprintf("Lap %d/%d", r.Lap(), r.track.Laps))
	g.place.Set(fmt.Sprintf("Position %d/%d", r.Place(), len(r.cars)))
	// The lap clock shows tenths, so its text changes ten times a second rather than every step.
	g.lapTime.Set(formatSteps(r.LapSteps() / (stepRate / 10) * (stepRate / 10)))
	if gh := r.Ghost(); gh != nil {
		g.best.Set("Best " + formatSteps(gh.LapSteps))
	} else {
		g.best.Set("Best --:--.--")
	}
	switch n := r.Countdown(); {
	case n > 0:
		g.countdown.Set(fmt.Sprint(n))
	case r.phase == phaseRacing && r.race.Step() < stepRate:
		g.countdown.Set("GO!")
	default:
		g.countdown.Set("")
	}
	g.over.Set(r.phase == phaseFinished)
}

// hudView is the panel of lap, position and times at the top left, and the Pause button at the top right.
func (g *racingGame) hudView() core.Node {
	text := func(id string, s *core.Signal[string], size core.Points, color uint32) core.Node {
		return core.Text{TestID: id, ContentFunc: s.Get, Style: core.Style{Color: core.RGB(color), FontSize: size, FontWeight: core.FontWeightBold}}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Direction:      core.Row,
			JustifyContent: core.JustifySpaceBetween,
			AlignItems:     core.AlignStart,
			Padding:        core.All(16),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style:         core.Style{Background: core.RGBA(0x0f172a, 0.75), CornerRadius: 10, Padding: core.Symmetric(8, 14), Gap: 2},
				Children: []core.Node{
					text("lap", g.lap, 20, 0xf8fafc),
					text("place", g.place, 16, 0xfacc15),
					text("lap-time", g.lapTime, 16, 0xe2e8f0),
					text("best-lap", g.best, 13, 0x7dd3fc),
					core.Text{TestID: "error", ContentFunc: g.errText.Get, Style: core.Style{Color: core.RGB(0xfca5a5), FontSize: 12}},
				},
			},
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					base.Button{
						TestID:  "title-settings",
						Label:   "Settings",
						OnPress: func(core.PressEvent) { g.openSettings() },
						Style:   core.Style{Background: core.RGBA(0x0f172a, 0.85), CornerRadius: 10, Padding: core.Symmetric(8, 14), Active: &core.Style{Opacity: core.Alpha(0.8)}},
						Children: []core.Node{
							core.Text{Content: "Settings", Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 15, FontWeight: core.FontWeightBold}},
						},
					},
					base.Button{
						TestID:   "pause-button",
						Label:    "Pause",
						OnPress:  func(core.PressEvent) { g.setPaused(true) },
						Disabled: func() bool { return g.over.Get() },
						Style:    core.Style{Background: core.RGB(0x0284c7), CornerRadius: 10, Padding: core.Symmetric(8, 16), Active: &core.Style{Opacity: core.Alpha(0.8)}},
						Children: []core.Node{
							core.Text{Content: "Pause", Style: core.Style{Color: core.RGB(0xffffff), FontSize: 15, FontWeight: core.FontWeightBold}},
						},
					},
				},
			},
		},
	}
}

// pauseView is the pause menu over the frozen race: Resume, Settings or start the race again.
func (g *racingGame) pauseView() core.Node {
	return core.Show{When: func() bool { return g.paused.Get() && !g.settingsOpen.Get() }, Then: func(*core.Scope) core.Node {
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
			Style:  fill(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x020617, 0.55), Padding: core.All(24)}),
			Children: []core.Node{
				core.View{
					Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(20, 28), CornerRadius: 14, Background: core.RGBA(0x0f172a, 0.92)},
					Children: []core.Node{
						core.Text{TestID: "pause-title", Content: "Paused", Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 28, FontWeight: core.FontWeightBold}},
						button("resume", "Resume", func() { g.setPaused(false) }),
						button("pause-settings", "Settings", g.openSettings),
						button("restart", "Restart", g.again),
						button("open-about", "About", func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
					},
				},
			},
		}
	}}
}

// countdownView is the big countdown in the middle of the screen.
func (g *racingGame) countdownView() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         fill(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
		Children: []core.Node{
			core.Text{TestID: "countdown", ContentFunc: g.countdown.Get, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 72, FontWeight: core.FontWeightBold}},
		},
	}
}

// resultsView is the results screen, shown once the race is over: the outcome, every car's place and times, and a button to race again.
func (g *racingGame) resultsView() core.Node {
	return core.Show{
		When: g.over.Get,
		Then: func(*core.Scope) core.Node {
			r := g.race
			title, color := "You win!", uint32(0x4ade80)
			if !r.Won() {
				title, color = "You lose", uint32(0xf87171)
			}
			rows := []core.Node{
				core.Text{TestID: "result-title", Content: title, Style: core.Style{Color: core.RGB(color), FontSize: 34, FontWeight: core.FontWeightBold}},
				core.Text{Content: r.track.Name, Style: core.Style{Color: core.RGB(0x94a3b8), FontSize: 14}},
			}
			for _, res := range r.Results() {
				time := "did not finish"
				if res.Finished {
					time = formatSteps(res.Steps)
				}
				best := "--:--.--"
				if res.BestLap > 0 {
					best = formatSteps(res.BestLap)
				}
				line := fmt.Sprintf("%d. %s   %s   best lap %s", res.Place, res.Name, time, best)
				weight := core.FontWeightNormal
				if res.Player {
					weight = core.FontWeightBold
				}
				rows = append(rows, core.Text{TestID: fmt.Sprintf("result-%d", res.Place), Content: line, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 16, FontWeight: weight}})
			}
			rows = append(rows, base.Button{
				Label:   "Race again",
				OnPress: func(core.PressEvent) { g.again() },
				Style:   core.Style{Background: core.RGB(0x0284c7), CornerRadius: 10, Padding: core.Symmetric(10, 18), Margin: core.Edges{Top: 10}, Active: &core.Style{Opacity: core.Alpha(0.8)}},
				Children: []core.Node{
					core.Text{Content: "Race again", Style: core.Style{Color: core.RGB(0xffffff), FontSize: 16, FontWeight: core.FontWeightBold}},
				},
			})
			return core.View{
				Style: fill(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x020617, 0.45)}),
				Children: []core.Node{
					core.View{
						TestID:   "results",
						Style:    core.Style{Background: core.RGBA(0x0f172a, 0.92), CornerRadius: 14, Padding: core.All(24), Gap: 6, AlignItems: core.AlignCenter},
						Children: rows,
					},
				},
			}
		},
	}
}

// touchLayer is the full-screen layer under the HUD that takes touches for the on-screen controls and draws them inside the safe area.
func (g *racingGame) touchLayer() core.Node {
	v := core.View{
		TestID: "touch-controls",
		Style:  fill(core.Style{}),
		OnLayout: func(b core.Bounds) {
			g.touch.Resize(b.Size, core.Untracked(g.cx, g.env.SafeArea))
		},
		Children: []core.Node{
			core.Canvas{
				Style: fill(core.Style{}),
				Draw: func(d *core.Drawing, size core.Size) {
					_ = g.padTick.Get()
					g.touch.Resize(size, g.env.SafeArea())
					if !g.over.Get() {
						g.touch.Draw(d)
					}
				},
			},
		},
	}
	g.actions.Attach(&v)
	// After actions, so a touch shows the on-screen controls before they hear it.
	g.touch.Attach(&v)
	return v
}

// fill is style s stretched over its parent.
func fill(s core.Style) core.Style {
	s.Position = core.Absolute
	s.Top, s.Right, s.Bottom, s.Left = core.Pt(0), core.Pt(0), core.Pt(0), core.Pt(0)
	return s
}
