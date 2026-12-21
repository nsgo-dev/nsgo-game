package spawn

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// sameSpawn compares two spawns field by field, since Spawn.Path makes Spawn unusable with ==.
func sameSpawn(a, b Spawn) bool {
	return a.Enemy == b.Enemy && a.Position == b.Position && a.Wave == b.Wave && a.Curve == b.Curve && a.SpawnPoint == b.SpawnPoint && slices.Equal(a.Path, b.Path)
}

func gatesDoc(at *SpawnAt, count int) *Document {
	return &Document{
		Version: 1,
		MaxLive: 100,
		Points: map[string]Vec2{
			"gate-a": {X: -100, Y: 0},
			"gate-b": {X: 0, Y: -100},
			"gate-c": {X: 100, Y: 0},
		},
		Paths: map[string][]Vec2{
			"north": {{X: 0, Y: -200}, {X: 0, Y: -50}, {X: 0, Y: 0}},
			"south": {{X: 0, Y: 200}, {X: 20, Y: 100}},
		},
		Waves: []Wave{{Groups: []Group{{Enemy: "imp", Count: count, SpawnAt: at}}}},
	}
}

func spawnPoints(spawns []Spawn) []string {
	names := make([]string, len(spawns))
	for i, s := range spawns {
		names[i] = s.SpawnPoint
	}
	return names
}

func TestNamesCyclePlacesGroupSpawnsInTurn(t *testing.T) {
	for _, pick := range []SpawnPick{"", PickCycle} {
		d := gatesDoc(&SpawnAt{Kind: ShapePoint, Names: []string{"gate-a", "gate-b", "gate-c"}, Pick: pick}, 7)
		if err := Validate(d); err != nil {
			t.Fatalf("pick %q: Validate: %v", pick, err)
		}
		before := random.New(3).State()
		stream := random.New(3)
		got := NewDirector(d, stream).Step(0.1, Rect{}, Vec2{})
		want := []string{"gate-a", "gate-b", "gate-c", "gate-a", "gate-b", "gate-c", "gate-a"}
		if !slices.Equal(spawnPoints(got), want) {
			t.Fatalf("pick %q placed spawns at %v, want %v", pick, spawnPoints(got), want)
		}
		for i, s := range got {
			if s.Position != d.Points[want[i]] || s.Path != nil {
				t.Fatalf("pick %q spawn %d = %+v, want position %v and no path", pick, i, s, d.Points[want[i]])
			}
		}
		if stream.State() != before {
			t.Fatalf("pick %q drew from the stream, so it would shift every later random draw", pick)
		}
	}
}

func TestNamesCycleContinuesAcrossStepsAndCurves(t *testing.T) {
	d := gatesDoc(nil, 1)
	d.Waves = nil
	d.Curves = []Curve{{
		SpawnAt:   &SpawnAt{Kind: ShapePoint, Names: []string{"gate-c", "gate-a"}},
		Keyframes: []Keyframe{{At: 0, Rate: 4, Mix: map[string]float64{"bat": 1}}},
	}}
	dir := NewDirector(d, random.New(1))
	var got []Spawn
	for range 8 {
		got = dir.AppendStep(got, 0.25, Rect{}, Vec2{})
	}
	if len(got) < 6 {
		t.Fatalf("curve emitted %d spawns in 2 seconds at 4/s", len(got))
	}
	for i, s := range got {
		want := []string{"gate-c", "gate-a"}[i%2]
		if s.SpawnPoint != want || s.Position != d.Points[want] || s.Curve != 0 {
			t.Fatalf("curve spawn %d = %+v, want %s", i, s, want)
		}
	}
}

