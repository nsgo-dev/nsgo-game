package ktx2_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"image"
	"testing"
)

func TestTranscodeLevelMatchesBatchTranscode(t *testing.T) {
	data, err := ktx2.Encode(image.NewNRGBA(image.Rect(0, 0, 8, 8)), ktx2.Options{Format: ktx2.FormatUASTC})
	if err != nil {
		t.Fatal(err)
	}
	tex, err := ktx2.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := tex.Transcode(ktx2.FormatASTC4x4)
	if err != nil {
		t.Fatal(err)
	}
	one, err := tex.TranscodeLevel(0, ktx2.FormatASTC4x4)
	if err != nil {
		t.Fatal(err)
	}
	if string(batch[0].Data) != string(one.Data) {
		t.Fatal("single-level transcode differs from batch transcode")
	}
}
