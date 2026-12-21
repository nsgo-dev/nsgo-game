---
title: Asset and Plugin Library
description: Find, install and publish asset packs and plugins.
group: Tools & Workflow
order: 112
---

`github.com/nsgo-dev/nsgo-game/pkg/tooling/library` finds shared asset packs, editor plugin packs and templates in a library and installs them into a game project. A library is a text index anyone can add a pack to with a pull request; installing a pack writes its files into the project and records them, and the references they add, in `game.yaml`. `go tool game library` runs it from the command line and the scene editor's library panel runs it from the editor.

## Several libraries

A project can list additional library indexes under `libraries` in `game.yaml`. Each entry is an https URL of an index file, or a clean relative path to an index file or a directory containing `index.yaml`. The shared library is included first unless the list names its URL, which places it at that position. `game library list`, `game library install` and `game plugin add <name>` search the merged indexes. If two indexes provide the same pack or plugin name, the command reports the ambiguity and requires an explicit `-index` to choose one.

## Mods, plugins and packs (#1268)

The engine has three ways to extend a game, and they are not interchangeable:

| | Editor (Go) plugin | Script mod | Library pack |
| --- | --- | --- | --- |
| Written in | Go | TSX | YAML and media |
| Who writes it | the game's developers, third-party tool authors | players | anyone |
| When it loads | compiled into the editor binary | at run time, with hot reload (`Manager.Reload`) | installed into the project |
| Trust | full | sandboxed, capability-gated | carries no code |
| Platforms | all, iOS and the web included | native; web via opaque-origin iframe isolation (or `ManagerOptions.WebUnisolated`) | all |
| Extends the editor | yes | no (today) | turns on built-in plugins only |

