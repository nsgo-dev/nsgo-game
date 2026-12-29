package tween_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func BenchmarkGroupUpdate64(b *testing.B) {
	var g tween.Group
	vals := make([]float64, 64)
	for i := range vals {
		idx := i
		tw := tween.Float64(0, 100, time.Second, core.Linear, func(v float64) {
			vals[idx] = v
		}).Repeat(tween.RepeatForever, true)
		g.Add(tw)
	}
	const dt = time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		g.Update(dt)
	}
}

func BenchmarkTimelineUpdate16(b *testing.B) {
	tl := tween.NewTimeline()
	vals := make([]float64, 16)
	for i := range vals {
		idx := i
		start := time.Duration(i*25) * time.Millisecond
		tw := tween.Float64(0, 100, 400*time.Millisecond, core.Linear, func(v float64) {
			vals[idx] = v
		})
		tl.Add(start, tw)
	}
	tl.SetLoop(true)
	tl.Play()
	const dt = time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tl.Update(dt)
	}
}
