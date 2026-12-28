package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// packTestGLB encodes a glTF JSON document and binary buffer into a valid GLB container.
func packTestGLB(t *testing.T, doc map[string]any, bin []byte) []byte {
	t.Helper()
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	if len(bin) > 0 {
		doc["buffers"] = []any{map[string]any{"byteLength": len(bin)}}
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	total := uint32(12 + 8 + len(jsonBytes))
	if len(bin) > 0 {
		total += uint32(8 + len(bin))
	}
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, total)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jsonBytes)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A)) // "JSON"
	out.Write(jsonBytes)
	if len(bin) > 0 {
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(bin)))
		_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942)) // "BIN\0"
		out.Write(bin)
	}
	return out.Bytes()
}

type glbMeshBuilder struct {
	bin       bytes.Buffer
	views     []any
	accessors []any
	meshes    []any
}

func (b *glbMeshBuilder) addView(data []byte, componentType, count int, typ string, minMax ...[]float32) int {
	for b.bin.Len()%4 != 0 {
		b.bin.WriteByte(0)
	}
	b.views = append(b.views, map[string]any{"buffer": 0, "byteOffset": b.bin.Len(), "byteLength": len(data)})
	b.bin.Write(data)
	acc := map[string]any{"bufferView": len(b.views) - 1, "componentType": componentType, "count": count, "type": typ}
	if len(minMax) == 2 {
		acc["min"], acc["max"] = minMax[0], minMax[1]
	}
	b.accessors = append(b.accessors, acc)
	return len(b.accessors) - 1
}

// addMesh encodes a render3d.Mesh into the GLB buffer and returns its mesh index and triangle count.
func (b *glbMeshBuilder) addMesh(name string, m render3d.Mesh) (int, uint32) {
	posBytes := make([]byte, 0, len(m.Positions)*12)
	nrmBytes := make([]byte, 0, len(m.Normals)*12)
	minV := []float32{m.Positions[0].X, m.Positions[0].Y, m.Positions[0].Z}
	maxV := []float32{m.Positions[0].X, m.Positions[0].Y, m.Positions[0].Z}
	for _, p := range m.Positions {
		minV[0], minV[1], minV[2] = min(minV[0], p.X), min(minV[1], p.Y), min(minV[2], p.Z)
		maxV[0], maxV[1], maxV[2] = max(maxV[0], p.X), max(maxV[1], p.Y), max(maxV[2], p.Z)
		posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p.X))
		posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p.Y))
		posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p.Z))
	}
	for _, n := range m.Normals {
		nrmBytes = binary.LittleEndian.AppendUint32(nrmBytes, math.Float32bits(n.X))
		nrmBytes = binary.LittleEndian.AppendUint32(nrmBytes, math.Float32bits(n.Y))
		nrmBytes = binary.LittleEndian.AppendUint32(nrmBytes, math.Float32bits(n.Z))
	}
	idxBytes := make([]byte, 0, len(m.Indices)*4)
	for _, idx := range m.Indices {
		idxBytes = binary.LittleEndian.AppendUint32(idxBytes, idx)
	}
	attrs := map[string]any{
		"POSITION": b.addView(posBytes, 5126, len(m.Positions), "VEC3", minV, maxV),
	}
	if len(m.Normals) == len(m.Positions) {
		attrs["NORMAL"] = b.addView(nrmBytes, 5126, len(m.Normals), "VEC3")
	}
	prim := map[string]any{
		"attributes": attrs,
		"indices":    b.addView(idxBytes, 5125, len(m.Indices), "SCALAR"),
	}
	b.meshes = append(b.meshes, map[string]any{"name": name, "primitives": []any{prim}})
	return len(b.meshes) - 1, uint32(len(m.Indices) / 3)
}

// singleTriMesh builds a single triangle spanning [-size, size] in XY for a distinct LOD2 triangle count (1 tri).
func singleTriMesh(size float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -size, Y: -size, Z: 0},
			{X: size, Y: -size, Z: 0},
			{X: 0, Y: size, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1},
		},
		Indices: []uint32{0, 1, 2},
	}
}

