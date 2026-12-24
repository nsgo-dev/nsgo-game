package cutscene_test

import (
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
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
	if d := off(knee).Dot(off(pole)); !(d > 0) {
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
		if l1, l2 := knee.Sub(hip).Len(), ankle.Sub(knee).Len(); !(math.Abs(float64(l1-0.5)) <= 1e-4) || !(math.Abs(float64(l2-0.5)) <= 1e-4) {
			t.Fatalf("bone lengths at %v = %v, %v, want 0.5, 0.5", at, l1, l2)
		}
		assertKneeTowardsPole(t, "at "+at.String(), hip, knee, ankle, pole)
	}
	if got := worldPos(n["goal"]); !(got.X <= -0.29) {
		t.Fatalf("goal at 4s = %v, want moved by its actor track", got)
	}
}

// ikLimitDoc is a 2s cutscene with one ik track on the rig whose goal is in reach and whose pole is in front of the leg, so the unlimited knee bends about 72 degrees about -X; limits is the track's limits block (or "").
func ikLimitDoc(limits, clipExtra string) string {
	return `version: 2
kind: timeline
length: 2s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
` + limits + `    clips:
      - {start: 0s, duration: 2s, targetPos: [0, 0.3, -0.4], pole: [0, 0.5, -2]` + clipExtra + `}
`
}

// hingeAngle returns q's signed rotation in degrees about axis (a unit vector) and the length of its vector part off that axis, both measured from the identity rest rotation of the rig's joints.
func hingeAngle(q math3d.Quat, axis math3d.Vec3) (deg, off float64) {
	q = q.Norm()
	if q.W < 0 {
		q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
	}
	v := math3d.Vec3{X: q.X, Y: q.Y, Z: q.Z}
	along := v.Dot(axis)
	return 2 * math.Atan2(float64(along), float64(q.W)) * 180 / math.Pi, float64(v.Sub(axis.Scale(along)).Len())
}

// swingAngle returns q's total rotation from the identity in degrees.
func swingAngle(q math3d.Quat) float64 {
	q = q.Norm()
	return 2 * math.Atan2(float64(math3d.Vec3{X: q.X, Y: q.Y, Z: q.Z}.Len()), math.Abs(float64(q.W))) * 180 / math.Pi
}

func TestIKLimitsRoundTrip(t *testing.T) {
	doc := ikLimitDoc("    limits:\n      - {joint: hip, max: 40}\n      - {joint: knee, axis: [1, 0, 0], min: -150, max: 0}\n", "")
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	back, err := cutscene.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v\n%s", err, out)
	}
	out2, err := cutscene.Encode(back)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if string(out) != string(out2) {
		t.Fatalf("round trip changed the file:\n%s\nthen:\n%s", out, out2)
	}
	lims := back.Tracks[0].Limits
	if len(lims) != 2 || lims[0].Joint != "hip" || lims[0].Axis != nil || lims[0].Min != nil || *lims[0].Max != 40 ||
		lims[1].Joint != "knee" || *lims[1].Axis != [3]float32{1, 0, 0} || *lims[1].Min != -150 || *lims[1].Max != 0 {
		t.Fatalf("limits = %+v", lims)
	}
}

// clampedAnalyticAnkleDist computes the world distance from ankle to goal if the unconstrained two-bone analytic rotations were merely clamped with anim3d.ClampJointLimit and not refined by CCD.
func clampedAnalyticAnkleDist(built *scenemodel.Built, goal, pole math3d.Vec3, upperLim, lowerLim *anim3d.JointLimit) float32 {
	hip, knee, ankle := built.Objects["hip"], built.Objects["knee"], built.Objects["ankle"]
	parent := hip.Parent().WorldMatrix()
	parentInv, _ := parent.Inverse()
	goalL := parentInv.TransformPoint(goal)
	poleL := parentInv.TransformPoint(pole)
	upperL, lowerL, endL := hip.Local, knee.Local, ankle.Local
	upperM := upperL.ToMat4()
	lowerPos := upperM.TransformPoint(lowerL.Pos)
	endPos := upperM.Mul(lowerL.ToMat4()).TransformPoint(endL.Pos)
	_, _, uDelta, lDelta := anim3d.SolveTwoBoneIK(upperL.Pos, lowerPos, endPos, goalL, poleL)
	newU := uDelta.Mul(upperL.Rot).Norm()
	newL := newU.Inverse().Mul(lDelta).Mul(newU).Mul(lowerL.Rot).Norm()
	if upperLim != nil {
		newU = anim3d.ClampJointLimit(newU, upperL.Rot, *upperLim)
	}
	if lowerLim != nil {
		newL = anim3d.ClampJointLimit(newL, lowerL.Rot, *lowerLim)
	}
	upperL.Rot = newU
	lowerL.Rot = newL
	endWorld := parent.Mul(upperL.ToMat4()).Mul(lowerL.ToMat4()).TransformPoint(endL.Pos)
	return endWorld.Dist(goal)
}

