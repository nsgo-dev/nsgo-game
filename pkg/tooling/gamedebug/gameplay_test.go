//go:build !release

package gamedebug_test

import (
	"bytes"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type testDrawerCategory struct {
	mu       sync.Mutex
	name     string
	fields   map[string][]gamedebug.Field
	drawnFor []string
	drawnOps int
}

func (c *testDrawerCategory) Name() string { return c.name }

func (c *testDrawerCategory) Snapshot(entity string) []gamedebug.Field {
	return c.fields[entity]
}

func (c *testDrawerCategory) Draw(entity string, d *core.Drawing) {
	d.SetStrokeColor(core.RGB(0x22C55E)).StrokeRect(1, 2, 10, 12)
	c.mu.Lock()
	c.drawnFor = append(c.drawnFor, entity)
	c.drawnOps = len(d.Ops)
	c.mu.Unlock()
}

func threeFingerTouch(phase core.TouchPhase, at time.Duration, dx core.Points, changed bool) core.TouchEvent {
	return core.TouchEvent{
		Phase: phase,
		Time:  at,
		Touches: []core.Touch{
			{ID: 1, Position: core.Point{X: 40 + dx, Y: 40}, Changed: changed},
			{ID: 2, Position: core.Point{X: 80 + dx, Y: 40}, Changed: changed},
			{ID: 3, Position: core.Point{X: 120 + dx, Y: 40}, Changed: changed},
		},
	}
}

func TestOverlayThreeFingerTapTogglesVisibility(t *testing.T) {
	dbg := gamedebug.New(gamedebug.Options{})
	if dbg.Visible() {
		t.Fatal("overlay started visible, want hidden")
	}

	// Clean three-finger tap opens overlay.
	if dbg.HandleTouch(threeFingerTouch(core.TouchStart, 100*time.Millisecond, 0, true)) {
		t.Fatal("TouchStart toggled prematurely")
	}
	if !dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 220*time.Millisecond, 2, true)) {
		t.Fatal("clean three-finger tap did not trigger toggle")
	}
	if !dbg.Visible() {
		t.Fatal("overlay did not open after three-finger tap")
	}

	// Dragging beyond move threshold does NOT toggle.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 400*time.Millisecond, 0, true))
	dbg.HandleTouch(threeFingerTouch(core.TouchMove, 450*time.Millisecond, 40, true))
	if dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 500*time.Millisecond, 40, true)) {
		t.Fatal("dragged three-finger gesture toggled overlay")
	}
	if !dbg.Visible() {
		t.Fatal("overlay closed on dragged gesture")
	}

	// Two-finger tap does NOT toggle.
	dbg.HandleTouch(core.TouchEvent{
		Phase: core.TouchStart,
		Time:  600 * time.Millisecond,
		Touches: []core.Touch{
			{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true},
			{ID: 2, Position: core.Point{X: 30, Y: 10}, Changed: true},
		},
	})
	if dbg.HandleTouch(core.TouchEvent{
		Phase: core.TouchEnd,
		Time:  680 * time.Millisecond,
		Touches: []core.Touch{
			{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true},
			{ID: 2, Position: core.Point{X: 30, Y: 10}, Changed: true},
		},
	}) {
		t.Fatal("two-finger tap toggled overlay")
	}

	// Slow hold (> 500ms) does NOT toggle.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 1000*time.Millisecond, 0, true))
	if dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 1800*time.Millisecond, 0, true)) {
		t.Fatal("long three-finger hold toggled overlay")
	}

	// Second clean three-finger tap closes overlay.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 2000*time.Millisecond, 0, true))
	if !dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 2100*time.Millisecond, 0, true)) {
		t.Fatal("second three-finger tap did not close overlay")
	}
	if dbg.Visible() {
		t.Fatal("overlay remained visible after second three-finger tap")
	}
}

