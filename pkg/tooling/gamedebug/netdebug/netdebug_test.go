//go:build !release

package netdebug_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/netdebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestNetMonitorZeroAllocsAndOverlayUpdate(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Inbox: netplay.InboxLimits{Unreliable: 16},
	})
	p1Raw := hub.AddPeer(1)
	p2Raw := hub.AddPeer(2)

	mon := netdebug.NewNetMonitor(8)
	p1 := mon.Wrap(p1Raw)
	_ = p1
	_ = p2Raw

	// Pre-encode representative payloads from every #1301 protocol so ObserveSend / ObserveRecv exercise every generated decoder path.
	deltaPayload := wire.AppendReplicationMessage(nil, &wire.ReplicationMessage{
		Tag: wire.ReplicationMessageTagDelta,
		Delta: wire.SnapshotDelta{
			Epoch:        1,
			Tick:         4,
			BaselineTick: 3,
			Updates: []wire.EntityRecord{
				{
					ID:         1,
					FieldsMask: wire.EntityRecordFieldX | wire.EntityRecordFieldY | wire.EntityRecordFieldProps,
					X:          12.5,
					Y:          4.0,
					Props:      []byte{1, 2, 3, 4},
				},
			},
		},
	})
	inputPayload := wire.AppendRollbackMessage(nil, &wire.RollbackMessage{
		Tag: wire.RollbackMessageTagSingleInput,
		SingleInput: wire.SingleInput{
			Input: wire.InputFrame{Tick: 10, Peer: 2, Bits: 0x05, Axes: [2]int16{10, -20}},
		},
	})
	relayBody := wire.AppendRelayBody(nil, &wire.RelayBody{
		Tag:        wire.RelayBodyTagUnreliable,
		Unreliable: wire.RelayUnreliable{Seq: 7, Payload: deltaPayload},
	})
	relayPayload := wire.AppendRelayFrame(nil, &wire.RelayFrame{Peer: 2, Body: relayBody})

	recvPkt := netplay.Packet{
		From:    2,
		Channel: netplay.ChannelUnreliable,
		Seq:     1,
		Payload: relayPayload,
	}

	dbg := gamedebug.New(gamedebug.Options{
		Visible: true,
		Net:     mon.Snapshot,
	})

	// Warm up reused wire codec slices, peer table, recent buffer, and overlay's lastNet buffer.
	for range 4 {
		mon.ObserveSend(2, netplay.ChannelReliableOrdered, inputPayload)
		mon.ObserveRecv(recvPkt)
		mon.SampleFrame(16 * time.Millisecond)
		dbg.RecordFrame(16*time.Millisecond, 4*time.Millisecond, 3*time.Millisecond)
	}

	// Verify decoded types and non-zero rates after warmup.
	snap := mon.Snapshot()
	if len(snap.Channels) != 2 {
		t.Fatalf("Channels len = %d, want 2", len(snap.Channels))
	}
	if len(snap.Peers) != 1 || snap.Peers[0].Peer != 2 || !(snap.Peers[0].BytesPerSec > 0) || !(snap.Peers[0].PacketsPerSec > 0) || !snap.Peers[0].HasLink {
		t.Fatalf("unexpected Peers stats: %+v", snap.Peers)
	}
	if lr, ok := p1.(netplay.LinkReporter); !ok {
		t.Fatal("NetMonitor.Wrap transport does not implement LinkReporter")
	} else if _, ok := lr.LinkStats(2); !ok {
		t.Fatal("NetMonitor.Wrap LinkStats(2) = false")
	}
	if len(snap.Recent) != 8 {
		t.Fatalf("Recent len = %d, want 8", len(snap.Recent))
	}
	last := snap.Recent[len(snap.Recent)-1]
	if last.Type != "relay.unreliable/replication.delta" {
		t.Fatalf("last recent type = %q, want relay.unreliable/replication.delta", last.Type)
	}
	prev := snap.Recent[len(snap.Recent)-2]
	if prev.Type != "rollback.single_input" {
		t.Fatalf("prev recent type = %q, want rollback.single_input", prev.Type)
	}

	// Acceptance criterion: debug.AssertZeroAllocs on the overlay's per-frame update (including decoding packets with #1301 codecs into reused buffers and refreshing the overlay).
	gamedebug.AssertZeroAllocs(t, 200, func() {
		mon.ObserveSend(2, netplay.ChannelReliableOrdered, inputPayload)
		mon.ObserveRecv(recvPkt)
		mon.SampleFrame(16 * time.Millisecond)
		dbg.RecordFrame(16*time.Millisecond, 4*time.Millisecond, 3*time.Millisecond)
	})
}

