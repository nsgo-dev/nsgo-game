---
title: Command Reference
description: Every `game` subcommand with its usage line and flags.
group: Tools & Workflow
order: 111
---

<!-- Code generated from the game command's definitions by `go tool nsgo test ./internal/gamecli -- -run TestReference -update` from the repository root. DO NOT EDIT. -->

Every subcommand of `go tool game` (or `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest` outside a project), with its usage line and flags, generated from the commands' definitions so it always matches `game help`. [Command Line](cli.md) shows how to add the command as a tool, what each subcommand is for and how to set up shell completion.

## game pack

Pack a folder of PNG images into sprite atlas pages and TexturePacker JSON for sprite.LoadAtlas.

```sh
go tool game pack [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-extrude int` |  | edge pixels extruded around each frame |
| `-in string` |  | input directory of PNG images (required) |
| `-max-height int` | `2048` | maximum atlas page height in pixels |
| `-max-width int` | `2048` | maximum atlas page width in pixels |
| `-name string` | `atlas` | base file name for atlas pages |
| `-out string` | `.` | output directory for packed atlas PNG and JSON files |
| `-padding int` | `1` | transparent pixels between adjacent frames |
| `-scale int` | `1` | atlas scale written to meta.scale |
| `-trim` | `true` | trim transparent borders around input images |

## game dlc

Build, diff, and verify signed downloadable-content packs.

```sh
go tool game dlc [flags] build|diff|verify [flags] file
```

| Flag | Default | Description |
| --- | --- | --- |
| `-base-version string` |  | base pack version recorded in delta metadata (inferred from base filename when empty) |
| `-key string` |  | Ed25519 public key for verify, as hex or base64 |
| `-out string` | `dist/packs` | directory for the ZIP, delta, manifest, and catalog |
| `-root string` | `resources` | directory of built assets to include |
| `-serial uint` |  | catalog serial number (auto-increments when 0) |
| `-url string` |  | base URL written into manifest and catalog entries |

## game sprite

Turn a directory of PNG frames or a GIF into a keyed, looped and anchored sprite atlas with an animation clip.

```sh
go tool game sprite [flags] frames
```

| Flag | Default | Description |
| --- | --- | --- |
| `-anchor string` | `bottom-center` | where each frame's subject sits in the shared cell: bottom-center or center |
| `-despill float` |  | strength from 0 to 1 of removing the key colour's tint from edge pixels |
| `-fps float` | `12` | clip frame rate |
| `-height int` |  | nearest-neighbor output height, with -width (0 keeps the source size) |
| `-in string` |  | directory of PNG frames, read in name order, or an animated GIF (required) |
| `-key string` |  | chroma key colour as #rrggbb; empty keeps the frames' own alpha |
| `-loop` | `true` | make the clip loop |
| `-max-frames int` |  | most frames -seam keeps (0 for no limit) |
| `-min-frames int` | `2` | fewest frames -seam keeps |
| `-name string` | `animation` | base name of the atlas, its frames (\<name>\_000, ...) and the clip |
| `-out string` | `.` | output directory for the atlas PNG and JSON and the animation clip |
| `-padding int` | `1` | transparent pixels between atlas frames |
| `-seam` |  | keep only the run of frames whose end best matches its start, dropping a duplicate end frame |
| `-softness int` | `16` | width of the alpha ramp above -tolerance |
| `-tolerance int` | `32` | RGB distance from -key at or below which a pixel becomes transparent |
| `-width int` |  | nearest-neighbor output width, with -height (0 keeps the source size) |

## game audio

Normalize, resample and convert a WAV or Ogg Vorbis file to WAV, AAC or MP3.

```sh
go tool game audio [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-bitrate int` | `128` | target bitrate in kbps for aac and mp3 output |
| `-channels int` |  | target channel count: 1 (mono), 2 (stereo), or 0 (keep input) |
| `-format string` | `wav` | output format: wav, aac, or mp3 |
| `-in string` |  | input WAV or Ogg Vorbis file path (required) |
| `-out string` |  | output audio file path (required) |
| `-peak-db float` |  | normalize peak amplitude to this level in dBFS (e.g. -1) |
| `-rate int` |  | target sample rate in Hz (0 keeps input rate) |
| `-rms-db float` |  | normalize RMS loudness to this level in dBFS with soft-clip protection (e.g. -14) |

## game manifest

Generate a typed Go asset manifest from a directory of assets, so a missing asset fails the build.

