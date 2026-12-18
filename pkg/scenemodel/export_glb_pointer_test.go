package scenemodel_test

import (
	"bytes"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func buildExportRepro(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// TestExportGLBAnimationPointers checks that ExportGLB writes GLBAnimation.Pointers as KHR_animation_pointer channels that gltf.Load reads back with their keys beside the clip's node channel, that a pointer to a light or an index the GLB does not hold is recorded as "animation_channel", and that a clip with only pointer tracks is written too (#4033).
func TestExportGLBAnimationPointers(t *testing.T) {
	built := buildExportRepro(t)
	kept := []scenemodel.GLBPointerChannel{
		{Pointer: "/materials/0/emissiveFactor", Values: []float32{0, 0, 0, 1, 0.5, 0.25}},
		{Pointer: "/materials/0/pbrMetallicRoughness/roughnessFactor", Values: []float32{1, 0.25}},
	}
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{
		{
			Name:  "glow",
			Times: []float32{0, 1},
			Channels: []scenemodel.GLBChannel{{
				NodeName:     "arm",
				Path:         scenemodel.GLBPathTranslation,
				Translations: []math3d.Vec3{{}, {X: 1}},
			}},
			Pointers: append(slices.Clone(kept),
				scenemodel.GLBPointerChannel{Pointer: "/extensions/KHR_lights_punctual/lights/0/intensity", Values: []float32{1, 2}},
				scenemodel.GLBPointerChannel{Pointer: "/materials/9/alphaCutoff", Values: []float32{0, 1}},
			),
		},
		{Name: "fade", Times: []float32{0, 2}, Pointers: kept[1:]},
	}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Contains(doc.ExtensionsUsed, gltf.ExtAnimationPointer) {
		t.Errorf("extensionsUsed = %q, want %s listed", doc.ExtensionsUsed, gltf.ExtAnimationPointer)
	}
	if len(doc.Animations) != 2 {
		t.Fatalf("animations = %d, want 2", len(doc.Animations))
	}
	glow := doc.Animations[0]
	if len(glow.Channels) != 1 || glow.Channels[0].Path != gltf.PathTranslation {
		t.Fatalf("glow node channels = %+v", glow.Channels)
	}
	for i, want := range kept {
		got := glow.Pointers[i]
		if got.Pointer != want.Pointer || !reflect.DeepEqual(got.Values, want.Values) || !reflect.DeepEqual(got.Times, []float32{0, 1}) {
			t.Errorf("pointer %d = %+v, want %+v", i, got, want)
		}
	}
	if len(glow.Pointers) != len(kept) {
		t.Errorf("glow has %d pointers, want %d", len(glow.Pointers), len(kept))
	}
	if fade := doc.Animations[1]; len(fade.Channels) != 0 || len(fade.Pointers) != 1 || fade.Pointers[0].Pointer != kept[1].Pointer || fade.Duration != 2 {
		t.Errorf("fade = %+v", fade)
	}
	glow.Apply(doc, 0.5)
	if got := doc.Materials[0].EmissiveFactor; !got.ApproxEqual(math3d.Vec3{X: 0.5, Y: 0.25, Z: 0.125}, 1e-6) {
		t.Errorf("applied emissive = %v", got)
	}

	var skipped []string
	for _, s := range report.Skipped {
		if s.Kind == "animation_channel" {
			skipped = append(skipped, s.Target)
		}
	}
	if want := []string{"/extensions/KHR_lights_punctual/lights/0/intensity", "/materials/9/alphaCutoff"}; !reflect.DeepEqual(skipped, want) {
		t.Errorf("skipped animation channels = %q, want %q", skipped, want)
	}
}

// TestExportGLBAnimationPointerWeights checks that a pointer to a node's morph weights is written as a SCALAR output holding every weight per key, as KHR_animation_pointer keys array properties, even with more than four weights, and that gltf.Load reads the whole array back per key.
func TestExportGLBAnimationPointerWeights(t *testing.T) {
	built := buildExportRepro(t)
	values := []float32{0, 0.25, 0.5, 0.75, 1, 1, 0.75, 0.5, 0.25, 0}
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{
		Name:     "morph",
		Times:    []float32{0, 1},
		Pointers: []scenemodel.GLBPointerChannel{{Pointer: "/nodes/0/weights", Values: values}},
	}}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(doc.Animations) != 1 || len(doc.Animations[0].Pointers) != 1 {
		t.Fatalf("animations = %+v", doc.Animations)
	}
	got := doc.Animations[0].Pointers[0]
	if got.Pointer != "/nodes/0/weights" || got.Stride != 5 || !reflect.DeepEqual(got.Values, values) {
		t.Fatalf("weights pointer = %+v, want stride 5 and values %v", got, values)
	}
}

// TestExportGLBAnimationPointerErrors checks that ExportGLB refuses malformed pointer tracks.
func TestExportGLBAnimationPointerErrors(t *testing.T) {
	built := buildExportRepro(t)
	for _, tc := range []struct {
		name     string
		pointers []scenemodel.GLBPointerChannel
		want     string
	}{
		{"relative", []scenemodel.GLBPointerChannel{{Pointer: "materials/0/alphaCutoff", Values: []float32{0, 1}}}, "must start with /"},
		{"item only", []scenemodel.GLBPointerChannel{{Pointer: "/materials/0", Values: []float32{0, 1}}}, "must start with /"},
		{"escape", []scenemodel.GLBPointerChannel{{Pointer: "/materials/0/a~", Values: []float32{0, 1}}}, "invalid ~ escape"},
		{"count", []scenemodel.GLBPointerChannel{{Pointer: "/materials/0/alphaCutoff", Values: []float32{0, 1, 2}}}, "one to four per time"},
		{"wide", []scenemodel.GLBPointerChannel{{Pointer: "/materials/0/alphaCutoff", Values: make([]float32, 10)}}, "one to four per time"},
		{"nan", []scenemodel.GLBPointerChannel{{Pointer: "/materials/0/alphaCutoff", Values: []float32{0, float32(math.NaN())}}}, "not finite"},
		{"duplicate", []scenemodel.GLBPointerChannel{{Pointer: "/materials/0/alphaCutoff", Values: []float32{0, 1}}, {Pointer: "/materials/0/alphaCutoff", Values: []float32{1, 0}}}, "duplicate pointer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{Name: "bad", Times: []float32{0, 1}, Pointers: tc.pointers}}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}
