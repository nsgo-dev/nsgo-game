package particles_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

func TestEffectPlayerFiniteCompletionAndOnFinished(t *testing.T) {
	// Reproduction from issue #4568: finite 2D effect must stop playing once emission ends and all particles die.
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 50ms
      lifetimeMax: 50ms
    duration: 200ms
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}

	finishedCount := 0
	p.OnFinished(func() { finishedCount++ })

	if p.Playing() || p.Finished() {
		t.Fatalf("before Play: Playing=%v Finished=%v, want false false", p.Playing(), p.Finished())
	}

	p.Play(0, 0)
	if !p.Playing() || !p.Emitting() || p.Finished() {
		t.Fatalf("right after Play: Playing=%v Emitting=%v Finished=%v, want true true false", p.Playing(), p.Emitting(), p.Finished())
	}

	for range 100 {
		p.Update(10 * time.Millisecond)
	}
	if p.TotalCount() != 0 || p.Playing() || p.Emitting() || !p.Finished() {
		t.Fatalf("after 1s: count=%d Playing=%v Emitting=%v Finished=%v, want 0 false false true", p.TotalCount(), p.Playing(), p.Emitting(), p.Finished())
	}
	if finishedCount != 1 {
		t.Fatalf("OnFinished fired %d times, want 1", finishedCount)
	}

	// Further updates do not re-fire OnFinished.
	p.Update(50 * time.Millisecond)
	if finishedCount != 1 {
		t.Fatalf("OnFinished fired %d times after extra Update, want 1", finishedCount)
	}

	// Second Play resets Finished and fires OnFinished once again.
	p.Play(0, 0)
	if !p.Playing() || p.Finished() {
		t.Fatalf("after second Play: Playing=%v Finished=%v, want true false", p.Playing(), p.Finished())
	}
	for range 100 {
		p.Update(10 * time.Millisecond)
	}
	if !p.Finished() || p.Playing() || finishedCount != 2 {
		t.Fatalf("after second play: Playing=%v Finished=%v finishedCount=%d, want false true 2", p.Playing(), p.Finished(), finishedCount)
	}
}

