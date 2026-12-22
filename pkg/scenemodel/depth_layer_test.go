package scenemodel_test

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// depthLayerOverlayGLTF returns a .gltf model of two unit quads facing +Z: a red base quad and a green half-size overlay quad offset by z along Z, the overlay's material carrying overlayExtras as its extras. overlayFirst lists the overlay node first in the scene.
func depthLayerOverlayGLTF(t *testing.T, z float32, overlayExtras string, overlayFirst bool) []byte {
	t.Helper()
	overlayMat := `{"name":"overlay","pbrMetallicRoughness":{"baseColorFactor":[0,1,0,1]},"extensions":{"KHR_materials_unlit":{}}`
	if overlayExtras != "" {
		overlayMat += `,"extras":` + overlayExtras
	}
	overlayMat += `}`
	nodes := "[0,1]"
	if overlayFirst {
		nodes = "[1,0]"
	}
	return buildMinimalQuadGLTF(t,
		`[{"name":"base","pbrMetallicRoughness":{"baseColorFactor":[1,0,0,1]},"extensions":{"KHR_materials_unlit":{}}},`+overlayMat+`]`,
		"", "",
		fmt.Sprintf(`"meshes":[
			{"name":"Base","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":0}]},
			{"name":"Overlay","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":1}]}
		],
		"nodes":[{"name":"BaseNode","mesh":0},{"name":"OverlayNode","mesh":1,"translation":[0,0,%g],"scale":[0.5,0.5,1]}],
		"scenes":[{"nodes":%s}],"scene":0`, z, nodes),
	)
}

// depthLayerScene returns a scene that looks at the origin along -Z from distance with a 0.1 to 1000 perspective whose field of view frames the unit quads at every distance, followed by objects.
func depthLayerScene(distance float32, objects string) string {
	fov := 2 * math.Atan(1.2/float64(distance)) * 180 / math.Pi
	return fmt.Sprintf(`version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: %g
        camera: {current: true, near: 0.1, far: 1000, fov: %g}
%s`, distance, fov, objects)
}

// overlayOnTop renders sceneYAML at 16x16 and reports whether the center pixel, inside the overlay, is green and a pixel left of center, on the base quad outside the overlay, is red.
func overlayOnTop(t *testing.T, sceneYAML string, files fstest.MapFS) (center, base [4]uint8) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(files), scenemodel.RenderImageOptions{Width: 16, Height: 16})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	px := func(p image.Point) [4]uint8 {
		i := img.PixOffset(p.X, p.Y)
		return [4]uint8{img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]}
	}
	return px(image.Pt(8, 8)), px(image.Pt(2, 8))
}

func isGreen(c [4]uint8) bool { return int(c[1]) > int(c[0])+100 }
func isRed(c [4]uint8) bool   { return int(c[0]) > int(c[1])+100 }

// depthLayerBehind returns how far behind its base an overlay can sit at distance and still be pulled in front by layer 1: about a third of render3d.ApplyDepthLayer's step for a 0.1 to 1000 camera, which is still several Depth24Plus units, so without the layer the base always wins.
func depthLayerBehind(distance float32) float32 {
	switch {
	case distance <= 2:
		return 5e-5
	case distance <= 20:
		return 3e-3
	default:
		return 0.08
	}
}

// TestGLTFDepthLayerDrawsCoplanarOverlayOnTop checks the acceptance of #4244 for a model loaded through a scene file: an overlay whose glTF material has extras.depthLayer 1 draws over its coplanar base at near, middle and far camera distances, whichever node the model lists first, and also when it sits a fraction of a layer behind the base, where it would lose the depth test without the layer.
func TestGLTFDepthLayerDrawsCoplanarOverlayOnTop(t *testing.T) {
	for _, distance := range []float32{2, 20, 200} {
		for _, tc := range []struct {
			name         string
			z            float32
			overlayFirst bool
		}{
			{"coplanar base first", 0, false},
			{"coplanar overlay first", 0, true},
			{"slightly behind", -depthLayerBehind(distance), false},
		} {
			t.Run(fmt.Sprintf("d=%g/%s", distance, tc.name), func(t *testing.T) {
				files := fstest.MapFS{"models/sign.gltf": {Data: depthLayerOverlayGLTF(t, tc.z, `{"depthLayer":1}`, tc.overlayFirst)}}
				center, base := overlayOnTop(t, depthLayerScene(distance, "      - id: sign\n        model: models/sign.gltf\n"), files)
				if !isGreen(center) {
					t.Errorf("overlay pixel = %v, want the green overlay over the red base", center)
				}
				if !isRed(base) {
					t.Errorf("base pixel = %v, want the red base", base)
				}
			})
		}
	}
}

