package entities_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestSliceOfIsStableInRangeAndSpreadsSpawns(t *testing.T) {
	const count = 8
	w := entities.NewWorld()
	var bySlice [count]int
	covered := 0
	for range 256 {
		e := w.Spawn()
		a, b, c := entities.SliceOf(e, count), entities.SliceOf(e, count), entities.SliceOf(e, count)
		if a != b || a != c {
			t.Fatalf("SliceOf(%v, %d) was %d, %d, %d across calls, want a stable slice", e, count, a, b, c)
		}
		if a < 0 || a >= count {
			t.Fatalf("SliceOf(%v, %d) = %d, want in [0, %d)", e, count, a, count)
		}
		if bySlice[a] == 0 {
			covered++
		}
		bySlice[a]++
	}
	if covered != count {
		t.Fatalf("256 spawns covered %d of %d slices (%v), want every slice", covered, count, bySlice)
	}
	if got := entities.SliceOf(entities.MakeEntity(1, 1), 1); got != 0 {
		t.Fatalf("SliceOf with count 1 = %d, want 0", got)
	}
	if got := entities.SliceOf(entities.MakeEntity(1, 1), 0); got != 0 {
		t.Fatalf("SliceOf with count 0 = %d, want 0", got)
	}
}

func TestSchedulerSlicesVisitEachEntityOncePerWindowWithSummedDt(t *testing.T) {
	type pos struct{ X int }
	type visits struct {
		Count int
		Dt    time.Duration
	}
	const k, n, steps = 4, 64, 12
	w := entities.NewWorld()
	sched := entities.NewScheduler()
	ids := make([]entities.Entity, 0, n)
	for i := range n {
		e := w.Spawn()
		entities.Set(w, e, pos{X: i})
		entities.Set(w, e, visits{})
		ids = append(ids, e)
	}
	got := make(map[entities.Entity][]time.Duration, n)
	var perStep []int
	err := sched.AddSystem("crowd", func(w *entities.World, _ time.Duration) {
		sl := w.Slice()
		if sl.Count != k || sl.Index < 0 || sl.Index >= k {
			t.Errorf("Slice() = %+v, want Count %d and Index in [0, %d)", sl, k, k)
		}
		count := 0
		entities.Each2Slice[pos, visits](w, func(e entities.Entity, _ *pos, v *visits, dt time.Duration) bool {
			got[e] = append(got[e], dt)
			v.Count++
			v.Dt += dt
			count++
			return true
		})
		perStep = append(perStep, count)
	}, entities.Slices(k))
	if err != nil {
		t.Fatal(err)
	}
	dts := make([]time.Duration, steps)
	for step := 1; step <= steps; step++ {
		dts[step-1] = time.Duration(step) * time.Millisecond
		if err := sched.Step(w, dts[step-1]); err != nil {
			t.Fatal(err)
		}
	}
	for step, count := range perStep {
		want := 0
		for _, e := range ids {
			if (step)%k == entities.SliceOf(e, k) {
				want++
			}
		}
		if count != want {
			t.Fatalf("step %d visited %d entities, want %d", step+1, count, want)
		}
	}
	var wantTotalVisits int
	for _, e := range ids {
		slice := entities.SliceOf(e, k)
		var want, cumulative, previous time.Duration
		wantDts := make([]time.Duration, 0, steps/k)
		for t := 1; t <= steps; t++ {
			cumulative += dts[t-1]
			if (t-1)%k != slice {
				continue
			}
			wantDts = append(wantDts, cumulative-previous)
			previous = cumulative
		}
		wantTotalVisits += len(wantDts)
		values := got[e]
		if len(values) != len(wantDts) {
			t.Fatalf("%v in slice %d was visited %d times, want %d (dt %v)", e, slice, len(values), len(wantDts), values)
		}
		for i := range wantDts {
			if values[i] != wantDts[i] {
				t.Fatalf("%v visit %d received dt %v, want %v", e, i+1, values[i], wantDts[i])
			}
			want += wantDts[i]
		}
		v, _ := entities.Get[visits](w, e)
		if v.Count != len(wantDts) || v.Dt != want {
			t.Fatalf("%v recorded Count=%d Dt=%v, want %d and %v", e, v.Count, v.Dt, len(wantDts), want)
		}
	}
	if wantTotalVisits != n*steps/k {
		t.Fatalf("total visits = %d, want %d", wantTotalVisits, n*steps/k)
	}
}

