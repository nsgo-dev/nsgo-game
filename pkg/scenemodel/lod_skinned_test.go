package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// skinnedLODGLTF returns a .gltf model whose skinned node "Body", a 4 by 4 quad in the XY plane weighted fully to joint J0, has a coarser sibling "Body_LOD1", one triangle over the same area skinned through a second skin listing the joints in the other order, so its joint indices only match Body's after remapping, and a rigid sibling "Body_LOD2", a smaller triangle with no skin.
func skinnedLODGLTF(t *testing.T) []byte {
	t.Helper()
	return skinnedLODGLTFWithSkin(t, []int{1, 0}, 1)
}

// skinnedLODGLTFWithSkin is skinnedLODGLTF with the glTF joint nodes of Body_LOD1's skin and the index among them its vertices are weighted to.
func skinnedLODGLTFWithSkin(t *testing.T, lodJoints []int, lodJoint byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	var views, accessors []any
	add := func(data []byte, componentType, count int, typ string, minMax ...[]float32) int {
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": buf.Len(), "byteLength": len(data)})
		buf.Write(data)
		acc := map[string]any{"bufferView": len(views) - 1, "componentType": componentType, "count": count, "type": typ}
		if len(minMax) == 2 {
			acc["min"], acc["max"] = minMax[0], minMax[1]
		}
		accessors = append(accessors, acc)
		return len(accessors) - 1
	}
	floats := func(vs ...float32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		return b
	}
	prim := func(pos []float32, indices []uint16, joint byte) map[string]any {
		n := len(pos) / 3
		minV, maxV := []float32{pos[0], pos[1], pos[2]}, []float32{pos[0], pos[1], pos[2]}
		var nrm []float32
		for i := range n {
			for k := range 3 {
				minV[k], maxV[k] = min(minV[k], pos[3*i+k]), max(maxV[k], pos[3*i+k])
			}
			nrm = append(nrm, 0, 0, 1)
		}
		attrs := map[string]any{
			"POSITION": add(floats(pos...), 5126, n, "VEC3", minV, maxV),
			"NORMAL":   add(floats(nrm...), 5126, n, "VEC3"),
		}
		if joint != 255 {
			var jb []byte
			var wb []float32
			for range n {
				jb = append(jb, joint, 0, 0, 0)
				wb = append(wb, 1, 0, 0, 0)
			}
			attrs["JOINTS_0"] = add(jb, 5121, n, "VEC4")
			attrs["WEIGHTS_0"] = add(floats(wb...), 5126, n, "VEC4")
		}
		var ib []byte
		for _, i := range indices {
			ib = binary.LittleEndian.AppendUint16(ib, i)
		}
		return map[string]any{"attributes": attrs, "indices": add(ib, 5123, len(indices), "SCALAR")}
	}
	meshes := []any{
		map[string]any{"name": "Body", "primitives": []any{prim([]float32{-2, -2, 0, 2, -2, 0, 2, 2, 0, -2, 2, 0}, []uint16{0, 1, 2, 0, 2, 3}, 0)}},
		// Skin 1 lists J1 before J0 in skinnedLODGLTF, so joint index 1 is J0.
		map[string]any{"name": "Body_LOD1", "primitives": []any{prim([]float32{-2, -2, 0, 2, -2, 0, 0, 2, 0}, []uint16{0, 1, 2}, lodJoint)}},
		map[string]any{"name": "Body_LOD2", "primitives": []any{prim([]float32{-1, -1, 0, 1, -1, 0, 0, 1, 0}, []uint16{0, 1, 2}, 255)}},
	}
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"meshes":      meshes,
		"nodes": []any{
			map[string]any{"name": "J0"},
			map[string]any{"name": "J1"},
			map[string]any{"name": "Body", "mesh": 0, "skin": 0},
			map[string]any{"name": "Body_LOD1", "mesh": 1, "skin": 1},
			map[string]any{"name": "Body_LOD2", "mesh": 2},
		},
		"skins":  []any{map[string]any{"joints": []int{0, 1}}, map[string]any{"joints": lodJoints}},
		"scenes": []any{map[string]any{"nodes": []int{0, 1, 2, 3, 4}}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// skinnedLODBody returns the one drawable of built that draws Body.
func skinnedLODBody(t *testing.T, built *scenemodel.Built) *scenemodel.Drawable {
	t.Helper()
	var body *scenemodel.Drawable
	for _, d := range built.Drawables {
		if len(d.Parts) > 0 {
			if body != nil {
				t.Fatalf("drawables %q and %q, want only Body drawn", body.Node.Name, d.Node.Name)
			}
			body = d
		}
	}
	if body == nil || body.Skin == nil || len(body.Parts) != 1 {
		t.Fatal("no skinned Body drawable with one part")
	}
	return body
}

// TestSkinnedLODSiblingsAttach checks that Build gives a skinned part the coarser _LOD1 sibling skinned to the same joints, with its joint indices remapped to the part's skin, leaves the rigid _LOD2 sibling out and undrawn, and hands renderers using AppendDrawItems no LOD levels for the part, since they would draw the level unskinned (#3866).
func TestSkinnedLODSiblingsAttach(t *testing.T) {
	built := buildSkinSetsModel(t, skinnedLODGLTF(t))
	body := skinnedLODBody(t, built)
	p := body.Parts[0]
	if len(p.LODs) != 2 {
		t.Fatalf("Body has %d LOD levels, want 2 (the rigid LOD2 left out)", len(p.LODs))
	}
	lv := p.LODs[1]
	if lv.Skin == nil || len(lv.Skin.Joints) != 3 || len(lv.Mesh.Positions) != 3 {
		t.Fatalf("LOD1 = %d vertices with skin %+v, want 3 skinned vertices", len(lv.Mesh.Positions), lv.Skin)
	}
	for v, js := range lv.Skin.Joints {
		if js[0] != 0 {
			t.Fatalf("LOD1 vertex %d joint %d, want 0 (J0 in Body's skin)", v, js[0])
		}
	}
	for _, it := range built.AppendDrawItems(nil) {
		if len(it.LODs) != 0 {
			t.Fatalf("draw item %d has %d LODs, want none for a skinned part", it.ID, len(it.LODs))
		}
	}
}

// TestRendererSkinsCoarserLOD renders the skinned model close and far, before and after moving joint J0, and checks the far frame draws LOD1, the near one LOD0, and that both follow the joint: the far frame's pixels move with it, which a rigid level would not (#3866).
func TestRendererSkinsCoarserLOD(t *testing.T) {
	t.Run("same joints", func(t *testing.T) { testRendererSkinsCoarserLOD(t, skinnedLODGLTF(t)) })
	t.Run("fewer joints", func(t *testing.T) { testRendererSkinsCoarserLOD(t, skinnedLODGLTFWithSkin(t, []int{0}, 0)) })
}

func testRendererSkinsCoarserLOD(t *testing.T, model []byte) {
	const width, height = 96, 72
	built := buildSkinSetsModel(t, model)
	body := skinnedLODBody(t, built)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "skinned-lod"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	clear := core.RGB(clearHex)
	// frame renders from z and returns the LOD drawn and the mean x of the drawn pixels.
	frame := func(z float32) (int, float64) {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), float32(width)/height, 0.1, 200)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatal(err)
		}
		plan := r.Plan()
		if len(plan.Opaque) != 1 {
			t.Fatalf("plan.Opaque = %+v, want one draw", plan.Opaque)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clear}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		img := sr.Image()
		bg := sr.Image().Pix[:4]
		var sum, n float64
		for y := range height {
			for x := range width {
				o := img.PixOffset(x, y)
				if !bytes.Equal(img.Pix[o:o+3], bg[:3]) {
					sum += float64(x)
					n++
				}
			}
		}
		if n == 0 {
			t.Fatalf("nothing drawn from z=%v", z)
		}
		return plan.Opaque[0].LODIndex, sum / n
	}
	nearLOD, nearX := frame(8)
	farLOD, farX := frame(60)
	if nearLOD != 0 || farLOD != 1 {
		t.Fatalf("LOD near = %d, far = %d, want 0 and 1", nearLOD, farLOD)
	}
	j0 := body.Skin.Joints[0]
	j0.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 6}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	if lod, x := frame(60); lod != 1 || !(x-farX >= 2) {
		t.Fatalf("far frame after moving J0: LOD %d, mean x %.1f from %.1f, want LOD1 moved right", lod, x, farX)
	}
	if lod, x := frame(8); lod != 0 || !(x-nearX >= 2) {
		t.Fatalf("near frame after moving J0: LOD %d, mean x %.1f from %.1f, want LOD0 moved right", lod, x, nearX)
	}
}