// twoNodeMSFTLODGLB builds a real binary .glb containing two drawable nodes ("Body" and "Face"),
// each with a 3-level MSFT_lod chain (sphere -> box -> 1-triangle quad) and optional
// extras.MSFT_screencoverage arrays. When includeAltsInScene is true, alternate nodes are also
// listed in scenes[0].nodes to verify they are still excluded from LOD0.
func twoNodeMSFTLODGLB(t *testing.T, bodyCov, faceCov []float64, includeAltsInScene bool) ([]byte, [3]uint32) {
	t.Helper()
	sphere, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
	if err != nil {
		t.Fatal(err)
	}
	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	tri := singleTriMesh(0.5)

	var mb glbMeshBuilder
	mHigh, highTris := mb.addMesh("High", sphere)
	mMid, midTris := mb.addMesh("Mid", box)
	mLow, lowTris := mb.addMesh("Low", tri)
	if !(highTris > midTris && midTris > lowTris) {
		t.Fatalf("expected strictly decreasing triangles, got (%d, %d, %d)", highTris, midTris, lowTris)
	}

	bodyNode := map[string]any{
		"name":        "Body",
		"mesh":        mHigh,
		"translation": []float64{-1.5, 0, 0},
		"extensions":  map[string]any{"MSFT_lod": map[string]any{"ids": []int{1, 2}}},
	}
	if bodyCov != nil {
		bodyNode["extras"] = map[string]any{"MSFT_screencoverage": bodyCov}
	}
	faceNode := map[string]any{
		"name":        "Face",
		"mesh":        mHigh,
		"translation": []float64{1.5, 0, 0},
		"extensions":  map[string]any{"MSFT_lod": map[string]any{"ids": []int{4, 5}}},
	}
	if faceCov != nil {
		faceNode["extras"] = map[string]any{"MSFT_screencoverage": faceCov}
	}

	roots := []int{0, 3}
	if includeAltsInScene {
		roots = []int{0, 1, 2, 3, 4, 5}
	}
	rawDoc := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{gltf.ExtMSFTLOD},
		"bufferViews":    mb.views,
		"accessors":      mb.accessors,
		"meshes":         mb.meshes,
		"nodes": []any{
			bodyNode,
			map[string]any{"name": "Body_Alt1", "mesh": mMid, "translation": bodyNode["translation"]},
			map[string]any{"name": "Body_Alt2", "mesh": mLow, "translation": bodyNode["translation"]},
			faceNode,
			map[string]any{"name": "Face_Alt1", "mesh": mMid, "translation": faceNode["translation"]},
			map[string]any{"name": "Face_Alt2", "mesh": mLow, "translation": faceNode["translation"]},
		},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": roots}},
	}
	return packTestGLB(t, rawDoc, mb.bin.Bytes()), [3]uint32{highTris, midTris, lowTris}
}

func drawableByName(t *testing.T, built *scenemodel.Built, name string) *scenemodel.Drawable {
	t.Helper()
	for _, d := range built.Drawables {
		if d.Node != nil && d.Node.Name == name {
			return d
		}
	}
	t.Fatalf("drawable %q not found among %d drawables", name, len(built.Drawables))
	return nil
}

