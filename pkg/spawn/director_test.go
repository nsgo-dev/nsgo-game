package spawn

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func TestDeterminism30HzVs60HzWavesAndCurves(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 500,
		Points:  map[string]Vec2{"gate": {X: 12, Y: -8}},
		Paths:   map[string][]Vec2{"lane": {{X: 0, Y: 64}, {X: 200, Y: 64}}},
		Waves: []Wave{
			{
				At: 0.5,
				Groups: []Group{
					{Enemy: "dart", Count: 5, Delay: 0.25, Interval: 0.25, SpawnAt: &SpawnAt{Kind: ShapePoint, Name: "gate", Step: &Vec2{X: 20, Y: 0}}},
					{Enemy: "scout", Count: 4, Interval: 0.5, RingRadius: 12},
				},
			},
			{
				At: 2.0,
				Groups: []Group{
					{Enemy: "walker", Count: 3, Interval: 0.5, SpawnAt: &SpawnAt{Kind: ShapePath, Name: "lane"}},
				},
			},
		},
		Curves: []Curve{
			{
				Name:    "endless",
				SpawnAt: &SpawnAt{Kind: ShapeRectEdge, Margin: 16},
				Keyframes: []Keyframe{
					{At: 0, Rate: 1, Mix: map[string]float64{"bat": 4, "slime": 1}},
					{At: 4, Rate: 5, Mix: map[string]float64{"bat": 2, "slime": 2, "golem": 1}},
					{At: 8, Rate: 3, Mix: map[string]float64{"golem": 3, "slime": 1}},
				},
			},
		},
	}

	view := Rect{Min: Vec2{X: -100, Y: -60}, Max: Vec2{X: 100, Y: 60}}
	target := Vec2{X: 10, Y: -5}

	runAt := func(hz int, seconds int) []Spawn {
		dir := NewDirector(d, random.New(42))
		var out []Spawn
		dt := 1.0 / float64(hz)
		for range hz * seconds {
			out = dir.AppendStep(out, dt, view, target)
		}
		return out
	}

	got30 := runAt(30, 10)
	got60 := runAt(60, 10)
	if len(got30) == 0 {
		t.Fatal("expected spawns over 10 seconds")
	}
	if !slices.EqualFunc(got30, got60, sameSpawn) {
		t.Fatalf("30 Hz (%d spawns) and 60 Hz (%d spawns) diverged:\n30Hz[0..5]=%+v\n60Hz[0..5]=%+v",
			len(got30), len(got60), got30[:min(5, len(got30))], got60[:min(5, len(got60))])
	}
}

func TestAllDeadSequentialWavesAndRewards(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 16,
		Waves: []Wave{
			{Name: "w1", At: 3, Clear: ClearAllDead, Reward: "r1", Groups: []Group{{Enemy: "drone", Count: 2}}},
			{Name: "w2", At: 4, Clear: ClearAllDead, Reward: "r2", Groups: []Group{{Enemy: "warden", Count: 1}}},
		},
	}
	dir := NewDirector(d, random.New(1))
	view := Rect{Min: Vec2{-10, -10}, Max: Vec2{10, 10}}

	wIdx, wait, ok := dir.NextWaveIn()
	if !ok || wIdx != 0 || wait != 3 {
		t.Fatalf("NextWaveIn = (%d, %v, %v), want (0, 3, true)", wIdx, wait, ok)
	}
	if got := dir.Step(2.5, view, Vec2{}); len(got) != 0 {
		t.Fatalf("before countdown emitted %v", got)
	}
	got := dir.Step(0.5, view, Vec2{})
	if len(got) != 2 || got[0].Wave != 0 || got[0].Curve != -1 {
		t.Fatalf("wave 0 emitted %+v, want 2 drones", got)
	}
	if !dir.WaveActive(0) || dir.WaveCleared(0) {
		t.Fatal("wave 0 should be active and uncleared while enemies live")
	}
	// Wave 1 must not start while wave 0 is uncleared.
	if got := dir.Step(10, view, Vec2{}); len(got) != 0 {
		t.Fatalf("wave 1 started before wave 0 cleared: %+v", got)
	}
	dir.SetLive(0)
	if !dir.WaveCleared(0) {
		t.Fatal("wave 0 did not clear after SetLive(0)")
	}
	rewards := dir.DrainRewards()
	if len(rewards) != 1 || rewards[0] != (WaveReward{Wave: 0, Reward: "r1"}) {
		t.Fatalf("rewards = %+v, want r1", rewards)
	}
	// Intermission of 4s before wave 1.
	wIdx, wait, ok = dir.NextWaveIn()
	if !ok || wIdx != 1 || !(math.Abs(wait-4) <= 1e-9) {
		t.Fatalf("NextWaveIn = (%d, %v, %v), want (1, 4, true)", wIdx, wait, ok)
	}
	if got := dir.Step(3.5, view, Vec2{}); len(got) != 0 {
		t.Fatalf("during intermission emitted %+v", got)
	}
	got = dir.Step(0.5, view, Vec2{})
	if len(got) != 1 || got[0].Enemy != "warden" || got[0].Wave != 1 {
		t.Fatalf("wave 1 emitted %+v, want 1 warden", got)
	}
	dir.SetLive(0)
	if !dir.AllWavesCleared() {
		t.Fatal("expected AllWavesCleared")
	}
	rewards = dir.DrainRewards()
	if len(rewards) != 1 || rewards[0] != (WaveReward{Wave: 1, Reward: "r2"}) {
		t.Fatalf("rewards = %+v, want r2", rewards)
	}
}

