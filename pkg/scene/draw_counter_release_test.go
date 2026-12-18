//go:build release

package scene

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSceneDrawCounterReleaseNoOp(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "actors.png", Size: core.Size{Width: 32, Height: 16}},
		Frames: map[string]sprite.Frame{
			"hero": {X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	s1 := sprite.NewSprite(atlas.Frames["hero"])
	s2 := sprite.NewSprite(atlas.Frames["hero"])
	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s1, &s2}}

	counter := &sprite.DrawCounter{}
	sc := NewScene(nil)
	sc.Stats = counter
	l := sc.AddLayer(NewLayer("world", SpaceWorld, 0))
	l.AddBatch(batch)

	var d core.Drawing
	sc.Draw(&d)
	if counter.AtlasCalls != 0 || counter.SingleCalls != 0 || len(counter.Reasons) != 0 {
		t.Fatalf("Scene.Draw recorded stats in release build: %+v", counter)
	}
}
