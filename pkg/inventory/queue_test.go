package inventory_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"go.yaml.in/yaml/v3"
)

func TestQueueFixedLoopEnqueueStepCancelCollectAndSave(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 4)
	if err := bag.AddAll("iron-ore", 6); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("coal", 3); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("oak-log", 2); err != nil {
		t.Fatal(err)
	}

	q, err := inventory.NewQueue(cat, book)
	if err != nil {
		t.Fatal(err)
	}

	// Enqueue two iron-bar crafts (5s each).
	o1, _, err := q.Enqueue("iron-bar", bag)
	if err != nil || o1.ID != "craft-1" || o1.Duration != 5*time.Second {
		t.Fatalf("Enqueue 1 = %+v, %v", o1, err)
	}
	o2, _, err := q.Enqueue("iron-bar", bag)
	if err != nil || o2.ID != "craft-2" {
		t.Fatalf("Enqueue 2 = %+v, %v", o2, err)
	}
	// Missing inputs for third craft leave bag and queue unchanged.
	// Note: oak-log (slot 2) also carries item.fuel.wood, so default last-slot-backwards removal consumed the 2 oak-log as fuel.
	if _, _, err := q.Enqueue("iron-bar", bag); !errors.Is(err, inventory.ErrNotEnough) {
		t.Fatalf("Enqueue 3 = %v, want ErrNotEnough", err)
	}
	if bag.Count("iron-ore") != 0 || bag.Count("oak-log") != 0 || bag.Count("coal") != 3 {
		t.Fatalf("bag after enqueue = %+v", bag.Slots())
	}

	// Step 3s: first order has 2s left, total remaining for second order is 7s.
	if done := q.Step(3 * time.Second); len(done) != 0 {
		t.Fatalf("early completion: %+v", done)
	}
	if got := q.Remaining(o1.ID, time.Time{}); got != 2*time.Second {
		t.Fatalf("Remaining(o1) = %v, want 2s", got)
	}
	if got := q.Remaining(o2.ID, time.Time{}); got != 7*time.Second {
		t.Fatalf("Remaining(o2) = %v, want 7s", got)
	}

	// Save & restore mid-craft through JSON and YAML.
	snap := q.Snapshot()
	jbytes, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var fromJSON inventory.QueueState
	if err := json.Unmarshal(jbytes, &fromJSON); err != nil {
		t.Fatalf("Unmarshal JSON: %v\n%s", err, jbytes)
	}
	ybytes, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var fromYAML inventory.QueueState
	if err := yaml.Unmarshal(ybytes, &fromYAML); err != nil {
		t.Fatalf("Unmarshal YAML: %v\n%s", err, ybytes)
	}
	if !reflect.DeepEqual(fromJSON, fromYAML) {
		t.Fatalf("JSON/YAML mismatch:\njson=%+v\nyaml=%+v", fromJSON, fromYAML)
	}

	q2, _ := inventory.NewQueue(cat, book)
	if err := q2.Restore(fromJSON); err != nil {
		t.Fatal(err)
	}

	// Cancel o2 refunds its exact consumed inputs (3 iron-ore + 1 oak-log from the tag input).
	cancelled, err := q2.Cancel(o2.ID, bag)
	if err != nil || cancelled.ID != o2.ID {
		t.Fatalf("Cancel = %+v, %v", cancelled, err)
	}
	if bag.Count("iron-ore") != 3 || bag.Count("oak-log") != 1 || bag.Count("coal") != 3 {
		t.Fatalf("bag after cancel refund = %+v", bag.Slots())
	}

	// Step 2s finishes o1.
	done := q2.Step(2 * time.Second)
	if len(done) != 1 || done[0].ID != o1.ID {
		t.Fatalf("Step done = %+v", done)
	}
	// Collect delivers iron-bar atomically.
	collected, err := q2.Collect(bag)
	if err != nil || len(collected) != 1 || bag.Count("iron-bar") != 1 {
		t.Fatalf("Collect = %+v, %v, bag=%+v", collected, err, bag.Slots())
	}

	// Instant recipe (hand-torch, Time == 0) completes immediately when queue is empty.
	inst, _, err := q2.Enqueue("hand-torch", bag)
	if err != nil || len(q2.Completed()) != 1 || inst.Remaining != 0 {
		t.Fatalf("instant Enqueue = %+v, %v, completed=%+v", inst, err, q2.Completed())
	}
	if _, err := q2.CollectOne(inst.ID, bag); err != nil {
		t.Fatal(err)
	}
	if bag.Count("torch") != 2 {
		t.Fatalf("torch count = %d, want 2", bag.Count("torch"))
	}
}

