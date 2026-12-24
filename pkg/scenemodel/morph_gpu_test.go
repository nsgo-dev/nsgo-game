package scenemodel_test

import (
	"errors"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPartGPUMorphSkinMatchesCPUPathMainAndShadow(t *testing.T) {
	built := buildSkinned(t)
	d := skinnedDrawable(t, built, "man", "Cylinder")
	if d == nil || d.Skin == nil || len(d.Parts) == 0 {
		t.Fatal("RiggedSimple cylinder missing skin or parts")
	}
	vCount := len(d.Parts[0].Mesh.Positions)

	// Attach 2 morph targets (radial inflate + upper flare) onto the skinned RiggedSimple cylinder.
	inflatePos := make([]math3d.Vec3, vCount)
	inflateNrm := make([]math3d.Vec3, vCount)
	flarePos := make([]math3d.Vec3, vCount)
	for i, p := range d.Parts[0].Mesh.Positions {
		inflatePos[i] = math3d.Vec3{X: p.X * 0.45, Y: 0, Z: p.Z * 0.45}
		if i < len(d.Parts[0].Mesh.Normals) {
			inflateNrm[i] = d.Parts[0].Mesh.Normals[i].Scale(0.25)
		}
		flarePos[i] = math3d.Vec3{X: p.X * 0.3, Y: 0.35, Z: p.Z * 0.3}
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{
		{Name: "inflate", Positions: inflatePos, Normals: inflateNrm},
		{Name: "flare", Positions: flarePos},
	}); err != nil {
		t.Fatalf("SetMorphTargets: %v", err)
	}

	const size = 96
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	gpuPart, err := scenemodel.NewPartGPUMorphSkin(sc, dev, d, 0, scenemodel.PartGPUMorphSkinOptions{Label: "rigged-morph"})
	if err != nil {
		t.Fatalf("NewPartGPUMorphSkin: %v", err)
	}
	if !gpuPart.Skinned() || !gpuPart.Valid() {
		t.Fatalf("expected skinned valid PartGPUMorphSkin, got skinned=%v valid=%v", gpuPart.Skinned(), gpuPart.Valid())
	}
	if gpuPart.VertexUploadCount() != 0 {
		t.Fatalf("VertexUploadCount = %d, want 0", gpuPart.VertexUploadCount())
	}

	// Bend the upper bone AND apply non-zero morph weights!
	bendElbow(t, built)
	if err := d.SetMorphWeights([]float32{0.9, 0.5}); err != nil {
		t.Fatalf("SetMorphWeights: %v", err)
	}

	gpuPart.BeginFrame()
	morphUp, skinUp, err := gpuPart.Sync(dev)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if !morphUp || !skinUp {
		t.Fatalf("Sync = (morph=%v, skin=%v), want (true, true)", morphUp, skinUp)
	}
	if gpuPart.WeightUploadCount() != 1 || gpuPart.VertexUploadCount() != 0 {
		t.Fatalf("uploads = (weight=%d, vertex=%d), want (1, 0)", gpuPart.WeightUploadCount(), gpuPart.VertexUploadCount())
	}
	// Second Sync with unchanged weights and joints must be a no-op!
	if m2, s2, err := gpuPart.Sync(dev); err != nil || m2 || s2 {
		t.Fatalf("unchanged Sync = (%v, %v, %v), want (false, false, nil)", m2, s2, err)
	}

	// Build exact CPU reference (morph FIRST, then skin) using scenemodel's own PartMorphMesh + PartSkinnedMesh + Skin.JointMatrices.
	mm, ok := d.PartMorphMesh(0)
	if !ok {
		t.Fatal("PartMorphMesh returned false")
	}
	sm, ok := d.PartSkinnedMesh(0)
	if !ok {
		t.Fatal("PartSkinnedMesh returned false")
	}
	joints := d.Skin.JointMatrices(nil, d.Node)
	cpuPos := make([]math3d.Vec3, len(sm.Positions))
	cpuNrm := make([]math3d.Vec3, len(sm.Normals))
	for i := range sm.Positions {
		mp, mn := render3d.EvalMorphVertex(sm.Positions[i], sm.Normals[i], i, mm.Targets, mm.Weights)
		sp, sn := render3d.SkinVertex(mp, mn, sm.Joints[i], sm.Weights[i], joints)
		cpuPos[i] = sp
		cpuNrm[i] = sn
	}
	cpuRefMesh, err := render3d.UploadMesh(sc, dev, render3d.Mesh{
		Positions: cpuPos,
		Normals:   cpuNrm,
		UVs:       sm.UVs,
		Indices:   sm.Indices,
	}, render3d.MeshUpload{Label: "cpu-ref"})
	if err != nil {
		t.Fatalf("UploadMesh cpuRef: %v", err)
	}

	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	cam.SetViewport(size, size)

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)

	lightBuf, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}, Intensity: 1.0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.5}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}

	pbrDraw, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(gpuPart.WorldMatrix(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.25, Y: 0.75, Z: 0.35},
		Alpha:     1,
		Roughness: 0.5,
	}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}

	gpuPipe, err := render3d.NewLitPBRMorphSkinnedPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), gpuPart.MorphSkinGroup().Layout(), render3d.MorphPipelineOptions{
		Label:       "sm-gpu-morph-skin",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRMorphSkinnedPipeline: %v", err)
	}
	cpuPipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), render3d.LitPBRPipelineOptions{
		Label:       "sm-cpu-ref",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}

	renderMain := func(useGPU bool) *image.RGBA {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		if useGPU {
			pass.SetPipeline(gpuPipe)
		} else {
			pass.SetPipeline(cpuPipe)
		}
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, pbrDraw.BindGroup())
		if useGPU {
			gpuPart.Draw(pass, render3d.LitPBRMorphGroup)
		} else {
			cpuRefMesh.Draw(pass)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	gpuImg := renderMain(true)
	cpuImg := renderMain(false)
	if largest, over := maxPixelDiff(gpuImg, cpuImg, 4); over > size*size/200 {
		t.Errorf("scenemodel GPU morph+skin main pass differed from CPU path at %d pixels (largest diff %d)", over, largest)
	}

	// Shadow pass parity against CPU reference!
	shadowMap, err := render3d.NewDirectionalShadowMap(sc, dev, render3d.ShadowMapOptions{
		Label:      "sm-combo-shadow",
		Resolution: 128,
		PCFKernel:  render3d.ShadowFilterHard,
		CullMode:   gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	if _, err := shadowMap.Update(dev, render3d.DirectionalShadowConfig{
		Direction:  math3d.Vec3{X: -0.3, Y: -1, Z: -0.2}.Norm(),
		Target:     math3d.Vec3{Y: 0.9},
		OrthoSize:  5,
		DepthRange: 12,
		Resolution: 128,
		DepthBias:  0.002,
		NormalBias: 0.01,
		PCFKernel:  render3d.ShadowFilterHard,
		Strength:   1.0,
	}); err != nil {
		t.Fatalf("shadowMap.Update: %v", err)
	}
	shadowPipe, err := render3d.NewMorphSkinnedShadowPipeline(sc, dev, shadowMap.CasterLayout(), gpuPart.MorphSkinGroup().Layout(), render3d.MorphShadowPipelineOptions{
		Label:    "sm-shadow-pipe",
		CullMode: gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewMorphSkinnedShadowPipeline: %v", err)
	}
	floorMesh, err := render3d.UploadMesh(sc, dev, render3d.Mesh{
		Positions: []math3d.Vec3{{X: -3, Z: -3}, {X: 3, Z: -3}, {X: 3, Z: 3}, {X: -3, Z: 3}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 2, 1, 0, 3, 2},
	}, render3d.MeshUpload{Label: "floor"})
	if err != nil {
		t.Fatalf("UploadMesh floor: %v", err)
	}
	recvPipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), render3d.LitPBRPipelineOptions{
		Label:        "sm-floor-recv",
		DepthFormat:  gpu.FormatDepth24Plus,
		ShadowLayout: shadowMap.Layout(),
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions(floor): %v", err)
	}
	_ = lightBuf.Update(dev, render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.12, Y: 0.12, Z: 0.12}, Intensity: 1.0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.3, Y: -1, Z: -0.2}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	})
	pbrDraw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85},
		Alpha:     1,
		Roughness: 0.9,
	}))

	renderShadow := func(useGPU bool) *image.RGBA {
		enc := dev.BeginEncoder()
		sp := shadowMap.BeginShadowPass(dev, enc)
		if useGPU {
			if !gpuPart.DrawShadow(shadowMap, sp, shadowPipe) {
				t.Fatalf("DrawShadow returned false")
			}
		} else {
			if !shadowMap.DrawCaster(sp, cpuRefMesh, gpuPart.WorldMatrix()) {
				t.Fatalf("DrawCaster returned false")
			}
		}
		sp.End()

		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(recvPipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, pbrDraw.BindGroup())
		pass.SetBindGroup(render3d.ShadowGroup, shadowMap.BindGroup())
		floorMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	gpuShad := renderShadow(true)
	cpuShad := renderShadow(false)
	if largest, over := maxPixelDiff(gpuShad, cpuShad, 4); over > size*size/150 {
		t.Errorf("scenemodel GPU morph+skin shadow differed from CPU path at %d pixels (largest diff %d)", over, largest)
	}
}

