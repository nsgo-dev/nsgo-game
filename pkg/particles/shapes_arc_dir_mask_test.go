package particles_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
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
			if !(math.Abs(float64(dist-r)) <= 1e-3) {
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
			if !(d >= 0.8*r-1e-3) || !(d <= r+1e-3) {
				t.Fatalf("particle %d distance = %v, want in [%v, %v]", i, d, 0.8*r, r)
			}
			minD = min(minD, d)
			maxD = max(maxD, d)
		}
		if !(minD <= 0.85*r) || !(maxD >= 0.95*r) {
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
			if d := e.Particle(i).Position.Len(); !(math.Abs(float64(d-r)) <= 1e-3) {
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
			if !(p.Y >= -1e-4) {
				t.Fatalf("hemisphere shell particle %d below equator: %v", i, p)
			}
			if !(math.Abs(float64(p.Len()-r)) <= 1e-3) {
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
			if !(p.Y >= -1e-4) || !(d >= 0.8*r-1e-3) || !(d <= r+1e-3) {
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
			if !(ax <= hx+1e-4) || !(ay <= hy+1e-4) || !(az <= hz+1e-4) {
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
			if !(ax <= hx+1e-4) || !(ay <= hy+1e-4) || !(az <= hz+1e-4) {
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
			if !(math.Abs(float64(p.Y)) <= 1e-4) {
				t.Fatalf("cone base particle %d y=%v, want 0", i, p.Y)
			}
			if hr := math.Hypot(float64(p.X), float64(p.Z)); !(hr <= float64(r0)+1e-3) {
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
			if !(p.Y >= -1e-4) || !(p.Y <= length+1e-4) {
				t.Fatalf("cone volume particle %d y=%v out of [0, %v]", i, p.Y, length)
			}
			maxR := float64(r0) + float64(p.Y)*tanA
			if hr := math.Hypot(float64(p.X), float64(p.Z)); !(hr <= maxR+1e-3) {
				t.Fatalf("cone volume particle %d radial=%v > maxR=%v at y=%v", i, hr, maxR, p.Y)
			}
			maxY = max(maxY, p.Y)
		}
		if !(maxY >= length*0.85) {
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
			if !(p.Y >= -1e-4) || !(p.Y <= length+1e-4) {
				t.Fatalf("cone surface particle %d y=%v out of [0, %v]", i, p.Y, length)
			}
			wantR := float64(r0) + float64(p.Y)*tanA
			if hr := math.Hypot(float64(p.X), float64(p.Z)); !(math.Abs(hr-wantR) <= 1e-3) {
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
		if !(ax <= hw+1e-3) || !(ay <= hh+1e-3) {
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
	if !(ratio >= 7) || !(ratio <= 14) {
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
				if !(p.X >= -1e-3) || !(p.Y >= -1e-3) {
					t.Fatalf("2D %s Arc(pi/2) particle %d outside first quadrant: (%v, %v)", tc.name, i, p.X, p.Y)
				}
				ang := math.Atan2(float64(p.Y), float64(p.X))
				if !(ang >= -1e-3) || !(ang <= math.Pi/2+1e-3) {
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
				if !(p.X >= -1e-3) || !(p.Z >= -1e-3) {
					t.Fatalf("3D %s Arc(pi/2) particle %d outside [0, pi/2] sector: %v", tc.name, i, p)
				}
				ang := math.Atan2(float64(p.Z), float64(p.X))
				if !(ang >= -1e-3) || !(ang <= math.Pi/2+1e-3) {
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
			if !(p.X >= 98-1e-3) || !(p.X <= 102+1e-3) || !(p.Y >= -70-1e-3) || !(p.Y <= -30+1e-3) {
				t.Fatalf("particle %d pos (%v, %v) outside transformed rect [98..102]x[-70..-30]", i, p.X, p.Y)
			}
			// Emitter direction (AngleMin=AngleMax=0) must be unchanged (+X).
			if !(math.Abs(float64(p.VX-60)) <= 1e-3) || !(math.Abs(float64(p.VY)) <= 1e-3) {
				t.Fatalf("particle %d vel (%v, %v) changed by shape transform, want (60, 0)", i, p.VX, p.VY)
			}
			minX, maxX = min(minX, p.X), max(maxX, p.X)
			minY, maxY = min(minY, p.Y), max(maxY, p.Y)
		}
		if !(maxY-minY >= 30) || !(maxX-minX <= 4.1) {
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
			if !(p.Position.X >= 9-1e-3) || !(p.Position.X <= 11+1e-3) ||
				!(p.Position.Y >= 19-1e-3) || !(p.Position.Y <= 21+1e-3) ||
				!(p.Position.Z >= 10-1e-3) || !(p.Position.Z <= 50+1e-3) {
				t.Fatalf("particle %d pos %v outside transformed box", i, p.Position)
			}
			// Emitter Direction (+Y) must be unchanged.
			if !(math.Abs(float64(p.Velocity.X)) <= 1e-3) || !(math.Abs(float64(p.Velocity.Y-10)) <= 1e-3) || !(math.Abs(float64(p.Velocity.Z)) <= 1e-3) {
				t.Fatalf("particle %d vel %v changed by shape transform, want (0, 10, 0)", i, p.Velocity)
			}
			minZ, maxZ = min(minZ, p.Position.Z), max(maxZ, p.Position.Z)
		}
		if !(maxZ-minZ >= 30) {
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
			if !(dot/mag >= 0.999) {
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
			if !(cos >= 0.999) {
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
			if !(dot/mag >= 0.9999) {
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
			if !(math.Abs(float64(dot)) <= 1e-1) {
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
			if !(p.Position.LenSq() <= 1e-8) && !(p.Position.Dot(p.Velocity) > 0) {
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
			if !(p.Position.Dot(p.Velocity) > 0) {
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
			if !(cos >= 0.9999) {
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
			if !(cos >= 0.999) {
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
			if !(p.Velocity.Y >= -1e-3) {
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
			if !(math.Abs(float64(v.Len()-5)) <= 1e-3) {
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
			if !(math.Abs(float64(p.VX-wantVX)) <= 1e-2) || !(math.Abs(float64(p.VY-wantVY)) <= 1e-2) {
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

func makeMinimalLosslessWebP(w, h uint32, r, g, b, a uint8) []byte {
	var bits []byte
	var cur byte
	var bitPos uint
	writeBits := func(v uint32, n uint) {
		for i := range n {
			if (v>>i)&1 != 0 {
				cur |= 1 << bitPos
			}
			bitPos++
			if bitPos == 8 {
				bits = append(bits, cur)
				cur = 0
				bitPos = 0
			}
		}
	}
	writeBits(0x2f, 8) // VP8L signature
	writeBits(w-1, 14) // width - 1
	writeBits(h-1, 14) // height - 1
	writeBits(1, 1)    // alpha_is_used
	writeBits(0, 3)    // version 0
	writeBits(0, 1)    // no transforms
	writeBits(0, 1)    // no color cache
	writeBits(0, 1)    // no meta-Huffman
	writeSingleSym := func(sym uint32) {
		writeBits(1, 1) // simple code
		writeBits(0, 1) // 1 symbol
		writeBits(1, 1) // 8-bit symbol
		writeBits(sym, 8)
	}
	writeSingleSym(uint32(g)) // green
	writeSingleSym(uint32(r)) // red
	writeSingleSym(uint32(b)) // blue
	writeSingleSym(uint32(a)) // alpha
	writeSingleSym(0)         // distance
	if bitPos > 0 {
		bits = append(bits, cur)
	}
	chunkSize := uint32(len(bits))
	payload := append([]byte(nil), bits...)
	if len(payload)%2 == 1 {
		payload = append(payload, 0)
	}
	riffSize := uint32(4 + 8 + len(payload))
	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, riffSize)
	out.WriteString("WEBP")
	out.WriteString("VP8L")
	_ = binary.Write(&out, binary.LittleEndian, chunkSize)
	out.Write(payload)
	return out.Bytes()
}

type oversizedTestFS struct {
	name string
	size int64
}

func (f oversizedTestFS) Open(name string) (fs.File, error) {
	if name != f.name {
		return nil, fs.ErrNotExist
	}
	return &oversizedTestFile{name: name, remaining: f.size, total: f.size}, nil
}

type oversizedTestFile struct {
	name      string
	remaining int64
	total     int64
}

func (f *oversizedTestFile) Stat() (fs.FileInfo, error) {
	return oversizedTestFileInfo{f.name, f.total}, nil
}
func (f *oversizedTestFile) Close() error { return nil }
func (f *oversizedTestFile) Read(p []byte) (int, error) {
	if f.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > f.remaining {
		n = f.remaining
	}
	clear(p[:n])
	f.remaining -= n
	return int(n), nil
}

type oversizedTestFileInfo struct {
	name string
	size int64
}

func (fi oversizedTestFileInfo) Name() string       { return fi.name }
func (fi oversizedTestFileInfo) Size() int64        { return fi.size }
func (fi oversizedTestFileInfo) Mode() fs.FileMode  { return 0o444 }
func (fi oversizedTestFileInfo) ModTime() time.Time { return time.Time{} }
func (fi oversizedTestFileInfo) IsDir() bool        { return false }
func (fi oversizedTestFileInfo) Sys() any           { return nil }

func TestNonUniformScaleNormals(t *testing.T) {
	t.Run("3d_mesh_diagonal_triangle_inverse_transpose", func(t *testing.T) {
		// Slanted triangle with vertices (1,0,0), (0,1,0), (0,0,1); outward normal (1,1,1)/sqrt(3).
		mesh := particles.NewMeshSurface3D(
			[]math3d.Vec3{{X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: 1}},
			[]uint32{0, 1, 2},
		)
		scale := math3d.Vec3{X: 10, Y: 1, Z: 1}
		e1 := math3d.Vec3{X: -10, Y: 1, Z: 0} // scaled (B - A)
		e2 := math3d.Vec3{X: -10, Y: 0, Z: 1} // scaled (C - A)
		centroid := math3d.Vec3{X: 10.0 / 3.0, Y: 1.0 / 3.0, Z: 1.0 / 3.0}

		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.MeshSurface(mesh).WithScale(scale),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  64,
			Seed:          701,
		})
		e.Burst(64)
		for i := range e.Count() {
			v := e.Particle(i).Velocity
			vLen := v.Len()
			if !(math.Abs(float64(vLen-5)) <= 1e-3) {
				t.Fatalf("particle %d speed = %v, want 5", i, vLen)
			}
			vn := v.Scale(1 / vLen)
			if !(math.Abs(float64(vn.Dot(e1))) <= 1e-3) || !(math.Abs(float64(vn.Dot(e2))) <= 1e-3) {
				t.Fatalf("scaled mesh normal %v not perpendicular to scaled edges e1=%v e2=%v (dots=%v, %v)", vn, e1, e2, vn.Dot(e1), vn.Dot(e2))
			}
			if !(vn.Dot(centroid) > 0) {
				t.Fatalf("scaled mesh normal %v points inward (dot centroid=%v)", vn, vn.Dot(centroid))
			}
		}

		// Negative scale (reflection): outward normal must remain perpendicular and point outward.
		negScale := math3d.Vec3{X: -10, Y: 1, Z: 1}
		negE1 := math3d.Vec3{X: 10, Y: 1, Z: 0}
		negE2 := math3d.Vec3{X: 10, Y: 0, Z: 1}
		negCentroid := math3d.Vec3{X: -10.0 / 3.0, Y: 1.0 / 3.0, Z: 1.0 / 3.0}
		eNeg := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.MeshSurface(mesh).WithScale(negScale),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  32,
			Seed:          702,
		})
		eNeg.Burst(32)
		for i := range eNeg.Count() {
			vn := eNeg.Particle(i).Velocity.Norm()
			if !(math.Abs(float64(vn.Dot(negE1))) <= 1e-3) || !(math.Abs(float64(vn.Dot(negE2))) <= 1e-3) {
				t.Fatalf("reflected mesh normal %v not perpendicular to reflected edges", vn)
			}
			if !(vn.Dot(negCentroid) > 0) {
				t.Fatalf("reflected mesh normal %v flipped inward (dot=%v)", vn, vn.Dot(negCentroid))
			}
		}

		// Single zero scale component collapses surface onto X=0 plane: normal is (+1, 0, 0), no NaN.
		eZero := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.MeshSurface(mesh).WithScale(math3d.Vec3{X: 0, Y: 2, Z: 3}),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  16,
			Seed:          703,
		})
		eZero.Burst(16)
		for i := range eZero.Count() {
			v := eZero.Particle(i).Velocity
			if !v.IsFinite() || !(math.Abs(float64(v.X-5)) <= 1e-3) || !(math.Abs(float64(v.Y)) <= 1e-3) || !(math.Abs(float64(v.Z)) <= 1e-3) {
				t.Fatalf("collapsed-X normal vel = %v, want (5, 0, 0)", v)
			}
		}

		// Two zero scale components: normal is degenerate, falls back cleanly to emitter Direction.
		eTwoZero := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.MeshSurface(mesh).WithScale(math3d.Vec3{X: 0, Y: 0, Z: 3}),
			Direction:     math3d.Vec3Up(),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  16,
			Seed:          704,
		})
		eTwoZero.Burst(16)
		for i := range eTwoZero.Count() {
			v := eTwoZero.Particle(i).Velocity
			if !v.IsFinite() || !(math.Abs(float64(v.Y-5)) <= 1e-3) {
				t.Fatalf("double-collapsed normal vel = %v, want fallback +Y (0, 5, 0)", v)
			}
		}
	})

	t.Run("3d_ellipsoid_shape_normal_vs_spherize_radial", func(t *testing.T) {
		scale := math3d.Vec3{X: 10, Y: 1, Z: 1}
		eNorm := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Sphere(1).Shell().WithScale(scale),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  128,
			Seed:          705,
		})
		eNorm.Burst(128)
		for i := range eNorm.Count() {
			p := eNorm.Particle(i)
			// Ellipsoid (x/10)^2 + y^2 + z^2 = 1 has outward normal proportional to (x/100, y, z).
			want := math3d.Vec3{X: p.Position.X / 100, Y: p.Position.Y, Z: p.Position.Z}.Norm()
			got := p.Velocity.Norm()
			if !(got.Dot(want) >= 0.999) {
				t.Fatalf("ellipsoid normal %v != expected %v at pos %v", got, want, p.Position)
			}
		}

		// Spherize=1 uses radial direction (S-transformed position direction), NOT S^{-T} normal.
		eRad := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(1).Shell().WithScale(scale),
			Spherize:     1,
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 128,
			Seed:         706,
		})
		eRad.Burst(128)
		for i := range eRad.Count() {
			p := eRad.Particle(i)
			want := p.Position.Norm()
			got := p.Velocity.Norm()
			if !(got.Dot(want) >= 0.999) {
				t.Fatalf("ellipsoid Spherize=1 dir %v != radial %v at pos %v", got, want, p.Position)
			}
		}
	})

	t.Run("2d_points_with_normals_inverse_transpose", func(t *testing.T) {
		invSqrt2 := float32(1 / math.Sqrt2)
		// Diagonal normal (1,1)/sqrt(2) is perpendicular to tangent (1, -1).
		// Under Scale=(10, 1), scaled tangent is (10, -1), so S^{-T} normal must be proportional to (0.1, 1).
		sh := particles.PointsWithNormals(
			[]math2d.Vec2{{X: 1, Y: 1}},
			[]math2d.Vec2{{X: invSqrt2, Y: invSqrt2}},
		).WithScale(math2d.Vec2{X: 10, Y: 1})
		e := &particles.Emitter{
			Shape:        sh,
			AngleMode:    particles.AngleModeRadial,
			SpeedMin:     10,
			SpeedMax:     10,
			MaxParticles: 16,
			Seed:         707,
		}
		e.Burst(16)
		for _, p := range e.Particles() {
			dot := p.VX*10 + p.VY*(-1)
			if !(math.Abs(float64(dot)) <= 1e-2) {
				t.Fatalf("2D scaled normal vel (%v,%v) not perpendicular to scaled tangent (10,-1): dot=%v", p.VX, p.VY, dot)
			}
			if !(p.VX > 0) || !(p.VY > 0) {
				t.Fatalf("2D scaled normal vel (%v,%v) expected positive quadrant", p.VX, p.VY)
			}
		}

		// Negative scale (-10, 1): scaled tangent is (-10, -1), outward normal (-0.1, 1).
		shNeg := particles.PointsWithNormals(
			[]math2d.Vec2{{X: 1, Y: 1}},
			[]math2d.Vec2{{X: invSqrt2, Y: invSqrt2}},
		).WithScale(math2d.Vec2{X: -10, Y: 1})
		eNeg := &particles.Emitter{
			Shape:        shNeg,
			AngleMode:    particles.AngleModeRadial,
			SpeedMin:     10,
			SpeedMax:     10,
			MaxParticles: 8,
			Seed:         708,
		}
		eNeg.Burst(8)
		for i, p := range eNeg.Particles() {
			dot := p.VX*(-10) + p.VY*(-1)
			if !(math.Abs(float64(dot)) <= 1e-2) || !(p.VX < 0) || !(p.VY > 0) {
				t.Fatalf("2D reflected normal particle %d vel (%v,%v) wrong (dot=%v)", i, p.VX, p.VY, dot)
			}
		}

		// Zero X scale (0, 2): collapsed onto Y axis, normal becomes (+1, 0).
		shZero := particles.PointsWithNormals(
			[]math2d.Vec2{{X: 1, Y: 1}},
			[]math2d.Vec2{{X: invSqrt2, Y: invSqrt2}},
		).WithScale(math2d.Vec2{X: 0, Y: 2})
		eZero := &particles.Emitter{
			Shape:        shZero,
			AngleMode:    particles.AngleModeRadial,
			SpeedMin:     10,
			SpeedMax:     10,
			MaxParticles: 8,
			Seed:         709,
		}
		eZero.Burst(8)
		for i, p := range eZero.Particles() {
			if math.IsNaN(float64(p.VX)) || math.IsNaN(float64(p.VY)) || !(math.Abs(float64(p.VX-10)) <= 1e-2) || !(math.Abs(float64(p.VY)) <= 1e-2) {
				t.Fatalf("2D zero-X scaled normal particle %d vel (%v,%v), want (10, 0)", i, p.VX, p.VY)
			}
		}
	})
}

func TestConeDirectionModeShapeNormal(t *testing.T) {
	t.Run("cylinder_surface_shape_normal_vs_fixed", func(t *testing.T) {
		sh := particles.Cone(2, 0).Length(4).EmitSurface()
		eFixed := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         sh,
			Direction:     math3d.Vec3Up(),
			DirectionMode: particles.DirectionModeFixed,
			SpeedMin:      6,
			SpeedMax:      6,
			MaxParticles:  128,
			Seed:          710,
		})
		eFixed.Burst(128)
		for i := range eFixed.Count() {
			v := eFixed.Particle(i).Velocity
			if !(math.Abs(float64(v.X)) <= 1e-3) || !(math.Abs(float64(v.Y-6)) <= 1e-3) || !(math.Abs(float64(v.Z)) <= 1e-3) {
				t.Fatalf("cylinder DirectionModeFixed vel = %v, want (0, 6, 0)", v)
			}
		}

		eNorm := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         sh,
			Direction:     math3d.Vec3Up(),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      6,
			SpeedMax:      6,
			MaxParticles:  128,
			Seed:          711,
		})
		eNorm.Burst(128)
		for i := range eNorm.Count() {
			p := eNorm.Particle(i)
			if !(math.Abs(float64(p.Velocity.Y)) <= 1e-3) {
				t.Fatalf("cylinder DirectionModeShapeNormal vel %v has non-zero Y", p.Velocity)
			}
			radialXZ := math3d.Vec3{X: p.Position.X, Y: 0, Z: p.Position.Z}.Norm()
			if !(p.Velocity.Norm().Dot(radialXZ) >= 0.999) {
				t.Fatalf("cylinder DirectionModeShapeNormal vel %v not radially outward %v", p.Velocity, radialXZ)
			}
		}
	})

	t.Run("widening_cone_surface_and_base_normals", func(t *testing.T) {
		angle := float32(math.Pi / 4)
		eWall := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Cone(2, angle).Length(4).EmitSurface(),
			Direction:     math3d.Vec3Up(),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  128,
			Seed:          712,
		})
		eWall.Burst(128)
		wantY := -float32(math.Sin(float64(angle)))
		for i := range eWall.Count() {
			p := eWall.Particle(i)
			vn := p.Velocity.Norm()
			if !(math.Abs(float64(vn.Y-wantY)) <= 1e-3) {
				t.Fatalf("widening cone surface normal Y = %v, want %v", vn.Y, wantY)
			}
			radialXZ := math3d.Vec3{X: p.Position.X, Y: 0, Z: p.Position.Z}.Norm()
			slant := radialXZ.Scale(float32(math.Sin(float64(angle)))).Add(math3d.Vec3Up().Scale(float32(math.Cos(float64(angle)))))
			if !(math.Abs(float64(vn.Dot(slant))) <= 1e-3) {
				t.Fatalf("widening cone surface normal %v not perpendicular to slant %v", vn, slant)
			}
		}

		// Base() emits outward normal -Direction (-Y).
		eBase := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:         particles.Cone(2, angle).Base(),
			Direction:     math3d.Vec3Up(),
			DirectionMode: particles.DirectionModeShapeNormal,
			SpeedMin:      5,
			SpeedMax:      5,
			MaxParticles:  64,
			Seed:          713,
		})
		eBase.Burst(64)
		for i := range eBase.Count() {
			v := eBase.Particle(i).Velocity
			if !(math.Abs(float64(v.X)) <= 1e-3) || !(math.Abs(float64(v.Y+5)) <= 1e-3) || !(math.Abs(float64(v.Z)) <= 1e-3) {
				t.Fatalf("cone Base() DirectionModeShapeNormal vel = %v, want (0, -5, 0)", v)
			}
		}
	})
}

func TestImageMaskSubsamplingOutlineAndCaps(t *testing.T) {
	t.Run("subsampled_600x600_outline_emits_only_border_pixels", func(t *testing.T) {
		const size = 600 // 360,000 > maxImageMaskPoints (262,144)
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}

		maskA := particles.ImageMask(img, 0.5)
		maskB := particles.ImageMask(img, 0.5)
		ptsA := maskA.MaskPoints()
		ptsB := maskB.MaskPoints()
		if len(ptsA) != 262144 {
			t.Fatalf("subsampled ImageMask point count = %d, want 262144", len(ptsA))
		}
		if !reflect.DeepEqual(ptsA, ptsB) {
			t.Fatal("subsampled ImageMask points are not deterministic")
		}

		out := maskA.Outline()
		if !out.IsOutline() {
			t.Fatal("maskA.Outline().IsOutline() = false, want true")
		}
		outPts := out.MaskPoints()
		const wantBorder = size*2 + (size-2)*2 // 2,396 exact border pixels
		if len(outPts) != wantBorder {
			t.Fatalf("subsampled ImageMask.Outline() point count = %d, want %d", len(outPts), wantBorder)
		}
		half := float32(size) * 0.5
		for i, pt := range outPts {
			onX := math.Abs(math.Abs(float64(pt.X))-(float64(half)-0.5)) < 1e-3
			onY := math.Abs(math.Abs(float64(pt.Y))-(float64(half)-0.5)) < 1e-3
			if !onX && !onY {
				t.Fatalf("subsampled ImageMask.Outline() emitted interior pixel %d at (%v, %v)", i, pt.X, pt.Y)
			}
		}
	})

	t.Run("webp_caps_transparent_and_corrupt", func(t *testing.T) {
		opaqueWebP := makeMinimalLosslessWebP(2, 2, 255, 128, 0, 255)
		transWebP := makeMinimalLosslessWebP(2, 2, 255, 128, 0, 0)
		oversizedWebP := makeMinimalLosslessWebP(4097, 1, 255, 255, 255, 255)

		var transPNG bytes.Buffer
		_ = png.Encode(&transPNG, image.NewNRGBA(image.Rect(0, 0, 4, 4)))

		memFS := fstest.MapFS{
			"sprites/ok.webp":      {Data: opaqueWebP},
			"sprites/trans.webp":   {Data: transWebP},
			"sprites/huge.webp":    {Data: oversizedWebP},
			"sprites/corrupt.webp": {Data: []byte("RIFF\x04\x00\x00\x00WEBPbad")},
			"sprites/trans.png":    {Data: transPNG.Bytes()},
		}

		shOK, err := particles.ImageMaskFromFS(memFS, "sprites/ok.webp", 0.5, false)
		if err != nil {
			t.Fatalf("ImageMaskFromFS(ok.webp): %v", err)
		}
		if len(shOK.MaskPoints()) != 4 {
			t.Fatalf("2x2 opaque WebP MaskPoints = %d, want 4", len(shOK.MaskPoints()))
		}

		shTrans, err := particles.ImageMaskFromFS(memFS, "sprites/trans.webp", 0.5, false)
		if err != nil {
			t.Fatalf("ImageMaskFromFS(trans.webp): %v", err)
		}
		if len(shTrans.MaskPoints()) != 0 {
			t.Fatalf("transparent WebP MaskPoints = %d, want 0", len(shTrans.MaskPoints()))
		}
		eTrans := &particles.Emitter{Shape: shTrans, MaxParticles: 8, Seed: 720}
		eTrans.Burst(8)
		for i, p := range eTrans.Particles() {
			if p.X != 0 || p.Y != 0 {
				t.Fatalf("transparent mask particle %d spawned at (%v,%v), want (0,0)", i, p.X, p.Y)
			}
		}

		shTransPNG, err := particles.ImageMaskFromFS(memFS, "sprites/trans.png", 0.5, false)
		if err != nil || len(shTransPNG.MaskPoints()) != 0 {
			t.Fatalf("transparent PNG err=%v pts=%d, want nil & 0", err, len(shTransPNG.MaskPoints()))
		}

		for _, badPath := range []string{"sprites/huge.webp", "sprites/corrupt.webp"} {
			_, err := particles.ImageMaskFromFS(memFS, badPath, 0.5, false)
			if err == nil {
				t.Fatalf("ImageMaskFromFS(%s) succeeded, want error", badPath)
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != "shape.path" {
				t.Fatalf("ImageMaskFromFS(%s) err = %v (field=%q), want shape.path", badPath, err, fieldOf(le))
			}
		}

		// File exceeding 32 MiB size cap must be rejected cleanly without allocating the whole file.
		bigFS := oversizedTestFS{name: "sprites/giant.png", size: (32 << 20) + 1}
		if _, err := particles.ImageMaskFromFS(bigFS, "sprites/giant.png", 0.5, false); err == nil {
			t.Fatal("ImageMaskFromFS accepted >32 MiB file")
		} else if le, ok := loaderr.As(err); !ok || le.Field != "shape.path" {
			t.Fatalf("oversized file err = %v (field=%q), want shape.path", err, fieldOf(le))
		}
	})

	t.Run("resolve_image_masks_mixed_in_memory_and_sub_emitters", func(t *testing.T) {
		img := makeTestMaskImage()
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		memFS := fstest.MapFS{
			"sprites/child.png": {Data: pngBuf.Bytes()},
		}

		// Parent has already-baked in-memory ImageMask (no path); sub-emitter is file-backed.
		cfg := particles.Config{
			Shape: particles.ImageMask(img, 0.5),
			SubEmitters: []particles.SubEmitterRule{
				{
					Trigger:    particles.TriggerOnDeath,
					BurstCount: 4,
					Config: particles.Config{
						Shape: particles.ImageShape("sprites/child.png", 0.5, false, nil).Outline(),
					},
				},
			},
		}
		if err := cfg.ResolveImageMasks(memFS); err != nil {
			t.Fatalf("ResolveImageMasks(mixed): %v", err)
		}
		if len(cfg.Shape.MaskPoints()) != 25 {
			t.Fatalf("parent baked points = %d, want 25", len(cfg.Shape.MaskPoints()))
		}
		if len(cfg.SubEmitters[0].Config.Shape.MaskPoints()) != 16 {
			t.Fatalf("sub-emitter baked outline points = %d, want 16", len(cfg.SubEmitters[0].Config.Shape.MaskPoints()))
		}

		// Transparent in-memory parent + file-backed child must also succeed.
		transParent := particles.Config{
			Shape: particles.ImageMask(image.NewNRGBA(image.Rect(0, 0, 4, 4)), 0.5),
			SubEmitters: []particles.SubEmitterRule{
				{
					Trigger: particles.TriggerOnDeath,
					Config: particles.Config{
						Shape: particles.ImageShape("sprites/child.png", 0.5, false, nil),
					},
				},
			},
		}
		if err := transParent.ResolveImageMasks(memFS); err != nil {
			t.Fatalf("ResolveImageMasks(transparent parent): %v", err)
		}
		if len(transParent.SubEmitters[0].Config.Shape.MaskPoints()) != 25 {
			t.Fatalf("child points = %d, want 25", len(transParent.SubEmitters[0].Config.Shape.MaskPoints()))
		}
	})
}

func TestEffectBindingEdgeCases(t *testing.T) {
	t.Run("shape_rotation_placeholder_independent_of_emitter_rotation", func(t *testing.T) {
		effA := particles.Effect{
			Params: map[string]particles.EffectParam{
				"rx": {Type: particles.EffectParamFloat, Float: 0.25},
			},
			Emitters3D: []particles.EffectEmitter3D{
				{
					Config: &particles.Emitter3DConfig{
						Rotation: math3d.Quat{},
						Shape:    particles.Sphere(2).WithRotation(math3d.QuatIdentity()),
					},
					Bindings: []particles.EffectBinding{
						{Field: "shape.rotation.x", Param: "rx", Kind: particles.EffectParamFloat, Scale: 1},
					},
				},
			},
		}
		rawA, err := particles.MarshalEffectYAML(effA)
		if err != nil {
			t.Fatalf("MarshalEffectYAML(effA): %v", err)
		}
		gotA, err := particles.UnmarshalEffectYAML(rawA)
		if err != nil {
			t.Fatalf("UnmarshalEffectYAML(effA): %v\n%s", err, rawA)
		}
		if gotA.Emitters3D[0].Config.Shape.Rotation.W != 1 {
			t.Fatalf("effA Shape.Rotation = %+v, want W=1 preserved", gotA.Emitters3D[0].Config.Shape.Rotation)
		}
		if gotA.Emitters3D[0].Config.Rotation != (math3d.Quat{}) {
			t.Fatalf("effA emitter Rotation = %+v, want zero", gotA.Emitters3D[0].Config.Rotation)
		}

		// Vice versa: emitter Rotation is QuatIdentity(), Shape.Rotation is zero.
		effB := particles.Effect{
			Params: map[string]particles.EffectParam{
				"rx": {Type: particles.EffectParamFloat, Float: 0.25},
			},
			Emitters3D: []particles.EffectEmitter3D{
				{
					Config: &particles.Emitter3DConfig{
						Rotation: math3d.QuatIdentity(),
						Shape:    particles.Sphere(2),
					},
					Bindings: []particles.EffectBinding{
						{Field: "shape.rotation.x", Param: "rx", Kind: particles.EffectParamFloat, Scale: 1},
						{Field: "rotation.x", Param: "rx", Kind: particles.EffectParamFloat, Scale: 1},
					},
				},
			},
		}
		rawB, err := particles.MarshalEffectYAML(effB)
		if err != nil {
			t.Fatalf("MarshalEffectYAML(effB): %v", err)
		}
		gotB, err := particles.UnmarshalEffectYAML(rawB)
		if err != nil {
			t.Fatalf("UnmarshalEffectYAML(effB): %v\n%s", err, rawB)
		}
		if gotB.Emitters3D[0].Config.Shape.Rotation.W != 0 {
			t.Fatalf("effB Shape.Rotation = %+v, want W=0", gotB.Emitters3D[0].Config.Shape.Rotation)
		}
		if gotB.Emitters3D[0].Config.Rotation.W != 1 {
			t.Fatalf("effB emitter Rotation = %+v, want W=1", gotB.Emitters3D[0].Config.Rotation)
		}
	})

	t.Run("alphaThreshold_not_bindable_and_thickness_refused_with_shell", func(t *testing.T) {
		alphaYAML := `version: 1
emitters:
  - config:
      shape:
        kind: image
        path: sprites/box.png
        alphaThreshold: {param: a}
params:
  a:
    type: float
    float: 0.5
`
		if _, err := particles.UnmarshalEffectYAML([]byte(alphaYAML)); err == nil {
			t.Fatal("UnmarshalEffectYAML accepted runtime binding on shape.alphaThreshold")
		}

		shellThickYAML := `version: 1
emitters3d:
  - config:
      shape:
        kind: sphere
        radius: 2
        emitFrom: shell
        thickness: {param: th}
params:
  th:
    type: float
    float: 0
`
		if _, err := particles.UnmarshalEffectYAML([]byte(shellThickYAML)); err == nil {
			t.Fatal("UnmarshalEffectYAML accepted shape.thickness binding with emitFrom: shell")
		} else if !strings.Contains(err.Error(), "thickness") {
			t.Fatalf("expected thickness error, got: %v", err)
		}

		// Programmatic Effect with EmitFromShell + thickness binding must fail on MarshalEffectYAML, Validate, and SetParam.
		progEff := particles.Effect{
			Params: map[string]particles.EffectParam{
				"th": {Type: particles.EffectParamFloat, Float: 0.5},
			},
			Emitters3D: []particles.EffectEmitter3D{
				{
					Config: &particles.Emitter3DConfig{
						Shape: particles.Sphere(2).Shell(),
					},
					Bindings: []particles.EffectBinding{
						{Field: "shape.thickness", Param: "th", Kind: particles.EffectParamFloat, Scale: 1},
					},
				},
			},
		}
		if err := progEff.Validate(); err == nil {
			t.Fatal("Effect.Validate accepted shape.thickness binding on Shell() sphere")
		}
		if _, err := particles.MarshalEffectYAML(progEff); err == nil {
			t.Fatal("MarshalEffectYAML accepted shape.thickness binding on Shell() sphere")
		}
		if _, err := particles.NewEffectPlayer(&progEff, particles.EffectFiles{}); err == nil {
			t.Fatal("NewEffectPlayer accepted shape.thickness binding on Shell() sphere")
		}
	})
}

func TestNonFiniteAndDegenerateShapesAndDirections(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	t.Run("2d_nan_and_inf_dimensions_never_emit_nan", func(t *testing.T) {
		shapes := []particles.Shape{
			particles.Circle(nan),
			particles.Circle(inf),
			particles.Ring(nan),
			particles.Ring(inf),
			particles.Annulus(nan, 5),
			particles.Annulus(2, inf),
			particles.Rect(nan, inf),
			particles.Rect(nan, inf).Outline(),
			particles.Line(nan),
			particles.Line(inf),
		}
		for idx, sh := range shapes {
			e := &particles.Emitter{
				Shape:        sh,
				AngleMode:    particles.AngleModeRadial,
				SpeedMin:     10,
				SpeedMax:     10,
				MaxParticles: 16,
				Seed:         uint64(800 + idx),
			}
			e.Burst(16)
			for i, p := range e.Particles() {
				if math.IsNaN(float64(p.X)) || math.IsInf(float64(p.X), 0) ||
					math.IsNaN(float64(p.Y)) || math.IsInf(float64(p.Y), 0) ||
					math.IsNaN(float64(p.VX)) || math.IsInf(float64(p.VX), 0) ||
					math.IsNaN(float64(p.VY)) || math.IsInf(float64(p.VY), 0) {
					t.Fatalf("2D shape[%d] emitted non-finite particle %d: pos=(%v,%v) vel=(%v,%v)", idx, i, p.X, p.Y, p.VX, p.VY)
				}
			}
		}
	})

	t.Run("3d_nan_inf_degenerate_boxes_and_directions", func(t *testing.T) {
		cases := []struct {
			name string
			cfg  particles.Emitter3DConfig
		}{
			{"sphere_nan", particles.Emitter3DConfig{Shape: particles.Sphere(nan), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"sphere_inf", particles.Emitter3DConfig{Shape: particles.Sphere(inf), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"hemi_nan", particles.Emitter3DConfig{Shape: particles.Hemisphere(nan), DirectionMode: particles.DirectionModeShapeNormal}},
			{"box_nan_inf_vol", particles.Emitter3DConfig{Shape: particles.Box(nan, inf, 2), DirectionMode: particles.DirectionModeShapeNormal}},
			{"box_nan_inf_surf", particles.Emitter3DConfig{Shape: particles.Box(nan, inf, 2).EmitSurface(), DirectionMode: particles.DirectionModeShapeNormal}},
			{"box_nan_inf_edges", particles.Emitter3DConfig{Shape: particles.Box(nan, inf, 2).Edges(), DirectionMode: particles.DirectionModeShapeNormal}},
			{"cone_nan_inf_surf", particles.Emitter3DConfig{Shape: particles.Cone(nan, inf).Length(inf).EmitSurface(), DirectionMode: particles.DirectionModeShapeNormal}},
			{"cone_nan_inf_vol", particles.Emitter3DConfig{Shape: particles.Cone(nan, inf).Length(inf).Volume(), DirectionMode: particles.DirectionModeShapeNormal}},
			{"ring_nan", particles.Emitter3DConfig{Shape: particles.Ring3D(nan), DirectionMode: particles.DirectionModeShapeNormal}},
			{"ring_inf", particles.Emitter3DConfig{Shape: particles.Ring3D(inf), DirectionMode: particles.DirectionModeShapeNormal}},
			{"box_flat_10_0_10_surf", particles.Emitter3DConfig{Shape: particles.Box(10, 0, 10).EmitSurface(), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"box_line_10_0_0_surf", particles.Emitter3DConfig{Shape: particles.Box(10, 0, 0).EmitSurface(), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"box_zero_surf", particles.Emitter3DConfig{Shape: particles.Box(0, 0, 0).EmitSurface(), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"box_zero_edges", particles.Emitter3DConfig{Shape: particles.Box(0, 0, 0).Edges(), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"point3d_normal_spherize", particles.Emitter3DConfig{Shape: particles.Point3D(), DirectionMode: particles.DirectionModeShapeNormal, Spherize: 1}},
			{"antipodal_spherize_half", particles.Emitter3DConfig{Shape: particles.Points3D([]math3d.Vec3{{X: 0, Y: -2, Z: 0}}), Direction: math3d.Vec3Up(), Spherize: 0.5}},
		}
		for idx, tc := range cases {
			tc.cfg.SpeedMin = 5
			tc.cfg.SpeedMax = 5
			tc.cfg.MaxParticles = 32
			tc.cfg.Seed = uint64(820 + idx)
			e := particles.NewEmitter3D(tc.cfg)
			e.Burst(32)
			for i := range e.Count() {
				p := e.Particle(i)
				if !p.Position.IsFinite() || !p.Velocity.IsFinite() {
					t.Fatalf("%s particle %d non-finite: pos=%v vel=%v", tc.name, i, p.Position, p.Velocity)
				}
				if !(math.Abs(float64(p.Velocity.Len()-5)) <= 1e-2) {
					t.Fatalf("%s particle %d speed = %v, want 5", tc.name, i, p.Velocity.Len())
				}
			}
		}
	})

	t.Run("shape_comparability_and_radial_cdf_distributions", func(t *testing.T) {
		// Verify Shape remains comparable with == for Points and ImageMask.
		pts := particles.Points([]math2d.Vec2{{X: 1, Y: 2}})
		ptsSame := pts
		ptsOther := particles.Points([]math2d.Vec2{{X: 1, Y: 2}})
		if pts != ptsSame || pts == ptsOther {
			t.Fatal("Points shape comparability check failed")
		}
		img := makeTestMaskImage()
		im := particles.ImageMask(img, 0.5)
		imSame := im
		imOut := im.Outline()
		if im != imSame || im == imOut {
			t.Fatal("ImageMask shape comparability check failed")
		}

		// Sphere(R).Thickness(0.5): r in [0.5R, R], P(r <= mid) = (mid^3 - rMin^3)/(R^3 - rMin^3).
		// For R=10, rMin=5, mid=8: (512 - 125)/(1000 - 125) = 387/875 ≈ 0.4423.
		const n = 4000
		eSph := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Sphere(10).Thickness(0.5),
			MaxParticles: n,
			Seed:         850,
		})
		eSph.Burst(n)
		below := 0
		for i := range eSph.Count() {
			if eSph.Particle(i).Position.Len() <= 8 {
				below++
			}
		}
		gotFrac := float64(below) / float64(n)
		wantFrac := (8.0*8*8 - 5.0*5*5) / (10.0*10*10 - 5.0*5*5)
		if !(math.Abs(gotFrac-wantFrac) <= 0.04) {
			t.Fatalf("Sphere thickness CDF P(r<=8) = %.3f, want %.3f", gotFrac, wantFrac)
		}

		// Cone(1, pi/4).Length(3).Volume(): r0=1, r1=4. P(y <= 1.5) = ((2.5)^3 - 1^3)/(4^3 - 1^3) = 14.625/63 ≈ 0.2321.
		eConeVol := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Cone(1, float32(math.Pi/4)).Length(3).Volume(),
			MaxParticles: n,
			Seed:         851,
		})
		eConeVol.Burst(n)
		belowVol := 0
		for i := range eConeVol.Count() {
			if eConeVol.Particle(i).Position.Y <= 1.5 {
				belowVol++
			}
		}
		gotVol := float64(belowVol) / float64(n)
		wantVol := (2.5*2.5*2.5 - 1.0) / (4.0*4*4 - 1.0)
		if !(math.Abs(gotVol-wantVol) <= 0.04) {
			t.Fatalf("Cone volume CDF P(y<=1.5) = %.3f, want %.3f", gotVol, wantVol)
		}

		// Cone(1, pi/4).Length(3).EmitSurface(): P(y <= 1.5) = ((2.5)^2 - 1^2)/(4^2 - 1^2) = 5.25/15 = 0.35.
		eConeSurf := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Cone(1, float32(math.Pi/4)).Length(3).EmitSurface(),
			MaxParticles: n,
			Seed:         852,
		})
		eConeSurf.Burst(n)
		belowSurf := 0
		for i := range eConeSurf.Count() {
			if eConeSurf.Particle(i).Position.Y <= 1.5 {
				belowSurf++
			}
		}
		gotSurf := float64(belowSurf) / float64(n)
		wantSurf := (2.5*2.5 - 1.0) / (4.0*4 - 1.0)
		if !(math.Abs(gotSurf-wantSurf) <= 0.04) {
			t.Fatalf("Cone surface CDF P(y<=1.5) = %.3f, want %.3f", gotSurf, wantSurf)
		}
	})
}
