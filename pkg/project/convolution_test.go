package project_test

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func hallIRWAV(t *testing.T) []byte {
	t.Helper()
	samples := make([]float64, 1200)
	samples[0] = 0.8
	for i := 1; i < len(samples); i++ {
		samples[i] = samples[i-1] * 0.99
	}
	wav, err := sound.EncodeWAV(samples, 44100, 1)
	if err != nil {
		t.Fatal(err)
	}
	return wav
}

func TestProjectConvolutionLoadsItsImpulseResponse(t *testing.T) {
	f := effectFile(project.Effect{Convolution: &project.Convolution{IR: "rooms/hall.ir.wav", Wet: 1}})
	data, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(string(data), "convolution: {ir: rooms/hall.ir.wav, wet: 1}") {
		t.Fatalf("game.yaml does not hold the convolution effect:\n%s", data)
	}
	parsed, err := project.Parse(data)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	effect := parsed.Audio.Buses[0].Effects[0]
	if fx := effect.BusEffect(); fx != nil {
		t.Fatalf("BusEffect before LoadImpulseResponses = %T, want nil", fx)
	}
	fsys := fstest.MapFS{project.FileName: {Data: data}, "rooms/hall.ir.wav": {Data: hallIRWAV(t)}}
	if _, err := project.Check(fsys); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if err := parsed.LoadImpulseResponses(fsys); err != nil {
		t.Fatalf("LoadImpulseResponses: %v", err)
	}
	if ir := effect.Convolution.ImpulseResponse(); ir == nil || ir.SampleRate != 44100 || ir.Frames() != 1200 {
		t.Fatalf("impulse response = %+v, want the 1200-frame 44.1 kHz file", ir)
	}
	if fx := effect.BusEffect(); fx == nil {
		t.Fatal("BusEffect after LoadImpulseResponses = nil")
	}
	if clone := parsed.Clone(); clone.Audio.Buses[0].Effects[0].Convolution.ImpulseResponse() == nil {
		t.Fatal("Clone dropped the loaded impulse response")
	}

	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	parsed.ConfigureSoftwareMixer(sw)
	in := make([]float32, 4*sound.ConvolutionPartitionFrames)
	in[0], in[1] = 1, 1
	out := make([]float32, len(in))
	sw.Mix(out, in, "sfx")
	if out[2*sound.ConvolutionPartitionFrames] == 0 {
		t.Fatal("the sfx bus did not reverberate the impulse")
	}
}

func TestProjectCheckLocatesAMissingImpulseResponse(t *testing.T) {
	data, err := project.Encode(effectFile(project.Effect{Convolution: &project.Convolution{IR: "rooms/hall.ir.wav", Wet: 0.5}}))
	if err != nil {
		t.Fatal(err)
	}
	f, err := project.Check(fstest.MapFS{project.FileName: {Data: data}})
	if f == nil || err == nil {
		t.Fatalf("Check = %v, %v; want the file and an error", f, err)
	}
	le, ok := loaderr.As(err)
	if !ok || le.File != project.FileName || le.Field != "audio.buses[0].effects[0].convolution.ir" || le.Line == 0 {
		t.Fatalf("Check error = %#v, want one at game.yaml audio.buses[0].effects[0].convolution.ir with a line", le)
	}
	if line := strings.Split(string(data), "\n")[le.Line-1]; !strings.Contains(line, "rooms/hall.ir.wav") {
		t.Fatalf("error line %d is %q, want the convolution's line", le.Line, line)
	}
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(le.Fix, "rooms/hall.ir.wav") {
		t.Fatalf("Check error = %v with fix %q, want a missing file named in the fix", err, le.Fix)
	}
}

func TestProjectRefusesBadConvolution(t *testing.T) {
	for name, tc := range map[string]struct {
		effect project.Effect
		field  string
	}{
		"no ir":         {project.Effect{Convolution: &project.Convolution{Wet: 1}}, "audio.buses[0].effects[0].convolution.ir"},
		"rooted ir":     {project.Effect{Convolution: &project.Convolution{IR: "/rooms/hall.wav", Wet: 1}}, "audio.buses[0].effects[0].convolution.ir"},
		"negative wet":  {project.Effect{Convolution: &project.Convolution{IR: "hall.wav", Wet: -0.1}}, "audio.buses[0].effects[0].convolution.wet"},
		"two in one":    {project.Effect{Convolution: &project.Convolution{IR: "hall.wav", Wet: 1}, Gain: &project.Gain{Factor: 1}}, "audio.buses[0].effects[0]"},
		"wet above one": {project.Effect{Convolution: &project.Convolution{IR: "hall.wav", Wet: 2}}, "audio.buses[0].effects[0].convolution.wet"},
	} {
		le, ok := loaderr.As(project.Validate(effectFile(tc.effect)))
		if !ok || le.Field != tc.field {
			t.Errorf("%s: Validate error = %v, want one at %s", name, le, tc.field)
		}
	}
}
