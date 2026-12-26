package sound_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"runtime"
	"testing"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/audio/sequence"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/container/ogg"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// --- Fixture encoders (pure Go) ---

func makeExtendedWAV(t *testing.T, samples []float64, sampleRate, channels, bitsPerSample int, isFloat, extensible bool) []byte {
	t.Helper()
	bytesPerSample := bitsPerSample / 8
	dataSize := len(samples) * bytesPerSample
	fmtSize := 16
	if extensible {
		fmtSize = 40
	}
	totalSize := 12 + 8 + fmtSize + 8 + dataSize
	buf := make([]byte, totalSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(totalSize-8))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], uint32(fmtSize))
	tag := uint16(1)
	if isFloat {
		tag = 3
	}
	if extensible {
		tag = 0xFFFE
	}
	binary.LittleEndian.PutUint16(buf[20:22], tag)
	binary.LittleEndian.PutUint16(buf[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*channels*bytesPerSample))
	binary.LittleEndian.PutUint16(buf[32:34], uint16(channels*bytesPerSample))
	binary.LittleEndian.PutUint16(buf[34:36], uint16(bitsPerSample))
	off := 36
	if extensible {
		binary.LittleEndian.PutUint16(buf[off:off+2], 22)
		binary.LittleEndian.PutUint16(buf[off+2:off+4], uint16(bitsPerSample))
		binary.LittleEndian.PutUint32(buf[off+4:off+8], 3) // stereo mask
		sub := [16]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}
		if isFloat {
			sub[0] = 0x03
		}
		copy(buf[off+8:off+24], sub[:])
		off += 24
	}
	copy(buf[off:off+4], "data")
	binary.LittleEndian.PutUint32(buf[off+4:off+8], uint32(dataSize))
	off += 8
	for i, s := range samples {
		p := buf[off+i*bytesPerSample:]
		switch {
		case bitsPerSample == 8:
			v := int(math.Round(s*128.0)) + 128
			v = min(max(v, 0), 255)
			p[0] = byte(v)
		case bitsPerSample == 16:
			v := int(math.Round(s * 32768.0))
			v = min(max(v, -32768), 32767)
			binary.LittleEndian.PutUint16(p, uint16(int16(v)))
		case bitsPerSample == 24:
			v := int32(math.Round(s * float64(1<<23)))
			if v > (1<<23)-1 {
				v = (1 << 23) - 1
			}
			if v < -(1 << 23) {
				v = -(1 << 23)
			}
			p[0] = byte(v)
			p[1] = byte(v >> 8)
			p[2] = byte(v >> 16)
		case bitsPerSample == 32 && !isFloat:
			v := int64(math.Round(s * float64(1<<31)))
			if v > math.MaxInt32 {
				v = math.MaxInt32
			}
			if v < math.MinInt32 {
				v = math.MinInt32
			}
			binary.LittleEndian.PutUint32(p, uint32(int32(v)))
		case bitsPerSample == 32 && isFloat:
			binary.LittleEndian.PutUint32(p, math.Float32bits(float32(s)))
		}
	}
	return buf
}

