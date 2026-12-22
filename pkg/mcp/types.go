package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"log/slog"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/statedump"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
)

// Tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolScenesList lists active scenes on the stack and any registered named scenes.
	ToolScenesList = "game_scenes_list"
	// ToolLayersList lists layers in a scene in draw order.
	ToolLayersList = "game_layers_list"
	// ToolEntitiesList lists live entities with stable generational references.
	ToolEntitiesList = "game_entities_list"
	// ToolEntityInspect reads a single live entity's metadata, hierarchy and component values.
	ToolEntityInspect = "game_entity_inspect"
	// ToolComponentGet reads one component's value on a live entity.
	ToolComponentGet = "game_component_get"
)

var (
	// ErrNilBridge reports an operation attempted on a nil Bridge.
	ErrNilBridge = errors.New("mcp: nil bridge")
	// ErrAlreadyAttached reports calling Bridge.Attach on a Bridge that is already attached to a live scope.
	ErrAlreadyAttached = errors.New("mcp: bridge is already attached")
	// ErrEmptyComponentName reports registering a component inspector with an empty name.
	ErrEmptyComponentName = errors.New("mcp: empty component name")
	// ErrDuplicateComponent reports registering a component name that is already registered on the Bridge.
	ErrDuplicateComponent = errors.New("mcp: duplicate component registration")
	// ErrEmptyToolName reports registering an extension tool with an empty name.
	ErrEmptyToolName = errors.New("mcp: empty tool name")
	// ErrDuplicateTool reports registering an extension tool whose name is already registered on the Bridge.
	ErrDuplicateTool = errors.New("mcp: duplicate tool registration")
)

// Config names the parts of a running game that MCP tools inspect and drive.
// Every field is optional; tools whose subsystem is unconfigured still register and return either an empty list or an explanatory error when called.
type Config struct {
	// Scenes is the game's scene stack manager. When set, game_scenes_list reports the active stack and transition state, and game_layers_list defaults to the current scene.
	Scenes *scene.Manager

	// Scene is a standalone active scene for games that do not use a scene.Manager.
	Scene *scene.Scene

	// SceneFunc dynamically resolves the active scene on each tool call (for example, when restarting a level allocates a new *scene.Scene). When non-nil and returning a non-nil scene, it overrides Scene.
	SceneFunc func() *scene.Scene

	// SceneName maps a scene.Controller on Scenes's stack to a human-readable name such as "title", "gameplay" or "pause". When nil or returning "", stack entries receive stable fallback names ("scene:0", "scene:1", ...).
	SceneName func(*scene.Controller) string

	// NamedScenes registers additional named scenes (active or inactive) so game_scenes_list lists them and game_layers_list can inspect them by name.
	NamedScenes map[string]*scene.Scene

	// World is the game's ECS entity world for entity and component inspection tools.
	World *entities.World

	// WorldFunc dynamically resolves the active entity world on each tool call (for example, when switching levels replaces the *entities.World). When non-nil and returning a non-nil world, it overrides World.
	WorldFunc func() *entities.World

	// EntityName returns a human-readable name for a live entity (such as "player" or "slime_1"). When nil or returning "", inspection falls back to sceneformat.ObjectRef.ID if attached.
	EntityName func(entities.Entity) string

	// EntityTags returns labels/tags attached to a live entity (such as ["enemy", "boss"]).
	EntityTags func(entities.Entity) []string

	// EntityLayer returns the scene layer name an entity belongs to. When nil or returning "", inspection falls back to sceneformat.ObjectRef.Layer if attached.
	EntityLayer func(entities.Entity) string
	// Loop is the game's fixed-step loop for pause, resume, synchronous stepping and time-scale tools.
	Loop *gameloop.Loop

	// LoopFunc dynamically resolves the active game loop on each tool call. When non-nil and returning a non-nil loop, it overrides Loop.
	LoopFunc func() *gameloop.Loop

	// Random is a deterministic random stream re-seeded by game_loop_seed.
	Random *random.Stream

	// RandomStreams is a named deterministic random stream manager re-seeded by game_loop_seed.
	RandomStreams *random.Streams

	// SetSeed is a custom callback invoked by game_loop_seed to apply a deterministic random seed.
	SetSeed func(uint64)

	// Actions is the game's input action map driven by game_input_action, game_input_axis, game_input_actions_list and game_input_pointer.
	Actions *input.Actions

	// ActionsFunc dynamically resolves the active input.Actions on each tool call. When non-nil and returning a non-nil *input.Actions, it overrides Actions.
	ActionsFunc func() *input.Actions

	// Viewport maps virtual game coordinates to view coordinates for game_input_pointer, and maps the game's virtual canvas onto the image when game_screenshot renders the game view and aligns overlays.
	Viewport *screen.Viewport

	// ViewportFunc dynamically resolves the active screen.Viewport on each tool call. When non-nil and returning a viewport with positive dimensions, it overrides Viewport.
	ViewportFunc func() screen.Viewport

	// ViewSizeFunc returns the current canvas/view size in points for Viewport.Layout and Viewport.GameToView.
	// When nil or returning a non-positive size, pointer mapping falls back to the attached scope's Env().Window(), and then to the viewport's virtual size.
	ViewSizeFunc func() core.Size

	// OnPointer is called whenever game_input_pointer injects a pointer press, release or move, after viewport mapping and scene hit testing.
	OnPointer func(PointerEvent)

	// Console is the game's debug console for tunable inspection/mutation and command execution tools.
	Console *gamedebug.Console

	// ConsoleFunc dynamically resolves the active debug console on each tool call. When non-nil and returning a non-nil console, it overrides Console.
	ConsoleFunc func() *gamedebug.Console

	// Vars is the game's shared project variable and switch store exposed via game_vars_list, game_var_get, and game_var_set.
	Vars *flow.Vars

	// VarsFunc dynamically resolves the active flow.Vars store on each tool call. When non-nil and returning a non-nil store, it overrides Vars.
	VarsFunc func() *flow.Vars

	// Prefabs registers named prefab spawners available to game_prefabs_list and game_entity_spawn. Additional prefabs (including *entities.Prefab and *sceneformat.SceneDoc templates) can also be registered on the Bridge via RegisterPrefab, RegisterEntityPrefab and RegisterScenePrefab.
	Prefabs map[string]PrefabSpawner

	// Replay configures input recording and deterministic playback tools.
	Replay *ReplayController

	// Overlay is the game's development debug overlay for frame timing, draw statistics, GC/allocation and asset memory readouts.
	Overlay *gamedebug.Overlay

	// Profiler is a named-scope timing profiler. When nil, performance tools fall back to Overlay.Profiler().
	Profiler *gamedebug.Profiler

	// GC is a per-frame GC and allocation monitor. When nil, performance tools fall back to Overlay.GC().
	GC *gamedebug.GCMonitor

	// Memory is an asset memory tracker. When nil, performance tools fall back to Overlay.Memory().
	Memory *gamedebug.MemoryTracker

	// Monitors is a registry of named runtime monitors exposed via game_perf_readout and game_perf_monitor. When nil, performance tools fall back to Overlay.Monitors().
	Monitors *gamedebug.Monitors

	// AIFunc dynamically supplies a single agent's live AI snapshot (Behavior Tree, State Machine, Blackboard) for game_ai_snapshot. When nil, game_ai_snapshot falls back to AIsFunc or Overlay.AISnapshots().
	AIFunc func() gamedebug.AISnapshot

	// AIsFunc dynamically supplies live snapshots for multiple AI agents for game_ai_snapshot. When non-nil, it takes precedence over AIFunc and Overlay.
	AIsFunc func() []gamedebug.AISnapshot

	// NetFunc dynamically supplies a live network snapshot (peers, channels, inbox, recent messages, replication) for game_net_snapshot. When nil, game_net_snapshot falls back to Overlay.NetSnapshot().
	NetFunc func() gamedebug.NetSnapshot

	// Sound is the game's sound.Mixer for live voice, concurrency group, and bus ducking readouts. When nil, game_sound_readout falls back to SoundFunc or Overlay.Sound().
	Sound *sound.Mixer

	// SoundFunc dynamically resolves the active sound.Mixer on each tool call. When non-nil and returning a non-nil mixer, it overrides Sound.
	SoundFunc func() *sound.Mixer

	// DrawStatsFunc dynamically supplies per-frame draw statistics (draw calls, sprites, batches, triangles, vertices). When nil, performance tools fall back to DrawCounter, Overlay.DrawStats(), or RenderStatsFunc.
	DrawStatsFunc func() gamedebug.DrawStats

	// DrawCounter supplies live per-frame draw submission counts and batch-break reasons from sprite batches, tilemaps, particle emitters, and scenes. When nil, performance tools fall back to Overlay.DrawCounter().
	DrawCounter *gamedebug.DrawCounter

	// RenderStatsFunc supplies 3D per-frame render statistics (culling, batching, state switches, geometry, GPU memory, and optional per-pass GPU timings).
	RenderStatsFunc func() PerfRender3DStats

	// GPUTimingSupported optionally reports whether the active GPU device supports timestamp queries (gpu.Device.Capabilities().TimestampQueries).
	// When nil, sources.gpu_timing is inferred as true whenever GPU pass timings or frame GPU durations are present.
	GPUTimingSupported func() bool

	// Assets is the game's asset manager for listing loaded asset groups/memory and reloading assets or groups.
	Assets *assets.Manager

	// AssetsFunc dynamically resolves the active asset manager on each tool call. When non-nil and returning a non-nil manager, it overrides Assets.
	AssetsFunc func() *assets.Manager

	// Resources is an optional resource.Library whose loaded YAML resources are listed and can be reloaded by path.
	Resources *resource.Library

	// Shaders is an optional hotreload.ShaderReloader whose tracked shaders are listed and can be reloaded by name or path.
	Shaders *hotreload.ShaderReloader

	// Materials is an optional hotreload.MaterialReloader whose tracked materials are listed and can be reloaded by name or path.
	Materials *hotreload.MaterialReloader

	// ReloadAsset is an optional custom reload callback invoked by game_asset_reload when no configured asset manager, reloader or custom asset owns key.
	ReloadAsset func(ctx context.Context, key string) error

	// Physics is the game's 2D physics world used to draw collision shape overlays in game_screenshot.
	Physics *physics.World

	// PhysicsFunc dynamically resolves the active 2D physics world on each screenshot call. When non-nil and returning a non-nil world, it overrides Physics.
	PhysicsFunc func() *physics.World

	// RigidPhysics is an optional 2D rigid-body physics world whose bodies are drawn alongside Physics when collision shape overlays are enabled.
	RigidPhysics *physics.RigidWorld

	// RigidPhysicsFunc dynamically resolves the active 2D rigid-body physics world on each screenshot call. When non-nil and returning a non-nil world, it overrides RigidPhysics.
	RigidPhysicsFunc func() *physics.RigidWorld

	// DrawFrame optionally records the game's current frame into d for a target of width by height pixels. When nil, game_screenshot renders the active scene (from Scenes or Scene/SceneFunc) under Viewport if configured.
	DrawFrame func(d *core.Drawing, width, height int)

	// CaptureFrame optionally returns an already-rendered game frame (for example from a GPU readback or offscreen canvas). Requested overlays are composited on top in the same camera and viewport coordinates.
	CaptureFrame func(ctx context.Context) (*image.RGBA, error)

	// ScreenshotDir confines relative output paths written when game_screenshot is called with a path or diff_path argument, and serves as the fallback root for relative compare_to PNG paths when ProjectDir is empty. When empty, writing to disk via path or diff_path is refused.
	ScreenshotDir string

	// ProfileDir confines relative output paths written by game_profile_cpu and game_profile_heap through os.Root. When set, each call writes the raw pprof profile inside ProfileDir (using the requested relative path or an auto-generated .pprof filename) alongside returning the JSON summary. When empty, explicit path arguments are refused and summaries are returned in memory without writing to disk.
	ProfileDir string

	// ProjectDir optionally confines project-relative PNG paths read by game_screenshot's compare_to argument (read-only via os.Root). Writes never target ProjectDir; they always require ScreenshotDir.
	ProjectDir string

	// ScreenshotBackground optionally fills the screenshot canvas before drawing the game frame when CaptureFrame is nil. Zero leaves the background transparent.
	ScreenshotBackground core.Color

	// MovieDir confines relative output directories written by game_movie_start (falls back to ScreenshotDir when empty). When both are empty, game_movie_start refuses to write to disk.
	MovieDir string

	// MovieTarget optionally selects the NSGo surface/view captured by cx.Capture when game_movie_start runs with CaptureFrame nil and no software screenshot source configured.
	MovieTarget *core.Ref

	// MovieAudio optionally pulls interleaved float32 samples per movie frame to write audio.wav beside the PNG sequence during game_movie_start.
	MovieAudio func(dst []float32) error

	// MovieAudioSampleRate sets the sample rate in Hz when MovieAudio is set (default 48000).
	MovieAudioSampleRate int

	// MovieAudioChannels sets the channel count when MovieAudio is set (default 2).
	MovieAudioChannels int

	// StateValues optionally returns game-wide key-value state included by game_state_dump and game_state_capture alongside the entity world and scene stack.
	StateValues func() map[string]any

	// Log enables bounded slog capture for game_log_read. Set to &mcp.LogConfig{} to install a tee slog.Handler around slog.Default() while the Bridge is attached (restoring the previous default logger on Detach), or pass a pre-created LogBuffer.
	Log *LogConfig

	// VLog is an optional bounded gameplay visual log exposed through game_vlog_read for timeline and entity inspection.
	VLog *gamedebug.VLog
	// VLogFunc dynamically resolves the visual log on each game_vlog_read call and takes precedence over VLog when it returns a non-nil log.
	VLogFunc func() *gamedebug.VLog

	// Camera is the game's 2D draw camera used by game_entity_at and game_camera_override when CameraFunc is nil. When both are nil, the active 2D scene's Camera is used.
	Camera *tilemap.Camera
	// CameraFunc dynamically resolves the game's 2D draw camera on each tool call and takes precedence over Camera when returning non-nil.
	CameraFunc func() *tilemap.Camera

	// Camera3D is the game's 3D draw camera used by game_entity_at and game_camera_override when Camera3DFunc is nil.
	Camera3D *scene3d.Camera
	// Camera3DFunc dynamically resolves the game's 3D draw camera on each tool call and takes precedence over Camera3D when returning non-nil.
	Camera3DFunc func() *scene3d.Camera

	// Scene3D is the game's active 3D scene raycast by game_entity_at through scene3d.Pick when Scene3DFunc is nil.
	Scene3D *scene3d.Scene
	// Scene3DFunc dynamically resolves the active 3D scene on each game_entity_at call and takes precedence over Scene3D when returning non-nil.
	Scene3DFunc func() *scene3d.Scene

	// PickPoint optionally supplies additional custom entity hits for game_entity_at at mapped viewport coordinates.
	PickPoint PickPointFunc
	// SpriteEntity optionally maps a hit *sprite.Sprite in a 2D scene layer to its live entities.Entity for game_entity_at.
	SpriteEntity func(*sprite.Sprite) entities.Entity
	// DrawableEntity optionally maps a hit *scene.Drawable in a 2D scene layer to its live entities.Entity for game_entity_at.
	DrawableEntity func(*scene.Drawable) entities.Entity
	// BodyEntity optionally maps a hit *physics.Body to its live entities.Entity for game_entity_at (falls back to Body.UserData and Body.Tag).
	BodyEntity func(*physics.Body) entities.Entity
	// TriggerEntity optionally maps a hit *physics.Trigger to its live entities.Entity for game_entity_at (falls back to Trigger.UserData and Trigger.Tag).
	TriggerEntity func(*physics.Trigger) entities.Entity
	// RigidBodyEntity optionally maps a hit *physics.RigidBody to its live entities.Entity for game_entity_at (falls back to RigidBody.UserData and RigidBody.Tag).
	RigidBodyEntity func(*physics.RigidBody) entities.Entity
	// Node3DEntity optionally maps a hit *scene3d.Node to its live entities.Entity for game_entity_at (falls back to Node.UserData and Node.Name).
	Node3DEntity func(*scene3d.Node) entities.Entity
}

