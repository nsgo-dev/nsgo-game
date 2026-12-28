package scenemodel_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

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

// encodeNormal writes the tangent-space normal n into a normal map texel, X in red, Y (up the image) in green and Z in blue.
func encodeNormal(n math3d.Vec3) color.NRGBA {
	n = n.Norm()
	ch := func(v float32) uint8 { return uint8(math.Round(float64((v*0.5 + 0.5) * 255))) }
	return color.NRGBA{R: ch(n.X), G: ch(n.Y), B: ch(n.Z), A: 255}
}

// tiltedNormalMap is a 4 by 4 normal map whose every texel holds n.
func tiltedNormalMap(n math3d.Vec3) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	c := encodeNormal(n)
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// bricksNormalMap is a 64 by 64 normal map of raised bricks, two rows of two bricks offset by half a brick, with bevelled edges that face out of each brick and flat mortar between them.
func bricksNormalMap() *image.NRGBA {
	const size, rowH, brickW, mortar, bevel = 64, 32, 32, 2, 5
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		row := y / rowH
		by := y % rowH
		for x := range size {
			bx := (x + row*brickW/2) % brickW
			n := math3d.Vec3{Z: 1}
			inMortar := by < mortar || bx < mortar
			if !inMortar {
				// Distances to the brick's top, bottom, left and right edges inside the mortar.
				top, bottom, left, right := by-mortar, rowH-1-by, bx-mortar, brickW-1-bx
				switch min(top, bottom, left, right) {
				case top:
					if top < bevel {
						n = math3d.Vec3{Y: 1, Z: 1}
					}
				case bottom:
					if bottom < bevel {
						n = math3d.Vec3{Y: -1, Z: 1}
					}
				case left:
					if left < bevel {
						n = math3d.Vec3{X: -1, Z: 1}
					}
				case right:
					if right < bevel {
						n = math3d.Vec3{X: 1, Z: 1}
					}
				}
			}
			img.SetNRGBA(x, y, encodeNormal(n))
		}
	}
	return img
}

// normalMapFS is a project holding materials/bricks.material.yaml, a grey surface with textures/normal.png as its normal map at scale (omitted when scale is ""), and materials/plain.material.yaml, the same surface without one.
func normalMapFS(t testing.TB, normal image.Image, scale string) fstest.MapFS {
	t.Helper()
	var png bytes.Buffer
	writePNG(t, &png, normal)
	bricks := "type: material\nversion: 1\nname: Bricks\nbaseColor: '#b0b0b0'\nroughness: 0.6\nnormalMap:\n  texture: textures/normal.png\n"
	if scale != "" {
		bricks += "  scale: " + scale + "\n"
	}
	return fstest.MapFS{
		"textures/normal.png":            {Data: png.Bytes()},
		"materials/bricks.material.yaml": {Data: []byte(bricks)},
		"materials/plain.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: Plain\nbaseColor: '#b0b0b0'\nroughness: 0.6\n")},
	}
}

// normalMapSceneYAML is issue #3213's repro: a box turned by rotY under a directional light, drawn with material.
func normalMapSceneYAML(material string, rotY float32) string {
	return fmt.Sprintf(`version: 4
name: NormalMap
layers:
  - name: level
    objects:
      - id: sun
        rotX: -0.8
        rotY: 0.4
        light:
          kind: directional
      - id: wall
        mesh: box
        rotY: %g
        material: %s
`, rotY, material)
}

// buildYAML parses scene and builds it against fsys.
func buildYAML(t testing.TB, scene string, fsys fstest.MapFS) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// normalMapLight is the single directional light the normal map renders use, with no ambient light, so every shade comes from the perturbed normal.
func normalMapLight(dir math3d.Vec3) render3d.LightRig {
	return render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: dir.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 3}}}
}

// renderView draws built with a Renderer on a w by h software GPU from cam under lights and returns the image.
func renderView(t testing.TB, built *scenemodel.Built, cam *scene3d.Camera, lights render3d.LightRig, w, h int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r := newTestRenderer(t, sr.Device(), built, scenemodel.RendererOptions{Label: "normalmap"})
	return drawView(t, sr, r, cam, lights)
}

// newTestRenderer creates a Renderer of built on dev with opts and closes it when the test ends.
func newTestRenderer(t testing.TB, dev *gpu.Device, built *scenemodel.Built, opts scenemodel.RendererOptions) *scenemodel.Renderer {
	t.Helper()
	r, err := scenemodel.NewRenderer(nil, dev, built, opts)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return r
}

// drawView prepares and draws r on sr from cam under lights and returns the image.
func drawView(t testing.TB, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera, lights render3d.LightRig) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "normalmap",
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

// wallCamera looks at the repro's box from the front, a little above and to the right, so three faces show.
func wallCamera(w, h int) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.2, Y: 1.1, Z: 2.2}, math3d.DegToRad(40), float32(w)/float32(h), 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

// wallLight comes from the upper left front, as the repro's sun does.
var wallLight = normalMapLight(math3d.Vec3{X: 0.5, Y: -0.8, Z: -0.6})

// imageDiff returns how many pixels of a and b differ by more than 4 in any channel, and the sum of every channel's absolute difference.
func imageDiff(a, b *image.RGBA) (pixels int, total int) {
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			ca, cb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			d := 0
			for _, v := range [...]int{int(ca.R) - int(cb.R), int(ca.G) - int(cb.G), int(ca.B) - int(cb.B)} {
				v = max(v, -v)
				total += v
				d = max(d, v)
			}
			if d > 4 {
				pixels++
			}
		}
	}
	return pixels, total
}