func makeFLACFixture(t *testing.T, sampleRate, channels, bps, frames int, freqHz float64) ([]byte, []float32) {
	t.Helper()
	if _, err := sound.NewFLACStream(bytes.NewReader(nil)); errors.Is(err, audio.NotSupported) {
		t.Skip("built with nsgo_noflac")
	}
	var buf bytes.Buffer
	const blockSize = 1024
	info := &meta.StreamInfo{
		BlockSizeMin:  blockSize,
		BlockSizeMax:  blockSize,
		SampleRate:    uint32(sampleRate),
		NChannels:     uint8(channels),
		BitsPerSample: uint8(bps),
		NSamples:      uint64(frames),
	}
	enc, err := flac.NewEncoder(&buf, info)
	if err != nil {
		t.Fatalf("flac.NewEncoder: %v", err)
	}
	scale := float64(uint64(1) << (bps - 1))
	maxVal := int32(scale) - 1
	ref := make([]float32, frames*channels)
	for start := 0; start < frames; start += blockSize {
		n := min(blockSize, frames-start)
		subframes := make([]*frame.Subframe, channels)
		for c := range channels {
			sub := &frame.Subframe{
				SubHeader: frame.SubHeader{Pred: frame.PredVerbatim},
				Samples:   make([]int32, n),
				NSamples:  n,
			}
			for i := range n {
				fIdx := start + i
				phase := 2 * math.Pi * freqHz * float64(fIdx) / float64(sampleRate)
				if c == 1 {
					phase += math.Pi / 4
				}
				val := 0.5 * math.Sin(phase)
				q := int32(math.Round(val * scale))
				if q > maxVal {
					q = maxVal
				}
				sub.Samples[i] = q
				ref[fIdx*channels+c] = float32(q) / float32(scale)
			}
			subframes[c] = sub
		}
		chAssign := frame.ChannelsMono
		if channels == 2 {
			chAssign = frame.ChannelsLR
		}
		f := &frame.Frame{
			Header: frame.Header{
				HasFixedBlockSize: false,
				BlockSize:         uint16(n),
				SampleRate:        uint32(sampleRate),
				Channels:          chAssign,
				BitsPerSample:     uint8(bps),
				Num:               uint64(start),
			},
			Subframes: subframes,
		}
		if err := enc.WriteFrame(f); err != nil {
			t.Fatalf("flac WriteFrame: %v", err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("flac Close: %v", err)
	}
	return buf.Bytes(), ref
}

func makeOggOpusFixture(t *testing.T, channels, frames int, freqHz float64) []byte {
	t.Helper()
	if _, err := sound.NewOpusStream(bytes.NewReader(nil)); errors.Is(err, audio.NotSupported) {
		t.Skip("built with nsgo_noopus")
	}
	const sampleRate = 48000
	const frameSize = 960 // 20 ms
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{
		SampleRate:  sampleRate,
		Channels:    channels,
		Application: gopus.ApplicationAudio,
	})
	if err != nil {
		t.Fatalf("gopus.NewEncoder: %v", err)
	}
	var buf bytes.Buffer
	w, err := ogg.NewWriter(&buf, sampleRate, uint8(channels))
	if err != nil {
		t.Fatalf("ogg.NewWriter: %v", err)
	}
	pcm := make([]float32, frameSize*channels)
	pkt := make([]byte, 4000)
	for pos := 0; pos < frames; pos += frameSize {
		n := min(frameSize, frames-pos)
		clear(pcm)
		for i := range n {
			phase := 2 * math.Pi * freqHz * float64(pos+i) / float64(sampleRate)
			v := float32(0.5 * math.Sin(phase))
			for c := range channels {
				pcm[i*channels+c] = v
			}
		}
		nBytes, err := enc.Encode(pcm, pkt)
		if err != nil {
			t.Fatalf("gopus.Encode: %v", err)
		}
		if err := w.WritePacket(pkt[:nBytes], n); err != nil {
			t.Fatalf("ogg.WritePacket: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("ogg.Close: %v", err)
	}
	return buf.Bytes()
}

// --- Tests ---

func TestExtendedWAVStreamAndDecodeWAV(t *testing.T) {
	const sr = 48000
	const ch = 2
	const frames = 2048
	src := make([]float64, frames*ch)
	for f := range frames {
		v := 0.6 * math.Sin(2*math.Pi*440*float64(f)/sr)
		src[f*ch] = v
		src[f*ch+1] = -v
	}

	cases := []struct {
		name       string
		bps        int
		isFloat    bool
		extensible bool
		tol        float64
	}{
		{"8bit_pcm", 8, false, false, 0.02},
		{"16bit_pcm", 16, false, false, 1e-4},
		{"24bit_pcm", 24, false, false, 1e-6},
		{"32bit_pcm", 32, false, false, 1e-6},
		{"32bit_float", 32, true, false, 1e-6},
		{"extensible_24bit_pcm", 24, false, true, 1e-6},
		{"extensible_32bit_float", 32, true, true, 1e-6},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wav := makeExtendedWAV(t, src, sr, ch, tc.bps, tc.isFloat, tc.extensible)

			// 1. DecodeWAV & DecodePCM backward compatibility + extended format support
			got, gotSR, gotCh, err := sound.DecodeWAV(wav)
			if err != nil {
				t.Fatalf("DecodeWAV: %v", err)
			}
			if gotSR != sr || gotCh != ch || len(got) != len(src) {
				t.Fatalf("DecodeWAV shape = (%d Hz, %d ch, %d samples), want (%d, %d, %d)", gotSR, gotCh, len(got), sr, ch, len(src))
			}
			for i := range src {
				if diff := math.Abs(got[i] - src[i]); !(diff <= tc.tol) {
					t.Fatalf("DecodeWAV sample %d diff %g > %g", i, diff, tc.tol)
				}
			}
			pcm, err := sound.DecodePCM(wav)
			if err != nil || pcm.Frames() != frames {
				t.Fatalf("DecodePCM = (%d frames, %v), want %d", pcm.Frames(), err, frames)
			}

			// 2. Streaming WAVStream + SeekFrame
			st, err := sound.OpenStream(bytes.NewReader(wav))
			if err != nil {
				t.Fatalf("OpenStream: %v", err)
			}
			defer st.Close()
			if st.Frames() != frames || st.SampleRate() != sr || st.Channels() != ch {
				t.Fatalf("stream metadata = (%d, %d, %d)", st.Frames(), st.SampleRate(), st.Channels())
			}
			buf := make([]float32, 256*ch)
			var streamed []float32
			for {
				n, err := st.ReadFrames(buf)
				streamed = append(streamed, buf[:n*ch]...)
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("ReadFrames: %v", err)
				}
			}
			if len(streamed) != len(src) {
				t.Fatalf("streamed %d samples, want %d", len(streamed), len(src))
			}
			// Sample-accurate SeekFrame to frame 777
			if err := st.SeekFrame(777); err != nil {
				t.Fatalf("SeekFrame(777): %v", err)
			}
			n, err := st.ReadFrames(buf[:64*ch])
			if err != nil || n != 64 {
				t.Fatalf("ReadFrames after seek = (%d, %v)", n, err)
			}
			for i := range 64 * ch {
				if diff := math.Abs(float64(buf[i]) - src[777*ch+i]); !(diff <= tc.tol) {
					t.Fatalf("seek sample %d diff %g > %g", i, diff, tc.tol)
				}
			}
		})
	}
}

