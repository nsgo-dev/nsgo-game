package sound_test

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

func TestPCMStreamSPSCRoundTripAndBounds(t *testing.T) {
	st := sound.NewPCMStream(16000, 1, 128)
	if st.SampleRate() != 16000 || st.Channels() != 1 || st.CapacityFrames() != 128 {
		t.Fatalf("unexpected stream config: sr=%d ch=%d cap=%d", st.SampleRate(), st.Channels(), st.CapacityFrames())
	}

	in := make([]float32, 100)
	for i := range in {
		in[i] = float32(i) * 0.005
	}
	in[7] = float32(math.NaN())
	in[8] = float32(math.Inf(1))

	if n := st.Write(in); n != 100 {
		t.Fatalf("Write = %d, want 100", n)
	}
	if st.BufferedFrames() != 100 || st.AvailableFrames() != 28 {
		t.Fatalf("buffered=%d avail=%d, want 100/28", st.BufferedFrames(), st.AvailableFrames())
	}

	// Overflow check: writing 50 more fits only 28.
	if n := st.Write(in[:50]); n != 28 {
		t.Fatalf("overflow Write = %d, want 28", n)
	}
	if st.Overflows() != 22 {
		t.Fatalf("Overflows = %d, want 22", st.Overflows())
	}

	out := make([]float32, 128)
	if n := st.Read(out); n != 128 {
		t.Fatalf("Read = %d, want 128", n)
	}
	if out[7] != 0 || out[8] != 0 {
		t.Fatalf("non-finite samples were not sanitized: out[7]=%v out[8]=%v", out[7], out[8])
	}
	if math.Abs(float64(out[10]-0.05)) > 1e-6 {
		t.Fatalf("out[10] = %v, want 0.05", out[10])
	}
	if n := st.Read(out[:16]); n != 0 {
		t.Fatalf("empty Read = %d, want 0", n)
	}
	if st.Underflows() != 16 {
		t.Fatalf("Underflows = %d, want 16", st.Underflows())
	}

	st.Close()
	if !st.Closed() {
		t.Fatal("Closed() = false after Close()")
	}
	if n := st.Write(in[:10]); n != 0 {
		t.Fatalf("Write after Close = %d, want 0", n)
	}
}

func TestPCMStreamConcurrentSPSC(t *testing.T) {
	st := sound.NewPCMStream(16000, 1, 512)
	const totalFrames = 16000

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		chunk := make([]float32, 80)
		sent := 0
		for sent < totalFrames {
			for i := range chunk {
				chunk[i] = float32(sent + i)
			}
			n := st.Write(chunk)
			sent += n
		}
		st.Close()
	}()

	got := make([]float32, 0, totalFrames)
	buf := make([]float32, 64)
	for len(got) < totalFrames {
		if n := st.Read(buf); n > 0 {
			got = append(got, buf[:n]...)
		}
	}
	wg.Wait()

	for i := range totalFrames {
		if got[i] != float32(i) {
			t.Fatalf("mismatch at frame %d: got %v, want %v", i, got[i], float32(i))
		}
	}
}

type fnOccluder func(from, to sound.Vec3) sound.OcclusionHit

func (f fnOccluder) TraceOcclusion(from, to sound.Vec3) sound.OcclusionHit { return f(from, to) }