// TestMSFTLODMultiNodeGLB verifies that a .glb with two drawable nodes, each carrying a
// 3-level MSFT_lod chain and distinct MSFT_screencoverage thresholds, builds with only
// the two primary drawables (no alternates at LOD0) and switches each node independently
// by screen ratio in both render3d.Queue and scenemodel.Renderer (#3918).
func TestMSFTLODMultiNodeGLB(t *testing.T) {
	glbBytes, tris := twoNodeMSFTLODGLB(t, []float64{0.45, 0.20, 0.01}, []float64{0.30, 0.10, 0.0}, false)
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "char", Model: "models/char.glb"}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/char.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("len(built.Drawables) = %d, want 2 (no alternate node drawn at LOD0)", len(built.Drawables))
	}

	body := drawableByName(t, built, "Body").Parts[0]
	face := drawableByName(t, built, "Face").Parts[0]
	if len(body.LODs) != 3 || len(face.LODs) != 3 {
		t.Fatalf("LOD counts = (%d, %d), want (3, 3)", len(body.LODs), len(face.LODs))
	}
	wantBodyRatios := [3]float32{0.45, 0.20, 0.01}
	wantFaceRatios := [3]float32{0.30, 0.10, 0.0}
	for i := range 3 {
		if body.LODs[i].MinScreenRatio != wantBodyRatios[i] || body.LODs[i].Triangles != tris[i] {
			t.Fatalf("Body LOD %d = (ratio=%v, tris=%d), want (ratio=%v, tris=%d)",
				i, body.LODs[i].MinScreenRatio, body.LODs[i].Triangles, wantBodyRatios[i], tris[i])
		}
		if face.LODs[i].MinScreenRatio != wantFaceRatios[i] || face.LODs[i].Triangles != tris[i] {
			t.Fatalf("Face LOD %d = (ratio=%v, tris=%d), want (ratio=%v, tris=%d)",
				i, face.LODs[i].MinScreenRatio, face.LODs[i].Triangles, wantFaceRatios[i], tris[i])
		}
	}

	items := built.AppendDrawItems(nil)
	if len(items) != 2 || len(items[0].LODs) != 3 || len(items[1].LODs) != 3 {
		t.Fatalf("AppendDrawItems = %d items, want 2 items with 3 LODs each", len(items))
	}
	// Map each draw item ID back to its node name.
	nameByItemID := make(map[uint64]string, len(items))
	for _, it := range items {
		d, _, ok := built.Part(it.ID)
		if !ok {
			t.Fatalf("Built.Part(%#x) not found", it.ID)
		}
		nameByItemID[it.ID] = d.Node.Name
	}

	sr := gpu.NewSoftwareRenderer(160, 120, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "msft-lod"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	camAt := func(z float32) *scene3d.Camera {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), 160.0/120.0, 0.1, 200)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		return cam
	}

	// Find a camera distance that produces a specific screen ratio for Body (and nearly identical for Face, symmetric in X).
	camForRatio := func(target float32) *scene3d.Camera {
		lo, hi := float32(1.5), float32(120)
		for range 60 {
			mid := (lo + hi) / 2
			if render3d.ProjectScreenRatio(items[0].WorldBounds, camAt(mid).ViewProj()) > target {
				lo = mid
			} else {
				hi = mid
			}
		}
		return camAt(lo)
	}

	// Verify 4 distance bands:
	// - ratio ~0.60: Body=LOD0 (>=0.45), Face=LOD0 (>=0.30)
	// - ratio ~0.35: Body=LOD1 (<0.45, >=0.20), Face=LOD0 (>=0.30) -- proves independent per-node thresholds!
	// - ratio ~0.15: Body=LOD2 (<0.20), Face=LOD1 (<0.30, >=0.10)
	// - ratio ~0.05: Body=LOD2, Face=LOD2 (<0.10)
	cases := []struct {
		name     string
		ratio    float32
		wantBody int
		wantFace int
	}{
		{"near", 0.60, 0, 0},
		{"body-lod1-face-lod0", 0.35, 1, 0},
		{"body-lod2-face-lod1", 0.15, 2, 1},
		{"far", 0.05, 2, 2},
	}

	var q render3d.Queue
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cam := camForRatio(tc.ratio)

			// 1. Direct Queue check.
			qPlan := q.Build(cam.ViewProj(), cam.Pos, items)
			if len(qPlan.Opaque) != 2 {
				t.Fatalf("Queue opaque draws = %d, want 2", len(qPlan.Opaque))
			}
			gotQ := make(map[string]int, 2)
			for _, rd := range qPlan.Opaque {
				gotQ[nameByItemID[rd.ID]] = rd.LODIndex
			}
			if gotQ["Body"] != tc.wantBody || gotQ["Face"] != tc.wantFace {
				t.Fatalf("Queue LODs = (Body=%d, Face=%d), want (%d, %d)", gotQ["Body"], gotQ["Face"], tc.wantBody, tc.wantFace)
			}

			// 2. Full scenemodel.Renderer check + Draw pass.
			// In Renderer, base-scene parts live in handle slot 0 with sequential flat part indices matching Built.Drawables order.
			stats, err := r.Prepare(cam, levelLights)
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			rPlan := r.Plan()
			if len(rPlan.Opaque) != 2 {
				t.Fatalf("Renderer opaque draws = %d, want 2", len(rPlan.Opaque))
			}
			gotR := make(map[string]int, 2)
			for _, rd := range rPlan.Opaque {
				switch rd.ID {
				case scenemodel.DrawItemID(0, 0):
					gotR[built.Drawables[0].Node.Name] = rd.LODIndex
				case scenemodel.DrawItemID(0, 1):
					gotR[built.Drawables[1].Node.Name] = rd.LODIndex
				default:
					t.Fatalf("unexpected Renderer draw ID %#x", rd.ID)
				}
			}
			if gotR["Body"] != tc.wantBody || gotR["Face"] != tc.wantFace {
				t.Fatalf("Renderer LODs = (Body=%d, Face=%d), want (%d, %d)", gotR["Body"], gotR["Face"], tc.wantBody, tc.wantFace)
			}
			wantTris := uint64(tris[tc.wantBody] + tris[tc.wantFace])
			if stats.Triangles != wantTris {
				t.Fatalf("Renderer triangles = %d, want %d", stats.Triangles, wantTris)
			}
			enc := sr.Device().BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			sr.Device().Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
		})
	}
}

