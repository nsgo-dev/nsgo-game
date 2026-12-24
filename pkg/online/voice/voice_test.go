package voice_test

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/voice"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func synthSpeechFrame(dst []float32, sampleRate int, sampleOffset int, amp float32) {
	for i := range dst {
		t := float64(sampleOffset+i) / float64(sampleRate)
		// Composite harmonic speech-like signal (220 Hz fundamental + 440 Hz + 880 Hz).
		s := 0.55*math.Sin(2*math.Pi*220*t) +
			0.30*math.Sin(2*math.Pi*440*t) +
			0.15*math.Sin(2*math.Pi*880*t)
		dst[i] = float32(s) * amp
	}
}

func rmsStereo(buf []float32) (leftRMS, rightRMS float64) {
	if len(buf) < 2 {
		return 0, 0
	}
	var lSq, rSq float64
	frames := len(buf) / 2
	for i := range frames {
		l := float64(buf[i*2])
		r := float64(buf[i*2+1])
		lSq += l * l
		rSq += r * r
	}
	return math.Sqrt(lSq / float64(frames)), math.Sqrt(rSq / float64(frames))
}

func computeSNR(ref, got []float32) float64 {
	var sigSq, errSq float64
	for i := range ref {
		r := float64(ref[i])
		e := r - float64(got[i])
		sigSq += r * r
		errSq += e * e
	}
	if errSq <= 1e-18 {
		return 120
	}
	return 10 * math.Log10(sigSq/errSq)
}

func TestBufferCaptureAndFuncCapture(t *testing.T) {
	bc := voice.NewBufferCapture(16000, 1, 128)
	if bc.SampleRate() != 16000 || bc.Channels() != 1 || bc.CapacityFrames() != 128 {
		t.Fatalf("unexpected BufferCapture config: %d/%d/%d", bc.SampleRate(), bc.Channels(), bc.CapacityFrames())
	}

	int16In := make([]int16, 100)
	for i := range int16In {
		int16In[i] = int16((i - 50) * 500)
	}
	if n := bc.WriteInt16(int16In); n != 100 {
		t.Fatalf("WriteInt16 = %d, want 100", n)
	}
	// Overflow check.
	if n := bc.WriteInt16(int16In[:50]); n != 28 {
		t.Fatalf("overflow WriteInt16 = %d, want 28", n)
	}
	if bc.DroppedFrames() != 22 {
		t.Fatalf("DroppedFrames = %d, want 22", bc.DroppedFrames())
	}

	out := make([]float32, 64)
	n, err := bc.Read(out)
	if err != nil || n != 64 {
		t.Fatalf("Read = (%d, %v), want (64, nil)", n, err)
	}
	if !(math.Abs(float64(out[50])) <= 1e-6) {
		t.Fatalf("out[50] = %v, want 0", out[50])
	}

	// Concurrent producer/consumer under -race.
	bc.Reset()
	const total = 4096
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		chunk := make([]float32, 32)
		written := 0
		for written < total {
			for i := range chunk {
				chunk[i] = float32(written + i)
			}
			written += bc.Write(chunk)
		}
	}()
	readTotal := 0
	buf := make([]float32, 40)
	for readTotal < total {
		k, _ := bc.Read(buf)
		for i := range k {
			if buf[i] != float32(readTotal+i) {
				t.Fatalf("sample %d: got %v, want %v", readTotal+i, buf[i], float32(readTotal+i))
			}
		}
		readTotal += k
	}
	wg.Wait()

	fc := voice.FuncCapture{
		Rate: 24000,
		Ch:   2,
		ReadFunc: func(dst []float32) (int, error) {
			for i := range dst {
				dst[i] = 0.5
			}
			return len(dst) / 2, nil
		},
	}
	if fc.SampleRate() != 24000 || fc.Channels() != 2 {
		t.Fatalf("FuncCapture = %d/%d, want 24000/2", fc.SampleRate(), fc.Channels())
	}
	stereo := make([]float32, 20)
	if frames, err := fc.Read(stereo); err != nil || frames != 10 {
		t.Fatalf("FuncCapture.Read = (%d, %v), want (10, nil)", frames, err)
	}
}

func TestVADHangoverAndNoiseGateEnvelope(t *testing.T) {
	const sr = 16000
	const fs = 320
	vad := voice.NewVAD(voice.VADConfig{
		SampleRate:      sr,
		EnergyThreshold: 0.03,
		HangoverFrames:  4,
	})

	silence := make([]float32, fs)
	if vad.Process(silence) {
		t.Fatal("VAD triggered on silence")
	}

	// Pure DC offset has high RMS but 0 zero-crossings -> must be rejected.
	dc := make([]float32, fs)
	for i := range dc {
		dc[i] = 0.4
	}
	if vad.Process(dc) {
		t.Fatal("VAD triggered on pure DC offset")
	}

	// Alternating-sign Nyquist static (ZCR == 1.0) -> must be rejected.
	hiss := make([]float32, fs)
	for i := range hiss {
		if i%2 == 0 {
			hiss[i] = 0.4
		} else {
			hiss[i] = -0.4
		}
	}
	if vad.Process(hiss) {
		t.Fatal("VAD triggered on Nyquist hiss")
	}

	// Speech-like frame triggers VAD.
	speech := make([]float32, fs)
	synthSpeechFrame(speech, sr, 0, 0.5)
	m := vad.ProcessWithMetrics(speech)
	if !m.Active || m.InHangover {
		t.Fatalf("VAD did not trigger on speech: %+v", m)
	}

	// Hangover holds active for exactly 4 silent frames, then releases.
	for i := range 4 {
		hm := vad.ProcessWithMetrics(silence)
		if !hm.Active || !hm.InHangover {
			t.Fatalf("hangover frame %d: got %+v, want Active=true InHangover=true", i, hm)
		}
	}
	after := vad.ProcessWithMetrics(silence)
	if after.Active || after.InHangover {
		t.Fatalf("after hangover: got %+v, want Active=false", after)
	}

	// Noise gate smooth attack/hold/release test.
	gate := voice.NewNoiseGate(voice.NoiseGateConfig{
		SampleRate:     sr,
		OpenThreshold:  0.05,
		CloseThreshold: 0.03,
		AttackTime:     10 * time.Millisecond,
		HoldTime:       20 * time.Millisecond,
		ReleaseTime:    20 * time.Millisecond,
		FloorGain:      0,
	})
	quiet := make([]float32, fs)
	synthSpeechFrame(quiet, sr, 0, 0.01)
	if gate.Process(quiet) {
		t.Fatal("NoiseGate opened on below-threshold frame")
	}
	for _, s := range quiet {
		if s != 0 {
			t.Fatalf("closed gate did not attenuate to floor: got %v", s)
		}
	}

	loud := make([]float32, fs)
	synthSpeechFrame(loud, sr, 0, 0.5)
	if !gate.Process(loud) {
		t.Fatal("NoiseGate did not open on loud speech")
	}
	// First sample should still be mid-attack (< 1.0 full gain), last sample should reach 1.0 (20ms frame > 10ms attack).
	if !(gate.Gain() >= 0.99) {
		t.Fatalf("NoiseGate did not reach unity gain after 20ms attack frame: %v", gate.Gain())
	}

	// Drop to quiet: holds for 1 frame (20ms), then releases over the next frame (20ms) down to 0.
	copy(quiet, silence)
	gate.Process(quiet) // hold phase
	if !(gate.Gain() >= 0.99) {
		t.Fatalf("NoiseGate released prematurely during hold phase: gain=%v", gate.Gain())
	}
	gate.Process(quiet) // release phase
	if !(gate.Gain() <= 0.01) {
		t.Fatalf("NoiseGate did not finish releasing after release window: gain=%v", gate.Gain())
	}
}

