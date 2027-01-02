package sceneformat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csgpoly"
	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// CurrentVersion is the newest scene format schema version, the one new documents are written in. Version 2 adds scene instancing (ObjectDoc.Scene and ObjectDoc.Overrides), inheritance (SceneDoc.Inherits, SceneDoc.Overrides and SceneDoc.LayerOverrides) and glTF models (ObjectDoc.Model, ObjectDoc.ModelNode and ObjectDoc.ModelMesh). Version 3 adds parallax and repeating layers (LayerDoc.ParallaxX, LayerDoc.ParallaxY, LayerDoc.RepeatX, LayerDoc.RepeatY, LayerDoc.RepeatWidth and LayerDoc.RepeatHeight, and the matching fields on LayerOverride) and tilemap offsets (TilemapDoc.OffsetX and TilemapDoc.OffsetY). Version 4 adds 3D lights (ObjectDoc.Light), 3D cameras (ObjectDoc.Camera), 3D reflection probes (ObjectDoc.ReflectionProbe), 3D light probe grids (ObjectDoc.LightProbeGrid), 3D terrains (ObjectDoc.Terrain), Loop subdivision of primitives and CSG roots (ObjectDoc.Subdivide), automatic envelope mesh skinning (ObjectDoc.Skin), scene environment settings (SceneDoc.Environment), sprites drawn about their object's origin rather than their frame's pivot (SpriteRef.IgnorePivot) and isometric, staggered and hexagonal inline tilemaps (TilemapDoc.Orientation, TilemapDoc.StaggerAxis, TilemapDoc.StaggerIndex and TilemapDoc.HexSideLength).
const CurrentVersion = 4

// MinVersion is the oldest scene format schema version this package still reads. A version 1, 2 or 3 document is read and written unchanged, and may not use any field added by a newer version.
const MinVersion = 1

// SchemaURL is where the JSON Schema of version 1 scene documents is published. Encode names it in a yaml-language-server comment on the first line of a version 1 document, so editors that run the YAML language server (such as VS Code's YAML extension) and AI tools validate and complete a scene file as it is written.
const SchemaURL = "https://nsgo.games/schemas/scene.v1.json"

// SchemaComment is the first line Encode writes for a version 1 document: a YAML comment that points a YAML language server at SchemaURL. Parse ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// SchemaURLV2 is where the JSON Schema of version 2 scene documents is published, named by SchemaCommentV2 as SchemaURL is by SchemaComment.
const SchemaURLV2 = "https://nsgo.games/schemas/scene.v2.json"

// SchemaCommentV2 is the first line Encode writes for a version 2 document, pointing a YAML language server at SchemaURLV2.
const SchemaCommentV2 = "# yaml-language-server: $schema=" + SchemaURLV2

// SchemaURLV3 is where the JSON Schema of version 3 scene documents is published, named by SchemaCommentV3 as SchemaURL is by SchemaComment.
const SchemaURLV3 = "https://nsgo.games/schemas/scene.v3.json"

// SchemaCommentV3 is the first line Encode writes for a version 3 document, pointing a YAML language server at SchemaURLV3.
const SchemaCommentV3 = "# yaml-language-server: $schema=" + SchemaURLV3

// SchemaURLV4 is where the JSON Schema of version 4 scene documents is published, named by SchemaCommentV4 as SchemaURL is by SchemaComment.
const SchemaURLV4 = "https://nsgo.games/schemas/scene.v4.json"

// SchemaCommentV4 is the first line Encode writes for a version 4 document, pointing a YAML language server at SchemaURLV4.
const SchemaCommentV4 = "# yaml-language-server: $schema=" + SchemaURLV4

// SchemaURLFor returns the published JSON Schema URL for a scene document version. Unknown versions return the newest schema URL.
func SchemaURLFor(version int) string {
	switch {
	case version == 1:
		return SchemaURL
	case version == 2:
		return SchemaURLV2
	case version == 3:
		return SchemaURLV3
	default:
		return SchemaURLV4
	}
}

// SchemaCommentFor returns the first line Encode writes for a document of the given version: SchemaComment for version 1, SchemaCommentV2 for version 2, SchemaCommentV3 for version 3, and SchemaCommentV4 for version 4.
func SchemaCommentFor(version int) string {
	switch {
	case version >= 4:
		return SchemaCommentV4
	case version == 3:
		return SchemaCommentV3
	case version == 2:
		return SchemaCommentV2
	default:
		return SchemaComment
	}
}

// Space is the coordinate space a layer draws in.
type Space string

const (
	// SpaceWorld draws the layer under the scene's camera transform.
	SpaceWorld Space = "world"
	// SpaceScreen draws the layer directly in canvas coordinates, ignoring the camera.
	SpaceScreen Space = "screen"
)

// SceneDoc is the root of a versioned YAML scene document.
type SceneDoc struct {
	// Version is the schema version, from MinVersion to CurrentVersion. Encode writes it back as it is.
	Version int `yaml:"version" schema:"required"`
	// UID is the scene file's stable ID, which stays the same when the file is renamed or moved so the tools can find it again (see package refs); empty until a tool such as game index gives it one. When set it must be a UID as resource.NewUID returns it. Resolve keeps the UID of the scene it resolves, not its base's. Both versions accept it.
	UID string `yaml:"uid,omitempty"`
	// Inherits optionally names a base scene file by its slash-separated path from the project root, such as "scenes/enemy.scene.yaml". The scene then starts as a copy of its base and changes only what it declares: its own scalar fields, camera and tilemaps replace the base's when set, its Overrides and LayerOverrides change inherited objects and layers, and its Layers add objects to the base's layers of the same name or add new layers after them. Resolve applies it. Version 2.
	Inherits string `yaml:"inherits,omitempty"`
	// Name is the scene's human-readable name.
	Name string `yaml:"name,omitempty"`
	// NavMesh optionally names the scene's baked navigation mesh file by its slash-separated path from the project root, such as "levels/level1.navmesh.yaml": a navbake3d file with one mesh per agent type, which the game navmesh command writes from the scene's geometry. In a scene that inherits another, a NavMesh set replaces the base's. Both versions accept it.
	NavMesh string `yaml:"navMesh,omitempty"`
	// Lightmaps optionally names the scene's baked lightmap sidecar file by its slash-separated path from the project root, such as "levels/level1.lightmaps.yaml", written by `game bake lightmaps`. In a scene that inherits another, a Lightmaps set replaces the base's.
	Lightmaps string `yaml:"lightmaps,omitempty"`
	// VirtualWidth and VirtualHeight are the scene's virtual viewport size in points. Both must be 0 or both positive.
	VirtualWidth  float32 `yaml:"virtualWidth,omitempty" schema:"minimum=0"`
	VirtualHeight float32 `yaml:"virtualHeight,omitempty" schema:"minimum=0"`
	// BackgroundColor is an optional CSS color string parsed with core.ParseColor.
	BackgroundColor string `yaml:"backgroundColor,omitempty"`
	// AmbientColor is an optional CSS color string parsed with core.ParseColor (for example "rgba(12, 16, 30, 0.85)" or "#0c101ed8") that sets the 2D lighting ambient darkness tint (lights2d.Scene.Ambient). Both versions accept it.
	AmbientColor string `yaml:"ambientColor,omitempty"`
	// Lighting2D optionally configures scene-wide 2D lighting settings (lights2d.Scene.Mode, BufferScale, and LightComposite).
	Lighting2D *Lighting2DDoc `yaml:"lighting2d,omitempty"`
	// Modulate is an optional hex color ("#rrggbb" or "#rrggbbaa") multiplying every layer of the scene; empty leaves the scene untinted.
	Modulate string `yaml:"modulate,omitempty"`
	// SoundZoneDefaultBus optionally names the audio bus that stays at full weight while the listener is outside every soundZone, the default bus of the scene's sound.ZoneRouter. A soundZone's bus is silent outside every zone unless it is this bus, so a scene whose zones sit on the bus its sounds play on (such as "effects", for room reverb) sets it to that bus: the bus then plays dry outside the zones and only the zones' sends fade in and out. Empty leaves no bus active outside the zones. In a scene that inherits another, a SoundZoneDefaultBus set replaces the base's. All versions accept it.
	SoundZoneDefaultBus string `yaml:"soundZoneDefaultBus,omitempty"`
	// Camera holds the default camera transform for world-space layers. Nil leaves world space untransformed.
	Camera *CameraDoc `yaml:"camera,omitempty"`
	// Environment holds 3D sky, ambient/IBL lighting, fog, tone mapping and exposure settings. Version 4.
	Environment *EnvironmentDoc `yaml:"environment,omitempty"`
	// Render optionally configures the scene's default output render settings (resolution, pixel aspect ratio, frame rate and frame range) that tools and headless renderers use when no explicit size or aspect is given.
	Render *RenderDoc `yaml:"render,omitempty"`
	// Physics3D optionally configures per-scene 3D physics world settings (gravity, solver iterations, substeps and fixed step) that override project defaults from game.yaml when building a 3D physics world.
	Physics3D *Physics3DDoc `yaml:"physics3d,omitempty"`
	// Tilemaps defines reusable named tilemaps referenced by layers via TilemapDoc.Ref.
	Tilemaps map[string]*TilemapDoc `yaml:"tilemaps,omitempty"`
	// LayerOverrides changes the inherited layers named by its keys; it requires Inherits. Version 2.
	LayerOverrides map[string]LayerOverride `yaml:"layerOverrides,omitempty"`
	// Overrides changes the inherited objects whose IDs are its keys, nested children and the objects of instanced scenes (such as "enemy_1/body") included; it requires Inherits. Version 2.
	Overrides map[string]ObjectOverride `yaml:"overrides,omitempty"`
	// ParameterValues supplies values for parameters declared by the base scene named in Inherits; it requires Inherits. Resolve applies them before Overrides. Version 2.
	ParameterValues map[string]any `yaml:"parameterValues,omitempty"`
	// Parameters declares the typed values exposed by this reusable scene.
	Parameters []SceneParameter `yaml:"parameters,omitempty"`
	// Partition optionally declares how a large scene is split into streamed spatial cells.
	Partition *Partition `yaml:"partition,omitempty"`
	// DataLayers optionally declares named data layers that group objects to load, pause, and activate at run time, or marks editor-only layers stripped from build output.
	DataLayers []DataLayerDoc `yaml:"dataLayers,omitempty"`
	// Layers are the scene's layers, drawn lowest Order first and in slice order for equal Order. In a scene that inherits another, a layer named like one of the base's adds its objects to that layer and may set nothing else (LayerOverrides changes the layer itself), and any other layer is added after the base's layers.
	Layers []LayerDoc `yaml:"layers,omitempty"`
	// Connections connect events of the scene's objects to handlers of its objects, so a button can open a door with no Go code that wires the two. Connect binds them to the handlers a ComponentRegistry declares, and Resolve carries the connections of instanced and inherited scenes into the scene that uses them.
	Connections []ConnectionDoc `yaml:"connections,omitempty"`
}

// RenderDoc configures a scene's default output render settings (SceneDoc.Render): output resolution in pixels, pixel aspect ratio, frame rate and optional frame range. Headless renderers and tools default to these settings when no explicit size or aspect is overridden.
type RenderDoc struct {
	// Resolution is the default output image size [width, height] in pixels; both components must be positive when set.
	Resolution *[2]int `yaml:"resolution,omitempty,flow"`
	// PixelAspect is the width-to-height ratio of one output pixel (1.0 for square pixels, >1.0 for wide anamorphic pixels); nil defaults to 1. Must be finite and positive when set.
	PixelAspect *float32 `yaml:"pixelAspect,omitempty" schema:"exclusiveMinimum=0"`
	// FPS is the scene's nominal frame rate in frames per second (for example 24, 29.97, 30 or 60). Must be finite and positive when set.
	FPS *float32 `yaml:"fps,omitempty" schema:"exclusiveMinimum=0"`
	// FrameRange is the scene's optional inclusive [start, end] frame range, with start <= end.
	FrameRange *[2]int `yaml:"frameRange,omitempty,flow"`
}

// Clone returns a deep copy of r, or nil when r is nil.
func (r *RenderDoc) Clone() *RenderDoc {
	if r == nil {
		return nil
	}
	return &RenderDoc{
		Resolution:  clonePtr(r.Resolution),
		PixelAspect: clonePtr(r.PixelAspect),
		FPS:         clonePtr(r.FPS),
		FrameRange:  clonePtr(r.FrameRange),
	}
}

// EffectiveResolution returns r.Resolution when set and positive, or (defaultWidth, defaultHeight) otherwise.
func (r *RenderDoc) EffectiveResolution(defaultWidth, defaultHeight int) (width, height int) {
	if r != nil && r.Resolution != nil && r.Resolution[0] > 0 && r.Resolution[1] > 0 {
		return r.Resolution[0], r.Resolution[1]
	}
	return defaultWidth, defaultHeight
}

// EffectivePixelAspect returns r.PixelAspect when set, finite and positive, defaulting to 1 for square pixels.
func (r *RenderDoc) EffectivePixelAspect() float32 {
	if r == nil || r.PixelAspect == nil || !isFinite(*r.PixelAspect) || *r.PixelAspect <= 0 {
		return 1
	}
	return *r.PixelAspect
}

// UnmarshalYAML decodes RenderDoc strictly, refusing unknown or duplicate keys and requiring resolution and frameRange to be 2-element YAML sequences rather than letting yaml/v3 zero-pad shorter lists.
func (r *RenderDoc) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fieldErr([]string{"render"}, "sceneformat: render must be a YAML mapping")
	}
	seen := make(map[string]bool, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		k, v := value.Content[i], value.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return fieldErr([]string{"render"}, "sceneformat: render key must be a string")
		}
		if seen[k.Value] {
			return fieldErr([]string{"render", k.Value}, "sceneformat: duplicate render field %q", k.Value)
		}
		seen[k.Value] = true
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			continue
		}
		switch k.Value {
		case "resolution":
			if v.Kind != yaml.SequenceNode || len(v.Content) != 2 {
				return fieldErr([]string{"render", "resolution"}, "sceneformat: render resolution must be a 2-element [width, height] list")
			}
			var pair [2]int
			if err := v.Decode(&pair); err != nil {
				return err
			}
			r.Resolution = &pair
		case "pixelAspect":
			var f float32
			if err := v.Decode(&f); err != nil {
				return err
			}
			r.PixelAspect = &f
		case "fps":
			var f float32
			if err := v.Decode(&f); err != nil {
				return err
			}
			r.FPS = &f
		case "frameRange":
			if v.Kind != yaml.SequenceNode || len(v.Content) != 2 {
				return fieldErr([]string{"render", "frameRange"}, "sceneformat: render frameRange must be a 2-element [start, end] list")
			}
			var pair [2]int
			if err := v.Decode(&pair); err != nil {
				return err
			}
			r.FrameRange = &pair
		default:
			return fieldErr([]string{"render", k.Value}, "sceneformat: unknown field %q in render", k.Value)
		}
	}
	return nil
}

// EffectiveAspect returns the display aspect ratio (float32(float64(width) * float64(pixelAspect) / float64(height))) for the given output size. When width or height is non-positive, it falls back to r.Resolution if valid, or 1 otherwise.
func (r *RenderDoc) EffectiveAspect(width, height int) float32 {
	if width <= 0 || height <= 0 {
		if r != nil && r.Resolution != nil && r.Resolution[0] > 0 && r.Resolution[1] > 0 {
			width, height = r.Resolution[0], r.Resolution[1]
		} else {
			return 1
		}
	}
	return float32(float64(width) * float64(r.EffectivePixelAspect()) / float64(height))
}

// Physics3DDoc configures optional per-scene 3D physics world settings (SceneDoc.Physics3D).
// Each set field overrides the corresponding project default from game.yaml (PhysicsSettings) and engine default when building a 3D physics world.
type Physics3DDoc struct {
	// Gravity is the 3D gravity acceleration [x, y, z] in units per second squared; nil falls back to the project or engine default (0, -9.81, 0), while [0, 0, 0] explicitly sets zero gravity. All components must be finite.
	Gravity *[3]float32 `yaml:"gravity,omitempty,flow"`
	// SolverIterations is the number of velocity and positional solver passes per substep; nil falls back to the project or engine default (8). Must be positive when set.
	SolverIterations *int `yaml:"solverIterations,omitempty" schema:"minimum=1"`
	// Substeps is the number of dynamics substeps per World.Step; nil falls back to physics3d.DefaultSubsteps (4). Must be positive when set.
	Substeps *int `yaml:"substeps,omitempty" schema:"minimum=1"`
	// FixedStep is the fixed simulation step duration in seconds (for example 0.016666668 for 60 Hz); nil falls back to PhysicsSettings.FixedStep or scenemodel.DefaultPhysicsStep (1/60 s). Must be finite and positive when set.
	FixedStep *float32 `yaml:"fixedStep,omitempty" schema:"exclusiveMinimum=0"`
}

// Clone returns a deep copy of p, or nil when p is nil.
func (p *Physics3DDoc) Clone() *Physics3DDoc {
	if p == nil {
		return nil
	}
	return &Physics3DDoc{
		Gravity:          clonePtr(p.Gravity),
		SolverIterations: clonePtr(p.SolverIterations),
		Substeps:         clonePtr(p.Substeps),
		FixedStep:        clonePtr(p.FixedStep),
	}
}

// FixedStepDuration returns p.FixedStep converted to a time.Duration, or 0 when p or p.FixedStep is nil or invalid.
func (p *Physics3DDoc) FixedStepDuration() time.Duration {
	if p == nil || p.FixedStep == nil || !isFinite(*p.FixedStep) || *p.FixedStep <= 0 {
		return 0
	}
	ns := math.Round(float64(*p.FixedStep) * float64(time.Second))
	if ns > float64(math.MaxInt64/2) {
		return 0
	}
	if ns < 1 {
		return time.Nanosecond
	}
	return time.Duration(ns)
}

// ApplyWorld applies p's set Gravity, SolverIterations, and Substeps overrides to w.
// It is a no-op when p or w is nil.
func (p *Physics3DDoc) ApplyWorld(w *physics3d.World) {
	if p == nil || w == nil {
		return
	}
	if p.Gravity != nil {
		w.Gravity = physics3d.Vec3{X: p.Gravity[0], Y: p.Gravity[1], Z: p.Gravity[2]}
	}
	if p.SolverIterations != nil && *p.SolverIterations > 0 {
		w.SolverIterations = *p.SolverIterations
	}
	if p.Substeps != nil && *p.Substeps > 0 {
		w.Substeps = *p.Substeps
	}
}

// UnmarshalYAML decodes Physics3DDoc strictly, refusing unknown or duplicate keys and requiring gravity to be a 3-element YAML sequence rather than letting yaml/v3 zero-pad shorter lists.
func (p *Physics3DDoc) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fieldErr([]string{"physics3d"}, "sceneformat: physics3d must be a YAML mapping")
	}
	seen := make(map[string]bool, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		k, v := value.Content[i], value.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return fieldErr([]string{"physics3d"}, "sceneformat: physics3d key must be a string")
		}
		if seen[k.Value] {
			return fieldErr([]string{"physics3d", k.Value}, "sceneformat: duplicate physics3d field %q", k.Value)
		}
		seen[k.Value] = true
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			continue
		}
		switch k.Value {
		case "gravity":
			if v.Kind != yaml.SequenceNode || len(v.Content) != 3 {
				return fieldErr([]string{"physics3d", "gravity"}, "sceneformat: physics3d gravity must be a 3-element [x, y, z] list")
			}
			var g [3]float32
			if err := v.Decode(&g); err != nil {
				return err
			}
			p.Gravity = &g
		case "solverIterations":
			var n int
			if err := v.Decode(&n); err != nil {
				return err
			}
			p.SolverIterations = &n
		case "substeps":
			var n int
			if err := v.Decode(&n); err != nil {
				return err
			}
			p.Substeps = &n
		case "fixedStep":
			var f float32
			if err := v.Decode(&f); err != nil {
				return err
			}
			p.FixedStep = &f
		default:
			return fieldErr([]string{"physics3d", k.Value}, "sceneformat: unknown field %q in physics3d", k.Value)
		}
	}
	return nil
}

// Lighting2DMode selects how 2D lighting composites onto lit layers in a YAML scene (Lighting2DDoc.Mode).
type Lighting2DMode string

const (
	// Lighting2DOverlay draws ambient darkness and lights directly onto the canvas without an offscreen light buffer (lights2d.Overlay, default).
	Lighting2DOverlay Lighting2DMode = "overlay"
	// Lighting2DMultiply renders ambient illumination and lights into an offscreen light buffer and composites it with core.CompositeMultiply (lights2d.Multiply).
	Lighting2DMultiply Lighting2DMode = "multiply"
)

// Lighting2DComposite selects how additive light glows composite onto the canvas in overlay mode (Lighting2DDoc.LightComposite).
type Lighting2DComposite string

const (
	// Lighting2DCompositeLighter composites additive glows with core.CompositeLighter (default).
	Lighting2DCompositeLighter Lighting2DComposite = "lighter"
	// Lighting2DCompositeScreen composites additive glows with core.CompositeScreen.
	Lighting2DCompositeScreen Lighting2DComposite = "screen"
	// Lighting2DCompositeSourceOver composites additive glows with core.CompositeSourceOver.
	Lighting2DCompositeSourceOver Lighting2DComposite = "sourceOver"
)

// Lighting2DDoc configures scene-wide 2D lighting settings (lights2d.Scene.Mode, BufferScale, and LightComposite) on SceneDoc.Lighting2D.
type Lighting2DDoc struct {
	// Mode selects how 2D lighting composites onto lit world layers: "overlay" (default) or "multiply".
	Mode Lighting2DMode `yaml:"mode,omitempty" schema:"enum=overlay|multiply"`
	// BufferScale sets the backing pixel scale of the offscreen light buffer in multiply mode, in (0, 2]; nil defaults to 1 (for example 0.5 for half-resolution lighting).
	BufferScale *float32 `yaml:"bufferScale,omitempty" schema:"exclusiveMinimum=0,maximum=2"`
	// LightComposite selects how additive light glows composite in overlay mode: "lighter" (default), "screen", or "sourceOver".
	LightComposite Lighting2DComposite `yaml:"lightComposite,omitempty" schema:"enum=lighter|screen|sourceOver"`
}

// Clone returns a deep copy of l, or nil when l is nil.
func (l *Lighting2DDoc) Clone() *Lighting2DDoc {
	if l == nil {
		return nil
	}
	out := *l
	if l.BufferScale != nil {
		s := *l.BufferScale
		out.BufferScale = &s
	}
	return &out
}

// EffectiveMode returns the lights2d.Mode configured by l, defaulting to lights2d.Overlay.
func (l *Lighting2DDoc) EffectiveMode() lights2d.Mode {
	if l != nil && l.Mode == Lighting2DMultiply {
		return lights2d.Multiply
	}
	return lights2d.Overlay
}

// EffectiveBufferScale returns l.BufferScale, defaulting to 1 when nil.
func (l *Lighting2DDoc) EffectiveBufferScale() float32 {
	if l == nil || l.BufferScale == nil {
		return 1
	}
	return *l.BufferScale
}

// EffectiveLightComposite returns the core.CompositeOp configured by l and whether it was explicitly set.
func (l *Lighting2DDoc) EffectiveLightComposite() (core.CompositeOp, bool) {
	if l == nil || l.LightComposite == "" {
		return core.CompositeLighter, false
	}
	switch l.LightComposite {
	case Lighting2DCompositeScreen:
		return core.CompositeScreen, true
	case Lighting2DCompositeSourceOver:
		return core.CompositeSourceOver, true
	default:
		return core.CompositeLighter, true
	}
}

// ConnectionDoc connects an event that one object emits to a handler of another object, of the same object, or of the built-in "game" target (SceneDoc.Connections). Signals.Emit calls the handler each time the object emits the event.
type ConnectionDoc struct {
	// From is the ID of the object that emits the event. In a scene that instances or inherits other scene files it may name their objects, such as "door_1/button".
	From string `yaml:"from" schema:"required,minLength=1"`
	// Event names an event a registered component type of From's object declares (ComponentType.Events), such as "pressed" or "button.pressed", or a custom scene event "scene.<name>" emitted by scene.emit.
	Event string `yaml:"event" schema:"required,minLength=1"`
	// To is the ID of the object whose handler runs, or "game" for the built-in game target (vars.set, vars.add, sound.play, scene.change, save.slot).
	To string `yaml:"to" schema:"required,minLength=1"`
	// Handler names a handler a registered component type of To's object declares (ComponentType.Handlers), such as "open" or "door.open", a built-in scene handler on any object (scene.destroy, scene.spawn, scene.set, scene.show, scene.hide, scene.emit), or a built-in game handler when To is "game".
	Handler string `yaml:"handler" schema:"required,minLength=1"`
	// Args are values for the handler's params by name; a param left out takes its default. Each is a bool, a number, a string, or a pkg/expr expression string (such as "score * 2") evaluated against flow variables and event context.
	Args map[string]any `yaml:"args,omitempty"`
	// Once disconnects the connection after the first time the event fires.
	Once bool `yaml:"once,omitempty"`
	// When is an optional pkg/expr boolean condition the handler runs only while it holds, such as "score >= 10" or "has_item(\"key\")", evaluated against Signals.SetRuleContext / flow.Vars and event context. Empty means always. A once connection whose condition is false stays connected. Validate refuses an expression it cannot parse.
	When string `yaml:"when,omitempty"`
}

// LayerOverride changes an inherited layer in a scene that inherits another (SceneDoc.LayerOverrides). A field left unset keeps the base layer's value.
type LayerOverride struct {
	// Space replaces the layer's space when set.
	Space Space `yaml:"space,omitempty" schema:"enum=world|screen"`
	// Order replaces the layer's draw order when set.
	Order *int `yaml:"order,omitempty"`
	// Visible replaces the layer's visibility when set.
	Visible *bool `yaml:"visible,omitempty"`
	// Tint replaces the layer's hex tint color ("#rrggbb" or "#rrggbbaa") when set; "" clears it.
	Tint *string `yaml:"tint,omitempty"`
	// Opacity replaces the layer's opacity in [0, 1] when set.
	Opacity *float32 `yaml:"opacity,omitempty" schema:"minimum=0,maximum=1"`
	// ParallaxX replaces the layer's horizontal parallax scroll factor when set. Version 3.
	ParallaxX *float32 `yaml:"parallaxX,omitempty"`
	// ParallaxY replaces the layer's vertical parallax scroll factor when set. Version 3.
	ParallaxY *float32 `yaml:"parallaxY,omitempty"`
	// AutoscrollX replaces the layer's horizontal autoscroll speed in layer points per second when set.
	AutoscrollX *float32 `yaml:"autoscrollX,omitempty"`
	// AutoscrollY replaces the layer's vertical autoscroll speed in layer points per second when set.
	AutoscrollY *float32 `yaml:"autoscrollY,omitempty"`
	// Scale replaces the layer's uniform scale factor when set.
	Scale *float32 `yaml:"scale,omitempty"`
	// Rotation replaces the layer's clockwise rotation in radians when set.
	Rotation *float32 `yaml:"rotation,omitempty"`
	// VisibilityLayers replaces the layer's named visibility layers (from game.yaml) when set; an empty slice clears them to all viewports.
	VisibilityLayers *[]string `yaml:"visibilityLayers,omitempty,flow"`
	// LightMask replaces the layer's 32-bit 2D light mask when set; 0 marks an unlit layer. Version 4.
	LightMask *uint32 `yaml:"lightMask,omitempty"`
	// RepeatX replaces whether a world-space layer tiles horizontally across the camera's visible region when set. Version 3.
	RepeatX *bool `yaml:"repeatX,omitempty"`
	// RepeatY replaces whether a world-space layer tiles vertically across the camera's visible region when set. Version 3.
	RepeatY *bool `yaml:"repeatY,omitempty"`
	// RepeatWidth replaces the horizontal repeat period in layer points when set. Version 3.
	RepeatWidth *float32 `yaml:"repeatWidth,omitempty" schema:"minimum=0"`
	// RepeatHeight replaces the vertical repeat period in layer points when set. Version 3.
	RepeatHeight *float32 `yaml:"repeatHeight,omitempty" schema:"minimum=0"`
	// IgnoreCameraZoom replaces whether the layer ignores the camera's zoom factor when set.
	IgnoreCameraZoom *bool `yaml:"ignoreCameraZoom,omitempty"`
	// IgnoreCameraRotation replaces whether the layer ignores the camera's rotation when set.
	IgnoreCameraRotation *bool `yaml:"ignoreCameraRotation,omitempty"`
	// LimitBeginX replaces the minimum horizontal parallax scroll coordinate in layer points when set.
	LimitBeginX *float32 `yaml:"limitBeginX,omitempty"`
	// LimitBeginY replaces the minimum vertical parallax scroll coordinate in layer points when set.
	LimitBeginY *float32 `yaml:"limitBeginY,omitempty"`
	// LimitEndX replaces the maximum horizontal parallax scroll coordinate in layer points when set.
	LimitEndX *float32 `yaml:"limitEndX,omitempty"`
	// LimitEndY replaces the maximum vertical parallax scroll coordinate in layer points when set.
	LimitEndY *float32 `yaml:"limitEndY,omitempty"`
	// FollowViewport replaces whether a SpaceScreen layer tracks the scene camera when set.
	FollowViewport *bool `yaml:"followViewport,omitempty"`
	// FollowViewportScale replaces the camera scale factor for a FollowViewport SpaceScreen layer when set (0 defaults to 1).
	FollowViewportScale *float32 `yaml:"followViewportScale,omitempty" schema:"minimum=0"`
	// Isolate composites the layer's items at full internal opacity into a bounded per-frame offscreen canvas before applying Tint and Opacity once, preventing double-blended overlaps between overlapping objects.
	Isolate *bool `yaml:"isolate,omitempty"`
	// CacheAsTexture replaces whether the layer bakes its content into a retained offscreen texture across frames.
	CacheAsTexture *bool `yaml:"cacheAsTexture,omitempty"`
	// YSort replaces whether the layer depth-sorts its drawables and Y-sorted tilemap rows by ascending baseline Y within each Z level.
	YSort *bool `yaml:"ySort,omitempty"`
	// YSortOrigin replaces the vertical baseline offset in points added to objects when YSort is enabled.
	YSortOrigin *float32 `yaml:"ySortOrigin,omitempty"`
	// Tilemap replaces the layer's tilemap when set.
	Tilemap *TilemapDoc `yaml:"tilemap,omitempty"`
}

// CameraDoc describes a 2D camera transform and optional follow rig and trauma shake settings for world-space layers.
type CameraDoc struct {
	// X and Y are the world coordinates centered in the virtual viewport (or mapped to the origin when virtual dimensions are 0).
	X float32 `yaml:"x,omitempty"`
	Y float32 `yaml:"y,omitempty"`
	// Zoom is the camera zoom factor; nil defaults to 1. Must be positive when set.
	Zoom *float32 `yaml:"zoom,omitempty" schema:"exclusiveMinimum=0"`
	// Rotation turns the camera clockwise in radians; world geometry rotates by -Rotation around (X, Y).
	Rotation float32 `yaml:"rotation,omitempty"`
	// Bounds optionally clamps the camera view inside a world rectangle.
	Bounds *BoundsDoc `yaml:"bounds,omitempty"`
	// Follow optionally configures a tilemap.CameraRig for target tracking, drag margins, look-ahead, separate smoothing and smoothed limits.
	Follow *CameraFollowDoc `yaml:"follow,omitempty"`
	// Shake optionally configures trauma-driven camera shake (tilemap.ShakeProfile).
	Shake *CameraShakeDoc `yaml:"shake,omitempty"`
}

// CameraFollowDoc configures a 2D camera follow rig (tilemap.CameraRig) in a scene file.
type CameraFollowDoc struct {
	// OffsetX shifts the view center horizontally relative to the target in world points.
	OffsetX float32 `yaml:"offsetX,omitempty"`
	// OffsetY shifts the view center vertically relative to the target in world points.
	OffsetY float32 `yaml:"offsetY,omitempty"`
	// DeadZone optionally defines the drag-margin dead zone as fractions of the view size from the view center; nil disables the dead zone.
	DeadZone *CameraDeadZoneDoc `yaml:"deadZone,omitempty"`
	// LookAheadX scales horizontal target velocity into world-point lead ahead of the target.
	LookAheadX float32 `yaml:"lookAheadX,omitempty"`
	// LookAheadY scales vertical target velocity into world-point lead ahead of the target.
	LookAheadY float32 `yaml:"lookAheadY,omitempty"`
	// MaxLookAhead caps the Euclidean length of the look-ahead vector in world points; 0 leaves it uncapped. Must be non-negative.
	MaxLookAhead float32 `yaml:"maxLookAhead,omitempty" schema:"minimum=0"`
	// PositionSpeed is the exponential smoothing rate per second for camera position and look-ahead; 0 snaps immediately. Must be non-negative.
	PositionSpeed float32 `yaml:"positionSpeed,omitempty" schema:"minimum=0"`
	// RotationSpeed is the exponential smoothing rate per second for camera rotation when FollowRotation is true; 0 snaps immediately. Must be non-negative.
	RotationSpeed float32 `yaml:"rotationSpeed,omitempty" schema:"minimum=0"`
	// ZoomSpeed is the exponential smoothing rate per second for zoom changes set via CameraRig.SetZoom; 0 snaps immediately. Must be non-negative.
	ZoomSpeed float32 `yaml:"zoomSpeed,omitempty" schema:"minimum=0"`
	// LimitSpeed is the exponential smoothing rate per second for easing into changed camera Bounds; 0 hard-clamps immediately. Must be non-negative.
	LimitSpeed float32 `yaml:"limitSpeed,omitempty" schema:"minimum=0"`
	// FollowRotation rotates the camera toward the target's rotation along the shortest arc when true; false ignores target rotation.
	FollowRotation bool `yaml:"followRotation,omitempty"`
}

// CameraDeadZoneDoc defines the 2D camera drag-margin dead zone as non-negative fractions of the view size from the view center in each direction. Left+Right and Top+Bottom may each be at most 1.
type CameraDeadZoneDoc struct {
	// Left is the drag margin fraction extending left from the view center, in [0, 1].
	Left float32 `yaml:"left,omitempty" schema:"minimum=0,maximum=1"`
	// Right is the drag margin fraction extending right from the view center, in [0, 1].
	Right float32 `yaml:"right,omitempty" schema:"minimum=0,maximum=1"`
	// Top is the drag margin fraction extending upward from the view center, in [0, 1].
	Top float32 `yaml:"top,omitempty" schema:"minimum=0,maximum=1"`
	// Bottom is the drag margin fraction extending downward from the view center, in [0, 1].
	Bottom float32 `yaml:"bottom,omitempty" schema:"minimum=0,maximum=1"`
}

// CameraShakeDoc configures trauma-driven 2D camera shake (tilemap.ShakeProfile and tilemap.Camera.ShakeSeed) in a scene file.
type CameraShakeDoc struct {
	// MaxOffset is the maximum world-point translation displacement at full trauma (1); 0 disables translation unless MaxRoll is also 0. Must be non-negative.
	MaxOffset float32 `yaml:"maxOffset,omitempty" schema:"minimum=0"`
	// MaxRoll is the maximum clockwise rotational displacement in radians at full trauma (1); 0 disables roll unless MaxOffset is also 0. Must be non-negative.
	MaxRoll float32 `yaml:"maxRoll,omitempty" schema:"minimum=0"`
	// Frequency is the smooth noise sampling frequency in cycles per second; 0 uses the default (12). Must be non-negative.
	Frequency float32 `yaml:"frequency,omitempty" schema:"minimum=0"`
	// Decay is the linear trauma decay rate per second; 0 uses the default (1.5). Must be non-negative.
	Decay float32 `yaml:"decay,omitempty" schema:"minimum=0"`
	// Seed seeds deterministic camera shake noise; 0 uses the fixed default seed.
	Seed uint64 `yaml:"seed,omitempty"`
}

// EffectiveZoom returns the camera's zoom factor, defaulting to 1 when Zoom is nil.
func (c *CameraDoc) EffectiveZoom() float32 {
	if c == nil || c.Zoom == nil {
		return 1
	}
	return *c.Zoom
}

// Clone returns a deep copy of c, or nil when c is nil.
func (c *CameraDoc) Clone() *CameraDoc {
	if c == nil {
		return nil
	}
	out := *c
	if c.Zoom != nil {
		z := *c.Zoom
		out.Zoom = &z
	}
	if c.Bounds != nil {
		b := *c.Bounds
		out.Bounds = &b
	}
	out.Follow = c.Follow.Clone()
	out.Shake = c.Shake.Clone()
	return &out
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *CameraFollowDoc) Clone() *CameraFollowDoc {
	if f == nil {
		return nil
	}
	out := *f
	out.DeadZone = f.DeadZone.Clone()
	return &out
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *CameraDeadZoneDoc) Clone() *CameraDeadZoneDoc {
	if d == nil {
		return nil
	}
	out := *d
	return &out
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *CameraShakeDoc) Clone() *CameraShakeDoc {
	if s == nil {
		return nil
	}
	out := *s
	return &out
}

// BuildCamera constructs a tilemap.Camera initialized from c for a viewport of viewWidth by viewHeight points. When c is nil, it returns a default camera with Zoom 1 at the origin.
func (c *CameraDoc) BuildCamera(viewWidth, viewHeight float32) *tilemap.Camera {
	cam := &tilemap.Camera{
		Zoom:   1,
		Width:  viewWidth,
		Height: viewHeight,
	}
	if c == nil {
		return cam
	}
	cam.X = c.X
	cam.Y = c.Y
	cam.Zoom = c.EffectiveZoom()
	cam.Rotation = c.Rotation
	if c.Bounds != nil {
		b := core.Bounds{
			Origin: core.Point{X: core.Points(c.Bounds.X), Y: core.Points(c.Bounds.Y)},
			Size:   core.Size{Width: core.Points(c.Bounds.Width), Height: core.Points(c.Bounds.Height)},
		}
		cam.Bounds = &b
	}
	if c.Shake != nil {
		cam.ShakeSeed = c.Shake.Seed
		cam.ShakeProfile = tilemap.ShakeProfile{
			MaxOffset: c.Shake.MaxOffset,
			MaxRoll:   c.Shake.MaxRoll,
			Frequency: c.Shake.Frequency,
			Decay:     c.Shake.Decay,
		}
	}
	return cam
}

// BuildRig constructs a tilemap.CameraRig bound to cam using c.Follow when set. When cam is nil, it creates one with c.BuildCamera(0, 0).
func (c *CameraDoc) BuildRig(cam *tilemap.Camera) *tilemap.CameraRig {
	if cam == nil {
		cam = c.BuildCamera(0, 0)
	}
	rig := &tilemap.CameraRig{Camera: cam}
	if c == nil || c.Follow == nil {
		return rig
	}
	f := c.Follow
	rig.Offset = core.Point{X: core.Points(f.OffsetX), Y: core.Points(f.OffsetY)}
	if f.DeadZone != nil {
		rig.DeadZone = tilemap.DragMargins(f.DeadZone.Left, f.DeadZone.Right, f.DeadZone.Top, f.DeadZone.Bottom)
	}
	rig.LookAhead = core.Point{X: core.Points(f.LookAheadX), Y: core.Points(f.LookAheadY)}
	rig.MaxLookAhead = f.MaxLookAhead
	rig.PositionSpeed = f.PositionSpeed
	rig.RotationSpeed = f.RotationSpeed
	rig.ZoomSpeed = f.ZoomSpeed
	rig.LimitSpeed = f.LimitSpeed
	rig.FollowRotation = f.FollowRotation
	return rig
}