func TestQueueCollectFullLeavesRemainingOrdersSafe(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	src := newBag(t, cat, 4)
	if err := src.AddAll("iron-bar", 4); err != nil {
		t.Fatal(err)
	}
	if err := src.AddAll("oak-log", 4); err != nil {
		t.Fatal(err)
	}

	q, _ := inventory.NewQueue(cat, book)
	if _, _, err := q.Enqueue("iron-pickaxe", src); err != nil {
		t.Fatal(err)
	}
	if _, _, err := q.Enqueue("iron-pickaxe", src); err != nil {
		t.Fatal(err)
	}
	// Step 30s finishes both pickaxes with spillover.
	done := q.Step(30 * time.Second)
	if len(done) != 2 {
		t.Fatalf("done = %d, want 2", len(done))
	}
	// Tiny bag with 1 slot fits only the first pickaxe; second stays safely in Completed.
	tiny := newBag(t, cat, 1)
	collected, err := q.Collect(tiny)
	if !errors.Is(err, inventory.ErrFull) || len(collected) != 1 {
		t.Fatalf("Collect(tiny) = %d, %v; want 1 + ErrFull", len(collected), err)
	}
	if len(q.Completed()) != 1 || tiny.Count("pickaxe") != 1 {
		t.Fatalf("remaining completed = %d, tiny = %+v", len(q.Completed()), tiny.Slots())
	}
}