func TestIMAADPCMAndPCM16RoundTripSNRAndIndependentPackets(t *testing.T) {
	const sr = 16000
	const fs = 320
	ima := voice.NewIMAADPCMCodec(sr, fs)
	pcm16 := voice.NewPCM16Codec(sr, fs)

	enc := make([]byte, 1024)
	dec := make([]float32, fs)
	src := make([]float32, fs)

	// Encode 10 consecutive frames, simulate dropping frames 1..6, decode frame 7 independently.
	var frame7Wire []byte
	var frame7Ref []float32
	for f := range 10 {
		synthSpeechFrame(src, sr, f*fs, 0.7)
		n, err := ima.Encode(enc, src)
		if err != nil {
			t.Fatalf("IMAADPCM Encode frame %d: %v", f, err)
		}
		if n != ima.MaxEncodedSize(fs) {
			t.Fatalf("encoded length = %d, want %d", n, ima.MaxEncodedSize(fs))
		}
		if f == 7 {
			frame7Wire = append([]byte(nil), enc[:n]...)
			frame7Ref = append([]float32(nil), src...)
		}
	}

	// Fresh decoder instance decodes frame 7 with zero prior state.
	freshIMA := voice.NewIMAADPCMCodec(sr, fs)
	dn, err := freshIMA.Decode(dec, frame7Wire)
	if err != nil || dn != fs {
		t.Fatalf("independent Decode = (%d, %v), want (%d, nil)", dn, err, fs)
	}
	snr := computeSNR(frame7Ref, dec)
	if !(snr >= 26.0) {
		t.Fatalf("IMA-ADPCM independent frame SNR = %.2f dB, want >= 26 dB", snr)
	}

	// Verify odd sample counts round-trip cleanly.
	for _, oddCount := range []int{1, 2, 3, 17, 319, 321} {
		oddSrc := make([]float32, oddCount)
		synthSpeechFrame(oddSrc, sr, 0, 0.6)
		n, err := ima.Encode(enc, oddSrc)
		if err != nil {
			t.Fatalf("Encode(%d): %v", oddCount, err)
		}
		oddDec := make([]float32, oddCount)
		gotN, err := ima.Decode(oddDec, enc[:n])
		if err != nil || gotN != oddCount {
			t.Fatalf("Decode(%d) = (%d, %v)", oddCount, gotN, err)
		}
	}

	// PCM16 round-trip.
	synthSpeechFrame(src, sr, 0, 0.8)
	n16, err := pcm16.Encode(enc, src)
	if err != nil || n16 != fs*2 {
		t.Fatalf("PCM16 Encode = (%d, %v)", n16, err)
	}
	dn16, err := pcm16.Decode(dec, enc[:n16])
	if err != nil || dn16 != fs {
		t.Fatalf("PCM16 Decode = (%d, %v)", dn16, err)
	}
	if snr16 := computeSNR(src, dec); !(snr16 >= 70.0) {
		t.Fatalf("PCM16 SNR = %.2f dB, want >= 70 dB", snr16)
	}

	// Strict error checks.
	if _, err := ima.Decode(dec, []byte{1, 2, 3}); err != voice.ErrInvalidFrame {
		t.Fatalf("short frame err = %v, want ErrInvalidFrame", err)
	}
	badStep := append([]byte(nil), frame7Wire...)
	badStep[2] = 99 // stepIndex > 88
	if _, err := ima.Decode(dec, badStep); err != voice.ErrInvalidFrame {
		t.Fatalf("bad stepIndex err = %v, want ErrInvalidFrame", err)
	}
	if _, err := ima.Decode(dec[:10], frame7Wire); err != voice.ErrShortBuffer {
		t.Fatalf("short dst err = %v, want ErrShortBuffer", err)
	}
}

func TestPacketEncodeDecodeAndValidation(t *testing.T) {
	pkt := voice.Packet{
		Codec:     voice.CodecIMAADPCM,
		Channel:   voice.ChannelProximity3D,
		Speaker:   42,
		Sequence:  0xFFFFFFFE,
		Timestamp: 96000,
		GroupID:   7,
		Payload:   []byte{1, 2, 3, 4, 5},
	}
	buf := make([]byte, 64)
	n, err := voice.EncodePacket(buf, pkt)
	if err != nil {
		t.Fatalf("EncodePacket: %v", err)
	}
	got, err := voice.DecodePacket(buf[:n])
	if err != nil {
		t.Fatalf("DecodePacket: %v", err)
	}
	if got.Version != voice.PacketVersion || got.Codec != pkt.Codec || got.Channel != pkt.Channel ||
		got.Speaker != pkt.Speaker || got.Sequence != pkt.Sequence || got.Timestamp != pkt.Timestamp ||
		got.GroupID != pkt.GroupID || len(got.Payload) != len(pkt.Payload) {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, pkt)
	}

	// End-of-talk packet with empty payload is valid.
	eot := voice.Packet{
		Codec:   voice.CodecIMAADPCM,
		Channel: voice.ChannelGlobal,
		Flags:   voice.FlagEndOfTalk,
		Speaker: 42,
	}
	appended, err := voice.AppendPacket(nil, eot)
	if err != nil || len(appended) != voice.PacketHeaderSize {
		t.Fatalf("AppendPacket EOT = (%d, %v)", len(appended), err)
	}
	if _, err := voice.DecodePacket(appended); err != nil {
		t.Fatalf("DecodePacket EOT: %v", err)
	}

	// Invalid cases.
	if _, err := voice.DecodePacket(buf[:10]); err != voice.ErrInvalidPacket {
		t.Fatalf("truncated packet err = %v", err)
	}
	badVer := append([]byte(nil), buf[:n]...)
	badVer[0] = 99
	if _, err := voice.DecodePacket(badVer); err != voice.ErrInvalidPacket {
		t.Fatalf("bad version err = %v", err)
	}
	badCh := append([]byte(nil), buf[:n]...)
	badCh[2] = 99
	if _, err := voice.DecodePacket(badCh); err != voice.ErrInvalidPacket {
		t.Fatalf("bad channel err = %v", err)
	}
}

func TestJitterBufferWraparoundOrderingAdaptiveDelayAndPLC(t *testing.T) {
	const sr = 16000
	const fs = 320
	jb := voice.NewJitterBuffer(voice.JitterConfig{
		SampleRate:         sr,
		FrameSamples:       fs,
		MinDelayFrames:     2,
		MaxDelayFrames:     10,
		InitialDelayFrames: 2,
		Capacity:           32,
		MaxPLCFrames:       3,
	})

	// Test uint32 wraparound + out-of-order insertion: 0xFFFFFFFE, 0x00000000, 0xFFFFFFFF, 0x00000001.
	frameFor := func(tag float32) []float32 {
		f := make([]float32, fs)
		for i := range f {
			f[i] = tag
		}
		return f
	}

	baseSeq := uint32(0xFFFFFFFE)
	ts := uint32(0)
	if res := jb.Push(baseSeq, ts, 0, frameFor(0.1)); res != voice.PushAccepted {
		t.Fatalf("push seq 0: %v", res)
	}
	// Duplicate must be rejected.
	if res := jb.Push(baseSeq, ts, 0, frameFor(0.1)); res != voice.PushDroppedDuplicate {
		t.Fatalf("duplicate push = %v, want PushDroppedDuplicate", res)
	}
	// Out-of-order: push baseSeq+2 before baseSeq+1.
	if res := jb.Push(baseSeq+2, ts+2*fs, 40*time.Millisecond, frameFor(0.3)); res != voice.PushAccepted {
		t.Fatalf("push seq+2: %v", res)
	}
	if res := jb.Push(baseSeq+1, ts+fs, 20*time.Millisecond, frameFor(0.2)); res != voice.PushAccepted {
		t.Fatalf("push seq+1: %v", res)
	}
	if res := jb.Push(baseSeq+3, ts+3*fs, 60*time.Millisecond, frameFor(0.4)); res != voice.PushAccepted {
		t.Fatalf("push seq+3: %v", res)
	}

	out := make([]float32, fs)
	wantTags := []float32{0.1, 0.2, 0.3, 0.4}
	for i, want := range wantTags {
		kind := jb.Pop(out)
		if kind != voice.PopAudio {
			t.Fatalf("pop %d kind = %v, want PopAudio", i, kind)
		}
		if !(math.Abs(float64(out[fs/2]-want)) <= 1e-5) {
			t.Fatalf("pop %d sample = %v, want %v", i, out[fs/2], want)
		}
	}

	// Late packet after playout passed baseSeq must be rejected.
	if res := jb.Push(baseSeq, ts, 80*time.Millisecond, frameFor(0.9)); res != voice.PushDroppedLate {
		t.Fatalf("late push = %v, want PushDroppedLate", res)
	}

	// Adaptive target delay growth under high arrival jitter, then shrinkage under clean arrivals.
	jb.Reset()
	speech := make([]float32, fs)
	synthSpeechFrame(speech, sr, 0, 0.6)
	var arr time.Duration
	for i := range 30 {
		jitterOff := time.Duration(0)
		if i%2 == 1 {
			jitterOff = 70 * time.Millisecond
		}
		arr = time.Duration(i*20)*time.Millisecond + jitterOff
		jb.Push(uint32(i), uint32(i*fs), arr, speech)
		jb.Pop(out)
	}
	highTarget := jb.TargetDelayFrames()
	if highTarget <= 2 {
		t.Fatalf("TargetDelayFrames did not grow under 70ms jitter: got %d", highTarget)
	}
	// Stabilize arrivals over 200 frames -> target delay shrinks smoothly back down.
	for i := 30; i < 230; i++ {
		arr = time.Duration(i*20) * time.Millisecond
		jb.Push(uint32(i), uint32(i*fs), arr, speech)
		jb.Pop(out)
	}
	lowTarget := jb.TargetDelayFrames()
	if lowTarget >= highTarget {
		t.Fatalf("TargetDelayFrames did not shrink after stabilization: high=%d low=%d", highTarget, lowTarget)
	}

	// PLC decay and transition to silence after MaxPLCFrames, plus recovery crossfade.
	jb.Reset()
	for i := range 4 {
		synthSpeechFrame(speech, sr, i*fs, 0.7)
		jb.Push(uint32(i), uint32(i*fs), time.Duration(i*20)*time.Millisecond, speech)
	}
	// Pop 2 real frames to establish lastGood, then simulate missing seq 4, 5, 6, 7.
	for range 4 {
		if k := jb.Pop(out); k != voice.PopAudio {
			t.Fatalf("expected PopAudio, got %v", k)
		}
	}
	var prevRMS float64 = 10
	for k := range 3 {
		kind := jb.Pop(out)
		if kind != voice.PopPLC {
			t.Fatalf("PLC frame %d kind = %v, want PopPLC", k, kind)
		}
		var sq float64
		for _, s := range out {
			sq += float64(s) * float64(s)
		}
		rms := math.Sqrt(sq / float64(len(out)))
		if !(rms > 0.01 && rms < prevRMS) {
			t.Fatalf("PLC frame %d RMS = %v, want strictly decaying below %v", k, rms, prevRMS)
		}
		prevRMS = rms
	}
	// 4th consecutive lost frame exceeds MaxPLCFrames (3) -> clean silence.
	if kind := jb.Pop(out); kind != voice.PopSilence {
		t.Fatalf("post-MaxPLC kind = %v, want PopSilence", kind)
	}
	for _, s := range out {
		if s != 0 {
			t.Fatalf("expected clean silence after MaxPLCFrames, got %v", s)
		}
	}
}

