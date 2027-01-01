---
title: Package Size Budgets
description: Check web, Android and iOS builds against a size budget with `game size`.
group: Build & Release
order: 156
---

`game size`, built on the `tooling/sizecheck` package, measures and enforces package size budgets for WebAssembly (`.wasm`), Android App Bundles (`.aab`), Android APKs (`.apk`), and iOS App Store Packages (`.ipa`) using Go's standard library (`archive/zip`), with no external tools or SDK dependencies.

## Why size budgets matter

Mobile store download ceilings and cellular install thresholds directly affect whether players finish installing a game:

- **Google Play (AAB)**: enforces a 200 MiB base-module compressed download limit per device configuration; every extra ABI in a universal APK multiplies native code footprint.
- **Apple App Store (IPA)**: applies a 200 MiB cellular download threshold before App Thinning; keeping binaries, frameworks, and asset catalogs lean keeps installs fast on mobile networks.
- **Web (Wasm)**: every megabyte of gzipped `.wasm` delays first paint and first playable frame.

`game size` inspects each archive's exact compressed and uncompressed sizes, categorizes every entry, splits Android native libraries by ABI, and surfaces the largest files so regressions are immediately actionable.

Use [startup timing](gamedebug.md#startup-timing) to inspect startup milestones in development builds (from navigation start on the web and from Go package initialization on native targets, including the first `assets.Group` load duration). For release web builds, the repository also enforces end-to-end startup time budgets in CI (see [Startup time budgets](#startup-time-budgets)).

## Default mobile budgets

Built-in defaults in `tooling/sizecheck` target typical 2D NSGo games and can be overridden with `-budget`, `-budget-mb`, or `-abi-budget-mb`:

| Target | Function | Total archive | Per-ABI native libs | Category defaults (compressed) |
| --- | --- | ---: | ---: | --- |
| Android AAB (`.aab`) | `DefaultAndroidAABBudget` | 50 MiB | 20 MiB | `native_libs` 35 MiB, `dex` 5 MiB, `assets` 25 MiB, `resources` 15 MiB, `manifest_meta` 2 MiB |
| Android APK (`.apk`) | `DefaultAndroidAPKBudget` | 40 MiB | 20 MiB | `native_libs` 30 MiB, `dex` 5 MiB, `assets` 20 MiB, `resources` 15 MiB, `manifest_meta` 2 MiB |
| iOS IPA (`.ipa`) | `DefaultIOSIPABudget` | 50 MiB | - | `executable` 25 MiB, `frameworks` 15 MiB, `assets_car` 15 MiB, `resources` 25 MiB, `lproj` 5 MiB, `code_signature` 2 MiB |

For this repository's CI gates, tighter baseline files (each set to a fresh measurement plus 5% headroom) live in [`tools/benchmarks/`](../../../tools/benchmarks/):

- [`tools/benchmarks/web-budget.json`](../../../tools/benchmarks/web-budget.json): 8.35 MiB raw / 2.29 MiB gzipped `.wasm` for the four-package `./internal/sizeprobe` probe
- [`tools/benchmarks/web3d-budget.json`](../../../tools/benchmarks/web3d-budget.json): 50.17 MiB raw / 12.12 MiB gzipped `.wasm` for the 3D probe `./internal/sizeprobe3d`
- [`tools/benchmarks/caverun-web-budget.json`](../../../tools/benchmarks/caverun-web-budget.json): 34.95 MiB raw / 8.50 MiB gzipped Cave Run `.wasm`
- [`tools/benchmarks/tap2d-web-budget.json`](../../../tools/benchmarks/tap2d-web-budget.json): 33.64 MiB raw / 8.23 MiB gzipped Tap2D template `.wasm`
- [`tools/benchmarks/caverun-android-aab-budget.json`](../../../tools/benchmarks/caverun-android-aab-budget.json): 8.97 MiB total / 7.72 MiB per ABI Cave Run `.aab`
- [`tools/benchmarks/android-aab-budget.json`](../../../tools/benchmarks/android-aab-budget.json): 3.10 MiB total `.aab` / 2.21 MiB per ABI for `./internal/sizeprobe`
- [`tools/benchmarks/ios-ipa-budget.json`](../../../tools/benchmarks/ios-ipa-budget.json): 2.03 MiB total `.ipa` / 2.02 MiB executable for `./internal/sizeprobe`

## Package categories

### Android (`.aab` and `.apk`)

| Category | Matched archive entries |
| --- | --- |
| `native_libs` | `base/lib/<abi>/*` (or `<module>/lib/<abi>/*`) in AAB; `lib/<abi>/*` in APK. Also aggregated per ABI (`arm64-v8a`, `armeabi-v7a`, `x86_64`, etc.). |
| `dex` | `base/dex/*.dex` in AAB; `*.dex` in APK. |
| `assets` | `base/assets/**` in AAB; `assets/**` in APK. |
| `resources` | `base/res/**`, `base/resources.pb` in AAB; `res/**`, `resources.arsc` in APK. |
| `manifest_meta` | `AndroidManifest.xml`, `BundleConfig.pb`, `BUNDLE-METADATA/**`, `META-INF/**`, `native.pb`, `assets.pb`. |
| `other` | All remaining entries (such as `base/root/**` or Kotlin metadata). |

### iOS (`.ipa`)

| Category | Matched archive entries |
| --- | --- |
| `executable` | Main Mach-O binary inside `Payload/<App>.app/` (matched via `CFBundleExecutable` in `Info.plist`, falling back to `<App>`). |
| `frameworks` | `Frameworks/**`, `PlugIns/**`, `*.dylib`, and top-level `SwiftSupport/**`. |
| `assets_car` | Compiled asset catalogs (`Assets.car`, `*.car`). |
| `resources` | `Info.plist`, shaders/metallibs, images, audio, fonts, tilemaps, atlases, `*.storyboardc/**`, `*.bundle/**`, and `assets/**`. |
| `lproj` | Localization bundles (`*.lproj/**`). |
| `code_signature` | `_CodeSignature/**`, `embedded.mobileprovision`, `SC_Info/**`. |
| `other` | `PkgInfo`, files outside `Payload/<App>.app/` (`iTunesMetadata.plist`, `Symbols/**`), and unrecognized files. |

## CLI usage

Run `go tool game size` from the repository root:

```sh
# Inspect an Android App Bundle using built-in defaults
go tool game size -kind aab path/to/app.aab

# Enforce a tighter total and per-ABI budget on a multi-ABI APK and emit Markdown
go tool game size -kind apk -budget-mb 35 -abi-budget-mb 15 -markdown path/to/app.apk

# Inspect an iOS IPA and emit structured JSON
go tool game size -kind ipa -json path/to/app.ipa

# Check the WebAssembly probe against tools/benchmarks/web-budget.json
GOEXPERIMENT=nojsonv2 go tool game size -kind wasm -budget tools/benchmarks/web-budget.json -markdown
```

Run the command from a game's module as well as from this repository. The direct form uses the game-layer command package:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game size -kind aab release/MyGame.aab
```

`-budget` is resolved relative to the current working directory. In wasm mode, `-budget-mb` replaces only the budget's raw-byte limit. For AAB, APK and IPA, it replaces only the total archive limit; `-abi-budget-mb` replaces Android's per-ABI native-library limit.

### Flags

| Flag | Description |
| --- | --- |
| `-kind` | Package format: `aab`, `apk`, `ipa`, or `wasm`. Inferred from the file extension when omitted; defaults to `wasm`. |
| `-file` | Path to the package file (`.aab`, `.apk`, `.ipa`, or `.wasm`). May also be passed as a positional argument. |
| `-budget` | Path to a JSON budget file. Defaults to `tools/benchmarks/web-budget.json`, relative to the working directory, for `wasm` and built-in platform defaults for mobile. |
| `-baseline` | Optional path to a previous `game size -json` report file to show byte and percentage deltas against. |
| `-budget-mb` | Override the total package size limit in MiB (`> 0`); in `wasm` mode replaces only the raw-byte limit. |
| `-abi-budget-mb` | Override the per-ABI native library compressed size limit in MiB (`> 0`, Android only). |
| `-wasm` | Existing `.wasm` path in `wasm` mode (skips building `target`). |
| `-json` | Write the structured report as JSON to stdout. |
| `-markdown` | Write a GitHub-flavored Markdown report to stdout. |

### Exit codes

- `0`: package inspected and all budgets passed.
- `1`: one or more total, per-ABI, or per-category limits were exceeded (the full breakdown is still written to stdout), or the budget file, the package or its ZIP archive could not be read.
- `2`: invalid arguments, such as an unknown kind, conflicting flags, a negative limit or a missing package path.

### Custom mobile budget JSON

You can check a custom JSON file with `-budget`:

```json
{
  "max_total_bytes": 52428800,
  "max_per_abi_bytes": 20971520,
  "max_category_bytes": {
    "native_libs": 36700160,
    "dex": 5242880,
    "assets": 26214400
  },
  "note": "Release budget for MyGame Android AAB"
}
```

Any omitted or `<= 0` field is left unbounded.

## CI enforcement

[`.github/workflows/nightly.yml`](../../../.github/workflows/nightly.yml) runs the size budget jobs and the web startup budget job each night on `main`, and on demand on any branch; pull requests do not run them, as each holds a runner for a full release build:

1. **`web-size-budget`**: builds `./internal/sizeprobe` for `GOOS=js GOARCH=wasm` and checks `tools/benchmarks/web-budget.json`, then `./internal/sizeprobe3d` against `tools/benchmarks/web3d-budget.json`.
2. **`caverun-web-size-budget`**: runs `game release -target web` for `examples/caverun`, then checks its generated `.wasm` against `tools/benchmarks/caverun-web-budget.json`.
3. **`tap2d-web-size-budget`**: runs `game release -target web` for `template/tap2d/template`, then checks its generated `.wasm` against `tools/benchmarks/tap2d-web-budget.json`.
4. **`caverun-android-size-budget`**: builds Cave Run's store AAB and checks it against `tools/benchmarks/caverun-android-aab-budget.json`.
5. **`android-size-budget`**: runs `go tool nsgo build -target android -channel store ./internal/sizeprobe`, inspects the generated `.aab` against `tools/benchmarks/android-aab-budget.json`, and appends the Markdown report to `$GITHUB_STEP_SUMMARY`.
6. **`macos`**: after the macOS test suite, runs `go tool nsgo build -target ios ./internal/sizeprobe`, inspects the generated `.ipa` against `tools/benchmarks/ios-ipa-budget.json`, and appends the Markdown report to `$GITHUB_STEP_SUMMARY`, even when the tests failed. The CI workflow's `Test (macOS)` job vets the `ios` and `ios_simulator` targets on every pull request.
7. **`starburst-web-startup-budget`**: runs `game release -target web` for `examples/starburst`, serves the precompressed bundle over local HTTP, launches headless Chromium throttled to the slow-4G profile in [`tools/benchmarks/startup-budget.json`](../../../tools/benchmarks/startup-budget.json), verifies first frame and first playable timings against the stored budget, and appends the Markdown summary to `$GITHUB_STEP_SUMMARY`.
8. **`tap2d-web-startup-budget`**: runs `game release -target web` for `template/tap2d/template`, serves the precompressed bundle over local HTTP, launches headless Chromium throttled to the slow-4G profile in [`tools/benchmarks/tap2d-startup-budget.json`](../../../tools/benchmarks/tap2d-startup-budget.json), verifies first frame, first playable and interactive tap timings against the stored budget, and appends the Markdown summary to `$GITHUB_STEP_SUMMARY`.

## Startup time budgets

[`tools/benchmarks/startup-budget.json`](../../../tools/benchmarks/startup-budget.json) caps end-to-end time to first frame (`max_first_frame_ms`) and time to first playable (`max_first_playable_ms`) in milliseconds from browser navigation start under a stored network profile:

```json
{
  "version": 1,
  "target": "examples/starburst",
  "platform": "web",
  "network_profile": {
    "name": "slow-4g",
    "download_bps": 200000,
    "upload_bps": 93750,
    "latency_ms": 150
  },
  "max_first_frame_ms": 38500,
  "max_first_playable_ms": 39000,
  "note": "Web startup budget for examples/starburst under slow-4G throttling"
}
```

Unknown fields, unsupported versions, non-positive limits, or a `max_first_playable_ms` smaller than `max_first_frame_ms` are refused by `tools/startupcheck`. Android emulator startup enforcement follows once the mobile emulator CI lane ([#1306](https://github.com/nsgo-dev/nsgo-game/issues/1306)) lands.

Each job also measures the commit `main` was at a day before (or the commit given to a manual run) in a temporary worktree and passes `-baseline` to `game size` so `$GITHUB_STEP_SUMMARY` shows the byte and percentage delta of the day's changes.

When a budget fails, `game size` still renders the full violation list, delta, category table, per-ABI table, and top-10 largest files into the job summary before exiting with code `1`.

## Keeping packages lean

- Strip Go symbol and DWARF tables in release builds (`-ldflags="-s -w"` and `-trimpath`).
- Ship `.aab` bundles to Google Play so users download only their device's ABI instead of every architecture.
- Prefer compressed audio (`.m4a` / `.mp3`) for music and packed sprite atlases over loose uncompressed PNGs or WAVs.
- Watch the `Largest Files` table in CI summaries whenever adding new dependencies or assets.
- For an end-to-end guide covering `resources/` vs `//go:embed`, loading groups, DLC packs, `web.offline` and audio settings, see [Small downloads and fast starts](small-downloads.md).

## Cave Run budgets

Besides the probe, the nightly workflow builds Cave Run, a real game, and checks its WebAssembly binary against [`tools/benchmarks/caverun-web-budget.json`](../../../tools/benchmarks/caverun-web-budget.json) and its store AAB against [`tools/benchmarks/caverun-android-aab-budget.json`](../../../tools/benchmarks/caverun-android-aab-budget.json), both.

Release tooling and the editor's Build and Release screen use the same `tooling/sizecheck` package as `game size`: `MeasureBuiltArtifact` measures a built package by category, `EvaluateBudget` checks a WebAssembly measurement against a budget file, and `CheckMobilePackage` checks a mobile archive, returning a `*BudgetExceededError` when it is over budget.
