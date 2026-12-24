package particles_test

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

type boundsTestInst3D struct {
	center, right, up math3d.Vec3
}

func unpackBoundsInstances3D(t *testing.T, raw []byte) []boundsTestInst3D {
	t.Helper()
	if len(raw)%particles.ParticleInstanceStride != 0 {
		t.Fatalf("raw length %d not a multiple of %d", len(raw), particles.ParticleInstanceStride)
	}
	n := len(raw) / particles.ParticleInstanceStride
	out := make([]boundsTestInst3D, n)
	for i := range n {
		s := raw[i*particles.ParticleInstanceStride:]
		f := func(off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(s[off:])) }
		out[i] = boundsTestInst3D{
			center: math3d.Vec3{X: f(0), Y: f(4), Z: f(8)},
			right:  math3d.Vec3{X: f(12), Y: f(16), Z: f(20)},
			up:     math3d.Vec3{X: f(24), Y: f(28), Z: f(32)},
		}
	}
	return out
}

func testOrthonormalCameraAxes(rng *rand.Rand) (right, up math3d.Vec3) {
	fwd := math3d.Vec3{
		X: rng.Float32()*2 - 1,
		Y: rng.Float32()*2 - 1,
		Z: rng.Float32()*2 - 1,
	}
	if fwd.LenSq() < 1e-6 {
		fwd = math3d.Vec3{Z: -1}
	}
	fwd = fwd.Norm()
	refUp := math3d.Vec3{Y: 1}
	if math.Abs(float64(fwd.Dot(refUp))) > 0.95 {
		refUp = math3d.Vec3{X: 1}
	}
	right = fwd.Cross(refUp).Norm()
	up = right.Cross(fwd).Norm()
	return right, up
}

func assertPointInsideAABB(t *testing.T, label string, b math3d.AABB, p math3d.Vec3, eps float32) {
	t.Helper()
	if !(p.X >= b.Min.X-eps) || !(p.X <= b.Max.X+eps) ||
		!(p.Y >= b.Min.Y-eps) || !(p.Y <= b.Max.Y+eps) ||
		!(p.Z >= b.Min.Z-eps) || !(p.Z <= b.Max.Z+eps) {
		t.Fatalf("%s: point %v outside AABB [%v .. %v]", label, p, b.Min, b.Max)
	}
}

