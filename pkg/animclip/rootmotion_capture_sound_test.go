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
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func buildRootMotionTestScene(t *testing.T) *sceneformat.BuiltScene {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: main
    objects:
      - id: hero
        x: 200
        y: 50
        rotation: 0.5
        scaleX: 1
        alpha: 1
        sprite:
          atlas: sheet
          frame: idle
      - id: weapon
        x: 10
        y: 20
`))
	if err != nil {
		t.Fatal(err)
	}
	atlas := &sprite.Atlas{Frames: map[string]sprite.Frame{
		"idle":     {Name: "idle", W: 16, H: 16},
		"attack_0": {Name: "attack_0", W: 16, H: 16},
		"attack_1": {Name: "attack_1", W: 16, H: 16},
	}}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"sheet": atlas})
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func TestRootMotionForwardExactSumAndNoTransformOverwrite(t *testing.T) {
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 0, interp: smooth}
      - {time: 1, value: 100}
  - property: y
    keys:
      - {time: 0, value: 10, interp: bezier, out: [0.3, -25]}
      - {time: 1, value: -30, in: [-0.2, 5]}
  - property: rotation
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 1.5}
  - property: scaleX
    keys:
      - {time: 0, value: 1}
      - {time: 1, value: 2}
  - property: alpha
    keys:
      - {time: 0, value: 1}
      - {time: 1, value: 0.25}
  - target: weapon
    property: x
    keys:
      - {time: 0, value: 10}
      - {time: 1, value: 60}
`))
	if err != nil {
		t.Fatal(err)
	}

	stepPlans := []struct {
		name  string
		rmArg string
		steps []time.Duration
	}{
		{"single_step_named_self", "hero", []time.Duration{time.Second}},
		{"ten_steps_empty_self", "", slices.Repeat([]time.Duration{100 * time.Millisecond}, 10)},
		{"sixty_fps_uneven", "hero", append(slices.Repeat([]time.Duration{16666667 * time.Nanosecond}, 59), 16666647*time.Nanosecond)},
	}

	for _, tc := range stepPlans {
		t.Run(tc.name, func(t *testing.T) {
			built := buildRootMotionTestScene(t)
			hero := built.Object("hero")
			weapon := built.Object("weapon")

			p, err := animclip.NewPlayer(clip, nil, animclip.BindScene(built, "hero"))
			if err != nil {
				t.Fatal(err)
			}
			p.WithRootMotion(tc.rmArg)
			if gotTarget, ok := p.RootMotionTarget(); !ok || gotTarget != tc.rmArg {
				t.Fatalf("RootMotionTarget() = (%q, %v), want (%q, true)", gotTarget, ok, tc.rmArg)
			}

			p.Play()
			var sumX, sumY, sumRot float64
			for _, dt := range tc.steps {
				p.Update(dt)
				px, py, pr := p.PeekRootMotion()
				dx, dy, dRot := p.ConsumeRootMotion()
				if px != dx || py != dy || pr != dRot {
					t.Fatalf("Peek (%v,%v,%v) != Consume (%v,%v,%v)", px, py, pr, dx, dy, dRot)
				}
				if ax, ay, ar := p.ConsumeRootMotion(); ax != 0 || ay != 0 || ar != 0 {
					t.Fatalf("second ConsumeRootMotion = (%v,%v,%v), want (0,0,0)", ax, ay, ar)
				}
				sumX += dx
				sumY += dy
				sumRot += dRot
			}

			// Exact end - start sums: x: 100-0=100, y: -30-10=-40, rotation: 1.5-0=1.5.
			if !(math.Abs(sumX-100) <= 1e-9) || !(math.Abs(sumY-(-40)) <= 1e-9) || !(math.Abs(sumRot-1.5) <= 1e-9) {
				t.Fatalf("sum = (%.12f, %.12f, %.12f), want (100, -40, 1.5)", sumX, sumY, sumRot)
			}
			// Hero's x, y, rotation must NOT have been overwritten.
			if hero.Doc.X != 200 || hero.Doc.Y != 50 || hero.Doc.Rotation != 0.5 {
				t.Fatalf("hero transform mutated to (%v, %v, %v), want untouched (200, 50, 0.5)", hero.Doc.X, hero.Doc.Y, hero.Doc.Rotation)
			}
			// Other properties on hero and other targets still applied normally.
			if !(math.Abs(float64(hero.Doc.EffectiveScaleX())-2) <= 1e-5) {
				t.Fatalf("hero scaleX = %v, want 2", hero.Doc.EffectiveScaleX())
			}
			if !(math.Abs(float64(hero.Doc.EffectiveAlpha())-0.25) <= 1e-5) {
				t.Fatalf("hero alpha = %v, want 0.25", hero.Doc.EffectiveAlpha())
			}
			if !(math.Abs(float64(weapon.Doc.X)-60) <= 1e-5) {
				t.Fatalf("weapon x = %v, want 60", weapon.Doc.X)
			}

			// Clearing root motion restores direct writes.
			p.ClearRootMotion()
			if _, ok := p.RootMotionTarget(); ok {
				t.Fatal("RootMotionTarget still enabled after ClearRootMotion")
			}
			p.Seek(500 * time.Millisecond)
			if !(math.Abs(float64(hero.Doc.X)-50) <= 1e-4) {
				t.Fatalf("after ClearRootMotion Seek(0.5s) hero.X = %v, want 50", hero.Doc.X)
			}
		})
	}
}

