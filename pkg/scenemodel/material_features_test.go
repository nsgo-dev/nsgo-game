package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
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

func TestMaterialFromFileCarriesRimBacklightAndAnisotropy(t *testing.T) {
	strength := float32(2)
	rm := &resource.Material{
		Header:      resource.NewHeader(resource.KindMaterial),
		BaseColor:   "#7a1f3d",
		DoubleSided: true,
		Rim:         &resource.RimSettings{Amount: 0.8, Tint: 0.3},
		Backlight:   &resource.BacklightSettings{Color: "#b8ff66", Strength: &strength},
		Anisotropy:  &resource.AnisotropySettings{Strength: -0.9, Rotation: 0.5},
	}
	m := scenemodel.MaterialFromFile(rm)
	if m.Rim != (render3d.RimFeature{Amount: 0.8, Tint: 0.3}) {
		t.Fatalf("Rim = %+v, want {Amount:0.8 Tint:0.3}", m.Rim)
	}
	blCol, _ := rm.Backlight.ParsedColor()
	br, bg, bb, _ := blCol.Components()
	wantBL := [3]float32{
		render3d.SRGBToLinearChannel(float32(br)) * 2,
		render3d.SRGBToLinearChannel(float32(bg)) * 2,
		render3d.SRGBToLinearChannel(float32(bb)) * 2,
	}
	for i := range 3 {
		if !(math.Abs(float64(m.Backlight.Color[i]-wantBL[i])) <= 1e-6) {
			t.Fatalf("Backlight.Color[%d] = %v, want %v", i, m.Backlight.Color[i], wantBL[i])
		}
	}
	if m.Anisotropy.Strength != -0.9 || m.Anisotropy.Rotation != 0.5 {
		t.Fatalf("Anisotropy = %+v, want {Strength:-0.9 Rotation:0.5}", m.Anisotropy)
	}
	if !m.HasFeatures() {
		t.Fatal("HasFeatures() = false, want true")
	}

	// Default backlight strength (nil -> 1).
	rmDefault := &resource.Material{
		Header:    resource.NewHeader(resource.KindMaterial),
		Backlight: &resource.BacklightSettings{Color: "#ffffff"},
	}
	mDef := scenemodel.MaterialFromFile(rmDefault)
	for i := range 3 {
		if !(math.Abs(float64(mDef.Backlight.Color[i]-1)) <= 1e-6) {
			t.Fatalf("default strength Backlight.Color[%d] = %v, want 1", i, mDef.Backlight.Color[i])
		}
	}
}

func TestMaterialsDifferingOnlyInFeatureGetDistinctMaterialIDs(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/base.material.yaml":      {Data: []byte("type: material\nversion: 1\nbaseColor: '#888888'\nroughness: 0.5\n")},
		"materials/rim.material.yaml":       {Data: []byte("type: material\nversion: 1\nbaseColor: '#888888'\nroughness: 0.5\nrim:\n  amount: 0.6\n  tint: 0.2\n")},
		"materials/backlight.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#888888'\nroughness: 0.5\nbacklight:\n  color: '#b8ff66'\n")},
		"materials/aniso.material.yaml":     {Data: []byte("type: material\nversion: 1\nbaseColor: '#888888'\nroughness: 0.5\nanisotropy:\n  strength: 0.9\n")},
	}
	sceneYAML := `version: 4
name: DistinctIDs
layers:
  - name: world
    objects:
      - id: a
        x: -3
        mesh: sphere
        material: materials/base.material.yaml
      - id: b
        x: -1
        mesh: sphere
        material: materials/rim.material.yaml
      - id: c
        x: 1
        mesh: sphere
        material: materials/backlight.material.yaml
      - id: d
        x: 3
        mesh: sphere
        material: materials/aniso.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint32]string{}
	for _, d := range built.Drawables {
		id := d.Parts[0].MaterialID
		if prev, dup := seen[id]; dup {
			t.Fatalf("objects %q and %q share MaterialID %d despite differing features", prev, d.Object, id)
		}
		seen[id] = d.Object
	}
}

func TestShadingUnlitIgnoresRimBacklightAndAnisotropy(t *testing.T) {
	sceneYAML := `version: 4
