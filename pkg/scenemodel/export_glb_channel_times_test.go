package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// animChannelSceneYAML is a plane that draws and a pivot that only animates, so the goldens stay small and every transform is exact on every architecture.
const animChannelSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: panel
        mesh: plane
      - id: pivot
        x: 2
`

func buildAnimChannelScene(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(animChannelSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

var (
	animFrameTimes = []float32{0, 0.25, 0.5, 0.75, 1}
	// animQuats are unit quaternions with exact components, so normalizing them is exact on every architecture.
	animQuats = []math3d.Quat{{W: 1}, {X: 0.5, Y: 0.5, Z: 0.5, W: 0.5}, {Y: 1}, {X: 0.5, Y: 0.5, Z: 0.5, W: 0.5}, {W: 1}}
)

// sharedTimesClip uses only the fields that predate per-channel times and interpolation: one shared Times and LINEAR samplers.
func sharedTimesClip(built *scenemodel.Built) scenemodel.GLBAnimation {
	pivot := built.Objects["pivot"]
	return scenemodel.GLBAnimation{
		Name:  "shared",
		Times: animFrameTimes,
		Channels: []scenemodel.GLBChannel{
			{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {Y: 1}, {Y: 2}, {Y: 1}, {}}},
			{Node: pivot, Path: scenemodel.GLBPathRotation, Rotations: animQuats},
			{Node: pivot, Path: scenemodel.GLBPathScale, Scales: []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 2, Y: 2, Z: 2}, {X: 2, Y: 2, Z: 2}, {X: 2, Y: 2, Z: 2}, {X: 1, Y: 1, Z: 1}}},
		},
		Pointers: []scenemodel.GLBPointerChannel{
			{Pointer: "/materials/0/pbrMetallicRoughness/roughnessFactor", Values: []float32{1, 0.75, 0.5, 0.25, 0}},
		},
	}
}

// checkAnimGolden compares data with the golden testdata/export/<name>, whose entry in validator_report.json must match its hash and record no Khronos glTF-Validator errors or warnings. UPDATE_GOLDEN=1 rewrites the golden.
func checkAnimGolden(t *testing.T, name string, data []byte) {
	t.Helper()
	p := filepath.Join("testdata", "export", name)
	if gametest.ShouldUpdateGolden() {
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v (UPDATE_GOLDEN=1 writes it)", p, err)
	}
	if !bytes.Equal(data, want) {
		t.Fatalf("%s differs from exported bytes (got sha256=%s, want sha256=%s)", name, sha256Hex(data), sha256Hex(want))
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "export", "validator_report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report gltfValidatorReportFile
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	entry, ok := report.Files[name]
	if !ok || entry.SHA256 != sha256Hex(data) || entry.ByteLength != len(data) {
		t.Fatalf("validator_report.json entry for %s = %+v, want sha256=%s len=%d; re-run Khronos gltf-validator", name, entry, sha256Hex(data), len(data))
	}
	if entry.NumErrors != 0 || entry.NumWarnings != 0 {
		t.Fatalf("Khronos gltf-validator reported errors=%d warnings=%d for %s", entry.NumErrors, entry.NumWarnings, name)
	}
}

// TestExportGLBSharedTimesGolden pins the bytes of a clip with one shared Times and LINEAR channels and pointers, so leaving the per-channel Times and Interpolation fields unset writes what ExportGLB wrote before they existed (#4969).
func TestExportGLBSharedTimesGolden(t *testing.T) {
	built := buildAnimChannelScene(t)
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{sharedTimesClip(built)}})
	if _, err := gltf.Load(data, nil); err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	checkAnimGolden(t, "anim_shared.glb", data)
}

// mixedChannelsClip keys the panel's translation every frame on the clip's Times beside a two-key STEP scale, as Blender's glTF exporter writes a held channel, and gives the pivot a two-key CUBICSPLINE rotation, a LINEAR translation whose own Times equal the clip's and a STEP pointer track with times of its own.
func mixedChannelsClip(built *scenemodel.Built) scenemodel.GLBAnimation {
	pivot := built.Objects["pivot"]
	return scenemodel.GLBAnimation{
		Name:  "mixed",
		Times: animFrameTimes,
		Channels: []scenemodel.GLBChannel{
			{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {Y: 1}, {Y: 2}, {Y: 1}, {}}},
			{NodeName: "panel", Path: scenemodel.GLBPathScale, Times: []float32{0, 1}, Interpolation: gltf.InterpolationStep, Scales: []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 2, Y: 2, Z: 2}}},
			{Node: pivot, Path: scenemodel.GLBPathRotation, Times: []float32{0, 1}, Interpolation: gltf.InterpolationCubicSpline, Rotations: []math3d.Quat{{}, {W: 1}, {}, {}, {Y: 1}, {}}},
			{Node: pivot, Path: scenemodel.GLBPathTranslation, Times: slices.Clone(animFrameTimes), Interpolation: gltf.InterpolationLinear, Translations: []math3d.Vec3{{}, {X: 1}, {X: 2}, {X: 3}, {X: 4}}},
		},
		Pointers: []scenemodel.GLBPointerChannel{
			{Pointer: "/materials/0/pbrMetallicRoughness/roughnessFactor", Times: []float32{0, 0.5}, Interpolation: gltf.InterpolationStep, Values: []float32{1, 0.25}},
		},
	}
}

// TestExportGLBChannelTimesAndInterpolation checks that each channel and pointer of a clip keeps its own key times and interpolation through ExportGLB and gltf.Load, that equal times share one input accessor, and that the clip, a two-key STEP channel beside channels keyed every frame, passes the Khronos glTF validator (#4969).
func TestExportGLBChannelTimesAndInterpolation(t *testing.T) {
	built := buildAnimChannelScene(t)
	clip := mixedChannelsClip(built)
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{clip}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(doc.Animations))
	}
	anim := doc.Animations[0]
	if len(anim.Channels) != len(clip.Channels) || len(anim.Pointers) != 1 {
		t.Fatalf("loaded %d channels and %d pointers, want %d and 1", len(anim.Channels), len(anim.Pointers), len(clip.Channels))
	}
	wantInterp := []gltf.Interpolation{gltf.InterpolationLinear, gltf.InterpolationStep, gltf.InterpolationCubicSpline, gltf.InterpolationLinear}
	for i, ch := range anim.Channels {
		src := clip.Channels[i]
		times := src.Times
		if len(times) == 0 {
			times = clip.Times
		}
		keys := max(len(src.Translations), len(src.Rotations), len(src.Scales))
		if !slices.Equal(ch.Times, times) || ch.Interpolation != wantInterp[i] || len(ch.Values) != keys*ch.Stride {
			t.Errorf("channel %d = times %v, %s, %d values of stride %d; want times %v, %s, %d keys", i, ch.Times, ch.Interpolation, len(ch.Values), ch.Stride, times, wantInterp[i], keys)
		}
	}
	if p := anim.Pointers[0]; !slices.Equal(p.Times, []float32{0, 0.5}) || p.Interpolation != gltf.InterpolationStep || !slices.Equal(p.Values, []float32{1, 0.25}) {
		t.Errorf("pointer = %+v, want STEP times [0 0.5] values [1 0.25]", p)
	}
	if got := anim.Channels[1].Sample(0.75).Scale; got != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Errorf("STEP scale at 0.75s = %v, want the held first key", got)
	}
	if got := anim.Channels[2].Sample(0.5).Rotation; !(got.Y > 0) || !(got.W > 0) {
		t.Errorf("CUBICSPLINE rotation at 0.5s = %v, want between its two keys", got)
	}

	var gj struct {
		Animations []struct {
			Samplers []struct {
				Input         int    `json:"input"`
				Interpolation string `json:"interpolation"`
			} `json:"samplers"`
		} `json:"animations"`
	}
	if err := json.Unmarshal(glbJSON(t, data)["animations"], &gj.Animations); err != nil {
		t.Fatal(err)
	}
	var inputs []int
	var interps []string
	for _, s := range gj.Animations[0].Samplers {
		inputs = append(inputs, s.Input)
		interps = append(interps, s.Interpolation)
	}
	if in := inputs; in[0] != in[3] || in[1] != in[2] || in[0] == in[1] || in[4] == in[0] || in[4] == in[1] {
		t.Errorf("sampler inputs = %v, want the clip's times, [0 1] and [0 0.5] each written once", inputs)
	}
	if want := []string{"LINEAR", "STEP", "CUBICSPLINE", "LINEAR", "STEP"}; !slices.Equal(interps, want) {
		t.Errorf("sampler interpolations = %q, want %q", interps, want)
	}
	checkAnimGolden(t, "anim_mixed.glb", data)
}

// TestExportGLBChannelDefaultsMatchSharedTimes checks that an explicit LINEAR interpolation and per-channel times equal to the clip's export the same bytes as leaving both unset.
func TestExportGLBChannelDefaultsMatchSharedTimes(t *testing.T) {
	built := buildAnimChannelScene(t)
	shared := sharedTimesClip(built)
	explicit := sharedTimesClip(built)
	explicit.Channels = slices.Clone(explicit.Channels)
	for i := range explicit.Channels {
		explicit.Channels[i].Times = slices.Clone(animFrameTimes)
		explicit.Channels[i].Interpolation = gltf.InterpolationLinear
	}
	explicit.Pointers = slices.Clone(explicit.Pointers)
	explicit.Pointers[0].Times = slices.Clone(animFrameTimes)
	explicit.Pointers[0].Interpolation = gltf.InterpolationLinear
	want := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{shared}})
	if got := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{explicit}}); !bytes.Equal(got, want) {
		t.Errorf("explicit LINEAR and equal per-channel times export %d bytes (sha256=%s), want the shared-times bytes (%d, sha256=%s)", len(got), sha256Hex(got), len(want), sha256Hex(want))
	}
}

// TestExportGLBChannelCubicSplineWeightsAndPointer checks a clip without shared times whose CUBICSPLINE morph weights channel and VEC3 pointer track carry an in-tangent, value and out-tangent per key, which gltf.Load reads back with the property's stride.
func TestExportGLBChannelCubicSplineWeightsAndPointer(t *testing.T) {
	built, _, _ := buildCodeMorphScene(t)
	weights := [][]float32{{0, 0}, {0, 0}, {1, 0}, {1, 1}, {0, 1}, {0, 0}}
	emissive := []float32{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0.5, 0.25, 0, 0, 0}
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{{
		Name:     "curve",
		Channels: []scenemodel.GLBChannel{{NodeName: "head", Path: scenemodel.GLBPathWeights, Times: []float32{0, 1}, Interpolation: gltf.InterpolationCubicSpline, Weights: weights}},
		Pointers: []scenemodel.GLBPointerChannel{{Pointer: "/materials/0/emissiveFactor", Times: []float32{0, 2}, Interpolation: gltf.InterpolationCubicSpline, Values: emissive}},
	}}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	anim := doc.Animations[0]
	if len(anim.Channels) != 1 || len(anim.Pointers) != 1 {
		t.Fatalf("loaded %d channels and %d pointers, want 1 and 1", len(anim.Channels), len(anim.Pointers))
	}
	if ch := anim.Channels[0]; ch.Interpolation != gltf.InterpolationCubicSpline || ch.Stride != 2 || !slices.Equal(ch.Times, []float32{0, 1}) || !slices.Equal(ch.Values, slices.Concat(weights...)) {
		t.Errorf("weights channel = %+v, want CUBICSPLINE stride 2 times [0 1] values %v", ch, slices.Concat(weights...))
	}
	if p := anim.Pointers[0]; p.Interpolation != gltf.InterpolationCubicSpline || p.Stride != 3 || !slices.Equal(p.Times, []float32{0, 2}) || !slices.Equal(p.Values, emissive) {
		t.Errorf("emissive pointer = %+v, want CUBICSPLINE stride 3 times [0 2]", p)
	}
	if anim.Duration != 2 {
		t.Errorf("duration = %g, want 2, the last key of any track", anim.Duration)
	}
}

// TestExportGLBChannelTimesErrors checks that ExportGLB refuses malformed per-channel times, interpolations and key counts.
func TestExportGLBChannelTimesErrors(t *testing.T) {
	built := buildAnimChannelScene(t)
	moves := func(n int) []math3d.Vec3 { return make([]math3d.Vec3, n) }
	roughness := "/materials/0/pbrMetallicRoughness/roughnessFactor"
	for _, tc := range []struct {
		name string
		anim scenemodel.GLBAnimation
		want string
	}{
		{"interpolation", scenemodel.GLBAnimation{Times: []float32{0, 1}, Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Interpolation: "SMOOTH", Translations: moves(2)}}}, `unsupported interpolation "SMOOTH"`},
		{"unordered", scenemodel.GLBAnimation{Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Times: []float32{0, 0}, Translations: moves(2)}}}, "channel 0 times must be strictly increasing"},
		{"negative", scenemodel.GLBAnimation{Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Times: []float32{-1, 0}, Translations: moves(2)}}}, "must be non-negative"},
		{"own count", scenemodel.GLBAnimation{Times: []float32{0, 1, 2}, Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Times: []float32{0, 1}, Translations: moves(3)}}}, "translation count 3 != 2 times"},
		{"cubic count", scenemodel.GLBAnimation{Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Times: []float32{0, 1}, Interpolation: gltf.InterpolationCubicSpline, Translations: moves(2)}}}, "translation count 2 != 6"},
		{"cubic one key", scenemodel.GLBAnimation{Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Times: []float32{0}, Interpolation: gltf.InterpolationCubicSpline, Translations: moves(3)}}}, "CUBICSPLINE needs at least two key times"},
		{"cubic zero rotation", scenemodel.GLBAnimation{Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathRotation, Times: []float32{0, 1}, Interpolation: gltf.InterpolationCubicSpline, Rotations: []math3d.Quat{{}, {W: 1}, {}, {}, {}, {}}}}}, "sample 4: zero-length rotation"},
		{"no times", scenemodel.GLBAnimation{Channels: []scenemodel.GLBChannel{{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Translations: moves(2)}, {NodeName: "panel", Path: scenemodel.GLBPathScale, Times: []float32{0, 1}, Scales: moves(2)}}}, "has channels but no sample times"},
		{"pointer count", scenemodel.GLBAnimation{Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{{Pointer: roughness, Times: []float32{0, 1, 2}, Values: []float32{1, 0}}}}, "has 2 values for 3 times"},
		{"pointer cubic count", scenemodel.GLBAnimation{Pointers: []scenemodel.GLBPointerChannel{{Pointer: roughness, Times: []float32{0, 1}, Interpolation: gltf.InterpolationCubicSpline, Values: []float32{1, 0}}}}, "has 2 values for 2 times"},
		{"pointer interpolation", scenemodel.GLBAnimation{Pointers: []scenemodel.GLBPointerChannel{{Pointer: roughness, Times: []float32{0, 1}, Interpolation: "step", Values: []float32{1, 0}}}}, `unsupported interpolation "step"`},
		{"pointer unordered", scenemodel.GLBAnimation{Pointers: []scenemodel.GLBPointerChannel{{Pointer: roughness, Times: []float32{1, 0}, Values: []float32{1, 0}}}}, "times must be strictly increasing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.anim.Name = "bad"
			err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{tc.anim}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestExportUSDZChannelTimesAndInterpolation checks that ExportUSDZ writes a channel's own key times as its timeSamples and leaves out, as "animation_channel", a channel whose STEP or CUBICSPLINE interpolation USD timeSamples cannot hold.
func TestExportUSDZChannelTimesAndInterpolation(t *testing.T) {
	built := buildExportRepro(t)
	arm := built.Objects["arm"]
	var report scenemodel.ExportReport
	usdz, err := scenemodel.EncodeUSDZ(built, scenemodel.USDZExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{{
		Name:  "own",
		Times: []float32{0, 0.5, 1},
		Channels: []scenemodel.GLBChannel{
			{Node: arm, Path: scenemodel.GLBPathTranslation, Times: []float32{0, 2}, Translations: []math3d.Vec3{{}, {X: 4}}},
			{Node: arm, Path: scenemodel.GLBPathScale, Interpolation: gltf.InterpolationStep, Scales: []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 2, Y: 2, Z: 2}, {X: 1, Y: 1, Z: 1}}},
		},
	}}})
	if err != nil {
		t.Fatalf("EncodeUSDZ: %v", err)
	}
	var skipped []string
	for _, s := range report.Skipped {
		if s.Kind == "animation_channel" {
			skipped = append(skipped, s.Target+": "+s.Detail)
		}
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0], "STEP") {
		t.Errorf("skipped animation channels = %q, want the STEP scale", skipped)
	}
	doc, err := gltf.LoadUSDZBytes(usdz)
	if err != nil {
		t.Fatalf("LoadUSDZBytes: %v", err)
	}
	if len(doc.Animations) != 1 || len(doc.Animations[0].Channels) != 1 {
		t.Fatalf("loaded animations = %+v, want one with the translation channel", doc.Animations)
	}
	ch := doc.Animations[0].Channels[0]
	if ch.Path != gltf.PathTranslation || len(ch.Times) != 2 || !(math.Abs(float64(ch.Times[1]-2)) <= 1e-6) {
		t.Errorf("translation channel = %s times %v, want its own times [0 2]", ch.Path, ch.Times)
	}
	assertExportVec3Near(t, "translation at 1s", ch.Sample(1).Translation, math3d.Vec3{X: 2}, 1e-5)
}
