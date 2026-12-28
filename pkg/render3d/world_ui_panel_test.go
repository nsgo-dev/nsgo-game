package render3d_test

import (
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func testWorldUIScope(t *testing.T) *core.Scope {
	t.Helper()
	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	return root
}

func worldUIPanelResourceBytes() (texBytes, bufBytes uint64, count int) {
	for _, r := range render3d.Resources() {
		if r.Owner != "world_ui_panel" {
			continue
		}
		count++
		switch r.Kind {
		case render3d.GPUResourceTexture:
			texBytes += r.Bytes
		case render3d.GPUResourceBuffer:
			bufBytes += r.Bytes
		}
	}
	return texBytes, bufBytes, count
}

func TestWorldUIPanelRotatedWallOcclusionAndInteraction(t *testing.T) {
	for _, reversedZ := range []bool{false, true} {
		name := "standard-z"
		if reversedZ {
			name = "reversed-z"
		}
		t.Run(name, func(t *testing.T) {
			const (
				viewW = 160
				viewH = 120
			)
			sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth32Float)
			t.Cleanup(sr.Close)
			dev := sr.Device()

			// Build a live gameui panel with a toggleable button + slider + label.
			toggled := false
			var btn *gameui.Button
			btn = &gameui.Button{
				Text:       "OFF",
				Height:     96,
				Background: core.RGB(0x1e64dc), // vivid blue when OFF
				TextColor:  core.RGB(0xffffff),
				OnClick: func() {
					toggled = !toggled
					if toggled {
						btn.Text = "ON"
						btn.Background = core.RGB(0x1ec850) // vivid green when ON
					} else {
						btn.Text = "OFF"
						btn.Background = core.RGB(0x1e64dc)
					}
				},
			}
			slider := &gameui.Slider{
				Label:  "Power",
				Min:    0,
				Max:    100,
				Value:  25,
				Height: 40,
			}
			root := gameui.NewRoot(&gameui.Panel{
				Background: core.RGB(0x283246),
				Border:     core.RGB(0x7090b0),
				Padding:    core.Edges{Top: 12, Right: 12, Bottom: 12, Left: 12},
				Child: &gameui.VBox{
					Spacing: 12,
					Children: []gameui.Widget{
						btn,
						slider,
					},
				},
			})

			cam := &scene3d.Camera{
				Pos: math3d.Vec3{X: 0, Y: 0, Z: 0},
				Rot: math3d.QuatIdentity(),
				Projection: scene3d.Projection{
					Kind:      scene3d.ProjectionPerspective,
					FOVY:      math3d.DegToRad(50),
					Aspect:    float32(viewW) / float32(viewH),
					Near:      0.1,
					Far:       50,
					ReversedZ: reversedZ,
				},
			}
			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer func() { _ = camBuf.Close() }()
			camBuf.WriteCamera(cam)

			panelRot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(18))
			panelPos := math3d.Vec3{X: 0, Y: 0, Z: -2.6}
			panel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
				Label:        "wall-panel",
				Root:         root,
				PixelWidth:   256,
				PixelHeight:  192,
				WorldWidth:   2.2,
				WorldHeight:  1.65,
				Pos:          panelPos,
				Rot:          panelRot,
				Lighting:     render3d.WorldUIPanelUnlit,
				ColorFormat:  dev.SurfaceFormat(),
				DepthFormat:  gpu.FormatDepth32Float,
				ReversedZ:    reversedZ,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewWorldUIPanel: %v", err)
			}
			defer func() { _ = panel.Close() }()

			// Foreground occluding 3D red box positioned in front of the right half of the panel.
			boxCPU, err := mesh3d.BoxMesh(1.0, 2.0, 0.3, 1, 1, 1)
			if err != nil {
				t.Fatalf("BoxMesh: %v", err)
			}
			boxOffset := math3d.Vec3{X: 0.65, Y: 0, Z: -1.6}
			boxColored := render3d.ColoredMesh{
				Positions: make([]math3d.Vec3, len(boxCPU.Positions)),
				Normals:   boxCPU.Normals,
				UVs:       boxCPU.UVs,
				Colors:    make([]math3d.Vec4, len(boxCPU.Positions)),
				Indices:   boxCPU.Indices,
			}
			for i, v := range boxCPU.Positions {
				boxColored.Positions[i] = v.Add(boxOffset)
				boxColored.Colors[i] = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
			}
			boxGPU, err := render3d.UploadColoredMesh(nil, dev, boxColored, render3d.MeshUpload{Label: "occluder-box"})
			if err != nil {
				t.Fatalf("UploadColoredMesh: %v", err)
			}
			defer func() { _ = boxGPU.Close() }()

			defs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Label: "occ-defs"})
			if err != nil {
				t.Fatalf("NewMaterialDefaults: %v", err)
			}
			defer func() { _ = defs.Close() }()
			boxMat, err := render3d.NewGPUUnlitMaterial(nil, dev, defs, render3d.DefaultUnlitMaterial(), render3d.MaterialUpload{Label: "occ-mat"})
			if err != nil {
				t.Fatalf("NewGPUUnlitMaterial: %v", err)
			}
			defer func() { _ = boxMat.Close() }()
			boxPipe, err := render3d.NewUnlitPipeline(nil, dev, camBuf.Layout(), defs.UnlitLayout(), render3d.UnlitPipelineOptions{
				Label:       "occ-pipe",
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth32Float,
				ReversedZ:   reversedZ,
			})
			if err != nil {
				t.Fatalf("NewUnlitPipeline: %v", err)
			}
			defer func() { _ = boxPipe.Close() }()

			clearDepth := float32(1.0)
			if reversedZ {
				clearDepth = 0.0
			}
			renderFrame := func() {
				enc := dev.BeginEncoder()
				if err := panel.SyncPass(enc); err != nil {
					t.Fatalf("SyncPass: %v", err)
				}
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: core.RGB(0x000000),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreDiscard,
						ClearDepth:   clearDepth,
					},
				})
				// Draw UI panel first, then foreground occluder box second (and rely on depth test!).
				if err := panel.Draw(pass, camBuf); err != nil {
					t.Fatalf("panel.Draw: %v", err)
				}
				pass.SetPipeline(boxPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				boxMat.Bind(pass)
				boxGPU.Draw(pass)
				pass.End()
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
			}

			// Initial frame renders and uploads once.
			renderFrame()
			if panel.RedrawCount() != 1 || panel.UploadCount() != 1 {
				t.Fatalf("initial counts = (%d, %d), want (1, 1)", panel.RedrawCount(), panel.UploadCount())
			}

			// Project the left side of the button onto screen coordinates.
			b := btn.Bounds()
			if !(b.Size.Width > 0) || !(b.Size.Height > 0) {
				t.Fatalf("button was not laid out: bounds=%+v", b)
			}
			// Sample at 25% across the button width (uncovered left side) and 50% down the button height.
			btnLocalU := (float32(b.Origin.X) + float32(b.Size.Width)*0.25) / 256.0
			btnLocalV := (float32(b.Origin.Y) + float32(b.Size.Height)*0.5) / 192.0
			btnLocal3D := math3d.Vec3{
				X: (btnLocalU - 0.5) * 2.2,
				Y: (0.5 - btnLocalV) * 1.65,
				Z: 0,
			}
			btnWorld3D := panel.WorldMatrix().TransformPoint(btnLocal3D)
			btnScreen, _, visible := cam.WorldToScreen(btnWorld3D, viewW, viewH)
			if !visible {
				t.Fatalf("button world point %v not visible in camera", btnWorld3D)
			}

			// Verify uncovered button pixel is vivid blue (OFF state) and NOT black background.
			imgBefore := sr.Image()
			bx, by := int(math.Round(float64(btnScreen.X))), int(math.Round(float64(btnScreen.Y)))
			cBefore := imgBefore.RGBAAt(bx, by)
			if cBefore.B < 150 || cBefore.G > 140 || cBefore.R > 80 {
				t.Fatalf("expected blue OFF button pixel at (%d,%d), got %+v", bx, by, cBefore)
			}

			// Verify foreground red box occludes the covered right half of the panel.
			occWorld := panel.WorldMatrix().TransformPoint(math3d.Vec3{X: 0.65, Y: 0.1, Z: 0})
			occScreen, _, occVis := cam.WorldToScreen(occWorld, viewW, viewH)
			if !occVis {
				t.Fatalf("occluded panel point %v not visible", occWorld)
			}
			ox, oy := int(math.Round(float64(occScreen.X))), int(math.Round(float64(occScreen.Y)))
			cOcc := imgBefore.RGBAAt(ox, oy)
			if cOcc.R < 200 || cOcc.G > 30 || cOcc.B > 30 {
				t.Fatalf("expected foreground red box to occlude panel at (%d,%d), got %+v", ox, oy, cOcc)
			}

			// Cast 3D screen ray onto the button: hover -> press -> release.
			ray := cam.ScreenRay(btnScreen.X, btnScreen.Y, viewW, viewH)
			hit, hovered := panel.OnRayMove(ray, 0)
			if !hovered || hit.Panel != panel || !hit.FrontFace {
				t.Fatalf("OnRayMove on button failed: hovered=%v hit=%+v", hovered, hit)
			}
			if root.Hovered() != btn {
				t.Fatalf("expected root.Hovered() == btn, got %T", root.Hovered())
			}
			if _, downOK := panel.OnRayDown(ray, core.MouseButtonLeft, 0); !downOK {
				t.Fatal("OnRayDown on button returned false")
			}
			if _, upOK := panel.OnRayUp(ray, core.MouseButtonLeft, 0); !upOK {
				t.Fatal("OnRayUp on button returned false")
			}
			if !toggled || btn.Text != "ON" {
				t.Fatalf("click did not toggle button: toggled=%v text=%q", toggled, btn.Text)
			}

			// Re-render while still hovering: triggers 1 redraw & upload and shows hover highlight!
			renderFrame()
			if panel.RedrawCount() != 2 || panel.UploadCount() != 2 {
				t.Fatalf("post-click counts = (%d, %d), want (2, 2)", panel.RedrawCount(), panel.UploadCount())
			}
			cHover := sr.Image().RGBAAt(bx, by)
			if cHover == cBefore {
				t.Fatalf("expected hovered post-click pixel at (%d,%d) to differ from initial %+v", bx, by, cBefore)
			}

			// Move pointer off panel so button settles into its toggled green ON color.
			panel.OnPointerLeave()
			renderFrame()
			if panel.RedrawCount() != 3 || panel.UploadCount() != 3 {
				t.Fatalf("post-leave counts = (%d, %d), want (3, 3)", panel.RedrawCount(), panel.UploadCount())
			}
			imgAfter := sr.Image()
			cAfter := imgAfter.RGBAAt(bx, by)
			if cAfter.G < 150 || cAfter.B > 130 {
				t.Fatalf("expected green ON button pixel at (%d,%d) after click+leave, got %+v (was %+v)", bx, by, cAfter, cBefore)
			}

			// 10 idle frames must perform 0 redraws and 0 GPU uploads.
			redrawsBeforeIdle := panel.RedrawCount()
			uploadsBeforeIdle := panel.UploadCount()
			for range 10 {
				if panel.Step(16 * time.Millisecond) {
					t.Fatal("idle Step(16ms) unexpectedly reported visual change")
				}
				renderFrame()
			}
			if panel.RedrawCount() != redrawsBeforeIdle || panel.UploadCount() != uploadsBeforeIdle {
				t.Fatalf("idle frames triggered redraw/upload: before=(%d,%d) after=(%d,%d)",
					redrawsBeforeIdle, uploadsBeforeIdle, panel.RedrawCount(), panel.UploadCount())
			}
		})
	}
}

