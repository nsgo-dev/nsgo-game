### Added

- `game/pkg/a11y/flash`: a photosensitivity analyzer outside test code, with WCAG 2.2 red flashes in CIE 1976 u'v', TV and desktop (10-degree field) area presets, a configurable area limit, grid and frame durations, looping, BT.1702 regular stripe patterns and every failing window reported (#4147).
- `game/pkg/a11y`: `RelativeLuminance` and `SRGBToLinear` export the WCAG luminance helpers `ContrastRatio` and the flash analyzer share (#4147).
- `game/cmd/game`: `game check flashes` gains `-viewing`, `-area`, `-grid` and `-red` flags for the area limit, grid and red flash definition (#4147).

### Changed

- `game/pkg/gametest`: `AnalyzePhotosensitivity` and `Photosensitivity` run `a11y/flash`, with `PhotosensitivityOptions` an alias of `flash.Options`; they report every failing window with its flash count and area, follow WCAG 2.2's red flash definition, fail flashes and patterns over more than 25% of the frame instead of 20% or more, find regular stripe patterns at a 0.1 luminance contrast instead of a 0.5 step between neighbours, and report frames of another size and invalid options as `error` failures (#4147).
