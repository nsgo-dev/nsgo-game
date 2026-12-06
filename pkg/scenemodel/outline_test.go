package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestMaterialFromFileOutline(t *testing.T) {
	rm, err := resource.ParseAs[*resource.Material]([]byte(`type: material
version: 1
name: Ink
baseColor: '#e8c070'
roughness: 0.6
outline:
  color: '#101018'
  width: 2
  space: screen
`))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	m := scenemodel.MaterialFromFile(rm)
	if !m.HasOutline() {
		t.Fatal("HasOutline = false, want true")
	}
	if m.OutlineWidth != 2 || !m.OutlineScreen {
		t.Fatalf("OutlineWidth=%v OutlineScreen=%v, want 2, true", m.OutlineWidth, m.OutlineScreen)
	}
	if math.Abs(float64(m.OutlineColor.W)-1) > 1e-4 {
		t.Fatalf("OutlineColor.W = %v, want 1", m.OutlineColor.W)
	}
	wantR := render3d.SRGBToLinearChannel(16.0 / 255.0)
	wantB := render3d.SRGBToLinearChannel(24.0 / 255.0)
	if math.Abs(float64(m.OutlineColor.X-wantR)) > 1e-5 || math.Abs(float64(m.OutlineColor.Z-wantB)) > 1e-5 {
		t.Fatalf("OutlineColor = %v, want linear RGB (~%v, ~%v, ~%v)", m.OutlineColor, wantR, wantR, wantB)
	}

	// Default space is screen, and world sets OutlineScreen=false.
	worldMat, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\noutline:\n  width: 0.05\n  space: world\n"))
	if err != nil {
		t.Fatalf("ParseAs world: %v", err)
	}
	mw := scenemodel.MaterialFromFile(worldMat)
	if !mw.HasOutline() || mw.OutlineScreen || mw.OutlineWidth != 0.05 {
		t.Fatalf("world MaterialFromFile = %+v", mw)
	}

	// Alpha 0 disables the outline.
	zeroAlpha, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\noutline:\n  color: rgba(16, 16, 24, 0)\n  width: 2\n"))
	if err != nil {
		t.Fatalf("ParseAs zero alpha: %v", err)
	}
	if scenemodel.MaterialFromFile(zeroAlpha).HasOutline() {
		t.Fatal("alpha 0 outline reported HasOutline=true")
	}

	// Blended surface (opacity < 1) skips the outline pass.
	blended, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nopacity: 0.5\noutline:\n  color: '#101018'\n  width: 2\n"))
	if err != nil {
		t.Fatalf("ParseAs blended: %v", err)
	}
	if scenemodel.MaterialFromFile(blended).HasOutline() {
		t.Fatal("blended material reported HasOutline=true")
	}

	// Material without outline has HasOutline=false.
	plain, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nbaseColor: '#e8c070'\n"))
	if err != nil {
		t.Fatalf("ParseAs plain: %v", err)
	}
	if scenemodel.MaterialFromFile(plain).HasOutline() {
		t.Fatal("material without outline reported HasOutline=true")
	}
}

const outlineInkMaterialYAML = `type: material
version: 1
name: Ink
baseColor: '#e8c070'
roughness: 0.6
outline:
  color: '#101018'
  width: 2
  space: screen
`

const outlinePlainMaterialYAML = `type: material
version: 1
name: Ink
baseColor: '#e8c070'
roughness: 0.6
`

const outlineReproSceneYAML = `version: %d
name: Outline
environment:
  sky:
    kind: color
    color: '#d8e0ec'
  ambientColor: '#ffffff'
  ambientIntensity: 0.35
layers:
  - name: level
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          intensity: 2.2
      - id: cam
        "y": 1.6
        posZ: 4.5
        rotX: -0.25
        camera:
          fov: 45
          current: true
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: crate
        x: -1
        "y": 0.5
        rotY: 0.4
        mesh: box
        material: materials/ink.material.yaml
      - id: ball
        x: 1
        "y": 0.5
        mesh: sphere
        material: materials/ink.material.yaml
`

func isDarkOutlinePixel(c color.RGBA) bool {
	return c.R < 40 && c.G < 40 && c.B < 50
}

