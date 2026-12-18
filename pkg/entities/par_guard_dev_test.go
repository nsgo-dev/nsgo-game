//go:build !release

package entities_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestParQueryRefusesStructuralMutationsDev(t *testing.T) {
	type extraComp struct{ V int }
	type unseenComp struct{ V int }

	for _, workers := range []int{1, 4} {
		type guardCtx struct {
			w            *entities.World
			e            entities.Entity
			h            *entities.Hierarchy2D
			cmds         *entities.Commands
			snap         entities.WorldSnapshot
			unsubSpawn   func()
			unsubDestroy func()
			unsubAdd     func()
			unsubRemove  func()
		}
		cases := []struct {
			name string
			op   func(ctx guardCtx)
		}{
			{"World.Spawn", func(ctx guardCtx) { ctx.w.Spawn() }},
			{"World.Destroy", func(ctx guardCtx) { ctx.w.Destroy(ctx.e) }},
			{"World.Clear", func(ctx guardCtx) { ctx.w.Clear() }},
			{"World.Reset", func(ctx guardCtx) { ctx.w.Reset() }},
			{"World.Dispose", func(ctx guardCtx) { ctx.w.Dispose() }},
			{"World.Restore", func(ctx guardCtx) { _ = ctx.w.Restore(ctx.snap) }},
			{"World.ApplyCommands", func(ctx guardCtx) { ctx.w.ApplyCommands() }},
			{"Set", func(ctx guardCtx) { entities.Set(ctx.w, ctx.e, extraComp{V: 7}) }},
			{"Remove", func(ctx guardCtx) { entities.Remove[parPos](ctx.w, ctx.e) }},
			{"Store.Set", func(ctx guardCtx) { entities.Component[parPos](ctx.w).Set(ctx.e, parPos{X: 99}) }},
			{"Store.Remove", func(ctx guardCtx) { entities.Component[parPos](ctx.w).Remove(ctx.e) }},
			{"Component.NewStore", func(ctx guardCtx) { _ = entities.Component[unseenComp](ctx.w) }},
			{"Commands.Spawn", func(ctx guardCtx) { ctx.cmds.Spawn(nil) }},
			{"Commands.Destroy", func(ctx guardCtx) { ctx.cmds.Destroy(ctx.e) }},
			{"Commands.Defer", func(ctx guardCtx) { ctx.cmds.Defer(func(*entities.World) {}) }},
			{"SetLater", func(ctx guardCtx) { entities.SetLater(ctx.cmds, ctx.e, extraComp{V: 1}) }},
			{"RemoveLater", func(ctx guardCtx) { entities.RemoveLater[parPos](ctx.cmds, ctx.e) }},
			{"World.OnSpawn", func(ctx guardCtx) { ctx.w.OnSpawn(func(entities.Entity) {}) }},
			{"World.OnDestroy", func(ctx guardCtx) { ctx.w.OnDestroy(func(entities.Entity) {}) }},
			{"OnAdd", func(ctx guardCtx) { entities.OnAdd[parPos](ctx.w, func(entities.Entity, *parPos) {}) }},
			{"OnRemove", func(ctx guardCtx) { entities.OnRemove[parPos](ctx.w, func(entities.Entity, *parPos) {}) }},
			{"World.OnSpawn.remove", func(ctx guardCtx) { ctx.unsubSpawn() }},
			{"World.OnDestroy.remove", func(ctx guardCtx) { ctx.unsubDestroy() }},
			{"OnAdd.remove", func(ctx guardCtx) { ctx.unsubAdd() }},
			{"OnRemove.remove", func(ctx guardCtx) { ctx.unsubRemove() }},
			{"MarkChanged", func(ctx guardCtx) { entities.MarkChanged[parPos](ctx.w, ctx.e) }},
			{"Mut", func(ctx guardCtx) { entities.Mut[parPos](ctx.w, ctx.e) }},
			{"World.ChangeTick", func(ctx guardCtx) { ctx.w.ChangeTick() }},
			{"RegisterCodec", func(ctx guardCtx) { _ = entities.RegisterCodec[extraComp](ctx.w, "extra") }},
			{"DecodeComponent", func(ctx guardCtx) { _ = ctx.w.DecodeComponent(ctx.e, "pos", json.RawMessage(`{"X":1,"Y":2}`)) }},
			{"RemoveComponent", func(ctx guardCtx) { _, _ = ctx.w.RemoveComponent(ctx.e, "pos") }},
			{"Hierarchy2D.SetRemovePolicy", func(ctx guardCtx) { ctx.h.SetRemovePolicy(entities.RemoveCascade) }},
			{"Hierarchy2D.SetLocal", func(ctx guardCtx) { ctx.h.SetLocal(ctx.e, entities.IdentityTransform2D()) }},
			{"Hierarchy2D.SetParent", func(ctx guardCtx) { _ = ctx.h.SetParent(ctx.e, entities.Zero, false) }},
			{"Hierarchy2D.Sync", func(ctx guardCtx) { ctx.h.Sync() }},
			{"Hierarchy2D.DestroyWithPolicy", func(ctx guardCtx) { ctx.h.DestroyWithPolicy(ctx.e, entities.RemoveDetach) }},
			{"World.AddToGroup", func(ctx guardCtx) { ctx.w.AddToGroup(ctx.e, "enemies") }},
			{"World.RemoveFromGroup", func(ctx guardCtx) { ctx.w.RemoveFromGroup(ctx.e, "allies") }},
			{"SetResource", func(ctx guardCtx) { entities.SetResource(ctx.w, parPos{X: 1, Y: 2}) }},
			{"RemoveResource", func(ctx guardCtx) { entities.RemoveResource[parPos](ctx.w) }},
			{"RegisterResourceCodec", func(ctx guardCtx) { _ = entities.RegisterResourceCodec[extraComp](ctx.w, "extra") }},
		}

		for _, tc := range cases {
			t.Run(fmt.Sprintf("workers=%d/%s", workers, tc.name), func(t *testing.T) {
				w, all := makeParWorld(128)
				target := all[64] // even index -> has both parPos and parVel
				w.AddToGroup(target, "allies")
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

				var recovered any
				func() {
					defer func() { recovered = recover() }()
					entities.ParEach2(w, entities.ParOptions{Workers: workers, ChunkSize: 16}, func(e entities.Entity, _ *parPos, _ *parVel) {
						if e == target {
							tc.op(guardCtx{
								w:            w,
								e:            e,
								h:            h,
								cmds:         cmds,
								snap:         snap,
								unsubSpawn:   unsubSpawn,
								unsubDestroy: unsubDestroy,
								unsubAdd:     unsubAdd,
								unsubRemove:  unsubRemove,
							})
						}
					})
				}()
				if recovered == nil {
					t.Fatalf("expected panic for %s during ParEach2(workers=%d)", tc.name, workers)
				}
				msg := fmt.Sprint(recovered)
				if !strings.Contains(msg, "forbidden during parallel query") {
					t.Fatalf("unexpected panic message for %s: %q", tc.name, msg)
				}
				if w.Disposed() {
					t.Fatalf("world was disposed despite refused %s", tc.name)
				}
				if w.Count() != countBefore || !w.Alive(target) {
					t.Fatalf("world state mutated by refused %s: count=%d (want %d), alive=%v", tc.name, w.Count(), countBefore, w.Alive(target))
				}
				// Verify the world is cleanly unlocked after panic recovery.
				fresh := w.Spawn()
				if fresh == entities.Zero {
					t.Fatalf("world remained locked after recovered %s panic", tc.name)
				}
			})
		}
	}
}