func TestOverlayWrapViewAndGameplayDebuggerCategories(t *testing.T) {
	cat := &testDrawerCategory{
		name: "combat",
		fields: map[string][]gamedebug.Field{
			"enemy-1": {{Name: "hp", Value: "42/100"}, {Name: "state", Value: "chase"}},
		},
	}
	vlog := gamedebug.NewVLog(16)
	vlog.Logf(10, "enemy-1", "ai", gamedebug.VLogWarn, "repath attempt %d", 2)
	vlog.Path(10, "enemy-1", [][3]float32{{0, 0, 0}, {10, 15, 0}})

	dbg := gamedebug.New(gamedebug.Options{
		Visible:    true,
		Categories: []gamedebug.Category{cat},
		VLog:       vlog,
	})
	dbg.SetPickedEntity("enemy-1")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return dbg.WrapView(cx, core.View{
			TestID: "game-content",
			Style:  core.Style{Width: core.Pt(320), Height: core.Pt(240)},
		})
	}, nsgotest.Size(400, 320))

	if !app.Exists("id:debug-gameplay-debugger") {
		t.Fatal("expected gameplay debugger section in visible overlay")
	}
	if got := app.Find("id:debug-picked-entity").Text; got != "Picked: enemy-1" {
		t.Fatalf("picked entity label = %q, want %q", got, "Picked: enemy-1")
	}
	if !app.Exists("id:debug-category-combat") {
		t.Fatal("expected combat category header")
	}
	if !app.Exists("id:debug-vlog-recent") {
		t.Fatal("expected recent VLog section for picked entity")
	}

	var d core.Drawing
	dbg.DrawCategories(&d)
	if len(cat.drawnFor) != 1 || cat.drawnFor[0] != "enemy-1" || len(d.Ops) == 0 {
		t.Fatalf("DrawCategories drew %v ops=%d, want [enemy-1] ops>0", cat.drawnFor, len(d.Ops))
	}

	var vd core.Drawing
	dbg.DrawVLog(&vd, "enemy-1", 10, core.RGB(0x38BDF8))
	if len(vd.Ops) == 0 {
		t.Fatal("DrawVLog produced no drawing ops")
	}

	if !dbg.UnregisterCategory("combat") || len(dbg.Categories()) != 0 {
		t.Fatalf("UnregisterCategory failed, remaining=%d", len(dbg.Categories()))
	}
}

