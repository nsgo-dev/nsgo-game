package assetcheck_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

const testNodePathRigGLTF = `{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0, 3, 4, 5, 6, 7, 8]}],
  "nodes": [
    {"name": "Thigh", "children": [1], "translation": [0, 1, 0]},
    {"name": "Shin", "children": [2], "translation": [0, -0.5, 0]},
    {"name": "Foot", "translation": [0, -0.5, 0]},
    {"name": "Head", "translation": [0, 1.7, 0]},
    {"name": "Hand", "translation": [0.4, 1.1, 0]},
    {"name": "Dup"},
    {"name": "Dup"},
    {"name": "SkewBone", "scale": [2, 1, 1], "children": [9]},
    {"name": "Bone.001"},
    {"name": "SkewChild", "children": [10]},
    {"name": "SkewEnd"}
  ]
}`

const testNodePathScene = `version: 4
layers:
  - name: main
    objects:
      - id: hero
        model: models/rig.gltf
      - id: pedal
        x: 0.3
        "y": 0.4
      - id: sword
        x: 1
      - id: trail
        path3d:
          points:
            - {p: [0, 0, 0]}
            - {p: [0, 0, 2]}
`

func TestCheckCutsceneNodePathsValid(t *testing.T) {
	const anim = `type: animation
version: 1
length: 1
tracks:
  - property: rotX
    keys: [{time: 0, value: 0}, {time: 1, value: 1}]
  - target: hero/#2
    property: scaleY
    keys: [{time: 0, value: 1}, {time: 1, value: 1.5}]
`
	const cs = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: ik
    upper: hero/Thigh
    lower: hero/#1
    end: hero/Foot
    clips:
      - {start: 0s, duration: 2s, target: pedal, pole: [0, 0.5, 1]}
  - kind: aim
    target: hero/Head
    clips:
      - {start: 0s, duration: 2s, target: pedal}
  - kind: copy
    target: hero/Hand
    clips:
      - {start: 0s, duration: 2s, target: pedal, location: xyz}
  - kind: parent
    target: sword
    clips:
      - {start: 0s, duration: 2s, parent: hero/Hand}
  - kind: animation
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 1s, animation: anims/leg.anim.yaml}
  - kind: animation
    target: hero/#5
    clips:
      - {start: 0s, duration: 1s, animation: anims/leg.anim.yaml}
  - kind: splineik
    chain: [hero/Thigh, hero/Shin, hero/Foot]
    clips:
      - {start: 0s, duration: 2s, path: trail}
  - kind: spring
    root: hero/Thigh
    tip: hero/Foot
    spring:
      stiffness: 10
      colliders:
        - {object: hero/Head, radius: 0.2}
    clips:
      - {start: 0s, duration: 2s}
  - kind: stretch
    object: hero/Hand
    clips:
      - {start: 0s, duration: 2s, target: pedal}
  - kind: driver
    target: hero/Bone.001
    property: rotX
    vars:
      thigh: hero/Thigh.rotX
    expr: "thigh * 0.5"
    clips:
      - {start: 0s, duration: 2s}
  - kind: activation
    target: hero/Hand
    clips:
      - {start: 0s, duration: 2s}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0, 1, 3], target: hero/Head}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                     {Data: []byte("name: test\n")},
		"models/rig.gltf":               {Data: []byte(testNodePathRigGLTF)},
		"scenes/rig.scene.yaml":         {Data: []byte(testNodePathScene)},
		"anims/leg.anim.yaml":           {Data: []byte(anim)},
		"cutscenes/valid.cutscene.yaml": {Data: []byte(cs)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) > 0 {
		t.Fatalf("unexpected problems:\n%v", rep.Problems)
	}
}

