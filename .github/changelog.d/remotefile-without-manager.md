### Added

- `pkg/assets/remotefile`: the manifest, verified downloads and caches of `pkg/assets/remote` in a package of its own, for programs that show the files without an `assets.Manager`. It does not link `pkg/assets` or the scene, tilemap and particle code it loads. `pkg/assets/remote` keeps its names as aliases of the same types and values (#5224).

### Changed

- `pkg/hostbridge`: `Bridge.WatchGroup` takes the new `LoadingGroup` interface (`Loaded`, `Total`, `Done`) instead of `*assets.Group`, so importing the bridge no longer links `pkg/assets`. Calls that pass an `*assets.Group` compile unchanged; code that stores the method as a `func(*assets.Group)` does not (#5224).
- `pkg/assets/remote`: its loader, manifest, cache and store types are now aliases of the types in `pkg/assets/remotefile`. Code that uses them compiles unchanged (#5224).
