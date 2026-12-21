# CLI Commands and Text File Formats

## `go tool game` CLI

Outside a module (such as scaffolding a new project), run `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest <command>`. Inside a module whose `go.mod` declares the `game` tool, run `go tool game <command>` to execute that module's pinned version:

```sh
go get -tool github.com/nsgo-dev/nsgo-game/cmd/game@latest
```

### Project and development workflow

| Command | Usage | Purpose |
| --- | --- | --- |
| `game new` | `game new [-list -name -module -template -from -version -ci] <dir>` | Scaffold a game project (`go.mod`, `game.yaml`, `nsgo.yaml`, `.github/workflows/ci.yml`, code and tests) from a template, `starter` by default (`-ci=none` omits the workflow); `-list` lists the templates |
| `game project` | `game project [-check] check\|fmt\|sync\|targets [dir]` | Check `game.yaml` and its autoloads, rewrite it in canonical form (`fmt`), write the fields it owns into `nsgo.yaml` (`sync`), or print the export presets' build targets; `-check` makes `fmt` and `sync` fail instead of rewriting |
| `game migrate` | `game migrate [-in -check -dry-run -to format=version] [dir \| file]` | Upgrade project files (`game.yaml`, scenes, cutscenes, replays including v1 JSON / `.replay.json.gz`, screens, tilesets, import/source sidecars and `mod.yaml`) to the format versions the engine writes, in canonical form, after an engine upgrade; idempotent, with `-check` for CI, `-dry-run` to preview and `-to` for staged upgrades |
| `game plugin` | `game plugin [-project -check] add <module>[@version] \| remove <name> \| list \| sync` | Install, remove, inspect, or sync Go plugins declared in `game.yaml`, generating `plugins_gen.go` and `editor_plugins_gen.go` (`//go:build gameeditor`) |
| `game dev` | `game dev [-assets -automation -fps -scene -target] [dir] [nsgo dev flags]` | Run `nsgo dev` with live asset hot reload (`hotreload.DevAssetsDir`) |
| `game generate` | `game generate [-in -autoload -main] (component\|system\|scene\|prefab <name> \| screen <path> \| editor)` | Generate Go code, tests, `.scene.yaml` files and registrations, typed `.screen.yaml` bindings, or the project's component-aware editor command |
| `game editor` | `game editor [-library] [project-dir \| game.yaml \| scene.yaml] [clip.animation.yaml [object-id]]` / `game editor [-project -json -file -timeout] status\|tools\|call\|resources\|read ...` | Open the scene and animation clip editor, or inspect and control a running editor over its local Unix socket |
| `game launcher` | `game launcher [-view home\|engine\|kiln\|demos\|templates\|docs\|library\|profile\|plugins\|settings] [-config launcher.yaml] [-docs dir] [-plugins-dir dir]` | Open the NSGo Game Launcher desktop hub for projects, engines, Kiln modeling, examples, templates, offline docs, plugins and the local game library |
| `game mcp` | `game mcp [-project dir] [install \| prompt [-host claude\|codex\|other]]` | Serve all of the open editor's MCP tools and resources on stdio, forwarding to the editor that has the project open; `install` writes the project-level `.mcp.json` and `.codex/config.toml` for Claude Code and Codex; `prompt` prints a setup prompt that proves the connection with a read-only `selection_get` call |
| `game check` | `game check [-in] [dir]` / `game check flashes [-fps -viewing -area -grid -red -scene -width -height -run -pkg] <recording>` | Validate scenes, Tiled/LDtk maps, sprite atlases and every referenced file, or check PNG frame sequences and `.replay.yaml` recordings for photosensitive flashes and stripe patterns |
| `game deps` | `game deps [-in -json] <scene>` | List every asset and scene file a scene depends on, deduplicated and sorted by kind and path |
| `game diff` | `game diff [-format text\|markdown\|yaml -in -check -old -new -path -patch] [<rev>[..<rev>]] [paths]` | Summarize scene, prefab and data table changes object by object between two revisions (or two files for `git difftool` and the `nsgo-scene` Git diff driver), following renames through stable UIDs |
| `game doctor` | `game doctor [-json] [dir]` | Check the module's pinned `game` and `nsgo` tools, `game.yaml` and its agreement with `nsgo.yaml`, the application ID and the release targets before building or releasing; `-json` writes finding objects for agents and editors, and errors exit 1 |
| `game index` | `game index [-dry-run -check -rebuild -in] [dir]` | Assign stable UIDs to scene/resource files, update the project index, check for drift (`-check`), or rebuild an unparsable/conflicted `game.index.yaml` from the tree (`-rebuild`) |
| `game mv` | `game mv [-dry-run -in -text-key -tag] <from> <to>` | Move/rename a file, folder, localization text key (`-text-key`), or gameplay tag (`-tag`) and rewrite every reference in the project |
| `game library` | `game library [-dir -index -kind -project -version -source -tags -authors -homepage -icon -screenshots -pr -publisher -out -root -valid -key -cert] list\|install\|remove\|digest\|publish\|keygen\|sign\|revoke ...` | Browse and install digest-checked, signature-verified asset, plugin or template packs into `game.yaml`, find Go plugins the index lists (add them with `game plugin add <name>`), publish packs or plugins to a local index (with unified diff and optional `-pr` via `gh`), or make publisher keys, sign index entries and revoke releases |
| `game merge` | `game merge [-driver auto\|scene\|index\|yaml] [-out -conflict-out] <base> <ours> <theirs> [path]` / `game merge -setup [dir]` / `game merge -check [dir]` | Git merge drivers (`nsgo-scene`, `nsgo-index`, `nsgo-yaml`) that merge scenes, `game.index.yaml`, and keyed YAML files structurally, set up `.gitattributes` and local Git config, or check that every referenced driver is configured |
| `game schema` | `game schema [-out file] [project-dir \| game.yaml]` | Write the project's deterministic draft-07 scene JSON Schema (including registered components and plugins via `editorcmd -schema`, or the built-in scene schema) |
| `game net` | `game net decode\|stats [-schema -format -resolve-deltas] <capture.jsonl \| ->` | Decode `pkg/online/netplay` packet captures layer by layer using wire schemas, or print traffic statistics per message type and peer |

