package entities_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func collectGroup(w *entities.World, group string) []entities.Entity {
	var out []entities.Entity
	w.InGroup(group, func(e entities.Entity) bool {
		out = append(out, e)
		return true
	})
	return out
}

func TestWorldGroupsBasicAndSpawnOrder(t *testing.T) {
	w := entities.NewWorld()
	e1 := w.Spawn()
	e2 := w.Spawn()
	e3 := w.Spawn()

	// Add out of spawn order: e3 then e1 then e2.
	w.AddToGroup(e3, "enemies")
	w.AddToGroup(e1, "enemies")
	w.AddToGroup(e2, "enemies")
	w.AddToGroup(e1, "enemies") // duplicate add is a no-op
	w.AddToGroup(e1, "boss")

	got := collectGroup(w, "enemies")
	want := []entities.Entity{e1, e2, e3}
	if !slices.Equal(got, want) {
		t.Fatalf("InGroup(enemies) = %v, want %v", got, want)
	}
	first, ok := w.FirstInGroup("enemies")
	if !ok || first != e1 {
		t.Fatalf("FirstInGroup(enemies) = (%v, %v), want (%v, true)", first, ok, e1)
	}
	if _, ok := w.FirstInGroup("missing"); ok {
		t.Fatal("FirstInGroup(missing) should be false")
	}

	g1, ok := entities.Get[entities.Groups](w, e1)
	if !ok || !slices.Equal(g1.Names, []string{"boss", "enemies"}) || !g1.Has("boss") || !g1.Has("enemies") || g1.Has("other") {
		t.Fatalf("Groups on e1 = (%+v, %v), want [boss enemies]", g1, ok)
	}

	// Destroy e1 and spawn e4 recycling slot 0; e4 was spawned AFTER e2 and e3.
	w.Destroy(e1)
	e4 := w.Spawn()
	if e4.Index() != e1.Index() {
		t.Fatalf("expected recycled slot %d, got %d", e1.Index(), e4.Index())
	}
	w.AddToGroup(e4, "enemies")
	got = collectGroup(w, "enemies")
	want = []entities.Entity{e2, e3, e4}
	if !slices.Equal(got, want) {
		t.Fatalf("InGroup(enemies) after slot recycle = %v, want %v", got, want)
	}
	first, ok = w.FirstInGroup("enemies")
	if !ok || first != e2 {
		t.Fatalf("FirstInGroup(enemies) = (%v, %v), want (%v, true)", first, ok, e2)
	}
	if _, ok := w.FirstInGroup("boss"); ok {
		t.Fatal("boss group should be empty after destroying e1")
	}

	// RemoveFromGroup updates both index and Groups component.
	w.RemoveFromGroup(e2, "enemies")
	got = collectGroup(w, "enemies")
	want = []entities.Entity{e3, e4}
	if !slices.Equal(got, want) {
		t.Fatalf("InGroup(enemies) after remove = %v, want %v", got, want)
	}
	if g2, ok := entities.Get[entities.Groups](w, e2); ok && g2.Has("enemies") {
		t.Fatalf("e2 still has enemies in Groups component: %+v", g2)
	}

	// Early stop from InGroup.
	var stopped []entities.Entity
	w.InGroup("enemies", func(e entities.Entity) bool {
		stopped = append(stopped, e)
		return false
	})
	if !slices.Equal(stopped, []entities.Entity{e3}) {
		t.Fatalf("early stop got %v, want [%v]", stopped, e3)
	}
}

