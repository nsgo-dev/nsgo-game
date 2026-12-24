package cutscene_test

import (
	"bytes"
	"errors"
	"image"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func f32Ptr(v float32) *float32           { return &v }
func vec3Ptr(x, y, z float32) *[3]float32 { return &[3]float32{x, y, z} }

func assertVec3Near(t *testing.T, label string, got, want math3d.Vec3, tol float32) {
	t.Helper()
	if !(math.Abs(float64(got.X-want.X)) <= float64(tol)) ||
		!(math.Abs(float64(got.Y-want.Y)) <= float64(tol)) ||
		!(math.Abs(float64(got.Z-want.Z)) <= float64(tol)) {
		t.Fatalf("%s = %v, want %v (tol %v)", label, got, want, tol)
	}
}

func assertQuatNear(t *testing.T, label string, got, want math3d.Quat, tol float32) {
	t.Helper()
	g, w := got.Norm(), want.Norm()
	dot := g.X*w.X + g.Y*w.Y + g.Z*w.Z + g.W*w.W
	if dot < 0 {
		w = math3d.Quat{X: -w.X, Y: -w.Y, Z: -w.Z, W: -w.W}
	}
	if !(math.Abs(float64(g.X-w.X)) <= float64(tol)) ||
		!(math.Abs(float64(g.Y-w.Y)) <= float64(tol)) ||
		!(math.Abs(float64(g.Z-w.Z)) <= float64(tol)) ||
		!(math.Abs(float64(g.W-w.W)) <= float64(tol)) {
		t.Fatalf("%s = %v, want %v (tol %v)", label, g, w, tol)
	}
}

func assertCamNear(t *testing.T, label string, got, want scene3d.Camera, tol float32) {
	t.Helper()
	assertVec3Near(t, label+".Pos", got.Pos, want.Pos, tol)
	assertQuatNear(t, label+".Rot", got.Rot, want.Rot, tol)
	if !(math.Abs(float64(got.Projection.FOVY-want.Projection.FOVY)) <= float64(tol)) {
		t.Fatalf("%s.FOVY = %v, want %v", label, got.Projection.FOVY, want.Projection.FOVY)
	}
	if !(math.Abs(float64(got.Projection.Aspect-want.Projection.Aspect)) <= float64(tol)) {
		t.Fatalf("%s.Aspect = %v, want %v", label, got.Projection.Aspect, want.Projection.Aspect)
	}
}

func make3DTestSceneDoc() *sceneformat.SceneDoc {
	fov := float32(40)
	sx, sy, sz := float32(12), float32(0.4), float32(12)
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Keep3D",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "floor",
						Y:      -0.2,
						Mesh:   "box",
						ScaleX: &sx,
						ScaleY: &sy,
						ScaleZ: &sz,
					},
					{
						ID:   "hero",
						X:    0,
						Y:    0.5,
						PosZ: 6,
						Mesh: "capsule",
					},
					{
						ID:   "pillar",
						X:    -3,
						Y:    1.2,
						PosZ: -2,
						Mesh: "cylinder",
					},
					{
						ID:   "orb",
						X:    3,
						Y:    1.0,
						PosZ: -2,
						Mesh: "sphere",
					},
					{
						ID:   "boss_cam",
						X:    0,
						Y:    5,
						PosZ: -8,
						RotY: math.Pi, // face +Z toward origin
						Camera: &sceneformat.Camera3DDoc{
							Projection: sceneformat.ProjectionPerspective,
							FOV:        &fov,
						},
					},
					{
						ID: "cam_path",
						Path3D: &sceneformat.Path3DDoc{
							Points: []sceneformat.Path3DPoint{
								{P: [3]float32{-6, 3, 6}},
								{P: [3]float32{6, 3, 6}},
							},
						},
					},
					{
						ID: "hero_path",
						Path3D: &sceneformat.Path3DDoc{
							Points: []sceneformat.Path3DPoint{
								{P: [3]float32{0, 0, 0}},
								{P: [3]float32{4, 0, 0}},
							},
						},
					},
					{
						ID:   "sun",
						RotX: -0.7,
						RotY: 0.4,
						Light: &sceneformat.LightDoc{
							Kind:      sceneformat.LightDirectional,
							Color:     "#fff5e6",
							Intensity: f32Ptr(2.2),
						},
					},
				},
			},
		},
	}
}

func makeHeroStateMachine() *anim3d.StateMachine {
	mkClip := func(name string, y float32) *anim3d.Clip {
		return &anim3d.Clip{
			Name:       name,
			Duration:   time.Second,
			Loop:       true,
			JointCount: 1,
			Tracks: []anim3d.JointTrack{{
				JointIndex:   0,
				Translations: []anim3d.Vec3Keyframe{{Time: 0, Value: math3d.Vec3{Y: y}}},
			}},
		}
	}
	sm := anim3d.NewStateMachine("idle")
	sm.AddState(anim3d.State{Name: "idle", Clip: mkClip("idle", 0)})
	sm.AddState(anim3d.State{Name: "run", Clip: mkClip("run", 1)})
	sm.AddState(anim3d.State{Name: "salute", Clip: mkClip("salute", 2)})
	sm.AddState(anim3d.State{Name: "walk", Clip: mkClip("walk", 0.5)})
	sm.SetState("idle", 0)
	return sm
}