// BoundsDoc is an axis-aligned rectangle in world coordinates.
type BoundsDoc struct {
	// X and Y are the rectangle's top-left corner.
	X float32 `yaml:"x,omitempty"`
	Y float32 `yaml:"y,omitempty"`
	// Width and Height are the rectangle's size; both must be positive.
	Width  float32 `yaml:"width" schema:"required,exclusiveMinimum=0"`
	Height float32 `yaml:"height" schema:"required,exclusiveMinimum=0"`
}

// LayerDoc is one ordered layer in a scene.
type LayerDoc struct {
	// Name uniquely identifies the layer within the scene.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Space is SpaceWorld or SpaceScreen; empty defaults to SpaceWorld.
	Space Space `yaml:"space,omitempty" schema:"enum=world|screen"`
	// Order sets draw order across layers: lower values draw first, ties keep document order.
	Order int `yaml:"order,omitempty"`
	// Visible controls whether the layer draws; nil defaults to true.
	Visible *bool `yaml:"visible,omitempty"`
	// Tint is an optional hex color ("#rrggbb" or "#rrggbbaa") multiplying every item in this layer; empty leaves the layer untinted.
	Tint string `yaml:"tint,omitempty"`
	// Opacity multiplies the opacity of every item in this layer, in [0, 1]; nil defaults to 1.
	Opacity *float32 `yaml:"opacity,omitempty" schema:"minimum=0,maximum=1"`
	// ParallaxX scales how fast a world-space layer scrolls horizontally relative to the camera; nil defaults to 1. Zero pins the layer horizontally against camera translation, 0.5 scrolls at half speed, and values above 1 scroll faster for foreground layers. Version 3.
	ParallaxX *float32 `yaml:"parallaxX,omitempty"`
	// ParallaxY scales how fast a world-space layer scrolls vertically relative to the camera; nil defaults to 1. Zero pins the layer vertically against camera translation, 0.5 scrolls at half speed, and values above 1 scroll faster for foreground layers. Version 3.
	ParallaxY *float32 `yaml:"parallaxY,omitempty"`
	// AutoscrollX scrolls the layer horizontally in layer points per second during Update; wraps with RepeatWidth when RepeatX is true.
	AutoscrollX float32 `yaml:"autoscrollX,omitempty"`
	// AutoscrollY scrolls the layer vertically in layer points per second during Update; wraps with RepeatHeight when RepeatY is true.
	AutoscrollY float32 `yaml:"autoscrollY,omitempty"`
	// Scale uniformly scales the layer about its origin; nil defaults to 1.
	Scale *float32 `yaml:"scale,omitempty"`
	// Rotation turns the layer clockwise in radians about its origin.
	Rotation float32 `yaml:"rotation,omitempty"`
	// VisibilityLayers lists named visibility layers (from game.yaml) matched against viewport cull masks; empty draws in every viewport.
	VisibilityLayers []string `yaml:"visibilityLayers,omitempty,flow"`
	// LightMask is an optional 32-bit 2D light mask bitmask matched against Light.ItemMask; nil defaults to 1 (bit 0) and 0 marks an unlit layer that keeps its place in the draw order but is never lit. Version 4.
	LightMask *uint32 `yaml:"lightMask,omitempty"`
	// RepeatX tiles a world-space layer horizontally across the camera's visible region using RepeatWidth (or, when RepeatWidth is 0, the layer's tilemap pixel width or the scene's virtualWidth). Version 3.
	RepeatX bool `yaml:"repeatX,omitempty"`
	// RepeatY tiles a world-space layer vertically across the camera's visible region using RepeatHeight (or, when RepeatHeight is 0, the layer's tilemap pixel height or the scene's virtualHeight). Version 3.
	RepeatY bool `yaml:"repeatY,omitempty"`
	// RepeatWidth is the horizontal repeat period in layer points when RepeatX is true; 0 uses the layer's tilemap pixel width or the scene's virtualWidth. Must be non-negative. Version 3.
	RepeatWidth float32 `yaml:"repeatWidth,omitempty" schema:"minimum=0"`
	// RepeatHeight is the vertical repeat period in layer points when RepeatY is true; 0 uses the layer's tilemap pixel height or the scene's virtualHeight. Must be non-negative. Version 3.
	RepeatHeight float32 `yaml:"repeatHeight,omitempty" schema:"minimum=0"`
	// IgnoreCameraZoom keeps the camera zoom factor at 1 instead of inheriting the camera's zoom (on a FollowViewport layer, FollowViewportScale still applies).
	IgnoreCameraZoom bool `yaml:"ignoreCameraZoom,omitempty"`
	// IgnoreCameraRotation keeps a world-space (or FollowViewport) layer unrotated instead of inheriting the camera's rotation.
	IgnoreCameraRotation bool `yaml:"ignoreCameraRotation,omitempty"`
	// LimitBeginX optionally clamps the minimum horizontal parallax scroll coordinate in layer points; nil leaves the lower X bound unbounded.
	LimitBeginX *float32 `yaml:"limitBeginX,omitempty"`
	// LimitBeginY optionally clamps the minimum vertical parallax scroll coordinate in layer points; nil leaves the lower Y bound unbounded.
	LimitBeginY *float32 `yaml:"limitBeginY,omitempty"`
	// LimitEndX optionally clamps the maximum horizontal parallax scroll coordinate in layer points; nil leaves the upper X bound unbounded. Must be >= LimitBeginX when both are set.
	LimitEndX *float32 `yaml:"limitEndX,omitempty"`
	// LimitEndY optionally clamps the maximum vertical parallax scroll coordinate in layer points; nil leaves the upper Y bound unbounded. Must be >= LimitBeginY when both are set.
	LimitEndY *float32 `yaml:"limitEndY,omitempty"`
	// FollowViewport makes a SpaceScreen layer track the scene camera's translation, zoom (unless IgnoreCameraZoom), and rotation (unless IgnoreCameraRotation) scaled by FollowViewportScale.
	FollowViewport bool `yaml:"followViewport,omitempty"`
	// FollowViewportScale scales a FollowViewport SpaceScreen layer's camera zoom and scroll rate; 0 (omitted) defaults to 1. Must be finite and non-negative.
	FollowViewportScale float32 `yaml:"followViewportScale,omitempty" schema:"minimum=0"`
	// Isolate composites the layer's content at full internal opacity into a bounded per-frame offscreen canvas before applying Tint and Opacity once, preventing double-blended overlaps between overlapping objects.
	Isolate bool `yaml:"isolate,omitempty"`
	// CacheAsTexture bakes the layer's content once into a retained offscreen texture across frames until BuiltLayer.InvalidateCache or BuiltScene.InvalidateCaches is called.
	CacheAsTexture bool `yaml:"cacheAsTexture,omitempty"`
	// YSort depth-sorts the layer's drawables (and any Y-sorted tilemap layers on BuiltLayer.Map) by effective Z, then ascending Y-sort baseline (world Y + ySortOrigin), then stable document order, with BuiltScene.HitTest matching the exact reverse order.
	YSort bool `yaml:"ySort,omitempty"`
	// YSortOrigin adds a vertical baseline offset in layer points to objects sorted by this layer's YSort.
	YSortOrigin float32 `yaml:"ySortOrigin,omitempty"`
	// Tilemap optionally attaches a tilemap (by Ref, external Source, or inline grid) drawn beneath Objects.
	Tilemap *TilemapDoc `yaml:"tilemap,omitempty"`
	// Objects are the placed objects in this layer.
	Objects []ObjectDoc `yaml:"objects,omitempty"`
}

// IsVisible reports whether the layer is visible, defaulting to true when Visible is nil.
func (l *LayerDoc) IsVisible() bool {
	return l == nil || l.Visible == nil || *l.Visible
}

// EffectiveLightMask returns the layer's effective 32-bit 2D light mask, defaulting to 1 (bit 0) when LightMask is nil.
func (l *LayerDoc) EffectiveLightMask() uint32 {
	if l == nil || l.LightMask == nil {
		return 1
	}
	return *l.LightMask
}

// EffectiveSpace returns SpaceWorld when Space is empty, and l.Space otherwise.
func (l *LayerDoc) EffectiveSpace() Space {
	if l == nil || l.Space == "" {
		return SpaceWorld
	}
	return l.Space
}

// EffectiveParallaxX returns ParallaxX, defaulting to 1 when nil.
func (l *LayerDoc) EffectiveParallaxX() float32 {
	if l == nil || l.ParallaxX == nil {
		return 1
	}
	return *l.ParallaxX
}

// EffectiveParallaxY returns ParallaxY, defaulting to 1 when nil.
func (l *LayerDoc) EffectiveParallaxY() float32 {
	if l == nil || l.ParallaxY == nil {
		return 1
	}
	return *l.ParallaxY
}

// EffectiveFollowViewportScale returns FollowViewportScale, defaulting to 1 when l is nil or FollowViewportScale is non-positive or non-finite.
func (l *LayerDoc) EffectiveFollowViewportScale() float32 {
	if l == nil || !isFinite(l.FollowViewportScale) || l.FollowViewportScale <= 0 {
		return 1
	}
	return l.FollowViewportScale
}

// EffectiveOpacity returns Opacity, defaulting to 1 when nil.
func (l *LayerDoc) EffectiveOpacity() float32 {
	if l == nil || l.Opacity == nil {
		return 1
	}
	return *l.Opacity
}

// EffectiveScale returns Scale, defaulting to 1 when nil.
func (l *LayerDoc) EffectiveScale() float32 {
	if l == nil || l.Scale == nil {
		return 1
	}
	return *l.Scale
}

// TilemapDoc describes a tilemap in one of three modes: a reference to a named top-level tilemap (Ref), an external Tiled or LDtk map (Source), or an inline grid. An inline grid is either a single grid of atlas frame numbers (Tileset and Data) or, in version 2, a layered grid that places the tiles of a YAML tileset (TilesetFile and TileLayers), holding them in its layers' rows or streaming them from chunk files (Chunks). In version 4 a grid with a TilesetFile may be isometric, staggered or hexagonal (Orientation, StaggerAxis, StaggerIndex and HexSideLength).
type TilemapDoc struct {
	// Ref names an entry in SceneDoc.Tilemaps. Only valid on a layer's Tilemap.
	Ref string `yaml:"ref,omitempty"`
	// Source is the slash-separated path from the project root of an external map: a Tiled map (.tmj or .tmx) or an LDtk project (.ldtk). Build loads it itself when its resolver implements FileResolver, as FSAssets does, or through a TilemapResolver.
	Source string `yaml:"source,omitempty"`
	// Level names the level of an LDtk Source to build; empty builds the project's first level. It requires a .ldtk Source. Build reads a source with a Level through a FileResolver even when the resolver implements TilemapResolver. Version 2.
	Level string `yaml:"level,omitempty"`
	// OffsetX and OffsetY shift the tilemap's top-left corner (cell 0, 0) in its layer's coordinate space in points. Version 3.
	OffsetX float32 `yaml:"offsetX,omitempty"`
	OffsetY float32 `yaml:"offsetY,omitempty"`
	// TileWidth and TileHeight are each tile's size in points for an inline grid.
	TileWidth  int `yaml:"tileWidth,omitempty" schema:"minimum=0"`
	TileHeight int `yaml:"tileHeight,omitempty" schema:"minimum=0"`
	// Width and Height are the inline grid dimensions in tiles.
	Width  int `yaml:"width,omitempty" schema:"minimum=0"`
	Height int `yaml:"height,omitempty" schema:"minimum=0"`
	// Orientation lays an inline grid's cells out as the Tiled map attribute of the same name does: "orthogonal" (the default when empty), "isometric", "staggered" or "hexagonal". Only a grid with a TilesetFile, which Build makes into a tilemap.Tilemap, may be other than orthogonal: a grid of atlas frames (Tileset) draws as an orthogonal sprite batch. A ref or source tilemap takes its orientation from the map it names. Version 4.
	Orientation string `yaml:"orientation,omitempty" schema:"enum=orthogonal|isometric|staggered|hexagonal"`
	// StaggerAxis is, for a staggered or hexagonal grid, the axis along which alternate cells are shifted: "y" (the default when empty) shifts alternate rows, "x" alternate columns. Version 4.
	StaggerAxis string `yaml:"staggerAxis,omitempty" schema:"enum=x|y"`
	// StaggerIndex is, for a staggered or hexagonal grid, which rows or columns are shifted: "odd" (the default when empty) or "even". Version 4.
	StaggerIndex string `yaml:"staggerIndex,omitempty" schema:"enum=odd|even"`
	// HexSideLength is, for a hexagonal grid, the length in points of each hexagon's sides that run along the stagger axis; 0 uses half the tile's height (stagger axis y) or width (x), as tilemap.Tilemap does. Version 4.
	HexSideLength float32 `yaml:"hexSideLength,omitempty" schema:"minimum=0"`
	// Tileset is, for a single grid, the atlas name providing frames keyed by 1-based tile ID ("1", "2", ...).
	Tileset string `yaml:"tileset,omitempty"`
	// TilesetFile is, for a layered grid, the YAML tileset (*.tileset.yaml, tilemap.TilesetDoc) whose tiles the cells place, by its slash-separated path from the project root. Version 2.
	TilesetFile string `yaml:"tilesetFile,omitempty"`
	// Data holds a single grid's Width*Height row-major tile IDs; 0 is an empty cell.
	Data []int `yaml:"data,omitempty,flow"`
	// Chunks makes a layered grid stream its tiles from chunk files instead of holding them in its tile layers' rows, for a map too large to load at once. Such a grid is unbounded: it leaves Width, Height and every tile layer's Rows empty. Version 2.
	Chunks *TilemapChunksDoc `yaml:"chunks,omitempty"`
	// TileLayers are a layered grid's tile layers, drawn in order, each Width by Height cells, at most MaxTileLayers of them. Version 2.
	TileLayers []TileLayerDoc `yaml:"tileLayers,omitempty"`
}

// MaxTileLayers is the most tile layers one layered grid may hold (TilemapDoc.TileLayers).
const MaxTileLayers = 64

// MaxChunkRadius is the largest TilemapChunksDoc.Radius, and the most chunks a streamed tile layer keeps loaded on each side of the chunk under its view's centre.
const MaxChunkRadius = 32

// Chunk file encodings of TilemapChunksDoc.Format.
const (
	// ChunkFormatYAML names YAML chunk files (chunk_<x>_<y>.yaml), the default.
	ChunkFormatYAML = "yaml"
	// ChunkFormatJSON names JSON chunk files (chunk_<x>_<y>.json).
	ChunkFormatJSON = "json"
)

// TilemapChunksDoc names the chunk files a streamed layered grid (TilemapDoc.Chunks) reads its tiles from. Each tile layer reads the folder named after it inside Dir, which holds one tilemap chunk document (tilemap.ChunkDoc, as tilemap.DirChunkStore and tilemap.EncodeChunkYAML write it) per chunk, named chunk_<x>_<y>.yaml (or .json) after its chunk coordinates. A chunk's tiles are GIDs whose tileset starts at GID 1: 0 is empty, and local tile n of TilesetFile is n + 1 with tilemap's flip bits. A chunk with no file is empty. The tileset's flags and collision shapes stream with the tiles; the scene's objects, lights and navigation regions stay in the scene and are not streamed.
type TilemapChunksDoc struct {
	// Dir is the slash-separated path from the project root of the directory holding one folder of chunk files per tile layer, named after the layer.
	Dir string `yaml:"dir" schema:"required,minLength=1"`
	// Size is every chunk's edge length in tiles, a power of two from 2 to 256 that each chunk file's size must equal.
	Size int `yaml:"size" schema:"required,minimum=2,maximum=256"`
	// Format is the chunk files' encoding: "yaml" (the default) or "json".
	Format string `yaml:"format,omitempty" schema:"enum=yaml|json"`
	// Radius is how many chunks beyond those the view covers stay loaded on each side of it, up to MaxChunkRadius, so tiles are in memory before they scroll into view; 0 loads only the chunks the view covers. A chunk unloads once it is more than one chunk beyond that.
	Radius int `yaml:"radius,omitempty" schema:"minimum=0,maximum=32"`
}

// EffectiveFormat returns Format, defaulting to ChunkFormatYAML when empty.
func (c *TilemapChunksDoc) EffectiveFormat() string {
	if c == nil || c.Format == "" {
		return ChunkFormatYAML
	}
	return c.Format
}

// LayerDir returns the slash-separated path from the project root of the folder holding the chunk files of the tile layer named layer.
func (c *TilemapChunksDoc) LayerDir(layer string) string {
	return path.Join(c.Dir, layer)
}

// ChunkFile returns the slash-separated path from the project root of the chunk file at coord of the tile layer named layer.
func (c *TilemapChunksDoc) ChunkFile(layer string, coord tilemap.ChunkCoord) string {
	return path.Join(c.Dir, layer, tilemap.ChunkFileName(coord, c.tilemapFormat()))
}

// tilemapFormat returns the tilemap.ChunkFormat of c's effective format.
func (c *TilemapChunksDoc) tilemapFormat() tilemap.ChunkFormat {
	if c.EffectiveFormat() == ChunkFormatJSON {
		return tilemap.ChunkFormatJSON
	}
	return tilemap.ChunkFormatYAML
}

// TileLayerDoc is one named layer of tiles of a layered grid (TilemapDoc.TileLayers).
type TileLayerDoc struct {
	// Name identifies the layer within its tilemap; tilemap.Tilemap.Layer finds it by this name once built.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Visible controls whether the layer draws; nil defaults to true.
	Visible *bool `yaml:"visible,omitempty"`
	// Opacity is the layer's opacity in [0, 1]; nil defaults to 1.
	Opacity *float32 `yaml:"opacity,omitempty" schema:"minimum=0,maximum=1"`
	// Rows are the layer's Height rows from the top, each Width cells separated by spaces. A cell is "." when empty, or the local ID of a tile of the tileset (0, 1, ...) followed by any of h, v and d to flip it horizontally, vertically or across its diagonal (as Tiled's flip bits do) and an optional a<alt> suffix naming a positive alternative tile ID declared in the tileset: "3", "3h", "3hvd", "12a1", and "12hva1". Encode writes the cells separated by single spaces with flip letters in the order h, v, d followed by any a<alt> suffix.
	Rows []string `yaml:"rows,omitempty"`
}

// IsVisible reports whether the tile layer is visible, defaulting to true when Visible is nil.
func (l *TileLayerDoc) IsVisible() bool { return l == nil || l.Visible == nil || *l.Visible }

// EffectiveOpacity returns Opacity, defaulting to 1 when nil.
func (l *TileLayerDoc) EffectiveOpacity() float32 {
	if l == nil || l.Opacity == nil {
		return 1
	}
	return *l.Opacity
}

// Cell returns the cell at (col, row) of the layer as a tile value: 0 for an empty cell, or the tile's local ID plus 1 with tilemap's flip bits (tilemap.FlipHorizontal, FlipVertical and FlipDiagonal) set, which is the GID the cell has in the tilemap.Tilemap Build makes, whose tileset starts at GID 1.
func (l *TileLayerDoc) Cell(col, row int) (uint32, error) {
	if row < 0 || row >= len(l.Rows) {
		return 0, fmt.Errorf("sceneformat: tile layer %q has no row %d", l.Name, row)
	}
	cells, err := ParseTileRow(l.Rows[row])
	if err != nil {
		return 0, fmt.Errorf("sceneformat: tile layer %q row %d: %w", l.Name, row, err)
	}
	if col < 0 || col >= len(cells) {
		return 0, fmt.Errorf("sceneformat: tile layer %q row %d has no column %d", l.Name, row, col)
	}
	return cells[col], nil
}

// SetCell sets the cell at (col, row) of the layer to the tile value cell, as Cell returns it (with alternative ID 0), and writes that row in the form Encode does, preserving alternative suffixes on all other cells in the row.
func (l *TileLayerDoc) SetCell(col, row int, cell uint32) error {
	return l.SetTileCell(col, row, tilemap.TileCell{GID: cell})
}

// TileCell returns the cell at (col, row) of the layer as a tilemap.TileCell (GID with flip bits plus optional alternative ID).
func (l *TileLayerDoc) TileCell(col, row int) (tilemap.TileCell, error) {
	if row < 0 || row >= len(l.Rows) {
		return tilemap.TileCell{}, fmt.Errorf("sceneformat: tile layer %q has no row %d", l.Name, row)
	}
	cells, err := ParseTileRowCells(l.Rows[row])
	if err != nil {
		return tilemap.TileCell{}, fmt.Errorf("sceneformat: tile layer %q row %d: %w", l.Name, row, err)
	}
	if col < 0 || col >= len(cells) {
		return tilemap.TileCell{}, fmt.Errorf("sceneformat: tile layer %q row %d has no column %d", l.Name, row, col)
	}
	return cells[col], nil
}

// SetTileCell sets the cell at (col, row) of the layer to cell (GID with flip bits and optional positive alternative ID) and writes that row in canonical form.
func (l *TileLayerDoc) SetTileCell(col, row int, cell tilemap.TileCell) error {
	if row < 0 || row >= len(l.Rows) {
		return fmt.Errorf("sceneformat: tile layer %q has no row %d", l.Name, row)
	}
	cells, err := ParseTileRowCells(l.Rows[row])
	if err != nil {
		return fmt.Errorf("sceneformat: tile layer %q row %d: %w", l.Name, row, err)
	}
	if col < 0 || col >= len(cells) {
		return fmt.Errorf("sceneformat: tile layer %q row %d has no column %d", l.Name, row, col)
	}
	if cell.GID&tilemap.TileIDMask == 0 {
		cell = tilemap.TileCell{}
	} else {
		cell.GID &= tilemap.TileIDMask | tilemap.FlipMask
		if cell.Alt < 0 {
			cell.Alt = 0
		}
	}
	cells[col] = cell
	l.Rows[row] = FormatTileRowCells(cells)
	return nil
}

// Cells returns the layer's cells row by row from the top, as Cell returns each.
func (l *TileLayerDoc) Cells() ([]uint32, error) {
	var out []uint32
	for r, row := range l.Rows {
		cells, err := ParseTileRow(row)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: tile layer %q row %d: %w", l.Name, r, err)
		}
		out = append(out, cells...)
	}
	return out, nil
}

// TileCells returns the layer's cells row by row from the top, including any alternative tile IDs.
func (l *TileLayerDoc) TileCells() ([]tilemap.TileCell, error) {
	var out []tilemap.TileCell
	for r, row := range l.Rows {
		cells, err := ParseTileRowCells(row)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: tile layer %q row %d: %w", l.Name, r, err)
		}
		out = append(out, cells...)
	}
	return out, nil
}

// ParseTileRow parses one row of a tile layer (TileLayerDoc.Rows) into its cell GIDs, as TileLayerDoc.Cell returns each. Cells are separated by spaces or tabs, flip letters (h, v, d) may come in any order each at most once, and an optional a<alt> alternative suffix is accepted and validated.
func ParseTileRow(row string) ([]uint32, error) {
	parsed, err := ParseTileRowCells(row)
	if err != nil {
		return nil, err
	}
	cells := make([]uint32, len(parsed))
	for i, c := range parsed {
		cells[i] = c.GID
	}
	return cells, nil
}

// ParseTileRowCells parses one row of a tile layer (TileLayerDoc.Rows) into tilemap.TileCell values carrying both raw GID (with flip flags) and optional positive alternative ID.
// Cells are separated by spaces or tabs. A cell is "." when empty, or a local tile ID followed by any of h, v, d (each at most once) and an optional a<alt> positive integer suffix (in any order).
func ParseTileRowCells(row string) ([]tilemap.TileCell, error) {
	fields := strings.Fields(row)
	cells := make([]tilemap.TileCell, len(fields))
	for i, f := range fields {
		if f == "." {
			continue
		}
		digitEnd := 0
		for digitEnd < len(f) && f[digitEnd] >= '0' && f[digitEnd] <= '9' {
			digitEnd++
		}
		if digitEnd == 0 {
			return nil, fmt.Errorf("cell %d %q is not \".\" or a tile ID followed by h, v, d or a<alt>", i, f)
		}
		id, err := strconv.ParseUint(f[:digitEnd], 10, 32)
		if err != nil || id >= uint64(tilemap.TileIDMask) {
			return nil, fmt.Errorf("cell %d %q has a tile ID above %d", i, f, tilemap.TileIDMask-1)
		}
		cell := tilemap.TileCell{GID: uint32(id) + 1}
		rest := f[digitEnd:]
		hasAlt := false
		for len(rest) > 0 {
			switch rest[0] {
			case 'h':
				if cell.GID&tilemap.FlipHorizontal != 0 {
					return nil, fmt.Errorf("cell %d %q flips h twice", i, f)
				}
				cell.GID |= tilemap.FlipHorizontal
				rest = rest[1:]
			case 'v':
				if cell.GID&tilemap.FlipVertical != 0 {
					return nil, fmt.Errorf("cell %d %q flips v twice", i, f)
				}
				cell.GID |= tilemap.FlipVertical
				rest = rest[1:]
			case 'd':
				if cell.GID&tilemap.FlipDiagonal != 0 {
					return nil, fmt.Errorf("cell %d %q flips d twice", i, f)
				}
				cell.GID |= tilemap.FlipDiagonal
				rest = rest[1:]
			case 'a':
				if hasAlt {
					return nil, fmt.Errorf("cell %d %q specifies alternative twice", i, f)
				}
				hasAlt = true
				rest = rest[1:]
				altEnd := 0
				for altEnd < len(rest) && rest[altEnd] >= '0' && rest[altEnd] <= '9' {
					altEnd++
				}
				if altEnd == 0 {
					return nil, fmt.Errorf("cell %d %q has an empty alternative suffix", i, f)
				}
				alt, err := strconv.ParseUint(rest[:altEnd], 10, 31)
				if err != nil || alt == 0 {
					return nil, fmt.Errorf("cell %d %q has invalid alternative ID %q (must be positive)", i, f, rest[:altEnd])
				}
				cell.Alt = int(alt)
				rest = rest[altEnd:]
			default:
				return nil, fmt.Errorf("cell %d %q is not \".\" or a tile ID followed by h, v, d or a<alt>", i, f)
			}
		}
		cells[i] = cell
	}
	return cells, nil
}

// FormatTileRow writes cells, tile values as TileLayerDoc.Cell returns them, as one row of a tile layer in the form Encode writes: single spaces between cells, "." for an empty one and flip letters in the order h, v, d.
func FormatTileRow(cells []uint32) string {
	var b strings.Builder
	for i, cell := range cells {
		if i > 0 {
			b.WriteByte(' ')
		}
		id := cell & tilemap.TileIDMask
		if id == 0 {
			b.WriteByte('.')
			continue
		}
		b.WriteString(strconv.FormatUint(uint64(id-1), 10))
		if cell&tilemap.FlipHorizontal != 0 {
			b.WriteByte('h')
		}
		if cell&tilemap.FlipVertical != 0 {
			b.WriteByte('v')
		}
		if cell&tilemap.FlipDiagonal != 0 {
			b.WriteByte('d')
		}
	}
	return b.String()
}

// FormatTileRowCells writes cells as one canonical row of a tile layer: single spaces between cells, "." for empty, flip letters in the order h, v, d, and an optional a<alt> suffix when Alt > 0.
func FormatTileRowCells(cells []tilemap.TileCell) string {
	var b strings.Builder
	for i, cell := range cells {
		if i > 0 {
			b.WriteByte(' ')
		}
		id := cell.GID & tilemap.TileIDMask
		if id == 0 {
			b.WriteByte('.')
			continue
		}
		b.WriteString(strconv.FormatUint(uint64(id-1), 10))
		if cell.GID&tilemap.FlipHorizontal != 0 {
			b.WriteByte('h')
		}
		if cell.GID&tilemap.FlipVertical != 0 {
			b.WriteByte('v')
		}
		if cell.GID&tilemap.FlipDiagonal != 0 {
			b.WriteByte('d')
		}
		if cell.Alt > 0 {
			b.WriteByte('a')
			b.WriteString(strconv.Itoa(cell.Alt))
		}
	}
	return b.String()
}

// IsRef reports whether t references a top-level tilemap by name.
func (t *TilemapDoc) IsRef() bool { return t != nil && t.Ref != "" }

// IsExternal reports whether t references an external tilemap source file.
func (t *TilemapDoc) IsExternal() bool { return t != nil && t.Source != "" }

// IsInline reports whether t carries an inline tile grid, single, layered or streamed.
func (t *TilemapDoc) IsInline() bool {
	return t != nil && (t.TileWidth != 0 || t.TileHeight != 0 || t.Width != 0 || t.Height != 0 || t.Tileset != "" || len(t.Data) > 0 || t.HasTilesetFile() || t.IsLayered())
}

// IsStreamed reports whether t is a layered grid that streams its tiles from chunk files (Chunks).
func (t *TilemapDoc) IsStreamed() bool {
	return t != nil && t.Chunks != nil
}

// HasTilesetFile reports whether t names a YAML tileset file (TilesetFile), either in a layered grid (TileLayers) or in place of a sprite atlas on a single inline grid (Data).
func (t *TilemapDoc) HasTilesetFile() bool {
	return t != nil && t.TilesetFile != ""
}

// IsLayered reports whether t is a layered grid, one that holds tile layers (TileLayers), streams them (Chunks) or names a YAML tileset (TilesetFile) without flat Data.
func (t *TilemapDoc) IsLayered() bool {
	return t != nil && (len(t.TileLayers) > 0 || t.Chunks != nil || (t.TilesetFile != "" && len(t.Data) == 0))
}

// TileLayer returns the tile layer of a layered grid named name, or nil.
func (t *TilemapDoc) TileLayer(name string) *TileLayerDoc {
	if t == nil {
		return nil
	}
	for i := range t.TileLayers {
		if t.TileLayers[i].Name == name {
			return &t.TileLayers[i]
		}
	}
	return nil
}

// CSGDoc describes one constructive-solid-geometry node or primitive (ObjectDoc.CSG). A combiner sets no Shape and combines its CSG children in order, starting from the first and applying each later child with that child's Op; a primitive sets Shape and has no children. A primitive whose parent is not a combiner is valid and is evaluated on its own as a root CSG object, with its Op ignored. Package scenemodel evaluates CSG subtrees with pkg/world3d/csg into meshes and optional physics3d.TriMeshCollider colliders.
type CSGDoc struct {
	// Op is how this node combines with the CSG siblings before it in its parent combiner: "union", "intersection" or "subtract", default "union", on a combiner and a primitive alike. It has no effect on a CSG node that is not inside a combiner, nor on the first CSG child of a combiner, which starts the result; game check reports a value other than "union" in either place.
	Op string `yaml:"op,omitempty" schema:"enum=union|intersection|subtract"`
	// Shape is the primitive's shape: "box", "sphere", "cylinder", "cone", "capsule", "plane", "torus", "polygon", "tube", "mesh" or "text"; empty makes the node a combiner.
	Shape string `yaml:"shape,omitempty" schema:"enum=box|sphere|cylinder|cone|capsule|plane|torus|polygon|tube|mesh|text"`
	// Bevel is the radius a box's 12 edges and 8 corners are rounded with; 0 keeps the sharp box. It must be finite, non-negative and less than half of every size component, and is valid only on shape box.
	Bevel float32 `yaml:"bevel,omitempty" schema:"minimum=0"`
	// BevelSegments is the number of segments across each rounded edge of a box with a positive bevel; 0 uses 4, values above 8 are clamped to 8, and 1 gives a flat 45-degree chamfer. Valid only on shape box.
	BevelSegments int `yaml:"bevelSegments,omitempty" schema:"minimum=0"`
	// Size is a box's or plane's width, height and depth; each must be positive for those shapes and finite and non-negative otherwise.
	Size [3]float32 `yaml:"size,omitempty"`
	// Radius is a sphere's, cylinder's, cone's, capsule's or torus's (major) radius, the bottom radius of a cylinder or cone, and a tube's cross-section radius; must be positive for those shapes, except that a cylinder or cone with a positive TopRadius may leave it 0.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// TubeRadius is a torus's minor (tube) radius; must be positive and smaller than Radius for a torus.
	TubeRadius float32 `yaml:"tubeRadius,omitempty" schema:"minimum=0"`
	// TopRadius is the radius at the top (+Y) of a cylinder or cone, whose bottom radius is Radius, for tapered cylinders and frustums; 0 or omitted keeps each shape's own top, Radius for a cylinder and a point for a cone. Radius and TopRadius must not both be 0.
	TopRadius float32 `yaml:"topRadius,omitempty" schema:"minimum=0"`
	// Height is a cylinder's, cone's or capsule's height; must be positive for those shapes.
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Segments is the optional radial tessellation count for round shapes, including the sides around a tube, and for a "text" shape the number of straight steps each curve of a glyph outline is flattened into (1 to 16, larger values are clamped); 0 uses the shape default, 4 for text.
	Segments int `yaml:"segments,omitempty" schema:"minimum=0"`
	// Rings is the optional ring count for sphere, capsule or torus shapes; 0 uses the shape default.
	Rings int `yaml:"rings,omitempty" schema:"minimum=0"`
	// Points are the 2D XY cross-section vertices for a "polygon" shape: at least three finite points forming a simple outline with non-zero area whose edges do not cross or touch; in "spin" mode every point has X >= 0 and at least one has X > 0.
	Points [][2]float32 `yaml:"points,omitempty"`
	// Holes are optional inner 2D XY outlines cut out of a "polygon" shape in the same plane as Points. Each hole must be a simple outline of at least three finite points with non-zero area lying strictly inside Points without touching or crossing Points or another hole, no hole may lie inside another, and total points across Points and Holes must stay within 2048. Valid only with shape "polygon".
	Holes [][][2]float32 `yaml:"holes,omitempty"`
	// Mode selects how a "polygon" shape is extruded: "depth" (default), "spin" or "path".
	Mode string `yaml:"mode,omitempty" schema:"enum=depth|spin|path"`
	// Depth is the Z extrusion distance for a "polygon" shape in "depth" mode and for a "text" shape.
	Depth float32 `yaml:"depth,omitempty" schema:"minimum=0"`
	// SpinDegrees is the revolution angle in degrees for a "polygon" shape in "spin" mode, in (0, 360]; 0 defaults to 360.
	SpinDegrees float32 `yaml:"spinDegrees,omitempty" schema:"minimum=0,maximum=360"`
	// SpinSides is the angular step count for a "polygon" shape in "spin" mode; 0 uses the default.
	SpinSides int `yaml:"spinSides,omitempty" schema:"minimum=0"`
	// Path names a Path3D object ID in the scene for a "polygon" shape in "path" mode or a "tube" shape, which requires it.
	Path string `yaml:"path,omitempty"`
	// Interval is the arc-length step between cross-sections for a "polygon" shape in "path" mode or a "tube" shape; 0 picks a default.
	Interval float32 `yaml:"interval,omitempty" schema:"minimum=0"`
	// Rotation controls cross-section orientation along Path for a "polygon" shape in "path" mode or a "tube" shape: "polygon", "path" (default) or "pathFollow".
	Rotation string `yaml:"rotation,omitempty" schema:"enum=polygon|path|pathFollow"`
	// Joined closes a "polygon" path sweep or a "tube" seamlessly back to its first cross-section without end caps.
	Joined bool `yaml:"joined,omitempty"`
	// Mesh is the slash-separated project-relative path to a .gltf or .glb model for a "mesh" shape.
	Mesh string `yaml:"mesh,omitempty"`
	// Shell hollows a "box", "sphere", "cylinder", "cone" or "capsule" primitive to a wall of Shell.Thickness, as if the same shape with every face moved inward by the thickness along its normal were subtracted from it; omitted keeps the primitive solid.
	Shell *CSGShellDoc `yaml:"shell,omitempty"`
	// Text is the string a "text" shape draws as extruded glyphs; "\n" starts a new line. It must not be empty, and every other rune must be in the font.
	Text string `yaml:"text,omitempty"`
	// Font is the slash-separated project-relative path to the .ttf or .otf font of a "text" shape; empty uses Go Regular, which ships with the engine.
	Font string `yaml:"font,omitempty"`
	// FontSize is a "text" shape's em height in world units; must be positive for that shape.
	FontSize float32 `yaml:"fontSize,omitempty" schema:"minimum=0"`
	// Align places each line of a "text" shape relative to the object's origin: "left" (default, lines start at the origin), "center" or "right" (lines end at it). The origin is on the first line's baseline.
	Align string `yaml:"align,omitempty" schema:"enum=left|center|right"`
	// LineSpacing is the distance between the baselines of a "text" shape's lines in world units; 0 uses the font's line height at FontSize.
	LineSpacing float32 `yaml:"lineSpacing,omitempty" schema:"minimum=0"`
	// Collision asks the scene builder to generate a physics3d.TriMeshCollider for the combined geometry.
	Collision bool `yaml:"collision,omitempty"`
	// CollisionLayer is the optional physics layer bitmask for the generated collider; 0 uses the default layer.
	CollisionLayer uint32 `yaml:"collisionLayer,omitempty"`
	// CollisionMask is the optional physics collision mask for the generated collider; 0 uses the default mask.
	CollisionMask uint32 `yaml:"collisionMask,omitempty"`
	// Shading controls the normals of the evaluated CSG mesh on a root CSG object (a standalone primitive or the top combiner): "auto" (default, keeps each shape's built-in normals), "flat" (face normal per triangle with unshared vertices) or "smooth" (area-weighted vertex normals split at creases sharper than SmoothAngle). Only allowed on root CSG objects.
	Shading string `yaml:"shading,omitempty" schema:"enum=auto|flat|smooth"`
	// SmoothAngle is the crease angle threshold in degrees in (0, 180] used when Shading is "smooth"; nil defaults to DefaultCSGSmoothAngle (30). Only allowed on root CSG objects.
	SmoothAngle *float32 `yaml:"smoothAngle,omitempty" schema:"exclusiveMinimum=0,maximum=180"`
}

// DefaultCSGSmoothAngle is the crease threshold in degrees used by CSG smooth shading when SmoothAngle is nil.
const DefaultCSGSmoothAngle float32 = 30

// EffectiveShading returns c.Shading, defaulting to "auto" when c is nil or Shading is empty.
func (c *CSGDoc) EffectiveShading() string {
	if c == nil || c.Shading == "" {
		return "auto"
	}
	return c.Shading
}

// EffectiveSmoothAngle returns the crease angle threshold in degrees, defaulting to DefaultCSGSmoothAngle (30) when c is nil or SmoothAngle is nil.
func (c *CSGDoc) EffectiveSmoothAngle() float32 {
	if c == nil || c.SmoothAngle == nil {
		return DefaultCSGSmoothAngle
	}
	return *c.SmoothAngle
}

