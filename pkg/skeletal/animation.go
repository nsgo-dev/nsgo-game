package skeletal

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// MaxTracks is the maximum number of concurrent animation tracks supported by a
// Skeleton (track indices 0 through MaxTracks-1).
const MaxTracks = 32

// maxEventLoopWraps caps the number of loop wrap passes fireTrackEvents emits
// in a single Update step so an extreme TimeScale on a looping clip cannot hang.
const maxEventLoopWraps = 64

// BlendMode selects how an animation track combines with lower tracks.
type BlendMode uint8

const (
	// BlendReplace interpolates from the accumulated pose toward the track's pose by Weight.
	BlendReplace BlendMode = iota
	// BlendAdditive adds (trackPose - bindPose) * Weight onto the accumulated pose.
	BlendAdditive
)

// String returns the canonical name of m ("replace" or "additive").
func (m BlendMode) String() string {
	switch m {
	case BlendReplace:
		return "replace"
	case BlendAdditive:
		return "additive"
	default:
		return fmt.Sprintf("BlendMode(%d)", m)
	}
}

// TrackConfig configures animation playback on a numbered Skeleton track.
// A zero Weight defaults to 1 (call SetTrackWeight to mute a track at 0), and
// a zero TimeScale defaults to 1 (call SetTrackTimeScale to pause a track at 0).
type TrackConfig struct {
	// Loop repeats the animation when playback reaches an endpoint.
	Loop bool
	// Weight blends this track's contribution in [0, 1]; 0 defaults to 1.
	Weight float32
	// BlendMode selects BlendReplace (default) or BlendAdditive.
	BlendMode BlendMode
	// TimeScale scales playback speed (negative plays in reverse); 0 defaults to 1.
	TimeScale float32
	// BoneMask restricts this track to the named bones; empty allows all bones.
	// When SlotMask is empty and BoneMask is non-empty, only slots attached to masked bones are affected.
	// Animation DrawOrder timelines reorder all slots regardless of BoneMask or SlotMask.
	BoneMask []string
	// SlotMask restricts this track to the named slots; empty allows all slots (filtered by BoneMask when set).
	// Animation DrawOrder timelines reorder all slots regardless of BoneMask or SlotMask.
	SlotMask []string
}

const (
	boneChTranslate uint8 = 1 << iota
	boneChRotate
	boneChScale
	boneChAll = boneChTranslate | boneChRotate | boneChScale
)

const (
	slotChAlpha uint8 = 1 << iota
	slotChColor
	slotChAttach
	slotChDeform
)

type trackState struct {
	anim      *Animation
	elapsed   time.Duration
	loop      bool
	done      bool
	timeScale float32
}

type animTrack struct {
	active           bool
	gen              uint64
	current          trackState
	outgoing         trackState
	outgoingSnapshot bool
	blending         bool
	blendElapsed     time.Duration
	blendDuration    time.Duration
	weight           float32
	blendMode        BlendMode

	hasBoneMask bool
	boneMask    []bool
	hasSlotMask bool
	slotMask    []bool

	// Outgoing track weight and masks preserved while crossfading without a snapshot.
	outgoingWeight      float32
	outgoingHasBoneMask bool
	outgoingBoneMask    []bool
	outgoingHasSlotMask bool
	outgoingSlotMask    []bool

	// Per-track crossfade snapshot buffers and per-channel effective weights
	// (allocated lazily on configure, never during Update).
	snapBones        []BoneTransform
	snapBoneCh       []uint8
	snapBoneTrW      []float32
	snapBoneRotW     []float32
	snapBoneScW      []float32
	snapAlpha        []float32
	snapColor        []rgbaColor
	snapFrame        []string
	snapHasFrame     []bool
	snapDeform       [][]float32
	snapSlotCh       []uint8
	snapSlotAlphaW   []float32
	snapSlotColorW   []float32
	snapSlotAttachW  []float32
	snapSlotDeformW  []float32
	snapDrawOrder    []int
	snapHasDrawOrder bool
	snapDrawOrderW   float32
}

func (tr *animTrack) allowsBone(bi int) bool {
	return !tr.hasBoneMask || tr.boneMask[bi]
}

func (tr *animTrack) allowsSlot(data *SkeletonData, si int) bool {
	if tr.hasSlotMask {
		return tr.slotMask[si]
	}
	if tr.hasBoneMask {
		return tr.boneMask[data.slotBone[si]]
	}
	return true
}

func (tr *animTrack) outgoingAllowsBone(bi int) bool {
	return !tr.outgoingHasBoneMask || tr.outgoingBoneMask[bi]
}

func (tr *animTrack) outgoingAllowsSlot(data *SkeletonData, si int) bool {
	if tr.outgoingHasSlotMask {
		return tr.outgoingSlotMask[si]
	}
	if tr.outgoingHasBoneMask {
		return tr.outgoingBoneMask[data.slotBone[si]]
	}
	return true
}

func (tr *animTrack) ensureMasks(nb, ns int) {
	if len(tr.boneMask) != nb {
		tr.boneMask = make([]bool, nb)
	}
	if len(tr.slotMask) != ns {
		tr.slotMask = make([]bool, ns)
	}
	if len(tr.outgoingBoneMask) != nb {
		tr.outgoingBoneMask = make([]bool, nb)
	}
	if len(tr.outgoingSlotMask) != ns {
		tr.outgoingSlotMask = make([]bool, ns)
	}
}

func (tr *animTrack) ensureSnapshot(data *SkeletonData) {
	nb := len(data.Bones)
	ns := len(data.Slots)
	if len(tr.snapBones) != nb {
		tr.snapBones = make([]BoneTransform, nb)
		tr.snapBoneCh = make([]uint8, nb)
		tr.snapBoneTrW = make([]float32, nb)
		tr.snapBoneRotW = make([]float32, nb)
		tr.snapBoneScW = make([]float32, nb)
	}
	if len(tr.snapAlpha) != ns {
		tr.snapAlpha = make([]float32, ns)
		tr.snapColor = make([]rgbaColor, ns)
		tr.snapFrame = make([]string, ns)
		tr.snapHasFrame = make([]bool, ns)
		tr.snapSlotCh = make([]uint8, ns)
		tr.snapSlotAlphaW = make([]float32, ns)
		tr.snapSlotColorW = make([]float32, ns)
		tr.snapSlotAttachW = make([]float32, ns)
		tr.snapSlotDeformW = make([]float32, ns)
		tr.snapDrawOrder = make([]int, ns)
		tr.snapDeform = make([][]float32, ns)
		for i, n := range data.slotMaxMeshFloats {
			if n > 0 {
				tr.snapDeform[i] = make([]float32, n)
			}
		}
	}
}

func (t *trackState) advance(dt time.Duration) time.Duration {
	if t.anim == nil || t.done || dt <= 0 || t.timeScale == 0 {
		return 0
	}
	scaled := scaleDuration(dt, t.timeScale)
	if scaled == 0 {
		return 0
	}
	d := t.anim.Duration
	if d <= 0 {
		t.elapsed = 0
		if !t.loop {
			t.done = true
		}
		return scaled
	}
	if scaled > 0 {
		t.elapsed += scaled
		if t.elapsed >= d {
			if t.loop {
				t.elapsed %= d
			} else {
				t.elapsed = d
				t.done = true
			}
		}
		return scaled
	}
	// Negative playback direction.
	t.elapsed += scaled
	if t.elapsed <= 0 {
		if t.loop {
			rem := t.elapsed % d
			if rem < 0 {
				rem += d
			}
			t.elapsed = rem
		} else {
			t.elapsed = 0
			t.done = true
		}
	}
	return scaled
}

