---
title: Modding Guide for Players
description: Make a mod for a game built with NSGo Game.
group: Modding
order: 151
---

This guide is for players and mod authors who want to make mods for a game built with NSGo. You do not need to read Go code or rebuild the game. Everything you write is plain text: YAML for your mod manifest and tests, and TypeScript/TSX for your mod script.

## What comes in a game's mod kit

A moddable game ships a **mod kit** folder (for example, `caverun-mod-kit/`). Inside it you will find:

| File | What it is for |
| --- | --- |
| `README.md` | Lists every event, spawnable prefab, state key, sound, UI slot, and custom capability the game exposes |
| `modkit.yaml` | Machine-readable description of the game's mod API used by `game mod check` and `game mod test` |
| `game.d.ts` | TypeScript autocomplete and type definitions for `import { ... } from "game"` in VS Code and other editors |
| `mod.schema.json` | JSON Schema for `mod.yaml` autocomplete and validation |
| `sample-mod/` | A working example mod (`mod.yaml`, `mod.tsx`, and `mod.test.yaml`) you can copy, test, and run |

If you have the game's source directory (for example `examples/caverun`), you can also generate its kit yourself:

```sh
go tool game mod sdk -out ./my-kit examples/caverun
```

## 1. Create a new mod

Start from the game's mod kit so your new mod folder gets `game.d.ts`, `mod.schema.json`, a valid `mod.yaml`, a starter `mod.tsx`, and a starter `mod.test.yaml`:

```sh
go tool game mod new -kit ./caverun-mod-kit -author "Your Name" ./my-first-mod
```

Want a pure art, sound, localization, or data-table pack with no code? Pass `-content-only`:

```sh
go tool game mod new -content-only -author "Your Name" ./my-texture-pack
```

## 2. Describe your mod in `mod.yaml`

Open `my-first-mod/mod.yaml`. Every mod declares its identity, version, entry script, and the capabilities it needs:

```yaml
manifestVersion: 2
id: com.example.bonus-gems
name: Bonus Gems
version: 0.1.0
author: Your Name
description: Awards bonus points whenever the player picks up a gem.
entry: mod.tsx
gameVersion: '>=0.1.0'
capabilities: [readState, writeState, spawnEntity, ui]
```

Capabilities act as a permission list shown to players. Only ask for what your mod actually calls:

| Capability | Allows your mod to call |
| --- | --- |
| `readState` | `getState(key)` |
| `writeState` | `setState(key, value)` |
| `spawnEntity` | `spawn(prefab, x, y, props)` |
| `emitEvent` | `emit(name, payload)` |
| `ui` | `mountPanel(id, render, slot)` and `unmountPanel(id)` |
| `audio` | `playSound(name, opts)` |
| `storage` | `storageGet`, `storageSet`, `storageRemove` (and `setState`) |

Hooks (`onStep`, `onEvent`), `log`, and `modInfo` need no capability at all. Some games also define dotted custom capabilities (such as `inventory.read`) documented in the kit's `README.md`.

## 3. Write your script in `mod.tsx`

Open `my-first-mod/` in VS Code or any TypeScript-aware editor. Because `game.d.ts` sits beside `mod.tsx`, your editor will autocomplete the game's event names, payload fields, prefab names, and state keys.

```tsx
import { Text, View } from "nsgo";
import { onEvent, getState, setState, spawn, mountPanel, log } from "game";

let combo = 0;

onEvent("gem_collected", (payload) => {
  combo += 1;
  const cur = (getState("score") as number) ?? 0;
  setState("score", cur + 50);
  const px = (getState("playerX") as number) ?? 0;
  const py = (getState("playerY") as number) ?? 0;
  spawn("popup", px, py - 12, { text: "+50 BONUS" });
  log("Gem combo", combo, "value:", payload?.value ?? 0);
});

mountPanel("bonus-gems-badge", () => (
  <View>
    <Text>Bonus Gems Active</Text>
  </View>
), "hud");
```

## 4. Validate your mod before launching the game

Run `game mod check` to catch typos in `mod.yaml`, missing capabilities, unknown host capabilities, broken imports, or TSX/TypeScript syntax errors immediately:

```sh
go tool game mod check -kit ./caverun-mod-kit ./my-first-mod
```

If your mod depends on or conflicts with sibling mods, pass `-mods-dir` to check version constraints, load order, and content-override conflicts across the whole folder:

```sh
go tool game mod check -kit ./caverun-mod-kit -mods-dir ./mods ./mods/my-first-mod
```

## 5. Test your mod headlessly with `mod.test.yaml`

You do not need to launch the game and play to level 3 every time you tweak your script. Write a `mod.test.yaml` file inside your mod folder and run it against a fake bridge built from the kit:

```yaml
version: 1
name: Bonus Gems tests
mod: .
kit: ../caverun-mod-kit/modkit.yaml
state:
  score: 100
  playerX: 64
  playerY: 120
cases:
  - name: awards bonus points and spawns popup on gem pickup
    steps:
      - emit:
          name: gem_collected
          payload:
            value: 100
            gems: 1
            score: 100
    expect:
      state:
        score: 150
      stateWrites:
        - key: score
          value: 150
      spawns:
        - prefab: popup
          x: 64
          "y": 108
          props:
            text: "+50 BONUS"
      logs:
        - contains: "Gem combo 1"
      panels:
        - id: bonus-gems-badge
          slot: hud
```

Run your tests:

```sh
go tool game mod test -kit ./caverun-mod-kit ./my-first-mod
```

Each test case starts from a clean state, steps the simulation (`step: { count: N, dt: 1 }`), sends events (`emit`), updates state (`setState`), or reloads the mod (`reload: true`), then checks `spawns`, `spawnCount`, `events`, `eventCount`, `state`, `stateWrites`, `sounds`, `logs`, and `panels`.

## 6. Run live with hot reload

Launch the game pointing at your mod directory. Every time you save `mod.tsx` or `mod.yaml`, the game reloads your mod automatically without restarting:

```sh
go tool game mod run ./path/to/game-binary ./my-first-mod
```

If you are running against a game's source directory (such as `examples/caverun`), pass the directory instead of a binary:

```sh
go tool game mod run examples/caverun ./my-first-mod
```

Pass `-watch=false` to load the mod once without watching disk changes.

## 7. Package your mod for sharing

When your mod checks and tests cleanly, package it into a deterministic `.zip` archive with `mod.yaml` at the root — ready to upload to mod.io, Nexus Mods, itch.io, or your own site:

```sh
go tool game mod pack -kit ./caverun-mod-kit -out bonus-gems-0.1.0.zip ./my-first-mod
```

Packing validates the mod first, refuses symlinks that escape the mod folder, sorts every file path, and normalizes timestamps so the same files always produce the exact same zip bytes. Pass `-sign <key-file>` with an Ed25519 private key to embed a deterministic `mod.sig.json` signature verified by `Manager.InstallZip`.

---

For game developers integrating `pkg/modding` and declaring a game's `modding.Surface` in Go, see [modding](modding.md).
