package main

import "github.com/nsgo-dev/nsgo-game/pkg/entities"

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
// TODO: implement using entities.Each2[Health, Regen].
func StepRegen(w *entities.World, dt float64) {
}
