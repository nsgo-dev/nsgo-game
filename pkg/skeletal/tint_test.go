package skeletal_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSkeletonTintZeroValueRGBAAndTransparent(t *testing.T) {
	frame := sprite.Frame{Name: "body", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16}
	atlas := &sprite.Atlas{
		Image:  core.ImageSource{URI: "hero.png"},
		Frames: map[string]sprite.Frame{"body": frame},
	}
	data, err := skeletal.Load([]byte(`version: 1
name: hero
bones:
  - {name: root}
slots:
  - {name: body, bone: root}
skins:
  default:
    body: {frame: body}
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	sk := skeletal.NewSkeleton(data, atlas)
	// Zero Tint renders untinted.
	d0 := &core.Drawing{}
	sk.Draw(d0)
	if imgs := gametest.ImageDraws(d0); len(imgs) != 1 {
		t.Fatalf("zero Tint drew %d images, want 1", len(imgs))
	}
	for _, op := range d0.Ops {
		if op.Kind == core.DrawImage && op.Tinted() {
			t.Fatalf("zero Tint unexpectedly emitted tinted DrawImage: %#08x", uint32(op.Color))
		}
	}

	// RGBA Tint modulates slot color and alpha without double-multiplying.
	sk.Alpha = 0.5
	sk.Tint = core.Color(0xff804080)
	d1 := &core.Drawing{}
	sk.Draw(d1)
	found := false
	var lastAlpha float32 = 1
	for _, op := range d1.Ops {
		if op.Kind == core.DrawAlpha {
			lastAlpha = op.A()
		}
		if op.Kind == core.DrawImage {
			found = true
			if !op.Tinted() || op.Color != core.RGB(0xff8040) {
				t.Fatalf("tinted skeleton color = (tinted=%v, %#08x), want (true, %#08x)", op.Tinted(), uint32(op.Color), uint32(core.RGB(0xff8040)))
			}
			wantAlpha := float32(0.5) * (128.0 / 255.0)
			if !(math.Abs(float64(lastAlpha-wantAlpha)) <= 1e-3) {
				t.Fatalf("tinted skeleton alpha = %v, want %v", lastAlpha, wantAlpha)
			}
		}
	}
	if !found {
		t.Fatal("expected tinted skeleton DrawImage op")
	}

	// Non-zero transparent Tint draws nothing.
	sk.Tint = core.Color(0xff000000)
	d2 := &core.Drawing{}
	sk.Draw(d2)
	if len(d2.Ops) != 0 {
		t.Fatalf("transparent Tint emitted %d ops, want 0", len(d2.Ops))
	}
}
