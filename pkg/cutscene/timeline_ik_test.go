package cutscene_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/game/internal/loaderrtest"
	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// ikRigDoc is a leg of three joints under a pelvis: hip at (0, 1, 0), knee 0.5 below it and ankle 0.5 below that, so the chain reaches 1 from the hip. goal is a free object the leg reaches for.
func ikRigDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "pelvis", Y: 1, Mesh: "box", Children: []sceneformat.ObjectDoc{
				{ID: "hip", Mesh: "box", Children: []sceneformat.ObjectDoc{
					{ID: "knee", Y: -0.5, Mesh: "box", Children: []sceneformat.ObjectDoc{
						{ID: "ankle", Y: -0.5, Mesh: "box"},
					}},
				}},
			}},
			{ID: "goal", X: 0.3, Y: 0.3, PosZ: 0.4, Mesh: "sphere"},
		}}},
	}
}

func buildIKRig(t *testing.T) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(ikRigDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func newIKPlayer(t *testing.T, doc string, built *scenemodel.Built) *cutscene.TimelinePlayer {
	t.Helper()
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return tl
}

func worldPos(n *scene3d.Node) math3d.Vec3 { return n.WorldTransform().Pos }

// assertKneeTowardsPole checks that knee lies off the hip-to-end line on the side of pole.
func assertKneeTowardsPole(t *testing.T, label string, hip, knee, end, pole math3d.Vec3) {
	t.Helper()
	axis := end.Sub(hip).Norm()
	off := func(p math3d.Vec3) math3d.Vec3 {
		v := p.Sub(hip)
		return v.Sub(axis.Scale(v.Dot(axis)))
	}
	if d := off(knee).Dot(off(pole)); d <= 0 {
		t.Fatalf("%s: knee %v bends away from pole %v (dot %v)", label, knee, pole, d)
	}
}

const ikReachCutscene = `version: 2
kind: timeline
length: 4s
tracks:
  - id: slide
    kind: actor
    target: goal
    clips:
      - {start: 2s, duration: 2s, action: move3d, fromPos: [0.3, 0.3, 0.4], toPos: [-0.3, 0.4, 0.3], toRot: [0, 0, 0]}
  - id: leg
    kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {id: reach, start: 0s, duration: 4s, target: goal, pole: [0, 0.5, 2]}
`

func TestTimelineIKReachesTargetAndFollowsItInTheSameFrame(t *testing.T) {
	built := buildIKRig(t)
	tl := newIKPlayer(t, ikReachCutscene, built)
	n := built.Objects
	pole := math3d.Vec3{Y: 0.5, Z: 2}
	for _, at := range []time.Duration{time.Second, 3 * time.Second, 4 * time.Second} {
		tl.Seek(at)
		hip, knee, ankle := worldPos(n["hip"]), worldPos(n["knee"]), worldPos(n["ankle"])
		assertVec3Near(t, "ankle at "+at.String(), ankle, worldPos(n["goal"]), 1e-3)
		assertVec3Near(t, "hip stays at "+at.String(), hip, math3d.Vec3{Y: 1}, 1e-5)
		if l1, l2 := knee.Sub(hip).Len(), ankle.Sub(knee).Len(); math.Abs(float64(l1-0.5)) > 1e-4 || math.Abs(float64(l2-0.5)) > 1e-4 {
			t.Fatalf("bone lengths at %v = %v, %v, want 0.5, 0.5", at, l1, l2)
		}
		assertKneeTowardsPole(t, "at "+at.String(), hip, knee, ankle, pole)
	}
	if got := worldPos(n["goal"]); got.X > -0.29 {
		t.Fatalf("goal at 4s = %v, want moved by its actor track", got)
	}
}

func TestTimelineIKLimitsRoundTripAndClampHinge(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    limits:
      - {joint: knee, axis: [1, 0, 0], min: 0, max: 25}
    clips:
      - {start: 0s, duration: 1s, targetPos: [0.9, 0.3, -0.8], pole: [0, 0.5, -2]}
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	back, err := cutscene.Parse(out)
	if err != nil || len(back.Tracks[0].Limits) != 1 {
		t.Fatalf("round trip: %v, %+v\n%s", err, back, out)
	}
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	tl.Seek(time.Second)
	q := built.Objects["knee"].Local.Rot
	rel := q // rest rotation is identity in this fixture
	angle := 2 * math.Atan2(math.Abs(float64(rel.X)), float64(rel.W)) * 180 / math.Pi
	if angle > 25.01 {
		t.Fatalf("knee hinge angle = %g degrees, want <= 25", angle)
	}
}

func TestTimelineIKLimitsRejectInvalidEntries(t *testing.T) {
	base := "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    limits:\n"
	for name, entry := range map[string]string{
		"unknown joint": "      - {joint: ankle, max: 10}\n",
		"cone min":      "      - {joint: knee, min: 1, max: 10}\n",
		"bad max":       "      - {joint: knee, max: 181}\n",
		"zero axis":     "      - {joint: knee, axis: [0, 0, 0], max: 10}\n",
	} {
		if _, err := cutscene.Parse([]byte(base + entry)); err == nil {
			t.Errorf("%s: parsed invalid limit", name)
		}
	}
}

func TestTimelineIKFollowsAnAncestorMovedByAnActorTrack(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: pelvis
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 1, 0], toPos: [0.2, 1.1, -0.1], toRot: [0, 0, 0]}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 2s, targetPos: [0.3, 0.3, 0.4], pole: [0, 0.5, 2]}
`
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	tl.Seek(1500 * time.Millisecond)
	assertVec3Near(t, "hip follows pelvis", worldPos(built.Objects["hip"]), math3d.Vec3{X: 0.15, Y: 1.075, Z: -0.075}, 1e-4)
	assertVec3Near(t, "ankle", worldPos(built.Objects["ankle"]), math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.4}, 1e-3)
}

func TestTimelineIKStretchesTowardsAnOutOfReachTarget(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 1, 3], pole: [0, 2, 0]}
`
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	tl.Seek(500 * time.Millisecond)
	// The target lies 3 along +Z from the hip; the chain points straight at it, fully stretched.
	assertVec3Near(t, "knee", worldPos(built.Objects["knee"]), math3d.Vec3{Y: 1, Z: 0.5}, 1e-3)
	assertVec3Near(t, "ankle", worldPos(built.Objects["ankle"]), math3d.Vec3{Y: 1, Z: 1}, 1e-3)
}

