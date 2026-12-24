package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// skinSetsGLTF returns a .gltf model with one triangle skinned to jointCount joints, every vertex carrying the JOINTS_n / WEIGHTS_n sets given (UNSIGNED_BYTE joints, FLOAT weights). drawn is the number of skinned nodes that draw the mesh.
func skinSetsGLTF(t *testing.T, jointCount, drawn int, joints [][4]byte, weights [][4]float32) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&buf, binary.LittleEndian, math.Float32bits(f))
	}
	views := []any{map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36}}
	accessors := []any{map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}}}
	attrs := map[string]any{"POSITION": 0}
	addView := func(b []byte) int {
		views = append(views, map[string]any{"buffer": 0, "byteOffset": buf.Len(), "byteLength": len(b)})
		buf.Write(b)
		return len(views) - 1
	}
	for set := range joints {
		var jb, wb []byte
		for range 3 {
			jb = append(jb, joints[set][:]...)
			for _, w := range weights[set] {
				wb = binary.LittleEndian.AppendUint32(wb, math.Float32bits(w))
			}
		}
		accessors = append(accessors, map[string]any{"bufferView": addView(jb), "componentType": 5121, "count": 3, "type": "VEC4"})
		attrs["JOINTS_"+string(rune('0'+set))] = len(accessors) - 1
		accessors = append(accessors, map[string]any{"bufferView": addView(wb), "componentType": 5126, "count": 3, "type": "VEC4"})
		attrs["WEIGHTS_"+string(rune('0'+set))] = len(accessors) - 1
	}
	var nodes, roots, skinJoints []any
	for j := range jointCount {
		nodes = append(nodes, map[string]any{"name": "J" + string(rune('0'+j))})
		roots = append(roots, j)
		skinJoints = append(skinJoints, j)
	}
	for d := range drawn {
		nodes = append(nodes, map[string]any{"name": "Body" + string(rune('0'+d)), "mesh": 0, "skin": 0})
		roots = append(roots, len(nodes)-1)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"meshes":      []any{map[string]any{"primitives": []any{map[string]any{"attributes": attrs}}}},
		"nodes":       nodes,
		"skins":       []any{map[string]any{"joints": skinJoints}},
		"scenes":      []any{map[string]any{"nodes": roots}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// buildSkinSetsModel loads data as models/rig.gltf and builds a scene with one object drawing it.
func buildSkinSetsModel(t *testing.T, data []byte) *scenemodel.Built {
	t.Helper()
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "rig", Model: "models/rig.gltf"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/rig.gltf": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func skinnedParts(built *scenemodel.Built) []scenemodel.Part {
	var parts []scenemodel.Part
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			if p.Skin != nil {
				parts = append(parts, p)
			}
		}
	}
	return parts
}

// TestBuildKeepsDominantInfluenceFromSecondSet is the repro of #3676: each vertex has 30% of its weight on joint 0 in set 0 and 70% on joint 1 in set 1, so joint 1 must stay the dominant influence and moving it must move the triangle.
func TestBuildKeepsDominantInfluenceFromSecondSet(t *testing.T) {
	built := buildSkinSetsModel(t, skinSetsGLTF(t, 2, 1, [][4]byte{{0, 0, 0, 0}, {1, 0, 0, 0}}, [][4]float32{{0.3}, {0.7}}))
	parts := skinnedParts(built)
	if len(parts) != 1 {
		t.Fatalf("%d skinned parts, want 1", len(parts))
	}
	ps := parts[0].Skin
	for v := range ps.Joints {
		if ps.Joints[v] != [4]uint16{1, 0, 0, 0} || !(math.Abs(float64(ps.Weights[v].X-0.7)) <= 1e-6) || !(math.Abs(float64(ps.Weights[v].Y-0.3)) <= 1e-6) {
			t.Errorf("vertex %d influences = %v %v, want joint 1 at 0.7 and joint 0 at 0.3", v, ps.Joints[v], ps.Weights[v])
		}
	}
	// Joint 1 moved one unit along X carries the vertex 0.7 units with it.
	mats := []math3d.Mat4{math3d.Mat4Identity(), math3d.Translate(math3d.Vec3{X: 1})}
	p, _ := render3d.SkinVertex(parts[0].Mesh.Positions[0], math3d.Vec3{}, ps.Joints[0], ps.Weights[0], mats)
	if want := parts[0].Mesh.Positions[0].X + 0.7; !(math.Abs(float64(p.X-want)) <= 1e-5) {
		t.Errorf("skinned vertex 0 x = %v, want %v", p.X, want)
	}
	if loss := built.Models["rig"].SkinInfluenceLoss; loss != (render3d.SkinInfluenceLoss{}) {
		t.Errorf("SkinInfluenceLoss = %+v, want none for two influences", loss)
	}
}

// TestBuildReportsDroppedSkinWeight checks that a model whose vertices have more than four non-zero influences reports the weight dropped on Model.SkinInfluenceLoss, counting a mesh drawn by two nodes once, and that four influences split over two sets report none (#3676).
func TestBuildReportsDroppedSkinWeight(t *testing.T) {
	built := buildSkinSetsModel(t, skinSetsGLTF(t, 6, 2,
		[][4]byte{{0, 1, 2, 3}, {4, 5, 0, 0}},
		[][4]float32{{0.05, 0.1, 0.15, 0.2}, {0.3, 0.2, 0, 0}}))
	loss := built.Models["rig"].SkinInfluenceLoss
	if loss.Vertices != 3 || !(math.Abs(float64(loss.MaxDropped-0.15)) <= 1e-6) {
		t.Errorf("SkinInfluenceLoss = %+v, want 3 vertices dropping 0.15", loss)
	}
	for _, p := range skinnedParts(built) {
		if p.Skin.Joints[0] != [4]uint16{4, 3, 5, 2} {
			t.Errorf("vertex 0 joints = %v, want the four largest [4 3 5 2]", p.Skin.Joints[0])
		}
	}

	built = buildSkinSetsModel(t, skinSetsGLTF(t, 4, 1,
		[][4]byte{{0, 1, 0, 0}, {2, 3, 0, 0}},
		[][4]float32{{0.4, 0.1, 0, 0}, {0.3, 0.2, 0, 0}}))
	if loss := built.Models["rig"].SkinInfluenceLoss; loss != (render3d.SkinInfluenceLoss{}) {
		t.Errorf("four influences: SkinInfluenceLoss = %+v, want none", loss)
	}
}