func TestCheckCutsceneNodePathsUnknownAndNearest(t *testing.T) {
	const anim = `type: animation
version: 1
length: 1
tracks:
  - target: hero/Fott
    property: rotX
    keys: [{time: 0, value: 0}, {time: 1, value: 1}]
`
	const cs = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: ik
    upper: hero/Thihg
    lower: hero/Shin
    end: hero/#99
    clips:
      - {start: 0s, duration: 2s, target: pedal, pole: [0, 0.5, 1]}
  - kind: aim
    target: hero/Haed
    clips:
      - {start: 0s, duration: 2s, target: hero/Dup}
  - kind: animation
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 1s, animation: anims/bad.anim.yaml}
  - kind: animation
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 1s, gltfClip: Walk}
  - kind: driver
    target: hero/Shni
    property: rotX
    expr: "1"
    clips:
      - {start: 0s, duration: 1s}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"models/rig.gltf":                {Data: []byte(testNodePathRigGLTF)},
		"scenes/rig.scene.yaml":          {Data: []byte(testNodePathScene)},
		"anims/bad.anim.yaml":            {Data: []byte(anim)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(cs)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	wantContains := []string{
		`cutscene ik upper "hero/Thihg": model of "hero" in scene "scenes/rig.scene.yaml" has no node "Thihg" (nearest: "Thigh"`,
		`cutscene ik end "hero/#99": model of "hero" in scene "scenes/rig.scene.yaml" has no node "#99" (nearest:`,
		`cutscene aim target "hero/Haed": model of "hero" in scene "scenes/rig.scene.yaml" has no node "Haed" (nearest: "Hand", "Head"`,
		`cutscene aim target "hero/Dup": model of "hero" in scene "scenes/rig.scene.yaml" has multiple nodes named "Dup" (use "hero/#5" or "hero/#6")`,
		`cutscene animation "anims/bad.anim.yaml" target "hero/Fott": model of "hero" in scene "scenes/rig.scene.yaml" has no node "Fott" (nearest: "Foot"`,
		`cutscene gltfClip "Walk": target "hero/Thigh" in scene "scenes/rig.scene.yaml" is not a model object`,
		`cutscene driver target "hero/Shni": model of "hero" in scene "scenes/rig.scene.yaml" has no node "Shni" (nearest: "Shin"`,
	}
	if len(got) != len(wantContains) {
		t.Fatalf("got %d problems:\n%s\nwant %d", len(got), strings.Join(got, "\n"), len(wantContains))
	}
	for i, sub := range wantContains {
		if !strings.Contains(got[i], sub) {
			t.Errorf("problem[%d] = %q, want substring %q", i, got[i], sub)
		}
	}
}

