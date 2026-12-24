package world3d_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestFoliageWindAndBendYAMLRoundTrip(t *testing.T) {
	const src = `# yaml-language-server: $schema=https://nsgo.games/schemas/foliage.v1.json
version: 1
name: Windy Meadow
layers:
  - name: tall_grass
    mesh: models/grass.glb
    density: 2
    baseMaxDistance: 60
    seed: 17
    wind:
      direction: [0.8, 0.6]
      speed: 2.5
      strength: 0.25
      gustFrequency: 1.4
      gustScale: 0.3
      gustStrength: 0.35
      heightExponent: 2.2
      maxHeight: 1.2
    interactiveBend:
      radius: 0.4
      stiffness: 0.2
      strength: 0.9
    castShadows: false
`
	doc, err := world3d.ParseFoliage([]byte(src))
	if err != nil {
		t.Fatalf("ParseFoliage: %v", err)
	}
	if len(doc.Layers) != 1 {
		t.Fatalf("len(Layers) = %d, want 1", len(doc.Layers))
	}
	ld := doc.Layers[0]
	if ld.Wind == nil || ld.Wind.Direction == nil {
		t.Fatalf("expected Wind and Wind.Direction, got %+v", ld.Wind)
	}
	if *ld.Wind.Direction != [2]float32{0.8, 0.6} || ld.Wind.Speed != 2.5 || ld.Wind.Strength != 0.25 ||
		ld.Wind.GustFrequency != 1.4 || ld.Wind.GustScale != 0.3 || ld.Wind.GustStrength != 0.35 ||
		ld.Wind.HeightExponent != 2.2 || ld.Wind.MaxHeight != 1.2 {
		t.Fatalf("unexpected Wind doc: %+v", ld.Wind)
	}
	if ld.InteractiveBend == nil || ld.InteractiveBend.Radius != 0.4 || ld.InteractiveBend.Stiffness != 0.2 || ld.InteractiveBend.Strength != 0.9 {
		t.Fatalf("unexpected InteractiveBend doc: %+v", ld.InteractiveBend)
	}
	if ld.CastShadows == nil || *ld.CastShadows || ld.CastsShadows() {
		t.Fatalf("expected castShadows=false, got ptr=%v CastsShadows=%v", ld.CastShadows, ld.CastsShadows())
	}

	encoded, err := world3d.EncodeFoliage(doc)
	if err != nil {
		t.Fatalf("EncodeFoliage: %v", err)
	}
	reparsed, err := world3d.ParseFoliage(encoded)
	if err != nil {
		t.Fatalf("ParseFoliage(encoded): %v", err)
	}
	reencoded, err := world3d.EncodeFoliage(reparsed)
	if err != nil {
		t.Fatalf("EncodeFoliage(reparsed): %v", err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("foliage wind/bend YAML did not round-trip deterministically:\n--- first ---\n%s\n--- second ---\n%s", encoded, reencoded)
	}

	// Verify ToLayer -> FoliageLayerToDoc round-trip preserves wind, bend, and castShadows.
	layer, err := ld.ToLayer(world3d.FoliageBuildOptions{})
	if err != nil {
		t.Fatalf("ToLayer: %v", err)
	}
	if layer.Wind.Direction != (math3d.Vec2{X: 0.8, Y: 0.6}) || layer.Wind.Strength != 0.25 || layer.Wind.GustStrength != 0.35 || layer.Wind.HeightExponent != 2.2 || layer.Wind.MaxHeight != 1.2 {
		t.Fatalf("unexpected runtime Wind: %+v", layer.Wind)
	}
	if layer.InteractiveBend.Radius != 0.4 || layer.InteractiveBend.Stiffness != 0.2 || layer.InteractiveBend.Strength != 0.9 {
		t.Fatalf("unexpected runtime InteractiveBend: %+v", layer.InteractiveBend)
	}
	if layer.CastsShadows() {
		t.Fatal("expected runtime layer.CastsShadows() = false")
	}

	backDoc := world3d.FoliageLayerToDoc(layer, ld.Mesh, ld.Material, ld.DensityMap)
	backBytes, err := world3d.EncodeFoliage(&world3d.FoliageDoc{
		Version: world3d.FoliageFormatVersion,
		Name:    doc.Name,
		Layers:  []world3d.FoliageLayerDoc{backDoc},
	})
	if err != nil {
		t.Fatalf("EncodeFoliage(backDoc): %v", err)
	}
	if !bytes.Equal(encoded, backBytes) {
		t.Fatalf("FoliageLayerToDoc round-trip differed:\n--- want ---\n%s\n--- got ---\n%s", encoded, backBytes)
	}

	// Default zero-value layer casts shadows and omits wind/bend in YAML.
	minimal, err := world3d.ParseFoliage([]byte("version: 1\nlayers:\n  - name: fern\n    mesh: models/fern.glb\n    density: 1\n"))
	if err != nil {
		t.Fatalf("ParseFoliage(minimal): %v", err)
	}
	if !minimal.Layers[0].CastsShadows() {
		t.Fatal("omitted castShadows should default to true")
	}
	minLayer, err := minimal.Layers[0].ToLayer(world3d.FoliageBuildOptions{})
	if err != nil {
		t.Fatalf("minimal ToLayer: %v", err)
	}
	if !minLayer.CastsShadows() || minLayer.Wind != (world3d.FoliageWind{}) || minLayer.InteractiveBend != (world3d.FoliageBend{}) {
		t.Fatalf("unexpected defaults for minimal layer: %+v", minLayer)
	}
}

func TestFoliageWindAndBendValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"unknown wind field", "wind: {bogus: 1}", "bogus"},
		{"unknown bend field", "interactiveBend: {bogus: 1}", "bogus"},
		{"zero wind direction", "wind: {direction: [0, 0]}", "layers[0].wind.direction"},
		{"nan wind direction", "wind: {direction: [.nan, 1]}", "layers[0].wind.direction"},
		{"inf wind direction", "wind: {direction: [1, .inf]}", "layers[0].wind.direction"},
		{"negative wind speed", "wind: {speed: -1}", "layers[0].wind.speed"},
		{"nan wind speed", "wind: {speed: .nan}", "layers[0].wind.speed"},
		{"negative wind strength", "wind: {strength: -0.1}", "layers[0].wind.strength"},
		{"inf wind strength", "wind: {strength: .inf}", "layers[0].wind.strength"},
		{"negative gustFrequency", "wind: {gustFrequency: -2}", "layers[0].wind.gustFrequency"},
		{"nan gustFrequency", "wind: {gustFrequency: .nan}", "layers[0].wind.gustFrequency"},
		{"negative gustScale", "wind: {gustScale: -0.5}", "layers[0].wind.gustScale"},
		{"inf gustScale", "wind: {gustScale: -.inf}", "layers[0].wind.gustScale"},
		{"negative gustStrength", "wind: {gustStrength: -0.2}", "layers[0].wind.gustStrength"},
		{"negative heightExponent", "wind: {heightExponent: -1}", "layers[0].wind.heightExponent"},
		{"nan heightExponent", "wind: {heightExponent: .nan}", "layers[0].wind.heightExponent"},
		{"negative maxHeight", "wind: {maxHeight: -0.5}", "layers[0].wind.maxHeight"},
		{"inf maxHeight", "wind: {maxHeight: .inf}", "layers[0].wind.maxHeight"},
		{"negative bend radius", "interactiveBend: {radius: -1}", "layers[0].interactiveBend.radius"},
		{"nan bend radius", "interactiveBend: {radius: .nan}", "layers[0].interactiveBend.radius"},
		{"negative bend stiffness", "interactiveBend: {stiffness: -0.1}", "layers[0].interactiveBend.stiffness"},
		{"stiffness above 1", "interactiveBend: {stiffness: 1.5}", "layers[0].interactiveBend.stiffness"},
		{"nan bend stiffness", "interactiveBend: {stiffness: .nan}", "layers[0].interactiveBend.stiffness"},
		{"negative bend strength", "interactiveBend: {strength: -0.5}", "layers[0].interactiveBend.strength"},
		{"inf bend strength", "interactiveBend: {strength: .inf}", "layers[0].interactiveBend.strength"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			yamlDoc := "version: 1\nlayers:\n  - name: grass\n    mesh: models/grass.glb\n    density: 1\n    " + tc.body + "\n"
			_, err := world3d.ParseFoliage([]byte(yamlDoc))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.want)
			}
		})
	}

	// Terrain-embedded foliage validates wind/bend under foliage[0].* field paths.
	terrainYAML := `version: 1
name: TestTerrain
layers:
  - name: dirt
foliage:
  - name: grass
    mesh: models/grass.glb
    density: 1
    wind:
      strength: -0.5
`
	if _, err := world3d.ParseTerrain([]byte(terrainYAML)); err == nil || !strings.Contains(err.Error(), "foliage[0].wind.strength") {
		t.Fatalf("embedded terrain foliage error = %v, want foliage[0].wind.strength", err)
	}
}

