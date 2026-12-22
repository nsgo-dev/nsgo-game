# Agent Note: Build against NSGo main after semantic colors and declinable wheel events

Status: implemented

## Problem

The game layer required NSGo v0.7.0, so its CI never saw what NSGo main changed after it, while every project that tracks both main branches builds the game layer against NSGo main and had to pin NSGo to 7027ec8, the last commit before the first break (#4553, #4653). Moving to NSGo main at b271391 breaks four things, and changes one contract without a compile error:

- 6a99a2b makes `View.OnWheel` a `func(WheelEvent) bool`: a view declines a scroll by returning false, and the scroll views around it take it. `input.DeviceTracker.Attach` and ten editor, launcher and example viewport handlers assigned void callbacks.
- 438e9ed widens `core.Color` to `uint64`, RGBA8888 in the low 32 bits and a semantic or deferred color in the high 32 bits, so `flashcolor.DesaturateRed[C ~uint32]` no longer accepts it.
- a8c1a093a and 438e9ed remove `ui.HStack`, `ui.Icon`, `ui.IconOf`, `ui.Textf`, `ui.Colored` and `ui.Filled`, and drop `ui.FocusRing`'s scope.
- nsgo-tsx at 6898e31 uses the removed `core.DeferredColor` and `core.ColorValue`; its main (5e834a8) builds against NSGo main.
- 0f52f70 makes `gpu.Device.WriteTexture` take its bytes over instead of copying them. `scene3d.GPUDecalRenderer.UploadTextureRGBA` and `UploadNormalMapRGBA` passed the caller's slice through, so a caller that reused its buffer after the call, which nothing forbade, would now change the texture before the GPU reads it; render3d's GPU morph upload and `GPUBoneTexture`'s bone upload passed a scratch buffer they refill on the next call, so with two uploads queued before a submit both read the second one's bytes.

## Decision

- **Wheel.** A viewport handler returns true on every path: on v0.7.0 a view with `OnWheel` always took the event, and these handlers pan and zoom. `DeviceTracker.Attach` only observes, so it returns the chained handler's answer, or false when there is none, letting a page scroll under a game view that has a tracker attached; this is the one intended behaviour change.
- **Colors.** `DesaturateRed` takes `~uint32 | ~uint64` (landed on its own in #4654, since it also builds against v0.7.0) and returns a color with high bits set unchanged, because its low bits are not channels until a scope resolves it.
- **Removed helpers.** Each call site gets the value the helper returned on v0.7.0: `ui.HStack{Gap, Children}` the row `core.View` it rendered, `ui.Icon` and `ui.IconOf` the `core.Icon` with the same size and tint `StyleFunc`, `ui.Textf` the `core.Text`, `ui.Colored` and `ui.Filled` the `StyleFunc` closure. The HStack literals are rewritten in place (type name and `Gap` field only) so the diff shows only those lines. `ui.FocusRing(2)` now paints the `ColorInfo` token, which resolves where it renders to the palette's `info` role, the color `ColorsOf(cx).Info()` read when the style was built.
- **WriteTexture.** The two scene3d methods pass `slices.Clone(rgba)`, the morph weight upload `slices.Clone(m.wScratch)` and the bone upload `slices.Clone(b.texScratch)`. render3d's uploader already writes uncompressed levels through `WriteTextureRegion`, which copies, and compressed levels from buffers it packed itself; the morph delta texture and scenemodel's decal atlas are fresh buffers nothing writes again.
- **Versions.** The root, tools and example modules require NSGo b271391 (v0.7.1-nightly.20261220.0.20261222004926-b271391cc141) and nsgo-tsx 5e834a8, tidied with `GOWORK=off go mod tidy`. As in the [moejs upgrade](2026-12-05-nsgo-main-moejs-upgrade.md), a second commit pins every template, and its embedded copy, to the first commit's game pseudo-version with the same NSGo, because CI's templates job builds each template against its pin and no published game version builds against NSGo main; the release step repins them.

## Alternatives considered

- **Keep v0.7.0 and widen only `flashcolor`.** It fixes one break, but `OnWheel` cannot be written for both signatures, and CI would keep missing the next break until a release.
- **Return false from the viewport handlers when they do nothing (no delta, a 3D split layout).** It matches NSGo's new intent, but it changes what the editor's panels do with a scroll; that belongs in a change of its own.
- **Copy inside `DesaturateRed`'s callers instead of widening it.** Three packages would each convert and mask the high bits by hand.
- **`core.HStack(style, children...)` for the rows.** It is NSGo's new helper, but `Children: []core.Node{...}` literals would become variadic arguments or `...` spreads at 149 sites, a far larger diff for the same view.

## Consequences

The game layer requires an NSGo at or after b271391, so a project on NSGo v0.7.0 stays on the last game release until NSGo tags these changes. The templates pin a game commit that is not on `main` until the next release repins them. The shell2d template's gallery cover is captured again: under NSGo main, `nsgotest`'s press on Play returns with the run 18 frames in (none on v0.7.0), so the seeded capture shows the same run 300 ms later. The same template code still reproduces the old cover against v0.7.0, so the cover changed with the harness's timing, not with the rewritten helpers. A game view with a `DeviceTracker` attached and no wheel handler no longer keeps scrolls from the scroll views around it.

## Verification

`TestDeviceTrackerAttachKeepsTheWheelHandlersAnswer` and `TestDeviceTrackerAttachLetsTheScrollAroundTakeADeclinedWheel` (pkg/input) do not compile without the fix and check both answers and the scroll around. The scene3d decal tests clear the uploaded slice after the call and fail without the clone, as `TestGPUMorphSameEncoderMultiDrawIsolationAndRingFlush` does without the morph clone and `TestGPUBoneTextureKeepsEachUploadInOneEncoder` (two poses uploaded to one bone texture in one encoder, with rows and ring slots to spare so nothing flushes in between) without the bone clone; the older shared-bone tests grow the texture or the ring between the uploads, which flushes the queue, so they never reused the scratch. `go tool nsgo check` for the host and for the web, `go tool nsgo test ./...` in the root and tools modules and in every example, and native and js/wasm builds of every workspace module pass.