// CameraInfo describes a 2D scene's camera state.
type CameraInfo struct {
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	Zoom     float32 `json:"zoom"`
	Rotation float32 `json:"rotation,omitempty"`
	Width    float32 `json:"width"`
	Height   float32 `json:"height"`
}

// SceneInfo describes one active or named scene returned by game_scenes_list.
type SceneInfo struct {
	Name        string      `json:"name"`
	Active      bool        `json:"active"`
	Current     bool        `json:"current,omitempty"`
	StackIndex  *int        `json:"stack_index,omitempty"`
	Transparent bool        `json:"transparent,omitempty"`
	LayerCount  int         `json:"layer_count"`
	Camera      *CameraInfo `json:"camera,omitempty"`
}

// ScenesListResult is the JSON result of game_scenes_list.
type ScenesListResult struct {
	Current       string      `json:"current,omitempty"`
	StackDepth    int         `json:"stack_depth"`
	Transitioning bool        `json:"transitioning,omitempty"`
	Progress      float64     `json:"progress,omitempty"`
	Scenes        []SceneInfo `json:"scenes"`
}

// LayerInfo describes one scene layer returned by game_layers_list.
type LayerInfo struct {
	Index         int     `json:"index"`
	DrawIndex     int     `json:"draw_index"`
	Name          string  `json:"name"`
	Space         string  `json:"space"`
	Visible       bool    `json:"visible"`
	Order         int     `json:"order"`
	ParallaxX     float32 `json:"parallax_x"`
	ParallaxY     float32 `json:"parallax_y"`
	OffsetX       float32 `json:"offset_x,omitempty"`
	OffsetY       float32 `json:"offset_y,omitempty"`
	RepeatX       bool    `json:"repeat_x,omitempty"`
	RepeatY       bool    `json:"repeat_y,omitempty"`
	RepeatWidth   float32 `json:"repeat_width,omitempty"`
	RepeatHeight  float32 `json:"repeat_height,omitempty"`
	DepthSort     string  `json:"depth_sort"`
	ItemCount     int     `json:"item_count"`
	BatchCount    int     `json:"batch_count,omitempty"`
	SpriteCount   int     `json:"sprite_count,omitempty"`
	TilemapCount  int     `json:"tilemap_count,omitempty"`
	DrawableCount int     `json:"drawable_count,omitempty"`
}

// LayersListResult is the JSON result of game_layers_list.
type LayersListResult struct {
	Scene  string      `json:"scene"`
	Layers []LayerInfo `json:"layers"`
}

// EntitySummary describes one live entity returned by game_entities_list.
type EntitySummary struct {
	Ref        string                     `json:"ref"`
	Index      uint32                     `json:"index"`
	Generation uint32                     `json:"generation"`
	Name       string                     `json:"name,omitempty"`
	Layer      string                     `json:"layer,omitempty"`
	Tags       []string                   `json:"tags,omitempty"`
	Parent     string                     `json:"parent,omitempty"`
	ChildCount int                        `json:"child_count,omitempty"`
	Components []string                   `json:"components,omitempty"`
	Values     map[string]json.RawMessage `json:"values,omitempty"`
}

// EntitiesListResult is the JSON result of game_entities_list.
type EntitiesListResult struct {
	Total    int             `json:"total"`
	Returned int             `json:"returned"`
	Entities []EntitySummary `json:"entities"`
}

// EntityInspectResult is the JSON result of game_entity_inspect.
type EntityInspectResult struct {
	Ref        string                     `json:"ref"`
	Index      uint32                     `json:"index"`
	Generation uint32                     `json:"generation"`
	Name       string                     `json:"name,omitempty"`
	Layer      string                     `json:"layer,omitempty"`
	Tags       []string                   `json:"tags,omitempty"`
	Parent     string                     `json:"parent,omitempty"`
	Children   []string                   `json:"children,omitempty"`
	Components map[string]json.RawMessage `json:"components"`
}

// ComponentGetResult is the JSON result of game_component_get.
type ComponentGetResult struct {
	Ref       string          `json:"ref"`
	Component string          `json:"component"`
	Value     json.RawMessage `json:"value"`
}

// Asset and hot-reload tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolAssetsList lists asset groups, asset keys/types, load states, and estimated memory usage in bytes.
	ToolAssetsList = "game_assets_list"
	// ToolAssetReload reloads a single named asset, URI, or path (or all loaded assets) in place.
	ToolAssetReload = "game_asset_reload"
	// ToolAssetsReloadGroup reloads every loaded asset in a named asset group in place.
	ToolAssetsReloadGroup = "game_assets_reload_group"
)

var (
	// ErrEmptyAssetKey reports registering a custom asset with an empty key.
	ErrEmptyAssetKey = errors.New("mcp: empty asset key")
	// ErrDuplicateAsset reports registering a custom asset key that is already registered on the Bridge.
	ErrDuplicateAsset = errors.New("mcp: duplicate asset registration")
)

// CustomAsset registers a game-managed asset outside assets.Manager (such as a standalone sprite.Atlas, scene file, or data table) so game_assets_list reports its memory and game_asset_reload / game_assets_reload_group can reload it on demand.
type CustomAsset struct {
	// Key is the unique asset identifier (required).
	Key string
	// Group is the asset group name reported by game_assets_list (defaults to "custom" when empty).
	Group string
	// Kind describes the asset type (e.g. "atlas", "image", "scene", "shader", "material", "sound", "bytes", "custom").
	Kind string
	// URI is an optional source path or URI shown in game_assets_list and matched by game_asset_reload.
	URI string
	// Bytes returns the asset's current estimated memory footprint in bytes (optional).
	Bytes func() int64
	// Frames returns the current frame count for atlas-like assets (optional).
	Frames func() int
	// Reload reloads the asset in place (optional).
	Reload func(ctx context.Context) error
}

