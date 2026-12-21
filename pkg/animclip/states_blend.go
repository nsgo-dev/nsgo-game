package animclip

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

type trackKey struct {
	target   string
	property string
}

type boundChannel struct {
	prop     Property
	set      func(float64)
	read     func() (float64, bool)
	snapshot func() (func(), bool)
}

type poseValue struct {
	prop     Property
	val      float64
	frameSet func(float64)
}

// poseBuffer stores a deterministic snapshot of evaluated property values from one clip, blend space, nested machine, or composed layer pass.
type poseBuffer struct {
	values map[trackKey]poseValue
	order  []trackKey
}

func newPoseBuffer() *poseBuffer {
	return &poseBuffer{
		values: make(map[trackKey]poseValue),
	}
}

func (b *poseBuffer) clear() {
	clear(b.values)
	b.order = b.order[:0]
}

func (b *poseBuffer) set(k trackKey, v poseValue) {
	if _, exists := b.values[k]; !exists {
		b.order = append(b.order, k)
	}
	b.values[k] = v
}

func (b *poseBuffer) copyFrom(src *poseBuffer) {
	b.clear()
	if src == nil {
		return
	}
	for _, k := range src.order {
		b.set(k, src.values[k])
	}
}

func (b *poseBuffer) clone() *poseBuffer {
	out := newPoseBuffer()
	out.copyFrom(b)
	return out
}

// poseCompositor wraps a caller's Binder so clip players write into per-player poseBuffers and the root StateMachine flushes the final blended and layered pose once per step.
type poseCompositor struct {
	bind      Binder
	channels  map[trackKey]*boundChannel
	selfID    string
	rmEnabled bool
	rmTarget  string
}

func newPoseCompositor(bind Binder) *poseCompositor {
	return &poseCompositor{
		bind:     bind,
		channels: make(map[trackKey]*boundChannel),
	}
}

func (c *poseCompositor) setRootMotion(target string, enabled bool) {
	if c == nil {
		return
	}
	c.rmEnabled = enabled
	c.rmTarget = target
}

func (c *poseCompositor) binderFor(buf *poseBuffer) Binder {
	return func(target string, prop Property) (func(float64), error) {
		k := trackKey{target: target, property: prop.Name}
		if prop.Kind == KindFrame {
			realSet, err := c.bind(target, prop)
			if err != nil {
				return nil, err
			}
			if realSet == nil {
				return nil, fmt.Errorf("binder returned no setter for %q", prop.Name)
			}
			if prop.bindMeta != nil && prop.bindMeta.selfID != "" && c.selfID == "" {
				c.selfID = prop.bindMeta.selfID
			}
			pCopy := cloneProperty(prop)
			return func(v float64) {
				buf.set(k, poseValue{
					prop:     pCopy,
					val:      v,
					frameSet: realSet,
				})
			}, nil
		}
		ch, exists := c.channels[k]
		if !exists {
			realSet, err := c.bind(target, prop)
			if err != nil {
				return nil, err
			}
			if realSet == nil {
				return nil, fmt.Errorf("binder returned no setter for %q", prop.Name)
			}
			ch = &boundChannel{
				prop: cloneProperty(prop),
				set:  realSet,
			}
			if prop.bindMeta != nil {
				ch.read = prop.bindMeta.read
				ch.snapshot = prop.bindMeta.snapshot
				if prop.bindMeta.selfID != "" && c.selfID == "" {
					c.selfID = prop.bindMeta.selfID
				}
			}
			c.channels[k] = ch
		} else if prop.bindMeta != nil {
			prop.bindMeta.read = ch.read
			prop.bindMeta.snapshot = ch.snapshot
			prop.bindMeta.selfID = c.selfID
		}
		pCopy := cloneProperty(prop)
		return func(v float64) {
			buf.set(k, poseValue{
				prop: pCopy,
				val:  v,
			})
		}, nil
	}
}

func (c *poseCompositor) flush(pose *poseBuffer) {
	if c == nil || pose == nil {
		return
	}
	for _, k := range pose.order {
		if c.rmEnabled && isRootMotionProp(k.property) && matchRootMotionTarget(k.target, c.selfID, c.rmTarget) {
			continue
		}
		pv := pose.values[k]
		if pv.prop.Kind == KindFrame {
			if pv.frameSet != nil {
				pv.frameSet(pv.val)
			}
			continue
		}
		if ch := c.channels[k]; ch != nil && ch.set != nil {
			ch.set(ch.prop.Convert(pv.val))
		}
	}
}

func blendTwoPoses(dst, from, to *poseBuffer, alpha float64) {
	if alpha <= 0 {
		dst.copyFrom(from)
		return
	}
	if alpha >= 1 {
		dst.copyFrom(to)
		return
	}
	dst.clear()
	if from != nil {
		for _, k := range from.order {
			fv := from.values[k]
			tv, hasTo := poseValue{}, false
			if to != nil {
				tv, hasTo = to.values[k]
			}
			if !hasTo {
				dst.set(k, fv)
				continue
			}
			dst.set(k, lerpPoseValue(fv, tv, alpha))
		}
	}
	if to != nil {
		for _, k := range to.order {
			if from != nil {
				if _, seen := from.values[k]; seen {
					continue
				}
			}
			tv := to.values[k]
			if (tv.prop.Kind == KindFrame || tv.prop.Kind == KindBool) && alpha < 0.5 {
				continue
			}
			dst.set(k, tv)
		}
	}
}

