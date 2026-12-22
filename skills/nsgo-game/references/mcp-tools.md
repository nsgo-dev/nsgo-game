# `game/mcp` Tool Reference

`github.com/nsgo-dev/nsgo-game/pkg/mcp` registers game-specific MCP tools on NSGo's reactive graph through `github.com/nsgo-dev/nsgo/automation`. When the game runs under `go tool nsgo dev -automation` (or `go tool nsgo test`), `go tool nsgo mcp` serves these tools alongside NSGo's built-in view tools. Under `-tags release` (applied automatically by `go tool game release`, and by `go tool nsgo build -release` / `-channel store` / `-channel steam` when `nsgo.yaml` declares `build.release_tags: [release]`), `mcp.Attach` and `mcp.New` compile to a lightweight no-op bridge that drops the tool implementations and web bridge while keeping `mcp.Attach` calls unchanged.

## Connecting an MCP client

```sh
# One-time client setup
claude mcp add nsgo -- go tool nsgo mcp

# Start the game with automation enabled
go tool nsgo dev -automation
```

## Wiring `mcp.Bridge` in Go

Call `mcp.Attach(cx, cfg)` (or `mcp.New(cfg)` + `bridge.Attach(cx)`) on the engine goroutine. Every `mcp.Config` field is optional; tools remain registered until `cx` is disposed or `bridge.Detach()` is called. Use `*Func` getters when level restarts replace the active scene, world, loop, input actions, console, physics world, or asset manager.

```go
bridge, err := mcp.Attach(cx, mcp.Config{
	// Scene & entity inspection (#461)
	Scenes:      g.scenes,                                         // *scene.Manager
	Scene:       g.activeScene,                                    // or SceneFunc: func() *scene.Scene
	SceneName:   func(c *scene.Controller) string { return c.ID }, // optional display names
	NamedScenes: map[string]*scene.Scene{"title": g.title},
	WorldFunc:   func() *entities.World { return g.world },
	EntityName:  func(e entities.Entity) string { return g.names[e] },
	EntityTags:  func(e entities.Entity) []string { return g.tags[e] },
	EntityLayer: func(e entities.Entity) string { return g.layers[e] },

	// Fixed-step loop & seeding (#462)
	Loop:          g.loop, // or LoopFunc: func() *gameloop.Loop
	Random:        g.rng,  // *random.Stream
	RandomStreams: g.rngs, // *random.Streams
	SetSeed:       g.resetSeed,

	// Input at game coordinates (#463)
	Actions:      g.actions, // or ActionsFunc: func() *input.Actions
	Viewport:     &g.viewport,
	ViewSizeFunc: func() core.Size { return g.viewSize },
	OnPointer:    g.handlePointer,

	// Prefabs for live spawning (#464)
	Prefabs: map[string]mcp.PrefabSpawner{"slime": g.spawnSlime},

	// Screenshots & diagnostic overlays (#465, #1744)
	Physics:              g.physics,      // or PhysicsFunc
	RigidPhysics:         g.rigidPhysics, // or RigidPhysicsFunc
	DrawFrame:            g.drawFrame,
	CaptureFrame:         g.captureFrame,
	ScreenshotDir:        g.screenshotDir,
	ProjectDir:           g.projectDir, // optional confined root for compare_to PNGs
	ScreenshotBackground: core.RGB(0x0f172a),

	// State values & bounded slog capture (#1744)
	StateValues: func() map[string]any { return map[string]any{"score": g.score} },
	Log:         &mcp.LogConfig{}, // installs tee slog.Handler on slog.Default() while attached

	// Debug tunables & console (#466)
	Console: g.console, // or ConsoleFunc: func() *gamedebug.Console

	// Input recording & replay (#467)
	Replay: g.replayCtrl, // *mcp.ReplayController (implements replay.ActionSource)

	// Performance & sound telemetry (#468, #1433, #1731)
	Overlay:         g.overlay,  // *gamedebug.Overlay
	Profiler:        g.profiler, // *gamedebug.Profiler
	GC:              g.gcMon,    // *gamedebug.GCMonitor
	Memory:          g.memTrack, // *gamedebug.MemoryTracker
	Monitors:        g.monitors,     // *gamedebug.Monitors (or Overlay.Monitors())
	Sound:           g.mixer,        // *sound.Mixer (or SoundFunc / Overlay.Sound())
	DrawCounter:     &g.drawCounter, // *gamedebug.DrawCounter (or Overlay.DrawCounter())
	DrawStatsFunc:   g.drawStats,
	RenderStatsFunc: g.render3DStats,

	// Assets & hot reload (#469)
	Assets:      g.assets,    // or AssetsFunc: func() *assets.Manager
	Resources:   g.resources, // *resource.Library
	Shaders:     g.shaders,   // *hotreload.ShaderReloader
	Materials:   g.materials, // *hotreload.MaterialReloader
	ReloadAsset: g.reloadAsset,
})
```

