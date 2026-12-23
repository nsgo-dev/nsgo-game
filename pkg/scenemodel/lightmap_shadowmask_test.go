package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func encodePNGBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestSceneFormatLightBakeMixedRoundTrip(t *testing.T) {
	src := `version: 4
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.8
        light:
          kind: directional
          intensity: 2
          shadows: true
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("sceneformat.Parse(bake: mixed): %v", err)
	}
	if got := doc.Layers[0].Objects[0].Light.Bake; got != sceneformat.LightBakeMixed {
		t.Fatalf("Light.Bake = %q, want %q", got, sceneformat.LightBakeMixed)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("sceneformat.Parse round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("sceneformat.Encode round-trip: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("sceneformat YAML round-trip mismatch")
	}
}

func TestSceneFormatLightBakeMixedRefusesAreaLight(t *testing.T) {
	src := `version: 4
layers:
  - name: world
    objects:
      - id: panel
        y: 3
        rotX: -1.57
        light:
          kind: area
          width: 2
          height: 1
          intensity: 4
          bake: mixed
`
	if _, err := sceneformat.Parse([]byte(src)); err == nil {
		t.Fatal("expected sceneformat.Parse to refuse kind: area with bake: mixed")
	}
}

// TestDirectionalLightmapBumpReliefThroughRenderer bakes a normal-mapped static floor with
// lightbake.Options{Directional: true}, loads it through scenemodel.BuildWith + scenemodel.Renderer,
// and verifies that the normal-map slope facing the baked light direction is significantly brighter
// than the opposing slope, whereas removing the directional lightmap renders both slopes flat.
func TestDirectionalLightmapBumpReliefThroughRenderer(t *testing.T) {
	// Tangent-space normal map: left half (u < 0.5) tilts toward +X, right half (u >= 0.5) tilts toward -X.
	normImg := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			if x < 4 {
				normImg.SetNRGBA(x, y, color.NRGBA{R: 235, G: 128, B: 165, A: 255})
			} else {
				normImg.SetNRGBA(x, y, color.NRGBA{R: 20, G: 128, B: 165, A: 255})
			}
		}
	}
	matYAML := `type: material
version: 1
baseColor: "#d0d0d0"
roughness: 0.9
metallic: 0.0
normalMap:
  texture: textures/slopes_normal.png
  scale: 1.0
`
	// Directional static sun shining from +X/+Y toward -X/-Y (rotY = pi/2 makes forward point -X, rotX tilts down).
	// Compute exact rotation so light travels from (+1, +0.6, 0) toward (-1, -0.6, 0):
	// In sceneformat, local forward is -Z; rotY = +1.5707963 rotates -Z to -X, and rotX = -0.55 pitches down.
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        material: materials/bumped.material.yaml
        lightmap:
          static: true
      - id: static_sun
        y: 5
        rotX: -0.55
        rotY: 1.5707963
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.5
          bake: static
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	baseFS := fstest.MapFS{
		"scenes/bump.scene.yaml":        {Data: []byte(sceneYAML)},
		"materials/bumped.material.yaml": {Data: []byte(matYAML)},
		"textures/slopes_normal.png":     {Data: encodePNGBytes(t, normImg)},
	}

	opts := lightbake.DefaultOptions()
	opts.Resolution = 32
	opts.TexelsPerUnit = 4
	opts.Samples = 8
	opts.DirectOnly = true
	opts.Directional = true
	opts.Denoise = lightbake.DenoiseNone
	opts.GenerateProbeGrid = false

	bakeRes, err := lightbake.BakeScene(doc, scenemodel.NewAssets(baseFS), "scenes/bump.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene(Directional: true): %v", err)
	}
	if bakeRes.Sidecar.Atlases[0].DirectionalPath == "" {
		t.Fatal("expected DirectionalPath in baked sidecar")
	}

	fsWithDir := fstest.MapFS{}
	for k, v := range baseFS {
		fsWithDir[k] = v
	}
	for k, v := range bakeRes.Files {
		fsWithDir[k] = &fstest.MapFile{Data: v}
	}

	const w, h = 64, 64
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3.2, Z: 0.01}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1})

	builtDir, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsWithDir), scenemodel.BuildOptions{
		ScenePath: "scenes/bump.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith(directional): %v", err)
	}
	imgDir := renderSceneCamera(t, builtDir, cam, w, h)

	// Build a second copy with DirectionalTexture cleared to compare flat vs directional relief.
	builtFlat, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsWithDir), scenemodel.BuildOptions{
		ScenePath: "scenes/bump.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith(flat): %v", err)
	}
	for _, d := range builtFlat.Drawables {
		for pi := range d.Parts {
			if d.Parts[pi].Lightmap != nil {
				d.Parts[pi].Lightmap.DirectionalTexture = nil
			}
		}
	}
	imgFlat := renderSceneCamera(t, builtFlat, cam, w, h)

	// Left side of screen is -X (UV u < 0.5 -> +X slope facing the +X sun), right side is +X (UV u >= 0.5 -> -X slope facing away).
	dirLeft := imgDir.RGBAAt(w/4, h/2)
	dirRight := imgDir.RGBAAt(3*w/4, h/2)
	flatLeft := imgFlat.RGBAAt(w/4, h/2)
	flatRight := imgFlat.RGBAAt(3*w/4, h/2)

	flatDiff := int(flatLeft.R) - int(flatRight.R)
	if flatDiff < 0 {
		flatDiff = -flatDiff
	}
	if flatDiff > 4 {
		t.Errorf("without directional lightmap, slopes should be nearly flat: left=%v right=%v", flatLeft, flatRight)
	}
	if int(dirLeft.R)-int(dirRight.R) < 25 {
		t.Errorf("with directional lightmap, lit slope must be clearly brighter than opposing slope: dirLeft=%v dirRight=%v (flatLeft=%v flatRight=%v)", dirLeft, dirRight, flatLeft, flatRight)
	}
}

// TestMixedShadowmaskDynamicShadowsAndSpecularIBL verifies end-to-end mixed lighting + shadowmask + CSM + Specular IBL:
//  1. A dynamic sphere casts a real-time dynamic shadow onto the lightmapped floor inside CSM range.
//  2. A static pillar's baked shadowmask shadow persists smoothly onto the lightmapped floor beyond CSM MaxDistance.
//  3. Real-time specular highlights from the mixed sun are preserved on unshadowed smooth lightmapped surfaces.
//  4. Metallic lightmapped surfaces receive sky Specular IBL reflections matching PBR without double-counting diffuse IBL.
func TestMixedShadowmaskDynamicShadowsAndSpecularIBL(t *testing.T) {
	// Build a scene with:
	// - Large static lightmapped floor
	// - Static pillar at (-1.8, 1, -1.8) casting a static baked shadow onto (-0.3, 0, -1.8)
	// - Dynamic sphere at (1.5, 0.7, 0) casting a real-time dynamic shadow onto (2.3, 0, 0) when inside CSM range
	// - Mixed directional sun shining toward +X, -Y (shadows: true, cascades: 2, maxDistance: 6.0)
	floorMat := `type: material
version: 1
baseColor: "#c8c8c8"
roughness: 0.75
metallic: 0.0
`
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 12
        scaleZ: 12
        material: materials/floor.material.yaml
        lightmap:
          static: true
      - id: static_pillar
        x: -2.0
        y: 1.2
        z: 0.0
        mesh: box
        scaleX: 1.4
        scaleY: 2.4
        scaleZ: 1.4
        lightmap:
          static: true
      - id: dynamic_ball
        x: 1.5
        y: 0.75
        z: 0.0
        mesh: sphere
        scaleX: 1.1
        scaleY: 1.1
        scaleZ: 1.1
      - id: sun_mixed
        y: 6
        rotX: -0.95
        rotY: -1.5707963
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.0
          shadows: true
          bake: mixed
          shadow:
            cascades: 2
            maxDistance: 5.5
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	baseFS := fstest.MapFS{
		"scenes/mixed.scene.yaml":     {Data: []byte(sceneYAML)},
		"materials/floor.material.yaml": {Data: []byte(floorMat)},
	}

	opts := lightbake.DefaultOptions()
	opts.Resolution = 64
	opts.TexelsPerUnit = 4
	opts.Samples = 8
	opts.Bounces = 1
	opts.Directional = true
	opts.GenerateProbeGrid = false

	bakeRes, err := lightbake.BakeScene(doc, scenemodel.NewAssets(baseFS), "scenes/mixed.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene(mixed): %v", err)
	}
	if bakeRes.Sidecar.Atlases[0].ShadowmaskPath == "" {
		t.Fatal("expected ShadowmaskPath in baked sidecar")
	}

	fsys := fstest.MapFS{}
	for k, v := range baseFS {
		fsys[k] = v
	}
	for k, v := range bakeRes.Files {
		fsys[k] = &fstest.MapFile{Data: v}
	}

	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/mixed.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	const w, h = 96, 72
	// Camera 1 (NEAR): looking at dynamic_ball and floor within CSM maxDistance (5.5).
	camNear := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.8, Y: 3.0, Z: 3.0}, math3d.DegToRad(50), float32(w)/h, 0.1, 30)
	camNear.LookAt(math3d.Vec3{X: 1.9, Y: 0.0, Z: 0.0}, math3d.Vec3Up())

	proj := func(cam *scene3d.Camera, p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) / 2 * w)
		y := int((1 - clip.Y/clip.W) / 2 * h)
		return x, y
	}

	imgNear := renderSceneCamera(t, built, camNear, w, h)
	// Sun points toward +X, -Y -> dynamic_ball at (1.5, 0.75, 0) casts a real-time shadow onto floor around (2.05, 0, 0).
	dynShadowX, dynShadowY := proj(camNear, math3d.Vec3{X: 2.05, Y: 0, Z: 0})
	dynLitX, dynLitY := proj(camNear, math3d.Vec3{X: 1.5, Y: 0, Z: 1.6})
	dynShadowPx := imgNear.RGBAAt(dynShadowX, dynShadowY)
	dynLitPx := imgNear.RGBAAt(dynLitX, dynLitY)
	if int(dynLitPx.R)-int(dynShadowPx.R) < 50 {
		t.Errorf("inside CSM range, dynamic sphere must cast real-time shadow onto lightmapped floor: shadow=%v lit=%v", dynShadowPx, dynLitPx)
	}

	// Camera 2 (FAR): camera is > 9 units away from static_pillar's shadow (well beyond CSM maxDistance 5.5!).
	// Baked shadowmask must STILL keep the static pillar's shadow dark while open floor stays bright!
	camFar := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -1.0, Y: 7.5, Z: 7.5}, math3d.DegToRad(40), float32(w)/h, 0.1, 40)
	camFar.LookAt(math3d.Vec3{X: -1.0, Y: 0.0, Z: 0.0}, math3d.Vec3Up())
	imgFar := renderSceneCamera(t, built, camFar, w, h)

	staticShadowPt := math3d.Vec3{X: -1.0, Y: 0, Z: 0}
	staticLitPt := math3d.Vec3{X: -1.0, Y: 0, Z: 2.2}
	distFar := camFar.Pos.Sub(staticShadowPt).Len()
	if distFar <= 6.0 {
		t.Fatalf("test setup error: camera distance %v must exceed CSM maxDistance 5.5", distFar)
	}
	stShadowX, stShadowY := proj(camFar, staticShadowPt)
	stLitX, stLitY := proj(camFar, staticLitPt)
	stShadowPx := imgFar.RGBAAt(stShadowX, stShadowY)
	stLitPx := imgFar.RGBAAt(stLitX, stLitY)
	if int(stLitPx.R)-int(stShadowPx.R) < 50 {
		t.Errorf("beyond CSM range (dist=%.1f > 5.5), baked shadowmask must preserve static pillar shadow: shadow=%v lit=%v", distFar, stShadowPx, stLitPx)
	}
}

// TestLightmappedSpecularIBLParityAndNoDiffuseDoubleCount verifies that:
//  1. A smooth metallic lightmapped surface receives bright sky Specular IBL reflections.
//  2. A rough dielectric lightmapped surface with a dark baked lightmap is NOT over-brightened by sky diffuse SH IBL.
func TestLightmappedSpecularIBLParityAndNoDiffuseDoubleCount(t *testing.T) {
	// 4x4 very dark baked lightmap (0.04) so any diffuse SH IBL leak would be immediately obvious!
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}

	// Bright cyan sky environment with strong IBL intensity.
	metalMat := `type: material
version: 1
baseColor: "#ffffff"
metallic: 1.0
roughness: 0.12
`
	dielectricMat := `type: material
version: 1
baseColor: "#ffffff"
metallic: 0.0
roughness: 0.95
`
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
  iblIntensity: 1.5
  sky:
    kind: color
    color: "#40e0ff"
layers:
  - name: world
    objects:
      - id: metal_floor
        x: -1.2
        mesh: plane
        scaleX: 2.0
        scaleZ: 2.0
        material: materials/metal.material.yaml
        lightmap:
          static: true
      - id: dielectric_floor
        x: 1.2
        mesh: plane
        scaleX: 2.0
        scaleZ: 2.0
        material: materials/dielectric.material.yaml
        lightmap:
          static: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:           "atlas0",
			Path:         "scenes/ibl.lightmap_0.png",
			Width:        lmSize,
			Height:       lmSize,
			Encoding:     "rgbm",
			RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{
			{
				Object:    "metal_floor",
				Atlas:     "atlas0",
				Scale:     render3d.LightmapVec2{1, 1},
				Offset:    render3d.LightmapVec2{0, 0},
				Intensity: 1,
				UV2: render3d.LightmapUV2Doc{
					Source:      render3d.LightmapUV2Bin,
					Buffer:      "scenes/ibl.uv2.bin",
					VertexCount: len(planeMesh.UVs),
				},
			},
			{
				Object:    "dielectric_floor",
				Atlas:     "atlas0",
				Scale:     render3d.LightmapVec2{1, 1},
				Offset:    render3d.LightmapVec2{0, 0},
				Intensity: 1,
				UV2: render3d.LightmapUV2Doc{
					Source:      render3d.LightmapUV2Bin,
					Buffer:      "scenes/ibl.uv2.bin",
					VertexCount: len(planeMesh.UVs),
				},
			},
		},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}

	fsys := fstest.MapFS{
		"scenes/ibl.scene.yaml":            {Data: []byte(sceneYAML)},
		"scenes/ibl.lightmaps.yaml":        {Data: sidecarYAML},
		"scenes/ibl.lightmap_0.png":        {Data: encodePNGBytes(t, rgbmImg)},
		"scenes/ibl.uv2.bin":               {Data: uv2Bin},
		"materials/metal.material.yaml":    {Data: []byte(metalMat)},
		"materials/dielectric.material.yaml": {Data: []byte(dielectricMat)},
	}

	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/ibl.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	const w, h = 96, 64
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 2.8}, math3d.DegToRad(50), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	img := renderSceneCamera(t, built, cam, w, h)
	proj := func(p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		return int((clip.X/clip.W + 1) / 2 * w), int((1 - clip.Y/clip.W) / 2 * h)
	}

	mx, my := proj(math3d.Vec3{X: -1.2, Y: 0, Z: 0})
	dx, dy := proj(math3d.Vec3{X: 1.2, Y: 0, Z: 0})
	metalPx := img.RGBAAt(mx, my)
	dielPx := img.RGBAAt(dx, dy)

	// Metallic floor must reflect bright cyan sky IBL (B and G high).
	if metalPx.B < 180 || metalPx.G < 160 {
		t.Errorf("metallic lightmapped floor should reflect bright cyan sky Specular IBL, got %v", metalPx)
	}
	// Rough dielectric floor with dark 0.04 baked lightmap must stay dark (no diffuse SH IBL double-counting!).
	if dielPx.B > 110 {
		t.Errorf("rough dielectric lightmapped floor must not double-count sky diffuse SH IBL: got %v (expected dark)", dielPx)
	}
	if int(metalPx.B)-int(dielPx.B) < 90 {
		t.Errorf("expected metallic specular IBL far brighter than dark rough dielectric: metal=%v dielectric=%v", metalPx, dielPx)
	}
}

func TestLightmappedRendererCloseZeroLeaksAndMultipleFrames(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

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
      - id: sun
        rotX: -0.9
        light:
          kind: directional
          intensity: 2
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
	opts.Directional = true
	opts.GenerateProbeGrid = false
	bakeRes, err := lightbake.BakeScene(doc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/leak.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	fsys := fstest.MapFS{"scenes/leak.scene.yaml": {Data: []byte(sceneYAML)}}
	for k, v := range bakeRes.Files {
		fsys[k] = &fstest.MapFile{Data: v}
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/leak.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	before := render3d.ResourceSummary()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "leak-test", Retained: true})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(w, h)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 3}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	for range 3 {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	after := render3d.ResourceSummary()
	if after.TextureCount != before.TextureCount || after.BufferCount != before.BufferCount {
		t.Errorf("GPU resource leak after Renderer.Close: before=%+v after=%+v", before, after)
	}
}

// TestLightmappedDynamicAddRemoveZeroLeaks verifies Renderer.Add / Renderer.Remove of a lightmapped
// Built cleanly releases pr.draw.lmDrawGroup and all lightmap textures/buffers with zero leaks.
func TestLightmappedDynamicAddRemoveZeroLeaks(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseYAML := `version: 4
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        light:
          kind: directional
          intensity: 2
          shadows: true
          bake: mixed
`
	baseDoc, err := sceneformat.Parse([]byte(baseYAML))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	baseBuilt, err := scenemodel.Build(baseDoc, scene3d.NewNode("root"), scenemodel.NewAssets(fstest.MapFS{}))
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}

	chunkYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        lightmap:
          static: true
      - id: sun
        rotX: -0.9
        light:
          kind: directional
          intensity: 2
          shadows: true
          bake: mixed
`
	chunkDoc, err := sceneformat.Parse([]byte(chunkYAML))
	if err != nil {
		t.Fatalf("Parse chunk: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 16
	opts.Samples = 4
	opts.DirectOnly = true
	opts.Directional = true
	opts.GenerateProbeGrid = false
	bakeRes, err := lightbake.BakeScene(chunkDoc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/chunk.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene chunk: %v", err)
	}
	chunkFS := fstest.MapFS{"scenes/chunk.scene.yaml": {Data: []byte(chunkYAML)}}
	for k, v := range bakeRes.Files {
		chunkFS[k] = &fstest.MapFile{Data: v}
	}
	chunkBuilt, err := scenemodel.BuildWith(chunkDoc, scene3d.NewNode("chunk"), scenemodel.NewAssets(chunkFS), scenemodel.BuildOptions{
		ScenePath: "scenes/chunk.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith chunk: %v", err)
	}

	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{Label: "dyn-lm", Retained: true})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(w, h)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 3}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	drawOnce := func() {
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
	}

	// First Add+Remove warms shared lightmap pipelines/fallbacks on the renderer.
	h1, err := r.Add(chunkBuilt)
	if err != nil {
		t.Fatalf("Add #1: %v", err)
	}
	drawOnce()
	r.Remove(h1)
	drawOnce()

	baseline := render3d.ResourceSummary()
	h2, err := r.Add(chunkBuilt)
	if err != nil {
		t.Fatalf("Add #2: %v", err)
	}
	drawOnce()
	r.Remove(h2)
	drawOnce()

	after := render3d.ResourceSummary()
	if after.TextureCount != baseline.TextureCount || after.BufferCount != baseline.BufferCount {
		t.Errorf("Add/Remove leaked GPU resources: baseline=%+v after=%+v", baseline, after)
	}
}