func TestEffectPlayerTotalCountIncludes3DAndCompletes(t *testing.T) {
	// Reproduction from issue #4568: 3D-only effect must report live count in TotalCount and finish once drained.
	const data = `version: 1
emitters3d:
  - config:
      rate: 100
      lifetimeMin: 50ms
      lifetimeMax: 50ms
    duration: 200ms
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}

	finished := 0
	p.OnFinished(func() { finished++ })

	p.Play(0, 0)
	p.Update(50 * time.Millisecond)
	if p.TotalCount() == 0 {
		t.Fatalf("TotalCount after 50ms = 0, want > 0 (3D count=%d)", p.Emitters3D()[0].Count())
	}
	if p.TotalCount() != p.Emitters3D()[0].TotalCount() {
		t.Fatalf("TotalCount = %d, want %d", p.TotalCount(), p.Emitters3D()[0].TotalCount())
	}
	if p.Finished() {
		t.Fatal("Finished should be false while 3D particles are alive")
	}

	for range 50 {
		p.Update(10 * time.Millisecond)
	}
	if p.TotalCount() != 0 || p.Playing() || !p.Finished() || finished != 1 {
		t.Fatalf("after drain: count=%d Playing=%v Finished=%v finished=%d, want 0 false true 1", p.TotalCount(), p.Playing(), p.Finished(), finished)
	}
}

func TestEffectPlayerStopVsStopAndClear(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 200ms
      lifetimeMax: 200ms
      trail:
        maxPoints: 8
        lifetime: 0.3
        width: 2
      subEmitters:
        - trigger: birth
          burstCount: 2
          config:
            lifetimeMin: 200ms
            lifetimeMax: 200ms
emitters3d:
  - config:
      rate: 100
      lifetimeMin: 200ms
      lifetimeMax: 200ms
      trail:
        maxPoints: 8
        lifetime: 300ms
        width: 0.2
      subEmitters:
        - mode: atStart
          amount: 2
          config:
            lifetimeMin: 200ms
            lifetimeMax: 200ms
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}

	// Stop() lets live particles age out and then fires OnFinished.
	p1, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	fin1 := 0
	p1.OnFinished(func() { fin1++ })
	p1.Play(0, 0)
	p1.Update(50 * time.Millisecond)
	if p1.TotalCount() == 0 {
		t.Fatal("expected live particles before Stop")
	}
	p1.Stop()
	if p1.Playing() {
		t.Fatal("Playing() should be false after Stop")
	}
	if p1.TotalCount() == 0 || p1.Finished() {
		t.Fatalf("right after Stop: count=%d Finished=%v, want >0 false", p1.TotalCount(), p1.Finished())
	}
	for range 100 {
		p1.Update(20 * time.Millisecond)
	}
	if p1.TotalCount() != 0 || !p1.Finished() || fin1 != 1 {
		t.Fatalf("after Stop drain: count=%d Finished=%v fin1=%d, want 0 true 1", p1.TotalCount(), p1.Finished(), fin1)
	}

	// StopAndClear() clears 2D, 3D, sub-emitters, and trails in the same frame.
	p2, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	p2.Play(0, 0)
	p2.Update(50 * time.Millisecond)
	p2.Update(50 * time.Millisecond)
	if p2.TotalCount() == 0 {
		t.Fatal("expected live particles before StopAndClear")
	}
	p2.StopAndClear()
	if p2.TotalCount() != 0 || p2.Playing() || !p2.Finished() {
		t.Fatalf("after StopAndClear: count=%d Playing=%v Finished=%v, want 0 false true", p2.TotalCount(), p2.Playing(), p2.Finished())
	}
	if p2.Emitters()[0].Active() || p2.Emitters3D()[0].Active() || p2.Emitters3D()[0].TrailCount() != 0 {
		t.Fatalf("after StopAndClear: 2D active=%v 3D active=%v 3D trails=%d", p2.Emitters()[0].Active(), p2.Emitters3D()[0].Active(), p2.Emitters3D()[0].TrailCount())
	}
}

func TestEffectPlayerLoopingReplaysIdentically(t *testing.T) {
	const data = `version: 1
loop: true
duration: 1s
emitters:
  - delay: 100ms
    duration: 200ms
    config:
      seed: 42
      rate: 0
      bursts:
        - time: 0s
          count: 5
      lifetimeMin: 300ms
      lifetimeMax: 300ms
      speedMin: 10
      speedMax: 50
      angleMin: 0
      angleMax: 6.283185
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	p.Play(0, 0)

	// Step 200ms into cycle 0 (burst fired at 100ms, particles are 100ms old).
	for range 20 {
		p.Update(10 * time.Millisecond)
	}
	snap0 := append([]particles.Particle(nil), p.Emitters()[0].Particles()...)
	if len(snap0) != 5 {
		t.Fatalf("cycle 0 count = %d, want 5", len(snap0))
	}

	// Advance 1s to the exact same offset (200ms) in cycle 1.
	for range 100 {
		p.Update(10 * time.Millisecond)
	}
	if !p.Playing() || p.Finished() {
		t.Fatalf("looping effect should stay Playing: Playing=%v Finished=%v", p.Playing(), p.Finished())
	}
	snap1 := append([]particles.Particle(nil), p.Emitters()[0].Particles()...)
	if len(snap1) != len(snap0) {
		t.Fatalf("cycle 1 count = %d, want %d", len(snap1), len(snap0))
	}
	for i := range snap0 {
		if snap0[i].X != snap1[i].X || snap0[i].Y != snap1[i].Y || snap0[i].VX != snap1[i].VX || snap0[i].VY != snap1[i].VY || snap0[i].Age != snap1[i].Age {
			t.Fatalf("particle %d differs between cycle 0 and cycle 1:\n  c0=%+v\n  c1=%+v", i, snap0[i], snap1[i])
		}
	}
}