// AssetEntry describes one asset within an asset group returned by game_assets_list.
type AssetEntry struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	URI      string `json:"uri,omitempty"`
	ImageURI string `json:"image_uri,omitempty"`
	Loaded   bool   `json:"loaded"`
	Bytes    int64  `json:"bytes"`
	Frames   int    `json:"frames,omitempty"`
}

// AssetGroupSummary describes one asset group and its estimated memory usage returned by game_assets_list.
type AssetGroupSummary struct {
	Name   string       `json:"name"`
	Source string       `json:"source"`
	State  string       `json:"state"`
	Loaded int          `json:"loaded"`
	Total  int          `json:"total"`
	Bytes  int64        `json:"bytes"`
	Error  string       `json:"error,omitempty"`
	Assets []AssetEntry `json:"assets"`
}

// AssetsListResult is the JSON result of game_assets_list.
type AssetsListResult struct {
	Revision   int                 `json:"revision,omitempty"`
	GroupCount int                 `json:"group_count"`
	AssetCount int                 `json:"asset_count"`
	TotalBytes int64               `json:"total_bytes"`
	Groups     []AssetGroupSummary `json:"groups"`
}

// ReloadedItem describes one asset touched during a reload operation.
type ReloadedItem struct {
	Key    string `json:"key"`
	Group  string `json:"group,omitempty"`
	Kind   string `json:"kind,omitempty"`
	URI    string `json:"uri,omitempty"`
	Bytes  int64  `json:"bytes"`
	Frames int    `json:"frames,omitempty"`
	// Skipped says why the asset was left unchanged without an error, such as a sound or an image with no file behind it.
	Skipped string `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
}

// AssetReloadResult is the JSON result of game_asset_reload.
type AssetReloadResult struct {
	Reloaded   bool           `json:"reloaded"`
	Key        string         `json:"key,omitempty"`
	Group      string         `json:"group,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Bytes      int64          `json:"bytes"`
	DurationMS float64        `json:"duration_ms"`
	Revision   int            `json:"revision,omitempty"`
	Items      []ReloadedItem `json:"items,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// AssetsReloadGroupResult is the JSON result of game_assets_reload_group.
type AssetsReloadGroupResult struct {
	Group      string         `json:"group"`
	Reloaded   bool           `json:"reloaded"`
	Count      int            `json:"count"`
	Failed     int            `json:"failed,omitempty"`
	Skipped    int            `json:"skipped,omitempty"`
	Bytes      int64          `json:"bytes"`
	DurationMS float64        `json:"duration_ms"`
	Revision   int            `json:"revision,omitempty"`
	Items      []ReloadedItem `json:"items"`
	Error      string         `json:"error,omitempty"`
}

// Tool names for debug console and tunable tools registered by Bridge.
const (
	// ToolTunablesList lists registered tunables on the debug console with values, defaults and bounds.
	ToolTunablesList = "game_tunables_list"
	// ToolTunableGet reads one registered tunable's current value and metadata by name.
	ToolTunableGet = "game_tunable_get"
	// ToolTunableSet updates one registered tunable's value with type and range checking.
	ToolTunableSet = "game_tunable_set"
	// ToolConsoleCommandsList lists built-in and custom commands registered on the debug console.
	ToolConsoleCommandsList = "game_console_commands_list"
	// ToolConsoleExec runs a command string through the debug console and returns its output.
	ToolConsoleExec = "game_console_exec"
)

// TunableResult describes one registered tunable variable, as game_tunables_list and game_tunable_get return it. It is gamedebug.TunableInfo in JSON form, with a non-finite float bound written as "NaN", "+Inf" or "-Inf".
type TunableResult struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Value   any    `json:"value"`
	Default any    `json:"default"`
	Min     any    `json:"min,omitempty"`
	Max     any    `json:"max,omitempty"`
}

// TunablesListResult is the JSON result of game_tunables_list.
type TunablesListResult struct {
	Total    int             `json:"total"`
	Tunables []TunableResult `json:"tunables"`
}

// TunableSetResult is the JSON result of game_tunable_set.
type TunableSetResult struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	OldValue any    `json:"old_value"`
	Value    any    `json:"value"`
	Default  any    `json:"default"`
	Min      any    `json:"min,omitempty"`
	Max      any    `json:"max,omitempty"`
	Clamped  bool   `json:"clamped,omitempty"`
}

// ConsoleCommandInfo describes one debug console command returned by game_console_commands_list.
type ConsoleCommandInfo struct {
	Name    string `json:"name"`
	Help    string `json:"help,omitempty"`
	Builtin bool   `json:"builtin"`
}

// ConsoleCommandsListResult is the JSON result of game_console_commands_list.
type ConsoleCommandsListResult struct {
	Total    int                  `json:"total"`
	Commands []ConsoleCommandInfo `json:"commands"`
}

// ConsoleExecResult is the JSON result of game_console_exec.
type ConsoleExecResult struct {
	Command string   `json:"command"`
	OK      bool     `json:"ok"`
	Output  string   `json:"output"`
	Lines   []string `json:"lines"`
	Error   string   `json:"error,omitempty"`
}

// Tool names for object mutation registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolPrefabsList lists registered prefabs available to game_entity_spawn.
	ToolPrefabsList = "game_prefabs_list"
	// ToolEntitySpawn spawns a registered prefab or an empty entity with optional parent, position and component overrides.
	ToolEntitySpawn = "game_entity_spawn"
	// ToolEntityDestroy destroys a live entity by stable reference with an optional hierarchy child policy.
	ToolEntityDestroy = "game_entity_destroy"
	// ToolComponentSet sets or patches one component's value on a live entity.
	ToolComponentSet = "game_component_set"
	// ToolComponentRemove removes one component from a live entity.
	ToolComponentRemove = "game_component_remove"
)

var (
	// ErrEmptyPrefabName reports registering a prefab with an empty name.
	ErrEmptyPrefabName = errors.New("mcp: empty prefab name")
	// ErrDuplicatePrefab reports registering a prefab name that is already registered on the Bridge.
	ErrDuplicatePrefab = errors.New("mcp: duplicate prefab registration")
)

// PrefabSpawner spawns a live entity into w with optional override parameters from game_entity_spawn.
type PrefabSpawner func(w *entities.World, overrides map[string]any) (entities.Entity, error)

// PrefabInfo describes one registered prefab returned by game_prefabs_list.
type PrefabInfo struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// PrefabsListResult is the JSON result of game_prefabs_list.
type PrefabsListResult struct {
	Prefabs []PrefabInfo `json:"prefabs"`
}

// EntitySpawnResult is the JSON result of game_entity_spawn.
type EntitySpawnResult struct {
	Ref        string                     `json:"ref"`
	Index      uint32                     `json:"index"`
	Generation uint32                     `json:"generation"`
	Prefab     string                     `json:"prefab,omitempty"`
	Name       string                     `json:"name,omitempty"`
	Layer      string                     `json:"layer,omitempty"`
	Tags       []string                   `json:"tags,omitempty"`
	Parent     string                     `json:"parent,omitempty"`
	Children   []string                   `json:"children,omitempty"`
	Components map[string]json.RawMessage `json:"components"`
}

// EntityDestroyResult is the JSON result of game_entity_destroy.
type EntityDestroyResult struct {
	Ref       string `json:"ref"`
	Policy    string `json:"policy"`
	Destroyed int    `json:"destroyed"`
}

// ComponentSetResult is the JSON result of game_component_set.
type ComponentSetResult struct {
	Ref       string          `json:"ref"`
	Component string          `json:"component"`
	Value     json.RawMessage `json:"value"`
	// ReadError is set when the write succeeded but reading the component back failed; Value is then null.
	ReadError string `json:"read_error,omitempty"`
}

// ComponentRemoveResult is the JSON result of game_component_remove.
type ComponentRemoveResult struct {
	Ref       string `json:"ref"`
	Component string `json:"component"`
	Removed   bool   `json:"removed"`
}

// Input injection tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolInputAction injects a press, release, tap, or analog value for a named input action.
	ToolInputAction = "game_input_action"
	// ToolInputAxis injects or clears one or more analog axis values in [-1, 1].
	ToolInputAxis = "game_input_axis"
	// ToolInputPointer injects a pointer press, release, move, or click in game (or world) coordinates mapped through the viewport.
	ToolInputPointer = "game_input_pointer"
	// ToolInputActionsList lists configured actions and axes along with their current step state.
	ToolInputActionsList = "game_input_actions_list"
)

// PointerAction identifies the kind of pointer event delivered to Config.OnPointer.
type PointerAction string

const (
	// PointerPress reports a pointer button press.
	PointerPress PointerAction = "press"
	// PointerRelease reports a pointer button release.
	PointerRelease PointerAction = "release"
	// PointerMove reports pointer movement.
	PointerMove PointerAction = "move"
)

// PointerEvent describes a pointer event injected through game_input_pointer after viewport mapping and scene hit testing.
type PointerEvent struct {
	// Action is PointerPress, PointerRelease, or PointerMove. A "click" tool call emits PointerPress followed by PointerRelease.
	Action PointerAction
	// Button is the mouse button for the event (MouseButtonLeft, MouseButtonRight, MouseButtonMiddle, or MouseButtonNone when hovering).
	Button core.MouseButton
	// GamePoint is the event position in virtual game canvas coordinates.
	GamePoint core.Point
	// ViewPoint is GamePoint mapped through the configured screen.Viewport into view coordinates (equal to GamePoint when no viewport is configured).
	ViewPoint core.Point
	// WorldPoint is GamePoint converted into world coordinates through the active scene's Camera when present, or the supplied world point when space="world".
	WorldPoint core.Point
	// HasWorldPoint reports whether WorldPoint is populated.
	HasWorldPoint bool
	// InViewport reports whether ViewPoint lies inside the visible viewport area (true when no viewport is configured).
	InViewport bool
	// Hit is the topmost hit returned by the active scene's HitTest(GamePoint) when InViewport is true, or nil if nothing was hit.
	Hit *scene.HitResult
	// Dispatched reports whether Scene.DispatchPress invoked a sprite or drawable OnPress callback for this event.
	Dispatched bool
}

// InputActionResult is the JSON result of game_input_action.
type InputActionResult struct {
	Name         string   `json:"name"`
	Mode         string   `json:"mode"`
	Value        *float64 `json:"value,omitempty"`
	Pressed      bool     `json:"pressed"`
	JustPressed  bool     `json:"just_pressed,omitempty"`
	JustReleased bool     `json:"just_released,omitempty"`
	Axis         float64  `json:"axis,omitempty"`
}

// InputAxisResult is the JSON result of game_input_axis.
type InputAxisResult struct {
	Axes    map[string]float64 `json:"axes"`
	Cleared []string           `json:"cleared,omitempty"`
}

// InputPointerResult is the JSON result of game_input_pointer.
type InputPointerResult struct {
	Action           string   `json:"action"`
	Space            string   `json:"space"`
	Button           string   `json:"button"`
	GameX            float32  `json:"game_x"`
	GameY            float32  `json:"game_y"`
	ViewX            float32  `json:"view_x"`
	ViewY            float32  `json:"view_y"`
	WorldX           *float32 `json:"world_x,omitempty"`
	WorldY           *float32 `json:"world_y,omitempty"`
	InViewport       bool     `json:"in_viewport"`
	Dispatched       bool     `json:"dispatched,omitempty"`
	Hit              bool     `json:"hit"`
	HitLayer         string   `json:"hit_layer,omitempty"`
	HitSpace         string   `json:"hit_space,omitempty"`
	HitKind          string   `json:"hit_kind,omitempty"`
	HitFrame         string   `json:"hit_frame,omitempty"`
	HitBatchIndex    *int     `json:"hit_batch_index,omitempty"`
	HitSpriteIndex   *int     `json:"hit_sprite_index,omitempty"`
	HitDrawableIndex *int     `json:"hit_drawable_index,omitempty"`
	HitX             *float32 `json:"hit_x,omitempty"`
	HitY             *float32 `json:"hit_y,omitempty"`
}

// InputActionInfo describes one action entry returned by game_input_actions_list.
type InputActionInfo struct {
	Name         string `json:"name"`
	Pressed      bool   `json:"pressed"`
	JustPressed  bool   `json:"just_pressed,omitempty"`
	JustReleased bool   `json:"just_released,omitempty"`
	BindingCount int    `json:"binding_count,omitempty"`
}

// InputAxisInfo describes one axis entry returned by game_input_actions_list.
type InputAxisInfo struct {
	Name     string  `json:"name"`
	Value    float64 `json:"value"`
	Negative string  `json:"negative,omitempty"`
	Positive string  `json:"positive,omitempty"`
}

// InputActionsListResult is the JSON result of game_input_actions_list.
type InputActionsListResult struct {
	Configured bool              `json:"configured"`
	Actions    []InputActionInfo `json:"actions"`
	Axes       []InputAxisInfo   `json:"axes"`
}

// ToolLogRead reads recent log lines from the Bridge's bounded slog ring buffer
// together with the last panic recorded by pkg/tooling/gamedebug.
const ToolLogRead = "game_log_read"

const (
	// DefaultLogCapacity is the default ring buffer capacity for LogBuffer.
	DefaultLogCapacity = 512
	// MaxLogCapacity is the upper bound for LogBuffer ring capacity.
	MaxLogCapacity = 16384
	// DefaultLogLineBytes is the default byte limit for each captured log message.
	DefaultLogLineBytes = 4096
	// DefaultLogReadLimit is the default number of entries returned by game_log_read when limit is omitted.
	DefaultLogReadLimit = 100
	// MaxLogReadLimit is the maximum number of entries returned by a single game_log_read call.
	MaxLogReadLimit = 1000
)

// LogConfig configures bounded slog capture and panic reporting for game_log_read.
// Set Config.Log = &mcp.LogConfig{} to install a tee slog.Handler around slog.Default() while the Bridge is attached (restoring the previous default logger on Detach). Output of the standard log package (log.Print and friends) keeps its previous destination and is not captured.
type LogConfig struct {
	// Buffer is an optional pre-created LogBuffer. When nil, the Bridge creates one using Capacity, MinLevel and MaxLineBytes.
	Buffer *LogBuffer
	// Capacity is the maximum number of log entries retained in the ring buffer when Buffer is nil (default DefaultLogCapacity, capped at MaxLogCapacity).
	Capacity int
	// MinLevel is the minimum slog.Level recorded into the ring buffer when Buffer is nil (default slog.LevelDebug).
	MinLevel slog.Leveler
	// MaxLineBytes bounds the byte length of each captured log message when Buffer is nil (default DefaultLogLineBytes).
	MaxLineBytes int
	// NoDefault prevents Attach from wrapping slog.Default() when Buffer is nil. Use Bridge.LogBuffer() to wire the handler into a custom *slog.Logger instead.
	NoDefault bool
	// InstallDefault wraps slog.Default() into Buffer on Attach even when Buffer is pre-created.
	InstallDefault bool
	// LastPanic optionally overrides gamedebug.LastPanic for reporting the last recovered panic in game_log_read.
	LastPanic func() (gamedebug.PanicRecord, bool)
}

// LogBufferOptions configures a standalone LogBuffer created with NewLogBuffer.
type LogBufferOptions struct {
	// Capacity is the maximum number of entries retained in the ring buffer (default DefaultLogCapacity, capped at MaxLogCapacity).
	Capacity int
	// MinLevel is the minimum slog.Level recorded into the ring buffer (default slog.LevelDebug).
	MinLevel slog.Leveler
	// MaxLineBytes bounds each captured message's length in bytes (default DefaultLogLineBytes).
	MaxLineBytes int
	// Next is an optional downstream slog.Handler that also receives every log record (tee).
	Next slog.Handler
}

// LogEntry is one structured log record stored in LogBuffer and returned by game_log_read.
type LogEntry struct {
	// Seq is the monotonically increasing 1-based cursor sequence assigned to this entry.
	Seq uint64 `json:"seq"`
	// Time is the UTC timestamp of the log record.
	Time time.Time `json:"time"`
	// Level is the slog level name (such as "DEBUG", "INFO", "WARN", "ERROR").
	Level string `json:"level"`
	// LevelNum is the numeric slog.Level value.
	LevelNum int `json:"level_num"`
	// Message is the log message (bounded to MaxLineBytes).
	Message string `json:"message"`
	// Attrs holds flattened structured attributes when present.
	Attrs map[string]any `json:"attrs,omitempty"`
	// Source holds "file:line" when the slog record carried a program counter.
	Source string `json:"source,omitempty"`
}

// LogReadOptions filters entries returned by LogBuffer.Read.
type LogReadOptions struct {
	// Since returns only entries with Seq > Since. When 0, returns the latest Limit matching entries; when > 0, returns the earliest Limit matching entries after Since so callers can resume without gaps.
	Since uint64
	// MinLevel filters entries to LevelNum >= int(MinLevel) when HasMinLevel is true.
	MinLevel    slog.Level
	HasMinLevel bool
	// Contains filters entries case-insensitively across Message, Source and Attrs.
	Contains string
	// Limit bounds the number of returned entries (default DefaultLogReadLimit, capped at MaxLogReadLimit).
	Limit int
}

// LogReadResult is the JSON result of game_log_read and LogBuffer.Read.
type LogReadResult struct {
	Configured bool                   `json:"configured"`
	Entries    []LogEntry             `json:"entries"`
	Returned   int                    `json:"returned"`
	NextCursor uint64                 `json:"next_cursor"`
	OldestSeq  uint64                 `json:"oldest_seq,omitempty"`
	LatestSeq  uint64                 `json:"latest_seq,omitempty"`
	Capacity   int                    `json:"capacity,omitempty"`
	Buffered   int                    `json:"buffered,omitempty"`
	Dropped    uint64                 `json:"dropped,omitempty"`
	Missed     uint64                 `json:"missed,omitempty"`
	HasMore    bool                   `json:"has_more,omitempty"`
	Truncated  bool                   `json:"truncated,omitempty"`
	LastPanic  *gamedebug.PanicRecord `json:"last_panic,omitempty"`
}

// Loop-control tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolLoopStatus reports the game loop's current paused state, time scale, step rate, step count and simulated game time.
	ToolLoopStatus = "game_loop_status"
	// ToolLoopPause pauses the game loop's fixed updates without accumulating a catch-up backlog.
	ToolLoopPause = "game_loop_pause"
	// ToolLoopResume resumes a paused game loop.
	ToolLoopResume = "game_loop_resume"
	// ToolLoopStep synchronously advances the game loop by a requested number of fixed updates.
	ToolLoopStep = "game_loop_step"
	// ToolLoopTimeScale sets the game loop's simulation time scale.
	ToolLoopTimeScale = "game_loop_time_scale"
	// ToolLoopSeed sets the game's deterministic random seed.
	ToolLoopSeed = "game_loop_seed"
)

// MaxLoopSteps is the maximum number of fixed updates a single game_loop_step call may advance.
const MaxLoopSteps = 3600

// LoopStatusResult is the JSON result of game_loop_status, game_loop_pause,
// game_loop_resume and game_loop_time_scale.
type LoopStatusResult struct {
	Paused          bool    `json:"paused"`
	TimeScale       float64 `json:"time_scale"`
	StepSeconds     float64 `json:"step_seconds"`
	StepHz          int     `json:"step_hz"`
	Steps           uint64  `json:"steps"`
	GameTimeSeconds float64 `json:"game_time_seconds"`
	SeedConfigured  bool    `json:"seed_configured"`
}

// LoopStepResult is the JSON result of game_loop_step.
type LoopStepResult struct {
	StepsAdvanced   int     `json:"steps_advanced"`
	TotalSteps      uint64  `json:"total_steps"`
	GameTimeSeconds float64 `json:"game_time_seconds"`
	DeltaSeconds    float64 `json:"delta_seconds"`
	Paused          bool    `json:"paused"`
}

// LoopSeedResult is the JSON result of game_loop_seed.
type LoopSeedResult struct {
	Seed uint64 `json:"seed"`
}

// Movie capture tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolMovieStart starts deterministic fixed-rate movie frame capture via gamedebug.StartMovie.
	ToolMovieStart = "game_movie_start"
	// ToolMovieStop stops the active movie recording and returns the written movie.yaml summary.
	ToolMovieStop = "game_movie_stop"
)

var (
	// ErrMovieAlreadyRecording reports calling game_movie_start while another movie recording is active.
	ErrMovieAlreadyRecording = errors.New("mcp: movie recording is already in progress")
	// ErrMovieNotRecording reports calling game_movie_stop when no movie recording is active.
	ErrMovieNotRecording = errors.New("mcp: no movie recording in progress")
)

// MovieStartResult is the JSON result of game_movie_start.
type MovieStartResult struct {
	Recording     bool   `json:"recording"`
	Dir           string `json:"dir"`
	FPS           int    `json:"fps"`
	Rate          int    `json:"rate"`
	StepsPerFrame int    `json:"steps_per_frame"`
	TargetFrames  int    `json:"target_frames,omitempty"`
	Seed          uint64 `json:"seed,omitempty"`
	Replay        string `json:"replay,omitempty"`
	Audio         string `json:"audio"`
}

// MovieStopResult is the JSON result of game_movie_stop.
type MovieStopResult struct {
	Stopped         bool   `json:"stopped"`
	Dir             string `json:"dir"`
	ManifestPath    string `json:"manifest_path"`
	FPS             int    `json:"fps"`
	Rate            int    `json:"rate"`
	Frames          int    `json:"frames"`
	Steps           int    `json:"steps"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	Seed            uint64 `json:"seed,omitempty"`
	Replay          string `json:"replay,omitempty"`
	Audio           string `json:"audio"`
	AudioSampleRate int    `json:"audio_sample_rate,omitempty"`
	AudioChannels   int    `json:"audio_channels,omitempty"`
}

