package entities_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestCommandsRecordOrderAndReturnCount(t *testing.T) {
	w := entities.NewWorld()
	existing := w.Spawn()
	entities.Set(w, existing, Position{X: 1, Y: 2})
	entities.Set(w, existing, Velocity{DX: 3, DY: 4})

	prefab := entities.NewPrefab("enemy")
	entities.With(prefab, Position{X: 10, Y: 20})
	entities.With(prefab, Health{Current: 5, Max: 5})

	var log []string
	c := w.Commands()

	spawned := c.Spawn(prefab)
	entities.SetLater(c, spawned, Position{X: 99, Y: 88}) // overrides prefab Position in order
	entities.RemoveLater[Velocity](c, existing)
	c.Defer(func(w *entities.World) {
		p, ok := entities.Get[Position](w, spawned)
		if !ok || *p != (Position{X: 99, Y: 88}) {
			t.Errorf("during Defer: spawned Position = (%v, %v), want ({99 88}, true)", p, ok)
		}
		if entities.Has[Velocity](w, existing) {
			t.Errorf("during Defer: existing still has Velocity")
		}
		if !w.Alive(existing) {
			t.Errorf("during Defer: existing already destroyed out of order")
		}
		log = append(log, "defer-1")
	})
	c.Destroy(existing)
	c.Defer(func(w *entities.World) {
		if w.Alive(existing) {
			t.Errorf("during Defer-2: existing should already be destroyed")
		}
		log = append(log, "defer-2")
	})

	// Nothing has mutated before ApplyCommands.
	if w.Alive(spawned) {
		t.Fatalf("reserved handle %v must not be alive before ApplyCommands", spawned)
	}
	if !w.Alive(existing) || !entities.Has[Velocity](w, existing) {
		t.Fatalf("existing entity mutated before ApplyCommands")
	}

	ran := w.ApplyCommands()
	if ran != 6 {
		t.Fatalf("ApplyCommands = %d, want 6", ran)
	}
	if ranAgain := w.ApplyCommands(); ranAgain != 0 {
		t.Fatalf("second ApplyCommands = %d, want 0", ranAgain)
	}

	if !slices.Equal(log, []string{"defer-1", "defer-2"}) {
		t.Fatalf("defer order = %v, want [defer-1 defer-2]", log)
	}
	if !w.Alive(spawned) || w.Alive(existing) || w.Count() != 1 {
		t.Fatalf("post-apply state: alive(spawned)=%v alive(existing)=%v count=%d", w.Alive(spawned), w.Alive(existing), w.Count())
	}
	if p, ok := entities.Get[Position](w, spawned); !ok || *p != (Position{X: 99, Y: 88}) {
		t.Fatalf("spawned Position = (%v, %v), want ({99 88}, true)", p, ok)
	}
	if h, ok := entities.Get[Health](w, spawned); !ok || *h != (Health{Current: 5, Max: 5}) {
		t.Fatalf("spawned Health = (%v, %v), want ({5 5}, true)", h, ok)
	}
}

