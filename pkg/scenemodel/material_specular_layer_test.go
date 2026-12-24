package scenemodel_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// specularLayerSphere is one sphere of a specular-layer test scene: its material file, the glTF extensions set on it after the build, and the layer and material its CPU reference shades.
type specularLayerSphere struct {
	material string
	edit     func(m *scenemodel.Material)
	layer    render3d.SpecularLayer
	scaled   func(m *render3d.PBRMaterial)
}

// specularLayerLights are a key light from above to one side and a fill from the other, both in front of the spheres, so each sphere shows a highlight and a film seen at two angles.
const specularLayerLights = `      - id: key
        rotX: -0.45
        rotY: -0.5
        light: {kind: directional, intensity: 2.5}
      - id: fill
        rotY: 0.75
        light: {kind: directional, intensity: 1.5, color: '#fff2e6'}
`

// specularLayerRig returns built's two directional lights, checking that both light the spheres from the front.
func specularLayerRig(t *testing.T, built *scenemodel.Built) render3d.LightRig {
	t.Helper()
	rig, _ := built.SceneLights()
	if len(rig.Directional) != 2 || len(rig.Point) != 0 || len(rig.Spot) != 0 {
		t.Fatalf("scene lights = %+v, want two directional lights", rig)
	}
	for _, dl := range rig.Directional {
		if toLight := dl.Direction.Scale(-1).Norm(); !(toLight.Z >= 0.3) {
			t.Fatalf("light arrives from %v, want it in front of the spheres", toLight)
		}
	}
	return rig
}

// specularLayerSpherePos returns the center of sphere i of n laid out in centered rows of four.
func specularLayerSpherePos(i, n int) math3d.Vec3 {
	rows, cols := (n+3)/4, min(n, 4)
	return math3d.Vec3{X: 1.2 * (float32(i%4) - float32(cols-1)/2), Y: 0.6 * float32(rows-1-2*(i/4))}
}

// buildSpecularLayerSpheres builds a scene of radius 0.5 spheres under specularLayerLights, without ambient or image-based light and without tone mapping, and applies each sphere's edit.
func buildSpecularLayerSpheres(t *testing.T, spheres []specularLayerSphere, extensions bool) *scenemodel.Built {
	t.Helper()
	var objs strings.Builder
	files := fstest.MapFS{}
	for i, s := range spheres {
		p := specularLayerSpherePos(i, len(spheres))
		fmt.Fprintf(&objs, "      - id: s%d\n        mesh: sphere\n        x: %g\n        y: %g\n        material: materials/m%d.material.yaml\n", i, p.X, p.Y, i)
		files[fmt.Sprintf("materials/m%d.material.yaml", i)] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\n" + s.material)}
	}
	doc, err := sceneformat.Parse([]byte("version: 4\nname: SpecularLayer\nenvironment:\n  iblIntensity: 0\n  ambientIntensity: 0\n  tonemapping: none\nlayers:\n  - name: world\n    objects:\n" + specularLayerLights + objs.String()))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != len(spheres) {
		t.Fatalf("built %d drawables, want %d", len(built.Drawables), len(spheres))
	}
	if extensions {
		for _, d := range built.Drawables {
			var i int
			if _, err := fmt.Sscanf(d.Object, "s%d", &i); err != nil {
				t.Fatal(err)
			}
			if got, want := d.Node.WorldTransform().Pos, specularLayerSpherePos(i, len(spheres)); !got.ApproxEqual(want, 1e-5) {
				t.Fatalf("sphere %d at %v, want %v", i, got, want)
			}
			if e := spheres[i].edit; e != nil {
				e(&d.Parts[0].Material)
			}
		}
	}
	return built
}