func assertIKBoneLengths(t *testing.T, label string, built *scenemodel.Built) {
	t.Helper()
	hip, knee, ankle := worldPos(built.Objects["hip"]), worldPos(built.Objects["knee"]), worldPos(built.Objects["ankle"])
	if l1, l2 := knee.Sub(hip).Len(), ankle.Sub(knee).Len(); !(math.Abs(float64(l1-0.5)) <= 1e-4) || !(math.Abs(float64(l2-0.5)) <= 1e-4) {
		t.Fatalf("%s: bone lengths = %v, %v, want 0.5, 0.5", label, l1, l2)
	}
}

func TestTimelineIKClampsTheKneeToAHingeRange(t *testing.T) {
	xAxis := math3d.Vec3{X: 1}
	goal := math3d.Vec3{Y: 0.3, Z: -0.4}
	pole := math3d.Vec3{Y: 0.5, Z: -2}
	free := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("", ""), free).Seek(time.Second)
	assertVec3Near(t, "unlimited ankle", worldPos(free.Objects["ankle"]), goal, 1e-3)
	if deg, _ := hingeAngle(free.Objects["knee"].Local.Rot, xAxis); !(deg <= -60) {
		t.Fatalf("unlimited knee angle = %g degrees, want a bend past -60 for the limit to clamp", deg)
	}

	// Unreachable under [-30, 0]: knee stays clamped at -30 and CCD brings ankle closer than clamping alone.
	clampedOnlyDist := clampedAnalyticAnkleDist(buildIKRig(t), goal, pole, nil, &anim3d.JointLimit{
		Axis:     xAxis,
		MinAngle: -30 * float32(math.Pi/180),
		MaxAngle: 0,
	})
	built := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("    limits:\n      - {joint: knee, axis: [1, 0, 0], min: -30, max: 0}\n", ""), built).Seek(time.Second)
	deg, off := hingeAngle(built.Objects["knee"].Local.Rot, xAxis)
	if !(math.Abs(deg+30) <= 0.05) || !(off <= 1e-4) {
		t.Fatalf("limited knee = %g degrees about X with %g off the axis, want -30 and 0", deg, off)
	}
	assertIKBoneLengths(t, "unreachable hinge", built)
	gotDist := worldPos(built.Objects["ankle"]).Dist(goal)
	if !(gotDist >= 0.05) {
		t.Fatalf("limited ankle is %g from the goal, want the clamp to keep it short", gotDist)
	}
	if !(gotDist < clampedOnlyDist-0.05) {
		t.Fatalf("CCD ankle dist = %g, clamped-only dist = %g; want CCD strictly closer", gotDist, clampedOnlyDist)
	}
}

