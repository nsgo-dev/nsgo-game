package sceneformat

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind/navbake"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap/tileshape"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// AssetResolver resolves sprite atlases named in a SceneDoc when building a BuiltScene.
type AssetResolver interface {
	Atlas(name string) (*sprite.Atlas, error)
}

// TilemapResolver may optionally be implemented by an AssetResolver to load external tilemap sources into an inline TilemapDoc. Build uses it, when the resolver implements it, for every TilemapDoc.Source that names no Level, ahead of reading the source itself through a FileResolver. A source with a Level (an LDtk level) is always read through a FileResolver, since Tilemap has no way to receive the level.
type TilemapResolver interface {
	Tilemap(source string) (*TilemapDoc, error)
}

// FileResolver may optionally be implemented by an AssetResolver to read the project's files by their slash-separated paths from the project root. Build reads through it the YAML tilesets that layered grids name (TilemapDoc.TilesetFile) and, with no TilemapResolver, the Tiled (.tmj, .tmx) and LDtk (.ldtk) maps that tilemap sources name, with the tilesets, object templates (.tx, .tj), and images those refer to, so a scene uses them with no code of the game's own. FSAssets implements it.
type FileResolver interface {
	ReadFile(path string) ([]byte, error)
}

// ImageResolver may optionally be implemented by an AssetResolver to load the images that YAML tilesets and Tiled and LDtk maps draw their tiles from, given each one's slash-separated path from the project root. Without it an image is core.ImageSource{URI: path}.
type ImageResolver interface {
	Image(path string) (core.ImageSource, error)
}

// MaterialResolver may optionally be implemented by an AssetResolver to load the shared material files objects name in ObjectDoc.Material. A resolver that returns the same pointer for the same path, as resource.Library does, lets every scene using one file see its edits.
type MaterialResolver interface {
	Material(path string) (*resource.Material, error)
}

// PhysicsGravityResolver may optionally be implemented by an AssetResolver to supply project physics gravity (from game.yaml physics.gravity2D and physics.gravity3D) to built particle emitters.
type PhysicsGravityResolver interface {
	PhysicsGravity2D() (math2d.Vec2, bool)
	PhysicsGravity3D() (math3d.Vec3, bool)
}

type gameYAMLGravityDoc struct {
	Physics *struct {
		Gravity2D *struct {
			X float32 `yaml:"x"`
			Y float32 `yaml:"y"`
		} `yaml:"gravity2D"`
		Gravity3D *struct {
			X float32 `yaml:"x"`
			Y float32 `yaml:"y"`
			Z float32 `yaml:"z"`
		} `yaml:"gravity3D"`
	} `yaml:"physics"`
}

// ParseProjectPhysicsGravity extracts physics.gravity2D and physics.gravity3D from raw game.yaml bytes.
// Missing sections or invalid YAML return false for the unavailable vector without failing.
func ParseProjectPhysicsGravity(data []byte) (g2 math2d.Vec2, has2 bool, g3 math3d.Vec3, has3 bool) {
	if len(data) == 0 {
		return math2d.Vec2{}, false, math3d.Vec3{}, false
	}
	var doc gameYAMLGravityDoc
	if err := yaml.Unmarshal(data, &doc); err != nil || doc.Physics == nil {
		return math2d.Vec2{}, false, math3d.Vec3{}, false
	}
	if doc.Physics.Gravity2D != nil {
		g2 = math2d.Vec2{X: doc.Physics.Gravity2D.X, Y: doc.Physics.Gravity2D.Y}
		has2 = true
	}
	if doc.Physics.Gravity3D != nil {
		g3 = math3d.Vec3{X: doc.Physics.Gravity3D.X, Y: doc.Physics.Gravity3D.Y, Z: doc.Physics.Gravity3D.Z}
		has3 = true
	}
	return g2, has2, g3, has3
}

func resolveProjectPhysicsGravity(resolver AssetResolver) (math2d.Vec2, math3d.Vec3) {
	if gr, ok := resolver.(PhysicsGravityResolver); ok {
		g2, _ := gr.PhysicsGravity2D()
		g3, _ := gr.PhysicsGravity3D()
		return g2, g3
	}
	if fr, ok := resolver.(FileResolver); ok {
		if data, err := fr.ReadFile("game.yaml"); err == nil {
			g2, _, g3, _ := ParseProjectPhysicsGravity(data)
			return g2, g3
		}
	}
	return math2d.Vec2{}, math3d.Vec3{}
}

// ParticlesResolver may optionally be implemented by an AssetResolver to load particle emitter definitions named by ObjectDoc.Particles. When not implemented, Build reads the file through FileResolver (such as FSAssets) and decodes it with particles.UnmarshalConfigYAML.
type ParticlesResolver interface {
	Particles(path string) (particles.Config, error)
}

// LDtkOptionsResolver may optionally be implemented by an AssetResolver to provide tilemap.LDtkOptions
// (such as IntGrid-to-TileFlags mappings from project settings) when Build loads an LDtk (.ldtk) map.
type LDtkOptionsResolver interface {
	LDtkOptions() tilemap.LDtkOptions
}

// AtlasMap is an AssetResolver backed by a map of atlas names to atlases.
type AtlasMap map[string]*sprite.Atlas

// Atlas returns the atlas named name or an error when it is absent or nil.
func (m AtlasMap) Atlas(name string) (*sprite.Atlas, error) {
	a, ok := m[name]
	if !ok || a == nil {
		return nil, fmt.Errorf("atlas %q not found", name)
	}
	return a, nil
}

// BuiltScene is a SceneDoc resolved against atlases and ready to draw into a core.Drawing.
type BuiltScene struct {
	// Doc is the validated SceneDoc this scene was built from: the one passed to Build, or for a scene that instances or inherits other scene files, the self-contained copy Resolve made of it, whose objects the BuiltObjects point into.
	Doc *SceneDoc
	// BackgroundColor is the parsed background color; HasBackground reports whether Draw paints it.
	BackgroundColor core.Color
	HasBackground   bool
	// AmbientColor is the parsed 2D lighting ambient color; HasAmbient reports whether the scene sets one.
	AmbientColor core.Color
	HasAmbient   bool
	// Modulate is the parsed whole-scene modulate color multiplying every layer; opaque white when unset.
	Modulate core.Color
	// CullMask restricts Draw and HitTest to layers and objects whose VisibilityLayers matches CullMask; 0 includes all layers and objects.
	CullMask uint32
	// Lights2D is the 2D lighting scene built from SceneDoc.AmbientColor, built-in light2d and occluder2d components, and tilemap collision shapes, or nil when the scene defines none.
	Lights2D *lights2d.Scene
	// SkipLights2D disables drawing Lights2D inside Draw when true (for example when an editor toggles lighting preview off).
	SkipLights2D bool
	// Lights2DBounds optionally overrides the world-space bounds passed to Lights2D.Draw inside Draw. Nil uses the scene's virtual viewport through Camera (or the union of light/occluder extents when the virtual size is 0).
	Lights2DBounds *core.Bounds
	// NavBake2D is the baked 2D navigation mesh produced from built-in navregion2d components (and optional tilemap collision subtraction), or nil when the scene defines none.
	NavBake2D *navbake.Mesh
	// NavMesh2D is the runtime 2D pathfind.NavMesh constructed from NavBake2D (including any authored 2D nav_link components), or nil when the scene defines no navregion2d components.
	NavMesh2D *pathfind.NavMesh
	// TiledNavMesh2D is the runtime tiled 2D navigation mesh constructed from NavBake2D when any navregion2d sets tileSize > 0 or any nav_obstacle2d component exists on a visible world-space layer, supporting incremental per-tile dynamic obstacle carving and marking.
	TiledNavMesh2D *pathfind.TiledNavMesh
	// NavMesh3D is the runtime 3D navigation mesh that path_agent components walk in a 3D scene (SceneDoc.Has3D). Build leaves it nil: load the scene's navMesh file with navbake3d.LoadFS and set it to the agent type's Mesh.NavMesh(); path agents pick up a replaced mesh on their next step. The mesh carries polygon areas but not their costs, so set NavFilter3D from the same file.
	NavMesh3D *pathfind3d.NavMesh
	// NavFilter3D is the filter every path_agent component of a 3D scene starts from, or nil for pathfind3d.DefaultNavFilter. Build leaves it nil: set it to the navMesh file's File.NavFilter, which holds its area costs and excluded areas. An agent's own areaCosts, areaEnterCosts and includeFlags replace the scene's values, but an area or flag excluded here stays excluded. Path agents pick up a replaced filter on their next step; assign a new one rather than changing it in place.
	NavFilter3D *pathfind3d.NavFilter
	// Camera is the active camera transform for world-space layers; nil leaves world space untransformed.
	Camera *CameraDoc
	// Layers are the scene's layers in draw order (lowest Order first, ties in document order).
	Layers []*BuiltLayer
	// Objects indexes every built object in the scene, children included, by its unique ID.
	Objects map[string]*BuiltObject

	// Notifiers are the runtime states of the scene's built-in "on_screen" components, in document order, or nil when the scene defines none. Update steps them against the camera views and pauses the parts each one's pause list names while it is off-screen.
	Notifiers []*ScreenNotifier
	// Paths2D indexes the local-space *tween.BezierPath built for every object carrying a built-in "path2d" component, by object ID, or nil when the scene defines none.
	Paths2D map[string]*tween.BezierPath
	// PathFollowers are the runtime states of the scene's built-in "path_follow2d" components whose parent carries a "path2d" component, in document order, or nil when the scene defines none. Update advances them and syncs each follower object's transform.
	PathFollowers []*BuiltPathFollower
	// ScreenSignals, when non-nil, receives the "on_screen.entered" and "on_screen.exited" events the Notifiers fire during Update. Set it to the Signals Connect made for the scene's connections to run their handlers.
	ScreenSignals *Signals
	// Signals, when non-nil, receives events emitted by built-in motion and controller behavior components during Step (falling back to ScreenSignals when nil).
	Signals *Signals
	// Physics is the PhysicsScene built from this scene by BuildPhysics (set automatically by BuildPhysics), used by built-in motion behaviors such as bullet.bounceOffSolids and move_to.stopOnSolids and controller behaviors such as platform and line_of_sight.
	Physics *PhysicsScene
	// SoundEmitters are the 2D sound emitters built from ObjectDoc.Sound and the built-in "sound" component, in document order.
	SoundEmitters []*SoundEmitter2D
	// AudioListeners2D are the 2D audio listeners built from the built-in "audio_listener2d" component, in document order.
	AudioListeners2D []*AudioListener2D
	// SoundZones is the 2D sound zone router built from ObjectDoc.SoundZone regions, with SceneDoc.SoundZoneDefaultBus as its default bus, or nil when the scene defines none.
	SoundZones *sound.ZoneRouter
	// SoundMixer, when set, receives live 2D listener updates and zone bus crossfade weights during UpdateSounds / Update.
	SoundMixer *sound.Mixer
	// SoundSoftware, when set, receives zone reverb send levels during UpdateSounds / Update.
	SoundSoftware *sound.SoftwareMixer
	// SoundListener2D, when non-nil, overrides both AudioListeners2D and Camera as the 2D listener used automatically by Update / UpdateWithViews.
	SoundListener2D *sound.Listener2D
	// SoundOcclusion2D, when non-nil, evaluates 2D acoustic occlusion between the listener and each active SoundEmitter2D during UpdateSounds / Update,
	// returning an occlusion factor in [0, 1] (0 clear, 1 fully occluded) and an optional low-pass cutoff in hertz (<= 0 disables occlusion filtering).
	// Use PhysicsSoundOcclusion2D or Lights2DSoundOcclusion2D to build a callback from a physics.World or BuiltScene.Lights2D.
	SoundOcclusion2D func(listenerPos, sourcePos core.Point) (factor, cutoffHz float32)
	// Input, when non-nil, supplies named actions, axes, and vectors read by built-in input-driven controller components during Step (*input.Actions, *replay.Player, *replay.Recorder, or any replay.ActionSource).
	Input ActionInput
	// Pointer holds the world-space pointer state read by built-in drag_drop components during Step (update directly or call SetPointer).
	Pointer PointerInput
	// Vars, when non-nil, supplies the shared project variable store used by built-in map_event components.
	Vars *flow.Vars
	// EventCommands, when non-nil, validates and executes call commands inside built-in map_event components.
	EventCommands *flow.CommandRegistry
	// EventLists maps named command lists invoked by run.list inside built-in map_event components.
	EventLists map[string][]flow.EventCommand
	// EventCallbacks configures game hooks invoked when built-in map_event components execute commands.
	EventCallbacks MapEventCallbacks
	// EventPlayerID optionally names the player object used for touch and action map_event triggers (defaults to the "player" group or object ID "player").
	EventPlayerID string
	// EventAction names the Input action that triggers facing/overlapping "action" map_event components (defaults to DefaultMapEventAction).
	EventAction string
	// Persistence, when non-nil, records and restores per-object save.ObjectState overrides for streamed scene-tile instances across RemoveChunk/PutChunk cycles under PersistenceScenePath (defaulting to Doc.Name or "scene").
	Persistence *save.Persistence
	// PersistenceScenePath identifies this BuiltScene inside Persistence for scene-tile state capture and restoration (defaulting to Doc.Name or "scene" when empty).
	PersistenceScenePath string

	// DrawAllTiles makes Draw draw every tile of the layers' maps (BuiltLayer.Map). By default Draw culls them to the scene's view, its virtual viewport through the camera, which a view that shows more of the world, such as an editor's panned past the camera, sets it to avoid.
	DrawAllTiles bool
	// CacheScope optionally owns retained *core.OffscreenImage surfaces created by CacheAsTexture layers and CanvasGroup objects that do not set their own CacheScope. When nil, an internal retained *core.OffscreenCanvas cache is used.
	CacheScope *core.Scope
	// AlphaHitThreshold optionally enables scene-wide alpha-threshold pixel picking [1..255] for sprites
	// whose BuiltObject.HitMode is HitAuto and BuiltObject.AlphaHitThreshold is 0.
	AlphaHitThreshold uint8

	pointerDispatcher *BuiltPointerDispatcher

	// materialed are the sprite objects with a material, in build order, which SyncMaterials updates.
	materialed []*BuiltObject
	// particleLevel is the level SetParticleQuality last set, which effect players instantiated later start at.
	particleLevel    quality.Level
	hasParticleLevel bool
	// notifierByObject indexes Notifiers by their object, for the paused lookups of Update.
	notifierByObject map[*BuiltObject]*ScreenNotifier
	notifierCam      tilemap.Camera
	notifierViewBuf  []*tilemap.Camera
	// RemoteTransforms2D holds the live built-in "remote_transform2d" components in document order.
	RemoteTransforms2D []*BuiltRemoteTransform2D
	// remoteTransformByObject indexes RemoteTransforms2D by their source object.
	remoteTransformByObject map[*BuiltObject]*BuiltRemoteTransform2D
	// remoteSyncVisiting guards against recursive cycles during remote_transform2d sync.
	remoteSyncVisiting map[*BuiltObject]bool
	// onScreenPhysics tracks 2D physics bindings currently paused by an off-screen on_screen notifier.
	onScreenPhysics map[*physicsBinding2D]*onScreenPausedPhysics
	// pathFollowerByID indexes PathFollowers by their object ID.
	pathFollowerByID map[string]*BuiltPathFollower
	// animators indexes runtime AnimatorControllers attached to objects in this built scene.
	animators map[string]AnimatorController
	// behaviors holds runtime motion behavior states in document order, stepped by Step.
	behaviors    []*objectBehaviors
	behaviorByID map[string]*objectBehaviors
	// controllers holds runtime input-driven controller states in document order, stepped by Step.
	controllers        []*objectControllers
	controllerByID     map[string]*objectControllers
	mapEvents          []*mapEventRuntime
	mapEventByID       map[string]*mapEventRuntime
	activeAutorun      string
	prevPointerPressed bool
	losBodyScratch     []*physics.Body
	// tileSolids caches tileshape views of layers with a BuiltLayer.Map for solid queries.
	tileSolids           []*tileshape.View
	tileSolidsReady      bool
	listener2DSource     any
	listener2DPrevPos    math2d.Vec2
	listener2DHasPrev    bool
	listener2DVel        math2d.Vec2
	listener2DUsingComp  bool
	listener2DCameraBase sound.Listener2D
	listener2DLastComp   sound.Listener2D

	// Runtime instancing, deferred free, and incremental subsystem ownership state.
	groups                map[string][]*BuiltObject
	visTable              *VisibilityLayerTable
	worldGravity2D        math2d.Vec2
	worldGravity3D        math3d.Vec3
	prefixCounters        map[string]int
	stepping              int
	flushingFrees         bool
	pendingFrees          []string
	instantiateDepth      int
	instantiateStack      []string
	instantiateDocs       []*SceneDoc
	boundSignals          []*Signals
	lightResolver         AssetResolver
	lightByObj            map[string]*lights2d.Light
	dirLightByObj         map[string]*lights2d.DirectionalLight
	occluderOwner         []string
	navTileSize2D         float32
	navObstacles2D        map[string]navObstacle2DState
	navCrowd2D            *ai.NavCrowd
	navCrowdStaticScratch []ai.ORCAObstacle
	navCrowdObstKeys      []string
	navCrowdPolyEdges     []navObstaclePolyEdge2D
	navCrowdPolyPts       []core.Point
	pathAgentStepScratch  []pathAgentStepItem
	lights2DSpare         *lights2d.Scene
	appliedLighting2D     *Lighting2DDoc
	litOffBase            uint64
	entityByObj           map[string]entities.Entity
	// resolver is the AssetResolver Build received. Scene connection handlers use it when they spawn assets.
	resolver AssetResolver
	// Runtime data layer state and standalone blueprints.
	dataLayerDecls       map[string]DataLayerDoc
	dataLayerStates      map[string]DataLayerState
	dataLayerOrder       []string
	dataLayerBlueprints  []dataLayerBlueprint
	dataLayerOverrides   map[string]save.ObjectState
	dataLayerConnections []ConnectionDoc
	dataLayerHooks       []func() error

	// Scene tile runtime instancing and SetTile synchronization state.
	sceneTileResolver  AssetResolver
	sceneTileDocs      map[string]*SceneDoc
	sceneTileInstances map[sceneTileKey]*sceneTileInstance
	pendingSceneTiles  []pendingSceneTile
	lastSceneTileErr   error

	// lastChunkErr is the most recent chunk file that failed to stream in during Update.
	lastChunkErr error
}

const builtSceneLitOffscreenBase uint64 = (1 << 62) | (1 << 61)

var (
	nextBuiltSceneLitOffID  atomic.Uint64
	nextBuiltSceneLitOffVer atomic.Uint64
)

// BuiltSceneProvider may be implemented by Call.Context to supply the live scene used by built-in scene handlers.
type BuiltSceneProvider interface {
	BuiltScene() *BuiltScene
}

// BuiltScene returns s, implementing BuiltSceneProvider.
func (s *BuiltScene) BuiltScene() *BuiltScene { return s }

// SetAnimator attaches ctrl as the runtime AnimatorController for objectID on this built scene (passing nil removes it).
// BuiltScene implements AnimatorProvider, so passing a BuiltScene as Call.Context to Connect lets the built-in "animator" component's setState and trigger handlers drive any animator registered here.
func (s *BuiltScene) SetAnimator(objectID string, ctrl AnimatorController) {
	if s == nil || objectID == "" {
		return
	}
	if ctrl == nil {
		delete(s.animators, objectID)
		return
	}
	if s.animators == nil {
		s.animators = make(map[string]AnimatorController)
	}
	s.animators[objectID] = ctrl
}

// Animator returns the AnimatorController attached to objectID on this built scene, or nil when none is set.
func (s *BuiltScene) Animator(objectID string) AnimatorController {
	if s == nil || s.animators == nil {
		return nil
	}
	return s.animators[objectID]
}

