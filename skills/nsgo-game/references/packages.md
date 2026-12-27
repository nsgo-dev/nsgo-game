# Package Catalog

Every non-internal package under `github.com/nsgo-dev` (shown relative to that prefix). **Stable** packages only break in minor releases after a deprecation period and never import experimental packages; **Experimental** packages may change in minor releases.

## Core, math and timing

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/gameloop` | Stable | Fixed-step `Loop` (`Rate`, `Update`, `Draw`, `Paused`, `TimeScale`, `Step`, `StepNow`, `Steps`, `ElapsedSeconds`) |
| `game/pkg/math2d` | Stable | Shared 2D `Vec2`, `Rect`, `Circle`, `Affine` types with lossless `core` conversions |
| `game/pkg/random` | Stable | Seeded deterministic `Stream` and named `Streams` with `SetSeed` |
| `game/pkg/random/randomtest` | Experimental | Test helpers that fail when independent runs of a simulation diverge (`AssertDeterministic`, `AssertDeterministicSteps`) |
| `game/pkg/mempool` | Experimental | Zero-alloc object pools: `Pool`, `Arena` with generational `Handle`s and `SlicePool` |
| `game/pkg/spatial` | Stable | 2D broad phase with `Hash` and `Quadtree`, and viewport culling with `Cull` and `CullBatch` |
| `game/pkg/spatial/index` | Experimental | Core-free float64 spatial indexes with deterministic `Hash` and `Quadtree` queries |
| `game/pkg/screen` | Stable | Virtual resolution `Viewport` scaling, pixel snapping, safe areas, video settings |
| `game/pkg/flow` | Stable | Game-clock `Timers`, `Machine[S]`, `HSM[S]`, `Seq`/`Parallel`/`Race`, typed event `Bus`, `Vars` (`vars.yaml`), and `MapEventDoc`/`Commands` resumable interpreter |
| `game/pkg/dialogue` | Stable | Yarn Spinner `ParseYarn`, `Runner` with `Start`/`Continue`/`Choose`, variables, `<<commands>>` as `Event`s and saved `State` |
| `game/pkg/tween` | Stable | Fixed-step `Tween`, `Timeline`, easing functions, multi-segment `BezierPath` curves, `PathFollower` and camera choreography |
| `game/pkg/animclip` | Experimental | Property-keyed animation clips played on scene objects through `tween.Timeline` |
| `game/pkg/loaderr` | Stable | Structured load errors with file, line, field and actionable fix hints |
| `game/pkg/lfs` | Experimental | Strict Git LFS pointer parsing and the unfetched-content error loaders and the index report |

## 2D rendering, scenes, ECS and assets

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/sprite` | Stable | Atlases (TexturePacker/Aseprite), frames, animations, sprites, effects and `Batch` drawing |
| `game/pkg/tilemap` | Stable | 2D `Camera`, `CameraRig` (drag margins, look-ahead, smoothing, smoothed limits, trauma shake), culled tilemaps, Tiled `.tmj` and LDtk loaders, per-tile collision shapes, animated tiles, raycasts |
| `game/pkg/scene` | Stable | World/screen layers, parallax, layer tint/opacity/scale/rotation/autoscroll, whole-scene tint, visibility layer cull masks, hit testing, `DispatchPress`, scene stacks and transitions |
| `game/pkg/sceneformat` | Experimental | Plain-text YAML `.scene.yaml` documents (including modulate, visibility, layer tint/transform/autoscroll, visibility layers, object `groups`, `BuiltScene.InGroup`/`BuiltObject.Find`), validation, prefab resolution and `SpawnEntities` |
| `game/pkg/motion` | Experimental | Deterministic, rate-independent 2D motion helpers (`Bullet`, `Sine`, `Rotate`, `Orbit`, `MoveTo`, `Wrap`, `Bound`, `DestroyOutside`, `Fade`, `Flash`) |
| `game/pkg/entities` | Experimental | Generational ECS `World`, typed component stores, indexed `Groups` (`InGroup`/`FirstInGroup`), wide/optional/exclusion queries, typed world resources, `Transform2D`/`Hierarchy2D` navigation, `Prefab`, codecs |
| `game/pkg/expr` | Stable | Deterministic expression language with typed game functions, parse-time type checking and node and depth cost limits |
| `game/pkg/assets` | Experimental | Async per-scene asset groups, `Manager`, reactive loading progress, `LoadingScreen`, subpackage hooks (no `net/http` dependency) |
| `game/pkg/assets/remote` | Experimental | Remote loose assets (`remote.yaml`, quota-bounded `DirCache`/`MemoryCache`, `With`) and signed DLC packs (`DLCManager`, `Catalog`, HTTP Range resume) |
| `game/pkg/assets/remotefile` | Experimental | The download, verification and cache half of `pkg/assets/remote` (`NewLoader`, `Manifest`, `DirCache`/`MemoryCache`) for programs that show the files without an `assets.Manager` and must not link it |
| `game/pkg/resource` | Experimental | Shared YAML resources (materials, curves, gradients, clips, UI themes, physics materials) and `Library` |
| `game/pkg/resource/interp` | Experimental | Standard-library-only named easings (`Interp`, `Interps`, `Eval`) that `resource.Interp` aliases, for runtime packages such as `camera` |
| `game/pkg/proctex` | Experimental | Checker, gradient and tileable noise base color textures from a material file's `procedural` spec, byte-identical on every platform |
| `game/pkg/text` | Experimental | AngelCode BMFont bitmap fonts, 2D/3D MSDF/SDF fonts, `DrawPlatform`, rich text, Unicode UAX #14 line breaking (CJK kinsoku, SEA syllables), `Overrun`/ellipsis and `MaxLines` |
| `game/pkg/particles` | Experimental | Seeded deterministic 2D `Emitter` and 3D `Emitter3D` + `GPUParticles3D` / `GPUMeshParticles3D` / `GPUParticleTrails3D` with shapes (points, mesh surface), velocity curves, 3D collision, attractors, curl turbulence, flipbooks, trails, sub-emitters, and versioned YAML definitions |
| `game/pkg/pixelfx` | Experimental | Go port of pixelfx: painter, frames and light, simulation, rig and acts, effect registry, sprite sheet export, `View` |
| `game/pkg/pixelfx/arcane` | Experimental | pixelfx arcane effects (arcane beam, arcane missiles, arcane orb, blink in/out, magic circle cast, mana burst, portal, rune circle, spell charge, star fall, time stop) |
| `game/pkg/pixelfx/critters` | Experimental | pixelfx critters loops (bat, bird, butterfly, eyeball, fish school, flying skull, frog, ghost, jellyfish, slime, snake, wisp) |
| `game/pkg/pixelfx/explosions` | Experimental | pixelfx explosions (barrel, big, cartoon POW, dirt, firework burst, firework rocket, grenade, implosion, nuke, plasma, small, smoke bomb) |
| `game/pkg/pixelfx/fire` | Experimental | pixelfx fire effects (brazier, campfire, candle, fire breath, fire ring, fire tornado, fireball, flame pillar, flamethrower, meteor, spirit flame, torch) |
| `game/pkg/pixelfx/holy` | Experimental | pixelfx holy effects (blessing, divine shield, feather burst, halo, heal, healing ring, holy pillar, resurrection, smite, sunburst) |
| `game/pkg/pixelfx/ice` | Experimental | pixelfx ice effects (blizzard vortex, freeze, frost breath, frost nova, ice crystal, ice lance, ice shatter, ice spikes, icicle fall, snowflake burst) |
| `game/pkg/pixelfx/impacts` | Experimental | pixelfx impacts (blunt hit, bullet impact, critical hit, ground slam, heavy landing, hit flash, hit spark, impact frame, parry, ricochet, shield block) |
| `game/pkg/pixelfx/lightning` | Experimental | pixelfx lightning effects (ball lightning, chain lightning, charge up, electrified, lightning strike, plasma ball, spark arc, storm cloud, tesla coil, thunderclap, zap hit) |
| `game/pkg/pixelfx/melee` | Experimental | pixelfx melee attacks acted out by the rig (claw swipe, dagger flurry, double slash, hammer smash, heavy cleave, scythe reap, spear sweep, spin slash, sword slash, thrust, uppercut, whip crack) |
| `game/pkg/pixelfx/moves` | Experimental | pixelfx character moves acted out by the rig (arrow shot, earth stomp, ground pound, pistol shots, rocket launcher) |
| `game/pkg/pixelfx/nature` | Experimental | pixelfx nature effects (acid splash, boulder, earth spike, healing bloom, leaf storm, poison cloud, quake, root snare, spore burst, thorns, tornado, toxic puddle, vine whip) |
| `game/pkg/pixelfx/pickups` | Experimental | pixelfx pickups and loot effects (coin, chest, health, mana, keys, orbs, buffs, drops) |
| `game/pkg/pixelfx/projectiles` | Experimental | pixelfx projectile and muzzle-flash effects (arrow, laser, rocket, missile, tracer, cannonball, disc, flare, plasma, muzzles) |
| `game/pkg/pixelfx/scifi` | Experimental | pixelfx sci-fi effects (EMP blast, energy core, force field, glitch, hologram, jetpack, laser grid, scanner, teleporter pad, tractor beam, warp in/out) |
| `game/pkg/pixelfx/shadow` | Experimental | pixelfx shadow effects (black hole, curse, dark explosion, eclipse, grasping hands, hex sigil, life steal, necro skulls, shadow flames, shadow tendrils, soul drain, void orb) |
| `game/pkg/pixelfx/spawn` | Experimental | pixelfx spawn and death effects (coin drop, disintegrate, dissolve burn, egg hatch, poof, respawn beam, shatter death, soul rise, spawn portal, summon rise) |
| `game/pkg/pixelfx/status` | Experimental | pixelfx status effects (bleeding, burning, charmed, confused, cursed, frozen, haste, petrified, poisoned, rage, sleep, slowed, stunned) |
| `game/pkg/pixelfx/transitions` | Experimental | pixelfx 320 x 180 screen transitions (blinds, burn away, CRT off, diamond wipe, glitch wipe, iris, pixel dissolve, shatter wipe, slash wipe, star iris) |
| `game/pkg/pixelfx/ui` | Experimental | pixelfx UI effects (achievement, coin collect, combo counter, confetti, countdown, crit/damage numbers, exclamation, health bar hit, heart lost, level up, quest complete) |
| `game/pkg/pixelfx/water` | Experimental | pixelfx water effects (bubbles, drip, fountain, geyser, rain splash, ripples, splash, water jet, water orb, waterfall, wave crash, whirlpool) |
| `game/pkg/pixelfx/weather` | Experimental | pixelfx weather loops (aurora, blizzard, cherry blossoms, clouds, falling leaves, fireflies, fog, god rays, rain, shooting stars, snow, storm) |
| `game/pkg/lights2d` | Experimental | 2D darkness overlay (default) or opt-in multiplied light buffer, point/spot/textured/directional lights, add/subtract/mix blends, per-layer light and shadow masks, soft colored visibility shadows, and GPU Kage / CPU normal-mapped sprites |
| `game/pkg/tilemap/tileshape` | Experimental | Tilemap collision geometry: a physics `TileGrid` view, slopes from Tiled per-tile shapes, merged outlines, static boxes and `lights2d` occluders |
| `game/pkg/postfx` | Experimental | Chained Kage shader post-processing passes over the game frame |
| `game/pkg/skeletal` | Experimental | 2D bone rigs, IK, skins and YAML rig definitions |
| `game/pkg/cutscene` | Experimental | Skippable video and 2D/3D YAML timeline cutscenes (2D & 3D camera shots/moves/orbit/dolly/useCamera with `blendOut`, actor moves & `anim3d` skeletal states, dialogue, sound and music tracks) |
| `game/pkg/camera` | Experimental | 2D & 3D virtual cameras (`Director`, priorities/`Solo`, interrupted blends with curves & per-pair overrides, `Dolly`/`Group`/`LookAt`/`Orbit`/`FPS`/`ThirdPerson`/`Rig2D`, `Confiner2D`/`Confiner3D`, additive `Impulse` scaled by reduced-motion a11y), plus `sceneformat` `vcam` and `vcam_trigger` scene components |
| `game/pkg/placeholder` | Experimental | CC0 prototyping pack (sprites, tiles, pixel font, sounds, glTF models) with import sidecars |

