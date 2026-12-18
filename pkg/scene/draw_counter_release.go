//go:build release

package scene

import (
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func setYSortDrawerStats(*tilemap.YSortDrawer, *sprite.DrawCounter) {}

func pushYSortTileWithStats(dr *tilemap.YSortDrawer, d *core.Drawing, tile *tilemap.YSortTile, _ *tilemap.Tilemap, _ *sprite.DrawCounter) {
	dr.Push(d, tile)
}

func drawTilemapWithStats(tm *tilemap.Tilemap, d *core.Drawing, cam *tilemap.Camera, _ *sprite.DrawCounter) {
	tm.Draw(d, cam)
}

func drawTileLayerWithStats(tm *tilemap.Tilemap, d *core.Drawing, layer *tilemap.TileLayer, cam *tilemap.Camera, _ *sprite.DrawCounter) {
	tm.DrawLayer(d, layer, cam)
}

func drawImageLayerWithStats(tm *tilemap.Tilemap, d *core.Drawing, layer *tilemap.ImageLayer, cam *tilemap.Camera, _ *sprite.DrawCounter) {
	tm.DrawImageLayer(d, layer, cam)
}

func drawBatchWithStats(b *sprite.Batch, d *core.Drawing, _ *sprite.DrawCounter) {
	b.Draw(d)
}

func drawScratchBatchWithStats(scratch *sprite.Batch, d *core.Drawing, _, _ *sprite.DrawCounter) {
	scratch.Draw(d)
}