// pixelLuma is the green channel of img at (x, y), which the grey surfaces render in.
func pixelLuma(img *image.RGBA, x, y int) int { return int(img.RGBAAt(x, y).G) }

// checkTangentFrame checks that every vertex of m has a unit tangent along increasing U and a bitangent, cross(normal, tangent) * W, pointing up the image, toward decreasing V, as glTF's normal maps expect.
func checkTangentFrame(t *testing.T, name string, m render3d.Mesh) {
	t.Helper()
	if len(m.Tangents) != len(m.Positions) {
		t.Fatalf("%s: %d tangents for %d positions", name, len(m.Tangents), len(m.Positions))
	}
	bad := 0
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		e1, e2 := m.Positions[b].Sub(m.Positions[a]), m.Positions[c].Sub(m.Positions[a])
		du1, dv1 := m.UVs[b].X-m.UVs[a].X, m.UVs[b].Y-m.UVs[a].Y
		du2, dv2 := m.UVs[c].X-m.UVs[a].X, m.UVs[c].Y-m.UVs[a].Y
		det := du1*dv2 - du2*dv1
		if math.Abs(float64(det)) < 1e-9 {
			continue
		}
		dpdu := e1.Scale(dv2 / det).Sub(e2.Scale(dv1 / det))
		dpdv := e2.Scale(du1 / det).Sub(e1.Scale(du2 / det))
		for _, v := range [3]uint32{a, b, c} {
			tg := m.Tangents[v]
			tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
			bit := m.Normals[v].Cross(tan).Scale(tg.W)
			if math.Abs(float64(tan.Len()-1)) > 1e-3 || tan.Dot(dpdu) <= 0 || bit.Dot(dpdv) >= 0 {
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d triangle corners have a tangent frame that does not follow U right and V down", name, bad)
	}
}

// TestBuildGivesNormalMappedPartsTangents checks that Build gives every normal-mapped part with UVs one tangent per position, generated for primitive shapes, CSG parts and glTF primitives without TANGENT and copied from a glTF primitive's TANGENT, and leaves parts without a normal map as they were (#3213).
func TestBuildGivesNormalMappedPartsTangents(t *testing.T) {
	fsys := normalMapFS(t, bricksNormalMap(), "")
	scene := `version: 2
layers:
  - name: level
    objects:
      - id: bumpy
        mesh: box
        material: materials/bricks.material.yaml
      - id: smooth
        mesh: box
        material: materials/plain.material.yaml
      - id: ball
        mesh: sphere
        material: materials/bricks.material.yaml
      - id: carved
        csg: {op: union}
        children:
          - id: block
            csg: {shape: box, size: [2, 1, 1]}
            material: materials/bricks.material.yaml
          - id: notch
            csg: {shape: box, size: [0.6, 0.6, 2], op: subtract}
            material: materials/bricks.material.yaml
            y: 0.5
`
	scenemodel.ClearCSGCache()
	built := buildYAML(t, scene, fsys)
	parts := map[string]*scenemodel.Part{}
	for _, d := range built.Drawables {
		parts[d.Object] = &d.Parts[0]
	}
	bumpy, smooth := parts["bumpy"], parts["smooth"]
	checkTangentFrame(t, "normal-mapped box", bumpy.Mesh)
	checkTangentFrame(t, "normal-mapped sphere", parts["ball"].Mesh)
	// The sphere's UVs nowhere mirror, so every vertex, the poles' included, has the same handedness (#4047).
	for i, tg := range parts["ball"].Mesh.Tangents {
		if tg.W != 1 {
			t.Errorf("sphere vertex %d at %v has W = %v, want 1", i, parts["ball"].Mesh.Positions[i], tg.W)
		}
	}
	if len(smooth.Mesh.Tangents) != 0 {
		t.Errorf("box without a normal map has %d tangents, want none", len(smooth.Mesh.Tangents))
	}
	if bumpy.MeshID == smooth.MeshID {
		t.Errorf("the box with tangents and the box without share MeshID %d", bumpy.MeshID)
	}
	carved := parts["carved"]
	if carved == nil {
		t.Fatal("no drawable for the CSG object")
	}
	if len(carved.Mesh.Tangents) != len(carved.Mesh.Positions) {
		t.Errorf("CSG part has %d tangents for %d positions", len(carved.Mesh.Tangents), len(carved.Mesh.Positions))
	}

	// A glTF primitive without TANGENT gets generated tangents; one with TANGENT keeps them as written.
	doc, err := gltf.Load(crateGLB(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range doc.Materials {
		doc.Materials[i].NormalTexture = &gltf.TextureRef{TextureIndex: 0, Scale: 1}
	}
	gltfScene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "crate", Model: "models/crate.glb"}}}},
	}
	buildCrate := func() *scenemodel.Part {
		t.Helper()
		b, err := scenemodel.Build(gltfScene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		for _, d := range b.Drawables {
			if d.Node.Name == "Crate" {
				return &d.Parts[0]
			}
		}
		t.Fatal("no Crate drawable")
		return nil
	}
	checkTangentFrame(t, "glTF primitive without TANGENT", buildCrate().Mesh)

	prim := &doc.Meshes[0].Primitives[0]
	written := make([]math3d.Vec4, len(prim.Positions))
	for i := range written {
		written[i] = math3d.Vec4{X: 0, Y: 0, Z: 1, W: -1}
	}
	prim.Tangents = written
	crate := buildCrate()
	if !slices.Equal(crate.Mesh.Tangents, written) {
		t.Errorf("glTF primitive's TANGENT was not kept as written")
	}
}

