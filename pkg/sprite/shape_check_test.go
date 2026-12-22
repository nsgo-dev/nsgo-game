package sprite_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

func vecs(xy ...float32) []math2d.Vec2 {
	out := make([]math2d.Vec2, 0, len(xy)/2)
	for i := 0; i+1 < len(xy); i += 2 {
		out = append(out, math2d.Vec2{X: xy[i], Y: xy[i+1]})
	}
	return out
}

// regular returns a convex polygon of n vertices on a circle of radius 10 about (20, 20).
func regular(n int) []math2d.Vec2 {
	out := make([]math2d.Vec2, n)
	for i := range out {
		a := 2 * math.Pi * float64(i) / float64(n)
		out[i] = math2d.Vec2{X: float32(20 + 10*math.Cos(a)), Y: float32(20 + 10*math.Sin(a))}
	}
	return out
}

func TestCheckShape(t *testing.T) {
	ok := map[string][]math2d.Vec2{
		"clockwise square":         vecs(0, 0, 10, 0, 10, 10, 0, 10),
		"counterclockwise square":  vecs(0, 0, 0, 10, 10, 10, 10, 0),
		"triangle":                 vecs(0, 0, 10, 0, 5, 8),
		"vertex on an edge":        vecs(0, 0, 5, 0, 10, 0, 10, 10, 0, 10),
		"rounding below tolerance": vecs(0, 0, 5, 0.004, 10, 0, 10, 10, 0, 10),
		"octagon":                  regular(8),
		"closed triangle":          vecs(0, 0, 10, 0, 5, 8, 0, 0),
		"repeated vertex":          vecs(0, 0, 10, 0, 10, 0, 5, 8),
	}
	for name, poly := range ok {
		if err := sprite.CheckShape(poly); err != nil {
			t.Errorf("%s: CheckShape = %v, want nil", name, err)
		}
	}
	bad := map[string]struct {
		poly []math2d.Vec2
		want string
	}{
		"two vertices":                    {vecs(0, 0, 10, 0), "fewer than 3"},
		"nine vertices":                   {regular(9), "9 vertices, more than 8"},
		"concave L":                       {vecs(0, 0, 10, 0, 10, 4, 4, 4, 4, 10, 0, 10), "concave at vertex 3"},
		"collinear":                       {vecs(0, 0, 5, 0, 10, 0), "no area"},
		"concave after a repeated vertex": {vecs(0, 0, 0, 0, 10, 0, 10, 4, 4, 4, 4, 10, 0, 10), "concave at vertex 4"},
		"not finite":                      {vecs(0, 0, float32(math.Inf(1)), 0, 5, 5), "vertex 1 is not finite"},
		"pentagram":                       {vecs(10, 0, 16, 18, 0, 7, 20, 7, 4, 18), "crosses itself"},
	}
	for name, tc := range bad {
		err := sprite.CheckShape(tc.poly)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: CheckShape = %v, want an error containing %q", name, err, tc.want)
		}
	}
}

func TestLoadAtlasRefusesConcaveAndOversizedShapes(t *testing.T) {
	for _, tc := range []struct {
		name, shapes, want string
	}{
		{"nine vertices", `[{"x":0,"y":0},{"x":8,"y":0},{"x":8,"y":8},{"x":0,"y":8}],[{"x":10,"y":0},{"x":14,"y":1},{"x":16,"y":3},{"x":17,"y":6},{"x":16,"y":9},{"x":14,"y":11},{"x":10,"y":12},{"x":6,"y":9},{"x":7,"y":3}]`, `frame "crate" shape 1 has 9 vertices, more than 8`},
		{"concave", `[{"x":0,"y":0},{"x":10,"y":0},{"x":10,"y":4},{"x":4,"y":4},{"x":4,"y":10},{"x":0,"y":10}]`, `frame "crate" shape 0 is concave at vertex 3`},
	} {
		data := `{"frames":{"crate":{"frame":{"x":0,"y":0,"w":20,"h":20},"shapes":[` + tc.shapes + `]}}}`
		_, err := sprite.LoadAtlas(heroImage, []byte(data))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: LoadAtlas err = %v, want it to contain %q", tc.name, err, tc.want)
		}
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Line == 0 {
			t.Fatalf("%s: LoadAtlas err = %#v, want a *loaderr.Error with a line", tc.name, err)
		}
	}
}
