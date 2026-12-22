---
title: Entities
description: A small entity component system with queries, ordered systems, prefabs and snapshots.
group: 2D Games
order: 52
---

A small, zero-reflection entity-component-system (ECS) for NSGo games: generational entities, typed sparse-set components, allocation-free queries, topologically ordered systems, prefabs and JSON world snapshots integrated with `game/save`.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/entities"
```

`go tool game generate component <name>`, `system <name>` and `prefab <name>` write a new component, system or prefab into a game with its registration and a test; see [Command Line](cli.md#generate).

## Architectural decision

Before implementing `entities` ([#136](https://github.com/nsgo-dev/nsgo-game/issues/136)), three designs were compared for representing game objects in `github.com/nsgo-dev/nsgo-game`:

1. **A small, zero-reflection, generational-index ECS with typed sparse-set storage** (chosen).
2. **An object-oriented scene tree** of heap-allocated nodes with virtual update methods.
3. **A reflection-driven archetype ECS** with dynamic component tables and query planners.

Option (1) was chosen for five reasons:

- **Zero-allocation hot loops**: entities are 64-bit generational handles (32-bit slot index + 32-bit generation) recycled through a free list, and each component type lives in a contiguous typed sparse set (`Store[T]`). Creating and destroying 100k entities in steady state, accessing components, and iterating queries perform zero heap allocations.
- **Zero reflection**: Go generics identify component stores through zero-sized type tags and keep all component access, queries and prefab builders statically typed with no `reflect` imports.
- **Safe handle lifetimes**: destroying an entity increments its slot generation before recycling it, so stale `Entity` handles never alias newly spawned entities.
- **Explicit, deterministic execution**: systems declare `Before` and `After` constraints resolved once by Kahn's topological sort with registration-order tie-breaking. Cycles and missing targets fail cleanly, and `Order()` exposes the exact execution sequence for debug overlays.
- **Clean serialization boundaries**: only component types registered with `RegisterCodec[T]` are written to deterministic `WorldSnapshot` JSON values and saved through `game/save`, keeping transient runtime handles (sprites, audio voices) out of save files while preserving entity IDs and cross-entity references.

## Entities and World

An `Entity` is a `uint64` carrying a 32-bit slot index and a 32-bit generation (`entities.Zero` is the invalid handle and is never alive). `World` owns entities and their component stores.

- `NewWorld()` returns a fresh world (the zero value of `World` is also ready to use).
- `Spawn()`, `Destroy(e)`, `Alive(e)` and `Count()` manage entity lifetimes with free-list recycling.
- `Clear()` removes all entities and components while bumping generations and keeping slice capacities and typed world resources for zero-allocation reuse. `Reset()` removes all entities and typed world resources and releases component and active entity backing storage while keeping bumped slot generations and registered codecs, so handles from before `Reset()` stay dead even after new entities are spawned.
- `Attach(cx)` binds the world to an NSGo `*core.Scope` so `Dispose()` runs automatically when the scope is disposed.

```go
world := entities.NewWorld()
world.Attach(cx)

hero := world.Spawn()
world.Alive(hero) // true
world.Destroy(hero)
world.Alive(hero) // false, even after the slot is recycled
```

## Components and queries

Each component type `T` is stored in a typed sparse set (`*Store[T]`). Top-level generic functions operate directly on a `*World`, and `Component[T](w)` returns the underlying `*Store[T]` for direct inner-loop access.

- `Set[T](w, e, v)`, `Get[T](w, e)`, `Has[T](w, e)` and `Remove[T](w, e)` attach, read, check and detach components in O(1) time.
- `Each1[A]`, `Each2[A, B]`, `Each3[A, B, C]`, `Each4[A, B, C, D]`, `Each5[A, B, C, D, E]` and `Each6[A, B, C, D, E, F]` iterate over the smallest sparse set (first on ties) and check O(1) membership in the others, visiting exact matches in deterministic order with zero reflection and zero heap allocations. Returning `false` stops iteration early. The component pointers are valid only inside the callback and only until it adds a component of an iterated type: adding can grow the store and move its values, so prefer `w.Commands()` (or collect entities and act after the loop). A callback may destroy the entity it was handed, but not add or remove other entities of the iterated stores; record those on `w.Commands()` instead.

```go
type Position struct{ X, Y float64 }
type Velocity struct{ DX, DY float64 }

