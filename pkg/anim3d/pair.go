package anim3d

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrClipPair is wrapped by every error NewClipPair, Library.Pair, NewPairPlayer and PairPlayer.BindPlayers return for clips or players that do not form a paired animation.
var ErrClipPair = errors.New("anim3d: clip pair")

// PairRole is a clip's side of a paired (synchronized) two-character animation.
type PairRole string

// The two sides of a paired animation. The offset of a pair places the B character relative to the A character.
const (
	PairRoleA PairRole = "a"
	PairRoleB PairRole = "b"
)

// ClipPairing is the paired-animation metadata of one clip, read from the glTF extras key nsgo_pair of its animation (see LoadPairsFromGLTFExtras).
type ClipPairing struct {
	// Role is the clip's side of the pair.
	Role PairRole
	// Partner is the name of the clip that plays the other side.
	Partner string
	// Offset is the B character's root relative to the A character's root at frame 0, with unit scale. It is meaningful only when HasOffset is true.
	Offset math3d.Transform
	// HasOffset reports whether the clip states an offset. Either clip of a pair, or both, may state it.
	HasOffset bool
}

const (
	// pairDurationTolerance is how far the lengths of a pair's two clips may differ, which absorbs exporters rounding the same frame count to slightly different seconds.
	pairDurationTolerance = time.Millisecond
	// pairOffsetTolerance is how far the offsets stated by both clips of a pair may differ per component.
	pairOffsetTolerance = 1e-4
	gltfPairFix         = `write "nsgo_pair" as {"role": "a" or "b", "partner": "<clip name>", "offset": {"translation": [x, y, z], "rotation": [x, y, z, w]}}`
)

// LoadPairsFromGLTFExtras parses the paired-animation metadata of every animation in a glTF 2.0 JSON document from its animations[i].extras.nsgo_pair object, keyed by animation name. Animations without a name fall back to "animation_<index>", and animations without nsgo_pair are left out.
//
// nsgo_pair is {"role": "a" or "b", "partner": "<clip name>", "offset": {"translation": [x, y, z], "rotation": [x, y, z, w]}}. role and partner are required; offset is optional, as are its translation (default [0, 0, 0]) and rotation (default [0, 0, 0, 1], normalized on load). Absent, null or non-object extras are ignored as in LoadEventsFromGLTFExtras. A present nsgo_pair with an unknown or repeated key, a missing or wrong value, a non-finite number or a zero rotation is refused.
//
// Each entry describes one clip; NewClipPair and Library.Pair check that two clips name each other and agree on the offset. Its errors are *loaderr.Error values that give the line and field (including the animation index) of the problem and how to fix it; a caller that read the document from a file names it with loaderr.WithFile.
func LoadPairsFromGLTFExtras(gltfJSON []byte) (map[string]ClipPairing, error) {
	var doc gltfDocument
	if err := json.Unmarshal(gltfJSON, &doc); err != nil {
		return nil, loaderr.LocateJSON(err, "", gltfJSON, "export the glTF again, or correct its JSON so it parses")
	}
	result := make(map[string]ClipPairing)
	for i, anim := range doc.Animations {
		pairing, err := parseGLTFAnimationPair(i, anim.Extras, gltfJSON)
		if err != nil {
			return nil, err
		}
		if pairing == nil {
			continue
		}
		name := anim.Name
		if name == "" {
			name = fmt.Sprintf("animation_%d", i)
		}
		result[name] = *pairing
	}
	return result, nil
}