func scaleDuration(dt time.Duration, scale float32) time.Duration {
	if scale == 1 {
		return dt
	}
	if scale == -1 {
		return -dt
	}
	const limit = float64(math.MaxInt64 / 2)
	f := float64(dt) * float64(scale)
	if f > limit {
		return time.Duration(math.MaxInt64 / 2)
	}
	if f < -limit {
		return -time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(math.Round(f))
}

func (s *Skeleton) validateTrackArgs(track int, anim string, cfg TrackConfig) (*Animation, float32, float32, error) {
	if s == nil {
		return nil, 0, 0, fmt.Errorf("skeletal: nil skeleton")
	}
	if track < 0 || track >= MaxTracks {
		return nil, 0, 0, fmt.Errorf("skeletal: track index %d out of range [0, %d)", track, MaxTracks)
	}
	a, err := s.lookupAnim(anim)
	if err != nil {
		return nil, 0, 0, err
	}
	if cfg.BlendMode != BlendReplace && cfg.BlendMode != BlendAdditive {
		return nil, 0, 0, fmt.Errorf("skeletal: invalid blend mode %d", cfg.BlendMode)
	}
	if !finite(cfg.Weight) || cfg.Weight < 0 || cfg.Weight > 1 {
		return nil, 0, 0, fmt.Errorf("skeletal: track weight %v out of range [0, 1]", cfg.Weight)
	}
	weight := cfg.Weight
	if weight == 0 {
		weight = 1
	}
	if !finite(cfg.TimeScale) {
		return nil, 0, 0, fmt.Errorf("skeletal: track timeScale %v is not finite", cfg.TimeScale)
	}
	timeScale := cfg.TimeScale
	if timeScale == 0 {
		timeScale = 1
	}
	for _, bName := range cfg.BoneMask {
		if _, ok := s.data.boneIndex[bName]; !ok {
			return nil, 0, 0, fmt.Errorf("skeletal: track %d boneMask references unknown bone %q", track, bName)
		}
	}
	for _, slName := range cfg.SlotMask {
		if _, ok := s.data.slotIndex[slName]; !ok {
			return nil, 0, 0, fmt.Errorf("skeletal: track %d slotMask references unknown slot %q", track, slName)
		}
	}
	return a, weight, timeScale, nil
}

func (s *Skeleton) applyTrackMasks(tr *animTrack, cfg TrackConfig) {
	tr.ensureMasks(len(s.data.Bones), len(s.data.Slots))
	if len(cfg.BoneMask) > 0 {
		clear(tr.boneMask)
		for _, bName := range cfg.BoneMask {
			tr.boneMask[s.data.boneIndex[bName]] = true
		}
		tr.hasBoneMask = true
	} else {
		tr.hasBoneMask = false
	}
	if len(cfg.SlotMask) > 0 {
		clear(tr.slotMask)
		for _, slName := range cfg.SlotMask {
			tr.slotMask[s.data.slotIndex[slName]] = true
		}
		tr.hasSlotMask = true
	} else {
		tr.hasSlotMask = false
	}
}

func initialTrackState(a *Animation, loop bool, timeScale float32) trackState {
	var elapsed time.Duration
	if timeScale < 0 && !loop {
		elapsed = a.Duration
	}
	return trackState{
		anim:      a,
		elapsed:   elapsed,
		loop:      loop,
		timeScale: timeScale,
	}
}

func (s *Skeleton) recomputeActiveTracks() {
	s.hasActiveTrack = false
	s.maxActiveTrack = -1
	for i := range s.tracks {
		if s.tracks[i].active {
			s.hasActiveTrack = true
			s.maxActiveTrack = i
		}
	}
}

// Play starts playing the named animation from time 0 on track 0, cancelling
// any active crossfade on track 0, applies the resulting pose and updates world
// transforms.
func (s *Skeleton) Play(anim string, loop bool) error {
	return s.SetTrack(0, anim, TrackConfig{Loop: loop})
}

// Crossfade smoothly blends track 0 from its current pose into the named
// animation over duration, using shortest-angle rotation blending and linear
// translation, scale, alpha, color and mesh deform blending. If duration <= 0,
// Crossfade switches immediately like Play.
func (s *Skeleton) Crossfade(anim string, duration time.Duration, loop bool) error {
	return s.CrossfadeTrack(0, anim, duration, TrackConfig{Loop: loop})
}

// Stop clears animation track 0, matching ClearTrack(0).
func (s *Skeleton) Stop() {
	s.ClearTrack(0)
}

// SetTrack starts playing anim on track (0 <= track < MaxTracks) with cfg,
// cancelling any active crossfade on that track, re-evaluates all active tracks
// in ascending index order, and updates world transforms.
func (s *Skeleton) SetTrack(track int, anim string, cfg TrackConfig) error {
	a, weight, timeScale, err := s.validateTrackArgs(track, anim, cfg)
	if err != nil {
		return err
	}
	tr := &s.tracks[track]
	tr.active = true
	tr.gen++
	tr.current = initialTrackState(a, cfg.Loop, timeScale)
	tr.outgoing = trackState{}
	tr.outgoingSnapshot = false
	tr.blending = false
	tr.blendElapsed = 0
	tr.blendDuration = 0
	tr.weight = weight
	tr.blendMode = cfg.BlendMode
	s.applyTrackMasks(tr, cfg)
	if track > s.maxActiveTrack {
		s.maxActiveTrack = track
	}
	s.hasActiveTrack = true
	s.evaluateTracks()
	s.UpdateWorldTransforms()
	return nil
}

// CrossfadeTrack smoothly crossfades track (0 <= track < MaxTracks) from its
// current state into anim over duration using cfg. If duration <= 0, it switches
// immediately like SetTrack. On an inactive higher track (or on track 0 while
// higher tracks are already active), the animation fades in smoothly from
// weight 0 to cfg.Weight over duration.
func (s *Skeleton) CrossfadeTrack(track int, anim string, duration time.Duration, cfg TrackConfig) error {
	a, weight, timeScale, err := s.validateTrackArgs(track, anim, cfg)
	if err != nil {
		return err
	}
	if duration <= 0 {
		return s.SetTrack(track, anim, cfg)
	}

	tr := &s.tracks[track]
	tr.ensureMasks(len(s.data.Bones), len(s.data.Slots))
	if tr.blending {
		// Snapshot this track's current blended pose and effective per-channel weights
		// so interrupting a crossfade (even with a new mask or weight) never pops.
		s.snapshotTrackBlend(tr)
		tr.outgoing = trackState{}
		tr.outgoingSnapshot = true
	} else if tr.active && tr.current.anim != nil {
		tr.outgoing = tr.current
		tr.outgoingWeight = tr.weight
		tr.outgoingHasBoneMask = tr.hasBoneMask
		if tr.hasBoneMask {
			copy(tr.outgoingBoneMask, tr.boneMask)
		}
		tr.outgoingHasSlotMask = tr.hasSlotMask
		if tr.hasSlotMask {
			copy(tr.outgoingSlotMask, tr.slotMask)
		}
		tr.outgoingSnapshot = false
	} else if track == 0 && !s.hasActiveTrack {
		// Track 0 had no animation playing and no higher track is active:
		// blend out of the current pose (bind pose or manual SetLocalBone).
		tr.ensureSnapshot(s.data)
		copy(tr.snapBones, s.localBones)
		for i := range tr.snapBoneCh {
			tr.snapBoneCh[i] = boneChAll
			tr.snapBoneTrW[i] = 1
			tr.snapBoneRotW[i] = 1
			tr.snapBoneScW[i] = 1
		}
		copy(tr.snapAlpha, s.slotAlpha)
		copy(tr.snapColor, s.slotColor)
		copy(tr.snapFrame, s.slotAnimFrame)
		copy(tr.snapHasFrame, s.slotAnimHasFrame)
		copyDeform(tr.snapDeform, s.slotDeform)
		for i := range tr.snapSlotCh {
			ch := slotChAlpha | slotChColor
			tr.snapSlotAlphaW[i] = 1
			tr.snapSlotColorW[i] = 1
			if s.slotAnimHasFrame[i] {
				ch |= slotChAttach
				tr.snapSlotAttachW[i] = 1
			} else {
				tr.snapSlotAttachW[i] = 0
			}
			if s.slotHasDeform[i] {
				ch |= slotChDeform
				tr.snapSlotDeformW[i] = 1
			} else {
				tr.snapSlotDeformW[i] = 0
			}
			tr.snapSlotCh[i] = ch
		}
		copy(tr.snapDrawOrder, s.drawOrder)
		tr.snapHasDrawOrder = true
		tr.snapDrawOrderW = 1
		tr.outgoing = trackState{}
		tr.outgoingSnapshot = true
	} else {
		// Inactive higher track (or track 0 while higher tracks are active):
		// fade in smoothly from empty outgoing state without capturing higher tracks.
		tr.outgoing = trackState{}
		tr.outgoingWeight = 0
		tr.outgoingHasBoneMask = false
		tr.outgoingHasSlotMask = false
		tr.outgoingSnapshot = false
	}

	tr.active = true
	tr.gen++
	tr.current = initialTrackState(a, cfg.Loop, timeScale)
	tr.blending = true
	tr.blendElapsed = 0
	tr.blendDuration = duration
	tr.weight = weight
	tr.blendMode = cfg.BlendMode
	s.applyTrackMasks(tr, cfg)
	if track > s.maxActiveTrack {
		s.maxActiveTrack = track
	}
	s.hasActiveTrack = true
	s.evaluateTracks()
	s.UpdateWorldTransforms()
	return nil
}

// ClearTrack stops and clears track, re-evaluates any remaining active tracks
// (or restores bind pose if no tracks remain active), and updates world
// transforms. Out-of-range or inactive tracks are ignored.
func (s *Skeleton) ClearTrack(track int) {
	if s == nil || s.data == nil || track < 0 || track >= MaxTracks {
		return
	}
	tr := &s.tracks[track]
	if !tr.active {
		return
	}
	tr.active = false
	tr.gen++
	tr.current = trackState{}
	tr.outgoing = trackState{}
	tr.outgoingSnapshot = false
	tr.blending = false
	tr.blendElapsed = 0
	tr.blendDuration = 0
	tr.weight = 0
	tr.outgoingWeight = 0
	tr.hasBoneMask = false
	tr.hasSlotMask = false
	tr.outgoingHasBoneMask = false
	tr.outgoingHasSlotMask = false
	s.recomputeActiveTracks()
	if s.hasActiveTrack {
		s.evaluateTracks()
	} else {
		s.resetPoseToBind(s.localBones, s.slotAlpha, s.slotColor, s.slotAnimFrame, s.slotAnimHasFrame, s.slotDeform, s.slotHasDeform, s.drawOrder)
	}
	s.UpdateWorldTransforms()
}

// SetTrackWeight updates the blend weight in [0, 1] of track. Setting weight to
// 0 mutes the track without clearing it. Inactive tracks accept valid weights as
// a no-op.
func (s *Skeleton) SetTrackWeight(track int, weight float32) error {
	if track < 0 || track >= MaxTracks {
		return fmt.Errorf("skeletal: track index %d out of range [0, %d)", track, MaxTracks)
	}
	if !finite(weight) || weight < 0 || weight > 1 {
		return fmt.Errorf("skeletal: track weight %v out of range [0, 1]", weight)
	}
	if s == nil || s.data == nil || !s.tracks[track].active {
		return nil
	}
	s.tracks[track].weight = weight
	s.evaluateTracks()
	s.UpdateWorldTransforms()
	return nil
}

// SetTrackTimeScale updates the playback speed multiplier of track. A scale of
// 0 pauses playback; negative scales play in reverse. Inactive tracks accept
// finite scales as a no-op.
func (s *Skeleton) SetTrackTimeScale(track int, scale float32) error {
	if track < 0 || track >= MaxTracks {
		return fmt.Errorf("skeletal: track index %d out of range [0, %d)", track, MaxTracks)
	}
	if !finite(scale) {
		return fmt.Errorf("skeletal: track timeScale %v is not finite", scale)
	}
	if s == nil || s.data == nil || !s.tracks[track].active {
		return nil
	}
	tr := &s.tracks[track]
	tr.current.timeScale = scale
	if tr.current.anim != nil && !tr.current.loop {
		if scale < 0 && tr.current.elapsed > 0 {
			tr.current.done = false
		} else if scale > 0 && tr.current.elapsed < tr.current.anim.Duration {
			tr.current.done = false
		}
	}
	return nil
}

// TrackAnimation returns the name of the active (or incoming) animation on
// track, or empty when track is inactive or out of range.
func (s *Skeleton) TrackAnimation(track int) string {
	if s == nil || track < 0 || track >= MaxTracks {
		return ""
	}
	tr := &s.tracks[track]
	if !tr.active || tr.current.anim == nil {
		return ""
	}
	return tr.current.anim.Name
}

// TrackDone reports whether track's non-looping animation has reached its end.
func (s *Skeleton) TrackDone(track int) bool {
	if s == nil || track < 0 || track >= MaxTracks {
		return false
	}
	tr := &s.tracks[track]
	return tr.active && tr.current.anim != nil && tr.current.done
}

// TrackBlending reports whether track is currently crossfading.
func (s *Skeleton) TrackBlending(track int) bool {
	if s == nil || track < 0 || track >= MaxTracks {
		return false
	}
	return s.tracks[track].active && s.tracks[track].blending
}

// TrackWeight returns the current blend weight of track, or 0 when inactive or
// out of range.
func (s *Skeleton) TrackWeight(track int) float32 {
	if s == nil || track < 0 || track >= MaxTracks || !s.tracks[track].active {
		return 0
	}
	return s.tracks[track].weight
}

type pendingTrackEvents struct {
	trackIdx int
	gen      uint64
	anim     *Animation
	loop     bool
	from     time.Duration
	scaledDt time.Duration
}

// Update advances all active animation tracks (and any ongoing crossfades) by
// dt, fires animation events deterministically in ascending track order, mixes
// the active tracks into the local pose, and updates every bone's world
// transform. Call it from a gameloop.Loop's fixed-step Update callback for
// deterministic playback.
func (s *Skeleton) Update(dt time.Duration) {
	if s.data == nil {
		return
	}
	if !s.hasActiveTrack {
		s.updateWorldTransforms(dt)
		return
	}

	var pending [MaxTracks]pendingTrackEvents
	nPending := 0

	if dt > 0 {
		for k := 0; k <= s.maxActiveTrack; k++ {
			tr := &s.tracks[k]
			if !tr.active {
				continue
			}
			from, wasDone := tr.current.elapsed, tr.current.done
			scaledDt := tr.current.advance(dt)
			if !wasDone && scaledDt != 0 && (s.OnEvent != nil || s.OnEventData != nil) && tr.current.anim != nil && len(tr.current.anim.Events) > 0 {
				pending[nPending] = pendingTrackEvents{
					trackIdx: k,
					gen:      tr.gen,
					anim:     tr.current.anim,
					loop:     tr.current.loop,
					from:     from,
					scaledDt: scaledDt,
				}
				nPending++
			}
			if tr.blending {
				if !tr.outgoingSnapshot {
					tr.outgoing.advance(dt)
				}
				tr.blendElapsed += dt
				if tr.blendElapsed >= tr.blendDuration {
					tr.blending = false
					tr.outgoing = trackState{}
					tr.outgoingSnapshot = false
					tr.blendElapsed = 0
					tr.blendDuration = 0
				}
			}
		}
		for i := range nPending {
			s.fireTrackEvents(pending[i])
		}
	}

	if s.hasActiveTrack {
		s.evaluateTracks()
	}
	s.updateWorldTransforms(dt)
}

// Animation returns the name of the active (or incoming) animation on track 0,
// or empty when no animation is playing on track 0.
func (s *Skeleton) Animation() string {
	return s.TrackAnimation(0)
}

// Done reports whether track 0's non-looping animation has reached its end.
func (s *Skeleton) Done() bool {
	return s.TrackDone(0)
}

// Blending reports whether track 0 is currently crossfading.
func (s *Skeleton) Blending() bool {
	return s.TrackBlending(0)
}

func (s *Skeleton) lookupAnim(name string) (*Animation, error) {
	if s.data == nil {
		return nil, fmt.Errorf("skeletal: unknown animation %q", name)
	}
	a, ok := s.data.Animations[name]
	if !ok || a == nil {
		return nil, fmt.Errorf("skeletal: unknown animation %q", name)
	}
	return a, nil
}

func (s *Skeleton) evaluateTracks() {
	s.resetPoseToBind(s.localBones, s.slotAlpha, s.slotColor, s.slotAnimFrame, s.slotAnimHasFrame, s.slotDeform, s.slotHasDeform, s.drawOrder)
	for k := 0; k <= s.maxActiveTrack; k++ {
		tr := &s.tracks[k]
		if !tr.active {
			continue
		}
		if tr.blending {
			cf := float32(tr.blendElapsed) / float32(tr.blendDuration)
			s.applyTrackBlend(tr, cf)
		} else if tr.weight > 0 {
			s.applyTrackDirect(tr)
		}
	}
}

func (s *Skeleton) applyTrackDirect(tr *animTrack) {
	a := tr.current.anim
	if a == nil {
		return
	}
	t := tr.current.elapsed
	w := tr.weight
	additive := tr.blendMode == BlendAdditive

	for _, bt := range a.boneTimelines {
		bi := bt.boneIdx
		if !tr.allowsBone(bi) {
			continue
		}
		bind := s.data.Bones[bi]
		if len(bt.tl.Translate) > 0 {
			dx, dy := sampleVec2(bt.tl.Translate, t)
			if additive {
				s.localBones[bi].X += dx * w
				s.localBones[bi].Y += dy * w
			} else if w == 1 {
				s.localBones[bi].X = bind.X + dx
				s.localBones[bi].Y = bind.Y + dy
			} else {
				s.localBones[bi].X = lerp(s.localBones[bi].X, bind.X+dx, w)
				s.localBones[bi].Y = lerp(s.localBones[bi].Y, bind.Y+dy, w)
			}
		}
		if len(bt.tl.Rotate) > 0 {
			da := sampleAngle(bt.tl.Rotate, t)
			if additive {
				s.localBones[bi].Rotation += da * w
			} else if w == 1 {
				s.localBones[bi].Rotation = bind.Rotation + da
			} else {
				s.localBones[bi].Rotation = lerpAngle(s.localBones[bi].Rotation, bind.Rotation+da, w)
			}
		}
		if len(bt.tl.Scale) > 0 {
			sx, sy := sampleVec2(bt.tl.Scale, t)
			tsx, tsy := bind.ScaleX*sx, bind.ScaleY*sy
			if additive {
				s.localBones[bi].ScaleX += (tsx - bind.ScaleX) * w
				s.localBones[bi].ScaleY += (tsy - bind.ScaleY) * w
			} else if w == 1 {
				s.localBones[bi].ScaleX = tsx
				s.localBones[bi].ScaleY = tsy
			} else {
				s.localBones[bi].ScaleX = lerp(s.localBones[bi].ScaleX, tsx, w)
				s.localBones[bi].ScaleY = lerp(s.localBones[bi].ScaleY, tsy, w)
			}
		}
	}

	for _, st := range a.slotTimelines {
		si := st.slotIdx
		if !tr.allowsSlot(s.data, si) {
			continue
		}
		if len(st.tl.Alpha) > 0 {
			ta := min(max(sampleFloat(st.tl.Alpha, t), 0), 1)
			if additive {
				s.slotAlpha[si] = clamp01(s.slotAlpha[si] + (ta-s.data.Slots[si].Alpha)*w)
			} else if w == 1 {
				s.slotAlpha[si] = ta
			} else {
				s.slotAlpha[si] = lerp(s.slotAlpha[si], ta, w)
			}
		}
		if len(st.tl.Color) > 0 {
			tc := sampleColor(st.tl.Color, t)
			if additive {
				s.slotColor[si] = addRGBA(s.slotColor[si], s.data.slotBindColor[si], tc, w)
			} else if w == 1 {
				s.slotColor[si] = tc
			} else {
				s.slotColor[si] = lerpRGBA(s.slotColor[si], tc, w)
			}
		}
		if len(st.tl.Attachment) > 0 && !additive && w >= 0.5 {
			if f, ok := sampleAttachment(st.tl.Attachment, t); ok {
				s.slotAnimFrame[si] = f
				s.slotAnimHasFrame[si] = true
			}
		}
		if len(st.tl.Deform) > 0 && len(s.slotDeform[si]) > 0 {
			sampleDeform(s.toDeform[si], st.tl.Deform, t)
			dst := s.slotDeform[si]
			src := s.toDeform[si]
			if additive {
				for j := range dst {
					dst[j] += src[j] * w
				}
			} else if w == 1 {
				copy(dst, src)
			} else {
				for j := range dst {
					dst[j] = lerp(dst[j], src[j], w)
				}
			}
			s.slotHasDeform[si] = true
		}
	}

	if len(a.drawOrderCompiled) > 0 && !additive && w >= 0.5 {
		if order, ok := sampleDrawOrder(a.DrawOrder, a.drawOrderCompiled, t); ok {
			copy(s.drawOrder, order)
		}
	}
}

func (s *Skeleton) sampleTrackInto(
	ts trackState,
	bones []BoneTransform,
	boneCh []uint8,
	alpha []float32,
	color []rgbaColor,
	frames []string,
	hasFrame []bool,
	deform [][]float32,
	slotCh []uint8,
	drawOrder []int,
) (hasDrawOrder bool) {
	clear(boneCh)
	clear(slotCh)
	clear(hasFrame)
	if ts.anim == nil {
		return false
	}
	t := ts.elapsed
	for _, bt := range ts.anim.boneTimelines {
		bi := bt.boneIdx
		bind := s.data.Bones[bi]
		var ch uint8
		if len(bt.tl.Translate) > 0 {
			dx, dy := sampleVec2(bt.tl.Translate, t)
			bones[bi].X = bind.X + dx
			bones[bi].Y = bind.Y + dy
			ch |= boneChTranslate
		}
		if len(bt.tl.Rotate) > 0 {
			bones[bi].Rotation = bind.Rotation + sampleAngle(bt.tl.Rotate, t)
			ch |= boneChRotate
		}
		if len(bt.tl.Scale) > 0 {
			sx, sy := sampleVec2(bt.tl.Scale, t)
			bones[bi].ScaleX = bind.ScaleX * sx
			bones[bi].ScaleY = bind.ScaleY * sy
			ch |= boneChScale
		}
		boneCh[bi] = ch
	}
	for _, st := range ts.anim.slotTimelines {
		si := st.slotIdx
		var ch uint8
		if len(st.tl.Alpha) > 0 {
			alpha[si] = min(max(sampleFloat(st.tl.Alpha, t), 0), 1)
			ch |= slotChAlpha
		}
		if len(st.tl.Color) > 0 {
			color[si] = sampleColor(st.tl.Color, t)
			ch |= slotChColor
		}
		if len(st.tl.Attachment) > 0 {
			if f, ok := sampleAttachment(st.tl.Attachment, t); ok {
				frames[si] = f
				hasFrame[si] = true
				ch |= slotChAttach
			}
		}
		if len(st.tl.Deform) > 0 && len(deform[si]) > 0 {
			sampleDeform(deform[si], st.tl.Deform, t)
			ch |= slotChDeform
		}
		slotCh[si] = ch
	}
	if len(ts.anim.drawOrderCompiled) > 0 {
		if order, ok := sampleDrawOrder(ts.anim.DrawOrder, ts.anim.drawOrderCompiled, t); ok {
			copy(drawOrder, order)
			return true
		}
	}
	return false
}

func weightedBlendScalar(fromVal, toVal, wF, wT, ew float32) float32 {
	if wF <= 0 {
		return toVal
	}
	if wT <= 0 {
		return fromVal
	}
	return lerp(fromVal, toVal, wT/ew)
}

func weightedBlendAngle(fromVal, toVal, wF, wT, ew float32) float32 {
	if wF <= 0 {
		return toVal
	}
	if wT <= 0 {
		return fromVal
	}
	return lerpAngle(fromVal, toVal, wT/ew)
}

func weightedBlendRGBA(fromVal, toVal rgbaColor, wF, wT, ew float32) rgbaColor {
	if wF <= 0 {
		return toVal
	}
	if wT <= 0 {
		return fromVal
	}
	return lerpRGBA(fromVal, toVal, wT/ew)
}

func (s *Skeleton) snapshotTrackBlend(tr *animTrack) {
	tr.ensureSnapshot(s.data)
	cf := float32(tr.blendElapsed) / float32(tr.blendDuration)
	oneMinusCF := 1 - cf
	additive := tr.blendMode == BlendAdditive

	var (
		fromBones        []BoneTransform
		fromBoneCh       []uint8
		fromAlpha        []float32
		fromColor        []rgbaColor
		fromFrame        []string
		fromHasFrame     []bool
		fromDeform       [][]float32
		fromSlotCh       []uint8
		fromDrawOrder    []int
		fromHasDrawOrder bool
	)
	if tr.outgoingSnapshot {
		fromBones = tr.snapBones
		fromBoneCh = tr.snapBoneCh
		fromAlpha = tr.snapAlpha
		fromColor = tr.snapColor
		fromFrame = tr.snapFrame
		fromHasFrame = tr.snapHasFrame
		fromDeform = tr.snapDeform
		fromSlotCh = tr.snapSlotCh
		fromDrawOrder = tr.snapDrawOrder
		fromHasDrawOrder = tr.snapHasDrawOrder
	} else {
		fromHasDrawOrder = s.sampleTrackInto(
			tr.outgoing,
			s.fromBones, s.fromBoneCh,
			s.fromAlpha, s.fromColor,
			s.fromFrame, s.fromHasFrame,
			s.fromDeform, s.fromSlotCh,
			s.fromDrawOrder,
		)
		fromBones = s.fromBones
		fromBoneCh = s.fromBoneCh
		fromAlpha = s.fromAlpha
		fromColor = s.fromColor
		fromFrame = s.fromFrame
		fromHasFrame = s.fromHasFrame
		fromDeform = s.fromDeform
		fromSlotCh = s.fromSlotCh
		fromDrawOrder = s.fromDrawOrder
	}

	toHasDrawOrder := s.sampleTrackInto(
		tr.current,
		s.toBones, s.toBoneCh,
		s.toAlpha, s.toColor,
		s.toFrame, s.toHasFrame,
		s.toDeform, s.toSlotCh,
		s.toDrawOrder,
	)

	wToTrack := tr.weight
	wFromTrack := tr.outgoingWeight

	for bi, bind := range s.data.Bones {
		fromAllowed := tr.outgoingSnapshot || tr.outgoingAllowsBone(bi)
		toAllowed := tr.allowsBone(bi)
		fc, tc := fromBoneCh[bi], s.toBoneCh[bi]
		var outCh uint8

		// Translate.
		var wF, wT float32
		if fromAllowed && fc&boneChTranslate != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapBoneTrW[bi] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&boneChTranslate != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			tr.snapBones[bi].X = weightedBlendScalar(fromBones[bi].X, s.toBones[bi].X, wF, wT, ew)
			tr.snapBones[bi].Y = weightedBlendScalar(fromBones[bi].Y, s.toBones[bi].Y, wF, wT, ew)
			tr.snapBoneTrW[bi] = ew
			outCh |= boneChTranslate
		} else {
			tr.snapBoneTrW[bi] = 0
		}

		// Rotate.
		wF, wT = 0, 0
		if fromAllowed && fc&boneChRotate != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapBoneRotW[bi] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&boneChRotate != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			if additive {
				var delta float32
				if wF > 0 {
					delta += (fromBones[bi].Rotation - bind.Rotation) * wF
				}
				if wT > 0 {
					delta += (s.toBones[bi].Rotation - bind.Rotation) * wT
				}
				tr.snapBones[bi].Rotation = bind.Rotation + delta/ew
			} else {
				tr.snapBones[bi].Rotation = weightedBlendAngle(fromBones[bi].Rotation, s.toBones[bi].Rotation, wF, wT, ew)
			}
			tr.snapBoneRotW[bi] = ew
			outCh |= boneChRotate
		} else {
			tr.snapBoneRotW[bi] = 0
		}

		// Scale.
		wF, wT = 0, 0
		if fromAllowed && fc&boneChScale != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapBoneScW[bi] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&boneChScale != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			tr.snapBones[bi].ScaleX = weightedBlendScalar(fromBones[bi].ScaleX, s.toBones[bi].ScaleX, wF, wT, ew)
			tr.snapBones[bi].ScaleY = weightedBlendScalar(fromBones[bi].ScaleY, s.toBones[bi].ScaleY, wF, wT, ew)
			tr.snapBoneScW[bi] = ew
			outCh |= boneChScale
		} else {
			tr.snapBoneScW[bi] = 0
		}

		tr.snapBoneCh[bi] = outCh
	}

	for si := range s.data.Slots {
		fromAllowed := tr.outgoingSnapshot || tr.outgoingAllowsSlot(s.data, si)
		toAllowed := tr.allowsSlot(s.data, si)
		fc, tc := fromSlotCh[si], s.toSlotCh[si]
		var outCh uint8

		// Alpha.
		var wF, wT float32
		if fromAllowed && fc&slotChAlpha != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapSlotAlphaW[si] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&slotChAlpha != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			tr.snapAlpha[si] = weightedBlendScalar(fromAlpha[si], s.toAlpha[si], wF, wT, ew)
			tr.snapSlotAlphaW[si] = ew
			outCh |= slotChAlpha
		} else {
			tr.snapSlotAlphaW[si] = 0
		}

		// Color.
		wF, wT = 0, 0
		if fromAllowed && fc&slotChColor != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapSlotColorW[si] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&slotChColor != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			tr.snapColor[si] = weightedBlendRGBA(fromColor[si], s.toColor[si], wF, wT, ew)
			tr.snapSlotColorW[si] = ew
			outCh |= slotChColor
		} else {
			tr.snapSlotColorW[si] = 0
		}

		// Attachment.
		wF, wT = 0, 0
		if fromAllowed && fc&slotChAttach != 0 && fromHasFrame[si] {
			if tr.outgoingSnapshot {
				wF = tr.snapSlotAttachW[si] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&slotChAttach != 0 && s.toHasFrame[si] {
			wT = wToTrack * cf
		}
		if wT >= wF && wT > 0 {
			tr.snapFrame[si] = s.toFrame[si]
			tr.snapHasFrame[si] = true
			tr.snapSlotAttachW[si] = wT
			outCh |= slotChAttach
		} else if wF > 0 {
			tr.snapFrame[si] = fromFrame[si]
			tr.snapHasFrame[si] = true
			tr.snapSlotAttachW[si] = wF
			outCh |= slotChAttach
		} else {
			tr.snapFrame[si] = ""
			tr.snapHasFrame[si] = false
			tr.snapSlotAttachW[si] = 0
		}

		// Deform.
		wF, wT = 0, 0
		if len(tr.snapDeform[si]) > 0 {
			if fromAllowed && fc&slotChDeform != 0 {
				if tr.outgoingSnapshot {
					wF = tr.snapSlotDeformW[si] * oneMinusCF
				} else {
					wF = wFromTrack * oneMinusCF
				}
			}
			if toAllowed && tc&slotChDeform != 0 {
				wT = wToTrack * cf
			}
		}
		if ew := wF + wT; ew > 0 {
			dst := tr.snapDeform[si]
			from := fromDeform[si]
			to := s.toDeform[si]
			for j := range dst {
				dst[j] = weightedBlendScalar(from[j], to[j], wF, wT, ew)
			}
			tr.snapSlotDeformW[si] = ew
			outCh |= slotChDeform
		} else {
			tr.snapSlotDeformW[si] = 0
		}

		tr.snapSlotCh[si] = outCh
	}

	// DrawOrder.
	var dwF, dwT float32
	if fromHasDrawOrder {
		if tr.outgoingSnapshot {
			dwF = tr.snapDrawOrderW * oneMinusCF
		} else {
			dwF = wFromTrack * oneMinusCF
		}
	}
	if toHasDrawOrder {
		dwT = wToTrack * cf
	}
	if dwT >= dwF && dwT > 0 {
		copy(tr.snapDrawOrder, s.toDrawOrder)
		tr.snapHasDrawOrder = true
		tr.snapDrawOrderW = dwT
	} else if dwF > 0 {
		copy(tr.snapDrawOrder, fromDrawOrder)
		tr.snapHasDrawOrder = true
		tr.snapDrawOrderW = dwF
	} else {
		tr.snapHasDrawOrder = false
		tr.snapDrawOrderW = 0
	}
}

