package anim3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Compile-time checks that all new nodes satisfy anim3d.PoseSampler.
var (
	_ anim3d.PoseSampler = (*anim3d.OneShot)(nil)
	_ anim3d.PoseSampler = (*anim3d.TimeScale)(nil)
	_ anim3d.PoseSampler = (*anim3d.TimeSeek)(nil)
	_ anim3d.PoseSampler = (*anim3d.AddNode)(nil)
	_ anim3d.PoseSampler = (*anim3d.BlendNode)(nil)
)

func makeConstClip(name string, dur time.Duration, jointCount int, jointIdx int, x float32, loop bool) *anim3d.Clip {
	return &anim3d.Clip{
		Name:       name,
		Duration:   dur,
		Loop:       loop,
		JointCount: jointCount,
		Tracks: []anim3d.JointTrack{
			{
				JointIndex: jointIdx,
				Translations: []anim3d.Vec3Keyframe{
					{Time: 0, Value: math3d.Vec3{X: x}},
					{Time: dur, Value: math3d.Vec3{X: x}},
				},
			},
		},
	}
}

func makeRampClip(name string, dur time.Duration, jointCount int, jointIdx int, fromX, toX float32, loop bool) *anim3d.Clip {
	return &anim3d.Clip{
		Name:       name,
		Duration:   dur,
		Loop:       loop,
		JointCount: jointCount,
		Tracks: []anim3d.JointTrack{
			{
				JointIndex: jointIdx,
				Translations: []anim3d.Vec3Keyframe{
					{Time: 0, Value: math3d.Vec3{X: fromX}},
					{Time: dur, Value: math3d.Vec3{X: toX}},
				},
			},
		},
	}
}

func approxEqual(a, b, tol float32) bool {
	return float32(math.Abs(float64(a-b))) <= tol
}

