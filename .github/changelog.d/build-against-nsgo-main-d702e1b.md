### Changed

- The game layer, the tools module, every project template and the sample games build against NSGo main at b3e4bb2 (v0.7.1-nightly.20261227.0.20261227093425-b3e4bb20c7ce), so a project on this game layer needs NSGo at or after that commit (#5046, #5191, #5219). The templates require the game commit that does so; the release step repins them to the released game version.
- `game/scene`: with `HostOptions.CanvasElementsHidden` each scene canvas, and in every case the transition overlay, is hidden from assistive technology by NSGo's `Canvas.ElementsHidden` on the canvas itself rather than by a wrapping view, so the host mounts one native view fewer per hidden canvas (#5046).
- `game/project`: `ValidDevTarget` accepts exactly the targets NSGo's `targets.DevNames` lists, so it follows `nsgo dev` when NSGo adds a target (#5046).
- `pkg/render3d`, `pkg/scenemodel`: bone and morph textures in `FormatRGBA32Float` work on every native GPU backend, not only Vulkan and the software device, so skinned characters are skinned on the GPU there instead of on the CPU every frame. A float texture a material samples keeps 32-bit texels only where the device can filter them, and is stored as `FormatRGBA16Float` elsewhere, as before (#5191).
- `pkg/render3d`: 3D, 2D-array, NRRD and HDR cubemap uploads, `NewProgressiveLightMap`, `NewVelocityPass`, `NewDynamicResolutionTarget`, `NewPlanarReflectionPass`, `RenderTexture.Sampler` and `ColorSampler`, render texture mipmaps, color copies and snapshots, and GPGPU passes that bind a sampler return an error for 32-bit float formats the device's samplers cannot read, instead of drawing black or failing WebGPU validation (#5191).
- `UploadOpenVDBTexture3D` without a `Format` uploads scalar grids as `FormatRGBA16Float` on devices whose samplers cannot read `FormatR32Float` (#5191).
- `game release` and the editor's Export panel note each macOS target that `nsgo build` leaves unsigned because neither `-sign` nor `sign.identity` is set, outside the store channel (#5191).
- The iOS readiness check accepts `icon.svg` and `assets/Icon.svg` as the app icon, and refuses an `nsgo.yaml` that sets both `icon.png` and `icon.svg` (#5191).
- `pkg/gametest`: `ClipStep.Op` is NSGo's compact `core.DrawOp`, whose text, font, gradient, dash and image are read through the `core.Drawing` it was recorded in (`OpText`, `OpFont`, `OpGradient`, `OpDash`, `Image`), and whose radius, angles, alpha and enums are methods. A game that reads those fields from `Drawing.Ops` needs the same change (#5191).
- The embedded operator console is rebuilt with NSGo b3e4bb2 and is 5.9 MiB gzipped, about 0.2 MiB more than before (#5191, #5219).

### Fixed

- `pkg/scenemodel`: clip planes cut away every pixel behind them on Apple GPUs, where Metal used to draw some of those pixels in lit and toon scenes (nsgo-dev/nsgo#6049).
- The `action3d` template's pause menu and end banner buttons take taps inside the hidden look stick's area (#5191).
- The `rpg2d` template's conversations move on wherever the text box is tapped, including over the hidden move stick and B button (#5191).
- The `fps3d` template locks the pointer on a click anywhere in the arena, including over the hidden touch controls (#5191).
- The editor's permissions draft opens with no checkbox focused, as before NSGo began to focus a dialog's first control, so ⌘↵ cannot tick a rule (#5191).
