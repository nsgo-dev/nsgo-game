//go:build !nsgo_novorbis

package sound

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

func readOggFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// renderStreamBlock renders one block after waiting, as a real device's callback cadence would allow, for the decoding goroutine to buffer it.
func renderStreamBlock(t *testing.T, rt *rtEngine, s *rtStream, buf []float32) {
	t.Helper()
	need := uint64(len(buf) / rt.channels)
	deadline := time.Now().Add(10 * time.Second)
	for s.write.Load()-s.read.Load() <= need && !s.eof.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("stream buffered %d frames, want more than %d", s.write.Load()-s.read.Load(), need)
		}
		time.Sleep(time.Millisecond)
	}
	clear(buf)
	rt.render(buf)
}

// compareStreamToPCM plays data streamed and fully decoded on two engines at the file's rate and reports the largest difference over frames output frames.
func compareStreamToPCM(t *testing.T, data []byte, loop bool, loopStart, loopEnd, frames int) {
	t.Helper()
	src, err := newOggSource(data)
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := decodeOggToRTPCM(data)
	if err != nil {
		t.Fatal(err)
	}
	const block = 256
	streamRT := newRTEngine(src.sampleRate, 2, block, 2, nil, nil)
	pcmRT := newRTEngine(src.sampleRate, 2, block, 2, nil, nil)
	sp, err := streamRT.startStreamVoice(src, "music", 1, 0, loop, loopStart, loopEnd, nil)
	if err != nil || sp == nil {
		t.Fatalf("startStreamVoice = %v, %v", sp, err)
	}
	defer sp.Stop()
	pp := pcmRT.startVoice(pcm, "music", 1, 0, 1, 0, loop, loopStart, loopEnd)
	if pp == nil {
		t.Fatal("startVoice returned nil")
	}
	got := make([]float32, block*2)
	want := make([]float32, block*2)
	maxDiff := 0.0
	for f := 0; f < frames; f += block {
		renderStreamBlock(t, streamRT, sp.oggStream, got)
		clear(want)
		pcmRT.render(want)
		for i := range got {
			maxDiff = max(maxDiff, math.Abs(float64(got[i]-want[i])))
		}
	}
	// Negated so a NaN, which max propagates, fails the check instead of passing it.
	if !(maxDiff <= 1e-6) {
		t.Fatalf("streamed output differs from fully decoded output by %g", maxDiff)
	}
	if !loop && (!sp.endedUntracked(nil) || !pp.endedUntracked(nil)) {
		t.Fatalf("voices ended stream=%v pcm=%v after rendering past the end", sp.endedUntracked(nil), pp.endedUntracked(nil))
	}
}

func TestStreamedOggMatchesDecodedPCM(t *testing.T) {
	data := readOggFixture(t, "music.ogg")
	src, err := newOggSource(data)
	if err != nil {
		t.Fatal(err)
	}
	// Twelve seconds at 22050 Hz cycles the half-second ring about twenty-five times.
	compareStreamToPCM(t, data, false, 0, 0, 13*src.sampleRate)
}

func TestStreamedOggLoopsLikeDecodedPCM(t *testing.T) {
	data := readOggFixture(t, "chime.ogg")
	pcm, err := decodeOggToRTPCM(data)
	if err != nil {
		t.Fatal(err)
	}
	compareStreamToPCM(t, data, true, 1000, 0, 4*pcm.frames)
	compareStreamToPCM(t, data, true, 0, 0, 3*pcm.frames)
	// A loop end before the file's end returns to the loop start there on both paths.
	compareStreamToPCM(t, data, true, 1000, pcm.frames/2, 6*pcm.frames)
	compareStreamToPCM(t, data, true, 0, pcm.frames-300, 3*pcm.frames)
}

