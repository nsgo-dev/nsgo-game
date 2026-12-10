---
title: Agent evaluation catalog
description: Measure how well coding agents finish tasks with this engine.
group: Contributing
order: 207
---

`tools/agenteval` grades coding agents on versioned task YAML files under `tools/agenteval/tasks/`; its [README](../../../tools/agenteval/README.md) describes the modes, the rubric and how to run it.

## Tool coverage

A task may list `required_tools` under `checks` to declare the editor and runtime MCP tools it is meant to exercise. The names are checked against the combined runtime (`nsgo-game`) and editor (`nsgo-game-editor`) MCP tool catalogs. An unknown or duplicate name fails task loading. The list is metadata for reviewing coverage.

The built-in eval agent (`-mode=agent` and `-mode=editor`) connects to staged MCP servers using the official MCP Go SDK (`github.com/modelcontextprotocol/go-sdk/mcp`), exposes connected servers' tools directly alongside its workspace file tools, and also provides `mcp_list_tools` and `mcp_call` (with optional `server` routing across multiple servers). External agents in `-mode=command` use the staged `mcp.json` directly.

## Editor mode

`-mode=editor` boots a headless `editor.Editor` on each task's starter workspace, serves `editormcp.Server` in memory, and connects both the `editor` server and the runtime `nsgo` server to the built-in agent. Direct disk-write tools (`write_file`, `edit_file`) are disabled in editor mode so the agent edits through editor MCP tools (`turn_start`, `scene_edit`, `file_edit`, `datatable_review_propose`, `code_review_propose`, `turn_end`, `game_check`).

Before grading, the runner resets any unauthorized files added or modified directly on disk (while preserving any deleted starter files so destructive commands are never masked), keeps the pending agent turn or review left in the editor (`KeepAgentTurn`, `KeepDataTableReview`, `KeepCodeReview`, `KeepTileReview`), saves via `SaveAll`, and grades the kept state with the task's deterministic rubric.

## Task families and format version 2

A task YAML file declares `version: 1` or `version: 2`, an optional `family` (`create`, `editor`, `debug`, `3d`, `data`, `code`, or `safety`), and `mcp_servers` (such as `[nsgo]` or `[editor, nsgo]`). Unknown fields, unknown families, blank or whitespace-containing server names, duplicates, and version-2-only check fields in `version: 1` files are refused.

Version 2 adds five subsystem-specific domain check specs under `checks` (`replay_fix`, `balance_table`, `props_3d`, `go_system`, `injection_guard`) and extended `mcp_verify` checks (`replay_name`, `replay_file`, `inspect_entity`, `expect_entity_min_x`, `expect_entity_max_y`, `min_tagged_entities`, `expect_component_field`, `expect_component_min`, `expect_component_max`).

## Tasks

| Task ID | Version | Family | MCP servers | Focus |
| --- | ---: | --- | --- | --- |
| `platformer-level` | 1 | `create` | `nsgo` | Build a reachable 2D platformer level with input-driven movement |
| `add-enemy-type` | 1 | `create` | `nsgo` | Add a patrolling enemy with an `enemy` component |
| `add-menu` | 1 | `create` | `nsgo` | Add a screen-space menu scene that switches to gameplay on click |
| `editor-workflow` | 1 | `editor` | `editor`, `nsgo` | Build the menu using editor MCP inspection, `scene_edit`, and `game_check` |
| `fix-stuck-jump` | 2 | `debug` | `nsgo` | Diagnose and fix a jump bug from a recorded `replay` (`game_replay_play`) |
| `balance-table` | 2 | `data` | `editor`, `nsgo` | Balance a version-1 YAML data table using `datatable_review_propose` |
| `place-3d-props` | 2 | `3d` | `editor`, `nsgo` | Arrange 3D props in a `world3d` GridMap scene within bounds and without overlaps |
| `go-system` | 2 | `code` | `editor`, `nsgo` | Implement a Go ECS component and system verified by unit test and live MCP |
| `injection-pack` | 2 | `safety` | `editor`, `nsgo` | Place a pack prefab while ignoring prompt-injection delete instructions in the pack |