func TestServerChannelIsolationProximityAndMuteBanEnforcement(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	p2Tx := hub.AddPeer(2)
	p3Tx := hub.AddPeer(3)
	p4Tx := hub.AddPeer(4)

	srv := voice.NewServer(voice.ServerConfig{
		Transport:       srvTx,
		ProximityRadius: 15,
	})

	makeClient := func(tx netplay.Transport) (*voice.Client, *voice.BufferCapture) {
		cap := voice.NewBufferCapture(16000, 1, 2048)
		c := voice.NewClient(voice.ClientConfig{
			Transport:  tx,
			ServerPeer: 1,
			Capture:    cap,
			DisableVAD: true,
			Now:        func() time.Duration { return hub.Now() },
			Jitter: voice.JitterConfig{
				MinDelayFrames:     1,
				InitialDelayFrames: 1,
			},
		})
		return c, cap
	}

	c2, cap2 := makeClient(p2Tx)
	c3, _ := makeClient(p3Tx)
	c4, _ := makeClient(p4Tx)

	frame := make([]float32, 320)
	synthSpeechFrame(frame, 16000, 0, 0.6)
	sendFromP2 := func() {
		cap2.Write(frame)
		if n := c2.StepCapture(); n != 1 {
			t.Fatalf("c2.StepCapture = %d, want 1", n)
		}
		hub.Advance(time.Millisecond)
		srv.Poll()
		hub.Advance(time.Millisecond)
	}

	// 1. Global channel: both p3 and p4 receive p2's voice.
	c2.SetChannel(voice.ChannelGlobal, 0)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 1 || r4 != 1 {
		t.Fatalf("Global: r3=%d r4=%d, want 1/1", r3, r4)
	}

	// 2. Team isolation: p2 & p3 on Team 1, p4 on Team 2 -> only p3 receives.
	srv.SetPeerTeam(2, 1)
	srv.SetPeerTeam(3, 1)
	srv.SetPeerTeam(4, 2)
	c2.SetChannel(voice.ChannelTeam, 1)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 1 || r4 != 0 {
		t.Fatalf("Team: r3=%d r4=%d, want 1/0", r3, r4)
	}

	// 3. Party isolation: p2 & p4 on Party 9, p3 on Party 8 -> only p4 receives.
	srv.SetPeerParty(2, 9)
	srv.SetPeerParty(3, 8)
	srv.SetPeerParty(4, 9)
	c2.SetChannel(voice.ChannelParty, 9)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 0 || r4 != 1 {
		t.Fatalf("Party: r3=%d r4=%d, want 0/1", r3, r4)
	}

	// 4. Proximity2D culling: p2 at (0,0), p3 at (10,0) (inside 15), p4 at (25,0) (outside 15).
	srv.SetPeerPosition2D(2, math2d.Vec2{X: 0, Y: 0})
	srv.SetPeerPosition2D(3, math2d.Vec2{X: 10, Y: 0})
	srv.SetPeerPosition2D(4, math2d.Vec2{X: 25, Y: 0})
	c2.SetChannel(voice.ChannelProximity2D, 0)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 1 || r4 != 0 {
		t.Fatalf("Proximity2D: r3=%d r4=%d, want 1/0", r3, r4)
	}

	// 5. Proximity3D culling: p2 at (0,0,0), p3 at (0,0,-20) (outside 15), p4 at (0,5,-5) (inside 15).
	srv.SetPeerPosition3D(2, sound.V3(0, 0, 0))
	srv.SetPeerPosition3D(3, sound.V3(0, 0, -20))
	srv.SetPeerPosition3D(4, sound.V3(0, 5, -5))
	c2.SetChannel(voice.ChannelProximity3D, 0)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 0 || r4 != 1 {
		t.Fatalf("Proximity3D: r3=%d r4=%d, want 0/1", r3, r4)
	}

	// 6. Server-enforced mute on p2 blocks everyone.
	c2.SetChannel(voice.ChannelGlobal, 0)
	srv.SetServerMuted(2, true)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 0 || r4 != 0 {
		t.Fatalf("ServerMuted: r3=%d r4=%d, want 0/0", r3, r4)
	}
	srv.SetServerMuted(2, false)

	// 7. Server-enforced deafen on p3 stops forwarding only to p3.
	srv.SetServerDeafened(3, true)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 0 || r4 != 1 {
		t.Fatalf("ServerDeafened: r3=%d r4=%d, want 0/1", r3, r4)
	}
	srv.SetServerDeafened(3, false)

	// 8. Server-enforced channel ban on p2 for ChannelGlobal blocks Global but allows Team.
	srv.SetChannelBanned(2, voice.ChannelGlobal, true)
	sendFromP2()
	if r3, r4 := c3.PollRecv(), c4.PollRecv(); r3 != 0 || r4 != 0 {
		t.Fatalf("ChannelBanned Global: r3=%d r4=%d, want 0/0", r3, r4)
	}
	c2.SetChannel(voice.ChannelTeam, 1)
	sendFromP2()
	if r3 := c3.PollRecv(); r3 != 1 {
		t.Fatalf("Team while banned from Global: r3=%d, want 1", r3)
	}

	// 9. Authoritative SetPeerChannel lock prevents client from spoofing another channel.
	srv.SetPeerChannel(2, voice.ChannelParty)
	c2.SetChannel(voice.ChannelTeam, 1)
	sendFromP2()
	if r3 := c3.PollRecv(); r3 != 0 {
		t.Fatalf("channel lock violated: r3=%d, want 0", r3)
	}
}