func TestSchedulerSlicesAccumulatesAcrossSkippedRunIf(t *testing.T) {
	w := entities.NewWorld()
	entities.Set(w, w.Spawn(), struct{}{})
	sched := entities.NewScheduler()
	enabled := true
	var got []time.Duration
	if err := sched.AddSystem("sliced", func(w *entities.World, _ time.Duration) {
		got = append(got, w.Slice().Delta)
	}, entities.Slices(2), entities.RunIf(func(*entities.World) bool { return enabled })); err != nil {
		t.Fatal(err)
	}
	if err := sched.Step(w, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	enabled = false
	if err := sched.Step(w, 2*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	enabled = true
	if err := sched.Step(w, 3*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(got); got != "[1ms 5ms]" {
		t.Fatalf("deltas %s, want [1ms 5ms] (the skipped turn's dt belongs to the next run)", got)
	}
}

func TestSchedulerWithoutSlicesVisitsEveryEntityEveryStep(t *testing.T) {
	type tag struct{ N int }
	w := entities.NewWorld()
	e := w.Spawn()
	entities.Set(w, e, tag{})
	sched := entities.NewScheduler()
	visited := 0
	if err := sched.AddSystem("plain", func(w *entities.World, dt time.Duration) {
		if sl := w.Slice(); sl.Count != 1 || sl.Delta != dt {
			t.Errorf("plain system Slice() = %+v, want Count 1 and Delta %v", sl, dt)
		}
		entities.Each1Slice[tag](w, func(_ entities.Entity, _ *tag, _ time.Duration) bool {
			visited++
			return true
		})
	}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := sched.Step(w, time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if visited != 5 {
		t.Fatalf("plain system visited %d times, want 5", visited)
	}
}

func TestSchedulerSlicesAccumulatesDtWhileDisabled(t *testing.T) {
	type tag struct{}
	w := entities.NewWorld()
	entities.Set(w, w.Spawn(), tag{})
	sched := entities.NewScheduler()
	var got []time.Duration
	if err := sched.AddSystem("sliced", func(w *entities.World, _ time.Duration) {
		got = append(got, w.Slice().Delta)
	}, entities.Slices(2)); err != nil {
		t.Fatal(err)
	}
	if err := sched.Step(w, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := sched.SetEnabled("sliced", false); err != nil {
		t.Fatal(err)
	}
	for _, dt := range []time.Duration{2 * time.Millisecond, 3 * time.Millisecond, 4 * time.Millisecond} {
		if err := sched.Step(w, dt); err != nil {
			t.Fatal(err)
		}
	}
	if err := sched.SetEnabled("sliced", true); err != nil {
		t.Fatal(err)
	}
	if err := sched.Step(w, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(got); got != "[1ms 14ms]" {
		t.Fatalf("deltas %s, want [1ms 14ms] (the second run covers every step since the first run, including disabled steps)", got)
	}
}

func TestSchedulerSlicesDoesNotAllocate(t *testing.T) {
	type pos struct{ X int }
	type vel struct{ X int }
	w := entities.NewWorld()
	for i := range 16 {
		e := w.Spawn()
		entities.Set(w, e, pos{X: i})
		entities.Set(w, e, vel{X: i})
	}
	sched := entities.NewScheduler()
	sum := 0
	if err := sched.AddSystem("sliced", func(w *entities.World, _ time.Duration) {
		entities.Each2Slice[pos, vel](w, func(_ entities.Entity, p *pos, v *vel, _ time.Duration) bool {
			sum += p.X + v.X
			return true
		})
	}, entities.Slices(4)); err != nil {
		t.Fatal(err)
	}
	if err := sched.Build(); err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = sched.Step(w, time.Millisecond)
	}); allocs != 0 {
		t.Fatalf("sliced Step allocated %.1f times/run, want 0", allocs)
	}
	if sum == 0 {
		t.Fatal("sliced system never visited an entity")
	}
}