func TestFLACStreamAndSeek(t *testing.T) {
	for _, bps := range []int{16, 24} {
		data, ref := makeFLACFixture(t, 44100, 2, bps, 4096, 523.25)
		st, err := sound.OpenStream(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("OpenStream FLAC %d-bit: %v", bps, err)
		}
		if st.SampleRate() != 44100 || st.Channels() != 2 || st.Frames() != 4096 {
			t.Fatalf("FLAC metadata = (%d, %d, %d)", st.SampleRate(), st.Channels(), st.Frames())
		}
		buf := make([]float32, 300*2)
		var got []float32
		for {
			n, err := st.ReadFrames(buf)
			got = append(got, buf[:n*2]...)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("FLAC ReadFrames: %v", err)
			}
		}
		if len(got) != len(ref) {
			t.Fatalf("FLAC decoded %d samples, want %d", len(got), len(ref))
		}
		for i := range ref {
			if !(math.Abs(float64(got[i]-ref[i])) <= 1e-5) {
				t.Fatalf("FLAC %d-bit sample %d = %v, want %v", bps, i, got[i], ref[i])
			}
		}

		// Sample-accurate seek into the middle of a FLAC block (frame 1500).
		if err := st.SeekFrame(1500); err != nil {
			t.Fatalf("FLAC SeekFrame(1500): %v", err)
		}
		n, err := st.ReadFrames(buf[:128*2])
		if err != nil || n != 128 {
			t.Fatalf("FLAC ReadFrames after seek = (%d, %v)", n, err)
		}
		for i := range 128 * 2 {
			if !(math.Abs(float64(buf[i]-ref[1500*2+i])) <= 1e-5) {
				t.Fatalf("FLAC %d-bit seek sample %d = %v, want %v", bps, i, buf[i], ref[1500*2+i])
			}
		}
		_ = st.Close()
	}
}

func TestOggOpusStreamAndSeek(t *testing.T) {
	// Verify both a short single-page clip (200 ms = 9600 frames) and a multi-page clip (1 s = 48000 frames)
	// drain every packet on the EOS page and match st.Frames() exactly.
	for _, tc := range []struct {
		name   string
		frames int
	}{
		{"single_page_200ms", 9600},
		{"multi_page_1s", 48000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := makeOggOpusFixture(t, 2, tc.frames, 440)
			st, err := sound.OpenStream(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("OpenStream Ogg Opus: %v", err)
			}
			defer st.Close()

			if st.SampleRate() != 48000 || st.Channels() != 2 {
				t.Fatalf("Opus metadata = (%d Hz, %d ch), want (48000, 2)", st.SampleRate(), st.Channels())
			}
			wantFrames := st.Frames()
			if wantFrames <= 0 {
				t.Fatalf("Opus Frames() = %d, want > 0", wantFrames)
			}

			buf := make([]float32, 1024*2)
			var all []float32
			for {
				n, err := st.ReadFrames(buf)
				all = append(all, buf[:n*2]...)
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("Opus ReadFrames: %v", err)
				}
			}
			gotFrames := int64(len(all) / 2)
			if gotFrames != wantFrames {
				t.Fatalf("Opus decoded %d frames, want exact st.Frames() = %d", gotFrames, wantFrames)
			}
			if gotFrames < int64(tc.frames-1000) || gotFrames > int64(tc.frames+1000) {
				t.Fatalf("Opus decoded %d frames, want ~%d", gotFrames, tc.frames)
			}

			if tc.frames < 48000 {
				return
			}

			// Seek past the midpoint (frame 36000 of 48000) and verify exact remaining frame count
			// and high waveform correlation against the reference full decode.
			const seekTo = int64(36000)
			if err := st.SeekFrame(seekTo); err != nil {
				t.Fatalf("Opus SeekFrame(%d): %v", seekTo, err)
			}
			var after []float32
			for {
				n, err := st.ReadFrames(buf)
				after = append(after, buf[:n*2]...)
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("Opus ReadFrames after seek: %v", err)
				}
			}
			gotAfter := int64(len(after) / 2)
			wantAfter := wantFrames - seekTo
			if gotAfter != wantAfter {
				t.Fatalf("Opus remaining frames after SeekFrame(%d) = %d, want %d", seekTo, gotAfter, wantAfter)
			}

			// Compute normalized dot-product correlation on left channel over the first 4096 post-seek frames.
			refSlice := all[seekTo*2 : (seekTo+4096)*2]
			var dot, normRef, normGot float64
			for f := range 4096 {
				r := float64(refSlice[f*2])
				g := float64(after[f*2])
				dot += r * g
				normRef += r * r
				normGot += g * g
			}
			corr := dot / (math.Sqrt(normRef*normGot) + 1e-12)
			if !(corr >= 0.99) {
				t.Fatalf("Opus post-seek correlation = %.4f, want >= 0.99", corr)
			}
		})
	}
}

