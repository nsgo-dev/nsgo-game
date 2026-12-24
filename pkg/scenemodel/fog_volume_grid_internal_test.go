package scenemodel

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestSelectOpenVDBScalarGridPassesOverGridsWithoutATree(t *testing.T) {
	undecoded := &render3d.OpenVDBGrid{Name: "density", GridType: "Tree_vec3i_5_4_3"}
	smoke := &render3d.OpenVDBGrid{Name: "smoke", GridType: "Tree_float_5_4_3", ValueType: render3d.OpenVDBFloat}
	f := &render3d.OpenVDBFile{Grids: []*render3d.OpenVDBGrid{undecoded, smoke}}

	if g, err := selectOpenVDBScalarGrid(f, "", "density"); err != nil || g != smoke {
		t.Errorf("default grid = %v (%v), want smoke", g, err)
	}
	if _, err := selectOpenVDBScalarGrid(f, "density", ""); err == nil || !strings.Contains(err.Error(), "Tree_vec3i_5_4_3") {
		t.Errorf("naming the undecoded grid: %v, want an error naming its type", err)
	}
	if _, err := selectOpenVDBScalarGrid(&render3d.OpenVDBFile{Grids: f.Grids[:1]}, "", ""); err == nil {
		t.Error("a file with only an undecoded grid selected one")
	}
}
