package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func smoothRangeTerrain(v, edge0, edge1 float32) float32 {
	t := math3d.Clamp((v-edge0)/max(edge1-edge0, 1e-5), 0, 1)
	return t * t * (3 - 2*t)
}

func bumpedNormalMapTerrain(size, cells int, strength float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			u := (float64(x) + 0.5) / float64(size) * float64(cells)
			v := (float64(y) + 0.5) / float64(size) * float64(cells)
			fx := (u-math.Floor(u))*2 - 1
			fy := (v-math.Floor(v))*2 - 1
			sx := math.Sin(fx * math.Pi * 0.5)
			sy := math.Sin(fy * math.Pi * 0.5)
			nx := sx * strength
			ny := -sy * strength
			nz := 1.0
			inv := 1.0 / math.Sqrt(nx*nx+ny*ny+nz*nz)
			r := uint8(math.Round((nx*inv*0.5 + 0.5) * 255))
			g := uint8(math.Round((ny*inv*0.5 + 0.5) * 255))
			b := uint8(math.Round((nz*inv*0.5 + 0.5) * 255))
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

// buildFourLayerAlpineTerrainFS builds a complete virtual project containing the
// exact 4-layer alpine terrain (grass, dirt, triplanar rock cliffs, snow peaks)
// used by render3d's terrain_four_layer.png golden test, written as real YAML
// and PNG files plus a scene YAML placing the terrain and occluding monolith.
func buildFourLayerAlpineTerrainFS(t *testing.T) (fstest.MapFS, *world3d.Heightmap, []byte) {
	t.Helper()
	const cols, rows = 49, 49
	const cellSize = float32(0.5)
	const heightScale = float32(6.5)
	half := float32(cols-1) * cellSize * 0.5

	heights := make([]float32, cols*rows)
	for r := range rows {
		for c := range cols {
			u := float64(c) / float64(cols-1)
			v := float64(r) / float64(rows-1)
			x := (u - 0.5) * 2.0
			z := (v - 0.5) * 2.0

			peak1 := 0.85 * math.Exp(-((x+0.52)*(x+0.52)+(z+0.42)*(z+0.42))/0.22)
			peak2 := 0.92 * math.Exp(-((x-0.55)*(x-0.55)+(z+0.35)*(z+0.35))/0.25)
			hill := 0.35 * math.Exp(-((x+0.15)*(x+0.15)+(z-0.38)*(z-0.38))/0.30)
			ridge := 0.14 * (0.5 + 0.5*math.Sin(x*3.6)*math.Cos(z*2.8))
			h := min(peak1+peak2+hill+ridge, 1.0)
			heights[r*cols+c] = float32(h)
		}
	}

	hm := &world3d.Heightmap{
		Cols:        cols,
		Rows:        rows,
		CellSize:    cellSize,
		HeightScale: heightScale,
		Origin:      math3d.Vec3{X: -half, Y: 0, Z: -half},
		Heights:     heights,
	}

	const sw, sh = 64, 64
	splat0 := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	span := float32(cols-1) * cellSize
	for py := range sh {
		v := (float32(py) + 0.5) / float32(sh)
		wz := hm.Origin.Z + v*span
		for px := range sw {
			u := (float32(px) + 0.5) / float32(sw)
			wx := hm.Origin.X + u*span
			wy, _ := hm.HeightAt(wx, wz)
			normY := wy / heightScale
			n := hm.NormalAt(wx, wz)

			snowW := smoothRangeTerrain(normY, 0.56, 0.76)
			rockW := smoothRangeTerrain(1-n.Y, 0.12, 0.34) * (1 - snowW*0.7)
			trailCenter := float32(math.Sin(float64(v)*math.Pi*1.8) * 0.14)
			trailDist := float32(math.Abs(float64((u - 0.5) - trailCenter)))
			dirtW := (1 - smoothRangeTerrain(trailDist, 0.05, 0.14)) * (1 - snowW) * (1 - rockW)
			grassW := max(float32(0), 1-snowW-rockW-dirtW)

			total := grassW + dirtW + rockW + snowW
			if total <= 1e-6 {
				grassW, total = 1, 1
			}
			splat0.SetNRGBA(px, py, color.NRGBA{
				R: uint8(math.Round(float64(grassW/total) * 255)),
				G: uint8(math.Round(float64(dirtW/total) * 255)),
				B: uint8(math.Round(float64(rockW/total) * 255)),
				A: uint8(math.Round(float64(snowW/total) * 255)),
			})
		}
	}

	const ts = 32
	makeNoiseTex := func(base [3]float64, amp float64, seed int) (*image.NRGBA, *image.Gray) {
		alb := image.NewNRGBA(image.Rect(0, 0, ts, ts))
		hImg := image.NewGray(image.Rect(0, 0, ts, ts))
		for y := range ts {
			for x := range ts {
				fx := float64(x) / float64(ts) * 2 * math.Pi
				fy := float64(y) / float64(ts) * 2 * math.Pi
				p := 0.5 + 0.25*math.Sin(fx*2+float64(seed)) + 0.25*math.Cos(fy*3-float64(seed)*1.3)
				p += 0.15 * math.Sin((fx+fy)*4+float64(seed)*0.7)
				if p < 0 {
					p = 0
				} else if p > 1 {
					p = 1
				}
				delta := (p - 0.5) * amp
				r := uint8(math.Round(math.Max(0, math.Min(1, base[0]+delta)) * 255))
				g := uint8(math.Round(math.Max(0, math.Min(1, base[1]+delta)) * 255))
				b := uint8(math.Round(math.Max(0, math.Min(1, base[2]+delta)) * 255))
				alb.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
				hImg.SetGray(x, y, color.Gray{Y: uint8(math.Round(p * 255))})
			}
		}
		return alb, hImg
	}

	grassAlb, grassH := makeNoiseTex([3]float64{0.26, 0.52, 0.20}, 0.14, 1)
	dirtAlb, dirtH := makeNoiseTex([3]float64{0.52, 0.36, 0.22}, 0.16, 2)
	rockAlb, rockH := makeNoiseTex([3]float64{0.44, 0.45, 0.48}, 0.20, 3)
	snowAlb, snowH := makeNoiseTex([3]float64{0.92, 0.95, 0.99}, 0.08, 4)

	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}

	rough := func(v float32) *float32 { return &v }
	uv := func(u, v float32) *[2]float32 { return &[2]float32{u, v} }
	origin := [3]float32{-half, 0, -half}
	size := [2]int{cols, rows}
	tdoc := &world3d.TerrainDoc{
		Version:             world3d.TerrainFormatVersion,
		Name:                "Alpine",
		Size:                &size,
		Heightmap:           "worlds/alpine_height.png",
		CellSize:            cellSize,
		HeightScale:         heightScale,
		Origin:              &origin,
		ChunkSize:           24,
		SplatMaps:           []string{"worlds/alpine_splat0.png"},
		HeightBlendContrast: 0.55,
		Triplanar: &world3d.TerrainTriplanarDoc{
			Enabled:        true,
			SlopeThreshold: render3d.DefaultTerrainTriplanarSlope,
			SlopeBlend:     render3d.DefaultTerrainTriplanarBlend,
			Sharpness:      render3d.DefaultTerrainTriplanarSharp,
			Scale:          render3d.DefaultTerrainTriplanarScale,
		},
		Layers: []world3d.TerrainLayerDoc{
			{
				Name:      "grass",
				Albedo:    "textures/grass_albedo.png",
				Normal:    "textures/grass_normal.png",
				Height:    "textures/grass_height.png",
				Roughness: rough(0.88),
				UVScale:   uv(10, 10),
			},
			{
				Name:       "dirt",
				Albedo:     "textures/dirt_albedo.png",
				Normal:     "textures/dirt_normal.png",
				Height:     "textures/dirt_height.png",
				Roughness:  rough(0.92),
				UVScale:    uv(8, 8),
				HeightBias: -0.05,
			},
			{
				Name:       "rock",
				Albedo:     "textures/rock_albedo.png",
				Normal:     "textures/rock_normal.png",
				Height:     "textures/rock_height.png",
				Roughness:  rough(0.80),
				UVScale:    uv(6, 6),
				HeightBias: 0.10,
			},
			{
				Name:       "snow",
				Albedo:     "textures/snow_albedo.png",
				Normal:     "textures/snow_normal.png",
				Height:     "textures/snow_height.png",
				Roughness:  rough(0.48),
				UVScale:    uv(7, 7),
				HeightBias: 0.05,
			},
		},
	}
	terrainYAML, err := world3d.EncodeTerrain(tdoc)
	if err != nil {
		t.Fatalf("EncodeTerrain: %v", err)
	}

	pillarY, _ := hm.HeightAt(2.2, 2.0)
	sx, sy, sz := float32(1.2), float32(4.8), float32(1.2)
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Alpine Valley",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "ground",
					Terrain: "worlds/alpine.terrain.yaml",
				},
				{
					ID:       "monolith",
					Mesh:     "box",
					Material: "materials/monolith.material.yaml",
					X:        2.2,
					Y:        pillarY + 2.2,
					PosZ:     2.0,
					ScaleX:   &sx,
					ScaleY:   &sy,
					ScaleZ:   &sz,
				},
			},
		}},
	}
	sceneYAML, err := sceneformat.Encode(sceneDoc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}

	monolithMat := "type: material\nversion: 1\nname: monolith\nbaseColor: \"#dad0c5\"\nroughness: 0.75\nmetallic: 0\n"
	fsys := fstest.MapFS{
		"worlds/alpine.terrain.yaml":       {Data: terrainYAML},
		"worlds/alpine_height.png":         {Data: hmPNG},
		"worlds/alpine_splat0.png":         {Data: encodePNG(t, splat0)},
		"textures/grass_albedo.png":        {Data: encodePNG(t, grassAlb)},
		"textures/grass_normal.png":        {Data: encodePNG(t, bumpedNormalMapTerrain(ts, 4, 0.35))},
		"textures/grass_height.png":        {Data: encodePNG(t, grassH)},
		"textures/dirt_albedo.png":         {Data: encodePNG(t, dirtAlb)},
		"textures/dirt_normal.png":         {Data: encodePNG(t, bumpedNormalMapTerrain(ts, 3, 0.45))},
		"textures/dirt_height.png":         {Data: encodePNG(t, dirtH)},
		"textures/rock_albedo.png":         {Data: encodePNG(t, rockAlb)},
		"textures/rock_normal.png":         {Data: encodePNG(t, bumpedNormalMapTerrain(ts, 2, 0.70))},
		"textures/rock_height.png":         {Data: encodePNG(t, rockH)},
		"textures/snow_albedo.png":         {Data: encodePNG(t, snowAlb)},
		"textures/snow_normal.png":         {Data: encodePNG(t, bumpedNormalMapTerrain(ts, 4, 0.20))},
		"textures/snow_height.png":         {Data: encodePNG(t, snowH)},
		"materials/monolith.material.yaml": {Data: []byte(monolithMat)},
		"scenes/alpine.scene.yaml":         {Data: sceneYAML},
	}
	return fsys, hm, sceneYAML
}

