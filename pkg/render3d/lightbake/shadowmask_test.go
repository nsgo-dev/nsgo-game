package lightbake_test

import (
	"bytes"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestBakeShadowmaskDirectNoDoubleCountAndStaticOcclusion(t *testing.T) {
	// Horizontal floor [-4, 4] x [-4, 4] at y=0 with a tall static occluder box centered at (0, 1, 0).
	floorMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	boxMesh, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatalf("PrimitiveMesh(box): %v", err)
	}
	floorWorld := math3d.Scale(math3d.Vec3{X: 8, Y: 1, Z: 8})
	// Pillar sits at x=0, z=0, height 2 (y in [0, 2]), width 1.6 in X and Z.
	pillarWorld := math3d.Translate(math3d.Vec3{X: 0, Y: 1, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.6, Y: 2, Z: 1.6}))

	mixedSun := lightbake.ShadowmaskLight{
		ID: "mixed_sun",
		Light: lightbake.StaticLight{
			Kind:      lightbake.LightDirectional,
			Direction: math3d.Vec3{X: 0.6, Y: -0.8, Z: 0}.Norm(), // shines toward +X, -Y -> casts shadow onto +X side of pillar
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 4.0,
		},
	}

	scene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{
			{
				Object:   "floor",
				Mesh:     floorMesh,
				World:    floorWorld,
				Material: lightbake.Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}},
				HasUV2:   false,
			},
			{
				Object:   "pillar",
				Mesh:     boxMesh,
				World:    pillarWorld,
				Material: lightbake.Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.2, Z: 0.1}},
				HasUV2:   false,
			},
		},
	}

	opts := lightbake.DefaultOptions()
	opts.Resolution = 64
	opts.TexelsPerUnit = 4
	opts.Samples = 8
	opts.DirectOnly = true
	opts.Denoise = lightbake.DenoiseNone
	opts.GenerateProbeGrid = false

	low, smAtlases, err := lightbake.BakeShadowmask(scene, []lightbake.ShadowmaskLight{mixedSun}, opts)
	if err != nil {
		t.Fatalf("BakeShadowmask(DirectOnly): %v", err)
	}
	if len(low.Atlases) == 0 || len(smAtlases) != len(low.Atlases) {
		t.Fatalf("unexpected atlases=%d shadowmasks=%d", len(low.Atlases), len(smAtlases))
	}

	// With DirectOnly=true and NO static lights or sky, mixed light must NOT contribute direct diffuse to irradiance!
	var maxIrr float32
	for _, c := range low.Atlases[0].Irradiance {
		maxIrr = max(maxIrr, max(c.X, max(c.Y, c.Z)))
	}
	if maxIrr > 1e-4 {
		t.Errorf("DirectOnly mixed light leaked direct irradiance into lightmap: maxIrr=%v (want 0)", maxIrr)
	}

	// Shadowmask R channel must have both occluded (~0) and lit (~1) valid texels; unused G/B/A channels must stay 1.0.
	sm := &smAtlases[0]
	if len(sm.Lights) != 1 || sm.Lights[0] != "mixed_sun" {
		t.Fatalf("shadowmask lights = %v, want [mixed_sun]", sm.Lights)
	}
	occludedCount, litCount := 0, 0
	for i, v := range sm.Valid {
		if !v {
			continue
		}
		m := sm.Mask[i]
		if m[0] < 0.1 {
			occludedCount++
		} else if m[0] > 0.9 {
			litCount++
		}
		if m[1] < 0.99 || m[2] < 0.99 || m[3] < 0.99 {
			t.Fatalf("unused shadowmask channels at texel %d = %v, want [*, 1, 1, 1]", i, m)
		}
	}
	if occludedCount == 0 || litCount == 0 {
		t.Errorf("expected both occluded and lit shadowmask texels: occluded=%d lit=%d", occludedCount, litCount)
	}

	// With indirect bounces enabled (Bounces=2, DirectOnly=false), mixed light MUST contribute indirect GI bounce to irradiance!
	optsBounce := opts
	optsBounce.DirectOnly = false
	optsBounce.Bounces = 2
	optsBounce.Samples = 16
	lowBounce, _, err := lightbake.BakeShadowmask(scene, []lightbake.ShadowmaskLight{mixedSun}, optsBounce)
	if err != nil {
		t.Fatalf("BakeShadowmask(Bounces=2): %v", err)
	}
	var sumBounce float32
	for i, v := range lowBounce.Atlases[0].Valid {
		if v {
			c := lowBounce.Atlases[0].Irradiance[i]
			sumBounce += c.X + c.Y + c.Z
		}
	}
	if sumBounce <= 0.01 {
		t.Errorf("expected mixed light indirect GI bounce in irradiance lightmap, got sum=%v", sumBounce)
	}
}