name: UnlitFeatures
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.6
        rotY: 2.8
        light: {kind: directional, color: '#ffffff', intensity: 3}
      - id: cam
        "y": 0.2
        posZ: 3.5
        camera: {projection: perspective, fov: 45, current: true}
      - id: obj
        mesh: sphere
        material: materials/mat.material.yaml
`
	plainFS := fstest.MapFS{
		"materials/mat.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#7a1f3d'\nmetallic: 0.5\nroughness: 0.4\ndoubleSided: true\n")},
	}
	featFS := fstest.MapFS{
		"materials/mat.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#7a1f3d'\nmetallic: 0.5\nroughness: 0.4\ndoubleSided: true\nrim:\n  amount: 0.9\n  tint: 0.2\nbacklight:\n  color: '#b8ff66'\n  strength: 2\nanisotropy:\n  strength: 0.9\n  rotation: 0.5\n")},
	}
	renderUnlit := func(fsys fstest.MapFS) *image.RGBA {
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatal(err)
		}
		cam, _ := built.ActiveCamera(float32(128) / 96)
		sr := gpu.NewSoftwareRenderer(128, 96, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "unlit"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
			t.Fatal(err)
		}
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	plainImg := renderUnlit(plainFS)
	featImg := renderUnlit(featFS)
	if !bytes.Equal(plainImg.Pix, featImg.Pix) {
		t.Fatal("ShadingUnlit output differed when rim/backlight/anisotropy were set")
	}
}

func renderFeatureApp(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, lights *render3d.LightRig, w, h int, profOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	var r *scenemodel.Renderer
	opts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, profOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "feat-view",
			Style:       core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					Label:       "feat",
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if r == nil {
					return
				}
				fw, fh := frame.Size()
				r.SetViewport(float32(fw), float32(fh))
				var err error
				if lights != nil {
					_, err = r.Prepare(cam, *lights)
				} else {
					_, err = r.PrepareScene(cam)
				}
				if err != nil {
					t.Fatalf("Prepare: %v", err)
				}
				r.RecordShadows(frame)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					Label: "feat",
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
				r.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:feat-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func projectToPixel(cam *scene3d.Camera, p math3d.Vec3, w, h int) (int, int) {
	clip := cam.ViewProj().MulVec4(math3d.Vec4{X: p.X, Y: p.Y, Z: p.Z, W: 1})
	ndcX := clip.X / clip.W
	ndcY := clip.Y / clip.W
	x := int(math.Floor(float64((ndcX*0.5 + 0.5) * float32(w))))
	y := int(math.Floor(float64((0.5 - ndcY*0.5) * float32(h))))
	return x, y
}

func linearToU8(v float32) uint8 {
	s := render3d.LinearToSRGBChannel(v)
	return uint8(math.Round(float64(s) * 255))
}

func featureMaxPixelDiff(a, b *image.RGBA) int {
	maxD := 0
	for i := 0; i < len(a.Pix) && i < len(b.Pix); i += 4 {
		for c := range 3 {
			d := int(a.Pix[i+c]) - int(b.Pix[i+c])
			if d < 0 {
				d = -d
			}
			if d > maxD {
				maxD = d
			}
		}
	}
	return maxD
}

func checkChannelClose(t *testing.T, label string, got color.RGBA, wantLinear math3d.Vec3, tol int) {
	t.Helper()
	wr, wg, wb := linearToU8(wantLinear.X), linearToU8(wantLinear.Y), linearToU8(wantLinear.Z)
	diff := func(a, b uint8) int {
		d := int(a) - int(b)
		if d < 0 {
			return -d
		}
		return d
	}
	if diff(got.R, wr) > tol || diff(got.G, wg) > tol || diff(got.B, wb) > tol {
		t.Errorf("%s: got RGBA(%d,%d,%d), want CPU reference (%d,%d,%d) (tol %d)", label, got.R, got.G, got.B, wr, wg, wb, tol)
	}
}

func TestMaterialFeatureRimGoldenAndCPUParity(t *testing.T) {
	const (
		w = 160
		h = 120
	)
	sceneYAML := `version: 4