// BuiltLayer is one resolved layer of a BuiltScene.
type BuiltLayer struct {
	// Doc is the source layer definition.
	Doc *LayerDoc
	// Name is the layer's unique name.
	Name string
	// Space is SpaceWorld or SpaceScreen.
	Space Space
	// Order is the layer's draw order.
	Order int
	// Visible controls whether Draw renders this layer.
	Visible bool
	// Tint is the parsed layer tint color multiplying every item in this layer; opaque white when unset.
	Tint core.Color
	// Opacity multiplies the opacity of every item in this layer, in [0, 1]; defaults to 1.
	Opacity float32
	// ParallaxX and ParallaxY are the layer's horizontal and vertical parallax scroll factors, defaulting to 1.
	ParallaxX float32
	ParallaxY float32
	// OffsetX and OffsetY are the layer's current scroll offset in layer points, advanced by Step when AutoscrollX/Y are non-zero.
	OffsetX float32
	OffsetY float32
	// AutoscrollX and AutoscrollY are the layer's continuous scroll speeds in layer points per second.
	AutoscrollX float32
	AutoscrollY float32
	// Scale is the layer's uniform scale factor, defaulting to 1.
	Scale float32
	// Rotation is the layer's clockwise rotation in radians.
	Rotation float32
	// VisibilityLayers is the 32-bit visibility bitmask resolved from LayerDoc.VisibilityLayers; 0 matches every cull mask.
	VisibilityLayers uint32
	// LightMask is the 32-bit 2D light mask bitmask resolved from LayerDoc.LightMask; defaults to 1 (bit 0) and 0 marks an unlit layer that keeps its place in the draw order but is never lit.
	LightMask uint32
	// RepeatX and RepeatY report whether a world-space layer tiles horizontally or vertically across the camera's visible region.
	RepeatX bool
	RepeatY bool
	// RepeatWidth and RepeatHeight are the horizontal and vertical repeat periods in layer points; when RepeatX or RepeatY is true and the document leaves a period 0, Build fills it from the layer's tilemap pixel size or the scene's virtual size.
	RepeatWidth  float32
	RepeatHeight float32
	// IgnoreCameraZoom keeps the camera zoom factor at 1 instead of inheriting the camera's zoom (on a FollowViewport layer, FollowViewportScale still applies).
	IgnoreCameraZoom bool
	// IgnoreCameraRotation keeps a world-space (or FollowViewport) layer unrotated instead of inheriting the camera's rotation.
	IgnoreCameraRotation bool
	// LimitBeginX and LimitBeginY optionally clamp the minimum parallax scroll coordinate per axis in layer points; nil leaves the lower bound unbounded.
	LimitBeginX *float32
	LimitBeginY *float32
	// LimitEndX and LimitEndY optionally clamp the maximum parallax scroll coordinate per axis in layer points; nil leaves the upper bound unbounded.
	LimitEndX *float32
	LimitEndY *float32
	// FollowViewport makes a SpaceScreen layer track the scene camera's translation, zoom (unless IgnoreCameraZoom), and rotation (unless IgnoreCameraRotation) scaled by FollowViewportScale.
	FollowViewport bool
	// FollowViewportScale scales a FollowViewport SpaceScreen layer's camera zoom and scroll rate; values <= 0 default to 1.
	FollowViewportScale float32
	// Isolate composites the layer's items at full internal opacity into a bounded per-frame offscreen canvas before applying Tint and Opacity once.
	Isolate bool
	// CacheAsTexture bakes the layer's local content once into a retained offscreen texture across frames until InvalidateCache is called.
	CacheAsTexture bool
	// YSort sorts this layer's drawables (and any Y-sort tile layers in Map) by effective Z, then world Y plus YSortOrigin.
	YSort bool
	// YSortOrigin shifts the Y-sort baseline for every object drawn in this layer when YSort is true.
	YSortOrigin float32
	// CacheScope optionally owns the retained *core.OffscreenImage when CacheAsTexture is true (falling back to BuiltScene.CacheScope when nil).
	CacheScope *core.Scope
	// Tilemap is the sprite batch for the layer's tilemap when it is a single grid of atlas frames (TilemapDoc.Tileset and Data), or nil.
	Tilemap *sprite.Batch
	// Map is the tilemap built from the layer's tilemap when it is a layered grid (TilemapDoc.TileLayers) or a Tiled or LDtk source, or nil. It holds the tileset's flags, properties, shapes, animations and terrains, so in the layer's coordinates it answers FlagsAt, TileProperties, TilesInRect and Raycast and serves tileshape.New; Draw draws only its tiles inside the view, and BuiltScene.Update animates them.
	Map *tilemap.Tilemap
	// ChunkStreams stream the tile layers of Map from the chunk files its tilemap names (TilemapDoc.Chunks), one per tile layer in order, or are nil when the tilemap holds its own tiles. Build loads the chunks the scene's view of the layer covers, through BuiltScene.Camera as Draw sees it, and BuiltScene.Update loads and unloads them as that view moves; the extra views given to UpdateWithViews do not stream chunks. A chunk the game edits keeps its edits when it unloads and loads again.
	ChunkStreams []*tilemap.ChunkStream
	// Batches are the sprite batches for the layer's sprite objects, grouped in exact Z order.
	Batches []*sprite.Batch
	// Emitters are the layer's built objects that carry a live 2D particle emitter (ObjectDoc.Particles), in document order.
	Emitters []*BuiltObject
	// Effects are the layer's built objects that carry a live particle effect player (ObjectDoc.Particles.Effect), in document order.
	Effects []*BuiltObject
	// Skeletons are the layer's built objects that carry a live 2D skeletal rig (BuiltObject.Skeleton), in Z order.
	Skeletons []*BuiltObject
	// Lines are the layer's built objects that carry a live 2D polyline mesh (BuiltObject.Line), in Z order.
	Lines []*BuiltObject
	// Polygons are the layer's built objects that carry a live 2D polygon mesh (BuiltObject.Polygon), in Z order.
	Polygons []*BuiltObject
	// TilingSprites are the layer's built objects that carry a live bounded repeating sprite (BuiltObject.TilingSprite), in Z order.
	TilingSprites []*BuiltObject
	// NineSlices are the layer's built objects that carry a live nine-slice panel (BuiltObject.NineSlice), in Z order.
	NineSlices []*BuiltObject
	// Graphics are the layer's built objects that carry a live 2D vector graphic (BuiltObject.Graphics), in Z order.
	Graphics []*BuiltObject
	// Objects are the layer's top-level built objects in document order; each one's descendants hang from BuiltObject.Children.
	Objects []*BuiltObject

	// drawItems interleaves sprite batches, particle emitters, skeletal rigs, polylines, polygons, tiling sprites, and nine-slices in exact ascending Z order.
	drawItems []layerDrawItem
	// drawables keeps every live drawable in exact ascending Z order so runtime inserts/removals maintain Z order and batch splitting.
	drawables []layerDrawable
	// batchPool recycles emptied sprite.Batch structs for zero-allocation steady-state spawning.
	batchPool         []*sprite.Batch
	isolateSlots      []uint64
	isolateLastTarget *core.Drawing
	isolateLastOps    int
	isolateTargetUses int
	texCache          *retainedTextureCache
	ysortTiles        []tilemap.YSortTile
	ysortDrawer       tilemap.YSortDrawer
	ysortEntries      []layerYSortEntry
	ysortSprites      []*sprite.Sprite
	// chunks is the streaming state shared by ChunkStreams, or nil.
	chunks *layerChunks
}

type layerDrawItem struct {
	batch        *sprite.Batch
	emitter      *BuiltObject
	effect       *BuiltObject
	effectSlot   int
	skel         *BuiltObject
	line         *BuiltObject
	poly         *BuiltObject
	tiling       *BuiltObject
	nineSlice    *BuiltObject
	graphics     *BuiltObject
	clipChildren *BuiltObject
	canvasGroup  *BuiltObject
	backBuffer   *BuiltObject
	customDraw   *BuiltObject
}

// BuiltObject is one object instantiated from an ObjectDoc.
type BuiltObject struct {
	// Doc is the source object definition.
	Doc *ObjectDoc
	// ID is the object's unique scene ID.
	ID string
	// Layer is the name of the layer containing this object.
	Layer string
	// Atlas is the resolved atlas for Sprite or Skeleton, or nil when the object has neither.
	Atlas *sprite.Atlas
	// Sprite is the live sprite drawn by its layer's batch, or nil when the object has no sprite. Its X, Y, Rotation, ScaleX, ScaleY and Alpha are the object's world values, composed through its ancestors.
	Sprite *sprite.Sprite
	// Skeleton is the live 2D skeletal rig built from the object's "skeletal" component, or nil when none is configured. Its root transform, flips, alpha and Z track the object's world values and BuiltScene.Update advances its playback.
	Skeleton *skeletal.Skeleton
	// Line is the live 2D polyline mesh built from the object's "line2d" component, or nil when none is configured.
	Line *sprite.Line
	// Polygon is the live 2D polygon mesh built from the object's "polygon2d" component, or nil when none is configured.
	Polygon *sprite.Polygon
	// TilingSprite is the live bounded repeating sprite built from the object's "tiling_sprite" component, or nil when none is configured.
	TilingSprite *sprite.TilingSprite
	// NineSlice is the live nine-slice panel built from the object's "nineslice" component, or nil when none is configured.
	NineSlice *sprite.NineSlice
	// NineSliceWidth and NineSliceHeight are the local destination dimensions of NineSlice from the "nineslice" component.
	NineSliceWidth  float32
	NineSliceHeight float32
	// Graphics is the live retained 2D vector graphic built from Doc.Graphics2D, or nil when none is configured.
	Graphics *sprite.Graphics
	// Material is the material resolved from Doc.Material, or nil when the object names none. When Doc.LocalMaterial is false it is the resolver's shared value, so an edit reloaded into it reaches every scene that uses it; when Doc.LocalMaterial is true it is an independent clone (resource.Clone) whose unmodified fields still follow hot reloads via SyncMaterials.
	Material *resource.Material
	// Emitter is the live 2D particle emitter built from Doc.Particles, or nil when the object has none. BuiltScene.Update steps it and BuiltScene.Draw draws it at the object's world transform, offset by the emitter file's x, y and rotation in the object's frame.
	Emitter *particles.Emitter
	// Effect is the live effect player built from Doc.Particles.Effect, or nil when the object has none. BuiltScene.Update steps it and BuiltScene.Draw draws it at the object's world transform, tinted by the object's and layer's modulate and alpha; BuiltObject.Sync and BuiltScene.SetParticleQuality keep its placement, tint and quality current.
	Effect *particles.EffectPlayer
	// SoundEmitter is the live 2D sound emitter built from Doc.Sound or the built-in "sound" component, or nil when the object has none.
	SoundEmitter *SoundEmitter2D
	// AudioListener2D is the live 2D audio listener built from the built-in "audio_listener2d" component, or nil when the object has none.
	AudioListener2D *AudioListener2D
	// Parent is the object this one is a child of, or nil for a top-level object.
	Parent *BuiltObject
	// Children are the object's built children in document order.
	Children []*BuiltObject
	// World is the object's transform composed with its ancestors', mapping its local space to its layer's space (World = Parent.World * local, or local directly when Doc.TopLevel is true).
	World math2d.Affine
	// WorldZ is the object's effective draw and hit-test Z order (Parent.WorldZ + Doc.Z when Doc.ZAsRelative is true and Parent != nil, else Doc.Z).
	WorldZ int
	// WorldAlpha is the object's alpha multiplied by every ancestor's.
	WorldAlpha float32
	// WorldModulate is the object's composed RGBA modulate color for its own drawables (parent inherited modulate * Doc.Modulate * Doc.SelfModulate); opaque white when untinted.
	WorldModulate core.Color
	// WorldVisible reports whether this object and every ancestor are visible; false skips drawing and hit testing for the entire subtree.
	WorldVisible bool
	// VisibilityLayers is the 32-bit visibility bitmask resolved from Doc.VisibilityLayers; 0 matches every cull mask.
	VisibilityLayers uint32
	// Hidden suppresses rendering of this object and its descendants without changing the document alpha.
	Hidden bool
	// LightMask is the 32-bit 2D light mask bitmask resolved from Doc.LightMask (inheriting parent or layer LightMask when unset); 0 marks an unlit object drawn right after its layer's light pass, above the layer's lit content.
	LightMask uint32
	// ClipChildren selects whether this object's non-transparent pixels clip its child subtree ("" or "disabled", "only", or "andDraw"), initialized from Doc.ClipChildren.
	// On an object built with clipChildren enabled ("only" or "andDraw"), setting ClipChildren to ClipChildrenDisabled (not "") disables runtime clipping and switches between "only" and "andDraw" immediately for both Draw and HitTest. Enabling clipping on an object built without it requires rebuilding the scene.
	ClipChildren ClipChildrenMode
	// CanvasGroup holds the offscreen subtree compositing settings cloned from Doc.CanvasGroup, or nil when not configured.
	// Runtime mutations to CanvasGroup take effect immediately on subsequent draws (falling back to Doc.CanvasGroup only when CanvasGroup is nil).
	CanvasGroup *CanvasGroupDoc
	// CanvasGroupColorMatrix optionally applies a runtime 4x5 color transform when compositing CanvasGroup.
	CanvasGroupColorMatrix *sprite.ColorMatrix
	// CanvasGroupShader optionally shades the composited CanvasGroup texture via Drawing.SetShader.
	CanvasGroupShader *core.ShaderPaint
	// CacheScope optionally owns the retained *core.OffscreenImage when CanvasGroup.CacheAsTexture is true (falling back to BuiltScene.CacheScope when nil).
	CacheScope *core.Scope
	// BackBufferCopy holds the mid-frame back-buffer copy settings from Doc.BackBufferCopy, or nil when not configured.
	BackBufferCopy *BackBufferCopyDoc
	// OnBackBufferCapture is optionally invoked during BuiltScene.Draw immediately after BackBufferCopy snapshots prior drawing.
	OnBackBufferCapture func(img core.ImageSource, bounds core.Bounds)
	// EventMode controls how this object participates in BuiltScene pointer hit-testing and BuiltPointerDispatcher routing.
	// Zero (scene.EventAuto) is interactive when this object or an ancestor defines pointer handlers or a non-auto Cursor.
	// scene.EventPassive skips this object as a direct target while still allowing Children to receive events.
	// scene.EventNone excludes this object and its entire subtree so pointer events pass through.
	EventMode scene.EventMode
	// HitMode selects how BuiltScene.HitTest tests this object's Sprite (HitAuto, HitBounds, HitShapes, or HitAlpha).
	HitMode HitMode
	// AlphaHitThreshold optionally sets the per-object pixel alpha threshold [1..255] for sprite alpha picking.
	// When > 0 and HitMode is HitAuto, alpha picking is enabled automatically for this object's Sprite.
	AlphaHitThreshold uint8
	// Cursor is the hover or drag cursor hint reported by BuiltPointerDispatcher.Cursor when this object is active.
	// Zero (core.CursorAuto) inherits from Parent or falls back to core.CursorDefault.
	Cursor core.Cursor
	// OnPointerCapture runs during scene.PhaseCapture as a pointer event descends toward this object or a descendant.
	OnPointerCapture func(ev *BuiltPointerEvent)
	// OnPointer runs during scene.PhaseTarget and scene.PhaseBubble for pointer events on this object or bubbling from descendants.
	OnPointer func(ev *BuiltPointerEvent)
	// OnPointerDown runs during target/bubble for PointerDown events.
	OnPointerDown func(ev *BuiltPointerEvent)
	// OnPointerUp runs during target/bubble for PointerUp events.
	OnPointerUp func(ev *BuiltPointerEvent)
	// OnPointerMove runs during target/bubble for PointerMove events.
	OnPointerMove func(ev *BuiltPointerEvent)
	// OnPointerEnter runs when a pointer enters this object or its subtree (does not bubble).
	OnPointerEnter func(ev *BuiltPointerEvent)
	// OnPointerLeave runs when a pointer leaves this object and its subtree (does not bubble).
	OnPointerLeave func(ev *BuiltPointerEvent)
	// OnPointerCancel runs during target/bubble for PointerCancel events.
	OnPointerCancel func(ev *BuiltPointerEvent)
	// OnWheel runs during target/bubble for PointerWheel events.
	OnWheel func(ev *BuiltPointerEvent)

	syncLocalMat            func()
	inheritedModulate       core.Color
	hasInheritedMod         bool
	worldHidden             bool
	emitterBaseX            float32
	emitterBaseY            float32
	emitterBaseRot          float32
	emitterZ                int
	tilingBaseAlpha         float32
	tilingBaseTint          core.Color
	tilingBaseBlend         core.CompositeOp
	nineSliceBaseAlpha      float32
	nineSliceBaseTint       core.Color
	nineSliceBaseBlend      core.CompositeOp
	graphicsBaseAlpha       float32
	graphicsBaseTint        core.Color
	graphicsBaseBlend       core.CompositeOp
	graphicsSheared         bool
	skeletonSheared         bool
	tilingSheared           bool
	lineBaseBlend           core.CompositeOp
	polyBaseBlend           core.CompositeOp
	clipActiveBuilt         bool
	clipSelfDrawables       []layerDrawable
	clipChildDrawables      []layerDrawable
	clipSelfItems           []layerDrawItem
	clipChildItems          []layerDrawItem
	clipMaskSlots           []uint64
	clipChildSlots          []uint64
	clipDepth               int
	clipLastTarget          *core.Drawing
	clipLastTargetOps       int
	clipTargetUses          int
	clipOwner               *BuiltObject
	cgAlpha                 float32
	cgModulate              core.Color
	cgDrawables             []layerDrawable
	cgDrawItems             []layerDrawItem
	cgSlots                 []uint64
	cgDepth                 int
	cgLastTarget            *core.Drawing
	cgLastTargetOps         int
	cgTargetUses            int
	cgOwner                 *BuiltObject
	cgCache                 *retainedTextureCache
	backBufferImage         core.ImageSource
	backBufferBounds        core.Bounds
	bbcCapSlots             []uint64
	bbcPassSlots            []uint64
	customDraw              func(d *core.Drawing)
	freed                   bool
	pendingFree             bool
	freeing                 bool
	inactive                bool
	particlesRunning        bool
	particlesOnFinished     string
	particlesFinished       bool
	particlesAttachTarget   *BuiltObject
	particlesAttachBone     string
	particlesFollow         *ParticlesFollowDoc
	particlesPendingPrewarm time.Duration
	particlesPendingPlay    bool
	world                   *entities.World
	entity                  entities.Entity
	signals                 *Signals
	scripts                 ScriptBinder
	scene                   *BuiltScene
	poolSlot                *instancePoolSlot
}

func (bo *BuiltObject) isDead() bool {
	return bo == nil || bo.freed || bo.pendingFree || bo.freeing
}

// Build validates doc, resolves its referenced atlases and tilemaps through resolver, and returns a BuiltScene ready to draw. A single grid of atlas frames becomes a sprite batch (BuiltLayer.Tilemap); a layered grid, with the YAML tileset it names read through a FileResolver, and a Tiled or LDtk source, read through a TilemapResolver when the resolver implements one and otherwise through a FileResolver, become a tilemap.Tilemap (BuiltLayer.Map). A scene that instances or inherits other scene files (SceneDoc.RefersToScenes) is first resolved with Resolve, which loads them through resolver when it implements SceneResolver.
func Build(doc *SceneDoc, resolver AssetResolver) (*BuiltScene, error) {
	return buildScene(doc, resolver, nil, "")
}

