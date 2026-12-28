package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func buildTestGLTFModel(t *testing.T) []byte {
	t.Helper()
	sceneYAML := `
version: 4
name: ModelSource
layers:
  - name: root
    objects:
      - id: hull
        x: 0.5
        "y": 0.25
        mesh: box
        material: materials/hull.material.yaml
        children:
          - id: turret
            "y": 0.75
            rotY: 30
            mesh: cylinder
            material: materials/turret.material.yaml
`
	fsys := fstest.MapFS{
		"materials/hull.material.yaml": &fstest.MapFile{Data: []byte(`
type: material
version: 1
name: Hull
baseColor: '#4c80b3'
metallic: 0.2
roughness: 0.6
`)},
		"materials/turret.material.yaml": &fstest.MapFile{Data: []byte(`
type: material
version: 1
name: Turret
baseColor: '#ccb333'
metallic: 0.8
roughness: 0.3
`)},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("parse model source scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("build model source scene: %v", err)
	}
	data, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{})
	if err != nil {
		t.Fatalf("EncodeGLB model source: %v", err)
	}
	return data
}

func buildCompositeTestScene(t *testing.T) (*sceneformat.SceneDoc, *scenemodel.Built, fstest.MapFS) {
	t.Helper()
	modelGLB := buildTestGLTFModel(t)
	fsys := fstest.MapFS{
		"models/vehicle.glb": &fstest.MapFile{Data: modelGLB},
		"materials/red.material.yaml": &fstest.MapFile{Data: []byte(`
type: material
version: 1
name: Red
baseColor: '#d9261f'
metallic: 0.1
roughness: 0.45
emissive: '#220800'
doubleSided: true
`)},
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(`
type: material
version: 1
name: Glass
baseColor: '#66ccf2'
opacity: 0.55
metallic: 0.0
roughness: 0.15
alpha:
  mode: blend
`)},
		"materials/cutout.material.yaml": &fstest.MapFile{Data: []byte(`
type: material
version: 1
name: Cutout
baseColor: '#33bf4d'
metallic: 0.0
roughness: 0.8
alpha:
  mode: cutout
  cutoff: 0.4
`)},
		"materials/hdr.material.yaml": &fstest.MapFile{Data: []byte(`
type: material
version: 1
name: Glow
baseColor: '#333333'
metallic: 0.0
roughness: 0.5
emissive: '#ff8040'
`)},
	}

	sceneYAML := `
version: 4
name: Composite
layers:
  - name: main
    objects:
      - id: cam_persp
        x: 3
        "y": 2.5
        posZ: 6
        rotY: 20
        camera:
          fov: 50
          near: 0.2
          far: 120
          current: true
      - id: cam_ortho
        "y": 5
        camera:
          projection: orthographic
          orthoHeight: 8
          near: 0.5
          far: 80
      - id: prim_box
        x: -2
        "y": 0.5
        posZ: 0.25
        rotX: 15
        rotY: 45
        rotZ: -10
        scaleX: 1.2
        scaleY: 0.8
        scaleZ: 1.5
        mesh: box
        material: materials/red.material.yaml
      - id: prim_sphere
        x: 2
        "y": 0.6
        mesh: sphere
        material: materials/glass.material.yaml
      - id: prim_hdr
        x: 0
        "y": 1.6
        posZ: -1.5
        mesh: box
        material: materials/hdr.material.yaml
      - id: full_model
        x: -0.5
        posZ: -2
        model: models/vehicle.glb
      - id: node_model
        x: 1.5
        posZ: -2
        model: models/vehicle.glb
        modelNode: hull
      - id: csg_arch
        x: 0
        "y": 0.5
        posZ: 1.5
        csg:
          op: union
        children:
          - id: csg_outer
            csg:
              shape: box
              size: [1.4, 1.0, 1.0]
            material: materials/cutout.material.yaml
          - id: csg_hole
            "y": -0.1
            csg:
              shape: cylinder
              radius: 0.35
              height: 1.5
              segments: 12
              op: subtract
            material: materials/red.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("parse composite scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("build composite scene: %v", err)
	}
	// Exercise HDR emissive (> 1) -> KHR_materials_emissive_strength round-trip.
	for _, d := range built.Drawables {
		if d.Object == "prim_hdr" && len(d.Parts) > 0 {
			d.Parts[0].Material.Emissive = math3d.Vec3{X: 2.0, Y: 1.0, Z: 0.5}
		}
	}
	return doc, built, fsys
}

func TestEncodeGLBRoundTripAndDeterminism(t *testing.T) {
	_, built, _ := buildCompositeTestScene(t)

	glb1, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{})
	if err != nil {
		t.Fatalf("EncodeGLB(1): %v", err)
	}
	glb2, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{})
	if err != nil {
		t.Fatalf("EncodeGLB(2): %v", err)
	}
	if !bytes.Equal(glb1, glb2) {
		t.Fatal("EncodeGLB output is not byte-identical across repeated calls")
	}

	validateGLBSpec(t, glb1)

	doc, err := gltf.Load(glb1, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if doc.Asset.Version != "2.0" {
		t.Fatalf("asset.version = %q, want 2.0", doc.Asset.Version)
	}
	if doc.Asset.Generator == "" {
		t.Fatal("asset.generator is empty")
	}

	nodeByName := make(map[string]*gltf.Node, len(doc.Nodes))
	for i := range doc.Nodes {
		nodeByName[doc.Nodes[i].Name] = &doc.Nodes[i]
	}

	// Verify layer root, objects, model sub-nodes, and modelNode sub-nodes exist with expected names.
	wantNames := []string{
		"main",
		"cam_persp",
		"cam_ortho",
		"prim_box",
		"prim_sphere",
		"prim_hdr",
		"full_model",
		"full_model/root",
		"full_model/hull",
		"full_model/turret",
		"node_model",
		"node_model/turret",
		"csg_arch",
		"csg_outer",
		"csg_hole",
	}
	for _, name := range wantNames {
		if _, ok := nodeByName[name]; !ok {
			t.Errorf("missing expected glTF node %q (have: %v)", name, nodeNames(doc))
		}
	}

	// Verify hierarchy relationships.
	assertChildOf(t, doc, "cam_persp", "main")
	assertChildOf(t, doc, "prim_box", "main")
	assertChildOf(t, doc, "full_model/root", "full_model")
	assertChildOf(t, doc, "full_model/hull", "full_model/root")
	assertChildOf(t, doc, "full_model/turret", "full_model/hull")
	assertChildOf(t, doc, "node_model/turret", "node_model")
	assertChildOf(t, doc, "csg_outer", "csg_arch")
	assertChildOf(t, doc, "csg_hole", "csg_arch")

	// Verify local TRS within 1e-6 for every Built.Objects node.
	for id, srcNode := range built.Objects {
		gn, ok := nodeByName[id]
		if !ok {
			t.Errorf("Built object %q missing in glTF", id)
			continue
		}
		assertTransformNear(t, id, gn.Transform(), srcNode.Local, 1e-6)
	}

	// Verify cameras on their nodes.
	if camNode := nodeByName["cam_persp"]; camNode == nil || camNode.Camera < 0 {
		t.Fatal("cam_persp missing glTF camera")
	} else {
		gc := doc.Cameras[camNode.Camera]
		if gc.Type != gltf.CameraPerspective {
			t.Errorf("cam_persp type = %q, want perspective", gc.Type)
		}
		if !(math.Abs(float64(gc.YFOV-math3d.DegToRad(50))) <= 1e-5) {
			t.Errorf("cam_persp yfov = %v, want %v", gc.YFOV, math3d.DegToRad(50))
		}
		if !(math.Abs(float64(gc.ZNear-0.2)) <= 1e-5) || !(math.Abs(float64(gc.ZFar-120)) <= 1e-5) {
			t.Errorf("cam_persp clip = (%v, %v), want (0.2, 120)", gc.ZNear, gc.ZFar)
		}
	}
	if camNode := nodeByName["cam_ortho"]; camNode == nil || camNode.Camera < 0 {
		t.Fatal("cam_ortho missing glTF camera")
	} else {
		gc := doc.Cameras[camNode.Camera]
		if gc.Type != gltf.CameraOrthographic {
			t.Errorf("cam_ortho type = %q, want orthographic", gc.Type)
		}
		if !(math.Abs(float64(gc.YMag-4)) <= 1e-5) || !(math.Abs(float64(gc.XMag-4)) <= 1e-5) {
			t.Errorf("cam_ortho mag = (%v, %v), want (4, 4)", gc.XMag, gc.YMag)
		}
	}

	// Verify mesh triangle counts and material factors match Built.Drawables.
	checkDrawable := func(gltfName string, srcNode *scene3d.Node) {
		t.Helper()
		gn := nodeByName[gltfName]
		if gn == nil || gn.Mesh < 0 {
			t.Fatalf("node %q missing mesh", gltfName)
		}
		var srcD *scenemodel.Drawable
		for _, d := range built.Drawables {
			if d.Node == srcNode {
				srcD = d
				break
			}
		}
		if srcD == nil {
			t.Fatalf("Built has no drawable for %q", gltfName)
		}
		gm := doc.Meshes[gn.Mesh]
		if len(gm.Primitives) != len(srcD.Parts) {
			t.Fatalf("%q: primitives = %d, want %d", gltfName, len(gm.Primitives), len(srcD.Parts))
		}
		for pi, part := range srcD.Parts {
			prim := gm.Primitives[pi]
			if len(prim.Indices) != len(part.Mesh.Indices) {
				t.Errorf("%q prim %d: index count = %d, want %d", gltfName, pi, len(prim.Indices), len(part.Mesh.Indices))
			}
			if prim.Material < 0 || prim.Material >= len(doc.Materials) {
				t.Fatalf("%q prim %d: invalid material %d", gltfName, pi, prim.Material)
			}
			gmat := doc.Materials[prim.Material]
			assertVec4Near(t, gltfName+" baseColor", gmat.BaseColorFactor, part.Material.BaseColor, 1e-6)
			if !(math.Abs(float64(gmat.MetallicFactor-part.Material.Metallic)) <= 1e-6) {
				t.Errorf("%q metallic = %v, want %v", gltfName, gmat.MetallicFactor, part.Material.Metallic)
			}
			if !(math.Abs(float64(gmat.RoughnessFactor-part.Material.Roughness)) <= 1e-6) {
				t.Errorf("%q roughness = %v, want %v", gltfName, gmat.RoughnessFactor, part.Material.Roughness)
			}
			strength, err := gmat.EmissiveStrength()
			if err != nil {
				t.Fatalf("%q EmissiveStrength: %v", gltfName, err)
			}
			gotEmissive := gmat.EmissiveFactor.Scale(strength)
			assertVec3Near(t, gltfName+" emissive", gotEmissive, part.Material.Emissive, 1e-5)
			if gmat.DoubleSided != part.Material.DoubleSided {
				t.Errorf("%q doubleSided = %v, want %v", gltfName, gmat.DoubleSided, part.Material.DoubleSided)
			}
			gotAlpha, err := render3d.AlphaModeFromGLTF(gmat.AlphaMode)
			if err != nil {
				t.Fatalf("%q AlphaModeFromGLTF: %v", gltfName, err)
			}
			if gotAlpha != part.Material.AlphaMode {
				t.Errorf("%q alphaMode = %v, want %v", gltfName, gotAlpha, part.Material.AlphaMode)
			}
			if part.Material.AlphaMode == render3d.AlphaMask && !(math.Abs(float64(gmat.AlphaCutoff-part.Material.AlphaCutoff)) <= 1e-6) {
				t.Errorf("%q alphaCutoff = %v, want %v", gltfName, gmat.AlphaCutoff, part.Material.AlphaCutoff)
			}
		}
	}

	checkDrawable("prim_box", built.Objects["prim_box"])
	checkDrawable("prim_sphere", built.Objects["prim_sphere"])
	checkDrawable("prim_hdr", built.Objects["prim_hdr"])
	checkDrawable("node_model", built.Objects["node_model"])
	checkDrawable("csg_arch", built.Objects["csg_arch"])
}

func TestEncodeGLBGoldenRoundTripRender(t *testing.T) {
	_, origBuilt, _ := buildCompositeTestScene(t)

	glbBytes, err := scenemodel.EncodeGLB(origBuilt, scenemodel.GLBExportOptions{})
	if err != nil {
		t.Fatalf("EncodeGLB: %v", err)
	}

	// Build a second scene placing the exported GLB as a model: object.
	roundTripFS := fstest.MapFS{
		"exported.glb": &fstest.MapFile{Data: glbBytes},
	}
	roundTripYAML := `
