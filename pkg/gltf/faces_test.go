package gltf

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
)

func TestFacesExtrasRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		faces, runs []uint32
		tris        int
	}{
		{nil, nil, 4},
		{[]uint32{3, 3, 3}, nil, 3},
		{[]uint32{4, 4, 4, 4, 4, 4}, []uint32{4, 6}, 12},
		{[]uint32{3, 4, 4, 7, 3}, []uint32{3, 1, 4, 2, 7, 1, 3, 1}, 11},
	} {
		runs := EncodeFaces(tc.faces)
		if !slices.Equal(runs, tc.runs) {
			t.Fatalf("EncodeFaces(%v) = %v, want %v", tc.faces, runs, tc.runs)
		}
		if runs == nil {
			continue
		}
		extras, err := json.Marshal(map[string]any{"other": "kept", ExtrasFaces: runs})
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeFaces(extras, tc.tris); !slices.Equal(got, tc.faces) {
			t.Fatalf("decodeFaces(%s) = %v, want %v", extras, got, tc.faces)
		}
	}
}

// Extras that do not take exactly the primitive's triangles give no faces and no error, and huge counts allocate nothing.
func TestDecodeFacesDropsWhatDoesNotFit(t *testing.T) {
	for _, extras := range []string{
		``, `null`, `[4,6]`, `7`, `{}`, `{"nsgo_faces":null}`, `{"nsgo_faces":[]}`, `{"nsgo_faces":"4,6"}`, `{"nsgo_faces":{"4":6}}`,
		`{"nsgo_faces":[4]}`, `{"nsgo_faces":[4,6,3]}`, `{"nsgo_faces":[4,5]}`, `{"nsgo_faces":[4,7]}`, `{"nsgo_faces":[4,6,4,0]}`,
		`{"nsgo_faces":[2,1,4,6]}`, `{"nsgo_faces":[0,1,4,6]}`, `{"nsgo_faces":[4,-6]}`, `{"nsgo_faces":[4.5,6]}`, `{"nsgo_faces":[4,6.5]}`,
		`{"nsgo_faces":[4,4294967295]}`, `{"nsgo_faces":[4294967295,4294967295]}`, `{"nsgo_faces":[4,4294967296]}`, `{"nsgo_faces":[3,4294967295,14,1]}`,
	} {
		if got := decodeFaces(json.RawMessage(extras), 12); got != nil {
			t.Errorf("decodeFaces(%s) = %v, want none", extras, got)
		}
	}
}

func TestNgonFaces(t *testing.T) {
	for _, tc := range []struct {
		indices, want []uint32
	}{
		{[]uint32{0, 1, 2, 0, 2, 3}, []uint32{4}},
		{[]uint32{0, 1, 2, 0, 2, 3, 0, 3, 4, 5, 6, 7}, []uint32{5, 3}},
		// The next polygon starts with another vertex, as the extension asks.
		{[]uint32{0, 1, 2, 0, 2, 3, 3, 2, 5, 3, 5, 4}, []uint32{4, 4}},
		// Two triangles around one vertex that share no edge are no fan.
		{[]uint32{0, 1, 2, 0, 3, 4}, nil},
		{[]uint32{0, 1, 2, 2, 1, 3}, nil},
		{nil, nil},
	} {
		if got := ngonFaces(tc.indices); !slices.Equal(got, tc.want) {
			t.Errorf("ngonFaces(%v) = %v, want %v", tc.indices, got, tc.want)
		}
	}
}