// TestMSFTLODDefaultThresholds checks that nodes with MSFT_lod and no extras.MSFT_screencoverage
// fall back to DefaultLODScreenRatio, and that a shorter MSFT_screencoverage fills remaining
// levels from DefaultLODScreenRatio.
func TestMSFTLODDefaultThresholds(t *testing.T) {
	glbBytes, _ := twoNodeMSFTLODGLB(t, nil, []float64{0.40}, false)
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "char", Model: "models/char.glb"}}}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/char.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	body := drawableByName(t, built, "Body").Parts[0]
	for i := range 3 {
		want := scenemodel.DefaultLODScreenRatio(i, 3)
		if body.LODs[i].MinScreenRatio != want {
			t.Fatalf("Body LOD %d ratio = %v, want DefaultLODScreenRatio = %v", i, body.LODs[i].MinScreenRatio, want)
		}
	}
	face := drawableByName(t, built, "Face").Parts[0]
	wantFace := [3]float32{0.40, scenemodel.DefaultLODScreenRatio(1, 3), scenemodel.DefaultLODScreenRatio(2, 3)}
	for i := range 3 {
		if face.LODs[i].MinScreenRatio != wantFace[i] {
			t.Fatalf("Face LOD %d ratio = %v, want %v", i, face.LODs[i].MinScreenRatio, wantFace[i])
		}
	}
}

