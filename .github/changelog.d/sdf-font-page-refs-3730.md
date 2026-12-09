### Fixed

- `game/pkg/tooling/refs`: the page images of a `.fnt` or `.json` signed-distance-field font that a `label3d.font` names are references (`FieldFontPage`, read as `KindSDFFont`). `game check` reports a missing BMFont page at the line of the font that names it, and `game mv` of the font or a page rewrites the page path in the font, relative to it. An msdf-atlas-gen font's page, the font's name with `.png`, is reported missing against the font file, and `game mv` refuses to move that font or page without the other (#3730).
