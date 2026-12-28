package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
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

// triplanarReproSceneYAML is the rotated CSG union repro from #3201: a box, cylinder and sphere combined into one drawable and rotated so every face and seam shows the object-space projection.
const triplanarReproSceneYAML = `version: 2
name: Triplanar
layers:
  - name: level
    objects:
      - id: blockout
        rotX: 0.3
        rotY: 0.6
        material: materials/brick.material.yaml
        csg: {op: union}
        children:
          - id: base
            csg: {shape: box, size: [2, 1, 2]}
          - id: tower
            "y": 1
            csg: {shape: cylinder, radius: 0.6, height: 1.5}
          - id: dome
            "y": 1.9
            csg: {shape: sphere, radius: 0.6}
`

func triplanarAssetsFS(t *testing.T, uv string) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"textures/checker.png":          {Data: checkerPNG(t)},
		"materials/brick.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Brick\nbaseColor: '#ffffff'\ntexture: textures/checker.png\nroughness: 0.8\n" + uv)},
		"materials/plain.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Plain\nbaseColor: '#ffffff'\ntexture: textures/checker.png\nroughness: 0.8\n")},
	}
}

func triplanarCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.4, Y: 2.3, Z: 5.0}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{Y: 0.9}, math3d.Vec3Up())
	return cam
}

