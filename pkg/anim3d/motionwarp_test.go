package anim3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const ms = time.Millisecond

// vaultClip is a 1 s clip whose root moves 2 m forward (+Z), rises 1 m by 0.5 s and settles at 0.5 m, and turns 30 degrees left.
func vaultClip(loop bool) *anim3d.Clip {
	return &anim3d.Clip{
		Name: "vault", Duration: time.Second, Loop: loop, JointCount: 1,
		Tracks: []anim3d.JointTrack{{
			JointIndex: 0,
			Translations: []anim3d.Vec3Keyframe{
				{Time: 0, Value: math3d.Vec3{}},
				{Time: 500 * ms, Value: math3d.Vec3{Y: 1, Z: 1}},
				{Time: time.Second, Value: math3d.Vec3{Y: 0.5, Z: 2}},
			},
			Rotations: []anim3d.QuatKeyframe{
				{Time: 0, Value: math3d.QuatIdentity()},
				{Time: time.Second, Value: yawQuat(30)},
			},
		}},
	}
}

func yawQuat(deg float32) math3d.Quat {
	return math3d.QuatFromAxisAngle(math3d.Vec3Up(), deg*math.Pi/180)
}

func sameRot(a, b math3d.Quat, tol float32) bool {
	return a.ApproxEqual(b, tol) || a.ApproxEqual(math3d.Quat{X: -b.X, Y: -b.Y, Z: -b.Z, W: -b.W}, tol)
}

// runWarp plays clip over the tick boundaries in times from start, warping each tick, and returns the transform after each tick.
func runWarp(clip *anim3d.Clip, times []time.Duration, start math3d.Transform, warp anim3d.MotionWarp) []math3d.Transform {
	out := make([]math3d.Transform, len(times))
	out[0] = start
	for i := 1; i < len(times); i++ {
		out[i] = anim3d.WarpRootMotion(clip, times[i-1], times[i], out[i-1], warp, anim3d.RootMotionOptions{})
	}
	return out
}

func ticks(from, to, step time.Duration) []time.Duration {
	var ts []time.Duration
	for t := from; t < to; t += step {
		ts = append(ts, t)
	}
	return append(ts, to)
}

func indexOf(ts []time.Duration, t time.Duration) int {
	for i, v := range ts {
		if v == t {
			return i
		}
	}
	return -1
}

func TestWarpRootMotionLandsOnTarget(t *testing.T) {
	clip := vaultClip(false)
	start := math3d.Transform{Pos: math3d.Vec3{X: 3, Y: 0.2, Z: -1}, Rot: yawQuat(90), Scale: math3d.Vec3One()}
	window := anim3d.MotionWarp{Start: 200 * ms, End: 800 * ms, Components: anim3d.WarpAll}

	// Where the authored motion puts the character at the window's end.
	authored := runWarp(clip, ticks(0, 800*ms, 10*ms), start, anim3d.MotionWarp{})
	authoredEnd := authored[len(authored)-1]
	authoredYaw := authoredEnd.Rot

	targets := map[string]math3d.Transform{
		"closer":  {Pos: start.Pos.Lerp(authoredEnd.Pos, 0.5), Rot: authoredYaw},
		"farther": {Pos: start.Pos.Add(authoredEnd.Pos.Sub(start.Pos).Scale(1.6)).Add(math3d.Vec3{Y: 0.4}), Rot: authoredYaw},
		"rotated": {Pos: authoredEnd.Pos.Add(math3d.Vec3{X: -0.7, Z: 0.5}), Rot: authoredYaw.Mul(yawQuat(-40)).Norm()},
	}
	schedules := map[string][]time.Duration{
		"10ms":    ticks(0, time.Second, 10*ms),
		"uneven":  {0, 33 * ms, 66 * ms, 200 * ms, 251 * ms, 333 * ms, 401 * ms, 555 * ms, 612 * ms, 700 * ms, 799 * ms, 800 * ms, 850 * ms, time.Second},
		"skipped": {0, 100 * ms, 800 * ms, 900 * ms},
	}
	for tname, target := range targets {
		for sname, ts := range schedules {
			t.Run(tname+"/"+sname, func(t *testing.T) {
				w := window
				w.Target = target
				got := runWarp(clip, ts, start, w)
				atEnd := got[indexOf(ts, 800*ms)]
				if !near3(atEnd.Pos, target.Pos, 1e-4) {
					t.Fatalf("position at window end = %v, want %v", atEnd.Pos, target.Pos)
				}
				if !sameRot(atEnd.Rot, target.Rot, 1e-4) {
					t.Fatalf("rotation at window end = %v, want %v", atEnd.Rot, target.Rot)
				}
				// A step that crosses the window's end lands on the target at End and continues with the authored motion.
				if sname == "10ms" {
					crossed := anim3d.WarpRootMotion(clip, 790*ms, 830*ms, got[indexOf(ts, 790*ms)], w, anim3d.RootMotionOptions{})
					want := anim3d.ApplyRootMotion(atEnd, anim3d.ExtractRootMotion(clip, 800*ms, 830*ms, anim3d.RootMotionOptions{}))
					if !near3(crossed.Pos, want.Pos, 1e-4) || !sameRot(crossed.Rot, want.Rot, 1e-4) {
						t.Fatalf("step across End = %+v, want %+v", crossed, want)
					}
				}
			})
		}
	}
}

