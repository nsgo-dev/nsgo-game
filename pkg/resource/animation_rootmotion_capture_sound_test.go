package resource_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestAnimationCaptureAndSoundKeyControlsRoundTrip(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animation
version: 1
length: 1
tracks:
  - capture: true
    property: x
    keys:
      - time: 0.2
        value: 100
        interp: smooth
      - time: 1
        value: 120
  - capture: true
    property: tint
    colors:
      - time: 0.1
        color: '#ff4040'
      - time: 0.3
        color: '#ffffff'
sounds:
  - time: 0.1
    sound: sounds/plain.sound.yaml
  - time: 0.2
    sound: sounds/muted.sound.yaml
    volume: 0
  - time: 0.3
    sound: sounds/tweaked.sound.yaml
    volume: 0.75
    pitch: 1.25
    offset: 0.15
`
	a, err := resource.ParseAs[*resource.Animation]([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if !a.Tracks[0].Capture || !a.Tracks[1].Capture {
		t.Fatalf("Capture flags = %v, %v, want true, true", a.Tracks[0].Capture, a.Tracks[1].Capture)
	}
	if a.Sounds[0].Volume != nil || a.Sounds[0].Pitch != nil || a.Sounds[0].Offset != 0 {
		t.Fatalf("plain sound key = %+v, want nil volume/pitch and 0 offset", a.Sounds[0])
	}
	if a.Sounds[1].Volume == nil || *a.Sounds[1].Volume != 0 {
		t.Fatalf("muted sound key volume = %v, want non-nil 0", a.Sounds[1].Volume)
	}
	if a.Sounds[2].Volume == nil || *a.Sounds[2].Volume != 0.75 || a.Sounds[2].Pitch == nil || *a.Sounds[2].Pitch != 1.25 || a.Sounds[2].Offset != 0.15 {
		t.Fatalf("tweaked sound key = %+v", a.Sounds[2])
	}

	// Deterministic lossless round-trip (preserving explicit volume: 0 and omitting unset fields).
	enc1, err := resource.Encode(a)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	if string(enc1) != raw {
		t.Fatalf("Encode mismatch:\ngot:\n%s\nwant:\n%s", enc1, raw)
	}
	reparsed, err := resource.ParseAs[*resource.Animation](enc1)
	if err != nil {
		t.Fatalf("ParseAs reparsed: %v", err)
	}
	enc2, err := resource.Encode(reparsed)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n%s\nvs\n%s", enc1, enc2)
	}

	// Schema accepts valid animation with capture and sound key controls.
	schema, err := resource.KindSchema(resource.KindAnimation, jsonschema.Options{})
	if err != nil {
		t.Fatalf("KindSchema: %v", err)
	}
	if err := schema.ValidateYAML(enc1); err != nil {
		t.Fatalf("KindSchema rejected valid animation: %v", err)
	}

	// Deep clone isolates SoundKey pointer fields.
	cloned := resource.Clone(a)
	*a.Sounds[2].Volume = 0.1
	*a.Sounds[2].Pitch = 0.5
	if *cloned.Sounds[2].Volume != 0.75 || *cloned.Sounds[2].Pitch != 1.25 {
		t.Fatalf("Clone shared SoundKey pointers: got vol=%v pitch=%v, want 0.75, 1.25", *cloned.Sounds[2].Volume, *cloned.Sounds[2].Pitch)
	}
}

func TestAnimationCaptureAndSoundKeyValidationErrors(t *testing.T) {
	const head = "type: animation\nversion: 1\nlength: 1\n"
	for _, tc := range []struct {
		name  string
		body  string
		field string
	}{
		{
			name:  "CaptureOnFrameTrack",
			body:  "tracks:\n  - property: sprite.frame\n    capture: true\n    frames:\n      - {time: 0, frame: idle}\n",
			field: "tracks[0].capture",
		},
		{
			name:  "NegativeSoundVolume",
			body:  "sounds:\n  - {time: 0.1, sound: sounds/hit.sound.yaml, volume: -0.1}\n",
			field: "sounds[0].volume",
		},
		{
			name:  "ZeroSoundPitch",
			body:  "sounds:\n  - {time: 0.1, sound: sounds/hit.sound.yaml, pitch: 0}\n",
			field: "sounds[0].pitch",
		},
		{
			name:  "NegativeSoundPitch",
			body:  "sounds:\n  - {time: 0.1, sound: sounds/hit.sound.yaml, pitch: -0.5}\n",
			field: "sounds[0].pitch",
		},
		{
			name:  "NegativeSoundOffset",
			body:  "sounds:\n  - {time: 0.1, sound: sounds/hit.sound.yaml, offset: -0.05}\n",
			field: "sounds[0].offset",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(head + tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want *loaderr.Error at %s", err, tc.field)
			}
			if e.Line <= 0 {
				t.Fatalf("Parse err at %s missing YAML line attribution: %+v", tc.field, e)
			}
		})
	}

	// Unknown fields refused inside sounds and tracks.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"UnknownSoundField", "sounds:\n  - {time: 0.1, sound: sounds/hit.sound.yaml, gain: 0.5}\n"},
		{"UnknownTrackField", "tracks:\n  - {property: x, captur: true, keys: [{time: 0, value: 1}]}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(head + tc.body))
			e, ok := loaderr.As(err)
			if !ok || !strings.Contains(err.Error(), "unknown field") || e.Line <= 0 {
				t.Fatalf("Parse(%s) = %v, want *loaderr.Error unknown field with line number", tc.name, err)
			}
		})
	}

	// Programmatic NaN / Inf checks.
	f32 := func(v float32) *float32 { return &v }
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	for _, tc := range []struct {
		name  string
		sk    resource.SoundKey
		field string
	}{
		{"NaNVolume", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Volume: f32(nan)}, "sounds[0].volume"},
		{"InfVolume", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Volume: f32(posInf)}, "sounds[0].volume"},
		{"NegInfVolume", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Volume: f32(negInf)}, "sounds[0].volume"},
		{"NaNPitch", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Pitch: f32(nan)}, "sounds[0].pitch"},
		{"InfPitch", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Pitch: f32(posInf)}, "sounds[0].pitch"},
		{"NaNOffset", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Offset: nan}, "sounds[0].offset"},
		{"InfOffset", resource.SoundKey{Time: 0.1, Sound: "a.sound.yaml", Offset: posInf}, "sounds[0].offset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			anim := &resource.Animation{
				Header: resource.NewHeader(resource.KindAnimation),
				Length: 1,
				Sounds: []resource.SoundKey{tc.sk},
			}
			err := anim.Validate()
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Validate(%s) = %v, want *loaderr.Error at %s", tc.name, err, tc.field)
			}
		})
	}

	// Negative zero normalizes cleanly on Parse and round-trips.
	nz, err := resource.ParseAs[*resource.Animation]([]byte(head + "sounds:\n  - {time: 0.1, sound: sounds/hit.sound.yaml, volume: -0.0, offset: -0.0}\n"))
	if err != nil {
		t.Fatalf("Parse negative zero: %v", err)
	}
	if nz.Sounds[0].Volume == nil || math.Signbit(float64(*nz.Sounds[0].Volume)) {
		t.Fatalf("negative zero volume was not normalized: %v", nz.Sounds[0].Volume)
	}
	if math.Signbit(float64(nz.Sounds[0].Offset)) {
		t.Fatalf("negative zero offset was not normalized: %v", nz.Sounds[0].Offset)
	}
}
