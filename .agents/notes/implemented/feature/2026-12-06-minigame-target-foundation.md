# Agent Note: Mini-game target foundation

Status: implemented

## Problem

NSGo added `minigame_wechat` and `minigame_douyin` targets, but the game layer only recognized mini-program targets. Export presets rejected a `minigame` platform, release planning did not classify its targets as experimental, and asset delivery collapsed its subpackages into the main package.

## Decision

The project and release target registries accept `minigame` with WeChat and Douyin target names. Mini-game targets use the same deterministic subpackage capability and manifest layout as mini-program targets. Release planning classifies `minigame` as experimental and points to the upstream NSGo mini-game target issue.

## Alternatives considered

- Reusing the `miniprogram` platform name would avoid another preset entry, but it would prevent projects from expressing NSGo's distinct mini-game targets and would hide the target-specific release gap.
- Adding mini-game handling only in the packer would let assets split, but release validation would still reject the resulting targets before packing.

## Consequences

Projects can validate and plan `minigame` export presets and release warnings are deduplicated by the new platform. Asset delivery keeps groups in deterministic subpackages for both mini-game hosts. Host-specific publishing and editor destinations remain future work tracked by issue #3078.
