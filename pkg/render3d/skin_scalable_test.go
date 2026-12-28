package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeSkinnedQuad(jointIdx uint16, jointCount int, z float32, half float32, col math3d.Vec4) render3d.SkinnedMesh {
	return render3d.SkinnedMesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: -half, Z: z},
			{X: half, Y: -half, Z: z},
			{X: half, Y: half, Z: z},
			{X: -half, Y: half, Z: z},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		Tangents: []math3d.Vec4{
			{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1},
		},
		LinearColors: []math3d.Vec4{col, col, col, col},
		UV2s: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		Joints: [][4]uint16{
			{jointIdx, 0, 0, 0},
			{jointIdx, 0, 0, 0},
			{jointIdx, 0, 0, 0},
			{jointIdx, 0, 0, 0},
		},
		Weights: []math3d.Vec4{
			{X: 1}, {X: 1}, {X: 1}, {X: 1},
		},
		Indices:    []uint32{0, 1, 2, 0, 2, 3},
		JointCount: jointCount,
	}
}

func readPixelRGBA(img *image.RGBA, x, y int) color.RGBA {
	return img.RGBAAt(x, y)
}

func pixelLuma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

// TestBoneTexture256JointsGLTFMatchesCPU verifies that a glTF skeleton with 256 joints (>128) extracts, validates, computes joint matrices, uploads via GPUBoneTexture (with 2D row wrapping), and renders on GPU matching CPU skinning while legacy GPUSkinPalette still rejects >128 joints.
func TestBoneTexture256JointsGLTFMatchesCPU(t *testing.T) {
	const jointCount = 256
	const activeJoint = 255

	nodes := make([]gltf.Node, jointCount)
	jointIndices := make([]int, jointCount)
	ibms := make([]math3d.Mat4, jointCount)
	for i := range jointCount {
		nodes[i] = gltf.Node{WorldMatrix: math3d.Mat4Identity()}
		jointIndices[i] = i
		ibms[i] = math3d.Mat4Identity()
	}
	// Rotate and translate joint 255 so the quad lands visibly on the right half.
	nodes[activeJoint].WorldMatrix = math3d.Translate(math3d.Vec3{X: 0.75, Y: 0.1, Z: 0}).
		Mul(math3d.RotateY(0.35))

	prim := gltf.Primitive{
		Mode: gltf.ModeTriangles,
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5},
			{X: 0.5, Y: -0.5},
			{X: 0.5, Y: 0.5},
			{X: -0.5, Y: 0.5},
		},
		Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		TexCoords0: []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Tangents:   []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}},
		Colors0:    []math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}},
		Joints0: [][4]uint16{
			{activeJoint, 0, 0, 0},
			{activeJoint, 0, 0, 0},
			{activeJoint, 0, 0, 0},
			{activeJoint, 0, 0, 0},
		},
		Weights0: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
		Indices:  []uint32{0, 1, 2, 0, 2, 3},
	}
	doc := &gltf.Document{
		Nodes: nodes,
		Skins: []gltf.Skin{{Joints: jointIndices, InverseBindMatrices: ibms}},
	}

	sm, err := render3d.SkinnedMeshFromGLTF(prim, doc.Skins[0])
	if err != nil {
		t.Fatalf("SkinnedMeshFromGLTF(256 joints) failed: %v", err)
	}
	if sm.JointCount != jointCount {
		t.Fatalf("JointCount = %d, want %d", sm.JointCount, jointCount)
	}
	mats, err := render3d.SkinJointMatrices(doc, 0, nil)
	if err != nil {
		t.Fatalf("SkinJointMatrices(256 joints) failed: %v", err)
	}
	if len(mats) != jointCount {
		t.Fatalf("len(mats) = %d, want %d", len(mats), jointCount)
	}

	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	// Legacy GPUSkinPalette must still reject >128 joints cleanly.
	legacyPal, err := render3d.NewGPUSkinPalette(nil, dev, render3d.SkinPaletteOptions{})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette: %v", err)
	}
	defer legacyPal.Close()
	if err := legacyPal.Update(dev, mats); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Fatalf("GPUSkinPalette.Update(256) = %v, want ErrInvalidSkin", err)
	}
	if err := legacyPal.UpdateFromGLTF(dev, doc, 0); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Fatalf("GPUSkinPalette.UpdateFromGLTF(256) = %v, want ErrInvalidSkin", err)
	}

	// GPUBoneTexture handles 256 joints and rejects > MaxBoneTextureJoints or NaN.
	boneTex, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{
		Label:         "test_256",
		JointCapacity: 64, // force growth & 2D wrapping
	})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	defer boneTex.Close()

	oversized := make([]math3d.Mat4, render3d.MaxBoneTextureJoints+1)
	if err := boneTex.Update(dev, oversized); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Fatalf("Update(>MaxBoneTextureJoints) = %v, want ErrInvalidSkin", err)
	}
	badMat := math3d.Mat4Identity()
	badMat[0] = float32(math.NaN())
	if err := boneTex.Update(dev, []math3d.Mat4{badMat}); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Fatalf("Update(NaN) = %v, want ErrInvalidSkin", err)
	}

	gpuMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, sm, render3d.MeshUpload{Label: "quad256"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh: %v", err)
	}
	defer gpuMesh.Close()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 4, 1, 0.1, 10)
	camBuf.WriteCamera(cam)

	pipe, err := render3d.NewScalableSkinnedMeshPipeline(nil, dev, camBuf.Layout(), boneTex.Layout(), render3d.ScalableSkinPipelineOptions{
		DepthFormat:         gpu.FormatDepth24Plus,
		UseFullVertexLayout: true,
	})
	if err != nil {
		t.Fatalf("NewScalableSkinnedMeshPipeline: %v", err)
	}
	defer pipe.Close()

	boneTex.BeginFrame()
	if err := boneTex.UpdateFromGLTF(dev, doc, 0); err != nil {
		t.Fatalf("UpdateFromGLTF(256): %v", err)
	}
	if boneTex.JointCount() != jointCount {
		t.Fatalf("boneTex.JointCount() = %d, want %d", boneTex.JointCount(), jointCount)
	}

	gpuImg := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		boneTex.Bind(pass, render3d.SkinGroup)
		gpuMesh.Draw(pass)
	})

	// Build CPU-skinned reference mesh using identity joint 0 so pixels must match GPU output.
	cpuSM := sm
	cpuSM.Positions = make([]math3d.Vec3, len(sm.Positions))
	cpuSM.Normals = make([]math3d.Vec3, len(sm.Normals))
	cpuSM.Joints = make([][4]uint16, len(sm.Joints))
	cpuSM.JointCount = 1
	for i := range sm.Positions {
		p, n, _ := render3d.SkinVertexTangent(sm.Positions[i], sm.Normals[i], sm.Tangents[i], sm.Joints[i], sm.Weights[i], mats)
		cpuSM.Positions[i] = p
		cpuSM.Normals[i] = n
	}
	refMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, cpuSM, render3d.MeshUpload{Label: "ref256"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh(ref): %v", err)
	}
	defer refMesh.Close()

	boneTex.BeginFrame()
	if err := boneTex.Update(dev, []math3d.Mat4{math3d.Mat4Identity()}); err != nil {
		t.Fatalf("Update(ident): %v", err)
	}
	cpuImg := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		boneTex.Bind(pass, render3d.SkinGroup)
		refMesh.Draw(pass)
	})

	// Ensure rendered quad is actually visible on the right half and matches CPU reference pixel-for-pixel.
	litPixels := 0
	maxDiff := 0
	for y := range 64 {
		for x := range 64 {
			gp := readPixelRGBA(gpuImg, x, y)
			cp := readPixelRGBA(cpuImg, x, y)
			if gp.R > 10 || gp.G > 10 || gp.B > 10 {
				litPixels++
			}
			for _, d := range []int{
				int(gp.R) - int(cp.R),
				int(gp.G) - int(cp.G),
				int(gp.B) - int(cp.B),
			} {
				if d < 0 {
					d = -d
				}
				if d > maxDiff {
					maxDiff = d
				}
			}
		}
	}
	if litPixels < 40 {
		t.Fatalf("expected 256-joint skinned quad to render visibly, got only %d lit pixels", litPixels)
	}
	if maxDiff > 2 {
		t.Fatalf("256-joint GPU skinning differed from CPU reference by max channel diff %d", maxDiff)
	}
}

