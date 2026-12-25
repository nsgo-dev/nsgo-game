package scenemodel_test

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const roughnessPointer = "/materials/0/pbrMetallicRoughness/roughnessFactor"

// exportedPointerSamplers returns, for each pointer channel of the first animation in the GLB JSON doc, its sampler's interpolation and its output accessor's componentType, type, count and normalized flag, with the input accessor's count, keyed by pointer.
func exportedPointerSamplers(t *testing.T, doc map[string]any) map[string]map[string]any {
	t.Helper()
	anim := doc["animations"].([]any)[0].(map[string]any)
	samplers := anim["samplers"].([]any)
	accessors := doc["accessors"].([]any)
	out := map[string]map[string]any{}
	for _, c := range anim["channels"].([]any) {
		ch := c.(map[string]any)
		target := ch["target"].(map[string]any)
		ext, ok := target["extensions"].(map[string]any)
		if !ok {
			continue
		}
		ptr := ext["KHR_animation_pointer"].(map[string]any)["pointer"].(string)
		s := samplers[int(ch["sampler"].(float64))].(map[string]any)
		output := accessors[int(s["output"].(float64))].(map[string]any)
		input := accessors[int(s["input"].(float64))].(map[string]any)
		out[ptr] = map[string]any{
			"interpolation": s["interpolation"],
			"componentType": output["componentType"],
			"type":          output["type"],
			"count":         output["count"],
			"normalized":    output["normalized"],
			"inputCount":    input["count"],
		}
	}
	return out
}

