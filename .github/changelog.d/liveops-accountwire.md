### Added

- `game/pkg/online/accounts/accountwire`: the account wire types, `Secret`, `ServiceAudience` and error sentinels the account service and its game-side client share, as a standard-library-only package that `accounts` aliases (#4182).

### Changed

- `game/pkg/online/liveops`: the game-side client no longer links the account service's admin listener, audit log, health handlers or argon2 password hashing (#4182).
