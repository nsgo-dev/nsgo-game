package scenemodel_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestBakeAndShadeWithReflectionProbeAndLightProbeGrid(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "materials"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "probes"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Emissive red wall on +X, emissive blue wall on -X, and a glossy chrome sphere at center.
	redMat := "version: 1\ntype: material\nbaseColor: '#ff2020'\nemissive: '#ff1818'\nroughness: 0.9\n"
	blueMat := "version: 1\ntype: material\nbaseColor: '#2040ff'\nemissive: '#1830ff'\nroughness: 0.9\n"
	chromeMat := "version: 1\ntype: material\nbaseColor: '#ffffff'\nmetallic: 0.85\nroughness: 0.15\n"
	for name, body := range map[string]string{
		"red.material.yaml":    redMat,
		"blue.material.yaml":   blueMat,
		"chrome.material.yaml": chromeMat,
	} {
		if err := os.WriteFile(filepath.Join(dir, "materials", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Probe Bake Test",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#08080c"},
			AmbientColor:     "#000000",
			AmbientIntensity: sceneformat.Float32(0),
			Tonemapping:      sceneformat.TonemapACES,
			Exposure:         sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:       "red_wall",
					X:        3.0,
					Y:        1.0,
					PosZ:     0,
					ScaleX:   sceneformat.Float32(0.4),
					ScaleY:   sceneformat.Float32(4.0),
					ScaleZ:   sceneformat.Float32(6.0),
					Mesh:     sceneformat.MeshBox,
					Material: "materials/red.material.yaml",
				},
				{
					ID:       "blue_wall",
					X:        -3.0,
					Y:        1.0,
					PosZ:     0,
					ScaleX:   sceneformat.Float32(0.4),
					ScaleY:   sceneformat.Float32(4.0),
					ScaleZ:   sceneformat.Float32(6.0),
					Mesh:     sceneformat.MeshBox,
					Material: "materials/blue.material.yaml",
				},
				{
					ID:       "chrome_orb",
					X:        0,
					Y:        1.0,
					PosZ:     0,
					Mesh:     sceneformat.MeshSphere,
					Material: "materials/chrome.material.yaml",
				},
				{
					ID:   "refl_probe",
					X:    0,
					Y:    1.0,
					PosZ: 0,
					ReflectionProbe: &sceneformat.ReflectionProbeDoc{
						Size:          &[3]float32{8, 4, 8},
						BlendDistance: 0.5,
						Intensity:     sceneformat.Float32(1.2),
						BoxProjection: sceneformat.Bool(true),
						Resolution:    32,
					},
				},
				{
					ID:   "light_grid",
					X:    0,
					Y:    1.0,
					PosZ: 0,
					LightProbeGrid: &sceneformat.LightProbeGridDoc{
						Size:      &[3]float32{5, 2, 4},
						Counts:    &[3]int{2, 1, 2},
						Intensity: sceneformat.Float32(1.0),
					},
				},
			},
		}},
	}

	assets := scenemodel.NewAssets(os.DirFS(dir))
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build unbaked: %v", err)
	}
	if len(built.ReflectionProbes) != 1 || len(built.LightProbeGrids) != 1 {
		t.Fatalf("probes = (%d, %d), want (1, 1)", len(built.ReflectionProbes), len(built.LightProbeGrids))
	}

	// Bake reflection probe cubemap -> HDR file.
	cm, err := scenemodel.BakeReflectionProbe(built, built.ReflectionProbes[0], scenemodel.ProbeBakeOptions{Size: 16})
	if err != nil {
		t.Fatalf("BakeReflectionProbe: %v", err)
	}
	posX := cm.At(gpu.CubeFacePosX, 8, 8)
	negX := cm.At(gpu.CubeFaceNegX, 8, 8)
	if !(posX[0] > posX[2]*2) {
		t.Errorf("+X cubemap face = %v, want strong red from red_wall", posX)
	}
	if !(negX[2] > negX[0]*2) {
		t.Errorf("-X cubemap face = %v, want strong blue from blue_wall", negX)
	}
	var hdrBuf bytes.Buffer
	if err := render3d.EncodeCubemapHDR(&hdrBuf, cm); err != nil {
		t.Fatalf("EncodeCubemapHDR: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probes", "room.hdr"), hdrBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Bake light probe grid -> YAML file.
	lpg, err := scenemodel.BakeLightProbeGrid(built, built.LightProbeGrids[0], scenemodel.ProbeBakeOptions{Size: 8})
	if err != nil {
		t.Fatalf("BakeLightProbeGrid: %v", err)
	}
	shCenter := lpg.Sample(math3d.Vec3{X: 0, Y: 1, Z: 0})
	irrPosX := shCenter.Evaluate(math3d.Vec3{X: 1, Y: 0, Z: 0})
	irrNegX := shCenter.Evaluate(math3d.Vec3{X: -1, Y: 0, Z: 0})
	if !(irrPosX[0] > irrPosX[2]) {
		t.Errorf("SH irradiance along +X = %v, want red > blue", irrPosX)
	}
	if !(irrNegX[2] > irrNegX[0]) {
		t.Errorf("SH irradiance along -X = %v, want blue > red", irrNegX)
	}
	lpgDoc, err := render3d.LightProbeGridToDoc(lpg)
	if err != nil {
		t.Fatalf("LightProbeGridToDoc: %v", err)
	}
	lpgYAML, err := render3d.EncodeLightProbeGrid(lpgDoc)
	if err != nil {
		t.Fatalf("EncodeLightProbeGrid: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probes", "room.probes.yaml"), lpgYAML, 0o644); err != nil {
		t.Fatal(err)
	}

	// Link baked files and rebuild: verify Renderer shades differently with baked probes than without.
	docBaked := doc.Clone()
	docBaked.Layers[0].Objects[3].ReflectionProbe.Cubemap = "probes/room.hdr"
	docBaked.Layers[0].Objects[4].LightProbeGrid.Data = "probes/room.probes.yaml"

	renderOrb := func(scene *sceneformat.SceneDoc) [3]uint8 {
		w := scene3d.NewScene()
		b, err := scenemodel.Build(scene, w.Root(), scenemodel.NewAssets(os.DirFS(dir)))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		defer sr.Close()
		r, err := scenemodel.NewRenderer(nil, sr.Device(), b, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 50)
		cam.LookAt(math3d.Vec3{X: 0, Y: 1.0, Z: 0}, math3d.Vec3Up())
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("GPU error: %v", err)
		}
		c := sr.Image().RGBAAt(32, 32)
		return [3]uint8{c.R, c.G, c.B}
	}

	unbakedPix := renderOrb(doc)
	bakedPix := renderOrb(docBaked)
	if unbakedPix == bakedPix {
		t.Fatalf("baked probes did not affect sphere shading: unbaked=%v baked=%v", unbakedPix, bakedPix)
	}
	if bakedPix[0] == 0 && bakedPix[1] == 0 && bakedPix[2] == 0 {
		t.Fatalf("baked sphere pixel is black: %v", bakedPix)
	}
}