// TestSceneTerrainFourLayerGoldenFullAndNoGPUCompute verifies acceptance #1:
// a scene with a terrain object renders matching terrain_four_layer.png's
// materials through scenemodel.Build + scenemodel.Renderer under both full and
// NoGPUCompute profiles.
func TestSceneTerrainFourLayerGoldenFullAndNoGPUCompute(t *testing.T) {
	const w, h = 192, 128
	fsys, _, sceneYAML := buildFourLayerAlpineTerrainFS(t)

	doc, err := sceneformat.Parse(sceneYAML)
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0.5, Y: 10.5, Z: 16.5},
		math3d.DegToRad(44),
		float32(w)/float32(h),
		0.2,
		80,
	)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2.0, Z: -1.5}, math3d.Vec3Up())

	sunDir := math3d.Vec3{X: -0.60, Y: -0.82, Z: -0.35}.Norm()
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.22, Y: 0.25, Z: 0.30}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: sunDir, Color: math3d.Vec3{X: 1.0, Y: 0.96, Z: 0.88}, Intensity: 2.8},
			{Direction: math3d.Vec3{X: 0.5, Y: -0.7, Z: 0.5}.Norm(), Color: math3d.Vec3{X: 0.55, Y: 0.65, Z: 0.80}, Intensity: 0.45},
		},
	}

	// 1. Render on offscreen software GPU and verify against golden and render3d's terrain_four_layer.png materials.
	world := scene3d.NewScene()
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if built.Terrains["ground"] == nil || built.Terrains["ground"].LOD == nil {
		t.Fatalf("expected built.Terrains[\"ground\"] with LOD, got %+v", built.Terrains)
	}

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "alpine-scene",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	if _, err := r.Prepare(cam, rig); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x6ea0d4),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	swImg := image.NewRGBA(sr.Image().Bounds())
	copy(swImg.Pix, sr.Image().Pix)
	assertReference(t, gametest.GoldenPath("", "scene_terrain_four_layer"), swImg)

	// Verify the scene-rendered terrain matches render3d's terrain_four_layer.png materials across
	// grass, dirt, rock, and snow regions (excluding the monolith shadow area since this pass uses
	// Prepare without shadow maps; the unshadowed terrain pixels match render3d's TerrainMaterial).
	refPath := filepath.Join("..", "render3d", "testdata", "golden", "terrain_four_layer.png")
	refFile, err := os.Open(refPath)
	if err != nil {
		t.Fatalf("open render3d reference %s: %v", refPath, err)
	}
	defer refFile.Close()
	refDecoded, err := png.Decode(refFile)
	if err != nil {
		t.Fatalf("decode %s: %v", refPath, err)
	}
	refBounds := refDecoded.Bounds()
	if refBounds.Dx() != w || refBounds.Dy() != h {
		t.Fatalf("reference size %dx%d != %dx%d", refBounds.Dx(), refBounds.Dy(), w, h)
	}
	matchedPixels := 0
	totalPixels := w * h
	for y := range h {
		for x := range w {
			a := swImg.RGBAAt(x, y)
			br, bg, bb, _ := refDecoded.At(refBounds.Min.X+x, refBounds.Min.Y+y).RGBA()
			dr := absInt(int(a.R) - int(br>>8))
			dg := absInt(int(a.G) - int(bg>>8))
			db := absInt(int(a.B) - int(bb>>8))
			if dr <= 12 && dg <= 12 && db <= 12 {
				matchedPixels++
			}
		}
	}
	matchRatio := float64(matchedPixels) / float64(totalPixels)
	if !(matchRatio >= 0.85) {
		t.Fatalf("scene terrain matched only %.1f%% of terrain_four_layer.png pixels (want >= 85%%)", matchRatio*100)
	}

	// 2. Verify live mounted gpu.View rendering on both Full and NoGPUCompute profiles.
	profiles := []struct {
		name        string
		opts        []nsgotest.Option
		wantCluster bool
	}{
		{name: "full", wantCluster: true},
		{name: "no-gpu-compute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}, wantCluster: false},
	}

	var fullShot, noComputeShot *image.RGBA
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			w2 := scene3d.NewScene()
			b2, err := scenemodel.Build(doc, w2.Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			var rend *scenemodel.Renderer
			var initErr error
			drew := false

			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "terrain-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						rend, initErr = scenemodel.NewRenderer(cx, d, b2, scenemodel.RendererOptions{
							Label:       "terrain-" + prof.name,
							DepthFormat: gpu.FormatDepth24Plus,
							Retained:    true,
						})
					},
					OnFrame: func(f *gpu.Frame) {
						if rend == nil {
							return
						}
						fw, fh := f.Size()
						rend.SetViewport(float32(fw), float32(fh))
						if _, err := rend.Prepare(cam, rig); err != nil {
							t.Errorf("Prepare: %v", err)
							return
						}
						pass := f.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: core.RGB(0x6ea0d4),
							}},
							DepthStencil: &gpu.DepthStencilAttachment{
								DepthLoadOp:  gpu.LoadClear,
								DepthStoreOp: gpu.StoreDiscard,
								ClearDepth:   1.0,
							},
						})
						rend.Draw(pass)
						pass.End()
						f.Submit()
						drew = true
					},
				})
			}, opts...)
			app.Advance(16 * time.Millisecond)
			if initErr != nil {
				t.Fatalf("NewRenderer (%s): %v", prof.name, initErr)
			}
			if !drew {
				t.Fatalf("gpu.View did not draw on %s profile", prof.name)
			}
			if gotCluster := !rend.ClusteredLights().IsFallback(); gotCluster != prof.wantCluster {
				t.Fatalf("%s profile clustered=%v, want %v", prof.name, gotCluster, prof.wantCluster)
			}
			shot, err := app.GPUReadPixels("id:terrain-view")
			if err != nil {
				t.Fatalf("GPUReadPixels (%s): %v", prof.name, err)
			}
			if prof.name == "full" {
				fullShot = shot
			} else {
				noComputeShot = shot
			}
			assertReference(t, gametest.GoldenPath("", "scene_terrain_four_layer"), shot)
		})
	}

	if fullShot != nil && noComputeShot != nil {
		if !bytes.Equal(fullShot.Pix, noComputeShot.Pix) {
			// Allow tiny floating-point rounding between clustered and fallback paths.
			maxDiff := 0
			for i := range fullShot.Pix {
				if d := absInt(int(fullShot.Pix[i]) - int(noComputeShot.Pix[i])); d > maxDiff {
					maxDiff = d
				}
			}
			if maxDiff > 2 {
				t.Fatalf("full vs NoGPUCompute max channel diff = %d, want <= 2", maxDiff)
			}
		}
	}
}