func TestParse3DFixtureRoundTrip(t *testing.T) {
	data, err := os.ReadFile("testdata/keep_intro_3d.cutscene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse(data)
	if err != nil {
		t.Fatalf("Parse keep_intro_3d: %v", err)
	}
	if time.Duration(c.BlendOut) != time.Second {
		t.Fatalf("BlendOut = %v, want 1s", time.Duration(c.BlendOut))
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("3D fixture round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, data)
	}
	back, err := cutscene.Parse(out)
	if err != nil {
		t.Fatalf("Parse encoded: %v", err)
	}
	if !reflect.DeepEqual(back, c) {
		t.Fatalf("parsed round-trip differs:\ngot:  %+v\nwant: %+v", back, c)
	}
}

func TestParseRefusesInvalid3DFieldsAndMixing(t *testing.T) {
	for name, text := range map[string]string{
		"v1 blendOut":         "version: 1\nsource: asset:a.mp4\nblendOut: 500ms\n",
		"video blendOut":      "version: 2\nkind: video\nsource: asset:a.mp4\nblendOut: 500ms\n",
		"neg blendOut":        "version: 2\nkind: timeline\nlength: 2s\nblendOut: -100ms\n",
		"blendOut > length":   "version: 2\nkind: timeline\nlength: 2s\nblendOut: 3s\n",
		"mix 2d and 3d":       "version: 2\nkind: timeline\nlength: 4s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 2, 5]\n        lookAt: [0, 0, 0]\n      - start: 2s\n        duration: 2s\n        action: hold\n        target: hero\n",
		"shot no pos":         "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        lookAt: [0, 0, 0]\n",
		"shot no orient":      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 2, 5]\n",
		"shot both euler+at":  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 2, 5]\n        lookAt: [0, 0, 0]\n        euler: [0, 0, 0]\n",
		"shot offset no tgt":  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 2, 5]\n        lookAt: [0, 0, 0]\n        offset: [0, 1, 0]\n",
		"shot bad fov 0":      "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 2, 5]\n        lookAt: [0, 0, 0]\n        fov: 0\n",
		"shot bad fov 180":    "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 2, 5]\n        lookAt: [0, 0, 0]\n        fov: 180\n",
		"move empty":          "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move\n        fromPos: [0, 2, 5]\n",
		"move fromFov no fov": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move\n        toPos: [1, 2, 3]\n        fromFov: 50\n",
		"move mix euler+at":   "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move\n        toPos: [1, 2, 3]\n        toLookAt: [0, 0, 0]\n        toEuler: [0, 10, 0]\n",
		"orbit no radius":     "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: orbit\n        target: hero\n        endAngle: 90\n",
		"orbit neg radius":    "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: orbit\n        target: hero\n        radius: -2\n        endAngle: 90\n",
		"orbit no endAngle":   "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: orbit\n        target: hero\n        radius: 5\n",
		"dolly no path":       "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: dolly\n        target: hero\n",
		"dolly target+lookAt": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: dolly\n        path: cam_path\n        target: hero\n        lookAt: [0, 0, 0]\n",
		"useCamera no target": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: useCamera\n",
		"useCamera extra pos": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: useCamera\n        target: boss_cam\n        pos: [1, 2, 3]\n",
		"move3d empty":        "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n",
		"move3d path+toPos":   "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n        path: hero_path\n        toPos: [1, 0, 0]\n",
		"move3d fromYaw only": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n        toPos: [1, 0, 0]\n        fromYaw: 45\n",
		"move3d fromPos only": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n        fromPos: [1, 0, 0]\n        toRot: [0, 90, 0]\n",
		"move3d fromRot only": "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n        toPos: [1, 0, 0]\n        fromRot: [0, 45, 0]\n",
		"move3d toRot+toYaw":  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n        toRot: [0, 45, 0]\n        toYaw: 90\n",
		"move3d fromScale":    "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move3d\n        toPos: [1, 0, 0]\n        fromScale: [1, 1, 1]\n",
		"state with toScale":  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: state\n        state: idle\n        toScale: [2, 2, 2]\n",
		"camera with toRot":   "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: move\n        toPos: [1, 2, 3]\n        toRot: [0, 10, 0]\n",
		"neg crossfade":       "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: state\n        state: idle\n        crossfade: -50ms\n",
		"2d walk with 3d":     "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        action: walk\n        toX: 10\n        crossfade: 100ms\n",
		"dialogue with fov":   "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: dialogue\n    clips:\n      - start: 0s\n        duration: 1s\n        line: a.b\n        fov: 60\n",
		"blank target":        "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 1, 5]\n        lookAt: [0, 0, 0]\n        target: \"   \"\n",
		"blank path":          "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move3d\n        toPos: [1, 0, 0]\n        path: \"   \"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if c, err := cutscene.Parse([]byte(text)); err == nil {
				t.Fatalf("%s: parsed %+v, want error", name, c)
			} else if !strings.Contains(err.Error(), "fix: ") {
				t.Fatalf("%s: error %q lacks fix guidance", name, err)
			}
		})
	}

	// Non-finite floats in 3D vector and scalar fields must be rejected.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name string
		clip cutscene.Clip
	}{
		{"nan pos", cutscene.Clip{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionShot, Pos: &[3]float32{nan, 0, 0}, LookAt: vec3Ptr(0, 0, 0)}},
		{"inf lookAt", cutscene.Clip{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionShot, Pos: vec3Ptr(0, 1, 5), LookAt: &[3]float32{0, inf, 0}}},
		{"nan fov", cutscene.Clip{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionShot, Pos: vec3Ptr(0, 1, 5), LookAt: vec3Ptr(0, 0, 0), FOV: &nan}},
		{"inf radius", cutscene.Clip{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionOrbit, LookAt: vec3Ptr(0, 0, 0), Radius: &inf, EndAngle: f32Ptr(90)}},
	} {
		c := cutscene.Cutscene{
			Version: cutscene.CurrentVersion,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks:  []cutscene.Track{{Kind: cutscene.TrackCamera, Clips: []cutscene.Clip{tc.clip}}},
		}
		if err := cutscene.Validate(c); err == nil {
			t.Errorf("%s: Validate accepted non-finite value", tc.name)
		}
	}
}

