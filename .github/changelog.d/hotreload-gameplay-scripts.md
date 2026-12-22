### Added

- `game/sceneformat`, `game/modding`, `game/tooling/hotreload`, `game dev`: attach schema-validated `.ts`/`.tsx`/`.js` gameplay scripts (`script` component) to scene objects and prefabs with typed props, per-entity lifecycle hooks, and live hot-reload state handoff (`onSaveState`/`onRestoreState`) (#4429).
- `game/sceneformat`: bind gameplay scripts in `SpawnConnectedWith` and in streamed scenes through `StreamerConfig.Scripts` (#4429).
