package ai_test

import (
	"math"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
)

func newBenchRegistry() *ai.SmartObjects {
	s := ai.NewSmartObjects()
	s.Register(ai.SmartObject{ID: "bench", X: 1, Y: 1, Slots: []ai.SmartSlot{{ID: "b", Tags: []string{"sit"}}, {ID: "a", Tags: []string{"sit", "rest"}}}})
	s.Register(ai.SmartObject{ID: "anvil", X: 2, Y: 0, Slots: []ai.SmartSlot{{ID: "work", Tags: []string{"craft"}}}})
	s.Register(ai.SmartObject{ID: "far", X: 50, Y: 50, Slots: []ai.SmartSlot{{ID: "a", Tags: []string{"sit"}}}})
	return s
}

func TestSmartObjectsFindInRadiusFiltersAndOrders(t *testing.T) {
	s := newBenchRegistry()
	got := s.FindInRadius(0, 0, 3, ai.SmartQuery{})
	want := []ai.SmartClaim{{ObjectID: "anvil", SlotID: "work"}, {ObjectID: "bench", SlotID: "a"}, {ObjectID: "bench", SlotID: "b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("all in radius = %v, want %v", got, want)
	}
	got = s.FindInRadius(0, 0, 3, ai.SmartQuery{Tags: []string{"sit", "rest"}})
	if want := []ai.SmartClaim{{ObjectID: "bench", SlotID: "a"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sit+rest = %v, want %v", got, want)
	}
	if _, ok := s.Claim("one", "bench", "a"); !ok {
		t.Fatal("claim failed")
	}
	got = s.FindInRadius(0, 0, 3, ai.SmartQuery{Tags: []string{"sit"}})
	if want := []ai.SmartClaim{{ObjectID: "bench", SlotID: "b"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("free sit slots = %v, want %v", got, want)
	}
}

func TestSmartObjectsTwoAgentsNeverShareASlot(t *testing.T) {
	s := newBenchRegistry()
	c, ok := s.Claim("one", "bench", "a")
	if !ok || !s.Use(c) {
		t.Fatalf("claim = %+v, %v", c, ok)
	}
	if _, ok := s.Claim("two", "bench", "a"); ok {
		t.Fatal("second agent claimed a held slot")
	}
	if _, ok := s.Claim("one", "bench", "a"); ok {
		t.Fatal("same agent double-claimed a held slot")
	}
	if s.Release(ai.SmartClaim{ObjectID: "bench", SlotID: "a", Agent: "two"}) {
		t.Fatal("an agent released a slot it does not hold")
	}
	if !s.Use(c) {
		t.Fatal("holder lost the slot")
	}
	if !s.Release(c) || s.Use(c) {
		t.Fatal("release did not free the slot")
	}
	if _, ok := s.Claim("two", "bench", "a"); !ok {
		t.Fatal("freed slot could not be claimed")
	}
	if _, ok := s.Claim("", "bench", "b"); ok {
		t.Fatal("empty agent ID claimed a slot")
	}
	if _, ok := s.Claim("one", "bench", "missing"); ok {
		t.Fatal("claimed a slot that does not exist")
	}
}

func TestSmartObjectsDisableReleasesAndCallsBack(t *testing.T) {
	s := newBenchRegistry()
	var released []ai.SmartClaim
	s.SetOnReleased(func(c ai.SmartClaim) {
		released = append(released, c)
		if got := s.FindInRadius(0, 0, 3, ai.SmartQuery{Tags: []string{"sit"}}); len(got) != 0 {
			t.Errorf("callback saw the disabled object's slots: %v", got)
		}
	})
	b, _ := s.Claim("two", "bench", "b")
	a, _ := s.Claim("one", "bench", "a")
	s.Disable("bench")
	want := []ai.SmartClaim{a, b}
	if !reflect.DeepEqual(released, want) {
		t.Fatalf("released = %v, want %v", released, want)
	}
	if s.Use(a) || s.Use(b) {
		t.Fatal("claims survived disable")
	}
	if _, ok := s.Claim("three", "bench", "a"); ok {
		t.Fatal("claimed a slot on a disabled object")
	}
	s.Enable("bench")
	if _, ok := s.Claim("three", "bench", "a"); !ok {
		t.Fatal("re-enabled object's slot could not be claimed")
	}
}

func TestSmartObjectsSnapshotRoundTrip(t *testing.T) {
	s := newBenchRegistry()
	c, _ := s.Claim("one", "bench", "a")
	snap := s.Snapshot()
	s.Release(c)
	s.Disable("anvil")
	s.Restore(snap)
	if got := s.Snapshot(); !reflect.DeepEqual(got, snap) {
		t.Fatalf("snapshot after restore = %+v, want %+v", got, snap)
	}
	if !s.Use(c) {
		t.Fatal("restore lost the claim")
	}
	if _, ok := s.Claim("two", "bench", "a"); ok {
		t.Fatal("restored claim was free")
	}
	if _, ok := s.Claim("two", "anvil", "work"); !ok {
		t.Fatal("restore did not re-enable the anvil")
	}
	snap.Objects[1].Slots[0].Agent = ""
	if !s.Use(c) {
		t.Fatal("editing the snapshot after Restore changed the registry")
	}
}

func TestSmartObjectsRegisterCopiesSlots(t *testing.T) {
	s := ai.NewSmartObjects()
	params := map[string]any{"rate": 2, "nested": map[string]any{"flag": true}}
	slots := []ai.SmartSlot{{ID: "b", Params: params}, {ID: "a"}}
	objTags := []string{"activity.rest"}
	s.Register(ai.SmartObject{ID: "bench", Tags: objTags, Slots: slots})
	if slots[0].ID != "b" {
		t.Fatal("Register sorted the caller's slice")
	}
	objTags[0] = "mutated"
	params["rate"] = 99
	params["nested"].(map[string]any)["flag"] = false
	if _, ok := s.Claim("one", "bench", "a"); !ok {
		t.Fatal("claim failed")
	}
	if slots[1].Agent != "" {
		t.Fatal("Claim wrote into the caller's slice")
	}
	gotObj, ok := s.Object("bench")
	if !ok || len(gotObj.Tags) != 1 || gotObj.Tags[0] != "activity.rest" {
		t.Fatalf("object tags aliased caller: %+v", gotObj.Tags)
	}
	gotSlot, ok := s.Slot("bench", "b")
	if !ok || gotSlot.Params["rate"] != 2 || gotSlot.Params["nested"].(map[string]any)["flag"] != true {
		t.Fatalf("slot params aliased caller: %+v", gotSlot.Params)
	}
}

func TestSmartObjectsHierarchicalTagsQueryDocAndFilter(t *testing.T) {
	s := ai.NewSmartObjectsWithCellSize(32)
	s.Register(ai.SmartObject{
		ID:   "bench",
		X:    10,
		Y:    10,
		Tags: []string{"activity.rest"},
		Slots: []ai.SmartSlot{
			{ID: "left", Tags: []string{"activity.rest.sit", "zone.indoor"}, Behavior: "sit", Params: map[string]any{"comfort": 3}},
			{ID: "right", Tags: []string{"activity.rest.sit", "zone.outdoor"}, Behavior: "sit", Params: map[string]any{"comfort": 1}},
		},
	})
	s.Register(ai.SmartObject{
		ID:   "forge",
		X:    15,
		Y:    10,
		Tags: []string{"activity.work.craft"},
		Slots: []ai.SmartSlot{
			{ID: "anvil", Tags: []string{"tool.hammer"}, Behavior: "smith"},
		},
	})

	// Parent tag matches child tags on both object and slot.
	got := s.FindInRadius(10, 10, 20, ai.SmartQuery{Tags: []string{"activity"}})
	if len(got) != 3 {
		t.Fatalf("parent tag 'activity' got %v, want 3 slots", got)
	}

	// Structured SmartTagQuery: all + any + none.
	qdoc := &ai.SmartTagQuery{
		All:  []string{"activity.rest"},
		Any:  []string{"zone.indoor", "tool"},
		None: []string{"zone.outdoor"},
	}
	got = s.FindInRadius(10, 10, 20, ai.SmartQuery{TagQuery: qdoc})
	want := []ai.SmartClaim{{ObjectID: "bench", SlotID: "left"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("QueryDoc got %v, want %v", got, want)
	}

	// Filter predicate sees cloned object/slot and can re-enter registry safely.
	got = s.FindInRadius(10, 10, 20, ai.SmartQuery{
		Tags: []string{"activity.rest"},
		Filter: func(o ai.SmartObject, sl ai.SmartSlot) bool {
			// Re-entrant read must not deadlock.
			_, _ = s.Object(o.ID)
			c, _ := sl.Params["comfort"].(int)
			return c >= 2
		},
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Filter got %v, want %v", got, want)
	}
}

func TestSmartObjectsUnregisterPositionPoseAndLeases(t *testing.T) {
	s := ai.NewSmartObjectsWithCellSize(16)
	var released []ai.SmartClaim
	s.SetOnReleased(func(c ai.SmartClaim) {
		released = append(released, c)
		// Re-entrant call into registry from release callback must not deadlock.
		_ = s.Use(c)
	})
	s.Register(ai.SmartObject{
		ID:       "bench",
		X:        100,
		Y:        50,
		Rotation: math.Pi / 2,
		Slots: []ai.SmartSlot{
			{ID: "seat", X: 10, Y: 0, Facing: 0.5, Behavior: "sit"},
		},
	})

	wx, wy, wf, ok := s.SlotWorldPose("bench", "seat")
	if !ok {
		t.Fatal("SlotWorldPose failed")
	}
	if !(math.Abs(wx-100) <= 1e-6) || !(math.Abs(wy-60) <= 1e-6) || !(math.Abs(wf-(math.Pi/2+0.5)) <= 1e-6) {
		t.Fatalf("SlotWorldPose = (%g, %g, %g), want (100, 60, %g)", wx, wy, wf, math.Pi/2+0.5)
	}

	// Move object and verify spatial index updates.
	if !s.SetPosition("bench", 500, 500, 0) {
		t.Fatal("SetPosition failed")
	}
	if got := s.FindInRadius(100, 50, 20, ai.SmartQuery{}); len(got) != 0 {
		t.Fatalf("old position still found bench: %v", got)
	}
	if got := s.FindInRadius(500, 500, 5, ai.SmartQuery{}); len(got) != 1 {
		t.Fatalf("new position did not find bench: %v", got)
	}

	// Timed lease expires via Step and notifies callback.
	if _, ok := s.ClaimWithTimeout("a1", "bench", "seat", -time.Second); ok {
		t.Fatal("negative lease duration should fail")
	}
	c, ok := s.ClaimWithTimeout("a1", "bench", "seat", 2*time.Second)
	if !ok || !s.Use(c) {
		t.Fatal("ClaimWithTimeout failed")
	}
	s.Step(time.Second)
	if !s.Use(c) {
		t.Fatal("claim expired early")
	}
	// Snapshot preserves remaining lease.
	snap := s.Snapshot()
	s.Step(2 * time.Second)
	if s.Use(c) {
		t.Fatal("claim did not expire after Step")
	}
	if len(released) != 1 || released[0] != c {
		t.Fatalf("released on lease expiry = %v, want [%v]", released, c)
	}
	// Restoring snap restores the 1s remaining lease.
	s.Restore(snap)
	if !s.Use(c) {
		t.Fatal("Restore lost leased claim")
	}
	s.Step(500 * time.Millisecond)
	if !s.Use(c) {
		t.Fatal("restored lease expired early")
	}
	s.Step(600 * time.Millisecond)
	if s.Use(c) {
		t.Fatal("restored lease did not expire")
	}

	// Unregister releases active claim and removes object.
	c2, ok := s.Claim("a2", "bench", "seat")
	if !ok {
		t.Fatal("re-claim failed")
	}
	released = nil
	s.Unregister("bench")
	if len(released) != 1 || released[0] != c2 {
		t.Fatalf("Unregister released = %v, want [%v]", released, c2)
	}
	if _, ok := s.Object("bench"); ok {
		t.Fatal("object still exists after Unregister")
	}
	if got := s.FindInRadius(500, 500, 50, ai.SmartQuery{}); len(got) != 0 {
		t.Fatalf("FindInRadius found unregistered object: %v", got)
	}
}

func TestSmartObjectsGuardsNaNInfAndDuplicates(t *testing.T) {
	s := ai.NewSmartObjects()
	nan := math.NaN()
	inf := math.Inf(1)

	// Non-finite object coordinates/rotation are ignored.
	s.Register(ai.SmartObject{ID: "bad1", X: nan, Y: 0, Slots: []ai.SmartSlot{{ID: "s"}}})
	s.Register(ai.SmartObject{ID: "bad2", X: 0, Y: inf, Slots: []ai.SmartSlot{{ID: "s"}}})
	s.Register(ai.SmartObject{ID: "bad3", X: 0, Y: 0, Rotation: nan, Slots: []ai.SmartSlot{{ID: "s"}}})
	if len(s.Snapshot().Objects) != 0 {
		t.Fatalf("non-finite objects were registered: %+v", s.Snapshot().Objects)
	}

	// Empty/duplicate/non-finite slots are dropped cleanly.
	s.Register(ai.SmartObject{
		ID: "ok",
		X:  0, Y: 0,
		Slots: []ai.SmartSlot{
			{ID: ""},
			{ID: "dup", Behavior: "first"},
			{ID: "dup", Behavior: "second"},
			{ID: "badslot", X: nan},
			{ID: "badfacing", Facing: inf},
		},
	})
	obj, ok := s.Object("ok")
	if !ok || len(obj.Slots) != 1 || obj.Slots[0].ID != "dup" || obj.Slots[0].Behavior != "first" {
		t.Fatalf("sanitized slots = %+v", obj.Slots)
	}

	// Non-finite or negative queries return nil.
	if got := s.FindInRadius(nan, 0, 10, ai.SmartQuery{}); got != nil {
		t.Fatalf("NaN x returned %v", got)
	}
	if got := s.FindInRadius(0, inf, 10, ai.SmartQuery{}); got != nil {
		t.Fatalf("Inf y returned %v", got)
	}
	if got := s.FindInRadius(0, 0, nan, ai.SmartQuery{}); got != nil {
		t.Fatalf("NaN r returned %v", got)
	}
	if got := s.FindInRadius(0, 0, -1, ai.SmartQuery{}); got != nil {
		t.Fatalf("negative r returned %v", got)
	}
	// Radius 0 finds exact match at (0, 0).
	if got := s.FindInRadius(0, 0, 0, ai.SmartQuery{}); len(got) != 1 {
		t.Fatalf("zero radius at exact origin = %v, want 1", got)
	}
	if s.SetPosition("ok", nan, 0, 0) {
		t.Fatal("SetPosition accepted NaN")
	}
}

func TestSmartObjectsReleaseAllAndConcurrency(t *testing.T) {
	s := ai.NewSmartObjects()
	s.Register(ai.SmartObject{
		ID: "b1", X: 0, Y: 0,
		Slots: []ai.SmartSlot{{ID: "s1"}, {ID: "s2"}},
	})
	s.Register(ai.SmartObject{
		ID: "b2", X: 10, Y: 0,
		Slots: []ai.SmartSlot{{ID: "s1"}},
	})

	_, _ = s.Claim("alice", "b1", "s1")
	_, _ = s.Claim("alice", "b2", "s1")
	_, _ = s.Claim("bob", "b1", "s2")
	if got := s.ClaimedBy("alice"); len(got) != 2 || got[0].ObjectID != "b1" || got[1].ObjectID != "b2" {
		t.Fatalf("ClaimedBy(alice) = %v", got)
	}
	if n := s.ReleaseAll("alice"); n != 2 {
		t.Fatalf("ReleaseAll(alice) = %d, want 2", n)
	}
	if len(s.ClaimedBy("alice")) != 0 || len(s.ClaimedBy("bob")) != 1 {
		t.Fatalf("post ReleaseAll claims unexpected")
	}

	// Concurrent claim/release/query/disable/enable/step/setPosition/unregister stress test under -race.
	var winners atomic.Int32
	var wg sync.WaitGroup
	s.Register(ai.SmartObject{ID: "shared", X: 5, Y: 5, Slots: []ai.SmartSlot{{ID: "only"}}})
	s.Register(ai.SmartObject{ID: "mover", X: 0, Y: 0, Slots: []ai.SmartSlot{{ID: "seat"}}})
	for i := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			agent := "agent-" + string(rune('A'+id))
			for j := range 50 {
				_ = s.FindInRadius(5, 5, 20, ai.SmartQuery{})
				if c, ok := s.Claim(agent, "shared", "only"); ok {
					if winners.Add(1) != 1 {
						t.Errorf("concurrent double-claim detected")
					}
					_ = s.Use(c)
					winners.Add(-1)
					s.Release(c)
				}
				if j%5 == 0 {
					_, _ = s.ClaimWithTimeout(agent, "mover", "seat", 2*time.Millisecond)
					s.Step(time.Millisecond)
					s.SetPosition("mover", float64(j), float64(id), 0)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestSmartObjectsExtremeCoordsAndDeepNoneQuery(t *testing.T) {
	s := ai.NewSmartObjectsWithCellSize(1e-3)
	s.Register(ai.SmartObject{
		ID:   "far_pos",
		X:    1e100,
		Y:    -1e100,
		Tags: []string{"activity.rest"},
		Slots: []ai.SmartSlot{
			{ID: "s1", Tags: []string{"activity.rest.sit"}},
		},
	})
	// Huge radius triggers linear fallback without cell-span overflow.
	got := s.FindInRadius(0, 0, math.MaxFloat64/4, ai.SmartQuery{Tags: []string{"activity.rest"}})
	if len(got) != 1 || got[0].ObjectID != "far_pos" {
		t.Fatalf("FindInRadius huge radius = %v, want [far_pos/s1]", got)
	}

	// Over-deep NoneNested must fail the query instead of inverting to true.
	deep := ai.SmartTagQuery{All: []string{"activity.rest"}}
	for range 20 {
		deep = ai.SmartTagQuery{AllNested: []ai.SmartTagQuery{deep}}
	}
	q := &ai.SmartTagQuery{NoneNested: []ai.SmartTagQuery{deep}}
	if got := s.FindInRadius(0, 0, math.MaxFloat64/4, ai.SmartQuery{TagQuery: q}); len(got) != 0 {
		t.Fatalf("over-deep NoneNested matched %v, want empty", got)
	}
}
