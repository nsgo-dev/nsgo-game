//go:build !release

package gamedebug

import (
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

type monitor struct {
	name, unit string
	sample     func() float64
	values     []float64
	head       int
	count      int
}

// Monitors records named numeric samples for the profiler overlay. Sampling
// reuses its ring buffers and does not allocate after monitors are registered.
type Monitors struct {
	mu      sync.RWMutex
	history int
	items   []monitor
}

// NewMonitors creates a monitor registry retaining history samples per series.
// A non-positive history uses the profiler frame history.
func NewMonitors(history int) *Monitors {
	if history <= 0 {
		history = FrameHistory
	}
	return &Monitors{history: history}
}

// Add registers or replaces a named monitor. Empty names and nil callbacks
// are ignored. Registering an existing name updates its unit and callback
// while preserving its sampled history.
func (m *Monitors) Add(name, unit string, sample func() float64) {
	if m == nil || name == "" || sample == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.items {
		if m.items[i].name == name {
			m.items[i].unit = unit
			m.items[i].sample = sample
			return
		}
	}
	m.items = append(m.items, monitor{
		name: name, unit: unit, sample: sample,
		values: make([]float64, m.history),
	})
}

// Len returns the number of registered monitors.
func (m *Monitors) Len() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	n := len(m.items)
	m.mu.RUnlock()
	return n
}

// Sample records one value from every registered monitor without heap allocations.
func (m *Monitors) Sample() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.items {
		item := &m.items[i]
		value := item.sample()
		item.values[item.head] = value
		item.head = (item.head + 1) % len(item.values)
		if item.count < len(item.values) {
			item.count++
		}
	}
}

func (m *Monitors) recordToProfiler(p *Profiler) {
	if m == nil || p == nil {
		return
	}
	m.mu.RLock()
	for i := range m.items {
		item := &m.items[i]
		if item.count == 0 {
			continue
		}
		latestIdx := item.head - 1
		if latestIdx < 0 {
			latestIdx += len(item.values)
		}
		p.RecordCounter(item.name, item.unit, item.values[latestIdx])
	}
	m.mu.RUnlock()
}

func snapshotMonitorItem(item *monitor) MonitorSeries {
	values := make([]float64, item.count)
	start := item.head - item.count
	if start < 0 {
		start += len(item.values)
	}
	for j := range values {
		values[j] = item.values[(start+j)%len(item.values)]
	}
	latest := 0.0
	if item.count > 0 {
		latest = values[len(values)-1]
	}
	return MonitorSeries{Name: item.name, Unit: item.unit, Latest: latest, Samples: values}
}

// Get returns a chronological snapshot of the named monitor, or false if not registered.
func (m *Monitors) Get(name string) (MonitorSeries, bool) {
	if m == nil || name == "" {
		return MonitorSeries{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.items {
		if m.items[i].name == name {
			return snapshotMonitorItem(&m.items[i]), true
		}
	}
	return MonitorSeries{}, false
}

// Series returns monitor snapshots in registration order. Samples are
// returned chronologically, oldest first.
func (m *Monitors) Series() []MonitorSeries {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MonitorSeries, len(m.items))
	for i := range m.items {
		out[i] = snapshotMonitorItem(&m.items[i])
	}
	return out
}

// Reset clears all sampled values while retaining registered monitors.
func (m *Monitors) Reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.items {
		item := &m.items[i]
		clear(item.values)
		item.head = 0
		item.count = 0
	}
}

// MonitorEntities registers the built-in entity count monitor ("entities/alive") for w.
func MonitorEntities(m *Monitors, w *entities.World) {
	if m == nil || w == nil {
		return
	}
	m.Add(MonitorNameEntitiesAlive, "count", func() float64 {
		return float64(w.Count())
	})
}

// MonitorParticles registers built-in particle monitors ("particles/active" and
// "particles/emitters") sampled from the emitters slice returned by emitters.
func MonitorParticles(m *Monitors, emitters func() []*particles.Emitter) {
	if m == nil || emitters == nil {
		return
	}
	m.Add(MonitorNameParticlesActive, "count", func() float64 {
		total := 0
		for _, e := range emitters() {
			if e != nil {
				total += e.Count()
			}
		}
		return float64(total)
	})
	m.Add(MonitorNameParticlesEmitters, "count", func() float64 {
		n := 0
		for _, e := range emitters() {
			if e != nil {
				n++
			}
		}
		return float64(n)
	})
}

// MonitorPhysics registers built-in 2D physics monitors ("physics/bodies" and
// "physics/triggers") for w.
func MonitorPhysics(m *Monitors, w *physics.World) {
	if m == nil || w == nil {
		return
	}
	m.Add(MonitorNamePhysicsBodies, "count", func() float64 {
		return float64(len(w.Bodies))
	})
	m.Add(MonitorNamePhysicsTriggers, "count", func() float64 {
		return float64(len(w.Triggers))
	})
}