// CSGShellDoc hollows a convex CSG primitive (CSGDoc.Shell). Package scenemodel builds it with pkg/world3d/csg's Solid.ConvexShell, so the wall is Thickness thick measured along each face normal, including the sloped side of a cone, and the inner faces take the primitive's material.
type CSGShellDoc struct {
	// Thickness is the wall thickness in the primitive's local units; must be finite and positive and leave a non-empty inner solid: less than half of each box size, a sphere's or capsule's radius, and a cylinder's radius and half its height (its height with one cap open). A thickness too large for a cone or tapered cylinder is reported when the scene is built.
	Thickness float32 `yaml:"thickness" schema:"exclusiveMinimum=0"`
	// Open lists the caps to remove: "top" (+Y) and/or "bottom" (-Y), each at most once. Valid on a box, cylinder or cone whose radius at that end is positive (a cone's top needs a positive topRadius); not on a sphere or capsule.
	Open []string `yaml:"open,omitempty" schema:"maxItems=2"`
}

// maxConeAngleRad is the shortest decimal representation of float32(2*math.Pi), so float32(2*math.Pi)
// round-trips cleanly through YAML, JSON Schema, and float64 component bounds without rejection.
const maxConeAngleRad = 6.2831855

// SoundConeDoc describes a directional sound emission cone on a scene sound emitter.
type SoundConeDoc struct {
	// Inner is the full inner cone angle in radians in [0, 2*Pi] within which the emitter plays at full cone gain.
	Inner float32 `yaml:"inner,omitempty" schema:"minimum=0,maximum=6.2831855"`
	// Outer is the full outer cone angle in radians in [0, 2*Pi] beyond which the emitter plays at OuterGain; 0 disables the cone.
	Outer float32 `yaml:"outer,omitempty" schema:"minimum=0,maximum=6.2831855"`
	// OuterGain is the cone gain multiplier in [0, 1] outside Outer.
	OuterGain float32 `yaml:"outerGain,omitempty" schema:"minimum=0,maximum=1"`
}

// SoundEmitterDoc places a looping or one-shot sound resource in a scene.
type SoundEmitterDoc struct {
	// Sound is the sound resource the emitter plays, a slash-separated path relative to the project root.
	Sound string `yaml:"sound"`
	// Autoplay starts the emitter when the scene loads.
	Autoplay bool `yaml:"autoplay,omitempty"`
	// Loop repeats the sound until the emitter stops.
	Loop bool `yaml:"loop,omitempty"`
	// Near is the distance in world units up to which the emitter plays at full volume; 0 uses the sound resource or listener default.
	Near float32 `yaml:"near,omitempty" schema:"minimum=0"`
	// Far is the listener distance in world units at which attenuation reaches its far limit (and beyond which the emitter is culled when FarMode is "cull" or empty); 0 sets no limit.
	Far float32 `yaml:"far,omitempty" schema:"minimum=0"`
	// FarMode controls behavior at and beyond Far: "cull" (default when empty) stops playback and releases the voice, while "clamp" keeps playing at the attenuation reached at Far.
	FarMode string `yaml:"farMode,omitempty" schema:"enum=cull|clamp"`
	// Rolloff optionally overrides the distance attenuation curve ("linear", "inverse", or "exponential"); empty uses the sound resource or listener default.
	Rolloff string `yaml:"rolloff,omitempty" schema:"enum=linear|inverse|exponential"`
	// RolloffFactor overrides the listener's rolloff steepness factor when positive (0 uses listener default).
	RolloffFactor float32 `yaml:"rolloffFactor,omitempty" schema:"minimum=0"`
	// PanWidth overrides the 2D listener's pan width in world units when positive (0 uses listener default).
	PanWidth float32 `yaml:"panWidth,omitempty" schema:"minimum=0"`
	// PanningStrength scales 2D stereo panning in [0, 1]; omitted inherits the listener's setting, while explicit 0 plays centered.
	PanningStrength *float32 `yaml:"panningStrength,omitempty" schema:"minimum=0,maximum=1"`
	// Cone optionally overrides the directional emission cone (overrides any cone declared on the .sound.yaml resource).
	Cone *SoundConeDoc `yaml:"cone,omitempty"`
	// FarCutoffHz is the low-pass cutoff in hertz the emitter reaches at Far; 0 applies no distance filter.
	FarCutoffHz float32 `yaml:"farCutoffHz,omitempty" schema:"minimum=0"`
	// Doppler shifts the pitch with the emitter's velocity relative to the listener.
	Doppler bool `yaml:"doppler,omitempty"`
	// Bus optionally overrides the mixer bus the emitter plays on.
	Bus string `yaml:"bus,omitempty"`
	// Volume scales the emitter's playback volume in [0, 1]; 0 uses 1.
	Volume float32 `yaml:"volume,omitempty" schema:"minimum=0,maximum=1"`
	// DisableOcclusion opts this emitter out of acoustic occlusion and portal routing when true.
	DisableOcclusion bool `yaml:"disableOcclusion,omitempty"`
	// SourceRadius overrides the 3D emitter radius in world units for multi-ray soft-edge occlusion sampling (0 uses resource or engine default).
	SourceRadius float32 `yaml:"sourceRadius,omitempty" schema:"minimum=0"`
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *SoundEmitterDoc) Clone() *SoundEmitterDoc {
	if s == nil {
		return nil
	}
	cp := *s
	cp.PanningStrength = clonePtr(s.PanningStrength)
	cp.Cone = clonePtr(s.Cone)
	return &cp
}

// SoundZoneDoc changes the active bus while the listener is inside an object region.
type SoundZoneDoc struct {
	// Bus is the audio bus sounds play through while the listener is inside the zone. Outside every zone it is silent unless it is the scene's soundZoneDefaultBus.
	Bus string `yaml:"bus"`
	// Fade is the crossfade time in seconds when the listener enters or leaves the zone; 0 switches at once.
	Fade float32 `yaml:"fade,omitempty" schema:"minimum=0"`
	// ReverbSend is the reverb send amount from 0 to 1 while the listener is inside the zone. Sends are mixed only in software: on a sound.SoftwareMixer, or on a sound.Mixer after EnableSoftwareOutput; a Mixer playing through the platform's native audio ignores them.
	ReverbSend float32 `yaml:"reverbSend,omitempty" schema:"minimum=0,maximum=1"`
	// SendBus optionally names the auxiliary send bus driven by ReverbSend; empty defaults to "reverb". Like ReverbSend, it takes effect only on a software mixer.
	SendBus string `yaml:"sendBus,omitempty"`
	// Priority resolves overlapping sound zones; higher values win.
	Priority int `yaml:"priority,omitempty"`
	// Size is the optional local box extent [width, height, depth] centered on the object; zero uses the object's scale.
	Size [3]float32 `yaml:"size,omitempty"`
	// Radius, when positive, shapes the zone as a circle (2D) or sphere (3D) centered on the object instead of a box.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Absorption is the average wall absorption coefficient in [0, 1] used for shoebox early reflections; 0 uses default 0.25.
	Absorption float32 `yaml:"absorption,omitempty" schema:"minimum=0,maximum=1"`
	// EarlyReflections is the wet early-reflection mix level in [0, 1] while the listener is inside the zone; 0 disables zone early reflections.
	EarlyReflections float32 `yaml:"earlyReflections,omitempty" schema:"minimum=0,maximum=1"`
}

// SoundPortalDoc places a rectangular 3D acoustic aperture (doorway or window) connecting two sound zones.
type SoundPortalDoc struct {
	// ZoneA is the name (object ID) of the first connected sound zone; empty represents open space outside all zones.
	ZoneA string `yaml:"zoneA,omitempty"`
	// ZoneB is the name (object ID) of the second connected sound zone; empty represents open space outside all zones.
	ZoneB string `yaml:"zoneB,omitempty"`
	// Size is the optional local aperture [width, height] in world units; zero uses the object's scale or defaults to 2 x 2.5.
	Size [2]float32 `yaml:"size,omitempty"`
	// Openness is the initial aperture openness in [0, 1] (0 closed, 1 fully open); omitted defaults to 1.
	Openness *float32 `yaml:"openness,omitempty" schema:"minimum=0,maximum=1"`
}

// EffectiveOpenness returns p's openness in [0, 1], defaulting to 1 when p is nil or Openness is omitted.
func (p *SoundPortalDoc) EffectiveOpenness() float32 {
	if p == nil || p.Openness == nil {
		return 1
	}
	return *p.Openness
}

// Clone returns a deep copy of p, or nil when p is nil.
func (p *SoundPortalDoc) Clone() *SoundPortalDoc {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Openness = clonePtr(p.Openness)
	return &cp
}

// AcousticMaterialDoc defines how a 3D collider object transmits, absorbs, and low-pass filters sound.
type AcousticMaterialDoc struct {
	// Preset optionally selects a built-in acoustic material ("concrete", "brick", "wood", "glass", "metal", "drywall", "fabric", "foliage") as defaults for unset numeric fields.
	Preset string `yaml:"preset,omitempty" schema:"enum=concrete|brick|wood|glass|metal|drywall|fabric|foliage"`
	// Transmission overrides the direct energy transmission fraction in [0, 1] when set.
	Transmission *float32 `yaml:"transmission,omitempty" schema:"minimum=0,maximum=1"`
	// Absorption overrides the surface reflection absorption fraction in [0, 1] when set.
	Absorption *float32 `yaml:"absorption,omitempty" schema:"minimum=0,maximum=1"`
	// LowPassHz overrides the transmitted low-pass cutoff frequency in hertz (>= 0) when set.
	LowPassHz *float32 `yaml:"lowPassHz,omitempty" schema:"minimum=0"`
}

// Clone returns a deep copy of m, or nil when m is nil.
func (m *AcousticMaterialDoc) Clone() *AcousticMaterialDoc {
	if m == nil {
		return nil
	}
	cp := *m
	cp.Transmission = clonePtr(m.Transmission)
	cp.Absorption = clonePtr(m.Absorption)
	cp.LowPassHz = clonePtr(m.LowPassHz)
	return &cp
}

// LightmapDoc marks static geometry for baked lightmap sampling.
type LightmapDoc struct {
	// Static includes the object's geometry in baked lightmaps.
	Static bool `yaml:"static,omitempty"`
	// TexelScale multiplies the scene's lightmap texel density for this object; 0 uses 1.
	TexelScale float32 `yaml:"texelScale,omitempty" schema:"minimum=0"`
}

// EffectiveTexelScale returns l.TexelScale, defaulting to 1 when l is nil or TexelScale is 0.
func (l *LightmapDoc) EffectiveTexelScale() float32 {
	if l == nil || l.TexelScale == 0 {
		return 1
	}
	return l.TexelScale
}

// DecalDoc places a projected texture on nearby geometry (ObjectDoc.Decal). The box is centered on the object and projects along its local -Z; scenemodel.Build resolves the textures into a scenemodel.Decal that scenemodel.Renderer draws.
type DecalDoc struct {
	// Texture is the slash-separated path from the project root to the projected color texture. Required.
	Texture string `yaml:"texture" schema:"required,minLength=1"`
	// Normal is the slash-separated path from the project root to an optional tangent-space normal map in glTF's convention (+X right, +Y up in the image), projected like the texture. In lit shading it bends the receiver's normal, weighted by the decal's alpha.
	Normal string `yaml:"normal,omitempty"`
	// Unlit draws the decal at its texture's color over the lit receiver, ignoring lights and shadows, as for emissive marks or for low-end targets; false makes the texture the receiver's base color before lighting.
	Unlit bool `yaml:"unlit,omitempty"`
	// Size is the projection box's width, height and depth in local units; each must be finite and non-negative, and 0 means 1.
	Size [3]float32 `yaml:"size,omitempty"`
	// Near and Far bound the projection along its depth, measured from the box's front (+Z) face; both must be finite and non-negative, and Near less than the depth Far leaves.
	Near float32 `yaml:"near,omitempty" schema:"minimum=0"`
	// Far is the far end of the projection; 0 uses the full box depth.
	Far float32 `yaml:"far,omitempty" schema:"minimum=0"`
	// Layers is the bit mask of render layers whose geometry receives the decal; 0 means every layer.
	Layers int `yaml:"layers,omitempty" schema:"minimum=0"`
	// AngleFade is the [start, end] angle in degrees, with 0 <= start <= end, 0 < end <= 90, between a receiving surface's normal and the direction back up the projection: the decal is full within start, fades out between them, and leaves surfaces at or past end, such as the second face of a corner, bare. Omitted, it fades from 60 to 85 degrees.
	AngleFade *[2]float32 `yaml:"angleFade,omitempty,flow"`
	// Opacity, from 0 to 1, scales the decal's contribution; omitted means 1.
	Opacity *float32 `yaml:"opacity,omitempty" schema:"minimum=0,maximum=1"`
	// Tint is an optional CSS color string parsed with core.ParseColor (such as "#ff4040" or "rgba(255, 64, 64, 0.5)") multiplied into the texture's color, its alpha into the opacity; empty leaves the texture's color.
	Tint string `yaml:"tint,omitempty"`
	// Region is the [u, v, width, height] part of the texture and normal map the box maps onto, in texture coordinates from 0 to 1 with a top-left origin, so each decal of an atlas or sheet projects its own cell; width and height are positive and the region lies inside the texture. Omitted, the box maps the whole texture.
	Region *[4]float32 `yaml:"region,omitempty,flow"`
}

// FurDoc scatters static fur or hair strands over the surface of the object's mesh or model (ObjectDoc.Fur), seeded so the same file always gives the same strands, which package scenemodel builds once and draws as camera-facing ribbons. Version 2.
type FurDoc struct {
	// Count is how many strands to scatter, from 1 to MaxFurCount. Required.
	Count int `yaml:"count" schema:"required,minimum=1,maximum=200000"`
	// Seed seeds the scatter; the same seed gives the same strands. Defaults to 0.
	Seed uint64 `yaml:"seed,omitempty"`
	// Length is a strand's length in meters, greater than 0. Required.
	Length float32 `yaml:"length" schema:"required,exclusiveMinimum=0"`
	// LengthVariation, from 0 to 1, is the largest fraction by which a strand is randomly shortened.
	LengthVariation float32 `yaml:"lengthVariation,omitempty" schema:"minimum=0,maximum=1"`
	// RootWidth is a strand's width at its root in meters, 0 or more.
	RootWidth float32 `yaml:"rootWidth,omitempty" schema:"minimum=0"`
	// TipWidth is a strand's width at its tip in meters, 0 or more. Defaults to 0, a pointed tip.
	TipWidth float32 `yaml:"tipWidth,omitempty" schema:"minimum=0"`
	// RootColor is the sRGB color at a strand's root, "#rrggbb" or "#rrggbbaa"; the color is interpolated linearly to TipColor along the strand.
	RootColor string `yaml:"rootColor,omitempty"`
	// TipColor is the sRGB color at a strand's tip, "#rrggbb" or "#rrggbbaa".
	TipColor string `yaml:"tipColor,omitempty"`
	// Segments is how many segments make up a strand, from 1 to MaxFurSegments. Omitted, it defaults to 4.
	Segments int `yaml:"segments,omitempty" schema:"minimum=1,maximum=16"`
	// Droop, from 0 to 1, bends each strand toward the object's local -Y as a parabola along its length, so it turns with the object; Gravity bends toward the scene's -Y instead.
	Droop float32 `yaml:"droop,omitempty" schema:"minimum=0,maximum=1"`
	// NormalJitter, from 0 to 1, tilts each strand randomly away from the surface normal, or from the combed direction when Comb is set.
	NormalJitter float32 `yaml:"normalJitter,omitempty" schema:"minimum=0,maximum=1"`
	// Comb leans every strand toward a direction: the part of Comb tangent to the surface at the root is added to the unit surface normal, so [1, 0, 0] tilts a strand on top of a sphere 45 degrees toward +X and a longer vector lays it flatter. CombSpace says which space Comb is in. Omitted, strands grow along the normal.
	Comb FurComb `yaml:"comb,omitempty,flow"`
	// CombSpace is the space of Comb: "object" (the default) for the object's local axes, or "tangent" for the surface's UV frame, where x runs along the mesh's UV tangent (the way U grows), y along its bitangent (the way V grows) and z along the normal, so comb [1, 0, 0] follows the U direction of the UV layout across the whole mesh. "tangent" needs a mesh with UVs.
	CombSpace string `yaml:"combSpace,omitempty" schema:"enum=object|tangent"`
	// Gravity, from 0 to 1, bends each strand toward the scene's -Y as a parabola along its length, like Droop, with the direction taken from the object's transform when the scene is built, so fur on a rotated object still hangs down.
	Gravity float32 `yaml:"gravity,omitempty" schema:"minimum=0,maximum=1"`
	// DensityMap optionally thins the fur: each scattered strand is kept with the probability its sampled value gives, so a black area grows no strands and Count is the number of strands an all-white map keeps.
	DensityMap FurMaskDoc `yaml:"densityMap,omitempty"`
	// LengthMap optionally scales each strand's length by its sampled value; a strand whose value is 0 is not grown.
	LengthMap FurMaskDoc `yaml:"lengthMap,omitempty"`
	// Clump optionally gathers strands into tufts.
	Clump FurClumpDoc `yaml:"clump,omitempty"`
	// VisibilityRange optionally gives the strands a camera-distance range of their own, replacing the object's visibilityRange for the strands only, so they can stop drawing at a distance while the mesh keeps drawing. Omitted, the strands use the object's range; {fade: disabled} alone keeps them drawn at every distance. Version 4.
	VisibilityRange VisibilityRangeDoc `yaml:"visibilityRange,omitempty"`
}

// FurComb is the direction of FurDoc.Comb, x, y and z.
type FurComb [3]float32

// IsZero reports whether c is [0, 0, 0], which leaves the fur uncombed, so a fur without a comb writes no comb key. yaml.v3's omitempty never omits an array by itself.
func (c FurComb) IsZero() bool { return c == FurComb{} }

// FurCombSpaceObject and FurCombSpaceTangent are the values of FurDoc.CombSpace; empty means FurCombSpaceObject.
const (
	FurCombSpaceObject  = "object"
	FurCombSpaceTangent = "tangent"
)

// FurMaskDoc names the value a FurDoc mask samples at each strand root: a channel of an image read at the root's UV, or a channel of the mesh's vertex colors interpolated at the root. The zero value is no mask.
type FurMaskDoc struct {
	// Image is the PNG or JPEG mask, a slash-separated path from the project root, sampled bilinearly at each root's first UV set, repeating outside [0, 1]. Leave it empty to read a vertex channel. The value is the channel as stored, from 0 to 1, with no color space conversion.
	Image string `yaml:"image,omitempty"`
	// Channel picks the value: "r", "g", "b" or "a" of Image ("r" when omitted), or "vertex.r", "vertex.g", "vertex.b" or "vertex.a" of the mesh's linear vertex colors (glTF COLOR_0) without Image.
	Channel string `yaml:"channel,omitempty" schema:"enum=r|g|b|a|vertex.r|vertex.g|vertex.b|vertex.a"`
}

// IsSet reports whether m names a mask.
func (m FurMaskDoc) IsSet() bool { return m != FurMaskDoc{} }

// FurClumpDoc gathers fur strands into tufts: the first Count strands grown are the tufts' guides, every other strand joins the guide whose root is nearest, and each of its points is pulled toward the guide's matching point by Strength times its fraction of the way from root to tip. The zero value is no clumping.
type FurClumpDoc struct {
	// Count is how many tufts, from 1 to MaxFurCount. Required when Clump is set.
	Count int `yaml:"count,omitempty" schema:"required,minimum=1,maximum=200000"`
	// Strength, greater than 0 and at most 1, is how far a strand's tip is pulled to its guide's tip; 1 joins them. Required when Clump is set.
	Strength float32 `yaml:"strength,omitempty" schema:"required,exclusiveMinimum=0,maximum=1"`
}

// MaxFurCount is the largest FurDoc.Count Validate accepts.
const MaxFurCount = 200000

// DefaultFurSegments is the polyline segment count a FurDoc uses when Segments is 0.
const DefaultFurSegments = 4

// MaxFurSegments is the largest FurDoc.Segments Validate accepts.
const MaxFurSegments = 16

// DefaultFurRootWidth is the root width in meters a FurDoc uses when RootWidth is 0.
const DefaultFurRootWidth float32 = 0.004

// DefaultFurRootColor is the default sRGB hex color at each strand's root when RootColor is empty.
const DefaultFurRootColor = "#ffffff"

// EffectiveSegments returns f.Segments, defaulting to DefaultFurSegments when 0 or f is nil.
func (f *FurDoc) EffectiveSegments() int {
	if f == nil || f.Segments == 0 {
		return DefaultFurSegments
	}
	return f.Segments
}

// EffectiveRootWidth returns f.RootWidth, defaulting to DefaultFurRootWidth when 0 or f is nil.
func (f *FurDoc) EffectiveRootWidth() float32 {
	if f == nil || f.RootWidth == 0 {
		return DefaultFurRootWidth
	}
	return f.RootWidth
}

// EffectiveRootColor returns f.RootColor, defaulting to DefaultFurRootColor when empty or f is nil.
func (f *FurDoc) EffectiveRootColor() string {
	if f == nil || f.RootColor == "" {
		return DefaultFurRootColor
	}
	return f.RootColor
}

// EffectiveTipColor returns f.TipColor, defaulting to EffectiveRootColor when empty or f is nil.
func (f *FurDoc) EffectiveTipColor() string {
	if f == nil || f.TipColor == "" {
		return f.EffectiveRootColor()
	}
	return f.TipColor
}

// ParticlesFollowDoc selects which transform components an attached particle emitter inherits from its target node, socket, or bone.
// Omitted Position and Rotation default to true; omitted Scale defaults to false.
type ParticlesFollowDoc struct {
	// Position inherits the target's world position (default true).
	Position *bool `yaml:"position,omitempty"`
	// Rotation inherits the target's world rotation (default true).
	Rotation *bool `yaml:"rotation,omitempty"`
	// Scale inherits the target's world scale, scaling emission shape and particle size (default false).
	Scale *bool `yaml:"scale,omitempty"`
}

// EffectivePosition reports whether f inherits position (true when f or f.Position is nil).
func (f *ParticlesFollowDoc) EffectivePosition() bool {
	if f == nil || f.Position == nil {
		return true
	}
	return *f.Position
}

// EffectiveRotation reports whether f inherits rotation (true when f or f.Rotation is nil).
func (f *ParticlesFollowDoc) EffectiveRotation() bool {
	if f == nil || f.Rotation == nil {
		return true
	}
	return *f.Rotation
}

// EffectiveScale reports whether f inherits scale (false when f or f.Scale is nil).
func (f *ParticlesFollowDoc) EffectiveScale() bool {
	if f == nil || f.Scale == nil {
		return false
	}
	return *f.Scale
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *ParticlesFollowDoc) Clone() *ParticlesFollowDoc {
	if f == nil {
		return nil
	}
	return &ParticlesFollowDoc{
		Position: clonePtr(f.Position),
		Rotation: clonePtr(f.Rotation),
		Scale:    clonePtr(f.Scale),
	}
}

// ParticlesAttach2D attaches a 2D particle emitter or effect to a named bone of a skeletal object.
type ParticlesAttach2D struct {
	// Object is the ID of the scene object carrying a "skeletal" component. Required.
	Object string `yaml:"object" schema:"required,minLength=1"`
	// Bone is the name of the bone in that object's skeletal rig. Required.
	Bone string `yaml:"bone" schema:"required,minLength=1"`
}

// Clone returns a copy of a, or nil when a is nil.
func (a *ParticlesAttach2D) Clone() *ParticlesAttach2D {
	if a == nil {
		return nil
	}
	cp := *a
	return &cp
}

// Particles3DRef places a 3D particle emitter or composite effect resource (ObjectDoc.Particles3D).
// Exactly one of File and Effect is set. The scene model loads it through a Particles3DResolver,
// exposes its CPU emitters on Built.Emitters3D (or Built.Effects3D for effects), and draws live
// billboard, mesh and trail passes in scenemodel.Renderer.
type Particles3DRef struct {
	// File is the slash-separated path from the project root to a 3D particle emitter YAML file, such as "fx/sparks.particles3d.yaml". Exactly one of File and Effect is set.
	File string `yaml:"file,omitempty"`
	// Effect is the slash-separated path from the project root to a particle effect YAML file, such as "fx/explosion.effect.yaml". Exactly one of File and Effect is set.
	Effect string `yaml:"effect,omitempty"`
	// Params sets the effect's declared parameters for this object, keyed by parameter name; a value is a number, a quoted color such as "#rrggbb" or "#rrggbbaa", or a list of two numbers. It is only valid with Effect.
	Params map[string]any `yaml:"params,omitempty"`
	// Autostart starts emitting as soon as the object is built.
	Autostart bool `yaml:"autostart,omitempty"`
	// OnFinished optionally selects what happens when the emitter or finite effect finishes after stopping: "", "none", "disable", "hide" or "destroy".
	OnFinished string `yaml:"onFinished,omitempty" schema:"enum=none|disable|hide|destroy"`
	// CullMargin pads the emitter's visibility bounding box on every side (in world units) before frustum culling; must be finite and non-negative.
	CullMargin float32 `yaml:"cullMargin,omitempty" schema:"minimum=0"`
	// Offscreen controls whether StepParticles keeps simulating while the emitter's bounds are outside the camera frustum: "simulate" (default) or "pause".
	Offscreen string `yaml:"offscreen,omitempty" schema:"enum=simulate|pause"`
	// Attach optionally attaches this emitter to a scene object, glTF model node ("<objectID>/<gltfNode>" or "<objectID>/#<index>"), or socket ("<path>@<socket>" or "<objectID>/<socket>").
	Attach string `yaml:"attach,omitempty"`
	// Follow selects which transform components the emitter inherits from its node or attach target (default position: true, rotation: true, scale: false).
	Follow *ParticlesFollowDoc `yaml:"follow,omitempty"`
}

// EffectiveOffscreen returns p.Offscreen, defaulting to "simulate" when empty or p is nil.
func (p *Particles3DRef) EffectiveOffscreen() string {
	if p == nil || p.Offscreen == "" {
		return "simulate"
	}
	return p.Offscreen
}

// Label3DDoc places world-space text (ObjectDoc.Label3D) at the object's node. Package scenemodel builds it into a scenemodel.Label3D that Renderer draws as signed-distance-field text, centered on the node, depth-tested against the scene and alpha-blended back to front with its transparent parts, in the object's modulate, selfModulate, tint and alpha.
type Label3DDoc struct {
	// Text is the text the label draws.
	Text string `yaml:"text"`
	// Font is the slash-separated path from the project root to a .ttf or .otf font, rasterized into a distance field for the text's characters, or to a .json (msdf-atlas-gen) or .fnt (BMFont with a distanceField record) signed-distance-field font whose pages are found next to it; empty uses Go Regular, which ships with the engine.
	Font string `yaml:"font,omitempty"`
	// Size is the text's em height in world units, scaled by the node's world Y scale; must be finite and non-negative, and 0 uses 0.25.
	Size float32 `yaml:"size,omitempty" schema:"minimum=0"`
	// Billboard turns the text to face the camera; otherwise it lies in the node's XY plane, read from +Z (and mirrored from behind).
	Billboard bool `yaml:"billboard,omitempty"`
	// Outline is an optional CSS color for an outline 0.1 em wide around the text; empty draws none.
	Outline string `yaml:"outline,omitempty"`
	// Width is the width in world units, scaled by the node's world X scale, of a box centered on the node that the text wraps to at word boundaries; must be finite and non-negative, and 0 leaves lines unbounded, breaking only at "\n".
	Width float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Height is the height in world units, scaled by the node's world Y scale, of the box fit: shrink keeps the text inside; must be finite and non-negative, 0 leaves it unbounded, and a positive height requires fit: shrink.
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Align places each line within width, or within the widest line when width is 0: left, center or right; empty is center.
	Align string `yaml:"align,omitempty" schema:"enum=left|center|right"`
	// Fit is none or shrink; empty is none. Shrink scales the text down uniformly, to no less than a tenth of size, until its wrapped lines fit width and height, at least one of which must be positive; text that already fits stays at size.
	Fit string `yaml:"fit,omitempty" schema:"enum=none|shrink"`
	// LineSpacing multiplies the font's line height between consecutive lines; must be finite and non-negative, and 0 uses 1.
	LineSpacing float32 `yaml:"lineSpacing,omitempty" schema:"minimum=0"`
}

// Sprite3DDoc places a billboard sprite sheet (ObjectDoc.Sprite3D) at the object's node. Package scenemodel builds it into a scenemodel.Sprite3D that Renderer draws as a textured quad centered on the node, scaled by its world X and Y scale, mirrored by the object's flipX and flipY, depth-tested against the scene and alpha-blended back to front with its transparent parts, in the object's modulate, selfModulate, tint and alpha.
type Sprite3DDoc struct {
	// Texture is the slash-separated path from the project root to the sprite sheet. Required.
	Texture string `yaml:"texture" schema:"required,minLength=1"`
	// Frames is the sheet's grid as columns and rows; both are 0 for a single image, or both positive.
	Frames [2]int `yaml:"frames,omitempty"`
	// FPS is the animation rate in frames per second through the cells Range selects, in reading order (left to right and top to bottom), looping unless Loop is false; 0 shows the first of them. Must be finite and non-negative.
	FPS float32 `yaml:"fps,omitempty" schema:"minimum=0"`
	// Range is [first, count]: the animation plays count cells from cell first, numbered in reading order within each view direction's part of the grid (the whole grid without Directions). Nil, the default, plays every cell; otherwise it requires Frames, first must be non-negative, count positive, and first+count at most the cells of one direction.
	Range *[2]int `yaml:"range,omitempty,flow"`
	// Loop set to false plays Range once and holds its last cell; nil or true wraps back to its first.
	Loop *bool `yaml:"loop,omitempty"`
	// Directions is the number of view directions the sheet holds, for a sprite drawn as the camera sees the object from around its local Y axis (an 8-direction character, or the yaw views of an impostor). Each frame the renderer picks direction round(yaw / (2π/Directions)) modulo Directions, with yaw the camera's angle around the object's Y axis, measured from the object's local +Z side (direction 0, the side a fixed sprite and a glTF model face) toward its local +X side, minus DirectionOffset; rotating the camera counterclockwise seen from above visits the directions in increasing order. 0 or 1 is a sheet without directions; at least 2 requires Frames, whose rows (or columns, per DirectionAxis) split evenly into one band per stored direction.
	Directions int `yaml:"directions,omitempty" schema:"minimum=0"`
	// DirectionAxis selects how the sheet lays out the directions: "rows" (the default) gives each direction an equal band of rows, the first at the top, and "columns" an equal band of columns, the first at the left. It requires Directions of at least 2.
	DirectionAxis string `yaml:"directionAxis,omitempty" schema:"enum=rows|columns"`
	// DirectionOffset is the yaw, in radians, at which direction 0 is centered; it requires Directions of at least 2 and must be finite.
	DirectionOffset float32 `yaml:"directionOffset,omitempty"`
	// Mirror stores only directions 0 through Directions/2 in the sheet and draws each direction d past Directions/2 as direction Directions-d flipped horizontally, so 8 directions need 5 bands. It requires an even Directions of at least 2.
	Mirror bool `yaml:"mirror,omitempty"`
	// PixelSize is the world size of one texture pixel; must be finite and non-negative, and 0 uses 0.01.
	PixelSize float32 `yaml:"pixelSize,omitempty" schema:"minimum=0"`
	// Billboard selects "enabled" (faces the camera), "axial" (turns about its Y axis) or "fixed" (keeps the object's rotation); empty is "enabled".
	Billboard string `yaml:"billboard,omitempty" schema:"enum=enabled|axial|fixed"`
}

// StoredDirections returns how many view directions the sheet holds, each in its own band of rows or columns: 1 when Directions is below 2, Directions/2+1 with Mirror, and Directions otherwise.
func (s *Sprite3DDoc) StoredDirections() int {
	switch {
	case s == nil || s.Directions < 2:
		return 1
	case s.Mirror:
		return s.Directions/2 + 1
	}
	return s.Directions
}

// Path3DDoc describes a deterministic 3D curve path (ObjectDoc.Path3D).
type Path3DDoc struct {
	// Closed joins the last point back to the first.
	Closed bool `yaml:"closed,omitempty"`
	// Points are the curve's points in order; at least two.
	Points []Path3DPoint `yaml:"points" schema:"required,minItems=2"`
}

// Path3DPoint is one curve point with handles and tilt.
type Path3DPoint struct {
	// P is the point's position in the object's local space.
	P [3]float32 `yaml:"p"`
	// In is the incoming Bezier handle, relative to P.
	In [3]float32 `yaml:"in,omitempty"`
	// Out is the outgoing Bezier handle, relative to P.
	Out [3]float32 `yaml:"out,omitempty"`
	// Tilt rolls the path about its tangent at this point, in degrees.
	Tilt float32 `yaml:"tilt,omitempty"`
}

// ArrayDoc repeats the mesh or model of an object in Count copies, a fixed step apart. Copy i (from 0) gets the local transform T(Pivot) · R(i·Rotate) · T(-Pivot) · T(i·Offset) relative to the object, so the steps do not compound and copy 0 is the object itself.
type ArrayDoc struct {
	// Count is the number of copies, the original included, from 1 to MaxArrayCount.
	Count int `yaml:"count" schema:"required,minimum=1,maximum=4096"`
	// Offset is the translation of each step, in object-local units.
	Offset [3]float32 `yaml:"offset,omitempty"`
	// Rotate is the rotation of each step, in radians about X, Y and Z, composed as the object's rotX, rotY and rotZ are.
	Rotate [3]float32 `yaml:"rotate,omitempty"`
	// Pivot is the object-local point each step's rotation turns about.
	Pivot [3]float32 `yaml:"pivot,omitempty"`
}

// SubdivideDoc asks for Loop subdivision of an object's built-in primitive or CSG root geometry (ObjectDoc.Subdivide). Version 4.
type SubdivideDoc struct {
	// Levels is how many times the triangle mesh is subdivided, from 1 to 3; each level multiplies the triangle count by 4.
	Levels int `yaml:"levels" schema:"required,minimum=1,maximum=3"`
}

// SubdivideOverride replaces an object's subdivision (ObjectOverride.Subdivide). Version 4.
type SubdivideOverride struct {
	// Levels replaces the object's subdivision levels, from 1 to 3; 0 removes the object's subdivide block, as an override that gives the object a Model in place of a primitive must.
	Levels int `yaml:"levels" schema:"required,minimum=0,maximum=3"`
}

// MaxSkinJoints is the maximum number of joint objects one SkinDoc may reference, matching render3d.MaxSkinJoints.
const MaxSkinJoints = 128

// MaxSkinSubdivisions is the maximum number of extra axial rings one SkinDoc may request along a skinned built-in primitive's Y axis.
const MaxSkinSubdivisions = 256

// SkinDoc binds a built-in 3D primitive (ObjectDoc.Mesh), a glTF model (ObjectDoc.Model, optionally narrowed with ObjectDoc.ModelMesh or ObjectDoc.ModelNode), or a CSG root (ObjectDoc.CSG) to a list of scene joint objects using automatic envelope weights computed by package scenemodel (ObjectDoc.Skin). Version 4.
type SkinDoc struct {
	// Joints lists the scene object IDs of the skeleton's joints in chain order (1 to MaxSkinJoints unique IDs). Each joint defines a bone segment from its rest world position to the next listed joint that is its descendant in the scene tree, or a point when none is. A joint may not be the skinned object itself or one of its descendants.
	Joints []string `yaml:"joints,flow" schema:"required,minItems=1,maxItems=128"`
	// Radius is the optional envelope falloff radius in meters; 0 picks one automatically from the mesh's rest bounds. Must be finite and non-negative.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Subdivisions is the optional number of extra axial rings inserted along a skinned built-in primitive's Y axis so it can bend smoothly; 0 uses a built-in default on capsules and cylinders. Must be in [0, MaxSkinSubdivisions].
	Subdivisions int `yaml:"subdivisions,omitempty" schema:"minimum=0,maximum=256"`
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *SkinDoc) Clone() *SkinDoc {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Joints = slices.Clone(s.Joints)
	return &cp
}

// ClipChildrenMode selects whether an object's non-transparent pixels clip its child subtree (ObjectDoc.ClipChildren).
type ClipChildrenMode string

const (
	// ClipChildrenDisabled disables parent-to-children alpha clipping (the empty default).
	ClipChildrenDisabled ClipChildrenMode = "disabled"
	// ClipChildrenOnly clips the object's descendants to the object's non-transparent alpha without drawing the object itself.
	ClipChildrenOnly ClipChildrenMode = "only"
	// ClipChildrenAndDraw draws the object behind its clipped descendant subtree.
	ClipChildrenAndDraw ClipChildrenMode = "andDraw"
)

