package cutscene_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// The repro from issue #3253: a pingPong bob and a linear drift keyed over the first second of a 4s clip keep moving for the whole cutscene, the same under Seek and stepped Update.
func TestTimelineAnimationTrackExtrapolates(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 4s
tracks:
  - id: bob
    name: bob
    kind: animation
    target: crate
    clips:
      - {id: c1, start: 0s, duration: 4s, animation: anims/bob.animation.yaml, hold: true}
`
	anim, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 4
tracks:
  - property: "y"
    extrapolate: pingPong
    keys:
      - time: 0
        value: 0.5
        interp: smooth
      - time: 0.25
        value: 1.0
  - property: x
    extrapolate: linear
    keys:
      - time: 0
        value: -2
      - time: 1
        value: -1
`))
	if err != nil {
		t.Fatalf("parse animation: %v", err)
	}
	newPlayer := func() (*cutscene.TimelinePlayer, *scene3d.Node) {
		crate := scene3d.NewNode("crate")
		c, err := cutscene.Parse([]byte(doc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Node: func(string) *scene3d.Node { return crate },
				Doc: &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "level",
					Objects: []sceneformat.ObjectDoc{{ID: "crate", Mesh: "box"}}}}},
			},
			LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		return tl, crate
	}

	sought, crate := newPlayer()
	for _, tc := range []struct {
		at   time.Duration
		want math3d.Vec3
	}{
		{0, math3d.Vec3{X: -2, Y: 0.5}},
		{375 * time.Millisecond, math3d.Vec3{X: -1.625, Y: 0.75}},
		{3 * time.Second, math3d.Vec3{X: 1, Y: 0.5}},
		{3250 * time.Millisecond, math3d.Vec3{X: 1.25, Y: 1}},
	} {
		sought.Seek(tc.at)
		assertVec3Near(t, "crate pos at "+tc.at.String(), crate.Local.Pos, tc.want, 1e-4)
	}

	played, playedCrate := newPlayer()
	played.Play()
	for range 4 * 20 {
		played.Update(50 * time.Millisecond)
		sought.Seek(played.Time())
		assertVec3Near(t, "crate pos via Update at "+played.Time().String(), playedCrate.Local.Pos, crate.Local.Pos, 1e-4)
	}
}
