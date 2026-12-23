package sceneformat_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestNodeMasksRoundTripAndDeterministicOrder(t *testing.T) {
	src := `version: 4
name: node_masks
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        layers: 1
        nodeMasks:
          Torso:
            lightMask: 2
          Head:
            lightMask: 4
            shadowMask: 8
          Hair:
            shadowMask: 16
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	obj := doc.Layers[0].Objects[0]
	if len(obj.NodeMasks) != 3 {
		t.Fatalf("len(NodeMasks) = %d, want 3", len(obj.NodeMasks))
	}
	if obj.NodeMasks["Head"].LightMask == nil || *obj.NodeMasks["Head"].LightMask != 4 {
		t.Fatalf("Head.LightMask = %v, want 4", obj.NodeMasks["Head"].LightMask)
	}
	if obj.NodeMasks["Head"].ShadowMask == nil || *obj.NodeMasks["Head"].ShadowMask != 8 {
		t.Fatalf("Head.ShadowMask = %v, want 8", obj.NodeMasks["Head"].ShadowMask)
	}
	if obj.NodeMasks["Torso"].ShadowMask != nil {
		t.Fatalf("Torso.ShadowMask = %v, want nil", obj.NodeMasks["Torso"].ShadowMask)
	}
	if obj.NodeMasks["Hair"].LightMask != nil {
		t.Fatalf("Hair.LightMask = %v, want nil", obj.NodeMasks["Hair"].LightMask)
	}

	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	// Keys must be serialized in deterministic sorted order: Hair < Head < Torso.
	hairIdx := bytes.Index(enc1, []byte("Hair:"))
	headIdx := bytes.Index(enc1, []byte("Head:"))
	torsoIdx := bytes.Index(enc1, []byte("Torso:"))
	if !(hairIdx >= 0 && hairIdx < headIdx && headIdx < torsoIdx) {
		t.Fatalf("encoded nodeMasks keys not sorted:\n%s", enc1)
	}

	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip encode mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}

	// Scenes without nodeMasks must not emit the field.
	plain := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/prop.glb"}},
		}},
	}
	plainYAML, err := sceneformat.Encode(plain)
	if err != nil {
		t.Fatalf("Encode plain: %v", err)
	}
	if bytes.Contains(plainYAML, []byte("nodeMasks")) {
		t.Fatalf("plain scene unexpectedly contains nodeMasks:\n%s", plainYAML)
	}
}

func TestNodeMasksValidation(t *testing.T) {
	cases := []struct {
		name     string
		yamlSrc  string
		wantPath []string
		wantSub  string
	}{
		{
			name: "unknown field rejected",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          Head:
            lightMask: 2
            bogus: 1
`,
			wantSub: "bogus",
		},
		{
			name: "version 3 rejected",
			yamlSrc: `version: 3
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          Head:
            lightMask: 2
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks"},
			wantSub:  "needs version 4",
		},
		{
			name: "requires model",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
        nodeMasks:
          Head:
            lightMask: 2
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks"},
			wantSub:  "requires model",
		},
		{
			name: "cannot combine with modelMesh",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        modelMesh: Body
        nodeMasks:
          Head:
            lightMask: 2
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks"},
			wantSub:  "cannot be combined with modelMesh",
		},
		{
			name: "empty node name rejected",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          "   ":
            lightMask: 2
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks"},
			wantSub:  "empty node name",
		},
		{
			name: "empty entry rejected",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          Head: {}
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks", "Head"},
			wantSub:  "must set lightMask or shadowMask",
		},
		{
			name: "zero lightMask rejected",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          Head:
            lightMask: 0
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks", "Head", "lightMask"},
			wantSub:  "must be non-zero",
		},
		{
			name: "zero shadowMask rejected",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          Head:
            shadowMask: 0
`,
			wantPath: []string{"layers", "0", "objects", "0", "nodeMasks", "Head", "shadowMask"},
			wantSub:  "must be non-zero",
		},
		{
			name: "negative mask rejected",
			yamlSrc: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        nodeMasks:
          Head:
            lightMask: -1
`,
			wantSub: "expected uint32",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yamlSrc))
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.wantSub)
			}
			if tc.wantPath != nil {
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) {
					t.Fatalf("error = %v, want *sceneformat.FieldError", err)
				}
				if !slices.Equal(fe.Path, tc.wantPath) {
					t.Fatalf("FieldError.Path = %q, want %q", fe.Path, tc.wantPath)
				}
			}
		})
	}
}

func TestNodeMasksCloneMergeResolveAndHash(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "hero",
				Model:    "models/hero.glb",
				Lightmap: &sceneformat.LightmapDoc{Static: true},
				NodeMasks: map[string]sceneformat.NodeMasksDoc{
					"Head": {LightMask: sceneformat.Uint32(2), ShadowMask: sceneformat.Uint32(4)},
				},
			}},
		}},
	}

	// Clone must deep-copy the map and pointer fields.
	cloned := base.Clone()
	*cloned.Layers[0].Objects[0].NodeMasks["Head"].LightMask = 99
	cloned.Layers[0].Objects[0].NodeMasks["Arm"] = sceneformat.NodeMasksDoc{ShadowMask: sceneformat.Uint32(8)}
	if *base.Layers[0].Objects[0].NodeMasks["Head"].LightMask != 2 {
		t.Fatal("Clone shared LightMask pointer with original")
	}
	if _, ok := base.Layers[0].Objects[0].NodeMasks["Arm"]; ok {
		t.Fatal("Clone shared NodeMasks map with original")
	}

	// LightmapSceneHash changes when NodeMasks changes.
	h1 := sceneformat.LightmapSceneHash(base)
	h2 := sceneformat.LightmapSceneHash(cloned)
	if h1 == h2 {
		t.Fatal("LightmapSceneHash did not change when NodeMasks changed")
	}

	// Merge: non-conflicting change on ours wins and is deep-copied.
	ours := base.Clone()
	ours.Layers[0].Objects[0].NodeMasks["Head"] = sceneformat.NodeMasksDoc{
		LightMask:  sceneformat.Uint32(6),
		ShadowMask: sceneformat.Uint32(4),
	}
	theirs := base.Clone()
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("Merge conflicts = %+v, want none", res.Conflicts)
	}
	if *res.Doc.Layers[0].Objects[0].NodeMasks["Head"].LightMask != 6 {
		t.Fatalf("merged Head.LightMask = %d, want 6", *res.Doc.Layers[0].Objects[0].NodeMasks["Head"].LightMask)
	}
	*res.Doc.Layers[0].Objects[0].NodeMasks["Head"].LightMask = 123
	if *ours.Layers[0].Objects[0].NodeMasks["Head"].LightMask != 6 {
		t.Fatal("merged NodeMasks shares pointer with ours")
	}

	// Merge: conflicting changes report a conflict on nodeMasks.
	theirsConflict := base.Clone()
	theirsConflict.Layers[0].Objects[0].NodeMasks["Head"] = sceneformat.NodeMasksDoc{
		LightMask:  sceneformat.Uint32(10),
		ShadowMask: sceneformat.Uint32(4),
	}
	resConflict, err := sceneformat.Merge(base, ours, theirsConflict)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if len(resConflict.Conflicts) != 1 || resConflict.Conflicts[0].Field != "nodeMasks" {
		t.Fatalf("Merge conflicts = %+v, want one on nodeMasks", resConflict.Conflicts)
	}

	// Resolve: ObjectOverride.NodeMasks replaces and clears inherited masks.
	baseBytes, err := sceneformat.Encode(base)
	if err != nil {
		t.Fatalf("Encode base: %v", err)
	}
	load := sceneformat.FSScenes{FS: fstest.MapFS{
		"scenes/base.scene.yaml": &fstest.MapFile{Data: baseBytes},
	}}
	childReplace := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "scenes/base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"hero": {
				NodeMasks: &map[string]sceneformat.NodeMasksDoc{
					"Body": {LightMask: sceneformat.Uint32(16)},
				},
			},
		},
	}
	resolved, err := sceneformat.Resolve(childReplace, load)
	if err != nil {
		t.Fatalf("Resolve replace: %v", err)
	}
	gotNM := resolved.Layers[0].Objects[0].NodeMasks
	if len(gotNM) != 1 || gotNM["Body"].LightMask == nil || *gotNM["Body"].LightMask != 16 {
		t.Fatalf("resolved NodeMasks = %+v, want only Body.LightMask=16", gotNM)
	}

	empty := map[string]sceneformat.NodeMasksDoc{}
	childClear := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "scenes/base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"hero": {NodeMasks: &empty},
		},
	}
	resolvedClear, err := sceneformat.Resolve(childClear, load)
	if err != nil {
		t.Fatalf("Resolve clear: %v", err)
	}
	if len(resolvedClear.Layers[0].Objects[0].NodeMasks) != 0 {
		t.Fatalf("resolved clear NodeMasks = %+v, want empty", resolvedClear.Layers[0].Objects[0].NodeMasks)
	}
}