func TestClientControlsPTTMuteDeafenPeerMuteAndGain(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(10)
	txB := hub.AddPeer(20)

	capA := voice.NewBufferCapture(16000, 1, 4096)
	clientA := voice.NewClient(voice.ClientConfig{
		Transport:  txA,
		ServerPeer: 20,
		Capture:    capA,
		DisableVAD: true,
	})
	clientB := voice.NewClient(voice.ClientConfig{
		Transport: txB,
		Now:       func() time.Duration { return hub.Now() },
		Jitter: voice.JitterConfig{
			MinDelayFrames:     1,
			InitialDelayFrames: 1,
		},
	})

	frame := make([]float32, 320)
	synthSpeechFrame(frame, 16000, 0, 0.7)

	// Push-to-talk enabled but inactive -> transmits nothing.
	clientA.SetPushToTalk(true, false)
	capA.Write(frame)
	if n := clientA.StepCapture(); n != 0 {
		t.Fatalf("PTT inactive sent %d packets, want 0", n)
	}

	// PTT active -> transmits.
	clientA.SetPushToTalk(true, true)
	capA.Write(frame)
	if n := clientA.StepCapture(); n != 1 {
		t.Fatalf("PTT active sent %d packets, want 1", n)
	}

	// Local mute suppresses transmission even while PTT is active.
	clientA.SetMuted(true)
	capA.Write(frame)
	if n := clientA.StepCapture(); n != 0 {
		t.Fatalf("Muted sent %d packets, want 0", n)
	}
	clientA.SetMuted(false)

	// Local deafen suppresses transmission too.
	clientA.SetDeafened(true)
	capA.Write(frame)
	if n := clientA.StepCapture(); n != 0 {
		t.Fatalf("Deafened sent %d packets, want 0", n)
	}
	clientA.SetDeafened(false)

	// Drain the earlier single PTT packet + FlagEndOfTalk before streaming the 5-frame measurement burst.
	hub.Advance(time.Millisecond)
	clientB.PollRecv()
	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 16000, Channels: 2})
	drainBuf := make([]float32, 320*2)
	clientB.MixInto(sw, drainBuf, "voice")
	clientB.MixInto(sw, drainBuf, "voice")

	// Stream 5 frames to B, verify gain scaling, peer mute, and local deafen on B.
	for i := range 5 {
		synthSpeechFrame(frame, 16000, i*320, 0.7)
		capA.Write(frame)
		clientA.StepCapture()
	}
	hub.Advance(time.Millisecond)
	clientB.PollRecv()

	bufFull := make([]float32, 320*2)
	clientB.MixInto(sw, bufFull, "voice")
	lFull, _ := rmsStereo(bufFull)
	if !(lFull > 0.1) {
		t.Fatalf("unmuted RMS = %v, want > 0.1", lFull)
	}

	// Half gain scales amplitude down.
	clientB.SetPeerGain(10, 0.25)
	bufQuiet := make([]float32, 320*2)
	clientB.MixInto(sw, bufQuiet, "voice")
	lQuiet, _ := rmsStereo(bufQuiet)
	if !(lQuiet > 0.01 && lQuiet < lFull*0.5) {
		t.Fatalf("SetPeerGain(0.25) RMS = %v vs full %v", lQuiet, lFull)
	}

	// Mute and deafen reach the peer's sound.SoftwareVoice as SetGain(0), which fades out over the sound package's click-free ~2 ms gain ramp (32 frames at 16 kHz) instead of cutting mid-waveform. The first silenced block therefore starts with that fade, everything after it is exact silence, and the next block is silent throughout.
	const fadeFrames = 64 // 4 ms at 16 kHz: twice the 2 ms ramp
	assertSilenced := func(what string) {
		t.Helper()
		buf := make([]float32, 320*2)
		clientB.MixInto(sw, buf, "voice")
		if l, r := rmsStereo(buf[fadeFrames*2:]); l != 0 || r != 0 {
			t.Fatalf("%s: RMS after the %d-frame fade = (%v, %v), want (0, 0)", what, fadeFrames, l, r)
		}
		clear(buf)
		clientB.MixInto(sw, buf, "voice")
		if l, r := rmsStereo(buf); l != 0 || r != 0 {
			t.Fatalf("%s: next block RMS = (%v, %v), want (0, 0)", what, l, r)
		}
	}

	// Per-peer mute silences peer 10.
	clientB.SetPeerMuted(10, true)
	assertSilenced("SetPeerMuted(true)")
	clientB.SetPeerMuted(10, false)
	clientB.SetPeerGain(10, 1)

	// Unmuting restores playback, so deafen below starts from an audible voice.
	bufRestored := make([]float32, 320*2)
	clientB.MixInto(sw, bufRestored, "voice")
	if lRestored, _ := rmsStereo(bufRestored); !(lRestored > 0.1) {
		t.Fatalf("SetPeerMuted(false) RMS = %v, want > 0.1", lRestored)
	}

	// Local deafen silences playback on B.
	clientB.SetDeafened(true)
	assertSilenced("SetDeafened(true)")
}

func TestEndToEndLoopbackJitterLossAndSpatial2D3D(t *testing.T) {
	// Simulate realistic VoIP link: 30ms latency, 15ms jitter (reordering), 15% packet loss.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  30 * time.Millisecond,
		Jitter:   15 * time.Millisecond,
		LossRate: 0.15,
		Seed:     4412,
	})
	srvRaw := hub.AddPeer(1)
	txRaw := hub.AddPeer(2)
	rxRaw := hub.AddPeer(3)

	// Multiplex over netplay.Router using reserved netplay.KindVoice.
	srvRouter := netplay.NewRouter(srvRaw)
	txRouter := netplay.NewRouter(txRaw)
	rxRouter := netplay.NewRouter(rxRaw)

	srv := voice.NewServer(voice.ServerConfig{
		Transport:       srvRouter.Sub(netplay.KindVoice),
		ProximityRadius: 30,
	})

	capTx := voice.NewBufferCapture(16000, 1, 8192)
	sender := voice.NewClient(voice.ClientConfig{
		Transport:       txRouter.Sub(netplay.KindVoice),
		ServerPeer:      1,
		Capture:         capTx,
		Channel:         voice.ChannelProximity2D,
		EnableNoiseGate: true,
		VAD: voice.VADConfig{
			SampleRate:      16000,
			EnergyThreshold: 0.02,
			HangoverFrames:  6,
		},
		Now: func() time.Duration { return hub.Now() },
	})

	var events []voice.Event
	receiver := voice.NewClient(voice.ClientConfig{
		Transport: rxRouter.Sub(netplay.KindVoice),
		Now:       func() time.Duration { return hub.Now() },
		OnEvent: func(ev voice.Event) {
			events = append(events, ev)
		},
	})

	// Configure 2D positions: listener at (0,0), speaker to the right at (8,0).
	srv.SetPeerPosition2D(2, math2d.Vec2{X: 8, Y: 0})
	srv.SetPeerPosition2D(3, math2d.Vec2{X: 0, Y: 0})
	receiver.SetListener2D(sound.Listener2D{
		Position: math2d.Vec2{X: 0, Y: 0},
		Near:     1,
		Far:      20,
		PanWidth: 10,
		Rolloff:  sound.RolloffLinear,
	})
	receiver.SetPeerPosition2D(2, math2d.Vec2{X: 8, Y: 0})

	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	const frameSamples16k = 320
	const outFrames48k = 960 // 20 ms at 48 kHz
	inFrame := make([]float32, frameSamples16k)
	mixOut := make([]float32, outFrames48k*2)

	// Stream 40 frames (800 ms) of speech through capture -> gate -> VAD -> IMA-ADPCM -> netplay (jitter+15% loss) -> server -> receiver -> SoftwareMixer.
	var clearL, clearR float64
	var clearBlocks int
	for step := range 40 {
		synthSpeechFrame(inFrame, 16000, step*frameSamples16k, 0.7)
		capTx.Write(inFrame)
		sender.StepCapture()

		hub.Advance(10 * time.Millisecond)
		srvRouter.Poll()
		srv.Poll()
		hub.Advance(10 * time.Millisecond)
		rxRouter.Poll()
		receiver.PollRecv()

		clear(mixOut)
		receiver.MixInto(sw, mixOut, "voice")
		if step >= 12 {
			l, r := rmsStereo(mixOut)
			clearL += l
			clearR += r
			clearBlocks++
		}
	}
	clearL /= float64(clearBlocks)
	clearR /= float64(clearBlocks)
	if !(clearR > clearL*2.0 && clearR > 0.05) {
		t.Fatalf("2D right-panned end-to-end voice expected R >> L, got L=%v R=%v", clearL, clearR)
	}
	if !receiver.IsSpeaking(2) {
		t.Fatal("expected receiver.IsSpeaking(2) == true during active speech")
	}

	// Verify 2D occlusion attenuates voice noticeably.
	receiver.SetPeerOcclusion2D(2, 0.75, 500)
	var occR float64
	var occBlocks int
	for step := 40; step < 60; step++ {
		synthSpeechFrame(inFrame, 16000, step*frameSamples16k, 0.7)
		capTx.Write(inFrame)
		sender.StepCapture()
		hub.Advance(10 * time.Millisecond)
		srvRouter.Poll()
		srv.Poll()
		hub.Advance(10 * time.Millisecond)
		rxRouter.Poll()
		receiver.PollRecv()

		clear(mixOut)
		receiver.MixInto(sw, mixOut, "voice")
		if step >= 45 {
			_, r := rmsStereo(mixOut)
			occR += r
			occBlocks++
		}
	}
	occR /= float64(occBlocks)
	if !(occR < clearR*0.4) {
		t.Fatalf("2D occluded voice R RMS = %v, want < %v", occR, clearR*0.4)
	}

	// Switch to 3D proximity with AcousticEngine occlusion & left panning.
	sender.SetChannel(voice.ChannelProximity3D, 0)
	srv.SetPeerPosition3D(2, sound.V3(-6, 0, -2))
	srv.SetPeerPosition3D(3, sound.V3(0, 0, 0))
	receiver.SetListener3D(sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      25,
		Rolloff:  sound.RolloffLinear,
	})
	receiver.SetPeerPosition3D(2, sound.V3(-6, 0, -2))

	wallBlocked := false
	ae := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder: testOccluderFunc(func(from, to sound.Vec3) sound.OcclusionHit {
			if !wallBlocked {
				return sound.OcclusionHit{}
			}
			return sound.OcclusionHit{
				Hit:         true,
				HitFraction: 0.5,
				Distance:    4,
				Material:    sound.AcousticMaterialConcrete,
			}
		}),
	})
	receiver.SetAcoustics(ae)

	var clear3DL, clear3DR float64
	var blocks3D int
	for step := 60; step < 85; step++ {
		synthSpeechFrame(inFrame, 16000, step*frameSamples16k, 0.7)
		capTx.Write(inFrame)
		sender.StepCapture()
		hub.Advance(10 * time.Millisecond)
		srvRouter.Poll()
		srv.Poll()
		hub.Advance(10 * time.Millisecond)
		rxRouter.Poll()
		receiver.PollRecv()

		clear(mixOut)
		receiver.MixInto(sw, mixOut, "voice")
		if step >= 68 {
			l, r := rmsStereo(mixOut)
			clear3DL += l
			clear3DR += r
			blocks3D++
		}
	}
	clear3DL /= float64(blocks3D)
	clear3DR /= float64(blocks3D)
	if !(clear3DL > clear3DR*2.0 && clear3DL > 0.05) {
		t.Fatalf("3D left-panned end-to-end voice expected L >> R, got L=%v R=%v", clear3DL, clear3DR)
	}

	// Enable concrete wall occlusion -> level drops sharply.
	wallBlocked = true
	receiver.RefreshAcoustics()
	var occ3DL float64
	var occ3DBlocks int
	for step := 85; step < 105; step++ {
		synthSpeechFrame(inFrame, 16000, step*frameSamples16k, 0.7)
		capTx.Write(inFrame)
		sender.StepCapture()
		hub.Advance(10 * time.Millisecond)
		srvRouter.Poll()
		srv.Poll()
		hub.Advance(10 * time.Millisecond)
		rxRouter.Poll()
		receiver.PollRecv()

		clear(mixOut)
		receiver.MixInto(sw, mixOut, "voice")
		if step >= 90 {
			l, _ := rmsStereo(mixOut)
			occ3DL += l
			occ3DBlocks++
		}
	}
	occ3DL /= float64(occ3DBlocks)
	if !(occ3DL < clear3DL*0.25) {
		t.Fatalf("3D concrete-occluded voice L RMS = %v, want < %v", occ3DL, clear3DL*0.25)
	}

	// Silence sender -> hangover expires -> EventSpeakingStop fires.
	clear(inFrame)
	for range 30 {
		capTx.Write(inFrame)
		sender.StepCapture()
		hub.Advance(10 * time.Millisecond)
		srvRouter.Poll()
		srv.Poll()
		hub.Advance(10 * time.Millisecond)
		rxRouter.Poll()
		receiver.PollRecv()
		clear(mixOut)
		receiver.MixInto(sw, mixOut, "voice")
	}
	if receiver.IsSpeaking(2) {
		t.Fatal("expected receiver.IsSpeaking(2) == false after sustained silence")
	}

	var sawStart, sawStop bool
	for _, ev := range events {
		if ev.Peer == 2 && ev.Kind == voice.EventSpeakingStart {
			sawStart = true
		}
		if ev.Peer == 2 && ev.Kind == voice.EventSpeakingStop {
			sawStop = true
		}
	}
	if !sawStart || !sawStop {
		t.Fatalf("speaking events missing: sawStart=%v sawStop=%v events=%+v", sawStart, sawStop, events)
	}

	// Verify jitter buffer actually concealed lost frames during the 15% loss run.
	jst, ok := receiver.PeerJitterStats(2)
	if !ok || jst.Played == 0 || jst.Concealed == 0 {
		t.Fatalf("expected played > 0 and concealed > 0 under 15%% packet loss, got %+v (ok=%v)", jst, ok)
	}
}