func TestOneShotFadeAndAutoReturn(t *testing.T) {
	baseClip := makeConstClip("Idle", time.Second, 2, 0, 1, true)
	baseClip.Tracks = append(baseClip.Tracks, anim3d.JointTrack{
		JointIndex: 1,
		Translations: []anim3d.Vec3Keyframe{
			{Time: 0, Value: math3d.Vec3{X: 2}},
			{Time: time.Second, Value: math3d.Vec3{X: 2}},
		},
	})
	slashClip := makeConstClip("Slash", 500*time.Millisecond, 2, 1, 12, false)

	base := anim3d.NewTimeSeek(baseClip)
	mask := anim3d.NewBoneMask(2, 0)
	mask.SetJoint(1, 1)

	os := anim3d.NewOneShot(slashClip, 100*time.Millisecond, 200*time.Millisecond)
	os.Base = base
	os.Mask = mask

	// Before Fire, base pose passes through untouched.
	if os.Active() || os.Weight() != 0 {
		t.Fatalf("before Fire: active=%v weight=%v, want false/0", os.Active(), os.Weight())
	}
	p := os.Update(50 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 1, 1e-4) || !approxEqual(p.Joints[1].Pos.X, 2, 1e-4) {
		t.Fatalf("inactive pose = (%v, %v), want (1, 2)", p.Joints[0].Pos.X, p.Joints[1].Pos.X)
	}

	// Fire: fade-in halfway at 50ms -> weight 0.5 -> joint 1 = lerp(2, 12, 0.5) = 7, joint 0 stays 1.
	os.Fire()
	if !os.Active() {
		t.Fatal("expected Active after Fire")
	}
	p = os.Update(50 * time.Millisecond)
	if !approxEqual(os.Weight(), 0.5, 1e-4) {
		t.Fatalf("fadeIn weight = %v, want 0.5", os.Weight())
	}
	if !approxEqual(p.Joints[0].Pos.X, 1, 1e-4) || !approxEqual(p.Joints[1].Pos.X, 7, 1e-4) {
		t.Fatalf("fadeIn pose = (%v, %v), want (1, 7)", p.Joints[0].Pos.X, p.Joints[1].Pos.X)
	}

	// Hold region at 200ms -> weight 1.0 -> joint 1 = 12, joint 0 stays 1.
	p = os.Update(150 * time.Millisecond)
	if !approxEqual(os.Weight(), 1.0, 1e-4) {
		t.Fatalf("hold weight = %v, want 1.0", os.Weight())
	}
	if !approxEqual(p.Joints[0].Pos.X, 1, 1e-4) || !approxEqual(p.Joints[1].Pos.X, 12, 1e-4) {
		t.Fatalf("hold pose = (%v, %v), want (1, 12)", p.Joints[0].Pos.X, p.Joints[1].Pos.X)
	}

	// Fade-out halfway at 400ms (100ms remaining of 200ms fadeOut) -> weight 0.5 -> joint 1 = 7.
	p = os.Update(200 * time.Millisecond)
	if !approxEqual(os.Weight(), 0.5, 1e-4) {
		t.Fatalf("fadeOut weight = %v, want 0.5", os.Weight())
	}
	if !approxEqual(p.Joints[1].Pos.X, 7, 1e-4) {
		t.Fatalf("fadeOut joint1 = %v, want 7", p.Joints[1].Pos.X)
	}

	// Finish at 500ms -> auto-return to inactive and base pose.
	p = os.Update(100 * time.Millisecond)
	if os.Active() || os.Weight() != 0 {
		t.Fatalf("after completion: active=%v weight=%v, want false/0", os.Active(), os.Weight())
	}
	if !approxEqual(p.Joints[0].Pos.X, 1, 1e-4) || !approxEqual(p.Joints[1].Pos.X, 2, 1e-4) {
		t.Fatalf("post-return pose = (%v, %v), want (1, 2)", p.Joints[0].Pos.X, p.Joints[1].Pos.X)
	}

	// Short clip where FadeIn + FadeOut > Duration still ramps smoothly and auto-returns.
	shortClip := makeConstClip("Quick", 100*time.Millisecond, 2, 1, 12, false)
	shortOS := anim3d.NewOneShot(shortClip, 80*time.Millisecond, 80*time.Millisecond)
	shortOS.Fire()
	shortOS.Update(50 * time.Millisecond)
	if w := shortOS.Weight(); !approxEqual(w, 50.0/80.0, 1e-4) {
		t.Fatalf("short clip mid weight = %v, want %v", w, float32(50.0/80.0))
	}
	shortOS.Update(50 * time.Millisecond)
	if shortOS.Active() || shortOS.Weight() != 0 {
		t.Fatalf("short clip did not auto-return: active=%v weight=%v", shortOS.Active(), shortOS.Weight())
	}

	// Abort stops immediately.
	os.Fire()
	os.Update(50 * time.Millisecond)
	os.Abort()
	if os.Active() || os.Weight() != 0 {
		t.Fatalf("after Abort: active=%v weight=%v, want false/0", os.Active(), os.Weight())
	}
}

func TestTimeScaleNode(t *testing.T) {
	ramp := makeRampClip("Ramp", time.Second, 1, 0, 0, 10, true)

	// Half speed: 400ms wall time advances clip by 200ms -> X = 2.
	half := anim3d.NewTimeScale(anim3d.NewTimeSeek(ramp), 0.5)
	p := half.Update(400 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 2, 1e-4) {
		t.Fatalf("half speed X = %v, want 2", p.Joints[0].Pos.X)
	}

	// Scale 0 pauses playback completely.
	half.SetScale(0)
	p = half.Update(500 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 2, 1e-4) {
		t.Fatalf("paused X = %v, want 2", p.Joints[0].Pos.X)
	}

	// Double speed: 150ms wall time advances clip by 300ms (total 500ms) -> X = 5.
	half.SetScale(2.0)
	p = half.Update(150 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 5, 1e-4) {
		t.Fatalf("double speed X = %v, want 5", p.Joints[0].Pos.X)
	}
}

