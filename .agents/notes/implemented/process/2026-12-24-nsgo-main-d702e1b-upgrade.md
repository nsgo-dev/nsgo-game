# Agent Note: Build against NSGo main at d702e1b and drop workarounds it makes redundant

Status: implemented

## Problem

The game layer required NSGo main at b271391 (v0.7.1-nightly.20261220.0.20261222004926-b271391cc141). NSGo main at d702e1b, 122 commits later, adds APIs that several game-layer workarounds stood in for: `core.Canvas.ElementsHidden` (nsgo-dev/nsgo#5462, with the Android fix in #5477), `targets.DevNames` (nsgo-dev/nsgo#5189), `audio.MonoOutput` (nsgo-dev/nsgo#5234), a software sampler that wraps bilinear neighbours by address mode (nsgo-dev/nsgo#5247), and macOS windowless rendering that keeps nested OffscreenCanvas shader images (nsgo-dev/nsgo#5272). Nothing in the range breaks the game layer's build or vet.

## Decision

- **Versions.** The root, tools and example modules require d702e1b, tidied with `GOWORK=off go mod tidy`; no other module version moves. The examples' and tools' go.mod files also gain the indirect requirements (gopus, mewkiz/flac and their dependencies) that the root module added in 58b0a5228 without re-tidying them. As in the [semantic colors upgrade](2026-12-22-nsgo-main-semantic-colors-upgrade.md), a later commit pins every template, and its embedded copy, to this change's game pseudo-version with the same NSGo, because CI's templates job builds each template against its pin. `pkg/online/admin/console/dist` is rebuilt, since `dist.inputs` records the NSGo version the console links. A follow-up (#5075) moves every one of these modules, the templates and the console build to NSGo main at b854dc2 (v0.7.1-nightly.20261224.0.20261224124540-b854dc2f5365), because d702e1b does not compile for Windows: its `grownTextLayout` (nsgo-dev/nsgo#5520) lacks the `drawClippedBackground` method the Windows `drawnText` interface requires, which NSGo cd2dbe3997 adds.
- **Scene canvases.** `scene.Manager.View` sets `ElementsHidden` on each scene canvas when `HostOptions.CanvasElementsHidden` is set, and always on the transition overlay, instead of wrapping the canvas in a `core.View` with `ImportantNoHideDescendants`. HostOptions.Children and the views of `Controller.View` scenes stay accessible, and taps on a hidden canvas still reach the stage's `Actions`.
- **Dev targets.** `project.ValidDevTarget` is `slices.Contains(targets.DevNames(), target)`, the list `nsgo dev -target` itself accepts, replacing the copied list and the mini program filter.
- **Nested offscreen tests.** The postfx, scene and sprite GPU tests render `Pipeline.Draw`, `BloomPipeline.Draw` and `FilterStack.Draw` through one `nsgotest.Render` call, so the OffscreenCanvas stage graph the game draws is the one under test, instead of re-running each stage into a `Pixels` image; `postfx/export_test.go`, which re-implemented the stage loop, is gone.
- **Parity corpus.** The cutout transmission scene's stripe texture follows its four-colour cycle into the first and last columns, so the software and hardware renderers are compared across the repeat seam that #5247 used to clamp.

Kept, each with its reason:

- `sound.Mixer` still records whether the output's mono is its own (`monoOutputSent`): `audio.MonoOutput` reports the flag but not who set it, and dropping the record would let the mixer turn off a mono output the app set itself. Only the comment changes.
- `postfx.Pipeline.resolveStagePaintInputs` still compacts interior empty image slots (nsgo-dev/nsgo#5276). The fix (256ac22, already in b271391) covers the shared `canvasshade` backends; Android's shader path is separate, and removing the masked programs changes compiled shaders on every platform, which this change does not verify.
- The terrain tests keep their seamless textures and UV scales, which they need for their own assertions; only the comments that cited #5247 change.
- Workarounds for issues still open stay: nsgo-dev/nsgo#5097, #5190, #5249, #5297, #5317, #5324, #5334, #5335, #5338, #5354, #5355, #5516, #5532, #5629, #5636, #5650 and #5675.

## Alternatives considered

- **Bump go.mod alone.** The workarounds would keep standing in for APIs NSGo now has, and the next reader could not tell which are still needed.
- **Make `Mixer` follow `audio.MonoOutput` set by others, as nsgo-dev/nsgo#5234 suggests for HRTF bypass.** It changes what `Mixer.Mono` reports and when panning centres, a behaviour change of its own rather than part of a version move.
- **Remove every workaround whose issue has been closed at any time**, including the v0.3.x software-VM ones (nsgo-dev/nsgo#2334, #2335 and others). Those shaders' outputs are pinned by goldens and parity tests on several backends; rewriting them is a rendering change to review on its own.

## Consequences

The game layer requires NSGo at or after d702e1b. The templates pin a game commit that is not on `main` until the next release, or a follow-up pin after the merge, repins them. The nested-offscreen tests now fail if NSGo's windowless renderer regresses on #5272, where they used to pass by not exercising it.

## Verification

`TestManagerViewCanvasElementsHiddenHidesHostCanvases` and `TestManagerViewSceneCanvasAccessibleByDefault` (pkg/scene) now assert `ElementsHidden` on the canvases themselves; against the old `view_switch.go` they fail on every canvas and on the overlay, and pass with the change. `TestParseNSGoSettingsEveryDevTarget` (pkg/project) keeps its literal list of the sixteen targets. `go tool nsgo check` passes on every package tree with Go files, and `go tool nsgo test ./...` on macOS arm64 fails only where origin/main fails (nine tests, among them `TestNoFusedMultiplyAddOnArm64`, `TestDocsMatchSources`, `TestReference` and `TestExportGLBScenesSkinJoints`) plus twelve software-rendered golden tests, which pass after the goldens are re-recorded; the re-recorded textured scene shows its checker floor continuing across texture seams. Every template's gallery cover and its `GOWORK=off` tests give the same results as on origin/main, and `consolebuild -check`, the console tests and `tools/changelog check` pass. On Linux under `xvfb-run`, the scene, sprite and project packages pass; postfx fails one resize check (`TestMultiPassChainProgramNilAndEffectImagesAndResizeSlotReuse`, off by 20 at one edge pixel) identically with the old stage-by-stage helper and with NSGo b271391, so it predates both changes.