entities.Set(world, hero, Position{X: 10, Y: 20})
entities.Set(world, hero, Velocity{DX: 60, DY: 0})

entities.Each2[Position, Velocity](world, func(e entities.Entity, p *Position, v *Velocity) bool {
	p.X += v.DX * dt.Seconds()
	p.Y += v.DY * dt.Seconds()
	return true
})
```

## Systems and update order

`Scheduler` runs named systems in a deterministic topological order on each `gameloop.Loop` fixed step.

- `AddSystem(name, fn, opts...)` registers a system with optional `Before(other)`, `After(other)`, `RunIf(cond)`, `FlushAfter()` and `Mode(m)` options. Targets may be registered in any order.
- `HasSystem(name)` reports whether a system with `name` is already registered on the scheduler.
- `SetEnabled(name, enabled)` switches a system off or on without changing its place in the resolved order (returning `ErrUnknownSystem` for an unregistered name), and `Enabled(name)` reports its current state. Changing a system's enabled state during `Step` or `StepPaused` takes effect immediately for later systems in the same step.
- `Build()` validates constraints and resolves execution order with Kahn's algorithm, breaking ties by registration order. Unknown targets return `ErrUnknownSystem` and cycles return `ErrSystemCycle`.
- `Order()` returns the resolved names and `String()` formats them as `"a -> b -> c"` for debug overlays. Disabled systems keep their place in `Order()`.
- `Mode(ProcessMode)` chooses when a system runs: `ProcessPausable` (the default) runs in `Step`, `ProcessWhenPaused` runs in `StepPaused`, and `ProcessAlways` runs in both.
- `Slices(k)` runs a system every step on a deterministic 1/k of the entities that match it. `World.Slice()` reports the slice due this step and the dt summed over the steps since that slice last ran, and `Each1Slice`, `Each2Slice` and `Each3Slice` visit only entities whose stable `SliceOf` handle belongs to the current slice, passing that summed dt to the callback. Every entity is visited once per k steps, destroying an entity never moves another entity between slices, and a wave spawned on one step spreads across k steps instead of spiking every k-th step. `k <= 1` runs every entity every step. Slice accumulation is scheduler state, not world state: a world snapshot written mid-window restarts the slices when it is loaded with a fresh scheduler, so save on a k-step boundary and rebuild the same schedule, or keep cadence state in the entity's `LOD` component with `LODSystem.Simulate`, whose state does survive a snapshot.
- `Step(w, dt)` resolves if needed, runs each enabled `ProcessPausable` and `ProcessAlways` system in order, and calls `w.ApplyCommands()` after any system configured with `FlushAfter()` and again at the end of the step, with zero steady-state allocations. `StepPaused(w, dt)` runs each enabled `ProcessWhenPaused` and `ProcessAlways` system in the same resolved order, also with zero allocations.
- For reusable plugins, `game/pkg/gameplugin` adds four standard stage anchor pairs (`StageInput` -> `StageUpdate` -> `StagePhysics` -> `StageLate`) once per scheduler so plugin systems can attach to a stage without knowing the game's system names; see [Plugins](plugins.md#standard-scheduler-stages).

```go
sched := entities.NewScheduler()
_ = sched.AddSystem("input", readInput)
_ = sched.AddSystem("physics", stepPhysics, entities.After("input"))
_ = sched.AddSystem("shake", stepShake, entities.Mode(entities.ProcessAlways), entities.After("physics"))
_ = sched.AddSystem("pause_ui", stepPauseUI, entities.Mode(entities.ProcessWhenPaused), entities.After("shake"))
_ = sched.AddSystem("render", syncSprites, entities.After("physics"))

loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		_ = sched.Step(world, dt)
	},
	PausedUpdate: func(dt time.Duration) {
		_ = sched.StepPaused(world, dt)
	},
}
```

## Prefabs

A `Prefab` is a named template that stamps a preset group of components onto newly spawned entities.

- `NewPrefab(name)` creates a template, and `Clone(name)` derives a variant without mutating the original.
- `With[T](p, v)` attaches a value component copied per entity.
- `WithFunc[T](p, make)` invokes `make()` on each spawn so slices, maps and pointers are never shared across entities.
- `Spawn(w)` and `SpawnN(w, n)` create independent entities from the template.

```go
goblin := entities.NewPrefab("goblin")
entities.With(goblin, Position{X: 10, Y: 20})
entities.WithFunc(goblin, func() Inventory {
	return Inventory{Items: []string{"dagger"}}
})