version: 4
name: RoundTrip
layers:
  - name: main
    objects:
      - id: exported
        model: exported.glb
`
	rtDoc, err := sceneformat.Parse([]byte(roundTripYAML))
	if err != nil {
		t.Fatalf("parse roundtrip scene: %v", err)
	}
	rtBuilt, err := scenemodel.Build(rtDoc, scene3d.NewNode("root"), scenemodel.NewAssets(roundTripFS))
	if err != nil {
		t.Fatalf("build roundtrip scene: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 3.4, Y: 2.8, Z: 5.2}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.6, Z: 0}, math3d.Vec3Up())

	renderWithCam := func(b *scenemodel.Built) *image.RGBA {
		sr := gpu.NewSoftwareRendererFromConfig(renderWidth, renderHeight, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, b, scenemodel.RendererOptions{Label: "glb_roundtrip"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() {
			if err := r.Close(); err != nil {
				t.Errorf("Renderer.Close: %v", err)
			}
		}()
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "glb_roundtrip",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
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
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}

	origImg := renderWithCam(origBuilt)
	rtImg := renderWithCam(rtBuilt)

	// Compare original and round-trip renders directly.
	diffPixels := 0
	for y := range renderHeight {
		for x := range renderWidth {
			a, b := origImg.RGBAAt(x, y), rtImg.RGBAAt(x, y)
			dr := absInt(int(a.R) - int(b.R))
			dg := absInt(int(a.G) - int(b.G))
			db := absInt(int(a.B) - int(b.B))
			da := absInt(int(a.A) - int(b.A))
			if max(dr, dg, db, da) > 2 {
				diffPixels++
			}
		}
	}
	if maxDiff := renderWidth * renderHeight / 200; diffPixels > maxDiff {
		t.Errorf("reloaded GLB render differs from original at %d pixels (limit %d)", diffPixels, maxDiff)
	}

	// Compare reloaded GLB render against committed golden image.
	assertReference(t, gametest.GoldenPath("", "encode_glb_roundtrip"), rtImg)
}

func TestEncodeGLBValidationErrors(t *testing.T) {
	if _, err := scenemodel.EncodeGLB(nil, scenemodel.GLBExportOptions{}); err == nil {
		t.Fatal("EncodeGLB(nil) succeeded, want error")
	}

	doc, err := sceneformat.Parse([]byte(`
