package gltf_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

const visibilityPointer = "/nodes/1/extensions/KHR_node_visibility/visible"

// TestSetPointerNodeVisibility checks that SetPointer writes a KHR_node_visibility visible pointer to Node.Hidden, reading 0 as false and any other value as true as KHR_animation_pointer converts a bool, and that it refuses a wrong value count, a node index out of range and a non-finite value without changing the node.
func TestSetPointerNodeVisibility(t *testing.T) {
	doc := &gltf.Document{Nodes: []gltf.Node{{Name: "a"}, {Name: "b"}}}
	for _, tc := range []struct {
		value  float32
		hidden bool
	}{{0, true}, {1, false}, {0, true}, {2, false}} {
		if !doc.SetPointer(visibilityPointer, []float32{tc.value}) {
			t.Fatalf("SetPointer(%v) = false, want true", tc.value)
		}
		if doc.Nodes[1].Hidden != tc.hidden || doc.Nodes[0].Hidden {
			t.Fatalf("after SetPointer(%v) Hidden = %v, %v; want false, %v", tc.value, doc.Nodes[0].Hidden, doc.Nodes[1].Hidden, tc.hidden)
		}
	}
	doc.Nodes[1].Hidden = true
	for _, tc := range []struct {
		pointer string
		values  []float32
	}{
		{visibilityPointer, nil},
		{visibilityPointer, []float32{1, 1}},
		{visibilityPointer, []float32{float32(math.NaN())}},
		{visibilityPointer, []float32{float32(math.Inf(1))}},
		{"/nodes/2/extensions/KHR_node_visibility/visible", []float32{1}},
		{"/nodes/1/extensions/KHR_node_visibility", []float32{1}},
		{"/nodes/1/extensions/KHR_node_visibility/hidden", []float32{1}},
		{"/nodes/1/extensions/OTHER_visibility/visible", []float32{1}},
	} {
		if doc.SetPointer(tc.pointer, tc.values) {
			t.Errorf("SetPointer(%q, %v) = true, want false", tc.pointer, tc.values)
		}
		if !doc.Nodes[1].Hidden || doc.Nodes[0].Hidden {
			t.Errorf("SetPointer(%q, %v) changed node visibility", tc.pointer, tc.values)
		}
	}
}

// TestPointerChannelSampleVisibilitySteps checks that a visibility pointer samples as STEP even when its sampler says LINEAR, since KHR_animation_pointer requires STEP for a bool, so it never reads an interpolated value between two keys.
func TestPointerChannelSampleVisibilitySteps(t *testing.T) {
	p := gltf.PointerChannel{Pointer: visibilityPointer, Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1, 2}, Values: []float32{1, 0, 1}, Stride: 1}
	for _, tc := range []struct {
		at   float32
		want float32
	}{{0, 1}, {0.5, 1}, {0.999, 1}, {1, 0}, {1.5, 0}, {2, 1}, {3, 1}} {
		if got := p.Sample(tc.at); !slices.Equal(got, []float32{tc.want}) {
			t.Errorf("Sample(%v) = %v, want [%v]", tc.at, got, tc.want)
		}
	}
	anim := gltf.Animation{Pointers: []gltf.PointerChannel{p}}
	doc := &gltf.Document{Nodes: []gltf.Node{{}, {}}}
	anim.Apply(doc, 1.25)
	if !doc.Nodes[1].Hidden {
		t.Fatal("Apply at 1.25 s left node 1 visible, want hidden")
	}
	anim.Apply(doc, 0.5)
	if doc.Nodes[1].Hidden {
		t.Fatal("Apply at 0.5 s left node 1 hidden, want visible")
	}
}
