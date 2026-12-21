package particles_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestShape3DEmitModes(t *testing.T) {
	const count = 2000

	t.Run("sphere_shell", func(t *testing.T) {
		const r = float32(3.5)
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(r).Shell(),
			MaxParticles: count,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Seed:         101,
		})
		e.Burst(count)
		if e.Count() != count {
			t.Fatalf("Count = %d, want %d", e.Count(), count)
		}
		for i := range count {
			dist := e.Particle(i).Position.Len()
			if math.Abs(float64(dist-r)) > 1e-3 {
				t.Fatalf("particle %d distance = %v, want %v", i, dist, r)
			}
		}
	})

	t.Run("sphere_thickness_0_2", func(t *testing.T) {
		const r = float32(5)
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(r).Thickness(0.2),
			MaxParticles: count,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Seed:         102,
		})
		e.Burst(count)
		minD, maxD := float32(math.MaxFloat32), float32(0)
		for i := range count {
			d := e.Particle(i).Position.Len()
			if d < 0.8*r-1e-3 || d > r+1e-3 {
				t.Fatalf("particle %d distance = %v, want in [%v, %v]", i, d, 0.8*r, r)
			}
			minD = min(minD, d)
			maxD = max(maxD, d)
		}
		if minD > 0.85*r || maxD < 0.95*r {
			t.Fatalf("thickness shell spread too narrow: min=%v max=%v", minD, maxD)
		}
	})

	t.Run("sphere_thickness_0_is_shell", func(t *testing.T) {
		const r = float32(2.5)
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(r).Thickness(0),
			MaxParticles: 256,
			Seed:         103,
		})
		e.Burst(256)
		for i := range e.Count() {
			if d := e.Particle(i).Position.Len(); math.Abs(float64(d-r)) > 1e-3 {
				t.Fatalf("Thickness(0) particle %d distance = %v, want %v", i, d, r)
			}
		}
	})

	t.Run("hemisphere_shell_and_thickness", func(t *testing.T) {
		const r = float32(4)
		eShell := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Hemisphere(r).Shell(),
			MaxParticles: 500,
			Seed:         104,
		})
		eShell.Burst(500)
		for i := range eShell.Count() {
			p := eShell.Particle(i).Position
			if p.Y < -1e-4 {
				t.Fatalf("hemisphere shell particle %d below equator: %v", i, p)
			}
			if math.Abs(float64(p.Len()-r)) > 1e-3 {
				t.Fatalf("hemisphere shell particle %d distance = %v, want %v", i, p.Len(), r)
			}
		}

		eThick := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Hemisphere(r).Thickness(0.2),
			MaxParticles: 500,
			Seed:         105,
		})
		eThick.Burst(500)
		for i := range eThick.Count() {
			p := eThick.Particle(i).Position
			d := p.Len()
			if p.Y < -1e-4 || d < 0.8*r-1e-3 || d > r+1e-3 {
				t.Fatalf("hemisphere thickness particle %d out of bounds: pos=%v dist=%v", i, p, d)
			}
		}
	})

	t.Run("box_surface", func(t *testing.T) {
		const w, h, d = float32(6), float32(4), float32(2)
		hx, hy, hz := w*0.5, h*0.5, d*0.5
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Box(w, h, d).EmitSurface(),
			MaxParticles: count,
			Seed:         106,
		})
		e.Burst(count)
		var faces [6]int
		for i := range count {
			p := e.Particle(i).Position
			ax, ay, az := float32(math.Abs(float64(p.X))), float32(math.Abs(float64(p.Y))), float32(math.Abs(float64(p.Z)))
			if ax > hx+1e-4 || ay > hy+1e-4 || az > hz+1e-4 {
				t.Fatalf("box surface particle %d outside box: %v", i, p)
			}
			onX := math.Abs(float64(ax-hx)) < 1e-4
			onY := math.Abs(float64(ay-hy)) < 1e-4
			onZ := math.Abs(float64(az-hz)) < 1e-4
			if !onX && !onY && !onZ {
				t.Fatalf("box surface particle %d not on any face: %v", i, p)
			}
			switch {
			case onX && p.X > 0:
				faces[0]++
			case onX && p.X < 0:
				faces[1]++
			case onY && p.Y > 0:
				faces[2]++
			case onY && p.Y < 0:
				faces[3]++
			case onZ && p.Z > 0:
				faces[4]++
			case onZ && p.Z < 0:
				faces[5]++
			}
		}
		for f, n := range faces {
			if n == 0 {
				t.Fatalf("box surface face %d received 0 particles", f)
			}
		}
	})

	t.Run("box_edges", func(t *testing.T) {
		const w, h, d = float32(8), float32(4), float32(2)
		hx, hy, hz := w*0.5, h*0.5, d*0.5
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Box(w, h, d).Edges(),
			MaxParticles: count,
			Seed:         107,
		})
		e.Burst(count)
		var axisHits [3]int
		for i := range count {
			p := e.Particle(i).Position
			ax, ay, az := float32(math.Abs(float64(p.X))), float32(math.Abs(float64(p.Y))), float32(math.Abs(float64(p.Z)))
			if ax > hx+1e-4 || ay > hy+1e-4 || az > hz+1e-4 {
				t.Fatalf("box edge particle %d outside box: %v", i, p)
			}
			onX := math.Abs(float64(ax-hx)) < 1e-4
			onY := math.Abs(float64(ay-hy)) < 1e-4
			onZ := math.Abs(float64(az-hz)) < 1e-4
			onCount := 0
			if onX {
				onCount++
			}
			if onY {
				onCount++
			}
			if onZ {
				onCount++
			}
			if onCount < 2 {
				t.Fatalf("box edge particle %d not on an edge: %v", i, p)
			}
			if !onX {
				axisHits[0]++
			} else if !onY {
				axisHits[1]++
			} else if !onZ {
				axisHits[2]++
			}
		}
		for ax, n := range axisHits {
			if n == 0 {
				t.Fatalf("box edges axis %d received 0 particles", ax)
			}
		}
	})

	t.Run("cone_base_volume_surface_with_length", func(t *testing.T) {
		const r0 = float32(1.0)
		const halfAngle = float32(math.Pi / 6) // 30 deg
		const length = float32(4.0)
		tanA := math.Tan(float64(halfAngle))

		// Base
		eBase := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Cone(r0, halfAngle).Length(length).Base(),
			MaxParticles: 500,
			Seed:         108,
		})
		eBase.Burst(500)
		for i := range eBase.Count() {
			p := eBase.Particle(i).Position
			if math.Abs(float64(p.Y)) > 1e-4 {
				t.Fatalf("cone base particle %d y=%v, want 0", i, p.Y)
			}
			if hr := math.Hypot(float64(p.X), float64(p.Z)); hr > float64(r0)+1e-3 {
				t.Fatalf("cone base particle %d radial=%v > %v", i, hr, r0)
			}
		}

		// Volume
		eVol := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Cone(r0, halfAngle).Length(length).Volume(),
			MaxParticles: 1000,
			Seed:         109,
		})
		eVol.Burst(1000)
		maxY := float32(0)
		for i := range eVol.Count() {
			p := eVol.Particle(i).Position
			if p.Y < -1e-4 || p.Y > length+1e-4 {
				t.Fatalf("cone volume particle %d y=%v out of [0, %v]", i, p.Y, length)
			}
			maxR := float64(r0) + float64(p.Y)*tanA
			if hr := math.Hypot(float64(p.X), float64(p.Z)); hr > maxR+1e-3 {
				t.Fatalf("cone volume particle %d radial=%v > maxR=%v at y=%v", i, hr, maxR, p.Y)
			}
			maxY = max(maxY, p.Y)
		}
		if maxY < length*0.85 {
			t.Fatalf("cone volume particles did not span length: maxY=%v", maxY)
		}

		// Surface
		eSurf := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Cone(r0, halfAngle).Length(length).EmitSurface(),
			MaxParticles: 1000,
			Seed:         110,
		})
		eSurf.Burst(1000)
		for i := range eSurf.Count() {
			p := eSurf.Particle(i).Position
			if p.Y < -1e-4 || p.Y > length+1e-4 {
				t.Fatalf("cone surface particle %d y=%v out of [0, %v]", i, p.Y, length)
			}
			wantR := float64(r0) + float64(p.Y)*tanA
			if hr := math.Hypot(float64(p.X), float64(p.Z)); math.Abs(hr-wantR) > 1e-3 {
				t.Fatalf("cone surface particle %d radial=%v, want %v at y=%v", i, hr, wantR, p.Y)
			}
		}
	})
}

