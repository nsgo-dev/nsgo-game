package particles_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEmitterTintZeroValueRGBAAndChildUnderflow(t *testing.T) {
	frame := sprite.Frame{Name: "p", X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8}
	atlas := &sprite.Atlas{
		Image:  core.ImageSource{URI: "fx.png"},
		Frames: map[string]sprite.Frame{"p": frame},
	}
	cfg := particles.Config{
		FrameNames:  []string{"p"},
		Rate:        0,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		Seed:        1,
	}

	// Zero Tint renders identically (opaque white particle tint).
	em := particles.NewEmitter(cfg)
	em.Atlas = atlas
	em.Frames = []sprite.Frame{frame}
	em.Burst(1)
	d0 := &core.Drawing{}
	em.Draw(d0)
	if imgs := gametest.ImageDraws(d0); len(imgs) != 1 {
		t.Fatalf("zero Tint drew %d images, want 1", len(imgs))
	}

	// RGBA Tint multiplies particle RGB and alpha.
	em.Tint = core.Color(0x80402080)
	d1 := &core.Drawing{}
	em.Draw(d1)
	found := false
	var lastAlpha float32 = 1
	for _, op := range d1.Ops {
		if op.Kind == core.DrawAlpha {
			lastAlpha = op.A
		}
		if op.Kind == core.DrawImage {
			found = true
			if !op.Tinted || op.Color != core.RGB(0x804020) {
				t.Fatalf("tinted particle color = (tinted=%v, %#08x), want (true, %#08x)", op.Tinted, uint32(op.Color), uint32(core.RGB(0x804020)))
			}
			if math.Abs(float64(lastAlpha-128.0/255.0)) > 1e-3 {
				t.Fatalf("tinted particle alpha = %v, want %v", lastAlpha, 128.0/255.0)
			}
		}
	}
	if !found {
		t.Fatal("expected tinted particle DrawImage op")
	}

	// Transparent non-zero Tint draws nothing.
	em.Tint = core.Color(0xff000000)
	d2 := &core.Drawing{}
	em.Draw(d2)
	if len(d2.Ops) != 0 {
		t.Fatalf("transparent Tint emitted %d ops, want 0", len(d2.Ops))
	}

	// Child sub-emitter whose combined alpha underflows to 0 must NOT collide with Tint==0 (untinted).
	parentCfg := cfg
	parentCfg.SubEmitters = []particles.SubEmitterRule{{
		Trigger:    particles.TriggerOnBirth,
		BurstCount: 1,
		Config:     cfg,
	}}
	parent := particles.NewEmitter(parentCfg)
	parent.Atlas = atlas
	parent.Frames = []sprite.Frame{frame}
	parent.Burst(1)
	children := parent.Children()
	if len(children) != 1 {
		t.Fatalf("children len = %d, want 1", len(children))
	}
	child := children[0]
	child.Atlas = atlas
	child.Frames = []sprite.Frame{frame}
	parent.Tint = core.Color(0x00000001) // black, alpha 1/255
	child.Tint = core.Color(0x00000001)  // product alpha = (1*1+127)/255 = 0, RGB = 0
	// Kill parent particle so only child has live particles.
	parent.Clear()
	child.Burst(1)
	d3 := &core.Drawing{}
	parent.Draw(d3)
	if imgs := gametest.ImageDraws(d3); len(imgs) != 0 {
		t.Fatalf("child emitter with underflowed alpha drew %d images, want 0", len(imgs))
	}
	if child.Tint != core.Color(0x00000001) {
		t.Fatalf("child.Tint mutated to %#08x", uint32(child.Tint))
	}
}