func (s *Skeleton) applyTrackBlend(tr *animTrack, cf float32) {
	oneMinusCF := 1 - cf
	var (
		fromBones        []BoneTransform
		fromBoneCh       []uint8
		fromAlpha        []float32
		fromColor        []rgbaColor
		fromFrame        []string
		fromHasFrame     []bool
		fromDeform       [][]float32
		fromSlotCh       []uint8
		fromDrawOrder    []int
		fromHasDrawOrder bool
	)
	if tr.outgoingSnapshot {
		fromBones = tr.snapBones
		fromBoneCh = tr.snapBoneCh
		fromAlpha = tr.snapAlpha
		fromColor = tr.snapColor
		fromFrame = tr.snapFrame
		fromHasFrame = tr.snapHasFrame
		fromDeform = tr.snapDeform
		fromSlotCh = tr.snapSlotCh
		fromDrawOrder = tr.snapDrawOrder
		fromHasDrawOrder = tr.snapHasDrawOrder
	} else {
		fromHasDrawOrder = s.sampleTrackInto(
			tr.outgoing,
			s.fromBones, s.fromBoneCh,
			s.fromAlpha, s.fromColor,
			s.fromFrame, s.fromHasFrame,
			s.fromDeform, s.fromSlotCh,
			s.fromDrawOrder,
		)
		fromBones = s.fromBones
		fromBoneCh = s.fromBoneCh
		fromAlpha = s.fromAlpha
		fromColor = s.fromColor
		fromFrame = s.fromFrame
		fromHasFrame = s.fromHasFrame
		fromDeform = s.fromDeform
		fromSlotCh = s.fromSlotCh
		fromDrawOrder = s.fromDrawOrder
	}

	toHasDrawOrder := s.sampleTrackInto(
		tr.current,
		s.toBones, s.toBoneCh,
		s.toAlpha, s.toColor,
		s.toFrame, s.toHasFrame,
		s.toDeform, s.toSlotCh,
		s.toDrawOrder,
	)

	wToTrack := tr.weight
	wFromTrack := tr.outgoingWeight
	additive := tr.blendMode == BlendAdditive

	for bi, bind := range s.data.Bones {
		fromAllowed := tr.outgoingSnapshot || tr.outgoingAllowsBone(bi)
		toAllowed := tr.allowsBone(bi)
		if !fromAllowed && !toAllowed {
			continue
		}
		fc, tc := fromBoneCh[bi], s.toBoneCh[bi]
		if fc|tc == 0 {
			continue
		}

		// Translate channel.
		var wF, wT float32
		if fromAllowed && fc&boneChTranslate != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapBoneTrW[bi] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&boneChTranslate != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			if additive {
				if wF > 0 {
					s.localBones[bi].X += (fromBones[bi].X - bind.X) * wF
					s.localBones[bi].Y += (fromBones[bi].Y - bind.Y) * wF
				}
				if wT > 0 {
					s.localBones[bi].X += (s.toBones[bi].X - bind.X) * wT
					s.localBones[bi].Y += (s.toBones[bi].Y - bind.Y) * wT
				}
			} else {
				tx := weightedBlendScalar(fromBones[bi].X, s.toBones[bi].X, wF, wT, ew)
				ty := weightedBlendScalar(fromBones[bi].Y, s.toBones[bi].Y, wF, wT, ew)
				s.localBones[bi].X = lerp(s.localBones[bi].X, tx, ew)
				s.localBones[bi].Y = lerp(s.localBones[bi].Y, ty, ew)
			}
		}

		// Rotate channel.
		wF, wT = 0, 0
		if fromAllowed && fc&boneChRotate != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapBoneRotW[bi] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&boneChRotate != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			if additive {
				if wF > 0 {
					s.localBones[bi].Rotation += (fromBones[bi].Rotation - bind.Rotation) * wF
				}
				if wT > 0 {
					s.localBones[bi].Rotation += (s.toBones[bi].Rotation - bind.Rotation) * wT
				}
			} else {
				trot := weightedBlendAngle(fromBones[bi].Rotation, s.toBones[bi].Rotation, wF, wT, ew)
				s.localBones[bi].Rotation = lerpAngle(s.localBones[bi].Rotation, trot, ew)
			}
		}

		// Scale channel.
		wF, wT = 0, 0
		if fromAllowed && fc&boneChScale != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapBoneScW[bi] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&boneChScale != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			if additive {
				if wF > 0 {
					s.localBones[bi].ScaleX += (fromBones[bi].ScaleX - bind.ScaleX) * wF
					s.localBones[bi].ScaleY += (fromBones[bi].ScaleY - bind.ScaleY) * wF
				}
				if wT > 0 {
					s.localBones[bi].ScaleX += (s.toBones[bi].ScaleX - bind.ScaleX) * wT
					s.localBones[bi].ScaleY += (s.toBones[bi].ScaleY - bind.ScaleY) * wT
				}
			} else {
				tsx := weightedBlendScalar(fromBones[bi].ScaleX, s.toBones[bi].ScaleX, wF, wT, ew)
				tsy := weightedBlendScalar(fromBones[bi].ScaleY, s.toBones[bi].ScaleY, wF, wT, ew)
				s.localBones[bi].ScaleX = lerp(s.localBones[bi].ScaleX, tsx, ew)
				s.localBones[bi].ScaleY = lerp(s.localBones[bi].ScaleY, tsy, ew)
			}
		}
	}

	for si, sl := range s.data.Slots {
		fromAllowed := tr.outgoingSnapshot || tr.outgoingAllowsSlot(s.data, si)
		toAllowed := tr.allowsSlot(s.data, si)
		if !fromAllowed && !toAllowed {
			continue
		}
		fc, tc := fromSlotCh[si], s.toSlotCh[si]
		if fc|tc == 0 {
			continue
		}

		// Alpha channel.
		var wF, wT float32
		if fromAllowed && fc&slotChAlpha != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapSlotAlphaW[si] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&slotChAlpha != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			if additive {
				var da float32
				if wF > 0 {
					da += (fromAlpha[si] - sl.Alpha) * wF
				}
				if wT > 0 {
					da += (s.toAlpha[si] - sl.Alpha) * wT
				}
				s.slotAlpha[si] = clamp01(s.slotAlpha[si] + da)
			} else {
				ta := weightedBlendScalar(fromAlpha[si], s.toAlpha[si], wF, wT, ew)
				s.slotAlpha[si] = lerp(s.slotAlpha[si], ta, ew)
			}
		}

		// Color channel.
		wF, wT = 0, 0
		if fromAllowed && fc&slotChColor != 0 {
			if tr.outgoingSnapshot {
				wF = tr.snapSlotColorW[si] * oneMinusCF
			} else {
				wF = wFromTrack * oneMinusCF
			}
		}
		if toAllowed && tc&slotChColor != 0 {
			wT = wToTrack * cf
		}
		if ew := wF + wT; ew > 0 {
			if additive {
				bindC := s.data.slotBindColor[si]
				cur := s.slotColor[si]
				if wF > 0 {
					fc := fromColor[si]
					cur.r += (fc.r - bindC.r) * wF
					cur.g += (fc.g - bindC.g) * wF
					cur.b += (fc.b - bindC.b) * wF
					cur.a += (fc.a - bindC.a) * wF
				}
				if wT > 0 {
					tc := s.toColor[si]
					cur.r += (tc.r - bindC.r) * wT
					cur.g += (tc.g - bindC.g) * wT
					cur.b += (tc.b - bindC.b) * wT
					cur.a += (tc.a - bindC.a) * wT
				}
				s.slotColor[si] = rgbaColor{r: clamp01(cur.r), g: clamp01(cur.g), b: clamp01(cur.b), a: clamp01(cur.a)}
			} else {
				tcol := weightedBlendRGBA(fromColor[si], s.toColor[si], wF, wT, ew)
				s.slotColor[si] = lerpRGBA(s.slotColor[si], tcol, ew)
			}
		}

		// Attachment channel.
		if !additive && (fc|tc)&slotChAttach != 0 {
			wF, wT = 0, 0
			if fromAllowed && fc&slotChAttach != 0 && fromHasFrame[si] {
				if tr.outgoingSnapshot {
					wF = tr.snapSlotAttachW[si] * oneMinusCF
				} else {
					wF = wFromTrack * oneMinusCF
				}
			}
			if toAllowed && tc&slotChAttach != 0 && s.toHasFrame[si] {
				wT = wToTrack * cf
			}
			if wT >= wF {
				if wT >= 0.5 {
					s.slotAnimFrame[si] = s.toFrame[si]
					s.slotAnimHasFrame[si] = true
				}
			} else if wF >= 0.5 {
				s.slotAnimFrame[si] = fromFrame[si]
				s.slotAnimHasFrame[si] = true
			}
		}

		// Deform channel.
		wF, wT = 0, 0
		if len(s.slotDeform[si]) > 0 {
			if fromAllowed && fc&slotChDeform != 0 {
				if tr.outgoingSnapshot {
					wF = tr.snapSlotDeformW[si] * oneMinusCF
				} else {
					wF = wFromTrack * oneMinusCF
				}
			}
			if toAllowed && tc&slotChDeform != 0 {
				wT = wToTrack * cf
			}
		}
		if ew := wF + wT; ew > 0 {
			dst := s.slotDeform[si]
			from := fromDeform[si]
			to := s.toDeform[si]
			if additive {
				for j := range dst {
					if wF > 0 {
						dst[j] += from[j] * wF
					}
					if wT > 0 {
						dst[j] += to[j] * wT
					}
				}
			} else {
				for j := range dst {
					v := weightedBlendScalar(from[j], to[j], wF, wT, ew)
					dst[j] = lerp(dst[j], v, ew)
				}
			}
			s.slotHasDeform[si] = true
		}
	}

	if !additive {
		var dwF, dwT float32
		if fromHasDrawOrder {
			if tr.outgoingSnapshot {
				dwF = tr.snapDrawOrderW * oneMinusCF
			} else {
				dwF = wFromTrack * oneMinusCF
			}
		}
		if toHasDrawOrder {
			dwT = wToTrack * cf
		}
		if dwT >= dwF {
			if dwT >= 0.5 {
				copy(s.drawOrder, s.toDrawOrder)
			}
		} else if dwF >= 0.5 {
			copy(s.drawOrder, fromDrawOrder)
		}
	}
}

