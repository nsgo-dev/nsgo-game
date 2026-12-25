package gltf_test

import (
	"bytes"
	"encoding/json"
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

// TestPointerChannelSampleVisibilityCubicSteps checks that a visibility pointer keyed with CUBICSPLINE steps through the key values and never reads an in- or out-tangent: each key is in-tangent, value, out-tangent, and the tangents here are 7 so reading one would show.
func TestPointerChannelSampleVisibilityCubicSteps(t *testing.T) {
	p := gltf.PointerChannel{Pointer: visibilityPointer, Interpolation: gltf.InterpolationCubicSpline, Times: []float32{0, 1, 2}, Values: []float32{7, 1, 7, 7, 0, 7, 7, 1, 7}, Stride: 1}
	for _, tc := range []struct {
		at   float32
		want float32
	}{{0, 1}, {0.5, 1}, {0.999, 1}, {1, 0}, {1.5, 0}, {2, 1}, {3, 1}} {
		if got := p.Sample(tc.at); !slices.Equal(got, []float32{tc.want}) {
			t.Errorf("Sample(%v) = %v, want [%v]", tc.at, got, tc.want)
		}
	}
	p.Values = p.Values[:8]
	if got := p.Sample(0.5); got != nil {
		t.Errorf("Sample with a truncated key = %v, want nil", got)
	}
}

// TestIsNodeVisibilityPointerAllocs checks that IsNodeVisibilityPointer, which samplers call every frame, does not allocate.
func TestIsNodeVisibilityPointerAllocs(t *testing.T) {
	pointers := []string{visibilityPointer, "/nodes/12/extensions/KHR_node_visibility/visible", "/nodes/1/translation", "/materials/0/emissiveFactor"}
	if allocs := testing.AllocsPerRun(100, func() {
		for _, p := range pointers {
			_ = gltf.IsNodeVisibilityPointer(p)
		}
	}); allocs != 0 {
		t.Fatalf("IsNodeVisibilityPointer allocated %v times per run, want 0", allocs)
	}
	for p, want := range map[string]bool{
		visibilityPointer:                                   true,
		"/nodes/1/translation":                              false,
		"/nodes//extensions/KHR_node_visibility/visible":    false,
		"/nodes/1/2/extensions/KHR_node_visibility/visible": false,
		"/meshes/1/extensions/KHR_node_visibility/visible":  false,
	} {
		if got := gltf.IsNodeVisibilityPointer(p); got != want {
			t.Errorf("IsNodeVisibilityPointer(%q) = %v, want %v", p, got, want)
		}
	}
}

// TestLoadNodeVisibilityPointerOutputTypes loads a visibility pointer track keyed as FLOAT, as the exporter writes it today, and as UNSIGNED_BYTE with STEP, as KHR_animation_pointer specifies for a bool, and checks both read as 0 and 1 and hide the node between 1 s and 2 s.
func TestLoadNodeVisibilityPointerOutputTypes(t *testing.T) {
	for _, tc := range []struct {
		name          string
		componentType int
		interpolation string
		values        func(*bytes.Buffer) (int, int)
	}{
		{"float", 5126, "LINEAR", func(b *bytes.Buffer) (int, int) { return appendFloat32s(b, 1, 0, 1), 12 }},
		{"unsigned byte", 5121, "STEP", func(b *bytes.Buffer) (int, int) {
			off := b.Len()
			b.Write([]byte{1, 0, 1, 0})
			return off, 3
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bin bytes.Buffer
			timeOff := appendFloat32s(&bin, 0, 1, 2)
			valOff, valLen := tc.values(&bin)
			raw := map[string]any{
				"asset":          map[string]any{"version": "2.0"},
				"extensionsUsed": []string{"KHR_animation_pointer", "KHR_node_visibility"},
				"buffers":        []any{map[string]any{"byteLength": bin.Len()}},
				"bufferViews": []any{
					map[string]any{"buffer": 0, "byteOffset": timeOff, "byteLength": 12},
					map[string]any{"buffer": 0, "byteOffset": valOff, "byteLength": valLen},
				},
				"accessors": []any{
					map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "SCALAR", "min": []float32{0}, "max": []float32{2}},
					map[string]any{"bufferView": 1, "componentType": tc.componentType, "count": 3, "type": "SCALAR"},
				},
				"nodes": []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}},
				"animations": []any{map[string]any{
					"samplers": []any{map[string]any{"input": 0, "output": 1, "interpolation": tc.interpolation}},
					"channels": []any{map[string]any{"sampler": 0, "target": map[string]any{"path": "pointer", "extensions": map[string]any{"KHR_animation_pointer": map[string]any{"pointer": visibilityPointer}}}}},
				}},
			}
			jsonBytes, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := gltf.Load(buildGLB(jsonBytes, bin.Bytes()), nil)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if len(doc.Animations) != 1 || len(doc.Animations[0].Pointers) != 1 {
				t.Fatalf("animations = %+v, want one pointer track", doc.Animations)
			}
			if got := doc.Animations[0].Pointers[0].Values; !slices.Equal(got, []float32{1, 0, 1}) {
				t.Fatalf("values = %v, want [1 0 1]", got)
			}
			for _, at := range []struct {
				t      float32
				hidden bool
			}{{0.5, false}, {1.5, true}, {2.5, false}} {
				doc.Animations[0].Apply(doc, at.t)
				if doc.Nodes[1].Hidden != at.hidden {
					t.Errorf("Hidden at %v s = %v, want %v", at.t, doc.Nodes[1].Hidden, at.hidden)
				}
			}
		})
	}
}
