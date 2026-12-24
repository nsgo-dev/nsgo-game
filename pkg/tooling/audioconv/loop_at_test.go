package audioconv_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

// TestLoopAtMatchesResample checks that LoopAt gives the loop Resample would, without resampling (#5061).
func TestLoopAtMatchesResample(t *testing.T) {
	buf := &audioconv.Buffer{SampleRate: 44100, Channels: 1, Samples: make([]float64, 5000), Loop: &audioconv.Loop{Start: 1234, End: 4999}}
	for _, rate := range []int{8000, 22050, 44100, 48000} {
		out, err := audioconv.Resample(buf, rate)
		if err != nil {
			t.Fatal(err)
		}
		if got := buf.LoopAt(rate); got == nil || *got != *out.Loop {
			t.Errorf("LoopAt(%d) = %v, want %v", rate, got, out.Loop)
		}
	}
	if got := buf.LoopAt(0); got == nil || *got != *buf.Loop {
		t.Errorf("LoopAt(0) = %v, want the buffer's own", got)
	}
	buf.Loop = nil
	if got := buf.LoopAt(8000); got != nil {
		t.Errorf("LoopAt without a loop = %v", got)
	}
}