// renderTriplanarApp renders built from cam in an nsgotest gpu.View so both the full software GPU profile and nsgotest.NoGPUCompute (which selects the fallback shader variants) are exercised end to end.
func renderTriplanarApp(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, shading scenemodel.Shading, linear bool, clearColor core.Color, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	var (
		post *scenemodel.PostTarget
		r    *scenemodel.Renderer
	)
	viewDepth := gpu.FormatDepth24Plus
	if linear {
		viewDepth = gpu.FormatUndefined
	}
	opts := append([]nsgotest.Option{nsgotest.Size(renderWidth, renderHeight), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "viewport",
			Style:       core.Style{Width: core.Pt(renderWidth), Height: core.Pt(renderHeight)},
			DepthFormat: viewDepth,
			OnReady: func(dev *gpu.Device) {
				var err error
				ro := scenemodel.RendererOptions{Label: "triplanar", DepthFormat: gpu.FormatDepth24Plus}
				if linear {
					post, err = scenemodel.NewPostTarget(cx, dev, built, scenemodel.PostTargetOptions{Width: renderWidth, Height: renderHeight})
					if err != nil {
						t.Fatalf("NewPostTarget: %v", err)
					}
					ro.ColorFormat = post.ColorFormat()
					ro.DepthFormat = post.DepthFormat()
					ro.LinearOutput = true
				}
				r, err = scenemodel.NewRenderer(cx, dev, built, ro)
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				r.SetViewport(renderWidth, renderHeight)
				if err := r.SetShading(shading); err != nil {
					t.Fatalf("SetShading(%v): %v", shading, err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if _, err := r.Prepare(cam, levelLights); err != nil {
					t.Fatalf("Prepare: %v", err)
				}
				if linear {
					pass := frame.BeginRenderPass(post.RenderPassDesc(clearColor))
					r.Draw(pass)
					pass.End()
					display := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "display"})
					if err := post.Resolve(display); err != nil {
						t.Fatalf("Resolve: %v", err)
					}
					display.End()
				} else {
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{
						Label:            "triplanar",
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
				}
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func countDifferingPixels(a, b *image.RGBA, threshold int) int {
	if a.Bounds() != b.Bounds() {
		return -1
	}
	diff := 0
	for i := 0; i < len(a.Pix); i += 4 {
		dr := int(a.Pix[i]) - int(b.Pix[i])
		dg := int(a.Pix[i+1]) - int(b.Pix[i+1])
		db := int(a.Pix[i+2]) - int(b.Pix[i+2])
		if dr < 0 {
			dr = -dr
		}
		if dg < 0 {
			dg = -dg
		}
		if db < 0 {
			db = -db
		}
		if max(dr, dg, db) > threshold {
			diff++
		}
	}
	return diff
}

func maxRGBDiff(a, b *image.RGBA) (maxD, rx, ry int) {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	for y := range h {
		for x := range w {
			ca, cb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			for _, d := range [3]int{int(ca.R) - int(cb.R), int(ca.G) - int(cb.G), int(ca.B) - int(cb.B)} {
				if d < 0 {
					d = -d
				}
				if d > maxD {
					maxD, rx, ry = d, x, y
				}
			}
		}
	}
	return maxD, rx, ry
}

type triplanarMaterialResolver struct {
	sceneformat.AtlasMap
	*resource.Library
}

// TestMaterialFromFileCarriesTriplanar verifies MaterialFromFile maps uv.triplanar, uv.scale and uv.offset for set, unset and localMaterial cases.
func TestMaterialFromFileCarriesTriplanar(t *testing.T) {
	for _, tc := range []struct {
		name          string
		uv            resource.UVSettings
		wantTriplanar bool
		wantTransform render3d.UVTransform
	}{
		{
			name:          "unset",
			uv:            resource.UVSettings{},
			wantTriplanar: false,
			wantTransform: render3d.UVTransform{},
		},
		{
			name:          "triplanar only",
			uv:            resource.UVSettings{Triplanar: true},
			wantTriplanar: true,
			wantTransform: render3d.UVTransform{},
		},
		{
			name:          "triplanar with scale",
			uv:            resource.UVSettings{Scale: [2]float32{2, 2}, Triplanar: true},
			wantTriplanar: true,
			wantTransform: render3d.UVTransform{Scale: [2]float32{2, 2}},
		},
		{
			name:          "triplanar with offset only",
			uv:            resource.UVSettings{Offset: [2]float32{0.25, 0.5}, Triplanar: true},
			wantTriplanar: true,
			wantTransform: render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: [2]float32{0.25, 0.5}},
		},
		{
			name:          "triplanar with scale and offset",
			uv:            resource.UVSettings{Scale: [2]float32{3, 1.5}, Offset: [2]float32{-0.25, 0.75}, Triplanar: true},
			wantTriplanar: true,
			wantTransform: render3d.UVTransform{Scale: [2]float32{3, 1.5}, Offset: [2]float32{-0.25, 0.75}},
		},
		{
			name:          "triplanar false with scale",
			uv:            resource.UVSettings{Scale: [2]float32{2, 2}, Triplanar: false},
			wantTriplanar: false,
			wantTransform: render3d.UVTransform{Scale: [2]float32{2, 2}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := scenemodel.MaterialFromFile(&resource.Material{UV: tc.uv})
			if m.Triplanar != tc.wantTriplanar {
				t.Errorf("Triplanar = %v, want %v", m.Triplanar, tc.wantTriplanar)
			}
			if m.UVTransform != tc.wantTransform {
				t.Errorf("UVTransform = %+v, want %+v", m.UVTransform, tc.wantTransform)
			}
			if tc.uv.Scale == [2]float32{} && m.UVTransform.Normalized().Scale != [2]float32{1, 1} {
				t.Errorf("unset scale normalizes to %v, want [1 1]", m.UVTransform.Normalized().Scale)
			}
		})
	}

	t.Run("localMaterial isolation and hot reload", func(t *testing.T) {
		matV1 := "type: material\nversion: 1\nbaseColor: '#ffffff'\nuv:\n  scale: [2, 2]\n  offset: [0.1, 0.2]\n  triplanar: true\n"
		matV2 := "type: material\nversion: 1\nbaseColor: '#ffffff'\nuv:\n  scale: [2, 2]\n  offset: [0.5, 0.25]\n  triplanar: false\n"
		lib := resource.NewLibrary(fstest.MapFS{
			"materials/brick.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
		})
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "LocalTriplanar",
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{
					{ID: "edited", Material: "materials/brick.material.yaml", LocalMaterial: true},
					{ID: "follower", Material: "materials/brick.material.yaml", LocalMaterial: true},
				},
			}},
		}
		built, err := sceneformat.Build(doc, triplanarMaterialResolver{AtlasMap: sceneformat.AtlasMap{}, Library: lib})
		if err != nil {
			t.Fatalf("sceneformat.Build: %v", err)
		}
		edited := built.Object("edited")
		follower := built.Object("follower")

		// Both local copies start with triplanar enabled from the material file.
		mEdited := scenemodel.MaterialFromFile(edited.Material)
		mFollower := scenemodel.MaterialFromFile(follower.Material)
		if !mEdited.Triplanar || !mFollower.Triplanar {
			t.Fatalf("initial Triplanar = (%v, %v), want (true, true)", mEdited.Triplanar, mFollower.Triplanar)
		}

		// Override UV settings on edited's local copy; follower stays untouched.
		edited.Material.UV.Scale = [2]float32{4, 4}
		edited.Material.UV.Triplanar = false
		mEdited = scenemodel.MaterialFromFile(edited.Material)
		mFollower = scenemodel.MaterialFromFile(follower.Material)
		if mEdited.Triplanar || mEdited.UVTransform.Scale != [2]float32{4, 4} {
			t.Fatalf("edited local Material = %+v, want Triplanar=false Scale=[4 4]", mEdited)
		}
		if !mFollower.Triplanar || mFollower.UVTransform.Scale != [2]float32{2, 2} {
			t.Fatalf("follower local Material = %+v, want Triplanar=true Scale=[2 2]", mFollower)
		}

		// Reloading the source material updates follower's unmodified UV fields and edited's unmodified Offset while preserving edited's Scale and Triplanar.
		if loaded, err := lib.Reload("materials/brick.material.yaml", []byte(matV2)); !loaded || err != nil {
			t.Fatalf("Reload = (%v, %v)", loaded, err)
		}
		built.SyncMaterials()
		mEdited = scenemodel.MaterialFromFile(edited.Material)
		mFollower = scenemodel.MaterialFromFile(follower.Material)
		if mFollower.Triplanar || mFollower.UVTransform.Offset != [2]float32{0.5, 0.25} {
			t.Fatalf("follower after reload = %+v, want Triplanar=false Offset=[0.5 0.25]", mFollower)
		}
		if mEdited.Triplanar || mEdited.UVTransform.Scale != [2]float32{4, 4} || mEdited.UVTransform.Offset != [2]float32{0.5, 0.25} {
			t.Fatalf("edited after reload = %+v, want Triplanar=false Scale=[4 4] Offset=[0.5 0.25]", mEdited)
		}
	})

	t.Run("scenemodel.Build with localMaterial keeps MeshID shared", func(t *testing.T) {
		sceneYAML := `version: 4
layers:
  - name: level
    objects:
      - id: tri_local
        mesh: box
        material: materials/brick.material.yaml
        localMaterial: true
      - id: plain_box
        x: 3
        mesh: box
        material: materials/plain.material.yaml
`
		built := buildUVScene(t, sceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  offset: [0.25, 0]\n  triplanar: true\n"))
		parts := map[string]scenemodel.Part{}
		for _, d := range built.Drawables {
			for _, p := range d.Parts {
				parts[d.Object] = p
			}
		}
		tri, plain := parts["tri_local"], parts["plain_box"]
		if !tri.Material.Triplanar {
			t.Errorf("tri_local Triplanar = false, want true")
		}
		wantUV := render3d.UVTransform{Scale: [2]float32{2, 2}, Offset: [2]float32{0.25, 0}}
		if tri.Material.UVTransform != wantUV {
			t.Errorf("tri_local UVTransform = %+v, want %+v", tri.Material.UVTransform, wantUV)
		}
		if plain.Material.Triplanar {
			t.Errorf("plain_box Triplanar = true, want false")
		}
		if tri.MeshID != plain.MeshID {
			t.Errorf("tri_local MeshID %d != plain_box MeshID %d, want shared mesh", tri.MeshID, plain.MeshID)
		}
		if tri.MaterialID == plain.MaterialID {
			t.Errorf("tri_local and plain_box share MaterialID %d", tri.MaterialID)
		}
	})
}

// TestMaterialTriplanarGoldenFullAndNoGPUCompute renders #3201's rotated CSG union with uv.triplanar: true on both the full software GPU profile and nsgotest.NoGPUCompute (fallback variants), verifies both profiles match and hit the golden reference, and checks that triplanar: false renders differently and matches its own golden.
func TestMaterialTriplanarGoldenFullAndNoGPUCompute(t *testing.T) {
	scenemodel.ClearCSGCache()
	triBuilt := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  triplanar: true\n"))
	cam := triplanarCamera()

	full := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex))
	noCompute := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex), nsgotest.NoGPUCompute())
	if d, x, y := maxRGBDiff(full, noCompute); d > 1 {
		t.Fatalf("full vs NoGPUCompute differed by %d at (%d, %d)", d, x, y)
	}
	assertReference(t, gametest.GoldenPath("", "material_triplanar"), full)

	// Same scene with triplanar: false must match its golden and differ noticeably from triplanar: true.
	scenemodel.ClearCSGCache()
	offBuilt := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  triplanar: false\n"))
	offFull := renderTriplanarApp(t, offBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex))
	offNoCompute := renderTriplanarApp(t, offBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex), nsgotest.NoGPUCompute())
	if d, x, y := maxRGBDiff(offFull, offNoCompute); d > 1 {
		t.Fatalf("triplanar:false full vs NoGPUCompute differed by %d at (%d, %d)", d, x, y)
	}
	assertReference(t, gametest.GoldenPath("", "material_triplanar_off"), offFull)
	if changed := countDifferingPixels(full, offFull, 15); changed < 500 {
		t.Fatalf("triplanar:true vs triplanar:false changed only %d pixels, want visible box-projection difference", changed)
	}
}

