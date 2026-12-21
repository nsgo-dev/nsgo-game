package spawn

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func doc() *Document {
	return &Document{Version: 1, MaxLive: 4, Waves: []Wave{{At: 0, Groups: []Group{{Enemy: "bat", Count: 3, Interval: .5, RingRadius: 2}}}}}
}
func TestDirectorDeterministicAndCapped(t *testing.T) {
	a, b := NewDirector(doc(), random.New(4)), NewDirector(doc(), random.New(4))
	x := a.Step(1, Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}, Vec2{})
	y := b.Step(.5, Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}, Vec2{})
	y = append(y, b.Step(.5, Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}, Vec2{})...)
	if len(x) != len(y) {
		t.Fatalf("events %d %d", len(x), len(y))
	}
	if len(x) > 4 {
		t.Fatal("cap exceeded")
	}
}
func TestRoundTrip(t *testing.T) {
	d := doc()
	raw, e := d.Encode()
	if e != nil {
		t.Fatal(e)
	}
	got, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	again, _ := got.Encode()
	if string(raw) != string(again) {
		t.Fatalf("not canonical\n%s\n%s", raw, again)
	}
}

func TestDirectorSortsWavesByTime(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 2, Waves: []Wave{{At: 2, Groups: []Group{{Enemy: "late", Count: 1}}}, {At: 0, Groups: []Group{{Enemy: "early", Count: 1}}}}}
	got := NewDirector(d, random.New(1)).Step(0.1, Rect{}, Vec2{})
	if len(got) != 1 || got[0].Enemy != "early" {
		t.Fatalf("events = %#v", got)
	}
}

func TestGroupWithoutIntervalSpawnsItsWholeCount(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 10, Waves: []Wave{{At: 0, Groups: []Group{{Enemy: "bat", Count: 4}}}}}
	dir := NewDirector(d, random.New(1))
	if got := dir.Step(0.1, Rect{}, Vec2{}); len(got) != 4 {
		t.Fatalf("interval 0 emitted %d of 4 spawns", len(got))
	}
	if got := dir.Step(5, Rect{}, Vec2{}); len(got) != 0 {
		t.Fatalf("a finished group emitted %d more spawns", len(got))
	}
}

func TestDirectorCapHoldsAcrossSteps(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 2, Waves: []Wave{{At: 0, Groups: []Group{{Enemy: "bat", Count: 5, Interval: 0.1}}}}}
	dir := NewDirector(d, random.New(1))
	total := 0
	for range 10 {
		total += len(dir.Step(0.1, Rect{}, Vec2{}))
	}
	if total != 2 || dir.Live() != 2 {
		t.Fatalf("without deaths the director emitted %d spawns, Live %d, want 2 and 2", total, dir.Live())
	}
	dir.SetLive(0)
	if got := dir.Step(0.1, Rect{}, Vec2{}); len(got) != 2 {
		t.Fatalf("after deaths the held-back spawns emitted %d, want 2", len(got))
	}
}

func TestSpawnWaveIsTheDocumentIndex(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 4, Waves: []Wave{{At: 1, Groups: []Group{{Enemy: "late", Count: 1}}}, {At: 0, Groups: []Group{{Enemy: "early", Count: 1}}}}}
	got := NewDirector(d, random.New(1)).Step(2, Rect{}, Vec2{})
	if len(got) != 2 || got[0].Enemy != "early" || got[0].Wave != 1 || got[1].Enemy != "late" || got[1].Wave != 0 {
		t.Fatalf("spawns = %+v, want early (wave 1) then late (wave 0)", got)
	}
}

func TestRingPositionIsOutsideAnOffCenterView(t *testing.T) {
	view := Rect{Min: Vec2{0, 0}, Max: Vec2{100, 50}}
	target := Vec2{90, 10} // near the view's top-right corner
	s := random.New(3)
	for range 200 {
		if p := RingPosition(s, target, view, 1); view.Contains(p) {
			t.Fatalf("RingPosition returned %+v inside the view %+v", p, view)
		}
	}
}

func TestParseRefusesBadDocuments(t *testing.T) {
	for name, src := range map[string]string{
		"nan at":            "version: 1\nmaxLive: 1\nwaves:\n  - at: .nan\n",
		"infinite interval": "version: 1\nmaxLive: 1\nwaves:\n  - at: 0\n    groups:\n      - {enemy: bat, count: 1, interval: .inf}\n",
		"unknown field":     "version: 1\nmaxLive: 1\nlives: 2\n",
		"trailing document": "version: 1\nmaxLive: 1\n---\nversion: 1\n",
		"wrong version":     "version: 2\nmaxLive: 1\n",
		"no enemy":          "version: 1\nmaxLive: 1\nwaves:\n  - at: 0\n    groups:\n      - {count: 1}\n",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: Parse accepted\n%s", name, src)
		}
	}
}