// facesGLB returns a GLB of one primitive with these vertices and further members.
func facesGLB(t *testing.T, positions [][3]float32, indices []uint32, members map[string]any) []byte {
	t.Helper()
	var bin []byte
	lo, hi := positions[0], positions[0]
	for _, p := range positions {
		for k, v := range p {
			lo[k], hi[k] = min(lo[k], v), max(hi[k], v)
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
	}
	vertices := len(bin)
	views := []any{map[string]any{"buffer": 0, "byteLength": vertices, "target": 34962}}
	accessors := []any{map[string]any{"bufferView": 0, "componentType": 5126, "count": len(positions), "type": "VEC3", "min": lo, "max": hi}}
	prim := map[string]any{"attributes": map[string]int{"POSITION": 0}}
	if len(indices) > 0 {
		for _, i := range indices {
			bin = binary.LittleEndian.AppendUint32(bin, i)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": vertices, "byteLength": 4 * len(indices), "target": 34963})
		accessors = append(accessors, map[string]any{"bufferView": 1, "componentType": 5125, "count": len(indices), "type": "SCALAR"})
		prim["indices"] = 1
	}
	root := map[string]any{
		"asset": map[string]any{"version": "2.0"}, "scene": 0, "scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes": []any{map[string]any{"mesh": 0}}, "meshes": []any{map[string]any{"primitives": []any{prim}}},
		"accessors": accessors, "bufferViews": views, "buffers": []any{map[string]any{"byteLength": len(bin)}},
	}
	for k, v := range members {
		prim[k] = v
		if k == "extensions" {
			root["extensionsUsed"] = []string{extNgonEncoding}
		}
	}
	doc, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := glb.Encode(doc, bin)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

var pentagonAndQuad = [][3]float32{{0, 0, 0}, {1, 0, 0}, {1.5, 1, 0}, {1, 2, 0}, {0, 2, 0}, {3, 0, 0}, {4, 0, 0}, {4, 1, 0}, {3, 1, 0}}

func TestLoadPrimitiveFaces(t *testing.T) {
	indices := []uint32{0, 1, 2, 0, 2, 3, 0, 3, 4, 5, 6, 7, 5, 7, 8}
	corners := make([][3]float32, len(indices))
	for i, v := range indices {
		corners[i] = pentagonAndQuad[v]
	}
	extras := func(runs ...int) map[string]any { return map[string]any{ExtrasFaces: runs} }
	ngon := map[string]any{extNgonEncoding: map[string]any{}}
	for _, tc := range []struct {
		name    string
		flat    bool
		members map[string]any
		want    []uint32
	}{
		{"no record", false, nil, nil},
		{"extras", false, map[string]any{"extras": extras(5, 1, 4, 1)}, []uint32{5, 4}},
		{"extras without indices", true, map[string]any{"extras": extras(5, 1, 4, 1)}, []uint32{5, 4}},
		{"extras after an edit elsewhere", false, map[string]any{"extras": extras(5, 1, 4, 2)}, nil},
		{"FB_ngon_encoding", false, map[string]any{"extensions": ngon}, []uint32{5, 4}},
		{"both", false, map[string]any{"extensions": ngon, "extras": extras(4, 2, 3, 1)}, []uint32{4, 4, 3}},
		{"FB_ngon_encoding with stale extras", false, map[string]any{"extensions": ngon, "extras": extras(4, 9)}, []uint32{5, 4}},
		{"triangle strip", false, map[string]any{"mode": 5, "extras": extras(5, 1, 4, 1)}, nil},
		{"lines", false, map[string]any{"mode": 1, "extras": extras(5, 1, 4, 1)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, idx := pentagonAndQuad, indices
			if tc.flat {
				pos, idx = corners, nil
			}
			if tc.members["mode"] == 1 {
				idx = idx[:14]
			}
			doc, err := Load(facesGLB(t, pos, idx, tc.members), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := doc.Meshes[0].Primitives[0].Faces; !slices.Equal(got, tc.want) {
				t.Fatalf("Faces = %v, want %v", got, tc.want)
			}
		})
	}
}

// The index codec of meshopt keeps the order of the triangles, so the faces a file records still hold after CompressGLB.
func TestCompressGLBKeepsFaces(t *testing.T) {
	const n = 12
	var pos [][3]float32
	var idx []uint32
	for y := range n + 1 {
		for x := range n + 1 {
			pos = append(pos, [3]float32{float32(x), float32(y), float32((x * y) % 3)})
		}
	}
	for y := range n {
		for x := range n {
			a := uint32(y*(n+1) + x)
			idx = append(idx, a, a+1, a+n+2, a, a+n+2, a+n+1)
		}
	}
	src := facesGLB(t, pos, idx, map[string]any{"extras": map[string]any{ExtrasFaces: []int{4, n * n}}})
	for _, opts := range []MeshoptOptions{{}, {KHR: true}, {Lossless: true}} {
		packed, err := CompressGLB(src, opts)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Load(packed, nil)
		if err != nil {
			t.Fatal(err)
		}
		prim := doc.Meshes[0].Primitives[0]
		if len(prim.Faces) != n*n || prim.Faces[0] != 4 {
			t.Fatalf("%+v: %d faces, want %d quads", opts, len(prim.Faces), n*n)
		}
		for f := range prim.Faces {
			got, want := slices.Sorted(slices.Values(prim.Indices[6*f:6*f+6])), slices.Sorted(slices.Values(idx[6*f:6*f+6]))
			if !slices.Equal(got, want) {
				t.Fatalf("%+v: face %d is %v, want the corners of %v", opts, f, got, want)
			}
		}
	}
}

func TestLoadModelFSOBJFaces(t *testing.T) {
	const verts = "v 0 0 0\nv 1 0 0\nv 1 1 0\nv 0 1 0\nv 2 0 0\nv 2 1 0\nv 0.5 0.2 0\n"
	for _, tc := range []struct {
		name, src string
		want      [][]uint32
	}{
		{"triangles", "f 1 2 3\nf 1 3 4\n", [][]uint32{nil}},
		{"quads and a triangle", "f 1 2 3 4\nf 2 5 6\nf 2 6 3\n", [][]uint32{{4, 3, 3}}},
		{"concave pentagon", "f 1 7 2 3 4\n", [][]uint32{{5}}},
		{"quads per material", "mtllib m.mtl\nusemtl a\nf 1 2 3 4\nusemtl b\nf 2 5 6 3\nf 1 2 3\n", [][]uint32{{4}, {4, 3}}},
		{"flat and smooth", "s 1\nf 1 2 3 4\ns off\nf 2 5 6 3\n", [][]uint32{{4, 4}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := LoadModelFS(fstest.MapFS{"m.obj": {Data: []byte(verts + tc.src)}, "m.mtl": {Data: []byte("newmtl a\nnewmtl b\n")}}, "m.obj")
			if err != nil {
				t.Fatal(err)
			}
			var got [][]uint32
			for _, m := range doc.Meshes {
				for _, p := range m.Primitives {
					got = append(got, p.Faces)
				}
			}
			if !slices.EqualFunc(got, tc.want, slices.Equal[[]uint32]) {
				t.Fatalf("Faces = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoadPLYFaces(t *testing.T) {
	const src = "ply\nformat ascii 1.0\nelement vertex 7\nproperty float x\nproperty float y\nproperty float z\nelement face %d\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n1 1 0\n0 1 0\n2 0 0\n2 1 0\n0.5 0.2 0\n%s"
	for _, tc := range []struct {
		faces string
		want  []uint32
	}{
		{"3 0 1 2\n3 0 2 3\n", nil},
		{"3 0 1 2\n4 1 4 5 2\n5 0 6 1 2 3\n", []uint32{3, 4, 5}},
	} {
		doc, err := LoadPLY(strings.NewReader(fmt.Sprintf(src, strings.Count(tc.faces, "\n"), tc.faces)))
		if err != nil {
			t.Fatal(err)
		}
		if got := doc.Meshes[0].Primitives[0].Faces; !slices.Equal(got, tc.want) {
			t.Errorf("Faces = %v, want %v", got, tc.want)
		}
	}
}