func copyDeform(dst, src [][]float32) {
	for i := range dst {
		if len(dst[i]) > 0 {
			copy(dst[i], src[i])
		}
	}
}

func sampleDeform(dst []float32, keys []DeformKeyframe, t time.Duration) {
	n := len(keys)
	if n == 0 || len(dst) == 0 {
		return
	}
	if t <= keys[0].Time {
		copyDeformOffsets(dst, keys[0].Offsets)
		return
	}
	if t >= keys[n-1].Time {
		copyDeformOffsets(dst, keys[n-1].Offsets)
		return
	}
	i := sort.Search(n, func(j int) bool { return keys[j].Time > t }) - 1
	k0, k1 := keys[i], keys[i+1]
	span := k1.Time - k0.Time
	if span <= 0 {
		copyDeformOffsets(dst, k1.Offsets)
		return
	}
	u := float32(t-k0.Time) / float32(span)
	p := evalCurve(k0.Curve, k0.Bezier, u)
	o0, o1 := k0.Offsets, k1.Offsets
	for j := range dst {
		var a, b float32
		if j < len(o0) {
			a = o0[j]
		}
		if j < len(o1) {
			b = o1[j]
		}
		dst[j] = lerp(a, b, p)
	}
}

func copyDeformOffsets(dst, src []float32) {
	if len(src) == 0 {
		clear(dst)
		return
	}
	copied := copy(dst, src)
	if copied < len(dst) {
		clear(dst[copied:])
	}
}

