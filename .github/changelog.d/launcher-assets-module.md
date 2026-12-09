### Changed

- `game/pkg/launcher`: the launcher's covers and built-in Kiln example scenes ship in the `github.com/nsgo-dev/game/pkg/launcher/launcherassets` module, which the game module requires, so downloads of the game module no longer carry them; every third-party example model comes with its license and a credit in its `CREDITS.md` (#3824).

### Removed

- `game/pkg/launcher`: the Battle-Damaged Helmet Kiln example, whose model is licensed for non-commercial use only, is replaced by the Sci-Fi Helmet example on a CC0 model (#3824).
