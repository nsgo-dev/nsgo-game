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
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func clearcoatLuma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

func clearcoatSphereMesh(center math3d.Vec3, r float32, stacks, slices int) render3d.Mesh {
	var m render3d.Mesh
	for iy := 0; iy <= stacks; iy++ {
		v := float32(iy) / float32(stacks)
		theta := float64(v) * math.Pi
		sinT, cosT := math.Sin(theta), math.Cos(theta)
		for ix := 0; ix <= slices; ix++ {
			u := float32(ix) / float32(slices)
			phi := float64(u) * 2 * math.Pi
			sinP, cosP := math.Sin(phi), math.Cos(phi)
			n := math3d.Vec3{X: float32(sinT * sinP), Y: float32(cosT), Z: float32(sinT * cosP)}
			m.Positions = append(m.Positions, center.Add(n.Scale(r)))
			m.Normals = append(m.Normals, n)
			m.UVs = append(m.UVs, math3d.Vec2{X: u, Y: v})
		}
	}
	stride := uint32(slices + 1)
	for iy := 0; iy < stacks; iy++ {
		for ix := 0; ix < slices; ix++ {
			a := uint32(iy)*stride + uint32(ix)
			b := a + 1
			c := a + stride
			d := c + 1
			m.Indices = append(m.Indices, a, c, b, b, c, d)
		}
	}
	return m
}

func TestBuildClearcoatFromMaterialFileAndGLTF(t *testing.T) {
	// 1. Material file with clearcoat and without clearcoat.
	const sceneYAML = `version: 4
name: ClearcoatBuild
layers:
  - name: main
    objects:
      - id: coated
        mesh: sphere
        material: materials/carpaint.material.yaml
      - id: plain
        mesh: sphere
        material: materials/plain.material.yaml
`
	fsys := fstest.MapFS{
		"materials/carpaint.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nname: Car paint\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 1\nclearcoatRoughness: 0.05\n",
		)},
		"materials/plain.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nname: Plain\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\n",
		)},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	byID := make(map[string]scenemodel.Material, len(built.Drawables))
	for _, d := range built.Drawables {
		byID[d.Object] = d.Parts[0].Material
	}
	if m := byID["coated"]; m.Clearcoat != 1 || m.ClearcoatRoughness != 0.05 {
		t.Errorf("coated material = (Clearcoat=%v, ClearcoatRoughness=%v), want (1, 0.05)", m.Clearcoat, m.ClearcoatRoughness)
	}
	if m := byID["plain"]; m.Clearcoat != 0 || m.ClearcoatRoughness != 0 {
		t.Errorf("plain material = (Clearcoat=%v, ClearcoatRoughness=%v), want (0, 0)", m.Clearcoat, m.ClearcoatRoughness)
	}

	// MaterialFromFile directly.
	rough := float32(0.6)
	fromFile := scenemodel.MaterialFromFile(&resource.Material{
		BaseColor:          "#8a0d12",
		Metallic:           0.6,
		Roughness:          &rough,
		Clearcoat:          0.75,
		ClearcoatRoughness: 0.12,
	})
	if fromFile.Clearcoat != 0.75 || fromFile.ClearcoatRoughness != 0.12 {
		t.Errorf("MaterialFromFile clearcoat = (%v, %v), want (0.75, 0.12)", fromFile.Clearcoat, fromFile.ClearcoatRoughness)
	}

	// 2. Official Khronos TextureTransformMultiTest.gltf with KHR_materials_clearcoat and its maps.
	khronosRoot := filepath.Join("..", "gltf", "testdata", "khronos", "TextureTransformMultiTest", "glTF")
	ttmtGLTF, err := os.ReadFile(filepath.Join(khronosRoot, "TextureTransformMultiTest.gltf"))
	if err != nil {
		t.Fatalf("read TextureTransformMultiTest.gltf: %v", err)
	}
	ttmtBin, err := os.ReadFile(filepath.Join(khronosRoot, "TextureTransformMultiTest.bin"))
	if err != nil {
		t.Fatalf("read TextureTransformMultiTest.bin: %v", err)
	}
	stubPNG := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for y := range 2 {
			for x := range 2 {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	khronosFS := fstest.MapFS{
		"TextureTransformMultiTest/glTF/TextureTransformMultiTest.gltf": {Data: ttmtGLTF},
		"TextureTransformMultiTest/glTF/TextureTransformMultiTest.bin":  {Data: ttmtBin},
		"TextureTransformMultiTest/glTF/TestMap.png":                    {Data: stubPNG(color.NRGBA{R: 200, G: 100, B: 50, A: 255})},
		"TextureTransformMultiTest/glTF/TestMap-1.png":                  {Data: stubPNG(color.NRGBA{R: 50, G: 180, B: 50, A: 255})},
		"TextureTransformMultiTest/glTF/TestMap_Normal.png":             {Data: stubPNG(color.NRGBA{R: 128, G: 128, B: 255, A: 255})},
		"TextureTransformMultiTest/glTF/TTMT_Labels.png":                {Data: stubPNG(color.NRGBA{R: 255, G: 255, B: 255, A: 255})},
	}
	khronosScene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cc_uv0", Model: "TextureTransformMultiTest/glTF/TextureTransformMultiTest.gltf", ModelNode: "ClearcoatUV0"},
				{ID: "cc_rough_uv0", Model: "TextureTransformMultiTest/glTF/TextureTransformMultiTest.gltf", ModelNode: "ClearcoatRoughUV0"},
				{ID: "cc_normal_uv0", Model: "TextureTransformMultiTest/glTF/TextureTransformMultiTest.gltf", ModelNode: "ClearcoatNormalUV0"},
			},
		}},
	}
	kBuilt, err := scenemodel.Build(khronosScene, scene3d.NewScene().Root(), scenemodel.NewAssets(khronosFS))
	if err != nil {
		t.Fatalf("scenemodel.Build Khronos TextureTransformMultiTest: %v", err)
	}
	kByID := make(map[string]scenemodel.Material, len(kBuilt.Drawables))
	for _, d := range kBuilt.Drawables {
		kByID[d.Object] = d.Parts[0].Material
	}
	if m := kByID["cc_uv0"]; m.Clearcoat != 1 || !(math.Abs(float64(m.ClearcoatRoughness-0.03)) <= 1e-4) || m.ClearcoatTexture == nil {
		t.Errorf("Khronos ClearcoatUV0 = (Clearcoat=%v, ClearcoatRoughness=%v, ClearcoatTexture=%v), want (1, ~0.03, non-nil)", m.Clearcoat, m.ClearcoatRoughness, m.ClearcoatTexture)
	}
	if m := kByID["cc_rough_uv0"]; m.Clearcoat != 1 || m.ClearcoatRoughness != 1 || m.ClearcoatRoughnessTexture == nil {
		t.Errorf("Khronos ClearcoatRoughUV0 = (Clearcoat=%v, ClearcoatRoughness=%v, ClearcoatRoughnessTexture=%v), want (1, 1, non-nil)", m.Clearcoat, m.ClearcoatRoughness, m.ClearcoatRoughnessTexture)
	}
	if m := kByID["cc_normal_uv0"]; m.Clearcoat != 1 || m.ClearcoatNormalTexture == nil || m.ClearcoatNormalScale != 1 {
		t.Errorf("Khronos ClearcoatNormalUV0 = (Clearcoat=%v, ClearcoatNormalTexture=%v, Scale=%v), want (1, non-nil, 1)", m.Clearcoat, m.ClearcoatNormalTexture, m.ClearcoatNormalScale)
	}

	// 3. A glTF material without KHR_materials_clearcoat keeps 0 for both fields.
	crateDoc, err := gltf.Load(crateGLB(t), nil)
	if err != nil {
		t.Fatalf("gltf.Load crateGLB: %v", err)
	}
	crateBuilt, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "crate", Model: "models/crate.glb"}}}},
	}, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": crateDoc}})
	if err != nil {
		t.Fatalf("scenemodel.Build crate: %v", err)
	}
	for _, d := range crateBuilt.Drawables {
		for _, p := range d.Parts {
			if p.Material.Clearcoat != 0 || p.Material.ClearcoatRoughness != 0 {
				t.Errorf("uncoated glTF node %q = (Clearcoat=%v, ClearcoatRoughness=%v), want (0, 0)", d.Node.Name, p.Material.Clearcoat, p.Material.ClearcoatRoughness)
			}
		}
	}
}

