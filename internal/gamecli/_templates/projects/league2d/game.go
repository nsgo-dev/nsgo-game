package main

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/placeholder"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

const (
	actionPress    = "press"
	actionPause    = "pause"
	actionSettings = "settings"
	captionTime    = 2 * time.Second
	savePrefix     = "league2d"
	scoresKey      = "scores"
	// firstFrameBackground is the color behind the track, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
	firstFrameBackground = 0x0b1020
	// resultsGuard is how long the results stay before a press starts the next round, so a press meant for the last moment of a round does not skip them.
	resultsGuard = 750 * time.Millisecond
	// flashTime is how long the track shows a hit or a miss.
	flashTime = 200 * time.Millisecond
)

//go:embed strings/en.yaml
var englishStrings []byte

//go:embed strings/zh.yaml
var chineseStrings []byte

// uiStrings are the game's words in English and Simplified Chinese.
var uiStrings = func() *l10n.Catalog {
	c := l10n.NewCatalog("en")
	for _, table := range [][]byte{englishStrings, chineseStrings} {
		if err := c.LoadYAML(table); err != nil {
			panic(err)
		}
	}
	return c
}()

// savedScores is what the game keeps on the device: the best score, and the scores the server has not taken yet, which the next sync posts, oldest first as addPending keeps them.
type savedScores struct {
	Best    int       `json:"best"`
	Pending []pending `json:"pending,omitempty"`
}

// boardsState is what the results screen's boards show.
type boardsState int

const (
	// boardsLoading waits for a sync.
	boardsLoading boardsState = iota
	// boardsReady shows the standings of the latest sync.
	boardsReady
	// boardsRetry offers to sync again after the server could not be reached.
	boardsRetry
)

// leagueGame binds a round to the fixed-step loop, the canvas, the HUD, the results screen, the scores saved on the device and the server's boards.
type leagueGame struct {
	cx *core.Scope
	// ctx ends with the game; a sync runs under it rather than under the context of whatever scope started it, such as the Retry button's, which goes away as the sync begins.
	ctx     context.Context
	cfg     roundConfig
	seeds   *random.Stream
	round   *round
	actions *input.Actions
	league  *league
	locale  *core.Signal[string]
	loop    *gameloop.Loop

	store       *save.Store
	saved       savedScores
	saveBlocked bool
	// syncing is set while a sync runs off the engine goroutine; resync asks for another once it ends, because a round finished in the meantime.
	syncing, resync bool
	// syncErr is why the latest sync failed, nil after one that succeeded.
	syncErr error
	// overFor is how long the results have shown.
	overFor time.Duration
	// flash is how much longer the track shows the latest hit or miss.
	flash time.Duration

	mixer               *sound.Mixer
	hitSound, missSound *sound.Effect

	score, best, seconds *core.Signal[int]
	frame                *core.Signal[uint64]
	started, over        *core.Signal[bool]
	paused               *core.Signal[bool]
	newBest, saveFailed  *core.Signal[bool]
	boards               *core.Signal[boardsState]
	standings            *core.Signal[syncResult]
	creditsView          *core.Signal[gameui.CreditsOverlayView]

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

func (g *leagueGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// Root is the game, playing against the server its launch names.
func Root(cx *core.Scope) core.Node {
	return root(cx, launch.withLink(cx.AppURL()), nil)
}

// root is the game playing against l.Server. started, when not nil, receives the game once it runs, for the tests.
func root(cx *core.Scope, l Launch, started func(*leagueGame)) core.Node {
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationPortrait)
	cfg := mustRoundConfig()
	g := &leagueGame{
		cx:          cx,
		ctx:         cx.Context(),
		cfg:         cfg,
		seeds:       random.New(uint64(cx.Now().UnixNano())),
		actions:     input.NewActions(),
		league:      newLeague(cx, l.Server),
		locale:      core.NewSignal(cx, l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"})),
		store:       save.NewStorageStore(cx.Storage(), savePrefix, save.WithVersion(1)),
		mixer:       sound.NewMixer(cx, "league2d.sound"),
		score:       core.NewSignal(cx, 0),
		best:        core.NewSignal(cx, 0),
		seconds:     core.NewSignal(cx, int(cfg.Length/time.Second)),
		frame:       core.NewSignal(cx, uint64(0)),
		started:     core.NewSignal(cx, false),
		over:        core.NewSignal(cx, false),
		paused:      core.NewSignal(cx, false),
		newBest:     core.NewSignal(cx, false),
		saveFailed:  core.NewSignal(cx, false),
		boards:      core.NewSignal(cx, boardsLoading),
		standings:   core.NewSignalFunc(cx, syncResult{}, func(a, b syncResult) bool { return false }),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	g.round = newRound(cfg, g.seeds.Uint64())
	g.loadScores()
	Project.ConfigureMixer(g.mixer)
	g.loadSounds()
	Project.BindInput(g.actions)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.loop = &gameloop.Loop{Rate: 60, Update: g.update, Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) }}
	g.initSettings(cx)
	g.loop.Run(cx)
	// Scores made while the server could not be reached go up on the next start that reaches it.
	if len(g.saved.Pending) > 0 {
		g.sync()
	}
	if started != nil {
		started(g)
	}
	return core.View{Style: core.Style{FlexGrow: 1, Background: core.RGB(firstFrameBackground)}, Children: []core.Node{
		core.Canvas{TestID: "game-canvas", Label: "Track", Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}, OnPress: func(core.PressEvent) { g.press() }, Draw: g.draw},
		g.hud(),
		g.captionsView(cx),
		core.Show{When: g.over.Get, Then: g.results},
		g.pauseMenu(),
		g.settingsView(),
		gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
			View:     g.creditsView.Get,
			OnChange: g.creditsView.Set,
			Credits:  g.appCredits(),
		}),
		g.firstLaunch.View(cx),
	}}
}

