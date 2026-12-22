package input_test

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestRumblePatternRoundTripsSteps(t *testing.T) {
	cases := map[string][]input.RumbleStep{
		"hit":       input.PresetHit.Steps(),
		"heavy_hit": input.PresetHeavyHit.Steps(),
		"explosion": input.PresetExplosion.Steps(),
		"engine":    input.PresetEngine.Steps(),
		"edges": {
			{LowFreq: 0, HighFreq: 1, Duration: time.Millisecond},
			{LowFreq: 1, HighFreq: 0, Duration: 59 * time.Second},
			{LowFreq: 0.123456789, HighFreq: 1e-7, Duration: 998 * time.Millisecond},
		},
	}
	for name, steps := range cases {
		t.Run(name, func(t *testing.T) {
			data, err := input.EncodeRumblePattern(steps)
			if err != nil {
				t.Fatalf("EncodeRumblePattern: %v", err)
			}
			got, err := input.ParseRumblePattern(data)
			if err != nil {
				t.Fatalf("ParseRumblePattern(%s): %v", data, err)
			}
			if !slices.Equal(got, steps) {
				t.Fatalf("round trip = %+v, want %+v\n%s", got, steps, data)
			}
			again, err := input.EncodeRumblePattern(got)
			if err != nil || string(again) != string(data) {
				t.Fatalf("second encode = %q, %v; want %q", again, err, data)
			}
		})
	}
}

func TestEncodeRumblePatternWritesOneStepPerLine(t *testing.T) {
	data, err := input.EncodeRumblePattern(input.PresetExplosion.Steps())
	if err != nil {
		t.Fatal(err)
	}
	want := input.RumblePatternSchemaComment + `
version: 1
steps:
  - {low: 1, high: 0.8, ms: 100}
  - {ms: 70}
  - {low: 0.45, high: 0.3, ms: 140}
`
	if string(data) != want {
		t.Fatalf("EncodeRumblePattern =\n%s\nwant\n%s", data, want)
	}
}

func TestParseRumblePatternAcceptsBlockStyleAndOmittedStrengths(t *testing.T) {
	got, err := input.ParseRumblePattern([]byte("version: 1\nsteps:\n  - low: 0.5\n    ms: 20\n  - high: 0.25\n    ms: 30\n  - ms: 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []input.RumbleStep{
		{LowFreq: 0.5, Duration: 20 * time.Millisecond},
		{HighFreq: 0.25, Duration: 30 * time.Millisecond},
		{Duration: 5 * time.Millisecond},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseRumblePattern = %+v, want %+v", got, want)
	}
}

func TestParseRumblePatternErrorsNameFieldAndLine(t *testing.T) {
	cases := []struct {
		name, yaml, field string
	}{
		{"low above 1", "version: 1\nsteps:\n  - {low: 0.5, ms: 10}\n  - {low: 1.5, ms: 10}\n", "steps[1].low"},
		{"negative high", "version: 1\nsteps:\n  - {high: -0.1, ms: 10}\n", "steps[0].high"},
		{"nan low", "version: 1\nsteps:\n  - {low: .nan, ms: 10}\n", "steps[0].low"},
		{"zero ms", "version: 1\nsteps:\n  - {low: 1, ms: 10}\n  - {low: 1, ms: 0}\n", "steps[1].ms"},
		{"negative ms", "version: 1\nsteps:\n  - {low: 1, ms: -5}\n", "steps[0].ms"},
		{"missing ms", "version: 1\nsteps:\n  - {low: 1, ms: 10}\n  - {low: 1}\n", "steps[1].ms"},
		{"fractional ms", "version: 1\nsteps:\n  - {low: 1, ms: 1.5}\n", "steps[0].ms"},
		{"too long in total", "version: 1\nsteps:\n  - {low: 1, ms: 40000}\n  - {ms: 15000}\n  - {high: 1, ms: 5001}\n", "steps[2].ms"},
		{"huge ms", "version: 1\nsteps:\n  - {low: 1, ms: 9223372036854775807}\n", "steps[0].ms"},
		{"unknown step field", "version: 1\nsteps:\n  - {low: 1, ms: 10}\n  - {low: 1, gain: 2, ms: 10}\n", "steps[1].gain"},
		{"unknown top-level field", "version: 1\nloop: true\nsteps:\n  - {low: 1, ms: 10}\n", "loop"},
		{"duplicate key", "version: 1\nsteps:\n  - {low: 1, low: 0.5, ms: 10}\n", "steps[0].low"},
		{"unknown version", "version: 2\nsteps:\n  - {low: 1, ms: 10}\n", "version"},
		{"zero version", "version: 0\nsteps:\n  - {low: 1, ms: 10}\n", "version"},
		{"fractional version", "version: 1.5\nsteps:\n  - {low: 1, ms: 10}\n", "version"},
		{"float version", "version: 1.0\nsteps:\n  - {low: 1, ms: 10}\n", "version"},
		{"exponent ms", "version: 1\nsteps:\n  - {low: 1, ms: 1e2}\n", "steps[0].ms"},
		{"missing version", "steps:\n  - {low: 1, ms: 10}\n", "version"},
		{"no steps", "version: 1\nsteps: []\n", "steps"},
		{"steps left out", "version: 1\n", "steps"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			steps, err := input.ParseRumblePattern(data)
			if steps != nil {
				t.Errorf("steps = %+v, want nil", steps)
			}
			loaderrtest.ExpectField(t, loaderr.WithFile(err, "boom.rumble.yaml"), "boom.rumble.yaml", data, tc.field)
		})
	}
}

