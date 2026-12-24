package animclip_test

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCaptureOnNestedClipSeekBeforePlayReverseAndStateMachineSyncBlend(t *testing.T) {
	// 1. Seek(0) before Play captures live value instead of overwriting with fallback.
	capClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0.2, value: 100}
      - {time: 0.4, value: 200}
`))
	if err != nil {
		t.Fatal(err)
	}
	built := buildRootMotionTestScene(t)
	hero := built.Object("hero")
	hero.Doc.X = 20
	hero.Sync()

	pSeek, err := animclip.NewPlayer(capClip, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	pSeek.Seek(0)
	if !(math.Abs(float64(hero.Doc.X)-20) <= 1e-4) {
		t.Fatalf("Seek(0) before Play overwrote live x to %v, want 20", hero.Doc.X)
	}
	pSeek.Play()
	pSeek.Update(100 * time.Millisecond)
	if !(math.Abs(float64(hero.Doc.X)-60) <= 1e-4) {
		t.Fatalf("Seek(0); Play(); Update(0.1s) x = %v, want 60", hero.Doc.X)
	}

	// 2. Reverse SetSpeed(-1); Seek(Length); Play() captures live value before posing Length.
	builtRev := buildRootMotionTestScene(t)
	heroRev := builtRev.Object("hero")
	heroRev.Doc.X = 20
	heroRev.Sync()

	pRev, err := animclip.NewPlayer(capClip, nil, animclip.BindScene(builtRev, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	pRev.SetSpeed(-1)
	pRev.Seek(pRev.Length()) // poses 200 after capturing 20
	pRev.Play()
	pRev.Update(300 * time.Millisecond) // moves 0.4s -> 0.1s (midpoint of capture [20..100] = 60)
	if !(math.Abs(float64(heroRev.Doc.X)-60) <= 1e-4) {
		t.Fatalf("reverse Seek(Length); Play() at 0.1s x = %v, want 60", heroRev.Doc.X)
	}

	// 3. Nested clip with Capture: true captures live runtime value on trigger.
	parentClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.5
clips:
  - {time: 0.1, target: weapon, clip: sub}
`))
	if err != nil {
		t.Fatal(err)
	}
	subClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0.2, value: 110}
`))
	if err != nil {
		t.Fatal(err)
	}
	builtNest := buildRootMotionTestScene(t)
	weapon := builtNest.Object("weapon")
	weapon.Doc.X = 30
	weapon.Sync()

	pNest, err := animclip.NewPlayer(parentClip, nil, animclip.BindScene(builtNest, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	pNest.WithClips(animclip.ClipMap{"sub": subClip})
	pNest.Play()
	// Single step crossing trigger at 0.1s to 0.2s -> overshoot 0.1s into subClip capture [30..110] = 70.
	pNest.Update(200 * time.Millisecond)
	if !(math.Abs(float64(weapon.Doc.X)-70) <= 1e-4) {
		t.Fatalf("nested Capture track x at 0.1s overshoot = %v, want 70", weapon.Doc.X)
	}

	// 4. StateMachine switch: sync (phase > 0) and blend1d/blend2d (mode: blend) with Capture: true.
	holdClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 40}, {time: 1, value: 40}]
`))
	if err != nil {
		t.Fatal(err)
	}
	syncCapClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0.5, value: 100}
      - {time: 1.0, value: 100}
`))
	if err != nil {
		t.Fatal(err)
	}
	blendCapA, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    capture: true
    keys: [{time: 0.5, value: 100}, {time: 1, value: 100}]
`))
	if err != nil {
		t.Fatal(err)
	}
	blendCapB, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    capture: true
    keys: [{time: 0.5, value: 200}, {time: 1, value: 200}]