func TestSincResamplerAttenuatesNyquistAlias96kTo48k(t *testing.T) {
	// Generate a 96 kHz mono sine wave at 36 kHz (above 48 kHz Nyquist = 24 kHz).
	// Under linear interpolation downsampling 96 kHz -> 48 kHz, 36 kHz aliases to 12 kHz!
	const (
		srcRate = 96000
		dstRate = 48000
		frames  = 8192
		aliasHz = 36000.0
		passHz  = 1000.0
	)
	aliasSrc := make([]float32, frames)
	passSrc := make([]float32, frames)
	for i := range frames {
		aliasSrc[i] = float32(math.Sin(2 * math.Pi * aliasHz * float64(i) / srcRate))
		passSrc[i] = float32(math.Sin(2 * math.Pi * passHz * float64(i) / srcRate))
	}

	// Naive linear interpolation downsampling 96 kHz -> 48 kHz (step = 2.0):
	linOut := make([]float32, frames/2)
	for i := range linOut {
		linOut[i] = aliasSrc[i*2]
	}

	// Band-limited windowed-sinc via StreamTrack:
	aliasTrack, err := sound.NewStreamTrack(newMemStream(aliasSrc, srcRate, 1), sound.StreamTrackOptions{
		OutputSampleRate: dstRate,
		OutputChannels:   1,
		RingBytes:        sound.MinStreamRingBytes,
	})
	if err != nil {
		t.Fatalf("NewStreamTrack: %v", err)
	}
	defer aliasTrack.Close()
	sincOut := make([]float32, frames/2)
	got, err := readAllTrackFrames(aliasTrack, sincOut)
	if err != nil || got < frames/2-32 {
		t.Fatalf("readAllTrackFrames = (%d, %v)", got, err)
	}

	// Measure 12 kHz alias energy (skip filter edge transients).
	linAlias := goertzelMag(linOut[128:got-128], dstRate, 12000)
	sincAlias := goertzelMag(sincOut[128:got-128], dstRate, 12000)
	attenuationDB := 20 * math.Log10(linAlias/max(sincAlias, 1e-12))
	if !(attenuationDB >= 40) {
		t.Fatalf("96k->48k Nyquist alias attenuation = %.1f dB (lin=%g, sinc=%g), want >= 40 dB", attenuationDB, linAlias, sincAlias)
	}

	// Verify 1 kHz passband tone is preserved near unity gain.
	passTrack, err := sound.NewStreamTrack(newMemStream(passSrc, srcRate, 1), sound.StreamTrackOptions{
		OutputSampleRate: dstRate,
		OutputChannels:   1,
	})
	if err != nil {
		t.Fatalf("NewStreamTrack passband: %v", err)
	}
	defer passTrack.Close()
	passOut := make([]float32, frames/2)
	gotP, _ := readAllTrackFrames(passTrack, passOut)
	passMag := goertzelMag(passOut[128:gotP-128], dstRate, passHz)
	if !(math.Abs(passMag-1.0) <= 0.05) {
		t.Fatalf("96k->48k 1 kHz passband magnitude = %g, want ~1.0", passMag)
	}
}

func TestStreamTrackSampleAccurateLoopZeroClicks(t *testing.T) {
	// 480 Hz sine at 48000 Hz => period is exactly 100 frames.
	// LoopStart=200, LoopEnd=1200 => loop length = 1000 frames = 10 exact cycles!
	const (
		sr        = 48000
		freq      = 480.0
		loopStart = int64(200)
		loopEnd   = int64(1200)
		total     = 1600
	)
	samples := make([]float32, total)
	for i := range total {
		samples[i] = float32(math.Sin(2 * math.Pi * freq * float64(i) / sr))
	}
	// Put a large spike outside [loopStart, loopEnd) to prove the loop never reads past LoopEnd.
	for i := int(loopEnd); i < total; i++ {
		samples[i] = 1.0
	}

	tr, err := sound.NewStreamTrack(newMemStream(samples, sr, 1), sound.StreamTrackOptions{
		OutputSampleRate: sr,
		OutputChannels:   1,
		RingBytes:        sound.MinStreamRingBytes,
		Loop:             true,
		LoopStart:        loopStart,
		LoopEnd:          loopEnd,
	})
	if err != nil {
		t.Fatalf("NewStreamTrack: %v", err)
	}
	defer tr.Close()

	// Stream 5500 frames (past initial 1200 frames + 4 full loop wraps).
	out := make([]float32, 5500)
	got, err := readAllTrackFrames(tr, out)
	if err != nil || got != len(out) {
		t.Fatalf("readAllTrackFrames = (%d, %v), want %d", got, err, len(out))
	}
	// Maximum theoretical sample-to-sample delta of sin(2*pi*480*i/48000) is 2*pi/100 ≈ 0.06283.
	maxStep := 2*math.Pi*freq/sr + 1e-4
	for i := 1; i < len(out); i++ {
		diff := math.Abs(float64(out[i] - out[i-1]))
		if !(diff <= maxStep) {
			t.Fatalf("click/discontinuity at frame %d: prev=%v cur=%v diff=%g > %g", i, out[i-1], out[i], diff, maxStep)
		}
	}
}

