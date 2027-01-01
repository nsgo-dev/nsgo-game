package sound

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// beatEpsilon absorbs floating-point rounding when deciding whether a position sits on a beat or bar boundary.
	beatEpsilon = 1e-6
	// defaultInteractiveBPM and defaultInteractiveBeatsPerBar keep timing valid when a caller constructs a MusicPiece without tempo fields.
	defaultInteractiveBPM         = 120
	defaultInteractiveBeatsPerBar = 4
)

// TransitionAt selects when an adaptive music transition takes effect.
type TransitionAt string

const (
	// TransitionImmediate switches right away without waiting for a beat or bar.
	TransitionImmediate TransitionAt = "immediate"
	// TransitionBeat switches on the next beat boundary.
	TransitionBeat TransitionAt = "beat"
	// TransitionBar switches on the next bar downbeat.
	TransitionBar TransitionAt = "bar"
	// TransitionClipEnd switches when the current clip reaches its end.
	TransitionClipEnd TransitionAt = "clipEnd"
)

// TransitionEnter selects where in the destination clip an adaptive music transition starts playing.
type TransitionEnter string

const (
	// EnterStart starts the destination clip from its beginning. An empty TransitionEnter means EnterStart.
	EnterStart TransitionEnter = "start"
	// EnterSameTime starts the destination clip at the playback position the outgoing clip has reached, modulo the destination's length, so clips that share a tempo and bar grid continue the phrase instead of restarting it.
	EnterSameTime TransitionEnter = "sameTime"
	// EnterSameBar starts the destination clip at the bar the outgoing clip has reached, modulo the destination's length in whole bars, on the whole beat the outgoing clip has reached within that bar.
	EnterSameBar TransitionEnter = "sameBar"
)

// PlaylistOrder selects how a MusicPlaylist walks through a piece's clips.
type PlaylistOrder string

const (
	// PlaylistLinear plays clips in declaration order, wrapping back to the first clip after the last.
	PlaylistLinear PlaylistOrder = "linear"
	// PlaylistSequential is an alias for PlaylistLinear.
	PlaylistSequential PlaylistOrder = "sequential"
	// PlaylistShuffle plays clips in a deterministic shuffled order seeded by MusicPlaylist.Seed without immediate repeats across cycles.
	PlaylistShuffle PlaylistOrder = "shuffle"
)

// MusicPiece describes an adaptive music piece: its tempo and meter, named clips (single source or synchronized stems), transition table, and optional playlist.
type MusicPiece struct {
	// Name is an optional human-readable name for the piece.
	Name string
	// BPM is the piece's tempo in beats per minute; defaults to 120 when non-positive or non-finite.
	BPM float32
	// BeatsPerBar is the number of beats in one bar; defaults to 4 when non-positive.
	BeatsPerBar int
	// Clips lists the piece's named clips.
	Clips []MusicClip
	// Transitions lists the rules governing SwitchTo between clips.
	Transitions []MusicTransition
	// Stingers lists the clips meant to play over the music with InteractiveMusic.Stinger, and when each plays by default.
	Stingers []MusicStinger
	// Playlist configures automatic playback through the piece's clips.
	Playlist *MusicPlaylist
}

// MusicPiece returns p so both MusicPiece and *MusicPiece satisfy MusicPieceSource.
func (p MusicPiece) MusicPiece() MusicPiece { return p }

// MusicPieceSource supplies a MusicPiece to Mixer.Interactive and Mixer.InteractiveWith.
// MusicPiece, *MusicPiece, and *resource.Music satisfy it.
type MusicPieceSource interface {
	MusicPiece() MusicPiece
}

// MusicClip is one named section of a MusicPiece: either a single audio Source or several synchronized Stems, whether it loops, and an optional Next clip played after a non-looping clip ends.
type MusicClip struct {
	Name   string
	Source string
	Stems  []string
	Loop   bool
	// LoopStart and LoopEnd are the seconds between which a clip with Loop repeats: the first pass plays from the clip's start to LoopEnd and every later one from LoopStart, on every stem, so stems should last at least LoopEnd. LoopEnd 0, or one past the clip's end, is the clip's end. With neither, a clip whose first source is an in-memory WAV file with an authored loop (WAVLoop) repeats that loop, and any other its whole length. A playlist, a transition's Via and Stinger play a clip once, to its end.
	LoopStart, LoopEnd float64
	Next               string
}

// MusicTransition describes how InteractiveMusic switches from From ("*" matches any clip) to To at At, entering To where Enter says, fading the outgoing clip out over FadeOut seconds and the incoming clip in over FadeIn seconds, optionally playing Via once in between.
//
// With Via, Enter places To where the outgoing clip would have reached had it kept playing under Via.
type MusicTransition struct {
	From    string
	To      string
	At      TransitionAt
	Enter   TransitionEnter
	FadeOut float32
	FadeIn  float32
	Via     string
}

// MusicStinger names a non-looping Clip that InteractiveMusic.Stinger plays over the current music, and At, the point it waits for when Stinger is given no point: TransitionImmediate, TransitionBeat or TransitionBar, with empty meaning TransitionBeat.
type MusicStinger struct {
	Clip string
	At   TransitionAt
}

// MusicPlaylist configures automatic sequential or seeded-shuffle playback across a piece's clips with an optional crossfade in seconds.
type MusicPlaylist struct {
	Order     PlaylistOrder
	Crossfade float32
	Seed      uint64
}

// BeatTiming maps between track time, beats, and bars. *rhythm.Timing implements it directly.
type BeatTiming interface {
	Time(beat float64) time.Duration
	Beat(d time.Duration) float64
	Bar(beat float64) (bar int, inBar float64)
	BeatsPerBar(beat float64) int
}

// constTiming implements BeatTiming for a constant BPM and meter, matching rhythm.Timing's math.
type constTiming struct {
	spb         float64
	beatsPerBar int
}

func newConstTiming(bpm float32, beatsPerBar int) constTiming {
	b := float64(bpm)
	if math.IsNaN(b) || math.IsInf(b, 0) || b <= 0 {
		b = defaultInteractiveBPM
	}
	per := beatsPerBar
	if per <= 0 {
		per = defaultInteractiveBeatsPerBar
	}
	return constTiming{spb: 60 / b, beatsPerBar: per}
}

func (t constTiming) Time(beat float64) time.Duration {
	ns := math.Round(beat * t.spb * 1e9)
	switch {
	case math.IsNaN(ns):
		return 0
	case ns >= math.MaxInt64:
		return math.MaxInt64
	case ns <= math.MinInt64:
		return math.MinInt64
	}
	return time.Duration(ns)
}

func (t constTiming) Beat(d time.Duration) float64 {
	return d.Seconds() / t.spb
}

func (t constTiming) Bar(beat float64) (int, float64) {
	per := float64(t.beatsPerBar)
	n := math.Floor(beat / per)
	return int(n), beat - n*per
}

func (t constTiming) BeatsPerBar(float64) int {
	return t.beatsPerBar
}

// InteractiveOptions configures an InteractiveMusic created with Mixer.InteractiveWith.
type InteractiveOptions struct {
	// ResolveSource converts a clip's source or stem path into an audio.Source.
	// When nil, paths without a URI scheme default to audio.Source{URI: "asset:" + path}.
	ResolveSource func(path string) audio.Source
	// OpenStream optionally opens a clip's source or stem path as a streaming AudioStream
	// (such as a WAVStream, FLACStream, OpusStream, or OggStream backed by disk or fs.FS).
	// When Mixer.SoftwareOutputEnabled() is true, clips whose stems open via OpenStream
	// (or hold in-memory WAV/FLAC/Opus/Vorbis data) stream sample-locked through a
	// MultiStemStream in bounded RAM instead of falling back to audio.Player.
	OpenStream func(path string) (AudioStream, error)
	// RingBytes sets the per-stem lookahead ring buffer size in bytes for streamed multi-stem
	// playback, clamped to [MinStreamRingBytes, MaxStreamRingBytes] (16–64 KiB, default 32 KiB).
	RingBytes int
	// Timing overrides the constant-tempo BeatTiming derived from the piece's BPM and BeatsPerBar.
	// *rhythm.Timing implements BeatTiming directly.
	Timing BeatTiming
	// Seed overrides MusicPlaylist.Seed when UseSeed is true (or when Seed is non-zero).
	Seed uint64
	// UseSeed forces Seed to override MusicPlaylist.Seed even when Seed is 0.
	UseSeed bool
}

// InteractiveMusic plays an adaptive MusicPiece through a Mixer: bar-synced and beat-synced transitions that can keep the playback position, optional stinger (via) clips between clips and stingers over the music, lockstep layered stems with per-stem volume fades, deterministic playlists, and beat/bar callbacks.
//
// Where audio.CanSchedule is true and clip sources fit within the engine's SoundLimits, clips and stems are scheduled on audio.Now with audio.Voice.StartAt so transitions land on the exact beat/bar and stems start on the same sample time. Where audio.CanSchedule is false (or a long source exceeds SoundLimits), playback falls back cleanly to audio.Player on the nearest engine frame.
//
// While its group is silenced (Mixer.SetPaused, backgrounding, Mixer.Suspend, or a volume of 0), an audio.Player clip pauses at its position and its beat clock, pending transitions and handoffs freeze with it. A scheduled clip cannot pause, because audio.Playback has no pause or seek, so it plays on in silence like an Effect: its clock, pending transitions and handoffs keep running in step with the audio, and on resume it is heard from where the audio has reached. OnBeat and OnBar callbacks are not delivered while the group is silenced.
//
// Call InteractiveMusic's methods on the engine's goroutine, as Mixer's and audio's are.
type InteractiveMusic struct {
	// Group is the mixer bus whose volume, pause state, ducking, and bus effects apply to this piece.
	Group string
	// OnError receives permanent playback or load errors as *MusicError (excluding audio.NotAllowed, which is surfaced via Blocked and retried via Mixer.Unblock).
	OnError func(error)

	m          *Mixer
	piece      MusicPiece
	clips      map[string]*MusicClip
	resolve    func(string) audio.Source
	openStream func(string) (AudioStream, error)
	ringBytes  int
	timing     BeatTiming

	// assets caches decoded *audio.Sound buffers (when CanSchedule) or player-fallback markers by clip source path.
	assets map[string]*musicAsset
	closed bool

	// stemVols holds each clip's per-stem mix levels in [0, 1], defaulting to 1.
	stemVols  map[string][]float32
	stemFades map[stemKey]func()

	// current is the active clip playing; out are clips fading out to silence.
	current *activeClip
	out     []*activeClip
	// pending is a scheduled transition waiting for its target beat, bar, or clipEnd.
	pending *pendingTransition
	// stingers are one-shot clips Stinger plays over the music, waiting for their beat or bar or playing.
	stingers []*activeStinger

	// queuedStart / queuedSwitch hold Play/SwitchTo requests issued before initial async sound loading finishes.
	queuedStart    string
	queuedPlaylist bool
	queuedSwitch   *queuedSwitchReq

	// clock tracks the active clip's musical timeline on audio.Now.
	clockRunning bool
	clockAnchor  time.Time
	clockBase    time.Duration
	beatOffset   int
	lastBeat     int
	beatTimer    func() bool

	// listeners holds registered OnBeat and OnBar callbacks.
	nextListenerID uint64
	beatListeners  []beatListener
	barListeners   []barListener

	// playlist runtime state.
	playlistActive bool
	playlistSeed   uint64
	playlistRNG    *rand.Rand
	playlistOrder  []string
	playlistIndex  int

	// blocked mirrors whether any active player is waiting on audio.NotAllowed.
	blocked *core.Signal[bool]

	// gen invalidates stale timers and callbacks after Stop, Close, or superseded transitions.
	gen uint64
}