### Asset pipeline

| Command | Usage | Purpose |
| --- | --- | --- |
| `game assets` | `game assets [-in game.yaml -preset -check -force -resources]` | Incrementally build all atlases, textures, audio, fonts, models, side-filtered data tables and manifests declared in `game.yaml`, optionally filtered by a named export preset |
| `game datatable` | `game datatable import [-sheet name -header-rows name,comment,type,side] <input> <output.yaml>` | Import a `.csv` or `.xlsx` spreadsheet into a canonical deterministic `version: 1` YAML data table and validate it against the project's registered row types |
| `game pack` | `game pack -in <dir> [-out -name -padding -extrude -trim -max-width -max-height -scale]` | Pack a folder of PNGs into sprite atlas pages + TexturePacker JSON |
| `game sprite` | `game sprite frames -in <dir\|file.gif> [-out -name -fps -loop -key -tolerance -softness -despill -seam -min-frames -max-frames -anchor -width -height -padding]` | Turn raw PNG or GIF frames into a keyed, looped, anchored atlas + `.animation.yaml` clip |
| `game audio` | `game audio -in <wav> -out <file> [-format wav\|aac\|mp3 -rate -channels -bitrate -peak-db -rms-db]` | Normalize, resample and convert audio |
| `game tex` | `game tex [-format bc1\|bc3\|etc2\|rgba8 -mipmaps -srgb -o] <input.png\|jpg>` | Encode textures into KTX2 containers |
| `game manifest` | `game manifest [-in assets -out -pkg -prefix -embed -embed-dir -check]` | Generate a typed Go asset manifest so missing assets fail compilation |
| `game credits` | `game credits [-in game.yaml -out file]` | Generate the asset author/license credits file from `.import.yaml` sidecars |
| `game pixelfx` | `game pixelfx [-out -name -fps -act -flip -set name=value -list] <category/name>` | Render a pixelfx effect (or it acted out) to a PNG sprite sheet + Aseprite JSON for `sprite.LoadAtlas` |
| `game navmesh` | `game navmesh [-in project-dir -out file] <scene.yaml>` | Bake a scene's glTF level geometry into a `*.navmesh.yaml` navigation mesh per agent type of `game.yaml`'s `navigation` section |
| `game partition` | `game partition [-in project-dir -out dir] <scene.yaml>` | Partition a scene with a `partition` section into deterministic per-cell YAML fragments and a manifest under `.game/partition` |
| `game placement` | `game placement [-in dir -out file -group id -width W -height H -cell-scale S -dry-run] run <placement.yaml> <scene.yaml>` | Run a versioned `*.placement.yaml` procedural placement pipeline against a scene and write its generated group |
| `game bake` | `game bake [-in dir -out file -res -samples -bounces -padding -format -directional -denoise -seed -no-probes] csg\|lightmaps <scene.yaml> [object]` | Bake a scene's CSG blockout geometry into a static `.glb` mesh (`csg`) or bake static scene lightmaps, UV2 buffers and light probes (`lightmaps`) |
| `game export` | `game export [-in dir -o file -cutscene file -fps N] glb <scene.yaml>` | Export a built 3D scene and optional sampled timeline cutscene to a binary glTF 2.0 (`.glb`) file |