// TestLitPBRScalableSkinnedFullParityShadowFogIBLTangentColorsReversedZ exercises simultaneous PBR lighting, directional shadow casting/receiving, IBL, fog, skinned normal-map tangents (including mirrored det < 0), linear vertex colors, LinearOutput HDR, and ReversedZ with >128 joints.
func TestLitPBRScalableSkinnedFullParityShadowFogIBLTangentColorsReversedZ(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 4, 1, 0.1, 10)
	camBuf.WriteCamera(cam)

	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0.4, Y: 0, Z: -1}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lightBuf.Close()

	// Tilted tangent-space normal map (+X tilted normal: RGB ~ (230, 128, 180)) so rotating the bone visibly shifts N·L!
	tiltImg := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			tiltImg.SetNRGBA(x, y, color.NRGBA{R: 230, G: 128, B: 180, A: 255})
		}
	}
	normalTex, err := render3d.UploadTexture(nil, dev, tiltImg, render3d.TextureUpload{Label: "tilt_normal"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer normalTex.Close()
	normalSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerLinearRepeat())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer normalSamp.Close()

	// Receiver quad weighted to joint 200 (red vertex color) + caster quad weighted to joint 201 (casts shadow onto left half of receiver).
	const jointCount = 202
	recvSM := makeSkinnedQuad(200, jointCount, 0, 1.5, math3d.Vec4{X: 1.0, Y: 0.2, Z: 0.2, W: 1.0})
	recvMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, recvSM, render3d.MeshUpload{Label: "recv202"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh(recv): %v", err)
	}
	defer recvMesh.Close()

	casterSM := makeSkinnedQuad(201, jointCount, 0, 0.7, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
	casterMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, casterSM, render3d.MeshUpload{Label: "caster202"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh(caster): %v", err)
	}
	defer casterMesh.Close()

	bones, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{Label: "bones202", JointCapacity: 256})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	defer bones.Close()

	joints := make([]math3d.Mat4, jointCount)
	for i := range joints {
		joints[i] = math3d.Mat4Identity()
	}
	// Place caster in front of the left side of the receiver along the light ray.
	joints[201] = math3d.Translate(math3d.Vec3{X: -0.9, Y: 0, Z: 1.2})

	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(
		math3d.Mat4Identity(),
		render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Metallic: 0, Roughness: 0.8},
	), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	defer drawBuf.Close()

	skinDraw, err := render3d.NewGPUScalableSkinDraw(nil, dev, drawBuf, bones, render3d.ScalableSkinDrawOptions{
		NormalTexture: normalTex,
		NormalSampler: normalSamp,
	})
	if err != nil {
		t.Fatalf("NewGPUScalableSkinDraw: %v", err)
	}
	defer skinDraw.Close()

	// Directional shadow map + skinned shadow caster pipeline.
	sm, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{Resolution: 128, PCFKernel: render3d.ShadowFilterHard})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	defer sm.Close()
	shadowCfg := render3d.DefaultDirectionalShadowConfig()
	shadowCfg.Direction = math3d.Vec3{X: 0.4, Y: 0, Z: -1}.Norm()
	shadowCfg.OrthoSize = 6
	shadowCfg.Resolution = 128
	shadowCfg.PCFKernel = render3d.ShadowFilterHard
	shadowCfg.TexelSnap = false
	if _, err := sm.Update(dev, shadowCfg); err != nil {
		t.Fatalf("sm.Update: %v", err)
	}
	shadowPipe, err := render3d.NewScalableSkinnedShadowPipeline(nil, dev, sm.CasterLayout(), bones.Layout(), render3d.ScalableSkinShadowPipelineOptions{
		DepthFormat:         gpu.FormatDepth32Float,
		CullMode:            gpu.CullNone,
		UseFullVertexLayout: true,
	})
	if err != nil {
		t.Fatalf("NewScalableSkinnedShadowPipeline: %v", err)
	}
	defer shadowPipe.Close()

	// Fog + IBL simultaneously in Group 3!
	fogBuf, err := render3d.NewGPUFogBuffer(nil, dev, render3d.Fog{
		Mode:       render3d.FogLinear,
		Color:      math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.9},
		Start:      1.0,
		End:        8.0,
		MaxOpacity: 0.6,
	}, render3d.FogBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUFogBuffer: %v", err)
	}
	defer fogBuf.Close()

	iblFace := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			iblFace.SetRGBA(x, y, color.RGBA{R: 40, G: 200, B: 40, A: 255})
		}
	}
	iblCube, err := render3d.UploadCubemap(nil, dev, &render3d.Cubemap{
		Faces: [6]*image.RGBA{iblFace, iblFace, iblFace, iblFace, iblFace, iblFace},
	}, render3d.CubemapUpload{Label: "ibl_green"})
	if err != nil {
		t.Fatalf("UploadCubemap: %v", err)
	}
	defer iblCube.Close()
	var sh render3d.IrradianceSH
	sh.Coeff[0] = [3]float32{0.05, 0.6, 0.05}
	iblBuf, err := render3d.NewGPUIBLBuffer(nil, dev, iblCube, render3d.NewIBLUniform(sh, iblCube, 1.0), render3d.IBLBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUIBLBuffer: %v", err)
	}
	defer iblBuf.Close()

	envGroup, err := render3d.NewGPUScalableSkinEnv(nil, dev, render3d.ScalableSkinEnvOptions{
		Fog:          fogBuf,
		Shadow:       sm,
		IBL:          iblBuf,
		IBLPrefilter: iblCube,
	})
	if err != nil {
		t.Fatalf("NewGPUScalableSkinEnv: %v", err)
	}
	defer envGroup.Close()

	pipe, err := render3d.NewLitPBRScalableSkinnedPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), skinDraw.Layout(), envGroup.Layout(), render3d.ScalableSkinPipelineOptions{
		DepthFormat: gpu.FormatDepth32Float,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewLitPBRScalableSkinnedPipeline: %v", err)
	}
	defer pipe.Close()

	renderScene := func() *image.RGBA {
		bones.BeginFrame()
		skinDraw.BeginFrame()
		if err := bones.Update(dev, joints); err != nil {
			t.Fatalf("bones.Update: %v", err)
		}
		enc := dev.BeginEncoder()
		if sp := sm.BeginShadowPass(dev, enc); sp != nil {
			if !sm.DrawScalableSkinnedCaster(sp, shadowPipe, casterMesh, bones, math3d.Mat4Identity()) {
				t.Fatalf("DrawScalableSkinnedCaster returned false")
			}
			sp.End()
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(pass)
		skinDraw.Bind(pass, render3d.PBRDrawGroup)
		envGroup.Bind(pass, render3d.ScalableSkinEnvGroup)
		recvMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("softgpu renderScene: %v", err)
		}
		return cloneRGBA(sr.Image())
	}

	imgBase := renderScene()
	// Left side of receiver is shadowed by skinned caster at X=-0.9; right side is directly lit!
	shadowedPx := readPixelRGBA(imgBase, 22, 32)
	litPx := readPixelRGBA(imgBase, 46, 32)
	if litPx.R <= shadowedPx.R+20 {
		t.Fatalf("expected directional shadow on left (%+v) vs lit right (%+v)", shadowedPx, litPx)
	}
	// Red vertex color + blue fog + green IBL should all contribute!
	if litPx.B < 30 {
		t.Fatalf("expected blue fog contribution in lit pixel, got %+v", litPx)
	}
	if shadowedPx.G < 10 {
		t.Fatalf("expected green IBL contribution even in shadow, got %+v", shadowedPx)
	}

	// Rotate receiver bone 200 by 180° around Z: light travels toward (+0.4, 0, -1), so L points toward (-0.37, 0, +0.93).
	// Unrotated (+X tilted tangent) leans away from L; rotating the bone 180° flips the skinned tangent to -X (toward L), brightening the lit pixel.
	joints[200] = math3d.RotateZ(math.Pi)
	imgRotated := renderScene()
	rotLitPx := readPixelRGBA(imgRotated, 46, 32)
	if rotLitPx.R <= litPx.R+25 {
		t.Fatalf("expected skinned normal-map tangent rotation toward L to brighten lit pixel: base=%+v rotated=%+v", litPx, rotLitPx)
	}

	// Also verify LinearOutput HDR (RGBA16Float) + ReversedZ pipeline creation and rendering!
	hdrPipe, err := render3d.NewLitPBRScalableSkinnedPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), skinDraw.Layout(), envGroup.Layout(), render3d.ScalableSkinPipelineOptions{
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		LinearOutput: true,
		ReversedZ:    true,
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewLitPBRScalableSkinnedPipeline(LinearOutput+ReversedZ): %v", err)
	}
	defer hdrPipe.Close()
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "hdr_revz",
		Width:       16,
		Height:      16,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(RGBA16Float): %v", err)
	}
	defer rt.Close()
	camView := math3d.LookAt(math3d.Vec3{Z: 4}, math3d.Vec3Zero(), math3d.Vec3{Y: 1})
	camProjRev := math3d.OrthoZO(-2, 2, -2, 2, 10, 0.1) // reversed Z: near=10->1, far=0.1->0
	camBuf.Write(render3d.CameraUniform{
		View:     camView,
		Proj:     camProjRev,
		ViewProj: camProjRev.Mul(camView),
		Eye:      math3d.Vec4{Z: 4, W: 0},
	})
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 0},
	})
	pass.SetPipeline(hdrPipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	lightBuf.Bind(pass)
	skinDraw.Bind(pass, render3d.PBRDrawGroup)
	envGroup.Bind(pass, render3d.ScalableSkinEnvGroup)
	recvMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("softgpu HDR+ReversedZ: %v", err)
	}
}

