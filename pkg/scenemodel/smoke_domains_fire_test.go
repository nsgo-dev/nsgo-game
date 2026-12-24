package scenemodel_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// buildSmokeScene parses and builds src, returning the built scene and its only smoke domain.
func buildSmokeScene(t *testing.T, src string) (*scenemodel.Built, *scenemodel.SmokeDomain) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.SmokeDomains) != 1 {
		t.Fatalf("len(SmokeDomains) = %d, want 1", len(built.SmokeDomains))
	}
	return built, built.SmokeDomains[0]
}

// domainToSource returns the matrix SmokeDomain hands fluid3d for a source object, inv(sourceWorld) * domainWorld.
func domainToSource(t *testing.T, built *scenemodel.Built, domain, source string) [16]float32 {
	t.Helper()
	inv, ok := built.Objects[source].WorldMatrix().Inverse()
	if !ok {
		t.Fatalf("source %q world matrix is singular", source)
	}
	return [16]float32(inv.Mul(built.Objects[domain].WorldMatrix()))
}

func assertSameGrids(t *testing.T, step int, got, want *fluid3d.Domain) {
	t.Helper()
	if got.Hash() != want.Hash() {
		t.Fatalf("step %d: scene domain hash 0x%016x != direct fluid3d hash 0x%016x", step, got.Hash(), want.Hash())
	}
	if !slices.Equal(got.Density(), want.Density()) || !slices.Equal(got.Temperature(), want.Temperature()) ||
		!slices.Equal(got.Fuel(), want.Fuel()) || !slices.Equal(got.Flame(), want.Flame()) {
		t.Fatalf("step %d: scene domain grids differ from direct fluid3d grids", step)
	}
}

// The domain is listed before its source object, so this also checks that sources resolve regardless of document order.
const replaceSourceSceneYAML = `version: 4
name: held-source
layers:
  - name: world
    objects:
      - id: domain
        y: 1
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        smokeDomain:
          resolution: 16
          seed: 3
          buoyancy: 0.5
          dissipation: 0.4
          pressureIterations: 12
          sources:
            - object: emitter
              shape: box
              mode: replace
              density: 0.7
              temperature: 0.4
              velocity: [0, 0.3, 0]
      - id: emitter
        y: 0.6
        scaleX: 0.6
        scaleY: 0.6
        scaleZ: 0.6
`

func TestSmokeDomainReplaceSourceMatchesFluid3D(t *testing.T) {
	built, sd := buildSmokeScene(t, replaceSourceSceneYAML)
	if sd.Sources[0] != built.Objects["emitter"] {
		t.Fatal("source listed after its domain did not resolve to the emitter node")
	}
	if got := sd.Sim().Config().PressureIterations; got != 12 {
		t.Fatalf("fluid3d PressureIterations = %d, want 12 from pressureIterations", got)
	}

	direct, err := fluid3d.NewDomain(fluid3d.Config{
		Resolution:         16,
		Size:               [3]float32{2, 2, 2},
		Seed:               3,
		Boundary:           fluid3d.BoundaryOpen,
		Buoyancy:           0.5,
		Dissipation:        0.4,
		PressureIterations: 12,
	})
	if err != nil {
		t.Fatalf("fluid3d.NewDomain: %v", err)
	}
	src := fluid3d.Source{
		Shape:          fluid3d.SourceBox,
		Mode:           fluid3d.EmitReplace,
		DomainToSource: domainToSource(t, built, "domain", "emitter"),
		Density:        0.7,
		Temperature:    0.4,
		Velocity:       [3]float32{0, 0.3, 0},
	}
	// The emitter's center sits at domain-local y = (0.6 - 1) / 2 = -0.2, so its cell is well inside the box.
	nx, ny, nz := direct.Dims()
	center := nx/2 + nx*(int((0.5-0.2)*float32(ny))+ny*(nz/2))

	stepDur := time.Second / 24
	for step := 1; step <= 10; step++ {
		sd.SeekTime(time.Duration(step) * stepDur)
		direct.Step(src)
		if sd.StepCount() != step {
			t.Fatalf("SeekTime stepped to %d, want %d", sd.StepCount(), step)
		}
		assertSameGrids(t, step, sd.Sim(), direct)
		if d := sd.Sim().Density()[center]; !(d >= 0.7) {
			t.Fatalf("step %d: replace source cell density = %v, want held at >= 0.7", step, d)
		}
		if temp := sd.Sim().Temperature()[center]; !(temp >= 0.4) {
			t.Fatalf("step %d: replace source cell temperature = %v, want held at >= 0.4", step, temp)
		}
	}
}

