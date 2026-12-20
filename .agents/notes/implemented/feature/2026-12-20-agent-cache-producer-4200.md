# Agent Note: The editor produces and reads agents-cache.yaml, and one model-ID rule

Status: implemented

## Problem

`pkg/editor/agentdir` shipped a documented, schema-checked `agents-cache.yaml` format that nothing wrote or read (#4200). The editor found local agents its own way, resolving only `claude` and `codex`, and never asked any of them for a version. The format's `ValidateModelID` also accepted a leading `-`, while the local agent runners refused it, so the validator claimed a command-line safety the runners did not trust.

## Decision

`ValidateModelID` is the one model-ID rule: 1 to 128 letters, digits and `. _ : / @ + -`, not starting with `-`. `validateCLIModelValue` in `pkg/editor/agent_runner_desktop.go` keeps only its empty-value pass-through and its messages and calls it, so the CLI and ACP runners and the cache accept the same model IDs and reasoning efforts. The runners therefore start accepting `@` and `+`, which `-c model_reasoning_effort="…"` and `--model` take as plain characters.

`detectLocalAgents` in `pkg/editor/first_run.go` runs `localAgentProbe` (`pkg/editor/agent_cache.go`) over the person's agent table (`UserAgentDefinitions`, the built-in rows when `agents.yaml` cannot be read). Each row whose binary `resolveLocalAgentBinary` finds keeps a cache entry for the same row and binary checked less than a day ago; the others are asked `--version` through `agentdir.Probe`, concurrently, so a pass waits at most one probe timeout. A binary whose probe fails is kept without a version, so a broken agent costs one timeout a day rather than one per detection. The cache sits beside `agents.yaml`, is rewritten through a temporary file with mode `0600` only when its bytes change, and a file `DecodeCache` refuses counts as empty and is replaced.

The Connect step still offers only Claude Code, Codex and an API key, because `defaultFirstRunConnectAgent` and the first-run runner can start only those; other rows are probed into the cache for the follow-up #1938 describes. `FirstRunAgentOption.Version` carries the version number (`agentVersionLabel`, the first word of the first line that starts with a digit), shown after "Found on this computer" and after the agent's name in Settings.

## Alternatives considered

- Offer every installed table row in the Connect step: it is what "iterate the agent table" first suggests, but the Connect handshake refuses any kind other than `claude` and `codex`, and `StartWithAI` would auto-select an installed Kimi or Gemini row and fail. Widening the handshake belongs with the sign-in work in #1938.
- Keep the runner's narrower character set (no `@`, `+`) and tighten `ValidateModelID` to it: the cache format has documented `@` and `+` since #2217 and model IDs such as `vendor/model@2025+beta` exist; the only unsafe shape either side had to refuse was a leading `-`.
- Re-probe on every detection without a cache: simplest, but `--version` of a Node-based agent takes hundreds of milliseconds and detection runs from render closures and every Connect refresh.

## Consequences

- `TestFirstRunDetectionProbesAgentsAndReusesTheCacheForADay` in `pkg/editor/agent_cache_test.go` runs a fake `claude` through `RefreshDetectedLocalAgents`, checks the version in the option, decodes the cache and re-encodes it to the same bytes, checks mode `0600`, and counts `--version` calls at 0 h, 23 h and 25 h. `TestRunnerAndCacheAcceptTheSameModelIDs` holds the runner to `ValidateModelID` on one table.
- An `init` in that test file points the package's other tests away from the person's cache and installed binaries; a new test of detection builds its own `localAgentProbe`.
- Re-probing a binary replaces its entry, so sign-in states and model lists a later producer writes live only until the entry ages out; that producer has to refresh them on the same schedule.
