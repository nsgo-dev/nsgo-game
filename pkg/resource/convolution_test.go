package resource_test

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

const convolutionLayout = busesHeader + `buses:
  - name: world
  - name: hall
    effects:
      - lowPass: {cutoffHz: 8000}
      - convolution:
          ir: rooms/hall.ir.wav
          wet: 1
`

func impulseResponseWAV(t *testing.T, frames int) []byte {
	t.Helper()
	samples := make([]float64, frames)
	samples[0] = 0.9
	for i := 1; i < len(samples); i++ {
		samples[i] = samples[i-1] * -0.995
	}
	wav, err := sound.EncodeWAV(samples, 48000, 1)
	if err != nil {
		t.Fatal(err)
	}
	return wav
}

func TestLibraryLoadsBusLayoutImpulseResponses(t *testing.T) {
	fsys := fstest.MapFS{
		"audio/main.buses.yaml": {Data: []byte(convolutionLayout)},
		"rooms/hall.ir.wav":     {Data: impulseResponseWAV(t, 2000)},
	}
	layout, err := resource.LoadAs[*resource.BusLayout](resource.NewLibrary(fsys), "audio/main.buses.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	conv := layout.Buses[1].Effects[1].Convolution
	if ir := conv.ImpulseResponse(); ir == nil || ir.Frames() != 2000 || ir.SampleRate != 48000 {
		t.Fatalf("impulse response = %+v, want the 2000-frame 48 kHz file", ir)
	}
	if chain := layout.Buses[1].Chain(); len(chain) != 2 {
		t.Fatalf("hall chain has %d effects, want low-pass and convolution", len(chain))
	}

	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 1})
	layout.ApplySoftware(sw)
	in := make([]float32, 2*sound.ConvolutionPartitionFrames)
	in[0] = 1
	out := make([]float32, len(in))
	sw.Mix(out, in, "hall")
	for i := range sound.ConvolutionPartitionFrames {
		if out[i] != 0 {
			t.Fatalf("wet output at frame %d = %v before the partition latency", i, out[i])
		}
	}
	if out[sound.ConvolutionPartitionFrames] == 0 {
		t.Fatal("the hall bus did not reverberate the impulse")
	}
}

func TestBusLayoutImpulseResponseErrorsAreLocated(t *testing.T) {
	cases := []struct {
		name     string
		files    fstest.MapFS
		notExist bool
		fix      string
	}{
		{"missing file", fstest.MapFS{}, true, "add the impulse response at rooms/hall.ir.wav"},
		{"not a WAV", fstest.MapFS{"rooms/hall.ir.wav": {Data: []byte("not audio")}}, false, "mono or stereo PCM or float WAV"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.files["audio/main.buses.yaml"] = &fstest.MapFile{Data: []byte(convolutionLayout)}
			_, err := resource.NewLibrary(tc.files).Load("audio/main.buses.yaml")
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("Load error = %v, want a *loaderr.Error", err)
			}
			if le.File != "audio/main.buses.yaml" || le.Field != "buses[1].effects[1].convolution.ir" || le.Line != 9 {
				t.Fatalf("error at %s:%d field %q, want audio/main.buses.yaml:9 field buses[1].effects[1].convolution.ir", le.File, le.Line, le.Field)
			}
			if errors.Is(err, fs.ErrNotExist) != tc.notExist {
				t.Fatalf("errors.Is(err, fs.ErrNotExist) = %v, want %v: %v", !tc.notExist, tc.notExist, err)
			}
			if !strings.Contains(le.Fix, tc.fix) || !strings.Contains(le.Problem, "rooms/hall.ir.wav") {
				t.Fatalf("problem %q fix %q, want the path and a fix containing %q", le.Problem, le.Fix, tc.fix)
			}
		})
	}
}

func TestLibraryReloadReadsTheNewImpulseResponse(t *testing.T) {
	fsys := fstest.MapFS{
		"audio/main.buses.yaml": {Data: []byte(convolutionLayout)},
		"rooms/hall.ir.wav":     {Data: impulseResponseWAV(t, 2000)},
		"rooms/cave.ir.wav":     {Data: impulseResponseWAV(t, 500)},
	}
	lib := resource.NewLibrary(fsys)
	layout, err := resource.LoadAs[*resource.BusLayout](lib, "audio/main.buses.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	edited := strings.Replace(convolutionLayout, "rooms/hall.ir.wav", "rooms/cave.ir.wav", 1)
	if _, err := lib.Reload("audio/main.buses.yaml", []byte(edited)); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if ir := layout.Buses[1].Effects[1].Convolution.ImpulseResponse(); ir == nil || ir.Frames() != 500 {
		t.Fatalf("reloaded impulse response = %+v, want the 500-frame cave file", ir)
	}
	broken := strings.Replace(convolutionLayout, "rooms/hall.ir.wav", "rooms/gone.ir.wav", 1)
	if _, err := lib.Reload("audio/main.buses.yaml", []byte(broken)); err == nil {
		t.Fatal("Reload accepted a layout whose impulse response is missing")
	}
	if got := layout.Buses[1].Effects[1].Convolution.IR; got != "rooms/cave.ir.wav" {
		t.Fatalf("a failed reload changed the layout to %q", got)
	}
}

func TestBusLayoutConvolutionValidationAndRoundTrip(t *testing.T) {
	for name, tc := range map[string]struct{ effect, field string }{
		"empty ir":      {"convolution: {ir: '', wet: 1}", "buses[0].effects[0].convolution.ir"},
		"escaping ir":   {"convolution: {ir: ../hall.wav, wet: 1}", "buses[0].effects[0].convolution.ir"},
		"wet above one": {"convolution: {ir: hall.wav, wet: 1.5}", "buses[0].effects[0].convolution.wet"},
		"two effects":   {"convolution: {ir: hall.wav, wet: 1}, gain: {factor: 1}", "buses[0].effects[0]"},
	} {
		doc := busesHeader + "buses:\n  - name: hall\n    effects:\n      - {" + tc.effect + "}\n"
		_, err := resource.Parse([]byte(doc))
		le, ok := loaderr.As(err)
		if !ok || le.Field != tc.field {
			t.Errorf("%s: Parse error = %v, want one at %s", name, err, tc.field)
		}
	}

	res, err := resource.Parse([]byte(convolutionLayout))
	if err != nil {
		t.Fatal(err)
	}
	layout := res.(*resource.BusLayout)
	if fx := layout.Buses[1].Effects[1].Effect(); fx != nil {
		t.Fatalf("Effect before LoadImpulseResponses = %T, want nil", fx)
	}
	out, err := resource.Encode(res)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode) = %v\n%s", err, out)
	}
	out2, _ := resource.Encode(again)
	if string(out) != string(out2) || !strings.Contains(string(out), "ir: rooms/hall.ir.wav") {
		t.Fatalf("encoding is not stable:\n%s\n---\n%s", out, out2)
	}
	if err := layout.LoadImpulseResponses(fstest.MapFS{"rooms/hall.ir.wav": {Data: impulseResponseWAV(t, 2000)}}); err != nil {
		t.Fatal(err)
	}
	if clone := resource.Clone(res).(*resource.BusLayout); clone.Buses[1].Effects[1].Convolution.ImpulseResponse() == nil {
		t.Fatal("Clone dropped the loaded impulse response")
	}
}
