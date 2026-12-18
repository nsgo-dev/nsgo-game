//go:build release

package particles

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEmitterDrawCounterReleaseNoOp(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "particles.png", Size: core.Size{Width: 16, Height: 16}},
		Frames: map[string]sprite.Frame{
			"dot": {X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		},
	}
	counter := &sprite.DrawCounter{}
	e := &Emitter{
		Atlas:       atlas,
		Frames:      []sprite.Frame{atlas.Frames["dot"]},
		LifetimeMin: time.Second,
		Seed:        1,
		Stats:       counter,
	}
	e.Burst(5)
	var d core.Drawing
	e.Draw(&d)
	if counter.AtlasCalls != 0 || counter.SingleCalls != 0 || len(counter.Reasons) != 0 {
		t.Fatalf("Emitter.Draw recorded stats in release build: %+v", counter)
	}
}