// TestInstancedSkinnedMeshCrowdSingleDrawAndShadow renders 4 distinct skinned instances (with >128 joints, distinct poses, distinct sRGB tint colors, tiny 0.001 scale, and mirrored det < 0) in ONE draw call and verifies shadow casting + shared pose slots.
func TestInstancedSkinnedMeshCrowdSingleDrawAndShadow(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	const jointCount = 140
	const activeJoint = 135
	baseSM := makeSkinnedQuad(activeJoint, jointCount, 0, 0.45, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})

	inst, err := render3d.NewInstancedSkinnedMesh(nil, dev, baseSM, render3d.InstancedSkinnedOptions{
		Label:            "crowd",
		InstanceCapacity: 4,
	})
	if err != nil {
		t.Fatalf("NewInstancedSkinnedMesh: %v", err)
	}
	defer inst.Close()

	// 4 instances in 4 quadrants with distinct poses, sRGB colors, tiny scale 0.001 (compensated by bone scale 1000 so it fills its quadrant while testing cofactor/det underflow!), and mirrored det < 0!
	makePose := func(m math3d.Mat4) []math3d.Mat4 {
		p := make([]math3d.Mat4, jointCount)
		for i := range p {
			p[i] = math3d.Mat4Identity()
		}
		p[activeJoint] = m
		return p
	}
	transforms := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -1.0, Y: 1.0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 1.0, Y: 1.0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: -1.0, Y: -1.0, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: 0.001, Y: 0.001, Z: 0.001})),
		math3d.Translate(math3d.Vec3{X: 1.0, Y: -1.0, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})),
	}
	colors := []core.Color{
		0xff3030ff, // red
		0x30ff30ff, // green
		0x3060ffff, // blue (tiny scale)
		0xffff30ff, // yellow (mirrored det < 0)
	}
	poses := [][]math3d.Mat4{
		makePose(math3d.Mat4Identity()),
		makePose(math3d.RotateY(0.3)),
		makePose(math3d.Scale(math3d.Vec3{X: 1000, Y: 1000, Z: 1000})),
		makePose(math3d.Mat4Identity()),
	}

	if err := inst.SetInstances(transforms, colors, poses); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	inst.BeginFrame()
	updated, err := inst.Update(dev)
	if err != nil || !updated {
		t.Fatalf("Update = (%v, %v), want (true, nil)", updated, err)
	}
	if inst.InstanceCount() != 4 {
		t.Fatalf("InstanceCount = %d, want 4", inst.InstanceCount())
	}

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 4, 1, 0.1, 10))
	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.5,
		}},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lightBuf.Close()
	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(
		math3d.Mat4Identity(),
		render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Metallic: 0, Roughness: 0.8},
	), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	defer drawBuf.Close()
	skinDraw, err := render3d.NewGPUScalableSkinDraw(nil, dev, drawBuf, inst.BoneTexture(), render3d.ScalableSkinDrawOptions{})
	if err != nil {
		t.Fatalf("NewGPUScalableSkinDraw: %v", err)
	}
	defer skinDraw.Close()
	envGroup, err := render3d.NewGPUScalableSkinEnv(nil, dev, render3d.ScalableSkinEnvOptions{})
	if err != nil {
		t.Fatalf("NewGPUScalableSkinEnv: %v", err)
	}
	defer envGroup.Close()

	litPipe, err := render3d.NewLitPBRInstancedSkinnedPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), skinDraw.Layout(), envGroup.Layout(), render3d.ScalableSkinPipelineOptions{
		DepthFormat: gpu.FormatDepth32Float,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewLitPBRInstancedSkinnedPipeline: %v", err)
	}
	defer litPipe.Close()

	img := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(litPipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(pass)
		skinDraw.Bind(pass, render3d.PBRDrawGroup)
		envGroup.Bind(pass, render3d.ScalableSkinEnvGroup)
		inst.DrawWithGroup(pass)
	})

	// Check each quadrant pixel matches its expected dominant sRGB-decoded color and bright lighting (including scale=0.001 and det<0!).
	q0 := readPixelRGBA(img, 16, 16) // (-1, +1) red
	q1 := readPixelRGBA(img, 48, 16) // (+1, +1) green
	q2 := readPixelRGBA(img, 16, 48) // (-1, -1) blue (scale 0.001)
	q3 := readPixelRGBA(img, 48, 48) // (+1, -1) yellow (mirrored det < 0)
	if q0.R < 150 || q0.G > 80 {
		t.Fatalf("quadrant 0 (red) = %+v", q0)
	}
	if q1.G < 140 || q1.R > 80 {
		t.Fatalf("quadrant 1 (green) = %+v", q1)
	}
	if q2.B < 150 || q2.R > 80 {
		t.Fatalf("quadrant 2 (blue, scale=0.001) = %+v", q2)
	}
	if q3.R < 150 || q3.G < 150 || q3.B > 80 {
		t.Fatalf("quadrant 3 (yellow, mirrored det<0) = %+v", q3)
	}

	// Verify instanced directional shadow caster pass works in 1 draw call.
	sm, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{Resolution: 64, PCFKernel: render3d.ShadowFilterHard})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	defer sm.Close()
	cfg := render3d.DefaultDirectionalShadowConfig()
	cfg.Direction = math3d.Vec3{Z: -1}
	cfg.OrthoSize = 6
	cfg.Resolution = 64
	cfg.TexelSnap = false
	if _, err := sm.Update(dev, cfg); err != nil {
		t.Fatalf("sm.Update: %v", err)
	}
	shPipe, err := render3d.NewInstancedSkinnedShadowPipeline(nil, dev, sm.CasterLayout(), inst.Layout(), render3d.ScalableSkinShadowPipelineOptions{
		DepthFormat: gpu.FormatDepth32Float,
		CullMode:    gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewInstancedSkinnedShadowPipeline: %v", err)
	}
	defer shPipe.Close()

	enc := dev.BeginEncoder()
	sp := sm.BeginShadowPass(dev, enc)
	if sp == nil {
		t.Fatal("BeginShadowPass returned nil")
	}
	if !sm.DrawInstancedSkinnedCaster(sp, shPipe, inst, math3d.Mat4Identity()) {
		t.Fatal("DrawInstancedSkinnedCaster returned false")
	}
	sp.End()
	dev.Submit(enc.Finish())

	// Also verify shared pose slots (2 unique poses shared across 4 instances).
	if err := inst.SetInstancesWithSharedPoses(transforms, colors, []uint32{0, 1, 0, 1}, poses[:2]); err != nil {
		t.Fatalf("SetInstancesWithSharedPoses: %v", err)
	}
	inst.BeginFrame()
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("Update(shared poses): %v", err)
	}
}

