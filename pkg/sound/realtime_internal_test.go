package sound

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

func TestRTPlaybackStaleHandleCannotOverwriteOrUnstopReusedSlot(t *testing.T) {
	// 1-slot engine guarantees deterministic slot reuse between gen=1 and gen=2.
	rt := newRTEngine(48000, 2, 64, 1, nil, nil)
	pcm1 := newRTPCMFromPCM(PCM{Samples: make([]float64, 32*2), SampleRate: 48000, Channels: 2})
	for i := range pcm1.samples {
		pcm1.samples[i] = 0.25
	}
	pcm2 := newRTPCMFromPCM(PCM{Samples: make([]float64, 256*2), SampleRate: 48000, Channels: 2})
	for i := range pcm2.samples {
		pcm2.samples[i] = 0.8
	}

	h1 := rt.startVoice(pcm1, "sfx", 0.5, -0.5, 1.0, 0, false, 0, 0)
	if h1 == nil || h1.gen != 1 {
		t.Fatalf("startVoice gen1 = %+v, want gen=1", h1)
	}

	// Render 64 frames so gen=1 finishes naturally (doneGen == 1).
	buf := make([]float32, 64*2)
	rt.render(buf)
	if !h1.endedUntracked(nil) {
		t.Fatal("h1 did not finish naturally after rendering past its length")
	}

	// Reuse the exact same slot for gen=2 with distinct parameters.
	h2 := rt.startVoice(pcm2, "sfx", 0.9, 0.75, 1.5, 1200, true, 0, 0)
	if h2 == nil || h2.gen != 2 || h2.slot != h1.slot {
		t.Fatalf("startVoice gen2 = %+v, want reused slot with gen=2", h2)
	}

	// Stale gen=1 mutators must NOT overwrite gen=2's live parameters.
	h1.SetVolume(0.01)
	h1.SetPan(-1.0)
	h1.SetRate(0.5)
	h1.SetCutoffHz(200)
	h1.SetPaused(true)
	if got := math.Float32frombits(h2.slot.gain.Load()); got != 0.9 {
		t.Fatalf("stale h1.SetVolume overwrote gen2 gain: got %v, want 0.9", got)
	}
	if got := math.Float32frombits(h2.slot.pan.Load()); got != 0.75 {
		t.Fatalf("stale h1.SetPan overwrote gen2 pan: got %v, want 0.75", got)
	}
	if got := math.Float32frombits(h2.slot.rate.Load()); got != 1.5 {
		t.Fatalf("stale h1.SetRate overwrote gen2 rate: got %v, want 1.5", got)
	}
	if got := math.Float32frombits(h2.slot.cutoffHz.Load()); got != 1200 {
		t.Fatalf("stale h1.SetCutoffHz overwrote gen2 cutoff: got %v, want 1200", got)
	}
	if h2.slot.paused.Load() {
		t.Fatal("stale h1.SetPaused paused gen2")
	}

	// Stop gen=2, then call stale h1.Stop(): must NOT overwrite stopReq back to 1 (un-stopping gen=2)!
	h2.Stop()
	if got := h2.slot.stopReq.Load(); got != 2 {
		t.Fatalf("h2.Stop() set stopReq = %d, want 2", got)
	}
	h1.Stop()
	if got := h2.slot.stopReq.Load(); got != 2 {
		t.Fatalf("stale h1.Stop() clobbered stopReq to %d, want 2", got)
	}

	// Rendering now must immediately honor gen=2's stop and output silence.
	clear(buf)
	rt.render(buf)
	for i, s := range buf {
		if s != 0 {
			t.Fatalf("stopped gen2 still rendered sample[%d]=%v after stale h1.Stop()", i, s)
		}
	}
}