func TestPrewarmEquivalenceAndSilentCallbacks(t *testing.T) {
	// 1. Effect with 2D + 3D emitters and death events: prewarm: 500ms must match Play + fixed-step Update(DefaultPrewarmStep) for 500ms, with zero OnEvent callbacks during prewarm.
	const effectYAML = `version: 1
prewarm: 500ms
emitters:
  - config:
      seed: 7
      rate: 60
      lifetimeMin: 200ms
      lifetimeMax: 200ms
      speedMin: 20
      speedMax: 40
    events:
      death: true
emitters3d:
  - config:
      seed: 7
      rate: 60
      lifetimeMin: 200ms
      lifetimeMax: 200ms
      speedMin: 1
      speedMax: 2
`
	prewarmedEff, err := particles.UnmarshalEffectYAML([]byte(effectYAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	manualEff := prewarmedEff
	manualEff.Prewarm = 0

	pPre, err := particles.NewEffectPlayer(&prewarmedEff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer prewarmed: %v", err)
	}
	prewarmEvents := 0
	pPre.OnEvent(func(particles.Event) { prewarmEvents++ })
	pPre.Play(10, 20)
	if prewarmEvents != 0 {
		t.Fatalf("OnEvent fired %d times during prewarm, want 0", prewarmEvents)
	}

	pMan, err := particles.NewEffectPlayer(&manualEff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer manual: %v", err)
	}
	pMan.Play(10, 20)
	for rem := 500 * time.Millisecond; rem > 0; {
		dt := min(rem, particles.DefaultPrewarmStep)
		pMan.Update(dt)
		rem -= dt
	}

	if pPre.TotalCount() == 0 || pPre.TotalCount() != pMan.TotalCount() {
		t.Fatalf("prewarm TotalCount = %d, manual = %d", pPre.TotalCount(), pMan.TotalCount())
	}
	g2Pre, g2Man := pPre.Emitters()[0].Particles(), pMan.Emitters()[0].Particles()
	if len(g2Pre) != len(g2Man) {
		t.Fatalf("2D particle count mismatch: pre=%d man=%d", len(g2Pre), len(g2Man))
	}
	for i := range g2Pre {
		if g2Pre[i].X != g2Man[i].X || g2Pre[i].Y != g2Man[i].Y || g2Pre[i].Age != g2Man[i].Age {
			t.Fatalf("2D particle %d mismatch: pre=%+v man=%+v", i, g2Pre[i], g2Man[i])
		}
	}
	g3Pre, g3Man := pPre.Emitters3D()[0].Particles(), pMan.Emitters3D()[0].Particles()
	if len(g3Pre) != len(g3Man) {
		t.Fatalf("3D particle count mismatch: pre=%d man=%d", len(g3Pre), len(g3Man))
	}
	for i := range g3Pre {
		if g3Pre[i].Position != g3Man[i].Position || g3Pre[i].Age != g3Man[i].Age {
			t.Fatalf("3D particle %d mismatch: pre=%+v man=%+v", i, g3Pre[i], g3Man[i])
		}
	}

	// 2. Standalone 2D emitter YAML with prewarm.
	const em2DYAML = `version: 1
rate: 60
prewarm: 300ms
lifetimeMin: 500ms
lifetimeMax: 500ms
speedMin: 10
speedMax: 30
seed: 99
`
	cfg2D, err := particles.UnmarshalConfigYAML([]byte(em2DYAML))
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	em2DPre := particles.NewEmitter(cfg2D)
	cfg2DNoPre := cfg2D
	cfg2DNoPre.Prewarm = 0
	em2DMan := particles.NewEmitter(cfg2DNoPre)
	for rem := 300 * time.Millisecond; rem > 0; {
		dt := min(rem, particles.DefaultPrewarmStep)
		em2DMan.Update(dt)
		rem -= dt
	}
	if em2DPre.Count() == 0 || em2DPre.Count() != em2DMan.Count() {
		t.Fatalf("2D standalone prewarm count=%d manual=%d", em2DPre.Count(), em2DMan.Count())
	}

	// 3. Standalone 3D emitter YAML with prewarm.
	const em3DYAML = `version: 1
rate: 60
prewarm: 300ms
lifetimeMin: 500ms
lifetimeMax: 500ms
speedMin: 1
speedMax: 3
seed: 99
`
	cfg3D, err := particles.UnmarshalConfig3DYAML([]byte(em3DYAML))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	em3DPre := particles.NewEmitter3D(cfg3D)
	cfg3DNoPre := cfg3D
	cfg3DNoPre.Prewarm = 0
	em3DMan := particles.NewEmitter3D(cfg3DNoPre)
	for rem := 300 * time.Millisecond; rem > 0; {
		dt := min(rem, particles.DefaultPrewarmStep)
		em3DMan.Step(dt)
		rem -= dt
	}
	if em3DPre.Count() == 0 || em3DPre.Count() != em3DMan.Count() {
		t.Fatalf("3D standalone prewarm count=%d manual=%d", em3DPre.Count(), em3DMan.Count())
	}
}

func TestPauseSpeedScaleSeekAndDelay(t *testing.T) {
	const data = `version: 1
delay: 100ms
emitters:
  - config:
      seed: 11
      rate: 50
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 30
      speedMax: 30
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}

	// Delay holds emission until 100ms.
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	p.Play(0, 0)
	p.Update(50 * time.Millisecond)
	if p.TotalCount() != 0 {
		t.Fatalf("count during delay = %d, want 0", p.TotalCount())
	}
	p.Update(150 * time.Millisecond)
	if p.TotalCount() == 0 {
		t.Fatal("expected particles after delay")
	}

	// SetPaused freezes positions and Elapsed.
	elapsedBefore := p.Elapsed()
	posBefore := p.Emitters()[0].Particles()[0].X
	p.SetPaused(true)
	if !p.Paused() {
		t.Fatal("Paused() should be true")
	}
	p.Update(100 * time.Millisecond)
	if p.Elapsed() != elapsedBefore {
		t.Fatalf("Elapsed changed while paused: %v -> %v", elapsedBefore, p.Elapsed())
	}
	if p.Emitters()[0].Particles()[0].X != posBefore {
		t.Fatalf("particle X moved while paused: %v -> %v", posBefore, p.Emitters()[0].Particles()[0].X)
	}
	p.SetPaused(false)

	// SetSpeedScale(0.5) over 2s equals normal speed over 1s.
	eNoDelay := e
	eNoDelay.Delay = 0
	pSlow, _ := particles.NewEffectPlayer(&eNoDelay, particles.EffectFiles{})
	pNorm, _ := particles.NewEffectPlayer(&eNoDelay, particles.EffectFiles{})
	pSlow.SetSpeedScale(0.5)
	pSlow.Play(0, 0)
	pNorm.Play(0, 0)
	for range 100 {
		pSlow.Update(20 * time.Millisecond) // 2s wall time * 0.5 = 1s sim time (10ms per step)
		pNorm.Update(10 * time.Millisecond) // 1s wall time * 1.0 = 1s sim time (10ms per step)
	}
	if pSlow.Elapsed() != pNorm.Elapsed() || pSlow.Elapsed() != time.Second {
		t.Fatalf("Elapsed slow=%v norm=%v, want 1s", pSlow.Elapsed(), pNorm.Elapsed())
	}
	psSlow, psNorm := pSlow.Emitters()[0].Particles(), pNorm.Emitters()[0].Particles()
	if len(psSlow) != len(psNorm) || len(psSlow) == 0 {
		t.Fatalf("count slow=%d norm=%d", len(psSlow), len(psNorm))
	}
	for i := range psSlow {
		if psSlow[i].X != psNorm[i].X || psSlow[i].Y != psNorm[i].Y {
			t.Fatalf("particle %d slow=%+v norm=%+v", i, psSlow[i], psNorm[i])
		}
	}

	// Seek replays deterministically to t.
	pSeek, _ := particles.NewEffectPlayer(&eNoDelay, particles.EffectFiles{})
	pSeek.Seek(time.Second, 10*time.Millisecond)
	if pSeek.Elapsed() != time.Second || pSeek.TotalCount() != pNorm.TotalCount() {
		t.Fatalf("Seek elapsed=%v count=%d, want 1s %d", pSeek.Elapsed(), pSeek.TotalCount(), pNorm.TotalCount())
	}
}

func TestEmitter2DActiveAndIsEmitting(t *testing.T) {
	em := particles.NewEmitter(particles.Config{
		Rate:        0,
		Bursts:      []particles.Burst{{Time: 0, Count: 2, Cycles: 1}},
		LifetimeMin: 50 * time.Millisecond,
		LifetimeMax: 50 * time.Millisecond,
	})
	if em.Active() {
		t.Fatal("fresh emitter should not be Active")
	}
	if !em.IsEmitting() {
		t.Fatal("emitter with pending burst should report IsEmitting == true")
	}
	em.Update(10 * time.Millisecond)
	if !em.Active() {
		t.Fatal("emitter with live particles should be Active")
	}
	if em.IsEmitting() {
		t.Fatal("emitter with exhausted burst and Rate=0 should report IsEmitting == false")
	}
	em.SetPaused(true)
	em.Update(100 * time.Millisecond)
	if !em.Active() {
		t.Fatal("paused emitter should keep particles alive")
	}
	em.SetPaused(false)
	em.Update(100 * time.Millisecond)
	if em.Active() {
		t.Fatal("expired emitter should not be Active")
	}
}

func TestEffectLifecycleYAMLRoundTripAndValidation(t *testing.T) {
	// New fields round-trip cleanly.
	const src = `version: 1
loop: true
duration: 3s
delay: 250ms
prewarm: 1.5s
speedScale: 0.75
onFinished: destroy
emitters:
  - config:
      rate: 20
      prewarm: 500ms
`
	eff, err := particles.UnmarshalEffectYAML([]byte(src))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	out, err := particles.MarshalEffectYAML(eff)
	if err != nil {
		t.Fatalf("MarshalEffectYAML: %v", err)
	}
	eff2, err := particles.UnmarshalEffectYAML(out)
	if err != nil {
		t.Fatalf("re-UnmarshalEffectYAML: %v\n%s", err, out)
	}
	if eff2.Loop != true || eff2.Duration != 3*time.Second || eff2.Delay != 250*time.Millisecond || eff2.Prewarm != 1500*time.Millisecond || eff2.SpeedScale != 0.75 || eff2.OnFinished != "destroy" {
		t.Fatalf("round-trip mismatch: %+v", eff2)
	}
	if eff2.Emitters[0].Config.Prewarm != 500*time.Millisecond {
		t.Fatalf("inline prewarm = %v, want 500ms", eff2.Emitters[0].Config.Prewarm)
	}

	// Old effect file without lifecycle fields round-trips byte-for-byte.
	const oldSrc = `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: point
      rate: 20
`
	oldEff, err := particles.UnmarshalEffectYAML([]byte(oldSrc))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML old: %v", err)
	}
	oldOut, err := particles.MarshalEffectYAML(oldEff)
	if err != nil {
		t.Fatalf("MarshalEffectYAML old: %v", err)
	}
	if string(oldOut) != oldSrc {
		t.Fatalf("old effect YAML changed:\ngot:\n%s\nwant:\n%s", oldOut, oldSrc)
	}

	// Unknown and invalid fields are refused.
	for _, bad := range []string{
		"version: 1\nunknownLifecycle: true\nemitters:\n  - config:\n      rate: 1\n",
		"version: 1\nduration: -1s\nemitters:\n  - config:\n      rate: 1\n",
		"version: 1\nprewarm: -1s\nemitters:\n  - config:\n      rate: 1\n",
		"version: 1\nspeedScale: -1\nemitters:\n  - config:\n      rate: 1\n",
		"version: 1\nonFinished: explode\nemitters:\n  - config:\n      rate: 1\n",
	} {
		if _, err := particles.UnmarshalEffectYAML([]byte(bad)); err == nil {
			t.Errorf("expected error for invalid YAML:\n%s", bad)
		} else if strings.Contains(bad, "unknownLifecycle") && !strings.Contains(err.Error(), "unknownLifecycle") {
			t.Errorf("unexpected error for unknown field: %v", err)
		}
	}
}

func TestSimulateSilentIgnoresSpeedScale(t *testing.T) {
	// EffectPlayer: Prewarm, Seek, Simulate must not be frozen or distorted by SpeedScale 0 or 0.5, and must restore SpeedScale afterward.
	const data = `version: 1
prewarm: 200ms
speedScale: 0.5
emitters:
  - config:
      seed: 13
      rate: 60
      lifetimeMin: 1s
      lifetimeMax: 1s
      speedMin: 20
      speedMax: 20
`
	eff, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	refEff := eff
	refEff.Prewarm = 0
	refEff.SpeedScale = 1

	pRef, err := particles.NewEffectPlayer(&refEff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer ref: %v", err)
	}
	pRef.Play(0, 0)
	for rem := 200 * time.Millisecond; rem > 0; {
		dt := min(rem, particles.DefaultPrewarmStep)
		pRef.Update(dt)
		rem -= dt
	}

	pPre, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer pre: %v", err)
	}
	pPre.Play(0, 0)
	if pPre.SpeedScale() != 0.5 {
		t.Fatalf("SpeedScale after Play = %v, want 0.5", pPre.SpeedScale())
	}
	if pPre.Elapsed() != 200*time.Millisecond || pPre.TotalCount() != pRef.TotalCount() {
		t.Fatalf("Prewarm with speedScale=0.5: elapsed=%v count=%d, want 200ms %d", pPre.Elapsed(), pPre.TotalCount(), pRef.TotalCount())
	}

	// SpeedScale == 0 must not freeze Seek or Simulate.
	pPre.SetSpeedScale(0)
	pPre.Seek(200*time.Millisecond, particles.DefaultPrewarmStep)
	if pPre.SpeedScale() != 0 {
		t.Fatalf("SpeedScale after Seek = %v, want 0", pPre.SpeedScale())
	}
	if pPre.Elapsed() != 200*time.Millisecond || pPre.TotalCount() != pRef.TotalCount() {
		t.Fatalf("Seek with speedScale=0: elapsed=%v count=%d, want 200ms %d", pPre.Elapsed(), pPre.TotalCount(), pRef.TotalCount())
	}
	pPre.Simulate(100*time.Millisecond, particles.DefaultPrewarmStep)
	if pPre.SpeedScale() != 0 || pPre.Elapsed() != 300*time.Millisecond {
		t.Fatalf("Simulate with speedScale=0: scale=%v elapsed=%v, want 0 300ms", pPre.SpeedScale(), pPre.Elapsed())
	}

	// Standalone 2D Emitter and 3D Emitter3D with SpeedScale == 0 and 0.5.
	em2 := particles.NewEmitter(particles.Config{Seed: 5, Rate: 60, LifetimeMin: time.Second, LifetimeMax: time.Second})
	em2.SetSpeedScale(0)
	em2.Seek(200*time.Millisecond, particles.DefaultPrewarmStep)
	if em2.Count() == 0 || em2.SpeedScale() != 0 {
		t.Fatalf("2D Seek with speedScale=0: count=%d scale=%v", em2.Count(), em2.SpeedScale())
	}
	em2.SetSpeedScale(0.5)
	before2 := em2.Count()
	em2.Simulate(200*time.Millisecond, particles.DefaultPrewarmStep)
	if em2.Count() <= before2 || em2.SpeedScale() != 0.5 {
		t.Fatalf("2D Simulate with speedScale=0.5: count=%d->%d scale=%v", before2, em2.Count(), em2.SpeedScale())
	}

	em3 := particles.NewEmitter3D(particles.Emitter3DConfig{Seed: 5, Rate: 60, LifetimeMin: time.Second, LifetimeMax: time.Second})
	em3.SetSpeedScale(0)
	em3.Seek(200*time.Millisecond, particles.DefaultPrewarmStep)
	if em3.Count() == 0 || em3.SpeedScale() != 0 {
		t.Fatalf("3D Seek with speedScale=0: count=%d scale=%v", em3.Count(), em3.SpeedScale())
	}
	em3.SetSpeedScale(0.5)
	before3 := em3.Count()
	em3.Simulate(200*time.Millisecond, particles.DefaultPrewarmStep)
	if em3.Count() <= before3 || em3.SpeedScale() != 0.5 {
		t.Fatalf("3D Simulate with speedScale=0.5: count=%d->%d scale=%v", before3, em3.Count(), em3.SpeedScale())
	}
}

func TestNewEffectPlayerDoesNotPrematurelyPrewarm(t *testing.T) {
	const data = `version: 1
prewarm: 300ms
emitters:
  - config:
      rate: 60
      prewarm: 300ms
      lifetimeMin: 1s
      lifetimeMax: 1s
emitters3d:
  - config:
      rate: 60
      prewarm: 300ms
      lifetimeMin: 1s
      lifetimeMax: 1s
`
	eff, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	p, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	if p.TotalCount() != 0 || p.Playing() {
		t.Fatalf("before Play: TotalCount=%d Playing=%v, want 0 false", p.TotalCount(), p.Playing())
	}
}

func TestEffectPlayerCompletesWhenQualityDropsMidPlay(t *testing.T) {
	const data = `version: 1
emitters:
  - minQuality: high
    duration: 200ms
    config:
      rate: 100
      lifetimeMin: 50ms
      lifetimeMax: 50ms
emitters3d:
  - minQuality: high
    duration: 200ms
    config:
      rate: 100
      lifetimeMin: 50ms
      lifetimeMax: 50ms
`
	eff, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	p, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	finished := 0
	p.OnFinished(func() { finished++ })
	p.Play(0, 0)
	p.Update(50 * time.Millisecond)
	if p.TotalCount() == 0 {
		t.Fatal("expected live particles at High quality")
	}

	// Drop quality below minQuality mid-play; disallowed emitters stay frozen while the finite effect completes once its window ends.
	p.SetQuality(0) // quality.Low
	for range 20 {
		p.Update(10 * time.Millisecond)
	}
	if p.Playing() || !p.Finished() || finished != 1 {
		t.Fatalf("after quality drop: Playing=%v Finished=%v finished=%d, want false true 1", p.Playing(), p.Finished(), finished)
	}
}