func TestTimeline3DCameraActionsActorsBlendOutAndSeekEquality(t *testing.T) {
	data, err := os.ReadFile("testdata/keep_intro_3d.cutscene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	buildHarness := func() (*cutscene.TimelinePlayer, *scenemodel.Built, *anim3d.StateMachine, scene3d.Camera) {
		doc := make3DTestSceneDoc()
		root := scene3d.NewNode("root")
		built, err := scenemodel.Build(doc, root, nil)
		if err != nil {
			t.Fatal(err)
		}
		sm := makeHeroStateMachine()
		gameplayCam := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
		gameplayCam.LookAt(math3d.Vec3{X: 4, Y: 1, Z: 0}, math3d.Vec3Up())

		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built:          built,
				Aspect:         16.0 / 9.0,
				GameplayCamera: func() scene3d.Camera { return gameplayCam },
				StateMachine: func(actorID string) *anim3d.StateMachine {
					if actorID == "hero" {
						return sm
					}
					return nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return tl, built, sm, gameplayCam
	}

	stepPlayer, stepBuilt, stepSM, gameplayCam := buildHarness()
	seekPlayer, _, _, _ := buildHarness()

	stepPlayer.Play()
	stepTo := func(target time.Duration) {
		const dt = 50 * time.Millisecond
		for stepPlayer.Time() < target {
			d := min(dt, target-stepPlayer.Time())
			stepPlayer.Update(d)
			stepSM.Update(d)
		}
	}

	// 1. t = 1.0s: shot1 (pos=[0,4,12], target=hero+[0,1.2,0], fov=55), hero running 25% of [0,0,6]->[0,0,0].
	stepTo(1 * time.Second)
	cam1, ok := stepPlayer.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	assertVec3Near(t, "shot1.Pos", cam1.Pos, math3d.Vec3{X: 0, Y: 4, Z: 12}, 1e-3)
	if !(math.Abs(float64(cam1.Projection.FOVY-math3d.DegToRad(55))) <= 1e-4) {
		t.Fatalf("shot1.FOVY = %v, want 55deg", cam1.Projection.FOVY)
	}
	heroZ1 := float32(6 * (1 - cutscene.EaseInOut.At(0.25)))
	wantLook1 := math3d.LookRotation(math3d.Vec3{X: 0, Y: 1.2, Z: heroZ1}.Sub(cam1.Pos), math3d.Vec3Up())
	assertQuatNear(t, "shot1.Rot", cam1.Rot, wantLook1, 1e-3)
	assertVec3Near(t, "hero node @1s", stepBuilt.Objects["hero"].Local.Pos, math3d.Vec3{X: 0, Y: 0, Z: heroZ1}, 1e-3)
	if stepSM.CurrentState() != "run" {
		t.Fatalf("hero anim state @1s = %q, want run", stepSM.CurrentState())
	}

	// Verify Seek equality at 1.0s.
	seekPlayer.Seek(1 * time.Second)
	seekCam1, _ := seekPlayer.Camera3D()
	assertCamNear(t, "Seek(1s) vs Step(1s)", seekCam1, cam1, 1e-4)

	// 2. t = 3.0s: move1 midpoint (u=0.5, easeInOut -> 0.5), blending from shot1 end to [3,3,6] looking at [0,1.2,0] fov=45.
	stepTo(3 * time.Second)
	cam3, _ := stepPlayer.Camera3D()
	assertVec3Near(t, "move1@3s.Pos", cam3.Pos, math3d.Vec3{X: 1.5, Y: 3.5, Z: 9}, 1e-3)
	if !(math.Abs(float64(cam3.Projection.FOVY-math3d.DegToRad(50))) <= 1e-3) {
		t.Fatalf("move1@3s.FOVY = %v, want 50deg", cam3.Projection.FOVY)
	}
	seekPlayer.Seek(3 * time.Second)
	seekCam3, _ := seekPlayer.Camera3D()
	assertCamNear(t, "Seek(3s) vs Step(3s)", seekCam3, cam3, 1e-4)

	// 3. t = 4.1s: hero entered salute with 250ms crossfade; check StateMachine is actively blending!
	stepTo(4100 * time.Millisecond)
	if stepSM.CurrentState() != "salute" || !stepSM.IsBlending() {
		t.Fatalf("hero @4.1s state=%q blending=%v, want salute + blending", stepSM.CurrentState(), stepSM.IsBlending())
	}

	// 4. t = 5.0s: orbit1 midpoint (angle = 45deg, radius = 6, height = 2.5, center = hero(0,0,0)+[0,1.2,0]).
	stepTo(5 * time.Second)
	cam5, _ := stepPlayer.Camera3D()
	s45 := float32(math.Sin(math.Pi / 4))
	wantOrbitPos := math3d.Vec3{X: 6 * s45, Y: 1.2 + 2.5, Z: 6 * s45}
	assertVec3Near(t, "orbit1@5s.Pos", cam5.Pos, wantOrbitPos, 1e-3)
	wantOrbitRot := math3d.LookRotation(math3d.Vec3{X: 0, Y: 1.2, Z: 0}.Sub(wantOrbitPos), math3d.Vec3Up())
	assertQuatNear(t, "orbit1@5s.Rot", cam5.Rot, wantOrbitRot, 1e-3)
	seekPlayer.Seek(5 * time.Second)
	seekCam5, _ := seekPlayer.Camera3D()
	assertCamNear(t, "Seek(5s) vs Step(5s)", seekCam5, cam5, 1e-4)

	// 5. t = 7.0s: dolly1 midpoint (u=0.5, easeOut) along cam_path [-6,3,6]->[6,3,6], hero walking along hero_path [0,0,0]->[4,0,0] facing +X (yaw = -pi/2).
	stepTo(7 * time.Second)
	cam7, _ := stepPlayer.Camera3D()
	eDolly := float32(cutscene.EaseOut.At(0.5))
	wantDollyPos := math3d.Vec3{X: -6 + 12*eDolly, Y: 3, Z: 6}
	assertVec3Near(t, "dolly1@7s.Pos", cam7.Pos, wantDollyPos, 1e-2)
	heroPos7, heroYaw7, ok := stepPlayer.ActorPose3D("hero")
	if !ok {
		t.Fatal("ActorPose3D(hero) returned false")
	}
	assertVec3Near(t, "hero_path@7s.Pos", heroPos7, math3d.Vec3{X: 1, Y: 0, Z: 0}, 1e-2)
	if !(math.Abs(float64(heroYaw7-(-math.Pi/2))) <= 1e-2) {
		t.Fatalf("hero_path@7s.Yaw = %v, want -pi/2 (facing +X)", heroYaw7)
	}
	seekPlayer.Seek(7 * time.Second)
	seekCam7, _ := seekPlayer.Camera3D()
	assertCamNear(t, "Seek(7s) vs Step(7s)", seekCam7, cam7, 1e-4)

	// 6. t = 8.5s: useCamera (boss_cam at [0,5,-8], rotY=pi, fov=40) before blendOut (starts at 9.0s).
	stepTo(8500 * time.Millisecond)
	cam85, _ := stepPlayer.Camera3D()
	assertVec3Near(t, "useCamera@8.5s.Pos", cam85.Pos, math3d.Vec3{X: 0, Y: 5, Z: -8}, 1e-3)
	if !(math.Abs(float64(cam85.Projection.FOVY-math3d.DegToRad(40))) <= 1e-4) {
		t.Fatalf("useCamera@8.5s.FOVY = %v, want 40deg", cam85.Projection.FOVY)
	}

	// 7. t = 9.5s: halfway through 1s blendOut ([9s, 10s]) — equals boss_cam.Lerp(&gameplayCam, 0.5)!
	stepTo(9500 * time.Millisecond)
	cam95, _ := stepPlayer.Camera3D()
	wantMidBlend := cam85.Lerp(&gameplayCam, 0.5)
	assertCamNear(t, "blendOut@9.5s", cam95, wantMidBlend, 1e-3)
	seekPlayer.Seek(9500 * time.Millisecond)
	seekCam95, _ := seekPlayer.Camera3D()
	assertCamNear(t, "Seek(9.5s) vs Step(9.5s)", seekCam95, cam95, 1e-4)

	// 8. t = 10.0s: finished — Camera3D equals exact gameplayCam, hero at end of hero_path [4, 0, 0].
	stepTo(10 * time.Second)
	if !stepPlayer.Done() || stepPlayer.Playing() {
		t.Fatalf("at 10s done=%v playing=%v, want true/false", stepPlayer.Done(), stepPlayer.Playing())
	}
	cam10, _ := stepPlayer.Camera3D()
	assertCamNear(t, "blendOut@10s == gameplayCam", cam10, gameplayCam, 1e-4)
	heroEnd, _, _ := stepPlayer.ActorPose3D("hero")
	assertVec3Near(t, "hero@10s", heroEnd, math3d.Vec3{X: 4, Y: 0, Z: 0}, 1e-3)

	// Backward Seek scrubbing reproduces earlier timestamps identically.
	seekPlayer.Seek(1 * time.Second)
	seekBack1, _ := seekPlayer.Camera3D()
	assertCamNear(t, "backward Seek(1s)", seekBack1, cam1, 1e-4)

	// Reset restores initial node transforms, initial anim state, and initial camera.
	stepPlayer.Reset()
	assertVec3Near(t, "Reset hero node", stepBuilt.Objects["hero"].Local.Pos, math3d.Vec3{X: 0, Y: 0.5, Z: 6}, 1e-4)
	if stepSM.CurrentState() != "idle" {
		t.Fatalf("Reset hero anim state = %q, want idle", stepSM.CurrentState())
	}
}

func TestTimeline3DSkipReachesFinalStateAndGuardsEdgeCases(t *testing.T) {
	data, err := os.ReadFile("testdata/keep_intro_3d.cutscene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	doc := make3DTestSceneDoc()
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	gameplayCam := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2, Y: 4, Z: 9}, math3d.DegToRad(62), 16.0/9.0, 0.1, 200)
	gameplayCam.LookAt(math3d.Vec3{X: 4, Y: 1, Z: 0}, math3d.Vec3Up())

	var results []cutscene.Result
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:          built,
			GameplayCamera: func() scene3d.Camera { return gameplayCam },
			StateMachine:   func(string) *anim3d.StateMachine { return makeHeroStateMachine() },
		},
		OnDone: func(r cutscene.Result) { results = append(results, r) },
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Play()

	// dt <= 0 must be a safe no-op.
	tl.Update(0)
	tl.Update(-100 * time.Millisecond)
	if tl.Time() != 0 {
		t.Fatalf("Update(<=0) moved time to %v", tl.Time())
	}

	// Advance past skipAfter (500ms) to 1s, then Skip.
	tl.Update(time.Second)
	if !tl.Skip() {
		t.Fatal("Skip returned false after skipAfter")
	}
	// Result.Position reports where the user skipped (1s), while scene reaches deterministic final state (10s).
	if len(results) != 1 || results[0].Reason != cutscene.Skipped || results[0].Position != time.Second {
		t.Fatalf("results = %+v, want Skipped at 1s", results)
	}
	camAfterSkip, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D false after skip")
	}
	assertCamNear(t, "Camera3D after Skip == gameplayCam", camAfterSkip, gameplayCam, 1e-4)
	assertVec3Near(t, "hero node after Skip", built.Objects["hero"].Local.Pos, math3d.Vec3{X: 4, Y: 0, Z: 0}, 1e-3)
}

