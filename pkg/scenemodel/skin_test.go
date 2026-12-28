package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const skinnedW, skinnedH = 128, 128

// riggedSimpleDir holds the Khronos RiggedSimple sample: a green cylinder skinned to two bones, "Bone" and its child "Bone.001", with one clip that bends the upper bone.
const riggedSimpleDir = "../gltf/testdata/khronos/RiggedSimple/glTF"

// skinnedDoc is a floor, a shadow-casting sun, a camera and, when withModel is set, the RiggedSimple cylinder scaled to stand about 1.8 m tall on the floor.
func skinnedDoc(withModel bool) *sceneformat.SceneDoc {
	objects := []sceneformat.ObjectDoc{
		{ID: "sun", RotX: -0.9, RotY: 0.8, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true}},
		{ID: "floor", ScaleX: sceneformat.Float32(8), ScaleZ: sceneformat.Float32(8), Mesh: sceneformat.MeshPlane},
		{ID: "cam", Y: 1.3, PosZ: 3.6, RotX: -0.2, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(50), Current: true}},
	}
	if withModel {
		objects = append(objects, skinnedObject())
	}
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Skinned",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#203040"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.25),
		},
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}
}

// skinnedObject is the RiggedSimple cylinder standing on the floor.
func skinnedObject() sceneformat.ObjectDoc {
	s := sceneformat.Float32(0.2)
	return sceneformat.ObjectDoc{ID: "man", Y: 0.92, ScaleX: s, ScaleY: s, ScaleZ: s, Model: "RiggedSimple.gltf"}
}

// buildSkinned builds skinnedDoc(true) with the RiggedSimple sample.
func buildSkinned(t *testing.T) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(skinnedDoc(true), scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(riggedSimpleDir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// renderSkinned renders built from its active camera with the scene's shadow-casting sun.
func renderSkinned(t *testing.T, built *scenemodel.Built) *image.RGBA {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(skinnedW) / skinnedH)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	return renderSceneWithCamera(t, built, skinnedW, skinnedH, cam)
}

// joint returns the node Build made for the glTF node name of object id.
func joint(t *testing.T, built *scenemodel.Built, id, name string) *scene3d.Node {
	t.Helper()
	n := built.Objects[id].FindByName(name)
	if n == nil {
		t.Fatalf("object %q has no node %q", id, name)
	}
	return n
}

// bendElbow turns RiggedSimple's upper bone a third of a turn about its X axis.
func bendElbow(t *testing.T, built *scenemodel.Built) {
	t.Helper()
	n := joint(t, built, "man", "Bone.001")
	local := n.Local
	local.Rot = local.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 1.1))
	n.SetLocal(local)
}

// skinnedDrawable returns the drawable of object id's node name.
func skinnedDrawable(t *testing.T, built *scenemodel.Built, id, name string) *scenemodel.Drawable {
	t.Helper()
	d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](joint(t, built, id, name), scenemodel.AttachmentKey)
	if !ok {
		t.Fatalf("node %q of object %q draws nothing", name, id)
	}
	return d
}

// maxPixelDiff returns the largest channel difference between a and b and how many pixels differ by more than tol.
func maxPixelDiff(a, b *image.RGBA, tol int) (largest, over int) {
	for i := 0; i+3 < len(a.Pix); i += 4 {
		d := 0
		for k := range 3 {
			v := int(a.Pix[i+k]) - int(b.Pix[i+k])
			d = max(d, v, -v)
		}
		largest = max(largest, d)
		if d > tol {
			over++
		}
	}
	return largest, over
}