name: RimFeature
environment:
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: sphere
        mesh: sphere
        material: materials/velvet.material.yaml
`
	fsys := fstest.MapFS{
		"materials/velvet.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Velvet\nbaseColor: '#7a1f3d'\nroughness: 0.7\nrim:\n  amount: 0.8\n  tint: 0.3\n")},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.04},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.5, Z: -0.7681146}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}

	mat := built.Drawables[0].Parts[0].Material
	cpuMat := render3d.PBRMaterial{
		BaseColor: mat.BaseColor.XYZ(),
		Metallic:  mat.Metallic,
		Roughness: mat.Roughness,
		Rim:       mat.Rim,
	}

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	var fullImg *image.RGBA
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			img := renderFeatureApp(t, built, cam, &rig, w, h, prof.opts...)
			if prof.name == "full" {
				fullImg = img
			} else if d := featureMaxPixelDiff(fullImg, img); d > 1 {
				t.Errorf("full vs NoGPUCompute max channel diff = %d, want <= 1", d)
			}
			// Compare sphere center and lit silhouette rim against CPU ShadePoint.
			for _, tc := range []struct {
				name string
				n    math3d.Vec3
				tol  int
			}{
				{"center", math3d.Vec3{Z: 1}, 4},
				{"lit-rim", math3d.Vec3{X: 0.65, Y: 0.55, Z: 0.5244044}.Norm(), 6},
			} {
				p := tc.n.Scale(0.5)
				px, py := projectToPixel(cam, p, w, h)
				v := cam.Pos.Sub(p).Norm()
				want := render3d.ShadePoint(p, tc.n, v, cpuMat, rig)
				checkChannelClose(t, tc.name, img.RGBAAt(px, py), want, tc.tol)
			}
			assertReference(t, gametest.GoldenPath("", "material_feature_rim"), img)
		})
	}
}

func TestMaterialFeatureBacklightGoldenAndCPUParity(t *testing.T) {
	const (
		w = 160
		h = 120
	)
	sceneYAML := `version: 4
name: BacklightFeature
environment:
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: leaf
        rotX: 1.5707964
        scaleX: 1.2
        scaleZ: 1.2
        mesh: plane
        material: materials/leaf.material.yaml
`
	fsys := fstest.MapFS{
		"materials/leaf.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Leaf\nbaseColor: '#3f8f2f'\nroughness: 0.6\ndoubleSided: true\nbacklight:\n  color: '#b8ff66'\n")},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	// Light travels along +Z (from behind the quad toward the camera), hitting the back face of the thin double-sided quad.
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.02},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0.15, Y: -0.2, Z: 0.9682458}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}

	mat := built.Drawables[0].Parts[0].Material
	cpuMat := render3d.PBRMaterial{
		BaseColor: mat.BaseColor.XYZ(),
		Metallic:  mat.Metallic,
		Roughness: mat.Roughness,
		Backlight: mat.Backlight,
	}

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	var fullImg *image.RGBA
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			img := renderFeatureApp(t, built, cam, &rig, w, h, prof.opts...)
			if prof.name == "full" {
				fullImg = img
			} else if d := featureMaxPixelDiff(fullImg, img); d > 1 {
				t.Errorf("full vs NoGPUCompute max channel diff = %d, want <= 1", d)
			}
			// Quad center faces +Z toward the camera; light comes from -Z so backlight illuminates it.
			p := math3d.Vec3{}
			n := math3d.Vec3{Z: 1}
			v := cam.Pos.Sub(p).Norm()
			px, py := projectToPixel(cam, p, w, h)
			want := render3d.ShadePoint(p, n, v, cpuMat, rig)
			checkChannelClose(t, "quad-center", img.RGBAAt(px, py), want, 3)
			assertReference(t, gametest.GoldenPath("", "material_feature_backlight"), img)
		})
	}
}

func TestMaterialFeatureAnisotropyGoldenAndCPUParity(t *testing.T) {
	const (
		w = 240
		h = 120
	)
	sceneYAML := `version: 4
