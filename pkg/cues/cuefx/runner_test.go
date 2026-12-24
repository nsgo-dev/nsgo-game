package cuefx_test

import (
	"math"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo/core"
)

const testBurningParticlesYAML = `version: 1
rate: 20
maxParticles: 32
lifetimeMin: 100ms
lifetimeMax: 100ms
speedMin: 10
speedMax: 20
`

const testHitParticlesYAML = `version: 1
maxParticles: 16
lifetimeMin: 100ms
lifetimeMax: 100ms
speedMin: 20
speedMax: 40
bursts:
  - time: 0s
    count: 6
`

const testCueSetYAML = `version: 1
cues:
  - tag: cue.hit.fire
    once: true
    particles:
      file: fx/hit.particles.yaml
      attach: weapon
      offset:
        x: 4
        "y": -2
    sound:
      file: sfx/hit.sound.yaml
    shake:
      amplitude: 3
      duration: 120ms
    flash:
      color: '#ff6600'
      duration: 100ms
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.particles.yaml
      attach: chest
      offset:
        x: 1
        "y": -3
    sound:
      file: sfx/burning.sound.yaml
      loop: true
    animation: burning
`

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"fx/burning.particles.yaml": {Data: []byte(testBurningParticlesYAML)},
		"fx/hit.particles.yaml":     {Data: []byte(testHitParticlesYAML)},
		"fx/multi.effect.yaml": {Data: []byte(`version: 1
emitters:
  - file: fx/hit.particles.yaml
    offsetX: 2
    offsetY: -1
  - config:
      maxParticles: 8
      lifetimeMin: 50ms
      lifetimeMax: 50ms
      bursts:
        - time: 0s
          count: 3
    offsetX: -2
    offsetY: 1
`)},
	}
}