func TestTimelineIKReproHingeLimitReachesGoalAndBendsForwards(t *testing.T) {
	xAxis := math3d.Vec3{X: 1}
	goal := math3d.Vec3{Y: 0.3, Z: -0.4}

	// Issue #3260 repro: pole behind the leg, knee limited to [0, 150] about +X.
	unlimited := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("", ""), unlimited).Seek(500 * time.Millisecond)
	if deg, _ := hingeAngle(unlimited.Objects["knee"].Local.Rot, xAxis); !(deg < 0) {
		t.Fatalf("unlimited knee angle = %g degrees, want negative (hyperextended backwards)", deg)
	}
	if !(worldPos(unlimited.Objects["knee"]).Z < 0) {
		t.Fatalf("unlimited knee world pos = %v, want Z < 0 (behind leg)", worldPos(unlimited.Objects["knee"]))
	}

	limited := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("    limits:\n      - {joint: knee, axis: [1, 0, 0], min: 0, max: 150}\n", ""), limited).Seek(500 * time.Millisecond)
	deg, off := hingeAngle(limited.Objects["knee"].Local.Rot, xAxis)
	if !(deg >= -1e-3) || !(deg <= 150+1e-3) || !(off <= 1e-4) {
		t.Fatalf("limited knee = %g degrees about X with %g off the axis, want in [0, 150] and off <= 1e-4", deg, off)
	}
	if !(worldPos(limited.Objects["knee"]).Z > 0.05) {
		t.Fatalf("limited knee world pos = %v, want Z > 0 (bending forwards)", worldPos(limited.Objects["knee"]))
	}
	assertVec3Near(t, "limited ankle reaches goal", worldPos(limited.Objects["ankle"]), goal, 1e-3)
	assertIKBoneLengths(t, "repro hinge", limited)

	// Sideways pole perpendicular to the hinge plane still lands on the reachable goal.
	sidePoleDoc := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    limits:
      - {joint: knee, axis: [1, 0, 0], min: 0, max: 150}
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 0.3, -0.4], pole: [2, 0.5, 0]}
`
	side := buildIKRig(t)
	newIKPlayer(t, sidePoleDoc, side).Seek(500 * time.Millisecond)
	deg, off = hingeAngle(side.Objects["knee"].Local.Rot, xAxis)
	if !(deg >= -1e-3) || !(deg <= 150+1e-3) || !(off <= 1e-4) {
		t.Fatalf("sideways-pole knee = %g degrees with %g off axis, want in [0, 150]", deg, off)
	}
	assertVec3Near(t, "sideways-pole ankle reaches goal", worldPos(side.Objects["ankle"]), goal, 1e-3)
	assertIKBoneLengths(t, "sideways-pole hinge", side)
}

func TestTimelineIKHingeLimitWithMovingGoalAndRestRotation(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: goal
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0.2, 0.3, -0.4], toPos: [-0.25, 0.5, 0.35], toRot: [0, 0, 0]}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    limits:
      - {joint: knee, axis: [1, 0, 0], min: 0, max: 120}
    clips:
      - {start: 0s, duration: 2s, target: goal, pole: [0, 0.5, -2]}
`
	scene := ikRigDoc()
	// Non-identity rest rotation (15 degrees in radians) on knee so limits are verified relative to rest.
	scene.Layers[0].Objects[0].Children[0].Children[0].RotX = 15 * float32(math.Pi/180)
	built, err := scenemodel.Build(scene, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	restKnee := built.Objects["knee"].Local.Rot
	tl := newIKPlayer(t, doc, built)
	xAxis := math3d.Vec3{X: 1}
	for _, at := range []time.Duration{0, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 2 * time.Second} {
		tl.Seek(at)
		rel := restKnee.Inverse().Mul(built.Objects["knee"].Local.Rot).Norm()
		deg, off := hingeAngle(rel, xAxis)
		if !(deg >= -1e-3) || !(deg <= 120+1e-3) || !(off <= 1e-4) {
			t.Fatalf("at %v: knee rel = %g deg, off = %g, want in [0, 120] and off <= 1e-4", at, deg, off)
		}
		assertVec3Near(t, "ankle at "+at.String(), worldPos(built.Objects["ankle"]), worldPos(built.Objects["goal"]), 1e-3)
		assertIKBoneLengths(t, "moving goal at "+at.String(), built)
	}

	// Stepping matches Seek at 1.5s.
	tl.Seek(1500 * time.Millisecond)
	wantHip, wantKnee := built.Objects["hip"].Local.Rot, built.Objects["knee"].Local.Rot
	tl.Reset()
	tl.Play()
	for range 30 {
		tl.Update(50 * time.Millisecond)
	}
	if built.Objects["hip"].Local.Rot != wantHip || built.Objects["knee"].Local.Rot != wantKnee {
		t.Fatalf("stepped rotations (%v, %v) differ from Seek(1.5s) (%v, %v)", built.Objects["hip"].Local.Rot, built.Objects["knee"].Local.Rot, wantHip, wantKnee)
	}
}

