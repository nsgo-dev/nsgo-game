package scenemodel_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const liquidRuntimeSceneYAML = `version: 4
name: liquid-runtime
layers:
  - name: world
    objects:
      - id: fill-box
        y: 0.25
        scaleX: 0.9
        scaleY: 0.35
        scaleZ: 0.5
      - id: spout
        x: -0.35
        y: 0.8
        scaleX: 0.16
        scaleY: 0.16
        scaleZ: 0.16
      - id: pillar
        x: 0.2
        y: 0.2
        scaleX: 0.2
        scaleY: 0.4
        scaleZ: 0.2
        mesh: box
      - id: tank
        y: 0.5
        scaleX: 1.0
        scaleY: 1.0
        scaleZ: 0.6
        liquidDomain:
          resolution: 14
          stepRate: 24
          substeps: 2
          seed: 7
          vorticity: 0.4
          surfaceTension: 0.02
          fluidDensity: 1000
          boundaries:
            maxX: open
          whitewater:
            enabled: true
            maxParticles: 256
            emitRate: 18
            minSpeed: 0.8
            minVorticity: 2.0
            lifetime: 0.5
          sources:
            - object: fill-box
              shape: box
              mode: fill
            - object: spout
              shape: sphere
              mode: inflow
              velocity: [1.4, -2.0, 0]
              start: 0
              end: 1.0
          obstacles:
            - pillar
`

func TestBuildLiquidDomainsSeekAndCouplePhysics(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(liquidRuntimeSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	domains, err := scenemodel.BuildLiquidDomains(built)
	if err != nil {
		t.Fatalf("BuildLiquidDomains: %v", err)
	}
	if len(domains) != 1 {
		t.Fatalf("BuildLiquidDomains len = %d, want 1", len(domains))
	}
	ld := domains[0]
	if ld.Object != "tank" {
		t.Fatalf("Object = %q, want tank", ld.Object)
	}
	if ld.ParticleCount() == 0 {
		t.Fatal("expected initial fill source to seed liquid particles")
	}

	// Deterministic SeekTime forward & rewind reproduces exact hash.
	ld.SeekTime(500 * time.Millisecond)
	if ld.StepCount() != 12 {
		t.Fatalf("StepCount = %d, want 12", ld.StepCount())
	}
	hAtHalfSec := ld.Sim().Hash()
	ld.SeekTime(750 * time.Millisecond)
	if ld.StepCount() != 18 {
		t.Fatalf("StepCount = %d, want 18", ld.StepCount())
	}
	if ld.WhitewaterCount() == 0 {
		t.Fatal("expected whitewater particles during inflow jet")
	}
	ld.SeekTime(500 * time.Millisecond)
	if ld.Sim().Hash() != hAtHalfSec {
		t.Fatalf("rewind hash 0x%016x != forward hash 0x%016x", ld.Sim().Hash(), hAtHalfSec)
	}

	// Verify two-way physics coupling hook on scenemodel.LiquidDomain.
	ld.Reset()
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{Y: -9.81}
	half := float32(0.1)
	vol := float32(8.0 * float64(half) * float64(half) * float64(half))
	floater := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: half, Y: half, Z: half}}),
		physics3d.Vec3{X: 0, Y: 0.3, Z: 0},
		350*vol,
	))
	coupler := ld.CouplePhysics(w)
	if coupler == nil || ld.Coupler() != coupler {
		t.Fatal("CouplePhysics returned nil coupler")
	}
	for range 12 {
		if err := ld.Step(); err != nil {
			t.Fatalf("Step: %v", err)
		}
		w.Step(time.Second / 24)
	}
	if !(floater.Pos.Y >= 0.05) {
		t.Fatalf("expected coupled buoyant body to float in tank (tank center y=0.5), got y=%.4f", floater.Pos.Y)
	}
}

