package cutscene_test

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type gltfMapResolver map[string]*gltf.Document

func (m gltfMapResolver) Model(path string) (*gltf.Document, error) {
	return m[path], nil
}

func makeRigidAnimGLTF() *gltf.Document {
	// Node 0 ("Arm"): rest pos (1, 0, 0), rest rot identity, rest scale (1, 1, 1)
	// Node 1 ("Head"): rest pos (0, 2, 0), rest rot identity, rest scale (1, 1, 1)
	// Node 2 ("Static"): unanimated sibling, rest pos (5, 6, 7)
	//
	// Animations:
	// - "Slide": duration 1s, translates Arm from (1,0,0) -> (5,0,0) and scales Arm (1,1,1) -> (3,1,1).
	// - "Spin":  duration 1s, translates Arm from (1,0,0) -> (1,4,0) and rotates Arm 0 -> 90 deg around +Y.
	// - "Nod":   duration 1s, translates Head from (0,2,0) -> (0,6,0).
	q0 := math3d.QuatIdentity()
	q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Nodes: []gltf.Node{
			{Name: "Arm", Parent: -1, Mesh: -1, Skin: -1, Camera: -1, Translation: math3d.Vec3{X: 1, Y: 0, Z: 0}, Rotation: q0, Scale: math3d.Vec3One()},
			{Name: "Head", Parent: -1, Mesh: -1, Skin: -1, Camera: -1, Translation: math3d.Vec3{X: 0, Y: 2, Z: 0}, Rotation: q0, Scale: math3d.Vec3One()},
			{Name: "Static", Parent: -1, Mesh: -1, Skin: -1, Camera: -1, Translation: math3d.Vec3{X: 5, Y: 6, Z: 7}, Rotation: q0, Scale: math3d.Vec3One()},
		},
		Animations: []gltf.Animation{
			{
				Name: "Slide",
				Channels: []gltf.AnimationChannel{
					{
						TargetNode:    0,
						Path:          gltf.PathTranslation,
						Interpolation: gltf.InterpolationLinear,
						Stride:        3,
						Times:         []float32{0, 1},
						Values:        []float32{1, 0, 0, 5, 0, 0},
					},
					{
						TargetNode:    0,
						Path:          gltf.PathScale,
						Interpolation: gltf.InterpolationLinear,
						Stride:        3,
						Times:         []float32{0, 1},
						Values:        []float32{1, 1, 1, 3, 1, 1},
					},
				},
			},
			{
				Name: "Spin",
				Channels: []gltf.AnimationChannel{
					{
						TargetNode:    0,
						Path:          gltf.PathTranslation,
						Interpolation: gltf.InterpolationLinear,
						Stride:        3,
						Times:         []float32{0, 1},
						Values:        []float32{1, 0, 0, 1, 4, 0},
					},
					{
						TargetNode:    0,
						Path:          gltf.PathRotation,
						Interpolation: gltf.InterpolationLinear,
						Stride:        4,
						Times:         []float32{0, 1},
						Values:        []float32{q0.X, q0.Y, q0.Z, q0.W, q90.X, q90.Y, q90.Z, q90.W},
					},
				},
			},
			{
				Name: "Nod",
				Channels: []gltf.AnimationChannel{
					{
						TargetNode:    1,
						Path:          gltf.PathTranslation,
						Interpolation: gltf.InterpolationLinear,
						Stride:        3,
						Times:         []float32{0, 1},
						Values:        []float32{0, 2, 0, 0, 6, 0},
					},
				},
			},
		},
	}
}