func TestStreamTrackBoundedMemoryMultiMinuteZeroAllocs(t *testing.T) {
	// Simulate a 5-minute stereo 48 kHz stream (14,400,000 frames = ~115 MB raw float32)
	// and verify StreamTrack streams with 0 allocs/op and bounded ring memory.
	const (
		sr          = 48000
		ch          = 2
		fiveMin     = int64(5 * 60 * sr)
		chunkFrames = 512
	)
	src := &syntheticSineStream{sr: sr, ch: ch, total: fiveMin, freq: 440}
	tr, err := sound.NewStreamTrack(src, sound.StreamTrackOptions{
		OutputSampleRate: 44100, // exercise resampler too!
		OutputChannels:   2,
		RingBytes:        32 * 1024,
	})
	if err != nil {
		t.Fatalf("NewStreamTrack: %v", err)
	}
	defer tr.Close()

	if tr.RingBytes() < sound.MinStreamRingBytes || tr.RingBytes() > sound.MaxStreamRingBytes {
		t.Fatalf("RingBytes = %d, want in [%d, %d]", tr.RingBytes(), sound.MinStreamRingBytes, sound.MaxStreamRingBytes)
	}

	buf := make([]float32, chunkFrames*ch)
	// Warm up ring & resampler.
	if _, err := tr.ReadFrames(buf); err != nil {
		t.Fatalf("warmup ReadFrames: %v", err)
	}

	allocs := testing.AllocsPerRun(50, func() {
		n, err := tr.ReadFrames(buf)
		if err != nil || n != chunkFrames {
			t.Fatalf("ReadFrames = (%d, %v)", n, err)
		}
	})
	if allocs != 0 {
		t.Fatalf("StreamTrack.ReadFrames allocated %.2f times/run, want 0", allocs)
	}

	// Stream 200,000 frames (>4 seconds) and verify live heap stays bounded.
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	for range 400 {
		if _, err := tr.ReadFrames(buf); err != nil {
			t.Fatalf("ReadFrames: %v", err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&m1)
	if m1.HeapAlloc > m0.HeapAlloc+256*1024 {
		t.Fatalf("heap grew from %d to %d bytes while streaming", m0.HeapAlloc, m1.HeapAlloc)
	}
}

func TestMultiStemSampleLockedOver10kFrames(t *testing.T) {
	// Stream 3 different codecs (24-bit WAV, FLAC, and synthetic stereo) in a single
	// MultiStemStream over 16,384 frames (>10,000 frames) with looping and live stem fades.
	const (
		sr     = 48000
		frames = 4096
		freq   = 375.0 // 48000 / 375 = 128 frames/cycle => 32 exact cycles in 4096 frames!
	)
	wavSamples := make([]float64, frames*2)
	for f := range frames {
		v := 0.25 * math.Sin(2*math.Pi*freq*float64(f)/sr)
		wavSamples[f*2] = v
		wavSamples[f*2+1] = v
	}
	wavBytes := makeExtendedWAV(t, wavSamples, sr, 2, 24, false, false)
	flacBytes, _ := makeFLACFixture(t, sr, 2, 16, frames, freq)

	s0, err := sound.OpenStream(bytes.NewReader(wavBytes))
	if err != nil {
		t.Fatalf("OpenStream wav: %v", err)
	}
	s1, err := sound.OpenStream(bytes.NewReader(flacBytes))
	if err != nil {
		t.Fatalf("OpenStream flac: %v", err)
	}
	s2 := &syntheticSineStream{sr: sr, ch: 2, total: frames, freq: freq, amp: 0.25}

	ms, err := sound.NewMultiStemStream([]sound.AudioStream{s0, s1, s2}, sound.MultiStemOptions{
		OutputSampleRate: sr,
		OutputChannels:   2,
		RingBytes:        sound.MinStreamRingBytes,
		Loop:             true,
		InitialVolumes:   []float32{1, 1, 1},
	})
	if err != nil {
		t.Fatalf("NewMultiStemStream: %v", err)
	}
	defer ms.Close()

	// Compile-time check for sequence.Reader interoperability.
	var _ sequence.Reader = ms

	const totalRender = 16384 // 4 full loops, >10,000 frames
	buf := make([]float32, 512*2)
	var rendered int
	for rendered < totalRender {
		if rendered == 4096 {
			ms.SetStemVolume(1, 0) // mute FLAC stem mid-stream
		}
		n, err := ms.ReadFrames(buf)
		if err != nil || n != 512 {
			t.Fatalf("MultiStemStream.ReadFrames = (%d, %v)", n, err)
		}
		rendered += n
	}

	if ms.FramePosition() != totalRender {
		t.Fatalf("FramePosition = %d, want %d", ms.FramePosition(), totalRender)
	}
	for i := range ms.StemCount() {
		if pos := ms.StemFramePosition(i); pos != totalRender {
			t.Fatalf("stem %d drifted: pos=%d, want %d", i, pos, totalRender)
		}
	}

	// Verify coherent phase lock between stem 0 (0.25*sin) and stem 2 (0.25*sin) after 16,384 frames
	// (stem 1 was muted at frame 4096, so sum should be 0.5*sin with zero phase drift).
	for f := range 128 {
		want := 0.5 * math.Sin(2*math.Pi*freq*float64(totalRender-512+f)/sr)
		got := float64(buf[f*2])
		if !(math.Abs(got-want) <= 1e-3) {
			t.Fatalf("phase drift at frame %d: got=%v want=%v", totalRender-512+f, got, want)
		}
	}

	// Verify SeekFrame resets all stems synchronously.
	if err := ms.SeekFrame(256); err != nil {
		t.Fatalf("SeekFrame(256): %v", err)
	}
	if _, err := ms.ReadFrames(buf[:128*2]); err != nil {
		t.Fatalf("ReadFrames after seek: %v", err)
	}
	for i := range ms.StemCount() {
		if pos := ms.StemFramePosition(i); pos != 128 {
			t.Fatalf("stem %d pos after seek = %d, want 128", i, pos)
		}
	}
}

func TestMusicAndInteractiveMultiStemSoftwareStreaming(t *testing.T) {
	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "sound")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))
	err := mixer.EnableSoftwareOutput(sound.SoftwareOutputOptions{
		SampleRate: 48000,
		Channels:   2,
		OpenOutput: func(_ *core.Scope, _ audio.OutputConfig) (sound.PCMOutput, error) {
			return noopPCMOutput{}, nil
		},
	})
	if err != nil {
		t.Fatalf("EnableSoftwareOutput: %v", err)
	}

	const frames = 4096
	wavSamples := make([]float64, frames*2)
	for f := range frames {
		v := 0.3 * math.Sin(2*math.Pi*440*float64(f)/48000)
		wavSamples[f*2] = v
		wavSamples[f*2+1] = v
	}
	wav24 := makeExtendedWAV(t, wavSamples, 48000, 2, 24, false, false)
	flacData, _ := makeFLACFixture(t, 48000, 2, 16, frames, 880)

	// 1. Music.PlayStems with live SetStemVolume
	mu := mixer.Music("music")
	st0, _ := sound.OpenStream(bytes.NewReader(wav24))
	st1, _ := sound.OpenStream(bytes.NewReader(flacData))
	if err := mu.PlayStems([]sound.AudioStream{st0, st1}, sound.MultiStemOptions{
		Loop:           true,
		RingBytes:      sound.MinStreamRingBytes,
		InitialVolumes: []float32{1, 0},
	}, 0); err != nil {
		t.Fatalf("Music.PlayStems: %v", err)
	}
	renderBuf := make([]float32, 512*2)
	mixer.RenderSoftware(renderBuf)
	if !(peakAbs(renderBuf) >= 0.1) {
		t.Fatalf("Music.PlayStems rendered silence")
	}
	mu.SetStemVolume(1, 0.8)
	if mu.StemVolume(1) != 0.8 {
		t.Fatalf("Music.StemVolume(1) = %v, want 0.8", mu.StemVolume(1))
	}
	mu.Stop(0)

	// 2. InteractiveMusic with OpenStream (multi-stem software streaming, no audio.Player fallback)
	piece := sound.MusicPiece{
		Name:        "adaptive",
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Stems: []string{"base.wav", "layer.flac"}, Loop: true},
		},
	}
	im := mixer.InteractiveWith("music", piece, sound.InteractiveOptions{
		RingBytes: sound.MinStreamRingBytes,
		OpenStream: func(path string) (sound.AudioStream, error) {
			switch path {
			case "base.wav":
				return sound.OpenStream(bytes.NewReader(wav24))
			case "layer.flac":
				return sound.OpenStream(bytes.NewReader(flacData))
			default:
				return nil, errors.New("unknown stem")
			}
		},
	})
	defer im.Close()

	if err := im.Play("explore"); err != nil {
		t.Fatalf("InteractiveMusic.Play: %v", err)
	}
	// Render >10,000 frames through the software mixer.
	var totalPeak float32
	for range 24 { // 24 * 512 = 12,288 frames
		mixer.RenderSoftware(renderBuf)
		if p := peakAbs(renderBuf); math.IsNaN(float64(p)) || p > totalPeak {
			totalPeak = p
		}
	}
	if !(totalPeak >= 0.2) {
		t.Fatalf("InteractiveMusic streamed multi-stem peak = %v, want > 0.2", totalPeak)
	}
	if len(app.Players) != 0 {
		t.Fatalf("InteractiveMusic fell back to %d audio.Players instead of software MultiStemStream", len(app.Players))
	}
	im.SetStemVolume("explore", 1, 0)
	im.Stop(0)
}

