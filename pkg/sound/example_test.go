package sound_test

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// tone returns n frames of a mono 440 Hz sine at 8 kHz.
func tone(n int) sound.PCM {
	s := make([]float64, n)
	for i := range s {
		s[i] = 0.5 * math.Sin(2*math.Pi*440*float64(i)/8000)
	}
	return sound.PCM{Samples: s, SampleRate: 8000, Channels: 1}
}

// A Cue picks one of several variations of a sound with random pitch and volume, never repeating the last pick, so frequent sounds such as footsteps do not grate.
func ExampleCue() {
	cue := sound.NewCue(1, sound.CueOptions{
		Clips: []sound.Clip{
			{Name: "step1", PCM: tone(800)},
			{Name: "step2", PCM: tone(800)},
			{Name: "step3", PCM: tone(800)},
		},
		PitchMin: 0.9, PitchMax: 1.1,
		NoRepeatWindow: 1,
	})
	last := ""
	repeats := 0
	for range 20 {
		p := cue.Pick()
		if p.Clip.Name == last {
			repeats++
		}
		last = p.Clip.Name
		if p.Pitch < 0.9 || p.Pitch > 1.1 {
			fmt.Println("pitch out of range")
		}
	}
	fmt.Println("repeats:", repeats)
	// Output:
	// repeats: 0
}

// EncodeWAV and DecodePCM convert between samples and WAV files, and ResamplePitch shifts a sound's pitch by changing its length.
func ExampleDecodePCM() {
	wav, err := tone(8000).EncodeWAV()
	if err != nil {
		fmt.Println(err)
		return
	}
	pcm, err := sound.DecodePCM(wav)
	fmt.Println(err, pcm.SampleRate, pcm.Channels, pcm.Frames())
	fmt.Println(sound.ResamplePitch(pcm, 2).Frames())
	// Output:
	// <nil> 8000 1 8000
	// 4000
}

// ProcessSamples runs a chain of bus effects over samples, as the Mixer does for a group.
func ExampleProcessSamples() {
	pcm := tone(800)
	peak := func(s []float64) float64 {
		m := 0.0
		for _, v := range s {
			m = max(m, math.Abs(v))
		}
		return m
	}
	before := peak(pcm.Samples)
	sound.ProcessSamples(pcm.Samples, pcm.SampleRate, pcm.Channels, sound.Gain(0.5), sound.LowPass(2000, 0.7))
	fmt.Printf("%.2f -> %.2f\n", before, peak(pcm.Samples))
	// Output:
	// 0.50 -> 0.25
}

// A Mixer keeps group volumes in the app's storage, so the player's settings survive a restart.
func ExampleMixer() {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	m := sound.NewMixer(root, "mixer")
	m.SetVolume("music", 0.3)
	m.SetMaster(0.8)

	again := sound.NewMixer(root, "mixer")
	fmt.Println(again.Volume("music"), again.Master(), again.Volume("sfx"))
	// Output:
	// 0.3 0.8 1
}

// Music plays one long track at a time through the mixer's "music" group, crossfading into the next. PlayLooped plays a single file once from the start and loops back to a loop point inside the native player, and PlayLoopedRange also ends each pass at a loop end; PlayWithIntro pairs separate intro and loop files. Playing needs the platform's audio, so this example is compiled but not run.
func ExampleMusic() {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	mixer := sound.NewMixer(root, "mixer")
	music := mixer.Music("music")

	// The title screen's theme loops; the first level's track plays a 12-second intro once and loops from 12s inside one player.
	music.Loop = true
	music.Play(audio.Source{URI: "asset:music/title.m4a"}, 0)
	music.PlayLooped(audio.Source{URI: "asset:music/level1.m4a"}, 12*time.Second, 2*time.Second)

	// An AAC file ends in encoder padding; PlayLoopedRange returns to 8s at the musical end, 1m36s, instead of the file's end.
	music.PlayLoopedRange(audio.Source{URI: "asset:music/level2.m4a"}, 8*time.Second, 96*time.Second, 2*time.Second)

	// Separate intro and loop assets can use PlayWithIntro when a single file is not available.
	music.PlayWithIntro(sound.SectionedTrack{
		Intro: audio.Source{URI: "asset:music/boss-intro.m4a"},
		Loop:  audio.Source{URI: "asset:music/boss-loop.m4a"},
	}, 2*time.Second)

	// Pausing the game fades the music out.
	music.Stop(500 * time.Millisecond)
}

// Listener3D spatializes 3D positions in right-handed Y-up space (+X right, +Y up, -Z forward):
// sounds behind the camera play quieter than equidistant sounds in front while staying panned to their side.
func ExampleListener3D() {
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      22,
	}
	frontLeft := l.Spatialize(sound.V3(-6, 0, -6), sound.Spatial3DOptions{})
	behindLeft := l.Spatialize(sound.V3(-6, 0, 6), sound.Spatial3DOptions{})
	fmt.Printf("front-left: gain=%.2f pan=%.2f\n", frontLeft.Gain, frontLeft.Pan)
	fmt.Printf("behind-left: gain=%.2f pan=%.2f\n", behindLeft.Gain, behindLeft.Pan)
	// Output:
	// front-left: gain=0.68 pan=-0.71
	// behind-left: gain=0.53 pan=-0.71
}

type noopPCMOutput struct{}

func (noopPCMOutput) Start() error { return nil }
func (noopPCMOutput) Pause()       {}
func (noopPCMOutput) Close()       {}

