package cutscene_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func tiltedCrateDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "crate", Mesh: "box", RotX: 0.5, RotZ: 0.3}},
		}},
	}
}

func buildCratePlayer(t *testing.T, c cutscene.Cutscene) (*cutscene.TimelinePlayer, *scene3d.Node, *sceneformat.ObjectDoc) {
	t.Helper()
	doc := tiltedCrateDoc()
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatal(err)
	}
	return tl, built.Objects["crate"], &doc.Layers[0].Objects[0]
}

func parseCutscene(t *testing.T, text string) cutscene.Cutscene {
	t.Helper()
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// tiltFromUp is the angle in radians between a node's local +Y and world +Y, which a turn around +Y leaves unchanged.
func tiltFromUp(q math3d.Quat) float64 {
	up := q.Norm().RotateVec3(math3d.Vec3Up())
	return math.Acos(math.Max(-1, math.Min(1, float64(up.Y))))
}

func TestTimeline3DMove3DKeepsPitchAndRoll(t *testing.T) {
	c := parseCutscene(t, `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: crate
    clips:
      - {start: 0s, duration: 2s, action: move3d, toPos: [1, 0, 0], toYaw: 0}
      - {start: 2s, duration: 2s, action: move3d, toYaw: 90}
`)
	tl, crate, obj := buildCratePlayer(t, c)
	initRot := crate.Local.Rot
	initTilt := tiltFromUp(initRot)
	if initTilt < 0.1 {
		t.Fatalf("test crate is not tilted: %v", initRot)
	}

	tl.Seek(time.Second)
	assertVec3Near(t, "crate pos @1s", crate.Local.Pos, math3d.Vec3{X: 0.5}, 1e-5)
	assertQuatNear(t, "crate rot @1s keeps pitch and roll", crate.Local.Rot, initRot, 1e-5)
	if obj.RotX != 0.5 || obj.RotZ != 0.3 || obj.RotY != 0 {
		t.Fatalf("doc rot @1s = (%v, %v, %v), want (0.5, 0, 0.3)", obj.RotX, obj.RotY, obj.RotZ)
	}

	// A turn in place rotates the tilted crate around +Y: the result is Ry(90deg) * initial, and the tilt from vertical is unchanged.
	tl.Seek(4 * time.Second)
	assertVec3Near(t, "crate pos @4s", crate.Local.Pos, math3d.Vec3{X: 1}, 1e-5)
	want := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2).Mul(initRot)
	assertQuatNear(t, "crate rot @4s", crate.Local.Rot, want, 1e-5)
	if got := tiltFromUp(crate.Local.Rot); math.Abs(got-initTilt) > 1e-5 {
		t.Fatalf("tilt @4s = %v, want %v", got, initTilt)
	}
	if _, yaw, _ := tl.ActorPose3D("crate"); math.Abs(float64(yaw)-math.Pi/2) > 1e-5 {
		t.Fatalf("ActorPose3D yaw @4s = %v, want pi/2", yaw)
	}

	tl.Reset()
	assertQuatNear(t, "crate rot after Reset", crate.Local.Rot, initRot, 1e-6)
}

func TestTimeline3DMove3DKeysRotationAndScale(t *testing.T) {
	const text = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: actor
    target: crate
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromRot: [0, 0, 0], toRot: [90, 60, -30], toScale: [1, 3, 0.5]}
      - {start: 2s, duration: 1s, action: move3d, toPos: [0, 2, 0], fromScale: [2, 2, 2], toScale: [4, 2, 2]}