func buildRigidModelScene(t *testing.T, modelDoc *gltf.Document) (*scene3d.Scene, *scenemodel.Built) {
	t.Helper()
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Model: "models/hero.glb"},
				{ID: "crate", Mesh: "box"},
			},
		}},
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(sceneDoc, sc.Root(), gltfMapResolver{"models/hero.glb": modelDoc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return sc, built
}

func assertTransformNear(t *testing.T, label string, got, want math3d.Transform, tol float32) {
	t.Helper()
	assertVec3Near(t, label+" pos", got.Pos, want.Pos, tol)
	assertQuatNear(t, label+" rot", got.Rot, want.Rot, tol)
	assertVec3Near(t, label+" scale", got.Scale, want.Scale, tol)
}

func snapshotModelNodes(m *scenemodel.Model) []math3d.Transform {
	out := make([]math3d.Transform, len(m.Nodes))
	for i, n := range m.Nodes {
		if n != nil {
			out[i] = n.Local
		}
	}
	return out
}

func TestGLTFClipParseEncodeAndValidation(t *testing.T) {
	const raw = `version: 2
kind: timeline
scene: scene.yaml
length: 2s
tracks:
  - id: hero_walk
    kind: animation
    target: hero
    clips:
      - start: 0s
        duration: 2s
        speed: 1.5
        loop: true
        gltfClip: Walk
        clipOffset: 250ms
        easeIn: 200ms
        easeOut: 100ms
        hold: true
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse valid gltfClip cutscene: %v", err)
	}
	enc, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	c2, err := cutscene.Parse(enc)
	if err != nil {
		t.Fatalf("Parse re-encoded: %v", err)
	}
	enc2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("Encode second pass: %v", err)
	}
	if string(enc) != string(enc2) {
		t.Fatalf("Encode is not deterministic:\n--- first ---\n%s\n--- second ---\n%s", enc, enc2)
	}

	// Strict validation rejections.
	badCases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name:      "both animation and gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, animation: anims/a.anim.yaml, gltfClip: Walk}\n",
			wantField: "tracks[0].clips[0].gltfClip",
		},
		{
			name:      "neither animation nor gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s}\n",
			wantField: "tracks[0].clips[0].animation",
		},
		{
			name:      "blank gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: \"   \"}\n",
			wantField: "tracks[0].clips[0].gltfClip",
		},
		{
			name:      "additive gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: Walk, blend: add}\n",
			wantField: "tracks[0].clips[0].blend",
		},
		{
			name:      "zero speed with gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: Walk, speed: 0}\n",
			wantField: "tracks[0].clips[0].speed",
		},
		{
			name:      "negative speed with gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: Walk, speed: -1}\n",
			wantField: "tracks[0].clips[0].speed",
		},
		{
			name:      "negative clipOffset with gltfClip",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: Walk, clipOffset: -100ms}\n",
			wantField: "tracks[0].clips[0].clipOffset",
		},
		{
			name:      "gltfClip on actor track",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: state, state: idle, gltfClip: Walk}\n",
			wantField: "tracks[0].clips[0]",
		},
		{
			name:      "gltfClip on control track",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: control\n    clips:\n      - {start: 0s, duration: 1s, cutscene: sub.cutscene.yaml, gltfClip: Walk}\n",
			wantField: "tracks[0].clips[0]",
		},
		{
			name:      "clipOffset on aim track",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: aim\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 1], clipOffset: 100ms}\n",
			wantField: "tracks[0].clips[0]",
		},
		{
			name:      "gltfClip on ik track",
			yaml:      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: ik\n    upper: u\n    lower: l\n    end: e\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 1], pole: [0, 1, 0], gltfClip: Walk}\n",
			wantField: "tracks[0].clips[0]",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse unexpectedly succeeded for %s", tc.name)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Field != tc.wantField {
				t.Fatalf("field = %q, want %q (err: %v)", le.Field, tc.wantField, err)
			}
		})
	}

	// Non-finite speed (NaN / Inf) constructed in code is rejected by Validate.
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		v := bad
		badCut := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks: []cutscene.Track{{
				Kind:   cutscene.TrackAnimation,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(time.Second),
					GLTFClip: "Walk",
					Speed:    &v,
				}},
			}},
		}
		if err := cutscene.Validate(badCut); err == nil {
			t.Fatalf("Validate accepted non-finite speed %v", bad)
		}
	}
}

func TestGLTFClipNewTimelinePlayerErrors(t *testing.T) {
	c := mustParseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: dialogue
    clips:
      - {start: 0s, duration: 1s, line: a.1}
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 1s, gltfClip: Slide}
      - {start: 1s, duration: 1s, gltfClip: MissingClip}
`)

	t.Run("missing Scene3D and Built", func(t *testing.T) {
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{})
		assertTimelineField(t, err, "tracks[1].clips[0].gltfClip")
	})

	t.Run("Scene3D with nil Built", func(t *testing.T) {
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Doc: &sceneformat.SceneDoc{
					Version: sceneformat.CurrentVersion,
					Layers: []sceneformat.LayerDoc{{
						Name:    "main",
						Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "models/hero.glb"}},
					}},
				},
			},
		})
		assertTimelineField(t, err, "tracks[1].clips[0].gltfClip")
	})

	t.Run("non-model target", func(t *testing.T) {
		_, built := buildRigidModelScene(t, makeRigidAnimGLTF())
		cBox := mustParseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: crate
    clips:
      - {start: 0s, duration: 1s, gltfClip: Slide}
`)
		_, err := cutscene.NewTimelinePlayer(cBox, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built},
		})
		assertTimelineField(t, err, "tracks[0].clips[0].gltfClip")
	})

	t.Run("unknown clip lists available names", func(t *testing.T) {
		_, built := buildRigidModelScene(t, makeRigidAnimGLTF())
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built},
		})
		assertTimelineField(t, err, "tracks[1].clips[1].gltfClip")
		if !errors.Is(err, anim3d.ErrAnimationNotFound) {
			t.Fatalf("expected errors.Is(..., anim3d.ErrAnimationNotFound), got %v", err)
		}
		for _, wantName := range []string{"Slide", "Spin", "Nod"} {
			if !strings.Contains(err.Error(), wantName) {
				t.Fatalf("unknown clip error %q does not list available clip %q", err.Error(), wantName)
			}
		}
	})

	t.Run("clipOffset past the clip duration", func(t *testing.T) {
		_, built := buildRigidModelScene(t, makeRigidAnimGLTF())
		cOff := mustParseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 1s, gltfClip: Slide, clipOffset: 1h}
`)
		_, err := cutscene.NewTimelinePlayer(cOff, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built},
		})
		assertTimelineField(t, err, "tracks[0].clips[0].clipOffset")
	})

	t.Run("model with no animations", func(t *testing.T) {
		emptyAnimDoc := makeRigidAnimGLTF()
		emptyAnimDoc.Animations = nil
		_, built := buildRigidModelScene(t, emptyAnimDoc)
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built},
		})
		assertTimelineField(t, err, "tracks[1].clips[0].gltfClip")
		if !errors.Is(err, anim3d.ErrAnimationNotFound) {
			t.Fatalf("expected ErrAnimationNotFound, got %v", err)
		}
	})
}

