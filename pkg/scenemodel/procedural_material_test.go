package scenemodel_test

import (
	"errors"
	"image"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestProceduralMaterialSetsTheBaseColorTexture(t *testing.T) {
	fsys := fstest.MapFS{
		// floor and tiles describe the same checker, one with its defaults spelled out and its colors in another notation.
		"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nprocedural:\n  kind: checker\n  colors: ['#d8d8d8', '#3a3a3a']\n")},
		"materials/tiles.material.yaml": {Data: []byte("type: material\nversion: 1\nprocedural:\n  kind: checker\n  size: 256\n  scale: 8\n  colors: ['rgb(216, 216, 216)', '#3a3a3aff']\n")},
		"materials/pixel.material.yaml": {Data: []byte("type: material\nversion: 1\nfilter: nearest\nrepeat: false\nprocedural:\n  kind: noise\n  size: 32\n  seed: 42\n  colors: ['#f2efe9', '#9a9590', '#4a4744']\n")},
	}
	doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{
		{ID: "floor", Mesh: "plane", Material: "materials/floor.material.yaml"},
		{ID: "tiles", Mesh: "box", Material: "materials/tiles.material.yaml"},
		{ID: "ball", Mesh: "sphere", Material: "materials/pixel.material.yaml"},
	}}}}

	// No ImageResolver is needed: nothing is read from disk.
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), materialsOnly{resource.NewLibrary(fsys)})
	if err != nil {
		t.Fatal(err)
	}
	floor := built.Drawables[0].Parts[0].Material.BaseColorTexture
	if floor == nil || floor.Image == nil || floor.Image.Bounds().Dx() != 256 || !floor.Mipmaps || floor.Sampler.AddressU != gpu.AddressRepeat {
		t.Fatalf("floor texture = %+v, want a 256 pixel checker with linear repeat mipmapped sampling", floor)
	}
	if tiles := built.Drawables[1].Parts[0].Material.BaseColorTexture; tiles != floor {
		t.Errorf("tiles texture = %p, want the floor's %p: the specs are the same", tiles, floor)
	}
	pixel := built.Drawables[2].Parts[0].Material.BaseColorTexture
	if pixel == nil || pixel.Image.Bounds().Dx() != 32 || pixel.Mipmaps || pixel.Sampler.MagFilter != gpu.FilterNearest || pixel.Sampler.AddressU != gpu.AddressClampToEdge {
		t.Fatalf("noise texture = %+v, want a 32 pixel image with nearest clamped sampling and no mipmaps", pixel)
	}

	// Builds that share Assets share the generated texture.
	assets := scenemodel.NewAssets(fsys)
	first, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatal(err)
	}
	second, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatal(err)
	}
	a, b := first.Drawables[0].Parts[0].Material.BaseColorTexture, second.Drawables[1].Parts[0].Material.BaseColorTexture
	if a == nil || a != b {
		t.Errorf("textures across builds = %p and %p, want one shared texture", a, b)
	}
}

type staticMaterialResolver struct{ mat *resource.Material }

func (staticMaterialResolver) Model(string) (*gltf.Document, error) {
	return nil, errors.New("no models")
}
func (r staticMaterialResolver) Material(string) (*resource.Material, error) { return r.mat, nil }

func TestProceduralMaterialRejectsCombinedTexture(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{
		{ID: "floor", Mesh: "plane", Material: "materials/bad.material.yaml"},
	}}}}
	mat := &resource.Material{
		Texture:    "textures/floor.png",
		Procedural: &resource.ProceduralTexture{Kind: "checker", Colors: []string{"#fff", "#000"}},
	}
	if _, err := scenemodel.Build(doc, scene3d.NewNode("root"), staticMaterialResolver{mat: mat}); err == nil {
		t.Fatal("Build accepted a material with both Texture and Procedural set")
	}
}

func renderProceduralScene(t *testing.T, label string, built *scenemodel.Built, cam *scene3d.Camera) *image.RGBA {
	t.Helper()
	const w, h = 96, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: label})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.3, Y: -0.9, Z: -0.3},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.5,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x101820)}},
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

func TestProceduralMaterialRendersCheckerNoiseAndGradient(t *testing.T) {
	// 1. Repro scene: checker floor and noise sphere.
	fsys := fstest.MapFS{
		"materials/floor.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Floor\nroughness: 0.9\nprocedural:\n  kind: checker\n  size: 64\n  scale: 4\n  colors: ['#f0f0f0', '#202020']\n")},
		"materials/marble.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Marble\nroughness: 0.5\nprocedural:\n  kind: noise\n  size: 64\n  seed: 42\n  scale: 4\n  colors: ['#f2efe9', '#9a9590', '#2a2724']\n")},
		"materials/backdrop.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Backdrop\nunlit: true\nprocedural:\n  kind: gradient\n  size: 64\n  direction: horizontal\n  colors: ['#ff0000', '#0000ff']\n")},
	}
	reproDoc, err := sceneformat.Parse([]byte(`version: 2
name: Checker
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/floor.material.yaml
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/marble.material.yaml
`))
	if err != nil {
		t.Fatalf("Parse repro: %v", err)
	}
	reproBuilt, err := scenemodel.Build(reproDoc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build repro: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 4.0}, math3d.DegToRad(45), 96.0/64.0, 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.3, Z: 0}, math3d.Vec3Up())
	reproImg := renderProceduralScene(t, "procedural_repro", reproBuilt, cam)
	// Sample the foreground checker floor row (y=56) and verify bright and dark cells both appear.
	var minLum, maxLum uint8 = 255, 0
	for x := 12; x < 84; x++ {
		c := reproImg.RGBAAt(x, 56)
		if c.R < minLum {
			minLum = c.R
		}
		if c.R > maxLum {
			maxLum = c.R
		}
	}
	if maxLum-minLum < 80 {
		t.Errorf("checker floor row luminance spread = %d..%d, want distinct light and dark checker cells", minLum, maxLum)
	}

	// 2. Gradient backdrop plane (unlit horizontal red -> blue).
	gradDoc, err := sceneformat.Parse([]byte(`version: 2
name: Gradient
layers:
  - name: level
    objects:
      - id: backdrop
        scaleX: 4
        scaleZ: 4
        mesh: plane
        material: materials/backdrop.material.yaml
`))
	if err != nil {
		t.Fatalf("Parse gradient: %v", err)
	}
	gradBuilt, err := scenemodel.Build(gradDoc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build gradient: %v", err)
	}
	topCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3.5, Z: 0.001}, math3d.DegToRad(45), 96.0/64.0, 0.1, 20)
	topCam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	gradImg := renderProceduralScene(t, "procedural_gradient", gradBuilt, topCam)
	left := gradImg.RGBAAt(24, 32)
	mid := gradImg.RGBAAt(48, 32)
	right := gradImg.RGBAAt(72, 32)
	if left.R <= left.B+80 {
		t.Errorf("gradient left pixel = %v, want red-dominant", left)
	}
	if right.B <= right.R+80 {
		t.Errorf("gradient right pixel = %v, want blue-dominant", right)
	}
	if mid.R < 100 || mid.B < 100 {
		t.Errorf("gradient center pixel = %v, want blended red and blue", mid)
	}
}
