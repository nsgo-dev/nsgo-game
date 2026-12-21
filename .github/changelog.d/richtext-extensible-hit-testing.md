### Added

- `pkg/text`: add `ParseRichWith` with `ParseRichOptions.CustomEffects`, built-in `[rainbow]`, `[pulse]`, `[bgcolor=...]`, per-paragraph `[left]`/`[center]`/`[right]`, `[indent]`, `[ul]`/`[ol]`/`[li]`, `[table=cols]`/`[cell]`, SDF rich layout (`LayoutRichSDF`/`DrawRichSDF`), and `RichLayout` hit-testing (`LinkBounds`, `LinkAt`, `GlyphAt`, `CaretAt`, `SelectionBounds`) (#4361).
- `pkg/gameui`: upgrade `RichLabel` with width-constrained wrapped measurement inside `VBox`/`Scroll`, full rendering options (`Icons`, `Elapsed`, `Align`, `Wrap`, `Overrun`, `MaxLines`, `Effects`, `BitmapFont`, `SDFFont`), per-link pointer hit-testing and `OnLinkHover`, keyboard link cycling via `FocusedLink`, and `Selectable` grapheme drag-selection with Ctrl/Cmd+C clipboard copy (#4361).

### Fixed

- `pkg/gameui`: clicking distinct links or non-link regions in a multi-link `RichLabel` no longer always activates link `0` (#4361).