func sampleVec2(keys []Vec2Keyframe, t time.Duration) (float32, float32) {
	n := len(keys)
	if t <= keys[0].Time {
		return keys[0].X, keys[0].Y
	}
	if t >= keys[n-1].Time {
		return keys[n-1].X, keys[n-1].Y
	}
	i := sort.Search(n, func(j int) bool { return keys[j].Time > t }) - 1
	k0, k1 := keys[i], keys[i+1]
	span := k1.Time - k0.Time
	if span <= 0 {
		return k1.X, k1.Y
	}
	u := float32(t-k0.Time) / float32(span)
	p := evalCurve(k0.Curve, k0.Bezier, u)
	return lerp(k0.X, k1.X, p), lerp(k0.Y, k1.Y, p)
}

func sampleFloat(keys []FloatKeyframe, t time.Duration) float32 {
	n := len(keys)
	if t <= keys[0].Time {
		return keys[0].Value
	}
	if t >= keys[n-1].Time {
		return keys[n-1].Value
	}
	i := sort.Search(n, func(j int) bool { return keys[j].Time > t }) - 1
	k0, k1 := keys[i], keys[i+1]
	span := k1.Time - k0.Time
	if span <= 0 {
		return k1.Value
	}
	u := float32(t-k0.Time) / float32(span)
	p := evalCurve(k0.Curve, k0.Bezier, u)
	return lerp(k0.Value, k1.Value, p)
}