func TestEmitter3DBoundsRandomizedContainment(t *testing.T) {
	rng := rand.New(rand.NewPCG(4579, 9754))

	configs := []struct {
		name string
		cfg  particles.Emitter3DConfig
		move bool
	}{
		{
			name: "world_spherical_with_trails_and_subemitters",
			cfg: particles.Emitter3DConfig{
				Position:     math3d.Vec3{X: 3, Y: -2, Z: 5},
				Direction:    math3d.Vec3{X: 0, Y: 1, Z: 0},
				Space:        particles.SpaceWorld,
				Shape:        particles.Sphere(1.5),
				Billboard:    particles.BillboardSpherical,
				Rate:         80,
				MaxParticles: 200,
				LifetimeMin:  300 * time.Millisecond,
				LifetimeMax:  600 * time.Millisecond,
				SpeedMin:     2,
				SpeedMax:     8,
				Spread:       0.9,
				Gravity:      math3d.Vec3{Y: -4},
				SizeMin:      0.3,
				SizeMax:      1.2,
				Trail: &particles.Trail3DConfig{
					Mode:        particles.Trail3DRibbon,
					MaxPoints:   16,
					Lifetime:    400 * time.Millisecond,
					MinDistance: 0.05,
					Width:       0.4,
				},
				SubEmitters: []particles.SubEmitterRule3D{
					{
						Mode:            particles.SubEmitterAtEnd,
						Amount:          2,
						InheritVelocity: 0.5,
						Config: particles.Emitter3DConfig{
							MaxParticles: 100,
							LifetimeMin:  250 * time.Millisecond,
							LifetimeMax:  400 * time.Millisecond,
							SpeedMin:     1,
							SpeedMax:     4,
							Spread:       math.Pi,
							SizeMin:      0.2,
							SizeMax:      0.6,
							Seed:         101,
						},
					},
				},
				Seed: 42,
			},
		},
		{
			name: "world_stretched_with_size_scale",
			cfg: particles.Emitter3DConfig{
				Position:      math3d.Vec3{X: -4, Y: 1, Z: 2},
				Direction:     math3d.Vec3{X: 1, Y: 0.5, Z: -0.5},
				Space:         particles.SpaceWorld,
				Shape:         particles.Box(2, 1, 3),
				Billboard:     particles.BillboardStretched,
				StretchFactor: 0.15,
				Rate:          60,
				MaxParticles:  120,
				LifetimeMin:   400 * time.Millisecond,
				LifetimeMax:   700 * time.Millisecond,
				SpeedMin:      4,
				SpeedMax:      12,
				Spread:        0.5,
				SizeMin:       0.25,
				SizeMax:       0.75,
				SizeScaleMin:  math3d.Vec3{X: 0.5, Y: 1.5, Z: 1},
				SizeScaleMax:  math3d.Vec3{X: 1.5, Y: 2.5, Z: 1},
				Seed:          77,
			},
		},
		{
			name: "local_space_moved_and_rotated_after_step",
			cfg: particles.Emitter3DConfig{
				Position:     math3d.Vec3{X: 1, Y: 2, Z: 3},
				Rotation:     math3d.QuatFromAxisAngle(math3d.Vec3{X: 0, Y: 1, Z: 0}, 0.7),
				Direction:    math3d.Vec3{Y: 1},
				Space:        particles.SpaceLocal,
				Shape:        particles.Cone(1.0, 0.4),
				Billboard:    particles.BillboardCylindrical,
				Rate:         50,
				MaxParticles: 100,
				LifetimeMin:  500 * time.Millisecond,
				LifetimeMax:  900 * time.Millisecond,
				SpeedMin:     2,
				SpeedMax:     5,
				SizeMin:      0.4,
				SizeMax:      0.9,
				Seed:         99,
			},
			move: true,
		},
	}

	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			em := particles.NewEmitter3D(tc.cfg)
			if _, ok := em.Bounds(); ok {
				t.Fatal("empty emitter without FixedBounds should report ok=false")
			}

			for step := range 25 {
				em.Step(50 * time.Millisecond)
				if tc.move {
					em.Position = math3d.Vec3{X: float32(step) * 0.5, Y: -float32(step) * 0.2, Z: 3}
					em.Rotation = math3d.QuatFromAxisAngle(math3d.Vec3{X: 0.3, Y: 0.8, Z: 0.5}.Norm(), float32(step)*0.25)
				}
				bounds, ok := em.Bounds()
				if !ok {
					t.Fatalf("step %d: expected non-empty bounds for active emitter", step)
				}

				// Verify every packed particle quad corner (including children) under 3 random camera bases.
				for camIdx := range 3 {
					cRight, cUp := testOrthonormalCameraAxes(rng)
					raw := em.AppendInstances(nil, cRight, cUp)
					insts := unpackBoundsInstances3D(t, raw)
					for idx, inst := range insts {
						for _, sx := range []float32{-0.5, 0.5} {
							for _, sy := range []float32{-0.5, 0.5} {
								corner := inst.center.Add(inst.right.Scale(sx)).Add(inst.up.Scale(sy))
								assertPointInsideAABB(t, tc.name, bounds, corner, 1e-3)
							}
						}
						_ = idx
					}
					_ = camIdx
				}

				// Verify every trail vertex lies inside bounds.
				if tc.cfg.Trail != nil {
					trails := em.AppendTrailVertices(nil, math3d.Vec3{Z: 10}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
					if len(trails) > 0 && len(trails)%particles.Trail3DVertexStride == 0 {
						for off := 0; off < len(trails); off += particles.Trail3DVertexStride {
							px := math.Float32frombits(uint32(trails[off]) | uint32(trails[off+1])<<8 | uint32(trails[off+2])<<16 | uint32(trails[off+3])<<24)
							py := math.Float32frombits(uint32(trails[off+4]) | uint32(trails[off+5])<<8 | uint32(trails[off+6])<<16 | uint32(trails[off+7])<<24)
							pz := math.Float32frombits(uint32(trails[off+8]) | uint32(trails[off+9])<<8 | uint32(trails[off+10])<<16 | uint32(trails[off+11])<<24)
							assertPointInsideAABB(t, tc.name+" trail", bounds, math3d.Vec3{X: px, Y: py, Z: pz}, 1e-3)
						}
					}
				}
			}

			em.Clear()
			if _, ok := em.Bounds(); ok {
				t.Fatal("cleared emitter without FixedBounds should report ok=false")
			}
		})
	}
}

func TestEmitter3DFixedBoundsTransformAndYAML(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Position: math3d.Vec3{X: 10, Y: 2, Z: -3},
		Bounds: &particles.Bounds3D{
			Center: math3d.Vec3{X: 0, Y: 1, Z: 0},
			Size:   math3d.Vec3{X: 4, Y: 2, Z: 6},
		},
		Rate:         10,
		MaxParticles: 32,
	}

	raw, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	gotCfg, err := particles.UnmarshalConfig3DYAML(raw)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	if gotCfg.Bounds == nil || *gotCfg.Bounds != *cfg.Bounds {
		t.Fatalf("round-trip Bounds = %+v, want %+v", gotCfg.Bounds, cfg.Bounds)
	}

	em := particles.NewEmitter3D(gotCfg)
	em.Scale = math3d.Vec3{X: 2, Y: 2, Z: 2}
	b, ok := em.Bounds()
	if !ok {
		t.Fatal("fixed bounds should return ok=true even with zero live particles")
	}
	// Center (0,1,0)*2 + (10,2,-3) = (10, 4, -3); half extents (2,1,3)*2 = (4,2,6).
	wantMin := math3d.Vec3{X: 6, Y: 2, Z: -9}
	wantMax := math3d.Vec3{X: 14, Y: 6, Z: 3}
	if !(b.Min.Sub(wantMin).Len() <= 1e-4) || !(b.Max.Sub(wantMax).Len() <= 1e-4) {
		t.Fatalf("fixed Bounds = [%v .. %v], want [%v .. %v]", b.Min, b.Max, wantMin, wantMax)
	}

	// Negative bounds.size must be rejected.
	bad := cfg
	bad.Bounds = &particles.Bounds3D{Size: math3d.Vec3{X: -1, Y: 2, Z: 2}}
	if _, err := particles.MarshalConfig3DYAML(bad); err == nil {
		t.Fatal("expected negative bounds.size to fail validation")
	}
}

