//go:build !release

package tilemap

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func makeTestTileset(firstGID uint32, uri string) *Tileset {
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 120, G: 180, B: 220, A: 255})
		}
	}
	return &Tileset{
		Name:       uri,
		FirstGID:   firstGID,
		Image:      core.ImageSource{URI: uri, Pixels: img, Size: core.Size{Width: 32, Height: 16}},
		TileWidth:  16,
		TileHeight: 16,
		Columns:    2,
		TileCount:  2,
	}
}

func TestTilemapDrawCounterBatchedAndBreakReasons(t *testing.T) {
	tsA := makeTestTileset(1, "tiles-a.png")
	tsB := makeTestTileset(3, "tiles-b.png")

	// All-plain batched layer -> 1 atlas call, 4 tiles, 0 breaks.
	m := New(4, 1, 16, 16, tsA, tsB)
	m.SetAtlasBatching(true)
	m.Layers = []TileLayer{NewTileLayer("ground", 4, 1, []uint32{1, 2, 1, 2})}
	counter := &sprite.DrawCounter{}
	m.Stats = counter

	var d core.Drawing
	m.Draw(&d, nil)
	if counter.AtlasCalls != 1 || counter.AtlasSprites != 4 || counter.SingleCalls != 0 || len(counter.Reasons) != 0 {
		t.Fatalf("plain batched tilemap = %+v, want 1 atlas call of 4 tiles", counter)
	}

	// Switch tileset mid-row -> imageChange break, 2 atlas calls (2 + 2).
	m.Layers[0].Data = []uint32{1, 2, 3, 4}
	counter.Reset()
	d.Ops = d.Ops[:0]
	m.Draw(&d, nil)
	if counter.AtlasCalls != 2 || counter.AtlasSprites != 4 || counter.Reasons[sprite.BreakImageChange] != 1 {
		t.Fatalf("multi-tileset tilemap = %+v, want 2 atlas calls and imageChange=1", counter)
	}

	// Flipped tile in the middle -> mirror break, lone before and after.
	m.Layers[0].Data = []uint32{1, 2 | FlipHorizontal, 1, 0}
	counter.Reset()
	d.Ops = d.Ops[:0]
	m.Draw(&d, nil)
	if counter.AtlasCalls != 0 || counter.SingleCalls != 3 || counter.Reasons[sprite.BreakMirror] != 1 || counter.Reasons[sprite.BreakLone] != 2 {
		t.Fatalf("flipped tilemap = %+v, want 3 singles (mirror=1, lone=2)", counter)
	}

	// Tinted layer -> tint break per drawn tile.
	m.Layers[0].Data = []uint32{1, 2, 0, 0}
	m.Layers[0].TintColor = core.RGB(0xff8080)
	m.Layers[0].Tinted = true
	counter.Reset()
	d.Ops = d.Ops[:0]
	m.Draw(&d, nil)
	if counter.AtlasCalls != 0 || counter.SingleCalls != 2 || counter.Reasons[sprite.BreakTint] != 2 {
		t.Fatalf("tinted tilemap = %+v, want 2 singles with tint=2", counter)
	}
}

func TestTilemapDrawCounterCachedAndImageLayers(t *testing.T) {
	ts := makeTestTileset(1, "tiles-cache.png")
	m := New(2, 2, 16, 16, ts)
	m.Layers = []TileLayer{NewTileLayer("static", 2, 2, []uint32{1, 2, 1, 2})}
	m.ImageLayers = []ImageLayer{NewImageLayer("sky", ts.Image)}
	if _, _, err := m.CacheStaticLayer(0, nil); err != nil {
		t.Fatalf("CacheStaticLayer: %v", err)
	}

	counter := &sprite.DrawCounter{}
	m.Stats = counter
	var d core.Drawing
	m.Draw(&d, nil)
	if counter.LayerCalls != 2 || counter.DrawCalls() != 2 || counter.AtlasCalls != 0 || counter.SingleCalls != 0 {
		t.Fatalf("cached + image layers = %+v, want LayerCalls=2 DrawCalls=2", counter)
	}
}

func TestTilemapDrawCounterNonBatchedAndYSortAlphaChange(t *testing.T) {
	ts := makeTestTileset(1, "tiles-ysort.png")
	m := New(3, 1, 16, 16, ts)
	m.Layers = []TileLayer{NewTileLayer("plain", 3, 1, []uint32{1, 2 | FlipHorizontal, 1})}
	counter := &sprite.DrawCounter{}
	m.Stats = counter

	var d core.Drawing
	m.DrawLayer(&d, &m.Layers[0], nil)
	if counter.SingleCalls != 3 || counter.AtlasCalls != 0 || counter.Reasons[sprite.BreakMirror] != 1 {
		t.Fatalf("non-batched tilemap = %+v, want 3 singles and mirror=1", counter)
	}

	// YSortDrawer opacity change records alphaChange.
	counter.Reset()
	d.Ops = d.Ops[:0]
	var dr YSortDrawer
	dr.Stats = counter
	tFull := YSortTile{ts: ts, sw: 16, sh: 16, tw: 16, th: 16, opacity: 1}
	tHalf := YSortTile{ts: ts, sw: 16, sh: 16, tw: 16, th: 16, opacity: 0.5}
	dr.Push(&d, &tFull)
	dr.Push(&d, &tFull)
	dr.Push(&d, &tHalf)
	dr.Push(&d, &tHalf)
	dr.Flush(&d)
	if counter.AtlasCalls != 2 || counter.AtlasSprites != 4 || counter.Reasons[sprite.BreakAlphaChange] != 1 {
		t.Fatalf("ysort alpha change = %+v, want 2 atlas calls and alphaChange=1", counter)
	}
}

func TestTilemapDrawCounterZeroExtraAllocs(t *testing.T) {
	ts := makeTestTileset(1, "tiles-alloc.png")
	m := New(8, 2, 16, 16, ts)
	m.SetAtlasBatching(true)
	data := make([]uint32, 16)
	for i := range data {
		data[i] = 1
	}
	data[5] = 1 | FlipHorizontal
	m.Layers = []TileLayer{NewTileLayer("ground", 8, 2, data)}

	counter := &sprite.DrawCounter{}
	m.Stats = counter
	var d core.Drawing
	m.DrawLayer(&d, &m.Layers[0], nil)

	withStats := testing.AllocsPerRun(100, func() {
		counter.Reset()
		d.Ops = d.Ops[:0]
		m.DrawLayer(&d, &m.Layers[0], nil)
	})
	m.Stats = nil
	withoutStats := testing.AllocsPerRun(100, func() {
		d.Ops = d.Ops[:0]
		m.DrawLayer(&d, &m.Layers[0], nil)
	})
	if withStats != withoutStats {
		t.Fatalf("Tilemap.DrawLayer allocs with Stats=%v, without=%v", withStats, withoutStats)
	}
}
