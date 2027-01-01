---
title: Building and Shipping
description: Icons, signing, notarization and packages for every store.
group: Build & Release
order: 154
---

For a first-load plan that connects resources, loading progress, web caching and size budgets, see [Small downloads and fast starts](small-downloads.md).

## Web portal uploads

Build one self-contained web folder (`go tool nsgo build -target web`) and wire `liveops.Portal` on top of `pkg/hostbridge`. Test loading, gameplay start and stop, commercial breaks, rewarded success, rewarded errors and timeout recovery with each portal's local SDK mode. See [Web portals](#web-portals) below for the single-folder checklist and portal QA requirements for Poki, CrazyGames and Newgrounds.

Verify your game across every target with `nsgo check`, configure its identity and export presets in `game.yaml`, keep icons and signing in `nsgo.yaml`, and build release packages for macOS, Windows, Linux, the web, iOS and Android with `nsgo build`.

## Name, identifier and version

In a project made with `game new`, `game.yaml` owns the name, identifier, player-facing version, appearance and export settings. Replace the generated `dev.nsgo.<name>` identifier with a reverse-DNS name of a domain you own before the first store upload, and keep it stable across releases: the App Store, Google Play and Microsoft Store identify the app by it.

<!-- shipping-project: game.yaml -->
```yaml
version: 2
name: My Game
id: com.example.mygame
appVersion: 1.0.0
window:
  width: 1280
  height: 720
export:
  output: dist
  presets:
    - platform: macos
      targets: [macos_arm64, macos_x64]
    - platform: windows
      targets: [windows_x64, windows_arm64]
    - platform: linux
      targets: [linux_x64, linux_arm64]
    - platform: web
    - platform: ios
    - platform: android
      targets: [android_arm64]
```

After editing `game.yaml`, synchronize the fields NSGo reads instead of editing them in `nsgo.yaml` yourself:

```sh
go tool game project sync
go tool game project check
```

`sync` keeps the other `nsgo.yaml` settings and comments. `build_number` is not part of `game.yaml`: leave it in `nsgo.yaml` and increment it for every store upload. `nsgo build` reads the synchronized files; its `-name`, `-id`, `-version`, `-build-number`, `-output`, `-target` and `-channel` flags override the corresponding values for one build without rewriting either file.

<!-- shipping-project: nsgo.yaml -->
```yaml
name: My Game
id: com.example.mygame
version: 1.0.0
build_number: 1
copyright: "© 2026 Example Studio"

icon:
  apple: assets/AppIcon.icon   # Icon Composer .icon (macOS/iOS) or .icns (macOS)
  png: assets/Icon.png         # square PNG (1024x1024 recommended)

build:
  output: dist
  installers: true
  release_tags: [release]
  targets:
    - macos_arm64
    - macos_x64
    - windows_x64
    - windows_arm64
    - linux_x64
    - linux_arm64
    - web
    - ios
    - android_arm64
```

- **`appVersion` / `version`**: the user-facing semantic version (`CFBundleShortVersionString`, Android `versionName`).
- **`build_number`**: a monotonically increasing integer for every store upload (`CFBundleVersion` on Apple platforms, `versionCode` on Android). When omitted, it derives from `version`.
- **`resources/` vs `assets/`**: every runtime file loaded as `"asset:..."` — images, sounds, atlas JSON, tilemaps, models, data tables and raw bytes read by `assets.Manager` — lives in `resources/` and ships inside every package (fetched on demand on the web through `core.Scope.ReadAsset`). Build-time inputs such as app icons, or small startup files embedded with `//go:embed`, live in `assets/`. Use `mobile.exclude_resources` in `nsgo.yaml` to omit desktop-only files from iOS and Android packages.

Before a release build, `game release` and the editor readiness checks refuse symbolic links, dotfiles and dot-directories, credential names such as `.env`, `.npmrc`, `.ssh`, `*.p12`, `*.pem`, and private-key or service-account contents in files up to 1 MiB under `resources/`, as well as named pipes and other non-regular files. An intentionally shipped dotfile may be listed with `export.allowResources` in `game.yaml`. It remains a warning for a person to review and never prints file contents.

Build downloadable packs from the same encoded `resources/` output after `game assets` completes. Keep the pack definition and generated `manifest.json` with the release artifacts, run `game dlc verify` before uploading the ZIP, and keep `GAME_PACK_KEY` in CI secret storage.

## App icons

Place default icons in `assets/` and `nsgo build` picks them up automatically without extra configuration:

- `assets/AppIcon.icon` (Apple Icon Composer) or `assets/AppIcon.icns` (macOS only) for macOS and iOS.
- `assets/Icon.png` (a square PNG, 1024×1024 recommended) for Windows, Linux, Android, the web, and any Apple target without `icon.apple`.

To distinguish development builds from releases, add `-dev` variants (`assets/AppIcon-dev.icon`, `assets/Icon-dev.png`) or set `dev.icon`; `nsgo dev` uses them automatically.

For desktop installers, you can also set `macos.dmg_icon`, `macos.dmg_background` (PNG with optional `@2x` twin), `windows.installer_icon` and `windows.uninstaller_icon` in `nsgo.yaml`.

Android launchers can mask and move an adaptive icon instead of putting the shared PNG on their own background. Configure its foreground and background, and add a monochrome shape for Android 13's themed icons:

```yaml
icon:
  android:
    foreground: assets/IconForeground.png
    background: "#1F1F1F"  # a color or a square PNG
    monochrome: assets/IconMonochrome.png
```

