package anim3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// WarpComponents selects the parts of root motion a MotionWarp corrects. Y is up, as for RootMotionOptions.ExtractYawOnly.
type WarpComponents uint8

const (
	// WarpHorizontal corrects world X and Z translation.
	WarpHorizontal WarpComponents = 1 << iota
	// WarpVertical corrects world Y translation (height).
	WarpVertical
	// WarpYaw corrects rotation about world +Y.
	WarpYaw
	// WarpAll corrects translation on every axis and yaw.
	WarpAll = WarpHorizontal | WarpVertical | WarpYaw
)

// MotionWarp bends a clip's root motion inside the window from Start to End (clip time) so the character reaches Target exactly at End, as Unreal's Motion Warping and Unity's Animator.MatchTarget do for vaults, mantles, climbs and lunges whose obstacles vary. A ranged ClipEvent's Span gives an authored window.
type MotionWarp struct {
	Start, End time.Duration
	// Target is the world transform the character (the transform ApplyRootMotion moves) has at End: WarpHorizontal and WarpVertical read its Pos, WarpYaw the yaw of its Rot, and Scale is ignored. To land a hand or foot on a ledge, subtract the clip's authored offset from the root to that bone at End from the ledge point.
	Target math3d.Transform
	// Components selects what is corrected; the rest moves exactly as authored.
	Components WarpComponents
}

const (
	// warpSampleStep and warpMaxSamples bound how finely warpPathLength samples the authored root path.
	warpSampleStep = time.Second / 60
	warpMaxSamples = 240
	// warpMinPath is the authored motion left below which a component is spread over time instead (metres or radians).
	warpMinPath = 1e-6
)

// WarpRootMotion returns world advanced by the clip's root motion from prevTime to currTime, which is ApplyRootMotion(world, ExtractRootMotion(clip, prevTime, currTime, opts)) with the part of the step inside warp's window corrected toward warp.Target.
//
// At each step inside the window, the remaining correction is the difference between Target and where the authored motion left until End would put the character from world. The step applies the share of it that its own authored motion is of the motion left until End, measured separately as horizontal distance, vertical distance and yaw angle along the root's path; a component with no authored motion left is spread over the remaining time instead. The step that reaches End therefore puts the selected components on Target exactly, whatever the step sizes, and a step that runs past End continues from Target with the authored motion. Components not selected move exactly as authored. Only forward playback through the window is warped: the reverse half of a ping-pong cycle moves as authored. A step that does not overlap the window, a backward step on a clip that does not loop, an empty window or a warp without Components returns exactly the unwarped transform.
//
// Times follow ExtractRootMotion: a looping clip accepts wrapped (currTime < prevTime) or monotonic times, and the window applies on every forward pass through it.
func WarpRootMotion(clip *Clip, prevTime, currTime time.Duration, world math3d.Transform, warp MotionWarp, opts RootMotionOptions) math3d.Transform {
	unwarped := func() math3d.Transform {
		return ApplyRootMotion(world, ExtractRootMotion(clip, prevTime, currTime, opts))
	}
	if clip == nil || clip.Duration <= 0 || warp.Components&WarpAll == 0 {
		return unwarped()
	}
	start, end := max(warp.Start, 0), min(warp.End, clip.Duration)
	if end <= start {
		return unwarped()
	}
	overlap := false
	forEachPlaybackSegment(clip, prevTime, currTime, func(from, to time.Duration) {
		overlap = overlap || (from < to && from < end && to > start)
	})
	if !overlap {
		return unwarped()
	}
	forEachPlaybackSegment(clip, prevTime, currTime, func(from, to time.Duration) {
		if to <= from || to <= start || from >= end {
			world = ApplyRootMotion(world, rootMotionSegment(clip, from, to, opts))
			return
		}
		if from < start {
			world = ApplyRootMotion(world, rootMotionSegment(clip, from, start, opts))
			from = start
		}
		world = warpStep(clip, from, min(to, end), end, world, warp, opts)
		if to > end {
			world = ApplyRootMotion(world, rootMotionSegment(clip, end, to, opts))
		}
	})
	return world
}