// Performance readout tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolPerfReadout reads startup and live frame timing, draw statistics, allocation/GC telemetry, named monitor latest values, and optional frame history or profiler zones.
	ToolPerfReadout = "game_perf_readout"
	// ToolPerfZones lists named profiler timing zones sorted by recent cost.
	ToolPerfZones = "game_perf_zones"
	// ToolPerfMonitor returns the sampled history and summary statistics for one named runtime monitor.
	ToolPerfMonitor = "game_perf_monitor"
	// ToolPerfReset resets accumulated overlay frame stats, profiler zones, GC monitor history, and named monitor samples.
	ToolPerfReset = "game_perf_reset"
	// ToolPerfFrameSpans returns nested CPU timing scopes and aligned GPU render passes for a single recorded frame (latest, slowest spike, or explicit frame index).
	ToolPerfFrameSpans = "game_perf_frame_spans"
	// ToolPerfMemoryAssets returns a sortable, filterable per-asset memory breakdown from gamedebug.MemoryTracker.
	ToolPerfMemoryAssets = "game_perf_memory_assets"
)

// AI and network live inspection tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolAISnapshot returns live registered Behavior Trees (active node path, statuses, blackboard entries) and State Machines (current state and transition history).
	ToolAISnapshot = "game_ai_snapshot"
	// ToolNetSnapshot returns live peer RTT/jitter/loss/bandwidth, channel throughput, inbox stats, recent packets, and replication metrics.
	ToolNetSnapshot = "game_net_snapshot"
)