// TestNormalMapLightsFromTheLightsSide renders each face of a normal-mapped box head on, its normal map tilted toward the image's right and then its top, lit from either side, and checks that the side the map tilts toward is brighter, on every face, which pins the tangent's direction and handedness (#3213). It does so for the plain box, for a material whose uv.scale mirrors U or V, and for a box mirrored by a negative scale, where the image's right and top run the other way.
func TestNormalMapLightsFromTheLightsSide(t *testing.T) {
	const size = 24
	// The box's faces: outward normal, and the directions the image's right (U) and top (against V) run along, as primitive.go lays them out.
	faces := []struct{ n, right, up math3d.Vec3 }{
		{math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}},
		{math3d.Vec3{X: -1}, math3d.Vec3{Z: 1}, math3d.Vec3{Y: 1}},
		{math3d.Vec3{Y: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}},
		{math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}},
		{math3d.Vec3{Z: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}},
		{math3d.Vec3{Z: -1}, math3d.Vec3{X: -1}, math3d.Vec3{Y: 1}},
	}
	tilts := []struct {
		name string
		n    math3d.Vec3
		side func(right, up math3d.Vec3) math3d.Vec3
	}{
		{"right", math3d.Vec3{X: 0.6, Z: 0.8}, func(r, _ math3d.Vec3) math3d.Vec3 { return r }},
		{"up", math3d.Vec3{Y: 0.6, Z: 0.8}, func(_, u math3d.Vec3) math3d.Vec3 { return u }},
	}
	variants := []struct {
		name string
		// uv is appended to the material file; mirrorX scales the box by -1 along X.
		uv      string
		su, sv  float32
		mirrorX bool
	}{
		{name: "plain", su: 1, sv: 1},
		{name: "uv scale [-1, 1]", uv: "uv:\n  scale: [-1, 1]\n", su: -1, sv: 1},
		{name: "uv scale [1, -1]", uv: "uv:\n  scale: [1, -1]\n", su: 1, sv: -1},
		{name: "mirrored", su: 1, sv: 1, mirrorX: true},
	}
	for _, v := range variants {
		mirror := func(p math3d.Vec3) math3d.Vec3 {
			if v.mirrorX {
				p.X = -p.X
			}
			return p
		}
		scene := normalMapSceneYAML("materials/bricks.material.yaml", 0)
		if v.mirrorX {
			scene += "        scaleX: -1\n"
		}
		for _, tilt := range tilts {
			fsys := normalMapFS(t, tiltedNormalMap(tilt.n), "")
			mf := fsys["materials/bricks.material.yaml"]
			mf.Data = append(slices.Clone(mf.Data), v.uv...)
			built := buildYAML(t, scene, fsys)
			for _, f := range faces {
				n, right, up := mirror(f.n), mirror(f.right).Scale(v.su), mirror(f.up).Scale(v.sv)
				cam := scene3d.NewPerspectiveCamera(n.Scale(2.5), math3d.DegToRad(30), 1, 0.1, 10)
				cam.LookAt(n.Scale(0.5), up)
				side := tilt.side(right, up)
				toward := renderView(t, built, cam, normalMapLight(n.Add(side.Scale(0.9)).Scale(-1)), size, size)
				away := renderView(t, built, cam, normalMapLight(n.Sub(side.Scale(0.9)).Scale(-1)), size, size)
				lt, la := pixelLuma(toward, size/2, size/2), pixelLuma(away, size/2, size/2)
				if lt <= la+20 {
					t.Errorf("%s, face %v tilted %s: lit from the tilt's side %d, from the other side %d; want the tilt's side clearly brighter", v.name, n, tilt.name, lt, la)
				}
			}
		}
	}
}

// TestNormalMapRendersThroughRenderer draws the repro's box, a CSG shape and the DamagedHelmet with their normal maps through scenemodel.Renderer on the software GPU, compares each with its golden image, and checks it differs visibly from the same scene without the normal map (#3213).
func TestNormalMapRendersThroughRenderer(t *testing.T) {
	const w, h = 128, 96
	fsys := normalMapFS(t, bricksNormalMap(), "")
	t.Run("box", func(t *testing.T) {
		bumpy := renderView(t, buildYAML(t, normalMapSceneYAML("materials/bricks.material.yaml", 0.6), fsys), wallCamera(w, h), wallLight, w, h)
		flat := renderView(t, buildYAML(t, normalMapSceneYAML("materials/plain.material.yaml", 0.6), fsys), wallCamera(w, h), wallLight, w, h)
		assertReference(t, gametest.GoldenPath("", "normal_map_box"), bumpy)
		if px, _ := imageDiff(bumpy, flat); px < 300 {
			t.Errorf("normal-mapped box differs from the plain one in %d pixels, want the bricks to show", px)
		}
	})
	t.Run("csg", func(t *testing.T) {
		scenemodel.ClearCSGCache()
		scene := func(material string) string {
			return fmt.Sprintf(`version: 4
layers:
  - name: level
    objects:
      - id: carved
        rotY: 0.6
        csg: {op: union}
        children:
          - id: block
            csg: {shape: box, size: [1.2, 1, 1]}
            material: %[1]s
          - id: notch
            csg: {shape: cylinder, radius: 0.3, height: 2, op: subtract}
            material: %[1]s
            rotX: 1.5708
            y: 0.5
`, material)
		}
		bumpy := renderView(t, buildYAML(t, scene("materials/bricks.material.yaml"), fsys), wallCamera(w, h), wallLight, w, h)
		flat := renderView(t, buildYAML(t, scene("materials/plain.material.yaml"), fsys), wallCamera(w, h), wallLight, w, h)
		assertReference(t, gametest.GoldenPath("", "normal_map_csg"), bumpy)
		if px, _ := imageDiff(bumpy, flat); px < 300 {
			t.Errorf("normal-mapped CSG shape differs from the plain one in %d pixels, want the bricks to show", px)
		}
	})
	t.Run("helmet", func(t *testing.T) {
		dir := filepath.Join("..", "render3d", "testdata", "damagedhelmet", "glTF")
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			t.Skipf("DamagedHelmet fixture %s is not in this copy of the module", dir)
		}
		scene := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "helmet", Model: "DamagedHelmet.gltf"}}}},
		}
		assets := scenemodel.NewAssets(os.DirFS(dir))
		doc, err := assets.Model("DamagedHelmet.gltf")
		if err != nil {
			t.Fatal(err)
		}
		build := func() *scenemodel.Built {
			b, err := scenemodel.Build(scene, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			return b
		}
		// The helmet's visor and hoses face -Z as Build places the model.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.5, Y: 0.3, Z: -2.1}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 20)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		light := normalMapLight(math3d.Vec3{X: -0.6, Y: -0.5, Z: 1})
		withMap := build()
		if withMap.Drawables[0].Parts[0].Material.NormalTexture == nil {
			t.Fatal("DamagedHelmet lost its normal texture")
		}
		bumpy := renderView(t, withMap, cam, light, w, h)
		doc.Materials[0].NormalTexture = nil
		flat := renderView(t, build(), cam, light, w, h)
		assertReference(t, gametest.GoldenPath("", "normal_map_helmet"), bumpy)
		if px, _ := imageDiff(bumpy, flat); px < 300 {
			t.Errorf("DamagedHelmet with its normal map differs from the one without in %d pixels, want its panels to show", px)
		}
	})
}

