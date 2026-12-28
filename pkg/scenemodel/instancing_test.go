package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"math"
	"slices"
	"strings"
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

// instancedBoxGLB returns a GLB whose node "Rocks" draws a unit box with a white unlit material once per translation through EXT_mesh_gpu_instancing (listed in extensionsRequired), with a SCALE attribute when scales is not nil and a float VEC4 _COLOR attribute when colors is not nil, and the box's triangle count.
func instancedBoxGLB(t *testing.T, translations, scales []math3d.Vec3, colors []math3d.Vec4) ([]byte, uint32) {
	t.Helper()
	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	var mb glbMeshBuilder
	mesh, tris := mb.addMesh("Box", box)
	floats := func(vs ...float32) []byte {
		var buf bytes.Buffer
		for _, v := range vs {
			_ = binary.Write(&buf, binary.LittleEndian, math.Float32bits(v))
		}
		return buf.Bytes()
	}
	vec3s := func(vs []math3d.Vec3) []byte {
		out := make([]float32, 0, 3*len(vs))
		for _, v := range vs {
			out = append(out, v.X, v.Y, v.Z)
		}
		return floats(out...)
	}
	attrs := map[string]any{"TRANSLATION": mb.addView(vec3s(translations), 5126, len(translations), "VEC3")}
	if scales != nil {
		attrs["SCALE"] = mb.addView(vec3s(scales), 5126, len(scales), "VEC3")
	}
	if colors != nil {
		out := make([]float32, 0, 4*len(colors))
		for _, c := range colors {
			out = append(out, c.X, c.Y, c.Z, c.W)
		}
		attrs["_COLOR"] = mb.addView(floats(out...), 5126, len(colors), "VEC4")
	}
	meshes := mb.meshes
	meshes[mesh].(map[string]any)["primitives"].([]any)[0].(map[string]any)["material"] = 0
	doc := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{gltf.ExtMeshGPUInstancing, "KHR_materials_unlit"},
		"extensionsRequired": []string{gltf.ExtMeshGPUInstancing},
		"bufferViews":        mb.views,
		"accessors":          mb.accessors,
		"meshes":             meshes,
		"materials": []any{map[string]any{
			"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float64{1, 1, 1, 1}},
			"extensions":           map[string]any{"KHR_materials_unlit": map[string]any{}},
		}},
		"nodes": []any{map[string]any{
			"name":       "Rocks",
			"mesh":       mesh,
			"extensions": map[string]any{gltf.ExtMeshGPUInstancing: map[string]any{"attributes": attrs}},
		}},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
	}
	return packTestGLB(t, doc, mb.bin.Bytes()), tris
}

// buildInstanced loads glb and builds a scene whose object "rocks" names it as its model, with a model occluder when occluder is set.
func buildInstanced(t *testing.T, glb []byte, occluder bool) *scenemodel.Built {
	t.Helper()
	doc, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	obj := sceneformat.ObjectDoc{ID: "rocks", Model: "models/rocks.glb"}
	if occluder {
		obj.Occluder = &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel}
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{obj}}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/rocks.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// renderInstanced prepares built for cam and records it into a w-by-h software target cleared to black, returning the image and the prepared stats.
func renderInstanced(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) (*image.RGBA, render3d.RenderStats, *scenemodel.Renderer) {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "instanced", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})
	r.SetViewport(float32(w), float32(h))
	stats, err := r.Prepare(cam, render3d.LightRig{})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label:            "main",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, stats, r
}