func TestCalledWavesOverlapAndClearIndependently(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 32,
		Paths:   map[string][]Vec2{"road": {{X: 16, Y: 48}, {X: 100, Y: 48}}},
		Waves: []Wave{
			{
				Clear:  ClearCalled,
				Reward: "bonus:20",
				Groups: []Group{{Enemy: "sprout", Count: 2, Interval: 0.5, SpawnAt: &SpawnAt{Kind: ShapePath, Name: "road"}}},
			},
			{
				Clear:  ClearCalled,
				Reward: "bonus:30",
				Groups: []Group{{Enemy: "wisp", Count: 2, Delay: 1.0, Interval: 0.5, SpawnAt: &SpawnAt{Kind: ShapePath, Name: "road"}}},
			},
		},
	}
	dir := NewDirector(d, random.New(2))
	if dir.Spawning() {
		t.Fatal("should not be spawning before CallWave")
	}
	if got := dir.Step(5, Rect{}, Vec2{}); len(got) != 0 {
		t.Fatalf("uncalled wave emitted %+v", got)
	}
	idx, ok := dir.CallWave()
	if !ok || idx != 0 || !dir.Spawning() {
		t.Fatalf("CallWave = (%d, %v), Spawning=%v", idx, ok, dir.Spawning())
	}
	s1 := dir.Step(0.25, Rect{}, Vec2{})
	if len(s1) != 1 || s1[0].Position != (Vec2{X: 16, Y: 48}) || s1[0].SpawnPoint != "road" {
		t.Fatalf("first spawn = %+v", s1)
	}
	s2 := dir.Step(0.25, Rect{}, Vec2{})
	if len(s2) != 1 || dir.Spawning() {
		t.Fatalf("second spawn = %+v, Spawning=%v", s2, dir.Spawning())
	}
	// Call wave 1 while wave 0's enemies are still alive.
	idx, ok = dir.CallWave()
	if !ok || idx != 1 {
		t.Fatalf("second CallWave = (%d, %v)", idx, ok)
	}
	if _, ok := dir.CallWave(); ok {
		t.Fatal("CallWave succeeded with no waves left")
	}
	// Wave 1 has Delay: 1.0, so 0.5s later nothing spawns yet.
	if got := dir.Step(0.5, Rect{}, Vec2{}); len(got) != 0 {
		t.Fatalf("wave 1 spawned during delay: %+v", got)
	}
	// Clear wave 0 while wave 1 is still active.
	dir.SetWaveLive(0, 0)
	if !dir.WaveCleared(0) || dir.WaveCleared(1) {
		t.Fatal("expected only wave 0 cleared")
	}
	if r := dir.DrainRewards(); len(r) != 1 || r[0].Reward != "bonus:20" {
		t.Fatalf("rewards = %+v, want bonus:20", r)
	}
	// Finish wave 1.
	if got := dir.Step(0.5, Rect{}, Vec2{}); len(got) != 1 || got[0].Enemy != "wisp" {
		t.Fatalf("wave 1 first spawn = %+v", got)
	}
	if got := dir.Step(0.5, Rect{}, Vec2{}); len(got) != 1 {
		t.Fatalf("wave 1 second spawn = %+v", got)
	}
	dir.SetWaveLive(1, 0)
	if !dir.AllWavesCleared() {
		t.Fatal("expected all waves cleared")
	}
	if r := dir.DrainRewards(); len(r) != 1 || r[0].Reward != "bonus:30" {
		t.Fatalf("rewards = %+v, want bonus:30", r)
	}
}