// parseGLTFAnimationPair extracts and validates the nsgo_pair object of one animation's glTF extras, returning nil when the extras carry none. When docData is non-nil (the full glTF JSON document), errors are located in it.
func parseGLTFAnimationPair(animIndex int, animExtras json.RawMessage, docData []byte) (*ClipPairing, error) {
	trimmed := bytes.TrimSpace(animExtras)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		// Per glTF 2.0, extras may be any JSON value; only an object can carry nsgo_pair.
		return nil, nil
	}
	baseField := loaderr.Path("animations", animIndex, "extras")
	var rawExtras map[string]json.RawMessage
	if err := json.Unmarshal(animExtras, &rawExtras); err != nil {
		return nil, relocateJSONError(err, animExtras, baseField, docData, gltfPairFix)
	}
	raw, ok := rawExtras["nsgo_pair"]
	if !ok {
		return nil, nil
	}
	field := loaderr.Join(baseField, "nsgo_pair")
	if err := checkPairObject(raw, field, docData); err != nil {
		return nil, err
	}
	var rp struct {
		Role    *string         `json:"role"`
		Partner *string         `json:"partner"`
		Offset  json.RawMessage `json:"offset"`
	}
	if err := decodeStrictJSONObject(raw, &rp, field, docData, gltfPairFix); err != nil {
		return nil, err
	}

	out := &ClipPairing{Offset: math3d.TransformIdentity()}
	switch {
	case rp.Role == nil:
		return nil, pairFieldError(loaderr.Join(field, "role"), "missing pair role", `"a" or "b"`, docData)
	case PairRole(*rp.Role) != PairRoleA && PairRole(*rp.Role) != PairRoleB:
		return nil, pairFieldError(loaderr.Join(field, "role"), fmt.Sprintf("unknown pair role %q", *rp.Role), `"a" or "b"`, docData)
	}
	out.Role = PairRole(*rp.Role)
	if rp.Partner == nil || *rp.Partner == "" {
		return nil, pairFieldError(loaderr.Join(field, "partner"), "missing partner clip name", "the name of the animation that plays the other role", docData)
	}
	out.Partner = *rp.Partner

	if rp.Offset == nil {
		return out, nil
	}
	offsetField := loaderr.Join(field, "offset")
	if err := checkPairObject(rp.Offset, offsetField, docData); err != nil {
		return nil, err
	}
	var ro struct {
		Translation json.RawMessage `json:"translation"`
		Rotation    json.RawMessage `json:"rotation"`
	}
	if err := decodeStrictJSONObject(rp.Offset, &ro, offsetField, docData, gltfPairFix); err != nil {
		return nil, err
	}
	out.HasOffset = true
	if ro.Translation != nil {
		v, err := decodePairNumbers(ro.Translation, 3, loaderr.Join(offsetField, "translation"), docData)
		if err != nil {
			return nil, err
		}
		out.Offset.Pos = math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
	}
	if ro.Rotation != nil {
		rotField := loaderr.Join(offsetField, "rotation")
		v, err := decodePairNumbers(ro.Rotation, 4, rotField, docData)
		if err != nil {
			return nil, err
		}
		q := math3d.Quat{X: v[0], Y: v[1], Z: v[2], W: v[3]}
		if q.LenSq() < 1e-12 {
			return nil, pairFieldError(rotField, "the rotation quaternion has zero length", "a unit quaternion [x, y, z, w]", docData)
		}
		out.Offset.Rot = q.Norm()
	}
	return out, nil
}

// checkPairObject refuses a null value and repeated keys in an nsgo_pair object.
func checkPairObject(raw json.RawMessage, field string, docData []byte) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return pairFieldError(field, "cannot use a JSON null here", "an object", docData)
	}
	if err := refuseDuplicateJSONKeys(raw, field, docData, true); err != nil {
		if docData != nil {
			return loaderr.LocateJSON(err, "", docData, loaderr.FixDuplicateKey)
		}
		return err
	}
	return nil
}

// decodePairNumbers decodes a JSON array of exactly n finite float32 numbers.
func decodePairNumbers(raw json.RawMessage, n int, field string, docData []byte) ([]float32, error) {
	expected := fmt.Sprintf("an array of %d numbers", n)
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, pairFieldError(field, "cannot use a JSON null here", expected, docData)
	}
	var nums []float64
	if err := json.Unmarshal(raw, &nums); err != nil {
		return nil, relocateJSONError(err, raw, field, docData, gltfPairFix)
	}
	if len(nums) != n {
		return nil, pairFieldError(field, fmt.Sprintf("the array has %d numbers", len(nums)), expected, docData)
	}
	out := make([]float32, n)
	for i, v := range nums {
		f := float32(v)
		if math.IsInf(float64(f), 0) {
			return nil, pairFieldError(loaderr.Join(field, i), fmt.Sprintf("%g is outside the float32 range", v), "a finite number", docData)
		}
		out[i] = f
	}
	return out, nil
}