func TestMaterialOutlineReproGolden(t *testing.T) {
	const w, h = 320, 200
	doc, err := sceneformat.Parse(fmt.Appendf(nil, outlineReproSceneYAML, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	assetsInk := scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlineInkMaterialYAML)},
	})
	got, err := scenemodel.RenderImage(doc, assetsInk, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage with outline: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "material_outline_repro"), got)

	// Render without outline to isolate outline-only pixels.
	assetsPlain := scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlinePlainMaterialYAML)},
	})
	plain, err := scenemodel.RenderImage(doc, assetsPlain, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage without outline: %v", err)
	}

	// Alpha 0 outline must render byte-identically to no outline.
	assetsAlpha0 := scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlinePlainMaterialYAML + "outline:\n  color: rgba(16, 16, 24, 0)\n  width: 2\n  space: screen\n")},
	})
	alpha0, err := scenemodel.RenderImage(doc, assetsAlpha0, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage alpha 0: %v", err)
	}
	if !bytes.Equal(alpha0.Pix, plain.Pix) {
		t.Fatal("outline with alpha 0 differs from material without outline")
	}

	// Project the crate and ball centers so we can cast rays outward from each object's center and verify a closed dark silhouette around every angle (proving SmoothOutlineNormals closes box corners too).
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assetsInk)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	project := func(p math3d.Vec3) (float64, float64) {
		clip := cam.ViewProj().MulVec4(math3d.Vec4{X: p.X, Y: p.Y, Z: p.Z, W: 1})
		ndcX, ndcY := clip.X/clip.W, clip.Y/clip.W
		return (float64(ndcX)*0.5 + 0.5) * float64(w), (0.5 - float64(ndcY)*0.5) * float64(h)
	}
	checkSilhouette := func(name string, img, base *image.RGBA, center math3d.Vec3, full360 bool) {
		t.Helper()
		cx, cy := project(center)
		const rays = 72
		checked, misses := 0, 0
		for i := range rays {
			ang := float64(i) * (2 * math.Pi / rays)
			dx, dy := math.Cos(ang), math.Sin(ang)
			if !full360 && dy > 0 {
				// On the floor-contact repro, the bottom-back of the extruded hull lies behind the foreground floor plane; upper/side rays cover the left, top, right edges and corners.
				continue
			}
			checked++
			hit := false
			for r := 1.0; r < 90.0; r += 0.5 {
				px := int(math.Round(cx + dx*r))
				py := int(math.Round(cy + dy*r))
				if px < 0 || px >= w || py < 0 || py >= h {
					break
				}
				gc := img.RGBAAt(px, py)
				pc := base.RGBAAt(px, py)
				if gc != pc && isDarkOutlinePixel(gc) {
					hit = true
					break
				}
			}
			if !hit {
				misses++
			}
		}
		if misses > 0 {
			t.Errorf("%s silhouette has %d/%d ray gaps with no dark outline pixel (box corners must stay closed)", name, misses, checked)
		}
	}
	checkSilhouette("crate", got, plain, math3d.Vec3{X: -1, Y: 0.5, Z: 0}, false)
	checkSilhouette("ball", got, plain, math3d.Vec3{X: 1, Y: 0.5, Z: 0}, false)

	// Without the floor plane occluding the bottom-back face, every single ray around the full 360° perimeter of both the rotated box (all 6 silhouette corners) and the sphere must hit a closed dark outline pixel, proving SmoothOutlineNormals closes hard-edged corners.
	noFloorDoc := &sceneformat.SceneDoc{
		Version:     doc.Version,
		Name:        doc.Name,
		Environment: doc.Environment,
		Layers: []sceneformat.LayerDoc{{
			Name: doc.Layers[0].Name,
		}},
	}
	for _, o := range doc.Layers[0].Objects {
		if o.ID != "floor" {
			noFloorDoc.Layers[0].Objects = append(noFloorDoc.Layers[0].Objects, o)
		}
	}
	gotNoFloor, err := scenemodel.RenderImage(noFloorDoc, assetsInk, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage noFloor ink: %v", err)
	}
	plainNoFloor, err := scenemodel.RenderImage(noFloorDoc, assetsPlain, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage noFloor plain: %v", err)
	}
	checkSilhouette("crate_360", gotNoFloor, plainNoFloor, math3d.Vec3{X: -1, Y: 0.5, Z: 0}, true)
	checkSilhouette("ball_360", gotNoFloor, plainNoFloor, math3d.Vec3{X: 1, Y: 0.5, Z: 0}, true)

	// Check the floor plane's outer edges have no outline pixels added.
	floorEdgeDark := 0
	for x := 0; x < w; x++ {
		for _, y := range []int{h - 1, h - 2, h - 3} {
			if got.RGBAAt(x, y) != plain.RGBAAt(x, y) {
				floorEdgeDark++
			}
		}
	}
	if floorEdgeDark > 0 {
		t.Errorf("floor edges gained %d changed pixels, want 0 (plane has no outline)", floorEdgeDark)
	}
}