`))
	if err != nil {
		t.Fatal(err)
	}
	smDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: hold
parameters:
  - {name: go_sync, type: bool, default: false}
  - {name: go_blend, type: bool, default: false}
  - {name: w, type: float, default: 0.5}
states:
  - {name: hold, clip: hold}
  - {name: sync_target, clip: sync_cap}
  - name: blend_target
    blend1d:
      param: w
      mode: blend
      samples:
        - {value: 0, clip: blend_a}
        - {value: 1, clip: blend_b}
transitions:
  - {from: hold, to: sync_target, when: go_sync, switch: sync}
  - {from: hold, to: blend_target, when: go_blend}
`))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"hold":     holdClip,
		"sync_cap": syncCapClip,
		"blend_a":  blendCapA,
		"blend_b":  blendCapB,
	}

	// Test switch: sync at phase = 0.25 -> capture 40, key[0] at 0.5 = 100 -> at 0.25s value = 70.
	builtSync := buildRootMotionTestScene(t)
	heroSync := builtSync.Object("hero")
	smSync, err := animclip.NewStateMachine(smDoc, clips, nil, animclip.BindScene(builtSync, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	smSync.Update(250 * time.Millisecond) // hold at phase 0.25, heroSync.Doc.X == 40
	smSync.SetBool("go_sync", true)
	smSync.Update(1 * time.Nanosecond) // transitions with switch: sync at phase ~0.25 -> captures 40, evaluates ~70
	if !(math.Abs(float64(heroSync.Doc.X)-70) <= 1e-2) {
		t.Fatalf("StateMachine switch:sync Capture x = %v, want ~70", heroSync.Doc.X)
	}

	// Test blend1d (mode: blend) with Capture: true -> captures 40 on entry; at t=0.25s: sampleA=70, sampleB=120 -> 50/50 blend = 95.
	builtBlend := buildRootMotionTestScene(t)
	heroBlend := builtBlend.Object("hero")
	smBlend, err := animclip.NewStateMachine(smDoc, clips, nil, animclip.BindScene(builtBlend, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	smBlend.SetFloat("w", 0.5)
	smBlend.SetBool("go_blend", true)
	smBlend.Update(250 * time.Millisecond)
	if !(math.Abs(float64(heroBlend.Doc.X)-95) <= 1e-2) {
		t.Fatalf("StateMachine blend1d Capture x at 250ms = %v, want 95", heroBlend.Doc.X)
	}
}

func TestRestoreBaselineSkipsRootMotionAxesWhileActive(t *testing.T) {
	built := buildRootMotionTestScene(t)
	hero := built.Object("hero")
	weapon := built.Object("weapon")

	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 0.2, value: 100}]
  - property: y
    keys: [{time: 0, value: 0}, {time: 0.2, value: 50}]
  - property: rotation
    keys: [{time: 0, value: 0}, {time: 0.2, value: 1.0}]
  - property: scaleX
    keys: [{time: 0, value: 1}, {time: 0.2, value: 2}]
  - property: alpha
    keys: [{time: 0, value: 1}, {time: 0.2, value: 0.25}]
  - target: weapon
    property: x
    keys: [{time: 0, value: 10}, {time: 0.2, value: 90}]
`))
	if err != nil {
		t.Fatal(err)
	}

	p, err := animclip.NewPlayer(clip, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	p.WithRootMotion("hero")
	p.CaptureBaseline()
	p.Play()
	p.Update(200 * time.Millisecond)

	// Simulate character controller applying extracted root motion to hero.
	dx, dy, dRot := p.ConsumeRootMotion()
	hero.Doc.X += float32(dx)
	hero.Doc.Y += float32(dy)
	hero.Doc.Rotation += float32(dRot)
	hero.Sync()

	// RestoreBaseline while WithRootMotion is active must NOT overwrite hero's x/y/rotation,
	// while restoring scaleX, alpha, and weapon's x.
	p.RestoreBaseline()
	if !(math.Abs(float64(hero.Doc.X)-300) <= 1e-4) || !(math.Abs(float64(hero.Doc.Y)-100) <= 1e-4) || !(math.Abs(float64(hero.Doc.Rotation)-1.5) <= 1e-4) {
		t.Fatalf("RestoreBaseline overwrote root-motion hero transform: (%v,%v,%v), want (300,100,1.5)", hero.Doc.X, hero.Doc.Y, hero.Doc.Rotation)
	}
	if !(math.Abs(float64(hero.Doc.EffectiveScaleX())-1) <= 1e-4) || !(math.Abs(float64(hero.Doc.EffectiveAlpha())-1) <= 1e-4) {
		t.Fatalf("RestoreBaseline did not restore non-root hero props: scaleX=%v alpha=%v", hero.Doc.EffectiveScaleX(), hero.Doc.EffectiveAlpha())
	}
	if !(math.Abs(float64(weapon.Doc.X)-10) <= 1e-4) {
		t.Fatalf("RestoreBaseline did not restore weapon.X: %v, want 10", weapon.Doc.X)
	}

	// After ClearRootMotion, RestoreBaseline restores hero's x/y/rotation too.
	p.ClearRootMotion()
	p.RestoreBaseline()
	if !(math.Abs(float64(hero.Doc.X)-200) <= 1e-4) || !(math.Abs(float64(hero.Doc.Y)-50) <= 1e-4) || !(math.Abs(float64(hero.Doc.Rotation)-0.5) <= 1e-4) {
		t.Fatalf("after ClearRootMotion RestoreBaseline transform = (%v,%v,%v), want (200,50,0.5)", hero.Doc.X, hero.Doc.Y, hero.Doc.Rotation)
	}
}

func TestRootMotionWrapBoundaryCuesPauseSeekAndReverse(t *testing.T) {
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 100}]
events:
  - {time: 0, name: seam}
  - {time: 1, name: end}
`))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Wrap-boundary cue calling Pause() produces no phantom delta.
	pPause, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pPause.WithRootMotion("")
	pPause.OnEvent = func(name string) {
		if name == "seam" {
			pPause.Pause()
		}
	}
	pPause.Seek(time.Second)
	pPause.Play()
	pPause.Update(400 * time.Millisecond)
	if dx, _, _ := pPause.ConsumeRootMotion(); dx != 0 {
		t.Fatalf("wrap-boundary Pause cue leaked phantom dx = %v, want 0", dx)
	}

	// 2. Wrap-boundary cue calling Seek() produces no phantom delta.
	pSeek, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pSeek.WithRootMotion("")
	pSeek.OnEvent = func(name string) {
		if name == "seam" {
			pSeek.Seek(200 * time.Millisecond)
		}
	}
	pSeek.Seek(time.Second)
	pSeek.Play()
	pSeek.Update(400 * time.Millisecond)
	if dx, _, _ := pSeek.ConsumeRootMotion(); dx != 0 {
		t.Fatalf("wrap-boundary Seek cue leaked phantom dx = %v, want 0", dx)
	}

	// 3. End-boundary cue reversing playback at t=1.0 during 0.7s + 0.5s step:
	// 0.7 -> 1.0 (+30) then reversed 1.0 -> 0.8 (-20) => net +10.
	pRev, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pRev.WithRootMotion("")
	reversedOnce := false
	pRev.OnEvent = func(name string) {
		if name == "end" && !reversedOnce {
			reversedOnce = true
			pRev.SetSpeed(-1)
		}
	}
	pRev.Seek(700 * time.Millisecond)
	pRev.Play()
	pRev.Update(500 * time.Millisecond)
	if dx, _, _ := pRev.ConsumeRootMotion(); !(math.Abs(dx-10) <= 1e-6) {
		t.Fatalf("end-boundary reverse cue net dx = %v, want 10 (+30 - 20)", dx)
	}
}

