package cutscene_test

import (
	"errors"
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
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
	if !(initTilt >= 0.1) {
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
	if got := tiltFromUp(crate.Local.Rot); !(math.Abs(got-initTilt) <= 1e-5) {
		t.Fatalf("tilt @4s = %v, want %v", got, initTilt)
	}
	if _, yaw, _ := tl.ActorPose3D("crate"); !(math.Abs(float64(yaw)-math.Pi/2) <= 1e-5) {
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

func buildReferencePath3D(doc *sceneformat.ObjectDoc) *camera.Path3D {
	xform := sceneformat.ObjectLocalTransform3D(doc).ToMat4()
	pts := make([]camera.PathPoint3D, len(doc.Path3D.Points))
	for i, pt := range doc.Path3D.Points {
		pts[i] = camera.PathPoint3D{
			Pos:  xform.TransformPoint(math3d.Vec3{X: pt.P[0], Y: pt.P[1], Z: pt.P[2]}),
			In:   xform.TransformDir(math3d.Vec3{X: pt.In[0], Y: pt.In[1], Z: pt.In[2]}),
			Out:  xform.TransformDir(math3d.Vec3{X: pt.Out[0], Y: pt.Out[1], Z: pt.Out[2]}),
			Tilt: math3d.DegToRad(pt.Tilt),
		}
	}
	return camera.NewPath3D(pts, doc.Path3D.Closed)
}

func pathOrientSceneDoc() *sceneformat.SceneDoc {
	scale := float32(1.2)
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{
				ID:     "flight",
				X:      1,
				Y:      0.5,
				PosZ:   -2,
				RotY:   0.35,
				ScaleX: &scale,
				ScaleY: &scale,
				ScaleZ: &scale,
				Path3D: &sceneformat.Path3DDoc{Points: []sceneformat.Path3DPoint{
					{P: [3]float32{-6, 0, 0}, Out: [3]float32{3, 0, 0}, Tilt: 0},
					{P: [3]float32{0, 4, 0}, In: [3]float32{-2, -2, 0}, Out: [3]float32{2, 2, 0}, Tilt: 40},
					{P: [3]float32{6, 4, -4}, In: [3]float32{-2, 0, 2}, Tilt: -20},
				}},
			},
			{
				ID: "loop",
				Path3D: &sceneformat.Path3DDoc{
					Closed: true,
					Points: []sceneformat.Path3DPoint{
						{P: [3]float32{0, 0, 0}, In: [3]float32{-2, 0, 0}, Out: [3]float32{2, 1, 0}, Tilt: 0},
						{P: [3]float32{4, 2, -4}, In: [3]float32{0, -1, 2}, Out: [3]float32{0, 1, -2}, Tilt: 35},
						{P: [3]float32{-4, 1, -4}, In: [3]float32{2, 0, 0}, Out: [3]float32{-2, -1, 2}, Tilt: -25},
					},
				},
			},
			{
				ID: "vertical",
				Path3D: &sceneformat.Path3DDoc{Points: []sceneformat.Path3DPoint{
					{P: [3]float32{0, 0, 0}, Out: [3]float32{0, 2, 0}, Tilt: 0},
					{P: [3]float32{0, 6, 0}, In: [3]float32{0, -2, 0}, Out: [3]float32{0, 2, 0}, Tilt: 30},
					{P: [3]float32{4, 10, 0}, In: [3]float32{-2, 0, 0}, Tilt: 0},
				}},
			},
			{
				ID: "zero",
				Path3D: &sceneformat.Path3DDoc{Points: []sceneformat.Path3DPoint{
					{P: [3]float32{1, 2, 3}, Tilt: 15},
					{P: [3]float32{1, 2, 3}, Tilt: 45},
				}},
			},
			{ID: "glider", Mesh: "box", RotX: 0.4, RotZ: -0.25},
		}}},
	}
}

func newPathOrientPlayer(t *testing.T, c cutscene.Cutscene) (*cutscene.TimelinePlayer, *scenemodel.Built, *sceneformat.SceneDoc) {
	t.Helper()
	doc := pathOrientSceneDoc()
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}})
	if err != nil {
		t.Fatal(err)
	}
	return p, built, doc
}