func TestNamesRandomRepeatsForTheSameSeed(t *testing.T) {
	at := &SpawnAt{Kind: ShapePoint, Names: []string{"gate-a", "gate-b", "gate-c"}, Pick: PickRandom}
	run := func(seed uint64) []string {
		return spawnPoints(NewDirector(gatesDoc(at, 30), random.New(seed)).Step(0.1, Rect{}, Vec2{}))
	}
	a, b := run(11), run(11)
	if !slices.Equal(a, b) {
		t.Fatalf("seed 11 gave %v, then %v", a, b)
	}
	seen := map[string]int{}
	for _, name := range a {
		seen[name]++
	}
	if len(seen) != 3 {
		t.Fatalf("30 random picks used %v, want all three gates", seen)
	}
	if c := run(12); slices.Equal(a, c) {
		t.Fatalf("seeds 11 and 12 gave the same picks %v", a)
	}
}

func TestNamesRandomResumesFromState(t *testing.T) {
	d := gatesDoc(&SpawnAt{Kind: ShapePath, Names: []string{"north", "south"}, Pick: PickRandom}, 12)
	d.Waves[0].Groups[0].Interval = 0.5
	a := NewDirector(d, random.New(5))
	a.Step(1, Rect{}, Vec2{})
	b := NewDirector(d, random.New(99))
	b.SetState(a.State())
	for range 5 {
		x := a.Step(0.5, Rect{}, Vec2{})
		y := b.Step(0.5, Rect{}, Vec2{})
		if !slices.EqualFunc(x, y, sameSpawn) {
			t.Fatalf("restored director emitted %+v, the original %+v", y, x)
		}
	}
}

func TestPathSpawnsCarryTheirWaypoints(t *testing.T) {
	d := gatesDoc(&SpawnAt{Kind: ShapePath, Names: []string{"north", "south"}}, 4)
	d.Waves[0].Groups = append(d.Waves[0].Groups, Group{Enemy: "orc", Count: 1, SpawnAt: &SpawnAt{Kind: ShapePath, Name: "south"}})
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
	got := NewDirector(d, random.New(1)).Step(0.1, Rect{}, Vec2{})
	want := []string{"north", "south", "north", "south", "south"}
	if !slices.Equal(spawnPoints(got), want) {
		t.Fatalf("path spawns used %v, want %v", spawnPoints(got), want)
	}
	for i, s := range got {
		path := d.Paths[want[i]]
		if !slices.Equal(s.Path, path) || s.Position != path[0] {
			t.Fatalf("spawn %d = %+v, want path %v starting at %v", i, s, path, path[0])
		}
		// A capacity equal to the length makes an append by the game copy instead of writing into the director's waypoints.
		if cap(s.Path) != len(s.Path) {
			t.Fatalf("spawn %d path has capacity %d beyond its %d waypoints", i, cap(s.Path), len(s.Path))
		}
	}
}

func TestPointAndRingSpawnsCarryNoPath(t *testing.T) {
	for _, at := range []*SpawnAt{nil, {Kind: ShapePoint, Name: "gate-a"}, {Kind: ShapeRing}, {Kind: ShapeRectEdge}} {
		got := NewDirector(gatesDoc(at, 1), random.New(1)).Step(0.1, Rect{Max: Vec2{X: 10, Y: 10}}, Vec2{})
		if len(got) != 1 || got[0].Path != nil {
			t.Fatalf("spawnAt %+v emitted %+v, want one spawn without a path", at, got)
		}
	}
}

func TestAppendStepWithNamedPathsDoesNotAllocate(t *testing.T) {
	d := gatesDoc(&SpawnAt{Kind: ShapePath, Names: []string{"north", "south"}, Pick: PickRandom}, 1<<20)
	d.MaxLive = 1 << 20
	d.Waves[0].Groups[0].Interval = 0.01
	dir := NewDirector(d, random.New(1))
	buf := make([]Spawn, 0, 8)
	allocs := testing.AllocsPerRun(100, func() {
		buf = dir.AppendStep(buf[:0], 1.0/60, Rect{}, Vec2{})
	})
	if allocs != 0 {
		t.Fatalf("AppendStep with named paths allocated %v per step, want 0", allocs)
	}
	if len(buf) == 0 || buf[0].Path == nil {
		t.Fatalf("AppendStep emitted %+v, want path spawns", buf)
	}
}