// TestBurningStartsAndStopsOnceAcrossRollback verifies Acceptance #1:
// a burning effect starts and stops its particle emitter and looping sound exactly once,
// a rollback over the start does not double either, and a later burning effect reuses the pooled emitter.
func TestBurningStartsAndStopsOnceAcrossRollback(t *testing.T) {
	cueSet, err := cues.Parse([]byte(testCueSetYAML))
	if err != nil {
		t.Fatalf("cues.Parse: %v", err)
	}
	statsFile, err := stats.Parse([]byte(`version: 2
stats:
  - name: health
    base: 100
    min: 0
effects:
  - name: burn
    kind: timed
    steps: 6
    period: 3
    cue: cue.status.burning
    grantTags:
      - status.debuff.burn
    modifiers:
      - stat: health
        op: add
        value: -5
`))
	if err != nil {
		t.Fatalf("stats.Parse: %v", err)
	}
	burnEff, ok := statsFile.Effect("burn")
	if !ok {
		t.Fatal("missing burn effect")
	}

	heroX, heroY := float32(10), float32(20)
	var soundStarts, soundStops, animStarts, animStops int

	runner, err := cuefx.NewRunner(cueSet, cuefx.Config{
		FS: testFS(),
		ResolveAttach: func(target, attach string) (float32, float32, bool) {
			if target == "hero" && attach == "chest" {
				return heroX, heroY, true
			}
			return 0, 0, false
		},
		PlaySound: func(s cues.Sound, ev cues.Event) func() {
			if s.File != "sfx/burning.sound.yaml" || !s.Loop {
				t.Errorf("unexpected sound %+v", s)
			}
			soundStarts++
			return func() { soundStops++ }
		},
		OnAnimation: func(state string, ev cues.Event) {
			if state == "burning" {
				animStarts++
			}
		},
		OnAnimationStop: func(state string, ev cues.Event) {
			if state == "burning" {
				animStops++
			}
		},
	})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}

	sheet, err := statsFile.NewSheet()
	if err != nil {
		t.Fatal(err)
	}
	unwatch := runner.WatchSheet(sheet, "hero")
	defer unwatch()

	// Snapshot before burning begins.
	snap0 := sheet.Snapshot()

	// Apply burning -> starts 1 emitter and 1 looping sound.
	if _, err := sheet.Apply("mage", burnEff); err != nil {
		t.Fatal(err)
	}
	if soundStarts != 1 || soundStops != 0 || animStarts != 1 || animStops != 0 {
		t.Fatalf("after apply: sound=(%d,%d) anim=(%d,%d), want (1,0) (1,0)", soundStarts, soundStops, animStarts, animStops)
	}
	ps := runner.PoolStats()
	if ps.Active != 1 || ps.Created != 1 || ps.Reused != 0 {
		t.Fatalf("pool after apply = %+v, want Active=1 Created=1 Reused=0", ps)
	}

	// Move hero and advance 2 steps -> emitter tracks moving attach point + offset.
	heroX, heroY = 40, 50
	sheet.Step()
	sheet.Step()
	runner.Update(50 * time.Millisecond)
	var emPosX, emPosY float32
	runner.ForEachEmitter(func(e *particles.Emitter) {
		emPosX, emPosY = e.X, e.Y
	})
	if emPosX != 41 || emPosY != 47 {
		t.Fatalf("emitter pos = (%v, %v), want (41, 47)", emPosX, emPosY)
	}

	// Rollback over the burning start, re-apply and re-simulate 2 steps, then Reconcile.
	if err := sheet.Restore(snap0); err != nil {
		t.Fatal(err)
	}
	if _, err := sheet.Apply("mage", burnEff); err != nil {
		t.Fatal(err)
	}
	sheet.Step()
	sheet.Step()
	runner.Reconcile(sheet.Steps())

	if soundStarts != 1 || soundStops != 0 || animStarts != 1 || animStops != 0 {
		t.Fatalf("after rollback: sound=(%d,%d) anim=(%d,%d), want (1,0) (1,0)", soundStarts, soundStops, animStarts, animStops)
	}
	if ps := runner.PoolStats(); ps.Active != 1 || ps.Created != 1 {
		t.Fatalf("pool after rollback = %+v, want Active=1 Created=1 (must not double emitter)", ps)
	}

	// Expire burning after remaining 4 steps -> stops emitter and loop exactly once.
	for range 4 {
		sheet.Step()
	}
	if soundStarts != 1 || soundStops != 1 || animStarts != 1 || animStops != 1 {
		t.Fatalf("after expiry: sound=(%d,%d) anim=(%d,%d), want (1,1) (1,1)", soundStarts, soundStops, animStarts, animStops)
	}
	// Drain remaining particles so emitter returns to pool.
	runner.Update(150 * time.Millisecond)
	ps = runner.PoolStats()
	if ps.Active != 0 || ps.Draining != 0 || ps.Pooled != 1 || ps.Created != 1 {
		t.Fatalf("pool after drain = %+v, want Active=0 Draining=0 Pooled=1 Created=1", ps)
	}

	// Applying burning a second time reuses the pooled emitter instead of allocating.
	if _, err := sheet.Apply("mage", burnEff); err != nil {
		t.Fatal(err)
	}
	ps = runner.PoolStats()
	if ps.Active != 1 || ps.Pooled != 0 || ps.Created != 1 || ps.Reused != 1 {
		t.Fatalf("pool after second burn = %+v, want Active=1 Pooled=0 Created=1 Reused=1", ps)
	}
}