func TestGLTFClipRigidFixtureSeekMatchesSteppedUpdate(t *testing.T) {
	// Real Khronos rigid-node animation fixture: CesiumMilkTruck ("Wheels").
	khronosDir := filepath.Join("..", "gltf", "testdata", "khronos", "CesiumMilkTruck", "glTF")
	gltfBytes, err := os.ReadFile(filepath.Join(khronosDir, "CesiumMilkTruck.gltf"))
	if err != nil {
		t.Fatalf("read CesiumMilkTruck.gltf: %v", err)
	}
	binBytes, err := os.ReadFile(filepath.Join(khronosDir, "CesiumMilkTruck_data.bin"))
	if err != nil {
		t.Fatalf("read CesiumMilkTruck_data.bin: %v", err)
	}
	fsys := fstest.MapFS{
		"models/CesiumMilkTruck.gltf":     {Data: gltfBytes},
		"models/CesiumMilkTruck_data.bin": {Data: binBytes},
		"materials/flat.material.yaml":    {Data: []byte("type: material\nversion: 1\nbaseColor: \"#ffffff\"\nroughness: 1\n")},
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "truck", Model: "models/CesiumMilkTruck.gltf", Material: "materials/flat.material.yaml"},
			},
		}},
	}
	cutYAML := `version: 2
kind: timeline
length: 4s
tracks:
  - id: truck_wheels
    kind: animation
    target: truck
    clips:
      - start: 500ms
        duration: 1.5s
        gltfClip: Wheels
        clipOffset: 250ms
        speed: 1.5
        loop: true
        easeIn: 300ms
        easeOut: 300ms
      - start: 2.5s
        duration: 1s
        gltfClip: Wheels
        speed: 0.75
        easeIn: 200ms
        hold: true
`
	c := mustParseCutscene(t, cutYAML)

	// Build two independent scene instances: one driven by Seek, one by Play + Update.
	buildTruck := func() (*scene3d.Scene, *scenemodel.Built, *cutscene.TimelinePlayer) {
		sc := scene3d.NewScene()
		built, err := scenemodel.Build(sceneDoc, sc.Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		return sc, built, tl
	}

	_, builtStep, tlStep := buildTruck()
	_, builtSeek, tlSeek := buildTruck()

	rest := snapshotModelNodes(builtSeek.Models["truck"])
	wheelNodes := []int{0, 2}

	// Verify wheels actually animate away from rest mid-clip.
	tlSeek.Seek(1200 * time.Millisecond)
	movedAny := false
	for _, ni := range wheelNodes {
		if !builtSeek.Models["truck"].Nodes[ni].Local.ApproxEqual(rest[ni], 1e-4) {
			movedAny = true
		}
	}
	if !movedAny {
		t.Fatal("expected CesiumMilkTruck wheel nodes to move during Wheels clip")
	}

	// Seeking backward before first clip restores rest transform of every touched node.
	tlSeek.Seek(200 * time.Millisecond)
	for _, ni := range wheelNodes {
		assertTransformNear(t, "restored before clip", builtSeek.Models["truck"].Nodes[ni].Local, rest[ni], 1e-6)
	}

	// Compare Seek(t) against Play() + stepped Update(50ms) across the full 4s timeline:
	// before clip 0, easeIn, mid-clip (loop+speed+clipOffset), easeOut, between clips,
	// inside clip 1 (easeIn + full), and after clip 1 (hold).
	tlStep.Play()
	const dt = 50 * time.Millisecond
	for elapsed := time.Duration(0); elapsed <= 4*time.Second; elapsed += dt {
		if elapsed > 0 {
			tlStep.Update(dt)
		}
		// Seek from an unrelated time first so Seek cannot rely on prior state.
		tlSeek.Seek(4*time.Second - elapsed)
		tlSeek.Seek(elapsed)
		for _, ni := range wheelNodes {
			got := builtSeek.Models["truck"].Nodes[ni].Local
			want := builtStep.Models["truck"].Nodes[ni].Local
			assertTransformNear(t, "truck wheel node at "+elapsed.String(), got, want, 1e-5)
		}
	}
}