squad := goblin.SpawnN(world, 5)
```

## 2D transform hierarchy

`world.Hierarchy2D()` (or `entities.NewHierarchy2D(world)`) attaches a parent-child 2D transform hierarchy to a World. Local transforms live in the `Transform2D` component (`X`, `Y`, `Rotation`, `ScaleX`, `ScaleY`, `SkewX`, `SkewY`, `Hidden`; build one with `NewTransform2D` or `IdentityTransform2D`, since the zero value has zero scale), and `Sync()` composes them into cached `WorldTransform2D` components that `Each1`/`Each2`/`Each3` can iterate directly.

```go
h := world.Hierarchy2D()
ship, turret := world.Spawn(), world.Spawn()
h.SetLocal(ship, entities.NewTransform2D(100, 50))
h.SetLocal(turret, entities.NewTransform2D(0, -12))
_ = h.SetParent(turret, ship, false)
h.SetRotation(ship, 0.5)
h.Sync()
wt, _ := h.WorldTransform(turret)
_ = wt
```

- `SetLocal`, `SetPosition`, `SetRotation`, `SetScale`, `SetSkew`, `SetVisible`, `SetTopLevel` and `entities.Set` with a `Transform2D` mark the entity and its subtree dirty. After writing through a `*Transform2D` from `Get` or a store, call `h.MarkDirty(e)`.
- `Transform2D.TopLevel` (set directly or via `h.SetTopLevel(e, true)`) skips parent matrix multiplication so the entity's world transform equals its local transform, while preserving parent-child lifetime (`RemoveCascade`), `WorldVisible` inheritance, and keep-world reparent/detach semantics.
- Visibility is inherited: `WorldTransform2D.WorldVisible` is false when the entity or any ancestor is hidden.
- `SetParent(child, parent, keepWorld)` and `Detach(child, keepWorld)` keep the child's local transform, or with `keepWorld` recompute it (including `SkewX`/`SkewY`) so the child keeps its exact world matrix even under rotated, non-uniformly scaled parents. A keep-world reparent whose relative transform is non-finite or collinear non-zero returns `ErrNotDecomposable` and changes nothing; cycles return `ErrCycle` and dead entities `ErrDeadEntity`.
- Destroying a parent applies the hierarchy's `RemovePolicy` (`SetRemovePolicy`): `RemoveDetach` (default) detaches the children keeping their local transforms, `RemoveDetachKeepWorld` detaches them keeping their world transforms, and `RemoveCascade` destroys the whole subtree. `DestroyWithPolicy(e, policy)` overrides it for one call.
- Tree navigation and sibling ordering: `h.Index(e)` returns `e`'s 0-based position among its parent's direct children (`-1` for roots or dead entities), `h.MoveChild(child, index)` moves a child to another sibling index (`ErrNoParent` / `ErrIndexOutOfRange`), `h.EachDescendant(e, fn)` walks every strict descendant in deterministic pre-order with zero steady-state allocations (safe under re-entrancy and mutations), and `h.IsAncestor(a, e)` reports whether `a` is a strict ancestor of `e`.
- Snapshots only include registered components: call `RegisterCodec[entities.Transform2D](w, "transform2d")` to save local transforms. `WorldTransform2D` is derived, so it does not need a codec; the hierarchy reseeds from the restored local transforms.

## Groups

Entities can belong to named groups stored in the `Groups` component and indexed per group on `World` in deterministic spawn order:

```go
world.AddToGroup(enemy, "enemies")
world.AddToGroup(enemy, "solid")

