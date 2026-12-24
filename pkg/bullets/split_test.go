package bullets_test

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/bullets"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/random/randomtest"
)

func readSplitFixture(t testing.TB) (*bullets.File, []byte) {
	t.Helper()
	data, err := os.ReadFile("testdata/split.yaml")
	if err != nil {
		t.Fatal(err)
	}
	f, err := bullets.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return f, data
}

// angleDiff returns a-b in degrees, wrapped to [-180, 180].
func angleDiff(a, b float64) float64 { return math.Remainder(a-b, 360) }

func TestSplitFixtureRoundTrip(t *testing.T) {
	f, data := readSplitFixture(t)
	out, err := bullets.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("Encode changed the file:\n%s\nwant:\n%s", out, data)
	}
	sprinkler, _ := f.Pattern("sprinkler")
	if sprinkler.Sweep != 45 || sprinkler.SweepPeriod != 2*time.Second {
		t.Errorf("sprinkler sweep %v period %v", sprinkler.Sweep, sprinkler.SweepPeriod)
	}
	flower, _ := f.Pattern("flower")
	if want := []float32{1, 1.25, 1.5, 1.6, 1.5, 1.25, 1, 0.9}; !reflect.DeepEqual(flower.SpeedCurve, want) {
		t.Errorf("flower speedCurve %v, want %v", flower.SpeedCurve, want)
	}
	shell, _ := f.Pattern("shell")
	burst, _ := f.Pattern("burst")
	if *shell.Then != (bullets.Then{Pattern: "burst"}) || *burst.Then != (bullets.Then{Pattern: "spark", After: 600 * time.Millisecond}) {
		t.Errorf("then = %+v and %+v", *shell.Then, *burst.Then)
	}

	// An empty speedCurve is no curve: it encodes as if left out.
	const empty = "version: 1\npatterns:\n  - name: a\n    kind: ring\n    count: 4\n    speed: 10\n    speedCurve: []\n    shots: 1\n"
	g, err := bullets.Parse([]byte(empty))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if g.Patterns[0].SpeedCurve != nil {
		t.Fatalf("empty speedCurve parsed as %#v, want nil", g.Patterns[0].SpeedCurve)
	}
	if out, _ := bullets.Encode(g); strings.Contains(string(out), "speedCurve") {
		t.Fatalf("an empty speedCurve was written:\n%s", out)
	}
}

func TestSweepFollowsSine(t *testing.T) {
	const (
		angle    = 10
		spin     = 3
		sweep    = 40
		interval = 70 * time.Millisecond
		period   = 900 * time.Millisecond
	)
	f := bullets.NewField(nil, 0)
	p := bullets.Pattern{Name: "wave", Kind: bullets.Ring, Count: 2, Speed: 10, Angle: angle, Spin: spin, Sweep: sweep, SweepPeriod: period, Shots: 40, Interval: interval, Delay: 250 * time.Millisecond}
	e := mustEmitter(t, f, p, 1)
	for range 240 {
		f.Update(step)
		e.Update(step)
	}
	if e.Shots() != 40 || f.Len() != 80 {
		t.Fatalf("fired %d shots and %d bullets, want 40 and 80", e.Shots(), f.Len())
	}
	turnedBack := false
	for i, b := range f.Bullets() {
		shot := b.Shot
		tSec := (time.Duration(shot) * interval).Seconds()
		want := angle + float64(shot)*spin + sweep*math.Sin(2*math.Pi*tSec/period.Seconds()) + float64(i%2)*180
		if d := angleDiff(float64(degrees(b.Heading)), want); !(math.Abs(d) <= 1e-3) {
			t.Errorf("shot %d bullet %d heading %v°, want %v°", shot, i%2, degrees(b.Heading), math.Remainder(want, 360))
		}
		if i >= 2 && i%2 == 0 && angleDiff(float64(degrees(b.Heading)), float64(degrees(f.Bullets()[i-2].Heading))) < 0 {
			turnedBack = true
		}
	}
	if !turnedBack {
		t.Fatal("the sweep never swung back against its spin")
	}

	// The wave is reduced modulo the period in whole nanoseconds, so a shot fired after a very long run still lands on the sine.
	long := mustEmitter(t, f, bullets.Pattern{Name: "long", Kind: bullets.Ring, Count: 1, Sweep: 30, SweepPeriod: 3 * time.Second, Shots: 0, Interval: time.Second}, 1)
	f.Clear()
	long.Update(1000000*time.Hour + time.Second/2)
	// Shot k fires k seconds in, a third of a period on from shot k-1, however large k grows.
	if f.Len() == 0 || f.Bullets()[0].Shot < 3_000_000_000 {
		t.Fatalf("a long run left %d bullets", f.Len())
	}
	for _, b := range f.Bullets() {
		want := 30 * math.Sin(2*math.Pi*float64(b.Shot%3)/3)
		if h := float64(degrees(b.Heading)); !(math.Abs(angleDiff(h, want)) <= 1e-3) {
			t.Fatalf("shot %d heading %v°, want %v°", b.Shot, h, want)
		}
	}
}

