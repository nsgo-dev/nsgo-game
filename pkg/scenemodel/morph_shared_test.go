package scenemodel_test

import (
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// buildSharedMorphScene builds the two boxes of codeMorphSceneYAML and gives them targets whose deltas repeat: head's "smile" and twin's "smile" move different vertices with the same sparse normal deltas, head's "wide" and "tall" move every vertex differently with the same dense normal deltas, and both boxes have a "rest" target that moves nothing. It returns the targets set on head and on twin.
func buildSharedMorphScene(t *testing.T) (built *scenemodel.Built, headTargets, twinTargets []scenemodel.MorphTarget) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(codeMorphSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err = scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var head, twin *scenemodel.Drawable
	for _, d := range built.Drawables {
		switch d.Object {
		case "head":
			head = d
		case "twin":
			twin = d
		}
	}
	if head == nil || twin == nil || len(head.Parts) != 1 || len(twin.Parts) != 1 {
		t.Fatal("missing box drawables")
	}
	m := head.Parts[0].Mesh
	n := len(m.Positions)
	if n < 4 || n != len(twin.Parts[0].Mesh.Positions) {
		t.Fatalf("boxes have %d and %d vertices, want the same count of at least 4", n, len(twin.Parts[0].Mesh.Positions))
	}
	sparseN := make([]math3d.Vec3, n)
	sparseN[0] = math3d.Vec3{Z: 0.25}
	sparseN[1] = math3d.Vec3{X: -0.125}
	denseN := make([]math3d.Vec3, n)
	wide := make([]math3d.Vec3, n)
	tall := make([]math3d.Vec3, n)
	for i, p := range m.Positions {
		denseN[i] = math3d.Vec3{X: 0.125, Y: 0.25 * m.Normals[i].X}
		wide[i] = math3d.Vec3{X: p.X*0.5 + 0.0625}
		tall[i] = math3d.Vec3{Y: p.Y*0.5 + 0.0625}
	}
	headSmile := make([]math3d.Vec3, n)
	headSmile[0] = math3d.Vec3{Y: 0.5}
	twinSmile := make([]math3d.Vec3, n)
	twinSmile[1] = math3d.Vec3{Y: 0.25}
	headTargets = []scenemodel.MorphTarget{
		{Name: "smile", Positions: headSmile, Normals: sparseN},
		{Name: "wide", Positions: wide, Normals: denseN},
		{Name: "tall", Positions: tall, Normals: denseN},
		{Name: "rest", Positions: make([]math3d.Vec3, n)},
	}
	twinTargets = []scenemodel.MorphTarget{
		{Name: "smile", Positions: twinSmile, Normals: sparseN},
		{Name: "rest", Positions: make([]math3d.Vec3, n)},
	}
	if err := head.SetMorphTargets(0, headTargets); err != nil {
		t.Fatalf("SetMorphTargets(head): %v", err)
	}
	if err := twin.SetMorphTargets(0, twinTargets); err != nil {
		t.Fatalf("SetMorphTargets(twin): %v", err)
	}
	return built, headTargets, twinTargets
}

// TestExportGLBSharesIdenticalMorphDeltas checks byte-identical morph delta arrays are written once: two drawables with the same sparse NORMAL deltas, two targets with the same dense NORMAL deltas and two all-zero POSITION deltas each reference one accessor, no bufferView is left unreferenced, and re-importing reproduces every target exactly (#4111).
func TestExportGLBSharesIdenticalMorphDeltas(t *testing.T) {
	built, headTargets, twinTargets := buildSharedMorphScene(t)
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	validateGLBSpec(t, data)

	jsonLen := binary.LittleEndian.Uint32(data[12:16])
	var doc struct {
		Accessors   []sparseTestAccessor `json:"accessors"`
		BufferViews []json.RawMessage    `json:"bufferViews"`
		Images      []struct {
			BufferView *int `json:"bufferView"`
		} `json:"images"`
		Meshes []struct {
			Name       string `json:"name"`
			Primitives []struct {
				Attributes map[string]int   `json:"attributes"`
				Indices    *int             `json:"indices"`
				Targets    []map[string]int `json:"targets"`
			} `json:"primitives"`
		} `json:"meshes"`
	}
	if err := json.Unmarshal(data[20:20+jsonLen], &doc); err != nil {
		t.Fatal(err)
	}
	targets := map[string][]map[string]int{}
	for _, m := range doc.Meshes {
		if len(m.Primitives) != 1 {
			t.Fatalf("mesh %q has %d primitives, want 1", m.Name, len(m.Primitives))
		}
		targets[m.Name] = m.Primitives[0].Targets
	}
	head, twin := targets["head"], targets["twin"]
	if len(head) != len(headTargets) || len(twin) != len(twinTargets) {
		t.Fatalf("head has %d targets and twin %d, want %d and %d", len(head), len(twin), len(headTargets), len(twinTargets))
	}

	shared := []struct {
		label string
		a, b  int
	}{
		{"sparse NORMAL of head smile and twin smile", head[0]["NORMAL"], twin[0]["NORMAL"]},
		{"dense NORMAL of head wide and head tall", head[1]["NORMAL"], head[2]["NORMAL"]},
		{"zero POSITION of head rest and twin rest", head[3]["POSITION"], twin[1]["POSITION"]},
	}
	for _, s := range shared {
		if s.a != s.b {
			t.Errorf("%s use accessors %d and %d, want one", s.label, s.a, s.b)
		}
	}
	if a := doc.Accessors[head[0]["NORMAL"]]; a.Sparse == nil || a.BufferView != nil {
		t.Errorf("shared smile NORMAL accessor = %+v, want sparse", a)
	}
	if a := doc.Accessors[head[1]["NORMAL"]]; a.Sparse != nil || a.BufferView == nil {
		t.Errorf("shared wide NORMAL accessor = %+v, want dense", a)
	}
	distinct := map[int]bool{}
	for _, ts := range [][]map[string]int{head, twin} {
		for _, attrs := range ts {
			for _, ai := range attrs {
				distinct[ai] = true
			}
		}
	}
	// Positions: head smile, wide, tall, twin smile and the shared zero; normals: the shared sparse and dense ones.
	if len(distinct) != 7 {
		t.Errorf("targets reference %d distinct accessors, want 7", len(distinct))
	}

	used := make([]bool, len(doc.BufferViews))
	for _, a := range doc.Accessors {
		if a.BufferView != nil {
			used[*a.BufferView] = true
		}
		if a.Sparse != nil {
			used[a.Sparse.Indices.BufferView] = true
			used[a.Sparse.Values.BufferView] = true
		}
	}
	for _, img := range doc.Images {
		if img.BufferView != nil {
			used[*img.BufferView] = true
		}
	}
	for i, u := range used {
		if !u {
			t.Errorf("bufferView %d is not referenced", i)
		}
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]scenemodel.MorphTarget{"head": headTargets, "twin": twinTargets}
	for _, m := range loaded.Meshes {
		wt, ok := want[m.Name]
		if !ok {
			t.Fatalf("unexpected mesh %q", m.Name)
		}
		got := m.Primitives[0].Targets
		if len(got) != len(wt) {
			t.Fatalf("mesh %q loaded %d targets, want %d", m.Name, len(got), len(wt))
		}
		for ti, w := range wt {
			for v := range w.Positions {
				if got[ti].Positions[v] != w.Positions[v] {
					t.Fatalf("%s %s position delta %d = %v, want %v", m.Name, w.Name, v, got[ti].Positions[v], w.Positions[v])
				}
				if w.Normals != nil && got[ti].Normals[v] != w.Normals[v] {
					t.Fatalf("%s %s normal delta %d = %v, want %v", m.Name, w.Name, v, got[ti].Normals[v], w.Normals[v])
				}
			}
		}
	}
}

// TestExportGLBKeepsPositionDeltaBounds checks a POSITION delta whose bytes equal an earlier NORMAL delta's gets its own accessor with the min and max glTF requires of POSITION, instead of reusing the NORMAL accessor, which has none (#4111).
func TestExportGLBKeepsPositionDeltaBounds(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(codeMorphSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var head *scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == "head" {
			head = d
		}
	}
	if head == nil || len(head.Parts) != 1 {
		t.Fatal("missing head drawable")
	}
	m := head.Parts[0].Mesh
	n := len(m.Positions)
	shared := make([]math3d.Vec3, n)
	for i, p := range m.Positions {
		shared[i] = math3d.Vec3{X: p.X*0.5 + 0.0625, Z: 0.125}
	}
	if err := head.SetMorphTargets(0, []scenemodel.MorphTarget{
		{Name: "lift", Positions: make([]math3d.Vec3, n), Normals: shared},
		{Name: "wide", Positions: shared, Normals: shared},
	}); err != nil {
		t.Fatalf("SetMorphTargets: %v", err)
	}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	validateGLBSpec(t, data)

	jsonLen := binary.LittleEndian.Uint32(data[12:16])
	var out struct {
		Accessors []struct {
			Min []float32 `json:"min"`
			Max []float32 `json:"max"`
		} `json:"accessors"`
		Meshes []struct {
			Name       string `json:"name"`
			Primitives []struct {
				Targets []map[string]int `json:"targets"`
			} `json:"primitives"`
		} `json:"meshes"`
	}
	if err := json.Unmarshal(data[20:20+jsonLen], &out); err != nil {
		t.Fatal(err)
	}
	var targets []map[string]int
	for _, mesh := range out.Meshes {
		if mesh.Name == "head" {
			targets = mesh.Primitives[0].Targets
		}
	}
	if len(targets) != 2 {
		t.Fatalf("head has %d targets, want 2", len(targets))
	}
	if targets[0]["NORMAL"] != targets[1]["NORMAL"] {
		t.Errorf("lift and wide NORMAL use accessors %d and %d, want one", targets[0]["NORMAL"], targets[1]["NORMAL"])
	}
	if pos, nrm := targets[1]["POSITION"], targets[0]["NORMAL"]; pos == nrm {
		t.Errorf("wide POSITION reuses the NORMAL accessor %d", nrm)
	}
	for ti, attrs := range targets {
		if a := out.Accessors[attrs["POSITION"]]; len(a.Min) != 3 || len(a.Max) != 3 {
			t.Errorf("target %d POSITION accessor has min %v and max %v, want 3 components each", ti, a.Min, a.Max)
		}
	}
}
