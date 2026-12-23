### Added

- `game/scene`: `HostOptions.CanvasElementsHidden` hides the canvases `Manager.View` draws 2D scenes on from assistive technology (`aria-hidden` on the web) while `HostOptions.Children` stay accessible (#4959).

### Changed

- `game/scene`: the transition overlay canvas of `Manager.View` is hidden from assistive technology instead of being reported as an unlabelled image (#4959).
