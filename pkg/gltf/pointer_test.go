package gltf_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// pointerTrack is one animation channel of pointerGLB: a node path, or a KHR_animation_pointer when pointer is set, keyed at times 0, 1 and 2.
type pointerTrack struct {
	path    string
	pointer string
	typ     string
	values  []float32
}

// pointerGLB builds a GLB with a textured material, a spot light, a perspective camera and a skinned joint node, whose one animation carries tracks in order.
func pointerGLB(t *testing.T, tracks []pointerTrack, edit func(raw map[string]any)) []byte {
	t.Helper()
	var bin bytes.Buffer
	timeOff := appendFloat32s(&bin, 0, 1, 2)
	ibmOff := appendFloat32s(&bin, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1)
	views := []any{
		map[string]any{"buffer": 0, "byteOffset": timeOff, "byteLength": 12},
		map[string]any{"buffer": 0, "byteOffset": ibmOff, "byteLength": 64},
	}
	accessors := []any{
		map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "SCALAR", "min": []float32{0}, "max": []float32{2}},
		map[string]any{"bufferView": 1, "componentType": 5126, "count": 1, "type": "MAT4"},
	}
	var samplers, channels []any
	for i, tr := range tracks {
		off := appendFloat32s(&bin, tr.values...)
		views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": 4 * len(tr.values)})
		comps := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4, "MAT2": 4}[tr.typ]
		accessors = append(accessors, map[string]any{"bufferView": len(views) - 1, "componentType": 5126, "count": len(tr.values) / comps, "type": tr.typ})
		samplers = append(samplers, map[string]any{"input": 0, "output": len(accessors) - 1})
		target := map[string]any{"path": tr.path}
		if tr.pointer != "" {
			target["extensions"] = map[string]any{"KHR_animation_pointer": map[string]any{"pointer": tr.pointer}}
		}
		if tr.path != "pointer" {
			target["node"] = 0
		}
		channels = append(channels, map[string]any{"sampler": i, "target": target})
	}
	raw := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{"KHR_animation_pointer", "KHR_lights_punctual", "KHR_texture_transform"},
		"buffers":        []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews":    views,
		"accessors":      accessors,
		"samplers":       []any{map[string]any{}},
		"textures":       []any{map[string]any{"sampler": 0}},
		"materials": []any{map[string]any{
			"pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}},
			"extensions":           map[string]any{"KHR_materials_emissive_strength": map[string]any{"emissiveStrength": 2}},
		}},
		"extensions": map[string]any{"KHR_lights_punctual": map[string]any{"lights": []any{
			map[string]any{"type": "spot", "intensity": 1, "spot": map[string]any{"innerConeAngle": 0.1, "outerConeAngle": 0.5}},
		}}},
		"cameras": []any{map[string]any{"type": "perspective", "perspective": map[string]any{"yfov": 0.8, "znear": 0.1}}},
		"nodes": []any{
			map[string]any{"name": "Joint"},
			map[string]any{"name": "Cam", "camera": 0},
			map[string]any{"name": "Lamp", "extensions": map[string]any{"KHR_lights_punctual": map[string]any{"light": 0}}},
		},
		"skins":      []any{map[string]any{"joints": []int{0}, "inverseBindMatrices": 1}},
		"animations": []any{map[string]any{"name": "Glow", "samplers": samplers, "channels": channels}},
	}
	if edit != nil {
		edit(raw)
	}
	jsonBytes, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return buildGLB(jsonBytes, bin.Bytes())
}

