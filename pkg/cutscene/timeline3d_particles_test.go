package cutscene_test

import (
	"bytes"
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const reproSparkSceneYAML = `version: 4
name: Spark
layers:
  - name: main
    objects:
      - id: cam
        "y": 1.5
        posZ: 4
        rotX: -0.3
        camera:
          fov: 45
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        light:
          kind: directional
      - id: ground
        scaleX: 4
        scaleZ: 4
        mesh: plane
      - id: anvil
        "y": 0.25
        scaleX: 0.6
        scaleY: 0.5
        scaleZ: 0.4
        mesh: box
`

const reproSparks3DYAML = `version: 1
rate: 400
maxParticles: 512
lifetimeMin: 0.4s
lifetimeMax: 0.8s
speedMin: 1.5
speedMax: 3
spread: 60
shape:
  kind: sphere
  radius: 0.05
gravity:
  y: -9.8
sizeMin: 0.03
sizeMax: 0.06
color: "#ffb347ff"
blend: additive
seed: 7
`

const reproStrikeCutsceneYAML = `version: 2
kind: timeline
scene: spark.scene.yaml
length: 2s
tracks:
  - id: fx
    kind: control
    clips:
      - start: 0.5s
        duration: 1s
        target: anvil
        offset: [0, 0.3, 0]
        particles3d: fx/sparks.particles3d.yaml
`

func assertLoadErrField(t *testing.T, err error, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error at %q, got nil", wantField)
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("expected *loaderr.Error at %q, got %T: %v", wantField, err, err)
	}
	if le.Field != wantField {
		t.Fatalf("error field = %q, want %q (err: %v)", le.Field, wantField, err)
	}
}

func TestControlParticles3DFormatRoundTripAndValidation(t *testing.T) {
	canonical := cutscene.SchemaCommentV2 + "\n" + strings.Replace(reproStrikeCutsceneYAML, "start: 0.5s", "start: 500ms", 1)
	c, err := cutscene.Parse([]byte(canonical))
	if err != nil {
		t.Fatalf("Parse valid particles3d cutscene: %v", err)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != canonical {
		t.Fatalf("round trip changed YAML:\ngot:\n%s\nwant:\n%s", out, canonical)
	}
	// Re-parsing and re-encoding produces identical bytes.
	c2, err := cutscene.Parse(out)
	if err != nil {
		t.Fatalf("Parse re-encoded: %v", err)
	}
	out2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("Encode second pass: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("second round trip differed:\n%s\nvs\n%s", out, out2)
	}

	// No target and no offset is also valid.
	minimalYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        particles3d: fx/sparks.particles3d.yaml
`
	if _, err := cutscene.Parse([]byte(minimalYAML)); err != nil {
		t.Fatalf("Parse minimal particles3d cutscene: %v", err)
	}

	badCases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name: "none of cutscene/particles/particles3d",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "cutscene and particles3d combined",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, cutscene: sub.cutscene.yaml, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "particles and particles3d combined",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles: fx/sparks.particles.yaml, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "all three combined",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, cutscene: sub.cutscene.yaml, particles: fx/a.particles.yaml, particles3d: fx/b.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "offset refused on cutscene clip",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, cutscene: sub.cutscene.yaml, offset: [1, 2, 3]}
`,
			wantField: "tracks[0].clips[0].offset",
		},
		{
			name: "offset refused on 2D particles clip",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles: fx/sparks.particles.yaml, offset: [1, 2, 3]}
`,
			wantField: "tracks[0].clips[0].offset",
		},
		{
			name: "offsetX refused on particles3d clip",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml, offsetX: 1}
`,
			wantField: "tracks[0].clips[0].offsetX",
		},
		{
			name: "offsetY refused on particles3d clip",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml, offsetY: 2}
