//go:build !release

package tilemap

import (
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func (m *Tilemap) syncDrawerStats() {
	m.ysortDrawer.Stats = m.Stats
}

func (m *Tilemap) recordLayer() {
	if m.Stats != nil {
		m.Stats.Layer()
	}
}

func (m *Tilemap) recordPlacedTile(tint core.Color, tinted bool, flags uint32) {
	if m.Stats == nil {
		return
	}
	switch {
	case isTinted(tint, tinted):
		m.Stats.Single(sprite.BreakTint)
	case flags != 0:
		m.Stats.Single(sprite.BreakMirror)
	default:
		m.Stats.Single("")
	}
}

func (dr *YSortDrawer) recordSingleTile(tint core.Color, tinted bool, flags uint32) {
	if dr.Stats == nil {
		return
	}
	if isTinted(tint, tinted) {
		dr.Stats.Single(sprite.BreakTint)
		return
	}
	dr.Stats.Single(sprite.BreakMirror)
}

func (dr *YSortDrawer) recordBreak(reason string) {
	if dr.Stats != nil {
		dr.Stats.Break(reason)
	}
}

func (dr *YSortDrawer) recordLone() {
	if dr.Stats != nil {
		dr.Stats.Single(sprite.BreakLone)
	}
}

func (dr *YSortDrawer) recordAtlas(n int) {
	if dr.Stats != nil {
		dr.Stats.Atlas(n)
	}
}
