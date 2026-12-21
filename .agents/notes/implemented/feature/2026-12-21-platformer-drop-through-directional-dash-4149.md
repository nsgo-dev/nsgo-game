# Agent Note: Drop-through and directional dash inputs on platformer.Controller

Status: implemented

## Problem

`platformer.Input` had only a horizontal axis, so two common moves had no input (#4149). Dropping through a one-way platform needed `Body.OneWayDrop`, which the controller never set, so every game, and Kiln's `jumpcheck` reachability prover, set and cleared it by hand at the right step. The dash always went toward `facing` and set only `VX`, so an up, down or diagonal dash could not be expressed. This extends the horizontal dash from [air jumps and dash](2026-12-06-platformer-air-jumps-and-dash-3356.md).

## Decision

- **Vertical axis**: `Input.MoveY` is in [-1, 1], positive down like physics Y, clamped and NaN-safe like `Move`. "Down held" and the eight-way dash both use one quantization, `octant`: an axis counts when it exceeds `tan(22.5°)` times the other, so down-left and down-right count as down and `(1, 0.3)` does not.
- **Drop trigger**: `Config.DropThrough` (`drop_through`) is `DropDownJump` (zero value, written by omission), `DropDown` (`down`) or `DropNone` (`none`). `DropDownJump` replaces the ground jump when the jump buffer is open while down is held; `DropDown` drops on any grounded step with down held unless the buffer is open, so a jump press still wins.
- **One-way detection by trial move with rollback**: on a drop request the controller copies `*Body` and the `CharacterBody` `Grounded`, `GroundNormal` and `Riding` fields, sets `OneWayDrop`, applies the normal no-jump vertical step (gravity, fall cap) and moves. If the body is still grounded, the ground was not one-way: it restores the copies and runs the ordinary step, so down + jump on solid ground jumps on the same step, bit-for-bit as a plain jump. Moves mutate only the moving body and its `CharacterBody` (no world state, no events), which is what makes the rollback exact.
- **Drop lifetime**: the drop keeps `OneWayDrop` set until the body's bottom is one body height below where it stood (`dropUntil`), or the body is grounded, or `VY <= 0` at the start of a step (an air jump, a spring, a horizontal dash). One body height clears the platform it left whatever its thickness, and any one-way platform below that the body could stand on must be at least that far down, so a stack of platforms is passed one at a time. The controller clears `OneWayDrop` only for drops it started; `Reset` clears it too.
- **Directional dash**: `Config.DashDirections` (`dash_directions`) is `DashHorizontal` (zero value), `DashFour` (dominant axis, horizontal on a tie) or `DashEight` (`octant`); a neutral input falls back to `facing`. Internal state is `dashX, dashY` in {-1, 0, 1}; a diagonal moves at `DashSpeed * 1/sqrt(2)` per axis so the speed is `DashSpeed` overall. Besides the wall stop, a dash with `dashY < 0` ends on `OnCeiling` and with `dashY > 0` on `Grounded`. The exit clamp keeps its horizontal rule and adds that upward speed is cut to `JumpSpeed` (or zeroed when `JumpSpeed` is 0 and the dash velocity is untouched); downward speed is left to `MaxFallSpeed`.
- **Result and snapshot**: `StepResult.DashDir` is the unit direction as `core.Point` (it was an int); `StepResult.DropStarted` and `Dropping` report drops. `ControllerSnapshot` keeps `DashDir` as the horizontal component and adds `DashDirY`, `Dropping` and `DropUntilY`, all `omitempty`, so default-config snapshots and configs encode byte-for-byte as before.

## Alternatives considered

### Detect one-way support from the previous move's contacts

Scanning `MoveResult.Contacts`, `Collisions` and `CharacterBody.Riding` for one-way supports avoids a second move. But ground found through `checkFloorRest`, slope snapping and platform catches records no contact on some `CharacterBody` paths, so the drop would silently fail on some geometry. The trial move asks the physics package itself, on every path it supports.

### Always drop optimistically and jump a step late on solid ground

Starting the drop without rollback and leaving the jump buffer open would jump one step late whenever down is held on solid ground, changing trajectories that `jumpcheck` and replays rely on.

### A physics probe API such as `CharacterBody.TestMove`

A dedicated probe in `pkg/physics` would be cleaner to call but has to mirror the tile, slope, platform and world paths of `moveInto`; the rollback reuses them unchanged.

### `DashDir` as an int pair or a new field beside the int

Keeping `DashDir int` and adding `DashDirY` to `StepResult` would avoid an API change, but #4149 asks for a vector and no caller outside the package read the field.

## Consequences

Games, scene behaviors and Kiln drive drops and directional dashes from `Input` alone, deterministically and with `Snapshot`/`Restore`. A drop request on solid ground costs a second `Move` that step (every grounded step while down is held under `drop_through: down`). A drop off a one-way platform that is itself descending faster than the body falls can land on it again once the drop ends. Unset `dash_directions` and `drop_through`, with `MoveY` left at 0, behave exactly as before. Verification: `pkg/platformer` tests cover drops through one-way tiles, bodies and moving platforms, stopping at the next platform down, same-step jumps on solid tiles and solid moving platforms compared against a plain jump, every trigger mode, drop end on rising and `Reset`, four- and eight-way directions and fallbacks, vertical exit clamps and surface stops, YAML/JSON snapshot round-trips mid-drop and mid-diagonal-dash, and snapshot validation.