func TestStreamEffectPlayback2DAnd3DWithOcclusionAndZeroAllocs(t *testing.T) {
	const outSR = 48000
	const streamSR = 16000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: outSR,
		Channels:   2,
	})

	// 2D streaming playback: source to the right, then occluded.
	l2d := sound.Listener2D{
		Position: math2d.Vec2{X: 0, Y: 0},
		Near:     1,
		Far:      20,
		PanWidth: 10,
		Rolloff:  sound.RolloffLinear,
	}
	mixer.SetListener2D(l2d)

	st2 := sound.NewPCMStream(streamSR, 1, 8192)
	fx2 := mixer.StreamEffect(st2, "voice", 1)
	pb2 := fx2.Play2D(l2d, math2d.Vec2{X: 8, Y: 0}, audio.Voice{Volume: 1})
	if pb2.Ended() {
		t.Fatal("Play2D on StreamEffect unexpectedly ended")
	}

	// Feed 16 kHz mono sine wave (440 Hz).
	feedSine := func(st *sound.PCMStream, frames int, phaseStart int) {
		buf := make([]float32, frames)
		for i := range frames {
			buf[i] = float32(0.8 * math.Sin(2*math.Pi*440*float64(phaseStart+i)/float64(streamSR)))
		}
		st.Write(buf)
	}
	feedSine(st2, 2048, 0)

	rendered := renderBlocks(out, 16, 256, 2)
	var leftSq, rightSq float64
	for i := len(rendered) / 4; i+1 < len(rendered); i += 2 {
		l, r := float64(rendered[i]), float64(rendered[i+1])
		leftSq += l * l
		rightSq += r * r
	}
	leftRMS := math.Sqrt(leftSq / float64(len(rendered)*3/8))
	rightRMS := math.Sqrt(rightSq / float64(len(rendered)*3/8))
	if !(rightRMS > leftRMS*2.0 && rightRMS > 0.1) {
		t.Fatalf("2D right-panned voice stream expected rightRMS >> leftRMS, got L=%v R=%v", leftRMS, rightRMS)
	}

	// Apply 2D occlusion (factor 0.75 + low-pass 600 Hz): level drops markedly.
	pb2.SetOcclusion(0.75, 600)
	feedSine(st2, 2048, 2048)
	occRendered := renderBlocks(out, 16, 256, 2)
	var occRightSq float64
	for i := len(occRendered) / 2; i+1 < len(occRendered); i += 2 {
		r := float64(occRendered[i+1])
		occRightSq += r * r
	}
	occRightRMS := math.Sqrt(occRightSq / float64(len(occRendered)/4))
	if !(occRightRMS < rightRMS*0.4) {
		t.Fatalf("2D occluded voice stream RMS = %v, want < %v", occRightRMS, rightRMS*0.4)
	}
	pb2.Stop()

	// 3D streaming playback with AcousticEngine wall occlusion.
	l3d := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      30,
		Rolloff:  sound.RolloffLinear,
	}
	mixer.SetListener3D(l3d)

	wallBlocked := false
	ae := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder: fnOccluder(func(from, to sound.Vec3) sound.OcclusionHit {
			if !wallBlocked {
				return sound.OcclusionHit{}
			}
			return sound.OcclusionHit{
				Hit:         true,
				HitFraction: 0.5,
				Distance:    5,
				Material:    sound.AcousticMaterialConcrete,
			}
		}),
	})
	mixer.SetAcoustics(ae)

	st3 := sound.NewPCMStream(streamSR, 1, 8192)
	fx3 := mixer.StreamEffect(st3, "voice", 1)
	pb3 := fx3.Play3D(sound.V3(-6, 0, -2), audio.Voice{Volume: 1}, sound.Spatial3DOptions{})
	if pb3.Ended() {
		t.Fatal("Play3D on StreamEffect unexpectedly ended")
	}
	feedSine(st3, 2048, 0)
	clear3D := renderBlocks(out, 16, 256, 2)
	var l3Sq, r3Sq float64
	for i := len(clear3D) / 4; i+1 < len(clear3D); i += 2 {
		l, r := float64(clear3D[i]), float64(clear3D[i+1])
		l3Sq += l * l
		r3Sq += r * r
	}
	l3RMS := math.Sqrt(l3Sq / float64(len(clear3D)*3/8))
	r3RMS := math.Sqrt(r3Sq / float64(len(clear3D)*3/8))
	if !(l3RMS > r3RMS*2.0 && l3RMS > 0.1) {
		t.Fatalf("3D left-panned voice stream expected leftRMS >> rightRMS, got L=%v R=%v", l3RMS, r3RMS)
	}

	// Place concrete wall between listener and speaker, advance acoustics.
	wallBlocked = true
	mixer.StepAcoustics(time.Second)
	feedSine(st3, 2048, 2048)
	occ3D := renderBlocks(out, 16, 256, 2)
	var occL3Sq float64
	for i := len(occ3D) / 2; i+1 < len(occ3D); i += 2 {
		l := float64(occ3D[i])
		occL3Sq += l * l
	}
	occL3RMS := math.Sqrt(occL3Sq / float64(len(occ3D)/4))
	if !(occL3RMS < l3RMS*0.3) {
		t.Fatalf("3D concrete-occluded voice stream RMS = %v, want < %v", occL3RMS, l3RMS*0.3)
	}

	// Zero-allocation verification in steady-state RenderSoftware and PCMStream.Write.
	srcBlock := make([]float32, 160)
	for i := range srcBlock {
		srcBlock[i] = 0.25
	}
	renderBuf := make([]float32, 256*2)
	// Warm up once.
	st3.Write(srcBlock)
	mixer.RenderSoftware(renderBuf)

	allocs := testing.AllocsPerRun(50, func() {
		st3.Write(srcBlock)
		mixer.RenderSoftware(renderBuf)
	})
	if allocs != 0 {
		t.Fatalf("steady-state PCMStream.Write + RenderSoftware allocated %.2f times/run, want 0", allocs)
	}

	// Closing stream drains remaining samples and finishes the voice cleanly.
	st3.Close()
	for range 64 {
		mixer.RenderSoftware(renderBuf)
		if pb3.Ended() {
			break
		}
	}
	if !pb3.Ended() {
		t.Fatal("Playback3D did not end after PCMStream.Close drained")
	}
}