func buildScene(doc *SceneDoc, resolver AssetResolver, persist *save.Persistence, persistScenePath string) (*BuiltScene, error) {
	if err := Validate(doc); err != nil {
		return nil, err
	}
	clonedDoc := false
	if doc.RefersToScenes() {
		scenes, _ := resolver.(SceneResolver)
		resolved, err := Resolve(doc, scenes)
		if err != nil {
			return nil, err
		}
		doc = resolved
		clonedDoc = true
	}
	if !clonedDoc && docHasTilesetFile(doc) {
		doc = doc.Clone()
	}

	var visTable *VisibilityLayerTable
	if vr, ok := resolver.(VisibilityLayerResolver); ok {
		visTable = vr.VisibilityLayers()
	}
	worldGrav2D, worldGrav3D := resolveProjectPhysicsGravity(resolver)
	if doc.Physics3D != nil && doc.Physics3D.Gravity != nil {
		// The scene's physics3d.gravity overrides game.yaml's physics.gravity3D for particle world gravity, as it does for the 3D physics world.
		g := doc.Physics3D.Gravity
		worldGrav3D = math3d.Vec3{X: g[0], Y: g[1], Z: g[2]}
	}

	totalObjs, totalSprites, totalChildRefs := countDocObjects(doc)
	built := &BuiltScene{
		Doc:                  doc,
		Modulate:             opaqueWhite,
		Objects:              make(map[string]*BuiltObject, totalObjs),
		Persistence:          persist,
		PersistenceScenePath: persistScenePath,
		visTable:             visTable,
		worldGravity2D:       worldGrav2D,
		worldGravity3D:       worldGrav3D,
		resolver:             resolver,
		sceneTileResolver:    resolver,
	}
	var objAlloc buildSlab
	if totalObjs > 0 {
		objAlloc.objs = make([]BuiltObject, totalObjs)
	}
	if totalSprites > 0 {
		objAlloc.sprites = make([]sprite.Sprite, totalSprites)
	}
	if totalChildRefs > 0 {
		objAlloc.childRefs = make([]*BuiltObject, totalChildRefs)
	}
	if doc.Modulate != "" {
		c, err := parseHexColor(doc.Modulate)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: modulate %w", err)
		}
		built.Modulate = c
	}
	built.initDataLayers(doc, resolver)
	// pathDoc keeps every object a data layer leaves unloaded, so a FieldError path counts the objects as the scene lists them.
	pathDoc := doc
	if len(doc.DataLayers) > 0 {
		// Clone doc so unloaded data-layer objects can be kept in blueprints without mutating the caller's SceneDoc.
		doc = doc.Clone()
		built.Doc = doc
		for i := range doc.Layers {
			ld := &doc.Layers[i]
			ld.Objects = built.prepareLayerDataLayerObjects(ld.Name, "", []string{"layers", smallItoa(i), "objects"}, ld.Objects, DataLayerActive)
		}
		built.prepareDataLayerConnections(doc)
	}
	if doc.BackgroundColor != "" {
		c, err := csscolor.Parse(doc.BackgroundColor)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: backgroundColor %q: %w", doc.BackgroundColor, err)
		}
		built.BackgroundColor = c
		built.HasBackground = true
	}
	if doc.AmbientColor != "" {
		c, err := csscolor.Parse(doc.AmbientColor)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: ambientColor %q: %w", doc.AmbientColor, err)
		}
		built.AmbientColor = c
		built.HasAmbient = true
	}
	if doc.Camera != nil {
		built.Camera = doc.Camera.Clone()
	}

	atlases := make(map[string]*sprite.Atlas)
	getAtlas := func(name string) (*sprite.Atlas, error) {
		if a, ok := atlases[name]; ok {
			return a, nil
		}
		if resolver == nil {
			return nil, fmt.Errorf("sceneformat: cannot resolve atlas %q with nil resolver", name)
		}
		a, err := resolver.Atlas(name)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: resolve atlas %q: %w", name, err)
		}
		if a == nil {
			return nil, fmt.Errorf("sceneformat: resolver returned nil atlas for %q", name)
		}
		atlases[name] = a
		return a, nil
	}

	materials := make(map[string]*resource.Material)
	getMaterial := func(path string) (*resource.Material, error) {
		if m, ok := materials[path]; ok {
			return m, nil
		}
		mr, ok := resolver.(MaterialResolver)
		if !ok {
			return nil, fmt.Errorf("sceneformat: material %q requires a MaterialResolver", path)
		}
		m, err := mr.Material(path)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: resolve material %q: %w", path, err)
		}
		if m == nil {
			return nil, fmt.Errorf("sceneformat: resolver returned nil material for %q", path)
		}
		materials[path] = m
		return m, nil
	}

	particleConfigs := make(map[string]particles.Config)
	getParticles := func(file string) (particles.Config, error) {
		if cfg, ok := particleConfigs[file]; ok {
			return cfg, nil
		}
		if pr, ok := resolver.(ParticlesResolver); ok {
			cfg, err := pr.Particles(file)
			if err != nil {
				return particles.Config{}, fmt.Errorf("sceneformat: resolve particles %q: %w", file, err)
			}
			particleConfigs[file] = cfg
			return cfg, nil
		}
		fr, ok := resolver.(FileResolver)
		if !ok {
			return particles.Config{}, fmt.Errorf("sceneformat: particles %q requires a ParticlesResolver or FileResolver (such as FSAssets)", file)
		}
		data, err := fr.ReadFile(file)
		if err != nil {
			return particles.Config{}, fmt.Errorf("sceneformat: read particles %q: %w", file, err)
		}
		cfg, err := particles.UnmarshalConfigYAML(data)
		if err != nil {
			return particles.Config{}, fmt.Errorf("sceneformat: parse particles %q: %w", file, loaderr.WithFile(err, file))
		}
		particleConfigs[file] = cfg
		return cfg, nil
	}

	getSkeleton := makeSkeletonLoader(resolver)
	tiles := &tilemapBuilder{doc: doc, resolver: resolver, getAtlas: getAtlas, tilesets: make(map[string]*tilemap.TilesetDoc)}

	getMeshSurface := makeMeshSurfaceLoader(resolver)
	getParticles3D := makeParticles3DLoader(resolver, getMeshSurface)
	getEffect := makeEffectLoader(resolver)

	// Sort layer indices stably by Order so doc.Layers is never mutated.
	order := make([]int, len(doc.Layers))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		return cmp.Compare(doc.Layers[i].Order, doc.Layers[j].Order)
	})

	built.Layers = make([]*BuiltLayer, 0, len(doc.Layers))
	for _, idx := range order {
		ld := &doc.Layers[idx]
		layerTint := opaqueWhite
		if ld.Tint != "" {
			c, err := parseHexColor(ld.Tint)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: layer %q tint %w", ld.Name, err)
			}
			layerTint = c
		}
		var layerVisMask uint32
		if visTable != nil && len(ld.VisibilityLayers) > 0 {
			mask, err := visTable.Mask(ld.VisibilityLayers...)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: layer %q: %w", ld.Name, err)
			}
			layerVisMask = mask
		}
		bl := &BuiltLayer{
			Doc:                  ld,
			Name:                 ld.Name,
			Space:                ld.EffectiveSpace(),
			Order:                ld.Order,
			Visible:              ld.IsVisible(),
			Tint:                 layerTint,
			Opacity:              ld.EffectiveOpacity(),
			ParallaxX:            ld.EffectiveParallaxX(),
			ParallaxY:            ld.EffectiveParallaxY(),
			AutoscrollX:          ld.AutoscrollX,
			AutoscrollY:          ld.AutoscrollY,
			Scale:                ld.EffectiveScale(),
			Rotation:             ld.Rotation,
			VisibilityLayers:     layerVisMask,
			LightMask:            ld.EffectiveLightMask(),
			RepeatX:              ld.RepeatX,
			RepeatY:              ld.RepeatY,
			RepeatWidth:          ld.RepeatWidth,
			RepeatHeight:         ld.RepeatHeight,
			IgnoreCameraZoom:     ld.IgnoreCameraZoom,
			IgnoreCameraRotation: ld.IgnoreCameraRotation,
			LimitBeginX:          clonePtr(ld.LimitBeginX),
			LimitBeginY:          clonePtr(ld.LimitBeginY),
			LimitEndX:            clonePtr(ld.LimitEndX),
			LimitEndY:            clonePtr(ld.LimitEndY),
			FollowViewport:       ld.FollowViewport,
			FollowViewportScale:  ld.EffectiveFollowViewportScale(),
			Isolate:              ld.Isolate,
			CacheAsTexture:       ld.CacheAsTexture,
			YSort:                ld.YSort,
			YSortOrigin:          ld.YSortOrigin,
			Objects:              make([]*BuiltObject, 0, len(ld.Objects)),
		}

		if ld.Tilemap != nil {
			tmW, tmH, err := tiles.build(bl, ld.Tilemap, []string{"layers", smallItoa(idx), "tilemap"})
			if err != nil {
				return nil, err
			}
			if bl.chunks != nil {
				if err := built.streamChunks(bl); err != nil {
					return nil, bl.chunks.loc.err(err, "chunks", "dir")
				}
			}
			if bl.RepeatX && bl.RepeatWidth == 0 {
				bl.RepeatWidth = tmW
			}
			if bl.RepeatY && bl.RepeatHeight == 0 {
				bl.RepeatHeight = tmH
			}
		}
		if bl.RepeatX && bl.RepeatWidth == 0 {
			bl.RepeatWidth = doc.VirtualWidth
		}
		if bl.RepeatY && bl.RepeatHeight == 0 {
			bl.RepeatHeight = doc.VirtualHeight
		}

		layerObjs, _, _ := countObjectsRec(ld.Objects)
		drawables := make([]layerDrawable, 0, layerObjs)
		for j := range ld.Objects {
			bo, err := buildObject(built, bl, nil, &ld.Objects[j], &objAlloc, resolver, getAtlas, getMaterial, getParticles, getParticles3D, getMeshSurface, getEffect, getSkeleton, &drawables)
			if err != nil {
				return nil, locateObjectField(err, func(id string) []string { return docObjectPath(pathDoc, idx, id) })
			}
			bl.Objects = append(bl.Objects, bo)
		}
		if len(doc.DataLayers) > 0 {
			for _, bo := range bl.Objects {
				built.applyInitialDataLayerActivity(bo, DataLayerActive)
			}
			bl.rebuildCanvasGroupDrawItems()
		}

		bl.Batches, bl.Skeletons, bl.Lines, bl.Polygons, bl.TilingSprites, bl.NineSlices, bl.Graphics, bl.drawItems = groupLayerDrawables(drawables)
		bl.drawables = drawables
		for _, bo := range bl.Objects {
			bl.appendSubtreeSkeletons(bo)
		}
		built.Layers = append(built.Layers, bl)
	}

	if err := built.finalizeParticlesAttach(pathDoc); err != nil {
		return nil, err
	}

	built.lightResolver = resolver
	lights, lightByObj, dirLightByObj, occluderOwner, err := buildLights2DTracked(built, resolver)
	if err != nil {
		return nil, err
	}
	built.Lights2D = lights
	built.appliedLighting2D = doc.Lighting2D.Clone()
	built.lightByObj = lightByObj
	built.dirLightByObj = dirLightByObj
	built.occluderOwner = occluderOwner

	navBake, navMesh, tiledNav, navTileSize, trackedObs, err := buildNav2D(built, true)
	if err != nil {
		return nil, err
	}
	built.NavBake2D = navBake
	built.NavMesh2D = navMesh
	built.TiledNavMesh2D = tiledNav
	built.navTileSize2D = navTileSize
	built.navObstacles2D = trackedObs

	notifiers, err := extractScreenNotifiers(built)
	if err != nil {
		return nil, err
	}
	built.Notifiers = notifiers
	if len(notifiers) > 0 {
		built.notifierByObject = make(map[*BuiltObject]*ScreenNotifier, len(notifiers))
		for _, n := range notifiers {
			built.notifierByObject[n.Object] = n
		}
	}

	paths2D, pathFollowers, pathFollowerByID, err := extractPaths2D(built)
	if err != nil {
		return nil, err
	}
	built.Paths2D = paths2D
	built.PathFollowers = pathFollowers
	built.pathFollowerByID = pathFollowerByID

	behaviors, behaviorByID, err := extractBehaviors(built)
	if err != nil {
		return nil, err
	}
	built.behaviors = behaviors
	built.behaviorByID = behaviorByID

	soundEmitters, err := extractBuiltSoundEmitters2D(built, resolver)
	if err != nil {
		return nil, err
	}
	built.SoundEmitters = soundEmitters
	audioListeners2D, err := extractBuiltAudioListeners2D(built)
	if err != nil {
		return nil, err
	}
	built.AudioListeners2D = audioListeners2D
	if zones := ExtractSoundZones2D(doc); len(zones) > 0 {
		built.SoundZones = sound.NewZoneRouter(doc.SoundZoneDefaultBus, zones...)
	}

	controllers, controllerByID, err := extractControllers(built, resolver)
	if err != nil {
		return nil, wrapControllerComponentFieldErr(err, pathDoc)
	}
	built.controllers = controllers
	built.controllerByID = controllerByID
	if err := built.initSceneTiles(); err != nil {
		return nil, err
	}

	mapEvents, mapEventByID, err := extractMapEvents(built, resolver)
	if err != nil {
		return nil, err
	}
	built.mapEvents = mapEvents
	built.mapEventByID = mapEventByID

	remoteTransforms, remoteByObj, err := extractRemoteTransforms2D(built)
	if err != nil {
		return nil, err
	}
	built.RemoteTransforms2D = remoteTransforms
	built.remoteTransformByObject = remoteByObj
	built.SyncRemoteTransforms2D()
	if err := bindParticleTilemapColliders(built); err != nil {
		return nil, err
	}
	return built, nil
}

func bindParticleTilemapColliders(built *BuiltScene) error {
	var cache map[string]particles.Collider
	for _, bl := range built.Layers {
		for _, bo := range bl.Emitters {
			if err := bindOneParticleTilemapCollider(built, bl, bo, &cache); err != nil {
				return err
			}
		}
		for _, bo := range bl.Effects {
			if err := bindOneParticleTilemapCollider(built, bl, bo, &cache); err != nil {
				return err
			}
		}
	}
	return nil
}

func bindOneParticleTilemapCollider(built *BuiltScene, bl *BuiltLayer, bo *BuiltObject, cache *map[string]particles.Collider) error {
	if bo == nil || bo.Doc == nil || bo.Doc.Particles == nil || bo.Doc.Particles.Collision == nil {
		return nil
	}
	layerName := bo.Doc.Particles.Collision.Tilemap
	if layerName == "" {
		return nil
	}
	var col particles.Collider
	if cache != nil && *cache != nil {
		col = (*cache)[layerName]
	}
	if col == nil {
		target := built.Layer(layerName)
		if target == nil {
			return objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles collision tilemap layer %q not found", layerName), "particles", "collision", "tilemap")
		}
		if target.Map == nil {
			return objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles collision tilemap layer %q has no tilemap with tile flags", layerName), "particles", "collision", "tilemap")
		}
		m := target.Map
		if !(m.TileWidth > 0) {
			return objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles collision tilemap layer %q has non-positive tile width", layerName), "particles", "collision", "tilemap")
		}
		if m.Orientation != tilemap.OrientationOrthogonal {
			return objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles collision tilemap layer %q is not orthogonal; particle tile collision needs an orthogonal tilemap", layerName), "particles", "collision", "tilemap")
		}
		if m.TileHeight != m.TileWidth {
			return objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles collision tilemap layer %q has %gx%g tiles; particle tile collision needs square tiles", layerName, m.TileWidth, m.TileHeight), "particles", "collision", "tilemap")
		}
		col = &particles.TileGridCollider{
			TileSize: m.TileWidth,
			OriginX:  float32(m.Origin.X),
			OriginY:  float32(m.Origin.Y),
			SolidAt: func(col, row int) bool {
				return m.FlagsAt(col, row)&tilemap.TileSolid != 0
			},
		}
		if cache != nil {
			if *cache == nil {
				*cache = make(map[string]particles.Collider)
			}
			(*cache)[layerName] = col
		}
	}
	if bo.Emitter != nil {
		if bo.Emitter.Collision.Collider != nil {
			bo.Emitter.Collision.Collider = particles.MultiCollider{bo.Emitter.Collision.Collider, col}
		} else {
			bo.Emitter.Collision.Collider = col
		}
	}
	if bo.Effect != nil {
		bo.Effect.SetCollider(col)
	}
	return nil
}

type layerDrawable struct {
	z            int
	sprite       *BuiltObject
	emitter      *BuiltObject
	effect       *BuiltObject
	effectSlot   int
	skel         *BuiltObject
	line         *BuiltObject
	poly         *BuiltObject
	tiling       *BuiltObject
	nineSlice    *BuiltObject
	graphics     *BuiltObject
	clipChildren *BuiltObject
	canvasGroup  *BuiltObject
	backBuffer   *BuiltObject
	customDraw   *BuiltObject
}

type buildSlab struct {
	objs      []BuiltObject
	objIdx    int
	sprites   []sprite.Sprite
	sprIdx    int
	childRefs []*BuiltObject
	childIdx  int
}

func (s *buildSlab) newObject() *BuiltObject {
	if s != nil && s.objIdx < len(s.objs) {
		bo := &s.objs[s.objIdx]
		s.objIdx++
		return bo
	}
	return &BuiltObject{}
}

func (s *buildSlab) allocSprite() *sprite.Sprite {
	if s != nil && s.sprIdx < len(s.sprites) {
		p := &s.sprites[s.sprIdx]
		s.sprIdx++
		return p
	}
	return &sprite.Sprite{}
}

func (s *buildSlab) allocChildren(n int) []*BuiltObject {
	if s != nil && s.childIdx+n <= len(s.childRefs) {
		res := s.childRefs[s.childIdx : s.childIdx+n : s.childIdx+n]
		s.childIdx += n
		return res
	}
	return make([]*BuiltObject, n)
}

func (bo *BuiltObject) computeWorldZ() int {
	if bo == nil || bo.Doc == nil {
		return 0
	}
	z := bo.Doc.Z
	if bo.Doc.ZAsRelative && bo.Parent != nil {
		z += bo.Parent.WorldZ
	}
	bo.WorldZ = z
	return z
}

// makeMeshSurfaceLoader returns a caching loader of the triangle surfaces 3D particle mesh shapes emit from, read through resolver's ModelResolver or FileResolver.
func makeMeshSurfaceLoader(resolver AssetResolver) func(string) (*particles.MeshSurface3D, error) {
	cache := make(map[string]*particles.MeshSurface3D)
	return func(file string) (*particles.MeshSurface3D, error) {
		if s, ok := cache[file]; ok {
			return s, nil
		}
		var doc *gltf.Document
		var err error
		if mr, ok := resolver.(ModelResolver); ok {
			doc, err = mr.Model(file)
		} else if fr, ok := resolver.(FileResolver); ok {
			doc, err = gltf.LoadModelFS(fileResolverFS{fr: fr}, file)
		} else {
			return nil, errors.New("sceneformat: loading a particle mesh requires a ModelResolver or FileResolver (such as FSAssets)")
		}
		if err != nil {
			return nil, err
		}
		s := particles.NewMeshSurface3D(doc.DrawableTriangles())
		cache[file] = s
		return s, nil
	}
}

// makeParticles3DLoader returns a caching loader of 3D particle emitter files read through resolver's FileResolver, resolving their mesh shapes through getMeshSurface and their point caches through the same FileResolver.
func makeParticles3DLoader(resolver AssetResolver, getMeshSurface func(string) (*particles.MeshSurface3D, error)) func(string) (particles.Emitter3DConfig, error) {
	cache := make(map[string]particles.Emitter3DConfig)
	return func(file string) (particles.Emitter3DConfig, error) {
		if cfg, ok := cache[file]; ok {
			return cfg, nil
		}
		fr, ok := resolver.(FileResolver)
		if !ok {
			return particles.Emitter3DConfig{}, fmt.Errorf("sceneformat: 3D particles %q requires a FileResolver (such as FSAssets)", file)
		}
		data, err := fr.ReadFile(file)
		if err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("sceneformat: read 3D particles %q: %w", file, err)
		}
		cfg, err := particles.UnmarshalConfig3DYAMLWith(data, particles.Config3DOptions{ResolveMeshSurface: getMeshSurface})
		if err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("sceneformat: parse 3D particles %q: %w", file, loaderr.WithFile(err, file))
		}
		if err := particles.ResolvePointCaches3D(&cfg, fr.ReadFile); err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("sceneformat: 3D particles %q: %w", file, loaderr.WithFile(err, file))
		}
		if err := particles.LoadFieldFiles3D(fileResolverFS{fr}, &cfg); err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("sceneformat: 3D particles %q: %w", file, loaderr.WithFile(err, file))
		}
		cache[file] = cfg
		return cfg, nil
	}
}