func TestStateMachineXFadeOvershootStepIndependenceAndOptions(t *testing.T) {
	// Nonlinear smooth clips expose any failure to split an overshooting xfade step at xf.duration.
	clipA, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0, interp: smooth}, {time: 1, value: 80}]
`))
	if err != nil {
		t.Fatal(err)
	}
	clipB, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0, interp: quad_in}, {time: 1, value: 200}]
`))
	if err != nil {
		t.Fatal(err)
	}
	smDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: a
parameters:
  - {name: go_b, type: bool, default: false}
states:
  - {name: a, clip: a}
  - {name: b, clip: b}
transitions:
  - {from: a, to: b, when: go_b, xfade: 0.2}
`))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{"a": clipA, "b": clipB}

	run := func(steps []time.Duration) (float64, float32) {
		built := buildRootMotionTestScene(t)
		hero := built.Object("hero")
		hero.Doc.X = 250
		sm, err := animclip.NewStateMachineWithOptions(smDoc, clips, nil, animclip.BindScene(built, "hero"), animclip.StateMachineOptions{
			RootMotionTarget: "hero",
		})
		if err != nil {
			t.Fatal(err)
		}
		// StateMachineOptions.RootMotionTarget must protect hero.Doc.X even during initial frame-0 Reset().
		if hero.Doc.X != 250 {
			t.Fatalf("NewStateMachineWithOptions overwrote hero.X on frame 0 to %v, want 250", hero.Doc.X)
		}
		sm.SetBool("go_b", true)
		var sum float64
		for _, dt := range steps {
			sm.Update(dt)
			dx, _, _ := sm.ConsumeRootMotion()
			sum += dx
		}
		return sum, hero.Doc.X
	}

	dxOne, xOne := run([]time.Duration{300 * time.Millisecond})
	dxSplit, xSplit := run([]time.Duration{200 * time.Millisecond, 100 * time.Millisecond})
	if !(math.Abs(dxOne-dxSplit) <= 1e-6) {
		t.Fatalf("xfade overshoot not step-size independent: single 300ms=%v vs 200ms+100ms=%v", dxOne, dxSplit)
	}
	if xOne != 250 || xSplit != 250 {
		t.Fatalf("hero.X mutated to %v / %v, want 250", xOne, xSplit)
	}
}

func TestTrimWAVOffsetLargeFloatNoOverflowAndStereoAndFallbackCache(t *testing.T) {
	// 1. Stereo 2-channel WAV: verify frame-aligned trimming at 0.25s.
	const sampleRate = 8000
	stereo := make([]float64, sampleRate*2) // 1 second stereo (L, R interleaved)
	for f := range sampleRate {
		if f < sampleRate/4 {
			stereo[f*2] = 0.1
			stereo[f*2+1] = -0.1
		} else {
			stereo[f*2] = 0.6
			stereo[f*2+1] = -0.4
		}
	}
	stereoWAV, err := sound.EncodeWAV(stereo, sampleRate, 2)
	if err != nil {
		t.Fatal(err)
	}
	trimmedStereoWAV, err := sound.EncodeWAV(stereo[(sampleRate/4)*2:], sampleRate, 2)
	if err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"sounds/stereo.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
variants:
  - {source: sfx/stereo.wav}
`)},
		"sfx/stereo.wav": &fstest.MapFile{Data: stereoWAV},
		"sounds/uri.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