Each layer is a 108 dp square, with PNGs scaled to 432 pixels. Keep the logo inside the center 66 dp (264 pixels) and let the background fill the whole square. Only the monochrome shape's alpha matters. `icon.android.png` can still select a plain Android bitmap; without one, NSGo uses `icon.png` or draws it from the adaptive layers. See [NSGo's building guide](https://nsgo.dev/docs/building/) for the fallback rules.

## Launch screen

Set `launch_screen` in `nsgo.yaml` to show an opaque background, a centered PNG, or both on iOS and Android 12 or later:

```yaml
launch_screen:
  background: "#F5F1EA"
  image: assets/Launch.png
  dark:
    background: "#201C26"
    image: assets/LaunchDark.png
```

Image paths are relative to `nsgo.yaml`. The image fits proportionally inside 128 × 128 points or dp; use a transparent PNG whose longest side is at least 512 pixels. The system selects light or dark unless `window.appearance` in `game.yaml` pins the appearance. An omitted dark field reuses its light value; omit the image or background entirely to keep the platform default.

## Apple privacy manifest and export compliance

Every Apple bundle NSGo builds contains `PrivacyInfo.xcprivacy`, declaring the required-reason APIs used by NSGo and the Go runtime. Add your game's own declarations with `apple.privacy`; a `PrivacyInfo.xcprivacy` in `resources/` is merged with them rather than replaced. Record the app's answer to Apple's encryption export-compliance question under `apple.info`:

```yaml
apple:
  privacy:
    accessed_apis:
      NSPrivacyAccessedAPICategoryDiskSpace: [E174.1]  # example only: declare the APIs and reasons your game actually uses
    tracking: false
  info:
    ITSAppUsesNonExemptEncryption: false  # example answer; use your app's actual answer
    # ITSEncryptionExportComplianceCode: "Apple's approval code, if you have one"
```

`accessed_apis` also supports the other Apple required-reason categories, and `privacy` accepts `tracking_domains` and `collected_data`. The export-compliance value must be a YAML boolean and the approval code a string. You can omit both keys and answer the questionnaire at upload instead. See [NSGo's building guide](https://nsgo.dev/docs/building/) and Apple's current App Store Connect guidance for the complete declarations.

## Verify all targets before building

Check your host machine's toolchains first:

```sh
go tool nsgo doctor
```

Run `nsgo check` to vet your Go code (and any catalogs) across every target before building release packages:

```sh
go tool nsgo check -target all
```

Or check the six primary build targets explicitly:

```sh
go tool nsgo check -target macos,windows,linux,web,ios,android
```

- Pass `-jobs N` to vet up to `N` targets in parallel.
- A bare OS name (`macos`, `windows`, `linux`) expands to both its `arm64` and `x64` architectures; `android` expands to `android_arm64` (`android_x64` requires an Android NDK).
- On Linux or Windows hosts, `-target all` skips Apple targets that require macOS and Xcode; naming `ios` explicitly fails if Xcode is absent.

Run headless tests with `go tool nsgo test`, or run tests on a real platform with `go tool nsgo test -target macos|windows|linux|web|ios_simulator|android`.

### Smoke tests

Headless tests cannot verify phone layouts, native touch delivery, or GPU/Canvas presentation. Both Cave Run (`examples/caverun`) and the finished Star Catcher tutorial (`examples/tutorial/ch09-ship`) ship a target-gated smoke test (`TestMobileSmoke`, skipped headless when `nsgotest.Target()` is empty) that launches the app, presses Start, sends native touch input to the game view or on-screen touch controls, advances roughly a second, asserts that the player moved and that captured PNG frames are non-blank and change between captures, and saves a screenshot with `App.Screenshot` under `.nsgo/test/screenshots/<target>`.

Run the smoke tests locally on a booted iOS simulator or a running Android emulator/device:

```sh
# iOS simulator (macOS + Xcode)
(cd examples/caverun && go tool nsgo test -target ios_simulator -run Smoke ./)
(cd examples/tutorial/ch09-ship && go tool nsgo test -target ios_simulator -run Smoke ./)

# Android emulator or USB device (x86_64 emulators require an Android NDK)
(cd examples/caverun && go tool nsgo test -target android -device <avd-or-serial> -run Smoke ./)
(cd examples/tutorial/ch09-ship && go tool nsgo test -target android -device <avd-or-serial> -run Smoke ./)
```

In CI, `.github/workflows/nightly.yml` runs two dedicated jobs each night on `main` and on `workflow_dispatch`; pull requests do not run them, as an emulator or simulator holds a runner for half an hour:

- **`mobile-smoke-ios`**: creates and boots a fresh iPhone simulator (`xcrun simctl bootstatus -b`), runs `go tool nsgo test -target ios_simulator -run Smoke ./` in `examples/caverun` and `examples/tutorial/ch09-ship`, uploads `.nsgo/test/screenshots` as the `mobile-smoke-ios-screenshots` artifact, and shuts down and deletes the simulator in an `if: always()` step.
- **`mobile-smoke-android`** (`ubuntu-24.04`): restores a cached x86_64 Android API 30 (`default`) AVD and NDK, enables KVM when `/dev/kvm` is present (falling back to `-accel off` otherwise), pre-warms the `android_x64` Go build cache, boots the headless emulator with `-gpu swiftshader_indirect`, runs `go tool nsgo test -target android -device <avd> -run Smoke ./` in both examples, uploads `mobile-smoke-android-screenshots`, and kills the emulator in an `if: always()` step. Because the CI emulator renders with SwiftShader in software, still validate final GPU shader and frame-pacing behavior on a physical Android device before shipping.

The web gets the same check in the **`web-smoke`** job, which runs on the same triggers. It builds Cave Run with `go run ./cmd/game release -target web` and ch09-ship with `go tool nsgo build -target web`, and `tools/startupcheck/smoke-web.mjs` opens each in Playwright's headless Chromium, presses Start, holds the right arrow key for a second, and fails when either frame of the game view is blank, when the two frames do not differ, or on an uncaught page error, a console error or a Go panic. The frames are uploaded as the `web-smoke-screenshots` artifact. To run it locally against a built bundle:

```sh
bunx --bun --package=playwright@1.65.1 playwright install chromium
bunx --bun --package=playwright@1.65.1 node tools/startupcheck/smoke-web.mjs <web-bundle-dir> caverun|starcatcher [screenshot-dir]
```

## Build release packages

`go tool game release` (and the scene editor's Export / Build and Release screens) runs `nsgo build -release` with `GOFLAGS=-tags=release`, applying `build.release_tags` of `nsgo.yaml` on every channel, compiling out development-only packages (`pkg/mcp`, `pkg/tooling/gamedebug`, `pkg/tooling/hotreload`, `pkg/tooling/devstate`, and physics/AI debug drawing), verifying built desktop binaries against leaked debug symbols, and writing `CREDITS.md` beside the packages:

```sh
# Build every export preset in game.yaml (or all six primary targets by default)
go tool game release

# Build store-formatted packages instead of direct installers
go tool game release -channel store -target macos,windows,linux,ios,android
```

`nsgo build` compiles stripped release binaries and writes one directory per target under `<output>/<name>-<version>-<target>`, plus distributable release files. Project templates declare `build.release_tags: [release]` in `nsgo.yaml`, so `nsgo build -release` (and `-channel store` / `-channel steam`) applies the `release` tag automatically without affecting `nsgo dev` or `nsgo test` (do not add `release` to `build.tags`, which applies to development and test builds too). For projects without `build.release_tags`, pass `GOFLAGS=-tags=release`:

```sh
# Build every target configured in nsgo.yaml with build.release_tags applied
go tool nsgo build -release

# Build all targets Go and Xcode can build on this machine
go tool nsgo build -release -target all

# Build store-formatted packages (store and steam channels apply build.release_tags automatically)
go tool nsgo build -channel store -target macos,windows,linux,ios,android
```

`-channel` chooses how packages are formatted and updated:

- **`direct`** (default): direct-download installers and archives (`.dmg`, NSIS `.exe`, `.deb`/Arch/`.AppImage`, `.apk`, `.ipa`, web `.zip`).
- **`store`**: store submission packages (Mac App Store `.pkg`, Microsoft Store `.msix`, Flathub `.tar.gz` + Flatpak manifest, Google Play `.aab`, iOS `.ipa`).
- **`steam`**: unpacked desktop depot directories for macOS, Windows and Linux (with `steam-launch.sh` and bundled GTK 4 on `linux_x64`), without installers, self-updaters or `steam_appid.txt`. See [Shipping on Steam](steam.md) for Steamworks setup, `nsgo-natives.yaml`, SteamPipe uploads, Steam Cloud paths and the Steam Deck checklist.
- **`none`**: skips auto-update feeds while keeping direct packaging.

Pass `-installers=false` if you only want the raw unpacked app directories on desktop targets. Pass `-run` to launch a built package immediately on this machine, a connected device, or a local web server.

### Named export presets and feature overrides

Define multiple presets for the same platform in `game.yaml` by giving each a unique `name`, along with optional `features`, Go build `tags`, and `include` / `exclude` asset globs, plus top-level `overrides` keyed by feature:

```sh
# Build one named preset into <output>/steam-demo with its tags, features and asset filters
go tool game release -preset steam-demo

# Build assets and manifest filtered for that preset
go tool game assets -preset steam-demo
```

Running `go tool game release` without `-preset` builds each named preset into its own `<output>/<name>` subdirectory with its own `GOFLAGS` tags, generated `internal/buildfeatures/features.go`, and filtered assets. At run time, call `project.HasFeature("demo")` to branch on preset or platform features and `gameProject.For(project.Features())` to read the merged `game.yaml` settings. See [Named export presets, feature tags and overrides](project.md#named-export-presets-feature-tags-and-overrides).

### Asset delivery and package caps

When an export preset in `game.yaml` declares `delivery` (`main`, `subpackages`, `remote`, and `caps`), `go tool game release` validates the group mapping against `resources/` before building, lays out each built target directory after `nsgo build`, and enforces the preset's `caps` (`main` and `total` packaged bytes, excluding `remote`):

- On mini game targets (`minigame_wechat`, `minigame_douyin`), `game release` writes the subpackages into `nsgo.yaml`'s `minigame.subpackages` for the length of `nsgo build` (each subpackage named as the preset names it, holding its groups' folders under `resources/`) and puts `nsgo.yaml` back afterwards, so NSGo itself moves the files into `subpackages/<name>/resources/`, declares them in `game.json`, maps them for its runtime and checks WeChat's and Douyin's package limits with them already out of the main package. NSGo loads each one the first time the game reads one of its files. A subpackage name must be what NSGo takes: letters, digits, `_` and `-`, starting with a letter or digit, at most 64 characters, not `nsgo-app`. Without a `delivery`, `game release` leaves `nsgo.yaml` alone, so a hand-written `minigame.subpackages` still works.
- On mini program targets (`miniprogram_*`), for which NSGo has no such key, `game release` moves the subpackage groups into `subpackages/<name>/resources/` after the build and merges their declarations deterministically into `app.json` alongside NSGo's `nsgo-app` module subpackage.
- On both, the layout is applied to the package and to the copy `nsgo build` makes under `<output>/releases/minigame/<platform>` or `<output>/releases/miniprogram/<platform>`, the one `nsgo publish miniprogram` uploads, and a preset that names only its platform (`minigame`, `miniprogram`) is laid out for each target it builds.
- On web, desktop, and mobile targets without subpackages, `subpackages` collapse into the main package so one `game.yaml` serves every target.
- Groups listed under `remote` are removed from the built package (after `nsgo build`, so on a mini game they still count toward NSGo's own main package check) and written to `<output>/remote/<target>/` with content-hashed filenames and a canonical `remote.yaml` manifest for CDN hosting (`remote.With` in `pkg/assets/remote`).
- If either `caps.main` or `caps.total` is exceeded, `game release` fails and prints the exceeded byte counts alongside the largest files per package. See [Asset delivery](project.md#asset-delivery) and [Assets](assets.md#delivery-per-export-preset) for the YAML format and runtime `SubpackageHost` loading.

### Plugin build hooks

Editor plugins that set [build hooks](editor.md#build-hooks-1281) (`editor.Plugin.BuildHooks`) run around `go tool game release` as they do on the editor's Build and Release screen. `game release` does not link a project's plugins, so when `game.yaml` lists any under `plugins:` it runs the project's own editor command, found as [`game editor`](cli.md#editor) finds it, with `-build-hook before -build-info <file.json>` before each `nsgo build` and `-build-hook after` once the packages are verified and the credits file is written, once per preset build. The JSON file describes that build: the project directory, the preset's platform, its targets, the output directory, the channel and whether it is a dry run. The command opens the project without a window, prints the hooks it runs (`build hooks before: levels`), and runs them in `plugins:` order; a hook's error names its plugin and stops the release before anything later runs.

```sh
# List the hooks and let them check what they would do, without building or writing anything
go tool game release -dry-run
```

`-dry-run` runs the hooks with `BuildInfo.DryRun` set, around the printed `nsgo build` command, so they are listed and can check their inputs while `BuildInfo.WriteFile` writes nothing. A project that lists plugins but has no editor command of its own skips the hooks with a note; run `go tool game generate editor` to add one. A project that lists no plugins runs no editor command at all.

## Sample game builds

Prebuilt playable packages of Cave Run (`examples/caverun`), built with `go tool game release`, are attached to every release on [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases) (see the **Sample game (Cave Run)** section of the [latest release](https://github.com/nsgo-dev/nsgo-game/releases/latest)):

- **Web**: `cave-run-<version>-web.zip` (static WebAssembly bundle)
- **Android**: `cave-run-<version>-android-arm64.apk` (signed with the release key so newer releases install directly over earlier ones)
- **macOS**: `cave-run-<version>-macos-arm64.dmg` and `cave-run-<version>-macos-x64.dmg` (signed and notarized with Developer ID)
- **Windows**: `cave-run-<version>-windows-x64-setup.exe`
- **Linux**: `cave-run-<version>-linux-x64.deb`, `cave-run-<version>-linux-x64.pkg.tar.gz`, and `cave-run-<version>-linux-x64.AppImage`
- **Credits & checksums**: `CREDITS.md` and a `.sha256` file for every package

iOS `.ipa` builds are not attached to GitHub Releases because iOS distribution requires TestFlight or the App Store.

## Credit your assets

Most licenses an asset comes under, Creative Commons Attribution and the SIL Open Font License among them, ask for its author and license to be shipped with the game. Record them in the `credit` section of the import settings sidecar beside each asset (`hero.png.import.yaml`); `go tool game release`, which runs `nsgo build` for every platform, then writes `CREDITS.md` beside the packages, for the store or download page, and refuses to build while an asset in `game.yaml`'s `assets` section has no credit. `go tool game credits` checks the credits and prints the file without building; `go tool game credits -out resources/CREDITS.md` before the release puts it in every package too, since `nsgo build` copies the `resources` folder into each one ([Command Line](cli.md#credits)). Assets the game loads from outside the `assets` section are not listed, so credit those yourself.

## Targets

This table covers build packaging and store formats for the six primary build targets; see [Platform support](platforms.md) for which runtime features work on each target, the status of experimental targets (HarmonyOS, tvOS, watchOS, mini programs and mini games), and links to upstream gaps.

| Platform | Target names | Direct build (`-channel direct`) | Store build (`-channel store`) | Host requirements |
| --- | --- | --- | --- | --- |
| macOS | `macos_arm64`, `macos_x64` (`macos`) | `.app` + `.dmg` | Sandboxed `.pkg` | macOS for signing/notarization |
| Windows | `windows_x64`, `windows_arm64` (`windows`) | `.exe` bundle + NSIS installer | `.msix` | Any host (Go cross-compiles) |
| Linux | `linux_x64`, `linux_arm64` (`linux`) | Binary bundle + `.deb`, Arch pkg, `.AppImage` | `.tar.gz` + AppStream + Flatpak manifest | Any host (Go cross-compiles) |
| Web | `web` | Static WebAssembly site + `.zip` | Same static site | Any host |
| iOS | `ios`, `ios_simulator` | `.ipa` | `.ipa` | macOS + Xcode |
| Android | `android_arm64` (`android`), `android_x64` | `.apk` | `.aab` | Any host (`android_x64` needs NDK) |

Consoles (Nintendo Switch, PlayStation and Xbox) are not targets: their SDKs are under NDA and need C toolchains, and NSGo is Go only.

### macOS

Build Apple Silicon, Intel, or both:

```sh
go tool nsgo build -target macos
```

- **Code signing**: without an identity, the macOS app bundle is left unsigned, and any entitlements it declares are written to `<App>.entitlements` beside the `.app` for signing it yourself. `-sign -` signs it ad hoc, which suits local testing only: Gatekeeper rejects it when downloaded. For direct distribution, pass a Developer ID Application certificate via `sign.identity` or `-sign`:
  ```sh
  go tool nsgo build -target macos -sign "Developer ID Application: Example Studio (TEAMID)"
  ```
- **Notarization**: to open on other Macs without Gatekeeper warnings, configure a keychain profile (`xcrun notarytool store-credentials`) in `sign.notarize` or pass `-notarize <profile>`. In CI, set the App Store Connect API key environment variables `NSGO_NOTARY_KEY` (path to `.p8`), `NSGO_NOTARY_KEY_ID` and `NSGO_NOTARY_ISSUER`. `nsgo build` submits the `.dmg` (or zipped `.app`), waits for approval, and staples the ticket to both the `.app` and `.dmg`.
- **Mac App Store**: set `macos.category` (for example `public.app-category.games`), `sign.macos_profile` (Mac App Store provisioning profile) and optionally `sign.installer` (Mac Installer Distribution identity), then build with `-channel store`:
  ```sh
  go tool nsgo build -channel store -target macos
  ```
  `nsgo build` signs the app in the App Sandbox and packages a `.pkg` installer ready for `go tool nsgo publish macos`, as [Publish to the stores](#publish-to-the-stores) describes.

### Windows

Build x64, ARM64, or both:

```sh
go tool nsgo build -target windows
```

- **Direct distribution**: produces the application directory and an NSIS setup installer (`-installers=true`, default). Set `windows.publisher` and `copyright` in `nsgo.yaml` to populate executable metadata and uninstall entries.
- **Code signing**: sign executables and the installer to prevent SmartScreen warnings. Pass a PKCS#12 `.pfx` certificate with `-certificate` (or `sign.certificate`) and provide its password in `NSGO_CERTIFICATE_PASSWORD`, plus an RFC 3161 timestamp server (`-timestamp-url` / `sign.timestamp_url`, defaults to `http://timestamp.digicert.com`):
  ```sh
  NSGO_CERTIFICATE_PASSWORD="$PFX_PASSWORD" \
    go tool nsgo build -target windows -certificate certs/win.pfx
  ```
  For hardware tokens or cloud signing services, use `-sign-command` (or `sign.sign_command`) where `%1` stands for each file path.
- **Microsoft Store**: set `windows.store.identity`, `windows.store.publisher` (`CN=...`) and `windows.store.publisher_name` from Partner Center, then build with `-channel store` to produce an `.msix` package (left unsigned so the Store signs it on publication):
  ```sh
  go tool nsgo build -channel store -target windows
  ```

### Linux

Build x64, ARM64, or both:

```sh
go tool nsgo build -target linux
```

- **Direct distribution**: builds `.deb` (Debian/Ubuntu), Arch packages and `.AppImage` bundles. Configure desktop metadata in `nsgo.yaml`:
  ```yaml
  linux:
    categories: [Game]
    maintainer: "Example Studio <games@example.com>"
    summary: "A 2D adventure game"
    license: MIT
  ```
  Add extra runtime dependencies with `linux.depends` and `linux.recommends` if your game ships helper binaries.
- **Flathub / Flatpak**: build with `-channel store` to emit `.tar.gz` archives containing `<id>.metainfo.xml` AppStream metadata and a `flatpak/<id>.yml` manifest targeting the GNOME runtime (`linux.flatpak_runtime` overrides the default runtime version). Submit the manifest to Flathub or build locally with `flatpak-builder`.

### The web

Build the static WebAssembly bundle:

```sh
go tool nsgo build -target web
```

Test the production build locally before deploying:

```sh
go tool nsgo build -target web -run
```

`dist/<name>-<version>-web/` contains the HTML, JS, hashed WebAssembly module, precompressed Brotli (`.wasm.br`) and gzip (`.wasm.gz`) copies beside it, and `resources/` files, and `nsgo build` also writes a `.zip` archive in the releases directory. Upload the directory contents to any static host (GitHub Pages, Cloudflare Pages, Netlify, itch.io, or S3). Remember that browsers gate audio behind the first user gesture (see [sound](sound.md)).

- **Offline caching**: set `web.offline: true` in `nsgo.yaml` to emit a content-verified service worker (`nsgo-sw.js`) that caches the release after its first launch so repeat visits start quickly without re-downloading unchanged files.
- **Download progress bar**: while the `.wasm` module downloads before Go starts, NSGo's loader (`nsgo.js`) appends a `<progress class="nsgo-load-progress">` bar automatically. Replace it on the game's own page by pointing `web.host` in `nsgo.yaml` at a JS module that exports `onProgress({ loaded, total })` (`total` is `null` if unknown, and `onProgress(null)` clears the UI when startup finishes), or pass `onProgress` to `mount(element, url, options)` when embedding. See [Small downloads and fast starts](small-downloads.md) for the full web and mobile first-load walkthrough.

#### Hosting and embedding

Keep the generated names and headers when you upload the directory. The browser can compile a streaming module only when the `.wasm` response is `Content-Type: application/wasm`; an `application/octet-stream` response still works but buffers the module first. The loader always requests the `.wasm` file, so the `.wasm.br` and `.wasm.gz` copies beside it help only when the host answers that request with a copy's bytes, its `Content-Encoding` and `Vary: Accept-Encoding`; a header rule on the `.wasm.br` path alone never applies.

| Host | Recommended setup |
| --- | --- |
| GitHub Pages | Upload the directory as-is. Pages gzips the `.wasm` response on the fly but never serves the `.wasm.br` or `.wasm.gz` copies, and it has no setting for `Cache-Control`. |
| Netlify | Netlify compresses responses itself and does not serve the adjacent copies for a `.wasm` request. Use a `_headers` file to add `Cache-Control: public, max-age=31536000, immutable` to the hashed module, loader and resource names. |
| Cloudflare Pages | Use a Pages Function (static redirects cannot match `Accept-Encoding`) to answer a `.wasm` request with `.br`/`.gz` by `Accept-Encoding`, set `Content-Type: application/wasm`, `Content-Encoding` and `Vary`, and cache hashed files for a year. |
| S3/CloudFront | Upload the `.wasm.br` and `.wasm.gz` objects with `Content-Type: application/wasm`, their `Content-Encoding` and `Cache-Control` metadata, and add a CloudFront Function that rewrites a `.wasm` request to one of them by `Accept-Encoding`. Include `Accept-Encoding` in the cache key so Brotli and gzip are cached separately. |
| nginx | Enable `gzip_static on` and, with the `ngx_brotli` module, `brotli_static on`, keep `types { application/wasm wasm; }`, and send immutable caching for the hashed files. |

When embedding the game, give its iframe the permissions it needs:

```html
<iframe src="game/index.html" allow="autoplay; fullscreen; gamepad" allowfullscreen></iframe>
```

A sandboxed iframe needs `allow-scripts` and `allow-same-origin` in its `sandbox`, plus `allow-pointer-lock` when the game uses pointer-lock mouselook. Without `allow-same-origin`, browser storage and an offline worker use a unique origin and cannot share the game's normal save data. Keep each game on its own origin or namespace its storage keys when a portal hosts several games, because web save storage and quota are shared by origin. Audio and fullscreen still require a user gesture, and iPhone Safari does not provide element fullscreen, so use the page's fullscreen fallback there.

#### Web host bridge

An embedding page drives a game through NSGo's host channel; `pkg/hostbridge` turns that channel into one stable contract, so a portal's JavaScript works the same for every game built on this layer instead of each game registering its own event names. Posts reach the host in the order the game makes them.

| From | Event | Payload | Meaning |
| --- | --- | --- | --- |
| Host | `pause` | none | Pause the loop. |
| Host | `resume` | none | End the host pause; the loop resumes unless the game itself is paused. |
| Host | `mute` | none | Suspend the mixer, including pause-exempt sounds and music. |
| Host | `unmute` | none | Release the host's suspension. |
| Game | `loadingProgress` | `{loaded, total}` | Items loaded so far out of the group watched with `WatchGroup`. |
| Game | `loaded` | none | The watched group finished loading. |
| Game | `gameplayStart` | none | The player entered gameplay. |
| Game | `gameplayStop` | none | Gameplay stopped, such as at a pause menu, results screen or game over. |

Wire the bridge once where the game creates its loop and mixer, and tell it the first asset group:

```go
bridge := hostbridge.Attach(cx, &loop, mixer)
bridge.WatchGroup(manager.Group("first"))
```

`WatchGroup` takes an `*assets.Group`, or anything else with its `Loaded`, `Total` and `Done` methods for a game that loads without an `assets.Manager`. It posts the group's starting counts, every change while it loads, and then `loaded`; it keeps a portal's loading bar moving after the module download ends. Call `GameplayStarted` and `GameplayStopped` around play, as `examples/caverun` does when it enters play, pauses, resumes, wins or loses.

Pause and mute are host-owned holds on top of the game's own state. A `pause` hold composes with `Loop.SetPaused`, so a game paused before or during a host pause stays paused after `resume`, and unpausing the game while a host hold is active waits until `resume`. Two `mute` events hold one mixer suspension and one `unmute` releases it, so another part of the game suspending sound (a cutscene, for example) keeps its own hold. Everything is a no-op on a target without a host, so the same code runs in a desktop build and in tests.

**Host module example.** The game's own page reaches the same channel through a JavaScript host module named by `web.host` in `nsgo.yaml`. The loader calls the module's `createHost(player)` before the app starts; `player.hostEvent(name, payload)` sends the host events, and the object `createHost` returns answers the app's calls in `call(name, args)` and handles its posts in `post(name, data)`. The loader requires `call` even though this game makes no calls. This module forwards the contract to the Poki SDK and runs the pause-and-mute side around a commercial break. It is an example, not a shipped file:

```js
// web/host.js: a host module for a game published to a portal. The page loads
// the portal's SDK before the app; nsgo.yaml names this module with web.host.
let player

export async function createHost(p) {
  player = p
  await PokiSDK.init()
  const bar = document.querySelector("#game-loading progress")
  return {
    // The app's calls. This game makes none, but the loader requires the
    // function; a call this module does not answer fails with its message.
    call(name) {
      throw new Error(`the host does not answer ${name}`)
    },
    // The game's posts.
    post(name, data) {
      switch (name) {
        case "loadingProgress":
          if (bar && data.total > 0) bar.value = data.loaded / data.total
          break
        case "loaded":
          PokiSDK.gameLoadingFinished()
          break
        case "gameplayStart":
          PokiSDK.gameplayStart()
          break
        case "gameplayStop":
          PokiSDK.gameplayStop()
          break
      }
    },
  }
}

// The page starts a break with
// window.dispatchEvent(new Event("portal-ad-break")). Poki has no pause or
// mute call of its own, and its break callback may not run, so the game is
// paused and muted first and restored after the promise settles.
window.addEventListener("portal-ad-break", async () => {
  player.hostEvent("pause", null)
  player.hostEvent("mute", null)
  await PokiSDK.commercialBreak()
  player.hostEvent("resume", null)
  player.hostEvent("unmute", null)
})
```

When the page embeds the game itself with `mount(element, url, options)`, it receives the player from `mount` and can call `player.hostEvent` directly around its own pause UI or ad break without a module. CrazyGames' SDK v3 provides matching `SDK.game.loadingStart` and `loadingStop`, `gameplayStart` and `gameplayStop` calls; its ad callbacks are the place to send `pause` and `mute` on `adStarted` and `resume` and `unmute` on `adFinished` or `adError`.

#### Web portals

Poki, CrazyGames and Newgrounds expect a self-contained web folder (or a single `.zip` with `index.html` at the archive root) that loads every asset over relative paths, respects the portal's lifecycle and audio rules, and never leaves keyboard or audio stuck during an ad break.

**Single-folder upload.** Build with `go tool nsgo build -target web` and upload `dist/<name>-<version>-web/` (or the release `.zip` archive NSGo produces beside it). Keep all runtime media inside `resources/` so every path resolves relative to `index.html`, do not hardcode absolute origins, and namespace `core.Storage` keys per game because portals often host multiple games on a shared origin.

**Wiring `liveops.Portal` in `game.yaml` and Go.** Declare `portal:` in `game.yaml` (`provider: auto`, `poki`, `crazygames`, or `none`, plus optional `scriptURL` for local testing) and pass `gameProject.Portal.EffectiveProvider()` together with your `hostbridge.Bridge` and `input.Actions` to `liveops.NewPortal`:

```yaml
portal:
  provider: auto
```

`auto` inspects `window.location.hostname`, `document.referrer` and already-loaded SDK globals on `js/wasm`, and degrades to `liveops.PortalNone` on desktop, mobile and tests so one codebase ships everywhere. See `examples/slidegem` for a complete example wired to `hostbridge` and `liveops.Portal`.

**What each portal checks during QA:**

| Portal | Lifecycle & ads | Audio, input & platform checks |
| --- | --- | --- |
| **Poki** | `PokiSDK.init()`, `gameLoadingFinished()` once the first playable scene is ready, `gameplayStart()` when active play starts, `gameplayStop()` at menus, pause and game over, `commercialBreak()` between rounds, `rewardedBreak()` for opt-in rewards. | Game loop paused, mixer suspended and held keys reset (`input.Actions.Reset`) before every break; audio and loop restored only after the break promise settles; reward granted **only** when `rewardedBreak()` resolves `true` (never on rejection, `false` or timeout). |
| **CrazyGames (SDK v3)** | `SDK.init()`, `game.loadingStart()` / `loadingStop()`, `gameplayStart()` / `gameplayStop()`, `happytime()` on wins or milestones, `ad.requestAd("midgame" \| "rewarded", {adStarted, adFinished, adError})`. | Respect `game.settings.muteAudio` on startup and across `addSettingsChangeListener` changes; keep the game muted after an ad break if `muteAudio` is still `true`; pause, mute and reset input across ads; never grant rewarded bonuses on `adError` or timeout. |
| **Newgrounds** | Declare medal IDs under `platforms.newgrounds` in `achievements.yaml` (`achievements.NewgroundsReporter`) and scoreboard IDs under `newgrounds` in `leaderboards.yaml` (`leaderboard.WithNewgrounds`). | Newgrounds passes `ngio_session_id` in the iframe query string (read automatically on `js/wasm` when `SessionID` is omitted). Configure AES-128 `EncryptionKey` when encryption is enabled in Project Settings, and keep the game playable when a guest plays without a signed-in session (`ErrUnauthenticated`). |

**Testing with local SDK modes:**

- **Poki**: test with the Poki SDK local harness or Poki Inspector (`poki-sdk.js` enters local debug mode on `localhost`, or point `portal.scriptURL` at a local stub) and verify the console sequence: `init` -> `gameLoadingFinished` -> `gameplayStart` -> `gameplayStop` -> `commercialBreak` -> `rewardedBreak` (both `true` and `false`/error outcomes).
- **CrazyGames**: run `go tool nsgo build -target web -run` inside CrazyGames' local QA Tool (SDK v3 automatically serves local simulated ads on `localhost`), toggle `muteAudio` before and during an ad break, and verify both `adFinished` and simulated `adError` paths restore gameplay without granting rewards on error.
- **Newgrounds**: upload a preview ZIP to Newgrounds Project Preview (or pass `Debug: true` and a test `SessionID` / mock `HTTPClient` locally) and verify `App.checkSession`, `Medal.unlock`, `ScoreBoard.postScore` and `ScoreBoard.getScores` in the Newgrounds.io debug log.

### iOS

Requires macOS with Xcode installed. Build for physical devices (`.ipa`) or the simulator:

```sh
go tool nsgo build -target ios
go tool nsgo build -target ios_simulator
```

- **Signing**: provide an App Store, Ad Hoc or Development provisioning profile matching `id` via `sign.profile` (or `-profile`). `nsgo build` automatically selects the matching signing identity from your keychain, or you can specify it explicitly with `sign.identity` (or `-sign`).
- **Store submission**:
  - Upload the signed store `.ipa` to App Store Connect / TestFlight with `go tool nsgo publish ios`, as [Publish to the stores](#publish-to-the-stores) describes.
  - Increment `build_number` (`CFBundleVersion`) for every upload.
  - Configure iPad multitasking and screen orientations with `apple.requires_full_screen` and `apple.orientations` (`portrait`, `portrait_upside_down`, `landscape_left`, `landscape_right`), and add any required `Info.plist` entries under `apple.info`. `apple.orientations` declares the orientations a full-screen iPad allows, while the runtime request from `cx.RequestOrientation` applies on both the iPhone and the iPad (see [Orientation on phones](screen.md#orientation-on-phones)). On an iPad, UIKit allows only the orientations both lists share, so list every orientation the game requests, such as `landscape_left` and `landscape_right` for a landscape game; a request with nothing in common with `apple.orientations` leaves the iPad no valid orientation.

### Android

Build ARM64 (needs only Go — `CGO_ENABLED=0`, no Android SDK or NDK required):

```sh
go tool nsgo build -target android_arm64
```

To also build `android_x64` (for x86_64 emulators or Chromebooks), install an Android NDK and pass `-target android_arm64,android_x64`.

- **Create an upload key**: use the JDK's `keytool` to create a PKCS#12 upload keystore, answer its identity prompts, and choose strong passwords when prompted. Keep the file and passwords out of version control and back them up securely:
  ```sh
  mkdir -p certs
  keytool -genkeypair -v -keystore certs/upload.p12 -storetype PKCS12 -alias upload -keyalg RSA -keysize 2048 -validity 10000
  ```
- **Signing**: configure the PKCS#12 or JKS keystore via `sign.keystore` (or `-keystore`) and `sign.key_alias` (or `-key-alias`). Never commit passwords to `nsgo.yaml`; pass them via environment variables:
  ```sh
  NSGO_KEYSTORE_PASSWORD="$STORE_PW" NSGO_KEY_PASSWORD="$KEY_PW" \
    go tool nsgo build -channel store -target android_arm64 \
    -keystore certs/upload.p12 -key-alias upload
  ```
  Without a keystore, `nsgo build` signs APKs with the project's debug key (for sideloading only, rejected by Google Play).
- **Google Play**: build with `-channel store` to produce a signed `.aab` (Android App Bundle), then upload it with `go tool nsgo publish -target android`, as [Publish to the stores](#publish-to-the-stores) describes. Increment `build_number` (`versionCode`) on every upload, set `android.target_sdk` to Google Play's current required API level (`minSdkVersion` is 28), and declare any extra permissions under `android.permissions`.
- **Mainland China stores (no Google Play Services) & HarmonyOS**: for publishing approval (版号/ISBN), MIIT APP filing, first-launch privacy consent, signed `.apk` distribution across Huawei AppGallery, Xiaomi, OPPO, vivo, Honor and TapTap, online-package fallbacks without Google services, and HarmonyOS / mini program preview status, see [Releasing in Mainland China](shipping-china.md).
- **Orientation**: the manifest does not fix an orientation; the game requests the one it plays in at runtime with `cx.RequestOrientation` (see [Orientation on phones](screen.md#orientation-on-phones)).

### WeChat and Douyin mini game and mini program publishing

Review uploads on the Build and Release screen has WeChat and Douyin mini game destinations (`PublishDestWeChatGame`, `PublishDestDouyinGame`) and mini program destinations (`PublishDestWeChat`, `PublishDestDouyin`). A `minigame` or `miniprogram` export preset's row uploads to the destination of the first WeChat or Douyin target the preset lists; a preset that lists no targets builds every target of its platform, WeChat first, so it uploads to WeChat. `SetReleaseUploadDestination` points a row at another destination. The row's artifact is the directory `nsgo build` copies the project to, `<output>/releases/minigame/<platform>` or `<output>/releases/miniprogram/<platform>`, which is what `nsgo publish miniprogram` uploads.

The AppID is read from `nsgo.yaml`, from the keys NSGo builds with (see [Releasing in Mainland China](shipping-china.md)): `minigame.appid.wechat` or `minigame.appid.douyin` for a mini game, falling back to `miniprogram.appid.<platform>` as `nsgo build` does, and `miniprogram.appid.<platform>` for a mini program; the row shows it or names the missing key. The AppID is not a secret: the AppID typed into the key form's account field, or passed to `SetMiniProgramAppID`, is checked (`wx` or `tt` followed by letters and digits) and written to that key of `nsgo.yaml` with its other keys and comments kept, while the upload key goes only to the system keychain.

The key is optional. With one, a WeChat upload runs `miniprogram-ci` with it and a Douyin mini program gives it to `tma` as its token; without one, `nsgo publish miniprogram` drives the logged-in WeChat DevTools, `tmg` (Douyin mini games, which take no key) or `tma` on this machine. The description field under the rows (`SetReleaseUploadDescription`) sets `-desc`, at most 200 characters on one line; left empty, `nsgo publish` uses `nsgo <version>`.

Each row has two more controls, which work on the built release directory:

- **Preview on phone** (`PreviewMiniProgram`): runs `nsgo publish miniprogram -preview=<png>`, which uploads a preview build. The vendor tool writes a QR image that only the app's administrators, developers and testers can scan; the row shows that image and keeps it in the build output directory as `<target>-preview.png`. The editor never encodes a QR code of its own, and a preview is not recorded as a release.
- **Check upload IP** (`CheckMiniProgramUploadIP`): runs `nsgo publish miniprogram -check` with the saved key, which previews a throwaway project to ask WeChat whether the key's IP allowlist takes this machine. When it does not, the row names the address the vendor saw as the one to add (`MiniProgramStatus.ReportedIP`, `ParseMiniProgramRefusedIP`); a public-IP lookup would report a proxy's address instead.

A preview, an IP check or an upload that the vendor refuses for the key itself (`IsMiniProgramKeyRejection`) marks the saved key as rejected (`MiniProgramStatus.KeyRejected`); the mark clears when a newer key is saved. Only the person can start a preview, an IP check or an upload: an agent's call is refused (`ErrMiniProgramPersonOnly`, `ErrUploadRequiresPersonConfirmation`) whatever the permission profile. The key never reaches a snapshot, a log line or an error: every copy of it and of each of its lines, PEM blocks and paths to key files are removed from the tool's output.

Before a person-confirmed upload starts, `ValidateMiniProgramPreflight` checks the AppID, a `major.minor.patch` version (such as `1.2.3`), the description and, when there is a key, that it is at least 16 bytes, and, when it is given a source IP and an allowlist, that the address falls inside one of the allowlisted prefixes. The upload runs `nsgo publish miniprogram -target <target> -version <version> [-desc=<text>] <release directory>`. Uploads, previews and checks pass the key in `NSGO_MINIPROGRAM_UPLOAD_KEY` and are stopped after 180 seconds. A mini program's AppID goes in `NSGO_MINIPROGRAM_APP_ID`; for a mini game the editor sets none and removes one inherited from its environment, and `nsgo publish` reads `nsgo.yaml` as `nsgo build` does. An `Editor.ReleaseUploader` of your own receives the same requests (`ReleaseUploadRequest.MiniProgramAction`, `Description`, `PreviewQRPath`).

### Epic Games Store

Desktop games shipping on the Epic Games Store bind the Epic Online Services (EOS) C SDK dynamically through `purego` in [`pkg/online/eos`](epic.md) with no cgo. Download the EOS C SDK from the Epic Developer Portal, copy the per-OS shared library (`libEOSSDK-Mac-Shipping.dylib`, `EOSSDK-Win64-Shipping.dll`, `libEOSSDK-Linux-Shipping.so`) and Epic's SDK license file into a game-local Go package (for example `internal/eoslib/`), and declare them in `internal/eoslib/nsgo-natives.yaml`:

```yaml
version: 2
libraries:
  macos_arm64:
    - name: libEOSSDK-Mac-Shipping.dylib
      path: lib/macos/libEOSSDK-Mac-Shipping.dylib
      sha256: "<64-hex-sha256-of-libEOSSDK-Mac-Shipping.dylib>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  macos_x64:
    - name: libEOSSDK-Mac-Shipping.dylib
      path: lib/macos/libEOSSDK-Mac-Shipping.dylib
      sha256: "<64-hex-sha256-of-libEOSSDK-Mac-Shipping.dylib>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  windows_x64:
    - name: EOSSDK-Win64-Shipping.dll
      path: lib/windows-x64/EOSSDK-Win64-Shipping.dll
      sha256: "<64-hex-sha256-of-EOSSDK-Win64-Shipping.dll>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  windows_arm64: []
  linux_x64:
    - name: libEOSSDK-Linux-Shipping.so
      path: lib/linux-x64/libEOSSDK-Linux-Shipping.so
      sha256: "<64-hex-sha256-of-libEOSSDK-Linux-Shipping.so>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  linux_arm64: []
  ios: []
  ios_simulator: []
  tvos: []
  tvos_simulator: []
```

- Import the package (for example `_ "example.com/mygame/internal/eoslib"`) in your desktop build so NSGo copies each library into the packaged app before signing (`<Name>.app/Contents/Frameworks/libEOSSDK-Mac-Shipping.dylib` on macOS, beside `<Name>.exe` on Windows, and beside `<Name>` on Linux). `eos.Open` probes those exact paths automatically.
- Keep the proprietary EOS SDK binaries out of public repositories and fetch them in CI from a private artifact store.
- Configure `eos.productId`, `eos.sandboxId`, `eos.deploymentId` and `eos.clientId` in `game.yaml`, call `cfg.WithArgs(os.Args[1:])` so launcher flags (`-AUTH_TYPE=exchangecode -AUTH_PASSWORD=<code>`) and Dev Auth Tool flags (`-AUTH_TYPE=developer -AUTH_LOGIN=localhost:6547 -AUTH_PASSWORD=<name>`) are picked up automatically, and build unpacked desktop directories with `go tool game release -installers=false` for Epic's BuildPatchTool upload. See [eos](epic.md) for achievements, leaderboards and rich presence wiring.

## Store listings

Keep store metadata in version control as YAML and Markdown under `store/`, or change the directory with `store.dir` in `nsgo.yaml`:

```text
store/
  listing.yaml              # version: 1, default_locale, app_store and google_play settings
  en-US/
    listing.yaml            # version: 1, title, subtitle, short_description, keywords and URLs
    description.md          # full description; can instead be the YAML description field
    release_notes.md        # what's new; can instead be the YAML release_notes field
    promotional_text.md     # optional App Store promotional text
    screenshots/
  zh-Hans/
    listing.yaml
    description.md
    release_notes.md
    screenshots/
```

Both levels of `listing.yaml` require `version: 1` and refuse unknown fields. Canonical locale directories map to each store's locale automatically; `app_store.locale` and `google_play.locale` can override the mapping. `app_store.bundle_id`, `app_store.version` and `google_play.package_name` default to the identity synchronized from `game.yaml`. See [NSGo's building guide](https://nsgo.dev/docs/building/#store-listings) for every field, media type and store-specific override.

Validate every locale before a release:

```sh
go tool nsgo publish -store all -dry-run
```

This checks required fields, locale codes, URL schemes, media files and counts, and each store's character limits without reading credentials or making HTTP requests. The limits include 30 characters for either store's title, 80 for a Google Play short description, 4000 for either full description, and 500 for Google Play release notes. App Store Connect also limits subtitles to 30, keywords to 100, promotional text to 170 and release notes to 4000 characters.

To upload the validated metadata, run `go tool nsgo publish -store appstore,play`; add `-track production` with `-store play` to update that track's release notes. App Store Connect reads `NSGO_APP_STORE_KEY`, `NSGO_APP_STORE_KEY_ID` and `NSGO_APP_STORE_ISSUER`, falling back to the corresponding `NSGO_NOTARY_*` variables. Google Play reads `NSGO_PLAY_SERVICE_ACCOUNT`. Credentials come from the environment, never the listing files.

### Store screenshot plan

`store/capture.yaml` records which scene, input recording and frame make each store screenshot and cover, and the sizes each store needs, so the set can be rebuilt after an art pass and a diff shows what changed:

```yaml
version: 1
shots:
  - name: title
    scene: scenes/title.scene.yaml
    frame: 30
    output: title
    sizes:
      - preset: itch_cover
      - preset: minigame_share
  - name: boss
    scene: scenes/boss.scene.yaml
    recording: recordings/boss.replay.yaml
    time: 2.5
    output: play/boss
    sizes:
      - preset: google_play
      - width: 2796
        height: 1290
```

Each shot names a scene and optionally a `.replay.yaml` input recording or a playtest `bot` (with optional `seed`), both relative to the project (a shot without a scene is drawn by the game's own Go code, which renders it through `storecapture.Render` with `WithCapture`, as a project template's gallery test does; `go tool game capture` refuses it and `-check` still verifies its images), the fixed-step `frame`, `time` in seconds, or `frames` range (`start`, `end`, optional `fps`) to capture (at most one; none means the first frame), an `output` name, and its `sizes`, each a `preset` or an explicit `width` and `height`. A single-frame shot's image at each size is `<output>-<width>x<height>.png` under the media directory, `store/media` by default (which `store/<locale>/listing.yaml` can reference via `../media/<output>-<width>x<height>.png`, or point `-out` directly at a listing's `screenshots` folder), while a `frames` shot writes an image sequence (`frame-000001.png` ... and `movie.yaml`) under `<output>-<width>x<height>/`. The presets are `app_store_iphone` (1290x2796), `app_store_ipad` (2064x2752), `google_play` (1920x1080), `google_play_feature` (1024x500), `itch_cover` (630x500) and `minigame_share` (1280x720); a landscape App Store screenshot is an explicit size. Covers validated with `storecapture.ValidateCover` must be at least 960x540 and within 5% of 16:9. A shot named `gallery` is a project template's gallery cover and has exactly one size, 1280x720, or 720x1280 for a portrait template; a shot named `preview` is its hover clip frame sequence, requires `frames`, and has exactly one size at most 864x486 landscape or 486x864 portrait ([template gallery media](templates.md#template-gallery-media)). The plan needs `version: 1`, refuses unknown fields, paths outside the project and two outputs with the same path, and encodes back to the same bytes.

`go tool game capture` and the Build and Release screen's **Capture store media** action share one code path (`storecapture.Run`). Each shot runs its scene and optional input recording in deterministic fixed-step mode through `gamedebug.RecordMovie` (`storecapture.Render`), rasterizes every target size, verifies that every PNG matches its target dimensions and aspect ratio, and writes it under `-out` (`store/media` by default). A shot whose `frame`, `time` or `frames.end` comes after its recording's last step, or after a `StepFunc` reports the run over with `storecapture.ErrRunEnded`, fails with the step it ended at, and the `gallery` and `preview` shots fail when any captured frame is blank, every pixel one color. Pass `-shot name` to capture one shot, or `-check` to verify existing PNGs without rendering.

Before publishing, `go tool game release` and the Build and Release screen warn when a destination's store listing media are missing, do not match `store/capture.yaml`, or still use template placeholders, and when the title in `game.yaml` is still a template default.

## Publish to the stores

Create the app records in App Store Connect and Google Play Console before uploading. NSGo uploads builds and store metadata, but you still submit the processed build for review in each store.

For App Store Connect and TestFlight, sign an iOS `.ipa` with an App Store distribution profile or a macOS store `.pkg` with the team's installer identity. On a Mac with Xcode, set `NSGO_APP_STORE_KEY` to an App Store Connect `.p8` key's path or contents, and set `NSGO_APP_STORE_KEY_ID` and `NSGO_APP_STORE_ISSUER`; give the key access to the app and permission to upload builds. Then pass the signed package to the matching command:

```sh
go tool nsgo publish ios path/to/MyGame.ipa
go tool nsgo publish macos path/to/MyGame.pkg
```

The command checks the bundle's build number, uploads the package and reports Apple's processing result. Increment `build_number` before the next upload. macOS build numbers increase across all app versions; iOS can restart the sequence for a new version.

For Google Play, enable the Google Play Developer API and give a service account permission to release the app to the chosen track. Set `NSGO_PLAY_SERVICE_ACCOUNT` to the service-account JSON key's contents or file path, build a signed App Bundle, and publish it:

```sh
GOFLAGS=-tags=release go tool nsgo build -channel store -target android
go tool nsgo publish -target android -track internal
```

`publish` finds the current project version's `.aab` in `build.output/releases`. If more than one matches, pass the desired `.aab` path after the flags. The track can be `internal`, `production` or a closed track's ID. NSGo reads the package name and version code from the bundle, requires a version code higher than every release on that track, uploads the bundle and commits the release.

### Publish records

Each successful upload from the editor's Build and Release screen (itch.io, Google Play internal testing or TestFlight) is recorded in `.game/publish/<destination>.yaml`, under the `.game` folder a project leaves out of version control. The record holds the last upload's version, `build_number` from `nsgo.yaml`, artifact name, SHA-256, size, upload time, result URL and outcome, plus the time of each store-console step a person confirmed. The file is versioned (`version: 1`), refuses unknown fields, is written atomically and never contains a credential. A new upload clears the confirmations for the previous version and keeps the app-level ones, such as the store account.

## Store compliance

Use `nsgo.yaml` to track the release questionnaires that remain outside the package:

```yaml
compliance:
  app_store: { age_rating: false }
  google_play: { data_safety: false }
  steam: { content_survey: false }
```

Set an entry to `true` after completing its questionnaire. A matching `-channel store` or `-channel steam` build reminds you about entries still set to `false`; omit entries you do not want to track.

- Complete the [age rating questionnaire](https://developer.apple.com/help/app-store-connect/manage-app-information/set-an-app-age-rating) and [App Privacy details](https://developer.apple.com/help/app-store-connect/manage-app-information/manage-app-privacy) in App Store Connect. Answer the encryption export-compliance question as [Apple privacy manifest and export compliance](#apple-privacy-manifest-and-export-compliance) describes.
- Complete [Data safety](https://support.google.com/googleplay/android-developer/answer/10787469) in Play Console. Apps distributed exclusively on the internal testing track are exempt.
- Complete the [Content Survey](https://partner.steamgames.com/doc/gettingstarted/contentsurvey) in Steamworks before submitting the game for review.