func near3(a, b math3d.Vec3, tol float32) bool {
	return math.Abs(float64(a.X-b.X)) <= float64(tol) && math.Abs(float64(a.Y-b.Y)) <= float64(tol) && math.Abs(float64(a.Z-b.Z)) <= float64(tol)
}

func TestWarpRootMotionOutsideWindowIsUnwarped(t *testing.T) {
	opts := anim3d.RootMotionOptions{}
	for _, loop := range []bool{false, true} {
		clip := vaultClip(loop)
		warp := anim3d.MotionWarp{Start: 300 * ms, End: 600 * ms, Components: anim3d.WarpAll, Target: math3d.Transform{Pos: math3d.Vec3{X: 5, Y: 2, Z: 9}, Rot: yawQuat(120)}}
		ts := ticks(0, 2*time.Second, 25*ms)
		w := math3d.TransformIdentity()
		for i := 1; i < len(ts); i++ {
			prev, curr := ts[i-1], ts[i]
			next := anim3d.WarpRootMotion(clip, prev, curr, w, warp, opts)
			pp, pc := prev%time.Second, (curr-1)%time.Second+1
			if !loop {
				pp, pc = min(prev, time.Second), min(curr, time.Second)
			}
			if pc <= warp.Start || pp >= warp.End {
				if want := anim3d.ApplyRootMotion(w, anim3d.ExtractRootMotion(clip, prev, curr, opts)); next != want {
					t.Fatalf("loop=%v tick %v-%v outside the window = %+v, want unwarped %+v", loop, prev, curr, next, want)
				}
			}
			w = next
		}
	}

	// Backward steps on a non-looping clip, an empty window and a warp without components are not warped.
	clip := vaultClip(false)
	w := math3d.Transform{Pos: math3d.Vec3{X: 1}, Rot: yawQuat(10), Scale: math3d.Vec3One()}
	target := math3d.Transform{Pos: math3d.Vec3{X: 9}, Rot: yawQuat(80)}
	for name, c := range map[string]struct {
		prev, curr time.Duration
		warp       anim3d.MotionWarp
	}{
		"backward":      {700 * ms, 400 * ms, anim3d.MotionWarp{Start: 200 * ms, End: 800 * ms, Components: anim3d.WarpAll, Target: target}},
		"empty window":  {300 * ms, 400 * ms, anim3d.MotionWarp{Start: 350 * ms, End: 350 * ms, Components: anim3d.WarpAll, Target: target}},
		"no components": {300 * ms, 400 * ms, anim3d.MotionWarp{Start: 200 * ms, End: 800 * ms, Target: target}},
	} {
		got := anim3d.WarpRootMotion(clip, c.prev, c.curr, w, c.warp, anim3d.RootMotionOptions{})
		if want := anim3d.ApplyRootMotion(w, anim3d.ExtractRootMotion(clip, c.prev, c.curr, anim3d.RootMotionOptions{})); got != want {
			t.Fatalf("%s = %+v, want unwarped %+v", name, got, want)
		}
	}
}

