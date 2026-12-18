package gltf_test

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func TestParseLODNodeName(t *testing.T) {
	cases := []struct {
		name     string
		wantBase string
		wantLv   int
		wantOK   bool
	}{
		{"Tree_LOD0", "Tree", 0, true},
		{"Tree_LOD1", "Tree", 1, true},
		{"Tree_LOD2", "Tree", 2, true},
		{"Tree_lod1", "Tree", 1, true},
		{"Oak_Branch_LOD3", "Oak_Branch", 3, true},
		{"Rock_LOD1.001", "Rock", 1, true},
		{"  House_LOD2  ", "House", 2, true},
		{"Tree", "", 0, false},
		{"_LOD1", "", 0, false},
		{"Tree_LOD", "", 0, false},
		{"Tree_LODx", "", 0, false},
		{"Tree_LOD-1", "", 0, false},
		{"Tree_LOD1_extra", "", 0, false},
		{"", "", 0, false},
	}
	for _, tc := range cases {
		base, lv, ok := gltf.ParseLODNodeName(tc.name)
		if base != tc.wantBase || lv != tc.wantLv || ok != tc.wantOK {
			t.Errorf("ParseLODNodeName(%q) = (%q, %d, %v), want (%q, %d, %v)",
				tc.name, base, lv, ok, tc.wantBase, tc.wantLv, tc.wantOK)
		}
	}
}

func packMinimalGLB(jsonChunk []byte) []byte {
	padded := append([]byte(nil), jsonChunk...)
	for len(padded)%4 != 0 {
		padded = append(padded, ' ')
	}
	total := uint32(12 + 8 + len(padded))
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, total)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(padded)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A)) // "JSON"
	out.Write(padded)
	return out.Bytes()
}

func TestLoadMSFTLOD(t *testing.T) {
	raw := []byte(`{
		"asset":{"version":"2.0"},
		"extensionsUsed":["MSFT_lod"],
		"extensionsRequired":["MSFT_lod"],
		"scenes":[{"nodes":[0,3]}],
		"scene":0,
		"nodes":[
			{"name":"Body","extensions":{"MSFT_lod":{"ids":[1,2]}},"extras":{"MSFT_screencoverage":[0.5,0.2,0.01]}},
			{"name":"Body_Low1"},
			{"name":"Body_Low2"},
			{"name":"Face","extensions":{"MSFT_lod":{"ids":[4,5]}},"extras":"non-object-extra"},
			{"name":"Face_Low1"},
			{"name":"Face_Low2"}
		]
	}`)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"gltf", raw},
		{"glb", packMinimalGLB(raw)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gltf.Load(tc.data, nil)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !slices.Equal(doc.Nodes[0].LODs, []int{1, 2}) {
				t.Fatalf("Body LODs = %v, want [1 2]", doc.Nodes[0].LODs)
			}
			if !slices.Equal(doc.Nodes[0].LODScreenCoverage, []float32{0.5, 0.2, 0.01}) {
				t.Fatalf("Body LODScreenCoverage = %v, want [0.5 0.2 0.01]", doc.Nodes[0].LODScreenCoverage)
			}
			if !slices.Equal(doc.Nodes[3].LODs, []int{4, 5}) {
				t.Fatalf("Face LODs = %v, want [4 5]", doc.Nodes[3].LODs)
			}
			if len(doc.Nodes[3].LODScreenCoverage) != 0 {
				t.Fatalf("Face LODScreenCoverage = %v, want empty", doc.Nodes[3].LODScreenCoverage)
			}
			for _, idx := range []int{1, 2, 4, 5} {
				if len(doc.Nodes[idx].LODs) != 0 {
					t.Fatalf("alternate node %d LODs = %v, want empty", idx, doc.Nodes[idx].LODs)
				}
			}
		})
	}
}

func TestLoadMSFTLODValidation(t *testing.T) {
	tests := []struct {
		name string
		node string
		want string
	}{
		{"non-object extension", `{"extensions":{"MSFT_lod":[1]}}`, "nodes[0].extensions.MSFT_lod"},
		{"empty ids", `{"extensions":{"MSFT_lod":{"ids":[]}}}`, "nodes[0].extensions.MSFT_lod.ids"},
		{"missing ids", `{"extensions":{"MSFT_lod":{}}}`, "nodes[0].extensions.MSFT_lod.ids"},
		{"null id entry", `{"extensions":{"MSFT_lod":{"ids":[null]}}}`, "nodes[0].extensions.MSFT_lod.ids[0]"},
		{"out of range id", `{"extensions":{"MSFT_lod":{"ids":[5]}}}`, "nodes[0].extensions.MSFT_lod.ids[0]"},
		{"negative id", `{"extensions":{"MSFT_lod":{"ids":[-1]}}}`, "nodes[0].extensions.MSFT_lod.ids[0]"},
		{"self reference", `{"extensions":{"MSFT_lod":{"ids":[0]}}}`, "nodes[0].extensions.MSFT_lod.ids[0]"},
		{"duplicate id", `{"extensions":{"MSFT_lod":{"ids":[1,1]}}}`, "nodes[0].extensions.MSFT_lod.ids[1]"},
		{"bad screencoverage type", `{"extensions":{"MSFT_lod":{"ids":[1]}},"extras":{"MSFT_screencoverage":"bad"}}`, "nodes[0].extras.MSFT_screencoverage"},
		{"null screencoverage entry", `{"extensions":{"MSFT_lod":{"ids":[1]}},"extras":{"MSFT_screencoverage":[0.5,null]}}`, "nodes[0].extras.MSFT_screencoverage[1]"},
		{"negative screencoverage", `{"extensions":{"MSFT_lod":{"ids":[1]}},"extras":{"MSFT_screencoverage":[-0.1]}}`, "nodes[0].extras.MSFT_screencoverage[0]"},
		{"screencoverage above 1", `{"extensions":{"MSFT_lod":{"ids":[1]}},"extras":{"MSFT_screencoverage":[1.2]}}`, "nodes[0].extras.MSFT_screencoverage[0]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"asset":{"version":"2.0"},"nodes":[` + tc.node + `,{"name":"Alt"}]}`)
			_, err := gltf.Load(data, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want path containing %q", err, tc.want)
			}
		})
	}
}
