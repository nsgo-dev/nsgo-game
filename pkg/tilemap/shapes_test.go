package tilemap_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// shapesMap is a Tiled map whose tileset draws every kind of collision object on its tiles.
const shapesMap = `{
	"orientation": "orthogonal", "width": 2, "height": 1, "tilewidth": 16, "tileheight": 16,
	"layers": [{"type": "tilelayer", "name": "ground", "width": 2, "height": 1, "data": [1, 2]}],
	"tilesets": [{
		"firstgid": 1, "name": "terrain", "tilewidth": 16, "tileheight": 16, "columns": 2, "tilecount": 2,
		"tiles": [
			{"id": 0, "objectgroup": {"type": "objectgroup", "objects": [
				{"id": 1, "name": "floor", "type": "ground", "x": 0, "y": 8, "width": 16, "height": 8,
				 "properties": [{"name": "friction", "type": "float", "value": 0.5}]},
				{"id": 2, "x": 4, "y": 4, "point": true},
				{"id": 3, "x": 0, "y": 0, "width": 0, "height": 0},
				{"id": 4, "class": "ramp", "x": 0, "y": 16, "polygon": [{"x": 0, "y": 0}, {"x": 16, "y": -16}, {"x": 16, "y": 0}]},
				{"id": 5, "x": 0, "y": 0, "polyline": [{"x": 0, "y": 2}, {"x": 16, "y": 2}]},
				{"id": 6, "x": 8, "y": 0, "width": 8, "height": 4, "rotation": 90}
			]}},
			{"id": 1, "objectgroup": {"type": "objectgroup", "objects": [
				{"id": 1, "x": 0, "y": 0, "width": 16, "height": 8, "ellipse": true}
			]}}
		]
	}]
}`

func TestLoadTiledTileShapes(t *testing.T) {
	m, err := tilemap.LoadTiled([]byte(shapesMap), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatal(err)
	}
	shapes := m.Tilesets[0].Shapes[0]
	if len(shapes) != 4 {
		t.Fatalf("tile 0 has %d shapes, want 4 (the point and the empty rectangle are skipped): %+v", len(shapes), shapes)
	}
	rect := shapes[0]
	if rect.Shape != tilemap.ObjectRect || rect.Name != "floor" || rect.Type != "ground" || !rect.Closed() {
		t.Fatalf("rectangle = %+v", rect)
	}
	if f, _ := rect.Properties.Float("friction"); f != 0.5 {
		t.Fatalf("rectangle properties = %v", rect.Properties)
	}
	if want := []core.Point{pt(0, 8), pt(16, 8), pt(16, 16), pt(0, 16)}; !slices.Equal(rect.Points, want) {
		t.Fatalf("rectangle points = %v, want %v", rect.Points, want)
	}
	if poly := shapes[1]; poly.Shape != tilemap.ObjectPolygon || poly.Type != "ramp" || !slices.Equal(poly.Points, []core.Point{pt(0, 16), pt(16, 0), pt(16, 16)}) {
		t.Fatalf("polygon = %+v", poly)
	}
	if line := shapes[2]; line.Shape != tilemap.ObjectPolyline || line.Closed() || !slices.Equal(line.Points, []core.Point{pt(0, 2), pt(16, 2)}) {
		t.Fatalf("polyline = %+v", line)
	}
	// Rotated 90 degrees clockwise about its top-left corner at (8, 0), the 8x4 rectangle covers x 4..8, y 0..8.
	rot := shapes[3]
	want := []core.Point{pt(8, 0), pt(8, 8), pt(4, 8), pt(4, 0)}
	for i, p := range rot.Points {
		if !(math.Abs(float64(p.X-want[i].X)) <= 1e-5) || !(math.Abs(float64(p.Y-want[i].Y)) <= 1e-5) {
			t.Fatalf("rotated rectangle = %v, want %v", rot.Points, want)
		}
	}

	ellipse := m.Tilesets[0].Shapes[1]
	if len(ellipse) != 1 || ellipse[0].Shape != tilemap.ObjectEllipse || len(ellipse[0].Points) != tilemap.EllipseShapeSegments {
		t.Fatalf("ellipse = %+v", ellipse)
	}
	for _, p := range ellipse[0].Points {
		dx, dy := float64(p.X-8)/8, float64(p.Y-4)/4
		if !(math.Abs(dx*dx+dy*dy-1) <= 1e-5) {
			t.Fatalf("ellipse point %v is off the 16x8 ellipse", p)
		}
	}

	if got := m.TileShapes(1); len(got) != 4 || &got[0] != &shapes[0] {
		t.Fatal("TileShapes of an unflipped tile is not the tileset's slice")
	}
	if got := m.TileShapes(0); got != nil {
		t.Fatalf("TileShapes(0) = %v", got)
	}
	flipped := m.TileShapes(1 | tilemap.FlipVertical)
	if want := []core.Point{pt(0, 8), pt(16, 8), pt(16, 0), pt(0, 0)}; !slices.Equal(flipped[0].Points, want) {
		t.Fatalf("vertically flipped rectangle = %v, want %v", flipped[0].Points, want)
	}
	if !slices.Equal(shapes[0].Points, []core.Point{pt(0, 8), pt(16, 8), pt(16, 16), pt(0, 16)}) {
		t.Fatal("flipping changed the tileset's shape")
	}
	if w, h := m.TileBox(1); w != 16 || h != 16 {
		t.Fatalf("TileBox = %v, %v", w, h)
	}
}

