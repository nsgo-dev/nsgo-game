//go:build !release

package netdebug_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/netdebug"
)

func ExampleNetMonitor() {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	mon := netdebug.NewNetMonitor(8)
	transport := mon.Wrap(hub.AddPeer(1))
	hub.AddPeer(2)

	// Options.Net reads the monitor's snapshot every frame.
	overlay := gamedebug.New(gamedebug.Options{Net: mon.Snapshot})
	netdebug.MonitorNetBandwidth(overlay.Monitors(), mon)

	_ = transport.Send(2, netplay.ChannelReliableOrdered, make([]byte, 64))
	mon.SampleFrame(time.Second)

	for _, p := range mon.Snapshot().Peers {
		fmt.Printf("peer %d: %.0f B/s\n", p.Peer, p.SendBytesPerSec)
	}
	// Output:
	// peer 2: 64 B/s
}