Additional registration helpers on `*mcp.Bridge`:

- `mcp.RegisterComponent[T](bridge, name)` / `mcp.RegisterComponentFunc(bridge, name, read)` — expose transient/non-codec components for inspection (built-in `"transform2d"`, `"world_transform2d"`, and `"object_ref"` plus `entities.RegisterCodec` components are readable automatically; `NaN`/`±Inf`/funcs/chans/cycles are safely sanitized).
- `bridge.RegisterPrefab(name, spawner)`, `bridge.RegisterEntityPrefab(p)`, `bridge.RegisterScenePrefab(name, doc)` — register prefabs for `game_entity_spawn`.
- `bridge.RegisterAsset(mcp.CustomAsset{...})`, `bridge.RegisterAtlas(key, group, jsonPath, atlas, readFile)` — expose standalone assets for `game_assets_list` and `game_asset_reload`.

All MCP tools strictly refuse unknown JSON argument fields.

## Tool catalog

### 1. Scene, layer, entity and component inspection

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_scenes_list` | `{}` | Active scene stack (bottom to top), `current`, `stack_depth`, `transitioning`/`progress`, layer counts, camera state and inactive `NamedScenes` |
| `game_layers_list` | `scene` (opt), `include_hidden` (opt, default `true`) | Scene layers in draw order (`index`, `draw_index`, `name`, `space`, `visible`, `order`, `parallax_x`/`parallax_y`, offsets, repeat, `depth_sort`, item/batch/sprite/tilemap/drawable counts) |
| `game_entities_list` | `component`, `layer`, `name` (substring), `tag`, `parent` (ref or `"root"`), `include_components` (default `false`), `offset`, `limit` | Live entities in ascending slot order with `total`, `returned`, stable generational `ref` (`"entity:<index>:<generation>"`), metadata, `parent`, `child_count`, `components` names and optional `values` |
| `game_entity_inspect` | `ref` (req) | One live entity's `ref`, `index`, `generation`, `name`, `layer`, `tags`, `parent`, `children` refs and all readable `components` values |
| `game_component_get` | `ref` (req), `component` (req) | Serialized `value` of one component on a live entity |
| `game_state_dump` | `{}` | Deterministic state dump (`version`, `rate`, `steps`, `game_time_seconds`, `scene`, `entities`, `values` from `Config.StateValues`, and canonical `statedump` `yaml`) |
| `game_state_capture` | `name` (req), `values` (opt key list), `include_yaml` (opt bool, default `false`) | Runs `statedump.Capture` and stores canonical YAML in memory under `name` (bounded count/bytes with FIFO eviction); returns capture summary |
| `game_state_diff` | `from` (req), `to` (opt; defaults to live state), `paths` (opt dot-path prefixes) | Returns `statedump.Diff` unified YAML diff, `equal`, `steps_delta`, `scene_changed`, `changed_entities`/`added_entities`/`removed_entities`/`modified_entities`, per-entity `entity_changes`, and `value_changes` |

Stable entity references use `"entity:<index>:<generation>"` (`mcp.FormatEntityRef` / `mcp.ParseEntityRef`). Stale references to destroyed or recycled slots return a `"not alive"` error.

### 2. Fixed-step loop control and seeding

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_loop_status` | `{}` | `paused`, effective `time_scale`, `step_seconds`, `step_hz`, `steps`, `game_time_seconds`, `seed_configured` |
| `game_loop_pause` | `{}` | Pauses `Loop` without catch-up backlog; returns updated loop status |
| `game_loop_resume` | `{}` | Resumes `Loop`; returns updated loop status |
| `game_loop_step` | `count` (opt, default `1`, `1..3600`) | Synchronously runs `count` fixed updates (`Loop.StepNow`) and one `Draw`; returns `steps_advanced`, `total_steps`, `game_time_seconds`, `delta_seconds`, `paused` (60 steps at 60 Hz advances exactly `1.0` s) |
| `game_loop_time_scale` | `time_scale` (req, finite `>= 0`; `0` resets to `1x`) | Updates `Loop.TimeScale`; returns updated loop status |
| `game_loop_seed` | `seed` (req, uint64) | Re-seeds `Random`, `RandomStreams` and/or `SetSeed`; returns `{seed}` |