// makeEffectLoader returns a caching loader of particle effect files read through resolver's FileResolver.
func makeEffectLoader(resolver AssetResolver) func(string) (*particles.Effect, error) {
	cache := make(map[string]*particles.Effect)
	return func(file string) (*particles.Effect, error) {
		if e, ok := cache[file]; ok {
			return e, nil
		}
		fr, ok := resolver.(FileResolver)
		if !ok {
			return nil, fmt.Errorf("sceneformat: effect %q requires a FileResolver (such as FSAssets)", file)
		}
		data, err := fr.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: read effect %q: %w", file, err)
		}
		e, err := particles.UnmarshalEffectYAML(data)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: parse effect %q: %w", file, loaderr.WithFile(err, file))
		}
		cache[file] = &e
		return &e, nil
	}
}

// buildObject builds od under parent (nil for a top-level object), composing its world transform, then builds its children. It records every built object in built.Objects and appends the ones with a sprite, particle emitter, or skeletal rig to drawables in depth-first order, each parent before its children.
func buildObject(built *BuiltScene, bl *BuiltLayer, parent *BuiltObject, od *ObjectDoc, slab *buildSlab, resolver AssetResolver, getAtlas func(string) (*sprite.Atlas, error), getMaterial func(string) (*resource.Material, error), getParticles func(string) (particles.Config, error), getParticles3D func(string) (particles.Emitter3DConfig, error), getMeshSurface func(string) (*particles.MeshSurface3D, error), getEffect func(string) (*particles.Effect, error), getSkeleton func(string) (*skeletal.SkeletonData, error), drawables *[]layerDrawable) (*BuiltObject, error) {
	bo := slab.newObject()
	*bo = BuiltObject{
		Doc:            od,
		ID:             od.ID,
		Layer:          bl.Name,
		scene:          built,
		Parent:         parent,
		World:          od.LocalTransform(),
		LightMask:      bl.LightMask,
		ClipChildren:   od.ClipChildren,
		CanvasGroup:    od.CanvasGroup.Clone(),
		BackBufferCopy: od.BackBufferCopy.Clone(),
	}
	if parent != nil && !od.TopLevel {
		bo.World = parent.World.Mul(bo.World)
	}
	z := bo.computeWorldZ()
	if err := bo.computeAppearance(parent, od, built.visTable); err != nil {
		return nil, objectErr(bl.Name, od.ID, err)
	}
	targetDrawables := drawables
	var cgDrawables []layerDrawable
	if bo.CanvasGroup != nil {
		targetDrawables = &cgDrawables
	}
	var clipSelfDrawables []layerDrawable
	var clipChildDrawables []layerDrawable
	ownDrawables := targetDrawables
	childDrawables := targetDrawables
	if m := od.EffectiveClipChildren(); m == ClipChildrenOnly || m == ClipChildrenAndDraw {
		bo.clipActiveBuilt = true
		ownDrawables = &clipSelfDrawables
		childDrawables = &clipChildDrawables
	}
	if od.Material != "" {
		mat, err := getMaterial(od.Material)
		if err != nil {
			return nil, objectErr(bl.Name, od.ID, err)
		}
		if od.LocalMaterial {
			bo.Material = cloneMaterialCopy(mat)
			baseMat := cloneMaterialCopy(mat)
			srcMat := mat
			bo.syncLocalMat = func() {
				syncLocalMaterial(bo.Material, srcMat, &baseMat)
			}
		} else {
			bo.Material = mat
		}
		built.materialed = append(built.materialed, bo)
	}
	if od.Sprite != nil {
		atlas, err := getAtlas(od.Sprite.Atlas)
		if err != nil {
			return nil, objectFieldErr(bl.Name, od.ID, err, "sprite", "atlas")
		}
		frame, ok := atlas.Frames[od.Sprite.Frame]
		if !ok {
			return nil, objectFieldErr(bl.Name, od.ID, &missingFrameError{atlas: od.Sprite.Atlas, frame: od.Sprite.Frame}, "sprite", "frame")
		}
		sp := slab.allocSprite()
		*sp = sprite.NewSprite(frame)
		if parent == nil || od.TopLevel {
			// A top-level object draws with its own fields (clamped to limits) without a round trip through a matrix.
			sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY = od.clampedTransform2D()
			sp.SkewX, sp.SkewY = od.SkewX, od.SkewY
		} else {
			sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY, sp.SkewX, sp.SkewY = decomposeSpriteTransform(bo.World)
		}
		sp.OriginX, sp.OriginY = od.SpriteOrigin(frame)
		sp.FlipX = od.FlipX
		sp.FlipY = od.FlipY
		sp.Z = z
		bo.Atlas = atlas
		bo.Sprite = sp
		bo.syncSpriteAppearance()
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, sprite: bo})
	}
	if err := buildObjectParticles(bl.Name, parent, bo, od, resolver, getAtlas, getParticles, getParticles3D, getMeshSurface, getEffect, true); err != nil {
		return nil, err
	}
	if bo.Effect != nil {
		bo.Effect.SetQuality(built.particleQuality())
		bl.Effects = append(bl.Effects, bo)
		*ownDrawables = appendEffectDrawables(*ownDrawables, bo)
	} else if bo.Emitter != nil {
		bl.Emitters = append(bl.Emitters, bo)
		*ownDrawables = append(*ownDrawables, layerDrawable{z: bo.emitterZ, emitter: bo})
	}
	if err := buildObjectSkeleton(bl, bo, resolver, getAtlas, getSkeleton); err != nil {
		return nil, err
	}
	if bo.Skeleton != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, skel: bo})
	}
	if err := buildObjectMesh2D(bl, bo, resolver); err != nil {
		return nil, err
	}
	if bo.Polygon != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, poly: bo})
	}
	if bo.Line != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, line: bo})
	}
	if err := buildObjectTilingAndNineSlice(bl, bo, resolver, getAtlas); err != nil {
		return nil, err
	}
	if bo.TilingSprite != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, tiling: bo})
	}
	if bo.NineSlice != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, nineSlice: bo})
	}
	if err := buildObjectGraphics2D(bl, bo); err != nil {
		return nil, err
	}
	if bo.Graphics != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, graphics: bo})
	}
	if bo.Material != nil {
		bo.syncMaterial()
	}
	if bo.BackBufferCopy != nil {
		*targetDrawables = append(*targetDrawables, layerDrawable{z: z, backBuffer: bo})
	}
	built.Objects[od.ID] = bo
	built.addObjectGroups(bo)
	if len(od.Children) > 0 {
		bo.Children = slab.allocChildren(len(od.Children))
		for i := range od.Children {
			child, err := buildObject(built, bl, bo, &od.Children[i], slab, resolver, getAtlas, getMaterial, getParticles, getParticles3D, getMeshSurface, getEffect, getSkeleton, childDrawables)
			if err != nil {
				return nil, err
			}
			bo.Children[i] = child
		}
	}
	if bo.clipActiveBuilt {
		_, _, _, _, _, _, _, bo.clipSelfItems = groupLayerDrawables(clipSelfDrawables)
		_, _, _, _, _, _, _, bo.clipChildItems = groupLayerDrawables(clipChildDrawables)
		bo.clipSelfDrawables = clipSelfDrawables
		bo.clipChildDrawables = clipChildDrawables
		for _, dr := range clipChildDrawables {
			if owner := dr.owner(); owner != nil && owner != bo {
				owner.clipOwner = bo
			}
		}
		*targetDrawables = append(*targetDrawables, layerDrawable{z: z, clipChildren: bo})
	}
	if bo.CanvasGroup != nil {
		_, _, _, _, _, _, _, bo.cgDrawItems = groupLayerDrawables(cgDrawables)
		bo.cgDrawables = cgDrawables
		for _, dr := range cgDrawables {
			if owner := dr.owner(); owner != nil && owner != bo {
				owner.cgOwner = bo
			}
		}
		*drawables = append(*drawables, layerDrawable{z: z, canvasGroup: bo})
	}
	return bo, nil
}

func checkParticleFrames(atlas *sprite.Atlas, atlasName string, cfg particles.Config) error {
	for _, fn := range cfg.FrameNames {
		if _, ok := atlas.Frames[fn]; !ok {
			return fmt.Errorf("particles atlas %q has no frame %q", atlasName, fn)
		}
	}
	for _, fn := range cfg.Flipbook.FrameNames {
		if _, ok := atlas.Frames[fn]; !ok {
			return fmt.Errorf("particles atlas %q has no flipbook frame %q", atlasName, fn)
		}
	}
	for _, sub := range cfg.SubEmitters {
		if err := checkParticleFrames(atlas, atlasName, sub.Config); err != nil {
			return err
		}
	}
	return nil
}

// buildObjectParticles builds od's particles onto bo at its world transform without registering them with a layer: an effect player (bo.Effect) for an effect file, or an emitter (bo.Emitter) for an emitter file, either taking the object's world Z (bo.WorldZ), modulate, alpha and visibility, and starting only when the object's particles autostart. Build and Instantiate share it so both build the same live particles, reporting a finished effect to bo.scene and taking its world gravity. When deferAttach is set and the particles attach to a bone, an autostarting effect waits to play and an emitter file waits to prewarm until finalizeParticlesAttach places them on the bone.
func buildObjectParticles(layer string, parent, bo *BuiltObject, od *ObjectDoc, resolver AssetResolver, getAtlas func(string) (*sprite.Atlas, error), getParticles func(string) (particles.Config, error), getParticles3D func(string) (particles.Emitter3DConfig, error), getMeshSurface func(string) (*particles.MeshSurface3D, error), getEffect func(string) (*particles.Effect, error), deferAttach bool) error {
	if od.Particles == nil {
		return nil
	}
	var atlas *sprite.Atlas
	if od.Particles.Atlas != "" {
		a, err := getAtlas(od.Particles.Atlas)
		if err != nil {
			return objectFieldErr(layer, od.ID, fmt.Errorf("particles atlas: %w", err), "particles", "atlas")
		}
		atlas = a
	}
	z := bo.WorldZ
	wx, wy, wrot := emitterWorldTransform(parent, od, bo.World)
	if od.Particles.Effect != "" {
		eff, err := getEffect(od.Particles.Effect)
		if err != nil {
			return objectErr(layer, od.ID, err)
		}
		// Each object gets its own parameter values; the loaded effect is shared by every object that names it.
		objectEffect := *eff
		objectEffect.Params = maps.Clone(eff.Params)
		for _, name := range slices.Sorted(maps.Keys(od.Particles.Params)) {
			if err := objectEffect.SetParamValue(name, od.Particles.Params[name]); err != nil {
				return objectErr(layer, od.ID, fmt.Errorf("particles params: %w", err))
			}
		}
		// ReadFile lets the effect's inline 3D emitters load the point caches their shapes name; it stays nil without a FileResolver, which NewEffectPlayer reports only when a point cache needs it.
		files := particles.EffectFiles{Particle2D: getParticles, Particle3D: getParticles3D, MeshSurface3D: getMeshSurface}
		if fr, ok := resolver.(FileResolver); ok {
			files.ReadFile = fr.ReadFile
		}
		player, err := particles.NewEffectPlayer(&objectEffect, files)
		if err != nil {
			return objectErr(layer, od.ID, err)
		}
		if atlas != nil {
			if err := player.SetAtlas(atlas); err != nil {
				return objectFieldErr(layer, od.ID, err, "particles", "atlas")
			}
		}
		onFin := od.Particles.OnFinished
		if onFin == "" {
			onFin = objectEffect.OnFinished
		}
		bo.particlesOnFinished = onFin
		bo.particlesRunning = od.Particles.EffectiveAutostart()
		if bo.scene != nil {
			player.SetWorldGravity2D(bo.scene.worldGravity2D.X, bo.scene.worldGravity2D.Y)
			player.SetWorldGravity3D(bo.scene.worldGravity3D)
		}
		player.SetTransform(wx, wy, wrot)
		player.OnFinished(func() { bo.scene.handleParticlesFinished(bo) })
		if bo.particlesRunning {
			if deferAttach && od.Particles.Attach != nil {
				bo.particlesPendingPlay = true
			} else {
				player.Play(wx, wy)
				player.SetTransform(wx, wy, wrot)
			}
		}
		bo.Effect = player
		bo.emitterZ = z
		bo.syncEffectAppearance()
		return nil
	}
	cfg, err := getParticles(od.Particles.File)
	if err != nil {
		return objectErr(layer, od.ID, err)
	}
	em := &particles.Emitter{}
	if atlas != nil {
		if err := checkParticleFrames(atlas, od.Particles.Atlas, cfg); err != nil {
			return objectFieldErr(layer, od.ID, err, "particles", "atlas")
		}
		em.Atlas = atlas
	}
	em.ReloadConfig(cfg)
	if bo.scene != nil {
		em.WorldGravityX = bo.scene.worldGravity2D.X
		em.WorldGravityY = bo.scene.worldGravity2D.Y
	}
	bo.emitterBaseX, bo.emitterBaseY, bo.emitterBaseRot = cfg.X, cfg.Y, cfg.Rotation
	em.X, em.Y, em.Rotation = bo.emitterPlacement(wx, wy, wrot)
	if z != 0 {
		em.Z = z
	}
	bo.particlesRunning = od.Particles.EffectiveAutostart()
	bo.particlesOnFinished = od.Particles.OnFinished
	if bo.particlesRunning && cfg.Prewarm > 0 {
		if deferAttach && od.Particles.Attach != nil {
			bo.particlesPendingPrewarm = cfg.Prewarm
		} else {
			em.Seek(cfg.Prewarm, particles.DefaultPrewarmStep)
		}
	}
	bo.Emitter = em
	bo.emitterZ = em.Z
	bo.syncEmitterAppearance()
	return nil
}

// appendEffectDrawables appends one drawable per emitter slot of bo's effect player, each at the object's Z plus the slot's own Z, so every slot sorts among the layer's drawables by its own Z.
func appendEffectDrawables(dst []layerDrawable, bo *BuiltObject) []layerDrawable {
	for slotIdx := range bo.Effect.SlotCount() {
		dst = append(dst, layerDrawable{z: bo.emitterZ + bo.Effect.SlotZ(slotIdx), effect: bo, effectSlot: slotIdx})
	}
	return dst
}

// emitterPlacement returns where a scene object's emitter sits when the object's world transform is (wx, wy, wrot): the emitter file's x, y and rotation are local to the object, the way an effect places its emitters, so the same file lands in the same place whether an object names it directly or through an effect.
func (bo *BuiltObject) emitterPlacement(wx, wy, wrot float32) (x, y, rot float32) {
	ox, oy := bo.emitterBaseX, bo.emitterBaseY
	if ox == 0 && oy == 0 {
		return wx, wy, wrot + bo.emitterBaseRot
	}
	sin, cos := math.Sincos(float64(wrot))
	return wx + float32(cos)*ox - float32(sin)*oy, wy + float32(sin)*ox + float32(cos)*oy, wrot + bo.emitterBaseRot
}

func emitterWorldTransform(parent *BuiltObject, od *ObjectDoc, world math2d.Affine) (x, y, rot float32) {
	if parent == nil || (od != nil && od.TopLevel) {
		cx, cy, crot, _, _ := od.clampedTransform2D()
		return cx, cy, crot
	}
	if pos, r, _, _, ok := world.Decompose(); ok {
		return pos.X, pos.Y, r
	}
	return world.Tx, world.Ty, float32(math.Atan2(float64(world.B), float64(world.A)))
}

// decomposeSpriteTransform splits m into translation, rotation, axis scales, and angular skew
// for sprite.Sprite so that Sprite.Transform reproduces m for every invertible affine transform
// (including sheared parent-child chains). For singular matrices with one zero column, the non-zero
// axis orientation and scale are preserved; for fully collapsed or rank-deficient matrices covering
// zero area, zero scales are returned.
func decomposeSpriteTransform(m math2d.Affine) (x, y, rot, sx, sy, skewX, skewY float32) {
	if pos, r, sc, sk, ok := m.Decompose(); ok {
		return pos.X, pos.Y, r, sc.X, sc.Y, sk.X, sk.Y
	}
	a, b, c, d := float64(m.A), float64(m.B), float64(m.C), float64(m.D)
	scaleX := math.Hypot(a, b)
	scaleY := math.Hypot(c, d)
	if scaleX > 1e-12 && scaleY == 0 {
		return m.Tx, m.Ty, float32(math.Atan2(b, a)), float32(scaleX), 0, 0, 0
	}
	if scaleX == 0 && scaleY > 1e-12 {
		return m.Tx, m.Ty, float32(math.Atan2(-c/scaleY, d/scaleY)), 0, float32(scaleY), 0, 0
	}
	return m.Tx, m.Ty, 0, 0, 0, 0, 0
}

// decomposeTRS splits m into a translation, a rotation and axis scales without skew, so that TRS(x, y, rot, sx, sy) equals m. When m's columns are not orthogonal but are parallel, m is rank-deficient (a transform under a parent collapsed to zero size along one axis, such as scaleX: 0) and covers no area, so it comes back with zero scales. decomposeTRS reports false when m's columns are neither orthogonal nor parallel (sheared).
func decomposeTRS(m math2d.Affine) (x, y, rot, sx, sy float32, ok bool) {
	a, b, c, d := float64(m.A), float64(m.B), float64(m.C), float64(m.D)
	scaleX := math.Hypot(a, b)
	scaleY := math.Hypot(c, d)
	if math.Abs(a*c+b*d) > 1e-4*scaleX*scaleY {
		if math.Abs(a*d-b*c) > 1e-4*scaleX*scaleY {
			return 0, 0, 0, 0, 0, false
		}
		return m.Tx, m.Ty, 0, 0, 0, true
	}
	if a*d-b*c < 0 {
		scaleY = -scaleY
	}
	switch {
	case scaleX > 1e-12:
		rot = float32(math.Atan2(b, a))
	case scaleY != 0:
		rot = float32(math.Atan2(-c/scaleY, d/scaleY))
	}
	return m.Tx, m.Ty, rot, float32(scaleX), float32(scaleY), true
}

// tilemapBuilder builds the tilemaps of one Build call's layers, reading each YAML tileset once.
type tilemapBuilder struct {
	doc      *SceneDoc
	resolver AssetResolver
	getAtlas func(string) (*sprite.Atlas, error)
	tilesets map[string]*tilemap.TilesetDoc
}

