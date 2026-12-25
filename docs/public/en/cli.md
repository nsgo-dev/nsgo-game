---
title: Command Line
description: Create, check, build and release a game with the `game` command.
group: Tools & Workflow
order: 110
---

`game` is the game layer's command-line tool: one command whose subcommands pack sprite atlases, convert audio, generate asset manifests, encode textures, open the scene editor, build release packages, show its build version, play input recordings headless, check benchmarks against a stored baseline, check a built package against its size budget, create projects, check, format and apply a project's `game.yaml`, run the game with asset hot reload, check a game's scenes, maps and atlases, build all of a game's assets from `game.yaml`, rebuilding only what changed, write new components, systems, scenes and prefabs into a project, move files while keeping the references to them working, keep the project index of stable file IDs, render pixelfx effects to sprite sheets and write shell completion scripts. They share how they are called: flags before arguments, `-in` for what a command reads and `-out` for what it writes, and the same help.

## Install

Create a new project from outside any module with `go run`—nothing to install:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame
```

Inside a project, add the command as a Go module tool (projects created with [`game new`](#new) already have it) and run every subcommand with `go tool game`:

```sh
go get -tool github.com/nsgo-dev/nsgo-game/cmd/game
go tool game help
```

The `tool` line in `go.mod` pins the command to the module's version of the game layer, so everyone working on the game runs the same one. Every template's `go.mod` and the game layer itself also pin `github.com/nsgo-dev/nsgo` v0.4.0, whose recorded draw operations carry images and atlas sprites by index into the drawing's own buffers.

Running the command as `nsgo game` through NSGo's generic extension mechanism (and `cmd/nsgo-game` outside a project) requires NSGo v0.4.0 or later; NSGo releases up to v0.3.4 ship a built-in `nsgo game` command hard-coded to the legacy `github.com/nsgo-dev/game/packages/game` module path. Inside a project whose tools declare the game layer's `cmd/game`, `nsgo game` runs the module's own tool; outside one, use `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest`.

## Commands

| Command | What it does |
| --- | --- |
| `pack` | Packs a folder of PNG images into sprite atlas pages and TexturePacker JSON-hash metadata for `sprite.LoadAtlas` |
| `audio` | Normalizes, resamples and converts a WAV or Ogg Vorbis file to WAV, AAC or MP3 |
| `manifest` | Generates a typed Go asset manifest from a directory of assets, so a missing asset fails the build |
| `tex` | Encodes a PNG or JPEG texture into a KTX2 container as BC1, BC3, BC7, ETC2, ETC2 RGBA, ASTC 4x4, UASTC or RGBA8, with optional mipmaps |
| `editor` | Opens the scene editor on a project or a YAML scene, or on the start screen when none is named |
| `mcp` | Serves the editor's MCP tools to an agent on standard input and output, forwarding each call to the editor that has the project open |
| `release` | Builds the game's release packages for macOS, Windows, Linux, web, iOS and Android, or for `game.yaml`'s export presets, in one run of `nsgo build`, with a credits file of its assets' licenses |
| `capture` | Checks the store screenshots and covers a capture plan describes: each scene and recording exists, and each image is a PNG of its target size |
| `replay` | Checks the input recordings under the directories and plays them headless through their replay tests, failing on a mismatch |
| `bench` | Runs the benchmarks headless and fails when one regresses past its stored baseline, or updates the baseline |
| `size` | Measures a WebAssembly binary or an Android AAB or APK or iOS IPA package and fails when it exceeds its size budget |
| `new` | Creates a game project in a directory from a template, with its `go.mod` requiring the game layer and the `game` and `nsgo` tools |
| `project` | Checks a project's `game.yaml` and its autoloads, rewrites it in canonical form, writes the fields it owns into `nsgo.yaml`, or prints its export presets' build targets |
| `dev` | Runs the game with `nsgo dev`, reloading its assets in the running game when they are saved |
| `check` | Checks the scenes, Tiled and LDtk maps and sprite atlases under a directory, and the files they refer to, reporting each problem with its file and line |
| `deps` | Lists every asset and scene file a scene depends on, resolved, deduplicated and sorted by kind and path |
| `diff` | Summarizes scene, prefab and data table changes object by object between two revisions, for a pull request comment or Git difftool |
| `doctor` | Checks a project module, pinned tools, `game.yaml`/`nsgo.yaml`, release targets and platform readiness before building or releasing |
| `assets` | Packs atlases, encodes textures, converts audio, bakes fonts, packs models and generates the manifest from `game.yaml`, rebuilding only what changed |
| `generate` | Writes a new component, system, scene or prefab into a game project: its Go code and a test, the scene file of a scene or prefab, and its registration |
| `mv` | Moves or renames a file or directory of a project and rewrites every reference to it, keeping the project index up to date |
| `index` | Gives every scene and resource file a uid, points references at files moved without the tools, and writes the project index |
| `library` | Finds asset, editor plugin and template packs and Go plugins in a library, installs or removes packs, prints a pack's digest, publishes packs or plugins to a local index, or manages publisher keys and signatures |
| `credits` | Writes the credits file `release` ships: every asset's author and license, from the import settings sidecar beside it, failing when an asset has none |
| `pixelfx` | Renders a pixelfx effect, or the effect acted out, to a PNG sprite sheet and Aseprite JSON for `sprite.LoadAtlas` |
| `navmesh` | Bakes a scene's glTF level geometry into a navigation mesh for each agent type `game.yaml` declares, written to the file the scene's `navMesh` names |
| `placement` | Runs a `*.placement.yaml` pipeline against a scene and writes its spawned prefabs, meshes and tiles into a generated group |
| `bake` | Bakes a scene's CSG subtree into a `.glb` model (`bake csg`) or bakes static scene lightmaps and light probes into a `*.lightmaps.yaml` sidecar (`bake lightmaps`) |
| `export` | Exports a built 3D scene and optional timeline cutscene sampled at a fixed fps to a deterministic `.glb` file (`export glb`) |
| `merge` | Merges scene, project index, and keyed YAML files structurally for Git, or sets up and checks the `nsgo-scene`, `nsgo-index`, and `nsgo-yaml` Git merge drivers in a project |
| `schema` | Writes the project's scene JSON Schema, including its registered components and plugins, or the built-in scene schema when the project has no editor command of its own |
| `admin` | Adds an operator to a service's operators file, sets its password, enrolls it for TOTP sign-in, or revokes its bearer tokens |
| `version` | Prints the game and NSGo module versions, Go toolchain, operating system and architecture; `-json` writes machine-readable JSON and `-version` is an alias |
| `completion` | Writes a completion script for zsh, bash or fish |
| `help` | Lists the commands, or shows one command's flags |

`go tool game help` lists the commands, and `go tool game help <command>` or `go tool game <command> -h` shows a command's usage line, what it does and its flags. [Command Reference](cli-reference.md) lists every command's flags and their defaults on one page, generated from the commands' definitions.

### doctor

Run `go tool game doctor` from a project root, or pass its directory. It parses `go.mod` and checks that it declares the pinned `game` and `nsgo` tools (including block-form `tool (...)` declarations) and that both modules resolve, validates `game.yaml`, checks its agreement with `nsgo.yaml`, flags default `dev.nsgo.*` IDs, and reports release targets that need another host. With Apple presets it also runs the same release-readiness checks used by the editor. Human output is one `file: severity: message; fix: ...` finding per line. `-json` writes a single JSON array of stable finding objects for agents and editor integrations, `[]` when the project has no problems. Errors exit 1, warnings and notes exit 0.

### Project CLI extensions

The CLI also discovers extensions named `game-<name>`. A tool declared in the current module's `go.mod` takes precedence and runs as `go tool <path> <args>`; when none is declared, an executable named `game-<name>` on `PATH` runs (on Windows, `game-<name>` with an extension `PATHEXT` lists, such as `game-<name>.exe` or `game-<name>.cmd`). Built-in commands always take precedence. `game help` and shell completion list discovered extensions, and `game help <name>` runs the extension with `-h`. The child receives `GAME_EXTENSION=1`, `GAME_VERSION` when build information is available and `GAME_PROJECT` when the command runs inside a project. Plugin installation wiring and command declarations in `plugin.yaml` are separate follow-ups.

A command exits with 0 when it succeeds or shows help, 1 when it fails (a file it cannot read, an encoder it cannot find, a manifest or asset that is out of date, a build that fails, a replay whose end state does not match, a benchmark that regressed, a package over its size budget, a broken reference `check` found, a file `generate` would overwrite, an asset without a credit) and 2 when it is called wrongly (an unknown flag, a missing required flag, flags that conflict, an argument it does not take), in which case it also prints its usage. Its errors start with its name, such as `game pack: -in directory is required`, except an unknown or malformed flag, which Go's flag package reports in its own words, such as `flag provided but not defined: -nope`. An unknown command also exits with 2, and points to `game help` instead of printing a usage.

### version

```sh
go tool game version
go tool game version -json
go tool game -version
```

Prints the game layer's module version, the NSGo module version when it is present in the build, and the Go toolchain with the target operating system and architecture. A development build prints `(devel)`, its VCS revision when available, and `+dirty` when the source tree was modified. Use `-json` for bug reports and tools that need to record the exact fields.

### pack

```sh
go tool game pack -in art/ui -out assets -name ui -padding 2
```

Writes `ui.png` and `ui.json` to `-out` (`ui-0.png`, `ui-0.json`, `ui-1.png` and so on when the frames need more than one page) and prints each path. `-padding` and `-extrude` set the transparent gap and the repeated edge pixels around each frame, `-max-width` and `-max-height` bound a page, `-scale` is written to `meta.scale`, and transparent borders are trimmed, each frame keeping its offset in its untrimmed size, unless `-trim=false`.

When an [import settings sidecar](#import-settings-beside-each-asset) sits beside a PNG in `-in`, its `image.slice` and `image.pivot` settings apply as they do in `assets`, slicing sprite sheets into grid frames and writing each frame's normalized TexturePacker `pivot` into the atlas JSON for `sprite.LoadAtlas`.

### audio

```sh
go tool game audio -in sfx/jump.wav -out assets/jump.wav -rate 22050 -channels 1 -peak-db -1
go tool game audio -in music/theme.wav -out assets/theme.m4a -format aac -rms-db -14 -bitrate 192
```

Reads a WAV or Ogg Vorbis file, resamples it to `-rate`, mixes it to `-channels`, and normalizes either its peak (`-peak-db`) or its loudness (`-rms-db`, with soft clipping), not both. Passing both is a usage error. The input may have up to 64 channels, but the game plays only mono or stereo, so a file of more than two channels is refused unless `-channels` asks for 1 or 2: a 5.1 or 7.1 file whose `WAVE_FORMAT_EXTENSIBLE` channel mask names its speakers mixes down to mono or stereo with the ITU-R BS.775 gains, dropping the LFE channel, and any other file of more than two channels mixes only to mono, as the mean of its channels. WAV output keeps 16-bit samples exactly, so a 16-bit file converted without changes comes out with the same samples. WAV output is written in Go; MP3 needs `ffmpeg` on `PATH`, and AAC uses `ffmpeg`, or `afconvert` on macOS when `ffmpeg` is missing; otherwise the command fails with an error naming the missing encoder. An AAC `-bitrate` above what the encoder allows for the sample rate and channels is lowered to that maximum: with `afconvert`, 64 kbps for mono at 22050 Hz.

When an [import settings sidecar](#import-settings-beside-each-asset) sits beside the input, such as `sfx/jump.wav.import.yaml`, its `audio` settings apply as they do in `assets`, loop points included, and a flag given on the command line wins over the sidecar's setting of the same name: `-peak-db` or `-rms-db` replaces the sidecar's level, whichever kind it is. A loop needs `wav` output, and a sidecar holding settings for another kind of asset is refused.

### manifest

```sh
go tool game manifest -resources -out assets/manifest_gen.go -pkg assets
go tool game manifest -in assets -out assets/manifest_gen.go -pkg assets -check
```

Writes a Go file declaring a typed reference for every asset under `-in`, skipping files and folders whose names start with a dot, Go files and import settings sidecars (`*.import.yaml`), or prints it when `-out` is empty. An asset groups manifest at the root of `-in` (`groups.yaml`) is not listed as an asset: it is checked against the listed assets, failing when a glob matches none of them, and embedded as `GroupsYAML`. `-resources` scans `resources/` (unless `-in` is set explicitly) and emits `"asset:"` URI references for app resources instead of `//go:embed`, so assets load on demand on every target without growing the binary; it cannot be combined with `-embed` or `-embed-dir`. `-embed` emits `//go:embed` directives instead of `asset:` URIs, with `-embed-dir` prefixed to their patterns, escaping glob metacharacters (`[`, `*`, `?`) so names such as `hero[1].png` match only themselves. In `-embed` mode, every asset path and `-embed-dir` must follow Go's `//go:embed` file-name rules (ASCII letters, digits, spaces, Unicode letters and `!#$%&()+,-.=@[]^_{}~`, with no trailing dot, reserved VCS directory such as `.git`, or Windows device name such as `CON`); names containing `*`, `?`, quotes, colons or other disallowed characters fail during scanning instead of emitting unbuildable code. `-check` leaves `-out` alone and fails when it differs from what would be generated, for CI; a `go:generate` line running the first form keeps the file current. The generated file's header names the command that wrote it (`// Code generated by game manifest. DO NOT EDIT.`), so a manifest generated by the earlier `gamemanifest` command must be regenerated once before `-check` passes.

### tex

```sh
go tool game tex -format bc1 -mipmaps -srgb -out assets/albedo.ktx2 art/albedo.png
```

Encodes the image named by the argument (or `-in`) into a KTX2 file at `-out` (`-o` for short), by default the input's path with a `.ktx2` extension. `-format` is `bc1`, `bc3`, `bc7`, `etc2`, `etc2-rgba`, `astc4x4`, `uastc` or `rgba8`, `-mipmaps` writes the whole chain down to 1x1, and `-srgb` marks the texture sRGB and filters its mipmaps in linear light.