func TestWorldGroupsComponentSetRemoveCommandsAndRestore(t *testing.T) {
	w := entities.NewWorld()
	if err := entities.RegisterCodec[entities.Groups](w, "groups"); err != nil {
		t.Fatalf("RegisterCodec: %v", err)
	}
	e1 := w.Spawn()
	e2 := w.Spawn()

	// Set[Groups] normalizes (sorts, dedupes, skips empty) and updates index.
	input := []string{"solid", "doors", "doors", ""}
	entities.Set(w, e1, entities.Groups{Names: input})
	input[0] = "mutated" // caller mutation must not corrupt store
	g1, ok := entities.Get[entities.Groups](w, e1)
	if !ok || !slices.Equal(g1.Names, []string{"doors", "solid"}) {
		t.Fatalf("Groups = (%+v, %v), want [doors solid]", g1, ok)
	}
	if got := collectGroup(w, "doors"); !slices.Equal(got, []entities.Entity{e1}) {
		t.Fatalf("doors = %v, want [%v]", got, e1)
	}

	// Replacing Groups diffs cleanly.
	entities.Set(w, e1, entities.Groups{Names: []string{"doors", "locked"}})
	if got := collectGroup(w, "solid"); len(got) != 0 {
		t.Fatalf("solid should be empty after replace, got %v", got)
	}
	if got := collectGroup(w, "locked"); !slices.Equal(got, []entities.Entity{e1}) {
		t.Fatalf("locked = %v, want [%v]", got, e1)
	}

	// Commands SetLater / RemoveLater.
	cmd := w.Commands()
	entities.SetLater(cmd, e2, entities.Groups{Names: []string{"doors"}})
	w.ApplyCommands()
	if got := collectGroup(w, "doors"); !slices.Equal(got, []entities.Entity{e1, e2}) {
		t.Fatalf("doors after ApplyCommands = %v, want [%v %v]", got, e1, e2)
	}

	// Snapshot + Restore preserves group index.
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	w.Clear()
	if got := collectGroup(w, "doors"); len(got) != 0 {
		t.Fatalf("doors after Clear = %v, want empty", got)
	}
	if err := w.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := collectGroup(w, "doors"); !slices.Equal(got, []entities.Entity{e1, e2}) {
		t.Fatalf("doors after Restore = %v, want [%v %v]", got, e1, e2)
	}
	if got := collectGroup(w, "locked"); !slices.Equal(got, []entities.Entity{e1}) {
		t.Fatalf("locked after Restore = %v, want [%v]", got, e1)
	}

	// Remove[Groups] removes from all groups.
	entities.Remove[entities.Groups](w, e1)
	if got := collectGroup(w, "doors"); !slices.Equal(got, []entities.Entity{e2}) {
		t.Fatalf("doors after Remove[Groups] = %v, want [%v]", got, e2)
	}
	if got := collectGroup(w, "locked"); len(got) != 0 {
		t.Fatalf("locked after Remove[Groups] = %v, want empty", got)
	}

	// Reset clears everything cleanly.
	w.Reset()
	if got := collectGroup(w, "doors"); len(got) != 0 {
		t.Fatalf("doors after Reset = %v, want empty", got)
	}
}