func TestTimelineIKClampsTheHipToASwingCone(t *testing.T) {
	goal := math3d.Vec3{Y: 0.3, Z: -0.4}
	pole := math3d.Vec3{Y: 0.5, Z: -2}
	free := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("", ""), free).Seek(time.Second)
	if a := swingAngle(free.Objects["hip"].Local.Rot); !(a >= 20) {
		t.Fatalf("unlimited hip swing = %g degrees, want more than the 10 degree cone", a)
	}

	// With max: 10, the goal is reachable within the cone (hip swings ~6.5 degrees forwards) and CCD lands ankle on goal.
	reachable := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("    limits:\n      - {joint: hip, max: 10}\n", ""), reachable).Seek(time.Second)
	if a := swingAngle(reachable.Objects["hip"].Local.Rot); !(a <= 10+1e-3) {
		t.Fatalf("reachable cone hip swing = %g degrees, want <= 10", a)
	}
	assertVec3Near(t, "reachable cone ankle", worldPos(reachable.Objects["ankle"]), goal, 1e-3)
	assertIKBoneLengths(t, "reachable cone", reachable)

	// With max: 4, the goal is unreachable; hip never exceeds 4 degrees and CCD lands closer than clamping alone.
	clampedOnlyDist := clampedAnalyticAnkleDist(buildIKRig(t), goal, pole, &anim3d.JointLimit{
		MinAngle: 0,
		MaxAngle: 4 * float32(math.Pi/180),
	}, nil)
	tight := buildIKRig(t)
	newIKPlayer(t, ikLimitDoc("    limits:\n      - {joint: hip, max: 4}\n", ""), tight).Seek(time.Second)
	if a := swingAngle(tight.Objects["hip"].Local.Rot); !(a <= 4+1e-3) {
		t.Fatalf("tight cone hip swing = %g degrees, want <= 4", a)
	}
	assertIKBoneLengths(t, "tight cone", tight)
	gotDist := worldPos(tight.Objects["ankle"]).Dist(goal)
	if !(gotDist < clampedOnlyDist-0.1) {
		t.Fatalf("tight cone CCD dist = %g, clamped-only dist = %g; want CCD strictly closer", gotDist, clampedOnlyDist)
	}
}

func TestTimelineIKLimitsBlendSeekMatchesSteppingAndResetRestores(t *testing.T) {
	doc := ikLimitDoc("    limits:\n      - {joint: hip, max: 10}\n      - {joint: knee, axis: [1, 0, 0], min: -30, max: 0}\n", ", easeIn: 500ms, easeOut: 500ms")
	built := buildIKRig(t)
	tl := newIKPlayer(t, doc, built)
	hip, knee := built.Objects["hip"], built.Objects["knee"]
	restHip, restKnee := hip.Local, knee.Local

	tl.Seek(time.Second)
	fullHip, fullKnee := hip.Local.Rot, knee.Local.Rot
	if a := swingAngle(fullHip); !(a <= 10+1e-3) {
		t.Fatalf("hip at full weight = %g degrees, want <= 10", a)
	}
	if deg, off := hingeAngle(fullKnee, math3d.Vec3{X: 1}); !(deg >= -30-1e-3) || !(deg <= 1e-3) || !(off <= 1e-4) {
		t.Fatalf("knee at full weight = %g degrees (off %g), want in [-30, 0]", deg, off)
	}
	tl.Seek(250 * time.Millisecond)
	assertQuatNear(t, "hip at half weight", hip.Local.Rot, restHip.Rot.Slerp(fullHip, 0.5), 1e-4)
	assertQuatNear(t, "knee at half weight", knee.Local.Rot, restKnee.Rot.Slerp(fullKnee, 0.5), 1e-4)

	tl.Reset()
	tl.Play()
	for range 25 {
		tl.Update(50 * time.Millisecond)
	}
	steppedHip, steppedKnee := hip.Local, knee.Local
	tl.Reset()
	if hip.Local != restHip || knee.Local != restKnee {
		t.Fatalf("after Reset hip = %v, knee = %v, want %v, %v", hip.Local, knee.Local, restHip, restKnee)
	}
	tl.Seek(2 * time.Second)
	tl.Seek(1250 * time.Millisecond)
	if hip.Local != steppedHip || knee.Local != steppedKnee {
		t.Fatalf("Seek(1.25s) hip = %v, knee = %v, stepped %v, %v", hip.Local, knee.Local, steppedHip, steppedKnee)
	}
}

