package sound

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultSoftwareMaxVoices is the default global concurrent voice budget when real-time
	// software output is enabled on a Mixer, lifting the 32-voice platform hardware limit.
	DefaultSoftwareMaxVoices = 64

	defaultSoftwareSampleRate  = 48000
	defaultSoftwareChannels    = 2
	defaultSoftwareBlockFrames = 256
	maxRealtimeBuses           = 128
	rtCommandRingSize          = 2048
	rtCommandRingMask          = rtCommandRingSize - 1
)

// PCMOutput is the pull-PCM audio output stream interface satisfied by *audio.Output.
// Tests or custom sinks can supply an alternative implementation via SoftwareOutputOptions.OpenOutput.
type PCMOutput interface {
	Start() error
	Pause()
	Close()
}

// SoftwareOutputOptions configures real-time pull-PCM software mixing on a Mixer
// backed by audio.NewOutput.
type SoftwareOutputOptions struct {
	// SampleRate is the output sample rate in hertz (defaults to 48000 when <= 0).
	SampleRate int
	// Channels is the output channel count (1 or 2; defaults to 2 when <= 0).
	Channels int
	// Latency is the optional output buffer duration hint passed to audio.OutputConfig.
	Latency time.Duration
	// Device is the optional output device ID passed to audio.OutputConfig.
	Device string
	// Session is the optional platform audio session policy passed to audio.OutputConfig.
	Session core.AudioSession
	// MaxVoices sets the mixer's global concurrent voice budget when > 0
	// (defaults to DefaultSoftwareMaxVoices, 64, when unset on both opts and the mixer).
	// The software voice pool is pre-allocated to at least max(MaxVoices*2, 256) slots;
	// pass a larger MaxVoices here when raising Mixer.SetMaxVoices above 256.
	MaxVoices int
	// BlockFrames is the internal DSP sub-block size in frames used to bound pre-allocated
	// scratch buffers during Render (defaults to 256 when <= 0).
	BlockFrames int
	// OnInterrupt optionally receives interruption notifications on the engine goroutine
	// after the software output pauses due to an interruption, route change, or device error.
	OnInterrupt func(error)
	// DecodeSource optionally decodes compressed or URI audio.Source inputs into PCM for live software mixing in LoadEffect and Music, ahead of the built-in WAV and Ogg Vorbis decoders. Returning audio.NotSupported falls back to those decoders, then to the platform decoder.
	DecodeSource func(audio.Source) (PCM, error)
	// OpenOutput optionally overrides audio.NewOutput for custom PCM sinks or headless testing.
	// When nil, EnableSoftwareOutput opens a hardware stream via audio.NewOutput.
	OpenOutput func(cx *core.Scope, cfg audio.OutputConfig) (PCMOutput, error)
}

// NewRealtimeMixer creates a Mixer with real-time software PCM mixing enabled via opts.
// If opening or starting the PCM output fails, it returns the error.
func NewRealtimeMixer(cx *core.Scope, key string, opts SoftwareOutputOptions) (*Mixer, error) {
	m := NewMixer(cx, key)
	if err := m.EnableSoftwareOutput(opts); err != nil {
		return nil, err
	}
	return m, nil
}

// EnableSoftwareOutput enables real-time pull-PCM software mixing on m backed by audio.NewOutput (or opts.OpenOutput when provided). Decoded voices from PCMEffect, LoadEffect (in-memory WAV, Ogg Vorbis, or opts.DecodeSource), and Music (with in-memory Ogg Vorbis streamed as it plays) mix live through per-voice SoftwareVoice distance low-pass filters, per-bus stateful EffectChains (including SidechainCompressor and LookaheadLimiter), and auxiliary bus sends (including ZoneRouter.ReverbSend) without offline WAV re-baking or the 32-voice hardware ceiling.
func (m *Mixer) EnableSoftwareOutput(opts SoftwareOutputOptions) error {
	if m == nil || m.cx == nil {
		return errors.New("sound: EnableSoftwareOutput requires a non-nil Mixer")
	}

	sr := opts.SampleRate
	if sr <= 0 {
		sr = defaultSoftwareSampleRate
	}
	ch := opts.Channels
	if ch <= 0 {
		ch = defaultSoftwareChannels
	}
	if ch > 2 {
		ch = 2
	}
	blockFrames := opts.BlockFrames
	if blockFrames <= 0 {
		blockFrames = defaultSoftwareBlockFrames
	}
	if opts.MaxVoices > 0 {
		m.maxVoices = opts.MaxVoices
	} else if m.maxVoices <= 0 {
		m.maxVoices = DefaultSoftwareMaxVoices
	}

	poolCap := max(m.maxVoices*2, 256)
	rt := newRTEngine(sr, ch, blockFrames, poolCap, opts.DecodeSource, opts.OnInterrupt)

	// Seed any bus effect chains, sends, and zone sends already configured on m.
	if len(m.effects) > 0 {
		names := make([]string, 0, len(m.effects))
		for name := range m.effects {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			rt.setBusEffects(name, m.effects[name])
		}
	}
	if len(m.busSends) > 0 {
		names := make([]string, 0, len(m.busSends))
		for name := range m.busSends {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			for _, s := range m.busSends[name] {
				rt.setBusSend(name, s.target, s.amount)
			}
		}
	}
	if len(m.zoneSends) > 0 {
		rt.setDefaultSends(m.zoneSends)
	}
	if m.acoustics != nil && rt.earlyRef != nil {
		taps, wet := m.acoustics.EarlyReflectionTaps()
		rt.earlyRef.Configure(wet, taps)
	}
	rt.mono.Store(m.Mono())
	rt.silenced.Store(m.background || m.suspends > 0)

	cfg := audio.OutputConfig{
		SampleRate: sr,
		Channels:   ch,
		Latency:    opts.Latency,
		Device:     opts.Device,
		Session:    opts.Session,
		Render:     rt.render,
		OnInterrupt: func(err error) {
			if m.rt != rt {
				return
			}
			rt.handleInterrupt(err)
		},
	}

	var out PCMOutput
	var rawOut *audio.Output
	var err error
	if opts.OpenOutput != nil {
		out, err = opts.OpenOutput(m.cx, cfg)
	} else {
		rawOut, err = audio.NewOutput(m.cx, cfg)
		if err == nil {
			out = rawOut
		}
	}
	if err != nil {
		return err
	}
	if out == nil {
		return errors.New("sound: OpenOutput returned a nil PCMOutput")
	}

	// Replace any previous software output cleanly.
	if m.rt != nil {
		m.DisableSoftwareOutput()
	}

	rt.output = out
	rt.audioOut = rawOut
	m.rt = rt

	if !m.interruptionWired {
		m.interruptionWired = true
		audio.OnInterruption(m.cx, func(ev audio.Interruption) {
			if m.rt == nil {
				return
			}
			m.rt.handleSystemInterruption(m, ev)
		})
	}
	if !m.cleanupWired {
		m.cleanupWired = true
		m.cx.Cleanup(func() {
			m.DisableSoftwareOutput()
		})
	}

	if !m.background && m.suspends == 0 {
		if err := out.Start(); err != nil {
			out.Close()
			m.rt = nil
			return err
		}
		rt.running = true
		rt.silenced.Store(false)
	}
	m.apply()
	return nil
}

// DisableSoftwareOutput closes the real-time software output stream and stops active software voices.
func (m *Mixer) DisableSoftwareOutput() {
	if m == nil || m.rt == nil {
		return
	}
	rt := m.rt
	m.rt = nil

	for s := range m.sounds {
		n := 0
		for _, p := range s.live {
			if p.playback != nil && p.playback.audioPlayback() == nil {
				p.playback.Stop()
				p.cleanup()
				continue
			}
			s.live[n] = p
			n++
		}
		clear(s.live[n:])
		s.live = s.live[:n]
		if len(s.live) == 0 {
			delete(m.sounds, s)
		}
	}
	n := 0
	for _, f := range m.fading {
		if f.playback != nil && f.playback.audioPlayback() == nil {
			f.playback.Stop()
			f.cleanup()
			continue
		}
		m.fading[n] = f
		n++
	}
	clear(m.fading[n:])
	m.fading = m.fading[:n]
	for _, mu := range m.music {
		if mu.current != nil && mu.current.rtVoice != nil {
			mu.current.rtVoice.Stop()
			mu.current.rtVoice = nil
			mu.current.playing = false
		}
		for _, o := range mu.out {
			if o.rtVoice != nil {
				o.rtVoice.Stop()
				o.rtVoice = nil
				o.playing = false
			}
		}
	}

	rt.silenced.Store(true)
	rt.running = false
	if m.stopRTWatch != nil {
		stop := m.stopRTWatch
		m.stopRTWatch = nil
		stop()
	}
	if rt.output != nil {
		rt.output.Close()
		rt.output = nil
		rt.audioOut = nil
	}
}