func TestRootMotionLoopWrapSingleAndMultiCycle(t *testing.T) {
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
  - property: y
    keys:
      - {time: 0, value: 10}
      - {time: 1, value: 30}
  - property: rotation
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 2}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithRootMotion("")
	p.Play()

	// 0 -> 0.7s
	p.Update(700 * time.Millisecond)
	dx, dy, dRot := p.ConsumeRootMotion()
	if !(math.Abs(dx-70) <= 1e-9) || !(math.Abs(dy-14) <= 1e-9) || !(math.Abs(dRot-1.4) <= 1e-9) {
		t.Fatalf("0->0.7s = (%v,%v,%v), want (70,14,1.4)", dx, dy, dRot)
	}

	// Single wrap: 0.7 -> 1.0 (+30, +6, +0.6) + 0 -> 0.3 (+30, +6, +0.6) = (60, 12, 1.2)
	p.Update(600 * time.Millisecond)
	dx, dy, dRot = p.ConsumeRootMotion()
	if !(math.Abs(dx-60) <= 1e-9) || !(math.Abs(dy-12) <= 1e-9) || !(math.Abs(dRot-1.2) <= 1e-9) {
		t.Fatalf("single wrap = (%v,%v,%v), want (60,12,1.2)", dx, dy, dRot)
	}

	// Multi-loop large dt = 2.5s from 0.3s: (1.0-0.3) + 1*(1.0-0) + (0.8-0) = 2.5 cycles -> (250, 50, 5.0)
	p.Update(2500 * time.Millisecond)
	dx, dy, dRot = p.ConsumeRootMotion()
	if !(math.Abs(dx-250) <= 1e-9) || !(math.Abs(dy-50) <= 1e-9) || !(math.Abs(dRot-5.0) <= 1e-9) {
		t.Fatalf("multi-loop wrap (2.5 cycles) = (%v,%v,%v), want (250,50,5.0)", dx, dy, dRot)
	}

	// Larger multi-loop dt = 3.5s from 0.8s: (1.0-0.8) + 3*(1.0-0) + (0.3-0) = 3.5 cycles -> (350, 70, 7.0)
	p.Update(3500 * time.Millisecond)
	dx, dy, dRot = p.ConsumeRootMotion()
	if !(math.Abs(dx-350) <= 1e-9) || !(math.Abs(dy-70) <= 1e-9) || !(math.Abs(dRot-7.0) <= 1e-9) {
		t.Fatalf("multi-loop wrap (3.5 cycles) = (%v,%v,%v), want (350,70,7.0)", dx, dy, dRot)
	}

	// Starting from Seek(Length) on a looping clip wraps cleanly to 0 without spike.
	p.Seek(time.Second)
	if sx, sy, sr := p.ConsumeRootMotion(); sx != 0 || sy != 0 || sr != 0 {
		t.Fatalf("Seek(Length) injected delta (%v,%v,%v)", sx, sy, sr)
	}
	p.Update(200 * time.Millisecond)
	dx, dy, dRot = p.ConsumeRootMotion()
	if !(math.Abs(dx-20) <= 1e-9) || !(math.Abs(dy-4) <= 1e-9) || !(math.Abs(dRot-0.4) <= 1e-9) {
		t.Fatalf("from Length + 0.2s = (%v,%v,%v), want (20,4,0.4)", dx, dy, dRot)
	}
}

