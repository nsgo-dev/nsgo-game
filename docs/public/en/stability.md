---
title: API Stability
description: Which packages are stable, which are experimental and how either may change.
group: Reference
order: 204
---

Every package of the module is either stable or experimental. The status says how a package may change from one release to the next, how its changes are announced, and how long an app has to move off what it deprecates.

## Statuses

**Stable** packages change only in ways an app can plan for:

- From v1.0.0, a stable package keeps its exported API compatible within a major version, as [Semantic Versioning](https://semver.org/spec/v2.0.0.html) and Go's own [compatibility promise](https://go.dev/doc/go1compat) describe: no identifier is removed or renamed, no signature changes, and documented behavior holds. Adding methods, fields, functions and types is compatible when it does not change an existing interface's method set. Adding a method to an exported interface is a breaking change because existing implementations may no longer compile.
- Before v1.0.0, where Semantic Versioning allows any change, a stable package breaks its API only in a minor release (v0.x.0, never a patch release), and only after deprecating what it removes or changes for at least one minor release, as [Deprecation](#deprecation) describes.
- A stable package imports no experimental package of this module, so a change to an experimental package never breaks it.

**Experimental** packages are still finding their shape, usually because they wait on an NSGo primitive, a format decision or more use in the sample games:

- An experimental package may change or remove any part of its API in any minor release, without a deprecation period. Patch releases still only fix bugs.
- Every change to its API is listed in `CHANGELOG.md` under the release that makes it, so an upgrade is never a surprise.
- An app may use experimental packages; it should pin the module's version and read the changelog before it upgrades.

## What the promise covers

- The exported Go API of a package: its identifiers, signatures, and the behavior its doc comments document.
- The text formats a package defines, such as its YAML files. Each has a `version` field; a stable package keeps loading every version of its formats it has written since it became stable, and migrates them on load; [Upgrading a project](#upgrading-a-project) moves a project's files to the current versions.
- The formats of other tools a package reads, such as Tiled's and LDtk's maps and Aseprite's and TexturePacker's atlases. A stable package keeps reading every version of those exports it has read since it became stable.
- For a command (a `cmd` directory), its flags, arguments, exit codes and the formats of its output files.

It does not cover:

- Packages under `internal/`, which no other module can import.
- Behavior a doc comment calls unspecified, and anything that depends on a bug: a fix to a bug is not a breaking change.
- Performance, allocation counts and binary size, which are tracked by [budgets](package-size-budgets.md) rather than promised.
- The minimum Go and NSGo versions, which a minor release may raise; the README's compatibility table lists them for each release.

## Upgrading a project

A minor release may raise the version of a format an experimental package defines, and a stable package's format may move on too. After upgrading the module, run `go tool game migrate` in the project: it upgrades project files behind the versions the engine writes (`game.yaml`, scenes, cutscenes, replays including version 1 JSON / `.replay.json.gz`, screens, tilesets, import and source sidecars, and `mod.yaml`), one version at a time, and writes them in canonical form, so the upgrade lands as one commit a reviewer can read ([migrate](cli.md#migrate)). Run `go tool game migrate -check` in CI so no branch brings an old version back, and `-to format=version`, such as `-to scene=3`, to upgrade in stages. Files are upgraded once, in the repository, instead of by the game on every load; release builds do not link the upgrade steps.

A format whose package stops reading an old version ships the upgrade step from it, registered in `pkg/tooling/migrate`, in a release before the one that drops it, so `game migrate` can always move a project forward from the previous minor release.

## Package moves and NSGo types

Moving an experimental package to a new import path is allowed in a minor release with a `### Changed` bullet in `CHANGELOG.md` naming the old and new paths (and recorded in `internal/repocheck/api-moves.yaml`). A stable package that moves keeps its old import path for at least one minor release as a forwarding package of type aliases and wrappers whose package doc comment starts with `Deprecated:` naming the replacement; removing the forwarding package follows the same deprecation period as any other stable API removal.

NSGo types in a stable signature are part of that package's compatibility contract: a change in an NSGo type that breaks a stable signature is a breaking change for that package. Where Go allows (type aliases and wrappers), the old signature stays available through the deprecation period; where Go cannot preserve it, the release that raises the minimum NSGo version lists every affected package and identifier under `### Changed`. Experimental packages may follow a newer NSGo signature in a minor release with a `### Changed` entry in the changelog.

Every experimental package starts its package doc comment with a sentence stating that it is experimental and linking this policy (`https://nsgo.games/docs/stability/`). `TestStabilityTable` checks that opening sentence against the table below—and fails if a stable package still carries it—so `go doc` and pkg.go.dev show the same status as the website. The sentence is removed in the release that makes the package stable.

## Deprecation

The `check` workflow compares deterministic `apidiff` export artifacts from the pull request base and head. Stable incompatible changes fail CI unless every affected identifier (or the removed forwarding package) carried a `Deprecated:` paragraph in the last release tag. Experimental incompatible changes, and removed or moved packages, require a bullet under `### Changed` or `### Removed` in a `.github/changelog.d` fragment that names the package in backticks, such as `` `editor` `` or `` `game/editor` ``, and label the pull request `breaking`. Release checks run the same comparison against the previous release tag, print the full report in the workflow summary, and insert its summary under `### Changed` in the release notes. Package moves are recorded in `internal/repocheck/api-moves.yaml`.

When a stable package replaces or removes part of its API:

1. The release that deprecates it adds a paragraph starting `Deprecated:` to the identifier's doc comment, naming what to use instead, as Go's [deprecation convention](https://go.dev/wiki/Deprecated) describes, so gopls, staticcheck and pkg.go.dev flag its uses:

   ```go
   // DrawAll draws every sprite of the batch.
   //
   // Deprecated: Use Batch.Draw, which also orders the sprites by Z.
   func (b *Batch) DrawAll(d core.Drawing)
   ```

2. The same release lists it under `### Deprecated` in `CHANGELOG.md`, with the issue that tracks it.
3. The deprecated identifier keeps working, unchanged, for at least one whole minor release after the one that deprecates it: deprecated in v0.4.0, it is removed in v0.6.0 at the earliest.
4. The release that removes it lists it under `### Removed` in `CHANGELOG.md`. From v1.0.0 nothing is removed from a stable package before the next major version.

The release steps—bumping version references, folding changelog fragments, tagging, and the automated checks on a tag—are described in [Releasing](releasing.md).

## Changing a status

- A package becomes stable in a minor release through a pull request that changes its row below, removes the experimental sentence from its package doc comment, says so in the changelog, and has the package's guide in place. It should be used by at least one sample game in `examples` and depend only on stable packages.
- A stable package never goes back to experimental. A design it outgrows is replaced by a new package or, from v1.0.0, a new major version.
- A new package starts experimental.

## Packages

Paths are relative to `github.com/nsgo-dev`. The table is checked by a test in the module, so every package has exactly one row.

Every package starts experimental. An experimental row means its exported API, documented behavior, and package-defined text formats may still change in a minor release. The row's guide is the place to find the current usage contract, while the release process in [Release Checklist](releasing.md) describes how changes are announced and verified.

| Package | Status | Guide |
| --- | --- | --- |
| `game/apps/accountsd` | Experimental | [accounts](accounts.md) |
| `game/apps/analyticsd` | Experimental | [liveops](liveops.md) |
| `game/apps/cloudsaved` | Experimental | [cloudsave](cloudsave.md) |
| `game/apps/economyd` | Experimental | [economy](economy.md) |
| `game/apps/editor` | Experimental | [Scene Editor](editor.md) |
| `game/apps/launcher` | Experimental | [Launcher](launcher.md) |
| `game/apps/leaderboardd` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/cmd/game` | Experimental | [Command Line](cli.md) |
| `game/cmd/nsgo-game` | Experimental | [Command Line](cli.md) |
| `game/pkg/a11y` | Experimental | [a11y](a11y.md) |
| `game/pkg/a11y/flash` | Experimental | [a11y](a11y.md) |
| `game/pkg/ability` | Experimental | [ability](ability.md) |
| `game/pkg/ai` | Stable | [ai](ai.md) |
| `game/pkg/ai/cover3d` | Experimental | [ai](ai.md) |
| `game/pkg/ai/perception3d` | Experimental | [ai](ai.md) |
| `game/pkg/ai/smart3d` | Experimental | [ai](ai.md) |
| `game/pkg/ai/tactical3d` | Experimental | [ai](ai.md) |
| `game/pkg/anim3d` | Experimental | [anim3d](anim3d.md) |
| `game/pkg/animclip` | Experimental | [animclip](animclip.md) |
| `game/pkg/assets` | Experimental | [assets](assets.md) |
| `game/pkg/assets/remote` | Experimental | [assets](assets.md) |
| `game/pkg/assets/remotefile` | Experimental | [assets](assets.md) |
| `game/pkg/battle` | Experimental | [battle](battle.md) |
| `game/pkg/bullets` | Experimental | [bullets](bullets.md) |
| `game/pkg/camera` | Experimental | [scene3d](scene3d.md) |
| `game/pkg/cards` | Experimental | [cards](cards.md) |
| `game/pkg/cards/deck` | Experimental | [cards](cards.md) |
| `game/pkg/cues` | Experimental | [cues](cues.md) |
| `game/pkg/cues/cuefx` | Experimental | [cues](cues.md) |
| `game/pkg/cutscene` | Experimental | [cutscene](cutscene.md) |
| `game/pkg/datatable` | Experimental | [datatable](datatable.md) |
| `game/pkg/datatable/datatablewatch` | Experimental | [datatable](datatable.md) |
| `game/pkg/dialogue` | Stable | [dialogue](dialogue.md) |
| `game/pkg/editor` | Experimental | [editor](editor.md) |
| `game/pkg/editor/agentdir` | Experimental | [editor](editor.md) |
| `game/pkg/editor/diaglog` | Experimental | [editor](editor.md) |
| `game/pkg/editor/editorcmd` | Experimental | [editor](editor.md) |
| `game/pkg/editor/editormcp` | Experimental | [mcp](mcp.md) |
| `game/pkg/editor/keychain` | Experimental | [editor](editor.md) |
| `game/pkg/editor/scriptplugin` | Experimental | [editor](editor.md) |
| `game/pkg/editor/theme` | Experimental | [editor](editor.md) |
| `game/pkg/editor/thumbcache` | Experimental | [editor](editor.md) |
| `game/pkg/entities` | Experimental | [entities](entities.md) |
| `game/pkg/expr` | Stable | [expr](expr.md) |
| `game/pkg/farming` | Experimental | [farming](farming.md) |
| `game/pkg/fighting` | Experimental | [fighting](fighting.md) |
| `game/pkg/flow` | Stable | [flow](flow.md) |
| `game/pkg/fluid3d` | Experimental | [render3d](render3d.md) |
| `game/pkg/fluid3d/gpufluid` | Experimental | [render3d](render3d.md) |
| `game/pkg/fog` | Experimental | [fog](fog.md) |
| `game/pkg/framedata` | Experimental | [framedata](framedata.md) |
| `game/pkg/gameloop` | Stable | [Loop](loop.md) |
| `game/pkg/gameplugin` | Experimental | [Plugins](plugins.md) |
| `game/pkg/gameplugin/devplugin` | Experimental | [Plugins](plugins.md) |
| `game/pkg/gameplugin/manifest` | Experimental | [Plugins](plugins.md) |
| `game/pkg/gametest` | Experimental | [gametest](gametest.md) |
| `game/pkg/gametime` | Experimental | [gametime](gametime.md) |
| `game/pkg/gametime/daynight3d` | Experimental | [gametime](gametime.md) |
| `game/pkg/gameui` | Experimental | [gameui](gameui.md) |
| `game/pkg/gameui/gamewidget` | Experimental | [gameui](gameui.md) |
| `game/pkg/gltf` | Experimental | [3D Models from Blender](3d-models-blender.md) |
| `game/pkg/gltf/meshopt` | Experimental | [3D Models from Blender](3d-models-blender.md) |
| `game/pkg/hostbridge` | Experimental | [shipping](shipping.md) |
| `game/pkg/idle` | Experimental | [idle](idle.md) |
| `game/pkg/importsettings` | Experimental | [Command Line](cli.md) |
| `game/pkg/input` | Stable | [input](input.md) |
| `game/pkg/inventory` | Experimental | [inventory](inventory.md) |
| `game/pkg/jsonschema` | Experimental | [Schemas for YAML files](schemas.md) |
| `game/pkg/jsonschema/schemadocs` | Experimental | [Schemas for YAML files](schemas.md) |
| `game/pkg/jsonschema/sourcedocs` | Experimental | [Schemas for YAML files](schemas.md) |
| `game/pkg/ktx2` | Experimental | [render3d](render3d.md) |
| `game/pkg/l10n` | Experimental | [l10n](l10n.md) |
| `game/pkg/launcher` | Experimental | [Launcher](launcher.md) |
| `game/pkg/lfs` | Experimental | [assets](assets.md) |
| `game/pkg/lights2d` | Experimental | [lights2d](lights2d.md) |
| `game/pkg/loaderr` | Stable | [Errors](errors.md) |
| `game/pkg/loot` | Experimental | [loot](loot.md) |
| `game/pkg/match3` | Experimental | [match3](match3.md) |
| `game/pkg/math2d` | Stable | [math2d](math2d.md) |
| `game/pkg/math3d` | Stable | [math3d](math3d.md) |
| `game/pkg/mcp` | Experimental | [mcp](mcp.md) |
| `game/pkg/mcp/mcp3d` | Experimental | [mcp](mcp.md) |
| `game/pkg/mcp/mcpui` | Experimental | [mcp](mcp.md) |
| `game/pkg/mempool` | Experimental | [mempool](mempool.md) |
| `game/pkg/mergegame` | Experimental | [mergegame](mergegame.md) |
| `game/pkg/mesh3d` | Experimental | [render3d](render3d.md) |
| `game/pkg/modding` | Experimental | [modding](modding.md) |
| `game/pkg/modding/modstd` | Experimental | [modding](modding.md) |
| `game/pkg/modding/modsurface` | Experimental | [modding](modding.md) |
| `game/pkg/modding/modtest` | Experimental | [modding](modding.md) |
| `game/pkg/motion` | Experimental | [scene](scene.md) |
| `game/pkg/online/accounts` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/accountwire` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/authtoken` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/identity` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/pgstore` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/sqlitestore` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/sqlstore` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/accounts/storetest` | Experimental | [accounts](accounts.md) |
| `game/pkg/online/achievements` | Experimental | [achievements](achievements.md) |
| `game/pkg/online/admin` | Experimental | [admin](admin.md) |
| `game/pkg/online/admin/console` | Experimental | [admin](admin.md) |
| `game/pkg/online/antiaddiction` | Experimental | [Releasing in Mainland China](shipping-china.md) |
| `game/pkg/online/antiaddiction/nppa` | Experimental | [Releasing in Mainland China](shipping-china.md) |
| `game/pkg/online/audit` | Experimental | [gameserver](gameserver.md) |
| `game/pkg/online/backend` | Experimental | [backend](backend.md) |
| `game/pkg/online/cloudsave` | Experimental | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/pgstore` | Experimental | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/sqlitestore` | Experimental | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/sqlstore` | Experimental | [cloudsave](cloudsave.md) |
| `game/pkg/online/cloudsave/storetest` | Experimental | [cloudsave](cloudsave.md) |
| `game/pkg/online/economy` | Experimental | [economy](economy.md) |
| `game/pkg/online/economy/pgstore` | Experimental | [economy](economy.md) |
| `game/pkg/online/economy/sqlitestore` | Experimental | [economy](economy.md) |
| `game/pkg/online/economy/sqlstore` | Experimental | [economy](economy.md) |
| `game/pkg/online/economy/storetest` | Experimental | [economy](economy.md) |
| `game/pkg/online/eos` | Experimental | [eos](epic.md) |
| `game/pkg/online/gameserver` | Experimental | [gameserver](gameserver.md) |
| `game/pkg/online/gameserver/loadtest` | Experimental | [gameserver](gameserver.md) |
| `game/pkg/online/httpfetch` | Experimental | [httpfetch](httpfetch.md) |
| `game/pkg/online/lan` | Experimental | [lan](lan.md) |
| `game/pkg/online/leaderboard` | Experimental | [leaderboard](leaderboard.md) |
| `game/pkg/online/leaderboard/selfhost` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/client` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/pgstore` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/sqlitestore` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/sqlstore` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/leaderboard/selfhost/storetest` | Experimental | [leaderboard/selfhost](leaderboard-selfhost.md) |
| `game/pkg/online/liveops` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/analytics` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/analytics/pgstore` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/consent` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/crashreport` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/inbox` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/inbox/storetest` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/remoteconfig` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/liveops/schedule` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/netplay` | Experimental | [netplay](netplay.md) |
| `game/pkg/online/netplay/lagcomp` | Experimental | [netplay](netplay.md) |
| `game/pkg/online/netplay/roomstate` | Experimental | [netplay](netplay.md) |
| `game/pkg/online/netplay/wire` | Experimental | [netplay/wire](netplay-wire.md) |
| `game/pkg/online/netplay/worldsync` | Experimental | [netplay](netplay.md) |
| `game/pkg/online/portmap` | Experimental | [portmap](portmap.md) |
| `game/pkg/online/presence` | Experimental | [presence](presence.md) |
| `game/pkg/online/realtime` | Experimental | [social](social.md) |
| `game/pkg/online/realtime/client` | Experimental | [social](social.md) |
| `game/pkg/online/realtime/pgstore` | Experimental | [social](social.md) |
| `game/pkg/online/realtime/sqlitestore` | Experimental | [social](social.md) |
| `game/pkg/online/realtime/sqlstore` | Experimental | [social](social.md) |
| `game/pkg/online/realtime/storetest` | Experimental | [social](social.md) |
| `game/pkg/online/records` | Experimental | [records](records.md) |
| `game/pkg/online/servicehealth` | Experimental | [Deploying backend services](backend-deploy.md) |
| `game/pkg/online/social` | Experimental | [social](social.md) |
| `game/pkg/online/social/pgstore` | Experimental | [social](social.md) |
| `game/pkg/online/social/sqlitestore` | Experimental | [social](social.md) |
| `game/pkg/online/social/sqlstore` | Experimental | [social](social.md) |
| `game/pkg/online/social/storetest` | Experimental | [social](social.md) |
| `game/pkg/online/steam` | Experimental | [steam](steam-stats.md) |
| `game/pkg/online/steamworks` | Experimental | [steamworks](steamworks.md) |
| `game/pkg/online/storeverify` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/pgstore` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/sqlitestore` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/sqlstore` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/storeverify/wechatpay/storetest` | Experimental | [liveops](liveops.md) |
| `game/pkg/online/voice` | Experimental | [voice](voice.md) |
| `game/pkg/online/wsclient` | Experimental | [wsclient](wsclient.md) |
| `game/pkg/particles` | Experimental | [particles](particles.md) |
| `game/pkg/pathfind` | Stable | [pathfind](pathfind.md) |
| `game/pkg/pathfind/navbake` | Experimental | [navbake](navbake.md) |
| `game/pkg/pathfind3d` | Experimental | [pathfind3d](pathfind3d.md) |
| `game/pkg/pathfind3d/navbake3d` | Experimental | [navbake3d](navbake3d.md) |
| `game/pkg/physics` | Stable | [physics](physics.md) |
| `game/pkg/physics3d` | Experimental | [physics3d](physics3d.md) |
| `game/pkg/physics3d/gpuxpbd` | Experimental | [physics3d](physics3d.md) |
| `game/pkg/physics3d/physics3ddebug` | Experimental | [physics3d](physics3d.md) |
| `game/pkg/physics3d/physics3dgltf` | Experimental | [physics3d](physics3d.md) |
| `game/pkg/pixelfx` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/arcane` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/critters` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/explosions` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/fire` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/holy` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/ice` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/impacts` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/lightning` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/melee` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/moves` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/nature` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/pickups` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/projectiles` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/scifi` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/shadow` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/spawn` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/status` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/transitions` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/ui` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/water` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/pixelfx/weather` | Experimental | [pixelfx](pixelfx.md) |
| `game/pkg/placeholder` | Experimental | [Placeholder Assets](placeholder.md) |
| `game/pkg/placement` | Experimental | [placement](placement.md) |
| `game/pkg/placement/gridmapterrain` | Experimental | [placement](placement.md) |
| `game/pkg/placement/tileterrain` | Experimental | [placement](placement.md) |
| `game/pkg/platformer` | Experimental | [platformer](platformer.md) |
| `game/pkg/postfx` | Experimental | [postfx](postfx.md) |
| `game/pkg/procgen` | Experimental | [procgen](procgen.md) |
| `game/pkg/proctex` | Experimental | [resources](resources.md) |
| `game/pkg/progression` | Experimental | [progression](progression.md) |
| `game/pkg/project` | Experimental | [Project File](project.md) |
| `game/pkg/quality` | Experimental | [quality](quality.md) |
| `game/pkg/quality/qualitylevel` | Experimental | [quality](quality.md) |
| `game/pkg/quest` | Experimental | [quest](quest.md) |
| `game/pkg/random` | Stable | [Determinism](determinism.md) |
| `game/pkg/random/randomtest` | Experimental | [Determinism](determinism.md) |
| `game/pkg/render3d` | Experimental | [render3d](render3d.md) |
| `game/pkg/render3d/lightbake` | Experimental | [render3d](render3d.md) |
| `game/pkg/replay` | Experimental | [replay](replay.md) |
| `game/pkg/resource` | Experimental | [resources](resources.md) |
| `game/pkg/resource/interp` | Experimental | [resources](resources.md) |
| `game/pkg/rhythm` | Experimental | [rhythm](rhythm.md) |
| `game/pkg/rooms` | Experimental | [rooms](rooms.md) |
| `game/pkg/rpgdata` | Experimental | [rpgdata](rpgdata.md) |
| `game/pkg/rts` | Experimental | [rts](rts.md) |
| `game/pkg/save` | Stable | [save](save.md) |
| `game/pkg/save/savepart` | Stable | [save](save.md) |
| `game/pkg/save/savetest` | Experimental | [save](save.md) |
| `game/pkg/scene` | Stable | [scene](scene.md) |
| `game/pkg/scene3d` | Experimental | [scene3d](scene3d.md) |
| `game/pkg/sceneformat` | Experimental | [editor](editor.md) |
| `game/pkg/scenemodel` | Experimental | [scenemodel](scenemodel.md) |
| `game/pkg/screen` | Stable | [screen](screen.md) |
| `game/pkg/sessionstats` | Experimental | [sessionstats](sessionstats.md) |
| `game/pkg/skeletal` | Experimental | [skeletal](skeletal.md) |
| `game/pkg/softraster` | Experimental | [softraster](softraster.md) |
| `game/pkg/sound` | Stable | [sound](sound.md) |
| `game/pkg/sound/acoustics3d` | Experimental | [sound](sound.md) |
| `game/pkg/spatial` | Stable | [spatial](spatial.md) |
| `game/pkg/spatial/index` | Experimental | [spatial](spatial.md) |
| `game/pkg/spawn` | Experimental | [spawn](spawn.md) |
| `game/pkg/sprite` | Stable | [sprite](sprite.md) |
| `game/pkg/statedump` | Experimental | [statedump](statedump.md) |
| `game/pkg/stats` | Experimental | [stats](stats.md) |
| `game/pkg/tags` | Experimental | [tags](tags.md) |
| `game/pkg/text` | Experimental | [text](text.md) |
| `game/pkg/tilemap` | Stable | [tilemap](tilemap.md) |
| `game/pkg/tilemap/tileshape` | Experimental | [tileshape](tileshape.md) |
| `game/pkg/tooling/assetbuild` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/assetcheck` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/assets` | Experimental | [assets](assets.md) |
| `game/pkg/tooling/atlaspack` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/audioconv` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/bench` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/credits` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/devstate` | Experimental | [File Formats](formats.md) |
| `game/pkg/tooling/dlc` | Experimental | [assets](assets.md) |
| `game/pkg/tooling/gamedebug` | Experimental | [gamedebug](gamedebug.md) |
| `game/pkg/tooling/gamedebug/categories` | Experimental | [gamedebug](gamedebug.md) |
| `game/pkg/tooling/gamedebug/netdebug` | Experimental | [gamedebug](gamedebug.md) |
| `game/pkg/tooling/genjob` | Experimental | [editor](editor.md) |
| `game/pkg/tooling/genparams` | Experimental |  |
| `game/pkg/tooling/godebug` | Experimental | [editor](editor.md) |
| `game/pkg/tooling/hotreload` | Experimental | [Resources](resources.md) |
| `game/pkg/tooling/library` | Experimental | [Asset and Plugin Library](library.md) |
| `game/pkg/tooling/manifest` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/migrate` | Experimental | [Command Line](cli.md) |
| `game/pkg/tooling/playtest` | Experimental | [playtest](playtest.md) |
| `game/pkg/tooling/refs` | Experimental | [Packages](packages.md) |
| `game/pkg/tooling/sizecheck` | Experimental | [Package Size Budgets](package-size-budgets.md) |
| `game/pkg/tooling/spriteframes` | Experimental | [assets](assets.md) |
| `game/pkg/tooling/storecapture` | Experimental | [Building and Shipping](shipping.md) |
| `game/pkg/tooling/storecapture/capturetest` | Experimental | [Templates](templates.md) |
| `game/pkg/tooling/templatemeta` | Experimental | [Templates](templates.md) |
| `game/pkg/tooling/texseam` | Experimental | [assets](assets.md) |
| `game/pkg/tween` | Stable | [tween](tween.md) |
| `game/pkg/undo` | Experimental | [undo](undo.md) |
| `game/pkg/vehicle3d` | Experimental | [vehicle3d](vehicle3d.md) |
| `game/pkg/vn` | Experimental | [vn](vn.md) |
| `game/pkg/voxel` | Experimental | [voxel](voxel.md) |
| `game/pkg/world3d` | Experimental | [world3d](world3d.md) |
| `game/pkg/world3d/csg` | Experimental | [world3d](world3d.md) |
| `game/pkg/world3d/tilemapstream` | Experimental | [tilemap](tilemap.md) |
| `game/pkg/worldmap` | Experimental | [worldmap](worldmap.md) |
| `game/skills` | Experimental | [Agent Skill](agent-skill.md) |