// renderClearcoatYAML builds sceneYAML against files and draws it from its current camera on the software GPU at width by height.
func renderClearcoatYAML(t *testing.T, width, height int, sceneYAML string, files fstest.MapFS) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(doc, sc.Root(), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(width) / float32(height))
	if !ok || cam == nil {
		t.Fatal("scene has no active camera")
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "clearcoat-carpaint",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(float32(width), float32(height))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x161b26)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	out := image.NewRGBA(sr.Image().Bounds())
	copy(out.Pix, sr.Image().Pix)
	return out
}

// TestClearcoatIgnoresBaseNormalMap checks that the coat of a normal-mapped part stays on the geometric normal, as glTF KHR_materials_clearcoat specifies for a coat without its own normal texture: a black, fully rough base under a sharp coat renders the same with a strongly tilted normal map as without one, so the coat highlight does not move with the base normal.
func TestClearcoatIgnoresBaseNormalMap(t *testing.T) {
	const (
		width  = 160
		height = 120
	)
	const sceneYAML = `version: 4
name: ClearcoatNormalMap
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.785398
        rotY: 0.523599
        light:
          kind: directional
          intensity: 3.0
      - id: cam
        "y": 0.5
        posZ: 2.2
        camera:
          projection: perspective
          current: true
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/ball.material.yaml
`
	const coat = "type: material\nversion: 1\nname: Coat\nbaseColor: '#000000'\nmetallic: 0\nroughness: 1\nclearcoat: 1\nclearcoatRoughness: 0.05\n"
	var normalPNG bytes.Buffer
	writePNG(t, &normalPNG, tiltedNormalMap(math3d.Vec3{X: 1, Z: 1}))
	plain := renderClearcoatYAML(t, width, height, sceneYAML, fstest.MapFS{
		"materials/ball.material.yaml": &fstest.MapFile{Data: []byte(coat)},
	})
	mapped := renderClearcoatYAML(t, width, height, sceneYAML, fstest.MapFS{
		"textures/normal.png":          &fstest.MapFile{Data: normalPNG.Bytes()},
		"materials/ball.material.yaml": &fstest.MapFile{Data: []byte(coat + "normalMap:\n  texture: textures/normal.png\n")},
	})

	peak := func(img *image.RGBA) (int, int, float64) {
		px, py, best := -1, -1, -1.0
		for y := range height {
			for x := range width {
				if l := clearcoatLuma(img.RGBAAt(x, y)); l > best {
					px, py, best = x, y, l
				}
			}
		}
		return px, py, best
	}
	plainX, plainY, plainPeak := peak(plain)
	mappedX, mappedY, mappedPeak := peak(mapped)
	if !(plainPeak >= 120) {
		t.Fatalf("coat highlight peak luma %.1f, want a sharp coat highlight of at least 120", plainPeak)
	}
	if dx, dy := mappedX-plainX, mappedY-plainY; dx*dx+dy*dy > 2 || !(math.Abs(mappedPeak-plainPeak) <= 12) {
		t.Errorf("normal-mapped coat highlight at (%d, %d) luma %.1f, want it where the unmapped one is, (%d, %d) luma %.1f", mappedX, mappedY, mappedPeak, plainX, plainY, plainPeak)
	}
	var maxDiff float64
	for y := range height {
		for x := range width {
			if d := math.Abs(clearcoatLuma(mapped.RGBAAt(x, y)) - clearcoatLuma(plain.RGBAAt(x, y))); math.IsNaN(d) || d > maxDiff {
				maxDiff = d
			}
		}
	}
	if !(maxDiff <= 48) {
		t.Errorf("normal-mapped coated sphere differs from the unmapped one by up to %.1f luma, want at most 48 (the base specular alone moves with the normal map): the coat follows the base normal map", maxDiff)
	}
}

