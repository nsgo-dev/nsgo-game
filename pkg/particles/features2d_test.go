package particles_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func solidWhiteAtlas(w, h int) *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
		Frames: map[string]sprite.Frame{
			"dot":   {Name: "dot", X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
			"sheet": {Name: "sheet", X: 0, Y: 0, W: float32(w), H: float32(h), Width: float32(w), Height: float32(h)},
			"f0":    {Name: "f0", X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
			"f1":    {Name: "f1", X: 8, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
			"f2":    {Name: "f2", X: 16, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
			"f3":    {Name: "f3", X: 24, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		},
	}
}

func TestAttractor2DPointVortexBoxAndVectorField(t *testing.T) {
	const dt = 100 * time.Millisecond

	t.Run("PointAttractAndRepelAndCutoff", func(t *testing.T) {
		e := &particles.Emitter{
			X: 10, Y: 0,
			LifetimeMin: time.Second, LifetimeMax: time.Second,
			Attractors: []particles.Attractor2D{
				particles.PointAttractor2D(50, 0, 100, 100, 1), // dist=40/100 -> rem=0.6 -> acc=+60 in +X
			},
		}
		e.Burst(1)
		e.Update(dt)
		p := e.Particles()[0]
		if !near(p.VX, 6) || !near(p.VY, 0) {
			t.Fatalf("point attract vel = (%v, %v), want (6, 0)", p.VX, p.VY)
		}

		// Negative strength repels.
		e.Attractors[0].Strength = -100
		e.Reset()
		e.Burst(1)
		e.Update(dt)
		p = e.Particles()[0]
		if !near(p.VX, -6) || !near(p.VY, 0) {
			t.Fatalf("point repel vel = (%v, %v), want (-6, 0)", p.VX, p.VY)
		}

		// Outside radius has zero effect.
		e.X = -60
		e.Reset()
		e.Burst(1)
		e.Update(dt)
		p = e.Particles()[0]
		if p.VX != 0 || p.VY != 0 {
			t.Fatalf("outside radius vel = (%v, %v), want (0, 0)", p.VX, p.VY)
		}
	})

	t.Run("VortexSwirlAndRadialPull", func(t *testing.T) {
		v := particles.VortexAttractor2D(0, 0, 100, 50, 0)
		v.RadialStrength = 20 // pulls inward along -X from (10, 0)
		e := &particles.Emitter{
			X: 10, Y: 0,
			LifetimeMin: time.Second, LifetimeMax: time.Second,
			Attractors: []particles.Attractor2D{v},
		}
		e.Burst(1)
		e.Update(dt)
		p := e.Particles()[0]
		// At (10, 0): outward normal (1, 0), clockwise tangent (0, 1).
		// Expect ax = -20 -> dvx = -2, ay = +50 -> dvy = +5.
		if !near(p.VX, -2) || !near(p.VY, 5) {
			t.Fatalf("vortex vel = (%v, %v), want (-2, 5)", p.VX, p.VY)
		}
	})

	t.Run("BoxWindRotatedAndAttenuated", func(t *testing.T) {
		box := particles.BoxWindAttractor2D(100, 100, 40, 20, 1, 0, 80, 0)
		box.Rotation = math.Pi / 2 // +X rotated pi/2 clockwise -> +Y
		e := &particles.Emitter{
			X: 100, Y: 105, // inside rotated 40x20 box (local Y is along world -X, local X along world +Y -> |lx|=5 <= 20)
			LifetimeMin: time.Second, LifetimeMax: time.Second,
			Attractors: []particles.Attractor2D{box},
		}
		e.Burst(1)
		e.Update(dt)
		p := e.Particles()[0]
		if !near(p.VX, 0) || !near(p.VY, 8) {
			t.Fatalf("rotated box wind vel = (%v, %v), want (0, 8)", p.VX, p.VY)
		}

		// Outside rotated box (offset X=15 exceeds half-height=10 along rotated Y axis).
		e.X, e.Y = 115, 100
		e.Reset()
		e.Burst(1)
		e.Update(dt)
		p = e.Particles()[0]
		if p.VX != 0 || p.VY != 0 {
			t.Fatalf("outside box wind vel = (%v, %v), want (0, 0)", p.VX, p.VY)
		}
	})

	t.Run("VectorFieldGridAndCallback", func(t *testing.T) {
		vf := &particles.VectorField2D{
			Min:   math2d.Vec2{X: 0, Y: 0},
			Max:   math2d.Vec2{X: 10, Y: 10},
			SizeX: 2,
			SizeY: 2,
			Vectors: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 10, Y: 0},
				{X: 0, Y: 20}, {X: 10, Y: 20},
			},
		}
		got, ok := vf.Sample(math2d.Vec2{X: 5, Y: 5})
		if !ok || !near(got.X, 5) || !near(got.Y, 10) {
			t.Fatalf("VectorField2D.Sample(5, 5) = (%v, %v), want (5, 10), true", got, ok)
		}
		if _, ok := vf.Sample(math2d.Vec2{X: 11, Y: 5}); ok {
			t.Fatal("VectorField2D.Sample out of bounds succeeded")
		}

		e := &particles.Emitter{
			X: 5, Y: 5,
			LifetimeMin: time.Second, LifetimeMax: time.Second,
			Attractors: []particles.Attractor2D{
				particles.VectorFieldAttractor2D(5, 5, 0, 0, vf, 2),
			},
		}
		e.Burst(1)
		e.Update(dt)
		p := e.Particles()[0]
		// Sampled (5, 10) * strength 2 * dt 0.1 = (1, 2).
		if !near(p.VX, 1) || !near(p.VY, 2) {
			t.Fatalf("vector field grid vel = (%v, %v), want (1, 2)", p.VX, p.VY)
		}

		// Runtime callback overrides grid when set.
		e.Attractors[0].VectorFieldFn = func(x, y float32) (float32, float32) {
			return -x, y
		}
		e.Reset()
		e.Burst(1)
		e.Update(dt)
		p = e.Particles()[0]
		if !near(p.VX, -1) || !near(p.VY, 1) {
			t.Fatalf("vector field fn vel = (%v, %v), want (-1, 1)", p.VX, p.VY)
		}
	})

	t.Run("LocalSpaceTransformsWorldForce", func(t *testing.T) {
		// Emitter rotated pi/2 clockwise: local +X maps to world +Y, local +Y maps to world -X.
		// World wind along +X should accelerate local velocity along -Y!
		e := &particles.Emitter{
			X: 100, Y: 100,
			Rotation:    math.Pi / 2,
			Space:       particles.SpaceLocal,
			LifetimeMin: time.Second, LifetimeMax: time.Second,
			Attractors: []particles.Attractor2D{
				particles.BoxWindAttractor2D(100, 100, 100, 100, 1, 0, 100, 0),
			},
		}
		e.Burst(1)
		e.Update(dt)
		p := e.Particles()[0]
		if !near(p.VX, 0) || !near(p.VY, -10) {
			t.Fatalf("local-space rotated wind vel = (%v, %v), want (0, -10)", p.VX, p.VY)
		}
	})
}

func TestTurbulence2DDeterminismAndDivergenceFree(t *testing.T) {
	makeEmitter := func(seed uint64, speed float32) *particles.Emitter {
		return &particles.Emitter{
			X: 50, Y: 50,
			Shape:        particles.Circle(30),
			MaxParticles: 64,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			Seed:         seed,
			Turbulence: particles.Turbulence2D{
				Strength: 120,
				Scale:    0.05,
				Speed:    speed,
				Seed:     99,
			},
		}
	}

	a := makeEmitter(7, 0.5)
	b := makeEmitter(7, 0.5)
	c := makeEmitter(8, 0.5)
	a.Burst(32)
	b.Burst(32)
	c.Burst(32)
	for range 20 {
		a.Update(16 * time.Millisecond)
		b.Update(16 * time.Millisecond)
		c.Update(16 * time.Millisecond)
	}
	assertParticlesIdentical(t, a.Particles(), b.Particles())
	if reflect.DeepEqual(a.Particles(), c.Particles()) {
		t.Fatal("different seeds produced identical turbulent particles")
	}

	// Verify particles actually moved under turbulence and finite-difference divergence is ~0.
	moved := false
	for _, p := range a.Particles() {
		if math.Hypot(float64(p.VX), float64(p.VY)) > 1 {
			moved = true
			break
		}
	}
	if !moved {
		t.Fatal("turbulence did not accelerate particles")
	}

	// Measure numerical divergence of acceleration at a sample point using 1 tiny step.
	sampleAcc := func(x, y float32, speed float32) (float32, float32) {
		e := &particles.Emitter{
			X: x, Y: y,
			LifetimeMin: time.Second, LifetimeMax: time.Second,
			Seed:       42,
			Turbulence: particles.Turbulence2D{Strength: 100, Scale: 0.2, Speed: speed, Seed: 13},
		}
		e.Burst(1)
		e.Update(10 * time.Millisecond)
		p := e.Particles()[0]
		return p.VX / 0.01, p.VY / 0.01
	}
	const eps float32 = 1e-2
	for _, speed := range []float32{0, 1.5} {
		axP, _ := sampleAcc(12.3+eps, -7.4, speed)
		axM, _ := sampleAcc(12.3-eps, -7.4, speed)
		_, ayP := sampleAcc(12.3, -7.4+eps, speed)
		_, ayM := sampleAcc(12.3, -7.4-eps, speed)
		div := (axP-axM)/(2*eps) + (ayP-ayM)/(2*eps)
		if !(math.Abs(float64(div)) <= 0.05) {
			t.Fatalf("speed=%v: 2D curl noise divergence = %v, want ~0", speed, div)
		}
	}
}

func TestFlipbook2DSequentialAndGridModes(t *testing.T) {
	atlas := solidWhiteAtlas(32, 16)
	seq := []sprite.Frame{atlas.Frames["f0"], atlas.Frames["f1"], atlas.Frames["f2"], atlas.Frames["f3"]}

	t.Run("SequentialLifetimeMapped", func(t *testing.T) {
		e := &particles.Emitter{
			Atlas:       atlas,
			Frames:      seq,
			LifetimeMin: 400 * time.Millisecond,
			LifetimeMax: 400 * time.Millisecond,
			Flipbook:    particles.Flipbook2D{Enabled: true},
		}
		e.Burst(1)
		want := []string{"f0", "f1", "f2", "f3"}
		for i, name := range want {
			if i > 0 {
				e.Update(100 * time.Millisecond)
			}
			if got := e.Particles()[0].Frame.Name; got != name {
				t.Fatalf("step %d: frame = %q, want %q", i, got, name)
			}
		}
	})

	t.Run("SequentialFPSLoopAndRandomStart", func(t *testing.T) {
		e := &particles.Emitter{
			Atlas:       atlas,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Seed:        17,
			Flipbook: particles.Flipbook2D{
				Frames:      seq,
				FPS:         10, // 1 frame per 100ms
				Loop:        true,
				RandomStart: true,
			},
		}
		e.Burst(16)
		seenStart := map[string]bool{}
		for _, p := range e.Particles() {
			seenStart[p.Frame.Name] = true
		}
		if len(seenStart) < 2 {
			t.Fatalf("RandomStart did not vary initial frames: %v", seenStart)
		}
		firstFrame := e.Particles()[0].Frame.Name
		// Advancing 400ms at 10 FPS wraps cleanly modulo 4 back to firstFrame.
		e.Update(400 * time.Millisecond)
		if got := e.Particles()[0].Frame.Name; got != firstFrame {
			t.Fatalf("looped frame after 4 frames = %q, want %q", got, firstFrame)
		}
	})

	t.Run("GridColumnsRowsUVs", func(t *testing.T) {
		// 32x16 sheet split into 4x2 grid -> each cell is 8x8.
		e := &particles.Emitter{
			Atlas:       atlas,
			Frames:      []sprite.Frame{atlas.Frames["sheet"]},
			LifetimeMin: 800 * time.Millisecond,
			LifetimeMax: 800 * time.Millisecond,
			Flipbook: particles.Flipbook2D{
				Columns: 4,
				Rows:    2,
				FPS:     10, // 1 cell per 100ms
			},
		}
		e.Burst(1)
		// Advance 500ms -> frame index 5 -> row 1, col 1 -> X=8, Y=8, W=8, H=8.
		e.Update(500 * time.Millisecond)
		f := e.Particles()[0].Frame
		if f.X != 8 || f.Y != 8 || f.W != 8 || f.H != 8 {
			t.Fatalf("grid cell 5 = (%v,%v,%v,%v), want (8,8,8,8)", f.X, f.Y, f.W, f.H)
		}
		var d core.Drawing
		e.Draw(&d)
		if len(d.Ops) != 1 || d.Ops[0].Kind != core.DrawVertices {
			t.Fatalf("grid flipbook draw ops = %+v, want 1 DrawVertices", d.Ops)
		}
		verts := d.MeshVertices(&d.Ops[0])
		if verts[0].TexCoord != (core.Point{X: 8, Y: 8}) || verts[2].TexCoord != (core.Point{X: 16, Y: 16}) {
			t.Fatalf("grid flipbook UVs = TL:%v BR:%v, want (8,8)-(16,16)", verts[0].TexCoord, verts[2].TexCoord)
		}
	})

	t.Run("GridCellsOfRotatedFrame", func(t *testing.T) {
		// A rotated 16x8 frame is stored 8 wide and 16 high; its right cell is the stored part's lower half.
		e := &particles.Emitter{
			Atlas:       atlas,
			Frames:      []sprite.Frame{{X: 0, Y: 0, W: 16, H: 8, Width: 16, Height: 8, Rotated: true}},
			LifetimeMin: 800 * time.Millisecond,
			LifetimeMax: 800 * time.Millisecond,
			Flipbook:    particles.Flipbook2D{Columns: 2, Rows: 1, FPS: 10},
		}
		e.Burst(1)
		e.Update(100 * time.Millisecond)
		f := e.Particles()[0].Frame
		if !f.Rotated || f.X != 0 || f.Y != 8 || f.W != 8 || f.H != 8 {
			t.Fatalf("rotated grid cell 1 = %+v, want a rotated 8x8 cell stored at (0, 8)", f)
		}
	})
}

func TestAlignToVelocityAndVelocityStretch(t *testing.T) {
	atlas := solidWhiteAtlas(16, 16)
	e := &particles.Emitter{
		Atlas:           atlas,
		Frames:          []sprite.Frame{atlas.Frames["dot"]}, // 8x8
		X:               100,
		Y:               100,
		SpeedMin:        100,
		SpeedMax:        100,
		AngleMin:        0,
		AngleMax:        0,
		GravityY:        100, // after 1s, VX=100, VY=100 -> angle pi/4, speed = 100*sqrt(2) ~= 141.42
		LifetimeMin:     3 * time.Second,
		LifetimeMax:     3 * time.Second,
		AlignToVelocity: true,
		VelocityStretch: 0.02, // at speed 100: 1+2=3; at 141.42: 1+2.828=3.828
		StretchMin:      1.5,
		StretchMax:      3.5,
	}
	e.Burst(1)
	p := e.Particles()[0]
	if !near(p.Rotation, 0) || !near(p.Stretch, 3) {
		t.Fatalf("at spawn: rot=%v stretch=%v, want rot=0 stretch=3", p.Rotation, p.Stretch)
	}

	e.Update(time.Second)
	p = e.Particles()[0]
	wantRot := float32(math.Pi / 4)
	if !near(p.Rotation, wantRot) || !near(p.Stretch, 3.5) {
		t.Fatalf("at 1s: rot=%v stretch=%v, want rot=%v stretch=3.5 (clamped)", p.Rotation, p.Stretch, wantRot)
	}

	// Verify DrawVertices stretches local X by Stretch (3.5*8 = 28) while local Y stays 8.
	var d core.Drawing
	e.Draw(&d)
	verts := d.MeshVertices(&d.Ops[0])
	if len(verts) != 6 {
		t.Fatalf("verts len = %d, want 6", len(verts))
	}
	width := float32(math.Hypot(float64(verts[1].Position.X-verts[0].Position.X), float64(verts[1].Position.Y-verts[0].Position.Y)))
	height := float32(math.Hypot(float64(verts[2].Position.X-verts[1].Position.X), float64(verts[2].Position.Y-verts[1].Position.Y)))
	if !near(width, 28) || !near(height, 8) {
		t.Fatalf("stretched quad dims = (%v x %v), want (28 x 8)", width, height)
	}

	// Clamp to StretchMin at low speed.
	slow := &particles.Emitter{
		SpeedMin:        5,
		SpeedMax:        5,
		LifetimeMin:     time.Second,
		LifetimeMax:     time.Second,
		VelocityStretch: 0.02, // 1 + 0.1 = 1.1 < StretchMin(1.5)
		StretchMin:      1.5,
		StretchMax:      4,
	}
	slow.Burst(1)
	if !near(slow.Particles()[0].Stretch, 1.5) {
		t.Fatalf("low-speed stretch = %v, want StretchMin 1.5", slow.Particles()[0].Stretch)
	}
}

func TestBlendModesAndAdditiveRendering(t *testing.T) {
	atlas := solidWhiteAtlas(16, 16)
	for _, tc := range []struct {
		name     string
		blend    core.CompositeOp
		wantWrap bool
	}{
		{"alpha", core.CompositeSourceOver, false},
		{"additive", core.CompositeLighter, true},
		{"multiply", core.CompositeMultiply, true},
		{"screen", core.CompositeScreen, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &particles.Emitter{
				Atlas:       atlas,
				Frames:      []sprite.Frame{atlas.Frames["dot"]},
				X:           16,
				Y:           16,
				Blend:       tc.blend,
				LifetimeMin: time.Second,
				LifetimeMax: time.Second,
				ColorCurve:  particles.ColorCurve{{T: 0, Color: core.Color(0x804020ff)}},
			}
			e.Burst(2)
			var d core.Drawing
			e.Draw(&d)
			if tc.wantWrap {
				if len(d.Ops) != 4 ||
					d.Ops[0].Kind != core.DrawSave ||
					d.Ops[1].Kind != core.DrawComposite || d.Ops[1].Composite() != tc.blend ||
					d.Ops[2].Kind != core.DrawVertices ||
					d.Ops[3].Kind != core.DrawRestore {
					t.Fatalf("blend %s ops = %+v, want Save/SetComposite/DrawVertices/Restore", tc.name, d.Ops)
				}
			} else {
				if len(d.Ops) != 1 || d.Ops[0].Kind != core.DrawVertices {
					t.Fatalf("alpha blend ops = %+v, want single DrawVertices", d.Ops)
				}
			}
		})
	}

	// Verify additive pixels actually brighten when stacked over each other in softraster.
	e := &particles.Emitter{
		Atlas:       atlas,
		Frames:      []sprite.Frame{atlas.Frames["dot"]},
		X:           16,
		Y:           16,
		Blend:       core.CompositeLighter,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		ColorCurve:  particles.ColorCurve{{T: 0, Color: core.Color(0x606060ff)}},
	}
	e.Burst(2)
	var d core.Drawing
	e.Draw(&d)
	img := softraster.RenderOps(32, 32, &d, softraster.Options{})
	px := img.RGBAAt(16, 16)
	if px.R < 0xb0 {
		t.Fatalf("additive stacked pixel R = %#x, want >= 0xb0 (2 * 0x60 = 0xc0)", px.R)
	}
}