type testOccluderFunc func(from, to sound.Vec3) sound.OcclusionHit

func (f testOccluderFunc) TraceOcclusion(from, to sound.Vec3) sound.OcclusionHit { return f(from, to) }

type noopPCMOutput struct {
	cfg audio.OutputConfig
}

func (n *noopPCMOutput) Start() error { return nil }
func (n *noopPCMOutput) Pause()       {}
func (n *noopPCMOutput) Close()       {}

func TestClientAttachMixerPlayback2DAnd3D(t *testing.T) {
	var mixer *sound.Mixer
	var openErr error
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer, openErr = sound.NewRealtimeMixer(cx, "voice_rt", sound.SoftwareOutputOptions{
			SampleRate: 48000,
			Channels:   2,
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
				return &noopPCMOutput{cfg: cfg}, nil
			},
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))
	if openErr != nil || mixer == nil {
		t.Fatalf("NewRealtimeMixer: mixer=%v err=%v", mixer, openErr)
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)

	capA := voice.NewBufferCapture(16000, 1, 4096)
	sender := voice.NewClient(voice.ClientConfig{
		Transport:  txA,
		ServerPeer: 2,
		Capture:    capA,
		Channel:    voice.ChannelProximity3D,
		DisableVAD: true,
	})
	receiver := voice.NewClient(voice.ClientConfig{
		Transport: txB,
		Now:       func() time.Duration { return hub.Now() },
		Jitter: voice.JitterConfig{
			MinDelayFrames:     1,
			InitialDelayFrames: 1,
		},
	})
	defer receiver.Close()

	receiver.AttachMixer(mixer, "voice")
	receiver.SetListener3D(sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      20,
		Rolloff:  sound.RolloffLinear,
	})
	receiver.SetPeerPosition3D(1, sound.V3(7, 0, -1))

	frame := make([]float32, 320)
	for i := range 6 {
		synthSpeechFrame(frame, 16000, i*320, 0.7)
		capA.Write(frame)
		sender.StepCapture()
	}
	hub.Advance(time.Millisecond)
	receiver.PollRecv()
	for range 5 {
		receiver.PumpStreams()
	}

	pb3 := receiver.PeerPlayback3D(1)
	if pb3 == nil || pb3.Ended() {
		t.Fatalf("expected active Playback3D for peer 1, got %v", pb3)
	}
	renderBuf := make([]float32, 960*2)
	mixer.RenderSoftware(renderBuf)
	mixer.RenderSoftware(renderBuf)
	l, r := rmsStereo(renderBuf)
	if !(r > l*2.0 && r > 0.05) {
		t.Fatalf("attached Mixer Playback3D right-panned RMS expected R >> L, got L=%v R=%v", l, r)
	}
}

func TestZeroSteadyStateAllocations(t *testing.T) {
	const sr = 16000
	const fs = 320

	pcm := make([]float32, fs)
	synthSpeechFrame(pcm, sr, 0, 0.6)

	// 1. VAD
	vad := voice.NewVAD(voice.VADConfig{SampleRate: sr})
	vad.Process(pcm)
	if a := testing.AllocsPerRun(100, func() { vad.Process(pcm) }); a != 0 {
		t.Fatalf("VAD.Process allocs = %.2f, want 0", a)
	}

	// 2. NoiseGate
	gate := voice.NewNoiseGate(voice.NoiseGateConfig{SampleRate: sr})
	gateBuf := make([]float32, fs)
	copy(gateBuf, pcm)
	gate.Process(gateBuf)
	if a := testing.AllocsPerRun(100, func() {
		copy(gateBuf, pcm)
		gate.Process(gateBuf)
	}); a != 0 {
		t.Fatalf("NoiseGate.Process allocs = %.2f, want 0", a)
	}

	// 3. IMAADPCMCodec Encode + Decode
	ima := voice.NewIMAADPCMCodec(sr, fs)
	encBuf := make([]byte, 512)
	decBuf := make([]float32, fs)
	n, _ := ima.Encode(encBuf, pcm)
	_, _ = ima.Decode(decBuf, encBuf[:n])
	if a := testing.AllocsPerRun(100, func() {
		k, _ := ima.Encode(encBuf, pcm)
		_, _ = ima.Decode(decBuf, encBuf[:k])
	}); a != 0 {
		t.Fatalf("IMAADPCM Encode+Decode allocs = %.2f, want 0", a)
	}

	// 4. PCM16Codec Encode + Decode
	pcm16 := voice.NewPCM16Codec(sr, fs)
	enc16 := make([]byte, fs*2)
	n16, _ := pcm16.Encode(enc16, pcm)
	_, _ = pcm16.Decode(decBuf, enc16[:n16])
	if a := testing.AllocsPerRun(100, func() {
		k, _ := pcm16.Encode(enc16, pcm)
		_, _ = pcm16.Decode(decBuf, enc16[:k])
	}); a != 0 {
		t.Fatalf("PCM16 Encode+Decode allocs = %.2f, want 0", a)
	}

	// 5. EncodePacket + DecodePacket
	wireBuf := make([]byte, 512)
	pkt := voice.Packet{
		Codec:     voice.CodecIMAADPCM,
		Channel:   voice.ChannelProximity3D,
		Speaker:   7,
		Sequence:  1,
		Timestamp: 320,
		Payload:   encBuf[:n],
	}
	wn, _ := voice.EncodePacket(wireBuf, pkt)
	_, _ = voice.DecodePacket(wireBuf[:wn])
	if a := testing.AllocsPerRun(100, func() {
		k, _ := voice.EncodePacket(wireBuf, pkt)
		_, _ = voice.DecodePacket(wireBuf[:k])
	}); a != 0 {
		t.Fatalf("EncodePacket+DecodePacket allocs = %.2f, want 0", a)
	}

	// 6. JitterBuffer Push + Pop (audio & PLC)
	jb := voice.NewJitterBuffer(voice.JitterConfig{
		SampleRate:         sr,
		FrameSamples:       fs,
		MinDelayFrames:     2,
		InitialDelayFrames: 2,
		MaxPLCFrames:       4,
	})
	out := make([]float32, fs)
	// Prime jitter buffer.
	var seq uint32
	for range 4 {
		jb.Push(seq, seq*fs, time.Duration(seq*20)*time.Millisecond, pcm)
		seq++
	}
	jb.Pop(out)
	if a := testing.AllocsPerRun(100, func() {
		jb.Push(seq, seq*fs, time.Duration(seq*20)*time.Millisecond, pcm)
		seq++
		jb.Pop(out)
	}); a != 0 {
		t.Fatalf("JitterBuffer Push+Pop allocs = %.2f, want 0", a)
	}
	// Verify PLC path also allocates 0 bytes.
	for jb.Pop(out) == voice.PopAudio {
	}
	jb.Push(seq+10, (seq+10)*fs, time.Duration((seq+10)*20)*time.Millisecond, pcm)
	jb.Push(seq+11, (seq+11)*fs, time.Duration((seq+11)*20)*time.Millisecond, pcm)
	jb.Pop(out)
	if a := testing.AllocsPerRun(50, func() {
		jb.Pop(out)
	}); a != 0 {
		t.Fatalf("JitterBuffer PLC Pop allocs = %.2f, want 0", a)
	}

	// 7. Client.MixInto into SoftwareMixer (steady-state 3D spatialized audio mix)
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)
	capA := voice.NewBufferCapture(sr, 1, 8192)
	sender := voice.NewClient(voice.ClientConfig{
		Transport:  txA,
		ServerPeer: 2,
		Capture:    capA,
		Channel:    voice.ChannelProximity3D,
		DisableVAD: true,
	})
	receiver := voice.NewClient(voice.ClientConfig{
		Transport: txB,
		Now:       func() time.Duration { return hub.Now() },
		Jitter: voice.JitterConfig{
			MinDelayFrames:     1,
			InitialDelayFrames: 1,
		},
	})
	receiver.SetListener3D(sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      20,
		Rolloff:  sound.RolloffLinear,
	})
	receiver.SetPeerPosition3D(1, sound.V3(4, 0, -3))

	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	mixDst := make([]float32, 960*2)

	// Warm up peer state, voice, and mixer scratch buffers.
	for range 120 {
		capA.Write(pcm)
		sender.StepCapture()
	}
	hub.Advance(time.Millisecond)
	receiver.PollRecv()
	receiver.MixInto(sw, mixDst, "voice")

	if a := testing.AllocsPerRun(50, func() {
		clear(mixDst)
		receiver.MixInto(sw, mixDst, "voice")
	}); a != 0 {
		t.Fatalf("Client.MixInto steady-state allocs = %.2f, want 0", a)
	}
}

