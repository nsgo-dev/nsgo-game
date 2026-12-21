package voice

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

// EventKind identifies a speaking-state notification emitted by Client.
type EventKind uint8

const (
	// EventSpeakingStart is emitted when a remote peer begins producing audible voice frames.
	EventSpeakingStart EventKind = iota
	// EventSpeakingStop is emitted when a remote peer stops speaking (end-of-talk marker or silence hold expires).
	EventSpeakingStop
)

// String returns a human-readable event name.
func (k EventKind) String() string {
	switch k {
	case EventSpeakingStart:
		return "speaking-start"
	case EventSpeakingStop:
		return "speaking-stop"
	default:
		return "unknown"
	}
}

// Event reports a speaking indicator transition for a peer.
type Event struct {
	Kind    EventKind
	Peer    netplay.PeerID
	Channel ChannelKind
}

// SpatialMode selects how Client spatializes remote peer voices when mixing into pkg/sound.
type SpatialMode uint8

const (
	// SpatialAuto infers 2D/3D spatialization from each peer's received ChannelKind
	// (ChannelProximity2D -> 2D, ChannelProximity3D -> 3D, Global/Team/Party -> centered).
	SpatialAuto SpatialMode = iota
	// SpatialNone disables positional spatialization and plays all peers centered at their gain.
	SpatialNone
	// Spatial2D spatializes all remote peers using Listener2D / Playback2D.
	Spatial2D
	// Spatial3D spatializes all remote peers using Listener3D / Playback3D (and optional AcousticEngine).
	Spatial3D
)

// ClientConfig configures a local VoIP voice Client.
type ClientConfig struct {
	// Transport is the client-side netplay.Transport (typically router.Sub(netplay.KindVoice)
	// or a direct transport).
	Transport netplay.Transport
	// ServerPeer is the destination PeerID for outgoing voice datagrams (such as the relay server's
	// PeerID). When 0, packets are sent to netplay.PeerBroadcast (suitable for direct P2P or 2-peer loopback).
	ServerPeer netplay.PeerID
	// Capture is the optional local microphone CaptureSource. Leave nil for receive-only clients.
	Capture CaptureSource
	// Codec is the speech codec used for outgoing frames (defaults to NewIMAADPCMCodec(16000, 320)).
	Codec Codec
	// Channel selects the initial outgoing ChannelKind (default ChannelGlobal).
	Channel ChannelKind
	// GroupID selects the initial outgoing TeamID or PartyID when Channel is ChannelTeam or ChannelParty.
	GroupID uint32
	// VAD configures the voice activity detector used when PushToTalk is disabled and DisableVAD is false.
	VAD VADConfig
	// DisableVAD bypasses voice activity detection so every captured frame transmits while unmuted
	// (and PTT is either disabled or active).
	DisableVAD bool
	// NoiseGate configures the optional input noise gate.
	NoiseGate NoiseGateConfig
	// EnableNoiseGate runs NoiseGate ahead of VAD and encoding.
	EnableNoiseGate bool
	// Jitter configures the per-peer adaptive JitterBuffer created for each remote speaker.
	Jitter JitterConfig
	// SpatialMode controls how remote peer voices are spatialized in pkg/sound (default SpatialAuto).
	SpatialMode SpatialMode
	// Now provides a deterministic monotonic clock for jitter buffer arrival timestamps.
	// When nil, time.Since(start) is used.
	Now func() time.Duration
	// SpeakingHoldFrames is the number of consecutive silent playout frames after voice audio
	// before EventSpeakingStop is emitted (default 4).
	SpeakingHoldFrames int
	// OnEvent is an optional synchronous callback invoked whenever EventSpeakingStart or
	// EventSpeakingStop fires. Events are also queued for NextEvent().
	OnEvent func(Event)
}

// ClientStats reports packet and audio counters for Client.
type ClientStats struct {
	PacketsSent     uint64
	PacketsReceived uint64
	PacketsDropped  uint64
	DecodeErrors    uint64
}

const clientEventRingSize = 64

type remotePeer struct {
	id          netplay.PeerID
	jitter      *JitterBuffer
	lastChannel ChannelKind
	codecRate   int
	muted       bool
	gain        float32

	// Spatial parameters.
	pos2D         math2d.Vec2
	opts2D        sound.Spatial2DOptions
	occ2D         float32
	occCutoff2D   float32
	pos3D         sound.Vec3
	opts3D        sound.Spatial3DOptions
	acousticCache sound.AcousticState
	acousticDirty bool

	// Speaking indicator tracking.
	speaking      bool
	silentStreak  int
	endOfTalkSeen bool

	// Direct SoftwareMixer rendering state (pre-allocated for 0-alloc MixInto).
	voice         *sound.SoftwareVoice
	voiceRate     int
	voiceChannels int
	frameBuf      []float32
	frameLen      int
	framePos      float64
	hasFrame      bool
	mixScratch    []float32

	// Attached sound.Mixer live streaming playback state.
	stream     *sound.PCMStream
	effect     *sound.Effect
	pb2D       *sound.Playback2D
	pb3D       *sound.Playback3D
	pbPlain    bool
	streamMode SpatialMode
}