// SoftwareOutputEnabled reports whether real-time pull-PCM software mixing is active on m.
func (m *Mixer) SoftwareOutputEnabled() bool {
	return m != nil && m.rt != nil
}

// SoftwareOutput returns the underlying *audio.Output when m's software output was opened via
// audio.NewOutput, or nil when software output is disabled or backed by a custom OpenOutput sink.
func (m *Mixer) SoftwareOutput() *audio.Output {
	if m == nil || m.rt == nil {
		return nil
	}
	return m.rt.audioOut
}

// ResumeSoftwareOutput clears an interrupted state and restarts the software output stream
// unless m is in the background or suspended.
func (m *Mixer) ResumeSoftwareOutput() error {
	if m == nil || m.rt == nil {
		return nil
	}
	rt := m.rt
	rt.interrupted = false
	if m.background || m.suspends > 0 {
		return nil
	}
	if rt.running {
		rt.silenced.Store(false)
		return nil
	}
	if err := rt.output.Start(); err != nil {
		return err
	}
	rt.running = true
	rt.silenced.Store(false)
	return nil
}

// RenderSoftware pulls interleaved float32 PCM frames directly from m's lock-free real-time
// software mixer, returning the number of frames written (0 when software output is disabled).
// It performs no blocking operations or heap allocations in steady state.
//
// Because the underlying render state assumes single-consumer audio-thread execution, do not call
// RenderSoftware concurrently with a running audio.Output stream; use it only with a custom
// OpenOutput sink or while hardware output is paused.
func (m *Mixer) RenderSoftware(buf []float32) int {
	if m == nil || m.rt == nil {
		return 0
	}
	return m.rt.render(buf)
}

// PCMEffect returns an Effect backed by decoded PCM samples played through m's real-time software
// output in group, at most limit at once (0 for no per-effect limit). It applies no offline WAV
// baking; per-voice low-pass filtering, bus DSP chains, sidechain compression, and aux sends run
// live during software rendering.
func (m *Mixer) PCMEffect(pcm PCM, group string, limit int) *Effect {
	return &Effect{
		Group: group,
		Limit: limit,
		m:     m,
		pcm:   newRTPCMFromPCM(pcm),
	}
}

// StreamEffect returns an Effect backed by a live PCMStream played through m's real-time software
// output in group. Because PCMStream is single-consumer (SPSC), the effect enforces Limit = 1 and
// starting a new playback hard-stops any prior playback attached to the same stream so two voices
// never read one PCMStream concurrently. Playing the effect with Effect.Play, Effect.Play2D, or
// Effect.Play3D streams live samples through the mixer's spatializer, distance/occlusion low-pass
// filters, bus DSP chains, and auxiliary sends with zero steady-state heap allocations on the
// audio render thread.
func (m *Mixer) StreamEffect(stream *PCMStream, group string, limit int) *Effect {
	return &Effect{
		Group:  group,
		Limit:  1,
		m:      m,
		stream: stream,
	}
}

// SetBusSend configures an auxiliary post-effect send from bus to sendBus at amount in [0, 1]
// for m's real-time software output. Setting amount <= 0 or NaN removes the send; self-sends
// (bus == sendBus) are ignored to prevent feedback loops.
func (m *Mixer) SetBusSend(bus, sendBus string, amount float32) {
	if m == nil || bus == "" || sendBus == "" || bus == sendBus {
		return
	}
	if m.busSends == nil {
		m.busSends = map[string][]busSend{}
	}
	amt := sanitizeDuckAmount(amount)
	list := m.busSends[bus]
	idx := slices.IndexFunc(list, func(s busSend) bool { return s.target == sendBus })
	if amt <= 0 {
		if idx >= 0 {
			list = slices.Delete(list, idx, idx+1)
			if len(list) == 0 {
				delete(m.busSends, bus)
			} else {
				m.busSends[bus] = list
			}
			if m.rt != nil {
				m.rt.setBusSend(bus, sendBus, 0)
			}
			m.syncBusWetSends(bus)
		}
		return
	}
	if idx >= 0 {
		if list[idx].amount == amt {
			return
		}
		list[idx].amount = amt
		m.busSends[bus] = list
	} else {
		list = append(list, busSend{target: sendBus, amount: amt})
		slices.SortFunc(list, func(a, b busSend) int {
			if a.target < b.target {
				return -1
			}
			if a.target > b.target {
				return 1
			}
			return 0
		})
		m.busSends[bus] = list
	}
	if m.rt != nil {
		m.rt.setBusSend(bus, sendBus, amt)
	}
	m.syncBusWetSends(bus)
}

// BusSend returns the configured auxiliary send amount in [0, 1] from bus to sendBus on m,
// or 0 if unset.
func (m *Mixer) BusSend(bus, sendBus string) float32 {
	if m == nil || len(m.busSends) == 0 {
		return 0
	}
	for _, s := range m.busSends[bus] {
		if s.target == sendBus {
			return s.amount
		}
	}
	return 0
}

func (m *Mixer) setZoneDefaultSends(sends map[string]float32) {
	if m == nil {
		return
	}
	activeCount := 0
	for k, v := range sends {
		if k != "" && sanitizeDuckAmount(v) > 0 {
			activeCount++
		}
	}
	if activeCount == 0 {
		if len(m.zoneSends) == 0 {
			return
		}
		clear(m.zoneSends)
		if m.rt != nil {
			m.rt.setDefaultSends(nil)
		}
		m.syncBusWetSends("")
		return
	}
	changed := len(m.zoneSends) != activeCount
	if !changed {
		for k, v := range sends {
			amt := sanitizeDuckAmount(v)
			if k == "" || amt <= 0 {
				continue
			}
			if cur, ok := m.zoneSends[k]; !ok || cur != amt {
				changed = true
				break
			}
		}
	}
	if !changed {
		return
	}
	if m.zoneSends == nil {
		m.zoneSends = map[string]float32{}
	} else {
		clear(m.zoneSends)
	}
	for k, v := range sends {
		amt := sanitizeDuckAmount(v)
		if k != "" && amt > 0 {
			m.zoneSends[k] = amt
		}
	}
	if m.rt != nil {
		m.rt.setDefaultSends(m.zoneSends)
	}
	m.syncBusWetSends("")
}

// decodeSourcePCM attempts to decode src into immutable float32 PCM for software mixing: through SoftwareOutputOptions.DecodeSource first, then in-memory FLAC, Ogg Opus, Ogg Vorbis, or extended WAV data. It returns audio.NotSupported when src cannot be decoded locally and should fall back to the platform decoder.
func (m *Mixer) decodeSourcePCM(src audio.Source) (*rtPCM, error) {
	if m == nil || m.rt == nil || sourceEmpty(src) {
		return nil, audio.NotSupported
	}
	if pcm, err := m.decodeSourceHook(src); !errors.Is(err, audio.NotSupported) {
		return pcm, err
	}
	if isFLAC(src.Data) {
		st, err := NewFLACStream(bytes.NewReader(src.Data))
		if err != nil {
			return nil, err
		}
		defer st.Close()
		return decodeStreamToRTPCM(st)
	}
	if isOggOpus(src.Data) {
		st, err := NewOpusStream(bytes.NewReader(src.Data))
		if err != nil {
			return nil, err
		}
		defer st.Close()
		return decodeStreamToRTPCM(st)
	}
	if isOgg(src.Data) {
		return decodeOggToRTPCM(src.Data)
	}
	return decodeWAVSourcePCM(src)
}

// streamSourceOpener holds a validated factory for opening an AudioStream (FLAC, Ogg Opus, extended WAV, etc.) on demand.
type streamSourceOpener struct {
	open       func() (AudioStream, error)
	sampleRate int
	channels   int
	frames     int64
}

func openDataStreamSource(data []byte) (*streamSourceOpener, error) {
	st, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	sr, ch, frames := st.SampleRate(), st.Channels(), st.Frames()
	_ = st.Close()
	return &streamSourceOpener{
		open: func() (AudioStream, error) {
			return OpenStream(bytes.NewReader(data))
		},
		sampleRate: sr,
		channels:   ch,
		frames:     frames,
	}, nil
}