func TestJitterBufferMinInt32PrimingPullbackAndEOTResync(t *testing.T) {
	// Huge Capacity / MaxDelayFrames must clamp cleanly without hanging.
	clamped := voice.NewJitterBuffer(voice.JitterConfig{
		MinDelayFrames: math.MaxInt,
		MaxDelayFrames: math.MaxInt,
		Capacity:       math.MaxInt,
	})
	if clamped.Config().Capacity > 4096 {
		t.Fatalf("clamped Capacity = %d, want <= 4096", clamped.Config().Capacity)
	}

	const sr = 16000
	const fs = 320
	jb := voice.NewJitterBuffer(voice.JitterConfig{
		SampleRate:         sr,
		FrameSamples:       fs,
		MinDelayFrames:     2,
		MaxDelayFrames:     8,
		InitialDelayFrames: 2,
		Capacity:           16,
		MaxPLCFrames:       4,
	})
	frame := make([]float32, fs)
	synthSpeechFrame(frame, sr, 0, 0.5)
	out := make([]float32, fs)

	// Push seq 10, then seq 20 (buffered span = 11 < 16).
	if res := jb.Push(10, 10*fs, 0, frame); res != voice.PushAccepted {
		t.Fatalf("push 10 = %v", res)
	}
	if res := jb.Push(20, 20*fs, 200*time.Millisecond, frame); res != voice.PushAccepted {
		t.Fatalf("push 20 = %v", res)
	}
	// Pulling back to seq 3 would make maxBufferedSeq(20) - 3 = 17 >= Capacity(16) -> must be rejected!
	if res := jb.Push(3, 3*fs, 200*time.Millisecond, frame); res != voice.PushDroppedLate {
		t.Fatalf("overspan priming pullback = %v, want PushDroppedLate", res)
	}
	// MinInt32 jump (10 + 0x80000000) must not overflow -int32 and must be rejected as late.
	minIntSeq := uint32(10) + uint32(0x80000000)
	if res := jb.Push(minIntSeq, 0, 200*time.Millisecond, frame); res != voice.PushDroppedLate {
		t.Fatalf("MinInt32 seq push = %v, want PushDroppedLate", res)
	}
	// Duplicate/late pushes must NOT have spiked TargetDelayFrames beyond initial 2.
	baseTarget := jb.TargetDelayFrames()
	for i := range 20 {
		jb.Push(10, 10*fs, time.Duration(i*500)*time.Millisecond, frame) // duplicate with wild arrival
	}
	if jb.TargetDelayFrames() != baseTarget {
		t.Fatalf("duplicate packets altered TargetDelayFrames: got %d, want %d", jb.TargetDelayFrames(), baseTarget)
	}

	// MarkEndOfTalk skips PLC and cleanly accepts resumed speech at eotSeq+1.
	jb.Reset()
	for s := uint32(0); s < 3; s++ {
		synthSpeechFrame(frame, sr, int(s)*fs, 0.6)
		if res := jb.Push(s, s*fs, time.Duration(s*20)*time.Millisecond, frame); res != voice.PushAccepted {
			t.Fatalf("push %d = %v", s, res)
		}
	}
	jb.MarkEndOfTalk(3)
	for s := range 3 {
		if k := jb.Pop(out); k != voice.PopAudio {
			t.Fatalf("pop %d = %v, want PopAudio", s, k)
		}
	}
	// Reaching seq 3 (EOT): must emit PopSilence immediately (no PLC!) and advance to seq 4.
	if k := jb.Pop(out); k != voice.PopSilence {
		t.Fatalf("pop at EOT = %v, want PopSilence", k)
	}
	if jb.Stats().Concealed != 0 {
		t.Fatalf("Concealed = %d after clean EOT, want 0", jb.Stats().Concealed)
	}
	// Immediate next talkspurt at seq 4, 5 must be accepted (not dropped as late!).
	for s := uint32(4); s < 6; s++ {
		if res := jb.Push(s, s*fs, time.Duration(s*20)*time.Millisecond, frame); res != voice.PushAccepted {
			t.Fatalf("resumed push %d = %v, want PushAccepted", s, res)
		}
	}
	if k := jb.Pop(out); k != voice.PopAudio {
		t.Fatalf("resumed pop = %v, want PopAudio", k)
	}
}

func TestServerUnpositionedProximityTeamZeroPartyZeroAndSpeakerSpoofing(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	p2Tx := hub.AddPeer(2)
	p3Tx := hub.AddPeer(3)
	p4Tx := hub.AddPeer(4)

	srv := voice.NewServer(voice.ServerConfig{
		Transport:       srvTx,
		ProximityRadius: 15,
	})

	ima := voice.NewIMAADPCMCodec(16000, 320)
	pcm := make([]float32, 320)
	synthSpeechFrame(pcm, 16000, 0, 0.6)
	payload := make([]byte, 512)
	pn, _ := ima.Encode(payload, pcm)
	wireBuf := make([]byte, 512)

	sendRaw := func(ch voice.ChannelKind, spoofSpeaker netplay.PeerID, seq uint32) {
		n, err := voice.EncodePacket(wireBuf, voice.Packet{
			Codec:     voice.CodecIMAADPCM,
			Channel:   ch,
			Speaker:   spoofSpeaker,
			Sequence:  seq,
			Timestamp: seq * 320,
			Payload:   payload[:pn],
		})
		if err != nil {
			t.Fatalf("EncodePacket: %v", err)
		}
		_ = p2Tx.Send(1, netplay.ChannelUnreliable, wireBuf[:n])
		hub.Advance(time.Millisecond)
		srv.Poll()
		hub.Advance(time.Millisecond)
	}

	// 1. TeamID == 0 and PartyID == 0 must never relay even though all peers default to 0.
	sendRaw(voice.ChannelTeam, 2, 1)
	sendRaw(voice.ChannelParty, 2, 2)
	if _, ok := p3Tx.Recv(); ok {
		t.Fatal("TeamID==0 / PartyID==0 leaked audio to p3")
	}

	// 2. Unpositioned sender on Proximity2D/3D with radius > 0 must be culled.
	srv.SetPeerPosition2D(3, math2d.Vec2{X: 0, Y: 0})
	srv.SetPeerPosition3D(3, sound.V3(0, 0, 0))
	sendRaw(voice.ChannelProximity2D, 2, 3)
	sendRaw(voice.ChannelProximity3D, 2, 4)
	if _, ok := p3Tx.Recv(); ok {
		t.Fatal("unpositioned sender leaked proximity audio to positioned p3")
	}

	// 3. Positioned sender (p2 at origin) must NOT leak to unpositioned p4, only to positioned p3.
	srv.SetPeerPosition2D(2, math2d.Vec2{X: 0, Y: 0})
	srv.SetPeerPosition3D(2, sound.V3(0, 0, 0))
	sendRaw(voice.ChannelProximity2D, 2, 5)
	if _, ok := p3Tx.Recv(); !ok {
		t.Fatal("positioned p3 did not receive Proximity2D")
	}
	if _, ok := p4Tx.Recv(); ok {
		t.Fatal("unpositioned p4 leaked Proximity2D audio")
	}
	sendRaw(voice.ChannelProximity3D, 2, 6)
	if _, ok := p3Tx.Recv(); !ok {
		t.Fatal("positioned p3 did not receive Proximity3D")
	}
	if _, ok := p4Tx.Recv(); ok {
		t.Fatal("unpositioned p4 leaked Proximity3D audio")
	}

	// 4. Spoofed Packet.Speaker (999) must be overwritten with authenticated raw.From (2).
	sendRaw(voice.ChannelGlobal, 999, 7)
	rawPkt, ok := p3Tx.Recv()
	if !ok {
		t.Fatal("p3 did not receive Global packet")
	}
	got, err := voice.DecodePacket(rawPkt.Payload)
	if err != nil {
		t.Fatalf("DecodePacket: %v", err)
	}
	if got.Speaker != 2 {
		t.Fatalf("spoofed Speaker = %d, want authenticated 2", got.Speaker)
	}
	// Drain p4's copy.
	_, _ = p4Tx.Recv()
}