## Input, 2D physics, audio and UI

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/input` | Stable | Named `Actions` and axes across keyboard, mouse, touch, pointer-lock and gamepads; `core.Storage` bindings |
| `game/pkg/physics` | Stable | `Box`/`Circle` overlaps, `MoveAndSlide` tile resolution, `World`, `CharacterBody`, `RigidWorld` |
| `game/pkg/sound` | Stable | `Mixer`, sound effects, music playback, parameter-driven blend containers of looping layers, bus routing, live 2D/3D pan, Doppler, distance low-pass, sound zones and pause-with-game |
| `game/pkg/sound/acoustics3d` | Experimental | `physics3d` raycast adapter (`NewPhysics3DOccluder`) implementing `sound.AcousticOccluder` for 3D wall occlusion, obstruction, doorway portals, and ray-driven early reflections |
| `game/pkg/gameui` | Experimental | In-canvas box/grid/flow/aspect-ratio/scroll/tabs containers, virtualized `ScrollList`, measured multi-line `Label`/`Button` (`Wrap`, `Overrun`, `MaxLines`), virtual-resolution scaling, spatial focus nav, custom widgets and containers, YAML `*.screen.yaml` screens, world-anchored views |
| `game/pkg/gameui/gamewidget` | Experimental | Every `gameui` type and function except the desktop integrations (`GuardQuit`, `QuitConfirmation`, `TitleBarDragRegion`), without importing NSGo `desktop` or `ui`; `gameui` re-exports it |
| `game/pkg/a11y` | Experimental | Live captions, color-blind palettes, CVD simulation, assist options, accessible menus |
| `game/pkg/a11y/flash` | Experimental | Photosensitivity analyzer outside test code: WCAG 2.2 general and red flashes, BT.1702 regular stripe patterns, TV or desktop (10-degree field) area limit, every failing window; behind `gametest.Photosensitivity` and `game check flashes` |
| `game/pkg/l10n` | Experimental | JSON string tables with CLDR plurals, script `FontSet`, RTL ordering, localized asset catalogs |
| `game/pkg/quality` | Experimental | Low/medium/high quality presets from device class and measured frame times; re-exports `qualitylevel` |
| `game/pkg/quality/qualitylevel` | Experimental | NSGo-free `Level` tier enum (`Low`, `Medium`, `High`), `ParseLevel`, `SettingAuto` and `NormalizeSetting` for headless packages |
| `game/pkg/sessionstats` | Experimental | Release-safe session metrics (`Recorder`, `Summary`): frame-time percentiles, 2× jank, peak heap, runtime memory and GC pauses; opt-in playtest heatmap event log (`EventLog`, `ReadEvents`) as JSON Lines |

## 3D stage

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/math3d` | Stable | 3D vectors, matrices, quaternions, transforms, AABBs, rays and frustums |
| `game/pkg/scene3d` | Experimental | 3D node tree, sockets/attachments, dynamic BVH, Orbit/FPS/ThirdPerson cameras, picking, decals, `VisibleOnScreenNotifier3D` |
| `game/pkg/mesh3d` | Experimental | CPU triangle `Mesh` shared by 3D geometry tools: validation, vertex/index encoding, normals, tangents (MikkTSpace), Loop subdivision, procedural/parametric mesh generators (primitives, Platonic solids, torus knots, lathe, parametric surfaces, 2D shapes with holes, unbounded convex hull), and zero-alloc `MarchingCubes` / `MetaballField` / `ExtractLiquidSurface` isosurface extraction, without GPU or audio dependencies |
| `game/pkg/render3d` | Experimental | GPU mesh buffers, textures/samplers, culling, sorting, per-object shadow modes, light/shadow cull masks, visibility ranges with Bayer dither fade, `VisibilityTracker`, 0-alloc instancing, LODs, gizmos, trails, HDR tone mapping with `ColorAdjust`/`.cube` 2D strip LUTs, `AutoExposurePass`, `PostStack3D` (`SSAO`/`SSR`/`DoF`/`Bloom`), global fog, analytic and 3D density-texture `FogVolumePass`, `RenderStats`, GPU debug groups, `FrameCapture` and live `Resources()` |
| `game/pkg/fluid3d` | Experimental | Pure-Go deterministic parallel 3D fluids (`Domain`, `LiquidDomain` with `Workers`) for smoke/fire and FLIP liquids with `SurfaceSDF` extraction, without GPU dependencies |
| `game/pkg/fluid3d/gpufluid` | Experimental | Opt-in WGSL GPU compute 3D smoke/fire (`GPUDomain`) and FLIP liquid (`GPULiquidDomain`) solvers updating `gpu.Dim3D` textures directly via `CopyBufferToTexture` with automatic CPU fallback |
| `game/pkg/render3d/lightbake` | Experimental | Offline pure-Go 3D lightmap and light probe baker: UV2 chart unwrapping/packing, BVH multi-bounce path tracing, denoising, RGBM PNG / `.hdr` atlases, and `.lightmaps.yaml` sidecars |
| `game/pkg/scenemodel` | Experimental | Scene file objects drawn in 3D: built-in primitives (`mesh`) and glTF models (`model`, `modelNode`, `modelMesh`) with material overrides, `Build`/`BuildObject`/`BuildPrefab` into a `scene3d` tree with bounds, and a lit, textured `Renderer` supporting shadow modes, layer/light masks, visibility ranges, per-object visibility tracking, and runtime `Add`/`Remove` with shared GPU resource refcounting and optional `render3d.Uploader` streaming |
| `game/pkg/anim3d` | Experimental | 3D pose state machines, 1D/2D blend spaces, bone masks, clip events, IK, skeleton modifier stack (look-at, two-bone/chain CCD & FABRIK IK with joint limits, foot placement, Verlet spring bones and `VRMC_springBone` import), YAML graphs, root motion |
| `game/pkg/physics3d` | Experimental | NSGo-free 3D rigid bodies, shapes, raycasts, sweeps, deterministic graph-colored parallel XPBD soft bodies (`SoftWorld.Workers`) and character movement |
| `game/pkg/physics3d/gpuxpbd` | Experimental | Opt-in WGSL GPU compute XPBD cloth/softbody solver (`GPUSoftSim`) writing positions and smooth normals directly into a renderable GPU vertex buffer with zero per-frame CPU readbacks and automatic CPU fallback |
| `game/pkg/physics3d/physics3ddebug` | Experimental | NSGo `core.Drawing` wireframe/contact/ray/soft-body debug overlay and `Project` for `physics3d` (no-op under `-tags release`) |
| `game/pkg/physics3d/physics3dgltf` | Experimental | Static colliders, triangle meshes and one body's compound shape built from `gltf` collider nodes for `physics3d`, and the bodies, colliders and joints of `KHR_physics_rigid_bodies` |
| `game/pkg/world3d` | Experimental | NSGo-free heightmap terrain, 3D `GridMap`, foliage and floating-origin chunk streaming |
| `game/pkg/world3d/csg` | Experimental | Pure-Go BSP CSG booleans (`union`, `intersection`, `subtract`), parametric shapes, polygon Depth/Spin/Path extrusion, `TriMeshCollider` and `.glb` baking |
| `game/pkg/world3d/tilemapstream` | Experimental | Bridges `world3d.ChunkStreamer` onto sparse chunked `tilemap.TileLayer`s with background loading and persistence |
| `game/pkg/pathfind3d` | Experimental | Multi-level 3D navmeshes with areas, off-mesh links and reusable queries, `NavAgent` / `NavCrowd` (ORCA + boundary walls + surface separation), tiled meshes with dynamic obstacles streamed with `world3d` chunks |
| `game/pkg/pathfind3d/navbake3d` | Experimental | Navigation mesh baking from glTF, scenes, terrain, GridMaps and static colliders, one mesh per agent type, versioned YAML output, debug draw |
| `game/pkg/voxel` | Experimental | Chunked 3D voxel worlds, greedy meshing, cross-chunk AO, DDA raycasting, YAML saves |
| `game/pkg/gltf` | Experimental | glTF 2.0 (`.gltf`/`.glb`) loader for meshes, materials, skins, animations, `VRMC_materials_mtoon`, and `VRMC_springBone` 1.0 |
| `game/pkg/gltf/meshopt` | Experimental | Meshopt encoders behind `gltf.CompressGLB` (attribute, triangle and index codecs, four filters) for compressing buffer views directly |
| `game/pkg/vehicle3d` | Experimental | Raycast cars on `physics3d`, suspension, tire friction, checkpoints, laps and YAML lap ghosts |