func TestShape2DRectOutline(t *testing.T) {
	const w, h = float32(100), float32(10)
	hw, hh := w*0.5, h*0.5
	const count = 4000
	e := &particles.Emitter{
		Shape:        particles.Rect(w, h).Outline(),
		MaxParticles: count,
		Seed:         201,
	}
	e.Burst(count)
	horiz, vert := 0, 0
	for i, p := range e.Particles() {
		ax, ay := float32(math.Abs(float64(p.X))), float32(math.Abs(float64(p.Y)))
		if ax > hw+1e-3 || ay > hh+1e-3 {
			t.Fatalf("rect outline particle %d outside rect: (%v, %v)", i, p.X, p.Y)
		}
		onHoriz := math.Abs(float64(ay-hh)) < 1e-3
		onVert := math.Abs(float64(ax-hw)) < 1e-3
		if !onHoriz && !onVert {
			t.Fatalf("rect outline particle %d in interior: (%v, %v)", i, p.X, p.Y)
		}
		if onHoriz {
			horiz++
		} else {
			vert++
		}
	}
	// Edge length ratio is 100:10 = 10:1 -> horiz should be ~10x vert.
	ratio := float64(horiz) / float64(max(1, vert))
	if ratio < 7 || ratio > 14 {
		t.Fatalf("rect outline edge weighting ratio = %.2f (horiz=%d, vert=%d), want ~10", ratio, horiz, vert)
	}
}

func TestArcLimits2DAnd3D(t *testing.T) {
	const quarter = float32(math.Pi / 2)
	const count = 1000

	shapes2D := []struct {
		name string
		sh   particles.Shape
	}{
		{"circle", particles.Circle(40).Arc(quarter)},
		{"ring", particles.Ring(40).Arc(quarter)},
		{"annulus", particles.Annulus(15, 40).Arc(quarter)},
	}
	for _, tc := range shapes2D {
		t.Run("2d_"+tc.name, func(t *testing.T) {
			e := &particles.Emitter{
				Shape:        tc.sh,
				MaxParticles: count,
				Seed:         301,
			}
			e.Burst(count)
			for i, p := range e.Particles() {
				if p.X < -1e-3 || p.Y < -1e-3 {
					t.Fatalf("2D %s Arc(pi/2) particle %d outside first quadrant: (%v, %v)", tc.name, i, p.X, p.Y)
				}
				ang := math.Atan2(float64(p.Y), float64(p.X))
				if ang < -1e-3 || ang > math.Pi/2+1e-3 {
					t.Fatalf("2D %s Arc(pi/2) particle %d angle %v outside [0, pi/2]", tc.name, i, ang)
				}
			}
		})
	}

	shapes3D := []struct {
		name string
		sh   particles.Shape3D
	}{
		{"sphere", particles.Sphere(5).Arc(quarter)},
		{"sphere_shell", particles.Sphere(5).Shell().Arc(quarter)},
		{"hemisphere", particles.Hemisphere(5).Arc(quarter)},
		{"cone_base", particles.Cone(5, 0.4).Arc(quarter)},
		{"cone_volume", particles.Cone(5, 0.4).Length(3).Volume().Arc(quarter)},
		{"cone_surface", particles.Cone(5, 0.4).Length(3).EmitSurface().Arc(quarter)},
		{"ring", particles.Ring3D(5).Arc(quarter)},
	}
	for _, tc := range shapes3D {
		t.Run("3d_"+tc.name, func(t *testing.T) {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				Shape:        tc.sh,
				MaxParticles: count,
				Seed:         302,
			})
			e.Burst(count)
			for i := range e.Count() {
				p := e.Particle(i).Position
				if p.X < -1e-3 || p.Z < -1e-3 {
					t.Fatalf("3D %s Arc(pi/2) particle %d outside [0, pi/2] sector: %v", tc.name, i, p)
				}
				ang := math.Atan2(float64(p.Z), float64(p.X))
				if ang < -1e-3 || ang > math.Pi/2+1e-3 {
					t.Fatalf("3D %s Arc(pi/2) particle %d azimuth %v outside [0, pi/2]", tc.name, i, ang)
				}
			}
		})
	}
}

