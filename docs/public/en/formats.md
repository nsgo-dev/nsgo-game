---
title: File Formats
description: Every file a game reads or writes, with its version and a working example.
group: Reference
order: 202
---

Every file a game made with these packages reads or writes, with the names its files go by, the version it declares, the Go functions that read and write it, the guide that describes its fields and an example, so a person or an AI can edit one without reading the code.

The files a game's author writes are YAML, apart from those under JSON files and Other tools' formats below. The tests check every example on this page: a YAML example is in its format's canonical form, the bytes its encoder writes, and loads and saves back unchanged, so none shows a key the format refuses or a layout it would rewrite; a JSON or Yarn example loads with the format's reader.

## What every YAML format does

- **A version.** The document's top-level `version` key, an integer, says which version of the format it is in; a mod manifest calls it `manifestVersion`. A file without it, with `version: 0` or with a version newer than the code reads is refused.
- **Strict keys.** A key the format does not define is refused, as are a second YAML document in the file and a key given twice, with an error that names the file, line and field and says how to fix it ([Errors](errors.md)).
- **One canonical form.** Saving writes the keys in a fixed order, sorts what has no order of its own and writes no timestamp or random ID, so the same value always gives the same bytes and a file in that form loads and saves back unchanged. The first save of a hand-written file drops its comments and rewrites its layout into that form; every save after that changes only what changed.
- **Schemas.** A format with a published JSON Schema names it on the file's first line when its encoder writes the file, and a data table's columns can be checked by a schema generated from its row type, so an editor completes and checks files as they are written ([Schemas for YAML files](schemas.md)).

## Project and assets

<!-- format: project -->
### Project file

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `game.yaml` at the project's root | `version: 2`, or `version: 1` (read and upgraded in memory) | `project.Parse`, `project.Encode` | [Project File](project.md); schemas `https://nsgo.games/schemas/game.v1.json`, `https://nsgo.games/schemas/game.v2.json` (audio bus effects also accept a `custom` arm `{type: <plugin>.<name>, params: {...}}` backed by `sound.RegisterEffect`) |

```yaml
version: 2
name: Cave Run
id: dev.nsgo.game.examples.caverun
appVersion: 0.1.0
window:
  title: Cave Run
  width: 960
  height: 540
display:
  width: 320
  height: 180
  mode: fit
autoload:
  mainScene: title
  scenes:
    - name: title
      path: scenes/title.scene.yaml
```

<!-- format: project#brief -->
### Game brief

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `brief.yaml` at the project's root | `version: 1` | `project.ParseBrief`, `project.EncodeBrief` | [Editor](editor.md#game-brief-and-project-rules-1026); schema `https://nsgo.games/schemas/brief.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/brief.v1.json
version: 1
pitch: 'A short, tense dungeon platformer: a knight with one sword and three hearts dives through five floors, each ending in a door that only opens once its lever is found.'
genre: [2D platformer, action]
tags: [dungeon, pixel-art]
platforms: [desktop, 'phones, touch', web]
artDirection: 16 px pixel art, 4-colour shading, cold stone with warm torch light. No outlines on tiles; 1 px dark outline on characters.
feel:
  summary: Snappy, forgiving jumps (coyote time). A first-time player clears floor 1 in under a minute and dies 2–4 times on floor 3.
  targets:
    - metric: median_time
      scene: floor_01
      summary: first-time player clears floor 1 in under a minute
      unit: s
      max: 60
    - metric: deaths
      scene: floor_03
      summary: 2–4 deaths on floor 3
      min: 2
      max: 4
assets:
  art:
    pixelGrid: 16
    maxColors: 4
    outlineColors: 1
  audio:
    targetLoudnessDB: -14
```

The brief's art direction is also the shared style anchor for editor asset generation. Generated image and sound prompts append the deterministic style summary before the kind-specific framing constraint, so separate generator calls retain the same direction. Reference-byte integrations can use `editor.AssetReferenceHash` to record the lowercase SHA-256 digest of the exact bytes submitted.

<!-- format: project#assets-plan -->
### Assets plan

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `assets.plan.yaml` at the project's root | `version: 1` | `project.ParseAssetsPlan`, `project.EncodeAssetsPlan`, `project.UpdateAssetsPlanItem` | Approval-scoped batches of pending image, sound, model and animation work; schema `https://nsgo.games/schemas/assets-plan.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/assets-plan.v1.json
version: 1
batches:
  - id: characters
    approval: ana
    approvalState: approved
    assets:
      - id: hero
        kind: model
        target: art/hero.glb
        priority: high
        placeholder: art/hero-placeholder.png
        notes: full-body rig
        status: placeholder
        generator: editor mesh-gen
        maxRetries: 2
        attempts: 1
      - id: crate
        kind: texture
        target: art/crate.png
        priority: low
        generator: kiln texwood -seed 3
```

`assets.plan.yaml` batches may carry `approvalState`: `pending`, `approved` or `rejected`. An omitted state means approved, as before the field existed. A tool runs a batch's generators that spend money only when the batch is approved, and the editor refuses to generate a target that an unapproved batch plans.

Asset items may carry `status` (`planned`, `placeholder`, `generating`, `picked`, or `imported`), `generator`, non-negative `maxRetries`, `attempts` and `reuse` counts, and a `fallbackReason`. `attempts` counts generator runs across runs of a tool, which adds one as it starts each run. It can be at most `maxRetries + 1`; an item that has used them all and is not `picked` or `imported` has given up. `fallbackReason` only explains why the placeholder ships.

`generator` is a command line whose first word names the tool that owns and runs it. The words after it split as a shell splits them, but no shell runs: quotes and backslashes group words, and unquoted `|`, `&`, `;`, `<`, `>`, `` ` ``, `$`, `(`, `)`, `*` and `?` are refused. `project.ParseAssetsPlanGenerator` parses a line, and the loader refuses any other first word.

| First word | Form | Runs it |
| --- | --- | --- |
| `kiln` | `kiln <command> [args...]` | `kiln plan -fulfil`, for kiln commands that reach no paid or network service |
| `editor` | `editor <server>`, naming one generator server from Settings > Tools | A person or agent in the editor, when the batch is approved |
| `plugin` | `plugin <plugin-id> [args...]` | Only the editor plugin with that id |

A tool skips items whose generator it does not own. `project.UpdateAssetsPlanItem` changes one item in place, keeping comments, key order and untouched values; picking a generated candidate in the editor uses it to mark the items that target the asset `picked`, in the same undoable step.

<!-- format: tooling/templatemeta -->
### Template manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `template.yaml` in a project template's directory, read by `game new` and the editor | `version: 1` | `templatemeta.Parse`, `templatemeta.Encode` | [Templates](templates.md#template-manifests); schema `https://nsgo.games/schemas/template.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/template.v1.json
version: 1
id: puzzle2d
title:
  en: Puzzle
  zh: 解谜
summary:
  en: 'A 2D grid puzzle: slide a spark to light every lamp'
genre: puzzle
dimension: 2d
orientation: portrait
players:
  min: 1
  max: 1
  local: true
inputs: [keyboard, touch]
platforms: [desktop, web, mobile]
controls:
  en: Arrow keys or swipes.
tags: [puzzle, grid]
```

<!-- format: editor#settings -->
### Editor settings

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Per-user `editor.yaml` under the user config directory (`editor.DefaultSettingsPath`), outside any project | `version: 1` or `version: 2` | `editor.ParseEditorSettings`, `editor.EncodeEditorSettings`, `editor.MigrateEditorSettings` | [Editor](editor.md#language-and-appearance-settings-921); schemas `https://nsgo.games/schemas/editor-settings.v1.json` and `https://nsgo.games/schemas/editor-settings.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/editor-settings.v1.json
version: 1
language: system
appearance: system
autoSave: true
viewportOverlays:
  - collision_shapes
  - connections
  - navigation
  - triggers
overlayLegend:
  - added
  - agent
  - changed
  - problem
  - removed
  - selection
shortcuts:
  view.frame: g
seenTips:
  - first_review.ask_selection
  - first_review.hold_b
  - first_review.keep_revert
agent:
  builtInProvider: Anthropic API
  builtInFormat: anthropic
  builtInEndpoint: http://127.0.0.1:8080/v1/messages
  builtInModel: local-main
  builtInFastModel: local-fast
  builtInCapabilities:
    local-fast:
      images: false
      toolCalls: true
  tools:
    game_delete_file: false
  mcpServers:
    - name: nsgo-game
      title: Running game · nsgo dev
      description: inspect and drive the live game
      command: go
      args:
        - tool
        - nsgo
        - mcp
      enabled: true
  weeklyRequestLimit: 300
  weeklySpendLimitUSD: 20
  privacy:
    sceneAndData: true
    viewportImages: true
    goSource: false
    artAndAudio: false
  approvedAutomations:
    - project: /home/you/games/dungeon-run
      sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
```

Version 2 adds `agent.generators` for MCP asset generator servers (`images`, `sound`, `textures`, `models`, `animation`, and `tiles`):

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/editor-settings.v2.json
version: 2
language: system
appearance: system
agent:
  generators:
    - name: mesh-gen
      kind: models
      command: mesh-gen-mcp
```