type stemKey struct {
	clip  string
	index int
}

type beatListener struct {
	id uint64
	fn func(int)
}

type barListener struct {
	id uint64
	fn func(int)
}

type musicAssetState uint8

const (
	assetIdle musicAssetState = iota
	assetLoading
	assetSound
	assetPlayer
	assetStream
	assetFailed
)

type musicAsset struct {
	path  string
	src   audio.Source
	state musicAssetState
	sound *audio.Sound
	err   error
	// authored is the loop region in the path's WAV file, read before the bus effects are applied to its source.
	authored loopRegion
	// duration is the length an audio.Player reported for the path, for paths that play through one.
	duration time.Duration
}

type activeStem struct {
	path     string
	source   audio.Source
	pb       *audio.Playback
	player   *audio.Player
	playing  bool
	done     bool
	blocked  bool
	duration time.Duration
}

type activeClip struct {
	name string
	loop bool
	// region is what a looping clip repeats.
	region loopRegion
	// offset is where in its sources the clip started playing; the musical clock counts the clip's position from it.
	offset time.Duration
	// scheduled marks a clip whose stems play as *audio.Sound playbacks scheduled on audio.Now; audio.Playback cannot pause, so these keep running in silence while the group is silenced.
	scheduled bool
	// rtVoice and rtMultiStem back a sample-locked multi-stem software stream when Mixer.SoftwareOutputEnabled() is true.
	rtVoice      *rtPlayback
	rtMultiStem  *MultiStemStream
	startTime    time.Time
	level        float32
	fadeFrom     float32
	stems        []*activeStem
	stopFade     func()
	stopEnd      func() bool
	endDeadline  time.Time
	endRemaining time.Duration
	endPaused    bool
	endPlaylist  bool
	endCrossfade time.Duration
	nextTarget   string
	nextFadeIn   time.Duration
	nextVia      bool
	nextEntry    musicEntry
	// nextClip holds a pre-scheduled continuation (e.g. destination after a via stinger) when CanSchedule is true.
	nextClip *activeClip
}

type pendingTransition struct {
	gen          uint64
	from         string
	to           string
	via          string
	at           TransitionAt
	enter        TransitionEnter
	fadeOut      time.Duration
	fadeIn       time.Duration
	switchTime   time.Time
	remaining    time.Duration // saved while paused so resuming preserves beat/bar alignment
	paused       bool
	beatDelta    int
	waitForEnd   bool
	preScheduled *activeClip // pre-scheduled via clip (if via != "") or destination clip (if via == "")
	timer        func() bool
	// resume is the from clip's own continuation (playlist advance, Next, or a stinger's destination) that queuing this transition dropped; switching back to the from clip re-arms it.
	resume clipContinuation
}

type clipContinuation struct {
	playlist bool
	target   string
	fadeIn   time.Duration
	via      bool
	entry    musicEntry
}

// musicEntry is where a clip that a via clip hands off to enters: mode, and pos, the position the music it continues had reached when the via clip started.
type musicEntry struct {
	mode TransitionEnter
	pos  time.Duration
}

// activeStinger is a one-shot clip playing over the music: ac is nil until it starts at startTime, and while the musical clock is paused before that, remaining holds the time left.
type activeStinger struct {
	clip      *MusicClip
	startTime time.Time
	ac        *activeClip
	timer     func() bool
	end       func() bool
	paused    bool
	remaining time.Duration
}

type queuedSwitchReq struct {
	target string
	custom bool
	tr     MusicTransition
}

// Interactive returns an InteractiveMusic controller playing piece through m in group.
// piece may be a sound.MusicPiece, *sound.MusicPiece, or *resource.Music.
func (m *Mixer) Interactive(group string, piece MusicPieceSource) *InteractiveMusic {
	return m.InteractiveWith(group, piece, InteractiveOptions{})
}

// InteractiveWith returns an InteractiveMusic controller playing piece through m in group with opts.
func (m *Mixer) InteractiveWith(group string, piece MusicPieceSource, opts InteractiveOptions) *InteractiveMusic {
	var mp MusicPiece
	if piece != nil {
		mp = cloneMusicPiece(piece.MusicPiece())
	}
	im := &InteractiveMusic{
		Group:      group,
		m:          m,
		piece:      mp,
		clips:      make(map[string]*MusicClip, len(mp.Clips)),
		resolve:    opts.ResolveSource,
		openStream: opts.OpenStream,
		ringBytes:  opts.RingBytes,
		assets:     make(map[string]*musicAsset),
		stemVols:   make(map[string][]float32, len(mp.Clips)),
		stemFades:  make(map[stemKey]func()),
		lastBeat:   -1,
		blocked:    core.NewSignal(m.cx, false),
	}
	if opts.Timing != nil {
		im.timing = opts.Timing
	} else {
		im.timing = newConstTiming(mp.BPM, mp.BeatsPerBar)
	}
	for i := range im.piece.Clips {
		c := &im.piece.Clips[i]
		im.clips[c.Name] = c
		n := len(c.Stems)
		if n == 0 {
			n = 1
		}
		vols := make([]float32, n)
		for j := range vols {
			vols[j] = 1
		}
		im.stemVols[c.Name] = vols
	}
	if mp.Playlist != nil {
		im.playlistSeed = mp.Playlist.Seed
	}
	if opts.UseSeed || opts.Seed != 0 {
		im.playlistSeed = opts.Seed
	}
	im.resetPlaylistOrder()
	m.interactive = append(m.interactive, interactiveEntry{
		owner:            im,
		group:            func() string { return im.Group },
		apply:            im.apply,
		unblock:          im.unblock,
		syncBlocked:      im.syncBlocked,
		activeForDucking: im.activeForDucking,
	})
	im.preloadAssets()
	return im
}

func cloneMusicPiece(in MusicPiece) MusicPiece {
	out := in
	if len(in.Clips) > 0 {
		out.Clips = make([]MusicClip, len(in.Clips))
		for i, c := range in.Clips {
			if len(c.Stems) > 0 {
				c.Stems = slices.Clone(c.Stems)
			}
			out.Clips[i] = c
		}
	}
	if len(in.Transitions) > 0 {
		out.Transitions = slices.Clone(in.Transitions)
	}
	if len(in.Stingers) > 0 {
		out.Stingers = slices.Clone(in.Stingers)
	}
	if in.Playlist != nil {
		pl := *in.Playlist
		out.Playlist = &pl
	}
	return out
}

// SetSourceResolver sets how clip source and stem paths are converted into audio.Source values.
// Call before Play when constructing with Mixer.Interactive.
func (im *InteractiveMusic) SetSourceResolver(fn func(path string) audio.Source) {
	if im == nil || im.closed {
		return
	}
	im.resolve = fn
	// Release any cached sounds built under the previous resolver and reload.
	im.closeAssets()
	im.preloadAssets()
}

// SetStreamOpener sets a streaming AudioStream opener for clip sources and stems
// (for disk/fs.FS streaming in bounded RAM when Mixer.SoftwareOutputEnabled() is true).
func (im *InteractiveMusic) SetStreamOpener(fn func(path string) (AudioStream, error)) {
	if im == nil || im.closed {
		return
	}
	im.openStream = fn
	im.closeAssets()
	im.preloadAssets()
}

// SetTiming sets the BeatTiming used for beat/bar alignment and callbacks, such as a *rhythm.Timing from a rhythm.BeatMap.
func (im *InteractiveMusic) SetTiming(t BeatTiming) {
	if im == nil || im.closed || t == nil {
		return
	}
	im.timing = t
	if im.clockRunning {
		im.armBeatTimer()
	}
}

// SetPlaylistSeed sets the deterministic shuffle seed and recomputes the playlist order.
func (im *InteractiveMusic) SetPlaylistSeed(seed uint64) {
	if im == nil {
		return
	}
	im.playlistSeed = seed
	im.resetPlaylistOrder()
}

// PlaylistOrder returns a copy of the current playlist clip order for the configured order mode and seed.
func (im *InteractiveMusic) PlaylistOrder() []string {
	if im == nil {
		return nil
	}
	return slices.Clone(im.playlistOrder)
}

func (im *InteractiveMusic) resetPlaylistOrder() {
	n := len(im.piece.Clips)
	if n == 0 {
		im.playlistOrder = nil
		im.playlistIndex = 0
		im.playlistRNG = nil
		return
	}
	order := make([]string, n)
	for i, c := range im.piece.Clips {
		order[i] = c.Name
	}
	mode := PlaylistLinear
	if im.piece.Playlist != nil && im.piece.Playlist.Order != "" {
		mode = im.piece.Playlist.Order
	}
	if mode == PlaylistShuffle {
		im.playlistRNG = rand.New(rand.NewPCG(im.playlistSeed, im.playlistSeed^0x9e3779b97f4a7c15))
		shuffleStrings(im.playlistRNG, order, "")
	} else {
		im.playlistRNG = nil
	}
	im.playlistOrder = order
	im.playlistIndex = 0
}

func shuffleStrings(rng *rand.Rand, s []string, avoidFirst string) {
	for i := len(s) - 1; i > 0; i-- {
		j := rng.IntN(i + 1)
		s[i], s[j] = s[j], s[i]
	}
	if len(s) > 1 && avoidFirst != "" && s[0] == avoidFirst {
		swapIdx := 1 + rng.IntN(len(s)-1)
		s[0], s[swapIdx] = s[swapIdx], s[0]
	}
}

func (im *InteractiveMusic) resolveSource(path string) audio.Source {
	var src audio.Source
	if im.resolve != nil {
		src = im.resolve(path)
	} else {
		src = defaultClipSource(path)
	}
	return im.m.platformSource(im.Group, src)
}

func defaultClipSource(p string) audio.Source {
	if strings.Contains(p, ":") {
		return audio.Source{URI: p}
	}
	return audio.Source{URI: "asset:" + p}
}

func clipPaths(c *MusicClip) []string {
	if len(c.Stems) > 0 {
		return c.Stems
	}
	if c.Source != "" {
		return []string{c.Source}
	}
	return nil
}

func (im *InteractiveMusic) canStreamPath(path string, rawSrc audio.Source) bool {
	if im.m == nil || im.m.rt == nil {
		return false
	}
	if im.openStream != nil {
		return true
	}
	switch data := rawSrc.Data; {
	case isFLAC(data):
		return flacLinked
	case isOggOpus(data):
		return opusLinked
	case isOgg(data):
		return vorbisLinked
	default:
		return isWAV(data)
	}
}

func (im *InteractiveMusic) openClipStemStream(path string, rawSrc audio.Source) (AudioStream, error) {
	if im.openStream != nil {
		return im.openStream(path)
	}
	if len(rawSrc.Data) > 0 {
		return OpenStream(bytes.NewReader(rawSrc.Data))
	}
	return nil, audio.NotSupported
}