func TestWorldUIPanelCurvedCylinderRayAndRender(t *testing.T) {
	const (
		viewW = 96
		viewH = 64
	)
	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{X: 0, Y: 0, Z: 2.0},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(60), float32(viewW)/float32(viewH), 0.1, 50),
	}
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.WriteCamera(cam)

	// Concave cylinder centered at (0, 0, +2.0), radius = 2.0, arc width = pi (90 deg each side).
	const (
		radius = float32(2.0)
		worldW = float32(math.Pi * 0.6) // ~108 deg total arc
		worldH = float32(1.2)
		pixelW = 400
		pixelH = 200
	)
	makeCurved := func(doubleSided bool, curvature, cylRadius float32) *render3d.WorldUIPanel {
		t.Helper()
		p, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
			Label: "curved",
			Draw: func(d *core.Drawing, b core.Bounds) {
				d.SetFillColor(core.RGB(0x20a0ff)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
			},
			PixelWidth:     pixelW,
			PixelHeight:    pixelH,
			WorldWidth:     worldW,
			WorldHeight:    worldH,
			CylinderRadius: cylRadius,
			Curvature:      curvature,
			Segments:       32,
			DoubleSided:    doubleSided,
			ColorFormat:    dev.SurfaceFormat(),
			DepthFormat:    gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewWorldUIPanel curved: %v", err)
		}
		return p
	}

	concave := makeCurved(false, 0, radius)
	defer func() { _ = concave.Close() }()

	if !(math.Abs(float64(concave.CylinderRadius()-radius)) <= 1e-4) {
		t.Fatalf("CylinderRadius() = %v, want %v", concave.CylinderRadius(), radius)
	}
	if !(math.Abs(float64(concave.Curvature()-1/radius)) <= 1e-4) {
		t.Fatalf("Curvature() = %v, want %v", concave.Curvature(), 1/radius)
	}

	// Rays originating from the cylinder center (0, 0, +radius) aiming outward at known (u, v) points.
	samples := [][2]float64{
		{0.5, 0.5},
		{0.15, 0.25},
		{0.85, 0.75},
		{0.25, 0.8},
	}
	totalArc := float64(worldW) / float64(radius)
	for _, uv := range samples {
		wantU, wantV := uv[0], uv[1]
		theta := (wantU - 0.5) * totalArc
		target := math3d.Vec3{
			X: float32(float64(radius) * math.Sin(theta)),
			Y: float32((0.5 - wantV) * float64(worldH)),
			Z: float32(float64(radius) * (1 - math.Cos(theta))),
		}
		origin := math3d.Vec3{X: 0, Y: 0, Z: radius}
		ray := math3d.Ray{Origin: origin, Dir: target.Sub(origin).Norm()}
		hit, ok := concave.HitTest(ray)
		if !ok {
			t.Fatalf("concave ray for uv=%v missed", uv)
		}
		if !hit.FrontFace {
			t.Fatalf("concave ray for uv=%v expected FrontFace=true", uv)
		}
		if !(math.Abs(float64(hit.UV.X)-wantU) <= 1e-3) || !(math.Abs(float64(hit.UV.Y)-wantV) <= 1e-3) {
			t.Fatalf("concave uv=%v got (%v,%v)", uv, hit.UV.X, hit.UV.Y)
		}
		wantPX := wantU * pixelW
		wantPY := wantV * pixelH
		if !(math.Abs(float64(hit.LocalPoint.X)-wantPX) <= 0.5) || !(math.Abs(float64(hit.LocalPoint.Y)-wantPY) <= 0.5) {
			t.Fatalf("concave local point = (%v,%v), want (%v,%v)", hit.LocalPoint.X, hit.LocalPoint.Y, wantPX, wantPY)
		}
	}

	// Back-face ray from behind the panel (-Z toward +Z) must be rejected when !DoubleSided.
	backRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 0, Z: -2}, Dir: math3d.Vec3{X: 0, Y: 0, Z: 1}}
	if _, ok := concave.HitTest(backRay); ok {
		t.Fatal("expected single-sided curved panel to reject back-face ray")
	}

	// Double-sided curved panel accepts back-face ray with FrontFace == false.
	doubleConcave := makeCurved(true, 0, radius)
	defer func() { _ = doubleConcave.Close() }()
	backHit, ok := doubleConcave.HitTest(backRay)
	if !ok || backHit.FrontFace {
		t.Fatalf("expected double-sided back-face hit with FrontFace=false, got ok=%v hit=%+v", ok, backHit)
	}
	if !(math.Abs(float64(backHit.UV.X)-0.5) <= 1e-3) || !(math.Abs(float64(backHit.UV.Y)-0.5) <= 1e-3) {
		t.Fatalf("back-face center UV = (%v,%v), want (0.5,0.5)", backHit.UV.X, backHit.UV.Y)
	}

	// Convex curved panel (Curvature < 0) ray hit from front (+Z toward -Z).
	convex := makeCurved(false, -0.4, 0)
	defer func() { _ = convex.Close() }()
	frontRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 0, Z: 3}, Dir: math3d.Vec3{X: 0, Y: 0, Z: -1}}
	cHit, ok := convex.HitTest(frontRay)
	if !ok || !cHit.FrontFace || !(math.Abs(float64(cHit.UV.X)-0.5) <= 1e-3) || !(math.Abs(float64(cHit.UV.Y)-0.5) <= 1e-3) {
		t.Fatalf("convex front hit failed: ok=%v hit=%+v", ok, cHit)
	}

	// Render the concave panel on the headless software GPU and verify non-background blue UI pixels.
	if err := concave.Sync(); err != nil {
		t.Fatalf("concave.Sync: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	if err := concave.Draw(pass, camBuf); err != nil {
		t.Fatalf("concave.Draw: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	center := sr.Image().RGBAAt(viewW/2, viewH/2)
	if center.B < 180 || center.G < 100 {
		t.Fatalf("expected curved panel cyan-blue pixel at center, got %+v", center)
	}
}

func TestWorldUIPanelScrollDragTouchKeyboardNodeAndMultiPick(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	var clicked int
	btn := &gameui.Button{
		Text:    "Act",
		Height:  40,
		OnClick: func() { clicked++ },
	}
	slider := &gameui.Slider{
		Label:  "Gain",
		Min:    0,
		Max:    100,
		Value:  20,
		Height: 36,
	}
	scrollList := &gameui.ScrollList{
		ItemCount:  30,
		ItemHeight: 28,
		Height:     100,
		NewItem: func() gameui.Widget {
			return &gameui.Label{Height: 28}
		},
		BindItem: func(w gameui.Widget, idx int) {
			if l, ok := w.(*gameui.Label); ok {
				l.Text = fmt.Sprintf("Row %d", idx)
			}
		},
	}
	root := gameui.NewRoot(&gameui.Panel{
		Background: core.RGB(0x20242c),
		Padding:    core.Edges{Top: 8, Right: 8, Bottom: 8, Left: 8},
		Child: &gameui.VBox{
			Spacing:  8,
			Children: []gameui.Widget{btn, slider, scrollList},
		},
	})

	parent := scene3d.NewNode("parent")
	parent.SetPosition(math3d.Vec3{X: 1, Y: 0, Z: -2})
	child := scene3d.NewNode("panel-node")
	child.SetPosition(math3d.Vec3{X: -1, Y: 0, Z: 0})
	parent.AddChild(child)

	panel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label:       "interactive-panel",
		Root:        root,
		PixelWidth:  240,
		PixelHeight: 220,
		WorldWidth:  2.4,
		WorldHeight: 2.2,
		Node:        child,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}
	defer func() { _ = panel.Close() }()

	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync (with clipped ScrollList): %v", err)
	}
	// Verify OffscreenCanvas uses disjoint 0xE prefix.
	off := panel.OffscreenCanvas()
	if off == nil || (off.ID>>60) != 0xE {
		t.Fatalf("expected OffscreenCanvas with 0xE ID prefix, got %+v", off)
	}

	rayAtLocal := func(pt core.Point) math3d.Ray {
		u := float32(pt.X) / 240.0
		v := float32(pt.Y) / 220.0
		local := math3d.Vec3{
			X: (u - 0.5) * 2.4,
			Y: (0.5 - v) * 2.2,
			Z: 0,
		}
		world := panel.WorldMatrix().TransformPoint(local)
		origin := world.Add(math3d.Vec3{Z: 2.0})
		return math3d.Ray{Origin: origin, Dir: math3d.Vec3{Z: -1}}
	}
	centerOf := func(b core.Bounds) core.Point {
		return core.Point{
			X: b.Origin.X + b.Size.Width/2,
			Y: b.Origin.Y + b.Size.Height/2,
		}
	}

	// 1. Scroll wheel forwarding into ScrollList (negative Delta.Y increases vertical ScrollOffset).
	scrollRay := rayAtLocal(centerOf(scrollList.Bounds()))
	if _, ok := panel.OnRayWheel(scrollRay, core.Point{Y: -60}, 0); !ok {
		t.Fatal("OnRayWheel over ScrollList was not consumed")
	}
	if !(scrollList.ScrollOffset() > 0) {
		t.Fatalf("expected ScrollList.ScrollOffset() > 0 after wheel, got %v", scrollList.ScrollOffset())
	}
	if !panel.Dirty() {
		t.Fatal("expected wheel scroll to mark panel dirty")
	}
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync after scroll: %v", err)
	}

	// 2. Slider drag with pointer capture continuing OUTSIDE panel bounds, then clean release.
	sliderCenter := centerOf(slider.Bounds())
	sliderDownRay := rayAtLocal(sliderCenter)
	if _, ok := panel.OnRayDown(sliderDownRay, core.MouseButtonLeft, 0); !ok {
		t.Fatal("OnRayDown on slider failed")
	}
	if !panel.PointerCaptured() {
		t.Fatal("expected PointerCaptured() == true after primary press")
	}
	// Move ray far outside right edge of panel (X = +5.0 in world, panel right edge is +1.2).
	outsideRay := math3d.Ray{Origin: math3d.Vec3{X: 5.0, Y: sliderDownRay.Origin.Y, Z: 0}, Dir: math3d.Vec3{Z: -1}}
	if _, ok := panel.OnRayMove(outsideRay, 0); !ok {
		t.Fatal("captured drag OnRayMove outside bounds returned false")
	}
	if !(slider.Value >= 99) {
		t.Fatalf("expected captured slider drag outside right edge to clamp near Max(100), got %v", slider.Value)
	}
	if _, ok := panel.OnRayUp(outsideRay, core.MouseButtonLeft, 0); !ok {
		t.Fatal("captured drag OnRayUp outside bounds returned false")
	}
	if panel.PointerCaptured() {
		t.Fatal("expected PointerCaptured() == false after OnRayUp")
	}

	// 3. Hover + OnPointerLeave clears hover.
	btnRay := rayAtLocal(centerOf(btn.Bounds()))
	if _, ok := panel.OnRayMove(btnRay, 0); !ok || root.Hovered() != btn {
		t.Fatalf("expected button hover, ok=%v hovered=%T", ok, root.Hovered())
	}
	missRay := math3d.Ray{Origin: math3d.Vec3{X: 10, Y: 10, Z: 0}, Dir: math3d.Vec3{Z: -1}}
	panel.OnRayMove(missRay, 0)
	if root.Hovered() != nil {
		t.Fatalf("expected pointer leave to clear hover, got %T", root.Hovered())
	}

	// 4. Touch tap clicks the button.
	if _, ok := panel.OnRayTouch(btnRay, core.TouchStart, 1, 0); !ok {
		t.Fatal("OnRayTouch TouchStart failed")
	}
	if _, ok := panel.OnRayTouch(btnRay, core.TouchEnd, 1, 0); !ok {
		t.Fatal("OnRayTouch TouchEnd failed")
	}
	if clicked != 1 {
		t.Fatalf("expected touch tap to increment clicked to 1, got %d", clicked)
	}

	// 5. Keyboard focus + Enter activation.
	panel.SetFocused(true)
	if !panel.Focused() {
		t.Fatal("expected panel.Focused() == true")
	}
	root.SetFocus(btn)
	if !panel.OnKeyDown(core.KeyEvent{Key: "Enter"}) {
		t.Fatal("OnKeyDown Enter was not consumed")
	}
	if clicked != 2 {
		t.Fatalf("expected keyboard Enter to increment clicked to 2, got %d", clicked)
	}
	panel.SetFocused(false)
	if panel.Focused() || root.Focused() != nil {
		t.Fatal("expected SetFocused(false) to clear focus")
	}

	// 6. Node transform update moves world matrix with 0 UI redraws.
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync before node move: %v", err)
	}
	redraws := panel.RedrawCount()
	uploads := panel.UploadCount()
	parent.SetPosition(math3d.Vec3{X: 1, Y: 0, Z: -4})
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync after node move: %v", err)
	}
	if panel.RedrawCount() != redraws || panel.UploadCount() != uploads {
		t.Fatalf("moving parent Node caused UI redraw/upload: before=(%d,%d) after=(%d,%d)",
			redraws, uploads, panel.RedrawCount(), panel.UploadCount())
	}

	// 7. Multi-panel PickWorldUIPanel & occlusion maxT.
	nearPanel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label: "near-panel",
		Draw: func(d *core.Drawing, b core.Bounds) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:  64,
		PixelHeight: 64,
		WorldWidth:  2,
		WorldHeight: 2,
		Pos:         math3d.Vec3{X: 0, Y: 0, Z: -1.5},
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel near: %v", err)
	}
	defer func() { _ = nearPanel.Close() }()

	centerRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 0, Z: 0}, Dir: math3d.Vec3{Z: -1}}
	picked, ok := render3d.PickWorldUIPanel(centerRay, 0, panel, nearPanel)
	if !ok || picked.Panel != nearPanel || !(math.Abs(float64(picked.T-1.5)) <= 1e-4) {
		t.Fatalf("PickWorldUIPanel got ok=%v panel=%v T=%v, want nearPanel at T=1.5", ok, picked.Panel, picked.T)
	}
	// Occlusion maxT < 1.5 rejects both panels.
	if _, ok := render3d.PickWorldUIPanel(centerRay, 1.0, panel, nearPanel); ok {
		t.Fatal("expected PickWorldUIPanel with maxT=1.0 to reject panels at z=-1.5 and z=-4")
	}
}

