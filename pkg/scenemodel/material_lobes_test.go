package scenemodel_test

import (
	"fmt"
	"image"
	"math"
	"testing"
	"testing/fstest"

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

// lobeSphereCurvature is how far the unit normal of buildLobeSphere's sphere, of radius 0.5, turns per scene unit: the curvature the feature shader takes from screen-space derivatives on every device that has them, the software one included.
const lobeSphereCurvature = 2

// curvedSubsurface moves want, a CPU reference that wraps a solid subsurface by the fixed width render3d.ShadePoint and ShadeClusteredPoint use where the curvature is unknown, to the wrap at curvature. shade is the reference under the one light whose n·l is ndotl, without ambient light; the subsurface term is the part of it the subsurface tint adds, linear in the wrap's term, so it is rescaled from the fixed wrap's term to the curved one's.
func curvedSubsurface(want math3d.Vec3, mat render3d.PBRMaterial, ndotl, curvature float32, shade func(render3d.PBRMaterial) math3d.Vec3) math3d.Vec3 {
	if mat.Subsurface.Amount <= 0 || mat.Subsurface.Radius <= 0 {
		return want
	}
	term := func(wrap float32) float32 { return max(ndotl+wrap, 0) / ((1 + wrap) * (1 + wrap)) }
	fixed := term(render3d.SubsurfaceWrap(mat.Subsurface.Radius, -1))
	if fixed <= 0 {
		return want
	}
	untinted := mat
	untinted.Subsurface.Color = [3]float32{}
	ss := shade(mat).Sub(shade(untinted))
	return want.Add(ss.Scale(term(render3d.SubsurfaceWrap(mat.Subsurface.Radius, curvature))/fixed - 1))
}

// checkLobeGolden renders the lobe material and the same material without it on the GPU view (full and NoGPUCompute) and the software renderer, checks the lobe changes the picture visibly on each, matches the CPU reference at the given surface normals, and compares the GPU view's image with the golden.
func checkLobeGolden(t *testing.T, golden, plainMat, lobeMat string, rig render3d.LightRig, normals []math3d.Vec3) {
	t.Helper()
	const w, h = 96, 72
	plain := buildLobeSphere(t, plainMat)
	lobed := buildLobeSphere(t, lobeMat)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	mat := lobed.Drawables[0].Parts[0].Material
	cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, Sheen: mat.Sheen, Subsurface: mat.Subsurface}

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
				if len(rig.Directional) == 1 {
					direct := render3d.LightRig{Directional: rig.Directional}
					want = curvedSubsurface(want, cpuMat, -n.Dot(rig.Directional[0].Direction), lobeSphereCurvature, func(m render3d.PBRMaterial) math3d.Vec3 {
						return render3d.ShadePoint(p, n, v, m, direct)
					})
				}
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

// TestSolidSubsurfaceWrapsByCurvatureOnHardware renders a solid subsurface sphere of radius 0.5 on the hardware device, whose screen-space derivatives give the feature shader the sphere's curvature of about 2: a subsurface radius of 1 wraps the grazing key light by the full width of 1 and one of 0.02 by almost nothing, and a pixel just past the terminator matches render3d.ShadePoint with the wrap render3d.SubsurfaceWrap gives.
func TestSolidSubsurfaceWrapsByCurvatureOnHardware(t *testing.T) {
	const w, h = 96, 72
	hr, err := gpu.NewHardwareRenderer(w, h, gpu.FormatDepth24Plus)
	if err != nil {
		t.Skipf("no hardware GPU device: %v", err)
	}
	t.Cleanup(hr.Close)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	key := math3d.Vec3{X: 1, Y: -0.2, Z: -0.15}.Norm()
	rig := render3d.LightRig{
		Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.03},
		Directional: []render3d.DirectionalLight{{Direction: key, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 3}},
	}
	const base = "baseColor: '#e8cbb4'\nroughness: 0.6\nsubsurface:\n  amount: 0.6\n  color: '#ff5a3c'\n"
	n := math3d.Vec3{X: 0.3, Y: 0.1, Z: 0.95}.Norm()
	ndotl := -n.Dot(key)
	if ndotl >= 0 || ndotl < -0.3 {
		t.Fatalf("n.l = %v, want just past the terminator", ndotl)
	}
	p := n.Scale(0.5)
	px, py := projectToPixel(cam, p, w, h)
	term := func(wrap float32) float32 { return max(ndotl+wrap, 0) / ((1 + wrap) * (1 + wrap)) }
	for _, tc := range []struct {
		radius, wrap float32
	}{{1, 1}, {0.02, 0}} {
		t.Run(fmt.Sprint(tc.radius), func(t *testing.T) {
			built := buildLobeSphere(t, base+fmt.Sprintf("  radius: %g\n", tc.radius))
			img := renderLobes(t, hr.Device(), func() (*image.RGBA, error) {
				hr.WaitIdle()
				if err := hr.LastError(); err != nil {
					return nil, err
				}
				return hr.Image()
			}, built, cam, rig, w, h)
			mat := built.Drawables[0].Parts[0].Material
			cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, Subsurface: mat.Subsurface}
			// ShadePoint wraps by the fixed width it uses where the curvature is unknown; replace that part of its subsurface term with the wrap at the sphere's curvature.
			ss := cpuMat.BaseColor.Scale(mat.Subsurface.Amount / math.Pi)
			ss = math3d.Vec3{X: ss.X * mat.Subsurface.Color[0], Y: ss.Y * mat.Subsurface.Color[1], Z: ss.Z * mat.Subsurface.Color[2]}
			fixed := render3d.SubsurfaceWrap(tc.radius, -1)
			if got := render3d.SubsurfaceWrap(tc.radius, 2); math.Abs(float64(got-tc.wrap)) > 0.05 {
				t.Fatalf("SubsurfaceWrap(%v, 2) = %v, want about %v", tc.radius, got, tc.wrap)
			}
			want := render3d.ShadePoint(p, n, cam.Pos.Sub(p).Norm(), cpuMat, rig).Add(ss.Scale((term(tc.wrap) - term(fixed)) * 3))
			checkChannelClose(t, fmt.Sprintf("radius %v", tc.radius), img.RGBAAt(px, py), want, 6)
		})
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
			cpuMat := render3d.PBRMaterial{BaseColor: m.BaseColor.XYZ(), Metallic: m.Metallic, Roughness: m.Roughness, Sheen: m.Sheen, Subsurface: m.Subsurface}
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
						// The subsurface lobe sees an area light as light from its center.
						want = curvedSubsurface(want, cpuMat, n.Dot(local[0].Position.Sub(p).Norm()), lobeSphereCurvature, func(m render3d.PBRMaterial) math3d.Vec3 {
							return render3d.ShadeClusteredPoint(p, n, v, m, render3d.LightRig{}, local)
						})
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