func outlineTwoSpheresScene(t *testing.T, space string, width float32) (*image.RGBA, *image.RGBA) {
	t.Helper()
	const w, h = 320, 180
	matYAML := fmt.Sprintf(`type: material
version: 1
name: SphereInk
baseColor: '#e8c070'
roughness: 0.6
outline:
  color: '#101018'
  width: %g
  space: %s
`, width, space)
	sceneYAML := fmt.Sprintf(`version: %d
name: TwoSpheres
environment:
  sky:
    kind: color
    color: '#d8e0ec'
  ambientColor: '#ffffff'
  ambientIntensity: 0.5
layers:
  - name: level
    objects:
      - id: sun
        rotX: -0.6
        rotY: 0.3
        light:
          kind: directional
          intensity: 1.5
      - id: cam
        "y": 0.5
        posZ: 4
        camera:
          fov: 45
          current: true
      - id: near_ball
        x: -0.65
        "y": 0.5
        posZ: 1.5
        mesh: sphere
        material: materials/ink.material.yaml
      - id: far_ball
        x: 1.15
        "y": 0.5
        posZ: -2.0
        mesh: sphere
        material: materials/ink.material.yaml
`, sceneformat.CurrentVersion)
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(matYAML)},
	}), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage (%s): %v", space, err)
	}
	plain, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlinePlainMaterialYAML)},
	}), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage plain (%s): %v", space, err)
	}
	return img, plain
}

// measureHorizontalOutlineWidth counts outline pixels along the equator row (y = h/2) on both sides of the sphere inside [xMin, xMax) and returns the average thickness per side.
func measureHorizontalOutlineWidth(outlined, plain *image.RGBA, xMin, xMax int) float64 {
	y := outlined.Bounds().Dy() / 2
	count := 0
	for x := xMin; x < xMax; x++ {
		gc := outlined.RGBAAt(x, y)
		pc := plain.RGBAAt(x, y)
		if gc != pc && isDarkOutlinePixel(gc) {
			count++
		}
	}
	return float64(count) / 2.0
}

func TestMaterialOutlineScreenVsWorldGolden(t *testing.T) {
	screenImg, screenPlain := outlineTwoSpheresScene(t, "screen", 4)
	assertReference(t, gametest.GoldenPath("", "material_outline_screen"), screenImg)
	midX := screenImg.Bounds().Dx() / 2
	nearScreen := measureHorizontalOutlineWidth(screenImg, screenPlain, 0, midX)
	farScreen := measureHorizontalOutlineWidth(screenImg, screenPlain, midX, screenImg.Bounds().Dx())
	if nearScreen < 2.5 || farScreen < 2.5 {
		t.Fatalf("screen outline widths = (near=%.1f, far=%.1f), want both >= 2.5 px", nearScreen, farScreen)
	}
	if math.Abs(nearScreen-farScreen) > 1.0 {
		t.Fatalf("space: screen outline widths differ too much: near=%.1f px, far=%.1f px (want within 1 px)", nearScreen, farScreen)
	}

	worldImg, worldPlain := outlineTwoSpheresScene(t, "world", 0.08)
	assertReference(t, gametest.GoldenPath("", "material_outline_world"), worldImg)
	nearWorld := measureHorizontalOutlineWidth(worldImg, worldPlain, 0, midX)
	farWorld := measureHorizontalOutlineWidth(worldImg, worldPlain, midX, worldImg.Bounds().Dx())
	if nearWorld < 3.0 || farWorld <= 0 {
		t.Fatalf("world outline widths = (near=%.1f, far=%.1f), want near >= 3.0 and far > 0", nearWorld, farWorld)
	}
	if nearWorld < farWorld*1.8 {
		t.Fatalf("space: world far sphere is not noticeably thinner: near=%.1f px, far=%.1f px", nearWorld, farWorld)
	}
}

