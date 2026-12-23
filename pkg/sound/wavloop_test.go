package sound_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/wavsmpl"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// authoredWAV returns a mono WAV of frames frames at rate written by audioconv.EncodeWAV, as game assets writes one, holding loop in its smpl chunk when it is set; frame f holds value(f).
func authoredWAV(t *testing.T, rate, frames int, loop *audioconv.Loop, value func(f int) float64) []byte {
	t.Helper()
	buf := &audioconv.Buffer{SampleRate: rate, Channels: 1, Samples: make([]float64, frames), Loop: loop}
	for f := range buf.Samples {
		buf.Samples[f] = value(f)
	}
	var out bytes.Buffer
	if err := audioconv.EncodeWAV(&out, buf); err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	return out.Bytes()
}

func silence(int) float64 { return 0 }

// framesAt returns the frame a player that truncates finds at d into audio at rate.
func framesAt(d time.Duration, rate int) int64 {
	return int64(d) * int64(rate) / int64(time.Second)
}

func TestWAVLoopReadsTheLoopEncodeWAVWrites(t *testing.T) {
	for _, tt := range []struct {
		rate, frames, start, end int
	}{
		{48000, 48000, 14400, 36000},
		{44100, 1000, 100, 1000},
		{22050, 30000, 0, 7},
	} {
		wav := authoredWAV(t, tt.rate, tt.frames, &audioconv.Loop{Start: tt.start, End: tt.end}, silence)
		start, end, ok := sound.WAVLoop(audio.Source{Data: wav})
		if !ok {
			t.Fatalf("%d Hz [%d, %d): WAVLoop found no loop", tt.rate, tt.start, tt.end)
		}
		if got := framesAt(start, tt.rate); got != int64(tt.start) {
			t.Errorf("%d Hz: start %v is frame %d, want %d", tt.rate, start, got, tt.start)
		}
		if got := framesAt(end, tt.rate); got != int64(tt.end) {
			t.Errorf("%d Hz: end %v is frame %d, want %d", tt.rate, end, got, tt.end)
		}
		if got := math.Round(start.Seconds() * float64(tt.rate)); got != float64(tt.start) {
			t.Errorf("%d Hz: start %v rounds to frame %v, want %d", tt.rate, start, got, tt.start)
		}
	}
}

// riff returns a RIFF/WAVE file made of chunks, each a four-letter ID and a body, padded as RIFF pads them.
func riff(chunks ...[]byte) []byte {
	out := []byte("RIFF\x00\x00\x00\x00WAVE")
	for _, c := range chunks {
		out = append(out, c[:4]...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(c)-4))
		out = append(out, c[4:]...)
		if len(c)%2 == 1 {
			out = append(out, 0)
		}
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// fmtPCM16 is the fmt chunk of 16-bit mono PCM at 8 kHz.
func fmtPCM16() []byte {
	c := []byte("fmt ")
	c = binary.LittleEndian.AppendUint16(c, 1)
	c = binary.LittleEndian.AppendUint16(c, 1)
	c = binary.LittleEndian.AppendUint32(c, 8000)
	c = binary.LittleEndian.AppendUint32(c, 16000)
	c = binary.LittleEndian.AppendUint16(c, 2)
	c = binary.LittleEndian.AppendUint16(c, 16)
	return c
}

func dataPCM16(frames int) []byte { return append([]byte("data"), make([]byte, frames*2)...) }

// smplBody returns a smpl chunk whose records are given as a type, a start and an inclusive end each.
func smplBody(loops ...[3]uint32) []byte {
	b := make([]byte, wavsmpl.HeaderSize+len(loops)*wavsmpl.LoopSize)
	binary.LittleEndian.PutUint32(b[28:32], uint32(len(loops)))
	for i, l := range loops {
		r := b[wavsmpl.HeaderSize+i*wavsmpl.LoopSize:]
		binary.LittleEndian.PutUint32(r[4:8], l[0])
		binary.LittleEndian.PutUint32(r[8:12], l[1])
		binary.LittleEndian.PutUint32(r[12:16], l[2])
	}
	return append([]byte("smpl"), b...)
}

// TestWAVLoopAgreesWithDecodeWAV checks that the runtime reader and the asset converter find the same loop, or none, in the same files.
func TestWAVLoopAgreesWithDecodeWAV(t *testing.T) {
	ping := smplBody([3]uint32{1, 10, 19})
	forward := smplBody([3]uint32{0, 20, 79})
	outside := smplBody([3]uint32{0, 20, 200})
	oversized := append(smplBody([3]uint32{0, 20, 79}), make([]byte, wavsmpl.MaxSize)...)
	tests := []struct {
		name string
		wav  []byte
		want *wavsmpl.Loop
	}{
		{"no smpl chunk", riff(fmtPCM16(), dataPCM16(100)), nil},
		{"smpl before data", riff(fmtPCM16(), forward, dataPCM16(100)), &wavsmpl.Loop{Start: 20, End: 80}},
		{"ping-pong only", riff(fmtPCM16(), dataPCM16(100), ping), nil},
		{"forward loop in a later smpl chunk", riff(fmtPCM16(), dataPCM16(100), ping, forward), &wavsmpl.Loop{Start: 20, End: 80}},
		{"loop past the audio", riff(fmtPCM16(), dataPCM16(100), outside), nil},
		{"first loop past the audio hides a later one", riff(fmtPCM16(), dataPCM16(100), outside, forward), nil},
		{"oversized smpl chunk", riff(fmtPCM16(), dataPCM16(100), oversized), nil},
		{"loop past the last data chunk", riff(fmtPCM16(), dataPCM16(100), dataPCM16(50), forward), nil},
		{"loop to the last frame", riff(fmtPCM16(), dataPCM16(100), smplBody([3]uint32{0, 0, 99})), &wavsmpl.Loop{Start: 0, End: 100}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf, err := audioconv.DecodeWAV(bytes.NewReader(tt.wav))
			if err != nil {
				t.Fatalf("DecodeWAV: %v", err)
			}
			start, end, ok := sound.WAVLoop(audio.Source{Data: tt.wav})
			if tt.want == nil {
				if buf.Loop != nil || ok {
					t.Fatalf("DecodeWAV loop %+v, WAVLoop %v..%v (%v); want none from both", buf.Loop, start, end, ok)
				}
				return
			}
			if buf.Loop == nil || buf.Loop.Start != tt.want.Start || buf.Loop.End != tt.want.End {
				t.Fatalf("DecodeWAV loop = %+v, want %+v", buf.Loop, *tt.want)
			}
			if !ok || framesAt(start, 8000) != int64(tt.want.Start) || framesAt(end, 8000) != int64(tt.want.End) {
				t.Fatalf("WAVLoop = %v..%v (%v), want frames %d..%d", start, end, ok, tt.want.Start, tt.want.End)
			}
		})
	}
}

