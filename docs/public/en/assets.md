---
title: assets
description: Load images, sounds and models in groups with progress, and stream them when needed.
group: Core Concepts
order: 26
---

For the trade-offs between `resources/`, embedded startup files and first-load groups, see [Small downloads and fast starts](small-downloads.md).

`game/assets` loads sprite atlases, sounds, images, raw bytes, and custom game data asynchronously off the engine goroutine, organizes them into per-scene groups with reactive progress signals, releases them cleanly when a scene ends, and provides a ready-made `LoadingScreen` component.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/assets"
```

All `Manager` and `Group` methods run on the engine goroutine; file reading and parsing run in background goroutines and post results back via `core.Scope.Post` so animations and `gameloop.Loop` never hitch.

An asset groups manifest is a versioned `assets/groups.yaml` file. `assets.ParseGroups` and `assets.EncodeGroups` validate and round-trip groups whose relative include and exclude globs select built assets and whose labels let a game request a logical set. The parser refuses unknown fields, duplicate group names, a label repeated within a group, and globs that are malformed or not clean relative paths inside the assets folder; groups may share labels. A glob matches each path element as `path.Match` does, and a `**` element matches any number of folders.

`Manager.LoadGroupsFile(f, fsys)` lists the built assets folder `fsys` and registers one `Group` per manifest group, holding each file it selects as raw bytes addressed `asset:<path>` (`Group.Bytes`, `Manager.Bytes`). Where the assets cannot be listed, such as on the web, `LoadGroupsFileURIs(f, genassets.All)` takes the generated asset package's list; that package also embeds the manifest as `GroupsYAML`, and `go tool game assets` fails when one of its globs matches no asset. A glob that matches no built asset, or a group whose excludes leave it empty, fails registration with the group's name. `Manager.LoadLabel` loads every group with a label as a `GroupSet` with combined `Progress`, `Done` and `Err`. A group two loaded labels share loads once and stays until the last `GroupSet.Release`, and a file two groups select is read once and shared:

```go
f, err := assets.ParseGroups([]byte(genassets.GroupsYAML))
if err == nil {
	err = mgr.LoadGroupsFileURIs(f, genassets.All)
}
level1 := mgr.LoadLabel("level1", func(err error) { /* start the level */ })
// When the level ends:
level1.Release()
```

## Creating a Manager and defining groups

Create a `Manager` bound to a `*core.Scope` (typically your root game component's scope). With no options, `"asset:"` URIs resolve the same app `resources/` files that images (`core.Src("asset:...")`) and sounds (`audio.Source{URI: "asset:..."}`) resolve on every target, through `core.Scope.ReadAsset` (fetched on demand on the web without embedding them in the binary):

```go
mgr := assets.NewManager(cx)

// Register a scene's assets as a named group (all loaded from resources/)
level1 := mgr.Group("level1").
	AddAtlas("hero", "asset:hero.json", core.Src("asset:hero.png")).
	AddSound("jump", audio.Source{URI: "asset:sounds/jump.wav"}).
	AddImage("bg", core.Src("asset:bg.png")).
	AddCustom("map", "asset:maps/level1.tmj", parseMap, nil)
```

Pass `assets.WithFS(fsys)` to override `"asset:"` byte reads with an `embed.FS` or `os.DirFS` (for example small startup assets embedded in the binary, or `os.DirFS(hotreload.DevAssetsDir())` under `game dev`), or `assets.WithReadAsset(fn)` for custom storage. Keep bulk runtime assets in `resources/` rather than `//go:embed`: embedded files are compiled into the binary, so on the web they download before the first frame and stay in memory for the whole session, whereas `resources/` files load on demand and release when their group ends.

Chainable builders on `*Group`:

| Method | What it loads |
| --- | --- |
| `AddAtlas(name, jsonURI, img)` | Reads & parses `sprite.LoadAtlas` off-thread, and prefetches `img` when URI-backed. Resolves `name@<s>x` when `WithAtlasScale` / `SetAtlasScale` requests a reduced scale and the variant exists, falling back to the full atlas. |
| `AddSound(name, src)` | Decodes a short sound via `audio.LoadSound`. |
| `AddImage(name, src)` | Prefetches a URI-backed `core.ImageSource` through `core.Scope`'s image loader. |
| `AddBytes(name, uri)` | Reads raw bytes from `uri` off-thread. |
| `AddCustom(name, uri, parse, release)` | Reads `uri` and parses it off-thread; invokes `release(val)` on group release or cancellation. |
| `AddCustomLoader(name, uri, load, release)` | Same as `AddCustom`, passing a cancellable `context.Context` to `load`. |
| `AddCustomSized(name, uri, parse, release)` | Same as `AddCustom`, with `parse` also returning the decoded value's memory size in bytes for `WithMemoryTracker`. |
| `AddScene(name, path, scenes)` | Parses and resolves a YAML scene file off-thread, adds all of its dependencies (`sceneformat.Dependencies`) to the group so progress counts them, loads them off-thread, and builds the `*sceneformat.BuiltScene` on the engine goroutine with no synchronous file reads. |
| `AddStepped(name, uri, load, release)` | Reads `uri` and advances `load`'s incremental `Stepper` across time-budgeted steps (`WithStepBudget`, default `DefaultStepBudget`) so single-threaded targets such as `js/wasm` keep painting loading UI (for example, `render3d.StartLoadKTX2`). |
| `AddResource(name, path, lib)` | Reads and parses a YAML resource file (`resource.Parse`, built-in or plugin-registered) off-thread, stores or reuses it in `lib` on the engine goroutine, and retains it (`lib.Retain`) until the group is released. |

For one-off loads outside a group, `Manager` also exposes `LoadAtlas`, `LoadSound`, `LoadBytes`, and `LoadCustom`.

### Sharing one asset through handles

`LoadAtlas`, `LoadSound`, `LoadBytes` and `LoadCustom` hand the caller its own copy. When several systems use the same file, such as the player atlas or the HUD font, acquire it instead: every acquire of the same asset shares one load and one value, and the value is closed when the last handle is released.