func TestMaterialOutlineVisibilityRangeFrustumAndLOD(t *testing.T) {
	const w, h = 96, 64
	assets := scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlineInkMaterialYAML)},
	})

	// Empty sky-only baseline.
	emptyDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Empty",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 6, Camera: &sceneformat.Camera3DDoc{Current: true}},
			},
		}},
	}
	emptyImg, err := scenemodel.RenderImage(emptyDoc, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage empty: %v", err)
	}

	// 1. visibilityRange hides both surface and outline when beyond end.
	visDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "VisRange",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 6, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{
					ID:              "crate",
					Mesh:            sceneformat.MeshBox,
					Material:        "materials/ink.material.yaml",
					VisibilityRange: &sceneformat.VisibilityRangeDoc{End: 3},
				},
			},
		}},
	}
	visHidden, err := scenemodel.RenderImage(visDoc, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage visHidden: %v", err)
	}
	if !bytes.Equal(visHidden.Pix, emptyImg.Pix) {
		t.Fatal("object hidden by visibilityRange still drew an outline")
	}

	// 2. Frustum culling hides both surface and outline when off-screen.
	frustumDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Frustum",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 6, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "offscreen", X: 25, Mesh: sceneformat.MeshBox, Material: "materials/ink.material.yaml"},
			},
		}},
	}
	frustumImg, err := scenemodel.RenderImage(frustumDoc, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage frustum: %v", err)
	}
	if !bytes.Equal(frustumImg.Pix, emptyImg.Pix) {
		t.Fatal("frustum-culled object still drew an outline")
	}

	// 3. Coarser LOD draws its outline with the coarser LOD's smoothed mesh, not LOD0's.
	fineMesh, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatalf("PrimitiveMesh box: %v", err)
	}
	coarseMesh, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
	if err != nil {
		t.Fatalf("PrimitiveMesh sphere: %v", err)
	}
	mat := scenemodel.Material{
		BaseColor:     math3d.Vec4{X: 0.8, Y: 0.6, Z: 0.2, W: 1},
		Roughness:     0.6,
		AlphaMode:     render3d.AlphaOpaque,
		OutlineColor:  math3d.Vec4{X: 0.005, Y: 0.005, Z: 0.01, W: 1},
		OutlineWidth:  3,
		OutlineScreen: true,
	}

	renderBuilt := func(b *scenemodel.Built, camZ float32) (*image.RGBA, render3d.RenderPlan) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		r, err := scenemodel.NewRenderer(nil, sr.Device(), b, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: camZ}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(float32(w), float32(h))
		if _, err := r.Prepare(cam, render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}}}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0xd8e0ec)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out, r.Plan()
	}

	lodNode := scene3d.NewNode("lod_obj")
	lodBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   lodNode,
			Object: "lod_obj",
			Parts: []scenemodel.Part{{
				Mesh:       fineMesh,
				MeshID:     0,
				Material:   mat,
				MaterialID: 0,
				LODs: []scenemodel.PartLOD{
					{Mesh: fineMesh, MeshID: 0, MaxDistance: 3, Triangles: uint32(len(fineMesh.Indices) / 3), Vertices: uint32(len(fineMesh.Positions))},
					{Mesh: coarseMesh, MeshID: 1, MaxDistance: 0, Triangles: uint32(len(coarseMesh.Indices) / 3), Vertices: uint32(len(coarseMesh.Positions))},
				},
			}},
		}},
		Meshes:    2,
		Materials: 1,
	}
	standaloneCoarse := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   scene3d.NewNode("coarse_only"),
			Object: "coarse_only",
			Parts: []scenemodel.Part{{
				Mesh:       coarseMesh,
				MeshID:     0,
				Material:   mat,
				MaterialID: 0,
			}},
		}},
		Meshes:    1,
		Materials: 1,
	}

	gotCoarse, plan := renderBuilt(lodBuilt, 5)
	if len(plan.Opaque) != 1 || plan.Opaque[0].LODIndex != 1 {
		t.Fatalf("expected LOD 1 selected at distance 5, got plan=%+v", plan.Opaque)
	}
	wantCoarse, _ := renderBuilt(standaloneCoarse, 5)
	if !bytes.Equal(gotCoarse.Pix, wantCoarse.Pix) {
		t.Fatal("coarser LOD render differs from standalone coarse mesh with outline")
	}
}

