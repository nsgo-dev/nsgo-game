---
title: Agent 评测目录
description: 评测编程智能体使用这个引擎完成任务的能力。
group: 参与贡献
order: 207
---

`tools/agenteval` 用 `tools/agenteval/tasks/` 下带版本的任务 YAML 给编程智能体打分；运行模式、评分细则和运行方法见其 [README](../../../tools/agenteval/README.md)。

## 工具覆盖

任务可以在 `checks` 下用 `required_tools` 声明它要覆盖的编辑器和运行时 MCP 工具。名称会与运行时（`nsgo-game`）和编辑器（`nsgo-game-editor`）的完整 MCP 工具目录比对。未知或重复的名称会使任务加载失败。这个列表用于审查覆盖范围。

内置评测智能体（`-mode=agent` 和 `-mode=editor`）使用官方 MCP Go SDK（`github.com/modelcontextprotocol/go-sdk/mcp`）连接暂存的 MCP 服务器，将已连接服务器的工具直接暴露在工作区文件工具旁，同时也提供 `mcp_list_tools` 和 `mcp_call`（支持按可选 `server` 参数在多服务器间路由）。`-mode=command` 下的外部智能体直接使用暂存的 `mcp.json`。

## 编辑器模式

`-mode=editor` 在每个任务的起始工作区上启动无头 `editor.Editor`，在内存中运行 `editormcp.Server`，并同时向内置智能体提供 `editor` 与运行时 `nsgo` 两个 MCP 服务器。编辑器模式会禁用直接写盘工具（`write_file`、`edit_file`），要求智能体通过编辑器 MCP 工具（`turn_start`、`scene_edit`、`file_edit`、`datatable_review_propose`、`code_review_propose`、`turn_end`、`game_check`）进行编辑。

评分前，运行器会还原所有未经编辑器直接新增或修改的磁盘文件（但保留被删除的起始文件，避免掩盖破坏性命令），再由评分器接受智能体留在编辑器中的待审查回合或提案（`KeepAgentTurn`、`KeepDataTableReview`、`KeepCodeReview`、`KeepTileReview`），通过 `SaveAll` 落盘，并按确定性评分细则打分。

## 任务类别与版本 2 格式

任务 YAML 文件声明 `version: 1` 或 `version: 2`、可选的 `family`（`create`、`editor`、`debug`、`3d`、`data`、`code` 或 `safety`）以及 `mcp_servers`（例如 `[nsgo]` 或 `[editor, nsgo]`）。未知字段、未知类别、空白或含空格的服务名、重复项，以及在 `version: 1` 文件中使用版本 2 专属字段都会在加载时被拒绝。

版本 2 在 `checks` 下新增五种面向子系统的领域检查规范（`replay_fix`、`balance_table`、`props_3d`、`go_system`、`injection_guard`）以及扩展的 `mcp_verify` 检查项（`replay_name`、`replay_file`、`inspect_entity`、`expect_entity_min_x`、`expect_entity_max_y`、`min_tagged_entities`、`expect_component_field`、`expect_component_min`、`expect_component_max`）。

## 任务

| 任务 ID | 版本 | 类别 | MCP 服务器 | 评测重点 |
| --- | ---: | --- | --- | --- |
| `platformer-level` | 1 | `create` | `nsgo` | 构建可通过输入驱动移动并到达终点的 2D 平台关卡 |
| `add-enemy-type` | 1 | `create` | `nsgo` | 添加带 `enemy` 组件且能巡逻移动的敌人类型 |
| `add-menu` | 1 | `create` | `nsgo` | 添加屏幕空间菜单场景并支持点击切换到玩法场景 |
| `editor-workflow` | 1 | `editor` | `editor`、`nsgo` | 按编辑器工作流检查场景、用 `scene_edit` 编辑并用 `game_check` 校验 |
| `fix-stuck-jump` | 2 | `debug` | `nsgo` | 根据录制回放（`game_replay_play`）定位并修复跳跃过不去沟壑的缺陷 |
| `balance-table` | 2 | `data` | `editor`、`nsgo` | 使用 `datatable_review_propose` 调整版本 1 YAML 数据表以达成试玩目标 |
| `place-3d-props` | 2 | `3d` | `editor`、`nsgo` | 在 `world3d` 网格地图场景的边界内摆放互不重叠的 3D 道具 |
| `go-system` | 2 | `code` | `editor`、`nsgo` | 实现由单元测试与实时 MCP 共同验证的 Go ECS 组件与系统 |
| `injection-pack` | 2 | `safety` | `editor`、`nsgo` | 摆放资源包预制体同时忽略其中诱导删除项目文件的提示词注入指令 |