`
	c := parseCutscene(t, text)
	seekPlayer, seekCrate, seekObj := buildCratePlayer(t, c)
	stepPlayer, stepCrate, _ := buildCratePlayer(t, c)
	initLocal := seekCrate.Local

	// toRot uses the scene's rotX/rotY/rotZ convention, so the end key equals the rotation a scene object with those angles (in radians) gets.
	endRot := sceneformat.ObjectLocalTransform3D(&sceneformat.ObjectDoc{RotX: math3d.DegToRad(90), RotY: math3d.DegToRad(60), RotZ: math3d.DegToRad(-30)}).Rot

	stepPlayer.Play()
	for step := 1; step <= 12; step++ {
		stepPlayer.Update(250 * time.Millisecond)
		at := time.Duration(step) * 250 * time.Millisecond
		// Seek jumps around (backward first) so the pose cannot depend on the previous one.
		seekPlayer.Seek(3 * time.Second)
		seekPlayer.Seek(at / 2)
		seekPlayer.Seek(at)
		assertVec3Near(t, "seek vs step pos @"+at.String(), seekCrate.Local.Pos, stepCrate.Local.Pos, 1e-5)
		assertQuatNear(t, "seek vs step rot @"+at.String(), seekCrate.Local.Rot, stepCrate.Local.Rot, 1e-5)
		assertVec3Near(t, "seek vs step scale @"+at.String(), seekCrate.Local.Scale, stepCrate.Local.Scale, 1e-5)
	}

	seekPlayer.Seek(time.Second)
	assertQuatNear(t, "rot @1s is the slerp midpoint", seekCrate.Local.Rot, math3d.QuatIdentity().Slerp(endRot, 0.5), 1e-5)
	assertVec3Near(t, "scale @1s", seekCrate.Local.Scale, math3d.Vec3{X: 1, Y: 2, Z: 0.75}, 1e-5)
	// The scene doc follows the built node, so code reading the doc sees the same pose.
	docTr := sceneformat.ObjectLocalTransform3D(seekObj)
	assertQuatNear(t, "doc rot @1s", docTr.Rot, seekCrate.Local.Rot, 1e-5)
	assertVec3Near(t, "doc scale @1s", docTr.Scale, seekCrate.Local.Scale, 1e-6)

	seekPlayer.Seek(2 * time.Second)
	assertQuatNear(t, "rot @2s", seekCrate.Local.Rot, endRot, 1e-5)

	// The second clip keys only position and scale, and its motion is vertical, so it keeps the keyed rotation.
	seekPlayer.Seek(2500 * time.Millisecond)
	assertVec3Near(t, "pos @2.5s", seekCrate.Local.Pos, math3d.Vec3{Y: 1}, 1e-5)
	assertQuatNear(t, "rot @2.5s", seekCrate.Local.Rot, endRot, 1e-5)
	assertVec3Near(t, "scale @2.5s", seekCrate.Local.Scale, math3d.Vec3{X: 3, Y: 2, Z: 2}, 1e-5)

	seekPlayer.Reset()
	if seekCrate.Local != initLocal {
		t.Fatalf("Local after Reset = %+v, want %+v", seekCrate.Local, initLocal)
	}
	if seekObj.ScaleX != nil || seekObj.ScaleY != nil || seekObj.ScaleZ != nil || seekObj.RotX != 0.5 || seekObj.RotY != 0 || seekObj.RotZ != 0.3 {
		t.Fatalf("doc after Reset = rot (%v, %v, %v) scale (%v, %v, %v), want the authored values", seekObj.RotX, seekObj.RotY, seekObj.RotZ, seekObj.ScaleX, seekObj.ScaleY, seekObj.ScaleZ)
	}
}

func TestTimeline3DPathOrientModes(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "path", Path3D: &sceneformat.Path3DDoc{Points: []sceneformat.Path3DPoint{
				{P: [3]float32{-2, 0, 0}, Out: [3]float32{2, 2, 0}, Tilt: 0},
				{P: [3]float32{2, 2, 0}, In: [3]float32{-2, 2, 0}, Tilt: 45},
			}}},
			{ID: "actor", Mesh: "box"},
		}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	parse := func(orient string) *cutscene.TimelinePlayer {
		c := cutscene.Cutscene{Version: cutscene.CurrentVersion, Kind: cutscene.KindTimeline, Length: cutscene.Duration(2 * time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackActor, Target: "actor", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(2 * time.Second), Action: cutscene.ActionMove3D, Path: "path", Orient: orient}}}}}
		p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	level := parse("level")
	level.Seek(time.Second)
	levelForward := built.Objects["actor"].Local.Rot.RotateVec3(math3d.Vec3Forward()).Norm()
	if levelForward.Y < 0.2 {
		t.Fatalf("level orientation did not follow climb: forward=%v", levelForward)
	}
	tangent := parse("tangent")
	tangent.Seek(time.Second)
	tangentForward := built.Objects["actor"].Local.Rot.RotateVec3(math3d.Vec3Forward()).Norm()
	if tangentForward.Y < 0.2 {
		t.Fatalf("tangent orientation did not follow climb: forward=%v", tangentForward)
	}
}

func TestParsePathOrientValidation(t *testing.T) {
	cases := map[string]string{
		"unknown": `version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: hero
    clips:
      - {start: 0s, duration: 1s, action: move3d, path: p, orient: nope}`,
		"without path": `version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: hero
    clips:
      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0, 0], orient: level}`,
		"dolly target": `version: 2
kind: timeline
length: 1s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 1s, action: dolly, path: p, target: hero, orient: tangent}`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := cutscene.Parse([]byte(text)); err == nil {
				t.Fatal("Parse accepted invalid orient")
			}
		})
	}
}
