package cutscene

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestAnimationClipTime(t *testing.T) {
	speed := func(v float32) *float32 { return &v }
	once := &resource.Animation{Length: 1}
	looping := &resource.Animation{Length: 1, Loop: true}
	cases := []struct {
		name  string
		anim  *resource.Animation
		clip  Clip
		local time.Duration
		want  float64
	}{
		{"default inside", once, Clip{}, 400 * time.Millisecond, 0.4},
		{"speed above 1", once, Clip{Speed: speed(2)}, 300 * time.Millisecond, 0.6},
		{"speed below 1", once, Clip{Speed: speed(0.5)}, 1500 * time.Millisecond, 0.75},
		{"offset alone", once, Clip{ClipOffset: Duration(250 * time.Millisecond)}, 500 * time.Millisecond, 0.75},
		{"offset is not scaled by speed", once, Clip{Speed: speed(2), ClipOffset: Duration(250 * time.Millisecond)}, 100 * time.Millisecond, 0.45},
		{"clamp at length", once, Clip{Speed: speed(2)}, 3 * time.Second, 1},
		{"offset clamps at length", once, Clip{ClipOffset: Duration(500 * time.Millisecond)}, 2 * time.Second, 1},
		{"clip loop on a non-looping resource", once, Clip{Loop: true}, 2250 * time.Millisecond, 0.25},
		{"clip loop with speed and offset", once, Clip{Speed: speed(0.5), ClipOffset: Duration(250 * time.Millisecond), Loop: true}, 2 * time.Second, 0.25},
		{"resource loop without clip loop", looping, Clip{Speed: speed(2)}, 800 * time.Millisecond, 0.6},
		{"resource loop with offset", looping, Clip{ClipOffset: Duration(750 * time.Millisecond)}, 500 * time.Millisecond, 0.25},
	}
	for _, tc := range cases {
		got := animationClipTime(tc.anim, tc.clip, tc.local)
		if !(math.Abs(float64(got)-tc.want) <= 1e-6) {
			t.Errorf("%s: animationClipTime(local=%v) = %v, want %v", tc.name, tc.local, got, tc.want)
		}
	}
}

// Clips without speed, clipOffset or loop must sample exactly what the player sampled before retiming existed: Animation.ClipTime of the float32 clip-local time.
func TestAnimationClipTimeDefaultsMatchClipTime(t *testing.T) {
	for _, anim := range []*resource.Animation{{Length: 1}, {Length: 0.7, Loop: true}} {
		for _, local := range []time.Duration{0, 333 * time.Millisecond, time.Second, 1000*time.Second + 100*time.Nanosecond, 5 * time.Hour} {
			before := anim.ClipTime(float32(local.Seconds()))
			after := anim.ClipTime(animationClipTime(anim, Clip{}, local))
			if math.Float32bits(before) != math.Float32bits(after) {
				t.Errorf("loop=%v local=%v: sampled %v, want %v as before", anim.Loop, local, after, before)
			}
		}
	}
}