func TestCommandsDestroySameEntityTwiceRunsHooksOnce(t *testing.T) {
	w := entities.NewWorld()
	e := w.Spawn()
	entities.Set(w, e, Health{Current: 10, Max: 10})

	var events []string
	entities.OnRemove[Health](w, func(got entities.Entity, h *Health) {
		events = append(events, fmt.Sprintf("remove:%v:%d", got, h.Current))
	})
	w.OnDestroy(func(got entities.Entity) {
		events = append(events, fmt.Sprintf("destroy:%v", got))
	})

	c := w.Commands()
	c.Destroy(e)
	c.Destroy(e)
	c.Destroy(entities.Zero)

	ran := w.ApplyCommands()
	if ran != 2 {
		t.Fatalf("ApplyCommands = %d, want 2", ran)
	}
	if w.Alive(e) || w.Count() != 0 {
		t.Fatalf("entity should be dead, alive=%v count=%d", w.Alive(e), w.Count())
	}
	want := []string{
		fmt.Sprintf("remove:%v:10", e),
		fmt.Sprintf("destroy:%v", e),
	}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestCommandsRecordedWhileApplying(t *testing.T) {
	w := entities.NewWorld()
	var order []string
	var child entities.Entity

	w.OnSpawn(func(e entities.Entity) {
		order = append(order, fmt.Sprintf("spawn:%v", e))
		if e == child {
			entities.SetLater(w.Commands(), e, Position{X: 7, Y: 8})
		}
	})

	c := w.Commands()
	c.Defer(func(w *entities.World) {
		order = append(order, "cmd-1")
		child = w.Commands().Spawn(nil)
		// Re-entrant ApplyCommands must be a no-op; outer call drains FIFO.
		if nested := w.ApplyCommands(); nested != 0 {
			t.Errorf("re-entrant ApplyCommands = %d, want 0", nested)
		}
		w.Commands().Defer(func(w *entities.World) {
			order = append(order, "cmd-3")
		})
	})
	c.Defer(func(w *entities.World) {
		order = append(order, "cmd-2")
	})

	ran := w.ApplyCommands()
	// cmd-1, cmd-2, spawn(child), cmd-3, SetLater(child, Position)
	if ran != 5 {
		t.Fatalf("ApplyCommands = %d, want 5", ran)
	}
	want := []string{"cmd-1", "cmd-2", fmt.Sprintf("spawn:%v", child), "cmd-3"}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if !w.Alive(child) {
		t.Fatalf("child spawned during ApplyCommands is not alive")
	}
	if p, ok := entities.Get[Position](w, child); !ok || *p != (Position{X: 7, Y: 8}) {
		t.Fatalf("child Position = (%v, %v), want ({7 8}, true)", p, ok)
	}
}

func TestCommandsClearDuringApply(t *testing.T) {
	w := entities.NewWorld()
	var ran []string
	c := w.Commands()
	c.Defer(func(w *entities.World) {
		ran = append(ran, "first")
		w.Clear()
		w.Commands().Defer(func(w *entities.World) {
			ran = append(ran, "after-clear")
		})
	})
	c.Defer(func(w *entities.World) {
		ran = append(ran, "stale-should-not-run")
	})

	w.ApplyCommands()
	if !slices.Equal(ran, []string{"first", "after-clear"}) {
		t.Fatalf("ran = %v, want [first after-clear]", ran)
	}
}

func TestReservedHandlesIsolationAndInvalidation(t *testing.T) {
	w := entities.NewWorld()
	if err := entities.RegisterCodec[Position](w, "position"); err != nil {
		t.Fatal(err)
	}
	live := w.Spawn()
	entities.Set(w, live, Position{X: 1, Y: 1})

	c := w.Commands()
	reserved := c.Spawn(nil)
	if reserved.IsZero() {
		t.Fatal("Commands.Spawn returned Zero")
	}
	if w.Alive(reserved) {
		t.Fatal("reserved handle must not be alive before ApplyCommands")
	}
	if w.Count() != 1 {
		t.Fatalf("Count = %d, want 1", w.Count())
	}

	// Direct Set on reserved handle before ApplyCommands is a no-op.
	entities.Set(w, reserved, Position{X: 50, Y: 50})
	if entities.Has[Position](w, reserved) {
		t.Fatal("direct Set succeeded on unapplied reserved handle")
	}

	// World.Each and Snapshot must exclude reserved handle.
	var seen []entities.Entity
	w.Each(func(e entities.Entity) bool {
		seen = append(seen, e)
		return true
	})
	if !slices.Equal(seen, []entities.Entity{live}) {
		t.Fatalf("Each visited %v, want [%v]", seen, live)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Entities) != 1 || snap.Entities[0].Index != live.Index() {
		t.Fatalf("Snapshot included reserved entity: %+v", snap.Entities)
	}

	// Immediate Spawn while a reserved handle is pending must not collide with reserved slot.
	immediate := w.Spawn()
	if immediate == reserved || immediate.Index() == reserved.Index() {
		t.Fatalf("immediate Spawn collided with reserved handle: immediate=%v reserved=%v", immediate, reserved)
	}

	// SetLater and Destroy on reserved handle in the same batch.
	entities.SetLater(c, reserved, Position{X: 2, Y: 3})
	w.ApplyCommands()
	if !w.Alive(reserved) {
		t.Fatal("reserved handle should be alive after ApplyCommands")
	}
	if p, ok := entities.Get[Position](w, reserved); !ok || *p != (Position{X: 2, Y: 3}) {
		t.Fatalf("reserved Position = (%v, %v), want ({2 3}, true)", p, ok)
	}

	// Spawn then Destroy the same reserved handle in one batch.
	var events []string
	w.OnSpawn(func(e entities.Entity) { events = append(events, fmt.Sprintf("spawn:%v", e)) })
	entities.OnAdd[Position](w, func(e entities.Entity, p *Position) {
		events = append(events, fmt.Sprintf("add:%v:%.0f", e, p.X))
	})
	entities.OnRemove[Position](w, func(e entities.Entity, p *Position) {
		events = append(events, fmt.Sprintf("remove:%v:%.0f", e, p.X))
	})
	w.OnDestroy(func(e entities.Entity) { events = append(events, fmt.Sprintf("destroy:%v", e)) })

	ephemeral := c.Spawn(nil)
	entities.SetLater(c, ephemeral, Position{X: 4, Y: 5})
	c.Destroy(ephemeral)
	w.ApplyCommands()
	if w.Alive(ephemeral) {
		t.Fatal("ephemeral entity should be dead after Spawn+Destroy batch")
	}
	wantEvents := []string{
		fmt.Sprintf("spawn:%v", ephemeral),
		fmt.Sprintf("add:%v:4", ephemeral),
		fmt.Sprintf("remove:%v:4", ephemeral),
		fmt.Sprintf("destroy:%v", ephemeral),
	}
	if !slices.Equal(events, wantEvents) {
		t.Fatalf("ephemeral events = %v, want %v", events, wantEvents)
	}

	// Clear, Reset, and Restore before ApplyCommands discard pending commands and bump reserved generations so old handles never alias.
	for _, op := range []struct {
		name string
		fn   func(*entities.World)
	}{
		{"Clear", func(w *entities.World) { w.Clear() }},
		{"Reset", func(w *entities.World) { w.Reset() }},
		{"Restore", func(w *entities.World) {
			if err := w.Restore(entities.WorldSnapshot{}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(op.name, func(t *testing.T) {
			w := entities.NewWorld()
			r := w.Commands().Spawn(nil)
			op.fn(w)
			if ran := w.ApplyCommands(); ran != 0 {
				t.Fatalf("after %s, ApplyCommands = %d, want 0", op.name, ran)
			}
			if w.Alive(r) {
				t.Fatalf("after %s, reserved handle %v is alive", op.name, r)
			}
			fresh := w.Spawn()
			if fresh == r {
				t.Fatalf("after %s, fresh Spawn aliased discarded reserved handle %v", op.name, r)
			}
		})
	}
}

func TestReservedHandleReleasedOnPanicDuringApply(t *testing.T) {
	w := entities.NewWorld()
	c := w.Commands()
	c.Defer(func(*entities.World) { panic("boom") })
	r := c.Spawn(nil)

	func() {
		defer func() { _ = recover() }()
		w.ApplyCommands()
	}()

	if w.Alive(r) {
		t.Fatalf("unapplied reserved handle %v should not be alive after panic", r)
	}
	if ran := w.ApplyCommands(); ran != 0 {
		t.Fatalf("ApplyCommands after panic = %d, want 0", ran)
	}
	// Recycled slot must get a bumped generation and never alias r.
	fresh := w.Spawn()
	if fresh == r || fresh.Index() != r.Index() {
		t.Fatalf("fresh = %v, want recycled slot %d with bumped generation (old %v)", fresh, r.Index(), r)
	}
}

func TestSchedulerStepAndFlushAfter(t *testing.T) {
	t.Run("default flushes at end of Step", func(t *testing.T) {
		w := entities.NewWorld()
		e1 := w.Spawn()
		entities.Set(w, e1, Health{Current: 0, Max: 10})
		e2 := w.Spawn()
		entities.Set(w, e2, Health{Current: 5, Max: 10})

		s := entities.NewScheduler()
		var seenByB int
		_ = s.AddSystem("reap", func(w *entities.World, _ time.Duration) {
			entities.Each1(w, func(e entities.Entity, h *Health) bool {
				if h.Current <= 0 {
					w.Commands().Destroy(e)
				}
				return true
			})
		})
		_ = s.AddSystem("observe", func(w *entities.World, _ time.Duration) {
			seenByB = w.Count()
		}, entities.After("reap"))

		if err := s.Step(w, time.Second/60); err != nil {
			t.Fatal(err)
		}
		if seenByB != 2 {
			t.Fatalf("observe saw count=%d before end-of-step flush, want 2", seenByB)
		}
		if w.Alive(e1) || !w.Alive(e2) || w.Count() != 1 {
			t.Fatalf("after Step: alive(e1)=%v alive(e2)=%v count=%d", w.Alive(e1), w.Alive(e2), w.Count())
		}
	})

	t.Run("FlushAfter flushes between systems", func(t *testing.T) {
		w := entities.NewWorld()
		s := entities.NewScheduler()
		var spawned entities.Entity
		var aliveInB bool
		var posInB Position

		_ = s.AddSystem("spawn", func(w *entities.World, _ time.Duration) {
			c := w.Commands()
			spawned = c.Spawn(nil)
			entities.SetLater(c, spawned, Position{X: 12, Y: 34})
		}, entities.FlushAfter())
		_ = s.AddSystem("consume", func(w *entities.World, _ time.Duration) {
			aliveInB = w.Alive(spawned)
			if p, ok := entities.Get[Position](w, spawned); ok {
				posInB = *p
			}
		}, entities.After("spawn"))

		if err := s.Step(w, time.Second/60); err != nil {
			t.Fatal(err)
		}
		if !aliveInB || posInB != (Position{X: 12, Y: 34}) {
			t.Fatalf("consume saw alive=%v pos=%+v, want true {12 34}", aliveInB, posInB)
		}
	})

	t.Run("skipped FlushAfter system does not flush earlier commands", func(t *testing.T) {
		w := entities.NewWorld()
		e := w.Spawn()
		s := entities.NewScheduler()
		var aliveInC bool
		_ = s.AddSystem("a", func(w *entities.World, _ time.Duration) {
			w.Commands().Destroy(e)
		})
		_ = s.AddSystem("b", func(*entities.World, time.Duration) {},
			entities.After("a"),
			entities.RunIf(func(*entities.World) bool { return false }),
			entities.FlushAfter(),
		)
		_ = s.AddSystem("c", func(w *entities.World, _ time.Duration) {
			aliveInC = w.Alive(e)
		}, entities.After("b"))

		if err := s.Step(w, 0); err != nil {
			t.Fatal(err)
		}
		if !aliveInC {
			t.Fatal("skipped FlushAfter system should not have flushed a's commands")
		}
		if w.Alive(e) {
			t.Fatal("end of Step should have flushed a's destroy")
		}
	})
}

func TestHooksRegistrationOrderRemovalAndNoReplaceTrigger(t *testing.T) {
	w := entities.NewWorld()
	var events []string

	var rmSpawn1, rmSpawn2 func()
	rmSpawn1 = w.OnSpawn(func(e entities.Entity) {
		events = append(events, "spawn1")
		rmSpawn1() // remove self during callback
		rmSpawn1() // idempotent
	})
	rmSpawn2 = w.OnSpawn(func(e entities.Entity) {
		events = append(events, "spawn2")
	})

	var rmAdd2 func()
	rmAdd1 := entities.OnAdd[Health](w, func(e entities.Entity, h *Health) {
		events = append(events, fmt.Sprintf("add1:%d", h.Current))
		h.Current += 5
		if rmAdd2 != nil {
			rmAdd2() // remove next hook during callback
		}
		// Newly registered hook during callback must not run for current event.
		entities.OnAdd[Health](w, func(e entities.Entity, h *Health) {
			events = append(events, fmt.Sprintf("add3:%d", h.Current))
		})
	})
	rmAdd2 = entities.OnAdd[Health](w, func(e entities.Entity, h *Health) {
		events = append(events, "add2-should-be-skipped")
	})

	rmRem1 := entities.OnRemove[Health](w, func(e entities.Entity, h *Health) {
		events = append(events, fmt.Sprintf("rem1:%d", h.Current))
	})
	rmRem2 := entities.OnRemove[Health](w, func(e entities.Entity, h *Health) {
		events = append(events, fmt.Sprintf("rem2:%d", h.Current))
	})

	rmDest1 := w.OnDestroy(func(e entities.Entity) { events = append(events, "destroy1") })
	rmDest2 := w.OnDestroy(func(e entities.Entity) { events = append(events, "destroy2") })

	e1 := w.Spawn()
	entities.Set(w, e1, Health{Current: 10, Max: 20})
	// Replacing existing Health must NOT run OnAdd.
	entities.Set(w, e1, Health{Current: 12, Max: 20})
	w.Destroy(e1)

	want1 := []string{
		"spawn1", "spawn2",
		"add1:10",
		"rem1:12", "rem2:12",
		"destroy1", "destroy2",
	}
	if !slices.Equal(events, want1) {
		t.Fatalf("first entity events = %v, want %v", events, want1)
	}

	// Second entity: spawn1 and add2 are gone, add3 is now active; unregister rmRem1 and rmDest2.
	events = events[:0]
	rmRem1()
	rmDest2()
	rmAdd1()
	rmSpawn2()

	e2 := w.Spawn()
	entities.Set(w, e2, Health{Current: 7, Max: 7})
	entities.Remove[Health](w, e2)
	// Removing absent component is a no-op.
	entities.Remove[Health](w, e2)
	w.Destroy(e2)

	want2 := []string{
		"add3:7",
		"rem2:7",
		"destroy1",
	}
	if !slices.Equal(events, want2) {
		t.Fatalf("second entity events = %v, want %v", events, want2)
	}
	rmRem2()
	rmDest1()
}

func TestHooksUnderEachRemovePolicy(t *testing.T) {
	t.Run("RemoveCascade children before parents and OnRemove before OnDestroy", func(t *testing.T) {
		w := entities.NewWorld()
		h := w.Hierarchy2D()
		h.SetRemovePolicy(entities.RemoveCascade)

		parent := w.Spawn()
		child1 := w.Spawn()
		child2 := w.Spawn()
		grand1 := w.Spawn()
		grand2 := w.Spawn()
		grand3 := w.Spawn()

		names := map[entities.Entity]string{
			parent: "parent",
			child1: "child1",
			child2: "child2",
			grand1: "grand1",
			grand2: "grand2",
			grand3: "grand3",
		}
		for e, name := range names {
			h.SetLocal(e, entities.NewTransform2D(1, 2))
			entities.Set(w, e, Tag{Label: name})
		}
		_ = h.SetParent(child1, parent, false)
		_ = h.SetParent(child2, parent, false)
		_ = h.SetParent(grand1, child1, false)
		_ = h.SetParent(grand2, child1, false)
		_ = h.SetParent(grand3, child2, false)
		h.Sync()

		var events []string
		entities.OnRemove[Tag](w, func(e entities.Entity, tag *Tag) {
			events = append(events, "remTag:"+tag.Label)
		})
		entities.OnRemove[entities.Transform2D](w, func(e entities.Entity, _ *entities.Transform2D) {
			events = append(events, "remTr:"+names[e])
		})
		w.OnDestroy(func(e entities.Entity) {
			events = append(events, "destroy:"+names[e])
		})

		w.Destroy(parent)

		// Verify post-order (children before parents, sibling order preserved) and OnRemove before OnDestroy for each entity.
		wantDestroyOrder := []string{"grand1", "grand2", "child1", "grand3", "child2", "parent"}
		var gotDestroyOrder []string
		pos := make(map[string]int, len(events))
		for i, ev := range events {
			pos[ev] = i
			if len(ev) > len("destroy:") && ev[:len("destroy:")] == "destroy:" {
				gotDestroyOrder = append(gotDestroyOrder, ev[len("destroy:"):])
			}
		}
		if !slices.Equal(gotDestroyOrder, wantDestroyOrder) {
			t.Fatalf("cascade destroy order = %v, want %v (all events: %v)", gotDestroyOrder, wantDestroyOrder, events)
		}
		for _, name := range wantDestroyOrder {
			dIdx, okD := pos["destroy:"+name]
			tIdx, okT := pos["remTag:"+name]
			trIdx, okTr := pos["remTr:"+name]
			if !okD || !okT || !okTr {
				t.Fatalf("missing hook events for %s: %v", name, events)
			}
			if tIdx >= dIdx || trIdx >= dIdx {
				t.Fatalf("for %s, OnRemove must precede OnDestroy: remTag=%d remTr=%d destroy=%d", name, tIdx, trIdx, dIdx)
			}
		}
	})

	t.Run("RemoveDetach detaches children without firing child destroy hooks", func(t *testing.T) {
		w := entities.NewWorld()
		h := w.Hierarchy2D()
		h.SetRemovePolicy(entities.RemoveDetach)

		parent := w.Spawn()
		child := w.Spawn()
		h.SetLocal(parent, entities.NewTransform2D(10, 0))
		h.SetLocal(child, entities.NewTransform2D(5, 0))
		entities.Set(w, parent, Tag{Label: "parent"})
		entities.Set(w, child, Tag{Label: "child"})
		_ = h.SetParent(child, parent, false)
		h.Sync()

		var events []string
		entities.OnRemove[Tag](w, func(e entities.Entity, tag *Tag) {
			events = append(events, "remTag:"+tag.Label)
		})
		w.OnDestroy(func(e entities.Entity) {
			if e == parent {
				events = append(events, "destroy:parent")
			} else {
				events = append(events, "destroy:other")
			}
		})

		h.DestroyWithPolicy(parent, entities.RemoveDetach)

		if !w.Alive(child) {
			t.Fatal("child should stay alive under RemoveDetach")
		}
		want := []string{"remTag:parent", "destroy:parent"}
		if !slices.Equal(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	t.Run("RemoveDetachKeepWorld keeps children alive and runs parent hooks only", func(t *testing.T) {
		w := entities.NewWorld()
		h := w.Hierarchy2D()

		parent := w.Spawn()
		child := w.Spawn()
		h.SetLocal(parent, entities.NewTransform2D(10, 20))
		h.SetLocal(child, entities.NewTransform2D(3, 4))
		entities.Set(w, parent, Tag{Label: "parent"})
		entities.Set(w, child, Tag{Label: "child"})
		_ = h.SetParent(child, parent, false)
		h.Sync()

		var events []string
		entities.OnAdd[entities.Transform2D](w, func(e entities.Entity, _ *entities.Transform2D) {
			events = append(events, "addTr")
		})
		entities.OnRemove[Tag](w, func(e entities.Entity, tag *Tag) {
			events = append(events, "remTag:"+tag.Label)
		})
		w.OnDestroy(func(e entities.Entity) {
			if e == parent {
				events = append(events, "destroy:parent")
			} else {
				events = append(events, "destroy:other")
			}
		})

		h.DestroyWithPolicy(parent, entities.RemoveDetachKeepWorld)

		if !w.Alive(child) {
			t.Fatal("child should stay alive under RemoveDetachKeepWorld")
		}
		if tr, ok := h.Local(child); !ok || tr.X != 13 || tr.Y != 24 {
			t.Fatalf("child local transform = (%+v, %v), want (13, 24)", tr, ok)
		}
		// child already had Transform2D, so updating its local transform is a replace, not an add.
		want := []string{"remTag:parent", "destroy:parent"}
		if !slices.Equal(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	t.Run("RemoveDetachKeepWorld with dirty unsynced parent preserves child world transform without firing hooks on parent", func(t *testing.T) {
		w := entities.NewWorld()
		h := w.Hierarchy2D()

		grand := w.Spawn()
		parent := w.Spawn()
		child1 := w.Spawn()
		child2 := w.Spawn()
		h.SetLocal(grand, entities.NewTransform2D(100, 200))
		h.SetLocal(parent, entities.NewTransform2D(10, 20))
		h.SetLocal(child1, entities.NewTransform2D(3, 4))
		h.SetLocal(child2, entities.NewTransform2D(-5, 6))
		_ = h.SetParent(parent, grand, false)
		_ = h.SetParent(child1, parent, false)
		_ = h.SetParent(child2, parent, false)
		// Deliberately do NOT call h.Sync() before destroying parent so both grand and parent are dirty.

		var parentWorldHooks []string
		entities.OnAdd[entities.WorldTransform2D](w, func(e entities.Entity, _ *entities.WorldTransform2D) {
			if e == parent {
				parentWorldHooks = append(parentWorldHooks, "addWT:parent")
			}
		})
		entities.OnRemove[entities.WorldTransform2D](w, func(e entities.Entity, _ *entities.WorldTransform2D) {
			if e == parent {
				parentWorldHooks = append(parentWorldHooks, "remWT:parent")
			}
		})

		h.DestroyWithPolicy(parent, entities.RemoveDetachKeepWorld)

		if len(parentWorldHooks) != 0 {
			t.Fatalf("dying parent should not trigger WorldTransform2D add/remove hooks, got %v", parentWorldHooks)
		}
		if tr, ok := h.Local(child1); !ok || tr.X != 113 || tr.Y != 224 {
			t.Fatalf("child1 local transform = (%+v, %v), want (113, 224)", tr, ok)
		}
		if tr, ok := h.Local(child2); !ok || tr.X != 105 || tr.Y != 226 {
			t.Fatalf("child2 local transform = (%+v, %v), want (105, 226)", tr, ok)
		}
		h.Sync()
		if wt, ok := h.WorldTransform(child1); !ok || wt.X != 113 || wt.Y != 224 {
			t.Fatalf("child1 world transform after Sync = (%+v, %v), want (113, 224)", wt, ok)
		}
		if wt, ok := h.WorldTransform(child2); !ok || wt.X != 105 || wt.Y != 226 {
			t.Fatalf("child2 world transform after Sync = (%+v, %v), want (105, 226)", wt, ok)
		}
	})
}

func TestHooksNeverRunDuringQueryOfSameStore(t *testing.T) {
	t.Run("Each1 direct destroy defers OnRemove and OnDestroy until query returns", func(t *testing.T) {
		w := entities.NewWorld()
		e1 := w.Spawn()
		e2 := w.Spawn()
		entities.Set(w, e1, Health{Current: 0, Max: 10})
		entities.Set(w, e1, Position{X: 1, Y: 1})
		entities.Set(w, e2, Health{Current: 5, Max: 10})
		entities.Set(w, e2, Position{X: 2, Y: 2})

		inCallback := false
		ranDuringCallback := false
		var events []string
		entities.OnRemove[Position](w, func(e entities.Entity, _ *Position) {
			if inCallback {
				ranDuringCallback = true
			}
			events = append(events, fmt.Sprintf("remPos:%v", e))
		})
		entities.OnRemove[Health](w, func(e entities.Entity, _ *Health) {
			if inCallback {
				ranDuringCallback = true
			}
			events = append(events, fmt.Sprintf("remHP:%v", e))
		})
		w.OnDestroy(func(e entities.Entity) {
			if inCallback {
				ranDuringCallback = true
			}
			events = append(events, fmt.Sprintf("destroy:%v", e))
		})

		entities.Each1(w, func(e entities.Entity, h *Health) bool {
			inCallback = true
			if h.Current <= 0 {
				w.Destroy(e)
			}
			inCallback = false
			return true
		})

		if ranDuringCallback {
			t.Fatal("hooks must not run while Each1[Health] callback is active")
		}
		want := []string{
			fmt.Sprintf("remHP:%v", e1),
			fmt.Sprintf("remPos:%v", e1),
			fmt.Sprintf("destroy:%v", e1),
		}
		if !slices.Equal(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	t.Run("no hook fires while Each1/Each2/Each3/Each4/Each1Without/Each2Opt callback is active", func(t *testing.T) {
		type markA struct{ V int }
		type markB struct{ V int }
		type markC struct{ V int }
		type markD struct{ V int }
		type markX struct{}

		runCheck := func(name string, query func(w *entities.World, onEntity func(entities.Entity))) {
			t.Helper()
			w := entities.NewWorld()
			e1 := w.Spawn()
			e2 := w.Spawn()
			for _, e := range []entities.Entity{e1, e2} {
				entities.Set(w, e, markA{V: 1})
				entities.Set(w, e, markB{V: 2})
				entities.Set(w, e, markC{V: 3})
				entities.Set(w, e, markD{V: 4})
			}

			var events []string
			entities.OnRemove[markA](w, func(e entities.Entity, _ *markA) {
				events = append(events, "remA")
			})
			w.OnDestroy(func(e entities.Entity) {
				events = append(events, "destroy")
			})

			query(w, func(e entities.Entity) {
				if e == e1 {
					w.Destroy(e)
					if len(events) != 0 {
						t.Errorf("%s: hook ran during active query: %v", name, events)
					}
				}
			})

			if !slices.Equal(events, []string{"remA", "destroy"}) {
				t.Fatalf("%s: after query exit, events = %v, want [remA destroy]", name, events)
			}
		}

		runCheck("Each1", func(w *entities.World, onEntity func(entities.Entity)) {
			entities.Each1(w, func(e entities.Entity, _ *markA) bool { onEntity(e); return true })
		})
		runCheck("Each1Without", func(w *entities.World, onEntity func(entities.Entity)) {
			entities.Each1Without[markA, markX](w, func(e entities.Entity, _ *markA) bool { onEntity(e); return true })
		})
		runCheck("Each2", func(w *entities.World, onEntity func(entities.Entity)) {
			entities.Each2(w, func(e entities.Entity, _ *markA, _ *markB) bool { onEntity(e); return true })
		})
		runCheck("Each2Opt", func(w *entities.World, onEntity func(entities.Entity)) {
			entities.Each2Opt(w, func(e entities.Entity, _ *markA, _ *markB, _ *markC) bool { onEntity(e); return true })
		})
		runCheck("Each3", func(w *entities.World, onEntity func(entities.Entity)) {
			entities.Each3(w, func(e entities.Entity, _ *markA, _ *markB, _ *markC) bool { onEntity(e); return true })
		})
		runCheck("Each4", func(w *entities.World, onEntity func(entities.Entity)) {
			entities.Each4(w, func(e entities.Entity, _ *markA, _ *markB, _ *markC, _ *markD) bool { onEntity(e); return true })
		})
	})

	t.Run("OnAdd deferred during query of same store and flushed on early return", func(t *testing.T) {
		w := entities.NewWorld()
		e1 := w.Spawn()
		e2 := w.Spawn()
		entities.Set(w, e1, Position{X: 1})

		var added []entities.Entity
		entities.OnAdd[Position](w, func(e entities.Entity, _ *Position) {
			added = append(added, e)
		})

		entities.Each1(w, func(e entities.Entity, _ *Position) bool {
			entities.Set(w, e2, Position{X: 2})
			if len(added) != 0 {
				t.Errorf("OnAdd[Position] ran during Each1[Position]: %v", added)
			}
			return false // early exit must still flush
		})

		if !slices.Equal(added, []entities.Entity{e2}) {
			t.Fatalf("after Each1 early return, added = %v, want [%v]", added, e2)
		}
	})

	t.Run("panic in deferred hook flush does not poison subsequent hooks", func(t *testing.T) {
		w := entities.NewWorld()
		e1 := w.Spawn()
		entities.Set(w, e1, Health{Current: 1, Max: 10})
		entities.Set(w, e1, Position{X: 1, Y: 2})

		panicked := false
		var destroyCalls int
		entities.OnRemove[Health](w, func(entities.Entity, *Health) {
			if !panicked {
				panicked = true
				panic("boom in deferred hook")
			}
		})
		w.OnDestroy(func(entities.Entity) {
			destroyCalls++
		})

		func() {
			defer func() { _ = recover() }()
			entities.Each1(w, func(e entities.Entity, _ *Health) bool {
				w.Destroy(e)
				return true
			})
		}()

		if !panicked {
			t.Fatal("expected deferred OnRemove hook to panic")
		}
		if destroyCalls != 0 {
			t.Fatalf("aborted flush ran %d destroy hooks, want 0", destroyCalls)
		}

		// Subsequent non-query hooks must still fire immediately (deferred queue was cleaned up).
		e2 := w.Spawn()
		entities.Set(w, e2, Health{Current: 5, Max: 10})
		w.Destroy(e2)
		if destroyCalls != 1 {
			t.Fatalf("destroyCalls after recovery = %d, want 1", destroyCalls)
		}
	})
}

func TestHooksDisposeAndClearDuringDispatchDoNotPanicOrRunRemaining(t *testing.T) {
	t.Run("Dispose in OnSpawn", func(t *testing.T) {
		w := entities.NewWorld()
		secondRan := false
		w.OnSpawn(func(entities.Entity) { w.Dispose() })
		w.OnSpawn(func(entities.Entity) { secondRan = true })
		w.Spawn()
		if secondRan {
			t.Fatal("second OnSpawn hook ran after Dispose")
		}
	})

	t.Run("Dispose in OnDestroy", func(t *testing.T) {
		w := entities.NewWorld()
		e := w.Spawn()
		secondRan := false
		w.OnDestroy(func(entities.Entity) { w.Dispose() })
		w.OnDestroy(func(entities.Entity) { secondRan = true })
		w.Destroy(e)
		if secondRan {
			t.Fatal("second OnDestroy hook ran after Dispose")
		}
	})

	t.Run("Dispose in OnAdd and OnRemove", func(t *testing.T) {
		w1 := entities.NewWorld()
		e1 := w1.Spawn()
		secondAdd := false
		entities.OnAdd[Position](w1, func(entities.Entity, *Position) { w1.Dispose() })
		entities.OnAdd[Position](w1, func(entities.Entity, *Position) { secondAdd = true })
		entities.Set(w1, e1, Position{X: 1})
		if secondAdd {
			t.Fatal("second OnAdd hook ran after Dispose")
		}

		w2 := entities.NewWorld()
		e2 := w2.Spawn()
		entities.Set(w2, e2, Position{X: 2})
		secondRem := false
		entities.OnRemove[Position](w2, func(entities.Entity, *Position) { w2.Dispose() })
		entities.OnRemove[Position](w2, func(entities.Entity, *Position) { secondRem = true })
		entities.Remove[Position](w2, e2)
		if secondRem {
			t.Fatal("second OnRemove hook ran after Dispose")
		}
	})

	t.Run("Clear and Restore in OnRemove stop remaining hooks cleanly", func(t *testing.T) {
		w := entities.NewWorld()
		if err := entities.RegisterCodec[Position](w, "position"); err != nil {
			t.Fatal(err)
		}
		e := w.Spawn()
		entities.Set(w, e, Position{X: 7, Y: 8})
		snap, err := w.Snapshot()
		if err != nil {
			t.Fatal(err)
		}

		secondRan := false
		restoreOnce := true
		entities.OnRemove[Position](w, func(entities.Entity, *Position) {
			if restoreOnce {
				restoreOnce = false
				if err := w.Restore(snap); err != nil {
					t.Errorf("Restore in OnRemove: %v", err)
				}
			}
		})
		entities.OnRemove[Position](w, func(entities.Entity, *Position) {
			secondRan = true
		})

		w.Destroy(e)
		if secondRan {
			t.Fatal("second OnRemove hook ran after Restore cleared destroy state")
		}

		// Restored entity can now be destroyed cleanly with both hooks firing.
		var live entities.Entity
		w.Each(func(got entities.Entity) bool { live = got; return false })
		w.Destroy(live)
		if !secondRan {
			t.Fatal("expected second OnRemove hook to fire on subsequent destroy")
		}
	})
}

func TestRestoreClearResetDisposeDoNotRunHooks(t *testing.T) {
	w := entities.NewWorld()
	if err := entities.RegisterCodec[Position](w, "position"); err != nil {
		t.Fatal(err)
	}
	if err := entities.RegisterCodec[entities.Transform2D](w, "transform2d"); err != nil {
		t.Fatal(err)
	}
	h := w.Hierarchy2D()
	p := w.Spawn()
	c := w.Spawn()
	entities.Set(w, p, Position{X: 1, Y: 2})
	h.SetLocal(p, entities.NewTransform2D(10, 20))
	h.SetLocal(c, entities.NewTransform2D(3, 4))
	_ = h.SetParent(c, p, false)
	h.Sync()

	snap, err := w.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	var calls int
	w.OnSpawn(func(entities.Entity) { calls++ })
	w.OnDestroy(func(entities.Entity) { calls++ })
	entities.OnAdd[Position](w, func(entities.Entity, *Position) { calls++ })
	entities.OnRemove[Position](w, func(entities.Entity, *Position) { calls++ })
	entities.OnAdd[entities.Transform2D](w, func(entities.Entity, *entities.Transform2D) { calls++ })
	entities.OnRemove[entities.Transform2D](w, func(entities.Entity, *entities.Transform2D) { calls++ })
	entities.OnAdd[entities.WorldTransform2D](w, func(entities.Entity, *entities.WorldTransform2D) { calls++ })
	entities.OnRemove[entities.WorldTransform2D](w, func(entities.Entity, *entities.WorldTransform2D) { calls++ })

	w.Clear()
	if calls != 0 {
		t.Fatalf("Clear ran %d hooks, want 0", calls)
	}
	if err := w.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("Restore ran %d hooks, want 0", calls)
	}
	w.Reset()
	if calls != 0 {
		t.Fatalf("Reset ran %d hooks, want 0", calls)
	}

	// Hooks remain registered after Clear/Restore/Reset.
	fresh := w.Spawn()
	entities.Set(w, fresh, Position{X: 9, Y: 9})
	w.Destroy(fresh)
	if calls != 4 {
		t.Fatalf("after Clear/Restore/Reset, Spawn+Set+Destroy ran %d hooks, want 4", calls)
	}

	// Dispose does not run hooks either.
	calls = 0
	another := w.Spawn()
	entities.Set(w, another, Position{X: 5, Y: 5})
	calls = 0
	w.Dispose()
	if calls != 0 {
		t.Fatalf("Dispose ran %d hooks, want 0", calls)
	}
}

func TestCommandsAndHooksNilAndDisposedSafety(t *testing.T) {
	var nilWorld *entities.World
	if nilWorld.Commands() != nil {
		t.Fatal("nil World.Commands() must return nil")
	}
	if nilWorld.ApplyCommands() != 0 {
		t.Fatal("nil World.ApplyCommands() must return 0")
	}
	var zeroCmds entities.Commands
	if zeroCmds.Spawn(nil) != entities.Zero {
		t.Fatal("zero Commands.Spawn must return Zero")
	}
	zeroCmds.Destroy(entities.MakeEntity(0, 1))
	zeroCmds.Defer(func(*entities.World) { t.Fatal("zero Commands.Defer must not run") })
	entities.SetLater(&zeroCmds, entities.MakeEntity(0, 1), Position{})
	entities.RemoveLater[Position](&zeroCmds, entities.MakeEntity(0, 1))

	nilWorld.OnSpawn(func(entities.Entity) {})()
	nilWorld.OnDestroy(func(entities.Entity) {})()
	entities.OnAdd[Position](nilWorld, func(entities.Entity, *Position) {})()
	entities.OnRemove[Position](nilWorld, func(entities.Entity, *Position) {})()

	w := entities.NewWorld()
	w.OnSpawn(nil)()
	w.OnDestroy(nil)()
	entities.OnAdd[Position](w, nil)()
	entities.OnRemove[Position](w, nil)()
	w.Dispose()
	if w.Commands().Spawn(nil) != entities.Zero {
		t.Fatal("disposed Commands.Spawn must return Zero")
	}
	if w.ApplyCommands() != 0 {
		t.Fatal("disposed ApplyCommands must return 0")
	}
}

func TestCommandsAndHooksSteadyStateZeroAllocs(t *testing.T) {
	w := entities.NewWorld()
	prefab := entities.With(entities.NewPrefab("bullet"), Position{X: 1, Y: 2})
	buf := make([]entities.Entity, 64)
	noopDefer := func(*entities.World) {}

	var hookHits int
	w.OnSpawn(func(entities.Entity) { hookHits++ })
	w.OnDestroy(func(entities.Entity) { hookHits++ })
	entities.OnAdd[Position](w, func(entities.Entity, *Position) { hookHits++ })
	entities.OnAdd[Velocity](w, func(entities.Entity, *Velocity) { hookHits++ })
	entities.OnRemove[Position](w, func(entities.Entity, *Position) { hookHits++ })
	entities.OnRemove[Velocity](w, func(entities.Entity, *Velocity) { hookHits++ })

	round := func() {
		c := w.Commands()
		for i := range buf {
			e := c.Spawn(prefab)
			entities.SetLater(c, e, Velocity{DX: float64(i), DY: 1})
			buf[i] = e
		}
		c.Defer(noopDefer)
		w.ApplyCommands()

		for _, e := range buf {
			entities.RemoveLater[Velocity](c, e)
			c.Destroy(e)
		}
		w.ApplyCommands()
	}

	// Warm up backing buffers.
	round()
	round()

	if allocs := testing.AllocsPerRun(50, round); allocs != 0 {
		t.Fatalf("steady-state Commands+Hooks allocated %.2f times/run, want 0", allocs)
	}
	if hookHits == 0 {
		t.Fatal("expected hooks to run during steady-state test")
	}

	// Scheduler.Step with FlushAfter and end-of-step flush: 0 allocs/op.
	s := entities.NewScheduler()
	_ = s.AddSystem("spawn", func(w *entities.World, _ time.Duration) {
		c := w.Commands()
		for i := range buf {
			e := c.Spawn(prefab)
			entities.SetLater(c, e, Velocity{DX: float64(i)})
			buf[i] = e
		}
	}, entities.FlushAfter())
	_ = s.AddSystem("reap", func(w *entities.World, _ time.Duration) {
		c := w.Commands()
		entities.Each2(w, func(e entities.Entity, _ *Position, _ *Velocity) bool {
			c.Destroy(e)
			return true
		})
	}, entities.After("spawn"))
	if err := s.Step(w, time.Second/60); err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if err := s.Step(w, time.Second/60); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("steady-state Scheduler.Step with Commands allocated %.2f times/run, want 0", allocs)
	}
}

func BenchmarkCommandsSpawnSetDestroy(b *testing.B) {
	const batch = 256
	w := entities.NewWorld()
	prefab := entities.With(entities.NewPrefab("bullet"), Position{X: 1, Y: 2})
	buf := make([]entities.Entity, batch)

	// Warm up world and command buffers.
	c := w.Commands()
	for i := range buf {
		e := c.Spawn(prefab)
		entities.SetLater(c, e, Velocity{DX: 1, DY: 2})
		buf[i] = e
	}
	w.ApplyCommands()
	for _, e := range buf {
		entities.RemoveLater[Velocity](c, e)
		c.Destroy(e)
	}
	w.ApplyCommands()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := w.Commands()
		for j := range buf {
			e := c.Spawn(prefab)
			entities.SetLater(c, e, Velocity{DX: 1, DY: 2})
			buf[j] = e
		}
		w.ApplyCommands()
		for _, e := range buf {
			entities.RemoveLater[Velocity](c, e)
			c.Destroy(e)
		}
		w.ApplyCommands()
	}
}

func BenchmarkCommandsQueryDestroy(b *testing.B) {
	const count = 256
	w := entities.NewWorld()
	prefab := entities.With(entities.With(entities.NewPrefab("enemy"), Position{}), Health{Current: 0, Max: 10})
	seed := func() {
		c := w.Commands()
		for i := 0; i < count; i++ {
			c.Spawn(prefab)
		}
		w.ApplyCommands()
	}

	// Warm up.
	seed()
	c := w.Commands()
	entities.Each2(w, func(e entities.Entity, _ *Position, h *Health) bool {
		if h.Current <= 0 {
			c.Destroy(e)
		}
		return true
	})
	w.ApplyCommands()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		seed()
		c := w.Commands()
		entities.Each2(w, func(e entities.Entity, _ *Position, h *Health) bool {
			if h.Current <= 0 {
				c.Destroy(e)
			}
			return true
		})
		w.ApplyCommands()
	}
}