variants:
  - {source: sfx/compressed.ogg}
`)},
	}

	// Include huge offset 1e16 (must skip cleanly, NOT overflow int to negative and fall back!),
	// valid stereo offset 0.25s, and non-WAV URI offset 0.2s triggered twice (fallback cache hit).
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.6
sounds:
  - {time: 0.05, sound: sounds/stereo.sound.yaml, offset: 1e16}
  - {time: 0.15, sound: sounds/stereo.sound.yaml, offset: 0.25}
  - {time: 0.25, sound: sounds/uri.sound.yaml, offset: 0.2, volume: 0.5, pitch: 1.2}
  - {time: 0.35, sound: sounds/uri.sound.yaml, offset: 0.2, volume: 0.75, pitch: 0.8}
`))
	if err != nil {
		t.Fatal(err)
	}

	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "test.animclip.offset.edge")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{
			string(stereoWAV):        time.Second,
			string(trimmedStereoWAV): 750 * time.Millisecond,
			"sfx/compressed.ogg":     time.Second,
		}
	})

	sourceCalls := 0
	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithMixer(mixer).WithSoundFS(fsys).WithAudioSource(func(path string) audio.Source {
		sourceCalls++
		if path == "sfx/stereo.wav" {
			return audio.Source{Data: stereoWAV}
		}
		return audio.Source{URI: path}
	})
	p.Play()
	for range 5 {
		app.Post(func() { p.Update(100 * time.Millisecond) })
		app.Settle()
	}

	// Sound 0: stereo trimmed WAV (key 0 offset=1e16 skipped cleanly, key 1 loaded trimmed stereo WAV).
	// Sound 1: URI fallback sound (key 2 loaded & cached fallback sentinel, key 3 reused fallback without re-resolving).
	if len(app.Sounds) != 2 {
		t.Fatalf("loaded %d sounds, want 2 (trimmed stereo + URI fallback)", len(app.Sounds))
	}
	dec, sr, ch, err := sound.DecodeWAV(app.Sounds[0].Source.Data)
	if err != nil || sr != sampleRate || ch != 2 || len(dec) != 6000*2 {
		t.Fatalf("trimmed stereo WAV = %d samples @ %dHz/%dch (err=%v), want 12000 @ 8000Hz/2ch", len(dec), sr, ch, err)
	}
	if !(math.Abs(dec[0]-0.6) <= 1e-3) || !(math.Abs(dec[1]-(-0.4)) <= 1e-3) {
		t.Fatalf("trimmed stereo first frame = (%v, %v), want (0.6, -0.4)", dec[0], dec[1])
	}
	if len(app.Sounds[1].Plays) != 2 {
		t.Fatalf("URI fallback plays = %d, want 2", len(app.Sounds[1].Plays))
	}
	// sourceCalls: key 0 (1), key 1 (1), key 2 offset check + base load (2), key 3 cached fallback + cached effect (0) => 4.
	if sourceCalls > 4 {
		t.Fatalf("WithAudioSource called %d times, want <= 4 (fallback sentinel should be cached)", sourceCalls)
	}

	// 2. Reverse playback triggers SoundKeys in reverse order with exact volume/pitch modulation.
	p.SetSpeed(-1)
	p.Seek(500 * time.Millisecond)
	p.Play()
	var revFired []string
	p.OnSound = func(path string) { revFired = append(revFired, path) }
	app.Post(func() { p.Update(450 * time.Millisecond) })
	app.Settle()
	wantRev := []string{"sounds/uri.sound.yaml", "sounds/uri.sound.yaml", "sounds/stereo.sound.yaml", "sounds/stereo.sound.yaml"}
	if !slices.Equal(revFired, wantRev) {
		t.Fatalf("reverse sound order = %v, want %v", revFired, wantRev)
	}
	// Key 3 (pitch 0.8) fired BEFORE key 2 (pitch 1.2) on reverse!
	uriPlays := app.Sounds[1].Plays
	if len(uriPlays) != 4 || !(math.Abs(float64(uriPlays[2].Rate)-0.8) <= 1e-5) || !(math.Abs(float64(uriPlays[3].Rate)-1.2) <= 1e-5) {
		t.Fatalf("reverse URI rates = (%v, %v), want (0.8, 1.2)", uriPlays[2].Rate, uriPlays[3].Rate)
	}
	app.Post(p.Close)
	app.Settle()
}