func TestGLTFClipSpeedLoopOffsetEaseHoldAndRestore(t *testing.T) {
	// Clip 0 (0.5s..2.5s): Slide (1s), clipOffset=250ms, speed=2, loop=true, easeIn=500ms, easeOut=500ms, hold=false
	// Clip 1 (3.0s..4.0s): Slide (1s), speed=0.5, loop=false, hold=true -> ends at sample time 0.5s -> pos=(3,0,0), scale=(2,1,1)
	cutYAML := `version: 2
kind: timeline
length: 5s
tracks:
  - kind: animation
    target: hero
    clips:
      - start: 500ms
        duration: 2s
        gltfClip: Slide
        clipOffset: 250ms
        speed: 2
        loop: true
        easeIn: 500ms
        easeOut: 500ms
      - start: 3s
        duration: 1s
        gltfClip: Slide
        speed: 0.5
        loop: false
        hold: true
`
	c := mustParseCutscene(t, cutYAML)
	_, built := buildRigidModelScene(t, makeRigidAnimGLTF())
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	arm := built.Models["hero"].Nodes[0]
	staticNode := built.Models["hero"].Nodes[2]
	restArm := arm.Local
	restStatic := staticNode.Local

	// t=0.75s: local=0.25s, sample=0.25 + 0.25*2 = 0.75s -> Slide pos.X = 1 + 4*0.75 = 4.0, scale.X = 2.5.
	// easeIn=0.5s -> weight=0.5 -> blended from rest (1,0,0)/(1,1,1): pos.X=2.5, scale.X=1.75.
	tl.Seek(750 * time.Millisecond)
	assertVec3Near(t, "easeIn pos at 0.75s", arm.Local.Pos, math3d.Vec3{X: 2.5}, 1e-4)
	assertVec3Near(t, "easeIn scale at 0.75s", arm.Local.Scale, math3d.Vec3{X: 1.75, Y: 1, Z: 1}, 1e-4)

	// t=1.25s: local=0.75s, weight=1, raw sample=0.25 + 0.75*2 = 1.75s, wrapped mod 1s = 0.75s -> pos.X = 4.0.
	tl.Seek(1250 * time.Millisecond)
	assertVec3Near(t, "looped pos at 1.25s", arm.Local.Pos, math3d.Vec3{X: 4.0}, 1e-4)

	// t=2.25s: local=1.75s, rem=0.25s, easeOut=0.5s -> weight=0.5.
	// raw sample = 0.25 + 1.75*2 = 3.75s, wrapped = 0.75s -> Slide pos.X = 4.0 -> blended with rest 1.0 = 2.5.
	tl.Seek(2250 * time.Millisecond)
	assertVec3Near(t, "easeOut pos at 2.25s", arm.Local.Pos, math3d.Vec3{X: 2.5}, 1e-4)

	// t=2.75s (between non-held clip 0 and clip 1): restored to rest pose.
	tl.Seek(2750 * time.Millisecond)
	assertTransformNear(t, "restored between clips", arm.Local, restArm, 1e-6)

	// t=4.5s (after clip 1 with hold=true): held at sample 0.5s -> pos.X=3.0, scale.X=2.0.
	tl.Seek(4500 * time.Millisecond)
	assertVec3Near(t, "held pos at 4.5s", arm.Local.Pos, math3d.Vec3{X: 3.0}, 1e-4)
	assertVec3Near(t, "held scale at 4.5s", arm.Local.Scale, math3d.Vec3{X: 2.0, Y: 1, Z: 1}, 1e-4)

	// Seek back before clip 0: restored to exact rest pose.
	tl.Seek(250 * time.Millisecond)
	assertTransformNear(t, "restored before clip 0", arm.Local, restArm, 1e-6)

	// Unanimated sibling was never disturbed.
	assertTransformNear(t, "static sibling unchanged", staticNode.Local, restStatic, 1e-6)

	// Reset restores rest pose after holding.
	tl.Seek(4500 * time.Millisecond)
	tl.Reset()
	assertTransformNear(t, "restored after Reset", arm.Local, restArm, 1e-6)

	// Non-looping clip clamps past clip duration.
	clampCut := mustParseCutscene(t, `version: 2
kind: timeline
length: 3s
tracks:
  - kind: animation
    target: hero
    clips:
      - start: 0s
        duration: 3s
        gltfClip: Slide
        loop: false
`)
	_, builtClamp := buildRigidModelScene(t, makeRigidAnimGLTF())
	tlClamp, err := cutscene.NewTimelinePlayer(clampCut, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtClamp},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer clamp: %v", err)
	}
	tlClamp.Seek(2500 * time.Millisecond)
	assertVec3Near(t, "clamped pos at 2.5s", builtClamp.Models["hero"].Nodes[0].Local.Pos, math3d.Vec3{X: 5.0}, 1e-4)
}

