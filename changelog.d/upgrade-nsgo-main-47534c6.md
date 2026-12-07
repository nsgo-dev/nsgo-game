### Changed

- The game layer, the tools module, every project template and the sample games build against NSGo main at `47534c6bea8c` (`v0.5.1-nightly.20261207.0.20261207204726-47534c6bea8c`), picking up `RenderPass.DrawIndirect` / `DrawIndexedIndirect`, Kage `ShaderEffect` / `ScreenEffect` auxiliary image and error callbacks, reused `DrawVertices` buffers, ordered GPU copies, depth-only shadow pipelines, `nsgotest` payment stubs, and Apple canvas accessibility caching. Every template pins `github.com/nsgo-dev/game` at `v0.4.0-rc.3.0.20261207234819-9d0963f0eb1b` until the next release repins them.
- `pkg/modding`, `pkg/editor/scriptplugin`, and `pkg/tooling/library` import `github.com/nsgo-dev/nsgo-tsx` (`v0.0.0-20261205090129-81e17f4b736d`) following NSGo's extraction of the `tsx` packages out of the core module (`nsgo-dev/nsgo#3157`).
- `pkg/gametest` and `pkg/skeletal` tests read recorded mesh vertices through `driver.DrawDriver.MeshVertices(&op)` following NSGo's vertex-buffer reuse change (`nsgo-dev/nsgo#3295`).
- The embedded operator console build and i18n catalog (`pkg/online/admin/console`) are regenerated for the new NSGo version.
