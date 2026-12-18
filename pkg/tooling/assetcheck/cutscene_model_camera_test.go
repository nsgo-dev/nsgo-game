package assetcheck_test

import (
	"fmt"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckCutsceneUseCameraOnModelCameras(t *testing.T) {
	// Nodes 1 and 2 share the name "Dup", so they are addressed as #1 and #2; "Inner" sits under "Rig". "AltCam" is only in scene 1, which Build does not walk because scene 0 is the default.
	const rig = `{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0, 1, 2, 3]}, {"nodes": [5]}],
  "nodes": [
    {"name": "ShotCam", "camera": 0},
    {"name": "Dup", "camera": 0},
    {"name": "Dup", "camera": 0},
    {"name": "Rig", "children": [4]},
    {"name": "Inner", "camera": 0},
    {"name": "AltCam", "camera": 0}
  ],
  "cameras": [{"type": "perspective", "perspective": {"yfov": 1, "znear": 0.1, "zfar": 100}}]
}`
	const room = `version: 4
layers:
  - name: world
    objects:
      - id: body
        model: models/rig.gltf
`
	// enemy_1 instances room, so its model object's ID is "enemy_1/body" and holds a slash itself.
	const keep = `version: 4
layers:
  - name: world
    objects:
      - id: enemy_1
        scene: scenes/room.scene.yaml
      - id: sub
        model: models/rig.gltf
        modelNode: Rig
`
	const cs = `version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 8s
tracks:
  - kind: camera
    clips:
      - id: named
        start: 0s
        duration: 1s
        action: useCamera
        target: enemy_1/body/ShotCam
      - id: dup_index
        start: 1s
        duration: 1s
        action: useCamera
        target: enemy_1/body/#2
      - id: subset
        start: 2s
        duration: 1s
        action: useCamera
        target: sub/Inner
      - id: dup_name
        start: 3s
        duration: 1s
        action: useCamera
        target: enemy_1/body/Dup
      - id: outside_subset
        start: 4s
        duration: 1s
        action: useCamera
        target: sub/ShotCam
      - id: missing
        start: 5s
        duration: 1s
        action: useCamera
        target: enemy_1/body/Missing
      - id: other_scene
        start: 6s
        duration: 1s
        action: useCamera
        target: enemy_1/body/AltCam
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                     {Data: []byte("name: test\n")},
		"models/rig.gltf":               {Data: []byte(rig)},
		"scenes/room.scene.yaml":        {Data: []byte(room)},
		"scenes/keep.scene.yaml":        {Data: []byte(keep)},
		"cutscenes/shots.cutscene.yaml": {Data: []byte(cs)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/shots.cutscene.yaml:27: cutscene camera target "enemy_1/body/Dup": model of "enemy_1/body" in scene "scenes/keep.scene.yaml" has multiple nodes named "Dup" (use "enemy_1/body/#1" or "enemy_1/body/#2")`,
		`cutscenes/shots.cutscene.yaml:32: cutscene camera target "sub/ShotCam": model of "sub" in scene "scenes/keep.scene.yaml" has no node "ShotCam" (nearest: "Inner")`,
		`cutscenes/shots.cutscene.yaml:37: cutscene camera target "enemy_1/body/Missing": model of "enemy_1/body" in scene "scenes/keep.scene.yaml" has no node "Missing" (nearest: "Rig", "Inner", "ShotCam")`,
		`cutscenes/shots.cutscene.yaml:42: cutscene camera target "enemy_1/body/AltCam": model of "enemy_1/body" in scene "scenes/keep.scene.yaml" has no node "AltCam" (nearest: "ShotCam", "Inner", "Rig")`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutsceneUseCameraRequiresModelCameraID(t *testing.T) {
	// Camera IDs: node 0 "body/ShotCam", node 1 (unnamed) "body/#1", node 2 (named "#5") "body/#2", node 3 (named "a/b") "body/#3", node 5 "body/Five". Node 4 has no camera.
	const rig = `{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0, 1, 2, 3, 4, 5]}],
  "nodes": [
    {"name": "ShotCam", "camera": 0},
    {"camera": 0},
    {"name": "#5", "camera": 0},
    {"name": "a/b", "camera": 0},
    {"name": "Plain"},
    {"name": "Five", "camera": 0}
  ],
  "cameras": [{"type": "perspective", "perspective": {"yfov": 1, "znear": 0.1, "zfar": 100}}]
}`
	const keep = `version: 4
layers:
  - name: world
    objects:
      - id: body
        model: models/rig.gltf
      - id: scene_cam
        camera:
          projection: perspective
`
	targets := []string{
		"body/ShotCam", // named camera by its ID
		"body/#0",      // node path to ShotCam
		"body/#1",      // unnamed camera by its ID
		"body/#2",      // camera named "#5" by its ID
		"body/#5",      // node 5, whose ID is body/Five, not the camera named "#5"
		"body/a/b",     // node path to the camera named "a/b"
		"body/#3",      // camera named "a/b" by its ID
		"body/Plain",   // node without a camera
		"scene_cam",    // scene camera object
	}
	cs := "version: 2\nkind: timeline\nscene: scenes/keep.scene.yaml\nlength: 9s\ntracks:\n  - kind: camera\n    clips:\n"
	for i, target := range targets {
		cs += fmt.Sprintf("      - id: c%d\n        start: %ds\n        duration: 1s\n        action: useCamera\n        target: %s\n", i, i, target)
	}
	fsys := fstest.MapFS{
		"nsgo.yaml":                     {Data: []byte("name: test\n")},
		"models/rig.gltf":               {Data: []byte(rig)},
		"scenes/keep.scene.yaml":        {Data: []byte(keep)},
		"cutscenes/shots.cutscene.yaml": {Data: []byte(cs)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/shots.cutscene.yaml:17: cutscene clip "c1": useCamera target "body/#0" in scene "scenes/keep.scene.yaml" is a node path, not the camera's ID (use "body/ShotCam")`,
		`cutscenes/shots.cutscene.yaml:32: cutscene clip "c4": useCamera target "body/#5" in scene "scenes/keep.scene.yaml" is a node path, not the camera's ID (use "body/Five")`,
		`cutscenes/shots.cutscene.yaml:37: cutscene clip "c5": useCamera target "body/a/b" in scene "scenes/keep.scene.yaml" is a node path, not the camera's ID (use "body/#3")`,
		`cutscenes/shots.cutscene.yaml:47: cutscene clip "c7": useCamera target "body/Plain" in scene "scenes/keep.scene.yaml" is not a 3D camera object`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}
