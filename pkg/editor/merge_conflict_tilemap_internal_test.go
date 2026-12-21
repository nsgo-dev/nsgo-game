package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestApplyTilemapFieldFromOrientation checks that resolving a conflict on one of a tilemap's orientation fields copies only that field from the chosen side.
func TestApplyTilemapFieldFromOrientation(t *testing.T) {
	src := &sceneformat.TilemapDoc{Orientation: "hexagonal", StaggerAxis: "x", StaggerIndex: "even", HexSideLength: 8, Width: 9}
	for _, tc := range []struct {
		field string
		want  sceneformat.TilemapDoc
	}{
		{"orientation", sceneformat.TilemapDoc{Orientation: "hexagonal", Width: 4}},
		{"staggerAxis", sceneformat.TilemapDoc{StaggerAxis: "x", Width: 4}},
		{"staggerIndex", sceneformat.TilemapDoc{StaggerIndex: "even", Width: 4}},
		{"hexSideLength", sceneformat.TilemapDoc{HexSideLength: 8, Width: 4}},
	} {
		dst := &sceneformat.TilemapDoc{Width: 4}
		applyTilemapFieldFrom(&dst, src, tc.field)
		if dst.Orientation != tc.want.Orientation || dst.StaggerAxis != tc.want.StaggerAxis || dst.StaggerIndex != tc.want.StaggerIndex || dst.HexSideLength != tc.want.HexSideLength || dst.Width != tc.want.Width {
			t.Errorf("field %s: got %+v, want %+v", tc.field, *dst, tc.want)
		}
	}
}
