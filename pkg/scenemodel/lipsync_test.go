package scenemodel_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/gpu"
)

func buildLipSyncDrawable(t *testing.T, targetNames ...string) *scenemodel.Drawable {
	t.Helper()
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: head
        mesh: box
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != 1 {
		t.Fatalf("got %d drawables, want 1", len(built.Drawables))
	}
	d := built.Drawables[0]
	nVerts := len(d.Parts[0].Mesh.Positions)
	targets := make([]scenemodel.MorphTarget, len(targetNames))
	for i, name := range targetNames {
		deltas := make([]math3d.Vec3, nVerts)
		deltas[0] = math3d.Vec3{Y: 0.1 * float32(i+1)}
		targets[i] = scenemodel.MorphTarget{Name: name, Positions: deltas}
	}
	if err := d.SetMorphTargets(0, targets); err != nil {
		t.Fatalf("SetMorphTargets: %v", err)
	}
	return d
}

func genLipSyncCompositePCM(sr int) []float64 {
	seg := sr / 2 // 0.5s per segment: [0..0.5s] silence, [0.5..1.0s] vowel aa, [1.0..1.5s] sibilant SS
	pcm := make([]float64, seg*3)
	for f := range seg {
		t := float64(f) / float64(sr)
		// Open vowel aa: F1 ~750 Hz, F2 ~1150 Hz
		pcm[seg+f] = 0.5 * (0.25*math.Sin(2*math.Pi*140*t) + 0.60*math.Sin(2*math.Pi*750*t) + 0.45*math.Sin(2*math.Pi*1150*t))
		// Alveolar sibilant SS: 5200..8300 Hz
		var s float64
		for i, hz := range [...]float64{5200, 5850, 6400, 7100, 7800, 8300} {
			s += math.Sin(2*math.Pi*hz*t + float64(i)*1.37)
		}
		pcm[2*seg+f] = s * (0.5 / 3.0)
	}
	return pcm
}