func TestFoliageInstancePhaseDeterministicAndBounded(t *testing.T) {
	hm := world3d.NewHeightmap(17, 17, 1, 2)
	layer := world3d.FoliageLayer{
		Name:            "grass",
		Density:         0.5,
		BaseMaxDistance: 100,
		Seed:            99,
		Instances: []world3d.FoliageInstanceDoc{
			{Position: [2]float32{2, 3}},
			{Position: [2]float32{7, 11}},
		},
	}

	fieldA := world3d.Scatter(hm, layer, math3d.AABB{})
	fieldB := world3d.Scatter(hm, layer, math3d.AABB{})
	camPos := math3d.Vec3{X: 8, Y: 10, Z: 24}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 8, Y: 0, Z: 8}, math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(60), 1, 0.1, 200)
	frustum := math3d.FrustumFromMat4(proj.Mul(view))
	prof := world3d.QualityProfile{DensityScale: 1, MaxDistance: 30, FadeStartRatio: 0.5}

	visA := fieldA.CollectVisible(camPos, frustum, prof, nil)
	visB := fieldB.CollectVisible(camPos, frustum, prof, nil)
	if len(visA) == 0 || len(visA) != len(visB) {
		t.Fatalf("CollectVisible counts = (%d, %d), want equal non-zero", len(visA), len(visB))
	}

	distinctPhases := make(map[uint32]struct{})
	hasPartialFade := false
	for i := range visA {
		if visA[i] != visB[i] {
			t.Fatalf("instance %d not deterministic: %+v != %+v", i, visA[i], visB[i])
		}
		if !(visA[i].Phase >= 0) || !(visA[i].Phase < 2*math.Pi) || math.IsNaN(float64(visA[i].Phase)) {
			t.Fatalf("instance %d phase %v out of [0, 2*pi)", i, visA[i].Phase)
		}
		if !(visA[i].Fade >= 0) || !(visA[i].Fade <= 1) {
			t.Fatalf("instance %d fade %v out of [0, 1]", i, visA[i].Fade)
		}
		if visA[i].Fade > 0 && visA[i].Fade < 1 {
			hasPartialFade = true
		}
		distinctPhases[math.Float32bits(visA[i].Phase)] = struct{}{}
	}
	if len(distinctPhases) < 2 {
		t.Fatalf("expected varied per-instance phases across field, got only %d distinct", len(distinctPhases))
	}
	if !hasPartialFade {
		t.Fatal("expected at least one instance in the distance fade band (0 < Fade < 1)")
	}

	explicitA := layer.ExplicitInstances(hm)
	layer.Seed = 12345
	explicitB := layer.ExplicitInstances(hm)
	if len(explicitA) != 2 || len(explicitB) != 2 {
		t.Fatalf("ExplicitInstances lens = (%d, %d), want 2", len(explicitA), len(explicitB))
	}
	for i := range explicitA {
		if explicitA[i].Phase != explicitB[i].Phase {
			t.Fatalf("explicit instance %d phase changed with Seed: %v != %v", i, explicitA[i].Phase, explicitB[i].Phase)
		}
		if !(explicitA[i].Phase >= 0) || !(explicitA[i].Phase < 2*math.Pi) {
			t.Fatalf("explicit instance %d phase %v out of [0, 2*pi)", i, explicitA[i].Phase)
		}
		if explicitA[i].Fade != 1 {
			t.Fatalf("explicit instance %d fade = %v, want 1", i, explicitA[i].Fade)
		}
	}
	if explicitA[0].Phase == explicitA[1].Phase {
		t.Fatalf("explicit instances at distinct positions unexpectedly shared phase %v", explicitA[0].Phase)
	}
}

