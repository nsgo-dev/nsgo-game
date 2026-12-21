# Agent Note: wire default one-shot agent drafters for merge, commit, and automation drafts

Status: implemented

## Problem

Earlier attribution work in [label rule-derived editor drafts](./2026-11-29-editor-rule-drafts-1508.md) relabelled the deterministic merge and automation fallbacks, but `editorcmd.New` still left `Editor.MergeSuggester`, `Editor.CommitMessageDrafter`, and `Editor.AutomationDrafter` nil. In the shipped editor, a connected local CLI/MCP or built-in agent was never asked to suggest a merge resolution, draft or redraft a commit message, or turn plain words into an automation rule, and commit fallbacks still claimed `"Drafted from N reviews and a playtest"` with agent-styled Sparkles chrome even when generated from file counts.

## Decision

`pkg/editor/agent_drafters.go` adds three default one-shot drafters (`AgentMergeSuggestion`, `AgentCommitDraft`, `AgentAutomationDraft`) and `Editor.WireDefaultAgentDrafters()`, which `editorcmd.New` calls when building the shipped editor.

- **Routing and isolation**: each drafter calls `resolveRouteAndRunnerOptions(AgentTaskSceneEdit, openDialog=false, requireConnected=true)`. When no local MCP client, injected `AgentRunner`, or active built-in model connection exists (or the agent is disabled, offline, or at its weekly limit), the drafter returns `ErrNoAgentConnected` immediately without opening the Connect dialog or spawning an external CLI. When an agent is connected, it runs a single short read-only request (`AgentPermissions{}`) on a fresh ephemeral `ThreadID` (`draft-<kind>-<seq>`), disables MCP tools and `builtInHistory` persistence on the built-in runner (`tools = nil`, `ephemeral = true`, with `deleteBuiltInThreadHistory` as defense-in-depth) so untrusted scene YAML, diffs, or user words can neither trigger tool execution nor touch/evict interactive conversation threads, and caps streamed replies at 256 KiB with prompt context cancellation.
- **Strict JSON parsing and validation**: replies must decode as a single JSON object (optionally inside one ```json fence, falling back only to the final non-empty message block when a runner streams separate blocks) with `DisallowUnknownFields()` and no trailing tokens, and are validated with the same rules as manual edits (`parseCustomObjectYAML` on `sceneformat.ParseObjectYAMLWithChildren`, rejecting multi-document YAML and checking components and physics layers, plus `validateSceneWith` on the merged scene for merge objects, non-empty single-line summary without NUL bytes for commits, and `validateAutomationRule` for automations).
- **Honest attribution and visible fallback notes**:
  - Valid agent answers mark `Source = "agent"` (`Agent's suggestion`, agent commit provenance, `Drafted by agent`).
  - `ErrNoAgentConnected` falls back quietly to the deterministic rule with `Source = "rule"` (`Suggested by rule`, `Rule` chip, `Take the rule's suggestion for all N`, `Drafted from files` for commits, neutral non-Sparkles styling) and no error banner.
  - Malformed answers (`ErrMalformedAgentDraft`) or runner failures fall back to the deterministic rule with `Source = "rule"` and a localized warning note (`FallbackNote` / `DraftFallbackNote`) rendered visibly inside the merge option card, Changes commit card, and automation draft card.
- **Keeping `editor.New` headless-deterministic**: `editor.New` leaves the three hooks nil so low-level unit tests without `editorcmd.New` do not unexpectedly invoke unrelated `AgentRunner` stubs during merge, commit, or automation tests; `editorcmd.New` wires the defaults for every shipped editor entry point.

## Alternatives considered

- **Wiring the defaults inside `editor.New` directly**: rejected because existing unit tests inject generic `AgentRunner` stubs returning plain prose for unrelated panel or automation-run assertions and would see unexpected fallback notes unless every test opted out. Wiring in `editorcmd.New` (with `Editor.WireDefaultAgentDrafters()` exported for callers and tests) matches the issue proposal and keeps headless tests deterministic.
- **Leaving rule-only heuristics in place (as weighed in [label rule-derived editor drafts](./2026-11-29-editor-rule-drafts-1508.md))**: rejected because a connected agent could never participate in merge suggestions, commit redrafting, or natural-language automation authoring. One-shot requests bounded by a 30-second timeout with automatic rule fallback preserve offline determinism while delivering real agent drafts whenever an agent is connected.

## Consequences

- Authors with a connected local or built-in agent receive real, schema-validated agent merge suggestions, commit drafts (with Redraft calling the agent again), and automation drafts.
- Authors without a connected agent see truthful rule-based labels (`Suggested by rule`, `Rule`, `Drafted from files`) with zero latency, no surprise Connect dialog, and no false agent styling.
- Malformed or failed agent answers never break the workflow and always surface a visible fallback warning note.
- `MergeOption`, `ChangesSession`, and `AutomationDraft` carry lightweight `string` source/fallback-note fields (all comparable).