name: AnisotropyFeature
environment:
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: neg
        x: -1.15
        mesh: sphere
        material: materials/aniso_neg.material.yaml
      - id: iso
        x: 0
        mesh: sphere
        material: materials/aniso_zero.material.yaml
      - id: pos
        x: 1.15
        mesh: sphere
        material: materials/aniso_pos.material.yaml
`
	fsys := fstest.MapFS{
		"materials/aniso_neg.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#c8c8cc'\nmetallic: 1\nroughness: 0.35\nanisotropy:\n  strength: -0.9\n")},
		"materials/aniso_zero.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#c8c8cc'\nmetallic: 1\nroughness: 0.35\n")},
		"materials/aniso_pos.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#c8c8cc'\nmetallic: 1\nroughness: 0.35\nanisotropy:\n  strength: 0.9\n")},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3.4}, math3d.DegToRad(35), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: -0.25, Z: -0.9682458}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}

	sphereSpec := []struct {
		name     string
		cx       float32
		strength float32
	}{
		{"neg", -1.15, -0.9},
		{"iso", 0, 0},
		{"pos", 1.15, 0.9},
	}

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	var fullImg *image.RGBA
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			img := renderFeatureApp(t, built, cam, &rig, w, h, prof.opts...)
			if prof.name == "full" {
				fullImg = img
			} else if d := featureMaxPixelDiff(fullImg, img); d > 1 {
				t.Errorf("full vs NoGPUCompute max channel diff = %d, want <= 1", d)
			}
			// Compare horizontal and vertical off-highlight points on all three spheres against CPU ShadePoint.
			for i, sp := range sphereSpec {
				mat := built.Drawables[i].Parts[0].Material
				for _, pt := range []struct {
					label string
					n     math3d.Vec3
				}{
					{"horiz", math3d.Vec3{X: 0.45, Y: 0.12, Z: 0.8849294}.Norm()},
					{"vert", math3d.Vec3{X: 0.0, Y: 0.55, Z: 0.8351646}.Norm()},
				} {
					p := math3d.Vec3{X: sp.cx}.Add(pt.n.Scale(0.5))
					px, py := projectToPixel(cam, p, w, h)
					v := cam.Pos.Sub(p).Norm()
					// Latitude UV tangent of PrimitiveMesh("sphere"): (N.Z, 0, -N.X) normalized.
					tangent := math3d.Vec3{X: pt.n.Z, Z: -pt.n.X}.Norm()
					cpuMat := render3d.PBRMaterial{
						BaseColor:  mat.BaseColor.XYZ(),
						Metallic:   mat.Metallic,
						Roughness:  mat.Roughness,
						Anisotropy: mat.Anisotropy,
						Tangent:    tangent,
					}
					// The shader derives the tangent from the screen-space derivatives of the position and UV, which follow the sphere's facets and turn it a few degrees from the latitude; near the edge of a stretched highlight that moves the shade a lot, so the reference is the CPU shade closest to the pixel for a tangent turned up to 5 degrees either way.
					got := img.RGBAAt(px, py)
					bitangent := pt.n.Cross(tangent)
					var want math3d.Vec3
					best := math.MaxFloat64
					for deg := -5; deg <= 5; deg++ {
						rad := float64(deg) * math.Pi / 180
						cpuMat.Tangent = tangent.Scale(float32(math.Cos(rad))).Add(bitangent.Scale(float32(math.Sin(rad))))
						c := render3d.ShadePoint(p, pt.n, v, cpuMat, rig)
						if d := math.Abs(float64(linearToU8(c.X)) - float64(got.R)); d < best {
							best, want = d, c
						}
					}
					checkChannelClose(t, sp.name+"-"+pt.label, got, want, 6)
				}
			}
			// Verify -0.9 stretches horizontally (higher vertical-vs-horizontal contrast inverted vs +0.9).
			pxNegH, pyNegH := projectToPixel(cam, math3d.Vec3{X: -1.15}.Add(math3d.Vec3{X: 0.45, Y: 0.12, Z: 0.8849294}.Norm().Scale(0.5)), w, h)
			pxPosH, pyPosH := projectToPixel(cam, math3d.Vec3{X: 1.15}.Add(math3d.Vec3{X: 0.45, Y: 0.12, Z: 0.8849294}.Norm().Scale(0.5)), w, h)
			pxNegV, pyNegV := projectToPixel(cam, math3d.Vec3{X: -1.15}.Add(math3d.Vec3{X: 0.0, Y: 0.55, Z: 0.8351646}.Norm().Scale(0.5)), w, h)
			pxPosV, pyPosV := projectToPixel(cam, math3d.Vec3{X: 1.15}.Add(math3d.Vec3{X: 0.0, Y: 0.55, Z: 0.8351646}.Norm().Scale(0.5)), w, h)
			if img.RGBAAt(pxPosH, pyPosH).R <= img.RGBAAt(pxNegH, pyNegH).R+10 {
				t.Errorf("expected +0.9 horizontal sample (%d) brighter than -0.9 (%d)", img.RGBAAt(pxPosH, pyPosH).R, img.RGBAAt(pxNegH, pyNegH).R)
			}
			if img.RGBAAt(pxNegV, pyNegV).R <= img.RGBAAt(pxPosV, pyPosV).R+10 {
				t.Errorf("expected -0.9 vertical sample (%d) brighter than +0.9 (%d)", img.RGBAAt(pxNegV, pyNegV).R, img.RGBAAt(pxPosV, pyPosV).R)
			}
			assertReference(t, gametest.GoldenPath("", "material_feature_anisotropy"), img)
		})
	}
}

func TestMaterialFeaturesReproSceneFullAndNoGPUCompute(t *testing.T) {
	const (
		w = 240
		h = 135
	)
	reproScene := `version: 4
