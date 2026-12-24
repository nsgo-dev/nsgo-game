---
title: Small downloads and fast starts
description: Split assets into groups so the first screen loads fast.
group: Build & Release
order: 155
---

The biggest wins for download size and time to first frame on phones, the web and mini-game platforms are structural choices you make early: what stays out of the Go binary, how small the first asset group is, how audio is encoded, and how the web bundle is cached and served.

## Keep runtime assets in `resources/`, not `//go:embed`

Put runtime images, atlases, maps, models, sounds and data tables under `resources/` and load them with `"asset:"` URIs. `assets.Manager` reads `"asset:"` URIs through `core.Scope.ReadAsset` on every target without embedding them in the binary:

- **Files in `resources/`** stay outside the Go binary. On the web, the browser fetches each file on demand after the `.wasm` module starts, and `Manager.ReleaseGroup` drops decoded assets when a scene ends.
- **Files embedded with `//go:embed`** (or mounted via `assets.WithFS(embedFS)`) are compiled into the Go binary itself. On the web, they increase the `.wasm` download that must finish before the first frame, and their raw bytes stay in memory for the entire session.

Reserve `//go:embed` for tiny pre-boot assets that must draw before the resource loader finishes, such as a loading-screen logo or a small bitmap title font (as Cave Run does in `examples/caverun/assets.go`).

## Load a small first group behind `assets.LoadingScreen`

Split your assets into named groups on `assets.Manager`. Put only what the title screen or first playable frame needs in the first group, mount `assets.LoadingScreen` while that group loads, and start loading later groups in the background once it is ready:

```go
ready := core.NewSignal(cx, false)
mgr := assets.NewManager(cx)

mgr.Group("title").
	AddImage("logo", core.Src("asset:ui/logo.png"))
mgr.Group("level1").
	AddAtlas("hero", "asset:hero.json", core.Src("asset:hero.png")).
	AddSound("jump", audio.Source{URI: "asset:sounds/jump.wav"})

return core.Show{
	When: ready.Get,
	Then: func(*core.Scope) core.Node {
		return titleView(mgr)
	},
	Else: func(*core.Scope) core.Node {
		return assets.LoadingScreen{
			Manager: mgr,
			Group:   "title",
			Title:   "Loading",
			OnReady: func() {
				ready.Set(true)
				mgr.LoadGroup("level1", nil) // stream the next scene in the background
			},
		}
	},
}
```

- Set `View: func(progress float64, err error) core.Node` on `assets.LoadingScreen` (or `Render` on `assets.LoadingScreenProps` with `assets.LoadingView`) to replace the default progress UI with your own branded loading view.
- Use `Group.Progress()` (and `Group.ByteProgress()` once the first asset finishes) for custom progress readouts.
- Release a scene's group with `mgr.ReleaseGroup("level1")` when leaving it so decoded sounds, atlases and custom assets do not accumulate in memory.

## Keep desktop-only and optional content out of the base package

Every file under `resources/` ships in release packages by default. Trim what mobile players or first-time visitors do not need immediately:

- **Exclude desktop-only files on mobile** with `mobile.exclude_resources` in `nsgo.yaml` (paths are relative to `resources/`, matching exact files or directory prefixes):

```yaml
mobile:
  exclude_resources:
    - desktop/
    - hd_cutscenes/
```

