package sceneformat_test

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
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

func TestCSGPolygonHolesRoundTripAndSchema(t *testing.T) {
	const src = `version: 4
name: PolygonHoles
layers:
  - name: level
    objects:
      - id: washer
        lightmap: {static: true}
        csg:
          shape: polygon
          mode: depth
          depth: 0.3
          points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
          holes:
            - [[-0.4, -0.4], [-0.4, 0.4], [0.4, 0.4], [0.4, -0.4]]
      - id: plate
        csg:
          shape: polygon
          mode: spin
          spinDegrees: 220
          spinSides: 24
          points: [[1, -1], [3, -1], [3, 1], [1, 1]]
          holes:
            - [[1.5, -0.5], [2.5, -0.5], [2.5, 0.5], [1.5, 0.5]]
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	gotHoles := again.Layers[0].Objects[0].CSG.Holes
	wantHoles := doc.Layers[0].Objects[0].CSG.Holes
	if !reflect.DeepEqual(gotHoles, wantHoles) {
		t.Fatalf("holes after round trip = %v, want %v", gotHoles, wantHoles)
	}
	reencoded, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(reencoded) != string(encoded) {
		t.Fatalf("second Encode changed YAML:\n%s\nwant:\n%s", reencoded, encoded)
	}
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	if err := schema.ValidateYAML(encoded); err != nil {
		t.Fatalf("SceneSchema rejected encoded YAML: %v", err)
	}

	// Verify Clone deep-copies Holes.
	cloned := doc.Clone()
	cloned.Layers[0].Objects[0].CSG.Holes[0][0] = [2]float32{-0.3, -0.3}
	if doc.Layers[0].Objects[0].CSG.Holes[0][0] != [2]float32{-0.4, -0.4} {
		t.Fatal("Clone did not deep-copy CSG.Holes")
	}

	// Verify LightmapSceneHash changes when holes are added or edited.
	hashWithHole := sceneformat.LightmapSceneHash(doc)
	hashEditedHole := sceneformat.LightmapSceneHash(cloned)
	noHole := doc.Clone()
	noHole.Layers[0].Objects[0].CSG.Holes = nil
	hashNoHole := sceneformat.LightmapSceneHash(noHole)
	if hashNoHole == hashWithHole || hashWithHole == hashEditedHole {
		t.Fatalf("LightmapSceneHash did not change with holes: none=%s hole=%s edited=%s", hashNoHole, hashWithHole, hashEditedHole)
	}
}

func TestCSGPolygonHolesValidationRules(t *testing.T) {
	scene := func(csg string) []byte {
		return []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        csg: " + csg + "\n")
	}
	const base = "layers.0.objects.0.csg.holes"

	// Build a YAML list of n points on a circle of radius r.
	circleYAML := func(cx, cy, r float64, n int) string {
		var sb strings.Builder
		sb.WriteByte('[')
		for i := range n {
			if i > 0 {
				sb.WriteString(", ")
			}
			a := 2 * math.Pi * float64(i) / float64(n)
			fmt.Fprintf(&sb, "[%.5f, %.5f]", cx+r*math.Cos(a), cy+r*math.Sin(a))
		}
		sb.WriteByte(']')
		return sb.String()
	}

	for _, tc := range []struct {
		name    string
		csg     string
		path    string
		message string
	}{
		{
			name:    "holes on box",
			csg:     "{shape: box, size: [1, 1, 1], holes: [[[-0.1, -0.1], [0.1, -0.1], [0, 0.1]]]}",
			path:    base,
			message: "applies only to shape polygon",
		},
		{
			name:    "holes on sphere",
			csg:     "{shape: sphere, radius: 1, holes: [[[-0.1, -0.1], [0.1, -0.1], [0, 0.1]]]}",
			path:    base,
			message: "applies only to shape polygon",
		},
		{
			name:    "holes on tube",
			csg:     "{shape: tube, path: r, radius: 0.2, holes: [[[-0.1, -0.1], [0.1, -0.1], [0, 0.1]]]}",
			path:    base,
			message: "applies only to shape polygon",
		},
		{
			name:    "holes on combiner",
			csg:     "{holes: [[[-0.1, -0.1], [0.1, -0.1], [0, 0.1]]]}",
			path:    base,
			message: "applies only to shape polygon",
		},
		{
			name:    "hole with fewer than 3 points",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[0, 0], [0.2, 0.2]]]}",
			path:    base + ".0",
			message: "at least 3 points",
		},
		{
			name:    "hole with NaN point",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[-0.2, -0.2], [.nan, 0], [0.2, 0.2]]]}",
			path:    base + ".0.1",
			message: "not finite",
		},
		{
			name:    "hole with Inf point in second hole",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[-0.8, -0.8], [-0.2, -0.8], [-0.2, -0.2]], [[0.2, 0.2], [0.8, 0.2], [0.8, .inf]]]}",
			path:    base + ".1.2",
			message: "not finite",
		},
		{
			name:    "hole with zero area",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[-0.4, 0], [0, 0], [0.4, 0]]]}",
			path:    base + ".0",
			message: "zero area",
		},
		{
			name:    "self-intersecting hole",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[-0.5, -0.5], [0.5, 0.5], [0.5, -0.5], [-0.5, 0.2]]]}",
			path:    base + ".0",
			message: "self-intersecting",
		},
		{
			name:    "hole outside outline",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[2, 2], [3, 2], [3, 3]]]}",
			path:    base + ".0",
			message: "outside the outline",
		},
		{
			name:    "hole crosses outline",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[0, -0.5], [1.5, -0.5], [1.5, 0.5], [0, 0.5]]]}",
			path:    base + ".0",
			message: "crosses or touches the outline",
		},
		{
			name:    "hole touches outline edge",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[0, -0.5], [1, -0.5], [1, 0.5], [0, 0.5]]]}",
			path:    base + ".0",
			message: "crosses or touches the outline",
		},
		{
			name:    "holes cross each other",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[-0.6, -0.6], [0.2, -0.6], [0.2, 0.2], [-0.6, 0.2]], [[-0.2, -0.2], [0.6, -0.2], [0.6, 0.6], [-0.2, 0.6]]]}",
			path:    base + ".1",
			message: "crosses or touches hole 0",
		},
		{
			name:    "nested holes",
			csg:     "{shape: polygon, depth: 1, points: [[-1, -1], [1, -1], [1, 1], [-1, 1]], holes: [[[-0.8, -0.8], [0.8, -0.8], [0.8, 0.8], [-0.8, 0.8]], [[-0.3, -0.3], [0.3, -0.3], [0.3, 0.3], [-0.3, 0.3]]]}",
			path:    base + ".1",
			message: "lies inside hole 0",
		},
		{
			name:    "total points exceed limit",
			csg:     "{shape: polygon, depth: 1, points: " + circleYAML(0, 0, 10, 1500) + ", holes: [" + circleYAML(0, 0, 3, 600) + "]}",
			path:    base + ".0",
			message: "max 2048",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse(scene(tc.csg))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.name)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse = %v, want a *FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Errorf("FieldError.Path = %s, want %s (%v)", got, tc.path, err)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Parse = %v, want substring %q", err, tc.message)
			}
		})
	}
}