// NewRealtimeMixer wires Mixer to pull-PCM software output so live bus DSP, auxiliary sends,
// and >32 simultaneous voices mix without offline WAV re-baking.
func ExampleNewRealtimeMixer() {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	mixer, err := sound.NewRealtimeMixer(root, "realtime", sound.SoftwareOutputOptions{
		SampleRate: 8000,
		Channels:   2,
		OpenOutput: func(_ *core.Scope, _ audio.OutputConfig) (sound.PCMOutput, error) {
			return noopPCMOutput{}, nil
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	mixer.SetGroupEffects("sfx", sound.Gain(0.5))
	mixer.SetGroupEffects("reverb", sound.Reverb(0.6, 0.3, 1.0))
	mixer.SetBusSend("sfx", "reverb", 0.25)

	fx := mixer.PCMEffect(tone(800), "sfx", 0)
	fx.Play(audio.Voice{Volume: 1})

	buf := make([]float32, 256*2)
	frames := mixer.RenderSoftware(buf)
	peak := 0.0
	for _, s := range buf {
		peak = max(peak, math.Abs(float64(s)))
	}
	fmt.Printf("enabled=%v maxVoices=%d frames=%d send=%.2f peak=%.2f\n",
		mixer.SoftwareOutputEnabled(), mixer.MaxVoices(), frames, mixer.BusSend("sfx", "reverb"), peak)
	// Output:
	// enabled=true maxVoices=64 frames=256 send=0.25 peak=0.25
}

// BinauralVoice spatializes mono or stereo audio with pure-Go HRTF filtering (ITD,
// frequency-dependent ILD, and elevation/pinna cues), cleanly bypassing HRTF in mono mode.
func ExampleBinauralVoice() {
	const sr = 48000
	voice := sound.NewBinauralVoice(sr)
	voice.SetDirection(90, 0) // directly right on the horizontal plane
	voice.Reset()

	// Feed a 3 kHz tone and compare ipsilateral (right) vs contralateral (left) RMS.
	src := make([]float32, 1024)
	for i := range src {
		src[i] = float32(math.Sin(2 * math.Pi * 3000 * float64(i) / sr))
	}
	stereo := make([]float32, len(src)*2)
	voice.ProcessMono(stereo, src)

	var lEnergy, rEnergy float64
	for i := 256; i < len(src); i++ {
		lEnergy += float64(stereo[i*2]) * float64(stereo[i*2])
		rEnergy += float64(stereo[i*2+1]) * float64(stereo[i*2+1])
	}
	itdMs := sound.DefaultHRTFDataset(sr).ITDSeconds(90, 0) * 1000
	fmt.Printf("itd=%.2fms rightLouder=%v\n", itdMs, rEnergy > lEnergy)
	// Output:
	// itd=0.66ms rightLouder=true
}

type wallPlaneOccluder struct {
	planeZ float32
	mat    sound.AcousticMaterial
}

func (w wallPlaneOccluder) TraceOcclusion(from, to sound.Vec3) sound.OcclusionHit {
	if (from.Z > w.planeZ && to.Z < w.planeZ) || (from.Z < w.planeZ && to.Z > w.planeZ) {
		frac := (w.planeZ - from.Z) / (to.Z - from.Z)
		return sound.OcclusionHit{
			Hit:         true,
			HitFraction: frac,
			WallCount:   1,
			Thickness:   0.5,
			Material:    w.mat,
		}
	}
	return sound.OcclusionHit{HitFraction: 1}
}

// AcousticEngine evaluates 3D wall occlusion through an AcousticOccluder, routes behind-wall
// emitters through open AcousticPortals between Zones, and synthesizes shoebox early reflections.
func ExampleAcousticEngine() {
	occ := wallPlaneOccluder{planeZ: -5, mat: sound.AcousticMaterialConcrete}
	eng := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: occ})
	eng.SetZones(
		sound.Zone{Name: "roomA", Shape: sound.BoxZone{Min: sound.V3(-10, -4, -5), Max: sound.V3(10, 4, 5)}},
		sound.Zone{Name: "roomB", Shape: sound.BoxZone{Min: sound.V3(-10, -4, -15), Max: sound.V3(10, 4, -5)}},
	)
	eng.AddPortal(sound.AcousticPortal{
		ID:       "door",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(4, 0, -5),
		Width:    2,
		Height:   3,
		Openness: 0,
	})

	listener := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}
	emitter := sound.V3(-4, 0, -8)

	closed := eng.Evaluate(listener, emitter, sound.Spatial3DOptions{})
	eng.SetPortalOpenness("door", 1.0)
	open := eng.Evaluate(listener, emitter, sound.Spatial3DOptions{})

	taps := sound.ComputeShoeboxEarlyReflections(
		sound.BoxZone{Min: sound.V3(-3.43, -2.5, -4), Max: sound.V3(3.43, 2.5, 4)},
		listener, listener.Position, 0.15, sound.DefaultSpeedOfSound,
	)
	fmt.Printf("closed: gain=%.2f cutoff=%.0f pan=%.2f\n", closed.DirectGain, closed.CutoffHz, listener.Pan(closed.ApparentPosition))
	fmt.Printf("open: viaPortal=%v gain=%.2f pan=%.2f\n", open.ViaPortal, open.DirectGain, listener.Pan(open.ApparentPosition))
	fmt.Printf("earlyReflections: taps=%d firstDelay=%v\n", len(taps), taps[0].Delay.Round(time.Millisecond))
	// Output:
	// closed: gain=0.08 cutoff=500 pan=-0.45
	// open: viaPortal=true gain=0.58 pan=0.41
	// earlyReflections: taps=6 firstDelay=15ms
}
