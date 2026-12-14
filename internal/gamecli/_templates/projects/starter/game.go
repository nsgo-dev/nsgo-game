package main

import (
	"cmp"
	"embed"
	"image"
	"image/color"
	"math"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/l10n"
	"github.com/nsgo-dev/game/pkg/mcp"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/game/pkg/sprite"
	"github.com/nsgo-dev/game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

const (
	actionTap      = "tap"
	actionPause    = "pause"
	actionSettings = "settings"
	captionTime    = 2 * time.Second
)

// The starter keeps player-facing interface text in versioned YAML so a new
// project can add translations without changing its game logic.
var (
	//go:embed strings/en.yaml strings/zh-Hans.yaml
	starterStrings embed.FS
	starterCatalog = loadStarterCatalog()
)

const (
	spriteSize  = 48
	gridSpacing = 48
	initialVX   = 180
	initialVY   = 140
	spinSpeed   = 1.2
	// firstFrameBackground is the color behind the game's first frame, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
	firstFrameBackground = 0x0f172a
)

// Root is the game's root NSGo component: a full-screen Canvas driven by a
// fixed-step gameloop.Loop, with a native HUD layered on top.
func Root(cx *core.Scope) core.Node { return root(cx, nil) }

func root(cx *core.Scope, ready func(*starterGame)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	score := core.NewSignal(cx, 0)
	frame := core.NewSignal(cx, uint64(0))
	creditsView := core.NewSignal(cx, gameui.CreditsOverlayNone)
	g := newStarterGame(score)
	g.cx = cx
	g.frame = frame
	g.paused = core.NewSignal(cx, false)
	g.locale = core.NewSignal(cx, starterLocale(cx.Env().Locale()))
	g.actions = input.NewActions()
	Project.BindInput(g.actions)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.actions.WatchLifecycle(cx)

	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	g.quality = qual
	canvasScale := core.NewSignal(cx, qual.CanvasScale())
	canvasSampling := core.NewSignal(cx, qualityview.CanvasSampling(qual))
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		canvasScale.Set(scale)
		canvasSampling.Set(qualityview.ImageSampling(sampling))
	}

	g.loop = &gameloop.Loop{
		Rate:      60,
		Update:    g.stepLoop,
		FrameTime: func(dt time.Duration) { qual.Observe(dt) },
		Draw: func(alpha float64) {
			g.alpha = alpha
			frame.Update(func(n uint64) uint64 { return n + 1 })
		},
	}
	g.initSettings(cx)
	// The development overlay and console: F3 toggles them, the wrapped loop adds pause, step and time scale keys, and speed and reset show how to add your own tunable and command. Release builds compile it out.
	console := gamedebug.NewConsole()
	console.RegisterFloat("speed", 0.25, 4, &g.speed)
	console.RegisterCommand("reset", "reset the orb to the centre", func([]string) (string, error) {
		g.reset()
		return "reset", nil
	})
	debug := gamedebug.New(gamedebug.Options{Console: console})
	debug.WrapLoop(g.loop)
	g.loop.Run(cx)
	if ready != nil {
		ready(g)
	}

	return core.View{
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			Background: core.RGB(firstFrameBackground),
		},
		Children: []core.Node{
			core.Canvas{
				TestID:              "game-canvas",
				Label:               "Game arena",
				ResolutionScaleFunc: canvasScale.Get,
				SamplingFunc:        canvasSampling.Get,
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(0),
					Right:    core.Pt(0),
					Bottom:   core.Pt(0),
					Left:     core.Pt(0),
				},
				OnPress: func(core.PressEvent) { g.tap() },
				Draw: func(d *core.Drawing, size core.Size) {
					_ = frame.Get()
					g.draw(d, size)
				},
			},
			g.hudOverlay(func() { creditsView.Set(gameui.CreditsOverlayAbout) }),
			g.captionsView(cx),
			g.pauseMenu(),
			g.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     creditsView.Get,
				OnChange: creditsView.Set,
				Credits:  starterCredits(),
			}),
			g.firstLaunch.View(cx),
			debug.View(cx),
		},
	}
}

func starterCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

func (g *starterGame) t(key string, args ...l10n.Arg) string {
	loc := "en"
	if g.locale != nil {
		loc = g.locale.Get()
	}
	return starterCatalog.T(loc, key, args...)
}