// softwareMusicSource resolves src for a software music track: PCM from SoftwareOutputOptions.DecodeSource, an Ogg Vorbis source to stream for in-memory Ogg Vorbis data, a streaming AudioStream opener for FLAC or Ogg Opus, or PCM decoded from in-memory extended WAV data. It returns audio.NotSupported when src needs the platform's player.
func (m *Mixer) softwareMusicSource(src audio.Source) (*rtPCM, *oggSource, *streamSourceOpener, error) {
	if m == nil || m.rt == nil || sourceEmpty(src) {
		return nil, nil, nil, audio.NotSupported
	}
	if pcm, err := m.decodeSourceHook(src); !errors.Is(err, audio.NotSupported) {
		return pcm, nil, nil, err
	}
	if isOggOpus(src.Data) || isFLAC(src.Data) {
		op, err := openDataStreamSource(src.Data)
		return nil, nil, op, err
	}
	if isOgg(src.Data) {
		ogg, err := newOggSource(src.Data)
		return nil, ogg, nil, err
	}
	pcm, err := decodeWAVSourcePCM(src)
	return pcm, nil, nil, err
}

// decodeSourceHook decodes src through SoftwareOutputOptions.DecodeSource, returning audio.NotSupported when there is none or it declines src.
func (m *Mixer) decodeSourceHook(src audio.Source) (*rtPCM, error) {
	if m.rt.decodeSource == nil {
		return nil, audio.NotSupported
	}
	pcm, err := m.rt.decodeSource(src)
	if err != nil {
		return nil, err
	}
	buf := newRTPCMFromPCM(pcm)
	if buf == nil {
		return nil, audio.Decode
	}
	return buf, nil
}

func decodeWAVSourcePCM(src audio.Source) (*rtPCM, error) {
	if len(src.Data) >= 12 && string(src.Data[0:4]) == "RIFF" && string(src.Data[8:12]) == "WAVE" {
		return decodeWAVToRTPCM(src.Data)
	}
	return nil, audio.NotSupported
}

// voicePlayback abstracts a live playback handle backed by either a platform *audio.Playback
// or a lock-free real-time software voice (*rtPlayback).
type voicePlayback interface {
	SetVolume(float32)
	SetPan(float32)
	SetRate(float32)
	SetCutoffHz(float32)
	SetSpatialMode(SpatialMode)
	SetDirection(azimuthDeg, elevationDeg float32)
	SetWetSend(busID int, gain float32)
	Stop()
	endedUntracked(cx *core.Scope) bool
	audioPlayback() *audio.Playback
}

type hwPlayback struct {
	p *audio.Playback
}

func wrapHWPlayback(p *audio.Playback) voicePlayback {
	if p == nil {
		return nil
	}
	return hwPlayback{p: p}
}

func (h hwPlayback) SetVolume(v float32)            { h.p.SetVolume(v) }
func (h hwPlayback) SetPan(pan float32)             { h.p.SetPan(pan) }
func (h hwPlayback) SetRate(rate float32)           { h.p.SetRate(rate) }
func (h hwPlayback) SetCutoffHz(float32)            {}
func (h hwPlayback) SetSpatialMode(SpatialMode)     {}
func (h hwPlayback) SetDirection(float32, float32)  {}
func (h hwPlayback) SetWetSend(int, float32)        {}
func (h hwPlayback) Stop()                          { h.p.Stop() }
func (h hwPlayback) audioPlayback() *audio.Playback { return h.p }
func (h hwPlayback) endedUntracked(cx *core.Scope) bool {
	return core.Untracked(cx, h.p.Ended)
}

type rtPlayback struct {
	slot    *rtVoiceSlot
	gen     uint64
	stopped bool
	// oggStream is the voice's decoding ring when it streams an Ogg Vorbis source, closed when the voice stops.
	oggStream *rtStream
}

func (r *rtPlayback) ownsSlot() bool {
	return r != nil && !r.stopped && r.slot != nil && r.slot.engineGen == r.gen
}

func (r *rtPlayback) SetVolume(v float32) {
	if !r.ownsSlot() {
		return
	}
	r.slot.gain.Store(math.Float32bits(sanitizeGain32(v)))
}

func (r *rtPlayback) SetPan(pan float32) {
	if !r.ownsSlot() {
		return
	}
	r.slot.pan.Store(math.Float32bits(clampPan(pan)))
}

func (r *rtPlayback) SetRate(rate float32) {
	if !r.ownsSlot() {
		return
	}
	r.slot.rate.Store(math.Float32bits(voiceRate(rate)))
}

func (r *rtPlayback) SetCutoffHz(hz float32) {
	if !r.ownsSlot() {
		return
	}
	r.slot.cutoffHz.Store(math.Float32bits(sanitizeCutoff32(hz)))
}

func (r *rtPlayback) SetSpatialMode(mode SpatialMode) {
	if !r.ownsSlot() {
		return
	}
	if mode != SpatialModeHRTF {
		mode = SpatialModeStereo
	}
	r.slot.spatialMode.Store(uint32(mode))
}

func (r *rtPlayback) SetDirection(azimuthDeg, elevationDeg float32) {
	if !r.ownsSlot() {
		return
	}
	r.slot.azimuthDeg.Store(math.Float32bits(sanitizeAzimuthDeg(azimuthDeg)))
	r.slot.elevationDeg.Store(math.Float32bits(sanitizeElevationDeg(elevationDeg)))
}

func (r *rtPlayback) SetWetSend(busID int, gain float32) {
	if !r.ownsSlot() {
		return
	}
	g := sanitizeGain32(gain)
	if busID < 0 || g <= 0 {
		r.slot.wetSendGain.Store(0)
		r.slot.wetSendBusID.Store(-1)
		return
	}
	r.slot.wetSendBusID.Store(int32(busID))
	r.slot.wetSendGain.Store(math.Float32bits(g))
}

func (r *rtPlayback) SetPaused(paused bool) {
	if !r.ownsSlot() {
		return
	}
	r.slot.paused.Store(paused)
}

func (r *rtPlayback) Stop() {
	if r == nil || r.stopped {
		return
	}
	r.stopped = true
	r.oggStream.close()
	if r.slot != nil && r.slot.engineGen == r.gen && r.slot.doneGen.Load() < r.gen {
		r.slot.stopReq.Store(r.gen)
	}
}

func (r *rtPlayback) endedUntracked(*core.Scope) bool {
	if r == nil || r.stopped || r.slot == nil {
		return true
	}
	if r.slot.engineGen != r.gen {
		return true
	}
	return r.slot.doneGen.Load() >= r.gen
}

func (r *rtPlayback) audioPlayback() *audio.Playback { return nil }