func TestSpeedCurve(t *testing.T) {
	f := bullets.NewField(nil, 0)
	curve := []float32{1, 2, 0.5}
	ring := mustEmitter(t, f, bullets.Pattern{Name: "rose", Kind: bullets.Ring, Count: 8, Speed: 40, SpeedCurve: curve, Shots: 1}, 1)
	ring.Update(time.Nanosecond)
	for i, b := range f.Bullets() {
		if want := 40 * curve[i%len(curve)]; b.Speed != want {
			t.Errorf("ring bullet %d speed %v, want %v", i, b.Speed, want)
		}
	}

	f.Clear()
	fan := mustEmitter(t, f, bullets.Pattern{Name: "fan", Kind: bullets.Aimed, Count: 5, Speed: 100, Spread: 60, SpeedCurve: []float32{1, 1.5, 2, 1.5, 1}, Shots: 1}, 1)
	fan.TargetX = 1
	fan.Update(time.Nanosecond)
	for i, want := range []float32{100, 150, 200, 150, 100} {
		if b := f.Bullets()[i]; b.Speed != want {
			t.Errorf("fan bullet %d speed %v, want %v", i, b.Speed, want)
		}
	}

	// Jitter varies the curved speed and draws the same numbers as without a curve.
	f.Clear()
	plain := bullets.Pattern{Name: "j", Kind: bullets.Ring, Count: 4, Speed: 50, SpeedJitter: 5, AngleJitter: 3, Shots: 1}
	mustEmitter(t, f, plain, 9).Update(time.Nanosecond)
	var base []float32
	for _, b := range f.Bullets() {
		base = append(base, b.Speed)
	}
	f.Clear()
	curved := plain
	curved.SpeedCurve = []float32{2}
	mustEmitter(t, f, curved, 9).Update(time.Nanosecond)
	for i, b := range f.Bullets() {
		if !near(b.Speed, base[i]+50) {
			t.Errorf("jittered curved bullet %d speed %v, want %v", i, b.Speed, base[i]+50)
		}
	}
}