func TestTimeSeekNode(t *testing.T) {
	ramp := makeRampClip("Ramp", time.Second, 1, 0, 0, 10, false)
	tk := anim3d.NewTimeSeek(ramp)
	tk.Seek(300 * time.Millisecond)
	if p := tk.Pose(); !approxEqual(p.Joints[0].Pos.X, 3, 1e-4) {
		t.Fatalf("seek 300ms X = %v, want 3", p.Joints[0].Pos.X)
	}
	p := tk.Update(200 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 5, 1e-4) {
		t.Fatalf("after +200ms X = %v, want 5", p.Joints[0].Pos.X)
	}
}

func TestAddNodeAndBlendNode(t *testing.T) {
	baseClip := makeConstClip("Idle", time.Second, 2, 0, 3, true)
	recoilClip := makeConstClip("Recoil", time.Second, 2, 0, 7, true)
	refPose := baseClip.Sample(0)

	add := anim3d.NewAddNode(anim3d.NewTimeSeek(baseClip), anim3d.NewTimeSeek(recoilClip), &refPose, 0.5)
	p := add.Update(100 * time.Millisecond)
	// Delta is 7 - 3 = 4; at amount 0.5, result is 3 + 4*0.5 = 5.
	if !approxEqual(p.Joints[0].Pos.X, 5, 1e-4) {
		t.Fatalf("AddNode X = %v, want 5", p.Joints[0].Pos.X)
	}

	bn := anim3d.NewBlendNode(anim3d.NewTimeSeek(baseClip), anim3d.NewTimeSeek(recoilClip), 0.25)
	bp := bn.Update(100 * time.Millisecond)
	// Lerp(3, 7, 0.25) = 4.
	if !approxEqual(bp.Joints[0].Pos.X, 4, 1e-4) {
		t.Fatalf("BlendNode X = %v, want 4", bp.Joints[0].Pos.X)
	}
}

func TestStateMachineTravel(t *testing.T) {
	idle := makeConstClip("Idle", time.Second, 1, 0, 0, true)
	walk := makeConstClip("Walk", time.Second, 1, 0, 5, true)
	run := makeConstClip("Run", time.Second, 1, 0, 10, true)
	crouch := makeConstClip("Crouch", time.Second, 1, 0, -2, true)
	isolated := makeConstClip("Isolated", time.Second, 1, 0, 99, true)

	sm := anim3d.NewStateMachine("idle")
	sm.AddState(anim3d.State{Name: "idle", Clip: idle})
	sm.AddState(anim3d.State{Name: "walk", Clip: walk})
	sm.AddState(anim3d.State{Name: "run", Clip: run})
	sm.AddState(anim3d.State{Name: "crouch", Clip: crouch})
	sm.AddState(anim3d.State{Name: "isolated", Clip: isolated})

	// idle -> walk (100ms) -> run (100ms), plus conflicting walk -> idle condition always true when speed == 0.
	sm.AddTransition(anim3d.Transition{From: "idle", To: "walk", BlendDuration: 100 * time.Millisecond, When: func() bool { return sm.Param("speed") > 1 }})
	sm.AddTransition(anim3d.Transition{From: "walk", To: "idle", BlendDuration: 100 * time.Millisecond, When: func() bool { return sm.Param("speed") <= 1 }})
	sm.AddTransition(anim3d.Transition{From: "walk", To: "run", BlendDuration: 100 * time.Millisecond, When: func() bool { return sm.Param("speed") > 5 }})
	sm.AddTransition(anim3d.Transition{From: "idle", To: "crouch", BlendDuration: 50 * time.Millisecond})

	// Unknown and unreachable states return false without mutating state.
	if sm.Travel("missing") {
		t.Fatal("Travel(missing) = true, want false")
	}
	if sm.Travel("isolated") {
		t.Fatal("Travel(isolated) = true, want false")
	}
	if sm.CurrentState() != "idle" {
		t.Fatalf("CurrentState = %q, want idle", sm.CurrentState())
	}

	// Multi-hop travel: idle -> walk -> run even while speed == 0 (walk -> idle condition must not hijack travel).
	if !sm.Travel("run") {
		t.Fatal("Travel(run) = false, want true")
	}
	if sm.CurrentState() != "walk" || !sm.IsBlending() || sm.TravelTarget() != "run" {
		t.Fatalf("after Travel(run): state=%q blending=%v target=%q", sm.CurrentState(), sm.IsBlending(), sm.TravelTarget())
	}

	// Halfway through hop 1 (idle -> walk): X = 2.5.
	p := sm.Update(50 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 2.5, 1e-4) || sm.CurrentState() != "walk" {
		t.Fatalf("hop 1 mid: X=%v state=%q, want 2.5/walk", p.Joints[0].Pos.X, sm.CurrentState())
	}

	// Complete hop 1 -> immediately starts hop 2 (walk -> run).
	sm.Update(50 * time.Millisecond)
	if sm.CurrentState() != "run" || !sm.IsBlending() || sm.TravelTarget() != "run" {
		t.Fatalf("hop 2 start: state=%q blending=%v target=%q", sm.CurrentState(), sm.IsBlending(), sm.TravelTarget())
	}

	// Halfway through hop 2 (walk -> run): X = 7.5.
	p = sm.Update(50 * time.Millisecond)
	if !approxEqual(p.Joints[0].Pos.X, 7.5, 1e-4) {
		t.Fatalf("hop 2 mid: X=%v, want 7.5", p.Joints[0].Pos.X)
	}

	// Complete hop 2 -> arrived at run, travel complete.
	p = sm.Update(50 * time.Millisecond)
	if sm.CurrentState() != "run" || sm.IsBlending() || sm.TravelTarget() != "" {
		t.Fatalf("after arrival: state=%q blending=%v target=%q", sm.CurrentState(), sm.IsBlending(), sm.TravelTarget())
	}
	if !approxEqual(p.Joints[0].Pos.X, 10, 1e-4) {
		t.Fatalf("arrived X = %v, want 10", p.Joints[0].Pos.X)
	}

	// SetState cancels any in-progress travel.
	sm.SetState("idle", 0)
	if !sm.Travel("run") {
		t.Fatal("second Travel(run) failed")
	}
	sm.SetState("crouch", 0)
	if sm.TravelTarget() != "" || sm.CurrentState() != "crouch" {
		t.Fatalf("after SetState: target=%q state=%q", sm.TravelTarget(), sm.CurrentState())
	}
}

