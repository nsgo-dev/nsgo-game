package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// uvSetQuad returns a quad in the XZ plane whose UV set s (TEXCOORD_s) holds (s + i/8, 1 - i/4) at vertex i, for each s in sets; set 0 fills UVs, set 1 UV2s and set 2 and up ExtraUVs[s-2].
func uvSetQuad(sets ...int) render3d.Mesh {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Z: 1}, {X: 1, Z: 1}, {X: 1, Z: -1}, {X: -1, Z: -1}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	for _, s := range sets {
		uv := make([]math3d.Vec2, 4)
		for i := range uv {
			uv[i] = math3d.Vec2{X: float32(s) + float32(i)/8, Y: 1 - float32(i)/4}
		}
		switch s {
		case 0:
			m.UVs = uv
		case 1:
			m.UV2s = uv
		default:
			for len(m.ExtraUVs) < s-1 {
				m.ExtraUVs = append(m.ExtraUVs, nil)
			}
			m.ExtraUVs[s-2] = uv
		}
	}
	return m
}

// uvSetsBuilt is a scene of one drawable named object whose single part has mesh.
func uvSetsBuilt(object string, mesh render3d.Mesh, lods ...scenemodel.PartLOD) *scenemodel.Built {
	return &scenemodel.Built{Drawables: []*scenemodel.Drawable{{
		Node:   scene3d.NewNode(object),
		Object: object,
		Parts: []scenemodel.Part{{
			Mesh:     mesh,
			MeshID:   1,
			Material: scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1},
			LODs:     lods,
		}},
	}}}
}