func TestTimelineIKSeekMatchesSteppedUpdateAndResetRestores(t *testing.T) {
	built := buildIKRig(t)
	tl := newIKPlayer(t, ikReachCutscene, built)
	ids := []string{"pelvis", "hip", "knee", "ankle", "goal"}
	initial := make(map[string]math3d.Transform)
	for _, id := range ids {
		initial[id] = built.Objects[id].Local
	}
	hipDoc, ok := built.Objects["hip"].UserData.(*sceneformat.ObjectDoc)
	if !ok {
		t.Fatal("hip node has no ObjectDoc")
	}

	tl.Play()
	for range 60 {
		tl.Update(50 * time.Millisecond)
	}
	stepped := make(map[string]math3d.Transform)
	for _, id := range ids {
		stepped[id] = built.Objects[id].Local
	}
	if stepped["hip"] == initial["hip"] {
		t.Fatal("hip unchanged after stepping into the ik clip")
	}
	if hipDoc.RotX == 0 && hipDoc.RotY == 0 && hipDoc.RotZ == 0 {
		t.Fatal("hip object rotation not written")
	}

	tl.Reset()
	for _, id := range ids {
		if got := built.Objects[id].Local; got != initial[id] {
			t.Fatalf("%s after Reset = %v, want %v", id, got, initial[id])
		}
	}
	if hipDoc.RotX != 0 || hipDoc.RotY != 0 || hipDoc.RotZ != 0 {
		t.Fatalf("hip object rotation after Reset = %v, %v, %v, want 0", hipDoc.RotX, hipDoc.RotY, hipDoc.RotZ)
	}

	// Seek after other positions lands on the very pose stepping did.
	tl.Seek(time.Second)
	tl.Seek(4 * time.Second)
	tl.Seek(3 * time.Second)
	for _, id := range ids {
		if got := built.Objects[id].Local; got != stepped[id] {
			t.Fatalf("%s after Seek(3s) = %v, stepped %v", id, got, stepped[id])
		}
	}
}