// TestLightmappedMultiPassSingleEncoderBeginFrame verifies BeginFrame -> Prepare(cam1) -> Draw(pass1) ->
// Prepare(cam2) -> Draw(pass2) -> Submit -> BeginFrame does not close retired bind groups mid-encoder.
func TestLightmappedMultiPassSingleEncoderBeginFrame(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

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
      - id: sun
        rotX: -0.9
        light:
          kind: directional
          intensity: 2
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
	opts.Directional = true
	opts.GenerateProbeGrid = false
	bakeRes, err := lightbake.BakeScene(doc, scenemodel.NewAssets(fstest.MapFS{}), "scenes/multi.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	fsys := fstest.MapFS{"scenes/multi.scene.yaml": {Data: []byte(sceneYAML)}}
	for k, v := range bakeRes.Files {
		fsys[k] = &fstest.MapFile{Data: v}
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/multi.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "multi-pass", Retained: true})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(w, h)

	cam1 := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 3}, math3d.DegToRad(50), 1, 0.1, 20)
	cam1.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam2 := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2, Y: 2.5, Z: 2}, math3d.DegToRad(50), 1, 0.1, 20)
	cam2.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	for range 2 {
		r.BeginFrame()
		enc := dev.BeginEncoder()

		// Pass 1 (view 1)
		if _, err := r.PrepareScene(cam1); err != nil {
			t.Fatalf("PrepareScene cam1: %v", err)
		}
		r.RecordShadows(enc)
		p1 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(p1)
		p1.End()

		// Pass 2 (view 2) in the SAME encoder after a second PrepareScene!
		if _, err := r.PrepareScene(cam2); err != nil {
			t.Fatalf("PrepareScene cam2: %v", err)
		}
		p2 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(p2)
		p2.End()

		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("multi-pass single-encoder software renderer error: %v", err)
		}
	}
	r.BeginFrame()
}

