### Added

- `game/pkg/gameplugin`, `game/pkg/modding`, `game/pkg/modding/modsurface`: add declarative `ModCapabilities`, `ModModules`, `ModEvents`, `ModPrefabs`, and `ModState` fields on `gameplugin.Plugin` and `Host.ModSurface` (`gameplugin.ModSurface`, implemented by `*modding.Surface`) with atomic pre-flight conflict checks and `Surface.Validate` staging during `gameplugin.Install`, where a plugin `ModModules` entry binds a same-named `Surface.Modules` spec when it requires the spec's capabilities and registers its exports (#4430).

### Changed

- `game/pkg/modding`: re-export `HostCapability`, `ModModule`, `FieldSpec`, `EventSpec`, `PrefabSpec`, and `StateKeySpec` as type aliases of `game/pkg/modding/modsurface` so `game/pkg/gameplugin` can accept modding contributions without linking `game/pkg/modding` into release builds without modding (#4430).