// ObjectDoc is one entity or visual object placed on a layer.
type ObjectDoc struct {
	// ID uniquely identifies the object across the entire scene.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Name is an optional human-readable display name.
	Name string `yaml:"name,omitempty"`
	// Prefab optionally names a prefab or archetype template.
	Prefab string `yaml:"prefab,omitempty"`
	// Groups optionally tags the object with one or more group names for runtime queries (BuiltScene.InGroup, World.InGroup, scene3d.Node.FindByTag). Group names start with an ASCII letter or underscore and contain only ASCII letters, digits, underscores, or hyphens. Encode sorts and deduplicates them.
	Groups []string `yaml:"groups,omitempty"`
	// X and Y are where the object's origin sits in its parent's space, which for a top-level object is its layer's coordinate space.
	X float32 `yaml:"x,omitempty"`
	Y float32 `yaml:"y,omitempty"`
	// PosZ is the optional 3D Z coordinate (depth in 3D scenes) in its parent's space, distinct from 2D draw order Z.
	PosZ float32 `yaml:"posZ,omitempty"`
	// OriginX and OriginY are the pivot point inside the sprite's untrimmed frame. When both are 0 a sprite draws about its current frame's pivot (sprite.Frame.PivotX and PivotY) instead, unless SpriteRef.IgnorePivot is set (ObjectDoc.SpriteOrigin).
	OriginX float32 `yaml:"originX,omitempty"`
	OriginY float32 `yaml:"originY,omitempty"`
	// Rotation turns the object clockwise in radians about its origin in 2D space.
	Rotation float32 `yaml:"rotation,omitempty"`
	// RotX, RotY, and RotZ are optional 3D Euler rotations in radians about the X, Y, and Z axes, applied in that order about fixed axes (the rotation Rz * Ry * Rx).
	RotX float32 `yaml:"rotX,omitempty"`
	RotY float32 `yaml:"rotY,omitempty"`
	RotZ float32 `yaml:"rotZ,omitempty"`
	// ScaleX, ScaleY, and ScaleZ scale the object about its origin; nil defaults to 1. Negative mirrors.
	ScaleX *float32 `yaml:"scaleX,omitempty"`
	ScaleY *float32 `yaml:"scaleY,omitempty"`
	ScaleZ *float32 `yaml:"scaleZ,omitempty"`
	// SkewX and SkewY tilt the object's local 2D axes about its origin, in radians:
	// SkewX tilts +Y toward +X and SkewY tilts +X toward +Y, matching math2d.TRSSkew.
	SkewX float32 `yaml:"skewX,omitempty"`
	SkewY float32 `yaml:"skewY,omitempty"`
	// TopLevel detaches this object's 2D world transform from its parent's transform matrix so its world transform equals its local transform while keeping parent-child lifetime, visibility, and data-layer inheritance.
	TopLevel bool `yaml:"topLevel,omitempty"`
	// Limits optionally clamps the object's local transform properties (x, y, posZ, rotation, rotX, rotY, rotZ, scaleX, scaleY, scaleZ) to per-property [min, max] bounds in parent local space (radians for rotations). Both Build and cutscene TimelinePlayer enforce them.
	Limits map[string]TransformLimit `yaml:"limits,omitempty"`
	// Depth is the optional 3D extent along the Z axis in world units; 0 uses a default extent.
	Depth float32 `yaml:"depth,omitempty" schema:"minimum=0"`
	// Mesh optionally names the built-in primitive the object draws in 3D: "box", "sphere", "plane", "capsule" or "cylinder" (MeshPrimitives lists them, and package scenemodel builds them). It cannot be combined with Model; scale the object to size the primitive.
	Mesh string `yaml:"mesh,omitempty" schema:"enum=box|sphere|plane|capsule|cylinder"`
	// Subdivide optionally smooths the object's geometry with Loop subdivision before it is drawn. It requires Mesh or a CSG root (an object with CSG that is not a child of a CSG combiner) and cannot be combined with Model; package scenemodel subdivides the drawn mesh and BakeCSG output, never a CSG collider. Version 4.
	Subdivide *SubdivideDoc `yaml:"subdivide,omitempty"`
	// Model optionally names the model the object draws in 3D, a glTF 2.0 (.gltf or .glb), OBJ (.obj) or STL (.stl) file named by its slash-separated path from the project root, such as "models/crate.glb"; OBJ and STL files are converted to glTF on load (gltf.LoadModelFS). Without ModelNode or ModelMesh the object draws every node of the model's default scene; package scenemodel loads it through a ModelResolver. Version 2.
	Model string `yaml:"model,omitempty"`
	// ModelNode optionally names one node of Model, the first with that name in the file, which the object draws with its descendants in place of the whole model; the object's own transform replaces the node's. It requires Model and cannot be combined with ModelMesh. Version 2.
	ModelNode string `yaml:"modelNode,omitempty"`
	// ModelMesh optionally names one mesh of Model, the first with that name in the file, which the object draws at its origin in place of the whole model. It requires Model and cannot be combined with ModelNode. Version 2.
	ModelMesh string `yaml:"modelMesh,omitempty"`
	// Array optionally repeats the object's mesh or model, as ArrayDoc describes; package scenemodel builds each copy on a child node "<id>_array_<i>". It requires Mesh or Model and cannot be combined with GridMap, Terrain or CSG. The object's children are not repeated. Version 4.
	Array *ArrayDoc `yaml:"array,omitempty"`
	// MorphWeights optionally sets the morph target weights of the meshes Model draws, keyed by target name (from the glTF mesh's extras.targetNames) or by target index ("0", "1", ...); a target it does not name keeps the weight the glTF file gives it. Each weight applies to every drawn mesh that has that target, and package scenemodel reports a key that no drawn mesh has. It requires Model, and every weight must be finite. Version 4.
	MorphWeights map[string]float32 `yaml:"morphWeights,omitempty"`
	// NodeMasks optionally overrides the 3D light and shadow render-layer bitmasks of named glTF nodes of Model, keyed by glTF node name. Each field (lightMask, shadowMask) is inherited independently by descendant nodes, falling back to the object's Layers (or layer 1 when 0) when unset. It requires Model, cannot be combined with ModelMesh, and package scenemodel reports a key that names no node in the model. Version 4.
	NodeMasks map[string]NodeMasksDoc `yaml:"nodeMasks,omitempty"`
	// ModelLights, when true, adds a 3D light for every node of Model that carries a KHR_lights_punctual light, attached to that node so it moves and turns with the object: with ModelNode only the lights in that node's subtree, and with ModelMesh none. Shadows stay off. It requires Model. Version 4.
	ModelLights bool `yaml:"modelLights,omitempty"`
	// ModelLightIntensity multiplies the intensity of every light ModelLights adds; nil means 1. glTF light intensities are photometric (candela for point and spot lights, lux for directional ones) while a scene light's intensity is a unitless scale, so this adapts an exporter's units to the scene. It requires Model and must be finite and non-negative. Version 4.
	ModelLightIntensity *float32 `yaml:"modelLightIntensity,omitempty" schema:"minimum=0"`
	// GridMap optionally names a 3D grid map file (*.gridmap.yaml or *.gridmap.yml) by its slash-separated path from the project root, such as "levels/dungeon.gridmap.yaml". Package scenemodel loads it and instances its tiles with world3d.GridMap.BuildInstances. It cannot be combined with Mesh or Model. Version 2.
	GridMap string `yaml:"gridMap,omitempty"`
	// GridMapColliders gives the grid map named by GridMap static colliders when the scene's 3D physics is built (BuildPhysics, BuildPhysics3D and scenemodel.BuildPhysics): "boxes" adds the static box bodies world3d.GridMap.AddCollidersToWorld makes from each tile's collider boxes, merged along X, then Z, then Y, and "mesh" adds one static triangle mesh of every tile's drawn meshes. Both are placed with the object and tagged with its ID. "" (the default) adds none. It requires GridMap. Version 4.
	GridMapColliders GridMapCollidersMode `yaml:"gridMapColliders,omitempty" schema:"enum=boxes|mesh"`
	// Terrain optionally names a terrain height and material file (*.terrain.yaml or *.terrain.yml). It cannot be combined with Mesh, Model or GridMap. Version 4.
	Terrain string `yaml:"terrain,omitempty"`
	// Occluder optionally marks this 3D object as an occluder for render3d.OcclusionBuffer, using its own 3D geometry (mode "model"), an explicit local-space box (mode "box") or occlusion-only geometry that is never drawn (mode "mesh", version 4). Version 2.
	Occluder *OccluderDoc `yaml:"occluder,omitempty"`
	// CastShadow selects how this 3D object participates in shadow and main passes: "on" (default), "off", "doubleSided" or "only". Version 4.
	CastShadow CastShadowMode `yaml:"castShadow,omitempty" schema:"enum=on|off|doubleSided|only"`
	// RayVisibility hides this 3D object from some kinds of rays of the path tracer (lightbake.RenderCamera); omitted, every kind sees it. The rasterizer and the lightmap and probe bakes ignore it, and children do not inherit it. Version 4.
	RayVisibility *RayVisibilityDoc `yaml:"rayVisibility,omitempty"`
	// Holdout makes this 3D object cut a hole in a path-traced image: where the camera sees it the image is black with zero alpha, while it still lights, shadows and reflects in the rest of the scene. It cannot be combined with ShadowCatcher. Version 4.
	Holdout bool `yaml:"holdout,omitempty"`
	// ShadowCatcher makes this 3D object invisible in a path-traced image except for the shadows the other objects cast on it, which the image keeps as alpha over black, so a render can be composited over a photographed ground. It cannot be combined with Holdout. Version 4.
	ShadowCatcher bool `yaml:"shadowCatcher,omitempty"`
	// ReceiveShadow controls whether this 3D object evaluates scene shadow maps; nil defaults to true. Version 4.
	ReceiveShadow *bool `yaml:"receiveShadow,omitempty"`
	// Layers is the 32-bit bitmask of 3D render layers this object belongs to (matching scene3d.Node.Layer); 0 defaults to layer 1 (scene3d.LayerDefault). Version 4.
	Layers uint32 `yaml:"layers,omitempty"`
	// VisibilityRange optionally configures camera-distance culling and screen-door dither fading for this 3D object. Version 4.
	VisibilityRange *VisibilityRangeDoc `yaml:"visibilityRange,omitempty"`
	// SkipOcclusion skips software occlusion culling for this 3D object when true. Version 4.
	SkipOcclusion bool `yaml:"skipOcclusion,omitempty"`
	// Deform is the ordered list of twist, bend and taper deforms applied to the object's built 3D mesh in object space (DeformDoc). Only an object that draws a built-in primitive (mesh), a CSG root or a glTF mesh (model with modelMesh) may set it. Version 4.
	Deform []DeformDoc `yaml:"deform,omitempty"`
	// ExtraCullMargin expands this 3D object's world bounding box on all axes for frustum and occlusion culling; must be finite and non-negative. Version 4.
	ExtraCullMargin float32 `yaml:"extraCullMargin,omitempty" schema:"minimum=0"`
	// FlipX and FlipY mirror the sprite inside its untrimmed frame box.
	FlipX bool `yaml:"flipX,omitempty"`
	FlipY bool `yaml:"flipY,omitempty"`
	// Alpha is the object's opacity in [0, 1]; nil defaults to 1.
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// Modulate is an optional hex color ("#rrggbb" or "#rrggbbaa") multiplying this object and its children; empty defaults to opaque white. In 3D it multiplies the base color of every part the object and its children draw, RGB only.
	Modulate string `yaml:"modulate,omitempty"`
	// SelfModulate is an optional hex color ("#rrggbb" or "#rrggbbaa") multiplying only this object's own drawables (not inherited by children); empty defaults to opaque white. In 3D it multiplies the base color of every part the object draws, RGB only.
	SelfModulate string `yaml:"selfModulate,omitempty"`
	// Visible controls whether this object and its entire subtree are drawn and hit-tested; nil defaults to true.
	Visible *bool `yaml:"visible,omitempty"`
	// VisibilityLayers lists named visibility layers (from game.yaml) matched against viewport cull masks; empty draws in every viewport.
	VisibilityLayers []string `yaml:"visibilityLayers,omitempty,flow"`
	// Tint is an optional CSS color string parsed with core.ParseColor (such as "#ff4040" or "rgba(255, 64, 64, 1)") that multiplies the object's sprite channels, and in 3D the base color of every part the object draws (RGB only, not inherited by children); empty leaves the object untinted.
	Tint string `yaml:"tint,omitempty"`
	// LightMask is an optional 32-bit 2D light mask bitmask matched against Light.ItemMask; nil inherits the containing layer's LightMask and 0 marks an unlit object, drawn right after its layer's light pass. Version 4.
	LightMask *uint32 `yaml:"lightMask,omitempty"`
	// ClipChildren clips this object's child subtree to this object's non-transparent alpha: "" or "disabled" (default), "only" (clip children without drawing the parent itself), or "andDraw" (draw the parent behind its clipped children).
	ClipChildren ClipChildrenMode `yaml:"clipChildren,omitempty" schema:"enum=disabled|only|andDraw"`
	// CanvasGroup optionally isolates this object and its entire descendant subtree into a bounded offscreen canvas (or retained CacheAsTexture surface) before compositing once with Alpha, Tint, and Blend.
	CanvasGroup *CanvasGroupDoc `yaml:"canvasGroup,omitempty"`
	// BackBufferCopy optionally snapshots everything drawn before this object in the current frame into a reusable offscreen canvas, blits it seamlessly back, and exposes it to subsequent shader hooks in the same frame.
	BackBufferCopy *BackBufferCopyDoc `yaml:"backBufferCopy,omitempty"`
	// Graphics2D optionally attaches a retained 2D vector graphic (shapes, SVG paths, holes, gradients, and strokes) rendered by sprite.Graphics.
	Graphics2D *Graphics2DDoc `yaml:"graphics2d,omitempty"`

	// Z orders objects within the layer, children included; lower Z draws first, and ties keep document order with each parent before its children.
	Z int `yaml:"z,omitempty"`
	// ZAsRelative makes this object's effective 2D draw order relative to its parent's effective Z (parent.WorldZ + Z) instead of absolute.
	ZAsRelative bool `yaml:"zAsRelative,omitempty"`
	// YSort enables Y-sorting for this object's child subtree (and flattens into an enclosing Y-sorted layer or ancestor when already Y-sorting, matching Godot 4's y_sort_enabled).
	YSort bool `yaml:"ySort,omitempty"`
	// YSortOrigin adds a vertical baseline offset in layer points to this object's world Y when Y-sorted.
	YSortOrigin float32 `yaml:"ySortOrigin,omitempty"`
	// Sprite optionally binds the object to a frame in a sprite.Atlas.
	Sprite *SpriteRef `yaml:"sprite,omitempty"`
	// Material optionally names a shared material resource file by its slash-separated path from the project root, such as "materials/stone.material.yaml". Build resolves it through a MaterialResolver; the sprite draws with the material's opacity and blend mode, so every scene that uses the file changes when it is edited. In 3D it replaces every material of the object's Model, unless MaterialOverlay lays its shading over them instead, or gives its Mesh primitive its surface (package scenemodel).
	Material string `yaml:"material,omitempty"`
	// LocalMaterial gives this object its own copy of Material (resource.Clone) when Build runs, so changing fields on BuiltObject.Material does not affect other objects using the same file. Hot reload updates any fields on the local copy that the object has not changed. Requires Material.
	LocalMaterial bool `yaml:"localMaterial,omitempty"`
	// MaterialOverlay keeps the materials and textures of the object's Model and lays Material's shading over each of them: its shading (toon, unlit or pbr), toon, outline and rim, so a model keeps its own colors and textures under cel shading and an ink outline. Requires Material and a Model or GridMap. Version 4.
	MaterialOverlay bool `yaml:"materialOverlay,omitempty"`
	// ShaderParams optionally gives this object its own values for the uniform parameters that the custom shader materials (material files with a shader) of its parts declare, keyed by parameter name and grouped by kind as a material file's params are. Each value replaces the material's for this object's parts only, so objects that share a material can differ; children do not inherit it, and a part whose material does not declare a name keeps that material's values. Package scenemodel reports a name that none of the object's custom shader materials declares with that kind, and reads the values live, so an edit shows on the next frame. Version 4.
	ShaderParams *ShaderParamsDoc `yaml:"shaderParams,omitempty"`
	// Particles optionally binds the object to a 2D particle emitter YAML file (particles.Config) and optional sprite atlas, so Build constructs a live particles.Emitter that BuiltScene.Update steps and BuiltScene.Draw renders at the object's world transform. Version 2.
	Particles *ParticlesRef `yaml:"particles,omitempty"`
	// Light optionally attaches a directional, point or spot 3D light to this object, placed and aimed by its 3D transform (local -Z). Version 4.
	Light *LightDoc `yaml:"light,omitempty"`
	// Camera optionally attaches a perspective or orthographic 3D camera to this object, placed and oriented by its 3D transform (looking down local -Z). Version 4.
	Camera *Camera3DDoc `yaml:"camera,omitempty"`
	// ReflectionProbe optionally attaches a local 3D reflection probe volume to this object, capturing reflections from its world position over its influence box or sphere. Version 4.
	ReflectionProbe *ReflectionProbeDoc `yaml:"reflectionProbe,omitempty"`
	// PlanarReflectionProbe optionally attaches a 3D planar reflection probe to this object, placing the reflector plane in local XZ with normal +Y at its world transform. Version 4.
	PlanarReflectionProbe *PlanarReflectionProbeDoc `yaml:"planarReflectionProbe,omitempty"`
	// LightProbeGrid optionally attaches a regular 3D lattice of diffuse L2 spherical harmonic irradiance probes to this object. Version 4.
	LightProbeGrid *LightProbeGridDoc `yaml:"lightProbeGrid,omitempty"`
	// FogVolume optionally attaches an analytic local 3D fog volume (box, ellipsoid or cylinder) sized by this object's 3D transform and scale. Version 4.
	FogVolume *FogVolumeDoc `yaml:"fogVolume,omitempty"`
	// SmokeDomain optionally attaches a deterministic fixed-step 3D smoke and fire simulation domain sized by this object's 3D transform and scale. Version 4.
	SmokeDomain *SmokeDomainDoc `yaml:"smokeDomain,omitempty"`
	// LiquidDomain optionally attaches a deterministic fixed-step 3D FLIP/PIC liquid simulation domain sized by this object's 3D transform and scale. Version 4.
	LiquidDomain *LiquidDomainDoc `yaml:"liquidDomain,omitempty"`
	// SoftBody3D optionally attaches a deterministic 3D XPBD soft body (pressure mesh, polar shape-matching, tetrahedral mesh, or tearable cloth) to this object. Version 4.
	SoftBody3D *SoftBody3DDoc `yaml:"softBody3d,omitempty"`
	// CSG optionally makes this object a constructive-solid-geometry primitive, or a combiner of its CSG children.
	CSG *CSGDoc `yaml:"csg,omitempty"`
	// Skin optionally skins this object's built-in Mesh, Model (optionally narrowed with ModelMesh or ModelNode), or CSG root geometry to scene joint objects with automatic envelope weights computed by package scenemodel. Cannot be combined with GridMap or Terrain, or with a model that already defines a glTF skin. Version 4.
	Skin *SkinDoc `yaml:"skin,omitempty"`
	// Sound optionally attaches a looping or one-shot sound emitter to this object.
	Sound *SoundEmitterDoc `yaml:"sound,omitempty"`
	// SoundZone optionally makes this object's region switch the active audio bus while the listener is inside it.
	SoundZone *SoundZoneDoc `yaml:"soundZone,omitempty"`
	// SoundPortal optionally makes this object a 3D rectangular acoustic portal connecting two sound zones.
	SoundPortal *SoundPortalDoc `yaml:"soundPortal,omitempty"`
	// AcousticMaterial optionally assigns 3D sound transmission, absorption, and low-pass properties to this collider object.
	AcousticMaterial *AcousticMaterialDoc `yaml:"acousticMaterial,omitempty"`
	// Lightmap optionally marks this object's static geometry for baked lightmap sampling.
	Lightmap *LightmapDoc `yaml:"lightmap,omitempty"`
	// Decal optionally projects a texture from this object onto nearby geometry.
	Decal *DecalDoc `yaml:"decal,omitempty"`
	// Fur optionally scatters static strands over this object's mesh or model. Version 2.
	Fur *FurDoc `yaml:"fur,omitempty"`
	// Particles3D optionally attaches a 3D particle emitter resource to this object.
	Particles3D *Particles3DRef `yaml:"particles3d,omitempty"`
	// Label3D optionally draws world-space text at this object.
	Label3D *Label3DDoc `yaml:"label3d,omitempty"`
	// Sprite3D optionally draws a billboard sprite sheet at this object.
	Sprite3D *Sprite3DDoc `yaml:"sprite3d,omitempty"`
	// Path3D optionally attaches a deterministic 3D curve path to this object.
	Path3D *Path3DDoc `yaml:"path3d,omitempty"`
	// Script optionally attaches a hot-reloadable .ts, .tsx, or .js gameplay script controller and typed props to this object or prefab.
	Script *ScriptDoc `yaml:"script,omitempty"`
	// Components holds structured component data keyed by component type name.
	Components map[string]any `yaml:"components,omitempty"`
	// Properties holds arbitrary custom metadata for gameplay scripts or editors. Encode writes a whole-number float with a decimal point (2.0), so that every value reads back with the kind it was written with.
	Properties map[string]any `yaml:"properties,omitempty"`
	// Parameters supplies values for the reusable scene's declarations.
	Parameters map[string]any `yaml:"parameters,omitempty"`
	// AlwaysLoaded keeps this object loaded regardless of streaming source positions when the scene is partitioned. Cannot be combined with Grid.
	AlwaysLoaded bool `yaml:"alwaysLoaded,omitempty"`
	// Grid optionally pins this object to a named extra grid in SceneDoc.Partition.Grids (for example "far"). Cannot be combined with AlwaysLoaded.
	Grid string `yaml:"grid,omitempty"`
	// DataLayers optionally lists the SceneDoc.DataLayers this object belongs to; the object exists only when its cell and all of its layers allow.
	DataLayers []string `yaml:"dataLayers,omitempty"`
	// Scene optionally instances another scene file, named by its slash-separated path from the project root such as "scenes/enemy.scene.yaml". Resolve makes the top-level objects of every layer of that scene, in document order, this object's first children, ahead of the ones in Children, with each instanced object's ID prefixed by this object's ID and a slash ("enemy_1/body"). The instanced scene's layer settings, camera, background and virtual size do not carry over, and a scene whose layers hold a tilemap cannot be instanced. Version 2.
	Scene string `yaml:"scene,omitempty"`
	// Overrides changes objects of the instanced Scene, keyed by their IDs inside that scene ("body", or "gun/barrel" for an object of a scene it instances in turn); it requires Scene. Version 2.
	Overrides map[string]ObjectOverride `yaml:"overrides,omitempty"`
	// Children are objects attached to this one, in document order. A child's transform (X, Y, Rotation, ScaleX, ScaleY, SkewX, SkewY, and in 3D PosZ, RotX, RotY, RotZ, ScaleZ) is local to this object, and its alpha multiplies this object's. Children belong to their parent's layer; their IDs share the scene-wide namespace, and nesting is limited to MaxObjectDepth levels.
	Children []ObjectDoc `yaml:"children,omitempty"`
}

// ObjectOverride changes one object of an instanced or inherited scene (ObjectDoc.Overrides, SceneDoc.Overrides). Each field set replaces the ObjectDoc field of the same name; a field left unset keeps it. Components and Properties replace the object's entries key by key and keep its other keys. An override cannot change an object's ID or children, or what it instances.
type ObjectOverride struct {
	// Name replaces the object's name.
	Name *string `yaml:"name,omitempty"`
	// Prefab replaces the prefab the object names.
	Prefab *string `yaml:"prefab,omitempty"`
	// Groups replaces the object's group list; set to an empty slice to clear inherited groups.
	Groups *[]string `yaml:"groups,omitempty"`
	// X replaces where the object's origin sits along x in its parent's space.
	X *float32 `yaml:"x,omitempty"`
	// Y replaces where the object's origin sits along y in its parent's space.
	Y *float32 `yaml:"y,omitempty"`
	// PosZ replaces the object's 3D Z coordinate in its parent's space.
	PosZ *float32 `yaml:"posZ,omitempty"`
	// OriginX replaces the x of the object's pivot point.
	OriginX *float32 `yaml:"originX,omitempty"`
	// OriginY replaces the y of the object's pivot point.
	OriginY *float32 `yaml:"originY,omitempty"`
	// Rotation replaces the object's clockwise 2D rotation in radians.
	Rotation *float32 `yaml:"rotation,omitempty"`
	// RotX replaces the object's rotation about the x axis in 3D.
	RotX *float32 `yaml:"rotX,omitempty"`
	// RotY replaces the object's rotation about the y axis in 3D.
	RotY *float32 `yaml:"rotY,omitempty"`
	// RotZ replaces the object's rotation about the z axis in 3D.
	RotZ *float32 `yaml:"rotZ,omitempty"`
	// ScaleX replaces the object's x scale.
	ScaleX *float32 `yaml:"scaleX,omitempty"`
	// ScaleY replaces the object's y scale.
	ScaleY *float32 `yaml:"scaleY,omitempty"`
	// ScaleZ replaces the object's z scale in 3D.
	ScaleZ *float32 `yaml:"scaleZ,omitempty"`
	// SkewX replaces the object's 2D X skew angle in radians.
	SkewX *float32 `yaml:"skewX,omitempty"`
	// SkewY replaces the object's 2D Y skew angle in radians.
	SkewY *float32 `yaml:"skewY,omitempty"`
	// TopLevel replaces whether this object skips parent 2D transform composition.
	TopLevel *bool `yaml:"topLevel,omitempty"`
	// Limits replaces the object's per-property transform limits key by key, keeping limits on other properties. Set a property's limit to {} to clear its bounds.
	Limits map[string]TransformLimit `yaml:"limits,omitempty"`
	// Depth replaces the object's 3D extent along the Z axis.
	Depth *float32 `yaml:"depth,omitempty" schema:"minimum=0"`
	// Mesh replaces the built-in 3D primitive the object draws; "" removes it, as an override that gives the object a Model in place of a primitive must.
	Mesh *string `yaml:"mesh,omitempty" schema:"enum=|box|sphere|plane|capsule|cylinder"`
	// Subdivide replaces the object's subdivision; levels 0 removes it.
	Subdivide *SubdivideOverride `yaml:"subdivide,omitempty"`
	// Model replaces the glTF model the object draws, a slash-separated path from the project root.
	Model *string `yaml:"model,omitempty"`
	// ModelNode replaces the node of the model the object draws.
	ModelNode *string `yaml:"modelNode,omitempty"`
	// ModelMesh replaces the mesh of the model the object draws.
	ModelMesh *string `yaml:"modelMesh,omitempty"`
	// Array replaces the object's array. An override may set it alone on an object whose mesh or model comes from the scene it changes; the resolved object must have one.
	Array *ArrayDoc `yaml:"array,omitempty"`
	// MorphWeights replaces the object's whole morph target weight map; an empty map clears it. Version 4.
	MorphWeights *map[string]float32 `yaml:"morphWeights,omitempty"`
	// NodeMasks replaces the object's whole per-node 3D light/shadow mask map; an empty map clears it. Version 4.
	NodeMasks *map[string]NodeMasksDoc `yaml:"nodeMasks,omitempty"`
	// ModelLights replaces whether the object adds the KHR_lights_punctual lights of its model.
	ModelLights *bool `yaml:"modelLights,omitempty"`
	// ModelLightIntensity replaces the multiplier of the object's model light intensities.
	ModelLightIntensity *float32 `yaml:"modelLightIntensity,omitempty" schema:"minimum=0"`
	// GridMap replaces the 3D grid map file the object draws, a slash-separated path from the project root; "" removes it.
	GridMap *string `yaml:"gridMap,omitempty"`
	// GridMapColliders replaces the static colliders the object's grid map gets; "" removes them. Version 4.
	GridMapColliders *GridMapCollidersMode `yaml:"gridMapColliders,omitempty" schema:"enum=|boxes|mesh"`
	// Terrain replaces the terrain file the object draws.
	Terrain *string `yaml:"terrain,omitempty"`
	// Occluder replaces the object's 3D occluder definition.
	Occluder *OccluderDoc `yaml:"occluder,omitempty"`
	// CastShadow replaces the object's 3D shadow casting mode; "" restores the default ("on"). Version 4.
	CastShadow *CastShadowMode `yaml:"castShadow,omitempty" schema:"enum=|on|off|doubleSided|only"`
	// RayVisibility replaces the object's path-tracer ray visibility as a whole; an empty mapping makes every kind of ray see it. Version 4.
	RayVisibility *RayVisibilityDoc `yaml:"rayVisibility,omitempty"`
	// Holdout replaces whether the object cuts a hole in a path-traced image. Version 4.
	Holdout *bool `yaml:"holdout,omitempty"`
	// ShadowCatcher replaces whether the object only catches shadows in a path-traced image. Version 4.
	ShadowCatcher *bool `yaml:"shadowCatcher,omitempty"`
	// ReceiveShadow replaces whether this 3D object evaluates scene shadow maps. Version 4.
	ReceiveShadow *bool `yaml:"receiveShadow,omitempty"`
	// Layers replaces the object's 32-bit 3D render layer bitmask. Version 4.
	Layers *uint32 `yaml:"layers,omitempty"`
	// VisibilityRange replaces the object's 3D visibility range configuration. Version 4.
	VisibilityRange *VisibilityRangeDoc `yaml:"visibilityRange,omitempty"`
	// SkipOcclusion replaces whether the object skips software occlusion culling. Version 4.
	SkipOcclusion *bool `yaml:"skipOcclusion,omitempty"`
	// Deform replaces the object's ordered mesh deforms; an empty list removes them. Version 4.
	Deform *[]DeformDoc `yaml:"deform,omitempty"`
	// ExtraCullMargin replaces the object's extra frustum/occlusion cull margin. Version 4.
	ExtraCullMargin *float32 `yaml:"extraCullMargin,omitempty" schema:"minimum=0"`
	// FlipX replaces whether the sprite is mirrored horizontally.
	FlipX *bool `yaml:"flipX,omitempty"`
	// FlipY replaces whether the sprite is mirrored vertically.
	FlipY *bool `yaml:"flipY,omitempty"`
	// Alpha replaces the object's opacity, in [0, 1].
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// Modulate replaces the object's modulate hex color ("#rrggbb" or "#rrggbbaa"); "" clears it.
	Modulate *string `yaml:"modulate,omitempty"`
	// SelfModulate replaces the object's self-modulate hex color ("#rrggbb" or "#rrggbbaa"); "" clears it.
	SelfModulate *string `yaml:"selfModulate,omitempty"`
	// Visible replaces whether the object and its subtree are visible.
	Visible *bool `yaml:"visible,omitempty"`
	// VisibilityLayers replaces the object's named visibility layers (from game.yaml); an empty slice clears them to all viewports.
	VisibilityLayers *[]string `yaml:"visibilityLayers,omitempty,flow"`
	// Tint replaces the object's sprite tint color.
	Tint *string `yaml:"tint,omitempty"`
	// LightMask replaces the object's 32-bit 2D light mask; 0 marks an unlit object. Version 4.
	LightMask *uint32 `yaml:"lightMask,omitempty"`
	// ClipChildren replaces the object's child-clipping mode: "" or "disabled", "only", or "andDraw".
	ClipChildren *ClipChildrenMode `yaml:"clipChildren,omitempty" schema:"enum=|disabled|only|andDraw"`
	// CanvasGroup replaces the object's offscreen subtree compositing settings.
	CanvasGroup *CanvasGroupDoc `yaml:"canvasGroup,omitempty"`
	// BackBufferCopy replaces the object's mid-frame back-buffer copy settings.
	BackBufferCopy *BackBufferCopyDoc `yaml:"backBufferCopy,omitempty"`
	// Graphics2D replaces the object's retained 2D vector graphic definition.
	Graphics2D *Graphics2DDoc `yaml:"graphics2d,omitempty"`

	// Z replaces the object's draw order within its layer.
	Z *int `yaml:"z,omitempty"`
	// ZAsRelative replaces whether the object's effective Z is relative to its parent's effective Z.
	ZAsRelative *bool `yaml:"zAsRelative,omitempty"`
	// YSort replaces whether this object Y-sorts its child subtree.
	YSort *bool `yaml:"ySort,omitempty"`
	// YSortOrigin replaces the vertical baseline offset in layer points added to this object's world Y when Y-sorted.
	YSortOrigin *float32 `yaml:"ySortOrigin,omitempty"`
	// Sprite replaces the atlas frame the object draws.
	Sprite *SpriteRef `yaml:"sprite,omitempty"`
	// Material replaces the material resource file the object names, a slash-separated path from the project root.
	Material *string `yaml:"material,omitempty"`
	// LocalMaterial replaces whether the object clones its material file on Build.
	LocalMaterial *bool `yaml:"localMaterial,omitempty"`
	// MaterialOverlay replaces whether the object lays its material file's shading over its model's own materials instead of replacing them. Version 4.
	MaterialOverlay *bool `yaml:"materialOverlay,omitempty"`
	// ShaderParams replaces the object's whole per-object shader parameter values; an empty value clears them. Version 4.
	ShaderParams *ShaderParamsDoc `yaml:"shaderParams,omitempty"`
	// Particles replaces the particle emitter file and optional atlas the object runs.
	Particles *ParticlesRef `yaml:"particles,omitempty"`
	// Light replaces the 3D light attached to the object. Version 4.
	Light *LightDoc `yaml:"light,omitempty"`
	// Camera replaces the 3D camera attached to the object. Version 4.
	Camera *Camera3DDoc `yaml:"camera,omitempty"`
	// ReflectionProbe replaces the 3D reflection probe attached to the object. Version 4.
	ReflectionProbe *ReflectionProbeDoc `yaml:"reflectionProbe,omitempty"`
	// PlanarReflectionProbe replaces the 3D planar reflection probe attached to the object. Version 4.
	PlanarReflectionProbe *PlanarReflectionProbeDoc `yaml:"planarReflectionProbe,omitempty"`
	// LightProbeGrid replaces the 3D light probe grid attached to the object. Version 4.
	LightProbeGrid *LightProbeGridDoc `yaml:"lightProbeGrid,omitempty"`
	// FogVolume replaces the local 3D fog volume attached to the object. Version 4.
	FogVolume *FogVolumeDoc `yaml:"fogVolume,omitempty"`
	// SmokeDomain replaces the 3D smoke and fire simulation domain attached to the object. Version 4.
	SmokeDomain *SmokeDomainDoc `yaml:"smokeDomain,omitempty"`
	// LiquidDomain replaces the 3D FLIP/PIC liquid simulation domain attached to the object. Version 4.
	LiquidDomain *LiquidDomainDoc `yaml:"liquidDomain,omitempty"`
	// SoftBody3D replaces the 3D XPBD soft-body configuration attached to the object. Version 4.
	SoftBody3D *SoftBody3DDoc `yaml:"softBody3d,omitempty"`
	// CSG replaces the object's constructive-solid-geometry node.
	CSG *CSGDoc `yaml:"csg,omitempty"`
	// Skin replaces the object's automatic envelope skinning binding. Version 4.
	Skin *SkinDoc `yaml:"skin,omitempty"`
	// Sound replaces the sound emitter attached to the object.
	Sound *SoundEmitterDoc `yaml:"sound,omitempty"`
	// SoundZone replaces the audio bus zone attached to the object.
	SoundZone *SoundZoneDoc `yaml:"soundZone,omitempty"`
	// SoundPortal replaces the 3D acoustic portal attached to the object.
	SoundPortal *SoundPortalDoc `yaml:"soundPortal,omitempty"`
	// AcousticMaterial replaces the 3D acoustic material attached to the object.
	AcousticMaterial *AcousticMaterialDoc `yaml:"acousticMaterial,omitempty"`
	// Lightmap replaces the object's baked lightmap settings.
	Lightmap *LightmapDoc `yaml:"lightmap,omitempty"`
	// Decal replaces the decal the object projects.
	Decal *DecalDoc `yaml:"decal,omitempty"`
	// Fur replaces the strands scattered over the object's mesh or model.
	Fur *FurDoc `yaml:"fur,omitempty"`
	// Particles3D replaces the 3D particle emitter attached to the object.
	Particles3D *Particles3DRef `yaml:"particles3d,omitempty"`
	// Label3D replaces the world-space text the object draws.
	Label3D *Label3DDoc `yaml:"label3d,omitempty"`
	// Sprite3D replaces the billboard sprite the object draws.
	Sprite3D *Sprite3DDoc `yaml:"sprite3d,omitempty"`
	// Path3D replaces the 3D curve path attached to the object.
	Path3D *Path3DDoc `yaml:"path3d,omitempty"`
	// Script replaces the gameplay script attached to the object.
	Script *ScriptDoc `yaml:"script,omitempty"`
	// Components replaces the object's components key by key, keeping the others.
	Components map[string]any `yaml:"components,omitempty"`
	// Properties replaces the object's custom properties key by key, keeping the others.
	Properties map[string]any `yaml:"properties,omitempty"`
	// Parameters replaces per-instance values for an object's nested scene.
	Parameters map[string]any `yaml:"parameters,omitempty"`
	// AlwaysLoaded replaces whether the object stays always loaded in a partitioned scene.
	AlwaysLoaded *bool `yaml:"alwaysLoaded,omitempty"`
	// Grid replaces the named partition grid the object belongs to.
	Grid *string `yaml:"grid,omitempty"`
	// DataLayers replaces the data layers the object belongs to when non-nil.
	DataLayers []string `yaml:"dataLayers,omitempty"`
}

// EffectiveScaleX returns ScaleX, defaulting to 1 when nil.
func (o *ObjectDoc) EffectiveScaleX() float32 {
	if o == nil || o.ScaleX == nil {
		return 1
	}
	return *o.ScaleX
}

// EffectiveScaleY returns ScaleY, defaulting to 1 when nil.
func (o *ObjectDoc) EffectiveScaleY() float32 {
	if o == nil || o.ScaleY == nil {
		return 1
	}
	return *o.ScaleY
}

// EffectiveScaleZ returns ScaleZ, defaulting to 1 when nil.
func (o *ObjectDoc) EffectiveScaleZ() float32 {
	if o == nil || o.ScaleZ == nil {
		return 1
	}
	return *o.ScaleZ
}

// LocalTransform returns the object's 2D transform relative to its parent (or to its layer for a top-level object): translate by (X, Y), rotate by Rotation, skew by (SkewX, SkewY), then scale by (ScaleX, ScaleY), clamped to Limits when present. OriginX, OriginY and the flips place a sprite inside this space and are not part of it.
func (o *ObjectDoc) LocalTransform() math2d.Affine {
	if o == nil {
		return math2d.Identity()
	}
	x, y, rot, sx, sy := o.clampedTransform2D()
	if o.SkewX == 0 && o.SkewY == 0 {
		return math2d.TRS(math2d.Vec2{X: x, Y: y}, rot, math2d.Vec2{X: sx, Y: sy})
	}
	return math2d.TRSSkew(
		math2d.Vec2{X: x, Y: y},
		rot,
		math2d.Vec2{X: sx, Y: sy},
		math2d.Vec2{X: o.SkewX, Y: o.SkewY},
	)
}

// EffectiveAlpha returns Alpha, defaulting to 1 when nil.
func (o *ObjectDoc) EffectiveAlpha() float32 {
	if o == nil || o.Alpha == nil {
		return 1
	}
	return *o.Alpha
}

// IsVisible reports whether the object is visible, defaulting to true when Visible is nil.
func (o *ObjectDoc) IsVisible() bool {
	return o == nil || o.Visible == nil || *o.Visible
}

// EffectiveCastShadow returns CastShadow, defaulting empty to CastShadowOn.
func (o *ObjectDoc) EffectiveCastShadow() CastShadowMode {
	if o == nil || o.CastShadow == "" {
		return CastShadowOn
	}
	return o.CastShadow
}

// EffectiveReceiveShadow reports whether the 3D object receives cast shadows, defaulting to true when ReceiveShadow is nil.
func (o *ObjectDoc) EffectiveReceiveShadow() bool {
	return o == nil || o.ReceiveShadow == nil || *o.ReceiveShadow
}

// EffectiveClipChildren returns ClipChildren, defaulting empty to ClipChildrenDisabled.
func (o *ObjectDoc) EffectiveClipChildren() ClipChildrenMode {
	if o == nil || o.ClipChildren == "" {
		return ClipChildrenDisabled
	}
	return o.ClipChildren
}

// EffectiveTint returns Tint parsed as a core.Color, or 0 (untinted) when empty or invalid.
func (o *ObjectDoc) EffectiveTint() core.Color {
	if o == nil || o.Tint == "" {
		return 0
	}
	c, err := csscolor.Parse(o.Tint)
	if err != nil {
		return 0
	}
	return c
}

// EffectiveModulate returns Modulate parsed as a core.Color, or opaque white when empty or invalid.
func (o *ObjectDoc) EffectiveModulate() core.Color {
	if o == nil {
		return opaqueWhite
	}
	return parseColorOrWhite(o.Modulate)
}