func TestSceneTerrainFoliageInstancingFullAndNoGPUCompute(t *testing.T) {
	const w, h = 96, 72
	hm := world3d.NewHeightmap(9, 9, 1, 2)
	hm.Origin = math3d.Vec3{X: -4, Y: 0, Z: -4}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}

	makeFS := func(withFoliage bool) fstest.MapFS {
		foliageBlock := ""
		if withFoliage {
			foliageBlock = `foliage:
  - name: shrubs
    mesh: box
    material: materials/shrub.material.yaml
    density: 0.5
    minScale: 0.6
    maxScale: 0.9
    baseMaxDistance: 50
    seed: 7
    instances:
      - position: [0, 0]
        scale: 1.4
`
		}
		terrainYAML := `version: 1
name: Meadow
cellSize: 1
heightScale: 2
origin: [-4, 0, -4]
heightmap: worlds/meadow_height.png
layers:
  - name: dirt
    color: [0.45, 0.32, 0.20]
` + foliageBlock
		return fstest.MapFS{
			"worlds/meadow.terrain.yaml":    {Data: []byte(terrainYAML)},
			"worlds/meadow_height.png":      {Data: hmPNG},
			"materials/shrub.material.yaml": {Data: []byte("type: material\nversion: 1\nname: shrub\nbaseColor: \"#22cc44\"\nroughness: 0.8\n")},
		}
	}

	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/meadow.terrain.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4.5, Z: 7.5}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 60)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.5, Z: 0}, math3d.Vec3Up())
	rig := render3d.LightRig{
		Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 0.35, Y: 0.35, Z: 0.35}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{X: -0.4, Y: -0.9, Z: -0.3}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2.5}},
	}

	renderProfile := func(t *testing.T, withFoliage bool, extra ...nsgotest.Option) (*scenemodel.Built, *image.RGBA) {
		t.Helper()
		world := scene3d.NewScene()
		built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(makeFS(withFoliage)))
		if err != nil {
			t.Fatalf("Build(foliage=%v): %v", withFoliage, err)
		}
		var rend *scenemodel.Renderer
		var initErr error
		opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, extra...)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "foliage-view",
				Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(d *gpu.Device) {
					rend, initErr = scenemodel.NewRenderer(cx, d, built, scenemodel.RendererOptions{
						DepthFormat: gpu.FormatDepth24Plus,
					})
				},
				OnFrame: func(f *gpu.Frame) {
					if rend == nil {
						return
					}
					rend.SetViewport(w, h)
					if _, err := rend.Prepare(cam, rig); err != nil {
						t.Errorf("Prepare: %v", err)
						return
					}
					pass := f.BeginRenderPass(gpu.RenderPassDesc{
						ColorAttachments: []gpu.ColorAttachment{{
							LoadOp:     gpu.LoadClear,
							StoreOp:    gpu.StoreStore,
							ClearColor: core.RGB(0x5588bb),
						}},
						DepthStencil: &gpu.DepthStencilAttachment{
							DepthLoadOp:  gpu.LoadClear,
							DepthStoreOp: gpu.StoreDiscard,
							ClearDepth:   1.0,
						},
					})
					rend.Draw(pass)
					pass.End()
					f.Submit()
				},
			})
		}, opts...)
		app.Advance(16 * time.Millisecond)
		if initErr != nil {
			t.Fatalf("NewRenderer: %v", initErr)
		}
		shot, err := app.GPUReadPixels("id:foliage-view")
		if err != nil {
			t.Fatalf("GPUReadPixels: %v", err)
		}
		return built, shot
	}

	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{name: "full"},
		{name: "no-gpu-compute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			_, bareImg := renderProfile(t, false, prof.opts...)
			built, foliageImg := renderProfile(t, true, prof.opts...)
			tr := built.Terrains["ground"]
			if tr == nil || len(tr.Foliage) != 1 || tr.Foliage[0].Field.TotalCount() == 0 {
				t.Fatalf("expected scattered foliage layer on terrain, got %+v", tr)
			}
			greenDiff := 0
			for y := range h {
				for x := range w {
					a := bareImg.RGBAAt(x, y)
					b := foliageImg.RGBAAt(x, y)
					if int(b.G)-int(a.G) > 30 && int(b.G) > int(b.R)+20 {
						greenDiff++
					}
				}
			}
			if greenDiff < 30 {
				t.Fatalf("%s: expected visible green foliage instances over brown terrain, only %d green pixels differed", prof.name, greenDiff)
			}
		})
	}
}