func TestTimeline3DEulerShotAndMoveAndReentrantCallbacks(t *testing.T) {
	c := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{
			{
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{
					{
						Start:    0,
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionShot,
						Pos:      vec3Ptr(0, 2, 5),
						Euler:    vec3Ptr(-15, 30, 0),
						FOV:      f32Ptr(50),
					},
					{
						Start:     cutscene.Duration(time.Second),
						Duration:  cutscene.Duration(time.Second),
						Action:    cutscene.ActionMove,
						FromEuler: vec3Ptr(-15, 30, 0),
						ToEuler:   vec3Ptr(0, -30, 0),
						ToPos:     vec3Ptr(4, 2, 5),
						FOV:       f32Ptr(70),
					},
				},
			},
			{
				Kind:   cutscene.TrackActor,
				Target: "hero",
				Clips: []cutscene.Clip{
					{
						Start:    0,
						Duration: cutscene.Duration(2 * time.Second),
						Action:   cutscene.ActionMove3D,
						FromPos:  vec3Ptr(0, 0, 0),
						ToPos:    vec3Ptr(0, 0, -4),
						FromYaw:  f32Ptr(0),
						ToYaw:    f32Ptr(90),
						State:    "walk",
					},
				},
			},
		},
	}

	var doneCalls int
	var tl *cutscene.TimelinePlayer
	var err error
	tl, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Aspect:       1.5,
			StateMachine: func(string) *anim3d.StateMachine { return makeHeroStateMachine() },
			OnActorPose3D: func(actorID string, pos math3d.Vec3, yaw float32) {
				// Re-entrantly stop at 1.5s from inside callback; must not panic or double-fire OnDone.
				if tl != nil && tl.Time() >= 1500*time.Millisecond && tl.Playing() {
					tl.Stop()
				}
			},
		},
		OnDone: func(r cutscene.Result) { doneCalls++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Play()
	tl.Update(500 * time.Millisecond)
	cam05, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D false")
	}
	wantRot := math3d.QuatFromEuler(math3d.DegToRad(-15), math3d.DegToRad(30), 0)
	assertQuatNear(t, "euler shot rot", cam05.Rot, wantRot, 1e-4)

	// Step to 1.5s -> triggers re-entrant Stop inside OnActorPose3D.
	tl.Update(time.Second)
	if !tl.Done() || doneCalls != 1 {
		t.Fatalf("after re-entrant Stop: done=%v doneCalls=%d, want true/1", tl.Done(), doneCalls)
	}
}