func TestWAVLoopWithoutAnAuthoredLoop(t *testing.T) {
	looped := authoredWAV(t, 8000, 100, &audioconv.Loop{Start: 10, End: 50}, silence)
	truncated := slices.Clone(looped[:len(looped)-40])
	for name, src := range map[string]audio.Source{
		"URI":                  {URI: "asset:music/boss.wav"},
		"no smpl chunk":        {Data: authoredWAV(t, 8000, 100, nil, silence)},
		"not WAV":              {Data: []byte("ID3\x04\x00\x00\x00\x00\x00\x00 not a wave file")},
		"chunk past the bytes": {Data: truncated},
	} {
		if start, end, ok := sound.WAVLoop(src); ok {
			t.Errorf("%s: WAVLoop = %v..%v, want no loop", name, start, end)
		}
	}
}

func TestPlayAuthoredLoopRepeatsFromTheFilesLoopStart(t *testing.T) {
	const rate = 8000
	wav := authoredWAV(t, rate, 10*rate, &audioconv.Loop{Start: 3 * rate, End: 10 * rate}, silence)
	m := startMixed(t, func(a *nsgotest.App) { a.AudioDurations[string(wav)] = 10 * time.Second })
	m.mixer.SetVolume("music", 0.6)
	m.music.Loop = false

	m.music.PlayAuthoredLoop(audio.Source{Data: wav}, 0)
	p := m.player(t, 0)
	if len(m.app.Players) != 1 {
		t.Fatalf("PlayAuthoredLoop opened %d players, want 1", len(m.app.Players))
	}
	if !bytes.Equal(p.Source.Data, wav) {
		t.Fatal("a loop that ends with the file changed the bytes played")
	}
	if !p.Loop || p.LoopStart != 3*time.Second {
		t.Fatalf("player loop = %v from %v, want true from 3s", p.Loop, p.LoopStart)
	}
	if m.music.Loop {
		t.Fatal("PlayAuthoredLoop set music.Loop")
	}
	expectPlayer(t, p, true, 0.6)

	// The first pass plays from 0; the end of the file returns to the authored loop start.
	m.app.Advance(5 * time.Second)
	if p.Position != 5*time.Second {
		t.Fatalf("first pass position = %v, want 5s", p.Position)
	}
	m.app.Advance(6 * time.Second)
	if p.Position != 4*time.Second {
		t.Fatalf("wrapped position = %v, want 4s (loop start 3s + 1s)", p.Position)
	}
	expectPlayer(t, p, true, 0.6)
}