func pairFieldError(field, problem, expected string, docData []byte) error {
	e := &loaderr.Error{Field: field, Problem: problem, Expected: expected, Fix: gltfPairFix}
	if docData != nil {
		return loaderr.LocateJSON(e, "", docData, gltfPairFix)
	}
	return e
}

// ClipPair is a validated paired animation: clip A and clip B play together on one clock, and B's character stands at A's character times Offset. Build one with NewClipPair or Library.Pair; the zero value is not a usable pair.
type ClipPair struct {
	a, b   *Clip
	offset math3d.Transform
}

// NewClipPair checks that a and b form a paired animation and returns it. Both clips need pairing metadata (Clip.Pair, which ClipFromGLTF reads from nsgo_pair): a must have role "a" and b role "b", each must name the other as its partner, their lengths must be positive and differ by at most one millisecond, and when both state an offset the offsets must agree within 1e-4 per component. The pair's offset is the one either clip states, or the identity when neither does. Every error wraps ErrClipPair.
func NewClipPair(a, b *Clip) (ClipPair, error) {
	if a == nil || b == nil {
		return ClipPair{}, fmt.Errorf("%w: nil clip", ErrClipPair)
	}
	if a == b || a.Name == b.Name {
		return ClipPair{}, fmt.Errorf("%w: clip %q cannot be its own partner", ErrClipPair, a.Name)
	}
	for _, side := range []struct {
		clip    *Clip
		role    PairRole
		partner string
	}{{a, PairRoleA, b.Name}, {b, PairRoleB, a.Name}} {
		switch p := side.clip.Pair; {
		case p == nil:
			return ClipPair{}, fmt.Errorf("%w: clip %q has no pairing metadata", ErrClipPair, side.clip.Name)
		case p.Role != side.role:
			return ClipPair{}, fmt.Errorf("%w: clip %q has role %q, want %q", ErrClipPair, side.clip.Name, p.Role, side.role)
		case p.Partner != side.partner:
			return ClipPair{}, fmt.Errorf("%w: clip %q names partner %q, want %q", ErrClipPair, side.clip.Name, p.Partner, side.partner)
		}
	}
	if a.Duration <= 0 || b.Duration <= 0 {
		return ClipPair{}, fmt.Errorf("%w: clips %q (%v) and %q (%v) need positive lengths", ErrClipPair, a.Name, a.Duration, b.Name, b.Duration)
	}
	if diff := a.Duration - b.Duration; diff > pairDurationTolerance || diff < -pairDurationTolerance {
		return ClipPair{}, fmt.Errorf("%w: clips %q (%v) and %q (%v) differ in length", ErrClipPair, a.Name, a.Duration, b.Name, b.Duration)
	}
	offset := math3d.TransformIdentity()
	switch pa, pb := a.Pair, b.Pair; {
	case pa.HasOffset && pb.HasOffset:
		if !pa.Offset.Pos.ApproxEqual(pb.Offset.Pos, pairOffsetTolerance) || !pa.Offset.Rot.ApproxEqual(pb.Offset.Rot, pairOffsetTolerance) {
			return ClipPair{}, fmt.Errorf("%w: clips %q and %q state different offsets", ErrClipPair, a.Name, b.Name)
		}
		offset = pa.Offset
	case pa.HasOffset:
		offset = pa.Offset
	case pb.HasOffset:
		offset = pb.Offset
	}
	offset.Scale = math3d.Vec3One()
	offset.Rot = offset.Rot.Norm()
	return ClipPair{a: a, b: b, offset: offset}, nil
}

// A returns the clip of role "a".
func (p ClipPair) A() *Clip { return p.a }

// B returns the clip of role "b".
func (p ClipPair) B() *Clip { return p.b }

// Offset returns B's root relative to A's root at frame 0.
func (p ClipPair) Offset() math3d.Transform { return p.offset }