// checkSpecularLayerGolden renders the spheres with and without their glTF extensions on the GPU view (full and NoGPUCompute) and the software renderer, and with them through lightbake.RenderCamera, checks the extensions change every sphere on the rasterizers, matches render3d.EvaluatePBRSpecularLayer under each light at the given surface normals of every sphere away from highlights and lightbake's picture at all of them on each device, and compares the GPU view's image with the golden.
func checkSpecularLayerGolden(t *testing.T, golden string, spheres []specularLayerSphere, normals []math3d.Vec3) {
	t.Helper()
	const w, h = 192, 96
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4.2}, math3d.DegToRad(34), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	plain := buildSpecularLayerSpheres(t, spheres, false)
	layered := buildSpecularLayerSpheres(t, spheres, true)
	rig := specularLayerRig(t, layered)

	type probe struct {
		label  string
		x, y   int
		linear math3d.Vec3
		// steep is set where the reference changes by more than 4 from one pixel to the next, as across a highlight: there the tessellated sphere's interpolated normal decides the pixel rather than the shading, so only the rasterizers and lightbake, which see the same pixel, are compared.
		steep bool
	}
	inv, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("camera matrix has no inverse")
	}
	// pixelHit returns where the ray through the center of pixel (x, y) meets the sphere at c, and the sphere's normal there.
	pixelHit := func(x, y int, c math3d.Vec3) (p, n math3d.Vec3, ok bool) {
		unproject := func(z float32) math3d.Vec3 {
			q := inv.MulVec4(math3d.Vec4{X: (float32(x)+0.5)/w*2 - 1, Y: 1 - (float32(y)+0.5)/h*2, Z: z, W: 1})
			return math3d.Vec3{X: q.X / q.W, Y: q.Y / q.W, Z: q.Z / q.W}
		}
		near := unproject(0.25)
		d := unproject(0.75).Sub(near).Norm()
		oc := near.Sub(c)
		b := oc.Dot(d)
		disc := b*b - (oc.LenSq() - 0.25)
		if disc < 0 {
			return p, n, false
		}
		p = near.Add(d.Scale(-b - float32(math.Sqrt(float64(disc)))))
		return p, p.Sub(c).Norm(), true
	}
	var probes []probe
	for i, s := range spheres {
		if obj := layered.Drawables[i].Object; obj != fmt.Sprintf("s%d", i) {
			t.Fatalf("drawable %d is %q", i, obj)
		}
		mat := layered.Drawables[i].Parts[0].Material
		cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, IOR: mat.EffectiveIOR(), Clearcoat: mat.Clearcoat, ClearcoatRoughness: mat.ClearcoatRoughness}
		if s.scaled != nil {
			s.scaled(&cpuMat)
		}
		c := specularLayerSpherePos(i, len(spheres))
		// shade returns the CPU reference at pixel (x, y): render3d.EvaluatePBRSpecularLayer under each light at the sphere point the pixel's center sees.
		shade := func(x, y int) (math3d.Vec3, bool) {
			p, n, ok := pixelHit(x, y, c)
			if !ok {
				return math3d.Vec3{}, false
			}
			v := cam.Pos.Sub(p).Norm()
			var sum, plainSum math3d.Vec3
			for _, dl := range rig.Directional {
				l := dl.Direction.Scale(-1).Norm()
				k := dl.Color.Scale(dl.Intensity * max(n.Dot(l), 0))
				sum = sum.Add(render3d.EvaluatePBRSpecularLayer(n, v, l, cpuMat, s.layer).Mul(k))
				plainSum = plainSum.Add(render3d.EvaluatePBR(n, v, l, cpuMat).Mul(k))
			}
			if want := render3d.ShadePoint(p, n, v, cpuMat, rig); !plainSum.ApproxEqual(want, 5e-4*max(1, want.Len())) {
				t.Fatalf("sphere %d: EvaluatePBR times the lights = %v, ShadePoint %v", i, plainSum, want)
			}
			return sum, true
		}
		smooth := 0
		for _, n := range normals {
			px, py := projectToPixel(cam, c.Add(n.Scale(0.5)), w, h)
			if p, _, ok := pixelHit(px, py, c); !ok || !(p.Sub(c.Add(n.Scale(0.5))).Len() <= 0.05) {
				t.Fatalf("sphere %d: pixel (%d, %d) sees %v, not the point at normal %v", i, px, py, p, n)
			}
			want, _ := shade(px, py)
			steep := false
			for _, o := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				nb, ok := shade(px+o[0], py+o[1])
				a, b := linearToU8Vec(want), linearToU8Vec(nb)
				steep = steep || !ok || max(absDiff8(a[0], b[0]), absDiff8(a[1], b[1]), absDiff8(a[2], b[2])) > 4
			}
			if !steep {
				smooth++
			}
			probes = append(probes, probe{fmt.Sprintf("sphere %d normal %.2f", i, n), px, py, want, steep})
		}
		if smooth == 0 {
			t.Fatalf("sphere %d: every probe lies where the shading is steep", i)
		}
	}
	// spheresDiffering counts the spheres with a pixel that differs by more than 6 between a and b.
	spheresDiffering := func(a, b *image.RGBA) int {
		count := 0
		for i := range spheres {
			c := specularLayerSpherePos(i, len(spheres))
			x0, y0 := projectToPixel(cam, c.Add(math3d.Vec3{X: -0.45, Y: 0.45}), w, h)
			x1, y1 := projectToPixel(cam, c.Add(math3d.Vec3{X: 0.45, Y: -0.45}), w, h)
		search:
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					pa, pb := a.RGBAAt(x, y), b.RGBAAt(x, y)
					if max(absDiff8(pa.R, pb.R), absDiff8(pa.G, pb.G), absDiff8(pa.B, pb.B)) > 6 {
						count++
						break search
					}
				}
			}
		}
		return count
	}

	sw := renderLobesSoftware(t, layered, cam, rig, w, h)
	if n := spheresDiffering(sw, renderLobesSoftware(t, plain, cam, rig, w, h)); n < len(spheres) {
		t.Errorf("software renderer: %d of %d spheres change with their extensions", n, len(spheres))
	}
	baked, err := lightbake.RenderCamera(layered, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true})
	if err != nil {
		t.Fatalf("RenderCamera: %v", err)
	}
	// check compares img with the CPU reference at the smooth probes and with lightbake's picture at every probe, highlights included, within 8 since lightbake averages each pixel's footprint.
	check := func(t *testing.T, device string, img *image.RGBA) {
		t.Helper()
		for _, p := range probes {
			got := img.RGBAAt(p.x, p.y)
			if !p.steep {
				checkChannelClose(t, device+" "+p.label, got, p.linear, 6)
			}
			checkChannelClose(t, device+" vs RenderCamera "+p.label, got, baked.At(p.x, p.y), 8)
		}
	}
	for _, p := range probes {
		if !p.steep {
			c := baked.At(p.x, p.y)
			checkChannelClose(t, "RenderCamera "+p.label, color.RGBA{R: linearToU8(c.X), G: linearToU8(c.Y), B: linearToU8(c.Z), A: 255}, p.linear, 6)
		}
	}
	check(t, "software", sw)
	var fullImg *image.RGBA
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{{"full", nil}, {"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}}} {
		t.Run(prof.name, func(t *testing.T) {
			img := renderFeatureApp(t, layered, cam, &rig, w, h, prof.opts...)
			if fullImg == nil {
				fullImg = img
			} else if d := featureMaxPixelDiff(fullImg, img); d > 1 {
				t.Errorf("full vs NoGPUCompute max channel diff = %d, want <= 1", d)
			}
			plainImg := renderFeatureApp(t, plain, cam, &rig, w, h, prof.opts...)
			if n := spheresDiffering(img, plainImg); n < len(spheres) {
				t.Errorf("%d of %d spheres change with their extensions", n, len(spheres))
			}
			check(t, "GPU", img)
			assertReference(t, gametest.GoldenPath("", golden), img)
		})
	}
}