func TestShapeTransforms2DAnd3D(t *testing.T) {
	t.Run("2d_transform_preserves_emitter_direction", func(t *testing.T) {
		sh := particles.Rect(20, 4).
			WithScale(math2d.Vec2{X: 2, Y: 1}).     // becomes 40 x 4
			WithRotation(float32(math.Pi / 2)).     // rotated 90° -> 4 x 40
			WithOffset(math2d.Vec2{X: 100, Y: -50}) // centered at (100, -50)

		e := &particles.Emitter{
			Shape:        sh,
			SpeedMin:     60,
			SpeedMax:     60,
			AngleMin:     0,
			AngleMax:     0,
			MaxParticles: 500,
			Seed:         401,
		}
		e.Burst(500)
		var minX, maxX, minY, maxY float32 = math.MaxFloat32, -math.MaxFloat32, math.MaxFloat32, -math.MaxFloat32
		for i, p := range e.Particles() {
			if p.X < 98-1e-3 || p.X > 102+1e-3 || p.Y < -70-1e-3 || p.Y > -30+1e-3 {
				t.Fatalf("particle %d pos (%v, %v) outside transformed rect [98..102]x[-70..-30]", i, p.X, p.Y)
			}
			// Emitter direction (AngleMin=AngleMax=0) must be unchanged (+X).
			if math.Abs(float64(p.VX-60)) > 1e-3 || math.Abs(float64(p.VY)) > 1e-3 {
				t.Fatalf("particle %d vel (%v, %v) changed by shape transform, want (60, 0)", i, p.VX, p.VY)
			}
			minX, maxX = min(minX, p.X), max(maxX, p.X)
			minY, maxY = min(minY, p.Y), max(maxY, p.Y)
		}
		if maxY-minY < 30 || maxX-minX > 4.1 {
			t.Fatalf("transformed rect extents wrong: dx=%v dy=%v", maxX-minX, maxY-minY)
		}
	})

	t.Run("3d_transform_preserves_emitter_direction", func(t *testing.T) {
		sh := particles.Box(20, 2, 2).
			WithScale(math3d.Vec3{X: 2, Y: 1, Z: 1}).                           // becomes 40 x 2 x 2
			WithRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)). // rotated 90° around Y -> 2 x 2 x 40
			WithOffset(math3d.Vec3{X: 10, Y: 20, Z: 30})

		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Direction:    math3d.Vec3Up(),
			Shape:        sh,
			SpeedMin:     10,
			SpeedMax:     10,
			MaxParticles: 500,
			Seed:         402,
		})
		e.Burst(500)
		var minZ, maxZ float32 = math.MaxFloat32, -math.MaxFloat32
		for i := range e.Count() {
			p := e.Particle(i)
			if p.Position.X < 9-1e-3 || p.Position.X > 11+1e-3 ||
				p.Position.Y < 19-1e-3 || p.Position.Y > 21+1e-3 ||
				p.Position.Z < 10-1e-3 || p.Position.Z > 50+1e-3 {
				t.Fatalf("particle %d pos %v outside transformed box", i, p.Position)
			}
			// Emitter Direction (+Y) must be unchanged.
			if math.Abs(float64(p.Velocity.X)) > 1e-3 || math.Abs(float64(p.Velocity.Y-10)) > 1e-3 || math.Abs(float64(p.Velocity.Z)) > 1e-3 {
				t.Fatalf("particle %d vel %v changed by shape transform, want (0, 10, 0)", i, p.Velocity)
			}
			minZ, maxZ = min(minZ, p.Position.Z), max(maxZ, p.Position.Z)
		}
		if maxZ-minZ < 30 {
			t.Fatalf("transformed box Z extent = %v, want ~40", maxZ-minZ)
		}
	})

	t.Run("offset_does_not_skew_radial_or_normal_directions", func(t *testing.T) {
		off2D := math2d.Vec2{X: 500, Y: 0}
		e2 := &particles.Emitter{
			Shape:        particles.Ring(20).WithOffset(off2D),
			AngleMode:    particles.AngleModeRadial,
			SpeedMin:     100,
			SpeedMax:     100,
			MaxParticles: 128,
			Seed:         403,
		}
		e2.Burst(128)
		for i, p := range e2.Particles() {
			rx, ry := p.X-off2D.X, p.Y-off2D.Y
			dot := rx*p.VX + ry*p.VY
			mag := float32(math.Hypot(float64(rx), float64(ry)) * math.Hypot(float64(p.VX), float64(p.VY)))
			if dot/mag < 0.999 {
				t.Fatalf("2D offset ring particle %d vel (%v,%v) not parallel to ring radial (%v,%v)", i, p.VX, p.VY, rx, ry)
			}
		}

		off3D := math3d.Vec3{X: 100, Y: 0, Z: 0}
		e3 := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Sphere(2).Shell().WithOffset(off3D),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  128,
			Seed:          404,
		})
		e3.Burst(128)
		for i := range e3.Count() {
			p := e3.Particle(i)
			rel := p.Position.Sub(off3D)
			cos := rel.Dot(p.Velocity) / (rel.Len() * p.Velocity.Len())
			if cos < 0.999 {
				t.Fatalf("3D offset sphere particle %d vel %v not parallel to sphere radial %v (cos=%v)", i, p.Velocity, rel, cos)
			}
		}
	})
}