// EffectiveSelfModulate returns SelfModulate parsed as a core.Color, or opaque white when empty or invalid.
func (o *ObjectDoc) EffectiveSelfModulate() core.Color {
	if o == nil {
		return opaqueWhite
	}
	return parseColorOrWhite(o.SelfModulate)
}

// SpriteRef identifies one frame inside a named sprite.Atlas.
type SpriteRef struct {
	// Atlas names the sprite.Atlas an AssetResolver looks up.
	Atlas string `yaml:"atlas" schema:"required,minLength=1"`
	// Frame names the frame inside the atlas.
	Frame string `yaml:"frame" schema:"required,minLength=1"`
	// IgnorePivot draws the sprite about the object's originX and originY even when both are 0, rather than about the frame's pivot. Version 4.
	IgnorePivot bool `yaml:"ignorePivot,omitempty"`
}

// SpriteOrigin returns the point of frame, in points of its untrimmed picture, that o's sprite draws at the object's position: (OriginX, OriginY) when either is non-zero or the sprite sets IgnorePivot, and otherwise the frame's pivot, so an animation whose frames carry different pivots keeps each pivot in place.
func (o *ObjectDoc) SpriteOrigin(frame sprite.Frame) (x, y float32) {
	if o.OriginX != 0 || o.OriginY != 0 || (o.Sprite != nil && o.Sprite.IgnorePivot) {
		return o.OriginX, o.OriginY
	}
	return frame.PivotX, frame.PivotY
}

// GridMapCollidersMode selects the static colliders a grid map object gets when the scene's 3D physics is built (ObjectDoc.GridMapColliders).
type GridMapCollidersMode string

const (
	// GridMapCollidersBoxes adds the merged static box bodies world3d.GridMap.AddCollidersToWorld makes from the tiles' collider boxes.
	GridMapCollidersBoxes GridMapCollidersMode = "boxes"
	// GridMapCollidersMesh adds one static triangle mesh of the tiles' drawn meshes.
	GridMapCollidersMesh GridMapCollidersMode = "mesh"
)

// OccluderMode selects the geometry a 3D object contributes to a render3d.OcclusionBuffer (OccluderDoc.Mode).
type OccluderMode string

const (
	// OccluderModel uses the object's own 3D geometry (Mesh primitive or glTF Model) as an occluder.
	OccluderModel OccluderMode = "model"
	// OccluderBox uses an explicit local-space solid box (Center, Size) transformed by the object's world matrix as an occluder.
	OccluderBox OccluderMode = "box"
	// OccluderMesh uses occlusion-only geometry from a glTF node or model (OccluderDoc.Node, OccluderDoc.Model) that the renderer never draws, such as a low-polygon proxy kept inside a detailed visible mesh. Version 4.
	OccluderMesh OccluderMode = "mesh"
)

// OccluderDoc marks a 3D object as an occluder that hides objects behind it in render3d.OcclusionBuffer (ObjectDoc.Occluder). Version 2.
type OccluderDoc struct {
	// Mode selects the occluder geometry: "model" (the object's own Mesh or Model), "box" (an explicit local-space solid box) or "mesh" (occlusion-only geometry from Model or Node, never drawn; version 4).
	Mode OccluderMode `yaml:"mode" schema:"required,enum=model|box|mesh"`
	// Model is the optional slash-separated path from the project root to the .gltf, .glb, .obj or .stl file a "mesh" occluder takes its geometry from, placed in the object's local space as the file's nodes place it; "" takes it from the object's own Model, which then requires Node. Only valid when Mode is "mesh". Version 4.
	Model string `yaml:"model,omitempty"`
	// Node names the glTF node of Model (or of the object's own Model) whose triangles, with those of its descendants, a "mesh" occluder uses; "" uses every node of Model's scene. A node of the object's own model is placed relative to the geometry the object draws and is never drawn itself. Only valid when Mode is "mesh". Version 4.
	Node string `yaml:"node,omitempty"`
	// Center is the optional local-space center [x, y, z] of a "box" occluder; nil centers it at the object's origin. Only valid when Mode is "box".
	Center *[3]float32 `yaml:"center,omitempty,flow"`
	// Size is the optional local-space dimensions [width, height, depth] of a "box" occluder; nil defaults to [1, 1, 1], scaled by the object's transform. When set, every axis must be positive. Only valid when Mode is "box".
	Size *[3]float32 `yaml:"size,omitempty,flow"`
	// DoubleSided rasterizes both front and back faces of a "model" or "mesh" occluder when true.
	DoubleSided bool `yaml:"doubleSided,omitempty"`
}

// EffectiveCenter returns Center, defaulting to [0, 0, 0] when nil.
func (o *OccluderDoc) EffectiveCenter() [3]float32 {
	if o == nil || o.Center == nil {
		return [3]float32{}
	}
	return *o.Center
}

// EffectiveSize returns Size, defaulting to [1, 1, 1] when nil or all zero.
func (o *OccluderDoc) EffectiveSize() [3]float32 {
	if o == nil || o.Size == nil || *o.Size == ([3]float32{}) {
		return [3]float32{1, 1, 1}
	}
	return *o.Size
}

// LocalBounds returns the local-space min and max corners of a "box" occluder.
func (o *OccluderDoc) LocalBounds() (lo, hi [3]float32) {
	if o == nil {
		return lo, hi
	}
	sz := o.EffectiveSize()
	hx, hy, hz := sz[0]*0.5, sz[1]*0.5, sz[2]*0.5
	c := o.EffectiveCenter()
	return [3]float32{c[0] - hx, c[1] - hy, c[2] - hz}, [3]float32{c[0] + hx, c[1] + hy, c[2] + hz}
}

// ParticlesCollisionRef opts a 2D particle emitter or effect object in to colliding with scene obstacles such as a tilemap layer's solid tiles.
type ParticlesCollisionRef struct {
	// Tilemap names a layer in the scene whose tilemap solid tiles particles collide against.
	Tilemap string `yaml:"tilemap,omitempty"`
}

// ParticlesRef binds an object to a versioned 2D particle emitter YAML file (particles.Config) or a versioned effect file (particles.Effect), with an optional sprite atlas for its frameNames and, for an effect, parameter values set per object.
type ParticlesRef struct {
	// File is the slash-separated path from the project root to a particle emitter YAML file, such as "fx/fire.particles.yaml". Exactly one of File and Effect is set.
	File string `yaml:"file,omitempty"`
	// Effect is the slash-separated path from the project root to a particle effect YAML file, such as "fx/explosion.effect.yaml". Exactly one of File and Effect is set.
	Effect string `yaml:"effect,omitempty"`
	// Atlas optionally names the sprite.Atlas an AssetResolver looks up to resolve the emitter's or effect's frameNames.
	Atlas string `yaml:"atlas,omitempty"`
	// Params sets the effect's declared parameters for this object, keyed by parameter name; a value is a number, a quoted color such as "#rrggbb" or "#rrggbbaa", or a list of two numbers. It is only valid with Effect.
	Params map[string]any `yaml:"params,omitempty"`
	// Autostart starts emitting as soon as the scene is built; omitted defaults to true.
	Autostart *bool `yaml:"autostart,omitempty"`
	// OnFinished optionally selects what BuiltScene does when a finite effect or stopped emitter completes: "", "none", "disable", "hide" or "destroy".
	OnFinished string `yaml:"onFinished,omitempty" schema:"enum=none|disable|hide|destroy"`
	// Collision optionally binds the emitter (or 2D emitters in the effect) to scene colliders such as a tilemap layer's solid tiles.
	Collision *ParticlesCollisionRef `yaml:"collision,omitempty"`
	// Attach optionally attaches this 2D particle emitter or effect to a named bone of a skeletal object.
	Attach *ParticlesAttach2D `yaml:"attach,omitempty"`
	// Follow selects which transform components the attached emitter inherits from its target bone (default position: true, rotation: true, scale: false).
	Follow *ParticlesFollowDoc `yaml:"follow,omitempty"`
}

// EffectiveAutostart reports whether p should start emitting when built (true when Autostart is nil).
func (p *ParticlesRef) EffectiveAutostart() bool {
	if p == nil || p.Autostart == nil {
		return true
	}
	return *p.Autostart
}

func validParticlesOnFinished(v string) bool {
	switch v {
	case "", "none", "disable", "hide", "destroy":
		return true
	default:
		return false
	}
}

// MaxObjectDepth is how many levels of objects a layer may nest: a top-level object is at depth 1, its children at depth 2, and so on. Validate refuses a deeper tree.
const MaxObjectDepth = 64

// WalkObjects calls fn for every object in objs and its descendants, depth first with each parent before its children and siblings in document order. parent is nil for an object in objs. The walk stops when fn returns false, and WalkObjects reports whether it visited every object.
func WalkObjects(objs []ObjectDoc, fn func(o, parent *ObjectDoc) bool) bool {
	return walkObjects(objs, nil, fn)
}

func walkObjects(objs []ObjectDoc, parent *ObjectDoc, fn func(o, parent *ObjectDoc) bool) bool {
	for i := range objs {
		o := &objs[i]
		if !fn(o, parent) {
			return false
		}
		if !walkObjects(o.Children, o, fn) {
			return false
		}
	}
	return true
}

// CheckObjectTree checks the shape of the tree rooted at o, taking o as a top-level object: nesting no deeper than MaxObjectDepth levels. Validate makes the same check for every layer of a scene; CheckObjectTree lets a caller such as an editor refuse a too-deep tree before it reaches a document. It does not check IDs or field values.
func CheckObjectTree(o *ObjectDoc) error {
	return checkObjectTree(o, 1)
}

func checkObjectTree(o *ObjectDoc, depth int) error {
	if depth > MaxObjectDepth {
		return fmt.Errorf("sceneformat: object %q nests deeper than %d levels", o.ID, MaxObjectDepth)
	}
	for i := range o.Children {
		if err := checkObjectTree(&o.Children[i], depth+1); err != nil {
			return err
		}
	}
	return nil
}

// Bool returns a pointer to v for optional YAML boolean fields such as LayerDoc.Visible.
func Bool(v bool) *bool { return &v }

// Int returns a pointer to v for optional YAML integer fields such as ObjectOverride.Z and LayerOverride.Order.
func Int(v int) *int { return &v }

// Uint32 returns a pointer to v for optional YAML uint32 bitmask fields such as LayerDoc.LightMask and ObjectDoc.LightMask.
func Uint32(v uint32) *uint32 { return &v }

// String returns a pointer to v for optional YAML string fields such as ObjectOverride.Name.
func String(v string) *string { return &v }

// Float32 returns a pointer to v for optional YAML float fields such as ScaleX, ScaleY, Alpha and Zoom.
func Float32(v float32) *float32 { return &v }

// Parse decodes a YAML scene document and validates it. Unknown YAML fields and trailing YAML documents are rejected. Component payloads are not checked against any registry; use ParseWith to check them.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it, and wrap the *FieldError Validate returned for a document that decodes but breaks the schema; a caller that read data from a file names it with loaderr.WithFile, or with ParseOptions.File.
func Parse(data []byte) (*SceneDoc, error) {
	return ParseWith(data, ParseOptions{})
}

// ParseOptions configures ParseWith.
type ParseOptions struct {
	// File names the source in errors, such as "scenes/level1.scene.yaml": the File of a *ComponentError or of a *loaderr.Error. Empty leaves it unnamed.
	File string
	// Components, when non-nil, checks every object's components against the registered types: an unregistered type, a misspelled or unknown field, a value of the wrong kind or out of range fails the load with a *ComponentError carrying File, Line and Column. It also checks the scene's connections, unless the scene instances or inherits other scene files whose objects they may name: an event or handler no component of its object declares, and an argument the handler has no param for or of the wrong kind or out of range, fail the load with a *ConnectionError carrying File, Line and Column.
	Components *ComponentRegistry
	// PhysicsLayers, when non-nil, validates every named collision layer and mask in built-in physics components (collider2d, trigger2d, body3d, collider3d, trigger3d, ragdoll3d) against the table. An unknown or misspelled layer name fails the load with a *loaderr.Error carrying File and 1-based Line and Column.
	PhysicsLayers *PhysicsLayerTable
	// VisibilityLayers, when non-nil, validates every named visibility layer in layers, layerOverrides, objects, and overrides against the table. An unknown or misspelled layer name fails the load with a *loaderr.Error carrying File and 1-based Line and Column.
	VisibilityLayers *VisibilityLayerTable
	// Vars, when non-nil, type-checks connection When conditions, expression-valued Args, and built-in game vars.set/vars.add handlers against the declared variables in Vars, reporting unknown names or type mismatches as a *ConnectionError carrying File, Line and Column.
	Vars *flow.VarsDoc
	// Funcs supplies optional custom function signatures (such as has_item) accepted when type-checking connection When conditions and expression-valued Args against Vars.
	Funcs map[string]expr.Func
}

// ParseWith is Parse with a source name for errors and an optional component registry. Defaults of unset component fields are not written into the document, so saving it again changes nothing; read them with ComponentRegistry.Resolve.
func ParseWith(data []byte, opts ParseOptions) (*SceneDoc, error) {
	doc, err := parse(data, opts.Components, opts.PhysicsLayers, opts.VisibilityLayers, opts.Vars, opts.Funcs)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.File = opts.File
			return nil, ce
		}
		var cne *ConnectionError
		if errors.As(err, &cne) {
			cne.File = opts.File
			return nil, cne
		}
		return nil, loaderr.Locate(fieldError(err, data), opts.File, data, sceneFix(data))
	}
	return doc, nil
}