func TestNewDirectorCopiesNames(t *testing.T) {
	names := []string{"gate-a", "gate-b"}
	d := gatesDoc(&SpawnAt{Kind: ShapePoint, Names: names}, 2)
	dir := NewDirector(d, random.New(1))
	names[0] = "gate-c"
	if got := spawnPoints(dir.Step(0.1, Rect{}, Vec2{})); !slices.Equal(got, []string{"gate-a", "gate-b"}) {
		t.Fatalf("director followed a later edit of the caller's names: %v", got)
	}
}

func TestParseNamesAndPick(t *testing.T) {
	src := "version: 1\nmaxLive: 10\npoints:\n  a:\n    x: 1\n    \"y\": 2\n  b:\n    x: 3\n    \"y\": 4\nwaves:\n  - groups:\n      - enemy: bat\n        count: 3\n        spawnAt:\n          kind: point\n          names:\n            - a\n            - b\n          pick: random\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	at := d.Waves[0].Groups[0].SpawnAt
	if !slices.Equal(at.Names, []string{"a", "b"}) || at.Pick != PickRandom {
		t.Fatalf("parsed spawnAt %+v", at)
	}
	out, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != src {
		t.Fatalf("round trip changed the file:\n%s\nwant:\n%s", out, src)
	}
}

func TestValidateRefusesBadNames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		at    SpawnAt
		field string
	}{
		{"name and names", SpawnAt{Kind: ShapePoint, Name: "gate-a", Names: []string{"gate-b"}}, "waves[0].groups[0].spawnAt.name"},
		{"empty names", SpawnAt{Kind: ShapePoint, Names: []string{}}, "waves[0].groups[0].spawnAt.names"},
		{"unknown point", SpawnAt{Kind: ShapePoint, Names: []string{"gate-a", "gate-z"}}, "waves[0].groups[0].spawnAt.names[1]"},
		{"path name as point", SpawnAt{Kind: ShapePoint, Names: []string{"north"}}, "waves[0].groups[0].spawnAt.names[0]"},
		{"unknown path", SpawnAt{Kind: ShapePath, Names: []string{"north", "gate-a"}}, "waves[0].groups[0].spawnAt.names[1]"},
		{"names with point", SpawnAt{Kind: ShapePoint, Names: []string{"gate-a"}, Point: &Vec2{}}, "waves[0].groups[0].spawnAt"},
		{"names with step", SpawnAt{Kind: ShapePoint, Names: []string{"gate-a"}, Step: &Vec2{X: 1}}, "waves[0].groups[0].spawnAt"},
		{"names on ring", SpawnAt{Kind: ShapeRing, Names: []string{"gate-a"}}, "waves[0].groups[0].spawnAt.names"},
		{"names on rectEdge", SpawnAt{Kind: ShapeRectEdge, Names: []string{"gate-a"}}, "waves[0].groups[0].spawnAt.names"},
		{"pick without names", SpawnAt{Kind: ShapePoint, Name: "gate-a", Pick: PickRandom}, "waves[0].groups[0].spawnAt.pick"},
		{"unknown pick", SpawnAt{Kind: ShapePoint, Names: []string{"gate-a"}, Pick: "shuffle"}, "waves[0].groups[0].spawnAt.pick"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := tc.at
			err := Validate(gatesDoc(&at, 1))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Validate = %v, want a *loaderr.Error at %s", err, tc.field)
			}
		})
	}
	d := gatesDoc(nil, 1)
	d.Waves = nil
	d.Curves = []Curve{{SpawnAt: &SpawnAt{Kind: ShapePath, Names: []string{"west"}}, Keyframes: []Keyframe{{Rate: 1, Mix: map[string]float64{"bat": 1}}}}}
	var le *loaderr.Error
	if err := Validate(d); !errors.As(err, &le) || le.Field != "curves[0].spawnAt.names[0]" {
		t.Fatalf("curve with an unknown path name: Validate = %v", err)
	}
}