func TestParseAcceptsNonPositiveHingeRanges(t *testing.T) {
	for _, entry := range []string{
		"      - {joint: knee, axis: [1, 0, 0], min: -150, max: 0}\n",
		"      - {joint: knee, axis: [-1, 0, 0], min: -90, max: -10}\n",
		"      - {joint: knee, axis: [0, 0, 2], max: -180}\n",
	} {
		if _, err := cutscene.Parse([]byte(ikLimitDoc("    limits:\n"+entry, ""))); err != nil {
			t.Errorf("Parse(%q): %v", entry, err)
		}
	}
}

func TestParseRefusesBadIKLimits(t *testing.T) {
	for _, tc := range []struct {
		name, limits, field string
	}{
		{"blank joint", "      - {joint: ' ', max: 10}\n", "tracks[0].limits[0].joint"},
		{"end joint", "      - {joint: ankle, max: 10}\n", "tracks[0].limits[0].joint"},
		{"duplicate joint", "      - {joint: knee, max: 10}\n      - {joint: knee, axis: [1, 0, 0], max: 10}\n", "tracks[0].limits[1].joint"},
		{"zero axis", "      - {joint: knee, axis: [0, 0, 0], max: 10}\n", "tracks[0].limits[0].axis"},
		{"tiny axis", "      - {joint: knee, axis: [1e-8, 0, 0], max: 10}\n", "tracks[0].limits[0].axis"},
		{"non-finite axis", "      - {joint: knee, axis: [1, .inf, 0], max: 10}\n", "tracks[0].limits[0].axis[1]"},
		{"no max", "      - {joint: knee, axis: [1, 0, 0], min: 0}\n", "tracks[0].limits[0].max"},
		{"non-finite max", "      - {joint: knee, axis: [1, 0, 0], max: .nan}\n", "tracks[0].limits[0].max"},
		{"non-finite min", "      - {joint: knee, axis: [1, 0, 0], min: -.inf, max: 0}\n", "tracks[0].limits[0].min"},
		{"cone min", "      - {joint: knee, min: 1, max: 10}\n", "tracks[0].limits[0].min"},
		{"cone max zero", "      - {joint: knee, max: 0}\n", "tracks[0].limits[0].max"},
		{"cone max over 180", "      - {joint: knee, max: 181}\n", "tracks[0].limits[0].max"},
		{"hinge max over 180", "      - {joint: knee, axis: [1, 0, 0], max: 190}\n", "tracks[0].limits[0].max"},
		{"hinge max under -180", "      - {joint: knee, axis: [1, 0, 0], max: -190}\n", "tracks[0].limits[0].max"},
		{"hinge min above max", "      - {joint: knee, axis: [1, 0, 0], min: 20, max: 10}\n", "tracks[0].limits[0].min"},
		{"hinge min under -180", "      - {joint: knee, axis: [1, 0, 0], min: -200, max: 10}\n", "tracks[0].limits[0].min"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(ikLimitDoc("    limits:\n"+tc.limits, ""))
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
	t.Run("limits on another kind", func(t *testing.T) {
		data := []byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: activation\n    target: hip\n    limits:\n      - {joint: hip, max: 10}\n")
		_, err := cutscene.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "tracks[0].limits")
	})
	t.Run("aim axis on ik clip", func(t *testing.T) {
		data := []byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 0.5, -2], axis: yaw}\n")
		_, err := cutscene.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "tracks[0].clips[0]")
	})
}

