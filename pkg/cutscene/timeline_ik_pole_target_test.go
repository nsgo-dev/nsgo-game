package cutscene_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// walkingRigDoc is #3766's repro: ikRigDoc's leg, its foot goal and a knee pole object, all under a rig object that a cutscene walks along +Z. The pole sits in front of the knee, 1 ahead of the hip.
func walkingRigDoc() *sceneformat.SceneDoc {
	leg := ikRigDoc().Layers[0].Objects
	leg[1].ID = "footGoal"
	leg[1].X, leg[1].Y, leg[1].PosZ = 0.1, 0.25, 0.3
	leg = append(leg, sceneformat.ObjectDoc{ID: "kneePole", X: 0.1, Y: 0.5, PosZ: 1, Mesh: "sphere"})
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "rig", Children: leg}}}},
	}
}

func buildWalkingRig(t *testing.T) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(walkingRigDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

// walkingRigCutscene walks the rig from posZ 0 to 3 over 1s while an ik track holds the foot on its goal; leg is the track's joint fields and pole the clip's pole field.
func walkingRigCutscene(leg, pole string) string {
	return `version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: rig
    clips:
      - {start: 0s, duration: 1s, action: move3d, fromPos: [0, 0, 0], toPos: [0, 0, 3], toRot: [0, 0, 0]}
  - kind: ik
` + leg + `    clips:
      - {start: 0s, duration: 1s, target: footGoal, ` + pole + `}
`
}

const twoBoneLeg = "    upper: hip\n    lower: knee\n    end: ankle\n"

// kneeSide returns the side of the hip-to-ankle line the knee bends to, as the dot product of the knee's offset from that line with the rig's forward axis +Z.
func kneeSide(built *scenemodel.Built) float32 {
	n := built.Objects
	hip, knee, ankle := worldPos(n["hip"]), worldPos(n["knee"]), worldPos(n["ankle"])
	axis := ankle.Sub(hip).Norm()
	v := knee.Sub(hip)
	return v.Sub(axis.Scale(v.Dot(axis))).Dot(math3d.Vec3{Z: 1})
}

// TestTimelineIKPoleTargetMovesWithTheRig is #3766's repro: a fixed world pole lets the knee flip backwards once the rig walks past it, while a poleTarget parented under the rig keeps the knee forward for the whole walk.
func TestTimelineIKPoleTargetMovesWithTheRig(t *testing.T) {
	steps := func(doc string) (flipped bool, built *scenemodel.Built) {
		built = buildWalkingRig(t)
		tl := newIKPlayer(t, doc, built)
		for ms := 0; ms <= 1000; ms += 50 {
			tl.Seek(time.Duration(ms) * time.Millisecond)
			assertVec3Near(t, "ankle", worldPos(built.Objects["ankle"]), worldPos(built.Objects["footGoal"]), 1e-3)
			if kneeSide(built) <= 0 {
				flipped = true
			}
		}
		return flipped, built
	}
	if flipped, _ := steps(walkingRigCutscene(twoBoneLeg, "pole: [0.1, 0.5, 1]")); !flipped {
		t.Fatal("the fixed world pole never flipped the knee; the repro no longer shows the problem poleTarget solves")
	}
	if flipped, _ := steps(walkingRigCutscene(twoBoneLeg, "poleTarget: kneePole")); flipped {
		t.Fatal("the knee flipped backwards with poleTarget under the moving rig")
	}
}

// TestTimelineIKPoleTargetChainSeekMatchesStepping checks poleTarget on both forms: the knee bends towards the moving pole object, and Seek lands on the pose stepped playback reached.
func TestTimelineIKPoleTargetChainSeekMatchesStepping(t *testing.T) {
	for _, tc := range []struct{ name, leg string }{
		{"two-bone", twoBoneLeg},
		{"chain", "    chain: [hip, knee, ankle]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := walkingRigCutscene(tc.leg, "poleTarget: kneePole")
			built := buildWalkingRig(t)
			tl := newIKPlayer(t, doc, built)
			ids := []string{"rig", "hip", "knee", "ankle"}
			tl.Play()
			for range 15 {
				tl.Update(50 * time.Millisecond)
			}
			stepped := map[string]math3d.Transform{}
			for _, id := range ids {
				stepped[id] = built.Objects[id].Local
			}
			n := built.Objects
			assertKneeTowardsPole(t, "stepped", worldPos(n["hip"]), worldPos(n["knee"]), worldPos(n["ankle"]), worldPos(n["kneePole"]))
			if !(kneeSide(built) > 0) {
				t.Fatal("knee bends backwards")
			}
			tl.Seek(time.Second)
			tl.Seek(0)
			tl.Seek(750 * time.Millisecond)
			for _, id := range ids {
				if got := built.Objects[id].Local; got != stepped[id] {
					t.Fatalf("%s after Seek(750ms) = %v, stepped %v", id, got, stepped[id])
				}
			}
		})
	}
}

func TestParseRefusesBadIKPoleTargets(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"
	for _, tc := range []struct {
		name, body, field string
	}{
		{"pole and poleTarget", "  - kind: ik\n" + twoBoneLeg + "    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 0, 1], poleTarget: kneePole}\n", "tracks[0].clips[0].poleTarget"},
		{"pole and poleTarget on a chain", "  - kind: ik\n    chain: [hip, knee, ankle]\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 0, 1], poleTarget: kneePole}\n", "tracks[0].clips[0].poleTarget"},
		{"blank poleTarget", "  - kind: ik\n" + twoBoneLeg + "    clips:\n      - {start: 0s, duration: 1s, target: goal, poleTarget: \" \"}\n", "tracks[0].clips[0].poleTarget"},
		{"poleTarget on another kind", "  - kind: aim\n    target: head\n    clips:\n      - {start: 0s, duration: 1s, target: goal, poleTarget: kneePole}\n", "tracks[0].clips[0]"},
		{"poleTarget on a splineik clip", "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: p, poleTarget: kneePole}\n", "tracks[0].clips[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.body)
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
	data := []byte(head + "  - kind: ik\n" + twoBoneLeg + "    clips:\n      - {start: 0s, duration: 1s, target: goal}\n")
	if _, err := cutscene.Parse(data); err == nil || !strings.Contains(err.Error(), "requires pole or poleTarget") {
		t.Fatalf("Parse error = %v, want a pole or poleTarget requirement", err)
	}
}

func TestNewTimelinePlayerRefusesBadIKPoleTargets(t *testing.T) {
	for _, tc := range []struct{ name, leg, pole, want string }{
		{"missing", twoBoneLeg, "poleTarget: nowhere", `3D scene has no ik poleTarget "nowhere"`},
		{"in the two-bone chain", twoBoneLeg, "poleTarget: ankle", `ik poleTarget "ankle" is part of the chain it poses (at or below upper "hip")`},
		{"in the chain", "    chain: [hip, knee, ankle]\n", "poleTarget: knee", `ik poleTarget "knee" is part of the chain it poses (at or below root "hip")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(walkingRigCutscene(tc.leg, tc.pole)))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildWalkingRig(t)}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewTimelinePlayer error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