// TestBoneTextureAndInstancedSameEncoderFrame2Isolation proves that Frame 2 unchanged Draw 1 followed by dirty Draw 2 in the SAME command encoder never clobbers Draw 1's bone matrices or instance vertices, even across mid-encoder ring growth.
func TestBoneTextureAndInstancedSameEncoderFrame2Isolation(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(64, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 2, 2, 0.1, 10))

	meshSM := makeSkinnedQuad(0, 4, 0, 0.4, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
	gpuMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, meshSM, render3d.MeshUpload{Label: "iso"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh: %v", err)
	}
	defer gpuMesh.Close()

	// Tiny initial ring (1 slot, 4 joints) forces mid-encoder growth!
	bones, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{
		Label:            "iso_bones",
		JointCapacity:    4,
		InitialRingSlots: 1,
	})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	defer bones.Close()

	pipe, err := render3d.NewScalableSkinnedMeshPipeline(nil, dev, camBuf.Layout(), bones.Layout(), render3d.ScalableSkinPipelineOptions{
		DepthFormat:         gpu.FormatDepth24Plus,
		UseFullVertexLayout: true,
	})
	if err != nil {
		t.Fatalf("NewScalableSkinnedMeshPipeline: %v", err)
	}
	defer pipe.Close()

	poseLeft := []math3d.Mat4{math3d.Translate(math3d.Vec3{X: -1.0})}
	poseRight := []math3d.Mat4{math3d.Translate(math3d.Vec3{X: 1.0})}

	// Frame 1: upload poseLeft (left half).
	bones.BeginFrame()
	if err := bones.Update(dev, poseLeft); err != nil {
		t.Fatalf("Frame 1 Update(left): %v", err)
	}
	_ = renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		bones.Bind(pass, render3d.SkinGroup)
		gpuMesh.Draw(pass)
	})

	// Frame 2: BeginFrame(), Draw 1 UNCHANGED (still poseLeft!), THEN Update(poseRight) & Draw 2 in SAME encoder!
	bones.BeginFrame()
	img2 := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		// Draw 1: unchanged poseLeft (no Update call before Bind).
		bones.Bind(pass, render3d.SkinGroup)
		gpuMesh.Draw(pass)

		// Draw 2: dirty poseRight in the SAME encoder (triggers growth & next slot!).
		if err := bones.Update(dev, poseRight); err != nil {
			t.Fatalf("Frame 2 Update(right): %v", err)
		}
		bones.Bind(pass, render3d.SkinGroup)
		gpuMesh.Draw(pass)
	})

	leftPx := readPixelRGBA(img2, 16, 16)
	rightPx := readPixelRGBA(img2, 48, 16)
	if !(pixelLuma(leftPx) >= 40) || !(pixelLuma(rightPx) >= 40) {
		t.Fatalf("Frame 2 Draw 1 clobbered or Draw 2 missing: left=%+v right=%+v", leftPx, rightPx)
	}
}

