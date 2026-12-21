package anim3d

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// LoopMode controls how playback behaves when it reaches the start or end of a
// clip or glTF animation.
type LoopMode uint8

const (
	// LoopOnce plays through once and clamps at 0 or Duration.
	LoopOnce LoopMode = iota
	// LoopRepeat wraps seamlessly from Duration back to 0 (and from 0 to Duration in reverse).
	LoopRepeat
	// LoopPingPong bounces back and forth between 0 and Duration, reversing direction at each boundary.
	LoopPingPong
)

// String returns the loop mode's name: "once", "repeat", or "pingPong".
func (m LoopMode) String() string {
	switch m {
	case LoopOnce:
		return "once"
	case LoopRepeat:
		return "repeat"
	case LoopPingPong:
		return "pingPong"
	default:
		return fmt.Sprintf("LoopMode(%d)", m)
	}
}

// EffectiveLoopMode returns the loop mode active on c. An explicit LoopMode
// other than LoopOnce takes precedence; otherwise Loop == true resolves to
// LoopRepeat and Loop == false resolves to LoopOnce.
func (c *Clip) EffectiveLoopMode() LoopMode {
	if c == nil {
		return LoopOnce
	}
	if c.LoopMode != LoopOnce {
		return c.LoopMode
	}
	if c.Loop {
		return LoopRepeat
	}
	return LoopOnce
}

// pingPongDuration maps an unwrapped phase timestamp t into [0, dur] along a
// symmetric triangle wave of period 2*dur: [0, dur] moves forward 0 -> dur and
// (dur, 2*dur) moves backward dur -> 0.
func pingPongDuration(t, dur time.Duration) time.Duration {
	if dur <= 0 {
		return 0
	}
	if dur <= math.MaxInt64/2 {
		period := 2 * dur
		u := modDuration(t, period)
		if u > dur {
			return period - u
		}
		return u
	}
	// Overflow-safe float64 fallback for extremely large durations.
	d := float64(dur)
	period := 2 * d
	u := modFloat64(float64(t), period)
	if u > d {
		u = period - u
	}
	return time.Duration(math.Round(u))
}

// wrapPingPongPhase wraps phase into [0, 2*dur) without overflowing int64.
func wrapPingPongPhase(phase, dur time.Duration) time.Duration {
	if dur <= 0 {
		return 0
	}
	if dur <= math.MaxInt64/2 {
		return modDuration(phase, 2*dur)
	}
	return time.Duration(math.Round(modFloat64(float64(phase), 2*float64(dur))))
}

// ErrNilClip is returned when a nil *Clip is passed to a clip utility.
var ErrNilClip = errors.New("anim3d: nil clip")

