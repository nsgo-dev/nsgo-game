package main

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	VirtualWidth  = 960
	VirtualHeight = 600
	StepHz        = 60

	GridCols = 8
	GridRows = 8
	CellSize = 200.0
	FarSize  = 800.0
	// ActiveObjectBudget is the maximum live objects allowed in memory at once,
	// far below the full 8x8 world's ~260 authored objects.
	ActiveObjectBudget = 120
)

// WorldScene builds an 8x8 partitioned 2D scene larger than ActiveObjectBudget
// and streams it around the moving player using sceneformat.Streamer.
type WorldScene struct {
	SourceDoc    *sceneformat.SceneDoc
	PartitionRes *sceneformat.PartitionResult
	Streamer     *sceneformat.Streamer

	PlayerX, PlayerY float64
	MoveX, MoveY     float64
	TotalAuthored    int
	PeakLiveObjects  int
	NightState       sceneformat.DataLayerState
	OpenedChests     int
}

// BuildWorldDoc constructs the large authored 2D scene with 64 cells, coarse
// far-grid bridges, night data-layer lanterns, and editor-only markers.
func BuildWorldDoc() *sceneformat.SceneDoc {
	var objs []sceneformat.ObjectDoc
	objs = append(objs, sceneformat.ObjectDoc{
		ID:           "world_compass",
		X:            0,
		Y:            0,
		AlwaysLoaded: true,
		Properties:   map[string]any{"kind": "compass"},
	})
	// Editor-only guide stripped by PartitionScene.
	objs = append(objs, sceneformat.ObjectDoc{
		ID:         "editor_grid_note",
		X:          100,
		Y:          100,
		DataLayers: []string{"editor_notes"},
	})

	// Two long bridges wider than CellSize (200) that automatically promote to the coarse "far" grid (800).
	objs = append(objs,
		sceneformat.ObjectDoc{
			ID:         "west_bridge",
			X:          400,
			Y:          400,
			Properties: map[string]any{"kind": "bridge", "width": 320.0, "height": 36.0},
		},
		sceneformat.ObjectDoc{
			ID:         "east_bridge",
			X:          1200,
			Y:          1200,
			Properties: map[string]any{"kind": "bridge", "width": 320.0, "height": 36.0},
		},
	)

	// Populate all 8x8 = 64 cells with 4 objects each (256 cell objects total):
	// 2 trees, 1 interactive chest, and 1 night-layer lantern.
	for cy := range GridRows {
		for cx := range GridCols {
			baseX := float32(cx) * float32(CellSize)
			baseY := float32(cy) * float32(CellSize)
			objs = append(objs,
				sceneformat.ObjectDoc{
					ID:         fmt.Sprintf("tree_%d_%d_a", cx, cy),
					X:          baseX + 45,
					Y:          baseY + 55,
					Properties: map[string]any{"kind": "tree"},
				},
				sceneformat.ObjectDoc{
					ID:         fmt.Sprintf("tree_%d_%d_b", cx, cy),
					X:          baseX + 150,
					Y:          baseY + 145,
					Properties: map[string]any{"kind": "tree"},
				},
				sceneformat.ObjectDoc{
					ID:         fmt.Sprintf("chest_%d_%d", cx, cy),
					X:          baseX + 100,
					Y:          baseY + 100,
					Components: map[string]any{"chest": map[string]any{"opened": false}},
					Properties: map[string]any{"kind": "chest"},
				},
				sceneformat.ObjectDoc{
					ID:         fmt.Sprintf("lantern_%d_%d", cx, cy),
					X:          baseX + 140,
					Y:          baseY + 60,
					DataLayers: []string{"night_props"},
					Properties: map[string]any{"kind": "lantern"},
				},
			)
		}
	}

	return &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "StreamWorld",
		VirtualWidth:  VirtualWidth,
		VirtualHeight: VirtualHeight,
		Partition: &sceneformat.Partition{
			CellSize:          CellSize,
			LoadRadius:        1,
			UnloadRadius:      2,
			MaxObjectsPerCell: 8,
			Grids: []sceneformat.PartitionGrid{
				{Name: "far", CellSize: FarSize, LoadRadius: 1, UnloadRadius: 2, MaxObjectsPerCell: 8},
			},
		},
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "night_props", State: sceneformat.DataLayerUnloaded},
			{Name: "editor_notes", State: sceneformat.DataLayerActive, EditorOnly: true},
		},
		Layers: []sceneformat.LayerDoc{
			{Name: "world", Objects: objs},
		},
	}
}