## Gameplay and genre kits

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/ai` | Stable | Steering behaviors, ORCA avoidance, 2D `NavCrowd`, behavior trees, utility AI, GOAP, tactical queries and perception (sight, hearing, memory) |
| `game/pkg/ai/cover3d` | Experimental | `ai` cover points generated from the colliders of a `physics3d` world on the XZ plane |
| `game/pkg/ai/perception3d` | Experimental | `ai` perception for 3D agents on `math3d.Vec3`, with `physics3d` line of sight |
| `game/pkg/ai/smart3d` | Experimental | 3D smart-object slot registry on `math3d.Vec3` and `math3d.Quat` |
| `game/pkg/ai/tactical3d` | Experimental | 3D EQS `Query`, 3D `PointReservations`, and multi-floor `NavInfluenceMap` over `pathfind3d` |
| `game/pkg/pathfind` | Stable | Grid `AStar`, HPA*, JPS, graph and waypoint search, 2D `NavMesh` with `NavAgent`, tiled meshes and budgeted path queues |
| `game/pkg/pathfind/navbake` | Experimental | Bakes 2D navmeshes from obstacles or tilemaps with an agent radius, versioned YAML meshes, debug drawing |
| `game/pkg/platformer` | Experimental | Platformer `Controller` (coyote time, jump buffer, variable jump, wall slide/jump) from YAML |
| `game/pkg/battle` | Experimental | Deterministic turn-based and ATB gauge party-versus-troop battles with scoped skills/items, `expr` formulas, YAML rules/states, enemy AI, troop events (`flow.Commands`), rewards and snapshots |
| `game/pkg/bullets` | Experimental | Pooled shooter bullet patterns (rings, spirals, aimed bursts) from YAML |
| `game/pkg/cards/deck` | Experimental | Cards deck and pile helpers |
| `game/pkg/farming` | Experimental | Deterministic crop growth rules |
| `game/pkg/gametime` | Experimental | Deterministic game-time calendar clock, YAML schedules, timed events, day-night lighting, and flow variables |
| `game/pkg/gametime/daynight3d` | Experimental | Applies a `gametime.DayNightSample` to `render3d` directional lights, light rigs, fog, exposure and gradient sky colors (`ApplyDirectional`, `ApplyLightRig`, `ApplyMoon`, `ApplyFog`, `ApplyExposure`, `ApplySkyGradient`) |
| `game/pkg/hostbridge` | Experimental | Web host embedding bridge |
| `game/pkg/match3` | Experimental | Deterministic match-3 boards from YAML levels: 3/4/5/L/T shapes, extensible specials and combos, jelly/ice/chain/crate blockers, cascades, hints, reshuffles, snapshots, and headless solver/simulator |
| `game/pkg/mergegame` | Experimental | Merge chains, generators, orders and a savable merge board |
| `game/pkg/placement` | Experimental | Grid building: footprints with rotations, occupancy on square and hex cells, tag rules, undo and saved layouts |
| `game/pkg/placement/gridmapterrain` | Experimental | Placement terrain over a floor of a `world3d.GridMap`: tags from mesh tile names, pointer rays snapped to cells, mesh orientations for footprint rotations |
| `game/pkg/placement/tileterrain` | Experimental | Placement terrain over a tilemap: tags from tile flags and typed custom data, cells of orthogonal, isometric, staggered and hexagonal maps, pointers snapped to cells |
| `game/pkg/progression` | Experimental | Versioned YAML level-pack manifests (`Manifest`), named-metric star thresholds (`higher`/`lower`), pack/level unlock rules (`after`, `stars`, `owned`, `from`), stable-ID `Progress` with `save.Store` persistence and cloud merge, and `gameui.LevelSelect` |
| `game/pkg/spawn` | Experimental | Deterministic spawn director schedules |
| `game/pkg/cards` | Experimental | Board slot drag-and-drop, fanned hands, decks, piles, grids and YAML boards |
| `game/pkg/rooms` | Experimental | Room maps with per-room camera bounds and cut/slide/fade transitions |
| `game/pkg/worldmap` | Experimental | YAML room maps, saved discovery/markers, minimap and world map |
| `game/pkg/fog` | Experimental | Per-team shadowcast fog of war, explored vs visible cells, map overlay, JSON saves |
| `game/pkg/rts` | Experimental | Flow fields, `Crowd` separation, YAML formations, box selection and control groups |
| `game/pkg/procgen` | Experimental | Seeded BSP rooms, cellular-automata caves and wave function collapse from YAML rules, and YAML placement pipelines that sample, filter and spawn prefabs |
| `game/pkg/rhythm` | Experimental | YAML beat maps, audio-clock music timing and per-device A/V latency calibration |
| `game/pkg/undo` | Experimental | Reversible moves with unlimited undo/redo/`Seek` and YAML `Log` |
| `game/pkg/fighting` | Experimental | Per-step input buffer, numpad motion inputs, charges, chords and combos from YAML |
| `game/pkg/framedata` | Experimental | Fighting game per-frame hitboxes, hurtboxes, hitstun and cancel windows in YAML |
| `game/pkg/stats` | Experimental | Base stats with sourced add/mul/override modifiers, timed modifiers and YAML configs |
| `game/pkg/tags` | Experimental | Gameplay tags: versioned YAML `Registry` (`Parse`/`Encode`) with implied parents and interned `Tag` IDs, reference-counted sorted `Container` (`Has`/`HasExact`/`HasAny`/`HasAll`), nestable zero-alloc all/any/none `Query` |
| `game/pkg/inventory` | Experimental | YAML item catalogs with per-stack data, stacking containers, typed equipment slots, atomic multi-container exchanges, YAML crafting recipes, timed/offline crafting queues and snapshots |
| `game/pkg/ability` | Experimental | YAML ability sets and per-step `Caster` (costs, cooldowns, charges, cast/channel times) |
| `game/pkg/cues` | Experimental | YAML cue mappings from gameplay tags to particles, sounds, shake, flash and animation, and a rollback-safe client `Player` |
| `game/pkg/cues/cuefx` | Experimental | Client-side cue runner subscribing to `ability.Caster` and `stats.Sheet`, pooling `particles.Emitter` instances, and managing looping sounds, shake and flash |
| `game/pkg/quest` | Experimental | YAML quest books with objectives, prerequisites, rewards and event-bus progression |
| `game/pkg/loot` | Experimental | Nested weighted drop tables in YAML with guaranteed drops, hard/soft pity, and draft offer pools |
| `game/pkg/rpgdata` | Experimental | Versioned RPG database YAML (single file or per-category files for classes, actors, skills, enemies, troops) with formula/table curves, cross-package ref validation, and `stats.Sheet`-backed `Progression` with `Snapshot`/`Restore` |
| `game/pkg/vn` | Experimental | Visual novel presenter (YAML cast, portraits, typewriter text, choices, backlog, auto/skip) |
| `game/pkg/idle` | Experimental | Big `Number` beyond float64, capped offline progress and localized formatting |

## Persistence, networking, liveops and modding

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/save` | Stable | Versioned JSON save slots, schema migrations, player settings, part registries and scene object persistence |
| `game/pkg/save/savepart` | Stable | NSGo-free `Part`, `StagedPart`, `Resetter`, `FuncPart` and `StagedFuncPart` interfaces/adapters structurally compatible with `save.Game` |
| `game/pkg/save/savetest` | Experimental | Round-trip test helpers for `save.Game` registries |
| `game/pkg/online/netplay` | Experimental | Cross-target WebSocket/UDP/loopback transports with per-peer congestion pacing/coalescing/piggyback ACKs, `NewListenHost` listen-server host-and-play wrapper, snapshot replication, lockstep/rollback |
| `game/pkg/online/netplay/lagcomp` | Experimental | Bounded server-side 2D and 3D lag-compensated raycast, shape/sphere cast, and overlap queries over recent hit-volume snapshots |
| `game/pkg/online/netplay/roomstate` | Experimental | Schema-driven replicated room state (`*.roomstate.yaml`), Go codegen (`game roomstate`), per-player view-filtered automatic binary deltas (`Server`/`Client`), deterministic client callbacks, late-join snapshots, and flat JSON deltas (`State`) |
| `game/pkg/online/netplay/wire` | Experimental | YAML wire message schemas (`*.wire.yaml`), integer-only `qfloat`/`fixed` quantization, bit packing and zero-allocation Go codec generation |
| `game/pkg/online/netplay/worldsync` | Experimental | Replicates `entities.World` over `netplay` (`WorldReplicator`, `WorldMirror`, `Sync[T]`) with prefab table verification, layout/component codecs, interpolation, and per-component owner rules |
| `game/pkg/online/voice` | Experimental | Pure-Go real-time VoIP voice chat (`CaptureSource`, `VAD`, `NoiseGate`, `IMAADPCMCodec`/`PCM16Codec`, adaptive `JitterBuffer` with PLC, authoritative `Server` channel/proximity relay, and 2D/3D spatial `sound` playback) |
| `game/pkg/online/wsclient` | Experimental | Plain RFC 6455 WebSocket client for third-party servers, same API on native and web |
| `game/pkg/online/httpfetch` | Experimental | HTTP client `Transport` for a game's own server (`net/http` native, browser `fetch` on `js/wasm` without linking `net/http` or TLS) |
| `game/pkg/online/gameserver` | Experimental | Headless fixed-step `Runner` for dedicated game servers with multiple match loops |
| `game/pkg/online/gameserver/loadtest` | Experimental | Headless network load-test bot runner (`Client`, `Load`, `Run`, `RunWith`, `Main`) over WebSocket and UDP with deterministic YAML reports and `/metrics` sampling |
| `game/pkg/online/liveops` | Experimental | Cloud sync (`CloudSync`), crash reports, consent-gated analytics, purchases, reminders, review prompts, invites, mini-game `Ads`, Poki/CrazyGames web `Portal` SDK breaks, `News` and `InboxClient` |
| `game/pkg/online/liveops/analytics` | Experimental | NSGo-free analytics wire contract, YAML event catalog, daily JSON Lines sink, HTTP collector and server-side event emission |
| `game/pkg/online/liveops/analytics/pgstore` | Experimental | PostgreSQL JSONB sink for `game/pkg/online/liveops/analytics` |
| `game/pkg/online/liveops/consent` | Experimental | Network-free per-purpose player privacy consent manager (`Consent`, `Purpose`, `Regime`, `ConsentRecord`) shared by `liveops` and `gameui` |
| `game/apps/analyticsd` | Experimental | Self-hosted analytics collector daemon |
| `game/pkg/online/liveops/crashreport` | Experimental | NSGo-free crash report JSON schema (`CrashReport`, `StepRecord`) shared by `liveops` and `server` |
| `game/pkg/online/liveops/inbox` | Experimental | NSGo-free server-side news (`news.yaml`), lazy broadcast and per-account player inbox with atomic economy claims, rate-limited redeemable codes (`codes.yaml`), and admin commands |
| `game/pkg/online/liveops/inbox/storetest` | Experimental | Conformance test suite for `economy.RecordStore` implementations backing `game/pkg/online/liveops/inbox` |
| `game/pkg/online/liveops/remoteconfig` | Experimental | NSGo-free signed `remoteconfig.yaml`, Ed25519 verification, deterministic A/B experiment bucketing evaluator, diffing, and hot-reloading `GET /v1/config` HTTP service |
| `game/pkg/online/liveops/schedule` | Experimental | NSGo-free wall-clock daily/weekly/monthly resets and event windows from `schedule.yaml` with embedded `time/tzdata` |
| `game/pkg/online/economy` | Experimental | Self-hosted server-owned wallet and inventory service (`Service`, `Wallet`, `Config`, HTTP `Handler`, `AdminRoutes`) over `records.Tx`, with idempotent grants/spends/exchanges, catalog exchanges, App Store purchase credits/revocations and append-only ledger |
| `game/apps/economyd` | Experimental | Self-hosted economy daemon |
| `game/pkg/online/economy/pgstore` | Experimental | PostgreSQL record store backend for `game/online/economy` |
| `game/pkg/online/economy/sqlitestore` | Experimental | SQLite record store backend for `game/online/economy` |
| `game/pkg/online/economy/sqlstore` | Experimental | Shared SQL record store for `game/online/economy` |
| `game/pkg/online/economy/storetest` | Experimental | Conformance test suite for `game/online/economy` stores |
| `game/pkg/online/records` | Experimental | Server-authoritative JSON records (`Store`) per owner, collection and key with optimistic versions, read permissions and atomic `Tx` |
| `game/pkg/online/social` | Experimental | Server-side social service and cores: friend/block `Store`, `Service` with YAML config, friend codes, invite rate limits, identity import and `/v1/friends` HTTP handler, `PartyService` over realtime sockets/bus with matchmaking queueing and leader handover, plus `Graph`, `Groups`, `Parties`, `Chat` |
| `game/pkg/online/social/pgstore` | Experimental | PostgreSQL store backend for `game/pkg/online/social` |
| `game/pkg/online/social/sqlitestore` | Experimental | SQLite store backend for `game/pkg/online/social` |
| `game/pkg/online/social/sqlstore` | Experimental | Shared SQL store (`Store`, `Dialect`) for `game/pkg/online/social` |
| `game/pkg/online/social/storetest` | Experimental | Conformance test suite for `game/pkg/online/social` `Store` implementations |
| `game/pkg/online/realtime` | Experimental | Authenticated realtime WebSocket service (`Service`, `Handler`, `RegisterHandler`, `AddStatusListener`), versioned JSON envelope, online status fan-out with follow caps and friend auto-follow, persistent notification inbox (`Store`, `MemoryStore`), and cross-process `Bus` (`MemoryBus`) |
| `game/pkg/online/realtime/client` | Experimental | Reconnecting native and `js/wasm` realtime WebSocket (`Request`/`Send`) and HTTP notification inbox client with non-blocking game-loop `Poll`/`Drain` |
| `game/pkg/online/realtime/pgstore` | Experimental | PostgreSQL persistent notification store (`Open`) and `LISTEN/NOTIFY` cross-replica `Bus` (`OpenBus`) over `pgx/v5` |
| `game/pkg/online/realtime/sqlitestore` | Experimental | SQLite persistent notification store (`Open`) over `modernc.org/sqlite` |
| `game/pkg/online/realtime/sqlstore` | Experimental | Shared `database/sql` persistent notification store for SQLite and PostgreSQL |
| `game/pkg/online/realtime/storetest` | Experimental | Conformance contract test suite for `game/pkg/online/realtime` stores |
| `game/pkg/online/lan` | Experimental | DNS-SD LAN game discovery (`Advertise`, `Browse`, `Advertisement.Update`/`SetPlayers`/`SetLobby`) with validated `Game` records, deterministic RFC 6763 TXT metadata, and `ErrDiscoveryUnavailable` on web |
| `game/pkg/online/portmap` | Experimental | Native router port mapping (`Open`, `CloseAll`, `SetProvider`) trying PCP, NAT-PMP, and UPnP IGD v2/v1 with double-NAT/CGNAT detection, background lease renewal, and `ErrUnsupported` on web |
| `game/pkg/online/antiaddiction` | Experimental | Mainland China minor play windows (`Window`, `Calendar`), versioned YAML holiday/workday calendar, 18-digit Resident ID validation (`ParseResidentID`), guest trial (`GuestPolicy`), fen spending caps (`SpendAllowedFen`, `SpendTracker`) |
| `game/pkg/online/antiaddiction/nppa` | Experimental | Pure-Go stdlib NPPA real-name verification (`Check`, `Query`) and batched login/logout reporting (`ReportBehavior`, `BatchReporter`) with AES-128-GCM and SHA-256 signing |
| `game/pkg/online/storeverify` | Experimental | NSGo-free server verification for App Store StoreKit 2 JWS/Notifications V2 (`AppStore`, `SignPromotionalOffer`), Google Play Billing v3 + Pub/Sub RTDN (`GooglePlayVerifier`), and Steam `ISteamMicroTxn` (`SteamMicroTxnVerifier`) |
| `game/pkg/online/storeverify/wechatpay` | Experimental | NSGo-free server side of WeChat mini game payments: signed orders and idempotent delivery notifications |
| `game/pkg/online/storeverify/wechatpay/pgstore` | Experimental | PostgreSQL delivery store for `game/pkg/online/storeverify/wechatpay`, locking each order across server processes |
| `game/pkg/online/storeverify/wechatpay/sqlitestore` | Experimental | SQLite delivery store for `game/pkg/online/storeverify/wechatpay` |
| `game/pkg/online/storeverify/wechatpay/sqlstore` | Experimental | Shared SQL helpers for `game/pkg/online/storeverify/wechatpay` delivery stores |
| `game/pkg/online/storeverify/wechatpay/storetest` | Experimental | Conformance test suite for `game/pkg/online/storeverify/wechatpay` delivery stores |
| `game/pkg/online/accounts` | Experimental | Self-hosted player accounts, guest upgrades, OAuth/email, argon2id passwords |
| `game/apps/accountsd` | Experimental | Self-hosted accounts daemon |
| `game/pkg/online/accounts/accountwire` | Experimental | Account wire types, `Secret` and error sentinels shared by `game/online/accounts` and `liveops.Account`, standard library only |
| `game/pkg/online/accounts/authtoken` | Experimental | Ed25519 account tokens verified offline by game servers |
| `game/pkg/online/accounts/identity` | Experimental | OIDC and Apple JWT (`OIDC`), Apple Game Center (`GameCenter`), Google Play Games (`PlayGames`), and EOS Connect (`EOSConnect`) verifiers plus redacted Steam and mini-program exchange adapters |
| `game/pkg/online/accounts/pgstore` | Experimental | PostgreSQL store backend for `game/online/accounts` |
| `game/pkg/online/accounts/sqlitestore` | Experimental | SQLite store backend for `game/online/accounts` |
| `game/pkg/online/accounts/sqlstore` | Experimental | Shared SQL helpers for `game/online/accounts` stores |
| `game/pkg/online/accounts/storetest` | Experimental | Conformance test suite for `game/online/accounts` stores |
| `game/pkg/online/backend` | Experimental | Embeddable mux: mounted online services plus authenticated compiled game RPCs at `POST /v1/rpc/{name}`, optional RPC CORS (`AllowedOrigins`), and bounded per-client rate limiting with separate guest-creation limits |
| `game/pkg/online/cloudsave` | Experimental | Self-hosted HTTPS cloud save service behind `liveops.CloudSync` |
| `game/apps/cloudsaved` | Experimental | Self-hosted cloud save daemon |
| `game/pkg/online/cloudsave/pgstore` | Experimental | PostgreSQL store backend for `game/online/cloudsave` |
| `game/pkg/online/cloudsave/sqlitestore` | Experimental | SQLite store backend for `game/online/cloudsave` |
| `game/pkg/online/cloudsave/sqlstore` | Experimental | Shared SQL helpers for `game/online/cloudsave` stores |
| `game/pkg/online/cloudsave/storetest` | Experimental | Conformance test suite for `game/online/cloudsave` stores |
| `game/pkg/online/achievements` | Experimental | YAML achievement definitions (v1–v3), monotonic `core.Storage` progress, Game Center, Play Games, Steamworks, Epic Online Services and Newgrounds medals |
| `game/pkg/online/admin` | Experimental | Operator identities, roles and permissions (`operators.yaml`), sign-in with argon2id passwords and TOTP, admin bearer tokens, CSRF checks and audited admin routes on a separate listener |
| `game/pkg/online/admin/console` | Experimental | The operator console, an NSGo web app embedded in the daemons and served by their admin listeners at `/admin/`, with `console.yaml` for services on several origins |
| `game/pkg/online/audit` | Experimental | Append-only JSON Lines audit log for servers, one file per UTC day, non-blocking queue with drop counter, retention |
| `game/pkg/online/servicehealth` | Experimental | Deployment endpoints for online services: `/healthz`, `/readyz` (database ping), Prometheus `/metrics` (`Health`, `Requests`), shared by `gameserver` and the daemons |
| `game/pkg/online/leaderboard` | Experimental | YAML leaderboards (v1–v4) for Game Center, Play Games, Steamworks, Epic Online Services, mini games, Newgrounds scoreboards and self-hosted services |
| `game/pkg/online/leaderboard/selfhost` | Experimental | Self-hosted cross-platform leaderboards (all-time/daily/weekly, signed scores) |
| `game/pkg/online/leaderboard/selfhost/client` | Experimental | Game-side HTTP client for `game/online/leaderboard/selfhost` (`net/http` native, `fetch` on `js/wasm`) |
| `game/pkg/online/leaderboard/selfhost/pgstore` | Experimental | PostgreSQL store backend for `game/online/leaderboard/selfhost` |
| `game/pkg/online/leaderboard/selfhost/sqlitestore` | Experimental | SQLite store backend for `game/online/leaderboard/selfhost` |
| `game/pkg/online/leaderboard/selfhost/sqlstore` | Experimental | Shared SQL store and `Ranker` (`Store`, `Dialect`) for `game/online/leaderboard/selfhost` |
| `game/pkg/online/leaderboard/selfhost/storetest` | Experimental | Conformance test suite for `game/online/leaderboard/selfhost` `Ranker` implementations |
| `game/apps/leaderboardd` | Experimental | Self-hosted leaderboard daemon |
| `game/pkg/online/eos` | Experimental | Epic Online Services purego desktop client (`Open`, `Platform`, `Driver`, `FakeDriver`): exchange-code and dev-auth login, achievements, stats, leaderboards and rich presence |
| `game/pkg/online/presence` | Experimental | Provider-neutral rich presence (`Activity`, `Manager`) on Steam, Epic Online Services and Discord |
| `game/pkg/online/steam` | Experimental | Injectable Steamworks `Driver` boundary for achievements, stats, leaderboards and rich presence |
| `game/pkg/online/steamworks` | Experimental | One process-wide Steamworks client: init, callback pump, overlay and join events, auth tickets, Steam Input actions from `game.yaml` (`InputActionsFor`, `Client.OpenInput`), shared by presence and Workshop |
| `game/pkg/modding` | Experimental | Capability-sandboxed TSX `"game"` modding API, `mod.yaml` lifecycle manager, and mod author SDK kit generator |
| `game/pkg/modding/modstd` | Experimental | Opt-in capability-gated standard TSX mod modules for ECS (`game/ecs`), 3D scenes and cameras (`game/scene3d`), 3D physics (`game/physics3d`), 3D animation (`game/anim3d`), custom materials (`game/material`), and AI blackboards (`game/ai`) |
| `game/pkg/modding/modsurface` | Experimental | Stdlib-only declarative modding surface specs (`HostCapability`, `ModModule`, `EventSpec`, `FieldSpec`, `PrefabSpec`, `StateKeySpec`) and validators shared with `game/pkg/gameplugin` |
| `game/pkg/modding/modtest` | Experimental | Headless mod test harness (`Harness`) and declarative `mod.test.yaml` suite runner |

