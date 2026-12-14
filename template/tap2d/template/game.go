package main

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/assets"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/l10n"
	"github.com/nsgo-dev/game/pkg/online/liveops"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

const (
	actionTap           = "tap"
	actionPause         = "pause"
	actionSettings      = "settings"
	captionTime         = 2 * time.Second
	bestKey             = "best"
	bestPrefix          = "tap2d"
	adPlacementContinue = "continue"
	adPlacementRetry    = "retry"
	// firstFrameBackground is the color behind the arena, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
	firstFrameBackground = 0x111827
)

type bestScore struct {
	Best int `json:"best"`
}

// tapOptions configures optional platform hooks such as a liveops.AdHost for rewarded continues and frequency-capped interstitials. Leaving them empty keeps the template self-contained with no-op ad hooks.
type tapOptions struct {
	adHost   liveops.AdHost
	adConfig *liveops.AdsConfig
	adNow    func() time.Time
	onHaptic func(core.Haptic)
	onReady  func(*tapGame)
}

type tapGame struct {
	cx                *core.Scope
	run               *run
	actions           *input.Actions
	haptics           *input.Haptics
	store             *save.Store
	quality           *quality.Selector
	ads               *liveops.Ads
	loop              *gameloop.Loop
	adShowing         bool
	touching          bool
	suppressNextPress bool
	wasOver           bool
	score             *core.Signal[int]
	best              *core.Signal[int]
	gameOver          *core.Signal[bool]
	canContinue       *core.Signal[bool]
	frame             *core.Signal[uint64]
	paused            *core.Signal[bool]
	locale            *core.Signal[string]
	canvasScale       *core.Signal[float32]
	canvasSampling    *core.Signal[core.ImageSampling]
	saveNotice        *core.Signal[saveNotice]
	creditsView       *core.Signal[gameui.CreditsOverlayView]
	settingsStore     *save.DefaultSettingsStore
	settingsMenu      *gameui.SettingsMenu
	firstLaunch       *gameui.FirstLaunchSettings
	assist            *a11y.Assist
	captions          *a11y.CaptionTrack
	video             *screen.Video
	firstLaunchOpen   *core.Signal[bool]
	settingsOpen      *core.Signal[bool]
	settingsTick      *core.Signal[uint64]
}

func (g *tapGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

func Root(cx *core.Scope) core.Node {
	return newTapRoot(cx, tapOptions{})
}

func root(cx *core.Scope, readyFn func(*tapGame)) core.Node {
	return newTapRoot(cx, tapOptions{onReady: readyFn})
}

func newTapRoot(cx *core.Scope, opts tapOptions) core.Node {
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationPortrait)
	mgr := assets.NewManager(cx)
	mgr.Group("gameplay").AddCustom("difficulty", difficultyURI, func(data []byte) (any, error) {
		return parseDifficulty(data)
	}, nil)
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	haptics := input.NewHaptics(cx)
	if opts.onHaptic != nil {
		haptics.OnHaptic = opts.onHaptic
	}
	actions := input.NewActions()
	locale := l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"})
	g := &tapGame{
		cx:             cx,
		run:            newRun(defaultDifficulty()),
		actions:        actions,
		haptics:        haptics,
		store:          save.NewStorageStore(cx.Storage(), bestPrefix, save.WithVersion(1)),
		quality:        qual,
		score:          core.NewSignal(cx, 0),
		best:           core.NewSignal(cx, 0),
		gameOver:       core.NewSignal(cx, false),
		canContinue:    core.NewSignal(cx, false),
		frame:          core.NewSignal(cx, uint64(0)),
		paused:         core.NewSignal(cx, false),
		locale:         core.NewSignal(cx, locale),
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qualityview.CanvasSampling(qual)),
		saveNotice:     core.NewSignal(cx, saveNotice{}),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	if opts.adHost != nil {
		g.ads = liveops.NewAds(liveops.AdsOptions{
			Host:    opts.adHost,
			Config:  opts.adConfig,
			Now:     opts.adNow,
			Actions: g.actions,
			Hooks: liveops.BreakHooks{
				Pause:  g.pauseForAd,
				Resume: g.resumeFromAd,
			},
		})
	}
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		g.canvasScale.Set(scale)
		g.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}
	g.loadBest()
	Project.BindInput(g.actions)
	g.loop = &gameloop.Loop{Rate: 60, Update: g.update, FrameTime: func(dt time.Duration) { g.quality.Observe(dt) }, Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) }}
	g.initSettings(cx)
	if opts.onReady != nil {
		opts.onReady(g)
	}
	ready := core.NewSignal(cx, false)
	loadingTitle := noticeStrings.T(locale, "loading.title")
	return core.View{Style: core.Style{FlexGrow: 1, Background: core.RGB(firstFrameBackground)}, Children: []core.Node{
		core.Show{
			When: ready.Get,
			Then: func(playScope *core.Scope) core.Node {
				g.actions.WatchKeys(playScope)
				g.actions.WatchGamepads(playScope)
				g.watchSettingsKeys(playScope)
				g.loop.Run(playScope)
				return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
					core.Show{
						When: func() bool { return g.saveNotice.Get().diagnostic.Code != "" },
						Then: g.saveNoticeView,
					},
					g.arenaView(playScope),
				}}
			},
			Else: func(*core.Scope) core.Node {
				return assets.LoadingScreen{
					Manager: mgr,
					Group:   "gameplay",
					Title:   loadingTitle,
					TestID:  "loading-screen",
					Style:   core.Style{Background: core.RGB(firstFrameBackground)},
					OnReady: func() {
						if v, ok := mgr.Get("difficulty"); ok {
							if d, ok := v.(difficulty); ok {
								g.run = newRun(d)
							}
						}
						ready.Set(true)
					},
				}
			},
		},
	}}
}

