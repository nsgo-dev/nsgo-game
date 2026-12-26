package particles_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func subEmitterSeedConfig() particles.Config {
	child := particles.Config{LifetimeMin: time.Second, LifetimeMax: time.Second, SpeedMin: 10, SpeedMax: 50, AngleMax: 6.28}
	return particles.Config{
		Seed:        7,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		SubEmitters: []particles.SubEmitterRule{
			{Trigger: particles.TriggerOnBirth, Config: child, BurstCount: 3},
			{Trigger: particles.TriggerOnBirth, Config: child, BurstCount: 3},
		},
	}
}

func TestSubEmitterZeroSeedSurvivesReloadAndReset(t *testing.T) {
	cfg := subEmitterSeedConfig()
	e := particles.NewEmitter(cfg)
	run := func() (first, second []particles.Particle) {
		e.Burst(1)
		e.Update(time.Second / 60)
		ch := e.Children()
		if len(ch) != 2 || ch[0] == nil || ch[1] == nil {
			t.Fatalf("children = %v, want 2 live children", ch)
		}
		return slices.Clone(ch[0].Particles()), slices.Clone(ch[1].Particles())
	}

	a0, a1 := run()
	seed0, seed1 := e.Children()[0].Seed, e.Children()[1].Seed
	if seed0 == 0 || seed1 == 0 || seed0 == seed1 {
		t.Fatalf("child seeds = %#x, %#x, want distinct non-zero derived seeds", seed0, seed1)
	}
	if reflect.DeepEqual(a0, a1) {
		t.Fatal("sibling zero-seed children produced identical particles")
	}

	e.Reset()
	e.ReloadConfig(cfg)
	if got0, got1 := e.Children()[0].Seed, e.Children()[1].Seed; got0 != seed0 || got1 != seed1 {
		t.Fatalf("child seeds after reload = %#x, %#x, want %#x, %#x", got0, got1, seed0, seed1)
	}
	b0, b1 := run()
	if !reflect.DeepEqual(a0, b0) || !reflect.DeepEqual(a1, b1) {
		t.Fatalf("child particles after Reset+ReloadConfig differ from first run:\nfirst  %+v\nsecond %+v", a0, b0)
	}

	reseeded := cfg
	reseeded.Seed = 8
	e.ReloadConfig(reseeded)
	if got0, got1 := e.Children()[0].Seed, e.Children()[1].Seed; got0 == seed0 || got1 == seed1 || got0 == got1 || got0 == 0 || got1 == 0 {
		t.Fatalf("child seeds after a parent seed change = %#x, %#x, want distinct non-zero seeds other than %#x, %#x", got0, got1, seed0, seed1)
	}
}

func TestEffectPlayerReplaysSubEmittersIdentically(t *testing.T) {
	cfg := subEmitterSeedConfig()
	cfg.Bursts = []particles.Burst{{Count: 1}}
	p, err := particles.NewEffectPlayer(&particles.Effect{Emitters: []particles.EffectEmitter{{Config: &cfg}}}, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	run := func() []particles.Particle {
		p.Play(0, 0)
		for range 3 {
			p.Update(time.Second / 60)
		}
		ch := p.Emitters()[0].Children()
		if len(ch) == 0 || ch[0] == nil || ch[0].Count() == 0 {
			t.Fatal("effect produced no child particles")
		}
		return slices.Clone(ch[0].Particles())
	}
	first := run()
	second := run()
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second Play differs from the first:\nfirst  %+v\nsecond %+v", first, second)
	}
}

