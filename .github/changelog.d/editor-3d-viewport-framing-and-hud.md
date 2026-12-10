### Fixed

- `pkg/editor`: framed newly opened 3D scenes (and `ResetView3D`) from their active 3D scene camera or 3D geometry bounds instead of starting 240 units away, removed the legacy 60-unit minimum distance clamp in `FrameSelection` for meter-scale 3D objects, hid unselected placeholder wireframes on pure 3D group container nodes in GPU mode, refreshed live 3D render stats on camera changes, and prevented 3D viewport HUD bars and status bar text from overlapping.
