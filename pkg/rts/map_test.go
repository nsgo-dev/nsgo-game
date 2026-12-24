package rts_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fog"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/rts"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func buildFullSampleMap() *rts.Map {
	m := rts.NewMap(8, 6, 16)
	m.Name = "Twin Plateaus"
	m.Origin = math2d.V2(-64, -48)
	// Row 2 has a cliff wall with vision blockers and a 2-cell ramp in columns 3..4.
	for col := range 8 {
		if col == 3 || col == 4 {
			m.SetCell(col, 2, rts.CellWalkable|rts.CellRamp, 1)
		} else {
			m.SetCell(col, 2, rts.CellCliff|rts.CellVisionBlocker, 1)
		}
	}
	// Rows 3..5 form an elevated plateau at cliff level 1, with two impassable water cells at the bottom-right.
	for row := 3; row < 6; row++ {
		for col := range 8 {
			m.SetCliffLevel(col, row, 1)
		}
	}
	m.SetFlags(6, 5, 0)
	m.SetFlags(7, 5, 0)
	m.StartLocations = []rts.StartLocation{
		{Name: "north_base", Team: 1, X: -40, Y: -40},
		{Name: "south_base", Team: 2, X: 40, Y: 24},
	}
	m.Resources = []rts.ResourceSite{
		{Name: "north_gold", Kind: "gold", Amount: 1500, X: -24, Y: -40},
		{Name: "south_gas", Kind: "vespene", Amount: 750, X: 24, Y: 24},
	}
	return m
}

