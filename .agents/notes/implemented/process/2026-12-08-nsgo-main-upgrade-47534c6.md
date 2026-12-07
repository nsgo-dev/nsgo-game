# Agent Note: Build against NSGo main at 47534c6bea8c and migrate tsx to nsgo-tsx

Status: implemented

## Problem

Upcoming features in `nsgo-dev/game` (`#1639` GPU 3D particle indirect draw and `#1701` custom Kage and textured chains in `postfx.Over`) depend on upstream NSGo changes landed on `nsgo-dev/nsgo` `main` up through `47534c6bea8c` (`v0.5.1-nightly.20261207.0.20261207204726-47534c6bea8c`), including `RenderPass.DrawIndirect` / `DrawIndexedIndirect` (`nsgo#3296`), Kage `ShaderEffect` / `ScreenEffect` auxiliary `Images` and `OnError` (`nsgo#3297`), reused `DrawVertices` buffers (`nsgo#3295`), ordered GPU copies (`nsgo#3294`), void `@fragment` shadow pipelines (`nsgo#3293`), `nsgotest` `miniprogram.RequestPayment` (`nsgo#3292`), and Apple canvas accessibility caching (`nsgo#3320`).

Upgrading from `93838ced2df3` to `47534c6bea8c` introduces three upstream breaks in this repository:

- `nsgo-dev/nsgo#3157` extracted `github.com/nsgo-dev/nsgo/tsx{,/bundler,/pkg}` into the standalone module `github.com/nsgo-dev/nsgo-tsx`, breaking imports across `pkg/modding`, `pkg/editor/scriptplugin`, and `pkg/tooling/library`.
- `nsgo-dev/nsgo#3295` replaced `driver.DrawOp.Mesh` with `DrawDriver.MeshVertices(&op)` backed by a shared vertex slice on the driver, breaking `pkg/gametest/golden.go` and `pkg/skeletal/*_test.go`.
- The operator console's generated i18n catalog (`pkg/online/admin/console/internal/web/locales/catalog_gen.go`) and embedded `dist` bundle drift against the new `cmd/nsgo` generator output.
- Project templates under `template/` cannot tidy against `nsgo@47534c6bea8c` while still pinning an older `github.com/nsgo-dev/game` pseudo-version whose test graph transitively references the removed `nsgo/tsx/pkg`.

## Decision

Follow the established two-commit upgrade pattern (see [moejs upgrade](2026-12-05-nsgo-main-moejs-upgrade.md)):

1. First commit upgrades root `go.mod`/`go.sum`, `tools/go.{mod,sum}`, all 18 `examples/*/go.{mod,sum}`, and `skills/nsgo-game/SKILL.md` to `nsgo@v0.5.1-nightly.20261207.0.20261207204726-47534c6bea8c`; adds `github.com/nsgo-dev/nsgo-tsx@v0.0.0-20261205090129-81e17f4b736d` and migrates all 9 `tsx` import files; migrates `DrawOp.Mesh` callers to `d.MeshVertices(&op)` (copying vertices in `pkg/skeletal/mesh_rig_test.go` before `d1.Reset()` since `MeshVertices` aliases driver memory); and regenerates `pkg/online/admin/console`'s i18n catalog and embedded web bundle.
2. Second commit pins every project template under `template/` and its embedded mirror under `internal/gamecli/_templates/projects/` to the first commit's `github.com/nsgo-dev/game` pseudo-version (`v0.4.0-rc.3.0.20261207234819-9d0963f0eb1b`) and `nsgo@47534c6bea8c`, tidied with `GOWORK=off go mod tidy`.

## Alternatives considered

- Vendor or stub `nsgo/tsx` locally instead of adding `github.com/nsgo-dev/nsgo-tsx`. Rejected because `nsgo-tsx` is the official upstream split maintained by `nsgo-dev`, and hand-maintaining a fork would diverge immediately.
- Leave templates on the old `game` pseudo-version and tidy with `-e`. Rejected because `go mod tidy` fails resolving `github.com/nsgo-dev/nsgo/tsx/pkg` in the old `game` module's test graph, and CI's template job builds every template against its pinned `game` and `nsgo` versions with `GOWORK=off`.

## Consequences

- Downstream consumers of `github.com/nsgo-dev/game` require NSGo at or after `47534c6bea8c` and pick up `github.com/nsgo-dev/nsgo-tsx` as a direct dependency of the game module.
- Templates temporarily pin the first commit's `game` pseudo-version until the next release repins them.
