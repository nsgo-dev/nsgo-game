//go:build release

package netdebug

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

var releaseNetMonitor NetMonitor

// NetMonitor is a zero-cost stub in release builds.
type NetMonitor struct{}

// NewNetMonitor returns a no-op NetMonitor in release builds.
func NewNetMonitor(int) *NetMonitor { return &releaseNetMonitor }

// Wrap returns inner unchanged in release builds.
func (*NetMonitor) Wrap(inner netplay.Transport) netplay.Transport { return inner }

// ObserveSend is a no-op in release builds.
func (*NetMonitor) ObserveSend(netplay.PeerID, netplay.Channel, []byte) {}

// ObserveRecv is a no-op in release builds.
func (*NetMonitor) ObserveRecv(netplay.Packet) {}

// SampleFrame is a no-op in release builds.
func (*NetMonitor) SampleFrame(time.Duration) {}

// Snapshot always returns the zero gamedebug.NetSnapshot in release builds.
func (*NetMonitor) Snapshot() gamedebug.NetSnapshot { return gamedebug.NetSnapshot{} }

// Reset is a no-op in release builds.
func (*NetMonitor) Reset() {}

// MonitorNet is a no-op in release builds.
func MonitorNet(*gamedebug.Monitors, func() netplay.ReplicationStats) {}

// MonitorNetBandwidth is a no-op in release builds.
func MonitorNetBandwidth(*gamedebug.Monitors, *NetMonitor) {}

// MonitorRollback is a no-op in release builds.
func MonitorRollback(*gamedebug.Monitors, func() netplay.RollbackStats) {}