// Subclip extracts the time range [startSec, endSec] (in seconds) from clip
// into a new Clip whose duration is endSec - startSec and whose keyframes and
// events are shifted so startSec becomes 0.
//
// TRS tracks, preserved STEP/CUBICSPLINE curves, morph tracks, KHR_animation_pointer tracks, and ClipEvents are all sliced cleanly: exact interpolated boundary keyframes are synthesized at startSec and endSec (preserving STEP, LINEAR, and exact Hermite CUBICSPLINE derivatives), and a ranged ClipEvent that starts before startSec but ends after it keeps the part of its range inside the subclip. Subclip does not mutate clip.
func Subclip(clip *Clip, name string, startSec, endSec float32) (*Clip, error) {
	if clip == nil {
		return nil, ErrNilClip
	}
	s64, e64 := float64(startSec), float64(endSec)
	if math.IsNaN(s64) || math.IsInf(s64, 0) || math.IsNaN(e64) || math.IsInf(e64, 0) {
		return nil, fmt.Errorf("anim3d: subclip range [%v, %v] must be finite", startSec, endSec)
	}
	if startSec < 0 {
		return nil, fmt.Errorf("anim3d: subclip start %v must be non-negative", startSec)
	}
	if endSec <= startSec {
		return nil, fmt.Errorf("anim3d: subclip end %v must be greater than start %v", endSec, startSec)
	}

	startDur := durationFromSeconds(startSec)
	endDur := durationFromSeconds(endSec)
	if clip.Duration > 0 {
		if startDur >= clip.Duration {
			return nil, fmt.Errorf("anim3d: subclip start %v exceeds clip duration %v", startDur, clip.Duration)
		}
		if endDur > clip.Duration {
			// Permit float32 rounding of clip.Duration.Seconds() when the caller passed float32(clip.Duration.Seconds()).
			if endSec == float32(clip.Duration.Seconds()) {
				endDur = clip.Duration
				endSec = float32(clip.Duration.Seconds())
			} else {
				return nil, fmt.Errorf("anim3d: subclip end %v exceeds clip duration %v", endDur, clip.Duration)
			}
		}
	}
	subDur := endDur - startDur
	if subDur <= 0 {
		return nil, fmt.Errorf("anim3d: subclip range [%v, %v] has zero duration", startSec, endSec)
	}

	outName := name
	if outName == "" {
		outName = clip.Name
	}

	var outTracks []JointTrack
	if len(clip.Tracks) > 0 {
		outTracks = make([]JointTrack, len(clip.Tracks))
		for i, tr := range clip.Tracks {
			outTracks[i] = JointTrack{
				JointIndex:   tr.JointIndex,
				Translations: sliceVec3Track(tr.Translations, startDur, endDur),
				Rotations:    sliceQuatTrack(tr.Rotations, startDur, endDur),
				Scales:       sliceVec3Track(tr.Scales, startDur, endDur),
			}
		}
	}

	var outCurves map[int][]gltf.AnimationChannel
	if len(clip.curves) > 0 {
		outCurves = make(map[int][]gltf.AnimationChannel, len(clip.curves))
		for nodeIdx, chs := range clip.curves {
			sliced := make([]gltf.AnimationChannel, 0, len(chs))
			for i := range chs {
				ch := chs[i]
				t, v := sliceGLTFChannel(ch.Times, ch.Values, ch.Stride, ch.Interpolation, ch.Path == gltf.PathRotation && ch.Stride == 4, startSec, endSec)
				ch.Times = t
				ch.Values = v
				sliced = append(sliced, ch)
			}
			outCurves[nodeIdx] = sliced
		}
	}

	var outMorphs []morphTrack
	if len(clip.morphs) > 0 {
		outMorphs = make([]morphTrack, len(clip.morphs))
		for i, mt := range clip.morphs {
			ch := mt.channel
			t, v := sliceGLTFChannel(ch.Times, ch.Values, ch.Stride, ch.Interpolation, false, startSec, endSec)
			ch.Times = t
			ch.Values = v
			outMorphs[i] = morphTrack{channel: ch, rest: slices.Clone(mt.rest)}
		}
	}

	var outPointers []gltf.PointerChannel
	if len(clip.Pointers) > 0 {
		outPointers = make([]gltf.PointerChannel, len(clip.Pointers))
		for i, pch := range clip.Pointers {
			isQuat := pch.Stride == 4 && isNodeRotationPointer(pch.Pointer)
			t, v := sliceGLTFChannel(pch.Times, pch.Values, pch.Stride, pch.Interpolation, isQuat, startSec, endSec)
			pch.Times = t
			pch.Values = v
			outPointers[i] = pch
		}
	}

	var outPointerRest map[string][]float32
	if len(clip.pointerRest) > 0 {
		outPointerRest = make(map[string][]float32, len(clip.pointerRest))
		for k, v := range clip.pointerRest {
			outPointerRest[k] = slices.Clone(v)
		}
	}

	var outEvents []ClipEvent
	subDurSec := float32(subDur.Seconds())
	for _, ev := range clip.Events {
		cp := ev
		et := float64(ev.Time)
		if end := et + float64(ev.Duration); et < s64 && ev.Duration > 0 && end > s64 {
			// A ranged event that began before startSec keeps the part of its range inside the subclip.
			cp.Duration = float32(end - s64)
			et = s64
		}
		if et < s64 || et > e64 {
			continue
		}
		shifted := float32(et - s64)
		if shifted < 0 {
			shifted = 0
		}
		if shifted > subDurSec {
			shifted = subDurSec
		}
		cp.Time = shifted
		if ev.Data != nil {
			cp.Data = maps.Clone(ev.Data)
		}
		outEvents = append(outEvents, cp)
	}
	if len(outEvents) > 0 {
		SortClipEvents(outEvents)
	}

	return &Clip{
		Name:        outName,
		Duration:    subDur,
		Loop:        clip.Loop,
		LoopMode:    clip.LoopMode,
		JointCount:  clip.JointCount,
		Tracks:      outTracks,
		Events:      outEvents,
		Pointers:    outPointers,
		morphs:      outMorphs,
		curves:      outCurves,
		rest:        slices.Clone(clip.rest),
		pointerRest: outPointerRest,
	}, nil
}