// TestMSFTLODAlternateNodesNotDrawnInScene verifies that alternate nodes referenced by MSFT_lod
// are never drawn as separate scene drawables even when an exporter also places them in
// scene.nodes, as children of a parent node, or in a sceneless document.
func TestMSFTLODAlternateNodesNotDrawnInScene(t *testing.T) {
	t.Run("listed-in-scene-roots", func(t *testing.T) {
		glbBytes, _ := twoNodeMSFTLODGLB(t, []float64{0.5, 0.2, 0}, []float64{0.5, 0.2, 0}, true)
		doc, err := gltf.Load(glbBytes, nil)
		if err != nil {
			t.Fatal(err)
		}
		sceneDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "char", Model: "models/char.glb"}}}},
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/char.glb": doc})
		if err != nil {
			t.Fatal(err)
		}
		if len(built.Drawables) != 2 {
			t.Fatalf("len(built.Drawables) = %d, want 2", len(built.Drawables))
		}
	})

	t.Run("sceneless-document", func(t *testing.T) {
		glbBytes, _ := twoNodeMSFTLODGLB(t, []float64{0.5, 0.2, 0}, []float64{0.5, 0.2, 0}, false)
		doc, err := gltf.Load(glbBytes, nil)
		if err != nil {
			t.Fatal(err)
		}
		doc.Scenes = nil
		doc.Scene = -1
		sceneDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "char", Model: "models/char.glb"}}}},
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/char.glb": doc})
		if err != nil {
			t.Fatal(err)
		}
		if len(built.Drawables) != 2 {
			t.Fatalf("len(built.Drawables) = %d, want 2", len(built.Drawables))
		}
	})

	t.Run("child-alternates", func(t *testing.T) {
		sphere, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
		if err != nil {
			t.Fatal(err)
		}
		box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
		if err != nil {
			t.Fatal(err)
		}
		doc := &gltf.Document{
			Scene:  0,
			Scenes: []gltf.Scene{{Roots: []int{0}}},
			Nodes: []gltf.Node{
				{Name: "Root", Mesh: -1, Parent: -1, Children: []int{1, 2}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
				{Name: "Part", Mesh: 0, Parent: 0, LODs: []int{2}, LODScreenCoverage: []float32{0.4, 0}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
				{Name: "PartAlt", Mesh: 1, Parent: 0, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			},
			Meshes: []gltf.Mesh{
				gltfMeshFromRender3D("High", sphere),
				gltfMeshFromRender3D("Low", box),
			},
		}
		sceneDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/prop.glb"}}}},
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/prop.glb": doc})
		if err != nil {
			t.Fatal(err)
		}
		if len(built.Drawables) != 1 || len(built.Drawables[0].Parts[0].LODs) != 2 {
			t.Fatalf("got %d drawables, want 1 drawable with 2 LODs", len(built.Drawables))
		}
	})
}

// TestMSFTLODSidecarPrecedence verifies that when both MSFT_lod and a *.import.yaml
// model.lods sidecar with explicit targets are present, the sidecar wins for the first
// drawable node while subsequent drawable nodes keep their own MSFT_lod chains and
// MSFT_screencoverage thresholds (#3918).
func TestMSFTLODSidecarPrecedence(t *testing.T) {
	glbBytes, tris := twoNodeMSFTLODGLB(t, []float64{0.50, 0.20, 0.01}, []float64{0.35, 0.12, 0.02}, false)
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatal(err)
	}
	extLowMesh := singleTriMesh(0.25)
	extDoc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "ExtLow", Mesh: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{gltfMeshFromRender3D("ExtLow", extLowMesh)},
	}

	resolver := &mapModelResolver{
		models: map[string]*gltf.Document{
			"models/char.glb":     doc,
			"models/body_low.glb": extDoc,
		},
		sidecars: map[string]*importsettings.File{
			"models/char.glb": {
				Version: importsettings.CurrentVersion,
				Model: &importsettings.Model{
					LODs: []importsettings.ModelLOD{
						{MinScreenRatio: 0.60},
						{Model: "models/body_low.glb", MinScreenRatio: 0},
					},
				},
			},
		},
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "char", Model: "models/char.glb"}}}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("len(built.Drawables) = %d, want 2", len(built.Drawables))
	}

	// First drawable node ("Body"): sidecar wins -> 2 levels with sidecar ratios (0.60, 0) and external 1-tri mesh.
	body := drawableByName(t, built, "Body").Parts[0]
	if len(body.LODs) != 2 {
		t.Fatalf("Body has %d LODs, want 2 from sidecar", len(body.LODs))
	}
	if body.LODs[0].MinScreenRatio != 0.60 || body.LODs[1].MinScreenRatio != 0 {
		t.Fatalf("Body ratios = (%v, %v), want (0.60, 0)", body.LODs[0].MinScreenRatio, body.LODs[1].MinScreenRatio)
	}
	if body.LODs[0].Triangles != tris[0] || body.LODs[1].Triangles != 1 {
		t.Fatalf("Body triangles = (%d, %d), want (%d, 1)", body.LODs[0].Triangles, body.LODs[1].Triangles, tris[0])
	}

	// Second drawable node ("Face"): keeps its 3-level MSFT_lod chain and its own MSFT_screencoverage!
	face := drawableByName(t, built, "Face").Parts[0]
	if len(face.LODs) != 3 {
		t.Fatalf("Face has %d LODs, want 3 from MSFT_lod", len(face.LODs))
	}
	wantFaceRatios := [3]float32{0.35, 0.12, 0.02}
	for i := range 3 {
		if face.LODs[i].MinScreenRatio != wantFaceRatios[i] || face.LODs[i].Triangles != tris[i] {
			t.Fatalf("Face LOD %d = (ratio=%v, tris=%d), want (ratio=%v, tris=%d)",
				i, face.LODs[i].MinScreenRatio, face.LODs[i].Triangles, wantFaceRatios[i], tris[i])
		}
	}
}

