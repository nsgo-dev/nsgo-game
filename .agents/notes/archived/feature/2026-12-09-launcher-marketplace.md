# Agent Note: Launcher Plugin & Asset Marketplace backed by `pkg/tooling/library`

Status: implemented
Archived: 2026-12-27

## Problem

The initial launcher ([2026-12-08-game-launcher.md](./2026-12-08-game-launcher.md)) exposed a "Catalog" tab containing four hardcoded built-in launcher extensions, disconnected from `nsgo-dev/game`'s real `pkg/tooling/library` (`library.v1`/`library.v2` YAML indexes, SHA-256 digest checks, Ed25519 publisher certificates and revocation lists, atomic `PlanInstall`/`PlanRemove`) and `game plugin` (`add`/`remove`/`sync`/`new`) toolchain. Users could not browse official or community library indexes, verify signatures, install packs or Go plugins into workspace projects, or scaffold new plugins from the desktop hub.

## Decision

Wire a real decentralized Marketplace tab (`marketplace`) in `pkg/launcher` directly onto `pkg/tooling/library` and `game plugin`, while relabeling the four bundled launcher extensions honestly as "Official Extensions" (`catalog`):

- **Multi-source index loading (`pkg/launcher/marketplace.go`, `pkg/launcher/marketplace_desktop.go`)**: `LoadMarketplace` opens each configured source independently (official local `library/index.yaml` when in a repo checkout or `library.DefaultIndex`, user-configured `librarySources` persisted in `launcher.yaml`, and `libraries:` declared in workspace `game.yaml` files) via `library.Open`. Per-source errors are isolated so one unreachable index never hides healthy sources.
- **Cryptographically verified, atomic project installs**: Installing a pack executes `lib.VerifyInProject` (publisher signature, certificate validity, revocation sequence), `lib.Fetch` (SHA-256 verification), `library.PlanInstall`, `ApplyFiles`, and `project.Encode` with full `undo()` rollback on write error. Installing, removing, and syncing Go plugins invoke real `game plugin add -index <source>`, `game plugin remove`, and `game plugin sync` (with `apps/launcher` forwarding `plugin` and `library` subcommands to `gamecli.Run`).
- **New Plugin scaffolder**: Developers can create either a validated `launcher-plugin.yaml` local extension (immediately discovered and gated by permission consent) or a Go/script plugin module via `game plugin new`.
- **Web build isolation**: All network/filesystem `pkg/tooling/library` calls live behind `//go:build !js && !wasm` hooks in `marketplace_desktop.go`, keeping `-target web ./pkg/launcher` clean and lightweight.

## Alternatives considered

1. **Build a dedicated centralized HTTP REST marketplace service for the launcher.** Strongest argument: richer server-side search and telemetry. Rejected because the repository already specifies and enforces decentralized plain-text YAML indexes (`library.v1`/`v2`) with offline-verifiable SHA-256 and Ed25519 publisher trust; inventing a second protocol would fragment `game library`, `pkg/editor`, and `pkg/launcher`.
2. **Use Go's `plugin` package to dynamically load third-party Go code into the launcher binary.** Strongest argument: arbitrary Go UI plugins at runtime. Rejected because Go `plugin` is unsupported on Windows, fragile across toolchain versions on macOS/Linux, and breaks cross-platform desktop packaging; game plugins stay compile-time Go modules wired via `game plugin add`/`sync`, while launcher extensions use versioned declarative `launcher-plugin.yaml` manifests.

## Consequences

- `launcher.yaml` (`version: 1`) gains an optional `librarySources` string list validated for plain text and uniqueness, documented in `docs/{en,zh}/formats.md`.
- The same change adds two optional `launcher.yaml` fields without a version bump: `theme` (`system`, `dark` or `light`) and `mode` (`app` or `game`, which scopes navigation, templates, releases and docs). `ValidateConfig` refuses other values, and both appear in the formats reference sample.
- Community release downloads and the `.nsgo-library` install record are covered in [launcher community downloads](./2026-12-09-launcher-community-downloads.md).
- `apps/launcher` forwards `plugin` and `library` to `gamecli.Run` so packaged launcher builds execute `game plugin add/remove/sync/new` without an external `game` binary in `PATH`.
- Real non-mock tests (`pkg/launcher/marketplace_test.go`) verify official local `library/index.yaml` installation/removal, loopback HTTP `library.v2` Ed25519-signed installs, SHA-256 tamper refusal, `launcher.yaml` source persistence, and declarative plugin scaffolding.
