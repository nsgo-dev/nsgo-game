package qualitylevel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/quality/qualitylevel"
)

func TestLevelParseAndText(t *testing.T) {
	for _, want := range qualitylevel.Levels() {
		if !want.Valid() {
			t.Fatalf("%v should be valid", want)
		}
		text, err := want.MarshalText()
		if err != nil {
			t.Fatalf("MarshalText(%v): %v", want, err)
		}
		var got qualitylevel.Level
		if err := got.UnmarshalText(text); err != nil {
			t.Fatalf("UnmarshalText(%q): %v", text, err)
		}
		if got != want {
			t.Fatalf("round-trip %v -> %v", want, got)
		}
		parsed, err := qualitylevel.ParseLevel(" " + string(text) + " ")
		if err != nil || parsed != want {
			t.Fatalf("ParseLevel(%q) = (%v, %v), want (%v, nil)", text, parsed, err, want)
		}
	}

	invalid := qualitylevel.Level(99)
	if invalid.Valid() {
		t.Fatalf("Level(99) should be invalid")
	}
	if _, err := invalid.MarshalText(); err == nil {
		t.Fatalf("MarshalText(Level(99)) succeeded, want error")
	}
	if _, err := qualitylevel.ParseLevel("ultra"); err == nil {
		t.Fatalf("ParseLevel(ultra) succeeded, want error")
	}
}

func TestNormalizeSetting(t *testing.T) {
	cases := map[string]string{
		"":        qualitylevel.SettingAuto,
		" auto ":  qualitylevel.SettingAuto,
		"LOW":     "low",
		"Medium":  "medium",
		" high\t": "high",
	}
	for in, want := range cases {
		got, err := qualitylevel.NormalizeSetting(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeSetting(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	if _, err := qualitylevel.NormalizeSetting("ultra"); err == nil {
		t.Fatalf("NormalizeSetting(ultra) succeeded, want error")
	}
}