// TestNormalMapScale checks that a normal map at scale 0 renders exactly as no normal map, and that scale 2 moves the image further from the plain surface than scale 1 does, with a gently tilted map that stays clear of saturation (#3213).
func TestNormalMapScale(t *testing.T) {
	const w, h = 96, 72
	render := func(material, scale string) *image.RGBA {
		t.Helper()
		fsys := normalMapFS(t, tiltedNormalMap(math3d.Vec3{X: 0.2, Y: 0.1, Z: 1}), scale)
		return renderView(t, buildYAML(t, normalMapSceneYAML(material, 0.6), fsys), wallCamera(w, h), wallLight, w, h)
	}
	flat := render("materials/plain.material.yaml", "")
	if px, _ := imageDiff(render("materials/bricks.material.yaml", "0"), flat); px != 0 {
		t.Errorf("scale 0 differs from no normal map in %d pixels, want none", px)
	}
	_, one := imageDiff(render("materials/bricks.material.yaml", "1"), flat)
	_, two := imageDiff(render("materials/bricks.material.yaml", "2"), flat)
	if one == 0 || two <= one*3/2 {
		t.Errorf("total difference from the plain box: scale 1 %d, scale 2 %d; want scale 2 clearly stronger", one, two)
	}
}

// TestNormalMapAsyncUploadMatchesSync adds a box whose material has a base color texture and a normal map to a Renderer that uploads through a render3d.Uploader, so the normal-mapped bind group is made when the base color texture lands, and checks that it draws exactly as the synchronous upload does (#3213).
func TestNormalMapAsyncUploadMatchesSync(t *testing.T) {
	const w, h = 96, 72
	fsys := normalMapFS(t, bricksNormalMap(), "")
	var base bytes.Buffer
	writePNG(t, &base, tiltedNormalMap(math3d.Vec3{X: 0.3, Y: -0.2, Z: 1}))
	fsys["textures/base.png"] = &fstest.MapFile{Data: base.Bytes()}
	fsys["materials/textured.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Textured\nbaseColor: '#ffffff'\ntexture: textures/base.png\nroughness: 0.6\nnormalMap:\n  texture: textures/normal.png\n")}
	scene := normalMapSceneYAML("materials/textured.material.yaml", 0.6)
	cam := wallCamera(w, h)

	sync := renderView(t, buildYAML(t, scene, fsys), cam, wallLight, w, h)

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	u := render3d.NewUploader(nil, dev, render3d.UploaderOptions{BytesPerFrame: 512, ChunkBytes: 256, Workers: 2})
	t.Cleanup(func() { _ = u.Close() })
	empty, err := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build empty base: %v", err)
	}
	r := newTestRenderer(t, dev, empty, scenemodel.RendererOptions{Label: "normalmap.async", Uploader: u})
	hd, err := r.Add(buildYAML(t, scene, fsys))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !hd.Ready() && hd.Err() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the uploader (pending=%d)", u.Pending())
		}
		u.Step()
		time.Sleep(time.Millisecond)
	}
	if err := hd.Err(); err != nil {
		t.Fatalf("async handle: %v", err)
	}
	async := drawView(t, sr, r, cam, wallLight)
	if px, _ := imageDiff(async, sync); px != 0 {
		t.Errorf("the asynchronously uploaded normal-mapped box differs from the synchronous one in %d pixels, want none", px)
	}
}

// TestNormalMapUnlitDrawsThePlainPipeline checks that under ShadingUnlit a normal-mapped box falls back to the plain unlit pipeline and draws exactly as the same box without a normal map (#3213).
func TestNormalMapUnlitDrawsThePlainPipeline(t *testing.T) {
	const w, h = 96, 72
	fsys := normalMapFS(t, bricksNormalMap(), "")
	unlit := func(material string) *image.RGBA {
		t.Helper()
		sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
		t.Cleanup(sr.Close)
		r := newTestRenderer(t, sr.Device(), buildYAML(t, normalMapSceneYAML(material, 0.6), fsys), scenemodel.RendererOptions{Label: "normalmap.unlit"})
		if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
			t.Fatalf("SetShading: %v", err)
		}
		return drawView(t, sr, r, wallCamera(w, h), wallLight)
	}
	bumpy, flat := unlit("materials/bricks.material.yaml"), unlit("materials/plain.material.yaml")
	if px, _ := imageDiff(bumpy, flat); px != 0 {
		t.Errorf("unlit normal-mapped box differs from the plain one in %d pixels, want none", px)
	}
}

