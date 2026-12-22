package editor_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestProfilerFlamegraphAndMemoryAssetsTableOverMCP(t *testing.T) {
	now := time.Unix(30000, 0)
	prof := gamedebug.NewProfiler(60)
	prof.SetNow(func() time.Time { return now })

	mem := gamedebug.NewMemoryTracker()
	mem.SetTotalBudget(16 << 20)
	mem.Track("level_01", "skybox_4k.png", gamedebug.AssetImage, 8<<20)
	mem.Track("level_01", "hero.atlas", gamedebug.AssetAtlas, 2<<20)
	mem.Track("audio", "boss_theme.pcm", gamedebug.AssetAudio, 4<<20)
	mem.Track("ui", "hud.ttf", gamedebug.AssetOther, 512<<10)

	overlay := gamedebug.New(gamedebug.Options{
		Profiler: prof,
		Memory:   mem,
	})

	// Frame 1: normal 5 ms frame with nested CPU scopes + GPU passes.
	prof.BeginFrame()
	f1 := prof.Begin("frame")
	u1 := prof.Begin("update")
	p1 := prof.Begin("physics")
	now = now.Add(2 * time.Millisecond)
	prof.End(p1)
	now = now.Add(500 * time.Microsecond)
	prof.End(u1)
	r1 := prof.Begin("render")
	now = now.Add(2500 * time.Microsecond)
	prof.End(r1)
	prof.RecordGPUPassWithDraws("shadows", 1200*time.Microsecond, 18)
	prof.RecordGPUPassWithDraws("opaque", 2100*time.Microsecond, 64)
	prof.End(f1)
	prof.EndFrame()
	overlay.RecordFrame(5*time.Millisecond, 2500*time.Microsecond, 2500*time.Microsecond)

	// Frame 2: 24 ms spike frame.
	now = now.Add(10 * time.Millisecond)
	prof.BeginFrame()
	f2 := prof.Begin("frame")
	sp := prof.Begin("compile_pipeline")
	now = now.Add(20 * time.Millisecond)
	prof.End(sp)
	now = now.Add(2 * time.Millisecond)
	prof.End(f2)
	prof.RecordGPUPassWithDraws("post_bloom", 2*time.Millisecond, 4)
	prof.EndFrame()
	overlay.NoteFrameCause("compile_pipeline")
	overlay.RecordFrame(24*time.Millisecond, 22*time.Millisecond, 2*time.Millisecond)

	// Frame 3: 4 ms latest frame.
	now = now.Add(10 * time.Millisecond)
	prof.BeginFrame()
	f3 := prof.Begin("frame")
	now = now.Add(4 * time.Millisecond)
	prof.End(f3)
	prof.EndFrame()
	overlay.RecordFrame(4*time.Millisecond, 2*time.Millisecond, 2*time.Millisecond)

	bridge := gamemcp.New(gamemcp.Config{Overlay: overlay})
	transport := startFixturePerfMCPServer(t, bridge)
	client, err := editor.ConnectProfilerMCP(context.Background(), transport)
	if err != nil {
		t.Fatalf("ConnectProfilerMCP: %v", err)
	}

	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	ed.ConnectProfiler(client)
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}
	ed.SetProfilerOpen(true)
	app.Settle()

	// Switch to Flamegraph tab and load Spike frame.
	app.Press("id:profiler-tab-flamegraph")
	app.Settle()
	if !app.Exists("id:profiler-flamegraph-panel") {
		t.Fatal("expected profiler-flamegraph-panel mounted")
	}

	if _, err := ed.SelectProfilerSpikeFrame(context.Background()); err != nil {
		t.Fatalf("SelectProfilerSpikeFrame: %v", err)
	}
	app.Settle()

	snap := ed.ProfilerSnapshot()
	if snap.FlameSpans == nil || snap.FlameSpans.Frame != 2 {
		t.Fatalf("expected spike frame 2, got %+v", snap.FlameSpans)
	}
	flameTitle := allText(app.Find("id:profiler-flame-title"))
	if !strings.Contains(flameTitle, "#2") {
		t.Fatalf("flame title = %q, want frame #2", flameTitle)
	}

	// Select CPU span index 1 ("compile_pipeline") and verify inspector readout.
	ed.SetProfilerFlameSelected(&editor.ProfilerFlameSpanSelection{Track: "cpu", Index: 1})
	app.Settle()
	inspText := allText(app.Find("id:profiler-flame-inspector"))
	for _, want := range []string{"CPU", "compile_pipeline", "20.000 ms", "depth 1"} {
		if !strings.Contains(inspText, want) {
			t.Fatalf("flame inspector CPU text = %q, missing %q", inspText, want)
		}
	}

	// Select GPU pass index 0 ("post_bloom") and verify GPU inspector readout.
	ed.SetProfilerFlameSelected(&editor.ProfilerFlameSpanSelection{Track: "gpu", Index: 0})
	app.Settle()
	gpuInsp := allText(app.Find("id:profiler-flame-inspector"))
	for _, want := range []string{"GPU", "post_bloom", "2.000 ms", "4 draws"} {
		if !strings.Contains(gpuInsp, want) {
			t.Fatalf("flame inspector GPU text = %q, missing %q", gpuInsp, want)
		}
	}

	// Select frame 1 explicitly and verify nested CPU + GPU spans.
	if _, err := ed.SelectProfilerFlameFrame(context.Background(), 1); err != nil {
		t.Fatalf("SelectProfilerFlameFrame(1): %v", err)
	}
	app.Settle()
	snap = ed.ProfilerSnapshot()
	if snap.FlameSpans == nil || snap.FlameSpans.Frame != 1 || len(snap.FlameSpans.CPUSpans) != 4 || len(snap.FlameSpans.GPUPasses) != 2 {
		t.Fatalf("frame 1 spans = %+v", snap.FlameSpans)
	}

	// Switch to Memory tab and verify immediate fetch populates sortable per-asset memory table.
	app.Press("id:profiler-tab-memory")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if ed.ProfilerSnapshot().MemoryAssets != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !app.Exists("id:profiler-memory-assets-panel") {
		t.Fatal("expected profiler-memory-assets-panel on Memory tab")
	}
	memText := allText(app.Find("id:profiler-memory-assets-panel"))
	for _, want := range []string{"ASSETS · 4", "skybox_4k.png", "boss_theme.pcm", "hero.atlas", "hud.ttf", "VRAM", "RAM"} {
		if !strings.Contains(memText, want) {
			t.Fatalf("memory assets panel missing %q:\n%s", want, memText)
		}
	}

	// Default sort is Bytes desc -> first row is skybox_4k.png (8 MiB).
	if row0 := allText(app.Find("id:profiler-memory-asset-0")); !strings.Contains(row0, "skybox_4k.png") {
		t.Fatalf("row0 default = %q, want skybox_4k.png", row0)
	}

	// Click Name header to sort ascending -> first row is boss_theme.pcm.
	app.Press("id:profiler-memory-sort-name")
	app.Settle()
	if row0 := allText(app.Find("id:profiler-memory-asset-0")); !strings.Contains(row0, "boss_theme.pcm") {
		t.Fatalf("row0 sorted by name = %q, want boss_theme.pcm", row0)
	}

	// Filter by audio kind chip -> only boss_theme.pcm remains.
	app.Press("id:profiler-memory-filter-audio")
	app.Settle()
	if got := ed.ProfilerSnapshot().MemoryAssets.MatchedAssets; got != 1 {
		t.Fatalf("audio filter matched %d assets, want 1", got)
	}

	// Reset filter to all and test search input via specInputField (IsTyping).
	app.Press("id:profiler-memory-filter-all")
	app.Settle()
	app.Focus("id:profiler-memory-search")
	app.Settle()
	if !ed.IsTyping() {
		t.Fatal("expected Editor.IsTyping() == true when profiler-memory-search is focused")
	}
	ed.SetProfilerMemorySearch("skybox")
	app.Settle()
	if got := ed.ProfilerSnapshot().MemoryAssets.MatchedAssets; got != 1 {
		t.Fatalf("search 'skybox' matched %d assets, want 1", got)
	}
}

