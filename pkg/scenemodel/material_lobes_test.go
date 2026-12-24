package scenemodel_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMaterialFromFileAndGLTFCarrySheenAndSubsurface(t *testing.T) {
	strength, rough := float32(0.5), float32(0.4)
	m := scenemodel.MaterialFromFile(&resource.Material{
		Sheen:      &resource.SheenSettings{Color: "#ffffff", Strength: &strength, Roughness: &rough},
		Subsurface: &resource.SubsurfaceSettings{Amount: 0.2, Color: "#ff0000", Radius: 0.03},
	})
	if m.Sheen != (render3d.SheenFeature{Color: [3]float32{0.5, 0.5, 0.5}, Roughness: 0.4}) {
		t.Errorf("Sheen = %+v, want white times 0.5 at roughness 0.4", m.Sheen)
	}
	if m.Subsurface != (render3d.SubsurfaceFeature{Amount: 0.2, Color: [3]float32{1, 0, 0}, Radius: 0.03}) {
		t.Errorf("Subsurface = %+v, want {0.2 [1 0 0] 0.03}", m.Subsurface)
	}
	if !m.HasFeatures() {
		t.Error("a material with sheen and subsurface reports no features")
	}
	defaults := scenemodel.MaterialFromFile(&resource.Material{Sheen: &resource.SheenSettings{}, Subsurface: &resource.SubsurfaceSettings{Amount: 0.5}})
	if defaults.Sheen != (render3d.SheenFeature{Color: [3]float32{1, 1, 1}, Roughness: resource.DefaultSheenRoughness}) || defaults.Subsurface.Color != [3]float32{1, 1, 1} {
		t.Errorf("defaults = sheen %+v, subsurface %+v", defaults.Sheen, defaults.Subsurface)
	}
	if plain := scenemodel.MaterialFromFile(&resource.Material{}); plain.HasFeatures() {
		t.Error("a plain material reports features")
	}

	// KHR_materials_sheen becomes Sheen, KHR_materials_diffuse_transmission Subsurface, and KHR_materials_volume with thickness gives its Radius.
	for _, tc := range []struct {
		name   string
		volume *gltf.Volume
		radius float32
	}{
		{"thin", nil, 0},
		{"zero thickness", &gltf.Volume{AttenuationDistance: 0.02}, 0},
		{"attenuated", &gltf.Volume{ThicknessFactor: 0.1, AttenuationDistance: 0.02}, 0.02},
		{"unattenuated", &gltf.Volume{ThicknessFactor: 0.1, AttenuationDistance: float32(math.Inf(1))}, 0.1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gltf.Load(crateGLB(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			for i := range doc.Materials {
				doc.Materials[i].Sheen = &gltf.Sheen{ColorFactor: math3d.Vec3{X: 0.05, Y: 0.17, Z: 0.5}, RoughnessFactor: 0.6}
				doc.Materials[i].DiffuseTransmission = &gltf.DiffuseTransmission{Factor: 0.3, ColorFactor: math3d.Vec3{X: 1, Y: 0.5, Z: 0.25}}
				doc.Materials[i].Volume = tc.volume
			}
			b, err := scenemodel.Build(&sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "crate", Model: "models/crate.glb"}}}},
			}, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}})
			if err != nil {
				t.Fatal(err)
			}
			want := render3d.SubsurfaceFeature{Amount: 0.3, Color: [3]float32{1, 0.5, 0.25}, Radius: tc.radius}
			for _, d := range b.Drawables {
				for _, p := range d.Parts {
					if p.Material.Subsurface != want {
						t.Errorf("Subsurface = %+v, want %+v", p.Material.Subsurface, want)
					}
					if p.Material.Sheen != (render3d.SheenFeature{Color: [3]float32{0.05, 0.17, 0.5}, Roughness: 0.6}) {
						t.Errorf("Sheen = %+v, want {0.05 0.17 0.5} at 0.6", p.Material.Sheen)
					}
				}
			}
		})
	}
}