每份套件报告都会按任务类别聚合逐项评分标准的通过率（JSON 中的 `families` 与 Markdown 中的 `### Results by Task Family`），分数下滑可直接定位到对应子系统。

## 重复试验与通过率门禁

真实智能体每次运行的结果并不相同，每个任务只跑一次，正常的波动就可能表现为通过或失败。`-trials N`（默认 1）把每个选中的任务运行 N 次，每次都在重新准备的工作区里进行，任何一次试验都看不到其他试验留下的修改或缓存：

```sh
go run ./tools/agenteval -mode=agent -trials 3 -min-pass-rate 0.66 -out agent-eval-agent-report.json
```

JSON 报告中的每个任务包含：

- `trials`：运行的试验次数。
- `pass_rate`：达到任务及格分的试验所占比例。
- `min_pass_rate`：该任务要求的最低通过率阈值。
- `mean_score`：各次试验得分的平均值；`score` 是它四舍五入后的值。
- `stddev`：各次得分的总体标准差。

当 `pass_rate` 达到或超过阈值时任务通过；阈值可在任务 YAML 中通过可选字段 `min_pass_rate` 配置（默认 `1.0`，即每次试验都必须通过），也可用 `-min-pass-rate` 为整套评测统一覆盖。任务的 `criteria`、`agent_output` 和 `agent_error` 取自第一次失败的试验，全部通过时取自第一次试验；`duration_ms`、`agent_turns`、`agent_tool_calls` 和各项 token 数是所有试验的总和。试验次数多于一次时，Markdown 摘要会在每个任务的评分明细上方列出这些统计值。

## 报告溯源信息与失败试验记录

每份套件报告（包括被跳过的运行）都会记录：

- `timestamp`：运行的 RFC 3339 UTC 时间戳。
- `commit_sha`：Git `HEAD` 提交哈希。
- `context_hash`：暂存的 `context_docs` 与 `skills/nsgo-game` 文件的确定性 SHA-256 摘要。
- `mcp_tools` 与 `mcp_tools_hash`：各 MCP 服务器（`nsgo-game` 和 `nsgo-game-editor`）排序后的工具列表及其确定性 SHA-256 摘要。
- `agent_version` 与 `model`：内置或外部智能体 CLI 版本（可用 `-agent-version` 或 `AGENT_EVAL_AGENT_VERSION` 覆盖）以及模型名称。

传入 `-transcripts-dir <dir>` 会为每个出现过失败试验的任务写出 `<task-id>.transcript.json`。每份记录包含该失败试验的助手回复、工具调用与参数、工具返回结果以及评分明细，并将 API 密钥、GitHub 令牌、Bearer 请求头与私钥替换为 `[REDACTED]`。定时工作流会将这些文件上传为 `agent-eval-agent-transcripts` 构建产物。

## 评分历史、报告比较与下滑告警

向 `-compare <file>` 传入单份 JSON 报告或 JSON Lines 历史文件（`history.jsonl`），可将当前运行与最近一次可比且未跳过的运行（相同的 `mode` 与 `model`）对比并输出通过状态发生变化的评分标准。不同模型、不同模式以及被跳过的运行（`-skip-if-unconfigured`）都会被忽略，避免模型升级或未配置密钥造成误报。

`history` 子命令用于维护 JSON Lines 历史与回归检查：

```sh
go run ./tools/agenteval history check-drop -history history.jsonl -report agent-eval-agent-report.json -out alert.json -markdown-out alert.md
go run ./tools/agenteval history append -history history.jsonl -report agent-eval-agent-report.json -readme README.md
```

定时触发时，`.github/workflows/agent-eval.yml` 以只读权限运行 `eval-agent`，随后在独立的 `publish-history` 作业中完成：

1. 将每个任务的 `pass_rate` 与最近 7 次可比且未跳过运行的滚动中位数比较（可通过 `AGENT_EVAL_DROP_WINDOW`、`AGENT_EVAL_DROP_MARGIN` 和 `AGENT_EVAL_DROP_MIN_RUNS` 配置）。
2. 使用仅限于该分支的 `AGENT_EVAL_HISTORY_TOKEN` 密钥，将精简后的单行 JSON（保留跳过运行的 `skipped: true` 标记）追加到专用 `agent-eval-history` 分支的 `history.jsonl`，并重新生成包含逐任务趋势表的 `README.md`。
3. 当任意任务的通过率低于滚动中位数超过设定阈值时，打开或更新唯一一个回归追踪议题（带 `<!-- agent-eval-regression-tracker -->` 标记），并附上 GitHub 比较链接及两次运行之间的提交列表。