When an [import settings sidecar](#import-settings-beside-each-asset) sits beside the input, such as `art/albedo.png.import.yaml`, its `image` settings apply as they do for a texture target of `assets`: `format`, `mipmaps` and `srgb`, under the flags given, which win, `filter`, which is written into the KTX2 file as `game.filter`, and `array`, which writes the image's cells as the layers of a texture array. `slice` and `pivot` are atlas settings and are not read, since a texture holds the whole image, and a sidecar holding settings for another kind of asset is refused.

### editor

```sh
go tool game editor scenes/level1.yaml
go tool game editor .
go tool game editor status -project .
go tool game editor tools -project .
go tool game editor call scene_read '{}' -project .
go tool game editor resources -project .
go tool game editor read editor://scene -project .
```

Opens the NSGo Scene Editor in a window on the scene file named, or on the start screen when none is (showing recent projects, a folder picker, project creation from `game new`'s templates, and Open Demo). A directory or a `game.yaml` opens the game's [project file](project.md) and its main scene, and a scene file inside a project's directory opens with that project. A project's scenes draw the project's own sprite atlases, found by name as [`game check`](#check) finds them, the asset browser lists those atlases, its scene files place as instances, and its materials, physics materials, the YAML tilesets of layered tilemaps and Tiled and LDtk sources load from it and fill the tile palette; its components are free-form, since only the game's Go code registers their types. A scene file outside any project reads the files it names from its own directory and draws the demo room's atlases. With a project open, the editor opens the project's other scenes from its file browser, makes new ones, saves them under other paths, and asks before quitting or opening another scene or project loses unsaved edits ([Scene files and unsaved changes](editor.md#scene-tabs-scene-files-and-unsaved-changes-866-873)). `-library` adds a panel that installs packs from that [library](library.md) into the open project. It has no [editor plugins](editor.md) built in and knows none of a game's component types. A project with an editor command of its own, which [`game generate editor`](#generate) writes, or a `cmd/editor` main package that imports `editorcmd`, as [Field Medic](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/fieldmedic)'s does, is opened by running that command with `go run` in the project's directory, passing it the same arguments, with the scene and clip paths made absolute, and `-library`; that command checks every component against the game's types and the built-in physics components and builds in its plugins. A `cmd/editor` that does not import `editorcmd` is not run; `game editor` says so and opens the project itself. The scene format is described in [Editor & Scene Format](editor.md). The editor, and a game's own editor command built on `editorcmd`, serve the open project to agents on a local endpoint, which `mcp` reaches.

To inspect or control a running editor directly from the terminal or scripts over that same local Unix socket endpoint, pass one of the remote subcommands (`-project` defaults to `.`, `-json` emits structured JSON, `-timeout` bounds the call duration): `status` reports whether an editor has the project open and its endpoint; `tools [filter]` lists live editor tools (optionally filtered by name or description); `call <tool> [args-json]` invokes a tool (taking JSON object arguments inline or via `-file <path>`, or `-file -` for stdin, exiting 1 when the tool returns an error); `resources` lists live editor resources; and `read <uri>` prints a resource such as `editor://scene` or `editor://selection`.

### mcp

```sh
go tool game mcp install
go tool game mcp prompt -host claude
claude mcp add game-editor -- go tool game mcp
```

An MCP server on standard input and output, which an agent such as Claude Code or Codex starts in the project's directory, or in a directory inside it, or with `-project` naming it. It finds the editor that has the project open and forwards all the editor tools listed in [mcp](mcp.md#editor-tools) and its change stream; while no editor has the project open, each call answers with how to open it. Running `go tool game mcp install` (optionally with `-project`) once in a project writes or updates the `nsgo-game-editor` entry and every MCP server enabled in this user's **Settings › Tools** in `.mcp.json` (for Claude Code) and `.codex/config.toml` (for Codex), and removes project entries named like servers disabled there. Enabled servers' commands and arguments are copied from per-user editor settings into these project files, so review them before committing. Unrelated servers and other Codex settings are preserved, existing file permissions stay unchanged, and identical files are not rewritten. [mcp](mcp.md#editor-tools) describes the tools and setup flow. `go tool game mcp prompt` prints a setup prompt to paste into an agent, worded for `-host claude`, `codex` or `other` (the default): keep what is installed and every other MCP server, install only what is missing (the [plugin](agent-skill.md#install) or `mcp install`), prove the connection with a read-only `selection_get` call instead of trusting a configuration file, check that `go tool game` resolves, then wait for the game brief. An unknown host is refused with exit code 2.

### release

```sh
go tool game release
go tool game release -channel store -release-notes notes/0.2.0.md
go tool game release -target macos_arm64,web -output build -dry-run
```

Builds the game in the directory named, the current one by default, which holds its `nsgo.yaml`, for every platform in one run of `nsgo build`: macOS, Windows and Linux on both architectures, web, iOS and Android on arm64 unless told otherwise. Each target's package goes to `<output>/<name>-<version>-<target>`, and the files a release uploads (disk images, installers, Debian and Arch packages, AppImages, the IPA, the APK and the site's zip, each with a `.sha256`) to `<output>/releases`, as `nsgo build` lays them out. A target that fails stops the run and exits with 1. The game's module must have NSGo as a tool (`tool github.com/nsgo-dev/nsgo/cmd/nsgo` in `go.mod`, as the starter has), since the command runs `GOFLAGS=-tags=release go -C <dir> tool nsgo build`, so the build uses the module's own NSGo version and compiles out development-only packages (`pkg/tooling/gamedebug`, `pkg/tooling/hotreload`, `pkg/tooling/devstate`, and physics/AI debug drawing); `-dry-run` prints that command instead of running it. When `game.yaml` lists editor plugins, the project's own editor command runs their [build hooks](shipping.md#plugin-build-hooks) before and after each `nsgo build`, and as a dry run around the printed command under `-dry-run`. When desktop targets are built, `game release` verifies each produced desktop executable's Go build info and symbol table afterwards and fails if the `release` tag is missing or a development-only debug symbol was linked.

The targets come from `-target`, else from the `export` presets of the `game.yaml` beside `nsgo.yaml`, in order, a preset without `targets` building its platform name, else the six platforms above, or only macOS, Windows and Linux when the channel (`-channel`, else `nsgo.yaml`'s `updates.channel`) is `steam`, whose depots `nsgo build` makes of desktop targets alone. `nsgo.yaml`'s `build.targets` is not used: it holds the portable cross-host list for a plain `nsgo build` (omitting macOS and iOS so a plain `nsgo build` succeeds on Linux and Windows), while the full release list belongs in `game.yaml`'s export presets. When targets come from presets or defaults, `game release` skips any target the current host cannot build—macOS off macOS, and iOS, tvOS and watchOS without macOS and Xcode—printing which targets it skipped and why, and builds the rest; an explicitly requested `-target` that the host cannot build fails before `nsgo build` runs. On a Mac with Xcode, an `ios` device preset without `sign.profile` in `nsgo.yaml` is still built and reported on standard error as unsigned rather than dropped silently. So is each macOS target outside the `store` channel when neither `-sign` nor `sign.identity` names an identity. The output directory comes from `-output`, else from `game.yaml`'s `export.output`, else from `nsgo.yaml`'s `build.output`:

```yaml
version: 1
export:
  output: dist
  presets:
    - platform: macos
    - platform: windows
      targets: [windows_x64]
    - platform: linux
    - platform: web
    - platform: ios
    - platform: android
```

The command reads `game.yaml`'s `version`, which must be the integer 1, its `export` section and, for the credits file, its `assets` section. It refuses top-level fields outside the project file's (`version`, `name`, `id`, `appVersion`, `window`, `display`, `input`, `audio`, `autoload`, `export`, `editor`, `assets` and `navigation`), so a misspelt `export` is not skipped, and in `export` it refuses unknown fields, an empty `presets` list, unknown platforms and targets, a target of another platform, duplicates and an output outside the project; the rest of the file is the project file's. `-channel` is `nsgo build`'s: `store` builds the packages stores take (a Mac App Store package, universal when both macOS architectures are built, a Windows MSIX, a Flatpak bundle and an Android App Bundle) in place of the disk images, installers and APKs handed out directly, and `-release-notes` and `-jobs` pass through too. Signing, notarizing and store uploads follow `nsgo.yaml` and `nsgo publish`.

The four experimental platforms (`tvos`, `watchos`, `harmonyos`, and `miniprogram`, along with their sub-targets such as `tvos_simulator`, `watchos_simulator`, and the mini program hosts) remain accepted in `game.yaml` presets and `-target`, but are not vetted in CI and lack audio and GPU views in NSGo ([Platform support](platforms.md#experimental-targets)). `game release` prints one warning to standard error per experimental platform it builds, naming what is missing and linking the platform support page and upstream NSGo issue. Pass `-strict` to turn experimental platform warnings into an error (exiting with 1 before running `nsgo build`) in CI.

When `game.yaml` has an `assets` section, which the whole file must then pass [project file](project.md) validation for, the release ships a credits file: after `nsgo build` succeeds, the command writes `CREDITS.md` into the output directory, beside the packages, listing the author, license and source of every asset that section reaches and each notice a license asks to be shipped, from the `credit` section of each asset's [import settings sidecar](#import-settings-beside-each-asset), as [`game credits`](#credits) writes it. The assets are the images each atlas packs, the input of each texture, audio, font and model target, the buffers and images each model names by relative path, which its GLB embeds, and every file the manifest lists in its folder, such as fonts, maps and models, leaving out the files the targets write, which are made from those inputs. An asset without a credit stops the release before anything is built, with the list of the sidecars to write; a file the manifest lists that a target wrote before its output changed counts as an asset until `game assets` removes it. `-dry-run` checks the credits too and names the file it would write. A game without an `assets` section gets no credits file, and the command notes it on standard error. Files the game loads from elsewhere, such as `autoload` resources or files it embeds outside the manifest's folder, are not listed, so credit those yourself.

The Markdown `CREDITS.md` is written beside the packages for the publisher to put on the store or download page. In addition, unless `export.credits: beside` is set in `game.yaml`, both `game release` (before `nsgo build` runs) and `game assets` write the same asset credits into `resources/credits.yaml` as a version 1 `gameui.CreditsFile` (preserving any authored `team` section already in that file) so `nsgo build` bundles it inside every package for in-game Credits screens. Set `export.credits: beside` to keep only `CREDITS.md` beside the packages and skip writing `resources/credits.yaml`.

Which targets a machine can build is what `nsgo doctor` shows: iOS needs a Mac with Xcode, and the macOS disk image needs `hdiutil` in a logged-in session, so a release of every platform runs on a Mac.

### capture

```sh
go tool game capture
go tool game capture -shot title -out build/store ./mygame
go tool game capture -check ./mygame
```

Loads the [store screenshot plan](shipping.md#store-screenshot-plan) `-plan` (`store/capture.yaml` by default) of the project directory named, the current one by default, runs each shot in deterministic fixed-step mode through `gamedebug.RecordMovie`, writes PNGs under `-out` (`store/media` by default), and verifies every image's PNG format, target size and aspect ratio. `-shot` captures (or checks) only the shot of that name. `-check` verifies existing images under `-out` without rendering them. The editor's Build and Release screen **Capture store media** action shares the same code path (`storecapture.Run`).

### replay

```sh
go tool game replay ./...
go tool game replay -run '^TestBossReplay$' ./levels
go tool game replay -bisect expected.replay.yaml actual.replay.yaml
go tool game replay -bisect runs/boss.replay.yaml ./levels
```

Plays a game's [input recordings](replay.md) headless, for CI. A recording needs the game's own simulation to play, so the command plays them through the game's tests: it first loads every `*.replay.yaml` file under each directory and fails, without running any test, when one cannot be played (an unknown key, a name missing from the header, a step out of order) or when a directory holds none, so a mistyped path cannot pass. It then runs the tests whose names match `-run`, by default every test with `Replay` in its name, headless with `go tool nsgo test`, and fails when one fails, which is what `replay.AssertEndState` does when a run ends in another state than the one the test expects. It also fails when no test in a directory passed, as when `-run` matches no test, so a misnamed test or a mistyped pattern cannot pass without playing a recording. Name the tests that play recordings accordingly, such as `TestLevel1ClearReplay`.

With `-bisect`, passing two `*.replay.yaml` files compares their shared checkpoints directly with `replay.BisectRecordings` and reports the first mismatched checkpoint step and hashes (exiting 1 on desync). Passing a single `*.replay.yaml` file or directories sets `NSGO_REPLAY_BISECT=1` (and `NSGO_REPLAY_BISECT_RECORDING` for a single file) when running the matching tests so tests can invoke `replay.Bisect` or `statedump.Bisect` to print the first diverged tick and `statedump.Diff`.

Each directory is a tree, as `nsgo test` reads it: with or without a trailing `/...`, its subdirectories are searched and tested too, skipping directories whose names start with `.` or `_` and nested modules but not `testdata`. The default is `./...`. The command runs `go tool nsgo`, so the module needs NSGo's command as a tool, as an NSGo app has.

### playtest

```sh
go tool game playtest
go tool game playtest -config playtest.yaml -out playtest.report.yaml -recordings playtest-recordings
go tool game playtest -check
```

Validates `playtest.yaml` (or `-config`) and runs the configured bot headless for every seed through the game's tests matching `-run` (`Playtest` by default, which call `playtest.RunTest`). Each seeded run records its inputs into `<recordings>/run_NNN_seed_<seed>.replay.yaml` so any run can be watched or turned into a `game replay` test, and writes a deterministic YAML report to `-out` (`playtest.report.yaml` by default) containing per-run metrics, goal results (`met`, `missed` or `info`) and position data for heat maps. The command prints the report summary and exits 1 when any goal is missed or no matching test passed. Use `-count` or `-seeds` to override the runs in `playtest.yaml`, or `-check` to validate `playtest.yaml` without running tests. See [playtest](playtest.md).

### bench

```sh
go tool game bench ./sprite ./tilemap
go tool game bench -update ./sprite ./tilemap
go tool game bench -in bench.txt
```

Runs the benchmarks under each directory headless with `go tool nsgo test -bench`, `-count` times (3 by default) for `-benchtime` each (200ms by default), takes each benchmark's median time, bytes and allocations per operation, and compares them with the baseline file named by `-baseline`, by default `benchmarks/baseline.yaml`. It prints a line per benchmark in the baseline and fails when one grew past its limit or was not measured, or when the baseline holds no benchmark; a measured benchmark the baseline lacks is listed as new and does not fail. `-bench` narrows the benchmarks run, as `go test -bench` does. `-in` reads the results from a file of `go test -bench -benchmem` output instead of running anything.

`-update` writes the measured medians to the baseline instead, creating it when it does not exist, keeps the benchmarks it did not measure, and records the processor the run names on go test's `cpu:` line as the baseline's `cpu`. The baseline is a YAML text file to review and edit like any other: the format version, a note, the optional `cpu`, the regression allowed for each metric in percent, and one line per benchmark in name order. Loading and saving it changes nothing, and unknown keys and missing metrics are refused.

```yaml
version: 1
note: Update with go tool game bench -update ./sprite ./tilemap
cpu: AMD EPYC 9R45 96-Core Processor
max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
benchmarks:
  BenchmarkBatchDraw1000: {ns_per_op: 155412, bytes_per_op: 72232, allocs_per_op: 754}
  BenchmarkRaycast: {ns_per_op: 827.3, bytes_per_op: 0, allocs_per_op: 0}
```

Benchmarks are named without their `-GOMAXPROCS` suffix, so a baseline recorded on one machine is read on another, but time per operation depends on the machine: record the baseline on the kind of machine CI checks it on, all of its benchmarks in one run. When the baseline names a `cpu` and a run is on another processor, or does not name one, ns/op is printed with its change but not held to its limit, and the report says so with both processor names; B/op and allocs/op, which do not depend on the processor, are checked on every run. A baseline without `cpu` compares times on every machine. The format is read and written by the `tooling/bench` package.

`-against` names a checkout of another commit, usually the one a change is based on, and holds ns/op to that commit's times measured in the same run instead of the stored ones. Each of the `-count` rounds runs both checkouts' benchmarks in a directory on the same machine, taking turns and swapping which goes first every other round, so both see the same processor and the same load from other tenants; the reference's benchmarks run with its own `go tool nsgo`. ns/op is then compared on any processor, and the report names the reference. When the change records a different ns/op for a benchmark in the baseline than the reference's own baseline file at the same path does, the reference's time is scaled by that ratio, so a change that means to make a benchmark costlier records the new cost in the baseline as before. A benchmark the reference does not have, or a directory missing from it, is reported without a time limit. B/op and allocs/op are still held to the stored baseline. `-against` cannot be combined with `-in` or `-update`.

```sh
git worktree add --detach ../base origin/main
go tool game bench -against ../base ./sprite ./tilemap
```

### loadtest

```sh
go tool game loadtest check loadtest.yaml
go tool game loadtest run -out loadtest.report.yaml loadtest.yaml
```

Validates `loadtest.yaml` (`check`) or builds and runs the project's `./cmd/loadtest` package (`run`) to open concurrent real WebSocket or encrypted UDP bot sessions against a running game server and emit a deterministic YAML report with handshake and RTT percentiles, per-channel packet/byte counters, rejection reasons, disconnects, and sampled server `/metrics`. Use `-cmd`, `-dir`, `-target`, `-udp-pubkey`, `-metrics-url`, `-clients`, `-duration`, and `-ramp-up` to override config settings for CI or staging runs. See [gameserver](gameserver.md#network-load-testing).

### size

```sh
go tool game size -kind aab path/to/app.aab
go tool game size -kind wasm -budget benchmarks/web-budget.json -markdown
```

Measures a package and checks it against a size budget: an Android App Bundle (`.aab`), an Android APK (`.apk`), an iOS App Store Package (`.ipa`) or a WebAssembly binary (`.wasm`). The kind comes from `-kind`, else from the package's extension, else it is `wasm`. A mobile package is checked against the budget file `-budget` names, or the platform's built-in budget; a WebAssembly binary against `-budget`, by default `benchmarks/web-budget.json`, building the budget's target with `GOOS=js GOARCH=wasm` when `-wasm` names no binary. `-budget-mb` and `-abi-budget-mb` override the total and per-ABI limits, and `-baseline` compares the package against a previous `game size -json` report to show byte deltas. The report is text, Markdown with `-markdown` or JSON with `-json`, and is written in full even when the package is over budget, which fails the command. [Package Size Budgets](package-size-budgets.md) lists the categories, the default budgets and the budget files, read by the `tooling/sizecheck` package.

### new

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -name "Space Rocks" -module example.com/rocks rocks
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list
```

Writes a project from a template into the directory named, creating it if needed, and prints each file's path. It then runs `go get -tool github.com/nsgo-dev/nsgo-game/cmd/game@<version>` and `go mod tidy` there, which need the Go module proxy, so the project requires that version of the game layer and has the `game` tool beside the `nsgo` tool, and builds and runs with `go tool nsgo dev` without edits.

The game is named after the directory unless `-name` gives a name (letters, digits, spaces, `-` and `_`, starting with a letter), which `game.yaml` and `nsgo.yaml` hold as `name`, with `id` derived from it as `dev.nsgo.<name in lower case without spaces or punctuation>`. The module path is the name in lower case with its words joined by `-` unless `-module` gives one. A module path that is a standard-library package's, such as `time` for a game called Time, is refused because the project could not build, so such a game needs `-module`, such as `-module example.com/time`. `-version` is the version of the game layer to require, such as `v0.4.0`, a commit or `latest`; by default it is the version of the command running, so `go run …@v0.4.0 new`, or an `nsgo-game` installed at `v0.4.0`, creates a project on `v0.4.0`, and `latest` when the command was built from a checkout of this repository. `-template` chooses the template, `starter` by default, and an unknown name is refused with the names there are. `-list` prints each template's name, the default marked, beside a line saying what it is, and creates nothing. Those lines come from each template's [`template.yaml`](templates.md#template-manifests), and `-list -json` prints the manifests themselves as a JSON array for scripts and agents; a template whose manifest does not load is left out and reported on standard error. [Templates](templates.md) lists them with the module `nsgo init -template` takes for each, and describes how a template is laid out and how to add one.

`new` writes nothing when any file it would write already exists in the directory, and fails with 1. Every template includes `.gitattributes` setting `* text=auto eol=lf` for text files, marking binary media extensions as `binary`, carrying a commented Git LFS block for large media and lockable source art, registering `*.scene.yaml` and `*.scene.yml` with the `nsgo-scene` merge driver, and routing scene, prefab and data table YAML files to the `nsgo-scene` diff driver, `.gitignore` ignoring `.nsgo/`, `.game/`, and `dist/`, and a GitHub Actions workflow at `.github/workflows/ci.yml` that runs `go tool nsgo test ./...` on Linux, macOS and Windows, runs `go tool game project check`, `go tool game check`, `go tool game index -check`, `go tool game assets -check` (when `game.yaml` defines an `assets` section) and `go tool game replay ./...` (when `*.replay.yaml` recordings exist), and builds and publishes `dist/` via `go tool game release` on `v*` tags (with runner labels configurable via `RUNNER_LINUX`, `RUNNER_MACOS` and `RUNNER_WINDOWS`). `-lfs` enables that block as the project is written, so the new project's media is tracked by Git LFS from its first commit, and adds `lfs: true` to each checkout step of the generated `.github/workflows/ci.yml` so CI checks, tests and releases the media rather than its pointers (fetching LFS content counts against the repository's LFS bandwidth); a `-from` project without a `.gitattributes` gets the default one with the block enabled. Pass `-ci=none` to omit `.github/workflows/ci.yml` (the default is `-ci=github`). `new` checks `git rev-parse --show-toplevel` from the new directory and configures the local Git drivers automatically whenever it lies inside an existing Git repository (including a parent directory or monorepo), and otherwise prints `go tool game merge -setup` to run after `git init`. Because Git does not share `.git/config`, each clone runs `go tool game merge -setup` once (or enables it from the editor banner). When `go get` or `go mod tidy` fails, such as without a network, the files stay where they are written, and the error names the commands left to run in the directory to finish the project: both `go get -tool …` and `go mod tidy` when `go get` failed, and `go mod tidy` alone when it failed.

### project

```sh
go tool game project check
go tool game project fmt
go tool game project -check sync path/to/game
go tool game project targets
```

Works on the [project file](project.md), `game.yaml`, of the project in the directory named, the working directory by default. `check` reports every problem of the project at once: a `game.yaml` that does not parse, an `nsgo.yaml` that disagrees with it, an autoload that is missing or invalid, and a file an installed pack wrote that is missing. `fmt` rewrites `game.yaml` in canonical form, which keeps no comments, and prints its path when it changed it. `sync` writes the fields `game.yaml` owns into `nsgo.yaml`, creating it when missing, and prints its path when it changed it; run it after editing `game.yaml`. `targets` prints the export presets' build targets, comma-separated, for `nsgo build -target`. With `-check`, `fmt` and `sync` write nothing and fail with 1 when the file is not in canonical form or the two files disagree, as CI runs them. `-check` with `check` or `targets`, or written after the verb, is a usage error.

### migrate

```sh
go tool game migrate
go tool game migrate -check path/to/game
go tool game migrate -dry-run path/to/game/game.yaml
go tool game migrate -to scene=3
```

Upgrades every file of the project whose format has changed since it was written to the version this engine writes, so an engine upgrade lands as one reviewable commit ([Upgrading a project](stability.md#upgrading-a-project)). It walks the directory as `game index` does, skipping directories whose names start with `.` or `_` and `testdata`, and upgrades `game.yaml` (project), `*.scene.yaml` (scene), `*.cutscene.yaml` (cutscene), `*.replay.yaml` / `*.replay.json` / `*.replay.json.gz` (replay), `*.screen.yaml` (screen), `*.tileset.yaml` (tileset), `*.import.yaml` (import), `*.source.yaml` (source) and `mod.yaml` (mod, via `manifestVersion`) files; given one file instead of a directory, it upgrades only that file. Each file behind its format's current version goes through that format's upgrade steps one version at a time and is written in the canonical form its package's encoder writes, which keeps no comments, and the command prints `migrated <path>: <format> version <from> to <to>` for each (or `migrated <src> -> <dest>: ...` when an upgrade renames the file, such as a version 1 `*.replay.json` or `*.replay.json.gz` becoming `*.replay.yaml`) and a count of the files migrated and already up to date. A file at its current version is left as it is, so a second run changes nothing. A file newer than the engine, older than the oldest version with an upgrade step, colliding with an existing rename destination, or invalid, whether it was upgraded or not, fails the run with every such file listed, and then nothing is written. With `-check`, it writes nothing and exits 1 listing each file behind its target, for CI. With `-dry-run`, it writes nothing and prints `would migrate <path>: <format> version <from> to <to>` for each file the real run would write, exiting 0; `-check` and `-dry-run` cannot be combined. `-to format=version`, repeatable, upgrades that format only as far as that version for a staged upgrade, such as `-to scene=3`; files already at or past it are left alone.

The version 1 to version 2 step of `game.yaml` follows [Migrating from version 1 to version 2](project.md#migrating-from-version-1-to-version-2). Each entry in `editor.plugins` moves into top-level `plugins:` with its Go module path—read from the imported module's `plugin.yaml` when one declares that name, or else the project's own module path from `go.mod` for a hand-wired plugin—the emptied `editor` section is dropped, and the file is written in canonical version 2 YAML. `game migrate` does not reformat a `game.yaml` already at version 2; `game project fmt` does that.

### plugin

```sh
go tool game plugin new -module example.com/healthkit healthkit
go tool game plugin check
go tool game plugin add example.com/healthkit@v0.2.0
go tool game plugin add healthkit
go tool game plugin list
go tool game plugin sync
go tool game plugin sync -check
go tool game plugin remove healthkit
```

Scaffolds and checks plugin modules, and manages the Go plugins listed under `plugins:` in `game.yaml` (in `-project`, `.` by default) and keeps the committed wiring files `plugins_gen.go` (`var Plugins = []gameplugin.Plugin{...}`) and `editor_plugins_gen.go` (`//go:build gameeditor`, `var editorPlugins = []editor.Plugin{...}`) up to date:

- `new <name>` writes a new plugin module into `-dir` (`./<name>` by default, which must be new or empty) with the module path `-module` (`example.com/<name>` by default), then runs `go get -tool` for this command's version of the game module and `go mod tidy` there. `-kind both` (the default) writes a runtime entry with a component and an editor entry with a panel and a command, `runtime` or `editor` only one of them, and `mod` a script mod as [`game mod new`](#mod) does. The module builds and passes its tests and `game plugin check` with no edits ([Writing a plugin](plugins.md#writing-a-plugin)).
- `check [dir]` validates a plugin module directory (`.` by default): parses `plugin.yaml`, verifies `module`, `api`, `engine` and `requires` constraints against `go.mod`, confirms `entries.runtime` never imports `pkg/editor`, builds any `entries.cli` `main` packages, and inspects the compiled `Plugin()` entries to check that `name`, `module`, `api` and `contributes` (`components`, `editor.panels`, `editor.tools`, `editor.commands` and `agentTools`) match `plugin.yaml`. When `dir` holds a script mod (`mod.yaml` without `plugin.yaml` or `go.mod`), it delegates to `game mod check`.
- `add <module>[@version]` runs `go get`, reads and validates the module's `plugin.yaml`, checks its `api` version, `engine` constraint, `requires` constraints and `conflicts`, adds `{name, module}` to `plugins:` in `game.yaml`, and runs `sync`. If any check fails, `game.yaml`, `go.mod` and `go.sum` are rolled back.
- `add <name>`, a word with no `.` or `/`, looks the plugin up in the project's [libraries](library.md#several-libraries) (or only in `-index`), then adds the module at the version the library lists as `add <module>@v<version>` does, refusing a `plugin.yaml` whose SHA-256 is not the entry's `manifestSHA256` or whose name is not the entry's, a name two libraries list, a version suffix (`healthkit@v1.3.0`; give the module path for another version), and a module `go.mod` already requires at a newer version.
- `remove <name>` removes `<name>` from `plugins:` (refusing when an installed library pack still references it in `packs[].plugins`) and re-syncs the generated files.
- `list` prints each enabled plugin's `NAME`, `MODULE`, `go.mod` `VERSION` (`(local)` for the project's own module, `(devel)` for an unversioned replace, or the required version), and any `PROBLEMS` (missing from `go.mod`, invalid `plugin.yaml`, API mismatch, unsatisfied engine or dependency constraint, or conflict).
- `sync` regenerates `plugins_gen.go` and `editor_plugins_gen.go` (marked `// Code generated by game plugin sync; DO NOT EDIT.`) from `plugins:` and `go.mod`, skipping entries whose `module` is the project's own module and refusing to overwrite hand-written files or clash with hand-written `Plugins`/`editorPlugins` declarations. With `-check`, it exits 1 when either generated file is stale or missing.

### dev

```sh
go tool game dev
go tool game dev -target native -fps
go tool game dev -scene scenes/level2.scene.yaml
go tool game dev -movie out/ -fps 60 -frames 600 -replay runs/clear.replay.yaml
go tool game dev ./mygame -lang fr
```

Runs `go tool nsgo dev`, which builds the game, starts it and rebuilds it when its Go code changes, and tells the running game where its assets are: the absolute path of `-assets` (`resources` in the project directory by default) in the `NSGO_GAME_ASSETS` environment variable, which `hotreload.DevAssetsDir` returns. When `<project>/editor/plugins/` exists, `game dev` also exports its absolute path in `NSGO_GAME_EDITOR_PLUGINS` (`hotreload.EditorPluginsDirEnv`, read by `hotreload.DevEditorPluginsDir` and `scriptplugin.Host.WatchDev`) so editor script plugins reload live. Passing `-scene <path>` sets `NSGO_GAME_SCENE` (`hotreload.SceneEnv`, read by `hotreload.DevScene`) so the running game can start directly at that scene (as the editor's Run command does when starting at the open scene). It must be the directory the game's `assets.Manager` reads `"asset:"` URIs from: one made with `assets.WithFS(os.DirFS(hotreload.DevAssetsDir()))`, since a `Manager` without `WithFS` reads packaged app resources through `core.Scope.ReadAsset` rather than live edits on disk. A game that starts a watcher on it with `hotreload.NewDevWatcher` sees an atlas, image, data file, shader or material it has loaded change within a second of the file being saved, without restarting; see [Reloading on save](assets.md#reloading-on-save) and [Hot-reloading shaders and materials](render3d.md#hot-reloading-shaders-and-materials). The first argument that is not a flag is the project directory, `.` when there is none, and the arguments after it go to `nsgo dev` unchanged; `-target`, `-fps` and `-automation` are passed on too (with `-automation` enabling NSGo's automation server so the editor's Remote tab or `go tool nsgo mcp` can inspect the running game), and a `-target` among the arguments after the directory decides the target, as it does for `nsgo dev`. `nsgo dev`'s output is game dev's, and Control+C stops both. `go tool game dev` exits with 1 when `nsgo dev` fails.

Assets reload on the `native` and `tui` targets, and on `android` with `-android-host`, whose app's Go runs on this machine and reads the files. On the web and on phones the app cannot reach the asset directory, so game dev says so and the game picks up asset changes when `nsgo dev` rebuilds it. Without an asset directory game dev runs `nsgo dev` as it is and says that assets will not reload. An asset the game embeds with `go:embed` is part of its binary: `nsgo dev` rebuilds and restarts the game when such a file changes, and the watcher's reload shows the change before that.

With `-debug`, the native target runs under the [Delve](https://github.com/go-delve/delve) debugger (`dlv` on `PATH`), as `nsgo dev -target native -debug` does; any other target is refused. When Delve prints its `API server listening at` line, game dev repeats the address with a ready VS Code attach configuration (the `Attach to game` entry the templates ship in `.vscode/launch.json`, with the port Delve chose), which a GoLand **Go Remote** configuration at the same host and port matches. The address stays the same across rebuilds, so the IDE reconnects to it after every build; the editor's **Debug** run mode surfaces the same address in its status bar.

With `-movie <dir>`, `game dev` configures fixed-rate deterministic movie capture through environment variables (`NSGO_GAME_MOVIE_DIR`, `NSGO_GAME_MOVIE_FPS`, and optional `NSGO_GAME_MOVIE_FRAMES` and `NSGO_GAME_MOVIE_REPLAY`, read by [`gamedebug.DevMovieOptions`](gamedebug.md#deterministic-movie-frames)). Set the output rate with `-movie-fps` (or `-fps <n>` when paired with `-movie`, while bare `-fps` continues to toggle NSGo's performance monitor), optionally limit the length with `-frames`, and optionally pass a replay file with `-replay`. Movie mode writes `frame-000001.png` and `movie.yaml` (video only unless the game configures `MovieOptions.Audio` for `audio.wav`), ready to encode with `ffmpeg -framerate 60 -i out/frame-%06d.png -c:v libx264 -pix_fmt yuv420p out.mp4`.

### check

```sh
go tool game check
go tool game check examples/caverun
```

Checks every scene, map, tileset and atlas under the directory named (or `-in`, or the working directory when neither is given), and the references between them, so a broken reference fails before a player reaches it. Each problem is printed to standard error as `file:line: message`, with the file named from the working directory so an editor can open it, followed by a count, and the command exits with 1; with no problems it prints how many files of each kind it checked and exits with 0:

```text
examples/caverun/assets/level1.tmj:1397: tileset image "tileset.png": not found
game check: 1 problem
```

| Files | What must hold |
| --- | --- |
| Scenes (`*.scene.yaml`, `*.scene.yml`, and prefab files `*.prefab.yaml` / `*.prefab.yml` shaped like a scene: a list of `layers` or a field only a scene has, such as `environment`, which load as a scene when an object instances them) | They parse and validate as the [scene format](editor.md), with no unknown field; a tilemap `source` is a Tiled map (`.tmj` or `.tmx`, which checks) or an LDtk project (`.ldtk`, which checks and has the `level` it names) that exists; a layered tilemap's `tilesetFile` is a YAML tileset that exists and checks and has every tile its cells place; each sprite's `atlas` exists and has its `frame`; an inline tilemap's `tileset` atlas has a frame for every tile ID it uses; a `material` file exists, is a valid material, and its `texture` exists; a `model` is a `.gltf`, `.glb`, `.obj` or `.stl` file that exists and loads with `gltf.LoadModelFS`, holds the node a `modelNode` names or the mesh a `modelMesh` names, and draws no skinned vertex with more than four joint influences across its `JOINTS_n` / `WEIGHTS_n` sets (a warning that counts the vertices and the largest share of a vertex's weight dropped, since each keeps its four largest influences) or a coarser `_LOD<n>` sibling of a skinned node that has joint influences but no skin, uses a joint the finest level's skin lacks or binds one in another pose (a warning, since such a level is not drawn), or a node below an `MSFT_lod` alternate that is not drawn in full (a warning, [scenemodel](scenemodel.md#lod-levels-and-occluders-904)), and a `mesh` is a built-in primitive ([scenemodel](scenemodel.md)); the `physicsLayer` of an `occluder2d` or `navregion2d` component is a physics layer of at least one tileset of the tilemaps it reads (a warning that lists the names they have, since the component then finds no tile shapes); a scene that instances or inherits others resolves, and each of its connections' `from` and `to` names an object of the resolved scene — and when the project has an editor command, its components and each connection's event, handler and handler arguments are checked against the project's component registry too ([Checking connections](editor.md#checking-connections)) |
| Tiled maps (`.tmj`) and tilesets (`.tsj`) | External tilesets are JSON tilesets (`.tsj`, or `.json` as older Tiled versions named them; not `.tsx`) that exist; tileset and image-layer images exist, also inside group layers; the map loads with `tilemap.LoadTiled`. A Tiled XML map (`.tmx`) that a scene names loads with `tilemap.LoadTiled` together with its external tilesets (`.tsx` or `.tsj`), and every tileset and image-layer image it draws exists |
| YAML tilesets (`*.tileset.yaml`, `*.tileset.yml`) | They parse and validate as the [tileset format](tilemap.md#yaml-tilesets); a grid tileset's `image` exists and is large enough for its `columns`, `tileCount`, `spacing` and `margin`; an atlas tileset's `atlas` exists and has each of its `frames` |
| LDtk projects (`.ldtk`) | Tileset images, level backgrounds, and external level files (`.ldtkl`) exist; the project, with its external levels, loads with `tilemap.LoadLDtkAllWith` |
| Sprite atlases (JSON with top-level `frames` and `meta`, as TexturePacker and Aseprite export) | `meta.image` exists; every frame lies inside the image; the atlas loads with `sprite.LoadAtlas`; reduced-scale variants (`name@<s>x.json`, `0 < s < 1`) carry a matching `meta.scale`, hold the same frame names as their base atlas, and every scale declared in `game.yaml`'s `scales` is present once any variant is built |
| `game.yaml` and every other reference between files | `game.yaml` parses and validates as the [project file](project.md); each autoloaded scene and resource exists, as does each `assets` target's `in` (a folder for an atlas or glyph-image font), each font target's `charsFrom` and `charsFile` inputs, and every other file a reference names that the rows above do not reach: the scene a scene `inherits` and the scene an object instances (`scene`), whatever its file is called, the materials, models and tilemap sources in overrides and in scenes not named `*.scene.yaml`, a material's `texture` wherever the material is used, and the buffers and images a `.gltf` model keeps in separate files. What `game assets` writes (`out`, `cache`, `manifest.in`) and the navigation mesh file a scene's `navMesh` names, which `game navmesh` writes, need not exist yet. For every font target meant for a locale (either via `locale` or by listing that locale's string table in `charsFrom`), every string and plural form in that locale's localization tables must be drawable by the font target (checking the baked `.fnt` when present, or the source font and character sources before baking), naming each missing key and character |
| Project indexes (`game.index.yaml`) | They parse, and no two scene or resource files of one project share a `uid`, as a copied file does until `game index` gives it its own; separate projects, such as two games made from one template, may |
| Generated plugin files (`plugins_gen.go`, `editor_plugins_gen.go`) | When `game.yaml` lists external plugins or either generated file exists, both files match what `game plugin sync` generates; stale or missing generated files fail the check with a prompt to run `game plugin sync` |

A path a map, tileset or atlas writes is relative to that file, as Tiled, LDtk and texture packers write them. A scene's tilemap `source`, `tilesetFile`, `material` and `model`, a YAML tileset's `image`, and a material's `texture`, are relative to the project root: the nearest directory above the scene holding `game.yaml`, `nsgo.yaml` or `go.mod`, or the checked directory when there is none. A scene names an atlas the way its game's `sceneformat.AssetResolver` does, so the check finds it by file name: the atlas JSON in the same project whose base name without `.json` is the name (`actors` is `art/actors.json`), or whose path from the project root is (`art/actors`). When several match, the one nearest the scene wins, counting the directories up from the scene and down to the atlas, so an atlas beside the scene beats one in a subdirectory, and two equally near are reported as ambiguous until the scene names one by its path. When no atlas matches but a JSON file of that name does not parse or is not an atlas, that file's fault is reported. A path must be relative and use forward slashes, and must not lead outside the checked directory. PNG, JPEG and GIF images must decode; other images only have to exist.

Directories whose names start with `.` or `_`, and those named `testdata`, are skipped, as the go command skips them. A problem the loader of a map or atlas reports names no line, so it is printed as `file: message`; the check runs that loader only once the file's references resolve, so one fault is not reported twice.

When a reference names a file that is gone and the project index knows where it went, the problem says so, and [`game index`](#index) updates the reference:

```text
scenes/room.scene.yaml:10: material "materials/stone.material.yaml": not found; it moved to "materials/rock.material.yaml"; run game index to update the reference
```

When `game.yaml` records an [`origin`](project.md#the-file) of kind `template` naming a template this version of `game` embeds, `game check` also compares the project with that template, byte for byte, and prints what is still unchanged as warnings, `file:line: warning: message`, after the problems: the Go files holding the rules (other than `main.go` and tests) and the data files (YAML, JSON, CSV and Yarn files other than `game.yaml`, `nsgo.yaml`, `game.index.yaml`, `brief.yaml`, `template.yaml`, `playtest.yaml`, touch layouts and files under `.vscode` or `.github`) still equal to the template's, listed together in one warning; a `name` or window title still the template's; and a `README.md` or `CREDITS.md` still the template's. Warnings do not fail the command: with no problems it exits with 0 and its summary counts them. For a deliberate as-is copy, list the warnings to leave out in `origin.keep`: `rules`, `data`, `name`, `readme` or `credits`.

```text
game.yaml:20: warning: 12 rule and data files still equal template "cards2d": board.yaml, game.go, hud.go, notice.go, project.go, render.go, rules.go, rules.yaml, save.go, strings/en.yaml, strings/zh.yaml, table.go; change them, or add rules or data to origin.keep for a deliberate copy
README.md: warning: README.md is still template "cards2d"'s; rewrite it for this game, or add readme to origin.keep
```

When `origin.path` and `origin.source` identify different bundled templates, `game check` skips the comparison. The same template residue warnings also appear in the editor's Problems panel (as advisory warning rows) and in the editor MCP `game_check` tool (with `severity: "warning"`). See [the template guide](templates.md) for how the origin selects a template.

When the checked directory is a project with its own editor command (either a `main` package in `cmd/editor` importing `pkg/editor/editorcmd`, or a `main` built with `-tags gameeditor` as `game generate editor` writes), `game check` runs that command with `-check <dir>`, which runs `assetcheck.CheckWith` using the project's `editorcmd.Options.Components` plus the built-in physics and skeletal components so component fields and connection events, handlers and arguments are checked too (including connections brought in by instanced or inherited scenes). Without an editor command, `game check` checks connection objects only and, when any scene has connections, prints a note explaining that events and handlers were not checked and how to enable it with `game generate editor`.

The project editor command also checks YAML data tables that match `editorcmd.Options.DataTables`, printing `file:line:column` when the source position is known. In a project without a compatible editor command, `game check` prints a note that the typed data table checks were skipped. See [Data tables](datatable.md) for the registry API.

The CI workflow runs `game check` on the sample games. To run it in a game's own CI, add the command as a tool as above and run `go tool game check` from the game's directory. The checks are also a package, `github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck`, whose `Check` takes an `fs.FS` and returns the problems as values, and whose `CheckWith` takes the game's component registry so tests (such as `action3d`'s `TestScenesCheck`) can check events and handlers directly without an editor command.

To check recorded frames or replays for photosensitive general flashes, saturated-red flashes, and regular stripe patterns (WCAG 2.3.1 / ITU-R BT.1702 / XAG 118), run `game check flashes`:

```sh
go tool game check flashes path/to/frames/
go tool game check flashes -viewing desktop -fps 30 path/to/cutscene/
go tool game check flashes -scene scenes/level.scene.yaml testdata/boss.replay.yaml
go tool game check flashes -run TestFlashes testdata/boss.replay.yaml
```

A directory of `.png` frames (sorted lexically) or a single `.png` image is analyzed directly with the shared [`a11y/flash`](a11y.md#flash-analysis) analyzer (at `-fps`, default `60`). `-viewing tv` (default) measures the area limit `-area` (default `0.25`) against the whole frame and `-viewing desktop` against the fullest 10-degree field; `-grid` sets the analysis cells along a frame's longer side (default `160`) and `-red wcag20` selects WCAG 2.0's red flash test instead of WCAG 2.2's. These four flags apply to PNG frames and `-scene` renders; tests checking a recording set their own `gametest.PhotosensitivityOptions`. A `.replay.yaml` file is validated with `replay.LoadFile`, then either rendered headlessly frame by frame against `-scene` (`-width`/`-height`, default `320×180`) or passed to `go tool nsgo test -run <regexp> <pkg> -count=1` with `NSGO_FLASH_RECORDING` and `NSGO_FLASH_FPS` set. Each failing window prints its kind (`flash`, `red_flash`, or `pattern`), frame range, flash count or stripe pairs and area, and the command exits 1.

### deps

```sh
go tool game deps scenes/level1.scene.yaml
go tool game deps -json scenes/level1.scene.yaml
```

Resolves a YAML scene file (including instanced and inherited scenes, tilemaps, tilesets, chunk folders, images, atlases, materials, 2D and 3D particle emitters, particle effects and the emitter files they name, models, sounds, and skeletal rigs) with `sceneformat.Dependencies` and prints every dependency deduplicated and sorted by kind and path. Pass `-in <dir>` to override the project root, or `-json` to print a JSON array of `{"kind", "path"}` objects for pack or DLC build scripts.

### diff

```sh
go tool game diff
go tool game diff origin/main..HEAD
go tool game diff -format markdown origin/main..HEAD > scene-diff.md
go tool game diff origin/main..HEAD -- scenes data
go tool game diff -old "$LOCAL" -new "$REMOTE" -path "$MERGED"
```

Summarizes the scene, prefab and data table changes between two revisions object by object, so a reviewer sees "the door moved from the actors layer to props and its health went from 2 to 5" rather than four unrelated text hunks in canonical YAML. It reads the old side from the Git object database and the new side from the other revision or from the working tree, parsing each file with the same loaders the editor and `game check` use: scenes and prefab scenes with `sceneformat`, prefab documents (`*.prefab.yaml`) field by field, and canonical YAML data tables (`version: 1` with `rows`) row by row with `datatable`. Other YAML files are compared field by field; other text and binary files are reported as changed. No format is invented: the files are read as the [scene](editor.md), [data table](datatable.md) and prefab formats define them.

The first argument is the comparison: `A..B` compares two commits, `A` compares a commit with the working tree, and no argument compares `HEAD` with the working tree (staged and unstaged changes, and untracked files, which appear as added). Remaining arguments are Git pathspecs. A file Git reports as renamed is diffed across the rename. A deleted and an added file that hold the same stable `uid` in their header, or in `game.index.yaml` at each revision, are also paired as a rename, so a heavily edited file moved without Git's similarity detection is still reported as renamed rather than as an unrelated removal and addition. An object that only one side has is reported as added or removed explicitly, and a changed object's changed fields name their YAML paths, such as `x`, `components.health.max` or `overrides.body.x`, with a layer move reported as `layer` and a reparenting as `parent`. Scene v2 instances (`scene`) and overrides (`overrides`, `overrides.<id>.<field>`) are compared as fields of the object that holds them, and a scene's own `inherits`, `overrides` and `layerOverrides` are compared as scene-level fields.

`-format text` (the default) writes one section per file, `-format markdown` writes a pull request comment with the compared revisions in the heading, and `-format yaml` writes a deterministic `version: 1` document for tools. Output is stable: the same two revisions always give the same bytes, with no timestamps. The text format is empty when nothing changed.

The command exits with 0 when the comparison succeeds, including when it found changes, 1 when a revision cannot be resolved, a file cannot be read or compared, or `-check` found changes, and 2 on a usage error. `-check` makes the command a CI gate; without it, a workflow can write `game diff -format markdown origin/main..HEAD` and post the file as a comment. `-in` names the project directory, the nearest one holding `game.yaml`, `nsgo.yaml` or `go.mod` by default.

For `git difftool`, `-old` and `-new` compare two files directly instead of revisions, and `-path` names the file in the output. Configure the tool once per clone:

```sh
git config difftool.nsgo-scene.cmd 'go tool game diff -old "$LOCAL" -new "$REMOTE" -path "$MERGED"'
git difftool -t nsgo-scene origin/main..HEAD
```

Git passes the pre-image and post-image as temporary files (`$LOCAL` and `$REMOTE`) and the compared path as `$MERGED`, which `-path` uses as the heading. See [working as a team](teams.md#review-gates) for a CI example, and [`sceneformat.DiffObjectDetails`](editor.md#merging-scene-files-in-git-1058) for the structural comparison behind the report.

`-patch` appends the plain unified diff after the summary, and is the mode the `nsgo-scene` Git diff driver uses. `game merge -setup` configures `diff.nsgo-scene.command`, and the `.gitattributes` written by the templates and `-setup` routes `*.scene.yaml`, `*.scene.yml`, `*.prefab.yaml`, `*.prefab.yml`, `*.table.yaml` and `*.table.yml` to `diff=nsgo-scene`, so `git diff` prints the object-level summary above the text diff on every clone that ran the setup. Git only runs external diff drivers from `log` and `show` when asked, so `git log -p --ext-diff` prints the same summary; the `git difftool` configuration above is not needed for either.

### assets

```sh
go tool game assets
go tool game assets -check
```

### `dlc`

`go tool game dlc build definition.yaml` creates a deterministic ZIP from the built asset directory (using `zip.Store` for pre-compressed media extensions) and updates both `manifest.json` and the versioned `catalog.json` (incrementing `serial` automatically unless `-serial` is set). Use `-root`, `-out`, `-url`, and `-serial` to select the input, output, CDN URL, and catalog serial. `go tool game dlc diff base.zip target.zip` computes a verified entry-level `.delta.zip` patch between two pack archives, writes it into `-out`, and attaches its `PackDelta` entry to matching packs in `catalog.json` and `manifest.json` (accepting `-out`, `-url`, `-serial`, and `-base-version`). `GAME_PACK_KEY` signs each archive digest and the canonical `catalog.json` document. `go tool game dlc verify catalog.json -key <public-key>` (or `manifest.json`) verifies the catalog signature, every local archive, and any referenced delta patch before publishing.

Builds every asset target that `game.yaml` (or the file `-in` names) declares, in one run: it packs the atlases, encodes the textures and converts the audio as `pack`, `tex` and `audio` do, bakes the fonts into bitmap fonts and packs the models into single GLB files, then regenerates the manifest as `manifest` does. Each target is rebuilt only when it changed: a second run with nothing changed writes no file, and changing one image repacks only the atlas it belongs to. It prints a line for each target it built and then the counts, such as `1 built, 4 up to date`.

The targets are the `assets` section of `game.yaml`, the project file, which the command reads through package `project` as the game and the editor do, and which `release` accepts too, so one `game.yaml` holds them beside the window, input, autoload and export settings ([Project File](project.md)). The file is versioned YAML and the command refuses a field it does not know, a file without an `assets` section, and a file the project schema refuses. The section's paths are slash-separated, relative to the file's directory, and may not leave it:

```yaml
version: 2
name: Cave Run
id: dev.nsgo.game.examples.caverun
appVersion: 0.1.0
window: {width: 480, height: 640}
assets:
  atlases:
    - name: ui            # pages ui.png and ui.json
      in: art/ui          # PNG images, searched recursively
      out: assets/atlases
      padding: 2          # 1 when omitted
      extrude: 1
      maxWidth: 2048
      maxHeight: 2048
      scale: 1            # or scales: [1, 0.5] (mutually exclusive)
      trim: true          # true when omitted
    - name: actors        # writes actors.json/png and actors@0.5x.json/png (actors-0@0.5x for multi-page)
      in: art/actors
      out: assets/atlases
      scales: [1, 0.5]    # each in (0, 1], deduplicated and sorted descending; mutually exclusive with scale
  textures:
    - in: art/albedo.png
      out: assets/albedo.ktx2
      format: bc1         # rgba8, bc1, bc3, bc7, etc2, etc2-rgba, astc4x4 or uastc; rgba8 when omitted
      mipmaps: true
      srgb: true
  audio:
    - in: sfx/jump.wav
      out: assets/jump.wav
      format: wav         # wav, aac or mp3; wav when omitted
      rate: 22050
      channels: 1
      peakDB: -1          # or rmsDB, not both
      bitrate: 128        # for aac and mp3
  fonts:
    - in: fonts/Inter.ttf # a TrueType or OpenType font
      out: assets/fonts/hud.fnt  # pages hud.png, or hud-0.png, hud-1.png and so on, beside it
      size: 24            # pixels; 32 when omitted
      chars: " 0123456789:" # printable ASCII when chars, charsFrom and charsFile are all omitted; merged otherwise
      charsFrom:          # collect characters from l10n tables, *.table.yaml data tables and *.scene.yaml scenes
        - l10n/zh-Hans.yaml
        - data/items.table.yaml
      charsFile: fonts/extra-zh.txt # plain UTF-8 file of extra characters, merged
      locale: zh-Hans     # optional BCP-47 locale checked by game check (inferred from l10n tables in charsFrom when omitted)
      padding: 1          # 1 when omitted
    - in: art/fonts/score # a folder of glyph images: 0.png ... 9.png, plus.png, times.png
      out: assets/fonts/score.fnt
      glyphs:             # maps a name that is not one character to its character
        plus.png: "+"
        times.png: "×"
      spacing: 2          # extra advance in pixels; 0 when omitted
      align: bottom       # top, center or bottom; bottom when omitted
  models:
    - in: models/ship.gltf  # .gltf or .glb, with the buffers and images it names beside it
      out: assets/ship.glb
      scale: 0.01         # 1 when omitted
      animations: true    # true when omitted
  dataTables:
    - in: data            # canonical YAML data tables, searched recursively
      out: build/client/data
      side: client        # client or server
  manifest:
    in: assets
    out: assets/manifest_gen.go
    package: assets
    prefix: "asset:"
    embed: false
    embedDir: ""
  remote:
    out: dist/cdn
    base: https://cdn.example.com/game/
    include: [music/]
```

Every list and the manifest are optional, and each setting means what the flag of the same name means for the single command. Two targets may not write the same file: an atlas named `ui` writes `ui.png` and `ui.json`, or `ui-0.png`, `ui-1.png` and so on with their `.json` files when it needs several pages, so no other target in its folder may write those names, nor another atlas there be named `ui` or `ui-1`. No target, and not the cache, may write over `game.yaml` or a file a target reads, since the next run would then read its own output. An atlas may not write its pages into a folder an atlas reads images from, nor may another target or the cache write a `.png` file there, since the atlas would then pack it on the next run, and the cache may not be inside the manifest's folder, since the manifest would then list it; a folder whose name starts with a dot is skipped by both scans, so any of them may go there. A font's pages are named after its `.fnt` file as an atlas's are after its name, `hud.png` or `hud-0.png`, `hud-1.png` and so on beside `hud.fnt`, and follow the same rules. No target may read a font's page either: fonts are built after textures and models, so a texture made from one would encode the page of the run before.

A font target bakes a TrueType or OpenType font into an [AngelCode BMFont](text.md) that `text.LoadBMFont` reads: the character set is formed by merging `chars`, every file in `charsFrom` (versioned YAML or JSON localization string tables — all strings and plural forms — YAML data tables' string cells, and custom text fields of `.scene.yaml` scenes, with `{placeholders}` and rich-text markup stripped), and any UTF-8 `charsFile` (control characters and line breaks ignored), defaulting to printable ASCII when all three are omitted. The target's cache key covers only the resulting sorted, deduplicated character set, so editing a string rebuilds the font only when the set of characters changes. Each character the font has a glyph for is drawn at `size` pixels, at most 2048, in white with its coverage as alpha, the glyphs are packed onto PNG pages up to 2048 pixels a side, `padding` pixels apart, and the `.fnt` text file records each glyph's place, offsets and advance, the line height and baseline, and the font's kerning between the baked characters. When the characters include Arabic letters, their presentation forms, and the lam-alef ligatures when they include lam, are baked too, so bitmap text draws the letters joined: each form the font's cmap maps, or otherwise the glyphs the font's OpenType substitutions give the letter in that form's context; a form the font has neither way is reported as a warning. A character the font has no glyph for is left out and reported as a warning on standard error; a font with none of them is an error.

An `in` that is a folder of PNG glyph images, such as score digits or damage numbers, bakes the same `.fnt` and pages from the images themselves: a file whose base name's stem is one character, such as `7.png`, draws that character, and `glyphs` maps every other name to its character, such as `plus.png` to `+`; an unmapped name, two images for one character, a `glyphs` entry for a file the folder does not hold and a file that is not a PNG image are refused, as are `size`, `chars`, `charsFrom` and `charsFile`, which pick the glyphs of a font file. Each glyph is drawn at its image's pixels, so `lineHeight` and `base` are the tallest image's height, its advance is the image's width plus `spacing`, and `align` places it at the top, center or bottom of the line; hand-drawn images carry no kerning, so the `.fnt` has none. A folder's own sidecar may set `padding` only.

A model target packs a glTF model into one binary glTF file that [gltf](3d-models-blender.md) loads with nothing to resolve: the buffers the model holds or names, a `.glb` file's binary chunk among them, are merged into the GLB's binary chunk, and each image it names by file or data URI is embedded there with its media type. Every other property is kept, extensions and extras included, and the result is checked by loading it. `scale` puts each root node of the model's scenes under a new node scaled by it, one per root even when several scenes list it, such as `0.01` for a model exported in centimeters, and `animations: false` leaves the animations out. The buffers and images the model names must be relative paths inside the project; they are inputs of the target, so editing a texture beside a `.gltf` file repacks it.

A `dataTables` target filters every `.yaml`/`.yml` table under `in` through the Go row types registered in the project's editor command (`editorcmd.Options.DataTables`), stripping columns tagged for the opposite side and writing canonical `version: 1` YAML under `out` ([datatable](datatable.md#server-only-and-client-only-columns)). Because it needs the project's row types, `go tool game assets` delegates to the project's editor command (`-assets`) whenever `dataTables` is configured, and fails when any table under `in` matches no registered row type so nothing ships unfiltered by accident. The cache key covers both the table files and the matched row types' columns and sides, and any stray YAML file left in `out` is reported by `-check` and removed on build.

When `remote` is configured, `go tool game assets` copies loose assets into `remote.out` under content-hashed filenames (`<name>.<hash8>.<ext>`) and writes a sorted, versioned `remote.yaml` manifest mapping each URI (`remote.prefix`, `"asset:"` by default, plus relative path) to its hashed path, byte size and SHA-256, with `remote.base` recorded as the default origin URL for [`remote.With`](assets.md#remote-assets) (`pkg/assets/remote`). It scans `remote.in`, or `manifest.in` when `remote.in` is omitted (or the outputs of the build targets when neither is set), skipping dotfiles, `.go` files and `*.import.yaml` sidecars, and optionally filtering by `remote.include` prefixes or globs. Previous hashed files whose content changed are removed automatically, and `-resources` redirects `remote.in` while keeping `remote.out` intact.

What each target was built from is kept in a cache, `.game/assets-cache.yaml` unless `assets.cache` names another path. It is YAML: for each target, a SHA-256 key over its settings, the version of the game layer that built it, the path and content of every input, a model's buffers and images included, and of the import settings sidecar beside it and, for AAC and MP3, the external encoder and its version, and the path and SHA-256 of every file it wrote. A target is up to date when its key matches and its outputs are still on disk with that content, so editing or deleting an output also rebuilds it, and so does installing another encoder. When an atlas needs fewer pages than before, the pages it no longer writes are deleted, and so are other page files of its name in its folder. When a target is renamed, moved to another output or removed from `game.yaml`, the files it last wrote are deleted before the manifest is generated. The manifest needs no cache entry: it is generated each run, which reads no file's content, and written only when it differs. A missing or damaged cache only costs a full rebuild. Add the `.game` folder to `.gitignore`.

`-resources` writes every built target's outputs and the manifest's input scan into `resources/` (replacing a leading `assets/` prefix when present) and emits `"asset:"` URIs in the manifest with `embed` turned off, so built assets ship in NSGo's app resources rather than an embedded directory. `-force` rebuilds every target. `-check` writes nothing in the project: it lists the targets that are out of date and exits with 1 if there are any, for CI. A target the cache does not show as up to date, as in a fresh checkout without the `.game` folder, is built in a temporary folder and counts as up to date when the files in the project are exactly what it writes, so CI needs no cache when the outputs are committed. AAC and MP3 are the exception: another encoder, or another version of one, writes different bytes for the same input, so without a cache entry they count as up to date when their output exists, and CI needs no encoder. An atlas whose folder holds a page file of its name that it does not write, such as `ui-1.png` left from a build that needed more pages, is out of date until a build deletes it. When a target fails, the command keeps the cache of the targets it built before it, so the next run starts from there.

#### Import settings beside each asset

An asset may have a sidecar: a YAML file beside it, named after it with `.import.yaml` appended, such as `art/albedo.png.import.yaml`, that says how it is imported and who made it under what license. A setting in the sidecar overrides the same setting of the target that reads the file, so one asset's import is changed by editing the file beside it, and the next run rebuilds the targets that read it. A sidecar is versioned YAML that package `github.com/nsgo-dev/nsgo-game/pkg/importsettings` reads and writes; it holds one `image`, `audio`, `font` or `model` section, a `credit` section, or a credit with one of the others, refuses a field it does not know, and is validated by the [published schema](schemas.md) `https://nsgo.games/schemas/import.v1.json`.

```yaml
# art/albedo.png.import.yaml, read by a texture target
version: 1
image:
  filter: nearest     # linear or nearest, written into the KTX2 key/value data as game.filter
  format: rgba8       # rgba8, bc1, bc3, bc7, etc2, etc2-rgba, astc4x4 or uastc
  mipmaps: false
  srgb: true
```

```yaml
# art/hero/run.png.import.yaml, read by the atlas whose folder holds run.png
version: 1
image:
  slice: {width: 16, height: 16, margin: 1, spacing: 2, count: 6}
  nineSlice: {left: 4, top: 4, right: 4, bottom: 4}  # optional; written to packed meta.slices
  pivot:
    default: [0.5, 1]
    cells:
      - cell: 2
        pivot: [0.25, 0.75]
```

```yaml
# music/theme.wav.import.yaml, read by an audio target
version: 1
audio:
  format: wav         # wav, aac or mp3
  rate: 32000
  channels: 2
  rmsDB: -14          # or peakDB; either one replaces the target's normalization
  bitrate: 128
  loop: {start: 44100, end: 1323000}  # in the source's sample frames; end 0 or left out is the end of the sound
```

```yaml
# fonts/Inter.ttf.import.yaml, read by a font target
version: 1
font:
  size: 24
  chars: " 0123456789:"  # each once, in any order; merged with charsFrom and charsFile
  charsFrom:
    - l10n/zh-Hans.yaml
  charsFile: fonts/extra-zh.txt
  padding: 2
```

```yaml
# models/ship.gltf.import.yaml, read by a model target and scenemodel.Build
version: 1
model:
  scale: 0.01
  animations: false
  lodHysteresis: 0.05
  lods:
    - { node: Ship_LOD0, minScreenRatio: 0.25 }
    - { node: Ship_LOD1, minScreenRatio: 0.0 }
```

```yaml
# assets/fonts/pixel.ttf.import.yaml, a credit beside an asset no target imports
version: 1
credit:
  author: Ana Souza
  license: OFL-1.1    # an SPDX license expression
  source: https://example.com/pixel-font
  notice: |-
    Copyright 2026 Ana Souza.
    Licensed under the SIL Open Font License, Version 1.1.
```

- A texture target reads `filter`, `format`, `mipmaps`, `srgb` and `array`. `filter` is stored under the key `game.filter` of the KTX2 file's key/value data, and [`render3d.LoadKTX2`](render3d.md) sets the sampler's filters from it when it loads the texture: `nearest` draws it sharp, as pixel art wants, and `linear` blends neighboring texels. `array: {columns: 4, rows: 2}` cuts the image into that grid of equal cells and writes them, row by row from the top left, as the layers of one KTX2 2D texture array, such as terrain splat layers or a flipbook a shader samples by index; the image's width and height must divide by the columns and rows, and the grid may hold at most 2048 cells. `slice` and `pivot` are refused, since a texture holds the whole image, unless an atlas also reads the image.
- An atlas target reads `slice` and `pivot` from the sidecar of each image in its folder: `slice` cuts the image into cells of `width` by `height` pixels, `margin` pixels from its top and left edges and `spacing` pixels apart, taken row by row, and cell `i` of `run.png` is packed as the frame `run_i.png`. `count` keeps the first cells; left out, every cell that fits is a frame. `pivot` sets normalized `[x, y]` pivot coordinates as fractions of the untrimmed frame size (from `[0, 0]` at top left to `[0.5, 1]` at bottom center), written into each packed frame's TexturePacker `pivot` field so `sprite.LoadAtlas` sets `Frame.PivotX` and `Frame.PivotY`: `default` applies to an unsliced image and every cell of a sliced sheet without an override, and `cells` lists per-cell `{cell, pivot}` overrides in ascending 0-based cell order (requiring `slice`). The texture settings, `filter` included, are refused there, since an atlas page is one texture for every image packed into it, unless a texture target also reads the image: an image read by both may hold both kinds of settings, and each target takes its own. A frame that takes the name of another image in the folder is refused.
- A font target reads every `font` setting: `size`, `chars` and `padding`. Listing the same characters in another order changes nothing.
- A model target reads `scale`, `animations` and `textureFormat` (`uastc`, converting the model's PNG/JPEG textures to UASTC KTX2 with `KHR_texture_basisu`; external images also honor their own image sidecar's `filter`, `mipmaps` and `srgb`).
- `game release` and `game credits` read `credit`, which any asset's sidecar may hold, beside an `image`, `audio`, `font` or `model` section or on its own; `game assets` builds nothing from it. `author` and `license` are required. `license` is an [SPDX license expression](https://spdx.github.io/spdx-spec/v2.3/SPDX-license-expressions/): identifiers from the SPDX license list such as `CC0-1.0`, `CC-BY-4.0` or `OFL-1.1`, joined by `AND` and `OR` and grouped by parentheses, a `+` for "or any later version" and `WITH` for an exception, such as `MIT OR Apache-2.0`; a license with no identifier, such as a store's or a studio's own, is `LicenseRef-` followed by a name of its own, with its terms in `notice`. Its form is checked, not the identifier against the list, and `NONE` and `NOASSERTION` are refused. `source` is where the asset came from, usually a URL, and `notice` is text the license asks to be shipped with the asset, such as a copyright line, kept word for word and on several lines if need be.
- An audio target reads every `audio` setting. `loop` is written into the WAV output's `smpl` chunk as a forward loop that repeats forever, scaled to the output rate; AAC and MP3 files carry no loop points, so the generated manifest records the loop of a sound converted to one of them, as times in the output, and the build prints it; the `manifest` target must cover the output, or the build fails and the sound needs `wav`. Such an `aac` output must be `.m4a`, which records the encoder's priming samples so the loop lands where it was authored. A loop already in a source WAV's `smpl` chunk is kept the same way; a sidecar `loop` replaces it. `game manifest` run by hand does not know these loops, so let `game assets` write the manifest. `sound.Music.PlayAuthoredLoop` plays that loop at run time. A WAV of more than two channels needs `channels` set to 1 or 2, which downmixes it as [`audio`](#audio) does, since the game plays only mono or stereo.

A sidecar's settings are part of the key of every target that reads its asset, so adding, editing or deleting them rebuilds those targets and no others, and `-check` reports them as out of date until the next run. Its `credit` section, comments and layout are not, since they change no output: fixing an author's name rebuilds nothing. Sidecars are not assets: the manifest skips files named `*.import.yaml`, and an atlas packs only `.png` files. `game pack`, `game tex` and `game audio` read the sidecar beside their input too, under the flags given. A sidecar in a folder a target reads from (an atlas's folder and the folders below it, or the folder of a texture, audio, font or model input) whose asset no target reads is refused, so a mistyped name, a sidecar beside a JPEG in an atlas folder, or one named in another case than its asset, such as `Hero.PNG.import.yaml` beside `hero.png`, is an error rather than settings that silently do nothing. A sidecar that holds only a `credit` says nothing about the build, so it may sit beside any file in those folders, such as a JPEG or an image a model embeds, as long as the file is there under exactly its name.

### datatable

```sh
go tool game datatable import enemies.csv data/enemies.yaml --header-rows name,comment,type
go tool game datatable import balance.xlsx data/enemies.yaml --sheet Enemies --header-rows name
```

Imports a `.csv` or `.xlsx` spreadsheet into a canonical, deterministic `version: 1` YAML data table through `datatable.Document` ([`datatable`](datatable.md#importing-from-spreadsheets)). `--header-rows` names the leading header rows in order (`name` is required; `comment`, `type`, and `side` are optional); `--sheet` selects the worksheet in an `.xlsx` workbook (defaulting to the first sheet). When the output sits inside a project with an editor command (`game generate editor` or `cmd/editor`), the command validates the imported table through the project's `-check` path against registered row types and rolls back the output file on failure. Binary `.xlsx` workbooks are import-only sources and should be kept out of the repository.

### generate

```sh
go tool game generate component player_health
go tool game generate system movement
go tool game generate -main scene level_one
go tool game generate prefab enemy
go tool game generate screen screens/hud.screen.yaml
go tool game generate editor
```

Writes the code and files of a new component, system, scene or prefab, typed Go bindings for a `*.screen.yaml` file, or the game's editor command, into the game in `-in`, the working directory by default, laid out as [`game new`](#new) lays out a project, and prints the path of each file it writes. The Go code goes into the package in that directory, under that package's name, and every scaffold Go file comes with a test beside it. The name for `component`, `system`, `scene` and `prefab` is ASCII letters and digits starting with a letter, in camel case or with its words joined by `-` or `_`, and is written in each form it is used in: `player_health`, `player-health` and `PlayerHealth` all give the Go type `PlayerHealth`, the key `playerHealth` and files named `player_health_*`.

| Kind | Writes | Registers it in |
| --- | --- | --- |
| `component` | `<name>_component.go`: a struct (`PlayerHealth`) and the `sceneformat.ComponentType` scene files set it by (`playerHealth`), both without fields | `Components`, the `sceneformat.ComponentRegistry` that loading a scene checks its objects' components against |
| `system` | `<name>_system.go`: a function `MovementSystem(w *entities.World, dt time.Duration)`, added to the scheduler as `movement` | `Systems`, the `entities.Scheduler` the game steps each fixed step |
| `scene` | `scenes/<name>.scene.yaml`: a scene in the scene format's current version with an empty layer named `main` and the virtual resolution of `game.yaml` (its window's size when it has none); and `<name>_scene.go`, which embeds the file and parses it with `LoadLevelOneScene`, checking its components against `Components` | `game.yaml`'s `autoload` scenes with `-autoload`, and as its `mainScene` with `-main` |
| `prefab` | `prefabs/<name>.scene.yaml`: a scene of one object whose `prefab` is the name, for other scenes to instance with `scene: prefabs/enemy.scene.yaml`; and `<name>_prefab.go`, an `entities.Prefab` (`EnemyPrefab`) of that name | `Prefabs`, the game's prefabs by name |
| `screen <path>` | `<name>_screen_gen.go`: deterministic typed bindings (`HUDScreen`, `HUDCallbacks`, `BuildHUDScreen`) for a `*.screen.yaml` file; re-running overwrites the generated file identically and `game check` reports it when stale | none; call `Build<Name>Screen` directly |
| `editor` (no name) | `editor.go`: the game's scene editor, a `main` function built with the `gameeditor` tag that runs `editorcmd.Main` with `Components` and `editorPlugins`; `editor_plugins_gen.go`: the generated empty `editorPlugins` slice managed by `game plugin sync`; and `editor_test.go`, which opens the project in it | adds `//go:build !gameeditor` to the file that declares the game's own `main`, so the tag builds the editor in its place |

The registries are declared once, in `components.go`, `systems.go` and `prefabs.go`, which the first component, system, scene or prefab that needs one writes. Each generated file adds itself to its registry in an `init` function, so `generate` never edits a file that is already there. The game uses them where it loads scenes and runs its loop: `sceneformat.ParseWith(data, sceneformat.ParseOptions{Components: Components})` refuses a component or field a scene sets that no component describes, and `Systems.Step(world, dt)` in the `gameloop.Loop`'s `Update` runs the systems in their order, which `entities.After` and `entities.Before` set where each one is added. Fill in the generated code from there: a component's fields and the `sceneformat.Field` of each one a scene may set, a system's queries, a prefab's components with `entities.With`.

The editor command is the game's own package built with the `gameeditor` tag, because a game made with `game new` keeps its code in its `main` package, which no other package can import: built that way, the editor links the game's component types, and the game built without the tag links no editor. [`game editor`](#editor) runs it on the project as `go run -tags gameeditor .`, so the project's scenes open with their components and fields checked against `Components`, which the inspector lists. Install third-party plugins with [`game plugin add`](#plugin), which updates `plugins:` in `game.yaml` and regenerates `plugins_gen.go` and `editor_plugins_gen.go` (keeping code only the editor uses behind the `gameeditor` tag); hand-wired plugins inside the game's own module are listed in `plugins:` with the project's own module path ([Editor plugins](editor.md#editor-plugins-492-898)). Run its test with `go tool nsgo test . -tags gameeditor`. `generate editor` refuses a package that is not `main` or has no `main` function, a file declaring `main` whose build constraint is a legacy `// +build` line or names `gameeditor` already, as a second `generate editor` finds it, a file declaring `main` that also declares something the rest of the package needs, which the editor build, leaving out the whole file, would lose: a name another file or a test uses, an `init` function, a blank `var`, or a method on a type another file declares (move it into another file), and identifiers the package already declares (while keeping an existing `editor_plugins_gen.go` written by `game plugin sync`); when rewriting that file fails, it removes what it wrote.

What `generate` writes builds, passes the tests `go tool nsgo test` runs and passes `game check` as it is. It writes nothing and fails with 1 when a file it would write already exists, or when the package already declares an identifier it would declare, in any of its files, tests and files for other platforms included; choose another name then. It also fails when the package declares `Components`, `Systems` or `Prefabs` as something other than a variable, or declares a name a generated file imports a package as, such as `entities` or `time`, and refuses `components`, `systems` and `prefabs` as names, since their Go names are the registries'. `-autoload` and `-main` rewrite `game.yaml` in the form `game project fmt` writes, so they refuse a `game.yaml` in another form, such as one with comments, which rewriting would lose, until `game project fmt` has rewritten it, and refuse a name `game.yaml` already autoloads. The starter's `TestAutoloadsLoad` checks the files `game.yaml` autoloads, so an autoloaded scene that goes missing fails the game's tests; it reads them from the project directory, so it is skipped under `nsgo test -target` on a phone, a simulator or the web, where the generated tests read only the scene files their code embeds.

### mv

```sh
go tool game mv materials/stone.material.yaml materials/rock.material.yaml
go tool game mv -dry-run art gfx
go tool game mv -tag status.debuff.poison status.debuff.venom
```

Moves or renames a file or directory and rewrites every reference to what it moves: in `game.yaml` (including `tags.file` and installed pack folders in `packs[].dir`), scenes, resource files, and Tiled and LDtk files, whose own paths relative to themselves are rewritten too when they move. With `-text-key`, renames a localization text key across screen files and YAML string tables instead of moving a file. With `-tag`, renames a [gameplay tag](tags.md) (and its descendants when the old tag is a parent prefix) across the tag registry and gameplay YAML files (inventory catalogs, card boards, cues, stats effects, and tag queries). Each reference is changed in place, keeping its quotes and the rest of its file byte for byte, comments included. The project index, `game.index.yaml`, is brought up to date. The paths are taken from the working directory and must lie inside the project, the directory `-in` names or else the nearest one at or above the working directory that holds `game.yaml`, `nsgo.yaml` or `go.mod`. Each change is printed; `-dry-run` prints them without making them, as it does for `release`. A move that would leave a reference broken is refused before anything changes, as are moving `game.yaml` or the index, a move onto an existing file, a move out of the project, and moving an individual file or subfolder tracked in an installed pack's `files` list without moving the pack's folder. See [Stable references](project.md#stable-references).

### index

```sh
go tool game index
go tool game index -dry-run examples/caverun
go tool game index -check
go tool game index -rebuild
```

Gives every scene and resource file without a `uid` one, as a line after its `version`, points every reference to a file that was moved without the tools at the file's new path, gives a copied file that kept its original's uid a new one, and writes `game.index.yaml` at each project root, listing each scene and resource file's path and uid and each other referenced file's path and SHA-256 (with CRLF normalized to LF for text files so indexes agree across operating systems). It prints each change, or that the index is up to date; `-dry-run` prints them without making them. The directory is the one named, `-in`, or else the nearest at or above the working directory holding `game.yaml`, `nsgo.yaml` or `go.mod`. Unlike `check`, which checks the working directory and what is under it, `mv` and `index` default to that whole project, since a reference to a moved file can be anywhere in it and the index sits at its root: run from a subdirectory, `check` looks at the subdirectory alone while `index` updates the whole project. Run it once to start keeping an index, and again after moving files by hand or with Git; commit the index with the files. `-check` prints the same plan without writing and exits 1 when any uid, reference, hash or index entry needs an update, so a CI job can reject a stale index. `-rebuild` treats an unparsable `game.index.yaml` (such as one left with Git conflict markers) as absent and rebuilds it from the project tree instead of refusing to run.

### library

```sh
go tool game library list tiles
go tool game library install dungeon-tiles
go tool game library remove dungeon-tiles
go tool game library digest library/packs/dungeon-tiles
go tool game library publish library/packs/my-pack -tags 2d,tiles
go tool game library -index library publish ../healthkit -version 1.2.0 -pr
go tool game library keygen -publisher example -out keys
go tool game library -index library sign -key keys/example.release.key -cert keys/example.release.cert dungeon-tiles
go tool game library -index library revoke -key keys/example.root.key example 6a3803d5f059902a
```

Lists the packs of a library that match the words given (`-kind` keeps one kind), with the version the project has installed, each entry's review tier and the publisher whose signature verified; verifies each pack's signature and its publisher's revocations, warning about an unsigned pack or refusing it when `game.yaml` sets `requireSigned: true`, and installs packs into the project in the working directory (or `-project`), writing their files and recording them and the autoload entries and editor plugins they add in `game.yaml`; installs a newer release over an older one; removes an installed pack; prints a pack directory's digest for the library's index; validates a pack or Go plugin module directory, computes its digest, writes the new or updated entry to a local index deterministically, prints the unified diff, and optionally opens a pull request with `gh` (`publish`, with `-version`, `-source`, `-tags`, `-authors`, `-homepage`, `-icon`, `-screenshots` and `-pr`); and, for publishers, makes a root key, a release key and its certificate (`keygen`, with `-publisher`, `-out`, `-root` and `-valid`), signs entries of a local index (`sign`, with `-key` and `-cert`) and adds release keys or pack digests to a publisher's revocation list (`revoke`, with `-key`). `list` and `install` read the shared library in this repository and the ones `game.yaml` lists under `libraries`, unless `-index` names the only library to read; `publish`, `sign` and `revoke` change the local index `-index` names (`publish` defaults to `library/index.yaml` when present). The index and pack formats, publishing, signing and key handling, what an install may and may not overwrite, and how to add a pack are in [Asset and Plugin Library](library.md).

### credits

```sh
go tool game credits
go tool game credits -in game.yaml -out CREDITS.md
```

Writes the credits file that `game release` writes beside its packages, to `-out`, or prints it when `-out` is empty, from the `assets` section of `-in` (`game.yaml` by default), without building anything. It lists the same assets as `release`, with the author, license and source from the `credit` section of the [import settings sidecar](#import-settings-beside-each-asset) beside each one, and fails with 1, naming the sidecar each uncredited asset needs, when any has no credit, so CI can run it to keep every asset credited. The file is Markdown and depends only on the credits, so the same sidecars always give the same bytes:

````markdown
# Credits

<!-- Generated from the credit section of each asset's import settings sidecar (*.import.yaml). DO NOT EDIT. -->

| Asset | Author | License | Source |
| --- | --- | --- | --- |
| `assets/fonts/pixel.ttf` | Ana Souza | OFL-1.1 | <https://example.com/pixel-font> |
| `sfx/jump.wav` | Kenney | CC0-1.0 |  |

## Licenses

| License | Assets |
| --- | --- |
| [CC0-1.0](https://spdx.org/licenses/CC0-1.0.html) | 1 |
| [OFL-1.1](https://spdx.org/licenses/OFL-1.1.html) | 1 |

## Notices

### `assets/fonts/pixel.ttf`

```text
Copyright 2026 Ana Souza.
Licensed under the SIL Open Font License, Version 1.1.
```
````

The assets are sorted by path. The licenses table counts the assets under each license expression and links each single SPDX identifier to its page in the SPDX license list, and every notice follows word for word. Package `github.com/nsgo-dev/nsgo-game/pkg/tooling/credits` collects the credits and writes the file, for a game that shows them on a screen of its own.

### pixelfx

```sh
go tool game pixelfx -out assets/fx fire/torch
go tool game pixelfx -set seed=4 -set palette=#102,#215,#43a,#8cf,#fff -flip -name frost-torch -out assets/fx fire/torch
go tool game pixelfx -act -fps 30 -out assets/fx moves/ground-pound
go tool game pixelfx -list
```

Renders one of the [pixelfx](pixelfx.md) effects the command was built with to a PNG sprite sheet and its Aseprite JSON, `<name>.png` and `<name>.json` in `-out`, which `sprite.LoadAtlas` reads: every frame at the effect's own frame rate (or `-fps`), laid out in a grid, with each frame's duration and its pivot at the effect's origin, and one animation tag that loops a loop and plays a one-shot once. The name is the effect's (`torch`) unless `-name` gives one, which must be a file name without a directory. `-set name=value` sets one of the effect's options, as a number, `true` or `false`, a color such as `#4a3f69` (`#rgb`, `#rrggbb`, or `#rrggbbaa` with its alpha ignored), colors separated by commas for a palette, or text, and `-flip` mirrors it. `-act` renders the effect acted out instead: the stock character performing it, with its straw target, at 60 frames per second unless `-fps` says otherwise, and the JSON carries the act's timing for a game with its own character. `-list` lists the effects with their size, length and options. An effect, option or value the command does not know exits with 2. The categories it renders are the ones ported so far; each category's port adds its own.

### navmesh

```sh
go tool game navmesh scenes/level1.scene.yaml
go tool game navmesh -out build/level1.navmesh.yaml scenes/level1.scene.yaml
```

Bakes the [navigation meshes](navbake3d.md) of a 3D scene: it resolves the scenes the scene instances and inherits, loads the glTF model (`.gltf` or `.glb`) each object's `mesh` names, from the project root, at the object's 3D transform, and bakes the triangles once for each agent type in the `navigation` section of the [project file](project.md), with that section's settings; without one, it bakes one agent type called `default` with the default settings. It writes the [navigation mesh file](formats.md#3d-navigation-meshes) to `-out`, or to the file the scene's `navMesh` names from the project root, and prints the file and each agent type's number of polygons. The project directory is `-in`, or the nearest directory at or above the working directory that holds `game.yaml`, `nsgo.yaml` or `go.mod`, and the scene must be inside it. The same scene and settings always write the same bytes, so the file belongs in version control beside the scene, and a bake that changes nothing shows no diff. A scene without a `navMesh` and no `-out` exits with 2, and one with no geometry to bake exits with 1.

### placement

```sh
go tool game placement run placements/forest.placement.yaml scenes/valley.scene.yaml
go tool game placement -out scenes/valley_placed.scene.yaml -layer world run placements/forest.placement.yaml scenes/valley.scene.yaml
go tool game placement -dry-run run placements/forest.placement.yaml scenes/valley.scene.yaml
```

Runs a [procedural placement](procgen.md#procedural-placement) file (`*.placement.yaml`) against a 2D or 3D scene: it extracts the scene's tilemaps, `path2d` paths and terrain heightmaps (resolved relative to `-in`, or the nearest directory holding `game.yaml`, `nsgo.yaml` or `go.mod`), runs every sampler, filter and transform deterministically, and writes the spawned prefabs and meshes into a clearly marked generated group (`groups: [placement_generated]`, `properties: {generated: true}`) on the target layer (`-layer`, defaulting to the first world-space layer), painting any spawned tiles onto the layer's inline tilemap (`-tile-layer`). Rerunning replaces the previous generated group idempotently without touching hand-placed objects, and the same inputs produce byte-identical scene YAML on amd64 and arm64. Pass `-out` to write to a separate scene file, `-group` to override the generated group ID, `-width`/`-height` or `-cell-scale` to override 2D dimensions, or `-dry-run` to print counts without writing.

### bake

```sh
go tool game bake csg scenes/level.scene.yaml room
go tool game bake lightmaps scenes/level.scene.yaml
go tool game bake -res 512 -samples 64 -bounces 2 -format rgbm lightmaps scenes/level.scene.yaml
```

Bakes offline 3D scene assets in pure Go:

- `bake csg <scene.yaml> <object>` evaluates a scene's CSG subtree into a static `.glb` mesh (defaulting to `<object>.glb` beside the scene, or `-out`), writing vertex colors as `COLOR_0` on the faces whose material sets `vertexColors: true`, and replaces the CSG subtree in the scene file with a `model:` reference.
- `bake lightmaps <scene.yaml>` runs `pkg/render3d/lightbake` over all static objects (`lightmap.static: true`) and static lights (`bake: static`), unwrapping missing UV2 channels into a glTF-style `.uv2.bin` buffer, path-tracing direct and indirect lighting, emissives, sky, ambient occlusion, and optional L1 SH directional maps (`-directional`), writing RGBM PNG (`-format rgbm`) or Radiance `.hdr` (`-format hdr`) atlases, a `LightProbeGrid` (`*.probes.yaml`, unless `-no-probes`), and a versioned `<scene>.lightmaps.yaml` sidecar beside the scene (or at `-out`). Output is deterministic for a fixed `-seed`, and `game check` reports a stale sidecar whenever the scene's `sceneHash` no longer matches.

### export

```sh
go tool game export glb scenes/spin.scene.yaml -o spin.glb
go tool game export glb scenes/spin.scene.yaml --cutscene cutscenes/spin.cutscene.yaml --fps 30 -o spin.glb
```

Exports a built 3D scene (and optional `kind: timeline` cutscene) to a deterministic binary glTF 2.0 (`.glb`) file:

- `export glb <scene.yaml> -o <out.glb>` resolves and builds `<scene.yaml>` and writes it through `scenemodel.ExportGLB` with cameras, so the asset carries the visible node hierarchy, meshes, PBR materials with embedded textures, skins, morph targets and cameras.
- Passing `--cutscene <file.cutscene.yaml>` (with `--fps` in `1..240`, default `30`) samples the timeline cutscene via `cutscene.SampleGLTFAnimation` into `LINEAR` per-node TRS and morph `weights` channels (plus a `cutscene_camera` node with `translation`/`rotation` channels when camera clips are present).
- Each item the export leaves out (`ExportReport.Skipped`), such as a `material.*` track or a light, is printed to stderr as `export glb: skipped <kind> <target>: <detail>`; the command still exits 0, because the partial asset is valid. Refuses `--fps` outside `1..240`, non-timeline cutscenes, and cutscenes whose `scene:` does not match `<scene.yaml>`.

### merge

```sh
go tool game merge -setup
go tool game merge -check
go tool game merge %O %A %B %P
go tool game merge -driver index %O %A %B %P
go tool game merge -driver yaml %O %A %B %P
go tool game merge -out merged.scene.yaml base.scene.yaml ours.scene.yaml theirs.scene.yaml scenes/level1.scene.yaml
```

Three-way Git merge drivers for NSGo's canonical YAML files:

- **`nsgo-scene` (`-driver scene`, or auto-detected for `*.scene.yaml` / `*.scene.yml`)**: merges scene files object by object instead of line by line, matching layers by `name`, objects by `id` anywhere in the scene tree (including across reparenting and layer moves), tilemaps and overrides by key, and connections by `(from, event, to, handler)`, writing canonical `sceneformat.Encode` YAML on a clean merge.
- **`nsgo-index` (`-driver index`, or auto-detected for `game.index.yaml`)**: unions the two sides of `game.index.yaml` by `path`, picks the entry matching each file in the merged project tree (by top-level YAML `uid` or normalized SHA-256) whenever both sides changed the same path or moved a `uid` to different paths, treats unparsable inputs tolerantly, and always writes a valid sorted index with exit 0 so index merges never block Git; `game index` afterwards is a no-op or finishes any remaining updates.
- **`nsgo-yaml` (`-driver yaml`, or auto-detected for registered keyed YAML paths)**: generic keyed field-by-field merge for `game.yaml`, prefabs (`*.prefab.yaml`), screens (`*.screen.yaml`), state machines (`*.states.yaml`), cutscenes (`*.cutscene.yaml`), materials and shared resources (`*.material.yaml`, etc.), tilesets (`*.tileset.yaml`), data tables (`*.table.yaml`, `data/**/*.yaml`), and localization string tables (`*.strings.yaml`, `locales/**/*.yaml`, `strings/**/*.yaml`). Each format package registers how its lists identify elements (row `id`, node `id`, state `name`, track/clip `id`, tile `id`, component `type`, string key, and so on) and validates and encodes clean merges canonically.

When Git invokes a driver with `<base> <ours> <theirs> [path]`, a clean merge overwrites `<ours>` (or `-out`) with canonical YAML and exits with 0. An empty `<base>` file (a Git add/add merge) merges `<ours>` and `<theirs>` against an empty ancestor. When `nsgo-scene` or `nsgo-yaml` encounters a real conflict (both sides changing the same field differently, delete/modify, add/add with different values, reparenting conflicts or cycles, or a post-merge validation failure), it writes a versioned, deterministic [merge conflict report](formats.md#scene-merge-conflict-report) (`version: 1` YAML naming each conflicting scope, target/object, field, and `base`/`ours`/`theirs` values) to `<ours>` (or `-conflict-out` / `-out`) and exits with 1 so Git marks the path unmerged.

`-setup [dir]` registers `merge.nsgo-scene`, `merge.nsgo-index`, and `merge.nsgo-yaml` plus `diff.nsgo-scene.command` (the object-level diff driver) in the repository's local Git config and ensures `.gitattributes` sets `* text=auto eol=lf` for text files, marks binary media extensions as `binary`, carries a commented Git LFS block for large media and lockable source art, routes scene files, `game.index.yaml`, and keyed YAML files to their matching merge drivers, and routes scene, prefab, and data table files to `diff=nsgo-scene`. Because Git never shares `.git/config` and silently falls back to line-by-line text merging when a driver named in `.gitattributes` is unconfigured, each clone runs `go tool game merge -setup` once. New projects created with `game new` include `.gitattributes` and configure the drivers automatically whenever the new directory lies inside an existing Git repository (including a parent directory); otherwise `game new` prints the setup command to run after `git init`.

`-check [dir]` verifies that every NSGo merge driver (`nsgo-scene`, `nsgo-index`, `nsgo-yaml`) named in `.gitattributes` (or Git's effective attributes) has its `merge.<name>.driver` configured in Git, and that `diff.nsgo-scene.command` is configured whenever attributes route files to `diff=nsgo-scene`, exiting with 1 and printing the setup command if any is missing (or if `dir` is not inside a Git repository) and exiting with 0 otherwise. The scene editor runs the same check whenever a project inside a Git repository opens and offers one-click setup from a banner below the toolbar.

### schema

```sh
go tool game schema
go tool game schema -out schemas/scene.json
go tool game schema -out schemas/scene.json path/to/project
```

Writes the project's draft-07 scene JSON Schema to standard output or to `-out`, with deterministic sorted component names and property order (see [Schemas for YAML files](schemas.md#project-scene-schemas)). Because the `game` CLI cannot inspect a project's Go types directly, when the project has its own editor command (either a `main` package in `cmd/editor` importing `pkg/editor/editorcmd`, or a `main` built with `-tags gameeditor` as `game generate editor` writes), `game schema` runs that command with `-schema`, which prints the schema for `editorcmd.Options.Components` (including plugins and built-in physics and skeletal components) and exits without opening a window. A project without its own editor command gets the built-in scene schema, which types the built-in physics, skeletal and 2D navigation region components while keeping custom components free-form.

### net

```sh
go tool game net decode session.capture.jsonl
go tool game net decode --schema ./proto --format json --resolve-deltas session.capture.jsonl
echo "230100000001" | go tool game net decode -
go tool game net stats session.capture.jsonl
```

Inspects `pkg/online/netplay` packet capture logs (`*.capture.jsonl`) written by `netplay.NewCaptureTransport`, or standalone hex/base64 wire frames on standard input, driven by the `pkg/online/netplay/wire` schemas ([netplay](netplay.md#packet-capture-and-inspection), [netplay/wire](netplay-wire.md)).

- `decode` prints each frame layer by layer as YAML (default) or JSON (`-format json`): transport header (`channel`, `seq`), optional relay frame and control body, and the inner replication, lockstep/rollback, membership, handshake, or custom game message selected by the wire discriminators. Pass `-schema <dir-or-file>` to decode game-defined `*.wire.yaml` messages (including `EntityState.Props`), and `-resolve-deltas` to track per-peer replication baselines so `SnapshotDelta` frames also display the full resulting entity state. Pass `-` to read a JSONL capture or a single hex or base64 frame from standard input.
- `stats` reads a JSONL capture (file or `-`) and prints total packets, bytes, duration, mean `SnapshotDelta` size, and breakdowns per message type and per peer in aligned text (default), YAML, or JSON (`-format text|yaml|json`).

### wire

```sh
go tool game wire -in ./netmsg -out ./netmsg
go tool game wire -lang ts -in ./netmsg -out ./netmsg/ts
go tool game wire -in ./netmsg -out ./netmsg -check
```

Generates deterministic, zero-allocation Go codecs, or with `-lang ts` dependency-free TypeScript codecs, from `*.wire.yaml` schemas ([netplay/wire](netplay-wire.md)): every schema in the `-in` directory, or the schema files named as arguments, together with the schemas they import. `-out` is a directory, or one `.go` or `.ts` file for a single schema, and defaults to the input directory; `-pkg` overrides the Go package name. `-check` writes nothing and fails when a generated file is missing or differs from what its schema produces, which is how CI keeps the committed codecs of `pkg/online/netplay/wire` current.

### l10n

```sh
go tool game l10n export -format csv -out build/strings.csv
go tool game l10n export -format po  -locale ja -out build/ja.po
go tool game l10n export -format pot -out build/messages.pot
go tool game l10n import build/ja.po
go tool game l10n keys
go tool game l10n keys -check -format json
```

Exchanges a project's YAML string tables with translators and checks key coverage ([l10n](l10n.md#csv-and-gettext-popot-exchange)):

- `export` writes deterministic CSV (`-format csv`), per-locale GNU gettext PO (`-format po -locale <tag>`), or a `.pot` template (`-format pot`, combining string tables with keys extracted from Go code, scenes, screens, cutscenes, and data tables) to `-out` (or standard output when `-out` is omitted or `-`).
- `import` reads a `.csv` or `.po` file (auto-detected from extension or `-format`), refuses unknown locales and any placeholder or `select` branch mismatch against `-source` (default `en`), and merges translations into the project's canonical YAML string tables without touching files whose bytes did not change (`-dry-run` validates and reports changed files without writing).
- `keys` scans Go source (`Localizer.T`/`Plural`/`Format` and `Catalog.T`/`Plural`/`Format`), scenes, screens, cutscenes, and data tables (`table:"...,textkey"`) and prints used, missing, and unused keys as text or JSON (`-format json`); `-check` exits 1 when any used key is missing from string tables. `go tool game check` runs the same Go and scene key check automatically whenever a project contains YAML string tables.

### admin

```sh
printf '%s\n' "$PASSWORD" | go tool game admin operator add -role owner -totp ada
go tool game admin -file ops/operators.yaml operator totp ada
```

Edits the operators file of a service's [admin listener](admin.md), `operators.yaml` by default (`-file`): `operator add` adds an operator with a role (`-role`), a password read from the first line of standard input (or none with `-no-password`, for a token-only operator such as a CI job) and, with `-totp`, a TOTP secret; `operator passwd` replaces an operator's password; `operator totp` enrolls an operator for TOTP sign-in, or with `-off` stops requiring it; `operator revoke-tokens` refuses every bearer token issued for an operator until now, by setting its `tokensNotBefore`. A TOTP secret goes to the `.totp.yaml` file beside the operators file, readable by its owner alone, and is printed with the `otpauth://` URI to enroll an authenticator app with. The operators file only ever holds argon2id hashes.

### mod

```sh
go tool game mod sdk -out ./caverun-mod-kit examples/caverun
go tool game mod new -kit ./caverun-mod-kit ./my-mod
go tool game mod check -kit ./caverun-mod-kit ./my-mod
go tool game mod test -kit ./caverun-mod-kit ./my-mod
go tool game mod run examples/caverun ./my-mod
go tool game mod pack -kit ./caverun-mod-kit -out my-mod-0.1.0.zip ./my-mod
```

Supports the end-to-end [mod authoring workflow](modding-for-players.md) for games using [`pkg/modding`](modding.md):

- `sdk -out <dir> [project-dir]` exports a game's self-contained, deterministic mod kit (`modkit.yaml`, game-tailored `game.d.ts`, host module `*.d.ts`, `mod.schema.json`, `sample-mod/`, and `README.md`), invoking the project's `cmd/modsdk` or `modding.HandleSDKEnv` hook (or reading `-surface <modkit.yaml>`).
- `new [-kit <dir>] [-id] [-name] [-author] [-content-only] <mod-dir>` scaffolds a new version 2 mod directory (`mod.yaml`, `mod.tsx`, `mod.test.yaml`, `README.md`, plus type declarations and schema copied from the kit).
- `check [-kit <dir>] [-mods-dir <dir>] [-platform <name>] [mod-dir]` validates `mod.yaml`, path confinement, capabilities against the kit, dependency/conflict constraints, TSX/TypeScript compilation via NSGo's `tsx/bundler`, and static capability/import usage.
- `test [-kit <dir>] [test-file | mod-dir]` runs `*.test.yaml` suites headlessly against a recording fake bridge built from `modkit.yaml` via `pkg/modding/modtest`.
- `run [-watch=true] [-no-check] <game> <mod-dir>` starts a compiled game binary or Go game project directory with `NSGO_MOD_DEV_DIR` (and `NSGO_MOD_DEV_WATCH=1` when `-watch` is true) so the mod loads and hot-reloads from disk on save.
- `pack [-kit <dir>] [-out <file.zip>] [mod-dir]` validates the mod and writes a deterministic `.zip` archive with `mod.yaml` at the root, sorted paths, zeroed timestamps, and strict symlink rejection.

### remoteconfig

```sh
go tool game remoteconfig keygen -out ops/remoteconfig.pem
go tool game remoteconfig check -schedule schedule.yaml remoteconfig.yaml
go tool game remoteconfig sign -key ops/remoteconfig.pem -serial 4 -out dist/remoteconfig.yaml remoteconfig.yaml
go tool game remoteconfig diff prev/remoteconfig.yaml remoteconfig.yaml
```

Validates, signs, diffs and generates Ed25519 keys for `remoteconfig.yaml` files ([liveops](liveops.md#signed-remote-config-and-ab-experiments)): `keygen` writes a PKCS #8 Ed25519 private key PEM file (`0600`) and prints its `key_id` and base64 `public_key` for client pinning; `check` validates the YAML schema, key types, semver ranges and experiment weights, optionally cross-checking experiment `event:` windows against `-schedule` and verifying the Ed25519 signature against `-key` (`-verify`); `sign` signs the canonical unsigned YAML bytes (optionally updating `-serial`) and writes to `-out`, `-in-place`, or stdout; `diff` prints a deterministic semantic summary of changes between two revisions, ignoring signature-only differences.

### steam

```sh
go tool game steam actions -appid 480
go tool game steam actions -appid 480 -check
```

Writes the Steam Input in-game actions file, `game_actions_<appid>.vdf`, from `game.yaml`'s input map ([steamworks](steamworks.md#steam-input)), into the project directory or `-out`; `-check` fails when the file is missing or no longer matches `game.yaml`, without writing it. The same `game.yaml` always gives the same bytes.

### completion

```sh
mkdir -p ~/.zfunc
go tool game completion zsh > ~/.zfunc/_game
```

Writes a completion script for `zsh`, `bash` or `fish` to standard output. It completes the subcommands with their summaries, each subcommand's flags with their descriptions, the values `-format` and `release`'s `-channel` take, the kinds `generate` writes (offered for its name too, since a command's arguments complete alike at every position), the effects `pixelfx` renders, and file paths for `-in`, `-out` and the files and directories the other commands take. The script is generated from the commands' definitions, so after upgrading the game layer, write it again to complete the subcommands and flags the upgrade added.

The script completes both `game` and `nsgo game` (for NSGo v0.4.0 or later; see [Install](#install)): after `nsgo` it offers `game` and `nsgo`'s own commands, and after `nsgo game` whatever it offers after `game`. `go tool game` is not completed, since there the shell completes `go`. `nsgo` has no completion of its own, so the zsh and bash scripts register one for `nsgo` only while it has none: a completion of `nsgo` registered before the script, found by compinit earlier on `$fpath`, or that bash-completion can load, keeps completing `nsgo`, and a `_nsgo` later on `$fpath` still completes `nsgo`'s commands while `nsgo game` completes the game layer's. The fish script adds completions for `nsgo` that hold only after `nsgo game`, beside any of `nsgo`'s own. Save the script to a file once rather than generating it each time a shell starts, since generating it runs the command.

zsh, with the script saved as `_game` in a directory on `$fpath`, which compinit registers for both commands, in `~/.zshrc`:

```zsh
fpath=(~/.zfunc $fpath)
autoload -Uz compinit && compinit
```

After replacing a script written before it completed `nsgo game`, delete `~/.zcompdump` so compinit reads the new registration.

bash, in bash-completion's directory, which loads a completion the first time its command is completed, so the script is saved under both names; without bash-completion, source the file from `~/.bashrc`:

```sh
mkdir -p ~/.local/share/bash-completion/completions
go tool game completion bash > ~/.local/share/bash-completion/completions/game
ln -s game ~/.local/share/bash-completion/completions/nsgo
```

fish, in its completions directory, which loads a command's completions from the file named after it:

```sh
go tool game completion fish > ~/.config/fish/completions/game.fish
ln -s game.fish ~/.config/fish/completions/nsgo.fish
```

Leave out the `nsgo` link when `nsgo` has a completion of its own there. To type `game` alone, install the command with `go install github.com/nsgo-dev/nsgo-game/cmd/game@latest`, or define `game` as a shell function that runs `go tool game`, which keeps the version a module's `go.mod` pins inside the module: `game() { go tool game "$@"; }` in zsh and bash, and `function game; go tool game $argv; end` in fish.

## Render a 3D scene

`game render` draws a scene file with the deterministic software GPU and writes a PNG without opening a project or window.

```sh
go tool game render scenes/level.scene.yaml
go tool game render -size 1920x1080 -camera overview -shading unlit -out build/level.png scenes/level.scene.yaml
```

The scene must include an active 3D camera, or pass `-camera` with its object ID. `-size` defaults to `1280x720`, `-shading` to `lit` (it also accepts `unlit`, `depth`, `normal` or `id`), and `-msaa` accepts `1` or `4` samples.

`-timeline cutscenes/intro.cutscene.yaml` poses the scene with a `kind: timeline` cutscene before rendering. `-time` picks the position, in seconds (`1.5`) or as a fraction (`36/24`), and defaults to the start. `-fps 24 -frames 48` instead writes `frame-000001.png` through `frame-000048.png` and a `movie.yaml` into the `-out` directory, which must be given; frame `k` is posed at `k/fps` seconds, so it is byte-identical to a `-time k/fps` render. The frames follow the timeline's camera track, without a scene camera's optics, unless `-camera` names a camera object, and the scene and software renderer are built once for the whole sequence.

`-renderer pathtrace` renders the same camera with the experimental offline path tracer instead of the rasterizer (see [Path-traced camera renders](render3d.md#path-traced-camera-renders)): `-spp` sets the samples per pixel (default `64`), `-bounces` the indirect bounces (default `3`, `0` for direct light only, which still includes the environment's ambient and image-based light) and `-seed` the random seed (default `1`); the same seed always writes the same image. `-msaa` and `-shading` do not apply to it, and `-spp`, `-bounces` and `-seed` need it; setting one where it does not apply exits with 2. `-renderer raster` is the default. The path tracer draws a scene camera's depth of field and [panorama](scenemodel.md#path-traced-camera-optics), and with `-timeline` its motion blur, whose frames last `1/fps` seconds by `-fps`, which a path-traced still accepts without `-frames`, else the scene's `render.fps`, else 24.

```sh
go tool game render -renderer pathtrace -spp 16 -seed 3 -out build/level-pt.png scenes/level.scene.yaml
```