func TestMaterialOutlineSkipsBlendedShadowOnlyAndProbes(t *testing.T) {
	const w, h = 96, 64

	// 1. Blended material skips outline.
	blendedInk := "type: material\nversion: 1\nbaseColor: '#e8c070'\nopacity: 0.5\noutline:\n  color: '#101018'\n  width: 3\n"
	blendedPlain := "type: material\nversion: 1\nbaseColor: '#e8c070'\nopacity: 0.5\n"
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "BlendedOutline",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.5),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "box", Mesh: sceneformat.MeshBox, Material: "materials/glass.material.yaml"},
			},
		}},
	}
	imgBlendedInk, err := scenemodel.RenderImage(sceneDoc, scenemodel.NewAssets(fstest.MapFS{
		"materials/glass.material.yaml": {Data: []byte(blendedInk)},
	}), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage blended ink: %v", err)
	}
	imgBlendedPlain, err := scenemodel.RenderImage(sceneDoc, scenemodel.NewAssets(fstest.MapFS{
		"materials/glass.material.yaml": {Data: []byte(blendedPlain)},
	}), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage blended plain: %v", err)
	}
	if !bytes.Equal(imgBlendedInk.Pix, imgBlendedPlain.Pix) {
		t.Fatal("blended material with outline must render identically to blended material without outline")
	}

	// 2. castShadow: only draws no outline (and casts the same shadow).
	shadowOnlyDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ShadowOnlyOutline",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.3),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -1.1, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2.5), Shadows: true}},
				{ID: "cam", Y: 2.5, PosZ: 4, RotX: -0.5, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "floor", ScaleX: sceneformat.Float32(8), ScaleZ: sceneformat.Float32(8), Mesh: sceneformat.MeshPlane},
				{ID: "ghost", Y: 0.75, Mesh: sceneformat.MeshBox, Material: "materials/ink.material.yaml", CastShadow: sceneformat.CastShadowOnly},
			},
		}},
	}
	imgShadowInk, err := scenemodel.RenderImage(shadowOnlyDoc, scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlineInkMaterialYAML)},
	}), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage shadow-only ink: %v", err)
	}
	imgShadowPlain, err := scenemodel.RenderImage(shadowOnlyDoc, scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlinePlainMaterialYAML)},
	}), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage shadow-only plain: %v", err)
	}
	if !bytes.Equal(imgShadowInk.Pix, imgShadowPlain.Pix) {
		t.Fatal("castShadow: only object with outline differs from one without outline")
	}

	// 3. Reflection probe baking does not draw outlines.
	probeDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ProbeOutline",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.5),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "crate", PosZ: -2, Mesh: sceneformat.MeshBox, Material: "materials/ink.material.yaml"},
				{ID: "probe", ReflectionProbe: &sceneformat.ReflectionProbeDoc{Resolution: 16}},
			},
		}},
	}
	builtInk, err := scenemodel.Build(probeDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlineInkMaterialYAML)},
	}))
	if err != nil {
		t.Fatalf("Build probe ink: %v", err)
	}
	builtPlain, err := scenemodel.Build(probeDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlinePlainMaterialYAML)},
	}))
	if err != nil {
		t.Fatalf("Build probe plain: %v", err)
	}
	cmInk, err := scenemodel.BakeReflectionProbe(builtInk, builtInk.ReflectionProbes[0], scenemodel.ProbeBakeOptions{Size: 16})
	if err != nil {
		t.Fatalf("BakeReflectionProbe ink: %v", err)
	}
	cmPlain, err := scenemodel.BakeReflectionProbe(builtPlain, builtPlain.ReflectionProbes[0], scenemodel.ProbeBakeOptions{Size: 16})
	if err != nil {
		t.Fatalf("BakeReflectionProbe plain: %v", err)
	}
	for f := range cmInk.Faces {
		for i := range cmInk.Faces[f] {
			if cmInk.Faces[f][i] != cmPlain.Faces[f][i] {
				t.Fatalf("probe face %d texel %d differs with outline: got %v, want %v", f, i, cmInk.Faces[f][i], cmPlain.Faces[f][i])
			}
		}
	}
}

