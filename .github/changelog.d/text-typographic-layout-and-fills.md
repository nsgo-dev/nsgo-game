### Added

- `pkg/text`: add `AlignJustify` (with spaceless CJK inter-character fallback and `[justify]` rich tag), 2D `FitToBox`/`MaxHeight`/`MinScale` auto-shrink with `Overrun` fallback, `TabWidth`/`TabStops` tab expansion, multi-stop `TextGradient` fills, and `WritingVerticalRL` vertical CJK column layout across BMFont, SDF, platform, and rich text (#4364).
- `pkg/gameui`: add `MaxHeight`, `FitToBox`, and `MinScale` auto-shrink support to `Label`, `Button`, `RichLabel`, and `TextDrawParams` (#4364).