// Duration returns the pair's length, the longer of its two clips.
func (p ClipPair) Duration() time.Duration {
	if p.a == nil || p.b == nil {
		return 0
	}
	return max(p.a.Duration, p.b.Duration)
}

// Align returns where B's character stands when A's character stands at worldA: worldA times the pair's offset.
func (p ClipPair) Align(worldA math3d.Transform) math3d.Transform {
	return worldA.Mul(p.offset)
}

// PairPlayer plays a ClipPair on two characters: it places B by the pair's offset, starts both clips on the same step, keeps their times locked through speed changes, pauses and seeks, and fires each clip's events once to its own character on the step that crosses them. A ranged event fires EventBegin and EventEnd edges, and every EventBegin it delivers is followed by exactly one EventEnd.
//
// PairPlayer samples poses itself (PoseA, PoseB) and can also drive two glTF Players (BindPlayers). Its loop defaults to false and its speed to 1.
type PairPlayer struct {
	pair     ClipPair
	duration time.Duration

	time    time.Duration
	speed   float32
	loop    bool
	playing bool

	worldA, alignedB, fromB math3d.Transform
	alignSteps, alignStep   int

	playerA, playerB *Player
	animA, animB     int

	eventsA, eventsB EventDispatcher
	// openA and openB are the indices into each clip's Events of the ranged events whose EventBegin was delivered and whose EventEnd was not.
	openA, openB []int
}

// NewPairPlayer returns a stopped PairPlayer for pair, with both characters at the origin until Start places them. A zero ClipPair is an error wrapping ErrClipPair.
func NewPairPlayer(pair ClipPair) (*PairPlayer, error) {
	if pair.a == nil || pair.b == nil {
		return nil, fmt.Errorf("%w: build the pair with NewClipPair or Library.Pair", ErrClipPair)
	}
	id := math3d.TransformIdentity()
	return &PairPlayer{
		pair:     pair,
		duration: pair.Duration(),
		speed:    1,
		worldA:   id,
		alignedB: pair.Align(id),
		fromB:    pair.Align(id),
		animA:    -1,
		animB:    -1,
	}, nil
}

// Pair returns the pair being played.
func (pp *PairPlayer) Pair() ClipPair { return pp.pair }

// BindPlayers hands the glTF Player a of character A and b of character B to the PairPlayer; either may be nil to unbind that side. Each Player must hold an animation named like its clip and of the same length within one millisecond; otherwise BindPlayers returns an error wrapping ErrClipPair and binds neither.
//
// While bound, the PairPlayer owns the Players' clocks: on BindPlayers, Start, Update and Seek it selects the pair's animation, pauses the Player so its own Step does not advance it, sets its loop mode to LoopOnce (the PairPlayer wraps time itself) and seeks it to the pair's time, so both report the same Time and normalized time on every step.
func (pp *PairPlayer) BindPlayers(a, b *Player) error {
	animA, err := pairPlayerAnimation(a, pp.pair.a)
	if err != nil {
		return fmt.Errorf("%w: player A: %w", ErrClipPair, err)
	}
	animB, err := pairPlayerAnimation(b, pp.pair.b)
	if err != nil {
		return fmt.Errorf("%w: player B: %w", ErrClipPair, err)
	}
	pp.playerA, pp.animA = a, animA
	pp.playerB, pp.animB = b, animB
	pp.syncPlayers()
	return nil
}

func pairPlayerAnimation(pl *Player, clip *Clip) (int, error) {
	if pl == nil {
		return -1, nil
	}
	idx, err := pl.findAnimation(clip.Name)
	if err != nil {
		return -1, err
	}
	if diff := pl.animDurations[idx] - clip.Duration; diff > pairDurationTolerance || diff < -pairDurationTolerance {
		return -1, fmt.Errorf("animation %q lasts %v, but clip %q lasts %v", clip.Name, pl.animDurations[idx], clip.Name, clip.Duration)
	}
	return idx, nil
}