func (im *InteractiveMusic) rawResolveSource(path string) audio.Source {
	if im.resolve != nil {
		return im.resolve(path)
	}
	return defaultClipSource(path)
}

func (im *InteractiveMusic) preloadAssets() {
	if im.m == nil || im.m.cx == nil || im.closed {
		return
	}
	canSched := audio.CanSchedule(im.m.cx)
	for i := range im.piece.Clips {
		for _, p := range clipPaths(&im.piece.Clips[i]) {
			if _, ok := im.assets[p]; ok {
				continue
			}
			rawSrc := im.rawResolveSource(p)
			if im.canStreamPath(p, rawSrc) {
				im.assets[p] = &musicAsset{path: p, src: rawSrc, state: assetStream, authored: authoredRegion(rawSrc)}
				continue
			}
			src := im.resolveSource(p)
			asset := &musicAsset{path: p, src: src, authored: authoredRegion(rawSrc)}
			im.assets[p] = asset
			if !canSched {
				asset.state = assetPlayer
				continue
			}
			asset.state = assetLoading
			a := asset
			audio.LoadSound(im.m.cx, src, func(s *audio.Sound, err error) {
				if im.closed {
					if s != nil {
						s.Close()
					}
					return
				}
				if im.assets[a.path] != a {
					if s != nil {
						s.Close()
					}
					return
				}
				if err != nil {
					if errors.Is(err, audio.QuotaExceeded) {
						// Long tracks above SoundLimits fall back to streaming audio.Player.
						a.state = assetPlayer
					} else {
						a.state = assetFailed
						a.err = err
						if im.OnError != nil {
							im.OnError(&MusicError{Source: a.src, Err: err})
						}
					}
				} else {
					a.state = assetSound
					a.sound = s
				}
				im.onAssetReady()
			})
		}
	}
}

func (im *InteractiveMusic) closeAssets() {
	for _, a := range im.assets {
		if a.sound != nil {
			a.sound.Close()
			a.sound = nil
		}
	}
	clear(im.assets)
}

func (im *InteractiveMusic) clipAssetsReady(clipName string) (ready bool, useSounds bool) {
	c := im.clips[clipName]
	if c == nil {
		return false, false
	}
	paths := clipPaths(c)
	if len(paths) == 0 {
		return false, false
	}
	allSounds := audio.CanSchedule(im.m.cx)
	for _, p := range paths {
		a := im.assets[p]
		if a == nil {
			return false, false
		}
		switch a.state {
		case assetIdle, assetLoading:
			return false, false
		case assetSound:
			if a.sound == nil {
				allSounds = false
			}
		case assetPlayer, assetStream:
			allSounds = false
		case assetFailed:
			return true, false
		}
	}
	return true, allSounds
}

func (im *InteractiveMusic) onAssetReady() {
	if im.closed {
		return
	}
	// Complete queued initial Play or PlayPlaylist once its clip's assets finish loading.
	if im.queuedStart != "" {
		if ready, _ := im.clipAssetsReady(im.queuedStart); ready {
			name := im.queuedStart
			isPlaylist := im.queuedPlaylist
			qsw := im.queuedSwitch
			im.queuedStart = ""
			im.queuedPlaylist = false
			im.queuedSwitch = nil

			im.startClipNow(name, isPlaylist)
			if qsw != nil {
				if qsw.custom {
					_ = im.SwitchToWith(qsw.target, qsw.tr)
				} else {
					_ = im.SwitchTo(qsw.target)
				}
			}
		}
		return
	}
	// If a pending transition was waiting for assets to finish loading so it could pre-schedule with StartAt, schedule it now.
	if im.pending != nil && !im.pending.waitForEnd && !im.pending.paused {
		now := audio.Now(im.m.cx)
		if im.pending.switchTime.After(now) {
			im.tryPreSchedulePending()
		}
	}
}

func (im *InteractiveMusic) lookupValidClip(clipName string) (*MusicClip, error) {
	c, ok := im.clips[clipName]
	if !ok {
		return nil, fmt.Errorf("sound: unknown music clip %q", clipName)
	}
	if len(clipPaths(c)) == 0 {
		return nil, fmt.Errorf("sound: music clip %q has no source or stems", clipName)
	}
	return c, nil
}

// Play starts playing clipName immediately. If clipName is empty and the piece defines a Playlist, Play starts the playlist instead.
func (im *InteractiveMusic) Play(clipName string) error {
	if im == nil || im.closed {
		return errors.New("sound: interactive music is closed")
	}
	if clipName == "" {
		if im.piece.Playlist != nil {
			return im.PlayPlaylist()
		}
		if len(im.piece.Clips) == 0 {
			return errors.New("sound: music piece has no clips")
		}
		return errors.New("sound: clip name is required")
	}
	if _, err := im.lookupValidClip(clipName); err != nil {
		return err
	}
	im.gen++
	im.cancelPending()
	im.stopAllImmediate()
	im.playlistActive = false
	im.queuedStart = ""
	im.queuedPlaylist = false
	im.queuedSwitch = nil
	im.beatOffset = 0
	im.lastBeat = -1

	if ready, _ := im.clipAssetsReady(clipName); !ready {
		im.queuedStart = clipName
		return nil
	}
	im.startClipNow(clipName, false)
	return nil
}

// PlayPlaylist starts playing the piece's clips in its configured playlist order (linear/sequential or deterministic shuffle) with optional crossfades.
func (im *InteractiveMusic) PlayPlaylist() error {
	if im == nil || im.closed {
		return errors.New("sound: interactive music is closed")
	}
	if len(im.piece.Clips) == 0 {
		return errors.New("sound: music piece has no clips")
	}
	for i := range im.piece.Clips {
		if len(clipPaths(&im.piece.Clips[i])) == 0 {
			return fmt.Errorf("sound: music clip %q has no source or stems", im.piece.Clips[i].Name)
		}
	}
	im.gen++
	im.cancelPending()
	im.stopAllImmediate()
	im.resetPlaylistOrder()
	im.playlistActive = true
	im.queuedStart = ""
	im.queuedPlaylist = false
	im.queuedSwitch = nil
	im.beatOffset = 0
	im.lastBeat = -1

	first := im.playlistOrder[0]
	if ready, _ := im.clipAssetsReady(first); !ready {
		im.queuedStart = first
		im.queuedPlaylist = true
		return nil
	}
	im.startClipNow(first, true)
	return nil
}

func (im *InteractiveMusic) startClipNow(clipName string, playlist bool) {
	c := im.clips[clipName]
	if c == nil || len(clipPaths(c)) == 0 {
		return
	}
	now := audio.Now(im.m.cx)
	loop := c.Loop
	if playlist {
		loop = false
	}
	ac := im.launchClip(c, loop, now, 0, 0)
	im.current = ac
	im.playlistActive = playlist
	im.clockAnchor = now
	im.clockBase = 0
	im.clockRunning = im.clockLive(ac)
	im.beatOffset = 0
	im.lastBeat = -1

	if playlist {
		im.armPlaylistAdvance(ac)
	} else if !loop && c.Next != "" {
		im.armClipContinuation(ac, c.Next, 0, false, musicEntry{})
	}

	im.syncBlocked()
	im.apply()
	im.fireDueBeats(now)
	im.armBeatTimer()
}

// SwitchTo transitions from the currently playing clip to clipName using the matching rule in the piece's Transitions table (exact from/to first, then "*" wildcard, or bar-synced with zero fade when no rule matches).
// If nothing is currently playing, SwitchTo starts clipName immediately.
func (im *InteractiveMusic) SwitchTo(clipName string) error {
	if im == nil || im.closed {
		return errors.New("sound: interactive music is closed")
	}
	if _, err := im.lookupValidClip(clipName); err != nil {
		return err
	}
	if im.current == nil {
		if im.queuedStart != "" {
			if im.queuedStart == clipName {
				im.queuedSwitch = nil
				return nil
			}
			im.queuedSwitch = &queuedSwitchReq{target: clipName}
			return nil
		}
		return im.Play(clipName)
	}
	tr := im.lookupTransition(im.current.name, clipName)
	return im.SwitchToWith(clipName, tr)
}

// SwitchToWith transitions to clipName using an explicit transition rule tr.
func (im *InteractiveMusic) SwitchToWith(clipName string, tr MusicTransition) error {
	if im == nil || im.closed {
		return errors.New("sound: interactive music is closed")
	}
	if _, err := im.lookupValidClip(clipName); err != nil {
		return err
	}
	if tr.Via != "" {
		if _, err := im.lookupValidClip(tr.Via); err != nil {
			return fmt.Errorf("sound: invalid via clip: %w", err)
		}
	}
	enter := tr.Enter
	switch enter {
	case "":
		enter = EnterStart
	case EnterStart, EnterSameTime, EnterSameBar:
	default:
		return fmt.Errorf("sound: unknown transition enter %q", tr.Enter)
	}
	if im.current == nil {
		if im.queuedStart != "" {
			im.queuedSwitch = &queuedSwitchReq{target: clipName, custom: true, tr: tr}
			return nil
		}
		return im.Play(clipName)
	}

	// Switching back to the already-playing clip cancels any pending switch away from it and restores the continuation queuing it dropped.
	if im.current.name == clipName && im.pending != nil {
		resume := im.pending.resume
		im.cancelPending()
		im.resumeContinuation(im.current, resume)
		return nil
	}
	if im.current.name == clipName && im.pending == nil {
		return nil
	}

	at := tr.At
	if at == "" {
		at = TransitionBar
	}
	fadeOut := secondsToDuration(tr.FadeOut)
	fadeIn := secondsToDuration(tr.FadeIn)

	// Already queued to the same destination with the same rule: keep it.
	if im.pending != nil && im.pending.to == clipName && im.pending.via == tr.Via &&
		im.pending.at == at && im.pending.enter == enter && im.pending.fadeOut == fadeOut && im.pending.fadeIn == fadeIn {
		return nil
	}

	resume := clipContinuation{playlist: im.playlistActive, target: im.current.nextTarget, fadeIn: im.current.nextFadeIn, via: im.current.nextVia, entry: im.current.nextEntry}
	if im.pending != nil {
		// Retargeting a queued switch: the continuation was already dropped by the first one.
		resume = im.pending.resume
	}
	im.playlistActive = false
	im.cancelPending()
	if im.current.stopEnd != nil {
		im.current.stopEnd()
		im.current.stopEnd = nil
	}
	im.current.endPaused = false
	im.current.endRemaining = 0
	im.current.endDeadline = time.Time{}
	im.current.endPlaylist = false
	// Cancel any pre-scheduled continuation on current (e.g., if switching mid-stinger).
	if im.current.nextClip != nil {
		im.current.nextClip.stopAndClose()
		im.current.nextClip = nil
	}
	im.current.nextTarget = ""
	im.current.nextVia = false
	im.current.nextEntry = musicEntry{}

	now := audio.Now(im.m.cx)
	switchTime, beatDelta, waitForEnd := im.computeSwitchTime(now, at)

	im.gen++
	p := &pendingTransition{
		gen:        im.gen,
		from:       im.current.name,
		to:         clipName,
		via:        tr.Via,
		at:         at,
		enter:      enter,
		fadeOut:    fadeOut,
		fadeIn:     fadeIn,
		switchTime: switchTime,
		beatDelta:  beatDelta,
		waitForEnd: waitForEnd,
		resume:     resume,
	}
	im.pending = p

	if waitForEnd {
		// Unknown duration on audio.Player: disable loop so OnEnd triggers the transition.
		for _, st := range im.current.stems {
			if st.player != nil {
				st.player.SetLoop(false)
			}
		}
		return nil
	}

	delay := switchTime.Sub(now)
	if at == TransitionImmediate {
		im.commitPending(p.gen)
		return nil
	}
	if !im.clockRunning {
		p.paused = true
		p.remaining = max(0, delay)
		return nil
	}
	if delay <= 0 {
		im.commitPending(p.gen)
		return nil
	}

	im.tryPreSchedulePending()
	gen := p.gen
	im.m.cx.Run(func() {
		p.timer = im.m.cx.AfterFunc(delay, func() {
			p.timer = nil
			im.commitPending(gen)
		})
	})
	return nil
}