- **Move optional chapters, expansions or large packs to DLC** instead of shipping every level in the initial download. Build deterministic signed ZIP packs with `go tool game dlc build`, verify hashes and Ed25519 signatures before uploading with `go tool game dlc verify`, and fetch them on demand with `remote.NewDLCManager` (`FetchGroup`) from `pkg/assets/remote`; see [Downloadable packs (DLC)](assets.md#downloadable-packs-dlc).
- **Stream individual remote assets** with `remote.With` from `pkg/assets/remote` and a content-addressed manifest backed by `remote.DirCache` (with LRU quota enforcement) or `remote.MemoryCache` on the web; see [Remote assets](assets.md#remote-assets).

## Web delivery: compression, `web.offline` and the download bar

A web launch has two loading stages, and NSGo gives you controls for both:

1. **Before Go starts (downloading and compiling `.wasm`)**:
   - `nsgo build -target web` writes precompressed Brotli (`.wasm.br`) and gzip (`.wasm.gz`) copies beside the hashed `.wasm` module. Configure your static host or CDN to serve them for `.wasm` requests with `Content-Type: application/wasm`, the matching `Content-Encoding` and `Vary: Accept-Encoding` so browsers stream-compile the smaller payload (see [Hosting and embedding](shipping.md#hosting-and-embedding)).
   - Enable `web.offline: true` in `nsgo.yaml` to generate a content-verified service worker (`nsgo-sw.js`) that caches the release after its first launch so repeat visits start immediately without re-downloading unchanged files:

```yaml
web:
  offline: true
  host: web/host.js    # optional: export onProgress({ loaded, total }) to replace the download bar
```

   - While the `.wasm` module downloads, NSGo's loader (`nsgo.js`) appends a `<progress class="nsgo-load-progress">` bar automatically. To replace it on the game's own page, point `web.host` in `nsgo.yaml` at a JavaScript module that exports `onProgress(state)` (called with `{ loaded, total }`, where `total` is `null` if the decoded size is unknown, and with `null` once startup finishes). When embedding the game in another page with `mount(element, url, options)`, pass `options.onProgress` instead.
2. **After Go starts (loading the first asset group)**:
   - Mount `assets.LoadingScreen` (or `assets.LoadingView`) for your first group and customize its appearance with `LoadingScreen.View` (or `LoadingScreenProps.Render`).

## Audio format and sample-rate choices in `game assets`

NSGo plays **WAV**, **AAC (`.m4a`)** and **MP3**, and [sound](sound.md#ogg-vorbis) decodes **Ogg Vorbis** itself. Uncompressed stereo 44.1 kHz WAV music is often the single largest avoidable cost in a game package. Configure `assets.audio` in `game.yaml` (or a `*.import.yaml` sidecar beside an individual WAV) so `go tool game assets` converts and normalizes audio automatically:

```yaml
assets:
  audio:
    - in: music/theme.wav
      out: resources/audio/theme.m4a
      format: aac       # aac or mp3 for music and long ambience
      rate: 44100
      channels: 2
      bitrate: 128      # kbps for aac and mp3 (default 128)
      rmsDB: -14        # loudness normalization (or peakDB, not both)
    - in: sfx/jump.wav
      out: resources/audio/jump.wav
      format: wav       # keep short effects as mono lower-rate WAV when needed
      rate: 22050
      channels: 1
      peakDB: -1
```

Use compressed `aac` (`.m4a`) or `mp3` for music and ambience, and lower-rate mono `wav` (`rate: 22050`, `channels: 1`) for short sound effects that need instant playback or loop points. A looping sound can be compressed too: `game assets` records its loop points in the generated manifest.

## Check size budgets before shipping

Keep package growth visible from the start instead of discovering it before store submission:

- Declare `export.budgets.downloadSizeMB` in `game.yaml` so the editor's Build and Release screen checks built packages against your target ceiling.
- Run `go tool game size` (or `go run github.com/nsgo-dev/nsgo-game/cmd/game size` from a game's own module) on `.wasm`, `.aab`, `.apk` and `.ipa` artifacts in local builds and CI:

```sh
go tool game size -kind wasm -budget tools/benchmarks/web-budget.json -markdown
go tool game size -kind aab -budget-mb 20 -abi-budget-mb 12 path/to/MyGame.aab
go tool game size -kind ipa -budget-mb 25 path/to/MyGame.ipa
```

Each report breaks down compressed and uncompressed bytes by category, per-ABI native libraries on Android, and the largest files so every new asset group or dependency has a clear cost. Pair size checks with [startup timing](gamedebug.md#startup-timing) to track initialization time after Go package init.

See [Assets](assets.md), [Building and Shipping](shipping.md), [Command Line](cli.md#assets) and [Package Size Budgets](package-size-budgets.md) for the full APIs and release checks.
