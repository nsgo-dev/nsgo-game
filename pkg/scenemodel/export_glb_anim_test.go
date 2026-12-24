package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// skinnedCharacterFS is the RiggedSimple sample plus a material file with a normal map that replaces the cylinder's glTF material.
func skinnedCharacterFS(t *testing.T) fstest.MapFS {
	t.Helper()
	fsys := fstest.MapFS{
		"textures/skin_normal.png": {Data: encodeSolidPNG(t, 4, 4, color.NRGBA{R: 128, G: 140, B: 250, A: 255})},
		"materials/skin.material.yaml": {Data: []byte(`type: material
version: 1
name: Skin
baseColor: "#40c060"
roughness: 0.6
normalMap:
  texture: textures/skin_normal.png
  scale: 0.8
`)},
	}
	entries, err := os.ReadDir(riggedSimpleDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(riggedSimpleDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		fsys[e.Name()] = &fstest.MapFile{Data: data}
	}
	return fsys
}

// sampleElbowClip plays a cutscene that turns RiggedSimple's upper bone a third of a turn over 2 s and samples it at 10 fps. It returns the clip and the bone's local transform at 1 s.
func sampleElbowClip(t *testing.T, built *scenemodel.Built) (scenemodel.GLBAnimation, math3d.Transform) {
	t.Helper()
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: elbow
    clips:
      - {start: 0s, duration: 2s, action: move3d, toRot: [60, 0, 0]}
`))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	elbow := joint(t, built, "man", "Bone.001")
	player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		CutscenePath: "cutscenes/elbow.cutscene.yaml",
		Scene3D: &cutscene.Scene3DTarget{
			Built: built,
			Node: func(id string) *scene3d.Node {
				if id == "elbow" {
					return elbow
				}
				return built.Objects[id]
			},
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	player.Seek(time.Second)
	atOneSecond := elbow.Local
	player.Reset()
	anim, err := cutscene.SampleGLTFAnimation(player, built, 10)
	if err != nil {
		t.Fatalf("SampleGLTFAnimation: %v", err)
	}
	return anim, atOneSecond
}

// TestExportGLBSkinnedMappedCharacterWithClip exports a glTF-skinned, normal-mapped character, its camera and a cutscene clip that bends its elbow in one ExportGLB call, loads the GLB back, builds it, and plays the clip on the rebuilt skin.
func TestExportGLBSkinnedMappedCharacterWithClip(t *testing.T) {
	doc := skinnedDoc(true)
	for i := range doc.Layers[0].Objects {
		if doc.Layers[0].Objects[i].ID == "man" {
			doc.Layers[0].Objects[i].Material = "materials/skin.material.yaml"
		}
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(skinnedCharacterFS(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	elbow := joint(t, built, "man", "Bone.001")
	rest := elbow.Local
	anim, want := sampleElbowClip(t, built)
	if elbow.Local != rest {
		t.Fatal("SampleGLTFAnimation did not restore the elbow")
	}
	if len(anim.Channels) == 0 {
		t.Fatal("sampled clip has no channels")
	}
	for _, ch := range anim.Channels {
		if ch.Node != elbow {
			t.Fatalf("sampled clip animates %q, want only the elbow joint", ch.Node.Name)
		}
	}

	var report scenemodel.ExportReport
	opts := scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}, Cameras: true, Report: &report}
	data := exportBytes(t, built, opts)
	opts.Report = nil
	if again := exportBytes(t, built, opts); !bytes.Equal(data, again) {
		t.Fatal("ExportGLB with animations and cameras is not deterministic")
	}
	if report.Skins != 1 || report.Animations != 1 || report.Cameras != 1 {
		t.Fatalf("report = %+v, want 1 skin, 1 animation and 1 camera", report)
	}
	for _, s := range report.Skipped {
		if s.Kind == "camera" || s.Kind == "animation_channel" {
			t.Fatalf("unexpected skipped entry %+v", s)
		}
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Skins) != 1 {
		t.Fatalf("skins = %d, want 1", len(loaded.Skins))
	}
	var meshNode *gltf.Node
	for i := range loaded.Nodes {
		if loaded.Nodes[i].Skin >= 0 {
			meshNode = &loaded.Nodes[i]
		}
	}
	if meshNode == nil {
		t.Fatal("no node carries the skin")
	}
	skinMat := loaded.Materials[loaded.Meshes[meshNode.Mesh].Primitives[0].Material]
	if skinMat.NormalTexture == nil || !(math.Abs(float64(skinMat.NormalTexture.Scale-0.8)) <= 1e-6) {
		t.Fatalf("skinned material normal map = %+v, want one with scale 0.8", skinMat.NormalTexture)
	}
	if len(loaded.Animations) != 1 || loaded.Animations[0].Name != "elbow" {
		t.Fatalf("animations = %+v, want one named elbow", loaded.Animations)
	}
	for _, ch := range loaded.Animations[0].Channels {
		if name := loaded.Nodes[ch.TargetNode].Name; name != "Bone.001" {
			t.Fatalf("channel targets %q, want Bone.001", name)
		}
		if !slices.Contains(loaded.Skins[0].Joints, ch.TargetNode) {
			t.Fatalf("channel target %d is not a joint of the skin %v", ch.TargetNode, loaded.Skins[0].Joints)
		}
	}
	if len(loaded.Cameras) != 1 || loaded.Cameras[0].Name != "cam" || loaded.Cameras[0].Type != gltf.CameraPerspective {
		t.Fatalf("cameras = %+v, want the perspective camera cam", loaded.Cameras)
	}
	if !(math.Abs(float64(loaded.Cameras[0].YFOV-math3d.DegToRad(50))) <= 1e-6) {
		t.Fatalf("camera yfov = %v, want 50 degrees", loaded.Cameras[0].YFOV)
	}

	// Build the exported asset in a new scene and play its clip on the rebuilt skin.
	rtDoc := skinnedDoc(false)
	rtDoc.Layers[0].Objects = []sceneformat.ObjectDoc{{ID: "exported", Model: "exported.glb"}}
	rtAssets := scenemodel.NewAssets(fstest.MapFS{"exported.glb": {Data: data}})
	rtBuilt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), rtAssets)
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	d := skinnedDrawable(t, rtBuilt, "exported", "Cylinder")
	if d.Skin == nil || len(d.Skin.Joints) != 2 {
		t.Fatalf("rebuilt cylinder skin = %+v, want two joints", d.Skin)
	}
	if d.Parts[0].Material.NormalTexture == nil {
		t.Fatal("rebuilt cylinder lost its normal map")
	}
	rtElbow := joint(t, rtBuilt, "exported", "Bone.001")
	assertExportTransformNear(t, "rebuilt elbow rest", rtElbow.Local, rest, 1e-5)

	model, err := rtAssets.Model("exported.glb")
	if err != nil {
		t.Fatal(err)
	}
	player, err := anim3d.NewPlayer(model)
	if err != nil {
		t.Fatalf("anim3d.NewPlayer: %v", err)
	}
	if err := player.PlayByName("elbow"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	player.Seek(time.Second)
	d.Skin.ApplyPose(player.Pose())
	assertExportTransformNear(t, "rebuilt elbow at 1s", rtElbow.Local, want, 1e-4)
	if !(math.Abs(float64(rtElbow.Local.Rot.Dot(rest.Rot))) <= 0.999) {
		t.Fatalf("the clip left the elbow at rest (%v)", rtElbow.Local.Rot)
	}
}

// TestExportGLBUnlitTransmissionAndRoughnessRoundTrip exports unlit, transmissive and standalone-roughness materials, and checks the glTF extensions and that Build reads the same materials back.
func TestExportGLBUnlitTransmissionAndRoughnessRoundTrip(t *testing.T) {
	built, err := scenemodel.Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world"}}}, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	solid := func(c color.NRGBA) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for y := range 2 {
			for x := range 2 {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	mats := map[string]scenemodel.Material{
		"unlit": {BaseColor: white, Roughness: 1, Unlit: true, Emissive: math3d.Vec3{X: 2}},
		"glass": {BaseColor: white, Roughness: 0.1, Transmission: 0.7, TransmissionTexture: &scenemodel.Texture{Name: "trans", Image: solid(color.NRGBA{R: 200, A: 255})}},
		"rough": {BaseColor: white, Metallic: 0.25, Roughness: 0.9, RoughnessTexture: &scenemodel.Texture{Name: "rough", Image: solid(color.NRGBA{R: 77, G: 10, B: 20, A: 255})}},
	}
	for i, name := range []string{"unlit", "glass", "rough"} {
		n := scene3d.NewNode(name)
		n.SetPosition(math3d.Vec3{X: float32(2 * i)})
		_ = built.Layers["world"].AddChild(n)
		built.Objects[name] = n
		built.Drawables = append(built.Drawables, &scenemodel.Drawable{
			Node:   n,
			Object: name,
			Parts:  []scenemodel.Part{{Mesh: tri, MeshID: uint32(300 + i), MaterialID: uint32(300 + i), Material: mats[name]}},
		})
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{})) {
		t.Fatal("ExportGLB is not deterministic")
	}
	if len(report.Skipped) != 0 {
		t.Fatalf("skipped = %+v, want none", report.Skipped)
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, ext := range []string{"KHR_materials_unlit", "KHR_materials_transmission", "KHR_materials_emissive_strength"} {
		if !slices.Contains(loaded.ExtensionsUsed, ext) {
			t.Fatalf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, ext)
		}
	}
	if len(loaded.Materials) != 3 {
		t.Fatalf("materials = %d, want 3", len(loaded.Materials))
	}
	if !loaded.Materials[0].Unlit || loaded.Materials[1].Unlit {
		t.Fatal("only the first material should be unlit")
	}
	tr := loaded.Materials[1].Transmission
	if tr == nil || !(math.Abs(float64(tr.Factor-0.7)) <= 1e-6) || tr.Texture == nil {
		t.Fatalf("glass transmission = %+v, want factor 0.7 with a texture", tr)
	}
	mr := loaded.Materials[2].MetallicRoughnessTexture
	if mr == nil {
		t.Fatal("standalone roughness map was not exported")
	}
	img, err := loaded.DecodeImage(loaded.Textures[mr.TextureIndex].Source)
	if err != nil {
		t.Fatal(err)
	}
	if got := color.NRGBAModel.Convert(img.At(1, 1)).(color.NRGBA); got != (color.NRGBA{R: 255, G: 77, B: 255, A: 255}) {
		t.Fatalf("composed metallic-roughness pixel = %+v, want roughness 77 in green", got)
	}

	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	got := map[string]scenemodel.Material{}
	for _, d := range rt.Drawables {
		got[d.Node.Name] = d.Parts[0].Material
	}
	if !got["unlit"].Unlit {
		t.Fatal("rebuilt unlit material is lit")
	}
	if g := got["glass"]; !(math.Abs(float64(g.Transmission-0.7)) <= 1e-6) || g.TransmissionTexture == nil {
		t.Fatalf("rebuilt glass transmission = %v (texture %v)", g.Transmission, g.TransmissionTexture != nil)
	}
	if r := got["rough"]; r.MetallicRoughnessTexture == nil || !(math.Abs(float64(r.Metallic-0.25)) <= 1e-6) || !(math.Abs(float64(r.Roughness-0.9)) <= 1e-6) {
		t.Fatalf("rebuilt rough material = metallic %v roughness %v map %v", r.Metallic, r.Roughness, r.MetallicRoughnessTexture != nil)
	}
}

// TestExportGLBCameras checks that ExportOptions.Cameras writes perspective and orthographic scene cameras on their nodes, in hierarchical and flattened exports, and that they stay skipped without it.
func TestExportGLBCameras(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
      - id: rig
        x: 3
        rotY: 0.5
        children:
          - id: persp
            "y": 2
            camera: {projection: perspective, fov: 40, near: 0.5, far: 200}
      - id: top
        "y": 10
        rotX: -1.5707964
        camera: {projection: orthographic, orthoHeight: 8}
      - id: hidden_cam
        visible: false
        camera: {projection: perspective}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	var report scenemodel.ExportReport
	plain := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if loaded, err := gltf.Load(plain, nil); err != nil || len(loaded.Cameras) != 0 {
		t.Fatalf("without Cameras: cameras %v, err %v", loaded, err)
	}
	if n := countSkipped(report, "camera"); n != 2 {
		t.Fatalf("without Cameras: %d skipped cameras, want 2", n)
	}

	for _, flatten := range []bool{false, true} {
		data := exportBytes(t, built, scenemodel.ExportOptions{Cameras: true, Flatten: flatten, Report: &report})
		if report.Cameras != 2 || countSkipped(report, "camera") != 0 {
			t.Fatalf("flatten=%v: report %+v, want 2 cameras and none skipped", flatten, report)
		}
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		if err := loaded.ComputeWorldMatrices(); err != nil {
			t.Fatal(err)
		}
		cams := map[string]*gltf.Node{}
		for i := range loaded.Nodes {
			if loaded.Nodes[i].Camera >= 0 {
				cams[loaded.Nodes[i].Name] = &loaded.Nodes[i]
			}
		}
		if len(cams) != 2 || cams["persp"] == nil || cams["top"] == nil {
			t.Fatalf("flatten=%v: camera nodes %v, want persp and top", flatten, cams)
		}
		p := loaded.Cameras[cams["persp"].Camera]
		if p.Type != gltf.CameraPerspective || !(math.Abs(float64(p.YFOV-math3d.DegToRad(40))) <= 1e-6) || p.ZNear != 0.5 || p.ZFar != 200 {
			t.Fatalf("flatten=%v: persp camera = %+v", flatten, p)
		}
		o := loaded.Cameras[cams["top"].Camera]
		if o.Type != gltf.CameraOrthographic || o.YMag != 4 || o.XMag != 4 {
			t.Fatalf("flatten=%v: top camera = %+v", flatten, o)
		}
		wantWorld := built.Objects["persp"].WorldMatrix()
		if !cams["persp"].WorldMatrix.ApproxEqual(wantWorld, 1e-5) {
			t.Fatalf("flatten=%v: persp world = %v, want %v", flatten, cams["persp"].WorldMatrix, wantWorld)
		}
	}
}

func countSkipped(r scenemodel.ExportReport, kind string) int {
	n := 0
	for _, s := range r.Skipped {
		if s.Kind == kind {
			n++
		}
	}
	return n
}

// TestExportGLBAnimationTargetsAndErrors covers a clip's camera node and NodeName channels, a channel on a hidden node, an animated node that draws nothing, and invalid clips.
func TestExportGLBAnimationTargetsAndErrors(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
      - id: pivot
        x: 2
      - id: ghost
        visible: false
        mesh: sphere
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	times := []float32{0, 0.5, 1}
	moves := []math3d.Vec3{{}, {Y: 1}, {Y: 2}}
	turns := []math3d.Quat{math3d.QuatIdentity(), math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 1), math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 2)}
	clip := scenemodel.GLBAnimation{
		Name:  "clip",
		Times: times,
		Channels: []scenemodel.GLBChannel{
			{NodeName: "box", Path: scenemodel.GLBPathTranslation, Translations: moves},
			{Node: built.Objects["pivot"], Path: scenemodel.GLBPathRotation, Rotations: turns},
			{Node: built.Objects["ghost"], Path: scenemodel.GLBPathScale, Scales: moves},
			{NodeName: "cutscene_camera", Path: scenemodel.GLBPathTranslation, Translations: moves},
		},
		CameraNode: &scenemodel.GLBCameraNode{Translation: math3d.Vec3{Z: 5}, Rotation: math3d.QuatIdentity(), Projection: scene3d.Projection{Kind: scene3d.ProjectionPerspective, FOVY: 1, Aspect: 1.5}},
	}
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{clip}, Report: &report})
	if n := countSkipped(report, "animation_channel"); n != 1 {
		t.Fatalf("skipped animation channels = %d, want 1 (the hidden ghost): %+v", n, report.Skipped)
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Animations) != 1 || len(loaded.Animations[0].Channels) != 3 {
		t.Fatalf("animations = %+v, want one with 3 channels", loaded.Animations)
	}
	var targets []string
	for _, ch := range loaded.Animations[0].Channels {
		targets = append(targets, loaded.Nodes[ch.TargetNode].Name+"."+string(ch.Path))
		if len(ch.Times) != 3 || ch.Times[2] != 1 {
			t.Fatalf("channel times = %v, want %v", ch.Times, times)
		}
	}
	if want := []string{"box.translation", "pivot.rotation", "cutscene_camera.translation"}; !slices.Equal(targets, want) {
		t.Fatalf("channel targets = %v, want %v", targets, want)
	}
	if len(loaded.Cameras) != 1 || loaded.Cameras[0].Name != "cutscene_camera" || loaded.Cameras[0].AspectRatio != 1.5 {
		t.Fatalf("cameras = %+v, want the cutscene camera", loaded.Cameras)
	}
	loaded.Animations[0].Apply(loaded, 1)
	for _, n := range loaded.Nodes {
		if n.Name == "pivot" {
			assertExportQuatNear(t, "pivot at 1s", n.Rotation, turns[2], 1e-6)
		}
	}

	errCases := []struct {
		name string
		opts scenemodel.ExportOptions
		want string
	}{
		{"flatten", scenemodel.ExportOptions{Flatten: true, Animations: []scenemodel.GLBAnimation{clip}}, "cannot be combined with Flatten"},
		{"unknown name", scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{Times: times, Channels: []scenemodel.GLBChannel{{NodeName: "nope", Path: scenemodel.GLBPathTranslation, Translations: moves}}}}}, `unknown node "nope"`},
		{"count", scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{Times: times, Channels: []scenemodel.GLBChannel{{NodeName: "box", Path: scenemodel.GLBPathTranslation, Translations: moves[:2]}}}}}, "translation count 2 != 3 times"},
		{"times", scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{Times: []float32{0, 1, 1}, Channels: clip.Channels[:1]}}}, "strictly increasing"},
		{"duplicate", scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{Times: times, Channels: []scenemodel.GLBChannel{clip.Channels[0], clip.Channels[0]}}}}, "duplicate channel"},
	}
	for _, tc := range errCases {
		err := scenemodel.ExportGLB(built, &bytes.Buffer{}, tc.opts)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}