// Start places A's character at worldA and B's at worldA times the pair's offset, and starts both clips on this step: at time 0, or at the end when the pair does not loop and its speed is negative. Events at the start time fire on the first Update. A ranged event that a previous run left open first fires its EventEnd at Weight 0.
func (pp *PairPlayer) Start(worldA math3d.Transform) {
	pp.StartFrom(worldA, pp.pair.Align(worldA), 0)
}

// StartFrom is Start for a B character that is not yet in place: WorldB moves from fromB to the aligned transform over steps playing Update steps (linear position and scale, shortest-path rotation) instead of snapping, while both clips start on this step. steps <= 0 snaps as Start does.
func (pp *PairPlayer) StartFrom(worldA, fromB math3d.Transform, steps int) {
	pp.endOpenRanges()
	pp.worldA = worldA
	pp.alignedB = pp.pair.Align(worldA)
	pp.fromB = fromB
	pp.alignSteps = max(steps, 0)
	pp.alignStep = 0
	pp.time = 0
	if !pp.loop && pp.speed < 0 {
		pp.time = pp.duration
	}
	pp.playing = true
	pp.syncPlayers()
}

// Update advances both clips by dt times the speed on one shared clock, steps B's blend-in toward its aligned transform, re-evaluates any bound Players, and then fires the event edges each clip crossed to EventsA and EventsB, A's first, at Weight 1. The EventEnd of a ranged event whose EventBegin was not delivered (playback started or was seeked inside the range) is dropped. It does nothing while paused, finished or not started, or when dt <= 0. A non-looping pair stops playing on the step that reaches its end.
func (pp *PairPlayer) Update(dt time.Duration) {
	if !pp.playing || dt <= 0 {
		return
	}
	delta := scalePlayerDuration(dt, pp.speed)
	prev := pp.time
	mode := pp.loopMode()
	next, _, finished := advancePlayerTimeMode(prev, prev, delta, pp.duration, mode)
	pp.time = next
	if pp.alignStep < pp.alignSteps {
		pp.alignStep++
	}
	pp.syncPlayers()
	if finished {
		pp.playing = false
	}
	if delta == 0 {
		return
	}
	// Both clips collect over the pair's clock and length, so an event authored at the same time in both fires on the same step for both characters.
	from, to, dur := prev.Seconds(), (prev + delta).Seconds(), pp.duration.Seconds()
	for _, side := range pp.sides() {
		for _, pt := range collectDirected(side.clip.Events, from, to, dur, mode) {
			switch pt.phase {
			case EventBegin:
				*side.open = append(*side.open, pt.event)
			case EventEnd:
				i := slices.Index(*side.open, pt.event)
				if i < 0 {
					continue
				}
				*side.open = slices.Delete(*side.open, i, i+1)
			}
			side.out.Emit(FiredEvent{Event: side.clip.Events[pt.event], Phase: pt.phase, Clip: side.clip.Name, Weight: 1})
		}
	}
}

type pairSide struct {
	clip *Clip
	out  *EventDispatcher
	open *[]int
}

func (pp *PairPlayer) sides() [2]pairSide {
	return [2]pairSide{{pp.pair.a, &pp.eventsA, &pp.openA}, {pp.pair.b, &pp.eventsB, &pp.openB}}
}

func (pp *PairPlayer) loopMode() LoopMode {
	if pp.loop {
		return LoopRepeat
	}
	return LoopOnce
}

// endOpenRanges fires EventEnd, at Weight 0, for every ranged event whose EventBegin was delivered and whose EventEnd was not, A's first, because playback is leaving the range without crossing its end.
func (pp *PairPlayer) endOpenRanges() {
	for _, side := range pp.sides() {
		for _, i := range *side.open {
			side.out.Emit(FiredEvent{Event: side.clip.Events[i], Phase: EventEnd, Clip: side.clip.Name})
		}
		*side.open = (*side.open)[:0]
	}
}