// TestMaterialTriplanarObjectSpaceNoSwimmingGolden checks that translating and rotating the CSG union keeps the texture fixed to the object (object-space projection, not swimming) and compares the moved pose with its golden frame.
func TestMaterialTriplanarObjectSpaceNoSwimmingGolden(t *testing.T) {
	const movedSceneYAML = `version: 2
name: TriplanarMoved
layers:
  - name: level
    objects:
      - id: blockout
        x: 0.7
        "y": -0.25
        z: -0.5
        rotX: -0.25
        rotY: 1.5
        rotZ: 0.2
        material: materials/brick.material.yaml
        csg: {op: union}
        children:
          - id: base
            csg: {shape: box, size: [2, 1, 2]}
          - id: tower
            "y": 1
            csg: {shape: cylinder, radius: 0.6, height: 1.5}
          - id: dome
            "y": 1.9
            csg: {shape: sphere, radius: 0.6}
`
	scenemodel.ClearCSGCache()
	movedBuilt := buildUVScene(t, movedSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  triplanar: true\n"))
	cam := triplanarCamera()
	movedFull := renderTriplanarApp(t, movedBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex))
	movedNoCompute := renderTriplanarApp(t, movedBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex), nsgotest.NoGPUCompute())
	if d, x, y := maxRGBDiff(movedFull, movedNoCompute); d > 1 {
		t.Fatalf("moved full vs NoGPUCompute differed by %d at (%d, %d)", d, x, y)
	}
	assertReference(t, gametest.GoldenPath("", "material_triplanar_moved"), movedFull)

	// Rigidly transform both the object and the camera by the same translation and rotation while drawing unlit: under object-space projection the texture stays locked to the mesh and the two frames match; world-space projection would make the checker swim.
	scenemodel.ClearCSGCache()
	built := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  triplanar: true\n"))
	node := built.Objects["blockout"]
	if node == nil {
		t.Fatal("missing blockout node")
	}
	pose1 := node.WorldMatrix()
	cam1 := triplanarCamera()
	frame1 := renderUVScene(t, built, cam1, scenemodel.ShadingUnlit)

	node.SetPosition(math3d.Vec3{X: 3.4, Y: -1.7, Z: 2.3})
	node.SetRotation(math3d.QuatFromEuler(0.75, 1.85, -0.35))
	pose2 := node.WorldMatrix()

	pose1Inv, ok := pose1.Inverse()
	if !ok {
		t.Fatal("pose1 not invertible")
	}
	delta := pose2.Mul(pose1Inv)
	eye2 := delta.TransformPoint(math3d.Vec3{X: 0.4, Y: 2.3, Z: 5.0})
	target2 := delta.TransformPoint(math3d.Vec3{Y: 0.9})
	up2 := delta.TransformDir(math3d.Vec3Up()).Norm()
	cam2 := scene3d.NewPerspectiveCamera(eye2, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam2.LookAt(target2, up2)
	frame2 := renderUVScene(t, built, cam2, scenemodel.ShadingUnlit)

	// Allow a few silhouette/rasterization-edge pixels to differ due to float rounding after rigid transformation, while requiring the interior texture pattern to match.
	_, mismatched := gametest.DiffImageTolerant(frame1, frame2, 6)
	total := renderWidth * renderHeight
	if !(float64(mismatched)/float64(total) <= 0.02) {
		t.Fatalf("object-space triplanar moved frame differed from original at %d/%d pixels (%.2f%%), texture swam", mismatched, total, 100*float64(mismatched)/float64(total))
	}
}

