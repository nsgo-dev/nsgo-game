//go:build release

package gamedebug

import (
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

var releaseMonitors Monitors

// Monitors is a zero-cost release stub.
type Monitors struct{}

// NewMonitors returns a no-op monitor registry in release builds.
func NewMonitors(int) *Monitors { return &releaseMonitors }

// Add does nothing in release builds.
func (*Monitors) Add(string, string, func() float64) {}

// Len always returns 0 in release builds.
func (*Monitors) Len() int { return 0 }

// Sample does nothing in release builds.
func (*Monitors) Sample() {}

// Get returns zero and false in release builds.
func (*Monitors) Get(string) (MonitorSeries, bool) { return MonitorSeries{}, false }

// Series returns nil in release builds.
func (*Monitors) Series() []MonitorSeries { return nil }

// Reset does nothing in release builds.
func (*Monitors) Reset() {}

// MonitorEntities is a no-op in release builds.
func MonitorEntities(*Monitors, *entities.World) {}

// MonitorParticles is a no-op in release builds.
func MonitorParticles(*Monitors, func() []*particles.Emitter) {}

// MonitorPhysics is a no-op in release builds.
func MonitorPhysics(*Monitors, *physics.World) {}

// MonitorRigidPhysics is a no-op in release builds.
func MonitorRigidPhysics(*Monitors, *physics.RigidWorld) {}

// MonitorPhysics3D is a no-op in release builds.
func MonitorPhysics3D(*Monitors, *physics3d.World) {}

// MonitorNet is a no-op in release builds.
func MonitorNet(*Monitors, func() netplay.ReplicationStats) {}

// MonitorNetBandwidth is a no-op in release builds.
func MonitorNetBandwidth(*Monitors, *NetMonitor) {}

// MonitorRollback is a no-op in release builds.
func MonitorRollback(*Monitors, func() netplay.RollbackStats) {}
