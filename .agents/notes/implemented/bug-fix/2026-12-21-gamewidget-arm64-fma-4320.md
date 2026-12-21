# Agent Note: Eliminate arm64 fused multiply-add in gameui and gamewidget

Status: implemented

## Problem

`Viewport.Rect` in `pkg/gameui/gamewidget/viewport.go` computed `rw := vw * sx` and `ox := (v.WindowWidth - rw) / 2` without an explicit `float32(...)` rounding boundary (#4320). Go's arm64 compiler fused `v.WindowWidth - vw*sx` into a single-rounding `FMSUBS`, while amd64 rounded the product first. For an exact fit such as `640x360` into `64x36` (`sx = 0.1`), amd64 computed `ox = 0` and skipped `d.Translate`, whereas arm64 computed `ox = -4.77e-7` (`oy = -2.68e-7`) and emitted a `Translate` op that shifted software-rasterized edges by a full pixel row.

Scanning `pkg/gameui/gamewidget` with `-d=fmahash=vy` showed additional arm64 contractions across 45 non-test package files: 34 files with arithmetic contractions (including `viewport.go`, power-of-two divisions like `w / 2` lowered to `w * 0.5` feeding `+`/`-`, `expandLayout`'s cross product `winW*virH - winH*virW`, and `VirtualToWindow`) plus 11 `core.RGBA`-only files, with 23 `core.RGBA(hex, alpha)` call sites across 15 `gamewidget` files (and one inlined caller in `pkg/gameui/forward.go`) where `nsgo`'s `core.RGBA` inlined `min(max(alpha, 0), 1)*255 + 0.5` as `FMADDS` (tracked upstream in `https://github.com/nsgo-dev/nsgo/issues/5297`).

## Decision

- Wrap every floating-point product (and power-of-two division lowered to a product) that feeds an addition or subtraction in `pkg/gameui/gamewidget` with an explicit `float32(...)` or `float64(...)` conversion so arm64 rounds twice, matching amd64 bit-for-bit.
- Route `pkg/gameui/gamewidget`'s internal constant-alpha RGBA colors through a local FMA-free `rgbaColor` helper in `theme.go` (`float32(min(max(alpha, 0), 1)*255) + 0.5`) to avoid the `FMADDS` inlined from `nsgo@v0.7.0`'s `core.RGBA` until `https://github.com/nsgo-dev/nsgo/issues/5297` lands.
- Extend `TestNoFusedMultiplyAddOnArm64` in `internal/detmath/determinism_test.go` to disassemble both `pkg/gameui` (sentinel `gameui.GuardQuit(SB)`) and `pkg/gameui/gamewidget` (sentinel `gamewidget.Viewport.Rect(SB)`) with no `drawOnly` exclusions, because UI drawing coordinates directly affect software-rasterized golden frames.
- Run each package entry in `TestNoFusedMultiplyAddOnArm64` as its own subtest (`t.Run(check.pkg, ...)`) so every guarded package reports independently instead of stopping at the first failure.
- Add exact-fit regression tests in `pkg/gameui/gamewidget/viewport_test.go` verifying exact `(0, 0)` origin and zero `core.DrawTranslate` ops across exact decimal-scale fits and end-to-end `ScreenDoc` drawing.

## Alternatives considered

- **Wrap only `viewport.go` and exempt other `gamewidget` files from the objdump guard**: smaller diff, but leaves contractions in layout, transform, backdrop, and widget drawing paths that can still shift rasterized pixels between arm64 and amd64, and weakens the package-wide guard requested in #4320.
- **Add a standalone `pkg/gameui/gamewidget/fma_test.go`**: matches `pkg/physics` and `pkg/physics3d`, which need package-local golden driver lists, but `pkg/gameui` has no package-local golden driver list to whitelist and `ci.yml` already runs `internal/detmath` on macOS for every PR; adding `pkg/gameui` and `pkg/gameui/gamewidget` to `internal/detmath`'s table covers them in CI without modifying workflow files.
- **Ignore inlined `nsgo` `core.RGBA` instructions in the objdump parser**: would allow external contractions to slip into `gamewidget` functions silently; using `rgbaColor` keeps the disassembly strictly FMA-free until `nsgo` prevents contraction in `internal/driver/geometry.go`.

## Consequences

- **Benefits**: `Viewport.Rect` returns an exact `(0, 0)` origin and `Viewport.Apply` emits no spurious `Translate` op for exact-fit viewports on both arm64 and amd64. Both `pkg/gameui` and `pkg/gameui/gamewidget` compile with zero arm64 FMA instructions, and `internal/detmath`'s CI guard catches any future contraction immediately.
- **Costs**: Explicit conversions add one extra rounding instruction per former FMA site on arm64 (negligible for UI layout/drawing). Internal `gamewidget` colors use `rgbaColor` instead of `core.RGBA` until the upstream `nsgo` helper adds an explicit conversion.
- **Testing**: `TestViewportExactFitZeroOriginAndNoTranslate`, `TestScreenDocExactFitEmitsNoTranslate`, `TestRGBAColor`, and `TestNoFusedMultiplyAddOnArm64/pkg/gameui*` verify exact-fit behavior, color packing parity, and zero FMA instructions on arm64. Related: [deterministic gameplay helpers](2026-12-01-deterministic-gameplay-helpers.md), [RTS simulation math without arm64 fused multiply-add](2026-12-09-rts2d-arm64-fma.md).