// hudOverlay renders native NSGo controls above the Canvas while letting taps
// outside the controls pass through to the arena.
func (g *starterGame) hudOverlay(onAbout func()) core.Node {
	hudBtn := func(id, key string, bg core.Color, onPress func()) core.Node {
		return base.Button{
			TestID:    id,
			OnPress:   func(core.PressEvent) { onPress() },
			LabelFunc: func() string { return g.t(key) },
			Style: core.Style{
				Background:   bg,
				CornerRadius: 10,
				Padding:      core.Symmetric(8, 10),
				Active:       &core.Style{Opacity: core.Alpha(0.8)},
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return g.t(key) },
					Style: core.Style{
						Color:      core.RGB(0xffffff),
						FontSize:   13,
						FontWeight: core.FontWeightBold,
					},
				},
			},
		}
	}
	return core.Show{
		When: func() bool { return !g.firstLaunchOpen.Get() },
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					Direction:      core.Row,
					JustifyContent: core.JustifySpaceBetween,
					AlignItems:     core.AlignCenter,
					Gap:            8,
					Padding:        core.All(12),
					PaddingEnv:     core.EnvAll(core.EnvSafeArea),
				},
				Children: []core.Node{
					core.View{
						PointerEvents: core.PointerEventsNone,
						Style: core.Style{
							FlexShrink:   core.Shrink(1),
							Background:   core.RGBA(0x1e293b, 0.85),
							CornerRadius: 10,
							Padding:      core.Symmetric(8, 12),
							Gap:          2,
						},
						Children: []core.Node{
							core.Text{
								TestID:      "score",
								ContentFunc: func() string { return g.t("score", l10n.Param("score", g.score.Get())) },
								Style: core.Style{
									Color:      core.RGB(0xf8fafc),
									FontSize:   16,
									FontWeight: core.FontWeightBold,
								},
							},
							core.Text{
								ContentFunc: func() string { return g.t("hint.reverse") },
								Style: core.Style{
									Color:    core.RGB(0x94a3b8),
									FontSize: 11,
								},
							},
						},
					},
					core.View{
						PointerEvents: core.PointerEventsBoxNone,
						Style:         core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							hudBtn("pause-button", "pause", core.RGBA(0x334155, 0.9), func() { g.setPaused(true) }),
							hudBtn("title-settings", "settings", core.RGBA(0x334155, 0.9), g.openSettings),
							hudBtn("open-about", "about", core.RGBA(0x334155, 0.9), onAbout),
							hudBtn("reset-button", "reset", core.RGBA(0x0284c7, 0.9), g.reset),
						},
					},
				},
			}
		},
	}
}

// pauseMenu overlays the arena while paused and lets the player resume, open settings or reset.
func (g *starterGame) pauseMenu() core.Node {
	btn := func(id, key string, bg core.Color, onPress func()) core.Node {
		return base.Button{
			TestID:    id,
			OnPress:   func(core.PressEvent) { onPress() },
			LabelFunc: func() string { return g.t(key) },
			Style: core.Style{
				Background:   bg,
				CornerRadius: 10,
				Padding:      core.Symmetric(10, 20),
				Active:       &core.Style{Opacity: core.Alpha(0.8)},
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return g.t(key) },
					Style: core.Style{
						Color:      core.RGB(0xffffff),
						FontSize:   15,
						FontWeight: core.FontWeightBold,
					},
				},
			},
		}
	}
	return core.Show{
		When: g.paused.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "pause-menu",
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Right:          core.Pt(0),
					Bottom:         core.Pt(0),
					Left:           core.Pt(0),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     core.RGBA(firstFrameBackground, 0.72),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							AlignItems:   core.AlignCenter,
							Gap:          12,
							Padding:      core.All(24),
							CornerRadius: 14,
							Background:   core.RGBA(0x1e293b, 0.95),
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return g.t("paused") },
								Style:       core.Style{Color: core.RGB(0xf8fafc), FontSize: 24, FontWeight: core.FontWeightBold},
							},
							btn("resume-button", "resume", core.RGB(0x0284c7), func() { g.setPaused(false) }),
							btn("pause-settings", "settings", core.RGB(0x334155), g.openSettings),
							btn("pause-reset", "reset", core.RGB(0x334155), func() { g.setPaused(false); g.reset() }),
						},
					},
				},
			}
		},
	}
}