func TestMaterialOutlineRenderImageVariantsMirroredAndDynamic(t *testing.T) {
	const w, h = 96, 64
	doc, err := sceneformat.Parse(fmt.Appendf(nil, outlineReproSceneYAML, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	assetsInk := scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlineInkMaterialYAML)},
	})
	assetsPlain := scenemodel.NewAssets(fstest.MapFS{
		"materials/ink.material.yaml": {Data: []byte(outlinePlainMaterialYAML)},
	})

	// HDR, Unlit, and MSAA=4 paths all draw outlines.
	for _, tc := range []struct {
		name string
		opts scenemodel.RenderImageOptions
	}{
		{"hdr", scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true}},
		{"unlit", scenemodel.RenderImageOptions{Width: w, Height: h, Shading: scenemodel.ShadingUnlit}},
		{"msaa4", scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := scenemodel.RenderImage(doc, assetsInk, tc.opts)
			if err != nil {
				t.Fatalf("RenderImage(%s) ink: %v", tc.name, err)
			}
			plain, err := scenemodel.RenderImage(doc, assetsPlain, tc.opts)
			if err != nil {
				t.Fatalf("RenderImage(%s) plain: %v", tc.name, err)
			}
			darkAdded := 0
			for y := range h {
				for x := range w {
					gc := got.RGBAAt(x, y)
					if gc != plain.RGBAAt(x, y) && isDarkOutlinePixel(gc) {
						darkAdded++
					}
				}
			}
			if darkAdded < 20 {
				t.Fatalf("%s added only %d dark outline pixels, want >= 20", tc.name, darkAdded)
			}
		})
	}

	// Mirrored object (scaleX: -1) draws a closed outline just like an unmirrored object.
	mirroredDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "MirroredOutline",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#d8e0ec"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.5),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "box", RotY: 0.4, ScaleX: sceneformat.Float32(-1), Mesh: sceneformat.MeshBox, Material: "materials/ink.material.yaml"},
			},
		}},
	}
	mirroredInk, err := scenemodel.RenderImage(mirroredDoc, assetsInk, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage mirrored ink: %v", err)
	}
	mirroredPlain, err := scenemodel.RenderImage(mirroredDoc, assetsPlain, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage mirrored plain: %v", err)
	}
	mirroredDark := 0
	for y := range h {
		for x := range w {
			gc := mirroredInk.RGBAAt(x, y)
			if gc != mirroredPlain.RGBAAt(x, y) && isDarkOutlinePixel(gc) {
				mirroredDark++
			}
		}
	}
	if mirroredDark < 20 {
		t.Fatalf("mirrored outlined box added only %d dark outline pixels, want >= 20", mirroredDark)
	}

	// Dynamic Renderer.Add / Remove shares mesh cache and releases outline buffers cleanly.
	baseDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Base",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "plain_box", X: -1.2, Mesh: sceneformat.MeshBox},
			},
		}},
	}
	root := scene3d.NewScene().Root()
	baseBuilt, err := scenemodel.Build(baseDoc, root, assetsInk)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), baseBuilt, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r.SetViewport(float32(w), float32(h))
	lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}}}
	baseStats, err := r.Prepare(cam, lights)
	if err != nil {
		t.Fatalf("Prepare base: %v", err)
	}

	dynBuilt, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{
		ID:       "dyn_ink_box",
		X:        1.2,
		Mesh:     sceneformat.MeshBox,
		Material: "materials/ink.material.yaml",
	}, root, assetsInk)
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	handle, err := r.Add(dynBuilt)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if !handle.Ready() {
		t.Fatal("handle not ready after synchronous Add")
	}
	addedStats, err := r.Prepare(cam, lights)
	if err != nil {
		t.Fatalf("Prepare added: %v", err)
	}
	if addedStats.BufferBytes <= baseStats.BufferBytes {
		t.Fatalf("BufferBytes did not grow after adding outlined box: base=%d added=%d", baseStats.BufferBytes, addedStats.BufferBytes)
	}
	r.Remove(handle)
	afterStats, err := r.Prepare(cam, lights)
	if err != nil {
		t.Fatalf("Prepare after remove: %v", err)
	}
	if afterStats.BufferBytes != baseStats.BufferBytes {
		t.Fatalf("BufferBytes after Remove = %d, want baseline %d", afterStats.BufferBytes, baseStats.BufferBytes)
	}
}