func TestTimeline3DPathOrientModes(t *testing.T) {
	refDoc := pathOrientSceneDoc()
	refFlight := buildReferencePath3D(&refDoc.Layers[0].Objects[0])
	refLoop := buildReferencePath3D(&refDoc.Layers[0].Objects[1])

	t.Run("move3d yaw matches omitted orient and keeps authored pitch and roll", func(t *testing.T) {
		mk := func(orient string) cutscene.Cutscene {
			return cutscene.Cutscene{
				Version: cutscene.CurrentVersion,
				Kind:    cutscene.KindTimeline,
				Length:  cutscene.Duration(3 * time.Second),
				Tracks: []cutscene.Track{{
					Kind:   cutscene.TrackActor,
					Target: "glider",
					Clips:  []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(3 * time.Second), Action: cutscene.ActionMove3D, Path: "flight", Orient: orient}},
				}},
			}
		}
		pDef, builtDef, docDef := newPathOrientPlayer(t, mk(""))
		pYaw, builtYaw, docYaw := newPathOrientPlayer(t, mk("yaw"))
		for _, at := range []time.Duration{0, 750 * time.Millisecond, 1500 * time.Millisecond, 2250 * time.Millisecond, 3 * time.Second} {
			pDef.Seek(at)
			pYaw.Seek(at)
			assertVec3Near(t, "pos @"+at.String(), builtYaw.Objects["glider"].Local.Pos, builtDef.Objects["glider"].Local.Pos, 1e-6)
			assertQuatNear(t, "rot @"+at.String(), builtYaw.Objects["glider"].Local.Rot, builtDef.Objects["glider"].Local.Rot, 1e-6)
			objDef := &docDef.Layers[0].Objects[4]
			objYaw := &docYaw.Layers[0].Objects[4]
			if objYaw.RotX != objDef.RotX || objYaw.RotY != objDef.RotY || objYaw.RotZ != objDef.RotZ {
				t.Fatalf("doc rot @%v: yaw=(%v,%v,%v) != omitted=(%v,%v,%v)", at, objYaw.RotX, objYaw.RotY, objYaw.RotZ, objDef.RotX, objDef.RotY, objDef.RotZ)
			}
			if objYaw.RotX != 0.4 || objYaw.RotZ != -0.25 {
				t.Fatalf("orient:yaw overwrote authored pitch/roll @%v: (%v, %v)", at, objYaw.RotX, objYaw.RotZ)
			}
		}
	})

	t.Run("dolly level matches omitted orient", func(t *testing.T) {
		mk := func(orient string) cutscene.Cutscene {
			return cutscene.Cutscene{
				Version: cutscene.CurrentVersion,
				Kind:    cutscene.KindTimeline,
				Length:  cutscene.Duration(3 * time.Second),
				Tracks: []cutscene.Track{{
					Kind:  cutscene.TrackCamera,
					Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(3 * time.Second), Action: cutscene.ActionDolly, Path: "flight", Orient: orient}},
				}},
			}
		}
		pDef, _, _ := newPathOrientPlayer(t, mk(""))
		pLevel, _, _ := newPathOrientPlayer(t, mk("level"))
		for _, at := range []time.Duration{0, 750 * time.Millisecond, 1500 * time.Millisecond, 2250 * time.Millisecond, 3 * time.Second} {
			pDef.Seek(at)
			pLevel.Seek(at)
			camDef, _ := pDef.Camera3D()
			camLevel, _ := pLevel.Camera3D()
			assertCamNear(t, "dolly @"+at.String(), camLevel, camDef, 1e-6)
		}
	})

	t.Run("move3d level aligns -Z with 3D tangent and keeps right axis horizontal", func(t *testing.T) {
		c := cutscene.Cutscene{
			Version: cutscene.CurrentVersion,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(3 * time.Second),
			Tracks: []cutscene.Track{{
				Kind:   cutscene.TrackActor,
				Target: "glider",
				Clips:  []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(3 * time.Second), Action: cutscene.ActionMove3D, Path: "flight", Orient: "level"}},
			}},
		}
		p, built, _ := newPathOrientPlayer(t, c)
		sawClimb := false
		for i := 0; i <= 10; i++ {
			u := float32(i) / 10
			at := time.Duration(float64(3*time.Second) * float64(u))
			p.Seek(at)
			rot := built.Objects["glider"].Local.Rot
			fwd := rot.RotateVec3(math3d.Vec3Forward()).Norm()
			right := rot.RotateVec3(math3d.Vec3Right()).Norm()
			wantTan := refFlight.Tangent(u).Norm()
			assertVec3Near(t, fmt.Sprintf("level forward @u=%.1f", u), fwd, wantTan, 1e-4)
			if !(math.Abs(float64(right.Y)) <= 1e-5) {
				t.Fatalf("level right axis has vertical component @u=%.1f: right=%v", u, right)
			}
			if wantTan.Y > 0.3 {
				sawClimb = true
			}
		}
		if !sawClimb {
			t.Fatal("test path did not exercise a climbing segment")
		}
	})

	t.Run("move3d and dolly tangent match camera.Path3D FrameAt with tilts", func(t *testing.T) {
		c := cutscene.Cutscene{
			Version: cutscene.CurrentVersion,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(3 * time.Second),
			Tracks: []cutscene.Track{
				{
					Kind:   cutscene.TrackActor,
					Target: "glider",
					Clips:  []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(3 * time.Second), Action: cutscene.ActionMove3D, Path: "flight", Orient: "tangent"}},
				},
				{
					Kind:  cutscene.TrackCamera,
					Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(3 * time.Second), Action: cutscene.ActionDolly, Path: "flight", Orient: "tangent"}},
				},
			},
		}
		p, built, _ := newPathOrientPlayer(t, c)
		sawRoll := false
		for i := 0; i <= 12; i++ {
			u := float32(i) / 12
			at := time.Duration(float64(3*time.Second) * float64(u))
			p.Seek(at)
			wantRot := refFlight.FrameAt(u, math3d.Vec3Up()).Rotation()
			actorRot := built.Objects["glider"].Local.Rot
			cam, _ := p.Camera3D()
			assertQuatNear(t, fmt.Sprintf("move3d tangent @u=%.2f", u), actorRot, wantRot, 1e-4)
			assertQuatNear(t, fmt.Sprintf("dolly tangent @u=%.2f", u), cam.Rot, wantRot, 1e-4)
			if math.Abs(float64(actorRot.RotateVec3(math3d.Vec3Right()).Y)) > 0.2 {
				sawRoll = true
			}
		}
		if !sawRoll {
			t.Fatal("tangent orientation did not produce roll from point tilt")
		}
	})

	t.Run("overshooting easing clamps closed path frame progress consistently with position", func(t *testing.T) {
		c := parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: glider
    clips:
      - {start: 0s, duration: 2s, easing: back_out, action: move3d, path: loop, orient: tangent}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, easing: back_out, action: dolly, path: loop, orient: tangent}
`)
		p, built, _ := newPathOrientPlayer(t, c)
		sawOvershoot := false
		for i := 1; i < 20; i++ {
			u := float64(i) / 20
			e := cutscene.Easing("back_out").At(u)
			if e > 1 {
				sawOvershoot = true
			}
			pe := float32(min(max(e, 0), 1))
			at := time.Duration(float64(2*time.Second) * u)
			p.Seek(at)
			wantPos := refLoop.Point(pe)
			wantRot := refLoop.FrameAt(pe, math3d.Vec3Up()).Rotation()
			assertVec3Near(t, fmt.Sprintf("overshoot actor pos @u=%.2f", u), built.Objects["glider"].Local.Pos, wantPos, 1e-4)
			assertQuatNear(t, fmt.Sprintf("overshoot actor rot @u=%.2f", u), built.Objects["glider"].Local.Rot, wantRot, 1e-4)
			cam, _ := p.Camera3D()
			assertVec3Near(t, fmt.Sprintf("overshoot dolly pos @u=%.2f", u), cam.Pos, wantPos, 1e-4)
			assertQuatNear(t, fmt.Sprintf("overshoot dolly rot @u=%.2f", u), cam.Rot, wantRot, 1e-4)
		}
		if !sawOvershoot {
			t.Fatal("back_out did not overshoot > 1")
		}
	})

	t.Run("vertical segment stays finite and continuous within each segment", func(t *testing.T) {
		c := cutscene.Cutscene{
			Version: cutscene.CurrentVersion,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(2 * time.Second),
			Tracks: []cutscene.Track{
				{
					Kind:   cutscene.TrackActor,
					Target: "glider",
					Clips:  []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(2 * time.Second), Action: cutscene.ActionMove3D, Path: "vertical", Orient: "tangent"}},
				},
				{
					Kind:  cutscene.TrackCamera,
					Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(2 * time.Second), Action: cutscene.ActionDolly, Path: "vertical", Orient: "tangent"}},
				},
			},
		}
		p, built, _ := newPathOrientPlayer(t, c)
		// First segment is strictly vertical (length 6 of total ~12.4); sample densely within it (u in [0.02, 0.45]).
		var prevActor, prevCam math3d.Quat
		for i := 0; i <= 20; i++ {
			u := 0.02 + 0.43*float64(i)/20
			at := time.Duration(float64(2*time.Second) * u)
			p.Seek(at)
			ar := built.Objects["glider"].Local.Rot
			cam, _ := p.Camera3D()
			if !isFiniteQuat(ar) || !isFiniteQuat(cam.Rot) {
				t.Fatalf("non-finite rotation on vertical segment @u=%.3f: actor=%v cam=%v", u, ar, cam.Rot)
			}
			if i > 0 {
				if dot := math.Abs(float64(prevActor.Dot(ar))); !(dot >= 0.99) {
					t.Fatalf("actor tangent rotation discontinuity on vertical segment @u=%.3f: dot=%v", u, dot)
				}
				if dot := math.Abs(float64(prevCam.Dot(cam.Rot))); !(dot >= 0.99) {
					t.Fatalf("dolly tangent rotation discontinuity on vertical segment @u=%.3f: dot=%v", u, dot)
				}
			}
			prevActor, prevCam = ar, cam.Rot
		}
		// Degenerate zero-length path with level and tangent stays finite too.
		for _, orient := range []string{"level", "tangent"} {
			zc := cutscene.Cutscene{
				Version: cutscene.CurrentVersion,
				Kind:    cutscene.KindTimeline,
				Length:  cutscene.Duration(time.Second),
				Tracks: []cutscene.Track{
					{Kind: cutscene.TrackActor, Target: "glider", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionMove3D, Path: "zero", Orient: orient}}},
					{Kind: cutscene.TrackCamera, Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionDolly, Path: "zero", Orient: orient}}},
				},
			}
			zp, zbuilt, _ := newPathOrientPlayer(t, zc)
			zp.Seek(500 * time.Millisecond)
			if !isFiniteQuat(zbuilt.Objects["glider"].Local.Rot) {
				t.Fatalf("non-finite actor rot on zero-length path orient=%s", orient)
			}
			if zcam, _ := zp.Camera3D(); !isFiniteQuat(zcam.Rot) {
				t.Fatalf("non-finite dolly rot on zero-length path orient=%s", orient)
			}
		}
	})

	t.Run("seek equals step, next clip starts from oriented pose, and doc rotX/rotY/rotZ round-trip", func(t *testing.T) {
		c := parseCutscene(t, `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: glider
    clips:
      - {start: 0s, duration: 3s, easing: linear, action: move3d, path: flight, orient: tangent}
      - {start: 3s, duration: 1s, easing: linear, action: move3d, toPos: [6, 8, -4]}
`)
		seekP, seekBuilt, seekDoc := newPathOrientPlayer(t, c)
		stepP, stepBuilt, _ := newPathOrientPlayer(t, c)
		initLocal := seekBuilt.Objects["glider"].Local

		stepP.Play()
		for step := 1; step <= 16; step++ {
			stepP.Update(250 * time.Millisecond)
			at := time.Duration(step) * 250 * time.Millisecond
			seekP.Seek(4 * time.Second)
			seekP.Seek(at / 2)
			seekP.Seek(at)
			assertVec3Near(t, "seek vs step pos @"+at.String(), seekBuilt.Objects["glider"].Local.Pos, stepBuilt.Objects["glider"].Local.Pos, 1e-5)
			assertQuatNear(t, "seek vs step rot @"+at.String(), seekBuilt.Objects["glider"].Local.Rot, stepBuilt.Objects["glider"].Local.Rot, 1e-5)
			docTr := sceneformat.ObjectLocalTransform3D(&seekDoc.Layers[0].Objects[4])
			assertQuatNear(t, "doc rot @"+at.String(), docTr.Rot, seekBuilt.Objects["glider"].Local.Rot, 1e-4)
		}

		// End of clip 1 rotation is carried into clip 2 (pure vertical move without rotation fields).
		seekP.Seek(3 * time.Second)
		endClip1Rot := seekBuilt.Objects["glider"].Local.Rot
		seekP.Seek(3500 * time.Millisecond)
		assertQuatNear(t, "clip 2 keeps clip 1 oriented rot", seekBuilt.Objects["glider"].Local.Rot, endClip1Rot, 1e-5)

		seekP.Reset()
		if seekBuilt.Objects["glider"].Local != initLocal {
			t.Fatalf("local after Reset = %+v, want %+v", seekBuilt.Objects["glider"].Local, initLocal)
		}
		obj := &seekDoc.Layers[0].Objects[4]
		if obj.RotX != 0.4 || obj.RotY != 0 || obj.RotZ != -0.25 {
			t.Fatalf("doc rot after Reset = (%v, %v, %v), want (0.4, 0, -0.25)", obj.RotX, obj.RotY, obj.RotZ)
		}
	})
}

func TestParsePathOrientValidationAndRoundTrip(t *testing.T) {
	// Deterministic YAML round-trip for every valid orient mode.
	const valid = `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: glider
    clips:
      - {start: 0s, duration: 1s, action: move3d, path: p, orient: yaw}
      - {start: 1s, duration: 1s, action: move3d, path: p, orient: level}
      - {start: 2s, duration: 2s, action: move3d, path: p, orient: tangent}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: dolly, path: p, orient: level}
      - {start: 2s, duration: 2s, action: dolly, path: p, orient: tangent}
