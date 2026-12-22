package main

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/placeholder"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/ui"
)

// captionTime is how long a sound's caption stays on screen.
const captionTime = 2 * time.Second

// musicFade is how long the music takes to fade in or out.
const musicFade = 300 * time.Millisecond

// cues are the sounds of the run's events, from the placeholder pack, with the caption that tells a player who cannot hear them what they were.
var cues = map[event]struct{ sound, caption string }{
	eventStar:  {"coin", "caption.star"},
	eventCrash: {"hit", "caption.crash"},
}

// play is the game's page: a run on a fixed-step gameloop.Loop, drawn on a canvas under a native HUD.
//
// The page lives as long as its route is in the stack. A page pushed over it, such as Settings, leaves it mounted, so it pauses its loop and the mixer itself while it is covered and resumes when it is on top again; leaving it with Back disposes its scope, which stops the loop, and keeps a run in progress in the save slot for Home's Continue.
type play struct {
	s        *shell
	cx       *core.Scope
	run      *run
	loop     *gameloop.Loop
	viewport screen.Viewport
	painter  *painter

	music   *sound.Music
	effects map[event]*sound.Effect

	// target is where a finger or the mouse on the arena asked the ship to go, while steering is set. While a finger (finger, while touching) or the left mouse button (mouse) is held, the target follows it; once it lets go, the ship goes on to where it was last.
	target   float64
	steering bool
	touching bool
	finger   int
	mouse    bool
	// shake is the screen shake left after a crash, in steps.
	shake int
	// canvasSize is the canvas's size at its last draw, which maps presses into the arena.
	canvasSize core.Size

	frame    *core.Signal[uint64]
	score    *core.Signal[int]
	over     *core.Signal[bool]
	captions *a11y.CaptionTrack
}

// playPage builds the play page: a new run, or the run kept in the save slot when resume is set.
func (s *shell) playPage(cx *core.Scope, resume bool, depth func() int) base.NavPage {
	viewport, _ := Project.Viewport()
	p := &play{
		s:        s,
		cx:       cx,
		viewport: viewport,
		painter:  newPainter(),
		effects:  map[event]*sound.Effect{},
		frame:    core.NewSignal(cx, uint64(0)),
		score:    core.NewSignal(cx, 0),
		over:     core.NewSignal(cx, false),
		captions: a11y.NewCaptionTrack(cx),
	}
	if resume {
		var r run
		if err := s.store.Load(runSlot, &r); err == nil {
			r.resume(gameTuning)
			p.run = &r
		}
	}
	if p.run == nil {
		_ = s.store.Delete(runSlot)
		s.hasRun.Set(false)
		p.run = newRun(gameTuning, s.newSeed())
	}
	p.score.Set(p.run.Score)
	p.loadSounds()

	s.actions.WatchKeys(cx)
	s.actions.WatchGamepads(cx)
	s.actions.Reset()
	p.loop = &gameloop.Loop{
		Rate:   stepRate,
		Update: p.update,
		// The arena is drawn at the step rate, as Draw shows the last step rather than placing things between steps, and not at all while the page is covered.
		MatchDisplayToRate: true,
		Draw: func(float64) {
			if !p.loop.Paused {
				p.frame.Update(func(n uint64) uint64 { return n + 1 })
			}
		},
		// The mixer pauses with the loop, so the music stops under a page pushed over the game; input held across the pause does not act when it resumes.
		OnPause: func(paused bool) {
			s.mixer.SetPaused(paused)
			if !paused {
				s.actions.Reset()
			}
		},
		OnLeave: func(bool) { p.keep() },
	}
	p.loop.Run(cx)
	p.startMusic()

	// The game runs only while its page is on top of the stack, and takes the controller from focus navigation while a run is on.
	var release func()
	cx.Effect(func() {
		covered := depth() < s.nav.Depth()
		over := p.over.Get()
		cx.Untrack(func() {
			p.loop.SetPaused(covered)
			switch {
			case !covered && !over && release == nil:
				release = gamepad.CaptureInput(cx)
			case (covered || over) && release != nil:
				release()
				release = nil
			}
		})
	})
	// The mixer is the shell's, so a page disposed while covered, as by PopToRoot under Settings, must not leave it paused for the next run.
	cx.Cleanup(func() {
		p.keep()
		s.mixer.SetPaused(false)
		p.music.Stop(musicFade)
	})
	if s.onPlay != nil {
		s.onPlay(p)
	}

	settings := ui.Button{TestID: "game-settings", Variant: ui.ButtonGhost, TextFunc: s.tf("game.settings"), OnPress: func() { s.push(pageSettings) }}
	return s.navPage(cx, "game.title", "game", []core.Node{settings}, core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		Children: []core.Node{
			p.hud(),
			core.View{
				TestID:       "arena",
				Style:        core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
				OnTouch:      p.onTouch,
				OnMouseDown:  p.onMouseDown,
				OnMouseUp:    p.onMouseUp,
				OnMouseMove:  p.onMouseMove,
				OnMouseLeave: func(core.MouseEvent) { p.mouse = false },
				Children: []core.Node{core.Canvas{
					TestID:    "game-canvas",
					LabelFunc: s.tf("game.arena"),
					Style:     core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
					Draw:      p.draw,
				}},
			},
			p.result(),
		},
	})
}