func TestRemoteInspectorAIAndNetworkTabs(t *testing.T) {
	game, doc := newFixtureRemoteGame(t)

	bb := ai.NewBlackboard()
	bb.SetBool("enemy_spotted", true)
	bb.SetInt("ammo", 6)

	root := ai.Selector(
		ai.Named("engage", ai.Action(func(time.Duration) ai.Status { return ai.StatusRunning })),
	)
	btIns := ai.NewBTInspector(root)
	root.Tick(16 * time.Millisecond)

	fsm := flow.NewMachine("patrol")
	fsm.AddState("patrol", flow.State{})
	fsm.AddState("combat", flow.State{})
	fsm.AddNamedTransition("sight_trigger", "patrol", "combat", func() bool { return true })
	fsm.Update(16 * time.Millisecond)

	aiSnap := gamedebug.BehaviorTreeBlackboardSnapshot("guard-1", btIns, bb)
	aiSnap.Machine = gamedebug.StateMachineSnapshot("guard-1", fsm).Machine

	netSnap := gamedebug.NetSnapshot{
		Inbox: gamedebug.NetInboxStats{
			Reliable:          3,
			Unreliable:        12,
			UnreliableDropped: 1,
		},
		Channels: []gamedebug.NetChannelStats{
			{
				Channel:         gamedebug.NetChannelReliableOrdered,
				BytesPerSec:     4096,
				PacketsPerSec:   45,
				SendBytesPerSec: 2560,
				RecvBytesPerSec: 1536,
			},
		},
		Peers: []gamedebug.NetPeerStats{
			{
				Peer:            1,
				State:           "connected",
				BytesPerSec:     4096,
				SendBytesPerSec: 2560,
				RecvBytesPerSec: 1536,
				HasLink:         true,
				Link: gamedebug.NetLinkStats{
					RTT:    28 * time.Millisecond,
					RTTVar: 3 * time.Millisecond,
					Loss:   0.02,
				},
			},
		},
		Recent: []gamedebug.NetMessageEvent{
			{Dir: gamedebug.NetCaptureSend, Peer: 1, Channel: gamedebug.NetChannelReliableOrdered, Type: "replication.delta", Bytes: 192},
		},
		Replication: &gamedebug.NetReplicationStats{
			Entities:      24,
			SnapshotsSent: 80,
			DeltasSent:    320,
		},
	}

	bridge := gamemcp.New(gamemcp.Config{
		Scene: game.scene,
		World: game.world,
		Loop:  game.loop,
		AIsFunc: func() []gamedebug.AISnapshot {
			return []gamedebug.AISnapshot{aiSnap}
		},
		NetFunc: func() gamedebug.NetSnapshot {
			return netSnap
		},
	})

	srv := editor.NewRemoteBridgeServer(bridge, nil)
	clientTransport, serverTransport := sdkmcp.NewInMemoryTransports()
	srvSession, err := srv.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatalf("connect remote server: %v", err)
	}
	t.Cleanup(func() { _ = srvSession.Close() })

	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.RemoteRefreshInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	if err := ed.ConnectRemote(context.Background(), clientTransport); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	app.Settle()

	// On initial Entity tab, AI and Network snapshots must not be polled eagerly.
	if initSnap := ed.RemoteSnapshot(); initSnap.AI != nil || initSnap.Net != nil {
		t.Fatalf("expected AI/Net nil while on Entity tab, got ai=%+v net=%+v", initSnap.AI, initSnap.Net)
	}

	// Switch to Remote AI tab: immediate fetch triggers automatically and Net stays nil.
	app.Press("id:remote-inspector-tab-ai")
	aiDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(aiDeadline) {
		app.Settle()
		if ed.RemoteSnapshot().AI != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ed.RemoteInspectorTab() != editor.RemoteTabAI {
		t.Fatalf("RemoteInspectorTab() = %v, want AI", ed.RemoteInspectorTab())
	}
	if ed.RemoteSnapshot().Net != nil {
		t.Fatalf("expected Net still nil while on AI tab, got %+v", ed.RemoteSnapshot().Net)
	}
	if !app.Exists("id:remote-ai-panel") {
		t.Fatal("expected remote-ai-panel mounted")
	}
	aiText := allText(app.Find("id:remote-ai-panel"))
	for _, want := range []string{"guard-1", "engage", "Running", "combat", "sight_trigger", "enemy_spotted", "ammo"} {
		if !strings.Contains(aiText, want) {
			t.Fatalf("remote AI tab missing %q:\n%s", want, aiText)
		}
	}

	// Switch to Remote Network tab: immediate fetch triggers automatically and preserves AI snapshot.
	app.Press("id:remote-inspector-tab-network")
	netDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(netDeadline) {
		app.Settle()
		if ed.RemoteSnapshot().Net != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ed.RemoteInspectorTab() != editor.RemoteTabNetwork {
		t.Fatalf("RemoteInspectorTab() = %v, want Network", ed.RemoteInspectorTab())
	}
	if ed.RemoteSnapshot().AI == nil {
		t.Fatal("expected AI snapshot preserved when switching to Network tab")
	}
	if !app.Exists("id:remote-net-panel") {
		t.Fatal("expected remote-net-panel mounted")
	}
	netText := allText(app.Find("id:remote-net-panel"))
	for _, want := range []string{"peer 1", "connected", "28.0", "2.0%", "reliable-ordered", "entities 24", "deltas 320", "replication.delta"} {
		if !strings.Contains(netText, want) {
			t.Fatalf("remote Network tab missing %q:\n%s", want, netText)
		}
	}

	// Disconnect clears remote AI/Net snapshots and stops polling cleanly.
	if err := ed.DisconnectRemote(); err != nil {
		t.Fatalf("DisconnectRemote: %v", err)
	}
	app.Settle()
	after := ed.RemoteSnapshot()
	if after.Connected || after.AI != nil || after.Net != nil || after.AIError != "" || after.NetError != "" {
		t.Fatalf("after disconnect snapshot = connected:%v ai:%v net:%v aiErr:%q netErr:%q", after.Connected, after.AI, after.Net, after.AIError, after.NetError)
	}
}

func TestRemoteInspectorTransientErrorPreservesSnapshotAndSurfacesError(t *testing.T) {
	var failAI, failNet atomic.Bool
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "test-transient", Version: "1.0.0"}, nil)
	addTool := func(name string, fn func() (string, bool)) {
		srv.AddTool(&sdkmcp.Tool{
			Name:        name,
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			txt, isErr := fn()
			return &sdkmcp.CallToolResult{
				IsError: isErr,
				Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: txt}},
			}, nil
		})
	}
	addTool(gamemcp.ToolScenesList, func() (string, bool) { return `{"current":"main","scenes":[{"name":"main"}]}`, false })
	addTool(gamemcp.ToolLayersList, func() (string, bool) { return `{"layers":[]}`, false })
	addTool(gamemcp.ToolEntitiesList, func() (string, bool) { return `{"entities":[]}`, false })
	addTool(gamemcp.ToolLoopStatus, func() (string, bool) { return `{"steps":1,"paused":false}`, false })
	addTool(gamemcp.ToolAISnapshot, func() (string, bool) {
		if failAI.Load() {
			return "temporary AI rpc timeout", true
		}
		return `{"configured":true,"agents":[{"agent":"guard-1","active_path":["root"],"blackboard":[{"key":"z","kind":"int","value":"1"},{"key":"a","kind":"bool","value":"true"}]}]}`, false
	})
	addTool(gamemcp.ToolNetSnapshot, func() (string, bool) {
		if failNet.Load() {
			return "temporary Net rpc timeout", true
		}
		return `{"configured":true,"peers":[{"id":2,"label":"peer 2","state":"connected","has_link":true,"rtt_ms":12}],"channels":[]}`, false
	})

	clientTransport, serverTransport := sdkmcp.NewInMemoryTransports()
	srvSession, err := srv.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { _ = srvSession.Close() })

	ed := newTestEditor(t)
	ed.RemoteRefreshInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	if err := ed.ConnectRemote(context.Background(), clientTransport); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	if err := ed.RefreshRemote(); err != nil {
		t.Fatalf("initial RefreshRemote: %v", err)
	}
	app.Settle()

	if snap := ed.RemoteSnapshot(); snap.AI == nil || snap.Net == nil {
		t.Fatalf("expected AI and Net populated after explicit RefreshRemote, got ai=%+v net=%+v", snap.AI, snap.Net)
	}

	// Simulate transient RPC failure on both AI and Net during next refresh:
	// prior snapshots must stay intact while AIError and NetError surface in UI.
	failAI.Store(true)
	failNet.Store(true)
	if err := ed.RefreshRemote(); err != nil {
		t.Fatalf("RefreshRemote under AI/Net transient failure returned unexpected error: %v", err)
	}
	app.Settle()

	snap := ed.RemoteSnapshot()
	if snap.AI == nil || len(snap.AI.Agents) != 1 || snap.AI.Agents[0].Agent != "guard-1" {
		t.Fatalf("transient AI error wiped previous AI snapshot: %+v", snap.AI)
	}
	if !strings.Contains(snap.AIError, "temporary AI rpc timeout") {
		t.Fatalf("AIError = %q, want temporary AI rpc timeout", snap.AIError)
	}
	if snap.Net == nil || len(snap.Net.Peers) != 1 || snap.Net.Peers[0].ID != 2 {
		t.Fatalf("transient Net error wiped previous Net snapshot: %+v", snap.Net)
	}
	if !strings.Contains(snap.NetError, "temporary Net rpc timeout") {
		t.Fatalf("NetError = %q, want temporary Net rpc timeout", snap.NetError)
	}

	ed.SetRemoteInspectorTab(editor.RemoteTabAI)
	app.Settle()
	if !app.Exists("id:remote-ai-error") {
		t.Fatal("expected remote-ai-error rendered on AI tab")
	}
	ed.SetRemoteInspectorTab(editor.RemoteTabNetwork)
	app.Settle()
	if !app.Exists("id:remote-net-error") {
		t.Fatal("expected remote-net-error rendered on Network tab")
	}
}
