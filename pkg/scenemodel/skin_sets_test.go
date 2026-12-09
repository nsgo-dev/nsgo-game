package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// twoSetTriangle returns a glTF file of one triangle skinned to joints joint nodes, where every vertex has JOINTS_0/WEIGHTS_0 j0/w0 and JOINTS_1/WEIGHTS_1 j1/w1.
func twoSetTriangle(t *testing.T, joints int, j0 [4]byte, w0 [4]float32, j1 [4]byte, w1 [4]float32) []byte {
	t.Helper()
	var b bytes.Buffer
	le := func(v any) {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	le([9]float32{0, 0, 0, 1, 0, 0, 0, 1, 0}) // 0: POSITION, 36 bytes
	for range 3 {
		le(j0) // 36: JOINTS_0, 12 bytes
	}
	for range 3 {
		le(w0) // 48: WEIGHTS_0, 48 bytes
	}
	for range 3 {
		le(j1) // 96: JOINTS_1, 12 bytes
	}
	for range 3 {
		le(w1) // 108: WEIGHTS_1, 48 bytes
	}
	view := func(off, n int) map[string]any {
		return map[string]any{"buffer": 0, "byteOffset": off, "byteLength": n}
	}
	acc := func(view, ct int, typ string) map[string]any {
		return map[string]any{"bufferView": view, "componentType": ct, "count": 3, "type": typ}
	}
	pos := acc(0, 5126, "VEC3")
	pos["min"], pos["max"] = []float32{0, 0, 0}, []float32{1, 1, 0}
	nodes := []any{map[string]any{"mesh": 0, "skin": 0}}
	var jointNodes []any
	for i := range joints {
		nodes = append(nodes, map[string]any{"name": "j" + string(rune('0'+i))})
		jointNodes = append(jointNodes, i+1)
	}
	roots := make([]any, len(nodes))
	for i := range roots {
		roots[i] = i
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": b.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(b.Bytes())}},
		"bufferViews": []any{view(0, 36), view(36, 12), view(48, 48), view(96, 12), view(108, 48)},
		"accessors":   []any{pos, acc(1, 5121, "VEC4"), acc(2, 5126, "VEC4"), acc(3, 5121, "VEC4"), acc(4, 5126, "VEC4")},
		"meshes":      []any{map[string]any{"primitives": []any{map[string]any{"attributes": map[string]any{"POSITION": 0, "JOINTS_0": 1, "WEIGHTS_0": 2, "JOINTS_1": 3, "WEIGHTS_1": 4}}}}},
		"nodes":       nodes,
		"skins":       []any{map[string]any{"joints": jointNodes}},
		"scenes":      []any{map[string]any{"nodes": roots}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func buildTwoSet(t *testing.T, model []byte) *scenemodel.Built {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "tri", Model: "tri.gltf"}}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"tri.gltf": {Data: model}}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func skinnedParts(built *scenemodel.Built) []*scenemodel.PartSkin {
	var out []*scenemodel.PartSkin
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			if p.Skin != nil {
				out = append(out, p.Skin)
			}
		}
	}
	return out
}

// TestBuildKeepsDominantInfluenceFromSecondSet is #3676's repro: 30% of each vertex's weight on joint 0 in set 0 and 70% on joint 1 in set 1 keeps joint 1 as the dominant influence, and nothing is dropped.
func TestBuildKeepsDominantInfluenceFromSecondSet(t *testing.T) {
	built := buildTwoSet(t, twoSetTriangle(t, 2, [4]byte{}, [4]float32{0.3}, [4]byte{1}, [4]float32{0.7}))
	parts := skinnedParts(built)
	if len(parts) != 1 {
		t.Fatalf("%d skinned parts, want 1", len(parts))
	}
	for v, js := range parts[0].Joints {
		w := parts[0].Weights[v]
		if js[0] != 1 || math.Abs(float64(w.X-0.7)) > 1e-6 || js[1] != 0 || math.Abs(float64(w.Y-0.3)) > 1e-6 {
			t.Fatalf("vertex %d = %v %v, want joint 1 at 0.7 and joint 0 at 0.3", v, js, w)
		}
	}

	// Rotating joint 1 now moves the triangle.
	j1 := built.Objects["tri"].FindByName("j1")
	if j1 == nil {
		t.Fatal("no j1 node")
	}
	d := built.Drawables[0]
	before := d.Skin.JointMatrices(nil, d.Node)
	local := j1.Local
	local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1)
	j1.SetLocal(local)
	after := d.Skin.JointMatrices(nil, d.Node)
	if before[1] == after[1] {
		t.Fatal("rotating joint 1 did not change its joint matrix")
	}
	if l := built.Models["tri"].InfluenceLoss; l != (gltf.InfluenceLoss{}) {
		t.Fatalf("InfluenceLoss = %+v, want none for two influences", l)
	}
}

// TestBuildReportsDroppedInfluences checks that six influences per vertex keep the strongest four and report the rest on Model.InfluenceLoss.
func TestBuildReportsDroppedInfluences(t *testing.T) {
	built := buildTwoSet(t, twoSetTriangle(t, 6, [4]byte{0, 1, 2, 3}, [4]float32{0.1, 0.1, 0.2, 0.05}, [4]byte{4, 5}, [4]float32{0.4, 0.15}))
	l := built.Models["tri"].InfluenceLoss
	if l.Vertices != 3 || math.Abs(float64(l.MaxDropped-0.15)) > 1e-6 {
		t.Fatalf("InfluenceLoss = %+v, want 3 vertices with 0.15 dropped", l)
	}
	ps := skinnedParts(built)[0]
	if ps.Joints[0] != [4]uint16{4, 2, 5, 0} {
		t.Fatalf("vertex 0 joints = %v, want 4 2 5 0", ps.Joints[0])
	}
	w := ps.Weights[0]
	if sum := w.X + w.Y + w.Z + w.W; math.Abs(float64(sum-1)) > 1e-6 {
		t.Fatalf("weights %v sum to %v, want 1", w, sum)
	}
}