// linearToU8Vec returns c's channels as checkChannelClose encodes them.
func linearToU8Vec(c math3d.Vec3) [3]uint8 {
	return [3]uint8{linearToU8(c.X), linearToU8(c.Y), linearToU8(c.Z)}
}

// specularLayerProbeNormals are where the specular-layer tests probe each sphere: its center, the key light's highlight, past the fill light's, and the lower left, away from both.
var specularLayerProbeNormals = []math3d.Vec3{{Z: 1}, math3d.Vec3{X: -0.3, Y: 0.3, Z: 0.9}.Norm(), math3d.Vec3{X: 0.55, Y: -0.2, Z: 0.81}.Norm(), math3d.Vec3{X: -0.45, Y: -0.4, Z: 0.8}.Norm()}

func specularOf(factor float32, c math3d.Vec3) func(m *scenemodel.Material) {
	return func(m *scenemodel.Material) {
		m.Specular = scenemodel.MaterialSpecular{Enabled: true, Factor: factor, Color: c}
	}
}

func filmOf(factor, ior, tMin, tMax float32) func(m *scenemodel.Material) {
	return func(m *scenemodel.Material) {
		m.Iridescence = scenemodel.MaterialIridescence{Factor: factor, IOR: ior, ThicknessMinimum: tMin, ThicknessMaximum: tMax}
	}
}