// TestClearcoatCarPaintGoldenAndZeroByteIdentical renders the #3223 car-paint sphere side by side
// with the same material at clearcoat: 0 on the software GPU, checks that the coated sphere shows a
// sharp coat highlight over the rough base, compares against testdata/golden/clearcoat_carpaint.png,
// and verifies that clearcoat: 0 is byte-identical to an uncoated material without clearcoat fields.
func TestClearcoatCarPaintGoldenAndZeroByteIdentical(t *testing.T) {
	const (
		width  = 240
		height = 160
	)
	const sideBySideSceneYAML = `version: 4
name: Clearcoat
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.785398
        rotY: 0.523599
        light:
          kind: directional
          intensity: 3.0
      - id: cam
        "y": 1
        posZ: 3.2
        rotX: -0.174533
        camera:
          projection: perspective
          current: true
      - id: uncoated
        x: -0.75
        "y": 0.5
        mesh: sphere
        material: materials/uncoated.material.yaml
      - id: coated
        x: 0.75
        "y": 0.5
        mesh: sphere
        material: materials/carpaint.material.yaml
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
`
	renderYAML := func(sceneYAML string, files fstest.MapFS) *image.RGBA {
		t.Helper()
		return renderClearcoatYAML(t, width, height, sceneYAML, files)
	}

	sideBySideFiles := fstest.MapFS{
		"materials/carpaint.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nname: Car paint\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 1\nclearcoatRoughness: 0.05\n",
		)},
		"materials/uncoated.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nname: Uncoated\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 0\nclearcoatRoughness: 0.05\n",
		)},
	}
	img := renderYAML(sideBySideSceneYAML, sideBySideFiles)

	// Measure peak specular luma on the left (uncoated) sphere vs right (clearcoated) sphere.
	var maxLeft, maxRight float64
	for y := 20; y < height-25; y++ {
		for x := 30; x < width/2-6; x++ {
			if l := clearcoatLuma(img.RGBAAt(x, y)); math.IsNaN(l) || l > maxLeft {
				maxLeft = l
			}
		}
		for x := width/2 + 6; x < width-30; x++ {
			if l := clearcoatLuma(img.RGBAAt(x, y)); math.IsNaN(l) || l > maxRight {
				maxRight = l
			}
		}
	}
	if !(maxRight > maxLeft+40) {
		t.Errorf("clearcoat sphere peak luma %.1f did not exceed uncoated sphere %.1f by >40", maxRight, maxLeft)
	}
	assertReference(t, gametest.GoldenPath("", "clearcoat_carpaint"), img)

	// Byte-identical check: clearcoat: 0 (with or without clearcoatRoughness) must match omitting clearcoat completely.
	const singleBallScene = `version: 4
name: ClearcoatZero
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.785398
        rotY: 0.523599
        light:
          kind: directional
          intensity: 3.0
      - id: cam
        "y": 1
        posZ: 3.2
        rotX: -0.174533
        camera:
          projection: perspective
          current: true
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/ball.material.yaml
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
`
	baseline := renderYAML(singleBallScene, fstest.MapFS{
		"materials/ball.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nname: Base\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\n",
		)},
	})
	zeroCoat := renderYAML(singleBallScene, fstest.MapFS{
		"materials/ball.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nname: Base\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 0\nclearcoatRoughness: 0.05\n",
		)},
	})
	if !bytes.Equal(baseline.Pix, zeroCoat.Pix) {
		t.Fatal("clearcoat: 0 did not render byte-identical to an uncoated material")
	}
}