### 3. Input injection at game coordinates

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_input_action` | `name` (req), `mode` (`"press"` \| `"release"` \| `"tap"` \| `"axis"`, default `"tap"` without `value` or `"axis"` with `value`), `value` (opt, `-1..1`; req when `mode` is `"axis"`) | Injects action hold/release/single-step tap or analog axis value into `input.Actions`; returns current step state (`pressed`, `just_pressed`, `just_released`, `axis`) |
| `game_input_axis` | `name` (opt), `value` (`-1..1`), `axes` (map of name -> `-1..1`), `clear` (opt bool) | Sets or clears 1D/2D analog axes in `input.Actions`; returns `{axes, cleared}` |
| `game_input_pointer` | `x` (req), `y` (req), `action` (`"press"` \| `"release"` \| `"move"` \| `"click"`, default `"click"`), `space` (`"game"` \| `"world"`, default `"game"`), `button` (`"left"` \| `"right"` \| `"middle"`, default `"left"`) | Maps coordinates through `screen.Viewport` and active camera, dispatches to `input.Actions`, `scene.Scene.HitTest`/`DispatchPress`, and `Config.OnPointer`; returns mapped coordinates and topmost hit details |
| `game_input_actions_list` | `{}` | `configured`, all registered `actions` (with step states and binding counts) and `axes` |

### 4. Live entity spawning, destruction and component editing

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_prefabs_list` | `{}` | Registered prefabs (`name`, `kind`: `"custom"`, `"entity_prefab"`, `"scene"`) |
| `game_entity_spawn` | `prefab` (opt), `overrides` (opt object), `parent` (opt ref), `x` (opt), `y` (opt), `components` (opt map) | Spawns a registered prefab or empty entity, returns `ref`, metadata, hierarchy links and initial `components` |
| `game_entity_destroy` | `ref` (req), `policy` (opt: `"cascade"` \| `"orphan"` \| `"keep_world"` \| `"reparent"`) | Destroys the entity and reports `destroyed` count |
| `game_component_set` | `ref` (req), `component` (req), `value` (req), `replace` (opt bool, default `false` patches existing fields) | Updates a live component so the next step observes the new value; returns `{ref, component, value}` |
| `game_component_remove` | `ref` (req), `component` (req) | Removes one component from a live entity; returns `{ref, component, removed}` |

