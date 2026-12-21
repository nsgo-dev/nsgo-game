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

type rootPropMask uint8

const (
	rootPropX rootPropMask = 1 << iota
	rootPropY
	rootPropRot
)

func propMaskFor(propName string) rootPropMask {
	switch propName {
	case "x":
		return rootPropX
	case "y":
		return rootPropY
	case "rotation":
		return rootPropRot
	default:
		return 0
	}
}

type rootMotionDelta struct {
	dx, dy, dRot float64
	driven       rootPropMask
}

func (d *rootMotionDelta) add(o rootMotionDelta) {
	d.dx += o.dx
	d.dy += o.dy
	d.dRot += o.dRot
	d.driven |= o.driven
}

func blendRootMotion(a, b rootMotionDelta, weight float64) rootMotionDelta {
	w := clampUnit(weight)
	return rootMotionDelta{
		dx:     a.dx + (b.dx-a.dx)*w,
		dy:     a.dy + (b.dy-a.dy)*w,
		dRot:   a.dRot + (b.dRot-a.dRot)*w,
		driven: a.driven | b.driven,
	}
}

type compiledTrack struct {
	target   string
	prop     Property
	rawSet   func(float64)
	read     func() (float64, bool)
	snapshot func() (restore func(), ok bool)
}

type baselineEntry struct {
	target   string
	propName string
	selfID   string
	restore  func()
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
		if ct.isColor {
			return ColorValue(ct.prop.Color(ct.captured))
		}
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
	target    string
	prop      Property
	track     resource.Track
	noiseOnly *resource.Track
	capture   *captureTrack
}

func newNoiseOnlyTrack(noise *resource.TrackNoise) *resource.Track {
	if noise == nil {
		return nil
	}
	return &resource.Track{
		Keys:  []resource.Key{{Time: 0, Value: 0}},
		Noise: noise,
	}
}