world.InGroup("enemies", func(e entities.Entity) bool {
	// Safe to destroy or remove entities from the group during iteration.
	return true
})
first, ok := world.FirstInGroup("enemies")
world.RemoveFromGroup(enemy, "solid")
```

- **Indexed, zero-allocation queries**: `World.InGroup(group, fn)` and `World.FirstInGroup(group)` read a per-group index updated automatically on `AddToGroup`, `RemoveFromGroup`, `Set[Groups]`, `Remove[Groups]`, `Destroy`, `Clear`, `Reset`, and `Restore`, so queries never scan all entities and allocate nothing in steady state.
- **Deterministic spawn order & mutation safety**: members are visited in spawn order even when slots are recycled or groups are attached out of order. Destroying or removing entities inside `InGroup` is safe (tombstoned while iterating and compacted once the loop exits); newly added entities are not visited by the in-progress call.
- **Snapshots**: call `RegisterCodec[entities.Groups](w, "groups")` to persist group memberships; `Restore` rebuilds the group index automatically.

## Spawning from YAML scenes

`game/sceneformat` spawns a self-contained YAML scene directly into a `*World` with `SpawnEntities` (transforms and `ObjectRef` only) or `SpawnEntitiesWith` (also attaching typed ECS components declared on a `ComponentRegistry` via `ComponentType.Spawn`):

```go
type Health struct{ HP, Max int }

reg := sceneformat.NewComponentRegistry()
reg.MustRegister(sceneformat.ComponentType{
	Name: "health",
	Fields: []sceneformat.Field{
		{Name: "hp", Kind: sceneformat.FieldInt, Default: 10},
		{Name: "max", Kind: sceneformat.FieldInt, Default: 10},
	},
	Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
		entities.Set(w, e, Health{HP: fields["hp"].(int), Max: fields["max"].(int)})
		return nil
	},
})

spawned, err := sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{Components: reg})
```

- **Pre-spawn validation & defaults**: when `SpawnOptions.Components` is non-nil, every component on every object is validated and resolved with its defaults (`ComponentRegistry.Resolve`) before the first entity is spawned. Registries that only check files may leave `ComponentType.Spawn` nil.
- **Deterministic order**: entities spawn in depth-first document order (parents before children, linked into `Hierarchy2D` with `Transform2D`, `ObjectRef`, and `Groups` when the object declares `groups`), and within each object components run in ascending component-name order. Hidden layers spawn top-level objects hidden so their subtrees are not world-visible while still running `Spawn`.
- **Rollback on error**: if any `ComponentType.Spawn` returns an error, every entity created during the call is destroyed in reverse order (leaving pre-existing entities in `w` untouched) and the error names the layer, object ID and component.
- **Connected scenes**: `sceneformat.SpawnConnected(doc, world, reg, ctx)` passes `reg` through `SpawnEntitiesWith`, so connection handlers can immediately read typed components with `entities.Get`.

## Typed world resources

World-level state shared across systems (score, wave number, RNG stream, level bounds) can live on the `World` as typed resources, one value per Go type, with zero reflection:

- `SetResource[T](w, v)` stores or replaces the resource of type `T` on `w` (steady-state overwrites perform zero heap allocations).
- `Resource[T](w)` returns `(*T, bool)` pointing directly to the stored value for in-place reads and writes.
- `RemoveResource[T](w)` deletes the resource of type `T` if present.
- Resources survive `Clear()` (so resetting a level's entities preserves run-level state) and are cleared by `Reset()` and `Dispose()`.

```go
type Score struct {
	Points int `json:"points"`
}

