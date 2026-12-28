# Agent Note: Build against NSGo main with the Metal discard fix

Status: implemented

## Problem

On Apple GPUs, `scenemodel.Renderer.SetClipPlanes` drew pixels it should cut away. The scene fragment shader is large enough for Apple's Metal compiler to lose its lone `discard_fragment()`, so between a few hundred and 1792 of 4096 pixels differed from the software renderer, a different number each draw (nsgo-dev/nsgo#6049). The AMD Radeon RX 6900 XT under macOS did not show it. Separately, NSGo now reports what a device does with each float format per usage (nsgo-dev/nsgo#5339), where `SupportsFormat` alone used to answer for all of them. NSGo also moved the rare fields of `core.DrawOp` (text, font, gradient, dash, image, sprite and vertex ranges) into side tables of `core.Drawing` (nsgo-dev/nsgo#6209), which breaks every reader and writer of those fields (#5191).

## Decision

- **Versions.** The root, tools, example and template modules require NSGo main at b3e4bb2 (v0.7.1-nightly.20261227.0.20261227093425-b3e4bb20c7ce), which contains the fix (nsgo-dev/nsgo#6052). The fix is made in NSGo's shader translator, not in the game's shaders. They have since moved to the v0.8.0 release ([upgrade note](../process/2026-12-29-nsgo-v0-8-0-upgrade.md)).
- **Float textures.** `render3d` keeps a material's 32-bit float texture only where `SupportsFormatUsage` says the device samples and filters it, and otherwise stores RGBA16Float. `SupportsFormat` is now true on devices that only read such texels with `textureLoad`, which a material's sampler cannot use.
- **Bone and morph textures.** They are read with `textureLoad`, so every native backend can use them, and skinning runs on the GPU there.
- **Everything else read through a sampler.** Uploads and passes that sample a caller-chosen format ask `samplerReadsFormat` and return `gpu.ErrUnsupported` where the device only reads it with `textureLoad`. NSGo refused to create such textures before nsgo-dev/nsgo#5339, so without the check they would now sample black on WebGL 2 or fail bind group validation on WebGPU. A render texture may still be created in such a format, for shaders that load it.
- **Buttons over touch controls.** NSGo cancels presses inside a view whose touch responder was granted, and `input` touch controls claim fingers in their frames even while they are not drawn. The templates mount menus beside the view the controls are attached to, read a conversation tap from the touch itself, and lock the pointer on mouse down.
- **Permissions draft.** NSGo focuses a dialog's first control as it opens on desktops, and ⌘↵ presses the focused control. In the editor's permissions draft that control is the first rule's checkbox, so ⌘↵ ticked a rule in a card it must never act on. The card sets `NoAutoFocus`. The editor's other dialogs start on a button or confirm with Return, and keep the new focus.
- **Packaging.** `nsgo build` splits web apps into several WebAssembly modules, leaves macOS bundles unsigned without an identity and takes an SVG app icon. The nightly size budgets measure `app.*.wasm`, the embedded operator console turns splitting off because it serves one module, and the release plan reports what NSGo does. The console's module grew by 1.8% gzipped with NSGo itself, past its budget, so the gzip budget is raised to 2% above the new size.
- **Drawing side tables.** Code that reads an operation takes the `core.Drawing` it was recorded in and calls NSGo's accessors (`OpText`, `OpFont`, `OpGradient`, `OpDash`, `Image`, `AtlasSprites`). The three copies of the loop that replayed one drawing into another by shifting indexes are replaced by `Drawing.AppendDrawing`. `sprite.Graphics` records each dashed stroke's `SetLineDash` once and appends it, because `SetLineDash` copies the lengths and `Graphics.Draw` must not allocate. No exported signature changes.
- **Comparing recordings in tests.** Two operations with different texts can now be equal as values, and the same image can sit at different indexes, so `reflect.DeepEqual` on `Drawing.Ops` no longer says whether two recordings draw the same. `internal/optest` compares operations with what they refer to, and replaces the eight copies of such a comparison.
- **Pipeline cache tests.** NSGo's software GPU runs the shader IR and no longer goes through a pipeline cache, so tests that count compilations run on the host's GPU where there is one, and tests that check a shader against every backend translate it with `gpu.TranslateShaderModule`. `CompileCheck`, `CompileCheckShaderGraph` and `CompileCheckPBRHooks` keep their results: NSGo already dropped a backend's translation error on the software GPU at b854dc2. Reporting those errors with `gpu.CheckPipelineLowering` would refuse, at load, shaders that work on the device in use, so it is left for a separate decision.
- **Clip planes test.** `TestClipPlanesOnHardwareMatchSoftware` draws the lit and toon scene shaders with a clip plane on the host's GPU, three times each. It is in the game layer because shaders written to reproduce the loss inside NSGo were too small to show it.

## Alternatives considered

- **Return a color instead of discarding, in the game's shaders.** It hid the fault in the experiment, but every other NSGo app with a large shader would keep it, and depth would still be written.
- **Keep the tests' sampled Stencil8 textures.** NSGo's backends have no stencil-only attachment to sample and now refuse the usage, so the tests that pass one as a bad depth input create it as a render attachment only.
- **Export the comparison from `gametest`.** Games have `AssertSameImages` and golden images, and nothing outside this repository asked for more, so the helper stays internal.
- **Upload BC6H textures as blocks.** NSGo has the formats since nsgo-dev/nsgo#5636, but it would change what is drawn and stored on the GPU, so DDS files still decode on the CPU and only the comments that said the format is missing change.

## Consequences

A project on this game layer needs NSGo at or after b3e4bb2. On AMD GPUs under macOS a 16-bit image now reaches shaders as 32-bit floats instead of half floats rounded on the CPU. A GPU may round a value down when it writes a half-float target, so `TestSixteenBitGradientReachesShaderWithMoreThan256Levels` allows the 16-bit image's own rounding on top of one half-float step. Code outside this repository that reads `ClipStep.Op` from `gametest.ImageDraws` follows NSGo's new `DrawOp`.

## Verification

- `go vet` of the root module's packages for macOS arm64, Windows x64, Linux x64, web and Android arm64, and of every example, template and tools module on Linux arm64.
- `go tool nsgo test ./...` from the root on Linux arm64, without a GPU. It found the tests that relied on the software GPU's pipeline cache, which are changed as described above.
- `go generate ./pkg/online/admin/console` and `go run ./tools/gameschema`, followed by the console's `consolebuild -check` and the schema docs test.
- The clip plane, skinning and pipeline cache tests need a GPU and skip or check less without one; CI's macOS job runs them on one.