`
	c1, err := cutscene.Parse([]byte(valid))
	if err != nil {
		t.Fatalf("Parse valid orient cutscene: %v", err)
	}
	enc1, err := cutscene.Encode(c1)
	if err != nil {
		t.Fatalf("Encode valid orient cutscene: %v", err)
	}
	c2, err := cutscene.Parse(enc1)
	if err != nil {
		t.Fatalf("re-Parse encoded cutscene: %v", err)
	}
	enc2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("re-Encode cutscene: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("Encode not idempotent:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}
	if _, err := cutscene.Parse([]byte(valid + "extraUnknown: 1\n")); err == nil {
		t.Fatal("Parse accepted unknown field")
	}

	cases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name:      "move3d unknown orient",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, path: p, orient: nope}\n",
		},
		{
			name:      "move3d orient without path",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0, 0], orient: level}\n",
		},
		{
			name:      "move3d orient with toYaw",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, path: p, orient: tangent, toYaw: 90}\n",
		},
		{
			name:      "move3d orient with fromYaw",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, path: p, orient: level, fromYaw: 10, toYaw: 90}\n",
		},
		{
			name:      "move3d orient with toRot",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, path: p, orient: tangent, toRot: [10, 20, 30]}\n",
		},
		{
			name:      "move3d orient with fromRot",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, path: p, orient: yaw, fromRot: [0, 0, 0], toRot: [10, 20, 30]}\n",
		},
		{
			name:      "dolly unknown orient",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: dolly, path: p, orient: nope}\n",
		},
		{
			name:      "dolly orient yaw",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: dolly, path: p, orient: yaw}\n",
		},
		{
			name:      "dolly orient with target",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: dolly, path: p, target: hero, orient: tangent}\n",
		},
		{
			name:      "dolly orient with lookAt",
			wantField: "tracks[0].clips[0].orient",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: dolly, path: p, lookAt: [0, 0, 0], orient: level}\n",
		},
		{
			name:      "orbit with orient",
			wantField: "tracks[0].clips[0]",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: orbit, lookAt: [0, 0, 0], radius: 5, endAngle: 90, orient: tangent}\n",
		},
		{
			name:      "shot with orient",
			wantField: "tracks[0].clips[0]",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: shot, pos: [0, 2, 5], lookAt: [0, 0, 0], orient: level}\n",
		},
		{
			name:      "walk with orient",
			wantField: "tracks[0].clips[0]",
			yaml:      "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 10, orient: yaw}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatal("Parse accepted invalid orient")
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Field != tc.wantField {
				t.Fatalf("loaderr.Field = %q, want %q (err=%v)", le.Field, tc.wantField, err)
			}
		})
	}
}

const flightOrientGoldenSceneYAML = `version: 4
name: Flight
layers:
  - name: world
    objects:
      - id: cam
        x: 0
        "y": 6
        posZ: 14
        rotX: -0.35
        camera:
          projection: perspective
          fov: 50
          current: true
      - id: sun
        rotX: -0.7
        rotY: 0.4
        light:
          kind: directional
          intensity: 1.4
      - id: flight
        path3d:
          points:
            - {p: [-6, 0, 0], out: [3, 0, 0]}
            - {p: [0, 4, 0], in: [-2, -2, 0], out: [2, 2, 0], tilt: 40}
            - {p: [6, 4, -4], in: [-2, 0, 2]}
      - id: glider
        scaleX: 1.6
        scaleY: 0.2
        scaleZ: 0.6
        mesh: box