// Client manages local voice capture, push-to-talk, mute/deafen, VAD/noise gate, speech encoding,
// per-peer jitter buffering with PLC, speaking indicators, and 2D/3D spatial playback into pkg/sound.
//
// Steady-state StepCapture, PollRecv, and MixInto perform zero heap allocations once peers and
// buffers are primed.
type Client struct {
	tx         netplay.Transport
	serverPeer netplay.PeerID
	capture    CaptureSource
	codec      Codec
	codecs     [256]Codec

	channel ChannelKind
	groupID uint32

	muted        bool
	deafened     bool
	pttEnabled   bool
	pttActive    bool
	disableVAD   bool
	useNoiseGate bool
	vad          *VAD
	noiseGate    *NoiseGate
	localActive  bool

	jitterCfg    JitterConfig
	spatialMode  SpatialMode
	listener2D   sound.Listener2D
	listener3D   sound.Listener3D
	acoustics    *sound.AcousticEngine
	speakingHold int
	now          func() time.Duration
	startTime    time.Time
	onEvent      func(Event)

	// Pre-allocated capture & packetization buffers.
	capRawBuf     []float32
	capMonoBuf    []float32
	capFill       int
	encodePayload []byte
	wireBuf       []byte
	decodeBuf     []float32
	txSeq         uint32
	txTimestamp   uint32

	// Remote peers keyed by PeerID plus sorted slice for deterministic zero-alloc iteration.
	peers    map[netplay.PeerID]*remotePeer
	peerList []*remotePeer

	// Attached sound.Mixer (optional, for live StreamEffect + Playback2D/Playback3D).
	attachedMixer *sound.Mixer
	attachedGroup string
	pumpBuf       []float32

	// Bounded speaking event ring.
	events    [clientEventRingSize]Event
	eventHead int
	eventCnt  int

	stats ClientStats
}

// NewClient creates a VoIP Client configured by cfg.
func NewClient(cfg ClientConfig) *Client {
	codec := cfg.Codec
	if codec == nil {
		codec = NewIMAADPCMCodec(DefaultSampleRate, DefaultFrameSamples)
	}
	sr := codec.SampleRate()
	fs := codec.FrameSamples()

	vadCfg := cfg.VAD
	if vadCfg.SampleRate <= 0 {
		vadCfg.SampleRate = sr
	}
	gateCfg := cfg.NoiseGate
	if gateCfg.SampleRate <= 0 {
		gateCfg.SampleRate = sr
	}
	jCfg := cfg.Jitter
	if jCfg.SampleRate <= 0 {
		jCfg.SampleRate = sr
	}
	if jCfg.FrameSamples <= 0 {
		jCfg.FrameSamples = fs
	}
	jCfg = resolveJitterConfig(jCfg)

	hold := cfg.SpeakingHoldFrames
	if hold <= 0 {
		hold = 4
	}
	ch := cfg.Channel
	if !ch.Valid() {
		ch = ChannelGlobal
	}

	c := &Client{
		tx:            cfg.Transport,
		serverPeer:    cfg.ServerPeer,
		capture:       cfg.Capture,
		codec:         codec,
		channel:       ch,
		groupID:       cfg.GroupID,
		disableVAD:    cfg.DisableVAD,
		useNoiseGate:  cfg.EnableNoiseGate,
		vad:           NewVAD(vadCfg),
		noiseGate:     NewNoiseGate(gateCfg),
		jitterCfg:     jCfg,
		spatialMode:   cfg.SpatialMode,
		speakingHold:  hold,
		now:           cfg.Now,
		startTime:     time.Now(),
		onEvent:       cfg.OnEvent,
		capRawBuf:     make([]float32, fs*2),
		capMonoBuf:    make([]float32, fs),
		encodePayload: make([]byte, MaxPacketPayloadBytes),
		wireBuf:       make([]byte, PacketHeaderSize+MaxPacketPayloadBytes),
		decodeBuf:     make([]float32, MaxFrameSamples),
		pumpBuf:       make([]float32, fs),
		peers:         make(map[netplay.PeerID]*remotePeer),
	}
	c.RegisterCodec(NewIMAADPCMCodec(sr, fs))
	c.RegisterCodec(NewPCM16Codec(sr, fs))
	c.RegisterCodec(codec)
	return c
}

func (c *Client) currentTime() time.Duration {
	if c.now != nil {
		return c.now()
	}
	return time.Since(c.startTime)
}

// RegisterCodec registers codec for decoding incoming packets carrying codec.ID().
func (c *Client) RegisterCodec(codec Codec) {
	if c == nil || codec == nil || codec.ID() == 0 {
		return
	}
	c.codecs[codec.ID()] = codec
}

// SetCapture replaces the local CaptureSource. Passing nil disables capture.
func (c *Client) SetCapture(src CaptureSource) {
	if c == nil {
		return
	}
	c.capture = src
	c.capFill = 0
}

