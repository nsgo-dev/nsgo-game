package particles_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

var (
	runtimeCamPos   = math3d.Vec3{Z: 10}
	runtimeCamRight = math3d.Vec3{X: 1}
	runtimeCamUp    = math3d.Vec3{Y: 1}
)

// styledTrailConfig is the emitter of reproduction 1 in #4578: one fast particle with a red tube trail of diameter 1 and a 3 s Lifetime.
func styledTrailConfig() particles.Emitter3DConfig {
	return particles.Emitter3DConfig{
		MaxParticles: 1, LifetimeMin: 10 * time.Second, LifetimeMax: 10 * time.Second, SpeedMin: 5, SpeedMax: 5, Seed: 4578,
		Trail: &particles.Trail3DConfig{Mode: particles.Trail3DTube, Width: 1, Lifetime: 3 * time.Second, Color: core.Color(0xff0000ff)},
	}
}

func TestEmitter3DFadingTrailsKeepStyleAndLifetime(t *testing.T) {
	cases := []struct {
		name   string
		remove func(e *particles.Emitter3D)
	}{
		{"DetachTrail3D", func(e *particles.Emitter3D) { e.DetachTrail3D() }},
		{"ReloadConfig", func(e *particles.Emitter3D) {
			cfg := e.Config()
			cfg.Trail = nil
			e.ReloadConfig(cfg)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := particles.NewEmitter3D(styledTrailConfig())
			e.Burst(1)
			for range 30 {
				e.Step(time.Second / 60)
			}
			before := e.AppendTrailVertices(nil, runtimeCamPos, runtimeCamRight, runtimeCamUp)
			if len(before) == 0 {
				t.Fatal("no trail vertices before the trail was removed")
			}
			tc.remove(e)
			if e.Trail != nil {
				t.Fatal("Trail still set after removing it")
			}
			after := e.AppendTrailVertices(nil, runtimeCamPos, runtimeCamRight, runtimeCamUp)
			if !bytes.Equal(after, before) {
				t.Fatalf("fading trail vertices differ from the live trail's: %d bytes, want the same %d-byte red tube of diameter 1", len(after), len(before))
			}
			for off := 0; off < len(after); off += particles.Trail3DVertexStride {
				if c := after[off+32 : off+36]; !bytes.Equal(c, []byte{0xff, 0, 0, 0xff}) {
					t.Fatalf("fading trail vertex at %d has color % x, want red", off, c)
				}
			}
			// The newest point was added just before the trail was removed, so the trail draws until its 3 s Lifetime, not the 500 ms default.
			stepFor := func(d time.Duration) {
				for range int(d / (time.Second / 60)) {
					e.Step(time.Second / 60)
				}
			}
			stepFor(2500 * time.Millisecond)
			if len(e.AppendTrailVertices(nil, runtimeCamPos, runtimeCamRight, runtimeCamUp)) == 0 || e.TrailCount() != 1 {
				t.Fatalf("fading trail gone after 2.5 s (TrailCount %d), want it to fade over its 3 s Lifetime", e.TrailCount())
			}
			stepFor(600 * time.Millisecond)
			if n := len(e.AppendTrailVertices(nil, runtimeCamPos, runtimeCamRight, runtimeCamUp)); n != 0 || e.TrailCount() != 0 {
				t.Fatalf("fading trail still has %d vertex bytes (TrailCount %d) after 3.1 s, want it expired", n, e.TrailCount())
			}
		})
	}
}

