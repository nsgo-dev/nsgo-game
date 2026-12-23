package cuefx_test

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo/core"
)

// TestCueEffectParamsDelayDurationAndMinQuality checks that cuefx plays effects through EffectPlayer:
// applying cue particles.params (spawning green particles for tint: "#00ff00"), honoring per-emitter
// delay and duration, and respecting minQuality.
func TestCueEffectParamsDelayDurationAndMinQuality(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/hit.effect.yaml": {Data: []byte(`version: 1
emitters:
  - delay: 0s
    duration: 100ms
    config:
      seed: 1
      rate: 0
      bursts:
        - time: 0s
          count: 4
      maxParticles: 16
      lifetimeMin: 1s
      lifetimeMax: 1s
      colorCurve:
        - t: 0
          color: {param: tint}
  - delay: 200ms
    duration: 100ms
    minQuality: high
    config:
      seed: 2
      rate: 0
      bursts:
        - time: 0s
          count: 5
      maxParticles: 16
      lifetimeMin: 1s
      lifetimeMax: 1s
      colorCurve:
        - t: 0
          color: {param: tint}
params:
  tint:
    type: color
    color: "#ff8000"
`)},
	}
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.hit.green
    once: true
    particles:
      file: fx/hit.effect.yaml
      params:
        tint: "#00ff00"
`))
	if err != nil {
		t.Fatalf("cues.Parse: %v", err)
	}

	// High quality: both emitters play, second starts after 200ms delay, and particles are green (#00ff00ff).
	runner, err := cuefx.NewRunner(set, cuefx.Config{FS: fsys})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	runner.Dispatch(cues.Event{Tag: "cue.hit.green", Target: "foe", Kind: cues.EventExecuted, Step: 1})
	runner.Update(50 * time.Millisecond)

	var ems []*particles.Emitter
	runner.ForEachEmitter(func(e *particles.Emitter) { ems = append(ems, e) })
	if len(ems) != 2 {
		t.Fatalf("len(emitters) = %d, want 2", len(ems))
	}
	if ems[0].Count() != 4 || ems[1].Count() != 0 {
		t.Fatalf("at 50ms counts = (%d, %d), want (4, 0) (second delayed by 200ms)", ems[0].Count(), ems[1].Count())
	}
	// Check particle color is green (#00ff00ff), not the default orange (#ff8000ff).
	wantGreen := core.RGB(0x00ff00)
	if got := ems[0].ColorCurve.At(0); got != wantGreen {
		t.Fatalf("emitter 0 colorCurve[0] = 0x%08x, want green 0x%08x", uint32(got), uint32(wantGreen))
	}

	// Advance past 200ms delay: second emitter now bursts 5 particles.
	runner.Update(200 * time.Millisecond)
	if ems[1].Count() != 5 {
		t.Fatalf("at 250ms emitter 1 count = %d, want 5", ems[1].Count())
	}

	// Low quality: emitter 1 (minQuality: high) must not emit.
	low := quality.Low
	runnerLow, err := cuefx.NewRunner(set, cuefx.Config{FS: fsys, Quality: &low})
	if err != nil {
		t.Fatalf("NewRunner(low): %v", err)
	}
	runnerLow.Dispatch(cues.Event{Tag: "cue.hit.green", Target: "foe", Kind: cues.EventExecuted, Step: 1})
	runnerLow.Update(250 * time.Millisecond)
	var lowEms []*particles.Emitter
	runnerLow.ForEachEmitter(func(e *particles.Emitter) { lowEms = append(lowEms, e) })
	if len(lowEms) != 2 || lowEms[0].Count() != 4 || lowEms[1].Count() != 0 {
		t.Fatalf("at low quality counts = (%d, %d), want (4, 0)", lowEms[0].Count(), lowEms[1].Count())
	}
}

func TestCueEffectOneShotRateOnlySmallDtPoolCapAndNonEffectParamsError(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/rate.effect.yaml": {Data: []byte(`version: 1
emitters:
  - config:
      seed: 1
      rate: 40
      maxParticles: 32
      lifetimeMin: 100ms
      lifetimeMax: 100ms
`)},
		"fx/single.particles.yaml": {Data: []byte(`version: 1
rate: 20
maxParticles: 16
lifetimeMin: 100ms
lifetimeMax: 100ms
`)},
	}
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.rate.once
    once: true
    particles:
      file: fx/rate.effect.yaml
  - tag: cue.bad.params
    once: true
    particles:
      file: fx/single.particles.yaml
      params:
        tint: "#00ff00"
`))
	if err != nil {
		t.Fatalf("cues.Parse: %v", err)
	}
	var gotErr error
	r, err := cuefx.NewRunner(set, cuefx.Config{
		FS:                fsys,
		MaxPooledEmitters: 2,
		OnError: func(_ cues.Event, e error) {
			gotErr = e
		},
	})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}

	// Rate-only one-shot effect with a tiny 1ms first dt must still emit its initial burst (round(40*0.15)=6).
	r.Dispatch(cues.Event{Tag: "cue.rate.once", Target: "hero", Kind: cues.EventExecuted, Step: 1})
	r.Update(time.Millisecond)
	var cnt int
	r.ForEachEmitter(func(e *particles.Emitter) { cnt += e.Count() })
	if cnt != 6 {
		t.Fatalf("rate-only one-shot effect count after 1ms = %d, want 6", cnt)
	}
	// Drain and verify pool cap is respected across multiple cues.
	r.Dispatch(cues.Event{Tag: "cue.rate.once", Target: "hero", Kind: cues.EventExecuted, Step: 2})
	r.Dispatch(cues.Event{Tag: "cue.rate.once", Target: "hero", Kind: cues.EventExecuted, Step: 3})
	r.Dispatch(cues.Event{Tag: "cue.bad.params", Target: "hero", Kind: cues.EventExecuted, Step: 4})
	if gotErr == nil {
		t.Fatal("expected OnError when params are set on a non-effect particles file")
	}
	r.Update(500 * time.Millisecond)
	if ps := r.PoolStats(); ps.Pooled > 2 {
		t.Fatalf("PoolStats().Pooled = %d, exceeds MaxPooledEmitters=2", ps.Pooled)
	}
}
