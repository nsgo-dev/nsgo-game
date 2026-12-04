package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func TestModelCamerasBecomeBuiltCameras(t *testing.T) {
	far := float32(200)
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Nodes: []gltf.Node{
			{Name: "ShotCam", Camera: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "", Camera: 1, Parent: -1, Translation: math3d.Vec3{X: 2}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
		Cameras: []gltf.Camera{
			{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.2, ZFar: 200},
			{Type: gltf.CameraOrthographic, YMag: 3, ZNear: 0.3, ZFar: 80},
		},
	}
	resolver := &mapModelResolver{models: map[string]*gltf.Document{"room.glb": doc}}
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "room", Model: "room.glb"}}}}}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Cameras) != 2 {
		t.Fatalf("len(Cameras) = %d, want 2", len(built.Cameras))
	}
	if got := built.Cameras[0]; got.Object != "room/ShotCam" || got.ModelNode != "ShotCam" || got.Doc.FOV == nil || got.Doc.Far == nil || *got.Doc.Far != far {
		t.Fatalf("perspective camera = %#v", got)
	}
	if got := built.Cameras[1]; got.Object != "room/#1" || !got.ModelCamera || got.Doc.OrthoHeight == nil || *got.Doc.OrthoHeight != 6 {
		t.Fatalf("orthographic camera = %#v", got)
	}
	active, ok := built.ActiveCameraObject()
	if !ok || active.Object != "room/ShotCam" {
		t.Fatalf("ActiveCameraObject = %v, %v", active, ok)
	}
}
