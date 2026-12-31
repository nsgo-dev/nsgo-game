package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// facesFixtureGLB returns a GLB whose meshes, one per members value, are the same pentagon and quad with the extra primitive members given.
func facesFixtureGLB(t *testing.T, members ...map[string]any) []byte {
	t.Helper()
	var bin bytes.Buffer
	var views, accessors []any
	add := func(data any, component, count int, kind string, more map[string]any) int {
		start := bin.Len()
		if err := binary.Write(&bin, binary.LittleEndian, data); err != nil {
			t.Fatal(err)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": start, "byteLength": bin.Len() - start})
		acc := map[string]any{"bufferView": len(views) - 1, "componentType": component, "count": count, "type": kind}
		for k, v := range more {
			acc[k] = v
		}
		accessors = append(accessors, acc)
		return len(accessors) - 1
	}
	positions := []float32{0, 0, 0, 1, 0, 0, 1.5, 1, 0, 1, 2, 0, 0, 2, 0, 3, 0, 0, 4, 0, 0, 4, 1, 0, 3, 1, 0}
	add(positions, 5126, 9, "VEC3", map[string]any{"min": []float32{0, 0, 0}, "max": []float32{4, 2, 0}})
	add([]uint32{0, 1, 2, 0, 2, 3, 0, 3, 4, 5, 6, 7, 5, 7, 8}, 5125, 15, "SCALAR", nil)
	normals, weights := make([]float32, 27), make([]float32, 36)
	for v := range 9 {
		normals[3*v+2], weights[4*v] = 1, 1
	}
	add(normals, 5126, 9, "VEC3", map[string]any{"min": []float32{0, 0, 1}, "max": []float32{0, 0, 1}})
	add(make([]uint8, 36), 5121, 9, "VEC4", nil)
	add(weights, 5126, 9, "VEC4", nil)
	add([]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}, 5126, 1, "MAT4", nil)

	root := map[string]any{"asset": map[string]any{"version": "2.0"}, "scene": 0}
	nodes := []any{map[string]any{"name": "joint"}}
	roots := []int{0}
	var meshes []any
	for i, more := range members {
		prim := map[string]any{"attributes": map[string]int{"POSITION": 0, "NORMAL": 2}, "indices": 1}
		node := map[string]any{"name": fmt.Sprint("part", i), "mesh": i}
		for k, v := range more {
			if k == "skin" {
				node["skin"] = v
				prim["attributes"] = map[string]int{"POSITION": 0, "NORMAL": 2, "JOINTS_0": 3, "WEIGHTS_0": 4}
				root["skins"] = []any{map[string]any{"joints": []int{0}, "inverseBindMatrices": 5}}
				continue
			}
			prim[k] = v
		}
		meshes = append(meshes, map[string]any{"primitives": []any{prim}})
		nodes = append(nodes, node)
		roots = append(roots, i+1)
	}
	root["nodes"], root["meshes"], root["scenes"] = nodes, meshes, []any{map[string]any{"nodes": roots}}
	root["bufferViews"], root["accessors"] = views, accessors
	root["buffers"] = []any{map[string]any{"byteLength": bin.Len()}}
	doc, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := glb.Encode(doc, bin.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func buildModel(t *testing.T, data []byte) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: model\n        model: m.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func primitiveFaces(t *testing.T, data []byte) [][]uint32 {
	t.Helper()
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]uint32
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			out = append(out, p.Faces)
		}
	}
	return out
}

func faceRecord(runs ...int) map[string]any { return map[string]any{gltf.ExtrasFaces: runs} }

// TestExportGLBRoundTripFaces checks that the polygons of a model survive gltf.Load -> scenemodel.Build -> scenemodel.ExportGLB -> gltf.Load for static, morphed, skinned and flat-shaded primitives.
func TestExportGLBRoundTripFaces(t *testing.T) {
	want := []uint32{5, 4}
	for _, tc := range []struct {
		name    string
		members map[string]any
	}{
		{"static", map[string]any{"extras": faceRecord(5, 1, 4, 1)}},
		{"flat shaded", map[string]any{"extras": faceRecord(5, 1, 4, 1), "attributes": map[string]int{"POSITION": 0}}},
		{"morphed", map[string]any{"extras": faceRecord(5, 1, 4, 1), "targets": []any{map[string]int{"POSITION": 2}}}},
		{"morphed and flat shaded", map[string]any{"extras": faceRecord(5, 1, 4, 1), "attributes": map[string]int{"POSITION": 0}, "targets": []any{map[string]int{"POSITION": 2}}}},
		{"skinned", map[string]any{"extras": faceRecord(5, 1, 4, 1), "skin": 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildModel(t, facesFixtureGLB(t, tc.members))
			mesh := built.Drawables[0].Parts[0].Mesh
			if !mesh.FacesValid() || !slices.Equal(mesh.Faces, want) {
				t.Fatalf("built Faces = %v, want %v", mesh.Faces, want)
			}
			out := exportBytes(t, built, scenemodel.ExportOptions{})
			validateGLBSpec(t, out)
			if got := primitiveFaces(t, out); len(got) != 1 || !slices.Equal(got[0], want) {
				t.Fatalf("exported Faces = %v, want one primitive with %v", got, want)
			}
		})
	}
}