// TestExportGLBVisibilityPointerWritesUnsignedByteStep checks that every KHR_node_visibility pointer track ExportGLB writes, whether named by a Target or a string, copied onto a moved skinned mesh or combined with a node's own track, has a STEP sampler and an unsigned byte SCALAR output holding 0 for a zero value and 1 for any other, one per key, as KHR_animation_pointer requires for a bool; a LINEAR source track keeps its key times and values and only becomes STEP, which is how glTF readers and Player already play it. A material pointer beside it keeps its FLOAT output and LINEAR sampler.
func TestExportGLBVisibilityPointerWritesUnsignedByteStep(t *testing.T) {
	built := buildSkinned(t)
	man := built.Objects["man"]
	cyl := findNode(t, man, "Cylinder")
	vis := func(times, values []float32, interp gltf.Interpolation) scenemodel.GLBPointerChannel {
		return scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{Node: man, Path: "extensions/KHR_node_visibility/visible"}, Times: times, Values: values, Interpolation: interp}
	}
	type want struct {
		times, values []float32
	}
	cases := []struct {
		name     string
		pointers []scenemodel.GLBPointerChannel
		// want maps the name of each node carrying a visibility track to the track it should hold.
		want map[string]want
	}{
		{
			name:     "target step",
			pointers: []scenemodel.GLBPointerChannel{vis(nil, []float32{1, 0, 1}, gltf.InterpolationStep)},
			want:     map[string]want{"man": {[]float32{0, 1, 2}, []float32{1, 0, 1}}, "Cylinder": {[]float32{0, 1, 2}, []float32{1, 0, 1}}},
		},
		{
			name:     "target linear",
			pointers: []scenemodel.GLBPointerChannel{vis(nil, []float32{1, 0.25, 0}, gltf.InterpolationLinear)},
			want:     map[string]want{"man": {[]float32{0, 1, 2}, []float32{1, 1, 0}}, "Cylinder": {[]float32{0, 1, 2}, []float32{1, 1, 0}}},
		},
		{
			name:     "target default interpolation",
			pointers: []scenemodel.GLBPointerChannel{vis([]float32{0, 0.5}, []float32{-2, 0}, "")},
			want:     map[string]want{"man": {[]float32{0, 0.5}, []float32{1, 0}}, "Cylinder": {[]float32{0, 0.5}, []float32{1, 0}}},
		},
		{
			name: "combined with linear own track",
			pointers: []scenemodel.GLBPointerChannel{
				vis(nil, []float32{1, 0, 1}, gltf.InterpolationStep),
				{Target: &scenemodel.GLBPointerTarget{Node: cyl, Path: "extensions/KHR_node_visibility/visible"}, Times: []float32{0, 0.5}, Values: []float32{0, 3}, Interpolation: gltf.InterpolationLinear},
			},
			want: map[string]want{"man": {[]float32{0, 1, 2}, []float32{1, 0, 1}}, "Cylinder": {[]float32{0, 0.5, 1, 2}, []float32{0, 1, 0, 1}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1, 2}, Pointers: append(slices.Clone(tc.pointers),
				scenemodel.GLBPointerChannel{Pointer: roughnessPointer, Values: []float32{1, 0.5, 0}})}
			opts := scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}}
			data := exportBytes(t, built, opts)
			validateGLBSpec(t, data)
			samplers := exportedPointerSamplers(t, parseExportedGLBJSON(t, data))
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			got := map[string]bool{}
			var strs []scenemodel.GLBPointerChannel
			for _, p := range loaded.Animations[0].Pointers {
				s := samplers[p.Pointer]
				if p.Pointer == roughnessPointer {
					if s["componentType"] != float64(gltf.ComponentFloat) || s["interpolation"] != "LINEAR" {
						t.Errorf("roughness pointer sampler %v, want FLOAT output and LINEAR", s)
					}
					strs = append(strs, scenemodel.GLBPointerChannel{Pointer: p.Pointer, Values: p.Values})
					continue
				}
				name := loaded.Nodes[pointerNodeIndex(t, p.Pointer)].Name
				w, ok := tc.want[name]
				if !ok || got[name] {
					t.Fatalf("unexpected visibility pointer %q on node %q", p.Pointer, name)
				}
				got[name] = true
				if s["componentType"] != float64(gltf.ComponentUnsignedByte) || s["type"] != "SCALAR" || s["normalized"] != nil || s["interpolation"] != "STEP" || s["count"] != s["inputCount"] {
					t.Errorf("visibility pointer %q sampler %v, want an unsigned byte SCALAR output, not normalized, one per key, and STEP", p.Pointer, s)
				}
				if !slices.Equal(p.Times, w.times) || !slices.Equal(p.Values, w.values) || p.Interpolation != gltf.InterpolationStep {
					t.Errorf("visibility pointer on %q = times %v values %v %s, want %v %v STEP", name, p.Times, p.Values, p.Interpolation, w.times, w.values)
				}
				strs = append(strs, scenemodel.GLBPointerChannel{Pointer: p.Pointer, Times: p.Times, Values: p.Values, Interpolation: gltf.InterpolationStep})
			}
			if len(got) != len(tc.want) {
				t.Fatalf("visibility pointers on %v, want %d nodes", got, len(tc.want))
			}

			// The written pointers fed back as strings export the same bytes.
			strsAnim := anim
			strsAnim.Pointers = strs
			opts.Animations = []scenemodel.GLBAnimation{strsAnim}
			if !bytes.Equal(exportBytes(t, built, opts), data) {
				t.Errorf("export with the written pointer strings differs")
			}
		})
	}

	t.Run("string linear", func(t *testing.T) {
		const ptr = "/nodes/0/extensions/KHR_node_visibility/visible"
		anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{{Pointer: ptr, Values: []float32{0.5, 0}}}}
		data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
		s := exportedPointerSamplers(t, parseExportedGLBJSON(t, data))[ptr]
		if s["componentType"] != float64(gltf.ComponentUnsignedByte) || s["type"] != "SCALAR" || s["interpolation"] != "STEP" {
			t.Errorf("string visibility pointer sampler %v, want an unsigned byte SCALAR output and STEP", s)
		}
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		if p := loaded.Animations[0].Pointers[0]; !slices.Equal(p.Values, []float32{1, 0}) {
			t.Errorf("string visibility pointer values %v, want [1 0]", p.Values)
		}
		if anim.Pointers[0].Interpolation != "" || anim.Pointers[0].Values[0] != 0.5 {
			t.Errorf("ExportGLB changed the caller's track to %+v", anim.Pointers[0])
		}
	})
}

// TestExportGLBVisibilityPointerLinearKeepsLiveToggleTimes checks that a LINEAR visibility track, which gltf.PointerChannel.Sample steps between keys, shows and hides the node at the same times once ExportGLB has written it as STEP: a node keyed 0 then 1 stays hidden until the second key.
func TestExportGLBVisibilityPointerLinearKeepsLiveToggleTimes(t *testing.T) {
	const ptr = "/nodes/0/extensions/KHR_node_visibility/visible"
	live := gltf.PointerChannel{Pointer: ptr, Interpolation: gltf.InterpolationLinear, Times: []float32{0.5, 1, 2, 3, 4}, Values: []float32{0, 1, 0.25, 0, -1}, Stride: 1}
	anim := scenemodel.GLBAnimation{Name: "hide", Times: live.Times, Pointers: []scenemodel.GLBPointerChannel{{Pointer: ptr, Values: live.Values, Interpolation: live.Interpolation}}}
	loaded, err := gltf.Load(exportBytes(t, buildSkinned(t), scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}}), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	written := &loaded.Animations[0].Pointers[0]
	for _, at := range []float32{0, 0.5, 0.75, 0.99, 1, 1.5, 2, 2.9, 3, 3.5, 4, 5} {
		l, w := live.Sample(at), written.Sample(at)
		if len(l) != 1 || len(w) != 1 || (l[0] != 0) != (w[0] != 0) {
			t.Errorf("at %v s the live track samples %v and the exported one %v, want the same visibility", at, l, w)
		}
	}
	if v := written.Sample(0.99); len(v) != 1 || v[0] != 0 {
		t.Errorf("exported track at 0.99 s = %v, want hidden until the key at 1 s", v)
	}
}