func lerpPoseValue(a, b poseValue, alpha float64) poseValue {
	switch a.prop.Kind {
	case KindFrame:
		if alpha < 0.5 {
			return a
		}
		return b
	case KindBool:
		if alpha < 0.5 {
			return a
		}
		return b
	case KindColor:
		ca := a.prop.Color(a.val)
		cb := b.prop.Color(b.val)
		return poseValue{
			prop: a.prop,
			val:  ColorValue(resource.LerpColor(ca, cb, alpha)),
		}
	default:
		return poseValue{
			prop: a.prop,
			val:  a.val + (b.val-a.val)*alpha,
		}
	}
}

func blendWeightedPoses(dst *poseBuffer, buffers []*poseBuffer, weights []float64) {
	dst.clear()
	var keys []trackKey
	seen := make(map[trackKey]struct{})
	for i, buf := range buffers {
		if i >= len(weights) || weights[i] <= 0 || buf == nil {
			continue
		}
		for _, k := range buf.order {
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				keys = append(keys, k)
			}
		}
	}
	for _, k := range keys {
		var (
			firstProp Property
			hasProp   bool
			sumW      float64
			sumVal    float64
			sumR      float64
			sumG      float64
			sumB      float64
			sumA      float64
			bestW     float64
			bestFrame poseValue
			hasFrame  bool
		)
		for i, buf := range buffers {
			if i >= len(weights) || weights[i] <= 0 || buf == nil {
				continue
			}
			pv, ok := buf.values[k]
			if !ok {
				continue
			}
			w := weights[i]
			if !hasProp {
				firstProp = pv.prop
				hasProp = true
			}
			switch pv.prop.Kind {
			case KindFrame:
				if !hasFrame || w > bestW {
					bestW = w
					bestFrame = pv
					hasFrame = true
				}
			case KindColor:
				col := pv.prop.Color(pv.val)
				sumR += float64((col>>24)&0xff) * w
				sumG += float64((col>>16)&0xff) * w
				sumB += float64((col>>8)&0xff) * w
				sumA += float64(col&0xff) * w
				sumW += w
			default:
				sumVal += pv.val * w
				sumW += w
			}
		}
		if !hasProp {
			continue
		}
		switch firstProp.Kind {
		case KindFrame:
			if hasFrame {
				dst.set(k, bestFrame)
			}
		case KindColor:
			if sumW > 0 {
				inv := 1 / sumW
				col := core.Color(clampByte(sumR*inv)<<24 | clampByte(sumG*inv)<<16 | clampByte(sumB*inv)<<8 | clampByte(sumA*inv))
				dst.set(k, poseValue{prop: firstProp, val: ColorValue(col)})
			}
		case KindBool:
			if sumW > 0 {
				v := 0.0
				if sumVal/sumW >= 0.5 {
					v = 1
				}
				dst.set(k, poseValue{prop: firstProp, val: v})
			}
		default:
			if sumW > 0 {
				dst.set(k, poseValue{prop: firstProp, val: sumVal / sumW})
			}
		}
	}
}

func applyLayerPose(dst, layerPose *poseBuffer, weight float64, mode LayerBlendMode, propFilter, targetFilter map[string]struct{}) {
	if dst == nil || layerPose == nil || weight <= 0 {
		return
	}
	if weight > 1 {
		weight = 1
	}
	for _, k := range layerPose.order {
		if len(propFilter) > 0 {
			if _, ok := propFilter[k.property]; !ok {
				continue
			}
		}
		if len(targetFilter) > 0 {
			if _, ok := targetFilter[k.target]; !ok {
				continue
			}
		}
		lv := layerPose.values[k]
		bv, hasBase := dst.values[k]

		if mode == LayerBlendAdditive {
			switch lv.prop.Kind {
			case KindFrame, KindBool:
				if weight >= 0.5 {
					dst.set(k, lv)
				}
			case KindColor:
				lc := lv.prop.Color(lv.val)
				var bc core.Color
				if hasBase {
					bc = bv.prop.Color(bv.val)
				} else {
					bc = core.Color(uint32(lc & 0xff))
				}
				r := clampByte(float64((bc>>24)&0xff) + float64((lc>>24)&0xff)*weight)
				g := clampByte(float64((bc>>16)&0xff) + float64((lc>>16)&0xff)*weight)
				b := clampByte(float64((bc>>8)&0xff) + float64((lc>>8)&0xff)*weight)
				a := uint32(bc & 0xff)
				dst.set(k, poseValue{prop: lv.prop, val: ColorValue(core.Color(r<<24 | g<<16 | b<<8 | a))})
			default:
				base := neutralNumericValue(lv.prop)
				if hasBase {
					base = bv.val
				}
				dst.set(k, poseValue{prop: lv.prop, val: base + lv.val*weight})
			}
			continue
		}

		// Replace mode (default).
		switch lv.prop.Kind {
		case KindFrame, KindBool:
			if weight >= 0.5 {
				dst.set(k, lv)
			}
		case KindColor:
			lc := lv.prop.Color(lv.val)
			bc := neutralColorValue(lv.prop)
			if hasBase {
				bc = bv.prop.Color(bv.val)
			}
			dst.set(k, poseValue{prop: lv.prop, val: ColorValue(resource.LerpColor(bc, lc, weight))})
		default:
			base := neutralNumericValue(lv.prop)
			if hasBase {
				base = bv.val
			}
			dst.set(k, poseValue{prop: lv.prop, val: base + (lv.val-base)*weight})
		}
	}
}