### Testing, performance, shipping and shell support

| Command | Usage | Purpose |
| --- | --- | --- |
| `game replay` | `game replay [-run Replay] [dir ...]` | Validate YAML input recordings and run their headless replay tests |
| `game capture` | `game capture [-plan file] [-shot name] [-out directory] [-check] [project]` | Render and verify store screenshots and covers from `store/capture.yaml` in deterministic fixed-step mode (or `-check` existing PNGs only) |
| `game playtest` | `game playtest [-config -out -recordings -run -count -seeds -check] [dir ...]` | Validate `playtest.yaml`, run headless bot playtests with replays, write a YAML report and fail on missed goals |
| `game bench` | `game bench [-baseline -bench -benchtime -count -in -update] [dir ...]` | Run headless benchmarks and fail on regressions against a YAML baseline |
| `game loadtest` | `game loadtest [-cmd -dir -out -target -udp-pubkey -metrics-url -clients -duration -ramp-up] run\|check [loadtest.yaml]` | Validate `loadtest.yaml` or build and run a project's `cmd/loadtest` headless network load-test bots |
| `game admin` | `game admin [-file operators.yaml] operator add [-role R -totp -no-password -issuer I]\|passwd\|totp [-off] <id>` | Add an operator to a service's `operators.yaml` with an argon2id password read from stdin, change its password, or enroll it for TOTP sign-in (secret in `operators.totp.yaml`) |
| `game mod` | `game mod sdk\|new\|check\|test\|pack\|run [-out -kit -surface -id -name -author -content-only -mods-dir -platform -watch -no-check]` | Export a game's mod kit (`modkit.yaml`, `game.d.ts`, `mod.schema.json`, `sample-mod/`), scaffold a new mod, validate manifests/capabilities/TSX, run headless `mod.test.yaml` suites, pack deterministic zips, or run a game with a mod hot-reloaded from disk |
| `game wire` | `game wire [-in dir\|file -out dir\|file -pkg -lang go\|ts -self -check] [schema.wire.yaml ...]` | Generate deterministic Go or TypeScript codecs from `*.wire.yaml` schemas, or with `-check` fail when the committed ones are stale |
| `game roomstate` | `game roomstate [-in dir\|file -out dir\|file -pkg -self -check] [schema.roomstate.yaml ...]` | Generate deterministic Go room state types, per-player view-filtered binary delta codecs and client callbacks from `*.roomstate.yaml` schemas, or with `-check` fail when the committed ones are stale |
| `game l10n` | `game l10n export\|import\|keys [-in dir -dir loc -format csv\|po\|pot\|text\|json -locale tag -source en -out file -dry-run -check] [file\|dir]` | Export or import deterministic CSV and gettext PO/POT localization files with placeholder validation, or report used, missing, and unused message keys across Go code, scenes, screens, cutscenes, and data tables |
| `game size` | `game size [-kind aab\|apk\|ipa\|wasm -budget -budget-mb -abi-budget-mb -wasm -file -json -markdown] [package]` | Check a WebAssembly, AAB, APK or IPA package against its size budget, with a category and largest-file breakdown |
| `game release` | `game release [-preset -target -channel -output -jobs -release-notes -strict -dry-run] [dir]` | Build release packages for `game.yaml` named export presets (with feature tags, Go build tags, overrides and asset filters) via `nsgo build` with credits |
| `game remoteconfig` | `game remoteconfig check\|sign\|diff\|keygen [flags] [file...]` | Validate, sign, diff and generate Ed25519 keys for signed `remoteconfig.yaml` files |
| `game render` | `game render [-in -out -size -camera -shading -msaa] <scene.yaml>` | Render a 3D scene file headlessly to a PNG with the deterministic software renderer |
| `game steam` | `game steam actions -appid ID [-out file -check] [dir]` | Write the Steam Input in-game actions file `game_actions_<appid>.vdf` from `game.yaml`'s input map, or with `-check` fail when it is stale |
| `game dlc` | `game dlc build\|verify [-root -out -url -key] <definition.yaml \| manifest.json>` | Build a deterministic downloadable-content ZIP and update `manifest.json` (signed with `GAME_PACK_KEY`), or verify every local archive of a manifest against an Ed25519 public key |
| `game completion` | `game completion zsh\|bash\|fish` | Output shell completion scripts |
| `game version` | `game version [-json]` / `game -version` | Print the game and NSGo module versions, Go toolchain, operating system and architecture; `-json` writes machine-readable JSON |
| `game help` | `game help [command]` | Show commands or a subcommand's flags |

