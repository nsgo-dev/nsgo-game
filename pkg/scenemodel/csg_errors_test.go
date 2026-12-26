package scenemodel_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestCSGBuildErrorsCarryFieldPath pins that a CSG error scenemodel.Build and BakeCSG find only while evaluating the subtree is a *sceneformat.FieldError at the failing object's field, so a tool can turn it into a line, and keeps its message.
func TestCSGBuildErrorsCarryFieldPath(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: props
    objects:
      - id: marker
  - name: world
    objects:
      - id: rail
      - id: stub
        path3d:
          points:
            - p: [0, 0, 0]
            - p: [0, 0, 0]
      - id: group
        children:
          - id: lathe
            csg: {op: union}
            children:
              - {id: base, csg: {shape: box, size: [1, 1, 1]}}
              - {id: profile, csg: {shape: polygon, depth: 1, points: [[0, 0], [1, 0], [1, 1], [0, 1]]}}
`
	parse := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}
	profile := func(doc *sceneformat.SceneDoc) *sceneformat.CSGDoc {
		return doc.Layers[1].Objects[2].Children[0].Children[1].CSG
	}
	base := []string{"layers", "1", "objects", "2", "children", "0", "children", "1", "csg"}
	for _, tc := range []struct {
		name    string
		edit    func(c *sceneformat.CSGDoc)
		path    []string
		message string
	}{
		{
			// Validate cannot see that a Path3D has zero length; the polygon sweep finds it.
			name:    "sweep along a zero-length path",
			edit:    func(c *sceneformat.CSGDoc) { c.Mode, c.Path = "path", "stub" },
			path:    base,
			message: `csg shape "profile": csg: invalid input: polygon path length 0 must be positive`,
		},
		{
			name:    "path naming an object that is not a Path3D",
			edit:    func(c *sceneformat.CSGDoc) { c.Mode, c.Path = "path", "rail" },
			path:    append(slices.Clone(base), "path"),
			message: `path "rail" does not name a Path3D object`,
		},
		{
			name: "tube path naming an object that is not a Path3D",
			edit: func(c *sceneformat.CSGDoc) {
				*c = sceneformat.CSGDoc{Shape: "tube", Radius: 0.2, Path: "rail"}
			},
			path:    append(slices.Clone(base), "path"),
			message: `path "rail" does not name a Path3D object`,
		},
		{
			name: "tube path naming no object",
			edit: func(c *sceneformat.CSGDoc) {
				*c = sceneformat.CSGDoc{Shape: "tube", Radius: 0.2, Path: "missing"}
			},
			path:    append(slices.Clone(base), "path"),
			message: `"missing"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(t *testing.T, err error) {
				t.Helper()
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) {
					t.Fatalf("error = %v, want a *sceneformat.FieldError", err)
				}
				if !slices.Equal(fe.Path, tc.path) {
					t.Errorf("FieldError.Path = %q, want %q", fe.Path, tc.path)
				}
				if !strings.Contains(err.Error(), tc.message) {
					t.Errorf("error = %v, want it to contain %q", err, tc.message)
				}
			}

			scenemodel.ClearCSGCache()
			doc := parse(t)
			tc.edit(profile(doc))
			_, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
			check(t, err)
			if err != nil && !strings.HasPrefix(err.Error(), `scenemodel: layer "world" object "lathe": `) {
				t.Errorf("Build = %v, want the layer and object prefix kept", err)
			}

			scenemodel.ClearCSGCache()
			_, _, err = scenemodel.BakeCSG(doc, "lathe", csgTestAssets())
			check(t, err)
		})
	}
}