func TestOneShotEdgeCases(t *testing.T) {
	baseClip := makeConstClip("Idle", time.Second, 2, 1, 2, true)
	slashClip := makeConstClip("Slash", 400*time.Millisecond, 2, 1, 12, false)

	// Zero FadeIn and FadeOut: immediate full weight until completion.
	instant := anim3d.NewOneShot(slashClip, 0, 0)
	instant.Base = anim3d.NewTimeSeek(baseClip)
	instant.Fire()
	if w := instant.Weight(); w != 1 {
		t.Fatalf("zero-fade weight at t=0 = %v, want 1", w)
	}
	p := instant.Update(-50 * time.Millisecond) // negative dt clamped to 0
	if !instant.Active() || !approxEqual(p.Joints[1].Pos.X, 12, 1e-4) {
		t.Fatalf("negative dt pose = %v active=%v, want 12/true", p.Joints[1].Pos.X, instant.Active())
	}
	p = instant.Update(400 * time.Millisecond)
	if instant.Active() || instant.Weight() != 0 || !approxEqual(p.Joints[1].Pos.X, 2, 1e-4) {
		t.Fatalf("zero-fade completion: active=%v weight=%v X=%v", instant.Active(), instant.Weight(), p.Joints[1].Pos.X)
	}

	// Re-fire during fade-out restarts cleanly from t=0.
	refire := anim3d.NewOneShot(slashClip, 100*time.Millisecond, 200*time.Millisecond)
	refire.Fire()
	refire.Update(300 * time.Millisecond) // halfway through fade-out: weight 0.5
	if !approxEqual(refire.Weight(), 0.5, 1e-4) {
		t.Fatalf("pre-refire weight = %v, want 0.5", refire.Weight())
	}
	refire.Fire()
	if refire.Time() != 0 || refire.Weight() != 0 {
		t.Fatalf("after re-fire: time=%v weight=%v, want 0/0", refire.Time(), refire.Weight())
	}
	refire.Update(50 * time.Millisecond)
	if !approxEqual(refire.Weight(), 0.5, 1e-4) {
		t.Fatalf("post-refire fadeIn weight = %v, want 0.5", refire.Weight())
	}

	// Non-finite Speed does not corrupt elapsed time or panic.
	refire.Speed = float32(math.NaN())
	refire.Update(50 * time.Millisecond)
	if refire.Time() != 50*time.Millisecond || !refire.Active() {
		t.Fatalf("NaN speed corrupted time=%v active=%v", refire.Time(), refire.Active())
	}

	// Zero-duration clip stays inactive.
	zeroClip := makeConstClip("Empty", 0, 1, 0, 1, false)
	emptyOS := anim3d.NewOneShot(zeroClip, 0, 0)
	emptyOS.Fire()
	if emptyOS.Active() || emptyOS.Weight() != 0 {
		t.Fatalf("zero-duration clip should remain inactive: active=%v weight=%v", emptyOS.Active(), emptyOS.Weight())
	}
}

