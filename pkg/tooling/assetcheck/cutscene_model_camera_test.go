package assetcheck_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/tooling/assetcheck"
)

func TestCheckCutsceneUseCameraOnModelCameras(t *testing.T) {
	// Nodes 1 and 2 share the name "Dup", so they are addressed as #1 and #2; "Inner" sits under "Rig".
	const rig = `{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0, 1, 2, 3]}],
  "nodes": [
    {"name": "ShotCam", "camera": 0},
    {"name": "Dup", "camera": 0},
    {"name": "Dup", "camera": 0},
    {"name": "Rig", "children": [4]},
    {"name": "Inner", "camera": 0}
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
length: 7s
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
		`cutscenes/shots.cutscene.yaml:27: cutscene camera target "enemy_1/body/Dup": scene "scenes/keep.scene.yaml" has no object "enemy_1/body/Dup"`,
		`cutscenes/shots.cutscene.yaml:32: cutscene camera target "sub/ShotCam": scene "scenes/keep.scene.yaml" has no object "sub/ShotCam"`,
		`cutscenes/shots.cutscene.yaml:37: cutscene camera target "enemy_1/body/Missing": scene "scenes/keep.scene.yaml" has no object "enemy_1/body/Missing"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}