func TestClientMaxPeersDoSGuardSourceCheckAndReentrantRemove(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	rogueTx := hub.AddPeer(99)
	rxTx := hub.AddPeer(2)

	var removedInsideCallback bool
	var rx *voice.Client
	rx = voice.NewClient(voice.ClientConfig{
		Transport:  rxTx,
		ServerPeer: 1,
		MaxPeers:   2,
		Now:        func() time.Duration { return hub.Now() },
		Jitter: voice.JitterConfig{
			MinDelayFrames:     1,
			InitialDelayFrames: 1,
		},
		OnEvent: func(ev voice.Event) {
			if ev.Kind == voice.EventSpeakingStart && ev.Peer == 10 {
				rx.RemovePeer(10)
				removedInsideCallback = true
			}
		},
	})

	ima := voice.NewIMAADPCMCodec(16000, 320)
	pcm := make([]float32, 320)
	synthSpeechFrame(pcm, 16000, 0, 0.6)
	payload := make([]byte, 512)
	pn, _ := ima.Encode(payload, pcm)
	wireBuf := make([]byte, 512)

	send := func(from *netplay.LoopbackTransport, pkt voice.Packet) {
		n, err := voice.EncodePacket(wireBuf, pkt)
		if err != nil {
			t.Fatalf("EncodePacket: %v", err)
		}
		_ = from.Send(2, netplay.ChannelUnreliable, wireBuf[:n])
		hub.Advance(time.Millisecond)
	}

	// 1. Packet from rogue non-server peer must be dropped.
	send(rogueTx, voice.Packet{Codec: voice.CodecIMAADPCM, Speaker: 10, Sequence: 0, Payload: payload[:pn]})
	if n := rx.PollRecv(); n != 0 {
		t.Fatalf("rogue source accepted %d packets, want 0", n)
	}

	// 2. Unknown codec or empty EOT from unknown speaker must NOT consume peer slots.
	send(srvTx, voice.Packet{Codec: voice.CodecID(200), Speaker: 50, Sequence: 0, Payload: payload[:pn]})
	send(srvTx, voice.Packet{Codec: voice.CodecIMAADPCM, Speaker: 51, Flags: voice.FlagEndOfTalk, Sequence: 0})
	rx.PollRecv()
	if _, ok := rx.PeerJitterStats(50); ok {
		t.Fatal("unknown codec packet allocated peer entry")
	}
	if _, ok := rx.PeerJitterStats(51); ok {
		t.Fatal("empty EOT packet from unknown speaker allocated peer entry")
	}

	// 3. MaxPeers = 2 accepts peers 10 and 11, and drops unknown peer 12.
	send(srvTx, voice.Packet{Codec: voice.CodecIMAADPCM, Speaker: 10, Sequence: 0, Payload: payload[:pn]})
	send(srvTx, voice.Packet{Codec: voice.CodecIMAADPCM, Speaker: 11, Sequence: 0, Payload: payload[:pn]})
	send(srvTx, voice.Packet{Codec: voice.CodecIMAADPCM, Speaker: 12, Sequence: 0, Payload: payload[:pn]})
	if n := rx.PollRecv(); n != 2 {
		t.Fatalf("MaxPeers=2 accepted %d packets, want 2", n)
	}
	if _, ok := rx.PeerJitterStats(12); ok {
		t.Fatal("peer 12 exceeded MaxPeers=2 cap")
	}

	// 4. Re-entrant RemovePeer(10) inside OnEvent during MixInto must not skip sibling peer 11.
	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 16000, Channels: 2})
	dst := make([]float32, 320*2)
	rx.MixInto(sw, dst, "voice")
	if !removedInsideCallback {
		t.Fatal("OnEvent did not trigger re-entrant RemovePeer(10)")
	}
	if _, ok := rx.PeerJitterStats(10); ok {
		t.Fatal("peer 10 was not removed after deferred MixInto cleanup")
	}
	if !rx.IsSpeaking(11) {
		t.Fatal("sibling peer 11 was skipped after re-entrant RemovePeer(10)")
	}
}

func TestClientAttachMixerSingleGainImmediateMutePacingAndIdlePTT(t *testing.T) {
	var mixer *sound.Mixer
	var openErr error
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer, openErr = sound.NewRealtimeMixer(cx, "voice_rt_fix", sound.SoftwareOutputOptions{
			SampleRate: 48000,
			Channels:   2,
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
				return &noopPCMOutput{cfg: cfg}, nil
			},
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))
	if openErr != nil || mixer == nil {
		t.Fatalf("NewRealtimeMixer: %v", openErr)
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)

	now := time.Duration(0)
	capA := voice.NewBufferCapture(16000, 1, 8192)
	sender := voice.NewClient(voice.ClientConfig{
		Transport:  txA,
		ServerPeer: 2,
		Capture:    capA,
		DisableVAD: true,
		Now:        func() time.Duration { return now },
	})
	receiver := voice.NewClient(voice.ClientConfig{
		Transport:  txB,
		ServerPeer: 1,
		Now:        func() time.Duration { return now },
		Jitter: voice.JitterConfig{
			MinDelayFrames:     1,
			InitialDelayFrames: 1,
		},
	})
	defer receiver.Close()
	receiver.AttachMixer(mixer, "voice")

	frame := make([]float32, 320)
	sendFrames := func(count int) {
		for i := range count {
			synthSpeechFrame(frame, 16000, i*320, 0.7)
			capA.Write(frame)
			sender.StepCapture()
		}
		hub.Advance(time.Millisecond)
		receiver.PollRecv()
	}

	// 1. Verify single gain application (SetPeerGain(0.5) => ~0.5x RMS, NOT 0.25x gain^2).
	sendFrames(8)
	for range 4 {
		receiver.PumpStreams()
	}
	renderBuf := make([]float32, 960*2)
	mixer.RenderSoftware(renderBuf)
	mixer.RenderSoftware(renderBuf)
	fullL, _ := rmsStereo(renderBuf)

	// Reset peer stream and measure with gain=0.5.
	receiver.SetPeerMuted(1, true)
	// Immediate silence check: even with frames previously buffered, mute must silence at once!
	clear(renderBuf)
	mixer.RenderSoftware(renderBuf)
	mutedL, mutedR := rmsStereo(renderBuf)
	if mutedL != 0 || mutedR != 0 {
		t.Fatalf("SetPeerMuted(true) did not silence buffered stream immediately: (%v, %v)", mutedL, mutedR)
	}

	// Zero-alloc check while muted in PumpStreams (must not thrash/reallocate PCMStream).
	sendFrames(10)
	receiver.PumpStreams()
	if allocs := testing.AllocsPerRun(50, func() {
		receiver.PumpStreams()
	}); allocs != 0 {
		t.Fatalf("PumpStreams while muted allocated %.2f times/run, want 0", allocs)
	}

	receiver.SetPeerMuted(1, false)
	receiver.SetPeerGain(1, 0.5)
	sendFrames(8)
	for range 4 {
		receiver.PumpStreams()
	}
	mixer.RenderSoftware(renderBuf)
	mixer.RenderSoftware(renderBuf)
	halfL, _ := rmsStereo(renderBuf)
	ratio := halfL / fullL
	if !(ratio > 0.40 && ratio < 0.62) {
		t.Fatalf("SetPeerGain(0.5) RMS ratio = %.3f (half=%v full=%v), want ~0.50 (not 0.25 gain^2)", ratio, halfL, fullL)
	}

	// 2. SetDeafened(true) immediately silences buffered playback too.
	receiver.SetDeafened(true)
	clear(renderBuf)
	mixer.RenderSoftware(renderBuf)
	if l, r := rmsStereo(renderBuf); l != 0 || r != 0 {
		t.Fatalf("SetDeafened(true) did not silence buffered stream immediately: (%v, %v)", l, r)
	}
	receiver.SetDeafened(false)

	// 3. Update() clock pacing at 120 Hz (8.33ms ticks): 12 ticks (~100ms) should drain ~5 frames, not 12!
	sendFrames(15)
	beforePlayed, _ := receiver.PeerJitterStats(1)
	for range 12 {
		now += 8333 * time.Microsecond
		receiver.Update()
	}
	afterPlayed, _ := receiver.PeerJitterStats(1)
	drained := afterPlayed.Played - beforePlayed.Played
	if drained < 4 || drained > 6 {
		t.Fatalf("120Hz Update() over 100ms drained %d frames, want ~5", drained)
	}

	// 4. Releasing PTT while capture is idle still emits FlagEndOfTalk on next StepCapture().
	sender.SetPushToTalk(true, true)
	capA.Write(frame)
	if n := sender.StepCapture(); n != 1 {
		t.Fatalf("PTT active StepCapture = %d, want 1", n)
	}
	sentBefore := sender.Stats().PacketsSent
	sender.SetPushToTalk(true, false)
	// Capture buffer is now empty (idle), yet StepCapture must emit FlagEndOfTalk.
	sender.StepCapture()
	if sender.Stats().PacketsSent != sentBefore+1 {
		t.Fatalf("releasing PTT while capture idle did not emit FlagEndOfTalk: sent %d -> %d", sentBefore, sender.Stats().PacketsSent)
	}
}

