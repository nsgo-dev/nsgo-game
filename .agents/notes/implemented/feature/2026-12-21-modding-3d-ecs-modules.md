# Agent Note: Opt-in standard 3D/ECS mod modules and dynamic ECS codec queries

Status: implemented

## Problem

`pkg/modding` exposes a sandboxed TSX/JS `"game"` module whose built-in surface is strictly 2D and minimal (`game.spawn(prefab, x, y, props)`), while host-registered modules ([host-registered TSX modules](2026-11-27-modding-host-modules.md)) left every 3D or ECS game to hand-roll hundreds of lines of JS-to-Go bridge code, input validation, and TypeScript declarations for `entities`, `scene3d`, `physics3d`, `anim3d`, `render3d.CustomMaterial`, and `ai.Blackboard`. Meanwhile, `pkg/entities` supported string-keyed codec reads and edits (`EncodeComponent`, `DecodeComponent`, `PatchComponent`, `RemoveComponent`) but only compile-time generic `Each1`..`Each6` queries, with no dynamic query by registered codec name.

## Decision

`pkg/entities` adds zero-reflection dynamic codec queries (`World.QueryCodec`), and a new opt-in subpackage `pkg/modding/modstd` provides capability-gated standard `modding.ModModule` binders and matching `modding.HostCapability` definitions for `game/ecs`, `game/scene3d`, `game/physics3d`, `game/anim3d`, `game/material`, and `game/ai`.

### Dynamic ECS codec queries (`pkg/entities`)

- `anyStore` exposes `denseEntities() []Entity` and `hasEntity(Entity) bool` on typed sparse sets (`*Store[T]`) without importing `reflect`.
- `World.QueryCodec(with []string, without []string) ([]Entity, error)` validates every codec name in both `with` and `without` up front (returning `ErrUnknownCodec` even when the world is empty or a required store is empty), deduplicates names by `typeKey`, returns `nil, nil` on overlapping `with`/`without`, skips non-alive entries (such as entities in `slotDestroying` during cascade-destroy hooks), drives from the smallest required sparse set in dense order (first on ties, matching `Each2`..`Each6`), and falls back to ascending slot-index order when `with` is empty.

### Package isolation and registration (`pkg/modding/modstd`)

- The 6 standard binders live in `pkg/modding/modstd` rather than directly in `pkg/modding`, keeping `pkg/modding` free of direct `entities`, `scene3d`, `physics3d`, `anim3d`, `render3d`, and `ai` dependencies and preserving the existing 2D `"game"` module and `GameAPIDTS` unchanged.
- `modstd`'s `init()` pre-registers all 6 module signatures via `modding.RegisterModule` so multi-session hosts and test binaries can bind per-manager closures after TSX runtimes have started, while hosts still opt in explicitly through `AttachOptions`, `AttachSurface`, or the individual module constructors (`ECS`, `Scene3D`, `Physics3D`, `Anim3D`, `Material`, `AI`).
- `modding.WriteModAPIDTS` and `modding.WriteSDK` emit `<module>.d.ts` only for the standard modules attached to `ManagerOptions.Modules` / `Surface.HostModules`, using plain Go data structs with `tsx.Required` annotations and variadic trailing optional parameters (enforcing `len <= 1` at runtime) so `tsx.Declarations()` produces valid, strict TypeScript declarations alongside unchanged `game.d.ts`. The AI blackboard removal export is named `remove` (never the JS/TS reserved keyword `delete`).

### JS-to-Go contract and boundary validation

