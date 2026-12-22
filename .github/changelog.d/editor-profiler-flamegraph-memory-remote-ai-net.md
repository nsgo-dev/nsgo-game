### Added

- `tooling/gamedebug`: add thread-safe per-frame CPU/GPU span snapshots (`FrameSpans`, `SpikeFrameSpans`, `FrameSpanSummaries`), sorted per-asset memory breakdown (`MemoryTracker.Assets` with RAM/VRAM classification), and lock-safe deep-copied multi-agent AI and Network snapshots with zero-overhead `-tags release` parity (#4407).
- `mcp`: add `game_perf_frame_spans`, `game_perf_memory_assets`, `game_ai_snapshot`, and `game_net_snapshot` tools for live frame flamegraphs, per-asset memory inspection, and AI/Network telemetry (#4407).
- `editor`: add a clickable CPU/GPU frame flamegraph tab and sortable per-asset memory table to the Profiler panel, plus live AI and Network tabs in the Remote Inspector (#4407).