func TestMalformedWAVChunkSizeOverflowAndUnsupportedFallback(t *testing.T) {
	// 1. Malformed WAV with 0x7fffffff and 0xffffffff chunk sizes must return an error without panic/overflow.
	for _, badSize := range []uint32{0x7fffffff, 0xffffffff, 0x80000000} {
		wav := make([]byte, 24)
		copy(wav[0:4], "RIFF")
		binary.LittleEndian.PutUint32(wav[4:8], 16)
		copy(wav[8:12], "WAVE")
		copy(wav[12:16], "fmt ")
		binary.LittleEndian.PutUint32(wav[16:20], badSize)
		if _, err := decodeWAVToRTPCM(wav); err == nil {
			t.Fatalf("decodeWAVToRTPCM with chunk size 0x%x succeeded, want error", badSize)
		}
	}

	// 2. Unsupported WAV format (e.g. format=7 mu-law) and bit depth (e.g. 12-bit PCM, 64-bit float) wrap audio.NotSupported.
	makeFmtWAV := func(format, channels, bits uint16) []byte {
		out := make([]byte, 44+4)
		copy(out[0:4], "RIFF")
		binary.LittleEndian.PutUint32(out[4:8], 40)
		copy(out[8:12], "WAVE")
		copy(out[12:16], "fmt ")
		binary.LittleEndian.PutUint32(out[16:20], 16)
		binary.LittleEndian.PutUint16(out[20:22], format)
		binary.LittleEndian.PutUint16(out[22:24], channels)
		binary.LittleEndian.PutUint32(out[24:28], 48000)
		binary.LittleEndian.PutUint32(out[28:32], 48000*uint32(channels)*uint32(bits/8))
		binary.LittleEndian.PutUint16(out[32:34], channels*(bits/8))
		binary.LittleEndian.PutUint16(out[34:36], bits)
		copy(out[36:40], "data")
		binary.LittleEndian.PutUint32(out[40:44], 4)
		return out
	}
	for _, tc := range []struct {
		name         string
		format, bits uint16
	}{
		{"mu-law format 7", 7, 8},
		{"PCM 12-bit", 1, 12},
		{"IEEE float 64-bit", 3, 64},
	} {
		_, err := decodeWAVToRTPCM(makeFmtWAV(tc.format, 1, tc.bits))
		if !errors.Is(err, audio.NotSupported) {
			t.Errorf("%s: err = %v, want wrapping audio.NotSupported", tc.name, err)
		}
	}

	// 3. 32-bit IEEE float WAV with NaN/+Inf/-Inf samples sanitizes them to 0 at load time.
	floatWAV := make([]byte, 44+16)
	copy(floatWAV[0:4], "RIFF")
	binary.LittleEndian.PutUint32(floatWAV[4:8], 52)
	copy(floatWAV[8:12], "WAVE")
	copy(floatWAV[12:16], "fmt ")
	binary.LittleEndian.PutUint32(floatWAV[16:20], 16)
	binary.LittleEndian.PutUint16(floatWAV[20:22], 3) // IEEE float
	binary.LittleEndian.PutUint16(floatWAV[22:24], 1) // mono
	binary.LittleEndian.PutUint32(floatWAV[24:28], 48000)
	binary.LittleEndian.PutUint32(floatWAV[28:32], 48000*4)
	binary.LittleEndian.PutUint16(floatWAV[32:34], 4)
	binary.LittleEndian.PutUint16(floatWAV[34:36], 32)
	copy(floatWAV[36:40], "data")
	binary.LittleEndian.PutUint32(floatWAV[40:44], 16)
	binary.LittleEndian.PutUint32(floatWAV[44:48], math.Float32bits(float32(math.NaN())))
	binary.LittleEndian.PutUint32(floatWAV[48:52], math.Float32bits(float32(math.Inf(1))))
	binary.LittleEndian.PutUint32(floatWAV[52:56], math.Float32bits(float32(math.Inf(-1))))
	binary.LittleEndian.PutUint32(floatWAV[56:60], math.Float32bits(0.5))

	pcm, err := decodeWAVToRTPCM(floatWAV)
	if err != nil {
		t.Fatalf("decodeWAVToRTPCM float WAV: %v", err)
	}
	want := []float32{0, 0, 0, 0.5}
	for i, w := range want {
		if pcm.samples[i] != w {
			t.Fatalf("sanitized float WAV sample[%d] = %v, want %v", i, pcm.samples[i], w)
		}
	}
}

type noopInternalPCMOutput struct{}

func (noopInternalPCMOutput) Start() error { return nil }
func (noopInternalPCMOutput) Pause()       {}
func (noopInternalPCMOutput) Close()       {}