func TestWarpRootMotionSingleComponent(t *testing.T) {
	clip := vaultClip(false)
	ts := ticks(0, time.Second, 10*ms)
	start := math3d.Transform{Pos: math3d.Vec3{X: -2, Z: 4}, Rot: yawQuat(-45), Scale: math3d.Vec3One()}
	authored := runWarp(clip, ts, start, anim3d.MotionWarp{})
	end := indexOf(ts, 700*ms)
	target := math3d.Transform{Pos: authored[end].Pos.Add(math3d.Vec3{X: 0.8, Y: 0.6, Z: -0.3}), Rot: yawQuat(10)}

	t.Run("vertical", func(t *testing.T) {
		got := runWarp(clip, ts, start, anim3d.MotionWarp{Start: 100 * ms, End: 700 * ms, Components: anim3d.WarpVertical, Target: target})
		for i := range ts {
			if got[i].Pos.X != authored[i].Pos.X || got[i].Pos.Z != authored[i].Pos.Z || got[i].Rot != authored[i].Rot {
				t.Fatalf("tick %v: horizontal %v or rotation %v differ from authored %v, %v", ts[i], got[i].Pos, got[i].Rot, authored[i].Pos, authored[i].Rot)
			}
		}
		if d := got[end].Pos.Y - target.Pos.Y; !(math.Abs(float64(d)) <= 1e-4) {
			t.Fatalf("height at window end = %v, want %v", got[end].Pos.Y, target.Pos.Y)
		}
	})
	t.Run("horizontal", func(t *testing.T) {
		got := runWarp(clip, ts, start, anim3d.MotionWarp{Start: 100 * ms, End: 700 * ms, Components: anim3d.WarpHorizontal, Target: target})
		for i := range ts {
			if got[i].Pos.Y != authored[i].Pos.Y || got[i].Rot != authored[i].Rot {
				t.Fatalf("tick %v: height %v or rotation %v differ from authored %v, %v", ts[i], got[i].Pos.Y, got[i].Rot, authored[i].Pos.Y, authored[i].Rot)
			}
		}
		if p := got[end].Pos; !(math.Abs(float64(p.X-target.Pos.X)) <= 1e-4) || !(math.Abs(float64(p.Z-target.Pos.Z)) <= 1e-4) {
			t.Fatalf("horizontal position at window end = %v, want %v", p, target.Pos)
		}
	})
	t.Run("yaw", func(t *testing.T) {
		got := runWarp(clip, ts, start, anim3d.MotionWarp{Start: 100 * ms, End: 700 * ms, Components: anim3d.WarpYaw, Target: target})
		if !sameRot(got[end].Rot, target.Rot, 1e-4) {
			t.Fatalf("rotation at window end = %v, want %v", got[end].Rot, target.Rot)
		}
		if got[end].Pos.Y != authored[end].Pos.Y {
			t.Fatalf("yaw warp changed height: %v, authored %v", got[end].Pos.Y, authored[end].Pos.Y)
		}
	})
}

func TestWarpRootMotionFollowsAuthoredMotion(t *testing.T) {
	// The root stands still for the first half and walks 2 m forward in the second.
	clip := &anim3d.Clip{
		Name: "step", Duration: time.Second, JointCount: 1,
		Tracks: []anim3d.JointTrack{{JointIndex: 0, Translations: []anim3d.Vec3Keyframe{
			{Time: 0, Value: math3d.Vec3{}},
			{Time: 500 * ms, Value: math3d.Vec3{}},
			{Time: time.Second, Value: math3d.Vec3{Z: 2}},
		}}},
	}
	ts := ticks(0, time.Second, 20*ms)
	target := math3d.Transform{Pos: math3d.Vec3{X: 1, Y: 0.5, Z: 3}}
	got := runWarp(clip, ts, math3d.TransformIdentity(), anim3d.MotionWarp{End: time.Second, Components: anim3d.WarpHorizontal | anim3d.WarpVertical, Target: target})
	half := indexOf(ts, 500*ms)
	if p := got[half].Pos; p.X != 0 || p.Z != 0 {
		t.Fatalf("horizontal correction applied while the authored root stood still: %v", p)
	}
	// Height has no authored motion, so its correction is spread over time.
	if y := got[half].Pos.Y; !(math.Abs(float64(y-0.25)) <= 1e-4) {
		t.Fatalf("height at half the window = %v, want 0.25", y)
	}
	if p := got[len(got)-1].Pos; !near3(p, target.Pos, 1e-4) {
		t.Fatalf("end position = %v, want %v", p, target.Pos)
	}
}