func TestWorldInGroupDestroyAndMutateDuringIteration(t *testing.T) {
	w := entities.NewWorld()
	e0 := w.Spawn() // not yet in group; older than e1..e4
	e1 := w.Spawn()
	e2 := w.Spawn()
	e3 := w.Spawn()
	e4 := w.Spawn()
	for _, e := range []entities.Entity{e1, e2, e3, e4} {
		w.AddToGroup(e, "enemies")
	}

	var visited []entities.Entity
	var e5 entities.Entity
	w.InGroup("enemies", func(e entities.Entity) bool {
		visited = append(visited, e)
		switch e {
		case e1:
			// Destroy current entity AND destroy future entity e3, add older e0 and newer e5.
			w.Destroy(e1)
			w.Destroy(e3)
			w.AddToGroup(e0, "enemies")
			e5 = w.Spawn()
			w.AddToGroup(e5, "enemies")
		case e2:
			// Nested InGroup while outer iteration is active sees live entities in spawn order (including pendingAdd e0).
			inner := collectGroup(w, "enemies")
			wantInner := []entities.Entity{e0, e2, e4, e5}
			if !slices.Equal(inner, wantInner) {
				t.Errorf("nested InGroup = %v, want %v", inner, wantInner)
			}
			first, ok := w.FirstInGroup("enemies")
			if !ok || first != e0 {
				t.Errorf("nested FirstInGroup = (%v, %v), want (%v, true)", first, ok, e0)
			}
			w.RemoveFromGroup(e4, "enemies")
		}
		return true
	})

	// Outer loop started with [e1, e2, e3, e4]; e3 was destroyed before visit, e4 removed before visit.
	if !slices.Equal(visited, []entities.Entity{e1, e2}) {
		t.Fatalf("visited = %v, want [%v %v]", visited, e1, e2)
	}

	// After outer loop exits, compaction merges e0 and drops tombstones.
	after := collectGroup(w, "enemies")
	wantAfter := []entities.Entity{e0, e2, e5}
	if !slices.Equal(after, wantAfter) {
		t.Fatalf("after compaction = %v, want %v", after, wantAfter)
	}

	// Clear during InGroup must exit cleanly without panicking.
	w.InGroup("enemies", func(e entities.Entity) bool {
		w.Clear()
		return true
	})
	if got := collectGroup(w, "enemies"); len(got) != 0 {
		t.Fatalf("after Clear during InGroup = %v, want empty", got)
	}
}

func TestWorldGroupsZeroAllocSteadyState(t *testing.T) {
	w := entities.NewWorld()
	var ents []entities.Entity
	for range 32 {
		e := w.Spawn()
		w.AddToGroup(e, "enemies")
		ents = append(ents, e)
	}
	target := ents[10]

	// Warm up.
	w.RemoveFromGroup(target, "enemies")
	w.AddToGroup(target, "enemies")

	inGroupAllocs := testing.AllocsPerRun(100, func() {
		count := 0
		w.InGroup("enemies", func(e entities.Entity) bool {
			count++
			return true
		})
		if count != 32 {
			t.Fatalf("count = %d, want 32", count)
		}
	})
	if inGroupAllocs != 0 {
		t.Fatalf("InGroup allocs = %v, want 0", inGroupAllocs)
	}

	firstAllocs := testing.AllocsPerRun(100, func() {
		e, ok := w.FirstInGroup("enemies")
		if !ok || e != ents[0] {
			t.Fatalf("FirstInGroup = (%v, %v)", e, ok)
		}
	})
	if firstAllocs != 0 {
		t.Fatalf("FirstInGroup allocs = %v, want 0", firstAllocs)
	}

	toggleAllocs := testing.AllocsPerRun(100, func() {
		w.RemoveFromGroup(target, "enemies")
		w.AddToGroup(target, "enemies")
	})
	if toggleAllocs != 0 {
		t.Fatalf("RemoveFromGroup+AddToGroup allocs = %v, want 0", toggleAllocs)
	}

	// Remove during InGroup + re-add must also allocate 0.
	removeDuringAllocs := testing.AllocsPerRun(100, func() {
		w.InGroup("enemies", func(e entities.Entity) bool {
			if e == target {
				w.RemoveFromGroup(e, "enemies")
			}
			return true
		})
		w.AddToGroup(target, "enemies")
	})
	if removeDuringAllocs != 0 {
		t.Fatalf("RemoveFromGroup during InGroup allocs = %v, want 0", removeDuringAllocs)
	}
}