type starterGame struct {
	width, height float32
	placed        bool

	prevX, prevY float32
	x, y         float32
	vx, vy       float32
	// speed scales movement and spin, the console's speed tunable.
	speed        float64
	prevRot, rot float32
	flipX        bool
	alpha        float64

	anim  sprite.Animation
	hero  sprite.Sprite
	batch *sprite.Batch
	score *core.Signal[int]

	cx              *core.Scope
	actions         *input.Actions
	loop            *gameloop.Loop
	quality         *quality.Selector
	frame           *core.Signal[uint64]
	paused          *core.Signal[bool]
	locale          *core.Signal[string]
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

func newStarterGame(score *core.Signal[int]) *starterGame {
	atlas := makeAtlas()
	anim := atlas.Animations["pulse"]
	hero := sprite.NewSprite(anim.Frame())
	hero.OriginX = spriteSize / 2
	hero.OriginY = spriteSize / 2

	g := &starterGame{
		vx:    initialVX,
		vy:    initialVY,
		speed: 1,
		anim:  anim,
		hero:  hero,
		score: score,
	}
	g.batch = &sprite.Batch{
		Atlas:   atlas,
		Sprites: []*sprite.Sprite{&g.hero},
	}
	return g
}

func (g *starterGame) resize(w, h float32) {
	if w <= 0 || h <= 0 {
		return
	}
	g.width, g.height = w, h
	if !g.placed {
		g.center()
		g.placed = true
		return
	}
	g.clamp()
}

func (g *starterGame) center() {
	g.x, g.y = g.width/2, g.height/2
	g.prevX, g.prevY = g.x, g.y
}

func (g *starterGame) clamp() {
	half := float32(spriteSize) / 2
	if g.width > spriteSize {
		g.x = clampf(g.x, half, g.width-half)
	}
	if g.height > spriteSize {
		g.y = clampf(g.y, half, g.height-half)
	}
}

func (g *starterGame) reset() {
	g.center()
	g.vx = initialVX
	g.vy = initialVY
	g.prevRot, g.rot = 0, 0
	g.flipX = false
	g.anim.Reset()
	g.hero.Frame = g.anim.Frame()
	if g.score != nil {
		g.score.Set(0)
	}
}

func (g *starterGame) setPaused(paused bool) {
	if g.paused == nil || g.paused.GetUntracked() == paused {
		return
	}
	if g.actions != nil {
		g.actions.Reset()
	}
	g.paused.Set(paused)
}

func (g *starterGame) tap() {
	if g.firstLaunchOpen != nil && g.firstLaunchOpen.GetUntracked() {
		return
	}
	if g.settingsOpen != nil && g.settingsOpen.GetUntracked() {
		return
	}
	if g.paused != nil && g.paused.GetUntracked() {
		return
	}
	g.vx = -g.vx
	g.flipX = g.vx < 0
	if g.score != nil {
		g.score.Update(func(n int) int { return n + 1 })
	}
	if g.captions != nil {
		g.captions.ShowSFX(g.t("caption.reverse"), captionTime)
	}
}

func (g *starterGame) stepLoop(dt time.Duration) {
	g.actions.Step()
	if g.settingsOpen.GetUntracked() {
		if g.settingsMenu.StepGamepad(g.actions.Gamepads()) {
			g.bumpSettings()
		}
		return
	}
	if g.firstLaunchOpen.GetUntracked() {
		switch {
		case g.actions.JustPressed(actionSettings):
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case g.actions.JustPressed(actionTap), g.actions.JustPressed(actionPause):
			g.completeFirstLaunch()
		}
		return
	}
	if g.actions.JustPressed(actionPause) {
		g.setPaused(!g.paused.GetUntracked())
		return
	}
	if g.paused.GetUntracked() {
		if g.actions.JustPressed(actionSettings) {
			g.openSettings()
		}
		return
	}
	if g.actions.JustPressed(actionSettings) {
		g.openSettings()
		return
	}
	if g.actions.JustPressed(actionTap) {
		g.tap()
	}
	g.captions.Update(dt)
	g.update(g.assist.ScaleDT(dt))
}

func (g *starterGame) update(dt time.Duration) {
	secs := float32(dt.Seconds())
	speed := float32(g.speed)
	g.prevX, g.prevY = g.x, g.y
	g.prevRot = g.rot

	g.x += g.vx * secs * speed
	g.y += g.vy * secs * speed
	if g.assist == nil || !g.assist.ReduceMotion() {
		g.rot += spinSpeed * secs * speed
	}

	half := float32(spriteSize) / 2
	if g.width > spriteSize {
		if g.x < half {
			g.x = half
			g.vx = absf(g.vx)
		} else if g.x > g.width-half {
			g.x = g.width - half
			g.vx = -absf(g.vx)
		}
	}
	if g.height > spriteSize {
		if g.y < half {
			g.y = half
			g.vy = absf(g.vy)
		} else if g.y > g.height-half {
			g.y = g.height - half
			g.vy = -absf(g.vy)
		}
	}

	g.flipX = g.vx < 0
	g.anim.Update(dt)
	g.hero.Frame = g.anim.Frame()
}

func (g *starterGame) draw(d *core.Drawing, size core.Size) {
	w, h := float32(size.Width), float32(size.Height)
	g.resize(w, h)

	// Arena background and subtle grid.
	d.SetFillColor(core.RGB(0x0f172a)).BeginPath().Rect(0, 0, w, h).Fill()
	d.SetStrokeColor(core.RGBA(0x94a3b8, 0.12)).SetLineWidth(1).BeginPath()
	for x := float32(gridSpacing); x < w; x += gridSpacing {
		d.MoveTo(x, 0).LineTo(x, h)
	}
	for y := float32(gridSpacing); y < h; y += gridSpacing {
		d.MoveTo(0, y).LineTo(w, y)
	}
	d.Stroke()

	// Interpolate between the last two fixed steps by alpha for smooth motion.
	a := float32(g.alpha)
	g.hero.X = lerpf(g.prevX, g.x, a)
	g.hero.Y = lerpf(g.prevY, g.y, a)
	g.hero.Rotation = lerpf(g.prevRot, g.rot, a)
	g.hero.FlipX = g.flipX
	g.batch.Draw(d)
}

// makeAtlas builds a two-frame procedural sprite sheet so the starter runs with
// no external image files. Replace it with sprite.LoadAtlas when you add art.
func makeAtlas() *sprite.Atlas {
	sheet := image.NewRGBA(image.Rect(0, 0, spriteSize*2, spriteSize))
	drawOrbFrame(sheet, 0, 0.38)
	drawOrbFrame(sheet, spriteSize, 0.50)

	f0 := sprite.Frame{Name: "orb_0", X: 0, Y: 0, W: spriteSize, H: spriteSize, Width: spriteSize, Height: spriteSize}
	f1 := sprite.Frame{Name: "orb_1", X: spriteSize, Y: 0, W: spriteSize, H: spriteSize, Width: spriteSize, Height: spriteSize}

	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: sheet},
		Frames: map[string]sprite.Frame{
			f0.Name: f0,
			f1.Name: f1,
		},
		Animations: map[string]sprite.Animation{
			"pulse": {
				Loop: true,
				Frames: []sprite.AnimationFrame{
					{Frame: f0, Duration: 280 * time.Millisecond},
					{Frame: f1, Duration: 280 * time.Millisecond},
				},
			},
		},
	}
}

