### Added

- `pkg/tooling/refs`: scan package-level Go `//go:embed` directives (`FieldGoEmbed`) so assets embedded directly from Go source files are recognized by `Project.UsedBy` and excluded from false-positive `Project.UnreferencedAssets` ("Not used") badges in the editor's Asset Drawer.

### Fixed

- `pkg/editor`: unified Assets mode inside `editorDockView` (`ui.DockArea`) so toggling between Scene and Assets keeps identical dock chrome, tab bars, panel widths, and segmented-switch coordinates without tearing down the viewport or jumping vertically.
- `pkg/editor`: cleaned up Assets mode and 3D viewport chrome — hide 2D-only camera and sprite-drop captions in 3D view, place the 2D Assets drop hint at the top-right clear of the bottom bar, collapse secondary 3D editing overlays (`view3d-help`, overlay legend, bottom bar, Place bar, render stats, and orbit step buttons) while browsing in the compact Assets preview strip, avoid repeating the badge label as the asset card subtitle, and tighten the Assets drop-zone hint so the Chinese copy stays on a single line.
