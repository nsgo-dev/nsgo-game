### Changed

- The game layer, the tools module, every project template and the sample games require `github.com/nsgo-dev/nsgo` `v0.8.0`; the templates require the game commit that does so, and the release step repins them to the released game version (#4553, #4653, #5046, #5191, #5219, #PRNUM).
- `pkg/render3d`, `pkg/scenemodel`: custom WGSL whose operators need parentheses, such as `a && b || c`, `x * k ^ y` or `select(a < b, c > d, e)`, no longer compiles, because NSGo v0.8.0 refuses it as browsers do (#PRNUM).

### Fixed

- `pkg/render3d`: terrain materials, SSR, SSGI, volumetric fog, TAA, TAAU, water and the anime post pass compile on NSGo v0.8.0, which refused operators without parentheses in their shaders (#PRNUM).
- `pkg/render3d`: `NewHiZPyramid` returns `gpu.ErrUnsupported` on WebGL 2 and OpenGL ES devices that cannot draw to 32-bit float textures, instead of failing in `Build` (#PRNUM).
- `pkg/render3d`: `DynamicResolutionEASU` works on a device with a single color target, and `DynamicResolutionTAAU` returns `gpu.ErrUnsupported` there (#PRNUM).
- `pkg/gameui/gamewidget`: copy, cut, paste, undo, redo and select all in text fields and selectable labels, and the hex digits of `ColorPicker`, work on Cyrillic, Hebrew and similar keyboard layouts on Windows and the web (#PRNUM).
- The editor's hold-B peek, F to fit, V, fly-camera keys and shortcut capture work on Cyrillic, Hebrew and similar keyboard layouts on Windows and the web (#PRNUM).