// PerfSources reports which telemetry providers contributed to a performance readout.
type PerfSources struct {
	Overlay   bool `json:"overlay"`
	Profiler  bool `json:"profiler"`
	GC        bool `json:"gc"`
	Memory    bool `json:"memory"`
	DrawStats bool `json:"draw_stats"`
	Render3D  bool `json:"render3d"`
	Monitors  bool `json:"monitors"`
	GPUTiming bool `json:"gpu_timing"`
}

// PerfFrameSample is one chronological frame timing entry from the debug overlay's ring buffer.
type PerfFrameSample struct {
	FrameMs  float64 `json:"frame_ms"`
	UpdateMs float64 `json:"update_ms"`
	DrawMs   float64 `json:"draw_ms"`
	GPUMs    float64 `json:"gpu_ms,omitempty"`
	GCHitch  bool    `json:"gc_hitch,omitempty"`
	Cause    string  `json:"cause,omitempty"`
}

// PerfPassTime reports one render pass's measured GPU execution duration in milliseconds.
type PerfPassTime struct {
	Label      string  `json:"label"`
	DurationMs float64 `json:"duration_ms"`
	Frame      uint64  `json:"frame,omitempty"`
}

// PerfZoneInfo summarizes one named timing scope from gamedebug.Profiler.
type PerfZoneInfo struct {
	Name   string  `json:"name"`
	LastMs float64 `json:"last_ms"`
	AvgMs  float64 `json:"avg_ms"`
	MaxMs  float64 `json:"max_ms"`
	Calls  int     `json:"calls"`
}

// PerfRender3DStats is a 3D renderer's per-frame statistics in snake_case JSON form,
// mirroring render3d.RenderStats (including optional GPU pass timings) without
// requiring game/mcp to link game/render3d.
type PerfRender3DStats struct {
	TotalItems       int            `json:"total_items"`
	CulledItems      int            `json:"culled_items"`
	Occluded         int            `json:"occluded"`
	VisibleItems     int            `json:"visible_items"`
	OpaqueDraws      int            `json:"opaque_draws"`
	TransparentDraws int            `json:"transparent_draws"`
	InstancedBatches int            `json:"instanced_batches"`
	TotalDrawCalls   int            `json:"total_draw_calls"`
	Triangles        uint64         `json:"triangles"`
	Vertices         uint64         `json:"vertices"`
	MaterialSwitches int            `json:"material_switches"`
	PipelineSwitches int            `json:"pipeline_switches"`
	TextureBytes     uint64         `json:"texture_bytes"`
	BufferBytes      uint64         `json:"buffer_bytes"`
	GPUMs            float64        `json:"gpu_ms,omitempty"`
	Passes           []PerfPassTime `json:"passes,omitempty"`
	Particles        int            `json:"particles,omitempty"`
	GPUParticles     int            `json:"gpu_particles,omitempty"`
	// DepthPrepassDraws, DepthPrepassTriangles and DepthPrepassVertices are the share of the totals that an SSAO depth prepass re-submits.
	DepthPrepassDraws     int    `json:"depth_prepass_draws,omitempty"`
	DepthPrepassTriangles uint64 `json:"depth_prepass_triangles,omitempty"`
	DepthPrepassVertices  uint64 `json:"depth_prepass_vertices,omitempty"`
}

// PerfMemoryGroup summarizes tracked asset memory for one gamedebug.MemoryTracker group.
type PerfMemoryGroup struct {
	Group      string           `json:"group"`
	TotalBytes int64            `json:"total_bytes"`
	Budget     int64            `json:"budget,omitempty"`
	OverBudget bool             `json:"over_budget,omitempty"`
	Count      int              `json:"count"`
	ByKind     map[string]int64 `json:"by_kind,omitempty"`
}

// PerfMemorySummary summarizes tracked asset memory from a gamedebug.MemoryTracker.
type PerfMemorySummary struct {
	TotalBytes  int64             `json:"total_bytes"`
	TotalBudget int64             `json:"total_budget,omitempty"`
	OverBudget  bool              `json:"over_budget,omitempty"`
	Groups      []PerfMemoryGroup `json:"groups"`
}

// PerfMonitorValue summarizes one named runtime monitor's latest sample in game_perf_readout.
type PerfMonitorValue struct {
	Name        string  `json:"name"`
	Unit        string  `json:"unit,omitempty"`
	Value       float64 `json:"value"`
	SampleCount int     `json:"sample_count"`
}

// PerfMonitorResult is the JSON result of game_perf_monitor.
type PerfMonitorResult struct {
	Name         string    `json:"name"`
	Unit         string    `json:"unit,omitempty"`
	Latest       float64   `json:"latest"`
	Min          float64   `json:"min"`
	Max          float64   `json:"max"`
	Avg          float64   `json:"avg"`
	TotalSamples int       `json:"total_samples"`
	Samples      []float64 `json:"samples"`
}

// PerfReadoutResult is the JSON result of game_perf_readout.
type PerfReadoutResult struct {
	FPS            float64 `json:"fps"`
	FrameMs        float64 `json:"frame_ms"`
	UpdateMs       float64 `json:"update_ms"`
	DrawMs         float64 `json:"draw_ms"`
	GPUMs          float64 `json:"gpu_ms,omitempty"`
	SampleCount    int     `json:"sample_count"`
	LatestFrameMs  float64 `json:"latest_frame_ms"`
	LatestUpdateMs float64 `json:"latest_update_ms"`
	LatestDrawMs   float64 `json:"latest_draw_ms"`
	LatestGPUMs    float64 `json:"latest_gpu_ms,omitempty"`
	MinFrameMs     float64 `json:"min_frame_ms"`
	MaxFrameMs     float64 `json:"max_frame_ms"`
	P50FrameMs     float64 `json:"p50_frame_ms"`
	P95FrameMs     float64 `json:"p95_frame_ms"`
	P99FrameMs     float64 `json:"p99_frame_ms"`

	DrawCalls  int            `json:"draw_calls"`
	Sprites    int            `json:"sprites"`
	Batches    int            `json:"batches"`
	Triangles  uint64         `json:"triangles"`
	Vertices   uint64         `json:"vertices"`
	DrawBreaks map[string]int `json:"draw_breaks,omitempty"`

	AllocsPerFrame      float64 `json:"allocs_per_frame"`
	AllocBytesPerFrame  float64 `json:"alloc_bytes_per_frame"`
	LastFrameAllocs     uint64  `json:"last_frame_allocs"`
	LastFrameAllocBytes uint64  `json:"last_frame_alloc_bytes"`
	HeapBytes           uint64  `json:"heap_bytes"`
	GCCount             uint64  `json:"gc_count"`
	GCLastPauseMs       float64 `json:"gc_last_pause_ms"`
	GCMaxPauseMs        float64 `json:"gc_max_pause_ms"`
	GCRecentHitches     int     `json:"gc_recent_hitches"`

	Render3D    *PerfRender3DStats `json:"render3d,omitempty"`
	AssetMemory *PerfMemorySummary `json:"asset_memory,omitempty"`
	Monitors    []PerfMonitorValue `json:"monitors,omitempty"`
	History     []PerfFrameSample  `json:"history,omitempty"`
	Zones       []PerfZoneInfo     `json:"zones,omitempty"`
	Sources     PerfSources        `json:"sources"`
	Startup     *PerfStartup       `json:"startup,omitempty"`
}

// PerfStartup lists startup milestones in milliseconds. On the web, Origin is "navigation" and timings include Wasm download and compilation from performance.timeOrigin (with GoInitMs marking Go package initialization); on native targets, Origin is "go_init". An unset milestone is omitted.
type PerfStartup struct {
	Origin           string   `json:"origin,omitempty"`
	GoInitMs         *float64 `json:"go_init_ms,omitempty"`
	FirstUpdateMs    *float64 `json:"first_update_ms,omitempty"`
	FirstDrawMs      *float64 `json:"first_draw_ms,omitempty"`
	PlayableMs       *float64 `json:"playable_ms,omitempty"`
	FirstGroupName   string   `json:"first_group_name,omitempty"`
	FirstGroupLoadMs *float64 `json:"first_group_load_ms,omitempty"`
}

// PerfZonesResult is the JSON result of game_perf_zones.
type PerfZonesResult struct {
	Recording      bool           `json:"recording"`
	RecordedFrames int            `json:"recorded_frames"`
	Total          int            `json:"total"`
	Zones          []PerfZoneInfo `json:"zones"`
}

// PerfResetResult is the JSON result of game_perf_reset.
type PerfResetResult struct {
	ResetFrameStats bool `json:"reset_frame_stats"`
	ResetProfiler   bool `json:"reset_profiler"`
	ResetGC         bool `json:"reset_gc"`
	ResetDrawStats  bool `json:"reset_draw_stats"`
	ResetMonitors   bool `json:"reset_monitors"`
}

// PerfFrameCPUSpan describes one nested CPU timing scope in game_perf_frame_spans.
type PerfFrameCPUSpan struct {
	Name       string  `json:"name"`
	Depth      int     `json:"depth"`
	StartMs    float64 `json:"start_ms"`
	DurationMs float64 `json:"duration_ms"`
	SelfMs     float64 `json:"self_ms"`
	StartNs    int64   `json:"start_ns"`
	DurationNs int64   `json:"duration_ns"`
	SelfNs     int64   `json:"self_ns"`
	Frame      int     `json:"frame"`
}