func TestRootMotionReversePlaybackAndPingPongExtrapolation(t *testing.T) {
	// Reverse playback with loop wrap and multi-loop wrap.
	loopClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
  - property: rotation
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 4}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := animclip.NewPlayer(loopClip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithRootMotion("")
	p.SetSpeed(-1)
	p.Seek(300 * time.Millisecond)
	p.Play()

	// Reverse across single loop wrap: 0.3->0 (-30) + 1.0->0.8 (-20) = -50; rot: -2.0.
	p.Update(500 * time.Millisecond)
	dx, _, dRot := p.ConsumeRootMotion()
	if !(math.Abs(dx-(-50)) <= 1e-9) || !(math.Abs(dRot-(-2.0)) <= 1e-9) {
		t.Fatalf("reverse single wrap = (%v, %v), want (-50, -2.0)", dx, dRot)
	}

	// Reverse multi-loop large dt = 2.5s from 0.8s: -250, rot -10.0.
	p.Update(2500 * time.Millisecond)
	dx, _, dRot = p.ConsumeRootMotion()
	if !(math.Abs(dx-(-250)) <= 1e-9) || !(math.Abs(dRot-(-10.0)) <= 1e-9) {
		t.Fatalf("reverse multi-loop = (%v, %v), want (-250, -10.0)", dx, dRot)
	}

	// Non-looping reverse sums to start - end exactly.
	onceClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 10}
      - {time: 1, value: 90}
`))
	if err != nil {
		t.Fatal(err)
	}
	pOnce, err := animclip.NewPlayer(onceClip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pOnce.WithRootMotion("")
	pOnce.SetSpeed(-1)
	pOnce.Restart() // starts at Length (1s)
	var sum float64
	for range 10 {
		pOnce.Update(100 * time.Millisecond)
		x, _, _ := pOnce.ConsumeRootMotion()
		sum += x
	}
	if !(math.Abs(sum-(-80)) <= 1e-9) {
		t.Fatalf("non-looping reverse sum = %v, want -80", sum)
	}

	// Ping-pong extrapolation track root motion.
	ppClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: y
    extrapolate: pingPong
    keys:
      - {time: 0, value: 0}
      - {time: 0.25, value: 10}
`))
	if err != nil {
		t.Fatal(err)
	}
	pPP, err := animclip.NewPlayer(ppClip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pPP.WithRootMotion("")
	pPP.Play()
	wantQuarter := []float64{10, -10, 10, -10, 10}
	for i, want := range wantQuarter {
		pPP.Update(250 * time.Millisecond)
		_, dy, _ := pPP.ConsumeRootMotion()
		if !(math.Abs(dy-want) <= 1e-6) {
			t.Fatalf("pingPong quarter %d dy = %v, want %v", i, dy, want)
		}
	}
}

func TestRootMotionSeekRestartAndQueueNoSpike(t *testing.T) {
	clip1, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
`))
	if err != nil {
		t.Fatal(err)
	}
	clip2, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 500}
      - {time: 1, value: 540}
`))
	if err != nil {
		t.Fatal(err)
	}

	p, err := animclip.NewPlayer(clip1, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithRootMotion("")
	p.Play()
	p.Update(300 * time.Millisecond)
	dx, _, _ := p.ConsumeRootMotion()
	if !(math.Abs(dx-30) <= 1e-9) {
		t.Fatalf("initial 0.3s dx = %v, want 30", dx)
	}

	// Seek must not inject a teleport spike.
	p.Seek(800 * time.Millisecond)
	if sx, sy, sr := p.ConsumeRootMotion(); sx != 0 || sy != 0 || sr != 0 {
		t.Fatalf("Seek injected (%v,%v,%v)", sx, sy, sr)
	}
	p.Update(100 * time.Millisecond)
	dx, _, _ = p.ConsumeRootMotion()
	if !(math.Abs(dx-10) <= 1e-9) {
		t.Fatalf("after Seek 0.8->0.9s dx = %v, want 10", dx)
	}

	// Restart must not inject a spike.
	p.Restart()
	if rx, ry, rr := p.ConsumeRootMotion(); rx != 0 || ry != 0 || rr != 0 {
		t.Fatalf("Restart injected (%v,%v,%v)", rx, ry, rr)
	}
	p.Update(200 * time.Millisecond)
	dx, _, _ = p.ConsumeRootMotion()
	if !(math.Abs(dx-20) <= 1e-9) {
		t.Fatalf("after Restart 0->0.2s dx = %v, want 20", dx)
	}

	// Queue handoff mid-step: remaining 0.8s of clip1 (+80) + 0.5s of clip2 (+20) = +100 (NO +400 jump spike from 100 to 500!).
	if err := p.Queue(clip2); err != nil {
		t.Fatal(err)
	}
	p.Update(1300 * time.Millisecond)
	dx, _, _ = p.ConsumeRootMotion()
	if !(math.Abs(dx-100) <= 1e-9) {
		t.Fatalf("queue handoff dx = %v, want 100 (80 + 20, no jump spike)", dx)
	}
}

