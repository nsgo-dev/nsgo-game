### Added

- `scenemodel`: `RenderImage` renders a camera's `dof` (depth of field) on both its direct and HDR paths, refusing MSAA with it; `Camera.DepthOfField`, `Built.ActiveDepthOfField` and `PostTarget.ResolveTexture` let a caller that records its own passes apply it (#3238).