func TestMapEncodeParseByteForByteRoundTrip(t *testing.T) {
	orig := buildFullSampleMap()
	enc1, err := orig.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := rts.ParseMap(enc1)
	if err != nil {
		t.Fatalf("ParseMap: %v", err)
	}
	enc2, err := parsed.Encode()
	if err != nil {
		t.Fatalf("second Encode: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// Verify every field survived intact.
	if parsed.Version != rts.MapVersion || parsed.Name != orig.Name ||
		parsed.Width != orig.Width || parsed.Height != orig.Height ||
		parsed.CellSize != orig.CellSize || parsed.Origin != orig.Origin {
		t.Fatalf("header mismatch: got %+v", parsed)
	}
	for row := range orig.Height {
		for col := range orig.Width {
			if parsed.Flags(col, row) != orig.Flags(col, row) {
				t.Fatalf("flags(%d,%d) = %v, want %v", col, row, parsed.Flags(col, row), orig.Flags(col, row))
			}
			if parsed.CliffLevel(col, row) != orig.CliffLevel(col, row) {
				t.Fatalf("cliff(%d,%d) = %d, want %d", col, row, parsed.CliffLevel(col, row), orig.CliffLevel(col, row))
			}
		}
	}
	if s, ok := parsed.StartLocation("south_base"); !ok || s.Team != 2 || s.Pos() != math2d.V2(40, 24) {
		t.Fatalf("StartLocation(south_base) = %+v, %v", s, ok)
	}
	if r, ok := parsed.Resource("south_gas"); !ok || r.Kind != "vespene" || r.Amount != 750 || r.Pos() != math2d.V2(24, 24) {
		t.Fatalf("Resource(south_gas) = %+v, %v", r, ok)
	}

	// Verify LoadMap and LoadMapFS produce identical bytes.
	tmp := filepath.Join(t.TempDir(), "twin.map.yaml")
	if err := os.WriteFile(tmp, enc1, 0o644); err != nil {
		t.Fatal(err)
	}
	fromFile, err := rts.LoadMap(tmp)
	if err != nil {
		t.Fatalf("LoadMap: %v", err)
	}
	if enc3, err := fromFile.Encode(); err != nil || !bytes.Equal(enc1, enc3) {
		t.Fatalf("LoadMap round-trip mismatch: err=%v", err)
	}
	fsys := fstest.MapFS{"maps/twin.map.yaml": &fstest.MapFile{Data: enc1}}
	fromFS, err := rts.LoadMapFS(fsys, "maps/twin.map.yaml")
	if err != nil {
		t.Fatalf("LoadMapFS: %v", err)
	}
	if enc4, err := fromFS.Encode(); err != nil || !bytes.Equal(enc1, enc4) {
		t.Fatalf("LoadMapFS round-trip mismatch: err=%v", err)
	}
}

func TestMapAccessorsCoordinatesAndClone(t *testing.T) {
	m := rts.NewMap(4, 3, 10)
	m.Origin = math2d.V2(100, 200)
	m.SetCell(1, 2, rts.CellWalkable|rts.CellVisionBlocker, -2)
	m.SetCliff(2, 1, true) // cliff overrides walkable and buildable even though they were set by NewMap

	if m.Walkable(2, 1) || m.Buildable(2, 1) || !m.IsCliff(2, 1) {
		t.Fatalf("cliff cell should block walking and building: flags=%v", m.Flags(2, 1))
	}
	if !m.Walkable(1, 2) || m.Buildable(1, 2) || !m.BlocksVision(1, 2) || m.CliffLevel(1, 2) != -2 {
		t.Fatalf("cell (1,2) mismatch: flags=%v cliff=%d", m.Flags(1, 2), m.CliffLevel(1, 2))
	}
	if m.InBounds(-1, 0) || m.InBounds(4, 0) || m.Walkable(-1, 0) || m.BlocksVision(4, 0) || m.CliffLevel(4, 0) != 0 {
		t.Fatal("out-of-bounds queries returned unexpected values")
	}

	bounds := m.WorldBounds()
	if bounds != (math2d.Rect{X: 100, Y: 200, W: 40, H: 30}) {
		t.Fatalf("WorldBounds = %+v", bounds)
	}
	center := m.CellCenter(pathfind.Cell{Col: 1, Row: 2})
	if center != math2d.V2(115, 225) {
		t.Fatalf("CellCenter(1,2) = %v, want (115, 225)", center)
	}
	if cell, ok := m.CellAt(center); !ok || cell != (pathfind.Cell{Col: 1, Row: 2}) {
		t.Fatalf("CellAt = %v, %v", cell, ok)
	}
	if _, ok := m.CellAt(math2d.V2(140, 200)); ok {
		t.Fatal("CellAt on upper exclusive boundary reported in bounds")
	}

	cp := m.Clone()
	cp.SetWalkable(0, 0, false)
	cp.SetCliffLevel(0, 0, 5)
	if !m.Walkable(0, 0) || m.CliffLevel(0, 0) != 0 {
		t.Fatal("Clone mutation leaked into original map")
	}
}

func TestMapFlowFieldMatchesBoolGridOnUnwalkableAndCliffCells(t *testing.T) {
	const cols, rows = 14, 10
	m := rts.NewMap(cols, rows, 16)
	bg := pathfind.NewBoolGrid(cols, rows)

	// Mark unwalkable obstacle cells and cliff cells identically on both grids.
	for r := 1; r < 8; r++ {
		m.SetWalkable(4, r, false)
		bg.SetWalkable(4, r, false)
	}
	for r := 2; r < 9; r++ {
		m.SetCliff(9, r, true)
		bg.SetWalkable(9, r, false)
	}
	// Mark a single-cell island with neither walkable nor cliff.
	m.SetFlags(6, 5, rts.CellVisionBlocker)
	bg.SetWalkable(6, 5, false)

	goal := pathfind.Cell{Col: 12, Row: 5}
	for _, diag := range []bool{false, true} {
		mf := rts.NewFlowField(m.Origin, m.CellSize)
		mf.Diagonal = diag
		bf := rts.NewFlowField(m.Origin, m.CellSize)
		bf.Diagonal = diag

		if !mf.Build(m.Grid(), goal) {
			t.Fatalf("diag=%v: Map.Grid FlowField.Build failed", diag)
		}
		if !bf.Build(bg, goal) {
			t.Fatalf("diag=%v: BoolGrid FlowField.Build failed", diag)
		}

		for r := range rows {
			for c := range cols {
				mc, bc := mf.Cost(c, r), bf.Cost(c, r)
				if math.IsInf(float64(mc), 1) != math.IsInf(float64(bc), 1) || (!math.IsInf(float64(mc), 1) && !near(mc, bc)) {
					t.Fatalf("diag=%v cell (%d,%d) cost = %v, want BoolGrid %v", diag, c, r, mc, bc)
				}
				md, bd := mf.Direction(c, r), bf.Direction(c, r)
				if !near(md.X, bd.X) || !near(md.Y, bd.Y) {
					t.Fatalf("diag=%v cell (%d,%d) dir = %v, want BoolGrid %v", diag, c, r, md, bd)
				}
			}
		}
	}
}

func TestMapCliffLevelsRouteThroughRampAndMatchAStar(t *testing.T) {
	// 10x7 map: left half (cols 0..4) is cliff level 0, right half (cols 5..9) is cliff level 1.
	// Every cell is CellWalkable (no CellCliff barrier), so ONLY cliff-level connectivity blocks
	// stepping directly from col 4 to col 5 — except via the single ramp at (5, 3).
	m := rts.NewMap(10, 7, 16)
	for r := range 7 {
		for c := 5; c < 10; c++ {
			m.SetCliffLevel(c, r, 1)
		}
	}
	// Without a ramp, the plateau is completely unreachable from lowland.
	goal := pathfind.Cell{Col: 8, Row: 3}
	ff := rts.NewFlowField(m.Origin, m.CellSize)
	if !ff.Build(m.Grid(), goal) {
		t.Fatal("Build failed")
	}
	if ff.Reachable(1, 3) {
		t.Fatal("lowland should not reach plateau without a ramp")
	}

	// Add a ramp at (5, 3) bridging level 0 (4, 3) and level 1 (5, 3).
	m.SetRamp(5, 3, true)
	if !ff.Build(m.Grid(), goal) {
		t.Fatal("Build after ramp failed")
	}
	if !ff.Reachable(1, 0) {
		t.Fatal("lowland should reach plateau via ramp")
	}

	// Verify FlowField costs match pathfind.AStar at every single cell.
	astar := pathfind.NewAStar()
	astar.Diagonal = true
	for r := range 7 {
		for c := range 10 {
			_, aCost, ok := astar.Find(m.Grid(), pathfind.Cell{Col: c, Row: r}, goal)
			fCost := ff.Cost(c, r)
			if !ok {
				if fCost != rts.Unreachable {
					t.Fatalf("(%d,%d) FlowField=%v, AStar unreachable", c, r, fCost)
				}
				continue
			}
			if !near(fCost, float32(aCost)) {
				t.Fatalf("(%d,%d) FlowField=%v, AStar=%v", c, r, fCost, aCost)
			}
		}
	}

	// Verify a unit at (4, 0) cannot step directly east into (5, 0) (different cliff level, no ramp);
	// its flow direction must point south toward the ramp at (5, 3).
	if d := ff.Direction(4, 0); !(d.Y > 0) {
		t.Fatalf("direction at (4,0) = %v, want south toward ramp", d)
	}

	// Verify SectorFlowField over the same grid agrees on reachability and cost.
	sf := rts.NewSectorFlowField(m.Origin, m.CellSize)
	sectors := []pathfind.ClusterID{{Col: 0, Row: 0}, {Col: 1, Row: 0}, {Col: 0, Row: 1}, {Col: 1, Row: 1}}
	if !sf.BuildSectors(m.Grid(), 5, sectors, goal) {
		t.Fatal("SectorFlowField.BuildSectors failed")
	}
	if !near(sf.Cost(1, 0), ff.Cost(1, 0)) {
		t.Fatalf("SectorFlowField cost(1,0)=%v, FlowField=%v", sf.Cost(1, 0), ff.Cost(1, 0))
	}

	// Verify Crowd steers a unit from lowland (1, 0) through the ramp to plateau (8, 3).
	crowd := rts.NewCrowd(m.Grid(), rts.CrowdOptions{Origin: m.Origin, CellSize: m.CellSize})
	uid := crowd.Add(rts.UnitSpec{Pos: m.CellCenter(pathfind.Cell{Col: 1, Row: 0}), Radius: 4, MaxSpeed: 64})
	if n := crowd.Move([]rts.UnitID{uid}, rts.MoveOrder{Target: m.CellCenter(goal)}); n != 1 {
		t.Fatalf("Crowd.Move ordered %d, want 1", n)
	}
	for range 300 {
		crowd.Step(time.Second / 30)
	}
	u, _ := crowd.Unit(uid)
	if u.State != rts.Arrived {
		t.Fatalf("unit state=%v pos=%v, want Arrived near %v", u.State, u.Pos, m.CellCenter(goal))
	}
}

func TestMapFogVisionBlockers(t *testing.T) {
	m := rts.NewMap(7, 5, 16)
	m.Origin = math2d.V2(32, 64)
	for r := range 5 {
		m.SetVisionBlocker(3, r, true)
	}
	f := m.Fog()
	if f == nil {
		t.Fatal("Fog returned nil")
	}
	if f.Width() != 7 || f.Height() != 5 || f.TileWidth != 16 || f.TileHeight != 16 {
		t.Fatalf("Fog dimensions = %dx%d tile %vx%v", f.Width(), f.Height(), f.TileWidth, f.TileHeight)
	}
	if f.Origin != m.Origin.Point() {
		t.Fatalf("Fog origin = %v, want %v", f.Origin, m.Origin.Point())
	}
	f.AddSource(fog.Source{Team: 1, Col: 1, Row: 2, Radius: 5})
	f.Update()
	if !f.Visible(1, 2, 2) || !f.Visible(1, 3, 2) {
		t.Fatal("source should see up to and including the vision blocker")
	}
	if f.Visible(1, 5, 2) {
		t.Fatal("cell behind vision blocker wall should not be visible")
	}
}

func TestMapBuildingPlacementAndTerrain(t *testing.T) {
	m := rts.NewMap(6, 6, 16)
	m.SetBuildable(2, 2, false)
	for c := 4; c < 6; c++ {
		for r := range 6 {
			m.SetCliffLevel(c, r, 1)
		}
	}

	if !m.CanBuildRect(0, 0, 2, 2) {
		t.Fatal("expected (0,0) 2x2 to be buildable")
	}
	if m.CanBuildRect(1, 1, 2, 2) {
		t.Fatal("expected (1,1) 2x2 overlapping unbuildable (2,2) to be refused")
	}
	if m.CanBuildRect(3, 0, 2, 2) {
		t.Fatal("expected (3,0) 2x2 straddling cliff levels 0 and 1 to be refused")
	}
	if !m.CanBuildRect(4, 0, 2, 2) {
		t.Fatal("expected (4,0) 2x2 uniformly on cliff level 1 to be buildable")
	}

	bg := m.BuildableGrid()
	if !bg.Walkable(0, 0) || bg.Walkable(2, 2) {
		t.Fatalf("BuildableGrid mismatch: (0,0)=%v (2,2)=%v", bg.Walkable(0, 0), bg.Walkable(2, 2))
	}

	// Test pkg/placement.Grid integration via Map.PlacementTerrain().
	doc, err := placement.Parse([]byte("version: 1\nlattice: square\nfootprints:\n  - name: barracks\n    mask:\n      - xx\n      - xx\n    requires: [buildable, cliff:0]\n"))
	if err != nil {
		t.Fatalf("placement.Parse: %v", err)
	}
	pg, err := placement.NewGrid[string](doc, m.PlacementTerrain())
	if err != nil {
		t.Fatalf("placement.NewGrid: %v", err)
	}
	if res := pg.CanPlace("barracks", placement.Cell{X: 0, Y: 0}, 0); !res.OK() {
		t.Fatalf("expected barracks at (0,0) to succeed, got %v", res.Problems)
	}
	if res := pg.CanPlace("barracks", placement.Cell{X: 1, Y: 1}, 0); res.OK() {
		t.Fatal("expected barracks overlapping unbuildable (2,2) to fail")
	}
	if res := pg.CanPlace("barracks", placement.Cell{X: 4, Y: 0}, 0); res.OK() {
		t.Fatal("expected barracks on cliff:1 to fail requires cliff:0")
	}
}

func TestTilemapGridAdapter(t *testing.T) {
	tm := tilemap.New(6, 4, 16, 16)
	tm.Layers = append(tm.Layers, tilemap.TileLayer{
		Name:   "ground",
		Width:  6,
		Height: 4,
		Data:   make([]uint32, 6*4),
	})
	for i := range tm.Layers[0].Data {
		tm.Layers[0].Data[i] = 1
	}
	tm.SetFlags(2, tilemap.TileSolid)
	// Put solid wall down column 3 except row 3.
	for r := range 3 {
		tm.Layers[0].Data[r*6+3] = 2
	}

	g := rts.NewTilemapGrid(tm, 0)
	cols, rows := g.GridSize()
	if cols != 6 || rows != 4 {
		t.Fatalf("GridSize = %dx%d, want 6x4", cols, rows)
	}
	if g.Walkable(3, 1) || !g.Walkable(3, 3) || g.Walkable(-1, 0) {
		t.Fatal("TilemapGrid.Walkable mismatch")
	}

	ff := rts.NewFlowField(math2d.Vec2{}, 16)
	if !ff.Build(g, pathfind.Cell{Col: 5, Row: 0}) {
		t.Fatal("FlowField.Build over TilemapGrid failed")
	}
	if ff.Reachable(3, 1) || !ff.Reachable(0, 0) {
		t.Fatal("FlowField reachability over TilemapGrid mismatch")
	}

	// Dynamic cell flag override blocks the last gap at (3, 3).
	tm.SetCellFlags(3, 3, tilemap.TileSolid)
	ff.Build(g, pathfind.Cell{Col: 5, Row: 0})
	if ff.Reachable(0, 0) {
		t.Fatal("closing gap via SetCellFlags should isolate (0,0)")
	}
}

func TestMapValidationErrorsCarryFieldPaths(t *testing.T) {
	m := rts.NewMap(4, 4, 16)
	m.StartLocations = []rts.StartLocation{{Name: "", X: 8, Y: 8}}
	err := m.Validate()
	le, ok := loaderr.As(err)
	if !ok || le.Field != "startLocations[0].name" || le.Fix == "" {
		t.Fatalf("Validate error = %v, want *loaderr.Error for startLocations[0].name", err)
	}

	// Non-finite origin rejected.
	m2 := rts.NewMap(4, 4, 16)
	m2.Origin.X = float32(math.NaN())
	err = m2.Validate()
	if le, ok := loaderr.As(err); !ok || le.Field != "origin[0]" {
		t.Fatalf("Validate NaN origin = %v, want origin[0]", err)
	}
}

func TestMapSampleDoesNotPullAcrossCliffSeam(t *testing.T) {
	// 10x7 map: cols 0..4 are cliff level 0, cols 5..9 are cliff level 1, single ramp at (5, 6).
	m := rts.NewMap(10, 7, 16)
	for r := range 7 {
		for c := 5; c < 10; c++ {
			m.SetCliffLevel(c, r, 1)
		}
	}
	m.SetRamp(5, 6, true)
	goal := pathfind.Cell{Col: 8, Row: 0}

	// Sample right beside the sheer cliff seam at (4, 0) (X = 5*16 - 0.5, Y = 8).
	// On the other side of the seam, (5, 0) points east (+X) toward (8, 0), whereas (4, 0) points south (+Y) toward the ramp.
	// Bilinear blending must NOT pull east across the sheer cliff seam.
	probe := math2d.V2(5*16-0.5, 8)

	ff := rts.NewFlowField(m.Origin, m.CellSize)
	if !ff.Build(m.Grid(), goal) {
		t.Fatal("FlowField.Build failed")
	}
	if dir, ok := ff.Sample(probe); !ok || !(dir.X <= 1e-6) || !(dir.Y > 0) {
		t.Fatalf("FlowField.Sample beside cliff seam = (%v, %v), want dir.X <= 0 and dir.Y > 0", dir, ok)
	}

	sf := rts.NewSectorFlowField(m.Origin, m.CellSize)
	sectors := []pathfind.ClusterID{{Col: 0, Row: 0}, {Col: 1, Row: 0}, {Col: 0, Row: 1}, {Col: 1, Row: 1}}
	if !sf.BuildSectors(m.Grid(), 5, sectors, goal) {
		t.Fatal("SectorFlowField.BuildSectors failed")
	}
	if dir, ok := sf.Sample(probe); !ok || !(dir.X <= 1e-6) || !(dir.Y > 0) {
		t.Fatalf("SectorFlowField.Sample beside cliff seam = (%v, %v), want dir.X <= 0 and dir.Y > 0", dir, ok)
	}
}

func TestCrowdNeverCrossesSheerCliffSeam(t *testing.T) {
	// 10x7 map: cols 0..4 level 0, cols 5..9 level 1, single ramp at (5, 6).
	// Units start right against the sheer cliff at col 4, rows 0..2 and move to (8, 0).
	m := rts.NewMap(10, 7, 16)
	for r := range 7 {
		for c := 5; c < 10; c++ {
			m.SetCliffLevel(c, r, 1)
		}
	}
	m.SetRamp(5, 6, true)
	goal := m.CellCenter(pathfind.Cell{Col: 8, Row: 0})

	for _, mode := range []rts.AvoidanceMode{rts.AvoidancePush, rts.AvoidanceORCA} {
		for _, count := range []int{1, 4} {
			t.Run(mode.String(), func(t *testing.T) {
				crowd := rts.NewCrowd(m.Grid(), rts.CrowdOptions{
					Origin:    m.Origin,
					CellSize:  m.CellSize,
					Avoidance: mode,
				})
				ids := make([]rts.UnitID, 0, count)
				prevCells := make(map[rts.UnitID]pathfind.Cell, count)
				for i := range count {
					startCell := pathfind.Cell{Col: 4, Row: i % 3}
					// Place close to the cliff edge (east side of col 4) to stress seam enforcement.
					pos := math2d.V2(float32(5*16-4.5), m.CellCenter(startCell).Y)
					if i == 3 {
						startCell = pathfind.Cell{Col: 3, Row: 0}
						pos = m.CellCenter(startCell)
					}
					id := crowd.Add(rts.UnitSpec{Pos: pos, Radius: 4, MaxSpeed: 80})
					ids = append(ids, id)
					c, ok := m.CellAt(pos)
					if !ok {
						t.Fatalf("start pos %v out of bounds", pos)
					}
					prevCells[id] = c
				}
				if n := crowd.Move(ids, rts.MoveOrder{Target: goal}); n != count {
					t.Fatalf("Move ordered %d, want %d", n, count)
				}
				for step := range 450 {
					crowd.Step(time.Second / 30)
					for _, id := range ids {
						u, _ := crowd.Unit(id)
						cur, ok := m.CellAt(u.Pos)
						if !ok {
							t.Fatalf("step %d unit %d left map at %v", step, id, u.Pos)
						}
						prev := prevCells[id]
						if cur != prev && !m.CanStep(prev.Col, prev.Row, cur.Col, cur.Row) {
							t.Fatalf("step %d unit %d illegally crossed cliff seam %v -> %v (pos=%v)", step, id, prev, cur, u.Pos)
						}
						prevCells[id] = cur
					}
				}
				for _, id := range ids {
					u, _ := crowd.Unit(id)
					if u.State != rts.Arrived {
						t.Fatalf("mode=%v count=%d unit %d state=%v pos=%v, want Arrived near %v", mode, count, id, u.State, u.Pos, goal)
					}
				}
			})
		}
	}
}

// asymmetricTestGrid is a one-way ledge + directional cost EdgeCostGrid:
// cols 0..3 are a high ledge (moving east 3->4 drops down at cost 1; moving west 4->3 is forbidden).
// Moving south costs 1; moving north costs 3.
type asymmetricTestGrid struct {
	cols, rows int
}

func (g asymmetricTestGrid) GridSize() (int, int) { return g.cols, g.rows }
func (g asymmetricTestGrid) Walkable(col, row int) bool {
	return col >= 0 && col < g.cols && row >= 0 && row < g.rows
}
func (g asymmetricTestGrid) EdgeCost(fromCol, fromRow, toCol, toRow int) float64 {
	if !g.Walkable(fromCol, fromRow) || !g.Walkable(toCol, toRow) {
		return -1
	}
	// One-way ledge between col 3 (high) and col 4 (low): cannot climb west from col >= 4 to col <= 3.
	if fromCol >= 4 && toCol <= 3 {
		return -1
	}
	if toRow < fromRow {
		return 3 // uphill north
	}
	return 1
}

func TestAsymmetricEdgeCostGridFlowFieldAndCrowd(t *testing.T) {
	g := asymmetricTestGrid{cols: 8, rows: 5}
	goal := pathfind.Cell{Col: 6, Row: 1}

	ff := rts.NewFlowField(math2d.Vec2{}, 16)
	ff.Diagonal = false
	if !ff.Build(g, goal) {
		t.Fatal("FlowField.Build failed")
	}

	sf := rts.NewSectorFlowField(math2d.Vec2{}, 16)
	sf.Diagonal = false
	sectors := []pathfind.ClusterID{{Col: 0, Row: 0}, {Col: 1, Row: 0}, {Col: 0, Row: 1}, {Col: 1, Row: 1}}
	if !sf.BuildSectors(g, 4, sectors, goal) {
		t.Fatal("SectorFlowField.BuildSectors failed")
	}

	astar := pathfind.NewAStar()
	astar.Diagonal = false
	for r := range g.rows {
		for c := range g.cols {
			_, aCost, ok := astar.Find(g, pathfind.Cell{Col: c, Row: r}, goal)
			fc := ff.Cost(c, r)
			sc := sf.Cost(c, r)
			if !ok {
				if fc != rts.Unreachable || sc != rts.Unreachable {
					t.Fatalf("(%d,%d) ff=%v sf=%v, want Unreachable", c, r, fc, sc)
				}
				continue
			}
			if !near(fc, float32(aCost)) || !near(sc, float32(aCost)) {
				t.Fatalf("(%d,%d) ff=%v sf=%v, A*=%v", c, r, fc, sc, aCost)
			}
		}
	}

	// Goal on upper ledge (col 1): lower cells (col >= 4) must be unreachable.
	upperGoal := pathfind.Cell{Col: 1, Row: 2}
	if !ff.Build(g, upperGoal) {
		t.Fatal("FlowField.Build upper goal failed")
	}
	if ff.Reachable(5, 2) {
		t.Fatal("lower ground should not reach one-way upper ledge")
	}

	// Crowd unit on lower ground (col 6) ordered to unreachable upper ledge (col 1):
	// nearestToUnits must pick a forward-reachable cell on the lower side (col >= 4), NOT a cell on the upper ledge.
	crowd := rts.NewCrowd(g, rts.CrowdOptions{CellSize: 16})
	uid := crowd.Add(rts.UnitSpec{Pos: math2d.V2(6*16+8, 2*16+8), Radius: 4, MaxSpeed: 64})
	if n := crowd.Move([]rts.UnitID{uid}, rts.MoveOrder{Target: math2d.V2(1*16+8, 2*16+8)}); n != 1 {
		t.Fatalf("Move ordered %d, want 1", n)
	}
	u, _ := crowd.Unit(uid)
	targetCol := int(math.Floor(float64(u.Target.X / 16)))
	if targetCol < 4 {
		t.Fatalf("fallback target cell col = %d (pos=%v), want >= 4 (forward-reachable)", targetCol, u.Target)
	}
}

func TestMapCellAtJustBelowOrigin(t *testing.T) {
	m := rts.NewMap(4, 4, 16)
	m.Origin = math2d.V2(100, 200)
	c, ok := m.CellAt(math2d.V2(99.9, 200))
	if ok || c.Col != -1 {
		t.Fatalf("CellAt(99.9, 200) = (%v, %v), want Col=-1, ok=false", c, ok)
	}
	c, ok = m.CellAt(math2d.V2(100, 199.9))
	if ok || c.Row != -1 {
		t.Fatalf("CellAt(100, 199.9) = (%v, %v), want Row=-1, ok=false", c, ok)
	}
}

func TestMapNegativeZeroRoundTripAndEdgeCases(t *testing.T) {
	negZero := float32(math.Copysign(0, -1))
	m := rts.NewMap(2, 2, 16)
	m.Origin = math2d.V2(negZero, negZero)
	m.StartLocations = []rts.StartLocation{{Name: "s", X: negZero, Y: negZero}}
	m.Resources = []rts.ResourceSite{{Name: "r", Kind: "gold", Amount: 0, X: negZero, Y: negZero}}

	enc1, err := m.Encode()
	if err != nil {
		t.Fatalf("Encode with -0.0: %v", err)
	}
	if bytes.Contains(enc1, []byte("-0")) {
		t.Fatalf("encoded YAML retained negative zero:\n%s", enc1)
	}
	parsed, err := rts.ParseMap(enc1)
	if err != nil {
		t.Fatalf("ParseMap: %v", err)
	}
	enc2, err := parsed.Encode()
	if err != nil || !bytes.Equal(enc1, enc2) {
		t.Fatalf("-0.0 round-trip mismatch: err=%v", err)
	}

	// CanBuildRect edge cases: zero, negative, and out-of-bounds.
	if m.CanBuildRect(0, 0, 0, 1) || m.CanBuildRect(0, 0, 1, -1) || m.CanBuildRect(-1, 0, 1, 1) || m.CanBuildRect(1, 1, 2, 1) {
		t.Fatal("CanBuildRect accepted invalid dimensions or out-of-bounds rect")
	}

	// Nil and overflow-sized struct-literal *Map must never panic or OOM.
	for _, bad := range []*rts.Map{
		nil,
		{Width: 1 << 30, Height: 1 << 30, CellSize: 16},
		{Width: 100000, Height: 100000, CellSize: 16},
		{Width: -5, Height: 5, CellSize: 16},
	} {
		if bad.InBounds(0, 0) || bad.Walkable(0, 0) || bad.Buildable(0, 0) || bad.BlocksVision(0, 0) || bad.Flags(0, 0) != 0 || bad.CliffLevel(0, 0) != 0 {
			t.Fatalf("bad map %+v reported in-bounds/non-zero cell", bad)
		}
		bad.SetWalkable(0, 0, false)
		bad.SetCliffLevel(0, 0, 1)
		if _, ok := bad.CellAt(math2d.V2(8, 8)); ok {
			t.Fatalf("bad map %+v CellAt reported in bounds", bad)
		}
		if wb := bad.WorldBounds(); wb != (math2d.Rect{}) {
			t.Fatalf("bad map %+v WorldBounds = %+v, want zero", bad, wb)
		}
		if cols, rows := bad.Grid().GridSize(); cols != 0 || rows != 0 {
			t.Fatalf("bad map %+v GridSize = %dx%d, want 0x0", bad, cols, rows)
		}
		if bad.Fog() != nil {
			t.Fatalf("bad map %+v Fog() != nil", bad)
		}
		if cols, rows := bad.BuildableGrid().GridSize(); cols != 0 || rows != 0 {
			t.Fatalf("bad map %+v BuildableGrid size = %dx%d, want 0x0", bad, cols, rows)
		}
		if bad.PlacementTerrain().Contains(placement.Cell{X: 0, Y: 0}) {
			t.Fatalf("bad map %+v PlacementTerrain.Contains(0,0) = true", bad)
		}
	}
}