func TestParseRumblePatternRefusesEmptyAndSecondDocuments(t *testing.T) {
	for name, doc := range map[string]string{
		"empty":           "  \n",
		"second document": "version: 1\nsteps:\n  - {low: 1, ms: 10}\n---\nversion: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := input.ParseRumblePattern([]byte(doc))
			e, ok := loaderr.As(err)
			if !ok || e.Fix == "" {
				t.Fatalf("err = %v, want a *loaderr.Error with a fix", err)
			}
		})
	}
}

func TestEncodeRumblePatternRefusesStepsTheFormatCannotHold(t *testing.T) {
	cases := []struct {
		name  string
		steps []input.RumbleStep
		field string
	}{
		{"no steps", nil, "steps"},
		{"low above 1", []input.RumbleStep{{LowFreq: 1.01, Duration: time.Millisecond}}, "steps[0].low"},
		{"negative high", []input.RumbleStep{{LowFreq: 1, Duration: time.Millisecond}, {HighFreq: -1, Duration: time.Millisecond}}, "steps[1].high"},
		{"zero duration", []input.RumbleStep{{LowFreq: 1}}, "steps[0].ms"},
		{"negative duration", []input.RumbleStep{{LowFreq: 1, Duration: -time.Second}}, "steps[0].ms"},
		{"sub-millisecond duration", []input.RumbleStep{{LowFreq: 1, Duration: 1500 * time.Microsecond}}, "steps[0].ms"},
		{"longer than the limit", []input.RumbleStep{{LowFreq: 1, Duration: input.MaxRumblePatternDuration}, {Duration: time.Millisecond}}, "steps[1].ms"},
		{"overflowing duration", []input.RumbleStep{{LowFreq: 1, Duration: time.Duration(1<<63 - 1).Truncate(time.Millisecond)}}, "steps[0].ms"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := input.EncodeRumblePattern(tc.steps)
			if data != nil {
				t.Errorf("data = %q, want nil", data)
			}
			e, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("err = %v, want a *loaderr.Error", err)
			}
			if e.Field != tc.field || e.Fix == "" {
				t.Fatalf("err = %v (field %q), want field %q and a fix", err, e.Field, tc.field)
			}
		})
	}
}

func TestLoadRumblePatternFSNamesTheFile(t *testing.T) {
	good, err := input.EncodeRumblePattern(input.PresetHeavyHit.Steps())
	if err != nil {
		t.Fatal(err)
	}
	bad := []byte("version: 1\nsteps:\n  - {low: 2, ms: 10}\n")
	fsys := fstest.MapFS{
		"rumble/heavy.rumble.yaml": {Data: good},
		"rumble/bad.rumble.yaml":   {Data: bad},
	}
	steps, err := input.LoadRumblePatternFS(fsys, "rumble/heavy.rumble.yaml")
	if err != nil || !slices.Equal(steps, input.PresetHeavyHit.Steps()) {
		t.Fatalf("LoadRumblePatternFS = %+v, %v; want the heavy hit preset", steps, err)
	}
	_, err = input.LoadRumblePatternFS(fsys, "rumble/bad.rumble.yaml")
	loaderrtest.ExpectField(t, err, "rumble/bad.rumble.yaml", bad, "steps[0].low")

	_, err = input.LoadRumblePatternFS(fsys, "rumble/missing.rumble.yaml")
	e, ok := loaderr.As(err)
	if !ok || e.File != "rumble/missing.rumble.yaml" || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file err = %v, want a *loaderr.Error naming the file and wrapping fs.ErrNotExist", err)
	}
}

// rumbleEvent is one call of Haptics.GamepadRumble together with the time the pattern had played when it came.
type rumbleEvent struct {
	at        time.Duration
	low, high float32
	duration  time.Duration
}

// playRumble plays steps on a Haptics whose motors are recorded through GamepadRumble, stepping Update by 10 ms until the pattern ends, and returns every motor update.
func playRumble(t *testing.T, scale float32, steps ...input.RumbleStep) []rumbleEvent {
	t.Helper()
	var at time.Duration
	var events []rumbleEvent
	h := input.NewHaptics(nil)
	h.SetVibrationScale(scale)
	h.GamepadRumble = func(low, high float32, d time.Duration) {
		events = append(events, rumbleEvent{at, low, high, d})
	}
	h.PlayPattern(steps...)
	for h.Rumbling() {
		if at > time.Minute {
			t.Fatal("pattern still rumbling after a minute")
		}
		at += 10 * time.Millisecond
		h.Update(10 * time.Millisecond)
	}
	return events
}

func TestPlayPatternFromParsedFilePlaysLikeGoLiteral(t *testing.T) {
	data := []byte(input.RumblePatternSchemaComment + `
version: 1
steps:
  - {low: 1, high: 0.8, ms: 100}
  - {ms: 70}
  - {low: 0.45, high: 0.3, ms: 140}
`)
	literal := []input.RumbleStep{
		{LowFreq: 1, HighFreq: 0.8, Duration: 100 * time.Millisecond},
		{Duration: 70 * time.Millisecond},
		{LowFreq: 0.45, HighFreq: 0.3, Duration: 140 * time.Millisecond},
	}
	parsed, err := input.ParseRumblePattern(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, scale := range []float32{1, 0.5} {
		want := playRumble(t, scale, literal...)
		if len(want) == 0 {
			t.Fatal("the literal pattern drove no motor updates")
		}
		if got := playRumble(t, scale, parsed...); !slices.Equal(got, want) {
			t.Fatalf("scale %v: parsed pattern played %+v, want %+v", scale, got, want)
		}
	}
}