func TestVLogHelpersAndJSONLRoundTrip(t *testing.T) {
	l := gamedebug.NewVLog(16)
	l.Logf(5, "guard", "ai", gamedebug.VLogInfo, "target=%s dist=%.1f", "player", 12.5)
	l.Logf(6, "guard", "ai", gamedebug.VLogError, "stuck at (%d,%d)", 4, 8)
	l.Line(5, "guard", [3]float32{0, 0, 0}, [3]float32{10, 20, 0})
	l.Arrow(5, "guard", [3]float32{10, 20, 0}, [3]float32{30, 20, 0})
	l.Circle(5, "guard", [3]float32{10, 20, 0}, 25)
	l.Box(5, "guard", [3]float32{0, 0, 0}, [3]float32{16, 16, 0})
	l.Path(6, "guard", [][3]float32{{0, 0, 0}, {5, 5, 0}, {10, 0, 0}})
	l.Text(6, "guard", [3]float32{10, 0, 0}, "blocked")

	if got := l.FilterEntries("guard", "ai", gamedebug.VLogError, 0, 0); len(got) != 1 || got[0].Message != "stuck at (4,8)" {
		t.Fatalf("FilterEntries error = %+v", got)
	}
	if ents := l.Entities(); len(ents) != 1 || ents[0] != "guard" {
		t.Fatalf("Entities = %v, want [guard]", ents)
	}
	if cats := l.Categories(); len(cats) != 1 || cats[0] != "ai" {
		t.Fatalf("Categories = %v, want [ai]", cats)
	}
	minStep, maxStep, ok := l.StepRange()
	if !ok || minStep != 5 || maxStep != 6 {
		t.Fatalf("StepRange = (%d, %d, %v), want (5, 6, true)", minStep, maxStep, ok)
	}

	var buf bytes.Buffer
	if err := l.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"kind":"circle"`) || !strings.Contains(buf.String(), `"radius":25`) || !strings.Contains(buf.String(), `"text":"blocked"`) {
		t.Fatalf("unexpected JSONL output:\n%s", buf.String())
	}

	loaded := gamedebug.NewVLog(16)
	if err := loaded.LoadJSONL(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatal(err)
	}
	var buf2 bytes.Buffer
	if err := loaded.WriteJSONL(&buf2); err != nil {
		t.Fatal(err)
	}
	if buf2.String() != buf.String() {
		t.Fatalf("round-trip mismatch:\n%s\nvs\n%s", buf2.String(), buf.String())
	}

	// Verify ShapeOverlay.DrawVLogShapes draws every shape kind cleanly.
	var d core.Drawing
	so := gamedebug.ShapeOverlay{LineWidth: 1.5}
	so.DrawVLogShapes(&d, loaded.Shapes("guard", 0, 0), core.RGB(0x38BDF8))
	if len(d.Ops) == 0 {
		t.Fatal("DrawVLogShapes produced no ops")
	}

	loaded.Clear()
	if e, s := loaded.Len(); e != 0 || s != 0 {
		t.Fatalf("Len after Clear = %d, %d, want 0, 0", e, s)
	}
}

func TestOverlayThreeFingerTapEdgeCases(t *testing.T) {
	dbg := gamedebug.New(gamedebug.Options{})

	// 1. Staggered touch-down (one finger per TouchStart) + staggered lift (one finger per TouchEnd).
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchStart, Time: 10 * time.Millisecond, Touches: []core.Touch{{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true}}}) {
		t.Fatal("toggled on 1st finger down")
	}
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchStart, Time: 20 * time.Millisecond, Touches: []core.Touch{{ID: 2, Position: core.Point{X: 30, Y: 10}, Changed: true}}}) {
		t.Fatal("toggled on 2nd finger down")
	}
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchStart, Time: 30 * time.Millisecond, Touches: []core.Touch{{ID: 3, Position: core.Point{X: 50, Y: 10}, Changed: true}}}) {
		t.Fatal("toggled on 3rd finger down")
	}
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchEnd, Time: 80 * time.Millisecond, Touches: []core.Touch{{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true}}}) {
		t.Fatal("toggled prematurely while 2 fingers still down")
	}
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchEnd, Time: 90 * time.Millisecond, Touches: []core.Touch{{ID: 2, Position: core.Point{X: 30, Y: 10}, Changed: true}}}) {
		t.Fatal("toggled prematurely while 1 finger still down")
	}
	if !dbg.HandleTouch(core.TouchEvent{Phase: core.TouchEnd, Time: 100 * time.Millisecond, Touches: []core.Touch{{ID: 3, Position: core.Point{X: 50, Y: 10}, Changed: true}}}) {
		t.Fatal("staggered three-finger tap did not toggle on final lift")
	}
	// Bubbled duplicate TouchEnd must NOT toggle a second time.
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchEnd, Time: 100 * time.Millisecond, Touches: []core.Touch{{ID: 3, Position: core.Point{X: 50, Y: 10}, Changed: true}}}) {
		t.Fatal("duplicate bubbled TouchEnd double-triggered toggle")
	}
	if !dbg.Visible() {
		t.Fatal("overlay should be visible after staggered tap")
	}

	// 2. Duplicate touch IDs in a single TouchStart must NOT count as 3 fingers.
	dupStart := core.TouchEvent{
		Phase: core.TouchStart,
		Time:  200 * time.Millisecond,
		Touches: []core.Touch{
			{ID: 7, Position: core.Point{X: 10, Y: 10}, Changed: true},
			{ID: 7, Position: core.Point{X: 10, Y: 10}, Changed: true},
			{ID: 7, Position: core.Point{X: 10, Y: 10}, Changed: true},
		},
	}
	dupEnd := dupStart
	dupEnd.Phase = core.TouchEnd
	dupEnd.Time = 240 * time.Millisecond
	dbg.HandleTouch(dupStart)
	if dbg.HandleTouch(dupEnd) {
		t.Fatal("duplicate touch IDs triggered three-finger tap")
	}

	// 3. Fourth distinct finger joining after one lifts must disqualify.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 300*time.Millisecond, 0, true))
	dbg.HandleTouch(core.TouchEvent{Phase: core.TouchEnd, Time: 320 * time.Millisecond, Touches: []core.Touch{{ID: 1, Position: core.Point{X: 40, Y: 40}, Changed: true}}})
	dbg.HandleTouch(core.TouchEvent{Phase: core.TouchStart, Time: 330 * time.Millisecond, Touches: []core.Touch{{ID: 4, Position: core.Point{X: 160, Y: 40}, Changed: true}}})
	if dbg.HandleTouch(core.TouchEvent{
		Phase: core.TouchEnd,
		Time:  350 * time.Millisecond,
		Touches: []core.Touch{
			{ID: 2, Position: core.Point{X: 80, Y: 40}, Changed: true},
			{ID: 3, Position: core.Point{X: 120, Y: 40}, Changed: true},
			{ID: 4, Position: core.Point{X: 160, Y: 40}, Changed: true},
		},
	}) {
		t.Fatal("4th distinct finger joining after lift should disqualify")
	}

	// 4. Slow hold starting at Time == 0 must still be disqualified.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 0, 0, true))
	if dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 800*time.Millisecond, 0, true)) {
		t.Fatal("slow hold starting at Time == 0 triggered toggle")
	}

	// 5. NaN position in TouchMove must disqualify.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 1000*time.Millisecond, 0, true))
	dbg.HandleTouch(core.TouchEvent{
		Phase: core.TouchMove,
		Time:  1050 * time.Millisecond,
		Touches: []core.Touch{
			{ID: 1, Position: core.Point{X: core.Points(math.NaN()), Y: 40}, Changed: true},
		},
	})
	if dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 1100*time.Millisecond, 0, true)) {
		t.Fatal("NaN position during move should disqualify")
	}

	// 6. TouchCancel resets cleanly so a subsequent clean tap works.
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 1200*time.Millisecond, 0, true))
	dbg.HandleTouch(core.TouchEvent{Phase: core.TouchCancel, Time: 1250 * time.Millisecond})
	dbg.HandleTouch(threeFingerTouch(core.TouchStart, 1300*time.Millisecond, 0, true))
	if !dbg.HandleTouch(threeFingerTouch(core.TouchEnd, 1380*time.Millisecond, 0, true)) {
		t.Fatal("clean tap after TouchCancel did not toggle")
	}
	if dbg.Visible() {
		t.Fatal("overlay should be hidden after closing tap")
	}
}

func TestOverlayCategoriesEdgeCasesAndConcurrency(t *testing.T) {
	dbg := gamedebug.New(gamedebug.Options{Visible: true})
	dbg.RegisterCategory(nil)
	dbg.RegisterCategory(&testDrawerCategory{name: ""})
	dbg.RegisterCategory(&testDrawerCategory{name: "   "})
	if len(dbg.Categories()) != 0 {
		t.Fatalf("invalid categories registered: %d", len(dbg.Categories()))
	}

	first := &testDrawerCategory{name: "combat", fields: map[string][]gamedebug.Field{"e1": {{Name: "v", Value: "1"}}}}
	second := &testDrawerCategory{name: "combat", fields: map[string][]gamedebug.Field{"e1": {{Name: "v", Value: "2"}}}}
	dbg.RegisterCategory(first)
	dbg.RegisterCategory(second)
	if got := dbg.Categories(); len(got) != 1 {
		t.Fatalf("duplicate category name created %d entries, want 1", len(got))
	}
	dbg.SetPickedEntity("e1")
	if snaps := dbg.CategorySnapshots(); len(snaps) != 1 || snaps[0].Fields[0].Value != "2" {
		t.Fatalf("CategorySnapshots after replacement = %+v, want v=2", snaps)
	}

	// Concurrent RegisterCategory / RefreshCategories / DrawCategories / HandleTouch under -race.
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			c := &testDrawerCategory{name: "cat", fields: map[string][]gamedebug.Field{"e1": {{Name: "k", Value: "v"}}}}
			for range 50 {
				dbg.RegisterCategory(c)
				dbg.RefreshCategories()
				_ = dbg.CategorySnapshots()
				var d core.Drawing
				dbg.DrawCategories(&d)
				if id%2 == 0 {
					dbg.UnregisterCategory("cat")
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestVLogEdgeCasesAndLargeLines(t *testing.T) {
	// Zero-value VLog must work without panicking.
	var zero gamedebug.VLog
	zero.Log(1, "hero", "ai", "", "empty level defaults to info")
	entries := zero.Entries("hero", "", 0, 0)
	if len(entries) != 1 || entries[0].Level != gamedebug.VLogInfo {
		t.Fatalf("zero VLog entries = %+v, want 1 info entry", entries)
	}

	// Mutating returned Fields / Points must not corrupt stored ring buffer.
	l := gamedebug.NewVLog(8)
	l.Snapshot(1, "hero", &testDrawerCategory{name: "stats", fields: map[string][]gamedebug.Field{"hero": {{Name: "hp", Value: "100"}}}})
	l.Path(1, "hero", [][3]float32{{1, 2, 0}, {3, 4, 0}})
	gotE := l.FilterEntries("hero", "", "", 0, 0)
	gotE[0].Fields[0].Value = "mutated"
	if after := l.FilterEntries("hero", "", "", 0, 0); after[0].Fields[0].Value != "100" {
		t.Fatalf("returned Fields aliased internal ring buffer: got %q", after[0].Fields[0].Value)
	}
	gotS := l.Shapes("hero", 0, 0)
	gotS[0].Points[0][0] = 999
	if after := l.Shapes("hero", 0, 0); after[0].Points[0][0] != 1 {
		t.Fatalf("returned Points aliased internal ring buffer: got %v", after[0].Points[0][0])
	}

	// NaN/Inf shapes are ignored by VLog so WriteJSONL always succeeds, and ignored by DrawVLogShapes.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	l.Circle(2, "hero", [3]float32{nan, 0, 0}, 10)
	l.Circle(2, "hero", [3]float32{0, 0, 0}, inf)
	l.Line(2, "hero", [3]float32{0, inf, 0}, [3]float32{1, 1, 0})
	if len(l.Shapes("hero", 2, 2)) != 0 {
		t.Fatalf("non-finite shapes were recorded: %+v", l.Shapes("hero", 2, 2))
	}
	var d core.Drawing
	(&gamedebug.ShapeOverlay{}).DrawVLogShapes(&d, []gamedebug.VLogShape{
		{Step: 2, Entity: "hero", Kind: gamedebug.VLogShapeCircle, Points: [][3]float32{{nan, 0, 0}}, Radius: 5},
		{Step: 2, Entity: "hero", Kind: gamedebug.VLogShapeLine, Points: [][3]float32{{0, 0, 0}, {inf, 0, 0}}},
	}, core.RGB(0x38BDF8))
	if len(d.Ops) != 0 {
		t.Fatalf("DrawVLogShapes emitted %d ops for non-finite shapes, want 0", len(d.Ops))
	}

	// Lines larger than bufio.Scanner's default 64 KiB buffer (e.g. long path) must round-trip cleanly.
	longPts := make([][3]float32, 4000)
	for i := range longPts {
		longPts[i] = [3]float32{float32(i) + 0.25, float32(i) + 0.5, 0}
	}
	bigLog := gamedebug.NewVLog(4)
	bigLog.Path(10, "boss", longPts)
	var bigBuf bytes.Buffer
	if err := bigLog.WriteJSONL(&bigBuf); err != nil {
		t.Fatalf("WriteJSONL large path: %v", err)
	}
	if bigBuf.Len() <= 64*1024 {
		t.Fatalf("expected JSONL line > 64 KiB, got %d bytes", bigBuf.Len())
	}
	reloaded := gamedebug.NewVLog(4)
	if err := reloaded.LoadJSONL(bytes.NewReader(bigBuf.Bytes())); err != nil {
		t.Fatalf("LoadJSONL >64 KiB line failed: %v", err)
	}
	if got := reloaded.Shapes("boss", 10, 10); len(got) != 1 || len(got[0].Points) != len(longPts) {
		t.Fatalf("reloaded large path = %d shapes, want 1 with %d pts", len(got), len(longPts))
	}

	// Trailing JSON token on the same line and oversized (>4 MiB) lines must be rejected.
	header := `{"format":"gamedebug.vlog","version":1}` + "\n"
	twoOnOneLine := header + `{"type":"entry","step":1,"entity":"e","category":"ai","level":"info","message":"a"}{"type":"entry","step":2,"entity":"e","category":"ai","level":"info","message":"b"}` + "\n"
	if _, _, err := gamedebug.ReadVLog(strings.NewReader(twoOnOneLine)); err == nil {
		t.Fatal("ReadVLog accepted two JSON objects on one line")
	}
	oversized := header + `{"type":"entry","step":1,"entity":"e","category":"ai","level":"info","message":"` + strings.Repeat("x", 5<<20) + `"}` + "\n"
	if _, _, err := gamedebug.ReadVLog(strings.NewReader(oversized)); err == nil {
		t.Fatal("ReadVLog accepted oversized (>4 MiB) JSONL line")
	}
	if _, _, err := gamedebug.ReadVLog(nil); err == nil {
		t.Fatal("ReadVLog(nil) succeeded, want error")
	}
}
