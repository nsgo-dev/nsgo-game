# Agent Note: Bitmap and SDF fonts join Arabic through presentation forms

Status: implemented

## Problem

Bitmap and SDF fonts look up one glyph per rune (`Font.Glyphs`), so Arabic drawn with them came out as a row of isolated letters even after the bidi reordering of [Grapheme-safe rich text and RTL ordering](2026-11-29-rich-text-graphemes-rtl.md) put them in the right order (#1420). Platform text was fixed in [Rich platform text shaped by runs](2026-12-03-rich-platform-shaped-runs-1420.md); a game that ships a baked font for its dialogue still drew Arabic unjoined, and `game assets` baked only the characters the text holds, which are the letters' base forms.

## Decision

Bitmap and SDF text joins Arabic by rewriting each wrapped line into the presentation forms Unicode encodes for its letters, and `game assets` bakes those forms.

- `pkg/text/arabic_forms.go` holds the table of each letter's isolated, final, initial and medial forms, taken from the single-character `<isolated>`, `<final>`, `<initial>` and `<medial>` decompositions in UnicodeData.txt (Unicode 17; 76 letters, Arabic Presentation Forms-A and -B), and the four lam-alef ligatures. `TestArabicPresentationFormsDecomposeToTheirLetter` checks every entry against `golang.org/x/text/unicode/norm`.
- `shapeArabicForms` runs on one wrapped line in logical order, before `visualOrderLine` or `reorderRichLine`. Marks and format characters (Mn, Me, Cf) are transparent, tatweel and U+200D join both sides, U+200C and every other character break joining. A letter joins a neighbor only when both connect toward each other; the form follows from which sides join, and a lam right before an alef becomes the ligature (isolated or final) when the font has it.
- A letter whose final, initial or medial forms the font lacks is treated as non-joining and keeps its base rune, and its neighbors draw as if it were absent from the join, so no letter reaches toward one that does not reach back. A font with no forms draws exactly as before.
- Wrapping measures lines with their letters joined (`Font.measureLogicalLine`, `measureJoined` in `LayoutRich`), and each wrapped line is shaped on its own, so the last letter of a line draws unjoined.
- In `LayoutRich`, the form replaces the token's `Rune`, per token font (bold and italic fonts are checked separately), and letters join across style tags. The alef a ligature absorbs keeps its token and reveal index but is marked `ligated` and draws nothing; the ligature is placed at the lam's index. `GlyphPlacement.Rune` and `RichPlacement.Rune`/`Text` hold the form drawn.
- `text.ArabicPresentationForms(chars)` returns the forms a font needs for `chars`, each with its letters and the sides it joins. `bakeFont` (`pkg/tooling/assetbuild`) bakes them for every baked letter: from the cmap when the font maps the form, otherwise by shaping the letters with U+200D on the joined sides through `go-text/typesetting`'s HarfBuzz port and rasterizing the glyphs it returns as one, positioned as shaping places them (`font_arabic.go`). A form the font has neither way is a build warning, and so is a joined form or ligature that shaping gives only the letters' own glyphs, as a font without GSUB does: baking those would have neighbors connect toward a letter that does not connect back. Glyphs are written sorted by rune, so the output stays deterministic.

## Alternatives considered

- **Shape whole lines with HarfBuzz at runtime and draw glyph IDs**: real shaping for every script. Rejected because a baked BMFont is keyed by character, not glyph ID, and has no GSUB or GPOS; it would mean a new font format and carrying the TTF at runtime, which is what platform text is for.
- **Require fonts to map the presentation forms in their cmap**: simplest bake. Rejected because many current Arabic fonts reach their joined forms only through GSUB, and a font that silently bakes unjoined letters is the failure the issue describes.
- **Fall back per form (draw an initial form when the medial is missing)**: keeps more letters joined in a partial font. Rejected because the neighbor would still connect toward a letter whose glyph does not connect back; treating the letter as non-joining is consistent on both sides.
- **Generate the table at init from `golang.org/x/text`**: no hand-kept data. Rejected because `norm` exposes decompositions but not their `<initial>`/`<medial>` tags, and `go-text/typesetting` keeps its table internal; the committed table is checked against `norm` instead.
- **Ligate lam-alef across marks between them**: matches some fonts' GSUB. Rejected because the ligature has no anchor for the mark, so a mark between lam and alef keeps them as two joined letters.

## Consequences

- Arabic, Persian and Urdu letters that Unicode has presentation forms for draw joined with baked bitmap fonts and with SDF fonts whose atlas holds the forms; other joining scripts (Syriac, N'Ko) and syllable-shaping scripts (Devanagari, Thai) still need platform text.
- A font baked with Arabic characters is larger: up to four forms per letter plus the ligatures, and kerning is computed over every baked pair, so baking takes longer for big Arabic character sets.
- `Rune` in bitmap placements may be a presentation form, and a ligated alef has no placement; code that matched placement runes against the source text must map forms back (`norm.NFKC`).
- `pkg/tooling/assetbuild/testdata/arabic/NotoSansArabic-subset.ttf` (6 KB, OFL, license beside it) covers both bake paths: beh's forms come from its cmap, the other letters' and the ligature from GSUB.
- Per-paragraph `DirectionAuto` and `AlignStart`/`AlignEnd` alignment were completed in [Per-paragraph auto direction and logical start/end alignment](2026-12-06-paragraph-direction-and-logical-align-1420.md); only GUI before/after screenshots of Arabic and Hindi dialogue boxes remain for #1420.