func TestHierarchy2DNavigation(t *testing.T) {
	w := entities.NewWorld()
	h := w.Hierarchy2D()

	root := w.Spawn()
	a := w.Spawn()
	b := w.Spawn()
	c := w.Spawn()
	d := w.Spawn()
	a1 := w.Spawn()
	a2 := w.Spawn()
	c1 := w.Spawn()

	for _, ch := range []entities.Entity{a, b, c, d} {
		if err := h.SetParent(ch, root, false); err != nil {
			t.Fatalf("SetParent: %v", err)
		}
	}
	_ = h.SetParent(a1, a, false)
	_ = h.SetParent(a2, a, false)
	_ = h.SetParent(c1, c, false)

	// Index checks.
	if got := h.Index(root); got != -1 {
		t.Fatalf("Index(root) = %d, want -1", got)
	}
	if got := h.Index(entities.Zero); got != -1 {
		t.Fatalf("Index(Zero) = %d, want -1", got)
	}
	for i, ch := range []entities.Entity{a, b, c, d} {
		if got := h.Index(ch); got != i {
			t.Fatalf("Index(%v) = %d, want %d", ch, got, i)
		}
	}

	// MoveChild: move c -> 0 => [c, a, b, d]
	if err := h.MoveChild(c, 0); err != nil {
		t.Fatalf("MoveChild(c, 0): %v", err)
	}
	if got := h.Children(root); !slices.Equal(got, []entities.Entity{c, a, b, d}) {
		t.Fatalf("Children = %v, want [c a b d]", got)
	}
	// MoveChild: move c -> 3 => [a, b, d, c]
	if err := h.MoveChild(c, 3); err != nil {
		t.Fatalf("MoveChild(c, 3): %v", err)
	}
	if got := h.Children(root); !slices.Equal(got, []entities.Entity{a, b, d, c}) {
		t.Fatalf("Children = %v, want [a b d c]", got)
	}
	// MoveChild: move b (index 1) -> 2 => [a, d, b, c]
	if err := h.MoveChild(b, 2); err != nil {
		t.Fatalf("MoveChild(b, 2): %v", err)
	}
	if got := h.Children(root); !slices.Equal(got, []entities.Entity{a, d, b, c}) {
		t.Fatalf("Children = %v, want [a d b c]", got)
	}
	// MoveChild: move b (index 2) -> 1 => [a, b, d, c]
	if err := h.MoveChild(b, 1); err != nil {
		t.Fatalf("MoveChild(b, 1): %v", err)
	}
	// MoveChild: move c (index 3) -> 2 => [a, b, c, d]
	if err := h.MoveChild(c, 2); err != nil {
		t.Fatalf("MoveChild(c, 2): %v", err)
	}
	if got := h.Children(root); !slices.Equal(got, []entities.Entity{a, b, c, d}) {
		t.Fatalf("Children = %v, want [a b c d]", got)
	}
	// No-op move to current index.
	if err := h.MoveChild(b, 1); err != nil {
		t.Fatalf("MoveChild(b, 1) no-op: %v", err)
	}

	// Error cases.
	if err := h.MoveChild(root, 0); !errors.Is(err, entities.ErrNoParent) {
		t.Fatalf("MoveChild(root, 0) err = %v, want ErrNoParent", err)
	}
	if err := h.MoveChild(a, -1); !errors.Is(err, entities.ErrIndexOutOfRange) {
		t.Fatalf("MoveChild(a, -1) err = %v, want ErrIndexOutOfRange", err)
	}
	if err := h.MoveChild(a, 4); !errors.Is(err, entities.ErrIndexOutOfRange) {
		t.Fatalf("MoveChild(a, 4) err = %v, want ErrIndexOutOfRange", err)
	}
	dead := w.Spawn()
	w.Destroy(dead)
	if err := h.MoveChild(dead, 0); !errors.Is(err, entities.ErrDeadEntity) {
		t.Fatalf("MoveChild(dead, 0) err = %v, want ErrDeadEntity", err)
	}

	// EachDescendant pre-order (strict descendants, excludes root itself).
	var desc []entities.Entity
	h.EachDescendant(root, func(e entities.Entity) bool {
		desc = append(desc, e)
		// Calling SetPosition + Sync inside EachDescendant must not clobber traversal stack!
		h.SetPosition(e, 1, 2)
		h.Sync()
		return true
	})
	wantDesc := []entities.Entity{a, a1, a2, b, c, c1, d}
	if !slices.Equal(desc, wantDesc) {
		t.Fatalf("EachDescendant(root) = %v, want %v", desc, wantDesc)
	}

	// Early stop in EachDescendant.
	var early []entities.Entity
	h.EachDescendant(root, func(e entities.Entity) bool {
		early = append(early, e)
		return e != a1
	})
	if !slices.Equal(early, []entities.Entity{a, a1}) {
		t.Fatalf("EachDescendant early stop = %v, want [a a1]", early)
	}

	// Re-entrant EachDescendant.
	var innerSeen []entities.Entity
	h.EachDescendant(root, func(e entities.Entity) bool {
		if e == a {
			h.EachDescendant(a, func(sub entities.Entity) bool {
				innerSeen = append(innerSeen, sub)
				return true
			})
		}
		return true
	})
	if !slices.Equal(innerSeen, []entities.Entity{a1, a2}) {
		t.Fatalf("nested EachDescendant(a) = %v, want [a1 a2]", innerSeen)
	}

	// IsAncestor checks.
	if !h.IsAncestor(root, a) || !h.IsAncestor(root, a1) || !h.IsAncestor(a, a2) || !h.IsAncestor(c, c1) {
		t.Fatal("expected true for valid ancestor pairs")
	}
	if h.IsAncestor(root, root) || h.IsAncestor(a, a) {
		t.Fatal("IsAncestor(x, x) must be false")
	}
	if h.IsAncestor(a1, root) || h.IsAncestor(a, b) || h.IsAncestor(b, a1) || h.IsAncestor(entities.Zero, a) || h.IsAncestor(root, dead) {
		t.Fatal("expected false for non-ancestor or invalid pairs")
	}

	// Zero-alloc steady state for Hierarchy2D navigation.
	navAllocs := testing.AllocsPerRun(100, func() {
		count := 0
		h.EachDescendant(root, func(e entities.Entity) bool {
			count++
			return true
		})
		if count != 7 {
			t.Fatalf("desc count = %d, want 7", count)
		}
		if h.Index(c) != 2 || !h.IsAncestor(root, c1) {
			t.Fatal("unexpected Index/IsAncestor result")
		}
		if err := h.MoveChild(c, 0); err != nil {
			t.Fatalf("MoveChild: %v", err)
		}
		if err := h.MoveChild(c, 2); err != nil {
			t.Fatalf("MoveChild: %v", err)
		}
	})
	if navAllocs != 0 {
		t.Fatalf("Hierarchy2D navigation allocs = %v, want 0", navAllocs)
	}

	// Destroying a node inside EachDescendant continues visiting remaining siblings safely.
	h.SetRemovePolicy(entities.RemoveCascade)
	var afterDestroy []entities.Entity
	h.EachDescendant(root, func(e entities.Entity) bool {
		afterDestroy = append(afterDestroy, e)
		if e == a {
			w.Destroy(a)
		}
		return true
	})
	if !slices.Equal(afterDestroy, []entities.Entity{a, b, c, c1, d}) {
		t.Fatalf("EachDescendant after destroying a = %v, want [a b c c1 d]", afterDestroy)
	}
}