func TestTimeline3DDrivesAnim3DGraph(t *testing.T) {
	// Build a minimal glTF document with two named clips and an AnimGraph resource.
	doc := &gltf.Document{
		Nodes: []gltf.Node{{Name: "root", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Animations: []gltf.Animation{
			{
				Name:     "idle",
				Duration: 1,
				Channels: []gltf.AnimationChannel{{
					TargetNode:    0,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, 0, 0, 0, 0, 0},
					Stride:        3,
				}},
			},
			{
				Name:     "wave",
				Duration: 1,
				Channels: []gltf.AnimationChannel{{
					TargetNode:    0,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, 1, 0, 0, 1, 0},
					Stride:        3,
				}},
			},
		},
	}
	agYAML := []byte(`type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: idle
          - name: wave
            clip: wave
        transitions:
          - from: idle
            to: wave
            xfade: 0.2
`)
	lib := resource.NewLibrary(fstest.MapFS{"hero.animgraph.yaml": {Data: agYAML}})
	graph, err := anim3d.LoadGraph(lib, "hero.animgraph.yaml", doc)
	if err != nil {
		t.Fatalf("LoadGraph: %v", err)
	}

	c := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{{
			Kind:   cutscene.TrackActor,
			Target: "hero",
			Clips: []cutscene.Clip{{
				Start:     cutscene.Duration(500 * time.Millisecond),
				Duration:  cutscene.Duration(time.Second),
				Action:    cutscene.ActionState,
				State:     "wave",
				Crossfade: cutscene.Duration(200 * time.Millisecond),
			}},
		}},
	}

	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Graph: func(actorID string) *anim3d.Graph {
				if actorID == "hero" {
					return graph
				}
				return nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Play()
	if graph.CurrentState() != "idle" {
		t.Fatalf("initial graph state = %q, want idle", graph.CurrentState())
	}
	tl.Update(600 * time.Millisecond)
	if graph.CurrentState() != "wave" {
		t.Fatalf("graph state @600ms = %q, want wave", graph.CurrentState())
	}
	tl.Reset()
	if graph.CurrentState() != "idle" {
		t.Fatalf("graph state after Reset = %q, want idle", graph.CurrentState())
	}
}

func TestNewTimelinePlayerRefusesDimensionAndTargetMismatches(t *testing.T) {
	cut3D := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				ID:       "shot_bad",
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionShot,
				Pos:      vec3Ptr(0, 2, 5),
				LookAt:   vec3Ptr(0, 0, 0),
			}},
		}},
	}
	cut2D := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				ID:       "hold_bad",
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionHold,
				ToX:      f32Ptr(10),
				ToY:      f32Ptr(20),
			}},
		}},
	}

	// 3D cutscene against 2D BuiltScene -> error naming clip.
	if _, err := cutscene.NewTimelinePlayer(cut3D, cutscene.TimelineTarget{Scene: floor1Scene(t)}); err == nil || !strings.Contains(err.Error(), "shot_bad") {
		t.Fatalf("3D on 2D BuiltScene err = %v, want error naming shot_bad", err)
	} else {
		assertTimelineField(t, err, "tracks[0].clips[0].action")
	}
	// 3D cutscene against version 2 SceneDoc -> error naming clip.
	v2Doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "world"}}}
	if _, err := cutscene.NewTimelinePlayer(cut3D, cutscene.TimelineTarget{Doc: v2Doc}); err == nil || !strings.Contains(err.Error(), "shot_bad") {
		t.Fatalf("3D on v2 SceneDoc err = %v, want error naming shot_bad", err)
	} else {
		assertTimelineField(t, err, "tracks[0].clips[0].action")
	}
	// 2D cutscene against 3D Scene3DTarget -> error naming clip.
	if _, err := cutscene.NewTimelinePlayer(cut2D, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: make3DTestSceneDoc()}}); err == nil || !strings.Contains(err.Error(), "hold_bad") {
		t.Fatalf("2D on Scene3DTarget err = %v, want error naming hold_bad", err)
	} else {
		assertTimelineField(t, err, "tracks[0].clips[0].action")
	}
	// useCamera targeting non-camera object -> error.
	badUseCam := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				ID:       "bad_cam",
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionUseCamera,
				Target:   "hero",
			}},
		}},
	}
	if _, err := cutscene.NewTimelinePlayer(badUseCam, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: make3DTestSceneDoc()}}); err == nil || !strings.Contains(err.Error(), "not a 3D camera") {
		t.Fatalf("useCamera on non-camera err = %v, want camera error", err)
	} else {
		assertTimelineField(t, err, "tracks[0].clips[0].target")
	}
	// dolly targeting non-Path3D object -> error.
	badDolly := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				ID:       "bad_dolly",
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionDolly,
				Path:     "hero",
			}},
		}},
	}
	if _, err := cutscene.NewTimelinePlayer(badDolly, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: make3DTestSceneDoc()}}); err == nil || !strings.Contains(err.Error(), "Path3D") {
		t.Fatalf("dolly on non-Path3D err = %v, want Path3D error", err)
	} else {
		assertTimelineField(t, err, "tracks[0].clips[0].path")
	}
}