func TestSceneTerrainHeightfieldColliderSharesHeightmap(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 2, 10)
	for i := range hm.Heights {
		hm.Heights[i] = 0.3 // world Y = 3.0
	}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	fsys := fstest.MapFS{
		"worlds/hills_height.png":   {Data: hmPNG},
		"worlds/hills.terrain.yaml": {Data: []byte("version: 1\nname: Hills\ncellSize: 2\nheightScale: 10\nheightmap: worlds/hills_height.png\nlayers:\n  - name: grass\n")},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "ground",
					Terrain: "worlds/hills.terrain.yaml",
					Components: map[string]any{
						"collider3d": map[string]any{"version": 1, "shape": "heightfield"},
					},
				},
				{
					ID:   "sphere",
					X:    6,
					Y:    8,
					PosZ: 6,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.5},
					},
				},
			},
		}},
	}

	assets := scenemodel.NewAssets(fsys)
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	assetsHM, err := assets.Terrain("worlds/hills.terrain.yaml")
	if err != nil {
		t.Fatalf("assets.Terrain: %v", err)
	}
	if built.Terrains["ground"].Heightmap != assetsHM {
		t.Fatal("scenemodel.Build and Assets.Terrain did not share the same *world3d.Heightmap instance")
	}

	builtScene, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	physRes := struct {
		sceneformat.AtlasMap
		*scenemodel.Assets
	}{Assets: assets}
	ps, err := sceneformat.BuildPhysics(builtScene, nil, physRes)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	for range 150 {
		ps.Step(time.Second / 60)
	}
	body := ps.Bodies3D["sphere"]
	// Ground height is 3.0, sphere radius is 0.5 -> resting Y ~3.5.
	if !(math.Abs(float64(body.Pos.Y-3.5)) <= 0.15) {
		t.Fatalf("sphere resting Y = %.3f, want ~3.5", body.Pos.Y)
	}
}