func TestWorldGroupsNestedPendingAddAndReaddDuringIteration(t *testing.T) {
	w := entities.NewWorld()
	e0 := w.Spawn()
	e1 := w.Spawn()
	e2 := w.Spawn()
	e3 := w.Spawn()
	e4 := w.Spawn()
	e5 := w.Spawn()
	w.AddToGroup(e3, "enemies")
	w.AddToGroup(e4, "enemies")
	w.AddToGroup(e5, "enemies")

	var outerVisited []entities.Entity
	var innerVisited []entities.Entity
	w.InGroup("enemies", func(e entities.Entity) bool {
		outerVisited = append(outerVisited, e)
		if e == e3 {
			// Add two older entities (e2 then e1, intentionally out of order) to pendingAdd.
			w.AddToGroup(e2, "enemies")
			w.AddToGroup(e1, "enemies")
			// FirstInGroup must find e1 even though e2 was appended to pendingAdd first.
			if first, ok := w.FirstInGroup("enemies"); !ok || first != e1 {
				t.Errorf("FirstInGroup with unsorted pendingAdd = (%v, %v), want (%v, true)", first, ok, e1)
			}
			// Remove and re-add future entity e5 during outer iteration: e5 must NOT be
			// visited by the in-progress outer call, but MUST remain in the group afterward.
			w.RemoveFromGroup(e5, "enemies")
			w.AddToGroup(e5, "enemies")

			// Nested InGroup starts while pendingAdd holds [e2, e1, e5].
			// Inside the nested callback, add an even older entity e0 (must NOT shift pendingAdd
			// or cause e1 to be visited twice / e2 to be skipped) and remove e2 before it is visited.
			w.InGroup("enemies", func(ne entities.Entity) bool {
				innerVisited = append(innerVisited, ne)
				if ne == e1 {
					w.AddToGroup(e0, "enemies")
					w.RemoveFromGroup(e2, "enemies")
				}
				return true
			})
		}
		return true
	})

	// Outer loop started with [e3, e4, e5]; e5 was removed & re-added during iteration.
	if !slices.Equal(outerVisited, []entities.Entity{e3, e4}) {
		t.Fatalf("outerVisited = %v, want [%v %v]", outerVisited, e3, e4)
	}
	// Nested loop started with {e1, e2, e3, e4, e5}; e0 was added during nested loop (not visited),
	// e2 was removed before visit (not visited), and e1 was visited exactly once.
	if !slices.Equal(innerVisited, []entities.Entity{e1, e3, e4, e5}) {
		t.Fatalf("innerVisited = %v, want [%v %v %v %v]", innerVisited, e1, e3, e4, e5)
	}
	// After outer compaction, group contains [e0, e1, e3, e4, e5] in spawn order.
	if after := collectGroup(w, "enemies"); !slices.Equal(after, []entities.Entity{e0, e1, e3, e4, e5}) {
		t.Fatalf("after compaction = %v, want [%v %v %v %v %v]", after, e0, e1, e3, e4, e5)
	}
}

