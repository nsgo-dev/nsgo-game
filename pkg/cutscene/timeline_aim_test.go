package cutscene_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func aimSceneDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
		{ID: "turret", Mesh: "box"},
		{ID: "ship", X: 2, Y: 1, PosZ: -3, Mesh: "box"},
	}}}}
}

func TestTimelineAimTurnsObjectTowardMovingTarget(t *testing.T) {
	built, err := scenemodel.Build(aimSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: ship
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [2, 1, -3], toPos: [-2, 1, -3]}
  - kind: aim
    target: turret
    clips:
      - {start: 0s, duration: 2s, target: ship}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatal(err)
	}
	p.Seek(0)
	turret := built.Objects["turret"]
	target := built.Objects["ship"].WorldTransform().Pos
	assertAimForward(t, turret, target)
	p.Seek(time.Second)
	target = built.Objects["ship"].WorldTransform().Pos
	assertAimForward(t, turret, target)
	p.Seek(0)
	target = built.Objects["ship"].WorldTransform().Pos
	assertAimForward(t, turret, target)
}

func TestTimelineAimValidatesTargetAndAxis(t *testing.T) {
	_, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: aim
    target: turret
    clips:
      - {start: 0s, duration: 1s, target: ship, axis: pitch}
`))
	if err == nil || !contains(err.Error(), "unknown axis") {
		t.Fatalf("error = %v, want unknown axis", err)
	}
}

func assertAimForward(t *testing.T, node *scene3d.Node, target math3d.Vec3) {
	t.Helper()
	got := node.WorldTransform().Rot.RotateVec3(math3d.Vec3Forward()).Norm()
	want := target.Sub(node.WorldTransform().Pos).Norm()
	if !(got.Sub(want).Len() <= 1e-4) {
		t.Fatalf("forward = %v, want %v", got, want)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