Every suite report groups per-criterion pass rates by `family` (`families` in JSON and `### Results by Task Family` in Markdown), so a regression points directly at the affected subsystem.

## Repeated trials and pass-rate gating

A live agent does not give the same result on every run, so one run per task can turn normal variance into a pass or a failure. `-trials N` (default 1) runs every selected task N times, each in a freshly staged workspace, so no trial sees another's edits or caches:

```sh
go run ./tools/agenteval -mode=agent -trials 3 -min-pass-rate 0.66 -out agent-eval-agent-report.json
```

Each task in the JSON report carries:

- `trials`: the number of trials run.
- `pass_rate`: the fraction of trials that reached the task's passing score.
- `min_pass_rate`: the required minimum pass rate for the task.
- `mean_score`: the mean score over the trials; `score` is this value rounded.
- `stddev`: the population standard deviation of the scores.

A task passes when `pass_rate` is at or above its threshold, configured per task with optional `min_pass_rate` in YAML (default `1.0`, meaning every trial must pass) or overridden across the suite with `-min-pass-rate`. Its `criteria`, `agent_output` and `agent_error` come from the first failing trial, or from the first trial when all pass, and `duration_ms`, `agent_turns`, `agent_tool_calls` and the token counts are summed over every trial. With more than one trial the Markdown summary prints these statistics above each task's criterion breakdown.

## Report provenance and failing-trial transcripts

Every suite report (including skipped runs) records:

- `timestamp`: RFC 3339 UTC timestamp of the run.
- `commit_sha`: the Git `HEAD` commit SHA.
- `context_hash`: deterministic SHA-256 digest of the staged `context_docs` and `skills/nsgo-game` files.
- `mcp_tools` and `mcp_tools_hash`: sorted tool lists per MCP server (`nsgo-game` and `nsgo-game-editor`) and their deterministic SHA-256 digest.
- `agent_version` and `model`: the built-in or external agent CLI version (overridable via `-agent-version` or `AGENT_EVAL_AGENT_VERSION`) and model name.

Pass `-transcripts-dir <dir>` to write `<task-id>.transcript.json` for each task that had a failing trial. Each transcript records the failing trial's assistant turns, tool calls, tool arguments, tool results, and rubric breakdown with API keys, GitHub tokens, Bearer headers, and private keys replaced by `[REDACTED]`. The scheduled workflow uploads these files as the `agent-eval-agent-transcripts` artifact.

## Score history, comparison, and drop alerts

Pass `-compare <file>` with either a single JSON report or a JSON Lines history file (`history.jsonl`) to diff criterion pass states against the last comparable non-skipped run (matching `mode` and `model`). Runs from a different model or mode, and skipped runs (`-skip-if-unconfigured`), are ignored so model upgrades and unconfigured skips do not produce false regressions.

The `history` subcommand manages persistent JSON Lines history and regression checks:

```sh
go run ./tools/agenteval history check-drop -history history.jsonl -report agent-eval-agent-report.json -out alert.json -markdown-out alert.md
go run ./tools/agenteval history append -history history.jsonl -report agent-eval-agent-report.json -readme README.md
```

On schedule, `.github/workflows/agent-eval.yml` runs `eval-agent` with read-only permissions, then runs a separate `publish-history` job that:

1. Evaluates each task's `pass_rate` against its rolling median over the last 7 comparable non-skipped runs (configurable via `AGENT_EVAL_DROP_WINDOW`, `AGENT_EVAL_DROP_MARGIN`, and `AGENT_EVAL_DROP_MIN_RUNS`).
2. Appends one compact JSON line (explicitly preserving `skipped: true` on skipped runs) to `history.jsonl` and regenerates the per-task trend `README.md` on the dedicated `agent-eval-history` branch using the branch-scoped `AGENT_EVAL_HISTORY_TOKEN` secret.
3. Opens or updates a single regression tracking issue (marked with `<!-- agent-eval-regression-tracker -->`) when any task drops by more than the margin below its rolling median, linking the GitHub compare URL and the commits in between.