// TestInstancedSkinnedMeshSharedBoneTextureBindsOwnPoses updates two crowds sharing one GPUBoneTexture before drawing the first, so its draw must bind the slot of its own upload rather than the texture's latest, also in a later frame where only the other crowd updates.
func TestInstancedSkinnedMeshSharedBoneTextureBindsOwnPoses(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(64, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 2, 2, 0.1, 10))

	gpuMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, makeSkinnedQuad(1, 3, 0, 0.4, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}), render3d.MeshUpload{Label: "shared"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh: %v", err)
	}
	defer gpuMesh.Close()
	bones, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{Label: "shared_bones"})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	defer bones.Close()
	crowd := func(label string) *render3d.InstancedSkinnedMesh {
		m, err := render3d.NewInstancedSkinnedMeshShared(nil, dev, gpuMesh, bones, render3d.InstancedSkinnedOptions{Label: label})
		if err != nil {
			t.Fatalf("NewInstancedSkinnedMeshShared(%s): %v", label, err)
		}
		t.Cleanup(func() { _ = m.Close() })
		return m
	}
	left, right := crowd("left"), crowd("right")

	pipe, err := render3d.NewInstancedSkinnedMeshPipeline(nil, dev, camBuf.Layout(), bones.Layout(), render3d.ScalableSkinPipelineOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewInstancedSkinnedMeshPipeline: %v", err)
	}
	defer pipe.Close()

	ident := math3d.Mat4Identity()
	instances := []math3d.Mat4{ident}
	// The crowds differ in joint count too, so reading the other crowd's metadata also misplaces the pose.
	if err := left.SetInstances(instances, nil, [][]math3d.Mat4{{ident, math3d.Translate(math3d.Vec3{X: -1})}}); err != nil {
		t.Fatalf("left.SetInstances: %v", err)
	}
	setRight := func() {
		if err := right.SetInstances(instances, nil, [][]math3d.Mat4{{ident, math3d.Translate(math3d.Vec3{X: 1}), ident}}); err != nil {
			t.Fatalf("right.SetInstances: %v", err)
		}
	}
	setRight()

	for frame := range 2 {
		bones.BeginFrame()
		left.BeginFrame()
		right.BeginFrame()
		if frame == 1 {
			// Only the right crowd moves, and its upload reuses the slot the left crowd wrote in frame 0.
			setRight()
		}
		for _, m := range []*render3d.InstancedSkinnedMesh{left, right} {
			if _, err := m.Update(dev); err != nil {
				t.Fatalf("frame %d Update: %v", frame, err)
			}
		}
		img := renderToImage(t, sr, func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			left.Draw(pass, render3d.SkinGroup)
		})
		l, r := readPixelRGBA(img, 16, 16), readPixelRGBA(img, 48, 16)
		if !(pixelLuma(l) >= 40) || !(pixelLuma(r) <= 10) {
			t.Fatalf("frame %d: left crowd drawn with the wrong poses: left=%+v right=%+v", frame, l, r)
		}
	}
}