func sampleAngle(keys []FloatKeyframe, t time.Duration) float32 {
	n := len(keys)
	if t <= keys[0].Time {
		return keys[0].Value
	}
	if t >= keys[n-1].Time {
		return keys[n-1].Value
	}
	i := sort.Search(n, func(j int) bool { return keys[j].Time > t }) - 1
	k0, k1 := keys[i], keys[i+1]
	span := k1.Time - k0.Time
	if span <= 0 {
		return k1.Value
	}
	u := float32(t-k0.Time) / float32(span)
	p := evalCurve(k0.Curve, k0.Bezier, u)
	return lerpAngle(k0.Value, k1.Value, p)
}

func sampleColor(keys []ColorKeyframe, t time.Duration) rgbaColor {
	n := len(keys)
	if t <= keys[0].Time {
		return unpackColor(keys[0].Color)
	}
	if t >= keys[n-1].Time {
		return unpackColor(keys[n-1].Color)
	}
	i := sort.Search(n, func(j int) bool { return keys[j].Time > t }) - 1
	k0, k1 := keys[i], keys[i+1]
	span := k1.Time - k0.Time
	if span <= 0 {
		return unpackColor(k1.Color)
	}
	u := float32(t-k0.Time) / float32(span)
	p := evalCurve(k0.Curve, k0.Bezier, u)
	return lerpRGBA(unpackColor(k0.Color), unpackColor(k1.Color), p)
}