func TestExtractPhaseRootMotionO1MultiMillionCyclesAndTelescoping(t *testing.T) {
	runClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0, interp: smooth}, {time: 1, value: 10}]
  - property: rotation
    keys: [{time: 0, value: 0}, {time: 1, value: 8}]
`))
	if err != nil {
		t.Fatal(err)
	}
	smDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: loco
parameters:
  - {name: speed, type: float, default: 1}
states:
  - name: loco
    blend1d:
      param: speed
      mode: blend
      samples:
        - {value: 0, clip: run}
        - {value: 1, clip: run}
`))
	if err != nil {
		t.Fatal(err)
	}

	// Huge dt = 1,000,000 seconds (1 million cycles) must complete instantly in O(1) without overflow!
	smBig, err := animclip.NewStateMachineWithOptions(smDoc, animclip.ClipMap{"run": runClip}, nil, animclip.NoopBinder, animclip.StateMachineOptions{RootMotion: true})
	if err != nil {
		t.Fatal(err)
	}
	smBig.Update(1_000_000 * time.Second)
	dx, _, dRot := smBig.ConsumeRootMotion()
	if !(math.Abs(dx-10_000_000) <= 1e-3) || !(math.Abs(dRot-8_000_000) <= 1e-3) {
		t.Fatalf("1M cycles blend1d = (dx=%v, dRot=%v), want (1e7, 8e6)", dx, dRot)
	}

	// Telescoping across 60 uneven steps over 1 full second equals exact end - start (10, 8).
	smTele, err := animclip.NewStateMachineWithOptions(smDoc, animclip.ClipMap{"run": runClip}, nil, animclip.NoopBinder, animclip.StateMachineOptions{RootMotion: true})
	if err != nil {
		t.Fatal(err)
	}
	var sumX, sumRot float64
	for range 59 {
		smTele.Update(16666667 * time.Nanosecond)
		x, _, r := smTele.ConsumeRootMotion()
		sumX += x
		sumRot += r
	}
	smTele.Update(16666647 * time.Nanosecond)
	x, _, r := smTele.ConsumeRootMotion()
	sumX += x
	sumRot += r
	if !(math.Abs(sumX-10) <= 1e-6) || !(math.Abs(sumRot-8) <= 1e-6) {
		t.Fatalf("telescoping 60fps blend1d = (%v, %v), want (10, 8)", sumX, sumRot)
	}
}

func TestCapturePlusNoisePlusLinearExtrapolationNoLeak(t *testing.T) {
	// Key range [0.4..0.8] goes 100 -> 200 (linear slope = +250/s, so linear extrapolation at t=0.2 would be 50!).
	// With Capture: true starting from live value 0, capture curve at t=0.2 must be 50? Wait: pick live value 10!
	// Capture [0..0.4]: 10 -> 100, so at t=0.2 capture curve is 55.
	// Linear extrapolation at t=0.2 is 100 + (-0.2)*250 = 50 (difference of -50 from keys[0].Value=100!).
	// Old bug added (50 - 100) = -50 onto 55 -> ~5 instead of 55 + noise(0.2)!
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    capture: true
    extrapolate: linear
    keys:
      - {time: 0.4, value: 100}
      - {time: 0.8, value: 200}
    noise:
      amplitude: 4
      frequency: 3
      seed: 7
      octaves: 2
`))
	if err != nil {
		t.Fatal(err)
	}
	noiseRef := &resource.Track{
		Keys:  []resource.Key{{Time: 0, Value: 0}},
		Noise: clip.Tracks[0].Noise,
	}

	val := 10.0
	p, err := animclip.NewPlayer(clip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { val = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p.WithGetter(func(_ string, _ animclip.Property) (float64, bool) { return val, true })
	p.Play()
	p.Update(200 * time.Millisecond)

	want := 55.0 + float64(noiseRef.Eval(0.2))
	if !(math.Abs(val-want) <= 1e-4) {
		t.Fatalf("Capture+Noise+ExtrapolateLinear at 0.2s = %v, want %v (pure capture + noise, no slope leak)", val, want)
	}

	// Also verify root motion uses the same pure noise without slope leak!
	pRM, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pRM.WithGetter(func(_ string, _ animclip.Property) (float64, bool) { return 10.0, true })
	pRM.WithRootMotion("")
	pRM.Play()
	pRM.Update(200 * time.Millisecond)
	dx, _, _ := pRM.ConsumeRootMotion()
	wantStart := 10.0 + float64(noiseRef.Eval(0))
	wantDelta := want - wantStart
	if !(math.Abs(dx-wantDelta) <= 1e-4) {
		t.Fatalf("root motion Capture+Noise+ExtrapolateLinear dx = %v, want %v", dx, wantDelta)
	}
}

func TestOverlayLayerReplaceRootMotionInactiveBlendSampleCrossfadeAndNested(t *testing.T) {
	baseClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 100}]
  - property: y
    keys: [{time: 0, value: 0}, {time: 1, value: 50}]
`))
	if err != nil {
		t.Fatal(err)
	}
	// Overlay blend1d: sample 0 (active at w=0) drives ONLY y (NOT x!), sample 1 (inactive at w=0) drives x.
	onlyYClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: y
    keys: [{time: 0, value: 0}, {time: 1, value: 200}]