func TestPlayAuthoredLoopDropsTheFramesAfterTheLoopEnd(t *testing.T) {
	const rate = 8000
	ramp := func(f int) float64 { return float64(f%1000) / 1000 }
	wav := authoredWAV(t, rate, 10*rate, &audioconv.Loop{Start: 3 * rate, End: 6 * rate}, ramp)
	m := startMixed(t)

	m.music.PlayAuthoredLoop(audio.Source{Data: wav}, 0)
	p := m.player(t, 0)
	if !p.Loop || p.LoopStart != 3*time.Second {
		t.Fatalf("player loop = %v from %v, want true from 3s", p.Loop, p.LoopStart)
	}
	got, err := audioconv.DecodeWAV(bytes.NewReader(p.Source.Data))
	if err != nil {
		t.Fatalf("decode the played bytes: %v", err)
	}
	want, err := audioconv.DecodeWAV(bytes.NewReader(wav))
	if err != nil {
		t.Fatalf("decode the file: %v", err)
	}
	if got.Frames() != 6*rate || got.SampleRate != rate {
		t.Fatalf("played %d frames at %d Hz, want %d at %d: the frames after the loop end must not play", got.Frames(), got.SampleRate, 6*rate, rate)
	}
	if !slices.Equal(got.Samples, want.Samples[:6*rate]) {
		t.Fatal("the played frames differ from the file's frames before the loop end")
	}
	if got.Loop == nil || *got.Loop != (audioconv.Loop{Start: 3 * rate, End: 6 * rate}) {
		t.Fatalf("played smpl loop = %+v, want the file's [%d, %d)", got.Loop, 3*rate, 6*rate)
	}
}

func TestPlayAuthoredLoopWithoutALoopLoopsTheWholeTrack(t *testing.T) {
	plain := authoredWAV(t, 8000, 8000, nil, silence)
	m := startMixed(t)
	for i, src := range []audio.Source{{Data: plain}, {URI: trackA}} {
		m.music.PlayAuthoredLoop(src, 0)
		p := m.player(t, i)
		if !p.Loop || p.LoopStart != 0 {
			t.Fatalf("source %d: player loop = %v from %v, want the whole track", i, p.Loop, p.LoopStart)
		}
		if p.Source.URI != src.URI || !bytes.Equal(p.Source.Data, src.Data) {
			t.Fatalf("source %d: played a different source", i)
		}
	}

	m.music.PlayAuthoredLoop(audio.Source{}, 0)
	m.app.Settle()
	if p := m.app.Players[1]; !p.Closed {
		t.Fatal("an empty source did not stop the music")
	}
}

// TestRealtimePlayAuthoredLoopReturnsToTheAuthoredFrame plays through the software mixer, which loops by frame: frame 1695 at 48 kHz starts at 35.3125 ms, which multiplied out in floating point is 1694.9999999999998.
func TestRealtimePlayAuthoredLoopReturnsToTheAuthoredFrame(t *testing.T) {
	const (
		sr    = 48000
		start = 1695
		end   = start + 2400
		total = end + 2400
	)
	// The intro, the loop and the tail after it each hold a level of their own.
	level := func(f int) float64 {
		switch {
		case f < start:
			return 0.25
		case f < end:
			return 0.5
		}
		return -0.75
	}
	wav := authoredWAV(t, sr, total, &audioconv.Loop{Start: start, End: end}, level)
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	music := mixer.Music("music")
	music.PlayAuthoredLoop(audio.Source{Data: wav}, 0)

	stereo := renderBlocks(out, 120, 256, 2)
	left := make([]float32, len(stereo)/2)
	for f := range left {
		left[f] = stereo[2*f]
	}
	// The voice may start a few frames into the output.
	first := slices.IndexFunc(left, func(v float32) bool { return v != 0 })
	if first < 0 || len(left)-first < start+3*(end-start) {
		t.Fatalf("rendered %d frames from frame %d, want at least three passes of the loop", len(left)-first, first)
	}
	played := left[first:]
	introLevel, loopLevel := played[start/2], played[start+100]
	if !(loopLevel > 0) || !(math.Abs(float64(introLevel/loopLevel)-0.5) <= 1e-3) {
		t.Fatalf("intro level %v and loop level %v, want the loop at twice the intro", introLevel, loopLevel)
	}
	for f := start; f < len(played); f++ {
		if !(math.Abs(float64(played[f]-loopLevel)) <= 1e-4) {
			t.Fatalf("frame %d = %v, want the loop's level %v: playback left the loop (intro %v)", f, played[f], loopLevel, introLevel)
		}
	}
}