func sanitizeGain32(v float32) float32 {
	if v != v || v <= 0 || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func sanitizeCutoff32(hz float32) float32 {
	if hz != hz || hz <= 0 || math.IsInf(float64(hz), 0) {
		return 0
	}
	return hz
}

func sanitizeSample32(v float32) float32 {
	if v != v || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

// rtPCM holds immutable decoded interleaved float32 samples safe to share read-only with the audio thread.
type rtPCM struct {
	samples    []float32
	frames     int
	sampleRate int
	channels   int
}

func newRTPCMFromPCM(pcm PCM) *rtPCM {
	frames := pcm.Frames()
	if pcm.SampleRate <= 0 || pcm.Channels <= 0 || frames <= 0 {
		return nil
	}
	ch := pcm.Channels
	outCh := min(ch, 2)
	samples := make([]float32, frames*outCh)
	if ch == outCh {
		for i := range samples {
			samples[i] = sanitizeSample32(float32(pcm.Samples[i]))
		}
	} else {
		for f := range frames {
			base := f * ch
			samples[f*2] = sanitizeSample32(float32(pcm.Samples[base]))
			samples[f*2+1] = sanitizeSample32(float32(pcm.Samples[base+1]))
		}
	}
	return &rtPCM{
		samples:    samples,
		frames:     frames,
		sampleRate: pcm.SampleRate,
		channels:   outCh,
	}
}

var (
	rtWaveSubformatPCM   = [16]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}
	rtWaveSubformatFloat = [16]byte{0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}
)

// decodeWAVToRTPCM decodes 8/16/24/32-bit linear PCM or 32-bit IEEE float RIFF/WAVE bytes
// (including WAVE_FORMAT_EXTENSIBLE) into an immutable float32 rtPCM buffer.
func decodeWAVToRTPCM(wav []byte) (*rtPCM, error) {
	if len(wav) < 12 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, errors.New("sound: invalid WAV header")
	}
	var (
		hasFmt        bool
		hasData       bool
		isFloat       bool
		channels      int
		sampleRate    int
		bitsPerSample int
		pcmBytes      []byte
	)
	offset := 12
	for offset+8 <= len(wav) {
		id := string(wav[offset : offset+4])
		sizeU32 := binary.LittleEndian.Uint32(wav[offset+4 : offset+8])
		dataStart := offset + 8
		if uint64(sizeU32) > uint64(len(wav)-dataStart) {
			return nil, fmt.Errorf("sound: truncated WAV %q chunk", id)
		}
		size := int(sizeU32)
		chunk := wav[dataStart : dataStart+size]
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, errors.New("sound: WAV fmt chunk too short")
			}
			format := binary.LittleEndian.Uint16(chunk[0:2])
			channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			bitsPerSample = int(binary.LittleEndian.Uint16(chunk[14:16]))
			if format == 0xFFFE {
				if size < 40 {
					return nil, errors.New("sound: WAV extensible fmt chunk too short")
				}
				var sub [16]byte
				copy(sub[:], chunk[24:40])
				switch sub {
				case rtWaveSubformatPCM:
					format = 1
				case rtWaveSubformatFloat:
					format = 3
				}
			}
			switch format {
			case 1:
				if bitsPerSample != 8 && bitsPerSample != 16 && bitsPerSample != 24 && bitsPerSample != 32 {
					return nil, fmt.Errorf("sound: unsupported WAV PCM bit depth %d: %w", bitsPerSample, audio.NotSupported)
				}
				isFloat = false
			case 3:
				if bitsPerSample != 32 {
					return nil, fmt.Errorf("sound: unsupported WAV float bit depth %d: %w", bitsPerSample, audio.NotSupported)
				}
				isFloat = true
			default:
				return nil, fmt.Errorf("sound: unsupported WAV format %d: %w", format, audio.NotSupported)
			}
			if channels <= 0 || sampleRate <= 0 {
				return nil, errors.New("sound: invalid WAV channels or sample rate")
			}
			hasFmt = true
		case "data":
			pcmBytes = chunk
			hasData = true
		}
		pad := size & 1
		if pad > len(wav)-(dataStart+size) {
			break
		}
		offset = dataStart + size + pad
	}
	if !hasFmt {
		return nil, errors.New("sound: WAV missing fmt chunk")
	}
	if !hasData {
		return nil, errors.New("sound: WAV missing data chunk")
	}
	bytesPerSample := bitsPerSample / 8
	frameBytes := channels * bytesPerSample
	if frameBytes <= 0 || len(pcmBytes)%frameBytes != 0 {
		return nil, errors.New("sound: WAV data length not aligned to frame size")
	}
	frames := len(pcmBytes) / frameBytes
	if frames == 0 {
		return nil, errors.New("sound: WAV contains no audio frames")
	}
	outCh := min(channels, 2)
	samples := make([]float32, frames*outCh)
	for f := range frames {
		fBase := f * frameBytes
		for c := range outCh {
			p := pcmBytes[fBase+c*bytesPerSample:]
			var v float32
			switch bytesPerSample {
			case 1:
				v = float32(int(p[0])-128) / 128.0
			case 2:
				v = float32(int16(binary.LittleEndian.Uint16(p))) / 32768.0
			case 3:
				raw := int32(p[0])<<8 | int32(p[1])<<16 | int32(p[2])<<24
				v = float32(raw) / float32(1<<31)
			case 4:
				bits := binary.LittleEndian.Uint32(p)
				if isFloat {
					v = sanitizeSample32(math.Float32frombits(bits))
				} else {
					v = float32(int32(bits)) / float32(1<<31)
				}
			}
			samples[f*outCh+c] = v
		}
	}
	return &rtPCM{
		samples:    samples,
		frames:     frames,
		sampleRate: sampleRate,
		channels:   outCh,
	}, nil
}

type rtCommandKind uint8

const (
	rtCmdNone rtCommandKind = iota
	rtCmdStartVoice
)

var nextStreamOwnerID atomic.Uint64

type rtCommand struct {
	kind           rtCommandKind
	slot           int
	gen            uint64
	pcm            *rtPCM
	stream         *PCMStream
	streamOwnerID  uint64
	oggStream      *rtStream
	busID          int
	loop           bool
	loopStartFrame int
	loopEndFrame   int
}

// rtCommandRing is a wait-free single-producer / single-consumer ring buffer
// bridging the engine goroutine (producer) and the audio render thread (consumer).
type rtCommandRing struct {
	head atomic.Uint64
	_    [56]byte
	tail atomic.Uint64
	_    [56]byte
	buf  [rtCommandRingSize]rtCommand
}

func (r *rtCommandRing) push(cmd rtCommand) bool {
	tail := r.tail.Load()
	head := r.head.Load()
	if tail-head >= rtCommandRingSize {
		return false
	}
	r.buf[tail&rtCommandRingMask] = cmd
	r.tail.Store(tail + 1)
	return true
}

func (r *rtCommandRing) pop() (rtCommand, bool) {
	head := r.head.Load()
	tail := r.tail.Load()
	if head == tail {
		return rtCommand{}, false
	}
	idx := head & rtCommandRingMask
	cmd := r.buf[idx]
	r.buf[idx] = rtCommand{}
	r.head.Store(head + 1)
	return cmd, true
}

type rtEffectEntry struct {
	fx       EffectInstance
	sc       SidechainEffectInstance
	keyBusID int
}

type rtBusEffectSwap struct {
	entries []rtEffectEntry
}

type rtBusSend struct {
	targetID int
	amount   float32
}

type rtBusSendList struct {
	sends []rtBusSend
}

type rtBusOrder struct {
	order []int
}

type rtAudioBus struct {
	id int

	// Audio-thread-only buffers and active chain.
	accum    []float32
	tap      []float32
	tapLen   int
	hasInput bool
	effects  []rtEffectEntry
	// sendGain is the send amount the previous block applied to each target bus ID, so a send that changes or goes away ramps across one block instead of stepping, which a reverb bus would turn into a click.
	sendGain [maxRealtimeBuses]float32
	// sendPrimed reports whether the previous block carried sound through the sends; after a silent one sendGain no longer describes what was heard.
	sendPrimed bool

	// Atomic snapshots written by the engine goroutine and read/swapped by the audio thread.
	pendingEffects atomic.Pointer[rtBusEffectSwap]
	sends          atomic.Pointer[rtBusSendList]
	isSendTarget   atomic.Bool
}

type rtVoiceAudioState struct {
	gen           uint64
	pcm           *rtPCM
	stream        *PCMStream
	streamOwnerID uint64
	oggStream     *rtStream
	busID         int
	pos           float64
	loop          bool
	loopStart     float64
	loopEnd       float64
	streamPhase   float64
	streamPrev    [2]float32
	streamNext    [2]float32
	streamHasPrev bool
	streamHasNext bool
	sv            *SoftwareVoice
}

type rtVoiceSlot struct {
	// Engine-goroutine-only allocation watermark.
	engineGen uint64

	// Lock-free atomic live voice controls (written by engine goroutine, read by audio thread).
	gain         atomic.Uint32
	pan          atomic.Uint32
	rate         atomic.Uint32
	cutoffHz     atomic.Uint32
	spatialMode  atomic.Uint32
	azimuthDeg   atomic.Uint32
	elevationDeg atomic.Uint32
	wetSendGain  atomic.Uint32
	wetSendBusID atomic.Int32
	paused       atomic.Bool
	stopReq      atomic.Uint64
	doneGen      atomic.Uint64

	// Audio-thread-only playback and filter state.
	audio rtVoiceAudioState
}

type rtEngine struct {
	sampleRate  int
	channels    int
	blockFrames int

	output       PCMOutput
	audioOut     *audio.Output
	decodeSource func(audio.Source) (PCM, error)
	onInterrupt  func(error)

	// Engine-goroutine-only lifecycle and bus graph state.
	running        bool
	interrupted    bool
	nextGen        uint64
	nextSlotCursor int
	busIndex       map[string]int
	busNames       []string
	busKeyDeps     map[int][]int // keyedBusID -> sidechain keyBusIDs
	busSendEdges   map[int][]rtBusSend
	defaultSendIDs []rtBusSend

	// Lock-free engine -> audio bridge.
	silenced     atomic.Bool
	mono         atomic.Bool
	busCount     atomic.Int32
	buses        [maxRealtimeBuses]atomic.Pointer[rtAudioBus]
	pendingOrder atomic.Pointer[rtBusOrder]
	defaultSends atomic.Pointer[rtBusSendList]
	ring         rtCommandRing
	slots        []rtVoiceSlot

	// Audio-thread-only scratch buffers, early-reflection bank, and evaluation order.
	voiceScratch []float32
	erScratch    []float32
	earlyRef     *EarlyReflectionBank
	order        []int
	visited      [maxRealtimeBuses]bool
}