`))
	if err != nil {
		t.Fatal(err)
	}
	onlyXZeroClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 0}]
`))
	if err != nil {
		t.Fatal(err)
	}
	addClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 40}]
`))
	if err != nil {
		t.Fatal(err)
	}
	nestedSubDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: sub_move
states:
  - {name: sub_move, clip: base}
`))
	if err != nil {
		t.Fatal(err)
	}

	smDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: nested_base
parameters:
  - {name: bsel, type: float, default: 0}
  - {name: switch_xf, type: bool, default: false}
  - {name: add_w, type: float, default: 0}
states:
  - {name: nested_base, states: sub_sm}
layers:
  - name: rep_layer
    weight: 1
    mode: replace
    entry: bl
    states:
      - name: bl
        blend1d:
          param: bsel
          mode: blend
          samples:
            - {value: 0, clip: only_y}
            - {value: 1, clip: only_x_zero}
      - {name: idle_y, clip: only_y}
    transitions:
      - {from: bl, to: idle_y, when: switch_xf, xfade: 0.2}
  - name: add_layer
    weightParam: add_w
    mode: additive
    entry: add
    states:
      - {name: add, clip: add_x}
`))
	if err != nil {
		t.Fatal(err)
	}

	clips := animclip.ClipMap{
		"base":        baseClip,
		"only_y":      onlyYClip,
		"only_x_zero": onlyXZeroClip,
		"add_x":       addClip,
	}
	sm, err := animclip.NewStateMachineWithOptions(smDoc, clips, nil, animclip.NoopBinder, animclip.StateMachineOptions{
		States:     animclip.StatesMap{"sub_sm": nestedSubDoc},
		RootMotion: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// At bsel=0: only_x_zero has weight 0 (inactive!) so rep_layer drives ONLY y (200/s), NOT x!
	// Base nested sub-machine drives x=100/s, y=50/s. So over 0.1s: dx MUST stay 10 (NOT zeroed!), dy replaced to 20!
	sm.Update(100 * time.Millisecond)
	dx, dy, _ := sm.ConsumeRootMotion()
	if !(math.Abs(dx-10) <= 1e-6) || !(math.Abs(dy-20) <= 1e-6) {
		t.Fatalf("inactive blend sample replace = (%v, %v), want (10, 20)", dx, dy)
	}

	// At bsel=1: only_x_zero has weight 1 (active!) so rep_layer replaces x with 0 (and does NOT drive y, so base y=5 wins!).
	// Plus add_layer weight=0.5 adds +20/s to x -> over 0.1s: dx = 0 + 2 = 2, dy = 5.
	sm.SetFloat("bsel", 1)
	sm.SetFloat("add_w", 0.5)
	sm.Update(100 * time.Millisecond)
	dx, dy, _ = sm.ConsumeRootMotion()
	if !(math.Abs(dx-2) <= 1e-6) || !(math.Abs(dy-5) <= 1e-6) {
		t.Fatalf("active replace + additive = (%v, %v), want (2, 5)", dx, dy)
	}

	// Crossfade inside rep_layer from bl (bsel=1, drives x=0) to idle_y (drives y=200):
	// During xfade both fromState (x) and toState (y) are active -> x stays replaced (0) + add_layer (+2) = 2.
	sm.SetBool("switch_xf", true)
	sm.Update(100 * time.Millisecond)
	dx, _, _ = sm.ConsumeRootMotion()
	if !(math.Abs(dx-2) <= 1e-6) {
		t.Fatalf("crossfading replace overlay dx = %v, want 2", dx)
	}
}

func TestNestedClipRootMotionPropagationAndBlend2DAndInterruptedXFade(t *testing.T) {
	// 1. Nested clip inherits WithRootMotion and aggregates deltas into parent player without overwriting target.
	parentClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 0.4, value: 40}]
clips:
  - {time: 0.1, target: "", clip: sub_self}
  - {time: 0.1, target: weapon, clip: sub_weapon}
`))
	if err != nil {
		t.Fatal(err)
	}
	subSelf, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: y
    keys: [{time: 0, value: 0}, {time: 0.2, value: 20}]
