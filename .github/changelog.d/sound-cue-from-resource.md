### Added

- `game/resource`: `Sound.LoadCue` loads a `.sound.yaml` file into a ready `sound.Cue` in one call, and `Sound.NewCue`, `Sound.CueOptions`, `Sound.CueSeed` and `Sound.BusName` expose the same mapping; an optional `seed` field fixes the variant sequence (#4243).
- `game/sound`: `CueOptions.Limit` caps the voices of all a cue's variants together, with `Cue.SetEffect`, `Cue.JoinLimit`, `Cue.Limit` and `Cue.Close`, and `CueOptions.Sequential` picks clips in order (#4243).

### Fixed

- `game/resource`, `game/animclip`: a sound file's `limit` caps the whole sound instead of each variant, so four variants with `limit: 4` play at most four voices, and animation clip sound keys no longer play every run's variants in the same order (#4243).