```go
hero := mgr.AcquireAtlas("asset:sprites/hero.json", core.Src("asset:sprites/hero.png"), nil)
font := assets.AcquireCustom(mgr, "asset:fonts/pixel.fnt", parseFont, (*Font).Close, func(f *Font, err error) {
	// Runs on the engine goroutine once the font is ready, unless font.Release ran first.
})
defer hero.Release()
defer font.Release()

if hero.Done() {
	drawHero(hero.Value())
}
```

| Method | Shared by |
|---|---|
| `AcquireAtlas(jsonURI, img, done)` | The resolved JSON URI, the image source (its resolved URI, `Scales`, `Variants`, `Version` and `Size`) and the atlas scale in effect. An image with inline `Data`, `Pixels` or `Offscreen` content is not shared. |
| `AcquireSound(src, done)` | The resolved URI; a source with inline `Data` is not shared. Release the handle instead of calling `Close` on the sound. |
| `AcquireBytes(uri, done)` | The resolved URI. Every holder shares one slice, which must not be modified. |
| `AcquireCustom[T](m, uri, load, release, done)` | The resolved URI and `T`: acquiring the same file into the same type returns the value the first acquire parsed. A nil `load` reads `[]byte`. |

A `*Handle[T]` reports `Value`, `Done` and `Err`, which subscribe reactive computations like a group's progress does, and `Release`. Releasing the last handle while the asset is still loading cancels the read, and a result that arrives afterwards is closed instead of delivered. A failed load is not kept: the next acquire of the same asset loads it again. Disposing the Manager's scope closes every value still held, and acquiring from a disposed Manager returns a handle whose `Err` is `ErrManagerDisposed`.

Groups do not use handles yet: an asset listed in two groups is still loaded once per group.

## Loading, reactive progress, and reading assets

Start a group with `mgr.LoadGroup("level1", onDone)` or `level1.Load(onDone)`. Loading is idempotent: calling `Load` on an already-loaded group runs `onDone(nil)` immediately, and calling it while loading queues `onDone` onto the active load. Transient network errors retry per item with exponential backoff before failing the group (2 retries starting at 200 ms by default; configure or disable with `assets.WithRetry`). When a load fails for a non-budget reason, items that already loaded stay in memory so a subsequent `Load` (such as pressing **Retry**) loads only the missing items; call `Release` or `Reset` to discard them instead.

Pass `assets.WithSizes(genassets.Sizes)` (using the `Sizes` map `go tool game assets` / `pkg/tooling/manifest` writes beside `All`) so `Group.Progress()` weights items by expected byte size rather than file count; items listed in `remote.With`'s `remote.Manifest` are weighted automatically and stream byte updates during download. Items without a known size fall back to an average count weight so progress stays monotonic even in mixed groups.

Every status method on `*Group` is backed by a `core.Signal`, so reading them inside an NSGo view subscribes automatically:

- `g.Progress()` (`float64` in `[0, 1]`, byte-weighted when expected sizes are known)
- `g.BytesLoaded()` and `g.BytesTotal()` (`int64`, known bytes loaded and expected total; `0` when no expected sizes are registered)
- `g.Loaded()` and `g.Total()` (`int`)
- `g.Loading()`, `g.Done()` (`bool`), and `g.Err()` (`error`)

Once loaded, retrieve typed assets from the group or from `Manager` (which searches the most recently registered group holding `name`):

```go
heroAtlas, ok := mgr.Atlas("hero")
jumpSound, ok := mgr.Sound("jump")
bgImage, ok := mgr.Image("bg")
levelScene, ok := mgr.Scene("level1")
enemyMat, ok := assets.GroupResource[*resource.Material](level1, "enemyMat")
rawLevel, ok := mgr.Get("map")
```