<!-- format: editor#agents -->
### Local agent table

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Per-user `agents.yaml` beside `editor.yaml` under the user config directory (`editor.DefaultAgentDefinitionsPath`), outside any project | `version: 1` | `editor.ParseAgentDefinitions`, `editor.EncodeAgentDefinitions` | [Editor](editor.md#local-agents-over-the-agent-client-protocol-1935) |

Each row of `agents` is one local agent: `id` (lowercase letters, digits, `-` and `_`), `label`, `bin` (an executable name or absolute path), `aliases` (other names matched against a connected MCP client's name), `adapter` (`acp`, `claude` or `codex`), `acp_args` (required for `acp`: the arguments that start the agent as an ACP server), `acp_fallbacks` (argument sets tried in order when the agent fails before its prompt is sent), `login_args`, `model_flag` (a flag that picks the model at launch) and `explicit_only` (when `true`, the composer runs the row only when a request names it and never tries it as the first installed agent). The rows are saved in the order they are written, which is the order the composer tries them in; a row whose `id` is a built-in row's replaces it, `explicit_only` included.

```yaml
version: 1
agents:
  - id: gemini
    label: Gemini CLI
    bin: /opt/gemini/bin/gemini
    aliases:
      - gemini-cli
    adapter: acp
    acp_args:
      - --acp
    acp_fallbacks:
      - - --experimental-acp
    model_flag: --model
  - id: goose
    label: Goose
    bin: goose
    adapter: acp
    acp_args:
      - acp
    login_args:
      - configure
    explicit_only: true
  - id: claude
    label: Claude Code
    bin: /usr/local/bin/claude
    adapter: claude
```

<!-- format: editor#permissions -->
### Editor MCP permissions

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `permissions.yaml` beside `game.yaml` (tracked in Git and shared across the team) | `version: 1` | `editor.ParsePermissions`, `editor.EncodePermissions` | [Editor](editor.md#permissions-and-mcp-enforcement-1010); schema `https://nsgo.games/schemas/permissions.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/permissions.v1.json
version: 1
profile: balanced
rules:
  - action: edit
    patterns:
      - scenes/**
      - prefabs/**
      - data/**
    decision: allow
  - action: run
    patterns:
      - game check
      - playtests
    decision: allow
  - action: edit
    patterns:
      - game.yaml
      - brief.yaml
    decision: ask
  - action: code
    patterns:
      - '**/*.go'
    decision: ask
  - action: create
    patterns:
      - '**'
    decision: ask
  - action: delete
    patterns:
      - '**'
    decision: deny
  - action: run
    patterns:
      - shell
    decision: deny
```

<!-- format: editor#thread -->
### Agent background task thread

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.nsgo/threads/<id>.thread.yaml` under a project root (default `default.thread.yaml`) | `version: 1` | `editor.ParseAgentThread`, `editor.EncodeAgentThread` | [Editor](editor.md#background-task-list-with-queued-and-parallel-agent-requests-1022) |

A task can store the selection from the moment it was sent. The optional lists `selectionIds` and `selectionNames` are in selection order, and `primarySelectionId` identifies the primary object. The pin belongs to the task's `scene`.

```yaml
version: 1
id: default
scene: scenes/level_01.scene.yaml
tasks:
  - id: task-1
    number: 1
    title: slime_02 jumps the gap at x 360
    source: you
    startMode: queue
    state: running
    scene: scenes/level_01.scene.yaml
    selectionIds:
      - slime_02
    selectionNames:
      - Slime 02
    primarySelectionId: slime_02
    stepSummary: placing the jump arc
    editingObjects:
      - slime_02
  - id: task-2
    number: 2
    title: Coin pickup sound a little higher
    source: you
    startMode: queue
    state: queued
    startsAfterTaskId: task-1
```

<!-- format: editor#automations -->
### Editor automations

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `automations.yaml` at the project's root beside `game.yaml` | `version: 1` | `editor.ParseAutomations`, `editor.EncodeAutomations` | [Editor](editor.md#agent-automations-1029); schema `https://nsgo.games/schemas/automations.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/automations.v1.json
version: 1
automations:
  - id: level-check
    name: A level file changes
    enabled: true
    trigger:
      event: file_changed
      glob: scenes/level_*.scene.yaml
    instruction: runs game check and 5 playtests, reports only problems
  - id: review-brief
    name: You keep a review
    enabled: true
    trigger:
      event: review_kept
    instruction: updates the brief's open questions if the change answers one
  - id: new-prefab-example
    name: A new prefab is added
    enabled: true
    trigger:
      event: file_added
      kind: prefab
    instruction: writes its example scene and a test
  - id: before-export-mobile
    name: Before export
    enabled: false
    trigger:
      event: before_export
    instruction: checks frame time and memory on a low-end phone profile
  - id: nightly-balance
    name: Every night
    enabled: false
    trigger:
      event: daily
      time: "02:00"
    instruction: plays all floors 50 times and leaves a balance report
```

<!-- format: editor#usage -->
### Editor agent usage

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.nsgo/usage.yaml` inside the open project (git-ignored, You only) | `version: 1` | `editor.ParseUsageFile`, `editor.EncodeUsageFile` | [Editor](editor.md#agent-pages-models-and-connections-tools-and-usage-and-privacy-1028-1030); schema `https://nsgo.games/schemas/usage.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/usage.v1.json
version: 1
prices:
  claude-sonnet-4-6:
    inputPerMTok: 3
    cachedInputPerMTok: 0.3
    outputPerMTok: 15
week:
  weekStart: "2026-11-23"
  requests: 4
  inputTokens: 12000
  cachedInputTokens: 36000
  outputTokens: 2400
  estimatedCostUSD: 0.0828
threads:
  thread-1:
    requests: 2
    inputTokens: 6000
    cachedInputTokens: 18000
    outputTokens: 1200
    estimatedCostUSD: 0.0414
automations:
  level-check:
    requests: 2
    inputTokens: 6000
    cachedInputTokens: 18000
    outputTokens: 1200
    estimatedCostUSD: 0.0414
    todayDate: "2026-11-26"
    todayRuns: 2
    queuedByCap: 1
turns:
  - id: turn-1
    threadId: thread-1
    model: claude-sonnet-4-6
    inputTokens: 6000
    cachedInputTokens: 18000
    outputTokens: 1200
    estimatedCostUSD: 0.0414
    recordedAt: "2026-11-26T10:00:00Z"
```
<!-- format: importsettings -->
### Import settings sidecar

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<asset>.import.yaml` beside an image, sound, font, model or plugin-owned source, such as `hero.png.import.yaml` | `version: 1` or `2` | `importsettings.Parse`, `importsettings.Encode` | [Command Line](cli.md#assets); schemas `https://nsgo.games/schemas/import.v1.json`, `https://nsgo.games/schemas/import.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v1.json
version: 1
image:
  filter: nearest
  slice:
    width: 16
    height: 16
    count: 6
  pivot:
    default: [0.5, 1]
    cells:
      - cell: 2
        pivot: [0.25, 0.75]
credit:
  author: Kenney
  license: CC0-1.0
  source: https://kenney.nl/assets/kenney-fonts
```

An image's `format` is any of `project.TextureFormats` (`rgba8`, `bc1`, `bc3`, `bc7`, `etc2`, `etc2-rgba`, `astc4x4`, `uastc`), `maxSize` is a longest side from 1 to 16384 pixels (0 keeps the size), and `targets` maps an export platform name to the `filter`, `format`, `maxSize`, `mipmaps` and `srgb` that replace the image's on that platform. A model may list `clips` (each source animation once, renamed or cut into named, non-overlapping frame `slices`, with a `loop` mode), an `fps`, `materials` mapping glTF material names to material files, and `skipNodes`. `Parse` refuses an unknown platform or format, an out-of-range size, an empty or overlapping slice, a clip name used twice and a material path outside the project. `scenemodel` applies `materials`, drawing each mapped glTF material with its material file; the other image and model fields are recorded and checked only: `game assets` and `scenemodel` do not apply them yet. Version 2 adds an optional `plugin` section (`importer: "<plugin>.<id>"` and sorted `settings`) for editor plugin asset importers; version 1 sidecars remain unchanged and refuse `plugin`:

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v2.json
version: 2
plugin:
  importer: skelkit.skeleton
  settings:
    premultiplied: true
    scale: 0.5
```

<!-- format: importsettings#source -->
### Generated asset source sidecar

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<asset>.source.yaml` beside a generated asset, such as `slime_frost.png.source.yaml` | `version: 1` or `version: 2` | `importsettings.ParseAssetSource`, `importsettings.EncodeAssetSource`, `importsettings.MigrateAssetSource` | [Editor](editor.md); schemas `https://nsgo.games/schemas/source.v1.json` and `https://nsgo.games/schemas/source.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/source.v2.json
version: 2
kind: animation
files:
  - slime_frost.png
  - slime_frost.json
generator: pixel-gen
model: pixflux-1
prompt: ice slime, 16 px pixel art, 4-colour shading, 1 px dark outline, facing right
seed: 81515
references:
  - art/characters/slime.png
  - brief.yaml#art
license: pixellab-commercial-1.2
commercialUse: true
approvedBy: kim
sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
derivedFrom:
  asset: art/characters/slime.png
  sha256: fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210
```

Version 2 validates `kind` against the six generator families (`images`, `sound`, `textures`, `models`, `animation`, `tiles`) and requires `files` entries to be clean, unique project-relative paths; version 1 sidecars remain readable and can be upgraded with `MigrateAssetSource`. `sha256` identifies the picked primary asset, while `derivedFrom` identifies the parent candidate bytes when a variation or refinement was made. Secondary files listed in `files` take the sidecar's license and have no hash of their own, so the release license check does not detect a secondary file replaced or edited after Pick. Picking another candidate for the same target removes the earlier pick's secondary files that the new sidecar no longer lists, in the same undoable step.

<!-- format: tooling/refs -->
### Project index

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `game.index.yaml` beside `game.yaml`, kept by `game index`, `game mv` and the editor (merged by `nsgo-index` without line conflicts; recoverable via `game index -rebuild`) | `version: 1` | `refs.ParseIndex`, `refs.EncodeIndex`, `refs.ResolveIndexMerge` | [Stable references](project.md#stable-references) |

```yaml
# The stable IDs of this project's files, kept by game index, game mv and the editor. Keep it in version control.
version: 1
files:
  - path: art/hero.png
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
  - path: scenes/room.scene.yaml
    uid: scene00000001
```

<!-- format: tooling/library -->
### Library pack manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `pack.yaml` at the root of an asset or plugin pack | `version: 1` | `library.ParseManifest`, `library.EncodeManifest` | [Asset and Plugin Library](library.md); schema `https://nsgo.games/schemas/pack.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/pack.v1.json
version: 1
name: coins
kind: asset
packVersion: 1.0.0
description: A spinning coin.
license: CC0-1.0
files:
  - coin.png
autoload:
  resources:
    - name: coin
      path: coin.png
```

<!-- format: tooling/library#index -->
### Library index

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `index.yaml` at the root of a pack library | `version: 1` or `2` | `library.ParseIndex`, `library.EncodeIndex`, `library.PublishPack`, `library.PublishPlugin` (`game library publish`) | [Asset and Plugin Library](library.md); schemas `https://nsgo.games/schemas/library.v1.json` and `https://nsgo.games/schemas/library.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/library.v2.json
version: 2
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: Stone tiles.
    tags: [2d, tiles]
    license: CC0-1.0
    authors: [Jane Doe]
    source: b
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
plugins:
  - name: healthkit
    module: example.com/healthkit
    version: 1.2.0
    engine: '>=0.4.0 <0.5.0'
    description: Health component, ward panel and admit tool.
    tags: [gameplay, editor]
    license: MIT
    homepage: https://github.com/example/healthkit
    manifestSHA256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

Version 2 also adds `publishers`, each with an `id`, a `root` public key and an optional signed `revocations` list, and lets an entry carry `publisher`, `certificate`, `signature` and `review`; `game library sign` and `game library revoke` write them.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/library.v2.json
version: 2
publishers:
  - id: example
    root: ed25519:iojj3XQJ8ZX9UtstPLpdcspnCb8dlBIb83SIAbQPb1w=
    revocations: eyJib2R5IjoiZXlKbWIzSnRZWFFpT2pFc0luQjFZbXhwYzJobGNpSTZJbVY0WVcxd2JHVWlMQ0p6WlhGMVpXNWpaU0k2TVN3aWFYTnpkV1ZrUVhRaU9qRTNPVFl4TmprMk1EQXNJbXRsZVhNaU9sdGRMQ0prYVdkbGMzUnpJanBiSWpKak1qWmlORFppTmpobVptTTJPR1ptT1RsaU5EVXpZekZrTXpBME1UTTBNVE0wTWpKa056QTJORGd6WW1aaE1HWTVPR0UxWlRnNE5qSTJObVUzWVdVaVhYMD0iLCJzaWduZXIiOiIzNDc1MGY5OGJkNTlmY2ZjIiwic2lnbmF0dXJlIjoiOStBWWNFUUFsTkpZT2JxNW5nQ2IxcTZycDh3RG4zRS9Nb1VneDE2R0xWS29halpwYkFpRHFkUkM1dU15WlZnbWZQVHZMOXNpdC9qSytpemF2Sm1DRHc9PSJ9
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: Stone tiles.
    tags: [2d, tiles]
    license: CC0-1.0
    source: b
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
    publisher: example
    certificate: eyJib2R5IjoiZXlKbWIzSnRZWFFpT2pFc0luQjFZbXhwYzJobGNpSTZJbVY0WVcxd2JHVWlMQ0pyWlhraU9pSm5WR3d6UkhGb09VWXhPVmR2TVZKdGR6QjRLM3BOZFU1cGNFY3dOMnBsYVZobVdWQlhOQzlLY3pWUlBTSXNJbTV2ZEVKbFptOXlaU0k2TVRjNU5qQTRNekl3TUN3aWJtOTBRV1owWlhJaU9qRTROVGt5TkRFMk1EQjkiLCJzaWduZXIiOiIzNDc1MGY5OGJkNTlmY2ZjIiwic2lnbmF0dXJlIjoiaEZOejk0ZTkvVVBzWU5Ec2luZkxtWk5CODVlZEptaWsyNkZwS1hGdjQ1YWloV3Jjc2FoazhZdHVUVm0rU3NpNEVSelRiSTZ4bm1OdnhRTjJvUnJlQmc9PSJ9
    signature: eyJib2R5IjoiZXlKbWIzSnRZWFFpT2pFc0luQjFZbXhwYzJobGNpSTZJbVY0WVcxd2JHVWlMQ0p1WVcxbElqb2laSFZ1WjJWdmJpMTBhV3hsY3lJc0ltdHBibVFpT2lKaGMzTmxkQ0lzSW5CaFkydFdaWEp6YVc5dUlqb2lNUzR3TGpBaUxDSnphR0V5TlRZaU9pSTVaamcyWkRBNE1UZzROR00zWkRZMU9XRXlabVZoWVRCak5UVmhaREF4TldFelltWTBaakZpTW1Jd1lqZ3lNbU5rTVRWa05tTXhOV0l3WmpBd1lUQTRJaXdpYzJsbmJtVmtRWFFpT2pFM09UWXlOVFl3TURCOSIsInNpZ25lciI6IjZhMzgwM2Q1ZjA1OTkwMmEiLCJzaWduYXR1cmUiOiJXSVVvaFVIT0lwaksxSm52TDRrUTBtbEFpZStBaHVXU0FJT2VMcU0zaW1UaWJJcUFUQjBtSEdUaEtKUFU4clk4a3dDc3h0bUliNWFUNER5Tyt2L1VEUT09In0=
    review: community
```

<!-- format: tooling/library#trust -->
### Library trust state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.game/library-trust.yaml` in a project, written by `game library install` and the editor's library panel | `version: 1` | `library.ParseTrustState`, `library.EncodeTrustState` | [Asset and Plugin Library](library.md#signed-entries) |

```yaml
# Written by game library: the newest revocation list seen of each publisher root.
version: 1
revocations:
  - root: 34750f98bd59fcfc
    publisher: example
    sequence: 1
```

<!-- format: l10n -->
### Localized asset manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `assets.yaml` | `version: 1` | `l10n.ParseAssetManifest`, `l10n.EncodeAssetManifest` | [l10n](l10n.md) |

```yaml
version: 1
base_locale: en
assets:
  ui/title_banner.png:
    en: ui/title_banner.png
    zh-Hans: ui/title_banner.zh-Hans.png
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/intro.wav
groups:
  voice:
    - voice/intro.wav
```

<!-- format: l10n#strings -->
### Localization string table (YAML)

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| One `.yaml` file per locale, such as `locales/en.yaml` | `version: 1` | `l10n.ParseYAML`, `l10n.EncodeYAML`, `l10n.Catalog.LoadYAML` | [l10n](l10n.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
version: 1
locale: en
strings:
  hud.score: 'Score: {score}'
  menu.play: Play
  menu.quit: Quit
plurals:
  coins:
    zero: No coins
    one: '{count} coin'
    other: '{count} coins'
```

Templates in `strings` and `plurals` support plain `{name}` and styled `{name, style[, option]}` placeholders, inline `{n, plural, =0 {...} one {# ...} other {...}}`, `{g, select, ... other {...}}`, nesting, and same-locale `{@other.key}` references; syntax errors and reference cycles are refused on load with file, key, line, and column.

<!-- format: modding -->
### Mod manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `mod.yaml` at the root of a mod's directory | `manifestVersion: 1` or `manifestVersion: 2` | `modding.ParseManifest`, `modding.EncodeManifest` | [modding](modding.md); schemas `https://nsgo.games/schemas/mod.v1.json`, `https://nsgo.games/schemas/mod.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mod.v1.json
manifestVersion: 1
id: com.example.boss-rush
name: Boss Rush
version: 1.2.0
author: Example Studio
description: Spawns a slime every five seconds and shows a HUD badge while the rush runs.
entry: mod.tsx
gameVersion: '>=0.2.0'
capabilities: [readState, spawnEntity, emitEvent, ui]
```

Version 2 adds `optionalDependencies`, `conflicts`, `platforms`, and `contributes` (and allows content-only mods without `entry`):

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mod.v2.json
manifestVersion: 2
id: com.example.boss-rush
name: Boss Rush
version: 1.3.0
entry: mod.tsx
dependencies:
  com.example.core: ^1.0.0
optionalDependencies:
  com.example.music: '>=0.2.0'
conflicts:
  com.example.old-boss: '*'
platforms: [linux, macos, windows]
contributes:
  assets: assets
  scenes: scenes
  l10n: locales
  datatables: tables
```

<!-- format: modding#workshop -->
### Steam Workshop metadata

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `workshop.yaml` beside `mod.yaml` in a mod published to Steam Workshop | `version: 1` | `modding.ParseWorkshopMetadata`, `modding.EncodeWorkshopMetadata` | [modding](modding.md); schema `https://nsgo.games/schemas/workshop.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/workshop.v1.json
version: 1
appId: 480
publishedFileId: 1001
title: Boss Rush
description: Spawns a slime every five seconds.
tags: [gameplay, survival]
visibility: public
preview: preview.png
```

<!-- format: modding#modkit -->
### Mod kit surface

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `modkit.yaml` at the root of a game's generated mod kit | `version: 1` | `modding.ParseSurface`, `modding.EncodeSurface` | [modding](modding.md) |

```yaml
version: 1
game: Cave Run
gameId: dev.nsgo.game.examples.caverun
gameVersion: 0.1.0
capabilities: [readState, writeState, spawnEntity, emitEvent, ui, audio, storage]
events:
  - name: gem_collected
    doc: Fired when the explorer collects a gem.
    payload:
      - name: score
        type: number
      - name: value
        type: number
prefabs:
  - name: gem
    doc: Collectible cave gem.
state:
  - key: score
    type: number
    writable: true
    default: 0
    doc: Current run score.
sounds:
  - name: gem
    doc: Gem pickup chime.
slots:
  - name: hud
    doc: In-game HUD overlay slot.
```

<!-- format: modding/modtest -->
### Mod test suite

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `mod.test.yaml` or `*.test.yaml` inside a mod directory | `version: 1` | `modtest.ParseSuite`, `modtest.EncodeSuite` | [modding](modding.md), [Modding Guide for Players](modding-for-players.md) |

```yaml
version: 1
name: Boss Rush sample mod
mod: .
gameVersion: 0.2.0
state:
  score: 250
cases:
  - name: spawns slime after five seconds
    steps:
      - step:
          count: 5
          dt: 1
      - emit:
          name: boss_defeated
          payload:
            name: King Slime
    expect:
      spawns:
        - prefab: slime
          x: 120
          "y": 80
      spawnCount: 1
      logs:
        - contains: 'Defeated: King Slime score: 250'
```

<!-- format: gameplugin/manifest -->
### Plugin manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `plugin.yaml` at the root of a Go plugin module | `manifestVersion: 1` | `manifest.Parse`, `manifest.ParseFS`, `manifest.Encode` | [Plugins](plugins.md) |

```yaml
manifestVersion: 1
name: healthkit
module: example.com/healthkit
description: Health component, ward panel and admit tool
license: MIT
authors: [Jane Doe]
repository: https://github.com/example/healthkit
engine: '>=0.4.0 <0.5.0'
api: 1
platforms: [all]
entries:
  runtime: example.com/healthkit/health
  editor: example.com/healthkit/healtheditor
  cli:
    - name: healthkit
      package: example.com/healthkit/cmd/game-healthkit
requires:
  example.com/navkit: ^0.3.0
conflicts: [example.com/oldhealth]
contributes:
  components: [health]
  editor:
    panels: [ward]
    tools: [admit]
    commands: [heal-all]
  agentTools: [plugin.healthkit.heal_all]
```

<!-- format: tooling/hotreload -->
### 3D shader material

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.material.yaml`, hot-reloaded in `game dev` | `version: 1` | `hotreload.ParseMaterial`, `hotreload.EncodeMaterial` | [render3d](render3d.md); schema `https://nsgo.games/schemas/material.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/material.v1.json
version: 1
name: Crate
shader: shaders/lit.wgsl
blend: opaque
cull: back
frontFace: ccw
depthCompare: less
scalars:
  roughness: 0.4
colors:
  tint: '#d9c6a5'
textures:
  albedo: textures/crate.png
```

<!-- format: voxel -->
### Voxel world

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.voxel.yaml` | `version: 1` | `voxel.Parse`, `voxel.Encode`, `voxel.LoadFS` | [voxel](voxel.md); schema `https://nsgo.games/schemas/voxel.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/voxel.v1.json
version: 1
name: hill
chunkSize: 4
voxelSize: 1
materials:
  - id: 0
    path: hill.materials/0.material.yaml
palette:
  - id: 1
    name: stone
    color: '#8a8a8a'
chunks:
  - x: 0
    "y": 0
    z: 0
    runs:
      - 1*4
      - 0*60
```

<!-- format: world3d#gridmap -->
### 3D grid map

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.gridmap.yaml` | `version: 1` | `world3d.ParseGridMap`, `world3d.EncodeGridMap`, `world3d.LoadGridMapFS` | [world3d](world3d.md); schema `https://nsgo.games/schemas/gridmap.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/gridmap.v1.json
version: 1
name: Stone Keep
cellSize:
  - 2
  - 2
  - 2
meshLibrary: models/dungeon_tiles.gltf
boxes:
  - min:
      - 0
      - 0
      - 0
    max:
      - 4
      - 0
      - 4
    tile: stone_floor
cells:
  - at:
      - 0
      - 1
      - 0
    tile: stone_pillar
  - at:
      - 4
      - 1
      - 0
    tile: stone_pillar
    orientation: 1
```

<!-- format: world3d#terrain -->
### Terrain definition

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.terrain.yaml` | `version: 1` | `world3d.ParseTerrain`, `world3d.EncodeTerrain`, `world3d.LoadTerrainFS` | [world3d](world3d.md); schema `https://nsgo.games/schemas/terrain.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/terrain.v1.json
version: 1
name: Alpine Valley
heightmap: terrain/alpine_height.png
cellSize: 2
heightScale: 40
splatMaps:
  - terrain/alpine_splat0.png
heightBlendContrast: 0.65
triplanar:
  enabled: true
  slopeThreshold: 0.7
  slopeBlend: 0.15
  sharpness: 4
  scale: 0.25
layers:
  - name: grass
    albedo: textures/grass_albedo.png
    normal: textures/grass_normal.png
    height: textures/grass_height.png
    roughness: 0.85
    uvScale:
      - 16
      - 16
  - name: dirt
    albedo: textures/dirt_albedo.png
    normal: textures/dirt_normal.png
    height: textures/dirt_height.png
    roughness: 0.9
    uvScale:
      - 12
      - 12
    heightBias: -0.05
  - name: rock
    albedo: textures/rock_albedo.png
    normal: textures/rock_normal.png
    height: textures/rock_height.png
    roughness: 0.8
    uvScale:
      - 8
      - 8
    heightBias: 0.1
  - name: snow
    albedo: textures/snow_albedo.png
    normal: textures/snow_normal.png
    roughness: 0.5
    uvScale:
      - 10
      - 10
    heightBias: 0.05
```

<!-- format: world3d#foliage -->
### 3D foliage layers

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.foliage.yaml` | `version: 1` | `world3d.ParseFoliage`, `world3d.EncodeFoliage`, `world3d.LoadFoliageFS` | [world3d](world3d.md); schema `https://nsgo.games/schemas/foliage.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/foliage.v1.json
version: 1
name: Alpine Meadow
terrain: terrain/alpine.terrain.yaml
layers:
  - name: grass
    mesh: models/grass_clump.glb
    material: materials/grass.material.yaml
    density: 1.5
    minScale: 0.8
    maxScale: 1.3
    alignToNormal: 0.6
    maxSlopeDeg: 35
    baseMaxDistance: 80
    seed: 42
  - name: pine_tree
    mesh: models/pine_tree.glb
    densityMap: terrain/forest_density.png
    spacing: 4
    minScale: 0.85
    maxScale: 1.25
    maxSlopeDeg: 28
    minHeight: 2
    maxHeight: 32
    baseMaxDistance: 160
    boundingRadius: 3.5
    seed: 108
```

<!-- format: tooling/storecapture -->
### Store screenshot plan

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `store/capture.yaml`, read by `go tool game capture` | `version: 1` | `storecapture.Decode`, `storecapture.LoadFile`, `Plan.Encode` | [Store screenshot plan](shipping.md#store-screenshot-plan) |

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

## Scenes, resources and animation

<!-- format: sceneformat -->
### Scene

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.scene.yaml`, such as `scenes/cave_room.scene.yaml` | `version: 1`, `version: 2` (instancing, inheritance, glTF models, particle emitters, layered tilemaps, LDtk levels), `version: 3` (parallax and repeating layers, tilemap offsets), or `version: 4` (3D lights with `lightMask`/`shadowMask`, opt-in glTF `modelLights`, scene environment, 3D cameras, reflection probes, light probe grids, local fog volumes, smoke/fire fluid domains via `smokeDomain`, XPBD soft bodies via `softBody3d`, 3D terrains, per-object `castShadow`, `rayVisibility`, `holdout`, `shadowCatcher`, `layers`, `visibilityRange`, `skipOcclusion`, `extraCullMargin`, `deform`, automatic envelope `skin` on `mesh`, `model`/`modelMesh`/`modelNode` or root `csg`, per-object `array` mesh or model repetition, `sprite.ignorePivot`, and isometric, staggered or hexagonal inline tilemaps via `orientation`, `staggerAxis`, `staggerIndex` and `hexSideLength`); built-in physics components `version: 1`; built-in 2D lighting components `version: 1`; built-in 2D navigation region component `version: 1`; built-in virtual camera components `vcam` / `vcam_trigger` `version: 1`; built-in 2D sprite components `tiling_sprite` / `nineslice` `version: 1`; typed component fields include `FieldObject`, `FieldScene`, `FieldResource` (with `ResourceKind`), and `FieldColor` (CSS color) | `sceneformat.Parse`, `sceneformat.Encode` | [Editor & Scene Format](editor.md); schemas `https://nsgo.games/schemas/scene.v1.json`, `scene.v2.json`, `scene.v3.json` and `scene.v4.json` (with `ObjectRef`, `SceneRef` and `ResourceRef` definitions) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Cave Room
virtualWidth: 320
virtualHeight: 180
layers:
  - name: actors
    space: world
    order: 10
    objects:
      - id: hero
        x: 48
        "y": 40
        sprite:
          atlas: actors
          frame: hero
```

Optional `camera.follow` configures a `tilemap.CameraRig` (`offsetX`, `offsetY`, `deadZone` with view-fraction `left`/`right`/`top`/`bottom` margins where `left+right <= 1` and `top+bottom <= 1`, `lookAheadX`/`lookAheadY`, `maxLookAhead`, `positionSpeed`, `rotationSpeed`, `zoomSpeed`, `limitSpeed`, `followRotation`), and optional `camera.shake` configures trauma shake (`maxOffset`, `maxRoll`, `frequency`, `decay`, `seed`); both are omitted when unset and instantiated by `BuiltScene.NewCamera` and `BuiltScene.NewCameraRig`.

<!-- format: gameui/gamewidget -->
### Game UI screen

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.screen.yaml`, such as `screens/hud.screen.yaml` and `screens/pause.screen.yaml` | `version: 1` or `version: 2` | `gameui.ParseScreen`, `gameui.EncodeScreen`, `gameui.LoadScreenFS`, `gameui.ResolveScreen`, `gameui.BuildScreen` | [gameui](gameui.md); schemas `https://nsgo.games/schemas/screen.v1.json` and `https://nsgo.games/schemas/screen.v2.json` |

Optional top-level `orientation` (`any` by default, `landscape`, or `portrait`) narrows which reference device profiles `gameui.CheckScreen` and `game check` lay the screen out on.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    anchor: top_left
    offset:
      x: 12
      "y": 12
    spacing: 4
    children:
      - id: hearts
        type: sprite_row
        width: 52
        height: 14
        sprite: art/ui/heart.png
        spriteCount: 3
      - id: coins
        type: label
        sizeMode: fit_text
        height: 16
        textKey: hud.coins
  - id: touch
    type: container
    deviceClasses:
      - phone
      - tablet
    children:
      - id: jump
        type: touch_button
        anchor: bottom_right
        offset:
          x: 24
          "y": 28
        width: 52
        height: 52
        textKey: hud.jump
        touchHitSize: 64
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: controls
designWidth: 640
designHeight: 360
nodes:
  - id: hint
    type: prompt
    anchor: bottom_left
    spacing: 4
    action: jump
    label: hud.jump
  - id: shortcuts
    type: action_bar
    anchor: bottom_right
    spacing: 12
    actions:
      - pause
      - jump
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: title
    type: label
    anchor: top_center
    offset:
      "y": 24
    width: 240
    height: 36
    textKey: reward.title
    alpha: 0
    scaleX: 0.5
    scaleY: 0.5
    pivot:
      x: 0.5
      "y": 0.5
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v2.json
version: 2
name: title
designWidth: 640
designHeight: 360
nodes:
  - id: menu
    type: vbox
    anchor: center
    spacing: 12
    children:
      - id: play
        screen: screens/parts/big_button.screen.yaml
        overrides:
          frame:
            width: 180
          label:
            textKey: menu.play
            background: '#2d6a4f'
      - id: quit
        screen: screens/parts/big_button.screen.yaml
        overrides:
          label:
            textKey: menu.quit
            focusOrder: 2
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: mail
designWidth: 640
designHeight: 360
animations:
  mail_read: anims/mail_read.animation.yaml
nodes:
  - id: mail_row
    type: hbox
    anchor: center
    width: 360
    height: 44
    states:
      read:
        default: unread
        transition: mail_read
        values:
          read:
            dot:
              visible: false
            title:
              textColor: '#8a8a8a'
          unread: {}
      reward:
        default: unclaimed
        values:
          claimed:
            claim_button:
              visible: false
            claimed_tag:
              visible: true
          unclaimed:
            claimed_tag:
              visible: false
    children:
      - id: dot
        type: color_rect
        width: 8
        height: 8
        background: '#f5b82e'
      - id: title
        type: label
        width: 180
        height: 20
        textKey: mail.welcome.title
      - id: claim_button
        type: button
        width: 76
        height: 24
        textKey: mail.claim
      - id: claimed_tag
        type: label
        width: 76
        height: 20
        textKey: mail.claimed
```

<!-- format: gameui/gamewidget#credits -->
### Credits

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `credits.yaml`, embedded beside the game's assets | `version: 1` | `gameui.ParseCreditsFile`, `gameui.MarshalCreditsFile` | [gameui](gameui.md#credits-resources); schema `https://nsgo.games/schemas/credits.v1.json` |

`team` and `entries` keep the order they are written in; `Credits.Sorted` returns the entries by name for display.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/credits.v1.json
version: 1
title: Cave Run
appVersion: 1.2.3
build: "42"
team:
  - name: Ada
    role: Design
  - name: Lin
    role: Programming
entries:
  - name: Kenney Pixel Font
    author: Kenney
    license: CC0-1.0
    url: https://kenney.nl/assets/kenney-fonts
  - name: go.yaml.in/yaml/v3
    license: MIT
```

<!-- format: input#touch -->
### Touch control layout

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.touch.yaml`, such as Cave Run's `controls.touch.yaml`, and a player's edited layout in a key of `core.Storage` | `version: 1` | `input.ParseTouchLayout`, `input.EncodeTouchLayout`, `input.TouchControls.Save`, `input.TouchControls.Load` | [input](input.md#on-screen-touch-controls); schema `https://nsgo.games/schemas/touchlayout.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/touchlayout.v1.json
version: 1
reference: {width: 844, height: 390}
maxScale: 1.5
idleAfter: 4s
idleAlpha: 0.45
controls:
  - id: move
    kind: dpad
    anchor: bottomLeft
    offset: {x: 28, "y": 24}
    size: {width: 150, height: 150}
    label: Move
    ways: 8
    left: left
    right: right
  - id: jump
    kind: button
    anchor: bottomRight
    offset: {x: 36, "y": 32}
    size: {width: 110, height: 110}
    label: Jump
    action: jump
    text: JUMP
```

<!-- format: input#glyphs -->
### Glyph sets

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A YAML file the game loads to map device families and input tokens to button prompts | `version: 1` | `input.ParseGlyphSet`, `input.EncodeGlyphSet` | [input](input.md#glyph-sets-and-prompts) |

```yaml
version: 1
devices:
  keyboard:
    Space:
      label: '[Space]'
      icon: key_space
      glyph: Space
  xbox:
    south:
      label: '[A]'
      icon: gamepad_xbox_a
      glyph: A
```

<!-- format: input#rumble -->
### Rumble patterns

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.rumble.yaml`, a controller rumble pattern authored beside its sound | `version: 1` | `input.ParseRumblePattern`, `input.LoadRumblePatternFS`, `input.EncodeRumblePattern` | [input](input.md#haptic-feedback); Schema at `https://nsgo.games/schemas/rumble.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/rumble.v1.json
version: 1
steps:
  - {low: 1, high: 0.8, ms: 100}
  - {ms: 70}
  - {low: 0.45, high: 0.3, ms: 140}
```

<!-- format: sceneformat#conflict -->
### Scene merge conflict report

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Written by `game merge` (overwriting the unmerged `*.scene.yaml` or keyed YAML file, or `-conflict-out`) when a three-way scene (`nsgo-scene`) or keyed YAML (`nsgo-yaml`) merge has conflicts; `scope` accepts `scene`, `layer`, `object`, `connection`, `tilemap`, `override`, `layerOverride`, `document`, `entry`, and `item` | `version: 1` | `sceneformat.ParseConflict`, `sceneformat.EncodeConflict` | [Editor & Scene Format](editor.md#merging-scene-files-in-git-1058), [Command Line](cli.md#merge) |

```yaml
version: 1
path: scenes/level_01.scene.yaml
merged:
  - scope: object
    target: slime_03
    side: ours
    action: added
conflicts:
  - kind: field
    scope: object
    layer: actors
    object: door
    field: x
    base: 584
    ours: 560
    theirs: 600
  - kind: delete-modify
    scope: object
    layer: actors
    object: slime_02
    message: modified on ours, deleted on theirs
    base:
      id: slime_02
      x: 240
      "y": 280
    ours:
      components:
        patrol:
          speed: 30
      id: slime_02
      x: 240
      "y": 280
    theirs: null
```
<!-- format: pathfind3d/navbake3d -->
### 3D navigation meshes

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.navmesh.yaml`, such as `levels/level1.navmesh.yaml`, which a scene's `navMesh` names | `version: 1` | `navbake3d.Parse`, `navbake3d.Encode`; baked by `game navmesh` | [navbake3d](navbake3d.md) |

```yaml
version: 1
settings:
  cellSize: 0.3
  cellHeight: 0.2
  minRegionArea: 1
  maxEdgeLength: 12
  maxSimplificationError: 0.4
  maxVertsPerPoly: 6
  detailSampleDistance: 1.8
  detailSampleMaxError: 0.2
  layerMask: 4294967295
meshes:
  - agent:
      name: humanoid
      radius: 0.6
      height: 2
      maxSlope: 45
      maxClimb: 0.9
    vertices:
      - [0, 0, 0]
      - [0, 0, 4]
      - [4, 1, 4]
      - [4, 1, 0]
      - [8, 1, 4]
      - [8, 1, 0]
    polygons:
      - vertices: [0, 1, 2, 3]
        detail:
          - [2, 0.75, 2]
        triangles:
          - [0, 1, 4]
          - [1, 2, 4]
          - [2, 3, 4]
          - [3, 0, 4]
      - vertices: [3, 2, 4, 5]
        triangles:
          - [0, 1, 2]
          - [0, 2, 3]
```

<!-- format: render3d#lightprobes -->
### Baked light probe grids

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.probes.yaml`, such as `probes/room.probes.yaml`, which a scene object's `lightProbeGrid.data` names | `version: 1` | `render3d.ParseLightProbeGrid`, `render3d.EncodeLightProbeGrid`, `render3d.LoadLightProbeGridFS` | [render3d](render3d.md); schema `https://nsgo.games/schemas/lightprobes.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/lightprobes.v1.json
version: 1
boundsMin: [-4, 0, -4]
boundsMax: [4, 4, 4]
counts: [2, 1, 1]
probes:
  - sh:
      - [0.5, 0.4, 0.3]
      - [0.1, 0.05, 0]
      - [0, 0, 0]
      - [0.15, 0.02, 0.02]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
  - sh:
      - [0.3, 0.4, 0.5]
      - [0.05, 0.05, 0.1]
      - [0, 0, 0]
      - [-0.02, 0.02, 0.15]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
```

<!-- format: render3d#lightmaps -->
### Baked lightmap sidecars

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.lightmaps.yaml`, such as `scenes/room.lightmaps.yaml`, beside a scene or named by `SceneDoc.Lightmaps` | `version: 1` | `render3d.ParseLightmapSidecar`, `render3d.EncodeLightmapSidecar`, `render3d.LoadLightmapSidecarFS`; written by `game bake lightmaps` (`render3d/lightbake.BakeScene`) | [render3d](render3d.md); schema `https://nsgo.games/schemas/lightmaps.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/lightmaps.v1.json
version: 1
sceneHash: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
probeGrid: scenes/room.probes.yaml
atlases:
  - id: atlas0
    path: scenes/room.lightmap_0.png
    width: 256
    height: 256
    encoding: rgbm
    rgbmMaxRange: 8
objects:
  - object: floor
    atlas: atlas0
    scale: [0.5, 0.5]
    offset: [0, 0]
    intensity: 1
    uv2:
      source: bin
      buffer: scenes/room.uv2.bin
      vertexCount: 4
  - object: wall
    atlas: atlas0
    scale: [0.5, 0.5]
    offset: [0.5, 0]
    intensity: 1
    uv2:
      source: texcoord1
```

<!-- format: render3d#shadergraph -->
### Declarative shader graphs

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.shadergraph.yaml`, such as `materials/snow_sway.shadergraph.yaml` | `version: 1` | `render3d.ParseShaderGraph`, `render3d.EncodeShaderGraph`, `render3d.LoadShaderGraphFS`; compiled by `ShaderGraph.Compile` and `render3d.NewNodeMaterial` | [render3d](render3d.md#declarative-shader-graph-shadergraph-nodematerial); schema `https://nsgo.games/schemas/shadergraph.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/shadergraph.v1.json
version: 1
name: snow-blend
outputMode: pbr
alphaMode: opaque
vertexOffsetSpace: object
params:
  - name: rockColor
    type: vec3
    default: [0.18, 0.14, 0.1]
  - name: snowColor
    type: vec3
    default: [0.92, 0.95, 1]
nodes:
  - id: wpos
    kind: worldPosition
  - id: split_pos
    kind: split
  - id: p_rock
    kind: param
    param: rockColor
  - id: p_snow
    kind: param
    param: snowColor
  - id: snow_mask
    kind: smoothstep
    inputs:
      edge0: [0]
      edge1: [0.4]
  - id: albedo_mix
    kind: mix
  - id: out
    kind: outputPBR
edges:
  - fromNode: wpos
    fromSocket: out
    toNode: split_pos
    toSocket: in
  - fromNode: split_pos
    fromSocket: "y"
    toNode: snow_mask
    toSocket: x
  - fromNode: p_rock
    fromSocket: out
    toNode: albedo_mix
    toSocket: a
  - fromNode: p_snow
    fromSocket: out
    toNode: albedo_mix
    toSocket: b
  - fromNode: snow_mask
    fromSocket: out
    toNode: albedo_mix
    toSocket: t
  - fromNode: albedo_mix
    fromSocket: out
    toNode: out
    toSocket: albedo
```

<!-- format: render3d#pipelines -->
### Pipeline variant manifests

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.pipelines.yaml`, such as `scenes/level.pipelines.yaml` | `version: 1` | `render3d.ParsePipelineManifest`, `render3d.EncodePipelineManifest`, `render3d.LoadPipelineManifest`, `render3d.LoadPipelineManifestFS`, `render3d.SavePipelineManifest`; derived by `scenemodel.DerivePipelineManifest` / `game assets pipelines` and pre-warmed by `scenemodel.Renderer.NewPrewarmer` | [render3d](render3d.md#persistent-pipeline-cache-and-pre-warming); schema `https://nsgo.games/schemas/pipelines.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/pipelines.v1.json
version: 1
appKey: 1.0.0+build42
variants:
  - kind: mesh
    shading: lit
    vertexAttributes:
      - tangents
    blend: opaque
    cull: back
    frontFace: ccw
    depthWrite: true
    depthCompare: less
    sampleCount: 1
    colorFormat: RGBA8Unorm
    depthFormat: Depth24Plus
  - kind: transmission
    shading: lit
    materialFeatures:
      - transmission
    blend: opaque
    cull: back
    frontFace: ccw
    depthWrite: true
    depthCompare: less
    sampleCount: 1
    colorFormat: RGBA8Unorm
    depthFormat: Depth24Plus
```

<!-- format: tilemap#tileset -->
### Tileset

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.tileset.yaml`, such as `tilesets/cave.tileset.yaml`, named by a scene's inline or layered tilemap (`tilesetFile`) | `version: 1`, or `version: 2` (physics layers with collision layers, masks, materials and surface velocity; navigation layers and per-tile navigation polygons; typed `customData` layers; `scenes` scene tiles; per-tile `data`, `ySortOriginY`, `animationSpeed`, `animationMode`, and `alternatives` with flip, `tint`, `z`, `ySortOriginY`, texture origin, and `weight`) | `tilemap.ParseTileset`, `tilemap.EncodeTileset`, `tilemap.LoadTilesetFS`; `Tilemap.AddTilesetDoc` builds it | [tilemap](tilemap.md#yaml-tilesets); schemas `https://nsgo.games/schemas/tileset.v1.json` and `tileset.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v1.json
version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
terrains:
  - name: rock
    mode: cardinal
tiles:
  - id: 0
    solid: true
    terrain: rock
  - id: 1
    solid: true
    properties:
      friction: 0.5
    terrain: rock
    neighbors: [east]
  - id: 2
    shapes:
      - kind: polygon
        points: [[0, 16], [16, 0], [16, 16]]
  - id: 4
    animation:
      - tile: 4
        duration: 200ms
      - tile: 5
        duration: 200ms
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v2.json
version: 2
name: dungeon_v2
tileWidth: 16
tileHeight: 16
image: tiles/dungeon.png
columns: 4
tileCount: 8
physicsLayers:
  - name: world
    layer: [world]
    mask: [player, enemy]
    material: materials/stone.physics.yaml
  - name: fence
    layer: [fence]
    mask: [enemy]
navigationLayers:
  - name: ground
    flags: 1
customData:
  - name: damage
    type: int
    default: 0
  - name: footstep
    type: string
    enum: [grass, stone, wood]
scenes:
  - id: 200
    scene: scenes/torch.scene.yaml
    displayFrame: torch_icon
tiles:
  - id: 0
    name: conveyor
    data:
      damage: 2
      footstep: stone
    alternatives:
      - alt: 1
        tint: '#a0c0ff'
        z: 1
        ySortOriginY: 12
    physics:
      world:
        shapes:
          - kind: rect
            width: 16
            height: 16
        velocityX: 60
        material: materials/ice.physics.yaml
    navigation:
      ground:
        polygon: [[0, 0], [16, 0], [16, 16], [0, 16]]
        area: 2
  - id: 1
    name: enemy_fence
    physics:
      fence:
        shapes:
          - kind: rect
            x: 4
            width: 8
            height: 16
```

<!-- format: resource -->
### Shared resource

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<name>.<type>.yaml`, such as `stone.material.yaml`; `type` is `material`, `curve`, `gradient`, `animation`, `theme`, `busLayout`, `physicsMaterial`, `animgraph`, `sound`, `music`, `labelStyle`, `soundBlend`, or a namespaced plugin kind `<plugin>.<name>` registered with `resource.RegisterKind` (`busLayout` effects also accept a `custom` arm backed by `sound.RegisterEffect`) | `version: 1` | `resource.Parse`, `resource.Encode` | [resource](resources.md); schema `https://nsgo.games/schemas/resource.v1.json` (built-in kinds) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: material
version: 1
uid: mat0000000004
name: Stone
baseColor: '#8a8f99'
texture: textures/stone.png
opacity: 0.75
blend: multiply
roughness: 0.9
```

Material resources also accept `clearcoat` and `clearcoatRoughness` (both finite in `[0, 1]`, defaulting to `0`, refused alongside `shader`) for a `KHR_materials_clearcoat` layer over the metallic-roughness base, shaded by `scenemodel.Renderer` on lit parts (ignored on lightmapped and transmissive parts). They also accept a `sheen` block (`color`, `strength` and `roughness`, as `KHR_materials_sheen`) and a `subsurface` block (`amount`, `color` and `radius`, as `KHR_materials_diffuse_transmission` and `KHR_materials_volume`), both refused alongside `shader`, as are the `bevel` (`radius`, `samples`) and `ambientOcclusion` (`radius`, `strength`, `color`, `samples`) blocks that only path-traced renders read ([Resources](resources.md#material)).

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: curve
version: 1
name: Jump height
keys:
  - time: 0
    value: 0
    interp: smooth
  - time: 0.5
    value: 1
  - time: 1
    value: 0
    interp: step
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animation
version: 1
name: Hero walk
length: 0.4
loop: true
tracks:
  - property: sprite.frame
    frames:
      - time: 0
        frame: hero_walk_0
      - time: 0.1
        frame: hero_walk_1
      - time: 0.2
        frame: hero_walk_2
      - time: 0.3
        frame: hero_walk_3
events:
  - time: 0.1
    name: footstep
  - time: 0.3
    name: footstep
```

Animation tracks may also key RGBA colors via `colors` (`time`, CSS `color`, optional `interp`) for object `tint` or registered `FieldColor` component fields, and numeric `keys` may use `interp: bezier` with per-key `[dt, dv]` `in` and `out` handles kept monotonic in time. Events accept optional scalar-only `args`, and clips accept timed `sounds` (`time`, `sound`) and nested `clips` (`time`, optional `target`, `clip`) lists.

When a timeline cutscene plays an animation on a scene object that carries a 3D `light`, the clip can key the light: numeric `keys` on `light.intensity`, `light.range` (world units, point and spot lights), `light.innerCone` and `light.outerCone` (half-angles in degrees, spot lights only), and `colors` on `light.color`. Blended values stay inside what the scene format accepts: intensity and range are kept non-negative, `outerCone` in (0, 90], and `innerCone` just below `outerCone` when keyed past it. A partial clip weight (`easeIn`, `easeOut`) mixes `light.color` in linear light. Like transforms, the light returns to its scene values on `Seek` back, `Reset`, and the end of a clip without `hold: true`. Loading the cutscene fails, naming the animation file, track and property, when a clip keys `light.*` on an object without a light, a cone on a non-spot light, `light.range` on a directional light, or an unknown `light.*` property.

When a timeline cutscene plays an animation on a 3D scene object with built geometry (`scenemodel.Built.Drawables`), the clip can key its surface per object: `colors` on `material.baseColor` (sRGB CSS color converted to linear light, its alpha multiplying the base alpha) and `material.emissive`, and numeric `keys` on `material.opacity` (`0` to `1`), `material.metallic` (`0` to `1`), `material.roughness` (`0` to `1`), `material.emissiveStrength` (`>= 0`, multiplying the emissive color), `material.uvOffsetX`, `material.uvOffsetY`, `material.uvScaleX`, `material.uvScaleY` (the texture coordinates' offset and scale), `material.uvRotation` (radians), and `alpha` (`0` to `1`). Opacity, `alpha` and `material.baseColor`'s alpha multiply `BaseColor.W`, switching an opaque part to `render3d.AlphaBlend` while effective alpha is below `1` and restoring its built `AlphaMode` and surface values on `Seek` back, `Reset`, and the end of a clip without `hold: true`. Each object owns its own `scenemodel.Part.Material` values (and lightmapped parts fork their GPU material on first edit), so animating one object never affects another that shares the same material file. Loading fails when a clip uses an unknown `material.*` property, mismatched track kind (`keys` vs `colors`), or out-of-range key values.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animgraph
version: 1
name: Hero
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
modifiers:
  - name: headLook
    lookAt:
      bone: Head
      maxYaw: 1.2
      maxPitch: 0.6
      smooth: 8
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: music
version: 1
name: Dungeon
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/drums.wav
      - music/lead.wav
    loop: true
  - name: sting
    source: music/sting.wav
    next: combat
transitions:
  - from: explore
    to: combat
    at: bar
    fadeOut: 0.5
    via: sting
  - from: '*'
    to: explore
    at: clipEnd
    fadeIn: 1
playlist:
  order: shuffle
  crossfade: 2
  seed: 9
```
<!-- format: animclip -->
### Sprite state machine

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.states.yaml`, such as `anim/knight.states.yaml` | `version: 1` | `animclip.ParseStateMachine`, `animclip.EncodeStateMachine` | [animclip](animclip.md#sprite-state-machines); schema `https://nsgo.games/schemas/states.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/states.v1.json
version: 1
name: Knight
entry: idle
parameters:
  - name: move.x
    type: float
  - name: velocity.y
    type: float
  - name: on_floor
    type: bool
    default: true
  - name: jump
    type: trigger
  - name: attack
    type: trigger
  - name: hurt
    type: trigger
states:
  - name: idle
    clip: anim/knight_idle.animation.yaml
    x: 40
    "y": 230
  - name: run
    clip: anim/knight_run.animation.yaml
    x: 330
    "y": 230
  - name: jump
    clip: anim/knight_jump.animation.yaml
    x: 190
    "y": 70
  - name: fall
    clip: anim/knight_fall.animation.yaml
    x: 430
    "y": 70
  - name: attack
    clip: anim/knight_attack.animation.yaml
    x: 190
    "y": 400
  - name: hurt
    clip: anim/knight_hurt.animation.yaml
    x: 430
    "y": 400
transitions:
  - from: idle
    to: run
    label: moving
    when: '|move.x| > 0.1'
  - from: run
    to: idle
    label: stopped
    when: '|move.x| <= 0.1'
  - from: idle
    to: jump
    label: jump pressed, on floor
    when: jump && on_floor
  - from: run
    to: jump
    label: jump pressed, on floor
    when: jump && on_floor
  - from: jump
    to: fall
    label: falling
    when: velocity.y > 0
  - from: fall
    to: run
    label: lands
    when: on_floor
  - from: idle
    to: attack
    label: attack pressed
    when: attack
  - from: run
    to: attack
    label: attack pressed
    when: attack
  - from: attack
    to: idle
    label: clip ends
    onEnd: true
  - from: '*'
    to: hurt
    label: took damage
    when: hurt
  - from: hurt
    to: idle
    label: clip ends
    onEnd: true
```

<!-- format: particles -->
### Particle emitter

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.particles.yaml` / `*.emitter.yaml` (or any `.yaml` file the game loads, such as `sparks.yaml`) | `version: 1` | `particles.UnmarshalConfigYAML`, `particles.MarshalConfigYAML`; the same fields as JSON with `UnmarshalConfigJSON` and `MarshalConfigJSON` | [particles](particles.md); schema `https://nsgo.games/schemas/particles.v1.json` |

```yaml
version: 1
space: local
shape:
  kind: circle
  radius: 6
rate: 45
maxParticles: 128
lifetimeMin: 300ms
lifetimeMax: 700ms
speedMin: 20
speedMax: 65
alphaCurve:
  - t: 0
    value: 1
  - t: 1
    value: 0
frameNames:
  - spark_0
```

A 3D emitter definition (`particles.UnmarshalConfig3DYAML`, `MarshalConfig3DYAML`) shares `version: 1` and adds 3D fields; `simulation` is `cpu` (the default) or `gpu`, which runs the effect in compute shaders where the device has them, `fallbackMaxParticles` replaces `maxParticles` whenever a `gpu` definition runs on the CPU (without compute, and in scenes, effects and cutscenes), and a `gpu` definition may not set the fields only the CPU simulator runs ([GPU simulation](particles.md#gpu-simulation-for-large-3d-effects)).

<!-- format: particles#effect -->
### Particle effect

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.effect.yaml` (or any `.yaml` file the game loads as an effect) | `version: 1` | `particles.UnmarshalEffectYAML`, `particles.MarshalEffectYAML` | [particles](particles.md#effect-files) |

```yaml
version: 1
emitters:
  - config:
      space: world
      shape:
        kind: circle
        radius: 6
      rate: 45
      lifetimeMin: 300ms
      lifetimeMax: 700ms
    duration: 200ms
  - file: fx/sparks.particles.yaml
    offsetX: 4
    offsetY: -2
    delay: 50ms
    minQuality: medium
params:
  speed:
    type: float
    float: 1.5
  tint:
    type: color
    color: "#ff8800ff"
```

<!-- format: particles#3d -->
### 3D particle emitter

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.particles3d.yaml` (or any `.yaml` file the game loads for a 3D emitter) | `version: 1` | `particles.UnmarshalConfig3DYAML`, `particles.MarshalConfig3DYAML`; the same fields as JSON with `UnmarshalConfig3DJSON` and `MarshalConfig3DJSON` | [particles](particles.md#3d-gpu-friendly-particles); schema `https://nsgo.games/schemas/particles3d.v1.json` |

```yaml
version: 1
position:
  y: 1
space: world
shape:
  kind: cone
  radius: 0.3
  angle: 0.4
billboard: stretched
blend: additive
rate: 250
maxParticles: 2048
lifetimeMin: 400ms
lifetimeMax: 900ms
gravity:
  y: -9.8
flipbook:
  columns: 4
  rows: 4
  fps: 16
  loop: true
colliders:
  - kind: plane
    normal:
      y: 1
    bounce: 0.6
    friction: 0.2
attractors:
  - kind: sphere
    position:
      y: 2
    radius: 5
    strength: 3
    attenuation: 1
turbulence:
  strength: 1.2
  scale: 0.8
  speed: 0.5
trail:
  mode: ribbon
  maxPoints: 16
  lifetime: 250ms
  width: 0.08
subEmitters:
  - mode: atCollision
    amount: 4
    config:
      space: world
      shape:
        kind: sphere
        radius: 0.1
      billboard: spherical
      blend: additive
      maxParticles: 512
drawPasses:
  - kind: quad
  - kind: trail
seed: 1377
```

<!-- format: skeletal -->
### Skeletal rig

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.skel.yaml` | `version: 1` | `skeletal.Load`, `skeletal.Encode` | [skeletal](skeletal.md); schema `https://nsgo.games/schemas/skeletal.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/skeletal.v1.json
version: 1
name: waver
bones:
  - {name: root}
  - {name: arm, parent: root, y: -14, length: 12}
slots:
  - {name: arm, bone: arm}
skins:
  default:
    arm: {frame: arm, originX: 3, originY: 2}
animations:
  wave:
    duration: 0.8
    loop: true
    bones:
      arm:
        rotate:
          - {time: 0, angle: 0.4}
          - {time: 0.4, angle: -0.4}
          - {time: 0.8, angle: 0.4}
```

<!-- format: cutscene -->
### Cutscene

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.cutscene.yaml` (or any `.yaml` file the game loads), such as `cutscenes/floor1_intro.cutscene.yaml` | `version: 1` (video), `version: 2` (video or timeline) | `cutscene.Parse`, `cutscene.Encode` | [cutscene](cutscene.md) |

```yaml
version: 1
source: asset:cutscenes/intro.mp4
group: cutscenes
skippable: true
skipAfter: 1.5s
fit: cover
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 12s
skippable: true
skipAfter: 1s
tracks:
  - id: camera
    name: Camera
    kind: camera
    clips:
      - id: cam1
        start: 0s
        duration: 1.6s
        easing: hold
        action: hold
        target: door
      - id: cam2
        start: 1.6s
        duration: 2.4s
        easing: easeInOut
        action: pan
        target: knight
      - id: cam3
        start: 4s
        duration: 8s
        action: follow
        target: knight
  - id: knight
    name: Knight
    kind: actor
    target: knight
    clips:
      - id: kn1
        start: 1s
        duration: 2.4s
        easing: easeOut
        action: walk
        fromX: 60
        toX: 220
        state: run
      - id: kn2
        start: 3.4s
        duration: 4.6s
        action: state
        state: idle
  - id: dialogue
    name: Dialogue
    kind: dialogue
    clips:
      - id: dl1
        start: 3.6s
        duration: 2.4s
        line: intro.knight.01
  - id: sfx
    name: Sound
    kind: sound
    group: sfx
    clips:
      - id: sx1
        start: 200ms
        duration: 600ms
        source: audio/door_slam.wav
  - id: music
    name: Music
    kind: music
    group: music
    clips:
      - id: mu1
        start: 2s
        duration: 10s
        source: audio/cellar_theme.ogg
        fadeIn: 2s
  - id: signals
    name: Signals
    kind: signal
    markers:
      - id: sig1
        at: 4.2s
        name: gate_open
        args:
          gate: north
        onSkip: fire
  - id: door_vis
    kind: activation
    target: door
    clips:
      - id: act1
        start: 4.2s
        duration: 7.8s
  - id: knight_wave
    kind: animation
    target: knight
    clips:
      - id: an1
        start: 5s
        duration: 2s
        animation: anims/knight_wave.anim.yaml
        easeIn: 200ms
        easeOut: 200ms
  - id: fx
    kind: control
    target: door
    clips:
      - id: fx1
        start: 4.2s
        duration: 2s
        particles: particles/sparks.particles.yaml
      - id: sub1
        start: 6.2s
        duration: 3s
        cutscene: cutscenes/door_reveal.cutscene.yaml
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 6s
blendOut: 800ms
skippable: true
tracks:
  - id: camera
    kind: camera
    clips:
      - id: open
        start: 0s
        duration: 2s
        action: shot
        target: hero
        pos: [0, 4, 12]
        offset: [0, 1.2, 0]
        fov: 52
      - id: sweep
        start: 2s
        duration: 4s
        easing: easeInOut
        action: dolly
        target: hero
        offset: [0, 1.2, 0]
        fov: 55
        path: cam_path
  - id: hero
    kind: actor
    target: hero
    clips:
      - id: approach
        start: 0s
        duration: 3s
        easing: easeOut
        action: move3d
        fromPos: [0, 0, 6]
        toPos: [0, 0, 0]
        state: run
        crossfade: 200ms
      - id: idle
        start: 3s
        duration: 3s
        action: state
        state: idle
        crossfade: 200ms
```

For a path-following 3D actor, `move3d` accepts `orient: yaw|level|tangent`; `yaw` is the default, `level` follows the full 3D tangent with world up, and `tangent` follows the rotation-minimizing frame and point tilt. A `dolly` clip accepts `orient: level|tangent`, with `level` as the default.

<!-- format: rooms -->
### Room map

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `castle.rooms.yaml` | `version: 1` | `rooms.Parse`, `rooms.Encode` | [rooms](rooms.md) |

```yaml
version: 1
transition:
  kind: slide
  duration: 300ms
rooms:
  - id: entrance
    x: 0
    "y": 0
    width: 320
    height: 180
  - id: hall
    x: 320
    "y": 0
    width: 640
    height: 180
    transition:
      kind: fade
      color: '#102030'
```

<!-- format: worldmap -->
### World map

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `castle.yaml` | `version: 1` | `worldmap.Parse`, `worldmap.Encode` | [worldmap](worldmap.md) |

```yaml
version: 1
rooms:
  - id: entrance
    name: Castle Gate
    x: 0
    "y": 0
    width: 320
    height: 180
    links: [hall]
  - id: hall
    name: Great Hall
    x: 320
    "y": 0
    width: 320
    height: 180
markers:
  - id: save-gate
    kind: save
    room: entrance
    x: 40
    "y": 90
    label: Gate shrine
```

<!-- format: cards -->
### Card board

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `board.yaml` | `version: 1` | `cards.ParseBoardDoc`, `cards.EncodeBoardDoc` | [cards](cards.md) |

```yaml
version: 1
card_size:
  w: 63
  h: 88
slots:
  - id: hand
    rect:
      x: 40
      "y": 400
      w: 560
      h: 120
    layout:
      fan:
        arc: 24
        sag: 14
```

<!-- format: cards/deck -->
### Card set

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` card-definition file the game loads, such as `cards/starter.yaml` | `version: 1` | `deck.ParseCardSet`, `deck.EncodeCardSet` | [cards](cards.md#deck-piles); schema `https://nsgo.games/schemas/cardset.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cardset.v1.json
version: 1
cards:
  - id: strike
    name: card.strike
    cost: 1
    type: attack
    rarity: starter
    target: one_enemy
    upgrade: strike_plus
    effects:
      - op: damage
        args:
          amount: 6
    art: art/strike.png
    text: Deal {amount} damage.
    flavor: card.strike.flavor
    attrs:
      artist: Ada
      faction: ironclad
  - id: strike_plus
    name: card.strike_plus
    cost: 1
    type: attack
    rarity: starter
    target: one_enemy
    effects:
      - op: damage
        args:
          amount: 9
    art: art/strike.png
    text: Deal {amount} damage.
```

## Game data

<!-- format: datatable -->
### Data table

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.yaml` or `.yml`, such as `weapons.yaml`; `.csv` and `.json` exports load too, without a version | `version: 1` | `datatable.LoadYAML`, `datatable.MarshalYAML`; `datatable.LoadFile` picks the reader by extension | [datatable](datatable.md); envelope schema `https://nsgo.games/schemas/datatable.v1.json`, and a schema generated per row type with `datatable.Schema` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/datatable.v1.json
version: 1
rows:
  - id: sword
    damage: 12
    cooldown: 400ms
    tags: [melee]
    craft: {tier: 1, kind: smithing}
    bonuses:
      - {stat: crit, value: 5}
      - {stat: parry, value: 2}
    stats: {attack: 12, speed: 3}
  - id: bow
    damage: 8
    cooldown: 1s
    tags: [ranged, two-handed]
    craft: {tier: 2, kind: fletching}
    bonuses:
      - {stat: range, value: 15}
    stats: {attack: 8, range: 15}
```

<!-- format: stats -->
### Stats

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `hero.yaml` | `version: 1` or `2` | `stats.Parse`, `stats.Encode` | [stats](stats.md); schemas `https://nsgo.games/schemas/stats.v1.json` and `https://nsgo.games/schemas/stats.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/stats.v2.json
version: 2
stats:
  - name: health
    base: 100
    min: 0
    max: 100
  - name: attack
    base: 12
effects:
  - name: poison
    kind: timed
    steps: 300
    period: 60
    grantTags:
      - status.debuff.poison
    stacking:
      limit: 3
      by: source
      onReapply: refresh
      period: keep
      onExpire: one
    modifiers:
      - stat: health
        op: add
        value: -5
  - name: berserk
    kind: timed
    steps: 300
    modifiers:
      - stat: attack
        op: mul
        value: 1.5
```

<!-- format: tags -->
### Gameplay tags

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `tags.yaml` | `version: 1` | `tags.Parse`, `tags.Encode` | [tags](tags.md) |

```yaml
version: 1
tags:
  - name: ability.fire
    description: Abilities that deal fire damage
  - name: ability.ice
  - name: status.debuff
    description: Harmful effects an enemy applies
  - name: status.debuff.stun
    description: Cannot act until it wears off
  - name: status.immune.stun
```

<!-- format: ability -->
### Ability set

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `hero.abilities.yaml` | `version: 1` or `2` | `ability.Parse`, `ability.Encode` | [ability](ability.md) |

```yaml
version: 2
abilities:
  - id: fireball
    name: ability.fireball
    action: cast
    costs:
      - resource: mana
        amount: 20
    cooldown: 2s
    castTime: 500ms
    tags: [ability.spell, ability.fire]
    requires:
      all:
        - status.grounded
    blockedBy:
      any:
        - status.debuff.stun
        - status.debuff.silence
    effects:
      - effect: burn
        to: target
      - effect: haste
        to: self
    params:
      basePower: 40
      scaling.int: 1.25
  - id: dash
    action: dash
    cooldown: 250ms
    charges: 3
    recharge: 4s
    tags: [ability.movement]
    cancels:
      any:
        - ability.spell
```

<!-- format: cues -->
### Gameplay cue set

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `cues.yaml` / `*.cues.yaml` (checked by `game check`) | `version: 1` | `cues.Parse`, `cues.Encode` | [cues](cues.md); schema `https://nsgo.games/schemas/cues.v1.json` |

```yaml
version: 1
cues:
  - tag: cue.hit.fire
    once: true
    particles:
      file: fx/hit.yaml
      attach: chest
      offset:
        x: 0.5
        "y": -1
      duration: 300ms
    sound:
      file: sfx/hit.yaml
    shake:
      amplitude: 0.5
      duration: 100ms
    flash:
      color: '#ff8800'
      duration: 50ms
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.yaml
    sound:
      file: sfx/burning.yaml
      loop: true
    animation: burning
```

<!-- format: inventory -->
### Item catalog

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `items.yaml` | `version: 1` (items) or `version: 2` (items with `renamed` and `retired`) | `inventory.Parse`, `inventory.Catalog.Encode` | [inventory](inventory.md); schemas `https://nsgo.games/schemas/inventory.v1.json`, `https://nsgo.games/schemas/inventory.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/inventory.v2.json
version: 2
renamed:
  rusty-sword: copper-sword
retired:
  - id: torch
    replacement: lantern
  - id: old-map
items:
  - id: copper-sword
    name: items.copper-sword.name
    equip: weapon
  - id: lantern
    name: items.lantern.name
```

<!-- format: inventory#recipes -->
### Crafting recipe book

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `recipes.yaml` | `version: 1` | `inventory.ParseRecipes`, `inventory.Book.Encode` | [inventory](inventory.md#crafting-recipes); schema `https://nsgo.games/schemas/recipes.v1.json` |

```yaml
version: 1
recipes:
  - id: iron-bar
    station: station.forge
    time: 5s
    unlock: blueprint.smelting
    inputs:
      - item: iron-ore
        count: 3
      - tag: item.fuel
    outputs:
      - item: iron-bar
```

<!-- format: inventory#queue -->
### Crafting queue state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a `save.Store` slot (JSON) or a YAML save file | `version: 1` | `inventory.Queue.Snapshot`, `inventory.Queue.Restore`, `inventory.QueueState.UnmarshalJSON`, `inventory.QueueState.UnmarshalYAML` | [inventory](inventory.md#crafting-queue) |

```json
{
  "version": 1,
  "nextId": 2,
  "pending": [
    {
      "id": "craft-1",
      "recipe": "iron-bar",
      "duration": "5s",
      "remaining": "3s",
      "refund": [
        {"item": "iron-ore", "count": 3},
        {"item": "coal", "count": 1}
      ],
      "outputs": [
        {"item": "iron-bar", "count": 1}
      ]
    }
  ]
}
```

<!-- format: quest -->
### Quest book

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `village.yaml` | `version: 1` (quests) or `version: 2` (quests with `renamed` and `retired`) | `quest.Parse`, `quest.Encode` | [quest](quest.md); schemas `https://nsgo.games/schemas/quest.v1.json`, `https://nsgo.games/schemas/quest.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/quest.v2.json
version: 2
renamed:
  quests:
    old-welcome: welcome
  objectives:
    - quest: welcome
      from: old-meet-elder
      to: meet-elder
retired:
  quests: [old-quest]
  objectives:
    - quest: welcome
      id: old-marker
      replacement: meet-elder
quests:
  - id: welcome
    title: quest.welcome.title
    autoStart: true
    objectives:
      - id: meet-elder
        kind: talk
        target: elder
  - id: herbs
    title: quest.herbs.title
    requires: [welcome]
    objectives:
      - id: moonleaf
        kind: collect
        target: moonleaf
        count: 4
    rewards:
      - kind: xp
        id: xp
        amount: 20
```

<!-- format: progression -->
### Level progression manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `levels.yaml` | `version: 1` | `progression.ParseManifest`, `progression.EncodeManifest` | [progression](progression.md); schema `https://nsgo.games/schemas/progression.v1.json` |

```yaml
version: 1
packs:
  - id: meadow
    name:
      en: Meadow
      zh: 草地
    levels:
      - id: meadow-1
        name:
          en: First Light
          zh: 初光
        file: levels/meadow-1.yaml
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: meadow-2
        file: levels/meadow-2.yaml
        unlock:
          after: [meadow-1]
```

<!-- format: progression#pack -->
### Level pack

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `pack.yaml` | `version: 1` | `progression.Parse`, `progression.Encode` | [progression](progression.md); schema `https://nsgo.games/schemas/progression-pack.v1.json` |

```yaml
version: 1
levels:
  - id: meadow-1
    stars: 3
  - id: meadow-2
    stars: 3
    unlockAt: 2
```

<!-- format: loot -->
### Loot tables

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `chest.yaml` | `version: 1` | `loot.Parse`, `loot.Encode` | [loot](loot.md); schema `https://nsgo.games/schemas/loot.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/loot.v1.json
version: 1
tables:
  - name: chest
    rolls:
      min: 1
      max: 3
    entries:
      - item: sword
        weight: 2.5
      - nothing: true
        weight: 6.5
```

<!-- format: spawn -->
### Spawn schedules

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.spawn.yaml` / `*.spawn.yml` (checked by `game check`) | `version: 1` | `spawn.Parse`, `spawn.LoadFS`, `(*spawn.Document).Encode` | [spawn](spawn.md); schema `https://nsgo.games/schemas/spawn.v1.json` |

```yaml
version: 1
maxLive: 40
points:
  gate:
    x: 40
    "y": -16
waves:
  - name: opening
    at: 1.5
    reward: power
    groups:
      - enemy: dart
        count: 5
        interval: 0.25
        spawnAt:
          kind: point
          name: gate
          step:
            x: 32
            "y": 0
curves:
  - name: endless
    budgets:
      golem: 4
    keyframes:
      - at: 0
        rate: 2
        mix:
          bat: 3
          slime: 1
        maxLive: 15
      - at: 300
        rate: 12
        mix:
          bat: 3
          golem: 1
        maxLive: 160
```

<!-- format: loot#pool -->
### Loot draft pools

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `upgrades.yaml` or `shop.yaml` | `version: 1` | `loot.ParsePool`, `loot.EncodePool` | [loot](loot.md#draft-pools) |

```yaml
version: 1
name: shop
levelName: level
rarityCurve:
  - at: 1
    weights:
      common: 80
      rare: 20
options:
  - id: knight
    weight: 1
    rarity: common
    copies: 22
  - id: mage
    weight: 1
    rarity: rare
    copies: 14
```

<!-- format: gametime -->
### Game calendar

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `calendar.yaml` | `version: 1` | `gametime.ParseCalendar`, `gametime.LoadCalendarFS`, `gametime.EncodeCalendar` | [gametime](gametime.md); schema `https://nsgo.games/schemas/calendar.v1.json` |

```yaml
version: 1
minutesPerHour: 60
hoursPerDay: 24
dayStartHour: 6
dayEndHour: 26
realPerGameMinute: 10s
seasons:
  - name: spring
    days: 28
  - name: summer
    days: 28
  - name: autumn
    days: 28
  - name: winter
    days: 28
weekdays: [mon, tue, wed, thu, fri, sat, sun]
```

<!-- format: gametime#schedules -->
### Daily schedules

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `schedules.yaml` | `version: 1` | `gametime.ParseSchedules`, `gametime.LoadSchedulesFS`, `gametime.EncodeSchedules` | [gametime](gametime.md); schema `https://nsgo.games/schemas/schedules.v1.json` |

```yaml
version: 1
actors:
  - actor: baker
    entries:
      - at: "06:00"
        place: home
        activity: wake
      - at: "08:00"
        days: [mon, tue, wed, thu, fri]
        place: bakery
        activity: open
      - at: "21:00"
        place: home
        activity: sleep
```

<!-- format: gametime#daynight -->
### Day-night lighting

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `daynight.yaml` | `version: 1` | `gametime.ParseDayNight`, `gametime.LoadDayNightFS`, `gametime.EncodeDayNight` | [gametime](gametime.md); schema `https://nsgo.games/schemas/daynight.v1.json` |

```yaml
version: 1
hoursPerDay: 24
stops:
  - hour: 0
    ambient: '#0d1633b8'
    sunColor: '#6b88cc'
    sunDirection: [0.25, -0.94, 0.22]
    intensity: 0.15
    ambientIntensity: 0.12
    fogColor: '#121a2b'
    fogDensity: 0.03
    skyZenith: '#050a1a'
    skyHorizon: '#1a2338'
    exposure: 2
    moonColor: '#9fb2e0'
    moonDirection: [-0.3, -0.9, 0.3]
    moonIntensity: 0.25
  - hour: 12
    ambient: '#ffffff00'
    sunColor: '#fff8eb'
    sunDirection: [0.08, -0.98, 0.18]
    intensity: 1.35
    ambientIntensity: 0.45
    fogColor: '#b8c8d8'
    fogDensity: 0.005
    skyZenith: '#3a6fd8'
    skyHorizon: '#bcd6f2'
    exposure: 1
    moonDirection: [0.3, -0.9, -0.3]
    moonIntensity: 0
```

<!-- format: farming -->
### Crops

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.crops.yaml`, or any `.yaml` file the game loads whose leading comment names the schema, such as `crops.yaml` (checked by `game check`) | `version: 1` | `farming.ParseCrops`, `farming.LoadCropsFS`, `farming.EncodeCrops` | [Farming rules](farming.md); schema `https://nsgo.games/schemas/crops.v1.json` |

Each crop grows one stage every `daysPerStage` watered days and is ripe at its last stage. `frames`, when present, names one sprite frame per stage, so it has exactly `stages` entries.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/crops.v1.json
version: 1
crops:
  - id: turnip
    stages: 3
    daysPerStage: 2
    frames: [turnip_seed, turnip_sprout, turnip_ripe]
    witheredFrame: turnip_withered
    seasons: [spring]
    yield: 1
  - id: tomato
    stages: 4
    daysPerStage: 3
    frames: [tomato_seed, tomato_sprout, tomato_growing1, tomato_ripe]
    seasons: [summer, autumn]
    regrows: 4
    yield: 3
```

<!-- format: placement -->
### Placement footprints

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `buildings.yaml` | `version: 1` | `placement.Parse`, `placement.Encode` | [placement](placement.md#footprints); schema `https://nsgo.games/schemas/placement.v1.json` |

```yaml
version: 1
lattice: square
footprints:
  - name: farmhouse
    mask:
      - xx
      - x.
    rotations: [0, 1, 2, 3]
    requires: [soil]
    forbids: [water]
    adjacent: [road]
    entrances:
      - cell: {x: 0, "y": 2}
        requires: [path]
  - name: fence
    mask:
      - xxx
    pivot: {x: 1, "y": 0}
    rotations: [0, 1]
```

<!-- format: placement#layout -->
### Placement layouts

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A save's or a level's placed objects, such as `town.layout.yaml` | `version: 1` | `placement.ParseLayout`, `placement.EncodeLayout` | [placement](placement.md#saving) |

```yaml
version: 1
objects:
  - id: fence-1
    footprint: fence
    at: {x: 6, "y": 1}
  - id: house-1
    footprint: farmhouse
    at: {x: 3, "y": 2}
    rotation: 1
```

<!-- format: rpgdata -->
### RPG database

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Combined `.yaml` file (such as `rpg.yaml`) or per-category files (`classes.yaml`, `actors.yaml`, `skills.yaml`, `enemies.yaml`, `troops.yaml`) | `version: 1` | `rpgdata.Parse`, `rpgdata.Encode`, `rpgdata.LoadDir`, `rpgdata.LoadFS`, `rpgdata.SaveDir` | [rpgdata](rpgdata.md) |

```yaml
version: 1
classes:
  - id: hero
    name: Hero
    maxLevel: 10
    levelXP: 100
    stats:
      attack:
        - 5
        - 7
        - 9
      hp:
        - 20
        - 26
        - 32
    skills:
      - id: slash
        level: 1
      - id: cleave
        level: 3
actors:
  - id: ren
    name: Ren
    class: hero
    level: 1
skills:
  - id: slash
    name: Slash
    scope: one_enemy
    formula: a.attack * 2 - b.defense
  - id: cleave
    name: Cleave
    scope: all_enemies
    formula: a.attack + 4
    cost: 4
enemies:
  - id: slime
    name: Slime
    hp: 12
    attack: 4
    defense: 1
    experience: 3
    gold: 2
troops:
  - id: meadow
    members:
      - enemy: slime
        x: 0
        "y": 0
      - enemy: slime
        x: 48
        "y": 0
```

<!-- format: battle#rules -->
### Battle rules

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game embeds, such as `battle.yaml` | `version: 1` | `battle.ParseRules`, `battle.EncodeRules` | [battle](battle.md); schema `https://nsgo.games/schemas/battle-rules.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/battle-rules.v1.json
version: 1
turnMode: turn
criticalChance: 0.1
criticalMultiplier: 2
escapeChance: 0.6
elementChart:
  fire:
    ice: 1.5
    water: 0.5
  ice:
    fire: 0.5
emitActionEvents: true
```

<!-- format: battle#states -->
### Battle states

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game embeds, such as `states.yaml` | `version: 1` | `battle.ParseStates`, `battle.EncodeStates` | [battle](battle.md); schema `https://nsgo.games/schemas/battle-states.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/battle-states.v1.json
version: 1
states:
  - id: poison
    name: Poison
    turns: 3
    maxStacks: 2
    hpRatioTick: -0.1
    removeAtBattleEnd: true
  - id: sleep
    name: Sleep
    restriction: cannot_act
    priority: 10
    turns: 2
    removeOnDamageChance: 0.5
    removeAtBattleEnd: true
  - id: confuse
    name: Confuse
    restriction: attack_anyone
    priority: 5
    turns: 2
    removeAtBattleEnd: true
  - id: rage
    name: Rage
    restriction: attack_enemy
    priority: 4
    turns: 3
    removeAtBattleEnd: true
    modifiers:
      - stat: attack
        op: add
        value: 4
```

<!-- format: online/achievements -->
### Achievements

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game embeds, such as `achievements.yaml` | `version: 1`, `2`, or `3` | `achievements.Parse`, `achievements.Encode` | [achievements](achievements.md) |

```yaml
version: 3
achievements:
  - id: gem-collector
    title: Gem Collector
    description: Clear 500 gems.
    steps: 500
    platforms:
      gameCenter: dev.nsgo.test.gem_collector
      playGames: CgkIabc123EAIQAg
      steam:
        achievement: ACH_GEMS
        stat: gems
        thresholds:
          - 100
          - 250
      newgrounds: "12345"
      epic:
        achievement: EPIC_GEMS
        stat: gems_cleared
```

<!-- format: online/leaderboard -->
### Leaderboards

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game embeds, such as `leaderboards.yaml` | `version: 1`, `2`, `3` or `4` | `leaderboard.Parse`, `leaderboard.Catalog.Encode` | [leaderboard](leaderboard.md) |

```yaml
version: 3
leaderboards:
  - name: high-score
    gameCenter: dev.nsgo.game.example.high_score
    playGames: CgkI6v7z8vQREAIQAQ
    steam:
      name: global_high
      sort: desc
      display: numeric
    epic:
      id: high_score_board
      stat: high_score_stat
    miniGame:
      key: best
      order: desc
    newgrounds: "67890"
```

<!-- format: online/liveops#reminders -->
### Local reminders

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game embeds, such as `reminders.yaml` | `version: 1` | `liveops.ParseReminders`, `liveops.LoadRemindersFS`, `liveops.EncodeReminders` | [liveops](liveops.md#local-reminders); schema `https://nsgo.games/schemas/reminders.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/reminders.v1.json
version: 1
quietHours:
  start: "22:00"
  end: "08:00"
reminders:
  - id: energy_full
    title: reminder.energy.title
    body: reminder.energy.body
    delay: 2h0m0s
    onOpen: keep
  - id: daily_reward
    title: reminder.daily.title
    body: reminder.daily.body
    at: "09:00"
    repeat: daily
    onOpen: cancel
  - id: weekend_event
    title: reminder.weekend.title
    body: reminder.weekend.body
    at: "18:00"
    weekday: friday
    repeat: weekly
    onOpen: reschedule
    silent: true
```

<!-- format: online/liveops#ads -->
### Mini-game ads

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game embeds, such as `ads.yaml` | `version: 1` | `liveops.ParseAds`, `liveops.LoadAdsConfigFS`, `liveops.EncodeAds` | [liveops](liveops.md#mini-game-ads) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/ads.v1.json
version: 1
interstitialInterval: 30s
interstitialCap: 3
placements:
    - name: revive
      kind: rewarded
      units:
        douyin: adunit-tt-revive
        wechat: adunit-wx-revive
    - name: level-end
      kind: interstitial
      unitId: adunit-level-end
    - name: menu
      kind: banner
      units:
        douyin: adunit-tt-menu
        wechat: adunit-wx-menu
      banner:
        left: 16
        top: 560
        width: 300
```

<!-- format: online/antiaddiction -->
### China anti-addiction holiday calendar

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `calendar.yaml` passed to `antiaddiction.ParseCalendar` or `antiaddiction.LoadCalendarFromRoot` | `version: 1` | `antiaddiction.ParseCalendar`, `(*antiaddiction.Calendar).Marshal` | [Releasing in Mainland China](shipping-china.md#real-name-verification-and-minors-anti-addiction) |

```yaml
version: 1
holidays:
  - "2026-01-01"
  - "2026-05-01"
  - "2026-10-01"
workdays:
  - "2026-02-14"
  - "2026-10-10"
```

<!-- format: online/liveops/remoteconfig -->
### Signed remote config and A/B experiments

| Files | Version | Read and written by | Schema | Fields |
| --- | --- | --- | --- | --- |
| `remoteconfig.yaml`, signed `*.remoteconfig.yaml` | `version: 1` | `remoteconfig.Parse`, `remoteconfig.Marshal`, `remoteconfig.SignBytes`, `remoteconfig.VerifyBytes` | [remoteconfig.v1.json](https://nsgo.games/schemas/remoteconfig.v1.json) | [liveops](liveops.md#signed-remote-config-and-ab-experiments) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/remoteconfig.v1.json
version: 1
serial: 1
minAppVersion:
  version: 1.2.0
  storeURL: https://example.com/download
keys:
  - name: double_xp
    type: bool
    default: false
  - name: starter_pack_price
    type: int
    default: 499
rules:
  - id: ios-launch-boost
    when:
      platforms:
        - ios
      minAppVersion: 1.2.0
    values:
      double_xp: true
experiments:
  - id: starter_pack_pricing
    salt: starter-pack-2026
    start: "2026-10-01T00:00:00Z"
    end: "2026-11-01T00:00:00Z"
    variants:
      - id: control
        weight: 5000
      - id: cheaper
        weight: 5000
        values:
          starter_pack_price: 299
```
<!-- format: online/liveops/schedule -->
### Liveops schedules

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `schedule.yaml`, `*.schedule.yaml` | `version: 1` | `schedule.Load`, `(*schedule.Schedule).Marshal` | [liveops](liveops.md#wall-clock-schedules) |

```yaml
version: 1
resets:
  - name: daily
    every: day
    at: "04:00"
    tz: Asia/Tokyo
  - name: weekly
    every: week
    "on": monday
    at: "04:00"
    tz: Asia/Tokyo
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
```

<!-- format: online/liveops/inbox -->
### Liveops news feed

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `news.yaml` passed to `economyd serve -news` or `inbox.Options.News` | `version: 1` | `inbox.ParseNews`, `inbox.NewsConfig.Marshal` | [liveops](liveops.md#news-and-announcements) |

```yaml
version: 1
posts:
  - id: patch-1-2
    titleKey: news.patch12.title
    bodyKey: news.patch12.body
    title:
      en: Patch 1.2 is live
      zh-Hans: 1.2 版本已上线
    body:
      en: Balance changes and a new arena.
      zh-Hans: 包含平衡性调整与全新竞技场。
    image: banners/patch-1-2.png
    audience:
      platforms:
        - ios
        - android
      minAppVersion: 1.2.0
      locales:
        - en
        - zh-Hans
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
  - id: winter-event
    titleKey: news.winter.title
    bodyKey: news.winter.body
    eventId: winter-2026
```

<!-- format: online/liveops/inbox#codes -->
### Redeemable code campaigns

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `codes.yaml` passed to `economyd serve -codes` or `economyd codes generate -codes` | `version: 1` | `inbox.ParseCodes`, `inbox.CodesConfig.Marshal` | [liveops](liveops.md#redeemable-gift-and-promo-codes) |

```yaml
version: 1
rateLimit:
  perAccount: 5
  perIP: 20
  window: 1m0s
campaigns:
  - id: launch-promo
    kind: shared
    code: WELCOME-2026
    currencies:
      - id: coins
        amount: 250
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T23:59:59Z
    totalLimit: 10000
    perAccountLimit: 1
  - id: press-keys
    kind: unique
    currencies:
      - id: gems
        amount: 200
    items:
      - id: potion
        amount: 3
    start: 2026-12-01T00:00:00Z
    end: 2027-01-31T23:59:59Z
    perAccountLimit: 1
```

<!-- format: online/liveops/analytics -->
### Analytics event catalog

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `catalog.yaml` passed to `analyticsd serve -catalog` or `analytics.ServiceOptions.Catalog` | `version: 1` | `analytics.ParseCatalog`, `analytics.EncodeCatalog` | [liveops](liveops.md#analytics) |

```yaml
version: 1
unknownEvents: refuse
maxProperties: 16
maxPropertyLength: 128
maxEventBytes: 4096
events:
  - name: level_complete
    description: Player finished a stage
    maxProperties: 8
    properties:
      - name: level
        type: number
        required: true
      - name: mode
        type: string
        maxLength: 32
      - name: won
        type: bool
```

<!-- format: online/liveops/analytics#config -->
### Analytics collector configuration

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `analytics.yaml` written by `analyticsd init` and read by `analyticsd serve -config` | `version: 1` | `analytics.ParseConfig`, `analytics.EncodeConfig` | [liveops](liveops.md#analytics) |

```yaml
version: 1
audience: analytics
allowedOrigins:
  - https://game.example.com
retainDays: 90
maxBatchBytes: 1048576
maxBatchEvents: 500
metrics: 127.0.0.1:9093
```

<!-- format: fighting -->
### Move set

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `moves.yaml` | `version: 1` | `fighting.Parse`, `fighting.Encode` | [fighting](fighting.md) |

```yaml
version: 1
input:
  up: up
  down: down
  left: left
  right: right
moves:
  - name: lp
    press:
      - lp
  - name: hadoken
    motion:
      - "2"
      - "3"
      - "6"
    window: 12
    press:
      - lp
    buffer: 8
    priority: 20
```

<!-- format: framedata -->
### Frame data

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `fighter.yaml` | `version: 1` | `framedata.Parse`, `framedata.Encode` | [framedata](framedata.md) |

```yaml
version: 1
moves:
  - name: idle
    animation: idle
    length: 8
    loop: true
    boxes:
      - kind: hurt
        start: 1
        end: 8
        x: -12
        "y": -80
        width: 24
        height: 80
```

<!-- format: platformer -->
### Platformer controller

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `hero.yaml` | `version: 1` | `platformer.ParseConfig`, `platformer.EncodeConfig` | [platformer](platformer.md) |

```yaml
version: 1
coyote_time: 100ms
jump_buffer: 100ms
jump_speed: 284
jump_cut: 0.55
jump_cut_min_speed: 110
gravity: 720
max_fall_speed: 320
run_speed: 98
ground_accel: 960
ground_decel: 1150
air_accel: 680
wall_slide_speed: 60
wall_coyote_time: 80ms
wall_jump_speed_x: 150
wall_jump_speed_y: 260
wall_jump_lock: 150ms
```

<!-- format: vehicle3d -->
### Vehicle

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `car.yaml` | `version: 1` | `vehicle3d.ParseConfig`, `vehicle3d.EncodeConfig` | [vehicle3d](vehicle3d.md) |

```yaml
version: 1
name: kart
mass: 300
chassisHalfExtents: [0.6, 0.2, 1]
chassisOffset: [0, 0, 0]
engineForce: 2000
reverseForce: 0
maxSpeed: 20
maxReverseSpeed: 5
brakeForce: 4000
handbrakeGrip: 0
maxSteerAngle: 25
steerRate: 90
drag: 0
rollingResistance: 0
rollInfluence: 0
angularDamping: 0
wheels:
  - name: front
    anchor: [0, -0.1, -0.8]
    radius: 0.25
    restLength: 0.2
    stiffness: 20000
    damping: 2000
    maxForce: 10000
    friction: 1.2
    steer: true
    brake: true
  - name: rear
    anchor: [0, -0.1, 0.8]
    radius: 0.25
    restLength: 0.2
    stiffness: 20000
    damping: 2000
    maxForce: 10000
    friction: 1.2
    drive: true
    brake: true
```

<!-- format: vehicle3d#track -->
### Vehicle track

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `stadium.track.yaml` | `version: 1` | `vehicle3d.ParseTrack`, `vehicle3d.EncodeTrack`, `vehicle3d.Track.Encode` | [vehicle3d](vehicle3d.md#track-files); schema `https://nsgo.games/schemas/vehicle3d-track.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/vehicle3d-track.v1.json
version: 1
name: stadium
laps: 2
checkpoints:
  - name: start-finish
    center: [0, 1, 10]
    halfExtents: [7, 2, 0.5]
  - name: far-hairpin
    center: [15, 1, -35]
    halfExtents: [7, 2, 0.5]
    rotation: [0, 0.70710677, 0, 0.70710677]
racingLine:
  - position: [0, 0, 20]
    targetSpeed: 22
  - position: [15, 0, -35]
    targetSpeed: 13
```

<!-- format: bullets -->
### Bullet patterns

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `patterns.yaml` | `version: 1` | `bullets.Parse`, `bullets.Encode` | [bullets](bullets.md) |

```yaml
version: 1
patterns:
  - name: bloom
    kind: ring
    frame: orb
    count: 24
    speed: 90
    spin: 7.5
    shots: 6
    interval: 400ms
    lifetime: 6s
    radius: 4
```

<!-- format: rts -->
### Formations

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `formations.yaml` | `version: 1` | `rts.ParseFormations`, `rts.Formations.Encode` | [rts](rts.md) |

```yaml
version: 1
formations:
  - name: line
    shape: line
    spacing: 1.5
  - name: wedge
    shape: wedge
    spacing: 1.5
```

<!-- format: rts#map -->
### RTS map

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `skirmish.map.yaml` | `version: 1` | `rts.ParseMap`, `rts.LoadMap`, `rts.LoadMapFS`, `rts.Map.Encode` | [rts](rts.md#maps); schema `https://nsgo.games/schemas/rts-map.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/rts-map.v1.json
version: 1
name: Twin Plateaus
width: 8
height: 6
cellSize: 16
origin: [-64, -48]
flagRuns:
  - wb*16
  - vc*3
  - wr*2
  - vc*3
  - wb*22
  - .*2
cliffRuns:
  - 0*16
  - 1*32
startLocations:
  - name: north_base
    team: 1
    x: -40
    "y": -40
  - name: south_base
    team: 2
    x: 40
    "y": 24
resources:
  - name: north_gold
    kind: gold
    amount: 1500
    x: -24
    "y": -40
  - name: south_gas
    kind: vespene
    amount: 750
    x: 24
    "y": 24
```

<!-- format: ai -->
### Utility AI

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `guard.utility.yaml` | `version: 1` | `ai.ParseUtility`, `ai.EncodeUtility` | [ai](ai.md#utility-ai) |

```yaml
version: 1
momentum: 0.1
actions:
  - name: attack
    weight: 1.2
    considerations:
      - name: target_close
        input: target_distance
        max: 200
        curve:
          kind: linear
          slope: -1
          shiftY: 1
      - name: healthy
        input: health_ratio
        curve:
          kind: logistic
          slope: 1
          exponent: 10
          shiftX: 0.35
  - name: heal
    weight: 1.1
    considerations:
      - name: low_health
        input: health_ratio
        curve:
          kind: polynomial
          slope: -1
          exponent: 2
          shiftY: 1
      - name: has_potion
        input: potion_count
        curve:
          kind: step
          slope: 1
          shiftX: 0.5
```

<!-- format: ai#goap -->
### GOAP action set

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `camp.goap.yaml` | `version: 1` | `ai.ParseGOAP`, `ai.EncodeGOAP` | [ai](ai.md#goal-oriented-action-planning-goap) |

```yaml
version: 1
nodeBudget: 512
facts:
  bools:
    - has_axe
    - has_fire
  ints:
    - wood
actions:
  - name: fetch_axe
    cost: 1
    check: axe_available
    effects:
      bools:
        - fact: has_axe
          value: true
  - name: chop_wood
    cost: 1
    preconditions:
      bools:
        - fact: has_axe
          value: true
    effects:
      ints:
        - fact: wood
          op: add
          value: 1
  - name: gather_sticks
    cost: 3
    effects:
      ints:
        - fact: wood
          op: add
          value: 1
  - name: build_fire
    cost: 1
    preconditions:
      ints:
        - fact: wood
          op: gte
          value: 2
    effects:
      bools:
        - fact: has_fire
          value: true
      ints:
        - fact: wood
          op: add
          value: -2
goals:
  - name: light_campfire
    priority: 10
    target:
      bools:
        - fact: has_fire
          value: true
```

<!-- format: ai#bt -->
### Behavior tree

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.bt.yaml`, such as `guard.bt.yaml` | `version: 1` | `ai.ParseBehaviorTree`, `ai.EncodeBehaviorTree`, `ai.LoadBehaviorTreeFS`, `ai.BuildBehaviorTree` | [ai](ai.md#behavior-trees-in-yaml) · [schema](schemas.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/bt.v1.json
version: 1
name: guard
blackboard:
  - key: enemy_seen
    type: bool
    default: false
  - key: enemy_distance
    type: float
    default: 999
root:
  type: selector
  children:
    - type: blackboard_condition
      key: enemy_seen
      op: eq
      value: true
      abort: both
      child:
        type: selector
        children:
          - type: blackboard_condition
            key: enemy_distance
            op: lte
            value: 32
            abort: both
            child:
              type: cooldown
              duration: 500ms
              child:
                type: action
                action: attack
                params:
                  damage: 15
          - type: action
            action: chase
            params:
              speed: 120
    - type: subtree
      path: patrol.bt.yaml
      params:
        wait: 200ms
      keys:
        home: home_pos
```

<!-- format: ai#statetree -->
### AI state tree

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.statetree.yaml`, such as `boss.statetree.yaml` | `version: 1` | `ai.ParseStateTree`, `ai.EncodeStateTree`, `ai.LoadStateTreeFS` | [ai](ai.md#state-trees) · [schema](schemas.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/statetree.v1.json
version: 1
name: guard
blackboard:
  - key: enemy_seen
    type: bool
    default: false
states:
  - id: patrol
    tasks:
      - action: walk_route
    transitions:
      - trigger: condition
        conditions:
          - key: enemy_seen
            op: eq
            value: true
        to: combat
  - id: combat
    transitions:
      - trigger: event
        event: enemy_lost
        to: patrol
    children:
      - id: attack
        tasks:
          - action: attack
            params:
              damage: 15
        transitions:
          - trigger: completed
            to: next
      - id: reposition
        tasks:
          - action: move_to_cover
        transitions:
          - trigger: completed
            to: combat/attack
            restart: true
```

<!-- format: pathfind/navbake -->
### Navigation meshes

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `crypt.navmesh.yaml`, usually one per level and agent type | `version: 1` (optional `polygonAreas` and `polygonFlags` carry per-polygon area IDs and flag bitmasks) | `navbake.Parse`, `navbake.Mesh.Encode` | [navbake](navbake.md) |

```yaml
version: 1
agent: small
radius: 2
polygons:
  - [[2.0078125, 2.0078125], [37.992188, 2.0078125], [37.992188, 17.992188], [19.601562, 17.992188]]
  - [[2.0078125, 2.0078125], [19.601562, 17.992188], [18.863281, 18.296875]]
  - [[2.0078125, 2.0078125], [18.863281, 18.296875], [18.296875, 18.863281]]
  - [[2.0078125, 2.0078125], [18.296875, 18.863281], [17.992188, 19.601562]]
  - [[2.0078125, 2.0078125], [17.992188, 19.601562], [17.992188, 37.992188], [2.0078125, 37.992188]]
```

<!-- format: procgen -->
### Tile rules

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `ruins.yaml` | `version: 1` | `procgen.ParseRules`, `procgen.EncodeRules` | [procgen](procgen.md) |

```yaml
version: 1
tiles:
  - name: floor
    weight: 6
    walkable: true
  - name: water
    weight: 2
neighbors:
  - left: floor
    right: floor
  - left: floor
    right: water
  - left: water
    right: floor
  - left: water
    right: water
  - up: floor
    down: floor
  - up: floor
    down: water
  - up: water
    down: floor
  - up: water
    down: water
```

<!-- format: procgen#rooms -->
### Dungeon room templates

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `rooms.yaml` | `version: 1` | `procgen.ParseRoomTemplates`, `procgen.EncodeRoomTemplates` | [procgen](procgen.md) |

```yaml
version: 1
rooms:
  - id: start_hub
    weight: 1
    tags:
      - start
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
      - side: east
        offset: 2
      - side: west
        offset: 2
    tiles:
      - '###.###'
      - '#.....#'
      - '.......'
      - '#.....#'
      - '###.###'
  - id: boss_vault
    tags:
      - goal
    width: 7
    height: 5
    source: rooms/boss_vault.tmj
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
      - side: east
        offset: 2
      - side: west
        offset: 2
```

<!-- format: procgen#placement -->
### Procedural placement

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.placement.yaml` file the game loads, such as `forest.placement.yaml` | `version: 1` | `procgen.ParsePlacement`, `procgen.EncodePlacement` | [procgen](procgen.md) |

```yaml
version: 1
seed: 7
steps:
  - id: scatter
    sampler: poisson
    minDistance: 2
  - id: trees
    filter: subtract
    input: scatter
    shapes:
      - circle: {x: 10, "y": 10, radius: 4}
    rotation: [0, 360]
    prefab: tree
```

<!-- format: vn -->
### Visual novel cast

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `cast.yaml` | `version: 1` | `vn.ParseCast`, `vn.EncodeCast` | [vn](vn.md) |

```yaml
version: 1
slots:
  - name: left
    x: 0.25
characters:
  - id: aiko
    name: Aiko
    color: '#e07a5f'
    slot: left
    defaultExpression: neutral
    expressions:
      - name: neutral
        frame: aiko_neutral
      - name: smile
        frame: aiko_smile
```

<!-- format: match3 -->
### Match-3 level

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` level file the game loads, such as `levels/cavern-01.yaml` | `version: 1` | `match3.ParseLevel`, `match3.LoadLevelFS`, `match3.EncodeLevel` | [Match-3 levels](match3-levels.md), [Match-3 boards](match3.md); schema `https://nsgo.games/schemas/match3.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/match3.v1.json
version: 1
id: cavern-01
name: Crystal Cavern
width: 6
height: 6
colors:
  - ruby
  - sapphire
  - emerald
  - amber
  - amethyst
seed: 42
moves: 20
mask:
  - X....X
  - '......'
  - '......'
  - '......'
  - '......'
  - X....X
spawners:
  - column: 1
    weights:
      emerald: 2
      ruby: 3
      sapphire: 2
  - column: 4
    row: 1
blockers:
  - x: 2
    "y": 2
    kind: jelly
    hp: 1
  - x: 3
    "y": 2
    kind: crate
    hp: 2
  - x: 3
    "y": 2
    kind: jelly
    hp: 1
  - x: 2
    "y": 3
    kind: ice
    hp: 1
  - x: 3
    "y": 3
    kind: chain
    hp: 1
goals:
  - kind: clear_jelly
  - kind: collect
    target: 12
    color: ruby
  - kind: score
    target: 1500
```

<!-- format: mergegame -->
### Merge chains

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `data/chains.yaml` or any `.yaml` file the game loads | `version: 1` | `mergegame.Parse`, `mergegame.Encode` | [Merge games](mergegame.md); schema `https://nsgo.games/schemas/mergechains.v1.json` |

Each chain lists two or more tiers from lowest to highest; two equal items of a tier merge into the next one, and `value` is what selling a tier pays.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mergechains.v1.json
version: 1
chains:
  - id: plants
    tiers:
      - id: seed
        value: 1
      - id: sprout
        value: 2
      - id: sapling
        value: 5
      - id: tree
        value: 12
  - id: tools
    tiers:
      - id: pouch
        value: 0
      - id: toolbox
        value: 0
```

<!-- format: mergegame#generators -->
### Merge generators

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `data/generators.yaml` or any `.yaml` file the game loads | `version: 1` | `mergegame.ParseGenerators`, `mergegame.EncodeGenerators`, `Generators.Check` | [Merge games](mergegame.md#generators-and-energy); schema `https://nsgo.games/schemas/mergegenerators.v1.json` |

`chain` and `tier` name the board item that acts as the generator. A tap spends `energy` and one of its `charges`, which come back one per `recharge` (whole seconds), and drops one of `outputs`, picked by `weight`.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mergegenerators.v1.json
version: 1
generators:
  - chain: tools
    tier: pouch
    energy: 1
    charges: 12
    recharge: 10m0s
    outputs:
      - chain: plants
        tier: seed
        weight: 3
      - chain: plants
        tier: sprout
        weight: 1
```

<!-- format: mergegame#orders -->
### Merge orders

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `data/orders.yaml` or any `.yaml` file the game loads | `version: 1` | `mergegame.ParseOrders`, `mergegame.EncodeOrders`, `Orders.Check` | [Merge games](mergegame.md#the-board); schema `https://nsgo.games/schemas/mergeorders.v1.json` |

An order is offered from player `level`, takes `count` of each item it lists, and pays `coins` and `xp`.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mergeorders.v1.json
version: 1
orders:
  - id: first-sapling
    level: 1
    items:
      - chain: plants
        tier: sapling
        count: 1
    coins: 10
    xp: 5
  - id: orchard
    level: 3
    items:
      - chain: plants
        tier: tree
        count: 2
      - chain: plants
        tier: sprout
        count: 1
    coins: 60
    xp: 25
```

<!-- format: mergegame#board -->
### Merge board state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a save slot, or any `.yaml` file the game writes | `version: 1` | `mergegame.ParseBoard`, `mergegame.EncodeBoard`, `Board.State`, `mergegame.RestoreBoard` | [Merge games](mergegame.md#saving) |

Cells are listed row by row from the top left. A locked cell holds no item, and `sale` is the last sale, which an undo takes back.

```yaml
version: 1
width: 3
height: 2
locked:
  - x: 2
    "y": 1
items:
  - x: 0
    "y": 0
    chain: tools
    tier: pouch
  - x: 1
    "y": 0
    chain: plants
    tier: seed
sale:
  x: 0
  "y": 1
  chain: plants
  tier: sprout
  value: 2
```

<!-- format: rhythm -->
### Beat map

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.yaml` file next to the track, such as `opening.beatmap.yaml` | `version: 1` | `rhythm.ParseBeatMap`, `rhythm.EncodeBeatMap` | [rhythm](rhythm.md); schema `https://nsgo.games/schemas/beatmap.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/beatmap.v1.json
version: 1
title: Opening
offsetMs: 120
tempos:
  - beat: 0
    bpm: 120
  - beat: 62.5
    bpm: 140
meters:
  - beat: 0
    beatsPerBar: 4
```

<!-- format: rhythm#chart -->
### Note chart

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.yaml` file beside the beat map it names, such as `opening-hard.chart.yaml` | `version: 1` | `rhythm.ParseChart`, `rhythm.EncodeChart` | [rhythm](rhythm.md#charts); schema `https://nsgo.games/schemas/chart.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/chart.v1.json
version: 1
beatMap: opening.beatmap.yaml
id: hard
name: Hard
level: 7
notes:
  - {beat: 0, lane: 0}
  - {beat: 0, lane: 3}
  - {beat: 1.5, lane: 1, length: 2}
  - {beat: 3.5, lane: 1}
```

<!-- format: idle -->
### Number locale

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `de.yaml` | `version: 1` | `idle.ParseLocale`, `idle.EncodeLocale` | [idle](idle.md) |

```yaml
version: 1
name: de
decimal: ','
group: .
exponent: E
units:
  - exp: 3
    suffix: ' Tsd.'
  - exp: 6
    suffix: ' Mio.'
```

<!-- format: idle#meter -->
### Refill meter state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a `save.Store` slot (JSON) or a YAML save file | `version: 1` | `idle.Meter.State`, `idle.Meter.Restore`, `idle.MeterState.UnmarshalJSON`, `idle.MeterState.UnmarshalYAML` | [idle](idle.md#refilling-meters) |

```json
{
  "version": 1,
  "value": 3,
  "anchor": "2026-03-14T10:00:00Z",
  "seen": "2026-03-14T10:15:00Z"
}
```

`seen` is omitted when equal to `anchor`.

<!-- format: idle#jobs -->
### Real-time jobs state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a `save.Store` slot (JSON) or a YAML save file | `version: 1` | `idle.Jobs.State`, `idle.Jobs.Restore`, `idle.JobsState.UnmarshalJSON`, `idle.JobsState.UnmarshalYAML` | [idle](idle.md#real-time-jobs) |

```json
{
  "version": 1,
  "seen": "2026-03-14T10:15:00Z",
  "jobs": [
    {
      "id": "barn",
      "start": "2026-03-14T10:00:00Z",
      "duration": "2h0m0s"
    },
    {
      "id": "wheat",
      "start": "2026-03-14T10:05:00Z",
      "duration": "20m0s"
    }
  ]
}
```

`jobs` is sorted by `id`; each `duration` is a Go duration string (`30m0s`, `2h0m0s`).

<!-- format: quality -->
### Quality presets

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.yaml` file the game loads, such as `quality.yaml` | `version: 2` | `quality.ParseConfig`, `quality.EncodeConfig` | [quality](quality.md) |

```yaml
version: 2
presets:
  low:
    resolution_scale: 0.5
    particle_scale: 0.25
    effects: false
    shadows: false
    sampling: nearest
  medium:
    resolution_scale: 0.75
    particle_scale: 0.6
    effects: true
    shadows: false
  high:
    resolution_scale: 1
    particle_scale: 1
    effects: true
    shadows: true
devices:
  - model: Samsung SM-A
    os: android
    level: low
  - os: web
    idiom: phone
    level: medium
adapt:
  target_fps: 30
  window_frames: 120
  upgrade_windows: 3
  resolution_steps:
    - 0.85
    - 0.65
```

## Servers

<!-- format: online/accounts -->
### Account service

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `accounts.yaml`, passed to `accountsd -config` | `version: 1` | `accounts.ParseConfig`, `accounts.Config.Marshal` | [accounts](accounts.md) |

```yaml
version: 1
issuer: https://accounts.example.com
audience: my-game
tokenTTL: 1h30m30s
disableGuests: true
password:
  minLength: 10
  argon2id:
    time: 2
    memoryKiB: 19456
    threads: 1
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9101
```

<!-- format: online/accounts/authtoken -->
### Token key set

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `keys.yaml`, written by `accountsd genkey` | `version: 1` | `authtoken.ParseKeySet`, `authtoken.KeySet.Marshal` | [accounts](accounts.md) |

```yaml
version: 1
issuer: https://accounts.example.com
audience: my-game
keys:
  - id: 2317febd373fcbcd
    key: hze+0cYruVRddgjkbHzgCeWWJbEsBkn6K8JNHRDf6Wg=
```

<!-- format: online/cloudsave -->
### Cloud save service

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `cloudsave.yaml`, passed to `cloudsaved -config` | `version: 1` | `cloudsave.ParseConfig`, `cloudsave.Config.Marshal` | [cloudsave](cloudsave.md) |

```yaml
version: 1
maxSlotBytes: 1048576
maxSlots: 32
keepVersions: 5
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9102
```

<!-- format: online/economy -->
### Economy service

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `economy.yaml`, passed to `economyd -config` | `version: 1` | `economy.ParseConfig`, `economy.Config.Marshal` | [economy](economy.md) |

```yaml
version: 1
audience: economy
serverAudience: economy-server
currencies:
  - id: coins
    cap: 1000000
  - id: gems
items:
  - id: health-potion
    cap: 99
  - id: starter-sword
    cap: 1
exchanges:
  - id: buy-potion
    spendCurrencies:
      - id: coins
        amount: 50
    grantItems:
      - id: health-potion
        amount: 1
products:
  - id: com.example.game.gems100
    currencies:
      - id: gems
        amount: 100
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9104
```

<!-- format: online/leaderboard/selfhost -->
### Leaderboard service

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `leaderboards.yaml`, passed to `leaderboardd -config` | `version: 1` | `selfhost.ParseConfig`, `selfhost.Config.Marshal` | [leaderboard/selfhost](leaderboard-selfhost.md) |

```yaml
version: 1
proofTTL: 10m
boards:
  - name: high-score
    order: descending
    reset: allTime
  - name: weekly-sprint
    order: ascending
    reset: weekly
    weekStart: sunday
    keep: 4
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9103
```

<!-- format: online/social -->
### Social service

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `social.yaml`, passed to `social.New` | `version: 1` | `social.ParseConfig`, `social.Config.Marshal` | [social](social.md#friends-and-blocks) |

```yaml
version: 1
audience: social
maxFriends: 100
maxPendingInvites: 50
inviteRateLimit:
  limit: 20
  window: 1h
maxGroupsPerAccount: 10
defaultMaxMembers: 50
groupNameMinLength: 3
groupNameMaxLength: 32
allowedOrigins:
  - https://play.example.com
```

<!-- format: online/admin -->
### Operators

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `operators.yaml`, named by the `admin.operators` field of a service daemon's configuration | `version: 1` | `admin.ParseOperators`, `admin.Operators.Marshal`, `game admin operator` | [admin](admin.md#operators-and-roles) |

```yaml
version: 1
operators:
  - id: ada
    role: owner
    password: $argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g
    totp: required
  - id: ci
    role: viewer
    tokensNotBefore: "2026-11-30T12:00:00Z"
roles:
  support-lead:
    - '*.read'
    - accounts.*
```

`password` is an argon2id hash in the PHC string format, never a plaintext password, and is absent for an operator that uses bearer tokens only; `totp` is `required` or absent. `tokensNotBefore`, absent or a quoted RFC 3339 UTC time in whole seconds, refuses the operator's bearer tokens issued before it. `role` is a built-in role (`viewer`, `support`, `moderator`, `operator`, `owner`) or one under `roles`, a map of role names to permission patterns written sorted by name. The listeners record the TOTP codes they accept as empty files named `<operator>@<time step>` in the `<name>.totp-used` directory beside it, which `game admin` never edits. The same `admin:` block (`addr`, `operators`, `audit`, `allowedOrigins`, `sessionTTL`, `idleTimeout`, `console`) is an optional last field of the account, cloud save and leaderboard service configurations.

<!-- format: online/admin#totp -->
### Operator TOTP secrets

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<name>.totp.yaml` beside `<name>.yaml`, the operators file, readable by the service alone | `version: 1` | `admin.ParseTOTPSecrets`, `admin.TOTPSecrets.Marshal`, `game admin operator totp` | [admin](admin.md#managing-operators) |

```yaml
version: 1
secrets:
  - operator: ada
    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ
```

`secret` is an authenticator app's shared key in unpadded upper-case base32 (RFC 4648), 16 to 64 bytes once decoded, one per operator with `totp: required`, sorted by operator. The file holds secrets in the clear, so it stays out of version control.

<!-- format: online/admin/console -->
### Operator console

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `console.yaml`, named by the `admin.console` field of the service daemon whose admin listener serves the console | `version: 1` | `console.Parse`, `console.Config.Marshal` | [admin](admin.md#operator-console) |

```yaml
version: 1
title: Star Catcher
services:
  accounts: https://admin-accounts.example.com
  cloudsave: https://admin-cloudsave.example.com
  leaderboard: https://admin-leaderboard.example.com
  server: https://admin-server.example.com
```

`title`, absent or 1 to 64 printable characters, is the console's heading. Each `services` entry (`accounts`, `cloudsave`, `leaderboard`, `server`) is the origin of that service's admin listener, `http` or `https` with no path; the service whose listener serves the console needs none, and a service without an entry has no page there. Absent entries are not written.

<!-- format: online/netplay/wire -->
### Netplay wire message schema

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.wire.yaml` (under `pkg/online/netplay/wire/` or a game package) | `version: 1` | `wire.Parse`, `wire.Encode` | [netplay/wire](netplay-wire.md); schema `https://nsgo.games/schemas/wire.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/wire.v1.json
version: 1
package: props
order: le
enums:
  - name: Stance
    type: u8
    values:
      - name: idle
        value: 0
      - name: running
        value: 1
messages:
  - name: FighterProps
    fields:
      - name: team
        type: bits
        bits: 4
      - name: combo
        type: bits
        bits: 4
      - name: aim_x
        type: qfloat
        qfloat:
          min: -1
          max: 1
          bits: 12
      - name: aim_y
        type: qfloat
        qfloat:
          min: -1
          max: 1
          bits: 12
      - name: stance
        type: Stance
      - name: hp_delta
        type: svarint
        bits: 32
      - name: stamina
        type: fixed
        fixed:
          scale: 100
          type: u16
      - name: state
        type: mask
        mask:
          type: u8
          delta: true
          fields:
            - name: shield
              type: qfloat
              qfloat:
                min: 0
                max: 100
                bits: 10
            - name: tag
              type: string
```

<!-- format: online/netplay/roomstate -->
### Netplay room state schema

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.roomstate.yaml` (under a game package or example) | `version: 1` | `roomstate.Parse`, `roomstate.Encode` | [netplay](netplay.md#room-state-roomstate); schema `https://nsgo.games/schemas/roomstate.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/roomstate.v1.json
version: 1
package: cardtable
root: CardTable
order: le
enums:
  - name: TablePhase
    type: u8
    values:
      - name: dealing
        value: 0
      - name: playing
        value: 1
structs:
  - name: Seat
    teamField: team
    fields:
      - name: name
        type: string
        view: all
      - name: team
        type: string
        view: all
      - name: hand
        type: list
        of: string
        view: owner
      - name: signal
        type: string
        view: team
  - name: CardTable
    fields:
      - name: phase
        type: TablePhase
        view: all
      - name: round
        type: u32
        view: all
      - name: table_cards
        type: list
        of: string
        view: all
      - name: seats
        type: map
        of: Seat
        view: all
        ownerFromKey: true
      - name: draw_pile
        type: list
        of: string
        view: server
```

<!-- format: online/gameserver -->
### Game server

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `server.yaml`, written by `dedicatedserver init -config` and read by `dedicatedserver serve -config` | `version: 1` | `gameserver.ParseConfig`, `gameserver.Config.Marshal` | [gameserver](gameserver.md) |

```yaml
version: 1
listen:
  websocket:
    addr: :8443
  udp:
    addr: :8444
auth:
  gracePeriod: 15s
  idleTimeout: 10s
  maxPeers: 1024
limits:
  policy: disconnect
  packetsPerSecond: 120
  bytesPerSecond: 65536
  maxMessageSize: 4096
rooms:
  defaultCapacity: 4
  emptyTimeout: 2m0s
match:
  rate: 60
health:
  addr: :9090
```

<!-- format: online/gameserver/loadtest -->
### Load-test configuration

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `loadtest.yaml`, read by `go tool game loadtest run` and `loadtest.LoadFile` | `version: 1` | `loadtest.Load`, `loadtest.Config.Marshal` | [gameserver](gameserver.md#network-load-testing) |

```yaml
version: 1
target: ws://127.0.0.1:8443/game
clients: 16
rampUp: 1s
duration: 10s
script: pingpong
metricsURL: http://127.0.0.1:8081/metrics
metricsInterval: 5s
```

<!-- format: online/gameserver/loadtest#report -->
### Load-test report

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `loadtest.report.yaml`, written by `go tool game loadtest run -out` and `loadtest.SaveReportFile` | `version: 1` | `loadtest.ParseReport`, `loadtest.Report.Marshal` | [gameserver](gameserver.md#network-load-testing) |

```yaml
version: 1
target: ws://127.0.0.1:8443/game
script: pingpong
clients:
  configured: 16
  connected: 16
  rejected: 0
  dialErrors: 0
  disconnects: 0
rampUp: 1s
duration: 10s
handshake:
  count: 16
  min: 1ms
  p50: 2ms
  p95: 4ms
  p99: 5ms
  max: 5ms
rtt:
  count: 320
  min: 500µs
  p50: 1.2ms
  p95: 2.8ms
  p99: 3.5ms
  max: 4ms
channels:
  - channel: reliable-ordered
    sent: 16
    received: 16
    lost: 0
    bytesSent: 128
    bytesReceived: 208
  - channel: unreliable
    sent: 320
    received: 320
    lost: 0
    bytesSent: 2560
    bytesReceived: 2560
serverMetrics:
  url: http://127.0.0.1:8081/metrics
  scrapeErrors: 0
  samples:
    - elapsed: 5s
      peers: 16
      rooms: 4
      tickDuration: 150µs
      bytesIn: 2688
      bytesOut: 2768
      guardPackets: 336
      guardBytes: 2688
      matches:
        - match: room-1
          tickCount: 300
          tickMean: 120µs
          tickP95: 475µs
          tickP99: 495µs
          overruns: 0
          missedTicks: 0
```

## Files programs write in YAML

A program writes these for itself, but they are YAML for the same reasons: a person can read one, review its diff and, when needed, edit it.

<!-- format: editor -->
### Editor view state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.game/editor.yaml` (`editor.ViewStateFile`) | `version: 1` | The editor (`Editor.SaveViewState`, and opening a scene) | [Editor](editor.md#navigating-the-3d-view-891) |

`scenes` lists each scene the editor has shown, sorted by `path`, the scene file's slash-separated path from the project's root. `camera3D` is the 3D viewport's camera when the scene was last left, saved or closed: the point it looks at (`target`), its `yaw` and `pitch` in radians, its `distance` from the target, its vertical field of view `fov` in radians, its `near` and `far` clip planes and, when set, `orthographic`. Optional `bookmarks` lists saved 3D camera bookmarks for the scene (`slot` 1–9, sorted by slot, each holding a `camera3D` entry with the same fields as `scenes[].camera3D`). Optional `snap` holds the project's editor snapping preferences (`grid`, `gridSize`, `pixel`, `rotation`, `rotationStepDeg`, `scale`, `scaleStep`, `vertex`, `showGrid`), omitted when all values match their defaults. A scene listed twice, duplicate or out-of-range bookmark slots, a path outside the project, a negative snap step, and a value that is not finite are refused; a file that does not parse is written afresh, while one with a newer `version` is left as it is. A camera holding a value that is not finite is saved as the default camera.

```yaml
version: 1
scenes:
  - path: levels/courtyard.scene.yaml
    camera3D:
      target: [12, 0, -40]
      yaw: 0.61
      pitch: 0.49
      distance: 320
      fov: 1.0471976
      near: 0.5
      far: 10000
      orthographic: true
```

<!-- format: editor#recent -->
### Editor recent projects

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `recent-projects.yaml` in the user config directory (`<UserConfigDir>/nsgo-game/recent-projects.yaml`, outside any project) | `version: 1` | `editor.ParseRecentProjects`, `editor.EncodeRecentProjects` | [Editor & Scene Format](editor.md#start-screen-922) |

```yaml
version: 1
projects:
  - name: Dungeon Run
    path: /Users/alex/games/dungeon-run
    lastOpened: "2026-11-25T05:00:00Z"
  - name: Kart Test
    path: /Users/alex/games/kart-test
    lastOpened: "2026-11-24T12:30:00Z"
```

<!-- format: editor#agent-thread -->
### Editor agent threads

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.nsgo/threads/<id>.yaml` (`editor.AgentThreadsDir`, ignored by `.nsgo/.gitignore`) | `version: 1` | `editor.ParseAgentThreadYAML`, `editor.EncodeAgentThreadYAML` | [Editor](editor.md#agent-threads-per-line-of-work-grouped-by-scene-1019); schema `https://nsgo.games/schemas/agent-thread.v1.json` |

Each line of work is one strict versioned YAML file storing its `id`, `title` (named from its first request), `scenePath` (empty for `Project · no scene` threads), `sessionId` (so follow-up requests continue the external agent's session), RFC3339 timestamps, and chronological `requests` with `steps`, review `outcome` (`pending`, `kept`, `reverted`), change counts, changed `objects` (driving the Inspector footer link), and `historyStep` references.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/agent-thread.v1.json
version: 1
id: door-lever-pulls
title: Door opens after two lever pulls
scenePath: scenes/level_01.scene.yaml
sessionId: sess_claude_01
createdAt: "2026-11-26T13:40:00Z"
updatedAt: "2026-11-26T14:18:00Z"
requests:
  - id: req-001
    title: Door opens after two lever pulls
    prompt: Keep the door shut until the lever is pulled twice, then let it open.
    createdAt: "2026-11-26T13:40:00Z"
    updatedAt: "2026-11-26T13:41:00Z"
    outcome: kept
    changesTotal: 3
    changesKept: 3
    files:
      - prefabs/door.prefab.yaml
      - scenes/level_01.scene.yaml
    objects:
      - Door
      - lever_01
    detail: Door.locked, Door.opens_after_pulls, lever_01.pulls
    historyStep: 'Agent: Door opens after two lever pulls'
    historyIndex: 1
    steps:
      - id: step-001
        label: Read level_01.scene.yaml and door.prefab.yaml
        status: done
```

<!-- format: editor#checkpoint -->
### Editor turn checkpoints

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.nsgo/checkpoints/<id>/manifest.yaml` (`editor.CheckpointsDir`, `editor.CheckpointManifestFile`), with saved pre-turn file contents stored verbatim under `.nsgo/checkpoints/<id>/files/<path>` and ignored by Git | `version: 1` | `editor.ParseCheckpointManifest`, `editor.EncodeCheckpointManifest`, `Editor.BeginCheckpointTurn`, `Editor.RestoreCheckpoint` | [Editor & Scene Format](editor.md#persistent-per-turn-checkpoints-1018) |

Each agent turn, autonomous task, or automation records the pre-turn bytes of every project file before its first write (scenes, prefabs, data tables, `game.yaml`, Go code, and binary media alike). `files` is sorted by slash-separated `path` relative to the project root. When `existed` is `true`, `size` and `sha256` describe the raw bytes stored under `files/<path>`, with optional 4-digit octal `mode` when non-default; when `existed` is `false`, restoring deletes the file that the turn created. A size cap (`Editor.CheckpointMaxBytes`, defaulting to 128 MiB) drops the oldest completed checkpoints.

```yaml
version: 1
id: 20261126T144100Z-0001
createdAt: "2026-11-26T14:41:00Z"
who: agent
kind: turn
title: Coin spin, bob and sparkle
detail: 2 files
files:
  - path: fx/sparkle.particles.yaml
    existed: false
  - path: prefabs/coin.prefab.yaml
    existed: true
    size: 142
    sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  - path: scenes/level_01.scene.yaml
    existed: true
    size: 512
    sha256: fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210
```

<!-- format: editor#layout -->
### Editor panel layout

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `layout.yaml` in the user config directory (`<UserConfigDir>/nsgo-game/layout.yaml`, outside any project) | `version: 1` | `editor.ParseLayout`, `editor.EncodeLayout`, `Editor.SetLayoutPath` | [Editor & Scene Format](editor.md#dockable-panels-and-layout-919) |

Stores the user's dockable panel arrangement across sessions: `center` (a tab group or split tree holding `viewport` and any panels docked beside it), optional `left`, `right` and `bottom` docks (each with `size` in points, optional `closed`, and `root`), and optional sorted `hidden` panel keys. Each node is either a tab group (`panels` and optional `active` tab index) or a split (`axis`: `"horizontal"` or `"vertical"`, optional `sizes` in points, and `children`). Built-in panels use keys such as `viewport`, `scene_tree`, `layers`, `assets`, `files`, `library`, `inspector`, `problems`, `output`, `profiler`, `animation`, `search`, `states`, `tileset`, `terrain`, `rig`, `particles`, `material`, `environment`, `datatable`, `navmesh`, and `localization`; plugin panels use `plugin:<plugin>:<id>`. Unknown fields, duplicate keys, duplicate panel entries, and unsupported versions are refused; a saved panel that no longer exists when the editor starts is dropped on restore.

```yaml
version: 1
center:
  panels:
    - viewport
left:
  size: 444
  root:
    axis: horizontal
    sizes: [220, 224]
    children:
      - axis: vertical
        sizes: [0, 200]
        children:
          - panels:
              - scene_tree
          - panels:
              - layers
      - axis: vertical
        children:
          - panels:
              - assets
          - panels:
              - files
              - inspector
            active: 1
bottom:
  size: 164
  root:
    panels:
      - problems
      - output
hidden:
  - layers
```

<!-- format: editor/diaglog -->
### Editor diagnostics manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `manifest.yaml` inside the zip that Help → Export Diagnostics saves (`diaglog.ManifestName`) | `version: 1` | `diaglog.ParseManifest`, `diaglog.EncodeManifest`, `diaglog.Export` | [Editor](editor.md#editor-diagnostics) |

`editorVersion`, `goVersion` and `nsgoVersion` are the versions the editor was built with, omitted when the build records none; `os` and `arch` are its `GOOS` and `GOARCH`; `projectVersion` is the `version` of the open project's `game.yaml`, omitted without a project. `entries` lists every log file in the zip, sorted by `name`, with its `size` in bytes after redaction. Unknown fields, a second YAML document and any version other than 1 are refused.

```yaml
version: 1
editorVersion: v0.3.0
goVersion: go1.27.3
nsgoVersion: v0.3.4
os: darwin
arch: arm64
projectVersion: 1
entries:
  - name: agent.log
    size: 2048
  - name: editor.log
    size: 512
```

<!-- format: editor/editorcmd -->
### Build info

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| The JSON file an editor command's `-build-hook before\|after -build-info <file.json>` reads; `go tool game release` writes one to a temporary file for each preset | `version: 1` | `editorcmd.ParseBuildInfo`, `editorcmd.MarshalBuildInfo` | [Editor](editor.md#build-hooks-1281) |

`projectDir` and `outputDir` are absolute directories on the machine that runs the hooks; `platform` is the preset's platform, empty for one build of several; `targets` lists its `nsgo build` targets; `channel` is the release channel and `dryRun` marks a dry run; `platform`, `channel` and `dryRun` are omitted when empty or false. `MarshalBuildInfo` writes the fields in this order, indented with two spaces and ending in a newline. Unknown fields, trailing data, any version other than 1, and a `projectDir` or `outputDir` that is missing or not absolute are refused.

```json
{
  "version": 1,
  "projectDir": "/games/cave",
  "platform": "ios",
  "targets": [
    "ios"
  ],
  "outputDir": "/games/cave/dist",
  "channel": "store",
  "dryRun": true
}
```

<!-- format: editor/agentdir -->
### Agent cache

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| The editor's cache of the coding agents found on this machine | `version: 1` | `agentdir.DecodeCache`, `agentdir.EncodeCache` | [Editor](editor.md) |

`agents` lists each agent binary `agentdir.Probe` found: its `name` and `path`, the `version` it printed, whether it is signed in (`signed_in`, `signed_out` or `unknown`), the `models` it offers with their reasoning-effort levels, and when it was `checked`. Unknown fields, a second YAML document, any version other than 1, any other sign-in state, and a model ID or effort level that is not 1 to 128 letters, digits and `. _ : / @ + -`, or that starts with `-`, are refused, by `EncodeCache` as well as `DecodeCache`, which lists the agents sorted by `name`.

```yaml
version: 1
agents:
  - name: claude
    path: /usr/local/bin/claude
    version: 2.1.0 (Claude Code)
    signIn: signed_in
    models:
      - id: opus
        label: Opus
        effort:
          - low
          - medium
          - high
    checked: 2026-11-29T10:00:00Z
  - name: codex
    path: /usr/local/bin/codex
    signIn: unknown
    checked: 2026-11-29T10:00:01Z
```

<!-- format: tooling/genjob -->
### Asset generation job

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.game/generated/<request-id>/job.yaml` | `version: 2` (`genjob.CurrentVersion`); version 1 (`genjob.Version`) is still read | `genjob.Parse`, `genjob.Encode` | [Editor](editor.md) |

The record of one accepted generation request: its `requestId`, the `generator` and `tool` that serve it, the `kind` of asset and its `target` path, the canonical `parameters` sorted by name, the `fingerprint` of its inputs, its lifecycle `state` (`queued`, `running`, `completed`, `cancelled` or `failed`) and `phase`, and the `candidates` stored beside it, sorted by `file`, each with its media type, size and SHA-256. Version 2 adds a candidate's secondary outputs under `files`, sorted by `file`: each is stored beside `job.yaml` and records the clean project-relative `path` it is written to on Pick (a normal or roughness map, a `.material.yaml`, sprite atlas JSON or `.tileset.yaml` draft) with its media type, size and SHA-256; a version 1 record with `files` is refused. Unknown or duplicate fields, a second YAML document and any version other than 1 or 2 are refused.

```yaml
version: 2
requestId: req_123
generator: tex-gen
tool: generate
kind: textures
target: art/stone.png
parameters:
  count: "1"
  prompt: mossy stone
fingerprint: 3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea
state: completed
phase: downloaded
candidates:
  - file: candidate-a.png
    mediaType: image/png
    bytes: 10240
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
    files:
      - file: candidate-a-1.png
        path: art/stone_normal.png
        mediaType: image/png
        bytes: 8192
        sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
      - file: candidate-a-2.yaml
        path: art/stone.material.yaml
        mediaType: application/yaml
        bytes: 120
        sha256: 2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae
```

<!-- format: tooling/assetbuild -->
### Asset build cache

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `.game/assets-cache.yaml`, or the path `assets.cache` in `game.yaml` names | `version: 1` | `game assets` | [Command Line](cli.md#assets) |

```yaml
version: 1
targets:
  - target: atlas:ui
    key: 3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea
    outputs:
      - path: assets/atlases/ui.json
        sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
      - path: assets/atlases/ui.png
        sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

<!-- format: tooling/bench -->
### Benchmark baseline

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `benchmarks/baseline.yaml`, written by `game bench -update` | `version: 1` | `bench.Decode`, `bench.Baseline.Encode` | [Command Line](cli.md) |

```yaml
version: 1
note: Update with go tool game bench -update.
cpu: AMD EPYC 9R45 96-Core Processor
max_regression_pct: {ns_per_op: 25, bytes_per_op: 30, allocs_per_op: 12.5}
benchmarks:
  BenchmarkBatchDraw1000: {ns_per_op: 3500000, bytes_per_op: 80128, allocs_per_op: 1000}
  BenchmarkRaycast: {ns_per_op: 420.5, bytes_per_op: 0, allocs_per_op: 0}
```

<!-- format: online/achievements#progress -->
### Achievement progress

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage`, kept by `achievements.Tracker.Persist` | `version: 1` | `achievements.ParseProgress`, `achievements.EncodeProgress` | [achievements](achievements.md) |

```yaml
version: 1
achievements:
  - id: first-match
    steps: 1
  - id: gem-collector
    steps: 120
    reported:
      gameCenter: 120
      playGames: 100
```

<!-- format: rhythm#calibrations -->
### Latency calibrations

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage`, kept by `rhythm.OffsetStore` | `version: 1` | `rhythm.ParseCalibrations`, `rhythm.EncodeCalibrations` | [rhythm](rhythm.md) |

```yaml
version: 1
devices:
  android/Google Pixel 8:
    audioMs: 41.25
    videoMs: -3
```

<!-- format: replay -->
### Input recording

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.replay.yaml`, written by a `replay.Recorder` | `version: 2` | `replay.Decode`, `replay.Recording.Encode` | [replay](replay.md) |

```yaml
version: 2
seed: 99537266
rate: 60
actions: [left, right, jump]
axes: [move_x]
total_steps: 140
steps:
  - {step: 6, press: [right], axes: {move_x: 1}}
  - {step: 85, press: [jump]}
  - {step: 95, release: [jump]}
  - {step: 130, release: [right], axes: {move_x: 0}}
```

<!-- format: vehicle3d#ghost -->
### Ghost lap

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.ghost.yaml`, written from a `vehicle3d.GhostRecorder` | `version: 1` | `vehicle3d.ParseGhost`, `vehicle3d.EncodeGhost` | [vehicle3d](vehicle3d.md) |

```yaml
version: 1
name: reference lap
rate: 60
interval: 2
lapSteps: 2
frames:
  - p: [0, 0.5, 0]
    r: [0, 0, 0, 1]
  - p: [0, 0.5, 1.25]
    r: [0, 0.0499792, 0, 0.99875]
```

<!-- format: undo -->
### Undo log

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Wherever the game keeps it, such as a save slot; the moves are the game's own move type | `version: 2` (1 is read) | `undo.DecodeLog`, `undo.EncodeLog` | [undo](undo.md) |

```yaml
version: 2
applied: 2
forgotten: 0
moves:
  - dir: right
  - dir: down
  - dir: down
```

<!-- format: statedump -->
### State dump

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.state.yaml`, written by `statedump.WriteFile` | `version: 1` | `statedump.Parse`, `statedump.Encode` | [statedump](statedump.md) |

```yaml
version: 1
seed: 42
rate: 60
steps: 90
scene:
  depth: 1
  current: level
values:
  score: 40
entities:
  - index: 0
    generation: 1
    components:
      - type: pos
        data:
          x: 4
          y: 12
```

<!-- format: tooling/playtest -->
### Playtest configuration

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `playtest.yaml`, read by `go tool game playtest` and `game_playtest` | `version: 1` | `playtest.ParseConfig`, `playtest.EncodeConfig` | [playtest](playtest.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/playtest.v1.json
version: 1
scope:
  project: dungeon-run
  scene: level_01
  template: platformer2d
runs:
  count: 20
  seedStart: 1
  rate: 60
  speed: 1
  maxDuration: 1m30s
bot:
  profile: platformer-runner
  reactionMin: 120ms
  reactionMax: 220ms
metrics:
  - name: finished
    label: Finished
    measure:
      kind: outcome
      key: finished
      aggregate: count
    goal:
      summary: most first-timers clear floor 1
      source: brief.yaml
      min: 16
  - name: deaths
    label: Deaths
    measure:
      kind: event
      key: death
      aggregate: sum
      heatMap: true
```

<!-- format: tooling/playtest#report -->
### Playtest report

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `playtest.report.yaml`, written by `go tool game playtest` and `playtest.SaveReportFile` | `version: 1` | `playtest.ParseReport`, `playtest.EncodeReport` | [playtest](playtest.md) |

```yaml
version: 1
scope:
  project: dungeon-run
  scene: level_01
bot:
  profile: platformer-runner
  reactionMin: 120ms
  reactionMax: 220ms
rate: 60
speed: 1
seedCount: 1
passed: false
metrics:
  - name: finished
    label: Finished
    aggregate: count
    value: 0
    goal:
      summary: most first-timers clear floor 1
      source: brief.yaml
      min: 1
    status: missed
heatMaps:
  - metric: deaths
    event: death
    points:
      - seed: 1
        step: 140
        x: 300
        "y": 144
        tag: slime_pit
runs:
  - index: 1
    seed: 1
    outcome: failed
    reason: out of lives
    steps: 140
    durationSeconds: 2.3333333333333335
    recording: recordings/run_001_seed_1.replay.yaml
    events:
      - kind: death
        step: 140
        timeSeconds: 2.3333333333333335
        x: 300
        "y": 144
        tag: slime_pit
```

<!-- format: tilemap#chunk -->
### Tilemap chunk

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `chunk_<x>_<y>.yaml` (or `.json`), written by `tilemap.DirChunkStore` and `tilemap.EncodeChunkYAML` / `EncodeChunkJSON` | `version: 1` | `tilemap.DecodeChunkYAML`, `tilemap.EncodeChunkYAML`, `tilemap.DecodeChunkJSON`, `tilemap.EncodeChunkJSON` | [tilemap](tilemap.md#sparse-chunked-layers-and-streaming) |

```yaml
version: 1
x: -2
"y": 1
size: 4
runs:
  - 0*5
  - "1"
  - "2147483650"
  - 3*4
  - 0*5
```

<!-- format: tilemap#pattern -->
### Tile pattern

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.pattern.yaml`, reusable sparse multi-cell tile stamps | `version: 1` | `tilemap.DecodePatternYAML`, `tilemap.EncodePatternYAML` | [tilemap](tilemap.md#tile-patterns); schema `https://nsgo.games/schemas/tilepattern.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tilepattern.v1.json
version: 1
name: arch_door
width: 2
height: 2
cells:
  - x: 0
    "y": 0
    gid: 5
    flipH: true
    alt: 1
  - x: 1
    "y": 0
    gid: 5
  - x: 0
    "y": 1
    gid: 6
    flipD: true
```

## JSON files

These formats are JSON: a program writes most of them for itself, and the rest are what other services and tools exchange. Each guide shows their fields.

<!-- format: save -->
### Save slot

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<slot>.json` and `<slot>.json.bak` in a directory, or a key in `core.Storage` | the envelope's `version`, the game's own schema version, upgraded by its migrations | `save.Store.Save`, `save.Store.Load` | [save](save.md) |

```json
{"version":2,"data":{"level":4,"coins":120,"name":"Ann"}}
```

`data` holds the game's own value as `encoding/json` writes it, such as a struct with a `quest.Snapshot` and an inventory snapshot.

<!-- format: save#settings -->
### Player settings

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| The `settings` slot of a save backend, such as `settings.json`, or a key in `core.Storage`, apart from the save slots | the envelope's `version`, upgraded by the settings store's migrations | `save.SettingsStore` | `save.Settings`: `audio`, `bindings`, `display`, `locale`, `accessibility` and `custom`, or the game's own type |

```json
{"version":1,"data":{"audio":{"master":1,"groups":{"music":1,"sfx":1,"ui":1},"muted":false},"bindings":{"jump":["Space"]},"display":{"fullscreen":false,"display_index":0,"scale_mode":"fit","integer_scale":false,"frame_cap":0,"vsync":true,"auto_drop_low_power":true,"quality":"auto"},"locale":"en","accessibility":{"captions":false,"caption_scale":1,"color_blind_mode":"none","reduce_motion":false,"high_contrast":false,"screen_shake":1,"game_speed":1}}}
```

<!-- format: worldmap#state -->
### World map discovery

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a save slot | `version: 1` | `worldmap.State` as JSON | [worldmap](worldmap.md) |

```json
{"version":1,"current":"hall","visited":["cave","hall"],"revealed":["crypt"],"markers":[{"id":"m1","kind":"pin","room":"hall","x":12,"y":4,"label":"Key"}]}
```

<!-- format: quest#snapshot -->
### Quest progress

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a save slot, as JSON or YAML | `version: 1` | `quest.Log.Snapshot`, `quest.Log.Restore`, `quest.Log.RestoreContent` | [quest](quest.md) |

```json
{"version":1,"quests":[{"id":"find-key","state":"active","progress":{"rats":3}},{"id":"intro","state":"completed"}]}
```

`state` is `active`, `completed`, `failed` or `abandoned`; a quest that has not started is left out, as is an objective with no progress.

<!-- format: progression#progress -->
### Level progression progress

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a `save.Store` slot, as JSON | `version: 1` | `progression.SaveProgress`, `progression.LoadProgress`, `progression.Progress` | [progression](progression.md) |

```json
{"version":1,"levels":{"meadow-1":{"stars":3,"value":3,"direction":"lower"},"meadow-2":{"stars":2,"value":1450}}}
```

<!-- format: fog -->
### Fog of war

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a save slot | `version: 2` (`version: 1` also read) | `fog.Fog` as JSON | [fog](fog.md) |

```json
{"version":2,"width":3,"height":2,"tileWidth":8,"tileHeight":8,"opaque":[".#.","..."],"elevation":[[0,2,0],[0,0,0]],"nextSource":2,"sources":[{"id":1,"team":2,"col":2,"row":1,"radius":1,"angle":0.5,"spread":1.57,"elevation":1},{"id":2,"team":1,"col":0,"row":0,"radius":0}],"teams":[{"team":1,"explored":["#..","..."]},{"team":2,"explored":[".##",".##"]}]}
```

<!-- format: entities -->
### World snapshot

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Inside a save slot; only components registered with `RegisterCodec` | none | `entities.World.Snapshot`, `entities.World.Restore` | [entities](entities.md) |

```json
{"entities":[{"index":0,"generation":1,"components":[{"type":"health","data":{"hp":10}},{"type":"position","data":{"x":3,"y":4}}]},{"index":1,"generation":1,"components":[{"type":"position","data":{"x":-1,"y":0.5}}]}]}
```

`type` is the name a component's codec was registered under with `RegisterCodec`, and `data` is the component as `encoding/json` writes it.

<!-- format: input -->
### Input bindings

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage` | `version: 1` | `input.Actions.Save`, `input.Actions.Load` | [input](input.md) |

```json
{"version":1,"actions":{"fire":[{"kind":"mouse_button","button":"left"}],"jump":[{"kind":"key","key":"space"},{"kind":"gamepad_button","button":"south"}]},"axes":{"move_x":{"negative":"left","positive":"right"}}}
```

<!-- format: tooling/gamedebug -->
### Console tunables

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage`, `gamedebug.console.tunables` by default | none | `gamedebug.Console.SaveTunables`, `gamedebug.Console.LoadTunables` | An object of each tunable's name and value |

```json
{"cheat.god":false,"level.name":"cave_1","player.lives":3,"player.speed":1.5}
```

The names are those the game registered with `RegisterFloat`, `RegisterInt`, `RegisterBool` and `RegisterString`; `LoadTunables` skips a name nothing registered, refuses a value outside its range or of the wrong JSON type, and applies none of the values when it refuses one.

<!-- format: tooling/gamedebug#vlog -->
### Visual log

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| Any `.jsonl` file the game or a tool saves a `gamedebug.VLog` to | `version: 1` on the header line | `gamedebug.VLog.WriteJSONL`, `gamedebug.ReadVLog` | [gamedebug](gamedebug.md#visual-log) |

```json
{"format":"gamedebug.vlog","version":1}
{"type":"entry","step":120,"entity":"enemy-3","category":"ai","level":"warn","message":"path blocked, repathing"}
{"type":"entry","step":120,"entity":"enemy-3","category":"stats","level":"info","fields":[{"name":"health","value":"40"}]}
{"type":"shape","step":120,"entity":"enemy-3","kind":"path","points":[[0,0,0],[4,0,2],[6,0,8]]}
```

The first line is the header; every entry follows in recorded order, then every shape. `step` is the fixed step the record was made at, `level` is `info`, `warn` or `error`, an entry carries a `message`, the `fields` of a category snapshot, or both, and a shape carries `points` as world-space `[x, y, z]` plus optional `category`, `radius`, `text`, and `color` fields. `ReadVLog` refuses a missing or unknown header, an unknown `type` or `level`, and unknown fields.

<!-- format: tooling/gamedebug#movie -->
### Movie manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `movie.yaml` written beside `frame-000001.png` (and optional `audio.wav`) by `gamedebug.RecordMovie` or `gamedebug.StartMovie` | `version: 1` | `gamedebug.ParseMovieManifest`, `gamedebug.LoadMovieManifest`, `gamedebug.EncodeMovieManifest` | [gamedebug](gamedebug.md#deterministic-movie-frames) |

```yaml
version: 1
fps: 30
rate: 60
frames: 120
steps: 240
size:
  width: 640
  height: 360
seed: 42
replay: replays/boss.replay.yaml
audio: audio.wav
audioSampleRate: 48000
audioChannels: 2
```

`fps` must divide `rate`, `steps` must equal `frames * (rate / fps)`, and `size` holds positive pixel dimensions whenever `frames > 0`. `audio` is `"video-only"` (omitting `audioSampleRate` and `audioChannels`) or `"audio.wav"` (requiring positive `audioSampleRate` and `audioChannels`). `ParseMovieManifest` refuses unknown fields, trailing documents and unsupported versions.

<!-- format: tooling/devstate -->
### Dev session snapshot

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A file or a key in `core.Storage` that a game restores its state from after a rebuild | a hash of the state's Go type, which skips the restore when it changed | `devstate.Store.Save`, `devstate.Store.LoadSnapshot` | `devstate.SessionSnapshot` |

```json
{"scene_id":"level-1","schema_hash":"90b889efbda2b1fbe5fd7122b8919ac57b14cef258a4a60664a39e4ee3caee5b","loop_tick":1200,"loop_elapsed":20000000000,"payload":"eyJsZXZlbCI6Mn0=","saved_at":"2026-11-24T09:15:02Z"}
```

`payload` is the game's state as `encoding/json` writes it, in base64, and `loop_elapsed` is in nanoseconds.

<!-- format: sessionstats -->
### Playtest event log

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<session>.jsonl` in the directory passed to `sessionstats.CreateEventLog`, or any writer passed to `sessionstats.NewEventLog` | `v: 1` on each line | `sessionstats.EventLog`, `sessionstats.DecodeEvent`, `sessionstats.ReadEvents` | [sessionstats](sessionstats.md#event-log) |

```json
{"v":1,"t":0.5,"session":"playtest-1","type":"position","x":1,"y":0,"z":-2}
{"v":1,"t":12.25,"session":"playtest-1","type":"death","x":4.5,"y":0,"z":-7,"fields":{"cause":"spikes","lives":2}}
```

`t` is seconds of game time since the log started, `x`, `y` and `z` are the world position, and `fields`, omitted when empty, holds the game's own values. `ReadEvents` refuses an unknown key, a missing one other than `fields` and another version.

<!-- format: online/liveops -->
### Cloud save payload

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<prefix><slot>.json` in a platform's cloud storage, such as `save.main.json` | `version: 1` | `liveops.EncodeCloudSave`, `liveops.DecodeCloudSave` | [liveops](liveops.md) |

```json
{
  "format": "nsgo-cloud-save",
  "version": 1,
  "revision": 3,
  "hash": "sha256:b30e459ab9ad862b330d89d42e3422a3e3193071345b1de6b9e4038b27f2ee01",
  "modified": "2026-11-24T09:15:02Z",
  "device": "phone-1",
  "data": "{\"version\":2,\"data\":{\"level\":4}}"
}
```

`hash` is the SHA-256 of the save's bytes, which `data` holds as text, or `data_base64` in base64 when they are not UTF-8.

<!-- format: online/liveops#sync -->
### Cloud sync state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key per slot in `core.Storage`, `<StateKey>.<slot>`, such as `liveops.cloudsync.main` | `version: 1` | `liveops.CloudSyncer`, which keeps it for itself | [liveops](liveops.md) |

```json
{"version":1,"revision":3,"hash":"sha256:b30e459ab9ad862b330d89d42e3422a3e3193071345b1de6b9e4038b27f2ee01","local_modified":"2026-11-24T09:15:02Z","local_hash":"sha256:b30e459ab9ad862b330d89d42e3422a3e3193071345b1de6b9e4038b27f2ee01"}
```

It records the cloud revision and content hash both sides held after the last sync, and when this device last wrote the local copy.

<!-- format: online/liveops#review -->
### Review prompt state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage`, `StorageKey` (default `liveops.review_prompt`) | `version: 1` | `liveops.ReviewPrompt`, which keeps it for itself | [liveops](liveops.md#review-prompts) |

```json
{"version":1,"appVersion":"1.2.0","firstLaunch":"2026-03-01T10:00:00Z","sessions":4,"positiveMoments":3,"lastPromptedAt":"2026-03-05T14:30:00Z","lastPromptedVersion":"1.2.0"}
```

It records the current app version, first-launch timestamp, lifetime session count, per-version positive moments, and the timestamp and version of the last store rating request. Any unrecognised field, invalid timestamp or unsupported version fails closed without overwriting the key.

<!-- format: online/liveops#consent -->
### Consent records

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage`, `Key` (default `liveops.consent`) | `version: 1` | `liveops.Consent`, which keeps it for itself | [liveops](liveops.md#privacy-and-consent-1647) |

```json
{"version":1,"records":{"analytics":{"choice":"denied","at":"2026-11-30T10:00:00Z","policy":"2026-11","source":"prompt"},"crash":{"choice":"granted","at":"2026-11-30T10:00:00Z","policy":"2026-11","source":"prompt"}}}
```

It records each declared purpose's choice (`"unknown"`, `"granted"`, or `"denied"`), UTC timestamp, privacy policy version, and source (`"prompt"`, `"settings"`, `"default"`, `"gpc"`, or `"migration"`). Any unknown field, trailing data, unrecognised choice or unsupported version fails closed across every regime without overwriting the key until the player saves new choices.

<!-- format: online/liveops#age-gate -->
### Age gate record

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A key in `core.Storage`, `Key` (default `age_gate`) | `version: 1` | `liveops.AgeGate`, which keeps it for itself | [liveops](liveops.md#age-gate-and-child-mode) |

```json
{"version":1,"band":"under13","asked_at":"2026-11-30T10:00:00Z"}
```

It records only the player's declared age band (`"under13"`, `"13to15"`, `"16to17"`, or `"adult"`) and the UTC RFC 3339 timestamp when the question was answered — never a date of birth. Any unknown field, trailing data, unrecognised band, zero timestamp or unsupported version fails closed into child mode without overwriting the key.

<!-- format: online/liveops#batch-state -->
### Analytics batch queue state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<queue>.state.json` beside `BatchOptions.Path` | `version: 1` | `liveops.BatchProvider` | [liveops](liveops.md#analytics) |

```json
{"version":1,"install":"0123456789abcdef0123456789abcdef","seq":42,"session":"fedcba9876543210fedcba9876543210","last_active":"2026-12-01T10:00:00Z"}
```

It keeps the random per-install identifier, monotonic sequence number, active session ID and last-active UTC timestamp so offline retries remain idempotent across restarts. `Purge` deletes both the queue and state files and rotates `install`.

<!-- format: online/liveops#news-cache -->
### News feed cache

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `news-cache.json` inside `NewsOptions.CacheDir` (or `NewsOptions.StorageKey` in `core.Storage`) | `version: 1` | `liveops.News` | [liveops](liveops.md#news-and-announcements) |

```json
{"version":1,"etag":"\"0123456789abcdef0123456789abcdef\"","posts":[{"id":"patch-1-2","title":{"en":"Patch 1.2 is live"},"body":{"en":"Balance changes and a new arena."}}],"readIds":["patch-1-2"]}
```

It stores the last `ETag` returned by `GET /v1/news`, the cached filtered posts for offline startup display, and the sorted list of post IDs the player has marked read.

<!-- format: online/liveops#remoteconfig-cache -->
### Remote config client cache

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `RemoteConfigOptions.CachePath` (or `core.Storage` key `liveops.remoteconfig.cache`) | `version: 1` | `liveops.RemoteConfig` | [liveops](liveops.md#signed-remote-config-and-ab-experiments) |

```json
{"version":1,"etag":"\"0123456789abcdef0123456789abcdef\"","serial":1,"mode":"document","document":"version: 1\nserial: 1\n"}
```

It stores the last verified signed `remoteconfig.yaml` (or signed `GET /v1/config` response in `server` mode), its HTTP `ETag`, and its `serial` for offline fallback and anti-rollback protection. `NewRemoteConfig` re-verifies the Ed25519 signature on load and falls back to embedded defaults if the cache is tampered with or corrupt.
<!-- format: online/liveops/analytics#events -->
### Analytics collector daily log

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<yyyy-mm-dd>.jsonl` in `analytics.FileSinkOptions.Dir`, one UTC day per file | `v: 1` on each line | `analytics.FileSink`, `analytics.EncodeRecord`, `analytics.DecodeRecord`, `analytics.ReadDay` | [liveops](liveops.md#analytics) |

```json
{"v":1,"received_at":"2026-12-01T10:00:02.100Z","time":"2026-12-01T10:00:00.000Z","name":"level_complete","account":"acct-7","source":"client","install":"0123456789abcdef0123456789abcdef","session":"fedcba9876543210fedcba9876543210","seq":1,"app_version":"1.2.0","platform":"ios","locale":"en-US","properties":{"level":3,"won":true}}
```

Each line is one deduplicated event in UTC RFC 3339 millisecond format for ingestion into any warehouse. `FileSink` also writes per-account first-seen/last-seen timestamps and custom scalar properties to `profiles.json` in the same directory.

<!-- format: online/leaderboard/selfhost#admin -->
### Leaderboard operator state

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<dir>/_admin.yaml` in a `leaderboardd -data` directory | `version: 1` | `selfhost.ParseAdminState`, `selfhost.AdminState.Marshal`, `selfhost.FileStore` | [leaderboard/selfhost](leaderboard-selfhost.md#operator-routes) |

```yaml
version: 1
hidden:
  - board: weekly-sprint
    account: acct-9
    until: 2026-12-07T00:00:00Z
    reason: under review
    by: op:ada
    at: 2026-11-30T10:00:00Z
resets:
  - board: weekly-sprint
    at: 2026-11-25T10:00:00Z
```

`hidden` lists the accounts an operator hid, at most one per board and account, sorted by board and account: `until` is when the hiding ends and is absent for one that lasts until unhidden, `reason` (up to 256 bytes) and `by` (the operator) are for operators only, and `at` is when it began. `resets` lists the manual resets of daily, weekly and monthly boards, sorted by board and time, each `at` in whole seconds; the period a reset began has the ID `20261125T100000Z`. Times are written in UTC. The SQL stores keep the same in the `leaderboard_hidden` and `leaderboard_resets` tables.

<!-- format: online/leaderboard/selfhost#records -->
### Leaderboard records

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<dir>/<board>/<period>.jsonl`, a line per new best score | none | `selfhost.FileStore` | [leaderboard/selfhost](leaderboard-selfhost.md) |

```json
{"account":"3f9a...","score":4200,"achieved":"2026-11-24T09:15:02.5Z"}
```

<!-- format: online/netplay -->
### Packet capture

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `*.capture.jsonl` / `*.jsonl`, one JSON object per captured `Send` or `Recv` | `version: 1` | `netplay.NewCaptureTransport`, `netplay.ReadCapture`, `netplay.ParseCaptureRecord`, `netplay.EncodeCaptureRecord` | [netplay](netplay.md#packet-capture-and-inspection) |

```json
{"version":1,"t":16000000,"dir":"send","peer":2,"ch":1,"seq":1,"payload":"IwEAAAAB"}
```

Each line records one plaintext transport packet (`t` elapsed nanoseconds since capture start, `dir` `"send"` or `"recv"`, `peer`, `ch`, `seq`, and base64 `payload`) for inspection with `game net decode` and `game net stats`. Capture files contain player inputs and game state.

<!-- format: online/netplay#layout -->
### Entity layouts

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.layout.yaml` file describing a game's replicated entity kinds | `version: 1` (`netplay.LayoutVersion`) | `netplay.ParseLayoutYAML`, `netplay.EncodeLayoutYAML` | [netplay](netplay.md#replication-entity-layout-files) |

Each layout has a unique non-zero `kind` and `name` and at least one field. A field has a unique `name` and a wire `type`, and optionally `quant` (`bits` from 1 to 32 over `min` to `max`), `sync` (`always`, `on_change`, `spawn` or `never`), `interpolate` (`none`, `linear`, `slerp`, `angle`, `step`, or `hermite`), `every` (the snapshot interval at which it is sent), and `owner` (`server` by default, or `client` to allow a client-owned entity's owner to update the field). Unknown fields, a second YAML document and any version other than 1 are refused.

```yaml
version: 1
layouts:
  - kind: 1
    name: soldier
    fields:
      - name: position
        type: vec2
        quant:
          min: -1024
          max: 1024
          bits: 16
        sync: always
        interpolate: linear
      - name: health
        type: u8
        sync: on_change
        every: 2
```

<!-- format: online/netplay#replication -->
### World replication configuration

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `net/replication.yaml` declaring spawnable prefab kinds, optional spawn limit, and synced components | `version: 1` (`netplay.ReplicationConfigVersion`) | `netplay.ParseReplicationYAML`, `netplay.EncodeReplicationYAML` | [netplay](netplay.md#world-replication-worldsync); schema `https://nsgo.games/schemas/replication.v1.json` |

`prefabs` maps unique non-zero wire `kind` numbers to prefab names (`worldsync.PrefabsFromDocument` binds them to `*entities.Prefab` templates and checks the 64-bit `PrefabTableHash` on every snapshot). `spawnLimit` caps live server spawns (`0` means unlimited; negative values are refused). `components` lists synced component names with optional `sync` (`always`, `on_change`, `spawn`, or `never`), `interpolate` (`none`, `linear`, `slerp`, `angle`, `step`, or `hermite`), `every` tick interval, and `owner` (`server` or `client`). Unknown fields, trailing YAML documents, and any version other than 1 are refused, and `EncodeReplicationYAML` writes prefabs sorted by ascending `kind` and components sorted by ascending `name`.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/replication.v1.json
version: 1
spawnLimit: 128
prefabs:
  - kind: 1
    prefab: soldier
  - kind: 2
    prefab: crate
components:
  - name: aim
    sync: always
    owner: client
  - name: health
    sync: on_change
  - name: team
    sync: spawn
  - name: transform
    sync: always
    interpolate: linear
```

<!-- format: online/audit -->
### Audit log

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<yyyy-mm-dd>.jsonl` in the directory `audit.Options.Dir` names, one file per UTC day, appended to only | `v: 1` on each line | `audit.Open`, `audit.Writer.Log` | [gameserver](gameserver.md#audit-log) |

```json
{"v":1,"time":"2026-11-28T09:15:02.500Z","actor":"admin:ada","action":"peer.kick","subject":"peer:42","data":{"reason":"cheating"}}
```

`time` is UTC, RFC 3339 with milliseconds; `actor` is an account ID, `"system"` or an admin token subject; `subject` names the peer, account or board/slot the `action` acted on; `data` holds the action's details and is omitted when empty.

<!-- format: l10n#catalog -->
### String table

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.json` file per locale, flat, nested or with CLDR plural forms | none | `l10n.Catalog.LoadJSON` | [l10n](l10n.md) |

```json
{
	"menu": {"play": "Play"},
	"hud": {"score": "Score: {score}"},
	"coins": {"zero": "No coins", "one": "{count} coin", "other": "{count} coins"}
}
```

JSON string tables use the same template syntax as YAML string tables (plain and styled placeholders, inline `plural` and `select` choices with nesting, and `{@key}` references) and parse every template strictly on load.

<!-- format: anim3d -->
### Clip events

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A JSON sidecar beside a model, or the `extras` of a glTF animation | `version: 2` (`anim3d.EventsSidecarVersion`; version 1, without `duration`, still loads) in a sidecar; unknown fields, duplicate keys and negative durations refused | `anim3d.LoadEventsSidecar`, `anim3d.MarshalEventsSidecar`, `anim3d.LoadEventsFromGLTFExtras` | [anim3d](anim3d.md), [3D Models from Blender](3d-models-blender.md) |

```json
{
  "version": 2,
  "clips": {
    "attack": [
      {
        "time": 0.3,
        "duration": 0.2,
        "name": "hitbox"
      },
      {
        "time": 0.4,
        "name": "hit",
        "data": {
          "damage": 12
        }
      }
    ],
    "run": [
      {
        "time": 0.25,
        "name": "footstep",
        "payload": "left"
      },
      {
        "time": 0.75,
        "name": "footstep",
        "payload": "right"
      }
    ]
  }
}
```

<!-- format: anim3d#pair -->
### Paired clips

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| The `extras.nsgo_pair` object of each glTF animation of a pair | none; unknown fields and duplicate keys refused | `anim3d.LoadPairsFromGLTFExtras`, `anim3d.ClipFromGLTF`; paired by `anim3d.NewClipPair` and `anim3d.Library.Pair` | [anim3d](anim3d.md#paired-animations) |

`role` (`a` or `b`) and `partner` (the other animation's name) are required. `offset` is B's root relative to A's root at frame 0, on either animation or both (then equal within 1e-4): `translation` is three numbers (default zero) and `rotation` an `[x, y, z, w]` quaternion (default identity, normalized on load, never zero). The two animations must name each other, take opposite roles and last equally long within a millisecond.

```json
{
  "animations": [
    {
      "name": "handshake_a",
      "extras": {
        "nsgo_pair": {
          "role": "a",
          "partner": "handshake_b",
          "offset": {
            "translation": [0, 0, -1.2],
            "rotation": [0, 1, 0, 0]
          }
        },
        "nsgo_events": [{"time": 0.6, "name": "grab"}]
      }
    },
    {
      "name": "handshake_b",
      "extras": {
        "nsgo_pair": {
          "role": "b",
          "partner": "handshake_a"
        },
        "nsgo_events": [{"time": 0.6, "name": "grab"}]
      }
    }
  ]
}
```

<!-- format: anim3d#bonemap -->
### Bone map

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.bonemap.yaml` file beside a model | `type: boneMap`, `version: 1` | `anim3d.DecodeBoneMap`, `anim3d.EncodeBoneMap`, `anim3d.GuessBoneMap`, `anim3d.GuessProfileBoneMap`; used by `anim3d.Retarget` and cutscene `sourceBoneMap` / `boneMap` | [anim3d](anim3d.md) |

`profile` is `humanoid` (`anim3d.HumanoidBones`), `quadruped` (`anim3d.QuadrupedBones`) or a custom name whose `roles` list each role and its `parent`, parents first; the first role carries root motion. The humanoid profile's roles beyond the body and limbs (`UpperChest`, the shoulders, toes, jaw, eyes and three bones per finger, `anim3d.HumanoidOptionalBones`) are optional, and `GuessBoneMap` maps them when a rig has them without reporting them missing. `bones` maps roles to the model's bone names, sorted by role, and the optional `chains` map chain names (`Tail`, `LeftWing`) to bones from base to tip, which retarget onto the same-named chain whatever its bone count. Unknown fields, empty names, a bone named twice across roles and chains, roles under a built-in profile name, a parent listed after its role, a mapped role a custom profile does not list, and any type other than `boneMap` or version other than 1 are refused.

```yaml
type: boneMap
version: 1
profile: humanoid
bones:
  Head: mixamorig:Head
  Hips: mixamorig:Hips
  LeftHand: mixamorig:LeftHand
  RightHand: mixamorig:RightHand
  Spine: mixamorig:Spine
```

```yaml
type: boneMap
version: 1
profile: bird
roles:
  - name: Body
  - name: Neck
    parent: Body
bones:
  Body: body
  Neck: neck
chains:
  LeftWing:
    - wing1.L
    - wing2.L
```

<!-- format: assets/remote -->
### DLC pack manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.json` file the game downloads, listing the packs it can install | none; each pack has its own `version` | `remote.ParsePackManifest` | [assets](assets.md) |

```json
{"packs": [{"id": "forest", "url": "https://cdn.example.com/forest.zip", "version": "1.0.0", "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"}]}
```

<!-- format: assets/remote#catalog -->
### Signed DLC catalog

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `catalog.json`, written by `game dlc build` and fetched by `DLCManager.FetchCatalog` | `version: 1` | `remote.ParseCatalog`, `remote.EncodeCatalog`, `remote.SignCatalog`, `remote.VerifyCatalog` | [assets](assets.md#downloadable-packs-dlc) |

`serial` is a strictly positive integer that increases on every update for rollback protection; `signature` is a hex- or base64-encoded Ed25519 signature over `Catalog.CanonicalBytes()` (`version`, `serial`, and `packs` sorted by `id`, covering each pack's `id`, `group`, `url`, `version`, `min_build`, `max_build`, `size`, lowercase `sha256`, and optional `deltas`). Unknown fields, duplicate keys, trailing data, a zero `serial`, duplicate pack IDs, duplicate delta base versions, and malformed hashes or signatures are refused.

```json
{
  "version": 1,
  "serial": 1,
  "packs": [
    {
      "id": "forest",
      "group": "forest",
      "url": "https://cdn.example.com/packs/forest-1.2.0.zip",
      "version": "1.2.0",
      "min_build": 42,
      "size": 1048576,
      "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
    }
  ],
  "signature": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
```

<!-- format: tooling/dlc -->
### DLC pack definition

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.pack.yaml` file passed to `game dlc build` | `version: 1` | `tooling/dlc.ParseDefinition`, `EncodeDefinition` | `id`, `group`, `packVersion`, build bounds and include/exclude globs |

The definition selects files from the built asset directory. Unknown fields and extra YAML documents are refused. `id` and `packVersion` name the archive `<id>-<packVersion>.zip`, so they may hold only letters, digits, `.`, `_` and `-` and may not start with `.`.

```yaml
version: 1
id: forest-expansion
group: levels
packVersion: 1.2.0
minBuild: 120
include: [levels/forest/**, music/forest*.m4a]
exclude: ['**/*.psd']
```

<!-- format: assets/remotefile#manifest -->
### Remote asset manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `remote.yaml`, written by `game assets` when `assets.remote` is configured | `version: 1` | `remote.ParseManifest`, `remote.EncodeManifest`, `remote.SignManifest`, `remote.VerifyManifest`, `remote.AcceptManifest` | [assets](assets.md#remote-assets) |

Optional `serial` (monotonic revision counter) and `signature` (hex- or base64-encoded Ed25519 signature over `Manifest.CanonicalBytes()`) enable cryptographic integrity and rollback protection when `Options.PublicKey`, `Options.MinSerial`, or `Options.ManifestStore`/`Options.Storage` are configured.

```yaml
version: 1
base: https://cdn.example.com/game/
files:
  - uri: asset:music/theme.m4a
    path: music/theme.9f86d081.m4a
    size: 48120
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
  - uri: asset:sprites/hero.png
    path: sprites/hero.60303ae2.png
    size: 8192
    sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

<!-- format: assets/remotefile#cache -->
### Remote asset cache index

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `index.yaml` inside a `DirCache` directory | `version: 1` | `remote.DirCache` | [assets](assets.md#remote-assets) |

```yaml
version: 1
entries:
  - sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
    size: 8192
    accessed: 1732742400000000001
  - sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
    size: 48120
    accessed: 1732742400000000002
```

<!-- format: editor/thumbcache -->
### Thumbnail cache manifest

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `manifest.json` inside `thumbcache.Config.CacheDir`, which the editor sets to `.nsgo/cache/thumbs/` in the project, beside the cached `<hash>.png` thumbnails | `version: 1` | `thumbcache.Service` | [Editor](editor.md#asset-drawer-1052) |

```json
{
  "version": 1,
  "rendererVersion": "thumbcache.v1",
  "entries": [
    {
      "path": "art/coin.png",
      "kind": "image",
      "hash": "60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752",
      "file": "60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752.png",
      "sizeBytes": 2048,
      "sourceWidth": 16,
      "sourceHeight": 16,
      "lastUsedUnixNano": 1732742400000000001
    },
    {
      "path": "mesh:box",
      "kind": "mesh",
      "hash": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
      "file": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08.png",
      "sizeBytes": 4096,
      "sourceWidth": 128,
      "sourceHeight": 128,
      "lastUsedUnixNano": 1732742400000000002
    }
  ]
}
```

Each entry, sorted by `path` (a project file, or `mesh:<name>` for a built-in primitive), records the thumbnail's `kind`; the SHA-256 `hash` of `rendererVersion`, the thumbnail size, the kind, the path and the bytes of the file and its dependencies; the cached PNG `file` named after that hash and its `sizeBytes`, which count against the LRU byte budget; `sourceWidth` and `sourceHeight`, the decoded image's size or the rendered thumbnail's, omitted when 0; and `lastUsedUnixNano`. The manifest is a disposable cache: one that does not parse or has another `version` or `rendererVersion` is deleted together with the cached PNGs, and an entry without a `path`, `hash` or plain `file` name is skipped.

<!-- format: tooling/sizecheck -->
### WebAssembly size budget

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.json` file passed to `game size -budget` when it checks a `.wasm`, such as `benchmarks/web-budget.json` | none | `sizecheck.LoadBudget` | [Package Size Budgets](package-size-budgets.md) |

```json
{
  "target": "./internal/sizeprobe",
  "ldflags": "-s -w",
  "max_raw_bytes": 8388608,
  "max_gzip_bytes": 2359296,
  "note": "WebAssembly size budget for ./internal/sizeprobe"
}
```

<!-- format: tooling/sizecheck#mobile -->
### Mobile package size budget

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| A `.json` file passed to `game size -budget` when it checks an `.aab`, `.apk` or `.ipa`, such as `benchmarks/android-aab-budget.json` | none | `sizecheck.LoadMobileBudget` | [Package Size Budgets](package-size-budgets.md) |

```json
{
  "max_total_bytes": 52428800,
  "max_per_abi_bytes": 20971520,
  "max_category_bytes": {
    "native_libs": 36700160,
    "dex": 5242880
  },
  "note": "Release budget for MyGame Android AAB"
}
```

<!-- format: internal/apiref -->
### API reference

| Files | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `api.json`, published at `https://nsgo.games/api.json` | `version: 2` | `apiref.Marshal`, `apiref.Unmarshal` | [Packages](packages.md) |

```json
{
  "version": 2,
  "module": "example.com/mygame",
  "moduleVersion": "v0.3.0",
  "packages": [
    {
      "importPath": "example.com/mygame/score",
      "name": "score",
      "dir": "score",
      "page": "score",
      "status": "stable",
      "synopsis": "Package score keeps a player's score.",
      "doc": "Package score keeps a player's score.\n",
      "consts": [],
      "vars": [],
      "funcs": [
        {
          "name": "Add",
          "anchor": "Add",
          "decl": "func Add(a, b int) int",
          "doc": "Add returns a plus b.\n",
          "file": "score/score.go",
          "line": 4
        }
      ],
      "types": []
    }
  ]
}
```

## Other tools' formats

These are read as the tools that make them write them, never converted into a form of this repository's own.

<!-- format: tilemap -->
### Tiled map

| Files | Read by | Guide |
| --- | --- | --- |
| Tiled XML (`.tmx`) and JSON (`.tmj`) maps with embedded or external (`.tsx`, `.tsj`) tilesets and CSV, XML, or base64 (`uncompressed`, `zlib`, `gzip`) tile data | `tilemap.LoadTiled`; `rooms.FromTiledLayer` makes rooms from an object layer | [tilemap](tilemap.md), [rooms](rooms.md) |

<!-- format: tilemap#world -->
### Tiled world

| Files | Read by | Guide |
| --- | --- | --- |
| Tiled world files (`.world`), listing map placements and regex filename patterns with multipliers and offsets | `tilemap.ParseTiledWorld`, `tilemap.LoadTiledWorld` | [tilemap](tilemap.md) |

<!-- format: tilemap#ldtk -->
### LDtk project

| Files | Read by | Guide |
| --- | --- | --- |
| LDtk projects (`.ldtk`) | `tilemap.LoadLDtk`, `tilemap.LoadLDtkAll`, `tilemap.LoadLDtkWorld`; `rooms.FromLDtk` makes rooms from a world's levels | [tilemap](tilemap.md), [rooms](rooms.md) |

<!-- format: sprite -->
### Sprite atlas

| Files | Read by | Guide |
| --- | --- | --- |
| TexturePacker "JSON (Hash)" and "JSON (Array)", Aseprite `json-hash` and `json-array`; `game pack` writes TexturePacker's JSON (Hash) | `sprite.LoadAtlas` | [sprite](sprite.md) |

<!-- format: text -->
### Fonts

| Files | Read by | Guide |
| --- | --- | --- |
| AngelCode BMFont in text, XML or JSON; msdf-atlas-gen JSON for signed-distance-field fonts | `text.LoadBMFont`, `text.LoadSDFFont` | [text](text.md) |

<!-- format: gltf -->
### glTF model

| Files | Read by | Guide |
| --- | --- | --- |
| glTF 2.0 (`.gltf` with its buffers, or `.glb`), including Draco and meshopt compression; OBJ (`.obj`), STL (`.stl`), PLY (`.ply`), FBX (`.fbx`, binary v7100–v7700 and ASCII), 3MF (`.3mf`), Collada (`.dae`), PCD (`.pcd`, ASCII, binary, and LZF `binary_compressed`), and OpenUSD / USDZ (`.usdz`, `.usda`, `.usdc`, `.usd`) model/point-cloud files; NRRD (`.nrrd`/`.nhdr`, raw, gzip, and ASCII) 3D scalar volumes | `gltf.Load`, `gltf.LoadFS`, `gltf.LoadModelFS`, `gltf.LoadOBJTopology`, `gltf.LoadOBJTopologyFS`, `gltf.LoadPLY`, `gltf.LoadFBX`, `gltf.Load3MF`, `gltf.LoadCollada`, `gltf.LoadPCD`, `gltf.LoadUSD`, `gltf.LoadUSDZ`, `gltf.LoadUSDA`, `gltf.LoadUSDC`, `render3d.LoadPCD`, `render3d.LoadNRRD` | [3D Models from Blender](3d-models-blender.md) |

<!-- format: world3d -->
### Grid map mesh library

| Files | Read by | Guide |
| --- | --- | --- |
| A glTF 2.0 document whose top-level nodes become the library's tiles, each merged with its child nodes by their transforms and bounded by their `POSITION` accessors | `world3d.LoadMeshLibraryFromGLTF` | [world3d](world3d.md) |

<!-- format: tooling/gamedebug#trace -->
### Profiler trace

| Files | Written by | Guide |
| --- | --- | --- |
| Chrome's trace event JSON, opened in Perfetto or `chrome://tracing` | `gamedebug.Profiler.WriteChromeTrace` | `gamedebug.Profiler` |

<!-- format: flow#vars -->
### Game variables and switches

| Files | Version | Read / written by | Guide |
| --- | --- | --- | --- |
| `vars.yaml` or `*.vars.yaml` declaring project-wide switches (`bool`) and variables (`int`, `float`, `string`), defaults, optional ranges and docs | `1` (`flow.VarsFormatVersion`) | `flow.ParseVars`, `flow.LoadVarsFS`, `flow.EncodeVars` | [flow](flow.md) |

```yaml
version: 1
vars:
  - name: bridge_repaired
    kind: bool
    doc: True once the east bridge has been repaired.
  - name: gold
    kind: int
    default: 50
    min: 0
    max: 9999
    doc: Player gold coins.
```

<!-- format: flow#mapevent -->
### Map events

| Files | Version | Read / written by | Guide |
| --- | --- | --- | --- |
| A map event's pages, each with `when` conditions (`self`, `switches`, `variables`, `items`, `expr`), a trigger (`action`, `touch`, `autorun`, `parallel`), optional `sprite`, and commands (`say`, `choose`, `if`, `wait`, `set`, `self`, `give`, `take`, `move`, `transfer`, `sound`, `run`, `call`) | `1` (`flow.MapEventVersion`) | `flow.ParseMapEvent`, `flow.EncodeMapEvent` | [flow](flow.md#map-events-parsemapevent-commands-eventrunner) |

```yaml
version: 1
pages:
  - when:
      self:
        opened: false
    trigger: action
    commands:
      - say:
          text: chest.found_potion
      - self:
          name: opened
          value: true
  - when:
      self:
        opened: true
    trigger: action
```

<!-- format: dialogue -->
### Yarn dialogue script

| Files | Read by | Guide |
| --- | --- | --- |
| Yarn Spinner scripts (`.yarn`), written by hand: nodes of lines, `->` choices and `<<commands>>`, each under a `title:` header between `---` and `===` | `dialogue.ParseYarn`; `vn.Presenter` plays one | [dialogue](dialogue.md) |

```yarn
title: Start
---
Aiko: Welcome to the old observatory. #line:obs_01
-> Look through the telescope #line:obs_c1
    Aiko: Careful, the lens is old. #line:obs_05
    <<jump Telescope>>
-> Leave #line:obs_c2
===
title: Telescope
---
<<set $looked = true>>
Ren: The sky is the same size. #line:obs_06
===
```

## Binary files

Media that is binary by nature stays binary: images (PNG), sound (WAV, AAC, MP3), font pages, glTF buffers and `.glb` files, and KTX2 textures that `game assets` encodes. So do the packets of `online/netplay`, which are data on the wire, and a fighting recognizer's rollback state, which lives in memory. Every one of them is described by a text file above where it needs settings: an import settings sidecar, `game.yaml` or a glTF document.

## Keeping this page current

Each entry starts with a line `<!-- format: <package>[#<name>] -->`. Each YAML format's conformance test (`internal/formattest`) names its entry so and checks that every YAML example in it, on this page and its translation, loads and saves to the same bytes. `TestFormatsPage` in `internal/repocheck` checks the rest: that the two languages list the same entries in the same order; that every other entry is listed in the test with the declaration that reads its format, which the package must still have, and that its JSON and Yarn examples load with the format's reader; that every package that decodes JSON has an entry unless the test says why it needs none; and that every exported integer constant whose name ends in `Version` is the version of a format listed here. A format none of these finds, such as an unversioned text format in a package that already has an entry, can still be missed, so a new format adds its entry here in the same change.

Image import settings accept the KTX2 formats supported by the tooling, including BC7, ETC2 RGBA, ASTC 4x4 and UASTC, plus optional `maxSize` and per-target format overrides.

<!-- format: assets#groups -->
### Asset groups manifest

| File | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `assets/groups.yaml` | `version: 1` | `assets.ParseGroups`, `assets.EncodeGroups`, `assets.Manager.LoadGroupsFile` | Named groups with relative include and exclude globs and optional labels; schema `https://nsgo.games/schemas/assets-groups.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/assets-groups.v1.json
version: 1
groups:
  - name: shared
    include: [ui/**/*.png, sounds/click.wav]
    exclude: [ui/debug/**]
    labels: [common, menu]
```

<!-- format: launcher -->
### Launcher configuration

| File | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `launcher.yaml` | `version: 1` | `launcher.ParseConfig`, `launcher.MarshalConfig` | Per-user NSGo Launcher preferences (`language`, `theme`, `mode`), default engine, default standalone editor (`defaultEditor`), and build targets, Kiln preview settings, pinned projects, favorite games, custom `librarySources` marketplace indexes, and workspace project entries |

```yaml
version: 1
language: zh-CN
theme: system
mode: game
startPage: home
minimizeToTray: true
defaultEngine: v0.5.0
updateChannel: stable
engineDir: ~/sdk/nsgo
defaultTargets:
  - mac
  - win
  - web
parallelJobs: auto
vetBeforeBuild: true
notifyOnBuild: true
kilnPreviewSize: 960x540
kilnAntialias: MSAA 4
kilnAutoCheck: true
bandwidthLimit: unlimited
gamesDir: ~/Games/NSGo
profileName: Alex Chen
profileEmail: alex@example.com
pinnedProjects:
  - orbit
  - sandial
favoriteGames:
  - 星环学院
  - CryptQuest
projects:
  - id: orbit
    name: 星环学院
    path: ~/code/orbit-academy-game
    engine: v0.5.1-nightly.20261204
    sdk: Game v0.4.0-rc.3
    version: 0.6.0
    repo: orbit-academy-game
    targets:
      - web
      - win
      - mac
librarySources:
  - https://example.com/library/index.yaml
```

<!-- format: launcher#library-install -->
### Launcher library install record

| File | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `<gamesDir>/.nsgo-library/<slug>.yaml` | `version: 1` | the launcher's Community download (written) and Game Library scan (read) | One community PC release the launcher installed: `slug` (the awesome-nsgo project slug, lowercase letters, digits, `.`, `_` and `-`), `title`, `description` (the summary in the UI language at install time), `developer`, `repo`, `versionTag` (the release tag), `path` (the installed executable or `.app`, `~` allowed), `platforms`, `coverURL` and `webURL`. `version`, `slug` and `path` are required and unknown fields are refused; a record that does not load, or whose `path` no longer exists, is left out of the Game Library |

```yaml
version: 1
slug: ember-vigil
title: Ember Vigil
description: A small survival game about keeping the last fire alive.
developer: '@nsgo-dev'
repo: nsgo-dev/game-ember-vigil
versionTag: v0.1.0
path: ~/Games/NSGo/Ember Vigil.app
platforms: macOS
coverURL: https://awesomensgo.dev/shots/ember-vigil.webp
webURL: https://nsgo-dev.github.io/game-ember-vigil/
```

<!-- format: launcher#plugin -->
### Launcher plugin manifest

| File | Version | Read and written by | Fields |
| --- | --- | --- | --- |
| `launcher-plugin.yaml` | `manifestVersion: 1` | `launcher.ParsePluginManifest`, `launcher.MarshalPluginManifest` | Declarative local launcher plugin identity, requested permissions, command palette entries, project actions, and typed settings; schema `https://nsgo.games/schemas/launcher-plugin.v1.json` |

```yaml
manifestVersion: 1
id: custom-deploy
name: Custom Deploy
description: Deploy game builds to a custom staging server
version: 1.0.0
author: Studio Team
homepage: https://example.com/custom-deploy
engine: '>=0.4.0'
api: 1
permissions:
  - projects.read
  - builds.run
  - ui.commands
commands:
  - id: upload
    title: Upload Staging Build
    subtitle: custom-deploy
    action: staging upload
projectActions:
  - id: deploy
    label: Deploy Staging
    command: nsgo-deploy --staging
settings:
  - key: endpoint
    label: Endpoint URL
    description: Staging upload endpoint
    type: string
    default: https://staging.example.com
  - key: channel
    label: Release Channel
    type: select
    default: beta
    options:
      - beta
      - stable
```

The display text has optional English variants: `nameEN` and `descriptionEN` on the plugin, `titleEN` and `subtitleEN` on a command, `labelEN` on a project action, and `labelEN` and `descriptionEN` on a setting. With the launcher in English each variant replaces its default text, and a field without one shows the default text, so a manifest without any of them reads as before. They are optional additions to version 1.

```yaml
manifestVersion: 1
id: custom-deploy
name: 自定义部署
nameEN: Custom Deploy
description: 把游戏构建部署到自定义的预发布服务器
descriptionEN: Deploy game builds to a custom staging server
version: 1.0.0
author: Studio Team
api: 1
permissions:
  - projects.read
  - ui.commands
commands:
  - id: upload
    title: 上传预发布构建
    titleEN: Upload Staging Build
    subtitle: 插件 · custom-deploy
    subtitleEN: Plugin · custom-deploy
    action: staging upload
projectActions:
  - id: deploy
    label: 部署到预发布
    labelEN: Deploy Staging
    command: nsgo-deploy --staging
settings:
  - key: endpoint
    label: 上传地址
    labelEN: Endpoint URL
    description: 预发布服务器的上传地址
    descriptionEN: Staging upload endpoint
    type: string
    default: https://staging.example.com
  - key: channel
    label: 发布渠道
    type: select
    default: beta
    options:
      - beta
      - stable
```

### Environment screen effects

`environment.screenEffects` is an ordered list of post-tone-map effects. The `vignette` effect accepts numeric `strength`, `radius`, `softness` and a CSS `color` uniform.