## Debugging, testing, MCP and editor

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/tooling/gamedebug` | Experimental | Frame-time `Overlay`, gameplay debugger `Category`/`CategoryDrawer`, three-finger tap toggle, `VLog` JSONL visual log, `Profiler`, `GCMonitor`, `MemoryTracker`, `Console` tunables, wireframe debug draw (`-tags release` stripped) |
| `game/pkg/tooling/gamedebug/categories` | Experimental | Built-in `gamedebug.Category` adapters for `ability.Caster`, `stats.Sheet`, `ai.Perception`, `perception3d.Perception`, `pathfind.NavAgent`, and `pathfind3d.NavAgent` (`-tags release` stripped) |
| `game/pkg/tooling/gamedebug/netdebug` | Experimental | `NetMonitor` transport wrapper feeding the overlay network inspector, plus `MonitorNet`, `MonitorNetBandwidth` and `MonitorRollback` netplay monitors (`-tags release` stripped) |
| `game/pkg/mcp` | Experimental | `Bridge` registering game MCP tools with `nsgo/automation` for `nsgo mcp` and `nsgotest` |
| `game/pkg/mcp/mcp3d` | Experimental | Optional 3D MCP tools (`mcp3d.Attach`) over `scene3d`, `physics3d`, `scenemodel`, `world3d`, and `render3d` wireframe screenshots (`game3d_nodes_list`, `game3d_node_inspect`, `game3d_camera`, `game3d_raycast`, `game3d_bodies_list`, `game3d_screenshot`; `-tags release` no-op) |
| `game/pkg/mcp/mcpui` | Experimental | Optional game UI MCP tools (`mcpui.Attach`) over `gameui` (`Root`, `BuiltScreen`, `SettingsMenu`) for `game_ui_tree` and `game_ui_activate` through widget handlers (`-tags release` no-op) |
| `game/pkg/replay` | Experimental | `Recorder`/`Player`, editable YAML recordings and deterministic replay assertions |
| `game/pkg/tooling/playtest` | Experimental | `playtest.yaml` parser/encoder, headless seeded bot runner with replays, metrics collector, `platformer-runner` profile and YAML report |
| `game/pkg/statedump` | Experimental | Headless deterministic YAML state dumps and line diffs between runs |
| `game/pkg/gametest` | Experimental | Testing helpers and fixtures for game-layer tests |
| `game/pkg/softraster` | Experimental | Deterministic CPU rasterizers for `core.Drawing` behind `mcp.RenderRGBA` and `gametest.RenderOps`, without `testing` or the MCP server |
| `game/pkg/editor` | Experimental | Visual scene and animation clip editor embedded behind `go tool game editor` |
| `game/pkg/launcher` | Experimental | Desktop hub UI and versioned `launcher.yaml` persistence behind `apps/launcher` and `go tool game launcher` |
| `game/pkg/editor/scriptplugin` | Experimental | Sandboxed TSX editor plugins loaded from editor-target mods |
| `game/pkg/editor/diaglog` | Experimental | The editor's diagnostics logs: size-rotated, redacted JSON-line streams (`diaglog.Writer`, `diaglog.Redactor`) and the diagnostics zip with its versioned `manifest.yaml` (`diaglog.Export`) |
| `game/pkg/editor/agentdir` | Experimental | Local coding-agent discovery (`Probe`) and the versioned agent cache (`Cache`) without sending prompts |
| `game/pkg/editor/editorcmd` | Experimental | The scene editor's command line, shared by `go tool game editor` and a game's own editor command from `game generate editor` |
| `game/pkg/editor/editormcp` | Experimental | The editor's MCP server for reviewable scene and file edits, turns and reviews, history, checks, playtests and other editor workflows on the open project, served on a per-project local endpoint that `go tool game mcp` forwards to; see the [complete editor tool reference](https://nsgo.games/docs/mcp/#editor-tools) |
| `game/pkg/editor/keychain` | Experimental | The editor's OS secret storage behind `keychain.Store` (macOS Keychain, Linux Secret Service, Windows Credential Manager) and the in-memory `keychain.Memory` for tests |
| `game/pkg/editor/theme` | Experimental | The editor's design tokens: the embedded YAML theme (`theme.Core`), the dark and light `theme.Palette`, type, spacing, shape and motion constants, and the WCAG 2.2 `theme.ContrastTable` |
| `game/pkg/editor/thumbcache` | Experimental | Off-UI-thread asset thumbnail renderer and content-hashed disk cache (`thumbcache.Service`) for 3D glTF models, PBR materials, 2D/3D particles, prefabs, Aseprite, KTX2, WebP, and raster images |
| `game/skills` | Experimental | This skill embedded with `go:embed` (`skills.Files`, `skills.ReadFile`), which the editor's MCP server and the `go tool game mcp` proxy serve as `skill://nsgo-game/...` resources and through `skill_get` |