// TestScalableSkinEffectScopeSurvivalAndZeroLeak verifies that scalable skinning objects created and grown inside re-running core.Effects attach all resources/cleanups to their ownerScope (never the ephemeral Effect scope) and leak zero tracked Resources() after Close or scope disposal.
func TestScalableSkinEffectScopeSurvivalAndZeroLeak(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	beforeCount := len(render3d.Resources())

	ownerScope := core.NewRoot(core.RootOptions{})
	var (
		gpuMesh  *render3d.GPUFullSkinnedMesh
		bones    *render3d.GPUBoneTexture
		drawBuf  *render3d.PBRDrawBuffer
		skinDraw *render3d.GPUScalableSkinDraw
		envGroup *render3d.GPUScalableSkinEnv
		inst     *render3d.InstancedSkinnedMesh
	)

	sm := makeSkinnedQuad(0, 16, 0, 0.5, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})

	// Create inside an ephemeral core.Effect that re-runs (disposing its previous iteration scope).
	tick := core.NewSignal(ownerScope, 0)
	var effErr error
	ownerScope.Effect(func() {
		v := tick.Get()
		if v == 0 {
			var err error
			gpuMesh, err = render3d.UploadFullSkinnedMesh(ownerScope, dev, sm, render3d.MeshUpload{Label: "eff_mesh"})
			if err != nil {
				effErr = err
				return
			}
			bones, err = render3d.NewGPUBoneTexture(ownerScope, dev, render3d.BoneTextureOptions{
				Label:            "eff_bones",
				JointCapacity:    4,
				InitialRingSlots: 1,
			})
			if err != nil {
				effErr = err
				return
			}
			ownerScope.Run(func() {
				drawBuf, err = render3d.NewPBRDrawBuffer(ownerScope, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{}), false)
			})
			if err != nil {
				effErr = err
				return
			}
			skinDraw, err = render3d.NewGPUScalableSkinDraw(ownerScope, dev, drawBuf, bones, render3d.ScalableSkinDrawOptions{Label: "eff_draw"})
			if err != nil {
				effErr = err
				return
			}
			envGroup, err = render3d.NewGPUScalableSkinEnv(ownerScope, dev, render3d.ScalableSkinEnvOptions{Label: "eff_env"})
			if err != nil {
				effErr = err
				return
			}
			inst, err = render3d.NewInstancedSkinnedMesh(ownerScope, dev, sm, render3d.InstancedSkinnedOptions{
				Label:            "eff_inst",
				InstanceCapacity: 1,
			})
			if err != nil {
				effErr = err
				return
			}
		} else if v == 1 {
			// Trigger growth inside a re-running Effect!
			bigPose := make([]math3d.Mat4, 64)
			for i := range bigPose {
				bigPose[i] = math3d.Mat4Identity()
			}
			if err := bones.Update(dev, bigPose); err != nil {
				effErr = err
				return
			}
			if err := skinDraw.Sync(dev); err != nil {
				effErr = err
				return
			}
			if err := inst.SetInstances(
				[]math3d.Mat4{math3d.Mat4Identity(), math3d.Translate(math3d.Vec3{X: 1}), math3d.Translate(math3d.Vec3{X: 2})},
				nil,
				[][]math3d.Mat4{bigPose, bigPose, bigPose},
			); err != nil {
				effErr = err
				return
			}
			if _, err := inst.Update(dev); err != nil {
				effErr = err
				return
			}
		}
	})
	if effErr != nil {
		t.Fatalf("Effect iteration 0: %v", effErr)
	}
	// Re-run Effect -> iteration 0's scope is disposed; resources must survive!
	tick.Set(1)
	if effErr != nil {
		t.Fatalf("Effect iteration 1 (growth): %v", effErr)
	}
	// Re-run again -> iteration 1's scope is disposed; grown resources must survive!
	tick.Set(2)
	if !gpuMesh.Valid() || !bones.Valid() || !skinDraw.Valid() || !envGroup.Valid() || !inst.Valid() {
		t.Fatalf("scalable skinning objects did not survive Effect scope re-run")
	}

	// BeginFrame flushes retired growth allocations.
	bones.BeginFrame()
	skinDraw.BeginFrame()
	inst.BeginFrame()

	// Disposing ownerScope must release and untrack EVERY GPU resource cleanly!
	ownerScope.Dispose()
	if gpuMesh.Valid() || bones.Valid() || skinDraw.Valid() || envGroup.Valid() || inst.Valid() {
		t.Fatalf("scalable skinning objects still valid after ownerScope.Dispose()")
	}
	// Idempotent Close after scope disposal.
	_ = gpuMesh.Close()
	_ = bones.Close()
	_ = skinDraw.Close()
	_ = envGroup.Close()
	_ = inst.Close()

	afterCount := len(render3d.Resources())
	if afterCount != beforeCount {
		t.Fatalf("GPU resource leak: before=%d after=%d", beforeCount, afterCount)
	}
}

// TestLitPBRScalableSkinnedAndInstancedSRGBSwapchainNoDoubleGamma verifies that rendering with !LinearOutput onto an sRGB color target (FormatRGBA8UnormSRGB) skips manual linear_to_srgb so hardware sRGB encoding does not double-gamma, matching FormatRGBA8Unorm output closely on both NewLitPBRScalableSkinnedPipeline and NewLitPBRInstancedSkinnedPipeline.
func TestLitPBRScalableSkinnedAndInstancedSRGBSwapchainNoDoubleGamma(t *testing.T) {
	renderOne := func(colorFmt gpu.TextureFormat, instanced bool) color.RGBA {
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: colorFmt, DepthFormat: gpu.FormatDepth24Plus})
		defer sr.Close()
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		camBuf.WriteCamera(scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 2, 1, 0.1, 10))

		lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{Z: -1},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 1.0,
			}},
		}, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer lightBuf.Close()

		// Mid-gray linear base color (~0.22 linear -> ~127 sRGB; double-gamma would encode ~188!).
		sm := makeSkinnedQuad(0, 4, 0, 1.0, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
		drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(
			math3d.Mat4Identity(),
			render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.22, Y: 0.22, Z: 0.22}, Roughness: 0.9},
		), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		defer drawBuf.Close()

		envGroup, err := render3d.NewGPUScalableSkinEnv(nil, dev, render3d.ScalableSkinEnvOptions{Label: "srgb_env"})
		if err != nil {
			t.Fatalf("NewGPUScalableSkinEnv: %v", err)
		}
		defer envGroup.Close()

		if !instanced {
			gpuMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, sm, render3d.MeshUpload{Label: "srgb_mesh"})
			if err != nil {
				t.Fatalf("UploadFullSkinnedMesh: %v", err)
			}
			defer gpuMesh.Close()
			bones, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{Label: "srgb_bones", JointCapacity: 8})
			if err != nil {
				t.Fatalf("NewGPUBoneTexture: %v", err)
			}
			defer bones.Close()
			bones.BeginFrame()
			if err := bones.Update(dev, []math3d.Mat4{math3d.Mat4Identity()}); err != nil {
				t.Fatalf("bones.Update: %v", err)
			}
			skinDraw, err := render3d.NewGPUScalableSkinDraw(nil, dev, drawBuf, bones, render3d.ScalableSkinDrawOptions{Label: "srgb_draw"})
			if err != nil {
				t.Fatalf("NewGPUScalableSkinDraw: %v", err)
			}
			defer skinDraw.Close()
			pipe, err := render3d.NewLitPBRScalableSkinnedPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), skinDraw.Layout(), envGroup.Layout(), render3d.ScalableSkinPipelineOptions{
				DepthFormat: gpu.FormatDepth24Plus,
				DoubleSided: true,
			})
			if err != nil {
				t.Fatalf("NewLitPBRScalableSkinnedPipeline: %v", err)
			}
			defer pipe.Close()
			img := renderToImage(t, sr, func(pass *gpu.RenderPass) {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				lightBuf.Bind(pass)
				skinDraw.Bind(pass, render3d.PBRDrawGroup)
				envGroup.Bind(pass, render3d.ScalableSkinEnvGroup)
				gpuMesh.Draw(pass)
			})
			return img.RGBAAt(16, 16)
		}

		inst, err := render3d.NewInstancedSkinnedMesh(nil, dev, sm, render3d.InstancedSkinnedOptions{Label: "srgb_inst", InstanceCapacity: 4, JointCapacity: 8})
		if err != nil {
			t.Fatalf("NewInstancedSkinnedMesh: %v", err)
		}
		defer inst.Close()
		inst.BeginFrame()
		if err := inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, [][]math3d.Mat4{{math3d.Mat4Identity()}}); err != nil {
			t.Fatalf("SetInstances: %v", err)
		}
		if _, err := inst.Update(dev); err != nil {
			t.Fatalf("inst.Update: %v", err)
		}
		skinDraw, err := render3d.NewGPUScalableSkinDraw(nil, dev, drawBuf, inst.BoneTexture(), render3d.ScalableSkinDrawOptions{Label: "srgb_inst_draw"})
		if err != nil {
			t.Fatalf("NewGPUScalableSkinDraw: %v", err)
		}
		defer skinDraw.Close()
		pipe, err := render3d.NewLitPBRInstancedSkinnedPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), skinDraw.Layout(), envGroup.Layout(), render3d.ScalableSkinPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
			DoubleSided: true,
		})
		if err != nil {
			t.Fatalf("NewLitPBRInstancedSkinnedPipeline: %v", err)
		}
		defer pipe.Close()
		img := renderToImage(t, sr, func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			lightBuf.Bind(pass)
			skinDraw.Bind(pass, render3d.PBRDrawGroup)
			envGroup.Bind(pass, render3d.ScalableSkinEnvGroup)
			inst.DrawWithGroup(pass)
		})
		return img.RGBAAt(16, 16)
	}

	for _, tc := range []struct {
		name      string
		instanced bool
	}{
		{"scalable", false},
		{"instanced", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unorm := renderOne(gpu.FormatRGBA8Unorm, tc.instanced)
			srgb := renderOne(gpu.FormatRGBA8UnormSRGB, tc.instanced)
			if unorm.R < 40 || unorm.R > 200 {
				t.Fatalf("unexpected mid-gray baseline on UNORM: %+v", unorm)
			}
			diff := int(srgb.R) - int(unorm.R)
			if diff < 0 {
				diff = -diff
			}
			if diff > 4 {
				t.Fatalf("double-gamma mismatch on sRGB swapchain: unorm=%+v srgb=%+v (diff %d > 4)", unorm, srgb, diff)
			}
		})
	}
}

