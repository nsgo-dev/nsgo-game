package scenemodel_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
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
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMaterialFromFileToonSettings(t *testing.T) {
	if got := scenemodel.MaterialPBR.String(); got != "pbr" {
		t.Fatalf("MaterialPBR.String() = %q, want pbr", got)
	}
	if got := scenemodel.MaterialToon.String(); got != "toon" {
		t.Fatalf("MaterialToon.String() = %q, want toon", got)
	}
	if got := scenemodel.MaterialShading(99).String(); got != "MaterialShading(99)" {
		t.Fatalf("MaterialShading(99).String() = %q, want MaterialShading(99)", got)
	}

	cases := []struct {
		name      string
		in        resource.Material
		wantShade scenemodel.MaterialShading
		wantToon  scenemodel.ToonShading
	}{
		{
			name:      "default bands 0 becomes 3",
			in:        resource.Material{BaseColor: "#3c8ce6", Shading: "toon", Toon: resource.ToonSettings{Bands: 0, Rim: 0.5}},
			wantShade: scenemodel.MaterialToon,
			wantToon:  scenemodel.ToonShading{Bands: render3d.DefaultToonBands, Rim: 0.5},
		},
		{
			name:      "min bands 2",
			in:        resource.Material{BaseColor: "#3c8ce6", Shading: "toon", Toon: resource.ToonSettings{Bands: 2, Rim: 0}},
			wantShade: scenemodel.MaterialToon,
			wantToon:  scenemodel.ToonShading{Bands: 2, Rim: 0},
		},
		{
			name:      "max bands 8",
			in:        resource.Material{BaseColor: "#3c8ce6", Shading: "toon", Toon: resource.ToonSettings{Bands: 8, Rim: 1}},
			wantShade: scenemodel.MaterialToon,
			wantToon:  scenemodel.ToonShading{Bands: 8, Rim: 1},
		},
		{
			name:      "pbr ignores toon settings",
			in:        resource.Material{BaseColor: "#3c8ce6", Shading: "pbr", Toon: resource.ToonSettings{Bands: 4, Rim: 0.8}},
			wantShade: scenemodel.MaterialPBR,
			wantToon:  scenemodel.ToonShading{},
		},
		{
			name:      "unlit sets Unlit, not toon",
			in:        resource.Material{BaseColor: "#3c8ce6", Shading: "unlit", Toon: resource.ToonSettings{Bands: 4, Rim: 0.5}},
			wantShade: scenemodel.MaterialPBR,
			wantToon:  scenemodel.ToonShading{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := scenemodel.MaterialFromFile(&tc.in)
			if m.Unlit != (tc.in.Shading == "unlit") {
				t.Fatalf("MaterialFromFile Unlit = %v for shading %q", m.Unlit, tc.in.Shading)
			}
			if m.Shading != tc.wantShade || m.Toon != tc.wantToon {
				t.Fatalf("MaterialFromFile = (Shading=%v, Toon=%+v), want (%v, %+v)", m.Shading, m.Toon, tc.wantShade, tc.wantToon)
			}
		})
	}
}

// TestToonBandsBuildFieldErrors checks that a toon.bands resource.Parse accepts but cel shading cannot draw fails Build at the object's material field, as any other error loading the material file does.
func TestToonBandsBuildFieldErrors(t *testing.T) {
	badBands := []struct {
		name  string
		bands string
	}{
		{"below min (1)", "1"},
		{"above max (9)", "9"},
		{"fractional (2.5)", "2.5"},
	}

	const primitiveScene = `version: 4
name: ToonError
layers:
  - name: main
    objects:
      - id: ok
        mesh: box
      - id: ball
        mesh: sphere
        material: materials/bad.material.yaml
`
	const csgScene = `version: 4
name: ToonCSGError
layers:
  - name: main
    objects:
      - id: root
        material: materials/bad.material.yaml
        csg: {op: union}
        children:
          - id: child
            csg: {shape: box, size: [1, 1, 1]}
`

	for _, tc := range badBands {
		matYAML := fmt.Sprintf("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: %s\n", tc.bands)
		fsys := fstest.MapFS{
			"materials/bad.material.yaml": {Data: []byte(matYAML)},
		}

		t.Run("primitive/"+tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(primitiveScene))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			root := scene3d.NewNode("root")
			_, err = scenemodel.Build(doc, root, scenemodel.NewAssets(fsys))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build error = %v, want *sceneformat.FieldError", err)
			}
			want := []string{"layers", "0", "objects", "1", "material"}
			if !slices.Equal(fe.Path, want) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, want)
			}
			if !strings.Contains(err.Error(), "toon.bands") {
				t.Fatalf("Build error = %v, want it to name toon.bands", err)
			}
			if len(root.Children()) != 0 {
				t.Fatal("failed Build modified parent node")
			}
		})

		t.Run("csg/"+tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(csgScene))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build error = %v, want *sceneformat.FieldError", err)
			}
			want := []string{"layers", "0", "objects", "0", "material"}
			if !slices.Equal(fe.Path, want) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, want)
			}
		})
	}
}

type toonAssetResolver struct {
	*resource.Library
}