func (g *tapGame) arenaView(cx *core.Scope) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{
		core.View{
			TestID:  "arena",
			NoFocus: true,
			Style:   core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
			OnTouch: func(ev core.TouchEvent) {
				switch ev.Phase {
				case core.TouchStart:
					g.touching = true
					g.suppressNextPress = true
					g.tap()
				case core.TouchEnd, core.TouchCancel:
					g.touching = false
					if ev.Phase == core.TouchCancel {
						g.suppressNextPress = false
					}
				}
			},
			OnMouseDown: func(ev core.MouseButtonEvent) {
				if ev.Button == core.MouseButtonLeft && !g.touching {
					g.suppressNextPress = true
					g.tap()
				}
			},
			OnMouseLeave: func(core.MouseEvent) {
				g.suppressNextPress = false
			},
			Children: []core.Node{
				core.Canvas{
					TestID:              "game-canvas",
					Label:               "Tap arena",
					ResolutionScaleFunc: g.canvasScale.Get,
					SamplingFunc:        g.canvasSampling.Get,
					Style:               core.Style{Width: core.Pct(100), Height: core.Pct(100)},
					OnPress: func(ev core.PressEvent) {
						if g.suppressNextPress {
							g.suppressNextPress = false
							return
						}
						if !ev.Keyboard {
							g.tap()
						}
					},
					Draw: func(d *core.Drawing, size core.Size) { g.draw(d, size) },
				},
			},
		},
		g.hudView(),
		core.Show{
			When: g.gameOver.Get,
			Then: g.gameOverView,
		},
		g.captionsView(cx),
		g.pauseMenu(),
		g.settingsView(),
		gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
			View:     g.creditsView.Get,
			OnChange: g.creditsView.Set,
			Credits:  g.appCredits(),
		}),
		core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
	}}
}

func (g *tapGame) hudView() core.Node {
	btn := func(id, label string, bg core.Color, onPress func()) core.Node {
		return base.Button{
			TestID: id,
			OnPress: func(ev core.PressEvent) {
				if ev.Keyboard {
					g.actions.Reset()
				}
				onPress()
			},
			Label:    label,
			Style:    core.Style{Background: bg, CornerRadius: 10, Padding: core.Symmetric(10, 12)},
			Children: []core.Node{core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontWeight: core.FontWeightBold}}},
		}
	}
	return core.Show{
		When: func() bool { return !g.firstLaunchOpen.Get() },
		Then: func(*core.Scope) core.Node {
			return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, Padding: core.All(16), PaddingEnv: core.EnvAll(core.EnvSafeArea)}, Children: []core.Node{
				core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{Background: core.RGBA(0x1f2937, .9), CornerRadius: 10, Padding: core.Symmetric(8, 14)}, Children: []core.Node{
					core.Text{TestID: "score", ContentFunc: func() string { return fmt.Sprintf("Score: %d", g.score.Get()) }, Style: core.Style{Color: core.RGB(0xf9fafb), FontSize: 18, FontWeight: core.FontWeightBold}},
					core.Text{ContentFunc: func() string { return fmt.Sprintf("Best: %d", g.best.Get()) }, Style: core.Style{Color: core.RGB(0x9ca3af), FontSize: 12}},
				}},
				core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: []core.Node{
					btn("pause-button", "Pause", core.RGBA(0x374151, .9), func() { g.setPaused(true) }),
					btn("title-settings", "Settings", core.RGBA(0x374151, .9), g.openSettings),
					btn("open-about", "About", core.RGBA(0x374151, .9), func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
					core.Show{
						When: func() bool { return !g.gameOver.Get() },
						Then: func(*core.Scope) core.Node {
							return btn("hud-retry", "Retry", core.RGBA(0x2563eb, .9), g.requestRetry)
						},
					},
				}},
			}}
		},
	}
}