// loadSounds loads the cues' sounds and the music from the placeholder pack. A sound that fails to load stays silent; the game plays on without it.
func (p *play) loadSounds() {
	p.music = p.s.mixer.Music(musicGroup)
	p.music.Loop = true
	for ev, c := range cues {
		src, err := placeholder.Sound(c.sound)
		if err != nil {
			continue
		}
		audio.LoadSound(p.cx, src, func(snd *audio.Sound, err error) {
			if err == nil {
				p.effects[ev] = p.s.mixer.Effect(snd, sfxGroup, 2)
			}
		})
	}
}

func (p *play) startMusic() {
	if track, err := placeholder.Sound("music_loop"); err == nil {
		p.music.Play(track, musicFade)
	}
}

// keep writes a run in progress to the save slot, for Home's Continue. A finished run is not kept.
func (p *play) keep() {
	if p.run.Over {
		return
	}
	if err := p.s.store.Save(runSlot, p.run); err != nil {
		p.s.saveFailed.Set(true)
		return
	}
	p.s.hasRun.Set(true)
}

// update runs one fixed step: the controls, then the run, then its sounds and captions.
func (p *play) update(dt time.Duration) {
	a := p.s.actions
	a.Step()
	p.captions.Update(dt)
	if p.shake > 0 {
		p.shake--
	}
	// Back leaves from the result card too, except for a controller's East there, which focus navigation already takes as Back once the game lets the controller go.
	if a.JustPressed(actionBack) && !(p.run.Over && eastHeld(a.Gamepads())) {
		p.s.nav.Pop(1)
		return
	}
	if p.run.Over {
		return
	}
	if a.JustPressed(actionSettings) {
		p.s.push(pageSettings)
		return
	}
	steer := 0.0
	if a.Pressed(actionLeft) {
		steer--
	}
	if a.Pressed(actionRight) {
		steer++
	}
	if steer == 0 {
		steer = a.Axis(axisMove)
	}
	if steer != 0 {
		p.steering = false
	} else if p.steering || p.touching || p.mouse {
		// A finger or the mouse steers the ship to where it landed at full speed, slowing over the last step so it stops there.
		gap := p.target - p.run.ShipX
		if math.Abs(gap) < 0.5 {
			p.steering = false
		} else {
			steer = gap / (gameTuning.Ship.Speed * dt.Seconds())
		}
	}
	for _, ev := range p.run.step(dt, steer) {
		p.play(ev)
	}
	p.score.Set(p.run.Score)
	if p.run.Over {
		p.finish()
	}
}

// play sounds ev, shows its caption when captions are on, and shakes the screen on a crash unless motion is reduced.
func (p *play) play(ev event) {
	c := cues[ev]
	if fx := p.effects[ev]; fx != nil {
		fx.Play(audio.Voice{Volume: 0.8})
	}
	p.captions.ShowSFX(p.s.t(c.caption), captionTime)
	if ev == eventCrash && !p.s.assist.ReduceMotion() && p.s.assist.ScreenShake() > 0 {
		p.shake = stepRate / 3
	}
}

// finish ends the run: it counts in the stats and is no longer kept for Continue.
func (p *play) finish() {
	p.s.recordRun(p.run)
	_ = p.s.store.Delete(runSlot)
	p.s.hasRun.Set(false)
	p.over.Set(true)
}

// again starts a new run on the same page.
func (p *play) again() {
	p.run = newRun(gameTuning, p.s.newSeed())
	p.steering, p.touching, p.mouse = false, false, false
	p.score.Set(0)
	p.s.actions.Reset()
	p.over.Set(false)
}

// aim steers the ship toward at, a point on the arena, and reports whether at was on it; keys reach the game through the input map.
func (p *play) aim(at core.Point) bool {
	if p.run.Over {
		return false
	}
	pt, ok := p.viewport.ViewToGame(p.canvasSize, at)
	if ok {
		p.target = float64(pt.X)
		p.steering = true
	}
	return ok
}

