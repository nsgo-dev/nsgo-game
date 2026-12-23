package render3d_test

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestReceiveShadowEncodingAndFlags(t *testing.T) {
	mat := render3d.Material{NoReceiveShadow: true}
	if mat.ReceivesShadow() {
		t.Fatalf("Material{NoReceiveShadow: true}.ReceivesShadow() = true, want false")
	}
	if !(render3d.Material{}).ReceivesShadow() {
		t.Fatalf("Material{}.ReceivesShadow() = false, want true")
	}

	item := render3d.DrawItem{NoReceiveShadow: true}
	if item.ReceivesShadow() {
		t.Fatalf("DrawItem{NoReceiveShadow: true}.ReceivesShadow() = true, want false")
	}
	if !(render3d.DrawItem{}).ReceivesShadow() {
		t.Fatalf("DrawItem{}.ReceivesShadow() = false, want true")
	}

	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{NoReceiveShadow: true})
	if !u.NoReceiveShadow {
		t.Fatalf("NewPBRDrawUniform did not copy NoReceiveShadow")
	}
	var buf [render3d.PBRDrawUniformSize]byte
	u.Encode(buf[:])
	visY := binary.LittleEndian.Uint32(buf[180:184])
	if visY&render3d.VisibilityNoReceiveShadowBit == 0 {
		t.Fatalf("encoded visibility.y = %#x, want bit %#x set", visY, render3d.VisibilityNoReceiveShadowBit)
	}

	u2 := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{})
	u2.Encode(buf[:])
	visY2 := binary.LittleEndian.Uint32(buf[180:184])
	if visY2&render3d.VisibilityNoReceiveShadowBit != 0 {
		t.Fatalf("encoded visibility.y = %#x, want NoReceiveShadow bit clear by default", visY2)
	}
}

func TestReceiveShadowSkipsShadowMapInGPU(t *testing.T) {
	renderFloor := func(noReceive bool) (litR, shadowR uint8) {
		sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 5.5}, math3d.DegToRad(45), 1, 0.1, 40)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		camBuf.WriteCamera(cam)

		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}, Intensity: 1},
			Directional: []render3d.DirectionalLight{
				{Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 3.0},
			},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "rs-lights"})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer lightBuf.Close()

		floorMat := render3d.PBRMaterial{
			BaseColor:       math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85},
			Roughness:       0.9,
			NoReceiveShadow: noReceive,
		}
		floorDraw, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), floorMat), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer floor: %v", err)
		}
		defer floorDraw.Close()

		smOpts := render3d.DefaultShadowMapOptions()
		smOpts.Resolution = 128
		sm, err := render3d.NewDirectionalShadowMap(nil, dev, smOpts)
		if err != nil {
			t.Fatalf("NewDirectionalShadowMap: %v", err)
		}
		defer sm.Close()
		smCfg := render3d.DefaultDirectionalShadowConfig()
		smCfg.Direction = math3d.Vec3{X: 0, Y: -1, Z: 0}
		smCfg.Strength = 1.0
		bounds := math3d.AABB{Min: math3d.Vec3{X: -4, Y: -1, Z: -4}, Max: math3d.Vec3{X: 4, Y: 4, Z: 4}}
		if _, err := sm.UpdateBounds(dev, smCfg, bounds); err != nil {
			t.Fatalf("UpdateBounds: %v", err)
		}

		pipe, err := render3d.NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), floorDraw.Layout(), render3d.LitPBRPipelineOptions{
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			ShadowLayout: sm.Layout(),
		})
		if err != nil {
			t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
		}
		defer pipe.Close()

		floorMesh, err := render3d.UploadMesh(nil, dev, shadowFloorMesh(4), render3d.MeshUpload{Label: "floor"})
		if err != nil {
			t.Fatalf("UploadMesh floor: %v", err)
		}
		defer floorMesh.Close()

		boxMesh, err := render3d.UploadMesh(nil, dev, shadowBoxMesh(), render3d.MeshUpload{Label: "caster"})
		if err != nil {
			t.Fatalf("UploadMesh box: %v", err)
		}
		defer boxMesh.Close()

		casterModel := math3d.Translate(math3d.Vec3{X: 0, Y: 1.5, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.6, Y: 0.4, Z: 1.6}))

		enc := dev.BeginEncoder()
		if sp := sm.BeginShadowPass(dev, enc); sp != nil {
			sm.DrawCaster(sp, boxMesh, casterModel)
			sp.End()
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, floorDraw.BindGroup())
		pass.SetBindGroup(render3d.ShadowGroup, sm.BindGroup())
		floorMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())

		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		img := sr.Image()
		// Center pixel is directly under the caster; far left pixel is unoccluded.
		center := img.RGBAAt(48, 48)
		lit := img.RGBAAt(12, 48)
		return lit.R, center.R
	}

	litWithShadow, centerWithShadow := renderFloor(false)
	litNoShadow, centerNoShadow := renderFloor(true)

	if int(litWithShadow)-int(centerWithShadow) < 40 {
		t.Fatalf("expected strong shadow when ReceiveShadow=true: lit=%d center=%d", litWithShadow, centerWithShadow)
	}
	if int(litNoShadow)-int(centerNoShadow) > 10 {
		t.Fatalf("expected unshadowed direct lighting when NoReceiveShadow=true: lit=%d center=%d", litNoShadow, centerNoShadow)
	}
	if !(math.Abs(float64(centerNoShadow)-float64(litWithShadow)) <= 15) {
		t.Fatalf("expected NoReceiveShadow center (%d) to match lit floor (%d)", centerNoShadow, litWithShadow)
	}
}