func TestLipSyncBinderPresetsAndSmoothing(t *testing.T) {
	const sr = 48000
	track := sound.AnalyzeVisemes(genLipSyncCompositePCM(sr), sr, 1, 60)

	t.Run("Oculus_PreservesUnrelatedMorphs", func(t *testing.T) {
		d := buildLipSyncDrawable(t, "blink", "viseme_sil", "viseme_aa", "viseme_SS")
		// Set unrelated blink weight to 0.7 before binding.
		if err := d.SetMorphWeights([]float32{0.7, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		binder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Preset: scenemodel.LipSyncPresetAuto,
		})
		wantBound := []string{"viseme_SS", "viseme_aa", "viseme_sil"}
		if got := binder.BoundTargets(); !slices.Equal(got, wantBound) {
			t.Fatalf("BoundTargets = %v, want %v", got, wantBound)
		}

		// Apply vowel segment immediately.
		binder.ApplyTrack(track, 750*time.Millisecond, 0)
		w := d.MorphWeights()
		if !(math.Abs(float64(w[0]-0.7)) <= 1e-5) {
			t.Fatalf("unrelated blink weight = %v, want 0.7", w[0])
		}
		if !(w[2] > 0.4) {
			t.Fatalf("viseme_aa weight = %v, want > 0.4", w[2])
		}
		if !(w[3] < w[2]) {
			t.Fatalf("expected viseme_SS (%v) < viseme_aa (%v)", w[3], w[2])
		}

		// Apply sibilant segment immediately.
		binder.ApplyTrack(track, 1250*time.Millisecond, 0)
		w = d.MorphWeights()
		if !(w[3] > 0.4) {
			t.Fatalf("viseme_SS weight = %v, want > 0.4", w[3])
		}
		if !(w[2] < w[3]) {
			t.Fatalf("expected viseme_aa (%v) < viseme_SS (%v)", w[2], w[3])
		}

		// Apply silence segment immediately.
		binder.ApplyTrack(track, 250*time.Millisecond, 0)
		w = d.MorphWeights()
		if !(w[1] >= 0.9) || !(w[2] <= 0.05) || !(w[3] <= 0.05) {
			t.Fatalf("silence weights = %v, want viseme_sil~1 and aa/SS~0", w)
		}

		// Reset restores bound targets to baseline (0) while keeping blink=0.7.
		binder.Reset()
		w = d.MorphWeights()
		if !(math.Abs(float64(w[0]-0.7)) <= 1e-5) || w[1] != 0 || w[2] != 0 || w[3] != 0 {
			t.Fatalf("after Reset weights = %v, want [0.7 0 0 0]", w)
		}
	})

	t.Run("ARKit_AttackReleaseSmoothing", func(t *testing.T) {
		d := buildLipSyncDrawable(t, "jawOpen", "mouthStretchLeft", "mouthStretchRight", "mouthClose")
		binder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Preset:    scenemodel.LipSyncPresetARKit,
			AttackMs:  40,
			ReleaseMs: 120,
		})
		aa := track.Sample(750 * time.Millisecond)

		// Single short attack step should rise partway, not snap all the way.
		binder.Apply(aa, 16*time.Millisecond)
		w1 := d.MorphWeights()[0]
		if !(w1 > 0.05) || !(w1 < aa.JawOpen) {
			t.Fatalf("after 16ms attack jawOpen = %v (target %v), want strictly between 0.05 and target", w1, aa.JawOpen)
		}
		// Converge over several steps.
		for range 20 {
			binder.Apply(aa, 16*time.Millisecond)
		}
		wPeak := d.MorphWeights()[0]
		if !(wPeak >= 0.45) {
			t.Fatalf("converged jawOpen = %v, want >= 0.45", wPeak)
		}
		// Release back toward silence should fall smoothly and slower than attack.
		binder.Apply(sound.SilenceVisemeWeights(), 16*time.Millisecond)
		wRel := d.MorphWeights()[0]
		if !(wRel > 0) || !(wRel < wPeak) {
			t.Fatalf("after 16ms release jawOpen = %v (peak %v), want smooth decay", wRel, wPeak)
		}
	})

	t.Run("VRM_And_CustomOverride", func(t *testing.T) {
		d := buildLipSyncDrawable(t, "aa", "ih", "custom_sib")
		binder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Preset: scenemodel.LipSyncPresetVRM,
			Custom: map[string][]scenemodel.LipSyncTarget{
				"SS": {{Name: "custom_sib", Weight: 0.9}},
			},
		})
		binder.ApplyTrack(track, 750*time.Millisecond, 0)
		if w := d.MorphWeights(); !(w[0] > 0.4) {
			t.Fatalf("VRM aa weight = %v, want > 0.4", w[0])
		}
		binder.ApplyTrack(track, 1250*time.Millisecond, 0)
		if w := d.MorphWeights(); !(w[2] > 0.4) {
			t.Fatalf("custom SS weight = %v, want > 0.4", w[2])
		}
	})

	t.Run("LiveAnalyzerBridge", func(t *testing.T) {
		d := buildLipSyncDrawable(t, "viseme_aa", "jawOpen")
		binder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Preset:   scenemodel.LipSyncPresetOculus,
			AttackMs: -1,
		})
		an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 1024})
		pcm := genLipSyncCompositePCM(sr)
		vowel := make([]float32, sr/2)
		for i := range vowel {
			vowel[i] = float32(pcm[sr/2+i])
		}
		for off := 0; off < len(vowel); off += 256 {
			an.Process(vowel[off:min(off+256, len(vowel))])
		}
		binder.ApplyAnalyzer(an, 16*time.Millisecond)
		w := d.MorphWeights()
		if !(w[0] > 0.4) || !(w[1] > 0.4) {
			t.Fatalf("live analyzer morph weights = %v, want viseme_aa & jawOpen > 0.4", w)
		}
	})

	t.Run("Additive_NonCompoundingAndRecovery", func(t *testing.T) {
		d := buildLipSyncDrawable(t, "viseme_aa", "jawOpen")
		if err := d.SetMorphWeights([]float32{0.2, 0.6}); err != nil {
			t.Fatal(err)
		}
		binder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Preset:    scenemodel.LipSyncPresetOculus,
			Additive:  true,
			AttackMs:  -1,
			ReleaseMs: -1,
		})
		var wAA sound.VisemeWeights
		wAA.Weights[sound.VisemeAA] = 0.5
		wAA.JawOpen = 0.8 // 0.6 + 0.8 = 1.4 -> clamped to 1.0
		wAA.Dominant = sound.VisemeAA

		// Repeated Apply calls must NEVER compound beyond base + current.
		for range 20 {
			binder.Apply(wAA, 16*time.Millisecond)
		}
		got := d.MorphWeights()
		if !(math.Abs(float64(got[0]-0.7)) <= 1e-5) || !(math.Abs(float64(got[1]-1.0)) <= 1e-5) {
			t.Fatalf("after 20 additive Applies weights = %v, want [0.7 1.0]", got)
		}

		// Returning to silence must recover the exact pre-additive baselines [0.2, 0.6] even after clamping.
		binder.Apply(sound.SilenceVisemeWeights(), 16*time.Millisecond)
		gotSil := d.MorphWeights()
		if !(math.Abs(float64(gotSil[0]-0.2)) <= 1e-5) || !(math.Abs(float64(gotSil[1]-0.6)) <= 1e-5) {
			t.Fatalf("after additive silence recovery weights = %v, want [0.2 0.6]", gotSil)
		}
	})

	t.Run("AutoPreset_ARKitBeatsStrayVRMName", func(t *testing.T) {
		d := buildLipSyncDrawable(t, "A", "jawOpen", "mouthFunnel", "mouthPucker", "mouthStretchLeft", "mouthStretchRight", "mouthClose")
		binder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Preset:   scenemodel.LipSyncPresetAuto,
			AttackMs: -1,
		})
		bound := binder.BoundTargets()
		if !slices.Contains(bound, "jawOpen") || !slices.Contains(bound, "mouthFunnel") {
			t.Fatalf("LipSyncPresetAuto with ARKit + stray 'A' bound %v, want ARKit blendshapes", bound)
		}
		if slices.Contains(bound, "A") {
			t.Fatalf("LipSyncPresetAuto incorrectly selected VRM 'A' over ARKit blendshapes: %v", bound)
		}
	})

	t.Run("GPUMorphMesh_And_EdgeCases", func(t *testing.T) {
		// Nil drawable and drawable with no morphs are safe no-ops.
		nilBinder := scenemodel.NewLipSyncBinder(nil, scenemodel.LipSyncOptions{})
		if nilBinder.HasBindings() {
			t.Fatal("nil drawable binder should have no bindings")
		}
		nilBinder.Apply(sound.SilenceVisemeWeights(), -time.Millisecond)
		nilBinder.Reset()

		// NaN / +Inf LipSyncTarget.Weight and corrupt VisemeWeights must stay finite.
		d := buildLipSyncDrawable(t, "custom_open")
		badBinder := scenemodel.NewLipSyncBinder(d, scenemodel.LipSyncOptions{
			Custom: map[string][]scenemodel.LipSyncTarget{
				"aa": {{Name: "custom_open", Weight: float32(math.NaN())}},
				"oh": {{Name: "custom_open", Weight: float32(math.Inf(1))}},
			},
		})
		var corrupt sound.VisemeWeights
		corrupt.Weights[sound.VisemeAA] = float32(math.NaN())
		corrupt.JawOpen = float32(math.Inf(1))
		badBinder.Apply(corrupt, 0)
		if w := d.MorphWeights()[0]; math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) {
			t.Fatalf("binder produced non-finite weight %v", w)
		}

		// Standalone render3d.GPUMorphMesh binding via headless software renderer.
		sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
		defer sr.Close()
		base := render3d.Mesh{
			Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
			Indices:   []uint32{0, 1, 2},
		}
		delta := []math3d.Vec3{{Y: 0.1}, {Y: 0.1}, {Y: 0.1}}
		gm, err := render3d.UploadMorphMesh(nil, sr.Device(), render3d.MorphMesh{
			Base: base,
			Targets: []render3d.MorphTarget{
				{Positions: delta},
				{Positions: delta},
			},
			Weights: []float32{0.5, 0},
		}, render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadMorphMesh: %v", err)
		}
		gpuBinder := scenemodel.NewLipSyncBinderMorphMesh(gm, []string{"blink", "viseme_aa"}, scenemodel.LipSyncOptions{
			Preset:   scenemodel.LipSyncPresetOculus,
			AttackMs: -1,
		})
		gpuBinder.ApplyTrack(track, 750*time.Millisecond, 0)
		got := gm.Weights(nil)
		if !(math.Abs(float64(got[0]-0.5)) <= 1e-5) || !(got[1] >= 0.45) {
			t.Fatalf("GPUMorphMesh weights = %v, want blink=0.5 viseme_aa>=0.45", got)
		}
		gpuBinder.Reset()
		got = gm.Weights(nil)
		if !(math.Abs(float64(got[0]-0.5)) <= 1e-5) || got[1] != 0 {
			t.Fatalf("GPUMorphMesh after Reset = %v, want [0.5 0]", got)
		}
	})
}