func TestTimedWaveDurationClearsAutomatically(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 10,
		Waves: []Wave{
			{At: 1, Duration: 2, Reward: "timed-ok", Groups: []Group{{Enemy: "bat", Count: 1}}},
		},
	}
	dir := NewDirector(d, random.New(1))
	dir.Step(2, Rect{}, Vec2{})
	if dir.WaveCleared(0) {
		t.Fatal("wave cleared before duration elapsed")
	}
	dir.Step(1, Rect{}, Vec2{})
	if !dir.WaveCleared(0) {
		t.Fatal("wave did not clear after duration elapsed")
	}
	if r := dir.DrainRewards(); len(r) != 1 || r[0].Reward != "timed-ok" {
		t.Fatalf("rewards = %+v", r)
	}
}

func TestCurveCapRampAndBudgets(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 160,
		Curves: []Curve{
			{
				Budgets: map[string]int{"golem": 2},
				Keyframes: []Keyframe{
					{At: 0, Rate: 100, MaxLive: 15, Mix: map[string]float64{"bat": 1, "golem": 1}},
					{At: 300, Rate: 100, MaxLive: 160, Mix: map[string]float64{"bat": 1, "golem": 1}},
				},
			},
		},
	}
	dir := NewDirector(d, random.New(7))
	view := Rect{Min: Vec2{-10, -10}, Max: Vec2{10, 10}}

	// At t=1s, cap is ~15 (15 + 145/300 = 15.48 -> 15).
	got := dir.Step(1, view, Vec2{})
	if len(got) != 15 {
		t.Fatalf("at t=1s emitted %d spawns, want 15", len(got))
	}
	golems := 0
	for _, s := range got {
		if s.Wave != -1 || s.Curve != 0 {
			t.Fatalf("curve spawn indices = (wave=%d, curve=%d), want (-1, 0)", s.Wave, s.Curve)
		}
		if s.Enemy == "golem" {
			golems++
		}
	}
	if golems > 2 {
		t.Fatalf("golem budget exceeded: got %d, want <= 2", golems)
	}

	// Jump to t=150s (halfway): cap should be floor(15 + 145*0.5) = 87.
	dir.SkipDue()
	got = dir.Step(149, view, Vec2{})
	if len(got) != 72 || dir.Live() != 87 {
		t.Fatalf("at t=150s emitted %d live = %d (CurveMaxLive=%d), want 72 and 87", len(got), dir.Live(), dir.CurveMaxLive(0))
	}
	// Release golem budget and confirm golems can spawn again.
	dir.SetLive(0)
	dir.SetLiveKind("golem", 0)
	got = dir.Step(150, view, Vec2{})
	if dir.Live() != 160 {
		t.Fatalf("at t=300s live = %d, want 160", dir.Live())
	}
	golems = 0
	for _, s := range got {
		if s.Enemy == "golem" {
			golems++
		}
	}
	if golems > 2 {
		t.Fatalf("after reset golem budget exceeded: %d", golems)
	}
	// Runtime SetMaxLive overrides curve cap.
	dir.SetMaxLive(20)
	if dir.CurveMaxLive(0) != 20 {
		t.Fatalf("CurveMaxLive with SetMaxLive(20) = %d, want 20", dir.CurveMaxLive(0))
	}
}