For scene transitions with a loading screen, combine `Group.AddScene` with `scene.Manager.SwitchWhenLoaded` (see [Scene](scene.md#background-scene-loading-switchwhenloaded-and-reload)). Releasing the group with `mgr.ReleaseGroup("level1")` drops the built scene and all discovered dependencies, closes any loaded sounds, and cancels an in-flight scene load cleanly.

## Localized assets

Pass `assets.WithLocaleCatalog(cat)` (where `cat` satisfies `assets.LocaleCatalog`—`*l10n.AssetCatalog` implements it directly without coupling `pkg/assets` to `pkg/l10n`) or `assets.WithLocaleResolver(fn)` to resolve logical asset URIs to the active locale's variant at load time:

```go
cat := l10n.NewAssetCatalog("en")
_ = cat.LoadAssetManifestYAML(manifestYAML)

mgr := assets.NewManager(cx,
	assets.WithFS(fsys),
	assets.WithLocaleCatalog(cat),
)
mgr.Group("voice").AddBytes("intro", "asset:voice/intro.wav")
mgr.Group("shared").AddBytes("click", "asset:sfx/click.wav")
```

- Logical names preserve an `"asset:"` prefix when the resolved path carries no URI scheme, and fall back to the original URI when the catalog has no entry for a name.
- Both group loads (`AddBytes`, `AddImage`, `AddSound`, `AddAtlas`, `AddCustom`, `AddStepped`, `AddScene`) and one-off loads (`LoadBytes`, `LoadAtlas`, `LoadSound`, `LoadCustom`) resolve through the active locale.
- When `cat.SetLocale` or `cat.WatchLocale` switches locales, `Manager` reloads **only** the affected groups reported by `OnReload` that are currently loaded or loading, leaving unaffected loaded groups and idle groups untouched, and increments `Manager.Revision()` once a reloaded group finishes. Disposing the manager's scope unsubscribes automatically.

## Releasing groups

Release a scene's assets when leaving the scene with `mgr.ReleaseGroup("level1")` (or `level1.Release()`, or `mgr.ReleaseAll()`):

```go
mgr.ReleaseGroup("level1")
```

Releasing closes every loaded `*audio.Sound`, calls custom `release` hooks, releases every `AddResource` entry from its `*resource.Library` (dropping paths once no group retains them and no direct `Library.Load` holds them), drops atlas/image/byte references for garbage collection, cancels any in-flight load, and resets progress to `0` so the group can be loaded again later. Disposing `Manager`'s `cx` scope releases all groups automatically and discards late completions without leaking.

> Keeping decoded atlas images pinned outside NSGo's 64-source canvas cache is tracked in [nsgo#1127](https://github.com/nsgo-dev/nsgo/issues/1127).

## Scaled atlases

One build can ship an atlas at both full resolution and reduced scales (such as `actors.json`/`actors.png` and `actors@0.5x.json`/`actors@0.5x.png`, packed with [`scales: [1, 0.5]`](cli.md#assets) in `game.yaml`). Pass `assets.WithAtlasScale` to `NewManager`—for example wired to [`quality.Selector.AtlasScale`](quality.md#presets)—or call `Manager.SetAtlasScale(scale)`:

```go
mgr := assets.NewManager(cx,
	assets.WithAtlasScale(sel.AtlasScale),
)
mgr.Group("level1").
	AddAtlas("actors", "asset:atlases/actors.json", core.Src("asset:atlases/actors.png"))
```

When the callback returns a scale `s` in `(0, 1)`, `AddAtlas` and `LoadAtlas` try `name@<s>x.json` and `name@<s>x.png` first and fall back to the full atlas if the variant is not present (`fs.ErrNotExist`, `core.ErrAssetNotFound`, or HTTP 404). Because `sprite.LoadAtlas` divides packed frame rectangles by `meta.scale` and NSGo's `ImageSource.Density()` reads `@<s>x`, frame sizes, offsets, pivots, collision polygons, named points and nine-slice insets stay in the same game points while decoded RGBA memory drops to a quarter at `0.5`.

Changing the scale at run time does not hot-swap already-loaded groups; it takes effect the next time a group loads (after `ReleaseGroup` and `LoadGroup`).

## Tracking decoded asset memory

Pass a [`gamedebug.MemoryTracker`](gamedebug.md#tracking-asset-memory) to the manager to account for every successfully loaded group asset automatically, and optionally set an `OnBudget` callback:

```go
mem := debug.NewMemoryTracker()
mem.SetBudget("level1", 64<<20)
mem.SetTotalBudget(256 << 20)

mgr := assets.NewManager(cx,
	assets.WithMemoryTracker(mem),
	assets.WithOnBudget(func(group string, err error) {
		if group == "" {
			log.Printf("total asset memory budget: %v", err)
			return
		}
		log.Printf("%s asset memory budget: %v", group, err)
	}),
)
```

Atlases and images are tracked as decoded RGBA pixels (`width × height × 4`), using the atlas's `meta.size` (`PageWidth` and `PageHeight`) or the image header read during loading. Sounds use the decoded PCM estimate exposed by the current NSGo API (duration at 44.1 kHz, 16-bit stereo), counting only the current `*audio.Sound`: the sounds a hot reload replaced stay open until the group is released but are left out of the tracker, `Stats`, and the budgets, because NSGo shares one decoded buffer among sounds made from the same bytes and does not say which. Raw bytes use their exact length. Ordinary custom assets use `MemoryBytes() int64` when implemented, byte or string length when applicable, and otherwise the source length; use `AddCustomSized` when the parser knows the decoded size. Negative custom sizes are clamped to zero.

Repeated loads replace same-name entries rather than adding them again. `Reload`, `ReloadAsset`, and `ReloadGroup` update sizes after successful replacements. Non-budget group failures keep already-loaded assets (and their accounting) so retrying `Load` fetches only missing items; `Release`, `Reset`, manager disposal, and `*MemoryBudgetError` rejections untrack and release them. Failed reloads preserve the previous assets and their accounting. Calling `SetFS` with a different file system also untracks the group's currently loaded assets, while setting the one already mounted changes nothing; call `Release` and `Load` to load and account for assets from the new file system.

The budget callback fires once when a load or reload crosses a group budget or the total budget, and fires again only after usage returns within that budget and crosses it again. An empty group argument identifies the total budget. Crossing a budget never refuses a load; the debug overlay highlights the over-budget group and total. Tracking and callbacks compile to no-ops under `-tags release`.

## LoadingScreen

Drop `assets.LoadingScreen` (or `assets.LoadingView(cx, props)`) directly into your component tree to start loading a group on mount, render a reactive progress bar, and transition once ready:

```go
return assets.LoadingScreen{
	Manager: mgr,
	Group:   "level1",
	Text: assets.LoadingText{
		Title: "Loading Cavern",
	},
	OnReady: func() {
		stage.Set("play")
	},
	OnError: func(err error) {
		loadErr.Set(err)
	},
}
```

The default view handles pacing, localization, and recovery automatically:

- **Localization**: pass a partial or full `LoadingText` in `Text` (`Title`, `StillLoading`, `ErrorOffline`, `ErrorNotFound`, `ErrorOther`, `Retry`, `Details`, `HideDetails`); empty fields fall back to `DefaultLoadingText()`. `Title` on `LoadingScreen` / `LoadingScreenProps` still overrides `Text.Title` when set.
- **No flash on fast loads**: the default view waits `ShowDelay` (`DefaultLoadingShowDelay`, 300 ms; negative disables) before appearing, so fast loads finish without flashing a loading screen. Once shown, it stays visible for at least `MinDisplay` (`DefaultLoadingMinDisplay`, 300 ms; negative disables) before calling `OnReady`.
- **Stall feedback**: if no progress arrives for `StallAfter` (`DefaultLoadingStallAfter`, 5 s; negative disables) while visible, the view shows `Text.StillLoading` (`"Still loading…"`) until progress resumes.
- **Player-friendly errors and Retry**: on failure, the view appears immediately with a short classified message (offline, missing file, or general error) instead of a raw Go error, along with **Retry** (which calls `Group.Load` and keeps already-loaded items) and **Details** (which toggles the raw error text for troubleshooting).

Set `View: func(progress float64, err error) core.Node` on `LoadingScreen` (or `Render` on `LoadingScreenProps`) to replace the default progress UI with your own branded loading view.

## Reloading on save

Run the game with [`go tool game dev`](cli.md#dev) and start a watcher on the asset directory it names, and every atlas, image, raw-bytes, custom (glTF, KTX2, font), sound, and scene asset the manager has loaded changes in the running game within a second of its file being saved:

```go
var opts []assets.Option
if dir := hotreload.DevAssetsDir(); dir != "" {
	// Under game dev, read "asset:" URIs from the directory the watcher watches.
	opts = append(opts, assets.WithFS(os.DirFS(dir)))
}
mgr := assets.NewManager(cx, opts...)
w := hotreload.NewDevWatcher(cx) // nil outside game dev and in release builds
w.WatchAssets(mgr, func(path string, names []string, err error) {
	if err != nil {
		log.Printf("reload %s: %v", path, err)
	}
})
```

The watcher and the manager must see the same files: a `Manager` without `WithFS` reads `"asset:"` URIs from the app's packaged `resources/` through `core.Scope.ReadAsset`, so under `game dev` pass `assets.WithFS(os.DirFS(hotreload.DevAssetsDir()))`, the absolute path of the directory `game dev` watches, as above (this also lets `ReloadAsset` and `ReloadGroup` re-read edited files synchronously). `WatchAssets` passes each changed file under the directory to `Manager.Reload` as `"asset:<path>"` on the engine goroutine. An atlas whose JSON changed is parsed again, and one whose image changed draws the file's new bytes with the same frames; the `*sprite.Atlas` the group holds is updated in place, so code that kept the pointer draws the edit. Images show the new bytes and raw bytes are replaced. Custom assets (`AddCustom`, `AddCustomSized`, `AddCustomLoader`, `AddStepped`) re-run their loaders and dispose the replaced value via their release hook, file-backed sounds decode asynchronously through `audio.LoadSound` and swap in a new `*audio.Sound` (the previous one keeps playing and stays playable until the group is released, so fetch the sound again after `Revision` changes to hear the edit), and scenes (`AddScene`) re-resolve and rebuild their `*sceneformat.BuiltScene` whenever the scene, an inherited or instanced sub-scene, or any transitive dependency (tilemap, tileset, material, 2D or 3D particle emitter, particle effect or an emitter file it names, skeleton, model, atlas, image, or sound) changes. A scene reads its atlases through the group's reader (`SetFS`, `WithFS`, `WithReadAsset`, or a remote loader) when it has one and falls back on its resolver's `sceneformat.AssetResolver`, so an atlas file edit reaches the scene. Synchronous read, parse, or build errors keep the previous working asset active and report the error; an asynchronous `audio.LoadSound` decode error keeps the previous sound, leaves `Revision` unchanged, and goes to the `assets.WithOnReloadError` callback, since `Reload` has returned by then. An image that ships in several densities (`Scales`) reloads from the file the screen shows, such as `hero@2x.png` on a 2x screen; saving another density changes nothing until the screen shows it. A group mounted on a DLC pack with `SetFS` keeps the pack's copy of a file the pack has, so saving the base file does not change it. `Manager.Revision` counts the reloads that replaced something (including completed async sound swaps), so a `core.Canvas` that reads it in `Draw` draws again after each one; a game drawn every frame by `gameloop.Loop` needs nothing more.

For an atlas the game loads itself, such as one embedded with `go:embed`, `w.WatchAtlasFiles("sprites.json", "sprites.png", img, onReload)` delivers the atlas parsed from the saved files. For WGSL/Kage shaders and 3D shader materials, attach `hotreload.ShaderReloader` and `hotreload.MaterialReloader` with `w.WatchShaders` and `w.WatchMaterials`; see [Hot-reloading shaders and materials](render3d.md#hot-reloading-shaders-and-materials). `NewDevWatcher` returns nil when the game is not running under `game dev`, and a nil watcher's methods do nothing, so the calls can stay in the game; in release builds (`-tags release`) they compile to nothing.

## Downloadable packs (DLC)

Build a pack from the encoded asset directory with a versioned definition. The builder sorts paths, fixes ZIP timestamps, and uses `zip.Store` for already-compressed media extensions (`.ktx2`, `.png`, `.aac`, `.mp3`, `.glb`, and related formats), so repeated builds are byte-identical without recompressing media. Set `GAME_PACK_KEY` to an Ed25519 private key in hex or base64 to sign both each pack's archive digest and the canonical `catalog.json` document (`version`, monotonic `serial`, and every pack's `id`, `group`, `url`, `version`, build range, `size`, `sha256`, and `deltas`). Pass `-serial` to pin a catalog serial number; when omitted, `game dlc build` increments the existing `catalog.json` serial automatically. `game dlc diff base.zip target.zip` builds a verified entry-level `.delta.zip` patch that attaches to `catalog.json` and `manifest.json` so players on the base version download only changed files. `game dlc verify` checks either `catalog.json` or `manifest.json` along with the local archives, delta patches, hashes, and signatures before upload.

```yaml
version: 1
id: forest
group: forest
packVersion: 1.2.0
minBuild: 42
include: [levels/forest/**, music/forest/**]
exclude: ["**/*.psd"]
```

```sh
go tool game dlc build packs/forest.pack.yaml -root resources -out dist/packs -url https://cdn.example.com/packs/
go tool game dlc verify dist/packs/catalog.json -key "$GAME_PACK_PUBLIC_KEY"
```

`remote.NewDLCManager(remote.DLCOptions{...})` in `github.com/nsgo-dev/nsgo-game/pkg/assets/remote` fetches and verifies signed catalogs (`FetchCatalog`), checks which packs need downloading and how many bytes remain (`Updates`), downloads ZIP packs described by a `PackSpec` (from a `Catalog` or standalone manifest parsed with `ParsePackManifest`), resumes interrupted downloads with HTTP Range requests, verifies size, SHA-256 and Ed25519 signatures, caches packs in a `PackCache`, and prunes superseded versions (`Prune`). `Fetch` returns the verified pack as an `fs.FS`; `FetchGroup` also mounts it into an `assets.Group` and loads it. Keeping remote loading and DLC in `pkg/assets/remote` keeps core `pkg/assets` free of `net/http` and `crypto/tls` for games that only load bundled assets, and on the web `pkg/assets/remote` itself downloads through the browser's `fetch` without linking them, so `DLCOptions.HTTPClient` exists only on native targets.

```go
dlc := remote.NewDLCManager(remote.DLCOptions{
	AppBuild:  42,
	PublicKey: packPublicKey,
	Cache:     remote.NewDirPackCache(cacheDir),
	Storage:   cx.Storage(), // persists the last accepted catalog and serial
	Limits:    remote.PackLimits{MaxTotalBytes: 256 << 20},
})
catalog, err := dlc.FetchCatalog(ctx, "https://cdn.example.com/packs/catalog.json")
if err != nil {
	return err
}
var pendingBytes int64
for _, u := range dlc.Updates(catalog) {
	if !u.Cached {
		pendingBytes += u.DownloadBytes
	}
}
group, err := dlc.FetchGroup(ctx, mgr, catalog.Packs[0], registerAssets, onProgress)
if err != nil {
	return err
}
_, err = dlc.Prune(catalog)
```

- **Signed catalogs and rollback protection**: `FetchCatalog` parses the catalog with `ParseCatalog` (refusing unknown fields, duplicate keys, trailing data, unsupported versions, and a zero `serial`), verifies `Catalog.Signature` over `Catalog.CanonicalBytes()` against `PublicKey`, and refuses any catalog whose `Serial` is lower than the highest serial previously accepted (`ErrCatalogRollback`). The last accepted catalog is persisted through `CatalogStore` (`CoreCatalogStore` over `DLCOptions.Storage` by default, `NewFileCatalogStore` for files, or `NewMemoryCatalogStore` in memory). When the server is unreachable on startup, `FetchCatalog` falls back to the stored catalog after re-verifying its signature (`CachedCatalog` reads it directly); tampered responses, rollbacks, and HTTP error statuses never fall back to the cache.
- **Pending updates and download sizes**: `Updates(catalog)` inspects every pack compatible with `AppBuild` without modifying the cache, returning a `PackUpdate` with `Cached` (verified against size and SHA-256), `Delta` (set when a locally cached base pack matches one of `Spec.Deltas`), `PartialBytes` (resumable `.part` bytes already on disk), and `DownloadBytes` (remaining delta or full-pack bytes).
- **Incremental delta patches, throttling, and retries**: When `PackSpec.Deltas` lists a patch whose `BaseVersion` and `BaseSHA256` match a locally cached pack, `Fetch` downloads only the `.delta.zip` patch, reconstructs the byte-identical target archive via `ApplyPackDelta`, verifies size, SHA-256, Ed25519 signature, and ZIP limits, and falls back cleanly to downloading the full pack if the base or delta is missing or corrupted. Set `DLCOptions.BytesPerSecond` to cap download throughput with a shared token bucket, and `DLCOptions.Retries` / `RetryBackoff` to retry transient network failures and HTTP `429`/`5xx` responses with exponential backoff (honoring `Retry-After`) while preserving `.part` resume offsets.
- **Pruning superseded packs**: `PackCache.Keys()` lists all committed cache keys on both `DirPackCache` and `MemoryPackCache`. `Prune(catalog)` removes cached versions no longer listed in `catalog`, skipping any pack that is currently mounted and deferring its deletion until the last mount is released, matching `Remove`.
- Without a `PublicKey`, every pack and catalog is refused with `ErrInvalidSignature`, because whoever supplies the `PackSpec` or catalog would otherwise choose what is mounted. Set `AllowUnsigned` to accept unsigned packs and catalogs during development or when the specs ship inside the app. Packs obtained from a `Catalog` verified by `FetchCatalog` need not duplicate a per-pack `PackSpec.Signature`, while standalone packs still require `PackSpec.Signature`.
- A cached pack is verified again on the same reader that is mounted. `DirPackCache` reads a mounted pack through one open file, so replacing or deleting the cache file afterwards does not change what the mount serves (on Windows, deleting a mounted pack fails until it is released).
- The `fs.FS` that `Fetch` returns is also an `io.Closer`. Close it when the pack is no longer used; one never closed is released when it is garbage collected. `FetchGroup` hands its pack to the group, which releases it on `Group.Reset`, `Group.SetFS`, the next `FetchGroup` into the same group, or when the asset manager's scope is disposed. `Remove` of a pack that is still mounted deletes its partial download at once and the cached pack when the last mount is released, so it never pulls the bytes from under a loaded group; a `Fetch` of the pack before then keeps it.
- `Limits` caps the number of entries, the size of one file, the total unpacked size and the archive itself (zero fields use `DefaultPackLimits()`: 32768 entries, 256 MiB, 1 GiB and 1088 MiB). A pack over a limit is refused before mounting. A download stops with `ErrPackTooLarge` once it would pass `MaxPackBytes`, which bounds the `.part` file of a `PackSpec` without a `Size`. A mounted pack reads each file as it decompresses, growing its buffer with the bytes that arrive rather than allocating the size the header claims, and fails with `ErrPackTooLarge` past `MaxFileBytes`.
- A spec that could never verify (a malformed `sha256` or `signature`, or a negative `size`) is refused before the cache is touched, so it cannot delete a good cached pack. A cached pack is deleted only when its bytes do not match the spec's size or hash; one whose bytes match but whose signature or contents are refused stays, since downloading it again would fetch the same bytes.
- A resumed download that gets `206 Partial Content` without a `Content-Range` header starts over from the first byte rather than appending a body whose range it cannot check.
- `ParsePackManifest` and `ParseCatalog` refuse fields they do not define, such as a misspelt `sha265`, a key given twice in one object, and anything after the document, with the line and a fix.

## Sprite frame processing

Frames from a renderer, a video model or a capture usually need cleanup before they make a usable sheet: a keyed background, a loop seam that jumps, and a subject that drifts by a few pixels inside the canvas. `go tool game sprite frames -in frames -out build/sprites -name hero` reads a directory of PNG frames in name order, or an animated GIF composited the way a player shows it, and writes `hero.png` and `hero.json` (an atlas that `sprite.LoadAtlas` reads, with frames `hero_000`, `hero_001` and so on) and `hero.animation.yaml` (a flipbook clip built with `animclip.FromFrames`). The same steps are pure functions in `pkg/tooling/spriteframes` for callers that hold the frames in memory. Video decoding is out of scope: export the video as PNG frames first.

- `-key '#00ff00'` makes the key colour transparent. A pixel within `-tolerance` (RGB distance, default 32) of it is cleared, one within the following `-softness` (default 16) keeps part of its alpha, and each pixel is judged on its own, so key-coloured holes enclosed by the subject are cleared too. Removed pixels become transparent black, so filtering never picks the key colour up again. `-despill 1` removes the coloured fringe from edge pixels, up to two pixels deep: each takes the colour of the nearest interior pixel and becomes as transparent as its share of the key, or, with no interior pixel nearby (a thin line), has the key's channel pulled down to the mean of the other two; values between 0 and 1 remove part of it.
- `-seam` keeps only the run of frames whose end best matches its start, comparing luminance thumbnails at most 96 pixels on a side, and drops the end frame, so a sequence rendered one frame too long loses its duplicate. `-min-frames` and `-max-frames` bound the loop.
- `-anchor bottom-center` (the default) or `-anchor center` crops each frame to its visible pixels and places it at the same point of a cell as large as the largest frame, and writes that point as each atlas frame's pivot.
- `-width` and `-height` scale every frame with nearest-neighbor sampling, which keeps hard edges for pixel art; scaling runs after keying and before the anchor.

| Symptom | Cause | Fix |
| --- | --- | --- |
| The character jitters in place | The subject drifts inside the source canvas | `-anchor bottom-center` (on by default) |
| The loop stalls on one frame | The last frame repeats the first | `-seam` |
| The loop jumps back | The sequence does not end where it starts | `-seam`, or render a longer take for it to choose from |
| A coloured halo around the subject | Key colour blended into the edge pixels | `-despill 1`, a larger `-softness` |
| Background speckles remain | Compression noise moved pixels away from the key | A larger `-tolerance` |
| Holes appear in the subject | `-tolerance` reaches colours of the subject | A smaller `-tolerance`, or a key colour the subject does not use |
| Pixel art shimmers | Frames were scaled with filtering | `-width` and `-height`, which sample nearest-neighbor |

## Image collision and named points

An atlas source PNG may carry a `*.import.yaml` sidecar configuring baked 2D collision shapes (`image.collision`) and named image points (`image.points`, with optional per-cell overrides in `image.cellPoints` for sliced sheets):

```yaml
version: 1
image:
  slice: {width: 16, height: 16}
  collision:
    mode: alpha        # alpha, box, ellipse, polygon, or none
    tolerance: 0       # alpha cutoff [0..255]; pixels with alpha > tolerance are solid
    maxVertices: 8     # max vertices per convex polygon (3..8, default 8)
    cells:
      - cell: 1
        mode: box
  points:
    muzzle: [14, 6]
    feet: [8, 16]
  cellPoints:
    - cell: 1
      points:
        muzzle: [15, 5]
```

When `go tool game assets` or `go tool game pack` builds the atlas, it traces pixel alpha silhouettes with marching squares, simplifies contours, splits concave outlines into convex polygons of at most `maxVertices` vertices, and writes `shapes` and `points` into each frame of the packed JSON. Sidecars refuse unknown fields and validate against `import.v1.json`. In the editor, selecting the image in the file browser overlays the traced collision outline and named points over the sprite and lets you drag points directly on the preview canvas.

## Nine-slice images

A UI panel or button PNG may declare nine-slice edge insets (in source image pixels) in its `*.import.yaml` sidecar:

```yaml
version: 1
image:
  nineSlice: {left: 12, top: 7, right: 12, bottom: 7}
```

Insets must be non-negative, at least one side must be positive, and opposite sides must not overlap (`left + right < width` and `top + bottom < height`); unknown fields and invalid or overlapping insets are refused with file, line, and fix guidance. When `go tool game assets` packs an atlas, inputs with `image.nineSlice` stay untrimmed so the packed frame matches the authored insets, and their center rectangles are written to `meta.slices` in the packed JSON so `sprite.LoadAtlas` loads them into `Atlas.Slices` identically to an Aseprite export. Screen files reference them with `type: image` and `scale: nine_slice` (see [gameui](gameui.md#screen-files-screenyaml)).

## Generated model LODs

A glTF/GLB model's `*.import.yaml` sidecar can generate coarser LOD levels at build time by setting `ratio` (target triangle fraction in `(0, 1)`) and an optional object-space `maxError` (0 means no error limit) on entries in `model.lods`:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v2.json
version: 2
model:
  lods:
    - minScreenRatio: 0.3        # LOD 0: authored mesh
    - ratio: 0.25
      maxError: 0.01
      minScreenRatio: 0.08
    - ratio: 0.05                # coarsest, unbounded fallback
```

Validation rejects `ratio` on `lods[0]`, `ratio` outside `(0, 1)`, `ratio` combined with `model`/`node`/`mesh`, non-decreasing `ratio` values across generated levels, negative `maxError`, and `maxError` without `ratio`. Both `import.v1.json` and `import.v2.json` accept `lods[].ratio` and `lods[].maxError`. When `scenemodel.Build` loads the model, it simplifies LOD 0 via `render3d.SimplifyMesh` (keeping UV and normal seams split and taking hard corners and band sides only when they cost least), attaches the generated levels to `DrawItem.LODs` and `occluder: { mode: model }` (which uses the coarsest generated level), and caches each simplified mesh in `scenemodel.Assets` across repeated builds.

## Plugin asset importers

Editor plugins can register custom `editor.AssetImporter` and `editor.AssetPreview` extensions (see [Editor](editor.md)) for source formats outside the built-in image, audio, font, and glTF pipeline. Settings for a plugin-owned source file live in its `*.import.yaml` sidecar under the optional `plugin` section, which uses schema version 2 (`https://nsgo.games/schemas/import.v2.json`); version 1 sidecars without `plugin` remain byte-for-byte unchanged:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v2.json
version: 2
plugin:
  importer: skelkit.skeleton
  settings:
    premultiplied: true
    scale: 0.5
```

Plugin importers cannot claim a built-in image, audio, font, or model extension (such as `.png` or `.gltf`), and their settings are limited to bool, int, float, string, and string-list fields; `RegisterPlugin` refuses anything else. They run inside the project's editor (`ReimportAsset` runs the importer off the UI goroutine and `CancelAssetsBuild` cancels it; `RunAssetImporter` runs it on the caller's goroutine) and write only plain-text or binary media outputs confined inside the project root so the generated files can be reviewed and committed. Because `go tool game assets` does not link project plugins, it leaves plugin-owned sources untouched and lists each one in its report (`plugin <importer> <path>` in `assetbuild.Report.PluginSources`) instead of failing.

## Remote assets

For loose files hosted on a CDN (such as music tracks or per-level art kept out of mini-game or web bundles), configure [`assets.remote`](cli.md#assets) in `game.yaml` so `go tool game assets` copies them to content-hashed paths (`<name>.<hash8>.<ext>`) and writes a sorted, versioned `remote.yaml` manifest, then import `github.com/nsgo-dev/nsgo-game/pkg/assets/remote` and pass `remote.With` when creating the `Manager` (games that import neither `pkg/assets/remote` nor `pkg/assets/remotefile` never link `net/http` or `crypto/tls`):

```go
manifest, err := remote.ParseManifest(remoteManifestYAML)
if err != nil {
	return err
}
cache := remote.NewDirCache(cacheDir) // default 200 MiB quota
mgr := assets.NewManager(cx, remote.With(remote.Options{
	Manifest: manifest,
	Cache:    cache,
}))
```

- Any URI listed in `Manifest` (bytes, custom assets, images, atlas JSON/images, and sounds) is fetched from `Base` (defaulting to `Manifest.Base`) using its content-hashed path, checked against exact byte size and SHA-256 (`remote.ErrSizeMismatch` / `remote.ErrHashMismatch`), and stored in `Cache`. URIs not in `Manifest` fall through to local sources (`WithReadAsset`, `WithFS`, or packaged `resources/`).
- A cached file whose bytes still match the manifest's size and SHA-256 is served without a network request, allowing offline startups once cached. A corrupted or truncated cache entry is removed and re-fetched automatically.
- Concurrent loads for the same content digest share a single in-flight request; cancelling one waiter leaves sibling waiters running, and cancelling the last waiter aborts the underlying fetch.
- `remote.Options.Fetch` (`func(ctx context.Context, url string) (io.ReadCloser, int64, error)`) is the transport seam, defaulting to `net/http` on native targets and the browser's `fetch` on the web. Targets without `net/http` (such as mini-program runtimes) can plug in their host request API directly.
- Set `remote.Options.BytesPerSecond` to bound download throughput with a shared token bucket. Sign `remote.yaml` with `remote.SignManifest` and pass `Options.PublicKey`, `Options.MinSerial`, and `Options.ManifestStore` (or `Options.Storage`) to reject tampered or rolled-back manifests (`ErrInvalidSignature` / `ErrManifestRollback`).
- `remote.DirCache` enforces `Quota` (200 MiB by default, matching mini-game filesystem caps) with least-recently-used eviction that never removes files pinned by a loaded or loading `Group`, writes files atomically via temporary files, persists access times in a small `index.yaml` text index, and exposes `Usage()` (`Bytes`, `Quota`, `Files`, `PinnedBytes`) and `Clear()` for a settings screen (retrieve an attached cache with `remote.CacheOf(mgr)`). Use `remote.MemoryCache` on targets without local disk storage (such as the web).

### Downloading without a Manager

A program that decodes and shows the files its own way, such as a web game whose download has to stay small, can use the same loader without a `Manager`. `pkg/assets/remotefile` has the manifest, the caches and the downloads, and does not link `pkg/assets` or the scene, tilemap and particle code it loads:

```go
manifest, err := remotefile.ParseManifest(remoteManifestYAML)
if err != nil {
	return err
}
loader := remotefile.NewLoader(ctx, remotefile.Options{Manifest: manifest})
if err := loader.InitErr(); err != nil {
	return err
}
data, err := loader.Fetch(ctx, "asset:music/theme.m4a", nil)
```

`remote.Options`, `remote.Manifest`, the caches and the errors are the same types and values in both packages, so code that uses `pkg/assets/remote` needs no change.

### Memory budgets

`Manager.SetBudget(totalBytes, perGroupBytes)` enforces decoded asset memory at load time in every build. A load that would exceed either limit fails with `*assets.MemoryBudgetError`. Call `Manager.Over()` to inspect current usage, mark groups with `group.SetEvictable(true)`, and call `Manager.MemoryPressure()` to release evictable loaded groups during simulated or platform memory pressure.

## Delivery per export preset

An export preset in `game.yaml` can say where each asset group ships: `delivery.main` lists the groups in the main package, `delivery.subpackages` maps each subpackage name to its groups, and `delivery.remote` lists the groups served from the remote origin. `delivery.caps` sets the largest size of the main package (`main`) and of all packages together (`total`) as integer bytes or byte-size strings such as `4MiB` and `30MiB` (remote files do not count toward package caps). A group may appear in only one of these places, and a subpackage name is a single path segment other than `main` without spaces or control characters; see [Asset delivery](project.md#asset-delivery) for the format.

At run time, pass `assets.WithSubpackages(assets.SubpackageOptions{Host: host, Subpackages: ...})` to `assets.NewManager`:

- Calling `Manager.LoadGroup` on a group assigned to a subpackage first loads that subpackage through `SubpackageHost.LoadSubpackage`, folding download progress (`SubpackageProgress`) into `Group.Progress()` before individual assets in the group begin loading. Concurrent loads of groups in the same subpackage share one host load, and once loaded the subpackage is reused without re-downloading.
- Calling `Manager.Prefetch(group)` forwards to `SubpackageHost.PreDownloadSubpackage` off the engine goroutine and is a no-op for main-package or already-loaded groups.
- When `SubpackageOptions.Host` is `nil` (on web, desktop, and mobile targets without subpackages), all subpackage mappings collapse to the main package so one codebase serves every export preset.

`lfs.ParsePointer` recognizes Git LFS pointers and exposes the underlying SHA-256 and declared size so index and loader tooling can report unfetched content clearly.

`Group.BytesLoaded()` and `Group.BytesTotal()` expose reactive expected byte progress when sizes are registered via `WithSizes` or `remote.Manifest`. `Group.ByteProgress()` returns a non-reactive snapshot of decoded asset bytes from `Group.Stats()`, which grows as assets finish decoding. `Group.LoadDuration()` (and `GroupStats.LoadDuration`) returns how long the group's most recent completed load took (0 while unloaded, loading, or failed); in development builds, the first group to finish loading also reports its name and duration to `gamedebug.StartupTimings()`.

## Git LFS pointers

Git LFS keeps large media and source art out of Git's object store. Every template's `.gitattributes` carries a commented LFS block for the media extensions the engine loads and for unmergeable source art (`*.psd`, `*.blend`, `*.aseprite`, 3D authoring files and long audio), where those rules are `lockable`; `go tool game merge -setup` adds the same block to an existing project. `game new -lfs` enables the block as it writes a project, and otherwise run `git lfs install`, then uncomment the rules to track a project's files.

The engine reads a pointer rather than the missing content everywhere it matters:

- `go tool game index` records a pointer's `oid` as the file's `sha256`, the SHA-256 of the content, so `game.index.yaml` is byte-identical whether or not the content was fetched, and `refs.Moved` still finds a moved image.
- `go tool game assets` and `go tool game check` report a pointer image, sound, font or model, and a pointer buffer or image a `.gltf` model names, as `Git LFS pointer, content not fetched; fix: run "git lfs pull" to fetch the content` instead of as a broken file.
- At run time, `assets.Manager` and `assets.Group` sounds, images and atlas pages, the models and textures `scenemodel.Assets` loads, and `audioconv.ReadWAVFile` report a pointer the same way, as a `loaderr.Error` whose `File` names the file, instead of the decoder's format error.
- The editor's Changes panel lists `git lfs locks`, marks a changed file locked by another artist, and offers Lock and Unlock on files `.gitattributes` marks `lockable`.

`lfs.ParsePointer` is the strict parser behind these checks, and `lfs.ContentErrorFile` is the error a loader reports for unfetched content in a file it names (`lfs.ContentError` for bytes with no file).

## Seamless tiles and derived maps

`github.com/nsgo-dev/nsgo-game/pkg/tooling/texseam` provides deterministic image tooling for tiles and lit sprites. `texseam.Check` compares each wrap edge with interior neighbor differences and reports a pass when both ratios are at most `1.3`; `texseam.Fix` feathers opposite edges toward a matching seam. `texseam.Merge` limits an edited tile to a feathered center cross, preserving the original outside that band.

Use `texseam.Height` to derive grayscale height from blurred luminance, `texseam.Normal` to make an RGBA8 tangent-space map, and `texseam.Roughness` to make an inverted contrast-stretched grayscale map. `Height` and `Normal` take `texseam.Wrap` for repeating textures, so the derived maps stay seamless, or `texseam.Clamp` for sprites. A flat area encodes as `(128, 128, 255)`; pass `texseam.GreenUp` for a `render3d` material's normal texture (glTF, +Y up) and `texseam.GreenDown` for `lights2d.ShadeNormalMap` (screen y down).

The `game tex` command exposes the same deterministic operations. `-seamless-check` prints both ratios and exits non-zero when a tile fails, `-seamless-fix` writes a repaired PNG, and `-normal` or `-roughness` writes a derived PNG using the package defaults (height blur 1, normal strength 1, roughness contrast 1). The written file is named `<name>_seamless.png`, `<name>_pot.png`, `<name>_normal.png` or `<name>_roughness.png` beside the source after the last stage that ran, or takes the one `-out` path. `-pot` rescales each axis up to the next power of two with wrap-aware triangle filtering, so an enlarged or reduced tile keeps its seam. `-material` writes `<name>.material.yaml` with `texture`, `normalMap.texture`, `roughnessMap` and `repeat: true`; it names the input or the texture this run wrote, and `<name>_normal.png` and `<name>_roughness.png` for maps this run did not write. When the input sits under a project, the draft's paths are relative to the project root holding its `game.yaml`. Add `-sprite` to derive maps for a sprite that does not repeat: edge sampling clamps and the normal map uses the green-down channel `lights2d` decodes.

## Export package delivery and caps (#1735)

`pkg/tooling/assets.Layout` and `LayoutForPlatform` produce a deterministic package report from measured asset groups (`MeasureDir`) and an export preset's `delivery` mapping. Unmentioned groups stay in `main`; named subpackages stay split on platforms that support them (`miniprogram` and `minigame` targets) and collapse into `main` on web and native targets; `remote` groups are reported separately in `RemoteBytes` and do not count toward `TotalBytes`. `AssetCaps.Main` and `AssetCaps.Total` fail the layout with `*CapExceededError`, listing the exceeded byte limits and the largest files per package (`Package.LargestFiles`, `Report.Format`). On mini game targets NSGo lays the subpackages out itself (`NSGoLaysOutSubpackages`): `MiniGameSubpackages` turns the planned report into `nsgo.yaml`'s `minigame.subpackages` entries (each subpackage's groups as folders under `resources/`, refusing a name NSGo would refuse), which `game release` writes for the length of `nsgo build`, and `ApplyLayout` leaves them where NSGo put them. On mini program targets `ApplyLayout` (invoked by `game release`) moves subpackage files into `subpackages/<name>/resources/` and updates `app.json` or `game.json` with sorted `subPackages` entries; on every target it stages `remote` files with content-hashed names and a canonical `remote.yaml`, and re-checks caps against the built on-disk packages. Files are sorted by path within each package, and subpackages by name, for stable CI output. A subpackage named `main` is refused, since its groups would otherwise be merged into the main package. A tool that predicts the packages ahead of `game release` filters `MeasureDir` output with `FilterResources` (the preset's `include`/`exclude` and any pruned assets) and reads sizes with `project.ParseByteSize`, which accepts exactly what `delivery.caps` accepts; both are the code `game release` runs (#4170).
