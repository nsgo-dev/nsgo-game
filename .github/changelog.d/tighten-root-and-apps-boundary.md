### Changed

- `game/cmd/accountsd`, `game/cmd/analyticsd`, `game/cmd/cloudsaved`, `game/cmd/economyd`, `game/cmd/leaderboardd`: move all five standalone service daemons to `apps/` (`game/apps/accountsd`, `game/apps/analyticsd`, `game/apps/cloudsaved`, `game/apps/economyd`, `game/apps/leaderboardd`) so `cmd/` holds only CLI binaries (`game`, `nsgo-game`), move `changelog.d/` into `.github/changelog.d/`, and remove the redundant root `.claude/` symlink.