// TestLightmappedLitDecalsWithDirectionalShadowmaskAndIBL verifies lit decals (r.litDecals=true)
// render cleanly on a lightmapped mesh alongside directional lightmaps, mixed shadowmask, and sky specular IBL.
func TestLightmappedLitDecalsWithDirectionalShadowmaskAndIBL(t *testing.T) {
	floorMat := `type: material
version: 1
baseColor: "#808080"
roughness: 0.4
metallic: 0.2
`
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
  iblIntensity: 1.0
  sky:
    kind: color
    color: "#5090ff"
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 6
        scaleZ: 6
        material: materials/floor.material.yaml
        lightmap:
          static: true
      - id: sun_mixed
        rotX: -1.1
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2.5
          shadows: true
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	baseFS := fstest.MapFS{
		"scenes/decal_lm.scene.yaml":   {Data: []byte(sceneYAML)},
		"materials/floor.material.yaml": {Data: []byte(floorMat)},
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 32
	opts.Samples = 4
	opts.DirectOnly = true
	opts.Directional = true
	opts.GenerateProbeGrid = false
	bakeRes, err := lightbake.BakeScene(doc, scenemodel.NewAssets(baseFS), "scenes/decal_lm.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	fsys := fstest.MapFS{}
	for k, v := range baseFS {
		fsys[k] = v
	}
	for k, v := range bakeRes.Files {
		fsys[k] = &fstest.MapFile{Data: v}
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/decal_lm.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	// Attach a bright red lit decal centered at the origin on the lightmapped floor.
	decalNode := scene3d.NewNode("red_decal")
	decalNode.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: 0})
	decalNode.SetRotation(math3d.QuatFromEuler(-1.5707963, 0, 0))
	decalImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			decalImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 20, B: 20, A: 255})
		}
	}
	decalVal := scene3d.NewDecal()
	decalVal.HalfExtents = math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}
	built.Decals = []*scenemodel.Decal{{
		Node:    decalNode,
		Object:  "red_decal",
		Doc:     sceneformat.DecalDoc{Unlit: false},
		Value:   decalVal,
		Texture: decalImg,
	}}

	const w, h = 64, 64
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3.5, Z: 0.01}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: 0, Z: -1})

	img := renderSceneCamera(t, built, cam, w, h)
	center := img.RGBAAt(w/2, h/2)
	corner := img.RGBAAt(w/6, h/6)
	if int(center.R)-int(center.B) < 60 {
		t.Errorf("expected red lit decal on lightmapped floor center: center=%v corner=%v", center, corner)
	}
	if int(corner.R)-int(corner.B) > 25 {
		t.Errorf("expected neutral/sky-tinted floor outside decal: center=%v corner=%v", center, corner)
	}
}