func neutralNumericValue(p Property) float64 {
	switch p.Name {
	case "scaleX", "scaleY", "scaleZ", "alpha", PropertyMaterialOpacity:
		return 1
	default:
		return 0
	}
}

func neutralColorValue(p Property) core.Color {
	switch p.Name {
	case PropertyMaterialEmissive:
		return core.Color(0x000000ff)
	default:
		return core.Color(0xffffffff)
	}
}

func clampByte(v float64) uint32 {
	v = math.Round(v)
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint32(v)
}

func wrapUnit(p float64) float64 {
	if math.IsNaN(p) || math.IsInf(p, 0) {
		return 0
	}
	r := math.Mod(p, 1)
	if r < 0 {
		r += 1
	}
	if r >= 1 {
		r = 0
	}
	return r
}

func clampUnit(p float64) float64 {
	if math.IsNaN(p) || p <= 0 {
		return 0
	}
	if p >= 1 {
		return 1
	}
	return p
}

// blendSampleRuntime holds one compiled sample clip inside a 1D or 2D blend space.
type blendSampleRuntime struct {
	x      float64
	y      float64
	clip   *resource.Animation
	player *Player
	pose   *poseBuffer
}

func buildBlendSample(clipPath string, x, y float64, loopOverride *bool, clips ClipResolver, reg *sceneformat.ComponentRegistry, comp *poseCompositor) (*blendSampleRuntime, error) {
	clip, err := clips.Animation(clipPath)
	if err != nil {
		return nil, err
	}
	buf := newPoseBuffer()
	player, err := NewPlayer(clip, reg, comp.binderFor(buf))
	if err != nil {
		return nil, err
	}
	if loopOverride != nil {
		player.SetLoop(*loopOverride)
	}
	return &blendSampleRuntime{
		x:      x,
		y:      y,
		clip:   clip,
		player: player,
		pose:   buf,
	}, nil
}

// blendSpaceRuntime executes both Blend1D and Blend2D states in "discrete" (nearest sample with hysteresis and phase sync) or "blend" (linear/barycentric weighted numeric and color blending) modes.
type blendSpaceRuntime struct {
	is2D       bool
	paramX     string
	paramY     string
	blendMode  bool // false = discrete, true = blend
	hysteresis float64
	loopSet    bool
	loopVal    bool

	samples []*blendSampleRuntime
	buffers []*poseBuffer
	weights []float64
	outPose *poseBuffer

	// Precomputed geometry for "blend" mode.
	sorted1D []int          // sample indices sorted by ascending x (for 1D)
	mesh2D   *delaunayMesh2 // precomputed 2D triangulation (for 2D)

	activeIdx int
	phase     float64
	played    float64
	edgeFired bool
	playing   bool
	hasActive bool
	onEvent   func(event string)
}

func newBlend1DRuntime(doc *Blend1DDoc, loopOverride *bool, clips ClipResolver, reg *sceneformat.ComponentRegistry, comp *poseCompositor, onEvent func(string)) (*blendSpaceRuntime, error) {
	bs := &blendSpaceRuntime{
		is2D:       false,
		paramX:     doc.Param,
		blendMode:  doc.Mode == "blend",
		hysteresis: float64(doc.Hysteresis),
		samples:    make([]*blendSampleRuntime, len(doc.Samples)),
		buffers:    make([]*poseBuffer, len(doc.Samples)),
		weights:    make([]float64, len(doc.Samples)),
		outPose:    newPoseBuffer(),
		playing:    true,
		onEvent:    onEvent,
	}
	if loopOverride != nil {
		bs.loopSet = true
		bs.loopVal = *loopOverride
	}
	for i, s := range doc.Samples {
		sr, err := buildBlendSample(s.Clip, float64(s.Value), 0, loopOverride, clips, reg, comp)
		if err != nil {
			return nil, fmt.Errorf("sample %d clip %q: %w", i, s.Clip, err)
		}
		sr.player.OnEvent = func(ev string) {
			if bs.onEvent != nil {
				bs.onEvent(ev)
			}
		}
		bs.samples[i] = sr
		bs.buffers[i] = sr.pose
	}
	bs.sorted1D = make([]int, len(bs.samples))
	for i := range bs.sorted1D {
		bs.sorted1D[i] = i
	}
	sort.SliceStable(bs.sorted1D, func(i, j int) bool {
		return bs.samples[bs.sorted1D[i]].x < bs.samples[bs.sorted1D[j]].x
	})
	return bs, nil
}

func newBlend2DRuntime(doc *Blend2DDoc, loopOverride *bool, clips ClipResolver, reg *sceneformat.ComponentRegistry, comp *poseCompositor, onEvent func(string)) (*blendSpaceRuntime, error) {
	bs := &blendSpaceRuntime{
		is2D:       true,
		paramX:     doc.X,
		paramY:     doc.Y,
		blendMode:  doc.Mode == "blend",
		hysteresis: float64(doc.Hysteresis),
		samples:    make([]*blendSampleRuntime, len(doc.Samples)),
		buffers:    make([]*poseBuffer, len(doc.Samples)),
		weights:    make([]float64, len(doc.Samples)),
		outPose:    newPoseBuffer(),
		playing:    true,
		onEvent:    onEvent,
	}
	if loopOverride != nil {
		bs.loopSet = true
		bs.loopVal = *loopOverride
	}
	pts := make([]vec2, len(doc.Samples))
	for i, s := range doc.Samples {
		sr, err := buildBlendSample(s.Clip, float64(s.X), float64(s.Y), loopOverride, clips, reg, comp)
		if err != nil {
			return nil, fmt.Errorf("sample %d clip %q: %w", i, s.Clip, err)
		}
		sr.player.OnEvent = func(ev string) {
			if bs.onEvent != nil {
				bs.onEvent(ev)
			}
		}
		bs.samples[i] = sr
		bs.buffers[i] = sr.pose
		pts[i] = vec2{x: float64(s.X), y: float64(s.Y)}
	}
	if bs.blendMode {
		bs.mesh2D = buildDelaunayMesh2(pts)
	}
	return bs, nil
}