func TestOverlayNetPanelRendersAndUpdates(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Inbox: netplay.InboxLimits{Unreliable: 1},
	})
	p1Raw := hub.AddPeer(1)
	p2Raw := hub.AddPeer(2)

	mon := netdebug.NewNetMonitor(8)
	p1 := mon.Wrap(p1Raw)

	ackPayload := wire.AppendReplicationMessage(nil, &wire.ReplicationMessage{
		Tag: wire.ReplicationMessageTagAck,
		Ack: wire.SnapshotAck{Epoch: 1, Tick: 5},
	})
	// Trigger an unreliable drop so InboxStats.UnreliableDropped == 1.
	_ = p2Raw.Send(1, netplay.ChannelUnreliable, ackPayload)
	_ = p2Raw.Send(1, netplay.ChannelUnreliable, ackPayload)
	hub.Advance(time.Millisecond)
	_, _ = p1.Recv()
	_ = p1.Send(2, netplay.ChannelReliableOrdered, ackPayload)
	mon.SampleFrame(16 * time.Millisecond)

	dbg := gamedebug.New(gamedebug.Options{
		Visible: true,
		Net:     mon.Snapshot,
	})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style:    core.Style{Width: core.Pt(400), Height: core.Pt(400)},
			Children: []core.Node{dbg.View(cx)},
		}
	})

	if !app.Exists("debug-net-inspector") {
		t.Fatal("debug-net-inspector not mounted when Options.Net is set")
	}
	if !app.Exists("debug-net-recent") {
		t.Fatal("debug-net-recent not mounted when recent events exist")
	}

	texts := app.Texts()
	joined := strings.Join(texts, "\n")
	for _, want := range []string{
		"Net",
		"inbox: rel 0 / unrel 0 · drop 1 · ref 0 · warn 0",
		"reliable-ordered",
		"unreliable",
		"peer 2",
		"replication.ack",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("overlay net texts missing %q:\n%s", want, joined)
		}
	}

	// Test pushed SetNet / ClearNet when Options.Net is nil.
	pushed := gamedebug.New(gamedebug.Options{Visible: true})
	app2 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style:    core.Style{Width: core.Pt(400), Height: core.Pt(400)},
			Children: []core.Node{pushed.View(cx)},
		}
	})
	if app2.Exists("debug-net-inspector") {
		t.Fatal("debug-net-inspector mounted before SetNet")
	}
	app2.Post(func() {
		pushed.SetNet(mon.Snapshot())
	})
	app2.Settle()
	if !app2.Exists("debug-net-inspector") {
		t.Fatal("debug-net-inspector not mounted after SetNet")
	}
	if !slices.Contains(app2.Texts(), "Net") {
		t.Fatalf("pushed net overlay texts %v missing Net", app2.Texts())
	}
	app2.Post(pushed.ClearNet)
	app2.Settle()
	if app2.Exists("debug-net-inspector") {
		t.Fatal("debug-net-inspector still mounted after ClearNet")
	}
}

