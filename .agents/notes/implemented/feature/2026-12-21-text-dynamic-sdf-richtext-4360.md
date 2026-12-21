# Agent Note: Dynamic runtime TTF/OTF SDF font atlas and SDFFont rich-text support

Status: implemented

## Problem

`pkg/text` could only load offline-baked `SDFFont` atlases (`msdf-atlas-gen` JSON or BMFont with `distanceField`), forcing `pkg/scenemodel/billboards3d.go` to maintain a private one-off `generateSDFFont` packer that rebuilt a whole atlas per label string and preventing games from rendering CJK, Arabic, or user-generated text with zoom-independent SDF fonts without shipping massive pre-baked atlases. In parallel, `RichOptions`, `DrawRich`, `MeasureRich`, and `Typewriter.Draw` only dispatched to bitmap `*Font` or `*PlatformStyle`, and `LayoutRichSDF` lacked SDF size targeting, pixel scale, and bold/italic SDF variant fonts.

This builds on [scenemodel label3d/sprite3d](2026-12-09-scenemodel-label3d-sprite3d-3703.md) (replacing its private `generateSDFFont`) and [extensible rich text](2026-12-21-richtext-extensible-hit-testing.md).

## Decision

### `DynamicSDFFont` and shared `*SDFFont` backing (`pkg/text/sdf_dynamic.go`)

