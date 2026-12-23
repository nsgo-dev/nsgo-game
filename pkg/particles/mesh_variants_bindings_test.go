package particles_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

func TestMeshPassVariantsDeterministicAndWeighted(t *testing.T) {
	raw := `version: 1
seed: 42
rate: 0
bursts:
  - time: 0s
    count: 60
maxParticles: 64
lifetimeMin: 2s
lifetimeMax: 2s
speedMin: 1
speedMax: 2
drawPasses:
  - kind: mesh
    meshPaths:
      - meshes/rock_a.glb
      - meshes/rock_b.glb
      - meshes/rock_c.glb
    meshWeights:
      - 1
      - 2
      - 3
`
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(raw))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	// Round-trip check.
	encoded, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	cfg2, err := particles.UnmarshalConfig3DYAML(encoded)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML round-trip: %v", err)
	}
	if !slices.Equal(cfg2.DrawPasses[0].MeshPaths, []string{"meshes/rock_a.glb", "meshes/rock_b.glb", "meshes/rock_c.glb"}) {
		t.Fatalf("round-trip MeshPaths = %v", cfg2.DrawPasses[0].MeshPaths)
	}
	if !slices.Equal(cfg2.DrawPasses[0].MeshWeights, []float32{1, 2, 3}) {
		t.Fatalf("round-trip MeshWeights = %v", cfg2.DrawPasses[0].MeshWeights)
	}

	e1 := particles.NewEmitter3D(cfg)
	e2 := particles.NewEmitter3D(cfg2)
	e1.Step(16 * time.Millisecond)
	e2.Step(16 * time.Millisecond)

	idx1 := e1.AppendMeshInstanceIndices(nil, cfg.DrawPasses[0])
	idx2 := e2.AppendMeshInstanceIndices(nil, cfg2.DrawPasses[0])
	if len(idx1) != 60 {
		t.Fatalf("len(indices) = %d, want 60", len(idx1))
	}
	if !slices.Equal(idx1, idx2) {
		t.Fatalf("packed mesh indices diverged for fixed seed")
	}
	var counts [3]int
	for _, vi := range idx1 {
		if vi < 0 || vi >= 3 {
			t.Fatalf("variant index %d out of range [0, 3)", vi)
		}
		counts[vi]++
	}
	if counts[0] == 0 || counts[1] == 0 || counts[2] == 0 {
		t.Fatalf("expected all 3 mesh variants to be chosen, got counts=%v", counts)
	}
	buckets := e1.AppendMeshInstancesByVariant(nil, cfg.DrawPasses[0])
	if len(buckets) != 3 {
		t.Fatalf("len(buckets) = %d, want 3", len(buckets))
	}
	for i := range 3 {
		got := len(buckets[i]) / particles.ParticleMeshInstanceStride
		if got != counts[i] {
			t.Fatalf("bucket[%d] instances = %d, want %d", i, got, counts[i])
		}
	}
}

func TestMeshPassVariantsValidation(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "both_meshPath_and_meshPaths",
			yaml: "version: 1\ndrawPasses:\n  - kind: mesh\n    meshPath: a.glb\n    meshPaths: [b.glb]\n",
		},
		{
			name: "weights_without_meshPaths",
			yaml: "version: 1\ndrawPasses:\n  - kind: mesh\n    meshPath: a.glb\n    meshWeights: [1]\n",
		},
		{
			name: "weights_length_mismatch",
			yaml: "version: 1\ndrawPasses:\n  - kind: mesh\n    meshPaths: [a.glb, b.glb]\n    meshWeights: [1]\n",
		},
		{
			name: "negative_weight",
			yaml: "version: 1\ndrawPasses:\n  - kind: mesh\n    meshPaths: [a.glb, b.glb]\n    meshWeights: [1, -1]\n",
		},
		{
			name: "zero_weight_sum",
			yaml: "version: 1\ndrawPasses:\n  - kind: mesh\n    meshPaths: [a.glb, b.glb]\n    meshWeights: [0, 0]\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestEffectBindings3DTurbulenceTrailAndVec2(t *testing.T) {
	raw := `version: 1
emitters:
  - config:
      rate: 0
      bursts:
        - time: 0s
          count: 4
      maxParticles: 16
      lifetimeMin: 1s
      lifetimeMax: 1s
      shape:
        kind: circle
        radius: 1
        offset: {param: shift}
emitters3d:
  - config:
      seed: 7
      rate: 0
      bursts:
        - time: 0s
          count: 4
      maxParticles: 16
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 2
      speedMax: 2
      turbulence:
        strength: {param: turb}
        scale: 1
        speed: 1
      trail:
        mode: ribbon
        lifetime: {param: trailLife}
        minDistance: 0.01
        width: {param: trailW}
        maxPoints: 16
params:
  shift:
    type: vec2
    vec2: [10, 20]
  turb:
    type: float
    float: 0
  trailLife:
    type: float
    float: 0.5
  trailW:
    type: float
    float: 0.2
`
	eff, err := particles.UnmarshalEffectYAML([]byte(raw))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	// Round-trip check.
	encoded, err := particles.MarshalEffectYAML(eff)
	if err != nil {
		t.Fatalf("MarshalEffectYAML: %v", err)
	}
	eff2, err := particles.UnmarshalEffectYAML(encoded)
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML round-trip: %v", err)
	}

	// Verify vec2 binding drives 2D shape.offset.
	if err := eff2.SetParamValue("shift", []any{100.0, -50.0}); err != nil {
		t.Fatalf("SetParamValue(shift): %v", err)
	}
	p2, err := particles.NewEffectPlayer(&eff2, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	p2.Play(0, 0)
	p2.Update(16 * time.Millisecond)
	em2 := p2.Emitters()[0]
	if em2.Shape.Offset != (math2d.Vec2{X: 100, Y: -50}) {
		t.Fatalf("2D shape.offset = %+v, want {100, -50}", em2.Shape.Offset)
	}

	// Verify 3D turbulence strength and trail width change the simulation when set.
	runSim := func(turbStrength, trailWidth float64) (math3d.Vec3, float32) {
		eCopy := eff2
		eCopy.Params = map[string]particles.EffectParam{}
		for k, v := range eff2.Params {
			eCopy.Params[k] = v
		}
		if err := eCopy.SetParamValue("turb", turbStrength); err != nil {
			t.Fatalf("SetParamValue(turb): %v", err)
		}
		if err := eCopy.SetParamValue("trailW", trailWidth); err != nil {
			t.Fatalf("SetParamValue(trailW): %v", err)
		}
		pl, err := particles.NewEffectPlayer(&eCopy, particles.EffectFiles{})
		if err != nil {
			t.Fatalf("NewEffectPlayer: %v", err)
		}
		pl.Play(0, 0)
		for range 10 {
			pl.Update(50 * time.Millisecond)
		}
		em3 := pl.Emitters3D()[0]
		if em3.Count() == 0 {
			t.Fatal("expected live 3D particles")
		}
		if em3.Trail == nil {
			t.Fatal("expected non-nil 3D trail")
		}
		return em3.ParticleWorldPos(0), em3.Trail.Width
	}

	pos0, w0 := runSim(0, 0.2)
	pos1, w1 := runSim(15, 1.5)
	if pos0 == pos1 {
		t.Fatalf("turbulence strength binding did not change 3D particle position: %+v", pos0)
	}
	if w0 != 0.2 || w1 != 1.5 {
		t.Fatalf("trail width binding = (%v, %v), want (0.2, 1.5)", w0, w1)
	}
}