func TestWorldUIPanelLightingModesResizeAndSharedPipeline(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
	)
	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{X: 0, Y: 0, Z: 2.5},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(50), 1, 0.1, 50),
	}
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.WriteCamera(cam)

	for _, mode := range []render3d.WorldUIPanelLighting{
		render3d.WorldUIPanelUnlit,
		render3d.WorldUIPanelPBR,
		render3d.WorldUIPanelEmissive,
	} {
		t.Run(mode.String(), func(t *testing.T) {
			panel, err := render3d.NewUIQuad3D(nil, dev, render3d.WorldUIPanelOptions{
				Label: "mode-" + mode.String(),
				Draw: func(d *core.Drawing, b core.Bounds) {
					d.SetFillColor(core.RGB(0xf0b020)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
				},
				PixelWidth:       128,
				PixelHeight:      128,
				Scale:            1,
				WorldWidth:       2.0,
				WorldHeight:      2.0,
				Lighting:         mode,
				EmissiveStrength: 1.5,
				Roughness:        0.4,
				Metallic:         0.1,
				ColorFormat:      dev.SurfaceFormat(),
				DepthFormat:      gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("NewUIQuad3D(%s): %v", mode, err)
			}
			defer func() { _ = panel.Close() }()

			if err := panel.Sync(); err != nil {
				t.Fatalf("Sync: %v", err)
			}
			sharedPipe, err := render3d.NewWorldUIPanelPipeline(nil, dev, camBuf.Layout(), panel.Layout(), render3d.WorldUIPanelPipelineOptions{
				Label:       "shared-" + mode.String(),
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("NewWorldUIPanelPipeline: %v", err)
			}
			defer func() { _ = sharedPipe.Close() }()

			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGB(0x000000),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreDiscard,
					ClearDepth:   1.0,
				},
			})
			if err := panel.DrawWithPipeline(pass, sharedPipe, camBuf.BindGroup()); err != nil {
				t.Fatalf("DrawWithPipeline: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			px := sr.Image().RGBAAt(viewW/2, viewH/2)
			if px.R < 60 {
				t.Fatalf("mode %s rendered dark pixel %+v at center", mode, px)
			}

			// Resize updates texture dimensions, bumps Generation, retires old resources cleanly.
			genBefore := panel.Generation()
			if err := panel.Resize(200, 100, 2.0); err != nil {
				t.Fatalf("Resize: %v", err)
			}
			if panel.Generation() != genBefore+1 {
				t.Fatalf("Generation() = %d, want %d", panel.Generation(), genBefore+1)
			}
			pw, ph := panel.PixelSize()
			tw, th := panel.TextureSize()
			if pw != 200 || ph != 100 || tw != 400 || th != 200 {
				t.Fatalf("resized dims = pixel(%dx%d) tex(%dx%d), want 200x100 / 400x200", pw, ph, tw, th)
			}
			if !panel.Dirty() {
				t.Fatal("expected Resize to mark panel dirty")
			}
			// SyncPass inside encoder should upload cleanly without calling dev.Submit.
			enc2 := dev.BeginEncoder()
			if err := panel.SyncPass(enc2); err != nil {
				t.Fatalf("SyncPass after Resize: %v", err)
			}
			dev.Submit(enc2.Finish())
			sr.WaitIdle()
			panel.BeginFrame()

			// World size & curvature updates must NOT redraw UI texture.
			redrawsBefore := panel.RedrawCount()
			if err := panel.SetWorldSize(3.0, 1.5); err != nil {
				t.Fatalf("SetWorldSize: %v", err)
			}
			if err := panel.SetCylinderRadius(4.0, 16); err != nil {
				t.Fatalf("SetCylinderRadius: %v", err)
			}
			if err := panel.Sync(); err != nil {
				t.Fatalf("Sync after geometry change: %v", err)
			}
			if panel.RedrawCount() != redrawsBefore {
				t.Fatalf("geometry update unexpectedly redrew UI: before=%d after=%d", redrawsBefore, panel.RedrawCount())
			}
		})
	}
}

func TestWorldUIPanelValidationLifecycleAndZeroLeak(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseDraw := func(d *core.Drawing, b core.Bounds) {
		d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
	}
	baseOpts := func() render3d.WorldUIPanelOptions {
		return render3d.WorldUIPanelOptions{
			Label:       "val-panel",
			Draw:        baseDraw,
			PixelWidth:  64,
			PixelHeight: 64,
			WorldWidth:  1,
			WorldHeight: 1,
		}
	}

	// Nil device -> gpu.ErrDeviceLost.
	if _, err := render3d.NewWorldUIPanel(nil, nil, baseOpts()); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device err = %v, want gpu.ErrDeviceLost", err)
	}

	// Disposed scope -> ErrInvalidWorldUIPanel.
	disposedScope := testWorldUIScope(t).Child()
	disposedScope.Dispose()
	if _, err := render3d.NewWorldUIPanel(disposedScope, dev, baseOpts()); !errors.Is(err, render3d.ErrInvalidWorldUIPanel) {
		t.Fatalf("disposed scope err = %v, want ErrInvalidWorldUIPanel", err)
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	invalidCases := []struct {
		name string
		edit func(*render3d.WorldUIPanelOptions)
	}{
		{"no root or draw", func(o *render3d.WorldUIPanelOptions) { o.Draw = nil }},
		{"zero pixel width", func(o *render3d.WorldUIPanelOptions) { o.PixelWidth = 0 }},
		{"neg pixel height", func(o *render3d.WorldUIPanelOptions) { o.PixelHeight = -8 }},
		{"neg scale", func(o *render3d.WorldUIPanelOptions) { o.Scale = -1 }},
		{"nan scale", func(o *render3d.WorldUIPanelOptions) { o.Scale = nan }},
		{"oversized texture", func(o *render3d.WorldUIPanelOptions) { o.PixelWidth = 100000; o.PixelHeight = 100000 }},
		{"zero world width", func(o *render3d.WorldUIPanelOptions) { o.WorldWidth = 0 }},
		{"inf world height", func(o *render3d.WorldUIPanelOptions) { o.WorldHeight = inf }},
		{"neg cylinder radius", func(o *render3d.WorldUIPanelOptions) { o.CylinderRadius = -2 }},
		{"both radius and curvature", func(o *render3d.WorldUIPanelOptions) { o.CylinderRadius = 2; o.Curvature = 0.5 }},
		{"arc exceeds 2pi", func(o *render3d.WorldUIPanelOptions) { o.WorldWidth = 10; o.CylinderRadius = 1 }},
		{"segments too large", func(o *render3d.WorldUIPanelOptions) { o.Segments = 512 }},
		{"invalid lighting", func(o *render3d.WorldUIPanelOptions) { o.Lighting = 99 }},
		{"invalid alpha mode", func(o *render3d.WorldUIPanelOptions) { o.AlphaMode = 99 }},
		{"neg emissive", func(o *render3d.WorldUIPanelOptions) { o.EmissiveStrength = -1 }},
		{"roughness > 1", func(o *render3d.WorldUIPanelOptions) { o.Roughness = 1.5 }},
		{"metallic < 0", func(o *render3d.WorldUIPanelOptions) { o.Metallic = -0.1 }},
		{"nan tint", func(o *render3d.WorldUIPanelOptions) { o.Tint = [4]float32{nan, 1, 1, 1} }},
		{"nan pos", func(o *render3d.WorldUIPanelOptions) { o.Pos = math3d.Vec3{X: nan} }},
		{"zero scale3d axis", func(o *render3d.WorldUIPanelOptions) { o.Scale3D = math3d.Vec3{X: 1, Y: 0, Z: 1} }},
		{"singular transform", func(o *render3d.WorldUIPanelOptions) { o.Transform = math3d.Mat4{1, 0, 0, 0} }},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			o := baseOpts()
			tc.edit(&o)
			if _, err := render3d.NewWorldUIPanel(nil, dev, o); !errors.Is(err, render3d.ErrInvalidWorldUIPanel) {
				t.Fatalf("case %q err = %v, want ErrInvalidWorldUIPanel", tc.name, err)
			}
		})
	}

	// Zero-leak check on explicit Close() (including after Resize + geometry retirement) and idempotent Close.
	_, _, baseCount := worldUIPanelResourceBytes()
	p, err := render3d.NewWorldUIPanel(nil, dev, baseOpts())
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}
	texB, bufB, liveCount := worldUIPanelResourceBytes()
	if liveCount <= baseCount || texB == 0 || bufB == 0 {
		t.Fatalf("expected tracked texture & buffer resources, got tex=%d buf=%d count=%d (base=%d)", texB, bufB, liveCount, baseCount)
	}
	// Non-finite / zero-length rays must cleanly return false without panicking.
	for _, badRay := range []math3d.Ray{
		{Origin: math3d.Vec3{X: nan}, Dir: math3d.Vec3{Z: -1}},
		{Origin: math3d.Vec3{Z: 1}, Dir: math3d.Vec3{Z: inf}},
		{Origin: math3d.Vec3{Z: 1}, Dir: math3d.Vec3{}},
	} {
		if _, ok := p.HitTest(badRay); ok {
			t.Fatalf("bad ray %+v unexpectedly hit", badRay)
		}
	}
	if _, ok := p.HitTestMax(math3d.Ray{Origin: math3d.Vec3{Z: 1}, Dir: math3d.Vec3{Z: -1}}, -1); ok {
		t.Fatal("negative maxT unexpectedly hit")
	}
	if _, ok := p.HitTestMax(math3d.Ray{Origin: math3d.Vec3{Z: 1}, Dir: math3d.Vec3{Z: -1}}, nan); ok {
		t.Fatal("NaN maxT unexpectedly hit")
	}

	// Trigger deferred retirement via Resize + SetWorldSize before closing.
	if err := p.Resize(128, 128, 1); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if err := p.SetWorldSize(2, 2); err != nil {
		t.Fatalf("SetWorldSize: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close must be idempotent, got: %v", err)
	}
	if p.Valid() {
		t.Fatal("expected Valid() == false after Close()")
	}
	_, _, afterCloseCount := worldUIPanelResourceBytes()
	if afterCloseCount != baseCount {
		t.Fatalf("Resources() leaked after Close(): count=%d, want %d", afterCloseCount, baseCount)
	}

	// Zero-leak check on owning Scope disposal!
	childScope := testWorldUIScope(t).Child()
	scopedPanel, err := render3d.NewWorldUIPanel(childScope, dev, baseOpts())
	if err != nil {
		t.Fatalf("NewWorldUIPanel scoped: %v", err)
	}
	if err := scopedPanel.Resize(96, 96, 1); err != nil {
		t.Fatalf("scoped Resize: %v", err)
	}
	childScope.Dispose()
	if scopedPanel.Valid() {
		t.Fatal("expected scopedPanel.Valid() == false after scope Dispose()")
	}
	_, _, afterDisposeCount := worldUIPanelResourceBytes()
	if afterDisposeCount != baseCount {
		t.Fatalf("Resources() leaked after scope Dispose(): count=%d, want %d", afterDisposeCount, baseCount)
	}

	// Negative-determinant (mirrored) transforms and scales must be rejected cleanly.
	mirroredOpts := baseOpts()
	mirroredOpts.Scale3D = math3d.Vec3{X: -1, Y: 1, Z: 1}
	if _, err := render3d.NewWorldUIPanel(nil, dev, mirroredOpts); !errors.Is(err, render3d.ErrInvalidWorldUIPanel) {
		t.Fatalf("negative Scale3D err = %v, want ErrInvalidWorldUIPanel", err)
	}
	mirroredMat := math3d.TRS(math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3{X: -1, Y: 1, Z: 1})
	mirroredMatOpts := baseOpts()
	mirroredMatOpts.Transform = mirroredMat
	if _, err := render3d.NewWorldUIPanel(nil, dev, mirroredMatOpts); !errors.Is(err, render3d.ErrInvalidWorldUIPanel) {
		t.Fatalf("negative-det Transform err = %v, want ErrInvalidWorldUIPanel", err)
	}
}