func assertTimelineField(t *testing.T, err error, want string) {
	t.Helper()
	var fieldErr *cutscene.TimelineFieldError
	if !errors.As(err, &fieldErr) || fieldErr.Field != want {
		t.Fatalf("TimelineFieldError = %#v, want field %q", fieldErr, want)
	}
	var loadErr *loaderr.Error
	if !errors.As(err, &loadErr) || loadErr.Field != want {
		t.Fatalf("loaderr.Error = %#v, want field %q", loadErr, want)
	}
}

// TestTimeline3DShotGolden poses a 3D test scene with a cutscene shot + move3d clip, renders it through scenemodel.Renderer on the software GPU, and compares it against testdata/golden/shot3d.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestTimeline3DShotGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	doc := make3DTestSceneDoc()
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	c := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{
			{
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{{
					ID:       "hero_shot",
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Action:   cutscene.ActionShot,
					Pos:      vec3Ptr(4.5, 3.2, 6.0),
					Target:   "hero",
					Offset:   vec3Ptr(0, 0.4, 0),
					FOV:      f32Ptr(50),
				}},
			},
			{
				Kind:   cutscene.TrackActor,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Action:   cutscene.ActionMove3D,
					FromPos:  vec3Ptr(0, 0.5, 4),
					ToPos:    vec3Ptr(0, 0.5, -1),
				}},
			},
		},
	}

	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:    built,
			Renderer: r,
			Aspect:   float32(width) / float32(height),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(time.Second)

	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	if _, err := r.Prepare(&cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "cutscene3d.golden",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x1e293b),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	assertGolden3D(t, gametest.GoldenPath("", "shot3d"), img)
}

func assertGolden3D(t *testing.T, path string, got *image.RGBA) {
	t.Helper()
	gametest.AssertGoldenTolerant(t, path, got, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
}

func isFiniteVec3(v math3d.Vec3) bool {
	return !math.IsNaN(float64(v.X)) && !math.IsInf(float64(v.X), 0) &&
		!math.IsNaN(float64(v.Y)) && !math.IsInf(float64(v.Y), 0) &&
		!math.IsNaN(float64(v.Z)) && !math.IsInf(float64(v.Z), 0)
}

func isFiniteQuat(q math3d.Quat) bool {
	return !math.IsNaN(float64(q.X)) && !math.IsInf(float64(q.X), 0) &&
		!math.IsNaN(float64(q.Y)) && !math.IsInf(float64(q.Y), 0) &&
		!math.IsNaN(float64(q.Z)) && !math.IsInf(float64(q.Z), 0) &&
		!math.IsNaN(float64(q.W)) && !math.IsInf(float64(q.W), 0)
}

func TestTimeline3DDegenerateGeometryBlendOutShortestArcAndSceneIs3D(t *testing.T) {
	// Degenerate zero-length Path3D, pos == lookAt, straight-down lookAt, BlendOut == Length, and shortest-arc yaw across +-180deg.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", X: 0, Y: 0, PosZ: 0, Mesh: "capsule"},
				{
					ID: "zero_path",
					Path3D: &sceneformat.Path3DDoc{
						Points: []sceneformat.Path3DPoint{
							{P: [3]float32{2, 1, 3}},
							{P: [3]float32{2, 1, 3}},
						},
					},
				},
			},
		}},
	}
	c := cutscene.Cutscene{
		Version:  cutscene.CurrentVersion,
		Kind:     cutscene.KindTimeline,
		Length:   cutscene.Duration(3 * time.Second),
		BlendOut: cutscene.Duration(3 * time.Second), // BlendOut == Length
		Tracks: []cutscene.Track{
			{
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{
					{
						Start:    0,
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionShot,
						Pos:      vec3Ptr(1, 2, 3),
						LookAt:   vec3Ptr(1, 2, 3), // pos == lookAt
					},
					{
						Start:    cutscene.Duration(time.Second),
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionShot,
						Pos:      vec3Ptr(0, 5, 0),
						LookAt:   vec3Ptr(0, 0, 0), // straight down collinear with up
					},
					{
						Start:    cutscene.Duration(2 * time.Second),
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionDolly,
						Path:     "zero_path",
					},
				},
			},
			{
				Kind:   cutscene.TrackActor,
				Target: "hero",
				Clips: []cutscene.Clip{
					{
						Start:    0,
						Duration: cutscene.Duration(2 * time.Second),
						Action:   cutscene.ActionMove3D,
						FromPos:  vec3Ptr(0, 0, 0),
						ToPos:    vec3Ptr(0, 0, 0),
						FromYaw:  f32Ptr(170),
						ToYaw:    f32Ptr(-170), // shortest arc is +20deg through 180deg
					},
					{
						Start:    cutscene.Duration(2 * time.Second),
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionMove3D,
						Path:     "zero_path",
					},
				},
			},
		},
	}

	gameplayCam := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: 10, Y: 4, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Doc:            doc,
			GameplayCamera: func() scene3d.Camera { return gameplayCam },
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, at := range []time.Duration{0, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 2500 * time.Millisecond, 3 * time.Second} {
		tl.Seek(at)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatalf("at %v: Camera3D false", at)
		}
		if !isFiniteVec3(cam.Pos) || !isFiniteQuat(cam.Rot) {
			t.Fatalf("at %v: non-finite camera pos=%v rot=%v", at, cam.Pos, cam.Rot)
		}
		pos, yaw, ok := tl.ActorPose3D("hero")
		if !ok || !isFiniteVec3(pos) || math.IsNaN(float64(yaw)) || math.IsInf(float64(yaw), 0) {
			t.Fatalf("at %v: invalid hero pose pos=%v yaw=%v ok=%v", at, pos, yaw, ok)
		}
	}

	// Shortest-arc check at t = 1s (midpoint of 170 -> -170 deg is +-180 deg = +-pi rad, NOT 0).
	tl.Seek(time.Second)
	_, midYaw, _ := tl.ActorPose3D("hero")
	if !(math.Abs(math.Abs(float64(midYaw))-math.Pi) <= 1e-3) {
		t.Fatalf("shortest-arc midYaw = %v rad, want +-pi", midYaw)
	}

	// BlendOut == Length: at t = 0 alpha = 0 (pure shot), at t = 3s alpha = 1 (gameplayCam).
	tl.Seek(0)
	cam0, _ := tl.Camera3D()
	assertVec3Near(t, "BlendOut==Length @0", cam0.Pos, math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-4)
	tl.Seek(3 * time.Second)
	camEnd, _ := tl.Camera3D()
	assertCamNear(t, "BlendOut==Length @end", camEnd, gameplayCam, 1e-4)

	// SceneIs3D recognizes Terrain and Lightmap objects in v4 scenes.
	terrainDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "t", Terrain: "maps/h.terrain.yaml"}}}},
	}
	if !cutscene.SceneIs3D(terrainDoc) {
		t.Fatal("SceneIs3D returned false for Terrain scene")
	}
	lmDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Lightmap: &sceneformat.LightmapDoc{Static: true}}}}},
	}
	if !cutscene.SceneIs3D(lmDoc) {
		t.Fatal("SceneIs3D returned false for Lightmap scene")
	}
}