func newRTEngine(sampleRate, channels, blockFrames, poolCap int, decode func(audio.Source) (PCM, error), onInterrupt func(error)) *rtEngine {
	rt := &rtEngine{
		sampleRate:   sampleRate,
		channels:     channels,
		blockFrames:  blockFrames,
		decodeSource: decode,
		onInterrupt:  onInterrupt,
		busIndex:     map[string]int{},
		busKeyDeps:   map[int][]int{},
		busSendEdges: map[int][]rtBusSend{},
		slots:        make([]rtVoiceSlot, poolCap),
		voiceScratch: make([]float32, blockFrames*channels),
		erScratch:    make([]float32, blockFrames*channels),
		earlyRef:     NewEarlyReflectionBank(sampleRate, channels),
	}
	for i := range rt.slots {
		rt.slots[i].wetSendBusID.Store(-1)
		rt.slots[i].audio.sv = NewSoftwareVoice(sampleRate, channels)
	}
	return rt
}

func (rt *rtEngine) ensureBus(name string) int {
	if id, ok := rt.busIndex[name]; ok {
		return id
	}
	id := len(rt.busNames)
	if id >= maxRealtimeBuses {
		// Clamp to the last slot if an extreme number of distinct buses is created.
		return maxRealtimeBuses - 1
	}
	bufLen := rt.blockFrames * rt.channels
	b := &rtAudioBus{
		id:    id,
		accum: make([]float32, bufLen),
		tap:   make([]float32, bufLen),
	}
	rt.busIndex[name] = id
	rt.busNames = append(rt.busNames, name)
	rt.buses[id].Store(b)
	rt.busCount.Store(int32(id + 1))
	rt.publishOrder()
	return id
}

func (rt *rtEngine) setBusEffects(bus string, chain EffectChain) {
	id := rt.ensureBus(bus)
	entries := make([]rtEffectEntry, 0, len(chain))
	var keyDeps []int
	for _, fx := range chain {
		sfx, ok := fx.(StatefulBusEffect)
		if !ok || sfx == nil {
			continue
		}
		inst := sfx.Instance(rt.sampleRate, rt.channels)
		entry := rtEffectEntry{
			fx:       inst,
			keyBusID: -1,
		}
		if sc, ok := inst.(SidechainEffectInstance); ok && sc != nil {
			if keyBus := sc.SidechainBus(); keyBus != "" && keyBus != bus {
				keyID := rt.ensureBus(keyBus)
				entry.sc = sc
				entry.keyBusID = keyID
				if !slices.Contains(keyDeps, keyID) {
					keyDeps = append(keyDeps, keyID)
				}
			}
		}
		entries = append(entries, entry)
	}
	if len(keyDeps) > 0 {
		rt.busKeyDeps[id] = keyDeps
	} else {
		delete(rt.busKeyDeps, id)
	}
	if b := rt.buses[id].Load(); b != nil {
		b.pendingEffects.Store(&rtBusEffectSwap{entries: entries})
	}
	rt.publishOrder()
}

func (rt *rtEngine) setBusSend(bus, sendBus string, amount float32) {
	if bus == "" || sendBus == "" || bus == sendBus {
		return
	}
	srcID := rt.ensureBus(bus)
	dstID := rt.ensureBus(sendBus)
	amt := sanitizeDuckAmount(amount)

	cur := rt.busSendEdges[srcID]
	idx := slices.IndexFunc(cur, func(s rtBusSend) bool { return s.targetID == dstID })
	topologyChanged := false

	var next []rtBusSend
	if amt <= 0 {
		if idx < 0 {
			return
		}
		next = make([]rtBusSend, 0, len(cur)-1)
		for i, s := range cur {
			if i != idx {
				next = append(next, s)
			}
		}
		topologyChanged = true
	} else {
		next = make([]rtBusSend, len(cur))
		copy(next, cur)
		if idx >= 0 {
			next[idx].amount = amt
		} else {
			next = append(next, rtBusSend{targetID: dstID, amount: amt})
			slices.SortFunc(next, func(a, b rtBusSend) int {
				if a.targetID < b.targetID {
					return -1
				}
				if a.targetID > b.targetID {
					return 1
				}
				return 0
			})
			topologyChanged = true
		}
	}

	if len(next) == 0 {
		delete(rt.busSendEdges, srcID)
	} else {
		rt.busSendEdges[srcID] = next
	}
	if b := rt.buses[srcID].Load(); b != nil {
		b.sends.Store(&rtBusSendList{sends: next})
	}
	if topologyChanged {
		rt.refreshSendTargets()
		rt.publishOrder()
	}
}