// build builds layer bl's tilemap tm, found at path in the document, into bl.Tilemap or bl.Map and returns the tilemap's pixel width and height. Its failures are *FieldError values at the field of the tilemap at fault, or at its source for a map loaded from one, except an LDtk level the source does not hold (tilemap.ErrLevelNotFound), which is at its level.
func (b *tilemapBuilder) build(bl *BuiltLayer, tm *TilemapDoc, path []string) (float32, float32, error) {
	resolved := tm
	if resolved.IsRef() {
		path = []string{"tilemaps", resolved.Ref}
		resolved = b.doc.Tilemaps[resolved.Ref]
	}
	loc := tilemapLoc{path: path}
	if resolved.IsExternal() {
		where := fmt.Sprintf("layer %q tilemap source %q", bl.Name, resolved.Source)
		loc.source = true
		// Tilemap(source) cannot receive a level, so a source that names one is always built by the loader here.
		if tr, ok := b.resolver.(TilemapResolver); ok && resolved.Level == "" {
			loaded, err := tr.Tilemap(resolved.Source)
			if err != nil {
				return 0, 0, loc.err(fmt.Errorf("sceneformat: %s: %w", where, err))
			}
			if loaded == nil {
				return 0, 0, loc.err(fmt.Errorf("sceneformat: %s returned nil", where))
			}
			if err := validateInlineTilemap(nil, fmt.Sprintf("layer %q tilemap %q", bl.Name, resolved.Source), loaded); err != nil {
				// The loaded grid is not part of the document, so its error is located at the source that names it.
				return 0, 0, loc.err(err.(*FieldError).Err)
			}
			if resolved.OffsetX != 0 || resolved.OffsetY != 0 {
				shifted := *loaded
				shifted.OffsetX += resolved.OffsetX
				shifted.OffsetY += resolved.OffsetY
				loaded = &shifted
			}
			resolved = loaded
		} else {
			m, err := b.external(where, resolved)
			if errors.Is(err, tilemap.ErrLevelNotFound) {
				// The source loaded, but it holds no level of that name, so the level field is the one at fault.
				return 0, 0, &FieldError{Path: at(loc.path, "level"), Err: err}
			}
			if err != nil {
				return 0, 0, loc.err(err)
			}
			bl.Map = m
			return float32(m.Width) * m.TileWidth, float32(m.Height) * m.TileHeight, nil
		}
	}
	if resolved.IsStreamed() {
		// A streamed map is unbounded, so it has no size to repeat by.
		return 0, 0, b.streamed(bl, resolved, loc)
	}
	if resolved.IsLayered() {
		m, err := b.layered(bl.Name, resolved, loc)
		if err != nil {
			return 0, 0, err
		}
		bl.Map = m
		return float32(m.Width) * m.TileWidth, float32(m.Height) * m.TileHeight, nil
	}
	if resolved.HasTilesetFile() {
		m, err := b.singleTileset(bl.Name, resolved, loc)
		if err != nil {
			return 0, 0, err
		}
		bl.Map = m
		return float32(m.Width) * m.TileWidth, float32(m.Height) * m.TileHeight, nil
	}
	batch, w, h, err := buildTilemapBatch(bl.Name, resolved, b.getAtlas, loc)
	if err != nil {
		return 0, 0, err
	}
	bl.Tilemap = batch
	return w, h, nil
}

// readFile reads the project file at p through the resolver's FileResolver.
func (b *tilemapBuilder) readFile(where, p string) ([]byte, error) {
	fr, ok := b.resolver.(FileResolver)
	if !ok {
		return nil, fmt.Errorf("sceneformat: %s: reading %q requires a FileResolver (such as FSAssets) or, for a tilemap source, a TilemapResolver", where, p)
	}
	data, err := fr.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: %s: read %q: %w", where, p, err)
	}
	return data, nil
}

// image returns the image at the project path p through the resolver's ImageResolver, or as a URI.
func (b *tilemapBuilder) image(p string) (core.ImageSource, error) {
	if ir, ok := b.resolver.(ImageResolver); ok {
		return ir.Image(p)
	}
	return core.ImageSource{URI: p}, nil
}

// external loads the Tiled or LDtk map that tm.Source names, through the resolver's FileResolver.
func (b *tilemapBuilder) external(where string, tm *TilemapDoc) (*tilemap.Tilemap, error) {
	ext := strings.ToLower(pathExt(tm.Source))
	if ext != ".tmj" && ext != ".tmx" && ext != ".ldtk" {
		return nil, fmt.Errorf("sceneformat: %s is not a Tiled map (.tmj, .tmx) or LDtk project (.ldtk)", where)
	}
	data, err := b.readFile(where, tm.Source)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(tm.Source)
	var m *tilemap.Tilemap
	if ext == ".ldtk" {
		var imgErr error
		var ldtkOpts tilemap.LDtkOptions
		if lr, ok := b.resolver.(LDtkOptionsResolver); ok {
			ldtkOpts = lr.LDtkOptions()
		}
		ldtkOpts.ResolveImage = func(rel string) core.ImageSource {
			img, err := b.image(path.Join(dir, rel))
			if err != nil && imgErr == nil {
				imgErr = fmt.Errorf("image %q: %w", path.Join(dir, rel), err)
			}
			return img
		}
		if ldtkOpts.LoadExternalLevel == nil {
			ldtkOpts.LoadExternalLevel = func(rel string) ([]byte, error) {
				p, perr := joinProjectRelPath(dir, rel)
				if perr != nil {
					return nil, perr
				}
				return b.readFile(where, p)
			}
		}
		m, err = tilemap.LoadLDtkWith(data, tm.Level, ldtkOpts)
		if err == nil {
			err = imgErr
		}
	} else {
		m, err = tilemap.LoadTiled(data, tilemap.TilesetLoader{
			LoadTileset: func(source string) ([]byte, error) {
				p, perr := joinProjectRelPath(dir, source)
				if perr != nil {
					return nil, perr
				}
				return b.readFile(where, p)
			},
			LoadTemplate: func(source string) ([]byte, error) {
				p, perr := joinProjectRelPath(dir, source)
				if perr != nil {
					return nil, perr
				}
				return b.readFile(where, p)
			},
			LoadImage: func(p string) (core.ImageSource, error) {
				joined, perr := joinProjectRelPath(dir, p)
				if perr != nil {
					return core.ImageSource{}, perr
				}
				return b.image(joined)
			},
		})
	}
	if err != nil {
		return nil, fmt.Errorf("sceneformat: %s: %w", where, withMapFile(err, tm.Source))
	}
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		m.Origin.X += core.Points(tm.OffsetX)
		m.Origin.Y += core.Points(tm.OffsetY)
	}
	return m, nil
}

// withMapFile names the file of a *loaderr.Error from loading the Tiled map or LDtk project at the project path source: source itself for an error in the map, or the project path of the external tileset, template or level file (.ldtkl) an error already names relative to source's directory.
func withMapFile(err error, source string) error {
	if e, ok := err.(*loaderr.Error); ok && e != nil && e.File != "" {
		c := *e
		c.File = path.Join(path.Dir(source), e.File)
		return &c
	}
	return loaderr.WithFile(err, source)
}

// tileset returns the YAML tileset at the project path p, reading and parsing it on first use.
func (b *tilemapBuilder) tileset(where, p string) (*tilemap.TilesetDoc, error) {
	if ts, ok := b.tilesets[p]; ok {
		return ts, nil
	}
	data, err := b.readFile(where, p)
	if err != nil {
		return nil, err
	}
	ts, err := tilemap.ParseTileset(data)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: %s: %w", where, loaderr.WithFile(err, p))
	}
	b.tilesets[p] = ts
	return ts, nil
}

// layered builds the layered grid tm of layer layerName, located by loc, into a tilemap.Tilemap: its tileset at GID 1, then its tile layers in order.
func (b *tilemapBuilder) layered(layerName string, tm *TilemapDoc, loc tilemapLoc) (*tilemap.Tilemap, error) {
	where := fmt.Sprintf("layer %q tilemap", layerName)
	doc, err := b.tileset(where, tm.TilesetFile)
	if err != nil {
		return nil, loc.err(err, "tilesetFile")
	}
	m := tilemap.New(tm.Width, tm.Height, float32(tm.TileWidth), float32(tm.TileHeight))
	applyTilemapProjection(m, tm)
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		m.Origin = core.Point{X: core.Points(tm.OffsetX), Y: core.Points(tm.OffsetY)}
	}
	assets := tilemap.TilesetAssets{Image: b.image, Atlas: b.getAtlas}
	if _, err := m.AddTilesetDoc(doc, 1, assets); err != nil {
		return nil, loc.err(fmt.Errorf("sceneformat: %s tileset %q: %w", where, tm.TilesetFile, err), "tilesetFile")
	}
	count := doc.Count()
	m.Layers = make([]tilemap.TileLayer, 0, len(tm.TileLayers))
	for i := range tm.TileLayers {
		l := &tm.TileLayers[i]
		cells, err := l.TileCells()
		if err != nil {
			return nil, loc.err(fmt.Errorf("sceneformat: %s: %w", where, err), "tileLayers", smallItoa(i))
		}
		gids := make([]uint32, len(cells))
		for j, cell := range cells {
			id := cell.GID & tilemap.TileIDMask
			if id > 0 {
				localID := int(id - 1)
				if !doc.HasTile(localID) {
					return nil, loc.err(fmt.Errorf("sceneformat: %s tile layer %q row %d column %d places tile %d, but tileset %q has %d tiles", where, l.Name, j/tm.Width, j%tm.Width, localID, tm.TilesetFile, count), "tileLayers", smallItoa(i), "rows", smallItoa(j/tm.Width))
				}
				if cell.Alt > 0 && !doc.HasAlternative(localID, cell.Alt) {
					return nil, loc.err(fmt.Errorf("sceneformat: %s tile layer %q row %d column %d places tile %d alternative %d, which tileset %q does not define", where, l.Name, j/tm.Width, j%tm.Width, localID, cell.Alt, tm.TilesetFile), "tileLayers", smallItoa(i), "rows", smallItoa(j/tm.Width))
				}
			}
			gids[j] = cell.GID
		}
		tl := tilemap.NewTileLayer(l.Name, tm.Width, tm.Height, gids)
		tl.Visible = l.IsVisible()
		tl.Opacity = l.EffectiveOpacity()
		m.Layers = append(m.Layers, tl)
		for j, cell := range cells {
			if cell.Alt > 0 && cell.GID&tilemap.TileIDMask != 0 {
				m.SetTileAlt(i, j%tm.Width, j/tm.Width, cell.GID, cell.Alt)
			}
		}
	}
	return m, nil
}

// singleTileset builds a single inline grid (Data), located by loc, that names a YAML tileset (TilesetFile) in place of a sprite atlas into a tilemap.Tilemap with one layer named layerName.
func (b *tilemapBuilder) singleTileset(layerName string, tm *TilemapDoc, loc tilemapLoc) (*tilemap.Tilemap, error) {
	where := fmt.Sprintf("layer %q tilemap", layerName)
	doc, err := b.tileset(where, tm.TilesetFile)
	if err != nil {
		return nil, loc.err(err, "tilesetFile")
	}
	m := tilemap.New(tm.Width, tm.Height, float32(tm.TileWidth), float32(tm.TileHeight))
	applyTilemapProjection(m, tm)
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		m.Origin = core.Point{X: core.Points(tm.OffsetX), Y: core.Points(tm.OffsetY)}
	}
	assets := tilemap.TilesetAssets{Image: b.image, Atlas: b.getAtlas}
	if _, err := m.AddTilesetDoc(doc, 1, assets); err != nil {
		return nil, loc.err(fmt.Errorf("sceneformat: %s tileset %q: %w", where, tm.TilesetFile, err), "tilesetFile")
	}
	count := doc.Count()
	cells := make([]uint32, len(tm.Data))
	for i, gid := range tm.Data {
		if gid == 0 {
			continue
		}
		if gid < 0 || !doc.HasTile(gid-1) {
			return nil, loc.err(fmt.Errorf("sceneformat: %s row %d column %d places tile %d, but tileset %q has %d tiles", where, i/tm.Width, i%tm.Width, gid-1, tm.TilesetFile, count), "data", smallItoa(i))
		}
		cells[i] = uint32(gid)
	}
	m.Layers = append(m.Layers, tilemap.NewTileLayer(layerName, tm.Width, tm.Height, cells))
	return m, nil
}

// buildTilemapBatch builds the single grid resolved of layer layerName, located by loc, into a sprite batch. An atlas failure is a *FieldError at its tileset, or at the data cell that places a missing frame.
func buildTilemapBatch(layerName string, resolved *TilemapDoc, getAtlas func(string) (*sprite.Atlas, error), loc tilemapLoc) (*sprite.Batch, float32, float32, error) {
	atlas, err := getAtlas(resolved.Tileset)
	if err != nil {
		return nil, 0, 0, loc.err(fmt.Errorf("sceneformat: layer %q tilemap: %w", layerName, err), "tileset")
	}
	sprites := make([]*sprite.Sprite, 0, len(resolved.Data))
	for row := 0; row < resolved.Height; row++ {
		for col := 0; col < resolved.Width; col++ {
			gid := resolved.Data[row*resolved.Width+col]
			if gid == 0 {
				continue
			}
			key := strconv.Itoa(gid)
			frame, ok := atlas.Frames[key]
			if !ok {
				return nil, 0, 0, loc.err(fmt.Errorf("sceneformat: layer %q tilemap tileset %q has no frame %q", layerName, resolved.Tileset, key), "data", strconv.Itoa(row*resolved.Width+col))
			}
			sp := sprite.NewSprite(frame)
			sp.X = resolved.OffsetX + float32(col)*float32(resolved.TileWidth)
			sp.Y = resolved.OffsetY + float32(row)*float32(resolved.TileHeight)
			sprites = append(sprites, &sp)
		}
	}
	return &sprite.Batch{Atlas: atlas, Sprites: sprites}, float32(resolved.Width) * float32(resolved.TileWidth), float32(resolved.Height) * float32(resolved.TileHeight), nil
}

// tilemapLoc locates the fields of a layer's tilemap in the document: path is the tilemap's own document path (layers.<n>.tilemap, or tilemaps.<name> for a ref), and source marks a map loaded from its source, whose failures are all located at that source field because the loaded map is not part of the document (build puts an LDtk level the source lacks at the level field instead).
type tilemapLoc struct {
	path   []string
	source bool
}

// err wraps err in a *FieldError at the tilemap's field below steps, or at its source field for a loaded map.
func (l tilemapLoc) err(err error, steps ...string) error {
	if l.source {
		steps = []string{"source"}
	}
	return &FieldError{Path: at(l.path, steps...), Err: err}
}

// groupLayerDrawables sorts drawables stably by Z, groups consecutive sprites sharing an atlas into sprite.Batch values, and returns the sprite batches list, the layer's skeleton, line, polygon, tiling sprite, nine-slice, and graphics lists, and the interleaved draw items preserving exact Z order.
func groupLayerDrawables(drawables []layerDrawable) ([]*sprite.Batch, []*BuiltObject, []*BuiltObject, []*BuiltObject, []*BuiltObject, []*BuiltObject, []*BuiltObject, []layerDrawItem) {
	if len(drawables) == 0 {
		return nil, nil, nil, nil, nil, nil, nil, nil
	}
	slices.SortStableFunc(drawables, func(a, b layerDrawable) int {
		return cmp.Compare(a.z, b.z)
	})
	var batches []*sprite.Batch
	var skeletons []*BuiltObject
	var lines []*BuiltObject
	var polygons []*BuiltObject
	var tilingSprites []*BuiltObject
	var nineSlices []*BuiltObject
	var graphics []*BuiltObject
	var items []layerDrawItem
	for _, dr := range drawables {
		if owner := dr.owner(); !owner.Active() {
			continue
		}
		if dr.emitter != nil {
			items = append(items, layerDrawItem{emitter: dr.emitter})
			continue
		}
		if dr.effect != nil {
			items = append(items, layerDrawItem{effect: dr.effect, effectSlot: dr.effectSlot})
			continue
		}
		if dr.skel != nil {
			skeletons = append(skeletons, dr.skel)
			items = append(items, layerDrawItem{skel: dr.skel})
			continue
		}
		if dr.poly != nil {
			polygons = append(polygons, dr.poly)
			items = append(items, layerDrawItem{poly: dr.poly})
			continue
		}
		if dr.line != nil {
			lines = append(lines, dr.line)
			items = append(items, layerDrawItem{line: dr.line})
			continue
		}
		if dr.tiling != nil {
			tilingSprites = append(tilingSprites, dr.tiling)
			items = append(items, layerDrawItem{tiling: dr.tiling})
			continue
		}
		if dr.nineSlice != nil {
			nineSlices = append(nineSlices, dr.nineSlice)
			items = append(items, layerDrawItem{nineSlice: dr.nineSlice})
			continue
		}
		if dr.graphics != nil {
			graphics = append(graphics, dr.graphics)
			items = append(items, layerDrawItem{graphics: dr.graphics})
			continue
		}
		if dr.clipChildren != nil {
			items = append(items, layerDrawItem{clipChildren: dr.clipChildren})
			continue
		}
		if dr.canvasGroup != nil {
			items = append(items, layerDrawItem{canvasGroup: dr.canvasGroup})
			continue
		}
		if dr.backBuffer != nil {
			items = append(items, layerDrawItem{backBuffer: dr.backBuffer})
			continue
		}
		if dr.customDraw != nil {
			items = append(items, layerDrawItem{customDraw: dr.customDraw})
			continue
		}
		bo := dr.sprite
		if n := len(items); n > 0 && items[n-1].batch != nil && items[n-1].batch.Atlas == bo.Atlas {
			items[n-1].batch.Sprites = append(items[n-1].batch.Sprites, bo.Sprite)
			continue
		}
		b := &sprite.Batch{
			Atlas:   bo.Atlas,
			Sprites: []*sprite.Sprite{bo.Sprite},
		}
		batches = append(batches, b)
		items = append(items, layerDrawItem{batch: b})
	}
	return batches, skeletons, lines, polygons, tilingSprites, nineSlices, graphics, items
}

func (bo *BuiltObject) computeAppearance(parent *BuiltObject, od *ObjectDoc, visTable *VisibilityLayerTable) error {
	parentAlpha := float32(1)
	parentMod := opaqueWhite
	parentVisible := true
	if parent != nil {
		// An ancestor CanvasGroup isolates its own alpha/modulate at its offscreen composite boundary,
		// so descendants render at full internal opacity without double-multiplying group opacity.
		if !parent.hasCanvasGroup() {
			parentAlpha = parent.WorldAlpha
			if parent.hasInheritedMod {
				parentMod = parent.inheritedModulate
			}
		}
		parentVisible = parent.WorldVisible
	}
	ownMod := parseColorOrWhite(od.Modulate)
	ownSelf := parseColorOrWhite(od.SelfModulate)
	if cg := bo.effectiveCanvasGroup(); cg != nil {
		cgTint := parseColorOrWhite(cg.Tint)
		bo.cgAlpha = parentAlpha * od.EffectiveAlpha() * cg.EffectiveAlpha()
		bo.cgModulate = multiplyColor(multiplyColor(parentMod, ownMod), cgTint)
		if bo.cgModulate&0xff == 0 {
			bo.cgAlpha = 0
		}
		bo.WorldAlpha = 1
		bo.inheritedModulate = opaqueWhite
		bo.hasInheritedMod = true
		bo.WorldModulate = ownSelf
	} else {
		bo.cgAlpha = 1
		bo.cgModulate = opaqueWhite
		bo.WorldAlpha = parentAlpha * od.EffectiveAlpha()
		bo.inheritedModulate = multiplyColor(parentMod, ownMod)
		bo.hasInheritedMod = true
		bo.WorldModulate = multiplyColor(bo.inheritedModulate, ownSelf)
	}
	bo.WorldVisible = parentVisible && od.IsVisible()
	if bo.Hidden {
		// A runtime hide suppresses rendering while preserving the document alpha so scene.show can restore the exact authored appearance.
		bo.WorldAlpha = 0
		bo.cgAlpha = 0
		bo.WorldVisible = false
	}
	if od.LightMask != nil {
		bo.LightMask = *od.LightMask
	} else if parent != nil {
		bo.LightMask = parent.LightMask
	}
	if visTable != nil {
		if len(od.VisibilityLayers) > 0 {
			mask, err := visTable.Mask(od.VisibilityLayers...)
			if err != nil {
				return err
			}
			bo.VisibilityLayers = mask
		} else {
			bo.VisibilityLayers = 0
		}
	} else if len(od.VisibilityLayers) == 0 {
		bo.VisibilityLayers = 0
	}
	return nil
}

func (bo *BuiltObject) syncSpriteAppearance() {
	if bo.Sprite == nil {
		return
	}
	if !bo.WorldVisible {
		bo.Sprite.Alpha = 0
		bo.Sprite.Tint = 0
		if bo.Material != nil {
			bo.Sprite.Blend = bo.Material.BlendOp()
		}
		return
	}
	var tint core.Color
	hasTint := false
	if bo.Doc != nil && bo.Doc.Tint != "" {
		if c, err := csscolor.Parse(bo.Doc.Tint); err == nil {
			tint = c
			hasTint = true
		}
	}
	combined := bo.WorldModulate
	if hasTint {
		combined = multiplyColor(combined, tint)
	}
	modAlpha := float32(combined&0xff) / 255
	alpha := bo.WorldAlpha * modAlpha
	if bo.Material != nil {
		alpha *= bo.Material.EffectiveOpacity()
		bo.Sprite.Blend = bo.Material.BlendOp()
	}
	bo.Sprite.Alpha = alpha
	rgb := combined | 0xff
	if rgb == opaqueWhite {
		if hasTint && bo.WorldModulate == opaqueWhite {
			bo.Sprite.Tint = opaqueWhite
		} else {
			bo.Sprite.Tint = 0
		}
	} else {
		bo.Sprite.Tint = rgb
	}
}