- `NewDynamicSDFFont(fontData []byte, cfg DynamicSDFConfig)` parses TTF/OTF bytes with `golang.org/x/image/font/sfnt` and `opentype` (already in `go.mod`, pure Go) and lazily rasterizes missing runes via `GenerateSDF` into square single-channel SDF pages (`FieldSDF`, `DistanceRange = 2 * Spread`).
- `DynamicSDFConfig` defaults non-positive values (`GlyphSize: 48`, `Spread: 8`, `PageSize: 512`, `MaxPages: 4`) and clamps upper bounds (`MaxDynamicSDFGlyphSize: 512`, `MaxDynamicSDFSpread: 64`, `MaxDynamicSDFPageSize: 2048`, `MaxDynamicSDFMaxPages: 64`) to prevent OOM.
- Glyphs pack deterministically via a best-height-fit shelf packer with a 1px outside gutter when space allows. Oversized glyphs whose padded bounds exceed `PageSize` are proportionally downsampled (or stored advance-only when `2*Spread >= PageSize`) so eviction can never loop.
- When `MaxPages` is full, the page with the lowest monotonic `lastUsed` clock (tie-broken by lowest page ID) is evicted: its runes are deleted from `SDFFont.Glyphs`, its resolved CPU cache entries are purged, its pixels and shelves reset, its eviction generation `fieldPage.gen` increments (used by `glyphKey` so adding new glyphs to a page never thrashes unrelated CPU-cached glyphs), and both `PageRevision` and `PageImageSource` `Version` advance. Lightweight layout metrics persist in `DynamicSDFFont.metrics` across page eviction so `Measure`, `Layout`, `LayoutWorld`, and `LayoutRichSDF` never drop glyphs when a string exceeds `MaxPages`, while `Draw`, `DrawWorld`, `DrawLayout`, and `drawSDFRichLayout` resolve each glyph individually on demand (skipping cleanly if unresolvable) so every glyph renders without stale-atlas corruption.
- Fallback chains (`DynamicSDFConfig.Fallbacks` and `AddFallback`) align fallback glyph baselines to the primary font's `Base` and clear miss, `missingInSources`, kerning, and `.notdef` caches so newly added fallbacks immediately resolve prior misses.
- `ensureStringLocked` pre-populates `sfnt.Font.Kern` pairs via `findSourceForRuneLocked` (independent of atlas residency, so kerning survives page eviction and `Kerning` does not allocate atlas pages), soft-hyphen `'-'` for `U+00AD`, RTL BiDi mirrored paired brackets and the kerning pairs a reordered line meets in visual order (each paragraph's `visualLineDir` pairs plus reversed, mirrored logical pairs, also checked by `stringReadyRLocked`), vertical presentation forms for `WritingVerticalRL` (caching absent forms in `missingInSources` to preserve the `RLock` fast path), and Arabic presentation forms plus lam-alef ligatures for `shapeArabicForms`. `MissingRunes` queries `findSourceForRuneLocked` directly without rasterizing or evicting atlas pages, even when `FallbackNotdef` is enabled.
- `DynamicSDFFont.SDFFont()` exposes a `*SDFFont` carrying an unexported `dyn *DynamicSDFFont` back-reference so `*SDFFont` methods delegate through `df.mu` (and `SDFFont.cacheMu` protects CPU glyph resolution). Lock order is strictly `df.mu` (sorted by monotonic font `id` when multiple dynamic fonts participate in rich text) before `SDFFont.cacheMu`, preventing data races and deadlocks.

### Unified SDF rich text (`pkg/text/rich.go`, `pkg/text/rich_sdf.go`, `pkg/text/typewriter.go`)

- `RichOptions` gains `SDFFont`, `SDFBoldFont`, `SDFItalicFont`, `SDFBoldItalicFont`, `SDFSize`, and `SDFPixelScale`, and `RichPlacement` records its resolved `SDFFont *SDFFont`.
- `MeasureRich`, `DrawRich`, and `Typewriter.Draw` dispatch to SDF rich layout when bitmap `font == nil && opts.SDFFont != nil` (with `Typewriter.DrawSDF` available directly).
- `LayoutRichSDF` resolves `SDFSize / font.Size` into effective layout scale (preserving `FitToBox`), maps SDF bold/italic variants into `LayoutRich` while still clearing unrelated bitmap variants, locks and warms any dynamic SDF fonts involved (including `' '` on the base font whenever tabs appear), and records each placement's resolved `*SDFFont` so `drawSDFRichLayout` renders `[color]`, `[scale]`, `[b]`, `[i]`, `[outline]`, `[shadow]`, `[wave]`, `[shake]`, and `[icon]` from the exact variant atlas at `SDFPixelScale`.

### `pkg/scenemodel` migration (`pkg/scenemodel/billboards3d.go`, `pkg/scenemodel/renderer_billboards3d.go`)

- `loadLabelFont` replaces private `sdfGlyph` and `generateSDFFont` with `text.NewDynamicSDFFont` (`GlyphSize: 64`, `Spread: 8`) and `df.EnsureString(s)`, returning `df.SDFFont()` for `render3d.GPUSDFTextAtlas` with zero duplicate SDF packing code. `newLabelFont` sizes the page to the text like the old single atlas: it starts at the smallest power of two from 128 whose estimated cells hold the distinct characters and doubles until they fit on one page without eviction (`MaxPages: 8` for later text edits). At `MaxDynamicSDFPageSize` it allows `MaxDynamicSDFMaxPages` pages and fails Build if eviction still happens, so a fixed 512px page never costs a short label a 1 MiB texture and a long label never evicts glyphs its quads reference.
- `gpuLabel3D` tracks `pageRevs []uint64` and synchronizes pages in `prepareBillboards` after `lab.AppendQuads`, allocating GPU atlases/batches for newly grown pages and re-uploading any page whose `PageRevision` advanced (e.g., after live `Label3D.Doc.Text` updates).

## Alternatives considered

- **Make `DynamicSDFFont` an independent type unrelated to `*SDFFont`**: Keeping the types separate would avoid adding an unexported `dyn` hook and `cacheMu` to `SDFFont`, but every downstream API (`RichOptions`, `render3d.Label3D`, `render3d.NewGPUSDFTextAtlas`, `scenemodel.Label3D.Font`) already accepts `*SDFFont`. Having `DynamicSDFFont.SDFFont()` return a live `*SDFFont` view lets all 2D, rich-text, and 3D GPU paths work seamlessly without duplicating every API signature.
- **Rasterize a full-page SDF on every glyph addition (as `scenemodel`'s old `generateSDFFont` did)**: Computing `GenerateSDF` across an entire 512x512 page on every new rune is O(pageArea) per glyph and causes frame hitches during dialogue/chat. Computing `GenerateSDF` per padded glyph cell and blitting into the page is O(glyphArea) while producing the same distance field within each glyph's spread band.
- **Use a separate `RichOptions.DynamicSDFFont` field**: Adding parallel fields for dynamic regular/bold/italic fonts would double the `RichOptions` surface. Because `df.SDFFont()` carries the dynamic backing directly, one set of `SDF*` fields on `RichOptions` serves both pre-baked and dynamic SDF fonts uniformly.

## Consequences

- **Benefits**: Pure-Go runtime TTF/OTF SDF rendering with bounded memory, deterministic LRU eviction, kerning, multilingual fallbacks, and Arabic joining; full rich-text and typewriter tag parity for both pre-baked and dynamic SDF fonts; elimination of duplicate SDF rasterization/packing in `pkg/scenemodel`.
- **Costs**: `DynamicSDFFont` currently generates single-channel `FieldSDF` (not multi-channel MSDF) because `GenerateSDF` computes Euclidean SDF from rasterized alpha masks; `render3d.GPUSDFTextAtlas` uploads one page snapshot, so GPU callers must warm text before upload and recreate atlases when `PageRevision` / `PageImageSource` `Version` advance or `PageCount` grows (as `scenemodel`'s `syncLabel3DPages` does). `SDFFont` now embeds `cacheMu sync.Mutex` and must continue to be passed by pointer (never copied by value).