// sceneFix points callers at the published schema for a document's declared version.
func sceneFix(data []byte) string {
	var header struct {
		Version int `yaml:"version"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&header) == nil && header.Version >= MinVersion && header.Version <= CurrentVersion {
		return fmt.Sprintf("correct the scene document to match its version's schema at %s", SchemaURLFor(header.Version))
	}
	return "correct the scene document to match its version's schema; see https://nsgo.games/docs/scene/"
}

// LocateError turns a *FieldError (such as one returned by Validate or Resolve) into a *loaderr.Error pointing at file and the 1-based line and column in data. Errors without a *FieldError are returned with file attached via loaderr.WithFile.
func LocateError(err error, file string, data []byte) error {
	if err == nil {
		return nil
	}
	return loaderr.Locate(fieldError(err, data), file, data, sceneFix(data))
}

// fieldError returns err as a *loaderr.Error about the field a *FieldError in its chain names, which wraps err, or err itself when it holds no FieldError.
func fieldError(err error, data []byte) error {
	var fe *FieldError
	if !errors.As(err, &fe) {
		return err
	}
	return &loaderr.Error{Field: fieldPath(data, fe.Path), Problem: fe.Error(), Fix: sceneFix(data), Err: err}
}

// fieldPath writes steps, a FieldError's path, as loaderr.Path writes it: a step into a sequence of data is an index, any other a key. A step past what data holds is an index when it is a decimal number.
func fieldPath(data []byte, steps []string) string {
	var root yaml.Node
	n := &root
	if yaml.Unmarshal(data, &root) != nil {
		n = nil
	} else if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	parts := make([]any, 0, len(steps))
	for _, step := range steps {
		for n != nil && n.Kind == yaml.AliasNode {
			n = n.Alias
		}
		var next *yaml.Node
		switch {
		case n != nil && n.Kind == yaml.MappingNode:
			parts = append(parts, step)
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == step {
					next = n.Content[i+1]
					break
				}
			}
		default:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || (n != nil && n.Kind != yaml.SequenceNode) {
				parts = append(parts, step)
				break
			}
			parts = append(parts, i)
			if n != nil && i < len(n.Content) {
				next = n.Content[i]
			}
		}
		n = next
	}
	return loaderr.Path(parts...)
}

func parse(data []byte, reg *ComponentRegistry, layers *PhysicsLayerTable, visLayers *VisibilityLayerTable, vars *flow.VarsDoc, funcs map[string]expr.Func) (*SceneDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("sceneformat: empty scene document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var doc SceneDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("sceneformat: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{Line: trailingDocumentLine(data), Problem: "sceneformat: unexpected trailing YAML document", Fix: "keep one scene per file; remove the --- and the document after it"}
		}
		return nil, fmt.Errorf("sceneformat: decode: %w", err)
	}
	objectIDs, err := validateDocWithIDs(&doc, reg)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	haveRoot := false
	loadRoot := func() error {
		if haveRoot {
			return nil
		}
		if err := yaml.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("sceneformat: decode: %w", err)
		}
		haveRoot = true
		return nil
	}
	if reg != nil {
		if err := validateComponentsWithIDs(&doc, reg, objectIDs); err != nil {
			if loadErr := loadRoot(); loadErr == nil {
				if nodeErr := checkComponentNodes(&root, &doc, reg); nodeErr != nil {
					return nil, nodeErr
				}
			}
			return nil, err
		}
		if _, ok := reg.Lookup(Ragdoll3DComponentName); !doc.RefersToScenes() && ok {
			if diags := CheckRagdoll3DNodes(nil, &doc, false); len(diags) > 0 {
				if loadErr := loadRoot(); loadErr == nil {
					if located := CheckRagdoll3DNodes(&root, &doc, false); len(located) > 0 {
						diags = located
					}
				}
				d := diags[0]
				return nil, &loaderr.Error{Line: d.Line, Column: d.Column, Field: d.Field, Problem: d.Message}
			}
		}
		// The objects of instanced and inherited scenes are not in this file, so their connections are checked once Resolve has merged them (Connect, ValidateConnections).
		if !doc.RefersToScenes() {
			if _, err := bindConnectionsWith(&doc, reg, ConnectOptions{VarsDoc: vars, Funcs: funcs}); err != nil {
				if loadErr := loadRoot(); loadErr == nil {
					locateConnectionError(&root, err)
				}
				return nil, err
			}
		}
	} else if vars != nil && !doc.RefersToScenes() {
		if err := validateConnectionRules(&doc, vars, funcs); err != nil {
			if errRoot := loadRoot(); errRoot == nil {
				locateConnectionError(&root, err)
			}
			return nil, err
		}
	}
	if layers != nil {
		if err := ValidatePhysicsLayers(&doc, layers); err != nil {
			if loadErr := loadRoot(); loadErr == nil {
				if nodeErr := checkPhysicsLayerNodes(&root, &doc, layers); nodeErr != nil {
					return nil, nodeErr
				}
			}
			return nil, err
		}
	}
	if visLayers != nil {
		if err := ValidateVisibilityLayers(&doc, visLayers); err != nil {
			if loadErr := loadRoot(); loadErr == nil {
				if nodeErr := checkVisibilityLayerNodes(&root, &doc, visLayers); nodeErr != nil {
					return nil, nodeErr
				}
			}
			return nil, err
		}
	}
	yamlzero.Normalize(&doc)
	return &doc, nil
}

// trailingDocumentLine returns the 1-based line of the first "---" document marker in data that follows content, which starts a second document, or 0 when there is none.
func trailingDocumentLine(data []byte) int {
	sawContent := false
	for i, line := range bytes.Split(data, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(line, []byte("---")); ok && (len(rest) == 0 || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\r') {
			if sawContent {
				return i + 1
			}
			continue
		}
		if t := bytes.TrimSpace(line); len(t) > 0 && t[0] != '#' {
			sawContent = true
		}
	}
	return 0
}

// Encode validates doc and serializes it as deterministic 2-space YAML, starting with the line SchemaCommentFor returns for its version. A whole-number float in a custom property (ObjectDoc.Properties) is written with a decimal point, such as 2.0, so that it reads back as a float and not an int.
func Encode(doc *SceneDoc) ([]byte, error) {
	if err := Validate(doc); err != nil {
		return nil, err
	}
	totalObjs, _, _ := countDocObjects(doc)
	var buf bytes.Buffer
	if est := totalObjs*384 + 256; est > 0 {
		buf.Grow(est)
	}
	buf.WriteString(SchemaCommentFor(doc.Version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(canonicalGroups(canonicalComponents(canonicalTilemaps(floatKinds(yamlzero.Clean(doc)))))); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("sceneformat: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("sceneformat: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// canonicalTilemaps returns doc, which validates, for encoding with every row of its layered grids written as FormatTileRow writes it, so that a row a person aligned with extra spaces or wrote with its flip letters in another order is saved in one form. doc is not changed: when no tilemap has tile layers, doc is returned unchanged.
func canonicalTilemaps(doc *SceneDoc) *SceneDoc {
	changed := false
	var tilemaps map[string]*TilemapDoc
	for name, tm := range doc.Tilemaps {
		if tm != nil && len(tm.TileLayers) > 0 {
			if !changed {
				tilemaps = make(map[string]*TilemapDoc, len(doc.Tilemaps))
				for k, v := range doc.Tilemaps {
					tilemaps[k] = v
				}
				changed = true
			}
			tilemaps[name] = canonicalTilemap(tm)
		}
	}
	var layerOverrides map[string]LayerOverride
	for name, lo := range doc.LayerOverrides {
		if lo.Tilemap != nil && len(lo.Tilemap.TileLayers) > 0 {
			if layerOverrides == nil {
				layerOverrides = make(map[string]LayerOverride, len(doc.LayerOverrides))
				for k, v := range doc.LayerOverrides {
					layerOverrides[k] = v
				}
				changed = true
			}
			lo.Tilemap = canonicalTilemap(lo.Tilemap)
			layerOverrides[name] = lo
		}
	}
	var layers []LayerDoc
	for i := range doc.Layers {
		if doc.Layers[i].Tilemap != nil && len(doc.Layers[i].Tilemap.TileLayers) > 0 {
			if layers == nil {
				layers = make([]LayerDoc, len(doc.Layers))
				copy(layers, doc.Layers)
				changed = true
			}
			layers[i].Tilemap = canonicalTilemap(doc.Layers[i].Tilemap)
		}
	}
	if !changed {
		return doc
	}
	out := *doc
	if tilemaps != nil {
		out.Tilemaps = tilemaps
	}
	if layerOverrides != nil {
		out.LayerOverrides = layerOverrides
	}
	if layers != nil {
		out.Layers = layers
	}
	return &out
}

// canonicalTilemap returns tm with its tile layers' rows in canonical form, or tm itself when it has no tile layers.
func canonicalTilemap(tm *TilemapDoc) *TilemapDoc {
	if tm == nil || len(tm.TileLayers) == 0 {
		return tm
	}
	out := *tm
	out.TileLayers = make([]TileLayerDoc, len(tm.TileLayers))
	for i, l := range tm.TileLayers {
		rows := make([]string, len(l.Rows))
		for r, row := range l.Rows {
			// Validate has parsed every row, so this cannot fail.
			cells, _ := ParseTileRowCells(row)
			rows[r] = FormatTileRowCells(cells)
		}
		l.Rows = rows
		out.TileLayers[i] = l
	}
	return &out
}

// FieldError is the error Validate returns: what is wrong with a scene document and which field it is about, so a tool such as `game check` can point at the line that holds it.
type FieldError struct {
	// Path leads from the document's root to the field, one mapping key or decimal sequence index per step, such as ["layers", "2", "objects", "0", "alpha"]. It is empty when the error is about the whole document. A step may name a field the document leaves out, such as a required tileWidth, in which case the nearest written field is the one to point at.
	Path []string
	// Err is the error itself; FieldError's message is Err's.
	Err error
}

// Error returns Err's message.
func (e *FieldError) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e *FieldError) Unwrap() error { return e.Err }

var (
	smallItoaOnce  sync.Once
	smallItoaTable [1024]string
)

func initSmallItoa() {
	var buf [3004]byte
	pos := 0
	for i := 100; i < len(smallItoaTable); i++ {
		next := strconv.AppendInt(buf[pos:pos], int64(i), 10)
		pos += len(next)
	}
	all := string(buf[:pos])
	off := 0
	for i := 100; i < len(smallItoaTable); i++ {
		n := 3
		if i >= 1000 {
			n = 4
		}
		smallItoaTable[i] = all[off : off+n]
		off += n
	}
}

func smallItoa(i int) string {
	if uint(i) < 100 {
		return strconv.Itoa(i)
	}
	if uint(i) < uint(len(smallItoaTable)) {
		smallItoaOnce.Do(initSmallItoa)
		return smallItoaTable[i]
	}
	return strconv.Itoa(i)
}

func countObjectsRec(objs []ObjectDoc) (total, sprites, childRefs int) {
	total = len(objs)
	for i := range objs {
		o := &objs[i]
		if o.Sprite != nil {
			sprites++
		}
		if len(o.Children) > 0 {
			childRefs += len(o.Children)
			ct, cs, cc := countObjectsRec(o.Children)
			total += ct
			sprites += cs
			childRefs += cc
		}
	}
	return total, sprites, childRefs
}

func countDocObjects(doc *SceneDoc) (total, sprites, childRefs int) {
	for i := range doc.Layers {
		ct, cs, cc := countObjectsRec(doc.Layers[i].Objects)
		total += ct
		sprites += cs
		childRefs += cc
	}
	return total, sprites, childRefs
}

// fieldErr returns a FieldError at path with a formatted message.
func fieldErr(path []string, format string, args ...any) error {
	return &FieldError{Path: slices.Clone(path), Err: fmt.Errorf(format, args...)}
}

// at returns base followed by steps, in a slice of its own so that paths built from one base never share storage.
func at(base []string, steps ...string) []string {
	p := make([]string, 0, len(base)+len(steps))
	p = append(p, base...)
	return append(p, steps...)
}

// Validate checks that doc conforms to the schema rules of its version. It checks a scene's references to other scene files only for their form; Resolve loads them and validates the result. Every error it returns is a *FieldError naming the field at fault. When several fields are wrong it reports the first in document order, taking the entries of Tilemaps in key order.
func Validate(doc *SceneDoc) error {
	_, err := validateDocWithIDs(doc, nil)
	return err
}

func validateDocWithIDs(doc *SceneDoc, reg *ComponentRegistry) (map[string]struct{}, error) {
	if doc == nil {
		return nil, fieldErr(nil, "sceneformat: nil scene document")
	}
	if doc.Version < MinVersion || doc.Version > CurrentVersion {
		return nil, fieldErr([]string{"version"}, "sceneformat: unsupported version %d (want %d to %d)", doc.Version, MinVersion, CurrentVersion)
	}
	if err := validateSceneParametersWithRegistry(doc, reg); err != nil {
		return nil, err
	}
	if doc.UID != "" && !resource.ValidUID(doc.UID) {
		return nil, fieldErr([]string{"uid"}, "sceneformat: uid %q must be %d characters of 0-9 and a-z without i, l, o and u", doc.UID, resource.UIDLength)
	}
	if err := validateSceneRefs(doc); err != nil {
		return nil, err
	}
	if doc.NavMesh != "" && !validFilePath(doc.NavMesh) {
		return nil, fieldErr([]string{"navMesh"}, "sceneformat: navMesh %q must be a slash-separated path relative to the project root", doc.NavMesh)
	}
	if doc.Lightmaps != "" && !validFilePath(doc.Lightmaps) {
		return nil, fieldErr([]string{"lightmaps"}, "sceneformat: lightmaps %q must be a slash-separated path relative to the project root", doc.Lightmaps)
	}
	if !isFinite(doc.VirtualWidth) || !isFinite(doc.VirtualHeight) || doc.VirtualWidth < 0 || doc.VirtualHeight < 0 {
		field := "virtualHeight"
		if !isFinite(doc.VirtualWidth) || doc.VirtualWidth < 0 {
			field = "virtualWidth"
		}
		return nil, fieldErr([]string{field}, "sceneformat: virtual size (%v, %v) must be finite and non-negative", doc.VirtualWidth, doc.VirtualHeight)
	}
	if (doc.VirtualWidth == 0) != (doc.VirtualHeight == 0) {
		// Point at the size that is written: the one left out has no line.
		field := "virtualWidth"
		if doc.VirtualWidth == 0 {
			field = "virtualHeight"
		}
		return nil, fieldErr([]string{field}, "sceneformat: virtualWidth (%v) and virtualHeight (%v) must both be positive or both be 0", doc.VirtualWidth, doc.VirtualHeight)
	}
	if doc.SoundZoneDefaultBus != "" && strings.TrimSpace(doc.SoundZoneDefaultBus) != doc.SoundZoneDefaultBus {
		return nil, fieldErr([]string{"soundZoneDefaultBus"}, "sceneformat: soundZoneDefaultBus %q must not be blank or start or end with spaces", doc.SoundZoneDefaultBus)
	}
	if doc.BackgroundColor != "" {
		if _, err := csscolor.Parse(doc.BackgroundColor); err != nil {
			return nil, fieldErr([]string{"backgroundColor"}, "sceneformat: backgroundColor %q: %w", doc.BackgroundColor, err)
		}
	}
	if doc.AmbientColor != "" {
		if _, err := csscolor.Parse(doc.AmbientColor); err != nil {
			return nil, fieldErr([]string{"ambientColor"}, "sceneformat: ambientColor %q: %w", doc.AmbientColor, err)
		}
	}
	if doc.Lighting2D != nil {
		if err := validateLighting2D(doc.Lighting2D); err != nil {
			return nil, err
		}
	}
	if doc.Modulate != "" {
		if _, err := parseHexColor(doc.Modulate); err != nil {
			return nil, fieldErr([]string{"modulate"}, "sceneformat: modulate %w", err)
		}
	}
	if doc.Camera != nil {
		if err := validateCamera(doc.Camera); err != nil {
			return nil, err
		}
	}
	if err := validateEnvironment(doc.Version, doc.Environment); err != nil {
		return nil, err
	}
	if doc.Render != nil {
		if err := validateRender(doc.Render); err != nil {
			return nil, err
		}
	}
	if doc.Physics3D != nil {
		if err := validatePhysics3D(doc.Physics3D); err != nil {
			return nil, err
		}
	}
	if len(doc.Tilemaps) > 0 {
		for _, name := range slices.Sorted(maps.Keys(doc.Tilemaps)) {
			if name == "" {
				return nil, fieldErr([]string{"tilemaps"}, "sceneformat: tilemaps contains an empty key")
			}
			if err := validateTilemap(doc.Version, []string{"tilemaps", name}, fmt.Sprintf("tilemap %q", name), doc.Tilemaps[name], false, nil, false); err != nil {
				return nil, err
			}
		}
	}
	if err := validatePartitionDoc(doc.Partition); err != nil {
		return nil, err
	}
	dataLayerNames, err := validateDataLayersDoc(doc.DataLayers, doc.Inherits == "")
	if err != nil {
		return nil, err
	}
	gridNames := partitionGridNames(doc.Partition)

	totalObjs, _, _ := countDocObjects(doc)
	var layerNames map[string]struct{}
	if len(doc.Layers) > 1 {
		layerNames = make(map[string]struct{}, len(doc.Layers))
	}
	objectIDs := make(map[string]struct{}, totalObjs)
	currentCameraID := ""
	var seen validateSeen
	var pathBuf [32]string
	for i := range doc.Layers {
		l := &doc.Layers[i]
		lp := append(pathBuf[:0], "layers", smallItoa(i))
		if l.Name == "" {
			return nil, fieldErr(at(lp, "name"), "sceneformat: layer %d has an empty name", i)
		}
		if layerNames != nil {
			if _, dup := layerNames[l.Name]; dup {
				return nil, fieldErr(at(lp, "name"), "sceneformat: duplicate layer name %q", l.Name)
			}
			layerNames[l.Name] = struct{}{}
		}

		switch l.Space {
		case "", SpaceWorld, SpaceScreen:
		default:
			return nil, fieldErr(at(lp, "space"), "sceneformat: layer %q has invalid space %q (want %q or %q)", l.Name, l.Space, SpaceWorld, SpaceScreen)
		}
		if l.ParallaxX != nil || l.ParallaxY != nil || l.RepeatX || l.RepeatY || l.RepeatWidth != 0 || l.RepeatHeight != 0 {
			if err := validateLayerParallax(doc.Version, lp, fmt.Sprintf("layer %q", l.Name), l.ParallaxX, l.ParallaxY, l.RepeatX, l.RepeatY, l.RepeatWidth, l.RepeatHeight); err != nil {
				return nil, err
			}
		}
		if l.LimitBeginX != nil || l.LimitBeginY != nil || l.LimitEndX != nil || l.LimitEndY != nil || l.FollowViewportScale != 0 {
			if err := validateLayerCameraControls(lp, fmt.Sprintf("layer %q", l.Name), l.LimitBeginX, l.LimitBeginY, l.LimitEndX, l.LimitEndY, l.FollowViewportScale); err != nil {
				return nil, err
			}
		}
		if l.Tint != "" || l.Opacity != nil || l.AutoscrollX != 0 || l.AutoscrollY != 0 || l.Scale != nil || l.Rotation != 0 || len(l.VisibilityLayers) > 0 {
			if err := validateLayerAppearance(lp, fmt.Sprintf("layer %q", l.Name), l.Tint, l.Opacity, l.AutoscrollX, l.AutoscrollY, l.Scale, l.Rotation, l.VisibilityLayers); err != nil {
				return nil, err
			}
		}
		if !isFinite(l.YSortOrigin) {
			return nil, fieldErr(at(lp, "ySortOrigin"), "sceneformat: layer %q has non-finite ySortOrigin", l.Name)
		}
		if l.LightMask != nil && doc.Version < 4 {
			return nil, fieldErr(at(lp, "lightMask"), "sceneformat: layer %q: lightMask needs version 4, not %d", l.Name, doc.Version)
		}
		if l.Tilemap != nil {
			// A scene that inherits another may name the base's tilemaps, which Resolve checks once they are merged.
			if err := validateTilemap(doc.Version, at(lp, "tilemap"), fmt.Sprintf("layer %q tilemap", l.Name), l.Tilemap, true, doc.Tilemaps, doc.Inherits == ""); err != nil {
				return nil, err
			}
			// A streamed map is unbounded, so it has no period to repeat by, and its chunks stream around the view rather than around each repeated copy.
			if tm := l.Tilemap; (l.RepeatX || l.RepeatY) && (tm.IsStreamed() || (tm.IsRef() && doc.Tilemaps[tm.Ref].IsStreamed())) {
				field := "repeatX"
				if !l.RepeatX {
					field = "repeatY"
				}
				return nil, fieldErr(at(lp, field), "sceneformat: layer %q streams its tilemap from chunk files, so it cannot repeat", l.Name)
			}
		}
		if len(l.Objects) > 0 {
			if err := validateObjects(doc.Version, append(lp, "objects"), l.Name, "", false, l.Objects, 1, objectIDs, &currentCameraID, &seen, doc.Inherits == "", doc.Partition != nil, gridNames, dataLayerNames); err != nil {
				return nil, err
			}
		}
	}
	if seen&seenSmokeDomain != 0 {
		if err := validateSmokeDomainRefs(doc, objectIDs); err != nil {
			return nil, err
		}
	}
	if seen&seenLiquidDomain != 0 {
		if err := validateLiquidDomainRefs(doc, objectIDs); err != nil {
			return nil, err
		}
	}
	hasOverrides := len(doc.Overrides) > 0 || seen&seenObjOverrides != 0
	if hasOverrides || seen&seenAudioListener2DComp != 0 {
		if err := validateAudioListener2DComponents(doc, reg != nil && reg.lookup(AudioListener2DComponentName) != nil); err != nil {
			return nil, err
		}
	}
	if hasOverrides || seen&seenScriptComp != 0 {
		if err := validateScriptComponents(doc, reg != nil && reg.lookup(ScriptComponentName) != nil); err != nil {
			return nil, err
		}
	}
	if hasOverrides || seen&seenOnScreenComp != 0 {
		if err := validateOnScreenComponents(doc, reg != nil && reg.lookup(OnScreenComponentName) != nil); err != nil {
			return nil, err
		}
	}
	if hasOverrides || seen&seenRemoteTransform2DComp != 0 {
		if err := validateRemoteTransform2DComponents(doc, objectIDs, reg != nil && reg.lookup(RemoteTransform2DComponentName) != nil); err != nil {
			return nil, err
		}
	}
	if hasOverrides || seen&seenNav2DComp != 0 {
		if err := validateNav2DComponents(doc, reg); err != nil {
			return nil, err
		}
	}
	if seen&seenCameraDOF != 0 {
		if err := validateCameraFocusRefs(doc, objectIDs); err != nil {
			return nil, err
		}
	}
	if hasOverrides || seen&seenCloth3DComp != 0 {
		if err := validateCloth3D(doc); err != nil {
			return nil, err
		}
	}
	if hasOverrides || seen&seenGLTFAnimComp != 0 {
		if err := validateGLTFAnimations(doc); err != nil {
			return nil, err
		}
	}
	if seen&seenSkin != 0 {
		if err := validateSkins(doc, objectIDs); err != nil {
			return nil, err
		}
	}
	if seen&seenVisParent != 0 {
		if err := validateVisibilityParents(doc); err != nil {
			return nil, err
		}
	}
	if seen&seenParticlesAttach != 0 {
		if err := validateParticlesAttachRefs(doc, objectIDs); err != nil {
			return nil, err
		}
	}
	if len(doc.Connections) > 0 {
		if err := validateConnections(doc, objectIDs); err != nil {
			return nil, err
		}
	}
	return objectIDs, nil
}

type validateSeen uint32

const (
	seenSmokeDomain validateSeen = 1 << iota
	seenLiquidDomain
	seenObjOverrides
	seenCameraDOF
	seenSkin
	seenVisParent
	seenParticlesAttach
	seenAudioListener2DComp
	seenScriptComp
	seenOnScreenComp
	seenRemoteTransform2DComp
	seenNav2DComp
	seenCloth3DComp
	seenGLTFAnimComp
)

func recordSpecialComponents(comps map[string]any, seen *validateSeen) {
	for k := range comps {
		switch k {
		case AudioListener2DComponentName:
			*seen |= seenAudioListener2DComp
		case ScriptComponentName:
			*seen |= seenScriptComp
		case OnScreenComponentName:
			*seen |= seenOnScreenComp
		case RemoteTransform2DComponentName:
			*seen |= seenRemoteTransform2DComp
		case NavRegion2DComponentName, NavObstacle2DComponentName, NavLinkComponentName:
			*seen |= seenNav2DComp
		case Cloth3DComponentName:
			*seen |= seenCloth3DComp
		case GLTFAnimationComponentName:
			*seen |= seenGLTFAnimComp
		}
	}
}

func isSimpleValidLight(version int, l *LightDoc) bool {
	if l == nil {
		return true
	}
	if version < 4 {
		return false
	}
	switch l.Kind {
	case LightDirectional, LightPoint, LightSpot:
	default:
		return false
	}
	if l.ColorLinear != nil || l.GroundColor != "" || l.GroundColorLinear != nil ||
		l.Temperature != nil || l.Size != ([2]float32{}) || l.Shape != "" ||
		l.TwoSided || l.Angle != 0 || l.Radius != 0 || l.Spread != nil || l.Specular != nil ||
		l.Portal || l.InnerCone != 0 || l.OuterCone != nil ||
		l.Bake != "" || l.Projector != "" ||
		l.Shadow != (ShadowSettings{}) || l.Fade != (FadeSettings{}) {
		return false
	}
	if l.Color != "" {
		if _, err := csscolor.ParseLinearRGB(l.Color); err != nil {
			return false
		}
	}
	if l.Intensity != nil && (!isFinite(*l.Intensity) || *l.Intensity < 0) {
		return false
	}
	if !isFinite(l.Range) || l.Range < 0 || (l.Kind == LightDirectional && l.Range != 0) {
		return false
	}
	return true
}

// isSimpleValidObject checks the common plain/sprite/3D-model/mesh/light/component object case
// with zero string formatting or slice allocations. Returning false falls back
// to the full validator to emit exact error diagnostics or validate complex fields.
func isSimpleValidObject(version int, o *ObjectDoc, inCSGCombiner bool) bool {
	if inCSGCombiner ||
		len(o.Limits) > 0 ||
		o.Alpha != nil ||
		o.Modulate != "" ||
		o.SelfModulate != "" ||
		len(o.VisibilityLayers) > 0 ||
		o.LocalMaterial ||
		o.MaterialOverlay ||
		o.ShaderParams != nil ||
		o.Particles != nil ||
		o.ModelNode != "" ||
		o.ModelMesh != "" ||
		o.ModelLights ||
		o.ModelLightIntensity != nil ||
		o.GridMap != "" ||
		o.GridMapColliders != "" ||
		o.Terrain != "" ||
		o.Array != nil ||
		o.Subdivide != nil ||
		o.Occluder != nil ||
		o.RayVisibility != nil ||
		o.Holdout ||
		o.ShadowCatcher ||
		o.Layers != 0 ||
		o.VisibilityRange != nil ||
		o.SkipOcclusion ||
		len(o.Deform) > 0 ||
		o.ExtraCullMargin != 0 ||
		o.Fur != nil ||
		o.Camera != nil ||
		o.ReflectionProbe != nil ||
		o.PlanarReflectionProbe != nil ||
		o.LightProbeGrid != nil ||
		o.FogVolume != nil ||
		o.SmokeDomain != nil ||
		o.LiquidDomain != nil ||
		o.SoftBody3D != nil ||
		o.CSG != nil ||
		o.Skin != nil ||
		o.Sound != nil ||
		o.SoundZone != nil ||
		o.SoundPortal != nil ||
		o.AcousticMaterial != nil ||
		o.Lightmap != nil ||
		o.Decal != nil ||
		o.Particles3D != nil ||
		o.Label3D != nil ||
		o.Sprite3D != nil ||
		o.Path3D != nil ||
		o.Tint != "" ||
		len(o.MorphWeights) > 0 ||
		len(o.NodeMasks) > 0 ||
		o.LightMask != nil ||
		o.ClipChildren != "" ||
		o.CanvasGroup != nil ||
		o.BackBufferCopy != nil ||
		o.Graphics2D != nil ||
		o.Script != nil ||
		o.AlwaysLoaded ||
		o.Grid != "" ||
		len(o.DataLayers) > 0 ||
		o.Scene != "" ||
		len(o.Overrides) > 0 ||
		len(o.Parameters) > 0 {
		return false
	}
	if o.Light != nil && !isSimpleValidLight(version, o.Light) {
		return false
	}
	if len(o.Components) > 0 {
		for k := range o.Components {
			if k == "" || k == Cloth3DComponentName {
				return false
			}
		}
	}
	if !isFinite(o.X) || !isFinite(o.Y) || !isFinite(o.PosZ) ||
		!isFinite(o.OriginX) || !isFinite(o.OriginY) ||
		!isFinite(o.Rotation) || !isFinite(o.SkewX) || !isFinite(o.SkewY) ||
		!isFinite(o.RotX) || !isFinite(o.RotY) || !isFinite(o.RotZ) ||
		!isFinite(o.YSortOrigin) ||
		!isFinite(o.Depth) || o.Depth < 0 {
		return false
	}
	if o.ScaleX != nil && !isFinite(*o.ScaleX) {
		return false
	}
	if o.ScaleY != nil && !isFinite(*o.ScaleY) {
		return false
	}
	if o.ScaleZ != nil && !isFinite(*o.ScaleZ) {
		return false
	}
	for _, g := range o.Groups {
		if !ValidGroupName(g) {
			return false
		}
	}
	if o.Material != "" && !validFilePath(o.Material) {
		return false
	}
	if o.CastShadow != "" {
		if version < 4 {
			return false
		}
		switch o.CastShadow {
		case CastShadowOn, CastShadowOff, CastShadowDoubleSided, CastShadowOnly:
		default:
			return false
		}
	}
	if o.ReceiveShadow != nil && version < 4 {
		return false
	}
	if o.Model != "" {
		if version < 2 || o.Mesh != "" || !validFilePath(o.Model) || !IsModelPath(o.Model) {
			return false
		}
	} else if o.Mesh != "" {
		switch o.Mesh {
		case MeshBox, MeshCapsule, MeshCylinder, MeshPlane, MeshSphere:
		default:
			return false
		}
	}
	if o.Sprite != nil && (o.Sprite.Atlas == "" || o.Sprite.Frame == "" || (o.Sprite.IgnorePivot && version < 4)) {
		return false
	}
	return version >= 1
}

// validateObjects checks objs, found at path in the document (the top-level objects of layer when parent is empty, or the children of the object parent), at nesting depth and their descendants, recording every ID in ids and tracking any camera marked current. inCSGCombiner is true when parent is a CSG combiner.
func validateObjects(version int, path []string, layer, parent string, inCSGCombiner bool, objs []ObjectDoc, depth int, ids map[string]struct{}, currentCameraID *string, seen *validateSeen, checkRefs, hasPartition bool, gridNames, dataLayerNames map[string]struct{}) error {
	if len(objs) > 0 && depth > MaxObjectDepth {
		return fieldErr(path, "sceneformat: layer %q object %q nests children deeper than %d levels", layer, parent, MaxObjectDepth)
	}
	for j := range objs {
		o := &objs[j]
		op := append(path, smallItoa(j))
		if o.ID == "" {
			if parent == "" {
				return fieldErr(at(op, "id"), "sceneformat: layer %q object %d has an empty id", layer, j)
			}
			return fieldErr(at(op, "id"), "sceneformat: layer %q object %q child %d has an empty id", layer, parent, j)
		}
		if _, dup := ids[o.ID]; dup {
			return fieldErr(at(op, "id"), "sceneformat: duplicate object id %q", o.ID)
		}
		ids[o.ID] = struct{}{}

		if len(o.Components) > 0 {
			recordSpecialComponents(o.Components, seen)
		}

		if !isSimpleValidObject(version, o, inCSGCombiner) {
			if o.SmokeDomain != nil {
				*seen |= seenSmokeDomain
			}
			if o.LiquidDomain != nil {
				*seen |= seenLiquidDomain
			}
			if len(o.Overrides) > 0 {
				*seen |= seenObjOverrides
			}
			if o.Camera != nil && o.Camera.DOF != nil && o.Camera.DOF.FocusObject != "" {
				*seen |= seenCameraDOF
			}
			if o.Skin != nil {
				*seen |= seenSkin
			}
			if o.VisibilityRange != nil && o.VisibilityRange.Parent != "" {
				*seen |= seenVisParent
			}
			if (o.Particles != nil && o.Particles.Attach != nil && o.Particles.Attach.Object != "") ||
				(o.Particles3D != nil && o.Particles3D.Attach != "") {
				*seen |= seenParticlesAttach
			}
			where := fmt.Sprintf("layer %q object %q", layer, o.ID)
			if version < 2 {
				if o.Particles != nil {
					return fieldErr(at(op, "particles"), "sceneformat: %s: particles needs version 2, not %d", where, version)
				}
				if o.Model != "" || o.ModelNode != "" || o.ModelMesh != "" {
					field := "model"
					if o.Model == "" {
						field = "modelNode"
						if o.ModelNode == "" {
							field = "modelMesh"
						}
					}
					return fieldErr(at(op, field), "sceneformat: %s: model, modelNode and modelMesh need version 2, not %d", where, version)
				}
				if o.GridMap != "" {
					return fieldErr(at(op, "gridMap"), "sceneformat: %s: gridMap needs version 2, not %d", where, version)
				}
				if o.Mesh != "" && !slices.Contains(meshPrimitives, o.Mesh) {
					// validateModel's hint names model, which version 1 refuses.
					return fieldErr(at(op, "mesh"), "sceneformat: %s mesh %q is not a built-in primitive (want one of %s); to draw a glTF file, move the scene to version 2 and name the file in model", where, o.Mesh, strings.Join(meshPrimitives, ", "))
				}
				if o.Occluder != nil {
					return fieldErr(at(op, "occluder"), "sceneformat: %s: occluder needs version 2, not %d", where, version)
				}
				if o.Fur != nil {
					return fieldErr(at(op, "fur"), "sceneformat: %s: fur needs version 2, not %d", where, version)
				}
			}
			if version < 4 && (o.ModelLights || o.ModelLightIntensity != nil) {
				field := "modelLights"
				if o.ModelLightIntensity != nil {
					field = "modelLightIntensity"
				}
				return fieldErr(at(op, field), "sceneformat: %s: model lights need version 4, not %d", where, version)
			}
			if err := validateObject(version, op, where, o); err != nil {
				return err
			}
			if checkRefs {
				if err := validateObjectPartitionRefs(op, where, o, hasPartition, gridNames, dataLayerNames); err != nil {
					return err
				}
			}
			if err := validateCSGChildren(op, where, o, inCSGCombiner); err != nil {
				return err
			}
			if err := validateDeformSource(op, where, o); err != nil {
				return err
			}
			if o.Camera != nil && o.Camera.Current {
				if *currentCameraID != "" {
					return fieldErr(at(op, "camera", "current"), "sceneformat: %s marks a second current 3D camera (%q is already current)", where, *currentCameraID)
				}
				*currentCameraID = o.ID
			}
			if err := checkModelRefs(op, where, o); err != nil {
				return err
			}
			if o.LocalMaterial && o.Material == "" {
				return fieldErr(at(op, "localMaterial"), "sceneformat: %s localMaterial requires material", where)
			}
			if o.MaterialOverlay && (o.Material == "" || o.Model == "" && o.GridMap == "") {
				return fieldErr(at(op, "materialOverlay"), "sceneformat: %s materialOverlay requires material and a model or gridMap", where)
			}
			if o.GridMapColliders != "" && o.GridMap == "" {
				return fieldErr(at(op, "gridMapColliders"), "sceneformat: %s gridMapColliders requires gridMap", where)
			}
			if err := validateInstance(version, op, layer, o); err != nil {
				return err
			}
		}
		if len(o.Children) > 0 {
			childInCombiner := o.CSG != nil && o.CSG.Shape == ""
			if err := validateObjects(version, append(op, "children"), layer, o.ID, childInCombiner, o.Children, depth+1, ids, currentCameraID, seen, checkRefs, hasPartition, gridNames, dataLayerNames); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRender(r *RenderDoc) error {
	rp := []string{"render"}
	if r.Resolution != nil {
		if r.Resolution[0] <= 0 || r.Resolution[1] <= 0 {
			return fieldErr(at(rp, "resolution"), "sceneformat: render resolution [%d, %d] must have positive width and height", r.Resolution[0], r.Resolution[1])
		}
	}
	if r.PixelAspect != nil {
		if !isFinite(*r.PixelAspect) || *r.PixelAspect <= 0 {
			return fieldErr(at(rp, "pixelAspect"), "sceneformat: render pixelAspect %v must be finite and positive", *r.PixelAspect)
		}
	}
	if r.FPS != nil {
		if !isFinite(*r.FPS) || *r.FPS <= 0 {
			return fieldErr(at(rp, "fps"), "sceneformat: render fps %v must be finite and positive", *r.FPS)
		}
	}
	if r.FrameRange != nil {
		if r.FrameRange[0] > r.FrameRange[1] {
			return fieldErr(at(rp, "frameRange"), "sceneformat: render frameRange [%d, %d] must have start <= end", r.FrameRange[0], r.FrameRange[1])
		}
	}
	return nil
}

func validatePhysics3D(p *Physics3DDoc) error {
	pp := []string{"physics3d"}
	if p.Gravity != nil {
		g := *p.Gravity
		if !isFinite(g[0]) || !isFinite(g[1]) || !isFinite(g[2]) {
			return fieldErr(at(pp, "gravity"), "sceneformat: physics3d gravity [%v, %v, %v] must be finite", g[0], g[1], g[2])
		}
	}
	if p.SolverIterations != nil {
		if *p.SolverIterations <= 0 {
			return fieldErr(at(pp, "solverIterations"), "sceneformat: physics3d solverIterations %d must be positive", *p.SolverIterations)
		}
	}
	if p.Substeps != nil {
		if *p.Substeps <= 0 {
			return fieldErr(at(pp, "substeps"), "sceneformat: physics3d substeps %d must be positive", *p.Substeps)
		}
	}
	if p.FixedStep != nil {
		s := *p.FixedStep
		if !isFinite(s) || s <= 0 || float64(s)*float64(time.Second) > float64(math.MaxInt64/2) {
			return fieldErr(at(pp, "fixedStep"), "sceneformat: physics3d fixedStep %v must be finite and positive", s)
		}
	}
	return nil
}

func validateLighting2D(l *Lighting2DDoc) error {
	lp := []string{"lighting2d"}
	switch l.Mode {
	case "", Lighting2DOverlay, Lighting2DMultiply:
	default:
		return fieldErr(at(lp, "mode"), "sceneformat: lighting2d mode %q is invalid (want %q or %q)", l.Mode, Lighting2DOverlay, Lighting2DMultiply)
	}
	if l.BufferScale != nil {
		s := *l.BufferScale
		if !isFinite(s) || s <= 0 || s > 2 {
			return fieldErr(at(lp, "bufferScale"), "sceneformat: lighting2d bufferScale %v must be finite and in (0, 2]", s)
		}
	}
	switch l.LightComposite {
	case "", Lighting2DCompositeLighter, Lighting2DCompositeScreen, Lighting2DCompositeSourceOver:
	default:
		return fieldErr(at(lp, "lightComposite"), "sceneformat: lighting2d lightComposite %q is invalid (want %q, %q, or %q)", l.LightComposite, Lighting2DCompositeLighter, Lighting2DCompositeScreen, Lighting2DCompositeSourceOver)
	}
	return nil
}

func validateCamera(c *CameraDoc) error {
	cp := []string{"camera"}
	for _, f := range []struct {
		field string
		v     float32
	}{{"x", c.X}, {"y", c.Y}, {"rotation", c.Rotation}} {
		if !isFinite(f.v) {
			return fieldErr(at(cp, f.field), "sceneformat: camera x, y and rotation must be finite")
		}
	}
	if c.Zoom != nil {
		if !isFinite(*c.Zoom) || *c.Zoom <= 0 {
			return fieldErr(at(cp, "zoom"), "sceneformat: camera zoom %v must be finite and positive", *c.Zoom)
		}
	}
	if c.Bounds != nil {
		b := c.Bounds
		for _, f := range []struct {
			field string
			v     float32
		}{{"x", b.X}, {"y", b.Y}, {"width", b.Width}, {"height", b.Height}} {
			if !isFinite(f.v) {
				return fieldErr(at(cp, "bounds", f.field), "sceneformat: camera bounds must be finite")
			}
		}
		if b.Width <= 0 {
			return fieldErr(at(cp, "bounds", "width"), "sceneformat: camera bounds size (%v, %v) must be positive", b.Width, b.Height)
		}
		if b.Height <= 0 {
			return fieldErr(at(cp, "bounds", "height"), "sceneformat: camera bounds size (%v, %v) must be positive", b.Width, b.Height)
		}
	}
	if c.Follow != nil {
		f := c.Follow
		fp := at(cp, "follow")
		for _, item := range []struct {
			field  string
			v      float32
			nonNeg bool
		}{
			{"offsetX", f.OffsetX, false},
			{"offsetY", f.OffsetY, false},
			{"lookAheadX", f.LookAheadX, false},
			{"lookAheadY", f.LookAheadY, false},
			{"maxLookAhead", f.MaxLookAhead, true},
			{"positionSpeed", f.PositionSpeed, true},
			{"rotationSpeed", f.RotationSpeed, true},
			{"zoomSpeed", f.ZoomSpeed, true},
			{"limitSpeed", f.LimitSpeed, true},
		} {
			if !isFinite(item.v) {
				return fieldErr(at(fp, item.field), "sceneformat: camera follow %s must be finite", item.field)
			}
			if item.nonNeg && item.v < 0 {
				return fieldErr(at(fp, item.field), "sceneformat: camera follow %s (%v) must be non-negative", item.field, item.v)
			}
		}
		if f.DeadZone != nil {
			dz := f.DeadZone
			dp := at(fp, "deadZone")
			for _, item := range []struct {
				field string
				v     float32
			}{
				{"left", dz.Left},
				{"right", dz.Right},
				{"top", dz.Top},
				{"bottom", dz.Bottom},
			} {
				if !isFinite(item.v) || item.v < 0 || item.v > 1 {
					return fieldErr(at(dp, item.field), "sceneformat: camera follow deadZone %s (%v) must be finite and in [0, 1]", item.field, item.v)
				}
			}
			if float64(dz.Left)+float64(dz.Right) > 1 {
				return fieldErr(at(dp, "right"), "sceneformat: camera follow deadZone left+right (%v) must be <= 1", float64(dz.Left)+float64(dz.Right))
			}
			if float64(dz.Top)+float64(dz.Bottom) > 1 {
				return fieldErr(at(dp, "bottom"), "sceneformat: camera follow deadZone top+bottom (%v) must be <= 1", float64(dz.Top)+float64(dz.Bottom))
			}
		}
	}
	if c.Shake != nil {
		s := c.Shake
		sp := at(cp, "shake")
		for _, item := range []struct {
			field string
			v     float32
		}{
			{"maxOffset", s.MaxOffset},
			{"maxRoll", s.MaxRoll},
			{"frequency", s.Frequency},
			{"decay", s.Decay},
		} {
			if !isFinite(item.v) || item.v < 0 {
				return fieldErr(at(sp, item.field), "sceneformat: camera shake %s (%v) must be finite and non-negative", item.field, item.v)
			}
		}
	}
	return nil
}

// validateTilemap checks tm, found at path in a document of the given version and described in messages as where; checkRef reports whether a ref must name an entry of table.
func validateTilemap(version int, path []string, where string, tm *TilemapDoc, allowRef bool, table map[string]*TilemapDoc, checkRef bool) error {
	if tm == nil {
		return fieldErr(path, "sceneformat: %s is nil", where)
	}
	if version < 2 {
		field := ""
		switch {
		case tm.Level != "":
			field = "level"
		case tm.TilesetFile != "":
			field = "tilesetFile"
		case len(tm.TileLayers) > 0:
			field = "tileLayers"
		case tm.Chunks != nil:
			field = "chunks"
		}
		if field != "" {
			return fieldErr(at(path, field), "sceneformat: %s: level, tilesetFile, tileLayers and chunks need version 2, not %d", where, version)
		}
	}
	if version < 3 && (tm.OffsetX != 0 || tm.OffsetY != 0) {
		field := "offsetY"
		if tm.OffsetX != 0 {
			field = "offsetX"
		}
		return fieldErr(at(path, field), "sceneformat: %s: offsetX and offsetY need version 3, not %d", where, version)
	}
	if !isFinite(tm.OffsetX) {
		return fieldErr(at(path, "offsetX"), "sceneformat: %s has non-finite offsetX", where)
	}
	if !isFinite(tm.OffsetY) {
		return fieldErr(at(path, "offsetY"), "sceneformat: %s has non-finite offsetY", where)
	}
	if field := tilemapProjectionField(tm); version < 4 && field != "" {
		return fieldErr(at(path, field), "sceneformat: %s: orientation, staggerAxis, staggerIndex and hexSideLength need version 4, not %d", where, version)
	}
	isRef := tm.IsRef()
	isExt := tm.IsExternal()
	isInline := tm.IsInline()

	modes := 0
	if isRef {
		modes++
	}
	if isExt {
		modes++
	}
	if isInline {
		modes++
	}
	if modes == 0 {
		if tm.Level != "" {
			return fieldErr(at(path, "level"), "sceneformat: %s level %q requires an LDtk source", where, tm.Level)
		}
		return fieldErr(path, "sceneformat: %s must specify ref, source or inline tile grid", where)
	}
	if modes > 1 {
		return fieldErr(path, "sceneformat: %s cannot combine ref, source and inline tile grid", where)
	}
	if tm.Level != "" && (!isExt || !strings.EqualFold(pathExt(tm.Source), ".ldtk")) {
		return fieldErr(at(path, "level"), "sceneformat: %s level %q requires an LDtk (.ldtk) source", where, tm.Level)
	}
	if isRef {
		if tm.OffsetX != 0 || tm.OffsetY != 0 {
			field := "offsetY"
			if tm.OffsetX != 0 {
				field = "offsetX"
			}
			return fieldErr(at(path, field), "sceneformat: %s cannot set offsetX or offsetY on a ref tilemap; set them on the top-level tilemap instead", where)
		}
		if field := tilemapProjectionField(tm); field != "" {
			return fieldErr(at(path, field), "sceneformat: %s cannot set %s on a ref tilemap; set it on the top-level tilemap instead", where, field)
		}
		if !allowRef {
			return fieldErr(at(path, "ref"), "sceneformat: %s cannot use ref in top-level tilemaps", where)
		}
		if _, ok := table[tm.Ref]; checkRef && !ok {
			return fieldErr(at(path, "ref"), "sceneformat: %s references unknown tilemap %q", where, tm.Ref)
		}
		return nil
	}
	if isExt {
		if field := tilemapProjectionField(tm); field != "" {
			return fieldErr(at(path, field), "sceneformat: %s cannot set %s on a source tilemap; the map %q sets its own orientation", where, field, tm.Source)
		}
		return nil
	}
	return validateInlineTilemap(path, where, tm)
}

// tilemapProjectionField returns the YAML name of the first of tm's orientation fields (orientation, staggerAxis, staggerIndex, hexSideLength) that is set, or "" when none is.
func tilemapProjectionField(tm *TilemapDoc) string {
	switch {
	case tm.Orientation != "":
		return "orientation"
	case tm.StaggerAxis != "":
		return "staggerAxis"
	case tm.StaggerIndex != "":
		return "staggerIndex"
	case tm.HexSideLength != 0:
		return "hexSideLength"
	}
	return ""
}

// validateTilemapProjection checks the orientation fields of the inline grid tm, as validateInlineTilemap does: each names a known value, stagger fields only on a staggered or hexagonal grid, a hex side length only on a hexagonal one, and a grid of atlas frames stays orthogonal.
func validateTilemapProjection(path []string, where string, tm *TilemapDoc) error {
	orientation := tm.Orientation
	switch orientation {
	case "", "orthogonal", "isometric", "staggered", "hexagonal":
	default:
		return fieldErr(at(path, "orientation"), "sceneformat: %s orientation %q must be orthogonal, isometric, staggered or hexagonal", where, orientation)
	}
	if orientation == "" {
		orientation = "orthogonal"
	}
	if tm.StaggerAxis != "" && tm.StaggerAxis != "x" && tm.StaggerAxis != "y" {
		return fieldErr(at(path, "staggerAxis"), "sceneformat: %s staggerAxis %q must be x or y", where, tm.StaggerAxis)
	}
	if tm.StaggerIndex != "" && tm.StaggerIndex != "odd" && tm.StaggerIndex != "even" {
		return fieldErr(at(path, "staggerIndex"), "sceneformat: %s staggerIndex %q must be odd or even", where, tm.StaggerIndex)
	}
	if !isFinite(tm.HexSideLength) || tm.HexSideLength < 0 {
		return fieldErr(at(path, "hexSideLength"), "sceneformat: %s hexSideLength %v must be finite and non-negative", where, tm.HexSideLength)
	}
	staggered := orientation == "staggered" || orientation == "hexagonal"
	if !staggered && (tm.StaggerAxis != "" || tm.StaggerIndex != "") {
		field := "staggerIndex"
		if tm.StaggerAxis != "" {
			field = "staggerAxis"
		}
		return fieldErr(at(path, field), "sceneformat: %s %s needs a staggered or hexagonal orientation, not %s", where, field, orientation)
	}
	if orientation != "hexagonal" && tm.HexSideLength != 0 {
		return fieldErr(at(path, "hexSideLength"), "sceneformat: %s hexSideLength needs a hexagonal orientation, not %s", where, orientation)
	}
	if orientation != "orthogonal" && tm.Tileset != "" && tm.TilesetFile == "" {
		return fieldErr(at(path, "orientation"), "sceneformat: %s orientation %s needs a tilesetFile; a grid of atlas frames (tileset) is always orthogonal", where, orientation)
	}
	return nil
}

// applyTilemapProjection copies the orientation fields of the validated grid tm into m, as tilemap.LoadTiled fills them from a map's attributes; an empty field gives Tiled's default.
func applyTilemapProjection(m *tilemap.Tilemap, tm *TilemapDoc) {
	switch tm.Orientation {
	case "isometric":
		m.Orientation = tilemap.OrientationIsometric
	case "staggered":
		m.Orientation = tilemap.OrientationStaggered
	case "hexagonal":
		m.Orientation = tilemap.OrientationHexagonal
	default:
		m.Orientation = tilemap.OrientationOrthogonal
	}
	m.StaggerAxis = tilemap.StaggerY
	if tm.StaggerAxis == "x" {
		m.StaggerAxis = tilemap.StaggerX
	}
	m.StaggerIndex = tilemap.StaggerOdd
	if tm.StaggerIndex == "even" {
		m.StaggerIndex = tilemap.StaggerEven
	}
	m.HexSideLength = tm.HexSideLength
}

// Projection returns an empty map with the orientation, stagger and tile size of the inline grid tm, to ask it where cells lie and which are neighbors.
func (tm *TilemapDoc) Projection() *tilemap.Tilemap {
	m := &tilemap.Tilemap{TileWidth: float32(tm.TileWidth), TileHeight: float32(tm.TileHeight), Width: tm.Width, Height: tm.Height}
	applyTilemapProjection(m, tm)
	return m
}

// pathExt returns the extension of the slash-separated path p, as path.Ext does.
func pathExt(p string) string {
	for i := len(p) - 1; i >= 0 && p[i] != '/'; i-- {
		if p[i] == '.' {
			return p[i:]
		}
	}
	return ""
}

// maxTilesPerTilemap caps an inline grid's cells, over all its tile layers. Multiplying as int64 against it first stops a crafted width and height from overflowing to a small product, passing the length check and panicking the runtime builder on its tile index.
const maxTilesPerTilemap = 1 << 24

// validateInlineTilemap checks the inline grid tm, found at path in the document (nil when it was loaded from a source file) and described in messages as where.
func validateInlineTilemap(path []string, where string, tm *TilemapDoc) error {
	if tm.TileWidth <= 0 || tm.TileHeight <= 0 {
		field := "tileHeight"
		if tm.TileWidth <= 0 {
			field = "tileWidth"
		}
		return fieldErr(at(path, field), "sceneformat: %s tileWidth (%d) and tileHeight (%d) must be positive", where, tm.TileWidth, tm.TileHeight)
	}
	if err := validateTilemapProjection(path, where, tm); err != nil {
		return err
	}
	if tm.IsStreamed() {
		return validateStreamedTilemap(path, where, tm)
	}
	if tm.Width <= 0 || tm.Height <= 0 {
		field := "height"
		if tm.Width <= 0 {
			field = "width"
		}
		return fieldErr(at(path, field), "sceneformat: %s width (%d) and height (%d) must be positive", where, tm.Width, tm.Height)
	}
	if tm.IsLayered() {
		return validateLayeredTilemap(path, where, tm)
	}
	if tm.TilesetFile != "" {
		if tm.Tileset != "" {
			return fieldErr(at(path, "tileset"), "sceneformat: %s cannot combine tileset and tilesetFile", where)
		}
		if !validFilePath(tm.TilesetFile) {
			return fieldErr(at(path, "tilesetFile"), "sceneformat: %s tilesetFile %q must be a slash-separated path relative to the project root", where, tm.TilesetFile)
		}
	} else if tm.Tileset == "" {
		return fieldErr(at(path, "tileset"), "sceneformat: %s requires a tileset name", where)
	}
	if tm.Width > maxTilesPerTilemap || tm.Height > maxTilesPerTilemap || int64(tm.Width)*int64(tm.Height) > maxTilesPerTilemap {
		return fieldErr(at(path, "width"), "sceneformat: %s is %dx%d, more than %d tiles", where, tm.Width, tm.Height, maxTilesPerTilemap)
	}
	want := tm.Width * tm.Height
	if len(tm.Data) != want {
		return fieldErr(at(path, "data"), "sceneformat: %s has %d tile entries, want %d (%dx%d)", where, len(tm.Data), want, tm.Width, tm.Height)
	}
	for i, gid := range tm.Data {
		if gid < 0 {
			return fieldErr(at(path, "data", strconv.Itoa(i)), "sceneformat: %s tile at index %d has negative id %d", where, i, gid)
		}
	}
	return nil
}

// validateLayeredTilemap checks the layered grid tm, whose tile and grid sizes are already checked, as validateInlineTilemap does.
func validateLayeredTilemap(path []string, where string, tm *TilemapDoc) error {
	switch {
	case tm.Tileset != "":
		return fieldErr(at(path, "tileset"), "sceneformat: %s cannot combine tileset and data with tilesetFile and tileLayers", where)
	case len(tm.Data) > 0:
		return fieldErr(at(path, "data"), "sceneformat: %s cannot combine tileset and data with tilesetFile and tileLayers", where)
	case tm.TilesetFile == "":
		return fieldErr(at(path, "tilesetFile"), "sceneformat: %s requires a tilesetFile", where)
	case !validFilePath(tm.TilesetFile):
		return fieldErr(at(path, "tilesetFile"), "sceneformat: %s tilesetFile %q must be a slash-separated path relative to the project root", where, tm.TilesetFile)
	case len(tm.TileLayers) == 0:
		return fieldErr(at(path, "tileLayers"), "sceneformat: %s requires at least one tile layer", where)
	case len(tm.TileLayers) > MaxTileLayers:
		return fieldErr(at(path, "tileLayers"), "sceneformat: %s has %d tile layers, more than %d", where, len(tm.TileLayers), MaxTileLayers)
	}
	if tm.Width > maxTilesPerTilemap || tm.Height > maxTilesPerTilemap || int64(tm.Width)*int64(tm.Height)*int64(len(tm.TileLayers)) > maxTilesPerTilemap {
		return fieldErr(at(path, "width"), "sceneformat: %s is %d layers of %dx%d, more than %d tiles", where, len(tm.TileLayers), tm.Width, tm.Height, maxTilesPerTilemap)
	}
	names := make(map[string]struct{}, len(tm.TileLayers))
	for i := range tm.TileLayers {
		l := &tm.TileLayers[i]
		lp := at(path, "tileLayers", strconv.Itoa(i))
		if l.Name == "" {
			return fieldErr(at(lp, "name"), "sceneformat: %s tile layer %d has an empty name", where, i)
		}
		if _, dup := names[l.Name]; dup {
			return fieldErr(at(lp, "name"), "sceneformat: %s has two tile layers named %q", where, l.Name)
		}
		names[l.Name] = struct{}{}
		if l.Opacity != nil && (!isFinite(*l.Opacity) || *l.Opacity < 0 || *l.Opacity > 1) {
			return fieldErr(at(lp, "opacity"), "sceneformat: %s tile layer %q opacity %v must be in [0, 1]", where, l.Name, *l.Opacity)
		}
		if len(l.Rows) != tm.Height {
			return fieldErr(at(lp, "rows"), "sceneformat: %s tile layer %q has %d rows, want %d", where, l.Name, len(l.Rows), tm.Height)
		}
		for r, row := range l.Rows {
			cells, err := ParseTileRowCells(row)
			if err != nil {
				return fieldErr(at(lp, "rows", strconv.Itoa(r)), "sceneformat: %s tile layer %q row %d: %w", where, l.Name, r, err)
			}
			if len(cells) != tm.Width {
				return fieldErr(at(lp, "rows", strconv.Itoa(r)), "sceneformat: %s tile layer %q row %d has %d cells, want %d", where, l.Name, r, len(cells), tm.Width)
			}
		}
	}
	return nil
}

// validateStreamedTilemap checks the streamed layered grid tm, whose tile sizes are already checked, as validateInlineTilemap does: it names a tileset and its chunk files, and its tile layers, whose names are the folders their chunk files are in, hold no rows.
func validateStreamedTilemap(path []string, where string, tm *TilemapDoc) error {
	c := tm.Chunks
	cp := at(path, "chunks")
	switch {
	case tm.Tileset != "":
		return fieldErr(at(path, "tileset"), "sceneformat: %s streams chunks, so it cannot have a tileset atlas; name a tilesetFile", where)
	case len(tm.Data) > 0:
		return fieldErr(at(path, "data"), "sceneformat: %s streams chunks, so it cannot have data", where)
	case tm.Width != 0 || tm.Height != 0:
		field := "height"
		if tm.Width != 0 {
			field = "width"
		}
		return fieldErr(at(path, field), "sceneformat: %s streams chunks, so it is unbounded and cannot set width or height", where)
	case tm.TilesetFile == "":
		return fieldErr(at(path, "tilesetFile"), "sceneformat: %s requires a tilesetFile", where)
	case !validFilePath(tm.TilesetFile):
		return fieldErr(at(path, "tilesetFile"), "sceneformat: %s tilesetFile %q must be a slash-separated path relative to the project root", where, tm.TilesetFile)
	case c.Dir == "" || !validFilePath(c.Dir):
		return fieldErr(at(cp, "dir"), "sceneformat: %s chunks dir %q must be a slash-separated path relative to the project root", where, c.Dir)
	case !tilemap.ValidChunkSize(c.Size):
		return fieldErr(at(cp, "size"), "sceneformat: %s chunks size %d must be a power of two from %d to %d", where, c.Size, tilemap.MinChunkSize, tilemap.MaxChunkSize)
	case c.Format != "" && c.Format != ChunkFormatYAML && c.Format != ChunkFormatJSON:
		return fieldErr(at(cp, "format"), "sceneformat: %s chunks format %q must be %q or %q", where, c.Format, ChunkFormatYAML, ChunkFormatJSON)
	case c.Radius < 0 || c.Radius > MaxChunkRadius:
		return fieldErr(at(cp, "radius"), "sceneformat: %s chunks radius %d must be from 0 to %d", where, c.Radius, MaxChunkRadius)
	case len(tm.TileLayers) == 0:
		return fieldErr(at(path, "tileLayers"), "sceneformat: %s requires at least one tile layer", where)
	case len(tm.TileLayers) > MaxTileLayers:
		return fieldErr(at(path, "tileLayers"), "sceneformat: %s has %d tile layers, more than %d", where, len(tm.TileLayers), MaxTileLayers)
	}
	names := make(map[string]struct{}, len(tm.TileLayers))
	for i := range tm.TileLayers {
		l := &tm.TileLayers[i]
		lp := at(path, "tileLayers", strconv.Itoa(i))
		if !validFilePath(l.Name) || strings.ContainsAny(l.Name, "/\\") {
			return fieldErr(at(lp, "name"), "sceneformat: %s tile layer %q must be a folder name inside chunks dir %q, without slashes", where, l.Name, c.Dir)
		}
		if _, dup := names[l.Name]; dup {
			return fieldErr(at(lp, "name"), "sceneformat: %s has two tile layers named %q", where, l.Name)
		}
		names[l.Name] = struct{}{}
		if l.Opacity != nil && (!isFinite(*l.Opacity) || *l.Opacity < 0 || *l.Opacity > 1) {
			return fieldErr(at(lp, "opacity"), "sceneformat: %s tile layer %q opacity %v must be in [0, 1]", where, l.Name, *l.Opacity)
		}
		if len(l.Rows) > 0 {
			return fieldErr(at(lp, "rows"), "sceneformat: %s tile layer %q streams its tiles from chunks dir %q, so it cannot have rows", where, l.Name, c.Dir)
		}
	}
	return nil
}

// validateObject checks o's own field values, found at path in the document; where names it in errors, such as `layer "a" object "b"`.
func validateObject(version int, path []string, where string, o *ObjectDoc) error {
	for i, g := range o.Groups {
		if !ValidGroupName(g) {
			return fieldErr(at(path, "groups", strconv.Itoa(i)), "sceneformat: %s group %q must start with an ASCII letter or underscore and contain only ASCII letters, digits, underscores, or hyphens", where, g)
		}
	}
	if !isFinite(o.X) || !isFinite(o.Y) || !isFinite(o.PosZ) ||
		!isFinite(o.OriginX) || !isFinite(o.OriginY) ||
		!isFinite(o.Rotation) || !isFinite(o.SkewX) || !isFinite(o.SkewY) ||
		!isFinite(o.RotX) || !isFinite(o.RotY) || !isFinite(o.RotZ) {
		for _, f := range [...]struct {
			field string
			v     float32
		}{
			{"x", o.X}, {"y", o.Y}, {"posZ", o.PosZ}, {"originX", o.OriginX}, {"originY", o.OriginY},
			{"rotation", o.Rotation}, {"skewX", o.SkewX}, {"skewY", o.SkewY},
			{"rotX", o.RotX}, {"rotY", o.RotY}, {"rotZ", o.RotZ},
		} {
			if !isFinite(f.v) {
				return fieldErr(at(path, f.field), "sceneformat: %s has non-finite transform", where)
			}
		}
	}
	if !isFinite(o.YSortOrigin) {
		return fieldErr(at(path, "ySortOrigin"), "sceneformat: %s has non-finite ySortOrigin", where)
	}
	if version < 4 && o.Terrain != "" {
		return fieldErr(at(path, "terrain"), "sceneformat: %s: terrain needs version 4, not %d", where, version)
	}
	if version < 4 && o.Array != nil {
		return fieldErr(at(path, "array"), "sceneformat: %s: array needs version 4, not %d", where, version)
	}
	if version < 4 && o.Subdivide != nil {
		return fieldErr(at(path, "subdivide"), "sceneformat: %s: subdivide needs version 4, not %d", where, version)
	}
	if version < 4 && o.MaterialOverlay {
		return fieldErr(at(path, "materialOverlay"), "sceneformat: %s: materialOverlay needs version 4, not %d", where, version)
	}
	if version < 4 && o.Occluder != nil && o.Occluder.Mode == OccluderMesh {
		return fieldErr(at(path, "occluder", "mode"), "sceneformat: %s: occluder mode %q needs version 4, not %d", where, OccluderMesh, version)
	}
	if version < 4 && o.GridMapColliders != "" {
		return fieldErr(at(path, "gridMapColliders"), "sceneformat: %s: gridMapColliders needs version 4, not %d", where, version)
	}
	switch o.GridMapColliders {
	case "", GridMapCollidersBoxes, GridMapCollidersMesh:
	default:
		return fieldErr(at(path, "gridMapColliders"), "sceneformat: %s gridMapColliders %q must be %q or %q", where, o.GridMapColliders, GridMapCollidersBoxes, GridMapCollidersMesh)
	}
	if !isFinite(o.Depth) || o.Depth < 0 {
		return fieldErr(at(path, "depth"), "sceneformat: %s depth %v must be finite and non-negative", where, o.Depth)
	}
	if o.ScaleX != nil && !isFinite(*o.ScaleX) {
		return fieldErr(at(path, "scaleX"), "sceneformat: %s has non-finite scaleX", where)
	}
	if o.ScaleY != nil && !isFinite(*o.ScaleY) {
		return fieldErr(at(path, "scaleY"), "sceneformat: %s has non-finite scaleY", where)
	}
	if o.ScaleZ != nil && !isFinite(*o.ScaleZ) {
		return fieldErr(at(path, "scaleZ"), "sceneformat: %s has non-finite scaleZ", where)
	}
	if len(o.Limits) > 0 {
		if err := validateTransformLimits(at(path, "limits"), where, o.Limits); err != nil {
			return err
		}
	}
	if o.Alpha != nil {
		if !isFinite(*o.Alpha) || *o.Alpha < 0 || *o.Alpha > 1 {
			return fieldErr(at(path, "alpha"), "sceneformat: %s alpha %v must be in [0, 1]", where, *o.Alpha)
		}
	}
	if o.Modulate != "" {
		if _, err := parseHexColor(o.Modulate); err != nil {
			return fieldErr(at(path, "modulate"), "sceneformat: %s modulate %w", where, err)
		}
	}
	if o.SelfModulate != "" {
		if _, err := parseHexColor(o.SelfModulate); err != nil {
			return fieldErr(at(path, "selfModulate"), "sceneformat: %s selfModulate %w", where, err)
		}
	}
	if len(o.VisibilityLayers) > 0 {
		if err := validateVisibilityLayerSlice(at(path, "visibilityLayers"), where, o.VisibilityLayers); err != nil {
			return err
		}
	}
	if o.Sprite != nil {
		if o.Sprite.Atlas == "" || o.Sprite.Frame == "" {
			return fieldErr(at(path, "sprite"), "sceneformat: %s sprite requires both atlas and frame", where)
		}
		if o.Sprite.IgnorePivot && version < 4 {
			return fieldErr(at(path, "sprite", "ignorePivot"), "sceneformat: %s sprite ignorePivot needs version 4, not %d", where, version)
		}
	}
	if o.ClipChildren != "" {
		switch o.ClipChildren {
		case ClipChildrenDisabled, ClipChildrenOnly, ClipChildrenAndDraw:
		default:
			return fieldErr(at(path, "clipChildren"), "sceneformat: %s clipChildren %q is invalid (want %q, %q, or %q)", where, o.ClipChildren, ClipChildrenDisabled, ClipChildrenOnly, ClipChildrenAndDraw)
		}
	}
	if o.CanvasGroup != nil {
		if err := validateCanvasGroupDoc(at(path, "canvasGroup"), where, o.CanvasGroup); err != nil {
			return err
		}
	}
	if o.BackBufferCopy != nil {
		if err := validateBackBufferCopyDoc(at(path, "backBufferCopy"), where, o.BackBufferCopy); err != nil {
			return err
		}
	}
	if o.Graphics2D != nil {
		if err := validateGraphics2DDoc(at(path, "graphics2d"), where, o.Graphics2D); err != nil {
			return err
		}
	}
	if o.Material != "" && !validFilePath(o.Material) {
		return fieldErr(at(path, "material"), "sceneformat: %s material %q must be a slash-separated path relative to the project root", where, o.Material)
	}
	if o.Particles != nil {
		if (o.Particles.File == "") == (o.Particles.Effect == "") {
			return fieldErr(at(path, "particles"), "sceneformat: %s particles requires exactly one of file and effect", where)
		}
		file := o.Particles.File
		field := "file"
		if file == "" {
			file, field = o.Particles.Effect, "effect"
		}
		if !validFilePath(file) {
			return fieldErr(at(path, "particles", field), "sceneformat: %s particles %s %q must be a slash-separated path relative to the project root", where, field, file)
		}
		if o.Particles.File != "" && len(o.Particles.Params) > 0 {
			return fieldErr(at(path, "particles", "params"), "sceneformat: %s particles params need effect, not file", where)
		}
		if !validParticlesOnFinished(o.Particles.OnFinished) {
			return fieldErr(at(path, "particles", "onFinished"), "sceneformat: %s particles onFinished %q must be none, disable, hide or destroy", where, o.Particles.OnFinished)
		}
		if att := o.Particles.Attach; att != nil {
			if strings.TrimSpace(att.Object) == "" {
				return fieldErr(at(path, "particles", "attach", "object"), "sceneformat: %s particles attach object must not be empty", where)
			}
			if strings.TrimSpace(att.Bone) == "" {
				return fieldErr(at(path, "particles", "attach", "bone"), "sceneformat: %s particles attach bone must not be empty", where)
			}
		}
	}
	if err := validateScene3DAttachments(version, path, where, o); err != nil {
		return err
	}
	if err := validateObjectVisibility(version, path, where, o); err != nil {
		return err
	}
	if err := validateMorphWeights(version, path, where, o.MorphWeights); err != nil {
		return err
	}
	if err := validateNodeMasks(version, path, where, o.NodeMasks); err != nil {
		return err
	}
	if err := validateShaderParams(version, path, where, o.ShaderParams); err != nil {
		return err
	}
	if o.Tint != "" {
		if _, err := csscolor.Parse(o.Tint); err != nil {
			return fieldErr(at(path, "tint"), "sceneformat: %s tint %q: %w", where, o.Tint, err)
		}
	}
	if err := validateLight(version, path, where, o.Light); err != nil {
		return err
	}
	if err := validateCamera3D(version, path, where, o.Camera); err != nil {
		return err
	}
	if err := validateReflectionProbe(version, path, where, o.ReflectionProbe); err != nil {
		return err
	}
	if err := validatePlanarReflectionProbe(version, path, where, o.PlanarReflectionProbe); err != nil {
		return err
	}
	if err := validateLightProbeGrid(version, path, where, o.LightProbeGrid); err != nil {
		return err
	}
	if err := validateFogVolume(version, path, where, o.FogVolume); err != nil {
		return err
	}
	if err := validateDeform(version, path, where, o.Deform); err != nil {
		return err
	}
	if err := validateSmokeDomain(version, path, where, o, o.SmokeDomain); err != nil {
		return err
	}
	if err := validateLiquidDomain(version, path, where, o, o.LiquidDomain); err != nil {
		return err
	}
	if err := validateSoftBody3D(version, path, where, o.SoftBody3D); err != nil {
		return err
	}
	if err := validateCSG(path, where, o); err != nil {
		return err
	}
	if err := validateSkin(version, path, where, o); err != nil {
		return err
	}
	if err := validateSound(path, where, o); err != nil {
		return err
	}
	if err := validateScript(path, where, o); err != nil {
		return err
	}
	if lm := o.Lightmap; lm != nil && (!isFinite(lm.TexelScale) || lm.TexelScale < 0) {
		return fieldErr(at(path, "lightmap", "texelScale"), "sceneformat: %s lightmap texelScale %v must be finite and non-negative", where, lm.TexelScale)
	}
	if err := validateObjectPartitionFields(path, where, o); err != nil {
		return err
	}
	return validateModel(path, where, o)
}

// validateSound checks the sound emitter and sound zone attached to o.
func validateSound(p []string, where string, o *ObjectDoc) error {
	if s := o.Sound; s != nil {
		if o.Components != nil {
			if _, hasComp := o.Components[SoundComponentName]; hasComp {
				return fieldErr(at(p, "components", SoundComponentName), "sceneformat: %s sets both sound and components.%s", where, SoundComponentName)
			}
		}
		if s.Sound == "" || !validFilePath(s.Sound) {
			return fieldErr(at(p, "sound", "sound"), "sceneformat: %s sound %q must be a slash-separated path relative to the project root", where, s.Sound)
		}
		if !isFinite(s.Near) || s.Near < 0 {
			return fieldErr(at(p, "sound", "near"), "sceneformat: %s sound near %v must be finite and non-negative", where, s.Near)
		}
		if !isFinite(s.Far) || s.Far < 0 {
			return fieldErr(at(p, "sound", "far"), "sceneformat: %s sound far %v must be finite and non-negative", where, s.Far)
		}
		if s.Far > 0 && s.Near > s.Far {
			return fieldErr(at(p, "sound", "near"), "sceneformat: %s sound near %v must not exceed far %v", where, s.Near, s.Far)
		}
		if s.FarMode != "" && s.FarMode != "cull" && s.FarMode != "clamp" {
			return fieldErr(at(p, "sound", "farMode"), "sceneformat: %s sound farMode %q must be cull or clamp", where, s.FarMode)
		}
		if s.Rolloff != "" && s.Rolloff != "linear" && s.Rolloff != "inverse" && s.Rolloff != "exponential" {
			return fieldErr(at(p, "sound", "rolloff"), "sceneformat: %s sound rolloff %q must be linear, inverse, or exponential", where, s.Rolloff)
		}
		if !isFinite(s.RolloffFactor) || s.RolloffFactor < 0 {
			return fieldErr(at(p, "sound", "rolloffFactor"), "sceneformat: %s sound rolloffFactor %v must be finite and non-negative", where, s.RolloffFactor)
		}
		if !isFinite(s.PanWidth) || s.PanWidth < 0 {
			return fieldErr(at(p, "sound", "panWidth"), "sceneformat: %s sound panWidth %v must be finite and non-negative", where, s.PanWidth)
		}
		if s.PanningStrength != nil {
			v := *s.PanningStrength
			if !isFinite(v) || v < 0 || v > 1 {
				return fieldErr(at(p, "sound", "panningStrength"), "sceneformat: %s sound panningStrength %v must be in [0, 1]", where, v)
			}
		}
		if c := s.Cone; c != nil {
			const maxAngle = float32(maxConeAngleRad)
			if !isFinite(c.Inner) || c.Inner < 0 || c.Inner > maxAngle {
				return fieldErr(at(p, "sound", "cone", "inner"), "sceneformat: %s sound cone inner %v must be in [0, 2π]", where, c.Inner)
			}
			if !isFinite(c.Outer) || c.Outer < 0 || c.Outer > maxAngle {
				return fieldErr(at(p, "sound", "cone", "outer"), "sceneformat: %s sound cone outer %v must be in [0, 2π]", where, c.Outer)
			}
			if c.Inner > c.Outer {
				return fieldErr(at(p, "sound", "cone", "inner"), "sceneformat: %s sound cone inner %v must not exceed outer %v", where, c.Inner, c.Outer)
			}
			if !isFinite(c.OuterGain) || c.OuterGain < 0 || c.OuterGain > 1 {
				return fieldErr(at(p, "sound", "cone", "outerGain"), "sceneformat: %s sound cone outerGain %v must be in [0, 1]", where, c.OuterGain)
			}
		}
		if !isFinite(s.FarCutoffHz) || s.FarCutoffHz < 0 {
			return fieldErr(at(p, "sound", "farCutoffHz"), "sceneformat: %s sound farCutoffHz %v must be finite and non-negative", where, s.FarCutoffHz)
		}
		if !isFinite(s.Volume) || s.Volume < 0 || s.Volume > 1 {
			return fieldErr(at(p, "sound", "volume"), "sceneformat: %s sound volume %v must be in [0, 1]", where, s.Volume)
		}
		if !isFinite(s.SourceRadius) || s.SourceRadius < 0 {
			return fieldErr(at(p, "sound", "sourceRadius"), "sceneformat: %s sound sourceRadius %v must be finite and non-negative", where, s.SourceRadius)
		}
	}
	if z := o.SoundZone; z != nil {
		if z.Bus == "" {
			return fieldErr(at(p, "soundZone", "bus"), "sceneformat: %s soundZone requires a bus", where)
		}
		if !isFinite(z.Fade) || z.Fade < 0 {
			return fieldErr(at(p, "soundZone", "fade"), "sceneformat: %s soundZone fade %v must be finite and non-negative", where, z.Fade)
		}
		if !isFinite(z.ReverbSend) || z.ReverbSend < 0 || z.ReverbSend > 1 {
			return fieldErr(at(p, "soundZone", "reverbSend"), "sceneformat: %s soundZone reverbSend %v must be in [0, 1]", where, z.ReverbSend)
		}
		if !isFinite(z.Radius) || z.Radius < 0 {
			return fieldErr(at(p, "soundZone", "radius"), "sceneformat: %s soundZone radius %v must be finite and non-negative", where, z.Radius)
		}
		if !isFinite(z.Absorption) || z.Absorption < 0 || z.Absorption > 1 {
			return fieldErr(at(p, "soundZone", "absorption"), "sceneformat: %s soundZone absorption %v must be in [0, 1]", where, z.Absorption)
		}
		if !isFinite(z.EarlyReflections) || z.EarlyReflections < 0 || z.EarlyReflections > 1 {
			return fieldErr(at(p, "soundZone", "earlyReflections"), "sceneformat: %s soundZone earlyReflections %v must be in [0, 1]", where, z.EarlyReflections)
		}
		for i, dim := range z.Size {
			if !isFinite(dim) || dim < 0 {
				return fieldErr(at(p, "soundZone", "size", strconv.Itoa(i)), "sceneformat: %s soundZone size[%d] %v must be finite and non-negative", where, i, dim)
			}
		}
	}
	if sp := o.SoundPortal; sp != nil {
		for i, dim := range sp.Size {
			if !isFinite(dim) || dim < 0 {
				return fieldErr(at(p, "soundPortal", "size", strconv.Itoa(i)), "sceneformat: %s soundPortal size[%d] %v must be finite and non-negative", where, i, dim)
			}
		}
		if sp.Openness != nil {
			v := *sp.Openness
			if !isFinite(v) || v < 0 || v > 1 {
				return fieldErr(at(p, "soundPortal", "openness"), "sceneformat: %s soundPortal openness %v must be in [0, 1]", where, v)
			}
		}
	}
	if am := o.AcousticMaterial; am != nil {
		if am.Preset != "" && !validAcousticMaterialPreset(am.Preset) {
			return fieldErr(at(p, "acousticMaterial", "preset"), "sceneformat: %s acousticMaterial preset %q must be concrete, brick, wood, glass, metal, drywall, fabric, or foliage", where, am.Preset)
		}
		if am.Transmission != nil {
			v := *am.Transmission
			if !isFinite(v) || v < 0 || v > 1 {
				return fieldErr(at(p, "acousticMaterial", "transmission"), "sceneformat: %s acousticMaterial transmission %v must be in [0, 1]", where, v)
			}
		}
		if am.Absorption != nil {
			v := *am.Absorption
			if !isFinite(v) || v < 0 || v > 1 {
				return fieldErr(at(p, "acousticMaterial", "absorption"), "sceneformat: %s acousticMaterial absorption %v must be in [0, 1]", where, v)
			}
		}
		if am.LowPassHz != nil {
			v := *am.LowPassHz
			if !isFinite(v) || v < 0 {
				return fieldErr(at(p, "acousticMaterial", "lowPassHz"), "sceneformat: %s acousticMaterial lowPassHz %v must be finite and non-negative", where, v)
			}
		}
	}
	return nil
}

func validAcousticMaterialPreset(name string) bool {
	switch name {
	case "concrete", "brick", "wood", "glass", "metal", "drywall", "fabric", "foliage":
		return true
	default:
		return false
	}
}

func validateCSG(p []string, where string, o *ObjectDoc) error {
	if o.CSG == nil {
		return nil
	}
	c := o.CSG
	if c.Op != "" && c.Op != "union" && c.Op != "intersection" && c.Op != "subtract" {
		return fieldErr(at(p, "csg", "op"), "sceneformat: %s CSG op %q must be union, intersection or subtract", where, c.Op)
	}
	if c.Mode != "" && c.Mode != "depth" && c.Mode != "spin" && c.Mode != "path" {
		return fieldErr(at(p, "csg", "mode"), "sceneformat: %s CSG polygon mode %q must be depth, spin or path", where, c.Mode)
	}
	if c.Rotation != "" && c.Rotation != "polygon" && c.Rotation != "path" && c.Rotation != "pathFollow" {
		return fieldErr(at(p, "csg", "rotation"), "sceneformat: %s CSG polygon rotation %q must be polygon, path or pathFollow", where, c.Rotation)
	}
	if c.Align != "" && c.Align != "left" && c.Align != "center" && c.Align != "right" {
		return fieldErr(at(p, "csg", "align"), "sceneformat: %s CSG text align %q must be left, center or right", where, c.Align)
	}
	if c.Font != "" && (!validFilePath(c.Font) || !slices.Contains([]string{".ttf", ".otf"}, strings.ToLower(path.Ext(c.Font)))) {
		return fieldErr(at(p, "csg", "font"), "sceneformat: %s CSG text font %q must be a project-relative path to a .ttf or .otf file", where, c.Font)
	}
	if c.Shading != "" && c.Shading != "auto" && c.Shading != "flat" && c.Shading != "smooth" {
		return fieldErr(at(p, "csg", "shading"), "sceneformat: %s CSG shading %q must be auto, flat or smooth", where, c.Shading)
	}
	if c.SmoothAngle != nil {
		a := *c.SmoothAngle
		if !isFinite(a) || a <= 0 || a > 180 {
			return fieldErr(at(p, "csg", "smoothAngle"), "sceneformat: %s CSG smoothAngle %v must be finite and in (0, 180]", where, a)
		}
	}
	for _, item := range []struct {
		path  []string
		name  string
		value float32
	}{
		{[]string{"radius"}, "radius", c.Radius},
		{[]string{"tubeRadius"}, "tubeRadius", c.TubeRadius},
		{[]string{"topRadius"}, "topRadius", c.TopRadius},
		{[]string{"height"}, "height", c.Height},
		{[]string{"depth"}, "depth", c.Depth},
		{[]string{"spinDegrees"}, "spinDegrees", c.SpinDegrees},
		{[]string{"interval"}, "interval", c.Interval},
		{[]string{"fontSize"}, "fontSize", c.FontSize},
		{[]string{"lineSpacing"}, "lineSpacing", c.LineSpacing},
		{[]string{"size", "0"}, "size[0]", c.Size[0]},
		{[]string{"size", "1"}, "size[1]", c.Size[1]},
		{[]string{"size", "2"}, "size[2]", c.Size[2]},
	} {
		if !isFinite(item.value) || item.value < 0 {
			return fieldErr(at(at(p, "csg"), item.path...), "sceneformat: %s CSG %s must be finite and non-negative", where, item.name)
		}
	}
	if c.SpinDegrees > 360 {
		return fieldErr(at(p, "csg", "spinDegrees"), "sceneformat: %s CSG spinDegrees %v must be at most 360", where, c.SpinDegrees)
	}
	if c.Segments < 0 {
		return fieldErr(at(p, "csg", "segments"), "sceneformat: %s CSG segments %d must be non-negative", where, c.Segments)
	}
	if c.Rings < 0 {
		return fieldErr(at(p, "csg", "rings"), "sceneformat: %s CSG rings %d must be non-negative", where, c.Rings)
	}
	if c.SpinSides < 0 {
		return fieldErr(at(p, "csg", "spinSides"), "sceneformat: %s CSG spinSides %d must be non-negative", where, c.SpinSides)
	}
	if !isFinite(c.Bevel) || c.Bevel < 0 {
		return fieldErr(at(p, "csg", "bevel"), "sceneformat: %s CSG bevel %v must be finite and non-negative", where, c.Bevel)
	}
	if c.BevelSegments < 0 {
		return fieldErr(at(p, "csg", "bevelSegments"), "sceneformat: %s CSG bevelSegments %d must be non-negative", where, c.BevelSegments)
	}
	for i, pt := range c.Points {
		if !isFinite(pt[0]) || !isFinite(pt[1]) {
			return fieldErr(at(p, "csg", "points", strconv.Itoa(i)), "sceneformat: %s CSG points[%d] must be finite", where, i)
		}
	}
	if c.Shape != "box" && c.Bevel != 0 {
		return fieldErr(at(p, "csg", "bevel"), "sceneformat: %s CSG bevel applies only to shape box, not %q", where, c.Shape)
	}
	if c.Shape != "box" && c.BevelSegments != 0 {
		return fieldErr(at(p, "csg", "bevelSegments"), "sceneformat: %s CSG bevelSegments applies only to shape box, not %q", where, c.Shape)
	}
	if c.Shape != "polygon" && len(c.Holes) > 0 {
		return fieldErr(at(p, "csg", "holes"), "sceneformat: %s CSG holes applies only to shape polygon, not %q", where, c.Shape)
	}
	if c.Shape == "" {
		return nil
	}
	switch c.Shape {
	case "box", "plane":
		if c.Size[0] <= 0 || c.Size[1] <= 0 || c.Size[2] <= 0 {
			return fieldErr(at(p, "csg", "size"), "sceneformat: %s CSG %s size components must be positive", where, c.Shape)
		}
		if 2*c.Bevel >= min(c.Size[0], c.Size[1], c.Size[2]) {
			return fieldErr(at(p, "csg", "bevel"), "sceneformat: %s CSG bevel %v must be less than half of every box size component", where, c.Bevel)
		}
	case "sphere":
		if c.Radius <= 0 {
			return fieldErr(at(p, "csg", "radius"), "sceneformat: %s CSG sphere requires a positive radius", where)
		}
	case "cylinder", "cone":
		if (c.Radius <= 0 && c.TopRadius <= 0) || c.Height <= 0 {
			return fieldErr(at(p, "csg"), "sceneformat: %s CSG %s requires positive height and a positive radius or topRadius", where, c.Shape)
		}
	case "capsule":
		if c.Radius <= 0 || c.Height <= 0 {
			return fieldErr(at(p, "csg"), "sceneformat: %s CSG %s requires positive radius and height", where, c.Shape)
		}
	case "torus":
		if c.Radius <= 0 || c.TubeRadius <= 0 || c.TubeRadius >= c.Radius {
			return fieldErr(at(p, "csg"), "sceneformat: %s CSG torus requires 0 < tubeRadius < radius", where)
		}
	case "tube":
		if c.Radius <= 0 {
			return fieldErr(at(p, "csg", "radius"), "sceneformat: %s CSG tube requires a positive radius", where)
		}
		if c.Path == "" {
			return fieldErr(at(p, "csg", "path"), "sceneformat: %s CSG tube requires a path object ID", where)
		}
		for _, f := range []struct {
			name string
			set  bool
		}{
			{"points", len(c.Points) > 0},
			{"mode", c.Mode != ""},
			{"depth", c.Depth != 0},
			{"spinDegrees", c.SpinDegrees != 0},
			{"spinSides", c.SpinSides != 0},
			{"size", c.Size != [3]float32{}},
			{"height", c.Height != 0},
			{"topRadius", c.TopRadius != 0},
			{"tubeRadius", c.TubeRadius != 0},
		} {
			if f.set {
				return fieldErr(at(p, "csg", f.name), "sceneformat: %s CSG tube does not accept %s", where, f.name)
			}
		}
	case "polygon":
		if len(c.Points) < 3 {
			return fieldErr(at(p, "csg", "points"), "sceneformat: %s CSG polygon requires at least 3 points", where)
		}
		if err := validateCSGOutline(p, where, c); err != nil {
			return err
		}
		switch c.Mode {
		case "", "depth":
			if c.Depth <= 0 {
				return fieldErr(at(p, "csg", "depth"), "sceneformat: %s CSG polygon depth mode requires positive depth", where)
			}
		case "spin":
			// SpinDegrees == 0 defaults to 360; already verified <= 360 and non-negative.
		case "path":
			if c.Path == "" {
				return fieldErr(at(p, "csg", "path"), "sceneformat: %s CSG polygon path mode requires a path object ID", where)
			}
		}
	case "text":
		if c.Text == "" {
			return fieldErr(at(p, "csg", "text"), "sceneformat: %s CSG text requires non-empty text", where)
		}
		if c.FontSize <= 0 {
			return fieldErr(at(p, "csg", "fontSize"), "sceneformat: %s CSG text requires a positive fontSize", where)
		}
		if c.Depth <= 0 {
			return fieldErr(at(p, "csg", "depth"), "sceneformat: %s CSG text requires a positive depth", where)
		}
	case "mesh":
		if c.Mesh == "" || !validFilePath(c.Mesh) {
			return fieldErr(at(p, "csg", "mesh"), "sceneformat: %s CSG mesh %q must be a project-relative path", where, c.Mesh)
		}
	default:
		return fieldErr(at(p, "csg", "shape"), "sceneformat: %s CSG shape %q is unsupported", where, c.Shape)
	}
	return validateCSGShell(p, where, c)
}

// validateCSGShell checks a primitive's shell (CSGDoc.Shell) after its shape parameters are known to be valid: a supported shape, a finite positive thickness below the shape's closed-form limit, and unique open caps that the shape has.
func validateCSGShell(p []string, where string, c *CSGDoc) error {
	sh := c.Shell
	if sh == nil {
		return nil
	}
	if c.Shape != "box" && c.Shape != "sphere" && c.Shape != "cylinder" && c.Shape != "cone" && c.Shape != "capsule" {
		return fieldErr(at(p, "csg", "shell"), "sceneformat: %s CSG shell is only valid on a box, sphere, cylinder, cone or capsule, not a %s", where, c.Shape)
	}
	var openTop, openBottom bool
	for i, side := range sh.Open {
		ip := at(p, "csg", "shell", "open", strconv.Itoa(i))
		switch side {
		case "top", "bottom":
		default:
			return fieldErr(ip, "sceneformat: %s CSG shell open %q must be top or bottom", where, side)
		}
		if (side == "top" && openTop) || (side == "bottom" && openBottom) {
			return fieldErr(ip, "sceneformat: %s CSG shell open lists %s more than once", where, side)
		}
		if c.Shape == "sphere" || c.Shape == "capsule" {
			return fieldErr(ip, "sceneformat: %s CSG %s shell has no flat cap to open", where, c.Shape)
		}
		if c.Shape == "cylinder" || c.Shape == "cone" {
			// A cylinder's top radius is Radius unless TopRadius is set; a cone's top is a point unless TopRadius is set.
			top := c.TopRadius
			if top == 0 && c.Shape == "cylinder" {
				top = c.Radius
			}
			if (side == "top" && top == 0) || (side == "bottom" && c.Radius == 0) {
				return fieldErr(ip, "sceneformat: %s CSG %s shell cannot open its %s, which is a point", where, c.Shape, side)
			}
		}
		openTop = openTop || side == "top"
		openBottom = openBottom || side == "bottom"
	}
	t := sh.Thickness
	tp := at(p, "csg", "shell", "thickness")
	if !isFinite(t) || t <= 0 {
		return fieldErr(tp, "sceneformat: %s CSG shell thickness %v must be finite and positive", where, t)
	}
	// heightLimit is the largest thickness the Y extent h allows: half of it with both caps closed, all of it with one open, and no limit with both open.
	heightLimit := func(h float32) float32 {
		switch {
		case openTop && openBottom:
			return float32(math.Inf(1))
		case openTop || openBottom:
			return h
		}
		return h / 2
	}
	limit := float32(math.Inf(1))
	switch c.Shape {
	case "box":
		limit = min(c.Size[0]/2, c.Size[2]/2, heightLimit(c.Size[1]))
	case "sphere", "capsule":
		limit = c.Radius
	case "cylinder":
		if c.TopRadius == 0 || c.TopRadius == c.Radius {
			limit = min(c.Radius, heightLimit(c.Height))
		}
	}
	if t >= limit {
		return fieldErr(tp, "sceneformat: %s CSG %s shell thickness %v must be less than %v to leave an inner solid", where, c.Shape, t, limit)
	}
	return nil
}

// validateCSGOutline checks a polygon's points and optional holes with the rules pkg/world3d/csg builds it by (internal/csgpoly): simple outlines with non-zero area that do not cross or touch, holes strictly inside the outline and non-nested, total points within the limit, and in spin mode every outline point at X >= 0 with one at X > 0. A rule about one point is reported at that point, a whole-hole rule at csg.holes.<h>, and any other at csg.points.
func validateCSGOutline(p []string, where string, c *CSGDoc) error {
	outline := make([]csgpoly.Point, len(c.Points))
	for i, pt := range c.Points {
		outline[i] = csgpoly.Point{X: float64(pt[0]), Y: float64(pt[1])}
	}
	var holes [][]csgpoly.Point
	if len(c.Holes) > 0 {
		holes = make([][]csgpoly.Point, len(c.Holes))
		for h, ring := range c.Holes {
			pts := make([]csgpoly.Point, len(ring))
			for i, pt := range ring {
				pts[i] = csgpoly.Point{X: float64(pt[0]), Y: float64(pt[1])}
			}
			holes[h] = pts
		}
	}
	_, _, perr := csgpoly.NormalizeWithHoles(outline, holes)
	if perr == nil && c.Mode == "spin" {
		perr = csgpoly.CheckSpin(outline)
	}
	if perr == nil {
		return nil
	}
	if perr.Hole >= 0 {
		hp := at(p, "csg", "holes", strconv.Itoa(perr.Hole))
		if perr.Index >= 0 {
			return fieldErr(at(hp, strconv.Itoa(perr.Index)), "sceneformat: %s CSG %s", where, perr.Reason)
		}
		return fieldErr(hp, "sceneformat: %s CSG %s", where, perr.Reason)
	}
	if perr.Index >= 0 {
		return fieldErr(at(p, "csg", "points", strconv.Itoa(perr.Index)), "sceneformat: %s CSG %s", where, perr.Reason)
	}
	return fieldErr(at(p, "csg", "points"), "sceneformat: %s CSG %s", where, perr.Reason)
}

// validateCSGChildren checks that a CSG combiner has children to combine, a CSG primitive has none, and shading/smoothAngle appear only on root CSG objects. It runs on objects in the document only: an override replaces an instanced object's csg but not its children, so validateCSG cannot see them.
func validateCSGChildren(p []string, where string, o *ObjectDoc, inCSGCombiner bool) error {
	if o.CSG == nil {
		return nil
	}
	if inCSGCombiner {
		if o.CSG.Shading != "" {
			return fieldErr(at(p, "csg", "shading"), "sceneformat: %s CSG shading %q is only allowed on a root CSG object", where, o.CSG.Shading)
		}
		if o.CSG.SmoothAngle != nil {
			return fieldErr(at(p, "csg", "smoothAngle"), "sceneformat: %s CSG smoothAngle is only allowed on a root CSG object", where)
		}
	}
	if o.CSG.Shape == "" && len(o.Children) == 0 {
		return fieldErr(at(p, "csg"), "sceneformat: %s CSG combiners require at least one child", where)
	}
	if o.CSG.Shape != "" && len(o.Children) != 0 {
		return fieldErr(at(p, "children"), "sceneformat: %s CSG primitive %q cannot have children", where, o.CSG.Shape)
	}
	for i := range o.Children {
		// Only the CSG root's evaluated mesh is drawn, so subdividing a child would be dropped without a word; scenemodel subdivides the root's whole result.
		if ch := &o.Children[i]; ch.CSG != nil && ch.Subdivide != nil {
			return fieldErr(at(p, "children", strconv.Itoa(i), "subdivide"), "sceneformat: %s CSG child %q cannot set subdivide; set it on the CSG root", where, ch.ID)
		}
	}
	return nil
}

// validateSkin checks o.Skin's own fields and incompatibilities with other 3D geometry sources; cross-object joint existence and hierarchy checks run in validateSkins once every object ID is known.
func validateSkin(version int, p []string, where string, o *ObjectDoc) error {
	if o.Skin == nil {
		return nil
	}
	if version < 4 {
		return fieldErr(at(p, "skin"), "sceneformat: %s: skin needs version 4, not %d", where, version)
	}
	switch {
	case o.GridMap != "":
		return fieldErr(at(p, "skin"), "sceneformat: %s skin cannot be combined with gridMap %q", where, o.GridMap)
	case o.Terrain != "":
		return fieldErr(at(p, "skin"), "sceneformat: %s skin cannot be combined with terrain %q", where, o.Terrain)
	}
	s := o.Skin
	if len(s.Joints) == 0 {
		return fieldErr(at(p, "skin", "joints"), "sceneformat: %s skin requires at least one joint", where)
	}
	if len(s.Joints) > MaxSkinJoints {
		return fieldErr(at(p, "skin", "joints"), "sceneformat: %s skin has %d joints, exceeding maximum %d", where, len(s.Joints), MaxSkinJoints)
	}
	seen := make(map[string]struct{}, len(s.Joints))
	for i, jid := range s.Joints {
		if jid == "" {
			return fieldErr(at(p, "skin", "joints", strconv.Itoa(i)), "sceneformat: %s skin joint %d must not be empty", where, i)
		}
		if _, dup := seen[jid]; dup {
			return fieldErr(at(p, "skin", "joints", strconv.Itoa(i)), "sceneformat: %s skin repeats joint %q", where, jid)
		}
		seen[jid] = struct{}{}
	}
	if !isFinite(s.Radius) || s.Radius < 0 {
		return fieldErr(at(p, "skin", "radius"), "sceneformat: %s skin radius %v must be finite and non-negative", where, s.Radius)
	}
	if s.Subdivisions < 0 || s.Subdivisions > MaxSkinSubdivisions {
		return fieldErr(at(p, "skin", "subdivisions"), "sceneformat: %s skin subdivisions %d must be in [0, %d]", where, s.Subdivisions, MaxSkinSubdivisions)
	}
	return nil
}

// validateSkins checks whole-object and cross-object skin constraints across every layer: skin requires mesh, model or a root CSG object (not a CSG child inside a combiner), a joint may not be the skinned object itself or one of its descendants, and in a self-contained scene every joint ID must name an object of doc.
func validateSkins(doc *SceneDoc, ids map[string]struct{}) error {
	selfContained := !doc.RefersToScenes()
	var walk func(layer string, base []string, objs []ObjectDoc, inCSGCombiner bool) error
	walk = func(layer string, base []string, objs []ObjectDoc, inCSGCombiner bool) error {
		for i := range objs {
			o := &objs[i]
			if o.Skin == nil && len(o.Children) == 0 {
				continue
			}
			op := append(base, smallItoa(i))
			if o.Skin != nil {
				where := fmt.Sprintf("layer %q object %q", layer, o.ID)
				if inCSGCombiner && o.CSG != nil {
					return fieldErr(at(op, "skin"), "sceneformat: %s skin cannot be set on a CSG child inside a combiner", where)
				}
				if o.Mesh == "" && o.CSG == nil && o.Model == "" {
					return fieldErr(at(op, "skin"), "sceneformat: %s skin requires mesh, model or csg", where)
				}
				var descendants map[string]struct{}
				if len(o.Children) > 0 {
					descendants = make(map[string]struct{})
					WalkObjects(o.Children, func(c, _ *ObjectDoc) bool {
						descendants[c.ID] = struct{}{}
						return true
					})
				}
				for ji, jid := range o.Skin.Joints {
					if jid == o.ID {
						return fieldErr(at(op, "skin", "joints", strconv.Itoa(ji)), "sceneformat: %s skin joint %q cannot be the skinned object itself", where, jid)
					}
					if _, inside := descendants[jid]; inside {
						return fieldErr(at(op, "skin", "joints", strconv.Itoa(ji)), "sceneformat: %s skin joint %q cannot be a descendant of the skinned object", where, jid)
					}
					if selfContained {
						if _, ok := ids[jid]; !ok {
							return fieldErr(at(op, "skin", "joints", strconv.Itoa(ji)), "sceneformat: %s skin joint %q names no object of the scene", where, jid)
						}
					}
				}
			}
			if len(o.Children) > 0 {
				childInCombiner := o.CSG != nil && o.CSG.Shape == ""
				if err := walk(layer, append(op, "children"), o.Children, childInCombiner); err != nil {
					return err
				}
			}
		}
		return nil
	}
	var pathBuf [16]string
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if len(l.Objects) == 0 {
			continue
		}
		path := append(pathBuf[:0], "layers", smallItoa(li), "objects")
		if err := walk(l.Name, path, l.Objects, false); err != nil {
			return err
		}
	}
	return nil
}

// validateSprite3DClip checks the range, loop and view direction fields of s, the sprite3d record of the object at path.
func validateSprite3DClip(path []string, where string, s *Sprite3DDoc) error {
	if s.Directions < 0 {
		return fieldErr(at(path, "sprite3d", "directions"), "sceneformat: %s sprite3d directions %d must be non-negative", where, s.Directions)
	}
	directional := s.Directions >= 2
	switch s.DirectionAxis {
	case "", "rows", "columns":
	default:
		return fieldErr(at(path, "sprite3d", "directionAxis"), "sceneformat: %s sprite3d directionAxis %q must be rows or columns", where, s.DirectionAxis)
	}
	if !isFinite(s.DirectionOffset) {
		return fieldErr(at(path, "sprite3d", "directionOffset"), "sceneformat: %s sprite3d directionOffset must be finite", where)
	}
	if !directional {
		switch {
		case s.DirectionAxis != "":
			return fieldErr(at(path, "sprite3d", "directionAxis"), "sceneformat: %s sprite3d directionAxis requires directions of at least 2", where)
		case s.DirectionOffset != 0:
			return fieldErr(at(path, "sprite3d", "directionOffset"), "sceneformat: %s sprite3d directionOffset requires directions of at least 2", where)
		case s.Mirror:
			return fieldErr(at(path, "sprite3d", "mirror"), "sceneformat: %s sprite3d mirror requires directions of at least 2", where)
		}
	}
	if s.Mirror && s.Directions%2 != 0 {
		return fieldErr(at(path, "sprite3d", "mirror"), "sceneformat: %s sprite3d mirror requires an even number of directions, not %d", where, s.Directions)
	}
	cols, rows := s.Frames[0], s.Frames[1]
	if directional {
		if cols == 0 {
			return fieldErr(at(path, "sprite3d", "directions"), "sceneformat: %s sprite3d directions require frames", where)
		}
		bands, lines, axis := s.StoredDirections(), rows, "rows"
		if s.DirectionAxis == "columns" {
			lines, axis = cols, "columns"
		}
		if lines%bands != 0 {
			return fieldErr(at(path, "sprite3d", "directions"), "sceneformat: %s sprite3d frames hold %d %s, which do not split evenly into the %d stored directions", where, lines, axis, bands)
		}
	}
	if r := s.Range; r != nil {
		if cols == 0 {
			return fieldErr(at(path, "sprite3d", "range"), "sceneformat: %s sprite3d range requires frames", where)
		}
		cells := cols * rows / s.StoredDirections()
		first, count := r[0], r[1]
		if first < 0 || count < 1 || first > cells-count {
			return fieldErr(at(path, "sprite3d", "range"), "sceneformat: %s sprite3d range [%d, %d] must have a non-negative first cell and a positive count within the %d cells of a direction", where, first, count, cells)
		}
	}
	return nil
}

// validateFur checks the fields of f at path p in a scene of the given version.
func validateFur(version int, p []string, where string, f *FurDoc) error {
	if f.Count < 1 || f.Count > MaxFurCount {
		return fieldErr(at(p, "count"), "sceneformat: %s fur count %d must be in [1, %d]", where, f.Count, MaxFurCount)
	}
	if !isFinite(f.Length) || f.Length <= 0 {
		return fieldErr(at(p, "length"), "sceneformat: %s fur length %v must be finite and positive", where, f.Length)
	}
	for _, u := range []struct {
		name string
		v    float32
	}{{"lengthVariation", f.LengthVariation}, {"droop", f.Droop}, {"normalJitter", f.NormalJitter}, {"gravity", f.Gravity}} {
		if !isFinite(u.v) || u.v < 0 || u.v > 1 {
			return fieldErr(at(p, u.name), "sceneformat: %s fur %s %v must be in [0, 1]", where, u.name, u.v)
		}
	}
	if !isFinite(f.RootWidth) || f.RootWidth < 0 {
		return fieldErr(at(p, "rootWidth"), "sceneformat: %s fur rootWidth %v must be finite and non-negative", where, f.RootWidth)
	}
	if !isFinite(f.TipWidth) || f.TipWidth < 0 {
		return fieldErr(at(p, "tipWidth"), "sceneformat: %s fur tipWidth %v must be finite and non-negative", where, f.TipWidth)
	}
	if f.RootColor != "" {
		if _, err := parseHexColor(f.RootColor); err != nil {
			return fieldErr(at(p, "rootColor"), "sceneformat: %s fur rootColor %w", where, err)
		}
	}
	if f.TipColor != "" {
		if _, err := parseHexColor(f.TipColor); err != nil {
			return fieldErr(at(p, "tipColor"), "sceneformat: %s fur tipColor %w", where, err)
		}
	}
	if f.Segments < 0 || f.Segments > MaxFurSegments {
		return fieldErr(at(p, "segments"), "sceneformat: %s fur segments %d must be in [1, %d], or 0 for the default", where, f.Segments, MaxFurSegments)
	}
	for i, v := range f.Comb {
		if !isFinite(v) {
			return fieldErr(at(p, "comb", strconv.Itoa(i)), "sceneformat: %s fur comb %v must be finite", where, v)
		}
	}
	switch f.CombSpace {
	case "", FurCombSpaceObject, FurCombSpaceTangent:
	default:
		return fieldErr(at(p, "combSpace"), "sceneformat: %s fur combSpace %q is invalid (want object or tangent)", where, f.CombSpace)
	}
	if err := validateFurMask(at(p, "densityMap"), where, "densityMap", f.DensityMap); err != nil {
		return err
	}
	if err := validateFurMask(at(p, "lengthMap"), where, "lengthMap", f.LengthMap); err != nil {
		return err
	}
	if c := f.Clump; c != (FurClumpDoc{}) {
		if c.Count < 1 || c.Count > MaxFurCount {
			return fieldErr(at(p, "clump", "count"), "sceneformat: %s fur clump count %d must be in [1, %d]", where, c.Count, MaxFurCount)
		}
		if !isFinite(c.Strength) || c.Strength <= 0 || c.Strength > 1 {
			return fieldErr(at(p, "clump", "strength"), "sceneformat: %s fur clump strength %v must be greater than 0 and at most 1", where, c.Strength)
		}
	}
	if vr := f.VisibilityRange; vr != (VisibilityRangeDoc{}) {
		vp := at(p, "visibilityRange")
		if version < 4 {
			return fieldErr(vp, "sceneformat: %s: fur visibilityRange needs version 4, not %d", where, version)
		}
		if err := validateVisibilityRange(vp, where+" fur", &vr); err != nil {
			return err
		}
		if vr.Parent != "" {
			return fieldErr(at(vp, "parent"), "sceneformat: %s fur visibilityRange takes no parent; set it on the object's visibilityRange", where)
		}
	}
	return nil
}

// validateDecalLook checks the decal record d at path's angle fade, opacity, tint and texture region.
func validateDecalLook(path []string, where string, d *DecalDoc) error {
	if f := d.AngleFade; f != nil {
		start, end := f[0], f[1]
		if !isFinite(start) || !isFinite(end) || start < 0 || !(end > 0) || end > 90 || start > end {
			return fieldErr(at(path, "angleFade"), "sceneformat: %s decal angleFade [%g, %g] must be finite degrees with 0 <= start <= end and 0 < end <= 90", where, start, end)
		}
	}
	if d.Opacity != nil && (!isFinite(*d.Opacity) || *d.Opacity < 0 || *d.Opacity > 1) {
		return fieldErr(at(path, "opacity"), "sceneformat: %s decal opacity %g must be in [0, 1]", where, *d.Opacity)
	}
	if d.Tint != "" {
		if _, err := csscolor.Parse(d.Tint); err != nil {
			return fieldErr(at(path, "tint"), "sceneformat: %s decal tint: %w", where, err)
		}
	}
	if r := d.Region; r != nil {
		// The tolerance accepts a region whose decimal edges, such as 0.3 + 0.7, round just past 1.
		const eps = 1e-5
		if !isFinite(r[0]) || !isFinite(r[1]) || !isFinite(r[2]) || !isFinite(r[3]) || r[0] < 0 || r[1] < 0 || !(r[2] > 0) || !(r[3] > 0) || r[0]+r[2] > 1+eps || r[1]+r[3] > 1+eps {
			return fieldErr(at(path, "region"), "sceneformat: %s decal region %v must have a positive width and height and lie inside [0, 1]", where, *r)
		}
	}
	return nil
}

// validateFurMask checks the fur mask m, named name, at path p.
func validateFurMask(p []string, where, name string, m FurMaskDoc) error {
	if !m.IsSet() {
		return nil
	}
	vertex := strings.HasPrefix(m.Channel, "vertex.")
	switch m.Channel {
	case "", "r", "g", "b", "a", "vertex.r", "vertex.g", "vertex.b", "vertex.a":
	default:
		return fieldErr(at(p, "channel"), "sceneformat: %s fur %s channel %q is invalid (want r, g, b or a with image, or vertex.r, vertex.g, vertex.b or vertex.a)", where, name, m.Channel)
	}
	if m.Image == "" {
		if !vertex {
			return fieldErr(at(p, "image"), "sceneformat: %s fur %s needs an image, or a vertex.r, vertex.g, vertex.b or vertex.a channel", where, name)
		}
		return nil
	}
	if vertex {
		return fieldErr(at(p, "channel"), "sceneformat: %s fur %s channel %q reads vertex colors and takes no image", where, name, m.Channel)
	}
	if !validFilePath(m.Image) {
		return fieldErr(at(p, "image"), "sceneformat: %s fur %s image %q must be a slash-separated path relative to the project root", where, name, m.Image)
	}
	return nil
}

func validateScene3DAttachments(version int, path []string, where string, o *ObjectDoc) error {
	if d := o.Decal; d != nil {
		if d.Texture == "" || !validFilePath(d.Texture) {
			return fieldErr(at(path, "decal", "texture"), "sceneformat: %s decal texture %q must be a project-relative path", where, d.Texture)
		}
		if d.Normal != "" && !validFilePath(d.Normal) {
			return fieldErr(at(path, "decal", "normal"), "sceneformat: %s decal normal %q must be a project-relative path", where, d.Normal)
		}
		for i, v := range d.Size {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(path, "decal", "size", strconv.Itoa(i)), "sceneformat: %s decal size must be finite and non-negative", where)
			}
		}
		if !isFinite(d.Near) || !isFinite(d.Far) || d.Near < 0 || d.Far < 0 || (d.Far != 0 && d.Near > d.Far) {
			return fieldErr(at(path, "decal"), "sceneformat: %s decal near/far must be finite, non-negative and ordered", where)
		}
		if d.Layers < 0 {
			return fieldErr(at(path, "decal", "layers"), "sceneformat: %s decal layers %d must be a non-negative bit mask", where, d.Layers)
		}
		if err := validateDecalLook(at(path, "decal"), where, d); err != nil {
			return err
		}
	}
	if f := o.Fur; f != nil {
		if err := validateFur(version, at(path, "fur"), where, f); err != nil {
			return err
		}
		// An object linked to an HLOD parent hands its end band to the parent, which would overwrite the fur's own end, so the fur follows the object's range there.
		if f.VisibilityRange != (VisibilityRangeDoc{}) && o.VisibilityRange != nil && o.VisibilityRange.Parent != "" {
			return fieldErr(at(path, "fur", "visibilityRange"), "sceneformat: %s fur visibilityRange cannot be set on an object whose visibilityRange names parent %q", where, o.VisibilityRange.Parent)
		}
	}
	if p := o.Particles3D; p != nil {
		if (p.File == "") == (p.Effect == "") {
			return fieldErr(at(path, "particles3d"), "sceneformat: %s particles3d requires exactly one of file and effect", where)
		}
		file := p.File
		field := "file"
		if file == "" {
			file, field = p.Effect, "effect"
		}
		if !validFilePath(file) {
			return fieldErr(at(path, "particles3d", field), "sceneformat: %s particles3d %s %q must be a project-relative path", where, field, file)
		}
		if p.File != "" && len(p.Params) > 0 {
			return fieldErr(at(path, "particles3d", "params"), "sceneformat: %s particles3d params need effect, not file", where)
		}
		if !validParticlesOnFinished(p.OnFinished) {
			return fieldErr(at(path, "particles3d", "onFinished"), "sceneformat: %s particles3d onFinished %q must be none, disable, hide or destroy", where, p.OnFinished)
		}
		if !isFinite(p.CullMargin) || p.CullMargin < 0 {
			return fieldErr(at(path, "particles3d", "cullMargin"), "sceneformat: %s particles3d cullMargin must be finite and non-negative", where)
		}
		switch p.Offscreen {
		case "", "simulate", "pause":
		default:
			return fieldErr(at(path, "particles3d", "offscreen"), "sceneformat: %s particles3d offscreen %q must be simulate or pause", where, p.Offscreen)
		}
		if p.Attach != "" {
			if strings.TrimSpace(p.Attach) != p.Attach || strings.HasPrefix(p.Attach, "/") || strings.HasSuffix(p.Attach, "/") {
				return fieldErr(at(path, "particles3d", "attach"), "sceneformat: %s particles3d attach %q must be a valid node or socket path", where, p.Attach)
			}
			if idx := strings.LastIndexByte(p.Attach, '@'); idx >= 0 {
				if idx == 0 || idx == len(p.Attach)-1 || strings.HasSuffix(p.Attach[:idx], "/") {
					return fieldErr(at(path, "particles3d", "attach"), "sceneformat: %s particles3d attach %q must have a non-empty node path and socket name around '@'", where, p.Attach)
				}
			}
		}
	}
	if l := o.Label3D; l != nil {
		if l.Font != "" && !validFilePath(l.Font) {
			return fieldErr(at(path, "label3d", "font"), "sceneformat: %s label3d font %q must be a project-relative path", where, l.Font)
		}
		if !isFinite(l.Size) || l.Size < 0 {
			return fieldErr(at(path, "label3d", "size"), "sceneformat: %s label3d size must be finite and non-negative", where)
		}
		if l.Outline != "" {
			if _, err := csscolor.Parse(l.Outline); err != nil {
				return fieldErr(at(path, "label3d", "outline"), "sceneformat: %s label3d outline: %w", where, err)
			}
		}
		if !isFinite(l.Width) || l.Width < 0 {
			return fieldErr(at(path, "label3d", "width"), "sceneformat: %s label3d width must be finite and non-negative", where)
		}
		if !isFinite(l.Height) || l.Height < 0 {
			return fieldErr(at(path, "label3d", "height"), "sceneformat: %s label3d height must be finite and non-negative", where)
		}
		if !isFinite(l.LineSpacing) || l.LineSpacing < 0 {
			return fieldErr(at(path, "label3d", "lineSpacing"), "sceneformat: %s label3d lineSpacing must be finite and non-negative", where)
		}
		switch l.Align {
		case "", "left", "center", "right":
		default:
			return fieldErr(at(path, "label3d", "align"), "sceneformat: %s label3d align %q must be left, center or right", where, l.Align)
		}
		switch l.Fit {
		case "", "none":
			if l.Height > 0 {
				return fieldErr(at(path, "label3d", "height"), "sceneformat: %s label3d height requires fit: shrink", where)
			}
		case "shrink":
			if l.Width == 0 && l.Height == 0 {
				return fieldErr(at(path, "label3d", "fit"), "sceneformat: %s label3d fit: shrink requires a positive width or height", where)
			}
		default:
			return fieldErr(at(path, "label3d", "fit"), "sceneformat: %s label3d fit %q must be none or shrink", where, l.Fit)
		}
	}
	if s := o.Sprite3D; s != nil {
		if s.Texture == "" || !validFilePath(s.Texture) {
			return fieldErr(at(path, "sprite3d", "texture"), "sceneformat: %s sprite3d texture %q must be a project-relative path", where, s.Texture)
		}
		if (s.Frames[0] < 0 || s.Frames[1] < 0) || (s.Frames[0] == 0) != (s.Frames[1] == 0) || (s.Frames[0] != 0 && (s.Frames[0] < 1 || s.Frames[1] < 1)) {
			return fieldErr(at(path, "sprite3d", "frames"), "sceneformat: %s sprite3d frames must be omitted or positive in both axes", where)
		}
		if !isFinite(s.FPS) || s.FPS < 0 {
			return fieldErr(at(path, "sprite3d", "fps"), "sceneformat: %s sprite3d fps must be finite and non-negative", where)
		}
		if !isFinite(s.PixelSize) || s.PixelSize < 0 {
			return fieldErr(at(path, "sprite3d", "pixelSize"), "sceneformat: %s sprite3d pixelSize must be finite and non-negative", where)
		}
		switch s.Billboard {
		case "", "enabled", "axial", "fixed":
		default:
			return fieldErr(at(path, "sprite3d", "billboard"), "sceneformat: %s sprite3d billboard %q must be enabled, axial or fixed", where, s.Billboard)
		}
		if err := validateSprite3DClip(path, where, s); err != nil {
			return err
		}
	}
	if p := o.Path3D; p != nil {
		if len(p.Points) < 2 {
			return fieldErr(at(path, "path3d", "points"), "sceneformat: %s path3d needs at least two points", where)
		}
		for i, point := range p.Points {
			for axis, v := range point.P {
				if !isFinite(v) {
					return fieldErr(at(path, "path3d", "points", strconv.Itoa(i), "p", strconv.Itoa(axis)), "sceneformat: %s path3d point coordinates must be finite", where)
				}
			}
			for axis, v := range point.In {
				if !isFinite(v) {
					return fieldErr(at(path, "path3d", "points", strconv.Itoa(i), "in", strconv.Itoa(axis)), "sceneformat: %s path3d handles must be finite", where)
				}
			}
			for axis, v := range point.Out {
				if !isFinite(v) {
					return fieldErr(at(path, "path3d", "points", strconv.Itoa(i), "out", strconv.Itoa(axis)), "sceneformat: %s path3d handles must be finite", where)
				}
			}
			if !isFinite(point.Tilt) {
				return fieldErr(at(path, "path3d", "points", strconv.Itoa(i), "tilt"), "sceneformat: %s path3d tilt must be finite", where)
			}
		}
	}
	return nil
}

// The built-in primitives ObjectDoc.Mesh names.
const (
	// MeshBox is a 1 by 1 by 1 cube centered on the object's origin.
	MeshBox = "box"
	// MeshSphere is a sphere 1 across centered on the object's origin.
	MeshSphere = "sphere"
	// MeshPlane is a 1 by 1 square in the object's XZ plane, centered on its origin and facing +Y.
	MeshPlane = "plane"
	// MeshCapsule is a capsule 1 across and 2 tall along the object's Y axis, centered on its origin.
	MeshCapsule = "capsule"
	// MeshCylinder is a cylinder 1 across and 1 tall along the object's Y axis, centered on its origin.
	MeshCylinder = "cylinder"
)

// meshPrimitives are the values ObjectDoc.Mesh accepts, sorted.
var meshPrimitives = []string{MeshBox, MeshCapsule, MeshCylinder, MeshPlane, MeshSphere}

// MeshPrimitives returns the built-in primitive names ObjectDoc.Mesh accepts, sorted.
func MeshPrimitives() []string { return slices.Clone(meshPrimitives) }

// IsModelPath reports whether p names a model file by its extension, .gltf, .glb, .obj or .stl in any case, as ObjectDoc.Model requires.
func IsModelPath(p string) bool {
	ext := pathExt(p)
	switch len(ext) {
	case 4:
		return strings.EqualFold(ext, ".glb") || strings.EqualFold(ext, ".obj") || strings.EqualFold(ext, ".stl")
	case 5:
		return strings.EqualFold(ext, ".gltf")
	default:
		return false
	}
}

// IsGridMapPath reports whether p names a 3D grid map file by its extension, .gridmap.yaml or .gridmap.yml in any case, as ObjectDoc.GridMap requires.
func IsGridMapPath(p string) bool {
	return hasSuffixFold(p, ".gridmap.yaml") || hasSuffixFold(p, ".gridmap.yml")
}

// IsTerrainPath reports whether p names a terrain file.
func IsTerrainPath(p string) bool {
	return hasSuffixFold(p, ".terrain.yaml") || hasSuffixFold(p, ".terrain.yml")
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// MaxArrayCount is the largest ArrayDoc.Count a scene accepts, which bounds the nodes and drawables one object can expand into.
const MaxArrayCount = 4096

// validateArray checks the count range and the finiteness of a's vectors, found at path p in the document; where names its object in errors. It does not need the object's geometry, so it runs on overrides too.
func validateArray(p []string, where string, a *ArrayDoc) error {
	if a.Count < 1 || a.Count > MaxArrayCount {
		return fieldErr(at(p, "count"), "sceneformat: %s array count %d must be between 1 and %d", where, a.Count, MaxArrayCount)
	}
	for _, f := range []struct {
		name string
		v    [3]float32
	}{{"offset", a.Offset}, {"rotate", a.Rotate}, {"pivot", a.Pivot}} {
		for i, v := range f.v {
			if !isFinite(v) {
				return fieldErr(at(p, f.name, strconv.Itoa(i)), "sceneformat: %s array %s must be finite", where, f.name)
			}
		}
	}
	return nil
}

// validateModel checks the 3D look fields of o, found at path in the document; where names it in errors.
func validateModel(p []string, where string, o *ObjectDoc) error {
	if o.Array != nil {
		if err := validateArray(at(p, "array"), where, o.Array); err != nil {
			return err
		}
	}
	if o.Subdivide != nil {
		if o.Subdivide.Levels < 1 || o.Subdivide.Levels > 3 {
			return fieldErr(at(p, "subdivide", "levels"), "sceneformat: %s subdivide levels %d must be in [1, 3]", where, o.Subdivide.Levels)
		}
		if o.Model != "" {
			return fieldErr(at(p, "subdivide"), "sceneformat: %s names both subdivide and model %q; subdivide needs mesh or csg", where, o.Model)
		}
	}
	if o.ModelLightIntensity != nil && (!isFinite(*o.ModelLightIntensity) || *o.ModelLightIntensity < 0) {
		return fieldErr(at(p, "modelLightIntensity"), "sceneformat: %s modelLightIntensity %v must be finite and non-negative", where, *o.ModelLightIntensity)
	}
	if o.Mesh != "" && !slices.Contains(meshPrimitives, o.Mesh) {
		return fieldErr(at(p, "mesh"), "sceneformat: %s mesh %q is not a built-in primitive (want one of %s); name a glTF file in model instead", where, o.Mesh, strings.Join(meshPrimitives, ", "))
	}
	if o.Model != "" {
		if !validFilePath(o.Model) {
			return fieldErr(at(p, "model"), "sceneformat: %s model %q must be a slash-separated path relative to the project root", where, o.Model)
		}
		if !IsModelPath(o.Model) {
			return fieldErr(at(p, "model"), "sceneformat: %s model %q must be a model file ending in .gltf, .glb, .obj or .stl", where, o.Model)
		}
		if o.Mesh != "" {
			return fieldErr(at(p, "mesh"), "sceneformat: %s names both mesh %q and model %q; keep one", where, o.Mesh, o.Model)
		}
	}
	if o.GridMap != "" {
		if !validFilePath(o.GridMap) {
			return fieldErr(at(p, "gridMap"), "sceneformat: %s gridMap %q must be a slash-separated path relative to the project root", where, o.GridMap)
		}
		if !IsGridMapPath(o.GridMap) {
			return fieldErr(at(p, "gridMap"), "sceneformat: %s gridMap %q must be a grid map file ending in .gridmap.yaml or .gridmap.yml", where, o.GridMap)
		}
		if o.Mesh != "" {
			return fieldErr(at(p, "mesh"), "sceneformat: %s names both mesh %q and gridMap %q; keep one", where, o.Mesh, o.GridMap)
		}
		if o.Model != "" {
			return fieldErr(at(p, "model"), "sceneformat: %s names both model %q and gridMap %q; keep one", where, o.Model, o.GridMap)
		}
	}
	if o.Terrain != "" {
		if !validFilePath(o.Terrain) {
			return fieldErr(at(p, "terrain"), "sceneformat: %s terrain %q must be a slash-separated path relative to the project root", where, o.Terrain)
		}
		if !IsTerrainPath(o.Terrain) {
			return fieldErr(at(p, "terrain"), "sceneformat: %s terrain %q must be a terrain file ending in .terrain.yaml or .terrain.yml", where, o.Terrain)
		}
		if o.Mesh != "" || o.Model != "" || o.GridMap != "" {
			return fieldErr(at(p, "terrain"), "sceneformat: %s names terrain with another 3D geometry source; keep one", where)
		}
	}
	if o.Array != nil && (o.GridMap != "" || o.Terrain != "" || o.CSG != nil) {
		return fieldErr(at(p, "array"), "sceneformat: %s array cannot be combined with gridMap, terrain or csg", where)
	}
	if o.CSG != nil {
		// scenemodel builds the CSG node and nothing else, so another geometry source on the same object would be dropped without a word.
		switch {
		case o.Mesh != "":
			return fieldErr(at(p, "csg"), "sceneformat: %s names both csg and mesh %q; keep one", where, o.Mesh)
		case o.Model != "":
			return fieldErr(at(p, "csg"), "sceneformat: %s names both csg and model %q; keep one", where, o.Model)
		case o.GridMap != "":
			return fieldErr(at(p, "csg"), "sceneformat: %s names both csg and gridMap %q; keep one", where, o.GridMap)
		case o.Terrain != "":
			return fieldErr(at(p, "csg"), "sceneformat: %s names both csg and terrain %q; keep one", where, o.Terrain)
		}
	}
	if _, hasCloth := o.Components[Cloth3DComponentName]; hasCloth {
		switch {
		case o.Mesh != "":
			return fieldErr(at(p, "components", Cloth3DComponentName), "sceneformat: %s names both cloth3d and mesh %q; keep one", where, o.Mesh)
		case o.Model != "":
			return fieldErr(at(p, "components", Cloth3DComponentName), "sceneformat: %s names both cloth3d and model %q; keep one", where, o.Model)
		case o.GridMap != "":
			return fieldErr(at(p, "components", Cloth3DComponentName), "sceneformat: %s names both cloth3d and gridMap %q; keep one", where, o.GridMap)
		case o.Terrain != "":
			return fieldErr(at(p, "components", Cloth3DComponentName), "sceneformat: %s names both cloth3d and terrain %q; keep one", where, o.Terrain)
		case o.CSG != nil:
			return fieldErr(at(p, "components", Cloth3DComponentName), "sceneformat: %s names both cloth3d and csg; keep one", where)
		}
	}
	if o.ModelNode != "" && o.ModelMesh != "" {
		return fieldErr(at(p, "modelMesh"), "sceneformat: %s names both modelNode %q and modelMesh %q; keep one", where, o.ModelNode, o.ModelMesh)
	}
	if o.Occluder != nil {
		if err := validateOccluder(at(p, "occluder"), where, o.Occluder); err != nil {
			return err
		}
	}
	return nil
}

// validateOccluder checks the fields of occ at path p.
func validateOccluder(p []string, where string, occ *OccluderDoc) error {
	switch occ.Mode {
	case OccluderModel, OccluderMesh:
		if occ.Center != nil {
			return fieldErr(at(p, "center"), "sceneformat: %s occluder center requires mode %q", where, OccluderBox)
		}
		if occ.Size != nil {
			return fieldErr(at(p, "size"), "sceneformat: %s occluder size requires mode %q", where, OccluderBox)
		}
		if occ.Mode == OccluderModel {
			break
		}
		if occ.Model != "" {
			if !validFilePath(occ.Model) {
				return fieldErr(at(p, "model"), "sceneformat: %s occluder model %q must be a slash-separated path relative to the project root", where, occ.Model)
			}
			if !IsModelPath(occ.Model) {
				return fieldErr(at(p, "model"), "sceneformat: %s occluder model %q must be a model file ending in .gltf, .glb, .obj or .stl", where, occ.Model)
			}
		}
		if occ.Model == "" && occ.Node == "" {
			return fieldErr(at(p, "node"), "sceneformat: %s occluder mode %q needs node or model; to occlude with the geometry the object draws, use mode %q", where, OccluderMesh, OccluderModel)
		}
		return nil
	case OccluderBox:
		if occ.Center != nil {
			for _, v := range *occ.Center {
				if !isFinite(v) {
					return fieldErr(at(p, "center"), "sceneformat: %s occluder center must be finite", where)
				}
			}
		}
		if occ.Size != nil {
			for _, v := range *occ.Size {
				if !isFinite(v) {
					return fieldErr(at(p, "size"), "sceneformat: %s occluder size must be finite", where)
				}
			}
			if *occ.Size != ([3]float32{}) && (occ.Size[0] <= 0 || occ.Size[1] <= 0 || occ.Size[2] <= 0) {
				return fieldErr(at(p, "size"), "sceneformat: %s occluder size %v must have all positive axes or all zero", where, *occ.Size)
			}
		}
	default:
		return fieldErr(at(p, "mode"), "sceneformat: %s occluder mode %q must be %q, %q or %q", where, occ.Mode, OccluderModel, OccluderBox, OccluderMesh)
	}
	if occ.Model != "" {
		return fieldErr(at(p, "model"), "sceneformat: %s occluder model requires mode %q", where, OccluderMesh)
	}
	if occ.Node != "" {
		return fieldErr(at(p, "node"), "sceneformat: %s occluder node requires mode %q", where, OccluderMesh)
	}
	return nil
}

// CheckObjectModel checks the fields of o that say what it draws in 3D and how it occludes, as Validate checks them in a version 2 scene: Mesh is "" or one of MeshPrimitives, Model is "" or a slash-separated path to a .gltf or .glb file, Mesh and Model are not both set, nor CSG with Mesh, Model, GridMap or Terrain, nor ModelNode and ModelMesh, ModelNode, ModelMesh and MorphWeights require Model, Occluder (when set) is valid with mode "model" requiring Mesh or Model and mode "mesh" naming no model file requiring Model, and Array (when set) has a count from 1 to MaxArrayCount and finite vectors, requires Mesh or Model and is not combined with GridMap, Terrain or CSG. It does not check o's descendants, and lets a caller such as an editor refuse an object before it reaches a document.
func CheckObjectModel(o *ObjectDoc) error {
	where := fmt.Sprintf("object %q", o.ID)
	if err := validateModel(nil, where, o); err != nil {
		return err
	}
	if err := validateSkin(CurrentVersion, nil, where, o); err != nil {
		return err
	}
	return checkModelRefs(nil, where, o)
}

// checkModelRefs checks that o's ModelNode, ModelMesh, ModelLights, ModelLightIntensity, model-mode and mesh-mode Occluder and Fur refer to geometry o has, which an override may set alone on an object of another file and so is only checked on a whole object.
func checkModelRefs(p []string, where string, o *ObjectDoc) error {
	if o.Model == "" {
		switch {
		case o.ModelNode != "":
			return fieldErr(at(p, "modelNode"), "sceneformat: %s modelNode %q requires model", where, o.ModelNode)
		case o.ModelMesh != "":
			return fieldErr(at(p, "modelMesh"), "sceneformat: %s modelMesh %q requires model", where, o.ModelMesh)
		case len(o.MorphWeights) > 0:
			return fieldErr(at(p, "morphWeights"), "sceneformat: %s morphWeights requires model", where)
		case len(o.NodeMasks) > 0:
			return fieldErr(at(p, "nodeMasks"), "sceneformat: %s nodeMasks requires model", where)
		case o.ModelLights:
			return fieldErr(at(p, "modelLights"), "sceneformat: %s modelLights requires model", where)
		case o.ModelLightIntensity != nil:
			return fieldErr(at(p, "modelLightIntensity"), "sceneformat: %s modelLightIntensity requires model", where)
		}
	}
	if o.ModelMesh != "" && len(o.NodeMasks) > 0 {
		return fieldErr(at(p, "nodeMasks"), "sceneformat: %s nodeMasks cannot be combined with modelMesh", where)
	}
	if o.Occluder != nil && o.Occluder.Mode == OccluderModel && o.Mesh == "" && o.Model == "" {
		return fieldErr(at(p, "occluder", "mode"), "sceneformat: %s occluder mode %q requires mesh or model", where, OccluderModel)
	}
	if o.Occluder != nil && o.Occluder.Mode == OccluderMesh && o.Occluder.Model == "" && o.Model == "" {
		return fieldErr(at(p, "occluder", "node"), "sceneformat: %s occluder node %q requires model or occluder model", where, o.Occluder.Node)
	}
	if o.Occluder != nil && o.Occluder.Mode == OccluderMesh && o.Occluder.Model != "" && o.Occluder.Model == o.Model && o.Occluder.Node == "" {
		return fieldErr(at(p, "occluder", "node"), "sceneformat: %s occluder model %q is the model the object draws; name its occluder node, or use mode %q", where, o.Model, OccluderModel)
	}
	if o.Array != nil && o.Mesh == "" && o.Model == "" {
		return fieldErr(at(p, "array"), "sceneformat: %s array requires mesh or model", where)
	}
	if o.Subdivide != nil && o.Mesh == "" && o.CSG == nil {
		return fieldErr(at(p, "subdivide"), "sceneformat: %s subdivide requires mesh or csg", where)
	}
	if o.Skin != nil && o.Mesh == "" && o.CSG == nil && o.Model == "" {
		return fieldErr(at(p, "skin"), "sceneformat: %s skin requires mesh, model or csg", where)
	}
	if o.Fur != nil && o.Mesh == "" && o.Model == "" {
		return fieldErr(at(p, "fur"), "sceneformat: %s fur requires mesh or model", where)
	}
	return nil
}

// validateMorphWeights checks an object's or override's morph target weights, found at path p: version 4, non-empty keys and finite weights. Whether a key names a target of the model is checked by package scenemodel, which loads it.
func validateMorphWeights(version int, p []string, where string, weights map[string]float32) error {
	if weights == nil {
		return nil
	}
	if version < 4 {
		return fieldErr(at(p, "morphWeights"), "sceneformat: %s: morphWeights needs version 4, not %d", where, version)
	}
	if len(weights) == 0 {
		return nil
	}
	mp := at(p, "morphWeights")
	for _, name := range slices.Sorted(maps.Keys(weights)) {
		if strings.TrimSpace(name) == "" {
			return fieldErr(mp, "sceneformat: %s morphWeights contains an empty target name", where)
		}
		if !isFinite(weights[name]) {
			return fieldErr(at(mp, name), "sceneformat: %s morphWeights %q weight %v must be finite", where, name, weights[name])
		}
	}
	return nil
}

// NodeMasksDoc overrides the 3D light and shadow render-layer bitmasks for a glTF node (and its descendants) of a model object (ObjectDoc.NodeMasks). Version 4.
type NodeMasksDoc struct {
	// LightMask overrides the 32-bit 3D render-layer bitmask matched against lights' LightMask for this node and its descendants; nil inherits the nearest ancestor's LightMask (falling back to the object's Layers, or layer 1 when 0). Must be non-zero when set.
	LightMask *uint32 `yaml:"lightMask,omitempty" schema:"minimum=1"`
	// ShadowMask overrides the 32-bit 3D render-layer bitmask matched against lights' ShadowMask for this node and its descendants; nil inherits the nearest ancestor's ShadowMask (falling back to the object's Layers, or layer 1 when 0). Must be non-zero when set.
	ShadowMask *uint32 `yaml:"shadowMask,omitempty" schema:"minimum=1"`
}

// Clone returns a deep copy of n.
func (n NodeMasksDoc) Clone() NodeMasksDoc {
	return NodeMasksDoc{
		LightMask:  clonePtr(n.LightMask),
		ShadowMask: clonePtr(n.ShadowMask),
	}
}

// validateNodeMasks checks an object's or override's per-node 3D light/shadow masks, found at path p: version 4, non-empty node names, and at least one non-zero mask per entry. Whether each key names a node in the model is checked by package scenemodel, which loads it.
func validateNodeMasks(version int, p []string, where string, nodeMasks map[string]NodeMasksDoc) error {
	if nodeMasks == nil {
		return nil
	}
	if version < 4 {
		return fieldErr(at(p, "nodeMasks"), "sceneformat: %s: nodeMasks needs version 4, not %d", where, version)
	}
	if len(nodeMasks) == 0 {
		return nil
	}
	mp := at(p, "nodeMasks")
	for _, name := range slices.Sorted(maps.Keys(nodeMasks)) {
		if strings.TrimSpace(name) == "" {
			return fieldErr(mp, "sceneformat: %s nodeMasks contains an empty node name", where)
		}
		entry := nodeMasks[name]
		if entry.LightMask == nil && entry.ShadowMask == nil {
			return fieldErr(at(mp, name), "sceneformat: %s nodeMasks %q must set lightMask or shadowMask", where, name)
		}
		if entry.LightMask != nil && *entry.LightMask == 0 {
			return fieldErr(at(mp, name, "lightMask"), "sceneformat: %s nodeMasks %q lightMask must be non-zero", where, name)
		}
		if entry.ShadowMask != nil && *entry.ShadowMask == 0 {
			return fieldErr(at(mp, name, "shadowMask"), "sceneformat: %s nodeMasks %q shadowMask must be non-zero", where, name)
		}
	}
	return nil
}

func isFinite(v float32) bool {
	return math.Float32bits(v)&0x7f800000 != 0x7f800000
}

// validateLayerParallax checks the parallax and repeat fields version 3 added on a layer or layerOverride at path.
func validateLayerParallax(version int, path []string, where string, px, py *float32, repeatX, repeatY bool, repeatW, repeatH float32) error {
	if version < 3 {
		field := ""
		switch {
		case px != nil:
			field = "parallaxX"
		case py != nil:
			field = "parallaxY"
		case repeatX:
			field = "repeatX"
		case repeatY:
			field = "repeatY"
		case repeatW != 0:
			field = "repeatWidth"
		case repeatH != 0:
			field = "repeatHeight"
		}
		if field != "" {
			return fieldErr(at(path, field), "sceneformat: %s: parallaxX, parallaxY, repeatX, repeatY, repeatWidth and repeatHeight need version 3, not %d", where, version)
		}
		return nil
	}
	if px != nil && !isFinite(*px) {
		return fieldErr(at(path, "parallaxX"), "sceneformat: %s has non-finite parallaxX", where)
	}
	if py != nil && !isFinite(*py) {
		return fieldErr(at(path, "parallaxY"), "sceneformat: %s has non-finite parallaxY", where)
	}
	if !isFinite(repeatW) || repeatW < 0 {
		return fieldErr(at(path, "repeatWidth"), "sceneformat: %s repeatWidth %v must be finite and non-negative", where, repeatW)
	}
	if !isFinite(repeatH) || repeatH < 0 {
		return fieldErr(at(path, "repeatHeight"), "sceneformat: %s repeatHeight %v must be finite and non-negative", where, repeatH)
	}
	return nil
}

// validateLayerCameraControls checks the parallax scroll limits and FollowViewportScale fields on a layer or layerOverride at path.
func validateLayerCameraControls(path []string, where string, limitBeginX, limitBeginY, limitEndX, limitEndY *float32, followScale float32) error {
	if limitBeginX != nil && !isFinite(*limitBeginX) {
		return fieldErr(at(path, "limitBeginX"), "sceneformat: %s has non-finite limitBeginX", where)
	}
	if limitBeginY != nil && !isFinite(*limitBeginY) {
		return fieldErr(at(path, "limitBeginY"), "sceneformat: %s has non-finite limitBeginY", where)
	}
	if limitEndX != nil && !isFinite(*limitEndX) {
		return fieldErr(at(path, "limitEndX"), "sceneformat: %s has non-finite limitEndX", where)
	}
	if limitEndY != nil && !isFinite(*limitEndY) {
		return fieldErr(at(path, "limitEndY"), "sceneformat: %s has non-finite limitEndY", where)
	}
	if limitBeginX != nil && limitEndX != nil && *limitBeginX > *limitEndX {
		return fieldErr(at(path, "limitEndX"), "sceneformat: %s limitBeginX (%v) must be <= limitEndX (%v)", where, *limitBeginX, *limitEndX)
	}
	if limitBeginY != nil && limitEndY != nil && *limitBeginY > *limitEndY {
		return fieldErr(at(path, "limitEndY"), "sceneformat: %s limitBeginY (%v) must be <= limitEndY (%v)", where, *limitBeginY, *limitEndY)
	}
	if !isFinite(followScale) || followScale < 0 {
		return fieldErr(at(path, "followViewportScale"), "sceneformat: %s followViewportScale %v must be finite and non-negative", where, followScale)
	}
	return nil
}

// validateLayerAppearance checks the tint, opacity, autoscroll, scale, rotation, and visibilityLayers fields on a layer or layerOverride at path.
func validateLayerAppearance(path []string, where, tint string, opacity *float32, autoX, autoY float32, scale *float32, rotation float32, visLayers []string) error {
	if tint != "" {
		if _, err := parseHexColor(tint); err != nil {
			return fieldErr(at(path, "tint"), "sceneformat: %s tint %w", where, err)
		}
	}
	if opacity != nil && (!isFinite(*opacity) || *opacity < 0 || *opacity > 1) {
		return fieldErr(at(path, "opacity"), "sceneformat: %s opacity %v must be in [0, 1]", where, *opacity)
	}
	if !isFinite(autoX) {
		return fieldErr(at(path, "autoscrollX"), "sceneformat: %s has non-finite autoscrollX", where)
	}
	if !isFinite(autoY) {
		return fieldErr(at(path, "autoscrollY"), "sceneformat: %s has non-finite autoscrollY", where)
	}
	if scale != nil && !isFinite(*scale) {
		return fieldErr(at(path, "scale"), "sceneformat: %s has non-finite scale", where)
	}
	if !isFinite(rotation) {
		return fieldErr(at(path, "rotation"), "sceneformat: %s has non-finite rotation", where)
	}
	if len(visLayers) > 0 {
		if err := validateVisibilityLayerSlice(at(path, "visibilityLayers"), where, visLayers); err != nil {
			return err
		}
	}
	return nil
}

// validFilePath reports whether p is a slash-separated file path relative to the project root, the form material and scene references take.
func validFilePath(p string) bool {
	return fs.ValidPath(p) && p != "."
}
