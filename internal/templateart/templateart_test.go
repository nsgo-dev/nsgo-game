package templateart

import (
	"bytes"
	"testing"

	"golang.org/x/image/webp"
)

func TestCoversDecodeAt640x360(t *testing.T) {
	entries, err := covers.ReadDir("covers")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := covers.ReadFile("covers/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		img, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", e.Name(), err)
			continue
		}
		if b := img.Bounds(); b.Dx() != 640 || b.Dy() != 360 {
			t.Errorf("%s is %dx%d, want 640x360", e.Name(), b.Dx(), b.Dy())
		}
	}
}

func TestCoverOfAnUnknownTemplate(t *testing.T) {
	if data, ok := Cover("no-such-template"); ok || data != nil {
		t.Errorf("Cover = %d bytes, %v; want none", len(data), ok)
	}
}
