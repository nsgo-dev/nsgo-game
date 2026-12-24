package scenemodel_test

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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

func cameraNode(name string, cam int) gltf.Node {
	return gltf.Node{Name: name, Camera: cam, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
}

func buildModelScene(t *testing.T, doc *gltf.Document, objects ...sceneformat.ObjectDoc) (*scenemodel.Built, error) {
	t.Helper()
	resolver := &mapModelResolver{models: map[string]*gltf.Document{"room.glb": doc}}
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objects}}}
	return scenemodel.Build(scene, scene3d.NewScene().Root(), resolver)
}

func TestModelCamerasDuplicateNamesAndModelNode(t *testing.T) {
	rig := cameraNode("Rig", -1)
	rig.Children = []int{3}
	inner := cameraNode("Inner", 0)
	inner.Parent = 2
	doc := &gltf.Document{
		Scene:   0,
		Scenes:  []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Nodes:   []gltf.Node{cameraNode("Dup", 0), cameraNode("Dup", 0), rig, inner},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1, ZFar: 100}},
	}
	built, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"}, sceneformat.ObjectDoc{ID: "sub", Model: "room.glb", ModelNode: "Rig"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var got []string
	for _, c := range built.Cameras {
		got = append(got, c.Object)
	}
	want := []string{"room/#0", "room/#1", "room/Inner", "sub/Inner"}
	if !slices.Equal(got, want) {
		t.Fatalf("camera IDs = %v, want %v", got, want)
	}
}

func TestModelCameraIDCollisionIsAnError(t *testing.T) {
	doc := &gltf.Document{
		Scene:   0,
		Scenes:  []gltf.Scene{{Roots: []int{0}}},
		Nodes:   []gltf.Node{cameraNode("Cam", 0)},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1, ZFar: 100}},
	}
	_, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"}, sceneformat.ObjectDoc{ID: "room/Cam"})
	if err == nil || !strings.Contains(err.Error(), `"room/Cam" conflicts`) {
		t.Fatalf("Build err = %v, want ID conflict", err)
	}
}

func TestSceneCameraWinsOverEarlierModelCamera(t *testing.T) {
	doc := &gltf.Document{
		Scene:   0,
		Scenes:  []gltf.Scene{{Roots: []int{0}}},
		Nodes:   []gltf.Node{cameraNode("Cam", 0)},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1, ZFar: 100}},
	}
	built, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"}, sceneformat.ObjectDoc{ID: "main_cam", Camera: &sceneformat.Camera3DDoc{}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Cameras) != 2 || built.Cameras[0].Object != "room/Cam" {
		t.Fatalf("Cameras = %v, want the model camera first", built.Cameras)
	}
	if active, ok := built.ActiveCameraObject(); !ok || active.Object != "main_cam" {
		t.Fatalf("ActiveCameraObject = %v, %v, want main_cam", active, ok)
	}
}

func TestModelCameraValuesAreChecked(t *testing.T) {
	for name, cam := range map[string]gltf.Camera{
		"zero yfov":       {Type: gltf.CameraPerspective, YFOV: 0, ZNear: 0.1, ZFar: 100},
		"NaN yfov":        {Type: gltf.CameraPerspective, YFOV: float32(math.NaN()), ZNear: 0.1, ZFar: 100},
		"zero znear":      {Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0, ZFar: 100},
		"zero ymag":       {Type: gltf.CameraOrthographic, YMag: 0, ZNear: 0, ZFar: 100},
		"far before near": {Type: gltf.CameraOrthographic, YMag: 1, ZNear: 50, ZFar: 10},
	} {
		t.Run(name, func(t *testing.T) {
			doc := &gltf.Document{
				Scene:   0,
				Scenes:  []gltf.Scene{{Roots: []int{0}}},
				Nodes:   []gltf.Node{cameraNode("Cam", 0)},
				Cameras: []gltf.Camera{cam},
			}
			_, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"})
			if err == nil || !strings.Contains(err.Error(), `model "room.glb" node 0 ("Cam") camera 0`) {
				t.Fatalf("Build err = %v, want a camera error naming the model and node", err)
			}
		})
	}
}

func TestModelCameraInfiniteFarStaysPastNear(t *testing.T) {
	doc := &gltf.Document{
		Scene:   0,
		Scenes:  []gltf.Scene{{Roots: []int{0}}},
		Nodes:   []gltf.Node{cameraNode("Cam", 0)},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 2000}},
	}
	built, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if d := built.Cameras[0].Doc; !(d.EffectiveFar() > d.EffectiveNear()) {
		t.Fatalf("far %v, want past near %v", d.EffectiveFar(), d.EffectiveNear())
	}
}

// TestModelCameraIDsNeverCollide checks that a camera name in the index form ("#5"), a bare "#", a name with a '/', a blank name and duplicate names all fall back to "<object>/#<index>", so no two camera nodes of one model share an ID, while a unique ordinary name stays "<object>/<name>".
func TestModelCameraIDsNeverCollide(t *testing.T) {
	names := []string{"Cam", "#0", "#5", "#", "a/b", "", "   ", "Dup", "Dup", " Shin ", "#1"}
	want := []string{"room/Cam", "room/#1", "room/#2", "room/#3", "room/#4", "room/#5", "room/#6", "room/#7", "room/#8", "room/Shin", "room/#10"}
	doc := &gltf.Document{
		Scene:   0,
		Scenes:  []gltf.Scene{{}},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1, ZFar: 100}},
	}
	for i, name := range names {
		doc.Nodes = append(doc.Nodes, cameraNode(name, 0))
		doc.Scenes[0].Roots = append(doc.Scenes[0].Roots, i)
	}
	built, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	seen := make(map[string]string)
	var got []string
	for _, c := range built.Cameras {
		if prev, ok := seen[c.Object]; ok {
			t.Errorf("cameras %q and %q share the ID %q", prev, c.ModelNode, c.Object)
		}
		seen[c.Object] = c.ModelNode
		got = append(got, c.Object)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("camera IDs = %v, want %v", got, want)
	}
}

// TestModelCameraNamedLikeAnIndex is the repro from #3652: node 0 named "#1" and an unnamed camera on node 1 both built as "room/#1".
func TestModelCameraNamedLikeAnIndex(t *testing.T) {
	doc := &gltf.Document{
		Scene:   0,
		Scenes:  []gltf.Scene{{Roots: []int{0, 1}}},
		Nodes:   []gltf.Node{cameraNode("#1", 0), cameraNode("", 0)},
		Cameras: []gltf.Camera{{Type: gltf.CameraPerspective, YFOV: 1, ZNear: 0.1, ZFar: 100}},
	}
	built, err := buildModelScene(t, doc, sceneformat.ObjectDoc{ID: "room", Model: "room.glb"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var got []string
	for _, c := range built.Cameras {
		got = append(got, c.Object)
	}
	if want := []string{"room/#0", "room/#1"}; !slices.Equal(got, want) {
		t.Fatalf("camera IDs = %v, want %v", got, want)
	}
}
