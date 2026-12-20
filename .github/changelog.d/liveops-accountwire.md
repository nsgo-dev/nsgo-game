### Added

- `game/pkg/online/accounts/accountwire`: the account wire types, `Secret`, `ServiceAudience` and error sentinels the account service and its game-side client share, as a standard-library-only package that `accounts` aliases (#4182).

### Changed

- `game/pkg/online/accounts`: `Account`, `Identity`, `Profile`, `RealName`, `RealNameStatus`, `Secret`, `Suspension` and `SuspendedError` are aliases of their `accountwire` types, so the signatures that use them, in `game/pkg/online/accounts/sqlstore` and `game/pkg/online/social` too, now name `accountwire` (#4182).
- `game/pkg/online/liveops`: the game-side client no longer links the account service's admin listener, audit log, health handlers or argon2 password hashing (#4182).