### 5. Screenshots and diagnostic overlays

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_screenshot` | `scene` (opt), `width`/`height` (opt pair, `1..8192`), `format` (`"png"`), `path` (opt relative path inside `ScreenshotDir`), `baseline` (opt name), `compare_to` (opt baseline name or relative `.png`), `tolerance` (`0..255`), `max_mismatched_pixels`, `max_mismatched_percent`, `diff_path`, `include_diff_image`, top-level booleans or `overlays` object (`bounds`, `collision_shapes` / `physics`, `grid`, `grid_step`, `camera`, `labels`) | Captures the game view as PNG (`png_base64` or written `path`), with `width`, `height`, `bytes`, `overlays_drawn`, optional saved `baseline`, and optional `comparison` (`changed_pixels`, `exact_changed_pixels`, `changed_percent`, `gametest_match`, `within_tolerance`, `changed_bounds`, `changed_regions`, and optional diff PNG) |
| `game_movie_start` | `dir` (opt relative path under `Config.MovieDir` or `Config.ScreenshotDir`, default `"movie"`), `fps` (opt, must divide the loop step rate; defaults to it), `frames` (opt, `0` records until `game_movie_stop`), `seed` (opt uint64 recorded in `movie.yaml`), `replay` (opt replay path recorded in `movie.yaml`) | Starts deterministic fixed-rate recording via `gamedebug.StartMovie`: pauses real-time loop progression so slow frames are never dropped, writes `frame-000001.png`… and `audio.wav` when `Config.MovieAudio` is set |
| `game_movie_stop` | `{}` | Stops the active recording, writes `movie.yaml` (and optional `audio.wav`), restores the loop pause state and returns the manifest summary |

### 6. Debug tunables and console commands

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_tunables_list` | `prefix` (opt) | Sorted debug console tunables (`name`, `type`, `value`, `default`, `min`, `max`) |
| `game_tunable_get` | `name` (req) | One tunable's current value, type, default and bounds |
| `game_tunable_set` | `name` (req), `value` (req), `clamp` (opt bool, default `false`) | Validates type/bounds (or clamps), updates tunable and returns `old_value`, `value`, `clamped` |
| `game_console_commands_list` | `include_builtin` (opt, default `true`) | Built-in (`clear`, `get`, `help`, `list`, `set`) and custom debug console commands |
| `game_console_exec` | `command` (req) | Executes a console command line; returns `ok`, `output`, `lines`, `error` |
| `game_vars_list` | `prefix` (opt), `include_self` (opt bool, default `true`) | Declared `flow.Vars` entries (`name`, `kind`, `value`, `default`, `min`, `max`, `doc`) and active per-object `self` variables |
| `game_var_get` | `name` (req) | One declared `flow.Vars` entry's current value, kind, default, bounds, and doc |
| `game_var_set` | `name` (req), `value` (req), `clamp` (opt bool, default `false`) | Validates kind/bounds (or clamps), updates the `flow.Vars` variable, and returns `old_value`, `value`, `clamped` |