const fuelFireSmokeSceneYAML = `version: 4
name: burning
layers:
  - name: world
    objects:
      - id: domain
        y: 1
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        smokeDomain:
          resolution: 16
          seed: 9
          heatBuoyancy: 1.5
          cooling: 0.5
          fire:
            ignition: 0.3
            reactionSpeed: 4
            flameSmoke: 0.6
            flameHeat: 1.2
          sources:
            - object: burner
              shape: sphere
              temperature: 1
              fuel: 5
              end: 0.25
      - id: burner
        y: 0.5
        scaleX: 0.6
        scaleY: 0.6
        scaleZ: 0.6
`

func TestSmokeDomainFuelSourceBurnsLikeFluid3D(t *testing.T) {
	built, sd := buildSmokeScene(t, fuelFireSmokeSceneYAML)
	cfg := sd.Sim().Config()
	if !cfg.FireEnabled() || cfg.ReactionSpeed != 4 || cfg.FlameSmoke != 0.6 || cfg.FlameHeat != 1.2 || cfg.Ignition != 0.3 {
		t.Fatalf("fluid3d fire config = reactionSpeed %v flameSmoke %v flameHeat %v ignition %v, want 4, 0.6, 1.2, 0.3", cfg.ReactionSpeed, cfg.FlameSmoke, cfg.FlameHeat, cfg.Ignition)
	}

	direct, err := fluid3d.NewDomain(fluid3d.Config{
		Resolution:    16,
		Size:          [3]float32{2, 2, 2},
		Seed:          9,
		Boundary:      fluid3d.BoundaryOpen,
		HeatBuoyancy:  1.5,
		Cooling:       0.5,
		ReactionSpeed: 4,
		FlameSmoke:    0.6,
		FlameHeat:     1.2,
		Ignition:      0.3,
	})
	if err != nil {
		t.Fatalf("fluid3d.NewDomain: %v", err)
	}
	src := fluid3d.Source{
		Shape:          fluid3d.SourceSphere,
		DomainToSource: domainToSource(t, built, "domain", "burner"),
		Temperature:    1,
		Fuel:           5,
	}

	sum := func(v []float32) float64 {
		var s float64
		for _, x := range v {
			s += float64(x)
		}
		return s
	}
	stepDur := time.Second / 24
	var fuelAtCutoff float64
	for step := 1; step <= 18; step++ {
		sd.SeekTime(time.Duration(step) * stepDur)
		// The source ends at 0.25 s, so it is inactive from the step that starts after 6 steps (t = 0.25 s).
		if float32(step-1)/24 < 0.25 {
			direct.Step(src)
		} else {
			direct.Step()
		}
		assertSameGrids(t, step, sd.Sim(), direct)
		if step == 6 {
			fuelAtCutoff = sum(sd.Sim().Fuel())
		}
	}
	if !(fuelAtCutoff > 0) {
		t.Fatal("the fuel source injected no fuel")
	}
	if fuelNow := sum(sd.Sim().Fuel()); !(fuelNow < fuelAtCutoff) {
		t.Fatalf("fuel total %v after the source stopped, want below %v as it burns", fuelNow, fuelAtCutoff)
	}
	// The source injects no smoke of its own (rate 0), so all density comes from burning fuel.
	if total := sd.Sim().TotalDensity(); !(total > 0) {
		t.Fatalf("total density = %v, want flame smoke from the burning fuel", total)
	}
	if flame := sum(sd.Sim().Flame()); !(flame > 0) {
		t.Fatal("flame grid is empty, want a burning front")
	}
}
