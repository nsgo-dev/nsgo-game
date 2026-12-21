# Agent Note: Air jumps and horizontal dash in pkg/platformer

Status: implemented

## Problem

`platformer.Controller` covered ground jumps, coyote time, jump buffering, variable jump height, wall slides and wall jumps, but had no air jumps or dash (#3356). [metroidvania2d](2026-12-05-metroidvania2d-template-3356.md) therefore had to wrap `platformer.Controller` in a local `mover.go` because templates build in CI against their pinned `go.mod.tmpl` version with `GOWORK=off`.

## Decision

`pkg/platformer` adds optional air jumps and a horizontal dash directly to `Config`, `Input`, `JumpKind`, `StepResult`, `Controller` and `ControllerSnapshot`:

- **Zero-by-default config fields**: `AirJumps` (`air_jumps`), `AirJumpSpeed` (`air_jump_speed`), `DashSpeed` (`dash_speed`), `DashTime` (`dash_time`) and `DashCooldown` (`dash_cooldown`) are all `omitempty` in `Config` so `DefaultConfig()` and existing `.platformer.yaml` files encode byte-for-byte unchanged and keep identical step behavior when left unset. `AirJumpSpeed == 0` falls back to `JumpSpeed`; dashing requires both `DashSpeed > 0` and `DashTime > 0`.
- **Air jump priority and buffering**: ground jumps (`JumpGround`, including coyote time) and wall jumps (`JumpWall`) win over air jumps (`JumpAir`) without consuming `airJumpsLeft`. `JumpAir` requires a fresh `in.JumpPressed` rather than an open jump buffer so a buffered landing press never misfires as an air jump when grazing a wall with wall jumps off. `JumpAir` sets `jumping = true`, sharing variable jump height (`JumpCut`) and external-`VY` detection.
- **Dash and timing windows**: `dash` and `dashCooldown` use the same `window` step-time counter (with 1ns per-step slack for 60 Hz truncation) as coyote, buffer, wall and lock timers. Starting a dash sets `VY = 0` and `VX = dashDir * DashSpeed`, clears jump/coyote/wall/lock state, ignores jump presses while dashing, stops early on wall collision, and clamps `VX` to `RunSpeed` (or `0` when `RunSpeed == 0`) when the dash expires naturally. Both `airJumpsLeft` and the single air dash reset on landing and on wall contact. [Drop-through and directional dash](2026-12-21-platformer-drop-through-directional-dash-4149.md) generalizes the direction to four or eight ways and makes `StepResult.DashDir` a unit vector.
- **Dynamic updates and snapshots**: `SetConfig` adds newly unlocked `AirJumps` to `airJumpsLeft` without refilling spent jumps on unrelated edits, clamps on reduction, and clamps exit `VX` if it cancels an active dash. `ControllerSnapshot` records `Facing`, `AirJumpsLeft`, `AirDashed`, `Dash`, `DashCooldown` and `DashDir` (`omitempty`), validates them atomically on `Restore` (refusing `AirJumpsLeft > c.cfg.AirJumps` and active dashes when dashing is disabled), and normalizes omitted `Facing: 0` from older v1 snapshots to `1`.

## Alternatives considered

### Dropping `mover.go` from `template/metroidvania2d` in the same pull request

CI runs `GOWORK=off go tool nsgo test ./...` on every template rendered against the `github.com/nsgo-dev/game` version pinned in `go.mod.tmpl`. A template cannot pin a commit that is not yet on `main`, so `pkg/platformer` lands first and the follow-up bumps `template/metroidvania2d`'s pin and deletes `mover.go`.

### Separate wrapper type instead of extending `platformer.Controller`

A wrapper cannot share `Controller`'s jump-cut state, jump-buffer clearing or `ControllerSnapshot` without either resetting the controller (dropping wall-jump windows) or duplicating state across two snapshot structs.

## Consequences

Any game or scene using `pkg/platformer` can enable air jumps and dashes purely through `Config` and `SetConfig` with deterministic `ControllerSnapshot` round-trips and zero allocations in `Step`/`StepWorld`, while existing configs that omit the new fields behave bit-for-bit as before. `template/metroidvania2d` keeps `mover.go` until its `go.mod.tmpl` pin moves past this commit. Verification: `pkg/platformer` tests cover YAML round-trip and validation, air-jump counts and speed fallback, reset on landing and wall contact, dash duration/distance/wall-stop/cooldown/air-dash rules, unset-config equivalence, and YAML/JSON `ControllerSnapshot` round-trip and validation.