// TestNormalMapWithPBRMapsAndObjectIDAOV checks that normal mapping preserves the metallic-roughness, occlusion and emissive bindings (0-7) and does not disturb ObjectID in visibility.z (#3212, #3213).
func TestNormalMapWithPBRMapsAndObjectIDAOV(t *testing.T) {
	const w, h = 96, 72
	fsys := normalMapFS(t, bricksNormalMap(), "")
	var ormBuf, emBuf bytes.Buffer
	ormImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	emImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			// High occlusion (R=255), low roughness (G=64), dielectric (B=0).
			ormImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 64, B: 0, A: 255})
			// Distinct green emission so the emissive binding is verified alongside the normal map.
			emImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 180, B: 0, A: 255})
		}
	}
	writePNG(t, &ormBuf, ormImg)
	writePNG(t, &emBuf, emImg)
	fsys["textures/orm.png"] = &fstest.MapFile{Data: ormBuf.Bytes()}
	fsys["textures/emissive.png"] = &fstest.MapFile{Data: emBuf.Bytes()}
	fsys["materials/pbr_normal.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: PBRNormal\nbaseColor: '#b0b0b0'\nmetallic: 1\nroughness: 1\nemissive: '#ffffff'\normMap: textures/orm.png\nemissiveMap:\n  texture: textures/emissive.png\nnormalMap:\n  texture: textures/normal.png\n  scale: 1\n")}
	fsys["materials/pbr_plain.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: PBRPlain\nbaseColor: '#b0b0b0'\nmetallic: 1\nroughness: 1\nemissive: '#ffffff'\normMap: textures/orm.png\nemissiveMap:\n  texture: textures/emissive.png\n")}

	cam := wallCamera(w, h)
	bumpyBuilt := buildYAML(t, normalMapSceneYAML("materials/pbr_normal.material.yaml", 0.6), fsys)
	plainBuilt := buildYAML(t, normalMapSceneYAML("materials/pbr_plain.material.yaml", 0.6), fsys)
	bumpy := renderView(t, bumpyBuilt, cam, wallLight, w, h)
	plain := renderView(t, plainBuilt, cam, wallLight, w, h)
	if px, _ := imageDiff(bumpy, plain); px < 200 {
		t.Errorf("normal-mapped PBR box differs from plain PBR box in %d pixels, want visible relief", px)
	}
	// Verify emissive map is active on the normal-mapped surface: green channel exceeds red on the box center.
	center := bumpy.RGBAAt(w/2, h/2)
	if int(center.G) <= int(center.R)+20 {
		t.Errorf("center pixel %v lacks green emissive tint on normal-mapped PBR material", center)
	}

	// Verify ShadingObjectID AOV is intact for normal-mapped objects.
	renderID := func(built *scenemodel.Built) *image.RGBA {
		t.Helper()
		sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
		t.Cleanup(sr.Close)
		r := newTestRenderer(t, sr.Device(), built, scenemodel.RendererOptions{Label: "normalmap.id"})
		if err := r.SetShading(scenemodel.ShadingObjectID); err != nil {
			t.Fatalf("SetShading: %v", err)
		}
		return drawView(t, sr, r, cam, wallLight)
	}
	if px, _ := imageDiff(renderID(bumpyBuilt), renderID(plainBuilt)); px != 0 {
		t.Errorf("ShadingObjectID differs between normal-mapped and plain box in %d pixels, want none", px)
	}
}

// TestNormalMapDoubleSidedBackFace checks that on the back face of a double-sided plane, the tangent frame flips with the geometric normal (glTF 2.0) so bumps light from the light's side (#3213).
func TestNormalMapDoubleSidedBackFace(t *testing.T) {
	const size = 24
	// Plane lies in XZ facing +Y; U runs along +X, V runs along +Z, so image-up (-V) is -Z.
	// On the back face (-Y), the flipped frame has -N=(0,-1,0), -T=(-1,0,0), -B=(0,0,+1).
	// A normal map tilted toward +X (+T) tilts toward -X on the back face.
	fsys := normalMapFS(t, tiltedNormalMap(math3d.Vec3{X: 0.6, Z: 0.8}), "")
	mf := fsys["materials/bricks.material.yaml"]
	mf.Data = append(slices.Clone(mf.Data), "doubleSided: true\n"...)
	scene := `version: 4
name: DoubleSidedBack
layers:
  - name: level
    objects:
      - id: sheet
        mesh: plane
        material: materials/bricks.material.yaml
`
	built := buildYAML(t, scene, fsys)
	// Look up at the back face of the plane from below (-Y).
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: -2.0}, math3d.DegToRad(30), 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: 1})
	// Light coming from the -X side (shining toward +X, +Y) hits the flipped normal (-0.6, -0.8, 0) more directly than light from +X.
	fromNegX := renderView(t, built, cam, normalMapLight(math3d.Vec3{X: 0.9, Y: 1}), size, size)
	fromPosX := renderView(t, built, cam, normalMapLight(math3d.Vec3{X: -0.9, Y: 1}), size, size)
	lt, la := pixelLuma(fromNegX, size/2, size/2), pixelLuma(fromPosX, size/2, size/2)
	if lt <= la+20 {
		t.Errorf("double-sided back face: lit from flipped tilt side %d, opposite side %d; want flipped tilt side brighter", lt, la)
	}
}