// evalTriplanarCheckerLight evaluates whether the object-space triplanar checker sample at (pos, normal) lands on a light cell on the dominant axis plane, matching the shader's UV projection (YZ: (z,-y), XZ: (x,z), XY: (x,-y)).
func evalTriplanarCheckerLight(pos, normal math3d.Vec3, tr render3d.UVTransform) bool {
	n := tr.Normalized()
	tw := render3d.EvaluateTerrainTriplanarWeights(normal, render3d.DefaultTerrainTriplanarSharp)
	var u, v float32
	switch {
	case tw.X >= tw.Y && tw.X >= tw.Z:
		u, v = pos.Z, -pos.Y
	case tw.Y >= tw.X && tw.Y >= tw.Z:
		u, v = pos.X, pos.Z
	default:
		u, v = pos.X, -pos.Y
	}
	su := u*n.Scale[0] + n.Offset[0]
	sv := v*n.Scale[1] + n.Offset[1]
	col := int(math.Floor(float64(su) * 2))
	row := int(math.Floor(float64(sv) * 2))
	return ((col+row)%2+2)%2 == 0
}

// TestMaterialTriplanarScaleOffsetAndSeamContinuity checks that unset uv.scale acts as [1, 1], uv.scale sets repeats per object-space meter, uv.offset shifts after scaling, and the pattern stays continuous across faces and seams of a CSG union.
func TestMaterialTriplanarScaleOffsetAndSeamContinuity(t *testing.T) {
	// 1. Unset scale with triplanar: true must match explicit scale: [1, 1] bit-for-bit.
	cam := triplanarCamera()
	scenemodel.ClearCSGCache()
	unsetBuilt := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  triplanar: true\n"))
	unsetImg := renderUVScene(t, unsetBuilt, cam, scenemodel.ShadingUnlit)

	scenemodel.ClearCSGCache()
	oneBuilt := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [1, 1]\n  triplanar: true\n"))
	oneImg := renderUVScene(t, oneBuilt, cam, scenemodel.ShadingUnlit)
	if !bytes.Equal(unsetImg.Pix, oneImg.Pix) {
		t.Fatal("triplanar with unset scale differs from explicit scale [1, 1]")
	}

	// 2. Verify checker cells on the +Z face of an axis-aligned CSG union (box + taller cylinder flush with the front) follow uv.scale and uv.offset in object space and remain continuous across the seam.
	const seamSceneYAML = `version: 2
layers:
  - name: level
    objects:
      - id: wall
        material: materials/brick.material.yaml
        csg: {op: union}
        children:
          - id: lower
            csg: {shape: box, size: [2, 1, 2]}
          - id: upper
            "y": 0.9
            csg: {shape: box, size: [1.4, 1, 2]}
`
	frontCam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.45, Z: 4.0}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 20)
	frontCam.LookAt(math3d.Vec3{Y: 0.45}, math3d.Vec3Up())

	for _, tc := range []struct {
		name string
		uv   string
		tr   render3d.UVTransform
	}{
		{"scale 1", "uv:\n  scale: [1, 1]\n  triplanar: true\n", render3d.UVTransform{Scale: [2]float32{1, 1}}},
		{"scale 2", "uv:\n  scale: [2, 2]\n  triplanar: true\n", render3d.UVTransform{Scale: [2]float32{2, 2}}},
		{"scale 2 offset", "uv:\n  scale: [2, 2]\n  offset: [0.25, 0.25]\n  triplanar: true\n", render3d.UVTransform{Scale: [2]float32{2, 2}, Offset: [2]float32{0.25, 0.25}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenemodel.ClearCSGCache()
			built := buildUVScene(t, seamSceneYAML, triplanarAssetsFS(t, tc.uv))
			img := renderUVScene(t, built, frontCam, scenemodel.ShadingUnlit)

			// Sample interior points on the shared z=+1 front face across both the lower box (y in [-0.4, 0.45]) and the upper box (y in [0.55, 1.35]) straddling the y=0.5 CSG seam.
			type sample struct {
				pos   math3d.Vec3
				light bool
			}
			var samples []sample
			n := tc.tr.Normalized()
			for ix := range 25 {
				x := -0.64 + float32(ix)*0.053
				for iy := range 33 {
					y := -0.42 + float32(iy)*0.055
					if math.Abs(float64(y-0.5)) < 0.06 {
						continue
					}
					// Keep away from cell boundaries where linear filtering blends light and dark.
					su := x*n.Scale[0] + n.Offset[0]
					sv := -y*n.Scale[1] + n.Offset[1]
					fu := float64(su)*2 - math.Floor(float64(su)*2)
					fv := float64(sv)*2 - math.Floor(float64(sv)*2)
					if fu < 0.25 || fu > 0.75 || fv < 0.25 || fv > 0.75 {
						continue
					}
					p := math3d.Vec3{X: x, Y: y, Z: 1}
					samples = append(samples, sample{pos: p, light: evalTriplanarCheckerLight(p, math3d.Vec3{Z: 1}, tc.tr)})
				}
			}
			if len(samples) < 12 {
				t.Fatalf("only %d interior samples", len(samples))
			}
			lo, hi := math.MaxInt, 0
			lum := make([]int, len(samples))
			for i, s := range samples {
				px, py := projectPoint(frontCam, s.pos)
				c := img.RGBAAt(px, py)
				lum[i] = int(c.R) + int(c.G) + int(c.B)
				lo, hi = min(lo, lum[i]), max(hi, lum[i])
			}
			if hi-lo < 150 {
				t.Fatalf("luminance span %d..%d, want both checker colors", lo, hi)
			}
			mid := (lo + hi) / 2
			wrong := 0
			for i, s := range samples {
				if (lum[i] > mid) != s.light {
					wrong++
				}
			}
			if wrong > 0 {
				t.Errorf("%d of %d samples had the wrong checker color across the CSG seam for %+v", wrong, len(samples), tc.tr)
			}
		})
	}
}

