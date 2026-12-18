package scenemodel_test

import (
	"image"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// mirrorQuadDoc is an asymmetric quad facing +Z, so a mirror image is told apart from the original, lit by its single- or double-sided material. With skinned set, the quad is bound wholly to one joint at the origin, with an identity inverse bind, scaled by scale; otherwise the quad's own node is scaled by it. Both place the same geometry.
func mirrorQuadDoc(skinned, doubleSided bool, scale math3d.Vec3) *gltf.Document {
	prim := gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Material:  0,
		Positions: []math3d.Vec3{{X: -0.3, Y: -0.6}, {X: 0.7, Y: -0.6}, {X: 0.7, Y: 0.6}, {X: -0.3, Y: 0.6}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	quad := gltf.Node{Name: "Quad", Mesh: 0, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Materials: []gltf.Material{{
			Name:            "Mirror",
			BaseColorFactor: math3d.Vec4{X: 0.9, Y: 0.6, Z: 0.3, W: 1},
			RoughnessFactor: 1,
			DoubleSided:     doubleSided,
		}},
	}
	if !skinned {
		quad.Scale = scale
		doc.Nodes = []gltf.Node{quad}
	} else {
		prim.Joints0 = [][4]uint16{{}, {}, {}, {}}
		prim.Weights0 = []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}}
		quad.Skin = 0
		doc.Nodes = []gltf.Node{quad, {Name: "Joint", Mesh: -1, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: scale, Rotation: math3d.QuatIdentity()}}
		doc.Scenes[0].Roots = []int{0, 1}
		doc.Skins = []gltf.Skin{{Joints: []int{1}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}}}
	}
	doc.Meshes = []gltf.Mesh{{Name: "Quad", Primitives: []gltf.Primitive{prim}}}
	return doc
}

// renderMirrorQuad renders doc's model as an object scaled by objectScaleX on X, head on and lit from the upper right, and returns the frame.
func renderMirrorQuad(t *testing.T, doc *gltf.Document, objectScaleX float32) *image.RGBA {
	t.Helper()
	built, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "quad", Model: "quad.glb", ScaleX: sceneformat.Float32(objectScaleX)}}}},
	}, scene3d.NewNode("root"), mapModels{"quad.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "skin-mirror", DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -1, Y: -0.4, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "skin-mirror-pass",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	return &image.RGBA{Pix: slices.Clone(img.Pix), Stride: img.Stride, Rect: img.Rect}
}

// litPixels counts the pixels of img that are not the black background.
func litPixels(img *image.RGBA) int {
	n := 0
	for i := 0; i+3 < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 || img.Pix[i+1] != 0 || img.Pix[i+2] != 0 {
			n++
		}
	}
	return n
}

// TestMirroringJointDrawsLikeAMirroredNode poses a glTF quad with a joint that mirrors it across X and checks it draws like the same quad mirrored by its node's scale: front faces stay front faces, so a single-sided quad is not culled and a double-sided one is lit from the side the viewer sees. A joint mirror under an object that is itself mirrored cancels out, as it does for the rigid quad.
func TestMirroringJointDrawsLikeAMirroredNode(t *testing.T) {
	mirror := math3d.Vec3{X: -1, Y: 1, Z: 1}
	for _, tc := range []struct {
		name         string
		doubleSided  bool
		objectScaleX float32
	}{
		{"single-sided", false, 1},
		{"double-sided", true, 1},
		{"single-sided under a mirrored object", false, -1},
		{"double-sided under a mirrored object", true, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rigid := renderMirrorQuad(t, mirrorQuadDoc(false, tc.doubleSided, mirror), tc.objectScaleX)
			skinned := renderMirrorQuad(t, mirrorQuadDoc(true, tc.doubleSided, mirror), tc.objectScaleX)
			if n := litPixels(rigid); n < len(rigid.Pix)/4/10 {
				t.Fatalf("the rigid mirrored quad lights only %d pixels", n)
			}
			// Edge pixels may round differently between CPU-skinned vertices and the model matrix, so allow a few.
			if largest, over := maxPixelDiff(rigid, skinned, 3); over > len(rigid.Pix)/4/200 {
				t.Fatalf("skinned mirrored quad draws unlike the rigid one: %d pixels differ by more than 3 (largest %d, rigid lights %d, skinned %d)", over, largest, litPixels(rigid), litPixels(skinned))
			}
		})
	}
}

// TestMirroringJointCastsLikeAMirroredNode stands the single-sided quad of mirrorQuadDoc, mirrored by its joint, over a floor under a shadow-casting sun in front of it and checks the frame matches the quad mirrored by its node's scale: the shadow passes draw the skinned caster with the same winding as its main draw, so the quad casts its shadow instead of being culled from the shadow map.
func TestMirroringJointCastsLikeAMirroredNode(t *testing.T) {
	render := func(skinned bool) *image.RGBA {
		built, err := scenemodel.Build(&sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "skin-mirror-shadow",
			Environment: &sceneformat.EnvironmentDoc{
				AmbientColor:     "#ffffff",
				AmbientIntensity: sceneformat.Float32(0.2),
			},
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -0.6, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true}},
				{ID: "floor", ScaleX: sceneformat.Float32(6), ScaleZ: sceneformat.Float32(6), Mesh: sceneformat.MeshPlane},
				{ID: "quad", Y: 0.7, Model: "quad.glb"},
			}}},
		}, scene3d.NewNode("root"), mapModels{"quad.glb": mirrorQuadDoc(skinned, false, math3d.Vec3{X: -1, Y: 1, Z: 1})})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.6, Z: 3.2}, math3d.DegToRad(50), 1, 0.1, 30)
		cam.LookAt(math3d.Vec3{Y: 0.3, Z: -0.6}, math3d.Vec3Up())
		return renderSceneWithCamera(t, built, 64, 64, cam)
	}
	rigid, skinned := render(false), render(true)
	if largest, over := maxPixelDiff(rigid, skinned, 3); over > len(rigid.Pix)/4/200 {
		t.Fatalf("skinned mirrored quad and its shadow draw unlike the rigid one: %d pixels differ by more than 3 (largest %d)", over, largest)
	}
}