func TestStepIgnoresNonFiniteTime(t *testing.T) {
	dir := NewDirector(doc(), random.New(1))
	if got := dir.Step(math.NaN(), Rect{}, Vec2{}); got != nil {
		t.Fatalf("NaN dt emitted %v", got)
	}
	if got := dir.Step(math.Inf(1), Rect{}, Vec2{}); got != nil {
		t.Fatalf("infinite dt emitted %v", got)
	}
	if got := dir.Step(0.1, Rect{}, Vec2{}); len(got) != 1 {
		t.Fatalf("after ignored steps the first spawn = %v", got)
	}
}

func TestMaxPerStepSpreadsTheRefilledCap(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 10, Waves: []Wave{{Groups: []Group{{Enemy: "bat", Count: 100, Interval: 0.1}}}}}
	dir := NewDirector(d, random.New(1))
	view := Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}
	for range 10 {
		dir.SetLive(10)
		dir.Step(0.1, view, Vec2{})
	}
	dir.SetLive(0)
	dir.SetMaxPerStep(2)
	for range 5 {
		if got := len(dir.Step(0.1, view, Vec2{})); got != 2 {
			t.Fatalf("a step emitted %d spawns, want the per-step limit of 2", got)
		}
	}
	if got := len(dir.Step(0.1, view, Vec2{})); got != 0 {
		t.Fatalf("a step over a full cap emitted %d spawns", got)
	}
	if dir.Live() != 10 || dir.MaxPerStep() != 2 {
		t.Fatalf("live %d maxPerStep %d, want 10 and 2", dir.Live(), dir.MaxPerStep())
	}
}

func TestMaxPerStepKeepsTheBacklogDue(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 200, Waves: []Wave{{Groups: []Group{{Enemy: "bat", Count: 1000000, Interval: 1}}}}}
	dir := NewDirector(d, random.New(1))
	view := Rect{Min: Vec2{-200, -100}, Max: Vec2{200, 100}}
	for range 6000 {
		dir.SetLive(200)
		dir.Step(1.0/60, view, Vec2{})
	}
	dir.SetLive(0)
	dir.SetMaxPerStep(3)
	if got := len(dir.Step(1.0/60, view, Vec2{})); got != 3 {
		t.Fatalf("opening the cap emitted %d spawns in one step, want the per-step limit of 3", got)
	}
	dir.SetLive(0)
	dir.SetMaxPerStep(0)
	// 101 spawns are due after 100 seconds at one per second; the first step took 3 of them.
	if got := len(dir.Step(1.0/60, view, Vec2{})); got != 98 {
		t.Fatalf("without a per-step limit the held-back backlog emitted %d spawns, want the remaining 98", got)
	}
}

func TestSkipDueDropsTheBacklog(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 1, Waves: []Wave{{Groups: []Group{{Enemy: "bat", Count: 100, Interval: 0.1}}}}}
	dir := NewDirector(d, random.New(1))
	view := Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}
	for range 30 {
		dir.SetLive(1)
		dir.Step(0.1, view, Vec2{})
	}
	if dropped := dir.SkipDue(); dropped != 31 {
		t.Fatalf("SkipDue dropped %d spawns, want the 31 that came due at the current time", dropped)
	}
	dir.SetLive(0)
	if got := len(dir.Step(0.01, view, Vec2{})); got != 0 {
		t.Fatalf("after SkipDue a step before the next interval emitted %d spawns", got)
	}
	if got := len(dir.Step(0.1, view, Vec2{})); got != 1 {
		t.Fatalf("after SkipDue a step past the next interval emitted %d spawns, want 1", got)
	}
}

func TestSkipDueLeavesFutureWavesAlone(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 4, Waves: []Wave{{At: 0, Groups: []Group{{Enemy: "now", Count: 2}}}, {At: 5, Groups: []Group{{Enemy: "later", Count: 2}}}}}
	dir := NewDirector(d, random.New(1))
	dir.Step(1, Rect{}, Vec2{})
	if dropped := dir.SkipDue(); dropped != 0 {
		t.Fatalf("SkipDue after every due spawn was emitted dropped %d, want 0", dropped)
	}
	if got := dir.Step(5, Rect{}, Vec2{}); len(got) != 2 || got[0].Enemy != "later" {
		t.Fatalf("the later wave emitted %+v, want its two spawns", got)
	}
}

