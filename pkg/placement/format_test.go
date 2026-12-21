package placement_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*placement.Document]{
		Decode: placement.Parse,
		Encode: placement.Encode,
		Files:  []string{"testdata/farm.yaml", "testdata/hex.yaml", "testdata/town.yaml"},
		Doc:    "placement",
	})
}

func TestLayoutFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*placement.Layout[string]]{
		Decode: placement.ParseLayout[string],
		Encode: placement.EncodeLayout[string],
		Files:  []string{"testdata/layout.yaml"},
		Doc:    "placement#layout",
	})
}

func TestParseLoadErrors(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		field string
		line  int
	}{
		{name: "unknown field", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    size: 2\n", line: 6},
		{name: "unknown lattice", doc: "version: 1\nlattice: triangle\nfootprints:\n  - name: a\n    mask: [x]\n", field: "lattice"},
		{name: "no footprints", doc: "version: 1\nlattice: square\nfootprints: []\n", field: "footprints"},
		{name: "duplicate name", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n  - name: a\n    mask: [x]\n", field: "footprints[1].name"},
		{name: "comment mark in a mask", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask:\n      - xx\n      - \"#.\"\n", field: "footprints[0].mask[1]"},
		{name: "ragged mask", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask:\n      - xx\n      - x\n", field: "footprints[0].mask[1]"},
		{name: "empty mask", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [..]\n", field: "footprints[0].mask"},
		{name: "pivot outside the mask", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [xx]\n    pivot: {x: 0, \"y\": 1}\n", field: "footprints[0].pivot"},
		{name: "rotation the lattice lacks", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [xx]\n    rotations: [0, 4]\n", field: "footprints[0].rotations[1]"},
		{name: "rotations out of order", doc: "version: 1\nlattice: hex\nfootprints:\n  - name: a\n    mask: [xx]\n    rotations: [3, 1]\n", field: "footprints[0].rotations[1]"},
		{name: "duplicate tag", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    adjacent: [road, road]\n", field: "footprints[0].adjacent[1]"},
		{name: "required and forbidden", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    requires: [soil]\n    forbids: [soil]\n", field: "footprints[0].forbids[0]"},
		{name: "unknown entrance field", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    entrances:\n      - cell: {x: 0, \"y\": 1}\n        facing: south\n", line: 8},
		{name: "entrance on a covered cell", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [xx]\n    entrances:\n      - cell: {x: 0, \"y\": 1}\n      - cell: {x: 1, \"y\": 0}\n", field: "footprints[0].entrances[1].cell"},
		{name: "entrance on an uncovered mask cell away from the object", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x.., ...]\n    entrances:\n      - cell: {x: 2, \"y\": 1}\n", field: "footprints[0].entrances[0].cell"},
		{name: "entrance only diagonal to the object", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    entrances:\n      - cell: {x: 1, \"y\": 1}\n", field: "footprints[0].entrances[0].cell"},
		{name: "hex entrance not next to the object", doc: "version: 1\nlattice: hex\nfootprints:\n  - name: a\n    mask: [x]\n    entrances:\n      - cell: {x: 1, \"y\": 1}\n", field: "footprints[0].entrances[0].cell"},
		{name: "duplicate entrance", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    entrances:\n      - cell: {x: 0, \"y\": 1}\n        requires: [road]\n      - cell: {x: 0, \"y\": 1}\n        requires: [lit]\n", field: "footprints[0].entrances[1].cell"},
		{name: "duplicate entrance tag", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    entrances:\n      - cell: {x: 0, \"y\": -1}\n        requires: [road, road]\n", field: "footprints[0].entrances[0].requires[1]"},
		{name: "blank entrance tag", doc: "version: 1\nlattice: square\nfootprints:\n  - name: a\n    mask: [x]\n    entrances:\n      - cell: {x: -1, \"y\": 0}\n        requires: [\"dirt road\"]\n", field: "footprints[0].entrances[0].requires[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte(tt.doc)
			_, err := placement.Parse(data)
			if tt.field == "" {
				loaderrtest.Expect(t, err, "", tt.line)
				return
			}
			loaderrtest.ExpectField(t, err, "", data, tt.field)
		})
	}
}

func TestParseLayoutLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nobjects:\n  - id: a\n    footprint: barn\n    at: {x: 0, \"y\": 0}\n    owner: me\n")
		_, err := placement.ParseLayout[string](data)
		loaderrtest.Expect(t, err, "", 6)
	})
	t.Run("ids out of order", func(t *testing.T) {
		data := []byte("version: 1\nobjects:\n  - id: b\n    footprint: barn\n    at: {x: 0, \"y\": 0}\n  - id: a\n    footprint: barn\n    at: {x: 3, \"y\": 0}\n")
		_, err := placement.ParseLayout[string](data)
		loaderrtest.ExpectField(t, err, "", data, "objects[1].id")
	})
	t.Run("no footprint", func(t *testing.T) {
		data := []byte("version: 1\nobjects:\n  - id: 7\n    footprint: \"\"\n    at: {x: 0, \"y\": 0}\n")
		_, err := placement.ParseLayout[int](data)
		loaderrtest.ExpectField(t, err, "", data, "objects[0].footprint")
	})
}

func TestLoadNamesTheObject(t *testing.T) {
	g := farm(t)
	tests := []struct {
		name   string
		object placement.Object[string]
		field  string
	}{
		{"unknown footprint", placement.Object[string]{ID: "a", Placement: placement.Placement{Footprint: "silo"}}, "objects[0].footprint"},
		{"rotation past the lattice", placement.Object[string]{ID: "a", Placement: placement.Placement{Footprint: "barn", Rotation: 4}}, "objects[0].rotation"},
		{"refused cell", placement.Object[string]{ID: "a", Placement: placement.Placement{Footprint: "barn", At: placement.Cell{X: 5}}}, "objects[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := g.Load(&placement.Layout[string]{Version: 1, Objects: []placement.Object[string]{tt.object}})
			e, ok := loaderr.As(err)
			if !ok || e.Field != tt.field || e.Fix == "" {
				t.Fatalf("Load error = %v, want a *loaderr.Error for %s with a fix", err, tt.field)
			}
		})
	}
}