func TestAbilityHitCueRollbackAndHandlers(t *testing.T) {
	cueSet, err := cues.Parse([]byte(testCueSetYAML))
	if err != nil {
		t.Fatal(err)
	}
	abSet, err := ability.Parse([]byte(`version: 2
abilities:
  - id: fire-slash
    cues: [cue.hit.fire]
`))
	if err != nil {
		t.Fatal(err)
	}

	var soundPlays, shakes, flashes int
	runner, err := cuefx.NewRunner(cueSet, cuefx.Config{
		FS: testFS(),
		ResolveAttach: func(target, attach string) (float32, float32, bool) {
			return 100, 50, true
		},
		PlaySound: func(s cues.Sound, ev cues.Event) func() {
			soundPlays++
			return nil
		},
		OnShake: func(s cues.Shake, ev cues.Event) { shakes++ },
		OnFlash: func(f cues.Flash, _ core.Color, ev cues.Event) { flashes++ },
	})
	if err != nil {
		t.Fatal(err)
	}

	caster, err := ability.NewCaster(abSet, 60)
	if err != nil {
		t.Fatal(err)
	}
	var gameplayActivated int
	caster.OnEvent = func(ev ability.Event) {
		if ev.Kind == ability.EventActivated {
			gameplayActivated++
		}
	}
	unwatch := runner.WatchCaster(caster, "hero")
	defer unwatch()

	// Snapshot before activation, activate at step 1.
	caster.Update(nil)
	snap := caster.Snapshot()
	if r := caster.TryActivate("fire-slash"); r != ability.ReasonOK {
		t.Fatalf("TryActivate = %v", r)
	}
	if gameplayActivated != 1 || soundPlays != 1 || shakes != 1 || flashes != 1 {
		t.Fatalf("after cast: gameplay=%d sound=%d shake=%d flash=%d, want all 1", gameplayActivated, soundPlays, shakes, flashes)
	}
	if ps := runner.PoolStats(); ps.OneShots != 1 || ps.Created != 1 {
		t.Fatalf("pool = %+v, want OneShots=1 Created=1", ps)
	}

	// Flash and shake are active immediately after a short step.
	runner.Update(20 * time.Millisecond)
	if _, alpha, ok := runner.FlashState("hero"); !ok || !(alpha > 0) || !(alpha < 1) {
		t.Fatalf("FlashState = (%v, %v), want active with alpha in (0,1)", alpha, ok)
	}
	if sx, sy := runner.ShakeOffset(); sx == 0 && sy == 0 {
		t.Fatal("expected non-zero ShakeOffset while shake is active")
	}

	// Rollback caster to snap and replay activation at the same step -> one-shot cue is suppressed!
	if err := caster.Restore(&snap); err != nil {
		t.Fatal(err)
	}
	if r := caster.TryActivate("fire-slash"); r != ability.ReasonOK {
		t.Fatalf("replay TryActivate = %v", r)
	}
	runner.Reconcile(caster.Step())
	if gameplayActivated != 2 {
		t.Fatalf("existing OnEvent should still run on replay; gameplayActivated = %d, want 2", gameplayActivated)
	}
	if soundPlays != 1 || shakes != 1 || flashes != 1 {
		t.Fatalf("after rollback replay: sound=%d shake=%d flash=%d, want all 1", soundPlays, shakes, flashes)
	}

	// Advance past particle lifetime + shake/flash duration -> emitter returns to pool, shake/flash end.
	runner.Update(200 * time.Millisecond)
	if ps := runner.PoolStats(); ps.OneShots != 0 || ps.Pooled != 1 {
		t.Fatalf("pool after one-shot drain = %+v, want OneShots=0 Pooled=1", ps)
	}
	if _, _, ok := runner.FlashState("hero"); ok {
		t.Fatal("expected flash to expire")
	}
	if sx, sy := runner.ShakeOffset(); sx != 0 || sy != 0 {
		t.Fatalf("ShakeOffset after expiry = (%v, %v), want (0, 0)", sx, sy)
	}
}

func TestMultiEmitterEffectFileLoadsAndPools(t *testing.T) {
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.hit.multi
    once: true
    particles:
      file: fx/multi.effect.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	runner, err := cuefx.NewRunner(set, cuefx.Config{FS: testFS()})
	if err != nil {
		t.Fatal(err)
	}
	runner.Dispatch(cues.Event{Tag: "cue.hit.multi", Target: "foe", Kind: cues.EventExecuted, Step: 1})
	if ps := runner.PoolStats(); ps.OneShots != 2 || ps.Created != 2 {
		t.Fatalf("pool after multi effect = %+v, want OneShots=2 Created=2", ps)
	}
	runner.Update(20 * time.Millisecond)
	runner.Update(200 * time.Millisecond)
	if ps := runner.PoolStats(); ps.OneShots != 0 || ps.Pooled != 2 {
		t.Fatalf("pool after drain = %+v, want OneShots=0 Pooled=2", ps)
	}
}

func TestParseColor(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"#f80", true},
		{"#ff8800", true},
		{"#ff8800cc", true},
		{"orange", true},
		{"WHITE", true},
		{"", false},
		{"#12345", false},
		{"unknowncolor", false},
	} {
		if _, ok := cuefx.ParseColor(tc.in); ok != tc.want {
			t.Errorf("ParseColor(%q) ok = %v, want %v", tc.in, ok, tc.want)
		}
	}
}