func TestNewTimelinePlayerRefusesBadIKLimits(t *testing.T) {
	v3 := func(x, y, z float32) *[3]float32 { return &[3]float32{x, y, z} }
	makeCutscene := func(tr cutscene.Track) cutscene.Cutscene {
		return cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks:  []cutscene.Track{tr},
		}
	}
	ikTrack := func(lims ...cutscene.IKLimit) cutscene.Track {
		return cutscene.Track{
			Kind:   cutscene.TrackIK,
			Upper:  "hip",
			Lower:  "knee",
			End:    "ankle",
			Limits: lims,
			Clips:  []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), TargetPos: v3(0, 0.3, -0.4), Pole: v3(0, 0.5, -2)}},
		}
	}
	for _, tc := range []struct {
		name  string
		track cutscene.Track
		field string
	}{
		{"end joint", ikTrack(cutscene.IKLimit{Joint: "ankle", Max: f32(10)}), "tracks[0].limits[0].joint"},
		{"duplicate joint", ikTrack(cutscene.IKLimit{Joint: "knee", Max: f32(10)}, cutscene.IKLimit{Joint: "knee", Axis: v3(1, 0, 0), Max: f32(10)}), "tracks[0].limits[1].joint"},
		{"zero axis", ikTrack(cutscene.IKLimit{Joint: "knee", Axis: v3(0, 0, 0), Max: f32(10)}), "tracks[0].limits[0].axis"},
		{"non-finite axis", ikTrack(cutscene.IKLimit{Joint: "knee", Axis: v3(1, float32(math.Inf(1)), 0), Max: f32(10)}), "tracks[0].limits[0].axis[1]"},
		{"no max", ikTrack(cutscene.IKLimit{Joint: "knee", Axis: v3(1, 0, 0), Min: f32(0)}), "tracks[0].limits[0].max"},
		{"non-finite max", ikTrack(cutscene.IKLimit{Joint: "knee", Axis: v3(1, 0, 0), Max: f32(float32(math.NaN()))}), "tracks[0].limits[0].max"},
		{"cone min", ikTrack(cutscene.IKLimit{Joint: "hip", Min: f32(1), Max: f32(10)}), "tracks[0].limits[0].min"},
		{"cone max zero", ikTrack(cutscene.IKLimit{Joint: "hip", Max: f32(0)}), "tracks[0].limits[0].max"},
		{"hinge min above max", ikTrack(cutscene.IKLimit{Joint: "knee", Axis: v3(1, 0, 0), Min: f32(20), Max: f32(10)}), "tracks[0].limits[0].min"},
		{"limits on non-ik", cutscene.Track{Kind: cutscene.TrackActivation, Target: "hip", Limits: []cutscene.IKLimit{{Joint: "hip", Max: f32(10)}}}, "tracks[0].limits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.NewTimelinePlayer(makeCutscene(tc.track), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildIKRig(t)}})
			if err == nil {
				t.Fatalf("NewTimelinePlayer succeeded, want refusal at %s", tc.field)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("NewTimelinePlayer error = %#v, want loaderr.Error at %q", err, tc.field)
			}
		})
	}
}

// goldenIKLimitRigDoc builds the issue #3260 repro rig with visible thigh/shin segments and joint spheres so a side camera clearly shows whether the knee bends forwards (+Z) or backwards (-Z).
func goldenIKLimitRigDoc() *sceneformat.SceneDoc {
	s := func(v float32) (*float32, *float32, *float32) { return &v, &v, &v }
	thick, length := float32(0.1), float32(0.44)
	thigh := sceneformat.ObjectDoc{ID: "thigh_mesh", Y: -0.25, Mesh: "box", ScaleX: &thick, ScaleY: &length, ScaleZ: &thick}
	shin := sceneformat.ObjectDoc{ID: "shin_mesh", Y: -0.25, Mesh: "box", ScaleX: &thick, ScaleY: &length, ScaleZ: &thick}
	pelvisBall := sceneformat.ObjectDoc{ID: "pelvis_ball", Mesh: "sphere"}
	pelvisBall.ScaleX, pelvisBall.ScaleY, pelvisBall.ScaleZ = s(0.14)
	kneeBall := sceneformat.ObjectDoc{ID: "knee_ball", Mesh: "sphere"}
	kneeBall.ScaleX, kneeBall.ScaleY, kneeBall.ScaleZ = s(0.15)
	ankleBall := sceneformat.ObjectDoc{ID: "ankle_ball", Mesh: "sphere"}
	ankleBall.ScaleX, ankleBall.ScaleY, ankleBall.ScaleZ = s(0.14)
	goal := sceneformat.ObjectDoc{ID: "goal", Y: 0.3, PosZ: -0.4, Mesh: "sphere"}
	goal.ScaleX, goal.ScaleY, goal.ScaleZ = s(0.2)

	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "pelvis", Y: 1, Children: []sceneformat.ObjectDoc{
				pelvisBall,
				{ID: "hip", Children: []sceneformat.ObjectDoc{
					thigh,
					{ID: "knee", Y: -0.5, Children: []sceneformat.ObjectDoc{
						kneeBall,
						shin,
						{ID: "ankle", Y: -0.5, Children: []sceneformat.ObjectDoc{ankleBall}},
					}},
				}},
			}},
			goal,
		}}},
	}
}