func (bs *blendSpaceRuntime) sampleLoop(idx int) bool {
	if bs.loopSet {
		return bs.loopVal
	}
	return bs.samples[idx].player.Loop()
}

func (bs *blendSpaceRuntime) anyWeightedLoops() bool {
	if bs.loopSet {
		return bs.loopVal
	}
	for i, w := range bs.weights {
		if w > 0 && bs.samples[i].player.Loop() {
			return true
		}
	}
	return false
}

func (bs *blendSpaceRuntime) activePlayer() *Player {
	if len(bs.samples) == 0 {
		return nil
	}
	idx := bs.activeIdx
	if idx < 0 || idx >= len(bs.samples) {
		idx = 0
	}
	return bs.samples[idx].player
}

func (bs *blendSpaceRuntime) stateTime() time.Duration {
	if p := bs.activePlayer(); p != nil {
		return p.Time()
	}
	return 0
}

func (bs *blendSpaceRuntime) stateLength() time.Duration {
	if p := bs.activePlayer(); p != nil {
		return p.Length()
	}
	return 0
}

func (bs *blendSpaceRuntime) normalizedPhase() float64 {
	if !bs.blendMode {
		if p := bs.activePlayer(); p != nil && p.Length() > 0 {
			ph := float64(p.Time()) / float64(p.Length())
			if p.Loop() {
				return wrapUnit(ph)
			}
			return clampUnit(ph)
		}
	}
	if bs.anyWeightedLoops() {
		return wrapUnit(bs.phase)
	}
	return clampUnit(bs.played)
}

func (bs *blendSpaceRuntime) done() bool {
	if len(bs.samples) == 0 {
		return false
	}
	if !bs.blendMode {
		return bs.samples[bs.activeIdx].player.Done()
	}
	if bs.anyWeightedLoops() {
		return false
	}
	return bs.played >= 1
}

func (bs *blendSpaceRuntime) setPlaying(playing bool) {
	bs.playing = playing
	for _, s := range bs.samples {
		if playing {
			s.player.Play()
		} else {
			s.player.Pause()
		}
	}
}

func (bs *blendSpaceRuntime) setRootMotion(target string, enabled bool) {
	for _, s := range bs.samples {
		if enabled {
			s.player.WithRootMotion(target)
		} else {
			s.player.ClearRootMotion()
		}
	}
}

func (bs *blendSpaceRuntime) enterSynced(phase float64, getFloat func(string) float64, playing bool) {
	bs.playing = playing
	bs.hasActive = false
	bs.edgeFired = false
	x := getFloat(bs.paramX)
	y := 0.0
	if bs.is2D {
		y = getFloat(bs.paramY)
	}
	if !bs.blendMode {
		idx := bs.selectDiscrete(x, y)
		bs.activeIdx = idx
		bs.hasActive = true
		p := bs.samples[idx].player
		if phase <= 0 {
			p.Restart()
			bs.phase = 0
			bs.played = 0
		} else {
			var ph float64
			if bs.sampleLoop(idx) {
				ph = wrapUnit(phase)
			} else {
				ph = clampUnit(phase)
			}
			bs.phase = ph
			bs.played = ph
			t := time.Duration(math.Round(ph * float64(p.Length())))
			p.captureTracks()
			p.Seek(t)
			p.Play()
		}
		if !playing {
			p.Pause()
		}
		bs.outPose.copyFrom(bs.samples[idx].pose)
		return
	}

	bs.computeWeights(x, y)
	bs.activeIdx = dominantWeightIndex(bs.weights)
	bs.hasActive = true
	if bs.anyWeightedLoops() {
		bs.phase = wrapUnit(phase)
		bs.played = bs.phase
	} else {
		bs.phase = clampUnit(phase)
		bs.played = bs.phase
	}
	for _, s := range bs.samples {
		s.player.captureTracks()
	}
	bs.sampleBlendedPose()
}

