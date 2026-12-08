### Added

- `pkg/cutscene`: clip `easing` accepts every named `resource.Interp` ease except `bezier` (`smooth`, `step`, and `sine`, `quad`, `cubic`, `expo`, `back`, `bounce` and `elastic` with `_in`, `_out` or `_in_out`), on camera, actor, animation, IK, aim and custom clips. Overshooting eases carry positions and angles past their end values, while paths, FOV, 2D zoom and `move3d` scale are held to valid values; `cutscene.v2.json` lists the new names and the editor's clip inspector sets them from a **More** menu (#3257).
