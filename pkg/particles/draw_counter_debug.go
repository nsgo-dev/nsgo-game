//go:build !release

package particles

import "github.com/nsgo-dev/nsgo/core"

func (e *Emitter) recordDrawStats(visibleParticles int) {
	if e.Stats != nil && visibleParticles > 0 {
		e.Stats.Atlas(visibleParticles)
	}
}

func (e *Emitter) drawChild(d *core.Drawing, ch *Emitter) {
	if ch.Stats == nil && e.Stats != nil {
		ch.Stats = e.Stats
		defer func() { ch.Stats = nil }()
	}
	ch.Draw(d)
}