func TestSplitSpawnsAtLastPosition(t *testing.T) {
	data := []byte(`version: 1
patterns:
  - name: shell
    kind: ring
    count: 1
    speed: 100
    angle: 90
    shots: 1
    lifetime: 500ms
    then:
      pattern: ring
  - name: ring
    kind: ring
    count: 4
    speed: 50
    shots: 1
    lifetime: 2s
`)
	file, err := bullets.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f := bullets.NewField(nil, 0)
	e, err := file.NewEmitter(f, "shell", 1)
	if err != nil {
		t.Fatal(err)
	}
	e.X, e.Y = 30, 40
	var last math2d.Vec2
	for range 40 {
		if f.Len() == 1 && f.Bullets()[0].Pattern == "shell" {
			last = f.Bullets()[0].Pos()
		}
		f.Update(step)
		e.Update(step)
	}
	if got := patternNames(f); !reflect.DeepEqual(got, []string{"ring", "ring", "ring", "ring"}) {
		t.Fatalf("bullets %v, want the shell split into 4 ring bullets", got)
	}
	// The shell moved down at 100 points a second for exactly its 500ms lifetime before it split.
	splitAt := math2d.Vec2{X: 30, Y: 90}
	if !(last.Y < splitAt.Y) || !(last.Y >= splitAt.Y-100*float32(step.Seconds())-1e-3) {
		t.Fatalf("shell last seen at %v, want within a step before %v", last, splitAt)
	}
	for i, b := range f.Bullets() {
		// The ring is turned to the shell's heading, 90°.
		if want := float64(90 + i*90); !(math.Abs(angleDiff(float64(degrees(b.Heading)), want)) <= 1e-3) {
			t.Errorf("child %d heading %v°, want %v°", i, degrees(b.Heading), math.Remainder(want, 360))
		}
		from := b.Pos().Sub(math2d.Vec2{X: b.Velocity().X * float32(b.Age.Seconds()), Y: b.Velocity().Y * float32(b.Age.Seconds())})
		if !near(from.X, splitAt.X) || !near(from.Y, splitAt.Y) {
			t.Errorf("child %d started at %v, want the shell's split position %v", i, from, splitAt)
		}
		// The shell lived 40 steps' worth before the loop ended, and split 500ms into them.
		if b.Shot != 0 || b.Age != 40*step-500*time.Millisecond {
			t.Errorf("child %d shot %d age %v", i, b.Shot, b.Age)
		}
	}
}

func TestSplitAfterLongStepStartsWhereBulletSplits(t *testing.T) {
	data := []byte("version: 1\npatterns:\n  - name: shell\n    kind: ring\n    count: 1\n    speed: 100\n    shots: 1\n    then:\n      pattern: ring\n      after: 100ms\n  - name: ring\n    kind: ring\n    count: 2\n    speed: 50\n    shots: 1\n")
	file, err := bullets.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f := bullets.NewField(nil, 0)
	e, err := file.NewEmitter(f, "shell", 1)
	if err != nil {
		t.Fatal(err)
	}
	// A hitch: the shell is fired 500ms late, well past its 100ms split time, so it must not fly on past the spot where it splits.
	e.Update(500 * time.Millisecond)
	f.Update(step)
	if got := patternNames(f); !reflect.DeepEqual(got, []string{"ring", "ring"}) {
		t.Fatalf("bullets %v, want the shell split into 2 ring bullets", got)
	}
	splitAt := math2d.Vec2{X: 10, Y: 0}
	for i, b := range f.Bullets() {
		if want := 500*time.Millisecond + step - 100*time.Millisecond; b.Age != want {
			t.Errorf("child %d age %v, want %v", i, b.Age, want)
		}
		from := b.Pos().Sub(math2d.Vec2{X: b.Velocity().X * float32(b.Age.Seconds()), Y: b.Velocity().Y * float32(b.Age.Seconds())})
		if !near(from.X, splitAt.X) || !near(from.Y, splitAt.Y) {
			t.Errorf("child %d started at %v, want the shell's split position %v", i, from, splitAt)
		}
	}
}