// PerfFrameGPUPassSpan describes one GPU render pass timing span in game_perf_frame_spans.
type PerfFrameGPUPassSpan struct {
	Name       string  `json:"name"`
	StartMs    float64 `json:"start_ms"`
	DurationMs float64 `json:"duration_ms"`
	StartNs    int64   `json:"start_ns"`
	DurationNs int64   `json:"duration_ns"`
	DrawCalls  int     `json:"draw_calls,omitempty"`
	Frame      int     `json:"frame"`
}

// PerfFrameSpanSummary identifies one profiled frame retained by gamedebug.Profiler.
type PerfFrameSpanSummary struct {
	Frame        int     `json:"frame"`
	DurationMs   float64 `json:"duration_ms"`
	DurationNs   int64   `json:"duration_ns"`
	CPUSpanCount int     `json:"cpu_span_count"`
	GPUPassCount int     `json:"gpu_pass_count"`
}

// PerfFrameSpansResult is the JSON result of game_perf_frame_spans.
type PerfFrameSpansResult struct {
	Configured      bool                   `json:"configured"`
	Mode            string                 `json:"mode"`
	Frame           int                    `json:"frame"`
	TotalDurationMs float64                `json:"total_duration_ms"`
	TotalDurationNs int64                  `json:"total_duration_ns"`
	CPUSpans        []PerfFrameCPUSpan     `json:"cpu_spans"`
	GPUPasses       []PerfFrameGPUPassSpan `json:"gpu_passes"`
	AvailableFrames []PerfFrameSpanSummary `json:"available_frames"`
}