func TestZoneDefaultSendsNoOpDoesNotRepublishPendingOrder(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	m, err := NewRealtimeMixer(root, "zone_noop", SoftwareOutputOptions{
		SampleRate: 48000,
		Channels:   2,
		OpenOutput: func(_ *core.Scope, _ audio.OutputConfig) (PCMOutput, error) {
			return noopInternalPCMOutput{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewRealtimeMixer: %v", err)
	}
	m.SetGroupEffects("reverb", Reverb(0.7, 0.3, 1.0))
	m.SetZones("", Zone{
		Name:       "hall",
		Shape:      SphereZone{Center: V3(0, 0, 0), Radius: 10},
		ReverbSend: 0.8,
	})

	// Step outside the reverb-only zone once, then consume any pendingOrder.
	m.StepZones3D(V3(100, 0, 0), 0)
	_ = m.rt.pendingOrder.Swap(nil)

	// Subsequent frames outside the zone (where r.sendLevels has {"reverb": 0}) must NOT republish pendingOrder!
	for range 10 {
		m.StepZones3D(V3(100, 0, 0), 0)
		if ord := m.rt.pendingOrder.Swap(nil); ord != nil {
			t.Fatalf("StepZones3D outside reverb-only zone unexpectedly republished pendingOrder: %+v", ord.order)
		}
	}

	// Entering the zone publishes once; steady frames inside must NOT republish pendingOrder!
	m.StepZones3D(V3(0, 0, 0), 0)
	if ord := m.rt.pendingOrder.Swap(nil); ord == nil {
		t.Fatal("entering reverb-only zone did not publish pendingOrder")
	}
	for range 10 {
		m.StepZones3D(V3(0, 0, 0), 0)
		if ord := m.rt.pendingOrder.Swap(nil); ord != nil {
			t.Fatalf("steady StepZones3D inside reverb-only zone unexpectedly republished pendingOrder: %+v", ord.order)
		}
	}
}

func TestSoftwarePlayReturnsFalseWhenVoicePoolExhausted(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	m := NewMixer(root, "exhaust")
	m.rt = newRTEngine(48000, 2, 64, 1, nil, nil)
	m.rt.output = noopInternalPCMOutput{}
	m.rt.running = true
	m.maxVoices = 4 // intentionally larger than 1-slot pool to test pool exhaustion path

	fx := m.PCMEffect(PCM{Samples: make([]float64, 128*2), SampleRate: 48000, Channels: 2}, "sfx", 0)
	if !fx.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("first Play should succeed")
	}
	if fx.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("second Play when 1-slot pool is exhausted should return false")
	}
	if snap := m.DebugSnapshot(); snap.ActiveVoices != 1 {
		t.Fatalf("ActiveVoices = %d, want 1", snap.ActiveVoices)
	}
}

func TestVoiceRateAndSoftwareSlotBounds(t *testing.T) {
	up16 := float32(math.Pow(2, 16.0/12)) // ~2.519842
	cases := []struct {
		in   float32
		want float32
	}{
		{0, 1},
		{-1, 1},
		{float32(math.NaN()), 1},
		{float32(math.Inf(1)), 1},
		{float32(math.Inf(-1)), 1},
		{0.1, 0.25},
		{0.25, 0.25},
		{0.5, 0.5},
		{1.0, 1.0},
		{2.0, 2.0},
		{up16, up16},
		{4.0, 4.0},
		{8.0, 4.0},
	}
	for _, tc := range cases {
		if got := voiceRate(tc.in); got != tc.want {
			t.Fatalf("voiceRate(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}

	rt := newRTEngine(48000, 2, 64, 4, nil, nil)
	pcm := newRTPCMFromPCM(PCM{Samples: make([]float64, 128*2), SampleRate: 48000, Channels: 2})

	h := rt.startVoice(pcm, "sfx", 1.0, 0, up16, 0, true, 0, 0)
	if h == nil {
		t.Fatal("startVoice returned nil")
	}
	if got := math.Float32frombits(h.slot.rate.Load()); got != up16 {
		t.Fatalf("startVoice rate = %v, want %v", got, up16)
	}
	for _, tc := range []struct{ set, want float32 }{
		{0.25, 0.25},
		{0.1, 0.25},
		{4.0, 4.0},
		{8.0, 4.0},
		{up16, up16},
	} {
		h.SetRate(tc.set)
		if got := math.Float32frombits(h.slot.rate.Load()); got != tc.want {
			t.Fatalf("SetRate(%v) stored %v, want %v", tc.set, got, tc.want)
		}
	}

	stream := NewPCMStream(48000, 2, 256)
	sh := rt.startStreamSpatial(stream, "sfx", 1.0, 0, up16, 0, SpatialModeStereo, 0, 0)
	if sh == nil {
		t.Fatal("startStreamSpatial returned nil")
	}
	if got := math.Float32frombits(sh.slot.rate.Load()); got != up16 {
		t.Fatalf("startStreamSpatial rate = %v, want %v", got, up16)
	}
}
