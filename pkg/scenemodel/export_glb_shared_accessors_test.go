package scenemodel_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// sharedTopologyMesh returns a quad scaled by s whose normals, both UV sets, tangents, vertex colors, extra UV and color sets, padded unorm8 custom attribute and indices are the same whatever s is, so only its POSITION changes with s.
func sharedTopologyMesh(s float32) render3d.Mesh {
	return render3d.Mesh{
		Positions:    []math3d.Vec3{{}, {X: s}, {X: s, Y: s}, {Y: s}},
		Normals:      []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:          []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		UV2s:         []math3d.Vec2{{X: 0.5}, {X: 1}, {X: 1, Y: 0.5}, {X: 0.5, Y: 0.5}},
		Tangents:     []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}},
		LinearColors: []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}},
		ExtraUVs:     [][]math3d.Vec2{{{X: 0.25}, {X: 0.75}, {X: 0.75, Y: 0.5}, {X: 0.25, Y: 0.5}}},
		ExtraColors:  [][]math3d.Vec4{{{W: 1}, {X: 0.5, W: 1}, {Y: 0.5, W: 1}, {Z: 0.5, W: 1}}},
		Custom: map[string]render3d.VertexAttribute{
			"_WEAR": {Format: render3d.VertexAttributeUnorm8, Components: 3, Data: []float32{0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 1}},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

// sharedTopologyBuilt returns one drawable per mesh, named a, b, c, ..., each with a MeshID and material color of its own, and a glTF scene per drawable.
func sharedTopologyBuilt(meshes ...render3d.Mesh) (*scenemodel.Built, []scenemodel.GLBScene) {
	b := &scenemodel.Built{}
	var scenes []scenemodel.GLBScene
	for i, m := range meshes {
		name := string(rune('a' + i))
		n := scene3d.NewNode(name)
		mat := scenemodel.Material{BaseColor: math3d.Vec4{X: float32(i+1) / float32(len(meshes)), Y: 1, Z: 1, W: 1}, Roughness: 1}
		b.Drawables = append(b.Drawables, &scenemodel.Drawable{Node: n, Object: name, Parts: []scenemodel.Part{{Mesh: m, MeshID: uint32(10 + i), MaterialID: uint32(100 + i), Material: mat}}})
		scenes = append(scenes, scenemodel.GLBScene{Name: name, Nodes: []*scene3d.Node{n}})
	}
	return b, scenes
}

// sharedAccessorDoc is the part of an exported glTF document the shared accessor tests read.
type sharedAccessorDoc struct {
	Accessors []struct {
		BufferView *int   `json:"bufferView"`
		Type       string `json:"type"`
	} `json:"accessors"`
	BufferViews []json.RawMessage `json:"bufferViews"`
	Images      []struct {
		BufferView *int `json:"bufferView"`
	} `json:"images"`
	Meshes []struct {
		Name       string `json:"name"`
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    *int           `json:"indices"`
		} `json:"primitives"`
	} `json:"meshes"`
}

// readSharedAccessorDoc parses data's JSON chunk and fails t when an accessor is unreferenced or a bufferView is read by no accessor or image, or by more than one, since shared data must share the accessor, not just its bufferView.
func readSharedAccessorDoc(t *testing.T, data []byte) sharedAccessorDoc {
	t.Helper()
	var doc sharedAccessorDoc
	raw, err := json.Marshal(glbJSON(t, data))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	usedAcc := make([]bool, len(doc.Accessors))
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			for _, ai := range p.Attributes {
				usedAcc[ai] = true
			}
			if p.Indices != nil {
				usedAcc[*p.Indices] = true
			}
		}
	}
	if i := slices.Index(usedAcc, false); i >= 0 {
		t.Fatalf("accessor %d is referenced by no primitive", i)
	}
	viewUses := make([]int, len(doc.BufferViews))
	for _, a := range doc.Accessors {
		if a.BufferView != nil {
			viewUses[*a.BufferView]++
		}
	}
	for _, img := range doc.Images {
		if img.BufferView != nil {
			viewUses[*img.BufferView]++
		}
	}
	for i, n := range viewUses {
		if n != 1 {
			t.Fatalf("bufferView %d is read %d times, want once", i, n)
		}
	}
	return doc
}