func (im *InteractiveMusic) lookupTransition(from, to string) MusicTransition {
	var wildcard *MusicTransition
	for i := range im.piece.Transitions {
		t := &im.piece.Transitions[i]
		if t.To != to {
			continue
		}
		if t.From == from {
			return *t
		}
		if t.From == "*" && wildcard == nil {
			wildcard = t
		}
	}
	if wildcard != nil {
		return *wildcard
	}
	return MusicTransition{From: from, To: to, At: TransitionBar}
}

// Stinger plays clipName once over the current music at the next point at names: TransitionImmediate, TransitionBeat or TransitionBar, with empty meaning the At of the piece's MusicStinger for clipName, or TransitionBeat. The stinger plays on the music's group at its clip's stem volumes, while the current clip keeps playing at its level and Beat, Bar, OnBeat, OnBar and any pending transition carry on as if it were not there; the clip's Next is not followed.
//
// Where audio.CanSchedule is true and the clip's sources are loaded as sounds, the stinger is scheduled with audio.Voice.StartAt on the exact beat or bar; otherwise it starts through audio.Player on the nearest engine frame. It waits while the musical clock is paused and is stopped by Stop, Play and PlayPlaylist. Stinger returns an error for an unknown or looping clip, another point, or when no clip is playing.
func (im *InteractiveMusic) Stinger(clipName string, at TransitionAt) error {
	if im == nil || im.closed {
		return errors.New("sound: interactive music is closed")
	}
	c, err := im.lookupValidClip(clipName)
	if err != nil {
		return err
	}
	if c.Loop {
		return fmt.Errorf("sound: stinger clip %q loops", clipName)
	}
	if at == "" {
		at = TransitionBeat
		for _, st := range im.piece.Stingers {
			if st.Clip == clipName && st.At != "" {
				at = st.At
				break
			}
		}
	}
	switch at {
	case TransitionImmediate, TransitionBeat, TransitionBar:
	default:
		return fmt.Errorf("sound: stinger point %q is not immediate, beat or bar", at)
	}
	if im.current == nil {
		return errors.New("sound: no music clip is playing to play the stinger over")
	}
	now := audio.Now(im.m.cx)
	startTime, _, _ := im.computeSwitchTime(now, at)
	s := &activeStinger{clip: c, startTime: startTime}
	im.stingers = append(im.stingers, s)
	if !im.clockRunning {
		s.paused = true
		s.remaining = max(0, startTime.Sub(now))
		return nil
	}
	im.armStinger(s, now)
	im.apply()
	return nil
}

// armStinger schedules s on its start time when its clip's sounds are loaded, or arms a timer that starts it through audio.Player then.
func (im *InteractiveMusic) armStinger(s *activeStinger, now time.Time) {
	s.paused = false
	s.remaining = 0
	if _, useSounds := im.clipAssetsReady(s.clip.Name); useSounds {
		im.startStinger(s, s.startTime, now)
		return
	}
	delay := s.startTime.Sub(now)
	if delay <= 0 {
		im.startStinger(s, now, now)
		return
	}
	im.m.cx.Run(func() {
		s.timer = im.m.cx.AfterFunc(delay, func() {
			s.timer = nil
			if im.closed || !slices.Contains(im.stingers, s) {
				return
			}
			now := audio.Now(im.m.cx)
			im.startStinger(s, now, now)
			im.apply()
		})
	})
}

// startStinger launches s's clip at at and, for a scheduled clip, arms the timer that lets it go when its sound has played.
func (im *InteractiveMusic) startStinger(s *activeStinger, at, now time.Time) {
	s.ac = im.launchClip(s.clip, false, at, 0, 0)
	dur := s.ac.duration()
	if !s.ac.scheduled || dur <= 0 {
		return
	}
	if at.Before(now) {
		at = now
	}
	end := at.Add(dur).Sub(now)
	im.m.cx.Run(func() {
		s.end = im.m.cx.AfterFunc(end, func() {
			s.end = nil
			im.finishStinger(s)
		})
	})
}

// freezeStinger holds s, when it has not started yet, for the time left while the musical clock is paused.
func (im *InteractiveMusic) freezeStinger(s *activeStinger, now time.Time) {
	if s.paused || !s.startTime.After(now) {
		return
	}
	s.cancelTimers()
	if s.ac != nil {
		s.ac.stopAndClose()
		s.ac = nil
	}
	s.paused = true
	s.remaining = s.startTime.Sub(now)
}

// finishStinger stops s and forgets it.
func (im *InteractiveMusic) finishStinger(s *activeStinger) {
	if !slices.Contains(im.stingers, s) {
		return
	}
	im.stingers = slices.DeleteFunc(im.stingers, func(x *activeStinger) bool { return x == s })
	s.cancelTimers()
	s.ac.stopAndClose()
	if im.m != nil {
		im.m.syncBusDucking()
	}
}

// stopStingers stops every stinger: one already playing fades out over fade, and one still waiting is dropped.
func (im *InteractiveMusic) stopStingers(fade time.Duration) {
	if len(im.stingers) == 0 {
		return
	}
	now := audio.Now(im.m.cx)
	for _, s := range im.stingers {
		s.cancelTimers()
		if s.ac == nil {
			continue
		}
		if s.startTime.After(now) {
			s.ac.stopAndClose()
			continue
		}
		im.fadeOutClip(s.ac, fade)
	}
	im.stingers = nil
}

func (s *activeStinger) cancelTimers() {
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
	if s.end != nil {
		s.end()
		s.end = nil
	}
}

func (im *InteractiveMusic) safeBeat(d time.Duration) float64 {
	b := im.timing.Beat(d)
	if math.IsNaN(b) || math.IsInf(b, 0) {
		return 0
	}
	return b
}

func (im *InteractiveMusic) computeSwitchTime(now time.Time, at TransitionAt) (switchTime time.Time, beatDelta int, waitForEnd bool) {
	switch at {
	case TransitionImmediate:
		return now, int(math.Floor(im.clipBeat(im.current, im.trackPos(now)) + beatEpsilon)), false

	case TransitionBeat, TransitionBar:
		elapsed := im.trackPos(now)
		if start, end := im.current.loopBounds(); end > start && !im.current.region.isZero() {
			pos := im.nextLoopBoundary(elapsed, start, end, at)
			return im.trackEngineTime(now, pos), int(math.Round(im.clipBeat(im.current, pos))), false
		}
		next := im.nextBoundary(im.safeBeat(elapsed), at)
		return im.trackEngineTime(now, im.timing.Time(next)), int(math.Round(next)), false

	case TransitionClipEnd:
		start, endPos := im.current.loopBounds()
		if !im.current.loop {
			endPos = im.current.duration()
		}
		if endPos <= 0 {
			return now, 0, true
		}
		if elapsed := im.trackPos(now); im.current.loop && elapsed >= endPos {
			laps := (elapsed - start) / (endPos - start)
			endPos = start + (laps+1)*(endPos-start)
		}
		endTime := im.trackEngineTime(now, endPos)
		if endTime.Before(now) {
			endTime = now
		}
		endBeat := im.clipBeat(im.current, endPos)
		return endTime, int(math.Round(endBeat)), false
	}
	return now, 0, false
}

// tryPreSchedulePending pre-schedules the pending clip (and destination clip after a via stinger) on audio.Now with Voice.StartAt when audio.CanSchedule is true and sounds are loaded.
func (im *InteractiveMusic) tryPreSchedulePending() {
	p := im.pending
	if p == nil || p.paused || !audio.CanSchedule(im.m.cx) {
		return
	}
	if p.preScheduled == nil {
		firstClipName := p.to
		firstLoop := im.clips[p.to].Loop
		firstFadeIn := p.fadeIn
		if p.via != "" {
			firstClipName = p.via
			firstLoop = false // stingers always play once
			firstFadeIn = 0
		}
		ready, useSounds := im.clipAssetsReady(firstClipName)
		if !ready || !useSounds {
			return
		}
		var entry musicEntry
		if p.enter != EnterStart {
			entry = musicEntry{mode: p.enter, pos: im.clipPosition(im.current, p.switchTime)}
			// A Sound cannot start partway through, so a destination entered partway launches at the switch through audio.Player instead.
			if p.via == "" && im.entryOffset(im.clips[p.to], p.enter, entry.pos) > 0 {
				return
			}
		}
		ac := im.launchSoundClip(im.clips[firstClipName], firstLoop, p.switchTime, firstFadeIn)
		if p.via != "" {
			ac.nextTarget = p.to
			ac.nextFadeIn = p.fadeIn
			ac.nextVia = true
			ac.nextEntry = entry
		}
		p.preScheduled = ac
	}
	if p.via != "" && p.preScheduled != nil && p.preScheduled.nextClip == nil {
		if viaDur := p.preScheduled.duration(); viaDur > 0 {
			if destReady, destSounds := im.clipAssetsReady(p.to); destReady && destSounds {
				if e := p.preScheduled.nextEntry; e.mode == "" || e.mode == EnterStart || im.entryOffset(im.clips[p.to], e.mode, e.pos+viaDur) == 0 {
					destStart := p.switchTime.Add(viaDur)
					p.preScheduled.nextClip = im.launchSoundClip(im.clips[p.to], im.clips[p.to].Loop, destStart, p.fadeIn)
				}
			}
		}
	}
}

