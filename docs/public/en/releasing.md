---
title: Releasing
description: Cut a release of NSGo Game itself.
group: Contributing
order: 206
---

This checklist covers every step to cut a release `vX.Y.Z` (or prerelease `vX.Y.Z-rc.N`) of `github.com/nsgo-dev/nsgo-game`.

## 1. Review stability, package moves and NSGo upgrades

Before bumping versions, make sure the [API stability](stability.md) requirements are met for every change shipping in the release:

- **Promoted packages**: update the row in `docs/public/en/stability.md` and `docs/public/zh/stability.md`, remove the opening `is experimental:` sentence from the package's doc comment (`TestStabilityTable` enforces both), verify the package has a guide and imports only stable packages, and list the promotion in a `.github/changelog.d/` fragment.
- **Moved packages**: experimental moves have a `### Changed` bullet naming the old and new paths and an entry in `internal/repocheck/api-moves.yaml`; stable moves keep the old import path for at least one minor release as a `Deprecated:` forwarding package.
- **NSGo upgrades**: if raising the minimum NSGo version changes a stable package signature, provide deprecated aliases or wrappers where Go allows, and list every affected package and identifier under `### Changed`. Keep the minimum Go and NSGo columns in `README.md`, `docs/readme/README.*.md`, and the template `go.mod.tmpl` files aligned.

## 2. Bump release version references

From the repository root, run:

```sh
go run ./tools/changelog bump X.Y.Z
```

`bump` validates `X.Y.Z` (or `X.Y.Z-suffix`), plans every rewrite in memory before writing so a failure leaves the tree unchanged, and updates:

- `README.md` (the compatibility table row)
- `docs/readme/README.*.md` (every localized compatibility table row)
- `apps/editor/nsgo.yaml` (`version:`)
- `apps/launcher/nsgo.yaml` (`version:`)
- Every `template/**/go.mod.tmpl` and `internal/gamecli/_templates/projects/*/go.mod.tmpl` (`github.com/nsgo-dev/nsgo-game` pin, replacing any development pseudo-version with `vX.Y.Z`)

`docs/public/en/index.md` and `docs/public/zh/index.md` track `main` without a release number, so `bump` does not edit them.

Review `git diff` after running `bump`, and update template `go.sum` files if the module pins changed.

## 3. Fold changelog fragments and verify

1. Ensure every user-visible change has a valid fragment under `.github/changelog.d/`:

   ```sh
   go run ./tools/changelog check
   ```

2. Fold all fragments into `CHANGELOG.md` and cut the release section:

   ```sh
   go run ./tools/changelog release X.Y.Z
   ```

   (`go run ./tools/changelog collect` folds fragments into `## Unreleased` without cutting a release.)

3. Review the new section in `CHANGELOG.md` (confirming `### Changed`, `### Deprecated`, `### Removed`, moved experimental paths, and any stable identifiers affected by an NSGo upgrade).
4. Verify that the release is complete (`.github/changelog.d/` has no leftover fragments, `## Unreleased` is empty, and `X.Y.Z` has a non-empty section):

   ```sh
   go run ./tools/changelog verify-release X.Y.Z
   ```

## 4. Run local checks and tests

From the repository root:

```sh
gofmt -l .
go tool nsgo check -target macos,windows,linux,android,web
go tool nsgo test ./...
```

On macOS with Xcode, also run `go tool nsgo check -target ios,ios_simulator`.

## 5. Merge and push the release tag

Open and merge the release pull request to `main`, confirm no new fragments merged into `.github/changelog.d/` after the release PR, then tag and push `vX.Y.Z`:

```sh
git tag vX.Y.Z
git push origin vX.Y.Z
```

Pushing a `v*` tag triggers `.github/workflows/release.yml`, which automatically:

1. Runs `go run ./tools/changelog check` and `verify-release`, extracts GitHub release notes with `tools/changelog notes` (staying under GitHub's body limit), and appends an `apidiffcheck` report against the previous tag.
2. Runs the full `go tool nsgo test ./...` matrix (Linux, macOS, Windows) and `go tool nsgo check` across all targets (including iOS).
3. Verifies every template `go.mod.tmpl` pins a published semver version (no pseudo-versions) resolvable through `proxy.golang.org` and `sum.golang.org`.
4. Builds, signs, notarizes (macOS), and privacy-scans (`internal/pkgscan`) the NSGo Game Editor installers, their signed update manifest (`nsgo-update.yaml`), and the legacy appcasts that editors built with NSGo v0.6 update through.
5. Publishes the GitHub Release and runs post-publish `game new` smoke tests for every template against the public Go module proxy.