func TestEmitter3DFadingTrailKeepsStyleWhenTrailChanges(t *testing.T) {
	cfg := styledTrailConfig()
	cfg.MaxParticles = 2
	cfg.LifetimeMin, cfg.LifetimeMax = 500*time.Millisecond, 500*time.Millisecond
	e := particles.NewEmitter3D(cfg)
	e.Burst(1)
	for range 20 {
		e.Step(time.Second / 60)
	}
	// A different trail style does not restyle the trail of a particle that already died under the old one.
	for range 15 {
		e.Step(time.Second / 60)
	}
	if e.Count() != 0 || e.TrailCount() != 1 {
		t.Fatalf("Count %d TrailCount %d, want the particle dead and its trail fading", e.Count(), e.TrailCount())
	}
	faded := e.AppendTrailVertices(nil, runtimeCamPos, runtimeCamRight, runtimeCamUp)
	e.AttachTrail3D(particles.Trail3DConfig{Mode: particles.Trail3DRibbon, Width: 0.1, Lifetime: 100 * time.Millisecond, Color: core.Color(0x00ff00ff)})
	if got := e.AppendTrailVertices(nil, runtimeCamPos, runtimeCamRight, runtimeCamUp); !bytes.Equal(got, faded) {
		t.Fatalf("fading trail restyled by AttachTrail3D: %d bytes, want the same %d", len(got), len(faded))
	}
	if len(faded) == 0 || !bytes.Equal(faded[32:36], []byte{0xff, 0, 0, 0xff}) {
		t.Fatalf("fading trail draws %d bytes, want the red tube it had while live", len(faded))
	}
	// The new 100 ms Lifetime does not shorten the old trail's 3 s one.
	for range 30 {
		e.Step(time.Second / 60)
	}
	if e.TrailCount() != 1 {
		t.Fatalf("TrailCount %d after 0.5 s under the new style, want the old trail still fading", e.TrailCount())
	}
}

func TestEmitter3DLocalGravityIsWorldSpace(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Space: particles.SpaceLocal, MaxParticles: 1, LifetimeMin: time.Second, LifetimeMax: time.Second, Seed: 4578,
		Gravity:  math3d.Vec3{Y: -10},
		Rotation: math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi),
	}
	e := particles.NewEmitter3D(cfg)
	e.Burst(1)
	for range 30 {
		e.Step(time.Second / 60)
	}
	inst := e.AppendInstances(nil, runtimeCamRight, runtimeCamUp)
	if y := math.Float32frombits(binary.LittleEndian.Uint32(inst[4:])); !(y < -1) {
		t.Fatalf("packed world Y = %v after 0.5 s of -10 gravity on an upside-down local emitter, want below -1", y)
	}
	if p := e.ParticleWorldPos(0); !(p.Y < -1) || !(math.Abs(float64(p.X)) <= 1e-4) {
		t.Fatalf("ParticleWorldPos = %+v, want straight down along world -Y", p)
	}

	t.Run("GPUEmitter3D", func(t *testing.T) {
		gcfg := cfg
		gcfg.Simulation = particles.SimulationGPU
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
		defer sr.Close()
		g, err := particles.NewGPUEmitter3D(nil, sr.Device(), gcfg, particles.GPUEmitter3DOptions{Label: "local-gravity"})
		if err != nil {
			t.Fatalf("NewGPUEmitter3D: %v", err)
		}
		defer g.Close()
		g.Burst(1)
		for range 30 {
			g.Step(time.Second / 60)
			simulateOnce(t, sr, g, runtimeCamRight, runtimeCamUp)
		}
		got := readInstances(t, sr, g)
		compareInstances(t, got, inst)
		if y := decodeSlots(t, got, true)[0].f[1]; !(y < -1) {
			t.Fatalf("GPU packed world Y = %v, want below -1 as on the CPU", y)
		}
	})
}

func TestEmitterLocalGravityIsWorldSpace(t *testing.T) {
	e := &particles.Emitter{
		Space: particles.SpaceLocal, Rotation: math.Pi, GravityY: 100,
		MaxParticles: 1, LifetimeMin: time.Second, LifetimeMax: time.Second, Seed: 4578,
	}
	e.Burst(1)
	for range 30 {
		e.Update(time.Second / 60)
	}
	if e.Count() != 1 {
		t.Fatalf("Count = %d, want 1", e.Count())
	}
	if x, y := e.ParticleWorldPos(e.Particles()[0]); !(y > 5) || !(math.Abs(float64(x)) <= 1e-3) {
		t.Fatalf("world position = (%v, %v) after 0.5 s of +Y gravity on a half-turned local emitter, want straight along world +Y", x, y)
	}
}

