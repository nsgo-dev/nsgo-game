package main

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const hitCueTagsYAML = `version: 1
tags:
  - name: cue.hit.cleave
  - name: cue.status.fury
`

const hitCueCuesYAML = `version: 1
cues:
  - tag: cue.hit.cleave
    once: true
    particles:
      file: data/fx/cleave.particles.yaml
      attach: weapon
    shake:
      amplitude: 5
      duration: 140ms
    flash:
      color: '#ff9933'
      duration: 120ms
  - tag: cue.status.fury
    whileActive: true
    particles:
      file: data/fx/fury.particles.yaml
      attach: body
`

const hitCueAbilitiesYAML = `version: 2
abilities:
  - id: cleave
    cues: [cue.hit.cleave]
`

const hitCueStatsYAML = `version: 2
stats:
  - name: attack
    base: 10
effects:
  - name: fury
    kind: timed
    steps: 4
    cue: cue.status.fury
    modifiers:
      - stat: attack
        op: add
        value: 5
`

const cleaveParticlesYAML = `version: 1
maxParticles: 32
lifetimeMin: 180ms
lifetimeMax: 260ms
speedMin: 40
speedMax: 90
bursts:
  - time: 0s
    count: 12
`

const furyParticlesYAML = `version: 1
rate: 18
maxParticles: 32
lifetimeMin: 120ms
lifetimeMax: 180ms
speedMin: 12
speedMax: 30
`

// TestAbilityHitCueAndFuryActiveCueEndToEnd exercises version 2 ability/stats cues,
// game check (assetcheck) validation, and client-side cuefx.Runner rendering (particles,
// camera shake, sprite flash and active status aura) in a live NSGo canvas.
func TestAbilityHitCueAndFuryActiveCueEndToEnd(t *testing.T) {
	fsys := fstest.MapFS{
		"data/tags.yaml":                {Data: []byte(hitCueTagsYAML)},
		"data/cues.yaml":                {Data: []byte(hitCueCuesYAML)},
		"data/abilities.yaml":           {Data: []byte(hitCueAbilitiesYAML)},
		"data/stats.yaml":               {Data: []byte(hitCueStatsYAML)},
		"data/fx/cleave.particles.yaml": {Data: []byte(cleaveParticlesYAML)},
		"data/fx/fury.particles.yaml":   {Data: []byte(furyParticlesYAML)},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("assetcheck.Check: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("assetcheck problems: %+v", rep.Problems)
	}
	if rep.Cues != 1 {
		t.Fatalf("rep.Cues = %d, want 1", rep.Cues)
	}

	cueSet, err := cues.Parse([]byte(hitCueCuesYAML))
	if err != nil {
		t.Fatalf("cues.Parse: %v", err)
	}
	abSet, err := ability.Parse([]byte(hitCueAbilitiesYAML))
	if err != nil {
		t.Fatalf("ability.Parse: %v", err)
	}
	stFile, err := stats.Parse([]byte(hitCueStatsYAML))
	if err != nil {
		t.Fatalf("stats.Parse: %v", err)
	}

	caster, err := ability.NewCaster(abSet, 60)
	if err != nil {
		t.Fatalf("NewCaster: %v", err)
	}
	sheet, err := stFile.NewSheet()
	if err != nil {
		t.Fatalf("NewSheet: %v", err)
	}
	runner, err := cuefx.NewRunner(cueSet, cuefx.Config{
		FS: fsys,
		ResolveAttach: func(target, _ string) (float32, float32, bool) {
			if target == "hero" {
				return float32(VirtualWidth) / 2, float32(VirtualHeight) / 2, true
			}
			return 0, 0, false
		},
	})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	unwatchCaster := runner.WatchCaster(caster, "hero")
	defer unwatchCaster()
	unwatchSheet := runner.WatchSheet(sheet, "hero")
	defer unwatchSheet()

	var frameSig *core.Signal[uint64]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		frameSig = core.NewSignal[uint64](cx, 0)
		return core.Canvas{
			Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = frameSig.Get()
				w := float32(size.Width)
				h := float32(size.Height)
				d.SetFillColor(core.RGB(0x111827)).FillRect(0, 0, w, h)
				sx, sy := runner.ShakeOffset()
				cx := w/2 + sx
				cy := h/2 + sy
				heroColor := core.RGB(0x38bdf8)
				if col, alpha, ok := runner.FlashState("hero"); ok && alpha > 0 {
					heroColor = col
				}
				d.SetFillColor(heroColor).FillRect(cx-16, cy-16, 32, 32)
				runner.Draw(d)
			},
		}
	}, nsgotest.Size(VirtualWidth, VirtualHeight))

	app.Settle()
	app.Screenshot("hitstop-hit-cue-before")

	// Activate cleave -> triggers cue.hit.cleave (burst particles + shake + flash).
	app.Post(func() {
		if r := caster.TryActivate("cleave"); r != ability.ReasonOK {
			t.Errorf("TryActivate(cleave) = %v", r)
			return
		}
		runner.Update(16 * time.Millisecond)
		runner.Update(32 * time.Millisecond)
		frameSig.Update(func(n uint64) uint64 { return n + 1 })
	})
	app.Settle()

	if _, alpha, ok := runner.FlashState("hero"); !ok || !(alpha > 0) {
		t.Fatalf("expected active hit flash after cleave, got ok=%v alpha=%v", ok, alpha)
	}
	if sx, sy := runner.ShakeOffset(); sx == 0 && sy == 0 {
		t.Fatal("expected non-zero camera shake offset after cleave")
	}
	if ps := runner.PoolStats(); ps.OneShots != 1 || ps.Created != 1 {
		t.Fatalf("expected active cleave particle emitter, got pool=%+v", ps)
	}
	app.Screenshot("hitstop-hit-cue-after")

	// Apply fury effect -> starts whileActive cue.status.fury emitter, then expire cleanly.
	app.Post(func() {
		fury, ok := stFile.Effect("fury")
		if !ok {
			t.Error("missing fury effect")
			return
		}
		if _, err := sheet.Apply("tonic", fury); err != nil {
			t.Errorf("Apply(fury): %v", err)
			return
		}
		runner.Update(48 * time.Millisecond)
		frameSig.Update(func(n uint64) uint64 { return n + 1 })
	})
	app.Settle()

	if !runner.Player().IsActive("cue.status.fury", "hero") {
		t.Fatal("expected cue.status.fury active after applying fury effect")
	}
	if ps := runner.PoolStats(); ps.Active != 1 {
		t.Fatalf("expected 1 active fury emitter, got %+v", ps)
	}

	app.Post(func() {
		for range 4 {
			sheet.Step()
		}
		runner.Update(300 * time.Millisecond)
		frameSig.Update(func(n uint64) uint64 { return n + 1 })
	})
	app.Settle()

	if runner.Player().IsActive("cue.status.fury", "hero") {
		t.Fatal("expected cue.status.fury stopped after fury expired")
	}
	if ps := runner.PoolStats(); ps.Active != 0 || ps.OneShots != 0 || ps.Draining != 0 || ps.Pooled != 2 {
		t.Fatalf("expected all emitters returned to pool, got %+v", ps)
	}
}