func TestSubEmitterChildIgnoresOwnRateAndBursts(t *testing.T) {
	child := particles.Config{
		Rate:        100,
		Bursts:      []particles.Burst{{Time: 200 * time.Millisecond, Count: 5, Cycles: -1, Interval: 100 * time.Millisecond}},
		LifetimeMin: 500 * time.Millisecond,
		LifetimeMax: 500 * time.Millisecond,
	}
	cfg := particles.Config{
		Seed:        7,
		LifetimeMin: time.Second / 10,
		LifetimeMax: time.Second / 10,
		SubEmitters: []particles.SubEmitterRule{{Trigger: particles.TriggerOnBirth, Config: child, BurstCount: 1}},
	}
	e := particles.NewEmitter(cfg)
	e.Burst(1)
	if got := e.Children()[0].Count(); got != 1 {
		t.Fatalf("child count after trigger = %d, want the 1 triggered particle", got)
	}
	for range 10 {
		e.Update(time.Second / 60)
	}
	if got := e.Children()[0].Count(); got != 1 {
		t.Fatalf("child count = %d, want only the 1 triggered particle", got)
	}
	for range 110 {
		e.Update(time.Second / 60)
	}
	if e.Count() != 0 || e.Children()[0].Count() != 0 {
		t.Fatalf("parent %d, child %d particles left; want none after the triggered burst expired", e.Count(), e.Children()[0].Count())
	}
}

func TestSubEmitter3DChildIgnoresOwnRateAndBursts(t *testing.T) {
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 4,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  100 * time.Millisecond,
		Seed:         7,
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:   particles.SubEmitterAtStart,
			Amount: 1,
			Config: particles.Emitter3DConfig{
				Rate:         100,
				Bursts:       []particles.Burst{{Time: 50 * time.Millisecond, Count: 5, Cycles: -1, Interval: 100 * time.Millisecond}},
				MaxParticles: 256,
				LifetimeMin:  500 * time.Millisecond,
				LifetimeMax:  500 * time.Millisecond,
			},
		}},
	})
	e.Burst(1)
	for range 10 {
		e.Step(time.Second / 60)
	}
	if got := e.Children()[0].Count(); got != 1 {
		t.Fatalf("3D child count = %d, want only the 1 triggered particle", got)
	}
	for range 110 {
		e.Step(time.Second / 60)
	}
	if got := e.TotalCount(); got != 0 {
		t.Fatalf("3D particles left = %d, want none after the triggered burst expired", got)
	}
}

func trailTintEmitter(trail particles.TrailConfig) *particles.Emitter {
	e := particles.NewEmitter(particles.Config{
		Seed:        7,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		SpeedMin:    200,
		SpeedMax:    200,
		Trail:       &trail,
	})
	e.Burst(1)
	for range 10 {
		e.Update(time.Second / 60)
	}
	return e
}

func TestEmitterTintAttenuatesGradientTrail(t *testing.T) {
	e := trailTintEmitter(particles.TrailConfig{
		Width:         4,
		MinDistance:   0.1,
		ColorGradient: particles.ColorCurve{{T: 0, Color: 0xff0000ff}, {T: 1, Color: 0x0000ffff}},
	})
	e.Tint = 0xffffff40
	d := &core.Drawing{}
	e.Draw(d)
	gradients, fills := 0, 0
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawFillGradient:
			gradients++
			for _, s := range d.OpGradient(op).Stops {
				if s.Color&0xff > 0x40 {
					t.Fatalf("gradient stop %#08x keeps alpha above the tint's 0x40", uint32(s.Color))
				}
			}
		case core.DrawFillColor:
			fills++
			if op.Color&0xff > 0x40 {
				t.Fatalf("fill color %#08x keeps alpha above the tint's 0x40", uint32(op.Color))
			}
		}
	}
	if gradients == 0 {
		t.Fatalf("gradient trail drew no gradient ops: %+v", d.Ops)
	}

	e.Tint = 0x00ff00ff
	d = &core.Drawing{}
	e.Draw(d)
	for i := range d.Ops {
		if op := &d.Ops[i]; op.Kind == core.DrawFillGradient {
			for _, s := range d.OpGradient(op).Stops {
				if s.Color&0xff00ff00 != 0 {
					t.Fatalf("gradient stop %#08x keeps red or blue under a green tint", uint32(s.Color))
				}
			}
		}
	}
}