// TestClearcoatGLTFModelGoldenMatchesRender3D places a glTF model with KHR_materials_clearcoat
// through model: in a YAML scene (matching render3d's khronos_clearcoat.png camera, lighting, and
// geometry with scalar clearcoat factors from Khronos TextureTransformMultiTest), compares it
// against testdata/golden/gltf_clearcoat.png, checks agreement with render3d's khronos_clearcoat.png
// reference, and verifies pixel-close agreement with render3d.NewExtendedMaterialPipeline on the same model.
func TestClearcoatGLTFModelGoldenMatchesRender3D(t *testing.T) {
	const (
		width  = 224
		height = 160
	)
	// Read scalar KHR_materials_clearcoat factors directly from Khronos TextureTransformMultiTest.gltf.
	khronosPath := filepath.Join("..", "gltf", "testdata", "khronos", "TextureTransformMultiTest", "glTF", "TextureTransformMultiTest.gltf")
	kDoc, err := gltf.LoadFS(os.DirFS(filepath.Dir(khronosPath)), filepath.Base(khronosPath))
	if err != nil {
		t.Fatalf("gltf.LoadFS Khronos fixture: %v", err)
	}
	kNodes := make(map[string]int, len(kDoc.Nodes))
	for i, n := range kDoc.Nodes {
		kNodes[n.Name] = i
	}

	// Build a glTF document containing the uncoated crimson sphere, clearcoated crimson sphere,
	// and the 3 Khronos Clearcoat panels with their KHR_materials_clearcoat scalar factors.
	uncoatedSphere := clearcoatSphereMesh(math3d.Vec3{X: -0.52, Y: 0.46, Z: 0}, 0.38, 22, 32)
	coatedSphere := clearcoatSphereMesh(math3d.Vec3{X: 0.52, Y: 0.46, Z: 0}, 0.38, 22, 32)

	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Name: "Clearcoat"}},
		Materials: []gltf.Material{
			{
				Name:            "UncoatedCrimson",
				BaseColorFactor: math3d.Vec4{X: 0.72, Y: 0.08, Z: 0.09, W: 1},
				MetallicFactor:  0,
				RoughnessFactor: 0.75,
				AlphaMode:       gltf.AlphaOpaque,
				AlphaCutoff:     0.5,
			},
			{
				Name:            "CoatedCrimson",
				BaseColorFactor: math3d.Vec4{X: 0.72, Y: 0.08, Z: 0.09, W: 1},
				MetallicFactor:  0,
				RoughnessFactor: 0.75,
				AlphaMode:       gltf.AlphaOpaque,
				AlphaCutoff:     0.5,
				Clearcoat: &gltf.Clearcoat{
					Factor:          1.0,
					RoughnessFactor: 0.16,
				},
			},
		},
	}

	addMeshNode := func(name string, m render3d.Mesh, matIdx int) {
		mi := len(doc.Meshes)
		doc.Meshes = append(doc.Meshes, gltf.Mesh{
			Name: name,
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   matIdx,
				Positions:  m.Positions,
				Normals:    m.Normals,
				TexCoords0: m.UVs,
				Indices:    m.Indices,
			}},
		})
		ni := len(doc.Nodes)
		doc.Nodes = append(doc.Nodes, gltf.Node{
			Name:     name,
			Parent:   -1,
			Mesh:     mi,
			Skin:     -1,
			Camera:   -1,
			Scale:    math3d.Vec3{X: 1, Y: 1, Z: 1},
			Rotation: math3d.QuatIdentity(),
		})
		doc.Scenes[0].Roots = append(doc.Scenes[0].Roots, ni)
	}

	addMeshNode("UncoatedSphere", uncoatedSphere, 0)
	addMeshNode("CoatedSphere", coatedSphere, 1)

	panelSpecs := []struct {
		nodeName  string
		offsetX   float32
		roughOver float32
	}{
		{"ClearcoatUV0", -0.82, 0.16},
		{"ClearcoatRoughUV0", 0.0, -1},
		{"ClearcoatNormalUV0", 0.82, 0.18},
	}
	for _, ps := range panelSpecs {
		ni, ok := kNodes[ps.nodeName]
		if !ok {
			t.Fatalf("Khronos fixture missing node %q", ps.nodeName)
		}
		prim := kDoc.Meshes[kDoc.Nodes[ni].Mesh].Primitives[0]
		gm := kDoc.Materials[prim.Material]
		if gm.Clearcoat == nil {
			t.Fatalf("node %q material has nil Clearcoat", ps.nodeName)
		}
		ccRough := gm.Clearcoat.RoughnessFactor
		if ps.roughOver >= 0 {
			ccRough = ps.roughOver
		}
		matIdx := len(doc.Materials)
		doc.Materials = append(doc.Materials, gltf.Material{
			Name:            ps.nodeName + "Mat",
			BaseColorFactor: math3d.Vec4{X: 0.05, Y: 0.14, Z: 0.42, W: 1},
			MetallicFactor:  0,
			RoughnessFactor: 0.72,
			AlphaMode:       gltf.AlphaOpaque,
			AlphaCutoff:     0.5,
			Clearcoat: &gltf.Clearcoat{
				Factor:          gm.Clearcoat.Factor,
				RoughnessFactor: ccRough,
			},
		})
		pos := make([]math3d.Vec3, len(prim.Positions))
		for i, p := range prim.Positions {
			pos[i] = math3d.Vec3{X: p.X*3.2 + ps.offsetX, Y: p.Y*3.2 - 0.36, Z: 0}
		}
		addMeshNode(ps.nodeName, render3d.Mesh{
			Positions: pos,
			Normals:   append([]math3d.Vec3(nil), prim.Normals...),
			UVs:       append([]math3d.Vec2(nil), prim.TexCoords0...),
			Indices:   append([]uint32(nil), prim.Indices...),
		}, matIdx)
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "GLTF Clearcoat",
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "clearcoat_model", Model: "models/clearcoat_khronos.glb"}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), &mapModelResolver{
		models: map[string]*gltf.Document{"models/clearcoat_khronos.glb": doc},
	})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.12, Z: 2.55}, math3d.DegToRad(40), float32(width)/float32(height), 0.1, 20)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.06, Z: 0}, math3d.Vec3Up())

	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.16, Y: 0.18, Z: 0.24}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: -0.25, Y: -0.35, Z: -0.90}, Color: math3d.Vec3{X: 1.0, Y: 0.97, Z: 0.92}, Intensity: 3.0},
			{Direction: math3d.Vec3{X: 0.45, Y: -0.15, Z: -0.88}, Color: math3d.Vec3{X: 0.65, Y: 0.80, Z: 1.0}, Intensity: 1.5},
		},
		Point: []render3d.PointLight{
			{Position: math3d.Vec3{X: -0.82, Y: -0.36, Z: 1.3}, Color: math3d.Vec3{X: 1, Y: 0.98, Z: 0.95}, Intensity: 4.0, Range: 4.5},
			{Position: math3d.Vec3{X: 0.0, Y: -0.36, Z: 1.3}, Color: math3d.Vec3{X: 1, Y: 0.98, Z: 0.95}, Intensity: 4.0, Range: 4.5},
			{Position: math3d.Vec3{X: 0.82, Y: -0.36, Z: 1.3}, Color: math3d.Vec3{X: 1, Y: 0.98, Z: 0.95}, Intensity: 4.0, Range: 4.5},
		},
	}

	// Render through scenemodel.Renderer.
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "gltf-clearcoat",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(width, height)
	if _, err := r.Prepare(cam, rig); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x111520)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	gotImg := image.NewRGBA(sr.Image().Bounds())
	copy(gotImg.Pix, sr.Image().Pix)
	assertReference(t, gametest.GoldenPath("", "gltf_clearcoat"), gotImg)

	// 1. Compare directly against render3d.NewExtendedMaterialPipeline rendering the exact same glTF model.
	srRef := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer srRef.Close()
	refDev := srRef.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, refDev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.WriteCamera(cam)
	lightBuf, err := render3d.NewLightBuffer(nil, refDev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer func() { _ = lightBuf.Close() }()
	extDefs, err := render3d.NewExtendedMaterialDefaults(nil, refDev, render3d.MaterialDefaultsOptions{Label: "cc-ref"})
	if err != nil {
		t.Fatalf("NewExtendedMaterialDefaults: %v", err)
	}
	defer func() { _ = extDefs.Close() }()
	extPipe, err := render3d.NewExtendedMaterialPipeline(nil, refDev, camBuf.Layout(), extDefs.Layout(), render3d.ExtendedMaterialPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		LightLayout: lightBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewExtendedMaterialPipeline: %v", err)
	}
	extMats, err := render3d.UploadGLTFExtendedMaterials(nil, refDev, extDefs, doc, render3d.GLTFMaterialUpload{Label: "cc-ref"})
	if err != nil {
		t.Fatalf("UploadGLTFExtendedMaterials: %v", err)
	}
	defer func() { _ = extMats.Close() }()
	var refMeshes []*render3d.GPUMesh
	var refMatIdx []int
	for _, mesh := range doc.Meshes {
		prim := mesh.Primitives[0]
		gm, err := render3d.UploadMesh(nil, refDev, render3d.Mesh{
			Positions: prim.Positions,
			Normals:   prim.Normals,
			UVs:       prim.TexCoords0,
			Indices:   prim.Indices,
		}, render3d.MeshUpload{Label: mesh.Name})
		if err != nil {
			t.Fatalf("UploadMesh %s: %v", mesh.Name, err)
		}
		defer func() { _ = gm.Close() }()
		refMeshes = append(refMeshes, gm)
		refMatIdx = append(refMatIdx, prim.Material)
	}
	refEnc := refDev.BeginEncoder()
	refPass := refEnc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x111520)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	refPass.SetPipeline(extPipe)
	refPass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	refPass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
	for i, gm := range refMeshes {
		extMats.ExtendedMaterial(refMatIdx[i]).Bind(refPass)
		gm.Draw(refPass)
	}
	refPass.End()
	refDev.Submit(refEnc.Finish())
	srRef.WaitIdle()
	if err := srRef.LastError(); err != nil {
		t.Fatalf("render3d reference software renderer: %v", err)
	}
	refImg := srRef.Image()
	matchedExact := 0
	for y := range height {
		for x := range width {
			a := gotImg.RGBAAt(x, y)
			b := refImg.RGBAAt(x, y)
			if absDiff(a.R, b.R) <= 3 && absDiff(a.G, b.G) <= 3 && absDiff(a.B, b.B) <= 3 {
				matchedExact++
			}
		}
	}
	if ratio := float64(matchedExact) / float64(width*height); !(ratio >= 0.995) {
		t.Errorf("scenemodel vs render3d ExtendedMaterialLitWGSL matched %.2f%% of pixels within 3/255, want >= 99.5%%", ratio*100)
	}

	// 2. Compare against render3d's committed khronos_clearcoat.png golden reference.
	// khronos_clearcoat.png uses procedural clearcoat maps on the 3 bottom panels and ribbed clearcoat
	// normal map on the right sphere (maps are out of scope for #3223); the uncoated sphere, background,
	// and clearcoat highlight intensity on the coated sphere match within tolerance.
	khronosRefPath := filepath.Join("..", "render3d", "testdata", "golden", "khronos_clearcoat.png")
	f, err := os.Open(khronosRefPath)
	if err != nil {
		t.Fatalf("open %s: %v", khronosRefPath, err)
	}
	defer f.Close()
	khronosRef, err := png.Decode(f)
	if err != nil {
		t.Fatalf("decode %s: %v", khronosRefPath, err)
	}
	kb := khronosRef.Bounds()
	if kb.Dx() != width || kb.Dy() != height {
		t.Fatalf("khronos_clearcoat.png size %dx%d != %dx%d", kb.Dx(), kb.Dy(), width, height)
	}

	// Top-left quadrant (uncoated sphere + background) must match khronos_clearcoat.png tightly.
	topLeftMatched, topLeftTotal := 0, 0
	var gotPeakLeft, gotPeakRight, refPeakRight float64
	for y := range height / 2 {
		for x := range width {
			a := gotImg.RGBAAt(x, y)
			br, bg, bb, _ := khronosRef.At(kb.Min.X+x, kb.Min.Y+y).RGBA()
			b := color.RGBA{R: uint8(br >> 8), G: uint8(bg >> 8), B: uint8(bb >> 8), A: 255}
			if x < width/2 {
				topLeftTotal++
				if absDiff(a.R, b.R) <= 4 && absDiff(a.G, b.G) <= 4 && absDiff(a.B, b.B) <= 4 {
					topLeftMatched++
				}
				if l := clearcoatLuma(a); math.IsNaN(l) || l > gotPeakLeft {
					gotPeakLeft = l
				}
			} else {
				if l := clearcoatLuma(a); math.IsNaN(l) || l > gotPeakRight {
					gotPeakRight = l
				}
				if l := clearcoatLuma(b); math.IsNaN(l) || l > refPeakRight {
					refPeakRight = l
				}
			}
		}
	}
	if ratio := float64(topLeftMatched) / float64(topLeftTotal); !(ratio >= 0.99) {
		t.Errorf("top-left (uncoated sphere + bg) matched %.2f%% of khronos_clearcoat.png, want >= 99%%", ratio*100)
	}
	if !(gotPeakRight > gotPeakLeft+25) {
		t.Errorf("glTF clearcoated sphere peak luma %.1f did not exceed uncoated sphere %.1f by >25", gotPeakRight, gotPeakLeft)
	}
	if !(math.Abs(gotPeakRight-refPeakRight) <= 30) {
		t.Errorf("glTF clearcoated sphere peak luma %.1f differs from khronos_clearcoat.png %.1f by >30", gotPeakRight, refPeakRight)
	}
	// Whole-image channel mean difference vs khronos_clearcoat.png stays small.
	var totalMAD float64
	for y := range height {
		for x := range width {
			a := gotImg.RGBAAt(x, y)
			br, bg, bb, _ := khronosRef.At(kb.Min.X+x, kb.Min.Y+y).RGBA()
			totalMAD += float64(absDiff(a.R, uint8(br>>8))) + float64(absDiff(a.G, uint8(bg>>8))) + float64(absDiff(a.B, uint8(bb>>8)))
		}
	}
	meanDiff := totalMAD / float64(width*height*3)
	if !(meanDiff <= 8.0) {
		t.Errorf("mean channel difference vs khronos_clearcoat.png = %.2f/255, want <= 8.0", meanDiff)
	}
}