func (im *InteractiveMusic) commitPending(gen uint64) {
	if im.closed || im.pending == nil || im.pending.gen != gen {
		return
	}
	p := im.pending
	im.pending = nil
	if p.timer != nil {
		p.timer()
		p.timer = nil
	}

	now := audio.Now(im.m.cx)
	old := im.current
	anchor := p.switchTime
	if anchor.IsZero() || !audio.CanSchedule(im.m.cx) {
		anchor = now
	}

	// Read where the music has reached from the outgoing clip's clock before it resets, for a destination that keeps the playback position.
	var entry musicEntry
	var offset time.Duration
	beatDelta := p.beatDelta
	if p.enter != EnterStart && old != nil {
		entry = musicEntry{mode: p.enter, pos: im.clipPosition(old, anchor)}
		if p.via == "" && p.preScheduled == nil {
			dest := im.clips[p.to]
			offset = im.entryOffset(dest, p.enter, entry.pos)
			if offset > 0 && !anchor.Equal(now) {
				// A clip entered partway plays through audio.Player from now, whether the commit turn runs late or ahead of the audio clock, so it enters where the music has reached now and its clock starts now.
				anchor = now
				offset = im.entryOffset(dest, p.enter, im.clipPosition(old, now))
			}
			if offset > 0 {
				beatDelta = int(math.Round(im.clipBeat(old, im.trackPos(anchor)) - im.safeBeat(offset)))
			}
		}
	}

	// Move old clip to fading-out list.
	if old != nil {
		im.fadeOutClip(old, p.fadeOut)
	}

	// Determine the incoming clip: via stinger if set, else destination.
	var next *activeClip
	switch {
	case p.preScheduled != nil:
		next = p.preScheduled
	case p.via != "":
		next = im.launchClip(im.clips[p.via], false, p.switchTime, 0, 0)
		next.nextTarget = p.to
		next.nextFadeIn = p.fadeIn
		next.nextVia = true
	case offset > 0:
		next = im.launchClip(im.clips[p.to], im.clips[p.to].Loop, anchor, p.fadeIn, offset)
	default:
		next = im.launchClip(im.clips[p.to], im.clips[p.to].Loop, p.switchTime, p.fadeIn, 0)
	}

	im.current = next
	im.beatOffset += beatDelta
	im.clockAnchor = anchor
	im.clockBase = offset
	im.clockRunning = im.clockLive(next)

	// Start fade-in on incoming clip (when not a via stinger; via stinger plays at full level and destination receives fadeIn).
	if p.via == "" && p.fadeIn > 0 {
		im.startFadeIn(next, p.fadeIn)
	}

	// Arm continuation: either via -> destination, or clip's own Next.
	if p.via != "" {
		im.armClipContinuation(next, p.to, p.fadeIn, true, entry)
	} else if !next.loop && im.clips[next.name].Next != "" {
		im.armClipContinuation(next, im.clips[next.name].Next, 0, false, musicEntry{})
	}

	im.syncBlocked()
	im.apply()
	im.fireDueBeats(now)
	im.armBeatTimer()
}

func (im *InteractiveMusic) armClipContinuation(ac *activeClip, target string, fadeIn time.Duration, isVia bool, entry musicEntry) {
	if dest := im.clips[target]; dest == nil || len(clipPaths(dest)) == 0 {
		return
	}
	ac.nextTarget = target
	ac.nextFadeIn = fadeIn
	ac.nextVia = isVia
	ac.nextEntry = entry
	ac.endPlaylist = false
	if ac.duration() <= 0 {
		// Wait for Player OnLoad or OnEnd.
		return
	}
	rest := ac.firstPass()
	now := audio.Now(im.m.cx)
	endTime := ac.startTime.Add(rest)
	if ac.startTime.IsZero() {
		endTime = now.Add(rest)
	}
	delay := max(0, endTime.Sub(now))
	im.scheduleClipEnd(ac, delay, endTime)
}

func (im *InteractiveMusic) scheduleClipEnd(ac *activeClip, delay time.Duration, deadline time.Time) {
	if ac.stopEnd != nil {
		ac.stopEnd()
		ac.stopEnd = nil
	}
	if !im.clockRunning {
		ac.endPaused = true
		ac.endRemaining = max(0, delay)
		ac.endDeadline = time.Time{}
		if ac.nextClip != nil {
			ac.nextClip.stopAndClose()
			ac.nextClip = nil
		}
		return
	}
	ac.endPaused = false
	ac.endRemaining = 0
	ac.endDeadline = deadline
	now := audio.Now(im.m.cx)
	// If CanSchedule and nextClip wasn't pre-scheduled yet, pre-schedule it now for sample-exact handoff!
	if !ac.endPlaylist && ac.nextTarget != "" && ac.nextClip == nil && audio.CanSchedule(im.m.cx) && deadline.After(now) {
		if ready, useSounds := im.clipAssetsReady(ac.nextTarget); ready && useSounds {
			if dest := im.clips[ac.nextTarget]; im.handoffOffset(ac.nextEntry, ac, dest, deadline) == 0 {
				ac.nextClip = im.launchSoundClip(dest, dest.Loop, deadline, ac.nextFadeIn)
			}
		}
	}
	gen := im.gen
	im.m.cx.Run(func() {
		ac.stopEnd = im.m.cx.AfterFunc(delay, func() {
			ac.stopEnd = nil
			if im.closed || im.gen != gen || im.current != ac || !im.clockRunning {
				return
			}
			if ac.endPlaylist {
				if im.playlistActive {
					im.advancePlaylist(ac.endCrossfade, deadline)
				}
				return
			}
			im.handoffToNext(ac)
		})
	})
}

func (im *InteractiveMusic) handoffToNext(ac *activeClip) {
	if im.current != ac || ac.nextTarget == "" {
		return
	}
	target := ac.nextTarget
	fadeIn := ac.nextFadeIn
	pre := ac.nextClip
	deadline := ac.endDeadline
	entry := ac.nextEntry
	var offset time.Duration
	if dest := im.clips[target]; pre == nil && dest != nil {
		offset = im.handoffOffset(entry, ac, dest, im.handoffTime(ac, deadline))
	}
	ac.nextClip = nil
	ac.nextTarget = ""
	ac.nextEntry = musicEntry{}
	ac.endDeadline = time.Time{}
	ac.endPaused = false
	ac.endRemaining = 0

	dest := im.clips[target]
	if dest == nil || len(clipPaths(dest)) == 0 {
		if pre != nil {
			pre.stopAndClose()
		}
		ac.stopAndClose()
		im.current = nil
		im.clockRunning = false
		im.clockBase = 0
		im.syncBlocked()
		im.apply()
		return
	}

	now := audio.Now(im.m.cx)
	endTime := im.handoffTime(ac, deadline)
	anchor := endTime
	if !audio.CanSchedule(im.m.cx) {
		anchor = now
	}

	// Beat delta elapsed during ac.
	deltaBeats := max(0, int(math.Round(im.safeBeat(im.trackPos(endTime)))))
	if offset > 0 {
		// A clip entered partway plays through audio.Player from now, so it enters where the music has reached now, and the beat count carries over to its position.
		anchor = now
		offset = im.handoffOffset(entry, ac, dest, now)
		deltaBeats = int(math.Round(im.safeBeat(im.trackPos(now)) - im.safeBeat(offset)))
	}

	ac.stopAndClose()

	var next *activeClip
	switch {
	case pre != nil:
		next = pre
	case offset > 0:
		next = im.launchClip(dest, dest.Loop, anchor, fadeIn, offset)
	default:
		next = im.launchClip(dest, dest.Loop, endTime, fadeIn, 0)
	}
	im.current = next
	im.beatOffset += deltaBeats
	im.clockAnchor = anchor
	im.clockBase = offset
	im.clockRunning = im.clockLive(next)

	if fadeIn > 0 {
		im.startFadeIn(next, fadeIn)
	}
	if !next.loop && dest.Next != "" {
		im.armClipContinuation(next, dest.Next, 0, false, musicEntry{})
	}

	im.syncBlocked()
	im.apply()
	im.fireDueBeats(now)
	im.armBeatTimer()
}

// handoffTime returns when ac, the current clip, reaches the end its continuation waits for: deadline when one is armed, else the end of its first pass, else now.
func (im *InteractiveMusic) handoffTime(ac *activeClip, deadline time.Time) time.Time {
	if !deadline.IsZero() {
		return deadline
	}
	if ac.duration() > 0 && !ac.startTime.IsZero() {
		return ac.startTime.Add(ac.firstPass())
	}
	return audio.Now(im.m.cx)
}

// clipPosition returns where ac, the current clip, has reached in its sources at t: the musical clock's position, wrapped into the part it repeats when it loops.
func (im *InteractiveMusic) clipPosition(ac *activeClip, t time.Time) time.Duration {
	pos := im.trackPos(t)
	start, end := ac.loopBounds()
	return wrapLoop(pos, start, end)
}

// clipLength returns the length of c's longest source, or 0 while no source's length is known.
func (im *InteractiveMusic) clipLength(c *MusicClip) time.Duration {
	var dur time.Duration
	for _, p := range clipPaths(c) {
		a := im.assets[p]
		if a == nil {
			continue
		}
		d := a.duration
		if a.sound != nil {
			d = a.sound.Duration()
		}
		dur = max(dur, d)
	}
	return dur
}

// entryOffset returns where clip c starts playing when it continues music that has reached pos, as mode says: 0 for EnterStart, pos for EnterSameTime, and pos's bar and whole beat for EnterSameBar, each wrapped into the part c repeats, or modulo its length, when that is known.
func (im *InteractiveMusic) entryOffset(c *MusicClip, mode TransitionEnter, pos time.Duration) time.Duration {
	if pos <= 0 || c == nil {
		return 0
	}
	dur := im.clipLength(c)
	region := im.clipRegion(c)
	start, loopEnd := region.bounds(dur)
	switch mode {
	case EnterSameTime:
	case EnterSameBar:
		beat := math.Floor(im.safeBeat(pos) + beatEpsilon)
		if !region.isZero() {
			beat = im.loopBar(beat, start, loopEnd)
		} else if dur > 0 {
			end := im.safeBeat(dur) + beatEpsilon
			_, inBar := im.timing.Bar(end)
			if bars := math.Round(end - inBar); bars >= 1 {
				beat = math.Mod(beat, bars)
			}
		}
		pos = im.timing.Time(beat)
	default:
		return 0
	}
	return max(0, wrapLoop(pos, start, loopEnd))
}

// handoffOffset returns where dest enters at t when ac, the current clip, hands off to it carrying entry: the music entry continues has gone on under ac since ac started.
func (im *InteractiveMusic) handoffOffset(entry musicEntry, ac *activeClip, dest *MusicClip, t time.Time) time.Duration {
	if entry.mode == "" || entry.mode == EnterStart {
		return 0
	}
	return im.entryOffset(dest, entry.mode, entry.pos+max(0, im.trackPos(t)-ac.offset))
}

func (im *InteractiveMusic) armPlaylistAdvance(ac *activeClip) {
	if !im.playlistActive || len(im.playlistOrder) == 0 {
		return
	}
	if ac.duration() <= 0 {
		// Will be armed on OnLoad or triggered on OnEnd.
		return
	}
	dur := ac.firstPass()
	var cf time.Duration
	if im.piece.Playlist != nil {
		cf = secondsToDuration(im.piece.Playlist.Crossfade)
	}
	if cf > dur/2 {
		cf = dur / 2
	}
	ac.endPlaylist = true
	ac.endCrossfade = cf
	now := audio.Now(im.m.cx)
	nextStart := ac.startTime.Add(dur - cf)
	if ac.startTime.IsZero() {
		nextStart = now.Add(dur - cf)
	}
	delay := max(0, nextStart.Sub(now))
	im.scheduleClipEnd(ac, delay, nextStart)
}