func TestQueueRealtimeOfflineJobsAndClockRewind(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 6)
	if err := bag.AddAll("iron-ore", 9); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("coal", 3); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	q, err := inventory.NewRealtimeQueue(cat, book, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Enqueue 3 iron-bar crafts (5s each -> finish at +5s, +10s, +15s).
	o1, _, err := q.EnqueueAt("iron-bar", t0, bag)
	if err != nil {
		t.Fatal(err)
	}
	o2, _, err := q.EnqueueAt("iron-bar", t0, bag)
	if err != nil {
		t.Fatal(err)
	}
	o3, _, err := q.EnqueueAt("iron-bar", t0, bag)
	if err != nil {
		t.Fatal(err)
	}

	// Persist across app close (save.Game via SavePart).
	dir := t.TempDir()
	store := save.NewFileStore(dir)
	g1 := save.NewGame()
	g1.Register("craftQueue", inventory.QueueStateVersion, q.SavePart())
	if err := g1.Save(store, "slot1"); err != nil {
		t.Fatal(err)
	}

	// Reopen app 12s later: o1 (+5s) and o2 (+10s) finished while closed; o3 (+15s) has 3s left.
	q2, err := inventory.NewRealtimeQueue(cat, book, nil)
	if err != nil {
		t.Fatal(err)
	}
	g2 := save.NewGame()
	g2.Register("craftQueue", inventory.QueueStateVersion, q2.SavePart())
	if err := g2.Load(save.NewFileStore(dir), "slot1"); err != nil {
		t.Fatal(err)
	}

	done := q2.Sync(t0.Add(12 * time.Second))
	if len(done) != 2 || done[0].ID != o1.ID || done[1].ID != o2.ID {
		t.Fatalf("offline Sync = %+v, want [%s %s]", done, o1.ID, o2.ID)
	}
	if rem := q2.Remaining(o3.ID, t0.Add(12*time.Second)); rem != 3*time.Second {
		t.Fatalf("Remaining(o3) = %v, want 3s", rem)
	}

	// Rewound clock (set back to t0 + 1s) neither revokes done orders nor increases remaining time.
	if rewoundDone := q2.Sync(t0.Add(1 * time.Second)); len(rewoundDone) != 0 {
		t.Fatalf("rewound Sync = %+v", rewoundDone)
	}
	if rem := q2.Remaining(o3.ID, t0.Add(1*time.Second)); rem != 3*time.Second {
		t.Fatalf("rewound Remaining(o3) = %v, want 3s", rem)
	}

	// SpeedUp shortens o3 so it finishes at t0+13s instead of t0+15s.
	if !q2.SpeedUp(o3.ID, 2*time.Second) {
		t.Fatal("SpeedUp returned false")
	}
	done2 := q2.Sync(t0.Add(13 * time.Second))
	if len(done2) != 1 || done2[0].ID != o3.ID {
		t.Fatalf("post-SpeedUp Sync = %+v, want [%s]", done2, o3.ID)
	}

	collected, err := q2.Collect(bag)
	if err != nil || len(collected) != 3 || bag.Count("iron-bar") != 3 {
		t.Fatalf("Collect = %d, %v, bars=%d", len(collected), err, bag.Count("iron-bar"))
	}

	// Test real-time queue with trusted idle.TimeFunc clock.
	now := t0
	q3, _ := inventory.NewRealtimeQueue(cat, book, idle.TimeFunc(func() time.Time { return now }))
	if err := bag.AddAll("iron-ore", 3); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("coal", 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := q3.Enqueue("iron-bar", bag); err != nil {
		t.Fatalf("Enqueue with Clock: %v", err)
	}
	now = t0.Add(6 * time.Second)
	if got := q3.Sync(time.Time{}); len(got) != 1 {
		t.Fatalf("Sync via Clock = %+v, want 1", got)
	}
}

func TestQueueStateStrictDecodingRefusesBadInput(t *testing.T) {
	badJSON := []string{
		"",
		"null",
		`{"version":2,"nextId":1}`,
		`{"version":1,"nextId":0}`,
		`{"version":1,"nextId":1,"extra":true}`,
		`{"version":1,"nextId":1}{"trailing":true}`,
		`{"version":1,"nextId":2,"completed":[{"id":"craft-1","recipe":"iron-bar","remaining":"1s","outputs":[{"item":"iron-bar","count":1}]}]}`,
		`{"version":1,"nextId":2,"pending":[{"id":"craft-1","recipe":"iron-bar","duration":"5s","remaining":"6s","outputs":[{"item":"iron-bar","count":1}]}]}`,
		`{"version":1,"nextId":1,"pending":[{"id":"craft-1","recipe":"iron-bar","duration":"5s","remaining":"5s","outputs":[{"item":"iron-bar","count":1}]}]}`,
		`{"version":1,"nextId":1,"completed":[{"id":"craft-1","recipe":"iron-bar","outputs":[{"item":"iron-bar","count":1}]}]}`,
	}
	for _, raw := range badJSON {
		var st inventory.QueueState
		if err := json.Unmarshal([]byte(raw), &st); err == nil {
			t.Fatalf("QueueState accepted invalid JSON %s", raw)
		}
	}
	badYAML := []string{
		"version: 2\nnextId: 1\n",
		"version: 1\nnextId: 1\nunknown: 1\n",
	}
	for _, raw := range badYAML {
		var st inventory.QueueState
		if err := yaml.Unmarshal([]byte(raw), &st); err == nil {
			t.Fatalf("QueueState accepted invalid YAML %q", raw)
		}
	}
	var nullYAML inventory.QueueState
	if err := yaml.Unmarshal([]byte("null\n"), &nullYAML); err != nil {
		t.Fatalf("yaml.Unmarshal(null) unexpected error: %v", err)
	}
	if err := nullYAML.Validate(); !errors.Is(err, inventory.ErrInvalidQueueState) {
		t.Fatalf("Validate after yaml null = %v, want ErrInvalidQueueState", err)
	}
}

func TestQueueRealtimeEdgeCases(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 6)
	if err := bag.AddAll("iron-ore", 9); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("coal", 3); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	q, err := inventory.NewRealtimeQueue(cat, book, nil)
	if err != nil {
		t.Fatal(err)
	}
	o1, _, err := q.EnqueueAt("iron-bar", t0, bag)
	if err != nil {
		t.Fatal(err)
	}
	o2, _, err := q.EnqueueAt("iron-bar", t0, bag)
	if err != nil {
		t.Fatal(err)
	}
	o3, _, err := q.EnqueueAt("iron-bar", t0, bag)
	if err != nil {
		t.Fatal(err)
	}

	// Failed EnqueueAt (ErrNotEnough) must not advance q.Jobs().Seen.
	if _, _, err := q.EnqueueAt("iron-bar", t0.Add(20*time.Second), bag); !errors.Is(err, inventory.ErrNotEnough) {
		t.Fatalf("EnqueueAt missing inputs = %v, want ErrNotEnough", err)
	}
	if !q.Jobs().Seen.Equal(t0) {
		t.Fatalf("failed EnqueueAt advanced Seen to %v, want %v", q.Jobs().Seen, t0)
	}

	// SpeedUp on o2 (idx 1) by more than o2's own 5s duration must not overtake o1 (+5s),
	// and must shift o3 from +15s to +10s.
	if !q.SpeedUp(o2.ID, 20*time.Second) {
		t.Fatal("SpeedUp(o2) returned false")
	}
	if got := q.Remaining(o1.ID, t0); got != 5*time.Second {
		t.Fatalf("Remaining(o1) = %v, want 5s", got)
	}
	if got := q.Remaining(o2.ID, t0); got != 5*time.Second {
		t.Fatalf("Remaining(o2) = %v, want 5s (capped at o1 finish)", got)
	}
	if got := q.Remaining(o3.ID, t0); got != 10*time.Second {
		t.Fatalf("Remaining(o3) = %v, want 10s", got)
	}
	// At t0+3s neither o1 nor o2 should have finished.
	if done := q.Sync(t0.Add(3 * time.Second)); len(done) != 0 {
		t.Fatalf("o2 overtook o1 at +3s: %+v", done)
	}
	// At t0+5s both o1 and o2 complete; o3 still has 5s left.
	if done := q.Sync(t0.Add(5 * time.Second)); len(done) != 2 {
		t.Fatalf("Sync(+5s) = %+v, want 2 completed", done)
	}
	if got := q.Remaining(o3.ID, t0.Add(5*time.Second)); got != 5*time.Second {
		t.Fatalf("Remaining(o3) at +5s = %v, want 5s", got)
	}

	// Restoring a state with Jobs == nil clears stale active jobs in q.Jobs().
	if err := q.Restore(inventory.QueueState{Version: inventory.QueueStateVersion, NextID: 1}); err != nil {
		t.Fatalf("Restore empty state: %v", err)
	}
	if q.Jobs().Len() != 0 {
		t.Fatalf("q.Jobs().Len() after Restore(Jobs: nil) = %d, want 0", q.Jobs().Len())
	}
}