func (toonAssetResolver) Atlas(string) (*sprite.Atlas, error) {
	return nil, errors.New("unexpected atlas lookup")
}

func TestToonLocalMaterialOverridesCarryFields(t *testing.T) {
	matV1 := "type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.4\n"
	matV2 := "type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 5\n  rim: 0.7\n"

	// 1. sceneformat.Build localMaterial isolation and hot-reload sync preserve/merge shading and toon fields.
	lib := resource.NewLibrary(fstest.MapFS{
		"materials/cel.material.yaml": {Data: []byte(matV1)},
	})
	doc2D := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "LocalToon",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "local_obj", Material: "materials/cel.material.yaml", LocalMaterial: true},
				{ID: "shared_obj", Material: "materials/cel.material.yaml"},
			},
		}},
	}
	built2D, err := sceneformat.Build(doc2D, toonAssetResolver{Library: lib})
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	localObj := built2D.Object("local_obj")
	sharedObj := built2D.Object("shared_obj")

	// Override bands on local copy only; leave rim untouched so reload updates rim.
	localObj.Material.Toon.Bands = 4
	if loaded, err := lib.Reload("materials/cel.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload = (%v, %v)", loaded, err)
	}
	built2D.SyncMaterials()

	localMat := scenemodel.MaterialFromFile(localObj.Material)
	sharedMat := scenemodel.MaterialFromFile(sharedObj.Material)
	if localMat.Shading != scenemodel.MaterialToon || localMat.Toon.Bands != 4 || localMat.Toon.Rim != 0.7 {
		t.Fatalf("local MaterialFromFile = (%v, %+v), want (toon, {Bands:4 Rim:0.7})", localMat.Shading, localMat.Toon)
	}
	if sharedMat.Shading != scenemodel.MaterialToon || sharedMat.Toon.Bands != 5 || sharedMat.Toon.Rim != 0.7 {
		t.Fatalf("shared MaterialFromFile = (%v, %+v), want (toon, {Bands:5 Rim:0.7})", sharedMat.Shading, sharedMat.Toon)
	}

	// 2. scenemodel.Build with localMaterial and prefab material overrides carries toon shading fields.
	fsys := fstest.MapFS{
		"materials/cel.material.yaml": {Data: []byte(matV1)},
		"prefabs/ball.scene.yaml": {Data: []byte(`version: 4
name: Ball
layers:
  - name: main
    objects:
      - id: mesh_ball
        mesh: sphere
`)},
	}
	sceneYAML := `version: 4
name: OverrideToon
layers:
  - name: main
    objects:
      - id: direct
        mesh: sphere
        material: materials/cel.material.yaml
        localMaterial: true
      - id: inst
        scene: prefabs/ball.scene.yaml
        overrides:
          mesh_ball:
            material: materials/cel.material.yaml
            localMaterial: true
`
	assets := scenemodel.NewAssets(fsys)
	doc3D, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	resolved, err := sceneformat.Resolve(doc3D, assets)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	built3D, err := scenemodel.Build(resolved, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built3D.Drawables) != 2 {
		t.Fatalf("Drawables = %d, want 2", len(built3D.Drawables))
	}
	for _, d := range built3D.Drawables {
		m := d.Parts[0].Material
		if m.Shading != scenemodel.MaterialToon || m.Toon.Bands != 3 || m.Toon.Rim != 0.4 {
			t.Fatalf("object %q material = (%v, %+v), want (toon, {Bands:3 Rim:0.4})", d.Object, m.Shading, m.Toon)
		}
	}
}

func TestToonAndPBRDistinctMaterialIDsAndRenderDifferently(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/pbr.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: pbr\n")},
		"materials/toon.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.5\n")},
		"materials/toon4.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 4\n  rim: 0.5\n")},
	}
	sceneYAML := `version: 4
name: Compare
environment:
  ambientColor: '#243040'
  ambientIntensity: 0.3
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3.5
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
      - id: ball_pbr
        x: -0.75
        mesh: sphere
        material: materials/pbr.material.yaml
      - id: ball_toon
        x: 0.75
        mesh: sphere
        material: materials/toon.material.yaml
      - id: ball_toon4
        x: 5
        mesh: sphere
        material: materials/toon4.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	byObj := map[string]scenemodel.Part{}
	for _, d := range built.Drawables {
		byObj[d.Object] = d.Parts[0]
	}
	pbrPart := byObj["ball_pbr"]
	toonPart := byObj["ball_toon"]
	toon4Part := byObj["ball_toon4"]
	if pbrPart.MaterialID == toonPart.MaterialID {
		t.Fatalf("PBR and toon materials shared MaterialID %d", pbrPart.MaterialID)
	}
	if toonPart.MaterialID == toon4Part.MaterialID {
		t.Fatalf("toon bands=3 and bands=4 materials shared MaterialID %d", toonPart.MaterialID)
	}
	if scenemodel.DrawPipeline(pbrPart.Material) != 0 {
		t.Fatalf("DrawPipeline(PBR) = %d, want 0", scenemodel.DrawPipeline(pbrPart.Material))
	}
	// Cel shading is Renderer's own pipeline variant: DrawPipeline keeps giving a toon surface its PBR ID.
	if scenemodel.DrawPipeline(toonPart.Material) != 0 {
		t.Fatalf("DrawPipeline(Toon) = %d, want 0", scenemodel.DrawPipeline(toonPart.Material))
	}

	img := renderToonScene(t, built, scenemodel.ShadingLit)
	// Compare left half (PBR sphere) and right half (toon sphere) mirrored horizontally; they must differ substantially.
	diffPixels := 0
	for y := range renderHeight {
		for x := range renderWidth / 2 {
			left := img.RGBAAt(x, y)
			right := img.RGBAAt(renderWidth/2+x, y)
			if absInt(int(left.R)-int(right.R)) > 8 || absInt(int(left.G)-int(right.G)) > 8 || absInt(int(left.B)-int(right.B)) > 8 {
				diffPixels++
			}
		}
	}
	if diffPixels < 200 {
		t.Fatalf("PBR and toon spheres differed by only %d pixels, want >= 200", diffPixels)
	}
}

func toonSphereSceneYAML(ambientColor string, ambientIntensity float32) string {
	return fmt.Sprintf(`version: 4
