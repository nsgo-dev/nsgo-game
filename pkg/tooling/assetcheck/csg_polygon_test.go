package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

// TestCSGPolygonOutlineReportsLine pins that game check reports a polygon outline pkg/world3d/csg cannot build at the line of the point or the points field at fault.
func TestCSGPolygonOutlineReportsLine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		points  string
		mode    string
		line    int
		message string
	}{
		{"spin point left of the axis", "\n                - [1, 0]\n                - [-1, 0]\n                - [1, 1]", "spin", 13, "spin requires all points to have X >= 0"},
		{"self-intersecting outline", " [[0, 0], [3, 2], [3, 0], [0, 1]]", "depth", 11, "self-intersecting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			scene := `version: 4
layers:
  - name: world
    objects:
      - id: lathe
        csg: {op: union}
        children:
          - id: profile
            csg:
              shape: polygon
              points:` + tc.points + `
              mode: ` + tc.mode + `
              depth: 1
`
			fsys["scenes/lathe.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
			r := mustCheck(t, fsys)
			for _, p := range r.Problems {
				if p.File == "scenes/lathe.scene.yaml" && p.Line == tc.line && strings.Contains(p.Message, tc.message) {
					return
				}
			}
			t.Fatalf("want a problem at scenes/lathe.scene.yaml:%d mentioning %q, got:\n%s", tc.line, tc.message, problems(r))
		})
	}
}

// TestCSGPolygonHolesReportsLine pins that game check reports broken hole rules at csg.holes.<h>.<i>, csg.holes.<h> and csg.holes with file and line.
func TestCSGPolygonHolesReportsLine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		scene   string
		line    int
		message string
	}{
		{
			name: "non-finite hole point reports csg.holes.0.1",
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: washer
        csg:
          shape: polygon
          depth: 0.3
          points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
          holes:
            - - [-0.4, -0.4]
              - [.nan, 0.4]
              - [0.4, 0.4]
`,
			line:    12,
			message: "not finite",
		},
		{
			name: "hole outside outline reports csg.holes.0",
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: washer
        csg:
          shape: polygon
          depth: 0.3
          points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
          holes:
            - [[2, 2], [3, 2], [3, 3]]
`,
			line:    11,
			message: "outside the outline",
		},
		{
			name: "holes on non-polygon reports csg.holes",
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: block
        csg:
          shape: box
          size: [1, 1, 1]
          holes:
            - [[-0.2, -0.2], [0.2, -0.2], [0, 0.2]]
`,
			line:    9,
			message: "applies only to shape polygon",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			fsys["scenes/washer.scene.yaml"] = &fstest.MapFile{Data: []byte(tc.scene)}
			r := mustCheck(t, fsys)
			for _, p := range r.Problems {
				if p.File == "scenes/washer.scene.yaml" && p.Line == tc.line && strings.Contains(p.Message, tc.message) {
					return
				}
			}
			t.Fatalf("want a problem at scenes/washer.scene.yaml:%d mentioning %q, got:\n%s", tc.line, tc.message, problems(r))
		})
	}
}