// TestNormalMapNonFiniteScaleAndUnlitMaterial checks that NaN/Inf NormalScale disables perturbation safely (matching scale 0) and that an unlit material with a normal map draws identically to an unlit material without one (#3213).
func TestNormalMapNonFiniteScaleAndUnlitMaterial(t *testing.T) {
	const w, h = 64, 48
	fsys := normalMapFS(t, bricksNormalMap(), "1")
	cam := wallCamera(w, h)
	plain := renderView(t, buildYAML(t, normalMapSceneYAML("materials/plain.material.yaml", 0.6), fsys), cam, wallLight, w, h)

	for name, scale := range map[string]float32{
		"NaN":  float32(math.NaN()),
		"+Inf": float32(math.Inf(1)),
		"-Inf": float32(math.Inf(-1)),
	} {
		built := buildYAML(t, normalMapSceneYAML("materials/bricks.material.yaml", 0.6), fsys)
		built.Drawables[0].Parts[0].Material.NormalScale = scale
		got := renderView(t, built, cam, wallLight, w, h)
		if px, _ := imageDiff(got, plain); px != 0 {
			t.Errorf("NormalScale=%s differs from plain surface in %d pixels, want 0", name, px)
		}
	}

	fsys["materials/unlit_normal.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: UnlitNormal\nbaseColor: '#b0b0b0'\nunlit: true\nnormalMap:\n  texture: textures/normal.png\n  scale: 1\n")}
	fsys["materials/unlit_plain.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: UnlitPlain\nbaseColor: '#b0b0b0'\nunlit: true\n")}
	unlitNormal := renderView(t, buildYAML(t, normalMapSceneYAML("materials/unlit_normal.material.yaml", 0.6), fsys), cam, wallLight, w, h)
	unlitPlain := renderView(t, buildYAML(t, normalMapSceneYAML("materials/unlit_plain.material.yaml", 0.6), fsys), cam, wallLight, w, h)
	if px, _ := imageDiff(unlitNormal, unlitPlain); px != 0 {
		t.Errorf("unlit material with normalMap differs from unlit plain in %d pixels, want 0", px)
	}
}

// TestNormalMapDegenerateTangentFallsBackWithoutNaN checks that zeroed tangents fall back to the geometric normal cleanly instead of producing NaN pixels (#3213).
func TestNormalMapDegenerateTangentFallsBackWithoutNaN(t *testing.T) {
	const w, h = 64, 48
	fsys := normalMapFS(t, bricksNormalMap(), "1")
	cam := wallCamera(w, h)
	plain := renderView(t, buildYAML(t, normalMapSceneYAML("materials/plain.material.yaml", 0.6), fsys), cam, wallLight, w, h)
	built := buildYAML(t, normalMapSceneYAML("materials/bricks.material.yaml", 0.6), fsys)
	for i := range built.Drawables[0].Parts[0].Mesh.Tangents {
		built.Drawables[0].Parts[0].Mesh.Tangents[i] = math3d.Vec4{}
	}
	got := renderView(t, built, cam, wallLight, w, h)
	if px, _ := imageDiff(got, plain); px != 0 {
		t.Errorf("zero-tangent normal-mapped box differs from plain box in %d pixels, want geometric-normal fallback", px)
	}
}

// TestNormalMapOnlyAsyncUploadMatchesSync verifies that a material whose only texture is a normal map streams asynchronously through render3d.Uploader and draws pixel-identical to synchronous upload (#3213).
func TestNormalMapOnlyAsyncUploadMatchesSync(t *testing.T) {
	const w, h = 96, 72
	fsys := normalMapFS(t, bricksNormalMap(), "1")
	scene := normalMapSceneYAML("materials/bricks.material.yaml", 0.6)
	cam := wallCamera(w, h)

	syncImg := renderView(t, buildYAML(t, scene, fsys), cam, wallLight, w, h)

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	u := render3d.NewUploader(nil, dev, render3d.UploaderOptions{BytesPerFrame: 512, ChunkBytes: 256, Workers: 2})
	t.Cleanup(func() { _ = u.Close() })
	empty, err := scenemodel.Build(&sceneformat.SceneDoc{Version: 2}, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build empty base: %v", err)
	}
	r := newTestRenderer(t, dev, empty, scenemodel.RendererOptions{Label: "normalmap.async.only", Uploader: u})
	hd, err := r.Add(buildYAML(t, scene, fsys))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !hd.Ready() && hd.Err() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the uploader (pending=%d)", u.Pending())
		}
		u.Step()
		time.Sleep(time.Millisecond)
	}
	if err := hd.Err(); err != nil {
		t.Fatalf("async handle: %v", err)
	}
	asyncImg := drawView(t, sr, r, cam, wallLight)
	if px, _ := imageDiff(asyncImg, syncImg); px != 0 {
		t.Errorf("normal-map-only async upload differs from sync in %d pixels, want 0", px)
	}
}