`))
	if err != nil {
		t.Fatal(err)
	}
	subWeapon, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: x
    keys: [{time: 0, value: 10}, {time: 0.2, value: 70}]
`))
	if err != nil {
		t.Fatal(err)
	}

	built := buildRootMotionTestScene(t)
	hero := built.Object("hero")
	weapon := built.Object("weapon")

	p, err := animclip.NewPlayer(parentClip, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	p.WithClips(animclip.ClipMap{"sub_self": subSelf, "sub_weapon": subWeapon}).WithRootMotion("hero")
	p.Play()
	p.Update(300 * time.Millisecond) // parent x: 0->30; sub_self runs 0.2s (y: 0->20); sub_weapon runs 0.2s (weapon.X -> 70)
	dx, dy, _ := p.ConsumeRootMotion()
	if !(math.Abs(dx-30) <= 1e-6) || !(math.Abs(dy-20) <= 1e-6) {
		t.Fatalf("nested root motion = (%v, %v), want (30, 20)", dx, dy)
	}
	if hero.Doc.X != 200 || hero.Doc.Y != 50 {
		t.Fatalf("nested clip overwrote hero transform to (%v, %v), want (200, 50)", hero.Doc.X, hero.Doc.Y)
	}
	if !(math.Abs(float64(weapon.Doc.X)-70) <= 1e-4) {
		t.Fatalf("weapon.X = %v, want 70 (non-root target still driven)", weapon.Doc.X)
	}

	// 2. Blend2D root motion + interrupted crossfade (frozenFrom != nil).
	rightClip, _ := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 100}]
`))
	upClip, _ := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: y
    keys: [{time: 0, value: 0}, {time: 1, value: -100}]
`))
	idleClip, _ := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 0}]
`))
	smDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b2d
parameters:
  - {name: mx, type: float, default: 0.5}
  - {name: my, type: float, default: 0.5}
  - {name: to_r, type: bool, default: false}
  - {name: to_u, type: bool, default: false}
states:
  - name: b2d
    blend2d:
      x: mx
      y: my
      mode: blend
      samples:
        - {x: 0, y: 0, clip: idle}
        - {x: 1, y: 0, clip: right}
        - {x: 0, y: 1, clip: up}
  - {name: right, clip: right}
  - {name: up, clip: up}
transitions:
  - {from: b2d, to: right, when: to_r, xfade: 0.2}
  - {from: right, to: up, when: to_u, xfade: 0.2}
`))
	if err != nil {
		t.Fatal(err)
	}
	sm, err := animclip.NewStateMachineWithOptions(smDoc, animclip.ClipMap{"idle": idleClip, "right": rightClip, "up": upClip}, nil, animclip.NoopBinder, animclip.StateMachineOptions{RootMotion: true})
	if err != nil {
		t.Fatal(err)
	}
	// At (0.5, 0.5) on triangle (0,0)-(1,0)-(0,1): weights are (0, 0.5, 0.5) -> over 0.1s: dx=5, dy=-5.
	sm.Update(100 * time.Millisecond)
	dx, dy, _ = sm.ConsumeRootMotion()
	if !(math.Abs(dx-5) <= 1e-6) || !(math.Abs(dy-(-5)) <= 1e-6) {
		t.Fatalf("blend2d root motion = (%v, %v), want (5, -5)", dx, dy)
	}
	// Start xfade b2d -> right, then interrupt mid-crossfade with right -> up (frozenFrom != nil!).
	sm.SetBool("to_r", true)
	sm.Update(50 * time.Millisecond)
	_, _, _ = sm.ConsumeRootMotion()
	sm.SetBool("to_u", true)
	sm.Update(100 * time.Millisecond) // frozenFrom contributes 0; up (-10) weighted by avg [0..0.1]/0.2 = 0.25 -> dy = -2.5.
	dx, dy, _ = sm.ConsumeRootMotion()
	if !(math.Abs(dx) <= 1e-6) || !(math.Abs(dy-(-2.5)) <= 1e-6) {
		t.Fatalf("interrupted xfade (frozenFrom) = (%v, %v), want (0, -2.5)", dx, dy)
	}
}

