package resource_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func TestSoundRoundTrip(t *testing.T) {
	src := resource.SchemaComment + "\ntype: sound\nversion: 1\nbus: effects\nlimit: 4\nmode: randomNoRepeat\npitch:\n  - 0.92\n  - 1.08\nvolume:\n  - 0.8\n  - 1\nvariants:\n  - source: sfx/a.wav\n    weight: 2\n  - source: sfx/b.wav\nspatial:\n  near: 1\n  far: 25\n  rolloff: inverse\ncaption:\n  key: sfx.footstep\n  kind: important\n  minInterval: 300ms\n"
	s, err := resource.ParseAs[*resource.Sound]([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Variants) != 2 || s.Mode != "randomNoRepeat" {
		t.Fatal("sound not decoded")
	}
	if s.Caption == nil || s.Caption.Key != "sfx.footstep" || s.Caption.Kind != "important" || s.Caption.MinInterval != 300*time.Millisecond {
		t.Fatalf("caption = %+v, want key=sfx.footstep kind=important minInterval=300ms", s.Caption)
	}
	rt := s.Caption.SoundCaption()
	if rt.Key != "sfx.footstep" || rt.Kind != sound.CaptionImportant || rt.MinInterval != 300*time.Millisecond {
		t.Fatalf("SoundCaption() = %+v", rt)
	}
	out, err := resource.Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != src {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
	}
}

func TestSoundCaptionValidation(t *testing.T) {
	base := "type: sound\nversion: 1\nvariants:\n  - source: sfx/a.wav\n"
	cases := []struct {
		name    string
		caption string
		wantErr string
	}{
		{name: "empty key", caption: "caption:\n  kind: sfx\n", wantErr: "caption.key"},
		{name: "blank key", caption: "caption:\n  key: \"   \"\n", wantErr: "caption.key"},
		{name: "invalid kind", caption: "caption:\n  key: sfx.hit\n  kind: dialogue\n", wantErr: "caption.kind"},
		{name: "negative minInterval", caption: "caption:\n  key: sfx.hit\n  minInterval: -50ms\n", wantErr: "caption.minInterval"},
		{name: "unknown field", caption: "caption:\n  key: sfx.hit\n  extra: true\n", wantErr: "extra"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.ParseAs[*resource.Sound]([]byte(base + tc.caption))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}

	// Default kind is sfx when omitted.
	s, err := resource.ParseAs[*resource.Sound]([]byte(base + "caption:\n  key: sfx.hit\n"))
	if err != nil {
		t.Fatalf("valid minimal caption failed: %v", err)
	}
	if got := s.Caption.SoundCaption(); got.Kind != sound.CaptionSFX || got.Key != "sfx.hit" {
		t.Fatalf("SoundCaption() = %+v, want kind=sfx key=sfx.hit", got)
	}
}

func TestSoundDopplerAndFarCutoffRoundTrip(t *testing.T) {
	src := resource.SchemaComment + "\ntype: sound\nversion: 1\nbus: ambient\npitch:\n  - 0.9\n  - 1.1\nvolume:\n  - 0.8\n  - 1\ndoppler: true\nvariants:\n  - source: sfx/water.wav\nspatial:\n  near: 10\n  far: 300\n  rolloff: inverse\n  farCutoffHz: 800\n"
	s, err := resource.ParseAs[*resource.Sound]([]byte(src))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if !s.Doppler || s.Spatial == nil || s.Spatial.FarCutoffHz != 800 {
		t.Fatalf("decoded doppler=%v spatial=%+v", s.Doppler, s.Spatial)
	}
	out, err := resource.Encode(s)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != src {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
	}
	bad := "type: sound\nversion: 1\nvariants:\n  - source: sfx/water.wav\nspatial:\n  near: 10\n  far: 300\n  farCutoffHz: -100\n"
	if _, err := resource.ParseAs[*resource.Sound]([]byte(bad)); err == nil || !strings.Contains(err.Error(), "farCutoffHz") {
		t.Fatalf("expected farCutoffHz validation error, got %v", err)
	}
}

func TestSoundSpatialOcclusionRoundTripAndValidation(t *testing.T) {
	src := resource.SchemaComment + "\ntype: sound\nversion: 1\nbus: effects\npitch:\n  - 0.95\n  - 1.05\nvolume:\n  - 0.9\n  - 1\nvariants:\n  - source: sfx/footstep.wav\nspatial:\n  near: 2\n  far: 30\n  rolloff: inverse\n  occlusion:\n    sourceRadius: 0.4\n    sampleRays: 5\n"
	s, err := resource.ParseAs[*resource.Sound]([]byte(src))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if s.Spatial == nil || s.Spatial.Occlusion == nil || s.Spatial.Occlusion.Disabled || s.Spatial.Occlusion.SourceRadius != 0.4 || s.Spatial.Occlusion.SampleRays != 5 {
		t.Fatalf("decoded spatial.occlusion = %+v", s.Spatial)
	}
	out, err := resource.Encode(s)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != src {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
	}

	// Verify Clone deep-copies Spatial.Occlusion.
	cp := resource.Clone(s)
	cp.Spatial.Occlusion.SampleRays = 1
	cp.Spatial.Occlusion.Disabled = true
	if s.Spatial.Occlusion.SampleRays != 5 || s.Spatial.Occlusion.Disabled {
		t.Fatal("Clone aliased Spatial.Occlusion")
	}

	// Reject invalid values and unknown fields.
	base := "type: sound\nversion: 1\nvariants:\n  - source: sfx/footstep.wav\nspatial:\n  near: 1\n  far: 20\n"
	cases := []struct {
		name    string
		tail    string
		wantErr string
	}{
		{"negative sourceRadius", "  occlusion:\n    sourceRadius: -0.5\n", "sourceRadius"},
		{"sampleRays above max", "  occlusion:\n    sampleRays: 12\n", "sampleRays"},
		{"negative sampleRays", "  occlusion:\n    sampleRays: -1\n", "sampleRays"},
		{"unknown field", "  occlusion:\n    bogus: 1\n", "bogus"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := resource.ParseAs[*resource.Sound]([]byte(base + tc.tail)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ParseAs err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