`

// TestTimeline3DPathOrientGolden renders the issue #3248 repro scene on the software GPU at sampled times for orient: tangent and orient: yaw, verifies the two modes visibly differ, and compares each frame with testdata/golden/path_orient_<mode>_<t>.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimeline3DPathOrientGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	renderMode := func(orient string) map[string]*image.RGBA {
		doc, err := sceneformat.Parse([]byte(flightOrientGoldenSceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		csYAML := fmt.Sprintf(`version: 2
kind: timeline
length: 3s
tracks:
  - id: glider
    kind: actor
    target: glider
    clips:
      - start: 0s
        duration: 3s
        easing: linear
        action: move3d
        path: flight
        orient: %s
`, orient)
		c := parseCutscene(t, csYAML)
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}})
		if err != nil {
			t.Fatal(err)
		}
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(width, height)
		cam, ok := built.ActiveCamera(float32(width) / float32(height))
		if !ok {
			t.Fatal("scene has no active camera")
		}
		out := make(map[string]*image.RGBA)
		for _, sample := range []struct {
			label string
			at    time.Duration
		}{
			{"0500ms", 500 * time.Millisecond},
			{"1500ms", 1500 * time.Millisecond},
			{"2500ms", 2500 * time.Millisecond},
		} {
			tl.Seek(sample.at)
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene orient=%s @%v: %v", orient, sample.at, err)
			}
			enc := sr.Device().BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            "cutscene3d.pathorient.golden",
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x101824)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			sr.Device().Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer orient=%s @%v: %v", orient, sample.at, err)
			}
			src := sr.Image()
			img := image.NewRGBA(src.Bounds())
			copy(img.Pix, src.Pix)
			assertGolden3D(t, gametest.GoldenPath("", fmt.Sprintf("path_orient_%s_%s", orient, sample.label)), img)
			out[sample.label] = img
		}
		return out
	}

	tangentFrames := renderMode("tangent")
	yawFrames := renderMode("yaw")
	for _, label := range []string{"0500ms", "1500ms", "2500ms"} {
		a, b := tangentFrames[label], yawFrames[label]
		diff := 0
		for i := 0; i < len(a.Pix); i += 4 {
			if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] {
				diff++
			}
		}
		if diff == 0 {
			t.Fatalf("orient=tangent and orient=yaw produced identical frames at %s", label)
		}
	}
}