// TestExportGLBWritesLODSiblings exports the skinned model with and without ExportOptions.LODs and checks that the option writes Body_LOD1 as a skinned root beside Body, that re-importing restores the chain, and that without it only Body is written and the level is reported as "lod" (#3866).
func TestExportGLBWritesLODSiblings(t *testing.T) {
	built := buildSkinSetsModel(t, skinnedLODGLTF(t))
	var report scenemodel.ExportReport
	plain := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	lodSkips := 0
	for _, s := range report.Skipped {
		if s.Kind == "lod" {
			lodSkips++
		}
	}
	if lodSkips != 1 {
		t.Fatalf("Skipped = %+v, want one lod entry", report.Skipped)
	}
	doc, err := gltf.Load(plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	if scenemodel.FindNode(doc, "Body_LOD1") >= 0 {
		t.Fatal("Body_LOD1 written without ExportOptions.LODs")
	}

	report = scenemodel.ExportReport{}
	data := exportBytes(t, built, scenemodel.ExportOptions{LODs: true, Report: &report})
	for _, s := range report.Skipped {
		if s.Kind == "lod" {
			t.Fatalf("lod reported with ExportOptions.LODs: %+v", s)
		}
	}
	doc, err = gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	base, lod := scenemodel.FindNode(doc, "Body"), scenemodel.FindNode(doc, "Body_LOD1")
	if base < 0 || lod < 0 {
		t.Fatal("exported GLB lacks Body or Body_LOD1")
	}
	if doc.Nodes[lod].Skin != doc.Nodes[base].Skin || doc.Nodes[lod].Skin < 0 {
		t.Fatalf("Body_LOD1 skin %d, Body skin %d, want the same skin", doc.Nodes[lod].Skin, doc.Nodes[base].Skin)
	}

	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "rig", Model: "models/rig.glb"}}}},
	}
	again, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/rig.glb": doc})
	if err != nil {
		t.Fatal(err)
	}
	p := skinnedLODBody(t, again).Parts[0]
	if len(p.LODs) != 2 || p.LODs[1].Skin == nil || len(p.LODs[1].Mesh.Positions) != 3 {
		t.Fatalf("re-imported Body has %d LOD levels, want 2 with a skinned 3-vertex LOD1", len(p.LODs))
	}
}