func TestTimeline3DReentrantSkipAndSeekPreserveNewPose(t *testing.T) {
	c := cutscene.Cutscene{
		Version:   cutscene.CurrentVersion,
		Kind:      cutscene.KindTimeline,
		Length:    cutscene.Duration(4 * time.Second),
		BlendOut:  cutscene.Duration(time.Second),
		Skippable: true,
		Tracks: []cutscene.Track{
			{
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{
					{
						Start:    0,
						Duration: cutscene.Duration(4 * time.Second),
						Action:   cutscene.ActionShot,
						Pos:      vec3Ptr(0, 2, 10),
						LookAt:   vec3Ptr(0, 0, 0),
					},
				},
			},
			{
				Kind:   cutscene.TrackActor,
				Target: "hero",
				Clips: []cutscene.Clip{
					{
						Start:    0,
						Duration: cutscene.Duration(4 * time.Second),
						Action:   cutscene.ActionMove3D,
						FromPos:  vec3Ptr(0, 0, 0),
						ToPos:    vec3Ptr(8, 0, 0),
					},
				},
			},
			{
				Kind: cutscene.TrackDialogue,
				Clips: []cutscene.Clip{
					{
						Start:    cutscene.Duration(time.Second),
						Duration: cutscene.Duration(2 * time.Second),
						Line:     "intro.line",
					},
				},
			},
		},
	}

	gameplayCam := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: 20, Y: 5, Z: 20}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	var doneCount int
	var dialogueAfterDone bool
	var tl *cutscene.TimelinePlayer
	var err error
	tl, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			GameplayCamera: func() scene3d.Camera { return gameplayCam },
			OnActorPose3D: func(actorID string, pos math3d.Vec3, yaw float32) {
				if tl != nil && tl.Time() == 2*time.Second && tl.CanSkip() {
					tl.Skip()
				}
			},
		},
		OnDialogue: func(dl cutscene.DialogueLine) {
			if doneCount > 0 && dl.Active {
				dialogueAfterDone = true
			}
		},
		OnDone: func(r cutscene.Result) { doneCount++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Play()
	tl.Update(2 * time.Second)
	if !tl.Done() || doneCount != 1 {
		t.Fatalf("after re-entrant Skip: done=%v doneCount=%d, want true/1", tl.Done(), doneCount)
	}
	if dialogueAfterDone || tl.ActiveDialogue().Active {
		t.Fatalf("dialogue leaked after re-entrant Skip: afterDone=%v active=%v", dialogueAfterDone, tl.ActiveDialogue().Active)
	}
	// Final skipped camera (gameplayCam) and final actor pos [8,0,0] must NOT be overwritten by the stale outer Update(2s).
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D false")
	}
	assertCamNear(t, "camera after re-entrant Skip", cam, gameplayCam, 1e-4)
	heroPos, _, _ := tl.ActorPose3D("hero")
	assertVec3Near(t, "hero after re-entrant Skip", heroPos, math3d.Vec3{X: 8, Y: 0, Z: 0}, 1e-4)
}

