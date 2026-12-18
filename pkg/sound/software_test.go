package sound_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"testing"
)

type gain struct{ v float32 }

func (g gain) ProcessSamples([]float64, int, int)     {}
func (g gain) Instance(int, int) sound.EffectInstance { return gainInst(g) }

type gainInst struct{ v float32 }

func (g gainInst) Process(b []float32) {
	for i := range b {
		b[i] *= g.v
	}
}
func TestSoftwareMixerBusState(t *testing.T) {
	m := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	m.SetBusEffects("fx", sound.EffectChain{gain{.5}})
	dst := make([]float32, 4)
	m.Mix(dst, []float32{1, 2, 3, 4}, "fx")
	if dst[0] != .5 || dst[3] != 2 {
		t.Fatalf("mix=%v", dst)
	}
}