version: 4
name: Minimal
layers:
  - name: main
    objects:
      - id: cube
        mesh: box
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cube := built.Objects["cube"]

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Invalid animation inputs.
	badAnims := []struct {
		name string
		anim scenemodel.GLBAnimation
	}{
		{
			name: "missing times",
			anim: scenemodel.GLBAnimation{
				Name:     "bad",
				Channels: []scenemodel.GLBChannel{{Node: cube, Path: scenemodel.GLBPathTranslation}},
			},
		},
		{
			name: "negative time",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{-0.1, 0.5},
				Channels: []scenemodel.GLBChannel{{
					Node:         cube,
					Path:         scenemodel.GLBPathTranslation,
					Translations: []math3d.Vec3{{}, {}},
				}},
			},
		},
		{
			name: "non-increasing times",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, 0.5, 0.5},
				Channels: []scenemodel.GLBChannel{{
					Node:         cube,
					Path:         scenemodel.GLBPathTranslation,
					Translations: []math3d.Vec3{{}, {}, {}},
				}},
			},
		},
		{
			name: "NaN time",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, nan},
				Channels: []scenemodel.GLBChannel{{
					Node:         cube,
					Path:         scenemodel.GLBPathTranslation,
					Translations: []math3d.Vec3{{}, {}},
				}},
			},
		},
		{
			name: "Inf translation",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{{
					Node:         cube,
					Path:         scenemodel.GLBPathTranslation,
					Translations: []math3d.Vec3{{}, {X: inf}},
				}},
			},
		},
		{
			name: "unknown node name",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{{
					NodeName:     "nonexistent",
					Path:         scenemodel.GLBPathTranslation,
					Translations: []math3d.Vec3{{}, {}},
				}},
			},
		},
		{
			name: "duplicate target channel",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{
					{Node: cube, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {}}},
					{Node: cube, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {}}},
				},
			},
		},
		{
			name: "mismatched value count",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{{
					Node:   cube,
					Path:   scenemodel.GLBPathScale,
					Scales: []math3d.Vec3{{X: 1, Y: 1, Z: 1}},
				}},
			},
		},
		{
			name: "zero-length rotation quaternion",
			anim: scenemodel.GLBAnimation{
				Name:  "bad",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{{
					Node:      cube,
					Path:      scenemodel.GLBPathRotation,
					Rotations: []math3d.Quat{{W: 1}, {}},
				}},
			},
		},
	}

	for _, tc := range badAnims {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{tc.anim}}); err == nil {
				t.Fatalf("EncodeGLB(%s) succeeded, want error", tc.name)
			}
		})
	}

	// NaN node transform rejected.
	origLocal := cube.Local
	cube.Local.Pos.X = nan
	if _, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{}); err == nil {
		t.Fatal("EncodeGLB with NaN node translation succeeded, want error")
	}
	cube.Local = origLocal
}