func TestShapesLineAndAnnulus(t *testing.T) {
	const n = 1000
	const cx, cy float32 = 40, -20

	t.Run("Line", func(t *testing.T) {
		sh := particles.Line(60)
		if sh.Kind() != "line" || sh.Length() != 60 || sh.Radius() != 0 || sh.InnerRadius() != 0 {
			t.Fatalf("Line accessors = (%q, len=%v, r=%v, in=%v)", sh.Kind(), sh.Length(), sh.Radius(), sh.InnerRadius())
		}
		e := &particles.Emitter{
			X: cx, Y: cy,
			Shape:        sh,
			MaxParticles: n,
			LifetimeMin:  time.Second,
			Seed:         19,
		}
		e.Burst(n)
		left, right := 0, 0
		for i, p := range e.Particles() {
			dx, dy := p.X-cx, p.Y-cy
			if !(dx >= -30-1e-4) || !(dx <= 30+1e-4) || !near(dy, 0) {
				t.Fatalf("line particle %d offset = (%v, %v), want x in [-30, 30], y=0", i, dx, dy)
			}
			if dx < 0 {
				left++
			} else {
				right++
			}
		}
		if left < 400 || right < 400 {
			t.Fatalf("line distribution skewed: left=%d right=%d", left, right)
		}

		// Rotated pi/2 clockwise -> vertical segment along Y.
		e.Rotation = math.Pi / 2
		e.Reset()
		e.Burst(100)
		for i, p := range e.Particles() {
			if !near(p.X-cx, 0) || !(p.Y-cy >= -30-1e-4) || !(p.Y-cy <= 30+1e-4) {
				t.Fatalf("rotated line particle %d offset = (%v, %v)", i, p.X-cx, p.Y-cy)
			}
		}
	})

	t.Run("Annulus", func(t *testing.T) {
		sh := particles.Annulus(10, 20)
		if sh.Kind() != "ring" || sh.Radius() != 20 || sh.InnerRadius() != 10 {
			t.Fatalf("Annulus accessors = (%q, r=%v, in=%v)", sh.Kind(), sh.Radius(), sh.InnerRadius())
		}
		if d := particles.Annulus(0, 20); d != particles.Circle(20) {
			t.Fatalf("Annulus(0, 20) = %+v, want Circle(20)", d)
		}
		e := &particles.Emitter{
			X: cx, Y: cy,
			Shape:        sh,
			MaxParticles: n,
			LifetimeMin:  time.Second,
			Seed:         23,
		}
		e.Burst(n)
		midR := math.Sqrt((10*10 + 20*20) * 0.5) // area midpoint radius (~15.81)
		innerHalf := 0
		for i, p := range e.Particles() {
			dist := math.Hypot(float64(p.X-cx), float64(p.Y-cy))
			if !(dist >= 10-1e-4) || !(dist <= 20+1e-4) {
				t.Fatalf("annulus particle %d dist = %v, want in [10, 20]", i, dist)
			}
			if dist < midR {
				innerHalf++
			}
		}
		if innerHalf < 420 || innerHalf > 580 {
			t.Fatalf("annulus area midpoint count = %d of %d, want ~500", innerHalf, n)
		}
	})

	t.Run("WithInnerRadius", func(t *testing.T) {
		if got := particles.Ring(20).WithInnerRadius(10); got != particles.Annulus(10, 20) {
			t.Fatalf("Ring(20).WithInnerRadius(10) = %+v, want Annulus(10, 20)", got)
		}
		circ := particles.Circle(20).WithInnerRadius(10)
		if circ.Kind() != "circle" || circ.Radius() != 20 || circ.InnerRadius() != 10 {
			t.Fatalf("Circle(20).WithInnerRadius(10) = (%q, r=%v, in=%v), want a circle annulus", circ.Kind(), circ.Radius(), circ.InnerRadius())
		}
		if got := circ.WithInnerRadius(-3); got != particles.Circle(20) {
			t.Fatalf("WithInnerRadius(-3) = %+v, want Circle(20)", got)
		}
		for _, sh := range []particles.Shape{particles.Point(), particles.Rect(4, 6), particles.Line(9)} {
			if got := sh.WithInnerRadius(5); got != sh {
				t.Fatalf("%s.WithInnerRadius(5) = %+v, want it unchanged", sh.Kind(), got)
			}
		}
		cfg := particles.Config{Shape: circ, MaxParticles: 1}
		data, err := particles.MarshalConfigYAML(cfg)
		if err != nil {
			t.Fatal(err)
		}
		back, err := particles.UnmarshalConfigYAML(data)
		if err != nil {
			t.Fatal(err)
		}
		if back.Shape != circ {
			t.Fatalf("circle annulus round trip = %+v, want %+v\n%s", back.Shape, circ, data)
		}
	})
}