// SetMuted mutes or unmutes local microphone transmission.
func (c *Client) SetMuted(muted bool) {
	if c == nil {
		return
	}
	c.muted = muted
}

// Muted reports whether local microphone transmission is muted.
func (c *Client) Muted() bool {
	return c != nil && c.muted
}

// SetDeafened suppresses all received remote voice playback and also mutes local
// transmission while deafened. Un-deafening restores playback and respects Muted().
func (c *Client) SetDeafened(deafened bool) {
	if c == nil {
		return
	}
	c.deafened = deafened
	c.syncAttachedVolumes()
}

// Deafened reports whether the client is currently deafened.
func (c *Client) Deafened() bool {
	return c != nil && c.deafened
}

// SetPushToTalk configures push-to-talk mode. When enabled is true, local voice only
// transmits while active is true (and neither muted nor deafened); when enabled is false,
// VAD (or continuous transmission when DisableVAD is set) controls transmission.
func (c *Client) SetPushToTalk(enabled, active bool) {
	if c == nil {
		return
	}
	c.pttEnabled = enabled
	c.pttActive = active
}

// PushToTalk returns whether push-to-talk is enabled and whether the PTT key is active.
func (c *Client) PushToTalk() (enabled, active bool) {
	if c == nil {
		return false, false
	}
	return c.pttEnabled, c.pttActive
}

// SetChannel updates the outgoing ChannelKind and GroupID (TeamID or PartyID).
func (c *Client) SetChannel(ch ChannelKind, groupID uint32) {
	if c == nil || !ch.Valid() {
		return
	}
	c.channel = ch
	c.groupID = groupID
}

// Channel returns the outgoing ChannelKind and GroupID.
func (c *Client) Channel() (ChannelKind, uint32) {
	if c == nil {
		return ChannelGlobal, 0
	}
	return c.channel, c.groupID
}

// SetSpatialMode sets how Client spatializes remote voices (SpatialAuto, SpatialNone, Spatial2D, Spatial3D).
func (c *Client) SetSpatialMode(mode SpatialMode) {
	if c == nil {
		return
	}
	c.spatialMode = mode
}

// SpatialMode returns c's configured SpatialMode.
func (c *Client) SpatialMode() SpatialMode {
	if c == nil {
		return SpatialAuto
	}
	return c.spatialMode
}

// SetListener2D updates the 2D listener used for 2D proximity spatialization and refreshes
// any attached sound.Mixer Playback2D handles.
func (c *Client) SetListener2D(l sound.Listener2D) {
	if c == nil {
		return
	}
	c.listener2D = l
	if c.attachedMixer != nil {
		c.attachedMixer.SetListener2D(l)
	}
	for _, p := range c.peerList {
		if p.pb2D != nil {
			p.pb2D.SetListener(l)
		}
	}
}

// Listener2D returns c's active 2D listener.
func (c *Client) Listener2D() sound.Listener2D {
	if c == nil {
		return sound.Listener2D{}
	}
	return c.listener2D
}

// SetListener3D updates the 3D listener used for 3D proximity spatialization and refreshes
// any attached sound.Mixer Playback3D handles.
func (c *Client) SetListener3D(l sound.Listener3D) {
	if c == nil {
		return
	}
	c.listener3D = l
	if c.attachedMixer != nil {
		c.attachedMixer.SetListener3D(l)
	}
	for _, p := range c.peerList {
		p.acousticDirty = true
	}
}

// Listener3D returns c's active 3D listener.
func (c *Client) Listener3D() sound.Listener3D {
	if c == nil {
		return sound.Listener3D{}
	}
	return c.listener3D
}

// SetAcoustics installs an optional sound.AcousticEngine used for 3D occlusion, obstruction,
// and low-pass filtering during SoftwareMixer MixInto calls (and on an attached sound.Mixer).
func (c *Client) SetAcoustics(ae *sound.AcousticEngine) {
	if c == nil {
		return
	}
	c.acoustics = ae
	if c.attachedMixer != nil {
		c.attachedMixer.SetAcoustics(ae)
	}
	for _, p := range c.peerList {
		p.acousticDirty = true
	}
}

// RefreshAcoustics marks all peers' cached 3D acoustic occlusion states dirty so the next
// MixInto re-evaluates them against the installed AcousticEngine (useful when doors or walls move).
func (c *Client) RefreshAcoustics() {
	if c == nil {
		return
	}
	for _, p := range c.peerList {
		p.acousticDirty = true
	}
}