name: Material features
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.6
        rotY: 2.8
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3
      - id: cam
        "y": 1
        posZ: 5
        rotX: -0.15
        camera:
          projection: perspective
          fov: 45
          current: true
      - id: velvet
        x: -1.6
        "y": 1
        mesh: sphere
        material: materials/velvet.material.yaml
      - id: leaf
        "y": 1
        scaleZ: 0.05
        mesh: box
        material: materials/leaf.material.yaml
      - id: brushed
        x: 1.6
        "y": 1
        mesh: sphere
        material: materials/brushed.material.yaml
`
	plainFS := fstest.MapFS{
		"materials/velvet.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: Velvet\nbaseColor: '#7a1f3d'\nroughness: 0.7\n")},
		"materials/leaf.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Leaf\nbaseColor: '#3f8f2f'\nroughness: 0.6\ndoubleSided: true\n")},
		"materials/brushed.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Brushed\nbaseColor: '#c8c8cc'\nmetallic: 1\nroughness: 0.35\n")},
	}
	featFS := fstest.MapFS{
		"materials/velvet.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: Velvet\nbaseColor: '#7a1f3d'\nroughness: 0.7\nrim:\n  amount: 0.8\n  tint: 0.3\n")},
		"materials/leaf.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Leaf\nbaseColor: '#3f8f2f'\nroughness: 0.6\ndoubleSided: true\nbacklight:\n  color: '#b8ff66'\n")},
		"materials/brushed.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Brushed\nbaseColor: '#c8c8cc'\nmetallic: 1\nroughness: 0.35\nanisotropy:\n  strength: 0.9\n  rotation: 0\n")},
	}

	buildRepro := func(fsys fstest.MapFS) (*scenemodel.Built, *scene3d.Camera) {
		doc, err := sceneformat.Parse([]byte(reproScene))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatal(err)
		}
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("no active camera")
		}
		return built, cam
	}

	plainBuilt, plainCam := buildRepro(plainFS)
	featBuilt, featCam := buildRepro(featFS)

	before := renderFeatureApp(t, plainBuilt, plainCam, nil, w, h)
	afterFull := renderFeatureApp(t, featBuilt, featCam, nil, w, h)
	afterFallback := renderFeatureApp(t, featBuilt, featCam, nil, w, h, nsgotest.NoGPUCompute())

	if d := featureMaxPixelDiff(afterFull, afterFallback); d > 1 {
		t.Fatalf("repro scene full vs NoGPUCompute max channel diff = %d, want <= 1", d)
	}
	if featureMaxPixelDiff(before, afterFull) < 30 {
		t.Fatalf("repro scene before vs after diff too small (%d), expected visible rim/backlight/anisotropy", featureMaxPixelDiff(before, afterFull))
	}
	// Leaf center (0, 1, 0.025) must be substantially brighter green with backlight than without.
	lx, ly := projectToPixel(featCam, math3d.Vec3{X: 0, Y: 1, Z: 0.025}, w, h)
	if int(afterFull.RGBAAt(lx, ly).G) <= int(before.RGBAAt(lx, ly).G)+40 {
		t.Errorf("leaf center G before=%d after=%d, want substantial backlight lift", before.RGBAAt(lx, ly).G, afterFull.RGBAAt(lx, ly).G)
	}
}

func TestDefaultScenePipelineCacheAndClusteredLocalLights(t *testing.T) {
	// Pipeline cache key stability: two plain scenes share every compiled pipeline with zero misses on the second renderer, and PBRDrawUniformSize stays 224 bytes (unchanged by optional features).
	if render3d.PBRDrawUniformSize != 224 {
		t.Fatalf("PBRDrawUniformSize = %d, want 224", render3d.PBRDrawUniformSize)
	}
	cache := gpu.NewMemoryPipelineCache()
	_, built := buildLevel(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	dev.SetPipelineCache(cache)
	r1, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "cache1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r1.Prepare(levelCamera(), levelLights); err != nil {
		t.Fatal(err)
	}
	stats1 := cache.CacheStats()
	if err := r1.Close(); err != nil {
		t.Fatal(err)
	}
	r2, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "cache2"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r2.Close() })
	if _, err := r2.Prepare(levelCamera(), levelLights); err != nil {
		t.Fatal(err)
	}
	stats2 := cache.CacheStats()
	if stats2.Compilations != stats1.Compilations || stats2.Misses != stats1.Misses || stats2.Hits <= stats1.Hits {
		t.Fatalf("plain scene pipeline cache stats changed unexpectedly: first=%+v second=%+v", stats1, stats2)
	}

	// Clustered local point light behind a double-sided backlight quad illuminates it on both full and NoGPUCompute profiles.
	const (
		w = 96
		h = 96
	)
	localScene := `version: 4