// renderLobesSoftware draws built from cam under rig on the software GPU.
func renderLobesSoftware(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, rig render3d.LightRig, w, h int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	return renderLobes(t, sr.Device(), func() (*image.RGBA, error) {
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			return nil, err
		}
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out, nil
	}, built, cam, rig, w, h)
}

// renderLobes draws built from cam under rig on dev and returns the image finish reads back once the work is done.
func renderLobes(t *testing.T, dev *gpu.Device, finish func() (*image.RGBA, error), built *scenemodel.Built, cam *scene3d.Camera, rig render3d.LightRig, w, h int) *image.RGBA {
	t.Helper()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "lobes", DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(float32(w), float32(h))
	if _, err := r.Prepare(cam, rig); err != nil {
		t.Fatal(err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	img, err := finish()
	if err != nil {
		t.Fatalf("renderer: %v", err)
	}
	return img
}

func buildLobeSphere(t *testing.T, material string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(`version: 4
name: Lobes
environment:
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: sphere
        mesh: sphere
        material: materials/m.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\n" + material)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// pixelsDiffering counts pixels whose largest channel difference between a and b exceeds tol.
func pixelsDiffering(a, b *image.RGBA, tol int) int {
	n := 0
	for i := 0; i+3 < len(a.Pix) && i+3 < len(b.Pix); i += 4 {
		for c := range 3 {
			if d := int(a.Pix[i+c]) - int(b.Pix[i+c]); d > tol || -d > tol {
				n++
				break
			}
		}
	}
	return n
}

// lobeSphereCurvature is how far the unit normal of buildLobeSphere's sphere, of radius 0.5, turns per scene unit: the curvature the feature shader takes from screen-space derivatives on every device that has them, the software one included, and the PBRMaterial.Curvature its CPU references take.
const lobeSphereCurvature = 2

// checkLobeGolden renders the lobe material and the same material without it on the GPU view (full and NoGPUCompute) and the software renderer, checks the lobe changes the picture visibly on each, matches the CPU reference at the given surface normals, and compares the GPU view's image with the golden.
func checkLobeGolden(t *testing.T, golden, plainMat, lobeMat string, rig render3d.LightRig, normals []math3d.Vec3) {
	t.Helper()
	const w, h = 96, 72
	plain := buildLobeSphere(t, plainMat)
	lobed := buildLobeSphere(t, lobeMat)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	mat := lobed.Drawables[0].Parts[0].Material
	cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, Sheen: mat.Sheen, Subsurface: mat.Subsurface, Curvature: lobeSphereCurvature}

	sw := renderLobesSoftware(t, lobed, cam, rig, w, h)
	if n := pixelsDiffering(sw, renderLobesSoftware(t, plain, cam, rig, w, h), 6); n < 60 {
		t.Errorf("software renderer: %d pixels differ by more than 6 from the material without the lobe, want at least 60", n)
	}
	var fullImg *image.RGBA
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{{"full", nil}, {"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}}} {
		t.Run(prof.name, func(t *testing.T) {
			img := renderFeatureApp(t, lobed, cam, &rig, w, h, prof.opts...)
			if fullImg == nil {
				fullImg = img
			} else if d := featureMaxPixelDiff(fullImg, img); d > 1 {
				t.Errorf("full vs NoGPUCompute max channel diff = %d, want <= 1", d)
			}
			if n := pixelsDiffering(img, renderFeatureApp(t, plain, cam, &rig, w, h, prof.opts...), 6); n < 60 {
				t.Errorf("%d pixels differ by more than 6 from the material without the lobe, want at least 60", n)
			}
			for _, n := range normals {
				p := n.Scale(0.5)
				px, py := projectToPixel(cam, p, w, h)
				v := cam.Pos.Sub(p).Norm()
				want := render3d.ShadePoint(p, n, v, cpuMat, rig)
				checkChannelClose(t, fmt.Sprintf("normal %.2f", n), img.RGBAAt(px, py), want, 6)
			}
			assertReference(t, gametest.GoldenPath("", golden), img)
		})
	}
}

func TestMaterialSheenGoldenAndCPUParity(t *testing.T) {
	const base = "baseColor: '#2a2f4a'\nroughness: 0.8\n"
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 0.5, Y: -0.4, Z: -0.7681146}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2},
			{Direction: math3d.Vec3{X: 0.6, Y: -0.3, Z: 0.7416198}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.95, Z: 0.9}, Intensity: 3},
		},
	}
	checkLobeGolden(t, "material_sheen", base, base+"sheen:\n  color: '#ffe8d0'\n  strength: 0.9\n  roughness: 0.5\n", rig, []math3d.Vec3{
		{Z: 1},
		math3d.Vec3{X: -0.45, Y: 0.3, Z: 0.84}.Norm(),
	})
}

func TestMaterialSubsurfaceGoldenAndCPUParity(t *testing.T) {
	const base = "baseColor: '#e8cbb4'\nroughness: 0.6\n"
	// The key light grazes the sphere from the side, so the terminator crosses the middle of the view, where the wrap shows.
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.03},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 1, Y: -0.2, Z: -0.15}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 3},
		},
	}
	checkLobeGolden(t, "material_subsurface", base, base+"subsurface:\n  amount: 0.6\n  color: '#ff5a3c'\n  radius: 0.05\n", rig, []math3d.Vec3{
		{Z: 1},
		math3d.Vec3{X: 0.3, Y: 0.1, Z: 0.95}.Norm(),
	})
}

// TestSolidSubsurfaceSphereTerminatorAgreesAcrossDevices renders a solid subsurface sphere of radius 0.5, whose curvature is 2, under a directional light grazing it from the side, on the software device, the hardware device (where there is one) and lightbake.RenderCamera, and checks each against render3d.ShadePoint with that Curvature: a subsurface radius of 1 wraps by the full width and one of 0.02 by almost nothing. The pixels lie just before the terminator on all three and just past it on the rasterizers; RenderCamera's shadow rays toward a light below the surface meet the sphere itself. ShadePoint with UnknownCurvature, the fixed wrap of 0.5, misses the probe pixel of each radius on every device that sees it.
func TestSolidSubsurfaceSphereTerminatorAgreesAcrossDevices(t *testing.T) {
	const w, h, tol = 96, 72, 6
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	build := func(t *testing.T, radius float32) *scenemodel.Built {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  iblIntensity: 0
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: key
        rotY: -1.42
        light: {kind: directional, intensity: 3}
      - id: sphere
        mesh: sphere
        material: materials/m.material.yaml
`))
		if err != nil {
			t.Fatal(err)
		}
		material := fmt.Sprintf("type: material\nversion: 1\nbaseColor: '#e8cbb4'\nroughness: 0.6\nsubsurface:\n  amount: 0.6\n  color: '#ff5a3c'\n  radius: %g\n", radius)
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"materials/m.material.yaml": {Data: []byte(material)}}))
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	rig, _ := build(t, 1).SceneLights()
	if len(rig.Directional) != 1 {
		t.Fatalf("scene lights = %+v, want one directional light", rig)
	}
	toLight := rig.Directional[0].Direction.Scale(-1).Norm()
	if !(math.Abs(float64(toLight.Z)) <= 0.5) {
		t.Fatalf("light arrives from %v, want it grazing the sphere from the side", toLight)
	}
	// facing returns the sphere normal at n·l = ndotl that faces the camera most.
	facing := func(ndotl float32) math3d.Vec3 {
		z := math3d.Vec3{Z: 1}
		u := z.Sub(toLight.Scale(z.Dot(toLight))).Norm()
		return toLight.Scale(ndotl).Add(u.Scale(float32(math.Sqrt(float64(1 - ndotl*ndotl)))))
	}
	lit, past := facing(0.15), facing(-0.15)

	type device struct {
		name   string
		render func(t *testing.T, built *scenemodel.Built) func(x, y int) color.RGBA
		past   bool
	}
	raster := func(dev *gpu.Device, finish func() (*image.RGBA, error)) func(t *testing.T, built *scenemodel.Built) func(x, y int) color.RGBA {
		return func(t *testing.T, built *scenemodel.Built) func(x, y int) color.RGBA {
			return renderLobes(t, dev, finish, built, cam, rig, w, h).RGBAAt
		}
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	devices := []device{{"software", raster(sr.Device(), func() (*image.RGBA, error) {
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			return nil, err
		}
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out, nil
	}), true}}
	if hr, err := gpu.NewHardwareRenderer(w, h, gpu.FormatDepth24Plus); err != nil {
		t.Logf("no hardware GPU device: %v", err)
	} else {
		t.Cleanup(hr.Close)
		devices = append(devices, device{"hardware", raster(hr.Device(), func() (*image.RGBA, error) {
			hr.WaitIdle()
			if err := hr.LastError(); err != nil {
				return nil, err
			}
			return hr.Image()
		}), true})
	}
	devices = append(devices, device{"RenderCamera", func(t *testing.T, built *scenemodel.Built) func(x, y int) color.RGBA {
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true})
		if err != nil {
			t.Fatalf("RenderCamera: %v", err)
		}
		return func(x, y int) color.RGBA {
			c := img.At(x, y)
			return color.RGBA{R: linearToU8(c.X), G: linearToU8(c.Y), B: linearToU8(c.Z), A: 255}
		}
	}, false})

	for _, tc := range []struct {
		radius, wrap float32
		probe        math3d.Vec3 // where the fixed wrap is visibly wrong for this radius
	}{{1, 1, past}, {0.02, 0.04, lit}} {
		built := build(t, tc.radius)
		mat := built.Drawables[0].Parts[0].Material
		cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, Subsurface: mat.Subsurface, Curvature: lobeSphereCurvature}
		if got := render3d.SubsurfaceWrap(tc.radius, lobeSphereCurvature); !(math.Abs(float64(got-tc.wrap)) <= 1e-6) {
			t.Fatalf("SubsurfaceWrap(%v, %v) = %v, want %v", tc.radius, lobeSphereCurvature, got, tc.wrap)
		}
		fixedMat := cpuMat
		fixedMat.Curvature = render3d.UnknownCurvature
		for _, d := range devices {
			t.Run(fmt.Sprintf("%s/radius %v", d.name, tc.radius), func(t *testing.T) {
				at := d.render(t, built)
				for _, n := range []math3d.Vec3{lit, past} {
					if n == past && !d.past {
						continue
					}
					p := n.Scale(0.5)
					v := cam.Pos.Sub(p).Norm()
					px, py := projectToPixel(cam, p, w, h)
					got := at(px, py)
					checkChannelClose(t, fmt.Sprintf("n.l %.2f", n.Dot(toLight)), got, render3d.ShadePoint(p, n, v, cpuMat, rig), tol)
					if n != tc.probe {
						continue
					}
					fixed := render3d.ShadePoint(p, n, v, fixedMat, rig)
					if dr := int(got.R) - int(linearToU8(fixed.X)); dr <= tol && dr >= -tol {
						t.Errorf("n.l %.2f: red %d is within %d of the fixed wrap's %d, so the pixel does not tell the wraps apart", n.Dot(toLight), got.R, tol, linearToU8(fixed.X))
					}
				}
			})
		}
	}
}

