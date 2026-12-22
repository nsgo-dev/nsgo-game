package sessionstats

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// testGame is a minimal fixed-step game: a player walking along +X that dies in lava at x >= 3 and respawns at the origin.
type testGame struct {
	events *EventLog
	player math3d.Vec3
	alive  bool
}

func (g *testGame) step(dt time.Duration) {
	g.events.Step(dt)
	if !g.alive {
		g.player = math3d.Vec3{}
		g.alive = true
		return
	}
	g.player.X += float32(dt.Seconds()) * 4
	if g.player.X >= 3 {
		g.alive = false
		if g.events.Enabled() {
			_ = g.events.Record("death", g.player, map[string]any{"cause": "lava", "lives": 2, "boss": false})
		}
	}
}

func TestEventLogRoundTripsThroughReadEvents(t *testing.T) {
	var out bytes.Buffer
	g := &testGame{alive: true}
	log, err := NewEventLog(&out, EventLogOptions{
		Session:     "playtest-7",
		SampleEvery: 250 * time.Millisecond,
		Sample:      func() (math3d.Vec3, bool) { return g.player, g.alive },
	})
	if err != nil {
		t.Fatal(err)
	}
	g.events = log
	for range 64 {
		g.step(time.Second / 64)
	}
	if out.Len() != 0 {
		t.Fatalf("log wrote %d bytes before reaching FlushBytes", out.Len())
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}

	first, _, _ := strings.Cut(out.String(), "\n")
	if want := `{"v":1,"t":0.25,"session":"playtest-7","type":"position","x":0.9375,"y":0,"z":0}`; first != want {
		t.Fatalf("first line = %s, want %s", first, want)
	}
	if !strings.Contains(out.String(), `"type":"death","x":3,"y":0,"z":0,"fields":{"boss":false,"cause":"lava","lives":2}}`+"\n") {
		t.Fatalf("no death line in:\n%s", out.String())
	}

	got, err := ReadEvents(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, ev := range got {
		types = append(types, ev.Type)
		if ev.Session != "playtest-7" {
			t.Fatalf("event %+v has session %q", ev, ev.Session)
		}
	}
	if want := []string{"position", "position", "position", "death", "position"}; !reflect.DeepEqual(types, want) {
		t.Fatalf("types = %v, want %v", types, want)
	}
	death := got[3]
	if death.Time != 750*time.Millisecond || death.Pos != (math3d.Vec3{X: 3}) {
		t.Fatalf("death = %+v", death)
	}
	if want := map[string]any{"cause": "lava", "lives": float64(2), "boss": false}; !reflect.DeepEqual(death.Fields, want) {
		t.Fatalf("death fields = %#v, want %#v", death.Fields, want)
	}
	if got[4].Time != time.Second || got[4].Pos != (math3d.Vec3{X: 0.875}) {
		t.Fatalf("last sample = %+v", got[4])
	}
}

func TestCreateEventLogWritesSessionFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "events")
	log, err := CreateEventLog(dir, EventLogOptions{Session: "run_1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Record("pickup", math3d.Vec3{X: 1, Y: 2, Z: -3}, map[string]any{"item": "key <gold>"}); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "run_1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,"t":0,"session":"run_1","type":"pickup","x":1,"y":2,"z":-3,"fields":{"item":"key <gold>"}}` + "\n"; string(data) != want {
		t.Fatalf("file = %q, want %q", data, want)
	}
	if _, err := CreateEventLog(dir, EventLogOptions{Session: "run_1"}); err == nil {
		t.Fatal("CreateEventLog overwrote an existing session file")
	}
	if _, err := CreateEventLog(dir, EventLogOptions{Session: "../escape"}); err == nil {
		t.Fatal("CreateEventLog accepted a session that is not a plain file name")
	}
}

func TestEventLogGeneratesSession(t *testing.T) {
	a, err := NewEventLog(&bytes.Buffer{}, EventLogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewEventLog(&bytes.Buffer{}, EventLogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Session()) != 32 || !validSession(a.Session()) || a.Session() == b.Session() {
		t.Fatalf("sessions %q and %q", a.Session(), b.Session())
	}
}

func TestDisabledEventLogDoesNotAllocate(t *testing.T) {
	var off *EventLog
	if off.Enabled() || off.Session() != "" || off.Time() != 0 || off.Flush() != nil || off.Close() != nil {
		t.Fatal("a nil log is not inert")
	}
	pos := math3d.Vec3{X: 1}
	if allocs := testing.AllocsPerRun(100, func() {
		off.Step(time.Millisecond)
		if off.Enabled() {
			t.Fatal("nil log is enabled")
		}
		_ = off.Record("death", pos, nil)
	}); allocs != 0 {
		t.Fatalf("a nil log allocated %v times per frame", allocs)
	}

	on, err := NewEventLog(&bytes.Buffer{}, EventLogOptions{Session: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(100, func() { on.Step(time.Millisecond) }); allocs != 0 {
		t.Fatalf("Step without sampling allocated %v times per frame", allocs)
	}
}

func TestEventLogFlushesAtThreshold(t *testing.T) {
	var out bytes.Buffer
	log, err := NewEventLog(&out, EventLogOptions{Session: "s", FlushBytes: 100})
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Record("a", math3d.Vec3{}, nil); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("wrote %q below the threshold", out.String())
	}
	if err := log.Record("b", math3d.Vec3{}, nil); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "\n"); n != 2 {
		t.Fatalf("wrote %d lines at the threshold, want 2: %q", n, out.String())
	}
	if err := log.Record("c", math3d.Vec3{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := log.Flush(); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "\n"); n != 3 {
		t.Fatalf("Flush left %d lines written, want 3", n)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if err := log.Record("d", math3d.Vec3{}, nil); !errors.Is(err, ErrEventLogClosed) {
		t.Fatalf("Record after Close = %v", err)
	}
	if err := log.Flush(); !errors.Is(err, ErrEventLogClosed) {
		t.Fatalf("Flush after Close = %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
}

type failingWriter struct{ writes int }

func (w *failingWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, errors.New("disk full")
}

func TestEventLogWriteFailureGoesToOnError(t *testing.T) {
	w := &failingWriter{}
	var reported []error
	log, err := NewEventLog(w, EventLogOptions{
		Session:     "s",
		FlushBytes:  1,
		SampleEvery: time.Millisecond,
		Sample:      func() (math3d.Vec3, bool) { return math3d.Vec3{}, true },
		OnError:     func(err error) { reported = append(reported, err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	err = log.Record("death", math3d.Vec3{}, nil)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("Record = %v, want the write error", err)
	}
	if log.Enabled() {
		t.Fatal("log still enabled after a write failure")
	}
	log.Step(time.Millisecond)
	if err := log.Record("death", math3d.Vec3{}, nil); err == nil {
		t.Fatal("Record after a write failure returned nil")
	}
	if err := log.Flush(); err == nil {
		t.Fatal("Flush after a write failure returned nil")
	}
	if err := log.Close(); err == nil {
		t.Fatal("Close after a write failure returned nil")
	}
	if len(reported) != 1 || !strings.Contains(reported[0].Error(), "disk full") {
		t.Fatalf("OnError got %v, want the write error once", reported)
	}
	if w.writes != 1 {
		t.Fatalf("writer called %d times, want 1", w.writes)
	}
}

func TestEventLogFlushErrorGoesToOnError(t *testing.T) {
	var reported []error
	log, err := NewEventLog(&failingWriter{}, EventLogOptions{Session: "s", OnError: func(err error) { reported = append(reported, err) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Record("a", math3d.Vec3{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err == nil {
		t.Fatal("Close returned nil after the write failed")
	}
	if len(reported) != 1 {
		t.Fatalf("OnError got %v, want one error", reported)
	}
}

func TestRecordRefusesInvalidEvents(t *testing.T) {
	var out bytes.Buffer
	log, err := NewEventLog(&out, EventLogOptions{Session: "s"})
	if err != nil {
		t.Fatal(err)
	}
	nan := float32(math.NaN())
	for name, record := range map[string]func() error{
		"empty type": func() error { return log.Record("", math3d.Vec3{}, nil) },
		"NaN":        func() error { return log.Record("a", math3d.Vec3{Y: nan}, nil) },
		"Inf":        func() error { return log.Record("a", math3d.Vec3{Z: float32(math.Inf(1))}, nil) },
		"bad field":  func() error { return log.Record("a", math3d.Vec3{}, map[string]any{"c": make(chan int)}) },
		"field NaN":  func() error { return log.Record("a", math3d.Vec3{}, map[string]any{"f": math.NaN()}) },
		"nested chan": func() error {
			return log.Record("a", math3d.Vec3{}, map[string]any{"m": map[string]any{"c": make(chan int)}})
		},
	} {
		if err := record(); err == nil {
			t.Errorf("%s: Record returned nil", name)
		}
	}
	if err := log.Record("ok", math3d.Vec3{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := log.Flush(); err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,"t":0,"session":"s","type":"ok","x":0,"y":0,"z":0}` + "\n"; out.String() != want {
		t.Fatalf("log = %q, want only the valid event %q", out.String(), want)
	}
}