// TestClearcoatFullAndNoGPUComputeProfiles verifies clearcoat shading across directional light,
// clustered/fallback local point light, and sky/probe IBL on both the full GPU profile and
// nsgotest.NoGPUCompute().
func TestClearcoatFullAndNoGPUComputeProfiles(t *testing.T) {
	const (
		w = 160
		h = 120
	)
	const sceneYAML = `version: 4
name: ClearcoatProfiles
environment:
  sky:
    kind: gradient
    zenith: '#88b8ff'
    horizon: '#dce8ff'
    ground: '#30343e'
  iblIntensity: 1.0
  tonemapping: none
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.7
        rotY: 0.45
        light:
          kind: directional
          intensity: 2.0
      - id: local_lamp
        x: 0.75
        "y": 0.9
        posZ: 1.5
        light:
          kind: point
          color: '#ffffff'
          intensity: 5.0
          range: 8.0
      - id: cam
        "y": 0.6
        posZ: 3.4
        rotX: -0.1
        camera:
          projection: perspective
          current: true
      - id: uncoated
        x: -0.75
        "y": 0.4
        mesh: sphere
        material: materials/uncoated.material.yaml
      - id: coated
        x: 0.75
        "y": 0.4
        mesh: sphere
        material: materials/coated.material.yaml
`
	fsys := fstest.MapFS{
		"materials/coated.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 1\nclearcoatRoughness: 0.05\n",
		)},
		"materials/uncoated.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 0\n",
		)},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}

	profiles := []struct {
		name        string
		opts        []nsgotest.Option
		wantCluster bool
	}{
		{name: "full", wantCluster: true},
		{name: "no-gpu-compute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}, wantCluster: false},
	}

	var shots [2]*image.RGBA
	for pi, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			sc := scene3d.NewScene()
			built, err := scenemodel.Build(doc, sc.Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			cam, ok := built.ActiveCamera(float32(w) / float32(h))
			if !ok || cam == nil {
				t.Fatal("scene has no active camera")
			}
			var rend *scenemodel.Renderer
			var initErr error
			drew := false

			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "cc-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						rend, initErr = scenemodel.NewRenderer(cx, d, built, scenemodel.RendererOptions{
							Label:       "cc-" + prof.name,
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
						if _, err := rend.PrepareScene(cam); err != nil {
							t.Errorf("PrepareScene: %v", err)
							return
						}
						pass := f.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: core.RGB(0x10141c),
							}},
							DepthStencil: &gpu.DepthStencilAttachment{
								DepthLoadOp:  gpu.LoadClear,
								DepthStoreOp: gpu.StoreDiscard,
								ClearDepth:   1,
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
			shot, err := app.GPUReadPixels("id:cc-view")
			if err != nil {
				t.Fatalf("GPUReadPixels (%s): %v", prof.name, err)
			}
			shots[pi] = shot

			var maxLeft, maxRight float64
			for y := 10; y < h-10; y++ {
				for x := 10; x < w/2-4; x++ {
					if l := clearcoatLuma(shot.RGBAAt(x, y)); math.IsNaN(l) || l > maxLeft {
						maxLeft = l
					}
				}
				for x := w/2 + 4; x < w-10; x++ {
					if l := clearcoatLuma(shot.RGBAAt(x, y)); math.IsNaN(l) || l > maxRight {
						maxRight = l
					}
				}
			}
			if !(maxRight > maxLeft+30) {
				t.Errorf("%s: coated sphere peak luma %.1f did not exceed uncoated %.1f by >30", prof.name, maxRight, maxLeft)
			}
		})
	}

	if shots[0] != nil && shots[1] != nil {
		maxDiff := uint8(0)
		for i := range shots[0].Pix {
			if d := absDiff(shots[0].Pix[i], shots[1].Pix[i]); d > maxDiff {
				maxDiff = d
			}
		}
		if maxDiff > 2 {
			t.Errorf("full vs NoGPUCompute profile max channel diff = %d, want <= 2", maxDiff)
		}
	}
}