func TestDirectionModes2DAnd3D(t *testing.T) {
	t.Run("2d_ring_radial_repro", func(t *testing.T) {
		e := &particles.Emitter{
			Shape:        particles.Ring(50),
			AngleMode:    particles.AngleModeRadial,
			SpeedMin:     100,
			SpeedMax:     100,
			MaxParticles: 64,
			Seed:         1,
		}
		e.Burst(64)
		for i, p := range e.Particles() {
			dot := p.X*p.VX + p.Y*p.VY
			mag := float32(math.Hypot(float64(p.X), float64(p.Y)) * math.Hypot(float64(p.VX), float64(p.VY)))
			if dot/mag < 0.9999 {
				t.Fatalf("particle %d velocity (%v,%v) not parallel to spawn pos (%v,%v)", i, p.VX, p.VY, p.X, p.Y)
			}
		}

		// With AngleMin=AngleMax=pi/2, velocities should be perpendicular (clockwise tangent).
		eTan := &particles.Emitter{
			Shape:        particles.Ring(50),
			AngleMode:    particles.AngleModeRadial,
			AngleMin:     float32(math.Pi / 2),
			AngleMax:     float32(math.Pi / 2),
			SpeedMin:     100,
			SpeedMax:     100,
			MaxParticles: 32,
			Seed:         1,
		}
		eTan.Burst(32)
		for i, p := range eTan.Particles() {
			dot := p.X*p.VX + p.Y*p.VY
			if math.Abs(float64(dot)) > 1e-1 {
				t.Fatalf("radial+pi/2 particle %d not perpendicular to position: dot=%v", i, dot)
			}
		}
	})

	t.Run("3d_sphere_shape_normal_repro", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Sphere(1),
			Direction:     math3d.Vec3Up(),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  64,
			Seed:          1,
		})
		e.Burst(64)
		for i := range e.Count() {
			p := e.Particle(i)
			if p.Position.LenSq() > 1e-8 && p.Position.Dot(p.Velocity) <= 0 {
				t.Fatalf("particle %d pos=%v vel=%v dot=%v <= 0", i, p.Position, p.Velocity, p.Position.Dot(p.Velocity))
			}
		}
	})

	t.Run("3d_box_surface_and_ring_shape_normal", func(t *testing.T) {
		eBox := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Box(4, 4, 4).EmitSurface(),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      10,
			SpeedMax:      10,
			MaxParticles:  128,
			Seed:          2,
		})
		eBox.Burst(128)
		for i := range eBox.Count() {
			p := eBox.Particle(i)
			if p.Position.Dot(p.Velocity) <= 0 {
				t.Fatalf("box face particle %d pos=%v vel=%v not outward", i, p.Position, p.Velocity)
			}
			// Face normal velocity has exactly one axis of magnitude 10.
			ax := math.Abs(float64(p.Velocity.X))
			ay := math.Abs(float64(p.Velocity.Y))
			az := math.Abs(float64(p.Velocity.Z))
			if !(math.Abs(ax-10) < 1e-3 && ay < 1e-3 && az < 1e-3) &&
				!(math.Abs(ay-10) < 1e-3 && ax < 1e-3 && az < 1e-3) &&
				!(math.Abs(az-10) < 1e-3 && ax < 1e-3 && ay < 1e-3) {
				t.Fatalf("box face particle %d vel %v is not a cardinal face normal", i, p.Velocity)
			}
		}

		eRing := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Ring3D(3),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      6,
			SpeedMax:      6,
			MaxParticles:  64,
			Seed:          3,
		})
		eRing.Burst(64)
		for i := range eRing.Count() {
			p := eRing.Particle(i)
			cos := p.Position.Dot(p.Velocity) / (p.Position.Len() * p.Velocity.Len())
			if cos < 0.9999 {
				t.Fatalf("ring3d particle %d vel %v not parallel to pos %v (cos=%v)", i, p.Velocity, p.Position, cos)
			}
		}
	})

	t.Run("3d_spherize_and_randomize_direction", func(t *testing.T) {
		// Spherize == 1 with DirectionModeFixed makes sphere emit radially outward.
		eSph := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(2).Shell(),
			Direction:    math3d.Vec3Up(),
			Spherize:     1,
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 128,
			Seed:         4,
		})
		eSph.Burst(128)
		for i := range eSph.Count() {
			p := eSph.Particle(i)
			cos := p.Position.Dot(p.Velocity) / (p.Position.Len() * p.Velocity.Len())
			if cos < 0.999 {
				t.Fatalf("Spherize=1 particle %d not radial: cos=%v", i, cos)
			}
		}

		// Spherize == 0.5 blends between +Y and radial.
		eMid := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(2).Shell(),
			Direction:    math3d.Vec3Up(),
			Spherize:     0.5,
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 128,
			Seed:         4,
		})
		eMid.Burst(128)
		for i := range eMid.Count() {
			p := eMid.Particle(i)
			// Average of +Y and any unit vector has Y >= 0.
			if p.Velocity.Y < -1e-3 {
				t.Fatalf("Spherize=0.5 with +Y direction gave negative Y velocity: %v", p.Velocity)
			}
		}

		// RandomizeDirection == 1 produces particles in both +Y and -Y hemispheres.
		eRand := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:              particles.Point3D(),
			Direction:          math3d.Vec3Up(),
			RandomizeDirection: 1,
			SpeedMin:           5,
			SpeedMax:           5,
			MaxParticles:       256,
			Seed:               5,
		})
		eRand.Burst(256)
		posY, negY := 0, 0
		for i := range eRand.Count() {
			v := eRand.Particle(i).Velocity
			if math.Abs(float64(v.Len()-5)) > 1e-3 {
				t.Fatalf("RandomizeDirection=1 speed=%v, want 5", v.Len())
			}
			if v.Y > 0 {
				posY++
			} else if v.Y < 0 {
				negY++
			}
		}
		if posY == 0 || negY == 0 {
			t.Fatalf("RandomizeDirection=1 not isotropic: posY=%d negY=%d", posY, negY)
		}
	})

	t.Run("3d_spherize_zero_bit_exact_with_default", func(t *testing.T) {
		for _, sh := range []particles.Shape3D{
			particles.Sphere(2),
			particles.Hemisphere(2),
			particles.Box(2, 3, 4),
			particles.Cone(1, 0.5),
			particles.Ring3D(2),
		} {
			a := particles.NewEmitter3D(particles.Emitter3DConfig{
				Shape:        sh,
				Direction:    math3d.Vec3{X: 0.3, Y: 1, Z: -0.2},
				Spread:       0.3,
				SpeedMin:     2,
				SpeedMax:     8,
				MaxParticles: 64,
				Seed:         999,
			})
			b := particles.NewEmitter3D(particles.Emitter3DConfig{
				Shape:              sh,
				Direction:          math3d.Vec3{X: 0.3, Y: 1, Z: -0.2},
				DirectionMode:      particles.DirectionModeFixed,
				Spherize:           0,
				RandomizeDirection: 0,
				Spread:             0.3,
				SpeedMin:           2,
				SpeedMax:           8,
				MaxParticles:       64,
				Seed:               999,
			})
			a.Burst(64)
			b.Burst(64)
			for i := range 64 {
				pa, pb := a.Particle(i), b.Particle(i)
				if math.Float32bits(pa.Position.X) != math.Float32bits(pb.Position.X) ||
					math.Float32bits(pa.Position.Y) != math.Float32bits(pb.Position.Y) ||
					math.Float32bits(pa.Position.Z) != math.Float32bits(pb.Position.Z) ||
					math.Float32bits(pa.Velocity.X) != math.Float32bits(pb.Velocity.X) ||
					math.Float32bits(pa.Velocity.Y) != math.Float32bits(pb.Velocity.Y) ||
					math.Float32bits(pa.Velocity.Z) != math.Float32bits(pb.Velocity.Z) {
					t.Fatalf("shape %s particle %d differed bit-wise: a=%+v b=%+v", sh, i, pa, pb)
				}
			}
		}
	})
}