## Text file formats contract

Every file authored by a human or coding agent is plain-text YAML:

1. **Top-level `version` integer** (or `manifestVersion` in `mod.yaml`). Missing `version`, `version: 0`, or an unsupported future version is rejected.
2. **Strict schema validation.** Unknown keys, duplicate keys, and multi-document YAML streams are refused with `loaderr` errors naming file, line, field and fix.
3. **Canonical deterministic round-trip.** Encoders write fixed key order, sort unordered collections, and omit timestamps or random IDs so load -> save produces identical bytes.
4. **Editor & agent JSON Schemas.** Add `# yaml-language-server: $schema=...` headers (`https://nsgo.games/schemas/scene.v1.json`, `scene.v2.json`, `scene.v3.json`, `scene.v4.json`, `tileset.v1.json`, `tileset.v2.json`, `import.v1.json` and `voxel.v1.json`) or validate programmatically via `jsonschema`.

### Common authored YAML formats

| File / pattern | Package | Purpose |
| --- | --- | --- |
| `game.yaml` | `project` | Project name/ID, window, virtual resolution, input map, audio buses, autoloads, visibility layers, enabled Go plugins (`plugins:`), asset targets, export presets, navigation bake settings and agent types (`version: 2`) |
| `<asset>.import.yaml` | `importsettings` | Per-asset texture filter, slicing, audio settings and license/author credits (`version: 1`) |
| `*.scene.yaml` | `sceneformat` | Scenes and prefabs (`version: 1`); version 2 adds scene instancing and inheritance, glTF models, particle emitters, layered tilemaps and LDtk levels; version 3 adds parallax and repeating layers and tilemap offsets; version 4 (current) adds 3D lights, cameras, reflection probes, light probe grids, scene environment settings, scene/object color modulate and `selfModulate`, per-object `visible`, layer `tint`/`opacity`/`scale`/`rotation`/`autoscrollX`/`autoscrollY`, and named `visibilityLayers` |
| `*.screen.yaml` | `gameui` | HUD and menu screens (`version: 1`; `version: 2` adds reusable fragment `screen:` instances and `overrides:`), layouts (`vbox`, `hbox`, `grid`, `flow`, `aspect_box`, `scroll`, `tabs`, `list`), touch/prompt/value controls, animations, and schemas `screen.v1.json`/`screen.v2.json` |
| `*.navmesh.yaml`, named by a scene's `navMesh` | `navbake3d` | Baked 3D navigation meshes, one per agent type, written by `game navmesh` (`version: 1`) |
| `*.lightmaps.yaml`, beside a scene or named by `lightmaps` | `render3d` | Baked 3D scene lightmap sidecars (`sceneHash`, atlases, per-object UV2/transform entries, optional `probeGrid`), written by `game bake lightmaps` (`version: 1`) |
| `*.tileset.yaml` | `tilemap` | Tilesets: grid image or atlas frames, per-tile properties, collision flags and shapes, animations and terrains (`version: 1`); `version: 2` adds `physicsLayers`, `navigationLayers`, typed `customData` (`int`/`float`/`bool`/`string` with `enum`/`default`), `scenes` scene tiles, and per-tile `data`, `ySortOriginY`, and `alternatives` (`12a1` cell text suffix) |
| `<name>.<type>.yaml`, such as `stone.material.yaml` or `level1.music.yaml` | `resource` | Shared resources; `type` is `material`, `curve`, `gradient`, `animation`, `theme`, `busLayout`, `physicsMaterial`, `animgraph`, `sound`, `music`, `labelStyle` or `soundBlend` (`version: 1`) |
| `*.replay.yaml` | `replay` | Editable deterministic input recordings (seed, step rate, per-step action/axis transitions; `version: 2`) |
| `playtest.yaml` | `tooling/playtest` | Headless bot playtest configuration (scope, seeded runs, bot profile/parameters, metrics and sourced goals; `version: 1`, schema `playtest.v1.json`) |
| `vars.yaml` / `*.vars.yaml` | `flow` | Project-wide game variables and switches (`bool`, `int`, `float`, `string`), defaults, ranges and docs (`version: 1`, schema `vars.v1.json`) |
| `*.event.yaml` | `flow` | Page-based map events (`when`, `trigger`, `sprite`, and resumable commands: `say`, `choose`, `if`, `wait`, `set`, `self`, `give`, `take`, `move`, `transfer`, `sound`, `run`, `call`; `version: 1`, schema `mapevent.v1.json`) |
| Any `.yaml` or `.yml` file, such as `weapons.yaml` | `datatable` | Typed game data tables (`version: 1`); `.csv` and `.json` exports load too, without a version |
| `mod.yaml` | `modding` | Mod metadata, capabilities, dependencies, and content overlays (`manifestVersion: 1` or `2`) |
| `modkit.yaml` | `modding` | Game mod-facing surface contract (events, prefabs, state, sounds, slots, host modules; `version: 1`) |
| `mod.test.yaml` | `modding/modtest` | Declarative headless mod test suite (`version: 1`) |
| Gameplay YAML configs | `particles`, `skeletal`, `cutscene`, `rooms`, `worldmap`, `cards`, `stats`, `ability`, `inventory`, `quest`, `progression`, `loot`, `online/achievements`, `online/leaderboard`, `fighting`, `framedata`, `platformer`, `vehicle3d`, `bullets`, `rts`, `procgen`, `vn`, `rhythm`, `idle`, `quality`, `voxel` | Domain-specific versioned YAML assets validated by each package's `Parse`/`Encode` |

