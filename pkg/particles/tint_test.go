package particles_test

import (
	"testing"
	"time"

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

	// Zero Tint renders identically (opaque white particle vertex color).
	em := particles.NewEmitter(cfg)
	em.Atlas = atlas
	em.Frames = []sprite.Frame{frame}
	em.Burst(1)
	d0 := &core.Drawing{}
	em.Draw(d0)
	if len(d0.Ops) != 1 || d0.Ops[0].Kind != core.DrawVertices {
		t.Fatalf("zero Tint ops = %+v, want 1 DrawVertices op", d0.Ops)
	}
	if verts := d0.MeshVertices(&d0.Ops[0]); len(verts) != 6 || verts[0].Color != core.Color(0xffffffff) {
		t.Fatalf("zero Tint verts = %+v, want 6 opaque white vertices", verts)
	}

	// RGBA Tint multiplies particle RGB and alpha.
	em.Tint = core.Color(0x80402080)
	d1 := &core.Drawing{}
	em.Draw(d1)
	if len(d1.Ops) != 1 || d1.Ops[0].Kind != core.DrawVertices {
		t.Fatalf("tinted ops = %+v, want 1 DrawVertices op", d1.Ops)
	}
	verts := d1.MeshVertices(&d1.Ops[0])
	if len(verts) != 6 {
		t.Fatalf("tinted vertex count = %d, want 6", len(verts))
	}
	for i, v := range verts {
		if v.Color != core.Color(0x80402080) {
			t.Fatalf("tinted vert[%d] color = %#08x, want 0x80402080", i, uint32(v.Color))
		}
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
	if len(d3.Ops) != 0 {
		t.Fatalf("child emitter with underflowed alpha emitted %d ops, want 0", len(d3.Ops))
	}
	if child.Tint != core.Color(0x00000001) {
		t.Fatalf("child.Tint mutated to %#08x", uint32(child.Tint))
	}
}