An editor plugin is an `editor.Plugin` the editor binary registers with `Editor.RegisterPlugin` and a project enables under top-level `plugins:` in `game.yaml`; see [Editor plugins](editor.md#editor-plugins-492-898). A script mod is a `mod.yaml` manifest plus a TSX entry script that `modding.Manager` runs in a sandbox limited to the capabilities the manifest asks for and the host grants; see [modding](modding.md). A library pack is a set of files `library.Install` writes into the project and records in `game.yaml`, as this page describes. A pack may not hold Go source or module files (`.go`, `go.mod` and the like are refused), so a plugin pack only references plugins already listed under `plugins:` in `game.yaml` (added with `game plugin add`) — it never ships their code.

Which one do you need?

- A new panel, inspector, viewport tool or 3D gizmo in the editor, or component types the editor checks scenes against: an editor plugin — see [Editor plugins](editor.md#editor-plugins-492-898).
- Let players change the shipped game, within limits the game sets: a script mod — see [modding](modding.md).
- Share sprites, scenes, sounds or a starter template: a library pack, below.

A Go plugin is compiled into the binary rather than loaded at run time because Go has no portable way to load code on every platform — iOS and the web cannot load native code at run time — so a plugin ships inside the editor command it extends.

## Finding and installing packs

The site's [plugins page](https://nsgo.games/plugins/) lists the shared library's packs and plugins, with a search and the command that installs each one.

```sh
go tool game library list
go tool game library list tiles
go tool game library -kind plugin list
go tool game library install dungeon-tiles
go tool game library remove dungeon-tiles
```

`list` prints the packs whose name, description or tags hold every word given, with the version the project in the working directory (or `-project`) has installed:

```text
PACK             KIND   VERSION  INSTALLED  REVIEW     PUBLISHER  DESCRIPTION
cc0-adventurers  asset  1.1.0    -          community  -          Two CC0 rigged low-poly glTF characters sharing a 12-clip animation inventory and locomotion graph.
dungeon-tiles    asset  1.0.0    -          community  -          A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
```

`REVIEW` is the entry's review tier and `PUBLISHER` the publisher whose signature verified, `-` for an unsigned entry, or `revoked` or `invalid` for one that would be refused ([Signed entries](#signed-entries)). An installed pack its publisher revoked shows `(revoked)` after its version, with a warning.

Without `-kind`, `list` then shows the Go plugins the index lists whose name, module, description or tags hold every word, with the version the project's `go.mod` requires of each one `game.yaml` lists under `plugins:`:

```text
PLUGIN     MODULE                 VERSION  INSTALLED  DESCRIPTION
healthkit  example.com/healthkit  1.2.0    -          Health component, ward panel and admit tool.
```

A plugin's code stays in its Go module: `go tool game plugin add healthkit` adds the module and version the index lists, refusing it when the module's `plugin.yaml` does not have the SHA-256 the index lists as `manifestSHA256`, and `go tool game plugin add example.com/healthkit` adds a module directly (see [Plugins](plugins.md)).

`install` verifies each pack's signature, fetches it, checks it against the index and installs it into the project; `-dir` puts a pack's files in another directory of the project than the one its manifest names; installing the pack again later, to update it, keeps it in that directory unless `-dir` names another. An animation graph names its model by a path from the project root, so when a pack's `*.animgraph.yaml` names one of the pack's own models and `-dir` moves the pack, the install rewrites that `model:` path to the new directory. `remove` takes an installed pack out again. `list` and `install` read the shared library in this repository's [`library`](https://github.com/nsgo-dev/nsgo-game/tree/main/library) directory and the project's [`libraries`](#several-libraries), unless `-index` names the only library to read: an https URL of an index file, an index file, or a directory holding `index.yaml`.

The shared library holds two packs. `dungeon-tiles` is a 2D tile set. `cc0-adventurers` holds two CC0-1.0 rigged low-poly characters for the 3D templates, `knight.gltf` and `mage.gltf`, sharing a 12-bone humanoid skeleton (`Hips`, `Spine`, `Chest`, `Head`, `LeftUpperArm`, `LeftLowerArm`, `RightUpperArm`, `RightLowerArm`, `LeftUpperLeg`, `LeftLowerLeg`, `RightUpperLeg`, `RightLowerLeg`) and the twelve clips `Attack`, `AttackHeavy`, `Block`, `Death`, `Defeat`, `Dodge`, `Hit`, `Idle`, `Jump`, `Run`, `Victory` and `Walk`. Each model ships with a `*.gltf.import.yaml` sidecar holding its CC0-1.0 credit and per-clip import settings, and `adventurer.animgraph.yaml` wires all twelve clips into a locomotion state machine with `Spine`-masked one-shot attacks. The pack's [`README.md`](https://github.com/nsgo-dev/nsgo-game/tree/main/library/packs/cc0-adventurers/README.md) lists each model's meshes, skins, bones, triangles and clip durations; `go run ./tools/clipinventory` generates it from the models, and CI (`-check`) and the tools module's tests fail when it is stale.

## What installing does

Installing the sample asset pack into a project writes its files under `packs/dungeon-tiles` (the pack's `pack.yaml` included, so its license travels with its files) and adds this to `game.yaml`:

```yaml
autoload:
  resources:
    - name: dungeon-tiles
      path: packs/dungeon-tiles/tiles.json
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    sha256: aaa9271d22c54e124f688fba0a77ca40c277f590af2d2d539ad5a58e3cca1493
    dir: packs/dungeon-tiles
    files:
      - pack.yaml
      - tiles.json
      - tiles.png
    resources: [dungeon-tiles]
```

The `packs` entry is the [project file](project.md)'s record of the install: the pack's version and digest, the directory and files it wrote, the autoload `scenes` and `resources` it added, and the `plugins` (by `plugins[].name`) it uses. A plugin pack requires every plugin it names to already be listed under `plugins:` in `game.yaml` (see [Editor plugins](editor.md#editor-plugins-492-898)); installing a pack that names a plugin with no `plugins:` entry is refused with a hint to run `game plugin add`. Removing a pack leaves `plugins:` intact.

An install never overwrites a file the project already has, unless the pack wrote it or it holds what the pack would write, and never a file another pack wrote; it refuses an autoload scene or resource whose name the project already uses. It checks everything before it writes anything, and when a write fails it restores the files it had changed.

A pack can only write where an asset belongs. The directory its files go to and every file it lists must stay inside the project and outside hidden directories (no path element may start with `.`, so a pack cannot write into `.github` or `.git`), with names every platform can hold: no control characters or any of `<>:"|?*`, no element ending in a dot or a space, no Windows device name such as `con` or `aux`, and no two files whose names differ only in case. A pack may not hold Go source or any other file the Go toolchain builds or reads (`.go`, `.s`, `.c`, `.h`, `.cc`, `.cpp`, `.m`, `.syso` and the like, `go.mod`, `go.sum`, `go.work`), so installing one never changes what compiles into the game; an editor plugin pack turns on plugins the editor is built with rather than shipping their code. `game.yaml` is then written in its canonical form, which keeps no comments, as the editor saves it.

## Updating and removing

Installing a pack the project already has updates it, in the directory the installed release went to: the files the new release lacks are removed, the others replaced (a file may become a directory between releases, or a directory a file), and the autoload entries it added are replaced by the new release's, keeping their places in `game.yaml` (while verifying any `plugins` the new release names are listed under `plugins:`). Installing the same release again changes nothing and writes nothing. Removing a pack removes the files it wrote, edited or not, the directories that leaves empty inside the pack's directory (and `packs` itself, for a pack in its default `packs/<name>`), never a directory above it that the project may have had before, and the autoload entries it added (leaving `plugins:` intact), and unsets a main scene that was one of its scenes. `game project check` and `project.Check` report a file an installed pack wrote that is missing.

## In the editor

`go tool game editor -library <index> <project>` shows a library panel beside the asset browser listing every pack in the library with its kind, version and description and the version the open project has installed. Install, Update and Remove do what the command does, signature checks included, and then save `game.yaml`, so they are refused while the project has unsaved edits; save or undo them first. Installing writes files the undo history cannot take back, so it empties the history, as opening a project does. A pack from a library over https is fetched without blocking the editor; the panel's buttons wait until it arrives, and opening another project cancels the fetch. In Go, set `Editor.Library` to a `*library.Library` and call `Editor.InstallPack` and `Editor.RemovePack`.

## The index

```yaml
version: 2
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
    tags: [2d, tiles, dungeon, pixel-art]
    license: CC0-1.0
    source: packs/dungeon-tiles
    sha256: aaa9271d22c54e124f688fba0a77ca40c277f590af2d2d539ad5a58e3cca1493
plugins:
  - name: healthkit
    module: example.com/healthkit
    version: 1.2.0
    engine: '>=0.4.0 <0.5.0'
    description: Health component, ward panel and admit tool.
    tags: [gameplay, editor]
    license: MIT
    authors: [Jane Doe]
    homepage: https://github.com/example/healthkit
    icon: https://example.com/healthkit/icon.png
    screenshots:
      - https://example.com/healthkit/ward.png
    manifestSHA256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

`version` is `1` or `2`. Version 2 adds the `plugins` list, the optional `authors`, `homepage`, `icon` and `screenshots` of a pack, and the `publishers` list and signature fields of [signed entries](#signed-entries); a version 1 index that uses them is refused. `library.ParseIndex` reads both, and `EncodeIndex` writes an index back in the version it was read with.

Each entry of `packs`:

| Field | What it holds |
| --- | --- |
| `name` | The pack's name: 1 to 64 lower-case ASCII letters, digits and `-`, starting with a letter or digit; unique among the packs. |
| `kind` | `asset`, `plugin` or `template`. |
| `packVersion` | The version of the pack the index offers: a strict semantic version (`MAJOR.MINOR.PATCH[-prerelease][+build]`) without a leading `v`, such as `1.0.0`. |
| `description` | One line saying what the pack holds. |
| `tags` | Lower-case words a search also matches. |
| `license` | The license of the pack's files, as an SPDX expression such as `CC0-1.0` or `MIT OR Apache-2.0`. |
| `authors` | Version 2, optional: the people or organizations who made it, each named once. |
| `homepage` | Version 2, optional: an http or https URL of a page about it. |
| `icon` | Version 2, optional: an https URL of a square image (plain http only to a loopback host). |
| `screenshots` | Version 2, optional: https URLs of images that show it, each listed once. |
| `source` | The pack's directory: a slash-separated path relative to the index that stays inside the library, or an https URL (plain http only to a loopback host). |
| `sha256` | The pack's digest (below). |

Each entry of `plugins` describes a Go plugin whose code stays in its author's module, so the rule that a pack carries no code is unchanged. Its `description`, `tags`, `license`, `authors`, `homepage`, `icon` and `screenshots` are as for a pack, and:

| Field | What it holds |
| --- | --- |
| `name` | The plugin's name in its `plugin.yaml`; unique among the plugins. A pack may share it, as a plugin pack that turns the plugin on often does. |
| `module` | The plugin's Go module path, which its `plugin.yaml` names; unique among the plugins. |
| `version` | The latest version of the module the index offers, without the leading `v`, such as `1.2.0`, of the major version its path names (`0.x` or `1.x` without a `/vN` suffix, `2.x` for `/v2`). The version a project builds with stays the one its `go.mod` requires. |
| `engine` | The constraint on `github.com/nsgo-dev/nsgo-game` that the plugin's `plugin.yaml` states at `version`, such as `>=0.4.0 <0.5.0`. |
| `manifestSHA256` | The SHA-256 of the plugin's `plugin.yaml` at `version`, in lower-case hexadecimal. |

`library.ParseIndex` refuses unknown fields, other versions and duplicate names, and `EncodeIndex` writes the form `ParseIndex` reads back unchanged, in the version it read. A fetched pack whose manifest's name, kind or version differs from its entry, or whose digest differs from `sha256`, is refused.

## Signed entries

A digest proves a pack's bytes match its index entry, not who wrote the entry. In a version 2 index a publisher signs its entries, and can withdraw a release after publishing it:

```yaml
version: 2
publishers:
  - id: example
    root: ed25519:iojj3XQJ8ZX9UtstPLpdcspnCb8dlBIb83SIAbQPb1w=
    revocations: eyJib2R5Ijoi...
packs:
  - name: dungeon-tiles
    # ... the version 1 fields ...
    publisher: example
    certificate: eyJib2R5Ijoi...
    signature: eyJib2R5Ijoi...
    review: community
```

| Field | What it holds |
| --- | --- |
| `publishers[].id` | The publisher's name, written as a pack name is; unique in the index. |
| `publishers[].root` | The publisher's root public key, `ed25519:` and its base64. |
| `publishers[].revocations` | The publisher's newest revocation list, signed by its root: the release keys and pack digests that must not install, and a sequence number. |
| `publisher` | The publisher that signed the entry, listed under `publishers`. |
| `certificate` | The root's certificate for the release key that signed the entry, which bounds when the key may sign. |
| `signature` | The release key's signature over the entry's publisher, name, kind, version and digest. |
| `review` | `official`, `reviewed` or `community`. Only the official index, the one `game library` reads by default, may mark entries `official` or `reviewed`; entries of every other index show as `community` whatever they say. |

`publisher`, `certificate` and `signature` are all set or all left out. The signature covers what decides which bytes install, the publisher, name, kind, version and digest; it does not cover the entry's description, tags, license, authors, homepage, icon or screenshots, nor the index's `plugins` list, so whoever can change the index can still change those without breaking the signature. The certificate, signature and revocation list are [NSGo package signing](https://github.com/nsgo-dev/nsgo/tree/main/tsx/pkg) documents, base64-encoded so the index stays text: the same Ed25519 root and release keys, in signing contexts of their own so none of them passes for another or for an NSGo package.

Installing, from the command or the editor, checks a signed entry and refuses it when:

- its certificate is not signed by its publisher's root, or its signature is not by the release key the certificate names, or covers another entry or a time outside the certificate;
- its publisher's revocation list names its release key or its digest;
- its publisher's revocation list is older than one the project saw before, or gone after one was seen. The project remembers the newest list of each root in `.game/library-trust.yaml`, so an index replaying an old list cannot undo a revocation for a checkout that saw the newer one.

An unsigned entry installs with a warning, unless the project's `game.yaml` sets `requireSigned: true`, which refuses it.

### Publishing signed entries

```sh
go tool game library keygen -publisher example -out keys
go tool game library -index library sign -key keys/example.release.key -cert keys/example.release.cert dungeon-tiles
go tool game library -index library revoke -key keys/example.root.key example 6a3803d5f059902a
```

`keygen` writes three files and prints the `publishers` entry to add to the index: `example.root.key`, the root key; `example.release.key`, a release key; and `example.release.cert`, the root's certificate for it, valid for two years or for `-valid`. `-root` certifies a new release key with an existing root instead of making one, to rotate release keys. `sign` signs the named entries of a local index with the release key and writes the index back as version 2, after checking the signatures verify against the publisher it lists. `revoke` adds release key IDs (16 hexadecimal digits) and pack digests (64) to the publisher's revocation list, signs it with the root key under the next sequence number, and writes the index back.

Keep the keys out of the repository:

- Keep the root key offline, on a machine or a hardware-encrypted drive that does not build or publish, and back it up: it is the only way to certify new release keys and to revoke anything. Losing it means publishing under a new root that every project must take on trust again.
- Keep the release key where publishing happens, such as a CI secret, and rotate it with `keygen -root` before its certificate ends.
- When a release key leaks, revoke its ID with the root key and sign again with a new one; entries it signed stop installing. When a release is broken or malicious, revoke its digest.
- Key files are text starting with `ed25519-secret:`; `keygen` writes them readable only by their owner, and the index refuses one pasted where a public key belongs.

## A pack

A pack is a directory holding its manifest, `pack.yaml`, and the files the manifest lists:

```yaml
version: 1
name: dungeon-tiles
kind: asset
packVersion: 1.0.0
description: A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
license: CC0-1.0
files:
  - tiles.json
  - tiles.png
autoload:
  resources:
    - name: dungeon-tiles
      path: tiles.json
```

| Field | What it holds |
| --- | --- |
| `version` | The manifest schema version, `1`. |
| `name`, `kind`, `packVersion`, `description`, `license` | As in the index, which repeats them. |
| `into` | The project directory the pack's files go to; left out, `packs/<name>`. |
| `files` | The pack's files other than `pack.yaml`, as slash-separated paths inside its directory. A file not listed is not part of the pack. |
| `autoload` | The `scenes` (`.yaml` or `.yml`) and `resources` among `files` that installing adds to `game.yaml`'s autoload section, each with the `name` it is autoloaded under. |
| `plugins` | The editor plugins a plugin pack turns on; a plugin pack names at least one, and the other kinds none. |

A pack's digest is the SHA-256 of the listing `sha256sum` prints for its files, `pack.yaml` included, named in byte order: one line per file of its SHA-256 in lower-case hexadecimal, two spaces and its path. `go tool game library digest <pack-dir>` prints it.

## Publishing a pack or plugin

`go tool game library publish <dir>` validates a pack directory (via `pack.yaml`) or a Go plugin module directory (via `plugin.yaml`, `go.mod` and its entry package directories), computes its digest (`sha256` for a pack, `manifestSHA256` for a plugin), writes the new or updated entry to a local index deterministically, and prints the unified diff:

```sh
go tool game library publish library/packs/my-pack -tags 2d,tiles
go tool game library -index ../studio-lib publish ./my-plugin -version 1.2.0 -tags gameplay,editor
go tool game library publish ./my-plugin -version 1.2.0 -pr
```

- **Target index**: `-index` names the local index file or directory to update. When `-index` is omitted, `publish` updates `library/index.yaml` in the current directory if it exists.
- **Packs**: `source` defaults to `<dir>`'s path relative to the index directory when `<dir>` lies inside it; pass `-source` for an external pack URL or another path. A version 1 index stays version 1 unless the entry uses version 2 fields (`-authors`, `-homepage`, `-icon`, `-screenshots`). Updating an existing pack preserves optional metadata you did not pass, keeps its signature if only display metadata changed, and clears a stale signature (with a note) when its kind, version or digest changed.
- **Plugins**: `version` comes from `-version` (a leading `v` is stripped) or, when omitted, from the highest `v<semver>` git tag pointing at `HEAD` in `<dir>`. `description` and `license` must be set in `plugin.yaml`; `authors` and `homepage` default to `plugin.yaml`'s `authors` and `repository` unless overridden with `-authors` or `-homepage`. Publishing a plugin raises a version 1 index to version 2.
- **Opening a pull request (`-pr`)**: commits the updated index (and the pack directory if it lives inside the index's repository) on a new `library/publish-<kind>-<name>-<version>` branch when on `main`/`master` or the current branch otherwise, pushes it to `origin`, and opens a pull request with `gh`. Existing staged changes or an unchanged index are refused.

To add a pack to the shared library:

1. Add the pack's directory under `library/packs/<name>` with its `pack.yaml` and files. Every file must be yours to share under the license the manifest names.
2. From the repository root, run `go run ./cmd/game library publish library/packs/<name>` (add `-tags` and optional metadata flags, and `-pr` to open the pull request with `gh`).
3. Open a pull request. The library's tests fetch every pack of the index, so a digest or a manifest that does not match its entry fails CI.

A team can keep a library of its own anywhere it can serve files over https, or in a directory of its repository, and list it under `libraries` in `game.yaml` or point `-index` at it. Plain http is accepted only for a loopback host, such as a local test server, for the index and for a pack's `source` alike, and every file is limited to 64 MiB. A server that does not connect within 30 seconds or answer within a minute, or a file that takes longer than 10 minutes, is given up on.

## In Go

`library.Open(ctx, location)` reads an index and `Library.Fetch(ctx, name)` fetches and checks a pack; `Index.Search(kind, query)` finds packs and `Index.SearchPlugins(query)` plugins, and `Index.Find` and `Index.FindPlugin` look one up by name. `BuildPackEntry` and `BuildPluginEntry` validate a pack or plugin module in an `fs.FS` and build an entry, and `PublishPack` and `PublishPlugin` insert or update it deterministically in a copy of an `Index` and encode the result. `library.Install(projectDir, pack, dir)` and `library.Remove(projectDir, name)` change a project directory. `PlanInstall` and `PlanRemove` work out the same change without writing, from an `fs.FS` and a `project.File`, and `Change.Apply` writes it. `Library.Verify(name, state, requireSigned)` checks an entry's signature and revocations against a `TrustState`, and `Library.VerifyInProject` does so for a project directory, reading `requireSigned` from its `game.yaml` and keeping its `.game/library-trust.yaml`; `GenerateKey`, `Certify`, `SignEntry` and `Revoke` make what the `keygen`, `sign` and `revoke` verbs write.
