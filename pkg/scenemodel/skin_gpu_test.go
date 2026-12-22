package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func build256JointSkinnedScene(t *testing.T) (*scenemodel.Built, *scene3d.Node, *scenemodel.Drawable, *scene3d.Camera) {
	t.Helper()
	root := scene3d.NewNode("root")
	const jointCount = 256
	const activeJoint = 255

	joints := make([]*scene3d.Node, jointCount)
	ibms := make([]math3d.Mat4, jointCount)
	for i := range jointCount {
		jn := scene3d.NewNode("joint")
		root.AddChild(jn)
		joints[i] = jn
		ibms[i] = math3d.Mat4Identity()
	}

	// Skinned quad weighted to joint 255 (> 128!) with tangents and red linear vertex colors.
	const half = float32(0.8)
	quadMesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: -half, Z: 0},
			{X: half, Y: -half, Z: 0},
			{X: half, Y: half, Z: 0},
			{X: -half, Y: half, Z: 0},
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
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	vColors := []math3d.Vec4{
		{X: 1.0, Y: 0.25, Z: 0.25, W: 1.0},
		{X: 1.0, Y: 0.25, Z: 0.25, W: 1.0},
		{X: 1.0, Y: 0.25, Z: 0.25, W: 1.0},
		{X: 1.0, Y: 0.25, Z: 0.25, W: 1.0},
	}
	partSkin := &scenemodel.PartSkin{
		Joints: [][4]uint16{
			{activeJoint, 0, 0, 0},
			{activeJoint, 0, 0, 0},
			{activeJoint, 0, 0, 0},
			{activeJoint, 0, 0, 0},
		},
		Weights: []math3d.Vec4{
			{X: 1}, {X: 1}, {X: 1}, {X: 1},
		},
	}

	// Tilted tangent-space normal map so skinned tangent rotation measurably shifts lighting.
	nImg := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			nImg.SetNRGBA(x, y, color.NRGBA{R: 225, G: 128, B: 185, A: 255})
		}
	}
	normalTex := &scenemodel.Texture{Image: nImg}

	charNode := scene3d.NewNode("char")
	root.AddChild(charNode)
	charDraw := &scenemodel.Drawable{
		Object: "char256",
		Node:   charNode,
		Shadow: render3d.ShadowOn,
		Skin: &scenemodel.Skin{
			Name:        "rig256",
			Joints:      joints,
			InverseBind: ibms,
		},
		Parts: []scenemodel.Part{{
			Mesh:         quadMesh,
			VertexColors: vColors,
			Skin:         partSkin,
			Material: scenemodel.Material{
				BaseColor:     math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				Roughness:     0.8,
				Metallic:      0,
				DoubleSided:   true,
				NormalTexture: normalTex,
				NormalScale:   1.0,
			},
		}},
	}

	// Backdrop wall behind the character to receive directional shadow cast by the GPU-skinned quad!
	wallNode := scene3d.NewNode("wall")
	wallNode.SetPosition(math3d.Vec3{Z: -1.5})
	root.AddChild(wallNode)
	const wh = float32(3.0)
	wallDraw := &scenemodel.Drawable{
		Object: "wall",
		Node:   wallNode,
		Shadow: render3d.ShadowOff,
		Parts: []scenemodel.Part{{
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{
					{X: -wh, Y: -wh, Z: 0},
					{X: wh, Y: -wh, Z: 0},
					{X: wh, Y: wh, Z: 0},
					{X: -wh, Y: wh, Z: 0},
				},
				Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
				UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
				Indices: []uint32{0, 1, 2, 0, 2, 3},
			},
			Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0.85, Y: 0.85, Z: 0.85, W: 1},
				Roughness: 0.9,
			},
		}},
	}

	// Sky IBL + distance fog + directional shadow-casting sun.
	hdrCube, err := render3d.NewHDRCubemap(2)
	if err != nil {
		t.Fatalf("NewHDRCubemap: %v", err)
	}
	for face := range 6 {
		for i := range hdrCube.Faces[face] {
			hdrCube.Faces[face][i] = [3]float32{0.05, 0.25, 0.05}
		}
	}
	var sh render3d.IrradianceSH
	sh.Coeff[0] = [3]float32{0.04, 0.18, 0.04}

	sunNode := scene3d.NewNode("sun")
	root.AddChild(sunNode)
	sunLight := &scenemodel.Light{
		Object: "sun",
		Node:   sunNode,
		Doc: sceneformat.LightDoc{
			Kind:      sceneformat.LightDirectional,
			Intensity: sceneformat.Float32(3.0),
			Shadows:   true,
		},
	}

	built := &scenemodel.Built{
		Nodes3D: sceneformat.Nodes3D{
			Layers:  map[string]*scene3d.Node{"default": root},
			Objects: map[string]*scene3d.Node{"char256": charNode, "wall": wallNode, "sun": sunNode},
		},
		Drawables: []*scenemodel.Drawable{charDraw, wallDraw},
		Lights:    []*scenemodel.Light{sunLight},
		Environment: scenemodel.Environment{
			Present:       true,
			IBLIntensity:  1.0,
			IBLIrradiance: sh,
			IBLPrefilter:  hdrCube,
			SkyCubemap:    hdrCube,
			HasFog:        true,
			ToneMap:       render3d.ToneMapOptions{Exposure: 1.0},
			Fog: render3d.Fog{
				Mode:       render3d.FogLinear,
				Color:      math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.7},
				Start:      2.0,
				End:        10.0,
				MaxOpacity: 0.45,
			},
		},
	}

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4.5, 1, 0.1, 20)
	return built, joints[activeJoint], charDraw, cam
}

