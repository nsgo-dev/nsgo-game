package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func gltfNodeNamed(t *testing.T, doc *gltf.Document, name string) int {
	t.Helper()
	for i := range doc.Nodes {
		if doc.Nodes[i].Name == name {
			return i
		}
	}
	t.Fatalf("exported GLB has no node %q", name)
	return -1
}

// TestExportGLBSkinnedCharacterWithClipsAndCamera is #3693's acceptance: one ExportGLB call on a scene with a glTF-skinned, normal-mapped character, a cutscene clip and a clip on a skin joint writes a GLB that, loaded back, has the skin, the normal map, the scene camera and both clips; the joint clip moves the joint, the cutscene clip moves the character, and Build reads the skin and the map back.
func TestExportGLBSkinnedCharacterWithClipsAndCamera(t *testing.T) {
	built := buildSkinned(t)
	d := skinnedDrawable(t, built, "man", "Cylinder")
	for i := range d.Parts {
		d.Parts[i].Material.NormalTexture = &scenemodel.Texture{Name: "flat_normal", Image: solidNRGBA(4, 4, color.NRGBA{R: 128, G: 128, B: 255, A: 255})}
		d.Parts[i].Material.NormalScale = 1
	}

	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: man
    clips:
      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0.92, 0]}
`))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	walk, err := cutscene.SampleGLTFAnimation(player, built, 10)
	if err != nil {
		t.Fatalf("SampleGLTFAnimation: %v", err)
	}
	walk.Name = "walk"

	elbow := joint(t, built, "man", "Bone.001")
	rest := elbow.Local.Rot
	bend := scenemodel.GLBAnimation{
		Name:  "bend",
		Times: []float32{0, 0.5, 1},
		Channels: []scenemodel.GLBChannel{{
			Node: elbow,
			Path: scenemodel.GLBPathRotation,
			Rotations: []math3d.Quat{
				rest,
				rest.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.6)),
				rest.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 1.2)),
			},
		}},
	}

	opts := scenemodel.ExportOptions{Cameras: true, Animations: []scenemodel.GLBAnimation{walk, bend}}
	var report scenemodel.ExportReport
	opts.Report = &report
	data := exportBytes(t, built, opts)
	opts.Report = nil
	if again := exportBytes(t, built, opts); !bytes.Equal(data, again) {
		t.Fatal("ExportGLB with cameras and animations is not deterministic")
	}
	if report.Skins != 1 || report.Animations != 2 || report.Cameras != 1 {
		t.Fatalf("report skins/animations/cameras = %d/%d/%d, want 1/2/1", report.Skins, report.Animations, report.Cameras)
	}
	for _, s := range report.Skipped {
		if s.Kind == "camera" {
			t.Fatalf("camera reported as skipped with ExportOptions.Cameras: %+v", s)
		}
	}

	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Skins) != 1 || len(doc.Animations) != 2 || len(doc.Cameras) != 1 {
		t.Fatalf("loaded skins/animations/cameras = %d/%d/%d, want 1/2/1", len(doc.Skins), len(doc.Animations), len(doc.Cameras))
	}
	if cam := doc.Nodes[gltfNodeNamed(t, doc, "cam")]; cam.Camera != 0 {
		t.Fatalf("node cam camera = %d, want 0", cam.Camera)
	}
	normalMapped := false
	for _, m := range doc.Materials {
		if m.NormalTexture != nil {
			normalMapped = true
		}
	}
	if !normalMapped {
		t.Fatal("exported GLB lost the character's normal map")
	}

	elbowIdx := gltfNodeNamed(t, doc, "Bone.001")
	manIdx := gltfNodeNamed(t, doc, "man")
	worldAt := func(anim int, tm float32, node int) math3d.Mat4 {
		fresh, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		fresh.Animations[anim].Apply(fresh, tm)
		if err := fresh.ComputeWorldMatrices(); err != nil {
			t.Fatalf("ComputeWorldMatrices: %v", err)
		}
		return fresh.Nodes[node].WorldMatrix
	}
	bendIdx, walkIdx := 1, 0
	if doc.Animations[0].Name == "bend" {
		bendIdx, walkIdx = 0, 1
	}
	if worldAt(bendIdx, 0, elbowIdx).ApproxEqual(worldAt(bendIdx, 1, elbowIdx), 1e-3) {
		t.Fatal("the joint clip does not move the skin joint")
	}
	for _, ch := range doc.Animations[bendIdx].Channels {
		if ch.TargetNode != elbowIdx {
			t.Fatalf("joint clip targets node %d, want Bone.001 (%d)", ch.TargetNode, elbowIdx)
		}
	}
	p0, p1 := worldAt(walkIdx, 0, manIdx), worldAt(walkIdx, 1, manIdx)
	if math.Abs(float64(p1[12]-p0[12])) < 0.5 {
		t.Fatalf("the cutscene clip moves man along X by %v, want about 1", p1[12]-p0[12])
	}

	rtDoc := skinnedDoc(false)
	rtDoc.Layers[0].Objects = []sceneformat.ObjectDoc{{ID: "exported", Model: "exported.glb"}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"exported.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	skinned, mapped := false, false
	for _, dr := range rt.Drawables {
		if dr.Skin != nil {
			skinned = true
			for _, p := range dr.Parts {
				if p.Material.NormalTexture != nil {
					mapped = true
				}
			}
		}
	}
	if !skinned || !mapped {
		t.Fatalf("rebuilt export: skinned=%v normal-mapped=%v, want both", skinned, mapped)
	}
}

// TestExportGLBDefaultOmitsCamerasAndAnimations checks that without the new options ExportGLB writes no cameras or animations and still reports the camera as skipped.
func TestExportGLBDefaultOmitsCamerasAndAnimations(t *testing.T) {
	built := buildSkinned(t)
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	raw := parseExportedGLBJSON(t, data)
	for _, key := range []string{"cameras", "animations"} {
		if _, ok := raw[key]; ok {
			t.Fatalf("default export writes %q", key)
		}
	}
	skipped := false
	for _, s := range report.Skipped {
		if s.Kind == "camera" && s.Target == "cam" {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("default export does not report the camera as skipped: %+v", report.Skipped)
	}
}

// TestExportGLBUnlitAndTransmissionRoundTrip writes an unlit and a transmissive material and reads them back through gltf.Load and Build.
func TestExportGLBUnlitAndTransmissionRoundTrip(t *testing.T) {
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	root := scene3d.NewNode("root")
	unlitNode, glassNode := scene3d.NewNode("unlit"), scene3d.NewNode("glass")
	_ = root.AddChild(unlitNode)
	_ = root.AddChild(glassNode)
	transTex := &scenemodel.Texture{Name: "trans", Image: solidNRGBA(2, 2, color.NRGBA{R: 200, G: 200, B: 200, A: 255})}
	built := &scenemodel.Built{
		Objects: map[string]*scene3d.Node{"unlit": unlitNode, "glass": glassNode},
		Drawables: []*scenemodel.Drawable{
			{Node: unlitNode, Object: "unlit", Parts: []scenemodel.Part{{Mesh: tri, MeshID: 1, MaterialID: 1, Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0.2, Y: 0.8, Z: 0.3, W: 1}, Roughness: 1, Unlit: true,
			}}}},
			{Node: glassNode, Object: "glass", Parts: []scenemodel.Part{{Mesh: tri, MeshID: 1, MaterialID: 2, Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 0.1, Transmission: 0.6, TransmissionTexture: transTex,
			}}}},
		},
	}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Materials) != 2 {
		t.Fatalf("materials = %d, want 2", len(doc.Materials))
	}
	if !doc.Materials[0].Unlit {
		t.Fatal("unlit material lost KHR_materials_unlit")
	}
	tr := doc.Materials[1].Transmission
	if tr == nil || math.Abs(float64(tr.Factor-0.6)) > 1e-6 || tr.Texture == nil {
		t.Fatalf("transmission = %+v, want factor 0.6 with a texture", tr)
	}
	raw := parseExportedGLBJSON(t, data)
	used := raw["extensionsUsed"].([]any)
	var names []string
	for _, u := range used {
		names = append(names, u.(string))
	}
	if got := strings.Join(names, ","); got != "KHR_materials_transmission,KHR_materials_unlit" {
		t.Fatalf("extensionsUsed = %s", got)
	}

	sc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "rt", Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(sc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var unlit, transmissive bool
	for _, dr := range rt.Drawables {
		for _, p := range dr.Parts {
			unlit = unlit || p.Material.Unlit
			transmissive = transmissive || (p.Material.Transmission > 0.59 && p.Material.TransmissionTexture != nil)
		}
	}
	if !unlit || !transmissive {
		t.Fatalf("rebuilt: unlit=%v transmissive=%v, want both", unlit, transmissive)
	}
}

// TestExportGLBAnimationErrors covers the refused animation inputs.
func TestExportGLBAnimationErrors(t *testing.T) {
	built := buildSkinned(t)
	elbow := joint(t, built, "man", "Bone.001")
	rot := scenemodel.GLBChannel{Node: elbow, Path: scenemodel.GLBPathRotation, Rotations: []math3d.Quat{elbow.Local.Rot}}
	for name, opts := range map[string]scenemodel.ExportOptions{
		"flatten":        {Flatten: true, Animations: []scenemodel.GLBAnimation{{Times: []float32{0}, Channels: []scenemodel.GLBChannel{rot}}}},
		"unknown name":   {Animations: []scenemodel.GLBAnimation{{Times: []float32{0}, Channels: []scenemodel.GLBChannel{{NodeName: "nobody", Path: scenemodel.GLBPathScale, Scales: []math3d.Vec3{{X: 1, Y: 1, Z: 1}}}}}}},
		"no times":       {Animations: []scenemodel.GLBAnimation{{Channels: []scenemodel.GLBChannel{rot}}}},
		"count mismatch": {Animations: []scenemodel.GLBAnimation{{Times: []float32{0, 1}, Channels: []scenemodel.GLBChannel{rot}}}},
		"duplicate":      {Animations: []scenemodel.GLBAnimation{{Times: []float32{0}, Channels: []scenemodel.GLBChannel{rot, rot}}}},
	} {
		if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, opts); err == nil {
			t.Errorf("%s: ExportGLB accepted the animation", name)
		}
	}
}