// TestInstancedModelDrawsEveryInstanceInOneDrawCall checks that a glTF node instanced 1000 times through EXT_mesh_gpu_instancing builds one drawable whose bounds hold every instance and draws all of them with one instanced draw call for its one primitive (#4078).
func TestInstancedModelDrawsEveryInstanceInOneDrawCall(t *testing.T) {
	translations := make([]math3d.Vec3, 0, 1000)
	for z := range 25 {
		for x := range 40 {
			translations = append(translations, math3d.Vec3{X: float32(x)*2 - 39, Z: float32(z)*2 - 24})
		}
	}
	glb, tris := instancedBoxGLB(t, translations, nil, nil)
	built := buildInstanced(t, glb, false)
	if len(built.Drawables) != 1 {
		t.Fatalf("len(Drawables) = %d, want 1", len(built.Drawables))
	}
	d := built.Drawables[0]
	if d.Instances == nil || len(d.Instances.Transforms) != 1000 || d.Instances.Transforms[999].Pos != translations[999] {
		t.Fatalf("Instances = %+v, want the 1000 translations", d.Instances)
	}
	if b := d.Node.LocalBounds; !(b.Min.X <= -39.4) || !(b.Max.X >= 39.4) || !(b.Min.Z <= -24.4) || !(b.Max.Z >= 24.4) {
		t.Fatalf("LocalBounds = %+v, want every instance", b)
	}
	if wb, ok := built.WorldBounds(); !ok || !(wb.Min.X <= -39.4) || !(wb.Max.X >= 39.4) || !(wb.Min.Z <= -24.4) || !(wb.Max.Z >= 24.4) {
		t.Fatalf("WorldBounds = %+v, %v, want every instance", wb, ok)
	}
	if items := built.AppendDrawItems(nil); len(items) != 0 {
		t.Fatalf("AppendDrawItems = %d items, want none for an instanced drawable", len(items))
	}
	built.AttachMeshColliders()
	if mc, ok := d.Node.Collider.(*scene3d.MeshCollider); !ok || len(mc.Triangles) != int(tris)*3*1000 {
		t.Fatalf("collider = %T with %d vertices, want %d", d.Node.Collider, len(mc.Triangles), int(tris)*3*1000)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 60, Z: 40}, math3d.DegToRad(60), 1, 0.1, 500)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	img, stats, r := renderInstanced(t, built, cam, 64, 64)
	if stats.TotalDrawCalls != 1 || stats.InstancedBatches != 1 || stats.OpaqueDraws != 1 {
		t.Fatalf("stats = %d draw calls, %d instanced batches, %d opaque draws, want 1 each", stats.TotalDrawCalls, stats.InstancedBatches, stats.OpaqueDraws)
	}
	if stats.Triangles != uint64(tris)*1000 {
		t.Fatalf("stats.Triangles = %d, want %d", stats.Triangles, uint64(tris)*1000)
	}
	if !r.Visible("rocks") {
		t.Fatal(`Visible("rocks") = false after drawing its instances`)
	}
	lit := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 200 && img.Pix[i+1] > 200 && img.Pix[i+2] > 200 {
			lit++
		}
	}
	if lit < 64*64/10 {
		t.Fatalf("%d white pixels, want the instances to cover a tenth of the frame", lit)
	}
}

// TestInstancedModelMakesNoModelOccluder checks that a model occluder leaves out an instanced drawable, whose mesh would otherwise occlude once at its node, where no instance stands (#4078).
func TestInstancedModelMakesNoModelOccluder(t *testing.T) {
	glb, _ := instancedBoxGLB(t, []math3d.Vec3{{X: -5}, {X: 5}}, nil, nil)
	if built := buildInstanced(t, glb, true); len(built.Occluders) != 0 {
		t.Fatalf("Occluders = %d, want none for an instanced drawable", len(built.Occluders))
	}
}

// TestInstancedModelBoundsAfterGeometryChanged checks that Built.GeometryChanged, which resets a rigid drawable's node bounds to its parts' bounds, keeps an instanced drawable's bounds around every instance (#4078).
func TestInstancedModelBoundsAfterGeometryChanged(t *testing.T) {
	glb, _ := instancedBoxGLB(t, []math3d.Vec3{{X: -5}, {X: 5}}, nil, nil)
	built := buildInstanced(t, glb, false)
	d := built.Drawables[0]
	built.GeometryChanged(d)
	if b := d.Node.LocalBounds; !(b.Min.X <= -5.4) || !(b.Max.X >= 5.4) {
		t.Fatalf("LocalBounds after GeometryChanged = %+v, want both instances", b)
	}
}