func TestQueueCancelPromotesInstantAndShiftsWithAdvancingClock(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}

	// Fixed-loop: cancelling the head order promotes a queued instant order directly to Completed.
	bag := newBag(t, cat, 6)
	if err := bag.AddAll("iron-ore", 3); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("oak-log", 1); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("coal", 2); err != nil {
		t.Fatal(err)
	}
	fq, err := inventory.NewQueue(cat, book)
	if err != nil {
		t.Fatal(err)
	}
	head, _, err := fq.Enqueue("iron-bar", bag)
	if err != nil {
		t.Fatal(err)
	}
	inst, _, err := fq.Enqueue("hand-torch", bag)
	if err != nil {
		t.Fatal(err)
	}
	if len(fq.Pending()) != 2 || len(fq.Completed()) != 0 {
		t.Fatalf("before cancel: pending=%d completed=%d", len(fq.Pending()), len(fq.Completed()))
	}
	if _, err := fq.Cancel(head.ID, bag); err != nil {
		t.Fatal(err)
	}
	if len(fq.Pending()) != 0 || len(fq.Completed()) != 1 || fq.Completed()[0].ID != inst.ID {
		t.Fatalf("after cancel: pending=%+v completed=%+v", fq.Pending(), fq.Completed())
	}

	// Real-time with advancing Clock: cancelling a middle order shifts trailing orders by the exact segment.
	bag2 := newBag(t, cat, 6)
	if err := bag2.AddAll("iron-ore", 9); err != nil {
		t.Fatal(err)
	}
	if err := bag2.AddAll("coal", 3); err != nil {
		t.Fatal(err)
	}
	cur := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	tickingClock := idle.TimeFunc(func() time.Time {
		t := cur
		cur = cur.Add(time.Second)
		return t
	})
	rq, err := inventory.NewRealtimeQueue(cat, book, tickingClock)
	if err != nil {
		t.Fatal(err)
	}
	tStart := cur
	r1, _, err := rq.Enqueue("iron-bar", bag2)
	if err != nil {
		t.Fatal(err)
	}
	r2, _, err := rq.Enqueue("iron-bar", bag2)
	if err != nil {
		t.Fatal(err)
	}
	r3, _, err := rq.Enqueue("iron-bar", bag2)
	if err != nil {
		t.Fatal(err)
	}
	// Each Enqueue advances tickingClock by 1s (tStart, tStart+1s, tStart+2s),
	// so r1 finishes at tStart+5s, r2 at tStart+10s, r3 at tStart+15s.
	if _, err := rq.Cancel(r2.ID, bag2); err != nil {
		t.Fatal(err)
	}
	// Cancelling r2 (the 5s segment after r1) must shift r3 to finish at tStart+10s (5s after r1).
	if rem := rq.Remaining(r3.ID, tStart.Add(5*time.Second)); rem != 5*time.Second {
		t.Fatalf("Remaining(r3) at tStart+5s = %v, want 5s (r1=%v)", rem, rq.Remaining(r1.ID, tStart.Add(5*time.Second)))
	}
}

