### Fixed

- `game/editor`, `game/pkg/launcher`, `game/pkg/online/liveops`, `game/cmd/game`: publish records, `agents.yaml`, MCP install files, `launcher.yaml`, queued crash reports, the news cache and files written by `game` commands are synced before they replace the previous file, so a crash cannot leave them empty, and on Windows the `game` commands wait for an editor reading the file instead of failing (#4181).

### Deprecated

- `game/pkg/online/liveops`: `NewsOptions.Now` has no effect; News no longer reads the clock (#4181).
