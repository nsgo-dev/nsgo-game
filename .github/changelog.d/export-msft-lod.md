### Added

- `pkg/scenemodel`: `ExportOptions.LODFormat` set to `LODFormatMSFT` makes `ExportGLB` write coarser LOD levels as `MSFT_lod` alternates outside the scene with their screen-ratio thresholds, so they load back unchanged and viewers without the extension draw the finest level only (#5166).