// TestBuildBindsSkinToJointNodes checks Build keeps RiggedSimple's skin: the cylinder's drawable names the joint nodes it made for "Bone" and "Bone.001" with their inverse bind matrices, and its part keeps one joint influence per vertex.
func TestBuildBindsSkinToJointNodes(t *testing.T) {
	built := buildSkinned(t)
	d := skinnedDrawable(t, built, "man", "Cylinder")
	if d.Skin == nil {
		t.Fatal("the cylinder's drawable has no Skin")
	}
	s := d.Skin
	if len(s.Joints) != 2 || s.Joints[0] != joint(t, built, "man", "Bone") || s.Joints[1] != joint(t, built, "man", "Bone.001") {
		t.Fatalf("Skin.Joints = %v, want the nodes of Bone and Bone.001", s.Joints)
	}
	if !slices.Equal(s.JointNodes, []int{3, 4}) || len(s.InverseBind) != 2 || s.InverseBind[1] == math3d.Mat4Identity() {
		t.Fatalf("JointNodes %v, %d inverse bind matrices", s.JointNodes, len(s.InverseBind))
	}
	if len(d.Parts) != 1 || d.Parts[0].Skin == nil || len(d.Parts[0].Skin.Joints) != len(d.Parts[0].Mesh.Positions) || len(d.Parts[0].Skin.Weights) != len(d.Parts[0].Mesh.Positions) {
		t.Fatal("the cylinder's part has no joint influence per vertex")
	}
	for _, other := range built.Drawables {
		if other != d && (other.Skin != nil || other.Parts[0].Skin != nil) {
			t.Fatalf("rigid drawable of %q has a skin", other.Object)
		}
	}
}

// TestModelNodeWithoutItsJointsDrawsRigid names only the skinned node, so its joints are not built: the skin is dropped and the mesh draws rigidly, as before skinning.
func TestModelNodeWithoutItsJointsDrawsRigid(t *testing.T) {
	doc := skinnedDoc(false)
	o := skinnedObject()
	o.ModelNode = "Cylinder"
	doc.Layers[0].Objects = append(doc.Layers[0].Objects, o)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(riggedSimpleDir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](built.Objects["man"], scenemodel.AttachmentKey)
	if !ok {
		t.Fatal("the object draws nothing")
	}
	if d.Skin != nil || d.Parts[0].Skin != nil {
		t.Fatal("a skin whose joints were not built was kept")
	}
	renderSkinned(t, built)
}

// TestSkinnedModelBindPose renders the skinned cylinder before any joint moves: it matches the same model drawn rigidly at its node, what the renderer drew before it skinned, and testdata/golden/skinned_bind.png.
func TestSkinnedModelBindPose(t *testing.T) {
	img := renderSkinned(t, buildSkinned(t))
	rigidBuilt := buildSkinned(t)
	for _, d := range rigidBuilt.Drawables {
		d.Skin = nil
		for i := range d.Parts {
			d.Parts[i].Skin = nil
		}
	}
	rigid := renderSkinned(t, rigidBuilt)
	if largest, over := maxPixelDiff(img, rigid, 3); over > 0 {
		t.Errorf("the bind pose differs from the rigid draw at %d pixels (largest channel difference %d)", over, largest)
	}
	assertReference(t, gametest.GoldenPath("", "skinned_bind"), img)
}

// TestRotatingAJointNodeDeformsTheSkin turns a joint node Build made and checks the cylinder bends with it (#3192).
func TestRotatingAJointNodeDeformsTheSkin(t *testing.T) {
	built := buildSkinned(t)
	bind := renderSkinned(t, built)
	bendElbow(t, built)
	posed := renderSkinned(t, built)
	if bytes.Equal(bind.Pix, posed.Pix) {
		t.Fatal("rotating joint node Bone.001 left the render in the bind pose")
	}
	assertReference(t, gametest.GoldenPath("", "skinned_joint"), posed)
}

// TestSkinnedShadowFollowsThePose draws only the cylinder's shadow (castShadow: only), so the image is the floor and the shadow: bending the joint moves the shadow.
func TestSkinnedShadowFollowsThePose(t *testing.T) {
	built := buildSkinned(t)
	skinnedDrawable(t, built, "man", "Cylinder").Shadow = render3d.ShadowOnly
	bind := renderSkinned(t, built)
	bendElbow(t, built)
	posed := renderSkinned(t, built)
	if _, over := maxPixelDiff(bind, posed, 8); over < 20 {
		t.Fatalf("bending the joint changed %d pixels of the shadow-only render, want the shadow to move", over)
	}
}