// skinnedLODSidecarBody builds skinnedLODGLTF as a whole model with an import sidecar declaring lods as its levels and far.gltf, a second copy of the model, available as another model, and returns the part drawing Body.
func skinnedLODSidecarBody(t *testing.T, lods []importsettings.ModelLOD) scenemodel.Part {
	t.Helper()
	doc, err := gltf.Load(skinnedLODGLTF(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	far, err := gltf.Load(skinnedLODGLTF(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &mapModelResolver{
		models: map[string]*gltf.Document{"models/rig.gltf": doc, "models/far.gltf": far},
		sidecars: map[string]*importsettings.File{
			"models/rig.gltf": {Version: importsettings.CurrentVersion, Model: &importsettings.Model{LODs: lods}},
		},
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "rig", Model: "models/rig.gltf"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		if d.Node.Name == "Body" {
			if d.Skin == nil || len(d.Parts) != 1 {
				t.Fatal("Body is not a skinned drawable with one part")
			}
			return d.Parts[0]
		}
	}
	t.Fatal("no Body drawable")
	return scenemodel.Part{}
}

// TestSkinnedLODSidecarSameModelNode checks that a sidecar level naming a node of the same model, skinned to the base part's joints through its own skin, is attached with its joint indices remapped to the base part's skin.
func TestSkinnedLODSidecarSameModelNode(t *testing.T) {
	p := skinnedLODSidecarBody(t, []importsettings.ModelLOD{{MinScreenRatio: 0.3}, {Node: "Body_LOD1"}})
	if len(p.LODs) != 2 || p.LODs[1].Skin == nil || len(p.LODs[1].Skin.Joints) != 3 {
		t.Fatalf("Body has %d LOD levels, want 2 with a skinned 3-vertex LOD1", len(p.LODs))
	}
	for v, js := range p.LODs[1].Skin.Joints {
		if js[0] != 0 {
			t.Fatalf("LOD1 vertex %d joint %d, want 0 (J0 in Body's skin)", v, js[0])
		}
	}
}

// TestSkinnedLODSidecarOtherModelNodeLeftOut checks that a sidecar level naming a skinned node of another model is left out of a skinned part: its joint indices index that model's skin, which the base part's joint matrices do not pose.
func TestSkinnedLODSidecarOtherModelNodeLeftOut(t *testing.T) {
	p := skinnedLODSidecarBody(t, []importsettings.ModelLOD{{MinScreenRatio: 0.3}, {Model: "models/far.gltf", Node: "Body"}})
	if len(p.LODs) != 0 {
		t.Fatalf("Body has %d LOD levels, want none (the other model's skinned level left out)", len(p.LODs))
	}
}

// TestSkinnedLODDifferentBindPoseLeftOut checks that a coarser sibling skinned to the base part's joints but with a different inverse bind matrix for one of them is left out, since the renderer poses it with the base skin's inverse bind matrices.
func TestSkinnedLODDifferentBindPoseLeftOut(t *testing.T) {
	doc, err := gltf.Load(skinnedLODGLTF(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	shifted := math3d.Mat4Identity()
	shifted[12] = 1
	doc.Skins[1].InverseBindMatrices = []math3d.Mat4{math3d.Mat4Identity(), shifted}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "rig", Model: "models/rig.gltf"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/rig.gltf": doc})
	if err != nil {
		t.Fatal(err)
	}
	if p := skinnedLODBody(t, built).Parts[0]; len(p.LODs) != 0 {
		t.Fatalf("Body has %d LOD levels, want none (LOD1 bound with another bind pose)", len(p.LODs))
	}
}

// TestSkinnedLODWithFewerJoints loads a level whose glTF skin has only J0 of Body's two joints and checks that the level records them, follows J0, and is exported with a one-joint skin that loads back the same (#5098).
func TestSkinnedLODWithFewerJoints(t *testing.T) {
	built := buildSkinSetsModel(t, skinnedLODGLTFWithSkin(t, []int{0}, 0))
	check := func(built *scenemodel.Built) *scenemodel.PartLOD {
		p := &skinnedLODBody(t, built).Parts[0]
		if len(p.LODs) != 2 || p.LODs[1].Skin == nil {
			t.Fatalf("Body has %d LOD levels, want 2 with a skinned LOD1", len(p.LODs))
		}
		if len(p.LODs[0].SkinJoints) != 0 || !slices.Equal(p.LODs[1].SkinJoints, []int{0}) {
			t.Fatalf("SkinJoints = %v and %v, want none and [0]", p.LODs[0].SkinJoints, p.LODs[1].SkinJoints)
		}
		return &p.LODs[1]
	}
	lv := check(built)

	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	base, level := scenemodel.FindNode(out, "Body"), scenemodel.FindNode(out, "Body_LOD1")
	if base < 0 || level < 0 || out.Nodes[base].Skin < 0 || out.Nodes[level].Skin < 0 {
		t.Fatal("exported GLB has no skinned Body and Body_LOD1 nodes")
	}
	bs, ls := out.Skins[out.Nodes[base].Skin], out.Skins[out.Nodes[level].Skin]
	if len(bs.Joints) != 2 || len(ls.Joints) != 1 || out.Nodes[ls.Joints[0]].Name != "J0" {
		t.Fatalf("exported joints: Body %v, Body_LOD1 %v, want two and J0 alone", bs.Joints, ls.Joints)
	}
	check(buildSkinSetsModel(t, exportBytes(t, built, scenemodel.ExportOptions{LODs: true})))

	// A weight on a joint the list leaves out is refused by the exporter and the renderer.
	lv.SkinJoints = []int{1}
	if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{LODs: true}); err == nil || !strings.Contains(err.Error(), "SkinJoints does not list") {
		t.Fatalf("ExportGLB error = %v, want the unlisted joint", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err == nil {
		_ = r.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "SkinJoints does not list") {
		t.Fatalf("NewRenderer error = %v, want the unlisted joint", err)
	}
}