func (rt *rtEngine) setDefaultSends(sends map[string]float32) {
	if len(sends) == 0 {
		if len(rt.defaultSendIDs) == 0 {
			return
		}
		rt.defaultSendIDs = nil
		rt.defaultSends.Store(nil)
		rt.refreshSendTargets()
		rt.publishOrder()
		return
	}
	names := make([]string, 0, len(sends))
	for k, v := range sends {
		if k != "" && sanitizeDuckAmount(v) > 0 {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		if len(rt.defaultSendIDs) == 0 {
			return
		}
		rt.defaultSendIDs = nil
		rt.defaultSends.Store(nil)
		rt.refreshSendTargets()
		rt.publishOrder()
		return
	}
	slices.Sort(names)
	next := make([]rtBusSend, 0, len(names))
	for _, name := range names {
		dstID := rt.ensureBus(name)
		next = append(next, rtBusSend{targetID: dstID, amount: sanitizeDuckAmount(sends[name])})
	}
	topologyChanged := len(next) != len(rt.defaultSendIDs)
	if !topologyChanged {
		for i := range next {
			if next[i].targetID != rt.defaultSendIDs[i].targetID {
				topologyChanged = true
				break
			}
		}
	}
	rt.defaultSendIDs = next
	rt.defaultSends.Store(&rtBusSendList{sends: next})
	if topologyChanged {
		rt.refreshSendTargets()
		rt.publishOrder()
	}
}

func (rt *rtEngine) refreshSendTargets() {
	var isTarget [maxRealtimeBuses]bool
	for _, list := range rt.busSendEdges {
		for _, s := range list {
			if s.amount > 0 && s.targetID >= 0 && s.targetID < maxRealtimeBuses {
				isTarget[s.targetID] = true
			}
		}
	}
	for _, s := range rt.defaultSendIDs {
		if s.amount > 0 && s.targetID >= 0 && s.targetID < maxRealtimeBuses {
			isTarget[s.targetID] = true
		}
	}
	for id := range len(rt.busNames) {
		if b := rt.buses[id].Load(); b != nil {
			b.isSendTarget.Store(isTarget[id])
		}
	}
}

// publishOrder computes a deterministic topological evaluation order for all registered buses:
// sidechain key buses run before keyed buses, and source buses run before auxiliary send targets.
// Ties and any user-created cycles are broken alphabetically by bus name.
func (rt *rtEngine) publishOrder() {
	n := len(rt.busNames)
	if n == 0 {
		return
	}
	deps := make([]map[int]struct{}, n)
	rdeps := make([][]int, n)
	addEdge := func(before, after int) {
		if before < 0 || after < 0 || before >= n || after >= n || before == after {
			return
		}
		if deps[after] == nil {
			deps[after] = map[int]struct{}{}
		}
		if _, exists := deps[after][before]; !exists {
			deps[after][before] = struct{}{}
			rdeps[before] = append(rdeps[before], after)
		}
	}

	// Sidechain edges: keyBus -> keyedBus.
	for keyedID, keys := range rt.busKeyDeps {
		for _, keyID := range keys {
			addEdge(keyID, keyedID)
		}
	}
	// Explicit send edges: srcBus -> targetBus.
	for srcID, list := range rt.busSendEdges {
		for _, s := range list {
			if s.amount > 0 {
				addEdge(srcID, s.targetID)
			}
		}
	}
	// Default zone send edges: non-target buses -> default send targetBus.
	if len(rt.defaultSendIDs) > 0 {
		isDefaultTarget := make([]bool, n)
		for _, s := range rt.defaultSendIDs {
			if s.targetID >= 0 && s.targetID < n {
				isDefaultTarget[s.targetID] = true
			}
		}
		for srcID := range n {
			if isDefaultTarget[srcID] {
				continue
			}
			for _, s := range rt.defaultSendIDs {
				if s.amount > 0 {
					addEdge(srcID, s.targetID)
				}
			}
		}
	}

	inDeg := make([]int, n)
	ready := make([]int, 0, n)
	for i := range n {
		inDeg[i] = len(deps[i])
		if inDeg[i] == 0 {
			ready = append(ready, i)
		}
	}
	cmpByName := func(a, b int) int {
		if rt.busNames[a] < rt.busNames[b] {
			return -1
		}
		if rt.busNames[a] > rt.busNames[b] {
			return 1
		}
		return 0
	}
	slices.SortFunc(ready, cmpByName)

	order := make([]int, 0, n)
	placed := make([]bool, n)
	for len(ready) > 0 {
		cur := ready[0]
		ready = ready[1:]
		order = append(order, cur)
		placed[cur] = true
		for _, next := range rdeps[cur] {
			inDeg[next]--
			if inDeg[next] == 0 {
				ready = append(ready, next)
			}
		}
		if len(ready) > 1 {
			slices.SortFunc(ready, cmpByName)
		}
	}
	if len(order) < n {
		rem := make([]int, 0, n-len(order))
		for i := range n {
			if !placed[i] {
				rem = append(rem, i)
			}
		}
		slices.SortFunc(rem, cmpByName)
		order = append(order, rem...)
	}
	rt.pendingOrder.Store(&rtBusOrder{order: order})
}

func (rt *rtEngine) startVoice(pcm *rtPCM, bus string, gain, pan, rate, cutoffHz float32, loop bool, loopStartFrame, loopEndFrame int) *rtPlayback {
	return rt.startVoiceSpatial(pcm, bus, gain, pan, rate, cutoffHz, SpatialModeStereo, 0, 0, loop, loopStartFrame, loopEndFrame)
}

// startVoiceSpatial starts pcm on bus; a looping voice returns to loopStartFrame at loopEndFrame, or at its end when loopEndFrame is not after loopStartFrame and before the end.
func (rt *rtEngine) startVoiceSpatial(pcm *rtPCM, bus string, gain, pan, rate, cutoffHz float32, mode SpatialMode, azimuthDeg, elevationDeg float32, loop bool, loopStartFrame, loopEndFrame int) *rtPlayback {
	if rt == nil || pcm == nil || pcm.frames <= 0 {
		return nil
	}
	if loopStartFrame < 0 || loopStartFrame >= pcm.frames {
		loopStartFrame = 0
	}
	if loopEndFrame <= loopStartFrame || loopEndFrame >= pcm.frames {
		loopEndFrame = 0
	}
	return rt.startSlot(rtCommand{kind: rtCmdStartVoice, pcm: pcm, loop: loop, loopStartFrame: loopStartFrame, loopEndFrame: loopEndFrame}, bus, gain, pan, rate, cutoffHz, mode, azimuthDeg, elevationDeg)
}

// startStreamVoice starts a software voice that decodes src as it plays, looping back to loopStartFrame (in src's frames) at loopEndFrame, or at its end when loopEndFrame is not after loopStartFrame, when loop is set. It buffers the start of src before returning, so the voice plays from its first render, and leaves a goroutine decoding ahead of the audio thread until the voice ends or stops. onError receives, on that goroutine, an error that ended decoding early.
func (rt *rtEngine) startStreamVoice(src *oggSource, bus string, gain, pan float32, loop bool, loopStartFrame, loopEndFrame int, onError func(error)) (*rtPlayback, error) {
	if rt == nil || src == nil {
		return nil, nil
	}
	stream, err := newRTStream(src, loop, loopStartFrame, loopEndFrame)
	if err != nil {
		return nil, err
	}
	stream.fill(stream.capacity() / 2)
	p := rt.startSlot(rtCommand{kind: rtCmdStartVoice, oggStream: stream, loop: loop}, bus, gain, pan, 1, 0, SpatialModeStereo, 0, 0)
	if p == nil {
		return nil, nil
	}
	p.oggStream = stream
	go stream.run(p.slot, p.gen, onError)
	return p, nil
}

// startAudioStreamVoice starts a software voice backed by any AudioStream (FLAC, Ogg Opus,
// Ogg Vorbis, extended WAV, or MultiStemStream) using a bounded 16–64 KiB ring buffer and
// band-limited windowed-sinc resampling to rt's sample rate and channel count.
func (rt *rtEngine) startAudioStreamVoice(st AudioStream, bus string, gain, pan float32, loop bool, loopStartFrame, loopEndFrame int64, ringBytes int, onError func(error)) (*rtPlayback, error) {
	if rt == nil || st == nil {
		return nil, nil
	}
	stream, err := newRTStreamFromAudioStream(st, rt.sampleRate, rt.channels, loop, loopStartFrame, loopEndFrame, ringBytes)
	if err != nil {
		return nil, err
	}
	stream.fill(stream.capacity() / 2)
	p := rt.startSlot(rtCommand{kind: rtCmdStartVoice, oggStream: stream, loop: loop}, bus, gain, pan, 1, 0, SpatialModeStereo, 0, 0)
	if p == nil {
		_ = st.Close()
		return nil, errors.New("sound: software voice pool exhausted")
	}
	p.oggStream = stream
	go stream.run(p.slot, p.gen, onError)
	return p, nil
}

// startSlot claims a free voice slot, sets its live controls, and queues cmd to start it on the audio thread.
func (rt *rtEngine) startSlot(cmd rtCommand, bus string, gain, pan, rate, cutoffHz float32, mode SpatialMode, azimuthDeg, elevationDeg float32) *rtPlayback {
	busID := rt.ensureBus(bus)
	slotIdx := rt.findFreeSlot()
	if slotIdx < 0 {
		return nil
	}

	if mode != SpatialModeHRTF {
		mode = SpatialModeStereo
	}

	rt.nextGen++
	gen := rt.nextGen
	slot := &rt.slots[slotIdx]
	slot.engineGen = gen
	slot.gain.Store(math.Float32bits(sanitizeGain32(gain)))
	slot.pan.Store(math.Float32bits(clampPan(pan)))
	slot.rate.Store(math.Float32bits(voiceRate(rate)))
	slot.cutoffHz.Store(math.Float32bits(sanitizeCutoff32(cutoffHz)))
	slot.spatialMode.Store(uint32(mode))
	slot.azimuthDeg.Store(math.Float32bits(sanitizeAzimuthDeg(azimuthDeg)))
	slot.elevationDeg.Store(math.Float32bits(sanitizeElevationDeg(elevationDeg)))
	slot.wetSendGain.Store(0)
	slot.wetSendBusID.Store(-1)
	slot.paused.Store(false)

	cmd.slot, cmd.gen, cmd.busID = slotIdx, gen, busID
	if !rt.ring.push(cmd) {
		// Ring full: leave engineGen rolled back so the slot stays free.
		slot.engineGen = slot.doneGen.Load()
		return nil
	}
	return &rtPlayback{slot: slot, gen: gen}
}

func (rt *rtEngine) startStreamSpatial(stream *PCMStream, bus string, gain, pan, rate, cutoffHz float32, mode SpatialMode, azimuthDeg, elevationDeg float32) *rtPlayback {
	if rt == nil || stream == nil {
		return nil
	}
	busID := rt.ensureBus(bus)
	slotIdx := rt.findFreeSlot()
	if slotIdx < 0 {
		return nil
	}

	if mode != SpatialModeHRTF {
		mode = SpatialModeStereo
	}

	rt.nextGen++
	gen := rt.nextGen
	slot := &rt.slots[slotIdx]
	slot.engineGen = gen
	slot.gain.Store(math.Float32bits(sanitizeGain32(gain)))
	slot.pan.Store(math.Float32bits(clampPan(pan)))
	slot.rate.Store(math.Float32bits(voiceRate(rate)))
	slot.cutoffHz.Store(math.Float32bits(sanitizeCutoff32(cutoffHz)))
	slot.spatialMode.Store(uint32(mode))
	slot.azimuthDeg.Store(math.Float32bits(sanitizeAzimuthDeg(azimuthDeg)))
	slot.elevationDeg.Store(math.Float32bits(sanitizeElevationDeg(elevationDeg)))
	slot.wetSendGain.Store(0)
	slot.wetSendBusID.Store(-1)
	slot.paused.Store(false)

	ownerID := nextStreamOwnerID.Add(1)
	stream.ownerID.Store(ownerID)

	if !rt.ring.push(rtCommand{
		kind:          rtCmdStartVoice,
		slot:          slotIdx,
		gen:           gen,
		stream:        stream,
		streamOwnerID: ownerID,
		busID:         busID,
	}) {
		slot.engineGen = slot.doneGen.Load()
		return nil
	}
	return &rtPlayback{slot: slot, gen: gen}
}

func (rt *rtEngine) findFreeSlot() int {
	n := len(rt.slots)
	for i := range n {
		idx := (rt.nextSlotCursor + i) % n
		s := &rt.slots[idx]
		if s.engineGen == 0 || s.doneGen.Load() >= s.engineGen {
			rt.nextSlotCursor = (idx + 1) % n
			return idx
		}
	}
	return -1
}

func (rt *rtEngine) syncOutputState(m *Mixer) {
	if rt == nil || m == nil {
		return
	}
	rt.mono.Store(m.Mono())
	silenced := m.background || m.suspends > 0
	if silenced {
		rt.silenced.Store(true)
		if rt.running && rt.output != nil {
			rt.output.Pause()
			rt.running = false
		}
		return
	}
	if rt.interrupted {
		rt.silenced.Store(true)
		return
	}
	rt.silenced.Store(false)
	if !rt.running && rt.output != nil {
		if err := rt.output.Start(); err == nil {
			rt.running = true
		}
	}
}

func (rt *rtEngine) handleInterrupt(err error) {
	rt.interrupted = true
	rt.silenced.Store(true)
	if rt.running && rt.output != nil {
		rt.output.Pause()
		rt.running = false
	}
	if rt.onInterrupt != nil {
		rt.onInterrupt(err)
	}
}

func (rt *rtEngine) handleSystemInterruption(m *Mixer, ev audio.Interruption) {
	switch ev.Kind {
	case audio.InterruptionBegan:
		rt.interrupted = true
		rt.silenced.Store(true)
		if rt.running && rt.output != nil {
			rt.output.Pause()
			rt.running = false
		}
	case audio.InterruptionEnded:
		if ev.ShouldResume {
			_ = m.ResumeSoftwareOutput()
		}
	}
}

// render is the audio.OutputConfig.Render callback. It runs on the audio thread (never
// concurrently with itself) and performs zero blocking operations and zero heap allocations.
func (rt *rtEngine) render(buf []float32) int {
	ch := rt.channels
	if len(buf) == 0 || ch <= 0 || len(buf)%ch != 0 {
		return 0
	}
	totalFrames := len(buf) / ch

	// 1. Drain lock-free SPSC commands and atomic graph updates before snapshotting busCount.
	rt.drainCommands()
	if ord := rt.pendingOrder.Swap(nil); ord != nil {
		rt.order = ord.order
	}
	busCount := int(rt.busCount.Load())
	if busCount > maxRealtimeBuses {
		busCount = maxRealtimeBuses
	}
	for i := range busCount {
		b := rt.buses[i].Load()
		if b == nil {
			continue
		}
		if sw := b.pendingEffects.Swap(nil); sw != nil {
			b.effects = sw.entries
		}
	}

	if rt.silenced.Load() {
		clear(buf)
		return totalFrames
	}

	mono := ch == 2 && rt.mono.Load()
	defSends := rt.defaultSends.Load()
	if rt.earlyRef != nil {
		rt.earlyRef.SetMono(mono)
	}

	// 2. Render in fixed-size sub-blocks so every scratch buffer stays pre-allocated.
	for off := 0; off < totalFrames; off += rt.blockFrames {
		nFrames := min(rt.blockFrames, totalFrames-off)
		nSamples := nFrames * ch
		outBlock := buf[off*ch : (off+nFrames)*ch]
		clear(outBlock)
		erActive := rt.earlyRef != nil && rt.earlyRef.Active()
		var erBuf []float32
		if erActive {
			erBuf = rt.erScratch[:nSamples]
			clear(erBuf)
		}

		for i := range busCount {
			if b := rt.buses[i].Load(); b != nil {
				clear(b.accum[:nSamples])
				b.hasInput = false
				b.tapLen = 0
			}
		}

		// Render all active voices into their owning bus accumulators.
		for i := range rt.slots {
			slot := &rt.slots[i]
			gen := slot.audio.gen
			if gen == 0 {
				continue
			}
			if slot.stopReq.Load() >= gen {
				rt.finishSlotAudio(slot, gen)
				continue
			}
			if slot.paused.Load() {
				continue
			}

			gain := math.Float32frombits(slot.gain.Load())
			pan := math.Float32frombits(slot.pan.Load())
			rate := math.Float32frombits(slot.rate.Load())
			cutoff := math.Float32frombits(slot.cutoffHz.Load())
			mode := SpatialMode(slot.spatialMode.Load())
			az := math.Float32frombits(slot.azimuthDeg.Load())
			el := math.Float32frombits(slot.elevationDeg.Load())

			voiceBuf := rt.voiceScratch[:nSamples]
			finished := rt.resampleVoice(&slot.audio, voiceBuf, nFrames, rate)

			// Preserve pre-occlusion wet reverb send for obstructed voices before applying direct low-pass/gain.
			if wetGain := math.Float32frombits(slot.wetSendGain.Load()); wetGain > 0 {
				if wetBusID := int(slot.wetSendBusID.Load()); wetBusID >= 0 && wetBusID < busCount {
					if tb := rt.buses[wetBusID].Load(); tb != nil {
						tAccum := tb.accum[:nSamples]
						for k := range nSamples {
							tAccum[k] += voiceBuf[k] * wetGain
						}
						tb.hasInput = true
					}
				}
			}

			sv := slot.audio.sv
			sv.SetMono(mono)
			if mode == SpatialModeHRTF {
				sv.SetSpatialMode(SpatialModeHRTF)
				sv.SetDirection(az, el)
			} else {
				sv.SetSpatialMode(SpatialModeStereo)
				sv.SetPan(pan)
			}
			sv.SetGain(gain)
			sv.SetCutoffHz(cutoff)
			sv.Process(voiceBuf)

			busID := slot.audio.busID
			if busID >= 0 && busID < busCount {
				if b := rt.buses[busID].Load(); b != nil {
					accum := b.accum[:nSamples]
					for k := range nSamples {
						accum[k] += voiceBuf[k]
					}
					b.hasInput = true
				}
			}

			if finished {
				rt.finishSlotAudio(slot, gen)
			}
		}

		// Process buses in topological order (key buses before sidechain-keyed buses,
		// source buses before aux send targets).
		for i := range busCount {
			rt.visited[i] = false
		}
		for _, id := range rt.order {
			if id < 0 || id >= busCount || rt.visited[id] {
				continue
			}
			rt.visited[id] = true
			rt.processBus(id, busCount, nSamples, outBlock, erBuf, defSends, mono)
		}
		for id := range busCount {
			if !rt.visited[id] {
				rt.visited[id] = true
				rt.processBus(id, busCount, nSamples, outBlock, erBuf, defSends, mono)
			}
		}

		if erActive {
			rt.earlyRef.ProcessWetAdd(outBlock, erBuf)
		}

		if mono {
			for i := 0; i+1 < nSamples; i += 2 {
				m := 0.5 * (outBlock[i] + outBlock[i+1])
				outBlock[i] = m
				outBlock[i+1] = m
			}
		}
	}

	return totalFrames
}

func (rt *rtEngine) drainCommands() {
	for {
		cmd, ok := rt.ring.pop()
		if !ok {
			return
		}
		switch cmd.kind {
		case rtCmdStartVoice:
			if cmd.slot < 0 || cmd.slot >= len(rt.slots) || (cmd.stream == nil && cmd.oggStream == nil && (cmd.pcm == nil || cmd.pcm.frames <= 0)) {
				continue
			}
			slot := &rt.slots[cmd.slot]
			if slot.stopReq.Load() >= cmd.gen {
				slot.audio.gen = 0
				slot.audio.pcm = nil
				slot.audio.stream = nil
				slot.audio.oggStream = nil
				slot.doneGen.Store(cmd.gen)
				continue
			}
			slot.audio.gen = cmd.gen
			slot.audio.pcm = cmd.pcm
			slot.audio.stream = cmd.stream
			slot.audio.streamOwnerID = cmd.streamOwnerID
			slot.audio.oggStream = cmd.oggStream
			slot.audio.busID = cmd.busID
			slot.audio.pos = 0
			slot.audio.loop = cmd.loop
			slot.audio.loopStart = float64(cmd.loopStartFrame)
			slot.audio.loopEnd = float64(cmd.loopEndFrame)
			slot.audio.streamPhase = 0
			slot.audio.streamPrev = [2]float32{}
			slot.audio.streamNext = [2]float32{}
			slot.audio.streamHasPrev = false
			slot.audio.streamHasNext = false
			slot.audio.sv.Reset()
		}
	}
}

func (rt *rtEngine) finishSlotAudio(slot *rtVoiceSlot, gen uint64) {
	slot.audio.gen = 0
	slot.audio.pcm = nil
	slot.audio.stream = nil
	slot.audio.streamOwnerID = 0
	slot.audio.oggStream = nil
	slot.doneGen.Store(gen)
}

func (rt *rtEngine) resampleVoice(v *rtVoiceAudioState, dst []float32, nFrames int, rate float32) (finished bool) {
	if v.stream != nil {
		return rt.resampleStreamVoice(v, dst, nFrames, rate)
	}
	if v.oggStream != nil {
		return rt.resampleStream(v, dst, nFrames, rate)
	}
	pcm := v.pcm
	if pcm == nil || pcm.frames <= 0 || pcm.channels <= 0 {
		clear(dst)
		return true
	}
	if !(rate > 0) || rate != rate || math.IsInf(float64(rate), 0) {
		rate = 1
	}
	step := (float64(pcm.sampleRate) / float64(rt.sampleRate)) * float64(rate)
	if !(step > 0) || math.IsNaN(step) || math.IsInf(step, 0) {
		step = 1
	}

	src := pcm.samples
	srcFrames := pcm.frames
	srcFramesF := float64(srcFrames)
	srcCh := pcm.channels
	outCh := rt.channels
	loop := v.loop
	loopStart := v.loopStart
	if loopStart < 0 || loopStart >= srcFramesF {
		loopStart = 0
	}
	// A loop end inside (loopStart, srcFrames) ends each pass there instead of at the track's end.
	end, endFrames := srcFramesF, srcFrames
	if loop && v.loopEnd > loopStart && v.loopEnd < srcFramesF {
		end, endFrames = v.loopEnd, int(v.loopEnd)
	}
	loopLen := end - loopStart
	pos := v.pos

	for f := range nFrames {
		if pos >= end {
			if !loop || loopLen <= 0 {
				clear(dst[f*outCh:])
				v.pos = srcFramesF
				return true
			}
			pos = loopStart + math.Mod(pos-loopStart, loopLen)
		}

		idx0 := int(pos)
		if idx0 >= srcFrames {
			idx0 = srcFrames - 1
		}
		frac := float32(pos - float64(idx0))
		idx1 := idx0 + 1
		if idx1 >= endFrames {
			if loop {
				idx1 = int(loopStart)
				if idx1 >= srcFrames {
					idx1 = 0
				}
			} else {
				idx1 = srcFrames - 1
			}
		}

		outOff := f * outCh
		switch {
		case srcCh == 1 && outCh == 2:
			s0 := src[idx0]
			s := s0 + (src[idx1]-s0)*frac
			dst[outOff] = s
			dst[outOff+1] = s
		case srcCh == 2 && outCh == 2:
			b0, b1 := idx0*2, idx1*2
			l0, r0 := src[b0], src[b0+1]
			dst[outOff] = l0 + (src[b1]-l0)*frac
			dst[outOff+1] = r0 + (src[b1+1]-r0)*frac
		case srcCh == 1 && outCh == 1:
			s0 := src[idx0]
			dst[outOff] = s0 + (src[idx1]-s0)*frac
		case srcCh == 2 && outCh == 1:
			b0, b1 := idx0*2, idx1*2
			m0 := 0.5 * (src[b0] + src[b0+1])
			m1 := 0.5 * (src[b1] + src[b1+1])
			dst[outOff] = m0 + (m1-m0)*frac
		}

		pos += step
	}

	v.pos = pos
	if !loop && pos >= srcFramesF {
		return true
	}
	return false
}

func (rt *rtEngine) resampleStreamVoice(v *rtVoiceAudioState, dst []float32, nFrames int, rate float32) (finished bool) {
	st := v.stream
	if st == nil || st.sampleRate <= 0 || st.channels <= 0 {
		clear(dst)
		return true
	}
	// Enforce strict single-consumer ownership: if a newer playback claimed this PCMStream,
	// stop reading immediately so two slots never consume from the same SPSC ring.
	if st.ownerID.Load() != v.streamOwnerID {
		clear(dst)
		return true
	}
	if !(rate > 0) || rate != rate || math.IsInf(float64(rate), 0) {
		rate = 1
	}
	step := (float64(st.sampleRate) / float64(rt.sampleRate)) * float64(rate)
	if !(step > 0) || math.IsNaN(step) || math.IsInf(step, 0) {
		step = 1
	}
	recordUnderflow := func(remOutFrames int) {
		if remOutFrames <= 0 {
			return
		}
		streamFrames := int(math.Round(float64(remOutFrames) * step))
		if streamFrames < 1 {
			streamFrames = 1
		}
		st.underflows.Add(uint64(streamFrames))
	}
	outCh := rt.channels
	if !v.streamHasPrev {
		l, r, ok := st.readOne()
		if !ok {
			clear(dst)
			recordUnderflow(nFrames)
			return st.Closed() && st.BufferedFrames() == 0
		}
		v.streamPrev[0], v.streamPrev[1] = l, r
		v.streamHasPrev = true
		v.streamPhase = 0
	}

	for f := range nFrames {
		for v.streamPhase >= 1.0 {
			if v.streamHasNext {
				v.streamPrev = v.streamNext
				v.streamHasNext = false
				v.streamPhase -= 1.0
				continue
			}
			l, r, ok := st.readOne()
			if !ok {
				clear(dst[f*outCh:])
				recordUnderflow(nFrames - f)
				v.streamHasPrev = false
				v.streamPhase = 0
				return st.Closed() && st.BufferedFrames() == 0
			}
			v.streamPrev[0], v.streamPrev[1] = l, r
			v.streamPhase -= 1.0
		}

		if v.streamPhase > 0 && !v.streamHasNext {
			if l, r, ok := st.readOne(); ok {
				v.streamNext[0], v.streamNext[1] = l, r
				v.streamHasNext = true
			}
		}

		l, r := v.streamPrev[0], v.streamPrev[1]
		if v.streamHasNext && v.streamPhase > 0 {
			frac := v.streamPhase
			invFrac := 1.0 - frac
			l = float32(float64(l)*invFrac + float64(v.streamNext[0])*frac)
			r = float32(float64(r)*invFrac + float64(v.streamNext[1])*frac)
		}

		outOff := f * outCh
		if outCh == 2 {
			dst[outOff] = l
			dst[outOff+1] = r
		} else {
			dst[outOff] = float32(0.5 * (float64(l) + float64(r)))
		}
		v.streamPhase += step
	}
	return false
}

// sendAmounts writes into want the amount bus b sends to each target bus ID: its explicit send, or else the default send when b is not itself a send target.
func (rt *rtEngine) sendAmounts(b *rtAudioBus, id, busCount int, defSends *rtBusSendList, want *[maxRealtimeBuses]float32) {
	var explicit [maxRealtimeBuses]bool
	if sends := b.sends.Load(); sends != nil {
		for _, s := range sends.sends {
			if s.targetID < 0 || s.targetID >= busCount || s.targetID == id {
				continue
			}
			explicit[s.targetID] = true
			want[s.targetID] = max(s.amount, 0)
		}
	}
	if defSends != nil && !b.isSendTarget.Load() {
		for _, s := range defSends.sends {
			if s.targetID < 0 || s.targetID >= busCount || s.targetID == id || explicit[s.targetID] {
				continue
			}
			want[s.targetID] = max(s.amount, 0)
		}
	}
}

func (rt *rtEngine) processBus(id, busCount, nSamples int, outBlock, erBuf []float32, defSends *rtBusSendList, mono bool) {
	b := rt.buses[id].Load()
	if b == nil {
		return
	}
	if !b.hasInput && len(b.effects) == 0 {
		b.sendPrimed = false
		b.tapLen = 0
		return
	}

	block := b.accum[:nSamples]
	for _, entry := range b.effects {
		if entry.fx == nil {
			continue
		}
		if bv, ok := entry.fx.(*BinauralVoice); ok {
			bv.SetMono(mono)
		}
		if entry.sc != nil && entry.keyBusID >= 0 && entry.keyBusID < busCount {
			var key []float32
			if kb := rt.buses[entry.keyBusID].Load(); kb != nil && kb.tapLen > 0 {
				kl := min(kb.tapLen, nSamples)
				key = kb.tap[:kl]
			}
			entry.sc.ProcessSidechain(block, key)
			continue
		}
		entry.fx.Process(block)
	}

	copy(b.tap[:nSamples], block)
	b.tapLen = nSamples

	for i := range nSamples {
		outBlock[i] += block[i]
	}
	if len(erBuf) == nSamples && !b.isSendTarget.Load() {
		for i := range nSamples {
			erBuf[i] += block[i]
		}
	}

	var want [maxRealtimeBuses]float32
	rt.sendAmounts(b, id, busCount, defSends, &want)
	// After a silent block the sends start at their amounts, since there was no sound to ramp from.
	primed := b.sendPrimed
	b.sendPrimed = true
	nFrames := nSamples / rt.channels
	for t := range busCount {
		from, to := b.sendGain[t], want[t]
		b.sendGain[t] = to
		if !primed {
			from = to
		}
		if from == 0 && to == 0 {
			continue
		}
		tb := rt.buses[t].Load()
		if tb == nil || nFrames == 0 {
			continue
		}
		tAccum := tb.accum[:nSamples]
		if from == to {
			for i := range nSamples {
				tAccum[i] += block[i] * to
			}
		} else {
			step := (to - from) / float32(nFrames)
			g := from
			for f := range nFrames {
				g += step
				base := f * rt.channels
				for c := range rt.channels {
					tAccum[base+c] += block[base+c] * g
				}
			}
		}
		tb.hasInput = true
	}
}