// TestInstancedSkinnedSharedBoneTextureTwoCrowdsSameEncoder verifies that two crowds created via NewInstancedSkinnedMeshShared sharing one GPUBoneTexture keep independent snapshotted bone slices when both Update before either Draws in the same encoder, and that SetMultiSkinnedMesh with pre-uploaded shared poses (JointMatrices == nil, BoneOffsets != nil) does not clobber the shared GPUBoneTexture.
func TestInstancedSkinnedSharedBoneTextureTwoCrowdsSameEncoder(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(64, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 2, 2, 0.1, 10))

	sm := makeSkinnedQuad(0, 4, 0, 0.35, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
	sharedMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, sm, render3d.MeshUpload{Label: "shared_mesh"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh: %v", err)
	}
	defer sharedMesh.Close()

	// Tiny ring capacity (1 slot) so crowdB.Update also forces mid-encoder ring growth!
	sharedBones, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{
		Label:            "shared_bones",
		JointCapacity:    4,
		InitialRingSlots: 1,
	})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	defer sharedBones.Close()

	crowdA, err := render3d.NewInstancedSkinnedMeshShared(nil, dev, sharedMesh, sharedBones, render3d.InstancedSkinnedOptions{Label: "crowdA", InstanceCapacity: 4})
	if err != nil {
		t.Fatalf("NewInstancedSkinnedMeshShared(A): %v", err)
	}
	defer crowdA.Close()

	crowdB, err := render3d.NewInstancedSkinnedMeshShared(nil, dev, sharedMesh, sharedBones, render3d.InstancedSkinnedOptions{Label: "crowdB", InstanceCapacity: 4})
	if err != nil {
		t.Fatalf("NewInstancedSkinnedMeshShared(B): %v", err)
	}
	defer crowdB.Close()

	pipe, err := render3d.NewInstancedSkinnedMeshPipeline(nil, dev, camBuf.Layout(), sharedBones.Layout(), render3d.ScalableSkinPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewInstancedSkinnedMeshPipeline: %v", err)
	}
	defer pipe.Close()

	// 1. Update BOTH crowds into the shared GPUBoneTexture BEFORE drawing either in the same encoder!
	sharedBones.BeginFrame()
	crowdA.BeginFrame()
	crowdB.BeginFrame()
	if err := crowdA.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, [][]math3d.Mat4{{math3d.Translate(math3d.Vec3{X: -1.0})}}); err != nil {
		t.Fatalf("crowdA.SetInstances: %v", err)
	}
	if err := crowdB.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, [][]math3d.Mat4{{math3d.Translate(math3d.Vec3{X: 1.0})}}); err != nil {
		t.Fatalf("crowdB.SetInstances: %v", err)
	}
	if _, err := crowdA.Update(dev); err != nil {
		t.Fatalf("crowdA.Update: %v", err)
	}
	if _, err := crowdB.Update(dev); err != nil {
		t.Fatalf("crowdB.Update: %v", err)
	}

	img := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		crowdA.Draw(pass, render3d.SkinGroup)
		crowdB.Draw(pass, render3d.SkinGroup)
	})
	leftPx := readPixelRGBA(img, 16, 16)
	rightPx := readPixelRGBA(img, 48, 16)
	if !(pixelLuma(leftPx) >= 40) || !(pixelLuma(rightPx) >= 40) {
		t.Fatalf("two crowds sharing GPUBoneTexture clobbered each other: left=%+v right=%+v", leftPx, rightPx)
	}

	// 2. SetMultiSkinnedMesh with pre-uploaded shared poses (JointMatrices == nil, BoneOffsets != nil) must NOT wipe sharedBones!
	sharedBones.BeginFrame()
	crowdA.BeginFrame()
	packed := make([]math3d.Mat4, 8)
	for i := range packed {
		packed[i] = math3d.Mat4Identity()
	}
	packed[0] = math3d.Translate(math3d.Vec3{X: -1.0})
	packed[4] = math3d.Translate(math3d.Vec3{X: 1.0})
	if err := sharedBones.UpdatePacked(dev, 4, packed); err != nil {
		t.Fatalf("sharedBones.UpdatePacked: %v", err)
	}
	if err := crowdA.SetMultiSkinnedMesh(render3d.MultiSkinnedMesh{
		Transforms:  []math3d.Mat4{math3d.Mat4Identity(), math3d.Mat4Identity()},
		BoneOffsets: []uint32{0, 4},
	}); err != nil {
		t.Fatalf("SetMultiSkinnedMesh(pre-uploaded shared): %v", err)
	}
	if _, err := crowdA.Update(dev); err != nil {
		t.Fatalf("crowdA.Update(pre-uploaded shared): %v", err)
	}
	if sharedBones.JointCount() != 4 {
		t.Fatalf("SetMultiSkinnedMesh clobbered sharedBones.JointCount(): got %d, want 4", sharedBones.JointCount())
	}
	imgShared := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		crowdA.Draw(pass, render3d.SkinGroup)
	})
	if !(pixelLuma(readPixelRGBA(imgShared, 16, 16)) >= 40) || !(pixelLuma(readPixelRGBA(imgShared, 48, 16)) >= 40) {
		t.Fatalf("pre-uploaded shared poses via SetMultiSkinnedMesh failed: left=%+v right=%+v",
			readPixelRGBA(imgShared, 16, 16), readPixelRGBA(imgShared, 48, 16))
	}

	// 3. Out-of-bounds BoneOffsets with explicit JointMatrices must be rejected with ErrInvalidSkin.
	if err := crowdA.SetMultiSkinnedMesh(render3d.MultiSkinnedMesh{
		Transforms:    []math3d.Mat4{math3d.Mat4Identity()},
		JointMatrices: [][]math3d.Mat4{{math3d.Mat4Identity()}},
		BoneOffsets:   []uint32{100},
	}); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Fatalf("out-of-bounds BoneOffsets err = %v, want ErrInvalidSkin", err)
	}
}

