# Agent Note: NSGo Launcher in its own repository

Status: implemented

## Problem

NSGo Launcher (`apps/launcher`, `pkg/launcher`, `game launcher`) is a desktop app for managing projects, engines and installed games, not part of a game engine. In this repository every game that requires the module carried its public API and formats, every release built, signed and notarized a second app, and its art needed a nested data module that takes two pull requests to change. It now lives in `github.com/nsgo-dev/nsgo-launcher`.

## Decision

- `pkg/launcher`, its nested module `launcherassets`, `apps/launcher`, the `game launcher` command, their formats, documents and release assets are gone from this repository, with no forwarding package: the package was experimental, and a forwarder would have to import the new module.
- **The dependency points one way.** nsgo-launcher requires this module and runs `game editor`, `new`, `release`, `render`, `bake` and `export` as a command line; this module must never import or require nsgo-launcher. Those commands' flags and `internal/gamecli/_templates/projects` in the module zip, which one of its tests reads, are therefore used from outside this repository.
- **The Start Screen's covers stay here.** `internal/templateart` embeds one 640x360 cover per game template, and `game editor` shows it on the template's card in place of the gallery capture the manifest declares. The covers are in the root module, re-encoded from the launcher's JPEGs (2,750,054 bytes) to WebP at quality 60 (654,990 bytes), so they fit `max_non_go_bytes` without raising it. NSGo decodes WebP on every platform the editor runs on.
- **The plugin manifest's schema stays published.** Manifests name `https://nsgo.games/schemas/launcher-plugin.v1.json`, so `docs/public/schemas/launcher-plugin.v1.json` stays as a static file. `gameschema -check` refuses schemas it does not generate, so `keptSchemas` in `tools/gameschema` lists it; the file never changes here again, and a new version of the manifest belongs to nsgo-launcher.

## Alternatives considered

- **A nested module for the covers, as `launcherassets` was** — costs the root zip nothing and keeps the original files. Rejected because the root module could only require it at a pseudo-version of a commit already on main, so the removal would need two merges, and every later cover change two more, to save about 0.65 MB.
- **Keep requiring the last `launcherassets` pseudo-version** — it still resolves from the module proxy after the directory is deleted. Rejected because the editor would depend on files no longer in the repository, and would download 12 MB for 27 images.
- **Show the templates' own gallery captures** — they are already embedded, so no art is needed. Rejected because it changes the Start Screen, where the covers are what tells the templates apart.
- **Delete the schema with the launcher** — no exception in the check. Rejected because editors would stop completing and checking manifests that already name the address.

## Consequences

- A release of this repository publishes the editor and the Cave Run samples only. Links to a launcher asset under `releases/latest/download/`, such as `install-launcher.sh`, stop resolving with the first release after the removal.
- Measured on main at 573b9b6a1, the root module zip goes from 47,960,125 bytes in 9,758 files (12,751,295 compressed non-Go bytes) to 48,177,807 bytes in 9,711 files (13,391,378 non-Go). The covers use most of the headroom the non-Go limit of 13,700,000 had left.
- A new template needs a cover in `internal/templateart/covers`; `TestStartScreenTemplatesShowTheirCovers` fails without one.
- Test (Linux) has to build the editor and game commands before its tests. The launcher's own build test had kept `internal/gamecli` from starting until those cold builds were done. On four cores with an empty build cache, gamecli's generated-editor test takes 51 s with the launcher, 3m19s without it and 51 s with the commands built first.
- The launcher's own decisions are archived here and are maintained in its repository:
  - [Launcher assets in a required data module](../../archived/architecture/2026-12-10-launcher-assets-module.md)
  - [NSGo Game Launcher desktop hub (`pkg/launcher`, `apps/launcher`, `game launcher`)](../../archived/feature/2026-12-08-game-launcher.md)
  - [Launcher community showcase downloads and installs third-party PC releases](../../archived/feature/2026-12-09-launcher-community-downloads.md)
  - [Launcher Plugin & Asset Marketplace backed by `pkg/tooling/library`](../../archived/feature/2026-12-09-launcher-marketplace.md)
  - [English variants for launcher plugin text](../../archived/feature/2026-12-09-launcher-plugin-english-text-3753.md)
  - [Launcher starts with no profile instead of a built-in person](../../archived/bug-fix/2026-12-09-launcher-neutral-profile.md)
  - [Launcher real-mode Kiln fallbacks, app scaffolding and engine labels](../../archived/bug-fix/2026-12-09-launcher-real-mode-acceptance.md)
  - [Launcher opened from Finder or the Dock finds go, git and gh](../../archived/bug-fix/2026-12-11-launcher-gui-path.md)
  - [launcher tests make a temporary home's module cache removable](../../archived/testing/2026-12-25-launcher-temp-home-module-cache-cleanup.md)