func TestSplitChainsAndRunsWholeSubPattern(t *testing.T) {
	file, _ := readSplitFixture(t)
	f := bullets.NewField(testAtlas(), 0)
	e, err := file.NewEmitter(f, "shell", 3)
	if err != nil {
		t.Fatal(err)
	}
	e.X, e.Y, e.TargetX, e.TargetY = 100, 100, 100, 400
	seen := map[string]bool{}
	for range 6 * 60 {
		f.Update(step)
		e.Update(step)
		for _, b := range f.Bullets() {
			seen[fmt.Sprintf("%s%d", b.Pattern, b.Shot)] = true
			if b.Pattern == "spark" && b.Sprite.Frame.W != 0 {
				t.Fatal("a frameless sub-pattern's bullet has a frame")
			}
			if b.Pattern == "burst" && b.Sprite.Frame.W != 8 {
				t.Fatal("a sub-pattern's bullet does not draw its own frame")
			}
		}
	}
	// Each burst fires both of its shots, and each of its bullets splits into an aimed spark trio.
	for _, k := range []string{"shell0", "shell2", "burst0", "burst1", "spark0"} {
		if !seen[k] {
			t.Errorf("never saw %s; saw %v", k, seen)
		}
	}
	if f.Len() != 0 {
		t.Fatalf("%d bullets left after every chain ended: %v", f.Len(), patternNames(f))
	}

	// An aimed sub-pattern aims along its parent's heading: a spark trio centers on the burst bullet's heading.
	data := []byte("version: 1\npatterns:\n  - name: p\n    kind: ring\n    count: 1\n    speed: 10\n    angle: 30\n    shots: 1\n    then:\n      pattern: fan\n      after: 100ms\n  - name: fan\n    kind: aimed\n    count: 3\n    speed: 10\n    spread: 20\n    angle: 5\n    shots: 1\n")
	g, err := bullets.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f = bullets.NewField(nil, 0)
	e, err = g.NewEmitter(f, "p", 1)
	if err != nil {
		t.Fatal(err)
	}
	e.TargetX, e.TargetY = -100, -100
	for range 10 {
		f.Update(step)
		e.Update(step)
	}
	for i, want := range []float64{25, 35, 45} {
		if h := float64(degrees(f.Bullets()[i].Heading)); !(math.Abs(angleDiff(h, want)) <= 1e-3) {
			t.Errorf("fan bullet %d heading %v°, want %v°", i, h, want)
		}
	}
}

func TestSplitSameSeedSameChildren(t *testing.T) {
	file, _ := readSplitFixture(t)
	run := func(seed uint64) snapshot {
		f := bullets.NewField(testAtlas(), 64)
		e, err := file.NewEmitter(f, "shell", seed)
		if err != nil {
			t.Fatal(err)
		}
		e.X, e.Y = 200, 100
		var s snapshot
		for i := range 150 {
			e.TargetX, e.TargetY = float32(i), 300
			f.Update(step)
			e.Update(step)
		}
		for _, b := range f.Bullets() {
			s.X = append(s.X, b.X)
			s.Y = append(s.Y, b.Y)
			s.Speed = append(s.Speed, b.Speed)
			s.Heading = append(s.Heading, b.Heading)
			s.Shots = append(s.Shots, b.Shot)
		}
		return s
	}
	randomtest.AssertDeterministic(t, 3, func() snapshot { return run(42) })
	a := run(42)
	if len(a.X) == 0 {
		t.Fatal("the run left no bullets to compare")
	}
	if reflect.DeepEqual(a, run(43)) {
		t.Fatal("jittered sub-patterns spawned the same bullets for different seeds")
	}
}

func TestSplitOnlyByTime(t *testing.T) {
	data := []byte("version: 1\npatterns:\n  - name: p\n    kind: ring\n    count: 4\n    speed: 300\n    shots: 1\n    radius: 1\n    then:\n      pattern: c\n      after: 200ms\n  - name: c\n    kind: ring\n    count: 2\n    speed: 1\n    shots: 5\n    interval: 50ms\n")
	file, err := bullets.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f := bullets.NewField(nil, 0)
	f.Bounds = math2d.Rect{X: -10, Y: -1000, W: 20, H: 2000}
	e, err := file.NewEmitter(f, "p", 1)
	if err != nil {
		t.Fatal(err)
	}
	f.Update(step)
	e.Update(step)
	// Bullets leaving the bounds do not split: only the two heading up and down stay.
	for range 3 {
		f.Update(step)
	}
	f.RemoveFunc(func(b *bullets.Bullet) bool { return b.Heading < 0 })
	for range 20 {
		f.Update(step)
	}
	if got := patternNames(f); len(got) == 0 || got[0] != "c" || len(got) > 10 {
		t.Fatalf("bullets %v, want only children of the one bullet left", got)
	}
	n := f.Len()
	// Clear stops the running sub-pattern: no more of its 5 shots fire.
	f.Clear()
	for range 30 {
		f.Update(step)
	}
	if f.Len() != 0 || n >= 10 {
		t.Fatalf("after Clear the field holds %d (had %d mid-pattern)", f.Len(), n)
	}
}

