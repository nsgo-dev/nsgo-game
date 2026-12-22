package resource_test

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// kilnV8Manifest is a manifest as kiln enginesound -preset v8 -steps 3 -load both -crossfade 0.5 writes it: three loops per load whose neighbours crossfade over the middle half of their pitch interval.
const kilnV8Manifest = `# Engine loop set written by kiln enginesound. Play each loop at rate rpm/<rpm> between minRpm and maxRpm and crossfade neighbours over each crossfade's startRpm..endRpm with an equal-power curve; blend the on and off loads of one rpm by throttle.
version: 1
engine:
  preset: v8
  cylinders: 8
  strokes: 4
  idleRpm: 800
  maxRpm: 6000
  seed: 1
sampleRate: 48000
curve: equal-power
loops:
  - file: v8-on-01000.wav
    load: "on"
    stepRpm: 1000
    rpm: 1000
    frames: 11520
    seconds: 0.24
    cycles: 2
    firings: 8
    firingHz: 66.6667
    minRpm: 800
    maxRpm: 1958
    minRate: 0.8
    maxRate: 1.958
  - file: v8-on-02449.wav
    load: "on"
    stepRpm: 2449
    rpm: 2449.49
    frames: 9405
    seconds: 0.195938
    cycles: 4
    firings: 16
    firingHz: 163.2993
    minRpm: 1251
    maxRpm: 4796
    minRate: 0.5107
    maxRate: 1.958
  - file: v8-on-06000.wav
    load: "on"
    stepRpm: 6000
    rpm: 6000
    frames: 9600
    seconds: 0.2
    cycles: 10
    firings: 40
    firingHz: 400
    minRpm: 3064.4
    maxRpm: 6000
    minRate: 0.5107
    maxRate: 1
  - file: v8-off-01000.wav
    load: "off"
    stepRpm: 1000
    rpm: 1000
    frames: 11520
    seconds: 0.24
    cycles: 2
    firings: 8
    firingHz: 66.6667
    minRpm: 800
    maxRpm: 1958
    minRate: 0.8
    maxRate: 1.958
  - file: v8-off-02449.wav
    load: "off"
    stepRpm: 2449
    rpm: 2449.49
    frames: 9405
    seconds: 0.195938
    cycles: 4
    firings: 16
    firingHz: 163.2993
    minRpm: 1251
    maxRpm: 4796
    minRate: 0.5107
    maxRate: 1.958
  - file: v8-off-06000.wav
    load: "off"
    stepRpm: 6000
    rpm: 6000
    frames: 9600
    seconds: 0.2
    cycles: 10
    firings: 40
    firingHz: 400
    minRpm: 3064.4
    maxRpm: 6000
    minRate: 0.5107
    maxRate: 1
crossfades:
  - load: "on"
    from: v8-on-01000.wav
    to: v8-on-02449.wav
    startRpm: 1251
    endRpm: 1958
  - load: "on"
    from: v8-on-02449.wav
    to: v8-on-06000.wav
    startRpm: 3064.4
    endRpm: 4796
  - load: "off"
    from: v8-off-01000.wav
    to: v8-off-02449.wav
    startRpm: 1251
    endRpm: 1958
  - load: "off"
    from: v8-off-02449.wav
    to: v8-off-06000.wav
    startRpm: 3064.4
    endRpm: 4796
`