// PerfMemoryAsset describes one named asset returned by game_perf_memory_assets.
type PerfMemoryAsset struct {
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`
	Domain string  `json:"domain"`
	Bytes  int64   `json:"bytes"`
	Share  float64 `json:"share_pct"`
}

// PerfMemoryAssetsResult is the JSON result of game_perf_memory_assets.
type PerfMemoryAssetsResult struct {
	Configured    bool              `json:"configured"`
	TotalBytes    int64             `json:"total_bytes"`
	TotalBudget   int64             `json:"total_budget,omitempty"`
	OverBudget    bool              `json:"over_budget,omitempty"`
	VRAMBytes     int64             `json:"vram_bytes"`
	RAMBytes      int64             `json:"ram_bytes"`
	MatchedBytes  int64             `json:"matched_bytes"`
	TotalAssets   int               `json:"total_assets"`
	MatchedAssets int               `json:"matched_assets"`
	Sort          string            `json:"sort"`
	Desc          bool              `json:"desc"`
	Assets        []PerfMemoryAsset `json:"assets"`
}

// AIBTNodeInfo describes one behavior tree node in game_ai_snapshot.
type AIBTNodeInfo struct {
	Path   string `json:"path"`
	Depth  int    `json:"depth"`
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Ticked bool   `json:"ticked"`
	Active bool   `json:"active"`
}

// AIBlackboardEntryInfo describes one blackboard key/value pair in game_ai_snapshot.
type AIBlackboardEntryInfo struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// AITransitionInfo describes one recorded state machine transition in game_ai_snapshot.
type AITransitionInfo struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Step       uint64 `json:"step"`
	Transition string `json:"transition,omitempty"`
}

// AIMachineInfo describes one state machine's current state and transition history in game_ai_snapshot.
type AIMachineInfo struct {
	Current       string             `json:"current"`
	Previous      string             `json:"previous,omitempty"`
	HasPrevious   bool               `json:"has_previous,omitempty"`
	Step          uint64             `json:"step"`
	TimeInStateMs float64            `json:"time_in_state_ms"`
	History       []AITransitionInfo `json:"history"`
}

// AIAgentSnapshot describes one agent's behavior tree, state machine, and blackboard state in game_ai_snapshot.
type AIAgentSnapshot struct {
	Agent      string                  `json:"agent"`
	ActivePath []string                `json:"active_path"`
	Tree       []AIBTNodeInfo          `json:"tree,omitempty"`
	Machine    *AIMachineInfo          `json:"machine,omitempty"`
	Blackboard []AIBlackboardEntryInfo `json:"blackboard,omitempty"`
}

// AISnapshotResult is the JSON result of game_ai_snapshot.
type AISnapshotResult struct {
	Configured bool              `json:"configured"`
	Agents     []AIAgentSnapshot `json:"agents"`
}

// NetInboxInfo describes transport inbox queue counts and drop/refusal counters in game_net_snapshot.
type NetInboxInfo struct {
	Unreliable           int    `json:"unreliable"`
	Reliable             int    `json:"reliable"`
	UnreliableDropped    uint64 `json:"unreliable_dropped"`
	ReliableRefused      uint64 `json:"reliable_refused"`
	ReliableWarnings     uint64 `json:"reliable_warnings"`
	ReliableBacklog      bool   `json:"reliable_backlog"`
	DecompressionRefused uint64 `json:"decompression_refused"`
}

// NetChannelInfo describes throughput rates on one transport channel in game_net_snapshot.
type NetChannelInfo struct {
	Channel           string  `json:"channel"`
	BytesPerSec       float64 `json:"bytes_per_sec"`
	PacketsPerSec     float64 `json:"packets_per_sec"`
	SendBytesPerSec   float64 `json:"send_bytes_per_sec"`
	RecvBytesPerSec   float64 `json:"recv_bytes_per_sec"`
	SendPacketsPerSec float64 `json:"send_packets_per_sec"`
	RecvPacketsPerSec float64 `json:"recv_packets_per_sec"`
}

// NetPeerInfo describes one peer's live link and throughput metrics in game_net_snapshot.
type NetPeerInfo struct {
	ID              uint32  `json:"id"`
	Label           string  `json:"label"`
	State           string  `json:"state"`
	BytesPerSec     float64 `json:"bytes_per_sec"`
	PacketsPerSec   float64 `json:"packets_per_sec"`
	TxBytesPerSec   float64 `json:"tx_bytes_per_sec"`
	RxBytesPerSec   float64 `json:"rx_bytes_per_sec"`
	TxPacketsPerSec float64 `json:"tx_packets_per_sec"`
	RxPacketsPerSec float64 `json:"rx_packets_per_sec"`
	HasLink         bool    `json:"has_link"`
	RTTMs           float64 `json:"rtt_ms"`
	JitterMs        float64 `json:"jitter_ms"`
	LossPct         float64 `json:"loss_pct"`
	BytesSent       uint64  `json:"bytes_sent,omitempty"`
	BytesRecv       uint64  `json:"bytes_recv,omitempty"`
	PacketsSent     uint64  `json:"packets_sent,omitempty"`
	PacketsRecv     uint64  `json:"packets_recv,omitempty"`
	SendRate        int64   `json:"send_rate,omitempty"`
	QueuedBytes     int64   `json:"queued_bytes,omitempty"`
	DrainTimeMs     float64 `json:"drain_time_ms,omitempty"`
}

// NetRecentMessageInfo describes one recently sent or received decoded packet in game_net_snapshot.
type NetRecentMessageInfo struct {
	Dir     string `json:"dir"`
	Peer    uint32 `json:"peer"`
	Channel string `json:"channel"`
	Type    string `json:"type"`
	Bytes   int    `json:"bytes"`
}

// NetReplicationInfo describes replication counters and bandwidth in game_net_snapshot.
type NetReplicationInfo struct {
	Entities          int     `json:"entities,omitempty"`
	SnapshotsSent     uint64  `json:"snapshots_sent"`
	SnapshotsRecv     uint64  `json:"snapshots_recv,omitempty"`
	SnapshotsDeferred uint64  `json:"snapshots_deferred"`
	DeltasSent        uint64  `json:"deltas_sent,omitempty"`
	DeltasRecv        uint64  `json:"deltas_recv,omitempty"`
	BytesSent         uint64  `json:"bytes_sent"`
	BytesPerTick      float64 `json:"bytes_per_tick"`
	PacketsSent       uint64  `json:"packets_sent"`
	Rollbacks         uint64  `json:"rollbacks,omitempty"`
	RollbackDepth     uint64  `json:"rollback_depth,omitempty"`
	Mispredictions    uint64  `json:"mispredictions,omitempty"`
	Desyncs           uint64  `json:"desyncs,omitempty"`
}

// NetSnapshotResult is the JSON result of game_net_snapshot.
type NetSnapshotResult struct {
	Configured  bool                   `json:"configured"`
	TotalTxBps  float64                `json:"total_tx_bytes_per_sec"`
	TotalRxBps  float64                `json:"total_rx_bytes_per_sec"`
	Inbox       NetInboxInfo           `json:"inbox"`
	Channels    []NetChannelInfo       `json:"channels"`
	Peers       []NetPeerInfo          `json:"peers"`
	Recent      []NetRecentMessageInfo `json:"recent"`
	Replication NetReplicationInfo     `json:"replication"`
}

// Sampling profiler tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolProfileCPU records a sampled Go CPU pprof profile for a capped duration, writes the raw profile under Config.ProfileDir via os.Root, and returns a JSON function summary.
	ToolProfileCPU = "game_profile_cpu"
	// ToolProfileHeap runs runtime.GC, captures a Go heap pprof profile (in-use and allocation samples), writes the raw profile under Config.ProfileDir via os.Root, and returns a JSON function summary.
	ToolProfileHeap = "game_profile_heap"
)

const (
	// DefaultProfileCPUSeconds is the default duration of game_profile_cpu when seconds is omitted.
	DefaultProfileCPUSeconds = 5.0
	// MaxProfileCPUSeconds caps game_profile_cpu so one request cannot hold the process CPU profiler indefinitely.
	MaxProfileCPUSeconds = 60.0
	// DefaultProfileTop is the default maximum number of functions returned in a profile summary.
	DefaultProfileTop = 25
	// MaxProfileTop caps the top argument for profile summaries.
	MaxProfileTop = 200
)

// ProfileFunctionResult is one function entry in the JSON summary returned by game_profile_cpu and game_profile_heap.
type ProfileFunctionResult struct {
	Function      string  `json:"function"`
	File          string  `json:"file,omitempty"`
	Line          int     `json:"line,omitempty"`
	Location      string  `json:"location,omitempty"`
	Flat          int64   `json:"flat"`
	FlatPct       float64 `json:"flat_pct"`
	Cum           int64   `json:"cum"`
	CumPct        float64 `json:"cum_pct"`
	InuseBytes    int64   `json:"inuse_bytes,omitempty"`
	InusePct      float64 `json:"inuse_pct,omitempty"`
	InuseCumBytes int64   `json:"inuse_cum_bytes,omitempty"`
	InuseCumPct   float64 `json:"inuse_cum_pct,omitempty"`
	AllocBytes    int64   `json:"alloc_bytes,omitempty"`
	AllocPct      float64 `json:"alloc_pct,omitempty"`
	AllocCumBytes int64   `json:"alloc_cum_bytes,omitempty"`
	AllocCumPct   float64 `json:"alloc_cum_pct,omitempty"`
}

// ProfileResult is the JSON result of game_profile_cpu and game_profile_heap.
type ProfileResult struct {
	Kind            string                  `json:"kind"`
	SampleType      string                  `json:"sample_type,omitempty"`
	Unit            string                  `json:"unit,omitempty"`
	DurationSeconds float64                 `json:"duration_seconds,omitempty"`
	DurationNanos   int64                   `json:"duration_nanos,omitempty"`
	Path            string                  `json:"path,omitempty"`
	AbsPath         string                  `json:"abs_path,omitempty"`
	Bytes           int                     `json:"bytes"`
	Total           int64                   `json:"total"`
	TotalInuseBytes int64                   `json:"total_inuse_bytes,omitempty"`
	TotalAllocBytes int64                   `json:"total_alloc_bytes,omitempty"`
	TotalFunctions  int                     `json:"total_functions"`
	Functions       []ProfileFunctionResult `json:"functions"`
}

// RenderedPNG is a drawing RenderPNG rasterized: the PNG and what the software rasterizer could not draw, so a caller can say the picture is partial.
type RenderedPNG struct {
	// PNG is the encoded image.
	PNG []byte
	// Width and Height are the image's size in pixels.
	Width, Height int
	// SkippedOps counts the drawing operations the rasterizer does not support, such as text, by their core.DrawKind name.
	SkippedOps map[string]int
	// SkippedImages counts the images it could not draw because their source is not in memory (a URI, asset: or offscreen source rather than Pixels or Data).
	SkippedImages int
}

// Replay tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolReplayStatus reports current recording/playback state, frame progress and saved recording names.
	ToolReplayStatus = "game_replay_status"
	// ToolReplayRecordStart starts recording fixed-step inputs into a named recording.
	ToolReplayRecordStart = "game_replay_record_start"
	// ToolReplayRecordStop stops the active recording, stores it and returns its deterministic YAML text and summary.
	ToolReplayRecordStop = "game_replay_record_stop"
	// ToolReplayPlay starts replaying a stored recording by name or an inline YAML recording.
	ToolReplayPlay = "game_replay_play"
	// ToolReplayStop stops an active replay playback.
	ToolReplayStop = "game_replay_stop"
	// ToolReplayList lists stored recordings with their frame counts, seeds, step rates and metadata.
	ToolReplayList = "game_replay_list"
)

var (
	// ErrReplayNotConfigured reports a replay tool call on a Bridge without a configured ReplayController.
	ErrReplayNotConfigured = errors.New("mcp: no replay controller configured")
	// ErrAlreadyRecording reports starting a recording while another recording is already active.
	ErrAlreadyRecording = errors.New("mcp: recording is already in progress")
	// ErrNotRecording reports stopping a recording when none is active.
	ErrNotRecording = errors.New("mcp: no recording in progress")
	// ErrAlreadyReplaying reports starting a recording or replay while playback is already in progress.
	ErrAlreadyReplaying = errors.New("mcp: replay is already in progress")
	// ErrNotReplaying reports stopping a replay when none is active.
	ErrNotReplaying = errors.New("mcp: no replay in progress")
)

// ReplayConfig configures a ReplayController for MCP input recording and deterministic playback.
//
// Pass the resulting *ReplayController as your game's replay.ActionSource so live play, recording and playback share the exact same update loop.
type ReplayConfig struct {
	// Source is the live replay.ActionSource (such as *input.Actions) forwarded during live play and wrapped by a fresh replay.Recorder on each game_replay_record_start. It is required for recording, and it keeps being stepped during playback so its previous-step snapshot is current when live input resumes.
	Source replay.ActionSource

	// Actions lists the default watched action names recorded by game_replay_record_start when the caller omits actions.
	Actions []string

	// Axes lists the default watched axis names recorded by game_replay_record_start when the caller omits axes.
	Axes []string

	// StepRate is the game's fixed step rate in steps per second when the Bridge has no game loop (Config.Loop or Config.LoopFunc); with a loop, the loop's StepRate is used. It defaults to 60. Recordings are made at this rate, and game_replay_play refuses a recording made at another rate.
	StepRate int

	// StepFunc, when set, advances the simulation by one fixed step of duration dt and is expected to call the controller's Step method once. game_replay_play uses it for run_to_end and steps; without it, those advance the Bridge's game loop with Loop.StepNow.
	StepFunc func(dt time.Duration)

	// SeedFunc, when set, supplies the default seed for game_replay_record_start when the caller omits seed.
	SeedFunc func() uint64

	// ResetFunc, when set, resets the simulation deterministically to seed. With reset (the default when ResetFunc or a seed target is configured), game_replay_record_start and game_replay_play first re-seed the Bridge's seed targets (Config.Random, Config.RandomStreams, Config.SetSeed) and then call ResetFunc, so a recording and its replay start from the same state.
	ResetFunc func(seed uint64) error

	// OnRecordStart, when set, is called after a recording starts.
	OnRecordStart func(name string, seed uint64)

	// OnRecordStop, when set, is called after a recording stops with the stored name and a copy of the completed recording.
	OnRecordStop func(name string, rec *replay.Recording)

	// OnReplayStart, when set, is called after ResetFunc succeeds and playback starts.
	OnReplayStart func(rec *replay.Recording)

	// OnReplayStop, when set, is called when playback finishes or is stopped early.
	OnReplayStop func()

	// SaveDir is an optional root directory on disk where game_replay_record_stop may write YAML recordings when save_path is supplied. Writes go through os.Root, so relative paths and symbolic links cannot leave SaveDir; when SaveDir is empty, save_path is refused.
	SaveDir string
}

// ReplayStatusResult is the JSON result of game_replay_status.
type ReplayStatusResult struct {
	Recording         bool              `json:"recording"`
	RecordingName     string            `json:"recording_name,omitempty"`
	RecordingSeed     uint64            `json:"recording_seed,omitempty"`
	RecordingStepRate int               `json:"recording_step_rate,omitempty"`
	RecordingMetadata map[string]string `json:"recording_metadata,omitempty"`
	FramesRecorded    int               `json:"frames_recorded"`
	Replaying         bool              `json:"replaying"`
	ReplayDone        bool              `json:"replay_done,omitempty"`
	ReplayName        string            `json:"replay_name,omitempty"`
	ReplayFrame       int               `json:"replay_frame"`
	ReplayTotalFrames int               `json:"replay_total_frames"`
	SavedRecordings   []string          `json:"saved_recordings"`
}

// ReplayRecordStartResult is the JSON result of game_replay_record_start.
type ReplayRecordStartResult struct {
	Recording bool              `json:"recording"`
	Name      string            `json:"name"`
	Seed      uint64            `json:"seed"`
	StepRate  int               `json:"step_rate"`
	Actions   []string          `json:"actions,omitempty"`
	Axes      []string          `json:"axes,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// ReplayRecordStopResult is the JSON result of game_replay_record_stop.
type ReplayRecordStopResult struct {
	Name      string            `json:"name"`
	Frames    int               `json:"frames"`
	Seed      uint64            `json:"seed"`
	StepRate  int               `json:"step_rate"`
	Events    int               `json:"events"`
	Actions   []string          `json:"actions,omitempty"`
	Axes      []string          `json:"axes,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	SavedPath string            `json:"saved_path,omitempty"`
	YAML      string            `json:"yaml"`
}

// ReplayPlayResult is the JSON result of game_replay_play.
type ReplayPlayResult struct {
	Name              string `json:"name,omitempty"`
	Seed              uint64 `json:"seed"`
	StepRate          int    `json:"step_rate"`
	Replaying         bool   `json:"replaying"`
	Completed         bool   `json:"completed"`
	FramesPlayed      int    `json:"frames_played"`
	ReplayTotalFrames int    `json:"replay_total_frames"`
}

// ReplayStopResult is the JSON result of game_replay_stop.
type ReplayStopResult struct {
	Stopped           bool   `json:"stopped"`
	Name              string `json:"name,omitempty"`
	FramesPlayed      int    `json:"frames_played"`
	ReplayTotalFrames int    `json:"replay_total_frames"`
}

// ReplaySummary describes one stored recording returned by game_replay_list.
type ReplaySummary struct {
	Name     string            `json:"name"`
	Frames   int               `json:"frames"`
	Seed     uint64            `json:"seed"`
	StepRate int               `json:"step_rate"`
	Events   int               `json:"events"`
	Actions  []string          `json:"actions,omitempty"`
	Axes     []string          `json:"axes,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// ReplayListResult is the JSON result of game_replay_list.
type ReplayListResult struct {
	Count      int             `json:"count"`
	Recordings []ReplaySummary `json:"recordings"`
}

// Names of the runtime inspection tools that Config.ThreeD and Config.UI back.
const (
	// Tool3DNodesList lists the nodes of the configured mcp3d.Provider's scene graph.
	Tool3DNodesList = "game3d_nodes_list"
	// Tool3DNodeInspect reads one node of the configured mcp3d.Provider by path.
	Tool3DNodeInspect = "game3d_node_inspect"
	// Tool3DCamera reads the configured mcp3d.Provider's active camera.
	Tool3DCamera = "game3d_camera"
	// Tool3DRaycast casts a ray through the configured mcp3d.Provider's scene and reports the nearest hit.
	Tool3DRaycast = "game3d_raycast"
	// ToolUITree reads the configured mcpui.Provider's widget tree.
	ToolUITree = "game_ui_tree"
	// ToolUIActivate activates a widget of the configured mcpui.Provider by path or unique label.
	ToolUIActivate = "game_ui_activate"
)

// ToolScreenshot captures the game view as a PNG image, optionally with aligned sprite bounds, physics collision shapes, reference grid, camera frame and label overlays drawn on top.
const ToolScreenshot = "game_screenshot"

const (
	// MaxScreenshotBaselines is the maximum number of named screenshot baselines retained in memory on a Bridge.
	MaxScreenshotBaselines = 16
	// MaxScreenshotBaselineBytes is the maximum combined decoded RGBA byte size retained across all in-memory screenshot baselines.
	MaxScreenshotBaselineBytes = 64 << 20
)

// OverlayStyle defines the colors drawn by game_screenshot diagnostic overlays.
type OverlayStyle struct {
	BoundsColor     core.Color
	BoxColor        core.Color
	CircleColor     core.Color
	TriggerColor    core.Color
	SolidTileColor  core.Color
	OneWayTileColor core.Color
	GridColor       core.Color
	CameraColor     core.Color
	LabelTextColor  core.Color
	LabelBgColor    core.Color
}

// ScreenshotOverlays configures diagnostic overlays drawn on top of a game_screenshot capture.
type ScreenshotOverlays struct {
	// Bounds draws crisp bounding rectangles aligned with every visible sprite in the scene.
	Bounds bool `json:"bounds,omitempty"`
	// CollisionShapes draws 2D physics collision shapes (boxes, circles, triggers, rigid bodies and collision tiles).
	CollisionShapes bool `json:"collision_shapes,omitempty"`
	// Physics is an alias for CollisionShapes; setting either enables collision-shape overlays.
	Physics bool `json:"physics,omitempty"`
	// Grid draws a reference grid in world space (or view space when no camera is active).
	Grid bool `json:"grid,omitempty"`
	// GridStep sets the spacing of the reference grid in world points when Grid is true (default 32).
	GridStep float32 `json:"grid_step,omitempty"`
	// Camera draws the active camera's visible frame and center crosshair.
	Camera bool `json:"camera,omitempty"`
	// Labels draws compact text labels next to drawn sprite bounds and physics bodies.
	Labels bool `json:"labels,omitempty"`
}

// OverlaysDrawn summarizes which overlays were rendered on a screenshot and how many primitives each drew.
type OverlaysDrawn struct {
	Bounds          bool `json:"bounds,omitempty"`
	CollisionShapes bool `json:"collision_shapes,omitempty"`
	Grid            bool `json:"grid,omitempty"`
	Camera          bool `json:"camera,omitempty"`
	Labels          bool `json:"labels,omitempty"`
	// SpriteBounds counts the sprites outlined: those in scene layers' Item.Batch. Sprites a Drawable item or a tilemap draws get no outline.
	SpriteBounds   int `json:"sprite_bounds,omitempty"`
	PhysicsBoxes   int `json:"physics_boxes,omitempty"`
	PhysicsCircles int `json:"physics_circles,omitempty"`
	// PhysicsPolygons, PhysicsCapsules and PhysicsLines count the polygon, capsule, and segment or chain bodies outlined.
	PhysicsPolygons int `json:"physics_polygons,omitempty"`
	PhysicsCapsules int `json:"physics_capsules,omitempty"`
	PhysicsLines    int `json:"physics_lines,omitempty"`
	PhysicsTriggers int `json:"physics_triggers,omitempty"`
	PhysicsTiles    int `json:"physics_tiles,omitempty"`
}

// DiffRegion is an axis-aligned pixel bounding box of one 8-connected changed region in a screenshot comparison.
type DiffRegion struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
	Pixels int `json:"pixels"`
}

// ScreenshotCompareResult summarizes the pixel and region differences between a captured screenshot and a baseline or reference PNG.
type ScreenshotCompareResult struct {
	CompareTo            string       `json:"compare_to"`
	Source               string       `json:"source"` // "baseline" or "file"
	BaselineWidth        int          `json:"baseline_width"`
	BaselineHeight       int          `json:"baseline_height"`
	DimensionMismatch    bool         `json:"dimension_mismatch,omitempty"`
	TotalPixels          int          `json:"total_pixels"`
	ChangedPixels        int          `json:"changed_pixels"`
	ExactChangedPixels   int          `json:"exact_changed_pixels"`
	ChangedPercent       float64      `json:"changed_percent"`
	MaxChannelDiff       uint8        `json:"max_channel_diff"`
	MeanChannelDiff      float64      `json:"mean_channel_diff"`
	Tolerance            uint8        `json:"tolerance,omitempty"`
	MaxMismatchedPixels  int          `json:"max_mismatched_pixels,omitempty"`
	MaxMismatchedPercent float64      `json:"max_mismatched_percent,omitempty"`
	GametestMatch        bool         `json:"gametest_match"`
	WithinTolerance      bool         `json:"within_tolerance"`
	ChangedBounds        *DiffRegion  `json:"changed_bounds,omitempty"`
	ChangedRegions       []DiffRegion `json:"changed_regions,omitempty"`
	TotalRegions         int          `json:"total_regions,omitempty"`
	DiffPath             string       `json:"diff_path,omitempty"`
	DiffPNGBase64        string       `json:"diff_png_base64,omitempty"`
	DiffBytes            int          `json:"diff_bytes,omitempty"`
}

// ScreenshotResult is the JSON result of game_screenshot.
type ScreenshotResult struct {
	Width         int                      `json:"width"`
	Height        int                      `json:"height"`
	Format        string                   `json:"format"`
	Scene         string                   `json:"scene,omitempty"`
	Path          string                   `json:"path,omitempty"`
	Bytes         int                      `json:"bytes"`
	PNGBase64     string                   `json:"png_base64,omitempty"`
	Baseline      string                   `json:"baseline,omitempty"`
	Comparison    *ScreenshotCompareResult `json:"comparison,omitempty"`
	OverlaysDrawn OverlaysDrawn            `json:"overlays_drawn"`
	// SkippedOps counts, by draw operation kind (such as "DrawFillText" or "DrawEllipse"), what the software rasterizer did not draw when the frame was rendered rather than captured. A non-empty map means the image is partial.
	SkippedOps map[string]int `json:"skipped_ops,omitempty"`
	// SkippedImages counts image and atlas draws the software rasterizer left out because their source is not in memory (a URI, an "asset:" file or an Offscreen canvas) or could not be decoded. Use CaptureFrame to see them.
	SkippedImages int `json:"skipped_images,omitempty"`
}

// ToolSoundReadout reads live active voice counts, global voice budget, per-concurrency-group counts and counters,
// and per-bus ducking gains from the configured sound.Mixer.
const ToolSoundReadout = "game_sound_readout"

// State dump, capture and diff tool names registered by Bridge with github.com/nsgo-dev/nsgo/automation.
const (
	// ToolStateDump captures a deterministic snapshot of the running game's entities,
	// registered components, scene state, loop counters, and custom state values as both
	// structured JSON and canonical statedump YAML.
	ToolStateDump = "game_state_dump"
	// ToolStateCapture runs statedump.Capture over the running game and stores the snapshot in memory under a name.
	ToolStateCapture = "game_state_capture"
	// ToolStateDiff compares two named state captures (or a named capture against live state) and returns statedump.Diff output plus changed entity references and structured field diffs.
	ToolStateDiff = "game_state_diff"
)

const (
	// MaxStateCaptures is the maximum number of named state captures retained in memory on a Bridge.
	MaxStateCaptures = 32
	// MaxStateCaptureBytes is the maximum canonical YAML size in bytes allowed for a single named state capture.
	MaxStateCaptureBytes = 4 << 20
	// MaxStateCaptureTotalBytes is the maximum combined canonical YAML size retained across all named state captures.
	MaxStateCaptureTotalBytes = 16 << 20
)

// StateDumpResult is the JSON result of game_state_dump.
type StateDumpResult struct {
	Version         int                        `json:"version"`
	Rate            int                        `json:"rate,omitempty"`
	Steps           uint64                     `json:"steps,omitempty"`
	GameTimeSeconds float64                    `json:"game_time_seconds,omitempty"`
	Scene           *statedump.SceneState      `json:"scene,omitempty"`
	Entities        []entities.EntitySnapshot  `json:"entities,omitempty"`
	Values          map[string]json.RawMessage `json:"values,omitempty"`
	YAML            string                     `json:"yaml"`
}

// StateCaptureResult is the JSON result of game_state_capture.
type StateCaptureResult struct {
	Name            string   `json:"name"`
	Overwritten     bool     `json:"overwritten,omitempty"`
	Evicted         []string `json:"evicted,omitempty"`
	StoredCount     int      `json:"stored_count"`
	Version         int      `json:"version"`
	Rate            int      `json:"rate,omitempty"`
	Steps           uint64   `json:"steps,omitempty"`
	GameTimeSeconds float64  `json:"game_time_seconds,omitempty"`
	Scene           string   `json:"scene,omitempty"`
	EntityCount     int      `json:"entity_count"`
	ValueKeys       []string `json:"value_keys,omitempty"`
	MissingValues   []string `json:"missing_values,omitempty"`
	Bytes           int      `json:"bytes"`
	YAML            string   `json:"yaml,omitempty"`
}

// StateFieldChange records one added, removed, or modified value/component field between two state captures.
type StateFieldChange struct {
	Path   string          `json:"path"`
	Kind   string          `json:"kind"` // "added", "removed", "changed"
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

// StateEntityChange summarizes how one entity changed between two state captures.
type StateEntityChange struct {
	Ref               string             `json:"ref"`
	Kind              string             `json:"kind"` // "added", "removed", "modified"
	ParentChanged     bool               `json:"parent_changed,omitempty"`
	ParentBefore      string             `json:"parent_before,omitempty"`
	ParentAfter       string             `json:"parent_after,omitempty"`
	AddedComponents   []string           `json:"added_components,omitempty"`
	RemovedComponents []string           `json:"removed_components,omitempty"`
	ChangedComponents []string           `json:"changed_components,omitempty"`
	FieldChanges      []StateFieldChange `json:"field_changes,omitempty"`
}

// StateDiffResult is the JSON result of game_state_diff.
type StateDiffResult struct {
	From             string              `json:"from"`
	To               string              `json:"to"`
	Equal            bool                `json:"equal"`
	Diff             string              `json:"diff,omitempty"`
	DiffTruncated    bool                `json:"diff_truncated,omitempty"`
	StepsDelta       int64               `json:"steps_delta,omitempty"`
	SceneChanged     bool                `json:"scene_changed,omitempty"`
	ChangedEntities  []string            `json:"changed_entities,omitempty"`
	AddedEntities    []string            `json:"added_entities,omitempty"`
	RemovedEntities  []string            `json:"removed_entities,omitempty"`
	ModifiedEntities []string            `json:"modified_entities,omitempty"`
	EntityChanges    []StateEntityChange `json:"entity_changes,omitempty"`
	ValueChanges     []StateFieldChange  `json:"value_changes,omitempty"`
	ChangesTruncated bool                `json:"changes_truncated,omitempty"`
}

// Tool names for shared game variable and switch tools registered by Bridge.
const (
	// ToolVarsList lists declared flow.Vars entries and any active per-object self variables.
	ToolVarsList = "game_vars_list"
	// ToolVarGet reads one declared flow.Vars entry's current value and metadata by name.
	ToolVarGet = "game_var_get"
	// ToolVarSet updates one declared flow.Vars entry's value with strict kind and range checking.
	ToolVarSet = "game_var_set"
)

// VarResult describes one declared flow.Vars entry returned by game_vars_list and game_var_get.
type VarResult struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Value   any      `json:"value"`
	Default any      `json:"default"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Doc     string   `json:"doc,omitempty"`
}

// VarsListResult is the JSON result of game_vars_list.
type VarsListResult struct {
	Total int                       `json:"total"`
	Vars  []VarResult               `json:"vars"`
	Self  map[string]map[string]any `json:"self,omitempty"`
}

// VarSetResult is the JSON result of game_var_set.
type VarSetResult struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	OldValue any      `json:"old_value"`
	Value    any      `json:"value"`
	Default  any      `json:"default"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Clamped  bool     `json:"clamped,omitempty"`
}

// ToolVLogRead reads recorded gameplay visual-log entries and shapes by entity and fixed-step range.
const ToolVLogRead = "game_vlog_read"

// VLogReadResult is the JSON result returned by game_vlog_read.
type VLogReadResult struct {
	Configured bool                  `json:"configured"`
	Entity     string                `json:"entity,omitempty"`
	Category   string                `json:"category,omitempty"`
	From       uint64                `json:"from"`
	To         uint64                `json:"to,omitempty"`
	Entries    []gamedebug.VLogEntry `json:"entries,omitempty"`
	Shapes     []gamedebug.VLogShape `json:"shapes,omitempty"`
}
