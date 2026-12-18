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