func TestShadowCatcherValidationAndWGSL(t *testing.T) {
	def := render3d.DefaultShadowCatcherMaterial()
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultShadowCatcherMaterial.Validate: %v", err)
	}
	if err := (render3d.ShadowCatcherMaterial{ShadowColor: [3]float32{-0.1, 0, 0}, ShadowOpacity: 1}).Validate(); !errors.Is(err, render3d.ErrInvalidShadowCatcher) {
		t.Fatalf("negative ShadowColor err = %v, want ErrInvalidShadowCatcher", err)
	}
	if err := (render3d.ShadowCatcherMaterial{ShadowOpacity: 1.5}).Validate(); !errors.Is(err, render3d.ErrInvalidShadowCatcher) {
		t.Fatalf("out-of-range ShadowOpacity err = %v, want ErrInvalidShadowCatcher", err)
	}
	if err := (render3d.ShadowCatcherMaterial{ShadowOpacity: float32(math.NaN())}).Validate(); !errors.Is(err, render3d.ErrInvalidShadowCatcher) {
		t.Fatalf("NaN ShadowOpacity err = %v, want ErrInvalidShadowCatcher", err)
	}

	got := render3d.EvaluateShadowCatcher([3]float32{0.1, 0.2, 0.3}, 0.5, 0.2)
	if !(math.Abs(float64(got[3]-0.4)) <= 1e-5) {
		t.Fatalf("EvaluateShadowCatcher alpha = %v, want 0.4", got[3])
	}
	gotLit := render3d.EvaluateShadowCatcher([3]float32{0, 0, 0}, 1.0, 1.0)
	if gotLit[3] != 0 {
		t.Fatalf("EvaluateShadowCatcher fully lit alpha = %v, want 0", gotLit[3])
	}

	if len(render3d.ShadowCatcherWGSL) >= 256*1024 {
		t.Fatalf("ShadowCatcherWGSL size %d exceeds 256 KiB", len(render3d.ShadowCatcherWGSL))
	}
	if strings.Contains(render3d.ShadowCatcherWGSL, ": texture_depth_2d") {
		// Verify texture_depth_2d only appears in module-scope var declarations, never function params.
		for _, line := range strings.Split(render3d.ShadowCatcherWGSL, "\n") {
			if strings.Contains(line, "fn ") && strings.Contains(line, "texture_depth_2d") {
				t.Fatalf("ShadowCatcherWGSL must not take texture_depth_2d as a function parameter: %s", line)
			}
		}
	}
	if _, err := gpu.CompileWGSL(render3d.ShadowCatcherWGSL); err != nil {
		t.Fatalf("gpu.CompileWGSL(ShadowCatcherWGSL): %v", err)
	}
}

func TestShadowCatcherPipelineGPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 5.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	smOpts := render3d.DefaultShadowMapOptions()
	smOpts.Resolution = 128
	sm, err := render3d.NewDirectionalShadowMap(nil, dev, smOpts)
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	defer sm.Close()
	smCfg := render3d.DefaultDirectionalShadowConfig()
	smCfg.Direction = math3d.Vec3{X: 0, Y: -1, Z: 0}
	smCfg.Strength = 1.0
	if _, err := sm.UpdateBounds(dev, smCfg, math3d.AABB{Min: math3d.Vec3{X: -4, Y: -1, Z: -4}, Max: math3d.Vec3{X: 4, Y: 4, Z: 4}}); err != nil {
		t.Fatalf("UpdateBounds: %v", err)
	}

	floorMesh, err := render3d.UploadMesh(nil, dev, shadowFloorMesh(4), render3d.MeshUpload{Label: "sc-floor"})
	if err != nil {
		t.Fatalf("UploadMesh floor: %v", err)
	}
	defer floorMesh.Close()
	boxMesh, err := render3d.UploadMesh(nil, dev, shadowBoxMesh(), render3d.MeshUpload{Label: "sc-box"})
	if err != nil {
		t.Fatalf("UploadMesh box: %v", err)
	}
	defer boxMesh.Close()

	// Nil / disposed guard checks.
	if _, err := render3d.NewShadowCatcherPipeline(nil, nil, camBuf.Layout(), render3d.ShadowCatcherPipelineOptions{}); err == nil {
		t.Fatalf("expected error for nil device")
	}
	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := render3d.NewShadowCatcherPipeline(disposed, dev, camBuf.Layout(), render3d.ShadowCatcherPipelineOptions{}); !errors.Is(err, render3d.ErrInvalidShadowCatcher) {
		t.Fatalf("disposed scope err = %v, want ErrInvalidShadowCatcher", err)
	}

	scPipe, err := render3d.NewShadowCatcherPipeline(nil, dev, camBuf.Layout(), render3d.ShadowCatcherPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewShadowCatcherPipeline: %v", err)
	}
	defer scPipe.Close()

	casterModel := math3d.Translate(math3d.Vec3{X: 0, Y: 1.5, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.6, Y: 0.4, Z: 1.6}))

	scPipe.BeginFrame()
	enc := dev.BeginEncoder()
	if sp := sm.BeginShadowPass(dev, enc); sp != nil {
		sm.DrawCaster(sp, boxMesh, casterModel)
		sp.End()
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0), // transparent backdrop
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat := render3d.ShadowCatcherMaterial{
		ShadowColor:   [3]float32{0.02, 0.04, 0.08},
		ShadowOpacity: 0.75,
	}
	if err := scPipe.Draw(pass, floorMesh, math3d.Mat4Identity(), mat, render3d.ShadowCatcherShadows{Directional: sm}); err != nil {
		t.Fatalf("ShadowCatcherPipeline.Draw: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())

	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	img := sr.Image()
	litPx := img.RGBAAt(12, 48)
	shadowPx := img.RGBAAt(48, 48)

	if litPx.A != 0 {
		t.Fatalf("fully lit shadow-catcher pixel alpha = %d, want 0", litPx.A)
	}
	if shadowPx.A < 120 {
		t.Fatalf("shadowed shadow-catcher pixel alpha = %d, want >= 120 (0.75 opacity)", shadowPx.A)
	}

	if err := scPipe.Close(); err != nil {
		t.Fatalf("ShadowCatcherPipeline.Close: %v", err)
	}
	if scPipe.Valid() {
		t.Fatalf("expected Valid() == false after Close()")
	}
	// Idempotent double close and nil receiver safety.
	if err := scPipe.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	var nilPipe *render3d.ShadowCatcherPipeline
	nilPipe.BeginFrame()
	if err := nilPipe.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func countTrackedOwner(owner string) int {
	n := 0
	for _, r := range render3d.Resources() {
		if r.Owner == owner {
			n++
		}
	}
	return n
}

func TestShadowCatcherMultiDrawRingGrowthAndResources(t *testing.T) {
	before := countTrackedOwner("shadow_catcher")

	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 5.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	smOpts := render3d.DefaultShadowMapOptions()
	smOpts.Resolution = 128
	sm, err := render3d.NewDirectionalShadowMap(nil, dev, smOpts)
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	defer sm.Close()
	smCfg := render3d.DefaultDirectionalShadowConfig()
	smCfg.Direction = math3d.Vec3{X: 0, Y: -1, Z: 0}
	smCfg.Strength = 1.0
	if _, err := sm.UpdateBounds(dev, smCfg, math3d.AABB{Min: math3d.Vec3{X: -5, Y: -1, Z: -5}, Max: math3d.Vec3{X: 5, Y: 4, Z: 5}}); err != nil {
		t.Fatalf("UpdateBounds: %v", err)
	}

	floorMesh, err := render3d.UploadMesh(nil, dev, shadowFloorMesh(1.4), render3d.MeshUpload{Label: "sc-tile"})
	if err != nil {
		t.Fatalf("UploadMesh floor: %v", err)
	}
	defer floorMesh.Close()
	boxMesh, err := render3d.UploadMesh(nil, dev, shadowBoxMesh(), render3d.MeshUpload{Label: "sc-box2"})
	if err != nil {
		t.Fatalf("UploadMesh box: %v", err)
	}
	defer boxMesh.Close()

	scPipe, err := render3d.NewShadowCatcherPipeline(nil, dev, camBuf.Layout(), render3d.ShadowCatcherPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		Retained:    true,
	})
	if err != nil {
		t.Fatalf("NewShadowCatcherPipeline: %v", err)
	}

	// Render two side-by-side shadow catchers with distinct opacities in one encoder, plus >64 draws to exercise ring growth.
	scPipe.BeginFrame()
	enc := dev.BeginEncoder()
	if sp := sm.BeginShadowPass(dev, enc); sp != nil {
		sm.DrawCaster(sp, boxMesh, math3d.Translate(math3d.Vec3{X: -1.6, Y: 1.5, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.5, Y: 0.4, Z: 1.5})))
		sm.DrawCaster(sp, boxMesh, math3d.Translate(math3d.Vec3{X: 1.6, Y: 1.5, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 1.5, Y: 0.4, Z: 1.5})))
		sp.End()
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	leftMat := render3d.ShadowCatcherMaterial{ShadowColor: [3]float32{0, 0, 0}, ShadowOpacity: 0.35}
	rightMat := render3d.ShadowCatcherMaterial{ShadowColor: [3]float32{0, 0, 0}, ShadowOpacity: 0.90}
	if err := scPipe.Draw(pass, floorMesh, math3d.Translate(math3d.Vec3{X: -1.6, Y: 0, Z: 0}), leftMat, render3d.ShadowCatcherShadows{Directional: sm}); err != nil {
		t.Fatalf("Draw left: %v", err)
	}
	if err := scPipe.Draw(pass, floorMesh, math3d.Translate(math3d.Vec3{X: 1.6, Y: 0, Z: 0}), rightMat, render3d.ShadowCatcherShadows{Directional: sm}); err != nil {
		t.Fatalf("Draw right: %v", err)
	}
	// Trigger ring growth beyond default 64 slots using offscreen draws.
	offModel := math3d.Translate(math3d.Vec3{X: 0, Y: -20, Z: 0})
	for range 70 {
		if err := scPipe.Draw(pass, floorMesh, offModel, leftMat, render3d.ShadowCatcherShadows{}); err != nil {
			t.Fatalf("Draw ring growth: %v", err)
		}
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}

	img := sr.Image()
	leftA := img.RGBAAt(28, 48).A
	rightA := img.RGBAAt(68, 48).A
	if leftA < 40 || leftA > 140 {
		t.Fatalf("left catcher alpha = %d, want in [40, 140] (~0.35 opacity)", leftA)
	}
	if rightA < 180 {
		t.Fatalf("right catcher alpha = %d, want >= 180 (~0.90 opacity)", rightA)
	}
	if rightA <= leftA+50 {
		t.Fatalf("expected distinct per-draw ring slots: leftA=%d rightA=%d", leftA, rightA)
	}

	// Next BeginFrame flushes retired ring buffers cleanly.
	scPipe.BeginFrame()
	if err := scPipe.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if after := countTrackedOwner("shadow_catcher"); after != before {
		t.Fatalf("shadow_catcher tracked resources after Close = %d, want %d", after, before)
	}
}