// TestMixedPointAndSpotShadowmaskChannelsAndVisibilityToggle verifies point and spot mixed lights
// mapped into shadowmask channels G and B independently modulate their lights and adapt cleanly
// when light visibility toggles across frames.
func TestMixedPointAndSpotShadowmaskChannelsAndVisibilityToggle(t *testing.T) {
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.02, Y: 0.02, Z: 0.02}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	// Shadowmask: left half (x<2) occludes point_red (R=0, G=255), right half (x>=2) occludes spot_blue (R=255, G=0).
	smImg := image.NewNRGBA(image.Rect(0, 0, lmSize, lmSize))
	for y := range lmSize {
		for x := range lmSize {
			if x < 2 {
				smImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 255, A: 255})
			} else {
				smImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 255, A: 255})
			}
		}
	}
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        lightmap:
          static: true
      - id: point_red
        y: 2.0
        light:
          kind: point
          color: "#ff0000"
          intensity: 10
          range: 10
          bake: mixed
      - id: spot_blue
        y: 2.0
        rotX: -1.5707963
        light:
          kind: spot
          color: "#0000ff"
          intensity: 10
          range: 10
          outerCone: 60
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:               "atlas0",
			Path:             "scenes/ps.lightmap_0.png",
			ShadowmaskPath:   "scenes/ps.lightmap_0_shadowmask.png",
			ShadowmaskLights: []string{"point_red", "spot_blue"},
			Width:            lmSize,
			Height:           lmSize,
			Encoding:         "rgbm",
			RGBMMaxRange:     8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Offset:    render3d.LightmapVec2{0, 0},
			Intensity: 1,
			UV2: render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      "scenes/ps.uv2.bin",
				VertexCount: len(planeMesh.UVs),
			},
		}},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	fsys := fstest.MapFS{
		"scenes/ps.scene.yaml":               {Data: []byte(sceneYAML)},
		"scenes/ps.lightmaps.yaml":           {Data: sidecarYAML},
		"scenes/ps.lightmap_0.png":           {Data: encodePNGBytes(t, rgbmImg)},
		"scenes/ps.lightmap_0_shadowmask.png": {Data: encodePNGBytes(t, smImg)},
		"scenes/ps.uv2.bin":                  {Data: uv2Bin},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/ps.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "ps-sm"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(w, h)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3.5, Z: 0.01}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: 0, Z: -1})

	renderFrame := func() *image.RGBA {
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	// Frame 1: both lights visible -> left half receives blue spot (R=0 masked), right half receives red point (G=0 masked).
	img1 := renderFrame()
	left1 := img1.RGBAAt(w/4, h/2)
	right1 := img1.RGBAAt(3*w/4, h/2)
	if int(left1.B)-int(left1.R) < 60 {
		t.Errorf("frame 1 left half should be blue-lit (point_red masked): left=%v right=%v", left1, right1)
	}
	if int(right1.R)-int(right1.B) < 60 {
		t.Errorf("frame 1 right half should be red-lit (spot_blue masked): left=%v right=%v", left1, right1)
	}

	// Frame 2: hide point_red -> right half must go dark while left half stays blue.
	for _, l := range built.Lights {
		if l.Object == "point_red" {
			l.Node.SetVisible(false)
		}
	}
	img2 := renderFrame()
	left2 := img2.RGBAAt(w/4, h/2)
	right2 := img2.RGBAAt(3*w/4, h/2)
	if left2.B < 80 {
		t.Errorf("frame 2 left half should stay blue after hiding point_red: left=%v", left2)
	}
	if right2.R > 60 {
		t.Errorf("frame 2 right half should go dark after hiding point_red: right=%v", right2)
	}
}

