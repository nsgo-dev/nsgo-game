//go:build !release

package particles

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEmitterDrawCounterPlainTintedAndSubEmitters(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "particles.png", Size: core.Size{Width: 16, Height: 16}},
		Frames: map[string]sprite.Frame{
			"dot": {X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		},
	}
	frame := atlas.Frames["dot"]

	// Untinted particles batch into 1 DrawAtlas call.
	counter := &sprite.DrawCounter{}
	e := &Emitter{
		Atlas:       atlas,
		Frames:      []sprite.Frame{frame},
		LifetimeMin: time.Second,
		Seed:        1,
		Stats:       counter,
	}
	e.Burst(10)
	var d core.Drawing
	e.Draw(&d)
	if counter.AtlasCalls != 1 || counter.AtlasSprites != 10 || counter.SingleCalls != 0 || len(counter.Reasons) != 0 {
		t.Fatalf("plain particles = %+v, want 1 atlas call of 10 sprites", counter)
	}

	// ColorCurve tints particles -> all 5 still batch into 1 DrawVertices call with 0 breaks.
	counter.Reset()
	d.Ops = d.Ops[:0]
	d.Vertices = d.Vertices[:0]
	d.Images = d.Images[:0]
	tinted := &Emitter{
		Atlas:       atlas,
		Frames:      []sprite.Frame{frame},
		LifetimeMin: time.Second,
		ColorCurve:  ColorCurve{{T: 0, Color: core.RGB(0xff4400)}, {T: 1, Color: core.RGB(0xffaa00)}},
		Seed:        2,
		Stats:       counter,
	}
	tinted.Burst(5)
	tinted.Draw(&d)
	if counter.AtlasCalls != 1 || counter.AtlasSprites != 5 || counter.SingleCalls != 0 || len(counter.Reasons) != 0 {
		t.Fatalf("tinted particles = %+v, want 1 batched call of 5 sprites with no breaks", counter)
	}

	// Child sub-emitters inherit parent's Stats when their own Stats is nil.
	counter.Reset()
	d.Ops = d.Ops[:0]
	parent := &Emitter{
		Atlas:       atlas,
		Frames:      []sprite.Frame{frame},
		LifetimeMin: time.Second,
		Seed:        3,
		Stats:       counter,
		SubEmitters: []SubEmitterRule{{
			Trigger:    TriggerOnBirth,
			BurstCount: 2,
			Config: Config{
				LifetimeMin: time.Second,
				Seed:        4,
			},
		}},
	}
	parent.Burst(2)
	parent.Draw(&d)
	// 2 parent particles (1 atlas) + 4 child particles (1 atlas) = 2 atlas calls, 6 sprites.
	if counter.AtlasCalls != 2 || counter.AtlasSprites != 6 {
		t.Fatalf("parent + child particles = %+v, want 2 atlas calls of 6 sprites", counter)
	}
}
