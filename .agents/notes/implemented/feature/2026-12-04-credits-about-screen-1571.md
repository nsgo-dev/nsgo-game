# Agent Note: Credits and About views

Status: implemented

## Problem

Games could parse and ship credits metadata, but gameui had no reusable Credits or About view. Projects had to build ad hoc attribution screens and could not expose the version, build, or bundled third-party notices through the settings flow.

## Decision

Build Credits and About as ordinary gameui widget trees. A CreditsScreen owns a Scroll body so long license notices remain navigable, and AboutPanel exposes a Credits button and a Back action. SettingsMenu receives an optional About callback and keeps its existing five tabs and footer behavior when it is absent.

## Alternatives considered

A new modal or layer manager would duplicate `gameui.Layers` and make template integration harder. Automatic filesystem reads were rejected because release resources are platform-specific and the build already exposes the notices through `core.ThirdPartyNotices()`.

## Consequences

Projects can wire these views into title and pause menus without adopting a second rendering or input system. Both views fall back to `core.App()` for an empty title, version or build, and accept `core.ThirdPartyNotices()` as plain text so development builds can show an explicit placeholder.

The views size themselves to the bounds they are laid out in and wrap every line, because notice lines (module paths, URLs, license sentences) reach 80 columns and a fixed 560px column clipped them and overflowed phone screens. Notices are one wrapping label per source line inside a `Scroll`; the scroll is the only focusable in its subtree, so NavUp and NavDown page through it with the existing `Scroll.stepFocus` and NavDown at the end reaches Back. Both views set `SpatialNavigator.OnBack`, so gamepad B and Escape routed through `HandleAction(NavBack)` run `OnBack` like the Back button.

The SettingsMenu About button is part of the footer ring that `wireNav` builds, between Reset and Back, so D-pad and stick navigation reach it. Its label is `SettingsText.About`, refreshed by `SetText` with the rest of the footer, instead of a separate config string. The views' own strings live in `CreditsText`; they have no `SetText` because they hold no state worth keeping across a locale change, so a host rebuilds them.

The OS row is shown only when the host passes `AboutPanelConfig.OS`: the panel has no `core.Env` to read `OSVersion()` from, and defaulting it to `runtime.GOOS` repeated the platform row.

Follow-up completion for #1571 adds the remaining pieces on top of these primitives:
- `CreditEntry` gains optional `source` and `notice` fields (`credits.v1.json` updated), and `CreditsScreen` groups assets by license (sorted lexicographically, with unlicensed entries placed last under `Other`), parses NSGo's `<module>\n---` headings in `core.ThirdPartyNotices()`, and paginates long notices (`NoticesPageLines`, default 100) so only one page of labels is laid out at a time.
- `AboutPanel` adds a support `Copy` button (`OnCopy` / `SupportSummary`), `SettingsMenu` gains an optional `SettingsTabAbout` tab (`SettingsMenuConfig.About`), and `CreditsOverlay` mounts the About and Credits flow as a native NSGo modal over any template's root `core.View` (reading `cx.Env().OS()`, `cx.Env().OSVersion()`, `cx.SetClipboard`, and optional bundled `asset:credits.yaml` via `cx.ReadAsset`).
- `project.Export.Credits` adds `"resources"` (default) and `"beside"` (`game.v2.json` updated). Unless `export.credits: beside` is set, `game assets` and `game release` (prior to `nsgo build`) write `resources/credits.yaml` via `credits.WriteResourcesYAML` while preserving any authored `team` section and keeping `CREDITS.md` beside release packages; `credits.Assets` skips `resources/credits.yaml` itself so manifest scans over `resources/` never demand a sidecar for the generated credits file.
- All 27 templates under `template/` (and their synced mirrors under `internal/gamecli/_templates/projects/`) wire `CreditsOverlay` from their title, pause, or HUD menus (`fighting2d` and `shmup2d` also enable `SettingsMenuConfig.About`), each covered by `credits_test.go`.
