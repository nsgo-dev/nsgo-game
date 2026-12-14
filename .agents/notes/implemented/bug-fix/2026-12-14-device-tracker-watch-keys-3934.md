# Agent Note: Window-level keyboard watching on DeviceTracker

Status: implemented

## Problem

`DeviceTracker.Attach` wired `OnKey` only into a view's `OnKeyDown`, which fires only while that view holds keyboard focus. When no view is focused or a non-focusable game view is attached, pressing a key after controller input left `DeviceTracker` on the gamepad device until the player clicked or touched the window.

## Decision

Add `func (t *DeviceTracker) WatchKeys(cx *core.Scope) (stop func())` in `pkg/input/prompts.go`, matching `Actions.WatchKeys` and `Players.WatchKeys`. It runs a `cx.Effect` that tracks `core.KeysDown(cx)` and `core.KeyCodesDown(cx)`, snapshots any already-held keys on its initial run, and calls `SetDevice(DeviceKeyboard)` inside `cx.Untrack` only when a new logical key or physical key code appears. Keys typed into text inputs or composed by an input method never appear in `KeysDown` or `KeyCodesDown`, and held-key auto-repeats or releases produce no new keys. A generation-guarded cleanup detaches on `stop()`, scope disposal, or a subsequent `WatchKeys` call.

## Alternatives considered

- **Pass an optional `*DeviceTracker` to `Actions.WatchKeys`**: keeps watching in one place when a game uses `Actions`, but breaks the existing stable `Actions.WatchKeys(cx)` signature or requires an asymmetric variadic parameter, and does not cover games or HUDs that use `DeviceTracker` with `Players` or without `Actions`.

## Consequences

- **Benefits**: games with unfocused or non-focusable views switch prompts back to `DeviceKeyboard` on the first new key press with a single `OnChange` and signal update, and existing `Attach` callers remain backwards-compatible.
- **Costs**: callers that want window-wide keyboard tracking opt in with one `tracker.WatchKeys(cx)` call alongside `Attach`.