// TestSkinnedModelCullsByItsPose moves the root joint far out of the camera's view: the renderer culls the cylinder by where its joints put it, not by its bind pose box.
func TestSkinnedModelCullsByItsPose(t *testing.T) {
	built := buildSkinned(t)
	cam, _ := built.ActiveCamera(1)
	sr := gpu.NewSoftwareRendererFromConfig(skinnedW, skinnedH, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if stats.TotalItems != 2 || stats.VisibleItems != 2 {
		t.Fatalf("bind pose: %d of %d items visible, want the floor and the cylinder", stats.VisibleItems, stats.TotalItems)
	}
	bone := joint(t, built, "man", "Bone")
	local := bone.Local
	local.Pos = local.Pos.Add(math3d.Vec3{X: 500, Y: 500, Z: 500})
	bone.SetLocal(local)
	if stats, err = r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if stats.VisibleItems != 1 {
		t.Fatalf("with the skeleton moved out of view %d items are visible, want only the floor", stats.VisibleItems)
	}
}

// TestSkinApplyPoseFromClip samples RiggedSimple's clip at a fixed time with anim3d and applies the pose to the joint nodes, matching testdata/golden/skinned_clip.png.
func TestSkinApplyPoseFromClip(t *testing.T) {
	assets := scenemodel.NewAssets(os.DirFS(riggedSimpleDir))
	built, err := scenemodel.Build(skinnedDoc(true), scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	doc, err := assets.Model("RiggedSimple.gltf")
	if err != nil {
		t.Fatal(err)
	}
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	bind := renderSkinned(t, built)
	player.Seek(time.Second)
	skinnedDrawable(t, built, "man", "Cylinder").Skin.ApplyPose(player.Pose())
	posed := renderSkinned(t, built)
	if bytes.Equal(bind.Pix, posed.Pix) {
		t.Fatal("applying the clip's pose at 1s left the bind pose")
	}
	assertReference(t, gametest.GoldenPath("", "skinned_clip"), posed)
}

// TestSkinnedObjectAddedAtRunTime adds the cylinder to a running renderer with BuildObject and Renderer.Add, bends it, and gets the same image as the scene built with it.
func TestSkinnedObjectAddedAtRunTime(t *testing.T) {
	built, err := scenemodel.Build(skinnedDoc(false), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, _ := built.ActiveCamera(float32(skinnedW) / skinnedH)
	sr := gpu.NewSoftwareRendererFromConfig(skinnedW, skinnedH, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "skin-add"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	o := skinnedObject()
	added, err := scenemodel.BuildObject(&o, built.Layers["world"], scenemodel.NewAssets(os.DirFS(riggedSimpleDir)))
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	h, err := r.Add(added)
	if err != nil || !h.Ready() {
		t.Fatalf("Add: %v (ready %v)", err, h.Ready())
	}
	bendElbow(t, added)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	assertReference(t, gametest.GoldenPath("", "skinned_joint"), img)
}

// renderSkinnedView renders built through an nsgotest app with opts, as a game's view does.
func renderSkinnedView(t *testing.T, built *scenemodel.Built, opts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	cam, _ := built.ActiveCamera(float32(skinnedW) / skinnedH)
	var r *scenemodel.Renderer
	all := append([]nsgotest.Option{nsgotest.Size(skinnedW, skinnedH), nsgotest.ManualFrames()}, opts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "skin-view",
			Style:       core.Style{Width: core.Pt(skinnedW), Height: core.Pt(skinnedH)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				if r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{Label: "skin-view", DepthFormat: gpu.FormatDepth24Plus}); err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if r == nil {
					return
				}
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				r.RecordShadows(frame)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				r.DrawSky(pass)
				r.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, all...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:skin-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

// TestSkinnedModelPosesWithoutGPUCompute renders the bent cylinder on the WebGL 2 / GLES 3 profile (nsgotest.NoGPUCompute), which kiln's headless software GPU matches: it bends and matches the full profile.
func TestSkinnedModelPosesWithoutGPUCompute(t *testing.T) {
	bindBuilt := buildSkinned(t)
	bind := renderSkinnedView(t, bindBuilt, nsgotest.NoGPUCompute())
	built := buildSkinned(t)
	bendElbow(t, built)
	full := renderSkinnedView(t, built)
	noCompute := renderSkinnedView(t, built, nsgotest.NoGPUCompute())
	if bytes.Equal(bind.Pix, noCompute.Pix) {
		t.Fatal("without GPU compute the bent cylinder renders in its bind pose")
	}
	if largest, over := maxPixelDiff(full, noCompute, 3); over > 0 {
		t.Fatalf("full and NoGPUCompute profiles differ at %d pixels (largest %d)", over, largest)
	}
}

// riggedSimpleEdited returns the RiggedSimple sample with edit applied to its decoded glTF JSON.
func riggedSimpleEdited(t *testing.T, edit func(doc map[string]any)) fstest.MapFS {
	t.Helper()
	gltfJSON, err := os.ReadFile(filepath.Join(riggedSimpleDir, "RiggedSimple.gltf"))
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(filepath.Join(riggedSimpleDir, "RiggedSimple0.bin"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(gltfJSON, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	if gltfJSON, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"RiggedSimple.gltf": {Data: gltfJSON}, "RiggedSimple0.bin": {Data: bin}}
}

// TestFlatShadedSkinnedModelKeepsInfluencesPerCorner drops RiggedSimple's normals, so the cylinder is flat-shaded with a vertex per triangle corner: every corner keeps the position, joints and weights of the vertex it came from.
func TestFlatShadedSkinnedModelKeepsInfluencesPerCorner(t *testing.T) {
	fsys := riggedSimpleEdited(t, func(doc map[string]any) {
		prim := doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)
		delete(prim["attributes"].(map[string]any), "NORMAL")
	})
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.Build(skinnedDoc(true), scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	src, err := assets.Model("RiggedSimple.gltf")
	if err != nil {
		t.Fatal(err)
	}
	prim := &src.Meshes[0].Primitives[0]
	d := skinnedDrawable(t, built, "man", "Cylinder")
	p := d.Parts[0]
	if d.Skin == nil || p.Skin == nil || len(p.Mesh.Positions) != len(prim.Indices) || len(p.Skin.Joints) != len(prim.Indices) {
		t.Fatalf("%d mesh vertices with a skin of %d entries, want one per corner of %d", len(p.Mesh.Positions), len(p.Skin.Joints), len(prim.Indices))
	}
	for v, i := range prim.Indices {
		if p.Mesh.Positions[v] != prim.Positions[i] || p.Skin.Joints[v] != prim.Joints0[i] || p.Skin.Weights[v] != render3d.NormalizeSkinWeights(prim.Weights0[i]) {
			t.Fatalf("corner %d does not match its source vertex %d", v, i)
		}
	}
	bendElbow(t, built)
	renderSkinned(t, built)
}

// TestModelNodeJointKeepsTheObjectInPlace moves the cylinder under its root joint "Bone" and names that joint as modelNode: Build makes the joint a child of the object's node, so applying a clip's pose moves the skeleton and not the object.
func TestModelNodeJointKeepsTheObjectInPlace(t *testing.T) {
	fsys := riggedSimpleEdited(t, func(doc map[string]any) {
		nodes := doc["nodes"].([]any)
		nodes[1].(map[string]any)["children"] = []any{3}
		nodes[3].(map[string]any)["children"] = []any{4, 2}
	})
	assets := scenemodel.NewAssets(fsys)
	doc := skinnedDoc(false)
	o := skinnedObject()
	o.ModelNode = "Bone"
	doc.Layers[0].Objects = append(doc.Layers[0].Objects, o)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	obj := built.Objects["man"]
	placed := obj.Local
	bone := joint(t, built, "man", "Bone")
	if bone == obj || bone.Parent() != obj {
		t.Fatal("the joint named by modelNode is not a child of the object's node")
	}
	d := skinnedDrawable(t, built, "man", "Cylinder")
	if d.Skin == nil || d.Skin.Joints[0] != bone {
		t.Fatal("the cylinder is not skinned to the Bone child node")
	}
	model, err := assets.Model("RiggedSimple.gltf")
	if err != nil {
		t.Fatal(err)
	}
	player, err := anim3d.NewPlayer(model)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.Seek(time.Second)
	d.Skin.ApplyPose(player.Pose())
	if obj.Local != placed {
		t.Fatalf("ApplyPose moved the object's node from %+v to %+v", placed, obj.Local)
	}
	renderSkinned(t, built)
}