name: Toon
environment:
  ambientColor: '%s'
  ambientIntensity: %g
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
      - id: ball
        mesh: sphere
        material: materials/cel.material.yaml
`, ambientColor, ambientIntensity)
}

func buildToonSphere(t *testing.T, bands int, rim float32) *scenemodel.Built {
	t.Helper()
	matYAML := fmt.Sprintf("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: %d\n  rim: %g\n", bands, rim)
	fsys := fstest.MapFS{
		"materials/cel.material.yaml": {Data: []byte(matYAML)},
	}
	doc, err := sceneformat.Parse([]byte(toonSphereSceneYAML("#243040", 0.35)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func renderToonScene(t *testing.T, built *scenemodel.Built, shading scenemodel.Shading) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "toon"})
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
	cam, ok := built.ActiveCamera(float32(renderWidth) / float32(renderHeight))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "toon",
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

func nearRGBA(a, b color.RGBA, tol int) bool {
	return absInt(int(a.R)-int(b.R)) <= tol &&
		absInt(int(a.G)-int(b.G)) <= tol &&
		absInt(int(a.B)-int(b.B)) <= tol
}

func srgbRGBAFromLinear(c [4]float32) color.RGBA {
	return color.RGBA{
		R: uint8(math.Round(float64(render3d.LinearToSRGBChannel(c[0])) * 255)),
		G: uint8(math.Round(float64(render3d.LinearToSRGBChannel(c[1])) * 255)),
		B: uint8(math.Round(float64(render3d.LinearToSRGBChannel(c[2])) * 255)),
		A: uint8(math.Round(float64(c[3]) * 255)),
	}
}

// TestToonBandGoldens renders the repro sphere with bands 2, 3 and 4 on the software GPU, checks each against its golden PNG, and verifies the sphere exhibits exactly that many discrete diffuse steps. UPDATE_GOLDEN=1 rewrites the references.
func TestToonBandGoldens(t *testing.T) {
	clearCol := color.RGBA{R: 0x10, G: 0x14, B: 0x1c, A: 255}
	for _, bands := range []int{2, 3, 4} {
		t.Run(fmt.Sprintf("bands_%d", bands), func(t *testing.T) {
			built := buildToonSphere(t, bands, 0)
			img := renderToonScene(t, built, scenemodel.ShadingLit)
			assertReference(t, gametest.GoldenPath("", fmt.Sprintf("toon_bands_%d", bands)), img)

			// Cluster all non-background sphere pixels with tolerance 2; there must be exactly `bands` distinct diffuse steps.
			var clusters []color.RGBA
			var counts []int
			for y := range renderHeight {
				for x := range renderWidth {
					c := img.RGBAAt(x, y)
					if nearRGBA(c, clearCol, 1) {
						continue
					}
					matched := false
					for i, k := range clusters {
						if nearRGBA(c, k, 2) {
							counts[i]++
							matched = true
							break
						}
					}
					if !matched {
						clusters = append(clusters, c)
						counts = append(counts, 1)
					}
				}
			}
			if len(clusters) != bands {
				t.Fatalf("bands=%d: found %d distinct diffuse color steps (%v, counts=%v), want exactly %d", bands, len(clusters), clusters, counts, bands)
			}
			for i, n := range counts {
				if n < 100 {
					t.Fatalf("bands=%d: band %d has only %d pixels, want >= 100", bands, i, n)
				}
			}
		})
	}
}

// TestToonRimGolden renders the repro sphere with rim: 0.8 against testdata/golden/toon_rim.png and verifies a bright Fresnel silhouette rim appears around the sphere edge. UPDATE_GOLDEN=1 rewrites the reference.
func TestToonRimGolden(t *testing.T) {
	builtNoRim := buildToonSphere(t, 3, 0)
	builtRim := buildToonSphere(t, 3, 0.8)
	imgNoRim := renderToonScene(t, builtNoRim, scenemodel.ShadingLit)
	imgRim := renderToonScene(t, builtRim, scenemodel.ShadingLit)
	assertReference(t, gametest.GoldenPath("", "toon_rim"), imgRim)

	// Center of the sphere (N·V ≈ 1) must match the rim=0 render; silhouette pixels (1 - N·V >= 0.65) must be substantially brighter.
	cx, cy := renderWidth/2, renderHeight/2
	if !nearRGBA(imgRim.RGBAAt(cx, cy), imgNoRim.RGBAAt(cx, cy), 2) {
		t.Fatalf("sphere center pixel = %v, want %v (rim should not affect center)", imgRim.RGBAAt(cx, cy), imgNoRim.RGBAAt(cx, cy))
	}
	brightened := 0
	for y := range renderHeight {
		for x := range renderWidth {
			a := imgNoRim.RGBAAt(x, y)
			b := imgRim.RGBAAt(x, y)
			if int(b.R)-int(a.R) > 30 && int(b.G)-int(a.G) > 30 && int(b.B)-int(a.B) > 20 {
				brightened++
			}
		}
	}
	if brightened < 150 {
		t.Fatalf("rim=0.8 brightened only %d silhouette pixels, want >= 150", brightened)
	}
}

// buildToonShadowScene builds a toon floor under a toon sphere that casts a shadow from a directional light onto it, both materials taking the toon block toon (indented for the block's keys).
func buildToonShadowScene(t *testing.T, toon string) *scenemodel.Built {
	t.Helper()
	fsys := fstest.MapFS{
		"materials/cel_floor.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  " + toon)},
		"materials/cel_caster.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#e67e3c'\nshading: toon\ntoon:\n  " + toon)},
	}
	sceneYAML := `version: 4