func sliceVec3Track(kfs []Vec3Keyframe, start, end time.Duration) []Vec3Keyframe {
	if len(kfs) == 0 {
		return nil
	}
	out := make([]Vec3Keyframe, 0, len(kfs)+2)
	out = append(out, Vec3Keyframe{Time: 0, Value: sampleVec3Track(kfs, start)})
	for _, kf := range kfs {
		if kf.Time > start && kf.Time < end {
			out = append(out, Vec3Keyframe{Time: kf.Time - start, Value: kf.Value})
		}
	}
	out = append(out, Vec3Keyframe{Time: end - start, Value: sampleVec3Track(kfs, end)})
	return out
}

func sliceQuatTrack(kfs []QuatKeyframe, start, end time.Duration) []QuatKeyframe {
	if len(kfs) == 0 {
		return nil
	}
	out := make([]QuatKeyframe, 0, len(kfs)+2)
	out = append(out, QuatKeyframe{Time: 0, Value: sampleQuatTrack(kfs, start)})
	for _, kf := range kfs {
		if kf.Time > start && kf.Time < end {
			out = append(out, QuatKeyframe{Time: kf.Time - start, Value: kf.Value.Norm()})
		}
	}
	out = append(out, QuatKeyframe{Time: end - start, Value: sampleQuatTrack(kfs, end)})
	return out
}

// sliceGLTFChannel slices a glTF keyframe channel to [startSec, endSec] shifted
// to [0, endSec-startSec], preserving STEP, LINEAR (including quaternion slerp),
// and CUBICSPLINE (exact Hermite value and time-derivative subdivision).
func sliceGLTFChannel(
	times, values []float32,
	stride int,
	interp gltf.Interpolation,
	isQuat bool,
	startSec, endSec float32,
) ([]float32, []float32) {
	n := len(times)
	if n == 0 || stride <= 0 {
		return nil, nil
	}
	isCubic := interp == gltf.InterpolationCubicSpline
	keyMult := 1
	if isCubic {
		keyMult = 3
	}
	if len(values) < n*keyMult*stride {
		return nil, nil
	}

	s64, e64 := float64(startSec), float64(endSec)
	span := float32(e64 - s64)

	if !isCubic {
		evalAt := func(tSec float64) []float32 {
			ch := gltf.PointerChannel{
				Interpolation: interp,
				Times:         times,
				Values:        values,
				Stride:        stride,
			}
			if isQuat {
				ch.Pointer = "/nodes/0/rotation"
			}
			var out []float32
			cursor := 0
			samplePointerChannelInto(&ch, tSec, &cursor, &out)
			return out
		}

		outTimes := make([]float32, 0, n+2)
		outVals := make([]float32, 0, (n+2)*stride)

		outTimes = append(outTimes, 0)
		outVals = append(outVals, evalAt(s64)...)

		for k := range n {
			kt := float64(times[k])
			if kt > s64 && kt < e64 {
				outTimes = append(outTimes, float32(kt-s64))
				off := k * stride
				outVals = append(outVals, values[off:off+stride]...)
			}
		}

		outTimes = append(outTimes, span)
		outVals = append(outVals, evalAt(e64)...)
		return outTimes, outVals
	}

	// CUBICSPLINE: exact Hermite subdivision. glTF tangents are time derivatives
	// (dp/dt), so splitting a segment at t* keeps interior tangents unmodified
	// and sets the new boundary key's in/out tangents to p'(t*).
	evalCubicTriple := func(tSec float64) (inTan, val, outTan []float32) {
		inTan = make([]float32, stride)
		val = make([]float32, stride)
		outTan = make([]float32, stride)

		if tSec <= float64(times[0]) || n == 1 {
			copy(val, values[stride:2*stride])
			if tSec == float64(times[0]) && n > 1 {
				copy(inTan, values[0:stride])
				copy(outTan, values[2*stride:3*stride])
			}
			return inTan, val, outTan
		}
		if tSec >= float64(times[n-1]) {
			base := (n - 1) * 3 * stride
			copy(val, values[base+stride:base+2*stride])
			if tSec == float64(times[n-1]) {
				copy(inTan, values[base:base+stride])
				copy(outTan, values[base+2*stride:base+3*stride])
			}
			return inTan, val, outTan
		}

		cursor := 0
		i := findKeyframeIndex(times, tSec, &cursor)
		if tSec == float64(times[i]) {
			base := i * 3 * stride
			copy(inTan, values[base:base+stride])
			copy(val, values[base+stride:base+2*stride])
			copy(outTan, values[base+2*stride:base+3*stride])
			return inTan, val, outTan
		}

		t0 := float64(times[i])
		t1 := float64(times[i+1])
		dt := t1 - t0
		if dt <= 0 {
			base := i * 3 * stride
			copy(val, values[base+stride:base+2*stride])
			return inTan, val, outTan
		}

		s := (tSec - t0) / dt
		s2 := s * s
		s3 := s2 * s
		h00 := 2*s3 - 3*s2 + 1
		h10 := (s3 - 2*s2 + s) * dt
		h01 := -2*s3 + 3*s2
		h11 := (s3 - s2) * dt

		dh00 := (6*s2 - 6*s) / dt
		dh10 := 3*s2 - 4*s + 1
		dh01 := (-6*s2 + 6*s) / dt
		dh11 := 3*s2 - 2*s

		v0Off := (i*3 + 1) * stride
		b0Off := (i*3 + 2) * stride
		a1Off := ((i+1)*3 + 0) * stride
		v1Off := ((i+1)*3 + 1) * stride
		for k := range stride {
			v0 := float64(values[v0Off+k])
			b0 := float64(values[b0Off+k])
			a1 := float64(values[a1Off+k])
			v1 := float64(values[v1Off+k])
			val[k] = float32(h00*v0 + h10*b0 + h01*v1 + h11*a1)
			d := float32(dh00*v0 + dh10*b0 + dh01*v1 + dh11*a1)
			inTan[k] = d
			outTan[k] = d
		}
		return inTan, val, outTan
	}

	outTimes := make([]float32, 0, n+2)
	outVals := make([]float32, 0, (n+2)*3*stride)

	in0, val0, out0 := evalCubicTriple(s64)
	outTimes = append(outTimes, 0)
	outVals = append(outVals, in0...)
	outVals = append(outVals, val0...)
	outVals = append(outVals, out0...)

	zeros := make([]float32, stride)
	for k := range n {
		kt := float64(times[k])
		if kt > s64 && kt < e64 {
			outTimes = append(outTimes, float32(kt-s64))
			base := k * 3 * stride
			// Original key 0's inTan is unused before times[0], and original key n-1's
			// outTan is unused after times[n-1]. When the subclip extends past either
			// boundary, zero the exposed tangent so the clamped hold region stays flat.
			if k == 0 {
				outVals = append(outVals, zeros...)
			} else {
				outVals = append(outVals, values[base:base+stride]...)
			}
			outVals = append(outVals, values[base+stride:base+2*stride]...)
			if k == n-1 {
				outVals = append(outVals, zeros...)
			} else {
				outVals = append(outVals, values[base+2*stride:base+3*stride]...)
			}
		}
	}

	in1, val1, out1 := evalCubicTriple(e64)
	outTimes = append(outTimes, span)
	outVals = append(outVals, in1...)
	outVals = append(outVals, val1...)
	outVals = append(outVals, out1...)
	return outTimes, outVals
}

