package sound

import (
	"math"
	"testing"
)

func BenchmarkSoftwareMixerMixVoiceLowPass(b *testing.B) {
	mixer := NewSoftwareMixer(SoftwareOptions{SampleRate: 48000, Channels: 2})
	voice := mixer.NewVoice()
	voice.SetGain(0.8)
	voice.SetPan(0.25)
	voice.SetCutoffHz(2400)

	const frames = 512
	src := make([]float32, frames*2)
	for f := range frames {
		v := float32(math.Sin(2 * math.Pi * 440 * float64(f) / 48000))
		src[f*2] = v
		src[f*2+1] = v * 0.5
	}
	dst := make([]float32, len(src))
	mixer.MixVoice(dst, src, "sfx", voice)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		clear(dst)
		mixer.MixVoice(dst, src, "sfx", voice)
	}
}