func (bs *blendSpaceRuntime) update(dt time.Duration, getFloat func(string) float64) (loopWrapped bool, rm rootMotionDelta) {
	if len(bs.samples) == 0 {
		return false, rootMotionDelta{}
	}
	x := getFloat(bs.paramX)
	y := 0.0
	if bs.is2D {
		y = getFloat(bs.paramY)
	}

	if !bs.blendMode {
		nextIdx := bs.selectDiscrete(x, y)
		if !bs.hasActive {
			bs.activeIdx = nextIdx
			bs.hasActive = true
			bs.samples[nextIdx].player.Restart()
			if !bs.playing {
				bs.samples[nextIdx].player.Pause()
			}
		} else if nextIdx != bs.activeIdx {
			// Sync normalized phase onto the newly selected directional sample.
			curPhase := bs.normalizedPhase()
			bs.activeIdx = nextIdx
			nextPlayer := bs.samples[nextIdx].player
			var targetPhase float64
			if bs.sampleLoop(nextIdx) {
				targetPhase = wrapUnit(curPhase)
			} else {
				targetPhase = clampUnit(curPhase)
			}
			t := time.Duration(math.Round(targetPhase * float64(nextPlayer.Length())))
			nextPlayer.captureTracks()
			nextPlayer.Seek(t)
			if bs.playing {
				nextPlayer.Play()
			} else {
				nextPlayer.Pause()
			}
		}
		p := bs.samples[bs.activeIdx].player
		prevTime := p.Time()
		length := p.Length()
		if dt > 0 && bs.playing {
			if p.Loop() && length > 0 && dt >= length-prevTime {
				loopWrapped = true
			}
			p.Update(dt)
			rm = p.consumeRootMotionDelta()
			rm.driven |= p.rootMotionMask(p.active)
		}
		if length > 0 {
			if p.Loop() {
				bs.phase = wrapUnit(float64(p.Time()) / float64(length))
				bs.played = bs.phase
			} else {
				bs.played = clampUnit(float64(p.Time()) / float64(length))
				bs.phase = bs.played
			}
		}
		bs.outPose.copyFrom(bs.samples[bs.activeIdx].pose)
		return loopWrapped, rm
	}

	// Blend mode: compute weights, advance shared phase at weighted cycle speed, sample active clips, and blend poses.
	bs.computeWeights(x, y)
	dom := dominantWeightIndex(bs.weights)
	bs.activeIdx = dom
	bs.hasActive = true

	prevPhase := bs.phase
	prevPlayed := bs.played
	looping := bs.anyWeightedLoops()
	if dt > 0 && bs.playing {
		var cycleRate float64
		for i, w := range bs.weights {
			if w <= 0 {
				continue
			}
			if sec := bs.samples[i].player.Length().Seconds(); sec > 0 {
				cycleRate += w / sec
			}
		}
		deltaPhase := cycleRate * dt.Seconds()
		if looping {
			if prevPhase+deltaPhase >= 1 {
				loopWrapped = true
			}
			bs.phase = wrapUnit(prevPhase + deltaPhase)
			bs.played = math.Min(prevPlayed+deltaPhase, 2)
		} else {
			bs.played = clampUnit(prevPlayed + deltaPhase)
			bs.phase = bs.played
		}
		if deltaPhase > 0 {
			var sumW float64
			for i, w := range bs.weights {
				if w <= 0 {
					continue
				}
				d := bs.samples[i].player.extractPhaseRootMotion(prevPhase, prevPlayed, deltaPhase, bs.sampleLoop(i))
				rm.dx += w * d.dx
				rm.dy += w * d.dy
				rm.dRot += w * d.dRot
				rm.driven |= d.driven
				sumW += w
			}
			if sumW > 0 {
				rm.dx /= sumW
				rm.dy /= sumW
				rm.dRot /= sumW
			}
			domSample := bs.samples[dom]
			durSec := domSample.player.Length().Seconds()
			if durSec > 0 {
				var emit func(string)
				if bs.onEvent != nil && len(domSample.clip.Events) > 0 {
					emit = bs.onEvent
				}
				bs.edgeFired = firePhaseEvents(domSample.clip, prevPhase, prevPlayed, deltaPhase, looping, bs.edgeFired, emit)
			}
		}
	}
	bs.sampleBlendedPose()
	return loopWrapped, rm
}

func (bs *blendSpaceRuntime) sampleBlendedPose() {
	for i, w := range bs.weights {
		if w <= 0 {
			continue
		}
		s := bs.samples[i]
		length := s.player.Length()
		var p float64
		if bs.sampleLoop(i) {
			p = wrapUnit(bs.phase)
		} else {
			p = clampUnit(bs.played)
		}
		t := time.Duration(math.Round(p * float64(length)))
		s.player.Seek(t)
	}
	blendWeightedPoses(bs.outPose, bs.buffers, bs.weights)
}

func (bs *blendSpaceRuntime) pose() *poseBuffer {
	return bs.outPose
}

