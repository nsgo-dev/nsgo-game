package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestMesh2DPointHandlesDragInsertRemoveAndUndo(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       1,
		Name:          "MeshHandles",
		VirtualWidth:  320,
		VirtualHeight: 240,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "rope",
						X:  40,
						Y:  40,
						Components: map[string]any{
							sceneformat.Line2DComponentName: map[string]any{
								"version": sceneformat.Line2DComponentVersion,
								"points":  [][2]float64{{0, 0}, {80, 0}, {80, 60}},
								"width":   12.0,
							},
						},
					},
					{
						ID: "terrain",
						X:  180,
						Y:  40,
						Components: map[string]any{
							sceneformat.Polygon2DComponentName: map[string]any{
								"version": sceneformat.Polygon2DComponentVersion,
								"points":  [][2]float64{{0, 0}, {80, 0}, {80, 60}, {0, 60}},
								"color":   "#44aa66",
							},
						},
					},
				},
			},
		},
	}

	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SelectedID = "rope"

	// Open line2d with 3 points exposes 3 vertex handles + 2 edge midpoint handles = 5.
	handles := ed.ShapeHandles2D()
	if len(handles) != 5 {
		t.Fatalf("open line2d ShapeHandles2D = %d, want 5", len(handles))
	}
	var v1 editor.ShapeHandle2D
	found := false
	for _, h := range handles {
		if h.Component == sceneformat.Line2DComponentName && h.Kind == editor.ShapeHandlePolygonVertex && h.Index == 1 {
			v1 = h
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing vertex 1 handle on line2d")
	}

	// Drag vertex 1 by (+20, +10) and commit.
	if _, ok := ed.BeginShapeDrag2D(v1.Pos.X, v1.Pos.Y); !ok {
		t.Fatal("BeginShapeDrag2D failed on line2d vertex 1")
	}
	ed.UpdateShapeDrag2D(v1.Pos.X+20, v1.Pos.Y+10)
	if !ed.EndShapeDrag2D() {
		t.Fatal("EndShapeDrag2D reported no change")
	}
	obj, _, _ := ed.FindObject("rope")
	pts := obj.Components[sceneformat.Line2DComponentName].(map[string]any)["points"].([][2]float64)
	if pts[1][0] != 100 || pts[1][1] != 10 {
		t.Fatalf("dragged line2d point[1] = %v, want [100 10]", pts[1])
	}

	// Undo restores original point.
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	pts = obj.Components[sceneformat.Line2DComponentName].(map[string]any)["points"].([][2]float64)
	if pts[1][0] != 80 || pts[1][1] != 0 {
		t.Fatalf("undone line2d point[1] = %v, want [80 0]", pts[1])
	}

	// Polygon2d with 4 points exposes 4 vertex handles + 4 edge midpoint handles = 8.
	ed.SelectedID = "terrain"
	polyHandles := ed.ShapeHandles2D()
	if len(polyHandles) != 8 {
		t.Fatalf("polygon2d ShapeHandles2D = %d, want 8", len(polyHandles))
	}

	// Insert a vertex on polygon2d edge 0, then remove vertex 1.
	if err := ed.AddPolygonVertex("terrain", sceneformat.Polygon2DComponentName, "points", 0, sceneformat.Point{X: 40, Y: -15}); err != nil {
		t.Fatalf("AddPolygonVertex: %v", err)
	}
	polyObj, _, _ := ed.FindObject("terrain")
	pPts := polyObj.Components[sceneformat.Polygon2DComponentName].(map[string]any)["points"].([][2]float64)
	if len(pPts) != 5 || pPts[1] != ([2]float64{40, -15}) {
		t.Fatalf("after AddPolygonVertex points = %v", pPts)
	}
	if err := ed.RemovePolygonVertex("terrain", sceneformat.Polygon2DComponentName, "points", 1); err != nil {
		t.Fatalf("RemovePolygonVertex: %v", err)
	}
	pPts = polyObj.Components[sceneformat.Polygon2DComponentName].(map[string]any)["points"].([][2]float64)
	if len(pPts) != 4 {
		t.Fatalf("after RemovePolygonVertex len = %d, want 4", len(pPts))
	}

	// Viewport click inside polygon2d selects it.
	ed.SelectedID = ""
	ed.HandleCanvasPress(220, 70)
	if ed.SelectedID != "terrain" {
		t.Fatalf("HandleCanvasPress inside polygon2d selected %q, want %q", ed.SelectedID, "terrain")
	}
}