name: ToonShadow
environment:
  ambientColor: '#243040'
  ambientIntensity: 0.35
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        "y": 2.4
        posZ: 3.4
        rotX: -0.62
        camera:
          fov: 45
          current: true
      - id: sun
        "y": 4
        rotX: -1.1
        rotY: 0.45
        light:
          kind: directional
          shadows: true
          shadow:
            bias: 0.004
      - id: floor
        scaleX: 5
        scaleZ: 5
        mesh: plane
        material: materials/cel_floor.material.yaml
      - id: caster
        x: 0.35
        "y": 0.9
        posZ: 0.2
        mesh: sphere
        material: materials/cel_caster.material.yaml
`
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

// TestToonShadowGolden renders a shadow-casting directional light over a toon floor and caster sphere, compares against testdata/golden/toon_shadow.png, and checks that the cast shadow lands in the darkest band. UPDATE_GOLDEN=1 rewrites the reference.
func TestToonShadowGolden(t *testing.T) {
	built := buildToonShadowScene(t, "bands: 3\n  rim: 0\n")
	img := renderToonScene(t, built, scenemodel.ShadingLit)
	assertReference(t, gametest.GoldenPath("", "toon_shadow"), img)

	// Compute the exact darkest-band and brightest-band colors of the floor using render3d.EvaluateToon.
	rig, _ := built.SceneLights()
	floorMat := built.Drawables[0].Parts[0].Material
	toonMat := render3d.ToonMaterial{
		BaseColorFactor: [4]float32{floorMat.BaseColor.X, floorMat.BaseColor.Y, floorMat.BaseColor.Z, 1},
		Bands:           3,
	}
	dirLight := rig.Directional[0]
	toLight := dirLight.Direction.Norm().Scale(-1)
	lightCol := dirLight.Color.Scale(dirLight.Intensity)
	ambCol := rig.Ambient.Color.Scale(rig.Ambient.Intensity)

	darkestBand := srgbRGBAFromLinear(render3d.EvaluateToon(toonMat, render3d.ToonEvalInput{
		Normal:       math3d.Vec3{Y: -1}, // N·L = 0 -> darkest band
		ToLight:      toLight,
		ViewDir:      math3d.Vec3{Y: 1},
		LightColor:   lightCol,
		AmbientColor: ambCol,
	}))
	litFloorBand := srgbRGBAFromLinear(render3d.EvaluateToon(toonMat, render3d.ToonEvalInput{
		Normal:       math3d.Vec3{Y: 1},
		ToLight:      toLight,
		ViewDir:      math3d.Vec3{Y: 1},
		LightColor:   lightCol,
		AmbientColor: ambCol,
	}))
	if nearRGBA(darkestBand, litFloorBand, 10) {
		t.Fatalf("test setup error: darkest (%v) and lit (%v) floor bands are too close", darkestBand, litFloorBand)
	}

	var shadowedPixels, litPixels int
	for y := renderHeight / 2; y < renderHeight; y++ {
		for x := range renderWidth {
			c := img.RGBAAt(x, y)
			if nearRGBA(c, darkestBand, 3) {
				shadowedPixels++
			} else if nearRGBA(c, litFloorBand, 3) {
				litPixels++
			}
		}
	}
	if shadowedPixels < 80 {
		t.Fatalf("cast shadow pixels in darkest band (%v) = %d, want >= 80", darkestBand, shadowedPixels)
	}
	if litPixels < 500 {
		t.Fatalf("unshadowed floor pixels in lit band (%v) = %d, want >= 500", litFloorBand, litPixels)
	}
}

// TestToonParityWithEvaluateToon compares sampled pixels of a toon sphere rendered by scenemodel.Renderer against render3d.EvaluateToon (ShadowColor 0, SpecularColor 0, RimColor = rim, tone mapping none, exposure 1) across every diffuse band and the Fresnel rim.
func TestToonParityWithEvaluateToon(t *testing.T) {
	const (
		bands = 3
		rim   = float32(0.5)
	)
	built := buildToonSphere(t, bands, rim)
	img := renderToonScene(t, built, scenemodel.ShadingLit)

	cam, ok := built.ActiveCamera(float32(renderWidth) / float32(renderHeight))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	rig, _ := built.SceneLights()
	if len(rig.Directional) != 1 {
		t.Fatalf("directional lights = %d, want 1", len(rig.Directional))
	}
	dl := rig.Directional[0]
	toLight := dl.Direction.Norm().Scale(-1)
	lightCol := dl.Color.Scale(dl.Intensity)
	ambCol := rig.Ambient.Color.Scale(rig.Ambient.Intensity)

	part := built.Drawables[0].Parts[0]
	mesh := part.Mesh
	world := built.Drawables[0].Node.WorldMatrix()
	defToon := render3d.DefaultToonMaterial()
	refMat := render3d.ToonMaterial{
		BaseColorFactor: [4]float32{part.Material.BaseColor.X, part.Material.BaseColor.Y, part.Material.BaseColor.Z, 1},
		ShadowColor:     [3]float32{0, 0, 0},
		Bands:           bands,
		BandSmoothness:  0,
		SpecularColor:   [3]float32{0, 0, 0},
		RimColor:        [3]float32{rim, rim, rim},
		RimThreshold:    defToon.RimThreshold,
		RimSmoothness:   defToon.RimSmoothness,
	}

	// Build exact triangle list of the sphere so ray-triangle hits interpolate the same vertex normals the GPU rasterizer uses.
	type tri struct {
		p0, p1, p2 math3d.Vec3
		n0, n1, n2 math3d.Vec3
	}
	tris := make([]tri, 0, len(mesh.Indices)/3)
	for i := 0; i+2 < len(mesh.Indices); i += 3 {
		i0, i1, i2 := mesh.Indices[i], mesh.Indices[i+1], mesh.Indices[i+2]
		tris = append(tris, tri{
			p0: world.TransformPoint(mesh.Positions[i0]),
			p1: world.TransformPoint(mesh.Positions[i1]),
			p2: world.TransformPoint(mesh.Positions[i2]),
			n0: mesh.Normals[i0],
			n1: mesh.Normals[i1],
			n2: mesh.Normals[i2],
		})
	}

	rayHit := func(orig, dir math3d.Vec3) (pos, norm math3d.Vec3, ok bool) {
		bestT := float32(math.MaxFloat32)
		for _, tr := range tris {
			e1 := tr.p1.Sub(tr.p0)
			e2 := tr.p2.Sub(tr.p0)
			h := dir.Cross(e2)
			a := e1.Dot(h)
			if a > -1e-7 && a < 1e-7 {
				continue
			}
			f := 1 / a
			s := orig.Sub(tr.p0)
			u := f * s.Dot(h)
			if u < 0 || u > 1 {
				continue
			}
			q := s.Cross(e1)
			v := f * dir.Dot(q)
			if v < 0 || u+v > 1 {
				continue
			}
			tHit := f * e2.Dot(q)
			if tHit > 1e-4 && tHit < bestT {
				bestT = tHit
				w := 1 - u - v
				pos = orig.Add(dir.Scale(tHit))
				norm = tr.n0.Scale(w).Add(tr.n1.Scale(u)).Add(tr.n2.Scale(v)).Norm()
				ok = true
			}
		}
		return pos, norm, ok
	}

	invVP, invOK := cam.ViewProj().Inverse()
	if !invOK {
		t.Fatal("singular ViewProj")
	}

	var bandHits [bands]int
	var rimHits int
	var mismatches int
	for y := 0; y < renderHeight; y += 2 {
		for x := 0; x < renderWidth; x += 2 {
			ndcX := (float32(x)+0.5)/float32(renderWidth)*2 - 1
			ndcY := 1 - (float32(y)+0.5)/float32(renderHeight)*2
			nearH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0, W: 1})
			farH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 1, W: 1})
			nearP := nearH.XYZ().Scale(1 / nearH.W)
			farP := farH.XYZ().Scale(1 / farH.W)
			rayDir := farP.Sub(nearP).Norm()

			hitPos, hitNorm, hit := rayHit(nearP, rayDir)
			if !hit {
				continue
			}
			viewDir := cam.Pos.Sub(hitPos).Norm()
			ndl := hitNorm.Dot(toLight)
			if ndl < 0 {
				ndl = 0
			}
			// Skip pixels right on a hard band discontinuity or extreme grazing silhouette edge where sub-pixel rasterization can straddle the step.
			ndv := hitNorm.Dot(viewDir)
			if ndv < 0.12 {
				continue
			}
			scaled := ndl * float32(bands)
			if ndl > 0 && math.Abs(float64(scaled-float32(math.Round(float64(scaled))))) < 0.08 {
				continue
			}

			got := img.RGBAAt(x, y)
			wantLin := render3d.EvaluateToon(refMat, render3d.ToonEvalInput{
				Normal:       hitNorm,
				ToLight:      toLight,
				ViewDir:      viewDir,
				LightColor:   lightCol,
				AmbientColor: ambCol,
			})
			want := srgbRGBAFromLinear(wantLin)
			if !nearRGBA(got, want, 3) {
				if mismatches < 5 {
					t.Errorf("pixel (%d,%d) ndl=%.3f ndv=%.3f: got %v, want %v (EvaluateToon)", x, y, ndl, ndv, got, want)
				}
				mismatches++
			}
			bandIdx := int(math.Floor(float64(scaled)))
			if bandIdx >= bands {
				bandIdx = bands - 1
			}
			bandHits[bandIdx]++
			if 1-ndv >= defToon.RimThreshold {
				rimHits++
			}
		}
	}
	if mismatches > 0 {
		t.Fatalf("%d sampled toon pixels diverged from render3d.EvaluateToon beyond tolerance 3", mismatches)
	}
	for i, c := range bandHits {
		if c < 15 {
			t.Fatalf("parity test sampled only %d pixels in band %d, want >= 15", c, i)
		}
	}
	if rimHits < 15 {
		t.Fatalf("parity test sampled only %d pixels in rim region, want >= 15", rimHits)
	}
}

// TestToonShadingUnlitAndMirrored verifies that SetShading(ShadingUnlit) draws toon parts unlit like PBR parts, switching back to ShadingLit works before the next Prepare, and negative-scale mirrored toon spheres draw lit from the front.
func TestToonShadingUnlitAndMirrored(t *testing.T) {
	toonBuilt := buildToonSphere(t, 3, 0.5)
	pbrFS := fstest.MapFS{
		"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: pbr\n")},
	}
	docPBR, err := sceneformat.Parse([]byte(toonSphereSceneYAML("#243040", 0.35)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	pbrBuilt, err := scenemodel.Build(docPBR, scene3d.NewNode("root"), scenemodel.NewAssets(pbrFS))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	unlitToon := renderToonScene(t, toonBuilt, scenemodel.ShadingUnlit)
	unlitPBR := renderToonScene(t, pbrBuilt, scenemodel.ShadingUnlit)
	for y := range renderHeight {
		for x := range renderWidth {
			if unlitToon.RGBAAt(x, y) != unlitPBR.RGBAAt(x, y) {
				t.Fatalf("SetShading(ShadingUnlit) pixel (%d,%d): toon=%v != pbr=%v", x, y, unlitToon.RGBAAt(x, y), unlitPBR.RGBAAt(x, y))
			}
		}
	}

	// Negative-scale mirrored toon sphere must match the unmirrored render on a symmetric unit sphere.
	litNormal := renderToonScene(t, toonBuilt, scenemodel.ShadingLit)
	toonBuilt.Objects["ball"].SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	litMirrored := renderToonScene(t, toonBuilt, scenemodel.ShadingLit)
	diff := 0
	for y := range renderHeight {
		for x := range renderWidth {
			if !nearRGBA(litNormal.RGBAAt(x, y), litMirrored.RGBAAt(x, y), 3) {
				diff++
			}
		}
	}
	if diff > renderWidth*renderHeight/200 {
		t.Fatalf("mirrored toon sphere differed from unmirrored by %d pixels", diff)
	}
}

// TestToonFallbackShader renders a toon sphere (with directional + clustered local point light) on the uniform-buffer fallback path (NoGPUCompute) and verifies it matches the clustered render and shades local lights in bands.
func TestToonFallbackShader(t *testing.T) {
	const (
		viewW = 128
		viewH = 96
	)
	fsys := fstest.MapFS{
		"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.5\n")},
	}
	sceneYAML := `version: 4