func (g *tapGame) pauseMenu() core.Node {
	btn := func(id, label string, bg core.Color, onPress func()) core.Node {
		return base.Button{TestID: id, Label: label, OnPress: func(core.PressEvent) { onPress() }, Style: core.Style{Background: bg, CornerRadius: 10, Padding: core.Symmetric(10, 20)}, Children: []core.Node{core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 15, FontWeight: core.FontWeightBold}}}}
	}
	return core.Show{
		When: g.paused.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{TestID: "pause-menu", Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(firstFrameBackground, .72)}, Children: []core.Node{
				core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, Padding: core.All(24), CornerRadius: 14, Background: core.RGBA(0x1f2937, .96)}, Children: []core.Node{
					core.Text{Content: "Paused", Style: core.Style{Color: core.RGB(0xf9fafb), FontSize: 24, FontWeight: core.FontWeightBold}},
					btn("resume-button", "Resume", core.RGB(0x2563eb), func() { g.setPaused(false) }),
					btn("pause-settings", "Settings", core.RGB(0x374151), g.openSettings),
					btn("pause-retry", "Retry", core.RGB(0x374151), func() { g.setPaused(false); g.requestRetry() }),
				}},
			}}
		},
	}
}

func (g *tapGame) gameOverView(cx *core.Scope) core.Node {
	locale := l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"})
	text := func(key string, args ...l10n.Arg) string { return noticeStrings.T(locale, key, args...) }
	actionButton := func(id, key string, bg core.Color, onPress func()) core.Node {
		label := text(key)
		return base.Button{
			TestID: id,
			Label:  label,
			OnPress: func(ev core.PressEvent) {
				if ev.Keyboard {
					g.actions.Reset()
				}
				onPress()
			},
			Style: core.Style{Background: bg, CornerRadius: 10, Padding: core.Symmetric(10, 18), Active: &core.Style{Opacity: core.Alpha(0.8)}},
			Children: []core.Node{
				core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 15, FontWeight: core.FontWeightBold}},
			},
		}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Bottom:     core.Pt(24),
			Padding:    core.Symmetric(0, 16),
			PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea},
			AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.View{
				TestID: "game-over",
				Style: core.Style{
					Background:   core.RGBA(0x1f2937, .95),
					CornerRadius: 14,
					Padding:      core.Symmetric(14, 20),
					Gap:          10,
					AlignItems:   core.AlignCenter,
				},
				Children: []core.Node{
					core.Text{TestID: "gameover-title", Content: text("gameover.title"), Style: core.Style{Color: core.RGB(0xf9fafb), FontSize: 20, FontWeight: core.FontWeightBold}},
					core.Text{
						TestID: "gameover-summary",
						ContentFunc: func() string {
							return text("gameover.summary", l10n.Param("score", g.score.Get()), l10n.Param("best", g.best.Get()))
						},
						Style: core.Style{Color: core.RGB(0xd1d5db), FontSize: 14},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 10},
						Children: []core.Node{
							actionButton("gameover-retry", "gameover.retry", core.RGB(0x2563eb), g.requestRetry),
							core.Show{
								When: func() bool { return g.ads != nil && g.canContinue.Get() },
								Then: func(*core.Scope) core.Node {
									return actionButton("gameover-continue", "gameover.continue", core.RGB(0x059669), g.requestContinue)
								},
							},
						},
					},
				},
			},
		},
	}
}

func (g *tapGame) pauseForAd() {
	g.touching = false
	if g.loop != nil {
		g.loop.Paused = true
	}
	g.haptics.SetPaused(true)
}

func (g *tapGame) resumeFromAd() {
	g.haptics.SetPaused(false)
	if g.loop != nil {
		g.loop.Paused = false
	}
}