func makeTestMaskImage() *image.NRGBA {
	// 9x9 image:
	// - background (0..8, 0..8): alpha 0
	// - pixel (0, 0): alpha 100 (~0.39, below 0.5 threshold)
	// - solid 5x5 square at [2..6] x [2..6]: alpha 255
	//   - 25 opaque pixels total
	//   - 16 boundary pixels (outline), 9 interior pixels [3..5] x [3..5]
	img := image.NewNRGBA(image.Rect(0, 0, 9, 9))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 100})
	for y := 2; y <= 6; y++ {
		for x := 2; x <= 6; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	return img
}

func TestShape2DPointsAndImageMask(t *testing.T) {
	t.Run("2d_points_and_normals", func(t *testing.T) {
		pts := []math2d.Vec2{{X: -10, Y: 0}, {X: 10, Y: 5}, {X: 0, Y: -20}}
		norms := []math2d.Vec2{{X: -1, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 0}}
		e := &particles.Emitter{
			Shape:        particles.PointsWithNormals(pts, norms),
			AngleMode:    particles.AngleModeRadial,
			SpeedMin:     50,
			SpeedMax:     50,
			MaxParticles: 300,
			Seed:         501,
		}
		e.Burst(300)
		hits := make([]int, len(pts))
		for i, p := range e.Particles() {
			matched := -1
			for idx, pt := range pts {
				if p.X == pt.X && p.Y == pt.Y {
					matched = idx
					break
				}
			}
			if matched < 0 {
				t.Fatalf("particle %d spawned at unlisted position (%v, %v)", i, p.X, p.Y)
			}
			hits[matched]++
			wantVX := norms[matched].X * 50
			wantVY := norms[matched].Y * 50
			if math.Abs(float64(p.VX-wantVX)) > 1e-2 || math.Abs(float64(p.VY-wantVY)) > 1e-2 {
				t.Fatalf("particle %d vel (%v,%v) != normal*50 (%v,%v)", i, p.VX, p.VY, wantVX, wantVY)
			}
		}
		for idx, n := range hits {
			if n == 0 {
				t.Fatalf("point %d never sampled", idx)
			}
		}
	})

	t.Run("2d_image_mask_opaque_and_outline", func(t *testing.T) {
		img := makeTestMaskImage()

		mask := particles.ImageMask(img, 0.5)
		if len(mask.MaskPoints()) != 25 {
			t.Fatalf("ImageMask opaque point count = %d, want 25", len(mask.MaskPoints()))
		}
		e := &particles.Emitter{Shape: mask, MaxParticles: 1000, Seed: 502}
		e.Burst(1000)
		for i, p := range e.Particles() {
			px := int(math.Floor(float64(p.X) + 4.5))
			py := int(math.Floor(float64(p.Y) + 4.5))
			if px < 2 || px > 6 || py < 2 || py > 6 {
				t.Fatalf("opaque mask particle %d landed on pixel (%d, %d) outside opaque square [2..6]x[2..6]", i, px, py)
			}
		}

		// Lower threshold (0.3) includes the alpha=100 pixel at (0, 0).
		lowThresh := particles.ImageMask(img, 0.3)
		if len(lowThresh.MaskPoints()) != 26 {
			t.Fatalf("ImageMask(0.3) point count = %d, want 26", len(lowThresh.MaskPoints()))
		}

		// Outline mode (both ImageMaskOutline and ImageMask(...).Outline()) must keep only the 16 boundary pixels.
		for _, tc := range []struct {
			name string
			sh   particles.Shape
		}{
			{"ImageMaskOutline", particles.ImageMaskOutline(img, 0.5)},
			{"ImageMask.Outline", particles.ImageMask(img, 0.5).Outline()},
		} {
			if len(tc.sh.MaskPoints()) != 16 {
				t.Fatalf("%s point count = %d, want 16", tc.name, len(tc.sh.MaskPoints()))
			}
			eo := &particles.Emitter{Shape: tc.sh, MaxParticles: 500, Seed: 503}
			eo.Burst(500)
			for i, p := range eo.Particles() {
				px := int(math.Floor(float64(p.X) + 4.5))
				py := int(math.Floor(float64(p.Y) + 4.5))
				onBorder := (px == 2 || px == 6 || py == 2 || py == 6) && px >= 2 && px <= 6 && py >= 2 && py <= 6
				if !onBorder {
					t.Fatalf("%s particle %d landed on non-boundary pixel (%d, %d)", tc.name, i, px, py)
				}
			}
		}
	})

	t.Run("2d_image_mask_from_fs_png_jpeg_and_config_load", func(t *testing.T) {
		img := makeTestMaskImage()
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		var jpgBuf bytes.Buffer
		if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
			t.Fatalf("jpeg.Encode: %v", err)
		}

		memFS := fstest.MapFS{
			"sprites/box.png": {Data: pngBuf.Bytes()},
			"sprites/box.jpg": {Data: jpgBuf.Bytes()},
			"fx/mask.yaml":    {Data: []byte("version: 1\nshape:\n  kind: image\n  path: sprites/box.png\n  alphaThreshold: 0.5\n  outline: true\n")},
			"fx/missing.yaml": {Data: []byte("version: 1\nshape:\n  kind: image\n  path: sprites/nope.png\n")},
		}

		shPNG, err := particles.ImageMaskFromFS(memFS, "sprites/box.png", 0.5, true)
		if err != nil {
			t.Fatalf("ImageMaskFromFS(png): %v", err)
		}
		if len(shPNG.MaskPoints()) != 16 || shPNG.ImagePath() != "sprites/box.png" || !shPNG.IsOutline() {
			t.Fatalf("unexpected PNG shape: pts=%d path=%q outline=%v", len(shPNG.MaskPoints()), shPNG.ImagePath(), shPNG.IsOutline())
		}

		// JPEG is opaque everywhere, so a 9x9 JPEG has 81 opaque pixels.
		shJPG, err := particles.ImageMaskFromFS(memFS, "sprites/box.jpg", 0.5, false)
		if err != nil {
			t.Fatalf("ImageMaskFromFS(jpg): %v", err)
		}
		if len(shJPG.MaskPoints()) != 81 {
			t.Fatalf("JPEG mask point count = %d, want 81", len(shJPG.MaskPoints()))
		}

		// LoadConfigFS resolves and bakes image masks automatically.
		cfg, err := particles.LoadConfigFS(memFS, "fx/mask.yaml")
		if err != nil {
			t.Fatalf("LoadConfigFS(fx/mask.yaml): %v", err)
		}
		if len(cfg.Shape.MaskPoints()) != 16 {
			t.Fatalf("LoadConfigFS baked points = %d, want 16", len(cfg.Shape.MaskPoints()))
		}

		// LoadConfigFS rejects missing images with shape.path field path.
		_, err = particles.LoadConfigFS(memFS, "fx/missing.yaml")
		if err == nil {
			t.Fatal("LoadConfigFS accepted missing image")
		}
		le, ok := loaderr.As(err)
		if !ok || le.Field != "shape.path" {
			t.Fatalf("missing image err = %v (field=%q), want field shape.path", err, fieldOf(le))
		}

		// LoadConfigFile resolves image relative to YAML file's directory.
		dir := t.TempDir()
		if err := particles.SaveConfigFile(filepath.Join(dir, "em.yaml"), particles.Config{
			Shape: particles.ImageShape("box.png", 0.5, false, nil),
		}); err != nil {
			t.Fatalf("SaveConfigFile: %v", err)
		}
		if _, err := particles.LoadConfigFile(filepath.Join(dir, "em.yaml")); err == nil {
			t.Fatal("LoadConfigFile accepted missing box.png")
		}
		// Now write box.png alongside em.yaml and reload.
		if err := writeTestFile(filepath.Join(dir, "box.png"), pngBuf.Bytes()); err != nil {
			t.Fatalf("write box.png: %v", err)
		}
		loaded, err := particles.LoadConfigFile(filepath.Join(dir, "em.yaml"))
		if err != nil {
			t.Fatalf("LoadConfigFile with box.png: %v", err)
		}
		if len(loaded.Shape.MaskPoints()) != 25 {
			t.Fatalf("LoadConfigFile baked points = %d, want 25", len(loaded.Shape.MaskPoints()))
		}
	})
}

