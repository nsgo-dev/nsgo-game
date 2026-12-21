package scenemodel_test

import (
	"bytes"
	"image"
	"image/png"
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

// normalMappedQuadDoc is a 1.2 m quad facing +Z with UVs running U along +X, shaded with a normal map that tilts every normal toward +U and +V. When skinned is set, the quad is bound wholly to one joint at the origin, with an identity inverse bind, whose rotation and scale are rot and scale; otherwise the quad's own node carries them. Both pose the same geometry, so a skinned part whose tangents follow its joint shades like the rigid one.
func normalMappedQuadDoc(t *testing.T, skinned bool, rot math3d.Quat, scale math3d.Vec3) *gltf.Document {
	t.Helper()
	var normalPNG bytes.Buffer
	if err := png.Encode(&normalPNG, tiltedNormalMap(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.7})); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	prim := gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Material:   0,
		Positions:  []math3d.Vec3{{X: -0.6, Y: -0.6}, {X: 0.6, Y: -0.6}, {X: 0.6, Y: 0.6}, {X: -0.6, Y: 0.6}},
		Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		TexCoords0: []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:    []uint32{0, 1, 2, 0, 2, 3},
	}
	quad := gltf.Node{Name: "Quad", Mesh: 0, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	doc := &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0}}},
		Buffers:     []gltf.Buffer{{ByteLength: normalPNG.Len(), Data: normalPNG.Bytes()}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteLength: normalPNG.Len()}},
		Images:      []gltf.Image{{MimeType: "image/png", BufferView: 0}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:            "Tilted",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			RoughnessFactor: 1,
			DoubleSided:     true,
			NormalTexture:   &gltf.TextureRef{TextureIndex: 0, Scale: 1},
		}},
	}
	if !skinned {
		quad.Rotation, quad.Scale = rot, scale
		doc.Nodes = []gltf.Node{quad}
	} else {
		prim.Joints0 = [][4]uint16{{}, {}, {}, {}}
		prim.Weights0 = []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}}
		quad.Skin = 0
		doc.Nodes = []gltf.Node{quad, {Name: "Joint", Mesh: -1, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: scale, Rotation: rot}}
		doc.Scenes[0].Roots = []int{0, 1}
		doc.Skins = []gltf.Skin{{Joints: []int{1}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}}}
	}
	doc.Meshes = []gltf.Mesh{{Name: "Quad", Primitives: []gltf.Primitive{prim}}}
	return doc
}

// renderNormalMappedQuad renders doc's quad head on, lit from the upper right, and returns the frame.
func renderNormalMappedQuad(t *testing.T, doc *gltf.Document) *image.RGBA {
	t.Helper()
	built, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "quad", Model: "quad.glb"}}}},
	}, scene3d.NewNode("root"), mapModels{"quad.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "skin-tangents", DepthFormat: gpu.FormatDepth24Plus})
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
		Label:            "skin-tangents-pass",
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

// TestSkinnedNormalMapFollowsTheJoint poses a normal-mapped quad with its joint, by a quarter turn about its facing axis and by a tilt about an oblique axis, and checks it shades like the same quad posed rigidly: the skinned tangent frame turns with the joint instead of lighting the normal map with the bind pose's frame. TestSkinTangentsFollowTheJoints covers a mirroring joint, which a node-space skin draws with reversed winding, so a rigid mirror is no reference for it here.
func TestSkinnedNormalMapFollowsTheJoint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rot   math3d.Quat
		scale math3d.Vec3
	}{
		{"quarter turn", math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math3d.DegToRad(90)), math3d.Vec3One()},
		{"oblique tilt", math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 1, Z: 1}.Norm(), math3d.DegToRad(40)), math3d.Vec3One()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rigid := renderNormalMappedQuad(t, normalMappedQuadDoc(t, false, tc.rot, tc.scale))
			skinned := renderNormalMappedQuad(t, normalMappedQuadDoc(t, true, tc.rot, tc.scale))
			b := rigid.Bounds()
			if c := rigid.RGBAAt(b.Dx()/2, b.Dy()/2); c.R == 0 && c.G == 0 && c.B == 0 {
				t.Fatal("the rigid quad does not cover the frame's centre")
			}
			// Edge pixels may round differently between CPU-skinned vertices and the model matrix, so allow a few; a stale tangent frame changes every lit pixel of the quad.
			if largest, over := maxPixelDiff(rigid, skinned, 3); over > len(rigid.Pix)/4/200 {
				t.Fatalf("skinned quad shades unlike the rigid one: %d pixels differ by more than 3 (largest %d)", over, largest)
			}
		})
	}
}
