package cutscene_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type oneModelResolver struct {
	path string
	doc  *gltf.Document
}

func (r oneModelResolver) Model(p string) (*gltf.Document, error) {
	if p != r.path {
		return nil, nil
	}
	return r.doc, nil
}

func TestTimeline3DUseCameraOnModelCamera(t *testing.T) {
	model := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes: []gltf.Node{
			{Name: "ShotCam", Camera: 0, Parent: -1, Translation: math3d.Vec3{X: 1, Y: 2, Z: 3}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: math3d.DegToRad(50), ZNear: 0.2, ZFar: 300}},
	}
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "room", Model: "room.glb", X: 10}}}}}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), oneModelResolver{path: "room.glb", doc: model})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	c := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				ID:       "model_cam",
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionUseCamera,
				Target:   "room/ShotCam",
			}},
		}},
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Play()
	tl.Update(500 * time.Millisecond)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D false during useCamera clip")
	}
	assertVec3Near(t, "model camera pos", cam.Pos, math3d.Vec3{X: 11, Y: 2, Z: 3}, 1e-4)
	if !(math.Abs(float64(cam.Projection.FOVY-math3d.DegToRad(50))) <= 1e-4) {
		t.Fatalf("model camera FOVY = %v, want 50deg", cam.Projection.FOVY)
	}
}