var pointerTestTracks = []pointerTrack{
	{path: "pointer", pointer: "/materials/0/emissiveFactor", typ: "VEC3", values: []float32{0, 0, 0, 1, 0.5, 0, 0, 0, 1}},
	{path: "translation", typ: "VEC3", values: []float32{0, 0, 0, 2, 0, 0, 4, 0, 0}},
	{path: "pointer", pointer: "/materials/0/pbrMetallicRoughness/baseColorTexture/extensions/KHR_texture_transform/offset", typ: "VEC2", values: []float32{0, 0, 0.5, 0.25, 1, 0.5}},
	{path: "visibility", typ: "SCALAR", values: []float32{1, 0, 1}},
	{path: "pointer", pointer: "/extensions/KHR_lights_punctual/lights/0/intensity", typ: "SCALAR", values: []float32{1, 3, 5}},
	{path: "pointer", pointer: "/extensions/KHR_lights_punctual/lights/0/spot/outerConeAngle", typ: "SCALAR", values: []float32{0.5, 0.7, 0.9}},
	{path: "pointer", pointer: "/cameras/0/perspective/yfov", typ: "SCALAR", values: []float32{0.8, 1.0, 1.2}},
	{path: "pointer", pointer: "/materials/0/extensions/KHR_materials_emissive_strength/emissiveStrength", typ: "SCALAR", values: []float32{2, 4, 6}},
	{path: "pointer", pointer: "/materials/0/extensions/EXT_unknown/value", typ: "SCALAR", values: []float32{0, 1, 2}},
}