func TestSplitSteadyStateDoesNotAllocate(t *testing.T) {
	data := []byte("version: 1\npatterns:\n  - name: p\n    kind: spiral\n    count: 8\n    speed: 100\n    spin: 7\n    shots: 0\n    interval: 50ms\n    then:\n      pattern: c\n      after: 300ms\n  - name: c\n    kind: ring\n    count: 3\n    speed: 60\n    angleJitter: 5\n    shots: 2\n    interval: 100ms\n    lifetime: 400ms\n")
	file, err := bullets.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f := bullets.NewField(nil, 1024)
	e, err := file.NewEmitter(f, "p", 1)
	if err != nil {
		t.Fatal(err)
	}
	for range 120 {
		f.Update(step)
		e.Update(step)
	}
	if allocs := testing.AllocsPerRun(30, func() {
		f.Update(step)
		e.Update(step)
	}); allocs != 0 {
		t.Fatalf("a steady stream of splits allocated %v times a step", allocs)
	}
}

func TestSplitEmitterErrors(t *testing.T) {
	file, _ := readSplitFixture(t)
	shell, _ := file.Pattern("shell")
	if _, err := bullets.NewEmitter(bullets.NewField(testAtlas(), 0), shell, 1); err == nil || !strings.Contains(err.Error(), "File.NewEmitter") {
		t.Fatalf("NewEmitter of a pattern with a then: %v, want an error pointing at File.NewEmitter", err)
	}
	if _, err := file.NewEmitter(bullets.NewField(testAtlas(), 0), "missing", 1); err == nil {
		t.Fatal("File.NewEmitter found a missing pattern")
	}
	if _, err := file.NewEmitter(nil, "shell", 1); err == nil {
		t.Fatal("File.NewEmitter took a nil field")
	}
	// The sub-pattern burst draws orb, which this atlas lacks.
	atlas := testAtlas()
	delete(atlas.Frames, "orb")
	if _, err := file.NewEmitter(bullets.NewField(atlas, 0), "shell", 1); err == nil || !strings.Contains(err.Error(), "burst") {
		t.Fatalf("File.NewEmitter with a sub-pattern frame missing: %v", err)
	}
	bad := *file
	bad.Version = 2
	if _, err := bad.NewEmitter(bullets.NewField(testAtlas(), 0), "shell", 1); err == nil {
		t.Fatal("File.NewEmitter took an invalid file")
	}

	// The emitter fires a copy: changing the pattern it was made from, or the copy Pattern returns, changes nothing.
	flower, _ := file.Pattern("flower")
	e, err := file.NewEmitter(bullets.NewField(testAtlas(), 0), "flower", 1)
	if err != nil {
		t.Fatal(err)
	}
	flower.SpeedCurve[0] = 9
	got := e.Pattern()
	got.SpeedCurve[1] = 9
	if c := e.Pattern().SpeedCurve; c[0] != 1 || c[1] != 1.25 {
		t.Fatalf("emitter speedCurve %v changed with its source", c)
	}
}