func TestPartGPUMorphSkinRigidValidationAndScopeCleanup(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// Rigid morphed drawable (unskinned).
	node := scene3d.NewNode("rigid")
	d := &scenemodel.Drawable{
		Node:   node,
		Object: "rigid_quad",
		Parts: []scenemodel.Part{{
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			},
		}},
	}
	if _, err := scenemodel.NewPartGPUMorphSkin(nil, dev, d, 0, scenemodel.PartGPUMorphSkinOptions{}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("expected ErrInvalidMesh when part has no morph targets, got %v", err)
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{
		Name:      "stretch",
		Positions: []math3d.Vec3{{}, {X: 0.5}, {Y: 0.5}},
	}}); err != nil {
		t.Fatalf("SetMorphTargets: %v", err)
	}

	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := scenemodel.NewPartGPUMorphSkin(disposed, dev, d, 0, scenemodel.PartGPUMorphSkinOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("expected ErrInvalidDescriptor on disposed scope, got %v", err)
	}
	if _, err := scenemodel.NewPartGPUMorphSkin(nil, nil, d, 0, scenemodel.PartGPUMorphSkinOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("expected ErrDeviceLost on nil device, got %v", err)
	}

	countMorphRes := func() int {
		n := 0
		for _, r := range render3d.Resources() {
			if r.Owner == "morph_gpu" {
				n++
			}
		}
		return n
	}
	baseRes := countMorphRes()

	sc := core.NewRoot(core.RootOptions{})
	part, err := scenemodel.NewPartGPUMorphSkin(sc, dev, d, 0, scenemodel.PartGPUMorphSkinOptions{Label: "rigid-test"})
	if err != nil {
		t.Fatalf("NewPartGPUMorphSkin(rigid): %v", err)
	}
	if part.Skinned() || !part.Valid() || part.RigidMesh() == nil || part.SkinnedMesh() != nil {
		t.Fatalf("unexpected rigid PartGPUMorphSkin state")
	}
	if err := d.SetMorphWeights([]float32{0.75}); err != nil {
		t.Fatalf("SetMorphWeights: %v", err)
	}
	mUp, sUp, err := part.Sync(dev)
	if err != nil || !mUp || sUp {
		t.Fatalf("Sync(rigid) = (%v, %v, %v), want (true, false, nil)", mUp, sUp, err)
	}
	if !(math.Abs(float64(part.MorphTable().Weights(nil)[0])-0.75) <= 1e-6) {
		t.Fatalf("synced weight mismatch")
	}

	sc.Dispose()
	if part.Valid() {
		t.Error("part still valid after scope disposal")
	}
	if err := part.Close(); err != nil {
		t.Errorf("idempotent Close after dispose: %v", err)
	}
	if got := countMorphRes(); got != baseRes {
		t.Errorf("morph_gpu resource leak after scope disposal: got %d, want %d", got, baseRes)
	}
}