// Regression for Blocker #1 & Minor #1: rebaking a scene that has baked probes but no explicit 3D lights
// or environment must still use FallbackLights (not render pitch black), and NaN/Inf Near/Far planes default safely.
func TestBakeProbeFallbackLightingSurvivesRebakeAndNaNPlanes(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "probes"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a valid baked HDR cubemap so Built.HasBakedProbes() is already true on input.
	seedCM, err := render3d.NewHDRCubemap(8)
	if err != nil {
		t.Fatal(err)
	}
	var seedBuf bytes.Buffer
	if err := render3d.EncodeCubemapHDR(&seedBuf, seedCM); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probes", "seed.hdr"), seedBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	sz := [3]float32{10, 10, 10}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "FallbackRebake",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "wall", Mesh: "box", X: 2.5, Y: 0, PosZ: 0, ScaleX: sceneformat.Float32(0.5), ScaleY: sceneformat.Float32(4), ScaleZ: sceneformat.Float32(4)},
				{ID: "rp", X: 0, Y: 0, PosZ: 0, ReflectionProbe: &sceneformat.ReflectionProbeDoc{Size: &sz, Resolution: 16, Cubemap: "probes/seed.hdr"}},
			},
		}},
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.HasBakedProbes() || !built.HasSceneLighting() {
		t.Fatalf("expected pre-baked probe to set HasBakedProbes/HasSceneLighting")
	}
	fallback := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Intensity: 1},
	}
	cm, err := scenemodel.BakeReflectionProbe(built, built.ReflectionProbes[0], scenemodel.ProbeBakeOptions{
		Size:           16,
		Near:           float32(math.NaN()),
		Far:            float32(math.Inf(1)),
		FallbackLights: &fallback,
	})
	if err != nil {
		t.Fatalf("BakeReflectionProbe: %v", err)
	}
	var sum float64
	for _, px := range cm.Faces[0] {
		sum += float64(px[0]) + float64(px[1]) + float64(px[2])
	}
	if !(sum > 0.1) {
		t.Fatalf("rebaked +X face under fallback lighting rendered black (sum=%v)", sum)
	}
}