// MakeClipAdditive converts clip into an additive delta clip relative to a
// reference pose sampled at refTime (in seconds). When an optional reference
// clip is passed, the reference pose is sampled from refClip[0] at refTime;
// otherwise it is sampled from clip itself at refTime.
//
// The returned clip's deltas match MakeAdditivePose and ApplyAdditivePose:
//   - Translation: target.Pos - ref.Pos
//   - Rotation:    target.Rot * ref.Rot.Conj() (normalized)
//   - Scale:       component-wise target.Scale / ref.Scale (1 when ref is 0)
//   - Morphs:      target.Weight - ref.Weight
//   - Pointers:    component-wise target - ref (quaternion delta for node
//     rotations, ratio for node scales)
//
// Composing ApplyAdditivePose(refPose, additiveClip.Sample(t), 1, nil)
// reproduces clip.Sample(t). MakeClipAdditive does not mutate clip.
func MakeClipAdditive(clip *Clip, refTime float32, refClip ...*Clip) (*Clip, error) {
	if clip == nil {
		return nil, ErrNilClip
	}
	if len(refClip) > 1 {
		return nil, fmt.Errorf("anim3d: MakeClipAdditive accepts at most one reference clip, got %d", len(refClip))
	}
	r64 := float64(refTime)
	if math.IsNaN(r64) || math.IsInf(r64, 0) || refTime < 0 {
		return nil, fmt.Errorf("anim3d: additive reference time %v must be finite and non-negative", refTime)
	}

	srcRef := clip
	if len(refClip) == 1 && refClip[0] != nil {
		srcRef = refClip[0]
	}
	refPose := srcRef.sampleClamped(durationFromSeconds(refTime))

	refJoint := func(idx int) math3d.Transform {
		if idx >= 0 && idx < len(refPose.Joints) {
			return refPose.Joints[idx]
		}
		return math3d.TransformIdentity()
	}

	var outTracks []JointTrack
	if len(clip.Tracks) > 0 {
		outTracks = make([]JointTrack, len(clip.Tracks))
		for i, tr := range clip.Tracks {
			rj := refJoint(tr.JointIndex)
			rRotConj := rj.Rot.Norm().Conj()

			var trans []Vec3Keyframe
			if len(tr.Translations) > 0 {
				trans = make([]Vec3Keyframe, len(tr.Translations))
				for k, kf := range tr.Translations {
					trans[k] = Vec3Keyframe{Time: kf.Time, Value: kf.Value.Sub(rj.Pos)}
				}
			}
			var rots []QuatKeyframe
			if len(tr.Rotations) > 0 {
				rots = make([]QuatKeyframe, len(tr.Rotations))
				for k, kf := range tr.Rotations {
					d := kf.Value.Norm().Mul(rRotConj).Norm()
					if d.W < 0 {
						d = math3d.Quat{X: -d.X, Y: -d.Y, Z: -d.Z, W: -d.W}
					}
					rots[k] = QuatKeyframe{Time: kf.Time, Value: d}
				}
			}
			var scales []Vec3Keyframe
			if len(tr.Scales) > 0 {
				scales = make([]Vec3Keyframe, len(tr.Scales))
				for k, kf := range tr.Scales {
					scales[k] = Vec3Keyframe{
						Time: kf.Time,
						Value: math3d.Vec3{
							X: safeDivOne(kf.Value.X, rj.Scale.X),
							Y: safeDivOne(kf.Value.Y, rj.Scale.Y),
							Z: safeDivOne(kf.Value.Z, rj.Scale.Z),
						},
					}
				}
			}
			outTracks[i] = JointTrack{
				JointIndex:   tr.JointIndex,
				Translations: trans,
				Rotations:    rots,
				Scales:       scales,
			}
		}
	}

	var outCurves map[int][]gltf.AnimationChannel
	if len(clip.curves) > 0 {
		outCurves = make(map[int][]gltf.AnimationChannel, len(clip.curves))
		for nodeIdx, chs := range clip.curves {
			rj := refJoint(nodeIdx)
			converted := make([]gltf.AnimationChannel, len(chs))
			for i, ch := range chs {
				ch.Times = slices.Clone(ch.Times)
				ch.Values = slices.Clone(ch.Values)
				switch ch.Path {
				case gltf.PathTranslation:
					subtractChannelRef(ch.Values, []float32{rj.Pos.X, rj.Pos.Y, rj.Pos.Z}, ch.Stride, ch.Interpolation == gltf.InterpolationCubicSpline)
				case gltf.PathScale:
					divideChannelRef(ch.Values, []float32{rj.Scale.X, rj.Scale.Y, rj.Scale.Z}, ch.Stride, ch.Interpolation == gltf.InterpolationCubicSpline)
				case gltf.PathRotation:
					mulQuatChannelRefConj(ch.Values, rj.Rot.Norm().Conj(), ch.Stride, ch.Interpolation == gltf.InterpolationCubicSpline)
				}
				converted[i] = ch
			}
			outCurves[nodeIdx] = converted
		}
	}

	var outMorphs []morphTrack
	if len(clip.morphs) > 0 {
		outMorphs = make([]morphTrack, len(clip.morphs))
		for i, mt := range clip.morphs {
			ch := mt.channel
			ch.Times = slices.Clone(ch.Times)
			ch.Values = slices.Clone(ch.Values)
			origin := mt.rest
			if rm, ok := refPose.Morphs[ch.TargetNode]; ok {
				origin = rm.Weights
			}
			subtractChannelRef(ch.Values, origin, ch.Stride, ch.Interpolation == gltf.InterpolationCubicSpline)
			outMorphs[i] = morphTrack{channel: ch, rest: slices.Clone(mt.rest)}
		}
	}

	var outPointers []gltf.PointerChannel
	if len(clip.Pointers) > 0 {
		outPointers = make([]gltf.PointerChannel, len(clip.Pointers))
		for i, pch := range clip.Pointers {
			pch.Times = slices.Clone(pch.Times)
			pch.Values = slices.Clone(pch.Values)
			var origin []float32
			if rp, ok := refPose.Pointers[pch.Pointer]; ok {
				origin = rp.Values
			} else if clip.pointerRest != nil {
				origin = clip.pointerRest[pch.Pointer]
			}
			isCubic := pch.Interpolation == gltf.InterpolationCubicSpline
			switch {
			case pch.Stride == 4 && isNodeRotationPointer(pch.Pointer):
				rRot := math3d.QuatIdentity()
				if len(origin) == 4 {
					rRot = math3d.Quat{X: origin[0], Y: origin[1], Z: origin[2], W: origin[3]}.Norm()
				}
				mulQuatChannelRefConj(pch.Values, rRot.Conj(), pch.Stride, isCubic)
			case pch.Stride == 3 && isNodeScalePointer(pch.Pointer):
				refScale := []float32{1, 1, 1}
				if len(origin) >= 3 {
					refScale = origin[:3]
				}
				divideChannelRef(pch.Values, refScale, pch.Stride, isCubic)
			default:
				subtractChannelRef(pch.Values, origin, pch.Stride, isCubic)
			}
			outPointers[i] = pch
		}
	}

	var outEvents []ClipEvent
	if len(clip.Events) > 0 {
		outEvents = make([]ClipEvent, len(clip.Events))
		for i, ev := range clip.Events {
			cp := ev
			if ev.Data != nil {
				cp.Data = maps.Clone(ev.Data)
			}
			outEvents[i] = cp
		}
	}

	var outPointerRest map[string][]float32
	if len(clip.pointerRest) > 0 {
		outPointerRest = make(map[string][]float32, len(clip.pointerRest))
		for k, v := range clip.pointerRest {
			outPointerRest[k] = slices.Clone(v)
		}
	}

	return &Clip{
		Name:        clip.Name,
		Duration:    clip.Duration,
		Loop:        clip.Loop,
		LoopMode:    clip.LoopMode,
		JointCount:  clip.JointCount,
		Tracks:      outTracks,
		Events:      outEvents,
		Pointers:    outPointers,
		pointerRest: outPointerRest,
		morphs:      outMorphs,
		curves:      outCurves,
	}, nil
}

