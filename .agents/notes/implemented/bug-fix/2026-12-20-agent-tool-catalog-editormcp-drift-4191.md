# Agent Note: Built-in agent tool catalog kept in step with editormcp

Status: implemented

## Problem

The built-in agent trims tool schemas per task kind ([usage and spend caps](../feature/2026-12-02-editor-agent-usage-yaml-and-spend-caps-1746.md)). `filterToolSpecsForTask` in `pkg/editor/agent_builtin.go` applies the Ask in place, Playtest, Problems and Art & Sound allowlists only to names in `knownBuiltInEditorTools`, and treats every other name as a custom or plugin tool that always passes. `editormcp` imports `pkg/editor`, so the catalog is a hand-copied list, and nothing failed when it fell behind: `game_frame_capture`, `rig_create`, `gridmap_create`, `tileset_create`, `visual_log_query` and `visual_log_scrub` were missing, so the asset creation tools were offered to the narrowly scoped task kinds and every such turn paid for their schemas (#4191).

## Decision

- `knownBuiltInEditorTools` lists every tool `editormcp` registers. `TestBuiltInToolCatalogCoversEditorMCPTools` (`pkg/editor/agent_tool_catalog_test.go`, package `editor_test`, which may import `editormcp`) builds a server and fails for any `Server.Tools` name missing from the catalog, so a new editormcp tool has to be classified in the change that adds it.
- `pkg/editor/agent_tool_catalog_export_test.go` exposes `IsKnownBuiltInEditorTool` and `FilterToolSpecsForTask` to that test only; no exported API changes.
- `visual_log_query` and `visual_log_scrub` are read tools that help explain gameplay and problems, so they join the Playtest and Problems allowlists. The create tools and `game_frame_capture` stay out of every allowlist, so only Scene edits (and any kind without an allowlist) see them.

## Alternatives considered

### Move the catalog into editormcp and inject it into the editor

`editormcp.New` already wires `Editor.AgentTools`, so it could also hand the editor each tool's task kinds, making the list impossible to drift. That spreads task-kind policy across a second package and changes the `Editor` wiring for a problem a test closes; the allowlists would still need a human decision per tool.

### Classify unknown names by editormcp `Action`

Trimming by the tool's declared action (read, edit, create) would need no list, but the allowlists are per task purpose rather than per action (Problems allows edits, Playtest allows runs), and custom or plugin tools must still pass untouched.

## Consequences

- Ask in place, Playtest, Problems and Art & Sound no longer receive `rig_create`, `gridmap_create`, `tileset_create` or `game_frame_capture`; Playtest and Problems now receive the visual log tools. `TestRestrictedTaskKindsTrimAssetCreationTools` checks both and that Scene edits keep the create tools.
- Plugin tools are added to the server at runtime and are not in `Server.Tools` for a fresh editor, so they stay outside the catalog by design.