// TestWorldUIPanelMultiCameraAndMultiDrawSameEncoder verifies:
// (a) drawing the same panel with two CameraBuffers in one encoder caches pipelines without destroying pass 1's pipeline;
// (b) mutating SetPose and SetTint between two draws of the same panel in one encoder uses distinct dynamic uniform ring slots.
func TestWorldUIPanelMultiCameraAndMultiDrawSameEncoder(t *testing.T) {
	const (
		viewW = 96
		viewH = 64
	)
	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camA := &scene3d.Camera{
		Pos:        math3d.Vec3{X: 0, Y: 0, Z: 3.5},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(50), float32(viewW)/float32(viewH), 0.1, 50),
	}
	camB := &scene3d.Camera{
		Pos:        math3d.Vec3{X: 0, Y: 0, Z: 3.5},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(50), float32(viewW)/float32(viewH), 0.1, 50),
	}
	camBufA, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer A: %v", err)
	}
	defer func() { _ = camBufA.Close() }()
	camBufA.WriteCamera(camA)

	camBufB, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer B: %v", err)
	}
	defer func() { _ = camBufB.Close() }()
	camBufB.WriteCamera(camB)

	panel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label: "multi-draw",
		Draw: func(d *core.Drawing, b core.Bounds) {
			d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:  64,
		PixelHeight: 64,
		WorldWidth:  1.2,
		WorldHeight: 1.2,
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}
	defer func() { _ = panel.Close() }()
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	panel.BeginFrame()
	enc := dev.BeginEncoder()

	// Pass 1: draw red panel on the left using camBufA.
	if err := panel.SetPose(math3d.Vec3{X: -1.1, Y: 0, Z: 0}, math3d.QuatIdentity(), math3d.Vec3One()); err != nil {
		t.Fatalf("SetPose left: %v", err)
	}
	if err := panel.SetTint([4]float32{1, 0, 0, 1}); err != nil {
		t.Fatalf("SetTint red: %v", err)
	}
	pass1 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	if err := panel.Draw(pass1, camBufA); err != nil {
		t.Fatalf("Draw pass 1 (camBufA): %v", err)
	}
	pass1.End()

	// Pass 2 in the SAME encoder: draw green panel on the right using camBufB!
	if err := panel.SetPose(math3d.Vec3{X: 1.1, Y: 0, Z: 0}, math3d.QuatIdentity(), math3d.Vec3One()); err != nil {
		t.Fatalf("SetPose right: %v", err)
	}
	if err := panel.SetTint([4]float32{0, 1, 0, 1}); err != nil {
		t.Fatalf("SetTint green: %v", err)
	}
	pass2 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadLoad,
			DepthStoreOp: gpu.StoreDiscard,
		},
	})
	if err := panel.Draw(pass2, camBufB); err != nil {
		t.Fatalf("Draw pass 2 (camBufB): %v", err)
	}
	pass2.End()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	leftPt, _, _ := camA.WorldToScreen(math3d.Vec3{X: -1.1, Y: 0, Z: 0}, viewW, viewH)
	rightPt, _, _ := camB.WorldToScreen(math3d.Vec3{X: 1.1, Y: 0, Z: 0}, viewW, viewH)
	cLeft := img.RGBAAt(int(math.Round(float64(leftPt.X))), int(math.Round(float64(leftPt.Y))))
	cRight := img.RGBAAt(int(math.Round(float64(rightPt.X))), int(math.Round(float64(rightPt.Y))))
	if cLeft.R < 200 || cLeft.G > 30 || cLeft.B > 30 {
		t.Fatalf("expected left draw to remain red, got %+v", cLeft)
	}
	if cRight.G < 200 || cRight.R > 30 || cRight.B > 30 {
		t.Fatalf("expected right draw to be green, got %+v", cRight)
	}
}

