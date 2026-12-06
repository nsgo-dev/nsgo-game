# Agent Note: one repository as game engine and real-time 3D toolkit

Status: implemented

## Problem

The repository described itself three ways: `AGENTS.md` called it "a game layer for NSGo apps", the docs overview called it a "2D and 3D game layer", and the README and the GitHub description called it a "game engine". Meanwhile the 3D stack (`render3d`, `gltf`, `ktx2`, `scene3d`, `sceneformat`, `scenemodel`, `world3d/csg`, `anim3d`, `cutscene`, `postfx`) grew into scene modeling, seekable timelines, CSG and headless rendering, and non-game tools such as [Kiln](https://github.com/nsgo-dev/kiln-app) import it. "Game layer" undersold the scope, and nothing told a non-game user that the 3D packages are meant for them too.

## Decision

The repository is one product, NSGo Game, described everywhere as "a pure-Go 2D and 3D game engine and real-time 3D toolkit for NSGo apps": `AGENTS.md`, the README in every language, `docs/en/index.md` and `docs/zh/index.md`, and the GitHub description and topics. The docs overview carries a "3D without a game" item that says which packages a non-game app imports and names Kiln as an example. The name stays under the NSGo brand and the repository name stays `nsgo-game`, because the engine only runs inside an NSGo view and the brand assets (nsgo.games, NSGo Game Editor) already carry that name.

The 3D packages stay in the root module. A non-game app pays only for what it imports: `render3d`, `scenemodel` and `world3d/csg` do not import the root `game` package, the genre kits, the editor or the online services; `cutscene` does import the root package for `game.Loop`.

## Alternatives considered

1. **Split the 3D stack into its own repository or module (for example `nsgo-3d`)**: non-game users would get a dependency named for what they use, and the stack could release on its own cadence. Rejected for now because the 3D packages and the game packages change together: `scenemodel` builds `physics3d` bodies, joints and cloth, `cutscene` carries rigid-body and ragdoll tracks, and `sceneformat` defines render and physics components in one schema, so most 3D pull requests would become paired cross-repository changes released in order. Per-package imports already keep unrelated code out of a non-game binary. Revisit when a non-game consumer needs a stable 3D API on its own release cadence, or when a 3D package starts importing game-only packages.
2. **A separate brand for the engine**: a name of its own, like Godot or Bevy, would not read as "a game" and would not tie the engine to NSGo. Rejected because the engine cannot run without NSGo, so the NSGo name tells users the requirement up front, and the site, editor and README in 14 languages already carry the NSGo Game name.
3. **Rename the repository to `nsgo-engine`**: matches the description. Rejected because `nsgo-engine` reads as the engine of the NSGo framework itself.

## Consequences

- New docs and copy describe the repository with the same sentence; "game layer" is no longer used for the whole repository.
- The website copy in `website/src/copy` still says "game layer" and is updated separately.
- The module path is still `github.com/nsgo-dev/game` while the repository is `nsgo-dev/nsgo-game`, and resolves through GitHub's rename redirect; aligning it is a separate mechanical change.
- Package placement rules are unchanged; see [repository layout](2026-11-27-repository-layout-2.md).
