package entities_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func mustGetLOD(t *testing.T, w *entities.World, e entities.Entity) entities.LOD {
	t.Helper()
	lod, ok := entities.Get[entities.LOD](w, e)
	if !ok {
		t.Fatalf("%v has no LOD component", e)
	}
	return *lod
}

func TestLODSystemAppliesHysteresisAtBoundary(t *testing.T) {
	bands := []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 1}, {MaxDistance: 40, Level: 2}}
	cases := []struct {
		name    string
		current int
		x       float32
		want    int
	}{
		{"inside nearest band", 2, 5, 0},
		{"on a boundary belongs to the nearer band", 0, 10, 0},
		{"past a boundary within the margin stays", 0, 10.5, 0},
		{"past the margin moves out", 0, 11.5, 1},
		{"jumps several bands", 0, 22, 2},
		{"beyond every band takes the farthest", 0, 1000, 2},
		{"moving in within the margin stays", 2, 18, 2},
		{"moving in past the margin", 2, 17.5, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := entities.NewWorld()
			e := w.Spawn()
			entities.Set(w, e, entities.NewTransform2D(c.x, 0))
			entities.Set(w, e, entities.LOD{Level: c.current, Previous: c.current})
			sys := entities.NewLODSystem(entities.LODSystemOptions{Bands: bands, Hysteresis: 0.1})
			sys.Update(w, []entities.Viewer{{}})
			lod := mustGetLOD(t, w, e)
			if lod.Level != c.want {
				t.Fatalf("Level = %d, want %d", lod.Level, c.want)
			}
			if lod.LastDistance != c.x {
				t.Fatalf("LastDistance = %v, want %v", lod.LastDistance, c.x)
			}
			if c.want != c.current && lod.Previous != c.current {
				t.Fatalf("Previous = %d, want %d", lod.Previous, c.current)
			}
		})
	}
}

func TestLODSystemCapsDemoteFarthestWithEntityIDTieBreak(t *testing.T) {
	w := entities.NewWorld()
	positions := []float32{1, 2, 2, 3}
	ids := make([]entities.Entity, len(positions))
	for i, x := range positions {
		e := w.Spawn()
		ids[i] = e
		entities.Set(w, e, entities.NewTransform2D(x, 0))
		entities.Set(w, e, entities.LOD{})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands: []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 1}, {MaxDistance: 100, Level: 2}},
		Caps:  []int{2},
	})
	sys.Update(w, []entities.Viewer{{}})
	// Distances 1, 2, 2, 3: the nearest two keep level 0; distance 3 drops, and of the two at distance 2 the larger Entity handle drops.
	want := []int{0, 0, 1, 1}
	for i, e := range ids {
		lod := mustGetLOD(t, w, e)
		if lod.Level != want[i] {
			t.Fatalf("%v at x=%v: Level = %d, want %d", e, positions[i], lod.Level, want[i])
		}
		if lod.Level != 0 && lod.Previous != 0 {
			t.Fatalf("%v: Previous = %d, want 0", e, lod.Previous)
		}
	}
	if got := mustGetLOD(t, w, ids[2]).Level; got != 1 {
		t.Fatalf("the larger of the equal-distance handles: Level = %d, want 1", got)
	}
}

func TestLODSystemCapsCascadeAcrossLevels(t *testing.T) {
	w := entities.NewWorld()
	ids := make([]entities.Entity, 4)
	for i := range ids {
		e := w.Spawn()
		ids[i] = e
		entities.Set(w, e, entities.NewTransform2D(1, 0))
		entities.Set(w, e, entities.LOD{})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands: []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 1}, {MaxDistance: 30, Level: 2}},
		Caps:  []int{1, 1},
	})
	sys.Update(w, []entities.Viewer{{}})
	// All distances tie, so IDs decide: level 0 keeps the smallest handle, level 1 keeps the smallest of the rest, and the two largest drop to level 2.
	want := []int{0, 1, 2, 2}
	for i, e := range ids {
		lod := mustGetLOD(t, w, e)
		if lod.Level != want[i] {
			t.Fatalf("%v: Level = %d, want %d", e, lod.Level, want[i])
		}
	}
}