func TestShadowCatcherCSMSpotPointReversedZMSAASRGB(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6, Z: 5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	floorMesh, err := render3d.UploadMesh(nil, dev, shadowFloorMesh(3), render3d.MeshUpload{Label: "sc-csm-floor"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer floorMesh.Close()

	csm, err := render3d.NewCascadedShadowMap(nil, dev, render3d.DefaultCSMConfig())
	if err != nil {
		t.Fatalf("NewCascadedShadowMap: %v", err)
	}
	defer csm.Close()
	spot, err := render3d.NewSpotShadowMap(nil, dev, render3d.DefaultSpotShadowConfig())
	if err != nil {
		t.Fatalf("NewSpotShadowMap: %v", err)
	}
	defer spot.Close()
	spotAtlas, err := render3d.NewSpotShadowAtlas(nil, dev, render3d.DefaultSpotShadowConfig())
	if err != nil {
		t.Fatalf("NewSpotShadowAtlas: %v", err)
	}
	defer spotAtlas.Close()
	pt, err := render3d.NewPointShadowMap(nil, dev, render3d.DefaultPointShadowConfig())
	if err != nil {
		t.Fatalf("NewPointShadowMap: %v", err)
	}
	defer pt.Close()

	// Exercise ReversedZ + SampleCount: 4 (clamped) + FormatRGBA8UnormSRGB single-gamma + Retained.
	scPipe, err := render3d.NewShadowCatcherPipeline(nil, dev, camBuf.Layout(), render3d.ShadowCatcherPipelineOptions{
		ColorFormat: gpu.FormatRGBA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: 4,
		ReversedZ:   true,
		Retained:    true,
	})
	if err != nil {
		t.Fatalf("NewShadowCatcherPipeline(sRGB+ReversedZ+MSAA): %v", err)
	}
	defer scPipe.Close()

	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "sc-srgb-rt",
		Width:       64,
		Height:      64,
		ColorFormat: gpu.FormatRGBA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: render3d.ClampSampleCount(dev, 4),
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer rt.Close()

	scPipe.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rt.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      rt.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   0.0, // ReversedZ clear depth
		},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat := render3d.DefaultShadowCatcherMaterial()
	if err := scPipe.Draw(pass, floorMesh, math3d.Mat4Identity(), mat, render3d.ShadowCatcherShadows{
		CSM:   csm,
		Spot:  spot,
		Point: pt,
	}); err != nil {
		t.Fatalf("Draw(CSM+Spot+Point): %v", err)
	}
	if err := scPipe.Draw(pass, floorMesh, math3d.Mat4Identity(), mat, render3d.ShadowCatcherShadows{
		CSM:       csm,
		SpotAtlas: spotAtlas,
		Point:     pt,
	}); err != nil {
		t.Fatalf("Draw(CSM+SpotAtlas+Point): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
}