name: ToonFallback
environment:
  ambientColor: '#1a2430'
  ambientIntensity: 0.25
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          intensity: 0.7
      - id: local_fill
        x: -1.4
        "y": -0.5
        posZ: 1.2
        light:
          kind: point
          color: '#ff9955'
          intensity: 2.0
          range: 4.0
      - id: ball
        mesh: sphere
        material: materials/cel.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	renderMode := func(t *testing.T, fallback bool) *image.RGBA {
		t.Helper()
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(float32(viewW) / float32(viewH))
		if !ok {
			t.Fatal("ActiveCamera returned false")
		}
		var r *scenemodel.Renderer
		opts := []nsgotest.Option{nsgotest.Size(viewW, viewH), nsgotest.ManualFrames()}
		if fallback {
			opts = append(opts, nsgotest.NoGPUCompute())
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "toon-fallback-view",
				Style:       core.Style{Width: core.Pt(viewW), Height: core.Pt(viewH)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(dev *gpu.Device) {
					var rErr error
					r, rErr = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
						Label:       "toon-fb",
						DepthFormat: gpu.FormatDepth24Plus,
					})
					if rErr != nil {
						t.Fatalf("NewRenderer: %v", rErr)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					if r == nil {
						return
					}
					fw, fh := frame.Size()
					r.SetViewport(float32(fw), float32(fh))
					if _, err := r.PrepareScene(cam); err != nil {
						t.Fatalf("PrepareScene: %v", err)
					}
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{
						Label:            "toon-fb",
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
					frame.Submit()
				},
			})
		}, opts...)
		app.Advance(16 * time.Millisecond)
		if r == nil {
			t.Fatal("OnReady did not run")
		}
		if got := r.ClusteredLights().IsFallback(); got != fallback {
			t.Fatalf("ClusteredLights().IsFallback() = %v, want %v", got, fallback)
		}
		img, err := app.GPUReadPixels("id:toon-fallback-view")
		if err != nil {
			t.Fatalf("GPUReadPixels: %v", err)
		}
		return img
	}

	clusteredImg := renderMode(t, false)
	fallbackImg := renderMode(t, true)
	diff := 0
	for y := range viewH {
		for x := range viewW {
			if !nearRGBA(clusteredImg.RGBAAt(x, y), fallbackImg.RGBAAt(x, y), 3) {
				diff++
			}
		}
	}
	if diff > viewW*viewH/200 {
		t.Fatalf("fallback toon render differed from clustered render by %d pixels", diff)
	}
}