func TestStreamedOggHoldsBoundedMemory(t *testing.T) {
	data := readOggFixture(t, "music.ogg")
	src, err := newOggSource(data)
	if err != nil {
		t.Fatal(err)
	}
	rt := newRTEngine(src.sampleRate, 2, 256, 2, nil, nil)
	p, err := rt.startStreamVoice(src, "music", 1, 0, false, 0, 0, nil)
	if err != nil || p == nil {
		t.Fatalf("startStreamVoice = %v, %v", p, err)
	}
	// The whole twelve-second track as float32 PCM is about 2 MiB; the stream holds a 16384-frame ring.
	decoded := 12 * src.sampleRate * src.channels * 4
	if ring := len(p.oggStream.ring) * 4; ring > decoded/8 {
		t.Fatalf("ring holds %d bytes, want at most an eighth of the decoded track's %d", ring, decoded)
	}
	ring, scratch := &p.oggStream.ring[0], &p.oggStream.scratch[0]
	buf := make([]float32, 256*2)
	for !p.endedUntracked(nil) {
		renderStreamBlock(t, rt, p.oggStream, buf)
	}
	// Playing the whole track reuses the ring and the decoding buffer it started with; the oggvorbis tests bound the decoder's own buffers.
	if &p.oggStream.ring[0] != ring || &p.oggStream.scratch[0] != scratch {
		t.Fatal("streaming replaced its ring or decoding buffer")
	}
	if p.oggStream.write.Load() < uint64(11*src.sampleRate) {
		t.Fatalf("streamed %d frames, want the whole twelve-second track", p.oggStream.write.Load())
	}
	p.Stop()
	select {
	case <-p.oggStream.done:
	case <-time.After(5 * time.Second):
		t.Fatal("decoding goroutine still running after Stop")
	}
}

func TestStreamedOggGoroutineExitsWhenVoiceEndsOrSlotIsReused(t *testing.T) {
	data := readOggFixture(t, "chime.ogg")
	src, err := newOggSource(data)
	if err != nil {
		t.Fatal(err)
	}
	rt := newRTEngine(src.sampleRate, 2, 256, 1, nil, nil)
	p, err := rt.startStreamVoice(src, "music", 1, 0, true, 0, 0, nil)
	if err != nil || p == nil {
		t.Fatalf("startStreamVoice = %v, %v", p, err)
	}
	buf := make([]float32, 256*2)
	renderStreamBlock(t, rt, p.oggStream, buf)
	// A one-shot voice taking over the only slot ends the looping stream on the audio thread without Stop.
	rt.finishSlotAudio(p.slot, p.gen)
	select {
	case <-p.oggStream.done:
	case <-time.After(5 * time.Second):
		t.Fatal("decoding goroutine still running after its voice ended")
	}
}