func TestBakeSceneMixedWritesShadowmaskAndDirectionalSidecar(t *testing.T) {
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 6
        scaleZ: 6
        lightmap:
          static: true
      - id: pillar
        x: 0
        y: 1
        z: 0
        mesh: box
        scaleX: 1.2
        scaleY: 2
        scaleZ: 1.2
        lightmap:
          static: true
      - id: sun_mixed
        y: 4
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.0
          shadows: true
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 32
	opts.TexelsPerUnit = 3
	opts.Samples = 8
	opts.Bounces = 1
	opts.Directional = true
	opts.GenerateProbeGrid = false

	res, err := lightbake.BakeScene(doc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/mixed.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	if res.Sidecar == nil || len(res.Sidecar.Atlases) == 0 {
		t.Fatalf("expected non-empty sidecar atlases")
	}
	a := res.Sidecar.Atlases[0]
	if a.DirectionalPath == "" {
		t.Errorf("expected DirectionalPath to be populated")
	}
	if a.ShadowmaskPath == "" {
		t.Fatalf("expected ShadowmaskPath to be populated")
	}
	if len(a.ShadowmaskLights) != 1 || a.ShadowmaskLights[0] != "sun_mixed" {
		t.Errorf("ShadowmaskLights = %v, want [sun_mixed]", a.ShadowmaskLights)
	}
	smBytes, ok := res.Files[a.ShadowmaskPath]
	if !ok || len(smBytes) == 0 {
		t.Fatalf("missing shadowmask PNG %q in BakeResult.Files", a.ShadowmaskPath)
	}
	img, err := png.Decode(bytes.NewReader(smBytes))
	if err != nil {
		t.Fatalf("png.Decode(shadowmask): %v", err)
	}
	if img.Bounds().Dx() != a.Width || img.Bounds().Dy() != a.Height {
		t.Errorf("shadowmask PNG size = %v, want %dx%d", img.Bounds(), a.Width, a.Height)
	}

	// Verify sidecar YAML parses cleanly through strict ParseLightmapSidecar.
	sidecarBytes := res.Files[res.SidecarPath]
	parsed, err := render3d.ParseLightmapSidecar(sidecarBytes)
	if err != nil {
		t.Fatalf("ParseLightmapSidecar: %v", err)
	}
	if parsed.Atlases[0].ShadowmaskPath != a.ShadowmaskPath {
		t.Errorf("parsed ShadowmaskPath = %q, want %q", parsed.Atlases[0].ShadowmaskPath, a.ShadowmaskPath)
	}
}

func TestBakeSceneMixedHiddenObjectBeforeLight(t *testing.T) {
	// A hidden object placed BEFORE a bake: mixed light in the same layer must not abort mixed light detection.
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: hidden_prop
        visible: false
        mesh: box
        x: 5
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        lightmap:
          static: true
      - id: sun_mixed
        rotX: -0.9
        light:
          kind: directional
          intensity: 2.5
          shadows: true
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 16
	opts.Samples = 4
	opts.DirectOnly = true
	opts.GenerateProbeGrid = false

	res, err := lightbake.BakeScene(doc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/hidden_first.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	a := res.Sidecar.Atlases[0]
	if a.ShadowmaskPath == "" || len(a.ShadowmaskLights) != 1 || a.ShadowmaskLights[0] != "sun_mixed" {
		t.Fatalf("hidden sibling aborted mixed light detection: ShadowmaskPath=%q ShadowmaskLights=%v", a.ShadowmaskPath, a.ShadowmaskLights)
	}
}

func TestBakeSceneMixedPriorityCapAndDeterministicRepeat(t *testing.T) {
	// 5 mixed lights: 2 point lights, 1 shadowed directional light (listed later), 2 spot lights.
	// Shadowed directional must be prioritized ahead of local lights and ShadowmaskLights capped at 4.
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        lightmap:
          static: true
      - id: pt_a
        x: -1
        y: 1.5
        light:
          kind: point
          intensity: 4
          range: 6
          bake: mixed
      - id: pt_b
        x: 1
        y: 1.5
        light:
          kind: point
          intensity: 4
          range: 6
          bake: mixed
      - id: sun_shadow
        rotX: -0.9
        light:
          kind: directional
          intensity: 3
          shadows: true
          bake: mixed
      - id: sp_a
        z: -1
        y: 2
        rotX: -1.57
        light:
          kind: spot
          intensity: 5
          range: 6
          outerCone: 45
          bake: mixed
      - id: sp_b
        z: 1
        y: 2
        rotX: -1.57
        light:
          kind: spot
          intensity: 5
          range: 6
          outerCone: 45
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 16
	opts.Samples = 4
	opts.Bounces = 1
	opts.Directional = true
	opts.Seed = 42
	opts.GenerateProbeGrid = false

	res1, err := lightbake.BakeScene(doc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/cap.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene #1: %v", err)
	}
	res2, err := lightbake.BakeScene(doc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/cap.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene #2: %v", err)
	}
	a := res1.Sidecar.Atlases[0]
	if len(a.ShadowmaskLights) != 4 {
		t.Fatalf("ShadowmaskLights count = %d (%v), want 4", len(a.ShadowmaskLights), a.ShadowmaskLights)
	}
	if a.ShadowmaskLights[0] != "sun_shadow" {
		t.Errorf("expected shadowed directional sun_shadow in channel 0, got %v", a.ShadowmaskLights)
	}
	// Repeat bake must be byte-identical across every emitted file.
	if len(res1.Files) != len(res2.Files) {
		t.Fatalf("file counts differ across repeat bakes: %d vs %d", len(res1.Files), len(res2.Files))
	}
	for k, d1 := range res1.Files {
		d2, ok := res2.Files[k]
		if !ok || !bytes.Equal(d1, d2) {
			t.Errorf("repeat bake file %q is not deterministic", k)
		}
	}
}

func TestBakeShadowmaskPointSpotOcclusionAndBoundaries(t *testing.T) {
	floorMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	boxMesh, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatalf("PrimitiveMesh(box): %v", err)
	}
	scene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{
			{
				Object:   "floor",
				Mesh:     floorMesh,
				World:    math3d.Scale(math3d.Vec3{X: 10, Y: 1, Z: 10}),
				Material: lightbake.Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}},
			},
			{
				Object:   "blocker",
				Mesh:     boxMesh,
				World:    math3d.Translate(math3d.Vec3{X: 0, Y: 0.75, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5})),
				Material: lightbake.Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}},
			},
		},
	}
	// Short-range point light at (-2, 1.5, 0) (range 4) and narrow spot at (0, 3, -2) aiming straight down (outer cone 30 deg).
	mixed := []lightbake.ShadowmaskLight{
		{
			ID: "pt_short",
			Light: lightbake.StaticLight{
				Kind:      lightbake.LightPoint,
				Position:  math3d.Vec3{X: -2, Y: 1.5, Z: 0},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 6,
				Range:     4.0,
			},
		},
		{
			ID: "sp_narrow",
			Light: lightbake.StaticLight{
				Kind:           lightbake.LightSpot,
				Position:       math3d.Vec3{X: 0, Y: 2.0, Z: -2.0},
				Direction:      math3d.Vec3{X: 0, Y: -0.7, Z: 0.7}.Norm(),
				Color:          math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity:      8,
				Range:          8.0,
				InnerConeAngle: 0.2,
				OuterConeAngle: 0.55,
			},
		},
		{
			ID: "soft_sun",
			Light: lightbake.StaticLight{
				Kind:      lightbake.LightDirectional,
				Direction: math3d.Vec3{X: 0.5, Y: -0.866, Z: 0}.Norm(),
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 3,
				Angle:     0.12, // soft directional cone
			},
		},
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 64
	opts.TexelsPerUnit = 4
	opts.Samples = 8
	opts.DirectOnly = true
	opts.Denoise = lightbake.DenoiseNone
	opts.GenerateProbeGrid = false

	_, smAtlases, err := lightbake.BakeShadowmask(scene, mixed, opts)
	if err != nil {
		t.Fatalf("BakeShadowmask: %v", err)
	}
	sm := &smAtlases[0]
	for ch := range 3 {
		occluded, lit := 0, 0
		for i, ok := range sm.Valid {
			if !ok {
				continue
			}
			v := sm.Mask[i][ch]
			if v < 0 || v > 1 {
				t.Fatalf("channel %d texel %d out of [0,1]: %v", ch, i, v)
			}
			if v < 0.25 {
				occluded++
			} else if v > 0.95 {
				lit++
			}
		}
		if occluded == 0 || lit == 0 {
			t.Errorf("channel %d (%s) expected both occluded and lit/out-of-range texels: occluded=%d lit=%d", ch, sm.Lights[ch], occluded, lit)
		}
	}
}

func TestBakeShadowmaskValidationRejectsBadLights(t *testing.T) {
	floorMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	scene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{{
			Object: "floor",
			Mesh:   floorMesh,
			World:  math3d.Mat4Identity(),
		}},
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 16
	opts.DirectOnly = true
	opts.GenerateProbeGrid = false

	goodSun := lightbake.StaticLight{Kind: lightbake.LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1}
	cases := []struct {
		name  string
		mixed []lightbake.ShadowmaskLight
	}{
		{"empty_id", []lightbake.ShadowmaskLight{{ID: "", Light: goodSun}}},
		{"duplicate_id", []lightbake.ShadowmaskLight{{ID: "sun", Light: goodSun}, {ID: "sun", Light: goodSun}}},
		{"area_light", []lightbake.ShadowmaskLight{{ID: "panel", Light: lightbake.StaticLight{Kind: lightbake.LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Width: 1, Height: 1, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2}}}},
	}
	for _, tc := range cases {
		if _, _, err := lightbake.BakeShadowmask(scene, tc.mixed, opts); err == nil {
			t.Errorf("BakeShadowmask(%s) succeeded, want error", tc.name)
		}
	}
}