func (g *tapGame) loadBest() {
	var s bestScore
	err := g.store.LoadChecked(bestKey, &s, func() error {
		if s.Best < 0 {
			return fmt.Errorf("best score %d is below zero: %w", s.Best, save.ErrCorrupt)
		}
		return nil
	})
	if err == nil {
		g.best.Set(s.Best)
	} else if !errors.Is(err, save.ErrNotFound) {
		g.saveNotice.Set(bestNotice(err, true))
	}
}

func (g *tapGame) saveBest() {
	if g.store == nil || g.saveNotice.Get().blocked {
		return
	}
	g.saveNotice.Set(bestNotice(g.store.Save(bestKey, bestScore{Best: g.best.Get()}), false))
}

func (g *tapGame) setPaused(paused bool) {
	if g.paused.GetUntracked() == paused {
		return
	}
	g.actions.Reset()
	g.paused.Set(paused)
}

// tap scores a tap, or starts the next run once the current one is over, so a player on touch, mouse, keyboard or gamepad can retry immediately.
func (g *tapGame) tap() {
	if g.adShowing || g.firstLaunchOpen.GetUntracked() || g.settingsOpen.GetUntracked() || g.paused.GetUntracked() {
		return
	}
	if g.run.GameOver {
		g.requestRetry()
		return
	}
	if g.run.Tap() {
		g.haptics.Light()
		g.score.Set(g.run.Score)
		g.captions.ShowSFX("Dash chime", captionTime)
		if g.run.Score > g.best.Get() {
			g.best.Set(g.run.Score)
			g.saveBest()
		}
	}
}

// requestContinue asks liveops.Ads for a rewarded continue when an ad host is attached, and is a no-op otherwise.
func (g *tapGame) requestContinue() {
	if g.ads == nil || g.adShowing || !g.run.CanContinue() {
		return
	}
	g.adShowing = true
	_ = g.ads.ShowRewarded(adPlacementContinue, func(show liveops.AdShow) {
		g.adShowing = false
		if show.Result == liveops.AdRewarded {
			g.applyContinue()
		}
	})
}

func (g *tapGame) applyContinue() {
	if !g.run.Continue() {
		return
	}
	g.wasOver = false
	g.gameOver.Set(false)
	g.canContinue.Set(false)
	g.haptics.Success()
}

// requestRetry resets the run immediately, or shows a frequency-capped interstitial first when retrying from game over with an ad host attached.
func (g *tapGame) requestRetry() {
	if g.adShowing {
		return
	}
	if g.ads != nil && g.run.GameOver {
		g.adShowing = true
		_ = g.ads.ShowInterstitial(adPlacementRetry, func(liveops.AdShow) {
			g.adShowing = false
			g.reset()
		})
		return
	}
	g.reset()
}

func (g *tapGame) reset() {
	g.run.Reset()
	g.wasOver = false
	g.score.Set(0)
	g.gameOver.Set(false)
	g.canContinue.Set(false)
}

func (g *tapGame) update(dt time.Duration) {
	g.haptics.Update(dt)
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
	g.run.Step(g.assist.ScaleDT(dt))
	if g.run.GameOver && !g.wasOver {
		g.wasOver = true
		g.gameOver.Set(true)
		g.canContinue.Set(g.run.CanContinue())
		g.haptics.Error()
		g.captions.ShowSFX("Obstacle crash", captionTime)
	}
	g.captions.Update(dt)
	g.score.Set(g.run.Score)
}

func (g *tapGame) draw(d *core.Drawing, size core.Size) {
	_ = g.frame.Get()
	w, h := float32(size.Width), float32(size.Height)
	d.SetFillColor(core.RGB(0x111827)).FillRect(0, 0, w, h)
	lane := h * .68
	d.SetFillColor(core.RGB(0x374151)).FillRect(w*.08, lane, w*.84, 4)
	if g.run.GameOver {
		d.SetFillColor(core.RGBA(0xef4444, .9)).FillRect(w*.25, lane-8, w*.5, 16)
		return
	}
	d.SetFillColor(core.RGB(0x60a5fa)).FillRect(float32(g.run.PlayerX)*w, lane-18, 18, 18)
	for _, o := range g.run.Obstacles {
		d.SetFillColor(core.RGB(0xf59e0b)).FillRect(float32(o.X)*w, lane-26, float32(o.Width)*w, 26)
	}
}