func drawOrbFrame(dst *image.RGBA, offsetX int, coreRatio float64) {
	center := float64(spriteSize-1) / 2
	radius := float64(spriteSize)/2 - 2
	for y := range spriteSize {
		for x := range spriteSize {
			dx := float64(x) - center
			dy := float64(y) - center
			dist := math.Hypot(dx, dy)
			if dist > radius {
				continue
			}
			// Soft outer glow, cyan body, bright pulsing core, and directional eye dot so FlipX is visible.
			t := dist / radius
			var c color.NRGBA
			switch {
			case math.Hypot(dx-radius*0.28, dy+radius*0.18) < radius*0.16:
				c = color.NRGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 0xff}
			case t < coreRatio:
				c = color.NRGBA{R: 0xe0, G: 0xf2, B: 0xfe, A: 0xff}
			case t < 0.85:
				c = color.NRGBA{R: 0x38, G: 0xbd, B: 0xf8, A: 0xff}
			default:
				alpha := uint8(255 * (1 - (t-0.85)/0.15))
				c = color.NRGBA{R: 0x02, G: 0x84, B: 0xc7, A: alpha}
			}
			dst.Set(offsetX+x, y, c)
		}
	}
}

func lerpf(a, b, t float32) float32 { return a + (b-a)*t }

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func clampf(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