entities.SetResource(world, Score{Points: 0})
if s, ok := entities.Resource[Score](world); ok {
	s.Points += 100
}
```

## Saving and loading a world

Worlds serialize to deterministic `WorldSnapshot` JSON values and integrate directly with `game/save`.

- `RegisterCodec[T](w, typeName)` registers a JSON codec for component type `T`. Unregistered components are omitted from snapshots.
- `w.QueryCodec(with, without)` queries live entities dynamically by registered component codec name in deterministic dense order (driving from the smallest `with` store, or ascending slot index when `with` is empty) with zero reflection, returning `ErrUnknownCodec` if any name in `with` or `without` is unregistered.
- `RegisterResourceCodec[T](w, name)` registers a JSON codec for world resource type `T`. Unregistered resources are omitted from snapshots; resource codec names are independent of component codec names.
- `w.Snapshot()` emits live entities in ascending slot-index order, components in ascending codec-name order, and registered resources in `WorldSnapshot.Resources` in ascending resource-codec-name order (`omitempty`, so snapshots without registered resources keep the exact `{"entities":[...]}` layout). Exact entity indices and generations are preserved so cross-entity `Entity` references stay valid after restore.
- `w.Restore(snap)` decodes entities, components and resources into a temporary world first and commits them atomically, leaving both existing entities and existing resources untouched if any codec is missing (`ErrUnknownCodec`), a resource name is empty or duplicated (`ErrInvalidSnapshot`), or decoding fails. Slots omitted from `snap` (including an empty snapshot) keep bumped generations so stale handles from before `Restore` stay dead even after new entities are spawned, and rolling a slot back to an earlier generation keeps a generation floor so destroying the restored entity never re-issues a generation already used before the restore. Resources omitted from `snap` are cleared on commit so rollback and legacy saves never leave stale world state behind.
- `SaveWorld(store, slot, w)` and `LoadWorld(store, slot, w)` persist and restore worlds through `save.Store` (both `save.NewStorageStore` and `save.NewFileStore`, including schema versions and migrations). `LoadWorld` checks the snapshot while the slot decodes, so a snapshot it cannot restore (an unknown component or resource codec, a bad parent, a component or resource that does not decode) falls back to the backup copy, and its error names the slot, the line and the field, such as `data.entities[2].parent` or `data.resources[0].name`.

```go
_ = entities.RegisterCodec[Position](world, "position")
_ = entities.RegisterCodec[Velocity](world, "velocity")

store := save.NewStorageStore(cx.Storage(), "game")
if err := entities.SaveWorld(store, "slot1", world); err != nil {
	return err
}

