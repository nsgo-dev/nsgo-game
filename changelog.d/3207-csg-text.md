### Added

- `game/world3d/csg`: `csg.Text` extrudes a string's glyph outlines, holes included, from any TrueType or OpenType font into a closed solid, with kerning, `left`/`center`/`right` alignment, multi-line text and line spacing; `csg.DefaultFont` returns Go Regular, `csg.CheckTextRunes` and `*csg.TextRuneError` report a character the font cannot draw, and text that flattens to more than 65,536 outline points returns `ErrComplexityLimit` (#3207).
- `game/sceneformat`: CSG nodes take `shape: text` with `text`, `font` (a project `.ttf` or `.otf` file, Go Regular when empty), `fontSize`, `align` and `lineSpacing`, reusing `depth` and `segments`; `scenemodel.Build` builds it, reading a project font through a `BytesResolver`, and its cache key covers every text field and the font file's bytes (#3207).
- `game/cmd/game`: `game check` reports a missing or unparsable CSG text font and a character the font has no glyph for, and `game mv` rewrites `csg.font` when the font moves (#3207).