func TestLODSimulateUpdatesOnLevelCadenceWithSummedDt(t *testing.T) {
	cadence := []int{1, 2, 4}
	w := entities.NewWorld()
	ids := make([]entities.Entity, 3)
	for i, level := range []int{0, 1, 2} {
		e := w.Spawn()
		ids[i] = e
		entities.Set(w, e, entities.LOD{Level: level, Previous: level})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{Cadence: cadence})
	got := make(map[entities.Entity][]time.Duration, len(ids))
	for step := 1; step <= 12; step++ {
		dt := time.Duration(step) * time.Millisecond
		sys.Simulate(w, dt, func(_ *entities.World, e entities.Entity, _ *entities.LOD, dt time.Duration) {
			got[e] = append(got[e], dt)
		})
	}
	wantVisits := []int{12, 6, 3}
	for i, e := range ids {
		values := got[e]
		if len(values) != wantVisits[i] {
			t.Fatalf("level %d entity visited %d times, want %d", i, len(values), wantVisits[i])
		}
		var cumulative time.Duration
		var previous time.Duration
		interval := cadence[i]
		var want []time.Duration
		for step := 1; step <= 12; step++ {
			cumulative += time.Duration(step) * time.Millisecond
			if step%interval != 0 {
				continue
			}
			want = append(want, cumulative-previous)
			previous = cumulative
		}
		if !reflect.DeepEqual(values, want) {
			t.Fatalf("level %d received dts %v, want %v", i, values, want)
		}
	}
}

func TestLODSimulatePreservesDtAcrossLevelChange(t *testing.T) {
	const dt = time.Millisecond
	bands := []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 50, Level: 1}, {MaxDistance: 200, Level: 2}}
	w := entities.NewWorld()
	e := w.Spawn()
	entities.Set(w, e, entities.NewTransform2D(150, 0))
	entities.Set(w, e, entities.LOD{Level: 2, Previous: 2})
	sys := entities.NewLODSystem(entities.LODSystemOptions{Bands: bands, Hysteresis: 0.1, Cadence: []int{1, 2, 4}})
	viewers := []entities.Viewer{{}}
	sys.Update(w, viewers)
	var updates []time.Duration
	sim := func() {
		sys.Simulate(w, dt, func(_ *entities.World, _ entities.Entity, _ *entities.LOD, elapsed time.Duration) {
			updates = append(updates, elapsed)
		})
	}
	// Level 2 updates every 4 steps, so three skipped steps accumulate before the entity moves to full rate.
	for range 3 {
		sim()
	}
	if len(updates) != 0 {
		t.Fatalf("level 2 updated %d times before its fourth step, want 0", len(updates))
	}
	tr, _ := entities.Get[entities.Transform2D](w, e)
	tr.X = 5
	sys.Update(w, viewers)
	sim()
	if len(updates) != 1 || updates[0] != 4*dt {
		t.Fatalf("first update after entering full rate = %v, want [4ms] (three pending steps plus the current one, exactly once)", updates)
	}
	sim()
	if len(updates) != 2 || updates[1] != dt {
		t.Fatalf("second full-rate update = %v, want one step of dt", updates[1])
	}
	lod := mustGetLOD(t, w, e)
	if lod.Pending != 0 || lod.Steps != 0 {
		t.Fatalf("after a full-rate update Pending=%v Steps=%d, want 0 and 0", lod.Pending, lod.Steps)
	}
	if lod.Previous != 2 || lod.Level != 0 {
		t.Fatalf("Level=%d Previous=%d, want 0 and 2", lod.Level, lod.Previous)
	}
}

type lodState struct {
	X, Y     float32
	Level    int
	Previous int
	Steps    int
	Pending  time.Duration
	Marker   int
}

type lodMarker struct{ N int }