// text is the game's word for key in the player's language.
func (g *leagueGame) text(key string, args ...l10n.Arg) string {
	return uiStrings.T(g.locale.Get(), key, args...)
}

// loadSounds loads the hit and miss sounds from the placeholder pack; a sound that does not load stays silent.
func (g *leagueGame) loadSounds() {
	for name, dst := range map[string]**sound.Effect{"coin": &g.hitSound, "hit": &g.missSound} {
		src, err := placeholder.Sound(name)
		if err != nil {
			continue
		}
		audio.LoadSound(g.cx, src, func(s *audio.Sound, err error) {
			if err == nil {
				*dst = g.mixer.Effect(s, "sfx", 2)
			}
		})
	}
}

func (g *leagueGame) play(s *sound.Effect, volume float32) {
	if s != nil {
		s.Play(audio.Voice{Volume: volume, Rate: 1})
	}
}

func (g *leagueGame) loadScores() {
	var s savedScores
	err := g.store.LoadChecked(scoresKey, &s, func() error {
		if s.Best < 0 || slices.ContainsFunc(s.Pending, func(p pending) bool { return p.Score <= 0 }) {
			return fmt.Errorf("a best below zero or a pending score not above zero: %w", save.ErrCorrupt)
		}
		return nil
	})
	switch {
	case err == nil:
		g.saved = s
		g.best.Set(s.Best)
	case !errors.Is(err, save.ErrNotFound):
		// A save this version cannot read, such as one from a newer version, is kept as it is: this session's scores still post to the server but are not saved on the device.
		g.saveBlocked = true
		g.saveFailed.Set(true)
	}
}

func (g *leagueGame) persist() {
	if g.saveBlocked {
		return
	}
	g.saveFailed.Set(g.store.Save(scoresKey, g.saved) != nil)
}

func (g *leagueGame) setPaused(paused bool) {
	if g.over.GetUntracked() || g.paused.GetUntracked() == paused {
		return
	}
	g.actions.Reset()
	g.paused.Set(paused)
}

// press plays a press: during a round it scores or misses, and once the results have shown for resultsGuard it starts the next round.
func (g *leagueGame) press() {
	if g.firstLaunchOpen.GetUntracked() || g.settingsOpen.GetUntracked() || g.paused.GetUntracked() {
		return
	}
	if g.round.Over {
		if g.overFor >= resultsGuard {
			g.playAgain()
		}
		return
	}
	switch g.round.Press() {
	case pressStarted:
		g.started.Set(true)
	case pressHit:
		g.flash = flashTime
		g.play(g.hitSound, 0.4)
		g.captions.ShowSFX(g.text("caption.hit"), captionTime)
	case pressMiss:
		g.flash = flashTime
		g.play(g.missSound, 0.3)
		g.captions.ShowSFX(g.text("caption.miss"), captionTime)
	}
	g.score.Set(g.round.Score)
}

func (g *leagueGame) playAgain() {
	g.round = newRound(g.cfg, g.seeds.Uint64())
	g.overFor, g.flash = 0, 0
	g.score.Set(0)
	g.seconds.Set(int(g.cfg.Length / time.Second))
	g.started.Set(false)
	g.paused.Set(false)
	g.newBest.Set(false)
	g.over.Set(false)
}