func layerOf(factor float32, c [3]float32, film, ior, thickness float32) render3d.SpecularLayer {
	return render3d.SpecularLayer{SpecularFactor: factor, SpecularColor: c, IridescenceFactor: film, IridescenceIOR: ior, IridescenceThickness: thickness}
}

// TestMaterialSpecularAndIridescenceGoldenAndCPUParity draws KHR_materials_specular and KHR_materials_iridescence spheres in the spirit of glTF's SpecularTest and IridescenceSuzanne: the top row varies the specular factor and color of a dark dielectric, the bottom row the film thickness over a dark dielectric and a film over gold.
func TestMaterialSpecularAndIridescenceGoldenAndCPUParity(t *testing.T) {
	const dark = "baseColor: '#2c2c30'\nroughness: 0.3\n"
	const black = "baseColor: '#141414'\nroughness: 0.25\n"
	white := [3]float32{1, 1, 1}
	checkSpecularLayerGolden(t, "material_specular_iridescence", []specularLayerSphere{
		{dark, specularOf(0, math3d.Vec3{X: 1, Y: 1, Z: 1}), layerOf(0, white, 0, 0, 0), nil},
		{dark, specularOf(0.5, math3d.Vec3{X: 1, Y: 1, Z: 1}), layerOf(0.5, white, 0, 0, 0), nil},
		{dark, specularOf(1, math3d.Vec3{X: 0.3, Y: 1, Z: 4}), layerOf(1, [3]float32{0.3, 1, 4}, 0, 0, 0), nil},
		{dark, specularOf(1, math3d.Vec3{X: 8, Y: 4, Z: 1}), layerOf(1, [3]float32{8, 4, 1}, 0, 0, 0), nil},
		{black, filmOf(1, 1.3, 100, 250), layerOf(1, white, 1, 1.3, 250), nil},
		{black, filmOf(1, 1.3, 100, 400), layerOf(1, white, 1, 1.3, 400), nil},
		{black, filmOf(1, 1.3, 100, 650), layerOf(1, white, 1, 1.3, 650), nil},
		{"baseColor: '#ffc757'\nmetallic: 1\nroughness: 0.3\n", filmOf(0.8, 1.8, 0, 350), layerOf(1, white, 0.8, 1.8, 350), nil},
	}, specularLayerProbeNormals)
}

