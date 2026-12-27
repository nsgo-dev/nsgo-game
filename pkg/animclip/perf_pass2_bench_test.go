package animclip_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
)

func BenchmarkPass2_AnimClip_40PlayersUpdate(b *testing.B) {
	reg := bodyRegistry(b)
	clip := parseClip(b, walkClip)
	clip.Loop = true
	players := make([]*animclip.Player, 40)
	for i := range players {
		p, err := animclip.NewPlayer(clip, reg, func(string, animclip.Property) (func(float64), error) {
			return func(float64) {}, nil
		})
		if err != nil {
			b.Fatal(err)
		}
		p.Play()
		players[i] = p
	}
	dt := time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, p := range players {
			p.Update(dt)
		}
	}
}
