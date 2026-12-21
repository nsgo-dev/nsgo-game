# Agent Note: CIEDE2000 color difference and an achromatopsia simulation mode

Status: implemented

## Problem

`a11y.ColorDistance` is Euclidean distance in gamma-encoded sRGB, and `gametest.AssertColorDistinguishable` / `AssertRegionsDistinguishable` judge simulated palettes with it. Equal sRGB steps are not equally visible: a 32-level blue step between `#000040` and `#000060` measures ΔE00 6.5, the same step between `#E0E000` and `#E0E020` measures 0.8, so one `minDistance` either passes confusable pairs or fails distinct ones depending on where the palette sits (#4154). `a11y.ColorVision` also had no monochromacy mode, so neither the color helpers nor the frame filter could check that information survives in greyscale (XAG 103, e-ink, OS greyscale filters).

## Decision

- `a11y.DeltaE2000(a, b)` converts both colors' straight sRGB channels to CIELAB under D65 and returns CIEDE2000 with kL = kC = kH = 1, ignoring alpha like `ColorDistance`. The implementation follows Sharma, Wu and Dalal (2005) literally, including h' = 0 for zero chroma, Δh' = 0 and h̄' = h1' + h2' when C1'C2' = 0, and the ±360° mean-hue rule; the paper's 34 reference pairs are an in-package test (`deltae_internal_test.go`) at 1e-4, in both argument orders.
- The D65 white is the sum of each row of the IEC 61966-2-1 sRGB-to-XYZ matrix, not the rounded (0.95047, 1, 1.08883) triple, so every neutral grey converts to a* = b* = 0 exactly.
- `VisionAchromatopsia` (appended after `VisionHighContrast`, string `"achromatopsia"`) simulates with a linear-light matrix whose three rows are the Rec. 709 luminance weights, the same weights `ContrastRatio` uses, so `Simulate` returns the 8-bit grey nearest the input's relative luminance. `SimulateAt` interpolates from the identity in linear light like the dichromacy modes, which blends towards that grey.
- `pkg/postfx` gains `ColorVisionAchromatopsia` with the same matrix, so `ColorVisionMatrix`, `ColorVisionEffect`, `a11y.ColorVisionSimulation` and `gametest.SimulateColorVision` all agree with `a11y.Simulate`; `TestColorVisionSimulationMatchesA11ySimulate` covers the new mode.
- Achromatopsia has no correction: a monochromat has no remaining channel to shift contrast into. `ColorVisionMatrix(..., correct=true)` and `ColorVisionEffect(..., true)` are the identity, `a11y.Daltonize` returns the color unchanged, `a11y.ColorVisionFilter` returns `false` for `ColorBlindMode: "achromatopsia"`, and `PaletteFor` falls back to the normal palette. `save.NormalizeColorBlindMode` canonicalizes the name to lowercase like the other modes.
- `gametest.AssertColorDistinguishableDeltaE` and `AssertRegionsDistinguishableDeltaE` mirror the sRGB helpers with `DeltaE2000`; the sRGB helpers and their tests are unchanged. `gametest.DefaultMinDeltaE` is 10: with the simulation matrices `a11y.Simulate` uses, the eight Okabe-Ito colors keep a minimum pairwise ΔE00 of 11.1 under protanopia, deuteranopia and tritanopia, while Tableau 10's red and green fall to 0.7 under deuteranopia.

## Alternatives considered

- **A `DeltaE` option on the existing assertion helpers**: one function per metric keeps each call site's threshold unit obvious (sRGB levels versus ΔE00) and leaves the existing signatures untouched, as the issue's acceptance requires.
- **Exporting Lab conversion and a Lab-input CIEDE2000** so the reference table could be tested from `a11y_test`: it would add public API the issue does not ask for; the internal test exercises the same function.
- **Simulating achromatopsia by averaging channels or using luma (Rec. 601 on gamma-encoded values)**: neither preserves relative luminance, which is what the issue's acceptance and WCAG contrast are defined on.
- **An achromatopsia palette in `PaletteFor`**: no palette fixes monochromacy; luminance separation and non-color cues are the game's responsibility, so the mode stays a simulation mode.
- **Adding achromatopsia to the editor's color-vision preview and the settings menu's default modes**: left out of this change; the preview list needs new localized labels in every editor locale, and a player-facing mode with no correction would be a no-op setting.

## Consequences

- Palette checks can use one perceptual threshold across the gamut and can check greyscale survival with `VisionAchromatopsia`; the eight Okabe-Ito colors fail it (orange versus sky blue measures ΔE00 0.6 in greyscale), which is expected and is why the docs keep insisting on non-color cues.
- `pkg/postfx` keeps a fourth copy-matched matrix next to `pkg/a11y/palette.go`; the existing parity test guards drift.
- Verification: `go tool nsgo test ./pkg/a11y/ ./pkg/postfx/ ./pkg/gametest/ ./pkg/save/` passes, including `TestCIEDE2000MatchesSharmaReferenceData`, `TestToLabMatchesD65Reference`, `TestAchromatopsiaSimulatesLuminanceEquivalentGrey`, `TestDeltaE2000OnSRGBColors`, `TestColorVisionAchromatopsiaKeepsOnlyLuminance` and `TestDeltaEDistinguishableAssertions`.