func TestCurveAppendStepZeroAllocations(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 1 << 20,
		Curves: []Curve{
			{
				Budgets: map[string]int{"golem": 1 << 19},
				SpawnAt: &SpawnAt{Kind: ShapeRectEdge, Margin: 16},
				Keyframes: []Keyframe{
					{At: 0, Rate: 120, Mix: map[string]float64{"bat": 3, "golem": 1}},
					{At: 60, Rate: 240, Mix: map[string]float64{"bat": 2, "golem": 2}},
				},
			},
		},
	}
	dir := NewDirector(d, random.New(3))
	view := Rect{Min: Vec2{-100, -100}, Max: Vec2{100, 100}}
	buf := make([]Spawn, 0, 16)
	allocs := testing.AllocsPerRun(100, func() {
		buf = dir.AppendStep(buf[:0], 1.0/60, view, Vec2{})
	})
	if allocs != 0 {
		t.Fatalf("curve AppendStep allocated %v per step, want 0", allocs)
	}
	if len(buf) == 0 {
		t.Fatal("curve AppendStep emitted nothing")
	}
}

func TestRectEdgePositionOutsideViewAndEdges(t *testing.T) {
	view := Rect{Min: Vec2{X: 0, Y: 0}, Max: Vec2{X: 200, Y: 100}}
	s := random.New(11)
	for range 200 {
		p := RectEdgePosition(s, view, 10, "any")
		if view.Contains(p) {
			t.Fatalf("RectEdgePosition(%+v) fell inside view %+v", p, view)
		}
	}
	for _, tc := range []struct {
		edge  string
		check func(Vec2) bool
	}{
		{"top", func(p Vec2) bool { return p.Y == -10 && p.X >= -10 && p.X <= 210 }},
		{"bottom", func(p Vec2) bool { return p.Y == 110 && p.X >= -10 && p.X <= 210 }},
		{"left", func(p Vec2) bool { return p.X == -10 && p.Y >= -10 && p.Y <= 110 }},
		{"right", func(p Vec2) bool { return p.X == 210 && p.Y >= -10 && p.Y <= 110 }},
	} {
		for range 50 {
			p := RectEdgePosition(s, view, 10, tc.edge)
			if !tc.check(p) {
				t.Fatalf("edge %q produced %+v", tc.edge, p)
			}
		}
	}
}

func TestStateRoundTripCurvesAndCalledWaves(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 100,
		Waves: []Wave{
			{Clear: ClearCalled, Reward: "r1", Groups: []Group{{Enemy: "bat", Count: 3, Interval: 0.5}}},
		},
		Curves: []Curve{
			{
				Budgets: map[string]int{"golem": 5},
				Keyframes: []Keyframe{
					{At: 0, Rate: 4, Mix: map[string]float64{"bat": 2, "golem": 1}},
					{At: 10, Rate: 8, Mix: map[string]float64{"bat": 1, "golem": 2}},
				},
			},
		},
	}
	view := Rect{Min: Vec2{-50, -50}, Max: Vec2{50, 50}}
	a := NewDirector(d, random.New(99))
	a.CallWave()
	a.Step(0.75, view, Vec2{})
	st := a.State()

	b := NewDirector(d, random.New(1))
	b.SetState(st)

	for range 10 {
		sa := a.Step(0.25, view, Vec2{})
		sb := b.Step(0.25, view, Vec2{})
		if !slices.EqualFunc(sa, sb, sameSpawn) {
			t.Fatalf("diverged after restore:\na=%+v\nb=%+v", sa, sb)
		}
	}
}

