### Added

- `sceneformat`, `scenemodel`, `world3d/csg`: a `box`, `sphere`, `cylinder`, `cone` or `capsule` CSG primitive takes `shell: {thickness, open}`, which hollows it to a wall `thickness` thick along every face normal, with the `top` and/or `bottom` cap removed, so a cup, pipe or room no longer needs a smaller copy subtracted by hand; `game check` reports an unsupported shape, a thickness that leaves no inner solid, and unknown, repeated or impossible `open` entries with file and line, and `csg.Solid.ConvexShell` does the same in code (#3210).