func TestEmitterTintAttenuatesTexturedTrail(t *testing.T) {
	e := trailTintEmitter(particles.TrailConfig{Width: 4, MinDistance: 0.1, Texture: core.ImageSource{URI: "trail.png"}})
	images := func(d *core.Drawing) (n int, alphas []float32) {
		for i := range d.Ops {
			switch d.Ops[i].Kind {
			case core.DrawImage:
				n++
			case core.DrawAlpha:
				alphas = append(alphas, d.Ops[i].A())
			}
		}
		return n, alphas
	}
	plain := &core.Drawing{}
	e.Draw(plain)
	n, alphas := images(plain)
	if n == 0 || len(alphas) != 0 {
		t.Fatalf("untinted textured trail drew %d images with alphas %v, want images and no alpha", n, alphas)
	}

	e.Tint = 0xffffff40
	d := &core.Drawing{}
	e.Draw(d)
	tn, talphas := images(d)
	if tn != n || len(talphas) != n {
		t.Fatalf("tinted textured trail drew %d images with %d alphas, want %d of each", tn, len(talphas), n)
	}
	for _, a := range talphas {
		if !(a <= float32(0x40)/255+1e-3) {
			t.Fatalf("textured segment alpha = %v, want at most the tint's %v", a, float32(0x40)/255)
		}
	}
}

func TestEffectPlayerTintReachesEmittersAndTrails(t *testing.T) {
	frame := sprite.Frame{Name: "p", W: 8, H: 8, Width: 8, Height: 8}
	atlas := &sprite.Atlas{Image: core.ImageSource{URI: "fx.png"}, Frames: map[string]sprite.Frame{"p": frame}}
	cfg := particles.Config{
		Seed:        7,
		FrameNames:  []string{"p"},
		Bursts:      []particles.Burst{{Count: 1}},
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		SpeedMin:    200,
		SpeedMax:    200,
		Trail:       &particles.TrailConfig{Width: 4, MinDistance: 0.1, ColorGradient: particles.ColorCurve{{T: 0, Color: 0xff0000ff}, {T: 1, Color: 0x0000ffff}}},
	}
	p, err := particles.NewEffectPlayer(&particles.Effect{Emitters: []particles.EffectEmitter{{Config: &cfg}}}, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetAtlas(atlas); err != nil {
		t.Fatal(err)
	}
	p.Play(0, 0)
	for range 10 {
		p.Update(time.Second / 60)
	}
	p.Emitters()[0].Tint = 0x808080ff
	p.Tint = 0xffffff40
	d := &core.Drawing{}
	p.Draw(d)
	if got := p.Emitters()[0].Tint; got != 0x808080ff {
		t.Fatalf("emitter Tint after Draw = %#08x, want it restored to 0x808080ff", uint32(got))
	}
	verts, gradients := 0, 0
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawVertices:
			for _, v := range d.MeshVertices(op) {
				verts++
				if v.Color != 0x80808040 {
					t.Fatalf("particle vertex color = %#08x, want 0x80808040", uint32(v.Color))
				}
			}
		case core.DrawFillGradient:
			gradients++
			for _, s := range d.OpGradient(op).Stops {
				if s.Color&0xff > 0x40 || s.Color>>24 > 0x80 {
					t.Fatalf("gradient stop %#08x not multiplied by the combined tint", uint32(s.Color))
				}
			}
		}
	}
	if verts == 0 || gradients == 0 {
		t.Fatalf("drew %d vertices and %d gradients, want both", verts, gradients)
	}

	p.Tint = 0xffffff00
	d = &core.Drawing{}
	p.Draw(d)
	if len(d.Ops) != 0 {
		t.Fatalf("transparent player Tint drew %d ops, want none", len(d.Ops))
	}
}