func TestNewShapeFieldsFormatRoundTripAndValidation(t *testing.T) {
	t.Run("2d_yaml_and_json_round_trip", func(t *testing.T) {
		configs := []struct {
			name string
			cfg  particles.Config
		}{
			{
				name: "ring_arc_transform_radial",
				cfg: particles.Config{
					Shape: particles.Ring(32).
						Arc(float32(math.Pi / 2)).
						WithOffset(math2d.Vec2{X: 12, Y: -8}).
						WithRotation(0.75).
						WithScale(math2d.Vec2{X: 1.5, Y: 0.75}),
					AngleMin:  -0.2,
					AngleMax:  0.2,
					AngleMode: particles.AngleModeRadial,
					SpeedMin:  40,
					SpeedMax:  80,
					Seed:      11,
				},
			},
			{
				name: "circle_full_arc_2pi",
				cfg: particles.Config{
					Shape: particles.Circle(16).Arc(float32(2 * math.Pi)),
				},
			},
			{
				name: "rect_outline",
				cfg: particles.Config{
					Shape: particles.Rect(40, 20).Outline().WithOffset(math2d.Vec2{X: 5, Y: -3}),
				},
			},
			{
				name: "points_with_normals",
				cfg: particles.Config{
					Shape: particles.PointsWithNormals(
						[]math2d.Vec2{{X: 1, Y: 2}, {X: -3, Y: 4}},
						[]math2d.Vec2{{X: 1, Y: 0}, {X: 0, Y: 1}},
					).WithScale(math2d.Vec2{X: 2, Y: 2}),
					AngleMode: particles.AngleModeRadial,
				},
			},
			{
				name: "image_shape",
				cfg: particles.Config{
					Shape: particles.ImageShape("sprites/logo.png", 0.4, true, nil).
						WithOffset(math2d.Vec2{X: 4, Y: 6}).
						WithRotation(0.25),
				},
			},
		}

		for _, tc := range configs {
			t.Run(tc.name, func(t *testing.T) {
				y1, err := particles.MarshalConfigYAML(tc.cfg)
				if err != nil {
					t.Fatalf("MarshalConfigYAML: %v", err)
				}
				gotY, err := particles.UnmarshalConfigYAML(y1)
				if err != nil {
					t.Fatalf("UnmarshalConfigYAML: %v\n%s", err, y1)
				}
				if !reflect.DeepEqual(gotY, tc.cfg) {
					t.Fatalf("YAML round-trip mismatch:\ngot:  %+v\nwant: %+v\nyaml:\n%s", gotY, tc.cfg, y1)
				}
				y2, err := particles.MarshalConfigYAML(gotY)
				if err != nil {
					t.Fatalf("second MarshalConfigYAML: %v", err)
				}
				if !bytes.Equal(y1, y2) {
					t.Fatalf("YAML not deterministic:\n%s\n---\n%s", y1, y2)
				}

				j1, err := particles.MarshalConfigJSON(tc.cfg)
				if err != nil {
					t.Fatalf("MarshalConfigJSON: %v", err)
				}
				gotJ, err := particles.UnmarshalConfigJSON(j1)
				if err != nil {
					t.Fatalf("UnmarshalConfigJSON: %v\n%s", err, j1)
				}
				if !reflect.DeepEqual(gotJ, tc.cfg) {
					t.Fatalf("JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", gotJ, tc.cfg)
				}
			})
		}
	})

	t.Run("3d_yaml_and_json_round_trip", func(t *testing.T) {
		configs := []struct {
			name string
			cfg  particles.Emitter3DConfig
		}{
			{
				name: "sphere_shell_arc_transform_direction",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Sphere(3).
						Shell().
						Arc(float32(math.Pi)).
						WithOffset(math3d.Vec3{X: 1, Y: 2, Z: 3}).
						WithRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.5)).
						WithScale(math3d.Vec3{X: 2, Y: 1, Z: 0.5}),
					DirectionMode:      particles.DirectionModeShapeNormal,
					Spherize:           0.4,
					RandomizeDirection: 0.25,
					Seed:               21,
				},
			},
			{
				name: "sphere_thickness_zero_explicit",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Sphere(2).Thickness(0),
				},
			},
			{
				name: "hemisphere_thickness_partial",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Hemisphere(4).Thickness(0.25).Arc(float32(2 * math.Pi)),
				},
			},
			{
				name: "box_surface_and_edges",
				cfg: particles.Emitter3DConfig{
					Shape:         particles.Box(2, 3, 4).EmitSurface(),
					DirectionMode: particles.DirectionModeShapeNormal,
				},
			},
			{
				name: "box_edges",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Box(2, 3, 4).Edges(),
				},
			},
			{
				name: "cone_length_volume_arc",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Cone(1.5, 0.5).Length(6).Volume().Arc(float32(math.Pi / 2)),
				},
			},
			{
				name: "cone_surface",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Cone(1.5, 0.5).Length(4).EmitSurface(),
				},
			},
			{
				name: "ring_arc",
				cfg: particles.Emitter3DConfig{
					Shape: particles.Ring3D(2.5).Arc(1.2),
				},
			},
		}

		for _, tc := range configs {
			t.Run(tc.name, func(t *testing.T) {
				y1, err := particles.MarshalConfig3DYAML(tc.cfg)
				if err != nil {
					t.Fatalf("MarshalConfig3DYAML: %v", err)
				}
				gotY, err := particles.UnmarshalConfig3DYAML(y1)
				if err != nil {
					t.Fatalf("UnmarshalConfig3DYAML: %v\n%s", err, y1)
				}
				if !reflect.DeepEqual(gotY, tc.cfg) {
					t.Fatalf("3D YAML round-trip mismatch:\ngot:  %+v\nwant: %+v\nyaml:\n%s", gotY, tc.cfg, y1)
				}
				y2, err := particles.MarshalConfig3DYAML(gotY)
				if err != nil {
					t.Fatalf("second MarshalConfig3DYAML: %v", err)
				}
				if !bytes.Equal(y1, y2) {
					t.Fatalf("3D YAML not deterministic:\n%s\n---\n%s", y1, y2)
				}

				j1, err := particles.MarshalConfig3DJSON(tc.cfg)
				if err != nil {
					t.Fatalf("MarshalConfig3DJSON: %v", err)
				}
				gotJ, err := particles.UnmarshalConfig3DJSON(j1)
				if err != nil {
					t.Fatalf("UnmarshalConfig3DJSON: %v\n%s", err, j1)
				}
				if !reflect.DeepEqual(gotJ, tc.cfg) {
					t.Fatalf("3D JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", gotJ, tc.cfg)
				}
			})
		}
	})

	t.Run("2d_validation_rejections_with_field_paths", func(t *testing.T) {
		cases := []struct {
			name      string
			yaml      string
			wantField string
		}{
			{"bad_angle_mode", "version: 1\nangleMode: spiral\n", "angleMode"},
			{"arc_zero", "version: 1\nshape:\n  kind: circle\n  radius: 10\n  arc: 0\n", "shape.arc"},
			{"arc_negative", "version: 1\nshape:\n  kind: ring\n  radius: 10\n  arc: -1\n", "shape.arc"},
			{"arc_over_2pi", "version: 1\nshape:\n  kind: circle\n  radius: 10\n  arc: 7\n", "shape.arc"},
			{"arc_on_rect", "version: 1\nshape:\n  kind: rect\n  width: 10\n  height: 10\n  arc: 1\n", "shape.arc"},
			{"bad_emit_from", "version: 1\nshape:\n  kind: rect\n  width: 10\n  height: 10\n  emitFrom: shell\n", "shape.emitFrom"},
			{"emit_from_on_circle", "version: 1\nshape:\n  kind: circle\n  radius: 10\n  emitFrom: outline\n", "shape.emitFrom"},
			{"empty_points", "version: 1\nshape:\n  kind: points\n", "shape.points"},
			{"points_mismatched_normals", "version: 1\nshape:\n  kind: points\n  points: [{x: 1, y: 2}]\n  normals: [{x: 1}, {x: 2}]\n", "shape.normals"},
			{"points_nan", "version: 1\nshape:\n  kind: points\n  points: [{x: .nan, y: 0}]\n", "shape.points[0]"},
			{"image_missing_path", "version: 1\nshape:\n  kind: image\n", "shape.path"},
			{"image_path_traversal", "version: 1\nshape:\n  kind: image\n  path: ../secret.png\n", "shape.path"},
			{"image_abs_path", "version: 1\nshape:\n  kind: image\n  path: /etc/passwd\n", "shape.path"},
			{"image_backslash_path", "version: 1\nshape:\n  kind: image\n  path: sprites\\\\box.png\n", "shape.path"},
			{"image_alpha_negative", "version: 1\nshape:\n  kind: image\n  path: sprites/box.png\n  alphaThreshold: -0.1\n", "shape.alphaThreshold"},
			{"image_alpha_gt_1", "version: 1\nshape:\n  kind: image\n  path: sprites/box.png\n  alphaThreshold: 1.5\n", "shape.alphaThreshold"},
			{"offset_nan", "version: 1\nshape:\n  kind: circle\n  radius: 5\n  offset: {x: .nan, y: 0}\n", "shape.offset"},
			{"rotation_inf", "version: 1\nshape:\n  kind: circle\n  radius: 5\n  rotation: .inf\n", "shape.rotation"},
			{"scale_nan", "version: 1\nshape:\n  kind: circle\n  radius: 5\n  scale: {x: 1, y: .nan}\n", "shape.scale"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := particles.UnmarshalConfigYAML([]byte(tc.yaml))
				if err == nil {
					t.Fatalf("UnmarshalConfigYAML(%s) succeeded, want error at %s", tc.name, tc.wantField)
				}
				le, ok := loaderr.As(err)
				if !ok || le.Field != tc.wantField {
					t.Fatalf("err = %v (field=%q), want field %q", err, fieldOf(le), tc.wantField)
				}
			})
		}
	})

	t.Run("3d_validation_rejections_with_field_paths", func(t *testing.T) {
		cases := []struct {
			name      string
			yaml      string
			wantField string
		}{
			{"bad_direction_mode", "version: 1\ndirectionMode: outward\n", "directionMode"},
			{"spherize_negative", "version: 1\nspherize: -0.1\n", "spherize"},
			{"spherize_gt_1", "version: 1\nspherize: 1.2\n", "spherize"},
			{"randomize_negative", "version: 1\nrandomizeDirection: -0.1\n", "randomizeDirection"},
			{"randomize_gt_1", "version: 1\nrandomizeDirection: 1.5\n", "randomizeDirection"},
			{"negative_thickness", "version: 1\nshape:\n  kind: sphere\n  radius: 2\n  thickness: -0.1\n", "shape.thickness"},
			{"thickness_gt_1", "version: 1\nshape:\n  kind: sphere\n  radius: 2\n  thickness: 1.1\n", "shape.thickness"},
			{"thickness_on_box", "version: 1\nshape:\n  kind: box\n  width: 2\n  thickness: 0.5\n", "shape.thickness"},
			{"shell_with_positive_thickness", "version: 1\nshape:\n  kind: sphere\n  radius: 2\n  emitFrom: shell\n  thickness: 0.5\n", "shape.thickness"},
			{"arc_zero", "version: 1\nshape:\n  kind: sphere\n  radius: 2\n  arc: 0\n", "shape.arc"},
			{"arc_negative", "version: 1\nshape:\n  kind: cone\n  radius: 2\n  arc: -0.5\n", "shape.arc"},
			{"arc_over_2pi", "version: 1\nshape:\n  kind: ring\n  radius: 2\n  arc: 6.5\n", "shape.arc"},
			{"arc_on_box", "version: 1\nshape:\n  kind: box\n  width: 2\n  arc: 1\n", "shape.arc"},
			{"unknown_emit_from", "version: 1\nshape:\n  kind: box\n  width: 2\n  emitFrom: outline\n", "shape.emitFrom"},
			{"edges_on_sphere", "version: 1\nshape:\n  kind: sphere\n  radius: 2\n  emitFrom: edges\n", "shape.emitFrom"},
			{"negative_cone_length", "version: 1\nshape:\n  kind: cone\n  radius: 1\n  length: -2\n", "shape.length"},
			{"offset_nan", "version: 1\nshape:\n  kind: sphere\n  radius: 1\n  offset: {x: .nan}\n", "shape.offset"},
			{"rotation_inf", "version: 1\nshape:\n  kind: sphere\n  radius: 1\n  rotation: {w: .inf}\n", "shape.rotation"},
			{"scale_nan", "version: 1\nshape:\n  kind: sphere\n  radius: 1\n  scale: {y: .nan}\n", "shape.scale"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml))
				if err == nil {
					t.Fatalf("UnmarshalConfig3DYAML(%s) succeeded, want error at %s", tc.name, tc.wantField)
				}
				le, ok := loaderr.As(err)
				if !ok || le.Field != tc.wantField {
					t.Fatalf("err = %v (field=%q), want field %q", err, fieldOf(le), tc.wantField)
				}
			})
		}
	})

	t.Run("effect_bindings_for_new_fields_round_trip", func(t *testing.T) {
		effYAML := `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: ring
        radius: 20
        arc: {param: arc}
        rotation: {param: rot}
      angleMode: radial
emitters3d:
  - config:
      space: world
      directionMode: shapeNormal
      spherize: {param: sph}
      randomizeDirection: {param: rnd}
      shape:
        kind: sphere
        radius: 3
        thickness: {param: th}
        arc: {param: arc}
params:
  arc:
    type: float
    float: 1.5
  rot:
    type: float
    float: 0.5
  sph:
    type: float
    float: 0.3
  rnd:
    type: float
    float: 0.2
  th:
    type: float
    float: 0.4
`
		eff, err := particles.UnmarshalEffectYAML([]byte(effYAML))
		if err != nil {
			t.Fatalf("UnmarshalEffectYAML: %v", err)
		}
		out, err := particles.MarshalEffectYAML(eff)
		if err != nil {
			t.Fatalf("MarshalEffectYAML: %v", err)
		}
		back, err := particles.UnmarshalEffectYAML(out)
		if err != nil {
			t.Fatalf("re-UnmarshalEffectYAML: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(eff, back) {
			t.Fatalf("effect binding round-trip mismatch")
		}
		// Binding arc on a rect shape must be refused.
		badBind := "version: 1\nemitters:\n  - config:\n      shape:\n        kind: rect\n        width: 10\n        arc: {param: arc}\nparams:\n  arc:\n    type: float\n    float: 1\n"
		if _, err := particles.UnmarshalEffectYAML([]byte(badBind)); err == nil || !strings.Contains(err.Error(), "arc") {
			t.Fatalf("expected error for arc binding on rect, got %v", err)
		}
	})
}

func writeTestFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

func TestGPUEmitter3DSupportsNewShapeAndDirectionModes(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation: particles.SimulationGPU,
		Shape: particles.Sphere(3).
			Thickness(0.25).
			Arc(float32(math.Pi / 2)).
			WithOffset(math3d.Vec3{X: 2, Y: 1, Z: -1}).
			WithRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.4)).
			WithScale(math3d.Vec3{X: 1.5, Y: 1, Z: 1}),
		DirectionMode:      particles.DirectionModeShapeNormal,
		Spherize:           0.5,
		RandomizeDirection: 0.1,
		Blend:              particles.BlendAdditive,
		MaxParticles:       32,
		LifetimeMin:        time.Second,
		LifetimeMax:        time.Second,
		SpeedMin:           4,
		SpeedMax:           4,
		Seed:               77,
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	if err := particles.ValidateGPUConfig3D(sr.Device(), cfg); err != nil {
		t.Fatalf("ValidateGPUConfig3D: %v", err)
	}
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{Label: "new-shapes"})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer func() { _ = g.Close() }()

	cpu := particles.NewEmitter3D(cfg)
	g.Burst(16)
	cpu.Burst(16)
	g.Step(50 * time.Millisecond)
	cpu.Step(50 * time.Millisecond)

	camRight := math3d.Vec3Right()
	camUp := math3d.Vec3Up()
	simulateOnce(t, sr, g, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g), cpu.AppendInstances(nil, camRight, camUp))
}