// forEachPlaybackSegment calls fn with the in-range pieces of the playback step from prevTime to currTime, split at loop boundaries and ping-pong reversals in playback order as ExtractRootMotion splits them. A piece runs backward (from > to) on a backward step of a clip that does not loop and on the reverse half of a ping-pong cycle; empty pieces are skipped.
func forEachPlaybackSegment(clip *Clip, prevTime, currTime time.Duration, fn func(from, to time.Duration)) {
	visit := func(from, to time.Duration) {
		if from != to {
			fn(from, to)
		}
	}
	switch clip.EffectiveLoopMode() {
	case LoopOnce:
		visit(clip.NormalizeTime(prevTime), clip.NormalizeTime(currTime))
		return
	case LoopPingPong:
		if currTime == prevTime {
			return
		}
		p0, p1 := prevTime, currTime
		if p1 < p0 {
			p0 = wrapPingPongPhase(p0, clip.Duration)
			p1 = wrapPingPongPhase(p1, clip.Duration)
			if p1 <= p0 {
				p1 += 2 * clip.Duration
			}
		}
		for cur := p0; cur < p1; {
			halfIdx := cur / clip.Duration
			if cur < 0 && cur%clip.Duration != 0 {
				halfIdx--
			}
			end := min(p1, (halfIdx+1)*clip.Duration)
			visit(pingPongDuration(cur, clip.Duration), pingPongDuration(end, clip.Duration))
			cur = end
		}
		return
	}
	if currTime < prevTime {
		p0 := prevTime
		if p0 != clip.Duration {
			p0 = modDuration(p0, clip.Duration)
		}
		visit(p0, clip.Duration)
		visit(0, modDuration(currTime, clip.Duration))
		return
	}
	span := currTime - prevTime
	if span == 0 {
		return
	}
	p0 := modDuration(prevTime, clip.Duration)
	p1 := modDuration(currTime, clip.Duration)
	loops := int((p0 + span) / clip.Duration)
	if loops == 0 {
		visit(p0, p1)
		return
	}
	visit(p0, clip.Duration)
	for range loops - 1 {
		visit(0, clip.Duration)
	}
	visit(0, p1)
}

// warpStep advances world over the in-window step from a to b (a < b <= end), adding its share of the correction that brings the character to warp.Target at end.
func warpStep(clip *Clip, a, b, end time.Duration, world math3d.Transform, warp MotionWarp, opts RootMotionOptions) math3d.Transform {
	step := rootMotionSegment(clip, a, b, opts)
	rest := rootMotionSegment(clip, a, end, opts)
	next := ApplyRootMotion(world, step)

	fh, fv, fy := float32(1), float32(1), float32(1)
	if b < end {
		fh, fv, fy = warpProgress(clip, a, b, end, opts)
	}
	if warp.Components&(WarpHorizontal|WarpVertical) != 0 {
		// Same transform as ApplyRootMotion, so on the last step next.Pos equals authoredEnd exactly.
		authoredEnd := world.Pos.Add(world.Rot.RotateVec3(world.Scale.Mul(rest.DeltaPos)))
		corr := warp.Target.Pos.Sub(authoredEnd)
		if warp.Components&WarpHorizontal != 0 {
			next.Pos.X += fh * corr.X
			next.Pos.Z += fh * corr.Z
		}
		if warp.Components&WarpVertical != 0 {
			next.Pos.Y += fv * corr.Y
		}
	}
	if warp.Components&WarpYaw != 0 {
		authoredEnd := world.Rot.Mul(rest.DeltaRot)
		corr := wrapAngle(yawAngle(warp.Target.Rot) - yawAngle(authoredEnd))
		// A world-yaw rotation applied first adds its angle to the twist about +Y, so the last step lands on the target yaw exactly.
		next.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), fy*corr).Mul(next.Rot).Norm()
	}
	return next
}

// warpProgress returns the share of the authored root motion from a to end that the part from a to b covers, as horizontal distance, vertical distance and yaw angle; a component without authored motion left uses the share of time.
func warpProgress(clip *Clip, a, b, end time.Duration, opts RootMotionOptions) (h, v, yaw float32) {
	h0, v0, y0 := warpPathLength(clip, a, b, opts)
	h1, v1, y1 := warpPathLength(clip, b, end, opts)
	byTime := float32(float64(b-a) / float64(end-a))
	share := func(done, left float64) float32 {
		if done+left < warpMinPath {
			return byTime
		}
		return float32(done / (done + left))
	}
	return share(h0, h1), share(v0, v1), share(y0, y1)
}

// warpPathLength measures the root joint's authored path from a to b by sampling it at most every warpSampleStep: horizontal (X, Z) and vertical (Y) distance in the root's parent space, and the absolute yaw turned.
func warpPathLength(clip *Clip, a, b time.Duration, opts RootMotionOptions) (h, v, yaw float64) {
	n := int64((b - a + warpSampleStep - 1) / warpSampleStep)
	n = min(max(n, 1), warpMaxSamples)
	prev := clip.sampleJointClamped(opts.RootJoint, a)
	for i := int64(1); i <= n; i++ {
		t := a + time.Duration(int64(b-a)*i/n)
		cur := clip.sampleJointClamped(opts.RootJoint, t)
		d := cur.Pos.Sub(prev.Pos)
		h += math.Hypot(float64(d.X), float64(d.Z))
		v += math.Abs(float64(d.Y))
		yaw += math.Abs(float64(wrapAngle(yawAngle(cur.Rot.Mul(prev.Rot.Inverse())))))
		prev = cur
	}
	return h, v, yaw
}

// yawAngle returns the angle in radians of q's twist about +Y.
func yawAngle(q math3d.Quat) float32 {
	return float32(2 * math.Atan2(float64(q.Y), float64(q.W)))
}

// wrapAngle maps an angle in radians into [-Pi, Pi].
func wrapAngle(a float32) float32 {
	r := math.Remainder(float64(a), 2*math.Pi)
	return float32(r)
}