func TestCheckCutsceneNodePathsHierarchyAndScaleErrors(t *testing.T) {
	const cs = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: ik
    upper: hero/Thigh
    lower: hero/Foot
    end: hero/Shin
    clips:
      - {start: 0s, duration: 2s, target: pedal, pole: [0, 0.5, 1]}
  - kind: ik
    upper: hero/SkewBone
    lower: hero/SkewChild
    end: hero/SkewEnd
    clips:
      - {start: 0s, duration: 2s, target: hero/SkewEnd, pole: [0, 0.5, 1]}
  - kind: parent
    target: hero
    clips:
      - {start: 0s, duration: 2s, parent: hero/Foot}
  - kind: copy
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 2s, target: hero/Foot, location: xyz}
  - kind: aim
    target: hero/Thigh
    clips:
      - {start: 0s, duration: 2s, target: hero/Foot}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"models/rig.gltf":              {Data: []byte(testNodePathRigGLTF)},
		"scenes/rig.scene.yaml":        {Data: []byte(testNodePathScene)},
		"cutscenes/hier.cutscene.yaml": {Data: []byte(cs)},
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
		`cutscenes/hier.cutscene.yaml:8: cutscene ik lower "hero/Foot": in scene "scenes/rig.scene.yaml" it is not a child of upper "hero/Thigh"`,
		`cutscenes/hier.cutscene.yaml:9: cutscene ik end "hero/Shin": in scene "scenes/rig.scene.yaml" it is not a child of lower "hero/Foot"`,
		`cutscenes/hier.cutscene.yaml:13: cutscene ik upper "hero/SkewBone": in scene "scenes/rig.scene.yaml" it has non-uniform scale [2, 1, 1]; an ik chain's upper joint must scale every axis alike`,
		`cutscenes/hier.cutscene.yaml:17: cutscene clip "#0": ik target "hero/SkewEnd" is part of the chain it poses (at or below upper "hero/SkewBone")`,
		`cutscenes/hier.cutscene.yaml:21: cutscene clip "#0": parent "hero/Foot" is target "hero" or a descendant of it (cycle)`,
		`cutscenes/hier.cutscene.yaml:25: cutscene clip "#0": copy source "hero/Foot" is the constrained object "hero/Thigh" or a descendant of it`,
		`cutscenes/hier.cutscene.yaml:29: cutscene clip "#0": aim target "hero/Foot" is the object or a descendant of "hero/Thigh"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestCheckCutsceneNodePathBelowLODAlternate checks that a cutscene can target a node below an MSFT_lod alternate, which scenemodel builds under the node the alternate stands for, and not the alternate itself, which it does not build (#5160).
func TestCheckCutsceneNodePathBelowLODAlternate(t *testing.T) {
	const cs = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: aim
    target: hero/Decals
    clips:
      - {start: 0s, duration: 2s, target: pedal}
  - kind: aim
    target: hero/Far
    clips:
      - {start: 0s, duration: 2s, target: pedal}
`
	// Node 11 is an alternate of Head and has node 12 below it, whose mesh is one triangle at the origin.
	model := strings.Replace(testNodePathRigGLTF, `{"name": "Head",`, `{"name": "Head", "extensions": {"MSFT_lod": {"ids": [11]}},`, 1)
	model = strings.Replace(model, "{\"name\": \"SkewEnd\"}\n  ]", `{"name": "SkewEnd"}, {"name": "Far", "children": [12]}, {"name": "Decals", "mesh": 0}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "accessors": [{"componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [0, 0, 0]}]`, 1)
	rep, err := assetcheck.Check(fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"models/rig.gltf":              {Data: []byte(model)},
		"scenes/rig.scene.yaml":        {Data: []byte(testNodePathScene)},
		"cutscenes/lods.cutscene.yaml": {Data: []byte(cs)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].String(), `cutscene aim target "hero/Far": model of "hero" in scene "scenes/rig.scene.yaml" has no node "Far"`) {
		t.Fatalf("problems:\n%v\nwant one, about hero/Far", rep.Problems)
	}
}

// TestCheckCutsceneNodePathLODLevel checks that a cutscene can target a coarser LOD level of a node when scenemodel builds a node for it, which it does for one with a transform of its own, and the node below it, and not a level that follows the finest node (#5230).
func TestCheckCutsceneNodePathLODLevel(t *testing.T) {
	const cs = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - {kind: aim, target: hero/Hull_LOD1, clips: [{start: 0s, duration: 2s, target: pedal}]}
  - {kind: aim, target: hero/Decals, clips: [{start: 0s, duration: 2s, target: pedal}]}
  - {kind: aim, target: hero/Hull_LOD2, clips: [{start: 0s, duration: 2s, target: pedal}]}
`
	for _, tc := range []struct{ name, hull, levels string }{
		{"siblings", `{"name": "Hull", "mesh": 0}`, "[11, 12, 13, "},
		{"MSFT_lod", `{"name": "Hull", "mesh": 0, "extensions": {"MSFT_lod": {"ids": [12, 13]}}}`, "[11, "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := strings.Replace(testNodePathRigGLTF, `"scenes": [{"nodes": [`, `"scenes": [{"nodes": `+tc.levels, 1)
			model = strings.Replace(model, "{\"name\": \"SkewEnd\"}\n  ]", `{"name": "SkewEnd"}, `+tc.hull+`, {"name": "Hull_LOD1", "mesh": 0, "translation": [1, 0, 0], "children": [14]}, {"name": "Hull_LOD2", "mesh": 0}, {"name": "Decals", "mesh": 0}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "accessors": [{"componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [0, 0, 0]}]`, 1)
			rep, err := assetcheck.Check(fstest.MapFS{
				"nsgo.yaml":                    {Data: []byte("name: test\n")},
				"models/rig.gltf":              {Data: []byte(model)},
				"scenes/rig.scene.yaml":        {Data: []byte(testNodePathScene)},
				"cutscenes/lods.cutscene.yaml": {Data: []byte(cs)},
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].String(), `has no node "Hull_LOD2"`) {
				t.Fatalf("problems:\n%v\nwant one, about hero/Hull_LOD2", rep.Problems)
			}
		})
	}
}