func (im *InteractiveMusic) advancePlaylist(crossfade time.Duration, startAt time.Time) {
	if !im.playlistActive || len(im.playlistOrder) == 0 {
		return
	}
	prevName := ""
	if im.current != nil {
		prevName = im.current.name
	}
	im.playlistIndex++
	if im.playlistIndex >= len(im.playlistOrder) {
		im.playlistIndex = 0
		if im.playlistRNG != nil && len(im.playlistOrder) > 1 {
			shuffleStrings(im.playlistRNG, im.playlistOrder, prevName)
		}
	}
	nextName := im.playlistOrder[im.playlistIndex]
	dest := im.clips[nextName]
	if dest == nil || len(clipPaths(dest)) == 0 {
		return
	}
	now := audio.Now(im.m.cx)
	if startAt.Before(now) {
		startAt = now
	}
	old := im.current
	deltaBeats := 0
	if old != nil {
		deltaBeats = max(0, int(math.Round(im.safeBeat(im.trackPos(startAt)))))
		im.fadeOutClip(old, crossfade)
	}
	next := im.launchClip(dest, false, startAt, crossfade, 0)
	im.current = next
	im.beatOffset += deltaBeats
	im.clockAnchor = startAt
	im.clockBase = 0
	im.clockRunning = im.clockLive(next)
	if crossfade > 0 {
		im.startFadeIn(next, crossfade)
	}
	im.armPlaylistAdvance(next)
	im.syncBlocked()
	im.apply()
	im.fireDueBeats(now)
	im.armBeatTimer()
}

func (im *InteractiveMusic) clipAllStreamable(c *MusicClip) bool {
	if im.m == nil || im.m.rt == nil || c == nil {
		return false
	}
	paths := clipPaths(c)
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		a := im.assets[p]
		if a != nil && a.state == assetStream {
			continue
		}
		if im.canStreamPath(p, im.rawResolveSource(p)) {
			continue
		}
		return false
	}
	return true
}

// launchClip starts c at startTime, offset into its sources. When software output is enabled and c's stems are streamable, they launch as a single sample-locked MultiStemStream voice in bounded RAM. Otherwise, a Sound plays from its start when CanSchedule is true, or falls back to audio.Player.
func (im *InteractiveMusic) launchClip(c *MusicClip, loop bool, startTime time.Time, fadeIn, offset time.Duration) *activeClip {
	if im.clipAllStreamable(c) {
		if ac := im.launchStreamClip(c, loop, startTime, fadeIn, max(0, offset)); ac != nil {
			return ac
		}
	}
	_, useSounds := im.clipAssetsReady(c.Name)
	if useSounds && offset <= 0 {
		return im.launchSoundClip(c, loop, startTime, fadeIn)
	}
	return im.launchPlayerClip(c, loop, startTime, fadeIn, max(0, offset))
}

func (im *InteractiveMusic) launchStreamClip(c *MusicClip, loop bool, startTime time.Time, fadeIn, offset time.Duration) *activeClip {
	paths := clipPaths(c)
	streams := make([]AudioStream, 0, len(paths))
	closeAll := func() {
		for _, st := range streams {
			_ = st.Close()
		}
	}
	stems := make([]*activeStem, len(paths))
	vols := make([]float32, len(paths))
	for i, p := range paths {
		var rawSrc audio.Source
		if a := im.assets[p]; a != nil {
			rawSrc = a.src
		} else {
			rawSrc = im.rawResolveSource(p)
		}
		st, err := im.openClipStemStream(p, rawSrc)
		if err != nil {
			closeAll()
			return nil
		}
		streams = append(streams, st)
		var dur time.Duration
		if frames := st.Frames(); frames > 0 && st.SampleRate() > 0 {
			dur = time.Duration(math.Round(float64(frames) / float64(st.SampleRate()) * float64(time.Second)))
			if a := im.assets[p]; a != nil {
				a.duration = dur
			}
		}
		stems[i] = &activeStem{path: p, source: rawSrc, duration: dur}
		vols[i] = im.stemVolumeOf(c.Name, i)
	}

	region := im.launchRegion(c, loop)
	loopStart, loopEnd := streamFrame(region.start, im.m.rt.sampleRate), streamFrame(region.end, im.m.rt.sampleRate)
	ms, err := NewMultiStemStream(streams, MultiStemOptions{
		OutputSampleRate: im.m.rt.sampleRate,
		OutputChannels:   im.m.rt.channels,
		RingBytes:        im.ringBytes,
		Loop:             loop,
		LoopStart:        loopStart,
		LoopEnd:          loopEnd,
		InitialVolumes:   vols,
	})
	if err != nil {
		closeAll()
		return nil
	}
	if offset > 0 && ms.SampleRate() > 0 {
		seek := offset
		if !region.isZero() {
			var dur time.Duration
			for _, st := range stems {
				dur = max(dur, st.duration)
			}
			start, end := region.bounds(dur)
			seek = wrapLoop(offset, start, end)
		}
		targetFrame := int64(math.Round(seek.Seconds() * float64(ms.SampleRate())))
		if total := ms.Frames(); total > 0 && targetFrame >= total {
			targetFrame %= total
		}
		if targetFrame > 0 {
			_ = ms.SeekFrame(targetFrame)
		}
	}

	level := float32(1)
	if fadeIn > 0 {
		level = 0
	}
	baseGain := im.m.baseGain(im.Group)
	duck := im.m.busDuckGain(im.Group)
	vol := baseGain * duck * level
	pan := im.m.effectivePan(0)

	ac := &activeClip{
		name:        c.Name,
		loop:        loop,
		region:      region,
		offset:      offset,
		startTime:   startTime,
		level:       level,
		stems:       stems,
		rtMultiStem: ms,
	}
	p, err := im.m.rt.startAudioStreamVoice(ms, im.Group, vol, pan, loop, loopStart, loopEnd, im.ringBytes, func(streamErr error) {
		im.m.cx.Post(func() {
			if im.closed {
				return
			}
			if im.OnError != nil {
				im.OnError(&MusicError{Source: stems[0].source, Err: streamErr})
			}
		})
	})
	if err != nil || p == nil {
		_ = ms.Close()
		return nil
	}
	ac.rtVoice = p
	if baseGain <= 0 {
		p.SetPaused(true)
	} else {
		for _, st := range ac.stems {
			st.playing = true
		}
	}
	return ac
}

func (im *InteractiveMusic) launchSoundClip(c *MusicClip, loop bool, startTime time.Time, fadeIn time.Duration) *activeClip {
	paths := clipPaths(c)
	level := float32(1)
	if fadeIn > 0 {
		level = 0
	}
	ac := &activeClip{
		name:      c.Name,
		loop:      loop,
		region:    im.launchRegion(c, loop),
		scheduled: true,
		startTime: startTime,
		level:     level,
		stems:     make([]*activeStem, len(paths)),
	}
	g := im.m.gain(im.Group)
	for i, p := range paths {
		a := im.assets[p]
		var src audio.Source
		if a != nil {
			src = a.src
		} else {
			src = im.resolveSource(p)
		}
		st := &activeStem{path: p, source: src}
		if a != nil && a.sound != nil {
			st.duration = a.sound.Duration()
			vol := g * level * im.stemVolumeOf(c.Name, i)
			st.pb = a.sound.Play(audio.Voice{
				Volume:    vol,
				Muted:     vol <= 0,
				StartAt:   startTime,
				Loop:      loop,
				LoopStart: ac.region.start,
				LoopEnd:   ac.region.end,
			})
			st.playing = true
		} else {
			st.done = true
		}
		ac.stems[i] = st
	}
	return ac
}

func (im *InteractiveMusic) launchPlayerClip(c *MusicClip, loop bool, startTime time.Time, fadeIn, offset time.Duration) *activeClip {
	paths := clipPaths(c)
	level := float32(1)
	if fadeIn > 0 {
		level = 0
	}
	ac := &activeClip{
		name:      c.Name,
		loop:      loop,
		region:    im.launchRegion(c, loop),
		offset:    offset,
		startTime: startTime,
		level:     level,
		stems:     make([]*activeStem, len(paths)),
	}
	im.m.cx.Run(func() {
		for i, p := range paths {
			var src audio.Source
			if a := im.assets[p]; a != nil {
				src = a.src
			} else {
				src = im.resolveSource(p)
			}
			st := &activeStem{path: p, source: src}
			stem := st
			stemIdx := i
			st.player = audio.NewPlayer(im.m.cx, src, audio.PlayerOptions{
				LoopStart: ac.region.start,
				LoopEnd:   ac.region.end,
				OnLoad: func(dur time.Duration) {
					stem.duration = dur
					if a := im.assets[stem.path]; a != nil && dur > 0 {
						a.duration = dur
					}
					if start, end := ac.region.bounds(dur); dur > 0 && ac.offset >= end && stem.player != nil {
						// The clip entered past this stem's end because its length was not known yet; wrap into it as a loop does.
						stem.player.Seek(wrapLoop(ac.offset, start, end))
					}
					if im.closed || im.current != ac {
						return
					}
					if stemIdx == 0 && dur > 0 {
						if im.playlistActive {
							im.armPlaylistAdvance(ac)
						} else if ac.nextTarget != "" {
							im.armClipContinuation(ac, ac.nextTarget, ac.nextFadeIn, ac.nextVia, ac.nextEntry)
						}
					}
				},
				OnEnd: func() {
					stem.playing = false
					stem.blocked = false
					stem.done = true
					im.syncBlocked()
					im.m.syncBusDucking()
					if im.closed {
						return
					}
					if i := slices.IndexFunc(im.stingers, func(s *activeStinger) bool { return s.ac == ac }); i >= 0 {
						if ac.finished() {
							im.finishStinger(im.stingers[i])
						}
						return
					}
					if im.current != ac || stemIdx != 0 {
						return
					}
					if im.pending != nil && im.pending.waitForEnd {
						im.commitPending(im.pending.gen)
						return
					}
					if im.playlistActive {
						var cf time.Duration
						if im.piece.Playlist != nil {
							cf = secondsToDuration(im.piece.Playlist.Crossfade)
						}
						im.advancePlaylist(cf, audio.Now(im.m.cx))
						return
					}
					if ac.nextTarget != "" {
						im.handoffToNext(ac)
					}
				},
				OnError: func(err error) {
					im.handleStemError(stem, err)
				},
			})
			st.player.SetLoop(loop)
			if offset > 0 {
				st.player.Seek(offset)
			}
			ac.stems[i] = st
		}
	})
	return ac
}

func (im *InteractiveMusic) handleStemError(st *activeStem, err error) {
	if st.done {
		return
	}
	if errors.Is(err, audio.NotAllowed) {
		st.playing = false
		st.blocked = true
		im.syncBlocked()
		im.m.syncBusDucking()
		return
	}
	st.playing = false
	st.blocked = false
	st.done = true
	im.syncBlocked()
	im.m.syncBusDucking()
	if im.OnError != nil {
		im.OnError(&MusicError{Source: st.source, Err: err})
	}
}

func (im *InteractiveMusic) startFadeIn(ac *activeClip, fade time.Duration) {
	if ac.stopFade != nil {
		ac.stopFade()
		ac.stopFade = nil
	}
	if fade <= 0 {
		ac.level = 1
		im.apply()
		return
	}
	ac.level = 0
	im.m.cx.Run(func() {
		ac.stopFade = im.m.cx.Animate(fade, core.Linear, func(progress float64) {
			ac.level = float32(progress)
			if progress >= 1 {
				ac.level = 1
				ac.stopFade = nil
			}
			im.apply()
		})
	})
	im.apply()
}