func TestMultiStemMixedSampleRateSeekAndLoop(t *testing.T) {
	// Mix a 44.1 kHz stem and a 48 kHz stem carrying the same 400 Hz sine wave at 48 kHz output.
	// SeekFrame and LoopStart/LoopEnd are in output-rate (48 kHz) frames and must scale per stem
	// so both stems stay phase-locked after seeking and across loop wraps.
	const (
		outRate   = 48000
		freq      = 400.0
		durSec    = 1
		frames48k = outRate * durSec
		frames44k = 44100 * durSec
	)
	s48 := &syntheticSineStream{sr: outRate, ch: 2, total: frames48k, freq: freq, amp: 0.25}
	s44 := &syntheticSineStream{sr: 44100, ch: 2, total: frames44k, freq: freq, amp: 0.25}

	// Loop over [0.25s, 0.75s) = [12000, 36000) in 48 kHz output frames (exact integer cycles of 400 Hz).
	ms, err := sound.NewMultiStemStream([]sound.AudioStream{s48, s44}, sound.MultiStemOptions{
		OutputSampleRate: outRate,
		OutputChannels:   2,
		RingBytes:        sound.MinStreamRingBytes,
		Loop:             true,
		LoopStart:        12000,
		LoopEnd:          36000,
		InitialVolumes:   []float32{1, 1},
	})
	if err != nil {
		t.Fatalf("NewMultiStemStream: %v", err)
	}
	defer ms.Close()

	// Seek to 0.5 s = 24000 output frames and render 16,000 frames (crossing the 36000 -> 12000 loop wrap).
	if err := ms.SeekFrame(24000); err != nil {
		t.Fatalf("SeekFrame(24000): %v", err)
	}
	buf := make([]float32, 256*2)
	var last []float32
	for rendered := 0; rendered < 16000; rendered += 256 {
		n, err := ms.ReadFrames(buf)
		if err != nil || n != 256 {
			t.Fatalf("ReadFrames = (%d, %v)", n, err)
		}
		last = append(last[:0], buf...)
	}
	// If the two stems are phase-locked (0.25 + 0.25 = 0.50 amplitude), peak of last block is ~0.50.
	// If they drifted out of phase, destructive interference drops the peak or distorts correlation.
	p := peakAbs(last)
	if !(p >= 0.45) || !(p <= 0.55) {
		t.Fatalf("mixed-rate multi-stem peak after seek+loop = %v, want ~0.50", p)
	}
}

