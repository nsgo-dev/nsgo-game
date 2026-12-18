package sceneformat_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestSkinParseValidateAndRoundTrip(t *testing.T) {
	input := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Skinned
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
          radius: 0.12
          subdivisions: 16
      - id: csg_prim
        csg:
          shape: box
          size: [1, 1, 1]
        skin:
          joints: [hip, knee]
      - id: csg_comb
        csg: {}
        skin:
          joints: [hip, knee, ankle]
        children:
          - id: part_a
            csg:
              shape: box
              size: [1, 1, 1]
      - id: blob
        model: models/blob.glb
        skin:
          joints: [hip, knee, ankle]
          radius: 0.2
      - id: body_mesh
        model: models/blob.glb
        modelMesh: Body
        skin:
          joints: [hip, knee]
      - id: body_node
        model: models/blob.glb
        modelNode: Creature
        skin:
          joints: [hip, knee]
`
	doc, err := sceneformat.Parse([]byte(input))
	if err != nil {
		t.Fatalf("Parse valid skinned scene: %v", err)
	}
	leg := doc.Layers[0].Objects[1]
	if leg.Skin == nil {
		t.Fatal("leg.Skin is nil")
	}
	if !slices.Equal(leg.Skin.Joints, []string{"hip", "knee", "ankle"}) {
		t.Fatalf("leg.Skin.Joints = %v, want [hip knee ankle]", leg.Skin.Joints)
	}
	if leg.Skin.Radius != 0.12 {
		t.Fatalf("leg.Skin.Radius = %v, want 0.12", leg.Skin.Radius)
	}
	if leg.Skin.Subdivisions != 16 {
		t.Fatalf("leg.Skin.Subdivisions = %d, want 16", leg.Skin.Subdivisions)
	}
	blob := doc.Layers[0].Objects[4]
	if blob.Model != "models/blob.glb" || blob.Skin == nil || !slices.Equal(blob.Skin.Joints, []string{"hip", "knee", "ankle"}) || blob.Skin.Radius != 0.2 {
		t.Fatalf("unexpected blob object: %+v", blob)
	}
	bodyMesh := doc.Layers[0].Objects[5]
	if bodyMesh.Model != "models/blob.glb" || bodyMesh.ModelMesh != "Body" || bodyMesh.Skin == nil || !slices.Equal(bodyMesh.Skin.Joints, []string{"hip", "knee"}) {
		t.Fatalf("unexpected body_mesh object: %+v", bodyMesh)
	}
	bodyNode := doc.Layers[0].Objects[6]
	if bodyNode.Model != "models/blob.glb" || bodyNode.ModelNode != "Creature" || bodyNode.Skin == nil || !slices.Equal(bodyNode.Skin.Joints, []string{"hip", "knee"}) {
		t.Fatalf("unexpected body_node object: %+v", bodyNode)
	}
	if err := sceneformat.CheckObjectModel(&blob); err != nil {
		t.Fatalf("CheckObjectModel(model+skin): %v", err)
	}
	if err := sceneformat.CheckObjectModel(&bodyMesh); err != nil {
		t.Fatalf("CheckObjectModel(model+modelMesh+skin): %v", err)
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	encoded2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(encoded) != string(encoded2) {
		t.Fatalf("round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", encoded, encoded2)
	}
}

func TestSkinValidationErrors(t *testing.T) {
	tooManyJoints := make([]string, sceneformat.MaxSkinJoints+1)
	jointObjs := make([]sceneformat.ObjectDoc, sceneformat.MaxSkinJoints+1)
	for i := range tooManyJoints {
		id := fmt.Sprintf("j%d", i)
		tooManyJoints[i] = id
		jointObjs[i] = sceneformat.ObjectDoc{ID: id}
	}

	cases := []struct {
		name     string
		doc      *sceneformat.SceneDoc
		wantPath []string
		wantSub  string
	}{
		{
			name: "version 3 refuses skin",
			doc: &sceneformat.SceneDoc{
				Version: 3,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin"},
			wantSub:  "version 4",
		},
		{
			name: "empty joints",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "0", "skin", "joints"},
			wantSub:  "at least one joint",
		},
		{
			name: "empty joint id",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip", ""}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "joints", "1"},
			wantSub:  "must not be empty",
		},
		{
			name: "repeated joint",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip", "hip"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "joints", "1"},
			wantSub:  "repeats joint",
		},
		{
			name: "unknown joint",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip", "missing"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "joints", "1"},
			wantSub:  "names no object",
		},
		{
			name: "joint is skinned object itself",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"leg"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "0", "skin", "joints", "0"},
			wantSub:  "skinned object itself",
		},
		{
			name: "joint is descendant of skinned object",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{
							ID:   "leg",
							Mesh: "capsule",
							Skin: &sceneformat.SkinDoc{Joints: []string{"hip", "inner_knee"}},
							Children: []sceneformat.ObjectDoc{{
								ID: "child",
								Children: []sceneformat.ObjectDoc{{
									ID: "inner_knee",
								}},
							}},
						},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "joints", "1"},
			wantSub:  "descendant",
		},
		{
			name: "more than MaxSkinJoints",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: append(jointObjs, sceneformat.ObjectDoc{
						ID:   "leg",
						Mesh: "capsule",
						Skin: &sceneformat.SkinDoc{Joints: tooManyJoints},
					}),
				}},
			},
			wantPath: []string{"layers", "0", "objects", fmt.Sprintf("%d", len(jointObjs)), "skin", "joints"},
			wantSub:  "exceeding maximum",
		},
		{
			name: "skin with gridMap",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "map", GridMap: "levels/a.gridmap.yaml", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin"},
			wantSub:  "gridMap",
		},
		{
			name: "skin with terrain",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "ground", Terrain: "levels/a.terrain.yaml", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin"},
			wantSub:  "terrain",
		},
		{
			name: "skin without mesh, model or csg",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "empty", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin"},
			wantSub:  "requires mesh, model or csg",
		},
		{
			name: "skin on CSG child inside combiner",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{
							ID:  "comb",
							CSG: &sceneformat.CSGDoc{},
							Children: []sceneformat.ObjectDoc{{
								ID:   "sub",
								CSG:  &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}},
								Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}},
							}},
						},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "children", "0", "skin"},
			wantSub:  "inside a combiner",
		},
		{
			name: "negative radius",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}, Radius: -0.1}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "radius"},
			wantSub:  "non-negative",
		},
		{
			name: "NaN radius",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}, Radius: float32(math.NaN())}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "radius"},
			wantSub:  "finite",
		},
		{
			name: "Inf radius",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}, Radius: float32(math.Inf(1))}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "radius"},
			wantSub:  "finite",
		},
		{
			name: "negative subdivisions",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}, Subdivisions: -1}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "subdivisions"},
			wantSub:  "must be in [0,",
		},
		{
			name: "subdivisions exceeding maximum",
			doc: &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "hip"},
						{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}, Subdivisions: sceneformat.MaxSkinSubdivisions + 1}},
					},
				}},
			},
			wantPath: []string{"layers", "0", "objects", "1", "skin", "subdivisions"},
			wantSub:  "must be in [0,",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("expected *FieldError, got %T: %v", err, err)
			}
			if !slices.Equal(fe.Path, tc.wantPath) {
				t.Errorf("FieldError.Path = %v, want %v (err: %v)", fe.Path, tc.wantPath, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestSkinRefusesUnknownField(t *testing.T) {
	raw := `version: 4
layers:
  - name: main
    objects:
      - id: hip
      - id: leg
        mesh: capsule
        skin:
          joints: [hip]
          bogus: 1
`
	if _, err := sceneformat.Parse([]byte(raw)); err == nil {
		t.Fatal("expected Parse to refuse unknown field inside skin")
	}
}

func TestSkinResolveInstancedScenePrefixesJoints(t *testing.T) {
	legScene := `version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
      - id: leg
        mesh: capsule
        skin:
          joints: [hip, knee]
`
	host := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "left",
				Scene: "prefabs/leg.scene.yaml",
			}},
		}},
	}
	resolved, err := sceneformat.Resolve(host, newMemScenes(map[string]string{"prefabs/leg.scene.yaml": legScene}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	var legObj *sceneformat.ObjectDoc
	sceneformat.WalkObjects(resolved.Layers[0].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
		if o.ID == "left/leg" {
			legObj = o
			return false
		}
		return true
	})
	if legObj == nil || legObj.Skin == nil {
		t.Fatalf("expected resolved left/leg with skin, got %+v", legObj)
	}
	want := []string{"left/hip", "left/knee"}
	if !slices.Equal(legObj.Skin.Joints, want) {
		t.Fatalf("resolved skin joints = %v, want %v", legObj.Skin.Joints, want)
	}
}

func TestSkinOverrideVersionRefusedInV3(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:  3,
		Inherits: "base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"leg": {Skin: &sceneformat.SkinDoc{Joints: []string{"hip"}}},
		},
	}
	err := sceneformat.Validate(doc)
	if err == nil {
		t.Fatal("expected v3 override with skin to fail")
	}
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !slices.Equal(fe.Path, []string{"overrides", "leg", "skin"}) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSkinCloneDeepCopiesJoints(t *testing.T) {
	orig := &sceneformat.ObjectDoc{
		ID:   "leg",
		Mesh: "capsule",
		Skin: &sceneformat.SkinDoc{Joints: []string{"hip", "knee"}, Radius: 0.1, Subdivisions: 8},
	}
	cp := orig.Clone()
	cp.Skin.Joints[0] = "mutated"
	if orig.Skin.Joints[0] != "hip" {
		t.Fatal("Clone shared Skin.Joints slice")
	}
}
