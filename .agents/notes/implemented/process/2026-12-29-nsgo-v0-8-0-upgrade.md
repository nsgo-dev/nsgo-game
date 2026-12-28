# Agent Note: Require the NSGo v0.8.0 release

Status: implemented

## Problem

The game layer required NSGo main at b3e4bb2, the last of the moves recorded in the [Metal discard upgrade](../bug-fix/2026-12-25-nsgo-main-metal-discard-upgrade.md). NSGo v0.8.0 is 232 commits later. Everything compiles against it unchanged, but four of its changes only show at run time:

- **WGSL.** NSGo refuses operators that WGSL's grammar wants parenthesized (nsgo-dev/nsgo#6799). `TerrainMaterialWGSL` hashed with `ix * a ^ iy * b ^ c`, and SSR, SSGI, volumetric fog, TAA, TAAU, water and the anime post pass chose the depth test with `select(d < x, d > y, is_rev)`, whose `<` and `>` WGSL reads as a template list. None of them compiled.
- **Key names.** `KeyEvent.Key` is the letter the layout types on Windows and the web too (nsgo-dev/nsgo#5867, already in b3e4bb2). Handlers that compare it with a Latin letter stop working on Cyrillic, Hebrew and similar layouts, while `Scope.OnKey` falls back to the key's position.
- **`NoGPUCompute`.** It now stands for WebGL 2 without extensions, which cannot draw to `FormatR32Float` (nsgo-dev/nsgo#5340). `NewHiZPyramid` succeeded there and `Build` failed. It also has one color target, and TAAU, whose upscaler EASU shares, draws two.
- **Wrapping rows.** A row that wraps is as wide as the space it is offered, as in CSS, not as wide as its longest line. The 3D viewport's bar and legend fill their column once they wrap, a few points wider than before.

## Decision

- **Versions.** The root, tools, example and template modules require v0.8.0, and nsgo-tsx main at cefc32f. The templates also move to this change's own game commit, because the one they pinned has the shaders v0.8.0 refuses.
- **WGSL.** Each expression gets its parentheses; its value and every golden image stay the same. Every WGSL fragment in the repository was checked against the rule in NSGo's parser, since a shader variant no test compiles would only fail in a game.
- **Key names.** `internal/keyname` gives the letter `OnKey` would match, and the editor and `gamewidget` use it for the letters they handle themselves. Typed text keeps the layout's letter.
- **`input.Key` keeps following the layout.** That is its documented contract, and `input.KeyCode` binds a position, which the templates use. Key capture for a binding therefore records the layout's letter as well.
- **Hi-Z.** `NewHiZPyramid` asks for the format usage its fragment fallback needs and returns `gpu.ErrUnsupported`. The fallback's test turns `ExtendedFormats` on, which stands for WebGL 2 with `EXT_color_buffer_float`.
- **One color target.** The upscaler builds the TAAU pipeline only where two targets fit, so EASU runs and TAAU returns `gpu.ErrUnsupported`. Real WebGL 2 and OpenGL ES 3.0 devices have at least four, so the TAAU test turns compute off without `NoGPUCompute`'s limits.
- **Wrapping rows.** The bar and legend keep NSGo's width. `TestViewport3DOrthographicPickAndGizmoDrag` pressed a point the wider legend covers, so its object moved.
- **`WriteTexture` keeps its slice.** Every caller hands over a fresh buffer or a clone, or uses `WriteTextureRegion`, which copies. Removing any of the clones fails a test in `pkg/render3d` or `pkg/scene3d`.
- **Software renderers.** `NewSoftwareRendererFromConfig` replaces the three constructors v0.8.0 deprecates, which staticcheck would report.

## Alternatives considered

- **Keep the templates' game pin.** They build with v0.8.0, but a new game that uses a terrain, SSR, fog or TAA would fail as it loads.
- **Fall back to positions inside `input.Actions`.** It would help games that bind letters, but a game that binds a Cyrillic letter, or shows the bound key's name, relies on the layout's name, and the package documents it.
- **Drop the workarounds for NSGo issues v0.8.0 closes** (nsgo-dev/nsgo#5317, #5334, #5338, #5354, #5355). They change what is drawn or how resources are tracked, so each is a change to review on its own.

## Consequences

A project on this game layer needs NSGo v0.8.0. A game's own WGSL may need parentheses. The templates pin a game commit that is not on `main` until the release step repins them.

## Verification

`TestTerrainMaterialWGSLCompiles` and `TestEditorViewport3DDrawsEnvironmentSSR` fail on v0.8.0 without the parentheses, and `TestHiZPyramidRefusesDevicesThatCannotDrawFloats` without the format check. The seven scenes `tools/backendparity -dump-refs` draws are the same bytes on b3e4bb2 and v0.8.0. `internal/keyname`'s tests cover US, Dvorak, Russian and Hebrew keys, and `TestShortcutsAndHexDigitsOnRussianLayout`, `TestShortcutsAPIAndSettingsValidation` and the cutscene review test cover the handlers.