func TestStreamTrackExtremeRateAndFLACUnknownLengthSeek(t *testing.T) {
	// 1. Extreme playback rate (step > ringTail) must clamp ringHead safely without panicking.
	src := &syntheticSineStream{sr: 48000, ch: 1, total: 2048, freq: 440}
	tr, err := sound.NewStreamTrack(src, sound.StreamTrackOptions{
		OutputSampleRate: 48000,
		OutputChannels:   1,
		RingBytes:        sound.MinStreamRingBytes,
		Rate:             32.0,
	})
	if err != nil {
		t.Fatalf("NewStreamTrack extreme rate: %v", err)
	}
	defer tr.Close()
	buf := make([]float32, 128)
	for {
		_, err := tr.ReadFrames(buf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrames extreme rate: %v", err)
		}
	}

	// 2. FLAC stream with NSamples == 0 (unknown total length) seeking past EOF returns ErrSeekOutOfRange.
	flacData, _ := makeFLACFixture(t, 44100, 1, 16, 1024, 440)
	// Zero out the 36-bit NSamples field in StreamInfo (bytes 21..25: low 4 bits of byte 21 + bytes 22..25).
	unknownLen := append([]byte(nil), flacData...)
	unknownLen[21] &= 0xF0
	unknownLen[22], unknownLen[23], unknownLen[24], unknownLen[25] = 0, 0, 0, 0

	fst, err := sound.NewFLACStream(bytes.NewReader(unknownLen))
	if err != nil {
		t.Fatalf("NewFLACStream unknown length: %v", err)
	}
	defer fst.Close()
	if fst.Frames() != -1 {
		t.Fatalf("unknown-length FLAC Frames() = %d, want -1", fst.Frames())
	}
	err = fst.SeekFrame(999999)
	if !errors.Is(err, sound.ErrSeekOutOfRange) {
		t.Fatalf("SeekFrame past EOF on unknown-length FLAC = %v, want ErrSeekOutOfRange", err)
	}
}

func TestMultiStemShortChunkLinearVolumeRamp(t *testing.T) {
	// Verify SetStemVolume completes linearly across short 32-frame ReadFrames chunks
	// within smoothFrames (~5 ms = 240 frames at 48 kHz).
	s0 := &syntheticSineStream{sr: 48000, ch: 1, total: 4096, freq: 1000, amp: 1.0}
	ms, err := sound.NewMultiStemStream([]sound.AudioStream{s0}, sound.MultiStemOptions{
		OutputSampleRate: 48000,
		OutputChannels:   1,
		InitialVolumes:   []float32{0},
	})
	if err != nil {
		t.Fatalf("NewMultiStemStream: %v", err)
	}
	defer ms.Close()

	buf := make([]float32, 32)
	// Prime at 0 volume.
	_, _ = ms.ReadFrames(buf)
	if peakAbs(buf) != 0 {
		t.Fatalf("primed silent stem peak = %v, want 0", peakAbs(buf))
	}
	// Ramp to 1.0 across 10 x 32 = 320 frames (> 240 smoothFrames).
	ms.SetStemVolume(0, 1)
	for range 10 {
		if _, err := ms.ReadFrames(buf); err != nil {
			t.Fatalf("ReadFrames during ramp: %v", err)
		}
	}
	// Next block must be at full unity gain (~1.0 peak).
	if _, err := ms.ReadFrames(buf); err != nil {
		t.Fatalf("ReadFrames post-ramp: %v", err)
	}
	if p := peakAbs(buf); !(p >= 0.95) {
		t.Fatalf("post-ramp peak across 32-frame chunks = %v, want >= 0.95", p)
	}
}

