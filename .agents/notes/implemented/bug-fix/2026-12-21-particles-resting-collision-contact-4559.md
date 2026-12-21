# Agent Note: Track per-particle contact entry for 2D and 3D particle collisions

Status: implemented

## Problem

When a particle comes to rest on a collider under gravity in either 2D `Emitter` (`CollideStop`, or `CollideBounce` with low/zero restitution) or 3D `Emitter3D` (`Collider3D` with low/zero `Bounce`), gravity pushes it back into the collider on every subsequent fixed step. Both `Collider.ResolveParticle` and `Collider3D.resolve` still return a hit to keep the particle on the surface, which caused `Emitter.update` and `Emitter3D.stepWithBudget` to fire `ParticleEventCollision`, `TriggerOnCollision`, and `SubEmitterAtCollision` on every resting frame (#4559). Resting particles flooded `EffectPlayer.OnEvent` callbacks, burned sub-emitter particle budgets, and made collision effects frame-rate dependent.

## Decision

Keep collision position and velocity resolution unchanged so resting particles stay on the collider surface, and gate non-kill collision notifications on a per-particle `inContact` contact-entry flag in both simulators:

- **2D `Emitter` (`pkg/particles/particles.go`)**: `Particle` carries an unexported `inContact bool` field (zero-initialized on spawn and preserved by in-place compaction). When `collideActive` is true and `ResolveParticle` reports a hit, `Emitter.update` records `wasInContact := p.inContact`, sets `p.inContact = true`, and emits `ParticleEventCollision` / `TriggerOnCollision` only when `!wasInContact || e.Collision.Mode == CollideKill`. On any step with no hit (or when collision checking is inactive), `p.inContact` is cleared to `false`. Non-positive `dt` returns early and never clears `inContact`.
- **3D `Emitter3D` (`pkg/particles/emitter3d.go`)**: `Emitter3D` stores an optional SoA `inContact []bool` slice allocated lazily only when `Colliders` are present (via `ensureCap`, `ensureInContact`, and `ReloadConfig`), adding zero memory or CPU cost to non-colliding 3D emitters. On a non-kill hit, `stepWithBudget` reads `wasInContact := inContact[i]`, sets `inContact[i] = true`, and triggers `SubEmitterAtCollision` only when `!wasInContact`. On a miss (or any step without colliders), `inContact` is cleared. `swapRemoveAt` copies `inContact[last]` into slot `i` and clears slot `last`; `emitBatchWithBudget`, `Clear`, and `ReloadConfig` truncation clear recycled or dropped slots. `Kill: true` colliders continue firing `SubEmitterAtCollision` and `SubEmitterAtEnd` once before `swapRemoveAt`.

## Alternatives considered

- **Suppress events using a normal-velocity threshold (`vn < -eps`)**: Tempting because it requires no per-particle state. Rejected because `CollideStop` zeroes velocity on contact while gravity adds `g * dt` each step, so any fixed threshold either drops legitimate slow landings or still re-fires under strong gravity / larger `dt`, making behavior frame-rate dependent.
- **Change `Collider.ResolveParticle` / `Collider3D.resolve` to stop reporting hits at rest**: Rejected because the collider contract must keep returning resolved surface positions on every step to prevent gravity from sinking resting particles through thin colliders.
- **Unconditionally allocate `Emitter3D.inContact` alongside every SoA array**: Simpler code without lazy growth checks, but wastes capacity-sized memory and cache bandwidth on large non-colliding 3D effects (such as 200k-particle emitters). Matching the existing lazy-slice pattern of `particleTrails` and `anchorPos` keeps zero steady-state allocations for colliding emitters and zero overhead for non-colliding ones.

## Consequences

- **Benefits**: Resting particles in 2D and 3D report exactly one collision and trigger collision sub-emitters once per landing regardless of frame rate; bouncing particles still report once per bounce until settled; particles lifted off a collider (e.g. by attractors) and landing again report a fresh collision; resolved surface positions, kill paths, determinism, and zero-allocation steady-state updates are unchanged.
- **Costs**: `Emitter3D` maintains one additional optional SoA slice (`inContact []bool`) that must stay synchronized across `ensureCap`, `swapRemoveAt`, `emitBatchWithBudget`, `Clear`, and `ReloadConfig`. `Particle` adds one unexported `bool` field (fits in existing struct tail padding alongside `hasAnchor`).
- **Audit**: Checked active particle notes (`2026-11-28-particle-effect-files.md`, `2026-11-28-particles-subemitter-local-space-anchor.md`, `2026-12-02-particles3d-features.md`, `2026-12-21-particles-format-strictness-diagnostics-4569.md`); none conflict with or duplicate this contract.