func (c *Client) ensurePeer(id netplay.PeerID) *remotePeer {
	if p := c.peers[id]; p != nil {
		return p
	}
	p := &remotePeer{
		id:            id,
		jitter:        NewJitterBuffer(c.jitterCfg),
		codecRate:     c.jitterCfg.SampleRate,
		gain:          1,
		acousticDirty: true,
		acousticCache: sound.AcousticState{DirectGain: 1, WetSendGain: 1},
		frameBuf:      make([]float32, c.jitterCfg.FrameSamples),
	}
	c.peers[id] = p
	c.peerList = append(c.peerList, p)
	slices.SortFunc(c.peerList, func(a, b *remotePeer) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	return p
}

// RemovePeer drops all jitter buffer, spatial, and playback resources for peer.
func (c *Client) RemovePeer(peer netplay.PeerID) {
	if c == nil {
		return
	}
	p := c.peers[peer]
	if p == nil {
		return
	}
	if p.speaking {
		p.speaking = false
		c.emitEvent(Event{Kind: EventSpeakingStop, Peer: peer, Channel: p.lastChannel})
	}
	c.stopPeerAttached(p)
	delete(c.peers, peer)
	idx := slices.IndexFunc(c.peerList, func(r *remotePeer) bool { return r.id == peer })
	if idx >= 0 {
		c.peerList = slices.Delete(c.peerList, idx, idx+1)
	}
}

// SetPeerMuted locally mutes or unmutes a specific remote peer.
func (c *Client) SetPeerMuted(peer netplay.PeerID, muted bool) {
	if c == nil || peer == 0 {
		return
	}
	p := c.ensurePeer(peer)
	p.muted = muted
	c.syncPeerAttached(p)
}

// PeerMuted reports whether peer is locally muted.
func (c *Client) PeerMuted(peer netplay.PeerID) bool {
	if c == nil {
		return false
	}
	if p := c.peers[peer]; p != nil {
		return p.muted
	}
	return false
}

// SetPeerGain sets the local linear volume multiplier for peer (default 1, negative/NaN clamps to 0).
func (c *Client) SetPeerGain(peer netplay.PeerID, gain float32) {
	if c == nil || peer == 0 {
		return
	}
	if gain != gain || gain < 0 || math.IsInf(float64(gain), 0) {
		gain = 0
	}
	p := c.ensurePeer(peer)
	p.gain = gain
	c.syncPeerAttached(p)
}

// PeerGain returns the local linear volume multiplier for peer (1 until set).
func (c *Client) PeerGain(peer netplay.PeerID) float32 {
	if c == nil {
		return 0
	}
	if p := c.peers[peer]; p != nil {
		return p.gain
	}
	return 1
}

// SetPeerPosition2D updates peer's 2D world position for 2D spatialization and attached Playback2D.
func (c *Client) SetPeerPosition2D(peer netplay.PeerID, pos math2d.Vec2) {
	if c == nil || peer == 0 {
		return
	}
	p := c.ensurePeer(peer)
	p.pos2D = pos
	if p.pb2D != nil {
		p.pb2D.SetPosition(pos)
	}
}

// SetPeerOcclusion2D updates peer's 2D occlusion factor in [0, 1] and low-pass cutoff in hertz.
func (c *Client) SetPeerOcclusion2D(peer netplay.PeerID, factor, cutoffHz float32) {
	if c == nil || peer == 0 {
		return
	}
	if factor != factor || factor < 0 || math.IsInf(float64(factor), 0) {
		factor = 0
	} else if factor > 1 {
		factor = 1
	}
	if cutoffHz != cutoffHz || cutoffHz < 0 || math.IsInf(float64(cutoffHz), 0) {
		cutoffHz = 0
	}
	p := c.ensurePeer(peer)
	p.occ2D = factor
	p.occCutoff2D = cutoffHz
	if p.pb2D != nil {
		p.pb2D.SetOcclusion(factor, cutoffHz)
	}
}

// SetPeerSpatial2DOptions updates peer's per-source 2D spatialization options.
func (c *Client) SetPeerSpatial2DOptions(peer netplay.PeerID, opts sound.Spatial2DOptions) {
	if c == nil || peer == 0 {
		return
	}
	p := c.ensurePeer(peer)
	p.opts2D = opts
	if p.pb2D != nil {
		p.pb2D.SetOptions(opts)
	}
}

// SetPeerPosition3D updates peer's 3D world position for 3D spatialization and attached Playback3D.
func (c *Client) SetPeerPosition3D(peer netplay.PeerID, pos sound.Vec3) {
	if c == nil || peer == 0 {
		return
	}
	p := c.ensurePeer(peer)
	if p.pos3D != pos {
		p.pos3D = pos
		p.acousticDirty = true
	}
	if p.pb3D != nil {
		p.pb3D.SetPosition(pos)
	}
}

// SetPeerSpatial3DOptions updates peer's per-source 3D spatialization options.
func (c *Client) SetPeerSpatial3DOptions(peer netplay.PeerID, opts sound.Spatial3DOptions) {
	if c == nil || peer == 0 {
		return
	}
	p := c.ensurePeer(peer)
	if p.opts3D != opts {
		p.opts3D = opts
		p.acousticDirty = true
	}
	if p.pb3D != nil {
		p.pb3D.SetOptions(opts)
	}
}

// IsSpeaking reports whether remote peer is currently speaking.
func (c *Client) IsSpeaking(peer netplay.PeerID) bool {
	if c == nil {
		return false
	}
	if p := c.peers[peer]; p != nil {
		return p.speaking
	}
	return false
}

// LocalSpeaking reports whether the local client transmitted speech on its most recent capture frame.
func (c *Client) LocalSpeaking() bool {
	return c != nil && c.localActive
}

// PeerJitterStats returns the JitterStats for remote peer, or (zero, false) if peer has not been seen.
func (c *Client) PeerJitterStats(peer netplay.PeerID) (JitterStats, bool) {
	if c == nil {
		return JitterStats{}, false
	}
	if p := c.peers[peer]; p != nil {
		return p.jitter.Stats(), true
	}
	return JitterStats{}, false
}

// Stats returns a snapshot of c's send/receive counters.
func (c *Client) Stats() ClientStats {
	if c == nil {
		return ClientStats{}
	}
	return c.stats
}

// NextEvent pops the next queued speaking indicator Event without blocking or allocating.
func (c *Client) NextEvent() (Event, bool) {
	if c == nil || c.eventCnt == 0 {
		return Event{}, false
	}
	ev := c.events[c.eventHead]
	c.eventHead = (c.eventHead + 1) % clientEventRingSize
	c.eventCnt--
	return ev, true
}

func (c *Client) emitEvent(ev Event) {
	if c.eventCnt < clientEventRingSize {
		idx := (c.eventHead + c.eventCnt) % clientEventRingSize
		c.events[idx] = ev
		c.eventCnt++
	} else {
		// Drop oldest when ring is full.
		c.events[c.eventHead] = ev
		c.eventHead = (c.eventHead + 1) % clientEventRingSize
	}
	if c.onEvent != nil {
		c.onEvent(ev)
	}
}

// AttachMixer attaches a real-time sound.Mixer (with EnableSoftwareOutput active) so Client
// feeds each remote peer's decoded audio into a live sound.PCMStream backed by Playback2D,
// Playback3D, or non-spatial StreamEffect playback in group. Passing nil detaches.
func (c *Client) AttachMixer(mixer *sound.Mixer, group string) {
	if c == nil {
		return
	}
	for _, p := range c.peerList {
		c.stopPeerAttached(p)
	}
	c.attachedMixer = mixer
	if group == "" {
		group = "voice"
	}
	c.attachedGroup = group
	if mixer != nil && c.acoustics != nil {
		mixer.SetAcoustics(c.acoustics)
	}
}

// PeerPlayback2D returns the live sound.Playback2D for peer when attached to a sound.Mixer in 2D mode.
func (c *Client) PeerPlayback2D(peer netplay.PeerID) *sound.Playback2D {
	if c == nil {
		return nil
	}
	if p := c.peers[peer]; p != nil {
		return p.pb2D
	}
	return nil
}

// PeerPlayback3D returns the live sound.Playback3D for peer when attached to a sound.Mixer in 3D mode.
func (c *Client) PeerPlayback3D(peer netplay.PeerID) *sound.Playback3D {
	if c == nil {
		return nil
	}
	if p := c.peers[peer]; p != nil {
		return p.pb3D
	}
	return nil
}

// Close stops any attached live sound.Playback2D/Playback3D handles and closes peer streams.
func (c *Client) Close() {
	if c == nil {
		return
	}
	for _, p := range c.peerList {
		c.stopPeerAttached(p)
	}
}

func (c *Client) stopPeerAttached(p *remotePeer) {
	if p.pb2D != nil {
		p.pb2D.Stop()
		p.pb2D = nil
	}
	if p.pb3D != nil {
		p.pb3D.Stop()
		p.pb3D = nil
	}
	if p.effect != nil {
		p.effect.Close()
		p.effect = nil
	}
	if p.stream != nil {
		p.stream.Close()
		p.stream = nil
	}
	p.pbPlain = false
}

func (c *Client) effectivePeerSpatialMode(p *remotePeer) SpatialMode {
	if c.spatialMode != SpatialAuto {
		return c.spatialMode
	}
	switch p.lastChannel {
	case ChannelProximity2D:
		return Spatial2D
	case ChannelProximity3D:
		return Spatial3D
	default:
		return SpatialNone
	}
}

func (c *Client) ensurePeerAttached(p *remotePeer) {
	if c.attachedMixer == nil || !c.attachedMixer.SoftwareOutputEnabled() {
		return
	}
	mode := c.effectivePeerSpatialMode(p)
	if p.stream != nil && p.streamMode == mode {
		if (mode == Spatial2D && p.pb2D != nil && !p.pb2D.Ended()) ||
			(mode == Spatial3D && p.pb3D != nil && !p.pb3D.Ended()) ||
			(mode == SpatialNone && p.pbPlain) {
			return
		}
	}
	c.stopPeerAttached(p)

	capFrames := max(p.codecRate/2, c.jitterCfg.FrameSamples*8)
	p.stream = sound.NewPCMStream(p.codecRate, 1, capFrames)
	p.effect = c.attachedMixer.StreamEffect(p.stream, c.attachedGroup, 1)
	p.streamMode = mode

	vol := p.gain
	if c.deafened || p.muted {
		vol = 0
	}
	v := audio.Voice{Volume: vol, Muted: vol <= 0}

	switch mode {
	case Spatial2D:
		opts := p.opts2D
		opts.Occlusion = p.occ2D
		opts.OcclusionCutoffHz = p.occCutoff2D
		p.pb2D = p.effect.Play2DOptions(c.listener2D, p.pos2D, v, opts, sound.PlayOptions{})
	case Spatial3D:
		p.pb3D = p.effect.Play3D(p.pos3D, v, p.opts3D)
	default:
		p.pbPlain = p.effect.Play(v)
	}
}

func (c *Client) syncPeerAttached(p *remotePeer) {
	if c.attachedMixer == nil || p.stream == nil {
		return
	}
	// If muted/deafened or gain changed, recreate/update the live voice cleanly.
	if p.pb2D != nil {
		p.pb2D.SetPosition(p.pos2D)
		p.pb2D.SetOcclusion(p.occ2D, p.occCutoff2D)
	}
	if p.pb3D != nil {
		p.pb3D.SetPosition(p.pos3D)
	}
}

func (c *Client) syncAttachedVolumes() {
	if c.attachedMixer == nil {
		return
	}
	for _, p := range c.peerList {
		c.syncPeerAttached(p)
	}
}

// StepCapture drains all complete speech frames available from CaptureSource, applies the
// optional noise gate, mute/deafen/PTT/VAD gating, encodes each active frame, and transmits
// it over Transport on netplay.ChannelUnreliable. Returns the number of packets sent.
// Steady-state calls perform zero heap allocations.
func (c *Client) StepCapture() int {
	if c == nil || c.capture == nil || c.tx == nil || c.codec == nil {
		return 0
	}
	ch := c.capture.Channels()
	if ch <= 0 {
		ch = 1
	}
	fs := c.codec.FrameSamples()
	if len(c.capMonoBuf) < fs {
		c.capMonoBuf = make([]float32, fs)
	}
	if len(c.capRawBuf) < fs*ch {
		c.capRawBuf = make([]float32, fs*ch)
	}

	sent := 0
	for {
		need := fs - c.capFill
		if need <= 0 {
			need = fs
			c.capFill = 0
		}
		rawDst := c.capRawBuf[:need*ch]
		readFrames, err := c.capture.Read(rawDst)
		if err != nil || readFrames <= 0 {
			break
		}
		if readFrames > need {
			readFrames = need
		}
		// Downmix interleaved capture samples to mono into capMonoBuf.
		if ch == 1 {
			copy(c.capMonoBuf[c.capFill:c.capFill+readFrames], rawDst[:readFrames])
		} else {
			invCh := float32(1.0) / float32(ch)
			for f := range readFrames {
				var sum float32
				base := f * ch
				for k := range ch {
					sum += rawDst[base+k]
				}
				c.capMonoBuf[c.capFill+f] = sum * invCh
			}
		}
		c.capFill += readFrames
		if c.capFill < fs {
			break
		}
		c.capFill = 0

		frame := c.capMonoBuf[:fs]
		c.txTimestamp += uint32(fs)

		// Local mute or deafen suppresses transmission completely.
		if c.muted || c.deafened {
			if c.localActive {
				c.sendEndOfTalk()
				c.localActive = false
			}
			continue
		}

		if c.useNoiseGate {
			c.noiseGate.Process(frame)
		}

		var transmit bool
		if c.pttEnabled {
			transmit = c.pttActive
		} else if c.disableVAD {
			transmit = true
		} else {
			transmit = c.vad.Process(frame)
		}

		if !transmit {
			if c.localActive {
				c.sendEndOfTalk()
				c.localActive = false
			}
			continue
		}

		c.localActive = true
		nPayload, err := c.codec.Encode(c.encodePayload, frame)
		if err != nil {
			continue
		}
		pkt := Packet{
			Version:   PacketVersion,
			Codec:     c.codec.ID(),
			Channel:   c.channel,
			Speaker:   c.tx.LocalID(),
			Sequence:  c.txSeq,
			Timestamp: c.txTimestamp,
			GroupID:   c.groupID,
			Payload:   c.encodePayload[:nPayload],
		}
		nWire, err := EncodePacket(c.wireBuf, pkt)
		if err != nil {
			continue
		}
		c.txSeq++
		if err := c.tx.Send(c.serverPeer, netplay.ChannelUnreliable, c.wireBuf[:nWire]); err == nil {
			c.stats.PacketsSent++
			sent++
		}
	}
	return sent
}

func (c *Client) sendEndOfTalk() {
	pkt := Packet{
		Version:   PacketVersion,
		Codec:     c.codec.ID(),
		Channel:   c.channel,
		Flags:     FlagEndOfTalk,
		Speaker:   c.tx.LocalID(),
		Sequence:  c.txSeq,
		Timestamp: c.txTimestamp,
		GroupID:   c.groupID,
	}
	nWire, err := EncodePacket(c.wireBuf, pkt)
	if err != nil {
		return
	}
	c.txSeq++
	if err := c.tx.Send(c.serverPeer, netplay.ChannelUnreliable, c.wireBuf[:nWire]); err == nil {
		c.stats.PacketsSent++
	}
}

// PollRecv drains all waiting voice datagrams from Transport, decodes them into per-peer
// jitter buffers, and returns the number of valid packets processed.
// Steady-state calls perform zero heap allocations once remote peers have been registered.
func (c *Client) PollRecv() int {
	if c == nil || c.tx == nil {
		return 0
	}
	now := c.currentTime()
	localID := c.tx.LocalID()
	accepted := 0

	for {
		raw, ok := c.tx.Recv()
		if !ok {
			break
		}
		pkt, err := DecodePacket(raw.Payload)
		if err != nil {
			c.stats.PacketsDropped++
			continue
		}
		speaker := pkt.Speaker
		if speaker == 0 {
			speaker = raw.From
		}
		if speaker == 0 || speaker == localID {
			continue
		}
		c.stats.PacketsReceived++

		peer := c.ensurePeer(speaker)
		peer.lastChannel = pkt.Channel

		if pkt.Flags&FlagEndOfTalk != 0 && len(pkt.Payload) == 0 {
			peer.endOfTalkSeen = true
			accepted++
			continue
		}

		codec := c.codecs[pkt.Codec]
		if codec == nil {
			c.stats.DecodeErrors++
			continue
		}
		nSamples, err := codec.Decode(c.decodeBuf, pkt.Payload)
		if err != nil || nSamples != peer.jitter.cfg.FrameSamples {
			c.stats.DecodeErrors++
			continue
		}
		peer.codecRate = codec.SampleRate()
		peer.endOfTalkSeen = false
		res := peer.jitter.Push(pkt.Sequence, pkt.Timestamp, now, c.decodeBuf[:nSamples])
		if res == PushAccepted {
			accepted++
		} else {
			c.stats.PacketsDropped++
		}
	}
	return accepted
}

// PumpStreams drains one playout frame per active remote peer from its JitterBuffer into its
// attached sound.PCMStream (when AttachMixer is active) and updates speaking indicators.
func (c *Client) PumpStreams() int {
	if c == nil || c.attachedMixer == nil {
		return 0
	}
	pumped := 0
	for _, p := range c.peerList {
		c.ensurePeerAttached(p)
		if p.stream == nil {
			continue
		}
		kind := p.jitter.Pop(c.pumpBuf)
		c.updateSpeaking(p, kind)
		if c.deafened || p.muted {
			clear(c.pumpBuf)
		} else if p.gain != 1 {
			for i := range c.pumpBuf {
				c.pumpBuf[i] *= p.gain
			}
		}
		if kind != PopSilence || p.stream.BufferedFrames() > 0 {
			p.stream.Write(c.pumpBuf)
			pumped++
		}
	}
	return pumped
}

// Update runs StepCapture, PollRecv, and (when a sound.Mixer is attached via AttachMixer)
// PumpStreams, returning the number of voice packets sent and received.
func (c *Client) Update() (sent, received int) {
	if c == nil {
		return 0, 0
	}
	sent = c.StepCapture()
	received = c.PollRecv()
	if c.attachedMixer != nil {
		c.PumpStreams()
	}
	return sent, received
}

// MixInto renders all active remote peers from their adaptive jitter buffers through per-peer
// sound.SoftwareVoice processors (applying 2D/3D spatial attenuation, stereo panning or HRTF,
// distance low-pass, and 2D/3D acoustic occlusion) and mixes the result into dst on mixer's bus.
//
// Steady-state calls perform zero heap allocations once peers and scratch buffers are initialized.
// Returns the number of output frames written to dst.
func (c *Client) MixInto(mixer *sound.SoftwareMixer, dst []float32, bus string) int {
	if c == nil || mixer == nil || len(dst) == 0 {
		return 0
	}
	outCh := mixer.Channels()
	outSR := mixer.SampleRate()
	if outCh <= 0 || outSR <= 0 || len(dst)%outCh != 0 {
		return 0
	}
	outFrames := len(dst) / outCh
	outSamples := outFrames * outCh

	for _, p := range c.peerList {
		if p.voice == nil || p.voiceRate != outSR || p.voiceChannels != outCh {
			p.voice = mixer.NewVoice()
			p.voiceRate = outSR
			p.voiceChannels = outCh
		}
		if len(p.mixScratch) < outSamples {
			p.mixScratch = make([]float32, outSamples)
		}
		scratch := p.mixScratch[:outSamples]
		hasAudio := c.fillPeerBlock(p, scratch, outFrames, outSR, outCh)
		if !hasAudio {
			continue
		}

		// Configure spatial gain, pan/HRTF direction, and low-pass occlusion cutoff on SoftwareVoice.
		gain := p.gain
		var pan float32
		var cutoffHz float32
		spatialMode := sound.SpatialModeStereo
		var azDeg, elDeg float32

		if c.deafened || p.muted {
			gain = 0
		} else {
			switch c.effectivePeerSpatialMode(p) {
			case Spatial2D:
				sp := c.listener2D.Spatialize(p.pos2D, p.opts2D)
				occ := p.occ2D
				gain *= sp.Gain * (1 - occ)
				pan = sp.Pan
				var distCut float32
				near, far := c.listener2D.Near, c.listener2D.Far
				if p.opts2D.Near > 0 {
					near = p.opts2D.Near
				}
				if p.opts2D.Far > 0 {
					far = p.opts2D.Far
				}
				if far > near && p.opts2D.FarCutoffHz > 0 {
					distCut = sound.DistanceCutoffHz(sp.Distance, near, far, p.opts2D.FarCutoffHz)
				}
				cutoffHz = minPositiveHz(distCut, p.occCutoff2D)

			case Spatial3D:
				evalPos := p.pos3D
				directGain := float32(1)
				var acousticCut float32
				if c.acoustics != nil && !p.opts3D.DisableOcclusion {
					if p.acousticDirty {
						p.acousticCache = c.acoustics.Evaluate(c.listener3D, p.pos3D, p.opts3D)
						p.acousticDirty = false
					}
					evalPos = p.acousticCache.ApparentPosition
					directGain = min(max(p.acousticCache.DirectGain, 0), 1)
					acousticCut = p.acousticCache.CutoffHz
				}
				sp := c.listener3D.Spatialize(evalPos, p.opts3D)
				gain *= sp.Gain * directGain
				pan = sp.Pan
				azDeg = sp.AzimuthDeg
				elDeg = sp.ElevationDeg
				if c.listener3D.SpatialMode == sound.SpatialModeHRTF || mixer.SpatialMode() == sound.SpatialModeHRTF {
					spatialMode = sound.SpatialModeHRTF
				}
				var distCut float32
				near, far := c.listener3D.Near, c.listener3D.Far
				if p.opts3D.Near > 0 {
					near = p.opts3D.Near
				}
				if p.opts3D.Far > 0 {
					far = p.opts3D.Far
				}
				if far > near && p.opts3D.FarCutoffHz > 0 {
					distCut = sound.DistanceCutoffHz(sp.Distance, near, far, p.opts3D.FarCutoffHz)
				}
				cutoffHz = minPositiveHz(distCut, acousticCut)
			}
		}

		v := p.voice
		v.SetSpatialMode(spatialMode)
		if spatialMode == sound.SpatialModeHRTF {
			v.SetDirection(azDeg, elDeg)
		} else {
			v.SetPan(pan)
		}
		v.SetGain(gain)
		v.SetCutoffHz(cutoffHz)
		mixer.MixVoice(dst, scratch, bus, v)
	}
	return outFrames
}

func (c *Client) fillPeerBlock(p *remotePeer, dst []float32, outFrames, outSR, outCh int) bool {
	inSR := p.codecRate
	if inSR <= 0 {
		inSR = c.jitterCfg.SampleRate
	}
	step := float64(inSR) / float64(outSR)
	anyNonSilent := false

	for f := range outFrames {
		if !p.hasFrame || int(p.framePos) >= p.frameLen {
			if p.hasFrame && p.frameLen > 0 {
				p.framePos -= float64(p.frameLen)
				if p.framePos < 0 {
					p.framePos = 0
				}
			} else {
				p.framePos = 0
			}
			kind := p.jitter.Pop(p.frameBuf)
			c.updateSpeaking(p, kind)
			p.frameLen = len(p.frameBuf)
			p.hasFrame = true
			if kind != PopSilence {
				anyNonSilent = true
			}
		}

		idx0 := int(p.framePos)
		if idx0 >= p.frameLen {
			idx0 = p.frameLen - 1
		}
		idx1 := idx0 + 1
		if idx1 >= p.frameLen {
			idx1 = idx0
		}
		frac := float32(p.framePos - float64(idx0))
		s := p.frameBuf[idx0] + (p.frameBuf[idx1]-p.frameBuf[idx0])*frac
		if s != 0 {
			anyNonSilent = true
		}

		off := f * outCh
		for ch := range outCh {
			dst[off+ch] = s
		}
		p.framePos += step
	}
	return anyNonSilent
}

func (c *Client) updateSpeaking(p *remotePeer, kind PopKind) {
	if kind == PopAudio {
		p.silentStreak = 0
		if !p.speaking {
			p.speaking = true
			c.emitEvent(Event{Kind: EventSpeakingStart, Peer: p.id, Channel: p.lastChannel})
		}
		return
	}
	if !p.speaking {
		return
	}
	if kind == PopSilence {
		p.silentStreak++
		if p.endOfTalkSeen || p.silentStreak >= c.speakingHold {
			p.speaking = false
			p.endOfTalkSeen = false
			p.silentStreak = 0
			c.emitEvent(Event{Kind: EventSpeakingStop, Peer: p.id, Channel: p.lastChannel})
		}
	}
}

func minPositiveHz(a, b float32) float32 {
	switch {
	case a > 0 && b > 0:
		if a < b {
			return a
		}
		return b
	case a > 0:
		return a
	case b > 0:
		return b
	default:
		return 0
	}
}