func TestStateMachineRootMotionCrossfadeAndBlendSpace(t *testing.T) {
	idle, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 0}]
  - property: alpha
    keys: [{time: 0, value: 1}, {time: 1, value: 1}]
`))
	if err != nil {
		t.Fatal(err)
	}
	lunge, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 1, value: 100}]
  - property: alpha
    keys: [{time: 0, value: 0.5}, {time: 1, value: 0.5}]
`))
	if err != nil {
		t.Fatal(err)
	}
	smDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: idle
parameters:
  - {name: attack, type: bool, default: false}
  - {name: speed, type: float, default: 0}
states:
  - {name: idle, clip: idle}
  - {name: lunge, clip: lunge}
  - name: loco
    blend1d:
      param: speed
      mode: blend
      samples:
        - {value: 0, clip: idle}
        - {value: 1, clip: lunge}
transitions:
  - {from: idle, to: lunge, when: attack, xfade: 0.2}
  - {from: lunge, to: idle, when: "!attack", xfade: 0.2}
`))
	if err != nil {
		t.Fatal(err)
	}

	built := buildRootMotionTestScene(t)
	hero := built.Object("hero")
	hero.Doc.X = 200
	sm, err := animclip.NewStateMachine(smDoc, animclip.ClipMap{"idle": idle, "lunge": lunge}, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	// Restore hero.X after NewStateMachine's initial Reset() posed frame 0 before WithRootMotion.
	hero.Doc.X = 200
	sm.WithRootMotion("hero")

	// Trigger crossfade idle -> lunge over 0.2s in two 0.1s steps.
	sm.SetBool("attack", true)
	sm.Update(100 * time.Millisecond)
	dx1, _, _ := sm.ConsumeRootMotion()
	sm.Update(100 * time.Millisecond)
	dx2, _, _ := sm.ConsumeRootMotion()
	// Over [0, 0.1] avg weight = 0.25 -> 10 * 0.25 = 2.5; over [0.1, 0.2] avg weight = 0.75 -> 10 * 0.75 = 7.5; total = 10.
	if !(math.Abs(dx1-2.5) <= 1e-6) || !(math.Abs(dx2-7.5) <= 1e-6) {
		t.Fatalf("xfade idle->lunge deltas = (%v, %v), want (2.5, 7.5)", dx1, dx2)
	}
	if hero.Doc.X != 200 {
		t.Fatalf("hero.X mutated during StateMachine root motion to %v, want 200", hero.Doc.X)
	}
	if !(math.Abs(float64(hero.Doc.EffectiveAlpha())-0.5) <= 1e-5) {
		t.Fatalf("hero.alpha = %v, want 0.5", hero.Doc.EffectiveAlpha())
	}

	// Steady lunge step: full 100/s -> 0.1s = 10.
	sm.Update(100 * time.Millisecond)
	dxSteady, _, _ := sm.ConsumeRootMotion()
	if !(math.Abs(dxSteady-10) <= 1e-6) {
		t.Fatalf("steady lunge dx = %v, want 10", dxSteady)
	}

	// Crossfade back lunge -> idle over 0.2s in one step: avg weight = 0.5 -> fromRM (20) * 0.5 = 10, NO negative teleport!
	sm.SetBool("attack", false)
	sm.Update(200 * time.Millisecond)
	dxOut, _, _ := sm.ConsumeRootMotion()
	if !(math.Abs(dxOut-10) <= 1e-6) {
		t.Fatalf("xfade lunge->idle dx = %v, want 10", dxOut)
	}

	// Blend1D blend mode at speed = 0.5: 50% idle (0) + 50% lunge (100/s) over 0.2s = 10.
	sm.SetState("loco")
	sm.SetFloat("speed", 0.5)
	sm.Update(200 * time.Millisecond)
	dxBlend, _, _ := sm.ConsumeRootMotion()
	if !(math.Abs(dxBlend-10) <= 1e-6) {
		t.Fatalf("blend1d root motion dx = %v, want 10", dxBlend)
	}
	if hero.Doc.X != 200 {
		t.Fatalf("hero.X mutated after blend1d to %v, want 200", hero.Doc.X)
	}
}

func TestCaptureTrackSmoothInterpolationAndRestartRecapture(t *testing.T) {
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0.2, value: 100, interp: linear}
      - {time: 0.4, value: 200}
  - property: y
    capture: true
    keys:
      - {time: 0.2, value: 80, interp: smooth}
  - property: tint
    capture: true
    colors:
      - {time: 0.2, color: "#ff0000"}
`))
	if err != nil {
		t.Fatal(err)
	}

	built := buildRootMotionTestScene(t)
	hero := built.Object("hero")
	hero.Doc.X = 40
	hero.Doc.Y = 0
	hero.Doc.Tint = "#0000ff"
	hero.Sync()

	p, err := animclip.NewPlayer(clip, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}

	// Mutating live state AFTER NewPlayer and BEFORE Play must be what Capture reads.
	hero.Doc.X = 20
	hero.Doc.Y = 0
	hero.Sync()

	p.Play()

	// At 50ms (u = 0.25): x = 20 + 80*0.25 = 40; y smoothstep(0.25) = 0.15625 * 80 = 12.5.
	p.Update(50 * time.Millisecond)
	if !(math.Abs(float64(hero.Doc.X)-40) <= 1e-4) {
		t.Fatalf("at 50ms x = %v, want 40", hero.Doc.X)
	}
	if !(math.Abs(float64(hero.Doc.Y)-12.5) <= 1e-4) {
		t.Fatalf("at 50ms y = %v, want 12.5 (smoothstep)", hero.Doc.Y)
	}

	// Pause and resume must NOT re-capture the mid-blend value.
	p.Pause()
	p.Play()
	p.Update(50 * time.Millisecond) // now at 100ms (u = 0.5)
	if !(math.Abs(float64(hero.Doc.X)-60) <= 1e-4) {
		t.Fatalf("at 100ms after pause/resume x = %v, want 60", hero.Doc.X)
	}
	wantMidTint := core.Color(0x800080ff)
	if hero.Sprite.Tint != wantMidTint {
		t.Fatalf("at 100ms Sprite.Tint = %#08x, want %#08x", hero.Sprite.Tint, wantMidTint)
	}

	// Reaching key 0 at 200ms hits authored key values exactly.
	p.Update(100 * time.Millisecond)
	if !(math.Abs(float64(hero.Doc.X)-100) <= 1e-4) || !(math.Abs(float64(hero.Doc.Y)-80) <= 1e-4) {
		t.Fatalf("at 200ms (x,y) = (%v,%v), want (100,80)", hero.Doc.X, hero.Doc.Y)
	}

	// Play to end (400ms): x = 200.
	p.Update(200 * time.Millisecond)
	if !(math.Abs(float64(hero.Doc.X)-200) <= 1e-4) {
		t.Fatalf("at 400ms x = %v, want 200", hero.Doc.X)
	}

	// Move hero to a new live position and Restart(): must re-capture -60 cleanly.
	hero.Doc.X = -60
	hero.Doc.Y = 20
	hero.Sync()
	p.Restart()
	if !(math.Abs(float64(hero.Doc.X)-(-60)) <= 1e-4) {
		t.Fatalf("right after Restart x = %v, want -60", hero.Doc.X)
	}
	p.Update(100 * time.Millisecond) // halfway from -60 to 100 -> 20; y halfway from 20 to 80 -> 50
	if !(math.Abs(float64(hero.Doc.X)-20) <= 1e-4) || !(math.Abs(float64(hero.Doc.Y)-50) <= 1e-4) {
		t.Fatalf("100ms after Restart (x,y) = (%v,%v), want (20,50)", hero.Doc.X, hero.Doc.Y)
	}
}

