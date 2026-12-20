//go:build release

package netdebug_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/netdebug"
)

func TestReleaseNetMonitorIsNoOp(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	inner := hub.AddPeer(1)
	nm := netdebug.NewNetMonitor(4)
	if got := nm.Wrap(inner); got != inner {
		t.Fatal("NetMonitor.Wrap in release did not return the inner transport")
	}
	nm.ObserveSend(2, netplay.ChannelReliableOrdered, []byte{1})
	nm.ObserveRecv(netplay.Packet{From: 2, Payload: []byte{1}})
	nm.SampleFrame(16 * time.Millisecond)
	if snap := nm.Snapshot(); snap.Inbox != (gamedebug.NetInboxStats{}) || len(snap.Channels) != 0 || len(snap.Peers) != 0 || len(snap.Recent) != 0 {
		t.Fatalf("NetMonitor.Snapshot in release = %+v, want zero", snap)
	}
	nm.Reset()

	monitors := gamedebug.NewMonitors(4)
	netdebug.MonitorNet(monitors, func() netplay.ReplicationStats { return netplay.ReplicationStats{} })
	netdebug.MonitorNetBandwidth(monitors, nm)
	netdebug.MonitorRollback(monitors, func() netplay.RollbackStats { return netplay.RollbackStats{} })
	if monitors.Len() != 0 {
		t.Fatalf("Monitors.Len in release = %d, want 0", monitors.Len())
	}
}