// TestClearcoatShadesClusteredLocalLightAndProbeIBL isolates clustered local lights (zero directional
// and zero ambient) and probe/sky IBL (zero direct lights) to verify clearcoat adds a sharp specular
// reflection in each lighting path independently.
func TestClearcoatShadesClusteredLocalLightAndProbeIBL(t *testing.T) {
	const (
		w = 96
		h = 96
	)
	renderCase := func(t *testing.T, sceneYAML string, clearcoat string) *image.RGBA {
		t.Helper()
		fsys := fstest.MapFS{
			"materials/ball.material.yaml": &fstest.MapFile{Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#22080a'\nmetallic: 0.0\nroughness: 0.85\n" + clearcoat,
			)},
		}
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		sc := scene3d.NewScene()
		built, err := scenemodel.Build(doc, sc.Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(1)
		if !ok || cam == nil {
			t.Fatal("scene has no active camera")
		}
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "cc-iso",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()
		r.SetViewport(w, h)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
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
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	peakLuma := func(img *image.RGBA) float64 {
		var peak float64
		for y := 10; y < h-10; y++ {
			for x := 10; x < w-10; x++ {
				if l := clearcoatLuma(img.RGBAAt(x, y)); l > peak {
					peak = l
				}
			}
		}
		return peak
	}

	// 1. Local point light only (no directional light, black ambient, no sky IBL).
	const localOnlyYAML = `version: 4
name: LocalOnly
environment:
  ambientColor: '#000000'
  ambientIntensity: 0
  iblIntensity: 0
  tonemapping: none
layers:
  - name: main
    objects:
      - id: lamp
        posZ: 2.0
        light:
          kind: point
          color: '#ffffff'
          intensity: 8.0
          range: 10.0
      - id: cam
        posZ: 2.5
        camera:
          projection: perspective
          current: true
      - id: ball
        mesh: sphere
        material: materials/ball.material.yaml
`
	localUncoated := peakLuma(renderCase(t, localOnlyYAML, ""))
	localCoated := peakLuma(renderCase(t, localOnlyYAML, "clearcoat: 1\nclearcoatRoughness: 0.12\n"))
	if !(localCoated > localUncoated+40) {
		t.Errorf("local point light clearcoat peak %.1f did not exceed uncoated %.1f by >40", localCoated, localUncoated)
	}

	// 2. Sky / Probe IBL only (no direct lights, black ambient, bright gradient sky).
	const iblOnlyYAML = `version: 4
name: IBLOnly
environment:
  ambientColor: '#000000'
  ambientIntensity: 0
  iblIntensity: 1.0
  sky:
    kind: gradient
    zenith: '#ffffff'
    horizon: '#88bbff'
    ground: '#101420'
  tonemapping: none
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          projection: perspective
          current: true
      - id: ball
        mesh: sphere
        material: materials/ball.material.yaml
`
	iblUncoated := peakLuma(renderCase(t, iblOnlyYAML, ""))
	iblCoated := peakLuma(renderCase(t, iblOnlyYAML, "clearcoat: 1\nclearcoatRoughness: 0.05\n"))
	if !(iblCoated > iblUncoated+15) {
		t.Errorf("probe/sky IBL clearcoat peak %.1f did not exceed uncoated %.1f by >15", iblCoated, iblUncoated)
	}
}

// TestClearcoatUnderAreaLight checks that a rectangular area light, which reaches parts through the clustered local lights, draws the coat: a black, fully rough sphere lit only by a softbox shows the softbox's sharp reflection when coated and almost nothing at clearcoat: 0.
func TestClearcoatUnderAreaLight(t *testing.T) {
	const (
		width  = 160
		height = 120
	)
	const sceneYAML = `version: 4
name: ClearcoatAreaLight
layers:
  - name: main
    objects:
      - id: softbox
        "y": 2
        rotX: -1.5708
        light:
          kind: area
          size: [2, 1]
          intensity: 40
      - id: cam
        "y": 2.5
        posZ: 5
        rotX: -0.4
        camera:
          fov: 30
          current: true
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/ball.material.yaml
`
	render := func(clearcoat string) float64 {
		t.Helper()
		img := renderClearcoatYAML(t, width, height, sceneYAML, fstest.MapFS{
			"materials/ball.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Ball\nbaseColor: '#000000'\nmetallic: 0\nroughness: 1\nclearcoat: " + clearcoat + "\nclearcoatRoughness: 0.05\n")},
		})
		var best float64
		for y := range height {
			for x := range width {
				best = max(best, clearcoatLuma(img.RGBAAt(x, y)))
			}
		}
		return best
	}
	uncoated, coated := render("0"), render("1")
	if !(coated > uncoated+30) {
		t.Errorf("coated sphere under an area light peaks at luma %.1f, uncoated at %.1f, want the coat to add more than 30", coated, uncoated)
	}
}