func (im *InteractiveMusic) fadeOutClip(ac *activeClip, fade time.Duration) {
	if ac == nil {
		return
	}
	if ac.stopEnd != nil {
		ac.stopEnd()
		ac.stopEnd = nil
	}
	if ac.nextClip != nil {
		ac.nextClip.stopAndClose()
		ac.nextClip = nil
	}
	if ac.stopFade != nil {
		ac.stopFade()
		ac.stopFade = nil
	}
	if fade <= 0 {
		ac.stopAndClose()
		return
	}
	ac.fadeFrom = ac.level
	im.out = append(im.out, ac)
	im.m.cx.Run(func() {
		ac.stopFade = im.m.cx.Animate(fade, core.Linear, func(progress float64) {
			ac.level = ac.fadeFrom * float32(1-progress)
			if progress >= 1 {
				ac.level = 0
				ac.stopFade = nil
				ac.stopAndClose()
				im.removeOut(ac)
			}
			im.apply()
		})
	})
}

func (im *InteractiveMusic) removeOut(ac *activeClip) {
	im.out = slices.DeleteFunc(im.out, func(o *activeClip) bool { return o == ac })
}

func (im *InteractiveMusic) cancelPending() {
	if im.pending == nil {
		return
	}
	p := im.pending
	im.pending = nil
	if p.timer != nil {
		p.timer()
		p.timer = nil
	}
	if p.preScheduled != nil {
		p.preScheduled.stopAndClose()
		p.preScheduled = nil
	}
	if p.waitForEnd && im.current != nil && im.current.loop {
		for _, st := range im.current.stems {
			if st.player != nil {
				st.player.SetLoop(true)
			}
		}
	}
}

// resumeContinuation re-arms ac's playlist advance or Next/stinger handoff after a pending switch away from it is cancelled.
func (im *InteractiveMusic) resumeContinuation(ac *activeClip, c clipContinuation) {
	switch {
	case c.playlist:
		im.playlistActive = true
		im.armPlaylistAdvance(ac)
	case c.target != "":
		im.armClipContinuation(ac, c.target, c.fadeIn, c.via, c.entry)
	}
}

func (im *InteractiveMusic) stopAllImmediate() {
	if im.beatTimer != nil {
		im.beatTimer()
		im.beatTimer = nil
	}
	if im.current != nil {
		im.current.stopAndClose()
		im.current = nil
	}
	im.stopStingers(0)
	for _, o := range im.out {
		o.stopAndClose()
	}
	im.out = nil
	im.clockRunning = false
	im.clockBase = 0
}

func (ac *activeClip) duration() time.Duration {
	var dur time.Duration
	for _, st := range ac.stems {
		if st.duration > dur {
			dur = st.duration
		}
	}
	return dur
}

// firstPass returns how long ac plays before it first reaches the end of its sources, from the offset it started at.
func (ac *activeClip) firstPass() time.Duration {
	return max(0, ac.duration()-ac.offset)
}

// finished reports whether every stem of ac has stopped.
func (ac *activeClip) finished() bool {
	for _, st := range ac.stems {
		if !st.done {
			return false
		}
	}
	return true
}

func (ac *activeClip) stopAndClose() {
	if ac == nil {
		return
	}
	if ac.stopFade != nil {
		ac.stopFade()
		ac.stopFade = nil
	}
	if ac.stopEnd != nil {
		ac.stopEnd()
		ac.stopEnd = nil
	}
	if ac.nextClip != nil {
		ac.nextClip.stopAndClose()
		ac.nextClip = nil
	}
	if ac.rtVoice != nil {
		ac.rtVoice.Stop()
		ac.rtVoice = nil
	}
	ac.rtMultiStem = nil
	for _, st := range ac.stems {
		st.done = true
		st.playing = false
		st.blocked = false
		if st.pb != nil {
			st.pb.Stop()
			st.pb = nil
		}
		if st.player != nil {
			st.player.Close()
			st.player = nil
		}
	}
}

// Stop stops playback, fading out over fade (or immediately when fade <= 0) and cancelling any queued transition or playlist auto-advance.
func (im *InteractiveMusic) Stop(fade time.Duration) {
	if im == nil {
		return
	}
	im.gen++
	im.playlistActive = false
	im.queuedStart = ""
	im.queuedPlaylist = false
	im.queuedSwitch = nil
	im.cancelPending()
	if im.beatTimer != nil {
		im.beatTimer()
		im.beatTimer = nil
	}
	im.clockRunning = false
	im.clockBase = 0
	if fade <= 0 {
		im.stopAllImmediate()
		im.syncBlocked()
		if im.m != nil {
			im.m.syncBusDucking()
		}
		return
	}
	// Snapshot clips already fading out before fadeOutClip appends current.
	existingOut := slices.Clone(im.out)
	if im.current != nil {
		old := im.current
		im.current = nil
		im.fadeOutClip(old, fade)
	}
	im.stopStingers(fade)
	// Also fade any clips already in out over the new fade duration.
	for _, o := range existingOut {
		if o.stopFade != nil {
			o.stopFade()
			o.stopFade = nil
		}
		o.fadeFrom = o.level
		clip := o
		im.m.cx.Run(func() {
			clip.stopFade = im.m.cx.Animate(fade, core.Linear, func(progress float64) {
				clip.level = clip.fadeFrom * float32(1-progress)
				if progress >= 1 {
					clip.level = 0
					clip.stopFade = nil
					clip.stopAndClose()
					im.removeOut(clip)
				}
				im.apply()
			})
		})
	}
	im.syncBlocked()
	im.apply()
}

// Close stops playback immediately, closes all loaded sounds and players, cancels stem fades, and detaches from the mixer.
func (im *InteractiveMusic) Close() {
	if im == nil || im.closed {
		return
	}
	im.Stop(0)
	for k, stop := range im.stemFades {
		if stop != nil {
			stop()
		}
		delete(im.stemFades, k)
	}
	im.closed = true
	im.closeAssets()
	if im.m != nil {
		im.m.interactive = slices.DeleteFunc(im.m.interactive, func(x interactiveEntry) bool { return x.owner == im })
		im.m.syncBusDucking()
	}
}

// SetStemVolume sets stem index's volume on clipName immediately, clamped to [0, 1]. NaN is ignored.
// Volumes set before clipName starts playing are preserved and applied when it starts.
func (im *InteractiveMusic) SetStemVolume(clipName string, index int, volume float32) {
	if im == nil || volume != volume {
		return
	}
	vols := im.stemVols[clipName]
	if index < 0 || index >= len(vols) {
		return
	}
	key := stemKey{clip: clipName, index: index}
	if stop := im.stemFades[key]; stop != nil {
		stop()
		delete(im.stemFades, key)
	}
	vols[index] = min(max(volume, 0), 1)
	im.apply()
}

// FadeStemVolume smoothly fades stem index's volume on clipName to volume (clamped to [0, 1]) over fade.
// When fade <= 0, it behaves like SetStemVolume. NaN is ignored.
func (im *InteractiveMusic) FadeStemVolume(clipName string, index int, volume float32, fade time.Duration) {
	if im == nil || im.closed || volume != volume {
		return
	}
	if fade <= 0 {
		im.SetStemVolume(clipName, index, volume)
		return
	}
	vols := im.stemVols[clipName]
	if index < 0 || index >= len(vols) {
		return
	}
	target := min(max(volume, 0), 1)
	key := stemKey{clip: clipName, index: index}
	if stop := im.stemFades[key]; stop != nil {
		stop()
		delete(im.stemFades, key)
	}
	start := vols[index]
	if start == target {
		return
	}
	im.m.cx.Run(func() {
		im.stemFades[key] = im.m.cx.Animate(fade, core.Linear, func(progress float64) {
			vols[index] = start + (target-start)*float32(progress)
			if progress >= 1 {
				vols[index] = target
				delete(im.stemFades, key)
			}
			im.apply()
		})
	})
}

// StemVolume returns stem index's current mix level on clipName in [0, 1] (1 until changed, 0 for unknown clips or indices).
func (im *InteractiveMusic) StemVolume(clipName string, index int) float32 {
	if im == nil {
		return 0
	}
	vols := im.stemVols[clipName]
	if index < 0 || index >= len(vols) {
		return 0
	}
	return vols[index]
}

func (im *InteractiveMusic) stemVolumeOf(clipName string, index int) float32 {
	vols := im.stemVols[clipName]
	if index < 0 || index >= len(vols) {
		return 1
	}
	return vols[index]
}

// OnBeat registers fn to run on each whole beat (0, 1, 2, ...) as playback advances.
// The returned function unregisters fn.
func (im *InteractiveMusic) OnBeat(fn func(beat int)) (stop func()) {
	if im == nil || fn == nil {
		return func() {}
	}
	im.nextListenerID++
	id := im.nextListenerID
	im.beatListeners = append(im.beatListeners, beatListener{id: id, fn: fn})
	if im.clockRunning && im.beatTimer == nil {
		im.armBeatTimer()
	}
	return func() {
		im.beatListeners = slices.DeleteFunc(im.beatListeners, func(l beatListener) bool { return l.id == id })
	}
}

// OnBar registers fn to run on each bar downbeat (0, 1, 2, ...) as playback advances.
// The returned function unregisters fn.
func (im *InteractiveMusic) OnBar(fn func(bar int)) (stop func()) {
	if im == nil || fn == nil {
		return func() {}
	}
	im.nextListenerID++
	id := im.nextListenerID
	im.barListeners = append(im.barListeners, barListener{id: id, fn: fn})
	if im.clockRunning && im.beatTimer == nil {
		im.armBeatTimer()
	}
	return func() {
		im.barListeners = slices.DeleteFunc(im.barListeners, func(l barListener) bool { return l.id == id })
	}
}

// CurrentClip returns the name of the clip currently playing (or queued to start), or empty when stopped.
func (im *InteractiveMusic) CurrentClip() string {
	if im == nil {
		return ""
	}
	if im.current != nil {
		return im.current.name
	}
	return im.queuedStart
}

// PendingClip returns the target clip name of a pending transition, or empty when no transition is queued.
func (im *InteractiveMusic) PendingClip() string {
	if im == nil {
		return ""
	}
	if im.pending != nil {
		return im.pending.to
	}
	if im.queuedSwitch != nil {
		return im.queuedSwitch.target
	}
	return ""
}

// Playing reports whether adaptive music is currently active (playing or starting).
func (im *InteractiveMusic) Playing() bool {
	if im == nil || im.closed {
		return false
	}
	return im.current != nil || im.queuedStart != ""
}

// Beat returns the current beat position from the piece's BeatTiming on audio.Now (0 when stopped).
func (im *InteractiveMusic) Beat() float64 {
	if im == nil || im.current == nil {
		return 0
	}
	now := audio.Now(im.m.cx)
	if !im.current.region.isZero() {
		return float64(im.beatOffset) + im.clipBeat(im.current, im.trackPos(now))
	}
	return float64(im.beatOffset) + im.timing.Beat(im.trackPos(now))
}

// Bar returns the current bar index (counted from 0) and beats into that bar.
func (im *InteractiveMusic) Bar() (bar int, inBar float64) {
	if im == nil || im.current == nil {
		return 0, 0
	}
	return im.timing.Bar(im.Beat())
}

// Blocked reports whether any active audio player is waiting for Mixer.Unblock after audio.NotAllowed.
// Read in a computation, it subscribes to changes like Music.Blocked.
func (im *InteractiveMusic) Blocked() bool {
	if im == nil || im.blocked == nil {
		return false
	}
	return im.blocked.Get()
}