// TestEncodeGLBKeepsLayerTree checks that EncodeGLB, which wraps ExportGLB, keeps the layer, empty and hidden nodes ExportGLB leaves out under their layer and object names, and that both write the requested asset.generator (#4179).
func TestEncodeGLBKeepsLayerTree(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`
version: 4
name: Tree
layers:
  - name: main
    objects:
      - id: group
        x: 1
        children:
          - id: cube
            mesh: box
      - id: marker
        "y": 2
      - id: ghost
        visible: false
        mesh: box
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Generator: "tree-test"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := gltf.Load(encoded, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Asset.Generator != "tree-test" {
		t.Errorf("EncodeGLB asset.generator = %q, want tree-test", got.Asset.Generator)
	}
	if names := nodeNames(got); !slices.Equal(names, []string{"main", "group", "cube", "marker", "ghost"}) {
		t.Fatalf("EncodeGLB nodes = %v, want main, group, cube, marker, ghost", names)
	}
	if len(got.Scenes) != 1 || !slices.Equal(got.Scenes[0].Roots, []int{0}) {
		t.Fatalf("EncodeGLB scenes = %+v, want the main layer as the only root", got.Scenes)
	}
	assertChildOf(t, got, "group", "main")
	assertChildOf(t, got, "cube", "group")
	assertChildOf(t, got, "marker", "main")
	assertChildOf(t, got, "ghost", "main")

	exported, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{Generator: "tree-test"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exported.Asset.Generator != "tree-test" {
		t.Errorf("ExportGLB asset.generator = %q, want tree-test", exported.Asset.Generator)
	}
	if names := nodeNames(exported); !slices.Equal(names, []string{"group", "cube"}) {
		t.Fatalf("ExportGLB nodes = %v, want group, cube", names)
	}
}

// validateGLBSpec performs Khronos glTF 2.0 structural checks on raw GLB bytes.
func validateGLBSpec(t *testing.T, data []byte) {
	t.Helper()
	if len(data) < 20 {
		t.Fatalf("GLB too short: %d bytes", len(data))
	}
	magic := binary.LittleEndian.Uint32(data[0:4])
	ver := binary.LittleEndian.Uint32(data[4:8])
	total := binary.LittleEndian.Uint32(data[8:12])
	if magic != 0x46546C67 || ver != 2 || int(total) != len(data) {
		t.Fatalf("invalid GLB header: magic=0x%x ver=%d total=%d len=%d", magic, ver, total, len(data))
	}
	if len(data)%4 != 0 {
		t.Fatalf("GLB length %d not 4-byte aligned", len(data))
	}
	jsonLen := int(binary.LittleEndian.Uint32(data[12:16]))
	jsonType := binary.LittleEndian.Uint32(data[16:20])
	if jsonType != 0x4E4F534A || jsonLen%4 != 0 || 20+jsonLen > len(data) {
		t.Fatalf("invalid JSON chunk: type=0x%x len=%d", jsonType, jsonLen)
	}
	jsonChunk := data[20 : 20+jsonLen]

	var binLen int
	if 20+jsonLen < len(data) {
		off := 20 + jsonLen
		if off+8 > len(data) {
			t.Fatal("truncated BIN chunk header")
		}
		binLen = int(binary.LittleEndian.Uint32(data[off : off+4]))
		binType := binary.LittleEndian.Uint32(data[off+4 : off+8])
		if binType != 0x004E4942 || binLen%4 != 0 || off+8+binLen != len(data) {
			t.Fatalf("invalid BIN chunk: type=0x%x len=%d", binType, binLen)
		}
	}

	var doc map[string]any
	if err := json.Unmarshal(jsonChunk, &doc); err != nil {
		t.Fatalf("JSON chunk invalid: %v", err)
	}

	// Verify bufferViews fit in buffer and animation bufferViews omit target.
	bvs, _ := doc["bufferViews"].([]any)
	accs, _ := doc["accessors"].([]any)
	for i, raw := range bvs {
		bv := raw.(map[string]any)
		off := int(bv["byteOffset"].(float64))
		blen := int(bv["byteLength"].(float64))
		if off%4 != 0 {
			t.Errorf("bufferView %d byteOffset %d not 4-byte aligned", i, off)
		}
		if off < 0 || blen < 0 || off+blen > binLen {
			t.Errorf("bufferView %d [%d..%d] exceeds BIN chunk %d", i, off, off+blen, binLen)
		}
	}

	// Verify alphaCutoff only appears with alphaMode == "MASK".
	if mats, ok := doc["materials"].([]any); ok {
		for i, raw := range mats {
			m := raw.(map[string]any)
			if _, hasCutoff := m["alphaCutoff"]; hasCutoff && m["alphaMode"] != "MASK" {
				t.Errorf("material %d has alphaCutoff with alphaMode=%v", i, m["alphaMode"])
			}
		}
	}

	// Verify POSITION accessors have min/max.
	if meshes, ok := doc["meshes"].([]any); ok {
		for mi, rawM := range meshes {
			m := rawM.(map[string]any)
			for pi, rawP := range m["primitives"].([]any) {
				p := rawP.(map[string]any)
				attrs := p["attributes"].(map[string]any)
				posIdx := int(attrs["POSITION"].(float64))
				acc := accs[posIdx].(map[string]any)
				if acc["min"] == nil || acc["max"] == nil {
					t.Errorf("mesh %d prim %d POSITION accessor %d missing min/max", mi, pi, posIdx)
				}
			}
		}
	}

	// Verify animation sampler input/output bufferViews omit target and inputs have min/max.
	if anims, ok := doc["animations"].([]any); ok {
		for ai, rawA := range anims {
			a := rawA.(map[string]any)
			samplers := a["samplers"].([]any)
			for si, rawS := range samplers {
				s := rawS.(map[string]any)
				inIdx := int(s["input"].(float64))
				outIdx := int(s["output"].(float64))
				inAcc := accs[inIdx].(map[string]any)
				outAcc := accs[outIdx].(map[string]any)
				if inAcc["min"] == nil || inAcc["max"] == nil {
					t.Errorf("animation %d sampler %d input accessor %d missing min/max", ai, si, inIdx)
				}
				inBV := bvs[int(inAcc["bufferView"].(float64))].(map[string]any)
				outBV := bvs[int(outAcc["bufferView"].(float64))].(map[string]any)
				if _, hasTarget := inBV["target"]; hasTarget {
					t.Errorf("animation %d sampler %d input bufferView must omit target", ai, si)
				}
				if _, hasTarget := outBV["target"]; hasTarget {
					t.Errorf("animation %d sampler %d output bufferView must omit target", ai, si)
				}
			}
		}
	}
}

func nodeNames(doc *gltf.Document) []string {
	out := make([]string, len(doc.Nodes))
	for i := range doc.Nodes {
		out[i] = doc.Nodes[i].Name
	}
	return out
}

func assertChildOf(t *testing.T, doc *gltf.Document, childName, parentName string) {
	t.Helper()
	childIdx, parentIdx := -1, -1
	for i := range doc.Nodes {
		if doc.Nodes[i].Name == childName {
			childIdx = i
		}
		if doc.Nodes[i].Name == parentName {
			parentIdx = i
		}
	}
	if childIdx < 0 || parentIdx < 0 {
		t.Fatalf("missing node for hierarchy check (%q -> %q)", parentName, childName)
	}
	if doc.Nodes[childIdx].Parent != parentIdx {
		t.Errorf("node %q parent = %d, want %d (%q)", childName, doc.Nodes[childIdx].Parent, parentIdx, parentName)
	}
}

func assertTransformNear(t *testing.T, label string, got, want math3d.Transform, tol float64) {
	t.Helper()
	assertVec3Near(t, label+".pos", got.Pos, want.Pos, tol)
	assertVec3Near(t, label+".scale", got.Scale, want.Scale, tol)
	ga := got.Rot.Norm()
	wb := want.Rot.Norm()
	if ga.Dot(wb) < 0 {
		wb = math3d.Quat{X: -wb.X, Y: -wb.Y, Z: -wb.Z, W: -wb.W}
	}
	if !(math.Abs(float64(ga.X-wb.X)) <= tol) || !(math.Abs(float64(ga.Y-wb.Y)) <= tol) || !(math.Abs(float64(ga.Z-wb.Z)) <= tol) || !(math.Abs(float64(ga.W-wb.W)) <= tol) {
		t.Errorf("%s.rot = %+v, want %+v (tol %g)", label, ga, wb, tol)
	}
}

func assertVec3Near(t *testing.T, label string, got, want math3d.Vec3, tol float64) {
	t.Helper()
	if !(math.Abs(float64(got.X-want.X)) <= tol) || !(math.Abs(float64(got.Y-want.Y)) <= tol) || !(math.Abs(float64(got.Z-want.Z)) <= tol) {
		t.Errorf("%s = %+v, want %+v (tol %g)", label, got, want, tol)
	}
}

func assertVec4Near(t *testing.T, label string, got, want math3d.Vec4, tol float64) {
	t.Helper()
	if !(math.Abs(float64(got.X-want.X)) <= tol) || !(math.Abs(float64(got.Y-want.Y)) <= tol) || !(math.Abs(float64(got.Z-want.Z)) <= tol) || !(math.Abs(float64(got.W-want.W)) <= tol) {
		t.Errorf("%s = %+v, want %+v (tol %g)", label, got, want, tol)
	}
}