func runLODCrowd(t *testing.T) map[entities.Entity]lodState {
	t.Helper()
	const n = 64
	w := entities.NewWorld()
	ids := make([]entities.Entity, 0, n)
	for i := range n {
		e := w.Spawn()
		ids = append(ids, e)
		entities.Set(w, e, entities.NewTransform2D(float32((i*37)%300), 0))
		entities.Set(w, e, entities.LOD{})
		entities.Set(w, e, lodMarker{})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands:      []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 40, Level: 1}, {MaxDistance: 120, Level: 2}},
		Hysteresis: 0.1,
		Caps:       []int{8, 16},
		Cadence:    []int{1, 2, 4},
	})
	viewers := []entities.Viewer{{X: 0}, {X: 10}}
	sched := entities.NewScheduler()
	if err := sched.AddSystem("lod", func(w *entities.World, _ time.Duration) {
		sys.Update(w, viewers)
	}); err != nil {
		t.Fatal(err)
	}
	if err := sched.AddSystem("sim", func(w *entities.World, dt time.Duration) {
		sys.Simulate(w, dt, func(w *entities.World, e entities.Entity, _ *entities.LOD, elapsed time.Duration) {
			t, ok := entities.Get[entities.Transform2D](w, e)
			if !ok {
				return
			}
			t.X += float32(elapsed) / float32(time.Millisecond) * 0.5
		})
	}, entities.After("lod")); err != nil {
		t.Fatal(err)
	}
	if err := sched.AddSystem("amortized", func(w *entities.World, _ time.Duration) {
		entities.Each1Slice[lodMarker](w, func(_ entities.Entity, m *lodMarker, elapsed time.Duration) bool {
			m.N += int(elapsed / time.Millisecond)
			return true
		})
	}, entities.Slices(4), entities.After("sim")); err != nil {
		t.Fatal(err)
	}
	for range 12 {
		if err := sched.Step(w, time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	out := make(map[entities.Entity]lodState, len(ids))
	for _, e := range ids {
		tr, _ := entities.Get[entities.Transform2D](w, e)
		lod := mustGetLOD(t, w, e)
		m, _ := entities.Get[lodMarker](w, e)
		out[e] = lodState{X: tr.X, Y: tr.Y, Level: lod.Level, Previous: lod.Previous, Steps: lod.Steps, Pending: lod.Pending, Marker: m.N}
	}
	return out
}

func TestLODDeterministicAcrossRuns(t *testing.T) {
	if a, b := runLODCrowd(t), runLODCrowd(t); !reflect.DeepEqual(a, b) {
		t.Fatalf("two identical runs diverged:\n first: %v\nsecond: %v", a, b)
	}
}

func lodSnapshotWorld(t *testing.T, spawn bool) (*entities.World, *entities.LODSystem, *entities.Scheduler) {
	t.Helper()
	w := entities.NewWorld()
	codecs := []error{
		entities.RegisterCodec[entities.Transform2D](w, "transform2d"),
		entities.RegisterCodec[entities.LOD](w, "lod"),
	}
	for _, err := range codecs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if spawn {
		for i := range 32 {
			e := w.Spawn()
			entities.Set(w, e, entities.NewTransform2D(float32((i*29)%250), 0))
			entities.Set(w, e, entities.LOD{})
		}
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands:      []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 40, Level: 1}, {MaxDistance: 120, Level: 2}},
		Hysteresis: 0.1,
		Caps:       []int{6},
		Cadence:    []int{1, 2, 4},
	})
	sched := entities.NewScheduler()
	if err := sched.AddSystem("lod", func(w *entities.World, _ time.Duration) {
		sys.Update(w, []entities.Viewer{{}})
	}); err != nil {
		t.Fatal(err)
	}
	if err := sched.AddSystem("sim", func(w *entities.World, dt time.Duration) {
		sys.Simulate(w, dt, func(w *entities.World, e entities.Entity, _ *entities.LOD, elapsed time.Duration) {
			tr, ok := entities.Get[entities.Transform2D](w, e)
			if ok {
				tr.X += float32(elapsed) / float32(time.Millisecond) * 0.25
			}
		})
	}, entities.After("lod")); err != nil {
		t.Fatal(err)
	}
	return w, sys, sched
}

