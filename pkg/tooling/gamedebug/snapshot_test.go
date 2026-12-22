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

func TestOverlaySetAIsUpdatesAndClearsAISnapshot(t *testing.T) {
	ov := gamedebug.New(gamedebug.Options{})
	ov.SetAIs([]gamedebug.AISnapshot{{Agent: "guard-1"}, {Agent: "boss"}})
	if !ov.HasAI() || ov.AISnapshot().Agent != "guard-1" {
		t.Fatalf("after first SetAIs: has=%v snap=%+v", ov.HasAI(), ov.AISnapshot())
	}

	// Updating SetAIs must refresh AISnapshot() instead of leaving stale guard-1 frozen.
	ov.SetAIs([]gamedebug.AISnapshot{{Agent: "scout-2"}})
	if !ov.HasAI() || ov.AISnapshot().Agent != "scout-2" {
		t.Fatalf("after second SetAIs: has=%v snap=%+v", ov.HasAI(), ov.AISnapshot())
	}
	if snaps := ov.AISnapshots(); len(snaps) != 1 || snaps[0].Agent != "scout-2" {
		t.Fatalf("AISnapshots after update = %+v", snaps)
	}

	// Clearing via SetAIs(nil) must clear HasAI() and AISnapshot() completely.
	ov.SetAIs(nil)
	if ov.HasAI() || ov.AISnapshot().Agent != "" || len(ov.AISnapshots()) != 0 {
		t.Fatalf("after SetAIs(nil): has=%v snap=%+v snaps=%+v", ov.HasAI(), ov.AISnapshot(), ov.AISnapshots())
	}
}

func TestProfilerEvictedSpansNoFrameCollisionAndNegativeTimestamps(t *testing.T) {
	// 1. Negative clock timestamps must compute positive frame duration accurately.
	negTime := time.Unix(-100, 0)
	pNeg := gamedebug.NewProfiler(16)
	pNeg.SetNow(func() time.Time { return negTime })
	pNeg.BeginFrame()
	tok := pNeg.Begin("update")
	negTime = negTime.Add(7 * time.Millisecond)
	pNeg.End(tok)
	pNeg.EndFrame()
	snapNeg := pNeg.FrameSpans(0)
	if snapNeg.Frame != 1 || snapNeg.TotalDurationNs != int64(7*time.Millisecond) {
		t.Fatalf("negative timestamp snapshot = %+v, want frame 1 dur 7ms", snapNeg)
	}

	// 2. Partial CPU ring eviction excludes incomplete frames instead of inflating SelfNs,
	//    and does not collide with StartRecording relative frame indices.
	now := time.Unix(2000, 0)
	p := gamedebug.NewProfiler(200)
	p.SetNow(func() time.Time { return now })

	// Frame 1: big spike with nested child.
	p.BeginFrame()
	outer := p.Begin("outer_spike")
	child := p.Begin("child")
	now = now.Add(50 * time.Millisecond)
	p.End(child)
	p.End(outer)
	p.EndFrame()

	// StartRecording at frame 2 so recording-relative frame 1 corresponds to global frame 2.
	p.StartRecording(10)
	// Emit enough CPU events across subsequent frames to overflow the 4096-event recent CPU ring
	// while frame 1 is still within the 120-frame recentFrames ring.
	for range 20 {
		p.BeginFrame()
		for range 220 {
			s := p.Begin("work")
			now = now.Add(10 * time.Microsecond)
			p.End(s)
		}
		p.EndFrame()
	}

	// Frame 1's CPU events were evicted; it must not appear in summaries, SpikeFrameSpans,
	// or fall back to recording-relative frame 1 (global frame 2).
	for _, af := range p.FrameSpanSummaries() {
		if af.Frame == 1 {
			t.Fatalf("evicted frame 1 leaked into FrameSpanSummaries: %+v", af)
		}
	}
	if got := p.FrameSpans(1); got.Frame != 0 || len(got.CPUSpans) != 0 {
		t.Fatalf("FrameSpans(1) after eviction = %+v, want Frame 0 and no spans", got)
	}
	if spike := p.SpikeFrameSpans(); spike.Frame == 1 {
		t.Fatalf("SpikeFrameSpans picked evicted frame 1: %+v", spike)
	}
}

func TestProfilerRecordedFramesUseCompletedFrameNumbers(t *testing.T) {
	now := time.Unix(5000, 0)
	p := gamedebug.NewProfiler(300)
	p.SetNow(func() time.Time { return now })
	frame := func(scope string, d time.Duration) {
		p.BeginFrame()
		tok := p.Begin(scope)
		now = now.Add(d)
		p.End(tok)
		p.EndFrame()
	}
	// 30 frames before the recording starts, then 60 recorded frames; frame 31 is the first recorded one.
	for range 30 {
		frame("warmup", time.Millisecond)
	}
	p.StartRecording(60)
	frame("first-recorded", 7*time.Millisecond)
	for range 59 {
		frame("steady", time.Millisecond)
	}

	// Reset empties the live ring buffer, so frames are served from the recording under their completed-frame numbers.
	p.Reset()
	sums := p.FrameSpanSummaries()
	if len(sums) != 60 || sums[0].Frame != 31 || sums[len(sums)-1].Frame != 90 {
		t.Fatalf("FrameSpanSummaries after Reset: len %d, first %+v", len(sums), sums[0])
	}
	snap := p.FrameSpans(31)
	if snap.Frame != 31 || len(snap.CPUSpans) != 1 || snap.CPUSpans[0].Name != "first-recorded" || snap.CPUSpans[0].Frame != 31 {
		t.Fatalf("FrameSpans(31) = frame %d spans %+v, want frame 31 with first-recorded", snap.Frame, snap.CPUSpans)
	}
	// Frame 1 predates the recording, so nothing is returned instead of recorded frame 1.
	if old := p.FrameSpans(1); old.Frame != 0 || len(old.CPUSpans) != 0 {
		t.Fatalf("FrameSpans(1) = frame %d spans %+v, want empty", old.Frame, old.CPUSpans)
	}
	if spike := p.SpikeFrameSpans(); spike.Frame != 31 {
		t.Fatalf("SpikeFrameSpans after Reset = frame %d, want 31", spike.Frame)
	}
}
