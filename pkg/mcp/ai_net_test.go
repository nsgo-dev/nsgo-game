//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

func callBridgeTool[T any](t *testing.T, b *mcp.Bridge, name string, args any) T {
	t.Helper()
	var rawArgs json.RawMessage
	if args != nil {
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal args for %s: %v", name, err)
		}
		rawArgs = data
	}
	raw, err := b.CallTool(context.Background(), name, rawArgs)
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s result (%s): %v", name, raw, err)
	}
	return out
}

func TestPerfFrameSpansTool(t *testing.T) {
	t.Run("UnconfiguredReturnsStructuredEmpty", func(t *testing.T) {
		b := mcp.New(mcp.Config{})
		res := callBridgeTool[mcp.PerfFrameSpansResult](t, b, mcp.ToolPerfFrameSpans, nil)
		if res.Configured || res.Frame != 0 || len(res.CPUSpans) != 0 || len(res.GPUPasses) != 0 {
			t.Fatalf("unconfigured frame spans = %+v, want configured=false empty", res)
		}
	})

	t.Run("LatestSpikeAndExplicitFrame", func(t *testing.T) {
		now := time.Unix(8000, 0)
		prof := gamedebug.NewProfiler(60)
		prof.SetNow(func() time.Time { return now })

		// Frame 1: 4ms CPU + 2ms GPU
		prof.BeginFrame()
		f1 := prof.Begin("frame")
		p1 := prof.Begin("physics")
		now = now.Add(2 * time.Millisecond)
		prof.End(p1)
		r1 := prof.Begin("render")
		now = now.Add(2 * time.Millisecond)
		prof.End(r1)
		prof.RecordGPUPassWithDraws("shadows", 1*time.Millisecond, 10)
		prof.RecordGPUPassWithDraws("opaque", 1*time.Millisecond, 25)
		prof.End(f1)
		prof.EndFrame()

		// Frame 2: 22ms spike
		now = now.Add(5 * time.Millisecond)
		prof.BeginFrame()
		f2 := prof.Begin("frame")
		sp := prof.Begin("shader_compile")
		now = now.Add(20 * time.Millisecond)
		prof.End(sp)
		now = now.Add(2 * time.Millisecond)
		prof.End(f2)
		prof.EndFrame()

		// Frame 3: 3ms latest
		now = now.Add(5 * time.Millisecond)
		prof.BeginFrame()
		f3 := prof.Begin("frame")
		now = now.Add(3 * time.Millisecond)
		prof.End(f3)
		prof.EndFrame()

		b := mcp.New(mcp.Config{Profiler: prof})

		latest := callBridgeTool[mcp.PerfFrameSpansResult](t, b, mcp.ToolPerfFrameSpans, nil)
		if !latest.Configured || latest.Mode != "latest" || latest.Frame != 3 || len(latest.AvailableFrames) != 3 {
			t.Fatalf("latest = %+v", latest)
		}

		spike := callBridgeTool[mcp.PerfFrameSpansResult](t, b, mcp.ToolPerfFrameSpans, map[string]any{"mode": "spike"})
		if !spike.Configured || spike.Mode != "spike" || spike.Frame != 2 || !approxEqual(spike.TotalDurationMs, 22, 1e-6) {
			t.Fatalf("spike = %+v, want frame 2 / 22ms", spike)
		}
		if len(spike.CPUSpans) != 2 || spike.CPUSpans[0].Name != "frame" || !approxEqual(spike.CPUSpans[0].SelfMs, 2, 1e-6) {
			t.Fatalf("spike cpu spans = %+v", spike.CPUSpans)
		}

		frame1 := callBridgeTool[mcp.PerfFrameSpansResult](t, b, mcp.ToolPerfFrameSpans, map[string]any{"frame": 1})
		if frame1.Mode != "frame" || frame1.Frame != 1 || len(frame1.CPUSpans) != 3 || len(frame1.GPUPasses) != 2 {
			t.Fatalf("frame1 = %+v", frame1)
		}
		if frame1.GPUPasses[0].Name != "shadows" || frame1.GPUPasses[0].DrawCalls != 10 {
			t.Fatalf("frame1 gpu[0] = %+v", frame1.GPUPasses[0])
		}

		// Validation errors.
		if _, err := b.CallTool(context.Background(), mcp.ToolPerfFrameSpans, json.RawMessage(`{"frame":-1}`)); err == nil {
			t.Fatal("expected error for negative frame")
		}
		if _, err := b.CallTool(context.Background(), mcp.ToolPerfFrameSpans, json.RawMessage(`{"mode":"bogus"}`)); err == nil {
			t.Fatal("expected error for invalid mode")
		}
		if _, err := b.CallTool(context.Background(), mcp.ToolPerfFrameSpans, json.RawMessage(`{"unknown":1}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("unknown field err = %v", err)
		}
	})
}

func TestPerfMemoryAssetsTool(t *testing.T) {
	t.Run("UnconfiguredReturnsStructuredEmpty", func(t *testing.T) {
		b := mcp.New(mcp.Config{})
		res := callBridgeTool[mcp.PerfMemoryAssetsResult](t, b, mcp.ToolPerfMemoryAssets, nil)
		if res.Configured || len(res.Assets) != 0 || res.TotalBytes != 0 {
			t.Fatalf("unconfigured memory assets = %+v", res)
		}
	})

	t.Run("FilteringSortingAndTotals", func(t *testing.T) {
		mem := gamedebug.NewMemoryTracker()
		mem.SetTotalBudget(10 << 20)
		mem.Track("level1", "skybox.png", gamedebug.AssetImage, 4<<20)
		mem.Track("level1", "hero.atlas", gamedebug.AssetAtlas, 1<<20)
		mem.Track("audio", "theme.pcm", gamedebug.AssetAudio, 2<<20)
		mem.Track("ui", "ui.ttf", gamedebug.AssetOther, 512<<10)

		b := mcp.New(mcp.Config{Memory: mem})

		all := callBridgeTool[mcp.PerfMemoryAssetsResult](t, b, mcp.ToolPerfMemoryAssets, nil)
		if !all.Configured || all.TotalAssets != 4 || all.MatchedAssets != 4 || len(all.Assets) != 4 {
			t.Fatalf("all = %+v", all)
		}
		if all.VRAMBytes != 5<<20 || all.RAMBytes != (2<<20)+(512<<10) {
			t.Fatalf("vram=%d ram=%d", all.VRAMBytes, all.RAMBytes)
		}
		// Default sort is bytes desc.
		if all.Assets[0].Name != "skybox.png" || all.Assets[1].Name != "theme.pcm" || all.Assets[2].Name != "hero.atlas" || all.Assets[3].Name != "ui.ttf" {
			t.Fatalf("default order = %+v", all.Assets)
		}
		if !(all.Assets[0].Share > 50) {
			t.Fatalf("expected skybox share > 50%%, got %.2f", all.Assets[0].Share)
		}

		// Sort by name asc.
		byName := callBridgeTool[mcp.PerfMemoryAssetsResult](t, b, mcp.ToolPerfMemoryAssets, map[string]any{"sort": "name"})
		if byName.Desc || byName.Assets[0].Name != "hero.atlas" || byName.Assets[3].Name != "ui.ttf" {
			t.Fatalf("byName = %+v", byName.Assets)
		}

		// Filter by group + query + limit.
		filtered := callBridgeTool[mcp.PerfMemoryAssetsResult](t, b, mcp.ToolPerfMemoryAssets, map[string]any{
			"group": "level1",
			"query": "sky",
			"limit": 1,
		})
		if filtered.MatchedAssets != 1 || len(filtered.Assets) != 1 || filtered.Assets[0].Name != "skybox.png" {
			t.Fatalf("filtered = %+v", filtered)
		}

		// Filter by domain.
		ramOnly := callBridgeTool[mcp.PerfMemoryAssetsResult](t, b, mcp.ToolPerfMemoryAssets, map[string]any{"domain": "ram"})
		if ramOnly.MatchedAssets != 2 {
			t.Fatalf("ramOnly = %+v", ramOnly)
		}

		// Validation errors.
		if _, err := b.CallTool(context.Background(), mcp.ToolPerfMemoryAssets, json.RawMessage(`{"sort":"invalid"}`)); err == nil {
			t.Fatal("expected error for invalid sort")
		}
		if _, err := b.CallTool(context.Background(), mcp.ToolPerfMemoryAssets, json.RawMessage(`{"kind":"invalid"}`)); err == nil {
			t.Fatal("expected error for invalid kind")
		}
		if _, err := b.CallTool(context.Background(), mcp.ToolPerfMemoryAssets, json.RawMessage(`{"limit":-1}`)); err == nil {
			t.Fatal("expected error for negative limit")
		}
	})
}

func TestAISnapshotTool(t *testing.T) {
	t.Run("UnconfiguredReturnsStructuredEmpty", func(t *testing.T) {
		b := mcp.New(mcp.Config{})
		res := callBridgeTool[mcp.AISnapshotResult](t, b, mcp.ToolAISnapshot, nil)
		if res.Configured || len(res.Agents) != 0 {
			t.Fatalf("unconfigured ai snapshot = %+v", res)
		}
	})

	t.Run("BehaviorTreeMachineAndBlackboard", func(t *testing.T) {
		bb := ai.NewBlackboard()
		bb.SetBool("alert", true)
		bb.SetInt("hp", 80)

		root := ai.Selector(
			ai.Named("patrol", ai.Action(func(time.Duration) ai.Status { return ai.StatusRunning })),
		)
		ins := ai.NewBTInspector(root)
		root.Tick(16 * time.Millisecond)

		fsm := flow.NewMachine("idle")
		fsm.AddState("idle", flow.State{})
		fsm.AddState("chase", flow.State{})
		fsm.AddNamedTransition("spotted", "idle", "chase", func() bool { return true })
		fsm.Update(16 * time.Millisecond)

		snap1 := gamedebug.BehaviorTreeBlackboardSnapshot("guard-1", ins, bb)
		snap1.Machine = gamedebug.StateMachineSnapshot("guard-1", fsm).Machine
		snap2 := gamedebug.StateMachineSnapshot("boss", fsm)

		ov := gamedebug.New(gamedebug.Options{
			AIs: func() []gamedebug.AISnapshot {
				return []gamedebug.AISnapshot{snap1, snap2}
			},
		})
		b := mcp.New(mcp.Config{Overlay: ov})

		all := callBridgeTool[mcp.AISnapshotResult](t, b, mcp.ToolAISnapshot, nil)
		if !all.Configured || len(all.Agents) != 2 {
			t.Fatalf("all AI = %+v", all)
		}
		g1 := all.Agents[0]
		if g1.Agent != "guard-1" || len(g1.Tree) != 2 || len(g1.ActivePath) == 0 || g1.Machine == nil || g1.Machine.Current != "chase" {
			t.Fatalf("guard-1 = %+v", g1)
		}
		if len(g1.Blackboard) != 2 || g1.Blackboard[0].Key != "alert" || g1.Blackboard[0].Value != "true" {
			t.Fatalf("guard-1 blackboard = %+v", g1.Blackboard)
		}

		// Filter to one agent.
		one := callBridgeTool[mcp.AISnapshotResult](t, b, mcp.ToolAISnapshot, map[string]any{"agent": "boss"})
		if len(one.Agents) != 1 || one.Agents[0].Agent != "boss" {
			t.Fatalf("filtered AI = %+v", one)
		}
	})
}

func TestNetSnapshotTool(t *testing.T) {
	t.Run("UnconfiguredReturnsStructuredEmpty", func(t *testing.T) {
		b := mcp.New(mcp.Config{})
		res := callBridgeTool[mcp.NetSnapshotResult](t, b, mcp.ToolNetSnapshot, nil)
		if res.Configured || len(res.Peers) != 0 || len(res.Channels) != 0 {
			t.Fatalf("unconfigured net snapshot = %+v", res)
		}
	})

	t.Run("PeersChannelsInboxReplicationAndMonitors", func(t *testing.T) {
		mons := gamedebug.NewMonitors(10)
		mons.Add(gamedebug.MonitorNameNetSnapshotsSent, "count", func() float64 { return 42 })
		mons.Add(gamedebug.MonitorNameNetRollbacks, "count", func() float64 { return 3 })
		mons.Sample()

		b := mcp.New(mcp.Config{
			Monitors: mons,
			NetFunc: func() gamedebug.NetSnapshot {
				return gamedebug.NetSnapshot{
					Inbox: gamedebug.NetInboxStats{
						Reliable:          2,
						Unreliable:        5,
						UnreliableDropped: 1,
					},
					Channels: []gamedebug.NetChannelStats{
						{
							Channel:         gamedebug.NetChannelReliableOrdered,
							BytesPerSec:     2400,
							PacketsPerSec:   30,
							SendBytesPerSec: 1600,
							RecvBytesPerSec: 800,
						},
					},
					Peers: []gamedebug.NetPeerStats{
						{
							Peer:            1,
							State:           "connected",
							BytesPerSec:     2400,
							SendBytesPerSec: 1600,
							RecvBytesPerSec: 800,
							PacketsPerSec:   30,
							HasLink:         true,
							Link: gamedebug.NetLinkStats{
								RTT:    32 * time.Millisecond,
								RTTVar: 4 * time.Millisecond,
								Loss:   0.015,
							},
						},
						{
							Peer:        2,
							BytesPerSec: math.NaN(),
						},
					},
					Recent: []gamedebug.NetMessageEvent{
						{Dir: gamedebug.NetCaptureSend, Peer: 1, Channel: gamedebug.NetChannelReliableOrdered, Type: "replication.delta", Bytes: 128},
						{Dir: gamedebug.NetCaptureRecv, Peer: 1, Channel: gamedebug.NetChannelUnreliable, Type: "input.frame", Bytes: 32},
					},
					Replication: &gamedebug.NetReplicationStats{
						Entities:   18,
						DeltasSent: 250,
					},
				}
			},
		})

		res := callBridgeTool[mcp.NetSnapshotResult](t, b, mcp.ToolNetSnapshot, map[string]any{"recent_limit": 1})
		if !res.Configured || len(res.Peers) != 2 || len(res.Channels) != 1 || len(res.Recent) != 1 {
			t.Fatalf("net snapshot = %+v", res)
		}
		if res.Peers[0].ID != 1 || res.Peers[0].State != "connected" || !approxEqual(res.Peers[0].RTTMs, 32, 1e-6) || !approxEqual(res.Peers[0].LossPct, 1.5, 1e-6) {
			t.Fatalf("peer[0] = %+v", res.Peers[0])
		}
		if res.Peers[1].BytesPerSec != 0 {
			t.Fatalf("expected NaN sanitized to 0, got %v", res.Peers[1].BytesPerSec)
		}
		if res.Replication.Entities != 18 || res.Replication.DeltasSent != 250 || res.Replication.SnapshotsSent != 42 || res.Replication.Rollbacks != 3 {
			t.Fatalf("replication = %+v", res.Replication)
		}
		if res.Recent[0].Type != "input.frame" {
			t.Fatalf("recent[0] = %+v, want latest input.frame", res.Recent[0])
		}

		if _, err := b.CallTool(context.Background(), mcp.ToolNetSnapshot, json.RawMessage(`{"recent_limit":-1}`)); err == nil {
			t.Fatal("expected error for negative recent_limit")
		}
	})

	t.Run("DeterministicSortingAndHasLinkGuard", func(t *testing.T) {
		b := mcp.New(mcp.Config{
			AIsFunc: func() []gamedebug.AISnapshot {
				return []gamedebug.AISnapshot{{
					Agent: "guard",
					Blackboard: []gamedebug.AIBlackboardEntry{
						{Key: "z_key", Kind: "int", Value: "1"},
						{Key: "a_key", Kind: "bool", Value: "true"},
					},
				}}
			},
			NetFunc: func() gamedebug.NetSnapshot {
				return gamedebug.NetSnapshot{
					Channels: []gamedebug.NetChannelStats{
						{Channel: gamedebug.NetChannelUnreliable, BytesPerSec: 100},
						{Channel: gamedebug.NetChannelReliableOrdered, BytesPerSec: 200},
					},
					Peers: []gamedebug.NetPeerStats{
						{
							Peer:    9,
							HasLink: false,
							Link: gamedebug.NetLinkStats{
								BytesSent:   999,
								BytesRecv:   888,
								PacketsSent: 77,
								PacketsRecv: 66,
								SendRate:    55,
								QueuedBytes: 44,
							},
						},
						{Peer: 2, HasLink: true, Link: gamedebug.NetLinkStats{BytesSent: 123}},
					},
				}
			},
		})

		aiRes := callBridgeTool[mcp.AISnapshotResult](t, b, mcp.ToolAISnapshot, nil)
		if len(aiRes.Agents) != 1 || len(aiRes.Agents[0].Blackboard) != 2 ||
			aiRes.Agents[0].Blackboard[0].Key != "a_key" || aiRes.Agents[0].Blackboard[1].Key != "z_key" {
			t.Fatalf("Blackboard not sorted deterministically: %+v", aiRes.Agents)
		}

		netRes := callBridgeTool[mcp.NetSnapshotResult](t, b, mcp.ToolNetSnapshot, nil)
		if len(netRes.Peers) != 2 || netRes.Peers[0].ID != 2 || netRes.Peers[1].ID != 9 {
			t.Fatalf("Peers not sorted by ID: %+v", netRes.Peers)
		}
		if netRes.Peers[1].BytesSent != 0 || netRes.Peers[1].BytesRecv != 0 ||
			netRes.Peers[1].PacketsSent != 0 || netRes.Peers[1].PacketsRecv != 0 ||
			netRes.Peers[1].SendRate != 0 || netRes.Peers[1].QueuedBytes != 0 {
			t.Fatalf("Peer with HasLink=false leaked Link counters: %+v", netRes.Peers[1])
		}
		if len(netRes.Channels) != 2 || netRes.Channels[0].Channel >= netRes.Channels[1].Channel {
			t.Fatalf("Channels not sorted by name: %+v", netRes.Channels)
		}
	})

	t.Run("RenderStatsPassDurationClamped", func(t *testing.T) {
		now := time.Unix(5000, 0)
		prof := gamedebug.NewProfiler(16)
		prof.SetNow(func() time.Time { return now })
		prof.BeginFrame()
		tok := prof.Begin("root")
		now = now.Add(2 * time.Millisecond)
		prof.End(tok)
		prof.EndFrame()

		b := mcp.New(mcp.Config{
			Profiler: prof,
			RenderStatsFunc: func() mcp.PerfRender3DStats {
				return mcp.PerfRender3DStats{
					Passes: []mcp.PerfPassTime{{Label: "huge", DurationMs: 1e20}},
				}
			},
		})
		res := callBridgeTool[mcp.PerfFrameSpansResult](t, b, mcp.ToolPerfFrameSpans, map[string]any{"mode": "latest"})
		if len(res.GPUPasses) != 1 || res.GPUPasses[0].DurationNs <= 0 {
			t.Fatalf("huge pass duration overflowed int64: %+v", res.GPUPasses)
		}
	})
}
