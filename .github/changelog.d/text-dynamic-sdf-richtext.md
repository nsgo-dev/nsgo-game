### Added

- `game/text`: add `DynamicSDFFont` (`NewDynamicSDFFont`, `DynamicSDFConfig`, `AddFallback`, `PageRevision`, `PageImageSource`) for pure-Go lazy TTF/OTF SDF glyph rasterization into bounded multi-page atlases with kerning, fallback chains, Arabic presentation-form shaping, deterministic LRU page eviction, and concurrent safety (#4360).
- `game/text`: add `SDFFont`, `SDFBoldFont`, `SDFItalicFont`, `SDFBoldItalicFont`, `SDFSize`, and `SDFPixelScale` to `RichOptions` with full `LayoutRichSDF`, `DrawRich`, `MeasureRich`, and `Typewriter.Draw` / `Typewriter.DrawSDF` support for pre-baked `*SDFFont` and `*DynamicSDFFont` (#4360).

### Changed

- `game/scenemodel`: migrate `label3d` runtime TTF/OTF SDF atlas generation in `pkg/scenemodel/billboards3d.go` to `text.NewDynamicSDFFont`, removing the private SDF packer (#4360).