// TestTimelineIKLimitGolden renders #3260's repro rig at 500ms through scenemodel.Renderer on the software GPU, without and with the knee hinge limit, showing the knee bending backwards (-Z) when unlimited and forwards (+Z) when limited. UPDATE_GOLDEN=1 rewrites the references.
func TestTimelineIKLimitGolden(t *testing.T) {
	const (
		width  = 160
		height = 120
	)
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	for _, tc := range []struct {
		name         string
		limits       string
		wantForwardZ bool
	}{
		{"ik_limit_unlimited", "", false},
		{"ik_limit_hinge", "    limits:\n      - {joint: knee, axis: [1, 0, 0], min: 0, max: 150}\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := scenemodel.Build(goldenIKLimitRigDoc(), scene3d.NewNode("root"), nil)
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
			text := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 1s, action: shot, pos: [2.1, 0.55, -0.1], lookAt: [0, 0.55, -0.1], fov: 45}
  - id: leg
    kind: ik
    upper: hip
    lower: knee
    end: ankle
` + tc.limits + `    clips:
      - {id: reach, start: 0s, duration: 1s, target: goal, pole: [0, 0.5, -2]}
`
			c, err := cutscene.Parse([]byte(text))
			if err != nil {
				t.Fatal(err)
			}
			tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)}})
			if err != nil {
				t.Fatal(err)
			}
			tl.Seek(500 * time.Millisecond)
			kneeZ := worldPos(built.Objects["knee"]).Z
			if tc.wantForwardZ && !(kneeZ > 0.05) {
				t.Fatalf("limited knee Z = %g, want > 0.05 (forwards)", kneeZ)
			}
			if !tc.wantForwardZ && !(kneeZ < -0.05) {
				t.Fatalf("unlimited knee Z = %g, want < -0.05 (backwards)", kneeZ)
			}
			assertVec3Near(t, "ankle at goal", worldPos(built.Objects["ankle"]), worldPos(built.Objects["goal"]), 1e-3)

			cam, ok := tl.Camera3D()
			if !ok {
				t.Fatal("Camera3D returned false")
			}
			if _, err := r.Prepare(&cam, lights); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := sr.Device().BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            "cutscene.ik_limit.golden",
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1e293b)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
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
			assertGolden3D(t, gametest.GoldenPath("", tc.name), img)
		})
	}
}

func TestTimelineChainIKReachesTargetAndSeeksDeterministically(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hip", Children: []sceneformat.ObjectDoc{{ID: "knee", Y: 1, Children: []sceneformat.ObjectDoc{{ID: "ankle", Y: 1, Children: []sceneformat.ObjectDoc{{ID: "toe", Y: 1}}}}}}},
				{ID: "goal", X: 1.4, Y: 1.1},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const text = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: ik
    chain: [hip, knee, ankle, toe]
    solver: fabrik
    iterations: 32
    tolerance: 0.0001
    clips:
      - {start: 0s, duration: 1s, target: goal}
`
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatal(err)
	}
	p.Seek(500 * time.Millisecond)
	first := worldPos(built.Objects["toe"])
	p.Seek(time.Second)
	p.Seek(500 * time.Millisecond)
	second := worldPos(built.Objects["toe"])
	assertVec3Near(t, "chain tip", first, second, 1e-5)
	assertVec3Near(t, "chain target", first, math3d.Vec3{X: 1.4, Y: 1.1}, 2e-3)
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
	t.Run("chain root non-uniform scale", func(t *testing.T) {
		doc := ikRigDoc()
		scale := float32(2)
		doc.Layers[0].Objects[0].Children[0].ScaleX = &scale
		const text = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    chain: [hip, knee, ankle]\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 0, 0]}\n"
		c, err := cutscene.Parse([]byte(text))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
		if err == nil || !strings.Contains(err.Error(), `chain joint "hip" has non-uniform scale`) {
			t.Fatalf("NewTimelinePlayer error = %v, want root scale refusal", err)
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