func TestGLTFClipHoldSupersededByLaterNonHeldClip(t *testing.T) {
	cutYAML := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: animation
    target: hero
    clips:
      - start: 0s
        duration: 1s
        gltfClip: Slide
        hold: true
      - start: 2s
        duration: 1s
        gltfClip: Spin
        hold: false
`
	c := mustParseCutscene(t, cutYAML)
	_, built := buildRigidModelScene(t, makeRigidAnimGLTF())
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	arm := built.Models["hero"].Nodes[0]
	rest := arm.Local

	// Between clips (t=1.5s): clip 0 is held -> pos=(5,0,0).
	tl.Seek(1500 * time.Millisecond)
	assertVec3Near(t, "held between clips", arm.Local.Pos, math3d.Vec3{X: 5, Y: 0, Z: 0}, 1e-4)

	// Inside clip 1 (t=2.5s): clip 1 takes over -> Spin at 0.5s -> pos=(1,2,0), rot=45 deg Y.
	tl.Seek(2500 * time.Millisecond)
	assertVec3Near(t, "clip 1 active pos", arm.Local.Pos, math3d.Vec3{X: 1, Y: 2, Z: 0}, 1e-4)
	assertQuatNear(t, "clip 1 active rot", arm.Local.Rot, math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/4), 1e-4)

	// After clip 1 (t=3.5s): clip 1 has hold=false -> restored to rest pose (clip 0 does not resurrect).
	tl.Seek(3500 * time.Millisecond)
	assertTransformNear(t, "restored after non-held clip 1", arm.Local, rest, 1e-6)
}

func TestGLTFClipOverlappingTracksBlendByWeight(t *testing.T) {
	// Track 0: Slide (Arm) 0s..2s, easeOut=1s (at t=1.5s: weight=0.5, Slide clamped at 1s -> pos=(5,0,0), rot=0)
	// Track 1: Spin  (Arm) 1s..3s, easeIn=1s  (at t=1.5s: weight=0.5, Spin at 0.5s -> pos=(1,2,0), rot=45 deg Y)
	// Track 2: Nod   (Head) 1s..2s, full weight (disjoint node: must get 100% Nod, unaffected by Arm clips)
	cutYAML := `version: 2
kind: timeline
length: 3s
tracks:
  - id: slide
    kind: animation
    target: hero
    clips:
      - start: 0s
        duration: 2s
        gltfClip: Slide
        easeOut: 1s
  - id: spin
    kind: animation
    target: hero
    clips:
      - start: 1s
        duration: 2s
        gltfClip: Spin
        easeIn: 1s
  - id: nod
    kind: animation
    target: hero
    clips:
      - start: 1s
        duration: 1s
        gltfClip: Nod
`
	c := mustParseCutscene(t, cutYAML)

	_, builtSeek := buildRigidModelScene(t, makeRigidAnimGLTF())
	tlSeek, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtSeek},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer seek: %v", err)
	}
	_, builtStep := buildRigidModelScene(t, makeRigidAnimGLTF())
	tlStep, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtStep},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer step: %v", err)
	}

	// At t=1.5s: Slide (w=0.5, pos=(5,0,0), rot=0) + Spin (w=0.5, pos=(1,2,0), rot=45 deg Y).
	// Total weight = 1.0 -> 50/50 blend with zero rest leak: pos=(3,1,0), rot=22.5 deg Y.
	// Head has only Nod (w=1.0, local=0.5s) -> pos=(0,4,0).
	tlSeek.Seek(1500 * time.Millisecond)
	arm := builtSeek.Models["hero"].Nodes[0]
	head := builtSeek.Models["hero"].Nodes[1]
	assertVec3Near(t, "crossfade pos at 1.5s", arm.Local.Pos, math3d.Vec3{X: 3, Y: 1, Z: 0}, 1e-4)
	assertQuatNear(t, "crossfade rot at 1.5s", arm.Local.Rot, math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/8), 1e-4)
	assertVec3Near(t, "disjoint head pos at 1.5s", head.Local.Pos, math3d.Vec3{X: 0, Y: 4, Z: 0}, 1e-4)

	// Verify Seek matches stepped Update across the full overlap window.
	tlStep.Play()
	for elapsed := time.Duration(0); elapsed <= 3*time.Second; elapsed += 100 * time.Millisecond {
		if elapsed > 0 {
			tlStep.Update(100 * time.Millisecond)
		}
		tlSeek.Seek(3*time.Second - elapsed)
		tlSeek.Seek(elapsed)
		for ni := range 3 {
			assertTransformNear(t, "overlap node at "+elapsed.String(), builtSeek.Models["hero"].Nodes[ni].Local, builtStep.Models["hero"].Nodes[ni].Local, 1e-5)
		}
	}
}

func TestGLTFClipMorphPlayback(t *testing.T) {
	doc := loadCutsceneMorphCube(t)
	node := doc.Animations[0].Channels[0].TargetNode
	weights := gltf.AnimationChannel{TargetNode: node, Path: gltf.PathWeights, Times: []float32{0, 1}, Values: []float32{0, 1, 1, 0}, Stride: 2, Interpolation: gltf.InterpolationLinear}
	translation := gltf.AnimationChannel{TargetNode: node, Path: gltf.PathTranslation, Times: []float32{0, 1}, Values: []float32{0, 0, 0, 2, 0, 0}, Stride: 3, Interpolation: gltf.InterpolationLinear}
	doc.Animations = []gltf.Animation{
		{Name: "face", Duration: 1, Channels: []gltf.AnimationChannel{weights}},
		{Name: "both", Duration: 1, Channels: []gltf.AnimationChannel{translation, weights}},
	}
	_, built := buildRigidModelScene(t, doc)
	d := built.Drawables[0]
	if err := d.SetMorphWeights([]float32{.25, .75}); err != nil {
		t.Fatal(err)
	}
	timeline := mustParseCutscene(t, `version: 2
kind: timeline
length: 4s
tracks:
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 1s, gltfClip: face, clipOffset: 250ms, speed: 2, loop: true, easeIn: 500ms}
      - {start: 2s, duration: 500ms, gltfClip: both, hold: true}
  - kind: animation
    target: hero
    clips:
      - {start: 2250ms, duration: 250ms, gltfClip: face, clipOffset: 750ms}
