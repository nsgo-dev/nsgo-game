//go:build !release

package gamedebug

import (
	"bytes"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestMonitorsSampleChronologicalRing(t *testing.T) {
	value := 1.0
	m := NewMonitors(2)
	m.Add("entities", "count", func() float64 { return value })
	if m.Len() != 1 {
		t.Fatalf("Len = %d, want 1", m.Len())
	}
	m.Sample()
	value = 2
	m.Sample()
	value = 3
	m.Sample()
	series := m.Series()
	if len(series) != 1 || series[0].Name != "entities" || series[0].Unit != "count" {
		t.Fatalf("Series = %+v", series)
	}
	if series[0].Latest != 3 || len(series[0].Samples) != 2 || series[0].Samples[0] != 2 || series[0].Samples[1] != 3 {
		t.Fatalf("samples = %+v, want [2 3] latest 3", series[0])
	}
	got, ok := m.Get("entities")
	if !ok || got.Latest != 3 || len(got.Samples) != 2 || got.Samples[0] != 2 || got.Samples[1] != 3 {
		t.Fatalf("Get(entities) = (%+v, %v)", got, ok)
	}
	if _, ok := m.Get("missing"); ok {
		t.Fatal("Get(missing) = true, want false")
	}
}

func TestMonitorsReplaceAndReset(t *testing.T) {
	m := NewMonitors(4)
	m.Add("fps", "hz", func() float64 { return 60 })
	m.Add("fps", "frames/s", func() float64 { return 30 })
	m.Sample()
	series := m.Series()
	if len(series) != 1 || series[0].Unit != "frames/s" || series[0].Latest != 30 {
		t.Fatalf("replaced monitor = %+v", series)
	}
	m.Reset()
	if got := m.Series()[0].Samples; len(got) != 0 {
		t.Fatalf("samples after Reset = %v, want empty", got)
	}
}

func TestOverlayOwnsAndSamplesMonitors(t *testing.T) {
	// Overlay owns a Monitors registry even when Options.Monitors is omitted.
	o := New(Options{})
	m := o.Monitors()
	if m == nil {
		t.Fatal("Overlay.Monitors() = nil, want owned registry")
	}
	count := 1.0
	m.Add("game/count", "count", func() float64 { return count })
	o.RecordFrame(0, 0, 0)
	count = 4
	o.RecordFrame(0, 0, 0)
	got, ok := m.Get("game/count")
	if !ok || got.Latest != 4 || len(got.Samples) != 2 || got.Samples[0] != 1 || got.Samples[1] != 4 {
		t.Fatalf("overlay monitor = (%+v, %v), want [1 4]", got, ok)
	}
}

func TestMonitorsSampleZeroAllocs(t *testing.T) {
	m := NewMonitors(16)
	val := 42.0
	m.Add("game/enemies_alive", "count", func() float64 { return val })

	world := entities.NewWorld()
	world.Spawn()
	MonitorEntities(m, world)

	em := &particles.Emitter{
		MaxParticles: 16,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
	}
	em.Burst(5)
	emitterList := []*particles.Emitter{em}
	MonitorParticles(m, func() []*particles.Emitter { return emitterList })

	pw := &physics.World{}
	pw.Add(&physics.Body{})
	pw.AddTrigger(&physics.Trigger{})
	MonitorPhysics(m, pw)

	rw := &physics.RigidWorld{}
	rw.AddBody(&physics.RigidBody{Mass: 1})
	MonitorRigidPhysics(m, rw)

	p3d := physics3d.NewWorld()
	p3d.AddBody(physics3d.Body{Mass: 1})
	MonitorPhysics3D(m, p3d)

	repl := netplay.ReplicationStats{
		BytesSent:         1024,
		PacketsSent:       12,
		SnapshotsSent:     6,
		AvgBytesPerTick:   64,
		SnapshotsDeferred: 1,
	}
	MonitorNet(m, func() netplay.ReplicationStats { return repl })

	nm := NewNetMonitor(8)
	nm.ObserveSend(1, netplay.ChannelReliableOrdered, make([]byte, 100))
	nm.SampleFrame(time.Second / 60)
	MonitorNetBandwidth(m, nm)

	rb := netplay.RollbackStats{
		Rollbacks:        3,
		MaxRollbackDepth: 2,
		Mispredictions:   4,
		Desyncs:          0,
	}
	MonitorRollback(m, func() netplay.RollbackStats { return rb })

	// Warm up once, then verify steady-state sampling allocates nothing.
	m.Sample()
	AssertZeroAllocs(t, 200, func() {
		m.Sample()
	})
}

func TestBuiltinMonitorSourcesValues(t *testing.T) {
	m := NewMonitors(8)

	world := entities.NewWorld()
	e1 := world.Spawn()
	world.Spawn()
	MonitorEntities(m, world)

	em := &particles.Emitter{
		MaxParticles: 32,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
	}
	em.Burst(7)
	emitters := []*particles.Emitter{em, nil}
	MonitorParticles(m, func() []*particles.Emitter { return emitters })

	pw := &physics.World{}
	pw.Add(&physics.Body{}, &physics.Body{})
	pw.AddTrigger(&physics.Trigger{})
	MonitorPhysics(m, pw)

	rw := &physics.RigidWorld{}
	rw.AddBody(&physics.RigidBody{Mass: 1})
	MonitorRigidPhysics(m, rw)

	p3d := physics3d.NewWorld()
	p3d.AddBody(physics3d.Body{Mass: 1})
	p3d.AddBody(physics3d.Body{Static: true})
	MonitorPhysics3D(m, p3d)

	repl := netplay.ReplicationStats{
		BytesSent:         2048,
		PacketsSent:       16,
		SnapshotsSent:     8,
		AvgBytesPerTick:   128,
		SnapshotsDeferred: 2,
	}
	MonitorNet(m, func() netplay.ReplicationStats { return repl })

	nm := NewNetMonitor(8)
	nm.ObserveSend(1, netplay.ChannelReliableOrdered, make([]byte, 120))
	nm.ObserveRecv(netplay.Packet{From: 1, Channel: netplay.ChannelUnreliable, Payload: make([]byte, 60)})
	nm.SampleFrame(time.Second)
	MonitorNetBandwidth(m, nm)

	rb := netplay.RollbackStats{
		Rollbacks:        5,
		MaxRollbackDepth: 3,
		Mispredictions:   7,
		Desyncs:          1,
	}
	MonitorRollback(m, func() netplay.RollbackStats { return rb })

	m.Sample()

	want := map[string]float64{
		MonitorNameEntitiesAlive:        2,
		MonitorNameParticlesActive:      7,
		MonitorNameParticlesEmitters:    1,
		MonitorNamePhysicsBodies:        2,
		MonitorNamePhysicsTriggers:      1,
		MonitorNamePhysicsRigidBodies:   1,
		MonitorNamePhysicsRigidAwake:    1,
		MonitorNamePhysicsJoints:        0,
		MonitorNamePhysics3DBodies:      2,
		MonitorNamePhysics3DAwake:       1,
		MonitorNameNetBytesSent:         2048,
		MonitorNameNetBytesPerTick:      128,
		MonitorNameNetPacketsSent:       16,
		MonitorNameNetSnapshotsSent:     8,
		MonitorNameNetSnapshotsDeferred: 2,
		MonitorNameNetBytesOut:          120,
		MonitorNameNetBytesIn:           60,
		MonitorNameNetPacketsOut:        1,
		MonitorNameNetPacketsIn:         1,
		MonitorNameNetRollbacks:         5,
		MonitorNameNetRollbackDepth:     3,
		MonitorNameNetMispredictions:    7,
		MonitorNameNetDesyncs:           1,
	}
	for name, expected := range want {
		got, ok := m.Get(name)
		if !ok {
			t.Errorf("missing built-in monitor %q", name)
			continue
		}
		if got.Latest != expected {
			t.Errorf("monitor %q latest = %v, want %v", name, got.Latest, expected)
		}
	}

	world.Destroy(e1)
	m.Sample()
	if got, _ := m.Get(MonitorNameEntitiesAlive); got.Latest != 1 {
		t.Fatalf("entities/alive after Destroy = %v, want 1", got.Latest)
	}
}

func TestProfilerChromeTraceIncludesMonitorCounters(t *testing.T) {
	now := time.Unix(1000, 0)
	prof := NewProfiler(10)
	prof.SetNow(func() time.Time { return now })

	ov := New(Options{Profiler: prof})
	enemies := 10.0
	ov.Monitors().Add("game/enemies_alive", "count", func() float64 { return enemies })

	prof.StartRecording(5)
	for i := range 3 {
		prof.BeginFrame()
		tok := prof.Begin("update")
		now = now.Add(2 * time.Millisecond)
		prof.End(tok)
		enemies = float64(10 + i*5)
		ov.RecordFrame(16*time.Millisecond, 2*time.Millisecond, 1*time.Millisecond)
		prof.EndFrame()
	}

	var buf bytes.Buffer
	if err := prof.WriteChromeTrace(&buf); err != nil {
		t.Fatalf("WriteChromeTrace: %v", err)
	}

	var doc struct {
		TraceEvents []struct {
			Name string         `json:"name"`
			Cat  string         `json:"cat"`
			Ph   string         `json:"ph"`
			Ts   float64        `json:"ts"`
			Args map[string]any `json:"args"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal trace JSON: %v", err)
	}

	var counters []float64
	for _, ev := range doc.TraceEvents {
		if ev.Ph == "C" && ev.Name == "game/enemies_alive" {
			v, ok := ev.Args["count"].(float64)
			if !ok {
				t.Fatalf("counter args missing unit key 'count': %+v", ev.Args)
			}
			counters = append(counters, v)
		}
	}
	if len(counters) != 3 || counters[0] != 10 || counters[1] != 15 || counters[2] != 20 {
		t.Fatalf("counter events = %v, want [10 15 20]", counters)
	}
}

func TestMonitorsConcurrentSampleAndRead(t *testing.T) {
	prof := NewProfiler(64)
	ov := New(Options{Profiler: prof})
	m := ov.Monitors()

	var counter atomic.Int64
	m.Add("game/enemies_alive", "count", func() float64 {
		return float64(counter.Load())
	})
	prof.StartRecording(64)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 60 {
			counter.Store(int64(i))
			prof.BeginFrame()
			ov.RecordFrame(16*time.Millisecond, 2*time.Millisecond, 1*time.Millisecond)
			prof.EndFrame()
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 60 {
			if i%15 == 0 {
				m.Add("game/dynamic", "count", func() float64 { return float64(counter.Load()) })
			}
			_ = m.Len()
			_, _ = m.Get("game/enemies_alive")
			_ = m.Series()
		}
	}()
	go func() {
		defer wg.Done()
		var buf bytes.Buffer
		for range 20 {
			buf.Reset()
			_ = prof.WriteChromeTrace(&buf)
		}
	}()
	wg.Wait()
}