func TestStreamedOggReportsTruncation(t *testing.T) {
	data := readOggFixture(t, "music.ogg")
	cut := data[:len(data)/2]
	src, err := newOggSource(cut)
	if err != nil {
		t.Fatal(err)
	}
	rt := newRTEngine(src.sampleRate, 2, 256, 1, nil, nil)
	errs := make(chan error, 1)
	p, err := rt.startStreamVoice(src, "music", 1, 0, false, 0, 0, func(err error) { errs <- err })
	if err != nil || p == nil {
		t.Fatalf("startStreamVoice = %v, %v", p, err)
	}
	defer p.Stop()
	buf := make([]float32, 256*2)
	for !p.endedUntracked(nil) {
		renderStreamBlock(t, rt, p.oggStream, buf)
	}
	select {
	case err := <-errs:
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("stream error = %v, want io.ErrUnexpectedEOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("truncated stream reported no error")
	}
}

func TestSoftwareMusicStreamsOgg(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	data := readOggFixture(t, "music.ogg")
	m := NewMixer(root, "ogg_music")
	m.rt = newRTEngine(22050, 2, 256, 4, nil, nil)
	m.rt.output = noopInternalPCMOutput{}
	m.rt.running = true
	mu := m.Music("music")
	mu.Play(audio.Source{Data: data}, 0)
	tr := mu.current
	if tr == nil || tr.rtOgg == nil || tr.rtPCM != nil || tr.rtVoice == nil || tr.rtVoice.oggStream == nil {
		t.Fatalf("music track = %+v, want a streamed software voice", tr)
	}
	buf := make([]float32, 256*2)
	var sum float64
	for range 40 {
		renderStreamBlock(t, m.rt, tr.rtVoice.oggStream, buf)
		for _, v := range buf {
			sum += float64(v) * float64(v)
		}
	}
	if sum == 0 {
		t.Fatal("streamed music rendered silence")
	}
	stream := tr.rtVoice.oggStream
	mu.Stop(0)
	select {
	case <-stream.done:
	case <-time.After(5 * time.Second):
		t.Fatal("decoding goroutine still running after Music.Stop")
	}
}

func TestSoftwareMusicReportsBrokenOgg(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	m := NewMixer(root, "ogg_music_broken")
	m.rt = newRTEngine(22050, 2, 256, 4, nil, nil)
	m.rt.output = noopInternalPCMOutput{}
	m.rt.running = true
	mu := m.Music("music")
	var got error
	mu.OnError = func(err error) { got = err }
	// The capture pattern without a Vorbis stream behind it.
	mu.Play(audio.Source{Data: append([]byte("OggS"), make([]byte, 64)...)}, 0)
	var me *MusicError
	if !errors.As(got, &me) {
		t.Fatalf("OnError = %v, want a *MusicError", got)
	}
	if mu.current != nil && mu.current.rtVoice != nil {
		t.Fatal("broken Ogg started a voice")
	}
}

func TestPlatformSourceTranscodesOggToWAV(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	data := readOggFixture(t, "chime.ogg")
	m := NewMixer(root, "ogg_platform")
	src := m.platformSource("sfx", audio.Source{URI: "chime.ogg", Data: data})
	if src.URI != "chime.ogg" {
		t.Fatalf("URI = %q, want it kept", src.URI)
	}
	samples, rate, channels, err := DecodeWAV(src.Data)
	if err != nil {
		t.Fatalf("transcoded data is not WAV: %v", err)
	}
	want, err := DecodeOgg(data)
	if err != nil {
		t.Fatal(err)
	}
	if rate != want.SampleRate || channels != want.Channels || len(samples) != len(want.Samples) {
		t.Fatalf("WAV = %d Hz %d ch %d samples, want %d Hz %d ch %d samples", rate, channels, len(samples), want.SampleRate, want.Channels, len(want.Samples))
	}
	for i, v := range samples {
		if !(math.Abs(v-want.Samples[i]) <= 1.0/32767) {
			t.Fatalf("sample %d = %v, want %v within one 16-bit step", i, v, want.Samples[i])
		}
	}

	broken := []byte("OggS not really")
	if got := m.platformSource("sfx", audio.Source{Data: broken}); !bytes.Equal(got.Data, broken) {
		t.Fatal("undecodable Ogg data was changed")
	}
}

func TestInteractiveAndBlendTranscodeResolvedOggToWAV(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	data := readOggFixture(t, "chime.ogg")
	m := NewMixer(root, "ogg_interactive")
	im := m.InteractiveWith("music", MusicPiece{}, InteractiveOptions{ResolveSource: func(path string) audio.Source {
		return audio.Source{URI: path, Data: data}
	}})
	src := im.resolveSource("chime.ogg")
	if _, rate, channels, err := DecodeWAV(src.Data); err != nil || rate != 22050 || channels != 2 {
		t.Fatalf("resolved stem decodes as WAV %d Hz %d channels, %v; want 22050 Hz stereo", rate, channels, err)
	}

	bc := &BlendContainer{Group: "sfx", m: m, resolve: func(path string) audio.Source {
		return audio.Source{URI: path, Data: data}
	}}
	src = bc.resolveSource("chime.ogg")
	if _, rate, channels, err := DecodeWAV(src.Data); err != nil || rate != 22050 || channels != 2 {
		t.Fatalf("resolved blend layer decodes as WAV %d Hz %d channels, %v; want 22050 Hz stereo", rate, channels, err)
	}
}
