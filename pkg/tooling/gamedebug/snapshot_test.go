//go:build !release

package gamedebug_test

import (
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

func TestProfilerFrameSpansNestedSelfAndSpike(t *testing.T) {
	now := time.Unix(4000, 0)
	p := gamedebug.NewProfiler(60)
	p.SetNow(func() time.Time { return now })

	// Frame 1 (5 ms total): frame -> physics (2 ms), render (2 ms) + 1 ms self, GPU shadows (1 ms) + opaque (2 ms)
	p.BeginFrame()
	tFrame := p.Begin("frame")
	tPhys := p.Begin("physics")
	now = now.Add(2 * time.Millisecond)
	p.End(tPhys)
	now = now.Add(1 * time.Millisecond) // self time in "frame"
	tRender := p.Begin("render")
	tCull := p.Begin("cull")
	now = now.Add(500 * time.Microsecond)
	p.End(tCull)
	now = now.Add(1500 * time.Microsecond)
	p.End(tRender)
	p.RecordGPUPassWithDraws("shadows", 1*time.Millisecond, 12)
	p.RecordGPUPassWithDraws("opaque", 2*time.Millisecond, 48)
	p.End(tFrame)
	p.EndFrame()

	// Frame 2 (20 ms spike): frame -> shader_compile (18 ms) + 2 ms self
	now = now.Add(10 * time.Millisecond)
	p.BeginFrame()
	tFrame2 := p.Begin("frame")
	tSpike := p.Begin("shader_compile")
	now = now.Add(18 * time.Millisecond)
	p.End(tSpike)
	now = now.Add(2 * time.Millisecond)
	p.End(tFrame2)
	p.RecordGPUPassWithDraws("post", 4*time.Millisecond, 3)
	p.EndFrame()

	// Frame 3 (4 ms latest)
	now = now.Add(10 * time.Millisecond)
	p.BeginFrame()
	tFrame3 := p.Begin("frame")
	now = now.Add(4 * time.Millisecond)
	p.End(tFrame3)
	p.EndFrame()

	summaries := p.FrameSpanSummaries()
	if len(summaries) != 3 {
		t.Fatalf("FrameSpanSummaries len = %d, want 3", len(summaries))
	}
	if summaries[0].Frame != 1 || summaries[1].Frame != 2 || summaries[2].Frame != 3 {
		t.Fatalf("summary frame indices = %+v, want [1, 2, 3]", summaries)
	}

	// Latest (frame 0 -> frame 3).
	latest := p.FrameSpans(0)
	if latest.Frame != 3 || latest.TotalDurationNs != int64(4*time.Millisecond) || len(latest.CPUSpans) != 1 {
		t.Fatalf("latest FrameSpans = %+v, want frame 3 / 4ms / 1 span", latest)
	}

	// Spike (frame 2: 20 ms CPU + 4 ms GPU pass starting at 20 ms => 24 ms span window).
	spike := p.SpikeFrameSpans()
	if spike.Frame != 2 || spike.TotalDurationNs != int64(24*time.Millisecond) {
		t.Fatalf("SpikeFrameSpans = frame %d dur %d, want frame 2 dur %d", spike.Frame, spike.TotalDurationNs, 24*time.Millisecond)
	}
	if len(spike.CPUSpans) != 2 || spike.CPUSpans[0].Name != "frame" || spike.CPUSpans[0].SelfNs != int64(2*time.Millisecond) {
		t.Fatalf("spike CPU spans = %+v", spike.CPUSpans)
	}

	// Explicit frame 1 nested CPU + GPU spans.
	f1 := p.FrameSpans(1)
	if f1.Frame != 1 || len(f1.CPUSpans) != 4 || len(f1.GPUPasses) != 2 {
		t.Fatalf("frame 1 = frame=%d cpu=%d gpu=%d, want 1, 4, 2", f1.Frame, len(f1.CPUSpans), len(f1.GPUPasses))
	}
	// Check frame (depth 0): dur 5ms, self 1ms (5 - 2 - 2).
	if f1.CPUSpans[0].Name != "frame" || f1.CPUSpans[0].Depth != 0 || f1.CPUSpans[0].DurationNs != int64(5*time.Millisecond) || f1.CPUSpans[0].SelfNs != int64(1*time.Millisecond) {
		t.Fatalf("frame span = %+v, want dur=5ms self=1ms", f1.CPUSpans[0])
	}
	// Check render (depth 1): dur 2ms, self 1.5ms (2 - 0.5 cull).
	foundRender := false
	for _, s := range f1.CPUSpans {
		if s.Name == "render" {
			foundRender = true
			if s.Depth != 1 || s.DurationNs != int64(2*time.Millisecond) || s.SelfNs != int64(1500*time.Microsecond) {
				t.Fatalf("render span = %+v, want depth=1 dur=2ms self=1.5ms", s)
			}
		}
	}
	if !foundRender {
		t.Fatalf("render span not found in %+v", f1.CPUSpans)
	}
	if f1.GPUPasses[0].Name != "shadows" || f1.GPUPasses[0].DrawCalls != 12 || f1.GPUPasses[1].Name != "opaque" || f1.GPUPasses[1].DrawCalls != 48 {
		t.Fatalf("GPU passes = %+v", f1.GPUPasses)
	}

	// Mutating returned slices does not mutate internal ring buffer.
	f1.CPUSpans[0].Name = "mutated"
	f1Again := p.FrameSpans(1)
	if f1Again.CPUSpans[0].Name != "frame" {
		t.Fatalf("internal ring mutated: got %q", f1Again.CPUSpans[0].Name)
	}
}

func TestMemoryTrackerAssetsBreakdownAndOrder(t *testing.T) {
	m := gamedebug.NewMemoryTracker()
	m.Track("audio", "bgm.pcm", gamedebug.AssetAudio, 512<<10)
	m.Track("level1", "skybox.png", gamedebug.AssetImage, 4<<20)
	m.Track("level1", "sprites.atlas", gamedebug.AssetAtlas, 1<<20)
	m.Track("level1", "boss.glb", gamedebug.AssetOther, 2<<20)
	m.Track("ui", "font.ttf", gamedebug.AssetOther, 512<<10)

	assets := m.Assets()
	if len(assets) != 5 {
		t.Fatalf("Assets() len = %d, want 5", len(assets))
	}
	// Sorted descending by Bytes, tie-breaking by Group then Name.
	if assets[0].Name != "skybox.png" || assets[0].Domain != gamedebug.MemoryDomainVRAM {
		t.Fatalf("assets[0] = %+v, want skybox.png VRAM", assets[0])
	}
	if assets[1].Name != "boss.glb" || assets[1].Domain != gamedebug.MemoryDomainVRAM {
		t.Fatalf("assets[1] = %+v, want boss.glb VRAM", assets[1])
	}
	if assets[2].Name != "sprites.atlas" || assets[2].Domain != gamedebug.MemoryDomainVRAM {
		t.Fatalf("assets[2] = %+v, want sprites.atlas VRAM", assets[2])
	}
	// Tie between audio/bgm.pcm (512 KiB) and ui/font.ttf (512 KiB): "audio" < "ui".
	if assets[3].Group != "audio" || assets[3].Name != "bgm.pcm" || assets[3].Domain != gamedebug.MemoryDomainRAM {
		t.Fatalf("assets[3] = %+v, want audio/bgm.pcm RAM", assets[3])
	}
	if assets[4].Group != "ui" || assets[4].Name != "font.ttf" || assets[4].Domain != gamedebug.MemoryDomainRAM {
		t.Fatalf("assets[4] = %+v, want ui/font.ttf RAM", assets[4])
	}
}

func TestOverlayAINetDeepCopyAndConcurrency(t *testing.T) {
	bb := ai.NewBlackboard()
	bb.SetBool("alert", true)
	bb.SetInt("ammo", 12)
	bb.SetString("target", "player")
	bb.SetVec2("pos", math2d.Vec2{X: 10, Y: 20})

	root := ai.Selector(
		ai.Named("chase", ai.Action(func(time.Duration) ai.Status { return ai.StatusRunning })),
	)
	ins := ai.NewBTInspector(root)
	root.Tick(16 * time.Millisecond)

	fsm := flow.NewMachine("patrol")
	fsm.AddState("patrol", flow.State{})
	fsm.AddState("alert", flow.State{})
	fsm.AddNamedTransition("saw_player", "patrol", "alert", func() bool { return true })
	fsm.Update(16 * time.Millisecond)

	snap := gamedebug.BehaviorTreeBlackboardSnapshot("guard-1", ins, bb)
	fsmSnap := gamedebug.StateMachineSnapshot("guard-1", fsm)
	snap.Machine = fsmSnap.Machine

	if len(snap.Blackboard) != 4 || snap.Blackboard[0].Key != "alert" || snap.Blackboard[0].Value != "true" {
		t.Fatalf("Blackboard snapshot = %+v", snap.Blackboard)
	}

	ov := gamedebug.New(gamedebug.Options{})
	if ov.HasAI() || ov.HasNet() {
		t.Fatal("expected HasAI/HasNet false initially")
	}
	ov.SetAIs([]gamedebug.AISnapshot{snap})
	if !ov.HasAI() {
		t.Fatal("expected HasAI true after SetAIs")
	}

	netSnap := gamedebug.NetSnapshot{
		Peers: []gamedebug.NetPeerStats{{Peer: 1, State: "connected", BytesPerSec: 1024, HasLink: true, Link: gamedebug.NetLinkStats{RTT: 25 * time.Millisecond, Loss: 0.02}}},
		Replication: &gamedebug.NetReplicationStats{
			Entities:      14,
			SnapshotsSent: 100,
			DeltasSent:    450,
		},
	}
	ov.SetNet(netSnap)
	if !ov.HasNet() {
		t.Fatal("expected HasNet true after SetNet")
	}

	// Mutating returned snapshots must not alias internal overlay buffers.
	gotAI := ov.AISnapshots()
	gotAI[0].Blackboard[0].Value = "mutated"
	if ov.AISnapshots()[0].Blackboard[0].Value != "true" {
		t.Fatal("AISnapshots aliased internal blackboard slice")
	}

	gotNet := ov.NetSnapshot()
	gotNet.Peers[0].BytesPerSec = 99999
	gotNet.Replication.Entities = 999
	checkNet := ov.NetSnapshot()
	if checkNet.Peers[0].BytesPerSec != 1024 || checkNet.Replication.Entities != 14 {
		t.Fatalf("NetSnapshot aliased internal state: %+v", checkNet)
	}

	// Concurrent reads and writes must be race-free.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			ov.SetAI(snap)
			ov.SetNet(netSnap)
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			_ = ov.AISnapshots()
			_ = ov.NetSnapshot()
		}
	}()
	wg.Wait()
}
