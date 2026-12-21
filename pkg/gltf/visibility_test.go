package gltf_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func TestLoadNodeVisibility(t *testing.T) {
	raw := []byte(`{
		"asset":{"version":"2.0"},
		"extensionsUsed":["KHR_node_visibility"],
		"extensionsRequired":["KHR_node_visibility"],
		"scenes":[{"nodes":[0,2,3]}],
		"scene":0,
		"nodes":[
			{"name":"Cap","children":[1],"extensions":{"KHR_node_visibility":{"visible":false}},"extras":{"role":"cap","cut":"elbow"}},
			{"name":"CapChild"},
			{"name":"Arm","extensions":{"KHR_node_visibility":{"visible":true}}},
			{"name":"Default","extensions":{"KHR_node_visibility":{}}}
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
			want := []bool{true, false, false, false}
			for i, n := range doc.Nodes {
				if n.Hidden != want[i] {
					t.Errorf("node %d (%s) Hidden = %v, want %v", i, n.Name, n.Hidden, want[i])
				}
			}
			if got := string(doc.Nodes[0].Extras); got != `{"role":"cap","cut":"elbow"}` {
				t.Errorf("Cap extras = %s", got)
			}
		})
	}
}

func TestLoadNodeVisibilityValidation(t *testing.T) {
	tests := []struct {
		name string
		node string
		want string
	}{
		{"non-object extension", `{"extensions":{"KHR_node_visibility":false}}`, "nodes[0].extensions.KHR_node_visibility"},
		{"string visible", `{"extensions":{"KHR_node_visibility":{"visible":"false"}}}`, "nodes[0].extensions.KHR_node_visibility.visible"},
		{"number visible", `{"extensions":{"KHR_node_visibility":{"visible":0}}}`, "nodes[0].extensions.KHR_node_visibility.visible"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"asset":{"version":"2.0"},"nodes":[` + tc.node + `]}`)
			_, err := gltf.Load(data, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want path containing %q", err, tc.want)
			}
		})
	}
}