func TestCSGErrorPathsComprehensive(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: bg
    objects:
      - id: filler
  - name: world
    objects:
      - id: decoys
      - id: standalone
        csg: {shape: box, size: [1, 1, 1]}
      - id: holder
        children:
          - id: pad
          - id: nested
            csg: {op: union}
            children:
              - id: base
                csg: {shape: box, size: [2, 2, 2]}
              - id: sub
                csg: {op: subtract}
                children:
                  - id: sub_a
                    csg: {shape: box, size: [1, 1, 1]}
                  - id: sub_b
                    csg: {shape: box, size: [0.5, 0.5, 0.5]}
`
	parse := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}
	nestedRoot := func(doc *sceneformat.SceneDoc) *sceneformat.ObjectDoc {
		return &doc.Layers[1].Objects[2].Children[1]
	}

	cases := []struct {
		name      string
		targetID  string
		edit      func(doc *sceneformat.SceneDoc)
		wantPath  []string
		bakeOnly  bool
		checkObj  bool
		objTarget func(doc *sceneformat.SceneDoc) *sceneformat.ObjectDoc
		objPath   []string
	}{
		{
			name:     "root standalone missing mesh",
			targetID: "standalone",
			edit: func(doc *sceneformat.SceneDoc) {
				doc.Layers[1].Objects[1].CSG = &sceneformat.CSGDoc{Shape: "mesh", Mesh: "models/missing.glb"}
			},
			wantPath:  []string{"layers", "1", "objects", "1", "csg", "mesh"},
			checkObj:  true,
			objTarget: func(doc *sceneformat.SceneDoc) *sceneformat.ObjectDoc { return &doc.Layers[1].Objects[1] },
			objPath:   []string{"layers", "0", "objects", "0", "csg", "mesh"},
		},
		{
			name:     "root standalone shell too thick",
			targetID: "standalone",
			edit: func(doc *sceneformat.SceneDoc) {
				doc.Layers[1].Objects[1].CSG.Shell = &sceneformat.CSGShellDoc{Thickness: 0.6}
			},
			wantPath:  []string{"layers", "1", "objects", "1", "csg", "shell", "thickness"},
			checkObj:  true,
			objTarget: func(doc *sceneformat.SceneDoc) *sceneformat.ObjectDoc { return &doc.Layers[1].Objects[1] },
			objPath:   []string{"layers", "0", "objects", "0", "csg", "shell", "thickness"},
		},
		{
			name:     "root combiner missing material inherited by grandchild across valid sibling",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Material = "materials/missing.material.yaml"
				nestedRoot(doc).Children[0].Material = "materials/plaster.material.yaml"
			},
			wantPath:  []string{"layers", "1", "objects", "2", "children", "1", "material"},
			checkObj:  true,
			objTarget: nestedRoot,
			objPath:   []string{"layers", "0", "objects", "0", "material"},
		},
		{
			name:     "child combiner missing material inherited by grandchild",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Material = "materials/plaster.material.yaml"
				nestedRoot(doc).Children[1].Material = "materials/missing.material.yaml"
			},
			wantPath:  []string{"layers", "1", "objects", "2", "children", "1", "children", "1", "material"},
			checkObj:  true,
			objTarget: nestedRoot,
			objPath:   []string{"layers", "0", "objects", "0", "children", "1", "material"},
		},
		{
			name:     "grandchild overrides valid parent material with missing material",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Material = "materials/plaster.material.yaml"
				nestedRoot(doc).Children[1].Material = "materials/inner.material.yaml"
				nestedRoot(doc).Children[1].Children[1].Material = "materials/missing.material.yaml"
			},
			wantPath:  []string{"layers", "1", "objects", "2", "children", "1", "children", "1", "children", "1", "material"},
			checkObj:  true,
			objTarget: nestedRoot,
			objPath:   []string{"layers", "0", "objects", "0", "children", "1", "children", "1", "material"},
		},
		{
			name:     "grandchild missing mesh",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Children[1].Children[1].CSG = &sceneformat.CSGDoc{Shape: "mesh", Mesh: "models/missing.glb"}
			},
			wantPath: []string{"layers", "1", "objects", "2", "children", "1", "children", "1", "children", "1", "csg", "mesh"},
		},
		{
			name:     "grandchild missing font",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Children[1].Children[1].CSG = &sceneformat.CSGDoc{Shape: "text", Text: "HI", Font: "fonts/missing.ttf", FontSize: 1, Depth: 0.2}
			},
			wantPath: []string{"layers", "1", "objects", "2", "children", "1", "children", "1", "children", "1", "csg", "font"},
		},
		{
			name:     "grandchild shell too thick",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Children[1].Children[1].CSG.Shell = &sceneformat.CSGShellDoc{Thickness: 0.4}
			},
			wantPath: []string{"layers", "1", "objects", "2", "children", "1", "children", "1", "children", "1", "csg", "shell", "thickness"},
		},
		{
			name:     "grandchild invalid operand op in BakeCSG",
			targetID: "nested",
			edit: func(doc *sceneformat.SceneDoc) {
				nestedRoot(doc).Children[1].Children[1].CSG.Op = "bogus"
			},
			wantPath: []string{"layers", "1", "objects", "2", "children", "1", "children", "1", "children", "1", "csg", "op"},
			bakeOnly: true,
		},
	}

	assertFieldPath := func(t *testing.T, label string, err error, want []string) {
		t.Helper()
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("%s error = %v, want *sceneformat.FieldError", label, err)
		}
		if !slices.Equal(fe.Path, want) {
			t.Errorf("%s FieldError.Path = %q, want %q", label, fe.Path, want)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.bakeOnly {
				scenemodel.ClearCSGCache()
				doc := parse(t)
				tc.edit(doc)
				_, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
				assertFieldPath(t, "Build", err, tc.wantPath)
			}

			scenemodel.ClearCSGCache()
			doc := parse(t)
			tc.edit(doc)
			_, _, err := scenemodel.BakeCSG(doc, tc.targetID, csgTestAssets())
			assertFieldPath(t, "BakeCSG", err, tc.wantPath)

			if tc.checkObj {
				scenemodel.ClearCSGCache()
				doc := parse(t)
				tc.edit(doc)
				_, err := scenemodel.BuildObject(tc.objTarget(doc), scene3d.NewNode("root"), csgTestAssets())
				assertFieldPath(t, "BuildObject", err, tc.objPath)
			}
		})
	}
}