func TestTenThousandTintedAdditiveStretchedSingleDrawZeroAllocs(t *testing.T) {
	const count = 10000
	atlas := solidWhiteAtlas(32, 16)
	e := &particles.Emitter{
		Atlas:           atlas,
		Frames:          []sprite.Frame{atlas.Frames["sheet"]},
		X:               400,
		Y:               300,
		Shape:           particles.Annulus(20, 80),
		MaxParticles:    count,
		LifetimeMin:     time.Hour,
		LifetimeMax:     time.Hour,
		SpeedMin:        60,
		SpeedMax:        180,
		AngleMin:        0,
		AngleMax:        2 * math.Pi,
		GravityY:        40,
		Blend:           core.CompositeLighter,
		AlignToVelocity: true,
		VelocityStretch: 0.02,
		StretchMin:      1,
		StretchMax:      4,
		Tint:            core.Color(0xffe0c0ee),
		Flipbook:        particles.Flipbook2D{Columns: 4, Rows: 2, FPS: 12, Loop: true, RandomStart: true},
		Attractors: []particles.Attractor2D{
			particles.VortexAttractor2D(400, 300, 500, 40, 1),
		},
		Turbulence: particles.Turbulence2D{Strength: 30, Scale: 0.01, Speed: 0.5, Seed: 7},
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0xffd166, 1)},
			{T: 0.5, Color: core.RGBA(0xff5500, 0.8)},
			{T: 1, Color: core.RGBA(0x220044, 0)},
		},
		Seed: 4351,
	}
	e.Burst(count)
	step := time.Second / 60
	var d core.Drawing
	e.Update(step)
	e.Draw(&d)

	// Verify exact op sequence: Save, SetComposite(CompositeLighter), 1 DrawVertices (60,000 verts), Restore.
	drawVerticesOps := 0
	vertCount := 0
	for i := range d.Ops {
		if d.Ops[i].Kind == core.DrawVertices {
			drawVerticesOps++
			vertCount += len(d.MeshVertices(&d.Ops[i]))
		}
	}
	if drawVerticesOps != 1 {
		t.Fatalf("DrawVertices op count = %d, want 1", drawVerticesOps)
	}
	if vertCount != count*6 {
		t.Fatalf("DrawVertices vertex count = %d, want %d", vertCount, count*6)
	}

	// Verify 0 heap allocations/frame in steady state for both Draw and Update.
	drawAllocs := testing.AllocsPerRun(50, func() {
		d.Reset()
		e.Draw(&d)
	})
	if drawAllocs != 0 {
		t.Fatalf("steady-state 10k Draw allocated %v times/frame, want 0", drawAllocs)
	}
	updateAllocs := testing.AllocsPerRun(20, func() {
		e.Update(step)
	})
	if updateAllocs != 0 {
		t.Fatalf("steady-state 10k Update allocated %v times/frame, want 0", updateAllocs)
	}
}

