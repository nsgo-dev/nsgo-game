package scenemodel_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestTerrainFoliageOctahedralImpostorIntegration(t *testing.T) {
	hmPNG := flatTerrainHeightmapPNG(t, 33, 4.0) // 128m x 128m flat terrain centered at origin

	const terrainYAML = `version: 1
name: ImpostorForest
heightmap: worlds/terrain.png
cellSize: 4
heightScale: 1
origin: [-64, 0, -64]
chunkSize: 16
layers:
  - name: ground
    color: [0.04, 0.04, 0.04]
foliage:
  - name: pines
    mesh: box
    material: materials/pine.material.yaml
    density: 0.05
    minScale: 2.5
    maxScale: 2.5
    baseMaxDistance: 18
    seed: 99
`
	const matYAML = `type: material
version: 1
baseColor: "#20ee40"
roughness: 0.8
`
	const sceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientColor: "#ffffff"
  ambientIntensity: 0.45
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.4
        light: {kind: directional, color: "#ffffff", intensity: 2.0}
      - id: ground
        terrain: worlds/forest.terrain.yaml
`

	fsys := fstest.MapFS{
		"worlds/terrain.png":           &fstest.MapFile{Data: hmPNG},
		"worlds/forest.terrain.yaml":   &fstest.MapFile{Data: []byte(terrainYAML)},
		"materials/pine.material.yaml": &fstest.MapFile{Data: []byte(matYAML)},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.TerrainList) != 1 || len(built.TerrainList[0].Foliage) != 1 {
		t.Fatalf("expected 1 terrain with 1 foliage layer, got terrains=%d", len(built.TerrainList))
	}
	terrain := built.TerrainList[0]
	fl := terrain.Foliage[0]
	fl.Quality = world3d.QualityProfile{DensityScale: 1, MaxDistance: 18, FadeStartRatio: 0.9}

	// Place camera outside the terrain looking across it from z = +90 toward z = -20.
	// Nearest terrain edge is at z = +64 (26m away > BaseMaxDistance 18m), so WITHOUT impostors
	// zero full-3D trees are drawn, while WITH impostors (max 180m) the distant forest renders!
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 10, Z: 90}, math3d.DegToRad(50), 1, 0.5, 300)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3Up())

	const size = 96
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	// 1. Render without impostor tier: trees beyond 18m vanish.
	imgNoImp := renderSoftFrame(t, sr, renderer, cam, core.RGB(0x000000))
	greenNoImp, _ := countGreenPixels(imgNoImp, 0, size)
	if greenNoImp != 0 {
		t.Fatalf("expected 0 green tree pixels beyond BaseMaxDistance without impostors, got %d", greenNoImp)
	}

	// 2. Bake octahedral impostor from TerrainFoliage parts and enable the impostor tier.
	atlas, err := fl.BakeImpostor(render3d.ImpostorBakeOptions{
		Mode:     render3d.ImpostorHemiOctahedral,
		GridSize: 4,
		CellSize: 24,
	})
	if err != nil {
		t.Fatalf("TerrainFoliage.BakeImpostor: %v", err)
	}
	if fl.ImpostorAtlas != atlas {
		t.Fatal("BakeImpostor did not assign fl.ImpostorAtlas")
	}
	fl.Field.Layer.ImpostorEnabled = true
	fl.Field.Layer.ImpostorStartDistance = 18
	fl.Field.Layer.ImpostorCrossFadeWidth = 4
	fl.Field.Layer.ImpostorMaxDistance = 180

	// 3. Render with impostor tier active: distant forest is now drawn in 1 instanced draw call!
	meshes, imps := fl.Field.CollectVisibleTiers(cam.Pos, math3d.FrustumFromMat4(cam.ViewProj()), fl.Quality, nil, nil)
	var atlasOpaque, atlasGreen int
	for y := range atlas.AtlasSize() {
		for x := range atlas.AtlasSize() {
			c := atlas.Albedo.NRGBAAt(x, y)
			if c.A > 128 {
				atlasOpaque++
				if int(c.G) > int(c.R)+50 {
					atlasGreen++
				}
			}
		}
	}
	imgWithImp := renderSoftFrame(t, sr, renderer, cam, core.RGB(0x000000))
	greenWithImp, _ := countGreenPixels(imgWithImp, 0, size)
	if greenWithImp < 80 {
		var maxR, maxG, maxB uint8
		var nonZero int
		for y := range size {
			for x := range size {
				c := imgWithImp.RGBAAt(x, y)
				if c.R > 0 || c.G > 0 || c.B > 0 {
					nonZero++
				}
				if c.R > maxR {
					maxR = c.R
				}
				if c.G > maxG {
					maxG = c.G
				}
				if c.B > maxB {
					maxB = c.B
				}
			}
		}
		t.Fatalf("expected visible distant forest impostors, got green=%d (total=%d meshes=%d imps=%d atlasOpaque=%d atlasGreen=%d nonZero=%d maxRGB=(%d,%d,%d))", greenWithImp, fl.Field.TotalCount(), len(meshes), len(imps), atlasOpaque, atlasGreen, nonZero, maxR, maxG, maxB)
	}

	// 4. Verify RebuildFoliage preserves runtime impostor distance settings.
	if err := terrain.RebuildFoliage(); err != nil {
		t.Fatalf("RebuildFoliage: %v", err)
	}
	if !fl.Field.Layer.HasImpostor() || fl.Field.Layer.ImpostorMaxDistance != 180 {
		t.Fatalf("RebuildFoliage lost impostor config: %+v", fl.Field.Layer)
	}

	// 5. Verify BuildImpostorInstancesFromFoliage bridge helper.
	worldShift := math3d.Translate(math3d.Vec3{X: 10, Y: 2, Z: -5})
	builtInst := scenemodel.BuildImpostorInstancesFromFoliage(worldShift, []world3d.FoliageImpostorInstance{
		{Transform: math3d.Translate(math3d.Vec3{X: 1, Y: 0, Z: 2}), Fade: 0.4, CrossFadeIn: true},
	}, nil)
	if len(builtInst) != 1 || !builtInst[0].Position.ApproxEqual(math3d.Vec3{X: 11, Y: 2, Z: -3}, 1e-4) || builtInst[0].Fade != 0.4 || !builtInst[0].DitherInvert {
		t.Fatalf("BuildImpostorInstancesFromFoliage = %+v", builtInst)
	}

	// 6. Verify Renderer.Close releases all impostor GPU resources without leaks.
	if err := renderer.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
		t.Fatalf("GPU resource leak after scenemodel.Renderer.Close: tex %d->%d buf %d->%d", baseTexBytes, afterTexBytes, baseBufBytes, afterBufBytes)
	}
}