func TestTimelineIKBlendsAndLeavesJointsOutsideClips(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 1s, duration: 2s, targetPos: [0.3, 0.3, 0.4], pole: [0, 0.5, 2], easeIn: 500ms, easeOut: 500ms}
`
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	hip := built.Objects["hip"]
	rest := hip.Local
	for _, at := range []time.Duration{500 * time.Millisecond, time.Second, 3 * time.Second, 3500 * time.Millisecond} {
		tl.Seek(at)
		if hip.Local != rest {
			t.Fatalf("hip at %v = %v, want the rest pose outside the clip and at zero weight", at, hip.Local)
		}
	}
	tl.Seek(2 * time.Second)
	full := hip.Local.Rot
	assertVec3Near(t, "ankle at full weight", worldPos(built.Objects["ankle"]), math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.4}, 1e-3)
	tl.Seek(1250 * time.Millisecond)
	half := hip.Local.Rot
	assertQuatNear(t, "hip at half weight", half, rest.Rot.Slerp(full, 0.5), 1e-4)
}

func TestTimelineIKOnSceneDocumentWithoutNodes(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 1s, target: goal, pole: [0, 0.5, 2]}
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	scene := ikRigDoc()
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: scene})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)
	built, err := scenemodel.Build(scene, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	assertVec3Near(t, "ankle from the posed document", worldPos(built.Objects["ankle"]), math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.4}, 1e-3)
	tl.Reset()
	if hip := scene.Layers[0].Objects[0].Children[0]; hip.RotX != 0 || hip.RotY != 0 || hip.RotZ != 0 {
		t.Fatalf("hip after Reset = %v, %v, %v, want 0", hip.RotX, hip.RotY, hip.RotZ)
	}
}

func TestNewTimelinePlayerRefusesBadIKChains(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n"
	for _, tc := range []struct {
		name, track, want string
	}{
		{"missing object", "    upper: hip\n    lower: shin\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0], pole: [0, 0, 1]}\n", `3D scene has no lower object "shin"`},
		{"broken chain", "    upper: pelvis\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0], pole: [0, 0, 1]}\n", `lower "knee" is not a child of upper "pelvis"`},
		{"missing target", "    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: nowhere, pole: [0, 0, 1]}\n", `3D scene has no ik target "nowhere"`},
		{"target in chain", "    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: ankle, pole: [0, 0, 1]}\n", `ik target "ankle" is part of the chain`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(head + tc.track))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewTimelinePlayer error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
	t.Run("2D scene", func(t *testing.T) {
		c, err := cutscene.Parse([]byte(head + "    upper: hip\n    lower: knee\n    end: ankle\n"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "hip"}}}}}})
		if err == nil || !strings.Contains(err.Error(), "ik tracks") {
			t.Fatalf("NewTimelinePlayer error = %v, want an ik dimension error", err)
		}
	})
}

func TestParseRefusesBadIKTracksWithPositions(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"
	for _, tc := range []struct {
		name, body, field string
	}{
		{"missing upper", "  - kind: ik\n    lower: knee\n    end: ankle\n", "tracks[0].upper"},
		{"repeated joint", "  - kind: ik\n    upper: hip\n    lower: hip\n    end: ankle\n", "tracks[0].lower"},
		{"track target", "  - kind: ik\n    target: hip\n    upper: hip\n    lower: knee\n    end: ankle\n", "tracks[0].target"},
		{"chain on another kind", "  - kind: activation\n    target: hip\n    upper: hip\n", "tracks[0].upper"},
		{"target and targetPos", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, targetPos: [0, 0, 0], pole: [0, 0, 1]}\n", "tracks[0].clips[0]"},
		{"no goal", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, pole: [0, 0, 1]}\n", "tracks[0].clips[0]"},
		{"no pole", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal}\n", "tracks[0].clips[0].pole"},
		{"non-finite pole", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, .nan, 1]}\n", "tracks[0].clips[0].pole[1]"},
		{"hold", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 0, 1], hold: true}\n", "tracks[0].clips[0]"},
		{"blend too long", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 0, 1], easeIn: 800ms, easeOut: 800ms}\n", "tracks[0].clips[0].easeOut"},
		{"pole on another kind", "  - kind: activation\n    target: hip\n    clips:\n      - {start: 0s, duration: 1s, pole: [0, 0, 1]}\n", "tracks[0].clips[0]"},
		{"mixed with 2D", "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n", "tracks[1].kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.body)
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
}

func TestIKTrackRoundTrips(t *testing.T) {
	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 2s
tracks:
  - id: right_leg
    kind: ik
    upper: hip_r
    lower: knee_r
    end: ankle_r
    clips:
      - id: pedal
        start: 0s
        duration: 2s
        target: pedal_r_foot
        easeIn: 200ms
        easeOut: 200ms
        pole: [0.6, 0.8, 0.1]
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	c2, err := cutscene.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v\n%s", err, out)
	}
	out2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if string(out) != string(out2) {
		t.Fatalf("round trip changed the file:\n%s\nthen:\n%s", out, out2)
	}
	tr := c2.Tracks[0]
	if tr.Kind != cutscene.TrackIK || tr.Upper != "hip_r" || tr.Lower != "knee_r" || tr.End != "ankle_r" {
		t.Fatalf("track = %+v", tr)
	}
	if cl := tr.Clips[0]; cl.Target != "pedal_r_foot" || cl.Pole == nil || *cl.Pole != [3]float32{0.6, 0.8, 0.1} || cl.TargetPos != nil {
		t.Fatalf("clip = %+v", cl)
	}
}

func TestTimelineIKFollowsATargetMovedByAnAnimationTrack(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: goal
    clips:
      - {start: 0s, duration: 2s, animation: anims/goal.anim.yaml}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 2s, target: goal, pole: [0, 0.5, 2]}
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built := buildIKRig(t)
	anim := newLinearAnim(2, linearTrack("", "x", 2, 0.3, -0.3))
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Play()
	for range 3 {
		tl.Update(500 * time.Millisecond)
	}
	goal := worldPos(built.Objects["goal"])
	assertVec3Near(t, "goal at 1.5s", goal, math3d.Vec3{X: -0.15, Y: 0.3, Z: 0.4}, 1e-4)
	assertVec3Near(t, "ankle at 1.5s", worldPos(built.Objects["ankle"]), goal, 1e-3)
}

func f32(v float32) *float32 { return &v }

// drawnPos is n's world position as the scene is drawn, from WorldMatrix, which keeps the shear a non-uniformly scaled ancestor gives.
func drawnPos(n *scene3d.Node) math3d.Vec3 { return n.WorldMatrix().TransformPoint(math3d.Vec3{}) }

func TestTimelineIKReachesTheGoalUnderANonUniformlyScaledAncestor(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 1s, targetPos: [0.3, 0.3, 0.4], pole: [0, 0.5, 2]}
      - {start: 1s, duration: 1s, target: goal, pole: [0, 0.5, 2]}
`
	scaledRig := func() *sceneformat.SceneDoc {
		scene := ikRigDoc()
		pelvis := &scene.Layers[0].Objects[0]
		pelvis.ScaleX = f32(3)
		pelvis.RotZ = 0.4
		// The goal object sits under the scaled pelvis too, so its drawn position differs from its WorldTransform.
		pelvis.Children = append(pelvis.Children, sceneformat.ObjectDoc{ID: "goal", X: 0.1, Y: -0.6, PosZ: 0.3, RotY: 0.7, Mesh: "sphere"})
		scene.Layers[0].Objects = scene.Layers[0].Objects[:1]
		return scene
	}
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	t.Run("nodes", func(t *testing.T) {
		built, err := scenemodel.Build(scaledRig(), scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("scenemodel.Build: %v", err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Seek(500 * time.Millisecond)
		assertVec3Near(t, "drawn ankle at targetPos", drawnPos(built.Objects["ankle"]), math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.4}, 1e-3)
		tl.Seek(1500 * time.Millisecond)
		assertVec3Near(t, "drawn ankle at the drawn target", drawnPos(built.Objects["ankle"]), drawnPos(built.Objects["goal"]), 1e-3)
	})

	t.Run("scene document", func(t *testing.T) {
		scene := scaledRig()
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: scene})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		for _, tc := range []struct {
			at   time.Duration
			goal func(*scenemodel.Built) math3d.Vec3
		}{
			{500 * time.Millisecond, func(*scenemodel.Built) math3d.Vec3 { return math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.4} }},
			{1500 * time.Millisecond, func(b *scenemodel.Built) math3d.Vec3 { return drawnPos(b.Objects["goal"]) }},
		} {
			tl.Seek(tc.at)
			built, err := scenemodel.Build(scene, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatalf("scenemodel.Build: %v", err)
			}
			assertVec3Near(t, "drawn ankle from the posed document at "+tc.at.String(), drawnPos(built.Objects["ankle"]), tc.goal(built), 1e-3)
		}
	})
}