func TestWorldGroupsRestoreFailurePreservesGroupIndex(t *testing.T) {
	w := entities.NewWorld()
	if err := entities.RegisterCodec[entities.Groups](w, "groups"); err != nil {
		t.Fatalf("RegisterCodec: %v", err)
	}
	e1 := w.Spawn()
	e2 := w.Spawn()
	w.AddToGroup(e1, "players")
	w.AddToGroup(e2, "enemies")

	// Craft a snapshot that fails mid-decode with an unknown codec.
	badSnap := entities.WorldSnapshot{
		Entities: []entities.EntitySnapshot{
			{
				Index:      0,
				Generation: 1,
				Components: []entities.ComponentSnapshot{
					{Type: "groups", Data: []byte(`{"names":["other"]}`)},
					{Type: "unregistered_codec", Data: []byte(`{}`)},
				},
			},
		},
	}
	if err := w.Restore(badSnap); err == nil {
		t.Fatal("expected Restore to fail on unknown codec")
	}
	// Existing group index must remain completely intact.
	if got := collectGroup(w, "players"); !slices.Equal(got, []entities.Entity{e1}) {
		t.Fatalf("players after failed Restore = %v, want [%v]", got, e1)
	}
	if got := collectGroup(w, "enemies"); !slices.Equal(got, []entities.Entity{e2}) {
		t.Fatalf("enemies after failed Restore = %v, want [%v]", got, e2)
	}
	if got := collectGroup(w, "other"); len(got) != 0 {
		t.Fatalf("other after failed Restore = %v, want empty", got)
	}
}