// subtractChannelRef subtracts ref component-wise from every keyframe value in
// values (for CUBICSPLINE, shifting only the value entries leaves the exact
// time-derivatives intact).
func subtractChannelRef(values, ref []float32, stride int, isCubic bool) {
	if stride <= 0 || len(ref) == 0 {
		return
	}
	step := stride
	valOff := 0
	if isCubic {
		step = 3 * stride
		valOff = stride
	}
	for base := 0; base+step <= len(values); base += step {
		for k := range stride {
			if k < len(ref) {
				values[base+valOff+k] -= ref[k]
			}
		}
	}
}

// divideChannelRef divides every keyframe entry (and tangents for CUBICSPLINE)
// component-wise by ref (using 1 when ref[k] == 0).
func divideChannelRef(values, ref []float32, stride int, isCubic bool) {
	if stride <= 0 {
		return
	}
	for base := 0; base+stride <= len(values); base += stride {
		for k := range stride {
			r := float32(1)
			if k < len(ref) {
				r = ref[k]
			}
			values[base+k] = safeDivOne(values[base+k], r)
		}
	}
}

// mulQuatChannelRefConj right-multiplies every 4-component quaternion entry
// (values and tangents for CUBICSPLINE, since right-multiplication by a constant
// unit quaternion is linear in R^4) by refConj.
func mulQuatChannelRefConj(values []float32, refConj math3d.Quat, stride int, isCubic bool) {
	if stride != 4 {
		return
	}
	if !isCubic {
		for base := 0; base+4 <= len(values); base += 4 {
			q := math3d.Quat{X: values[base], Y: values[base+1], Z: values[base+2], W: values[base+3]}.Norm()
			d := q.Mul(refConj).Norm()
			if d.W < 0 {
				d = math3d.Quat{X: -d.X, Y: -d.Y, Z: -d.Z, W: -d.W}
			}
			values[base], values[base+1], values[base+2], values[base+3] = d.X, d.Y, d.Z, d.W
		}
		return
	}
	// CUBICSPLINE: transform inTangent, value, and outTangent linearly by right-multiplying with refConj.
	for base := 0; base+4 <= len(values); base += 4 {
		q := math3d.Quat{X: values[base], Y: values[base+1], Z: values[base+2], W: values[base+3]}
		d := q.Mul(refConj)
		values[base], values[base+1], values[base+2], values[base+3] = d.X, d.Y, d.Z, d.W
	}
}
