package skeletal_test

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed testdata/layered.skel.yaml
var layeredYAML []byte

func makeSolidAtlas(frames map[string]sprite.Frame, fill color.RGBA) *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.SetRGBA(x, y, fill)
		}
	}
	return &sprite.Atlas{
		Image:  core.ImageSource{Pixels: img},
		Frames: frames,
	}
}

func assertSaveRestoreBalanced(t *testing.T, ops []core.DrawOp) (saves, clips int) {
	t.Helper()
	depth := 0
	for i, op := range ops {
		switch op.Kind {
		case core.DrawSave:
			depth++
			saves++
		case core.DrawRestore:
			depth--
			if depth < 0 {
				t.Fatalf("op %d: Restore underflow (depth=%d)\nops: %+v", i, depth, ops)
			}
		case core.DrawClip:
			clips++
		}
	}
	if depth != 0 {
		t.Fatalf("unbalanced Save/Restore: final depth=%d (saves=%d)\nops: %+v", depth, saves, ops)
	}
	return saves, clips
}

func TestMultiTrackLayeredBoneMaskAndAdditiveMixing(t *testing.T) {
	raw := []byte(`version: 1
name: soldier
bones:
  - {name: root}
  - {name: torso, parent: root, y: -10}
  - {name: arm_r, parent: torso, x: 6}
  - {name: leg_l, parent: root, x: -4}
slots:
  - {name: torso, bone: torso}
  - {name: arm_r, bone: arm_r}
  - {name: leg_l, bone: leg_l}
animations:
  run:
    duration: 1
    loop: true
    bones:
      torso:
        translate: [{time: 0, x: 0, y: -4}, {time: 1, x: 0, y: -4}]
        rotate: [{time: 0, angle: 0.1}]
      arm_r:
        rotate: [{time: 0, angle: -0.5}]
      leg_l:
        rotate: [{time: 0, angle: 0.8}]
  aim:
    duration: 1
    loop: true
    bones:
      torso:
        rotate: [{time: 0, angle: 0.5}]
      arm_r:
        rotate: [{time: 0, angle: 1.2}]
      leg_l:
        rotate: [{time: 0, angle: -1.5}]
  flinch:
    duration: 0.4
    bones:
      torso:
        translate: [{time: 0, x: 4, y: 2}, {time: 0.4, x: 0, y: 0}]
        rotate: [{time: 0, angle: 0.4}, {time: 0.4, angle: 0}]
        scale: [{time: 0, x: 1.2, y: 0.8}, {time: 0.4, x: 1, y: 1}]
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sk := skeletal.NewSkeleton(data, nil)

	// Track 0: full-body run.
	if err := sk.Play("run", true); err != nil {
		t.Fatalf("Play: %v", err)
	}
	// Track 1: upper-body aim masked strictly to torso + arm_r at weight 0.5.
	// Note that aim also keys leg_l = -1.5, which MUST be ignored by BoneMask,
	// and aim does NOT key torso.translate, so Track 0's torso bob (y=-14) MUST stay intact!
	if err := sk.SetTrack(1, "aim", skeletal.TrackConfig{
		Loop:     true,
		Weight:   0.5,
		BoneMask: []string{"torso", "arm_r"},
	}); err != nil {
		t.Fatalf("SetTrack(1): %v", err)
	}
	// Track 2: additive flinch at weight 0.5 on top of Track 0 + Track 1.
	if err := sk.SetTrack(2, "flinch", skeletal.TrackConfig{
		Weight:    0.5,
		BlendMode: skeletal.BlendAdditive,
	}); err != nil {
		t.Fatalf("SetTrack(2): %v", err)
	}

	// Verify exact composed local transforms:
	// leg_l: Track 0 only -> rot = 0.8 (NOT touched by Track 1 or Track 2).
	legL, _ := sk.LocalBone("leg_l")
	if !near(legL.Rotation, 0.8, 1e-4) {
		t.Fatalf("leg_l rot = %v, want 0.8 (masked out from Track 1)", legL.Rotation)
	}
	// torso:
	//   X: bind 0 + Track0 0 + Track2 additive 4*0.5 = 2.0
	//   Y: bind -10 + Track0 -4 + Track2 additive 2*0.5 = -13.0
	//   Rot: lerp(0.1, 0.5, 0.5) = 0.3, + Track2 additive 0.4*0.5 = 0.5
	//   ScaleX: 1 + (1.2 - 1)*0.5 = 1.1; ScaleY: 1 + (0.8 - 1)*0.5 = 0.9
	torso, _ := sk.LocalBone("torso")
	checkBone(t, "torso composed", torso, skeletal.BoneTransform{
		X: 2, Y: -13, Rotation: 0.5, ScaleX: 1.1, ScaleY: 0.9,
	})
	// arm_r: lerp(-0.5, 1.2, 0.5) = 0.35
	armR, _ := sk.LocalBone("arm_r")
	if !near(armR.Rotation, 0.35, 1e-4) {
		t.Fatalf("arm_r rot = %v, want 0.35", armR.Rotation)
	}

	// Muting Track 2 via SetTrackWeight(2, 0) removes flinch cleanly without clearing Track 2.
	if err := sk.SetTrackWeight(2, 0); err != nil {
		t.Fatalf("SetTrackWeight: %v", err)
	}
	if sk.TrackAnimation(2) != "flinch" || sk.TrackWeight(2) != 0 {
		t.Fatalf("track 2 = (%q, %v), want (flinch, 0)", sk.TrackAnimation(2), sk.TrackWeight(2))
	}
	torso, _ = sk.LocalBone("torso")
	checkBone(t, "torso muted flinch", torso, skeletal.BoneTransform{
		X: 0, Y: -14, Rotation: 0.3, ScaleX: 1, ScaleY: 1,
	})

	// Clearing Track 1 restores Track 0's arm_r and torso rotation cleanly.
	sk.ClearTrack(1)
	if sk.TrackAnimation(1) != "" {
		t.Fatalf("track 1 anim after ClearTrack = %q, want empty", sk.TrackAnimation(1))
	}
	armR, _ = sk.LocalBone("arm_r")
	if !near(armR.Rotation, -0.5, 1e-4) {
		t.Fatalf("arm_r after ClearTrack(1) = %v, want -0.5", armR.Rotation)
	}

	// Stop() clears Track 0; Track 2 is still active (weight 0 -> bind pose).
	sk.Stop()
	if sk.Animation() != "" {
		t.Fatalf("Animation() after Stop = %q, want empty", sk.Animation())
	}
	legL, _ = sk.LocalBone("leg_l")
	if !near(legL.Rotation, 0, 1e-4) {
		t.Fatalf("leg_l after Stop = %v, want 0 (bind)", legL.Rotation)
	}
}

func TestMultiTrackShortestArcAndCrossfadeTrack(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
  - {name: arm, parent: root}
  - {name: leg, parent: root}
animations:
  walk:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 3}]}
      leg: {rotate: [{time: 0, angle: 0.6}]}
  aim_neg:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: -3}]}
  aim_zero:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 0}]}
  upper_nod:
    duration: 1
    loop: true
    bones:
      root: {rotate: [{time: 0, angle: 0.4}]}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	sk := skeletal.NewSkeleton(data, nil)
	if err := sk.Play("walk", true); err != nil {
		t.Fatal(err)
	}

	// Crossfade IN on inactive Track 1 over 200ms (with BoneMask: arm).
	if err := sk.CrossfadeTrack(1, "aim_neg", 200*ms, skeletal.TrackConfig{
		Loop:     true,
		BoneMask: []string{"arm"},
	}); err != nil {
		t.Fatalf("CrossfadeTrack(1): %v", err)
	}
	if !sk.TrackBlending(1) {
		t.Fatal("TrackBlending(1) = false, want true")
	}
	// At t=0 of crossfade-in, arm stays at Track 0's +3.0.
	arm, _ := sk.LocalBone("arm")
	if !near(arm.Rotation, 3.0, 1e-4) {
		t.Fatalf("t=0 arm rot = %v, want 3.0", arm.Rotation)
	}
	// At 50% (100ms), shortest-arc blend from +3.0 to -3.0 crosses +/-pi (cos == -1).
	sk.Update(100 * ms)
	arm, _ = sk.LocalBone("arm")
	if !near(float32(math.Cos(float64(arm.Rotation))), -1, 1e-4) {
		t.Fatalf("t=100ms shortest-arc arm rot = %v (cos=%v), want +/-pi", arm.Rotation, math.Cos(float64(arm.Rotation)))
	}
	// leg remains untouched at 0.6.
	leg, _ := sk.LocalBone("leg")
	if !near(leg.Rotation, 0.6, 1e-4) {
		t.Fatalf("leg rot during Track 1 crossfade = %v, want 0.6", leg.Rotation)
	}

	// Finish crossfade -> arm is -3.0, TrackBlending(1) is false.
	sk.Update(100 * ms)
	if sk.TrackBlending(1) {
		t.Fatal("TrackBlending(1) = true after duration")
	}
	arm, _ = sk.LocalBone("arm")
	if !near(arm.Rotation, -3.0, 1e-4) {
		t.Fatalf("post-crossfade arm rot = %v, want -3.0", arm.Rotation)
	}

	// Crossfade Track 1 from aim_neg (keys arm) into upper_nod (keys root, NOT arm).
	// arm must fade smoothly back to Track 0 (+3.0) with NO pop at completion!
	if err := sk.CrossfadeTrack(1, "upper_nod", 200*ms, skeletal.TrackConfig{Loop: true}); err != nil {
		t.Fatal(err)
	}
	sk.Update(100 * ms)
	// At 50%, arm is halfway between Track 0 (+3) and outgoing (-3) -> +/-pi!
	arm, _ = sk.LocalBone("arm")
	if !near(float32(math.Cos(float64(arm.Rotation))), -1, 1e-4) {
		t.Fatalf("mid fade-out arm rot = %v, want +/-pi", arm.Rotation)
	}
	sk.Update(100 * ms)
	arm, _ = sk.LocalBone("arm")
	if !near(arm.Rotation, 3.0, 1e-4) {
		t.Fatalf("post fade-out arm rot = %v, want 3.0 (Track 0 restored)", arm.Rotation)
	}

	// Interrupting a crossfade on Track 1 preserves exact continuity with zero pop.
	if err := sk.CrossfadeTrack(1, "aim_zero", 200*ms, skeletal.TrackConfig{Loop: true, BoneMask: []string{"arm"}}); err != nil {
		t.Fatal(err)
	}
	sk.Update(100 * ms)
	midArm, _ := sk.LocalBone("arm")
	if err := sk.CrossfadeTrack(1, "aim_neg", 100*ms, skeletal.TrackConfig{Loop: true, BoneMask: []string{"arm"}}); err != nil {
		t.Fatal(err)
	}
	afterInt, _ := sk.LocalBone("arm")
	if !near(afterInt.Rotation, midArm.Rotation, 1e-4) {
		t.Fatalf("interrupted Track 1 arm rot popped: got %v, want %v", afterInt.Rotation, midArm.Rotation)
	}
}

func TestMultiTrackTimeScaleAndDeterministicPerTrackEvents(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
animations:
  walk:
    duration: 0.4
    loop: true
    events:
      - {time: 0, name: start}
      - {time: 0.2, name: step}
  shoot:
    duration: 0.4
    events:
      - {time: 0.1, name: bang}
      - {time: 0.4, name: reload}
  rev:
    duration: 0.4
    events:
      - {time: 0, name: zero}
      - {time: 0.1, name: early}
      - {time: 0.3, name: late}
      - {time: 0.4, name: end}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	sk := skeletal.NewSkeleton(data, nil)
	var got []string
	sk.OnEvent = func(anim, name string) {
		got = append(got, anim+":"+name)
	}

	// Track 0: walk at 1x speed (looping).
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{Loop: true, TimeScale: 1}); err != nil {
		t.Fatal(err)
	}
	// Track 1: shoot at 2x speed (non-looping).
	if err := sk.SetTrack(1, "shoot", skeletal.TrackConfig{Loop: false, TimeScale: 2}); err != nil {
		t.Fatal(err)
	}

	// Step 100ms:
	// Track 0 [0, 100ms): walk:start
	// Track 1 [0, 200ms): shoot:bang (at 100ms)
	sk.Update(100 * ms)
	want := []string{"walk:start", "shoot:bang"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("step1 events = %v, want %v", got, want)
	}

	// Pause Track 1 (TimeScale = 0) and step 150ms:
	// Track 0 [100ms, 250ms): walk:step (at 200ms)
	// Track 1 paused -> no events, not done!
	if err := sk.SetTrackTimeScale(1, 0); err != nil {
		t.Fatal(err)
	}
	got = nil
	sk.Update(150 * ms)
	if !reflect.DeepEqual(got, []string{"walk:step"}) {
		t.Fatalf("paused track1 events = %v, want [walk:step]", got)
	}
	if sk.TrackDone(1) {
		t.Fatal("paused track 1 unexpectedly Done")
	}

	// Resume Track 1 at 2x and step 150ms -> Track 1 advances 200ms -> 400ms (Done, fires reload).
	if err := sk.SetTrackTimeScale(1, 2); err != nil {
		t.Fatal(err)
	}
	got = nil
	sk.Update(150 * ms)
	if !reflect.DeepEqual(got, []string{"shoot:reload"}) {
		t.Fatalf("resumed track1 events = %v, want [shoot:reload]", got)
	}
	if !sk.TrackDone(1) {
		t.Fatal("track 1 not Done after reaching duration")
	}

	// Reverse one-shot playback on Track 2 (TimeScale: -1) fires events in reverse order end -> late -> early -> zero.
	sk.ResetToBindPose()
	got = nil
	if err := sk.SetTrack(2, "rev", skeletal.TrackConfig{Loop: false, TimeScale: -1}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		sk.Update(100 * ms)
	}
	wantRev := []string{"rev:end", "rev:late", "rev:early", "rev:zero"}
	if !reflect.DeepEqual(got, wantRev) {
		t.Fatalf("reverse one-shot events = %v, want %v", got, wantRev)
	}
	if !sk.TrackDone(2) {
		t.Fatal("reverse one-shot track 2 not Done")
	}

	// Re-entrant OnEvent clearing Track 0 stops remaining events on Track 0 without disturbing Track 1.
	sk.ResetToBindPose()
	got = nil
	sk.OnEvent = func(anim, name string) {
		got = append(got, anim+":"+name)
		if anim == "walk" && name == "start" {
			sk.ClearTrack(0)
		}
	}
	_ = sk.SetTrack(0, "walk", skeletal.TrackConfig{Loop: true})
	_ = sk.SetTrack(1, "shoot", skeletal.TrackConfig{Loop: false})
	sk.Update(300 * ms)
	if !reflect.DeepEqual(got, []string{"walk:start", "shoot:bang"}) {
		t.Fatalf("reentrant events = %v, want [walk:start shoot:bang]", got)
	}
}

func TestMultiTrackEdgeCaseGuards(t *testing.T) {
	data := loadRunner(t)
	sk := skeletal.NewSkeleton(data, nil)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	if err := sk.SetTrack(-1, "walk", skeletal.TrackConfig{}); err == nil {
		t.Fatal("SetTrack(-1) succeeded, want error")
	}
	if err := sk.SetTrack(skeletal.MaxTracks, "walk", skeletal.TrackConfig{}); err == nil {
		t.Fatal("SetTrack(MaxTracks) succeeded, want error")
	}
	if err := sk.SetTrack(1_000_000_000, "walk", skeletal.TrackConfig{}); err == nil {
		t.Fatal("SetTrack(huge) succeeded, want error")
	}
	if err := sk.CrossfadeTrack(-2, "walk", 100*ms, skeletal.TrackConfig{}); err == nil {
		t.Fatal("CrossfadeTrack(-2) succeeded, want error")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{Weight: nan}); err == nil {
		t.Fatal("NaN weight succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{Weight: inf}); err == nil {
		t.Fatal("Inf weight succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{Weight: -0.1}); err == nil {
		t.Fatal("negative weight succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{Weight: 1.5}); err == nil {
		t.Fatal("weight > 1 succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{TimeScale: nan}); err == nil {
		t.Fatal("NaN timeScale succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{TimeScale: inf}); err == nil {
		t.Fatal("Inf timeScale succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{BlendMode: skeletal.BlendMode(99)}); err == nil {
		t.Fatal("invalid BlendMode succeeded")
	}
	if err := sk.SetTrack(0, "missing_anim", skeletal.TrackConfig{}); err == nil {
		t.Fatal("unknown anim succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{BoneMask: []string{"ghost_bone"}}); err == nil {
		t.Fatal("unknown boneMask succeeded")
	}
	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{SlotMask: []string{"ghost_slot"}}); err == nil {
		t.Fatal("unknown slotMask succeeded")
	}
	if err := sk.SetTrackWeight(-1, 0.5); err == nil {
		t.Fatal("SetTrackWeight(-1) succeeded")
	}
	if err := sk.SetTrackWeight(0, nan); err == nil {
		t.Fatal("SetTrackWeight(NaN) succeeded")
	}
	if err := sk.SetTrackTimeScale(skeletal.MaxTracks, 1); err == nil {
		t.Fatal("SetTrackTimeScale(MaxTracks) succeeded")
	}
	if err := sk.SetTrackTimeScale(0, inf); err == nil {
		t.Fatal("SetTrackTimeScale(Inf) succeeded")
	}

	// Out-of-range queries and clears are safe no-ops.
	sk.ClearTrack(-1)
	sk.ClearTrack(999)
	if sk.TrackAnimation(-1) != "" || sk.TrackDone(999) || sk.TrackBlending(-1) || sk.TrackWeight(999) != 0 {
		t.Fatal("out-of-range track queries returned non-zero")
	}
	var nilSk *skeletal.Skeleton
	nilSk.ClearTrack(0)
	if nilSk.TrackAnimation(0) != "" || nilSk.TrackDone(0) || nilSk.TrackBlending(0) || nilSk.TrackWeight(0) != 0 {
		t.Fatal("nil skeleton track queries returned non-zero")
	}
}

func TestDrawOrderReordersDrawAndHitTest(t *testing.T) {
	raw := []byte(`version: 1
name: order_rig
bones:
  - {name: root}
slots:
  - {name: back, bone: root}
  - {name: mid, bone: root}
  - {name: front, bone: root}
skins:
  default:
    back: {frame: back}
    mid: {frame: mid}
    front: {frame: front}
animations:
  swap:
    duration: 0.6
    drawOrder:
      - {time: 0.2, offsets: [{slot: back, offset: 2}]}
      - {time: 0.4, offsets: []}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"back":  {Name: "back", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"mid":   {Name: "mid", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"front": {Name: "front", X: 32, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
	}, color.RGBA{255, 255, 255, 255})
	sk := skeletal.NewSkeleton(data, atlas)
	if err := sk.Play("swap", false); err != nil {
		t.Fatal(err)
	}

	checkOrder := func(label string, wantSX []float32, wantTopHit string) {
		t.Helper()
		d := core.NewDrawing(nil)
		sk.Draw(d)
		imgs := gametest.ImageDraws(d)
		if len(imgs) != len(wantSX) {
			t.Fatalf("%s: got %d draws, want %d", label, len(imgs), len(wantSX))
		}
		for i, wx := range wantSX {
			if imgs[i].SX != wx {
				t.Fatalf("%s: draw[%d].SX = %v, want %v", label, i, imgs[i].SX, wx)
			}
		}
		hit, ok := sk.HitTest(8, 8)
		if !ok || hit != wantTopHit {
			t.Fatalf("%s: HitTest(8,8) = (%q, %v), want (%q, true)", label, hit, ok, wantTopHit)
		}
	}

	// At t=0.0s (before first drawOrder keyframe at 0.2s): bind order [back(0), mid(16), front(32)].
	checkOrder("t=0.0s", []float32{0, 16, 32}, "front")

	// At t=0.25s: back moved by +2 -> [mid(16), front(32), back(0)].
	sk.Update(250 * ms)
	checkOrder("t=0.25s", []float32{16, 32, 0}, "back")

	// At t=0.45s: empty offsets restores bind order [back(0), mid(16), front(32)].
	sk.Update(200 * ms)
	checkOrder("t=0.45s", []float32{0, 16, 32}, "front")
}

func TestSlotColorTimelinesAndBlendModesRigidAndMesh(t *testing.T) {
	raw := []byte(`version: 1
name: color_blend
bones:
  - {name: root}
slots:
  - {name: base, bone: root}
  - {name: glow, bone: root, color: "#ff8040", blend: additive}
  - {name: shadow, bone: root, blend: multiply}
  - {name: flare, bone: root, blend: screen}
  - {name: mesh_add, bone: root, color: "#00ff80", blend: additive}
  - {name: mesh_mul, bone: root, blend: multiply}
skins:
  default:
    base: {frame: f}
    glow: {frame: f}
    shadow: {frame: f}
    flare: {frame: f}
    mesh_add:
      mesh:
        frame: f
        uvs: [0, 0, 1, 0, 0, 1]
        vertices: [0, 0, 16, 0, 0, 16]
        triangles: [0, 1, 2]
        weights:
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
    mesh_mul:
      mesh:
        frame: f
        uvs: [0, 0, 1, 0, 0, 1]
        vertices: [20, 0, 36, 0, 20, 16]
        triangles: [0, 1, 2]
        weights:
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
animations:
  tint_anim:
    duration: 1
    slots:
      glow:
        color:
          - {time: 0, color: "#ff0000"}
          - {time: 1, color: "#0000ff80"}
      mesh_add:
        color:
          - {time: 0, color: "#00ff00"}
          - {time: 1, color: "#0000ff80"}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"f": {Name: "f", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
	}, color.RGBA{255, 255, 255, 255})
	sk := skeletal.NewSkeleton(data, atlas)

	// Bind pose check: rigid slot composites & tints, and separate mesh DrawVertices per blend mode.
	d := core.NewDrawing(nil)
	sk.Draw(d)
	assertSaveRestoreBalanced(t, d.Ops)

	imgs := gametest.ImageDraws(d)
	if len(imgs) != 4 {
		t.Fatalf("got %d rigid image draws, want 4", len(imgs))
	}
	wantComp := []core.CompositeOp{
		core.CompositeSourceOver,
		core.CompositeLighter,
		core.CompositeMultiply,
		core.CompositeScreen,
	}
	for i, wc := range wantComp {
		if imgs[i].Composite != wc {
			t.Fatalf("rigid draw[%d].Composite = %v, want %v", i, imgs[i].Composite, wc)
		}
	}
	if imgs[0].Tinted {
		t.Fatal("base slot unexpectedly tinted")
	}
	if !imgs[1].Tinted || imgs[1].Tint != core.RGB(0xff8040) {
		t.Fatalf("glow slot tint = (tinted=%v, %#08x), want (true, %#08x)", imgs[1].Tinted, uint32(imgs[1].Tint), uint32(core.RGB(0xff8040)))
	}

	// Verify mesh_add (CompositeLighter + #00ff80) and mesh_mul (CompositeMultiply) emitted distinct DrawVertices wrapped in Save/SetComposite/Restore.
	var meshOps []struct {
		comp  core.CompositeOp
		color core.Color
	}
	curComp := core.CompositeSourceOver
	compStack := []core.CompositeOp{}
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			compStack = append(compStack, curComp)
		case core.DrawRestore:
			curComp = compStack[len(compStack)-1]
			compStack = compStack[:len(compStack)-1]
		case core.DrawComposite:
			curComp = op.Composite()
		case core.DrawVertices:
			verts := d.MeshVertices(op)
			if len(verts) == 0 {
				t.Fatal("empty DrawVertices op")
			}
			meshOps = append(meshOps, struct {
				comp  core.CompositeOp
				color core.Color
			}{curComp, verts[0].Color})
		}
	}
	if len(meshOps) != 2 {
		t.Fatalf("got %d DrawVertices ops, want 2: %+v", len(meshOps), meshOps)
	}
	if meshOps[0].comp != core.CompositeLighter || meshOps[0].color != core.RGB(0x00ff80) {
		t.Fatalf("mesh_add = %+v, want (Lighter, #00ff80ff)", meshOps[0])
	}
	if meshOps[1].comp != core.CompositeMultiply || meshOps[1].color != 0 {
		t.Fatalf("mesh_mul = %+v, want (Multiply, 0 untinted)", meshOps[1])
	}
	if curComp != core.CompositeSourceOver {
		t.Fatalf("composite not restored after Draw: got %v", curComp)
	}

	// Advance SlotTimeline.Color halfway (t = 0.5s):
	// glow: lerp(#ff0000ff, #0000ff80, 0.5) -> RGB approx (0x80, 0x00, 0x80), alpha approx 0.751
	// mesh_add: lerp(#00ff00ff, #0000ff80, 0.5) -> RGB approx (0x00, 0x80, 0x80), alpha approx 0.751
	if err := sk.Play("tint_anim", false); err != nil {
		t.Fatal(err)
	}
	sk.Update(500 * ms)
	d2 := core.NewDrawing(nil)
	sk.Draw(d2)
	assertSaveRestoreBalanced(t, d2.Ops)
	imgs2 := gametest.ImageDraws(d2)
	if !imgs2[1].Tinted || imgs2[1].Tint != core.RGB(0x800080) {
		t.Fatalf("t=0.5s glow tint = %#08x, want %#08x", uint32(imgs2[1].Tint), uint32(core.RGB(0x800080)))
	}
	wantAlpha := float32(1.0+128.0/255.0) * 0.5
	if !near(imgs2[1].Alpha, wantAlpha, 1e-2) {
		t.Fatalf("t=0.5s glow alpha = %v, want %v", imgs2[1].Alpha, wantAlpha)
	}
	for i := range d2.Ops {
		if d2.Ops[i].Kind == core.DrawVertices {
			verts := d2.MeshVertices(&d2.Ops[i])
			c := verts[0].Color
			g := uint8((c >> 16) & 0xff)
			b := uint8((c >> 8) & 0xff)
			a := uint8(c & 0xff)
			if g < 126 || g > 129 || b < 126 || b > 129 || a < 190 || a > 194 {
				t.Fatalf("t=0.5s mesh_add color = %#08x (g=%d,b=%d,a=%d), want ~(0,128,128,192)", uint32(c), g, b, a)
			}
			break
		}
	}
}

func TestClippingAttachmentsRigidWeightedEndSlotAndBalancing(t *testing.T) {
	raw := []byte(`version: 1
name: eye_rig
bones:
  - {name: root}
  - {name: lid, parent: root}
slots:
  - {name: bg, bone: root}
  - {name: mask, bone: root}
  - {name: pupil, bone: root}
  - {name: after, bone: root}
skins:
  default:
    bg: {frame: full}
    mask:
      clipping:
        endSlot: pupil
        vertices: [10, 10, 30, 10, 30, 30, 10, 30]
    pupil: {frame: full}
    after: {frame: full}
  weighted:
    bg: {frame: full}
    mask:
      clipping:
        endSlot: pupil
        vertices: [10, 10, 30, 10, 30, 30, 10, 30]
        weights:
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: lid, w: 1}]
          - [{bone: lid, w: 1}]
    pupil: {frame: full}
    after: {frame: full}
animations:
  reorder_end_before_clip:
    duration: 1
    drawOrder:
      - {time: 0, offsets: [{slot: pupil, offset: -2}]}
  move_lid:
    duration: 1
    bones:
      lid:
        translate: [{time: 0, x: 0, y: 10}]
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"full": {Name: "full", X: 0, Y: 0, W: 40, H: 40, Width: 40, Height: 40},
	}, color.RGBA{255, 255, 255, 255})

	sk := skeletal.NewSkeleton(data, atlas)

	// 1. Rigid clipping: bg unclipped, pupil clipped to [10,30]x[10,30], after unclipped.
	d := core.NewDrawing(nil)
	sk.Draw(d)
	_, clips := assertSaveRestoreBalanced(t, d.Ops)
	if clips != 1 {
		t.Fatalf("rigid clip count = %d, want 1", clips)
	}
	imgs := gametest.ImageDraws(d)
	if len(imgs) != 3 {
		t.Fatalf("got %d image draws, want 3 (bg, pupil, after)", len(imgs))
	}
	if len(imgs[0].Clip) != 0 {
		t.Fatalf("bg unexpectedly clipped: %+v", imgs[0].Clip)
	}
	if len(imgs[1].Clip) == 0 {
		t.Fatal("pupil was NOT clipped")
	}
	if len(imgs[2].Clip) != 0 {
		t.Fatalf("after unexpectedly clipped (EndSlot did not pop): %+v", imgs[2].Clip)
	}

	// Verify pixel rasterization with softraster.Rasterize when `after` is hidden:
	// pupil drawn with bg/after hidden should only appear inside [10,30]x[10,30]!
	sk.SetAttachment("bg", "")
	sk.SetAttachment("after", "")
	dPix := core.NewDrawing(nil)
	sk.Draw(dPix)
	img, _ := softraster.Rasterize(dPix, 40, 40, 0)
	if px := img.RGBAAt(20, 20); px.A == 0 {
		t.Fatalf("inside clip (20,20) alpha = 0, want opaque")
	}
	if px := img.RGBAAt(2, 2); px.A != 0 {
		t.Fatalf("outside clip (2,2) alpha = %d, want 0 (clipped)", px.A)
	}
	// HitTest respects clipping mask on pupil (non-hittable mask slot itself).
	if hit, ok := sk.HitTest(20, 20); !ok || hit != "pupil" {
		t.Fatalf("HitTest inside clip (20,20) = (%q, %v), want (pupil, true)", hit, ok)
	}
	if hit, ok := sk.HitTest(2, 2); ok {
		t.Fatalf("HitTest outside clip (2,2) = (%q, true), want clipped miss", hit)
	}

	// Hiding the clipping slot disables clipping!
	sk.SetAttachment("mask", "")
	if hit, ok := sk.HitTest(2, 2); !ok || hit != "pupil" {
		t.Fatalf("HitTest with hidden mask (2,2) = (%q, %v), want (pupil, true)", hit, ok)
	}
	sk.ClearAttachment("mask")
	sk.ClearAttachment("bg")
	sk.ClearAttachment("after")

	// 2. Weighted clipping polygon deforms when bone `lid` translates by +10 Y (y extends to 40).
	if err := sk.SetSkin("weighted"); err != nil {
		t.Fatal(err)
	}
	if err := sk.Play("move_lid", false); err != nil {
		t.Fatal(err)
	}
	sk.SetAttachment("bg", "")
	sk.SetAttachment("after", "")
	if hit, ok := sk.HitTest(20, 35); !ok || hit != "pupil" {
		t.Fatalf("weighted clip HitTest(20,35) = (%q, %v), want (pupil, true) after lid +10Y", hit, ok)
	}
	if hit, ok := sk.HitTest(20, 5); ok {
		t.Fatalf("weighted clip HitTest(20,5) = (%q, true), want miss", hit)
	}
	dW := core.NewDrawing(nil)
	sk.Draw(dW)
	assertSaveRestoreBalanced(t, dW.Ops)
	sk.ClearAttachment("bg")
	sk.ClearAttachment("after")

	// 3. DrawOrder moves EndSlot (`pupil`) BEFORE `mask`: `after` is clipped and Save/Restore stays balanced!
	if err := sk.Play("reorder_end_before_clip", false); err != nil {
		t.Fatal(err)
	}
	dRe := core.NewDrawing(nil)
	sk.Draw(dRe)
	assertSaveRestoreBalanced(t, dRe.Ops)
	imgsRe := gametest.ImageDraws(dRe)
	if len(imgsRe) != 3 {
		t.Fatalf("reordered got %d image draws, want 3", len(imgsRe))
	}
	if len(imgsRe[0].Clip) != 0 || len(imgsRe[1].Clip) != 0 || len(imgsRe[2].Clip) == 0 {
		t.Fatalf("reordered clip states = [%d, %d, %d], want [0, 0, >0]", len(imgsRe[0].Clip), len(imgsRe[1].Clip), len(imgsRe[2].Clip))
	}

	// 4. Nested clipping (second clip starts before first's EndSlot), omitted EndSlot, and <3 vertex guard!
	sdEdge := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones:   []skeletal.BoneData{{Name: "root", ScaleX: 1, ScaleY: 1}},
		Slots: []skeletal.SlotData{
			{Name: "clip1", Bone: "root", Alpha: 1},
			{Name: "s1", Bone: "root", Alpha: 1},
			{Name: "clip2", Bone: "root", Alpha: 1},
			{Name: "s2", Bone: "root", Alpha: 1},
			{Name: "clip_degen", Bone: "root", Alpha: 1},
			{Name: "s3", Bone: "root", Alpha: 1},
			{Name: "clip_open", Bone: "root", Alpha: 1},
			{Name: "s4", Bone: "root", Alpha: 1},
		},
		Skins: map[string]skeletal.Skin{
			"default": {
				// clip1 targets s3, but clip2 starts before s3 -> clip1 must pop before clip2 pushes!
				"clip1":      {ScaleX: 1, ScaleY: 1, Clipping: &skeletal.ClippingAttachment{EndSlot: "s3", Vertices: []float32{0, 0, 20, 0, 20, 20, 0, 20}}},
				"s1":         {Frame: "full", ScaleX: 1, ScaleY: 1},
				"clip2":      {ScaleX: 1, ScaleY: 1, Clipping: &skeletal.ClippingAttachment{EndSlot: "s2", Vertices: []float32{5, 5, 15, 5, 15, 15, 5, 15}}},
				"s2":         {Frame: "full", ScaleX: 1, ScaleY: 1},
				"clip_degen": {ScaleX: 1, ScaleY: 1, Clipping: &skeletal.ClippingAttachment{EndSlot: "s3", Vertices: []float32{0, 0, 10, 10}}}, // < 3 vertices!
				"s3":         {Frame: "full", ScaleX: 1, ScaleY: 1},
				"clip_open":  {ScaleX: 1, ScaleY: 1, Clipping: &skeletal.ClippingAttachment{Vertices: []float32{0, 0, 30, 0, 30, 30}}}, // empty EndSlot -> clips to end!
				"s4":         {Frame: "full", ScaleX: 1, ScaleY: 1},
			},
		},
	}
	skEdge := skeletal.NewSkeleton(sdEdge, atlas)
	dEdge := core.NewDrawing(nil)
	skEdge.Draw(dEdge)
	_, edgeClips := assertSaveRestoreBalanced(t, dEdge.Ops)
	if edgeClips != 3 {
		t.Fatalf("edge clip count = %d, want 3 (clip1, clip2, clip_open; clip_degen skipped)", edgeClips)
	}
	imgsEdge := gametest.ImageDraws(dEdge)
	if len(imgsEdge) != 4 {
		t.Fatalf("edge draws = %d, want 4", len(imgsEdge))
	}
	// s1 clipped by clip1, s2 clipped by clip2 (NOT nested clip1+clip2!), s3 unclipped (clip2 ended at s2 and clip_degen <3 verts), s4 clipped by clip_open.
	if len(imgsEdge[0].Clip) == 0 || len(imgsEdge[1].Clip) == 0 || len(imgsEdge[2].Clip) != 0 || len(imgsEdge[3].Clip) == 0 {
		t.Fatalf("edge clip lengths = [%d, %d, %d, %d], want [>0, >0, 0, >0]", len(imgsEdge[0].Clip), len(imgsEdge[1].Clip), len(imgsEdge[2].Clip), len(imgsEdge[3].Clip))
	}
	// Verify clip2 popped clip1 rather than intersecting with clip1: s2's Clip slice has exactly 1 DrawClip op.
	s2ClipOps := 0
	for _, c := range imgsEdge[1].Clip {
		if c.Op.Kind == core.DrawClip {
			s2ClipOps++
		}
	}
	if s2ClipOps != 1 {
		t.Fatalf("s2 had %d active clips, want 1 (clip1 must pop before clip2 pushes)", s2ClipOps)
	}
	// Verify HitTest under consecutive clippers: hide s3 and s4 so s2 (clipped to [5,15]x[5,15]) and s1 (clipped to [0,20]x[0,20]) are exposed.
	// Point (10,10) is inside clip2 -> hits s2; point (18,18) is outside clip2 but inside clip1 -> falls through to s1; point (25,25) is outside both -> miss!
	skEdge.SetAttachment("s3", "")
	skEdge.SetAttachment("s4", "")
	if hit, ok := skEdge.HitTest(10, 10); !ok || hit != "s2" {
		t.Fatalf("consecutive clip HitTest(10,10) = (%q, %v), want (s2, true)", hit, ok)
	}
	if hit, ok := skEdge.HitTest(18, 18); !ok || hit != "s1" {
		t.Fatalf("consecutive clip HitTest(18,18) = (%q, %v), want (s1, true)", hit, ok)
	}
	if hit, ok := skEdge.HitTest(25, 25); ok {
		t.Fatalf("consecutive clip HitTest(25,25) = (%q, true), want miss", hit)
	}
}