- Every exported module function checks `modding.Caller(cx)` and `api.RequireHost(cap, module+"."+fn)` before parsing arguments or mutating state, returning `*modding.PermissionError` (wrapping `modding.ErrPermission` and `core.CodeAccessDenied`) on denied calls.
- ECS entity handles cross JS as lossless `"entity:<index>:<generation>"` strings (`FormatEntity`/`ParseEntity`, matching `pkg/mcp`) because 64-bit generational handles lose precision in IEEE-754 float64 once generation reaches `2^21`. `game/ai`'s `setEntity` accepts both `"entity:<index>:<generation>"` and base-10 `uint64` strings.
- Scene nodes cross JS as `"node:<id>"` (`FormatNodeID`/`ParseNodeID`) or node names; `setWorldTransform` decomposes `parent.WorldMatrix().Inverse().Mul(desiredWorld.ToMat4())` so rotated/scaled hierarchies stay exact and singular/sheared transforms fail cleanly.
- All numeric arguments (`Vec2`, `Vec3`, `Vec4`, `ColorRGBA`, `Quat`, `EulerAngles`, radii, viewports, `dt`, masks, body IDs, ints) reject `NaN`, `Inf`, float32 overflow, zero-length directions/quaternions, fractional ints/masks, non-positive `dt`, and static/kinematic bodies on impulse/force calls. Vector/quaternion normalization, camera `lookAt`, matrix inversion/decomposition in `setWorldTransform`, and physics ray segment lengths compute in `float64` and check finite outputs before mutating host state; physics impulse/force calls repeat `physics3d.Body`'s float32 impulse arithmetic (locked linear axes masked, torque `r × impulse` through `WorldInvInertiaTensor`, both with its FMA-free `Vec3`/`SymMat3` operations) and refuse the whole call if the velocity change, the resulting velocity or angular velocity, or the torque overflows, because `Body.ApplyImpulse`/`ApplyAngularImpulse`/`ApplyImpulseAtPoint` silently skip any non-finite part and leave nothing for a post-call check to see. Arbitrary JS payloads (`ecs.set`/`patch`, `scene3d.spawn3d` props, `material.setParams`) pass through `sanitizeJSValue` enforcing nesting depth (`16`), pre-allocation node count (`1024`), string length (`64 KiB`), JSON byte size (`256 KiB`), finite numbers, and deep copying.

## Alternatives considered

- **Placing all 6 binders directly in `pkg/modding`**: Avoids a new subpackage import path. Rejected because it forces every 2D game and editor script-plugin host importing `pkg/modding` to link `pkg/render3d`, `pkg/anim3d`, `pkg/scene3d`, `pkg/physics3d`, `pkg/entities`, and `pkg/ai`, violating package independence and risking future import cycles.
- **Splitting into six separate subpackages (`pkg/modding/modecs`, `pkg/modding/modscene3d`, …)**: Gives maximal link granularity for a 2D game that only wants `game/ecs`. Rejected for now because `pkg/modding` already transitively links most engine packages via `nsgo-tsx`/`pkg/project`, and a single `pkg/modding/modstd` subpackage mirrors `pkg/mcp/mcp3d` while letting hosts opt into any subset via `Bindings` and `AttachOptions`/`AttachSurface`.
- **Passing `entities.Entity` as a JS `number`**: Simpler at call sites. Rejected because JS numbers have only 53 bits of exact integer precision while `entities.Entity` packs a 32-bit generation in the upper 32 bits, silently corrupting handles at higher generations.

## Consequences

- **Benefits**: 3D and ECS games get reusable, capability-gated TSX mod modules with strict input validation, multi-manager isolation, and generated `.d.ts` files out of the box; `entities.World.QueryCodec` enables dynamic codec queries with zero reflection; and 2D `game.spawn` remains completely backward compatible.
- **Costs and limits**: Importing `pkg/modding/modstd` pulls `render3d` and `anim3d` even when a host attaches only `ECS` or `AI`; `material.setParams` intentionally refuses `ParamTexture` updates from JS because mods cannot supply `*render3d.GPUTexture` handles; and `physics3d`'s `applyForce`/`applyForceAtPoint` convert force over an explicit `dt` into an impulse (`F * dt`) because `physics3d.Body` is impulse-based without a persistent force accumulator.