func (bo *BuiltObject) syncEmitterAppearance() {
	if bo.Emitter == nil {
		return
	}
	bo.Emitter.Tint = bo.particleTint()
}

func (bo *BuiltObject) syncEffectAppearance() {
	if bo.Effect == nil {
		return
	}
	bo.Effect.Tint = bo.particleTint()
}

// particleTint returns the particle tint carrying the object's world modulate and alpha: 0 when they leave particles unchanged, and a transparent tint when the object is hidden.
func (bo *BuiltObject) particleTint() core.Color {
	if !bo.WorldVisible {
		return 0xff000000
	}
	a := float32(bo.WorldModulate&0xff) * bo.WorldAlpha
	if bo.Material != nil {
		a *= bo.Material.EffectiveOpacity()
	}
	ai := uint32(math.Round(float64(clamp01f32(a/255) * 255)))
	if ai == 0 {
		return 0xff000000
	}
	c := core.Color(uint32(bo.WorldModulate&0xffffff00) | ai)
	if c == opaqueWhite {
		return 0
	}
	return c
}

// syncSkeleton copies the object's composed world transform, flips, alpha, modulate, visibility and Z onto its live skeletal rig and updates its bone world transforms. When the composed world transform is sheared, the rig keeps an identity root transform and drawSkeletonWithModulate / HitTest apply bo.World directly.
func (bo *BuiltObject) syncSkeleton() {
	if bo.Skeleton == nil || bo.Doc == nil {
		return
	}
	od := bo.Doc
	sk := bo.Skeleton
	if (bo.Parent == nil || od.TopLevel) && od.SkewX == 0 && od.SkewY == 0 {
		sk.X, sk.Y, sk.Rotation, sk.ScaleX, sk.ScaleY = od.clampedTransform2D()
		bo.skeletonSheared = false
	} else if x, y, rot, sx, sy, drawable := decomposeTRS(bo.World); drawable {
		sk.X, sk.Y, sk.Rotation, sk.ScaleX, sk.ScaleY = x, y, rot, sx, sy
		bo.skeletonSheared = false
	} else {
		sk.X, sk.Y, sk.Rotation, sk.ScaleX, sk.ScaleY = 0, 0, 0, 1, 1
		bo.skeletonSheared = true
	}
	sk.FlipX = od.FlipX
	sk.FlipY = od.FlipY
	if !bo.WorldVisible {
		sk.Alpha = 0
		sk.Tint = 0
	} else {
		modAlpha := float32(bo.WorldModulate&0xff) / 255
		sk.Alpha = bo.WorldAlpha * modAlpha
		if bo.Material != nil {
			sk.Alpha *= bo.Material.EffectiveOpacity()
		}
		rgb := bo.WorldModulate | 0xff
		if rgb == opaqueWhite {
			sk.Tint = 0
		} else {
			sk.Tint = rgb
		}
	}
	sk.Z = bo.WorldZ
	sk.UpdateWorldTransforms()
}

// syncMaterial merges any hot-reloaded fields into a local material copy and copies the material's opacity and blend mode onto the object's 2D drawables.
func (bo *BuiltObject) syncMaterial() {
	if bo.Material == nil {
		return
	}
	if bo.syncLocalMat != nil {
		bo.syncLocalMat()
	}
	bo.syncSpriteAppearance()
	bo.syncMesh2DMaterial()
	bo.syncTilingSprite()
	bo.syncNineSlice()
	bo.syncGraphics()
	bo.syncSkeleton()
	bo.syncEmitterAppearance()
	bo.syncEffectAppearance()
}

// Sync recomputes the object's World, WorldZ, WorldAlpha, WorldModulate and WorldVisible from its document and its parent's, copies its transform (including skew/shear), sprite frame (when found in Atlas), origin (ObjectDoc.SpriteOrigin), flip, alpha, modulate, Z and visibility onto its sprite, emitter, skeleton, tiling sprite, nine-slice and graphics, incrementally updates any dynamic nav_obstacle2d components on BuiltScene.TiledNavMesh2D, pushes any attached remote_transform2d components in the subtree, and does the same for its descendants, so an edit to the document fields of a built object, such as one an animation makes, shows on the next Draw.
func (bo *BuiltObject) Sync() bool {
	var ok bool
	var zChanged bool
	if bo.scene != nil && (bo.scene.TiledNavMesh2D != nil || bo.scene.NavBake2D != nil) && bo.scene.hasTrackedOrAuthoredNavObstacle2D(bo) {
		if tm := bo.scene.ensureTiledNavMesh2D(); tm != nil {
			tm.Batch(func() {
				ok = bo.syncNode(&zChanged)
			})
		} else {
			ok = bo.syncNode(&zChanged)
		}
	} else {
		ok = bo.syncNode(&zChanged)
	}
	if zChanged && bo.scene != nil {
		if l := bo.scene.Layer(bo.Layer); l != nil {
			l.rebuildZOrder()
		}
	}
	if bo.scene != nil {
		bo.scene.syncSubtreeRemoteTransforms2D(bo)
	}
	return ok
}

func (bo *BuiltObject) syncNode(zChanged *bool) bool {
	od := bo.Doc
	bo.World = od.LocalTransform()
	if bo.Parent != nil && !od.TopLevel {
		bo.World = bo.Parent.World.Mul(bo.World)
	}
	oldZ := bo.WorldZ
	newZ := bo.computeWorldZ()
	if newZ != oldZ && zChanged != nil {
		*zChanged = true
	}
	_ = bo.computeAppearance(bo.Parent, od, nil)
	ok := true
	if sp := bo.Sprite; sp != nil {
		if bo.Parent == nil || od.TopLevel {
			sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY = od.clampedTransform2D()
			sp.SkewX, sp.SkewY = od.SkewX, od.SkewY
		} else {
			sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY, sp.SkewX, sp.SkewY = decomposeSpriteTransform(bo.World)
		}
		if od.Sprite != nil && bo.Atlas != nil {
			if frame, exists := bo.Atlas.Frames[od.Sprite.Frame]; exists {
				sp.Frame = frame
			}
		}
		sp.OriginX, sp.OriginY = od.SpriteOrigin(sp.Frame)
		sp.FlipX, sp.FlipY = od.FlipX, od.FlipY
		sp.Z = newZ
		bo.syncSpriteAppearance()
	}
	if bo.Emitter != nil {
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(false)
		} else {
			wx, wy, wrot := emitterWorldTransform(bo.Parent, od, bo.World)
			x, y, rot := bo.emitterPlacement(wx, wy, wrot)
			bo.Emitter.Follow(x, y)
			bo.Emitter.Rotation = rot
		}
		bo.Emitter.Z = newZ
		bo.emitterZ = newZ
	}
	if bo.Effect != nil {
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(false)
		} else {
			wx, wy, wrot := emitterWorldTransform(bo.Parent, od, bo.World)
			bo.Effect.SetTransform(wx, wy, wrot)
		}
		bo.emitterZ = newZ
		bo.syncEffectAppearance()
	}
	bo.syncEmitterAppearance()
	bo.syncSkeleton()
	bo.syncTilingSprite()
	bo.syncNineSlice()
	bo.syncGraphics()
	bo.syncMesh2DMaterial()
	if bo.scene != nil {
		bo.scene.syncNavObstacle2DObject(bo)
	}
	for _, c := range bo.Children {
		if !c.syncNode(zChanged) {
			ok = false
		}
	}
	return ok
}

// SetSpriteFrame shows frame on the object's sprite and names it in the document's sprite reference, moving the sprite's origin to the frame's pivot unless the object sets its own (ObjectDoc.SpriteOrigin), so a frame change keeps the new frame's pivot at the object's position. Unlike Sync it touches nothing else, which suits a per-frame animation track. It does nothing for an object without a sprite.
func (bo *BuiltObject) SetSpriteFrame(frame sprite.Frame) {
	if bo == nil || bo.Sprite == nil || bo.Doc == nil || bo.Doc.Sprite == nil {
		return
	}
	bo.Doc.Sprite.Frame = frame.Name
	bo.Sprite.Frame = frame
	bo.Sprite.OriginX, bo.Sprite.OriginY = bo.Doc.SpriteOrigin(frame)
}

// ReloadEmitterConfig applies a reloaded definition cfg to the live 2D emitter of bo, an object of s, the way Build places it: live particles and the emitter's position are kept, its rotation becomes the object's world rotation plus cfg.Rotation, cfg's x, y and rotation become the offset BuiltObject.Sync applies in the object's frame from then on, and a nonzero object world z still overrides cfg.Z. When the effective z changes, the emitter's layer re-sorts its draw order. It reports false when bo carries no 2D emitter.
func (s *BuiltScene) ReloadEmitterConfig(bo *BuiltObject, cfg particles.Config) bool {
	if s == nil || bo == nil || bo.Emitter == nil || bo.Doc == nil {
		return false
	}
	em := bo.Emitter
	x, y := em.X, em.Y
	em.ReloadConfig(cfg)
	em.X, em.Y = x, y
	_, _, wrot := emitterWorldTransform(bo.Parent, bo.Doc, bo.World)
	em.Rotation = wrot + cfg.Rotation
	bo.emitterBaseX, bo.emitterBaseY, bo.emitterBaseRot = cfg.X, cfg.Y, cfg.Rotation
	if bo.WorldZ != 0 {
		em.Z = bo.WorldZ
	}
	if em.Z != bo.emitterZ {
		bo.emitterZ = em.Z
		if l := s.Layer(bo.Layer); l != nil {
			l.rebuildZOrder()
		}
	}
	return true
}

// ReloadParticlesFile applies cfg, a fresh definition of the 2D emitter file path, to the object's live particles without clearing them: to its emitter when Doc.Particles names path as its file, and to every emitter of its effect player that names path. The emitter stays at the object's world transform and Z, with the file's x, y and rotation as an offset in the object's frame. It reports whether the object uses path; an editor calls it on every built object after saving an emitter file.
func (bo *BuiltObject) ReloadParticlesFile(path string, cfg particles.Config) bool {
	if bo == nil || path == "" {
		return false
	}
	found := false
	if od := bo.Doc; bo.Emitter != nil && od != nil && od.Particles != nil && od.Particles.File == path && bo.scene.ReloadEmitterConfig(bo, cfg) {
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(true)
		} else {
			wx, wy, wrot := emitterWorldTransform(bo.Parent, od, bo.World)
			bo.Emitter.X, bo.Emitter.Y, bo.Emitter.Rotation = bo.emitterPlacement(wx, wy, wrot)
		}
		found = true
	}
	if bo.Effect != nil && bo.Effect.ReloadFile(path, cfg) {
		found = true
	}
	return found
}

// SetParticleQuality sets the quality level every built effect player compares its emitters' minQuality against, such as the level quality.Selector currently picks. BuiltScene.Update steps players whose emitters are below the level without emitting, and BuiltScene.Draw skips them. Effect players that Instantiate or a data layer builds later start at the same level.
func (s *BuiltScene) SetParticleQuality(level quality.Level) {
	if s == nil {
		return
	}
	s.particleLevel, s.hasParticleLevel = level, true
	for _, l := range s.Layers {
		for _, bo := range l.Effects {
			if bo.Effect != nil {
				bo.Effect.SetQuality(level)
			}
		}
	}
}

// particleQuality returns the level SetParticleQuality last set, or High, the level a new effect player starts at.
func (s *BuiltScene) particleQuality() quality.Level {
	if s == nil || !s.hasParticleLevel {
		return quality.High
	}
	return s.particleLevel
}

// SyncMaterials merges hot-reloaded changes into any local material copies (keeping fields modified on the object's copy) and copies the current state of every object's material onto its sprite, so a material reloaded in place (resource.Library.Reload) shows on the next draw. Draw calls it first; call it directly to read the materials or sprites without drawing.
func (s *BuiltScene) SyncMaterials() {
	if s == nil {
		return
	}
	for _, bo := range s.materialed {
		bo.syncMaterial()
	}
}

// Layer returns the built layer named name, or nil if none exists.
func (s *BuiltScene) Layer(name string) *BuiltLayer {
	if s == nil {
		return nil
	}
	for _, l := range s.Layers {
		if l.Name == name {
			return l
		}
	}
	return nil
}

// Object returns the built object with ID id, or nil if none exists.
func (s *BuiltScene) Object(id string) *BuiltObject {
	if s == nil {
		return nil
	}
	return s.Objects[id]
}

// NewCamera constructs a tilemap.Camera from BuiltScene.Camera and the scene's virtual viewport size (Doc.VirtualWidth by Doc.VirtualHeight). When Camera is nil, it returns a default camera centered on the virtual viewport (or the origin when virtual dimensions are 0).
func (s *BuiltScene) NewCamera() *tilemap.Camera {
	var vw, vh float32
	if s != nil && s.Doc != nil {
		vw, vh = s.Doc.VirtualWidth, s.Doc.VirtualHeight
	}
	if s == nil || s.Camera == nil {
		return &tilemap.Camera{X: vw / 2, Y: vh / 2, Zoom: 1, Width: vw, Height: vh}
	}
	return s.Camera.BuildCamera(vw, vh)
}

// NewCameraRig constructs a tilemap.CameraRig from BuiltScene.Camera.Follow bound to cam. When cam is nil, it builds one via NewCamera.
func (s *BuiltScene) NewCameraRig(cam *tilemap.Camera) *tilemap.CameraRig {
	if cam == nil {
		cam = s.NewCamera()
	}
	if s == nil || s.Camera == nil {
		return &tilemap.CameraRig{Camera: cam}
	}
	return s.Camera.BuildRig(cam)
}

// Draw draws the scene into d: it syncs materials (SyncMaterials), then draws the background fill over the virtual viewport (when configured), then each visible layer in order, its tilemap beneath its objects. World-space layers draw under the camera transform; screen-space layers draw in canvas coordinates. When Lights2D is active, layers still draw in order and lit world-space layers are illuminated per LightMask (DrawLayersLit), while unlit layers (LightMask == 0), unlit objects (BuiltObject.LightMask == 0), and screen-space layers are never lit. A layer's map (BuiltLayer.Map) draws only the tiles inside the virtual viewport, seen through the camera for a world-space layer, unless the scene has no virtual size or DrawAllTiles is set. Draw leaves d's transform and paint state as it found it.
func (s *BuiltScene) Draw(d *core.Drawing) {
	if s == nil || d == nil {
		return
	}
	s.SyncMaterials()
	var vw, vh float32
	if s.Doc != nil {
		vw, vh = s.Doc.VirtualWidth, s.Doc.VirtualHeight
	}
	if s.HasBackground && vw > 0 && vh > 0 {
		// Deferred into curBuf when BackBufferCopy is active so mid-frame snapshots capture the background too.
	}

	drawOneLayerZ := func(dst *core.Drawing, layer *BuiltLayer, filter objectLightFilter, hasZ bool, targetZ int) {
		scale := layer.effectiveScale()
		if !isFinite(scale) || scale == 0 || !isFinite(layer.Rotation) {
			return
		}
		if layer.Tilemap == nil && layer.Map == nil && len(layer.Batches) == 0 && len(layer.Emitters) == 0 && len(layer.Effects) == 0 && len(layer.Skeletons) == 0 && len(layer.Lines) == 0 && len(layer.Polygons) == 0 && len(layer.TilingSprites) == 0 && len(layer.NineSlices) == 0 && len(layer.Graphics) == 0 && len(layer.drawItems) == 0 {
			return
		}
		if layer.usesCamera(s.Camera) {
			s.drawWithCameraFilteredZ(dst, vw, vh, layer, scale, filter, hasZ, targetZ)
			return
		}
		view := s.screenTileView(vw, vh)
		hasXform := layer.OffsetX != 0 || layer.OffsetY != 0 || layer.Rotation != 0 || scale != 1
		if hasXform {
			dst.Save()
			if layer.OffsetX != 0 || layer.OffsetY != 0 {
				dst.Translate(layer.OffsetX, layer.OffsetY)
			}
			if layer.Rotation != 0 {
				dst.Rotate(layer.Rotation)
			}
			if scale != 1 {
				dst.Scale(scale, scale)
			}
		}
		layer.drawWithModulateScopeFilteredZ(dst, view, s.CacheScope, s.Modulate, s.CullMask, filter, hasZ, targetZ)
		if hasXform {
			dst.Restore()
		}
	}
	drawOneLayer := func(dst *core.Drawing, layer *BuiltLayer, filter objectLightFilter) {
		drawOneLayerZ(dst, layer, filter, false, 0)
	}

	if s.SkipLights2D || s.Lights2D == nil {
		totalBBC := 0
		for _, layer := range s.Layers {
			totalBBC += layer.countActiveBackBufferCopies(s.Modulate, s.CullMask)
		}
		if totalBBC > 0 {
			s.drawWithBackBufferCopies(d, vw, vh, totalBBC, drawOneLayer)
			return
		}
		if s.HasBackground && vw > 0 && vh > 0 {
			d.Save().SetFillColor(s.BackgroundColor).FillRect(0, 0, vw, vh).Restore()
		}
		for _, layer := range s.Layers {
			if !layer.Visible || !visibilityMatches(layer.VisibilityLayers, s.CullMask) {
				continue
			}
			drawOneLayer(d, layer, lightFilterAll)
		}
		return
	}

	var visible []*BuiltLayer
	totalBBC := 0
	for _, layer := range s.Layers {
		if !layer.Visible || !visibilityMatches(layer.VisibilityLayers, s.CullMask) {
			continue
		}
		visible = append(visible, layer)
		totalBBC += layer.countActiveBackBufferCopies(s.Modulate, s.CullMask)
	}
	hasMasks := s.lights2DHasItemMasks()
	hasLayerRange := s.Lights2D.HasLayerRangeBounds()
	hasZRange := s.Lights2D.HasZRangeBounds()
	if totalBBC > 0 {
		s.drawLitWithBackBufferCopies(d, visible, vw, vh, totalBBC, hasMasks, hasLayerRange, hasZRange, drawOneLayer, drawOneLayerZ)
		return
	}
	if s.HasBackground && vw > 0 && vh > 0 {
		d.Save().SetFillColor(s.BackgroundColor).FillRect(0, 0, vw, vh).Restore()
	}
	if !hasLayerRange && !hasZRange {
		s.DrawLayersLit(d, visible, vw, vh, drawOneLayer, func(dst *core.Drawing, mask uint32) {
			if hasMasks {
				s.drawLights2DMask(dst, vw, vh, mask)
			} else {
				s.drawLights2D(dst, vw, vh)
			}
		})
		return
	}
	s.DrawLayersLitRange(d, visible, vw, vh, hasLayerRange, hasZRange, drawOneLayerZ, func(dst *core.Drawing, mask uint32, rf lights2d.RangeFilter) {
		effMask := ^uint32(0)
		if hasMasks {
			effMask = mask
		}
		s.drawLights2DMaskRange(dst, vw, vh, effMask, rf)
	})
}

// lights2DHasItemMasks reports whether any light or directional light in s.Lights2D restricts itself to an ItemMask.
func (s *BuiltScene) lights2DHasItemMasks() bool {
	if s == nil || s.Lights2D == nil {
		return false
	}
	for _, l := range s.Lights2D.Lights {
		if l != nil && l.ItemMask != 0 {
			return true
		}
	}
	for _, dl := range s.Lights2D.DirectionalLights {
		if dl != nil && dl.ItemMask != 0 {
			return true
		}
	}
	return false
}