func TestMalformedAndTruncatedStreamsReturnTypedErrors(t *testing.T) {
	wavValid := makeExtendedWAV(t, make([]float64, 128), 48000, 1, 16, false, false)
	flacValid, _ := makeFLACFixture(t, 44100, 1, 16, 256, 440)
	opusValid := makeOggOpusFixture(t, 1, 960, 440)

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("not an audio file at all")},
		{"truncated_wav_header", wavValid[:20]},
		{"truncated_wav_data", wavValid[:len(wavValid)-10]},
		{"truncated_flac_header", flacValid[:12]},
		{"corrupt_flac_body", append(append([]byte(nil), flacValid[:42]...), 0xff, 0x00, 0xaa, 0x55)},
		{"truncated_opus_header", opusValid[:30]},
		{"corrupt_opus_body", append(append([]byte(nil), opusValid[:64]...), 0xde, 0xad, 0xbe, 0xef)},
	}

	buf := make([]float32, 256)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := sound.OpenStream(bytes.NewReader(tc.data))
			if err == nil {
				defer st.Close()
				for {
					_, rerr := st.ReadFrames(buf)
					if rerr != nil {
						err = rerr
						break
					}
				}
			}
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("expected typed error for %s, got %v", tc.name, err)
			}
			var se *sound.StreamError
			if !errors.As(err, &se) {
				t.Fatalf("expected *sound.StreamError for %s, got %T (%v)", tc.name, err, err)
			}
		})
	}
}

func FuzzOpenStream(f *testing.F) {
	f.Add([]byte("RIFF\x24\x00\x00\x00WAVEfmt "))
	f.Add([]byte("fLaC\x00\x00\x00\x22"))
	f.Add([]byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x13OpusHead"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		st, err := sound.OpenStream(bytes.NewReader(data))
		if err != nil {
			return
		}
		defer st.Close()
		ch := st.Channels()
		if ch <= 0 || ch > 64 {
			return
		}
		buf := make([]float32, 128*ch)
		for range 8 {
			_, err := st.ReadFrames(buf)
			if err != nil {
				break
			}
		}
		_ = st.SeekFrame(0)
	})
}

// --- Test helpers ---

type memStream struct {
	data []float32
	sr   int
	ch   int
	pos  int64
}

func newMemStream(data []float32, sr, ch int) *memStream {
	return &memStream{data: data, sr: sr, ch: ch}
}

func (m *memStream) SampleRate() int { return m.sr }
func (m *memStream) Channels() int   { return m.ch }
func (m *memStream) Frames() int64   { return int64(len(m.data) / m.ch) }
func (m *memStream) Close() error    { return nil }
func (m *memStream) SeekFrame(frame int64) error {
	if frame < 0 || frame > m.Frames() {
		return sound.ErrSeekOutOfRange
	}
	m.pos = frame
	return nil
}
func (m *memStream) ReadFrames(dst []float32) (int, error) {
	want := len(dst) / m.ch
	rem := int(m.Frames() - m.pos)
	if rem <= 0 {
		return 0, io.EOF
	}
	n := min(want, rem)
	copy(dst[:n*m.ch], m.data[int(m.pos)*m.ch:(int(m.pos)+n)*m.ch])
	m.pos += int64(n)
	if m.pos >= m.Frames() {
		return n, io.EOF
	}
	return n, nil
}

type syntheticSineStream struct {
	sr    int
	ch    int
	total int64
	freq  float64
	amp   float64
	pos   int64
}

func (s *syntheticSineStream) SampleRate() int { return s.sr }
func (s *syntheticSineStream) Channels() int   { return s.ch }
func (s *syntheticSineStream) Frames() int64   { return s.total }
func (s *syntheticSineStream) Close() error    { return nil }
func (s *syntheticSineStream) SeekFrame(frame int64) error {
	if frame < 0 || frame > s.total {
		return sound.ErrSeekOutOfRange
	}
	s.pos = frame
	return nil
}
func (s *syntheticSineStream) ReadFrames(dst []float32) (int, error) {
	want := len(dst) / s.ch
	rem := s.total - s.pos
	if rem <= 0 {
		return 0, io.EOF
	}
	n := int(min(int64(want), rem))
	amp := s.amp
	if amp == 0 {
		amp = 0.5
	}
	for f := range n {
		v := float32(amp * math.Sin(2*math.Pi*s.freq*float64(s.pos+int64(f))/float64(s.sr)))
		for c := range s.ch {
			dst[f*s.ch+c] = v
		}
	}
	s.pos += int64(n)
	if s.pos >= s.total {
		return n, io.EOF
	}
	return n, nil
}

func readAllTrackFrames(tr *sound.StreamTrack, dst []float32) (int, error) {
	ch := tr.Channels()
	total := len(dst) / ch
	got := 0
	for got < total {
		n, err := tr.ReadFrames(dst[got*ch:])
		got += n
		if errors.Is(err, io.EOF) {
			return got, nil
		}
		if err != nil {
			return got, err
		}
	}
	return got, nil
}

func goertzelMag(samples []float32, sampleRate int, targetHz float64) float64 {
	n := len(samples)
	if n == 0 {
		return 0
	}
	w := 2 * math.Pi * targetHz / float64(sampleRate)
	cosW := math.Cos(w)
	coeff := 2 * cosW
	var s1, s2 float64
	for _, x := range samples {
		s0 := float64(x) + coeff*s1 - s2
		s2 = s1
		s1 = s0
	}
	power := s1*s1 + s2*s2 - coeff*s1*s2
	if power < 0 {
		power = 0
	}
	return 2 * math.Sqrt(power) / float64(n)
}

func peakAbs(samples []float32) float32 {
	var p float32
	for _, v := range samples {
		if v < 0 {
			v = -v
		}
		p = max(p, v)
	}
	return p
}