`)
	tl, err := cutscene.NewTimelinePlayer(timeline, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(w float32) {
		t.Helper()
		got := d.MorphWeights()
		if len(got) != 2 || !near32(got[0], w, 1e-5) || !near32(got[1], 1-w, 1e-5) {
			t.Fatalf("got %v want [%g %g]", got, w, 1-w)
		}
	}
	for _, s := range []struct {
		ms   int
		want float32
	}{{250, .5}, {750, .75}, {1200, .25}, {2250, .5}, {3000, .5}, {250, .5}} {
		tl.Seek(time.Duration(s.ms) * time.Millisecond)
		check(s.want)
		if s.ms == 3000 && !near32(d.Node.Local.Pos.X, 1, 1e-5) {
			t.Fatal("missing held translation")
		}
	}
	tl.Reset()
	check(.25)
	tl.Play()
	tl.Update(250 * time.Millisecond)
	check(.5)
	tl.Reset()

	// A resource drives the base layer and the embedded weights fade over it.
	overlay := mustParseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 2s, animation: base.animation.yaml}
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 1s, gltfClip: face, easeIn: 1s}
`)
	base := newLinearAnim(2, linearTrack("hero", "morph.thin", 2, 1, 1), linearTrack("hero", "morph.angle", 2, 0, 0))
	mixed, err := cutscene.NewTimelinePlayer(overlay, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}, LoadAnimation: func(string) (*resource.Animation, error) { return base, nil }})
	if err != nil {
		t.Fatal(err)
	}
	mixed.Seek(500 * time.Millisecond)
	check(.75)
	mixed.Seek(1500 * time.Millisecond)
	check(1)
	mixed.Reset()
	check(.25)
}