func TestPartGPUMorphSkinSyncDetachedSkinAndEffectScope(t *testing.T) {
	built := buildSkinned(t)
	d := skinnedDrawable(t, built, "man", "Cylinder")
	vCount := len(d.Parts[0].Mesh.Positions)
	dp := make([]math3d.Vec3, vCount)
	for i := range dp {
		dp[i] = math3d.Vec3{Y: 0.1}
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "lift", Positions: dp}}); err != nil {
		t.Fatalf("SetMorphTargets: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	tick := core.NewSignal(root, 0)

	var part *scenemodel.PartGPUMorphSkin
	root.Run(func() {
		var err error
		part, err = scenemodel.NewPartGPUMorphSkin(root, dev, d, 0, scenemodel.PartGPUMorphSkinOptions{Label: "effect-sm-part"})
		if err != nil {
			t.Fatalf("NewPartGPUMorphSkin: %v", err)
		}
	})

	// Run morph updates inside an Effect, detach d.Skin, and force morph uniform ring growth (9 updates > default 8 slots).
	// PartGPUMorphSkin.Sync must still sync p.morphSkin even when d.Skin == nil, and live buffers must survive Effect re-runs!
	d.Skin = nil
	root.Effect(func() {
		v := tick.Get()
		if v == 0 {
			return
		}
		for step := range 10 {
			w := float32(v)*0.1 + float32(step)*0.01
			if err := d.SetMorphWeights([]float32{w}); err != nil {
				t.Errorf("SetMorphWeights: %v", err)
			}
			if _, _, err := part.Sync(dev); err != nil {
				t.Errorf("Sync(detached skin, step %d): %v", step, err)
			}
		}
	})

	tick.Set(1)
	tick.Set(0) // Re-run without allocating -> disposes tick 1's Effect scope.
	if !part.Valid() {
		t.Fatal("PartGPUMorphSkin became invalid after Effect scope re-run")
	}
	part.BeginFrame()
	if !part.Valid() {
		t.Fatal("PartGPUMorphSkin became invalid after BeginFrame")
	}

	root.Dispose()
	if part.Valid() {
		t.Fatal("PartGPUMorphSkin still valid after root.Dispose()")
	}
}