// glbAttributeBytes returns the raw bytes the accessor of the first primitive's attribute name reads from the GLB's BIN chunk, or nil when the primitive has no such attribute.
func glbAttributeBytes(t *testing.T, data []byte, name string) []byte {
	t.Helper()
	js := parseExportedGLBJSON(t, data)
	jsonLen := int(binary.LittleEndian.Uint32(data[12:16]))
	binStart := 20 + jsonLen + 8
	attrs := js["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	idx, ok := attrs[name]
	if !ok {
		return nil
	}
	acc := js["accessors"].([]any)[int(idx.(float64))].(map[string]any)
	view := js["bufferViews"].([]any)[int(acc["bufferView"].(float64))].(map[string]any)
	off, n := int(view["byteOffset"].(float64)), int(view["byteLength"].(float64))
	return data[binStart+off : binStart+off+n]
}

// TestExportGLBWritesExtraUVSets exports a mesh with three UV sets: TEXCOORD_0 to TEXCOORD_2 come back from gltf.Load with the mesh's values, and building a scene from the written GLB and exporting it again writes the three sets byte for byte (#4075).
func TestExportGLBWritesExtraUVSets(t *testing.T) {
	mesh := uvSetQuad(0, 1, 2)
	var report scenemodel.ExportReport
	data := exportBytes(t, uvSetsBuilt("quad", mesh), scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("skipped %+v, want nothing", report.Skipped)
	}
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := loaded.Meshes[0].Primitives[0]
	want := [][]math3d.Vec2{mesh.UVs, mesh.UV2s, mesh.ExtraUVs[0]}
	if len(prim.TexCoords) != len(want) {
		t.Fatalf("loaded %d UV sets, want %d", len(prim.TexCoords), len(want))
	}
	for s := range want {
		if !slices.Equal(prim.TexCoords[s], want[s]) {
			t.Fatalf("TEXCOORD_%d = %v, want %v", s, prim.TexCoords[s], want[s])
		}
	}
	js := parseExportedGLBJSON(t, data)
	attrs := js["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	acc := js["accessors"].([]any)[int(attrs["TEXCOORD_2"].(float64))].(map[string]any)
	if acc["type"] != "VEC2" || acc["componentType"] != float64(gltf.ComponentFloat) || acc["count"] != float64(4) {
		t.Fatalf("TEXCOORD_2 accessor = %v, want 4 FLOAT VEC2", acc)
	}

	fsys := fstest.MapFS{"models/quad.glb": {Data: data}}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: quad\n        model: models/quad.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	if got := built.Drawables[0].Parts[0].Mesh.ExtraUVs; len(got) != 1 || !slices.Equal(got[0], mesh.ExtraUVs[0]) {
		t.Fatalf("built ExtraUVs = %v, want [%v]", got, mesh.ExtraUVs[0])
	}
	again := exportBytes(t, built, scenemodel.ExportOptions{})
	for s := range want {
		name := fmt.Sprintf("TEXCOORD_%d", s)
		first, second := glbAttributeBytes(t, data, name), glbAttributeBytes(t, again, name)
		if len(first) == 0 || !bytes.Equal(first, second) {
			t.Fatalf("%s after a load and export = %x, want %x", name, second, first)
		}
	}
}

// TestExportGLBReportsExtraUVSetGaps checks that an extra UV set is left out and reported as "extra_uv_set" when a lower-numbered set is missing, since glTF numbers TEXCOORD_n without gaps, that a coarser LOD level lacking a set its level 0 writes is reported, and that parts sharing a MeshID with different extra UVs get their own accessors (#4075).
func TestExportGLBReportsExtraUVSetGaps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mesh    render3d.Mesh
		written []string
		missing string
	}{
		{"no second set", uvSetQuad(0, 2), []string{"TEXCOORD_0"}, "TEXCOORD_1"},
		{"no first set", uvSetQuad(1, 2), nil, "TEXCOORD_0"},
		{"no third set", uvSetQuad(0, 1, 3), []string{"TEXCOORD_0", "TEXCOORD_1"}, "TEXCOORD_2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var report scenemodel.ExportReport
			data := exportBytes(t, uvSetsBuilt("quad", tc.mesh), scenemodel.ExportOptions{Report: &report})
			validateGLBSpec(t, data)
			if _, err := gltf.Load(data, nil); err != nil {
				t.Fatal(err)
			}
			for s := range 4 {
				name := fmt.Sprintf("TEXCOORD_%d", s)
				if got := glbAttributeBytes(t, data, name) != nil; got != slices.Contains(tc.written, name) {
					t.Fatalf("%s written = %v, want only %v", name, got, tc.written)
				}
			}
			i := slices.IndexFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool { return s.Kind == "extra_uv_set" })
			if i < 0 || report.Skipped[i].Target != "quad" || !strings.Contains(report.Skipped[i].Detail, "no "+tc.missing) {
				t.Fatalf("skipped %+v, want an extra_uv_set entry for quad naming %s", report.Skipped, tc.missing)
			}
		})
	}

	var report scenemodel.ExportReport
	lods := []scenemodel.PartLOD{{Mesh: uvSetQuad(0, 1, 2), MeshID: 1, MinScreenRatio: 0.5}, {Mesh: uvSetQuad(0, 1), MeshID: 2}}
	exportBytes(t, uvSetsBuilt("quad", uvSetQuad(0, 1, 2), lods...), scenemodel.ExportOptions{LODs: true, Report: &report})
	if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool {
		return s.Kind == "extra_uv_set" && s.Target == "quad" && strings.Contains(s.Detail, "LOD level 1 has no TEXCOORD_2")
	}) {
		t.Fatalf("skipped %+v, want the LOD level without TEXCOORD_2 reported", report.Skipped)
	}
	report = scenemodel.ExportReport{}
	lods[1].Mesh = uvSetQuad(0, 1, 2)
	exportBytes(t, uvSetsBuilt("quad", uvSetQuad(0, 1, 2), lods...), scenemodel.ExportOptions{LODs: true, Report: &report})
	if slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool { return s.Kind == "extra_uv_set" }) {
		t.Fatalf("skipped %+v, want nothing for a LOD level with every set", report.Skipped)
	}

	shared := uvSetsBuilt("a", uvSetQuad(0, 1, 2))
	other := uvSetQuad(0, 1, 2)
	other.ExtraUVs[0][0].X = 7
	shared.Drawables = append(shared.Drawables, uvSetsBuilt("b", other).Drawables...)
	loaded, err := gltf.Load(exportBytes(t, shared, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want one per part's extra UVs", len(loaded.Meshes))
	}
	for _, n := range loaded.Nodes {
		want := uvSetQuad(0, 1, 2).ExtraUVs[0]
		if n.Name == "b" {
			want = other.ExtraUVs[0]
		}
		if got := loaded.Meshes[n.Mesh].Primitives[0].TexCoords[2]; !slices.Equal(got, want) {
			t.Fatalf("node %q TEXCOORD_2 = %v, want %v", n.Name, got, want)
		}
	}
}
