package animclip

import (
	"math"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

// Getter reads a target property's current live runtime value in the same float64 representation a Binder setter receives (numbers, 0 or 1 for KindBool, ColorValue for KindColor, or frame index for KindFrame). Returning ok=false reports that no live value is available.
type Getter func(target string, p Property) (v float64, ok bool)

type rootMotionDelta struct {
	dx, dy, dRot float64
}

func (d *rootMotionDelta) add(o rootMotionDelta) {
	d.dx += o.dx
	d.dy += o.dy
	d.dRot += o.dRot
}

func blendRootMotion(a, b rootMotionDelta, weight float64) rootMotionDelta {
	w := clampUnit(weight)
	return rootMotionDelta{
		dx:   a.dx + (b.dx-a.dx)*w,
		dy:   a.dy + (b.dy-a.dy)*w,
		dRot: a.dRot + (b.dRot-a.dRot)*w,
	}
}

type compiledTrack struct {
	target   string
	prop     Property
	rawSet   func(float64)
	read     func() (float64, bool)
	snapshot func() (restore func(), ok bool)
}

type captureTrack struct {
	target   string
	prop     Property
	read     func() (float64, bool)
	fallback float64
	captured float64
	hasValue bool
	firstAt  time.Duration
	isColor  bool
	interp   resource.Interp
	inHandle *[2]float32
}

func (ct *captureTrack) startValue() float64 {
	if ct.hasValue {
		return ct.captured
	}
	return ct.fallback
}

func (ct *captureTrack) evalUnit(u float64) float64 {
	if math.IsNaN(u) || u <= 0 {
		return ct.startValue()
	}
	if u >= 1 {
		return ct.fallback
	}
	start := ct.startValue()
	if ct.isColor {
		return lerpColorFor(ct.interp)(start, ct.fallback, u)
	}
	if ct.interp == resource.InterpBezier {
		return resource.EvalBezierSegment(ct.firstAt.Seconds(), start, ct.fallback, nil, ct.inHandle, u)
	}
	return lerpFor(ct.interp)(start, ct.fallback, u)
}

func (ct *captureTrack) evalAt(at time.Duration) float64 {
	if ct.firstAt <= 0 || at >= ct.firstAt {
		return ct.fallback
	}
	if at <= 0 {
		return ct.startValue()
	}
	return ct.evalUnit(float64(at) / float64(ct.firstAt))
}

type rootMotionTrack struct {
	target  string
	prop    Property
	track   resource.Track
	capture *captureTrack
}

func (rm *rootMotionTrack) eval(at time.Duration) float64 {
	if rm.capture != nil && at < rm.capture.firstAt {
		v := rm.capture.evalAt(at)
		if rm.track.Noise != nil && len(rm.track.Keys) > 0 {
			ts := float32(at.Seconds())
			v += float64(rm.track.Eval(ts)) - float64(rm.track.Keys[0].Value)
		}
		return rm.prop.Convert(v)
	}
	if rm.track.Noise != nil {
		return rm.prop.Convert(float64(rm.track.Eval(float32(at.Seconds()))))
	}
	if rm.track.Extrapolate != "" && rm.track.Extrapolate != resource.ExtrapolateConstant {
		return rm.prop.Convert(KeyValue(rm.track.Eval(float32(at.Seconds()))))
	}
	keys := rm.track.Keys
	n := len(keys)
	if n == 0 {
		return 0
	}
	if n == 1 || at <= Seconds(keys[0].Time) {
		return rm.prop.Convert(KeyValue(keys[0].Value))
	}
	if at >= Seconds(keys[n-1].Time) {
		return rm.prop.Convert(KeyValue(keys[n-1].Value))
	}
	i := sort.Search(n, func(i int) bool { return Seconds(keys[i].Time) > at })
	a, b := keys[i-1], keys[i]
	start := Seconds(a.Time)
	dur := Seconds(b.Time) - start
	if dur <= 0 {
		return rm.prop.Convert(KeyValue(b.Value))
	}
	u := float64(at-start) / float64(dur)
	return rm.prop.Convert(lerpForKeys(a, b)(KeyValue(a.Value), KeyValue(b.Value), u))
}

func isRootMotionProp(propName string) bool {
	return propName == "x" || propName == "y" || propName == "rotation"
}

func matchRootMotionTarget(trackTarget, selfID, rmTarget string) bool {
	if trackTarget == rmTarget {
		return true
	}
	if trackTarget == "" && selfID != "" && selfID == rmTarget {
		return true
	}
	if rmTarget == "" && selfID != "" && trackTarget == selfID {
		return true
	}
	return false
}

// WithGetter configures a live property reader used by Capture tracks (resource.Track.Capture) and CaptureBaseline. Built-in binders (BindScene, BindDoc, BindScreen) supply live readers automatically; WithGetter overrides them or provides live reads for custom Binders. It returns p for chaining.
func (p *Player) WithGetter(get Getter) *Player {
	if p != nil {
		p.getter = get
	}
	return p
}

// WithRootMotion enables 2D root-motion delta extraction for target on its x, y, and rotation tracks. While enabled, Update, Seek, and Restart suppress direct writes to x, y, and rotation on target (other properties such as scaleX, alpha, tint, and sprite.frame still apply normally), and Update accumulates step-size-independent deltas without loop wrap spikes to be retrieved with ConsumeRootMotion. An empty target matches tracks targeting the clip's own object; when bound with BindScene or BindDoc, passing the bound self object ID also matches empty-target tracks. It resets any pending unconsumed delta and returns p for chaining.
func (p *Player) WithRootMotion(target string) *Player {
	if p != nil {
		p.rootMotionEnabled = true
		p.rootMotionTarget = target
		p.rmDX, p.rmDY, p.rmDRot = 0, 0, 0
		p.rmGen++
	}
	return p
}

// ClearRootMotion disables 2D root-motion extraction and resets any pending unconsumed delta so x, y, and rotation tracks write directly to their bound target again.
func (p *Player) ClearRootMotion() {
	if p != nil {
		p.rootMotionEnabled = false
		p.rootMotionTarget = ""
		p.rmDX, p.rmDY, p.rmDRot = 0, 0, 0
		p.rmGen++
	}
}

// RootMotionTarget reports the configured root-motion target and whether root-motion extraction is currently enabled.
func (p *Player) RootMotionTarget() (target string, enabled bool) {
	if p == nil || !p.rootMotionEnabled {
		return "", false
	}
	return p.rootMotionTarget, true
}

// ConsumeRootMotion returns the accumulated 2D root-motion delta (dx, dy, dRot) extracted since the last call and resets the accumulator to zero.
func (p *Player) ConsumeRootMotion() (dx, dy, dRot float64) {
	if p == nil {
		return 0, 0, 0
	}
	dx, dy, dRot = p.rmDX, p.rmDY, p.rmDRot
	p.rmDX, p.rmDY, p.rmDRot = 0, 0, 0
	return dx, dy, dRot
}

// PeekRootMotion returns the accumulated 2D root-motion delta (dx, dy, dRot) without clearing it.
func (p *Player) PeekRootMotion() (dx, dy, dRot float64) {
	if p == nil {
		return 0, 0, 0
	}
	return p.rmDX, p.rmDY, p.rmDRot
}

func (p *Player) isRootMotionTrack(cc *compiledClip, target, propName string) bool {
	if p == nil || !p.rootMotionEnabled || !isRootMotionProp(propName) {
		return false
	}
	var selfID string
	if cc != nil {
		selfID = cc.selfID
	}
	return matchRootMotionTarget(target, selfID, p.rootMotionTarget)
}

func (p *Player) drivesRootProp(propName string) bool {
	if p == nil || !p.rootMotionEnabled || p.active == nil {
		return false
	}
	for i := range p.active.rootTracks {
		rt := &p.active.rootTracks[i]
		if rt.prop.Name == propName && matchRootMotionTarget(rt.target, p.active.selfID, p.rootMotionTarget) {
			return true
		}
	}
	return false
}

func (p *Player) rootMotionSegment(cc *compiledClip, from, to time.Duration) rootMotionDelta {
	if p == nil || !p.rootMotionEnabled || cc == nil || from == to {
		return rootMotionDelta{}
	}
	var d rootMotionDelta
	for i := range cc.rootTracks {
		rt := &cc.rootTracks[i]
		if !matchRootMotionTarget(rt.target, cc.selfID, p.rootMotionTarget) {
			continue
		}
		delta := rt.eval(to) - rt.eval(from)
		switch rt.prop.Name {
		case "x":
			d.dx += delta
		case "y":
			d.dy += delta
		case "rotation":
			d.dRot += delta
		}
	}
	return d
}

// extractPhaseRootMotion computes the exact wrap-free root-motion delta for advancing this player's active clip by deltaPhase (in normalized clip cycles) starting from prevPhase/prevPlayed. Used by blend-space blending in StateMachine.
func (p *Player) extractPhaseRootMotion(prevPhase, prevPlayed, deltaPhase float64, looping bool) rootMotionDelta {
	if p == nil || !p.rootMotionEnabled || p.active == nil || p.length <= 0 || deltaPhase <= 0 {
		return rootMotionDelta{}
	}
	dur := p.length
	if !looping {
		fromP := clampUnit(prevPlayed)
		toP := clampUnit(prevPlayed + deltaPhase)
		fromT := time.Duration(math.Round(fromP * float64(dur)))
		toT := time.Duration(math.Round(toP * float64(dur)))
		return p.rootMotionSegment(p.active, fromT, toT)
	}
	cur := time.Duration(math.Round(wrapUnit(prevPhase) * float64(dur)))
	rem := time.Duration(math.Round(deltaPhase * float64(dur)))
	var total rootMotionDelta
	for rem > 0 {
		toEnd := dur - cur
		if toEnd <= 0 {
			cur = 0
			toEnd = dur
		}
		step := min(rem, toEnd)
		total.add(p.rootMotionSegment(p.active, cur, cur+step))
		cur += step
		if cur >= dur {
			cur = 0
		}
		rem -= step
	}
	return total
}

func (p *Player) captureTracks() {
	if p == nil || p.active == nil {
		return
	}
	for _, ct := range p.active.captures {
		if v, ok := p.readValue(ct.target, ct.prop, ct.read); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
			ct.captured = v
			ct.hasValue = true
		} else {
			ct.captured = ct.fallback
			ct.hasValue = false
		}
	}
	p.captured = true
}