// shapesTMX is shapesMap written as Tiled XML.
const shapesTMX = `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="2" height="1" tilewidth="16" tileheight="16">
 <tileset firstgid="1" name="terrain" tilewidth="16" tileheight="16" tilecount="2" columns="2">
  <tile id="0">
   <objectgroup draworder="index">
    <object id="1" name="floor" type="ground" x="0" y="8" width="16" height="8">
     <properties><property name="friction" type="float" value="0.5"/></properties>
    </object>
    <object id="2" x="4" y="4"><point/></object>
    <object id="3" x="0" y="0"/>
    <object id="4" class="ramp" x="0" y="16"><polygon points="0,0 16,-16 16,0"/></object>
    <object id="5" x="0" y="0"><polyline points="0,2 16,2"/></object>
    <object id="6" x="8" y="0" width="8" height="4" rotation="90"/>
   </objectgroup>
  </tile>
  <tile id="1">
   <objectgroup draworder="index">
    <object id="1" x="0" y="0" width="16" height="8"><ellipse/></object>
   </objectgroup>
  </tile>
 </tileset>
 <layer id="1" name="ground" width="2" height="1"><data encoding="csv">1,2</data></layer>
</map>`

func TestLoadTiledTMXTileShapesMatchJSON(t *testing.T) {
	want, err := tilemap.LoadTiled([]byte(shapesMap), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := tilemap.LoadTiled([]byte(shapesTMX), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Tilesets[0].Shapes, want.Tilesets[0].Shapes) {
		t.Fatalf("TMX shapes = %+v, want the TMJ map's %+v", got.Tilesets[0].Shapes, want.Tilesets[0].Shapes)
	}
}

func TestTileShapeFlippedMatchesDrawing(t *testing.T) {
	s := tilemap.TileShape{Shape: tilemap.ObjectPolygon, Points: []core.Point{pt(0, 0), pt(16, 0), pt(0, 8)}}
	if got := s.Flipped(0, 16, 16); &got.Points[0] != &s.Points[0] {
		t.Fatal("Flipped without flip bits copied the points")
	}
	for _, tc := range []struct {
		flags uint32
		want  []core.Point
	}{
		{tilemap.FlipHorizontal, []core.Point{pt(16, 0), pt(0, 0), pt(16, 8)}},
		{tilemap.FlipVertical, []core.Point{pt(0, 16), pt(16, 16), pt(0, 8)}},
		{tilemap.FlipDiagonal, []core.Point{pt(0, 0), pt(0, 16), pt(8, 0)}},
		{tilemap.FlipDiagonal | tilemap.FlipHorizontal, []core.Point{pt(16, 0), pt(16, 16), pt(8, 0)}},
		{tilemap.FlipHorizontal | 7, []core.Point{pt(16, 0), pt(0, 0), pt(16, 8)}},
	} {
		if got := s.Flipped(tc.flags, 16, 16).Points; !slices.Equal(got, tc.want) {
			t.Errorf("Flipped(%#x) = %v, want %v", tc.flags, got, tc.want)
		}
	}
}

func TestFlagEditsAreTileChanges(t *testing.T) {
	m := tilemap.New(4, 3, 8, 8)
	m.Layers = append(m.Layers, tilemap.NewTileLayer("a", 4, 3, nil))
	type cell struct{ col, row int }
	changes := func(rev uint64) ([]cell, uint64, bool) {
		var got []cell
		cur, ok := m.TileChangesSince(rev, func(col, row int) { got = append(got, cell{col, row}) })
		return got, cur, ok
	}

	rev := m.TileRevision()
	m.SetCellFlags(3, 0, tilemap.TileSolid)
	m.SetCellFlags(3, 0, tilemap.TileSolid) // unchanged
	m.ClearCellFlags(3, 0)
	m.ClearCellFlags(3, 0) // nothing to clear
	got, cur, ok := changes(rev)
	if want := []cell{{3, 0}, {3, 0}}; !ok || !slices.Equal(got, want) {
		t.Fatalf("cell flag changes = %v (ok %v), want %v", got, ok, want)
	}

	m.SetFlags(6, tilemap.TileSolid)
	if _, _, ok := changes(cur); ok {
		t.Fatal("SetFlags did not ask for a full rebuild")
	}
	rev = m.TileRevision()
	m.SetFlags(6, tilemap.TileSolid) // unchanged
	m.SetFlags(0, tilemap.TileSolid) // no tile
	if m.TileRevision() != rev {
		t.Fatal("a SetFlags call that changes nothing moved the revision")
	}
	if m.Flags(6|tilemap.FlipHorizontal) != tilemap.TileSolid || m.Flags(0) != 0 || m.Flags(7) != 0 {
		t.Fatal("Flags")
	}
	m.SetCellFlags(1, 1, 0)
	if f, ok := m.CellFlags(1, 1); !ok || f != 0 {
		t.Fatal("CellFlags did not report an empty override")
	}
	if _, ok := m.CellFlags(0, 0); ok {
		t.Fatal("CellFlags reported an override that is not set")
	}
}

func pt(x, y float32) core.Point { return core.Point{X: core.Points(x), Y: core.Points(y)} }

func TestLoadTiledPreservesTileCollisionObjectGroupsAndRoundTripsSampleTMJ(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "sample.tmj"))
	if err != nil {
		t.Fatal(err)
	}
	loader := tilemap.TilesetLoader{
		LoadTileset: func(source string) ([]byte, error) {
			return os.ReadFile(filepath.Join("testdata", filepath.FromSlash(source)))
		},
	}
	m1, err := tilemap.LoadTiled(raw, loader)
	if err != nil {
		t.Fatalf("LoadTiled(sample.tmj): %v", err)
	}

	// Embedded tileset preserves per-tile collision object groups on tiles 0 and 5.
	g0, ok := m1.TileCollisionGroup(1)
	if !ok || len(g0.Objects) != 1 || g0.Objects[0].Name != "bounds" || g0.Objects[0].Width != 16 || g0.Objects[0].Height != 16 {
		t.Fatalf("tile 0 collision group = (%+v, %v)", g0, ok)
	}
	g5, ok := m1.TileCollisionGroup(6)
	if !ok || len(g5.Objects) != 1 || g5.Objects[0].Name != "slope" || g5.Objects[0].Shape != tilemap.ObjectPolygon || len(g5.Objects[0].Points) != 3 {
		t.Fatalf("tile 5 collision group = (%+v, %v)", g5, ok)
	}
	// External .tsj tileset preserves per-tile collision object group on tile 0 (GID 9).
	gProp, ok := m1.TileCollisionGroup(9)
	if !ok || len(gProp.Objects) != 1 || gProp.Objects[0].Name != "chest" || gProp.Objects[0].X != 2 || gProp.Objects[0].Width != 12 {
		t.Fatalf("external props tile 0 collision group = (%+v, %v)", gProp, ok)
	}

	// Round-trip through EncodeTiled -> LoadTiled -> EncodeTiled.
	enc1, err := tilemap.EncodeTiled(m1)
	if err != nil {
		t.Fatalf("EncodeTiled(m1): %v", err)
	}
	m2, err := tilemap.LoadTiled(enc1, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled(encoded): %v", err)
	}
	if !reflect.DeepEqual(m2.Tilesets[0].TileCollisions, m1.Tilesets[0].TileCollisions) {
		t.Fatalf("terrain TileCollisions changed on round-trip:\ngot:  %+v\nwant: %+v", m2.Tilesets[0].TileCollisions, m1.Tilesets[0].TileCollisions)
	}
	if !reflect.DeepEqual(m2.Tilesets[0].Shapes, m1.Tilesets[0].Shapes) {
		t.Fatalf("terrain Shapes changed on round-trip:\ngot:  %+v\nwant: %+v", m2.Tilesets[0].Shapes, m1.Tilesets[0].Shapes)
	}
	if !reflect.DeepEqual(m2.Tilesets[1].TileCollisions, m1.Tilesets[1].TileCollisions) {
		t.Fatalf("props TileCollisions changed on round-trip:\ngot:  %+v\nwant: %+v", m2.Tilesets[1].TileCollisions, m1.Tilesets[1].TileCollisions)
	}
	if !reflect.DeepEqual(m2.Tilesets[1].Shapes, m1.Tilesets[1].Shapes) {
		t.Fatalf("props Shapes changed on round-trip:\ngot:  %+v\nwant: %+v", m2.Tilesets[1].Shapes, m1.Tilesets[1].Shapes)
	}
	if !reflect.DeepEqual(m2.Objects, m1.Objects) {
		t.Fatalf("Objects changed on round-trip:\ngot:  %+v\nwant: %+v", m2.Objects, m1.Objects)
	}
	if m2.FlagsAt(0, 0) != tilemap.TileSolid || m2.FlagsAt(0, 2) != tilemap.TileOneWay || m2.FlagsAt(3, 2) != tilemap.TileFlags(4) {
		t.Fatalf("flags changed on round-trip: (0,0)=%v (0,2)=%v (3,2)=%v", m2.FlagsAt(0, 0), m2.FlagsAt(0, 2), m2.FlagsAt(3, 2))
	}

	enc2, err := tilemap.EncodeTiled(m2)
	if err != nil {
		t.Fatalf("EncodeTiled(m2): %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("EncodeTiled is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}

	// Programmatic Shapes (without TileCollisions) also survive EncodeTiled -> LoadTiled.
	progTS := tilemap.NewGridTileset(1, core.ImageSource{URI: "tiles.png"}, 16, 16, 2, 2)
	progTS.Shapes = map[uint32][]tilemap.TileShape{
		0: {{Shape: tilemap.ObjectPolygon, Name: "ramp", Points: []core.Point{pt(0, 16), pt(16, 0), pt(16, 16)}}},
		1: {{Shape: tilemap.ObjectRect, Name: "half", Points: []core.Point{pt(0, 8), pt(16, 8), pt(16, 16), pt(0, 16)}}},
	}
	prog := tilemap.New(2, 1, 16, 16, progTS)
	prog.Layers = append(prog.Layers, tilemap.NewTileLayer("g", 2, 1, []uint32{1, 2}))
	progRaw, err := tilemap.EncodeTiled(prog)
	if err != nil {
		t.Fatalf("EncodeTiled(prog): %v", err)
	}
	progBack, err := tilemap.LoadTiled(progRaw, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled(progRaw): %v", err)
	}
	if !reflect.DeepEqual(progBack.Tilesets[0].Shapes, prog.Tilesets[0].Shapes) {
		t.Fatalf("programmatic Shapes round-trip = %+v, want %+v", progBack.Tilesets[0].Shapes, prog.Tilesets[0].Shapes)
	}
}

