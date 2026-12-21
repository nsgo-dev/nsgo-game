# Agent Note: Deterministic gameplay cue boundary

Status: implemented

## Problem

Ability and effect state needs a presentation mapping without importing rendering or audio code into deterministic gameplay and headless server builds (#1722). Rollback replay also needs one-shot cues to avoid duplicate flashes and sounds, while active cues must follow the corrected gameplay state without restarting a loop that never stopped.

## Decision

`pkg/cues` owns the strict version 1 YAML mapping from dotted tags to presentation descriptions (`particles`, `sound`, `shake`, `flash`, `animation`), published at `https://nsgo.games/schemas/cues.v1.json` (`cues.SchemaURL`), listed on the File Formats page as `cues`, and checked by `formattest` and `loaderrtest`. Validation errors are `*loaderr.Error` values naming the field. A cue must set `once`, `whileActive` or both and name at least one handler, so a misspelled or empty cue cannot silently do nothing. `pkg/cues` imports only YAML and loader helpers and is enforced as NSGo-free in `internal/repocheck/headless_deps_test.go`.

`Player` dispatches events through injected `Hooks`. `once` makes a cue react to `EventExecuted`, deduplicated by tag, target, instance and simulation step; `whileActive` makes it react to `EventAdded` and `EventRemoved`, tracked by tag and target, with `EventAdded` ignored while the cue is already active. The two event families never share bookkeeping: an earlier draft deduplicated a combined cue's `EventAdded` by its one-shot key, so a cue stopped by a rollback and re-added on the same step never restarted. `Reconcile` is called once after re-simulation with the corrected present state, stops missing cues in tag and target order (not Go map order) and starts new ones in input order, so a cue active on both sides of a rollback keeps playing. `Forget(before)` bounds the one-shot records to the rollback window.

Version 2 `ability.Def` (`cues: [cue.hit.fire]`) and version 2 `stats.Effect` (`cue: cue.status.burning`) name cue tags directly without referencing assets. `ability.Caster` keeps `ability.Event` comparable and exposes `Cues`, `CueEvents` and `ActiveCues`; `stats.EffectEvent.Cue` / `CueEvents` and `stats.Sheet.ActiveCues` include `Effect.Cue` alongside effect tags and preserve it through snapshots.

Client-side presentation execution lives in a separate subpackage, `pkg/cues/cuefx`, so headless servers (`pkg/online/gameserver`), `pkg/cues`, `pkg/ability` and `pkg/stats` never link particle, sprite or audio handler code (enforced by a `go list -deps` test in `pkg/cues/cuefx`). `cuefx.Runner` wraps `*cues.Player`, subscribes to `ability.Caster` (`WatchCaster`) and `stats.Sheet` (`WatchSheet`) while preserving existing callbacks, pools `*particles.Emitter` instances across one-shot bursts and draining `whileActive` emitters, tracks looping sound stop callbacks, computes deterministic `ShakeOffset` and `FlashState`, and reconciles all watched casters and sheets in one `Reconcile(step)` call.

`pkg/tooling/assetcheck` (`game check`) parses `cues.yaml` / `*.cues.yaml`, validates referenced `particles.file` (`.particles.yaml`, `.particles3d.yaml` and `.effect.yaml` with `emitters` or `emitters3d`) and `sound.file` (`.sound.yaml` and variant sources) paths, and checks cue tags across cues, abilities and stats against `tags.yaml`; `pkg/tooling/refs` indexes and renames `effect.cue` and `ability.cues` via `PlanRenameTag`. `examples/hitstop` hosts an end-to-end live canvas and `assetcheck` test exercising `cuefx.Runner` (keeping `template/roguelike2d` on its pinned `go.mod.tmpl` version for `GOWORK=off` template CI until a follow-up bumps the template pin).

## Alternatives considered

- Put particle, sound and subscription runner implementations directly in `pkg/cues`. This would avoid a subpackage, but it would create a circular import with `pkg/stats` and `pkg/ability` and pull `pkg/particles` and NSGo core into headless server builds.
- Add `Cues []string` directly to `ability.Event`. That would break comparability of `ability.Event` for callers and tests comparing events with `==`; deriving cue events via `Caster.CueEvents(ev, target)` keeps `ability.Event` a small comparable value.
- Make one-shot suppression wall-clock based. Simulation step and event identity are stable across replay and rollback, while wall-clock timestamps are not.
- Reconcile against the restored past state before re-simulation. It stops a loop at the rollback point and restarts it when the replay re-adds it, which doubles the start the issue's acceptance forbids.
- Put the format in `pkg/ability` as `ability.CuesDoc` (a parallel draft, #2177). Effects in `pkg/stats` also fire cues, and a cue file has its own player, so the format lives in its own package instead of growing `ability`.

## Consequences

- Headless servers and deterministic simulations link `pkg/cues` (or none of it) without pulling `pkg/cues/cuefx`, `pkg/particles` or NSGo presentation code, verified mechanically by `go list -deps`.
- Game authors map cue tags to particles, sounds, shake, flash and animation entirely in YAML with JSON Schema completion (`cues.v1.json`) and CI validation (`game check`).
- Clients using `cuefx.Runner` get emitter pooling, attach-point tracking and rollback-safe caster/sheet subscriptions out of the box, while games with custom engines can still drive `cues.Player` directly with `cues.Hooks`.
- Callers must still call `Forget` as their rollback window advances and supply a `PlaySound` callback on `cuefx.Config` to connect audio playback to their mixer.