func TestNetChannelNamesMatchNetplay(t *testing.T) {
	for v := range 256 {
		if got, want := gamedebug.NetChannel(v).String(), netplay.Channel(v).String(); got != want {
			t.Fatalf("NetChannel(%d).String() = %q, netplay.Channel(%d).String() = %q", v, got, v, want)
		}
	}
	if gamedebug.NetPeerBroadcast != gamedebug.NetPeer(netplay.PeerBroadcast) {
		t.Fatal("NetPeerBroadcast differs from netplay.PeerBroadcast")
	}
	if gamedebug.NetCaptureSend != gamedebug.NetCaptureDirection(netplay.CaptureSend) || gamedebug.NetCaptureRecv != gamedebug.NetCaptureDirection(netplay.CaptureRecv) {
		t.Fatal("NetCaptureDirection values differ from netplay.CaptureDirection")
	}
}

func TestNetMonitorsZeroAllocSampling(t *testing.T) {
	m := gamedebug.NewMonitors(4)
	repl := netplay.ReplicationStats{BytesSent: 1024, PacketsSent: 12, SnapshotsSent: 6, AvgBytesPerTick: 64, SnapshotsDeferred: 1}
	netdebug.MonitorNet(m, func() netplay.ReplicationStats { return repl })
	nm := netdebug.NewNetMonitor(8)
	nm.ObserveSend(1, netplay.ChannelReliableOrdered, make([]byte, 100))
	nm.SampleFrame(time.Second / 60)
	netdebug.MonitorNetBandwidth(m, nm)
	rb := netplay.RollbackStats{Rollbacks: 3, MaxRollbackDepth: 2, Mispredictions: 4}
	netdebug.MonitorRollback(m, func() netplay.RollbackStats { return rb })

	// Warm up once, then verify steady-state sampling allocates nothing.
	m.Sample()
	gamedebug.AssertZeroAllocs(t, 200, func() {
		m.Sample()
	})
}

func TestNetMonitorsSourceValues(t *testing.T) {
	m := gamedebug.NewMonitors(8)
	repl := netplay.ReplicationStats{BytesSent: 2048, PacketsSent: 16, SnapshotsSent: 8, AvgBytesPerTick: 128, SnapshotsDeferred: 2}
	netdebug.MonitorNet(m, func() netplay.ReplicationStats { return repl })
	nm := netdebug.NewNetMonitor(8)
	nm.ObserveSend(1, netplay.ChannelReliableOrdered, make([]byte, 120))
	nm.ObserveRecv(netplay.Packet{From: 1, Channel: netplay.ChannelUnreliable, Payload: make([]byte, 60)})
	nm.SampleFrame(time.Second)
	netdebug.MonitorNetBandwidth(m, nm)
	rb := netplay.RollbackStats{Rollbacks: 5, MaxRollbackDepth: 3, Mispredictions: 7, Desyncs: 1}
	netdebug.MonitorRollback(m, func() netplay.RollbackStats { return rb })

	m.Sample()

	want := map[string]float64{
		gamedebug.MonitorNameNetBytesSent:         2048,
		gamedebug.MonitorNameNetBytesPerTick:      128,
		gamedebug.MonitorNameNetPacketsSent:       16,
		gamedebug.MonitorNameNetSnapshotsSent:     8,
		gamedebug.MonitorNameNetSnapshotsDeferred: 2,
		gamedebug.MonitorNameNetBytesOut:          120,
		gamedebug.MonitorNameNetBytesIn:           60,
		gamedebug.MonitorNameNetPacketsOut:        1,
		gamedebug.MonitorNameNetPacketsIn:         1,
		gamedebug.MonitorNameNetRollbacks:         5,
		gamedebug.MonitorNameNetRollbackDepth:     3,
		gamedebug.MonitorNameNetMispredictions:    7,
		gamedebug.MonitorNameNetDesyncs:           1,
	}
	for name, expected := range want {
		got, ok := m.Get(name)
		if !ok {
			t.Errorf("missing netdebug monitor %q", name)
			continue
		}
		if got.Latest != expected {
			t.Errorf("monitor %q latest = %v, want %v", name, got.Latest, expected)
		}
	}
}