// TestWorldUIPanelScopeRunInsideEffect verifies Resize, SetWorldSize, and EnsurePipeline
// called inside a transient reactive Effect attach resources to the panel's owning baseScope,
// surviving Effect re-runs without being disposed.
func TestWorldUIPanelScopeRunInsideEffect(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	owner := testWorldUIScope(t).Child()
	camBuf, err := render3d.NewCameraBuffer(owner, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}

	panel, err := render3d.NewWorldUIPanel(owner, dev, render3d.WorldUIPanelOptions{
		Label: "effect-panel",
		Draw: func(d *core.Drawing, b core.Bounds) {
			d.SetFillColor(core.RGB(0x4080ff)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:  64,
		PixelHeight: 64,
		WorldWidth:  1,
		WorldHeight: 1,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}

	sig := core.NewSignal(owner, 1)
	stop := owner.Effect(func() {
		v := sig.Get()
		if v == 1 {
			if err := panel.Resize(96, 64, 1); err != nil {
				t.Errorf("Resize inside Effect: %v", err)
			}
			if err := panel.SetWorldSize(2, 1); err != nil {
				t.Errorf("SetWorldSize inside Effect: %v", err)
			}
			if _, err := panel.EnsurePipeline(camBuf.Layout()); err != nil {
				t.Errorf("EnsurePipeline inside Effect: %v", err)
			}
		}
	})
	// Re-running the Effect disposes the previous Effect child scope; panel resources MUST stay valid!
	sig.Set(2)
	stop()

	if !panel.Valid() {
		t.Fatal("panel became invalid after Effect re-run disposed transient Effect scope")
	}
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync after Effect re-run: %v", err)
	}
	if err := panel.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	owner.Dispose()
}

// TestWorldUIPanelClipRestoreDoesNotLeakOuterState verifies that an outer container's
// transform and alpha are properly restored after a child ScrollList's DrawClip+DrawRestore
// so subsequent sibling widgets render at their true coordinates and opacity.
func TestWorldUIPanelClipRestoreDoesNotLeakOuterState(t *testing.T) {
	scrollList := &gameui.ScrollList{
		ItemCount:  5,
		ItemHeight: 20,
		Height:     40,
		Width:      80,
		NewItem:    func() gameui.Widget { return &gameui.Label{Height: 20} },
		BindItem: func(w gameui.Widget, idx int) {
			if l, ok := w.(*gameui.Label); ok {
				l.Text = fmt.Sprintf("Item %d", idx)
			}
		},
	}
	// Translated & semi-transparent inner panel containing a clipped ScrollList.
	innerPanel := &gameui.Panel{
		Background: core.RGB(0x202020),
		Height:     50,
		Transform:  gameui.Transform{X: 30, Y: 10, Alpha: gameui.Float32(0.4)},
		Child:      scrollList,
	}
	// Sibling widget AFTER innerPanel: must render opaque bright yellow at its true unshifted bounds!
	sibling := &gameui.Panel{
		Background: core.RGB(0xffe000),
		Height:     40,
	}
	root := gameui.NewRoot(&gameui.VBox{
		Spacing:  10,
		Children: []gameui.Widget{innerPanel, sibling},
	})

	// Render panel full-screen onto software renderer to inspect the exact sibling pixel!
	srFull := gpu.NewSoftwareRenderer(120, 120, gpu.FormatUndefined)
	t.Cleanup(srFull.Close)
	devFull := srFull.Device()
	panel2, err := render3d.NewWorldUIPanel(nil, devFull, render3d.WorldUIPanelOptions{
		Label:       "clip-restore-render",
		Root:        root,
		PixelWidth:  120,
		PixelHeight: 120,
		WorldWidth:  2,
		WorldHeight: 2,
		ColorFormat: devFull.SurfaceFormat(),
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel full: %v", err)
	}
	defer func() { _ = panel2.Close() }()
	if err := panel2.Sync(); err != nil {
		t.Fatalf("Sync full: %v", err)
	}
	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{Z: 1},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.OrthographicProjection(2, 1, 0.1, 10),
	}
	camBuf, err := render3d.NewCameraBuffer(nil, devFull)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.WriteCamera(cam)

	enc := devFull.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	if err := panel2.Draw(pass, camBuf); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	pass.End()
	devFull.Submit(enc.Finish())
	srFull.WaitIdle()

	sb := sibling.Bounds()
	// Sample near the left edge of sibling (x = Origin.X + 8): if innerPanel's OffsetX=+30 leaked, this would be black!
	// If innerPanel's Alpha=0.4 leaked, R and G would be ~100 instead of ~255/224!
	sx := int(sb.Origin.X) + 8
	sy := int(sb.Origin.Y + sb.Size.Height/2)
	px := srFull.Image().RGBAAt(sx, sy)
	if px.R < 230 || px.G < 200 || px.B > 30 {
		t.Fatalf("sibling pixel at (%d,%d) corrupted by leaked outer transform/alpha: got %+v, want opaque yellow (255,224,0)", sx, sy, px)
	}
}

// TestWorldUIPanelCPUMipmapsPopulated verifies Mipmaps: true, GPUMipmaps: false
// populates mip levels >= 1 instead of leaving them transparent black.
func TestWorldUIPanelCPUMipmapsPopulated(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	panel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label: "cpu-mips",
		Draw: func(d *core.Drawing, b core.Bounds) {
			d.SetFillColor(core.RGB(0x20e060)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:  64,
		PixelHeight: 64,
		WorldWidth:  2,
		WorldHeight: 2,
		Mipmaps:     true,
		GPUMipmaps:  false,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}
	defer func() { _ = panel.Close() }()
	if panel.Texture().MipLevels() <= 1 {
		t.Fatalf("expected MipLevels > 1, got %d", panel.Texture().MipLevels())
	}

	enc := dev.BeginEncoder()
	if err := panel.SyncPass(enc); err != nil {
		t.Fatalf("SyncPass: %v", err)
	}

	// Sample mip level 2 explicitly via textureSampleLevel using panel.GPUMesh() in clip space.
	const wgsl = `
@group(0) @binding(0) var tex: texture_2d<f32>;
@group(0) @binding(1) var samp: sampler;
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.pos = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(tex, samp, in.uv, 2.0);
}
`
	mod, err := gpu.CompileWGSL(wgsl)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	bgl, err := render3d.TextureBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("TextureBindingLayout: %v", err)
	}
	defer func() { _ = bgl.Close() }()
	bg, err := render3d.BindTexture(nil, dev, bgl, panel.Texture(), panel.Sampler())
	if err != nil {
		t.Fatalf("BindTexture: %v", err)
	}
	defer func() { _ = bg.Close() }()
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "mip-probe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{bgl},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	panel.GPUMesh().Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	px := sr.Image().RGBAAt(8, 8)
	if px.G < 100 || px.A < 240 {
		t.Fatalf("expected non-black green pixel sampled from CPU mip level 2, got %+v", px)
	}
}

// TestWorldUIPanelInputEdgeCasesAndCurvedDrag verifies:
// - multi-touch second finger TouchStart does not overwrite activeTouchID or deadlock finger 1;
// - pressing on a PointerIgnore area does not capture the pointer;
// - releasing a secondary mouse button outside panel bounds during a primary drag does not kill the drag;
// - tiny curvature (1e-12) avoids catastrophic cancellation;
// - curved cylinder slider drag past the panel edge & silhouette tracks smoothly and releases cleanly;
// - LocalMesh() returns defensive clones and PickWorldUIPanel stops cleanly at T == 0.
func TestWorldUIPanelInputEdgeCasesAndCurvedDrag(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	var clicks int
	btn := &gameui.Button{Text: "Tap", Height: 40, Width: 100, OnClick: func() { clicks++ }}
	slider := &gameui.Slider{Label: "Curve", Min: 0, Max: 100, Value: 10, Height: 40}
	root := gameui.NewRoot(&gameui.VBox{
		Spacing:  20,
		Children: []gameui.Widget{btn, slider},
	})

	// 1. Tiny non-zero curvature (1e-12) must hit cleanly without cancellation.
	tinyCurve, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label:       "tiny-curve",
		Root:        root,
		PixelWidth:  200,
		PixelHeight: 200,
		WorldWidth:  2,
		WorldHeight: 2,
		Curvature:   1e-12,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel tiny curve: %v", err)
	}
	defer func() { _ = tinyCurve.Close() }()

	centerRay := math3d.Ray{Origin: math3d.Vec3{Z: 2}, Dir: math3d.Vec3{Z: -1}}
	hit, ok := tinyCurve.HitTest(centerRay)
	if !ok || !(math.Abs(float64(hit.UV.X-0.5)) <= 1e-4) || !(math.Abs(float64(hit.UV.Y-0.5)) <= 1e-4) {
		t.Fatalf("tiny curvature center hit failed: ok=%v hit=%+v", ok, hit)
	}

	// PickWorldUIPanel with ray starting directly on the panel plane (T == 0) must return that panel.
	zeroTRay := math3d.Ray{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: -1}}
	farPanel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label: "far",
		Draw: func(d *core.Drawing, b core.Bounds) {
			d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:  32,
		PixelHeight: 32,
		WorldWidth:  2,
		WorldHeight: 2,
		Pos:         math3d.Vec3{Z: -5},
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel far: %v", err)
	}
	defer func() { _ = farPanel.Close() }()
	picked, ok := render3d.PickWorldUIPanel(zeroTRay, 0, tinyCurve, farPanel)
	if !ok || picked.Panel != tinyCurve || picked.T != 0 {
		t.Fatalf("PickWorldUIPanel at T=0 got ok=%v panel=%v T=%v, want tinyCurve at T=0", ok, picked.Panel, picked.T)
	}

	// LocalMesh() must return cloned slices so caller mutation does not corrupt WorldBounds().
	boundsBefore := tinyCurve.WorldBounds()
	meshCopy := tinyCurve.LocalMesh()
	meshCopy.Positions[0] = math3d.Vec3{X: 9999, Y: 9999, Z: 9999}
	if tinyCurve.WorldBounds() != boundsBefore {
		t.Fatal("mutating LocalMesh() corrupted panel WorldBounds()")
	}

	// 2. Pressing empty PointerIgnore bottom region of VBox must NOT capture the pointer.
	emptyRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: -0.9, Z: 2}, Dir: math3d.Vec3{Z: -1}}
	if _, handled := tinyCurve.OnRayDown(emptyRay, core.MouseButtonLeft, 0); handled {
		t.Fatal("expected click on empty VBox area to be unhandled")
	}
	if tinyCurve.PointerCaptured() {
		t.Fatal("unhandled OnRayDown must NOT capture pointer")
	}

	// 3. Multi-touch: finger 2 TouchStart during finger 1 touch must be ignored, letting finger 1 complete click.
	b := btn.Bounds()
	btnU := (float32(b.Origin.X) + float32(b.Size.Width)*0.5) / 200.0
	btnV := (float32(b.Origin.Y) + float32(b.Size.Height)*0.5) / 200.0
	btnRay := math3d.Ray{
		Origin: math3d.Vec3{X: (btnU - 0.5) * 2, Y: (0.5 - btnV) * 2, Z: 2},
		Dir:    math3d.Vec3{Z: -1},
	}
	if _, ok := tinyCurve.OnRayTouch(btnRay, core.TouchStart, 1, 0); !ok {
		t.Fatal("finger 1 TouchStart failed")
	}
	if _, ok := tinyCurve.OnRayTouch(btnRay, core.TouchStart, 2, 0); ok {
		t.Fatal("finger 2 TouchStart must be ignored while finger 1 holds capture")
	}
	if _, ok := tinyCurve.OnRayTouch(btnRay, core.TouchEnd, 1, 0); !ok {
		t.Fatal("finger 1 TouchEnd failed after ignored finger 2")
	}
	if clicks != 1 {
		t.Fatalf("expected clicks == 1 after finger 1 completed, got %d", clicks)
	}

	// 4. Curved panel out-of-bounds slider drag + secondary button release outside panel during drag.
	curved, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label:          "curved-drag",
		Root:           root,
		PixelWidth:     200,
		PixelHeight:    200,
		WorldWidth:     float32(math.Pi), // 180 deg arc on radius 1
		WorldHeight:    2,
		CylinderRadius: 1.0,
		Segments:       24,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel curved: %v", err)
	}
	defer func() { _ = curved.Close() }()
	if err := curved.Sync(); err != nil {
		t.Fatalf("curved Sync: %v", err)
	}

	sb := slider.Bounds()
	sv := (float32(sb.Origin.Y) + float32(sb.Size.Height)*0.5) / 200.0
	sliderY := (0.5 - sv) * 2
	// Ray from cylinder center (0, sliderY, 1) straight at center of slider (theta = 0).
	sliderCenterRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: sliderY, Z: 1}, Dir: math3d.Vec3{Z: -1}}
	if _, ok := curved.OnRayDown(sliderCenterRay, core.MouseButtonLeft, 0); !ok {
		t.Fatal("curved OnRayDown on slider failed")
	}
	// Releasing right mouse button outside the panel while dragging left button must NOT break drag capture!
	farOutsideRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: sliderY, Z: 1}, Dir: math3d.Vec3{X: 1, Y: 0, Z: 0.5}.Norm()}
	if _, ok := curved.OnRayUp(farOutsideRay, core.MouseButtonRight, 0); ok {
		t.Fatal("secondary button release outside panel during primary drag should be ignored")
	}
	if !curved.PointerCaptured() {
		t.Fatal("primary drag capture was cleared by secondary button release")
	}
	// Drag past +105 deg (outside the ±90 deg arc!) on the concave cylinder.
	pastRightEdgeRay := math3d.Ray{
		Origin: math3d.Vec3{X: 0, Y: sliderY, Z: 1},
		Dir:    math3d.Vec3{X: float32(math.Sin(1.85)), Y: 0, Z: float32(-math.Cos(1.85))}.Norm(),
	}
	if _, ok := curved.OnRayMove(pastRightEdgeRay, 0); !ok {
		t.Fatal("curved captured OnRayMove past arc edge failed")
	}
	if !(slider.Value >= 99) {
		t.Fatalf("expected curved out-of-bounds drag to push slider to Max(100), got %v", slider.Value)
	}
	if _, ok := curved.OnRayUp(pastRightEdgeRay, core.MouseButtonLeft, 0); !ok {
		t.Fatal("curved OnRayUp failed")
	}
	if curved.PointerCaptured() {
		t.Fatal("expected PointerCaptured() == false after primary release")
	}
}