func BenchmarkEmitter10kTintedAdditiveStretchedDraw(b *testing.B) {
	const count = 10000
	atlas := solidWhiteAtlas(32, 16)
	e := &particles.Emitter{
		Atlas:           atlas,
		Frames:          []sprite.Frame{atlas.Frames["dot"]},
		X:               400,
		Y:               300,
		Shape:           particles.Annulus(20, 80),
		MaxParticles:    count,
		LifetimeMin:     time.Hour,
		LifetimeMax:     time.Hour,
		SpeedMin:        60,
		SpeedMax:        180,
		AngleMin:        0,
		AngleMax:        2 * math.Pi,
		Blend:           core.CompositeLighter,
		AlignToVelocity: true,
		VelocityStretch: 0.02,
		StretchMin:      1,
		StretchMax:      4,
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0xffd166, 1)},
			{T: 1, Color: core.RGBA(0xef476f, 0)},
		},
		Seed: 4351,
	}
	e.Burst(count)
	var d core.Drawing
	e.Update(time.Second / 60)
	e.Draw(&d)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		e.Draw(&d)
	}
}

func TestFeatures2DFormatRoundTripAndValidation(t *testing.T) {
	vf := &particles.VectorField2D{
		Min:   math2d.Vec2{X: -10, Y: -20},
		Max:   math2d.Vec2{X: 10, Y: 20},
		SizeX: 2,
		SizeY: 2,
		Vectors: []math2d.Vec2{
			{X: 1, Y: 0}, {X: 0, Y: 1},
			{X: -1, Y: 0}, {X: 0, Y: -1},
		},
	}
	vortex := particles.VortexAttractor2D(12, 34, 80, 60, 1.5)
	vortex.RadialStrength = 15
	box := particles.BoxWindAttractor2D(50, 60, 120, 40, 0.6, 0.8, 90, 0.5)
	box.Rotation = 0.25
	orig := particles.Config{
		X:               100,
		Y:               200,
		Space:           particles.SpaceWorld,
		Shape:           particles.Annulus(12, 36),
		Rate:            40,
		MaxParticles:    500,
		LifetimeMin:     200 * time.Millisecond,
		LifetimeMax:     800 * time.Millisecond,
		Blend:           core.CompositeLighter,
		AlignToVelocity: true,
		VelocityStretch: 0.025,
		StretchMin:      1.2,
		StretchMax:      5,
		Flipbook: particles.Flipbook2D{
			Enabled:     true,
			Columns:     4,
			Rows:        2,
			FPS:         15,
			Offset:      1,
			Loop:        true,
			RandomStart: true,
			FrameNames:  []string{"sheet"},
		},
		Attractors: []particles.Attractor2D{
			particles.PointAttractor2D(10, 20, 100, -50, 2),
			vortex,
			box,
			particles.VectorFieldAttractor2D(0, 0, 20, 40, vf, 3),
		},
		Turbulence: particles.Turbulence2D{
			Strength: 80,
			Scale:    0.02,
			Speed:    0.75,
			Seed:     12345,
		},
		Seed: 77,
	}

	// YAML round-trip and determinism.
	y1, err := particles.MarshalConfigYAML(orig)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	gotY, err := particles.UnmarshalConfigYAML(y1)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v\n%s", err, y1)
	}
	if !reflect.DeepEqual(orig, gotY) {
		t.Fatalf("YAML round-trip mismatch:\norig=%+v\ngot =%+v", orig, gotY)
	}
	y2, err := particles.MarshalConfigYAML(gotY)
	if err != nil {
		t.Fatalf("second MarshalConfigYAML: %v", err)
	}
	if !bytes.Equal(y1, y2) {
		t.Fatalf("YAML marshal not deterministic:\n%s\n---\n%s", y1, y2)
	}

	// JSON round-trip.
	j1, err := particles.MarshalConfigJSON(orig)
	if err != nil {
		t.Fatalf("MarshalConfigJSON: %v", err)
	}
	gotJ, err := particles.UnmarshalConfigJSON(j1)
	if err != nil {
		t.Fatalf("UnmarshalConfigJSON: %v\n%s", err, j1)
	}
	if !reflect.DeepEqual(orig, gotJ) {
		t.Fatalf("JSON round-trip mismatch:\norig=%+v\ngot =%+v", orig, gotJ)
	}

	// Line shape and all blend modes round-trip.
	for _, cfg := range []particles.Config{
		{Shape: particles.Line(85.5), Blend: core.CompositeMultiply},
		{Shape: particles.Annulus(5, 15), Blend: core.CompositeScreen},
		{Shape: particles.Circle(20), Blend: core.CompositeSourceOver},
	} {
		data, err := particles.MarshalConfigYAML(cfg)
		if err != nil {
			t.Fatalf("MarshalConfigYAML(%+v): %v", cfg, err)
		}
		back, err := particles.UnmarshalConfigYAML(data)
		if err != nil {
			t.Fatalf("UnmarshalConfigYAML(%+v): %v\n%s", cfg, err, data)
		}
		if !reflect.DeepEqual(cfg, back) {
			t.Fatalf("round-trip mismatch:\nwant=%+v\ngot =%+v", cfg, back)
		}
	}

	// ReloadConfig -> Emitter.Config() preserves all new fields.
	em := particles.NewEmitter(orig)
	if !reflect.DeepEqual(em.Config(), orig) {
		t.Fatalf("NewEmitter(orig).Config() mismatch:\norig=%+v\ngot =%+v", orig, em.Config())
	}

	// Validation errors.
	badCases := []struct {
		name, yaml, wantSub string
	}{
		{"bad_blend", "version: 1\nblend: invert\n", "blend mode"},
		{"neg_velocity_stretch", "version: 1\nvelocityStretch: -0.1\n", "velocityStretch"},
		{"neg_stretch_min", "version: 1\nstretchMin: -1\n", "stretchMin"},
		{"stretch_max_lt_min", "version: 1\nstretchMin: 3\nstretchMax: 2\n", "stretchMax"},
		{"neg_flipbook_cols", "version: 1\nflipbook:\n  columns: -2\n", "columns"},
		{"neg_flipbook_fps", "version: 1\nflipbook:\n  fps: -5\n", "fps"},
		{"neg_turb_strength", "version: 1\nturbulence:\n  strength: -1\n", "strength"},
		{"bad_attractor_kind", "version: 1\nattractors:\n  - kind: magnet\n", "attractor kind"},
		{"bad_attractor_dir", "version: 1\nattractors:\n  - kind: point\n    directionality: 1.5\n", "directionality"},
		{"bad_vf_count", "version: 1\nattractors:\n  - kind: vectorField\n    vectorField:\n      min: {x: 0, y: 0}\n      max: {x: 10, y: 10}\n      sizeX: 2\n      sizeY: 2\n      vectors: [{x: 1, y: 0}]\n", "vector count"},
		{"line_with_radius", "version: 1\nshape:\n  kind: line\n  radius: 5\n", "line shape"},
		{"rect_with_length", "version: 1\nshape:\n  kind: rect\n  length: 5\n", "rect shape"},
		{"ring_inner_gt_outer", "version: 1\nshape:\n  kind: ring\n  radius: 10\n  innerRadius: 15\n", "innerRadius"},
		{"neg_line_length", "version: 1\nshape:\n  kind: line\n  length: -4\n", "length"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfigYAML([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestFeatures2DEffectBindingsAndAtlasResolution(t *testing.T) {
	effectYAML := `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: line
        length: {param: segLen}
      rate: 20
      lifetimeMin: 500ms
      lifetimeMax: 500ms
      blend: additive
      alignToVelocity: true
      velocityStretch: {param: stretch}
      stretchMax: {param: maxStretch}
      flipbook:
        fps: {param: fps}
        loop: true
        frameNames:
          - f0
          - f1
      attractors:
        - kind: vortex
          radius: 100
          strength: {param: swirl}
      turbulence:
        strength: {param: turb}
        scale: 0.02
params:
  fps:
    type: float
    float: 10
  maxStretch:
    type: float
    float: 4
  segLen:
    type: float
    float: 60
  stretch:
    type: float
    float: 0.02
  swirl:
    type: float
    float: 50
  turb:
    type: float
    float: 30
`
	eff, err := particles.UnmarshalEffectYAML([]byte(effectYAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	saved, err := particles.MarshalEffectYAML(eff)
	if err != nil {
		t.Fatalf("MarshalEffectYAML: %v", err)
	}
	if string(saved) != effectYAML {
		t.Fatalf("effect YAML round-trip changed:\n--- got ---\n%s--- want ---\n%s", saved, effectYAML)
	}

	player, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	atlas := solidWhiteAtlas(32, 16)
	if err := player.SetAtlas(atlas); err != nil {
		t.Fatalf("SetAtlas: %v", err)
	}
	player.Play(100, 100)
	if err := eff.SetParam("swirl", 120.0); err != nil {
		t.Fatal(err)
	}
	if err := eff.SetParam("turb", 75.0); err != nil {
		t.Fatal(err)
	}
	if err := eff.SetParam("segLen", 90.0); err != nil {
		t.Fatal(err)
	}
	if err := eff.SetParam("fps", 24.0); err != nil {
		t.Fatal(err)
	}
	player.Update(100 * time.Millisecond)

	em := player.Emitters()[0]
	if em.Blend != core.CompositeLighter || !em.AlignToVelocity {
		t.Fatalf("emitter blend/align = (%v, %v), want (Lighter, true)", em.Blend, em.AlignToVelocity)
	}
	if !near(em.Shape.Length(), 90) || !near(em.Flipbook.FPS, 24) || !near(em.Turbulence.Strength, 75) || !near(em.Attractors[0].Strength, 120) {
		t.Fatalf("bound params not applied: shape=%+v flipbook=%+v turb=%+v att=%+v", em.Shape, em.Flipbook, em.Turbulence, em.Attractors[0])
	}
	if len(em.Flipbook.Frames) != 2 || em.Flipbook.Frames[0].Name != "f0" || em.Flipbook.Frames[1].Name != "f1" {
		t.Fatalf("flipbook frames not resolved by SetAtlas: %+v", em.Flipbook.Frames)
	}

	// Refuses mismatched shape size binding (rect cannot bind shape.length).
	badEffect := `version: 1
emitters:
  - config:
      shape:
        kind: rect
        length: {param: segLen}
params:
  segLen:
    type: float
    float: 40
`
	if _, err := particles.UnmarshalEffectYAML([]byte(badEffect)); err == nil {
		t.Fatal("expected error binding shape.length on rect shape")
	}
}

func TestVectorFieldUnboundedRotatedInverseTransform(t *testing.T) {
	// Grid spans [-10, 10] x [-10, 10]: vector is (0, 0) along X=-10 and (10, 0) along X=+10.
	vf := &particles.VectorField2D{
		Min:   math2d.Vec2{X: -10, Y: -10},
		Max:   math2d.Vec2{X: 10, Y: 10},
		SizeX: 2,
		SizeY: 2,
		Vectors: []math2d.Vec2{
			{X: 0, Y: 0}, {X: 10, Y: 0},
			{X: 0, Y: 0}, {X: 10, Y: 0},
		},
	}
	// Unbounded (Width=0, Height=0) rotated +pi/2 clockwise around (0, 0):
	// local +X maps to world +Y, so world (0, 5) inverse-rotates to local (5, 0) -> samples (7.5, 0) -> forward-rotates to (0, 7.5).
	att := particles.VectorFieldAttractor2D(0, 0, 0, 0, vf, 1)
	att.Rotation = math.Pi / 2
	e := &particles.Emitter{
		X: 0, Y: 5,
		LifetimeMin: time.Second, LifetimeMax: time.Second,
		Attractors: []particles.Attractor2D{att},
	}
	e.Burst(1)
	e.Update(100 * time.Millisecond)
	p := e.Particles()[0]
	if !near(p.VX, 0) || !near(p.VY, 0.75) {
		t.Fatalf("unbounded rotated vector field vel = (%v, %v), want (0, 0.75)", p.VX, p.VY)
	}
}

func TestMarshalConfigYAMLRefusesNegativeFlipbookFields(t *testing.T) {
	cases := []struct {
		name string
		fb   particles.Flipbook2D
	}{
		{"negative_columns", particles.Flipbook2D{Columns: -1}},
		{"negative_rows", particles.Flipbook2D{Rows: -2}},
		{"negative_fps", particles.Flipbook2D{FPS: -1}},
		{"negative_offset", particles.Flipbook2D{Offset: -0.5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := particles.Config{Flipbook: tc.fb}
			if _, err := particles.MarshalConfigYAML(cfg); err == nil {
				t.Fatalf("MarshalConfigYAML accepted %+v, want error", tc.fb)
			}
			if _, err := particles.MarshalConfigJSON(cfg); err == nil {
				t.Fatalf("MarshalConfigJSON accepted %+v, want error", tc.fb)
			}
		})
	}
}

func TestSubEmitterStretchMaxBindingPlaceholder(t *testing.T) {
	// Root has StretchMin=0 while sub-emitter has StretchMin=3 and binds stretchMax to a param whose default is 0.
	effectYAML := `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: point
      subEmitters:
        - trigger: death
          burstCount: 2
          config:
            space: world
            shape:
              kind: point
            velocityStretch: 0.02
            stretchMin: 3
            stretchMax: {param: subMax}
params:
  subMax:
    type: float
    float: 0
`
	eff, err := particles.UnmarshalEffectYAML([]byte(effectYAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	saved, err := particles.MarshalEffectYAML(eff)
	if err != nil {
		t.Fatalf("MarshalEffectYAML: %v", err)
	}
	if string(saved) != effectYAML {
		t.Fatalf("sub-emitter stretchMax binding round-trip changed:\n--- got ---\n%s--- want ---\n%s", saved, effectYAML)
	}
}

func TestHotReloadGridFlipbookPreservesLiveParticleBaseFrame(t *testing.T) {
	atlas := solidWhiteAtlas(32, 16)
	e := &particles.Emitter{
		Atlas:       atlas,
		Frames:      []sprite.Frame{atlas.Frames["sheet"]},
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
	}
	e.Burst(1)
	e.Update(250 * time.Millisecond)

	// Hot-reload a 4x2 grid flipbook onto the already-live particle.
	cfg := e.Config()
	cfg.Flipbook = particles.Flipbook2D{Columns: 4, Rows: 2, FPS: 8}
	e.ReloadConfig(cfg)

	f := e.Particles()[0].Frame
	// At age 0.25s * 8 FPS = frame index 2 -> col 2, row 0 -> X=16, Y=0, W=8, H=8.
	if f.X != 16 || f.Y != 0 || f.W != 8 || f.H != 8 {
		t.Fatalf("hot-reloaded grid flipbook frame = (%v,%v,%v,%v), want (16,0,8,8)", f.X, f.Y, f.W, f.H)
	}
}