// DrawLayersLit draws layers into d in the given order with 2D lighting split by light mask (and by Layer.Order when s.Lights2D carries layer range bounds); Draw uses it for the scene's visible layers, and the editor for its lighting preview. Consecutive world-space layers with the same non-zero LightMask (and the same Order when layer range bounds are active) form a run: drawLayer draws the run, then drawLights(dst, mask) lights it. Screen-space layers, world layers with LightMask 0, and objects with LightMask 0 (drawn with LightPartUnlit right after their layer's run) keep their place in the order and are never lit. When unlit content or an earlier run was already drawn, a run is lit in an offscreen surface of width by height points so the light pass does not darken what lies beneath; with no size it is lit in place. When layers has no world-space layer, drawLights(d, all bits) runs first, as before any layer.
func (s *BuiltScene) DrawLayersLit(d *core.Drawing, layers []*BuiltLayer, width, height float32, drawLayer func(dst *core.Drawing, layer *BuiltLayer, part LightPart), drawLights func(dst *core.Drawing, mask uint32)) {
	if s == nil || d == nil || drawLayer == nil {
		return
	}
	if drawLights == nil {
		for _, l := range layers {
			drawLayer(d, l, LightPartAll)
		}
		return
	}
	splitLayer := s.Lights2D != nil && s.Lights2D.HasLayerRangeBounds()
	s.DrawLayersLitRange(d, layers, width, height, splitLayer, false,
		func(dst *core.Drawing, layer *BuiltLayer, part LightPart, _ bool, _ int) {
			drawLayer(dst, layer, part)
		},
		func(dst *core.Drawing, mask uint32, rf lights2d.RangeFilter) {
			if splitLayer && (rf.HasLayer || rf.HasZ) {
				s.Lights2D.WithRange(rf, func() {
					drawLights(dst, mask)
				})
				return
			}
			drawLights(dst, mask)
		},
	)
}

// DrawLayersLitRange draws layers into d in the given order with 2D lighting split by light mask, optional Layer.Order boundaries (splitLayer), and optional ascending Z slices within each lit world layer (splitZ).
func (s *BuiltScene) DrawLayersLitRange(d *core.Drawing, layers []*BuiltLayer, width, height float32, splitLayer, splitZ bool, drawLayer func(dst *core.Drawing, layer *BuiltLayer, part LightPart, hasZ bool, z int), drawLights func(dst *core.Drawing, mask uint32, rf lights2d.RangeFilter)) {
	if s == nil || d == nil || drawLayer == nil {
		return
	}
	if drawLights == nil {
		for _, l := range layers {
			drawLayer(d, l, LightPartAll, false, 0)
		}
		return
	}
	hasWorld := false
	unlitObjs := make([]bool, len(layers))
	for i, l := range layers {
		if l.Space == SpaceWorld {
			hasWorld = true
			unlitObjs[i] = l.LightMask != 0 && l.hasUnlitObjects()
		}
	}
	if !hasWorld {
		drawLights(d, ^uint32(0), lights2d.RangeFilter{})
	}
	canIsolate := width > 0 && height > 0
	drewBelow := false
	runIdx := 0
	for i := 0; i < len(layers); {
		l := layers[i]
		if l.Space != SpaceWorld || l.LightMask == 0 {
			drawLayer(d, l, LightPartAll, false, 0)
			drewBelow = true
			i++
			continue
		}
		mask := l.LightMask
		if splitZ {
			zs := l.distinctZs()
			if len(zs) == 0 {
				rf := lights2d.RangeFilter{HasLayer: splitLayer, Layer: l.Order, HasZ: true, Z: 0}
				drawGroup := func(dst *core.Drawing) {
					drawLayer(dst, l, LightPartAll, true, 0)
				}
				if drewBelow && canIsolate {
					s.drawIsolatedLitRun(d, width, height, runIdx, drawGroup, func(dst *core.Drawing) { drawLights(dst, mask, rf) })
				} else {
					drawGroup(d)
					drawLights(d, mask, rf)
				}
				drewBelow = true
				runIdx++
				i++
				continue
			}
			for _, z := range zs {
				hasLit, hasUnlit := l.hasLitOrUnlitAtZ(z)
				if hasLit {
					part := LightPartAll
					if hasUnlit {
						part = LightPartLit
					}
					rf := lights2d.RangeFilter{HasLayer: splitLayer, Layer: l.Order, HasZ: true, Z: z}
					drawSlice := func(dst *core.Drawing) {
						drawLayer(dst, l, part, true, z)
					}
					if drewBelow && canIsolate {
						s.drawIsolatedLitRun(d, width, height, runIdx, drawSlice, func(dst *core.Drawing) { drawLights(dst, mask, rf) })
					} else {
						drawSlice(d)
						drawLights(d, mask, rf)
					}
					drewBelow = true
					runIdx++
				}
				if hasUnlit {
					drawLayer(d, l, LightPartUnlit, true, z)
					drewBelow = true
				}
			}
			i++
			continue
		}

		order := l.Order
		end := i + 1
		for end < len(layers) && !unlitObjs[end-1] && layers[end].Space == SpaceWorld && layers[end].LightMask == mask && (!splitLayer || layers[end].Order == order) {
			end++
		}
		group, groupUnlit := layers[i:end], unlitObjs[i:end]
		rf := lights2d.RangeFilter{HasLayer: splitLayer, Layer: order}
		drawGroup := func(dst *core.Drawing) {
			for j, gl := range group {
				part := LightPartAll
				if groupUnlit[j] {
					part = LightPartLit
				}
				drawLayer(dst, gl, part, false, 0)
			}
		}
		if drewBelow && canIsolate {
			s.drawIsolatedLitRun(d, width, height, runIdx, drawGroup, func(dst *core.Drawing) { drawLights(dst, mask, rf) })
		} else {
			drawGroup(d)
			drawLights(d, mask, rf)
		}
		if groupUnlit[len(group)-1] {
			drawLayer(d, group[len(group)-1], LightPartUnlit, false, 0)
		}
		drewBelow = true
		runIdx++
		i = end
	}
}

// drawIsolatedLitRun draws a lit run into an offscreen surface of w by h points, lights it there, keeps only the run's own coverage, and composites the result over d.
func (s *BuiltScene) drawIsolatedLitRun(d *core.Drawing, w, h float32, runIdx int, drawGroup, drawLight func(dst *core.Drawing)) {
	size := core.Size{Width: core.Points(w), Height: core.Points(h)}
	if s.litOffBase == 0 {
		s.litOffBase = builtSceneLitOffscreenBase | nextBuiltSceneLitOffID.Add(1)
	}
	ver := nextBuiltSceneLitOffVer.Add(1)
	const litOffIDMask = (uint64(1) << 60) - 1
	prefix := s.litOffBase &^ litOffIDMask
	layerID := prefix | ((s.litOffBase ^ (uint64(runIdx)*0x9e3779b97f4a7c15 + 1)) & litOffIDMask)
	litID := prefix | ((s.litOffBase ^ (uint64(runIdx)*0x9e3779b97f4a7c15 + 2)) & litOffIDMask)

	layerDraw := core.NewDrawing(nil)
	drawGroup(layerDraw)
	layerSrc := core.ImageSource{Offscreen: &core.OffscreenCanvas{ID: layerID, Version: ver, Size: size, Scale: 1, Drawing: layerDraw}, Size: size, Version: ver}

	litDraw := core.NewDrawing(nil)
	litDraw.SetComposite(core.CompositeSourceOver)
	litDraw.SetFillColor(core.Color(0x000000ff))
	litDraw.FillRect(0, 0, w, h)
	litDraw.DrawImageIn(layerSrc, 0, 0, w, h)
	drawLight(litDraw)
	litDraw.SetComposite(core.CompositeDestinationIn)
	litDraw.DrawImageIn(layerSrc, 0, 0, w, h)

	litSrc := core.ImageSource{Offscreen: &core.OffscreenCanvas{ID: litID, Version: ver, Size: size, Scale: 1, Drawing: litDraw}, Size: size, Version: ver}
	d.Save()
	d.SetComposite(core.CompositeSourceOver)
	d.DrawImageIn(litSrc, 0, 0, w, h)
	d.Restore()
}

// Update advances any built-in "path_follow2d" followers (BuiltScene.PathFollowers), streams the chunks of every streamed map (BuiltLayer.ChunkStreams) in and out around the scene's view, advances the animated tiles of every layer's map (BuiltLayer.Map), every placed particle emitter (BuiltLayer.Emitters), and every placed 2D skeletal rig (BuiltLayer.Skeletons) by dt, so the next Draw shows their current positions, frames and poses. An emitter or rig whose object carries an "on_screen" component pausing it is skipped while the notifier is off-screen and resumes where it stopped when the object comes back into view.
func (s *BuiltScene) Update(dt time.Duration) {
	s.UpdateWithViews(dt)
}

// UpdateWithViews is Update with extra camera views counting toward the "on_screen" notifiers' visibility, such as every scene.SplitScreen viewport's camera; an object is on screen when any view sees it. The scene's own camera view (its virtual viewport through BuiltScene.Camera) always counts, nil views are ignored, and a scene with no virtual size and no extra views treats every notifier as on-screen.
func (s *BuiltScene) UpdateWithViews(dt time.Duration, views ...*tilemap.Camera) {
	if s == nil {
		return
	}
	s.beginStep()
	defer s.endStep()
	if len(s.Notifiers) > 0 {
		vs := s.notifierViewsReuse(views)
		var viewRectBuf [4]math2d.Rect
		viewRects := viewRectBuf[:0]
		for _, cam := range vs {
			if cam != nil {
				viewRects = append(viewRects, math2d.FromBounds(cam.VisibleBounds()))
			}
		}
		noViews := len(viewRects) == 0
		for _, n := range s.Notifiers {
			if !n.Object.Active() {
				continue
			}
			rect := n.worldRect()
			n.Rect = rect.Bounds()
			curOn := n.OnScreen()
			var vis bool
			if noViews {
				vis = !rect.Empty()
			} else if !rect.Empty() {
				margin := n.Margin
				if margin < 0 {
					margin = 0
				}
				for i := range viewRects {
					b := viewRects[i]
					if curOn && margin > 0 {
						b = b.Expand(margin)
					}
					if rect.Overlaps(b) {
						vis = true
						break
					}
				}
			}
			if !n.stepped || vis != curOn {
				n.Step(vs...)
			}
			n.stepped = true
		}
		s.syncOnScreenPhysics()
	} else if len(s.onScreenPhysics) > 0 {
		s.syncOnScreenPhysics()
	}
	if dt > 0 {
		for _, pf := range s.PathFollowers {
			if pf == nil || !pf.Object.Active() || pf.Follower == nil || pf.Follower.Done() {
				continue
			}
			if s.onScreenPaused(pf.Object, onScreenPausePathFollow) {
				continue
			}
			pf.syncedInComplete = false
			pf.Follower.Update(dt)
			if !pf.syncedInComplete || !pf.Follower.Done() {
				pf.Sync()
			}
		}
	}
	if len(s.RemoteTransforms2D) > 0 {
		s.SyncRemoteTransforms2D()
	}
	for _, l := range s.Layers {
		for _, bo := range l.Skeletons {
			if !bo.Active() {
				continue
			}
			if bo.Skeleton != nil && !s.onScreenPaused(bo, onScreenPauseSkeleton) {
				bo.Skeleton.Update(dt)
			}
		}
	}
	for _, l := range s.Layers {
		l.Step(dt)
		if l.chunks != nil {
			if err := s.streamChunks(l); err != nil {
				s.lastChunkErr = err
			}
		}
		if l.Map != nil {
			l.Map.Update(dt)
		}
		for _, bo := range l.Emitters {
			if !bo.Active() || bo.Emitter == nil || s.onScreenPaused(bo, onScreenPauseParticles) {
				continue
			}
			if bo.particlesAttachTarget != nil {
				bo.syncParticlesAttachment(false)
			}
			if bo.particlesRunning {
				bo.Emitter.Update(dt)
			} else if bo.Emitter.Active() {
				bo.Emitter.Advance(dt)
				if !bo.Emitter.Active() && !bo.particlesFinished {
					bo.particlesFinished = true
					s.handleParticlesFinished(bo)
				}
			}
		}
		for _, bo := range l.Effects {
			if !bo.Active() || bo.Effect == nil || bo.Effect.Finished() || s.onScreenPaused(bo, onScreenPauseParticles) {
				continue
			}
			if bo.particlesAttachTarget != nil {
				bo.syncParticlesAttachment(false)
			}
			bo.Effect.Update(dt)
		}
	}
	if len(s.SoundEmitters) > 0 || s.SoundZones != nil || len(s.AudioListeners2D) > 0 || (s.SoundMixer != nil && (s.Camera != nil || s.SoundListener2D != nil)) {
		l := s.resolveListener2D(dt)
		s.UpdateSounds(l, dt)
	}
}

// screenTileView returns the tilemap culling camera for a fixed screen-space layer,
// or nil to draw every tile when the scene has no virtual size or DrawAllTiles is set.
func (s *BuiltScene) screenTileView(vw, vh float32) *tilemap.Camera {
	if s.DrawAllTiles || vw <= 0 || vh <= 0 {
		return nil
	}
	return &tilemap.Camera{X: vw / 2, Y: vh / 2, Zoom: 1, Width: vw, Height: vh}
}

func (l *BuiltLayer) effectiveFollowViewportScale() float32 {
	if l == nil || !isFinite(l.FollowViewportScale) || l.FollowViewportScale <= 0 {
		return 1
	}
	return l.FollowViewportScale
}

func (l *BuiltLayer) usesCamera(cam *CameraDoc) bool {
	if l == nil || cam == nil {
		return false
	}
	return l.Space == SpaceWorld || (l.Space == SpaceScreen && l.FollowViewport)
}

func clampScrollAxis(v float32, begin, end *float32) float32 {
	if !isFinite(v) {
		return v
	}
	hasBegin := begin != nil && isFinite(*begin)
	hasEnd := end != nil && isFinite(*end)
	if hasBegin && hasEnd {
		if *begin > *end {
			return v
		}
		if v < *begin {
			return *begin
		}
		if v > *end {
			return *end
		}
		return v
	}
	if hasBegin && v < *begin {
		return *begin
	}
	if hasEnd && v > *end {
		return *end
	}
	return v
}

type builtLayerCamera struct {
	pcamX, pcamY float32
	zoom         float32
	rot          float32
}

func (s *BuiltScene) layerCameraParams(layer *BuiltLayer, vw, vh float32) builtLayerCamera {
	cam := s.Camera
	camZoom := cam.EffectiveZoom()
	if !isFinite(camZoom) || camZoom <= 0 {
		camZoom = 1
	}
	camX, camY := clampCamera(cam.X, cam.Y, vw, vh, camZoom, cam.Bounds)

	var pcamX, pcamY, zoom float32
	if layer.Space == SpaceScreen && layer.FollowViewport {
		pcamX = camX - layer.OffsetX
		pcamY = camY - layer.OffsetY
		baseZoom := camZoom
		if layer.IgnoreCameraZoom {
			baseZoom = 1
		}
		zoom = baseZoom * layer.effectiveFollowViewportScale()
		if !isFinite(zoom) || zoom <= 0 {
			zoom = 1
		}
	} else {
		pcamX = camX*layer.ParallaxX - layer.OffsetX
		pcamY = camY*layer.ParallaxY - layer.OffsetY
		zoom = camZoom
		if layer.IgnoreCameraZoom {
			zoom = 1
		}
	}
	pcamX = clampScrollAxis(pcamX, layer.LimitBeginX, layer.LimitEndX)
	pcamY = clampScrollAxis(pcamY, layer.LimitBeginY, layer.LimitEndY)
	rot := cam.Rotation
	if layer.IgnoreCameraRotation {
		rot = 0
	}
	return builtLayerCamera{
		pcamX: pcamX,
		pcamY: pcamY,
		zoom:  zoom,
		rot:   rot,
	}
}

func (s *BuiltScene) drawWithCameraFilteredZ(d *core.Drawing, vw, vh float32, layer *BuiltLayer, scale float32, lightFilter objectLightFilter, hasZ bool, targetZ int) {
	lc := s.layerCameraParams(layer, vw, vh)
	zoom := lc.zoom
	rot := lc.rot
	cx, cy := vw/2, vh/2
	pcamX, pcamY := lc.pcamX, lc.pcamY

	contentX, contentY := pcamX, pcamY
	contentZoom := zoom
	contentRot := rot
	if layer.Rotation != 0 || scale != 1 {
		rx, ry := float64(pcamX), float64(pcamY)
		if layer.Rotation != 0 {
			sn, cs := math.Sincos(float64(-layer.Rotation))
			rx, ry = rx*cs-ry*sn, rx*sn+ry*cs
		}
		contentX = float32(rx / float64(scale))
		contentY = float32(ry / float64(scale))
		contentZoom = zoom * float32(math.Abs(float64(scale)))
		contentRot = rot - layer.Rotation
	}

	var layerView *tilemap.Camera
	if !s.DrawAllTiles && vw > 0 && vh > 0 {
		layerView = &tilemap.Camera{
			X:        contentX,
			Y:        contentY,
			Zoom:     contentZoom,
			Rotation: contentRot,
			Width:    vw,
			Height:   vh,
		}
	}
	minCol, maxCol, minRow, maxRow, rx, ry := layer.RepeatTileRanges(contentX, contentY, vw, vh, contentZoom, contentRot)

	// Identity camera and layer transform without repeat needs no Save/Restore wrapper.
	if zoom == 1 && rot == 0 && cx-pcamX == 0 && cy-pcamY == 0 && layer.Rotation == 0 && scale == 1 && !rx && !ry {
		layer.drawWithModulateScopeFilteredZ(d, layerView, s.CacheScope, s.Modulate, s.CullMask, lightFilter, hasZ, targetZ)
		return
	}

	d.Save()
	if zoom == 1 && rot == 0 {
		if cx-pcamX != 0 || cy-pcamY != 0 {
			d.Translate(cx-pcamX, cy-pcamY)
		}
	} else {
		if cx != 0 || cy != 0 {
			d.Translate(cx, cy)
		}
		if zoom != 1 {
			d.Scale(zoom, zoom)
		}
		if rot != 0 {
			d.Rotate(-rot)
		}
		if pcamX != 0 || pcamY != 0 {
			d.Translate(-pcamX, -pcamY)
		}
	}
	if layer.Rotation != 0 {
		d.Rotate(layer.Rotation)
	}
	if scale != 1 {
		d.Scale(scale, scale)
	}
	if !rx && !ry {
		layer.drawWithModulateScopeFilteredZ(d, layerView, s.CacheScope, s.Modulate, s.CullMask, lightFilter, hasZ, targetZ)
	} else if !hasZ && layer.Isolate && !layer.CacheAsTexture {
		layer.drawRepeatedIsolated(d, minCol, maxCol, minRow, maxRow, rx, ry, s.CacheScope, s.Modulate, s.CullMask, lightFilter)
	} else {
		for row := minRow; row <= maxRow; row++ {
			var ty float32
			if ry {
				ty = float32(row) * layer.RepeatHeight
			}
			for col := minCol; col <= maxCol; col++ {
				var tx float32
				if rx {
					tx = float32(col) * layer.RepeatWidth
				}
				tileView := layerView
				if tileView != nil && (tx != 0 || ty != 0) {
					tv := *tileView
					tv.X -= tx
					tv.Y -= ty
					tileView = &tv
				}
				if tx != 0 || ty != 0 {
					d.Save()
					d.Translate(tx, ty)
				}
				layer.drawWithModulateScopeFilteredZ(d, tileView, s.CacheScope, s.Modulate, s.CullMask, lightFilter, hasZ, targetZ)
				if tx != 0 || ty != 0 {
					d.Restore()
				}
			}
		}
	}
	d.Restore()
}

const (
	// maxRepeatIndex keeps repeat tile indices exact in float32 and safely inside signed 32-bit int on all architectures.
	maxRepeatIndex = 1 << 24
	// maxRepeatPerAxis bounds repeat draws along a single axis when repeat periods are tiny or zoom is extreme.
	maxRepeatPerAxis = 256
	// maxRepeatTotal bounds total 2D repeat draws (cols * rows) so a tiny 2D repeat period cannot stall rendering.
	maxRepeatTotal = 4096
)