// TestGLTFWithoutDepthLayerKeepsDepthOrder checks that scenes without depth layers render unchanged: an overlay a fraction of a layer behind its base stays hidden when its material has no depthLayer.
func TestGLTFWithoutDepthLayerKeepsDepthOrder(t *testing.T) {
	for _, distance := range []float32{2, 20, 200} {
		files := fstest.MapFS{"models/sign.gltf": {Data: depthLayerOverlayGLTF(t, -depthLayerBehind(distance), "", false)}}
		center, _ := overlayOnTop(t, depthLayerScene(distance, "      - id: sign\n        model: models/sign.gltf\n"), files)
		if !isRed(center) {
			t.Errorf("d=%g: overlay pixel = %v, want the red base in front of the unlayered overlay", distance, center)
		}
	}
}

// TestMaterialFileDepthLayerDrawsOverlayOnTop checks that a material file's depthLayer does the same for objects whose material files replace their model's: an overlay quad object over a base quad object, in the same plane or a fraction of a layer behind it, and that without depthLayer the overlay behind stays hidden.
func TestMaterialFileDepthLayerDrawsOverlayOnTop(t *testing.T) {
	quad := buildMinimalQuadGLTF(t, `[{"name":"m"}]`, "", "",
		`"meshes":[{"name":"Quad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":0}]}],
		"nodes":[{"name":"QuadNode","mesh":0}],"scenes":[{"nodes":[0]}],"scene":0`)
	for _, distance := range []float32{2, 200} {
		for _, tc := range []struct {
			name  string
			z     float32
			layer string
			want  func([4]uint8) bool
		}{
			{"coplanar", 0, "depthLayer: 1\n", isGreen},
			{"slightly behind", -depthLayerBehind(distance), "depthLayer: 1\n", isGreen},
			{"slightly behind without layer", -depthLayerBehind(distance), "", isRed},
		} {
			t.Run(fmt.Sprintf("d=%g/%s", distance, tc.name), func(t *testing.T) {
				files := fstest.MapFS{
					"models/quad.gltf":                {Data: quad},
					"materials/base.material.yaml":    {Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\nunlit: true\n")},
					"materials/overlay.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#00ff00'\nunlit: true\n" + tc.layer)},
				}
				objects := fmt.Sprintf(`      - id: base
        model: models/quad.gltf
        material: materials/base.material.yaml
      - id: overlay
        model: models/quad.gltf
        material: materials/overlay.material.yaml
        posZ: %g
        scaleX: 0.5
        scaleY: 0.5
`, tc.z)
				center, base := overlayOnTop(t, depthLayerScene(distance, objects), files)
				if !tc.want(center) {
					t.Errorf("overlay pixel = %v", center)
				}
				if !isRed(base) {
					t.Errorf("base pixel = %v, want the red base", base)
				}
			})
		}
	}
}

// TestBuildCarriesDepthLayer checks that Build copies a glTF material's extras.depthLayer and extras.depth_layer and a material file's depthLayer onto the part's Material, clamped to render3d.MaxDepthLayer, and refuses a depthLayer that is not a number.
func TestBuildCarriesDepthLayer(t *testing.T) {
	build := func(t *testing.T, extras string) ([]scenemodel.Material, error) {
		t.Helper()
		files := fstest.MapFS{"models/sign.gltf": {Data: depthLayerOverlayGLTF(t, 0, extras, false)}}
		doc, err := sceneformat.Parse([]byte(depthLayerScene(5, "      - id: sign\n        model: models/sign.gltf\n")))
		if err != nil {
			t.Fatalf("sceneformat.Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(files))
		if err != nil {
			return nil, err
		}
		var mats []scenemodel.Material
		for _, d := range built.Drawables {
			for _, p := range d.Parts {
				mats = append(mats, p.Material)
			}
		}
		return mats, nil
	}
	for _, tc := range []struct {
		extras string
		want   float32
	}{
		{"", 0},
		{`{"depthLayer":1}`, 1},
		{`{"depth_layer":-2.5}`, -2.5},
		{`{"depthLayer":40}`, render3d.MaxDepthLayer},
		{`{"depthLayer":null}`, 0},
		{`"not an object"`, 0},
	} {
		mats, err := build(t, tc.extras)
		if err != nil {
			t.Fatalf("extras %s: Build: %v", tc.extras, err)
		}
		var got []float32
		for _, m := range mats {
			got = append(got, m.DepthLayer)
		}
		if len(got) != 2 || !(got[0] == 0 && got[1] == tc.want || got[1] == 0 && got[0] == tc.want) {
			t.Errorf("extras %s: part depth layers = %v, want the base at 0 and the overlay at %v", tc.extras, got, tc.want)
		}
	}
	if _, err := build(t, `{"depthLayer":"high"}`); err == nil || !strings.Contains(err.Error(), "depthLayer") {
		t.Errorf("Build with a string depthLayer: error = %v, want a depthLayer error", err)
	}

	if got := scenemodel.MaterialFromFile(&resource.Material{DepthLayer: 3}).DepthLayer; got != 3 {
		t.Errorf("MaterialFromFile depthLayer 3 = %v, want 3", got)
	}
	if got := scenemodel.MaterialFromFile(&resource.Material{}).DepthLayer; got != 0 {
		t.Errorf("MaterialFromFile without depthLayer = %v, want 0", got)
	}
}

// TestExportGLBDepthLayerRoundTrip checks that ExportGLB writes a material's depth layer as the material's extras.depthLayer, leaves extras out without one, and that Build reads the exported file back to the same layer.
func TestExportGLBDepthLayerRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: rug
        mesh: box
        material: materials/rug.material.yaml
      - id: floor
        mesh: box
        x: 2
        material: materials/floor.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/rug.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#aa3322'\ndepthLayer: 2\n")},
		"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#cccccc'\n")},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("skipped = %+v, want none", report.Skipped)
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	layers := map[string]float32{}
	for _, m := range loaded.Materials {
		layer, err := m.DepthLayer()
		if err != nil {
			t.Fatalf("material %q DepthLayer: %v", m.Name, err)
		}
		layers[m.Name] = layer
		if m.Name == "materials/floor.material.yaml" && len(m.Extras) != 0 {
			t.Errorf("Floor extras = %s, want none", m.Extras)
		}
	}
	if layers["materials/rug.material.yaml"] != 2 || layers["materials/floor.material.yaml"] != 0 {
		t.Fatalf("exported depth layers = %v, want the rug at 2 and the floor at 0", layers)
	}

	back, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: export\n        model: models/export.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := scenemodel.Build(back, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/export.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported model: %v", err)
	}
	var got []float32
	for _, d := range rebuilt.Drawables {
		for _, p := range d.Parts {
			got = append(got, p.Material.DepthLayer)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []float32{0, 2}) {
		t.Fatalf("rebuilt depth layers = %v, want [0 2]", got)
	}
}