func TestLoadFSAndValidationRefusals(t *testing.T) {
	fsys := fstest.MapFS{
		"waves.spawn.yaml": {Data: []byte("version: 1\nmaxLive: 5\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n")},
	}
	if _, err := LoadFS(fsys, "waves.spawn.yaml"); err != nil {
		t.Fatalf("LoadFS valid: %v", err)
	}
	if _, err := LoadFS(fsys, "missing.spawn.yaml"); err == nil {
		t.Fatal("LoadFS accepted missing file")
	}

	for name, src := range map[string]string{
		"empty":                  "  \n",
		"bad clear":              "version: 1\nmaxLive: 1\nwaves:\n  - clear: forever\n",
		"duration on allDead":    "version: 1\nmaxLive: 1\nwaves:\n  - clear: allDead\n    duration: 2\n",
		"negative delay":         "version: 1\nmaxLive: 1\nwaves:\n  - groups:\n      - {enemy: bat, count: 1, delay: -1}\n",
		"ringRadius and spawnAt": "version: 1\nmaxLive: 1\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        ringRadius: 5\n        spawnAt: {kind: ring, margin: 5}\n",
		"unknown point":          "version: 1\nmaxLive: 1\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt: {kind: point, name: nope}\n",
		"unknown path":           "version: 1\nmaxLive: 1\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt: {kind: path, name: nope}\n",
		"empty path":             "version: 1\nmaxLive: 1\npaths:\n  road: []\n",
		"point both name+inline": "version: 1\nmaxLive: 1\npoints:\n  a: {x: 1, y: 2}\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt: {kind: point, name: a, point: {x: 1, y: 2}}\n",
		"bad edge":               "version: 1\nmaxLive: 1\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt: {kind: rectEdge, edge: diagonal}\n",
		"inverted rect":          "version: 1\nmaxLive: 1\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt: {kind: rectEdge, rect: {min: {x: 10, y: 0}, max: {x: 5, y: 5}}}\n",
		"curve no keyframes":     "version: 1\nmaxLive: 1\ncurves:\n  - keyframes: []\n",
		"curve bad budget":       "version: 1\nmaxLive: 1\ncurves:\n  - budgets: {bat: 0}\n    keyframes:\n      - {at: 0, rate: 1, mix: {bat: 1}}\n",
		"curve zero mix":         "version: 1\nmaxLive: 1\ncurves:\n  - keyframes:\n      - {at: 0, rate: 1, mix: {bat: 0}}\n",
		"curve unordered":        "version: 1\nmaxLive: 1\ncurves:\n  - keyframes:\n      - {at: 5, rate: 1, mix: {bat: 1}}\n      - {at: 2, rate: 2, mix: {bat: 1}}\n",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: Parse accepted invalid YAML:\n%s", name, src)
		}
	}
}

func TestCurveZeroRateBreatherAndZeroMixEndpoint(t *testing.T) {
	// Area on [0,10] is 0.5*(2+0)*10 = 10, so spawn #10 lands at exact t=10
	// where keyframe 1 has rate=0 and an empty mix. The director must take the
	// left-limit mix instead of deadlocking the curve forever.
	d := &Document{
		Version: 1,
		MaxLive: 100,
		Curves: []Curve{
			{
				Keyframes: []Keyframe{
					{At: 0, Rate: 2, Mix: map[string]float64{"bat": 1}},
					{At: 10, Rate: 0, Mix: map[string]float64{}},
					{At: 15, Rate: 0, Mix: map[string]float64{}},
					{At: 25, Rate: 2, Mix: map[string]float64{"golem": 1}},
				},
			},
		},
	}
	if err := Validate(d); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	dir := NewDirector(d, random.New(5))
	view := Rect{Min: Vec2{-10, -10}, Max: Vec2{10, 10}}

	first := dir.Step(10, view, Vec2{})
	if len(first) != 10 {
		t.Fatalf("t=10 emitted %d spawns, want 10", len(first))
	}
	for i, s := range first {
		if s.Enemy != "bat" {
			t.Fatalf("spawn %d = %q, want bat", i, s.Enemy)
		}
	}
	// Zero-rate breather [10, 15] emits nothing.
	if mid := dir.Step(5, view, Vec2{}); len(mid) != 0 {
		t.Fatalf("zero-rate segment emitted %+v", mid)
	}
	// Ramp back up on [15, 25] emits 10 golems.
	second := dir.Step(10, view, Vec2{})
	if len(second) != 10 {
		t.Fatalf("t=25 emitted %d spawns, want 10", len(second))
	}
	for i, s := range second {
		if s.Enemy != "golem" {
			t.Fatalf("second spawn %d = %q, want golem", i, s.Enemy)
		}
	}

	// Ensure left-limit fallback never bypasses budgets when raw mix is non-empty.
	budgetDoc := &Document{
		Version: 1,
		MaxLive: 100,
		Curves: []Curve{
			{
				Budgets: map[string]int{"golem": 1},
				Keyframes: []Keyframe{
					{At: 0, Rate: 2, Mix: map[string]float64{"bat": 1}},
					{At: 10, Rate: 0, Mix: map[string]float64{"golem": 1}},
				},
			},
		},
	}
	bdir := NewDirector(budgetDoc, random.New(6))
	bdir.SetLiveKind("golem", 1)
	got := bdir.Step(10, view, Vec2{})
	if len(got) != 9 {
		t.Fatalf("budgeted endpoint emitted %d spawns, want 9 (10th blocked by golem budget)", len(got))
	}
	bdir.SetLiveKind("golem", 0)
	got = bdir.Step(1, view, Vec2{})
	if len(got) != 1 || got[0].Enemy != "golem" {
		t.Fatalf("after releasing golem budget got %+v, want 1 golem", got)
	}
}

