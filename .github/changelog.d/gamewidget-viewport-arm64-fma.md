### Fixed

- `game/gameui`: prevent arm64 fused multiply-add contraction in `Viewport.Rect` and `pkg/gameui/gamewidget` so exact-fit viewports keep a zero origin without spurious `Translate` draw ops, and extend `internal/detmath`'s arm64 FMA disassembly guard to `pkg/gameui` and `pkg/gameui/gamewidget` (#4320).
