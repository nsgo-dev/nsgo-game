---
title: Determinism
description: Keep a game's runs the same on every machine, for replays and netplay.
group: Tools & Workflow
order: 121
---

A deterministic simulation produces the exact same state from the same starting seed and inputs on every run, across macOS, iOS, Windows, Linux, Android and the web. Determinism makes replays, seeded daily runs, save/load continuity and automated gameplay tests under `nsgotest` reliable instead of flaky.

This guide describes the rules that keep an NSGo game deterministic and how to verify them with `pkg/random`.

## 1. Advance time only with `gameloop.Loop`'s fixed `dt`

Move simulation state exclusively inside `gameloop.Loop.Update(dt)` using the fixed step `dt` (or an integer tick counter). Never read `time.Now()`, `time.Since`, or frame-to-frame display intervals inside simulation logic.

```go
loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		sim.Tick++
		sim.Step(dt) // dt is always 1/60s
	},
	Draw: func(alpha float64) {
		// Interpolate visuals only; never mutate simulation state here.
		render(sim.Prev, sim.Curr, alpha)
	},
}
```

- `Draw(alpha)` runs at the display's refresh rate and must be read-only with respect to gameplay state.
- Count cooldowns and timers in integer ticks or exact multiples of `dt` rather than wall-clock deadlines.

## 2. Use seeded `random.Stream` per purpose

Never call Go's global `math/rand` or `math/rand/v2` inside simulation code. Global generators share hidden mutable state across subsystems, and standard library helpers can change algorithms across Go releases.

Import `github.com/nsgo-dev/nsgo-game/pkg/random` instead:

```go
import "github.com/nsgo-dev/nsgo-game/pkg/random"

streams := random.NewStreams(masterSeed)
ai := streams.Stream("ai")
loot := streams.Stream("loot")
particles := streams.Stream("particles")
```

- Every `Stream` runs a self-contained SplitMix64 + Xoshiro256\*\* generator with fixed rejection sampling (`Intn`, `IntRange`, `Float64`, `Float32`, `Range`, `Range32`, `Bool`, `Chance`, `Pick`, `WeightedIndex`, `Shuffle`). The output sequence is bit-for-bit identical across Go versions, operating systems and CPU architectures (32-bit, 64-bit, ARM64, x64 and WebAssembly).
- Beyond uniform draws, `Normal(mean, stddev)` draws from a normal distribution as a fixed 12-draw Irwin-Hall sum, and `InCircle(r)`, `OnCircle()` and `InRect(x, y, w, h)` return uniformly distributed 2D points inside a circle, on the unit circle (a random direction) and inside a rectangle. They deliberately avoid `math.Sin`, `math.Cos`, `math.Log` and `math.Exp` (which round differently across architectures), so their results are bit-for-bit identical everywhere too.
- Forking by purpose (`root.Fork("loot")`, `root.Fork("level-1").Fork("spawns")`, or `streams.Stream("loot")`) derives independent child streams without advancing the parent or perturbing siblings. Adding particle effects or reordering stream creation will not change enemy AI or loot drops.
- Keep cosmetic randomness (particles, camera shake, sound pitch variation) on its own stream so visual tweaks never alter gameplay.

## 3. Never depend on Go map iteration order

Go intentionally randomizes `for k, v := range m` iteration order. Iterating a map directly in order-sensitive gameplay code—such as applying damage, resolving collisions, spawning waves or drawing from a `random.Stream`—causes runs to diverge.

- Prefer slices ordered by creation or stable entity ID for anything `Update` iterates over.
- When you must iterate a map, sort its keys first:

```go
for _, id := range slices.Sorted(maps.Keys(enemies)) {
	enemies[id].Update(dt, ai)
}
```

## 4. Keep simulation single-threaded and order-independent of goroutines

Run all simulation mutations sequentially on the engine's goroutine inside `Loop.Update`.

- Do not let multiple goroutines mutate shared game state or draw from the same `random.Stream`.
- Do not make gameplay decisions from `select` over multiple ready channels, because Go chooses among ready cases pseudo-randomly.
- If background work (such as pathfinding or procedural chunk generation) runs off-thread, deliver its result at a deterministic tick boundary and apply queued results sorted by a canonical key rather than arrival order.

### Sanctioned data-parallel ECS queries (`ParEach*` and `ParReduce*`)