// TestHeadlessBuildsLinkNoCueHandlers verifies Acceptance #2 using go list -deps:
// headless server builds (pkg/online/gameserver) and deterministic gameplay packages
// (pkg/cues, pkg/ability, pkg/stats) never link pkg/cues/cuefx or pkg/particles.
func TestHeadlessBuildsLinkNoCueHandlers(t *testing.T) {
	for _, tc := range []struct {
		pattern   string
		forbidden []string
	}{
		{
			pattern: "github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/...",
			forbidden: []string{
				"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx",
				"github.com/nsgo-dev/nsgo-game/pkg/particles",
				"github.com/nsgo-dev/nsgo-game/pkg/sound",
			},
		},
		{
			pattern: "github.com/nsgo-dev/nsgo-game/pkg/cues",
			forbidden: []string{
				"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx",
				"github.com/nsgo-dev/nsgo-game/pkg/particles",
				"github.com/nsgo-dev/nsgo-game/pkg/sound",
				"github.com/nsgo-dev/nsgo/",
			},
		},
		{
			pattern: "github.com/nsgo-dev/nsgo-game/pkg/ability",
			forbidden: []string{
				"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx",
				"github.com/nsgo-dev/nsgo-game/pkg/particles",
			},
		},
		{
			pattern: "github.com/nsgo-dev/nsgo-game/pkg/stats",
			forbidden: []string{
				"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx",
				"github.com/nsgo-dev/nsgo-game/pkg/particles",
			},
		},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			out, err := exec.Command("go", "list", "-deps", tc.pattern).CombinedOutput()
			if err != nil {
				t.Fatalf("go list -deps %s: %v\n%s", tc.pattern, err, out)
			}
			for line := range strings.Lines(string(out)) {
				dep := strings.TrimSpace(line)
				for _, bad := range tc.forbidden {
					if dep == bad || strings.HasPrefix(dep, bad) {
						t.Errorf("%s must not link cue handler package %s", tc.pattern, dep)
					}
				}
			}
		})
	}
}