`,
			wantField: "tracks[0].clips[0].offsetY",
		},
		{
			name: "blank particles3d path refused",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles3d: "   "}
`,
			wantField: "tracks[0].clips[0].particles3d",
		},
		{
			name: "mix 2D action then particles3d refused",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 1s, action: hold, toX: 0, toY: 0}
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[1].clips[0].particles3d",
		},
		{
			name: "mix particles3d then 2D action refused",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
  - kind: camera
    clips:
      - {start: 0s, duration: 1s, action: hold, toX: 0, toY: 0}
`,
			wantField: "tracks[1].clips[0].action",
		},
		{
			name: "particles3d refused on non-control track",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: activation
    target: anvil
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "particles3d refused on parent track",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: parent
    target: anvil
    clips:
      - {start: 0s, duration: 1s, parent: hand, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "particles3d refused on copy track",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: copy
    target: anvil
    clips:
      - {start: 0s, duration: 1s, target: hand, location: xyz, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "particles3d refused on driver track",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: driver
    target: anvil
    property: rotZ
    expr: "1"
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "particles3d refused on spring track",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - kind: spring
    root: arm
    tip: hand
    spring:
      stiffness: 10
      drag: 1
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
`,
			wantField: "tracks[0].clips[0]",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.yaml))
			assertLoadErrField(t, err, tc.wantField)
		})
	}

	// Non-finite offset component refused with element field path.
	nanOff := [3]float32{0, float32(math.NaN()), 0}
	badCut := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackControl,
			Clips: []cutscene.Clip{{
				Start:       0,
				Duration:    cutscene.Duration(time.Second),
				Particles3D: "fx/sparks.particles3d.yaml",
				Offset:      &nanOff,
			}},
		}},
	}
	assertLoadErrField(t, cutscene.Validate(badCut), "tracks[0].clips[0].offset[1]")
}