// TestExportGLBSharesIdenticalGeometryAccessors checks that three drawables with different MeshIDs and materials, one per glTF scene as Kiln writes a multi-scene file, whose meshes differ only in POSITION share one accessor for each other attribute and their indices, and load back exactly (#5036).
func TestExportGLBSharesIdenticalGeometryAccessors(t *testing.T) {
	meshes := []render3d.Mesh{sharedTopologyMesh(1), sharedTopologyMesh(2), sharedTopologyMesh(3)}
	built, scenes := sharedTopologyBuilt(meshes...)
	data := exportBytes(t, built, scenemodel.ExportOptions{Scenes: scenes})
	validateGLBSpec(t, data)
	doc := readSharedAccessorDoc(t, data)
	if len(doc.Meshes) != 3 {
		t.Fatalf("%d meshes, want 3", len(doc.Meshes))
	}
	attrs := doc.Meshes[0].Primitives[0].Attributes
	want := []string{"COLOR_0", "COLOR_1", "NORMAL", "POSITION", "TANGENT", "TEXCOORD_0", "TEXCOORD_1", "TEXCOORD_2", "_WEAR"}
	if got := slices.Sorted(func(yield func(string) bool) {
		for k := range attrs {
			if !yield(k) {
				return
			}
		}
	}); !slices.Equal(got, want) {
		t.Fatalf("attributes %v, want %v", got, want)
	}
	positions := map[int]bool{}
	for mi, m := range doc.Meshes {
		p := m.Primitives[0]
		positions[p.Attributes["POSITION"]] = true
		for _, name := range want {
			if name != "POSITION" && p.Attributes[name] != attrs[name] {
				t.Errorf("mesh %d %s is accessor %d, mesh 0's is %d", mi, name, p.Attributes[name], attrs[name])
			}
		}
		if p.Indices == nil || *p.Indices != *doc.Meshes[0].Primitives[0].Indices {
			t.Errorf("mesh %d indices %v, want mesh 0's accessor %d", mi, p.Indices, *doc.Meshes[0].Primitives[0].Indices)
		}
	}
	if len(positions) != 3 {
		t.Fatalf("POSITION accessors %v, want 3 distinct", positions)
	}
	// Three POSITIONs, the eight shared attributes and the shared indices; writing each mesh's own copies took 30.
	if len(doc.Accessors) != 3+8+1 {
		t.Fatalf("%d accessors, want 12", len(doc.Accessors))
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	for mi, m := range meshes {
		p := loaded.Meshes[mi].Primitives[0]
		if !slices.Equal(p.Positions, m.Positions) || !slices.Equal(p.Normals, m.Normals) || !slices.Equal(p.TexCoords0, m.UVs) || !slices.Equal(p.Indices, m.Indices) {
			t.Fatalf("mesh %d loads back as %+v", mi, p)
		}
	}
}

// TestExportGLBSharesIdenticalLineIndices checks that two code-built line drawables with different positions share their index accessor (#5036).
func TestExportGLBSharesIdenticalLineIndices(t *testing.T) {
	mat := scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1, Unlit: true}
	line := func(name string, y float32) *scenemodel.LineDrawable {
		return &scenemodel.LineDrawable{Node: scene3d.NewNode(name), Object: name, Material: mat, Mesh: render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{Y: y}, {X: 1, Y: y}, {X: 1, Y: y + 1}},
			Indices:   []uint32{0, 1, 1, 2},
		}}
	}
	built := &scenemodel.Built{Lines: []*scenemodel.LineDrawable{line("l1", 0), line("l2", 5)}}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	validateGLBSpec(t, data)
	doc := readSharedAccessorDoc(t, data)
	var idx, pos []int
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			if p.Indices == nil {
				t.Fatalf("mesh %q primitive has no indices", m.Name)
			}
			idx = append(idx, *p.Indices)
			pos = append(pos, p.Attributes["POSITION"])
		}
	}
	if len(idx) != 2 || idx[0] != idx[1] || pos[0] == pos[1] {
		t.Fatalf("line indices %v and positions %v, want one index accessor and two position accessors", idx, pos)
	}
}

// TestExportGLBKeepsDistinctGeometryAccessors checks that attributes differing in a single bit, and accessors with the same bytes but different bounds, stay separate accessors (#5036).
func TestExportGLBKeepsDistinctGeometryAccessors(t *testing.T) {
	a, b := sharedTopologyMesh(1), sharedTopologyMesh(2)
	// One ULP in one UV component, and a normal whose bytes equal a's POSITION, which has min and max.
	b.UVs = slices.Clone(b.UVs)
	b.UVs[3].Y = math.Nextafter32(1, 2)
	a.Positions = []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}}
	a.Indices = []uint32{0, 1, 2}
	built, _ := sharedTopologyBuilt(a, b)
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	doc := readSharedAccessorDoc(t, data)
	pa, pb := doc.Meshes[0].Primitives[0], doc.Meshes[1].Primitives[0]
	if pa.Attributes["TEXCOORD_0"] == pb.Attributes["TEXCOORD_0"] {
		t.Error("TEXCOORD_0 differing by one ULP share an accessor")
	}
	if pa.Attributes["POSITION"] == pa.Attributes["NORMAL"] {
		t.Error("POSITION and NORMAL with the same bytes share an accessor, dropping or adding bounds")
	}
	if *pa.Indices == *pb.Indices {
		t.Error("index lists of different lengths share an accessor")
	}
	if pa.Attributes["TEXCOORD_1"] != pb.Attributes["TEXCOORD_1"] || pa.Attributes["NORMAL"] != pb.Attributes["NORMAL"] {
		t.Error("identical TEXCOORD_1 or NORMAL arrays are not shared beside the distinct ones")
	}
}
