package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// uvTilingSceneYAML is the repro of #3200: a 10 by 10 plane and a 10 by 0.1 by 10 CSG slab beside it, both drawn with materials/checker.material.yaml.
const uvTilingSceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
        material: materials/checker.material.yaml
      - id: slab
        x: 12
        csg: {shape: box, size: [10, 0.1, 10]}
        material: materials/checker.material.yaml
`

// checkerPNG encodes a 16 by 16 texture of two by two 8-pixel cells, light where the cell's column plus row is even and dark elsewhere, so one copy of it holds two cells across and two down.
func checkerPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			c := color.NRGBA{R: 32, G: 48, B: 72, A: 255}
			if (x/8+y/8)%2 == 0 {
				c = color.NRGBA{R: 232, G: 226, B: 210, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// uvAssetsFS holds the checker texture and materials/checker.material.yaml, a material file sampling it with the uv block uv (empty for none).
func uvAssetsFS(t *testing.T, uv string) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"textures/checker.png":            {Data: checkerPNG(t)},
		"materials/checker.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Checker\ntexture: textures/checker.png\nroughness: 0.9\n" + uv)},
		"materials/plain.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Plain\ntexture: textures/checker.png\nroughness: 0.9\n")},
	}
}

func buildUVScene(t *testing.T, sceneYAML string, fsys fstest.MapFS) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// renderUVScene draws built from cam on a software GPU with levelLights and the given shading.
func renderUVScene(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, shading scenemodel.Shading) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "uv"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "uv",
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

// topDownCamera looks straight down at the 10 by 10 surface centered at (cx, 0, 0), +X to the right and +Z down the image, framing all of it.
func topDownCamera(cx float32) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: cx, Y: 13.5}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: cx}, math3d.Vec3{Z: -1})
	return cam
}

// checkerSamples returns points on top of the 10 by 10 surface centered at (cx, y, 0), whose U runs along +X and V along +Z from 0 at its -X, -Z corner, inside checker cells as tr maps the surface's UVs onto checkerPNG, and whether each should show the light color.
func checkerSamples(cx, y float32, tr render3d.UVTransform) (pts []math3d.Vec3, light []bool) {
	n := tr.Normalized()
	// interior returns the surface coordinates in (0, 1) along one axis that land inside a cell, a cell being half a copy of the texture.
	interior := func(s, o float32) []float32 {
		lo, hi := min(o, s+o), max(o, s+o)
		var us []float32
		for c := math.Floor(float64(lo) * 2); c < float64(hi)*2; c++ {
			for _, f := range []float64{0.35, 0.5, 0.65} {
				u := (float32((c+f)/2) - o) / s
				if u > 0.02 && u < 0.98 {
					us = append(us, u)
				}
			}
		}
		return us
	}
	cell := func(t float32) int { return int(math.Floor(float64(t) * 2)) }
	for _, u := range interior(n.Scale[0], n.Offset[0]) {
		for _, v := range interior(n.Scale[1], n.Offset[1]) {
			col, row := cell(u*n.Scale[0]+n.Offset[0]), cell(v*n.Scale[1]+n.Offset[1])
			pts = append(pts, math3d.Vec3{X: cx - 5 + 10*u, Y: y, Z: -5 + 10*v})
			light = append(light, ((col+row)%2+2)%2 == 0)
		}
	}
	return pts, light
}

// checkCheckerPattern fails t unless the pixels img shows at checkerSamples' points split into the light and dark cells they should.
func checkCheckerPattern(t *testing.T, img *image.RGBA, cam *scene3d.Camera, cx, y float32, tr render3d.UVTransform) {
	t.Helper()
	pts, light := checkerSamples(cx, y, tr)
	if len(pts) < 8 {
		t.Fatalf("only %d sample points", len(pts))
	}
	lum := make([]int, len(pts))
	lo, hi := math.MaxInt, 0
	for i, p := range pts {
		x, yy := projectPoint(cam, p)
		c := img.RGBAAt(x, yy)
		lum[i] = int(c.R) + int(c.G) + int(c.B)
		lo, hi = min(lo, lum[i]), max(hi, lum[i])
	}
	if hi-lo < 150 {
		t.Fatalf("samples span luminance %d..%d, want both checker colors", lo, hi)
	}
	mid := (lo + hi) / 2
	wrong := 0
	for i := range pts {
		if (lum[i] > mid) != light[i] {
			wrong++
		}
	}
	if wrong > len(pts)/50 {
		t.Errorf("%d of %d samples show the wrong checker cell for UV transform %+v", wrong, len(pts), tr)
	}
}

func TestMaterialFromFileCarriesUVTransform(t *testing.T) {
	for _, tc := range []struct {
		name string
		uv   resource.UVSettings
		want render3d.UVTransform
		tri  bool
	}{
		{"unset", resource.UVSettings{}, render3d.UVTransform{}, false},
		{"scale and offset", resource.UVSettings{Scale: [2]float32{10, 4}, Offset: [2]float32{0.25, -0.5}}, render3d.UVTransform{Scale: [2]float32{10, 4}, Offset: [2]float32{0.25, -0.5}}, false},
		{"offset only", resource.UVSettings{Offset: [2]float32{0.5, 0.25}}, render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: [2]float32{0.5, 0.25}}, false},
		{"triplanar", resource.UVSettings{Triplanar: true}, render3d.UVTransform{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := scenemodel.MaterialFromFile(&resource.Material{UV: tc.uv})
			if m.UVTransform != tc.want {
				t.Errorf("UVTransform = %+v, want %+v", m.UVTransform, tc.want)
			}
			if m.Triplanar != tc.tri {
				t.Errorf("Triplanar = %v, want %v", m.Triplanar, tc.tri)
			}
			if tc.uv.Scale == [2]float32{} && m.UVTransform.Normalized().Scale != [2]float32{1, 1} {
				t.Errorf("unset scale normalizes to %v, want [1 1]", m.UVTransform.Normalized().Scale)
			}
		})
	}
}

// TestMaterialUVTransformKeepsMeshesShared checks that a material file's uv reaches every part drawn with it, primitive, CSG and glTF override alike, gives it a MaterialID of its own, and leaves the mesh shared with a part drawn without uv.
func TestMaterialUVTransformKeepsMeshesShared(t *testing.T) {
	fsys := uvAssetsFS(t, "uv:\n  scale: [10, 10]\n  offset: [0.25, 0]\n")
	fsys["models/crate.glb"] = &fstest.MapFile{Data: crateGLB(t)}
	built := buildUVScene(t, uvTilingSceneYAML+`      - id: plain
        z: 12
        scaleX: 10
        scaleZ: 10
        mesh: plane
        material: materials/plain.material.yaml
      - id: crate
        x: -8
        model: models/crate.glb
        material: materials/checker.material.yaml
