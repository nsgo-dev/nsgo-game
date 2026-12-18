//go:build !release

package scene

import (
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func setYSortDrawerStats(dr *tilemap.YSortDrawer, stats *sprite.DrawCounter) {
	dr.Stats = stats
}

func pushYSortTileWithStats(dr *tilemap.YSortDrawer, d *core.Drawing, tile *tilemap.YSortTile, tm *tilemap.Tilemap, sceneStats *sprite.DrawCounter) {
	target := sceneStats
	if tm != nil && tm.Stats != nil {
		target = tm.Stats
	}
	if dr.Stats != target {
		dr.Flush(d)
		dr.Stats = target
	}
	dr.Push(d, tile)
}

func drawTilemapWithStats(tm *tilemap.Tilemap, d *core.Drawing, cam *tilemap.Camera, stats *sprite.DrawCounter) {
	if stats != nil && tm.Stats == nil {
		tm.Stats = stats
		defer func() { tm.Stats = nil }()
	}
	tm.Draw(d, cam)
}

func drawTileLayerWithStats(tm *tilemap.Tilemap, d *core.Drawing, layer *tilemap.TileLayer, cam *tilemap.Camera, stats *sprite.DrawCounter) {
	if stats != nil && tm.Stats == nil {
		tm.Stats = stats
		defer func() { tm.Stats = nil }()
	}
	tm.DrawLayer(d, layer, cam)
}

func drawImageLayerWithStats(tm *tilemap.Tilemap, d *core.Drawing, layer *tilemap.ImageLayer, cam *tilemap.Camera, stats *sprite.DrawCounter) {
	if stats != nil && tm.Stats == nil {
		tm.Stats = stats
		defer func() { tm.Stats = nil }()
	}
	tm.DrawImageLayer(d, layer, cam)
}

func drawBatchWithStats(b *sprite.Batch, d *core.Drawing, stats *sprite.DrawCounter) {
	if stats != nil && b.Stats == nil {
		b.Stats = stats
		defer func() { b.Stats = nil }()
	}
	b.Draw(d)
}

func drawScratchBatchWithStats(scratch *sprite.Batch, d *core.Drawing, batchStats, sceneStats *sprite.DrawCounter) {
	if batchStats != nil {
		scratch.Stats = batchStats
	} else {
		scratch.Stats = sceneStats
	}
	defer func() { scratch.Stats = nil }()
	scratch.Draw(d)
}
