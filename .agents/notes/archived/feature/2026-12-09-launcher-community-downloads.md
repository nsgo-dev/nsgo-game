# Agent Note: Launcher community showcase downloads and installs third-party PC releases

Status: implemented
Archived: 2026-12-27

## Problem

The launcher's Community view lists apps and games from the awesome-nsgo catalog, which anyone can contribute to. Players expect to try a listed game without cloning and building it, so the launcher needs to fetch a prebuilt desktop release and put it in the Game Library. Everything on that path is third-party input: the catalog JSON (including each project's `slug`), the GitHub Release metadata, and the release asset itself. The launcher must not let any of it write or delete outside the games directory, and must not record something it cannot run as an installed game.

## Decision

`Launcher.DownloadCommunityProject` resolves a release through `Hooks.FetchCommunityRelease` and installs it through `Hooks.DownloadCommunityProject`; the desktop implementations live in `pkg/launcher/community_desktop.go` behind `//go:build !js && !wasm`.

- **Release resolution**: `fetchGitHubRelease` reads `/releases/latest` and falls back to the newest of `/releases?per_page=15` that has an asset for the host, because tag-only and mobile-only latest releases are common. `selectPCReleaseAsset` scores assets by OS, architecture (Rosetta x64 is a low-priority fallback on Apple silicon) and container (`.dmg` > `.zip` > `.tar.gz` on macOS, `.AppImage` first on Linux, `.zip` then a portable `.exe` on Windows). Installer packages (`.msi`, setup or installer `.exe`) are never selected, and `installDownloadedPCArtifact` refuses them as well as `.pkg`, `.deb`, `.rpm`, `.7z` and `.rar`: the launcher records the downloaded file as the game, so an installer would either not start or reinstall itself on every Play.
- **Slug as a path component**: `validCommunitySlug` admits only lowercase letters, digits, `.`, `_` and `-`, starting with a letter or digit. `parseAwesomeAppJSON` and `readCommunityCache` drop other slugs, and every filesystem user (`downloadCommunityProjectDesktop`, `installDownloadedPCArtifact`, `writeInstalledLibraryManifest`, `CloneCommunityProject`) checks it again, since `installExtractedArchive` removes `gamesDir/<slug>` before extracting.
- **Download integrity**: the body is read through a `maxCommunityDownloadBytes + 1` limit (2 GiB) so an oversized asset fails instead of being cut at the cap. A body whose length differs from `Content-Length`, or from the release's asset size when the server sends none, is refused. When the release publishes `<asset>.sha256` (recorded as `CommunityReleaseAsset.SHA256URL`), the file's SHA-256 must match it. A failed download removes its `.part` file.
- **Extraction**: `.zip` and `.tar.gz` are extracted through an `os.Root` opened on the destination, so no write follows a symlink out of the tree even when a chain of archive links makes a lexically contained path land elsewhere. Relative symlinks whose target stays inside the tree are kept (zip symlink entries included), because macOS `.app` frameworks depend on them; absolute or escaping links are skipped. `.dmg` images are mounted read-only with `hdiutil` and the first `.app` is copied out.
- **Library record**: each install writes `<gamesDir>/.nsgo-library/<slug>.yaml` (`launcher#library-install` in `docs/{en,zh}/formats.md`, `version: 1`, unknown fields refused, checked by `formattest`). `DiscoverLocalGames` reads these records, skips any that fail to load or whose `path` is gone, and the description is stored in the UI language at install time. Rescanning the library after an install keeps the `running` state of games whose process is still alive.
- **Caches**: the catalog is cached as JSON at `os.UserCacheDir()/nsgo-launcher/awesome-nsgo-cache.json` and served when the network is unavailable; the cached copy goes through the same slug filter as a fresh fetch.

## Trust model

The launcher neither signs nor reviews community binaries. The `.sha256` sidecar comes from the same release as the asset, so it detects corruption and truncation, not a malicious publisher. What the launcher does guarantee is containment: catalog and archive contents never write or delete outside `gamesDir`, and nothing runs until the player presses Play.

## Alternatives considered

1. **Run the platform installer (`.msi`, setup `.exe`, `.pkg`) instead of refusing it.** Strongest argument: many Windows projects ship only an installer. Rejected because the launcher cannot learn where an installer put the game, so the library entry would point at the installer; such projects stay available through Clone & Import.
2. **Extract with lexical path checks only (the first implementation).** Strongest argument: no dependency on `os.Root`. Rejected because a sequence of symlink entries (`a -> .`, then `a/a/a/b -> ../../../.ssh`, then `b/authorized_keys`) passes every string check and writes outside the tree; `os.Root` enforces containment at each open.
3. **Shell out to `ditto -x -k` or `unzip` for `.zip` on macOS.** Strongest argument: native symlink and extended-attribute handling. Rejected because it would need a separate containment check per tool and platform, while `archive/zip` plus `os.Root` behaves the same on every OS.

## Consequences

- A hostile catalog entry or release archive can at worst fail its own install; it cannot remove `gamesDir`'s parent, write through symlinks, or overwrite other installed games' records.
- Windows projects that publish only installers show no direct download, which is stricter than before but never leaves a broken library entry.
- A release without a `.sha256` sidecar is installed after the length check only.
- The Game Library gains an on-disk format whose schema is now a compatibility surface; changing it means a new `version`.
- Related: [launcher marketplace](./2026-12-09-launcher-marketplace.md) covers the separate, signed `pkg/tooling/library` install path.