func (rm *rootMotionTrack) eval(at time.Duration) float64 {
	if rm.capture != nil && at < rm.capture.firstAt {
		v := rm.capture.evalAt(at)
		if rm.noiseOnly != nil {
			v += float64(rm.noiseOnly.Eval(float32(at.Seconds())))
		}
		return rm.prop.Convert(v)
	}
	if rm.track.Noise != nil {
		return rm.prop.Convert(float64(rm.track.Eval(float32(at.Seconds()))))
	}
	if before, after := rm.track.Extrapolation(); before != resource.ExtrapolateConstant || after != resource.ExtrapolateConstant {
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

// WithRootMotion enables 2D root-motion delta extraction for target on its x, y, and rotation tracks. While enabled, Update, Seek, Restart, and RestoreBaseline suppress direct writes to x, y, and rotation on target (other properties such as scaleX, alpha, tint, and sprite.frame still apply normally), and Update accumulates step-size-independent deltas without loop wrap spikes to be retrieved with ConsumeRootMotion. An empty target matches tracks targeting the clip's own object; when bound with BindScene or BindDoc, passing the bound self object ID also matches empty-target tracks. It propagates to nested clip sub-players, resets any pending unconsumed delta, and returns p for chaining.
func (p *Player) WithRootMotion(target string) *Player {
	if p != nil {
		p.rootMotionEnabled = true
		p.rootMotionTarget = target
		p.rmDX, p.rmDY, p.rmDRot = 0, 0, 0
		p.rmDriven = 0
		p.rmGen++
		for _, sub := range p.activeSubs {
			p.propagateRootMotionToSub(sub.player, sub.target)
		}
		for _, sub := range p.pendingSubs {
			p.propagateRootMotionToSub(sub.player, sub.target)
		}
	}
	return p
}

// ClearRootMotion disables 2D root-motion extraction and resets any pending unconsumed delta so x, y, and rotation tracks write directly to their bound target again.
func (p *Player) ClearRootMotion() {
	if p != nil {
		p.rootMotionEnabled = false
		p.rootMotionTarget = ""
		p.rmDX, p.rmDY, p.rmDRot = 0, 0, 0
		p.rmDriven = 0
		p.rmGen++
		for _, sub := range p.activeSubs {
			sub.player.ClearRootMotion()
		}
		for _, sub := range p.pendingSubs {
			sub.player.ClearRootMotion()
		}
	}
}

func (p *Player) propagateRootMotionToSub(sub *Player, nestedTarget string) {
	if sub == nil {
		return
	}
	if !p.rootMotionEnabled {
		sub.ClearRootMotion()
		return
	}
	parentSelf := ""
	if p.active != nil {
		parentSelf = p.active.selfID
	}
	if nestedTarget == "" {
		if sub.active != nil && sub.active.selfID == "" {
			sub.active.selfID = parentSelf
		}
		sub.WithRootMotion(p.rootMotionTarget)
		return
	}
	if sub.active != nil {
		sub.active.selfID = nestedTarget
	}
	if matchRootMotionTarget(nestedTarget, parentSelf, p.rootMotionTarget) {
		sub.WithRootMotion("")
		return
	}
	if p.rootMotionTarget != "" {
		sub.WithRootMotion(p.rootMotionTarget)
		return
	}
	if parentSelf != "" {
		sub.WithRootMotion(parentSelf)
		return
	}
	sub.ClearRootMotion()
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
	d := p.consumeRootMotionDelta()
	return d.dx, d.dy, d.dRot
}

func (p *Player) consumeRootMotionDelta() rootMotionDelta {
	if p == nil {
		return rootMotionDelta{}
	}
	d := rootMotionDelta{
		dx:     p.rmDX,
		dy:     p.rmDY,
		dRot:   p.rmDRot,
		driven: p.rmDriven,
	}
	p.rmDX, p.rmDY, p.rmDRot = 0, 0, 0
	p.rmDriven = 0
	return d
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

func (p *Player) rootMotionMask(cc *compiledClip) rootPropMask {
	if p == nil || !p.rootMotionEnabled || cc == nil {
		return 0
	}
	var mask rootPropMask
	for i := range cc.rootTracks {
		rt := &cc.rootTracks[i]
		if matchRootMotionTarget(rt.target, cc.selfID, p.rootMotionTarget) {
			mask |= propMaskFor(rt.prop.Name)
		}
	}
	return mask
}

func (p *Player) rootMotionSegment(cc *compiledClip, from, to time.Duration) rootMotionDelta {
	if p == nil || !p.rootMotionEnabled || cc == nil {
		return rootMotionDelta{}
	}
	var d rootMotionDelta
	for i := range cc.rootTracks {
		rt := &cc.rootTracks[i]
		if !matchRootMotionTarget(rt.target, cc.selfID, p.rootMotionTarget) {
			continue
		}
		d.driven |= propMaskFor(rt.prop.Name)
		if from == to {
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

// extractPhaseRootMotion computes the exact wrap-free root-motion delta in O(1) for advancing this player's active clip by deltaPhase (in normalized clip cycles) starting from prevPhase/prevPlayed. Used by blend-space blending in StateMachine.
func (p *Player) extractPhaseRootMotion(prevPhase, prevPlayed, deltaPhase float64, looping bool) rootMotionDelta {
	if p == nil || !p.rootMotionEnabled || p.active == nil || p.length <= 0 || deltaPhase <= 0 || math.IsNaN(deltaPhase) || math.IsInf(deltaPhase, 0) {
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
	startP := wrapUnit(prevPhase)
	endTotal := startP + deltaPhase
	fullCycles := math.Floor(endTotal)
	endP := endTotal - fullCycles
	if endP >= 1 {
		endP = 0
		fullCycles++
	}
	fromT := time.Duration(math.Round(startP * float64(dur)))
	toT := time.Duration(math.Round(endP * float64(dur)))
	if fullCycles == 0 {
		return p.rootMotionSegment(p.active, fromT, toT)
	}
	total := p.rootMotionSegment(p.active, fromT, dur)
	if fullCycles > 1 {
		whole := p.rootMotionSegment(p.active, 0, dur)
		extra := fullCycles - 1
		total.dx += whole.dx * extra
		total.dy += whole.dy * extra
		total.dRot += whole.dRot * extra
		total.driven |= whole.driven
	}
	total.add(p.rootMotionSegment(p.active, 0, toT))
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
	selfID := p.active.selfID
	entries := make([]baselineEntry, 0, len(p.active.tracks))
	for i := range p.active.tracks {
		tr := &p.active.tracks[i]
		if p.getter != nil {
			if v, ok := p.getter(tr.target, tr.prop); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				rawSet := tr.rawSet
				val := tr.prop.Convert(v)
				entries = append(entries, baselineEntry{
					target:   tr.target,
					propName: tr.prop.Name,
					selfID:   selfID,
					restore:  func() { rawSet(val) },
				})
				continue
			}
		}
		if tr.snapshot != nil {
			if restore, ok := tr.snapshot(); ok && restore != nil {
				entries = append(entries, baselineEntry{
					target:   tr.target,
					propName: tr.prop.Name,
					selfID:   selfID,
					restore:  restore,
				})
				continue
			}
		}
		if tr.read != nil {
			if v, ok := tr.read(); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				rawSet := tr.rawSet
				val := tr.prop.Convert(v)
				entries = append(entries, baselineEntry{
					target:   tr.target,
					propName: tr.prop.Name,
					selfID:   selfID,
					restore:  func() { rawSet(val) },
				})
			}
		}
	}
	p.baseline = entries
}

// RestoreBaseline writes back the live runtime values previously snapshotted by CaptureBaseline. While WithRootMotion is active, x, y, and rotation entries on the root-motion target are skipped so the character's position and rotation are not overwritten; call ClearRootMotion first to restore them too. Calling RestoreBaseline before CaptureBaseline does nothing.
func (p *Player) RestoreBaseline() {
	if p == nil || len(p.baseline) == 0 {
		return
	}
	for _, entry := range p.baseline {
		if p.rootMotionEnabled && isRootMotionProp(entry.propName) && matchRootMotionTarget(entry.target, entry.selfID, p.rootMotionTarget) {
			continue
		}
		entry.restore()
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
	effect   *sound.Effect
	loading  bool
	pending  []audio.Voice
	skip     bool
	fallback bool
}

// trimWAVOffset skips offsetSec seconds from an in-memory 16-bit PCM WAV buffer.
// Workaround for https://github.com/nsgo-dev/nsgo/issues/5249: nsgo/audio's audio.Voice has no in-buffer start offset, so positive SoundKey.Offset trims in-memory 16-bit PCM WAV data ahead of playback.
// ok is false when wav is not a decodable 16-bit PCM WAV or offsetSec rounds to 0 frames (caller falls back to the untrimmed source).
// empty is true when offsetSec reaches or exceeds the audio duration (caller skips playing).
func trimWAVOffset(wav []byte, offsetSec float32) (trimmed []byte, empty bool, ok bool) {
	if len(wav) == 0 || offsetSec <= 0 || math.IsNaN(float64(offsetSec)) || math.IsInf(float64(offsetSec), 0) {
		return nil, false, false
	}
	samples, sampleRate, channels, err := sound.DecodeWAV(wav)
	if err != nil || sampleRate <= 0 || channels <= 0 {
		return nil, false, false
	}
	startFrameF := math.Round(float64(offsetSec) * float64(sampleRate))
	if startFrameF <= 0 {
		return nil, false, false
	}
	totalFrames := len(samples) / channels
	if startFrameF >= float64(totalFrames) {
		return nil, true, true
	}
	startFrame := int(startFrameF)
	out, err := sound.EncodeWAV(samples[startFrame*channels:], sampleRate, channels)
	if err != nil {
		return nil, false, false
	}
	return out, false, true
}