func TestCaptureTrackEdgeCasesFallbacksAndScreen(t *testing.T) {
	// 1. key[0].Time == 0: applies key 0 immediately without NaN or panic.
	zeroClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0, value: 50}
      - {time: 0.4, value: 90}
`))
	if err != nil {
		t.Fatal(err)
	}
	val := 10.0
	pZero, err := animclip.NewPlayer(zeroClip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { val = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pZero.WithGetter(func(_ string, _ animclip.Property) (float64, bool) { return val, true })
	pZero.Play()
	pZero.Update(200 * time.Millisecond)
	if math.IsNaN(val) || !(math.Abs(val-70) <= 1e-4) {
		t.Fatalf("key[0].Time==0 at 200ms val = %v, want 70", val)
	}

	// 2. No getter provided: gracefully falls back to key[0].Value (no panic, holds 100).
	capClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0.2, value: 100}
`))
	if err != nil {
		t.Fatal(err)
	}
	written := 0.0
	pNoGet, err := animclip.NewPlayer(capClip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { written = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pNoGet.Play()
	pNoGet.Update(100 * time.Millisecond)
	if !(math.Abs(written-100) <= 1e-4) {
		t.Fatalf("no-getter fallback at 100ms = %v, want 100", written)
	}

	// 3. Step interp on single-key capture track: holds captured until key[0].Time, snaps to key[0].Value at key[0].Time.
	stepClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: x
    capture: true
    keys:
      - {time: 0.2, value: 100, interp: step}
`))
	if err != nil {
		t.Fatal(err)
	}
	stepVal := 25.0
	pStep, err := animclip.NewPlayer(stepClip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { stepVal = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pStep.WithGetter(func(_ string, _ animclip.Property) (float64, bool) { return stepVal, true })
	pStep.Play()
	pStep.Update(100 * time.Millisecond)
	if stepVal != 25 {
		t.Fatalf("step capture before key[0].Time = %v, want 25", stepVal)
	}
	pStep.Update(100 * time.Millisecond)
	if stepVal != 100 {
		t.Fatalf("step capture at key[0].Time = %v, want 100", stepVal)
	}

	// 4. BindScreen live getter with Capture: true.
	sdoc, err := gameui.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: banner
    type: color_rect
    width: 100
    height: 40
`))
	if err != nil {
		t.Fatal(err)
	}
	screen, err := gameui.BuildScreen(sdoc, gameui.ScreenBuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tr := gamewidget.WidgetTransform(screen.Widget("banner"))
	tr.X = 40
	uiClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - target: banner
    property: x
    capture: true
    keys:
      - {time: 0.2, value: 120}
`))
	if err != nil {
		t.Fatal(err)
	}
	pUI, err := animclip.NewPlayerProps(uiClip, animclip.ScreenProperties(), animclip.BindScreen(screen))
	if err != nil {
		t.Fatal(err)
	}
	pUI.Play()
	pUI.Update(100 * time.Millisecond)
	if !(math.Abs(float64(tr.X)-80) <= 1e-4) {
		t.Fatalf("BindScreen capture at 100ms tr.X = %v, want 80", tr.X)
	}
}

func TestPlayerCaptureBaselineAndRestoreBaseline(t *testing.T) {
	reg := bodyRegistry(t)
	built := buildRootMotionTestScene(t)
	hero := built.Object("hero")
	hero.Doc.X = 15
	hero.Doc.Y = 25
	a0 := float32(0.8)
	hero.Doc.Alpha = &a0
	hero.Doc.Tint = "" // untinted originally
	hero.Doc.Components = map[string]any{"body": map[string]any{"speed": 42.0}}
	hero.Sync()

	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: x
    keys: [{time: 0, value: 90}, {time: 0.2, value: 150}]
  - property: y
    keys: [{time: 0, value: -10}, {time: 0.2, value: -50}]
  - property: alpha
    keys: [{time: 0, value: 0.2}, {time: 0.2, value: 0.1}]
  - property: tint
    colors: [{time: 0, color: "#ff0000"}, {time: 0.2, color: "#00ff00"}]
  - property: sprite.frame
    frames: [{time: 0, frame: attack_0}, {time: 0.1, frame: attack_1}]
  - property: body.speed
    keys: [{time: 0, value: 10}, {time: 0.2, value: 5}]
`))
	if err != nil {
		t.Fatal(err)
	}

	p, err := animclip.NewPlayer(clip, reg, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	// RestoreBaseline before CaptureBaseline is a safe no-op.
	if p.HasBaseline() {
		t.Fatal("HasBaseline = true before CaptureBaseline")
	}
	p.RestoreBaseline()
	if hero.Doc.X != 15 {
		t.Fatalf("RestoreBaseline before capture changed x to %v", hero.Doc.X)
	}

	p.CaptureBaseline()
	if !p.HasBaseline() {
		t.Fatal("HasBaseline = false after CaptureBaseline")
	}

	p.Play()
	p.Update(200 * time.Millisecond)
	if hero.Doc.X != 150 || hero.Doc.Sprite.Frame != "attack_1" || hero.Doc.Tint != "#00ff00" {
		t.Fatalf("clip did not mutate hero as expected: x=%v frame=%q tint=%q", hero.Doc.X, hero.Doc.Sprite.Frame, hero.Doc.Tint)
	}

	// RestoreBaseline brings every track back to pre-clip runtime state, including untinted "" and frame "idle" not in clip.Frames.
	p.RestoreBaseline()
	if !(math.Abs(float64(hero.Doc.X)-15) <= 1e-4) || !(math.Abs(float64(hero.Doc.Y)-25) <= 1e-4) {
		t.Fatalf("restored pos = (%v, %v), want (15, 25)", hero.Doc.X, hero.Doc.Y)
	}
	if !(math.Abs(float64(hero.Doc.EffectiveAlpha())-0.8) <= 1e-4) {
		t.Fatalf("restored alpha = %v, want 0.8", hero.Doc.EffectiveAlpha())
	}
	if hero.Doc.Tint != "" {
		t.Fatalf("restored Doc.Tint = %q, want empty untinted", hero.Doc.Tint)
	}
	if hero.Doc.Sprite.Frame != "idle" || hero.Sprite.Frame.Name != "idle" {
		t.Fatalf("restored frame = doc %q / sprite %q, want idle", hero.Doc.Sprite.Frame, hero.Sprite.Frame.Name)
	}
	bodyMap := hero.Doc.Components["body"].(map[string]any)
	if bodyMap["speed"] != 42.0 {
		t.Fatalf("restored body.speed = %v, want 42", bodyMap["speed"])
	}

	// Custom Binder + WithGetter baseline round-trip.
	customVal := 77.5
	customClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: x
    keys: [{time: 0, value: 0}, {time: 0.2, value: 10}]
`))
	if err != nil {
		t.Fatal(err)
	}
	pCustom, err := animclip.NewPlayer(customClip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { customVal = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pCustom.WithGetter(func(_ string, _ animclip.Property) (float64, bool) { return customVal, true })
	pCustom.CaptureBaseline()
	pCustom.Seek(200 * time.Millisecond)
	if customVal != 10 {
		t.Fatalf("customVal after Seek = %v, want 10", customVal)
	}
	pCustom.RestoreBaseline()
	if customVal != 77.5 {
		t.Fatalf("customVal after RestoreBaseline = %v, want 77.5", customVal)
	}
}

func TestSoundKeyVolumePitchAndOffsetPlayback(t *testing.T) {
	// 1-second 8000Hz mono WAV: first 0.25s at sample 0.1, remaining 0.75s at sample 0.5.
	const sampleRate = 8000
	samples := make([]float64, sampleRate)
	for i := range samples {
		if i < sampleRate/4 {
			samples[i] = 0.1
		} else {
			samples[i] = 0.5
		}
	}
	wav, err := sound.EncodeWAV(samples, sampleRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	trimmedWav, err := sound.EncodeWAV(samples[sampleRate/4:], sampleRate, 1)
	if err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"sounds/hit.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
bus: effects
limit: 8
volume: [0.8, 0.8]
pitch: [1.0, 1.0]
variants:
  - {source: sfx/hit.wav}
`)},
		"sfx/hit.wav": &fstest.MapFile{Data: wav},
	}

	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.5