// NewWorldScene partitions BuildWorldDoc and constructs a live Streamer.
func NewWorldScene(workers int) (*WorldScene, error) {
	doc := BuildWorldDoc()
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/world.scene.yaml"})
	if err != nil {
		return nil, err
	}
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:               res,
		Workers:              workers,
		MaxReadsPerFrame:     2,
		MaxInstancesPerFrame: 8,
	})
	if err != nil {
		return nil, err
	}
	ws := &WorldScene{
		SourceDoc:     doc,
		PartitionRes:  res,
		Streamer:      st,
		PlayerX:       100,
		PlayerY:       100,
		TotalAuthored: len(doc.Layers[0].Objects),
		NightState:    sceneformat.DataLayerUnloaded,
	}
	// Prime initial cell around player spawn.
	for range 6 {
		ws.Step(time.Second / StepHz)
		if !ws.Streamer.Waiting() {
			break
		}
	}
	return ws, nil
}

// Step moves the player (pausing motion while the player's cell is still loading)
// and advances scene streaming.
func (w *WorldScene) Step(dt time.Duration) {
	if !w.Streamer.Waiting() {
		const speed = 260.0
		sec := dt.Seconds()
		w.PlayerX = clampFloat(w.PlayerX+w.MoveX*speed*sec, 20, GridCols*CellSize-20)
		w.PlayerY = clampFloat(w.PlayerY+w.MoveY*speed*sec, 20, GridRows*CellSize-20)
	}
	w.Streamer.Update([]sceneformat.StreamingSource{
		{X: w.PlayerX, Y: w.PlayerY, Priority: 10, Wait: true},
	})
	if live := len(w.Streamer.Scene().Objects); live > w.PeakLiveObjects {
		w.PeakLiveObjects = live
	}
}

// CycleNightLayer cycles night_props through unloaded -> loaded -> active -> unloaded.
func (w *WorldScene) CycleNightLayer() error {
	switch w.NightState {
	case sceneformat.DataLayerUnloaded:
		w.NightState = sceneformat.DataLayerLoaded
	case sceneformat.DataLayerLoaded:
		w.NightState = sceneformat.DataLayerActive
	default:
		w.NightState = sceneformat.DataLayerUnloaded
	}
	return w.Streamer.SetDataLayer("night_props", w.NightState)
}

// OpenNearestChest opens the nearest loaded chest within reach and persists its
// opened state across cell unload and reload.
func (w *WorldScene) OpenNearestChest() string {
	var bestID string
	bestDistSq := 90.0 * 90.0
	for id, bo := range w.Streamer.Scene().Objects {
		if !bo.Active() || bo.Doc == nil {
			continue
		}
		if kind, _ := bo.Doc.Properties["kind"].(string); kind != "chest" {
			continue
		}
		if comp, _ := bo.Doc.Components["chest"].(map[string]any); comp != nil {
			if opened, _ := comp["opened"].(bool); opened {
				continue
			}
		}
		dx := float64(bo.Doc.X) - w.PlayerX
		dy := float64(bo.Doc.Y) - w.PlayerY
		if d2 := dx*dx + dy*dy; d2 < bestDistSq {
			bestDistSq = d2
			bestID = id
		}
	}
	if bestID == "" {
		return ""
	}
	w.Streamer.SetComponentField(bestID, "chest", "opened", true)
	w.OpenedChests++
	return bestID
}

// TeleportFar toggles the player between the NW corner (100,100) and SE corner (1500,1500).
func (w *WorldScene) TeleportFar() {
	if w.PlayerX < 800 {
		w.PlayerX, w.PlayerY = 1500, 1500
	} else {
		w.PlayerX, w.PlayerY = 100, 100
	}
}