### 7. Input recording and deterministic replay

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_replay_status` | `{}` | Current recording/playback status, frame progress and `saved_recordings` |
| `game_replay_record_start` | `name` (opt), `seed` (opt), `actions` (opt), `axes` (opt), `metadata` (opt), `reset` (opt bool) | Begins recording per-step inputs via `ReplayController` |
| `game_replay_record_stop` | `name` (opt), `save_path` (opt relative path under `ReplayConfig.SaveDir`), `overwrite` (opt bool, default `false`; required to replace an existing recording or save file) | Stops recording, stores it and returns deterministic YAML (`yaml`), frame/event summary and `saved_path` |
| `game_replay_play` | `name` OR `yaml` (one required), `run_to_end` (opt bool), `steps` (opt int, exclusive with `run_to_end`), `reset` (opt bool, default `true` when `ResetFunc` or a seed target is configured) | Replays a stored or inline YAML recording, optionally advancing frames synchronously |
| `game_replay_stop` | `{}` | Stops active replay playback |
| `game_replay_list` | `{}` | Lists stored recordings with `frames`, `seed`, `step_rate`, `events`, `actions`, `axes`, `metadata` |

### 8. Performance telemetry

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_perf_readout` | `include_history` (opt), `history_limit` (opt), `include_zones` (opt), `zones_limit` (opt) | `fps`, `frame_ms`/`update_ms`/`draw_ms`/`gpu_ms`, percentiles (`p50`/`p95`/`p99`), `draw_calls`/`sprites`/`batches`/`triangles`/`draw_breaks`, `allocs_per_frame`, heap/GC stats, `render3d` (including `gpu_ms` and per-pass `passes`), `asset_memory`, latest `monitors`, `sources` (including `gpu_timing`), optional `history` (with `gpu_ms`) and `zones` |
| `game_perf_zones` | `limit` (opt) | Named `gamedebug.Profiler` zones sorted by recent cost (`last_ms`, `avg_ms`, `max_ms`, `calls`) |
| `game_perf_frame_spans` | `mode` (opt `"latest"` \| `"spike"`), `frame` (opt, from `available_frames`) | One profiled frame's nested CPU spans (`depth`, `start_ns`, `duration_ns`, `self_ns`) and GPU pass spans (`draw_calls`) on one time axis, plus `frame` (`0` once no longer retained), `total_duration_ns`, `available_frames`; works without `StartRecording` for the last 120 frames |
| `game_perf_memory_assets` | `group`, `kind`, `domain` (`"ram"` \| `"vram"`), `query`, `sort` (`"bytes"` \| `"name"` \| `"group"` \| `"kind"`), `desc` (bool), `limit` (all opt) | Per-asset `gamedebug.MemoryTracker` breakdown (`group`, `name`, `kind`, `domain`, `bytes`, `share_pct`), `total_bytes`, `ram_bytes`, `vram_bytes`, `matched_*`, `total_budget`, `over_budget` |
| `game_perf_monitor` | `name` (req), `limit` (opt) | Chronological sample history and summary (`name`, `unit`, `latest`, `min`, `max`, `avg`, `total_samples`, `samples`) for one named `gamedebug.Monitors` series |
| `game_perf_reset` | `{}` | Resets overlay frame stats, draw stats, profiler zones, GC monitor history, and named monitor samples |
| `game_profile_cpu` | `seconds` (opt, default `5`, max `60`), `top` (opt, `0..200`, default `25`), `path` (opt rel `.pprof`/`.prof`/`.pb.gz` under `ProfileDir`) | Samples CPU asynchronously without blocking the loop, writes raw pprof under `Config.ProfileDir` via `os.Root`, returns top functions with `file:line`, flat/cum time & `%` (refuses concurrent profile, path escapes, release builds; reports unavailable on WebAssembly) |
| `game_profile_heap` | `top` (opt, `0..200`, default `25`), `path` (opt rel `.pprof`/`.prof`/`.pb.gz` under `ProfileDir`) | Runs `runtime.GC()`, writes raw heap pprof under `Config.ProfileDir` via `os.Root`, returns top functions with `file:line`, flat/cum bytes & `inuse_bytes`/`alloc_bytes` shares |
| `game_sound_readout` | `{}` | Live audio voice telemetry (`active_voices`, `fading_voices`, `max_voices`, per-concurrency-group `groups` counts/counters, and per-bus `buses` active counts and `duck_gain`) |
| `game_ai_snapshot` | `agent` (opt) | Live `agents` from `Config.AIsFunc`, `Config.AIFunc` or the overlay (`Options.AIs`, `SetAIs`, `Options.AI`, `SetAI`) (`active_path`, behavior tree `tree`, state machine `machine`, `blackboard`) |
| `game_net_snapshot` | `recent_limit` (opt) | Live peers (`state`, `rtt_ms`, `jitter_ms`, `loss_pct`, TX/RX bytes/s), `channels`, `inbox`, `replication`, `recent` messages from `Config.NetFunc` or the overlay |