func TestNewTimelinePlayerParticles3DRefusals(t *testing.T) {
	c, err := cutscene.Parse([]byte(reproStrikeCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(reproSparks3DYAML)},
		"fx/bad.particles3d.yaml":    {Data: []byte("version: 1\nunknownField: 42\n")},
	}

	t.Run("refuses particles3d in 2D BuiltScene", func(t *testing.T) {
		scene2D := &sceneformat.SceneDoc{
			Version: 3,
			Name:    "TwoD",
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "anvil"}}}},
		}
		built2D, err := sceneformat.Build(scene2D, nil)
		if err != nil {
			t.Fatalf("sceneformat.Build: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene: built2D, FS: fsys})
		assertLoadErrField(t, err, "tracks[0].clips[0].particles3d")
	})

	t.Run("refuses particles3d in 2D v3 SceneDoc", func(t *testing.T) {
		doc2D := &sceneformat.SceneDoc{
			Version: 3,
			Name:    "TwoD",
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "anvil"}}}},
		}
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc2D, FS: fsys})
		assertLoadErrField(t, err, "tracks[0].clips[0].particles3d")
	})

	t.Run("refuses particles3d in 2D v4 SceneDoc without 3D features", func(t *testing.T) {
		doc2Dv4 := &sceneformat.SceneDoc{
			Version: 4,
			Name:    "TwoDV4",
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "anvil"}}}},
		}
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc2Dv4, FS: fsys})
		assertLoadErrField(t, err, "tracks[0].clips[0].particles3d")
	})

	t.Run("refuses missing clip target in 3D scene", func(t *testing.T) {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		badTargetYAML := strings.Replace(reproStrikeCutsceneYAML, "target: anvil", "target: missing_anvil", 1)
		badCut, err := cutscene.Parse([]byte(badTargetYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = cutscene.NewTimelinePlayer(badCut, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
			FS:      fsys,
		})
		assertLoadErrField(t, err, "tracks[0].clips[0].target")
	})

	t.Run("refuses missing track target in 3D scene", func(t *testing.T) {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		badCut, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    target: ghost_obj
    clips:
      - {start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
`))
		if err != nil {
			t.Fatal(err)
		}
		_, err = cutscene.NewTimelinePlayer(badCut, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
			FS:      fsys,
		})
		assertLoadErrField(t, err, "tracks[0].target")
	})

	t.Run("malformed 3D particle definition reports clip particles3d path", func(t *testing.T) {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		malformedYAML := strings.Replace(reproStrikeCutsceneYAML, "fx/sparks.particles3d.yaml", "fx/bad.particles3d.yaml", 1)
		malformedCut, err := cutscene.Parse([]byte(malformedYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = cutscene.NewTimelinePlayer(malformedCut, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
			FS:      fsys,
		})
		assertLoadErrField(t, err, "tracks[0].clips[0].particles3d")
		var tfe *cutscene.TimelineFieldError
		if !errors.As(err, &tfe) || tfe.Field != "tracks[0].clips[0].particles3d" {
			t.Fatalf("expected TimelineFieldError at tracks[0].clips[0].particles3d, got %v", err)
		}
	})

	t.Run("path traversal and LoadParticles3D error report clip particles3d path", func(t *testing.T) {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		travYAML := strings.Replace(reproStrikeCutsceneYAML, "fx/sparks.particles3d.yaml", "../escape.particles3d.yaml", 1)
		travCut, err := cutscene.Parse([]byte(travYAML))
		if err != nil {
			t.Fatal(err)
		}
		_, err = cutscene.NewTimelinePlayer(travCut, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
			FS:      fsys,
		})
		assertLoadErrField(t, err, "tracks[0].clips[0].particles3d")

		sentinel := errors.New("boom")
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
			LoadParticles3D: func(string) (particles.Emitter3DConfig, error) {
				return particles.Emitter3DConfig{}, sentinel
			},
		})
		assertLoadErrField(t, err, "tracks[0].clips[0].particles3d")
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected sentinel wrapped in error, got %v", err)
		}
	})
}

func TestControlParticles3DDeterminismAndCPUSimulation(t *testing.T) {
	// Include simulation: gpu and seed: 0 to prove timelines always simulate on CPU and promote seed 0 -> 1 deterministically.
	gpuDef := strings.Replace(reproSparks3DYAML, "seed: 7", "simulation: gpu\nseed: 0", 1)
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(gpuDef)},
	}
	c, err := cutscene.Parse([]byte(reproStrikeCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	makePlayer := func() *cutscene.TimelinePlayer {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
			FS:      fsys,
		})
		if err != nil {
			t.Fatal(err)
		}
		return tl
	}

	targetT := 913 * time.Millisecond // non-60Hz-grid timestamp inside [0.5s, 1.5s]
	fresh := makePlayer()
	fresh.Seek(targetT)
	freshEms := fresh.ActiveParticleEmitters3D()
	if len(freshEms) != 1 {
		t.Fatalf("fresh active 3D emitters = %d, want 1", len(freshEms))
	}
	if freshEms[0].Seed != 1 {
		t.Fatalf("seed 0 was not promoted to 1: got %d", freshEms[0].Seed)
	}
	freshParts := freshEms[0].AppendParticles(nil)
	if len(freshParts) == 0 {
		t.Fatal("expected emitted 3D particles at t=913ms")
	}
	camRight := math3d.Vec3{X: 1}
	camUp := math3d.Vec3{Y: 1}
	freshBytes := freshEms[0].AppendInstances(nil, camRight, camUp)

	// Scrub forward, backward, past end, before start, then land on targetT.
	scrubbed := makePlayer()
	for _, ts := range []time.Duration{
		1400 * time.Millisecond,
		600 * time.Millisecond,
		1900 * time.Millisecond,
		100 * time.Millisecond,
		825 * time.Millisecond,
		1100 * time.Millisecond,
		targetT,
	} {
		scrubbed.Seek(ts)
	}
	scrubEms := scrubbed.ActiveParticleEmitters3D()
	if len(scrubEms) != 1 {
		t.Fatalf("scrubbed active 3D emitters = %d, want 1", len(scrubEms))
	}
	scrubParts := scrubEms[0].AppendParticles(nil)
	if len(scrubParts) != len(freshParts) {
		t.Fatalf("particle count mismatch: fresh=%d scrubbed=%d", len(freshParts), len(scrubParts))
	}
	for i := range freshParts {
		if freshParts[i] != scrubParts[i] {
			t.Fatalf("particle[%d] differs:\nfresh   =%#v\nscrubbed=%#v", i, freshParts[i], scrubParts[i])
		}
	}
	scrubBytes := scrubEms[0].AppendInstances(nil, camRight, camUp)
	if !bytes.Equal(freshBytes, scrubBytes) {
		t.Fatal("packed GPU instance bytes differ between fresh Seek and forward/backward scrubbed Seek")
	}

	// Second completely independent run produces identical bytes.
	second := makePlayer()
	second.Seek(targetT)
	secondBytes := second.ActiveParticleEmitters3D()[0].AppendInstances(nil, camRight, camUp)
	if !bytes.Equal(freshBytes, secondBytes) {
		t.Fatal("two independent runs produced different packed instance bytes")
	}
}

// TestControlParticles3DRunsGPUDefinitionAtFallbackCap checks that a particles3d clip, which always simulates on the CPU, runs a simulation: gpu definition with fallbackMaxParticles in place of maxParticles, and keeps maxParticles when the definition sets no fallback.
func TestControlParticles3DRunsGPUDefinitionAtFallbackCap(t *testing.T) {
	c, err := cutscene.Parse([]byte(reproStrikeCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		def  string
		want int
	}{
		{"fallback", strings.Replace(reproSparks3DYAML, "maxParticles: 512", "simulation: gpu\nmaxParticles: 512\nfallbackMaxParticles: 24", 1), 24},
		{"no-fallback", strings.Replace(reproSparks3DYAML, "maxParticles: 512", "simulation: gpu\nmaxParticles: 40", 1), 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
			if err != nil {
				t.Fatal(err)
			}
			built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatal(err)
			}
			tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
				Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D},
				FS:      fstest.MapFS{"fx/sparks.particles3d.yaml": {Data: []byte(tc.def)}},
			})
			if err != nil {
				t.Fatal(err)
			}
			// At 400 particles a second, the 0.2 s the clip has run emits 80, more than either cap, and lifetimes of at least 0.4 s keep them all alive.
			tl.Seek(700 * time.Millisecond)
			ems := tl.ActiveParticleEmitters3D()
			if len(ems) != 1 {
				t.Fatalf("active 3D emitters = %d, want 1", len(ems))
			}
			if ems[0].MaxParticles != tc.want || ems[0].TotalCount() != tc.want {
				t.Fatalf("MaxParticles = %d, live particles = %d; want %d", ems[0].MaxParticles, ems[0].TotalCount(), tc.want)
			}
		})
	}
}

func TestControlParticles3DPlacementLifecycleAndNested(t *testing.T) {
	// Parented node with rotated parent + local offset.
	root := scene3d.NewNode("root")
	parent := scene3d.NewNode("arm")
	parent.Local.Pos = math3d.Vec3{X: 2, Y: 1, Z: -3}
	parent.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2) // +X -> -Z, +Z -> +X
	root.AddChild(parent)

	child := scene3d.NewNode("hand")
	child.Local.Pos = math3d.Vec3{X: 1, Y: 0, Z: 0}
	child.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, math.Pi/4)
	parent.AddChild(child)

	nodes := map[string]*scene3d.Node{"arm": parent, "hand": child}
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(reproSparks3DYAML)},
		"cutscenes/child.cutscene.yaml": {Data: []byte(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: control
    clips:
      - start: 0.2s
        duration: 0.6s
        offset: [5, 6, 7]
        particles3d: fx/sparks.particles3d.yaml
`)},
	}

	parentCut, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 3s
tracks:
  - kind: control
    clips:
      - start: 0.5s
        duration: 1s
        target: hand
        offset: [0, 0.5, 0]
        particles3d: fx/sparks.particles3d.yaml
  - kind: control
    clips:
      - start: 1s
        duration: 1s
        cutscene: cutscenes/child.cutscene.yaml
`))
	if err != nil {
		t.Fatalf("Parse parentCut: %v", err)
	}

	var toggles []bool
	tl, err := cutscene.NewTimelinePlayer(parentCut, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Node: func(id string) *scene3d.Node { return nodes[id] },
		},
		FS: fsys,
		OnControlParticles3D: func(_ cutscene.Clip, _ *particles.Emitter3D, active bool) {
			toggles = append(toggles, active)
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Before start: no active emitters.
	tl.Seek(400 * time.Millisecond)
	if got := tl.ActiveParticleEmitters3D(); len(got) != 0 {
		t.Fatalf("before start: ActiveParticleEmitters3D = %d, want 0", len(got))
	}

	// Inside parent's own clip, before nested clip's particles3d starts (nested starts at 1.0 + 0.2 = 1.2s).
	tl.Seek(1100 * time.Millisecond)
	ems := tl.ActiveParticleEmitters3D()
	if len(ems) != 1 {
		t.Fatalf("at 1.1s: ActiveParticleEmitters3D = %d, want 1", len(ems))
	}
	wantWorld := child.WorldTransform()
	wantPos := wantWorld.TransformPoint(math3d.Vec3{X: 0, Y: 0.5, Z: 0})
	if !ems[0].Position.ApproxEqual(wantPos, 1e-4) {
		t.Fatalf("emitter Position = %v, want %v", ems[0].Position, wantPos)
	}
	wantRot := wantWorld.Rot.Norm()
	if !(math.Abs(float64(ems[0].Rotation.Dot(wantRot))) >= 0.9999) {
		t.Fatalf("emitter Rotation = %v, want %v", ems[0].Rotation, wantRot)
	}

	// At 1.3s: both parent clip [0.5, 1.5) and nested clip [1.2, 1.8) are active.
	tl.Seek(1300 * time.Millisecond)
	ems = tl.ActiveParticleEmitters3D()
	if len(ems) != 2 {
		t.Fatalf("at 1.3s: ActiveParticleEmitters3D = %d, want 2 (parent + nested)", len(ems))
	}
	// Nested clip has no target, so offset [5, 6, 7] is in world space.
	if !ems[1].Position.ApproxEqual(math3d.Vec3{X: 5, Y: 6, Z: 7}, 1e-5) {
		t.Fatalf("nested world-space emitter Position = %v, want (5, 6, 7)", ems[1].Position)
	}

	// At 1.6s: parent clip ended, nested clip still active.
	tl.Seek(1600 * time.Millisecond)
	ems = tl.ActiveParticleEmitters3D()
	if len(ems) != 1 {
		t.Fatalf("at 1.6s: ActiveParticleEmitters3D = %d, want 1 (nested only)", len(ems))
	}

	// At 2.1s: both ended, no emitters.
	tl.Seek(2100 * time.Millisecond)
	if got := tl.ActiveParticleEmitters3D(); len(got) != 0 {
		t.Fatalf("after end: ActiveParticleEmitters3D = %d, want 0", len(got))
	}

	// Seek fires OnControlParticles3D on enter/exit just like 2D OnControlParticles:
	// parent entered (1.1s), nested entered (1.3s), parent exited (1.6s), nested exited (2.1s).
	wantSeekToggles := []bool{true, true, false, false}
	if len(toggles) != len(wantSeekToggles) {
		t.Fatalf("Seek OnControlParticles3D toggles = %v, want %v", toggles, wantSeekToggles)
	}
	for i := range wantSeekToggles {
		if toggles[i] != wantSeekToggles[i] {
			t.Fatalf("Seek OnControlParticles3D toggles = %v, want %v", toggles, wantSeekToggles)
		}
	}

	// Update playback fires OnControlParticles3D on enter, and Reset fires false for active emitters.
	toggles = nil
	tl.Reset()
	tl.Play()
	tl.Update(600 * time.Millisecond) // parent enters
	tl.Update(700 * time.Millisecond) // t=1.3s: nested enters
	tl.Reset()                        // both active emitters deactivate
	wantUpdateToggles := []bool{true, true, false, false}
	if len(toggles) != len(wantUpdateToggles) {
		t.Fatalf("Update+Reset OnControlParticles3D toggles = %v, want %v", toggles, wantUpdateToggles)
	}
	for i := range wantUpdateToggles {
		if toggles[i] != wantUpdateToggles[i] {
			t.Fatalf("Update+Reset OnControlParticles3D toggles = %v, want %v", toggles, wantUpdateToggles)
		}
	}
}

// TestControlParticles3DGoldenAndOcclusion renders issue #3266's repro through scenemodel.Renderer.SetParticles3D on the software GPU at t=0.4s (no particles) and t=0.9s (sparks above the anvil), compares both against testdata/golden/particles3d_sparks_*.png, and verifies an opaque blocker in front of the sparks occludes them via depth test. UPDATE_GOLDEN=1 rewrites the references.
func TestControlParticles3DGoldenAndOcclusion(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	renderRepro := func(sceneYAML string, at time.Duration, afterPrepare bool) (*image.RGBA, render3d.RenderStats, int) {
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("UnmarshalYAML scene: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("scenemodel.Build: %v", err)
		}
		c, err := cutscene.Parse([]byte(reproStrikeCutsceneYAML))
		if err != nil {
			t.Fatalf("cutscene.Parse: %v", err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc, Aspect: float32(width) / float32(height)},
			FS:      fstest.MapFS{"fx/sparks.particles3d.yaml": {Data: []byte(reproSparks3DYAML)}},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(width, height)

		cam, ok := built.ActiveCamera(float32(width) / float32(height))
		if !ok {
			t.Fatal("scene has no active camera")
		}
		tl.Seek(at)
		active := tl.ActiveParticleEmitters3D()
		var stats render3d.RenderStats
		if !afterPrepare {
			r.SetParticles3D(active...)
			stats, err = r.PrepareScene(cam)
			if err != nil {
				t.Fatalf("PrepareScene @%v: %v", at, err)
			}
		} else {
			stats, err = r.PrepareScene(cam)
			if err != nil {
				t.Fatalf("PrepareScene @%v: %v", at, err)
			}
			r.SetParticles3D(active...)
		}

		enc := sr.Device().BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			Label:            "cutscene3d.particles3d.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer @%v: %v", at, err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img, stats, len(active)
	}

	countOrangeSparkPixels := func(img *image.RGBA) int {
		n := 0
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				p := img.RGBAAt(x, y)
				// Sparks are #ffb347 additive: strong orange-yellow dominance (R >> B).
				if int(p.R) > 150 && int(p.R)-int(p.B) > 60 {
					n++
				}
			}
		}
		return n
	}

	idleImg, idleStats, idleCount := renderRepro(reproSparkSceneYAML, 400*time.Millisecond, false)
	if idleCount != 0 || idleStats.Particles != 0 {
		t.Fatalf("t=0.4s: active=%d stats.Particles=%d, want 0, 0", idleCount, idleStats.Particles)
	}
	if n := countOrangeSparkPixels(idleImg); n != 0 {
		t.Fatalf("t=0.4s: found %d spark-colored pixels before clip start, want 0", n)
	}
	assertGolden3D(t, gametest.GoldenPath("", "particles3d_sparks_idle"), idleImg)

	activeImg, activeStats, activeCount := renderRepro(reproSparkSceneYAML, 900*time.Millisecond, false)
	if activeCount != 1 || activeStats.Particles == 0 {
		t.Fatalf("t=0.9s: active=%d stats.Particles=%d, want 1 and >0", activeCount, activeStats.Particles)
	}
	sparkPixels := countOrangeSparkPixels(activeImg)
	if sparkPixels < 15 {
		t.Fatalf("t=0.9s: only %d spark-colored pixels rendered, want >= 15", sparkPixels)
	}
	assertGolden3D(t, gametest.GoldenPath("", "particles3d_sparks_active"), activeImg)

	// Calling SetParticles3D after PrepareScene uses the camera axes from the last PrepareScene and draws identically.
	afterImg, _, _ := renderRepro(reproSparkSceneYAML, 900*time.Millisecond, true)
	if !bytes.Equal(activeImg.Pix, afterImg.Pix) {
		t.Fatal("SetParticles3D called after PrepareScene rendered different pixels from calling before PrepareScene")
	}

	// Occlusion: add a large opaque box directly between the camera (z=4) and the anvil/sparks (z=0).
	occludedScene := reproSparkSceneYAML + `      - id: blocker
        "y": 0.9
        posZ: 1.8
        scaleX: 4
        scaleY: 3
        scaleZ: 0.2
        mesh: box
`
	occImg, _, _ := renderRepro(occludedScene, 900*time.Millisecond, false)
	if occSparks := countOrangeSparkPixels(occImg); occSparks != 0 {
		t.Fatalf("occluded t=0.9s: found %d orange spark pixels through opaque blocker, want 0 (unoccluded had %d)", occSparks, sparkPixels)
	}
}

func TestControlParticles3DLoadsPointCache(t *testing.T) {
	const pcache = "pcache\nformat ascii 1.0\nelements 1\nproperty float position.x\nproperty float position.y\nproperty float position.z\nproperty float color.r\nproperty float color.g\nproperty float color.b\nend_header\n0 0 0 1 0 0\n"
	def := strings.Replace(reproSparks3DYAML, "  kind: sphere\n  radius: 0.05\n", "  kind: points\n  pointCache: fx/sparks.pcache\n", 1)
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(def)},
		"fx/sparks.pcache":           {Data: []byte(pcache)},
	}
	c, err := cutscene.Parse([]byte(reproStrikeCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	newPlayer := func() (*cutscene.TimelinePlayer, error) {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		return cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D}, FS: fsys})
	}
	tl, err := newPlayer()
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(time.Second)
	ems := tl.ActiveParticleEmitters3D()
	if len(ems) != 1 || len(ems[0].Shape.PointColors()) != 1 || ems[0].Shape.PointColors()[0] != 0xff0000ff {
		t.Fatalf("active emitters %d, want one whose shape holds the cache's red point", len(ems))
	}

	delete(fsys, "fx/sparks.pcache")
	if _, err := newPlayer(); err == nil || !strings.Contains(err.Error(), "fx/sparks.pcache") {
		t.Fatalf("missing cache: err = %v, want one naming fx/sparks.pcache", err)
	}
}

// triangleModelGLTF is a .gltf model of one unit right triangle in the XZ plane.
const triangleModelGLTF = `{"asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": [0]}], "nodes": [{"mesh": 0}],
"meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
"accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 0, 1]}],
"bufferViews": [{"buffer": 0, "byteLength": 36}],
"buffers": [{"byteLength": 36, "uri": "data:application/octet-stream;base64,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAIA/AACAPwAAAAAAAAAA"}]}`

// TestControlParticles3DMeshShapeLoadsModelFromFS checks that a particles3d clip read from TimelineTarget.FS loads its mesh shape's surface from the model in FS and names the model when it is missing (#4135).
func TestControlParticles3DMeshShapeLoadsModelFromFS(t *testing.T) {
	c, err := cutscene.Parse([]byte(reproStrikeCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	meshDef := strings.Replace(reproSparks3DYAML, "shape:\n  kind: sphere\n  radius: 0.05\n", "shape:\n  kind: mesh\n  meshPath: models/tri.gltf\n", 1)
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(meshDef)},
		"models/tri.gltf":            {Data: []byte(triangleModelGLTF)},
	}
	newPlayer := func() (*cutscene.TimelinePlayer, error) {
		doc3D, err := sceneformat.Parse([]byte(reproSparkSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc3D, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		return cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc3D}, FS: fsys})
	}
	tl, err := newPlayer()
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(time.Second)
	ems := tl.ActiveParticleEmitters3D()
	if len(ems) != 1 || ems[0].Shape.Surface().TriangleCount() != 1 {
		t.Fatalf("active 3D emitters = %d, want one emitting from the model's triangle", len(ems))
	}

	delete(fsys, "models/tri.gltf")
	if _, err := newPlayer(); err == nil || !strings.Contains(err.Error(), `"models/tri.gltf"`) {
		t.Fatalf("NewTimelinePlayer without the model: error = %v, want one naming models/tri.gltf", err)
	}
}