func TestFoliageWindLargeDirectionAndCollectOutsideFrustum(t *testing.T) {
	// Large finite wind direction [1e20, 0] must not overflow float32 squared length during validation.
	doc, err := world3d.ParseFoliage([]byte("version: 1\nlayers:\n  - name: grass\n    mesh: models/grass.glb\n    density: 1\n    wind:\n      direction: [1e20, 0]\n      strength: 0.2\n"))
	if err != nil {
		t.Fatalf("ParseFoliage large finite wind direction failed: %v", err)
	}
	if got := *doc.Layers[0].Wind.Direction; got[0] != 1e20 || got[1] != 0 {
		t.Fatalf("large wind direction = %v, want [1e20 0]", got)
	}

	// CollectVisible + CollectOutsideFrustum partition all in-range instances with zero duplicates.
	hm := world3d.NewHeightmap(33, 33, 1, 1)
	hm.Origin = math3d.Vec3{X: -16, Y: 0, Z: -16}
	field := world3d.Scatter(hm, world3d.FoliageLayer{
		Name:            "trees",
		Density:         0.25,
		BaseMaxDistance: 25,
		BoundingRadius:  1.0,
		Seed:            77,
	}, math3d.AABB{})

	camPos := math3d.Vec3{X: 0, Y: 2, Z: 0}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 2, Z: -10}, math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(60), 1, 0.1, 100)
	frustum := math3d.FrustumFromMat4(proj.Mul(view))
	prof := world3d.QualityProfile{DensityScale: 0.75, MaxDistance: 20, FadeStartRatio: 0.5}

	vis := field.CollectVisible(camPos, frustum, prof, nil)
	visCount := len(vis)
	combined := field.CollectOutsideFrustum(camPos, frustum, prof, vis)
	offCount := len(combined) - visCount
	if visCount == 0 || offCount == 0 {
		t.Fatalf("expected both visible (%d) and off-frustum (%d) instances", visCount, offCount)
	}

	// Verify zero overlap between visible and off-frustum partitions.
	seen := make(map[math3d.Mat4]struct{}, len(combined))
	for i, inst := range combined {
		if _, dup := seen[inst.Transform]; dup {
			t.Fatalf("duplicate instance at combined[%d] (visCount=%d)", i, visCount)
		}
		seen[inst.Transform] = struct{}{}
	}

	// Compare union against an all-encompassing orthographic frustum: exact same instance count.
	wideView := math3d.LookAt(math3d.Vec3{X: 0, Y: 50, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	wideProj := math3d.Ortho(-100, 100, -100, 100, 0.1, 200)
	wideFrustum := math3d.FrustumFromMat4(wideProj.Mul(wideView))
	allInRange := field.CollectVisible(camPos, wideFrustum, prof, nil)
	if len(combined) != len(allInRange) {
		t.Fatalf("CollectVisible(%d) + CollectOutsideFrustum(%d) = %d, want exact in-range total %d", visCount, offCount, len(combined), len(allInRange))
	}

	// Steady-state zero heap allocations when reusing the buffer.
	buf := make([]world3d.FoliageInstance, 0, len(combined)+16)
	allocs := testing.AllocsPerRun(50, func() {
		buf = field.CollectVisible(camPos, frustum, prof, buf[:0])
		buf = field.CollectOutsideFrustum(camPos, frustum, prof, buf)
	})
	if allocs != 0 {
		t.Fatalf("CollectVisible+CollectOutsideFrustum steady-state allocs = %v, want 0", allocs)
	}
}
