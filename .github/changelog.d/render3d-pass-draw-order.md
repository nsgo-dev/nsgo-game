### Added

- `pkg/scene3d`, `pkg/render3d`, `pkg/scenemodel`: add `Node.RenderOrder` / `DrawItem.RenderOrder`, `Queue.OpaqueSort` / `Queue.TransparentSort` custom sort hooks, decoupled `CameraView.Scissor` and unambiguous transparent-black/reversed-Z/depth/stencil pass controls on `ViewportRenderer`, plus `Renderer.SetOverrideMaterial`, `SetViewportRect`, and `SetScissorRect` (#4277).