fresh := entities.NewWorld()
_ = entities.RegisterCodec[Position](fresh, "position")
_ = entities.RegisterCodec[Velocity](fresh, "velocity")
if err := entities.LoadWorld(store, "slot1", fresh); err != nil {
	return err
}
```
## Component change detection

`World.ChangeTick` returns an observation point and turns the change journal on; the clock advances on every call and before every system `Scheduler.Step` runs, and never goes back, so changes recorded after a tick was taken always carry a later one. `Store.Set` records `ChangeAdded` for a new component and `ChangeChanged` for replacement, `Mut` marks a pointer write before returning it, and `MarkChanged` covers writes through a pointer returned by `Get`. `AddedSince`, `ChangedSince`, `RemovedSince` and the lower-level `EachChange` read the journal after a saved tick in deterministic order. A removal record carries the stale entity handle and a nil component pointer. Callers keep one tick per system when they need independent observations, taking a new one at the end of each run.

The journal is an additive observer boundary. Existing `Each*` queries remain unchanged. The journal is only emptied by `Clear` and `Reset`; trimming it, snapshots, system sets and automatic scheduler-owned last-run cursors remain follow-up work.

## Conditional systems

Pass `RunIf(func(*World) bool)` to `Scheduler.AddSystem` to gate a system without changing its deterministic resolved order.

Compose predicates with `Not`, `And` and `Or`. Each condition runs immediately before its system, so a skipped system does not disturb later systems' order, and `Step` still makes no allocations of its own. A nil condition always holds, so `Not(nil)` never holds, `And` ignores nil conditions and holds when given none, and `Or` ignores them and does not hold when given none. System sets, state enter and exit schedules, state-scoped cleanup and profiler adapters remain follow-up work.

## Exclusion filters

`Each1Without[A, X]` visits entities carrying `A` while skipping entities carrying exclusion component `X`, preserving deterministic dense iteration without allocations. `Each2Without[A, B, X]`, `Each3Without[A, B, C, X]`, `Each4Without[A, B, C, D, X]`, `Each5Without[A, B, C, D, E, X]` and `Each6Without[A, B, C, D, E, F, X]` do the same for wider queries, still driving iteration from the smallest included store. This is useful for systems that omit dead or sleeping entities without adding a branch to every caller's query loop.

## Optional query components

`Each1Opt[A, Opt]`, `Each2Opt[A, B, Opt]` and `Each3Opt[A, B, C, Opt]` iterate only the required stores (driving from the smallest required store) and pass a live `*Opt` pointer when `Opt` is present or `nil` when absent, avoiding per-entity `Get` lookups with zero heap allocations. `Each1OptWithout[A, Opt, X]`, `Each2OptWithout[A, B, Opt, X]` and `Each3OptWithout[A, B, C, Opt, X]` compose optional components with an exclusion filter `X`.

## Parallel queries and ordered reductions

Heavy per-entity systems whose work depends only on each entity's own components and read-only shared inputs—such as RTS crowd steering, boids, projectile integration, or animation sampling—can fan out deterministically across cores with `ParEach1`–`ParEach4` and `ParReduce1`–`ParReduce4`.

- **Deterministic chunking**: queries drive from the smallest sparse set (breaking ties in type-parameter order) and split its dense slice into fixed chunks of `ParOptions.ChunkSize` (default `DefaultParChunkSize`, 64). Chunk boundaries depend only on dense order and `ChunkSize`, never on `Workers` or `runtime.GOMAXPROCS(0)`.
- **Ordered reductions**: `ParReduce1`–`ParReduce4` fold each chunk into a local partial result and combine non-empty chunk partials in ascending chunk order on every worker count (including `Workers: 1` and `js/wasm`). Because floating-point evaluation order and combination order never depend on goroutine completion order, results are bit-for-bit identical across `Workers: 1`, `2`, `4`, `8`, and web builds.
- **Worker pool and web fallback**: `ParOptions{Workers: 0}` uses a fixed pool sized from `runtime.GOMAXPROCS(0)` (clamped to `max(64, GOMAXPROCS*2)`), pooling job descriptors and reduction buffers for zero steady-state allocations (hoist capturing closures outside the frame loop so Go does not allocate a fresh closure per tick). On `js/wasm`, or with `Workers: 1` or a single chunk, calls run inline on the caller's goroutine with no goroutines and no allocations.
- **Which systems may use it**: callbacks may read and write only the component pointers handed to them (`*A`, `*B`, ...) and perform read-only lookups on other stores (`Get`, `Has`, `Alive`, `Count`, read-only `Each*`). Do not mutate shared state, write to another entity's components, or draw from a shared `random.Stream` inside a parallel callback.
- **Structural mutations refused**: spawning, destroying, adding or removing components, recording on `World.Commands`, registering hooks/codecs, or mutating `Hierarchy2D` during a parallel query panics in development builds and is refused cleanly under `-tags release` (returning `ErrParallelMutation` on error-returning methods). Collect entities needing structural changes via `ParReduce*` (or mark a component field) and apply them with `w.Commands()` after the parallel query returns.

Worked RTS crowd steering example (updating unit velocities and positions in parallel, then collecting arrived or defeated units in deterministic chunk order for `World.Commands`):

```go
type UnitPos struct{ X, Y float64 }
type UnitSteer struct{ VX, VY, GoalX, GoalY, MaxSpeed float64; Arrived bool }

opt := entities.ParOptions{ChunkSize: 64}

// 1. Steer every unit independently in parallel against read-only flow/obstacle data.
entities.ParEach2(world, opt, func(_ entities.Entity, p *UnitPos, s *UnitSteer) {
	dx, dy := s.GoalX-p.X, s.GoalY-p.Y
	dist := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	if dist < 2.0 {
		s.VX, s.VY, s.Arrived = 0, 0, true
		return
	}
	s.VX = (dx / dist) * s.MaxSpeed
	s.VY = (dy / dist) * s.MaxSpeed
	p.X += s.VX * dt.Seconds()
	p.Y += s.VY * dt.Seconds()
})