func TestSmokeDomainObstaclesAndCouplingHook(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireSmokeSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc.Layers[0].Objects[4].SmokeDomain.Resolution = 16
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.SmokeDomains) != 1 {
		t.Fatalf("SmokeDomains len = %d, want 1", len(built.SmokeDomains))
	}
	sd := built.SmokeDomains[0]
	if err := sd.SetDynamicObstacles([]fluid3d.Obstacle{
		fluid3d.ObstacleBox{Center: [3]float32{0, 0, 0}, HalfExtents: [3]float32{0.3, 0.2, 0.3}},
	}); err != nil {
		t.Fatalf("SetDynamicObstacles: %v", err)
	}
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}
	w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}),
		physics3d.Vec3{X: 0, Y: 1.5, Z: 0},
		0.1,
	))
	if sd.CouplePhysics(w) == nil {
		t.Fatal("SmokeDomain.CouplePhysics returned nil")
	}
	sd.SeekTime(250 * time.Millisecond)
	if sd.StepCount() == 0 {
		t.Fatal("expected SmokeDomain to step")
	}
	// Verify custom dynamic obstacle was preserved alongside physics coupling.
	nx, ny, nz := sd.Sim().Dims()
	if !sd.Sim().IsSolid(nx/2, ny/2, nz/2) {
		t.Fatal("expected SmokeDomain.SetDynamicObstacles box to remain solid with CouplePhysics active")
	}
}

func TestLiquidDomainSeekTimeNonCheckpointRewindWithWhitewater(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(liquidRuntimeSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	domains, err := scenemodel.BuildLiquidDomains(built)
	if err != nil {
		t.Fatalf("BuildLiquidDomains: %v", err)
	}
	ld := domains[0]

	// Step 15 (625ms at 24 Hz) is NOT a checkpoint boundary (interval=12), so rewinding
	// from step 18 -> step 15 restores step 12 and re-simulates steps 13..15 including whitewater.
	ld.SeekTime(625 * time.Millisecond)
	if ld.StepCount() != 15 {
		t.Fatalf("StepCount = %d, want 15", ld.StepCount())
	}
	hash15 := ld.Sim().Hash()
	ww15 := ld.WhitewaterCount()
	if ww15 == 0 {
		t.Fatal("expected whitewater particles at step 15")
	}

	ld.SeekTime(750 * time.Millisecond)
	if ld.StepCount() != 18 {
		t.Fatalf("StepCount = %d, want 18", ld.StepCount())
	}

	ld.SeekTime(625 * time.Millisecond)
	if ld.StepCount() != 15 {
		t.Fatalf("rewound StepCount = %d, want 15", ld.StepCount())
	}
	if ld.Sim().Hash() != hash15 || ld.WhitewaterCount() != ww15 {
		t.Fatalf("non-checkpoint rewind mismatch: hash 0x%016x vs 0x%016x, ww %d vs %d",
			ld.Sim().Hash(), hash15, ld.WhitewaterCount(), ww15)
	}
}

func TestLiquidDomainRotatedSceneObstacle(t *testing.T) {
	const rotatedObsYAML = `version: 4
name: rotated-obstacle
layers:
  - name: world
    objects:
      - id: bar
        y: 0.5
        rotY: 0.7853981634
        scaleX: 0.7
        scaleY: 0.4
        scaleZ: 0.1
        mesh: box
      - id: tank
        y: 0.5
        scaleX: 1.0
        scaleY: 1.0
        scaleZ: 1.0
        liquidDomain:
          resolution: 16
          stepRate: 24
          obstacles:
            - bar
`
	doc, err := sceneformat.Parse([]byte(rotatedObsYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	domains, err := scenemodel.BuildLiquidDomains(built)
	if err != nil {
		t.Fatalf("BuildLiquidDomains: %v", err)
	}
	ld := domains[0]
	// A 0.7x0.1 bar rotated +45 deg around Y extends along (cos 45, 0, -sin 45) to ~0.35m from center.
	// Point (0.20, 0, -0.20) lies inside the rotated bar, whereas unrotated tip (0.30, 0, 0) lies outside.
	if d := ld.Sim().ObstacleDistance([3]float32{0.20, 0, -0.20}); !(d < 0) {
		t.Fatalf("expected rotated bar SDF < 0 at (0.20, 0, -0.20), got %v", d)
	}
	if d := ld.Sim().ObstacleDistance([3]float32{0.30, 0, 0}); !(d > 0) {
		t.Fatalf("expected rotated bar SDF > 0 at unrotated axis tip (0.30, 0, 0), got %v", d)
	}
}