func (im *InteractiveMusic) syncBlocked() {
	if im == nil || im.blocked == nil {
		return
	}
	blocked := false
	if im.current != nil {
		for _, st := range im.current.stems {
			if st.blocked {
				blocked = true
				break
			}
		}
	}
	if im.blocked.GetUntracked() != blocked {
		im.blocked.Set(blocked)
	}
}

func (im *InteractiveMusic) unblock() bool {
	any := false
	clearClip := func(ac *activeClip) {
		if ac == nil {
			return
		}
		for _, st := range ac.stems {
			if st.blocked {
				st.blocked = false
				any = true
			}
		}
	}
	clearClip(im.current)
	for _, o := range im.out {
		clearClip(o)
	}
	for _, s := range im.stingers {
		clearClip(s.ac)
	}
	return any
}

func (im *InteractiveMusic) activeForDucking() bool {
	if im == nil || im.closed {
		return false
	}
	hasLive := func(ac *activeClip) bool {
		if ac == nil {
			return false
		}
		if ac.rtVoice != nil && !ac.rtVoice.endedUntracked(nil) {
			return true
		}
		for _, st := range ac.stems {
			if st.playing && !st.done && !st.blocked {
				return true
			}
		}
		return false
	}
	if hasLive(im.current) {
		return true
	}
	for _, o := range im.out {
		if hasLive(o) {
			return true
		}
	}
	for _, s := range im.stingers {
		if hasLive(s.ac) {
			return true
		}
	}
	return false
}

func (im *InteractiveMusic) apply() {
	if im == nil || im.closed || im.m == nil {
		return
	}
	baseGain := im.m.baseGain(im.Group)
	duck := im.m.busDuckGain(im.Group)
	now := audio.Now(im.m.cx)

	// Pause/resume the musical clock, pending transitions, and clip continuations/playlists with the mixer's pause/background/suspend state when the current clip plays through audio.Player. A scheduled clip keeps its clock running instead (see clockLive).
	resumedClock := false
	if im.current != nil {
		live := im.clockLive(im.current)
		if !live && im.clockRunning {
			im.clockBase = im.trackPos(now)
			im.clockRunning = false
			if im.beatTimer != nil {
				im.beatTimer()
				im.beatTimer = nil
			}
			if p := im.pending; p != nil && !p.waitForEnd && !p.paused {
				p.paused = true
				p.remaining = max(0, p.switchTime.Sub(now))
				if p.timer != nil {
					p.timer()
					p.timer = nil
				}
				if p.preScheduled != nil {
					p.preScheduled.stopAndClose()
					p.preScheduled = nil
				}
			}
			if cur := im.current; cur.stopEnd != nil {
				cur.stopEnd()
				cur.stopEnd = nil
				cur.endPaused = true
				cur.endRemaining = max(0, cur.endDeadline.Sub(now))
				cur.endDeadline = time.Time{}
				if cur.nextClip != nil {
					cur.nextClip.stopAndClose()
					cur.nextClip = nil
				}
			}
			for _, s := range im.stingers {
				im.freezeStinger(s, now)
			}
		} else if live && !im.clockRunning {
			im.clockAnchor = now
			im.clockRunning = true
			resumedClock = true
			if p := im.pending; p != nil && !p.waitForEnd && p.paused {
				p.paused = false
				p.switchTime = now.Add(p.remaining)
				if p.remaining <= 0 {
					im.commitPending(p.gen)
				} else {
					im.tryPreSchedulePending()
					gen := p.gen
					delay := p.remaining
					im.m.cx.Run(func() {
						p.timer = im.m.cx.AfterFunc(delay, func() {
							p.timer = nil
							im.commitPending(gen)
						})
					})
				}
			} else if cur := im.current; cur != nil && cur.endPaused {
				rem := cur.endRemaining
				cur.endPaused = false
				cur.endRemaining = 0
				if rem <= 0 {
					if cur.endPlaylist && im.playlistActive {
						im.advancePlaylist(cur.endCrossfade, now)
					} else if cur.nextTarget != "" {
						im.handoffToNext(cur)
					}
				} else {
					im.scheduleClipEnd(cur, rem, now.Add(rem))
				}
			}
			for _, s := range slices.Clone(im.stingers) {
				if s.paused && slices.Contains(im.stingers, s) {
					s.startTime = now.Add(s.remaining)
					im.armStinger(s, now)
				}
			}
		}
	}

	im.applyClip(im.current, baseGain, duck)
	for _, o := range im.out {
		im.applyClip(o, baseGain, duck)
	}
	if im.pending != nil && im.pending.preScheduled != nil {
		im.applyClip(im.pending.preScheduled, baseGain, duck)
		if im.pending.preScheduled.nextClip != nil {
			im.applyClip(im.pending.preScheduled.nextClip, baseGain, duck)
		}
	}
	if im.current != nil && im.current.nextClip != nil {
		im.applyClip(im.current.nextClip, baseGain, duck)
	}
	for _, s := range im.stingers {
		im.applyClip(s.ac, baseGain, duck)
	}
	im.stingers = slices.DeleteFunc(im.stingers, func(s *activeStinger) bool {
		if s.ac == nil || !s.ac.finished() {
			return false
		}
		s.cancelTimers()
		s.ac.stopAndClose()
		return true
	})
	im.m.syncBusDucking()
	if resumedClock && !im.closed && im.current != nil && im.clockRunning {
		im.fireDueBeats(now)
		im.armBeatTimer()
	}
}

func (im *InteractiveMusic) applyClip(ac *activeClip, baseGain, duck float32) {
	if ac == nil {
		return
	}
	if ac.rtVoice != nil {
		if !ac.loop && ac.rtVoice.endedUntracked(nil) {
			for _, st := range ac.stems {
				st.playing = false
				st.done = true
			}
			return
		}
		if ac.rtMultiStem != nil {
			for i := range ac.stems {
				ac.rtMultiStem.SetStemVolume(i, im.stemVolumeOf(ac.name, i))
			}
		}
		if baseGain <= 0 {
			ac.rtVoice.SetPaused(true)
			ac.rtVoice.SetVolume(0)
			for _, st := range ac.stems {
				st.playing = false
			}
			return
		}
		ac.rtVoice.SetPaused(false)
		ac.rtVoice.SetVolume(baseGain * duck * ac.level)
		ac.rtVoice.SetPan(im.m.effectivePan(0))
		for _, st := range ac.stems {
			st.playing = true
		}
		return
	}
	for i, st := range ac.stems {
		if st.done {
			continue
		}
		vol := baseGain * duck * ac.level * im.stemVolumeOf(ac.name, i)
		if st.pb != nil {
			if core.Untracked(im.m.cx, st.pb.Ended) {
				st.playing = false
				st.done = true
				continue
			}
			st.pb.SetVolume(vol)
			continue
		}
		if st.player != nil {
			if baseGain <= 0 {
				if st.playing {
					st.player.Pause()
					st.playing = false
				}
				continue
			}
			st.player.SetMuted(vol <= 0)
			if vol > 0 {
				st.player.SetVolume(vol)
			}
			if st.blocked {
				continue
			}
			if !st.playing {
				st.player.Play(nil)
				st.playing = true
			}
		}
	}
}

// clockLive reports whether the musical clock advances while ac is the current clip. A scheduled clip keeps playing on the audio clock in silence while its group is silenced (paused, backgrounded, suspended or at volume 0), because audio.Playback cannot pause, so its clock, pending transitions and end handoffs keep running to stay in step with the audio. A clip playing through audio.Player pauses with its group, and so does its clock.
func (im *InteractiveMusic) clockLive(ac *activeClip) bool {
	return (ac != nil && ac.scheduled) || im.m.baseGain(im.Group) > 0
}

func (im *InteractiveMusic) trackPos(now time.Time) time.Duration {
	if !im.clockRunning {
		return im.clockBase
	}
	return im.clockBase + max(0, now.Sub(im.clockAnchor))
}

func (im *InteractiveMusic) trackEngineTime(now time.Time, pos time.Duration) time.Time {
	if !im.clockRunning {
		return now.Add(pos - im.clockBase)
	}
	return im.clockAnchor.Add(pos - im.clockBase)
}

func (im *InteractiveMusic) fireDueBeats(now time.Time) {
	if im.current == nil || !im.clockRunning {
		return
	}
	curTotalBeat := float64(im.beatOffset) + im.clipBeat(im.current, im.trackPos(now))
	if math.IsNaN(curTotalBeat) || math.IsInf(curTotalBeat, 0) || curTotalBeat > 1e9 {
		return
	}
	whole := int(math.Floor(curTotalBeat + beatEpsilon))
	if whole < 0 {
		return
	}
	if im.lastBeat < 0 {
		im.lastBeat = whole - 1
	}
	if im.m.baseGain(im.Group) <= 0 {
		// A silenced scheduled clip keeps its clock running; skip the beats it passes so gameplay callbacks stay quiet while paused and resume in step rather than in a burst.
		im.lastBeat = max(im.lastBeat, whole)
		return
	}
	gen := im.gen
	for b := im.lastBeat + 1; b <= whole; b++ {
		im.lastBeat = b
		if len(im.beatListeners) > 0 {
			for _, l := range slices.Clone(im.beatListeners) {
				l.fn(b)
				if im.closed || im.current == nil || im.gen != gen {
					return
				}
			}
		}
		if len(im.barListeners) > 0 {
			if bar, inBar := im.timing.Bar(float64(b)); !math.IsNaN(inBar) && math.Abs(inBar) < 1e-6 {
				for _, l := range slices.Clone(im.barListeners) {
					l.fn(bar)
					if im.closed || im.current == nil || im.gen != gen {
						return
					}
				}
			}
		}
	}
}

func (im *InteractiveMusic) armBeatTimer() {
	if im.beatTimer != nil {
		im.beatTimer()
		im.beatTimer = nil
	}
	if im.closed || im.current == nil || !im.clockRunning {
		return
	}
	if len(im.beatListeners) == 0 && len(im.barListeners) == 0 {
		return
	}
	now := audio.Now(im.m.cx)
	curLocalBeat := im.clipBeat(im.current, im.trackPos(now))
	nextTotal := im.lastBeat + 1
	minTotal := im.beatOffset + int(math.Floor(curLocalBeat+beatEpsilon)) + 1
	if nextTotal < minTotal {
		nextTotal = minTotal
	}
	nextLocal := float64(nextTotal - im.beatOffset)
	targetTime := im.trackEngineTime(now, im.clipTime(im.current, nextLocal))
	delay := targetTime.Sub(now)
	if delay <= 0 {
		delay = time.Nanosecond
	}
	gen := im.gen
	im.m.cx.Run(func() {
		im.beatTimer = im.m.cx.AfterFunc(delay, func() {
			im.beatTimer = nil
			if im.closed || im.gen != gen || im.current == nil || !im.clockRunning {
				return
			}
			im.fireDueBeats(audio.Now(im.m.cx))
			if !im.closed && im.gen == gen && im.current != nil && im.clockRunning {
				im.armBeatTimer()
			}
		})
	})
}

func secondsToDuration(sec float32) time.Duration {
	f := float64(sec)
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0
	}
	ns := math.Round(f * float64(time.Second))
	if ns >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return time.Duration(ns)
}