### 9. Assets and live hot reload

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_assets_list` | `group` (opt), `state` (`"loaded"` \| `"loading"` \| `"unloaded"` \| `"failed"`), `kind` (opt) | Asset groups, states, asset entries (`key`, `kind`, `uri`, `loaded`, `bytes`, `frames`) and `total_bytes` |
| `game_asset_reload` | `key` (asset name/URI/path, req unless `all: true`), `group` (opt), `all` (opt bool) | Reloads one asset (or all loaded assets) in place; surfaces parse/compile errors cleanly |
| `game_assets_reload_group` | `group` (req) | Reloads every loaded asset in a group and reports per-asset results and errors |

### 10. Logs and recovered panics

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_log_read` | `since` (opt cursor), `level` (opt min level), `contains` (opt substring), `limit` (opt `1..1000`, default `100`) | Bounded ring-buffer `slog` entries (`seq`, `time`, `level`, `message`, `attrs`, `source`), `next_cursor`, `dropped`, `missed`, `has_more`/`truncated`, and `last_panic` recorded by `pkg/tooling/gamedebug` |

### 11. Gameplay visual log

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_vlog_read` | `entity` (opt stable id), `category` (opt), `from` (opt inclusive step, default `0`), `to` (opt inclusive step, `0` = no bound) | `configured`, the filters echoed, and the bounded `gamedebug` visual-log `entries` and debug `shapes` in the step range; `configured: false` when no `Config.VLog` or `Config.VLogFunc` log is set |
| `visual_log_query` (editor MCP) | `file` (opt rel `.jsonl`), `entity`, `search`, `category`, `level` (`info`/`warn`/`error`), `from_step`, `to_step` | Queries the editor Visual Log panel (optionally loading a `.vlog.jsonl` file first), returning step bounds, entities, categories, entries, and shapes |
| `visual_log_scrub` (editor MCP) | `step` (req), `entity`, `category`, `level`, `open` (opt, default `true`), `includeImage` (opt) | Scrubs the editor Visual Log panel to `step` so recorded shapes redraw over the paused viewport, returning matching entries, shapes, and optional viewport PNG |

### 12. 3D scene and game UI inspection (`pkg/mcp/mcp3d`, `pkg/mcp/mcpui`)

Attach these optional subpackages onto an existing `*mcp.Bridge` via `mcp3d.Attach(bridge, mcp3d.Config{...})` and `mcpui.Attach(bridge, mcpui.Config{...})` (zero-cost no-ops when `bridge == nil` or under `-tags release`). Keeping them separate keeps `pkg/mcp` free of `render3d` and `scenemodel`.

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game3d_nodes_list` | `tag`, `name`, `parent`, `visible_only`, `offset`, `limit` (all opt) | Deterministic `nodes` of the `scene3d` scene graph (`id`, `path`, `name`, `kind`, `parent`, `children`, `tags`, `visible`, `enabled`, `local`/`world` transforms, `boundsMin`/`boundsMax`, `sockets`, `model`, `material`, `meshCount`, `triangleCount`, `materialInfo`), plus `total` and `returned` |
| `game3d_node_inspect` | `path` (req) | Full inspection of one 3D scene node at `path` (transforms, bounds, sockets, model, material summary, tags, children) |
| `game3d_camera` | `{}` | Active 3D camera `position`, `forward`, `up`, `right`, `rotation`, `projection`, `fov`, `orthoHeight`, `aspect`, `near`, `far`, and 6 `frustum` planes |
| `game3d_raycast` | Screen (`x`, `y`, opt `width`, `height`) OR world (`origin`, `direction`), plus opt `max_distance`, `source` (`"all"` \| `"scene3d"` \| `"physics3d"`), `layer_mask`, `all` | Nearest `hit` (omitted on miss), distance-sorted `hits` across `scene3d` picking and `physics3d`, and the world `ray` |
| `game3d_bodies_list` | `tag`, `kind` (`"dynamic"` \| `"static"` \| `"kinematic"` \| `"trigger"`), `sleeping`, `offset`, `limit` (all opt) | `physics3d` bodies (`id`, `tag`, `kind`, `position`, `rotation`, `velocity`, `angularVelocity`, `mass`, `sleeping`, `shape`, active `contacts`), plus `total`, `returned`, `active_contacts` |
| `game3d_screenshot` | `width`/`height` (opt pair), `path` (opt rel `.png` under `ScreenshotDir`), `bounds`, `colliders`/`physics`, `frusta`/`cameras`, `grid`, `axes`, `wireframe` (top-level or under `overlays`) | Captures `CaptureFrame` or renders software wireframe via `render3d.DebugDraw`, compositing requested wireframe overlays; returns PNG (`png_base64` or confined `path`) and `overlays_drawn` |
| `game_ui_tree` | `include_hidden` (opt bool, default `true`) | `gameui` widget tree snapshot (`path`, `id`, `parent`, `kind`, `label`, virtual rect `x`/`y`/`width`/`height`, mapped `gameRect`, `visible`, `enabled`, `focused`, `value`, `checked`, `min`/`max`, `selected`, `items`) |
| `game_ui_activate` | `target` (req: path, ID, or unique label), `action` (`{kind, value}`) or top-level `kind`/`value` (`"press"`/`"click"`, `"toggle"`, `"set"`/`"set_value"`/`"slider"`, `"select"`, `"focus"`) | Runs the widget's own handler (`OnClick`, `OnChange`, `Slider.SetValue`, `List.Select`, `Dropdown.Select`, `Root.SetFocus`) and returns updated widget state; refuses disabled, hidden, missing, or ambiguous targets |

