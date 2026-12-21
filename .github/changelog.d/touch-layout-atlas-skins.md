### Added

- `game/input`: a touch layout's controls take a `skin` of sprite atlas regions per state, and the layout an `atlas` path; once `TouchControls.SetSkinRegions` resolves them, `Draw` draws the regions in place of the vector shapes (#4161).
- `game/input`: `TouchControls.DrawNodes` names the controls for assistive technology without drawing them, for a game that draws its own controls (#4161).

### Changed

- `game/input`: a touch button naming an icon no one registered no longer fails the layout; it draws its text, or its label, and `TouchControls.Warnings` reports it (#4161).