### Program-written text formats (YAML / JSON)

- **YAML**: asset build cache (`tooling/assetbuild`), benchmark baselines (`tooling/bench`), achievement progress (`online/achievements`), latency calibrations (`rhythm`), ghost laps (`vehicle3d`), undo logs (`undo`), headless state dumps (`statedump`), project index (`tooling/refs`).
- **JSON**: versioned save slots & player settings (`save`), level progression best results (`progression`), world map discovery (`worldmap`), quest snapshots (`quest`), fog state (`fog`), ECS world snapshots (`entities`), persisted input bindings (`input`), debug console tunables (`tooling/gamedebug`), dev session state (`tooling/devstate`), cloud sync (`online/liveops`), string tables (`l10n`).

### External tool exports read directly

- **Tiled** `.tmj` maps and **LDtk** `.ldtk` projects (`tilemap`), which scenes name as tilemap sources and `sceneformat.FSAssets` loads with no game code
- **TexturePacker** and **Aseprite** JSON sprite atlases (`sprite`)
- **AngelCode BMFont** and **MSDF** fonts (`text`)
- **glTF 2.0** `.gltf` / `.glb` 3D models (`gltf`)
- **Yarn Spinner** `.yarn` dialogue scripts (`dialogue`)
- **Chrome trace** JSON profiler exports (`tooling/gamedebug#trace`)

Binary files are used only for inherently binary media (PNG/KTX2 images, WAV/AAC/MP3 audio, fonts, glTF buffers) and network packets (`online/netplay`).
