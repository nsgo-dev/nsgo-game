package sceneformat_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestSprite3DClipFieldsRoundTrip checks that a sprite3d record's range, loop and view direction fields decode, encode back byte for byte, and survive ObjectDoc.Clone without sharing the range or the loop flag.
func TestSprite3DClipFieldsRoundTrip(t *testing.T) {
	src := `version: 4
layers:
  - name: world
    objects:
      - id: guard
        sprite3d:
          texture: sprites/guard.png
          frames: [4, 10]
          fps: 8
          range: [4, 4]
          loop: false
          directions: 8
          directionAxis: rows
          directionOffset: 0.5
          mirror: true
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	s := doc.Layers[0].Objects[0].Sprite3D
	if s.Range == nil || *s.Range != [2]int{4, 4} || s.Loop == nil || *s.Loop || s.Directions != 8 || s.DirectionAxis != "rows" || s.DirectionOffset != 0.5 || !s.Mirror {
		t.Fatalf("decoded sprite3d = %+v", *s)
	}
	if got := s.StoredDirections(); got != 5 {
		t.Errorf("StoredDirections = %d, want 5 for 8 mirrored directions", got)
	}
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	enc2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(enc) != string(enc2) {
		t.Fatalf("encoding is not stable:\n%s\n---\n%s", enc, enc2)
	}
	for _, want := range []string{"range: [4, 4]", "loop: false", "directions: 8", "directionAxis: rows", "directionOffset: 0.5", "mirror: true"} {
		if !strings.Contains(string(enc), want) {
			t.Errorf("encoded scene lacks %q:\n%s", want, enc)
		}
	}

	cp := doc.Layers[0].Objects[0].Clone()
	*cp.Sprite3D.Loop = true
	cp.Sprite3D.Range[0] = 0
	if *s.Loop || s.Range[0] != 4 {
		t.Error("ObjectDoc.Clone shares the sprite3d range or loop flag with the original")
	}
}

// TestSprite3DClipDefaultsEncodeNothing checks that a sprite3d record without the new fields encodes as it did before, so existing scenes are unchanged.
func TestSprite3DClipDefaultsEncodeNothing(t *testing.T) {
	src := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        sprite3d: {texture: sprites/sign.png, frames: [2, 2], fps: 2}\n"
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, key := range []string{"range", "loop", "directions", "directionAxis", "directionOffset", "mirror"} {
		if strings.Contains(string(enc), key+":") {
			t.Errorf("encoded scene has %q though the record does not set it:\n%s", key, enc)
		}
	}
	if got := doc.Layers[0].Objects[0].Sprite3D.StoredDirections(); got != 1 {
		t.Errorf("StoredDirections = %d, want 1 without directions", got)
	}
}

// TestSprite3DClipValidation checks that Parse accepts the valid range and direction layouts and rejects each invalid one at the field it names.
func TestSprite3DClipValidation(t *testing.T) {
	const base = "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: object\n        sprite3d: {texture: sprites/sheet.png, %s}\n"
	for _, ok := range []string{
		"frames: [4, 2], range: [4, 4]",
		"frames: [4, 2], range: [0, 8], loop: false",
		"frames: [4, 2], loop: true",
		"frames: [3, 8], directions: 8",
		"frames: [8, 3], directions: 8, directionAxis: columns",
		"frames: [3, 5], directions: 8, mirror: true",
		"frames: [3, 10], directions: 8, mirror: true, range: [3, 3]",
		"frames: [3, 8], directions: 8, directionOffset: -0.3927",
		"frames: [2, 2], directions: 1",
	} {
		if _, err := sceneformat.Parse([]byte(fmt.Sprintf(base, ok))); err != nil {
			t.Errorf("Parse(%s): %v", ok, err)
		}
	}
	for _, tc := range []struct {
		fields, field string
	}{
		{"range: [0, 1]", "range"},
		{"frames: [4, 2], range: [-1, 2]", "range"},
		{"frames: [4, 2], range: [2, 0]", "range"},
		{"frames: [4, 2], range: [4, 5]", "range"},
		{"frames: [3, 8], directions: 8, range: [1, 3]", "range"},
		{"frames: [4, 2], directions: -2", "directions"},
		{"directions: 4", "directions"},
		{"frames: [3, 6], directions: 8", "directions"},
		{"frames: [8, 3], directions: 8, directionAxis: columns, mirror: true", "directions"},
		{"frames: [3, 8], directions: 8, directionAxis: diagonal", "directionAxis"},
		{"frames: [3, 8], directionAxis: rows", "directionAxis"},
		{"frames: [3, 8], directions: 8, directionOffset: .inf", "directionOffset"},
		{"frames: [3, 8], directionOffset: 1", "directionOffset"},
		{"frames: [3, 8], mirror: true", "mirror"},
		{"frames: [3, 4], directions: 7, mirror: true", "mirror"},
	} {
		_, err := sceneformat.Parse([]byte(fmt.Sprintf(base, tc.fields)))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "sprite3d."+tc.field) {
			t.Errorf("Parse(%s) error = %v, want a FieldError at sprite3d.%s", tc.fields, err, tc.field)
		}
	}
}
