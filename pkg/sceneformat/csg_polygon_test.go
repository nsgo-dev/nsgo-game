package sceneformat_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/sceneformat"
)

// TestCSGPolygonOutlineRules pins that Parse refuses a polygon outline pkg/world3d/csg cannot build, at the point or the points field at fault, instead of leaving it to scenemodel.Build.
func TestCSGPolygonOutlineRules(t *testing.T) {
	scene := func(csg string) string {
		return "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: c\n        csg: {op: union}\n        children:\n          - {id: p, csg: " + csg + "}\n"
	}
	pointsPath := []string{"layers", "0", "objects", "0", "children", "0", "csg", "points"}
	for _, tc := range []struct {
		name    string
		csg     string
		path    []string // nil: valid
		message string
	}{
		{"spin point left of the axis", "{shape: polygon, mode: spin, points: [[1, 0], [-1, 0], [1, 1]]}", append(slices.Clone(pointsPath), "1"), "spin requires all points to have X >= 0"},
		{"zero area", "{shape: polygon, depth: 1, points: [[0, 0], [1, 0], [2, 0]]}", pointsPath, "zero area"},
		{"repeated points leave fewer than three", "{shape: polygon, depth: 1, points: [[0, 0], [1, 1], [0, 0]]}", pointsPath, "fewer than 3 distinct points"},
		{"self-intersecting", "{shape: polygon, depth: 1, points: [[0, 0], [3, 2], [3, 0], [0, 1]]}", pointsPath, "self-intersecting"},
		{"valid lathe profile", "{shape: polygon, mode: spin, points: [[0, 0], [1, 0], [1, 1], [0, 1]]}", nil, ""},
		{"negative X in depth mode", "{shape: polygon, depth: 1, points: [[-1, 0], [1, 0], [1, 1]]}", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(scene(tc.csg)))
			if tc.path == nil {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				return
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse = %v, want a *FieldError", err)
			}
			if !slices.Equal(fe.Path, tc.path) {
				t.Errorf("FieldError.Path = %q, want %q", fe.Path, tc.path)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Parse = %v, want it to mention %q", err, tc.message)
			}
		})
	}
}

func TestCSGTubeValidation(t *testing.T) {
	valid := `version: 4
layers:
  - name: world
    objects:
      - id: route
        path3d:
          points: [{p: [0, 0, 0]}, {p: [0, 0, -2]}]
      - id: pipe
        csg: {shape: tube, radius: 0.2, segments: 12, path: route}
`
	if _, err := sceneformat.Parse([]byte(valid)); err != nil {
		t.Fatalf("valid tube Parse: %v", err)
	}
	for _, tc := range []struct {
		name, csg, field string
	}{
		{"missing radius", "{shape: tube, path: route}", "radius"},
		{"missing path", "{shape: tube, radius: 0.2}", "path"},
		{"points", "{shape: tube, radius: 0.2, path: route, points: [[0, 0], [1, 0], [0, 1]]}", "points"},
		{"mode", "{shape: tube, radius: 0.2, path: route, mode: path}", "mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: route\n        path3d:\n          points: [{p: [0, 0, 0]}, {p: [0, 0, -2]}]\n      - id: pipe\n        csg: " + tc.csg + "\n"
			_, err := sceneformat.Parse([]byte(raw))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "csg."+tc.field) {
				t.Fatalf("Parse error = %v, want csg.%s", err, tc.field)
			}
		})
	}
}