func (p *Player) readValue(target string, prop Property, binderRead func() (float64, bool)) (float64, bool) {
	if p.getter != nil {
		if v, ok := p.getter(target, prop); ok {
			return v, true
		}
	}
	if binderRead != nil {
		return binderRead()
	}
	return 0, false
}

// CaptureBaseline snapshots the current live runtime values for all animated tracks in the active clip (using WithGetter or the built-in binder's live reader) so RestoreBaseline can later restore them.
func (p *Player) CaptureBaseline() {
	if p == nil || p.active == nil {
		return
	}
	entries := make([]func(), 0, len(p.active.tracks))
	for i := range p.active.tracks {
		tr := &p.active.tracks[i]
		if p.getter != nil {
			if v, ok := p.getter(tr.target, tr.prop); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				rawSet := tr.rawSet
				val := tr.prop.Convert(v)
				entries = append(entries, func() { rawSet(val) })
				continue
			}
		}
		if tr.snapshot != nil {
			if restore, ok := tr.snapshot(); ok && restore != nil {
				entries = append(entries, restore)
				continue
			}
		}
		if tr.read != nil {
			if v, ok := tr.read(); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				rawSet := tr.rawSet
				val := tr.prop.Convert(v)
				entries = append(entries, func() { rawSet(val) })
			}
		}
	}
	p.baseline = entries
}