func renderGPUSkinFrame(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera) *image.RGBA {
	t.Helper()
	b := sr.Image().Bounds()
	r.SetViewport(float32(b.Dx()), float32(b.Dy()))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("softgpu scenemodel render: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

// TestRendererGPUSkinning256JointsFullParityZeroVertexReuploads proves scenemodel.Renderer defaults to GPU bone-texture skinning for >128-joint skeletons with shadows, IBL, fog, normal-map tangents, and vertex colors at 0 per-frame full vertex-buffer re-uploads while keeping PosedMesh CPU readback and CPU fallback intact.
func TestRendererGPUSkinning256JointsFullParityZeroVertexReuploads(t *testing.T) {
	built, bone255, charDraw, cam := build256JointSkinnedScene(t)

	srGPU := gpu.NewSoftwareRendererWithConfig(64, 64, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1)
	defer srGPU.Close()
	rGPU, err := scenemodel.NewRenderer(nil, srGPU.Device(), built, scenemodel.RendererOptions{
		ShadowResolution: 128,
	})
	if err != nil {
		t.Fatalf("NewRenderer(GPU): %v", err)
	}
	defer rGPU.Close()

	// Frame 1: rest pose (quad centered at X=0).
	imgRest := renderGPUSkinFrame(t, srGPU, rGPU, cam)
	if got := rGPU.SkinVertexUploadCount(); got != 0 {
		t.Fatalf("Frame 1 SkinVertexUploadCount = %d, want 0 (zero per-frame full vertex-buffer re-uploads)", got)
	}
	if got := rGPU.SkinBoneUploadCount(); got == 0 {
		t.Fatalf("Frame 1 SkinBoneUploadCount = 0, want >= 1")
	}

	// Frame 2: translate + rotate joint 255 to X=+1.0 and 180° around Z (flips tilted normal-map tangent!).
	bone255.SetPosition(math3d.Vec3{X: 1.0, Y: 0, Z: 0})
	bone255.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi))
	imgPosed := renderGPUSkinFrame(t, srGPU, rGPU, cam)
	if got := rGPU.SkinVertexUploadCount(); got != 0 {
		t.Fatalf("Frame 2 SkinVertexUploadCount = %d, want 0", got)
	}
	if got := rGPU.SkinBoneUploadCount(); got < 2 {
		t.Fatalf("Frame 2 SkinBoneUploadCount = %d, want >= 2", got)
	}

	// Frame 3: unchanged pose should upload neither vertices nor bones.
	bonesBefore := rGPU.SkinBoneUploadCount()
	_ = renderGPUSkinFrame(t, srGPU, rGPU, cam)
	if rGPU.SkinVertexUploadCount() != 0 {
		t.Fatalf("Frame 3 SkinVertexUploadCount = %d, want 0", rGPU.SkinVertexUploadCount())
	}
	if rGPU.SkinBoneUploadCount() != bonesBefore {
		t.Fatalf("Frame 3 unchanged pose uploaded bones (%d -> %d)", bonesBefore, rGPU.SkinBoneUploadCount())
	}

	// Confirm the quad visibly moved from center (32, 32) to the right side (~46, 32) and differs from rest pose.
	diffCount := 0
	for y := range 64 {
		for x := range 64 {
			a, b := imgRest.RGBAAt(x, y), imgPosed.RGBAAt(x, y)
			if a != b {
				diffCount++
			}
		}
	}
	if diffCount < 100 {
		t.Fatalf("expected 256-joint GPU pose change to visibly move character & shadow, only %d pixels changed (rest(32,32)=%+v posed(32,32)=%+v posed(46,32)=%+v rest(16,32)=%+v)",
			diffCount, imgRest.RGBAAt(32, 32), imgPosed.RGBAAt(32, 32), imgPosed.RGBAAt(46, 32), imgRest.RGBAAt(16, 32))
	}

	// Confirm PosedMesh CPU readback still returns the exact posed coordinates for joint 255!
	posedCPU, _ := charDraw.PosedMesh(0)
	if len(posedCPU.Positions) != 4 {
		t.Fatalf("PosedMesh positions = %d, want 4", len(posedCPU.Positions))
	}
	// Vertex 0 (-0.8, -0.8, 0) rotated 180° around Z and translated (+1, 0, 0) -> (+1.8, +0.8, 0).
	wantV0 := math3d.Vec3{X: 1.8, Y: 0.8, Z: 0}
	if !posedCPU.Positions[0].ApproxEqual(wantV0, 1e-4) {
		t.Fatalf("PosedMesh[0] = %v, want %v", posedCPU.Positions[0], wantV0)
	}

	// Compare GPU-skinned posed frame against explicit CPU fallback (DisableGPUSkinning: true).
	srCPU := gpu.NewSoftwareRendererWithConfig(64, 64, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1)
	defer srCPU.Close()
	rCPU, err := scenemodel.NewRenderer(nil, srCPU.Device(), built, scenemodel.RendererOptions{
		ShadowResolution:   128,
		DisableGPUSkinning: true,
	})
	if err != nil {
		t.Fatalf("NewRenderer(CPU fallback): %v", err)
	}
	defer rCPU.Close()
	imgCPU := renderGPUSkinFrame(t, srCPU, rCPU, cam)
	if rCPU.SkinVertexUploadCount() == 0 {
		t.Fatalf("DisableGPUSkinning fallback reported 0 vertex uploads")
	}

	// Sample interior of posed quad at (46, 32) and shadowed/unshadowed backdrop wall pixels: GPU and CPU fallback must closely agree.
	for _, pt := range [][2]int{{46, 32}, {16, 32}, {32, 8}} {
		gp := imgPosed.RGBAAt(pt[0], pt[1])
		cp := imgCPU.RGBAAt(pt[0], pt[1])
		for _, d := range []int{int(gp.R) - int(cp.R), int(gp.G) - int(cp.G), int(gp.B) - int(cp.B)} {
			if d < 0 {
				d = -d
			}
			if d > 8 {
				t.Fatalf("pixel (%d,%d) GPU=%+v vs CPU fallback=%+v (diff %d > 8)", pt[0], pt[1], gp, cp, d)
			}
		}
	}
}