sounds:
  - {time: 0.05, sound: sounds/hit.sound.yaml, volume: 0.5, pitch: 1.5}
  - {time: 0.10, sound: sounds/hit.sound.yaml, volume: 0}
  - {time: 0.15, sound: sounds/hit.sound.yaml, offset: 0.25}
  - {time: 0.20, sound: sounds/hit.sound.yaml, offset: 0.25, volume: 0.5, pitch: 1.25}
  - {time: 0.25, sound: sounds/hit.sound.yaml, offset: 1.5}
`))
	if err != nil {
		t.Fatal(err)
	}

	var fired []string
	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "test.animclip.soundkeys")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{
			string(wav):        time.Second,
			string(trimmedWav): 750 * time.Millisecond,
		}
	})

	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithMixer(mixer).WithSoundFS(fsys)
	p.OnSound = func(path string) { fired = append(fired, path) }
	p.Play()

	// Step through all 5 sound keys.
	for range 5 {
		app.Post(func() { p.Update(60 * time.Millisecond) })
		app.Settle()
	}

	// All 5 keys notified OnSound.
	if len(fired) != 5 {
		t.Fatalf("OnSound count = %d, want 5", len(fired))
	}

	// Expect exactly 2 loaded sounds: base WAV (for key 0) + trimmed 0.25s offset WAV (reused for keys 2 & 3).
	// Key 1 (volume: 0) is muted and produces no play; key 4 (offset: 1.5 >= 1.0s) skips cleanly.
	if len(app.Sounds) != 2 {
		t.Fatalf("loaded %d sounds, want 2 (base + offset 0.25s)", len(app.Sounds))
	}

	// Sound 0: untrimmed base WAV, 1 play with volume 0.8*0.5=0.4 and rate 1.5.
	baseSound := app.Sounds[0]
	if len(baseSound.Plays) != 1 {
		t.Fatalf("base sound plays = %d, want 1", len(baseSound.Plays))
	}
	if !(math.Abs(float64(baseSound.Plays[0].Volume)-0.4) <= 1e-5) {
		t.Fatalf("key 0 volume = %v, want 0.4", baseSound.Plays[0].Volume)
	}
	if !(math.Abs(float64(baseSound.Plays[0].Rate)-1.5) <= 1e-5) {
		t.Fatalf("key 0 rate = %v, want 1.5", baseSound.Plays[0].Rate)
	}

	// Sound 1: trimmed WAV starting at 0.25s (6000 samples, first sample ~0.5), reused across keys 2 & 3.
	trimmedSound := app.Sounds[1]
	decSamples, decRate, decCh, err := sound.DecodeWAV(trimmedSound.Source.Data)
	if err != nil {
		t.Fatalf("DecodeWAV trimmed: %v", err)
	}
	if decRate != sampleRate || decCh != 1 || len(decSamples) != 6000 {
		t.Fatalf("trimmed WAV = %d samples @ %dHz/%dch, want 6000 @ 8000Hz/1ch", len(decSamples), decRate, decCh)
	}
	if !(math.Abs(decSamples[0]-0.5) <= 1e-3) {
		t.Fatalf("trimmed WAV first sample = %v, want ~0.5 (post-0.25s region)", decSamples[0])
	}
	if len(trimmedSound.Plays) != 2 {
		t.Fatalf("trimmed sound plays = %d, want 2 (reused cache)", len(trimmedSound.Plays))
	}
	// Key 2: default volume (0.8 from cue), default pitch (1.0).
	if !(math.Abs(float64(trimmedSound.Plays[0].Volume)-0.8) <= 1e-5) || !(math.Abs(float64(trimmedSound.Plays[0].Rate)-1.0) <= 1e-5) {
		t.Fatalf("key 2 voice = (vol=%v, rate=%v), want (0.8, 1.0)", trimmedSound.Plays[0].Volume, trimmedSound.Plays[0].Rate)
	}
	// Key 3: volume 0.8*0.5=0.4, pitch 1.25.
	if !(math.Abs(float64(trimmedSound.Plays[1].Volume)-0.4) <= 1e-5) || !(math.Abs(float64(trimmedSound.Plays[1].Rate)-1.25) <= 1e-5) {
		t.Fatalf("key 3 voice = (vol=%v, rate=%v), want (0.4, 1.25)", trimmedSound.Plays[1].Volume, trimmedSound.Plays[1].Rate)
	}

	// Close releases BOTH base and offset-trimmed sounds.
	app.Post(p.Close)
	app.Settle()
	for i, s := range app.Sounds {
		if !s.Unloaded {
			t.Fatalf("sound %d was not unloaded on Close", i)
		}
	}
}
