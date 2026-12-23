### Fixed

- `gameui/gamewidget`, `scenemodel`: a hardware `SubViewport3D` draws with the swapchain's sample count from `gpu.Device.SurfaceSampleCount` instead of re-deriving it, so its pipelines always fit the swapchain pass (nsgo-dev/nsgo#5259, #4884).
- Templates: `game new` projects pin the game layer to the NSGo main bump as merged on main instead of its pre-merge commit (#4884).
