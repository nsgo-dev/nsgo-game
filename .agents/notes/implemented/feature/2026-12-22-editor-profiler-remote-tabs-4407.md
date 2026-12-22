# Agent Note: Live in-editor CPU/GPU frame flamegraph, per-asset memory table, and remote AI/Network inspector tabs

Status: implemented

## Problem

The editor Profiler panel ([2026-11-25-editor-profiler-panel.md](2026-11-25-editor-profiler-panel.md)) and Remote Inspector ([2026-11-25-editor-remote-inspector.md](2026-11-25-editor-remote-inspector.md)) only surfaced rolling aggregate frame timings, flat timing-zone averages, per-group memory totals, and entity components (#4407):

1. Investigating a single frame spike required exporting a Chrome/Perfetto trace and leaving the editor; `gamedebug.Profiler` only stored per-frame events while `StartRecording` was active and had no read-only snapshot API for nested CPU scopes aligned with GPU passes.
2. `gamedebug.MemoryTracker` already stored named per-asset entries under `groups[group][name]`, but only exposed aggregated per-group totals, leaving authors unable to identify which individual texture, mesh, audio clip, or font caused a memory budget overrun.
3. `gamedebug.Overlay` held live AI Behavior Tree / State Machine and Network telemetry, yet neither `pkg/mcp` nor the editor's Remote Inspector exposed live AI (including Blackboard entries and multi-agent trees) or Network peer/channel/replication snapshots.

## Decision

- **Lock-safe, zero-alloc live snapshots in `pkg/tooling/gamedebug`**:
  - `Profiler` maintains pre-allocated ring buffers (`recentFrames`, `recentCPUEvents`, `recentGPUEvents`) that capture recent frames continuously even without `StartRecording`, keeping steady-state `BeginFrame`/`Scope`/`RecordGPUPass` allocation-free. `FrameSpanSummaries()`, `FrameSpans(frame)`, and `SpikeFrameSpans()` copy and reconstruct nested `FrameCPUSpan` entries (computing exact `SelfNs` via interval-merged child durations so overlapping spans never produce negative self time) alongside order-preserving `FrameGPUPassSpan` entries on the same `[0, TotalDurationNs]` frame axis.
  - Frames are numbered by completed `EndFrame` count everywhere. The `StartRecording` buffers answer only while the ring is empty (after `Reset`), and recorded events carry the recording's own 1-based numbering, so lookups add or subtract the completed-frame count at `StartRecording` (`recordFrameBase`).
  - `MemoryTracker.Assets()` returns a deterministically sorted slice of `MemoryAssetEntry` (`Group`, `Name`, `Kind`, `Domain` as `ram`/`vram`, `Bytes`) sorted by descending bytes, ascending group, and ascending name.
  - `Overlay` guards AI and Network providers with dedicated mutexes (`aiMu`, `netMu`), supports single or multi-agent AI snapshots (`SetAIs`, `AISnapshots`, `HasAI`) with Blackboard entries (`BlackboardSnapshot`, `BehaviorTreeBlackboardSnapshot`), and deep-copies `NetSnapshot` (including peer `State` and `Replication` stats). Every new API has a zero-overhead `-tags release` stub.
- **Four new MCP tools in `pkg/mcp`**:
  - `game_perf_frame_spans` (optional `mode: "latest" | "spike"` or explicit `frame`), `game_perf_memory_assets` (optional `group`, `kind`, `domain`, `query`, `sort`, `desc`, `limit`), `game_ai_snapshot` (optional `agent`), and `game_net_snapshot` (optional `recent_limit`, enriching replication/rollback metrics from `gamedebug.Monitors` when present).
  - All four enforce strict unknown-field argument decoding and return structured `configured: false` JSON responses when no backing tracker is configured. `pkg/mcp/ai_net.go` carries `//go:build !release` while exported structs/constants stay in `pkg/mcp/types.go`, keeping `-tags release` file and import isolation intact.
- **Clickable Flamegraph and Per-Asset Memory table in `pkg/editor/internal/profiler`**:
  - Adds `MetricFlamegraph` (`profiler-tab-flamegraph`) displaying a clickable recorded-frame timeline strip, Spike/Latest/Prev/Next/Zoom controls, an aligned CPU+GPU flamegraph canvas with hover/click hit-testing, wheel zoom, and strict `NaN`/`Inf`/zero-division guards (`clampFlameWindow`), plus a selected-span inspector bar. Clicking any bar on the **Frame** chart or the spike callout pill on `ProfilerStripView` opens the Flamegraph directly on that frame. Clicking a span while following the latest frame pins that frame, and hovering a span holds the latest frame until the pointer leaves it, so polls refresh only `available_frames` instead of replacing the inspected spans.
  - Augments the **Memory** tab right panel with a VRAM/RAM summary, kind filter chips, `specInputField`-backed search input (so `Editor.IsTyping()` suppresses global shortcuts while typing), and clickable sortable columns (`Asset`, `Group`, `Kind`, `Size`).
  - Both views work identically in local Play mode and over remote MCP via `game_perf_frame_spans` and `game_perf_memory_assets`.
- **AI and Network tabs in the Remote Live Inspector (`pkg/editor/remote.go`, `remote_ui.go`)**:
  - Adds `RemoteTabEntity`, `RemoteTabAI`, and `RemoteTabNetwork` tabs at the top of the Remote Inspector, polling `game_ai_snapshot` and `game_net_snapshot` only while a remote session is connected and clearing state on disconnect.
  - Uses only `theme.Palette` and `ui.ColorsOf(cx)` design tokens (zero hardcoded color literals or dark-only vars) and keeps `locales/en.yaml` and `locales/zh.yaml` 100% key-matched.

## Alternatives considered

- **Reusing `StartRecording` / `WriteChromeTrace` JSON for in-editor flamegraphs**: Avoids a live ring buffer on `Profiler`, but forces continuous unbounded recording or serializing/parsing Chrome trace JSON on every 250 ms poll. Rejected in favor of a bounded pre-allocated ring buffer and structured `FrameSpanSnapshot` RPC.
- **Adding AI/Network polling to the Profiler panel instead of the Remote Inspector**: Consolidates telemetry in one window, but AI trees and network peers belong to live game-state inspection alongside entities, tunables, variables, and console commands. Rejected so the Profiler stays focused on frame/memory/monitor budgets while Remote Inspector owns runtime state.
- **Returning tool errors when AI/Network/Memory trackers are unconfigured**: Simpler handlers, but causes noisy error banners during automatic 250 ms polling for games that do not use AI or networking. Rejected in favor of structured `configured: false` JSON responses so tabs render clean empty states.

## Consequences

- **Benefits**: Authors can click a frame spike directly in the editor to diagnose CPU vs GPU bottlenecks and individual asset memory offenders without leaving Play mode or exporting traces, and can inspect live AI trees, Blackboards, and network peers over remote MCP.
- **Costs and limits**: `Profiler` keeps a bounded fixed-size ring buffer in non-release builds (`recentFrames`, `recentCPUEvents`, `recentGPUEvents`) so very old frames outside the ring are evicted; games running under `-tags release` compile out all snapshot capture and MCP inspection with zero runtime overhead.