func sampleAttachment(keys []AttachmentKeyframe, t time.Duration) (string, bool) {
	if t < keys[0].Time {
		return "", false
	}
	i := sort.Search(len(keys), func(j int) bool { return keys[j].Time > t }) - 1
	return keys[i].Frame, true
}

func sampleDrawOrder(keys []DrawOrderKeyframe, compiled [][]int, t time.Duration) ([]int, bool) {
	if len(keys) == 0 || t < keys[0].Time {
		return nil, false
	}
	i := sort.Search(len(keys), func(j int) bool { return keys[j].Time > t }) - 1
	return compiled[i], true
}

func evalCurve(ct CurveType, bz [4]float32, u float32) float32 {
	switch ct {
	case CurveStepped:
		return 0
	case CurveBezier:
		return evalBezier(bz[0], bz[1], bz[2], bz[3], u)
	default:
		return u
	}
}

// evalBezier evaluates a CSS/Spine-style cubic Bezier curve with endpoints
// (0, 0) and (1, 1) and control points (cx1, cy1) and (cx2, cy2) at x in [0, 1].
func evalBezier(cx1, cy1, cx2, cy2, x float32) float32 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	ax := float64(3*cx1 - 3*cx2 + 1)
	bx := float64(3*cx2 - 6*cx1)
	cx := float64(3 * cx1)

	target := float64(x)
	lo, hi := 0.0, 1.0
	u := target
	for range 12 {
		xu := ((ax*u+bx)*u + cx) * u
		err := xu - target
		if math.Abs(err) < 1e-7 {
			break
		}
		if err < 0 {
			lo = u
		} else {
			hi = u
		}
		d := (3*ax*u+2*bx)*u + cx
		if math.Abs(d) > 1e-7 {
			next := u - err/d
			if next > lo && next < hi {
				u = next
				continue
			}
		}
		u = 0.5 * (lo + hi)
	}

	ay := float64(3*cy1 - 3*cy2 + 1)
	by := float64(3*cy2 - 6*cy1)
	cy := float64(3 * cy1)
	return float32(((ay*u+by)*u + cy) * u)
}