// RestoreBaseline writes back the live runtime values previously snapshotted by CaptureBaseline. Calling RestoreBaseline before CaptureBaseline does nothing.
func (p *Player) RestoreBaseline() {
	if p == nil || len(p.baseline) == 0 {
		return
	}
	for _, restore := range p.baseline {
		restore()
	}
}

// HasBaseline reports whether CaptureBaseline has captured at least one track value on p.
func (p *Player) HasBaseline() bool {
	return p != nil && len(p.baseline) > 0
}

type soundOffsetKey struct {
	slot       int
	offsetBits uint32
}

type loadedOffsetSound struct {
	effect  *sound.Effect
	loading bool
	pending []audio.Voice
	skip    bool
}

// trimWAVOffset skips offsetSec seconds from an in-memory 16-bit PCM WAV buffer.
// ok is false when wav is not a decodable 16-bit PCM WAV or offsetSec rounds to 0 frames (caller should fall back to the untrimmed source).
// empty is true when offsetSec reaches or exceeds the audio duration (caller should skip playing).
func trimWAVOffset(wav []byte, offsetSec float32) (trimmed []byte, empty bool, ok bool) {
	if len(wav) == 0 || offsetSec <= 0 || math.IsNaN(float64(offsetSec)) || math.IsInf(float64(offsetSec), 0) {
		return nil, false, false
	}
	samples, sampleRate, channels, err := sound.DecodeWAV(wav)
	if err != nil || sampleRate <= 0 || channels <= 0 {
		return nil, false, false
	}
	startFrame := int(math.Round(float64(offsetSec) * float64(sampleRate)))
	if startFrame <= 0 {
		return nil, false, false
	}
	totalFrames := len(samples) / channels
	if startFrame >= totalFrames {
		return nil, true, true
	}
	out, err := sound.EncodeWAV(samples[startFrame*channels:], sampleRate, channels)
	if err != nil {
		return nil, false, false
	}
	return out, false, true
}