// TestClearcoatMapsModulateRendering verifies that Renderer samples ClearcoatTexture,
// ClearcoatRoughnessTexture, and ClearcoatNormalTexture on the software GPU.
func TestClearcoatMapsModulateRendering(t *testing.T) {
	const (
		width  = 96
		height = 96
	)
	const sceneYAML = `version: 4
name: ClearcoatMaps
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.7
        rotY: 0.45
        light:
          kind: directional
          intensity: 4
      - id: cam
        posZ: 3.2
        camera:
          fov: 35
          current: true
      - id: ball
        mesh: sphere
        material: materials/ball.material.yaml
`
	const matYAML = "type: material\nversion: 1\nname: Ball\nbaseColor: '#000000'\nmetallic: 0\nroughness: 1\nclearcoat: 1\nclearcoatRoughness: 0.05\n"

	renderWith := func(configure func(m *scenemodel.Material)) *image.RGBA {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		scene := scene3d.NewScene()
		built, err := scenemodel.Build(doc, scene.Root(), scenemodel.NewAssets(fstest.MapFS{
			"materials/ball.material.yaml": {Data: []byte(matYAML)},
		}))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range built.Drawables {
			if d.Object == "ball" {
				for pi := range d.Parts {
					configure(&d.Parts[pi].Material)
					if d.Parts[pi].Material.ClearcoatNormalTexture != nil && len(d.Parts[pi].Mesh.Tangents) == 0 {
						if err := d.Parts[pi].Mesh.GenerateMikkTSpaceTangents(); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		}
		cam, ok := built.ActiveCamera(float32(width) / float32(height))
		if !ok || cam == nil {
			t.Fatal("scene has no active camera")
		}
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "clearcoat-maps",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		r.SetViewport(float32(width), float32(height))
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1,
			},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	peakAndPos := func(img *image.RGBA) (best float64, bx, by int) {
		for y := range height {
			for x := range width {
				if l := clearcoatLuma(img.RGBAAt(x, y)); l > best {
					best, bx, by = l, x, y
				}
			}
		}
		return best, bx, by
	}

	solidTex := func(name string, c color.NRGBA) *scenemodel.Texture {
		return &scenemodel.Texture{Name: name, Image: solidNRGBAImage(4, 4, c), Sampler: render3d.SamplerLinearRepeat()}
	}

	// 1. ClearcoatTexture = 0 suppresses the coat highlight completely.
	fullCoat := renderWith(func(m *scenemodel.Material) {
		m.ClearcoatTexture = solidTex("cc_full", color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	})
	zeroCoat := renderWith(func(m *scenemodel.Material) {
		m.ClearcoatTexture = solidTex("cc_zero", color.NRGBA{R: 0, G: 255, B: 255, A: 255})
	})
	fullPeak, fullX, fullY := peakAndPos(fullCoat)
	zeroPeak, _, _ := peakAndPos(zeroCoat)
	if !(fullPeak > zeroPeak+40) {
		t.Fatalf("ClearcoatTexture peak luma: full=%.1f vs zero=%.1f, want full > zero+40", fullPeak, zeroPeak)
	}

	// 2. ClearcoatRoughnessTexture green channel modulates roughness (rough coat has lower specular peak than sharp coat).
	sharpCoat := renderWith(func(m *scenemodel.Material) {
		m.ClearcoatRoughness = 1
		m.ClearcoatRoughnessTexture = solidTex("cc_sharp", color.NRGBA{R: 255, G: 12, B: 255, A: 255})
	})
	roughCoat := renderWith(func(m *scenemodel.Material) {
		m.ClearcoatRoughness = 1
		m.ClearcoatRoughnessTexture = solidTex("cc_rough", color.NRGBA{R: 0, G: 255, B: 0, A: 255})
	})
	sharpPeak, _, _ := peakAndPos(sharpCoat)
	roughPeak, _, _ := peakAndPos(roughCoat)
	if !(sharpPeak > roughPeak+30) {
		t.Fatalf("ClearcoatRoughnessTexture peak luma: sharp=%.1f vs rough=%.1f, want sharp > rough+30", sharpPeak, roughPeak)
	}

	// 3. Tilted ClearcoatNormalTexture shifts the coat highlight away from the unperturbed peak.
	tiltedCoat := renderWith(func(m *scenemodel.Material) {
		m.ClearcoatNormalTexture = solidTex("cc_tilt", color.NRGBA{R: 200, G: 128, B: 230, A: 255})
		m.ClearcoatNormalScale = 1
	})
	tiltedPeak, tiltX, tiltY := peakAndPos(tiltedCoat)
	if !(tiltedPeak >= 50) {
		t.Fatalf("tilted ClearcoatNormalTexture peak luma = %.1f, want visible highlight >= 50", tiltedPeak)
	}
	if !(math.Abs(float64(tiltX-fullX))+math.Abs(float64(tiltY-fullY)) >= 3) {
		t.Fatalf("ClearcoatNormalTexture did not move highlight: tilted=(%d,%d) vs full=(%d,%d)", tiltX, tiltY, fullX, fullY)
	}

	// 4. ClearcoatNormalScale == 0 disables coat normal perturbation (matches unperturbed coat).
	zeroScaleCoat := renderWith(func(m *scenemodel.Material) {
		m.ClearcoatNormalTexture = solidTex("cc_tilt_zero", color.NRGBA{R: 200, G: 128, B: 230, A: 255})
		m.ClearcoatNormalScale = 0
	})
	if !bytes.Equal(zeroScaleCoat.Pix, fullCoat.Pix) {
		t.Fatal("ClearcoatNormalScale=0 did not match unperturbed clearcoat byte-for-byte")
	}

	// 5. ClearcoatNormalTexture + base NormalTexture simultaneously perturb coat and base independently.
	bothNormals := renderWith(func(m *scenemodel.Material) {
		m.NormalTexture = solidTex("base_tilt", color.NRGBA{R: 56, G: 128, B: 230, A: 255})
		m.NormalScale = 1
		m.ClearcoatNormalTexture = solidTex("cc_tilt_both", color.NRGBA{R: 200, G: 128, B: 230, A: 255})
		m.ClearcoatNormalScale = 1
	})
	bothPeak, bothX, bothY := peakAndPos(bothNormals)
	if !(bothPeak >= 50) {
		t.Fatalf("combined base+clearcoat normal peak luma = %.1f, want >= 50", bothPeak)
	}
	// On a black fully rough base, the specular peak comes purely from the coat and must stay at the coat normal's shifted position.
	if !(math.Abs(float64(bothX-tiltX))+math.Abs(float64(bothY-tiltY)) <= 1) {
		t.Fatalf("combined normal highlight at (%d,%d), want coat-shifted (%d,%d)", bothX, bothY, tiltX, tiltY)
	}
}

// TestBuildGeneratesTangentsForClearcoatNormalTextureWithoutBaseNormal checks that
// scenemodel.Build generates MikkTSpace tangents automatically when a glTF material
// sets clearcoatNormalTexture without a base normalTexture or authored TANGENT attribute.
func TestBuildGeneratesTangentsForClearcoatNormalTextureWithoutBaseNormal(t *testing.T) {
	sphere := clearcoatSphereMesh(math3d.Vec3{}, 0.6, 12, 16)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, solidNRGBAImage(2, 2, color.NRGBA{R: 245, G: 128, B: 165, A: 255})); err != nil {
		t.Fatal(err)
	}
	doc := &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0}}},
		Buffers:     []gltf.Buffer{{ByteLength: pngBuf.Len(), Data: pngBuf.Bytes()}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: pngBuf.Len()}},
		Images:      []gltf.Image{{Name: "cc_norm", MimeType: "image/png", BufferView: 0}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:            "CoatNormalOnly",
			BaseColorFactor: math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1},
			RoughnessFactor: 1,
			Clearcoat: &gltf.Clearcoat{
				Factor:          1,
				RoughnessFactor: 0.05,
				NormalTexture:   &gltf.TextureRef{TextureIndex: 0, Scale: 1},
			},
		}},
		Meshes: []gltf.Mesh{{
			Name: "Sphere",
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   0,
				Positions:  sphere.Positions,
				Normals:    sphere.Normals,
				TexCoords0: sphere.UVs,
				Indices:    sphere.Indices,
				Bounds:     sphere.Bounds(),
			}},
		}},
		Nodes: []gltf.Node{{
			Name:        "SphereNode",
			Parent:      -1,
			Mesh:        0,
			Skin:        -1,
			Camera:      -1,
			Light:       -1,
			Scale:       math3d.Vec3One(),
			Rotation:    math3d.QuatIdentity(),
			LocalMatrix: math3d.Mat4Identity(),
			WorldMatrix: math3d.Mat4Identity(),
		}},
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.7
        rotY: 0.45
        light:
          kind: directional
          intensity: 4
      - id: cam
        posZ: 3.2
        camera:
          fov: 35
          current: true
      - id: coated
        model: models/coat_norm.glb
`))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/coat_norm.glb": doc}})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("drawables = %d, want 1 drawable with 1 part", len(built.Drawables))
	}
	part := built.Drawables[0].Parts[0]
	if part.Material.NormalTexture != nil {
		t.Fatal("expected nil base NormalTexture")
	}
	if part.Material.ClearcoatNormalTexture == nil || part.Material.ClearcoatNormalScale != 1 {
		t.Fatalf("ClearcoatNormalTexture=%v scale=%v, want non-nil with scale 1", part.Material.ClearcoatNormalTexture, part.Material.ClearcoatNormalScale)
	}
	if len(part.Mesh.Tangents) != len(part.Mesh.Positions) {
		t.Fatalf("auto-generated tangents = %d, want %d", len(part.Mesh.Tangents), len(part.Mesh.Positions))
	}

	// Verify Renderer draws it cleanly on the software GPU without manual tangent generation.
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "coat-auto-tan", DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(64, 64)
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("missing active camera")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
}