func TestQueueRealtimeRestoreRefusesPendingOrderWithoutJob(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 4)
	if err := bag.AddAll("iron-ore", 3); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("coal", 1); err != nil {
		t.Fatal(err)
	}
	// A fixed-loop save has pending orders but no idle.JobsState.
	fixed, err := inventory.NewQueue(cat, book)
	if err != nil {
		t.Fatal(err)
	}
	order, _, err := fixed.Enqueue("iron-bar", bag)
	if err != nil {
		t.Fatal(err)
	}
	st := fixed.Snapshot()
	if st.Jobs != nil || len(st.Pending) != 1 {
		t.Fatalf("fixed-loop snapshot = %+v, want one pending order and no jobs", st)
	}

	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rq, err := inventory.NewRealtimeQueue(cat, book, nil)
	if err != nil {
		t.Fatal(err)
	}
	bag2 := newBag(t, cat, 4)
	if err := bag2.AddAll("iron-ore", 3); err != nil {
		t.Fatal(err)
	}
	if err := bag2.AddAll("coal", 1); err != nil {
		t.Fatal(err)
	}
	existing, _, err := rq.EnqueueAt("iron-bar", t0, bag2)
	if err != nil {
		t.Fatal(err)
	}
	before := rq.Snapshot()

	if err := rq.Restore(st); !errors.Is(err, inventory.ErrInvalidQueueState) {
		t.Fatalf("Restore(fixed-loop state) = %v, want ErrInvalidQueueState", err)
	}
	if got := rq.Snapshot(); !reflect.DeepEqual(got, before) {
		t.Fatalf("Restore error changed queue: got %+v, want %+v", got, before)
	}

	// A jobs state that lacks the pending order's job is refused too.
	empty := idle.JobsState{Version: idle.JobsStateVersion}
	st.Jobs = &empty
	if err := rq.Restore(st); !errors.Is(err, inventory.ErrInvalidQueueState) {
		t.Fatalf("Restore(state missing job for %s) = %v, want ErrInvalidQueueState", order.ID, err)
	}

	if got := rq.Remaining(existing.ID, t0); got != 5*time.Second {
		t.Fatalf("Remaining(%s) after refused restores = %v, want 5s", existing.ID, got)
	}

	// CompleteJob removes the order's job from the schedule.
	if _, ok := rq.CompleteJob(existing.ID); !ok {
		t.Fatal("CompleteJob returned false")
	}
	if n := rq.Jobs().Len(); n != 0 {
		t.Fatalf("Jobs().Len() after CompleteJob = %d, want 0", n)
	}
}