// onTouch follows the first finger down on the arena until it lifts, so holding and sliding a finger steers the ship as it moves.
func (p *play) onTouch(ev core.TouchEvent) {
	switch ev.Phase {
	case core.TouchStart:
		for _, t := range ev.Touches {
			if t.Changed && !p.touching && p.aim(t.Position) {
				p.touching, p.finger = true, t.ID
			}
		}
	case core.TouchMove:
		for _, t := range ev.Touches {
			if p.touching && t.ID == p.finger {
				p.aim(t.Position)
			}
		}
	case core.TouchEnd, core.TouchCancel:
		for _, t := range ev.Touches {
			if t.ID == p.finger && (t.Changed || ev.Phase == core.TouchCancel) {
				p.touching = false
			}
		}
		if ev.Phase == core.TouchCancel && len(ev.Touches) == 0 {
			p.touching = false
		}
	}
}

// onMouseDown starts steering with the left mouse button.
func (p *play) onMouseDown(ev core.MouseButtonEvent) {
	if ev.Button != core.MouseButtonLeft || p.touching {
		return
	}
	p.mouse = p.aim(ev.Position)
}

// onMouseUp stops following the mouse as its left button comes up.
func (p *play) onMouseUp(ev core.MouseButtonEvent) {
	if ev.Button == core.MouseButtonLeft {
		p.mouse = false
	}
}

// onMouseMove follows the mouse while its left button is held.
func (p *play) onMouseMove(ev core.MouseEvent) {
	if !p.mouse {
		return
	}
	if ev.PressedButton != core.MouseButtonLeft {
		p.mouse = false
		return
	}
	p.aim(ev.Position)
}

// eastHeld reports whether a controller holds East.
func eastHeld(pads []gamepad.Pad) bool {
	return slices.ContainsFunc(pads, func(pad gamepad.Pad) bool { return pad.Pressed(gamepad.ButtonEast) })
}

// hud is the score and the run's time above the arena, and the caption of the last sound when captions are on.
func (p *play) hud() core.Node {
	colors := ui.ColorsOf(p.cx)
	s := p.s
	return core.View{
		Style: core.Style{Padding: core.Symmetric(8, 16), Gap: 4},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				core.Text{TestID: "score", ContentFunc: func() string { return s.t("game.score", l10n.Param("score", p.score.Get())) }, Style: core.Style{FontSize: 18, FontWeight: ui.Semibold}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
				core.Text{TestID: "time", ContentFunc: func() string {
					_ = p.frame.Get()
					return s.t("game.time", l10n.Param("time", formatPlayTime(p.run.elapsed(stepRate))))
				}, Style: core.Style{FontSize: 18}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
			}},
			a11y.CaptionsView(p.cx, p.captions, a11y.CaptionStyle{Assist: p.s.assist, MaxWidth: 320}),
		},
	}
}

// result is the card over the arena when a run ends: the score and time, Play again and Home.
func (p *play) result() core.Node {
	s := p.s
	return core.Show{When: p.over.Get, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID: "result",
			Style: core.Style{
				Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24),
				Background: core.RGBA(0x000000, 0.55),
			},
			Children: []core.Node{core.View{
				Style:     core.Style{Width: core.Pct(100), MaxWidth: core.Pt(320), Padding: core.All(20), Gap: 12, CornerRadius: 16},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
				Children: []core.Node{
					core.Text{ContentFunc: s.tf("game.over.title"), Role: core.RoleHeader, Style: core.Style{FontSize: 22, FontWeight: ui.Semibold}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
					core.Text{TestID: "result-detail", ContentFunc: func() string {
						return s.t("game.over.detail", l10n.Param("score", p.run.Score), l10n.Param("time", formatPlayTime(p.run.elapsed(stepRate))))
					}, Style: core.Style{FontSize: 15}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
					ui.Button{TestID: "again", TextFunc: s.tf("game.again"), AutoFocus: true, OnPress: p.again},
					ui.Button{TestID: "result-home", TextFunc: s.tf("game.home"), Variant: ui.ButtonSecondary, OnPress: func() { s.nav.Pop(1) }},
				},
			}},
		}
	}}
}

// draw draws the arena scaled to fit the canvas, shaken after a crash.
func (p *play) draw(d *core.Drawing, size core.Size) {
	_ = p.frame.Get()
	p.canvasSize = size
	contrast := p.s.assist.HighContrast()
	still := p.s.assist.ReduceMotion()
	p.viewport.Draw(d, size, func(d *core.Drawing, vsize core.Size) {
		if p.shake > 0 {
			off := float32(p.shake%4) - 1.5
			d.Translate(off*2, -off)
		}
		p.painter.draw(d, p.run, vsize, contrast, still)
	})
}