func TestEffectBindings3DClampingAndDurationOverflow(t *testing.T) {
	raw := `version: 1
emitters3d:
  - config:
      rate: 0
      maxParticles: 4
      lifetimeMin: 1s
      lifetimeMax: 1s
      collisionRadius: {param: colRad}
      colliders:
        - kind: plane
          position: {x: 0, y: 0, z: 0}
          normal: {x: 0, y: 1, z: 0}
          friction: {param: fric}
          lifetimeLoss: {param: lifeLoss}
          minKillSpeed: {param: killSpd}
      trail:
        mode: tube
        lifetime: {param: trailLife}
        radialSegments: {param: segs}
params:
  colRad:
    type: float
    float: 0.5
  fric:
    type: float
    float: 0.5
  lifeLoss:
    type: float
    float: 0.2
  killSpd:
    type: float
    float: 1
  trailLife:
    type: float
    float: 0.5
  segs:
    type: int
    int: 6
`
	eff, err := particles.UnmarshalEffectYAML([]byte(raw))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	// Extreme float32 duration must clamp to MaxInt64 instead of overflowing negative to 0.
	if err := eff.SetParamValue("trailLife", float64(1e20)); err != nil {
		t.Fatalf("SetParamValue(trailLife): %v", err)
	}
	if err := eff.SetParamValue("colRad", -3.0); err != nil {
		t.Fatalf("SetParamValue(colRad): %v", err)
	}
	if err := eff.SetParamValue("fric", 2.5); err != nil {
		t.Fatalf("SetParamValue(fric): %v", err)
	}
	if err := eff.SetParamValue("lifeLoss", -0.5); err != nil {
		t.Fatalf("SetParamValue(lifeLoss): %v", err)
	}
	if err := eff.SetParamValue("killSpd", -10.0); err != nil {
		t.Fatalf("SetParamValue(killSpd): %v", err)
	}
	if err := eff.SetParamValue("segs", 100); err != nil {
		t.Fatalf("SetParamValue(segs): %v", err)
	}

	pl, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	pl.Play(0, 0)
	pl.Update(16 * time.Millisecond)

	em := pl.Emitters3D()[0]
	if em.Trail.Lifetime <= 0 {
		t.Fatalf("extreme trail.lifetime overflowed to %v, want positive clamped duration", em.Trail.Lifetime)
	}
	if em.CollisionRadius != 0 {
		t.Fatalf("collisionRadius = %v, want 0", em.CollisionRadius)
	}
	if em.Colliders[0].Friction != 1 {
		t.Fatalf("colliders[0].friction = %v, want 1", em.Colliders[0].Friction)
	}
	if em.Colliders[0].LifetimeLoss != 0 {
		t.Fatalf("colliders[0].lifetimeLoss = %v, want 0", em.Colliders[0].LifetimeLoss)
	}
	if em.Colliders[0].MinKillSpeed != 0 {
		t.Fatalf("colliders[0].minKillSpeed = %v, want 0", em.Colliders[0].MinKillSpeed)
	}
	if em.Trail.RadialSegments != 32 {
		t.Fatalf("trail.radialSegments = %d, want 32", em.Trail.RadialSegments)
	}
	// Low radialSegments clamps to 3.
	if err := eff.SetParamValue("segs", 1); err != nil {
		t.Fatalf("SetParamValue(segs=1): %v", err)
	}
	pl.Update(16 * time.Millisecond)
	if em.Trail.RadialSegments != 3 {
		t.Fatalf("trail.radialSegments = %d, want 3", em.Trail.RadialSegments)
	}
}