func TestEncodeTiledClearsFlagsAndRejectsNonFiniteOrOverflow(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "sample.tmj"))
	if err != nil {
		t.Fatal(err)
	}
	loader := tilemap.TilesetLoader{
		LoadTileset: func(source string) ([]byte, error) {
			return os.ReadFile(filepath.Join("testdata", filepath.FromSlash(source)))
		},
	}
	m, err := tilemap.LoadTiled(raw, loader)
	if err != nil {
		t.Fatalf("LoadTiled(sample.tmj): %v", err)
	}
	// Clear TileSolid on GID 1 (row 0, col 0), clear TileOneWay on GID 2 (row 2, col 0),
	// and replace custom flag 4 with flag 16 on GID 10 (row 2, col 3).
	gidSolid := m.TileAt(0, 0, 0) & tilemap.TileIDMask
	gidOneWay := m.TileAt(0, 0, 2) & tilemap.TileIDMask
	gidCustom := m.TileAt(0, 3, 2) & tilemap.TileIDMask
	m.SetFlags(gidSolid, 0)
	m.SetFlags(gidOneWay, 0)
	m.SetFlags(gidCustom, tilemap.TileFlags(1<<4))

	enc, err := tilemap.EncodeTiled(m)
	if err != nil {
		t.Fatalf("EncodeTiled: %v", err)
	}
	m2, err := tilemap.LoadTiled(enc, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled(encoded): %v", err)
	}
	if got := m2.FlagsAt(0, 0); got != 0 {
		t.Fatalf("cleared solid tile flags = %v, want 0", got)
	}
	if got := m2.FlagsAt(0, 2); got != 0 {
		t.Fatalf("cleared one-way tile flags = %v, want 0", got)
	}
	if got := m2.FlagsAt(3, 2); got != tilemap.TileFlags(1<<4) {
		t.Fatalf("replaced custom tile flags = %v, want %v", got, tilemap.TileFlags(1<<4))
	}

	// Non-finite tile sizes and overflowing layer dimensions must be refused cleanly.
	nanMap := tilemap.New(1, 1, float32(math.NaN()), 16)
	if _, err := tilemap.EncodeTiled(nanMap); err == nil {
		t.Fatal("EncodeTiled(NaN TileWidth) succeeded, want error")
	}
	infMap := tilemap.New(1, 1, 16, float32(math.Inf(1)))
	if _, err := tilemap.EncodeTiled(infMap); err == nil {
		t.Fatal("EncodeTiled(+Inf TileHeight) succeeded, want error")
	}
	huge := tilemap.New(1<<20, 1<<20, 16, 16)
	huge.Layers = append(huge.Layers, tilemap.TileLayer{Name: "huge", Width: 1 << 20, Height: 1 << 20})
	if _, err := tilemap.EncodeTiled(huge); err == nil {
		t.Fatal("EncodeTiled(overflowing layer) succeeded, want error")
	}
}
