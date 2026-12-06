### Added

- `game/text`: `AlignStart` and `AlignEnd` align each laid-out line to the start or end edge of its paragraph's base direction (left/right in LTR paragraphs, right/left in RTL paragraphs) across bitmap, SDF, world, platform, and rich text layouts (#1420).

### Changed

- `game/text`: `DirectionAuto` now resolves base direction per paragraph (UAX #9 rules P2/P3) rather than per wrapped line, so continuation lines of an RTL paragraph that start with Latin text, numbers, or punctuation keep the paragraph's RTL direction and alignment (#1420).

### Fixed

- `game/text`: bitmap and SDF `Font.Layout`, `Font.Measure`, and `Font.Draw` with explicit `DirectionLTR` now still reorder embedded right-to-left runs visually instead of bypassing bidi reordering (#1420).