func TestNewEventLogRefusesBadOptions(t *testing.T) {
	if _, err := NewEventLog(nil, EventLogOptions{}); err == nil {
		t.Error("NewEventLog accepted a nil writer")
	}
	for _, s := range []string{"a b", "é", "a/b", ".", strings.Repeat("a", 65)} {
		if _, err := NewEventLog(&bytes.Buffer{}, EventLogOptions{Session: s}); err == nil {
			t.Errorf("NewEventLog accepted session %q", s)
		}
	}
	if _, err := CreateEventLog("", EventLogOptions{}); err == nil {
		t.Error("CreateEventLog accepted an empty directory")
	}
}

func TestStepSamplesOncePerInterval(t *testing.T) {
	var out bytes.Buffer
	have := true
	pos := math3d.Vec3{X: 1}
	var reported []error
	log, err := NewEventLog(&out, EventLogOptions{
		Session:     "s",
		SampleEvery: 100 * time.Millisecond,
		Sample:      func() (math3d.Vec3, bool) { return pos, have },
		OnError:     func(err error) { reported = append(reported, err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	log.Step(0)
	log.Step(-time.Second)
	log.Step(99 * time.Millisecond)
	log.Step(time.Millisecond) // 100ms: one sample
	log.Step(time.Second)      // a hitch: one sample, not ten
	have = false
	log.Step(100 * time.Millisecond) // no player: skipped
	have = true
	pos.X = float32(math.NaN())
	log.Step(100 * time.Millisecond) // not finite: reported and dropped
	pos.X = 2
	log.Step(100 * time.Millisecond)
	if err := log.Flush(); err != nil {
		t.Fatal(err)
	}
	events, err := ReadEvents(&out)
	if err != nil {
		t.Fatal(err)
	}
	var times []time.Duration
	for _, ev := range events {
		if ev.Type != PositionEvent {
			t.Fatalf("event %+v", ev)
		}
		times = append(times, ev.Time)
	}
	if want := []time.Duration{100 * time.Millisecond, 1100 * time.Millisecond, 1400 * time.Millisecond}; !reflect.DeepEqual(times, want) {
		t.Fatalf("sample times = %v, want %v", times, want)
	}
	if log.Time() != 1400*time.Millisecond {
		t.Fatalf("Time = %v", log.Time())
	}
	if len(reported) != 1 || !strings.Contains(reported[0].Error(), "not finite") {
		t.Fatalf("OnError got %v", reported)
	}
}

func TestSampleMayRecordIntoTheLog(t *testing.T) {
	var out bytes.Buffer
	var log *EventLog
	log, err := NewEventLog(&out, EventLogOptions{
		Session:     "s",
		SampleEvery: time.Millisecond,
		Sample: func() (math3d.Vec3, bool) {
			_ = log.Record("idle", math3d.Vec3{}, nil)
			return math3d.Vec3{}, true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	log.Step(time.Millisecond)
	if err := log.Flush(); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "\n"); n != 2 {
		t.Fatalf("wrote %d lines, want 2", n)
	}
}

func TestDecodeEventRefusesMalformedLines(t *testing.T) {
	for _, line := range []string{
		`{"t":0,"session":"s","type":"a","x":0,"y":0,"z":0}`,
		`{"v":2,"t":0,"session":"s","type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"session":"s","type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"t":-1,"session":"s","type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"t":1e300,"session":"s","type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"t":9223372036.854776,"session":"s","type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"t":0,"type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"t":0,"session":"a/b","type":"a","x":0,"y":0,"z":0}`,
		`{"v":1,"t":0,"session":"s","x":0,"y":0,"z":0}`,
		`{"v":1,"t":0,"session":"s","type":"a","x":0,"y":0}`,
		`{"v":1,"t":0,"session":"s","type":"a","x":0,"y":0,"z":0,"extra":1}`,
		`{"v":1,"t":0,"session":"s","type":"a","x":0,"y":0,"z":0} {}`,
		`{"v":1,"t":0,"session":"s","type":"a","x":"0","y":0,"z":0}`,
		`not json`,
	} {
		if ev, err := DecodeEvent([]byte(line)); err == nil {
			t.Errorf("DecodeEvent(%s) = %+v, want an error", line, ev)
		}
	}
	if _, err := ReadEvents(strings.NewReader("{\"v\":1,\"t\":0,\"session\":\"s\",\"type\":\"a\",\"x\":0,\"y\":0,\"z\":0}\n\n{\"v\":2}\n")); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("ReadEvents error = %v, want one naming line 3", err)
	}
	if _, err := ReadEvents(nil); err == nil {
		t.Error("ReadEvents accepted a nil reader")
	}
	ev, err := DecodeEvent([]byte(`{"v":1,"t":9223372035,"session":"s","type":"a","x":0,"y":0,"z":0}`))
	// float64 seconds keep this time to within a microsecond; the check is that it does not wrap negative.
	if err != nil || ev.Time < 9223372035*time.Second-time.Microsecond {
		t.Errorf("DecodeEvent of a time near the largest Duration = %+v, %v", ev, err)
	}
}

func TestRecordRefusesLinesReadEventsWouldRefuse(t *testing.T) {
	var out bytes.Buffer
	log, err := NewEventLog(&out, EventLogOptions{Session: "s", FlushBytes: 4 * maxEventLineBytes})
	if err != nil {
		t.Fatal(err)
	}
	base := len(`{"v":1,"t":0,"session":"s","type":"a","x":0,"y":0,"z":0,"fields":{"p":""}}` + "\n")
	if err := log.Record("a", math3d.Vec3{}, map[string]any{"p": strings.Repeat("x", maxEventLineBytes-base+1)}); err == nil {
		t.Fatal("Record accepted a line longer than ReadEvents reads")
	}
	if err := log.Record("a", math3d.Vec3{}, map[string]any{"p": strings.Repeat("x", maxEventLineBytes-base)}); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if out.Len() != maxEventLineBytes {
		t.Fatalf("log is %d bytes, want the one line of %d", out.Len(), maxEventLineBytes)
	}
	if events, err := ReadEvents(&out); err != nil || len(events) != 1 {
		t.Fatalf("ReadEvents = %d events, %v", len(events), err)
	}
}