// Draw renders the live streamed world around the player plus a cell-grid minimap.
func (w *WorldScene) Draw(d *core.Drawing) {
	d.Save()
	d.SetFillColor(core.RGB(0x0f172a)).FillRect(0, 0, VirtualWidth, VirtualHeight)

	camX := w.PlayerX - VirtualWidth*0.5
	camY := w.PlayerY - VirtualHeight*0.5

	// Draw cell grid borders in world space.
	for cx := 0; cx <= GridCols; cx++ {
		sx := float32(float64(cx)*CellSize - camX)
		d.SetStrokeColor(core.RGBA(0x94a3b8, 0.2)).SetLineWidth(1).
			MoveTo(sx, float32(-camY)).LineTo(sx, float32(GridRows*CellSize-camY)).Stroke()
	}
	for cy := 0; cy <= GridRows; cy++ {
		sy := float32(float64(cy)*CellSize - camY)
		d.SetStrokeColor(core.RGBA(0x94a3b8, 0.2)).SetLineWidth(1).
			MoveTo(float32(-camX), sy).LineTo(float32(GridCols*CellSize-camX), sy).Stroke()
	}

	// Draw live objects in BuiltScene.
	for _, bo := range w.Streamer.Scene().Objects {
		if bo == nil || bo.Doc == nil || !bo.Active() {
			continue
		}
		sx := float32(float64(bo.Doc.X) - camX)
		sy := float32(float64(bo.Doc.Y) - camY)
		kind, _ := bo.Doc.Properties["kind"].(string)
		switch kind {
		case "bridge":
			d.SetFillColor(core.RGB(0x92400e)).FillRect(sx-160, sy-18, 320, 36)
		case "tree":
			d.SetFillColor(core.RGB(0x16a34a)).FillRect(sx-12, sy-12, 24, 24)
		case "chest":
			col := core.RGB(0xf59e0b)
			if comp, _ := bo.Doc.Components["chest"].(map[string]any); comp != nil {
				if opened, _ := comp["opened"].(bool); opened {
					col = core.RGB(0x64748b)
				}
			}
			d.SetFillColor(col).FillRect(sx-10, sy-8, 20, 16)
		case "lantern":
			d.SetFillColor(core.RGB(0xfef08a)).FillRect(sx-6, sy-6, 12, 12)
		}
	}

	// Draw player marker.
	px := float32(w.PlayerX - camX)
	py := float32(w.PlayerY - camY)
	playerCol := core.RGB(0x38bdf8)
	if w.Streamer.Waiting() {
		playerCol = core.RGB(0xf43f5e)
	}
	d.SetFillColor(playerCol).FillRect(px-9, py-9, 18, 18)

	// Draw minimap showing loaded default cells in the top-right corner.
	const mapSize = 144.0
	const cellPx = mapSize / GridCols
	mx := float32(VirtualWidth - mapSize - 16)
	my := float32(52)
	d.SetFillColor(core.RGBA(0x020617, 0.85)).FillRect(mx-4, my-4, mapSize+8, mapSize+8)
	loaded := make(map[sceneformat.CellCoord]bool)
	for _, ck := range w.Streamer.LoadedCells() {
		if ck.Grid == "" {
			loaded[ck.Coord] = true
		}
	}
	for cy := range GridRows {
		for cx := range GridCols {
			col := core.RGB(0x1e293b)
			if loaded[sceneformat.CellCoord{X: cx, Y: cy}] {
				col = core.RGB(0x0ea5e9)
			}
			d.SetFillColor(col).FillRect(mx+float32(cx)*cellPx+1, my+float32(cy)*cellPx+1, cellPx-2, cellPx-2)
		}
	}
	d.SetFillColor(core.RGB(0xfef08a)).FillRect(
		mx+float32(w.PlayerX/(GridCols*CellSize))*mapSize-3,
		my+float32(w.PlayerY/(GridRows*CellSize))*mapSize-3,
		6, 6,
	)
	d.Restore()
}

func clampFloat(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, v))
}