func TestNewTimelinePlayerRefusesANonUniformlyScaledUpperJoint(t *testing.T) {
	const doc = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0], pole: [0, 0, 1]}\n"
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	scene := ikRigDoc()
	scene.Layers[0].Objects[0].Children[0].ScaleY = f32(2)
	built, err := scenemodel.Build(scene, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	const want = `upper "hip" has non-uniform scale [1, 2, 1]`
	for name, target := range map[string]cutscene.TimelineTarget{
		"nodes":          {Scene3D: &cutscene.Scene3DTarget{Built: built}},
		"scene document": {Doc: scene},
	} {
		if _, err := cutscene.NewTimelinePlayer(c, target); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: NewTimelinePlayer error = %v, want it to contain %q", name, err, want)
		}
	}
	// A uniform scale on upper is accepted.
	scene.Layers[0].Objects[0].Children[0].ScaleX, scene.Layers[0].Objects[0].Children[0].ScaleZ = f32(2), f32(2)
	if _, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: scene}); err != nil {
		t.Fatalf("uniform scale: NewTimelinePlayer: %v", err)
	}
}

func TestTimelineIKLeavesJointPositionAndScaleToTheGame(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 2s, duration: 1s, targetPos: [0.3, 0.3, 0.4], pole: [0, 0.5, 2]}
`
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	hip, knee := built.Objects["hip"], built.Objects["knee"]
	hipDoc := hip.UserData.(*sceneformat.ObjectDoc)
	tl.Play()
	tl.Update(500 * time.Millisecond)

	// The game moves and scales the joints while no ik clip is active.
	hip.Local.Pos = math3d.Vec3{X: 0.1}
	knee.Local.Scale = math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}
	hipDoc.X = 0.1
	tl.Update(500 * time.Millisecond)
	if hip.Local.Pos != (math3d.Vec3{X: 0.1}) || hipDoc.X != 0.1 {
		t.Fatalf("hip position after Update = %v (object x %v), want the game's 0.1 kept", hip.Local.Pos, hipDoc.X)
	}
	if knee.Local.Scale != (math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}) {
		t.Fatalf("knee scale after Update = %v, want the game's 1.5 kept", knee.Local.Scale)
	}

	// Rotation is the solve's own output and is reset each frame, so a rotation the game sets does not survive.
	hip.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.5)
	tl.Update(500 * time.Millisecond)
	if hip.Local.Rot != math3d.QuatIdentity() {
		t.Fatalf("hip rotation after Update = %v, want the construction rotation", hip.Local.Rot)
	}
}

func TestTimelineIKLimitsClampSwingCone(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    limits:
      - {joint: hip, max: 10}
    clips:
      - {start: 0s, duration: 1s, targetPos: [0.9, 0.3, -0.8], pole: [0, 0.5, -2]}
`
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	tl.Seek(time.Second)
	q := built.Objects["hip"].Local.Rot
	angle := 2 * math.Atan2(math.Sqrt(float64(q.X*q.X+q.Y*q.Y+q.Z*q.Z)), float64(q.W)) * 180 / math.Pi
	if angle > 10.01 {
		t.Fatalf("hip swing angle = %g degrees, want <= 10", angle)
	}
}
