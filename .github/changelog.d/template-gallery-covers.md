### Added

- Templates: `starter`, `fighting2d`, `platformer2d`, `roguelike2d`, `rpg2d`, `rts2d`, `shmup2d`, `tap2d` and `towerdefense2d` ship a gallery cover captured from their own deterministic run by a `gallery` shot in `store/capture.yaml`, shown on the editor Start Screen and the website showcase; a `gallery`-tagged `TestGalleryCover` reproduces each one and CI fails when a template no longer draws its cover (#1962).
- `game/tooling/storecapture/capturetest`: `AssertGalleryCover` renders a project's `gallery` shot with a game that draws through its own code and compares it with the committed cover within `GalleryTolerance` (#1962).

### Changed

- `game/tooling/storecapture`: a capture plan's shot may leave out `scene`, for a game that draws through its own code; `Render` draws such a shot only with `WithCapture` and passes a nil scene to its `CaptureFunc` and `StepFunc` (#1962).