func TestEdgeCasesOutOfRangeColorCaptureSingleKeyRotationBindDocAndScreen(t *testing.T) {
	// 1. Custom Getter returning out-of-range color float (<0 and >MaxUint32) clamps cleanly.
	colorClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: tint
    capture: true
    colors:
      - {time: 0.2, color: "#ffffff"}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, rawStart := range []float64{-100.0, 1e20} {
		var got float64
		p, err := animclip.NewPlayer(colorClip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
			return func(v float64) { got = v }, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		p.WithGetter(func(_ string, _ animclip.Property) (float64, bool) { return rawStart, true })
		p.Play()
		p.Update(100 * time.Millisecond)
		if math.IsNaN(got) || !(got >= 0) || !(got <= float64(math.MaxUint32)) {
			t.Fatalf("out-of-range color capture (%v) produced %v", rawStart, got)
		}
	}

	// 2. key[0].Time > 0, lastKey.Time < Length, single-key track (0 delta), and rotation > 2π (no modulo loss).
	spanClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
tracks:
  - property: x
    keys: [{time: 0.2, value: 10}, {time: 0.8, value: 70}]
  - property: y
    keys: [{time: 0.5, value: 42}]
  - property: rotation
    keys: [{time: 0, value: 0}, {time: 1, value: 12.566371}]
`))
	if err != nil {
		t.Fatal(err)
	}
	pSpan, err := animclip.NewPlayer(spanClip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pSpan.WithRootMotion("")
	pSpan.Play()
	pSpan.Update(time.Second)
	dx, dy, dRot := pSpan.ConsumeRootMotion()
	if !(math.Abs(dx-60) <= 1e-6) || dy != 0 || !(math.Abs(dRot-12.566371) <= 1e-4) {
		t.Fatalf("span/single-key/4pi rot = (%v, %v, %v), want (60, 0, 4pi)", dx, dy, dRot)
	}

	// 3. BindDoc root motion + baseline.
	sdoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: main
    objects:
      - id: hero
        x: 50
        alpha: 0.75
`))
	if err != nil {
		t.Fatal(err)
	}
	docClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 0.2, value: 40}]
  - property: alpha
    keys: [{time: 0, value: 0.5}, {time: 0.2, value: 0.1}]
`))
	if err != nil {
		t.Fatal(err)
	}
	pDoc, err := animclip.NewPlayer(docClip, nil, animclip.BindDoc(sdoc, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	pDoc.WithRootMotion("hero")
	pDoc.CaptureBaseline()
	pDoc.Play()
	pDoc.Update(200 * time.Millisecond)
	dx, _, _ = pDoc.ConsumeRootMotion()
	if !(math.Abs(dx-40) <= 1e-6) || sdoc.Layers[0].Objects[0].X != 50 {
		t.Fatalf("BindDoc root motion dx=%v obj.X=%v, want 40 / 50", dx, sdoc.Layers[0].Objects[0].X)
	}
	pDoc.RestoreBaseline()
	if !(math.Abs(float64(sdoc.Layers[0].Objects[0].EffectiveAlpha())-0.75) <= 1e-4) {
		t.Fatalf("BindDoc RestoreBaseline alpha = %v, want 0.75", sdoc.Layers[0].Objects[0].EffectiveAlpha())
	}

	// 4. BindScreen root motion + baseline.
	uiDoc, err := gameui.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: card
    type: color_rect
    width: 100
    height: 40
`))
	if err != nil {
		t.Fatal(err)
	}
	screen, err := gameui.BuildScreen(uiDoc, gameui.ScreenBuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tr := gamewidget.WidgetTransform(screen.Widget("card"))
	tr.X = 12
	tr.SetAlpha(0.9)
	uiClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - target: card
    property: x
    keys: [{time: 0, value: 0}, {time: 0.2, value: 30}]
  - target: card
    property: alpha
    keys: [{time: 0, value: 0.5}, {time: 0.2, value: 0.2}]
`))
	if err != nil {
		t.Fatal(err)
	}
	pUI, err := animclip.NewPlayerProps(uiClip, animclip.ScreenProperties(), animclip.BindScreen(screen))
	if err != nil {
		t.Fatal(err)
	}
	pUI.WithRootMotion("card")
	pUI.CaptureBaseline()
	pUI.Play()
	pUI.Update(200 * time.Millisecond)
	dx, _, _ = pUI.ConsumeRootMotion()
	if !(math.Abs(dx-30) <= 1e-6) || tr.X != 12 {
		t.Fatalf("BindScreen root motion dx=%v tr.X=%v, want 30 / 12", dx, tr.X)
	}
	pUI.RestoreBaseline()
	if !(math.Abs(float64(tr.EffectiveAlpha())-0.9) <= 1e-4) || tr.X != 12 {
		t.Fatalf("BindScreen RestoreBaseline alpha=%v x=%v, want 0.9 / 12", tr.EffectiveAlpha(), tr.X)
	}
}