// Seek moves both clips to t (wrapped into [0, Duration) when looping, clamped to [0, Duration] otherwise) and re-evaluates any bound Players without changing Playing. It fires no events it jumps over; a ranged event left open fires its EventEnd at Weight 0.
func (pp *PairPlayer) Seek(t time.Duration) {
	pp.endOpenRanges()
	if pp.loop {
		pp.time = modDuration(t, pp.duration)
	} else {
		pp.time = min(max(t, 0), pp.duration)
	}
	pp.syncPlayers()
}

// Pause halts both clips on the current step; Resume continues them together.
func (pp *PairPlayer) Pause() { pp.playing = false }

// Resume continues a paused pair. A non-looping pair that has reached its end stays there; Start replays it.
func (pp *PairPlayer) Resume() { pp.playing = true }

// Playing reports whether Update advances the pair.
func (pp *PairPlayer) Playing() bool { return pp.playing }

// SetSpeed sets the playback speed of both clips at once. Negative values play in reverse and 0 holds time; non-finite values are ignored.
func (pp *PairPlayer) SetSpeed(speed float32) {
	if math.IsNaN(float64(speed)) || math.IsInf(float64(speed), 0) {
		return
	}
	pp.speed = speed
}

// Speed returns the playback speed of both clips.
func (pp *PairPlayer) Speed() float32 { return pp.speed }

// SetLoop controls whether the pair wraps at its end (true) or stops there (false).
func (pp *PairPlayer) SetLoop(loop bool) { pp.loop = loop }

// Loop reports whether the pair wraps at its end.
func (pp *PairPlayer) Loop() bool { return pp.loop }

// Time returns the shared playback time of both clips.
func (pp *PairPlayer) Time() time.Duration { return pp.time }

// Duration returns the pair's length (see ClipPair.Duration).
func (pp *PairPlayer) Duration() time.Duration { return pp.duration }

// NormalizedTime returns the shared playback time as a fraction of Duration in [0, 1].
func (pp *PairPlayer) NormalizedTime() float32 {
	return float32(pp.time.Seconds() / pp.duration.Seconds())
}

// PoseA returns clip A's pose at the shared time.
func (pp *PairPlayer) PoseA() Pose { return pp.pair.a.sampleClamped(pp.time) }

// PoseB returns clip B's pose at the shared time.
func (pp *PairPlayer) PoseB() Pose { return pp.pair.b.sampleClamped(pp.time) }

// WorldA returns where A's character stands, as given to Start.
func (pp *PairPlayer) WorldA() math3d.Transform { return pp.worldA }

// WorldB returns where B's character stands: AlignedWorldB, or a transform on the way to it while a StartFrom blend-in runs.
func (pp *PairPlayer) WorldB() math3d.Transform {
	if pp.alignStep >= pp.alignSteps {
		return pp.alignedB
	}
	return pp.fromB.Lerp(pp.alignedB, float32(pp.alignStep)/float32(pp.alignSteps))
}

// AlignedWorldB returns WorldA times the pair's offset, where B's character stands once aligned.
func (pp *PairPlayer) AlignedWorldB() math3d.Transform { return pp.alignedB }

// EventsA returns the dispatcher that receives clip A's events, for character A's listeners (OnEvent) or a per-step Drain.
func (pp *PairPlayer) EventsA() *EventDispatcher { return &pp.eventsA }

// EventsB returns the dispatcher that receives clip B's events, for character B's listeners (OnEvent) or a per-step Drain.
func (pp *PairPlayer) EventsB() *EventDispatcher { return &pp.eventsB }

// syncPlayers poses the bound Players at the shared time.
func (pp *PairPlayer) syncPlayers() {
	syncPairPlayer(pp.playerA, pp.animA, pp.time)
	syncPairPlayer(pp.playerB, pp.animB, pp.time)
}

func syncPairPlayer(pl *Player, anim int, t time.Duration) {
	if pl == nil {
		return
	}
	if pl.animIndex != anim || pl.blending {
		pl.animIndex = anim
		pl.clearCrossfade()
	}
	pl.playing = false
	pl.SetLoopMode(LoopOnce)
	pl.Seek(t)
}

// clonePairing returns a copy of p, or nil for nil, so a derived clip does not share its source's metadata.
func clonePairing(p *ClipPairing) *ClipPairing {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}