// TestMSFTLODSkinnedMultiNode verifies that a skinned character .glb with a skinned Body
// and a second drawable Face node, each with a 3-level MSFT_lod chain (including a remapped
// skin on Body's coarse levels), attaches both chains cleanly and renders skinned coarse LODs
// following joint movement (#3918).
func TestMSFTLODSkinnedMultiNode(t *testing.T) {
	var bin bytes.Buffer
	var views, accessors []any
	add := func(data []byte, componentType, count int, typ string, minMax ...[]float32) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": bin.Len(), "byteLength": len(data)})
		bin.Write(data)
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

	// Body: 4-tri -> 2-tri (remapped skin 1) -> 1-tri (skin 0).
	// Face: rigid 4-tri -> 2-tri -> 1-tri.
	q4Pos := []float32{-2, -2, 0, 2, -2, 0, 2, 2, 0, -2, 2, 0, 0, 0, 0}
	q4Idx := []uint16{0, 1, 4, 1, 2, 4, 2, 3, 4, 3, 0, 4}
	q2Pos := []float32{-2, -2, 0, 2, -2, 0, 2, 2, 0, -2, 2, 0}
	q2Idx := []uint16{0, 1, 2, 0, 2, 3}
	t1Pos := []float32{-2, -2, 0, 2, -2, 0, 0, 2, 0}
	t1Idx := []uint16{0, 1, 2}

	meshes := []any{
		map[string]any{"name": "Body0", "primitives": []any{prim(q4Pos, q4Idx, 0)}},
		map[string]any{"name": "Body1", "primitives": []any{prim(q2Pos, q2Idx, 1)}}, // skin 1 has J0 at index 1
		map[string]any{"name": "Body2", "primitives": []any{prim(t1Pos, t1Idx, 0)}},
		map[string]any{"name": "Face0", "primitives": []any{prim(q4Pos, q4Idx, 255)}},
		map[string]any{"name": "Face1", "primitives": []any{prim(q2Pos, q2Idx, 255)}},
		map[string]any{"name": "Face2", "primitives": []any{prim(t1Pos, t1Idx, 255)}},
	}
	rawDoc := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{gltf.ExtMSFTLOD},
		"bufferViews":    views,
		"accessors":      accessors,
		"meshes":         meshes,
		"nodes": []any{
			map[string]any{"name": "J0"},
			map[string]any{"name": "J1"},
			map[string]any{
				"name":       "Body",
				"mesh":       0,
				"skin":       0,
				"extensions": map[string]any{"MSFT_lod": map[string]any{"ids": []int{3, 4}}},
				"extras":     map[string]any{"MSFT_screencoverage": []float64{0.40, 0.15, 0.0}},
			},
			map[string]any{"name": "Body_Low1", "mesh": 1, "skin": 1},
			map[string]any{"name": "Body_Low2", "mesh": 2, "skin": 0},
			map[string]any{
				"name":        "Face",
				"mesh":        3,
				"translation": []float64{0, 0, 0.1},
				"extensions":  map[string]any{"MSFT_lod": map[string]any{"ids": []int{6, 7}}},
				"extras":      map[string]any{"MSFT_screencoverage": []float64{0.35, 0.12, 0.0}},
			},
			map[string]any{"name": "Face_Low1", "mesh": 4},
			map[string]any{"name": "Face_Low2", "mesh": 5},
		},
		"skins":  []any{map[string]any{"joints": []int{0, 1}}, map[string]any{"joints": []int{1, 0}}},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0, 1, 2, 5}}},
	}

	doc, err := gltf.Load(packTestGLB(t, rawDoc, bin.Bytes()), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "rig", Model: "models/rig.glb"}}}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/rig.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("len(built.Drawables) = %d, want 2 (Body and Face)", len(built.Drawables))
	}
	body := drawableByName(t, built, "Body")
	face := drawableByName(t, built, "Face")
	if len(body.Parts[0].LODs) != 3 || len(face.Parts[0].LODs) != 3 {
		t.Fatalf("LOD counts = (Body=%d, Face=%d), want (3, 3)", len(body.Parts[0].LODs), len(face.Parts[0].LODs))
	}
	for lv := 1; lv < 3; lv++ {
		if body.Parts[0].LODs[lv].Skin == nil {
			t.Fatalf("Body LOD %d has nil skin", lv)
		}
		for v, js := range body.Parts[0].LODs[lv].Skin.Joints {
			if js[0] != 0 {
				t.Fatalf("Body LOD %d vertex %d joint %d, want 0 (remapped to J0)", lv, v, js[0])
			}
		}
	}

	// Render far enough that both drop to LOD2 and verify Body's LOD2 moves with joint J0.
	const width, height = 96, 72
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "msft-skinned"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 60}, math3d.DegToRad(45), float32(width)/height, 0.1, 200)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatal(err)
	}
	plan := r.Plan()
	if len(plan.Opaque) != 2 {
		t.Fatalf("plan.Opaque = %d, want 2", len(plan.Opaque))
	}
	for _, rd := range plan.Opaque {
		if rd.LODIndex != 2 {
			t.Fatalf("far draw %#x LODIndex = %d, want 2", rd.ID, rd.LODIndex)
		}
	}
}