// BenchmarkPosedMeshMorphNormalMap measures a frame of blend-shape animation on a normal-mapped part of character size (about 20k vertices, 40k triangles): each weight change makes PosedMesh, like Renderer, blend the shape and regenerate its MikkTSpace tangents (#4047).
func BenchmarkPosedMeshMorphNormalMap(b *testing.B) {
	built := buildYAML(b, "version: 2\nlayers:\n  - name: level\n    objects:\n      - id: face\n        mesh: box\n        material: materials/bricks.material.yaml\n", normalMapFS(b, bricksNormalMap(), ""))
	d := built.Drawables[0]
	const side = 141
	var m render3d.Mesh
	delta := make([]math3d.Vec3, 0, side*side)
	for r := range side {
		for c := range side {
			u, v := float32(c)/(side-1), float32(r)/(side-1)
			z := 0.1 * float32(math.Sin(float64(6*u))*math.Cos(float64(4*v)))
			m.Positions = append(m.Positions, math3d.Vec3{X: u, Y: -v, Z: z})
			m.UVs = append(m.UVs, math3d.Vec2{X: u, Y: v})
			delta = append(delta, math3d.Vec3{Z: 0.05 * float32(math.Cos(float64(5*u)))})
		}
	}
	for r := range side - 1 {
		for c := range side - 1 {
			a := uint32(r*side + c)
			m.Indices = append(m.Indices, a, a+side, a+1, a+1, a+side, a+side+1)
		}
	}
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		b.Fatal(err)
	}
	d.Parts[0].Mesh = m
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "smile", Positions: delta}}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	w := float32(0)
	for b.Loop() {
		w += 0.01
		if err := d.SetMorphWeights([]float32{w}); err != nil {
			b.Fatal(err)
		}
		if posed, _ := d.PosedMesh(0); len(posed.Tangents) != len(m.Positions) {
			b.Fatalf("posed mesh has %d tangents for %d vertices", len(posed.Tangents), len(m.Positions))
		}
	}
}

// mirroredSheet is a curved 4 by 2 sheet facing +Z, cols by rows cells, whose left half maps U along +X and whose right half mirrors it, U along -X, meeting at x = 0 on vertices duplicated per half, as glTF exporters write mirrored UVs; V runs down the image, toward -Y.
func mirroredSheet(cols, rows int) render3d.Mesh {
	var m render3d.Mesh
	for half := range 2 {
		base := uint32(len(m.Positions))
		for r := 0; r <= rows; r++ {
			for c := 0; c <= cols/2; c++ {
				x := 2 * float32(c+half*cols/2-cols/2) / float32(cols/2) // -2..0 on the left, 0..2 on the right
				y := 2 * float32(r) / float32(rows)
				z := 0.25 * float32(math.Cos(float64(x))*math.Sin(float64(y)))
				dzdx := -0.25 * float32(math.Sin(float64(x))*math.Sin(float64(y)))
				dzdy := 0.25 * float32(math.Cos(float64(x))*math.Cos(float64(y)))
				u := (x + 2) / 2
				if half == 1 {
					u = (2 - x) / 2
				}
				m.Positions = append(m.Positions, math3d.Vec3{X: x, Y: y, Z: z})
				m.Normals = append(m.Normals, math3d.Vec3{X: -dzdx, Y: -dzdy, Z: 1}.Norm())
				m.UVs = append(m.UVs, math3d.Vec2{X: u, Y: 1 - y/2})
			}
		}
		stride := uint32(cols/2 + 1)
		for r := range uint32(rows) {
			for c := range uint32(cols / 2) {
				a := base + r*stride + c
				m.Indices = append(m.Indices, a, a+1, a+stride+1, a, a+stride+1, a+stride)
			}
		}
	}
	return m
}

// TestNormalMapMikkTSpaceBakeRendersSourceNormals checks the whole path a glTF primitive without TANGENT takes, from tangent generation in Build through the tangent upload to the normal-mapped shader's frame: a normal map baked in MikkTSpace from a normal field, here a constant detail normal, renders like the field itself on a mirrored-UV sheet, and would not if the green channel or the handedness of the mirrored half were wrong (#4047).
func TestNormalMapMikkTSpaceBakeRendersSourceNormals(t *testing.T) {
	const w, h = 128, 64
	detail := math3d.Vec3{X: 0.45, Y: 0.4, Z: 0.8}
	enc := encodeNormal(detail)
	dec := func(c uint8) float32 { return float32(c)/255*2 - 1 }
	d := math3d.Vec3{X: dec(enc.R), Y: dec(enc.G), Z: dec(enc.B)}.Norm()

	sheet := mirroredSheet(32, 16)
	frame := sheet
	if err := frame.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	// source is the field the map was baked from: the detail normal in each vertex's MikkTSpace frame, built as the shader builds it. flipped is the same with the mirrored half's handedness ignored.
	source, flipped := sheet, sheet
	source.Normals = make([]math3d.Vec3, len(sheet.Normals))
	flipped.Normals = make([]math3d.Vec3, len(sheet.Normals))
	for v, n := range sheet.Normals {
		tg := frame.Tangents[v]
		tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		tan = tan.Sub(n.Scale(n.Dot(tan))).Norm()
		bit := n.Cross(tan)
		source.Normals[v] = tan.Scale(d.X).Add(bit.Scale(d.Y * tg.W)).Add(n.Scale(d.Z)).Norm()
		flipped.Normals[v] = tan.Scale(d.X).Add(bit.Scale(d.Y)).Add(n.Scale(d.Z)).Norm()
	}

	png := lodCheckerTexturePNG(t)
	fsys := normalMapFS(t, tiltedNormalMap(detail), "")
	fsys["models/baked.glb"] = &fstest.MapFile{Data: texturedSphereGLB(t, sheet, png)}
	fsys["models/source.glb"] = &fstest.MapFile{Data: texturedSphereGLB(t, source, png)}
	fsys["models/flipped.glb"] = &fstest.MapFile{Data: texturedSphereGLB(t, flipped, png)}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1, Z: 4.2}, math3d.DegToRad(40), float32(w)/float32(h), 0.1, 20)
	cam.LookAt(math3d.Vec3{Y: 1}, math3d.Vec3Up())
	light := normalMapLight(math3d.Vec3{X: 0.3, Y: -0.7, Z: -0.65})
	render := func(model, material string) *image.RGBA {
		return renderView(t, buildYAML(t, fmt.Sprintf("version: 2\nlayers:\n  - name: level\n    objects:\n      - id: sheet\n        model: %s\n        material: %s\n", model, material), fsys), cam, light, w, h)
	}
	baked := render("models/baked.glb", "materials/bricks.material.yaml")
	want := render("models/source.glb", "materials/plain.material.yaml")
	wrong := render("models/flipped.glb", "materials/plain.material.yaml")
	plain := render("models/baked.glb", "materials/plain.material.yaml")

	px, _ := imageDiff(baked, want)
	pxWrong, _ := imageDiff(baked, wrong)
	pxPlain, _ := imageDiff(baked, plain)
	t.Logf("pixels off: source %d, flipped handedness %d, no normal map %d", px, pxWrong, pxPlain)
	if px > w*h/200 {
		t.Errorf("baked normal map differs from its source normals in %d pixels, want at most %d", px, w*h/200)
	}
	if pxWrong < w*h/10 || pxPlain < w*h/10 {
		t.Errorf("the comparison does not discriminate: the flipped-handedness field differs in %d pixels and the unmapped sheet in %d, want at least %d each", pxWrong, pxPlain, w*h/10)
	}
}

