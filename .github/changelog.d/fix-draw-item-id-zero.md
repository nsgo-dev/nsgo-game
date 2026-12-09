### Fixed

- `scenemodel`: draw item IDs from `Built.AppendDrawItems` and `Renderer` are never 0, so the first part of the first drawable gets LOD and visibility-range hysteresis and `render3d.Queue.Visible` tracking; `DrawItemID(di, pi)` now puts `di+1` in the high 32 bits, so decode IDs with `Built.Part` rather than `id>>32` (#3665).
