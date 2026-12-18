//go:build release

package entities_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestParQueryRefusesStructuralMutationsRelease(t *testing.T) {
	type extraComp struct{ V int }
	type unseenComp struct{ V int }

	for _, workers := range []int{1, 4} {
		t.Run(fmt.Sprintf("workers=%d", workers), func(t *testing.T) {
			w, all := makeParWorld(128)
			target := all[64]
			w.AddToGroup(target, "allies")
			entities.SetResource(w, parPos{X: 5, Y: 6})
			_ = entities.RegisterCodec[parPos](w, "pos")
			h := w.Hierarchy2D()
			cmds := w.Commands()
			unsubSpawn := w.OnSpawn(func(entities.Entity) {})
			unsubDestroy := w.OnDestroy(func(entities.Entity) {})
			unsubAdd := entities.OnAdd[parPos](w, func(entities.Entity, *parPos) {})
			unsubRemove := entities.OnRemove[parPos](w, func(entities.Entity, *parPos) {})
			snap, err := w.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			countBefore := w.Count()
			var errs atomic.Int32

			entities.ParEach2(w, entities.ParOptions{Workers: workers, ChunkSize: 16}, func(e entities.Entity, p *parPos, _ *parVel) {
				if e == target {
					if w.Spawn() != entities.Zero {
						errs.Add(1)
					}
					w.Destroy(e)
					w.Clear()
					w.Reset()
					w.Dispose()
					if !errors.Is(w.Restore(snap), entities.ErrParallelMutation) {
						errs.Add(1)
					}
					if w.ApplyCommands() != 0 {
						errs.Add(1)
					}
					entities.Set(w, e, extraComp{V: 7})
					entities.Remove[parPos](w, e)
					entities.Component[parPos](w).Set(e, parPos{X: 99})
					entities.Component[parPos](w).Remove(e)
					if entities.Component[unseenComp](w) != nil {
						errs.Add(1)
					}
					if cmds.Spawn(nil) != entities.Zero {
						errs.Add(1)
					}
					cmds.Destroy(e)
					cmds.Defer(func(*entities.World) { errs.Add(1) })
					entities.SetLater(cmds, e, extraComp{V: 1})
					entities.RemoveLater[parPos](cmds, e)
					w.OnSpawn(func(entities.Entity) {})
					w.OnDestroy(func(entities.Entity) {})
					entities.OnAdd[parPos](w, func(entities.Entity, *parPos) {})
					entities.OnRemove[parPos](w, func(entities.Entity, *parPos) {})
					unsubSpawn()
					unsubDestroy()
					unsubAdd()
					unsubRemove()
					entities.MarkChanged[parPos](w, e)
					if _, ok := entities.Mut[parPos](w, e); ok {
						errs.Add(1)
					}
					if w.ChangeTick() != 0 {
						errs.Add(1)
					}
					if !errors.Is(entities.RegisterCodec[extraComp](w, "extra"), entities.ErrParallelMutation) {
						errs.Add(1)
					}
					if !errors.Is(w.DecodeComponent(e, "pos", json.RawMessage(`{"X":1,"Y":2}`)), entities.ErrParallelMutation) {
						errs.Add(1)
					}
					if _, err := w.RemoveComponent(e, "pos"); !errors.Is(err, entities.ErrParallelMutation) {
						errs.Add(1)
					}
					h.SetRemovePolicy(entities.RemoveCascade)
					if h.RemovePolicy() != entities.RemoveDetach {
						errs.Add(1)
					}
					h.SetLocal(e, entities.IdentityTransform2D())
					if !errors.Is(h.SetParent(e, entities.Zero, false), entities.ErrParallelMutation) {
						errs.Add(1)
					}
					if h.Sync() != 0 {
						errs.Add(1)
					}
					h.DestroyWithPolicy(e, entities.RemoveDetach)
					w.AddToGroup(e, "enemies")
					w.RemoveFromGroup(e, "allies")
					entities.SetResource(w, extraComp{V: 9})
					entities.RemoveResource[parPos](w)
					if !errors.Is(entities.RegisterResourceCodec[extraComp](w, "extra"), entities.ErrParallelMutation) {
						errs.Add(1)
					}
				}
				p.X += 1.0
			})

			if errs.Load() != 0 {
				t.Fatalf("release guard failed %d refusal checks", errs.Load())
			}
			if w.Disposed() || w.Count() != countBefore || !w.Alive(target) {
				t.Fatalf("world state mutated in release build: disposed=%v count=%d (want %d) alive=%v",
					w.Disposed(), w.Count(), countBefore, w.Alive(target))
			}
			if entities.Has[extraComp](w, target) {
				t.Fatal("extraComp was attached despite release refusal")
			}
			if g, ok := entities.Get[entities.Groups](w, target); !ok || !g.Has("allies") || g.Has("enemies") {
				t.Fatalf("group membership mutated despite release refusal: %+v (ok=%v)", g, ok)
			}
			if _, ok := entities.Resource[extraComp](w); ok {
				t.Fatal("extraComp resource was set despite release refusal")
			}
			if r, ok := entities.Resource[parPos](w); !ok || *r != (parPos{X: 5, Y: 6}) {
				t.Fatalf("parPos resource mutated despite release refusal: %+v (ok=%v)", r, ok)
			}
			if applied := w.ApplyCommands(); applied != 0 {
				t.Fatalf("ApplyCommands ran %d refused commands, want 0", applied)
			}
			// After exiting ParEach2, mutations succeed normally.
			if w.Spawn() == entities.Zero {
				t.Fatal("Spawn failed after ParEach2 exited")
			}
		})
	}
}