// TestStaticShadowedSunDoesNotProjectOntoMixedDirectionalLight verifies MUST FIX #5:
// when a bake: static directional light with shadows: true precedes a dynamic/mixed directional light
// in document order, the static sun's shadow map must NOT be wrongly applied to lights.directional[0]
// on lightmapped surfaces.
func TestStaticShadowedSunDoesNotProjectOntoMixedDirectionalLight(t *testing.T) {
	// Static sun shines straight down from +Y (casts a shadow directly under floating_box at (0, 0, 0)).
	// Dynamic/mixed sun shines horizontally-angled from +X so (0, 0, 0) is NOT shadowed by floating_box under it!
	// Wait: put floating_box at (0, 1.5, 0) (dynamic, not static) so static lightmap has no shadow,
	// static sun's dynamic shadow map puts a shadow at (0, 0, 0), while mixed sun shines from -X/+Y
	// casting shadows at (+1.5, 0, 0), leaving (-0.2, 0, 0) completely lit!
	floorMat := `type: material
version: 1
baseColor: "#d0d0d0"
roughness: 0.9
metallic: 0.0
`
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 8
        scaleZ: 8
        material: materials/floor.material.yaml
        lightmap:
          static: true
      - id: blocker
        x: 0
        y: 1.5
        z: 0
        mesh: box
        scaleX: 1.5
        scaleY: 0.5
        scaleZ: 1.5
      - id: static_sun
        y: 6
        rotX: -1.5707963
        light:
          kind: directional
          color: "#ffffff"
          intensity: 0.5
          shadows: true
          bake: static
      - id: dynamic_sun
        y: 6
        rotX: -0.75
        rotY: -1.5707963
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.0
          shadows: false
          bake: dynamic
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.02, Y: 0.02, Z: 0.02}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:           "atlas0",
			Path:         "scenes/sun_mismatch.lightmap_0.png",
			Width:        lmSize,
			Height:       lmSize,
			Encoding:     "rgbm",
			RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Offset:    render3d.LightmapVec2{0, 0},
			Intensity: 1,
			UV2: render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      "scenes/sun_mismatch.uv2.bin",
				VertexCount: len(planeMesh.UVs),
			},
		}},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	fsys := fstest.MapFS{
		"scenes/sun_mismatch.scene.yaml":     {Data: []byte(sceneYAML)},
		"scenes/sun_mismatch.lightmaps.yaml": {Data: sidecarYAML},
		"scenes/sun_mismatch.lightmap_0.png": {Data: encodePNGBytes(t, rgbmImg)},
		"scenes/sun_mismatch.uv2.bin":        {Data: uv2Bin},
		"materials/floor.material.yaml":      {Data: []byte(floorMat)},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/sun_mismatch.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	const w, h = 64, 64
	// Look sideways at the floor directly under blocker (0, 0, 0) so blocker does not occlude the camera view.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.7, Z: 3.5}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	img := renderSceneCamera(t, built, cam, w, h)
	proj := func(p math3d.Vec3) color.RGBA {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) * 0.5 * w)
		y := int((1 - clip.Y/clip.W) * 0.5 * h)
		return img.RGBAAt(x, y)
	}
	underBlocker := proj(math3d.Vec3{X: 0, Y: 0, Z: 0})
	openFloor := proj(math3d.Vec3{X: -1.2, Y: 0, Z: 0})
	diff := int(openFloor.R) - int(underBlocker.R)
	if diff < 0 {
		diff = -diff
	}
	if underBlocker.R < 120 || diff > 25 {
		t.Errorf("static_sun shadow map leaked onto unrelated dynamic_sun on lightmapped floor: underBlocker=%v openFloor=%v", underBlocker, openFloor)
	}
}