func TestNodesNaNAndAddNodeStandaloneInLayerStack(t *testing.T) {
	ramp := makeRampClip("Ramp", time.Second, 2, 0, 0, 10, true)

	// TimeScale handles direct NaN / +Inf / negative Scale mutations safely.
	ts := anim3d.NewTimeScale(anim3d.NewTimeSeek(ramp), 1)
	ts.Update(200 * time.Millisecond) // X = 2
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -2} {
		ts.Scale = bad
		p := ts.Update(200 * time.Millisecond)
		if !approxEqual(p.Joints[0].Pos.X, 2, 1e-4) {
			t.Fatalf("TimeScale with Scale=%v moved X to %v, want 2", bad, p.Joints[0].Pos.X)
		}
	}

	// AddNode with Base == nil and ReferencePose != nil inside a LayerAdditive LayerStack
	// evaluates the additive delta pose (leaving untracked joints at identity).
	baseClip := makeConstClip("Idle", time.Second, 2, 0, 3, true)
	baseClip.Tracks = append(baseClip.Tracks, anim3d.JointTrack{
		JointIndex: 1,
		Translations: []anim3d.Vec3Keyframe{
			{Time: 0, Value: math3d.Vec3{X: 10}},
			{Time: time.Second, Value: math3d.Vec3{X: 10}},
		},
	})
	recoilClip := makeConstClip("Recoil", time.Second, 2, 0, 7, true) // only tracks joint 0
	refPose := baseClip.Sample(0)

	addStandalone := &anim3d.AddNode{
		Clip:          recoilClip,
		ReferencePose: &refPose,
		Amount:        0.5,
		Loop:          true,
	}
	stack := anim3d.NewLayerStack(2)
	stack.AddLayer(anim3d.AnimLayer{Name: "base", Mode: anim3d.LayerOverride, Weight: 1, Sampler: anim3d.NewTimeSeek(baseClip)})
	stack.AddLayer(anim3d.AnimLayer{Name: "recoil", Mode: anim3d.LayerAdditive, Weight: 1, Sampler: addStandalone})
	p := stack.Update(100 * time.Millisecond)
	// Joint 0: base 3 + (7 - 3) * 0.5 = 5; Joint 1 untracked by Recoil stays 10.
	if !approxEqual(p.Joints[0].Pos.X, 5, 1e-4) || !approxEqual(p.Joints[1].Pos.X, 10, 1e-4) {
		t.Fatalf("standalone AddNode in LayerStack = (%v, %v), want (5, 10)", p.Joints[0].Pos.X, p.Joints[1].Pos.X)
	}

	// NaN Amount / Weight do not produce NaN poses.
	addStandalone.Amount = float32(math.NaN())
	pNaN := stack.Evaluate()
	if math.IsNaN(float64(pNaN.Joints[0].Pos.X)) || !approxEqual(pNaN.Joints[0].Pos.X, 3, 1e-4) {
		t.Fatalf("NaN AddNode.Amount produced %v, want 3", pNaN.Joints[0].Pos.X)
	}
	bn := anim3d.NewBlendNode(anim3d.NewTimeSeek(baseClip), anim3d.NewTimeSeek(recoilClip), float32(math.NaN()))
	bn.Weight = float32(math.NaN())
	bp := bn.Pose()
	if math.IsNaN(float64(bp.Joints[0].Pos.X)) || !approxEqual(bp.Joints[0].Pos.X, 3, 1e-4) {
		t.Fatalf("NaN BlendNode.Weight produced %v, want 3", bp.Joints[0].Pos.X)
	}
}