name: LocalBacklight
environment:
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: cam
        posZ: 2.2
        camera: {projection: perspective, fov: 45, current: true}
      - id: lamp
        posZ: -1.0
        light: {kind: point, color: '#ffffff', intensity: 6, range: 5}
      - id: leaf
        rotX: 1.5707964
        scaleX: 1.2
        scaleZ: 1.2
        mesh: plane
        material: materials/leaf.material.yaml
`
	fsys := fstest.MapFS{
		"materials/leaf.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3f8f2f'\nroughness: 0.6\ndoubleSided: true\nbacklight:\n  color: '#b8ff66'\n")},
	}
	doc, err := sceneformat.Parse([]byte(localScene))
	if err != nil {
		t.Fatal(err)
	}
	localBuilt, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	cam, _ := localBuilt.ActiveCamera(1)
	fullLocal := renderFeatureApp(t, localBuilt, cam, nil, w, h)
	fallbackLocal := renderFeatureApp(t, localBuilt, cam, nil, w, h, nsgotest.NoGPUCompute())
	if d := featureMaxPixelDiff(fullLocal, fallbackLocal); d > 1 {
		t.Fatalf("clustered local backlight full vs NoGPUCompute max diff = %d, want <= 1", d)
	}
	if fullLocal.RGBAAt(w/2, h/2).G < 120 {
		t.Fatalf("clustered local point light did not illuminate backlight quad: center=%v", fullLocal.RGBAAt(w/2, h/2))
	}
}

func TestMaterialFeaturesComposeWithNormalMapsSSAOBloomAreaLightsAndAOV(t *testing.T) {
	// Build a 2x2 flat tangent-space normal map PNG (128, 128, 255) and a 2x2 ORM PNG (AO=255, R=128, M=255).
	encodePNG := func(c color.NRGBA) []byte {
		im := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for y := range 2 {
			for x := range 2 {
				im.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	fsys := fstest.MapFS{
		"textures/normal.png": {Data: encodePNG(color.NRGBA{R: 128, G: 128, B: 255, A: 255})},
		"textures/orm.png":    {Data: encodePNG(color.NRGBA{R: 255, G: 128, B: 255, A: 255})},
		"materials/combo.material.yaml": {Data: []byte(`type: material