// TestExportGLBVisibilityPointerRefusesCubicSplineAndVectors checks that ExportGLB refuses a KHR_node_visibility track it cannot write as a STEP bool as given: a CUBICSPLINE track, whose tangents a STEP track cannot hold, one with a wrong number of values, and one holding NaN or an infinity, naming the track each time.
func TestExportGLBVisibilityPointerRefusesCubicSplineAndVectors(t *testing.T) {
	built := buildSkinned(t)
	man := built.Objects["man"]
	target := &scenemodel.GLBPointerTarget{Node: man, Path: "extensions/KHR_node_visibility/visible"}
	const ptr = "/nodes/0/extensions/KHR_node_visibility/visible"
	cases := []struct {
		name string
		p    scenemodel.GLBPointerChannel
		want string
	}{
		{"target cubic", scenemodel.GLBPointerChannel{Target: target, Values: []float32{0, 1, 0, 0, 0, 0}, Interpolation: gltf.InterpolationCubicSpline}, "CUBICSPLINE"},
		{"string cubic", scenemodel.GLBPointerChannel{Pointer: ptr, Values: []float32{0, 1, 0, 0, 0, 0}, Interpolation: gltf.InterpolationCubicSpline}, "CUBICSPLINE"},
		{"target vector", scenemodel.GLBPointerChannel{Target: target, Values: []float32{1, 1, 0, 0}, Interpolation: gltf.InterpolationStep}, "one value per key"},
		{"string vector", scenemodel.GLBPointerChannel{Pointer: ptr, Values: []float32{1, 1, 0, 0}, Interpolation: gltf.InterpolationStep}, "one value per key"},
		{"target cubic count", scenemodel.GLBPointerChannel{Target: target, Values: []float32{0, 1, 0, 0}, Interpolation: gltf.InterpolationCubicSpline}, "has 4 values for 2 times"},
		{"target count", scenemodel.GLBPointerChannel{Target: target, Values: []float32{1, 0, 1}}, "has 3 values for 2 times"},
		{"target NaN", scenemodel.GLBPointerChannel{Target: target, Values: []float32{1, float32(math.NaN())}}, "not finite"},
		{"string Inf", scenemodel.GLBPointerChannel{Pointer: ptr, Values: []float32{float32(math.Inf(-1)), 0}}, "not finite"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{tc.p}}
			err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "KHR_node_visibility") {
				t.Fatalf("ExportGLB = %v, want an error naming the visibility track and %q", err, tc.want)
			}
		})
	}
}

// TestExportGLBVisibilityPointerGolden pins an export holding a visibility track on RiggedSimple's object, its copy on the Cylinder mesh root combined with the Cylinder's own LINEAR track, and a material track, which Khronos glTF-Validator reports without errors or warnings.
func TestExportGLBVisibilityPointerGolden(t *testing.T) {
	built := buildSkinned(t)
	man := built.Objects["man"]
	cyl := findNode(t, man, "Cylinder")
	anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1, 2}, Pointers: []scenemodel.GLBPointerChannel{
		{Target: &scenemodel.GLBPointerTarget{Node: man, Path: "extensions/KHR_node_visibility/visible"}, Values: []float32{1, 0, 1}, Interpolation: gltf.InterpolationStep},
		{Target: &scenemodel.GLBPointerTarget{Node: cyl, Path: "extensions/KHR_node_visibility/visible"}, Times: []float32{0, 0.5}, Values: []float32{0, 1}, Interpolation: gltf.InterpolationLinear},
		{Pointer: roughnessPointer, Values: []float32{1, 0.5, 0}},
	}}
	checkAnimGolden(t, "anim_visibility.glb", exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}}))
}