func TestRunnerEdgeCasesNilOverflowReentrancyPanicAndPoolCap(t *testing.T) {
	t.Run("nil runner and nil player guards", func(t *testing.T) {
		var r *cuefx.Runner
		if r.Player() != nil {
			t.Fatal("nil Runner.Player() != nil")
		}
		r.Dispatch(cues.Event{})
		r.DispatchAll(nil)
		r.Forget(10)
		unwatchC := r.WatchCaster(nil, "hero")
		unwatchC()
		unwatchS := r.WatchSheet(nil, "hero")
		unwatchS()
		r.Reconcile(1)
		r.Reset(1)
		r.Update(16 * time.Millisecond)
		r.Draw(nil)
		r.ForEachEmitter(func(*particles.Emitter) { t.Fatal("unexpected emitter on nil runner") })
		if sx, sy := r.ShakeOffset(); sx != 0 || sy != 0 {
			t.Fatalf("nil ShakeOffset = (%v, %v)", sx, sy)
		}
		if _, _, ok := r.FlashState("hero"); ok {
			t.Fatal("nil FlashState ok = true")
		}
		if ps := r.PoolStats(); ps != (cuefx.PoolStats{}) {
			t.Fatalf("nil PoolStats = %+v", ps)
		}

		var p *cues.Player
		p.DispatchAll([]cues.Event{{Tag: "cue.hit.fire", Kind: cues.EventExecuted}})
		if p.IsActive("cue.status.burning", "hero") {
			t.Fatal("nil Player.IsActive = true")
		}
		if p.Active() != nil {
			t.Fatal("nil Player.Active != nil")
		}
	})

	t.Run("non-positive and huge dt do not overflow shake flash or emitters", func(t *testing.T) {
		set, err := cues.Parse([]byte(testCueSetYAML))
		if err != nil {
			t.Fatal(err)
		}
		runner, err := cuefx.NewRunner(set, cuefx.Config{FS: testFS()})
		if err != nil {
			t.Fatal(err)
		}
		runner.Dispatch(cues.Event{Tag: "cue.hit.fire", Target: "hero", Kind: cues.EventExecuted, Step: 1})
		runner.Update(0)
		runner.Update(-50 * time.Millisecond)
		if _, alpha, ok := runner.FlashState("hero"); !ok || alpha != 1 {
			t.Fatalf("FlashState after non-positive dt = (%v, %v), want (1, true)", alpha, ok)
		}
		runner.Update(time.Duration(math.MaxInt64))
		if sx, sy := runner.ShakeOffset(); sx != 0 || sy != 0 || math.IsNaN(float64(sx)) || math.IsNaN(float64(sy)) {
			t.Fatalf("ShakeOffset after max dt = (%v, %v), want (0, 0)", sx, sy)
		}
		if _, _, ok := runner.FlashState("hero"); ok {
			t.Fatal("expected flash to expire after max dt")
		}
		// Second update drains particles spawned by the t=0 burst on the first update.
		runner.Update(200 * time.Millisecond)
		if ps := runner.PoolStats(); ps.OneShots != 0 || ps.Pooled != 1 {
			t.Fatalf("pool after max dt + drain = %+v, want OneShots=0 Pooled=1", ps)
		}
	})

	t.Run("stopSound panic still drains emitters and calls OnAnimationStop", func(t *testing.T) {
		set, err := cues.Parse([]byte(testCueSetYAML))
		if err != nil {
			t.Fatal(err)
		}
		animStopped := 0
		runner, err := cuefx.NewRunner(set, cuefx.Config{
			FS: testFS(),
			PlaySound: func(cues.Sound, cues.Event) func() {
				return func() { panic("audio device lost") }
			},
			OnAnimationStop: func(state string, _ cues.Event) {
				if state == "burning" {
					animStopped++
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runner.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventAdded, Step: 1})
		runner.Update(50 * time.Millisecond)

		var panicked any
		func() {
			defer func() { panicked = recover() }()
			runner.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventRemoved, Step: 2})
		}()
		if panicked == nil {
			t.Fatal("expected stopSound panic to propagate")
		}
		if animStopped != 1 {
			t.Fatalf("animStopped = %d, want 1", animStopped)
		}
		runner.Update(200 * time.Millisecond)
		if ps := runner.PoolStats(); ps.Active != 0 || ps.Draining != 0 || ps.Pooled != 1 {
			t.Fatalf("pool after stopSound panic = %+v, want Active=0 Draining=0 Pooled=1", ps)
		}
	})

	t.Run("re-entrant Reset inside ResolveAttach and idempotent unwatch", func(t *testing.T) {
		set, err := cues.Parse([]byte(testCueSetYAML))
		if err != nil {
			t.Fatal(err)
		}
		var runner *cuefx.Runner
		resetOnce := false
		runner, err = cuefx.NewRunner(set, cuefx.Config{
			FS: testFS(),
			ResolveAttach: func(target, attach string) (float32, float32, bool) {
				if !resetOnce && runner != nil && runner.Player().IsActive("cue.status.burning", "hero") {
					resetOnce = true
					runner.Reset(99)
				}
				return 10, 20, true
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runner.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventAdded, Step: 1})
		runner.Update(16 * time.Millisecond)
		if runner.Player().IsActive("cue.status.burning", "hero") {
			t.Fatal("expected re-entrant Reset to clear active cue")
		}
	})

	t.Run("pool cap and path traversal confinement", func(t *testing.T) {
		set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.hit.fire
    once: true
    particles:
      file: fx/hit.particles.yaml
  - tag: cue.hit.escape
    once: true
    particles:
      file: ../escape.particles.yaml
`))
		if err != nil {
			t.Fatal(err)
		}
		var gotErr error
		runner, err := cuefx.NewRunner(set, cuefx.Config{
			FS:                testFS(),
			MaxPooledEmitters: 2,
			OnError: func(_ cues.Event, err error) {
				gotErr = err
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i := range 4 {
			runner.Dispatch(cues.Event{Tag: "cue.hit.fire", Target: "foe", Instance: string(rune('a' + i)), Kind: cues.EventExecuted, Step: 1})
		}
		runner.Update(20 * time.Millisecond)
		runner.Update(200 * time.Millisecond)
		if ps := runner.PoolStats(); ps.OneShots != 0 || ps.Pooled != 2 || ps.Created != 4 {
			t.Fatalf("capped pool = %+v, want OneShots=0 Pooled=2 Created=4", ps)
		}

		runner.Dispatch(cues.Event{Tag: "cue.hit.escape", Target: "foe", Kind: cues.EventExecuted, Step: 2})
		if gotErr == nil {
			t.Fatal("expected invalid path traversal particles.file to report error")
		}
	})

	t.Run("steady-state Update allocates zero times with active cues", func(t *testing.T) {
		set, err := cues.Parse([]byte(testCueSetYAML))
		if err != nil {
			t.Fatal(err)
		}
		runner, err := cuefx.NewRunner(set, cuefx.Config{
			FS: testFS(),
			ResolveAttach: func(string, string) (float32, float32, bool) {
				return 10, 20, true
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runner.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventAdded, Step: 1})
		// Warm up internal emitter particle buffers.
		for range 10 {
			runner.Update(16 * time.Millisecond)
		}
		allocs := testing.AllocsPerRun(20, func() {
			runner.Update(16 * time.Millisecond)
		})
		if allocs != 0 {
			t.Fatalf("steady-state Update allocs = %v, want 0", allocs)
		}
	})
}