`, fsys)
	want := render3d.UVTransform{Scale: [2]float32{10, 10}, Offset: [2]float32{0.25, 0}}
	parts := map[string]scenemodel.Part{}
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			parts[d.Object] = p
			if d.Object != "plain" && p.Material.UVTransform != want {
				t.Errorf("%s part UVTransform = %+v, want %+v", d.Object, p.Material.UVTransform, want)
			}
		}
	}
	floor, plain := parts["floor"], parts["plain"]
	if plain.Material.UVTransform != (render3d.UVTransform{}) {
		t.Errorf("plain part UVTransform = %+v, want none", plain.Material.UVTransform)
	}
	if floor.MaterialID == plain.MaterialID {
		t.Errorf("floor and plain share MaterialID %d although only one has uv", floor.MaterialID)
	}
	if floor.MeshID != plain.MeshID {
		t.Errorf("floor MeshID %d != plain MeshID %d, want the plane shared", floor.MeshID, plain.MeshID)
	}
}

// TestMaterialUVTransformTilesPrimitivesAndCSG draws a 10 by 10 plane and the top of a 10 by 10 CSG slab from above with material files whose uv scales and offsets the checker, and checks each cell lands where uv * scale + offset puts it.
func TestMaterialUVTransformTilesPrimitivesAndCSG(t *testing.T) {
	for _, tc := range []struct {
		name string
		uv   string
		tr   render3d.UVTransform
	}{
		{"none", "", render3d.UVTransform{}},
		{"scale", "uv:\n  scale: [10, 10]\n", render3d.UVTransform{Scale: [2]float32{10, 10}}},
		{"scale and offset", "uv:\n  scale: [10, 10]\n  offset: [0.25, 0]\n", render3d.UVTransform{Scale: [2]float32{10, 10}, Offset: [2]float32{0.25, 0}}},
		{"offset", "uv:\n  offset: [0.5, 0.25]\n", render3d.UVTransform{Offset: [2]float32{0.5, 0.25}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenemodel.ClearCSGCache()
			built := buildUVScene(t, uvTilingSceneYAML, uvAssetsFS(t, tc.uv))
			for _, s := range []struct {
				name  string
				cx, y float32
			}{{"plane", 0, 0}, {"csg", 12, 0.05}} {
				cam := topDownCamera(s.cx)
				img := renderUVScene(t, built, cam, scenemodel.ShadingUnlit)
				t.Run(s.name, func(t *testing.T) { checkCheckerPattern(t, img, cam, s.cx, s.y, tc.tr) })
			}
		})
	}
}

// TestMaterialUVTransformOnLightmappedPart draws a plane bound to a baked lightmap, which goes through render3d's PBR lightmap path, with the tiling material, and checks the checker is tiled there too.
func TestMaterialUVTransformOnLightmappedPart(t *testing.T) {
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	rgbm, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var lmPNG bytes.Buffer
	if err := png.Encode(&lmPNG, rgbm); err != nil {
		t.Fatal(err)
	}
	plane, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatal(err)
	}
	uv2, err := render3d.EncodeUV2Buffer(plane.UVs)
	if err != nil {
		t.Fatal(err)
	}
	sceneYAML := `version: 4
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
        material: materials/checker.material.yaml
        lightmap:
          static: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/uv.lightmap_0.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object: "floor", Atlas: "atlas0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1,
			UV2: render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/uv.uv2.bin", VertexCount: len(plane.UVs)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fsys := uvAssetsFS(t, "uv:\n  scale: [10, 10]\n  offset: [0.25, 0]\n")
	fsys["scenes/uv.scene.yaml"] = &fstest.MapFile{Data: []byte(sceneYAML)}
	fsys["scenes/uv.lightmaps.yaml"] = &fstest.MapFile{Data: sidecar}
	fsys["scenes/uv.lightmap_0.png"] = &fstest.MapFile{Data: lmPNG.Bytes()}
	fsys["scenes/uv.uv2.bin"] = &fstest.MapFile{Data: uv2}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{ScenePath: "scenes/uv.scene.yaml"})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("HasLightmaps() = false, want the floor lightmapped")
	}
	cam := topDownCamera(0)
	img := renderSceneCamera(t, built, cam, renderWidth, renderHeight)
	checkCheckerPattern(t, img, cam, 0, 0, render3d.UVTransform{Scale: [2]float32{10, 10}, Offset: [2]float32{0.25, 0}})
}

// TestMaterialUVTilingGoldenRender draws #3200's repro, the plane and the CSG slab with uv scale [10, 10] and offset [0.25, 0], lit from the front, and compares it with testdata/golden/material_uv_tiling.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestMaterialUVTilingGoldenRender(t *testing.T) {
	scenemodel.ClearCSGCache()
	built := buildUVScene(t, uvTilingSceneYAML, uvAssetsFS(t, "uv:\n  scale: [10, 10]\n  offset: [0.25, 0]\n"))
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 6, Y: 16, Z: 17}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 60)
	cam.LookAt(math3d.Vec3{X: 6, Z: 0.5}, math3d.Vec3Up())
	img := renderUVScene(t, built, cam, scenemodel.ShadingLit)
	assertReference(t, gametest.GoldenPath("", "material_uv_tiling"), img)
}