func (bs *blendSpaceRuntime) selectDiscrete(x, y float64) int {
	dist := func(i int) float64 {
		s := bs.samples[i]
		if !bs.is2D {
			return math.Abs(x - s.x)
		}
		return math.Hypot(x-s.x, y-s.y)
	}
	bestIdx := 0
	bestDist := dist(0)
	for i := 1; i < len(bs.samples); i++ {
		d := dist(i)
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	if !bs.hasActive || bestIdx == bs.activeIdx {
		return bestIdx
	}
	curDist := dist(bs.activeIdx)
	if bestDist+bs.hysteresis < curDist {
		return bestIdx
	}
	return bs.activeIdx
}

func (bs *blendSpaceRuntime) computeWeights(x, y float64) {
	for i := range bs.weights {
		bs.weights[i] = 0
	}
	if len(bs.samples) == 0 {
		return
	}
	if len(bs.samples) == 1 {
		bs.weights[0] = 1
		return
	}
	if !bs.is2D {
		bs.computeWeights1D(x)
		return
	}
	bs.mesh2D.weights(x, y, bs.weights)
}

func (bs *blendSpaceRuntime) computeWeights1D(x float64) {
	n := len(bs.sorted1D)
	spread := func(pos int, w float64) {
		val := bs.samples[bs.sorted1D[pos]].x
		lo, hi := pos, pos+1
		for lo > 0 && bs.samples[bs.sorted1D[lo-1]].x == val {
			lo--
		}
		for hi < n && bs.samples[bs.sorted1D[hi]].x == val {
			hi++
		}
		share := w / float64(hi-lo)
		for k := lo; k < hi; k++ {
			bs.weights[bs.sorted1D[k]] += share
		}
	}

	firstX := bs.samples[bs.sorted1D[0]].x
	if x <= firstX {
		spread(0, 1)
		return
	}
	lastX := bs.samples[bs.sorted1D[n-1]].x
	if x >= lastX {
		spread(n-1, 1)
		return
	}
	hi := sort.Search(n, func(i int) bool {
		return bs.samples[bs.sorted1D[i]].x >= x
	})
	if hi < n && bs.samples[bs.sorted1D[hi]].x == x {
		spread(hi, 1)
		return
	}
	lo := hi - 1
	x0 := bs.samples[bs.sorted1D[lo]].x
	x1 := bs.samples[bs.sorted1D[hi]].x
	if x1 <= x0 {
		spread(lo, 1)
		return
	}
	alpha := (x - x0) / (x1 - x0)
	spread(lo, 1-alpha)
	spread(hi, alpha)
}

func dominantWeightIndex(weights []float64) int {
	best := 0
	for i := 1; i < len(weights); i++ {
		if weights[i] > weights[best] {
			best = i
		}
	}
	return best
}

func firePhaseEvents(clip *resource.Animation, prevPhase, prevPlayed, deltaPhase float64, loop bool, edgeFired bool, emit func(string)) bool {
	durSec := Seconds(clip.Length).Seconds()
	if durSec <= 0 {
		return edgeFired
	}
	if !loop {
		if prevPlayed >= 1 {
			return edgeFired
		}
		startSec := prevPlayed * durSec
		endSec := math.Min(prevPlayed+deltaPhase, 1) * durSec
		includeStart := prevPlayed == 0 && !edgeFired
		edgeFired = true
		if emit != nil {
			for _, ev := range clip.Events {
				t := Seconds(ev.Time).Seconds()
				if (includeStart && t >= 0 && t <= endSec) || (t > startSec && t <= endSec) {
					emit(ev.Name)
				}
			}
		}
		return edgeFired
	}
	// Looping: walk phase intervals including any wrap boundaries, resetting edgeFired on each wrap so Time: 0 cues fire once per loop like Player/tween.Timeline.
	rem := deltaPhase
	cur := wrapUnit(prevPhase)
	for rem > 0 {
		step := rem
		wrapped := false
		if cur+step >= 1 {
			step = 1 - cur
			wrapped = true
		}
		startSec := cur * durSec
		endSec := (cur + step) * durSec
		includeStart := cur == 0 && !edgeFired
		edgeFired = true
		if emit != nil {
			for _, ev := range clip.Events {
				t := Seconds(ev.Time).Seconds()
				if (includeStart && t >= 0 && t <= endSec) || (t > startSec && t <= endSec) {
					emit(ev.Name)
				}
			}
		}
		rem -= step
		if wrapped {
			cur = 0
			edgeFired = false
		} else {
			cur = wrapUnit(cur + step)
		}
		if step <= 0 {
			break
		}
	}
	return edgeFired
}

// --- 2D Delaunay triangulation and barycentric/hull-edge weight evaluation ---

type vec2 struct {
	x, y float64
}

type blendVertex2 struct {
	p       vec2
	normP   vec2
	samples []int
}

type tri2 struct {
	a, b, c int
}

type edge2 struct {
	a, b int
}

type delaunayMesh2 struct {
	verts     []blendVertex2
	tris      []tri2
	hullEdges []edge2
	mid       vec2
	invSpan   float64
	// Collinear fallback line when all unique vertices lie on a single line.
	collinear  bool
	lineOrigin vec2
	lineDir    vec2
	lineSpan   float64
	lineOrder  []int
	lineProj   []float64
}

func buildDelaunayMesh2(pts []vec2) *delaunayMesh2 {
	if len(pts) == 0 {
		return &delaunayMesh2{}
	}
	minX, maxX := pts[0].x, pts[0].x
	minY, maxY := pts[0].y, pts[0].y
	for i := 1; i < len(pts); i++ {
		minX = min(minX, pts[i].x)
		maxX = max(maxX, pts[i].x)
		minY = min(minY, pts[i].y)
		maxY = max(maxY, pts[i].y)
	}
	rawSpan := max(maxX-minX, maxY-minY)
	dedupEps := max(1e-12, 1e-9*rawSpan)

	var verts []blendVertex2
	for i, p := range pts {
		found := -1
		for vi := range verts {
			if math.Hypot(p.x-verts[vi].p.x, p.y-verts[vi].p.y) <= dedupEps {
				found = vi
				break
			}
		}
		if found >= 0 {
			verts[found].samples = append(verts[found].samples, i)
		} else {
			verts = append(verts, blendVertex2{p: p, samples: []int{i}})
		}
	}
	m := &delaunayMesh2{verts: verts}
	if len(verts) <= 1 {
		return m
	}

	// Check collinearity by finding the farthest point from verts[0].
	farthest := 1
	maxDist := 0.0
	for i := 1; i < len(verts); i++ {
		d := math.Hypot(verts[i].p.x-verts[0].p.x, verts[i].p.y-verts[0].p.y)
		if d > maxDist {
			maxDist = d
			farthest = i
		}
	}
	dir := vec2{
		x: (verts[farthest].p.x - verts[0].p.x) / maxDist,
		y: (verts[farthest].p.y - verts[0].p.y) / maxDist,
	}
	maxPerp := 0.0
	for i := 1; i < len(verts); i++ {
		dx := verts[i].p.x - verts[0].p.x
		dy := verts[i].p.y - verts[0].p.y
		perp := math.Abs(dx*dir.y - dy*dir.x)
		if perp > maxPerp {
			maxPerp = perp
		}
	}
	if len(verts) == 2 || maxPerp <= 1e-6*maxDist {
		m.collinear = true
		m.lineOrigin = verts[0].p
		m.lineDir = dir
		m.lineSpan = maxDist
		m.lineOrder = make([]int, len(verts))
		m.lineProj = make([]float64, len(verts))
		for i := range verts {
			m.lineOrder[i] = i
			m.lineProj[i] = (verts[i].p.x-m.lineOrigin.x)*dir.x + (verts[i].p.y-m.lineOrigin.y)*dir.y
		}
		sort.SliceStable(m.lineOrder, func(i, j int) bool {
			return m.lineProj[m.lineOrder[i]] < m.lineProj[m.lineOrder[j]]
		})
		return m
	}

	// Normalize unique vertices into [-0.5, 0.5]^2 so Bowyer-Watson orientation, circumcircle, and barycentric predicates are scale-invariant.
	n := len(verts)
	mid := vec2{x: (minX + maxX) * 0.5, y: (minY + maxY) * 0.5}
	invSpan := 1 / rawSpan
	m.mid = mid
	m.invSpan = invSpan

	// Append 3 super-triangle vertices (CCW) at indices n, n+1, n+2 in normalized unit space.
	allPts := make([]vec2, n+3)
	for i := range n {
		np := vec2{
			x: (verts[i].p.x - mid.x) * invSpan,
			y: (verts[i].p.y - mid.y) * invSpan,
		}
		verts[i].normP = np
		allPts[i] = np
	}
	allPts[n] = vec2{x: -20, y: -10}
	allPts[n+1] = vec2{x: 20, y: -10}
	allPts[n+2] = vec2{x: 0, y: 20}

	tris := []tri2{{a: n, b: n + 1, c: n + 2}}
	for vi := range n {
		p := allPts[vi]
		var bad []int
		for ti, tr := range tris {
			if pointInCircumcircle(p, allPts[tr.a], allPts[tr.b], allPts[tr.c]) {
				bad = append(bad, ti)
			}
		}
		// Boundary edges of the polygonal hole are edges appearing once among bad triangles.
		edgeCount := make(map[edge2]int, len(bad)*3)
		var orderedEdges []edge2
		addEdge := func(u, v int) {
			k := canonicalEdge(u, v)
			if edgeCount[k] == 0 {
				orderedEdges = append(orderedEdges, k)
			}
			edgeCount[k]++
		}
		for _, bi := range bad {
			tr := tris[bi]
			addEdge(tr.a, tr.b)
			addEdge(tr.b, tr.c)
			addEdge(tr.c, tr.a)
		}
		badSet := make(map[int]struct{}, len(bad))
		for _, bi := range bad {
			badSet[bi] = struct{}{}
		}
		kept := tris[:0]
		for ti, tr := range tris {
			if _, rm := badSet[ti]; !rm {
				kept = append(kept, tr)
			}
		}
		tris = kept
		for _, e := range orderedEdges {
			if edgeCount[e] != 1 {
				continue
			}
			tr := makeCCWTri(e.a, e.b, vi, allPts)
			if tr.a >= 0 {
				tris = append(tris, tr)
			}
		}
	}

	// Drop triangles referencing any super-triangle vertex.
	finalTris := make([]tri2, 0, len(tris))
	for _, tr := range tris {
		if tr.a >= n || tr.b >= n || tr.c >= n {
			continue
		}
		finalTris = append(finalTris, tr)
	}
	m.tris = finalTris

	// Convex hull edges are edges belonging to exactly one final triangle.
	hullCounts := make(map[edge2]int, len(finalTris)*3)
	var hullOrder []edge2
	addHullEdge := func(u, v int) {
		k := canonicalEdge(u, v)
		if hullCounts[k] == 0 {
			hullOrder = append(hullOrder, k)
		}
		hullCounts[k]++
	}
	for _, tr := range finalTris {
		addHullEdge(tr.a, tr.b)
		addHullEdge(tr.b, tr.c)
		addHullEdge(tr.c, tr.a)
	}
	for _, e := range hullOrder {
		if hullCounts[e] == 1 {
			m.hullEdges = append(m.hullEdges, e)
		}
	}
	return m
}

func canonicalEdge(a, b int) edge2 {
	if a > b {
		a, b = b, a
	}
	return edge2{a: a, b: b}
}

func makeCCWTri(a, b, c int, pts []vec2) tri2 {
	pa, pb, pc := pts[a], pts[b], pts[c]
	area2 := (pb.x-pa.x)*(pc.y-pa.y) - (pb.y-pa.y)*(pc.x-pa.x)
	if math.Abs(area2) <= 1e-12 {
		return tri2{a: -1}
	}
	if area2 < 0 {
		b, c = c, b
	}
	return tri2{a: a, b: b, c: c}
}

func pointInCircumcircle(p, a, b, c vec2) bool {
	ax, ay := a.x-p.x, a.y-p.y
	bx, by := b.x-p.x, b.y-p.y
	cx, cy := c.x-p.x, c.y-p.y
	det := (ax*ax+ay*ay)*(bx*cy-by*cx) -
		(bx*bx+by*by)*(ax*cy-ay*cx) +
		(cx*cx+cy*cy)*(ax*by-ay*bx)
	return det > 1e-12
}

func barycentric2(p, a, b, c vec2) (u, v, w float64, ok bool) {
	v0x, v0y := b.x-a.x, b.y-a.y
	v1x, v1y := c.x-a.x, c.y-a.y
	v2x, v2y := p.x-a.x, p.y-a.y
	denom := v0x*v1y - v1x*v0y
	if math.Abs(denom) <= 1e-12 {
		return 0, 0, 0, false
	}
	inv := 1 / denom
	v = (v2x*v1y - v1x*v2y) * inv
	w = (v0x*v2y - v2x*v0y) * inv
	u = 1 - v - w
	const eps = -1e-7
	if u < eps || v < eps || w < eps {
		return 0, 0, 0, false
	}
	if u < 0 {
		u = 0
	}
	if v < 0 {
		v = 0
	}
	if w < 0 {
		w = 0
	}
	sum := u + v + w
	if sum <= 0 {
		return 0, 0, 0, false
	}
	return u / sum, v / sum, w / sum, true
}

func (m *delaunayMesh2) assignVertexWeight(vi int, w float64, out []float64) {
	if w <= 0 || vi < 0 || vi >= len(m.verts) {
		return
	}
	samples := m.verts[vi].samples
	share := w / float64(len(samples))
	for _, si := range samples {
		out[si] += share
	}
}

func (m *delaunayMesh2) weights(x, y float64, out []float64) {
	if m == nil || len(m.verts) == 0 {
		return
	}
	if len(m.verts) == 1 {
		m.assignVertexWeight(0, 1, out)
		return
	}
	p := vec2{x: x, y: y}
	if m.collinear {
		hitEps := max(1e-12, 1e-6*m.lineSpan)
		for vi, v := range m.verts {
			if math.Hypot(p.x-v.p.x, p.y-v.p.y) <= hitEps {
				m.assignVertexWeight(vi, 1, out)
				return
			}
		}
		proj := (p.x-m.lineOrigin.x)*m.lineDir.x + (p.y-m.lineOrigin.y)*m.lineDir.y
		n := len(m.lineOrder)
		if proj <= m.lineProj[m.lineOrder[0]] {
			m.assignVertexWeight(m.lineOrder[0], 1, out)
			return
		}
		if proj >= m.lineProj[m.lineOrder[n-1]] {
			m.assignVertexWeight(m.lineOrder[n-1], 1, out)
			return
		}
		hi := sort.Search(n, func(i int) bool {
			return m.lineProj[m.lineOrder[i]] >= proj
		})
		if hi == 0 {
			m.assignVertexWeight(m.lineOrder[0], 1, out)
			return
		}
		lo := hi - 1
		p0 := m.lineProj[m.lineOrder[lo]]
		p1 := m.lineProj[m.lineOrder[hi]]
		if p1 <= p0 {
			m.assignVertexWeight(m.lineOrder[lo], 1, out)
			return
		}
		alpha := (proj - p0) / (p1 - p0)
		m.assignVertexWeight(m.lineOrder[lo], 1-alpha, out)
		m.assignVertexWeight(m.lineOrder[hi], alpha, out)
		return
	}

	np := vec2{
		x: (p.x - m.mid.x) * m.invSpan,
		y: (p.y - m.mid.y) * m.invSpan,
	}
	const hitEps = 1e-6
	for vi, v := range m.verts {
		if math.Hypot(np.x-v.normP.x, np.y-v.normP.y) <= hitEps {
			m.assignVertexWeight(vi, 1, out)
			return
		}
	}

	for _, tr := range m.tris {
		if u, v, w, ok := barycentric2(np, m.verts[tr.a].normP, m.verts[tr.b].normP, m.verts[tr.c].normP); ok {
			m.assignVertexWeight(tr.a, u, out)
			m.assignVertexWeight(tr.b, v, out)
			m.assignVertexWeight(tr.c, w, out)
			return
		}
	}

	// Outside convex hull: project continuously onto the nearest hull edge.
	if len(m.hullEdges) > 0 {
		bestDistSq := math.Inf(1)
		bestEdge := m.hullEdges[0]
		bestT := 0.0
		for _, e := range m.hullEdges {
			a, b := m.verts[e.a].normP, m.verts[e.b].normP
			abx, aby := b.x-a.x, b.y-a.y
			abLenSq := abx*abx + aby*aby
			t := 0.0
			if abLenSq > 0 {
				t = clampUnit(((np.x-a.x)*abx + (np.y-a.y)*aby) / abLenSq)
			}
			qx, qy := a.x+abx*t, a.y+aby*t
			dx, dy := np.x-qx, np.y-qy
			d2 := dx*dx + dy*dy
			if d2 < bestDistSq {
				bestDistSq = d2
				bestEdge = e
				bestT = t
			}
		}
		m.assignVertexWeight(bestEdge.a, 1-bestT, out)
		m.assignVertexWeight(bestEdge.b, bestT, out)
		return
	}

	// Defensive inverse-distance fallback if triangulation produced no hull edges.
	var sum float64
	invD := make([]float64, len(m.verts))
	for i, v := range m.verts {
		dx, dy := np.x-v.normP.x, np.y-v.normP.y
		d2 := dx*dx + dy*dy
		if d2 <= 1e-12 {
			m.assignVertexWeight(i, 1, out)
			return
		}
		invD[i] = 1 / d2
		sum += invD[i]
	}
	for i := range m.verts {
		m.assignVertexWeight(i, invD[i]/sum, out)
	}
}
