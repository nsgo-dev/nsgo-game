### Added

- `rhythm`: a versioned note chart file (`*.chart.yaml`) naming its beat map, with `Chart`, `Note` (hold notes through `length`), `ParseChart`, `EncodeChart`, `Chart.ValidatePlay` for a game's lanes and end beat, located load errors and the schema `https://nsgo.games/schemas/chart.v1.json` (#4141).

### Changed

- `template/rhythm`: each chart is a `rhythm` chart file in `songs/` that `songs.yaml` lists under the song's `charts`, so a chart a tool writes plays without editing; levels go up to 99 (#4141).