// TestRendererGPUSkinningDynamicAddRemoveAndCloseZeroLeak verifies dynamic Add/Remove sweeps GPU skin resources cleanly and Close leaves zero leaked resources.
func TestRendererGPUSkinningDynamicAddRemoveAndCloseZeroLeak(t *testing.T) {
	baseRoot := scene3d.NewNode("base")
	baseBuilt := &scenemodel.Built{Nodes3D: sceneformat.Nodes3D{Layers: map[string]*scene3d.Node{"default": baseRoot}}}
	dynBuilt, bone255, _, cam := build256JointSkinnedScene(t)

	sr := gpu.NewSoftwareRendererWithConfig(32, 32, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1)
	defer sr.Close()

	beforeCount := len(render3d.Resources())

	r, err := scenemodel.NewRenderer(nil, sr.Device(), baseBuilt, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	h, err := r.Add(dynBuilt)
	if err != nil {
		t.Fatalf("Add(dynBuilt): %v", err)
	}
	_ = renderGPUSkinFrame(t, sr, r, cam)
	if r.SkinVertexUploadCount() != 0 || r.SkinBoneUploadCount() == 0 {
		t.Fatalf("unexpected counts after Add: vertex=%d bone=%d", r.SkinVertexUploadCount(), r.SkinBoneUploadCount())
	}

	bone255.SetPosition(math3d.Vec3{X: 0.5})
	_ = renderGPUSkinFrame(t, sr, r, cam)

	r.Remove(h)
	_ = renderGPUSkinFrame(t, sr, r, cam)

	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if after := len(render3d.Resources()); after != beforeCount {
		t.Fatalf("resource leak after dynamic Add/Remove/Close: before=%d after=%d", beforeCount, after)
	}
}