// repeatAxisRange returns the inclusive range of copy indices along one axis whose content [cMin, cMax], shifted by index*period, overlaps the view [cam-half, cam+half]. With cMin <= 0 and cMax >= period the range holds the view's own cells, exactly so when the content is [0, period]. A range longer than limit keeps limit copies around the one whose content centre is nearest cam.
func repeatAxisRange(cam, half, cMin, cMax, period float64, limit int) (lo, hi int, ok bool) {
	if !isFinite64(cam) || !isFinite64(half) || !isFinite64(period) || !isFinite64(cMin) || !isFinite64(cMax) || period <= 0 || half <= 0 || limit <= 0 {
		return 0, 0, false
	}
	loF := math.Floor((cam - half - (cMax - period)) / period)
	hiF := math.Ceil((cam+half-cMin)/period) - 1
	if !isFinite64(loF) || !isFinite64(hiF) {
		return 0, 0, false
	}
	if hiF < loF {
		hiF = loF
	}
	if hiF-loF >= float64(limit) {
		center := math.Floor((cam - (cMin+cMax-period)/2) / period)
		if !isFinite64(center) {
			return 0, 0, false
		}
		loF = center - float64(limit/2)
		hiF = loF + float64(limit-1)
	}
	if loF < -maxRepeatIndex || hiF > maxRepeatIndex {
		return 0, 0, false
	}
	return int(loF), int(hiF), true
}

// repeatContentBounds accumulates the layer-space rectangle a repeating layer's copies are chosen from.
type repeatContentBounds struct {
	minX, minY, maxX, maxY float64
}

// add grows b to hold r, ignoring empty and non-finite rectangles.
func (b *repeatContentBounds) add(r math2d.Rect) {
	if r.Empty() || !isFinite(r.X) || !isFinite(r.Y) || !isFinite(r.W) || !isFinite(r.H) {
		return
	}
	b.minX = math.Min(b.minX, float64(r.X))
	b.minY = math.Min(b.minY, float64(r.Y))
	b.maxX = math.Max(b.maxX, float64(r.X)+float64(r.W))
	b.maxY = math.Max(b.maxY, float64(r.Y)+float64(r.H))
}

// addBatch grows b to hold batch's visible sprites, including outline and filter overflow.
func (b *repeatContentBounds) addBatch(batch *sprite.Batch) {
	if batch != nil {
		b.add(batch.ContentBounds())
	}
}

// contentBounds returns the repeat cell [0, RepeatWidth] × [0, RepeatHeight] joined with the layer-space bounds of the layer's tilemaps, sprites, tiling sprites, vector graphics, nine-slice panels, polygons and polylines; particles and skeletal rigs are assumed to lie inside the cell.
func (l *BuiltLayer) contentBounds() repeatContentBounds {
	b := repeatContentBounds{maxX: float64(max(l.RepeatWidth, 0)), maxY: float64(max(l.RepeatHeight, 0))}
	b.addBatch(l.Tilemap)
	if l.Map != nil {
		b.add(math2d.FromBounds(l.Map.WorldBounds()))
	}
	for _, batch := range l.Batches {
		b.addBatch(batch)
	}
	for _, bo := range l.TilingSprites {
		if bo != nil && bo.TilingSprite != nil {
			r := bo.TilingSprite.Bounds()
			if bo.tilingSheared {
				r = bo.World.TransformRect(r)
			}
			b.add(r)
		}
	}
	for _, bo := range l.Graphics {
		if bo != nil && bo.Graphics != nil {
			r := bo.Graphics.Bounds()
			if bo.graphicsSheared {
				r = bo.World.TransformRect(r)
			}
			b.add(r)
		}
	}
	for _, bo := range l.NineSlices {
		if bo != nil && bo.NineSlice != nil {
			var ox, oy float32
			if bo.Doc != nil {
				ox, oy = bo.Doc.OriginX, bo.Doc.OriginY
			}
			b.add(bo.World.TransformRect(math2d.Rect{X: -ox, Y: -oy, W: bo.NineSliceWidth, H: bo.NineSliceHeight}))
		}
	}
	for _, bo := range l.Polygons {
		if bo != nil && bo.Polygon != nil {
			b.add(bo.World.TransformRect(math2d.FromBounds(bo.Polygon.Bounds())))
		}
	}
	for _, bo := range l.Lines {
		if bo != nil && bo.Line != nil {
			b.add(bo.World.TransformRect(math2d.FromBounds(bo.Line.Bounds())))
		}
	}
	return b
}

// RepeatTileRanges computes the column and row ranges of the copies that cover the visible bounds of a camera at (camX, camY) with viewport (vw, vh), zoom and rotation, matching scene.Layer's repeat tiling while guarding non-finite inputs, integer overflow, and extreme repeat counts. Copy (col, row) is the layer shifted by (col*RepeatWidth, row*RepeatHeight).
//
// The ranges hold every copy whose content overlaps the view. The content bounds are the repeat cell [0, RepeatWidth) × [0, RepeatHeight) joined with the bounds of the layer's tilemaps, sprites, tiling sprites, vector graphics, nine-slice panels, polygons and polylines, so content placed anywhere, such as a backdrop centred on the origin, tiles without gaps; particles and skeletal rigs are assumed to lie inside the cell. A layer whose content lies inside the cell gets the cells the view touches.
func (l *BuiltLayer) RepeatTileRanges(camX, camY, vw, vh, zoom, rot float32) (minCol, maxCol, minRow, maxRow int, rx, ry bool) {
	if l == nil {
		return 0, 0, 0, 0, false, false
	}
	repeatX := l.RepeatX && isFinite(l.RepeatWidth) && l.RepeatWidth > 0
	repeatY := l.RepeatY && isFinite(l.RepeatHeight) && l.RepeatHeight > 0
	if !repeatX && !repeatY {
		return 0, 0, 0, 0, false, false
	}
	if !isFinite(camX) || !isFinite(camY) || !isFinite(vw) || !isFinite(vh) || !isFinite(rot) {
		return 0, 0, 0, 0, false, false
	}
	if !isFinite(zoom) || zoom <= 0 {
		zoom = 1
	}
	z := float64(zoom)
	hw := math.Max(0, float64(vw)/2)
	hh := math.Max(0, float64(vh)/2)
	halfW, halfH := hw/z, hh/z
	if rot != 0 {
		sin, cos := math.Sincos(float64(rot))
		acos, asin := math.Abs(cos), math.Abs(sin)
		halfW = (hw*acos + hh*asin) / z
		halfH = (hw*asin + hh*acos) / z
	}
	cb := l.contentBounds()
	if repeatX {
		minCol, maxCol, rx = repeatAxisRange(float64(camX), halfW, cb.minX, cb.maxX, float64(l.RepeatWidth), maxRepeatPerAxis)
	}
	if repeatY {
		minRow, maxRow, ry = repeatAxisRange(float64(camY), halfH, cb.minY, cb.maxY, float64(l.RepeatHeight), maxRepeatPerAxis)
	}
	if rx && ry {
		cols := maxCol - minCol + 1
		rows := maxRow - minRow + 1
		if cols*rows > maxRepeatTotal {
			const max2DAxis = 64 // 64*64 == maxRepeatTotal
			if cols > max2DAxis {
				c := (minCol + maxCol) / 2
				minCol = c - max2DAxis/2
				maxCol = minCol + max2DAxis - 1
				cols = max2DAxis
			}
			maxRows := max(1, maxRepeatTotal/cols)
			if rows > maxRows {
				c := (minRow + maxRow) / 2
				minRow = c - maxRows/2
				maxRow = minRow + maxRows - 1
			}
		}
	}
	return minCol, maxCol, minRow, maxRow, rx, ry
}

func clampCamera(x, y, vw, vh, zoom float32, b *BoundsDoc) (float32, float32) {
	if b == nil || zoom <= 0 {
		return x, y
	}
	halfW := (vw / 2) / zoom
	halfH := (vh / 2) / zoom

	minX, maxX := b.X+halfW, b.X+b.Width-halfW
	if minX > maxX {
		x = b.X + b.Width/2
	} else {
		x = min(max(x, minX), maxX)
	}

	minY, maxY := b.Y+halfH, b.Y+b.Height-halfH
	if minY > maxY {
		y = b.Y + b.Height/2
	} else {
		y = min(max(y, minY), maxY)
	}
	return x, y
}

// DrawObjects draws the layer's sprite batches, particle emitters, particle effects, skeletal rigs, polygons, and polylines into d in exact Z order.
func (l *BuiltLayer) DrawObjects(d *core.Drawing) {
	if l == nil || d == nil {
		return
	}
	l.drawObjectsWithCull(d, 0, 0, 1, false)
}

// Draw draws the layer's tilemap, layered map, and Z-order interleaved sprite batches, particle emitters, and skeletal rigs into d, applying the layer's Tint and Opacity. When view is nil, every tile of Map draws without culling.
func (l *BuiltLayer) Draw(d *core.Drawing, view *tilemap.Camera) {
	if l == nil || d == nil {
		return
	}
	l.drawWithModulate(d, view, 0, 0)
}

// DrawLayer draws layer into d applying both the scene's Modulate and CullMask alongside the layer's Tint and Opacity. When view is nil, every tile of Map draws without culling.
func (s *BuiltScene) DrawLayer(d *core.Drawing, layer *BuiltLayer, view *tilemap.Camera) {
	if layer == nil || d == nil {
		return
	}
	var mod core.Color
	var mask uint32
	if s != nil {
		mod = s.Modulate
		mask = s.CullMask
	}
	layer.drawWithModulate(d, view, mod, mask)
}

// DrawLayerPart is DrawLayer restricted to part of the layer's content: LightPartLit draws its tilemaps and the objects with a non-zero LightMask, LightPartUnlit only the objects with LightMask 0, and LightPartAll everything, like DrawLayer.
func (s *BuiltScene) DrawLayerPart(d *core.Drawing, layer *BuiltLayer, view *tilemap.Camera, part LightPart) {
	if layer == nil || d == nil {
		return
	}
	var mod core.Color
	var mask uint32
	if s != nil {
		mod = s.Modulate
		mask = s.CullMask
	}
	layer.drawWithModulateFiltered(d, view, mod, mask, part)
}

// StartParticles starts emitting on the particle emitter or effect attached to object id.
// It returns false when id is unknown, freed, or has no particle attachment.
func (s *BuiltScene) StartParticles(id string) bool {
	bo := s.Object(id)
	if bo == nil || bo.isDead() {
		return false
	}
	switch {
	case bo.Effect != nil:
		bo.particlesRunning = true
		bo.particlesFinished = false
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(false)
			wx, wy, _ := bo.attachedParticlesTransform2D()
			bo.Effect.Play(wx, wy)
			bo.syncParticlesAttachment(false)
		} else {
			wx, wy, wrot := emitterWorldTransform(bo.Parent, bo.Doc, bo.World)
			bo.Effect.SetTransform(wx, wy, wrot)
			bo.Effect.Play(wx, wy)
		}
		return true
	case bo.Emitter != nil:
		wasRunning := bo.particlesRunning
		bo.particlesRunning = true
		bo.particlesFinished = false
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(false)
		}
		if !wasRunning && bo.Emitter.Prewarm > 0 && !bo.Emitter.Active() {
			bo.Emitter.Seek(bo.Emitter.Prewarm, particles.DefaultPrewarmStep)
		}
		return true
	default:
		return false
	}
}

// StopParticles stops new emission on the particle emitter or effect attached to object id while allowing live particles to expire.
// It returns false when id is unknown, freed, or has no particle attachment.
func (s *BuiltScene) StopParticles(id string) bool {
	bo := s.Object(id)
	if bo == nil || bo.isDead() {
		return false
	}
	switch {
	case bo.Effect != nil:
		bo.particlesRunning = false
		bo.Effect.Stop()
		return true
	case bo.Emitter != nil:
		if !bo.particlesRunning {
			return true
		}
		bo.particlesRunning = false
		bo.particlesFinished = false
		if !bo.Emitter.Active() {
			bo.particlesFinished = true
			s.handleParticlesFinished(bo)
		}
		return true
	default:
		return false
	}
}

// StopAndClearParticles stops emission and clears all live particles, sub-emitters, and trails on object id immediately.
// It returns false when id is unknown, freed, or has no particle attachment.
func (s *BuiltScene) StopAndClearParticles(id string) bool {
	bo := s.Object(id)
	if bo == nil || bo.isDead() {
		return false
	}
	switch {
	case bo.Effect != nil:
		bo.particlesRunning = false
		bo.particlesFinished = true
		bo.Effect.StopAndClear()
		return true
	case bo.Emitter != nil:
		bo.particlesRunning = false
		bo.particlesFinished = true
		bo.Emitter.Clear()
		return true
	default:
		return false
	}
}

// RestartParticles resets and restarts the particle emitter or effect attached to object id from the beginning.
// It returns false when id is unknown, freed, or has no particle attachment.
func (s *BuiltScene) RestartParticles(id string) bool {
	bo := s.Object(id)
	if bo == nil || bo.isDead() {
		return false
	}
	switch {
	case bo.Effect != nil:
		bo.particlesRunning = true
		bo.particlesFinished = false
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(false)
			wx, wy, _ := bo.attachedParticlesTransform2D()
			bo.Effect.Play(wx, wy)
			bo.syncParticlesAttachment(false)
		} else {
			wx, wy, wrot := emitterWorldTransform(bo.Parent, bo.Doc, bo.World)
			bo.Effect.SetTransform(wx, wy, wrot)
			bo.Effect.Play(wx, wy)
		}
		return true
	case bo.Emitter != nil:
		bo.particlesRunning = true
		bo.particlesFinished = false
		bo.Emitter.Reset()
		if bo.particlesAttachTarget != nil {
			bo.syncParticlesAttachment(true)
		}
		if bo.Emitter.Prewarm > 0 {
			bo.Emitter.Seek(bo.Emitter.Prewarm, particles.DefaultPrewarmStep)
		}
		return true
	default:
		return false
	}
}

func (s *BuiltScene) handleParticlesFinished(bo *BuiltObject) {
	if s == nil || bo == nil || bo.isDead() {
		return
	}
	bo.particlesRunning = false
	s.emitParticlesFinished(bo)
	if bo.isDead() || bo.particlesRunning || (bo.Effect != nil && !bo.Effect.Finished()) {
		return
	}
	switch bo.particlesOnFinished {
	case "destroy":
		s.QueueFree(bo.ID)
	case "disable":
		bo.inactive = true
	case "hide":
		if bo.Doc != nil {
			bo.Doc.Visible = Bool(false)
			bo.Sync()
		}
	}
}

func (s *BuiltScene) emitParticlesFinished(bo *BuiltObject) {
	seen := make([]*Signals, 0, 4+len(s.boundSignals))
	emitOnce := func(sig *Signals) {
		if sig == nil || slices.Contains(seen, sig) {
			return
		}
		seen = append(seen, sig)
		_ = sig.Emit(bo.ID, ParticlesHandlerSet+".finished", nil)
	}
	emitOnce(bo.signals)
	emitOnce(s.Signals)
	emitOnce(s.ScreenSignals)
	for _, sig := range s.boundSignals {
		emitOnce(sig)
	}
}

func (s *BuiltScene) finalizeParticlesAttach(pathDoc *SceneDoc) error {
	for li, bl := range s.Layers {
		for _, bo := range bl.Emitters {
			if err := s.bindParticlesAttach(pathDoc, li, bl, bo); err != nil {
				return err
			}
		}
		for _, bo := range bl.Effects {
			if err := s.bindParticlesAttach(pathDoc, li, bl, bo); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *BuiltScene) bindParticlesAttach(pathDoc *SceneDoc, layerIdx int, bl *BuiltLayer, bo *BuiltObject) error {
	if bo == nil || bo.Doc == nil || bo.Doc.Particles == nil || bo.Doc.Particles.Attach == nil {
		return nil
	}
	att := bo.Doc.Particles.Attach
	target := s.Object(att.Object)
	if target == nil || target.Skeleton == nil {
		err := objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles attach object %q has no skeletal component", att.Object), "particles", "attach", "object")
		return locateObjectField(err, func(id string) []string { return docObjectPath(pathDoc, layerIdx, id) })
	}
	if _, ok := target.Skeleton.WorldBone(att.Bone); !ok {
		err := objectFieldErr(bl.Name, bo.ID, fmt.Errorf("particles attach bone %q not found on skeletal object %q", att.Bone, att.Object), "particles", "attach", "bone")
		return locateObjectField(err, func(id string) []string { return docObjectPath(pathDoc, layerIdx, id) })
	}
	bo.particlesAttachTarget = target
	bo.particlesAttachBone = att.Bone
	bo.particlesFollow = bo.Doc.Particles.Follow.Clone()
	bo.syncParticlesAttachment(true)
	if bo.particlesPendingPlay && bo.Effect != nil && bo.particlesRunning {
		wx, wy, _ := bo.attachedParticlesTransform2D()
		bo.Effect.Play(wx, wy)
		bo.syncParticlesAttachment(true)
		bo.particlesPendingPlay = false
	}
	if bo.particlesPendingPrewarm > 0 && bo.Emitter != nil && bo.particlesRunning {
		bo.Emitter.Seek(bo.particlesPendingPrewarm, particles.DefaultPrewarmStep)
		bo.particlesPendingPrewarm = 0
	}
	return nil
}

func (bo *BuiltObject) attachedParticlesTransform2D() (wx, wy, wrot float32) {
	if bo == nil || bo.particlesAttachTarget == nil || bo.particlesAttachTarget.Skeleton == nil {
		return emitterWorldTransform(bo.Parent, bo.Doc, bo.World)
	}
	bt, ok := bo.particlesAttachTarget.Skeleton.WorldBone(bo.particlesAttachBone)
	if !ok {
		return emitterWorldTransform(bo.Parent, bo.Doc, bo.World)
	}
	followPos := bo.particlesFollow.EffectivePosition()
	followRot := bo.particlesFollow.EffectiveRotation()
	followScale := bo.particlesFollow.EffectiveScale()
	var ox, oy, orot float32
	if bo.Doc != nil {
		ox, oy, orot = bo.Doc.X, bo.Doc.Y, bo.Doc.Rotation
	}
	if followPos {
		dx, dy := ox, oy
		if followScale {
			dx *= bt.ScaleX
			dy *= bt.ScaleY
		}
		if followRot && bt.Rotation != 0 {
			sn, cs := math.Sincos(float64(bt.Rotation))
			dx, dy = float32(float64(dx)*cs-float64(dy)*sn), float32(float64(dx)*sn+float64(dy)*cs)
		}
		wx = bt.X + dx
		wy = bt.Y + dy
	} else {
		wx, wy, _ = emitterWorldTransform(bo.Parent, bo.Doc, bo.World)
	}
	if followRot {
		wrot = bt.Rotation + orot
	} else {
		wrot = orot
	}
	return wx, wy, wrot
}

func (bo *BuiltObject) syncParticlesAttachment(initial bool) {
	if bo == nil || bo.particlesAttachTarget == nil || bo.particlesAttachTarget.Skeleton == nil {
		return
	}
	bt, ok := bo.particlesAttachTarget.Skeleton.WorldBone(bo.particlesAttachBone)
	if !ok {
		return
	}
	wx, wy, wrot := bo.attachedParticlesTransform2D()
	var emScale float32 = 1
	if bo.particlesFollow.EffectiveScale() {
		s := (float32(math.Abs(float64(bt.ScaleX))) + float32(math.Abs(float64(bt.ScaleY)))) * 0.5
		if s > 0 && !math.IsNaN(float64(s)) && !math.IsInf(float64(s), 0) {
			emScale = s
		}
	}
	if bo.Emitter != nil {
		x, y, rot := bo.emitterPlacement(wx, wy, wrot)
		if initial {
			bo.Emitter.X, bo.Emitter.Y = x, y
		} else {
			bo.Emitter.Follow(x, y)
		}
		bo.Emitter.Rotation = rot
		bo.Emitter.Scale = emScale
	}
	if bo.Effect != nil {
		bo.Effect.SetTransform(wx, wy, wrot)
	}
}