// TestGLTFClipLODLevel plays glTF clips that move the coarser LOD level of a node and its morph weights, beside one for the node itself, and checks that the level is moved, restored by Reset and sampled to channels of its own that ExportGLB writes (#5230).
func TestGLTFClipLODLevel(t *testing.T) {
	doc := loadCutsceneMorphCube(t)
	cube := doc.Animations[0].Channels[0].TargetNode
	level := doc.Nodes[cube]
	level.Name, level.Parent, level.Weights = doc.Nodes[cube].Name+"_LOD1", -1, []float32{0.25, 0}
	doc.Nodes = append(doc.Nodes, level)
	far := len(doc.Nodes) - 1
	doc.Nodes[cube].LODs = []int{far}
	clip := func(name string, ni int, x, weight float32) gltf.Animation {
		times := []float32{0, 1}
		return gltf.Animation{Name: name, Duration: 1, Channels: []gltf.AnimationChannel{
			{TargetNode: ni, Path: gltf.PathTranslation, Times: times, Values: []float32{0, 0, 0, x, 0, 0}, Stride: 3, Interpolation: gltf.InterpolationLinear},
			{TargetNode: ni, Path: gltf.PathWeights, Times: times, Values: []float32{0, 0, weight, 0}, Stride: 2, Interpolation: gltf.InterpolationLinear},
		}}
	}
	doc.Animations = []gltf.Animation{clip("far", far, 2, 1), clip("near", cube, 1, 0.5)}
	_, built := buildRigidModelScene(t, doc)
	d, at := built.Drawables[0], built.Models["hero"].Nodes[far]
	if at == nil {
		t.Fatal("no node was built for the animated level")
	}
	timeline := mustParseCutscene(t, `version: 2
kind: timeline
length: 1s
tracks:
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 1s, gltfClip: far}
  - kind: animation
    target: hero
    clips:
      - {start: 0s, duration: 1s, gltfClip: near}
`)
	tl, err := cutscene.NewTimelinePlayer(timeline, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatal(err)
	}
	rest := at.Local
	check := func(when string, x, weight, nearWeight float32) {
		t.Helper()
		w, near := d.LODMorphWeights(1), d.MorphWeights()
		if len(w) != 2 || !near32(w[0], weight, 1e-5) || !near32(near[0], nearWeight, 1e-5) || !near32(at.Local.Pos.X, x, 1e-5) {
			t.Fatalf("%s the level is at %v with weights %v and the node has %v, want X = %v, %v and %v", when, at.Local.Pos, w, near, x, weight, nearWeight)
		}
	}
	nearRest := d.MorphWeights()[0]
	check("at rest", rest.Pos.X, 0.25, nearRest)
	tl.Seek(500 * time.Millisecond)
	check("half way", 1, 0.5, 0.25)
	tl.Reset()
	check("after Reset", rest.Pos.X, 0.25, nearRest)

	anim, err := cutscene.SampleGLTFAnimation(tl, built, 10)
	if err != nil {
		t.Fatal(err)
	}
	check("after sampling", rest.Pos.X, 0.25, nearRest)
	var buf bytes.Buffer
	var report scenemodel.ExportReport
	if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{LODs: true, LODFormat: scenemodel.LODFormatMSFT, Animations: []scenemodel.GLBAnimation{anim}, Report: &report}); err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 0 {
		t.Errorf("Skipped = %+v, want none", report.Skipped)
	}
	out, err := gltf.Load(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ends := make(map[string][]float32)
	for _, ch := range out.Animations[0].Channels {
		ends[out.Nodes[ch.TargetNode].Name+" "+string(ch.Path)] = ch.Values[len(ch.Values)-ch.Stride:]
	}
	name := doc.Nodes[cube].Name
	for target, want := range map[string]float32{name + " translation": 1, name + " weights": 0.5, name + "_LOD1 translation": 2, name + "_LOD1 weights": 1} {
		if got := ends[target]; len(got) == 0 || !near32(got[0], want, 1e-5) {
			t.Errorf("the exported %s ends at %v, want %v", target, got, want)
		}
	}
}