// TestInstancedModelTransformsAndColors checks that each instance draws at its own translation, scale and per-instance _COLOR, including one mirrored by a negative scale, which takes a second draw call with the mirrored pipeline (#4078).
func TestInstancedModelTransformsAndColors(t *testing.T) {
	glb, _ := instancedBoxGLB(t,
		[]math3d.Vec3{{X: -2.5}, {X: 2.5}, {Y: 2.5}},
		[]math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: -1, Y: 1, Z: 1}},
		[]math3d.Vec4{{X: 1, W: 1}, {Z: 1, W: 1}, {Y: 1, W: 1}},
	)
	built := buildInstanced(t, glb, false)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	img, stats, _ := renderInstanced(t, built, cam, 64, 64)
	if stats.TotalDrawCalls != 2 || stats.InstancedBatches != 2 {
		t.Fatalf("stats = %d draw calls, %d instanced batches, want 2 each (kept and mirrored winding)", stats.TotalDrawCalls, stats.InstancedBatches)
	}
	for _, tc := range []struct {
		name    string
		x, y    int
		r, g, b bool
	}{
		{"red instance left", 12, 32, true, false, false},
		{"blue instance right", 51, 32, false, false, true},
		{"green mirrored instance above", 32, 13, false, true, false},
		{"background at the node origin", 32, 32, false, false, false},
	} {
		c := img.RGBAAt(tc.x, tc.y)
		if (c.R > 200) != tc.r || (c.G > 200) != tc.g || (c.B > 200) != tc.b || (!tc.r && c.R > 50) || (!tc.g && c.G > 50) || (!tc.b && c.B > 50) {
			t.Errorf("%s: pixel (%d, %d) = %v", tc.name, tc.x, tc.y, c)
		}
	}
}

// TestExportGLBKeepsMeshGPUInstancing checks that ExportGLB writes an instanced drawable's node with EXT_mesh_gpu_instancing, required, holding its TRANSLATION and _COLOR accessors (and no defaults the source left out), which gltf.Load reads back, flattened or not and through EncodeGLB (#4078).
func TestExportGLBKeepsMeshGPUInstancing(t *testing.T) {
	translations := []math3d.Vec3{{X: -3, Y: 1}, {X: 0, Z: 2}, {X: 4, Y: -1, Z: 0.5}}
	colors := []math3d.Vec4{{X: 1, W: 1}, {Y: 0.5, W: 0.25}, {Z: 1, W: 1}}
	glb, _ := instancedBoxGLB(t, translations, nil, colors)
	built := buildInstanced(t, glb, false)
	// flatten 2 stands for the deprecated EncodeGLB, which exports through ExportGLB.
	for _, flatten := range []int{0, 1, 2} {
		var glbOut []byte
		if flatten == 2 {
			var err error
			if glbOut, err = scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{}); err != nil {
				t.Fatalf("EncodeGLB: %v", err)
			}
		} else {
			var out bytes.Buffer
			if err := scenemodel.ExportGLB(built, &out, scenemodel.ExportOptions{Flatten: flatten == 1}); err != nil {
				t.Fatalf("ExportGLB(Flatten: %v): %v", flatten == 1, err)
			}
			glbOut = out.Bytes()
		}
		doc, err := gltf.Load(glbOut, nil)
		if err != nil {
			t.Fatalf("gltf.Load(Flatten: %v): %v", flatten, err)
		}
		if !slices.Contains(doc.ExtensionsRequired, gltf.ExtMeshGPUInstancing) || !slices.Contains(doc.ExtensionsUsed, gltf.ExtMeshGPUInstancing) {
			t.Fatalf("Flatten %v: extensionsUsed %v, extensionsRequired %v, want both to hold %s", flatten, doc.ExtensionsUsed, doc.ExtensionsRequired, gltf.ExtMeshGPUInstancing)
		}
		var in *gltf.NodeInstances
		for i := range doc.Nodes {
			if doc.Nodes[i].Instances != nil {
				if in != nil {
					t.Fatalf("Flatten %v: more than one instanced node", flatten)
				}
				in = doc.Nodes[i].Instances
			}
		}
		if in == nil {
			t.Fatalf("Flatten %v: no node has %s", flatten, gltf.ExtMeshGPUInstancing)
		}
		if _, ok := in.Attributes["ROTATION"]; ok || in.Scales != nil || len(in.Attributes) != 2 {
			t.Fatalf("Flatten %v: attributes %v, want TRANSLATION and _COLOR only", flatten, in.Attributes)
		}
		if !slices.Equal(in.Translations, translations) {
			t.Fatalf("Flatten %v: translations %v, want %v", flatten, in.Translations, translations)
		}
		got := in.Custom["_COLOR"]
		want := []float32{1, 0, 0, 1, 0, 0.5, 0, 0.25, 0, 0, 1, 1}
		if got.Components != 4 || got.ComponentType != gltf.ComponentFloat || !slices.Equal(got.Data, want) {
			t.Fatalf("Flatten %v: _COLOR %+v, want %v", flatten, got, want)
		}
	}
}