func TestSceneTerrainLiveChunkAndSplatUpdatesWithoutRebuild(t *testing.T) {
	const w, h = 96, 72
	hm := world3d.NewHeightmap(17, 17, 1, 8)
	hm.Origin = math3d.Vec3{X: -8, Y: 0, Z: -8}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	splat := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			splat.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 0})
		}
	}
	terrainYAML := `version: 1
name: Live
cellSize: 1
heightScale: 8
origin: [-8, 0, -8]
chunkSize: 8
heightmap: worlds/live_height.png
splatMaps:
  - worlds/live_splat0.png
layers:
  - name: grass
    color: [0.15, 0.70, 0.18]
  - name: redrock
    color: [0.85, 0.18, 0.12]
`
	fsys := fstest.MapFS{
		"worlds/live.terrain.yaml": {Data: []byte(terrainYAML)},
		"worlds/live_height.png":   {Data: hmPNG},
		"worlds/live_splat0.png":   {Data: encodePNG(t, splat)},
	}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: ground\n        terrain: worlds/live.terrain.yaml\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	tr := built.Terrains["ground"]

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 11}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 60)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())
	rig := render3d.LightRig{
		Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 0.35, Y: 0.35, Z: 0.35}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{X: -0.4, Y: -0.9, Z: -0.3}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2.5}},
	}

	renderFrame := func() *image.RGBA {
		r.SetViewport(w, h)
		if _, err := r.Prepare(cam, rig); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x5588bb)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		img := image.NewRGBA(sr.Image().Bounds())
		copy(img.Pix, sr.Image().Pix)
		return img
	}

	before := renderFrame()

	// Raise a hill in the center and paint redrock on top, without recreating Renderer.
	for row := 5; row <= 11; row++ {
		for col := 5; col <= 11; col++ {
			tr.Heightmap.Heights[row*tr.Heightmap.Cols+col] = 0.65
		}
	}
	tr.InvalidateWorldRect(-3, -3, 3, 3)

	painted := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	copy(painted.Pix, splat.Pix)
	for y := 4; y < 12; y++ {
		for x := 4; x < 12; x++ {
			painted.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 0})
		}
	}
	tr.SetSplatMaps(painted, nil)

	after := renderFrame()

	redShifted := 0
	for y := range h {
		for x := range w {
			a := before.RGBAAt(x, y)
			b := after.RGBAAt(x, y)
			if int(b.R)-int(a.R) > 40 && int(a.G)-int(b.G) > 30 {
				redShifted++
			}
		}
	}
	if redShifted < 40 {
		t.Fatalf("expected live sculpt+splat update to turn center redrock, only %d pixels changed", redShifted)
	}

	// Regression: replacing tr.LOD in place restarts chunk revisions at 1; Renderer must
	// drop cached chunk GPU buffers instead of aliasing stale revisions.
	raisedHM := world3d.NewHeightmap(17, 17, 1, 8)
	raisedHM.Origin = math3d.Vec3{X: -8, Y: 0, Z: -8}
	for i := range raisedHM.Heights {
		raisedHM.Heights[i] = 0.75
	}
	tr.Heightmap = raisedHM
	tr.LOD = tr.Doc.BuildLOD(raisedHM)
	tr.InvalidateAll()
	afterLODSwap := renderFrame()
	swapChanged := 0
	for y := range h {
		for x := range w {
			a := after.RGBAAt(x, y)
			b := afterLODSwap.RGBAAt(x, y)
			if absInt(int(a.R)-int(b.R))+absInt(int(a.G)-int(b.G))+absInt(int(a.B)-int(b.B)) > 20 {
				swapChanged++
			}
		}
	}
	if swapChanged < 100 {
		t.Fatalf("expected replacing Terrain.LOD to refresh cached GPU chunk meshes, only %d pixels changed", swapChanged)
	}

	// Regression: InvalidateWorldRect on a vertex immediately past a chunk border (c = chunkCells+1 -> c0 = chunkCells)
	// must also invalidate the neighboring chunk that shares vertex c0 for central-difference normals,
	// and non-finite bounds must not panic.
	chunksBefore := tr.LOD.Update(cam.Pos, nil)
	revBefore := make(map[world3d.ChunkCoord]uint64, len(chunksBefore))
	for _, ch := range chunksBefore {
		revBefore[ch.Coord] = ch.Revision
	}
	// chunkCells=8, origin=-8, cellSize=1 -> col 8 is at x=0, col 9 is at x=1.
	tr.InvalidateWorldRect(1.0, 1.0, 1.0, 1.0)
	chunksAfter := tr.LOD.Update(cam.Pos, nil)
	for _, ch := range chunksAfter {
		if ch.Revision <= revBefore[ch.Coord] {
			t.Fatalf("chunk %+v revision did not advance after border-adjacent InvalidateWorldRect (%d -> %d)", ch.Coord, revBefore[ch.Coord], ch.Revision)
		}
	}
	tr.InvalidateWorldRect(float32(math.NaN()), 0, float32(math.Inf(1)), 0)

	// Regression: degenerate zero-scale terrain node must skip cleanly without error or panic.
	tr.Node.Local.Scale = math3d.Vec3{X: 0, Y: 1, Z: 1}
	tr.Node.MarkDirty()
	_ = renderFrame()
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestTerrainSetHoleAndInvalidateWorldRectSyncsVisualAndPhysics(t *testing.T) {
	hm := world3d.NewHeightmap(17, 17, 2.0, 10.0)
	for i := range hm.Heights {
		hm.Heights[i] = 0.5 // world Y = 5.0
	}
	lod := world3d.NewTerrainLOD(hm, world3d.TerrainLODConfig{ChunkCells: 8})
	hf := hm.Collider()
	w := physics3d.NewWorld()
	w.AddHeightfield(hf)

	node := scene3d.NewNode("terrain")
	node.SetLocalBounds(hm.Bounds())
	tr := &scenemodel.Terrain{
		Node:      node,
		Object:    "terrain",
		Heightmap: hm,
		LOD:       lod,
		Collider:  hf,
	}

	// Settle two spheres to sleep: one above cells (3,3)-(4,4) at (8, 5.45, 8)
	// and one far away at (28, 5.45, 28).
	ballHole := w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
		physics3d.Vec3{X: 8.0, Y: 5.45, Z: 8.0},
		1.0,
	))
	ballFar := w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
		physics3d.Vec3{X: 28.0, Y: 5.45, Z: 28.0},
		1.0,
	))
	dt := time.Second / 60
	for range 120 {
		w.Step(dt)
	}
	if !ballHole.Sleeping || !ballFar.Sleeping {
		t.Fatalf("expected both resting balls to sleep: hole=%v far=%v", ballHole.Sleeping, ballFar.Sleeping)
	}

	// Initial visual LOD update.
	camPos := math3d.Vec3{X: 8, Y: 10, Z: 8}
	_ = tr.LOD.Update(camPos, nil)
	origTris := tr.LOD.Stats().TotalTriangles

	// Carve a 2x2 cave opening via Terrain.SetHole: updates both visual LOD and physics collider in place.
	tr.SetHole(3, 3, true)
	tr.SetHole(4, 3, true)
	tr.SetHole(3, 4, true)
	tr.SetHole(4, 4, true)

	if ballHole.Sleeping {
		t.Fatal("Terrain.SetHole did not wake sleeping body over carved hole")
	}
	if !ballFar.Sleeping {
		t.Fatal("Terrain.SetHole woke distant sleeping body")
	}
	_ = tr.LOD.Update(camPos, nil)
	if got := tr.LOD.Stats().TotalTriangles; got != origTris-8 {
		t.Fatalf("visual LOD triangles after carving 4 hole cells = %d, want %d", got, origTris-8)
	}
	if _, ok := tr.Collider.HeightAt(8.0, 8.0); ok {
		t.Fatal("attached Collider.HeightAt still reports solid inside carved hole")
	}

	for range 120 {
		w.Step(dt)
	}
	if !(ballHole.Pos.Y <= 0.0) {
		t.Fatalf("dynamic sphere did not fall through Terrain.SetHole cutout: Y=%v", ballHole.Pos.Y)
	}

	// Raise terrain height in a region and call Terrain.InvalidateWorldRect:
	// both visual Node.LocalBounds and physics Collider heights/bounds must sync in place.
	for r := 1; r <= 2; r++ {
		for c := 1; c <= 2; c++ {
			hm.Heights[r*hm.Cols+c] = 1.2 // world Y = 12.0
		}
	}
	tr.InvalidateWorldRect(2.0, 2.0, 4.0, 4.0)
	if !(node.LocalBounds.Max.Y >= 11.9) {
		t.Fatalf("Node.LocalBounds.Max.Y = %v, want >= 12.0", node.LocalBounds.Max.Y)
	}
	if !(tr.Collider.Bounds.Max().Y >= 12.0) {
		t.Fatalf("Collider.Bounds.Max().Y = %v, want >= 12.0", tr.Collider.Bounds.Max().Y)
	}
	if py, ok := tr.Collider.HeightAt(3.0, 3.0); !ok || !(math.Abs(float64(py-12.0)) <= 1e-4) {
		t.Fatalf("Collider.HeightAt(3,3) after InvalidateWorldRect = (%v, %v), want (12.0, true)", py, ok)
	}
}