func TestParseKilnEngineMatchesTheHandWrittenBlend(t *testing.T) {
	got, err := resource.ParseKilnEngine([]byte(kilnV8Manifest), "sounds/engine")
	if err != nil {
		t.Fatal(err)
	}
	want, err := resource.ParseAs[*resource.SoundBlend](readTestdata(t, "v8.soundblend.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseKilnEngine =\n%+v\nwant testdata/v8.soundblend.yaml\n%+v", got, want)
	}
	// Converted once, the manifest is a soundBlend file that reads back unchanged.
	data, err := resource.Encode(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(readTestdata(t, "v8.soundblend.yaml")) {
		t.Fatalf("Encode(ParseKilnEngine) =\n%s\nwant testdata/v8.soundblend.yaml", data)
	}
}

func TestParseKilnEngineOneLoadAndDir(t *testing.T) {
	doc := kilnV8Manifest
	doc = doc[:strings.Index(doc, "  - file: v8-off-01000.wav")] + doc[strings.Index(doc, "crossfades:"):]
	doc = doc[:strings.Index(doc, `  - load: "off"`)]
	b, err := resource.ParseKilnEngine([]byte(doc), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Sets) != 1 || b.Sets[0].Name != "on" || b.CrossfadeParameter != "" || b.Sets[0].Layers[0].Source != "v8-on-01000.wav" || b.Sets[0].Layers[1].FadeIn != 707 {
		t.Fatalf("on-load manifest gave %+v, want one on set with the file names as sources", b)
	}
}

func TestParseKilnEngineRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		doc, field string
	}{
		"empty":            {"", ""},
		"unknown key":      {kilnV8Manifest + "turbo: true\n", "-"},
		"version":          {strings.Replace(kilnV8Manifest, "version: 1", "version: 2", 1), "version"},
		"curve":            {strings.Replace(kilnV8Manifest, "curve: equal-power", "curve: linear", 1), "curve"},
		"load":             {strings.Replace(kilnV8Manifest, `load: "on"`, `load: idle`, 1), "loops[0].load"},
		"duplicate file":   {strings.Replace(kilnV8Manifest, "file: v8-on-02449.wav", "file: v8-on-01000.wav", 1), "loops[1].file"},
		"unknown from":     {strings.Replace(kilnV8Manifest, "from: v8-on-01000.wav", "from: v8-on-00500.wav", 1), "crossfades[0].from"},
		"crossing loads":   {strings.Replace(kilnV8Manifest, "to: v8-off-02449.wav", "to: v8-on-02449.wav", 1), "crossfades[2].load"},
		"overlapping fade": {strings.Replace(kilnV8Manifest, "startRpm: 3064.4\n    endRpm: 4796", "startRpm: 1300\n    endRpm: 4796", 1), ""},
	} {
		_, err := resource.ParseKilnEngine([]byte(c.doc), "sounds")
		le, ok := loaderr.As(err)
		if !ok || (c.field != "-" && le.Field != c.field) {
			t.Errorf("%s: ParseKilnEngine = %v, want a *loaderr.Error at %q", name, err, c.field)
		}
	}
}

func TestSoundBlendPlaysAsSoundBlend(t *testing.T) {
	b, err := resource.ParseAs[*resource.SoundBlend](readTestdata(t, "v8.soundblend.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var src sound.BlendSource = b
	def := src.Blend()
	if def.Curve != sound.BlendEqualPower || !def.Pitch || len(def.Sets) != 2 || def.Sets[1].Layers[2].Value != 6000 {
		t.Fatalf("Blend() = %+v", def)
	}
	def.Sets[0].Layers[0].Range[0] = 1
	if b.Sets[0].Layers[0].Range[0] != 800 {
		t.Fatal("Blend() shares the resource's range")
	}
}

func TestSoundBlendValidate(t *testing.T) {
	base := func() *resource.SoundBlend {
		b, err := resource.ParseAs[*resource.SoundBlend](readTestdata(t, "v8.soundblend.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for name, c := range map[string]struct {
		mutate func(*resource.SoundBlend)
		field  string
	}{
		"type":          {func(b *resource.SoundBlend) { b.Type = resource.KindMusic }, "type"},
		"curve":         {func(b *resource.SoundBlend) { b.Curve = "equal-power" }, "curve"},
		"no sets":       {func(b *resource.SoundBlend) { b.Sets = nil }, "sets"},
		"source path":   {func(b *resource.SoundBlend) { b.Sets[1].Layers[2].Source = "/abs/v8.wav" }, "sets[1].layers[2].source"},
		"pitch value":   {func(b *resource.SoundBlend) { b.Sets[0].Layers[1].Value = 0 }, "sets[0].layers[1].value"},
		"inf range":     {func(b *resource.SoundBlend) { b.Sets[0].Layers[0].Range[1] = float32(math.Inf(1)) }, "sets[0].layers[0].range"},
		"missing range": {func(b *resource.SoundBlend) { b.Sets[0].Layers[2].Range = nil }, "sets[0].layers[2].range"},
	} {
		b := base()
		c.mutate(b)
		err := b.Validate()
		le, ok := loaderr.As(err)
		if !ok || le.Field != c.field {
			t.Errorf("%s: Validate = %v, want a *loaderr.Error at %s", name, err, c.field)
		}
	}

	doc := strings.Replace(string(readTestdata(t, "v8.soundblend.yaml")), "fadeOut: 707", "fadeOut: 707\n        gain: 2", 1)
	if _, err := resource.Parse([]byte(doc)); err == nil {
		t.Fatal("Parse accepted an unknown layer field")
	}
}