## Project, CLI and asset tooling

| Package | Status | Purpose |
| --- | --- | --- |
| `game/pkg/project` | Experimental | `game.yaml` parser, canonical encoder and `nsgo.yaml` consistency checker |
| `game/pkg/tooling/refs` | Experimental | Stable file UIDs, project index and reference-rewriting file moves |
| `game/pkg/gameplugin` | Experimental | Runtime Go `Plugin`, `Host`, atomic deterministic `Install`, standard scheduler stages and `OnWorld` codecs |
| `game/pkg/gameplugin/devplugin` | Experimental | Development-time plugin wiring (`PrefabSpec` for `mcp.Bridge` and `playtest` bot factories) split out to keep game binaries lean |
| `game/pkg/gameplugin/manifest` | Experimental | Strict `plugin.yaml` parser, validator and deterministic byte-ordered encoder for Go plugins |
| `game/apps/editor` | Experimental | Standalone desktop application entrypoint for the NSGo Game Editor |
| `game/apps/launcher` | Experimental | Standalone desktop application entrypoint for the NSGo Game Launcher |
| `game/cmd/game` | Experimental | The `game` CLI (`go tool game` / `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest`) |
| `game/cmd/nsgo-game` | Experimental | The `nsgo-game` PATH extension binary for NSGo's generic extension mechanism (requires NSGo v0.4.0 or later) |
| `game/pkg/datatable` | Experimental | Typed YAML/CSV/JSON data tables with cell-level errors and hot reload |
| `game/pkg/datatable/datatablewatch` | Experimental | Hot reload of `datatable.Table` through a `tooling/hotreload` watcher |
| `game/pkg/importsettings` | Experimental | `<asset>.import.yaml` sidecar parser and encoder |
| `game/pkg/jsonschema` | Experimental | JSON Schema builder and validator with JSON Pointer error paths |
| `game/pkg/jsonschema/schemadocs` | Experimental | Embedded doc comments of the packages with published schemas, for describing schemas without the source tree |
| `game/pkg/jsonschema/sourcedocs` | Experimental | Go source doc-comment extractor for `jsonschema.Options.Docs` (kept out of runtime builds) |
| `game/pkg/ktx2` | Experimental | KTX2 texture encoder (BC1, BC3, ETC2, RGBA8, mipmaps, sRGB) |
| `game/pkg/tooling/assetbuild` | Experimental | Incremental asset pipeline driven by `game.yaml` |
| `game/pkg/tooling/assetcheck` | Experimental | Validator for scenes, Tiled/LDtk maps, atlases and file references |
| `game/pkg/tooling/assets` | Experimental | Export-time `Layout` of measured asset groups into main, subpackages and remote per `project.AssetDelivery`, with byte-cap `CapExceededError` |
| `game/pkg/tooling/atlaspack` | Experimental | PNG sprite atlas packer outputting PNG pages and TexturePacker JSON |
| `game/pkg/tooling/audioconv` | Experimental | WAV normalization, resampling and WAV/AAC/MP3 conversion |
| `game/pkg/tooling/bench` | Experimental | Headless benchmark runner and baseline regression checker |
| `game/pkg/tooling/credits` | Experimental | Asset license/author credits generator from `.import.yaml` sidecars |
| `game/pkg/tooling/devstate` | Experimental | Dev session state snapshots persisted across reloads |
| `game/pkg/tooling/dlc` | Experimental | Builds and verifies deterministic, signed downloadable-content packs from a versioned pack definition |
| `game/pkg/tooling/genjob` | Experimental | Durable, versioned YAML record (`job.yaml`) of an asset generation request, its state and candidates |
| `game/pkg/tooling/godebug` | Experimental | Running a game under Delve: parses `nsgo dev -debug`'s listen address and builds the shared IDE attach configuration |
| `game/pkg/tooling/texseam` | Experimental | Texture seam checks and repairs (`Check`) and tangent-space maps derived for the renderer |
| `game/pkg/tooling/genparams` | Experimental | Maps generator tool JSON Schemas onto the canonical generation parameters |
| `game/pkg/tooling/hotreload` | Experimental | Asset, 3D shader (`ShaderReloader`) and material (`MaterialReloader`) hot reload |
| `game/pkg/tooling/library` | Experimental | Digest-verified asset, plugin and template pack registry |
| `game/pkg/tooling/manifest` | Experimental | Typed Go asset manifest generator (`asset:` URIs or `//go:embed`) |
| `game/pkg/tooling/migrate` | Experimental | Format migration registry behind `game migrate`: upgrade steps for `game.yaml`, scenes, cutscenes, replays (v1 JSON to v2 YAML), screens, tilesets, import/source sidecars and `mod.yaml` |
| `game/pkg/tooling/sizecheck` | Experimental | WebAssembly and mobile package size measurement and budget checks behind `game size` |
| `game/pkg/tooling/spriteframes` | Experimental | Chroma key with despill, loop seam selection, shared bottom-center or center anchor and nearest-neighbor scaling for raw sprite frames, behind `game sprite frames` |
| `game/pkg/tooling/storecapture` | Experimental | `store/capture.yaml` store screenshot plan, deterministic fixed-step `Render` through `gamedebug.RecordMovie`, and shared `Run`/`Check` behind `game capture` and the editor |
| `game/pkg/tooling/storecapture/capturetest` | Experimental | `AssertGalleryCover`: checks in a test that a capture plan's `gallery` shot, drawn by the game's own code, still reproduces the committed cover, as each project template's `gallery`-tagged `TestGalleryCover` does |
| `game/pkg/tooling/templatemeta` | Experimental | `template.yaml` project template manifest parser/encoder (title, summary, genre, dimension, orientation, players, inputs) behind `game new -list -json` and `templates_list` |