// TestNormalMapFacingAwayFromGrazingCameraKeepsDirectLight is issue #4121's repro: a sheet seen from 10 degrees above, whose normal map tilts every normal 20 degrees away from the camera, 100 degrees from the view, as a baked LOD's bump slopes do. Those pixels must keep their direct light instead of going black without ambient light, and every variant, the unmapped sheet and a normal tilted toward the camera included, must match the CPU reference.
func TestNormalMapFacingAwayFromGrazingCameraKeepsDirectLight(t *testing.T) {
	const size = 33
	sin20, cos20 := float32(math.Sin(20*math.Pi/180)), float32(math.Cos(20*math.Pi/180))
	// The plane's tangent runs along +X and its image-up along -Z, so a tangent-space normal leaning up the image leans away from a camera on +Z.
	away := tiltedNormalMap(math3d.Vec3{Y: sin20, Z: cos20})
	toward := tiltedNormalMap(math3d.Vec3{Y: -sin20, Z: cos20})
	var awayPNG, towardPNG bytes.Buffer
	writePNG(t, &awayPNG, away)
	writePNG(t, &towardPNG, toward)
	const grey = "type: material\nversion: 1\nname: Grey\nbaseColor: '#b0b0b0'\nroughness: 0.6\n"
	const velvet = "type: material\nversion: 1\nname: Velvet\nbaseColor: '#7a3f5d'\nroughness: 0.7\nrim: {amount: 0.5, tint: 0.3}\nsheen: {color: '#806070', roughness: 0.5}\n"
	fsys := fstest.MapFS{
		"textures/away.png":              {Data: awayPNG.Bytes()},
		"textures/toward.png":            {Data: towardPNG.Bytes()},
		"materials/plain.material.yaml":  {Data: []byte(grey)},
		"materials/away.material.yaml":   {Data: []byte(grey + "normalMap:\n  texture: textures/away.png\n")},
		"materials/toward.material.yaml": {Data: []byte(grey + "normalMap:\n  texture: textures/toward.png\n")},
		"materials/velvet.material.yaml": {Data: []byte(velvet + "normalMap:\n  texture: textures/away.png\n")},
	}
	eye := math3d.Vec3{Y: 3 * float32(math.Sin(10*math.Pi/180)), Z: 3 * float32(math.Cos(10*math.Pi/180))}
	cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(30), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	v := eye.Norm()
	rig := normalMapLight(math3d.Vec3{Y: -1})
	// decode turns a normal map texel back into the sheet's world normal, as the shader does.
	decode := func(img *image.NRGBA) math3d.Vec3 {
		c := img.NRGBAAt(0, 0)
		ch := func(b uint8) float32 { return float32(b)/255*2 - 1 }
		return math3d.Vec3{X: ch(c.R), Y: ch(c.B), Z: -ch(c.G)}.Norm()
	}
	for _, tc := range []struct {
		material string
		n        math3d.Vec3
		away     bool
	}{
		{"plain", math3d.Vec3Up(), false},
		{"toward", decode(toward), false},
		{"away", decode(away), true},
		{"velvet", decode(away), true},
	} {
		if d := tc.n.Dot(v); (d < -0.15) != tc.away {
			t.Fatalf("%s: N·V = %v, the test geometry is wrong", tc.material, d)
		}
		built := buildYAML(t, fmt.Sprintf(`version: 4
name: GrazingNormalMap
environment:
  iblIntensity: 0
  tonemapping: none
layers:
  - name: level
    objects:
      - id: sheet
        mesh: plane
        scaleX: 8
        scaleZ: 8
        material: materials/%s.material.yaml
`, tc.material), fsys)
		img := renderView(t, built, cam, rig, size, size)
		mat := built.Drawables[0].Parts[0].Material
		cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, Rim: mat.Rim, Sheen: mat.Sheen}
		got := img.RGBAAt(size/2, size/2)
		if got.G < 60 {
			t.Errorf("%s: center pixel %v is close to black, want direct light", tc.material, got)
		}
		checkChannelClose(t, tc.material, got, render3d.ShadePoint(math3d.Vec3{}, tc.n, v, cpuMat, rig), 4)
	}
}