func (g *leagueGame) update(dt time.Duration) {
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
		case g.actions.JustPressed(actionPress), g.actions.JustPressed(actionPause):
			g.completeFirstLaunch()
		}
		return
	}
	if !g.round.Over && g.actions.JustPressed(actionPause) {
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
	if g.actions.JustPressed(actionPress) {
		g.press()
	}
	g.flash = max(g.flash-dt, 0)
	g.captions.Update(dt)
	if g.round.Over {
		g.overFor += dt
		return
	}
	g.round.Step(dt)
	g.seconds.Set(int((g.round.Remaining() + time.Second - 1) / time.Second))
	if g.round.Over {
		g.captions.ShowSFX(g.text("caption.roundEnd"), captionTime)
		g.finish()
	}
}

// finish keeps the round's score as the best when it beats it and, when it scored, among the scores waiting for the server, shows the results and syncs with the server.
func (g *leagueGame) finish() {
	score := g.round.Score
	beat := score > g.saved.Best
	if beat {
		g.saved.Best = score
		g.best.Set(score)
	}
	if score > 0 {
		g.saved.Pending = addPending(g.saved.Pending, pending{Score: score, At: time.Now()})
	}
	g.persist()
	g.newBest.Set(beat)
	g.over.Set(true)
	g.sync()
}

// sync posts the pending scores and reads the boards off the engine goroutine, then shows what it brought back, or the retry state when the server could not be reached.
func (g *leagueGame) sync() {
	if g.syncing {
		g.resync = true
		return
	}
	g.syncing = true
	g.boards.Set(boardsLoading)
	p := g.saved.Pending
	ctx, cancel := context.WithTimeout(g.ctx, syncTimeout)
	go func() {
		defer cancel()
		res, err := g.league.sync(ctx, p)
		g.cx.Post(func() { g.synced(p, res, err) })
	}()
}

func (g *leagueGame) synced(p []pending, res syncResult, err error) {
	g.syncing, g.syncErr = false, err
	if err != nil {
		g.boards.Set(boardsRetry)
	} else {
		if res.Posted {
			// A round that ended during the sync stays pending for the next one.
			g.saved.Pending = removePending(g.saved.Pending, p)
			g.persist()
		}
		g.standings.Set(res)
		g.boards.Set(boardsReady)
	}
	if g.resync {
		g.resync = false
		g.sync()
	}
}

// Colors of the track and the HUD.
const (
	colorTrack  = 0x1e293b
	colorZone   = 0x22c55e
	colorHit    = 0x86efac
	colorMiss   = 0xef4444
	colorMarker = 0xf8fafc
	colorClock  = 0x38bdf8
	colorCombo  = 0xfacc15
	colorText   = 0xf8fafc
	colorMuted  = 0x94a3b8
	colorPanel  = 0x111a33
)

func (g *leagueGame) draw(d *core.Drawing, size core.Size) {
	_ = g.frame.Get()
	r := g.round
	w, h := float32(size.Width), float32(size.Height)
	d.SetFillColor(core.RGB(firstFrameBackground)).FillRect(0, 0, w, h)
	left, track := w*.08, w*.84
	mid := h * .55
	if r.Started {
		d.SetFillColor(core.RGB(colorTrack)).FillRect(left, mid-70, track, 6)
		d.SetFillColor(core.RGB(colorClock)).FillRect(left, mid-70, track*float32(r.Remaining().Seconds()/r.cfg.Length.Seconds()), 6)
	}
	d.SetFillColor(core.RGB(colorTrack)).FillRect(left, mid-16, track, 32)
	zone := core.RGB(colorZone)
	if g.flash > 0 && !g.assist.ReduceFlashes() {
		if r.Last == pressHit {
			zone = core.RGB(colorHit)
		} else if r.Last == pressMiss {
			zone = core.RGB(colorMiss)
		}
	}
	d.SetFillColor(zone).FillRect(left+float32(r.ZoneCenter-r.ZoneWidth/2)*track, mid-16, float32(r.ZoneWidth)*track, 32)
	d.SetFillColor(core.RGB(colorMarker)).FillRect(left+float32(r.Marker)*track-3, mid-28, 6, 56)
	pip, gap := float32(18), float32(8)
	row := float32(r.cfg.ComboCap)*(pip+gap) - gap
	for i := range r.cfg.ComboCap {
		c := core.RGB(colorTrack)
		if i < r.Combo {
			c = core.RGB(colorCombo)
		}
		d.SetFillColor(c).FillRect((w-row)/2+float32(i)*(pip+gap), mid+52, pip, pip)
	}
}