func TestTerrainRendererAllHoleChunkCleansUpAndHidesGeometry(t *testing.T) {
	const w, h = 96, 64

	hm := world3d.NewHeightmap(9, 9, 1, 4)
	hm.Origin = math3d.Vec3{X: -4, Y: 0, Z: -4}
	for i := range hm.Heights {
		hm.Heights[i] = 0.25 // world Y = 1.0
	}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	splat := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			splat.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 0})
		}
	}
	terrainYAML := `version: 1
name: AllHoleTest
cellSize: 1
heightScale: 4
origin: [-4, 0, -4]
chunkSize: 8
heightmap: worlds/allhole_height.png
splatMaps:
  - worlds/allhole_splat0.png
layers:
  - name: grass
    color: [0.15, 0.80, 0.18]
`
	fsys := fstest.MapFS{
		"worlds/allhole.terrain.yaml": {Data: []byte(terrainYAML)},
		"worlds/allhole_height.png":   {Data: hmPNG},
		"worlds/allhole_splat0.png":   {Data: encodePNG(t, splat)},
	}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: ground\n        terrain: worlds/allhole.terrain.yaml\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	tr := built.Terrains["ground"]

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 7}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())
	rig := render3d.LightRig{
		Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{X: -0.3, Y: -0.9, Z: -0.3}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2.0}},
	}
	clearCol := core.RGB(0x5588bb)

	renderFrame := func() *image.RGBA {
		r.SetViewport(w, h)
		if _, err := r.Prepare(cam, rig); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearCol}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		img := image.NewRGBA(sr.Image().Bounds())
		copy(img.Pix, sr.Image().Pix)
		return img
	}

	countGreenPixels := func(img *image.RGBA) int {
		n := 0
		for y := range h {
			for x := range w {
				c := img.RGBAAt(x, y)
				if int(c.G) > int(c.B)+20 && int(c.G) > int(c.R)+20 {
					n++
				}
			}
		}
		return n
	}

	before := renderFrame()
	if greenBefore := countGreenPixels(before); greenBefore < 100 {
		t.Fatalf("expected solid green terrain pixels before carving, got %d", greenBefore)
	}

	// Carve every cell in the single 8x8 chunk into holes -> chunk mesh becomes empty
	// and Renderer must close & remove the stale GPU chunk buffer instead of drawing it.
	for row := range 8 {
		for col := range 8 {
			tr.Heightmap.SetHole(col, row, true)
		}
	}
	tr.InvalidateAll()
	afterAllHoles := renderFrame()
	if greenAfter := countGreenPixels(afterAllHoles); greenAfter != 0 {
		t.Fatalf("expected 0 green terrain pixels after carving entire chunk into holes, got %d", greenAfter)
	}

	// Restore solid cells -> chunk mesh re-uploads and draws cleanly again.
	tr.Heightmap.ClearHoles()
	tr.InvalidateAll()
	restored := renderFrame()
	if greenRestored := countGreenPixels(restored); greenRestored < 100 {
		t.Fatalf("expected green terrain pixels to reappear after ClearHoles, got %d", greenRestored)
	}
}