// 2. Reduce in deterministic chunk order, then queue deferred commands serially.
arrived := entities.ParReduce2(world, opt,
	func(e entities.Entity, _ *UnitPos, s *UnitSteer, acc []entities.Entity) []entities.Entity {
		if s.Arrived {
			return append(acc, e)
		}
		return acc
	},
	func(a, b []entities.Entity) []entities.Entity { return append(a, b...) },
)
cmds := world.Commands()
for _, e := range arrived {
	entities.RemoveLater[UnitSteer](cmds, e)
}
```

## Deferred commands

`w.Commands()` returns the world's deferred `*Commands` buffer so query callbacks and systems can spawn, destroy, or add and remove components without mutating stores during iteration.

- `c.Spawn(p)` reserves an `Entity` handle immediately and schedules the spawn (with optional `*Prefab` `p`). The handle is not alive until `ApplyCommands()` runs (`Alive` is false and `Count`, `Each` and `Snapshot` exclude it), yet it can be passed straight to `SetLater`, `RemoveLater`, `Destroy` or stored in another component. Immediate `w.Spawn()` calls never reuse a reserved slot.
- `c.Destroy(e)`, `SetLater[T](c, e, v)`, `RemoveLater[T](c, e)` and `c.Defer(fn)` record operations in order. Destroying the same entity twice or destroying an already-dead entity is a safe no-op when applied.
- `w.ApplyCommands()` runs every recorded command in exact record order and returns how many ran. Commands recorded while `ApplyCommands()` is running (from `Defer` callbacks or lifecycle hooks) append to the queue and run in FIFO order before `ApplyCommands()` returns. Buffers are reused across flushes for zero steady-state heap allocations.
- `Scheduler.Step` automatically applies pending commands at the end of the step. Pass `FlushAfter()` to `Scheduler.AddSystem` to flush immediately after a specific system runs so later systems in the same step observe its structural changes.
- `Clear()`, `Reset()` and `Restore()` discard pending commands and bump reserved slot generations so discarded handles never alias future spawns.

```go
_ = sched.AddSystem("combat", func(w *entities.World, _ time.Duration) {
	cmds := w.Commands()
	entities.Each2(w, func(e entities.Entity, p *Position, h *Health) bool {
		if h.HP <= 0 {
			cmds.Destroy(e)
			drop := cmds.Spawn(lootPrefab)
			entities.SetLater(cmds, drop, *p)
		}
		return true
	})
}, entities.FlushAfter())
```

## Lifecycle hooks

Register hooks to release engine resources (sprites, audio voices, physics bodies) or react when entities and components enter or leave the world:

- `w.OnSpawn(fn)` runs when an entity becomes alive via `World.Spawn`, `Prefab.Spawn`, or an applied `Commands.Spawn`.
- `w.OnDestroy(fn)` runs when a live entity is destroyed.
- `entities.OnAdd[T](w, fn)` runs when component `T` is attached to an entity that did not already carry `T` (replacing an existing `T` with `Set` does not run `OnAdd`).
- `entities.OnRemove[T](w, fn)` runs when component `T` is detached via `Remove` or `World.Destroy`.

Every registration returns an idempotent `remove` function. Hooks execute in registration order:

- **Destroy order**: `OnRemove` runs for each of the entity's components before `OnDestroy`. Under `Hierarchy2D`'s `RemoveCascade` policy, descendants run their `OnRemove` and `OnDestroy` hooks before their parents (children in sibling order); under `RemoveDetach` and `RemoveDetachKeepWorld`, children stay alive and only the destroyed parent runs its removal and destroy hooks.
- **Query safety**: hooks never run while the same component's store is being queried (`Store.Each`, `Each1`–`Each6`, `Each1Without`–`Each6Without`, `Each1Opt`–`Each3Opt`, `Each1OptWithout`–`Each3OptWithout`, `Each1Slice`–`Each3Slice`). If a callback mutates a queried store directly, its hooks wait and run in causal order as soon as the query exits.
- **Bulk state transitions**: `Restore`, `Clear`, `Reset` and `Dispose` do **not** run hooks. Hooks registered on `w` remain registered across `Clear`, `Reset` and `Restore`.

## Simulation level of detail

Crowds of thousands of agents do not need full-rate simulation far from every camera. `entities` provides the deterministic pieces to pick a level per entity; the game stores the result in an `LOD` component and decides which systems skip or slow down far levels, so systems that must see every entity (broadphase, health, replication) are unaffected.

- `NearestViewerDistance(x, y, viewers)` returns the distance to the nearest `Viewer`, or `math.MaxFloat32` with no viewers.
- `ResolveLOD(current, distance, bands, hysteresis)` maps a distance to the `Level` of the nearest `LODBand` whose `MaxDistance` covers it, or to the farthest band beyond all of them. Bands may be listed in any order. `hysteresis` is a fraction of the boundary distance an entity must cross before changing level, so one standing on a boundary does not flip each step. It does not allocate.
- `LOD` is the component carrying `Level`, `Previous`, `Steps` (fixed steps since the entity's last update), `LastDistance` and `Pending` (the dt accumulated since the entity's last update).

`LODSystem` resolves levels for every entity carrying `LOD` and can run the per-entity simulation on a level-derived cadence:

```go
lod := entities.NewLODSystem(entities.LODSystemOptions{
	Bands:      []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 80, Level: 1}, {MaxDistance: 200, Level: 2}},
	Hysteresis: 0.1,
	Caps:       []int{200, 400}, // at most 200 at level 0, 400 at level 1; level 2 is uncapped
	Cadence:    []int{1, 2, 4},  // level 0 every step, level 1 every 2, level 2 every 4
})
_ = sched.AddSystem("lod", func(w *entities.World, _ time.Duration) {
	lod.Update(w, viewers) // read the viewer list once per step
})
_ = sched.AddSystem("crowd", func(w *entities.World, dt time.Duration) {
	lod.Simulate(w, dt, func(w *entities.World, e entities.Entity, lod *entities.LOD, dt time.Duration) {
		// steering and movement for exactly the entities due this step
	})
}, entities.After("lod"))
```

- `Update(w, viewers)` measures each entity from its nearest viewer, applies `ResolveLOD` with the configured hysteresis, then applies caps after distance: when a level holds more entities than its cap, the farthest ones drop one level, and equal distances demote the larger `Entity` handle first, so the result never depends on store order. `Caps` entries that are zero or negative, and levels past the slice, are uncapped. `Position` can override the measured position; by default the entity's `Transform2D` is used and entities without one are skipped. `Update` visits only entities carrying `LOD`, so games opt entities in at spawn.
- `Simulate(w, dt, fn)` calls `fn` once for each entity whose level makes it due, passing the dt accumulated since that entity's last update. `Steps` and `Pending` live in the `LOD` component, so a level change carries the accumulated dt over exactly once — the entity neither freezes nor jumps — and an entity entering a faster cadence is due immediately. `dt` below the configured cadence is summed, so a system that integrates over `dt` covers the same simulated time as a full-rate one.
- `LOD` state survives `WorldSnapshot` when the game registers it with `RegisterCodec[entities.LOD](w, "lod")`, so a reloaded world continues on the same cadence instead of restarting every entity. Step counting and the accumulated dt are component data, never store order or randomness.
- A `LOD` entity's accumulated dt is in nanoseconds and serializes as one JSON number. Replays match when spawn order and viewer positions match. `BenchmarkCrowd5000FullRate` and `BenchmarkCrowd5000LOD` in `pkg/entities` compare full-rate updates with this path; the cadenced path performs fewer per-agent updates and is the difference between a few hundred and a few thousand agents on a phone-class budget.

```go
bands := []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 80, Level: 1}, {MaxDistance: 200, Level: 2}}
entities.Each2[Position, entities.LOD](world, func(e entities.Entity, p *Position, lod *entities.LOD) bool {
	d := entities.NearestViewerDistance(float32(p.X), float32(p.Y), viewers)
	if next := entities.ResolveLOD(lod.Level, d, bands, 0.1); next != lod.Level {
		lod.Previous, lod.Level = lod.Level, next
	}
	lod.LastDistance = d
	return true
})
```

## Network replication

To replicate a `World` across a server and clients without hand-writing spawn and component glue, use `github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync` (see [netplay](netplay.md#world-replication-worldsync)). Register the same `uint16` kind-to-`*entities.Prefab` map on both ends (or load `net/replication.yaml` with `netplay.ParseReplicationYAML` and `worldsync.PrefabsFromDocument`), register the components you want synced with `worldsync.Sync[T]`, spawn through `WorldReplicator.Spawn`, and poll on clients through `WorldMirror.Poll`:

- Synced components use a binary `worldsync.LayoutCodec[T]` or a matching quantized `netplay.LayoutDocument` field codec when available, falling back to codecs registered on the world via `entities.RegisterCodec[T]`.
- Components not registered with `worldsync.Sync[T]` (such as client-only visual effects or audio handles) stay local and are never overwritten by snapshots.
- Destroying an entity on the server with `WorldReplicator.Despawn` or `world.Destroy` removes it from `ServerWorld` and destroys the mirrored entity on every client.