// TestWorldUIPanelSRGBTargetToneMappingMonotoneEmissiveAndOffscreenScale verifies:
// - sRGB render target runs tone mapping in PBR/Emissive modes without double-encoding;
// - SDR emissive brightness is monotone across 0.5 -> 1.0 -> 1.01 -> 2.0 (no cliff at 1.01), and SetLighting(Emissive, 0) fades to black;
// - OffscreenCanvas() with Scale == 2 holds unscaled logical ops (no double-scaling).
func TestWorldUIPanelSRGBTargetToneMappingMonotoneEmissiveAndOffscreenScale(t *testing.T) {
	// 1. Monotone SDR emissive brightness + fade to 0 on RGBA8Unorm.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{Z: 2},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.OrthographicProjection(2, 1, 0.1, 10),
	}
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.WriteCamera(cam)

	panel, err := render3d.NewWorldUIPanel(nil, dev, render3d.WorldUIPanelOptions{
		Label: "emissive-mono",
		Draw: func(d *core.Drawing, b core.Bounds) {
			// Mid-bright orange-white color to test both scaling and saturation > 1.
			d.SetFillColor(core.RGB(0xd08040)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:       32,
		PixelHeight:      32,
		Scale:            2.0,
		WorldWidth:       2,
		WorldHeight:      2,
		Lighting:         render3d.WorldUIPanelEmissive,
		EmissiveStrength: 1.0,
		ColorFormat:      dev.SurfaceFormat(),
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel: %v", err)
	}
	defer func() { _ = panel.Close() }()
	if err := panel.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	// Verify OffscreenCanvas() at Scale == 2 stores unscaled logical Drawing ops (no prepended DrawScale).
	off := panel.OffscreenCanvas()
	if off == nil || off.Scale != 2.0 || off.Size.Width != 32 || off.Size.Height != 32 {
		t.Fatalf("unexpected OffscreenCanvas metadata: %+v", off)
	}
	if len(off.Drawing.Ops) > 0 && off.Drawing.Ops[0].Kind == core.DrawScale {
		t.Fatal("OffscreenCanvas().Drawing must store unscaled logical ops (no prepended DrawScale)")
	}

	sampleAtStrength := func(strength float32) (r, g, b uint8) {
		panel.BeginFrame()
		if err := panel.SetLighting(render3d.WorldUIPanelEmissive, strength); err != nil {
			t.Fatalf("SetLighting(%v): %v", strength, err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		if err := panel.Draw(pass, camBuf); err != nil {
			t.Fatalf("Draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		px := sr.Image().RGBAAt(16, 16)
		return px.R, px.G, px.B
	}

	r0, g0, b0 := sampleAtStrength(0)
	if r0 != 0 || g0 != 0 || b0 != 0 {
		t.Fatalf("SetLighting(Emissive, 0) expected black, got (%d,%d,%d)", r0, g0, b0)
	}
	r05, _, _ := sampleAtStrength(0.5)
	r10, g10, _ := sampleAtStrength(1.0)
	r101, g101, _ := sampleAtStrength(1.01)
	r20, g20, _ := sampleAtStrength(2.0)
	if !(r05 < r10 && r10 <= r101 && r101 <= r20 && g10 <= g101 && g101 <= g20) {
		t.Fatalf("emissive SDR curve is not monotone: s=0.5:%d s=1.0:(%d,%d) s=1.01:(%d,%d) s=2.0:(%d,%d)",
			r05, r10, g10, r101, g101, r20, g20)
	}

	// 2. sRGB render target (FormatRGBA8UnormSRGB) compiles and runs PBR tone mapping cleanly.
	srSRGB := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8UnormSRGB})
	t.Cleanup(srSRGB.Close)
	devS := srSRGB.Device()
	camBufS, err := render3d.NewCameraBuffer(nil, devS)
	if err != nil {
		t.Fatalf("NewCameraBuffer sRGB: %v", err)
	}
	defer func() { _ = camBufS.Close() }()
	camBufS.WriteCamera(cam)

	pbrSRGB, err := render3d.NewWorldUIPanel(nil, devS, render3d.WorldUIPanelOptions{
		Label: "pbr-srgb",
		Draw: func(d *core.Drawing, b core.Bounds) {
			d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, float32(b.Size.Width), float32(b.Size.Height))
		},
		PixelWidth:       32,
		PixelHeight:      32,
		WorldWidth:       2,
		WorldHeight:      2,
		Lighting:         render3d.WorldUIPanelPBR,
		EmissiveStrength: 10.0, // high radiance: tone-mapped on sRGB target -> strictly < 1.0 linear (not hard-clipped to 255 from raw linear without tonemap)
		ColorFormat:      gpu.FormatRGBA8UnormSRGB,
	})
	if err != nil {
		t.Fatalf("NewWorldUIPanel sRGB: %v", err)
	}
	defer func() { _ = pbrSRGB.Close() }()
	if err := pbrSRGB.Sync(); err != nil {
		t.Fatalf("Sync sRGB: %v", err)
	}
	encS := devS.BeginEncoder()
	passS := encS.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	if err := pbrSRGB.Draw(passS, camBufS); err != nil {
		t.Fatalf("Draw sRGB: %v", err)
	}
	passS.End()
	devS.Submit(encS.Finish())
	srSRGB.WaitIdle()
	if err := srSRGB.LastError(); err != nil {
		t.Fatalf("software renderer sRGB: %v", err)
	}
	pxS := srSRGB.Image().RGBAAt(16, 16)
	if pxS.R < 200 || pxS.R == 255 {
		t.Fatalf("expected tone-mapped bright pixel on sRGB target (200..254), got %+v", pxS)
	}
}
