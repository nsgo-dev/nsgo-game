---
title: 玩家模组制作指南
description: 为用 NSGo Game 制作的游戏编写模组。
group: 模组
order: 151
---

本指南面向想为 NSGo 游戏制作模组的玩家与模组作者。你无需阅读 Go 代码，也无需重新编译游戏。你编写的所有内容都是纯文本：用 YAML 编写模组清单与测试，用 TypeScript/TSX 编写模组脚本。

## 游戏模组工具包里有什么

支持模组的游戏会附带一个 **模组工具包（mod kit）** 目录（例如 `caverun-mod-kit/`），里面包含：

| 文件 | 用途 |
| --- | --- |
| `README.md` | 列出游戏开放的全部事件、可生成预制体、状态键、音效、UI 插槽与自定义能力 |
| `modkit.yaml` | 供 `game mod check` 和 `game mod test` 读取的机器可读游戏接口描述 |
| `game.d.ts` | 供 VS Code 等编辑器为 `import { ... } from "game"` 提供自动补全与类型检查的 TypeScript 声明 |
| `mod.schema.json` | 供编辑器校验与补全 `mod.yaml` 的 JSON Schema |
| `sample-mod/` | 可直接复制、测试并运行的示例模组（`mod.yaml`、`mod.tsx`、`mod.test.yaml`） |

如果你手头有游戏源码目录（例如 `examples/caverun`），也可以自己导出它的工具包：

```sh
go tool game mod sdk -out ./my-kit examples/caverun
```

## 1. 创建新模组

基于游戏的模组工具包脚手架创建模组目录，它会自动复制 `game.d.ts` 和 `mod.schema.json`，并生成有效的 `mod.yaml`、起步脚本 `mod.tsx` 与测试文件 `mod.test.yaml`：

```sh
go tool game mod new -kit ./caverun-mod-kit -author "你的名字" ./my-first-mod
```

如果想制作纯美术、音效、本地化或数据表覆盖包（不含代码），加上 `-content-only`：

```sh
go tool game mod new -content-only -author "你的名字" ./my-texture-pack
```

## 2. 在 `mod.yaml` 中描述你的模组

打开 `my-first-mod/mod.yaml`。每个模组都需要声明标识、版本、入口脚本以及所需能力：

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

能力列表就是展示给玩家的权限清单，请只申请你的模组实际会调用的能力：

| 能力 | 允许模组调用的接口 |
| --- | --- |
| `readState` | `getState(key)` |
| `writeState` | `setState(key, value)` |
| `spawnEntity` | `spawn(prefab, x, y, props)` |
| `emitEvent` | `emit(name, payload)` |
| `ui` | `mountPanel(id, render, slot)` 与 `unmountPanel(id)` |
| `audio` | `playSound(name, opts)` |
| `storage` | `storageGet`、`storageSet`、`storageRemove`（及 `setState`） |

事件与步进钩子（`onStep`、`onEvent`）、`log` 以及 `modInfo` 不需要任何能力。部分游戏还会声明带点号的自定义能力（如 `inventory.read`），详见工具包里的 `README.md`。

## 3. 在 `mod.tsx` 中编写脚本

用 VS Code 或任意支持 TypeScript 的编辑器打开 `my-first-mod/`。因为 `game.d.ts` 就在 `mod.tsx` 旁边，编辑器会自动补全该游戏的事件名、载荷字段、预制体名称和状态键。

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

## 4. 启动游戏前先离线检查模组

运行 `game mod check` 可以立刻发现 `mod.yaml` 拼写错误、漏填能力、未知宿主能力、无效模块导入或 TSX/TypeScript 语法错误：

```sh
go tool game mod check -kit ./caverun-mod-kit ./my-first-mod
```

如果你的模组声明了对其他模组的依赖或冲突，可加上 `-mods-dir` 检查整个模组目录的版本约束、加载顺序与内容覆盖冲突：

```sh
go tool game mod check -kit ./caverun-mod-kit -mods-dir ./mods ./mods/my-first-mod
```

## 5. 用 `mod.test.yaml` 无头测试你的模组

每次修改脚本都不必重新启动游戏玩到第三关。只需在模组目录里编写 `mod.test.yaml`，就能针对由工具包构建的模拟桥接运行无头测试：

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

运行测试：

```sh
go tool game mod test -kit ./caverun-mod-kit ./my-first-mod
```

每个测试用例都在全新隔离状态中运行，可推进固定步长（`step: { count: N, dt: 1 }`）、发送事件（`emit`）、修改状态（`setState`）或热重载（`reload: true`），然后断言 `spawns`、`spawnCount`、`events`、`eventCount`、`state`、`stateWrites`、`sounds`、`logs` 与 `panels`。

## 6. 带热重载运行游戏

直接启动游戏并指向你的模组目录。每当你保存 `mod.tsx` 或 `mod.yaml`，游戏都会自动热重载模组，无需重启：

```sh
go tool game mod run ./path/to/game-binary ./my-first-mod
```

如果你在运行游戏源码目录（如 `examples/caverun`），直接传入目录即可：

```sh
go tool game mod run examples/caverun ./my-first-mod
```

加上 `-watch=false` 可只加载一次模组而不监听磁盘改动。

## 7. 打包分享你的模组

检查和测试全部通过后，把模组打成根目录包含 `mod.yaml` 的确定性 `.zip` 压缩包，直接上传到 mod.io、Nexus Mods、itch.io 或你自己的服务器：

```sh
go tool game mod pack -kit ./caverun-mod-kit -out bonus-gems-0.1.0.zip ./my-first-mod
```

打包前会自动校验模组、拒绝逃逸模组目录的符号链接、按路径排序并归零时间戳，确保相同文件始终生成完全一致的 zip 字节流。传入 `-sign <key-file>` 并指定 Ed25519 私钥文件即可写入可由 `Manager.InstallZip` 校验的确定性 `mod.sig.json` 签名。

---

如果你是集成 `pkg/modding` 并在 Go 中声明 `modding.Surface` 的游戏开发者，请参阅 [modding](modding.md)。