// TestLoadAnimationPointer loads a clip mixing a node track with KHR_animation_pointer tracks and an extension path Load does not read: the node track loads as it does alone, the pointer tracks keep their pointers and keys, and the unknown path is reported as skipped instead of failing the file (#4033).
func TestLoadAnimationPointer(t *testing.T) {
	doc, err := gltf.Load(pointerGLB(t, pointerTestTracks, nil), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	alone, err := gltf.Load(pointerGLB(t, pointerTestTracks[1:2], nil), nil)
	if err != nil {
		t.Fatalf("Load node-only clip: %v", err)
	}
	anim, want := doc.Animations[0], alone.Animations[0]
	if !reflect.DeepEqual(anim.Channels, want.Channels) || anim.Duration != want.Duration {
		t.Fatalf("node channels %+v (duration %v), want %+v (duration %v)", anim.Channels, anim.Duration, want.Channels, want.Duration)
	}
	if !reflect.DeepEqual(doc.Skins, alone.Skins) {
		t.Fatalf("skins %+v, want %+v", doc.Skins, alone.Skins)
	}
	if want := []gltf.SkippedChannel{{Channel: 3, Path: "visibility"}}; !reflect.DeepEqual(anim.Skipped, want) {
		t.Fatalf("Skipped = %+v, want %+v", anim.Skipped, want)
	}
	var pointers []string
	for i, p := range anim.Pointers {
		pointers = append(pointers, p.Pointer)
		if p.Interpolation != gltf.InterpolationLinear || len(p.Times) != 3 || len(p.Values) != 3*p.Stride {
			t.Fatalf("pointer %d = %+v", i, p)
		}
	}
	var wantPointers []string
	for _, tr := range pointerTestTracks {
		if tr.pointer != "" {
			wantPointers = append(wantPointers, tr.pointer)
		}
	}
	if !reflect.DeepEqual(pointers, wantPointers) {
		t.Fatalf("pointers %q, want %q", pointers, wantPointers)
	}
}

// TestAnimationPointerSampleAndApply samples the pointer tracks between keys and checks that Apply writes the keyed material, texture transform, light and camera values into the document and leaves an unknown property alone (#4033).
func TestAnimationPointerSampleAndApply(t *testing.T) {
	doc, err := gltf.Load(pointerGLB(t, pointerTestTracks, nil), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	anim := &doc.Animations[0]
	samples := anim.SamplePointers(0.5)
	wantSamples := [][]float32{{0.5, 0.25, 0}, {0.25, 0.125}, {2}, {0.6}, {0.9}, {3}, {0.5}}
	if len(samples) != len(wantSamples) {
		t.Fatalf("SamplePointers returned %d samples, want %d", len(samples), len(wantSamples))
	}
	for i, s := range samples {
		if s.Pointer != anim.Pointers[i].Pointer || !approxFloats(s.Values, wantSamples[i]) {
			t.Fatalf("sample %d = %+v, want %v", i, s, wantSamples[i])
		}
	}

	before := doc.Materials[0].Extensions["EXT_unknown"]
	anim.Apply(doc, 1.5)
	m := doc.Materials[0]
	if !m.EmissiveFactor.ApproxEqual(math3d.Vec3{X: 0.5, Y: 0.25, Z: 0.5}, 1e-6) {
		t.Errorf("EmissiveFactor = %v", m.EmissiveFactor)
	}
	if tr := m.BaseColorTexture.Transform; tr == nil || !approxFloats(tr.Offset[:], []float32{0.75, 0.375}) || tr.Scale != [2]float32{1, 1} {
		t.Errorf("base color texture transform = %+v", tr)
	}
	if s, err := m.EmissiveStrength(); err != nil || !math3d.ApproxEqual(s, 5, 1e-6) {
		t.Errorf("EmissiveStrength = %v, %v; want 5", s, err)
	}
	if l := doc.Lights[0]; !math3d.ApproxEqual(l.Intensity, 4, 1e-6) || !math3d.ApproxEqual(l.OuterCone, 0.8, 1e-6) || l.InnerCone != 0.1 {
		t.Errorf("light = %+v", l)
	}
	if c := doc.Cameras[0]; !math3d.ApproxEqual(c.YFOV, 1.1, 1e-6) || c.ZNear != 0.1 {
		t.Errorf("camera = %+v", c)
	}
	if got := doc.Nodes[0].Translation; !got.ApproxEqual(math3d.Vec3{X: 3}, 1e-6) {
		t.Errorf("node translation = %v", got)
	}
	if after := doc.Materials[0].Extensions["EXT_unknown"]; !bytes.Equal(before, after) {
		t.Errorf("unknown extension changed from %s to %s", before, after)
	}
}

// TestAnimationPointerNodeRotation checks that a pointer to a node's rotation is interpolated as a unit quaternion and applied to the node.
func TestAnimationPointerNodeRotation(t *testing.T) {
	const s = 0.70710677
	tracks := []pointerTrack{{path: "pointer", pointer: "/nodes/0/rotation", typ: "VEC4", values: []float32{0, 0, 0, 1, 0, 0, s, s, 0, 0, 1, 0}}}
	doc, err := gltf.Load(pointerGLB(t, tracks, nil), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := doc.Animations[0].Pointers[0].Sample(0.5)
	want := math3d.Quat{W: 1}.Slerp(math3d.Quat{Z: s, W: s}, 0.5)
	if !approxFloats(got, []float32{want.X, want.Y, want.Z, want.W}) {
		t.Fatalf("Sample(0.5) = %v, want %v", got, want)
	}
	doc.Animations[0].Apply(doc, 0.5)
	if r := doc.Nodes[0].Rotation; !approxFloats([]float32{r.X, r.Y, r.Z, r.W}, got) {
		t.Fatalf("node rotation = %v, want %v", r, got)
	}
}

// TestAnimationPointerNodeWeights checks that a pointer to a node's morph weights loads a SCALAR output holding every weight per key, as KHR_animation_pointer stores array properties, and applies the whole array.
func TestAnimationPointerNodeWeights(t *testing.T) {
	tracks := []pointerTrack{{path: "pointer", pointer: "/nodes/0/weights", typ: "SCALAR", values: []float32{0, 1, 1, 0, 0.5, 0.5}}}
	doc, err := gltf.Load(pointerGLB(t, tracks, nil), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	p := doc.Animations[0].Pointers[0]
	if p.Stride != 2 {
		t.Fatalf("Stride = %d, want 2", p.Stride)
	}
	got := p.Sample(0.5)
	if !approxFloats(got, []float32{0.5, 0.5}) {
		t.Fatalf("Sample(0.5) = %v, want [0.5 0.5]", got)
	}
	doc.Animations[0].Apply(doc, 0.5)
	if w := doc.Nodes[0].Weights; !approxFloats(w, got) {
		t.Fatalf("node weights = %v, want %v", w, got)
	}
}

// TestSetPointerNullEmissiveStrength checks that a material whose KHR_materials_emissive_strength payload is JSON null takes an animated strength instead of panicking.
func TestSetPointerNullEmissiveStrength(t *testing.T) {
	const name = "KHR_materials_emissive_strength"
	doc := &gltf.Document{Materials: []gltf.Material{{Extensions: map[string]json.RawMessage{name: json.RawMessage("null")}}}}
	if !doc.SetPointer("/materials/0/extensions/"+name+"/emissiveStrength", []float32{3}) {
		t.Fatal("SetPointer = false, want true")
	}
	if s, err := doc.Materials[0].EmissiveStrength(); err != nil || s != 3 {
		t.Fatalf("EmissiveStrength = %v, %v; want 3", s, err)
	}
}

// TestSetPointerRejects checks that SetPointer refuses properties it does not know, indices out of range and value counts that do not match, leaving the document unchanged.
func TestSetPointerRejects(t *testing.T) {
	doc, err := gltf.Load(pointerGLB(t, pointerTestTracks[1:2], nil), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, tc := range []struct {
		pointer string
		values  []float32
	}{
		{"/materials/1/emissiveFactor", []float32{1, 1, 1}},
		{"/materials/0/emissiveFactor", []float32{1, 1}},
		{"/materials/00/emissiveFactor", []float32{1, 1, 1}},
		{"/materials/0/normalTexture/scale", []float32{2}},
		{"/cameras/0/orthographic/xmag", []float32{2}},
		{"/extensions/KHR_lights_punctual/lights/0/visible", []float32{0}},
		{"/nodes/0/matrix", []float32{1}},
		{"materials/0/emissiveFactor", []float32{1, 1, 1}},
	} {
		before, _ := json.Marshal(doc.Materials)
		if doc.SetPointer(tc.pointer, tc.values) {
			t.Errorf("SetPointer(%q, %v) = true, want false", tc.pointer, tc.values)
		}
		if after, _ := json.Marshal(doc.Materials); !bytes.Equal(before, after) {
			t.Errorf("SetPointer(%q) changed the materials", tc.pointer)
		}
	}
}

// TestLoadAnimationPointerErrors checks that malformed pointer targets still fail the load with an error naming the problem.
func TestLoadAnimationPointerErrors(t *testing.T) {
	scalar := []float32{0, 1, 2}
	for _, tc := range []struct {
		name   string
		tracks []pointerTrack
		edit   func(raw map[string]any)
		want   string
	}{
		{"no extension", []pointerTrack{{path: "pointer", typ: "SCALAR", values: scalar}}, nil, "no KHR_animation_pointer extension"},
		{"relative pointer", []pointerTrack{{path: "pointer", pointer: "materials/0/alphaCutoff", typ: "SCALAR", values: scalar}}, nil, "must start with /"},
		{"bad escape", []pointerTrack{{path: "pointer", pointer: "/materials/0/a~2b", typ: "SCALAR", values: scalar}}, nil, "invalid ~ escape"},
		{"matrix output", []pointerTrack{{path: "pointer", pointer: "/materials/0/alphaCutoff", typ: "MAT2", values: make([]float32, 12)}}, nil, "pointer output must be"},
		{"short output", []pointerTrack{{path: "pointer", pointer: "/materials/0/alphaCutoff", typ: "SCALAR", values: scalar[:2]}}, nil, "output length mismatch"},
		{"node and pointer", []pointerTrack{{path: "pointer", pointer: "/materials/0/alphaCutoff", typ: "SCALAR", values: scalar}}, func(raw map[string]any) {
			raw["animations"].([]any)[0].(map[string]any)["channels"].([]any)[0].(map[string]any)["target"].(map[string]any)["node"] = 0
		}, "must not name a node"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gltf.Load(pointerGLB(t, tc.tracks, tc.edit), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestLoadRequiredAnimationPointer checks that a file listing KHR_animation_pointer in extensionsRequired loads.
func TestLoadRequiredAnimationPointer(t *testing.T) {
	data := pointerGLB(t, pointerTestTracks[:1], func(raw map[string]any) {
		raw["extensionsRequired"] = []string{"KHR_animation_pointer"}
	})
	if _, err := gltf.Load(data, nil); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func approxFloats(got, want []float32) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !math3d.ApproxEqual(got[i], want[i], 1e-5) {
			return false
		}
	}
	return true
}