version: 1
baseColor: '#b0b8c8'
metallic: 1
roughness: 0.7
ormMap: textures/orm.png
normalMap:
  texture: textures/normal.png
  scale: 1
alpha:
  mode: hash
rim:
  amount: 0.7
  tint: 0.4
anisotropy:
  strength: 0.85
  rotation: 0.3
`)},
		"materials/unlit_feat.material.yaml": {Data: []byte(`type: material
version: 1
baseColor: '#884422'
unlit: true
rim:
  amount: 0.9
backlight:
  color: '#ffffff'
`)},
	}

	sceneYAML := `version: 4
name: FeatureIntegration
environment:
  iblIntensity: 0
  tonemapping: none
  ssao:
    radius: 0.5
    intensity: 1
  glow:
    threshold: 0.8
    intensity: 0.5
layers:
  - name: world
    objects:
      - id: cam
        posZ: 3.4
        camera: {projection: perspective, fov: 45, current: true}
      - id: panel
        "y": 0.4
        posZ: 2.2
        rotX: 0
        light: {kind: area, color: '#ffffff', intensity: 4, range: 8, size: [1.5, 1.0]}
      - id: sphere_norm
        x: -0.9
        scaleX: -1
        mesh: sphere
        material: materials/combo.material.yaml
      - id: sphere_unlit
        x: 0.9
        mesh: sphere
        material: materials/unlit_feat.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	const (
		w = 96
		h = 64
	)
	cam, _ := built.ActiveCamera(float32(w) / h)

	// Render lit (with SSAO + HDR Bloom + area light + normal map + mirrored + AlphaHash + unlit material).
	litImg, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{
		Width:  w,
		Height: h,
	})
	if err != nil {
		t.Fatalf("RenderImage(lit): %v", err)
	}
	pxNorm, pyNorm := projectToPixel(cam, math3d.Vec3{X: -0.9, Z: 0.5}, w, h)
	cNorm := litImg.RGBAAt(pxNorm, pyNorm)
	if cNorm.R == 0 && cNorm.G == 0 && cNorm.B == 0 {
		t.Fatalf("normal-mapped mirrored feature sphere under area light rendered black at (%d,%d)", pxNorm, pyNorm)
	}

	// Auxiliary AOV passes must render feature parts without error and produce non-background IDs.
	for _, mode := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		aovImg, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{
			Width:   w,
			Height:  h,
			Shading: mode,
		})
		if err != nil {
			t.Fatalf("RenderImage(%s): %v", mode, err)
		}
		if mode == scenemodel.ShadingObjectID {
			got := aovImg.RGBAAt(pxNorm, pyNorm)
			want := rgbOf(scenemodel.ObjectIDColor("sphere_norm"))
			if got.R != want[0] || got.G != want[1] || got.B != want[2] {
				t.Fatalf("ShadingObjectID for feature sphere = (%d,%d,%d), want (%d,%d,%d)", got.R, got.G, got.B, want[0], want[1], want[2])
			}
		}
	}
}