// Parts of one MeshID with the same vertices and triangles share accessors, and a mesh only when their polygons are the same too.
func TestExportGLBSeparatesFaces(t *testing.T) {
	record := map[string]any{"extras": faceRecord(5, 1, 4, 1)}
	built := buildModel(t, facesFixtureGLB(t, record, record, record, record))
	for i, faces := range [][]uint32{{5, 4}, nil, {7}, {5, 4}} {
		part := &built.Drawables[i].Parts[0]
		part.MeshID, part.Mesh.Faces = built.Drawables[0].Parts[0].MeshID, faces
	}
	out := exportBytes(t, built, scenemodel.ExportOptions{})
	want := [][]uint32{{5, 4}, nil, {7}}
	if got := primitiveFaces(t, out); !slices.EqualFunc(got, want, slices.Equal[[]uint32]) {
		t.Fatalf("exported Faces = %v, want %v", got, want)
	}
	doc, err := gltf.Load(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := doc.Meshes[0].Primitives[0].Attributes["POSITION"], doc.Meshes[1].Primitives[0].Attributes["POSITION"]; a != b {
		t.Fatalf("POSITION accessors %d and %d, want one shared", a, b)
	}
}

// Faces that no longer fit the triangles, as after an edit that replaced only the indices, and faces that are all triangles are not written.
func TestExportGLBOmitsFaces(t *testing.T) {
	plain := exportBytes(t, buildModel(t, facesFixtureGLB(t, nil)), scenemodel.ExportOptions{})
	for name, faces := range map[string][]uint32{"stale": {5, 5}, "triangles": {3, 3, 3, 3, 3}} {
		built := buildModel(t, facesFixtureGLB(t, nil))
		built.Drawables[0].Parts[0].Mesh.Faces = faces
		if out := exportBytes(t, built, scenemodel.ExportOptions{}); !bytes.Equal(out, plain) {
			t.Errorf("%s faces change the file: %v", name, primitiveFaces(t, out))
		}
	}
}

func TestExportGLBLODsKeepTheirFaces(t *testing.T) {
	built := buildModel(t, facesFixtureGLB(t, map[string]any{"extras": faceRecord(5, 1, 4, 1)}))
	part := &built.Drawables[0].Parts[0]
	coarse := part.Mesh
	coarse.Indices, coarse.Faces = coarse.Indices[:9], []uint32{5}
	part.LODs = []scenemodel.PartLOD{{Mesh: part.Mesh, MeshID: part.MeshID}, {Mesh: coarse, MeshID: part.MeshID + 1}}
	out := exportBytes(t, built, scenemodel.ExportOptions{LODs: true})
	want := [][]uint32{{5, 4}, {5}}
	if got := primitiveFaces(t, out); !slices.EqualFunc(got, want, slices.Equal[[]uint32]) {
		t.Fatalf("exported Faces = %v, want %v", got, want)
	}
}

// Envelope skinning bakes a model's vertices into world space, turning its triangles over under a mirroring scale, and keeps its polygons.
func TestEnvelopeSkinKeepsFaces(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: a
        children:
          - id: b
            x: 2
      - id: model
        scaleX: -1
        model: m.glb
        skin:
          joints: [a, b]
`))
	if err != nil {
		t.Fatal(err)
	}
	data := facesFixtureGLB(t, map[string]any{"extras": faceRecord(5, 1, 4, 1)})
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatal(err)
	}
	part := &built.Drawables[0].Parts[0]
	if part.Skin == nil || !part.Mesh.FacesValid() || !slices.Equal(part.Mesh.Faces, []uint32{5, 4}) {
		t.Fatalf("skin %v, Faces = %v, want a skinned part with [5 4]", part.Skin != nil, part.Mesh.Faces)
	}
}
