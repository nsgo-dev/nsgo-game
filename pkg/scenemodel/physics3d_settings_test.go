package scenemodel_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestBuildPhysicsPerSceneGravityAndSettings(t *testing.T) {
	parseAndBuild := func(t *testing.T, physBlock string) *scenemodel.Built {
		t.Helper()
		src := "version: 4\n" + physBlock + `dataLayers:
  - name: gameplay
    state: active
  - name: dormant
    state: loaded
layers:
  - name: main
    objects:
      - id: crate
        dataLayers: [gameplay]
        y: 10
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 1
          collider3d:
            version: 1
            shape: box
      - id: sleeper
        dataLayers: [dormant]
        y: 20
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 1
          collider3d:
            version: 1
            shape: box
`
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("scenemodel.Build: %v", err)
		}
		return built
	}

	projSettings := (&project.File{
		Physics: &project.Physics{
			Gravity3D:          &project.Vec3{Y: -9.81},
			SolverIterations3D: 10,
		},
	}).PhysicsSettings()

	t.Run("zero gravity keeps dynamic body floating even with data layers", func(t *testing.T) {
		built := parseAndBuild(t, "physics3d:\n  gravity: [0, 0, 0]\n")
		phys, err := scenemodel.BuildPhysics(built, projSettings, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		if phys.World.Gravity != (physics3d.Vec3{}) {
			t.Fatalf("World.Gravity = %v, want {0 0 0}", phys.World.Gravity)
		}
		if phys.World.SolverIterations != 10 {
			t.Fatalf("World.SolverIterations = %d, want 10 from project", phys.World.SolverIterations)
		}
		if _, hasDormant := phys.Bodies["sleeper"]; hasDormant {
			t.Fatal("dormant object should not have a physics body")
		}
		if err := phys.SeekTo(time.Second); err != nil {
			t.Fatalf("SeekTo: %v", err)
		}
		pos := built.Objects["crate"].WorldTransform().Pos
		if !(math.Abs(float64(pos.X)) <= 1e-4) || !(math.Abs(float64(pos.Y-10)) <= 1e-4) || !(math.Abs(float64(pos.Z)) <= 1e-4) {
			t.Fatalf("crate moved in zero gravity: %v, want (0, 10, 0)", pos)
		}
	})

	t.Run("lunar gravity falls slower than earth gravity", func(t *testing.T) {
		lunarBuilt := parseAndBuild(t, "physics3d:\n  gravity: [0, -1.62, 0]\n  solverIterations: 12\n  substeps: 6\n  fixedStep: 0.01\n")
		lunarPhys, err := scenemodel.BuildPhysics(lunarBuilt, projSettings, nil)
		if err != nil {
			t.Fatalf("lunar BuildPhysics: %v", err)
		}
		if lunarPhys.World.Gravity != (physics3d.Vec3{Y: -1.62}) {
			t.Fatalf("lunar Gravity = %v, want {0 -1.62 0}", lunarPhys.World.Gravity)
		}
		if lunarPhys.World.SolverIterations != 12 || lunarPhys.World.Substeps != 6 {
			t.Fatalf("lunar solverIterations=%d substeps=%d, want 12, 6", lunarPhys.World.SolverIterations, lunarPhys.World.Substeps)
		}

		earthBuilt := parseAndBuild(t, "")
		earthPhys, err := scenemodel.BuildPhysics(earthBuilt, projSettings, nil)
		if err != nil {
			t.Fatalf("earth BuildPhysics: %v", err)
		}
		if earthPhys.World.Gravity != (physics3d.Vec3{Y: -9.81}) {
			t.Fatalf("earth Gravity = %v, want {0 -9.81 0}", earthPhys.World.Gravity)
		}

		if err := lunarPhys.SeekTo(time.Second); err != nil {
			t.Fatalf("lunar SeekTo: %v", err)
		}
		if err := earthPhys.SeekTo(time.Second); err != nil {
			t.Fatalf("earth SeekTo: %v", err)
		}
		lunarY := lunarBuilt.Objects["crate"].WorldTransform().Pos.Y
		earthY := earthBuilt.Objects["crate"].WorldTransform().Pos.Y
		// After 1s from y=10: lunar falls ~0.81m (y ≈ 9.19), earth falls ~4.90m (y ≈ 5.10).
		if !(lunarY < 9.9) || !(lunarY > 8.5) {
			t.Fatalf("lunar crate Y = %v after 1s, expected around 9.19", lunarY)
		}
		if !(earthY < 6.0) {
			t.Fatalf("earth crate Y = %v after 1s, expected around 5.10", earthY)
		}
		if !(lunarY > earthY) {
			t.Fatalf("expected lunar crate (%v) higher than earth crate (%v)", lunarY, earthY)
		}
	})
}