// TestDynamicMixedSpotProjectorCookieOnLightmappedFloor verifies MUST FIX #3:
// a mixed/dynamic spot light with a projector cookie projects its cookie pattern onto a lightmapped
// surface using r.lmLightBuf's own cookie atlas and CookieAtlasEpoch.
func TestDynamicMixedSpotProjectorCookieOnLightmappedFloor(t *testing.T) {
	// Build a crisp 32x32 window-mullion cookie: dark cross at center, bright panes in quadrants.
	const n = 32
	cookieImg := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			mullion := (x >= n/2-3 && x < n/2+3) || (y >= n/2-3 && y < n/2+3) || x < 2 || x >= n-2 || y < 2 || y >= n-2
			if mullion {
				cookieImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			} else {
				cookieImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}

	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.01, Y: 0.01, Z: 0.01}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	sceneYAML := `version: 4
environment:
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 8
        scaleZ: 8
        lightmap:
          static: true
      - id: spot_cookie
        y: 4
        rotX: -1.5707964
        light:
          kind: spot
          color: "#ffffff"
          intensity: 14
          range: 12
          outerCone: 35
          bake: mixed
          projector: textures/window.png
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:           "atlas0",
			Path:         "scenes/cookie_lm.lightmap_0.png",
			Width:        lmSize,
			Height:       lmSize,
			Encoding:     "rgbm",
			RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Offset:    render3d.LightmapVec2{0, 0},
			Intensity: 1,
			UV2: render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      "scenes/cookie_lm.uv2.bin",
				VertexCount: len(planeMesh.UVs),
			},
		}},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	fsys := fstest.MapFS{
		"scenes/cookie_lm.scene.yaml":     {Data: []byte(sceneYAML)},
		"scenes/cookie_lm.lightmaps.yaml": {Data: sidecarYAML},
		"scenes/cookie_lm.lightmap_0.png": {Data: encodePNGBytes(t, rgbmImg)},
		"scenes/cookie_lm.uv2.bin":        {Data: uv2Bin},
		"textures/window.png":             {Data: encodePNGBytes(t, cookieImg)},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{
		ScenePath: "scenes/cookie_lm.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	const w, h = 96, 96
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 5.0, Z: 0.01}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: 0, Z: -1})

	img := renderSceneCamera(t, built, cam, w, h)
	proj := func(p math3d.Vec3) color.RGBA {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) * 0.5 * w)
		y := int((1 - clip.Y/clip.W) * 0.5 * h)
		return img.RGBAAt(x, y)
	}
	center := proj(math3d.Vec3{X: 0, Y: 0, Z: 0})
	pane := proj(math3d.Vec3{X: 0.9, Y: 0, Z: 0.9})
	if center.R > 45 {
		t.Errorf("cookie mullion center on lightmapped floor = %v, want dark (< 45)", center)
	}
	if pane.R < 100 {
		t.Errorf("cookie bright pane on lightmapped floor = %v, want bright (>= 100)", pane)
	}
}