func TestParseRejectsSplitFields(t *testing.T) {
	const base = "version: 1\npatterns:\n  - name: a\n    kind: ring\n    count: 4\n    speed: 10\n    shots: 1\n"
	const b = "  - name: b\n    kind: ring\n    count: 1\n    speed: 1\n    shots: 1\n"
	cases := map[string]string{
		"sweep no period":     base + "    sweep: 30\n",
		"period no sweep":     base + "    sweepPeriod: 1s\n",
		"negative period":     base + "    sweep: 30\n    sweepPeriod: -1s\n",
		"nan sweep":           base + "    sweep: .nan\n    sweepPeriod: 1s\n",
		"negative multiplier": base + "    speedCurve: [1, -1]\n",
		"inf multiplier":      base + "    speedCurve: [.inf]\n",
		"long curve":          base + "    speedCurve: [" + strings.Repeat("1, ", bullets.MaxCount) + "1]\n",
		"then unknown":        base + "    lifetime: 1s\n    then:\n      pattern: z\n",
		"then empty":          base + "    lifetime: 1s\n    then:\n      pattern: \"\"\n",
		"then self":           base + "    lifetime: 1s\n    then:\n      pattern: a\n",
		"then cycle":          base + "    lifetime: 1s\n    then:\n      pattern: b\n" + b + "    lifetime: 1s\n    then:\n      pattern: a\n",
		"then unlimited":      base + "    lifetime: 1s\n    then:\n      pattern: b\n" + strings.Replace(b, "shots: 1", "shots: 0\n    interval: 1s", 1),
		"then no time":        base + "    then:\n      pattern: b\n" + b,
		"then after negative": base + "    then:\n      pattern: b\n      after: -1s\n" + b,
		"then after too late": base + "    lifetime: 1s\n    then:\n      pattern: b\n      after: 2s\n" + b,
		"then unknown field":  base + "    lifetime: 1s\n    then:\n      pattern: b\n      at: 1s\n" + b,
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if f, err := bullets.Parse([]byte(doc)); err == nil {
				t.Fatalf("Parse accepted %q: %+v", doc, f)
			}
		})
	}
	// A cycle that does not pass through the first pattern is still found.
	chain := base + "    lifetime: 1s\n    then:\n      pattern: b\n" + b + "    lifetime: 1s\n    then:\n      pattern: c\n" + strings.Replace(b, "name: b", "name: c", 1) + "    lifetime: 1s\n    then:\n      pattern: b\n"
	if _, err := bullets.Parse([]byte(chain)); err == nil || !strings.Contains(err.Error(), "b -> c -> b") {
		t.Fatalf("Parse of a cycle b -> c -> b: %v", err)
	}
}

func TestParseThenLoadErrors(t *testing.T) {
	t.Run("unknown pattern", func(t *testing.T) {
		data := []byte("version: 1\npatterns:\n  - name: shell\n    kind: ring\n    count: 1\n    speed: 100\n    shots: 1\n    lifetime: 1s\n    then:\n      pattern: nope\n")
		_, err := bullets.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "patterns[0].then.pattern")
	})
	t.Run("cycle", func(t *testing.T) {
		data := []byte("version: 1\npatterns:\n  - name: ring\n    kind: ring\n    count: 1\n    speed: 100\n    shots: 1\n  - name: a\n    kind: ring\n    count: 1\n    speed: 100\n    shots: 1\n    lifetime: 1s\n    then:\n      pattern: b\n  - name: b\n    kind: ring\n    count: 1\n    speed: 100\n    shots: 1\n    lifetime: 1s\n    then:\n      pattern: a\n")
		_, err := bullets.Parse(data)
		e := loaderrtest.ExpectField(t, err, "", data, "patterns[1].then.pattern")
		if !strings.Contains(e.Error(), "a -> b -> a") {
			t.Errorf("error %q does not show the cycle", e.Error())
		}
	})
	t.Run("speedCurve multiplier", func(t *testing.T) {
		data := []byte("version: 1\npatterns:\n  - name: ring\n    kind: ring\n    count: 8\n    speed: 100\n    shots: 1\n    speedCurve:\n      - 1\n      - -2\n")
		_, err := bullets.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "patterns[0].speedCurve[1]")
	})
}