func TestTimeline3DStateMachineFallbackToGraphRestoresInitState(t *testing.T) {
	doc := &gltf.Document{
		Nodes: []gltf.Node{{Name: "root", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Animations: []gltf.Animation{
			{
				Name:     "idle",
				Duration: 1,
				Channels: []gltf.AnimationChannel{{
					TargetNode:    0,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, 0, 0, 0, 0, 0},
					Stride:        3,
				}},
			},
			{
				Name:     "wave",
				Duration: 1,
				Channels: []gltf.AnimationChannel{{
					TargetNode:    0,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, 1, 0, 0, 1, 0},
					Stride:        3,
				}},
			},
		},
	}
	agYAML := []byte(`type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: idle
          - name: wave
            clip: wave
`)
	lib := resource.NewLibrary(fstest.MapFS{"hero.animgraph.yaml": {Data: agYAML}})
	graph, err := anim3d.LoadGraph(lib, "hero.animgraph.yaml", doc)
	if err != nil {
		t.Fatal(err)
	}
	c := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(3 * time.Second),
		Tracks: []cutscene.Track{{
			Kind:   cutscene.TrackActor,
			Target: "hero",
			Clips: []cutscene.Clip{{
				Start:    cutscene.Duration(time.Second),
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionState,
				State:    "wave",
			}},
		}},
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			// Both callbacks provided; StateMachine returns nil for "hero", falling through to Graph.
			StateMachine: func(actorID string) *anim3d.StateMachine { return nil },
			Graph: func(actorID string) *anim3d.Graph {
				if actorID == "hero" {
					return graph
				}
				return nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Play()
	tl.Seek(1500 * time.Millisecond)
	if graph.CurrentState() != "wave" {
		t.Fatalf("graph @1.5s = %q, want wave", graph.CurrentState())
	}
	// Leaving the state clip (gap at 2.5s) and Reset() must restore initial state "idle" via Graph!
	tl.Seek(2500 * time.Millisecond)
	if graph.CurrentState() != "idle" {
		t.Fatalf("graph @2.5s (gap) = %q, want idle", graph.CurrentState())
	}
	tl.Seek(1500 * time.Millisecond)
	tl.Reset()
	if graph.CurrentState() != "idle" {
		t.Fatalf("graph after Reset = %q, want idle", graph.CurrentState())
	}
}

func TestParseCameraShakeClip(t *testing.T) {
	raw := []byte(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 1s, action: shake, posAmplitude: [0.2, 0.1, 0.1], rotAmplitude: [1, 2, 3], frequency: 12, decay: 1, strength: 1, seed: 7}
`)
	c, err := cutscene.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cl := c.Tracks[0].Clips[0]
	if cl.Action != cutscene.ActionShake || cl.ShakeSeed != 7 || cl.ShakeFrequency == nil {
		t.Fatalf("shake clip = %+v", cl)
	}
}

func TestTimeline3DUseCameraCarriesLensShift(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ShiftCutscene",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "main_cam",
					Y:    1.6,
					PosZ: 12,
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(50),
						ShiftX:     sceneformat.Float32(-0.1),
						ShiftY:     sceneformat.Float32(0.25),
						Current:    true,
					},
				},
				{
					ID:   "ortho_cam",
					Y:    2,
					PosZ: 10,
					Camera: &sceneformat.Camera3DDoc{
						Projection:  sceneformat.ProjectionOrthographic,
						OrthoHeight: sceneformat.Float32(8),
						ShiftX:      sceneformat.Float32(0.2),
						ShiftY:      sceneformat.Float32(-0.15),
					},
				},
			},
		}},
	}

	c := cutscene.Cutscene{
		Version:  cutscene.CurrentVersion,
		Kind:     cutscene.KindTimeline,
		Length:   cutscene.Duration(2 * time.Second),
		BlendOut: cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{
				{
					Start:    0,
					Duration: cutscene.Duration(time.Second),
					Action:   cutscene.ActionUseCamera,
					Target:   "main_cam",
				},
				{
					Start:    cutscene.Duration(time.Second),
					Duration: cutscene.Duration(time.Second),
					Action:   cutscene.ActionUseCamera,
					Target:   "ortho_cam",
				},
			},
		}},
	}

	checkPlayer := func(t *testing.T, name string, built *scenemodel.Built) {
		t.Helper()
		gameplayCam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.6, Z: 12}, math3d.DegToRad(50), 16.0/9.0, 0.1, 1000)
		gameplayCam.Projection.ShiftY = 0.05

		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Doc:    doc,
				Built:  built,
				Aspect: 16.0 / 9.0,
				GameplayCamera: func() scene3d.Camera {
					return *gameplayCam
				},
			},
		})
		if err != nil {
			t.Fatalf("%s: NewTimelinePlayer: %v", name, err)
		}
		tl.Play()

		// At 0.5s: active clip is useCamera "main_cam" (perspective with shift (-0.1, 0.25)).
		tl.Seek(500 * time.Millisecond)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatalf("%s: Camera3D() returned ok=false at 0.5s", name)
		}
		if cam.Projection.Kind != scene3d.ProjectionPerspective {
			t.Fatalf("%s: kind = %v, want perspective", name, cam.Projection.Kind)
		}
		if cam.Projection.ShiftX != -0.1 || cam.Projection.ShiftY != 0.25 {
			t.Fatalf("%s: main_cam shift = (%v, %v), want (-0.1, 0.25)", name, cam.Projection.ShiftX, cam.Projection.ShiftY)
		}

		// At 1.0s (start of ortho_cam clip, before blendOut progresses): ortho shift (0.2, -0.15).
		tl.Seek(time.Second)
		cam, ok = tl.Camera3D()
		if !ok {
			t.Fatalf("%s: Camera3D() returned ok=false at 1.0s", name)
		}
		if cam.Projection.Kind != scene3d.ProjectionOrthographic {
			t.Fatalf("%s: kind = %v, want orthographic", name, cam.Projection.Kind)
		}
		if cam.Projection.ShiftX != 0.2 || cam.Projection.ShiftY != -0.15 {
			t.Fatalf("%s: ortho_cam shift = (%v, %v), want (0.2, -0.15)", name, cam.Projection.ShiftX, cam.Projection.ShiftY)
		}
	}

	// Both SceneDoc-only (camera3DFromDoc) and Built (scenemodel.Camera.SceneCamera) paths must carry shift.
	checkPlayer(t, "doc_only", nil)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	checkPlayer(t, "built", built)

	// BlendOut between two perspective cameras interpolates shift smoothly.
	blendCut := cutscene.Cutscene{
		Version:  cutscene.CurrentVersion,
		Kind:     cutscene.KindTimeline,
		Length:   cutscene.Duration(time.Second),
		BlendOut: cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionUseCamera,
				Target:   "main_cam",
			}},
		}},
	}
	gameplayCam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.6, Z: 12}, math3d.DegToRad(50), 16.0/9.0, 0.1, 1000)
	gameplayCam.Projection.ShiftX = 0.3
	gameplayCam.Projection.ShiftY = 0.05
	tl, err := cutscene.NewTimelinePlayer(blendCut, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Doc:            doc,
			Aspect:         16.0 / 9.0,
			GameplayCamera: func() scene3d.Camera { return *gameplayCam },
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer blendOut: %v", err)
	}
	tl.Play()
	tl.Seek(500 * time.Millisecond)
	mid, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D() returned ok=false during blendOut")
	}
	if !(math.Abs(float64(mid.Projection.ShiftX-0.1)) <= 1e-5) || !(math.Abs(float64(mid.Projection.ShiftY-0.15)) <= 1e-5) {
		t.Fatalf("blendOut midpoint shift = (%v, %v), want (0.1, 0.15)", mid.Projection.ShiftX, mid.Projection.ShiftY)
	}
}
