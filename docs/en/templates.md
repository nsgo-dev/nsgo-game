# Templates

A new project starts from a template: a small, complete game that builds, runs and passes its tests before you change a line. `game new` writes one into a new directory, and NSGo's `nsgo init -template` writes the same files from the template's Go module. For a class or jam, see the [Teaching and game jams](teaching-and-jams.md) checklist. When growing a template into a shippable game, follow the [Accessibility Guide](accessibility-guide.md) to wire `gameui.SettingsMenu`, `a11y.Assist`, captions, and effects end to end (`shmup2d` and `fighting2d` ship one ready to copy; bringing it to every template is tracked in [#1783](https://github.com/nsgo-dev/game/issues/1783)). See [Testing games](testing.md) for the test layers used by the templates.

Choose a starting point by genre in the [genre guide](genres.md), which maps each template to the packages and examples a game of that kind uses.

Every generated project includes [`AGENTS.md`](../../template/AGENTS.md) with the project rules and [`CLAUDE.md`](../../template/CLAUDE.md), which imports it for Claude Code. Read those files before editing. Run `go tool game mcp install` once to register the editor and running-game MCP servers in the project-level Claude Code and Codex configuration files, then use `go tool nsgo dev -automation` to expose the bridge while the game runs.

The first-launch gate is the smallest complete accessibility slice. Mount `gameui.FirstLaunchSettings.View` above the title screen before starting audio, use the same `save.DefaultSettingsStore` for `gameui.SettingsMenu` and `a11y.NewAssistFromSettings`, and route **More options** to the menu's Accessibility tab. Continue enables captions and records a completion marker, so a later launch can start directly at the title screen. Templates should expose the same entry point from their pause menu and keep the gate's one-action keyboard, gamepad, and touch path. The [`shmup2d`](template-shmup2d.md) and [`fighting2d`](template-fighting2d.md) templates do all of this in their `settings.go`, with tests in `settings_test.go` that open the menu from the title and pause screens by keyboard, controller and touch and keep a setting across a relaunch; `fighting2d` also applies the Controls tab's bindings to both local players.

## The templates

| Template | What it is | `nsgo init -template` module |
| --- | --- | --- |
| `starter` | A tap-to-score 2D game: an animated sprite on a fixed-step loop, a native HUD with English and Simplified Chinese string tables, and headless tests, the smallest project to grow from. The default. | `github.com/nsgo-dev/game/template` |
| `action3d` | A third-person 3D action adventure: an orbit camera, run, jump and attack animations blended by a state machine, melee enemies, and a key that opens the gate to the goal ([guide](template-action3d.md)). | `github.com/nsgo-dev/game/template/action3d` |
| `cards2d` | [Suit Ladders](template-cards2d.md), a single-player drag-and-drop card game with the deck and table in YAML, numbered deals, and localized notices for newer saves and failed writes. | `github.com/nsgo-dev/game/template/cards2d` |
| `coop2d` | A networked 2D co-op room for one to four players: room codes and invite links, an authoritative fixed tick on a WebSocket server, players moving in an arena with per-player views, a shared objective, rejoining after a reload within a grace period, a teammate standing near a downed player to revive them and a solo respawn, with tuning in YAML, a dedicated server mode and headless tests over real connections ([guide](template-coop2d.md)). | `github.com/nsgo-dev/game/template/coop2d` |
| `farm2d` | [Thistle Acre](template-farm2d.md), a farming and life sim: a day clock with 28-day seasons and a forced end of day, three crops that grow one stage per watered day and wither out of season, a hoe, a watering can and a sickle, a shipping bin paid out at night with the day's earnings, a shop with opening hours, a villager with a daily schedule and gift preferences, two workbench recipes and a save every morning, with the calendar, crops, items, recipes and schedules in YAML. | `github.com/nsgo-dev/game/template/farm2d` |
| `fighting2d` | A one-on-one 2D fighting game: two original fighters with special moves from motion inputs, combos, guards high and low, rounds and a timer, against a CPU opponent or a second player, played with the keyboard, game controllers or touch. [The fighting game template](template-fighting2d.md) describes it. | `github.com/nsgo-dev/game/template/fighting2d` |
| `fps3d` | A first-person shooter arena in 3D: hitscan and projectile weapons, enemies that patrol, hunt and shoot with `ai` and `physics3d`, health and ammo pickups and three waves to clear, played with the keyboard and mouse, a game controller or touch. [The fps3d template](template-fps3d.md) describes it. | `github.com/nsgo-dev/game/template/fps3d` |
| `idle` | An idle game: generators, upgrades, large numbers, offline progress on return and prestige, with a win and a loss. The template includes English and Simplified Chinese HUD and overlay string tables; [The idle template](template-idle.md) describes it. | `github.com/nsgo-dev/game/template/idle` |
| `league2d` | [Score League](template-league2d.md), a portrait arcade score-chaser with online leaderboards: 60-second rounds, a combo that speeds the game up, a local best, all-time and weekly boards with the top ten and the player's own rank, guest accounts created on first play, offline play that posts its best on the next connection, and a `-serve` mode that runs the account service and a self-hosted leaderboard, with headless tests against a real server. | `github.com/nsgo-dev/game/template/league2d` |
| `match3` | Gem Garden, a match-3 puzzle: twenty levels in two packs on a level map, with score, color and jelly goals, line and bomb gems and their combinations, crates and ice, three stars a level, five lives that refill over time, and boosters and an out-of-moves offer bought with coins earned in play. It plays with touch, the mouse, the keyboard and a game controller ([guide](template-match3.md)). | `github.com/nsgo-dev/game/template/match3` |
| `merge2d` | [Market Garden](template-merge2d.md), a merge game on a 7×9 portrait board: three chains of eight tiers, two generators that spend energy and recharge, an order bar of three orders paying coins and XP, a hold area, levels that open more of the board, a sell with an undo, and energy that refills every two minutes while the game is closed, all from versioned YAML. It plays with touch, the mouse, the keyboard and a game controller. | `github.com/nsgo-dev/game/template/merge2d` |
| `metroidvania2d` | A metroidvania ([guide](template-metroidvania2d.md)): twelve rooms in two areas that need backtracking, a double jump and a dash from `data/abilities.yaml` that open gates and cracked walls, save points that keep the room, abilities, items and map in one save, a minimap and a pause world map with each area's explored rooms, played with the keyboard, a controller or touch. | `github.com/nsgo-dev/game/template/metroidvania2d` |
| `tap2d` | A one-touch endless game for phones, web portals and mini games: a deterministic YAML difficulty curve, haptics on every tap, instant one-frame retry, a game-over screen with optional `liveops.Ads` rewarded continue and frequency-capped interstitial hooks, a saved best score, CI web size and startup budgets and a portrait canvas. The [tap2d template](template-tap2d.md) includes localized notices for game over and save failures. | `github.com/nsgo-dev/game/template/tap2d` |
| `physics2d` | [Topple Yard](template-physics2d.md), a 2D physics puzzle: drag back a slingshot to topple stacks of wood, stone and glass, snap ropes and hinges and clear every target, with a dotted trajectory preview, twelve levels in two packs from YAML, stars by launches and saved progress. It plays with touch, the mouse, the keyboard and a game controller. | `github.com/nsgo-dev/game/template/physics2d` |
| `platformer2d` | A side-scrolling platformer ([guide](template-platformer2d.md)): a controller with coyote time and jump buffering, three rooms with camera bounds, spikes, pits, sparks to collect, a checkpoint and a goal, played with the keyboard, a controller or touch. | `github.com/nsgo-dev/game/template/platformer2d` |
| `puzzle2d` | Spark Slide, a 2D grid puzzle: slide a spark across the board to light every lamp, with levels in YAML, undo and redo, a move limit, stars per level and a level select that saves progress. It plays with the keyboard, a game controller, touch and the mouse and shows localized [save notices](template-puzzle2d.md#saving-progress). | `github.com/nsgo-dev/game/template/puzzle2d` |
| `racing3d` | A 3D racer: two laps of a closed circuit against racing-line rivals, with raycast cars, checkpoints, a countdown, a best-lap ghost and a results screen, played with keyboard, gamepad or touch. [Racing 3D template](template-racing3d.md) | `github.com/nsgo-dev/game/template/racing3d` |
| `rhythm` | Pulse Lanes, a four-lane rhythm game: charts in YAML on a beat map, a music clock that keeps the notes in time with the music, Perfect, Great, Good and Miss judgements, combo, score, rank and an energy bar to clear or fail by, audio and video latency calibration kept per device, and best clears saved with localized notices for failures. It plays with the keyboard, a game controller, touch and the mouse ([guide](template-rhythm.md)). | `github.com/nsgo-dev/game/template/rhythm` |
| `roguelike2d` | A turn-based roguelike ([guide](template-roguelike2d.md)): five floors generated from the run's seed as BSP rooms and caves, bump-to-attack combat, weighted loot with pity, stats with equipment and timed tonics, a quaff and a cleave on turn cooldowns, permadeath and a run summary, played with the keyboard, a controller or touch. It explains [startup save recovery](template-roguelike2d.md#recovering-saved-games) per slot. | `github.com/nsgo-dev/game/template/roguelike2d` |
| `rpg2d` | A top-down RPG: a town and a meadow to walk, people with branching dialogue, an inventory with equipment, one quest, turn-based battles and three save slots. [Guide](template-rpg2d.md). | `github.com/nsgo-dev/game/template/rpg2d` |
| `rts2d` | A 2D real-time strategy skirmish: gather crystals, build barracks, train three unit types and destroy a computer opponent's headquarters, with fog of war, box selection, control groups and keyboard, gamepad and touch controls ([guide](template-rts2d.md)). | `github.com/nsgo-dev/game/template/rts2d` |
| `shell2d` | [Comet Catch](template-shell2d.md), an ordinary NSGo app with a game as one of its pages: Home, Settings, Stats and Credits on a `base.Nav` stack of NSGo's `ui` controls, and a dodge-and-collect arcade game as one route that pauses its loop and mixer while a page covers it, keeps a run left in progress for Continue, and reads the settings the Settings page writes. It plays with touch, the mouse, the keyboard and a game controller. | `github.com/nsgo-dev/game/template/shell2d` |
| `shmup2d` | A vertical scrolling shooter: enemy waves and a stage in YAML, bullet patterns, power-ups, bombs, a boss with three phases, lives and a score, played with the keyboard, the mouse, a controller or touch ([guide](template-shmup2d.md)). | `github.com/nsgo-dev/game/template/shmup2d` |
| `survivors2d` | A survivors-like: one ten-minute stage of a growing horde, weapons that fire on their own, experience gems, level-up upgrades with an evolution, an elite's chest and a final boss, played with the keyboard, a controller or a touch stick ([guide](template-survivors2d.md)). | `github.com/nsgo-dev/game/template/survivors2d` |
| `towerdefense2d` | A 2D tower defense game: towers with upgrades beside a road enemies follow, waves defined in YAML, money and lives, played with keyboard, gamepad or touch; [Tower defense template](template-towerdefense2d.md) describes it. | `github.com/nsgo-dev/game/template/towerdefense2d` |
| `versus2d` | An online one-on-one 2D duel with rollback netcode: a deterministic integer simulation with snapshots and checksums, room codes and invite links over a relay the same binary serves with `-serve`, a ready check, rematches, a forfeit when the opponent disconnects, a netcode panel, and local two-player versus on one device, played with the keyboard, a controller or touch ([guide](template-versus2d.md)). | `github.com/nsgo-dev/game/template/versus2d` |
| `visualnovel` | A short branching visual novel: two characters, drawn backgrounds, choices that change the ending, a backlog, auto and skip modes, save slots and two languages ([guide](template-visualnovel.md)). | `github.com/nsgo-dev/game/template/visualnovel` |

`go run github.com/nsgo-dev/game/cmd/game@latest new -list` prints the same list from the command itself, the default first.

Every template sets `launch_screen.background` and its dark value in `nsgo.yaml` to match the first frame, avoiding a light or platform-default flash on iOS and Android 12+. A test in each template fails when the launch background and the first frame's color drift apart. Add a transparent `image` when your game has a logo.

## Create a project from a template

```sh
go run github.com/nsgo-dev/game/cmd/game@latest new -list
go run github.com/nsgo-dev/game/cmd/game@latest new -template starter mygame
```

Inside the created project, run subcommands with `go tool game <command>` ([Command Line](cli.md#install)).

Without `-template`, `game new` uses `starter`. A name that is not in the list is refused with the names that are. Shell completion for `game` ([Command Line](cli.md#completion)) completes `-template` with the same names. [Command Line](cli.md#new) describes the other flags.

### Copy an existing project

`game new -from <directory> <dir>` starts a project from a copy of another game project instead of a template: an example such as `examples/caverun` in a checkout of this repository, a game of your own, or a template pack. The source must hold `go.mod`, `nsgo.yaml` and `game.yaml`; `-from` and `-template` cannot be used together. The resulting `origin.digest` is the SHA-256 digest of the copied, rendered files using the same listing algorithm as `game library digest`.

The copy gets the new project's module, name and id: `go.mod` names the module from `-module` (or the name), every import of the source module's packages is changed to the new module, `go.mod` loses the `replace` directives that point at a local directory (an example's `replace github.com/nsgo-dev/game => ../..`), and the `name` and `id` of `game.yaml` and `nsgo.yaml` are set as for a template. A file ending in `.tmpl` is rendered as a template's is.

Files that belong to the source's machine are left out: `.git`, `.nsgo`, `.DS_Store`, `.env*`, `go.work` and `go.work.sum`, `node_modules`, `dist` at the root, `*.tmp` and `*.local`, and signing material and keys (`*.pem`, `*.key`, `*.p8`, `*.p12`, `*.pfx`, `*.jks`, `*.keystore`, `*.mobileprovision`, `keystore.properties`, `id_rsa*` and `id_ed25519*`). A symbolic link or other special file in the source stops the copy before anything is written.

The new `game.yaml` records the source in `origin` ([Project File](project.md)): `kind` is `pack` for a directory with a `pack.yaml`, `example` for a module under `github.com/nsgo-dev/game/examples`, and `directory` otherwise, and `source` is the source's module path. A project made from a template records `kind: template` with the template's module and name.

NSGo's own command writes a template from its module without the `game` tool, with an NSGo command that supports [Go module templates](https://nsgo.dev/docs/getting-started/#templates-from-go-modules), such as the installed `nsgo` of v0.4.0 or later ([Command Line](cli.md#install)):


```sh
nsgo init -template github.com/nsgo-dev/game/template -module example.com/mygame mygame
```

Use the module the table names for each template, and add `@<version>` to pin one. The project's `game.yaml` and `nsgo.yaml` keep the template's own game name and identifier until you edit them, where `game new` sets them from the directory or `-name`.

## How the templates are laid out

Each template is a Go module of its own in this repository, because `nsgo init -template` writes the `template` directory at the root of the module it is given. `starter` is the `template/` module itself; every other template is the module `github.com/nsgo-dev/game/template/<name>` in `template/<name>/`:

```text
template/
├─ go.mod                     module github.com/nsgo-dev/game/template
├─ template/                  starter
└─ <name>/
   ├─ go.mod                  module github.com/nsgo-dev/game/template/<name>
   └─ template/               the <name> template
      ├─ go.mod.tmpl
      ├─ go.sum
      ├─ game.yaml
      ├─ template.yaml
      ├─ nsgo.yaml
      ├─ main.go
      ├─ …_test.go
      ├─ README.md
      ├─ .gitattributes
      ├─ .gitignore
      └─ .github/
         └─ workflows/
            └─ ci.yml
internal/gamecli/
├─ templates.go               the registry: one entry per template
└─ _templates/projects/
   ├─ starter/                a copy of template/template
   └─ <name>/                 a copy of template/<name>/template
```

`game new` embeds the copies under `_templates/projects`, so it works from the module cache without this repository. The repository's `go.work` uses every template module, so from a checkout `go tool nsgo dev ./template/<name>/template` runs a template and `go tool nsgo test ./template/<name>/template` tests it against the local game layer.

## Add a template

A template is added in one pull request of its own:

1. Create the module: `template/<name>/go.mod` declaring `module github.com/nsgo-dev/game/template/<name>` with the `go` line of `template/go.mod`, and the project in `template/<name>/template/`. Its name is lower-case letters, digits and `-`, starting with a letter, and not `template`.
2. Add `./template/<name>` to the `use` list of `go.work`.
3. Copy the project into the `game` CLI package, from `internal/gamecli`: `cp -R ../../template/<name>/template _templates/projects/<name>`.
4. Write the template's [`template.yaml`](#template-manifests), with `id: <name>` and a `summary.en` of one line saying what the game is, add one entry to `projectTemplates` in `internal/gamecli/templates.go`: `newProjectTemplate("<name>", templateModuleRoot+"/<name>")`, and run `bun run generate:showcase` so `website/src/content/showcase.templates.generated.ts` stays in sync.
5. Add a row for the template to the table above, in `docs/en/templates.md` and `docs/zh/templates.md`, and a fragment under `changelog.d/`.

The project in `template/<name>/template/` follows these rules, which the tests check where they can:

- `go.mod.tmpl` starts with `module {{.Module}}`, requires a published version of `github.com/nsgo-dev/game` that has every package the template uses, and has `tool github.com/nsgo-dev/nsgo/cmd/nsgo`. It is the only file with a template action: `game new` and `nsgo init` render `nsgo.yaml`, `main.go` and any other `.tmpl` file too, but CI renders only `go.mod.tmpl` and the template must also build as it is in the workspace, so each of those must render to itself, and `main.go` cannot hold `{{`, as a composite literal such as `[]T{{...}}` does; put such code in another Go file. Other files are copied as they are and may hold any bytes. A file named `go.mod` would make the directory a module of its own, which neither `go:embed` nor the workspace can include.
- `go.sum` holds the sums of the pinned modules. Write it by turning `go.mod.tmpl` into a `go.mod` in a copy of the template outside the repository and running `GOWORK=off go mod tidy` there.
- `game.yaml` is canonical, as `go run github.com/nsgo-dev/game/cmd/game project check` reports, and declares export presets for all six primary platforms (`macos_arm64`, `windows_x64`, `linux_x64` and `linux_arm64`, `ios` for devices—leaving `ios_simulator` for `dev`—`android_arm64`, and `web`). `nsgo.yaml` agrees with it and keeps `build.targets` to the cross-host targets every OS can build (`windows_x64`, `linux_x64`, `linux_arm64`, `android_arm64`, `web`) so plain `go tool nsgo build` succeeds on Linux and Windows while `go tool game release` builds every preset the host supports; `game new` replaces the `name` and `id` of both.
- `main.go`, `README.md`, `.gitattributes`, `.gitignore`, `.github/workflows/ci.yml` and tests are there, and `go run ./cmd/game index template` from the repository root has nothing left to do. `.gitattributes` sets `* text=auto eol=lf` so text files stay on LF across operating systems (even when Git for Windows defaults to `core.autocrlf=true`), marks binary media extensions as `binary` after it, carries a commented Git LFS block for large media and lockable source art, wires `*.scene.yaml` / `*.scene.yml` to `merge=nsgo-scene`, and routes scene, prefab and data table files to the `nsgo-scene` diff driver; `.gitignore` ignores `.nsgo/`, `.game/` and `dist/`; `.github/workflows/ci.yml` runs `go tool nsgo test ./...` on Linux, macOS and Windows, checks `game project check`, `game check`, `game index -check`, `game assets -check` (when `game.yaml` declares an `assets` section) and `game replay ./...` (when `*.replay.yaml` recordings exist), and publishes `dist/` via `game release` on `v*` tags (`game new -ci=none` omits it).
- Every file the template's author writes is text, as for any project in this repository.

The tests of `internal/gamecli` fail when any of these steps is missing: when the copy under `_templates/projects` differs from the module's `template` directory by a byte, when a `template/*/template` directory has no registry entry, when a registry entry has no copy, module or `go.work` entry, when any template's `.gitattributes`, `.gitignore` or `.github/workflows/ci.yml` is missing or out of sync (including `actionlint` and verifying every named `game` and `nsgo` command exists), and when this page or its Chinese counterpart has no row naming a template and its module. They also create a project from every template, build it against the local game layer and run its tests.

CI needs no edit for a new template: the `Test (Linux)` job of `.github/workflows/ci.yml` lists `template/template` and every `template/*/template` directory and tests each template the way a developer's project gets it: it copies the template out of the workspace, renders `go.mod` for `example.com/<name>game`, and runs `go tool nsgo test ./...` with `GOWORK=off`, so the project builds against the game layer version `go.mod.tmpl` pins rather than this checkout. The `Test (Windows)` job also clones a template with `core.autocrlf=true` and runs its tests to verify the `.gitattributes` LF rules keep canonical YAML tests green, and the root suite runs `TestTemplateCIWorkflow`, which lints every template's `.github/workflows/ci.yml` with `actionlint` (required on Linux), and `TestGeneratedProjectCIWorkflowRuns`, which generates a project with `game new` and executes its check and test workflow steps, on Linux and Windows on every change and on macOS each night (`.github/workflows/nightly.yml`). A template that needs a package not yet published bumps that pin once the package is on `main`.

## Template manifests

Every template ships a `template.yaml` beside `game.yaml`, which describes it to the tools that offer it: `game new -list` prints its `summary`, `game new -list -json` prints the whole manifest, the editor Start Screen takes each card's localized title, summary, dimension, genre, orientation and inputs from it (and provides filter chips for each), the website showcase entries in `website/src/content/showcase.templates.generated.ts` are generated from it by `bun run generate:showcase` (and checked in CI by `bun run check:showcase`), and the editor MCP tool `templates_list` returns it filtered by genre, dimension, orientation, input and player count. The format is read and written by `pkg/tooling/templatemeta` (`Parse`, `Validate`, `Encode`), and its JSON Schema is published at `https://nsgo.games/schemas/template.v1.json`.

| Field | Meaning |
| --- | --- |
| `version` | `1` |
| `id` | the template's name, as `game new -template` takes it |
| `title`, `summary` | the display title and the one-line description, keyed by locale code; `en` is required |
| `genre` | one of `action`, `arcade`, `card`, `co-op`, `farming`, `fighting`, `fps`, `idle`, `platformer`, `puzzle`, `racing`, `rhythm`, `roguelike`, `rpg`, `rts`, `shmup`, `starter`, `tower-defense`, `visual-novel` |
| `dimension` | `2d` or `3d` |
| `orientation` | `landscape`, `portrait` or `any` |
| `players` | `min` and `max` (at least 1, `max` not below `min`), and `local` and `online` |
| `inputs` | any of `keyboard`, `gamepad`, `touch` and `mouse` |
| `platforms`, `tags` | free-form lists, such as `[desktop, web, mobile]` |
| `compatiblePacks` | optional: library pack names compatible with projects created from the template, such as `[cc0-adventurers]` |
| `controls` | a description of the controls, keyed by locale code |
| `cover`, `preview`, `playtest` | optional: the gallery cover image, the externally hosted hover preview clip (`source` HTTPS `.mp4`, `sha256`, `size`, optional `width`/`height`), and the playtest bot profile |

A manifest is refused, with the field and its line, when it has a field the format does not define, a value outside these vocabularies, or no `en` title or summary. `Encode` writes the fields in the order above with map keys sorted, and the tests of `internal/gamecli` fail when a template's `template.yaml` is not what `Encode` writes for it or its `id` is not the template's name. A template whose manifest does not load or whose `id` mismatches its registry name is left out of `game new -list` and the Start Screen and reported, rather than hiding the other templates.

## Template gallery media

When `game.yaml` records `origin.kind: template`, `game check`, the editor's Problems panel, and the editor MCP `game_check` tool give advisory residue warnings for byte-equal rule and data files, the project name and window title, and byte-equal `README.md` and `CREDITS.md`. `origin.keep` can suppress `rules`, `data`, `name`, `readme` or `credits` deliberately. The origin resolves by `path`, or by module `source` when `path` is omitted. When both fields are present and `source` names a bundled template, `path` must name that same template. Other origin kinds, unknown templates and conflicting template identifiers produce no residue warning.

A template card shows a cover image. A template declares it with `cover` in `template.yaml`, a PNG inside the template's directory, and `templatemeta.ReadCover` checks it: 1280x720, or 720x1280 for a portrait template, and not blank. `game new -list` and the Start Screen leave out and report a template whose declared cover is missing, blank or of another size, as they do one with a broken manifest. A template may also declare `preview` in `template.yaml` naming an externally encoded silent `.mp4` hover clip by its HTTPS `source`, 64-character lower-case `sha256` digest, byte `size`, and optional `width`/`height` (at most 864x486 landscape or 486x864 portrait), so the Go module stays small. On the editor Start Screen, `editor.ProjectTemplate.Cover` holds the cover's PNG, drawn over the card's color swatch; a template without one keeps the swatch. On the website showcase, a `ShowcaseEntry` in `website/src/content/showcase.ts` takes an optional `cover` image and an optional `preview` clip, and `bun run generate:showcase` gives each template's entry the cover and optional `preview.source` its `template.yaml` declares, importing the PNG so the site's build ships it: the cover loads lazily, and the clip, muted and declared with `preload="none"`, is fetched and played only while the pointer is over the card or focus is inside it, and paused when they leave.

A cover comes from the template's own deterministic run rather than a hand-made screenshot. Every template's [store capture plan](shipping.md#store-screenshot-plan), `store/capture.yaml`, holds a `gallery` shot with no `scene` (since a template draws through its own Go code) and the frame to capture, plus a `preview` shot declaring a `frames` range (`start`, `end`, optional `fps`) at most 864x486 landscape or 486x864 portrait for rendering an image sequence (`frame-000001.png` and `movie.yaml`) for external clip encoding; `template.yaml` declares the cover image the `gallery` shot writes, `store/media/gallery-1280x720.png` or `store/media/gallery-720x1280.png`, and `CREDITS.md` credits it. The template's `gallery_test.go`, built only with the `gallery` tag so a game made from the template never runs it, starts the game at the cover's size and passes its fixed step and either its 2D game canvas (`GalleryGame.Draw`) or its 3D GPU pixels from `nsgotest.App.GPUReadPixels` (`GalleryGame.Image`) to `capturetest.AssertGalleryCover`, which renders the shot through `storecapture.Render` and compares the image with the committed cover. The gallery rules hold for these shots: `gallery` has exactly one size, 1280x720 or 720x1280, showing the game alone without HUD, debug overlays or editor UI; `preview` has exactly one size, at most 864x486 landscape or 486x864 portrait, starting during visible gameplay and reviewed for non-blank frames at start, middle and end; a blank frame (every pixel the same color) is refused; and a `frame`, `time` or `frames.end` after its input recording ends, or after the run ends (its step returns `storecapture.ErrRunEnded`, such as on a game over), is refused with the step it ended at. To capture a cover again after changing how a template looks, run from the repository root:

```sh
UPDATE_GOLDEN=1 go tool nsgo test ./template/<name>/template -- -tags gallery -run '^TestGalleryCover$'
```

CI's templates job runs the same test without `UPDATE_GOLDEN` for every template and fails when the game no longer draws its cover beyond `capturetest.GalleryTolerance` (0.1% of the pixels, for floating-point differences between CPU architectures), uploading the capture and a diff. `TestTemplateCoversComeFromTheirCapturePlans` fails when any template lacks `cover`, a matching `gallery` shot, a valid `preview` shot, or `gallery_test.go`.

## Template briefs

Every template ships a canonical `brief.yaml` (the game brief, `project.Brief`) with its pitch, genre, platforms, art direction, tone and audio, and, for the templates whose `playtest.yaml` takes goals from the brief, those goals as feel targets with the same bounds. Each statement carries a `basis`: `locked` is a decision only the person changes, `target` is an experience goal to aim for, and `assumption` is a default an agent may revise. The templates mark their briefs `assumption` and their feel targets, including targets referenced by `playtest.yaml`, `target`. The tests of `internal/gamecli` fail when a template's `brief.yaml` is missing, not canonical, or uses the wrong provenance, or when a `playtest.yaml` goal with `source: brief.yaml` names no target of the brief for its scene, uses the wrong provenance, or differs from it. `playtest.RunTest` lists every brief target in `playtest.report.yaml`, keeping a target that was not measured `pending` ([Playtests](playtest.md#running-headless-and-replaying-runs)).

## Credits and About

Every template wires `gameui.CreditsOverlay` into its title, pause, or HUD menu (and `fighting2d` and `shmup2d` also enable `SettingsMenuConfig.About`) so players can inspect the game's title, version, build (`core.App()`), platform, and OS version, copy a support summary to the clipboard, and open the scrollable, paged Credits screen with bundled asset credits (`resources/credits.yaml`) and NSGo's built-in third-party notices (`core.ThirdPartyNotices()`). Each template carries a `credits_test.go` test verifying that About, Copy, and Credits open and close cleanly.

## Guarding a run on desktop

If closing the window ends a live match or discards manual progress, have the game report whether it has work to lose and use `gameui.GuardQuit` to handle the close request, and display `gameui.QuitConfirmation`. For a match without saves, describe the match the player is about to leave and omit the dialog's `Save` callback. Autosaving games can allow the adapter to save first. The adapter also handles a forced system quit. [Protecting unsaved progress](loop.md#guarding-unsaved-progress-on-quit).

Hollowbrook (RPG) asks before discarding progress changed since the last save. Save and quit and background checkpoints both use the Autosave slot under Load game, separately from the manual slots. The RTS skirmish and FPS arena suspend an unfinished match while the player answers the quit dialog and let a finished match close immediately.