type flatHeightField struct{}

func (flatHeightField) HeightAt(x, z float32) (float32, bool) { return 0, true }
func (flatHeightField) NormalAt(x, z float32) math3d.Vec3     { return math3d.Vec3Up() }

func TestEmitter3DReloadConfigKeepsRuntimeCallbacks(t *testing.T) {
	sdf := func(p math3d.Vec3) float32 { return p.Y }
	raycast := func(from, to math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
		return false, math3d.Vec3{}, math3d.Vec3{}
	}
	field := func(p math3d.Vec3) math3d.Vec3 { return math3d.Vec3{X: 1} }
	surf := particles.NewMeshSurface3D([]math3d.Vec3{{}, {X: 1}, {Z: 1}}, nil)
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 4,
		Shape:        particles.MeshShape3D("rock.glb", surf),
		Colliders: []particles.Collider3D{
			{Kind: particles.Collider3DSDF, SDFFunc: sdf},
			{Kind: particles.Collider3DHeightField, HeightField: flatHeightField{}},
			{Kind: particles.Collider3DRaycast, Raycast: raycast},
		},
		SubEmitters: []particles.SubEmitterRule3D{{Config: particles.Emitter3DConfig{
			Attractors: []particles.Attractor3D{{Kind: particles.Attractor3DVectorField, Strength: 1, VectorFieldFn: field}},
		}}},
		Attractors: []particles.Attractor3D{{Kind: particles.Attractor3DVectorField, Strength: 1, VectorFieldFn: field}},
	})
	// The definition the emitter was loaded from carries no callbacks.
	defShape := particles.MeshShape3D("rock.glb", nil)
	defShape.EmitFrom = particles.EmitFromVolume
	defShape.Offset = math3d.Vec3{X: 1, Y: 2, Z: 3}
	def := particles.Emitter3DConfig{
		MaxParticles: 8,
		Shape:        defShape,
		Colliders:    []particles.Collider3D{{Kind: particles.Collider3DSDF}, {Kind: particles.Collider3DHeightField}, {Kind: particles.Collider3DRaycast}},
		Attractors:   []particles.Attractor3D{{Kind: particles.Attractor3DVectorField, Strength: 2}},
		SubEmitters:  []particles.SubEmitterRule3D{{Config: particles.Emitter3DConfig{Attractors: []particles.Attractor3D{{Kind: particles.Attractor3DVectorField, Strength: 1}}}}},
	}
	e.ReloadConfig(def)
	if e.MaxParticles != 8 || e.Attractors[0].Strength != 2 {
		t.Fatalf("ReloadConfig did not apply the definition: MaxParticles %d Strength %v", e.MaxParticles, e.Attractors[0].Strength)
	}
	if e.Colliders[0].SDFFunc == nil || e.Colliders[1].HeightField == nil || e.Colliders[2].Raycast == nil {
		t.Fatalf("collider callbacks after ReloadConfig: SDFFunc %v HeightField %v Raycast %v, want all kept", e.Colliders[0].SDFFunc != nil, e.Colliders[1].HeightField != nil, e.Colliders[2].Raycast != nil)
	}
	if e.Attractors[0].VectorFieldFn == nil || e.SubEmitters[0].Config.Attractors[0].VectorFieldFn == nil {
		t.Fatal("VectorFieldFn dropped by ReloadConfig")
	}
	if e.Shape.Surface() != surf || e.Shape.MeshPath() != "rock.glb" {
		t.Fatalf("mesh shape after ReloadConfig = %q surface %p, want rock.glb with the bound surface %p", e.Shape.MeshPath(), e.Shape.Surface(), surf)
	}
	if e.Shape.EmitFrom != defShape.EmitFrom || e.Shape.Offset != defShape.Offset {
		t.Fatalf("mesh shape after ReloadConfig has EmitFrom %v Offset %v, want the definition's %v %v", e.Shape.EmitFrom, e.Shape.Offset, defShape.EmitFrom, defShape.Offset)
	}

	// An entry of another kind, a callback of the definition's own, or another mesh replaces the runtime one.
	own := func(p math3d.Vec3) float32 { return -1 }
	e.ReloadConfig(particles.Emitter3DConfig{
		Shape:     particles.MeshShape3D("tree.glb", nil),
		Colliders: []particles.Collider3D{{Kind: particles.Collider3DSDF, SDFFunc: own}, {Kind: particles.Collider3DPlane}, {Kind: particles.Collider3DRaycast}},
	})
	if e.Shape.Surface() != nil || e.Colliders[1].HeightField != nil || e.Colliders[0].SDFFunc(math3d.Vec3{}) != -1 || e.Colliders[2].Raycast == nil || len(e.Attractors) != 0 {
		t.Fatal("ReloadConfig kept a callback the definition replaced or kept one for an entry of another kind")
	}
}