func TestMultiTrackBeforeModifierStackAndZeroAllocs(t *testing.T) {
	raw := []byte(`version: 1
name: full_stack
bones:
  - {name: root}
  - {name: upper, parent: root, length: 20}
  - {name: lower, parent: upper, x: 20, length: 20}
  - {name: tip, parent: lower, x: 20}
  - {name: leg, parent: root, y: 10}
slots:
  - {name: mask, bone: root}
  - {name: body, bone: upper, color: "#ff8040", blend: additive}
  - {name: leg, bone: leg}
skins:
  default:
    mask:
      clipping:
        endSlot: body
        vertices: [-40, -40, 80, -40, 80, 40, -40, 40]
        weights:
          - [{bone: root, w: 1}]
          - [{bone: upper, w: 1}]
          - [{bone: lower, w: 1}]
          - [{bone: root, w: 1}]
    body: {frame: f}
    leg: {frame: f}
animations:
  walk:
    duration: 0.4
    loop: true
    bones:
      leg:
        rotate: [{time: 0, angle: 0}, {time: 0.2, angle: 0.5}, {time: 0.4, angle: 0}]
    slots:
      body:
        color: [{time: 0, color: "#ff8040"}, {time: 0.4, color: "#4080ff"}]
    drawOrder:
      - {time: 0.1, offsets: [{slot: leg, offset: -1}]}
      - {time: 0.3, offsets: []}
    events:
      - {time: 0.2, name: step}
  aim:
    duration: 0.4
    loop: true
    bones:
      upper:
        rotate: [{time: 0, angle: 0.2}, {time: 0.4, angle: 0.4}]
  flinch:
    duration: 0.4
    loop: true
    bones:
      upper:
        rotate: [{time: 0, angle: 0.1}, {time: 0.4, angle: -0.1}]
constraints:
  - name: arm_ik
    kind: two_bone_ik
    twoBoneIK: {root: upper, mid: lower, tip: tip}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"f": {Name: "f", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
	}, color.RGBA{255, 255, 255, 255})
	sk := skeletal.NewSkeleton(data, atlas)
	events := 0
	sk.OnEvent = func(_, _ string) { events++ }

	if err := sk.SetTrack(0, "walk", skeletal.TrackConfig{Loop: true}); err != nil {
		t.Fatal(err)
	}
	if err := sk.CrossfadeTrack(1, "aim", 200*ms, skeletal.TrackConfig{Loop: true, BoneMask: []string{"upper"}}); err != nil {
		t.Fatal(err)
	}
	if err := sk.SetTrack(2, "flinch", skeletal.TrackConfig{Loop: true, BlendMode: skeletal.BlendAdditive, Weight: 0.5}); err != nil {
		t.Fatal(err)
	}
	if err := sk.SetConstraintTarget("arm_ik", 20, 20); err != nil {
		t.Fatal(err)
	}

	// Verify ModifierStack runs AFTER multi-track mixing (tip still solves to target (20, 20)).
	sk.Update(50 * ms)
	tip, _ := sk.WorldBone("tip")
	if d := float32(math.Hypot(float64(tip.X-20), float64(tip.Y-20))); !(d <= 0.05) {
		t.Fatalf("IK tip after multi-track = (%v,%v) dist=%v, want (20,20)", tip.X, tip.Y, d)
	}

	// Warm up crossfade and steady state, then assert 0 allocs/run for Update and HitTest!
	for range 20 {
		sk.Update(16 * ms)
	}
	if events == 0 {
		t.Fatal("expected events during warmup")
	}
	// Test both crossfading AND steady-state Update for 0 allocs/run.
	_ = sk.CrossfadeTrack(1, "aim", 5*time.Second, skeletal.TrackConfig{Loop: true, BoneMask: []string{"upper"}})
	allocsUpdate := testing.AllocsPerRun(50, func() {
		sk.Update(16 * ms)
	})
	if allocsUpdate != 0 {
		t.Fatalf("multi-track Update + IK + DrawOrder + Color allocated %v allocs/run, want 0", allocsUpdate)
	}
	allocsHit := testing.AllocsPerRun(50, func() {
		_, _ = sk.HitTest(10, 10)
	})
	if allocsHit != 0 {
		t.Fatalf("HitTest with DrawOrder + weighted Clipping allocated %v allocs/run, want 0", allocsHit)
	}
}

func TestLayeredRigRoundTripAndValidationErrors(t *testing.T) {
	data, err := skeletal.Load(layeredYAML)
	if err != nil {
		t.Fatalf("Load(layered.skel.yaml): %v", err)
	}
	out, err := skeletal.Encode(data)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, layeredYAML) {
		t.Fatalf("Encode(Load(layered.skel.yaml)) differs:\n%s\nwant:\n%s", out, layeredYAML)
	}

	cases := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "slot invalid hex color",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r, color: \"#xyz\"}]\n",
			want: "invalid color",
		},
		{
			name: "slot reserved zero transparent black",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r, color: \"#00000000\"}]\n",
			want: "reserved",
		},
		{
			name: "slot unknown blend",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r, blend: overlay}]\n",
			want: "unknown slot blend mode",
		},
		{
			name: "slot color timeline invalid hex",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nanimations:\n  a:\n    slots:\n      s:\n        color: [{time: 0, color: red}]\n",
			want: "invalid color",
		},
		{
			name: "slot color timeline unknown field",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nanimations:\n  a:\n    slots:\n      s:\n        color: [{time: 0, color: \"#ff0000\", extra: 1}]\n",
			want: "unknown field",
		},
		{
			name: "drawOrder unknown slot",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nanimations:\n  a:\n    drawOrder: [{time: 0, offsets: [{slot: ghost, offset: 0}]}]\n",
			want: "unknown slot",
		},
		{
			name: "drawOrder duplicate slot",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: a, bone: r}, {name: b, bone: r}]\nanimations:\n  x:\n    drawOrder: [{time: 0, offsets: [{slot: a, offset: 1}, {slot: a, offset: 0}]}]\n",
			want: "duplicate slot",
		},
		{
			name: "drawOrder offset out of range",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: a, bone: r}, {name: b, bone: r}]\nanimations:\n  x:\n    drawOrder: [{time: 0, offsets: [{slot: a, offset: 2}]}]\n",
			want: "outside",
		},
		{
			name: "drawOrder colliding destinations",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: a, bone: r}, {name: b, bone: r}]\nanimations:\n  x:\n    drawOrder: [{time: 0, offsets: [{slot: a, offset: 1}, {slot: b, offset: 0}]}]\n",
			want: "both target",
		},
		{
			name: "drawOrder unknown field",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: a, bone: r}]\nanimations:\n  x:\n    drawOrder: [{time: 0, offsets: [], bogus: 1}]\n",
			want: "unknown field",
		},
		{
			name: "clipping unknown endSlot",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: m, bone: r}]\nskins:\n  default:\n    m:\n      clipping:\n        endSlot: ghost\n        vertices: [0, 0, 1, 0, 0, 1]\n",
			want: "unknown endSlot",
		},
		{
			name: "clipping odd vertices",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: m, bone: r}]\nskins:\n  default:\n    m:\n      clipping:\n        vertices: [0, 0, 1]\n",
			want: "x/y pairs",
		},
		{
			name: "clipping weights mismatch",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: m, bone: r}]\nskins:\n  default:\n    m:\n      clipping:\n        vertices: [0, 0, 1, 0, 0, 1]\n        weights: [[{bone: r, w: 1}]]\n",
			want: "must match vertices",
		},
		{
			name: "clipping unknown bone weight",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: m, bone: r}]\nskins:\n  default:\n    m:\n      clipping:\n        vertices: [0, 0, 1, 0, 0, 1]\n        weights: [[{bone: ghost, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\n",
			want: "invalid clipping weight",
		},
		{
			name: "mesh and clipping mutually exclusive",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: m, bone: r}]\nskins:\n  default:\n    m:\n      mesh:\n        frame: f\n        uvs: [0, 0, 1, 0, 0, 1]\n        vertices: [0, 0, 1, 0, 0, 1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\n      clipping:\n        vertices: [0, 0, 1, 0, 0, 1]\n",
			want: "both mesh and clipping",
		},
		{
			name: "clipping unknown field",
			doc:  "version: 1\nbones: [{name: r}]\nslots: [{name: m, bone: r}]\nskins:\n  default:\n    m:\n      clipping:\n        vertices: [0, 0, 1, 0, 0, 1]\n        extra: true\n",
			want: "unknown field",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := skeletal.Load([]byte(tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want substring %q", err, tc.want)
			}
		})
	}

	// Encode rejects unsupported CompositeOp on hand-built SlotData.
	bad := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones:   []skeletal.BoneData{{Name: "r", ScaleX: 1, ScaleY: 1}},
		Slots:   []skeletal.SlotData{{Name: "s", Bone: "r", Alpha: 1, Blend: core.CompositeOverlay}},
	}
	if _, err := skeletal.Encode(bad); err == nil || !strings.Contains(err.Error(), "unsupported slot blend mode") {
		t.Fatalf("Encode(bad blend) error = %v, want unsupported slot blend mode", err)
	}
}

func TestCrossfadeInterruptContinuityMaskWeightFadeAndAdditive(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
  - {name: torso, parent: root}
  - {name: arm, parent: torso}
  - {name: leg, parent: root}
animations:
  run:
    duration: 1
    loop: true
    bones:
      torso: {rotate: [{time: 0, angle: 0.2}], translate: [{time: 0, x: 0, y: -5}]}
      arm: {rotate: [{time: 0, angle: -0.4}]}
      leg: {rotate: [{time: 0, angle: 0.9}]}
  aimA:
    duration: 1
    loop: true
    bones:
      torso: {rotate: [{time: 0, angle: 1.0}]}
      arm: {rotate: [{time: 0, angle: 1.4}]}
      leg: {rotate: [{time: 0, angle: -1.0}]}
  aimB:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 0.2}]}
  aimC:
    duration: 1
    loop: true
    bones:
      torso: {rotate: [{time: 0, angle: -0.6}]}
      arm: {rotate: [{time: 0, angle: -1.2}]}
  addPos:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 2.0}]}
  addNeg:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: -2.0}]}
  addLarge:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 4.0}]}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	sk := skeletal.NewSkeleton(data, nil)
	if err := sk.Play("run", true); err != nil {
		t.Fatal(err)
	}

	// 1. Mid-fade-in interrupt with BOTH BoneMask shrinkage (dropping torso) AND Weight change (0.8 -> 0.5).
	if err := sk.CrossfadeTrack(1, "aimA", 200*ms, skeletal.TrackConfig{
		Loop:     true,
		Weight:   0.8,
		BoneMask: []string{"torso", "arm"},
	}); err != nil {
		t.Fatal(err)
	}
	sk.Update(100 * ms) // cf=0.5 -> effective weight 0.4 on torso & arm
	beforeTorso, _ := sk.LocalBone("torso")
	beforeArm, _ := sk.LocalBone("arm")

	if err := sk.CrossfadeTrack(1, "aimB", 200*ms, skeletal.TrackConfig{
		Loop:     true,
		Weight:   0.5,
		BoneMask: []string{"arm"},
	}); err != nil {
		t.Fatal(err)
	}
	afterTorso, _ := sk.LocalBone("torso")
	afterArm, _ := sk.LocalBone("arm")
	checkBone(t, "interrupt1 torso continuity", afterTorso, beforeTorso)
	checkBone(t, "interrupt1 arm continuity", afterArm, beforeArm)

	// 2. Nested double interrupt mid-way through fade-out of torso & weight change (0.5 -> 0.9), re-adding torso!
	sk.Update(100 * ms)
	midTorso2, _ := sk.LocalBone("torso")
	midArm2, _ := sk.LocalBone("arm")
	if err := sk.CrossfadeTrack(1, "aimC", 200*ms, skeletal.TrackConfig{
		Loop:     true,
		Weight:   0.9,
		BoneMask: []string{"torso", "arm"},
	}); err != nil {
		t.Fatal(err)
	}
	afterTorso2, _ := sk.LocalBone("torso")
	afterArm2, _ := sk.LocalBone("arm")
	checkBone(t, "nested interrupt2 torso continuity", afterTorso2, midTorso2)
	checkBone(t, "nested interrupt2 arm continuity", afterArm2, midArm2)

	// Verify leg was NEVER touched throughout all Track 1 interrupts.
	leg, _ := sk.LocalBone("leg")
	if !near(leg.Rotation, 0.9, 1e-4) {
		t.Fatalf("leg rot = %v, want 0.9", leg.Rotation)
	}

	// 3. Direct active track -> CrossfadeTrack with mask & weight change: zero pop at t=0.
	sk.ClearTrack(1)
	if err := sk.SetTrack(1, "aimA", skeletal.TrackConfig{
		Loop:     true,
		Weight:   0.8,
		BoneMask: []string{"torso", "arm"},
	}); err != nil {
		t.Fatal(err)
	}
	preMaskTorso, _ := sk.LocalBone("torso")
	preMaskArm, _ := sk.LocalBone("arm")
	if err := sk.CrossfadeTrack(1, "aimB", 200*ms, skeletal.TrackConfig{
		Loop:     true,
		Weight:   0.3,
		BoneMask: []string{"arm"},
	}); err != nil {
		t.Fatal(err)
	}
	postMaskTorso, _ := sk.LocalBone("torso")
	postMaskArm, _ := sk.LocalBone("arm")
	checkBone(t, "mask/weight crossfade t=0 torso", postMaskTorso, preMaskTorso)
	checkBone(t, "mask/weight crossfade t=0 arm", postMaskArm, preMaskArm)
	// Finish crossfade -> torso returns smoothly to Track 0 (0.2), arm settles to lerp(-0.4, 0.2, 0.3) = -0.22.
	sk.Update(200 * ms)
	endTorso, _ := sk.LocalBone("torso")
	endArm, _ := sk.LocalBone("arm")
	if !near(endTorso.Rotation, 0.2, 1e-4) {
		t.Fatalf("post mask-drop torso rot = %v, want 0.2", endTorso.Rotation)
	}
	if !near(endArm.Rotation, -0.22, 1e-4) {
		t.Fatalf("post weight-change arm rot = %v, want -0.22", endArm.Rotation)
	}

	// 4. Additive opposite-sign rotation crossfade (+2.0 -> -2.0) blends linearly through 0 (not +/-pi)
	// and preserves |da| > pi without snapping at crossfade end.
	sk.ResetToBindPose()
	if err := sk.SetTrack(1, "addPos", skeletal.TrackConfig{Loop: true, BlendMode: skeletal.BlendAdditive}); err != nil {
		t.Fatal(err)
	}
	if err := sk.CrossfadeTrack(1, "addNeg", 200*ms, skeletal.TrackConfig{Loop: true, BlendMode: skeletal.BlendAdditive}); err != nil {
		t.Fatal(err)
	}
	sk.Update(100 * ms) // 50%: linear blend (+2.0)*0.5 + (-2.0)*0.5 == 0.0!
	addMid, _ := sk.LocalBone("arm")
	if !near(addMid.Rotation, 0, 1e-4) {
		t.Fatalf("additive +2 -> -2 midpoint rot = %v, want 0 (linear delta, not +/-pi)", addMid.Rotation)
	}
	// Interrupt additive crossfade into addLarge (+4.0, |da| > pi) with zero pop and no wrap snap at end.
	if err := sk.CrossfadeTrack(1, "addLarge", 200*ms, skeletal.TrackConfig{Loop: true, BlendMode: skeletal.BlendAdditive}); err != nil {
		t.Fatal(err)
	}
	addInt, _ := sk.LocalBone("arm")
	if !near(addInt.Rotation, addMid.Rotation, 1e-4) {
		t.Fatalf("additive interrupt popped: got %v, want %v", addInt.Rotation, addMid.Rotation)
	}
	sk.Update(100 * ms) // 50%: 0*0.5 + 4.0*0.5 == 2.0
	addHalf, _ := sk.LocalBone("arm")
	if !near(addHalf.Rotation, 2.0, 1e-4) {
		t.Fatalf("additive 0 -> +4 midpoint rot = %v, want 2.0", addHalf.Rotation)
	}
	sk.Update(100 * ms) // 100%: 4.0 (no snap at crossfade completion!)
	addEnd, _ := sk.LocalBone("arm")
	if !near(addEnd.Rotation, 4.0, 1e-4) {
		t.Fatalf("additive +4 completion rot = %v, want 4.0", addEnd.Rotation)
	}
}

func TestCrossfadeAttachmentNoStaleFrameLeak(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
slots:
  - {name: s0, bone: root}
  - {name: s1, bone: root}
skins:
  default:
    s0: {frame: base0}
    s1: {frame: base1}
animations:
  swap0:
    duration: 1
    slots:
      s0: {attachment: [{time: 0, frame: alt0}]}
  swap1:
    duration: 1
    slots:
      s1: {attachment: [{time: 0, frame: alt1}]}
  empty_anim:
    duration: 1
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"base0": {Name: "base0", X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		"base1": {Name: "base1", X: 8, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		"alt0":  {Name: "alt0", X: 16, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		"alt1":  {Name: "alt1", X: 24, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
	}, color.RGBA{255, 255, 255, 255})
	sk := skeletal.NewSkeleton(data, atlas)

	drawSrcX := func() []float32 {
		d := core.NewDrawing(nil)
		sk.Draw(d)
		imgs := gametest.ImageDraws(d)
		out := make([]float32, len(imgs))
		for i, im := range imgs {
			out[i] = im.SX
		}
		return out
	}

	// First crossfade Track 0 swap0 -> swap1 to dirty s.fromHasFrame/s.toHasFrame.
	if err := sk.Play("swap0", true); err != nil {
		t.Fatal(err)
	}
	if err := sk.Crossfade("swap1", 200*ms, true); err != nil {
		t.Fatal(err)
	}
	// At t=150ms (cf=0.75): swap0 does not key s1, swap1 does not key s0.
	// s0 must revert to base0 (0), s1 must show alt1 (24).
	sk.Update(150 * ms)
	if got := drawSrcX(); !reflect.DeepEqual(got, []float32{0, 24}) {
		t.Fatalf("swap0->swap1 at cf=0.75 srcX = %v, want [0 24]", got)
	}

	// Now start Track 1 fading in empty_anim from inactive state (outgoing.anim == nil):
	// stale s.fromHasFrame from Track 0 MUST NOT leak alt0 onto s0!
	sk.ClearTrack(0)
	if err := sk.CrossfadeTrack(1, "empty_anim", 200*ms, skeletal.TrackConfig{Loop: true}); err != nil {
		t.Fatal(err)
	}
	sk.Update(50 * ms) // cf=0.25 (< 0.5)
	if got := drawSrcX(); !reflect.DeepEqual(got, []float32{0, 8}) {
		t.Fatalf("empty_anim fade-in srcX = %v, want [0 8] (no stale frame leak)", got)
	}

	// Crossfade swap0 -> empty_anim and interrupt at cf=0.75 (where chosen half has no frame):
	// snapshot must NOT retain alt0!
	if err := sk.Play("swap0", true); err != nil {
		t.Fatal(err)
	}
	if err := sk.Crossfade("empty_anim", 200*ms, true); err != nil {
		t.Fatal(err)
	}
	sk.Update(150 * ms) // cf=0.75 -> s0 is back to base0
	if err := sk.Crossfade("empty_anim", 200*ms, true); err != nil {
		t.Fatal(err)
	}
	if got := drawSrcX(); !reflect.DeepEqual(got, []float32{0, 8}) {
		t.Fatalf("interrupted swap0->empty_anim srcX = %v, want [0 8]", got)
	}
}

func TestCrossfadeTrack0WithActiveHigherTrackNoDoubleApply(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
  - {name: arm, parent: root}
animations:
  walk:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 0.4}]}
  flinch:
    duration: 1
    loop: true
    bones:
      arm: {rotate: [{time: 0, angle: 0.5}]}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	sk := skeletal.NewSkeleton(data, nil)

	// Track 0 is INACTIVE while Track 1 plays additive flinch (+0.5).
	if err := sk.SetTrack(1, "flinch", skeletal.TrackConfig{Loop: true, BlendMode: skeletal.BlendAdditive}); err != nil {
		t.Fatal(err)
	}
	armBefore, _ := sk.LocalBone("arm")
	if !near(armBefore.Rotation, 0.5, 1e-4) {
		t.Fatalf("before Crossfade(0) arm rot = %v, want 0.5", armBefore.Rotation)
	}

	// Crossfade Track 0 into walk over 200ms: MUST NOT snapshot Track 1 (+0.5) into Track 0 (which would give 1.0!).
	if err := sk.Crossfade("walk", 200*ms, true); err != nil {
		t.Fatal(err)
	}
	armAt0, _ := sk.LocalBone("arm")
	if !near(armAt0.Rotation, 0.5, 1e-4) {
		t.Fatalf("Crossfade(0) t=0 arm rot = %v, want 0.5 (not double-applied 1.0)", armAt0.Rotation)
	}
	sk.Update(100 * ms) // 50%: Track 0 contributes 0.2, Track 1 adds 0.5 -> 0.7.
	armAt50, _ := sk.LocalBone("arm")
	if !near(armAt50.Rotation, 0.7, 1e-4) {
		t.Fatalf("Crossfade(0) t=50%% arm rot = %v, want 0.7", armAt50.Rotation)
	}
	sk.Update(100 * ms) // 100%: Track 0 = 0.4, Track 1 += 0.5 -> 0.9.
	armAt100, _ := sk.LocalBone("arm")
	if !near(armAt100.Rotation, 0.9, 1e-4) {
		t.Fatalf("Crossfade(0) t=100%% arm rot = %v, want 0.9", armAt100.Rotation)
	}
}

func TestOnEventClearedToNilMidStepAndLoopWrapSafety(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
animations:
  multi:
    duration: 0.4
    loop: true
    events:
      - {time: 0, name: e0}
      - {time: 0.1, name: e1}
      - {time: 0.2, name: e2}
      - {time: 0.3, name: e3}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Clearing sk.OnEvent = nil mid-step must not panic across all 4 playback modes.
	modes := []struct {
		name      string
		loop      bool
		timeScale float32
	}{
		{"forward_oneshot", false, 1},
		{"forward_loop", true, 1},
		{"reverse_oneshot", false, -1},
		{"reverse_loop", true, -1},
	}
	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			sk := skeletal.NewSkeleton(data, nil)
			count := 0
			sk.OnEvent = func(_, _ string) {
				count++
				sk.OnEvent = nil
			}
			if err := sk.SetTrack(0, "multi", skeletal.TrackConfig{Loop: m.loop, TimeScale: m.timeScale}); err != nil {
				t.Fatal(err)
			}
			sk.Update(500 * ms)
			if count != 1 {
				t.Fatalf("%s fired %d events after clearing OnEvent=nil, want 1", m.name, count)
			}
		})
	}

	// 2. Reverse looping playback fires events in reverse order across wrap boundaries.
	skRev := skeletal.NewSkeleton(data, nil)
	var revGot []string
	skRev.OnEvent = func(_, name string) { revGot = append(revGot, name) }
	if err := skRev.SetTrack(0, "multi", skeletal.TrackConfig{Loop: true, TimeScale: -1}); err != nil {
		t.Fatal(err)
	}
	// Eight 100ms steps = two full reverse passes of 400ms loop.
	for range 8 {
		skRev.Update(100 * ms)
	}
	wantRev := []string{"e0", "e3", "e2", "e1", "e0", "e3", "e2", "e1"}
	if !reflect.DeepEqual(revGot, wantRev) {
		t.Fatalf("reverse looping events = %v, want %v", revGot, wantRev)
	}
	// Single multi-pass reverse wrapping step (550ms from 0 -> -550ms).
	revGot = nil
	skRev.Update(550 * ms)
	wantWrap := []string{"e0", "e3", "e2", "e1", "e0", "e3"}
	if !reflect.DeepEqual(revGot, wantWrap) {
		t.Fatalf("reverse multi-wrap events = %v, want %v", revGot, wantWrap)
	}

	// 3. Huge finite TimeScale (1e15) on looping clip with events completes instantaneously (capped wraps).
	for _, scale := range []float32{1e15, -1e15} {
		skHuge := skeletal.NewSkeleton(data, nil)
		fired := 0
		skHuge.OnEvent = func(_, _ string) { fired++ }
		if err := skHuge.SetTrack(0, "multi", skeletal.TrackConfig{Loop: true, TimeScale: scale}); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		skHuge.Update(16 * ms)
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("TimeScale=%v took %v (hung)", scale, elapsed)
		}
		if fired == 0 || fired > 64*4 {
			t.Fatalf("TimeScale=%v fired %d events, want in (0, %d]", scale, fired, 64*4)
		}
	}
}

func TestSlotMaskOverridesBoneMaskAndCombinedTintVisibility(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
  - {name: upper, parent: root}
  - {name: lower, parent: root}
slots:
  - {name: s_upper, bone: upper, color: "#ff804080", alpha: 0.8}
  - {name: s_lower, bone: lower}
  - {name: s_mesh, bone: upper, color: "#4080ff80", alpha: 0.8}
skins:
  default:
    s_upper: {frame: f}
    s_lower: {frame: f}
    s_mesh:
      mesh:
        frame: f
        uvs: [0, 0, 1, 0, 0, 1]
        vertices: [0, 0, 16, 0, 0, 16]
        triangles: [0, 1, 2]
        weights:
          - [{bone: upper, w: 1}]
          - [{bone: upper, w: 1}]
          - [{bone: upper, w: 1}]
animations:
  base:
    duration: 1
    slots:
      s_upper: {alpha: [{time: 0, value: 0.5}]}
      s_lower: {alpha: [{time: 0, value: 0.5}]}
      s_mesh: {alpha: [{time: 0, value: 0.5}]}
  override_slot:
    duration: 1
    slots:
      s_upper: {alpha: [{time: 0, value: 1.0}]}
      s_lower: {alpha: [{time: 0, value: 1.0}]}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"f": {Name: "f", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
	}, color.RGBA{255, 255, 255, 255})
	sk := skeletal.NewSkeleton(data, atlas)

	// Track 0 sets alpha=0.5 on all slots; Track 1 has BoneMask: ["upper"] BUT explicit SlotMask: ["s_lower"].
	// Explicit SlotMask MUST override BoneMask: s_lower gets 1.0 while s_upper stays at Track 0's 0.5!
	if err := sk.Play("base", true); err != nil {
		t.Fatal(err)
	}
	if err := sk.SetTrack(1, "override_slot", skeletal.TrackConfig{
		Loop:     true,
		BoneMask: []string{"upper"},
		SlotMask: []string{"s_lower"},
	}); err != nil {
		t.Fatal(err)
	}

	// Combine Skeleton.Alpha (0.8), Skeleton.Tint (#80ff8080 -> a=128/255), SlotData.Color (#ff804080 -> a=128/255),
	// and SlotTimeline.Alpha (0.5 on s_upper and s_mesh, 1.0 on s_lower).
	sk.Alpha = 0.8
	sk.Tint = core.Color(0x80ff8080)
	d := core.NewDrawing(nil)
	sk.Draw(d)
	imgs := gametest.ImageDraws(d)
	if len(imgs) != 2 {
		t.Fatalf("got %d rigid draws, want 2", len(imgs))
	}
	// s_upper: alpha = 0.8 * (128/255) * 0.5 * (128/255) ≈ 0.1008; RGB = (0.5*1, 1*0.502, 0.5*0.251) -> #808020
	wantUpperAlpha := float32(0.8) * (128.0 / 255.0) * 0.5 * (128.0 / 255.0)
	if !near(imgs[0].Alpha, wantUpperAlpha, 1e-2) {
		t.Fatalf("s_upper alpha = %v, want %v", imgs[0].Alpha, wantUpperAlpha)
	}
	if imgs[0].Tint != core.RGB(0x808020) {
		t.Fatalf("s_upper tint = %#08x, want %#08x", uint32(imgs[0].Tint), uint32(core.RGB(0x808020)))
	}
	// s_lower: SlotMask overrode alpha to 1.0; white slot color -> alpha = 0.8 * (128/255) * 1.0 * 1.0 ≈ 0.4016
	wantLowerAlpha := float32(0.8) * (128.0 / 255.0)
	if !near(imgs[1].Alpha, wantLowerAlpha, 1e-2) {
		t.Fatalf("s_lower alpha = %v, want %v (SlotMask override)", imgs[1].Alpha, wantLowerAlpha)
	}
	// s_mesh: RGB = (0.5*0.251, 1*0.502, 0.5*1) -> #208080, alpha ≈ 0.1008 (~26/255)
	foundMesh := false
	for i := range d.Ops {
		if d.Ops[i].Kind == core.DrawVertices {
			foundMesh = true
			c := d.MeshVertices(&d.Ops[i])[0].Color
			r, g, b, a := uint8(c>>24), uint8(c>>16), uint8(c>>8), uint8(c)
			if r < 30 || r > 34 || g < 126 || g > 130 || b < 126 || b > 130 || a < 24 || a > 28 {
				t.Fatalf("s_mesh vertex color = %#08x (r=%d,g=%d,b=%d,a=%d), want ~(32,128,128,26)", uint32(c), r, g, b, a)
			}
		}
	}
	if !foundMesh {
		t.Fatal("expected s_mesh DrawVertices op")
	}

	// Non-zero transparent Skeleton.Tint must hide Draw, Bounds, HitTest, and DeformedMesh consistently!
	sk.Tint = core.Color(0xff000000)
	dHidden := core.NewDrawing(nil)
	sk.Draw(dHidden)
	if len(dHidden.Ops) != 0 {
		t.Fatalf("transparent Tint Draw emitted %d ops, want 0", len(dHidden.Ops))
	}
	if bd := sk.Bounds(); bd.W != 0 || bd.H != 0 {
		t.Fatalf("transparent Tint Bounds = %+v, want zero", bd)
	}
	if hit, ok := sk.HitTest(4, 4); ok {
		t.Fatalf("transparent Tint HitTest = (%q, true), want false", hit)
	}
	if _, _, ok := sk.DeformedMesh("s_mesh", nil); ok {
		t.Fatal("transparent Tint DeformedMesh = true, want false")
	}
}

func TestMultiOffsetDrawOrderAndClippingMeshFlipXHitTest(t *testing.T) {
	raw := []byte(`version: 1
bones:
  - {name: root}
slots:
  - {name: back, bone: root}
  - {name: mask, bone: root}
  - {name: mesh_slot, bone: root}
  - {name: front, bone: root}
skins:
  default:
    back: {frame: f0}
    mask:
      clipping:
        endSlot: mesh_slot
        vertices: [10, 10, 30, 10, 30, 30, 10, 30]
    mesh_slot:
      mesh:
        frame: f1
        uvs: [0, 0, 1, 0, 1, 1, 0, 1]
        vertices: [0, 0, 40, 0, 40, 40, 0, 40]
        triangles: [0, 1, 2, 0, 2, 3]
        weights:
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
    front: {frame: f2}
animations:
  multi_swap:
    duration: 1
    drawOrder:
      # Simultaneously move back (+3 -> 3) and front (-3 -> 0): [front, mask, mesh_slot, back]
      - {time: 0, offsets: [{slot: back, offset: 3}, {slot: front, offset: -3}]}
  reorder_end_before_clip:
    duration: 1
    drawOrder:
      # Move mesh_slot (-2 -> 0) before mask: [mesh_slot, back, mask, front]
      - {time: 0, offsets: [{slot: mesh_slot, offset: -2}]}
`)
	data, err := skeletal.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	atlas := makeSolidAtlas(map[string]sprite.Frame{
		"f0": {Name: "f0", X: 0, Y: 0, W: 40, H: 40, Width: 40, Height: 40},
		"f1": {Name: "f1", X: 0, Y: 0, W: 40, H: 40, Width: 40, Height: 40},
		"f2": {Name: "f2", X: 16, Y: 0, W: 40, H: 40, Width: 40, Height: 40},
	}, color.RGBA{255, 255, 255, 255})
	sk := skeletal.NewSkeleton(data, atlas)

	// 1. ClippingAttachment masking a weighted MeshAttachment (hide back & front).
	sk.SetAttachment("back", "")
	sk.SetAttachment("front", "")
	dMesh := core.NewDrawing(nil)
	sk.Draw(dMesh)
	_, clips := assertSaveRestoreBalanced(t, dMesh.Ops)
	if clips != 1 {
		t.Fatalf("mesh clip count = %d, want 1", clips)
	}
	img, _ := softraster.Rasterize(dMesh, 40, 40, 0)
	if px := img.RGBAAt(20, 20); px.A == 0 {
		t.Fatal("clipped mesh inside (20,20) alpha = 0, want opaque")
	}
	if px := img.RGBAAt(2, 2); px.A != 0 {
		t.Fatalf("clipped mesh outside (2,2) alpha = %d, want 0", px.A)
	}
	if hit, ok := sk.HitTest(20, 20); !ok || hit != "mesh_slot" {
		t.Fatalf("clipped mesh HitTest(20,20) = (%q, %v), want (mesh_slot, true)", hit, ok)
	}
	if hit, ok := sk.HitTest(2, 2); ok {
		t.Fatalf("clipped mesh HitTest(2,2) = (%q, true), want miss", hit)
	}

	// 2. Clipping under FlipX + FlipY (mask [10,30]x[10,30] mirrors to [-30,-10]x[-30,-10]).
	sk.FlipX = true
	sk.FlipY = true
	if hit, ok := sk.HitTest(-20, -20); !ok || hit != "mesh_slot" {
		t.Fatalf("FlipXY clipped mesh HitTest(-20,-20) = (%q, %v), want (mesh_slot, true)", hit, ok)
	}
	if hit, ok := sk.HitTest(-2, -2); ok {
		t.Fatalf("FlipXY clipped mesh HitTest(-2,-2) = (%q, true), want miss", hit)
	}
	sk.FlipX = false
	sk.FlipY = false
	sk.ClearAttachment("back")
	sk.ClearAttachment("front")

	// 3. Simultaneous positive + negative DrawOrder offsets: [front, mask, mesh_slot, back].
	if err := sk.Play("multi_swap", false); err != nil {
		t.Fatal(err)
	}
	dSwap := core.NewDrawing(nil)
	sk.Draw(dSwap)
	assertSaveRestoreBalanced(t, dSwap.Ops)
	imgsSwap := gametest.ImageDraws(dSwap)
	if len(imgsSwap) != 2 || imgsSwap[0].SX != 16 || imgsSwap[1].SX != 0 {
		t.Fatalf("multi_swap rigid draws = %+v, want front(16) then back(0)", imgsSwap)
	}
	if hit, ok := sk.HitTest(2, 2); !ok || hit != "back" {
		t.Fatalf("multi_swap top HitTest(2,2) = (%q, %v), want (back, true)", hit, ok)
	}

	// 4. HitTest when EndSlot (`mesh_slot`) is reordered BEFORE `mask`:
	// Order is [mesh_slot(unclipped), back(unclipped), mask, front(clipped)].
	// At (2,2) outside mask: front is clipped away, so HitTest falls through to back!
	// At (20,20) inside mask: front hits!
	if err := sk.Play("reorder_end_before_clip", false); err != nil {
		t.Fatal(err)
	}
	if hit, ok := sk.HitTest(20, 20); !ok || hit != "front" {
		t.Fatalf("reordered clip HitTest(20,20) = (%q, %v), want (front, true)", hit, ok)
	}
	if hit, ok := sk.HitTest(2, 2); !ok || hit != "back" {
		t.Fatalf("reordered clip HitTest(2,2) = (%q, %v), want (back, true) because front is clipped", hit, ok)
	}
}