func lerp(a, b, t float32) float32 {
	return a + (b-a)*t
}

func shortestAngleDelta(from, to float32) float32 {
	d := math.Mod(float64(to-from), 2*math.Pi)
	if d > math.Pi {
		d -= 2 * math.Pi
	} else if d < -math.Pi {
		d += 2 * math.Pi
	}
	return float32(d)
}

func lerpAngle(from, to, t float32) float32 {
	if t == 0 {
		return from
	}
	if t == 1 {
		return to
	}
	return float32(math.Remainder(float64(from+shortestAngleDelta(from, to)*t), 2*math.Pi))
}

// fireTrackEvents calls OnEvent and OnEventData for every event of p.anim crossed during the playback interval [p.from, p.from+p.scaledDt) (forward) or (p.from+p.scaledDt, p.from] (reverse). Looping clips emit at most maxEventLoopWraps wrap passes per step. Events fire in playback time order, each to OnEvent and then OnEventData, and stop after an event whose callbacks clear both callbacks or mutate/clear track p.trackIdx.
func (s *Skeleton) fireTrackEvents(p pendingTrackEvents) {
	a := p.anim
	if (s.OnEvent == nil && s.OnEventData == nil) || a == nil || len(a.Events) == 0 || a.Duration <= 0 || p.scaledDt == 0 {
		return
	}
	tr := &s.tracks[p.trackIdx]
	if !tr.active || tr.gen != p.gen || tr.current.anim != a {
		return
	}
	end := p.from + p.scaledDt
	if p.scaledDt > 0 {
		if !p.loop {
			for _, ev := range a.Events {
				if ev.Time >= p.from && (ev.Time < end || end >= a.Duration) {
					if !s.fireTrackEvent(p, ev) {
						return
					}
				}
			}
			return
		}
		wraps := 0
		for base := time.Duration(0); base < end && wraps < maxEventLoopWraps; base += a.Duration {
			wraps++
			for _, ev := range a.Events {
				if t := base + ev.Time; t >= p.from && t < end {
					if !s.fireTrackEvent(p, ev) {
						return
					}
				}
			}
		}
		return
	}

	// Reverse playback (p.scaledDt < 0): end < p.from.
	if !p.loop {
		for i := len(a.Events) - 1; i >= 0; i-- {
			ev := a.Events[i]
			if ev.Time <= p.from && (ev.Time > end || end <= 0) {
				if !s.fireTrackEvent(p, ev) {
					return
				}
			}
		}
		return
	}
	wraps := 0
	for base := time.Duration(0); base+a.Duration > end && wraps < maxEventLoopWraps; base -= a.Duration {
		wraps++
		for i := len(a.Events) - 1; i >= 0; i-- {
			ev := a.Events[i]
			if t := base + ev.Time; t <= p.from && t > end {
				if !s.fireTrackEvent(p, ev) {
					return
				}
			}
		}
	}
}

// fireTrackEvent passes ev of p.anim to OnEvent and then OnEventData, and reports whether firing may continue: a callback is still set and track p.trackIdx still plays p.anim in the same generation.
func (s *Skeleton) fireTrackEvent(p pendingTrackEvents, ev AnimationEvent) bool {
	if s.OnEvent != nil {
		s.OnEvent(p.anim.Name, ev.Name)
	}
	if s.OnEventData != nil {
		s.OnEventData(p.anim.Name, ev)
	}
	tr := &s.tracks[p.trackIdx]
	return (s.OnEvent != nil || s.OnEventData != nil) && tr.active && tr.gen == p.gen && tr.current.anim == p.anim
}