func TestStateMachineTravelCyclesWildcardsAndZeroHops(t *testing.T) {
	a := makeConstClip("A", time.Second, 1, 0, 1, true)
	b := makeConstClip("B", time.Second, 1, 0, 2, true)
	c := makeConstClip("C", time.Second, 1, 0, 3, true)
	d := makeConstClip("D", time.Second, 1, 0, 4, true)
	dead := makeConstClip("Dead", time.Second, 1, 0, 9, true)

	sm := anim3d.NewStateMachine("a")
	sm.AddState(anim3d.State{Name: "a", Clip: a})
	sm.AddState(anim3d.State{Name: "b", Clip: b})
	sm.AddState(anim3d.State{Name: "c", Clip: c})
	sm.AddState(anim3d.State{Name: "d", Clip: d})
	sm.AddState(anim3d.State{Name: "dead", Clip: dead})

	// Cycle a <-> b, zero-duration hop b -> c, wildcard * -> d; dead is unreachable.
	sm.AddTransition(anim3d.Transition{From: "a", To: "b", BlendDuration: 100 * time.Millisecond})
	sm.AddTransition(anim3d.Transition{From: "b", To: "a", BlendDuration: 100 * time.Millisecond})
	sm.AddTransition(anim3d.Transition{From: "b", To: "c", BlendDuration: 0})
	sm.AddTransition(anim3d.Transition{From: "", To: "d", BlendDuration: 50 * time.Millisecond})

	// Unreachable target in a cyclic graph returns false cleanly without hanging.
	if sm.Travel("dead") {
		t.Fatal("Travel(dead) = true, want false")
	}

	// Wildcard transition gives a 1-hop path a -> d.
	if !sm.Travel("d") {
		t.Fatal("Travel(d) via wildcard = false, want true")
	}
	if sm.CurrentState() != "d" || !sm.IsBlending() {
		t.Fatalf("after wildcard Travel(d): state=%q blending=%v", sm.CurrentState(), sm.IsBlending())
	}
	sm.Update(50 * time.Millisecond)
	if sm.IsBlending() || sm.TravelTarget() != "" {
		t.Fatalf("after wildcard arrival: blending=%v target=%q", sm.IsBlending(), sm.TravelTarget())
	}

	// Multi-hop ending in a zero-duration hop: a -> b (100ms) -> c (0ms).
	sm.SetState("a", 0)
	if !sm.Travel("c") {
		t.Fatal("Travel(c) = false, want true")
	}
	// A failed travel while active must not cancel the active travel.
	if sm.Travel("dead") {
		t.Fatal("Travel(dead) while travelling = true, want false")
	}
	if sm.TravelTarget() != "c" {
		t.Fatalf("TravelTarget clobbered by failed Travel: got %q, want c", sm.TravelTarget())
	}
	sm.Update(100 * time.Millisecond)
	if sm.CurrentState() != "c" || sm.IsBlending() || sm.TravelTarget() != "" {
		t.Fatalf("after zero-duration final hop: state=%q blending=%v target=%q", sm.CurrentState(), sm.IsBlending(), sm.TravelTarget())
	}

	// Traveling to current state cancels active travel and returns true.
	sm.SetState("a", 0)
	sm.Travel("c")
	if !sm.Travel("b") {
		t.Fatal("Travel(current=b) = false, want true")
	}
	if sm.TravelTarget() != "" {
		t.Fatalf("Travel(current) did not cancel travel: target=%q", sm.TravelTarget())
	}
}
