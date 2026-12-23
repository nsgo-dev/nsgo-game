package anim3d_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// materialExtPointerTrack is one LINEAR KHR_animation_pointer channel keyed at 0 s and 2 s, with its value at both keys and at 0.5 s, and the document's rest value.
type materialExtPointerTrack struct {
	pointer       string
	from, to      []float32
	at, rest      []float32
	accessorShape string
}

// materialExtPointerTracks animates every KHR_animation_pointer property of KHR_materials_sheen, KHR_materials_specular, KHR_materials_anisotropy and KHR_materials_iridescence on material 0, which carries all four extensions, and a few on material 1, which carries none, so its rest values are the extensions' defaults.
var materialExtPointerTracks = []materialExtPointerTrack{
	{pointer: "/materials/0/extensions/KHR_materials_sheen/sheenColorFactor", accessorShape: "VEC3", from: []float32{0.1, 0.2, 0.3}, to: []float32{0.5, 0.6, 0.7}, at: []float32{0.2, 0.3, 0.4}, rest: []float32{0.9, 0.8, 0.7}},
	{pointer: "/materials/0/extensions/KHR_materials_sheen/sheenRoughnessFactor", accessorShape: "SCALAR", from: []float32{0.2}, to: []float32{0.8}, at: []float32{0.35}, rest: []float32{0.3}},
	{pointer: "/materials/0/extensions/KHR_materials_specular/specularFactor", accessorShape: "SCALAR", from: []float32{0.4}, to: []float32{0.8}, at: []float32{0.5}, rest: []float32{0.6}},
	{pointer: "/materials/0/extensions/KHR_materials_specular/specularColorFactor", accessorShape: "VEC3", from: []float32{1, 0.5, 0.25}, to: []float32{2, 1.5, 0.75}, at: []float32{1.25, 0.75, 0.375}, rest: []float32{0.2, 0.4, 0.6}},
	{pointer: "/materials/0/extensions/KHR_materials_anisotropy/anisotropyStrength", accessorShape: "SCALAR", from: []float32{0.1}, to: []float32{0.7}, at: []float32{0.25}, rest: []float32{0.5}},
	{pointer: "/materials/0/extensions/KHR_materials_anisotropy/anisotropyRotation", accessorShape: "SCALAR", from: []float32{0}, to: []float32{1.2}, at: []float32{0.3}, rest: []float32{0.25}},
	{pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceFactor", accessorShape: "SCALAR", from: []float32{0}, to: []float32{1}, at: []float32{0.25}, rest: []float32{0.4}},
	{pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceIor", accessorShape: "SCALAR", from: []float32{1.2}, to: []float32{1.8}, at: []float32{1.35}, rest: []float32{1.5}},
	{pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceThicknessMinimum", accessorShape: "SCALAR", from: []float32{50}, to: []float32{150}, at: []float32{75}, rest: []float32{120}},
	{pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", accessorShape: "SCALAR", from: []float32{300}, to: []float32{500}, at: []float32{350}, rest: []float32{380}},
	{pointer: "/materials/1/extensions/KHR_materials_specular/specularFactor", accessorShape: "SCALAR", from: []float32{0}, to: []float32{0.8}, at: []float32{0.2}, rest: []float32{1}},
	{pointer: "/materials/1/extensions/KHR_materials_specular/specularColorFactor", accessorShape: "VEC3", from: []float32{0, 0, 0}, to: []float32{0.4, 0.8, 1.2}, at: []float32{0.1, 0.2, 0.3}, rest: []float32{1, 1, 1}},
	{pointer: "/materials/1/extensions/KHR_materials_iridescence/iridescenceIor", accessorShape: "SCALAR", from: []float32{1}, to: []float32{2}, at: []float32{1.25}, rest: []float32{1.3}},
	{pointer: "/materials/1/extensions/KHR_materials_iridescence/iridescenceThicknessMinimum", accessorShape: "SCALAR", from: []float32{0}, to: []float32{200}, at: []float32{50}, rest: []float32{100}},
	{pointer: "/materials/1/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", accessorShape: "SCALAR", from: []float32{0}, to: []float32{800}, at: []float32{200}, rest: []float32{400}},
}

// materialExtPointerDoc loads a glTF, built as JSON, with the two materials and one animation "Film" playing materialExtPointerTracks.
func materialExtPointerDoc(t *testing.T) *gltf.Document {
	t.Helper()
	var bin gltfBinBuilder
	timesAcc := bin.addFloatAccessor("SCALAR", 2, []float32{0, 2}, true)
	var samplers, channels []map[string]any
	for i, tr := range materialExtPointerTracks {
		out := bin.addFloatAccessor(tr.accessorShape, 2, append(append([]float32{}, tr.from...), tr.to...), false)
		samplers = append(samplers, map[string]any{"input": timesAcc, "output": out, "interpolation": "LINEAR"})
		channels = append(channels, map[string]any{"sampler": i, "target": map[string]any{
			"path":       "pointer",
			"extensions": map[string]any{"KHR_animation_pointer": map[string]any{"pointer": tr.pointer}},
		}})
	}
	raw, err := json.Marshal(map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{"KHR_animation_pointer", "KHR_materials_sheen", "KHR_materials_specular", "KHR_materials_anisotropy", "KHR_materials_iridescence"},
		"buffers":        []map[string]any{{"byteLength": bin.buf.Len(), "uri": bin.dataURI()}},
		"bufferViews":    bin.bufferViews,
		"accessors":      bin.accessors,
		"materials": []map[string]any{
			{"name": "Film", "extensions": map[string]any{
				"KHR_materials_sheen":       map[string]any{"sheenColorFactor": []float32{0.9, 0.8, 0.7}, "sheenRoughnessFactor": 0.3},
				"KHR_materials_specular":    map[string]any{"specularFactor": 0.6, "specularColorFactor": []float32{0.2, 0.4, 0.6}},
				"KHR_materials_anisotropy":  map[string]any{"anisotropyStrength": 0.5, "anisotropyRotation": 0.25},
				"KHR_materials_iridescence": map[string]any{"iridescenceFactor": 0.4, "iridescenceIor": 1.5, "iridescenceThicknessMinimum": 120, "iridescenceThicknessMaximum": 380},
			}},
			{"name": "Plain"},
		},
		"nodes":      []map[string]any{{"name": "Root"}},
		"scenes":     []map[string]any{{"nodes": []int{0}}},
		"scene":      0,
		"animations": []map[string]any{{"name": "Film", "samplers": samplers, "channels": channels}},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	doc, err := gltf.Load(raw, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return doc
}

// TestPlayerMaterialExtensionPointers plays KHR_animation_pointer channels on the sheen, specular, anisotropy and iridescence properties: each samples its keyframes, and stopping returns each to the material's own value, or to the extension's default on a material without it (#5002).
func TestPlayerMaterialExtensionPointers(t *testing.T) {
	doc := materialExtPointerDoc(t)
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	if err := player.PlayByName("Film"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	for _, at := range []struct {
		t    time.Duration
		want func(materialExtPointerTrack) []float32
	}{
		{0, func(tr materialExtPointerTrack) []float32 { return tr.from }},
		{500 * time.Millisecond, func(tr materialExtPointerTrack) []float32 { return tr.at }},
		// The clip loops, so 2 s is its start again; 1.5 s is three quarters of the way to the last key.
		{1500 * time.Millisecond, func(tr materialExtPointerTrack) []float32 {
			out := make([]float32, len(tr.from))
			for i := range out {
				out[i] = tr.from[i] + 0.75*(tr.to[i]-tr.from[i])
			}
			return out
		}},
	} {
		player.Seek(at.t)
		for _, tr := range materialExtPointerTracks {
			if got, ok := player.PointerValue(tr.pointer); !ok || !approxSlice32(got, at.want(tr), 1e-4) {
				t.Errorf("%s @%v = %v (%v), want %v", tr.pointer, at.t, got, ok, at.want(tr))
			}
		}
	}
	player.Stop()
	for _, tr := range materialExtPointerTracks {
		if got, ok := player.PointerValue(tr.pointer); !ok || !approxSlice32(got, tr.rest, 1e-5) {
			t.Errorf("%s after Stop = %v (%v), want rest %v", tr.pointer, got, ok, tr.rest)
		}
	}
}