func TestAppendStepDoesNotAllocate(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 1 << 20, Waves: []Wave{{Groups: []Group{{Enemy: "bat", Count: 1 << 20, Interval: 0.01}}}}}
	dir := NewDirector(d, random.New(1))
	view := Rect{Min: Vec2{-10, -10}, Max: Vec2{10, 10}}
	buf := make([]Spawn, 0, 8)
	allocs := testing.AllocsPerRun(100, func() {
		buf = dir.AppendStep(buf[:0], 1.0/60, view, Vec2{})
	})
	if allocs != 0 {
		t.Fatalf("AppendStep with a reused buffer allocated %v per step, want 0", allocs)
	}
	if len(buf) == 0 {
		t.Fatal("AppendStep emitted nothing, so the test measured an empty step")
	}
}

func TestStateRoundTripContinuesTheSameSpawns(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 8, Waves: []Wave{{At: 0, Groups: []Group{{Enemy: "bat", Count: 5, Interval: 0.25, RingRadius: 2}}}, {At: 1, Groups: []Group{{Enemy: "slime", Count: 3, RingRadius: 1}}}}}
	view := Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}
	a := NewDirector(d, random.New(9))
	a.SetMaxPerStep(1)
	a.AppendStep(nil, 0.5, view, Vec2{})
	st := a.State()
	b := NewDirector(d, random.New(9))
	b.SetState(st)
	b.SetMaxPerStep(1)
	for range 4 {
		x := a.AppendStep(nil, 0.25, view, Vec2{})
		y := b.AppendStep(nil, 0.25, view, Vec2{})
		if len(x) != len(y) {
			t.Fatalf("restored director emitted %d spawns, the original %d", len(y), len(x))
		}
		for i := range x {
			if !sameSpawn(x[i], y[i]) {
				t.Fatalf("restored spawn %d = %+v, want %+v", i, y[i], x[i])
			}
		}
	}
	if a.Live() != b.Live() || a.State().Elapsed != b.State().Elapsed {
		t.Fatalf("restored director live %d elapsed %v, want %d and %v", b.Live(), b.State().Elapsed, a.Live(), a.State().Elapsed)
	}
}

func TestSetMaxLiveGrowsAndShrinksTheCap(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 4, Waves: []Wave{{Groups: []Group{{Enemy: "bat", Count: 100}}}}}
	dir := NewDirector(d, random.New(1))
	view := Rect{Min: Vec2{-1, -1}, Max: Vec2{1, 1}}
	if got := len(dir.Step(0.1, view, Vec2{})); got != 4 || dir.MaxLive() != 4 {
		t.Fatalf("document cap emitted %d with MaxLive %d, want 4 and 4", got, dir.MaxLive())
	}
	dir.SetMaxLive(10)
	if got := len(dir.Step(0.1, view, Vec2{})); got != 6 || dir.Live() != 10 || dir.MaxLive() != 10 {
		t.Fatalf("raised cap emitted %d, live %d, MaxLive %d, want 6, 10 and 10", got, dir.Live(), dir.MaxLive())
	}
	dir.SetMaxLive(3)
	dir.SetLive(5)
	if got := len(dir.Step(0.1, view, Vec2{})); got != 0 {
		t.Fatalf("a cap below Live emitted %d spawns", got)
	}
	dir.SetLive(1)
	if got := len(dir.Step(0.1, view, Vec2{})); got != 2 {
		t.Fatalf("lowered cap emitted %d spawns, want 2", got)
	}
	dir.SetMaxLive(-1)
	dir.SetLive(0)
	if got := len(dir.Step(0.1, view, Vec2{})); got != 4 || dir.MaxLive() != 4 {
		t.Fatalf("reset cap emitted %d with MaxLive %d, want the document's 4", got, dir.MaxLive())
	}
	if d.MaxLive != 4 {
		t.Fatalf("SetMaxLive changed the caller's document to %d", d.MaxLive)
	}
}

func TestSetMaxLiveIsNotPartOfState(t *testing.T) {
	d := &Document{Version: 1, MaxLive: 2, Waves: []Wave{{Groups: []Group{{Enemy: "bat", Count: 10}}}}}
	a := NewDirector(d, random.New(3))
	a.SetMaxLive(8)
	a.Step(0.1, Rect{}, Vec2{})
	b := NewDirector(d, random.New(3))
	b.SetState(a.State())
	if b.MaxLive() != 2 {
		t.Fatalf("restored director MaxLive = %d, want the document's 2", b.MaxLive())
	}
}