When a heavy system updates each entity solely from its own components and read-only shared inputs—such as RTS crowd steering, boids, projectile integration, or animation sampling—use `entities.ParEach1`–`ParEach4` and `entities.ParReduce1`–`ParReduce4` instead of spawning goroutines by hand:

- **Fixed chunk boundaries**: chunks partition the driver store's dense slice strictly by `ParOptions.ChunkSize` (default `DefaultParChunkSize`), never by `Workers` or `runtime.GOMAXPROCS(0)`.
- **Chunk-ordered reductions**: `ParReduce*` computes one partial result per chunk and calls `combine` in ascending chunk order on every worker count (including `Workers: 1` and the automatic inline fallback on `js/wasm`), keeping floating-point sums and hash folds bit-for-bit identical across cores and platforms.
- **Strict isolation**: callbacks may write only the component pointers handed to them and must never spawn, destroy, add/remove components, mutate shared state, or draw from a shared `random.Stream`. Structural mutations panic in development builds and are refused under `-tags release`; collect actions with `ParReduce*` and enqueue them on `World.Commands()` after the parallel query returns.

```go
// Worked RTS crowd example: parallel per-unit steering + chunk-ordered energy reduction.
opt := entities.ParOptions{ChunkSize: 64} // 0 workers uses the GOMAXPROCS pool on desktop and runs inline on js/wasm
totalSpeedSq := entities.ParReduce2(world, opt,
	func(_ entities.Entity, pos *UnitPos, steer *UnitSteer, acc float64) float64 {
		// Read-only obstacle/flow lookups plus writes strictly to *pos and *steer.
		sp2 := stepUnitSteering(pos, steer, readOnlyField, dt)
		return acc + sp2
	},
	func(a, b float64) float64 { return a + b },
)
```
See [Entities: Parallel queries and ordered reductions](entities.md#parallel-queries-and-ordered-reductions).

## 5. Keep floating-point evaluation order consistent (and prevent arm64 FMA drift)

IEEE-754 floating-point addition and multiplication are not associative: `(a + b) + c` can differ in the last bit from `a + (b + c)`. On arm64, Go's compiler is also allowed by the language specification to contract `a*b + c` into a single fused multiply-add instruction (`FMADD`/`FMSUB`) with only one rounding instead of two, whereas amd64 executes separate multiply and add instructions. Over hundreds of ticks, even a 1-ULP difference between arm64 and amd64 can cross a collision or branch threshold and cascade.

- Accumulate forces, velocities and scores in a fixed, deterministic entity order.
- In custom simulation code that must match bit-for-bit across amd64 and arm64, wrap multiply-add products in an explicit conversion (`float32(a*b) + c` or `float64(a*b) + c`), which the Go specification guarantees forbids FMA contraction, and avoid standard library transcendentals (`math.Sin`, `math.Cos`, `math.Atan2`, `math.Hypot`) whose arm64 implementations emit FMA, and `math.Pow`, `math.Exp` and `math.Log`, which take different code on each architecture (`math.Exp` has its own assembly on amd64 and on arm64, `math.Log` is assembly on amd64 only) and round differently.
- `pkg/physics`, `pkg/physics3d`, and `pkg/vehicle3d` already eliminate arm64 FMA instructions across their stepped simulation paths and verify cross-architecture golden trajectory hashes in CI on both Ubuntu amd64 and macOS arm64. In `pkg/physics` that covers the rigid world, the XPBD `SoftWorld`, the character controller and tile collision; in `pkg/physics3d` it covers the rigid world, the XPBD `SoftWorld` and convex hull building. On arm64 the tests of `pkg/physics` and `pkg/physics3d` disassemble each package with `go tool objdump` and fail on any `FMADD`, `FMSUB`, `FNMADD` or `FNMSUB` outside debug drawing, and `internal/detmath`'s test does the same for `pkg/vehicle3d`. Colliders built from glTF go through `pkg/math3d`'s matrix transforms, which are not covered, so their vertices and poses can differ in the last bit between the two architectures.
- `pkg/random`, `pkg/spawn`, `pkg/loot`, `pkg/spatial`, and `pkg/spatial/index` follow the same rule: `random.Range`, `Range32` and `Normal`, `spawn.RingPosition`, loot soft-pity weights, and spatial circle, nearest, quadtree and sprite-bounds math avoid arm64 FMA and architecture-dependent transcendentals via `internal/detmath`. Their fixed-seed golden is verified on both Ubuntu amd64 and macOS arm64, and on arm64 `internal/detmath`'s tests disassemble all five packages with `go tool objdump` and fail on any `FMADD`, `FMSUB`, `FNMADD` or `FNMSUB`.
- `pkg/math2d`, `pkg/rts` and `pkg/fog` (outside their drawing code) contain no fused multiply-add either, and on arm64 the same `internal/detmath` test disassembles them. `pkg/ai`'s utility scoring and `pkg/pathfind`'s A*, HPA* and jump point search costs convert their products too. Because `math2d` methods such as `Vec2.Add` and `Rect.Center` inline into the caller, a product you pass them can still fuse with their addition: write `pos.Add(math2d.V2(float32(dx*s), float32(dy*s)))`, not `math2d.V2(dx*s, dy*s)`. The `rts2d` template does so throughout its simulation and pins a hash of a 90-second skirmish's state, which CI checks on both architectures.
- Avoid mixing `float32` and `float64` inconsistently across code paths.
- Use integer ticks or fixed-point values for exact counters, timers, grids and resource totals.

## 6. Save and restore PRNG and physics state for saves, replays, and rollback

A `Stream`'s full state (its seed and 256-bit generator words) can be snapshotted with `State()` and restored with `SetState(state)`. `State` marshals cleanly with `encoding/json`, so a saved game resumes the exact same future random sequence after reload:

```go
// Save
data, err := json.Marshal(streams.States())

// Load
var saved map[string]random.State
if err := json.Unmarshal(data, &saved); err == nil {
	streams.Restore(saved)
}
```

For a single stream, use `s.State()` and `s.SetState(state)`. Call `s.Reset()` or `streams.Reset()` to rewind to the start of a seed for replays or level restarts.

For physics worlds, `physics.World`, `physics.RigidWorld`, `physics3d.World`, and `vehicle3d.Vehicle` all provide `Save()`, `Restore(snap)`, and `Checksum()` capturing every piece of private solver state (warm-start impulse caches, sleep timers, previous poses, active contact/trigger pair sets, and joint state). Snapshots marshal cleanly to plain-text JSON and pair directly with `netplay.RollbackSession` (`netplay.SimState`):

```go
// Inside a netplay.SimState implementation:
func (s *MatchSim) Save() []byte {
	data, _ := json.Marshal(s.world.Save())
	return data
}
func (s *MatchSim) Load(b []byte) error {
	var snap physics3d.WorldSnapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		return err
	}
	return s.world.Restore(snap)
}
func (s *MatchSim) Checksum() uint64 { return s.world.Checksum() }
```

## 7. Verify determinism in tests under `nsgotest`

The `random/randomtest` package has test helpers that run a simulation several times from scratch and fail if any run diverges. They are built on `random.CompareRuns` and `random.CheckSteps`, and replace `random.AssertDeterministic` and `random.AssertDeterministicSteps`, which v0.5.0 deprecated and v0.6.0 removes, so that a game importing `random` does not link package `testing`.

Use `randomtest.AssertDeterministic` to check a full run, including a real `gameloop.Loop` driven by `nsgotest`:

```go
func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestSimulationIsDeterministic(t *testing.T) {
	randomtest.AssertDeterministic(t, 4, func() WorldSnapshot {
		streams := random.NewStreams(42)
		world := NewWorld(streams)
		loop := &gameloop.Loop{
			Rate:   60,
			Update: func(dt time.Duration) { world.Step(dt) },
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			loop.Run(cx)
			return core.View{}
		})
		app.Advance(2 * time.Second)
		return world.Snapshot()
	})
}
```

When a multi-step simulation diverges, use `random.CheckSteps` or `randomtest.AssertDeterministicSteps` to pinpoint the exact first step where two runs differ and inspect both states:

```go
func TestStepByStepDeterminism(t *testing.T) {
	randomtest.AssertDeterministicSteps(t, 300, func() func(step int) WorldSnapshot {
		world := NewWorld(random.NewStreams(42))
		dt := time.Second / 60
		return func(step int) WorldSnapshot {
			world.Step(dt)
			return world.Snapshot()
		}
	}, nil)
}
```

Run the suite with:

```sh
go tool nsgo test ./...
```

If `randomtest.AssertDeterministicSteps` fails, it reports the first divergent step index along with both states (`run A` and `run B`), letting you narrow the cause directly to the tick that introduced nondeterminism.