### 13. Viewport entity picking and detached debug camera

Compiled out under `-tags release`. Configure `Config.CameraFunc` / `Config.Camera`, `Config.Camera3DFunc` / `Config.Camera3D`, `Config.Scene3DFunc` / `Config.Scene3D`, and optional entity resolvers (`SpriteEntity`, `DrawableEntity`, `BodyEntity`, `TriggerEntity`, `RigidBodyEntity`, `Node3DEntity`). Draw with `bridge.Camera()`, `bridge.Camera3D()`, or `bridge.WithDrawCamera(fn)` while simulation steps continue using the game's own camera untouched.

| Tool | Arguments | Returns |
| --- | --- | --- |
| `game_entity_at` | `x` (req), `y` (req), `all` (opt bool, default `false`), `space` (opt: `"view"` \| `"game"` \| `"world"`, default `"view"`) | Maps window/viewport coordinates through `screen.Viewport` and effective 2D/3D cameras, hit-testing 2D scene layers (screen-space HUD and world-space), 2D physics bodies/triggers, and 3D scenes via `scene3d.Pick`, returning `in_viewport`, mapped coordinates, topmost `hit`, and ordered `hits` (`ref`, `object_ref`, `layer`, `distance`, `name`, `kind`, `space`) |
| `game_camera_override` | `enabled` (req bool), `x` (opt 2D), `y` (opt 2D), `zoom` (opt 2D > 0), `position` (opt 3D `{x, y, z}`), `yaw` (opt 3D radians), `pitch` (opt 3D radians), `fov` (opt 3D degrees in `0..180`) | Enables, updates, or disables a detached debug camera override without mutating game state, returning `enabled`, `mode` (`"2d"` \| `"3d"`), and the active or restored camera pose |

## Recipe: check your change

After editing gameplay code, scenes, or tunables, verify both intended and unintended side effects in five calls:

1. **Capture baseline:** call `game_loop_pause`, `game_state_capture` (`{"name": "before"}`), `game_screenshot` (`{"baseline": "before"}`), and note `next_cursor` from `game_log_read` (`{}`).
2. **Act:** inject input (`game_input_action`, `game_input_axis`, `game_input_pointer`) or mutate a tunable/component.
3. **Step:** advance an exact step count with `game_loop_step` (`{"count": 10}`).
4. **Capture after:** call `game_state_capture` (`{"name": "after"}`).
5. **Diff & inspect logs:**
   - Call `game_state_diff` (`{"from": "before", "to": "after"}`, or with `"paths": ["entities"]`) to verify only the expected entities and fields changed.
   - Call `game_screenshot` (`{"compare_to": "before", "diff_path": "diff.png"}`) to check `changed_pixels`, `changed_regions`, `gametest_match`, and `within_tolerance`.
   - Call `game_log_read` (`{"since": <cursor>, "level": "warn"}`) to catch any new warnings, errors, or `last_panic`.

## Headless verification in `nsgotest`

Call registered MCP tools directly inside Go tests with `automation.Call`:

```go
var (
	raw json.RawMessage
	err error
)
app.Post(func() {
	raw, err = automation.Call(cx, t.Context(), mcp.ToolLoopStep, json.RawMessage(`{"count":60}`))
})
app.Settle()
```

Every tool above is always registered once the Bridge is attached. A tool whose subsystem is not configured in `mcp.Config` returns an error naming what is missing, such as `mcp: no game loop configured` or `mcp: no debug console configured`, so wire the matching `Config` field before calling it.

## The editor's own server

The tools above reach a running game. The NSGo Game Editor has its own MCP server, `game/pkg/editor/editormcp`, for editing the project it has open: an agent reads and edits through the same commands as the inspector, scene tree and viewport, so each edit is reviewable by the person. Connect it with `go tool game mcp install` (or `claude mcp add game-editor -- go tool game mcp`) in the project directory, with the editor open on the project (`go tool game editor .`). The [complete editor tool reference](https://nsgo.games/docs/mcp/#editor-tools) catalogs the tool groups:

- Project, scene and file reads and edits (`scene_read`, `scene_edit`, `file_edit`), object and inspector operations, selection, viewport images, references and safe renames.
- Generated assets (`asset_generate`, `asset_candidates`, `asset_vary`, `asset_recommend`): request, inspect, vary, and recommend generated candidates across `images`, `sound`, `textures`, `models`, `animation`, and `tiles` with `brief.yaml` checks and PNG thumbnails, gated by the Art and audio privacy switch. Picking into the project remains strictly person-only.
- Reviewable agent turns (`turn_start`, `turn_end`, `turn_status`), change reviews and notes, unified history and checkpoints.
- Project checks, playtests and live or frozen Play control (`play_start`, `play_stop`, `play_step`, `play_input`, `play_state`, `play_frame`, `output_read`, `play_frozen_context`, `play_replay_step`), 3D frame debugging (`game_frame_capture`: pass/draw tree, pass target PNG thumbnails, draw-up-to-here `max_draws` scrubbing, and live GPU resources), Go code review, tile and tileset editing, data tables, animation state machines and cutscenes.
- Background tasks, plans, permissions, merges, releases and project context.
- Active editor plugin tools (`plugin.<plugin>.<name>` contributed by `Plugin.AgentTools`, `PluginCommand.Action`, and `Plugin.ContextActions`, synced on plugin enable/disable under `Settings › Tools` and `permissions.yaml`).

Resources `editor://scene`, `editor://selection`, `editor://agent/turn`, `editor://brief`, `editor://rules` and `editor://context` carry the change stream: subscribe for a notice on each change, whose `_meta` says whether the person or the agent made it.

The editor's server and the `go tool game mcp` proxy also serve this skill, in the version built into the project's `go tool game`, as `skill://nsgo-game/SKILL.md` and `skill://nsgo-game/references/<file>`; that copy wins over an installed one. A client without resource support reads one section with `skill_get` (`file`, such as `references/mcp-tools.md`, and `section`, a heading as written).