// TestMaterialTriplanarUnlitAndLinearOutput verifies ShadingUnlit and RendererOptions.LinearOutput both apply triplanar projection on the full and NoGPUCompute profiles.
func TestMaterialTriplanarUnlitAndLinearOutput(t *testing.T) {
	cam := triplanarCamera()
	scenemodel.ClearCSGCache()
	triBuilt := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  triplanar: true\n"))
	scenemodel.ClearCSGCache()
	offBuilt := buildUVScene(t, triplanarReproSceneYAML, triplanarAssetsFS(t, "uv:\n  scale: [2, 2]\n  triplanar: false\n"))

	t.Run("ShadingUnlit", func(t *testing.T) {
		unlitTriFull := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingUnlit, false, core.RGB(clearHex))
		unlitTriNoCompute := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingUnlit, false, core.RGB(clearHex), nsgotest.NoGPUCompute())
		if d, x, y := maxRGBDiff(unlitTriFull, unlitTriNoCompute); d > 1 {
			t.Fatalf("unlit full vs NoGPUCompute differed by %d at (%d, %d)", d, x, y)
		}
		unlitOff := renderTriplanarApp(t, offBuilt, cam, scenemodel.ShadingUnlit, false, core.RGB(clearHex))
		if changed := countDifferingPixels(unlitTriFull, unlitOff, 15); changed < 500 {
			t.Fatalf("unlit triplanar:true vs triplanar:false changed only %d pixels, want projected texture", changed)
		}
		// Unlit must also differ from lit shading on the same triplanar scene.
		litTri := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingLit, false, core.RGB(clearHex))
		if changed := countDifferingPixels(unlitTriFull, litTri, 15); changed < 500 {
			t.Fatalf("unlit vs lit triplanar changed only %d pixels", changed)
		}
	})

	t.Run("LinearOutput", func(t *testing.T) {
		black := core.RGB(0x000000)
		linTriFull := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingLit, true, black)
		linTriNoCompute := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingLit, true, black, nsgotest.NoGPUCompute())
		if d, x, y := maxRGBDiff(linTriFull, linTriNoCompute); d > 1 {
			t.Fatalf("linear full vs NoGPUCompute differed by %d at (%d, %d)", d, x, y)
		}
		linOff := renderTriplanarApp(t, offBuilt, cam, scenemodel.ShadingLit, true, black)
		if changed := countDifferingPixels(linTriFull, linOff, 15); changed < 500 {
			t.Fatalf("linear triplanar:true vs triplanar:false changed only %d pixels, want projected texture", changed)
		}
		// LinearOutput resolved through PostTarget with default tone map matches in-shader ShadingLit within a couple of 8-bit steps.
		litTri := renderTriplanarApp(t, triBuilt, cam, scenemodel.ShadingLit, false, black)
		if d, x, y := maxRGBDiff(linTriFull, litTri); d > 3 {
			t.Fatalf("linear resolved vs in-shader lit triplanar differed by %d at (%d, %d), want <= 3", d, x, y)
		}
	})
}

func alphaCheckerPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			a := uint8(255)
			if (x/8+y/8)%2 == 1 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 230, G: 210, B: 180, A: a})
		}
	}
	var buf bytes.Buffer
	writePNG(t, &buf, img)
	return buf.Bytes()
}

// TestMaterialTriplanarComposesWithPBRNormalAlphaHashObjectIDColor0SSROutlineTransmissionAndEdgeCases checks that uv.triplanar (visibility.y bit 17) composes cleanly with PBR maps, Whiteout triplanar normal maps, AlphaMask/AlphaHash (visibility.y bit 16), ObjectID AOV (visibility.z), COLOR_0 vertex colors, SSR, outlines, transmission, GPU resource cleanup and degenerate/non-finite inputs.
func TestMaterialTriplanarComposesWithPBRNormalAlphaHashObjectIDColor0SSROutlineTransmissionAndEdgeCases(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.3, Y: 0.6, Z: 3.2}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	t.Run("pbr maps and normal map", func(t *testing.T) {
		var tiltBuf, flatBuf bytes.Buffer
		writePNG(t, &tiltBuf, tiltedNormalMap(math3d.Vec3{X: 0.7, Y: 0.5, Z: 0.5}))
		writePNG(t, &flatBuf, tiltedNormalMap(math3d.Vec3{Z: 1}))

		mkFS := func(tri bool, normalData []byte) fstest.MapFS {
			uv := "uv:\n  scale: [2, 2]\n  triplanar: false\n"
			if tri {
				uv = "uv:\n  scale: [2, 2]\n  triplanar: true\n"
			}
			return fstest.MapFS{
				"textures/checker.png": {Data: checkerPNG(t)},
				"textures/normal.png":  {Data: normalData},
				"materials/pbr.material.yaml": {Data: []byte(
					"type: material\nversion: 1\nname: PBR\nbaseColor: '#d0d0d0'\nmetallic: 0.6\nroughness: 0.7\nemissive: '#301000'\ntexture: textures/checker.png\normMap: textures/checker.png\nemissiveMap:\n  texture: textures/checker.png\nnormalMap:\n  texture: textures/normal.png\n  scale: 1.5\n" + uv,
				)},
			}
		}
		const sceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: orb
        mesh: sphere
        rotX: 0.35
        rotY: 0.55
        material: materials/pbr.material.yaml
`
		triTilted := renderUVScene(t, buildUVScene(t, sceneYAML, mkFS(true, tiltBuf.Bytes())), cam, scenemodel.ShadingLit)
		triFlat := renderUVScene(t, buildUVScene(t, sceneYAML, mkFS(true, flatBuf.Bytes())), cam, scenemodel.ShadingLit)
		uvTilted := renderUVScene(t, buildUVScene(t, sceneYAML, mkFS(false, tiltBuf.Bytes())), cam, scenemodel.ShadingLit)

		if changed := countDifferingPixels(triTilted, triFlat, 8); changed < 150 {
			t.Fatalf("triplanar tilted normalMap vs flat normalMap changed only %d pixels, want visible Whiteout perturbation", changed)
		}
		if changed := countDifferingPixels(triTilted, uvTilted, 10); changed < 150 {
			t.Fatalf("triplanar PBR+normalMap vs UV-mapped changed only %d pixels", changed)
		}
	})

	t.Run("alpha hash, cutout and ObjectID AOV", func(t *testing.T) {
		files := fstest.MapFS{
			"textures/cutout.png": {Data: alphaCheckerPNG(t)},
			"materials/hash.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.65\nalpha:\n  mode: hash\ntexture: textures/cutout.png\nuv:\n  scale: [2, 2]\n  triplanar: true\n",
			)},
			"materials/cutout.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#ffffff'\nalpha:\n  mode: cutout\n  cutoff: 0.5\ntexture: textures/cutout.png\nuv:\n  scale: [2, 2]\n  triplanar: true\n",
			)},
		}
		const sceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: hashed
        x: -0.75
        mesh: box
        rotY: 0.4
        material: materials/hash.material.yaml
      - id: cutout
        x: 0.75
        mesh: box
        rotY: 0.4
        material: materials/cutout.material.yaml
`
		built := buildUVScene(t, sceneYAML, files)
		idImg := renderTriplanarApp(t, built, cam, scenemodel.ShadingObjectID, false, core.RGB(0x000000))
		wantHashed := scenemodel.ObjectIDColor("hashed")
		wantCutout := scenemodel.ObjectIDColor("cutout")
		countColor := func(c core.Color) int {
			wr, wg, wb := uint8(c>>24&0xff), uint8(c>>16&0xff), uint8(c>>8&0xff)
			n := 0
			for i := 0; i < len(idImg.Pix); i += 4 {
				if idImg.Pix[i] == wr && idImg.Pix[i+1] == wg && idImg.Pix[i+2] == wb {
					n++
				}
			}
			return n
		}
		if n := countColor(wantHashed); n < 80 {
			t.Fatalf("ShadingObjectID matched only %d pixels for hashed triplanar object (ObjectID %v)", n, wantHashed)
		}
		if n := countColor(wantCutout); n < 80 {
			t.Fatalf("ShadingObjectID matched only %d pixels for cutout triplanar object (ObjectID %v)", n, wantCutout)
		}
	})

	t.Run("COLOR_0 vertex colors with triplanar override", func(t *testing.T) {
		box, err := scenemodel.PrimitiveMesh("box")
		if err != nil {
			t.Fatalf("PrimitiveMesh: %v", err)
		}
		colors := make([]math3d.Vec4, len(box.Positions))
		collapsedUVs := make([]math3d.Vec2, len(box.Positions))
		for i := range colors {
			colors[i] = math3d.Vec4{X: 0.2, Y: 0.9, Z: 0.2, W: 1}
			collapsedUVs[i] = math3d.Vec2{X: 0.1, Y: 0.1}
		}
		idx16 := make([]uint16, len(box.Indices))
		for i, v := range box.Indices {
			idx16[i] = uint16(v)
		}
		gltfBytes := buildVCGLTF(t, vcGLTFSpec{
			positions: box.Positions,
			normals:   box.Normals,
			uvs:       collapsedUVs,
			indices:   idx16,
			colors:    colors,
			colorType: "VEC4",
			baseColor: [4]float32{1, 1, 1, 1},
			roughness: 0.8,
		})
		mkScene := func(tri bool) *image.RGBA {
			uv := "uv:\n  scale: [2, 2]\n  triplanar: false\n"
			if tri {
				uv = "uv:\n  scale: [2, 2]\n  triplanar: true\n"
			}
			fs := fstest.MapFS{
				"models/vc.gltf":       {Data: gltfBytes},
				"textures/checker.png": {Data: checkerPNG(t)},
				"materials/tri.material.yaml": {Data: []byte(
					"type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.8\ntexture: textures/checker.png\n" + uv,
				)},
			}
			const yml = `version: 4
layers:
  - name: level
    objects:
      - id: vc
        model: models/vc.gltf
        rotX: 0.35
        rotY: 0.55
        material: materials/tri.material.yaml
`
			return renderUVScene(t, buildUVScene(t, yml, fs), cam, scenemodel.ShadingUnlit)
		}
		imgTri := mkScene(true)
		imgUV := mkScene(false)
		if changed := countDifferingPixels(imgTri, imgUV, 12); changed < 150 {
			t.Fatalf("COLOR_0 + triplanar vs UV-mapped changed only %d pixels", changed)
		}
		// Verify green vertex color tint multiplied the triplanar checker texture.
		greenDominant := 0
		for i := 0; i < len(imgTri.Pix); i += 4 {
			if imgTri.Pix[i+1] > imgTri.Pix[i]+30 && imgTri.Pix[i+1] > imgTri.Pix[i+2]+30 {
				greenDominant++
			}
		}
		if greenDominant < 200 {
			t.Fatalf("COLOR_0 + triplanar produced only %d green-tinted pixels, want >= 200", greenDominant)
		}
	})

	t.Run("SSR, outline, transmission and GPU Close cleanliness", func(t *testing.T) {
		baseTex, baseBuf := render3d.ResourceTotals()
		fs := fstest.MapFS{
			"textures/checker.png": {Data: checkerPNG(t)},
			"materials/gloss.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#c0c8d0'\nroughness: 0.15\ntexture: textures/checker.png\nuv:\n  scale: [2, 2]\n  triplanar: true\noutline:\n  color: '#101010'\n  width: 2\n  space: screen\n",
			)},
			"materials/glass.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.1\ntransmission: 0.8\nior: 1.5\ntexture: textures/checker.png\nuv:\n  scale: [2, 2]\n  triplanar: true\n",
			)},
		}
		const yml = `version: 4
environment:
  sky:
    kind: color
    color: '#283040'
  ssr:
    maxSteps: 16
    roughnessCutoff: 0.5
layers:
  - name: level
    objects:
      - id: sun
        rotX: -0.7
        rotY: 0.4
        light:
          kind: directional
          intensity: 2.5
      - id: solid
        x: -0.7
        rotY: 0.5
        mesh: box
        material: materials/gloss.material.yaml
      - id: glass
        x: 0.7
        rotY: 0.3
        mesh: box
        material: materials/glass.material.yaml
`
		built := buildUVScene(t, yml, fs)
		sr := gpu.NewSoftwareRendererFromConfig(64, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "triplanar.compose",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		r.SetViewport(64, 48)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "scene",
			Width:       64,
			Height:      48,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget: %v", err)
		}
		dst, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "dst",
			Width:       64,
			Height:      48,
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			_ = rt.Close()
			t.Fatalf("CreateRenderTarget dst: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x283040))}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if err := r.RecordPost(enc, rt.Color, rt.Depth, dst.Color); err != nil {
			t.Fatalf("RecordPost: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		_ = dst.Close()
		_ = rt.Close()
		if err := r.Close(); err != nil {
			t.Fatalf("Renderer.Close: %v", err)
		}
		afterTex, afterBuf := render3d.ResourceTotals()
		if afterTex != baseTex || afterBuf != baseBuf {
			t.Errorf("GPU resources leaked after Close: textures %d->%d, buffers %d->%d", baseTex, afterTex, baseBuf, afterBuf)
		}
	})

	t.Run("degenerate zero normals and non-finite UVTransform", func(t *testing.T) {
		m, err := scenemodel.PrimitiveMesh("box")
		if err != nil {
			t.Fatalf("PrimitiveMesh: %v", err)
		}
		for i := range m.Normals {
			m.Normals[i] = math3d.Vec3{}
		}
		nan := float32(math.NaN())
		posInf := float32(math.Inf(1))
		negInf := float32(math.Inf(-1))

		root := scene3d.NewScene().Root()
		n := scene3d.NewNode("zero_norm")
		_ = root.AddChild(n)
		part := scenemodel.Part{
			Mesh: m,
			Material: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.9, Y: 0.6, Z: 0.3, W: 1},
				Roughness:   0.8,
				Triplanar:   true,
				UVTransform: render3d.UVTransform{Scale: [2]float32{nan, posInf}, Offset: [2]float32{nan, negInf}},
			},
			MeshID:     1,
			MaterialID: 1,
		}
		d := &scenemodel.Drawable{Node: n, Object: "zero_norm", Parts: []scenemodel.Part{part}}
		built := &scenemodel.Built{
			Objects:   map[string]*scene3d.Node{"zero_norm": n},
			Drawables: []*scenemodel.Drawable{d},
		}
		img := renderTriplanarApp(t, built, cam, scenemodel.ShadingUnlit, false, core.RGB(0x000000))
		nonBlack := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 10 || img.Pix[i+1] > 10 || img.Pix[i+2] > 10 {
				nonBlack++
			}
		}
		if nonBlack < 200 {
			t.Fatalf("degenerate zero-normal triplanar box drew only %d non-black pixels, want >= 200", nonBlack)
		}
	})
}