func TestLODDeterministicAfterSnapshotReload(t *testing.T) {
	w, _, sched := lodSnapshotWorld(t, true)
	for range 8 {
		if err := sched.Step(w, time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	loaded, _, loadedSched := lodSnapshotWorld(t, false)
	if err := loaded.Restore(snap); err != nil {
		t.Fatal(err)
	}
	// Both schedulers are at the same slice phase: the original after 8 steps of a 4-slice system, the restored one at its start.
	for range 8 {
		if err := sched.Step(w, time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if err := loadedSched.Step(loaded, time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	count := w.Count()
	if got := loaded.Count(); got != count {
		t.Fatalf("loaded world has %d entities, want %d", got, count)
	}
	for _, es := range snap.Entities {
		// Restore preserves indices and generations, so the same handle addresses the same entity in both worlds.
		e := entities.MakeEntity(es.Index, es.Generation)
		originalTr, _ := entities.Get[entities.Transform2D](w, e)
		loadedTr, okTr := entities.Get[entities.Transform2D](loaded, e)
		originalLOD := mustGetLOD(t, w, e)
		loadedLOD, okLOD := entities.Get[entities.LOD](loaded, e)
		if !okTr || !okLOD {
			t.Fatalf("%v is missing a component after Restore: transform=%v lod=%v", e, okTr, okLOD)
		}
		if *originalTr != *loadedTr || originalLOD != *loadedLOD {
			t.Fatalf("%v diverged after reload: transform %+v vs %+v, lod %+v vs %+v", e, *originalTr, *loadedTr, originalLOD, *loadedLOD)
		}
	}
}

func TestLODSystemDoesNotAllocate(t *testing.T) {
	const n = 256
	w := entities.NewWorld()
	for i := range n {
		e := w.Spawn()
		entities.Set(w, e, entities.NewTransform2D(float32((i*17)%300), float32((i*13)%200)))
		entities.Set(w, e, entities.LOD{})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands:      []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 40, Level: 1}, {MaxDistance: 120, Level: 2}},
		Hysteresis: 0.1,
		Caps:       []int{32, 64},
		Cadence:    []int{1, 2, 4},
	})
	viewers := []entities.Viewer{{X: 10}, {Y: 20}}
	// Warm the candidate slice so the measured runs do not count its growth.
	sys.Update(w, viewers)
	if allocs := testing.AllocsPerRun(50, func() {
		sys.Update(w, viewers)
	}); allocs != 0 {
		t.Fatalf("capped Update allocated %.1f times/run, want 0", allocs)
	}
	noop := func(*entities.World, entities.Entity, *entities.LOD, time.Duration) {}
	if allocs := testing.AllocsPerRun(100, func() {
		sys.Simulate(w, time.Millisecond, noop)
	}); allocs != 0 {
		t.Fatalf("Simulate allocated %.1f times/run, want 0", allocs)
	}
}

func TestLODSystemUpdateSkipsEntitiesWithoutLOD(t *testing.T) {
	w := entities.NewWorld()
	plain := w.Spawn()
	entities.Set(w, plain, entities.NewTransform2D(1, 0))
	tracked := w.Spawn()
	entities.Set(w, tracked, entities.NewTransform2D(1, 0))
	entities.Set(w, tracked, entities.LOD{})
	sys := entities.NewLODSystem(entities.LODSystemOptions{Bands: []entities.LODBand{{MaxDistance: 10, Level: 0}}})
	sys.Update(w, []entities.Viewer{{}})
	if lod := mustGetLOD(t, w, tracked); lod.Level != 0 || lod.LastDistance != 1 {
		t.Fatalf("tracked entity LOD = %+v, want level 0 at distance 1", lod)
	}
	if _, ok := entities.Get[entities.LOD](w, plain); ok {
		t.Fatal("plain entity gained an LOD component")
	}
}
