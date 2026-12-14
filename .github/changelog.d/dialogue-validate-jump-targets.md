### Added

- `dialogue`: `Script.Jumps` returns every `<<jump>>` as a `JumpRef` in source order (#3936).

### Changed

- `dialogue`: `ParseYarn` validates `<<jump>>` targets against the script's nodes at parse time with a line-numbered `*loaderr.Error` wrapping `ErrUnknownNode`, and `game check` flags unknown jump targets in `.yarn` files (#3936).