// TestMaterialSpecularAndIridescenceMapsGoldenAndCPUParity scales a specular factor by a specular map's alpha and its color by a specular color map, and a film's factor by an iridescence map's red and its thickness by a thickness map's green, over a range in order and an inverted one, each map's other channels set to values that must not count.
func TestMaterialSpecularAndIridescenceMapsGoldenAndCPUParity(t *testing.T) {
	const dark = "baseColor: '#2c2c30'\nroughness: 0.3\n"
	const black = "baseColor: '#141414'\nroughness: 0.25\n"
	tint := color.NRGBA{R: 255, G: 140, B: 60, A: 30}
	thickG := uint8(170)
	cf := float32(128) / 255
	thick := 100 + (600-100)*float32(thickG)/255
	irid := float32(200) / 255
	checkSpecularLayerGolden(t, "material_specular_iridescence_maps", []specularLayerSphere{
		{dark, func(m *scenemodel.Material) {
			specularOf(1, math3d.Vec3{X: 1, Y: 1, Z: 1})(m)
			m.SpecularTexture = solidLobeTexture("specular", color.NRGBA{R: 10, G: 250, B: 30, A: 128})
			m.SpecularColorTexture = solidLobeTexture("specular color", tint)
		}, layerOf(cf, [3]float32{srgb8(tint.R), srgb8(tint.G), srgb8(tint.B)}, 0, 0, 0), nil},
		{black, func(m *scenemodel.Material) {
			filmOf(1, 1.3, 100, 600)(m)
			m.IridescenceTexture = solidLobeTexture("iridescence", color.NRGBA{R: 200, G: 0, B: 90, A: 40})
			m.IridescenceThicknessTexture = solidLobeTexture("iridescence thickness", color.NRGBA{R: 20, G: thickG, B: 240, A: 60})
		}, layerOf(1, [3]float32{1, 1, 1}, irid, 1.3, thick), nil},
		// KHR_materials_iridescence lets the minimum exceed the maximum, inverting the thickness map as lightbake's scaleIridescence does.
		{black, func(m *scenemodel.Material) {
			filmOf(1, 1.3, 600, 100)(m)
			m.IridescenceThicknessTexture = solidLobeTexture("inverted thickness", color.NRGBA{R: 20, G: thickG, B: 240, A: 60})
		}, layerOf(1, [3]float32{1, 1, 1}, 1, 1.3, 600+(100-600)*float32(thickG)/255), nil},
	}, specularLayerProbeNormals)
}

// TestMaterialSpecularDefaultsKeepPlainPicture checks that spelled-out glTF defaults (specular factor 1 and a white color, a film covering nothing or 0 nm thick) draw the picture the material draws without the extensions, on both devices.
func TestMaterialSpecularDefaultsKeepPlainPicture(t *testing.T) {
	const w, h = 96, 72
	const mat = "baseColor: '#8a3a2a'\nroughness: 0.4\n"
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	rig := specularLayerRig(t, buildSpecularLayerSpheres(t, []specularLayerSphere{{material: mat}}, false))
	plain := buildLobeSphere(t, mat)
	sw := renderLobesSoftware(t, plain, cam, rig, w, h)
	gpuImg := renderFeatureApp(t, plain, cam, &rig, w, h)
	for _, tc := range []struct {
		name string
		edit func(m *scenemodel.Material)
	}{
		{"specular defaults", specularOf(1, math3d.Vec3{X: 1, Y: 1, Z: 1})},
		{"film without factor", filmOf(0, 1.3, 100, 400)},
		{"film without thickness", filmOf(1, 1.3, 0, 0)},
		{"film without thickness but a map", func(m *scenemodel.Material) {
			filmOf(1, 1.3, 0, 0)(m)
			m.IridescenceThicknessTexture = solidLobeTexture("thickness", color.NRGBA{G: 255, A: 255})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildLobeSphere(t, mat)
			tc.edit(&built.Drawables[0].Parts[0].Material)
			if built.Drawables[0].Parts[0].Material.HasSpecularLayer() {
				t.Fatal("HasSpecularLayer reports a layer for glTF's defaults")
			}
			if d := featureMaxPixelDiff(sw, renderLobesSoftware(t, built, cam, rig, w, h)); d != 0 {
				t.Errorf("software renderer: max channel diff %d from the plain material, want 0", d)
			}
			if d := featureMaxPixelDiff(gpuImg, renderFeatureApp(t, built, cam, &rig, w, h)); d != 0 {
				t.Errorf("GPU view: max channel diff %d from the plain material, want 0", d)
			}
		})
	}
}