// MonitorRigidPhysics registers built-in 2D rigid-body physics monitors
// ("physics/rigid_bodies", "physics/rigid_awake", and "physics/joints") for w.
func MonitorRigidPhysics(m *Monitors, w *physics.RigidWorld) {
	if m == nil || w == nil {
		return
	}
	m.Add(MonitorNamePhysicsRigidBodies, "count", func() float64 {
		return float64(len(w.Bodies))
	})
	m.Add(MonitorNamePhysicsRigidAwake, "count", func() float64 {
		awake := 0
		for _, b := range w.Bodies {
			if b != nil && !b.Sleeping() {
				awake++
			}
		}
		return float64(awake)
	})
	m.Add(MonitorNamePhysicsJoints, "count", func() float64 {
		return float64(len(w.Joints))
	})
}

// MonitorPhysics3D registers built-in 3D physics monitors ("physics3d/bodies"
// and "physics3d/awake") for w.
func MonitorPhysics3D(m *Monitors, w *physics3d.World) {
	if m == nil || w == nil {
		return
	}
	m.Add(MonitorNamePhysics3DBodies, "count", func() float64 {
		return float64(len(w.Bodies()))
	})
	m.Add(MonitorNamePhysics3DAwake, "count", func() float64 {
		awake := 0
		for _, b := range w.Bodies() {
			if b != nil && !b.Static && !b.Sleeping {
				awake++
			}
		}
		return float64(awake)
	})
}

// MonitorNet registers built-in netplay replication monitors ("net/bytes_sent",
// "net/bytes_per_tick", "net/packets_sent", "net/snapshots_sent", and
// "net/snapshots_deferred") sampled from stats.
func MonitorNet(m *Monitors, stats func() netplay.ReplicationStats) {
	if m == nil || stats == nil {
		return
	}
	m.Add(MonitorNameNetBytesSent, "bytes", func() float64 {
		return float64(stats().BytesSent)
	})
	m.Add(MonitorNameNetBytesPerTick, "bytes/tick", func() float64 {
		return stats().AvgBytesPerTick
	})
	m.Add(MonitorNameNetPacketsSent, "count", func() float64 {
		return float64(stats().PacketsSent)
	})
	m.Add(MonitorNameNetSnapshotsSent, "count", func() float64 {
		return float64(stats().SnapshotsSent)
	})
	m.Add(MonitorNameNetSnapshotsDeferred, "count", func() float64 {
		return float64(stats().SnapshotsDeferred)
	})
}

// MonitorNetBandwidth registers built-in transport bandwidth monitors
// ("net/bytes_out", "net/bytes_in", "net/packets_out", and "net/packets_in")
// sampled from nm's zero-allocation snapshot.
func MonitorNetBandwidth(m *Monitors, nm *NetMonitor) {
	if m == nil || nm == nil {
		return
	}
	m.Add(MonitorNameNetBytesOut, "bytes/s", func() float64 {
		var total float64
		for _, ch := range nm.Snapshot().Channels {
			total += ch.SendBytesPerSec
		}
		return total
	})
	m.Add(MonitorNameNetBytesIn, "bytes/s", func() float64 {
		var total float64
		for _, ch := range nm.Snapshot().Channels {
			total += ch.RecvBytesPerSec
		}
		return total
	})
	m.Add(MonitorNameNetPacketsOut, "packets/s", func() float64 {
		var total float64
		for _, ch := range nm.Snapshot().Channels {
			total += ch.SendPacketsPerSec
		}
		return total
	})
	m.Add(MonitorNameNetPacketsIn, "packets/s", func() float64 {
		var total float64
		for _, ch := range nm.Snapshot().Channels {
			total += ch.RecvPacketsPerSec
		}
		return total
	})
}

// MonitorRollback registers built-in rollback netcode monitors ("net/rollbacks",
// "net/rollback_depth", "net/mispredictions", and "net/desyncs") sampled from stats.
func MonitorRollback(m *Monitors, stats func() netplay.RollbackStats) {
	if m == nil || stats == nil {
		return
	}
	m.Add(MonitorNameNetRollbacks, "count", func() float64 {
		return float64(stats().Rollbacks)
	})
	m.Add(MonitorNameNetRollbackDepth, "frames", func() float64 {
		return float64(stats().MaxRollbackDepth)
	})
	m.Add(MonitorNameNetMispredictions, "count", func() float64 {
		return float64(stats().Mispredictions)
	})
	m.Add(MonitorNameNetDesyncs, "count", func() float64 {
		return float64(stats().Desyncs)
	})
}