```sh
go tool game manifest [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | verify that -out is up to date without modifying it |
| `-embed` |  | emit //go:embed directives instead of URI references |
| `-embed-dir string` |  | optional directory prefix prepended to //go:embed patterns |
| `-in string` | `assets` | input assets directory |
| `-out string` |  | output Go file path (writes to stdout when empty) |
| `-pkg string` | `assets` | Go package name for the generated file |
| `-prefix string` | `asset:` | URI prefix prepended to each asset path |
| `-resources` |  | scan resources/ (unless -in is set) and emit "asset:" URI references for app resources instead of //go:embed |

## game tex

Encode a PNG or JPEG texture into KTX2 as BC1, BC3, BC7, ETC2, ETC2 RGBA, ASTC 4x4, UASTC or RGBA8 with optional mipmaps, or check seams, rescale to a power of two and derive normal and roughness maps and a material draft.

```sh
go tool game tex [flags] [input.png|input.jpg]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-format string` | `rgba8` | output format: bc1, bc3, bc7, etc2, etc2-rgba, astc4x4, uastc, or rgba8 |
| `-in string` |  | input PNG/JPEG file path (alternative to the positional argument) |
| `-material` |  | write a .material.yaml draft naming the texture and its normal and roughness maps |
| `-mipmaps` |  | generate full mipmap chain down to 1x1 |
| `-normal` |  | derive a tangent-space normal PNG from the input |
| `-o string` |  | shorthand for -out |
| `-out string` |  | output path of the one PNG or .ktx2 this run writes (defaults to a name beside the input) |
| `-pot` |  | rescale each axis up to the next power of two and write a PNG output |
| `-roughness` |  | derive a roughness PNG from the input |
| `-seamless-check` |  | check wrap seams and fail when the edge ratio exceeds 1.3 |
| `-seamless-fix` |  | repair wrap seams and write a PNG output |
| `-sprite` |  | treat the input as a sprite that does not repeat: clamp edge sampling and use the screen-down green channel for normals |
| `-srgb` |  | encode as sRGB with linear-light mipmap filtering |

## game editor

Open the scene editor, or inspect and control a running editor over its local socket (status, tools, call, resources, read).

```sh
go tool game editor [flags] [project-dir | game.yaml | scene.yaml] [clip.animation.yaml [object-id]] | status | tools [filter] | call <tool> [args-json] | resources | read <uri>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-file string` |  | for call: read JSON object arguments from this file, or - for stdin |
| `-json` |  | for status, tools, call, resources and read: write JSON output to stdout |
| `-library string` |  | show the library panel, which installs packs into the open project, for this library index: an https URL such as https://raw.githubusercontent.com/nsgo-dev/nsgo-game/main/library/index.yaml, an index file, or a directory holding index.yaml |
| `-project string` | `.` | for status, tools, call, resources and read: the project directory, a directory inside it, or its game.yaml |
| `-timeout duration` | `30s` | for status, tools, call, resources and read: timeout for connecting to and calling the running editor (0 disables) |

## game launcher

Open the NSGo Game Launcher desktop hub for projects, engines, Kiln modeling, examples, templates, offline docs, and game library.

```sh
go tool game launcher [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-config string` |  | path to launcher.yaml configuration file (defaults to the OS user config directory) |
| `-docs string` |  | optional docs directory containing en/ and zh/ Markdown pages for live offline reading |
| `-plugins-dir string` |  | optional directory scanned for local launcher-plugin.yaml or plugin.yaml plugins |
| `-view string` |  | initial launcher view: home, engine, kiln, demos, templates, docs, library, profile, plugins, or settings |

## game mcp

Serve the editor's MCP tools on stdio, run \`mcp install\` to configure Claude Code and Codex for this project, print an agent setup prompt with \`mcp prompt\`, or run \`mcp selftest\` with a YAML evidence report.

```sh
go tool game mcp [flags] [install|prompt|selftest]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-host string` |  | with prompt: the agent the setup prompt is for, claude, codex or other (default other) |
| `-output string` | `release-check.yaml` | selftest evidence YAML path |
| `-project string` | `.` | the project: its directory, a directory inside it, or its game.yaml |

## game release

Build the game's release packages for macOS, Windows, Linux, web, iOS and Android, or game.yaml's export presets, in one run of nsgo build, with a credits file of its assets' licenses.

```sh
go tool game release [flags] [dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-build-number number` |  | the build number, CFBundleVersion and Android versionCode (default: nsgo.yaml's build\_number) |
| `-channel channel` |  | the channel the packages are handed out through: direct, store, steam or none (default: nsgo.yaml's updates.channel) |
| `-dry-run` |  | print the nsgo build command instead of running it, and run the plugin build hooks as a dry run |
| `-jobs int` |  | how many targets build at once (default: nsgo's) |
| `-keep pattern` |  | glob pattern (supporting \*\* and path.Match wildcards) of unreferenced asset paths to keep when -prune-unused is set; repeat or comma-separate for multiple |
| `-key-alias alias` |  | the alias of the Android keystore key (default: nsgo.yaml's sign.key\_alias, else its only key) |
| `-keystore keystore` |  | the Android keystore, PKCS#12 or JKS; NSGO\_KEYSTORE\_PASSWORD and NSGO\_KEY\_PASSWORD give its passwords (default: nsgo.yaml's sign.keystore) |
| `-output directory` |  | the output directory (default: game.yaml's export.output, else nsgo.yaml's build.output) |
| `-preset preset` |  | build only the named export preset from game.yaml |
| `-prune-unused` |  | exclude unreferenced assets (as game check -unused reports) from release manifests, delivery layouts, and packaged resources/ |
| `-release-notes file` |  | a Markdown file of the release's notes for the update prompts |
| `-sign identity` |  | the macOS and iOS codesign identity (default: nsgo.yaml's sign.identity) |
| `-strict` |  | fail with an error instead of warning when building an experimental target platform |
| `-target targets` |  | comma-separated nsgo build targets (default: game.yaml's export presets, else macos,windows,linux,web,ios,android, or macos,windows,linux for the steam channel) |
| `-version version` |  | the app version (default: nsgo.yaml's version) |

## game capture

Render and check the store screenshots and covers a YAML capture plan describes from its scenes and input recordings.

```sh
go tool game capture [flags] [project]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | check existing images against the plan without rendering |
| `-out directory` | `store/media` | media directory relative to the project |
| `-plan file` | `store/capture.yaml` | capture plan file relative to the project |
| `-shot shot` |  | capture or check only the named shot |

## game replay

Check the input recordings under the directories and play them headless through their replay tests, or bisect desyncs with -bisect.

```sh
go tool game replay [flags] [directory ...]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-bisect` |  | bisect desyncs: compare checkpoint hashes between two .replay.yaml files, or run replay tests with NSGO\_REPLAY\_BISECT=1 (and NSGO\_REPLAY\_BISECT\_RECORDING when a single recording file is given) |
| `-run regexp` | `Replay` | run the tests matching this regexp, as go test's -run: the tests that play the recordings |

## game playtest

Validate playtest.yaml, run headless bot playtests with replays, write a YAML report and fail on missed goals.

```sh
go tool game playtest [flags] [directory ...]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | validate playtest.yaml without running any tests |
| `-config file` | `playtest.yaml` | the playtest configuration file to validate and run |
| `-count int` |  | override runs.count in playtest.yaml when positive |
| `-out file` | `playtest.report.yaml` | write the YAML playtest report to this file |
| `-recordings directory` | `playtest-recordings` | write per-seed .replay.yaml recordings into this directory (empty skips writing files) |
| `-run regexp` | `Playtest` | run the tests matching this regexp, as go test's -run: the tests that call playtest.RunTest |
| `-seeds seeds` |  | override runs.seeds with a comma-separated list of uint64 seeds |

## game bench

Run the benchmarks headless and fail when one regresses past its stored baseline, or update the baseline.

```sh
go tool game bench [flags] [directory ...]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-against directory` |  | a checkout of another commit, usually the one this change is based on, in this directory: run its benchmarks interleaved with these on this machine and hold ns/op to their times instead of the stored ones, on any CPU |
| `-baseline file` | `benchmarks/baseline.yaml` | the baseline file to check against, or to write with -update |
| `-bench regexp` | `.` | run the benchmarks matching this regexp, as go test's -bench |
| `-benchtime duration` | `200ms` | run each benchmark for this duration, or Nx times, as go test's -benchtime |
| `-count times` | `3` | run the benchmarks this many times and compare each one's median |
| `-in file` |  | read benchmark results from this file of go test -bench output instead of running the benchmarks |
| `-strict` |  | fail when a measured benchmark has no baseline entry |
| `-update` |  | write the measured medians to the baseline instead of checking them |

## game loadtest

Validate loadtest.yaml or build and run a project's cmd/loadtest headless network load-test bots.

```sh
go tool game loadtest [flags] run|check [loadtest.yaml]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-clients int` |  | override clients in loadtest.yaml when positive |
| `-cmd string` | `./cmd/loadtest` | the Go package path of the project's load-test runner to build and run |
| `-dir directory` | `.` | the project directory containing go.mod and -cmd |
| `-duration duration` |  | override duration in loadtest.yaml when positive |
| `-metrics-url string` |  | override metricsURL in loadtest.yaml |
| `-out file` |  | write the YAML load-test report to this file (empty writes YAML to stdout) |
| `-ramp-up duration` |  | override rampUp in loadtest.yaml |
| `-target string` |  | override target in loadtest.yaml |
| `-udp-pubkey string` |  | override udpPublicKey in loadtest.yaml |

## game size

Measure a WebAssembly, mini-game, Android AAB or APK, or iOS IPA package and fail when it exceeds its size budget.

```sh
go tool game size [flags] [package]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-abi-budget-mb MiB` |  | override the per-ABI native library budget in MiB for Android packages (> 0) |
| `-baseline file` |  | optional path to a previous game size -json report file to show size deltas against |
| `-budget file` |  | path to the budget JSON file (for wasm defaults to benchmarks/web-budget.json; for mobile and minigame packages defaults to the platform's built-in budget) |
| `-budget-mb MiB` |  | override the size budget in MiB (> 0): raw bytes for wasm, main-package bytes for minigame, or total archive bytes for mobile packages |
| `-file archive` |  | path to the package archive (.aab, .apk, .ipa, .wasm, or mini-game directory); may also be passed as the positional argument |
| `-json` |  | output the report as JSON |
| `-kind kind` |  | package kind: aab, apk, ipa, minigame, or wasm (inferred from the file extension when omitted, defaults to wasm) |
| `-markdown` |  | output the report as a Markdown summary |
| `-wasm file` |  | optional path to an already built .wasm file; if empty in wasm mode, builds the budget's target with GOOS=js GOARCH=wasm |

## game render

Render a 3D scene file headlessly to a PNG.

```sh
go tool game render [flags] <scene.yaml>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-bounces int` | `3` | path tracer indirect bounces |
| `-camera string` |  | camera object ID |
| `-fps int` |  | frame rate of a -frames sequence, or of the motion blur of a path-traced still (default the scene's render.fps, or 24) |
| `-frames int` |  | number of timeline frames to write; frame k is posed at k/fps seconds |
| `-in string` |  | project directory from which the scene's paths start |
| `-msaa int` | `1` | software renderer sample count |
| `-out string` | `render.png` | PNG file to write, or the directory a -frames sequence is written into |
| `-renderer string` | `raster` | renderer: raster (software GPU) or pathtrace (experimental offline path tracer) |
| `-seed uint` | `1` | path tracer random seed |
| `-shading string` | `lit` | shading mode: lit, unlit, depth, normal or id |
| `-size string` | `1280x720` | output size in pixels as WxH (defaults to the scene's render.resolution, or 1280x720) |
| `-spp int` | `64` | path tracer samples per pixel |
| `-time string` |  | timeline position to render, in seconds or as a fraction such as 3/24 |
| `-timeline string` |  | timeline cutscene file that poses the scene |

## game new

Create a game project in a directory from a template, with its go.mod requiring the game layer and the game and nsgo tools.

```sh
go tool game new [flags] <dir>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-ci string` | `github` | continuous integration workflow to write: github (writes .github/workflows/ci.yml) or none |
| `-from string` |  | copy the game project in this directory, such as an example, an existing project or a template pack, instead of starting from -template; machine-local files are left out |
| `-json` |  | with -list, print the template manifests as a JSON array instead |
| `-lfs` |  | enable the Git LFS rules in the new project's .gitattributes, which templates carry commented out, so large media and source art are tracked by Git LFS, and make the generated CI workflow check out with LFS content |
| `-list` |  | list the templates, each with a line describing it, instead of creating a project |
| `-module string` |  | the module path in go.mod (default: the name in lower case with its words joined by -) |
| `-name string` |  | the game's display name in game.yaml and nsgo.yaml: letters, digits, spaces, - and \_ (default: the directory's name) |
| `-template string` | `starter` | the template to start from: starter, action3d, cards2d, coop2d, farm2d, fighting2d, fps3d, idle, league2d, match3, merge2d, metroidvania2d, tap2d, physics2d, platformer2d, puzzle2d, racing3d, rhythm, roguelike2d, rpg2d, rts2d, shell2d, shmup2d, survivors2d, towerdefense2d, versus2d, visualnovel; -list describes each |
| `-version string` |  | the version of github.com/nsgo-dev/nsgo-game to require, such as v0.4.0, a commit or latest (default: this command's own version, or main for a development build) |

## game project

Check a project's game.yaml, rewrite it in canonical form, write the fields it owns into nsgo.yaml, or print its export presets' build targets.

```sh
go tool game project [flags] check|fmt|sync|targets [dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | with fmt, fail unless game.yaml is in canonical form, and with sync, fail unless nsgo.yaml agrees with game.yaml, without rewriting either |

## game migrate

Upgrade project files (game.yaml, scenes, cutscenes, replays, screens, tilesets, sidecars and mod.yaml) to the format versions this engine writes.

```sh
go tool game migrate [flags] [dir | file]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | exit 1 if any file is behind its target version, without modifying anything |
| `-dry-run` |  | print the files that would be migrated without modifying them |
| `-in string` |  | project directory or file (alternative to the positional argument; defaults to the current directory) |
| `-to format=version` |  | upgrade a format only as far as format=version, such as scene=3, instead of to its current version; repeat it for more formats |

## game plugin

Scaffold or check a plugin module, or add, remove, list or sync Go plugins declared in game.yaml.

```sh
go tool game plugin [flags] new <name> | check [dir] | add <module>[@version] | add <name> | remove <name> | list | sync [-check]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | for sync, exit 1 when generated plugin files are stale without writing them |
| `-dir string` |  | for new, the directory to write the plugin into, which must be new or empty (default ./\<name>) |
| `-index string` |  | for add with a plugin name, read only this library's index, an https URL, an index file or a directory holding index.yaml, instead of the shared library and the ones game.yaml lists under libraries |
| `-kind string` | `both` | for new, what to scaffold: both, runtime, editor, mod (runtime and editor write one half of a Go plugin, mod a script mod) |
| `-module string` |  | for new, the plugin's Go module path (default example.com/\<name>) |
| `-project string` | `.` | project directory holding game.yaml and go.mod |

## game dev

Run the game with nsgo dev, reloading its assets in the running game when they are saved.

```sh
go tool game dev [flags] [dir] [nsgo dev flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-assets string` | `resources` | the directory, relative to the project directory, that the running game watches and its assets.Manager reads "asset:" URIs from, given to the game as hotreload.DevAssetsDir |
| `-automation` |  | enable NSGo automation so the editor and nsgo mcp can inspect and drive the running game |
| `-debug` |  | run the game under the Delve debugger (native target only) and print a ready VS Code or GoLand attach configuration when Delve listens |
| `-fps` |  | show NSGo's performance monitor in the running game; when paired with -movie and a numeric rate (such as -fps 60), sets -movie-fps |
| `-frames int` |  | stop -movie after this many frames (0 records until stopped), given to the game as gamedebug.MovieFramesEnv |
| `-movie string` |  | record deterministic fixed-rate PNG frames and movie.yaml into this directory, given to the game as gamedebug.MovieDirEnv |
| `-movie-fps int` | `60` | output frame rate in frames per second for -movie, given to the game as gamedebug.MovieFPSEnv |
| `-replay string` |  | replay YAML file to drive -movie, given to the game as gamedebug.MovieReplayEnv |
| `-scene string` |  | start the game at this scene path relative to the project root, given to the game as hotreload.DevScene |
| `-scripts string` | `scripts` | the directory, relative to the project directory, that the running game watches for .ts, .tsx, and .js gameplay script hot-reloads, given to the game as hotreload.DevScriptsDir when present |
| `-target string` |  | the nsgo dev target, nsgo.yaml's dev.target when empty; assets reload on native and tui |

## game check

Check the scenes, Tiled and LDtk maps and sprite atlases under a directory, and the files they refer to, or check recorded frames and replays for photosensitive flashes and stripe patterns.

```sh
go tool game check [flags] [dir] | flashes [flags] <recording>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-in string` |  | directory to check (alternative to the positional argument; defaults to the current directory) |
| `-keep pattern` |  | glob pattern (supporting \*\* and path.Match wildcards) of asset paths to exempt from -unused; repeat or comma-separate for multiple |
| `-unused` |  | also report unreferenced asset files (use -keep to exempt dynamically loaded paths) |

## game deps

List the assets and scenes a scene file depends on.

```sh
go tool game deps [flags] <scene>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-in string` |  | project directory (defaults to the nearest directory at or above the scene holding game.yaml, nsgo.yaml or go.mod) |
| `-json` |  | print dependencies as JSON |

## game diff

Summarize scene, prefab and data table changes object by object between two revisions, or between two files for git difftool.

```sh
go tool game diff [flags] [<rev>[..<rev>]] [paths]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | exit with 1 when there are changes |
| `-format string` | `text` | output format: text, markdown or yaml |
| `-in string` |  | project directory holding game.yaml, nsgo.yaml or go.mod (defaults to the nearest one at or above the working directory) |
| `-new string` |  | compare against this file, for git difftool or a Git diff driver, instead of revisions (requires -old) |
| `-old string` |  | compare this file, for git difftool or a Git diff driver, instead of revisions (requires -new) |
| `-patch` |  | with -old and -new, print the plain text diff after the summary |
| `-path string` |  | project path to name the file compared with -old and -new (default: the -new path) |

## game doctor

Check a project module, game.yaml and nsgo.yaml before building or releasing.

```sh
go tool game doctor [flags] [dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-json` |  | write findings as JSON |

## game assets

Pack atlases, encode textures, convert audio, bake fonts, pack models, filter data tables and generate the manifest from game.yaml, rebuilding only what changed.

```sh
go tool game assets [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | list the targets that are out of date without building them, and fail if there are any |
| `-force` |  | rebuild every target, even those the cache says are up to date |
| `-in string` | `game.yaml` | project file whose assets section declares the targets |
| `-jobs int` |  | how many independent asset targets build at once (0 uses runtime.GOMAXPROCS) |
| `-platform platform` |  | apply per-platform image.targets overrides for platform (defaults to -preset's platform when -preset is set) |
| `-preset preset` |  | apply the named export preset's platform and include/exclude asset filters from game.yaml |
| `-resources` |  | write asset outputs into resources/ and emit "asset:" URIs in the manifest instead of //go:embed |

## game datatable

Import a CSV or XLSX spreadsheet into a canonical version 1 YAML data table.

```sh
go tool game datatable [flags] import [flags] <input> <output.yaml>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-header-rows string` | `name` | comma-separated header row kinds in order (name is required; comment, type, and side are optional) |
| `-sheet string` |  | worksheet name to read from an .xlsx workbook (defaults to the first sheet) |

## game generate

Write a new component, system, scene or prefab into a game project: its Go code and a test, the scene file of a scene or prefab, and its registration; typed Go bindings for a \*.screen.yaml file; or the project's editor command, which checks the project's components and builds in its editor plugins.

```sh
go tool game generate [flags] component|system|scene|prefab <name> | screen <path> | editor
```

| Flag | Default | Description |
| --- | --- | --- |
| `-autoload` |  | for a scene, also add it to the scenes game.yaml autoloads |
| `-in string` | `.` | the game's project directory, which holds its game.yaml and the Go package the code is written into |
| `-main` |  | for a scene, also add it to the scenes game.yaml autoloads and make it the main scene |

## game mv

Move or rename a file, directory, text key (-text-key), or gameplay tag (-tag) and rewrite every reference to it, keeping the project index up to date.

```sh
go tool game mv [flags] <from> <to>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-dry-run` |  | print what would change without changing anything |
| `-in string` |  | project directory (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-tag` |  | rename a gameplay tag across the tag registry and YAML files instead of moving a file |
| `-text-key` |  | rename a localization text key across screen files, YAML string tables, and registered data tables instead of moving a file |

## game index

Give every scene and resource file a uid, point references at files moved without the tools, and write the project index.

```sh
go tool game index [flags] [dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | print what would change and fail when the index is out of date |
| `-dry-run` |  | print what would change without changing anything |
| `-in string` |  | project directory (alternative to the positional argument; defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-rebuild` |  | treat an unparsable game.index.yaml (such as one with Git conflict markers) as absent and rebuild it from the project tree |

## game library

Find asset, editor plugin and template packs and Go plugins in a library, install packs into a project, remove them, print a pack's digest or publish a pack or Go plugin to a local index, or make publisher keys, sign entries and revoke releases.

```sh
go tool game library [flags] list [words] | install <pack>... | remove <pack>... | digest <pack-dir> | publish <dir> | keygen -publisher <id> | sign -key <file> -cert <file> <pack>... | revoke -key <file> <publisher> <key-id-or-digest>...
```

| Flag | Default | Description |
| --- | --- | --- |
| `-authors string` |  | publish: comma-separated authors for the entry (overrides plugin.yaml authors) |
| `-cert string` |  | sign: the release key's certificate file |
| `-dir string` |  | install the pack into this directory of the project instead of the one it is installed in or its manifest names (one pack at a time) |
| `-homepage string` |  | publish: http or https homepage URL for the entry (overrides plugin.yaml repository) |
| `-icon string` |  | publish: https icon image URL for the entry |
| `-index string` |  | read only this library's index, an https URL, an index file or a directory holding index.yaml, instead of the shared library and the ones the project's game.yaml lists under libraries; publish, sign and revoke: the local index file or directory to change (publish defaults to library/index.yaml when present) |
| `-key string` |  | sign: the release key file; revoke: the root key file |
| `-kind string` |  | list only packs of this kind, without Go plugins: asset, plugin, template |
| `-out string` | `.` | keygen: the directory to write the key files to |
| `-pr` |  | publish: commit the index change on a branch, push it and open a pull request with gh |
| `-project string` | `.` | the project directory holding game.yaml, which install and remove change and list marks installed packs from |
| `-publisher string` |  | keygen: the publisher's ID, which the index lists under publishers and names the key files |
| `-root string` |  | keygen: certify a new release key with this existing root key file instead of making a new root |
| `-screenshots string` |  | publish: comma-separated https screenshot image URLs for the entry |
| `-source string` |  | publish (packs): the pack's source path or https URL in the index (defaults to the pack's path relative to the index directory) |
| `-tags string` |  | publish: comma-separated lower-case search tags for the entry |
| `-valid duration` | `17520h0m0s` | keygen: how long the release key may sign entries, from now |
| `-version string` |  | publish (plugins): the module version to list, such as 1.2.0 (defaults to a v\<semver> git tag at HEAD) |

## game credits

List every asset's author and license from its import settings sidecar as the credits file game release ships, failing when an asset has none.

```sh
go tool game credits [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-in string` | `game.yaml` | project file whose assets section names the assets |
| `-out file` |  | the credits file to write (default: print it) |

## game pixelfx

Render a pixelfx effect, or the effect acted out, to a PNG sprite sheet and Aseprite JSON for sprite.LoadAtlas.

```sh
go tool game pixelfx [flags] <category/name>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-act` |  | render the effect acted out: the stock character performing it, with its target |
| `-flip` |  | mirror the effect |
| `-fps int` |  | frames per second (default: the effect's own, or 60 acted out) |
| `-list` |  | list the effects and their options instead of rendering one |
| `-name string` |  | base file name and animation tag (default: the effect's name, such as torch) |
| `-out directory` | `.` | the directory to write \<name>.png and \<name>.json into |
| `-set name=value` |  | set one of the effect's options as name=value, such as seed=4 or palette=#102,#215,#fff; repeat it for more |

## game navmesh

Bake a scene's glTF level geometry into a navigation mesh per agent type of game.yaml's navigation section, written to the file the scene's navMesh names.

```sh
go tool game navmesh [flags] <scene.yaml>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-in string` |  | project directory, whose game.yaml holds the navigation settings and from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-out file` |  | navigation mesh file to write (defaults to the file the scene's navMesh names) |

## game partition

Partition a scene with a partition section into deterministic per-cell YAML fragments and a manifest under .game/partition.

```sh
go tool game partition [flags] <scene.yaml>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-in string` |  | project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-out directory` |  | output directory for generated partition manifest and cell fragments (defaults to .game/partition/\<scene>) |

## game placement

Run a procedural placement pipeline and write its generated group into a scene.

```sh
go tool game placement [flags] run <placement.yaml> <scene.yaml>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-cell-scale float` |  | multiply 2D placement coordinates when writing ObjectDoc positions (0 means 1) |
| `-dry-run` |  | run the placement and print counts without modifying the scene file |
| `-group string` |  | generated group object ID (defaults to placement\_\<stem>) |
| `-height int` |  | override placement area height in cells (0 infers from the scene) |
| `-in string` |  | project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-layer string` |  | target scene layer name for the generated group (defaults to the first world-space layer) |
| `-out file` |  | output scene file (defaults to updating \<scene.yaml> in place) |
| `-tile-layer string` |  | inline tilemap layer name painted when steps spawn tiles |
| `-width int` |  | override placement area width in cells (0 infers from the scene) |

## game bake

Bake a scene's CSG subtree into a .glb model or bake scene lightmaps and light probes.

```sh
go tool game bake [flags] <csg|lightmaps> <scene.yaml> [object]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-bounces int` | `2` | indirect light bounces (lightmaps) |
| `-denoise string` | `atrous` | post-bake denoise filter: atrous, bilateral, or none (lightmaps) |
| `-directional` |  | bake companion L1 SH directional lightmap atlases (lightmaps) |
| `-format string` | `rgbm` | lightmap atlas format: rgbm or hdr (lightmaps) |
| `-in string` |  | project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-no-probes` |  | skip baking a LightProbeGrid for dynamic objects (lightmaps) |
| `-out file` |  | output .glb file for csg or output .lightmaps.yaml sidecar \`file\` for lightmaps (defaults beside the scene) |
| `-padding int` | `2` | chart gutter padding in texels (lightmaps) |
| `-res int` | `512` | lightmap atlas resolution in texels (lightmaps) |
| `-samples int` | `64` | path-tracing samples per texel (lightmaps) |
| `-seed uint` | `1` | deterministic path-tracer RNG seed (lightmaps) |
| `-texels-per-unit float` | `8` | lightmap texels per world unit (lightmaps) |

## game export

Export a built 3D scene and optional timeline cutscene to a .glb file.

```sh
go tool game export [flags] <glb> <scene.yaml>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-cutscene file` |  | optional timeline cutscene YAML file to sample into glTF animation channels |
| `-fps int` | `30` | cutscene sampling rate in frames per second (1..240) |
| `-in string` |  | project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod) |
| `-o file` |  | output .glb file (required) |
| `-out file` |  | output .glb file (alias for -o) |

## game merge

Merge scene, project index, and keyed YAML files structurally for Git, or set up and check the Git merge drivers in a project.

```sh
go tool game merge [flags] <base> <ours> <theirs> [path] | -setup [dir] | -check [dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | verify that every NSGo merge driver and diff driver named in .gitattributes is configured in Git |
| `-conflict-out string` |  | file to write the YAML conflict report to instead of overwriting the output file on conflict |
| `-driver string` | `auto` | merge driver mode: auto (pick from \[path\]), scene (nsgo-scene), index (nsgo-index), or yaml (nsgo-yaml) |
| `-out string` |  | file to write the merged YAML or conflict report to (default: overwrite \<ours> in place, as Git expects) |
| `-setup` |  | register the nsgo-scene, nsgo-index, and nsgo-yaml merge drivers plus the nsgo-scene diff driver in local Git config and ensure .gitattributes has LF, binary media, merge, and diff rules |

## game schema

Write the project's scene JSON Schema, including its registered components and plugins, or the built-in scene schema when the project has no editor command of its own.

```sh
go tool game schema [flags] [project-dir | game.yaml]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-out file` |  | write the JSON Schema to file instead of stdout |

## game net

Decode packet captures layer by layer using wire schemas, or print traffic statistics per message type and peer.

```sh
go tool game net [flags] decode [flags] <capture.jsonl | -> | stats [flags] <capture.jsonl | ->
```

| Flag | Default | Description |
| --- | --- | --- |
| `-format string` |  | output format (decode: yaml or json, default yaml; stats: text, yaml, or json, default text) |
| `-resolve-deltas` |  | track per-peer replication baselines so SnapshotDelta frames also print full resulting entity states (decode only) |
| `-schema string` |  | directory or \*.wire.yaml file of game-defined wire schemas (for example, custom EntityState.Props) |

## game wire

Generate Go and TypeScript codecs from \*.wire.yaml schemas, or check that the committed ones are current.

```sh
go tool game wire [flags] [schema.wire.yaml ...]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | verify that generated files in -out are up to date without writing |
| `-in file` | `.` | input \*.wire.yaml file or directory containing \*.wire.yaml files |
| `-lang language` | `go` | target language for code generation: go or ts |
| `-out directory` |  | output directory (or .go/.ts file for a single input); defaults to the input directory |
| `-pkg name` |  | override the Go package name (defaults to each schema's package field) |
| `-self` |  | omit the pkg/online/netplay/wire runtime import (used when generating Go inside pkg/online/netplay/wire) |

## game l10n

Export or import CSV and gettext PO/POT localization files, or report used, missing and unused message keys.

```sh
go tool game l10n [flags] export|import|keys [flags] [file|dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | with keys, exit with an error if any used localization key is missing from tables |
| `-dir directory` |  | localization string tables directory relative to -in (auto-discovered when omitted) |
| `-dry-run` |  | with import, validate and report changed locale files without writing |
| `-format format` |  | exchange or report format (export: csv, po, or pot; import: csv or po, auto-detected from extension; keys: text or json) |
| `-in directory` | `.` | project directory containing localization string tables and source files |
| `-locale locale` |  | target BCP-47 locale tag (required for export -format po; optional override for PO import) |
| `-out file` |  | output file for export (stdout when empty or -) |
| `-source locale` | `en` | source BCP-47 locale for PO msgid text, CSV column order, and import placeholder validation |

## game roomstate

Generate Go room state types and delta codecs from \*.roomstate.yaml schemas, or check that the committed ones are current.

```sh
go tool game roomstate [flags] [schema.roomstate.yaml ...]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-check` |  | verify that generated files in -out are up to date without writing |
| `-in file` | `.` | input \*.roomstate.yaml file or directory containing \*.roomstate.yaml files |
| `-out directory` |  | output directory (or .go file for a single input); defaults to the input directory |
| `-pkg name` |  | override the Go package name (defaults to each schema's package field) |
| `-self` |  | omit the pkg/online/netplay/roomstate runtime import (used when generating Go inside pkg/online/netplay/roomstate) |

## game admin

Add an operator to an operators file, set its password, enroll it for TOTP sign-in, or revoke its bearer tokens.

```sh
go tool game admin [flags] operator add|passwd|totp|revoke-tokens [flags] <id>
```

| Flag | Default | Description |
| --- | --- | --- |
| `-file file` | `operators.yaml` | the operators file to edit; its TOTP secrets are in the file of the same name ending in .totp.yaml |

## game mod

Export a game's mod kit, scaffold, check, test, pack, or hot-reload a script mod.

```sh
go tool game mod [flags] sdk|new|check|test|pack|run [flags] [arguments]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-author string` | `Mod Author` | author name written into mod.yaml for new |
| `-content-only` |  | scaffold a version 2 content-only mod without an entry script (for new) |
| `-id string` |  | mod ID for new, such as com.example.my-mod |
| `-kit directory` |  | mod kit directory or modkit.yaml file (for new, check, and test) |
| `-mods-dir string` |  | directory of sibling mods to check dependencies, conflicts, and content overrides against (for check) |
| `-name string` |  | human-readable mod name for new |
| `-no-check` |  | skip running mod check before launching the game (for run) |
| `-out string` |  | output directory for sdk, or output .zip file for pack |
| `-platform string` |  | target platform to check against manifest platforms (for check) |
| `-sign file` |  | Ed25519 private key file to sign the packed .zip archive (for pack) |
| `-surface file` |  | explicit modkit.yaml file to build the SDK from (for sdk) |
| `-watch` | `true` | hot-reload the mod from disk on file changes while the game runs (for run) |

## game remoteconfig

Validate, sign, diff and generate Ed25519 keys for remoteconfig.yaml files.

```sh
go tool game remoteconfig [flags] check|sign|diff|keygen [flags] [file...]
```

No flags.

## game steam

Write the Steam Input in-game actions file, game\_actions\_\<appid>.vdf, from game.yaml's input map, or check that the written one is current.

```sh
go tool game steam [flags] actions [dir]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-appid ID` |  | the game's Steam app ID, which names the file game\_actions\_\<ID>.vdf (required) |
| `-check` |  | fail unless the file matches game.yaml, without writing it |
| `-out file` |  | the file to write; defaults to game\_actions\_\<appid>.vdf in the project directory |

## game version

Show the game and Go versions.

```sh
go tool game version [flags]
```

| Flag | Default | Description |
| --- | --- | --- |
| `-json` |  | write machine-readable JSON |

## game completion

Write a shell completion script for zsh, bash or fish.

```sh
go tool game completion [flags] zsh|bash|fish
```

No flags.

## game help

Show the commands, or one command's flags.

```sh
go tool game help [command]
```

No flags.