func TestExportUSDZWritesEveryInstance(t *testing.T) {
	glb, _ := instancedBoxGLB(t, []math3d.Vec3{{X: -3}, {}, {X: 3}}, nil, []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}})
	built := buildInstanced(t, glb, false)
	for _, flatten := range []bool{false, true} {
		var report scenemodel.ExportReport
		var buf bytes.Buffer
		if err := scenemodel.ExportUSDZ(built, &buf, scenemodel.USDZExportOptions{Flatten: flatten, Report: &report}); err != nil {
			t.Fatalf("Flatten=%v: ExportUSDZ: %v", flatten, err)
		}
		_, usda := verifyUSDZZipContract(t, buf.Bytes())
		if got := strings.Count(usda, "def Mesh "); got != 3 || report.Meshes != 3 {
			t.Errorf("Flatten=%v: %d Mesh prims, report.Meshes = %d, want 3 and 3", flatten, got, report.Meshes)
		}
		for _, want := range []string{`def Xform "Rocks_Instance_0"`, `def Xform "Rocks_Instance_2"`, "xformOp:translate = (-3, 0, 0)", "xformOp:translate = (3, 0, 0)"} {
			if !strings.Contains(usda, want) {
				t.Errorf("Flatten=%v: stage lacks %q", flatten, want)
			}
		}
		if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool {
			return s.Kind == "custom_attribute" && s.Target == "rocks" && strings.Contains(s.Detail, scenemodel.InstanceColorAttribute)
		}) {
			t.Errorf("Flatten=%v: Skipped = %+v, want a custom_attribute entry for %s", flatten, report.Skipped, scenemodel.InstanceColorAttribute)
		}
	}
}

func TestBakeSceneHLODSkipsInstancedObject(t *testing.T) {
	glb, _ := instancedBoxGLB(t, []math3d.Vec3{{X: -3}, {X: 3}}, nil, nil)
	built := buildInstanced(t, glb, false)
	res, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		Cluster: render3d.HLODClusterOptions{CellSize: 20, MinClusterObjects: 1},
		Bake:    render3d.HLODBakeOptions{ReductionRatio: 1, AtlasSize: 64},
		SkipGLB: true,
	})
	if err != nil {
		t.Fatalf("BakeSceneHLOD: %v", err)
	}
	if len(res.Clusters) != 0 || !slices.Equal(res.SkippedObjectIDs, []string{"rocks"}) {
		t.Fatalf("Clusters = %d, SkippedObjectIDs = %v, want no cluster and [rocks]", len(res.Clusters), res.SkippedObjectIDs)
	}
}
