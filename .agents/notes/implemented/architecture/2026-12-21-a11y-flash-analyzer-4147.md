# Agent Note: Shared photosensitivity analyzer in a11y/flash

Status: implemented

## Problem

The frame analyzer behind `gametest.AnalyzePhotosensitivity` and `game check flashes` lived in `pkg/gametest`, which imports `testing`, so a release tool could not link it. It also followed WCAG 2.0's red flash wording (a red-excess change of 20/320), fixed the area limit at 20% of the frame, flagged patterns only at a 0.5 luminance step between neighbouring pixels, and reported only the first failing second of each kind (#4147). Kiln's `kiln flashcheck` therefore carried an analyzer of its own with WCAG 2.2's chromaticity red test, TV and desktop area presets, looping and BT.1702 patterns, and the two gave different verdicts on the same frames.

## Decision

`pkg/a11y/flash` is the one analyzer; `gametest` and `game check flashes` call it.

- **Package boundary**: `flash` imports `image`, `pkg/a11y` and nothing from test code. `a11y.SRGBToLinear` builds its 8-bit linearization table and `a11y.RelativeLuminance` is exported beside it, so `ContrastRatio`, the palettes and the analyzer share one sRGB decoding.
- **Streaming engine**: `Analyzer.Add` / `AddFor` box-average each frame in linear light onto a grid of at most `Grid` cells (default 160) along the longer side, quantized to 16 bits per channel. A general transition counts on the frame where a cell's luminance first moves `GeneralDelta` from its last extreme and the darker end is known to be below 0.8; a falling transition whose valley drops below 0.8 later counts on that frame. The window starting at a frame is judged when the first frame at least one second later arrives, so only one second of sparse per-cell events is queued. `Report` judges the remaining windows on a snapshot and leaves the analyzer unchanged.
- **Definitions**: red flashes follow WCAG 2.2 (a transition to or from a saturated red moving more than 0.2 in CIE 1976 u'v') unless `Red: RedWCAG20` selects the red-excess test, kept as a zigzag over `max(0, R-G-B)` in linear light. A window fails when the cells with seven or more transitions cover more than `Area` (default 0.25) of the frame under `ViewingTV`, or of the fullest 341/1024 x 256/768 field under `ViewingDesktop`, measured with a summed-area table.
- **Patterns**: the BT.1702 / XAG 118 pattern test is Kiln's: more than five regular light-dark pairs at a flash's contrast in any row or column of samples at twice the grid's resolution, with per-tile motion against the frames before and after so smoothly drifting stripes are exempt. A frame's verdict waits for the next frame; a looping analysis also defers the first frame until `Report`.
- **Looping**: with `Loop`, the analyzer keeps every frame's grid and replays two plays plus enough to fill a second, judging windows that start in the second play, as Kiln does.
- **Reporting**: every failing run of windows is a `Window` with its kind (`flash`, `red_flash`, `pattern`), 0-based frames, times, flash count, area, the viewing that area is a share of, and a pattern's pairs and motion, so it reads back from JSON unchanged; `Report` also carries per-test summaries and optional per-frame stats for plots.
- **gametest wrapper**: `PhotosensitivityOptions` is an alias of `flash.Options`; `Photosensitivity` keeps its API, maps windows to failures with `Flashes` and `Area`, keeps leading nil or empty frames out of the analyzer and repeats the previous frame for later ones, and reports frames of another size and invalid options as `error` failures. `game check flashes` builds `flash.Options` from `-viewing`, `-area`, `-grid` and `-red`, and refuses those flags when it delegates a replay to project tests, which set their own options.

This supersedes [gametest photosensitivity analyzer](../../archived/feature/2026-11-28-gametest-photosensitivity-analyzer.md).

## Alternatives considered

### Keep the analyzer in gametest and add a build tag or a second entry point

A `gametest/flash` subpackage or a tag excluding `testing` would keep the code beside its tests. It still ties the analyzer to the testing helpers' package tree and leaves the issue's request for a non-test home unmet; `a11y` already owns the luminance math and the runtime flash limiter, so the analyzer sits with them.

### Retain every frame and analyze at Report, as Kiln's Sequence does

Recording all frames makes extremum-placed transitions and looping simpler. It costs about 86 KB per frame on the default grid, which is too much for the long replay loops gametest streams; the engine queues one second of events instead and keeps whole grids only when `Loop` asks for them.

### Place each general transition on its extremum frame, as Kiln does

Kiln confirms a transition at the next reversal and stamps it on the earlier peak. Streaming would then need to hold windows open until every cell's pending extreme is settled. Counting on the frame where the change reaches 0.1 gives the same counts for square waves and fades and only shifts slow ramps by part of a ramp.

### Keep gametest's 20% area limit as its default

XAG 118 uses about 20%, but WCAG 2.2 and BT.1702 use 25% (of a 10-degree field and of the screen), and Kiln defaults to 25%. Different defaults would reintroduce the drift the issue is about; `Area: 0.2` remains available.

## Consequences

- Kiln, editors and other release tools can import `pkg/a11y/flash` and get the verdicts `gametest` and `game check flashes` give; the package's tests port Kiln's analyzer and pattern scenarios (strobe rates, area, desktop field, darker limit, red tests, looping seam, contrast, pair count, drift and its exceptions, checkerboards, large frames, determinism).
- Importing `flash` links `pkg/a11y` and its dependencies (`postfx`, `sound`, `save` and others).
- `gametest` users see behavior changes: 25% instead of 20% by default, the WCAG 2.2 red test, low-contrast regular stripes now failing, every failing window reported, and size mismatches reported instead of silently resampled.

## Verification

- `go tool nsgo test ./pkg/a11y/... ./pkg/gametest/ ./internal/gamecli/`, including `TestAConstantLuminanceRedFlashFailsWCAG22`, `TestViewingPresetsGiveTheDocumentedAreaLimits`, `TestEveryFailingWindowIsReported`, `TestReportDoesNotChangeTheAnalyzer` and `TestCheckFlashesAnalysisFlags`.
- `go tool nsgo test ./internal/repocheck/` for the stability table and documentation checks.