func TestEffectPlayerKeepsRuntimeColliderAcrossPlayAndParams(t *testing.T) {
	eff := &particles.Effect{
		Emitters3D: []particles.EffectEmitter3D{{
			Config: &particles.Emitter3DConfig{
				MaxParticles: 8, Rate: 60, LifetimeMin: time.Second, LifetimeMax: time.Second, SpeedMin: 1, SpeedMax: 1,
				Colliders: []particles.Collider3D{{Kind: particles.Collider3DRaycast}},
			},
			Bindings: []particles.EffectBinding{{Field: "rate", Param: "rate", Scale: 1, Kind: particles.EffectParamFloat}},
		}},
		Params: map[string]particles.EffectParam{"rate": {Type: particles.EffectParamFloat, Float: 60}},
	}
	p, err := particles.NewEffectPlayer(eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	var calls int
	p.Emitters3D()[0].Colliders[0].Raycast = func(from, to math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
		calls++
		return false, math3d.Vec3{}, math3d.Vec3{}
	}
	p.Play(0, 0)
	if p.Emitters3D()[0].Colliders[0].Raycast == nil {
		t.Fatal("Raycast dropped by Play")
	}
	if err := eff.SetParam("rate", 120.0); err != nil {
		t.Fatalf("SetParam: %v", err)
	}
	p.Update(100 * time.Millisecond)
	em := p.Emitters3D()[0]
	if em.Rate != 120 || em.Colliders[0].Raycast == nil {
		t.Fatalf("after a parameter change Rate = %v, Raycast set %v; want 120 and the callback kept", em.Rate, em.Colliders[0].Raycast != nil)
	}
	before := calls
	p.Update(50 * time.Millisecond)
	if calls == before {
		t.Fatal("the kept Raycast is not the one the game installed: it was not called")
	}
}

func TestEmitter3DVectorFieldFnRunsConcurrentlyOnLargeEmitters(t *testing.T) {
	const n = 40000
	var calls atomic.Int64
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: n, LifetimeMin: 10 * time.Second, LifetimeMax: 10 * time.Second, Shape: particles.Sphere(4), Seed: 4578,
		Attractors: []particles.Attractor3D{{Kind: particles.Attractor3DVectorField, Strength: 1, VectorFieldFn: func(p math3d.Vec3) math3d.Vec3 {
			calls.Add(1)
			return math3d.Vec3{X: p.Z, Z: -p.X}
		}}},
	})
	e.Burst(n)
	if e.Count() != n {
		t.Fatalf("Count = %d, want %d", e.Count(), n)
	}
	for range 3 {
		e.Step(time.Second / 60)
	}
	if got := calls.Load(); got != 3*n {
		t.Fatalf("VectorFieldFn calls = %d, want one per particle per step (%d)", got, 3*n)
	}
}