func TestCurveHugeFiniteDtDoesNotOverflow(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 5,
		Curves: []Curve{
			{
				Keyframes: []Keyframe{
					{At: 0, Rate: 10, Mix: map[string]float64{"bat": 1}},
				},
			},
		},
	}
	dir := NewDirector(d, random.New(1))
	got := dir.Step(1e20, Rect{Min: Vec2{-10, -10}, Max: Vec2{10, 10}}, Vec2{})
	if len(got) != 5 {
		t.Fatalf("huge finite dt emitted %d spawns, want MaxLive=5", len(got))
	}
}

func TestRectEdgePositionDegenerateAndBadMargins(t *testing.T) {
	s := random.New(13)
	// Point rect with 0, negative, NaN, and Inf margins must not panic and must stay finite.
	pt := Rect{Min: Vec2{X: 5, Y: -3}, Max: Vec2{X: 5, Y: -3}}
	for _, margin := range []float64{0, -4, math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, edge := range []string{"", "any", "top", "bottom", "left", "right"} {
			p := RectEdgePosition(s, pt, margin, edge)
			if p != (Vec2{X: 5, Y: -3}) {
				t.Fatalf("RectEdgePosition(point, margin=%v, edge=%q) = %+v, want {5 -3}", margin, edge, p)
			}
		}
	}
	// Inverted rect and degenerate line segments stay on the expanded perimeter.
	inv := Rect{Min: Vec2{X: 20, Y: 10}, Max: Vec2{X: 0, Y: -10}}
	for range 50 {
		p := RectEdgePosition(s, inv, 2, "any")
		if !(p.X >= -2) || !(p.X <= 22) || !(p.Y >= -12) || !(p.Y <= 12) {
			t.Fatalf("inverted rect produced out-of-bounds %+v", p)
		}
	}
	// Extreme aspect ratio must stay within [minY, maxY] on every edge.
	wide := Rect{Min: Vec2{X: 0, Y: 0}, Max: Vec2{X: 1e16, Y: 1.5}}
	for range 100 {
		p := RectEdgePosition(s, wide, 0, "any")
		if !(p.X >= 0) || !(p.X <= 1e16) || !(p.Y >= 0) || !(p.Y <= 1.5) {
			t.Fatalf("extreme aspect ratio rect produced out-of-bounds %+v", p)
		}
	}
}

func TestCalledWaveDelayAndSkipDue(t *testing.T) {
	d := &Document{
		Version: 1,
		MaxLive: 10,
		Waves: []Wave{
			{At: 2, Clear: ClearCalled, Groups: []Group{{Enemy: "bat", Count: 2, Interval: 0.5}}},
		},
	}
	dir := NewDirector(d, random.New(2))
	if _, _, ok := dir.NextWaveIn(); ok {
		t.Fatal("uncalled wave should not report NextWaveIn")
	}
	idx, ok := dir.CallWave()
	if !ok || idx != 0 || !dir.WaveSpawning(0) {
		t.Fatalf("CallWave = (%d, %v), WaveSpawning=%v", idx, ok, dir.WaveSpawning(0))
	}
	w, wait, ok := dir.NextWaveIn()
	if !ok || w != 0 || wait != 2 {
		t.Fatalf("NextWaveIn = (%d, %v, %v), want (0, 2, true)", w, wait, ok)
	}
	// SkipDue before the wave's start delay drops nothing.
	if dropped := dir.SkipDue(); dropped != 0 {
		t.Fatalf("SkipDue before wave start dropped %d, want 0", dropped)
	}
	if got := dir.Step(1.5, Rect{}, Vec2{}); len(got) != 0 {
		t.Fatalf("during called wave delay emitted %+v", got)
	}
	// Save/restore mid-delay preserves remaining delay.
	st := dir.State()
	clone := NewDirector(d, random.New(99))
	clone.SetState(st)
	if got := clone.Step(0.5, Rect{}, Vec2{}); len(got) != 1 || got[0].Enemy != "bat" {
		t.Fatalf("after called wave delay emitted %+v, want 1 bat", got)
	}
}
