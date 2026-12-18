package main

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

// Health stores an entity's current and maximum hit points.
type Health struct {
	Current float64 `json:"current"`
	Max     float64 `json:"max"`
}

// Regen configures passive hit-point regeneration per second up to Max.
type Regen struct {
	Rate float64 `json:"rate"`
	Max  float64 `json:"max"`
}

// StepRegen advances passive health regeneration across w by dt seconds.
func StepRegen(w *entities.World, dt float64) {
	if w == nil || math.IsNaN(dt) || math.IsInf(dt, 0) || dt <= 0 {
		return
	}
	entities.Each2[Health, Regen](w, func(_ entities.Entity, h *Health, r *Regen) bool {
		if h.Current <= 0 || r.Rate <= 0 || math.IsNaN(r.Rate) || math.IsInf(r.Rate, 0) {
			return true
		}
		capHP := h.Max
		if r.Max > 0 && r.Max < capHP {
			capHP = r.Max
		}
		if h.Current < capHP {
			h.Current += r.Rate * dt
			if h.Current > capHP {
				h.Current = capHP
			}
		}
		return true
	})
}