func TestWarpRootMotionLoopingClip(t *testing.T) {
	clip := vaultClip(true)
	target := math3d.Transform{Pos: math3d.Vec3{X: 1, Y: 3, Z: 7}, Rot: yawQuat(-70)}
	warp := anim3d.MotionWarp{Start: 200 * ms, End: 800 * ms, Components: anim3d.WarpAll, Target: target}

	// Monotonic times in the second loop.
	got := runWarp(clip, ticks(1100*ms, 1800*ms, 30*ms), math3d.TransformIdentity(), warp)
	if end := got[len(got)-1]; !near3(end.Pos, target.Pos, 1e-4) || !sameRot(end.Rot, target.Rot, 1e-4) {
		t.Fatalf("monotonic: end = %+v, want %+v", end, target)
	}

	// Wrapped times: a step from 0.9 s of one pass to 0.5 s of the next enters the window and warps from its start.
	w := anim3d.WarpRootMotion(clip, 900*ms, 500*ms, math3d.TransformIdentity(), warp, anim3d.RootMotionOptions{})
	w = anim3d.WarpRootMotion(clip, 500*ms, 800*ms, w, warp, anim3d.RootMotionOptions{})
	if !near3(w.Pos, target.Pos, 1e-4) || !sameRot(w.Rot, target.Rot, 1e-4) {
		t.Fatalf("wrapped: end = %+v, want %+v", w, target)
	}

	// A ping-pong clip warps its forward pass and plays the reverse pass as authored, also when a step bounces off the end.
	pingPong := vaultClip(false)
	pingPong.LoopMode = anim3d.LoopPingPong
	opts := anim3d.RootMotionOptions{}
	ts := ticks(2*time.Second, 4*time.Second, 30*ms)
	got = runWarp(pingPong, ts, math3d.TransformIdentity(), warp)
	// The tick from 2.78 s to 2.81 s crosses the window's end at 2.8 s, so check the landing with a tick that stops on it.
	i := indexOf(ts, 2780*ms)
	atEnd := anim3d.WarpRootMotion(pingPong, 2780*ms, 2800*ms, got[i], warp, opts)
	if !near3(atEnd.Pos, target.Pos, 1e-4) || !sameRot(atEnd.Rot, target.Rot, 1e-4) {
		t.Fatalf("ping-pong forward pass: end = %+v, want %+v", atEnd, target)
	}
	if want := anim3d.ApplyRootMotion(atEnd, anim3d.ExtractRootMotion(pingPong, 2800*ms, 2810*ms, opts)); !near3(got[i+1].Pos, want.Pos, 1e-4) || !sameRot(got[i+1].Rot, want.Rot, 1e-4) {
		t.Fatalf("ping-pong step across End = %+v, want %+v", got[i+1], want)
	}
	for i := indexOf(ts, 2990*ms); i < len(ts)-1; i++ {
		prev, curr := ts[i], ts[i+1]
		if prev >= 3*time.Second || curr > 3*time.Second {
			if want := anim3d.ApplyRootMotion(got[i], anim3d.ExtractRootMotion(pingPong, prev, curr, opts)); got[i+1] != want {
				t.Fatalf("ping-pong reverse tick %v-%v = %+v, want unwarped %+v", prev, curr, got[i+1], want)
			}
		}
	}
}