func TestEmitter3DScaleDoublesShapeAndSize(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Shape:        particles.Sphere(1.0),
		SizeMin:      0.5,
		SizeMax:      0.5,
		SpeedMin:     0,
		SpeedMax:     0,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		MaxParticles: 64,
		Seed:         123,
	}
	cfg.Shape.EmitFrom = particles.EmitFromShell

	e1 := particles.NewEmitter3D(cfg)
	e1.Emit(32, particles.EmitParams3D{})
	raw1 := e1.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	inst1 := unpackBoundsInstances3D(t, raw1)

	e2 := particles.NewEmitter3D(cfg)
	e2.Scale = math3d.Vec3{X: 2, Y: 2, Z: 2}
	e2.Emit(32, particles.EmitParams3D{})
	raw2 := e2.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	inst2 := unpackBoundsInstances3D(t, raw2)

	if len(inst1) != 32 || len(inst2) != 32 {
		t.Fatalf("counts = %d, %d; want 32", len(inst1), len(inst2))
	}
	for i := range inst1 {
		r1 := inst1[i].center.Len()
		r2 := inst2[i].center.Len()
		if !(math.Abs(float64(r2-2*r1)) <= 1e-4) {
			t.Fatalf("particle %d radius = %v, want %v (2x %v)", i, r2, 2*r1, r1)
		}
		s1 := inst1[i].right.Len()
		s2 := inst2[i].right.Len()
		if !(math.Abs(float64(s2-2*s1)) <= 1e-4) {
			t.Fatalf("particle %d size = %v, want %v (2x %v)", i, s2, 2*s1, s1)
		}
	}
}

func TestEmitter3DZeroValueTrailBoundsAndNonFiniteFixedBounds(t *testing.T) {
	// Zero-value &Emitter3D{} with Trail != nil must not pollute trailBounds with (0,0,0) on Emit before Step.
	em := &particles.Emitter3D{
		Position:     math3d.Vec3{X: 100, Y: 0, Z: 0},
		MaxParticles: 4,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SizeMin:      0.2,
		SizeMax:      0.2,
		Trail: &particles.Trail3DConfig{
			Mode:        particles.Trail3DRibbon,
			MaxPoints:   8,
			Lifetime:    time.Second,
			MinDistance: 0.01,
			Width:       0.2,
		},
		Seed: 5,
	}
	em.Emit(1, particles.EmitParams3D{})
	b, ok := em.Bounds()
	if !ok {
		t.Fatal("expected valid bounds after Emit")
	}
	if !(b.Min.X >= 90) {
		t.Fatalf("zero-value Emitter3D trailBounds polluted with origin: bounds=[%v .. %v]", b.Min, b.Max)
	}

	// Non-finite Position or Rotation with FixedBounds must return (AABBEmpty, false).
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	fb := &particles.Bounds3D{Center: math3d.Vec3Zero(), Size: math3d.Vec3{X: 2, Y: 2, Z: 2}}

	eBadPos := particles.NewEmitter3D(particles.Emitter3DConfig{Bounds: fb})
	eBadPos.Position = math3d.Vec3{X: nan}
	if got, ok := eBadPos.Bounds(); ok || !got.Empty() {
		t.Fatalf("NaN Position FixedBounds = (%v, %v), want empty/false", got, ok)
	}
	eBadPos.Position = math3d.Vec3{Y: inf}
	if got, ok := eBadPos.Bounds(); ok || !got.Empty() {
		t.Fatalf("Inf Position FixedBounds = (%v, %v), want empty/false", got, ok)
	}

	eBadRot := particles.NewEmitter3D(particles.Emitter3DConfig{Bounds: fb})
	eBadRot.Rotation = math3d.Quat{X: nan, W: 1}
	if got, ok := eBadRot.Bounds(); ok || !got.Empty() {
		t.Fatalf("NaN Rotation FixedBounds = (%v, %v), want empty/false", got, ok)
	}
}