func TestPlanarReflectionProbeAndSphereProbeRender(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "materials"), 0o755); err != nil {
		t.Fatal(err)
	}
	greenMat := "version: 1\ntype: material\nbaseColor: '#20ff40'\nemissive: '#20ff40'\nunlit: true\n"
	redMat := "version: 1\ntype: material\nbaseColor: '#ff2020'\nemissive: '#ff2020'\nunlit: true\n"
	blueMat := "version: 1\ntype: material\nbaseColor: '#2040ff'\nemissive: '#2040ff'\nunlit: true\n"
	for name, body := range map[string]string{
		"green.material.yaml": greenMat,
		"red.material.yaml":   redMat,
		"blue.material.yaml":  blueMat,
	} {
		if err := os.WriteFile(filepath.Join(dir, "materials", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	sceneYAML := `
version: 4
name: Planar And Sphere Probe Scene
environment:
  sky:
    kind: color
    color: "#050508"
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: mirror
        x: 0
        y: 0
        posZ: 0
        planarReflectionProbe:
          size: [8, 8]
          clipOffset: 0.02
          resolutionScale: 1
          intensity: 1
      - id: green_above
        x: 0
        y: 1.5
        posZ: 0
        scaleX: 2.0
        scaleY: 1.0
        scaleZ: 2.0
        mesh: box
        material: materials/green.material.yaml
      - id: red_below
        x: 0
        y: -1.5
        posZ: 0
        scaleX: 2.0
        scaleY: 1.0
        scaleZ: 2.0
        mesh: box
        material: materials/red.material.yaml
      - id: far_blue_wall
        x: 12
        y: 1.5
        posZ: 0
        scaleX: 0.5
        scaleY: 12
        scaleZ: 12
        mesh: box
        material: materials/blue.material.yaml
      - id: sphere_probe
        x: 0
        y: 1.5
        posZ: 0
        rotY: 0.785398
        reflectionProbe:
          shape: sphere
          size: [6, 6, 6]
          blendDistance: 0.5
          clipNear: 0.1
          clipFar: 6
          resolution: 16
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.PlanarReflectionProbes) != 1 || len(built.ReflectionProbes) != 1 {
		t.Fatalf("probes = (planar=%d, refl=%d), want (1, 1)", len(built.PlanarReflectionProbes), len(built.ReflectionProbes))
	}

	// Verify sphere probe runtime shape & un-inflated radius despite 45-degree Y rotation.
	rp := built.ReflectionProbes[0].RuntimeProbe(nil)
	if rp.Shape != render3d.ReflectionProbeSphere {
		t.Fatalf("RuntimeProbe.Shape = %v, want ReflectionProbeSphere", rp.Shape)
	}
	// Radius is 3 around (0, 1.5, 0): (2.5, 1.5, 2.5) is at distance ~3.53 > 3 -> outside sphere.
	if inf := rp.Influence(math3d.Vec3{X: 2.5, Y: 1.5, Z: 2.5}); inf != 0 {
		t.Errorf("corner outside sphere influence = %v, want 0", inf)
	}
	if inf := rp.Influence(math3d.Vec3{X: 0, Y: 1.5, Z: 0}); inf != 1 {
		t.Errorf("center inside sphere influence = %v, want 1", inf)
	}

	// Verify clipFar=6 clips far_blue_wall at x=12 during BakeReflectionProbe, while overriding Far=25 captures it.
	cmClipped, err := scenemodel.BakeReflectionProbe(built, built.ReflectionProbes[0], scenemodel.ProbeBakeOptions{Size: 16})
	if err != nil {
		t.Fatalf("BakeReflectionProbe (clipped): %v", err)
	}
	pxClipped := cmClipped.At(gpu.CubeFacePosX, 8, 8)
	cmFar, err := scenemodel.BakeReflectionProbe(built, built.ReflectionProbes[0], scenemodel.ProbeBakeOptions{Size: 16, Far: 25})
	if err != nil {
		t.Fatalf("BakeReflectionProbe (far): %v", err)
	}
	pxFar := cmFar.At(gpu.CubeFacePosX, 8, 8)
	if !(pxFar[2] > pxClipped[2]*2+0.1) {
		t.Errorf("clipFar did not clip far_blue_wall: clipped +X=%v, far +X=%v", pxClipped, pxFar)
	}

	// Render the scene via RecordScene looking down at the mirror floor:
	// the mirror center must reflect the green_above box and clip red_below.
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	if !r.HasPlanarReflections() {
		t.Fatal("HasPlanarReflections = false, want true")
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.0, Z: 4.0}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	r.SetViewport(64, 64)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	sr.Device().Submit(enc.Finish())
	img := sr.Image()

	// Sample the lower-middle region where the floor mirror shows the reflection of green_above.
	greenHits := 0
	redHits := 0
	for y := 34; y < 56; y++ {
		for x := 22; x < 42; x++ {
			c := img.RGBAAt(x, y)
			if int(c.G) > int(c.R)+40 && int(c.G) > int(c.B)+40 {
				greenHits++
			}
			if int(c.R) > int(c.G)+40 && int(c.R) > int(c.B)+40 {
				redHits++
			}
		}
	}
	if greenHits < 10 {
		t.Errorf("expected green reflection of above-plane box on mirror floor, got only %d green pixels", greenHits)
	}
	if redHits > 0 {
		t.Errorf("expected below-plane red box to be clipped out of reflection, got %d red pixels", redHits)
	}
}

func TestPlanarReflectionExclusionsMultipleAndZeroValues(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "materials"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, hex := range map[string]string{
		"green.material.yaml": "#20ff40",
		"red.material.yaml":   "#ff2020",
		"blue.material.yaml":  "#2040ff",
	} {
		body := "version: 1\ntype: material\nbaseColor: '" + hex + "'\nemissive: '" + hex + "'\nunlit: true\n"
		if err := os.WriteFile(filepath.Join(dir, "materials", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Two mirrors side-by-side:
	// - left mirror (x=-2) also has a red mesh on itself (must not self-reflect) and sits under a green box.
	// - right mirror (x=+2) sits under a blue box, plus a shadow-only red box and a layer-2 red box that must be excluded.
	// - third mirror with opacity: 0 must be skipped, and a fourth with intensity: 0 must not override to 1.0.
	sceneYAML := `
version: 4
name: Planar Exclusions And Multi Probe
environment:
  sky:
    kind: color
    color: "#050508"
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: mirror_left
        x: -2
        y: 0
        posZ: 0
        mesh: plane
        material: materials/red.material.yaml
        planarReflectionProbe:
          size: [3.2, 6]
          clipOffset: 0.02
          intensity: 1
      - id: green_left
        x: -2
        y: 1.5
        posZ: 0
        scaleX: 2.0
        scaleY: 1.0
        scaleZ: 2.0
        mesh: box
        material: materials/green.material.yaml
      - id: mirror_right
        x: 2
        y: 0
        posZ: 0
        planarReflectionProbe:
          size: [3.2, 6]
          clipOffset: 0.02
          intensity: 1
      - id: blue_right
        x: 2
        y: 1.5
        posZ: 0
        scaleX: 2.0
        scaleY: 1.0
        scaleZ: 2.0
        mesh: box
        material: materials/blue.material.yaml
      - id: shadow_only_red
        x: 2
        y: 0.8
        posZ: 0
        scaleX: 2.5
        scaleY: 0.8
        scaleZ: 2.5
        castShadow: only
        mesh: box
        material: materials/red.material.yaml
      - id: hidden_layer_red
        x: 2
        y: 0.8
        posZ: 0
        scaleX: 2.5
        scaleY: 0.8
        scaleZ: 2.5
        layers: 2
        mesh: box
        material: materials/red.material.yaml
      - id: invisible_mirror
        x: 0
        y: 0.05
        posZ: 0
        planarReflectionProbe:
          size: [8, 8]
          opacity: 0
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.PlanarReflectionProbes) != 3 {
		t.Fatalf("PlanarReflectionProbes = %d, want 3", len(built.PlanarReflectionProbes))
	}

	sr := gpu.NewSoftwareRenderer(80, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 5.5}, math3d.DegToRad(50), 80.0/64.0, 0.1, 50)
	cam.LayerMask = 1 // Exclude layer 2 (hidden_layer_red).
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	r.SetViewport(80, 64)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	sr.Device().Submit(enc.Finish())
	img := sr.Image()

	// Left half of the mirror floor reflects green_left (not mirror_left's own red mesh).
	// Right half reflects blue_right (not shadow_only_red or hidden_layer_red).
	leftGreen, rightBlue, mirrorRed := 0, 0, 0
	for y := 34; y < 56; y++ {
		for x := 10; x < 36; x++ {
			c := img.RGBAAt(x, y)
			if int(c.G) > int(c.R)+40 && int(c.G) > int(c.B)+40 {
				leftGreen++
			}
		}
		for x := 44; x < 70; x++ {
			c := img.RGBAAt(x, y)
			if int(c.B) > int(c.R)+40 && int(c.B) > int(c.G)+40 {
				rightBlue++
			}
			if int(c.R) > int(c.G)+40 && int(c.R) > int(c.B)+40 {
				mirrorRed++
			}
		}
	}
	if leftGreen < 10 {
		t.Errorf("left mirror expected green reflection, got %d green pixels", leftGreen)
	}
	if rightBlue < 10 {
		t.Errorf("right mirror expected blue reflection, got %d blue pixels", rightBlue)
	}
	if mirrorRed > 0 {
		t.Errorf("shadow-only or layer-masked red box leaked into right mirror (%d red pixels)", mirrorRed)
	}

	// Verify authored zero intensity/tint/fresnelF0 are preserved (not silently defaulted to 1.0).
	zeroProbe := &scenemodel.PlanarReflectionProbe{
		Doc: sceneformat.PlanarReflectionProbeDoc{
			Intensity:    sceneformat.Float32(0),
			Tint:         &[3]float32{0, 0, 0},
			FresnelPower: 5,
			FresnelF0:    sceneformat.Float32(0),
			Opacity:      sceneformat.Float32(0),
		},
	}
	ro := zeroProbe.ReflectorOptions()
	if !ro.PreserveZeros || ro.Reflectivity != 0 || ro.Tint != (math3d.Vec3{}) || ro.FresnelF0 != 0 || ro.Opacity != 0 {
		t.Errorf("ReflectorOptions did not preserve authored zeros: %+v", ro)
	}
}
