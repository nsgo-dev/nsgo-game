# Agent Note: Settings, first-launch prompt, captions, and effect guards across all templates

Status: implemented

## Problem

After [shmup2d](2026-12-03-shmup2d-template-settings.md) and [fighting2d](2026-12-04-fighting2d-template-settings.md) established the template settings pattern, the remaining 25 templates under `template/` still launched directly into gameplay or menus without `gameui.FirstLaunchSettings`, `gameui.SettingsMenu`, `a11y.Assist`, captions, or reduced-motion/flash/shake wiring (#1783). Each template has its own screen structure, input bindings, storage keys, portrait/landscape layout, and embedded copy under `internal/gamecli/_templates/projects/`.

## Decision

All 25 remaining templates (`starter`, `tap2d`, `league2d`, `survivors2d`, `shell2d`, `idle`, `puzzle2d`, `match3`, `merge2d`, `cards2d`, `physics2d`, `platformer2d`, `metroidvania2d`, `roguelike2d`, `rpg2d`, `farm2d`, `towerdefense2d`, `rts2d`, `rhythm`, `visualnovel`, `coop2d`, `versus2d`, `action3d`, `fps3d`, and `racing3d`) carry a per-template `settings.go` and `settings_test.go` following the established `shmup2d`/`fighting2d` contract, synced byte-for-byte into `internal/gamecli/_templates/projects/`:

- **Shared store and assist**: one `save.DefaultSettingsStore` backs `gameui.FirstLaunchSettings`, `gameui.SettingsMenu` (`AutoSave: true`), and `a11y.NewAssistFromSettings`, keeping saved settings independent of game save slots. `visualnovel` reuses its existing settings store prefix and preserves its `Custom["read"]` and `Custom["endings"]` fields; `metroidvania2d` excludes the settings key when New Game clears progress storage.
- **First-launch gate before sound or play**: `FirstLaunchSettings.View` mounts above the game before audio or simulation advances and completes in one action from keyboard, controller, or touch, enabling captions and saving completion so relaunches skip the prompt. **More options** completes the prompt and opens `SettingsMenu` directly on `SettingsTabAccessibility`. Because `NewFirstLaunchSettings` loads defaults from an empty store even when `!Store.Exists()`, every template's `OnComplete` merges `Accessibility` onto `settingsMenu.Settings()` before saving so default bindings and audio buses are preserved.
- **Reachable everywhere without breaking existing controls**: every template adds a `settings` action (`O`, controller `Back`) plus HUD/title and pause Settings buttons. Where `Back` already has an in-play role (`rts2d` deselecting units, `rhythm` leaving result/calibration screens, `versus2d` toggling the netcode panel during an unpaused fight), `Back` keeps that role in play and opens Settings from title/lobby/pause while `O` opens Settings anywhere. In `coop2d`, network ticks keep running (`stepSession(0)`) while overlays are open so relay connections stay alive.
- **Overlays as outer siblings**: `FirstLaunchSettings.View`, pause menus, and `SettingsMenu` mount as siblings of gameplay input layers in the root `core.View` rather than children of pointer/touch-capturing boards so overlay presses never leak into gameplay.
- **Captions and motion/flash/shake wiring**: meaningful events emit SFX captions through `a11y.CaptionTrack` + `a11y.CaptionsView` with distinct copy that never collides with HUD or banner text matchers; `ReduceMotion`, `ReduceFlashes`, and `ReduceShake` guard camera shake, hit/hurt flashes, tween motion, and chase-camera smoothing (`racing3d`) wherever each template uses those effects.
- **Pinned module compatibility**: every template remains compatible with the `github.com/nsgo-dev/game` version pinned in its `go.mod.tmpl` without adding new dependencies or editing `go.mod.tmpl`/`go.sum`.

## Alternatives considered

- **Extracting a shared template-settings helper package in `pkg/gameui`**: rejected for this rollout because each template pins an earlier `github.com/nsgo-dev/game` revision in `go.mod.tmpl` and is meant to be readable starter code that game authors own and adapt directly.
- **Landing one template per pull request across 25 PRs**: rejected because the pattern was already reviewed and proven in `shmup2d` and `fighting2d`; finishing the remaining 25 templates together closes #1783 atomically and keeps every template consistent for `game new` users.
- **Sharing caption strings with HUD or end-screen status text**: rejected because duplicate visible text breaks deterministic accessibility/UI queries (`nsgotest` single-match selectors) and makes captions redundant with banners instead of describing audio cues.

## Consequences

- Every template created with `game new` or `nsgo init -template` now meets the first-launch accessibility, Settings menu, persistence, captions, and visual-comfort contract out of the box, verified by `settings_test.go` in every template and `TestTemplatesMatchTemplateModules` in `internal/gamecli`.
- Existing template test helpers split into `launch*` (starts with the first-launch gate open) and `start*` (dismisses the gate so gameplay tests exercise normal play).
- `game.yaml` in the 25 updated templates gains the `settings` action (and `pause`/`confirm` where absent for controller navigation).
- Related: [shmup2d template settings](2026-12-03-shmup2d-template-settings.md), [fighting2d template settings](2026-12-04-fighting2d-template-settings.md), [First-launch accessibility settings](2026-11-28-first-launch-accessibility-settings.md), [Template accessibility refresh contract](2026-11-28-template-accessibility-refresh.md).