// TestMaterialLobesUnderAreaLightAndIBL draws sheen, solid and thin subsurface spheres lit by one area light, in front of them or behind them, and checks the GPU view (full and NoGPUCompute) against render3d.ShadeClusteredPoint, and that under image-based light alone each lobe changes the sphere from the same material without it.
func TestMaterialLobesUnderAreaLightAndIBL(t *testing.T) {
	const w, h = 96, 72
	const base = "baseColor: '#c8a890'\nroughness: 0.6\n"
	lobes := map[string]string{
		"sheen": "sheen: {color: '#ffd0e0', strength: 0.9, roughness: 0.4}\n",
		"solid": "subsurface: {amount: 0.6, color: '#ff5a3c', radius: 0.05}\n",
		"thin":  "subsurface: {amount: 0.6, color: '#ff5a3c'}\n",
	}
	build := func(t *testing.T, env, light, material string) *scenemodel.Built {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(`version: 4
environment:
` + env + `layers:
  - name: world
    objects:
      - id: sphere
        mesh: sphere
        material: materials/m.material.yaml
` + light))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
			"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\n" + material)},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	const noIBL = "  iblIntensity: 0\n  tonemapping: none\n"
	front := "      - id: panel\n        x: 0.6\n        posZ: 1.6\n        light: {kind: area, color: '#ffffff', intensity: 6, range: 8, size: [0.8, 0.6]}\n"
	behind := "      - id: panel\n        x: 0.3\n        posZ: -1.6\n        rotY: 3.14159265\n        light: {kind: area, color: '#ffffff', intensity: 6, range: 8, size: [0.8, 0.6]}\n"
	normals := []math3d.Vec3{{Z: 1}, math3d.Vec3{X: 0.4, Y: 0.2, Z: 0.89}.Norm(), math3d.Vec3{X: -0.5, Y: -0.1, Z: 0.86}.Norm()}
	for _, tc := range []struct{ name, lobe, light string }{
		{"sheen", "sheen", front},
		{"solid", "solid", front},
		{"thin front", "thin", front},
		{"thin behind", "thin", behind},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := build(t, noIBL, tc.light, base+lobes[tc.lobe])
			rig, local := built.SceneLights()
			if len(local) != 1 || local[0].Kind != render3d.ClusterLightArea {
				t.Fatalf("scene lights = %+v, want one area light", local)
			}
			m := built.Drawables[0].Parts[0].Material
			cpuMat := render3d.PBRMaterial{BaseColor: m.BaseColor.XYZ(), Metallic: m.Metallic, Roughness: m.Roughness, Sheen: m.Sheen, Subsurface: m.Subsurface, Curvature: lobeSphereCurvature}
			var lit bool
			for _, prof := range []struct {
				name string
				opts []nsgotest.Option
			}{{"full", nil}, {"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}}} {
				t.Run(prof.name, func(t *testing.T) {
					img := renderFeatureApp(t, built, cam, nil, w, h, prof.opts...)
					for _, n := range normals {
						p := n.Scale(0.5)
						v := cam.Pos.Sub(p).Norm()
						want := render3d.ShadeClusteredPoint(p, n, v, cpuMat, rig, local)
						lit = lit || want.X > 0.02
						px, py := projectToPixel(cam, p, w, h)
						checkChannelClose(t, fmt.Sprintf("normal %.2f", n), img.RGBAAt(px, py), want, 6)
					}
				})
			}
			if !lit {
				t.Fatal("the area light leaves the sampled points dark")
			}
		})
	}
	ibl := "  sky: {kind: gradient, zenith: '#80a0ff', horizon: '#ffffff', ground: '#ff8040'}\n  iblIntensity: 1\n  ambientIntensity: 0\n  tonemapping: none\n"
	plain := renderFeatureApp(t, build(t, ibl, "", base+"rim: {amount: 0.001}\n"), cam, &render3d.LightRig{}, w, h)
	for name, lobe := range lobes {
		if n := pixelsDiffering(renderFeatureApp(t, build(t, ibl, "", base+"rim: {amount: 0.001}\n"+lobe), cam, &render3d.LightRig{}, w, h), plain, 6); n < 60 {
			t.Errorf("%s under image-based light: %d pixels differ by more than 6 from the material without it, want at least 60", name, n)
		}
	}
}