// TestDepthLayerSurvivesBatchInstancing checks that overlays drawn through an automatic instanced batch keep their depth layer: five overlay quads sharing a depthLayer 1 material file, each a fraction of a layer behind its own base quad, draw over their bases with batch instancing on, the same as without it.
func TestDepthLayerSurvivesBatchInstancing(t *testing.T) {
	const (
		w, h     = 80, 16
		count    = 5
		spacing  = 2.4
		distance = 20
	)
	quad := buildMinimalQuadGLTF(t, `[{"name":"m"}]`, "", "",
		`"meshes":[{"name":"Quad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":0}]}],
		"nodes":[{"name":"QuadNode","mesh":0}],"scenes":[{"nodes":[0]}],"scene":0`)
	files := fstest.MapFS{
		"models/quad.gltf":                {Data: quad},
		"materials/base.material.yaml":    {Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\nunlit: true\n")},
		"materials/overlay.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#00ff00'\nunlit: true\ndepthLayer: 1\n")},
	}
	var objects strings.Builder
	for i := range count {
		x := float32(i-count/2) * spacing
		fmt.Fprintf(&objects, "      - id: base%d\n        model: models/quad.gltf\n        material: materials/base.material.yaml\n        x: %g\n", i, x)
		fmt.Fprintf(&objects, "      - id: overlay%d\n        model: models/quad.gltf\n        material: materials/overlay.material.yaml\n        x: %g\n        posZ: %g\n        scaleX: 0.5\n        scaleY: 0.5\n", i, x, -depthLayerBehind(distance))
	}
	doc, err := sceneformat.Parse([]byte(depthLayerScene(distance, objects.String())))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:       "depth_layer_batch",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	halfH := float32(1.2)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: distance}, 2*float32(math.Atan(float64(halfH/distance))), float32(w)/float32(h), 0.1, 1000)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	lights := batchTestLights()

	r.SetDisableBatchInstancing(false)
	r.BeginFrame()
	batched := renderBatchImage(t, sr, r, cam, lights)
	if stats := r.OpaqueBatchStats(); stats.InstancedDraws == 0 || stats.InstancedInstances < count {
		t.Fatalf("batch stats = %+v, want the overlays drawn as an instanced batch", stats)
	}
	pxPerUnit := float32(w) / (2 * halfH * float32(w) / float32(h))
	px := func(x float32) [4]uint8 {
		i := batched.PixOffset(int((x+halfH*float32(w)/float32(h))*pxPerUnit), h/2)
		return [4]uint8{batched.Pix[i], batched.Pix[i+1], batched.Pix[i+2], batched.Pix[i+3]}
	}
	for i := range count {
		x := float32(i-count/2) * spacing
		if c := px(x); !isGreen(c) {
			t.Errorf("overlay %d pixel = %v, want the green overlay over the red base", i, c)
		}
		if c := px(x - 0.8); !isRed(c) {
			t.Errorf("base %d pixel = %v, want the red base", i, c)
		}
	}

	r.SetDisableBatchInstancing(true)
	r.BeginFrame()
	assertImagesMatch(t, "depth layer batched vs unbatched", batched, renderBatchImage(t, sr, r, cam, lights), 1)
}