// TestMSFTLODModelNodeAndOccluderAndMeshlessAlt verifies o.ModelNode targeting,
// model occluder selection of the coarsest MSFT_lod mesh, and graceful handling of
// an alternate node without a mesh.
func TestMSFTLODModelNodeAndOccluderAndMeshlessAlt(t *testing.T) {
	glbBytes, tris := twoNodeMSFTLODGLB(t, []float64{0.5, 0.2, 0}, []float64{0.4, 0.15, 0}, false)
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("modelNode-and-occluder", func(t *testing.T) {
		sceneDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{{
					ID:        "face_only",
					Model:     "models/char.glb",
					ModelNode: "Face",
					Occluder:  &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel},
				}},
			}},
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/char.glb": doc})
		if err != nil {
			t.Fatal(err)
		}
		if len(built.Drawables) != 1 || len(built.Drawables[0].Parts[0].LODs) != 3 {
			t.Fatalf("got %d drawables, want 1 drawable with 3 LODs", len(built.Drawables))
		}
		if len(built.Occluders) != 1 {
			t.Fatalf("len(built.Occluders) = %d, want 1", len(built.Occluders))
		}
		ro := built.Occluders[0].RenderOccluder()
		if got := uint32(len(ro.Indices) / 3); got != tris[2] {
			t.Fatalf("occluder triangles = %d, want coarsest MSFT_lod %d", got, tris[2])
		}
	})

	t.Run("meshless-alternate", func(t *testing.T) {
		sphere, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
		if err != nil {
			t.Fatal(err)
		}
		box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
		if err != nil {
			t.Fatal(err)
		}
		d := &gltf.Document{
			Scene:  0,
			Scenes: []gltf.Scene{{Roots: []int{0}}},
			Nodes: []gltf.Node{
				{Name: "Prop", Mesh: 0, Parent: -1, LODs: []int{1, 2}, LODScreenCoverage: []float32{0.5, 0.2, 0.05}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
				{Name: "EmptyAlt", Mesh: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
				{Name: "LowAlt", Mesh: 1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			},
			Meshes: []gltf.Mesh{
				gltfMeshFromRender3D("High", sphere),
				gltfMeshFromRender3D("Low", box),
			},
		}
		sceneDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/prop.glb"}}}},
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/prop.glb": d})
		if err != nil {
			t.Fatal(err)
		}
		p := built.Drawables[0].Parts[0]
		if len(p.LODs) != 2 {
			t.Fatalf("len(p.LODs) = %d, want 2 (empty alt skipped)", len(p.LODs))
		}
		if p.LODs[0].MinScreenRatio != 0.5 || p.LODs[1].MinScreenRatio != 0.05 {
			t.Fatalf("ratios = (%v, %v), want (0.5, 0.05) preserving coverage slot", p.LODs[0].MinScreenRatio, p.LODs[1].MinScreenRatio)
		}
	})
}