// TestToonComposesWithOutlineBloomAuxSSAOAndAreaLight checks that shading: toon composes with inverted-hull outlines, HDR bloom (environment.glow), auxiliary AOV passes (ShadingDepth, ShadingNormal, ShadingObjectID), alpha-hash cutout, environment.ssao and one-sided rectangular area lights.
func TestToonComposesWithOutlineBloomAuxSSAOAndAreaLight(t *testing.T) {
	const (
		w = 96
		h = 72
	)
	renderYAML := func(t *testing.T, sceneYAML string, fsys fstest.MapFS, shading scenemodel.Shading) *image.RGBA {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{
			Width:   w,
			Height:  h,
			Shading: shading,
		})
		if err != nil {
			t.Fatalf("RenderImage(%s): %v", shading, err)
		}
		return img
	}

	t.Run("outline_and_aux_passes", func(t *testing.T) {
		fsNoOutline := fstest.MapFS{
			"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.4\n")},
		}
		fsOutline := fstest.MapFS{
			"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.4\noutline:\n  color: '#ff2222'\n  width: 3\n  space: screen\n")},
		}
		sceneYAML := `version: 4
name: ToonOutline
environment:
  sky: {kind: color, color: '#10141c'}
  ambientColor: '#243040'
  ambientIntensity: 0.35
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3
        camera: {fov: 40, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light: {kind: directional}
      - id: ball
        mesh: sphere
        material: materials/cel.material.yaml
`
		plain := renderYAML(t, sceneYAML, fsNoOutline, scenemodel.ShadingLit)
		outlined := renderYAML(t, sceneYAML, fsOutline, scenemodel.ShadingLit)
		outlinePixels := 0
		for y := range h {
			for x := range w {
				a, b := plain.RGBAAt(x, y), outlined.RGBAAt(x, y)
				if b.R > 180 && b.G < 80 && b.B < 80 && !nearRGBA(a, b, 20) {
					outlinePixels++
				}
			}
		}
		if outlinePixels < 40 {
			t.Fatalf("toon + outline red silhouette pixels = %d, want >= 40", outlinePixels)
		}

		// Auxiliary passes must render toon parts with built-in depth/normal/object-ID pipelines cleanly.
		depthImg := renderYAML(t, sceneYAML, fsOutline, scenemodel.ShadingDepth)
		normalImg := renderYAML(t, sceneYAML, fsOutline, scenemodel.ShadingNormal)
		objIDImg := renderYAML(t, sceneYAML, fsOutline, scenemodel.ShadingObjectID)
		if dc := depthImg.RGBAAt(w/2, h/2); dc.R == 0 || dc.R == 255 {
			t.Fatalf("ShadingDepth center pixel = %v, want intermediate depth", dc)
		}
		if nc := normalImg.RGBAAt(w/2, h/2); nc.B < 200 {
			t.Fatalf("ShadingNormal center pixel = %v, want +Z normal (B >= 200)", nc)
		}
		wantID := scenemodel.ObjectIDColor("ball")
		wr, wg, wb := uint8(wantID>>24), uint8(wantID>>16), uint8(wantID>>8)
		gotID := objIDImg.RGBAAt(w/2, h/2)
		if gotID.R != wr || gotID.G != wg || gotID.B != wb {
			t.Fatalf("ShadingObjectID center pixel = %v, want ObjectIDColor(ball) = (%d,%d,%d)", gotID, wr, wg, wb)
		}
	})

	t.Run("hdr_bloom", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/glow_toon.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#224488'\nemissive: '#ff8822'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.6\n")},
		}
		baseYAML := `version: 4
name: ToonGlow
environment:
  sky: {kind: color, color: '#050508'}
  ambientIntensity: 0.1
  iblIntensity: 0
  exposure: 1
%s
layers:
  - name: main
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 45, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        light: {kind: directional, intensity: 1.5}
      - id: ball
        mesh: sphere
        material: materials/glow_toon.material.yaml
`
		noGlow := renderYAML(t, fmt.Sprintf(baseYAML, ""), fsys, scenemodel.ShadingLit)
		withGlow := renderYAML(t, fmt.Sprintf(baseYAML, "  glow: {intensity: 1.2, threshold: 0.4, softKnee: 0.5, radius: 2, halfRes: true}"), fsys, scenemodel.ShadingLit)
		haloPixels := 0
		for y := range h {
			for x := range w {
				a, b := noGlow.RGBAAt(x, y), withGlow.RGBAAt(x, y)
				if a.R < 20 && a.G < 20 && a.B < 20 && int(b.R)+int(b.G)+int(b.B) > int(a.R)+int(a.G)+int(a.B)+12 {
					haloPixels++
				}
			}
		}
		if haloPixels < 20 {
			t.Fatalf("toon + glow halo pixels outside sphere = %d, want >= 20", haloPixels)
		}
	})

	t.Run("alpha_hash", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/hash_toon.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nopacity: 0.5\nalpha:\n  mode: hash\nshading: toon\ntoon:\n  bands: 3\n")},
		}
		sceneYAML := `version: 4
name: ToonHash
environment:
  sky: {kind: color, color: '#10141c'}
  ambientColor: '#243040'
  ambientIntensity: 0.35
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3
        camera: {fov: 40, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        light: {kind: directional}
      - id: ball
        mesh: sphere
        material: materials/hash_toon.material.yaml
`
		img := renderYAML(t, sceneYAML, fsys, scenemodel.ShadingLit)
		clearCol := color.RGBA{R: 0x10, G: 0x14, B: 0x1c, A: 255}
		var kept, discarded int
		for y := h/2 - 10; y < h/2+10; y++ {
			for x := w/2 - 10; x < w/2+10; x++ {
				if nearRGBA(img.RGBAAt(x, y), clearCol, 2) {
					discarded++
				} else {
					kept++
				}
			}
		}
		if kept < 100 || discarded < 100 {
			t.Fatalf("toon alpha: hash center 20x20 patch kept=%d discarded=%d, want >= 100 each", kept, discarded)
		}
	})

	t.Run("ssao_darkens_ambient", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#cccccc'\nshading: toon\ntoon:\n  bands: 3\n")},
		}
		baseYAML := `version: 4
name: ToonSSAO
environment:
  sky: {kind: color, color: '#10141c'}
  ambientColor: '#ffffff'
  ambientIntensity: 0.8
  iblIntensity: 0
  tonemapping: none
  exposure: 1
%s
layers:
  - name: main
    objects:
      - id: cam
        "y": 1.6
        posZ: 2.6
        rotX: -0.45
        camera: {fov: 45, current: true}
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/cel.material.yaml
      - id: wall
        "y": 1
        posZ: -0.5
        rotX: 1.5707963
        scaleX: 6
        scaleZ: 2
        mesh: plane
        material: materials/cel.material.yaml
`
		noSSAO := renderYAML(t, fmt.Sprintf(baseYAML, ""), fsys, scenemodel.ShadingLit)
		withSSAO := renderYAML(t, fmt.Sprintf(baseYAML, "  ssao: {radius: 0.6, intensity: 2.0, samples: 12}"), fsys, scenemodel.ShadingLit)
		darkened := 0
		for y := range h {
			for x := range w {
				a, b := noSSAO.RGBAAt(x, y), withSSAO.RGBAAt(x, y)
				if int(a.R)-int(b.R) > 10 {
					darkened++
				}
			}
		}
		if darkened < 40 {
			t.Fatalf("toon + ssao darkened pixels = %d, want >= 40", darkened)
		}
	})

	t.Run("area_light_one_sided", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#cccccc'\nshading: toon\ntoon:\n  bands: 3\n")},
		}
		makeAreaScene := func(rotY float32) string {
			return fmt.Sprintf(`version: 4
name: ToonArea
environment:
  sky: {kind: color, color: '#000000'}
  ambientIntensity: 0
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3.5
        camera: {fov: 45, current: true}
      - id: panel
        posZ: 1.8
        rotY: %g
        light:
          kind: area
          size: [1.5, 1.5]
          intensity: 6
          range: 8
          color: '#ffffff'
      - id: ball
        mesh: sphere
        material: materials/cel.material.yaml
`, rotY)
		}
		// Default area light emits along -Z (towards the sphere at origin); rotY=pi flips it to emit along +Z (away from the sphere).
		frontImg := renderYAML(t, makeAreaScene(0), fsys, scenemodel.ShadingLit)
		backImg := renderYAML(t, makeAreaScene(math.Pi), fsys, scenemodel.ShadingLit)
		fc := frontImg.RGBAAt(w/2, h/2)
		bc := backImg.RGBAAt(w/2, h/2)
		if fc.R < 100 {
			t.Fatalf("toon sphere in front of area light center pixel = %v, want lit (R >= 100)", fc)
		}
		if bc.R > 2 || bc.G > 2 || bc.B > 2 {
			t.Fatalf("toon sphere behind one-sided area light center pixel = %v, want dark", bc)
		}
	})
}