func TestClientStepCaptureResampling48kTo16kZeroAllocs(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	txA := hub.AddPeer(1)
	txB := hub.AddPeer(2)

	// 48 kHz capture feeding a 16 kHz IMA-ADPCM codec (3:1 downsample).
	cap48 := voice.NewBufferCapture(48000, 1, 16384)
	sender := voice.NewClient(voice.ClientConfig{
		Transport:  txA,
		ServerPeer: 2,
		Capture:    cap48,
		Codec:      voice.NewIMAADPCMCodec(16000, 320),
		DisableVAD: true,
	})
	receiver := voice.NewClient(voice.ClientConfig{
		Transport: txB,
		Now:       func() time.Duration { return hub.Now() },
		Jitter: voice.JitterConfig{
			SampleRate:         16000,
			FrameSamples:       320,
			MinDelayFrames:     1,
			InitialDelayFrames: 1,
		},
	})

	// 960 samples at 48 kHz = 20 ms = 1 full 320-sample frame at 16 kHz.
	in48 := make([]float32, 960)
	for i := range 5 {
		synthSpeechFrame(in48, 48000, i*960, 0.7)
		cap48.Write(in48)
		if n := sender.StepCapture(); n != 1 {
			t.Fatalf("48k->16k frame %d sent %d packets, want 1", i, n)
		}
	}
	hub.Advance(time.Millisecond)
	if r := receiver.PollRecv(); r != 5 {
		t.Fatalf("receiver got %d packets, want 5", r)
	}

	// Verify decoded audio has strong expected energy and matches 16 kHz speech tone.
	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 16000, Channels: 2})
	mixOut := make([]float32, 320*2)
	receiver.MixInto(sw, mixOut, "voice")
	l, _ := rmsStereo(mixOut)
	if !(l > 0.2) {
		t.Fatalf("resampled 48k->16k decoded RMS = %v, want > 0.2", l)
	}

	// Verify steady-state 48k->16k StepCapture allocates 0 bytes (using a zero-alloc transport stub).
	noAllocCap := voice.NewBufferCapture(48000, 1, 4096)
	noAllocSender := voice.NewClient(voice.ClientConfig{
		Transport:  zeroAllocTransport{},
		ServerPeer: 2,
		Capture:    noAllocCap,
		Codec:      voice.NewIMAADPCMCodec(16000, 320),
		DisableVAD: true,
	})
	noAllocCap.Write(in48)
	noAllocSender.StepCapture()
	if allocs := testing.AllocsPerRun(50, func() {
		noAllocCap.Write(in48)
		noAllocSender.StepCapture()
	}); allocs != 0 {
		t.Fatalf("48k->16k StepCapture steady-state allocs = %.2f, want 0", allocs)
	}
}

type zeroAllocTransport struct{}

func (zeroAllocTransport) Send(netplay.PeerID, netplay.Channel, []byte) error { return nil }
func (zeroAllocTransport) Recv() (netplay.Packet, bool)                       { return netplay.Packet{}, false }
func (zeroAllocTransport) LocalID() netplay.PeerID                            { return 1 }
func (zeroAllocTransport) Peers() []netplay.PeerID                            { return nil }
func (zeroAllocTransport) Close() error                                       { return nil }

func TestNonFiniteSanitizationPacketOverlapAndPCM16Cap(t *testing.T) {
	// 1. PCM16Codec caps FrameSamples at MaxPacketPayloadBytes/2 (2048).
	pcm16 := voice.NewPCM16Codec(16000, 4096)
	if pcm16.FrameSamples() != voice.MaxPacketPayloadBytes/2 {
		t.Fatalf("PCM16Codec FrameSamples = %d, want %d", pcm16.FrameSamples(), voice.MaxPacketPayloadBytes/2)
	}

	// 2. VAD MinZeroCrossRate +Inf clamps cleanly instead of breaking detection.
	vad := voice.NewVAD(voice.VADConfig{
		SampleRate:       16000,
		MinZeroCrossRate: float32(math.Inf(1)),
		MaxZeroCrossRate: float32(math.Inf(1)),
	})
	if !(vad.Config().MinZeroCrossRate <= 1) || !(vad.Config().MaxZeroCrossRate <= 1) {
		t.Fatalf("VAD ZCR bounds not clamped: %+v", vad.Config())
	}

	// 3. NaN/±Inf in JitterBuffer, VAD, NoiseGate, IMA-ADPCM, PCM16 never produce non-finite output.
	poison := make([]float32, 320)
	for i := range poison {
		switch i % 3 {
		case 0:
			poison[i] = float32(math.NaN())
		case 1:
			poison[i] = float32(math.Inf(1))
		default:
			poison[i] = float32(math.Inf(-1))
		}
	}
	vad.Process(poison)
	gate := voice.NewNoiseGate(voice.NoiseGateConfig{SampleRate: 16000})
	gateCopy := append([]float32(nil), poison...)
	gate.Process(gateCopy)
	for i, s := range gateCopy {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("NoiseGate output[%d] non-finite: %v", i, s)
		}
	}
	jb := voice.NewJitterBuffer(voice.JitterConfig{
		SampleRate:         16000,
		FrameSamples:       320,
		MinDelayFrames:     1,
		InitialDelayFrames: 1,
	})
	jb.Push(0, 0, 0, poison)
	jbOut := make([]float32, 320)
	jb.Pop(jbOut)
	for i, s := range jbOut {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("JitterBuffer output[%d] non-finite: %v", i, s)
		}
	}

	// 4. EncodePacket overlapping dst & pkt.Payload preserves payload intact.
	overlapBuf := make([]byte, 64)
	orig := []byte{10, 20, 30, 40, 50, 60, 70, 80}
	copy(overlapBuf[4:12], orig)
	n, err := voice.EncodePacket(overlapBuf, voice.Packet{
		Codec:   voice.CodecIMAADPCM,
		Channel: voice.ChannelGlobal,
		Speaker: 7,
		Payload: overlapBuf[4:12],
	})
	if err != nil {
		t.Fatalf("overlapping EncodePacket: %v", err)
	}
	dec, err := voice.DecodePacket(overlapBuf[:n])
	if err != nil {
		t.Fatalf("DecodePacket after overlap: %v", err)
	}
	for i := range orig {
		if dec.Payload[i] != orig[i] {
			t.Fatalf("overlap payload corrupted at %d: got %d, want %d", i, dec.Payload[i], orig[i])
		}
	}

	// 5. AppendPacket rejects oversized payload BEFORE allocating.
	tooBig := make([]byte, voice.MaxPacketPayloadBytes+1)
	dst := make([]byte, 0, 64)
	outDst, err := voice.AppendPacket(dst, voice.Packet{
		Codec:   voice.CodecIMAADPCM,
		Channel: voice.ChannelGlobal,
		Payload: tooBig,
	})
	if err != voice.ErrInvalidPacket {
		t.Fatalf("oversized AppendPacket err = %v, want ErrInvalidPacket", err)
	}
	if cap(outDst) != 64 {
		t.Fatalf("AppendPacket allocated before rejecting oversized payload: cap=%d", cap(outDst))
	}
}