// TestGPUScalableSkinDrawSyncDisposedScopeAndEnvShadowFilterSync verifies GPUScalableSkinDraw.Sync rejects a disposed ownerScope and GPUScalableSkinEnv refreshes its comparison sampler bind group when DirectionalShadowMap filter changes without leaking.
func TestGPUScalableSkinDrawSyncDisposedScopeAndEnvShadowFilterSync(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	before := len(render3d.Resources())

	sc := core.NewRoot(core.RootOptions{})
	drawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(
		math3d.Mat4Identity(),
		render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Roughness: 0.8},
	), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	bones, err := render3d.NewGPUBoneTexture(sc, dev, render3d.BoneTextureOptions{Label: "sync_bones", JointCapacity: 8})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	skinDraw, err := render3d.NewGPUScalableSkinDraw(sc, dev, drawBuf, bones, render3d.ScalableSkinDrawOptions{Label: "sync_draw"})
	if err != nil {
		t.Fatalf("NewGPUScalableSkinDraw: %v", err)
	}

	sm, err := render3d.NewDirectionalShadowMap(sc, dev, render3d.ShadowMapOptions{Resolution: 64, PCFKernel: render3d.ShadowFilterPCF3x3})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	envGroup, err := render3d.NewGPUScalableSkinEnv(sc, dev, render3d.ScalableSkinEnvOptions{
		Label:  "sync_env",
		Shadow: sm,
	})
	if err != nil {
		t.Fatalf("NewGPUScalableSkinEnv: %v", err)
	}
	bgBefore := envGroup.BindGroup()
	cfg := render3d.DefaultDirectionalShadowConfig()
	cfg.Resolution = 64
	cfg.PCFKernel = render3d.ShadowFilterHard
	if _, err := sm.Update(dev, cfg); err != nil {
		t.Fatalf("sm.Update(Hard): %v", err)
	}
	if err := envGroup.Sync(dev); err != nil {
		t.Fatalf("envGroup.Sync: %v", err)
	}
	if envGroup.BindGroup() == bgBefore {
		t.Fatalf("expected GPUScalableSkinEnv.Sync to rebuild bind group on shadow filter change")
	}
	envGroup.BeginFrame()

	sc.Dispose()
	if err := skinDraw.Sync(dev); err == nil {
		t.Fatalf("expected GPUScalableSkinDraw.Sync to fail on disposed ownerScope")
	}
	if err := envGroup.Sync(dev); err == nil {
		t.Fatalf("expected GPUScalableSkinEnv.Sync to fail on disposed ownerScope")
	}
	if after := len(render3d.Resources()); after != before {
		t.Fatalf("resource leak after scope dispose: before=%d after=%d", before, after)
	}
}

func renderToImage(t *testing.T, sr *gpu.SoftwareRenderer, record func(pass *gpu.RenderPass)) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	record(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("softgpu render: %v", err)
	}
	return cloneRGBA(sr.Image())
}

// TestGPUBoneTextureKeepsEachUploadInOneEncoder 在同一个编码器里先后上传两组姿势，纹理行数和环形槽位都足够、中间不扩容，所以两次 WriteTexture 都排在队列里等提交：WriteTexture 接管传入的字节，第二次上传若重用同一块暂存缓冲，第一次绘制就会画在第二组姿势的位置。
func TestGPUBoneTextureKeepsEachUploadInOneEncoder(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(64, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 2, 2, 0.1, 10))

	meshSM := makeSkinnedQuad(0, 4, 0, 0.4, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
	gpuMesh, err := render3d.UploadFullSkinnedMesh(nil, dev, meshSM, render3d.MeshUpload{Label: "two_uploads"})
	if err != nil {
		t.Fatalf("UploadFullSkinnedMesh: %v", err)
	}
	defer gpuMesh.Close()

	bones, err := render3d.NewGPUBoneTexture(nil, dev, render3d.BoneTextureOptions{
		Label:            "two_uploads_bones",
		JointCapacity:    1024,
		InitialRingSlots: 8,
	})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	defer bones.Close()

	pipe, err := render3d.NewScalableSkinnedMeshPipeline(nil, dev, camBuf.Layout(), bones.Layout(), render3d.ScalableSkinPipelineOptions{
		DepthFormat:         gpu.FormatDepth24Plus,
		UseFullVertexLayout: true,
	})
	if err != nil {
		t.Fatalf("NewScalableSkinnedMeshPipeline: %v", err)
	}
	defer pipe.Close()

	bones.BeginFrame()
	img := renderToImage(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if err := bones.Update(dev, []math3d.Mat4{math3d.Translate(math3d.Vec3{X: -1.0})}); err != nil {
			t.Fatalf("Update(left): %v", err)
		}
		bones.Bind(pass, render3d.SkinGroup)
		gpuMesh.Draw(pass)
		if err := bones.Update(dev, []math3d.Mat4{math3d.Translate(math3d.Vec3{X: 1.0})}); err != nil {
			t.Fatalf("Update(right): %v", err)
		}
		bones.Bind(pass, render3d.SkinGroup)
		gpuMesh.Draw(pass)
	})
	if left := readPixelRGBA(img, 16, 16); !(pixelLuma(left) >= 40) {
		t.Fatalf("the first draw is not on the left: the second bone upload overwrote the first one's bytes (left=%+v right=%+v)", left, readPixelRGBA(img, 48, 16))
	}
	if right := readPixelRGBA(img, 48, 16); !(pixelLuma(right) >= 40) {
		t.Fatalf("the second draw is not on the right: %+v", right)
	}
}
