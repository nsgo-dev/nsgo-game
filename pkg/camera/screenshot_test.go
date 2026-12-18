package camera_test

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func saveScreenshotIfRequested(t *testing.T, name string, img image.Image) {
	t.Helper()
	if os.Getenv("UPDATE_VCAM_SCREENSHOTS") != "1" {
		return
	}
	outDir := filepath.Join("..", "..", "docs", "screenshots", "virtual-cameras")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir screenshots: %v", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(outDir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png %s: %v", name, err)
	}
}

func unitCubeMesh() render3d.Mesh {
	var m render3d.Mesh
	faces := []struct{ n, u, v math3d.Vec3 }{
		{n: math3d.Vec3{X: 1}, u: math3d.Vec3{Z: -1}, v: math3d.Vec3{Y: 1}},
		{n: math3d.Vec3{X: -1}, u: math3d.Vec3{Z: 1}, v: math3d.Vec3{Y: 1}},
		{n: math3d.Vec3{Y: 1}, u: math3d.Vec3{X: 1}, v: math3d.Vec3{Z: -1}},
		{n: math3d.Vec3{Y: -1}, u: math3d.Vec3{X: 1}, v: math3d.Vec3{Z: 1}},
		{n: math3d.Vec3{Z: 1}, u: math3d.Vec3{X: 1}, v: math3d.Vec3{Y: 1}},
		{n: math3d.Vec3{Z: -1}, u: math3d.Vec3{X: -1}, v: math3d.Vec3{Y: 1}},
	}
	for _, f := range faces {
		base := uint32(len(m.Positions))
		for _, c := range [][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
			p := f.n.Add(f.u.Scale(c[0])).Add(f.v.Scale(c[1])).Scale(0.5)
			m.Positions = append(m.Positions, p)
			m.Normals = append(m.Normals, f.n)
			m.UVs = append(m.UVs, math3d.Vec2{X: (c[0] + 1) / 2, Y: (1 - c[1]) / 2})
		}
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	return m
}

func TestVirtualCameraBeforeAfterScreenshots2DAnd3D(t *testing.T) {
	// 1. 2D platformer-style scene: Before (Rig2D zoomed on hero) vs After (Director blends to Group2D framing hero + goal inside Bounds).
	const w2, h2 = 640, 360
	cam2 := &tilemap.Camera{Width: w2, Height: h2, Zoom: 1.5}
	bounds2 := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 960, Height: 360}}
	dir2 := camera.NewDirector2D(cam2)
	dir2.Bounds2D = &bounds2
	dir2.DefaultBlend = camera.BlendDef{Duration: 400 * time.Millisecond, Style: camera.BlendEaseInOut}

	heroPos := core.Point{X: 160, Y: 230}
	goalPos := core.Point{X: 520, Y: 185}

	rig2 := &tilemap.CameraRig{Offset: core.Point{Y: -24}, PositionSpeed: 0}
	rig2.SetZoom(1.6)
	vFollow2 := camera.NewRig2D("follow2d", rig2)
	vFollow2.Rig2DPosFn = func() core.Point { return heroPos }

	vGroup2 := camera.NewGroup2D("boss_group",
		camera.GroupTarget2D{PosFunc: func() core.Point { return heroPos }, Weight: 1, Radius: 28},
		camera.GroupTarget2D{PosFunc: func() core.Point { return goalPos }, Weight: 1, Radius: 28},
	)
	vGroup2.Group2D.Padding = 64
	vGroup2.Group2D.MinZoom = 0.65
	vGroup2.Group2D.MaxZoom = 1.6
	vGroup2.Group2D.PositionSpeed = 0
	vGroup2.Group2D.ZoomSpeed = 0

	dir2.Add(vFollow2, 10)
	dir2.Add(vGroup2, 5)
	dir2.Snap()

	render2D := func(label string) *image.RGBA {
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0x16213e)).FillRect(0, 0, w2, h2)
		d.Save()
		cam2.Apply(d)
		// Sky hills
		d.SetFillColor(core.RGB(0x1f305e)).FillRect(0, 220, 960, 140)
		// Platforms & ground
		d.SetFillColor(core.RGB(0x3a506b)).FillRect(0, 260, 960, 100)
		d.SetFillColor(core.RGB(0x5bc0be)).FillRect(0, 256, 960, 6)
		d.SetFillColor(core.RGB(0x3a506b)).FillRect(300, 200, 110, 16)
		d.SetFillColor(core.RGB(0x3a506b)).FillRect(460, 210, 120, 16)
		// Hero
		d.SetFillColor(core.RGB(0x4ea8de)).FillRect(float32(heroPos.X)-12, float32(heroPos.Y)-28, 24, 28)
		d.SetFillColor(core.RGB(0xf8f9fa)).FillRect(float32(heroPos.X)-6, float32(heroPos.Y)-22, 12, 8)
		// Goal beacon
		d.SetFillColor(core.RGB(0xffbe0b)).FillRect(float32(goalPos.X)-10, float32(goalPos.Y)-34, 20, 34)
		d.SetFillColor(core.RGB(0xfb5607)).FillRect(float32(goalPos.X)-5, float32(goalPos.Y)-28, 10, 14)
		d.Restore()

		// HUD label
		d.SetFillColor(core.RGBA(0x0b1020, 0.78)).FillRect(12, 12, 460, 30)
		d.SetFillColor(core.RGB(0xf1f5f9)).FillText(label, 22, 32, core.Font{Size: 14, Weight: core.FontWeightSemibold})
		return gametest.RenderOps(w2, h2, d)
	}

	before2 := render2D("Before (2D): Rig2D single-target follow (zoom 1.60)")
	saveScreenshotIfRequested(t, "platformer2d-before.png", before2)

	dir2.SetPriority(vGroup2, 20)
	dir2.Step(400 * time.Millisecond)
	after2 := render2D("After (2D): Director to Group2D framing hero + goal")
	saveScreenshotIfRequested(t, "platformer2d-after.png", after2)

	if before2.Bounds().Dx() != w2 || after2.Bounds().Dx() != w2 {
		t.Fatalf("unexpected 2D screenshot dimensions")
	}

	// 2. 3D action-keep style scene: Before (Orbit3D behind hero) vs After (Director blends to Group3D inside Confiner3D).
	const w3, h3 = 640, 360
	sr := gpu.NewSoftwareRenderer(w3, h3, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	boxMesh, err := render3d.UploadMesh(nil, dev, unitCubeMesh(), render3d.MeshUpload{Label: "vcam.cube"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = boxMesh.Close() })

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.55, Y: 0.62, Z: 0.85}, Intensity: 0.45},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -1, Z: -0.5}.Norm(),
			Color:     math3d.Vec3{X: 0.95, Y: 0.95, Z: 1},
			Intensity: 1.7,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, lights, render3d.LightBufferOptions{Label: "vcam.lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })

	firstDraw, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.PBRDrawUniform{}, false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	t.Cleanup(func() { _ = firstDraw.Close() })

	pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), firstDraw.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	hero3 := math3d.Vec3{X: -2.2, Y: 0.9, Z: 1.5}
	enemy3 := math3d.Vec3{X: 3.2, Y: 0.9, Z: -2.0}
	goal3 := math3d.Vec3{X: 0.5, Y: 1.2, Z: -5.0}

	matFloor := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.22, Y: 0.27, Z: 0.34}, Alpha: 1, Roughness: 0.85}
	matWall := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.35, Y: 0.4, Z: 0.48}, Alpha: 1, Roughness: 0.85}
	matHero := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.2, Y: 0.55, Z: 0.95}, Alpha: 1, Roughness: 0.7}
	matEnemy := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.88, Y: 0.28, Z: 0.28}, Alpha: 1, Roughness: 0.7}
	matGoal := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.95, Y: 0.78, Z: 0.18}, Emissive: math3d.Vec3{X: 0.7, Y: 0.5, Z: 0.1}, Alpha: 1, Roughness: 0.25}

	type sceneBox struct {
		model math3d.Mat4
		mat   render3d.PBRMaterial
	}
	boxes := []sceneBox{
		{model: math3d.Translate(math3d.Vec3{Y: -0.25}).Mul(math3d.Scale(math3d.Vec3{X: 14, Y: 0.5, Z: 14})), mat: matFloor},
		{model: math3d.Translate(math3d.Vec3{X: -5, Y: 1.5, Z: -4}).Mul(math3d.Scale(math3d.Vec3{X: 1.4, Y: 3, Z: 1.4})), mat: matWall},
		{model: math3d.Translate(math3d.Vec3{X: 5, Y: 1.5, Z: -4}).Mul(math3d.Scale(math3d.Vec3{X: 1.4, Y: 3, Z: 1.4})), mat: matWall},
		{model: math3d.Translate(hero3).Mul(math3d.Scale(math3d.Vec3{X: 0.9, Y: 1.8, Z: 0.9})), mat: matHero},
		{model: math3d.Translate(enemy3).Mul(math3d.Scale(math3d.Vec3{X: 1.0, Y: 1.8, Z: 1.0})), mat: matEnemy},
		{model: math3d.Translate(goal3).Mul(math3d.RotateY(0.6)).Mul(math3d.Scale(math3d.Vec3{X: 0.8, Y: 1.2, Z: 0.8})), mat: matGoal},
	}
	drawBufs := make([]*render3d.PBRDrawBuffer, len(boxes))
	drawBufs[0] = firstDraw
	firstDraw.Write(dev, render3d.NewPBRDrawUniform(boxes[0].model, boxes[0].mat))
	for i := 1; i < len(boxes); i++ {
		db, err := render3d.NewPBRDrawBuffer(nil, dev, firstDraw.Layout(), render3d.NewPBRDrawUniform(boxes[i].model, boxes[i].mat), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer %d: %v", i, err)
		}
		drawBufs[i] = db
		t.Cleanup(func() { _ = db.Close() })
	}

	cam3 := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(55), float32(w3)/float32(h3), 0.1, 100)
	dir3 := camera.NewDirector3D(cam3)
	dir3.Confiner3D = camera.NewBoxConfiner3D(math3d.AABB{
		Min: math3d.Vec3{X: -12, Y: 1, Z: -12},
		Max: math3d.Vec3{X: 12, Y: 12, Z: 12},
	})
	dir3.DefaultBlend = camera.BlendDef{Duration: 400 * time.Millisecond, Style: camera.BlendEaseInOut}

	orbit := scene3d.NewOrbitController(hero3, 5.5)
	orbit.SetAngles(0, 0.35)
	vOrbit := camera.NewOrbit3D("orbit", orbit)
	vOrbit.Projection = cam3.Projection

	vGroup3 := camera.NewGroup3D("arena_group",
		camera.GroupTarget3D{Pos: hero3, Weight: 1, Radius: 1},
		camera.GroupTarget3D{Pos: enemy3, Weight: 1, Radius: 1},
		camera.GroupTarget3D{Pos: goal3, Weight: 0.7, Radius: 1},
	)
	vGroup3.Projection = cam3.Projection
	vGroup3.Group3D.Mode = camera.GroupFrameDistance
	vGroup3.Group3D.Padding = 1.5
	vGroup3.Group3D.Yaw = 0.28
	vGroup3.Group3D.Pitch = 0.48
	vGroup3.Group3D.PositionSmoothing = 0
	vGroup3.Group3D.ZoomSmoothing = 0

	dir3.Add(vOrbit, 10)
	dir3.Add(vGroup3, 5)
	dir3.Snap()

	render3D := func(name string) *image.RGBA {
		camBuf.WriteCamera(cam3)
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label: "vcam_3d",
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x1e293b),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1,
			},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(pass)
		for i := range boxes {
			pass.SetBindGroup(render3d.PBRDrawGroup, drawBufs[i].BindGroup())
			boxMesh.Draw(pass)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		saveScreenshotIfRequested(t, name, img)
		return img
	}

	before3 := render3D("action3d-before.png")
	dir3.SetPriority(vGroup3, 20)
	dir3.Step(400 * time.Millisecond)
	after3 := render3D("action3d-after.png")

	if before3.Bounds().Dx() != w3 || after3.Bounds().Dx() != w3 {
		t.Fatalf("unexpected 3D screenshot dimensions")
	}
}
