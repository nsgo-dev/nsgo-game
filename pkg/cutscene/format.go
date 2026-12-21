package cutscene

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

const (
	fixCutscene = "write the cutscene as version 1 (video) or version 2 (video or timeline) YAML"
	fixDuration = `write a Go duration string such as "1.5s" or "250ms"`
)

const (
	// MinVersion is the oldest cutscene file format version this package reads and writes (video cutscenes only).
	MinVersion = 1
	// CurrentVersion is the newest cutscene file format version this package reads and writes. Version 2 adds timeline cutscenes alongside video cutscenes.
	CurrentVersion = 2
	// MaxNestingDepth is the maximum nesting depth of control-track nested cutscenes allowed by TimelinePlayer and assetcheck.
	MaxNestingDepth = 8

	// SchemaURL is where the JSON Schema of version 1 cutscene files is published.
	SchemaURL = "https://nsgo.games/schemas/cutscene.v1.json"
	// SchemaComment is a YAML language server comment pointing at SchemaURL.
	SchemaComment = "# yaml-language-server: $schema=" + SchemaURL
	// SchemaURLV2 is where the JSON Schema of version 2 cutscene files is published.
	SchemaURLV2 = "https://nsgo.games/schemas/cutscene.v2.json"
	// SchemaCommentV2 is the first line Encode writes for a version 2 cutscene file, pointing a YAML language server at SchemaURLV2.
	SchemaCommentV2 = "# yaml-language-server: $schema=" + SchemaURLV2
)

// SchemaCommentFor returns the YAML language server schema comment for version: SchemaComment for version 1 and SchemaCommentV2 for version 2.
func SchemaCommentFor(version int) string {
	if version >= 2 {
		return SchemaCommentV2
	}
	return SchemaComment
}

// Kind selects whether a cutscene plays a video or an in-engine timeline.
type Kind string

const (
	// KindVideo plays a pre-rendered video over the game view through core.Video.
	KindVideo Kind = "video"
	// KindTimeline runs camera, actor, dialogue, sound and music tracks against a scene on gameloop.Loop's fixed steps.
	KindTimeline Kind = "timeline"
)

// Fit says how a video cutscene's picture fits the screen.
type Fit string

const (
	// FitContain shows the whole picture, with bars where its shape differs from the screen's. It is the default.
	FitContain Fit = "contain"
	// FitCover fills the screen, cropping what overflows.
	FitCover Fit = "cover"
	// FitStretch fills the screen, distorting the picture.
	FitStretch Fit = "stretch"
)

// resizeMode is f as core.Video takes it.
func (f Fit) resizeMode() core.ResizeMode {
	switch f {
	case FitCover:
		return core.Cover
	case FitStretch:
		return core.Stretch
	default:
		return core.Contain
	}
}

// TrackKind selects what a timeline track's clips drive.
type TrackKind string

const (
	// TrackCamera drives the scene camera (hold on an object or point, pan to, follow).
	TrackCamera TrackKind = "camera"
	// TrackActor drives a named scene object (walk, play an animation state, drop, patrol).
	TrackActor TrackKind = "actor"
	// TrackDialogue drives timed localized dialogue lines by l10n key.
	TrackDialogue TrackKind = "dialogue"
	// TrackSound triggers one-shot sound effects.
	TrackSound TrackKind = "sound"
	// TrackMusic plays background music tracks with optional fade-in and fade-out.
	TrackMusic TrackKind = "music"
	// TrackSignal fires named markers with scalar arguments when playback crosses them.
	TrackSignal TrackKind = "signal"
	// TrackActivation shows a target scene object only while a clip on the track is active.
	TrackActivation TrackKind = "activation"
	// TrackAnimation plays authored resource.Animation clips or named glTF model animation clips on a target scene object with ease-in and ease-out weights.
	TrackAnimation TrackKind = "animation"
	// TrackControl plays time-synced nested timeline cutscene files or particle emitter definitions.
	TrackControl TrackKind = "control"
	// TrackIK poses a two-bone chain of 3D scene objects (upper, lower, end), or an arbitrary direct-child chain, so the end reaches a goal object or world point. 3D scenes only.
	TrackIK TrackKind = "ik"
	// TrackAim turns a 3D scene object to face a moving target object or world point.
	TrackAim TrackKind = "aim"
	// TrackSplineIK lays a chain of 3D scene objects of any length along a Path3D, each the direct child of the one before, keeping every bone's length; sliding the chain's distance along the path gives crawling motion. 3D scenes only.
	TrackSplineIK TrackKind = "splineik"
	// TrackRagdoll simulates the 3D scene object bone hierarchy under Target (carrying a ragdoll3d component) with physics3d.BuildRagdoll in deterministic fixed 1/60s steps so Seek and Update match bit-for-bit. 3D scenes only.
	TrackRagdoll TrackKind = "ragdoll"
	// TrackCopy makes a 3D scene object copy the world location, rotation or scale of another scene object on the axes each clip lists, blended by influence and ease weights. 3D scenes only.
	TrackCopy TrackKind = "copy"
	// TrackDriver computes a numeric channel from an expression.
	TrackDriver TrackKind = "driver"
	// TrackParent attaches a 3D scene object to another scene object for each clip's span without changing the scene document hierarchy. 3D scenes only.
	TrackParent TrackKind = "parent"
	// TrackSpring simulates secondary motion (lag, overshoot and settling) on a parent chain of 3D scene objects from root to tip, deterministically in time. 3D scenes only.
	TrackSpring TrackKind = "spring"
	// TrackSimulation replays a physics3d rigid-body simulation from an initial snapshot to timeline time at a fixed 60 Hz step. 3D scenes only.
	TrackSimulation TrackKind = "simulation"
	// TrackStretch points a 3D scene object's local axis at a moving target object or world point and scales it to the distance, preserving volume on the perpendicular axes. 3D scenes only.
	TrackStretch TrackKind = "stretch"
)

// SkipBehavior controls whether an unfired signal marker still fires when the player skips the cutscene.
type SkipBehavior string

const (
	// SkipIgnore leaves an unfired marker unfired when the cutscene is skipped. It is the default when omitted.
	SkipIgnore SkipBehavior = "ignore"
	// SkipFire fires an unfired marker in timeline order when the cutscene is skipped so world-state changes still happen.
	SkipFire SkipBehavior = "fire"
)

// Marker is one timed signal cue on a "signal" timeline track.
type Marker struct {
	// ID optionally identifies the marker for tools and editors; non-empty marker IDs must be unique within the cutscene.
	ID string `yaml:"id,omitempty"`
	// At is when the marker fires on the timeline, as a Go duration string such as "4.2s".
	At Duration `yaml:"at" schema:"required"`
	// Name is the signal name delivered to TimelineTarget.OnSignal, such as "gate_open".
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Args are optional named scalar arguments (string, finite number or boolean) passed to OnSignal, encoded in sorted key order.
	Args map[string]any `yaml:"args,omitempty"`
	// OnSkip controls whether an unfired marker fires when the player skips the cutscene: "ignore" (default) or "fire".
	OnSkip SkipBehavior `yaml:"onSkip,omitempty" schema:"enum=ignore|fire"`
}

// MarshalYAML encodes m with Args keys sorted in deterministic lexicographical order.
func (m Marker) MarshalYAML() (any, error) {
	type rawMarker Marker
	var doc yaml.Node
	if err := doc.Encode(rawMarker(m)); err != nil {
		return nil, err
	}
	n := unwrapYAMLDoc(&doc)
	if len(m.Args) > 0 {
		if err := replaceMappingValue(n, "args", m.Args); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// Action selects what a camera or actor clip does.
type Action string

const (
	// ActionHold holds the 2D camera on a target object or fixed coordinates.
	ActionHold Action = "hold"
	// ActionPan pans the 2D camera smoothly to a target object or fixed coordinates.
	ActionPan Action = "pan"
	// ActionFollow continuously tracks a target object with the 2D camera.
	ActionFollow Action = "follow"
	// ActionShot cuts the 3D camera to a fixed pose (pos plus lookAt, target or euler degrees, with optional fov).
	ActionShot Action = "shot"
	// ActionMove eases the 3D camera between two poses (fromPos/toPos, fromLookAt/toLookAt, fromEuler/toEuler or target, and optional fromFov/fov).
	ActionMove Action = "move"
	// ActionOrbit circles the 3D camera around a target object or lookAt point.
	ActionOrbit Action = "orbit"
	// ActionDolly moves the 3D camera along a Path3D object while looking at a target object, lookAt point or the path tangent/frame.
	ActionDolly Action = "dolly"
	// ActionShake adds deterministic seeded camera shake over the active 3D camera pose.
	ActionShake Action = "shake"
	// ActionUseCamera switches the 3D camera to a 3D camera object in the scene.
	ActionUseCamera Action = "useCamera"
	// ActionWalk moves a 2D actor between coordinates over the clip's duration.
	ActionWalk Action = "walk"
	// ActionState plays a named animation state on an actor while holding its position (works in both 2D and 3D scenes, with optional crossfade).
	ActionState Action = "state"
	// ActionDrop drops a 2D actor vertically from one coordinate to another.
	ActionDrop Action = "drop"
	// ActionPatrol moves a 2D actor back and forth between two coordinates.
	ActionPatrol Action = "patrol"
	// ActionMove3D moves a 3D actor (position, yaw/rotation or path orientation, and scale) along a straight line or a Path3D object.
	ActionMove3D Action = "move3d"
)

// Is2DOnly reports whether a is a 2D-only camera or actor action (refused in 3D scenes).
func (a Action) Is2DOnly() bool {
	switch a {
	case ActionHold, ActionPan, ActionFollow, ActionWalk, ActionDrop, ActionPatrol:
		return true
	default:
		return false
	}
}

// Is3DOnly reports whether a is a 3D-only camera or actor action (requiring a version 4+ 3D scene).
func (a Action) Is3DOnly() bool {
	switch a {
	case ActionShot, ActionMove, ActionOrbit, ActionDolly, ActionUseCamera, ActionShake, ActionMove3D:
		return true
	default:
		return false
	}
}

// Easing selects the interpolation curve of a timeline clip.
type Easing string

const (
	// EaseLinear interpolates at a constant rate. It is the default when omitted.
	EaseLinear Easing = "linear"
	// EaseIn starts slowly and accelerates using core.EaseIn.
	EaseIn Easing = "easeIn"
	// EaseOut starts quickly and decelerates using core.EaseOut.
	EaseOut Easing = "easeOut"
	// EaseInOut eases smoothly at both ends using core.EaseInOut.
	EaseInOut Easing = "easeInOut"
	// EaseHold holds the starting value until the end of the clip, then steps to the target value.
	EaseHold Easing = "hold"
)

// At evaluates e at normalized progress u in [0, 1]. A name other than the five Ease constants evaluates as resource.Interp(e).Eval(u); back_* and elastic_* overshoot, returning values outside [0, 1] mid-clip, though At(0) is 0 and At(1) is 1 for every name.
func (e Easing) At(u float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	switch e {
	case EaseIn:
		return core.EaseIn.At(u)
	case EaseOut:
		return core.EaseOut.At(u)
	case EaseInOut:
		return core.EaseInOut.At(u)
	case EaseHold:
		return 0
	default:
		return resource.Interp(e).Eval(u)
	}
}

// Blend selects how an animation track clip combines its keyed values with the pose below it.
type Blend string

const (
	// BlendReplace writes the keyed values, blending from the pose below during ease-in and ease-out.
	BlendReplace Blend = "replace"
	// BlendAdd adds keyed offsets to the pose below. Scale keys use 1 as the identity value.
	BlendAdd Blend = "add"
)

// Track is one lane on a timeline cutscene (camera, actor, dialogue, sound, music, signal, activation, animation, control, ik, aim, splineik, ragdoll, copy, driver, parent, spring, simulation, stretch or a registered custom kind) holding timed clips or signal markers.
type Track struct {
	// ID optionally identifies the track for tools and editors; non-empty track IDs must be unique within the cutscene.
	ID string `yaml:"id,omitempty"`
	// Name is an optional human-readable display label for the track.
	Name string `yaml:"name,omitempty"`
	// Kind selects what the track drives: "camera", "actor", "dialogue", "sound", "music", "signal", "activation", "animation", "control", "ik", "aim", "splineik", "ragdoll", "copy", "driver", "parent", "spring", "simulation", "stretch" or a registered "<namespace>.<name>" track kind.
	Kind TrackKind `yaml:"kind" schema:"required,minLength=1"`
	// Target is the scene object ID driven by an "actor", "activation", "animation", "aim", "ragdoll", "copy", "driver" or "parent" track (required for those kinds), or an optional target object ID on a "control", "sound" or custom track.
	Target string `yaml:"target,omitempty"`
	// Property is the channel a "driver" track writes on its target: x, y, posZ, originX, originY, rotation, rotX, rotY, rotZ, scaleX, scaleY, scaleZ, alpha or <component>.<field> (required on "driver" tracks, refused on others).
	Property string `yaml:"property,omitempty"`
	// Expr is the number-valued pkg/expr expression a "driver" track evaluates (required on "driver" tracks, refused on others).
	Expr string `yaml:"expr,omitempty"`
	// Vars maps identifier-safe aliases to "<objectID>.<channel>" references that a "driver" track's expression may read, for object IDs that are not identifier-safe (optional on "driver" tracks, refused on others).
	Vars map[string]string `yaml:"vars,omitempty"`
	// Upper is the scene object ID of the first joint of an "ik" track's chain (the hip or shoulder), whose local rotation the track turns (required on "ik" tracks, refused on others).
	Upper string `yaml:"upper,omitempty"`
	// Lower is the scene object ID of the middle joint of an "ik" track's chain (the knee or elbow), a direct child of Upper, whose local rotation the track turns (required on "ik" tracks, refused on others).
	Lower string `yaml:"lower,omitempty"`
	// End is the scene object ID of the end of an "ik" track's chain (the ankle or wrist), a direct child of Lower, which the track places on the goal; its own rotation is left alone (required on "ik" tracks, refused on others).
	End string `yaml:"end,omitempty"`
	// Limits constrains the local rotations of upper and lower on a two-bone "ik" track, at most one entry per joint (optional on two-bone "ik" tracks, refused on chain "ik" tracks and on others).
	Limits []IKLimit `yaml:"limits,omitempty"`
	// Chain lists scene object IDs root first, each the direct child of the one before; the last is the tip, whose own rotation is left alone. On an "ik" track it names an arbitrary chain of at least three objects, mutually exclusive with upper, lower and end; on a "splineik" track it names the chain laid along the path, at least two objects and required. Refused on other tracks.
	Chain []string `yaml:"chain,omitempty,flow" schema:"minItems=2"`
	// Solver selects the chain solver, fabrik (default) or ccd.
	Solver string `yaml:"solver,omitempty" schema:"enum=fabrik|ccd"`
	// Iterations is the maximum number of chain solver sweeps. Values <= 0 use the solver default.
	Iterations int `yaml:"iterations,omitempty" schema:"minimum=1,maximum=64"`
	// Tolerance is the world-space distance at which a chain solver stops early. Values <= 0 use the solver default.
	Tolerance float32 `yaml:"tolerance,omitempty" schema:"minimum=0"`
	// Root is the scene object ID of the first joint of a "spring" track's chain, whose local rotation the track simulates (required on "spring" tracks, refused on others).
	Root string `yaml:"root,omitempty"`
	// Tip is the scene object ID of the last object of a "spring" track's chain, a descendant of Root; it gives the last segment's end and its own rotation is left alone (required on "spring" tracks, refused on others).
	Tip string `yaml:"tip,omitempty"`
	// Spring holds the physical parameters and optional colliders of a "spring" track (required on "spring" tracks, refused on others).
	Spring *SpringSettings `yaml:"spring,omitempty"`
	// Object is the scene object ID stretched by a "stretch" track; its origin is the fixed end (required on "stretch" tracks, refused on others).
	Object string `yaml:"object,omitempty"`
	// Axis selects the local axis of Object that aims at the target and stretches on a "stretch" track: "x", "y" (default), "z", "-x", "-y" or "-z" (optional on "stretch" tracks, refused on others).
	Axis string `yaml:"axis,omitempty" schema:"enum=x|y|z|-x|-y|-z"`
	// Volume selects how a "stretch" track scales the axes perpendicular to Axis to preserve volume: "xz" (default, both other axes), "x" or "z" (one other axis), or "none" (optional on "stretch" tracks, refused on others).
	Volume string `yaml:"volume,omitempty" schema:"enum=xz|x|z|none"`
	// RestLength is the optional rest distance (positive, in parent units) from Object's origin to its goal on a "stretch" track; when omitted, captured from the first clip's goal at NewTimelinePlayer (optional on "stretch" tracks, refused on others).
	RestLength *float32 `yaml:"restLength,omitempty" schema:"exclusiveMinimum=0"`
	// Group is the default mixer group for audio clips on a "sound" or "music" track (defaults to "sfx" for sound and "music" for music).
	Group string `yaml:"group,omitempty"`
	// Clips are the timed clips on this track, in non-decreasing start order. Omitted on "signal" tracks.
	Clips []Clip `yaml:"clips,omitempty"`
	// Markers are the timed signal cues on a "signal" track, in non-decreasing time order. Omitted on non-signal tracks.
	Markers []Marker `yaml:"markers,omitempty"`
}

// IKLimit constrains one joint of an "ik" track relative to its local rotation at NewTimelinePlayer, enforced by the two-bone solver. With Axis it is a hinge; without it, a swing cone.
type IKLimit struct {
	// Joint is the scene object ID of the limited joint, the track's upper or lower.
	Joint string `yaml:"joint" schema:"required,minLength=1"`
	// Axis is the hinge axis [x, y, z] in the joint's local space (non-zero, need not be unit length); the rotation about it is clamped to [Min, Max] and any rotation off it is removed. Omit it for a swing cone.
	Axis *[3]float32 `yaml:"axis,omitempty,flow"`
	// Min is a hinge's lowest angle in degrees, -180 to Max (defaults to -180); a swing cone refuses it.
	Min *float32 `yaml:"min,omitempty"`
	// Max is a hinge's highest angle in degrees, Min to 180, or a swing cone's largest total swing in degrees, above 0 and at most 180.
	Max *float32 `yaml:"max" schema:"required"`
}

// SpringSettings configures deterministic secondary motion for a spring track.
type SpringSettings struct {
	// Stiffness pulls each joint back toward the pose the other tracks give (>= 0).
	Stiffness float32 `yaml:"stiffness,omitempty" schema:"minimum=0"`
	// Drag is the per-step velocity damping in [0, 1].
	Drag float32 `yaml:"drag,omitempty" schema:"minimum=0,maximum=1"`
	// Gravity is the world-space gravity acceleration as [x, y, z].
	Gravity *[3]float32 `yaml:"gravity,omitempty,flow"`
	// Radius is each joint's hit radius against the colliders (>= 0).
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Wind is an optional world-space force as [x, y, z].
	Wind *[3]float32 `yaml:"wind,omitempty,flow"`
	// Colliders are optional spheres on other scene objects that the chain's joints cannot enter.
	Colliders []SpringCollider `yaml:"colliders,omitempty"`
}

// SpringCollider describes a spherical collider used by a spring track.
type SpringCollider struct {
	// Object is the scene object ID the sphere follows; it must not be part of the chain.
	Object string `yaml:"object" schema:"required,minLength=1"`
	// Radius is the sphere's radius in the object's local units, scaled by the object's world scale (>= 0).
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Offset is the sphere's center in the object's local space as [x, y, z] (defaults to the origin).
	Offset *[3]float32 `yaml:"offset,omitempty,flow"`
}

// Clip is one timed action or cue on a cutscene timeline track.
type Clip struct {
	// ID optionally identifies the clip for tools and editors; non-empty clip IDs must be unique within the cutscene.
	ID string `yaml:"id,omitempty"`
	// Label is an optional human-readable label for the clip.
	Label string `yaml:"label,omitempty"`
	// Start is when the clip begins on the timeline, as a Go duration string such as "1.6s".
	Start Duration `yaml:"start" schema:"required"`
	// Duration is how long the clip lasts, as a Go duration string such as "2.4s".
	Duration Duration `yaml:"duration" schema:"required"`
	// Easing is the interpolation curve for motion, camera pans and blend ramps: "linear" (default), "easeIn", "easeOut", "easeInOut", "hold", or a named resource interp that needs no key handles ("smooth", "step", and "sine", "quad", "cubic", "quart", "quint", "expo", "circ", "back", "bounce" or "elastic" with "_in", "_out" or "_in_out"). "bezier" is refused because a clip has no key handles.
	Easing Easing `yaml:"easing,omitempty" schema:"enum=linear|easeIn|easeOut|easeInOut|hold|smooth|step|sine_in|sine_out|sine_in_out|quad_in|quad_out|quad_in_out|cubic_in|cubic_out|cubic_in_out|quart_in|quart_out|quart_in_out|quint_in|quint_out|quint_in_out|expo_in|expo_out|expo_in_out|circ_in|circ_out|circ_in_out|back_in|back_out|back_in_out|bounce_in|bounce_out|bounce_in_out|elastic_in|elastic_out|elastic_in_out"`
	// Action selects the operation on a camera track ("hold", "pan", "follow" in 2D; "shot", "move", "orbit", "dolly", "useCamera", "shake" in 3D) or actor track ("walk", "state", "drop", "patrol" in 2D; "move3d", "state" in 3D).
	Action Action `yaml:"action,omitempty" schema:"enum=hold|pan|follow|shot|move|orbit|dolly|useCamera|shake|walk|state|drop|patrol|move3d"`
	// Target is the scene object ID a camera clip holds on, pans to, follows, looks at, orbits or activates ("useCamera"), the goal object whose world position an "ik", "aim" or "stretch" clip uses, the source object whose world transform a "copy" clip copies, or an optional target object ID for a particle control or "sound" lip-sync clip.
	Target string `yaml:"target,omitempty"`
	// Location lists the world location axes a "copy" clip copies from its source, as distinct letters from "xyz" such as "xz"; empty leaves location alone.
	Location string `yaml:"location,omitempty"`
	// Rotation lists the world rotation axes a "copy" clip copies from its source, as distinct letters from "xyz" in the scene's rotX/rotY/rotZ convention; "xyz" copies the full rotation, and empty leaves rotation alone.
	Rotation string `yaml:"rotation,omitempty"`
	// Scale lists the world scale axes a "copy" clip copies from its source, as distinct letters from "xyz"; empty leaves scale alone.
	Scale string `yaml:"scale,omitempty"`
	// Mix selects how a "copy" clip combines the copied values with the object's own pose: "replace" (default) or "add".
	Mix string `yaml:"mix,omitempty" schema:"enum=replace|add"`
	// Influence is the constant weight of a "copy" clip in (0, 1], multiplied by its ease weight; omitted means 1.
	Influence *float32 `yaml:"influence,omitempty" schema:"exclusiveMinimum=0,maximum=1"`
	// FromX is the optional starting X coordinate for a 2D camera pan or a 2D actor walk, drop or patrol clip.
	FromX *float32 `yaml:"fromX,omitempty"`
	// FromY is the optional starting Y coordinate for a 2D camera pan or a 2D actor walk, drop or patrol clip.
	FromY *float32 `yaml:"fromY,omitempty"`
	// ToX is the destination X coordinate for a 2D camera hold/pan or a 2D actor walk, drop or patrol clip.
	ToX *float32 `yaml:"toX,omitempty"`
	// ToY is the destination Y coordinate for a 2D camera hold/pan or a 2D actor walk, drop or patrol clip.
	ToY *float32 `yaml:"toY,omitempty"`
	// OffsetX is an optional horizontal 2D offset applied on camera clips or particle control clips.
	OffsetX float32 `yaml:"offsetX,omitempty"`
	// OffsetY is an optional vertical 2D offset applied on camera clips or particle control clips.
	OffsetY float32 `yaml:"offsetY,omitempty"`
	// Zoom is the optional target 2D camera zoom factor (positive) on a 2D camera clip.
	Zoom *float32 `yaml:"zoom,omitempty" schema:"exclusiveMinimum=0"`
	// Pos is the 3D world position [x, y, z] for a 3D camera "shot" clip, or the optional local offset [x, y, z] from parent on a "parent" clip with keepWorld: false.
	Pos *[3]float32 `yaml:"pos,omitempty,flow"`
	// LookAt is the 3D world look-at point [x, y, z] for a 3D camera "shot", "orbit" or "dolly" clip.
	LookAt *[3]float32 `yaml:"lookAt,omitempty,flow"`
	// Euler is the 3D orientation [pitch, yaw, roll] in degrees for a 3D camera "shot" clip, or the optional local rotation [pitch, yaw, roll] in degrees relative to parent on a "parent" clip with keepWorld: false.
	Euler *[3]float32 `yaml:"euler,omitempty,flow"`
	// FromPos is the optional starting 3D position [x, y, z] for a 3D camera "move" or 3D actor "move3d" clip; defaults to the previous pose when omitted.
	FromPos *[3]float32 `yaml:"fromPos,omitempty,flow"`
	// ToPos is the destination 3D position [x, y, z] for a 3D camera "move" or 3D actor "move3d" clip.
	ToPos *[3]float32 `yaml:"toPos,omitempty,flow"`
	// FromLookAt is the optional starting 3D look-at point [x, y, z] for a 3D camera "move" clip.
	FromLookAt *[3]float32 `yaml:"fromLookAt,omitempty,flow"`
	// ToLookAt is the destination 3D look-at point [x, y, z] for a 3D camera "move" clip.
	ToLookAt *[3]float32 `yaml:"toLookAt,omitempty,flow"`
	// FromEuler is the optional starting 3D orientation [pitch, yaw, roll] in degrees for a 3D camera "move" clip.
	FromEuler *[3]float32 `yaml:"fromEuler,omitempty,flow"`
	// ToEuler is the destination 3D orientation [pitch, yaw, roll] in degrees for a 3D camera "move" clip.
	ToEuler *[3]float32 `yaml:"toEuler,omitempty,flow"`
	// Offset is an optional 3D world-space offset [x, y, z] added to a 3D camera clip's or "aim" clip's target object position, to the location a "copy" clip copies (on its listed location axes only), or an optional 3D local-space offset [x, y, z] on a "control" track particles3d clip (world-space when no target is set).
	Offset *[3]float32 `yaml:"offset,omitempty,flow"`
	// ShakePosAmplitude is the optional per-axis world-space position amplitude [x, y, z] (non-negative) of a 3D camera "shake" clip; it defaults to camera.DefaultImpulseProfile's.
	ShakePosAmplitude *[3]float32 `yaml:"posAmplitude,omitempty,flow"`
	// ShakeRotAmplitude is the optional pitch, yaw and roll amplitude in degrees [x, y, z] (non-negative) of a 3D camera "shake" clip; it defaults to camera.DefaultImpulseProfile's.
	ShakeRotAmplitude *[3]float32 `yaml:"rotAmplitude,omitempty,flow"`
	// ShakeFrequency is the optional noise frequency in cycles per second (positive) of a 3D camera "shake" clip; it defaults to 18.
	ShakeFrequency *float32 `yaml:"frequency,omitempty" schema:"exclusiveMinimum=0"`
	// ShakeDecay is the optional strength lost per second (non-negative; 0 keeps the strength constant) of a 3D camera "shake" clip; it defaults to 2.5.
	ShakeDecay *float32 `yaml:"decay,omitempty" schema:"minimum=0"`
	// ShakeStrength is the optional initial strength (non-negative) of a 3D camera "shake" clip; amplitudes scale with its square. It defaults to 1.
	ShakeStrength *float32 `yaml:"strength,omitempty" schema:"minimum=0"`
	// ShakeSeed selects the deterministic noise pattern of a 3D camera "shake" clip; 0 uses a fixed default seed.
	ShakeSeed uint64 `yaml:"seed,omitempty"`
	// FOV is the optional vertical field of view in degrees, in (0, 180), for 3D camera clips ("shot", "move", "orbit", "dolly", "useCamera").
	FOV *float32 `yaml:"fov,omitempty" schema:"exclusiveMinimum=0,exclusiveMaximum=180"`
	// FromFOV is the optional starting vertical field of view in degrees, in (0, 180), for a 3D camera "move" clip.
	FromFOV *float32 `yaml:"fromFov,omitempty" schema:"exclusiveMinimum=0,exclusiveMaximum=180"`
	// FocalLength is the optional perspective lens focal length in millimetres (positive) for 3D camera clips ("shot", "move", "orbit", "dolly", "useCamera"); mutually exclusive with FOV.
	FocalLength *float32 `yaml:"focalLength,omitempty" schema:"exclusiveMinimum=0"`
	// FromFocalLength is the optional starting perspective lens focal length in millimetres (positive) for a 3D camera "move" clip; mutually exclusive with FromFOV and requires FocalLength.
	FromFocalLength *float32 `yaml:"fromFocalLength,omitempty" schema:"exclusiveMinimum=0"`
	// SensorWidth and SensorHeight are optional physical sensor dimensions in millimetres (positive, defaulting to 36 and 24) when FocalLength is set.
	SensorWidth  *float32 `yaml:"sensorWidth,omitempty" schema:"exclusiveMinimum=0"`
	SensorHeight *float32 `yaml:"sensorHeight,omitempty" schema:"exclusiveMinimum=0"`
	// SensorFit selects "auto", "horizontal" or "vertical" sensor fitting when FocalLength is set; empty defaults to "auto".
	SensorFit scene3d.SensorFit `yaml:"sensorFit,omitempty" schema:"enum=auto|horizontal|vertical"`
	// Path names a Path3D scene object ID followed by a 3D camera "dolly" clip, a 3D actor "move3d" clip or a "splineik" clip.
	Path string `yaml:"path,omitempty"`
	// Orient selects how a path-following move3d or dolly clip aligns its rotation. Empty defaults to yaw for move3d and level for dolly.
	Orient string `yaml:"orient,omitempty" schema:"enum=yaw|level|tangent"`
	// Radius is the orbit distance (positive) around the target or lookAt center for a 3D camera "orbit" clip.
	Radius *float32 `yaml:"radius,omitempty" schema:"exclusiveMinimum=0"`
	// Height is the vertical offset above the orbit center for a 3D camera "orbit" clip; defaults to 0.
	Height *float32 `yaml:"height,omitempty"`
	// StartAngle is the starting azimuth angle in degrees around +Y (0 = +Z, 90 = +X) for a 3D camera "orbit" clip; defaults to 0.
	StartAngle *float32 `yaml:"startAngle,omitempty"`
	// EndAngle is the ending azimuth angle in degrees around +Y for a 3D camera "orbit" clip.
	EndAngle *float32 `yaml:"endAngle,omitempty"`
	// FromYaw is the optional starting yaw angle in degrees around +Y for a 3D actor "move3d" clip; defaults to the actor's current yaw when omitted.
	FromYaw *float32 `yaml:"fromYaw,omitempty"`
	// ToYaw is the optional ending yaw angle in degrees around +Y for a 3D actor "move3d" clip; when omitted, the actor faces its direction of motion.
	ToYaw *float32 `yaml:"toYaw,omitempty"`
	// FromRot is the optional starting rotation [x, y, z] in degrees for a 3D actor "move3d" clip, applied like a scene object's rotX, rotY and rotZ (about fixed X, then Y, then Z axes); defaults to the actor's current rotation when omitted.
	FromRot *[3]float32 `yaml:"fromRot,omitempty,flow"`
	// ToRot is the optional ending rotation [x, y, z] in degrees for a 3D actor "move3d" clip, applied like a scene object's rotX, rotY and rotZ; the rotation is interpolated with slerp, and it replaces fromYaw, toYaw and facing the direction of motion.
	ToRot *[3]float32 `yaml:"toRot,omitempty,flow"`
	// FromScale is the optional starting scale [x, y, z] for a 3D actor "move3d" clip; defaults to the actor's current scale when omitted.
	FromScale *[3]float32 `yaml:"fromScale,omitempty,flow"`
	// ToScale is the optional ending scale [x, y, z] for a 3D actor "move3d" clip, interpolated per axis.
	ToScale *[3]float32 `yaml:"toScale,omitempty,flow"`
	// State is the animation state name played by an actor clip (required for "state" clips, optional for "walk", "drop", "patrol" and "move3d").
	State string `yaml:"state,omitempty"`
	// Crossfade is the optional anim3d crossfade duration for an actor "state" or "move3d" clip, written as a Go duration string such as "200ms".
	Crossfade Duration `yaml:"crossfade,omitempty"`
	// Speed is the optional travel speed in world units per second for a 2D actor "patrol" clip, or resource seconds advanced per timeline second on an "animation" clip; when omitted, the default is context-dependent.
	Speed *float32 `yaml:"speed,omitempty" schema:"exclusiveMinimum=0"`
	// Line is the localization key (for example "intro.knight.01") shown by a dialogue clip; text lives in the l10n tables, not in the cutscene file.
	Line string `yaml:"line,omitempty"`
	// Speaker optionally names who speaks a dialogue clip.
	Speaker string `yaml:"speaker,omitempty"`
	// Source is the audio path or URI for a sound or music clip (for example "audio/door_slam.wav").
	Source string `yaml:"source,omitempty"`
	// Group overrides the track's mixer group for a sound or music clip.
	Group string `yaml:"group,omitempty"`
	// Volume is the optional volume multiplier in [0, 1] for a sound or music clip; defaults to 1 when omitted.
	Volume *float32 `yaml:"volume,omitempty" schema:"minimum=0,maximum=1"`
	// FadeIn is the fade-in duration for a music clip, as a Go duration string such as "2s".
	FadeIn Duration `yaml:"fadeIn,omitempty"`
	// FadeOut is the fade-out duration for a music clip, as a Go duration string such as "1s".
	FadeOut Duration `yaml:"fadeOut,omitempty"`
	// Loop repeats a music clip until its duration ends, or wraps an animation resource for this clip.
	Loop bool `yaml:"loop,omitempty"`
	// Animation is the project-relative path to a resource.Animation file played by an "animation" track clip, mutually exclusive with GLTFClip.
	Animation string `yaml:"animation,omitempty"`
	// GLTFClip names an animation clip stored inside the target scene object's glTF model, or inside GLTFSource when set, mutually exclusive with Animation on an "animation" track clip.
	GLTFClip string `yaml:"gltfClip,omitempty"`
	// GLTFSource is the project-relative glTF or GLB file holding GLTFClip when the clip was authored on another skeleton, such as an animation-only clip pack; the clip is retargeted onto the target model's skeleton with anim3d.Retarget through SourceBoneMap and BoneMap.
	GLTFSource string `yaml:"gltfSource,omitempty"`
	// SourceBoneMap is the project-relative humanoid bone map (anim3d.BoneMap YAML) naming GLTFSource's bones; required with GLTFSource.
	SourceBoneMap string `yaml:"sourceBoneMap,omitempty"`
	// BoneMap is the project-relative humanoid bone map (anim3d.BoneMap YAML) naming the target model's bones; required with GLTFSource.
	BoneMap string `yaml:"boneMap,omitempty"`
	// ClipOffset is the non-negative resource or glTF clip time sampled at the start of an animation clip.
	ClipOffset Duration `yaml:"clipOffset,omitempty"`
	// EaseIn is the blend-in duration at the start of an "animation", "ik", "aim", "splineik", "ragdoll", "copy", "stretch" or custom track clip, as a Go duration string such as "200ms".
	EaseIn Duration `yaml:"easeIn,omitempty"`
	// EaseOut is the blend-out duration at the end of an "animation", "ik", "aim", "splineik", "ragdoll", "copy", "stretch" or custom track clip, as a Go duration string such as "200ms".
	EaseOut Duration `yaml:"easeOut,omitempty"`
	// Hold keeps the clip's final pose after an "animation", "driver", "parent", "ragdoll", "simulation" or custom track clip ends instead of restoring the pre-clip values (defaults to false on non-simulation tracks, and true on simulation tracks).
	Hold *bool `yaml:"hold,omitempty"`
	// Velocity is an optional initial linear velocity [x, y, z] in m/s given to a "ragdoll" clip's bodies when the clip starts (refused on other kinds).
	Velocity *[3]float32 `yaml:"velocity,omitempty,flow"`
	// Blend selects replacement (the default) or additive composition for an "animation" track clip.
	Blend Blend `yaml:"blend,omitempty" schema:"enum=replace|add"`
	// Parent is the scene object ID the child follows during a "parent" track clip.
	Parent string `yaml:"parent,omitempty"`
	// KeepWorld, on a "parent" track clip, keeps the child's world pose at clip start when omitted or true; set false to snap to parent's origin plus optional pos and euler.
	KeepWorld *bool `yaml:"keepWorld,omitempty"`
	// TargetPos is the world point [x, y, z] an "ik", "aim" or "stretch" clip uses instead of a target object.
	TargetPos *[3]float32 `yaml:"targetPos,omitempty,flow"`
	// Axis selects full 3D aiming or yaw-only aiming. Empty means full.
	Axis string `yaml:"axis,omitempty" schema:"enum=full|yaw"`
	// Pole is the world point [x, y, z] an "ik" chain bends towards. The two-bone form requires exactly one of Pole or PoleTarget; the chain form takes at most one.
	Pole *[3]float32 `yaml:"pole,omitempty,flow"`
	// PoleTarget is the scene object ID whose current world position an "ik" chain bends towards, read every frame as Target is for the goal, so a pole parented under the character moves with it. It is mutually exclusive with Pole and must not be at or below the chain's first joint.
	PoleTarget string `yaml:"poleTarget,omitempty"`
	// Distance is the arc length along a "splineik" clip's path, in scene units, at which the chain's root sits (default 0). Before the start or past the end of an open path the chain continues along the path's tangent there; a closed path wraps.
	Distance *float32 `yaml:"distance,omitempty"`
	// ToDistance is the arc length the root of a "splineik" clip's chain reaches at the end of the clip, interpolated from Distance with Easing; omitted, the chain stays at Distance.
	ToDistance *float32 `yaml:"toDistance,omitempty"`
	// Bulge is the optional volume variation exponent on a "stretch" clip (default 1; 0 leaves perpendicular axes unchanged, 2 squares the volume compensation).
	Bulge *float32 `yaml:"bulge,omitempty"`
	// Cutscene is the project-relative path to a nested timeline cutscene file played by a "control" track clip.
	Cutscene string `yaml:"cutscene,omitempty"`
	// Particles is the project-relative path to a 2D particle emitter YAML definition played by a "control" track clip.
	Particles string `yaml:"particles,omitempty"`
	// Particles3D is the project-relative path to a version 1 3D particle emitter YAML definition played by a "control" track clip in a 3D timeline.
	Particles3D string `yaml:"particles3d,omitempty"`
	// Custom holds arbitrary structured fields validated and consumed by a game-registered custom track kind, encoded in deterministic sorted key order.
	Custom map[string]any `yaml:"custom,omitempty"`
}

// effectiveHold reports whether c keeps its final pose after the clip ends, using defaultHold when c.Hold is nil.
func (c Clip) effectiveHold(defaultHold bool) bool {
	if c.Hold != nil {
		return *c.Hold
	}
	return defaultHold
}

// MarshalYAML encodes c with Custom map keys sorted in deterministic lexicographical order.
func (c Clip) MarshalYAML() (any, error) {
	type rawClip Clip
	var doc yaml.Node
	if err := doc.Encode(rawClip(c)); err != nil {
		return nil, err
	}
	n := unwrapYAMLDoc(&doc)
	if len(c.Custom) > 0 {
		if err := replaceMappingValue(n, "custom", c.Custom); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// EffectiveKeepWorld reports whether a "parent" clip keeps the child's world pose at clip start (true when KeepWorld is omitted or true).
func (c Clip) EffectiveKeepWorld() bool {
	return c.KeepWorld == nil || *c.KeepWorld
}

// Cutscene is one video or timeline cutscene, and the document a cutscene file holds.
//
// Version 1 holds a video cutscene:
//
//	version: 1
//	source: asset:cutscenes/intro.mp4
//	group: cutscenes
//	skippable: true
//	skipAfter: 1.5s
//	fit: cover
//
// Version 2 holds either a video cutscene or an in-engine timeline cutscene with camera, actor, dialogue, sound and music tracks:
//
//	# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
//	version: 2
//	kind: timeline
//	scene: scenes/level_01.scene.yaml
//	length: 12s
//	skippable: true
//	tracks:
//	  - kind: camera
//	    clips:
//	      - start: 0s
//	        duration: 1.6s
//	        easing: hold
//	        action: hold
//	        target: door
//
// Parse reads such a file and Encode writes one, keys in the order of the fields below and zero values left out, so a file Encode wrote reads back and writes again unchanged.
type Cutscene struct {
	// Version is the file format's version, from MinVersion (1) to CurrentVersion (2), which Parse and Encode check. Player.Play and NewTimelinePlayer ignore it, so a cutscene made in code may leave it 0.
	Version int `yaml:"version" schema:"required"`
	// Kind selects whether a version 2 cutscene plays a video ("video") or an in-engine timeline ("timeline"). Version 1 files leave it empty.
	Kind Kind `yaml:"kind,omitempty" schema:"enum=video|timeline"`
	// Source is the video for a video cutscene: an "asset:" path in the app's resources, a file path or a URL, as core.Video takes. Omitted on timeline cutscenes.
	Source string `yaml:"source,omitempty"`
	// Scene optionally names the scene file a timeline cutscene plays against, as a slash-separated path from the project root (for example "scenes/level_01.scene.yaml"). Used by game check and refs to validate object IDs. Version 2 timeline cutscenes only.
	Scene string `yaml:"scene,omitempty"`
	// Length is the total duration of a timeline cutscene, written as a Go duration string such as "12s". Version 2 timeline cutscenes only.
	Length Duration `yaml:"length,omitempty"`
	// BlendOut is the trailing duration over which a 3D timeline cutscene blends its camera back to the gameplay camera with scene3d.Camera.Lerp; 0 cuts directly. Version 2 timeline cutscenes only.
	BlendOut Duration `yaml:"blendOut,omitempty"`
	// Group is the mixer group whose volume, times the master volume, the cutscene's audio plays at; empty for the master volume alone (video) or per-track defaults (timeline).
	Group string `yaml:"group,omitempty"`
	// Skippable lets the player skip the cutscene by a press, a skip key or back.
	Skippable bool `yaml:"skippable,omitempty"`
	// SkipAfter is how far into the cutscene a skippable cutscene must play before it can be skipped, so a press meant for the game before it does not skip it at once; 0 for from the start.
	SkipAfter Duration `yaml:"skipAfter,omitempty"`
	// Fit is how a video cutscene's picture fits the screen, FitContain when empty. Video cutscenes only.
	Fit Fit `yaml:"fit,omitempty" schema:"enum=contain|cover|stretch"`
	// Transparent leaves the screen behind a video cutscene clear rather than black, so the game shows in the bars and through a video with an alpha channel, where the platform keeps it (core.Video). Video cutscenes only.
	Transparent bool `yaml:"transparent,omitempty"`
	// Tracks are the ordered timeline tracks (camera, actor, dialogue, sound and music) of a timeline cutscene. Version 2 timeline cutscenes only.
	Tracks []Track `yaml:"tracks,omitempty"`
}

// EffectiveKind reports whether c is a video cutscene or a timeline cutscene.
func (c Cutscene) EffectiveKind() Kind {
	if c.Kind != "" {
		return c.Kind
	}
	if strings.TrimSpace(c.Source) == "" && (c.Length > 0 || c.BlendOut != 0 || len(c.Tracks) > 0 || strings.TrimSpace(c.Scene) != "") {
		return KindTimeline
	}
	return KindVideo
}

// Duration is a time.Duration written in a cutscene file as Go writes durations, such as "1.5s" or "250ms".
type Duration time.Duration

// MarshalYAML writes d as time.Duration.String does.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML reads a duration time.ParseDuration takes, refusing any other value.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("a duration is a string such as \"1.5s\", not %q", n.Value), Fix: fixDuration}
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: err.Error(), Fix: fixDuration, Err: err}
	}
	*d = Duration(v)
	return nil
}

// Parse reads a cutscene file and checks it as Validate does. It refuses unknown keys, more than one document and a version outside [MinVersion, CurrentVersion].
func Parse(data []byte) (Cutscene, error) {
	c, err := parseCutscene(data)
	if err != nil {
		return Cutscene{}, loaderr.Locate(err, "", data, fixCutscene)
	}
	return c, nil
}

func parseCutscene(data []byte) (Cutscene, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Cutscene{}, loaderr.Errorf("", fixCutscene, "cutscene: empty document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Cutscene
	if err := dec.Decode(&c); err != nil {
		return Cutscene{}, fmt.Errorf("cutscene: decode: %w", err)
	}
	if err := checkVersionTag(data); err != nil {
		return Cutscene{}, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Cutscene{}, loaderr.Errorf("", "keep one YAML document in the cutscene file; remove the trailing --- document", "cutscene: more than one YAML document")
		}
		return Cutscene{}, fmt.Errorf("cutscene: decode: %w", err)
	}
	if err := Validate(c); err != nil {
		return Cutscene{}, err
	}
	yamlzero.Normalize(&c)
	return c, nil
}

// checkVersionTag refuses a version that is not written as an integer, which the decoder would otherwise truncate into one, reading "1.5" as 1. data has decoded into a Cutscene already, so it is one mapping document.
func checkVersionTag(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("cutscene: decode: %w", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k, v := m.Content[i], m.Content[i+1]; k.Value == "version" && (v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int") {
			return &loaderr.Error{
				Line:    v.Line,
				Column:  v.Column,
				Field:   "version",
				Problem: fmt.Sprintf("cutscene: line %d: version is an integer, not %q", v.Line, v.Value),
				Fix:     fmt.Sprintf("write version as an integer (%d or %d)", MinVersion, CurrentVersion),
			}
		}
	}
	return nil
}

// Encode checks c as Validate does and writes it as a cutscene file, with 2-space indents and its keys in a fixed order. Version 2 files begin with SchemaCommentV2; version 1 files are written unchanged without a header comment.
func Encode(c Cutscene) ([]byte, error) {
	if err := Validate(c); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if c.Version >= 2 {
		buf.WriteString(SchemaCommentV2 + "\n")
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(c)); err != nil {
		return nil, fmt.Errorf("cutscene: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("cutscene: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks c as a cutscene file: its version is in [MinVersion, CurrentVersion], version 1 uses only video fields, and the cutscene is valid for playback.
func Validate(c Cutscene) error {
	if c.Version < MinVersion || c.Version > CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "cutscene: unsupported version %d (want %d..%d)", c.Version, MinVersion, CurrentVersion)
	}
	if c.Version == 1 {
		if c.Kind != "" {
			return loaderr.Errorf("kind", fmt.Sprintf("set version to %d to use kind, or remove kind", CurrentVersion), "cutscene: version 1 does not support kind %q (use version %d)", c.Kind, CurrentVersion)
		}
		if c.Scene != "" || c.Length != 0 || c.BlendOut != 0 || len(c.Tracks) > 0 {
			field := "tracks"
			if c.Scene != "" {
				field = "scene"
			} else if c.Length != 0 {
				field = "length"
			} else if c.BlendOut != 0 {
				field = "blendOut"
			}
			return loaderr.Errorf(field, fmt.Sprintf("set version to %d to use timeline fields, or remove scene, length, blendOut and tracks", CurrentVersion), "cutscene: version 1 does not support timeline fields (use version %d)", CurrentVersion)
		}
	}
	return check(c)
}

// check checks what playback needs of c, for either a video or timeline cutscene.
func check(c Cutscene) error {
	if c.SkipAfter < 0 {
		return loaderr.Errorf("skipAfter", "set skipAfter to a non-negative duration such as 1.5s", "cutscene: negative skipAfter %v", time.Duration(c.SkipAfter))
	}
	switch c.Kind {
	case "", KindVideo, KindTimeline:
	default:
		return loaderr.Errorf("kind", fmt.Sprintf("set kind to %q or %q", KindVideo, KindTimeline), "cutscene: unknown kind %q (want %q or %q)", c.Kind, KindVideo, KindTimeline)
	}
	switch c.EffectiveKind() {
	case KindVideo:
		return checkVideo(c)
	case KindTimeline:
		return checkTimeline(c)
	default:
		return loaderr.Errorf("kind", fmt.Sprintf("set kind to %q or %q", KindVideo, KindTimeline), "cutscene: unknown kind %q", c.Kind)
	}
}

func checkVideo(c Cutscene) error {
	if strings.TrimSpace(c.Source) == "" {
		return loaderr.Errorf("source", "set source to a video path or asset URI", "cutscene: no source")
	}
	if c.Scene != "" || c.Length != 0 || c.BlendOut != 0 || len(c.Tracks) > 0 {
		field := "tracks"
		if c.Scene != "" {
			field = "scene"
		} else if c.Length != 0 {
			field = "length"
		} else if c.BlendOut != 0 {
			field = "blendOut"
		}
		return loaderr.Errorf(field, "remove scene, length, blendOut and tracks from a video cutscene, or change kind to timeline", "cutscene: video cutscene cannot set scene, length, blendOut or tracks")
	}
	switch c.Fit {
	case "", FitContain, FitCover, FitStretch:
	default:
		return loaderr.Errorf("fit", fmt.Sprintf("set fit to %q, %q or %q", FitContain, FitCover, FitStretch), "cutscene: unknown fit %q (want %q, %q or %q)", c.Fit, FitContain, FitCover, FitStretch)
	}
	return nil
}

func checkTimeline(c Cutscene) error {
	if strings.TrimSpace(c.Source) != "" || c.Fit != "" || c.Transparent {
		field := "transparent"
		if strings.TrimSpace(c.Source) != "" {
			field = "source"
		} else if c.Fit != "" {
			field = "fit"
		}
		return loaderr.Errorf(field, "remove source, fit and transparent from a timeline cutscene", "cutscene: timeline cutscene cannot set video fields (source, fit or transparent)")
	}
	if c.Length <= 0 {
		return loaderr.Errorf("length", "set length to a positive duration such as 12s", "cutscene: timeline length must be positive, got %v", time.Duration(c.Length))
	}
	if c.BlendOut < 0 {
		return loaderr.Errorf("blendOut", "set blendOut to a non-negative duration such as 500ms", "cutscene: negative blendOut %v", time.Duration(c.BlendOut))
	}
	if c.BlendOut > c.Length {
		return loaderr.Errorf("blendOut", "set blendOut to at most length", "cutscene: blendOut (%v) exceeds length (%v)", time.Duration(c.BlendOut), time.Duration(c.Length))
	}
	if c.Scene != "" && strings.TrimSpace(c.Scene) == "" {
		return loaderr.Errorf("scene", "set scene to a project-relative scene path or omit it", "cutscene: scene path cannot be blank")
	}
	trackIDs := make(map[string]bool)
	clipIDs := make(map[string]bool)
	actorTargets := make(map[string]bool)
	var seen2D, seen3D bool
	activationTargets := make(map[string]bool)
	ragdollTargets := make(map[string]bool)
	for ti := range c.Tracks {
		tr := &c.Tracks[ti]
		if err := checkTrack(ti, tr, time.Duration(c.Length), trackIDs, clipIDs, actorTargets, activationTargets, ragdollTargets, &seen2D, &seen3D); err != nil {
			return err
		}
	}
	var ikJoints map[string]struct {
		track int
		role  string
	}
	for ti := range c.Tracks {
		tr := &c.Tracks[ti]
		if tr.Kind != TrackIK {
			continue
		}
		if ikJoints == nil {
			ikJoints = make(map[string]struct {
				track int
				role  string
			})
		}
		if len(tr.Chain) > 0 {
			for ci := range tr.Chain[:len(tr.Chain)-1] {
				ikJoints[tr.Chain[ci]] = struct {
					track int
					role  string
				}{ti, fmt.Sprintf("chain[%d]", ci)}
			}
		} else {
			ikJoints[tr.Upper] = struct {
				track int
				role  string
			}{ti, "upper"}
			ikJoints[tr.Lower] = struct {
				track int
				role  string
			}{ti, "lower"}
		}
	}
	if len(ikJoints) > 0 {
		for ti := range c.Tracks {
			tr := &c.Tracks[ti]
			if tr.Kind != TrackStretch {
				continue
			}
			if info, ok := ikJoints[tr.Object]; ok {
				return loaderr.Errorf(
					loaderr.Path("tracks", ti, "object"),
					"stretch a different object, or remove the ik track that poses this joint",
					"cutscene: track %d (stretch): object %q is also %s of ik track %d (ik requires uniform scale)",
					ti, tr.Object, info.role, info.track,
				)
			}
		}
	}
	return nil
}

func checkTrack(ti int, tr *Track, length time.Duration, trackIDs, clipIDs, actorTargets, activationTargets, ragdollTargets map[string]bool, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if tr.ID != "" {
		if strings.TrimSpace(tr.ID) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, "id"), "set a non-blank track id or omit it", "cutscene: track %d: id cannot be blank", ti)
		}
		if trackIDs[tr.ID] {
			return loaderr.Errorf(loaderr.Join(tPath, "id"), "give each track a unique id", "cutscene: track %d: duplicate track id %q", ti, tr.ID)
		}
		trackIDs[tr.ID] = true
	}

	var customSpec TrackKindSpec
	isCustom := false
	switch tr.Kind {
	case TrackCamera, TrackActor, TrackDialogue, TrackSound, TrackMusic, TrackSignal, TrackActivation, TrackAnimation, TrackControl, TrackIK, TrackAim, TrackSplineIK, TrackRagdoll, TrackCopy, TrackDriver, TrackParent, TrackSpring, TrackSimulation, TrackStretch:
	default:
		if spec, ok := LookupTrackKind(tr.Kind); ok {
			customSpec = spec
			isCustom = true
		} else if ns, ok := namespacePrefixOf(tr.Kind); ok {
			return loaderr.Errorf(
				loaderr.Join(tPath, "kind"),
				fmt.Sprintf("register track kind %q with cutscene.RegisterTrackKind before loading this cutscene", tr.Kind),
				"cutscene: track %d: track kind %q is not registered (requires namespace %q)", ti, tr.Kind, ns,
			)
		} else {
			return loaderr.Errorf(
				loaderr.Join(tPath, "kind"),
				"set kind to camera, actor, dialogue, sound, music, signal, activation, animation, control, ik, aim, splineik, ragdoll, copy, driver, parent, spring, simulation, stretch or a registered <namespace>.<name> kind",
				"cutscene: track %d: unknown kind %q (want camera, actor, dialogue, sound, music, signal, activation, animation, control, ik, aim, splineik, ragdoll, copy, driver, parent, spring, simulation, stretch or a registered <namespace>.<name> kind)", ti, tr.Kind,
			)
		}
	}

	switch tr.Kind {
	case TrackActor:
		if strings.TrimSpace(tr.Target) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object id this actor track drives", "cutscene: track %d: actor track requires target", ti)
		}
		if actorTargets[tr.Target] {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "keep one actor track per target object id", "cutscene: track %d: duplicate actor track for target %q", ti, tr.Target)
		}
		actorTargets[tr.Target] = true
	case TrackActivation:
		if strings.TrimSpace(tr.Target) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object id this activation track toggles", "cutscene: track %d: activation track requires target", ti)
		}
		if activationTargets[tr.Target] {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "keep one activation track per target object id", "cutscene: track %d: duplicate activation track for target %q", ti, tr.Target)
		}
		activationTargets[tr.Target] = true
	case TrackAnimation:
		if strings.TrimSpace(tr.Target) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object id this animation track drives", "cutscene: track %d: animation track requires target", ti)
		}
	case TrackControl, TrackSound:
		if tr.Target != "" && strings.TrimSpace(tr.Target) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to a non-blank scene object id or omit it", "cutscene: track %d (%s): target cannot be blank", ti, tr.Kind)
		}
	case TrackRagdoll:
		if err := checkRagdollTrack(ti, tr, ragdollTargets, seen2D, seen3D); err != nil {
			return err
		}
	case TrackIK:
		if err := checkIKTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackAim:
		if err := checkAimTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackSplineIK:
		if err := checkSplineIKTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackCopy:
		if err := checkCopyTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackDriver:
		if err := checkDriverTrack(ti, tr); err != nil {
			return err
		}
	case TrackParent:
		if err := checkParentTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackSpring:
		if err := checkSpringTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackSimulation:
		if err := checkSimulationTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	case TrackStretch:
		if err := checkStretchTrack(ti, tr, seen2D, seen3D); err != nil {
			return err
		}
	default:
		if isCustom {
			if customSpec.RequiresTarget && strings.TrimSpace(tr.Target) == "" {
				return loaderr.Errorf(loaderr.Join(tPath, "target"), fmt.Sprintf("set target to the scene object id this %s track drives", tr.Kind), "cutscene: track %d (%s): track requires target", ti, tr.Kind)
			}
			if tr.Target != "" && strings.TrimSpace(tr.Target) == "" {
				return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to a non-blank scene object id or omit it", "cutscene: track %d (%s): target cannot be blank", ti, tr.Kind)
			}
		} else if tr.Target != "" {
			return loaderr.Errorf(loaderr.Join(tPath, "target"), "remove target from tracks that do not target a scene object", "cutscene: track %d (%s): target is not valid on %s tracks", ti, tr.Kind, tr.Kind)
		}
	}
	if err := checkObjectIDPath(loaderr.Join(tPath, "target"), fmt.Sprintf("cutscene: track %d (%s)", ti, tr.Kind), "target", tr.Target); err != nil {
		return err
	}

	if tr.Kind != TrackIK && (tr.Upper != "" || tr.Lower != "" || tr.End != "" || len(tr.Limits) > 0 || tr.Solver != "" || tr.Iterations != 0 || tr.Tolerance != 0) {
		field := "upper"
		if tr.Upper == "" {
			field = "lower"
			if tr.Lower == "" {
				field = "end"
			}
		}
		if tr.Upper == "" && tr.Lower == "" && tr.End == "" {
			if len(tr.Limits) > 0 {
				field = "limits"
			} else if tr.Solver != "" {
				field = "solver"
			} else if tr.Iterations != 0 {
				field = "iterations"
			} else {
				field = "tolerance"
			}
		}
		return loaderr.Errorf(loaderr.Join(tPath, field), "remove upper, lower, end, limits, solver, iterations and tolerance from tracks that are not ik tracks", "cutscene: track %d (%s): upper, lower, end, limits, solver, iterations and tolerance are only valid on ik tracks", ti, tr.Kind)
	}
	if tr.Kind != TrackIK && tr.Kind != TrackSplineIK && len(tr.Chain) > 0 {
		return loaderr.Errorf(loaderr.Join(tPath, "chain"), "remove chain from tracks that are not ik or splineik tracks", "cutscene: track %d (%s): chain is only valid on ik and splineik tracks", ti, tr.Kind)
	}

	if tr.Kind != TrackDriver && (tr.Property != "" || tr.Expr != "" || len(tr.Vars) > 0) {
		field := "property"
		if tr.Property == "" {
			field = "expr"
			if tr.Expr == "" {
				field = "vars"
			}
		}
		return loaderr.Errorf(loaderr.Join(tPath, field), "remove property, expr and vars from tracks that are not driver tracks", "cutscene: track %d (%s): property, expr and vars are only valid on driver tracks", ti, tr.Kind)
	}
	if tr.Kind != TrackSpring && (tr.Root != "" || tr.Tip != "" || tr.Spring != nil) {
		field := "root"
		if tr.Root == "" {
			field = "tip"
			if tr.Tip == "" {
				field = "spring"
			}
		}
		return loaderr.Errorf(loaderr.Join(tPath, field), "remove root, tip and spring from tracks that are not spring tracks", "cutscene: track %d (%s): root, tip and spring are only valid on spring tracks", ti, tr.Kind)
	}
	if tr.Kind != TrackStretch && (tr.Object != "" || tr.Axis != "" || tr.Volume != "" || tr.RestLength != nil) {
		field := "object"
		if tr.Object == "" {
			if tr.Axis != "" {
				field = "axis"
			} else if tr.Volume != "" {
				field = "volume"
			} else {
				field = "restLength"
			}
		}
		return loaderr.Errorf(loaderr.Join(tPath, field), "remove object, axis, volume and restLength from tracks that are not stretch tracks", "cutscene: track %d (%s): object, axis, volume and restLength are only valid on stretch tracks", ti, tr.Kind)
	}

	if tr.Group != "" && tr.Kind != TrackSound && tr.Kind != TrackMusic {
		return loaderr.Errorf(loaderr.Join(tPath, "group"), "remove group from non-audio tracks", "cutscene: track %d (%s): group is only valid on sound and music tracks", ti, tr.Kind)
	}

	if tr.Kind == TrackSignal {
		return checkSignalTrack(ti, tr, length, clipIDs)
	}
	if len(tr.Markers) > 0 {
		return loaderr.Errorf(loaderr.Join(tPath, "markers"), "remove markers from non-signal tracks, or change kind to signal", "cutscene: track %d (%s): markers are only valid on signal tracks", ti, tr.Kind)
	}

	allowOverlap := tr.Kind == TrackSound || (isCustom && customSpec.AllowOverlap)
	var prevStart, prevEnd time.Duration
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if err := checkClip(ti, ci, tr, cl, length, clipIDs, isCustom, customSpec); err != nil {
			return err
		}
		if cl.Action.Is2DOnly() {
			if *seen3D {
				cPath := loaderr.Path("tracks", ti, "clips", ci, "action")
				return loaderr.Errorf(cPath, "use only 3D actions in a 3D cutscene, or only 2D actions in a 2D cutscene", "cutscene: track %d clip %d (%s): mixes 2D action %q with 3D actions in the same cutscene", ti, ci, clipLabelForErr(cl, ci), cl.Action)
			}
			*seen2D = true
		} else if cl.Action.Is3DOnly() {
			if *seen2D {
				cPath := loaderr.Path("tracks", ti, "clips", ci, "action")
				return loaderr.Errorf(cPath, "use only 3D actions in a 3D cutscene, or only 2D actions in a 2D cutscene", "cutscene: track %d clip %d (%s): mixes 3D action %q with 2D actions in the same cutscene", ti, ci, clipLabelForErr(cl, ci), cl.Action)
			}
			*seen3D = true
		}
		if cl.Particles3D != "" {
			if *seen2D {
				cPath := loaderr.Path("tracks", ti, "clips", ci, "particles3d")
				return loaderr.Errorf(cPath, "use particles3d clips only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d clip %d (%s): particles3d clips are 3D only and the cutscene uses 2D actions", ti, ci, clipLabelForErr(cl, ci))
			}
			*seen3D = true
		}
		start := time.Duration(cl.Start)
		end := start + time.Duration(cl.Duration)
		if ci > 0 {
			cStartPath := loaderr.Join(tPath, "clips", ci, "start")
			if start < prevStart {
				return loaderr.Errorf(cStartPath, "order clips in non-decreasing start order", "cutscene: track %d clip %d: start %v is earlier than previous clip start %v", ti, ci, start, prevStart)
			}
			if !allowOverlap && start < prevEnd {
				return loaderr.Errorf(cStartPath, "move start to at or after the previous clip's end, or shorten the previous clip", "cutscene: track %d clip %d: start %v overlaps previous clip ending at %v", ti, ci, start, prevEnd)
			}
		}
		prevStart, prevEnd = start, end
	}
	return nil
}

func clipLabelForErr(cl *Clip, ci int) string {
	if cl.ID != "" {
		return cl.ID
	}
	if cl.Label != "" {
		return cl.Label
	}
	return fmt.Sprintf("#%d", ci)
}

func checkSignalTrack(ti int, tr *Track, length time.Duration, clipIDs map[string]bool) error {
	tPath := loaderr.Path("tracks", ti)
	if len(tr.Clips) > 0 {
		return loaderr.Errorf(loaderr.Join(tPath, "clips"), "move cues into markers on a signal track, or use another track kind", "cutscene: track %d (signal): signal tracks use markers, not clips", ti)
	}
	var prevAt time.Duration
	for mi := range tr.Markers {
		m := &tr.Markers[mi]
		mPath := loaderr.Join(tPath, "markers", mi)
		prefix := fmt.Sprintf("cutscene: track %d marker %d", ti, mi)
		if m.ID != "" {
			if strings.TrimSpace(m.ID) == "" {
				return loaderr.Errorf(loaderr.Join(mPath, "id"), "set a non-blank marker id or omit it", "%s: id cannot be blank", prefix)
			}
			if clipIDs[m.ID] {
				return loaderr.Errorf(loaderr.Join(mPath, "id"), "give each clip and marker a unique id", "%s: duplicate id %q", prefix, m.ID)
			}
			clipIDs[m.ID] = true
		}
		at := time.Duration(m.At)
		if at < 0 {
			return loaderr.Errorf(loaderr.Join(mPath, "at"), "set at to a non-negative duration", "%s: negative at %v", prefix, at)
		}
		if at > length {
			return loaderr.Errorf(loaderr.Join(mPath, "at"), "keep marker at within the cutscene length, or increase length", "%s: marker at %v extends past cutscene length %v", prefix, at, length)
		}
		if mi > 0 && at < prevAt {
			return loaderr.Errorf(loaderr.Join(mPath, "at"), "order markers in non-decreasing at order", "%s: at %v is earlier than previous marker at %v", prefix, at, prevAt)
		}
		prevAt = at
		if strings.TrimSpace(m.Name) == "" {
			return loaderr.Errorf(loaderr.Join(mPath, "name"), "set name to a non-empty signal name such as gate_open", "%s: signal marker requires name", prefix)
		}
		switch m.OnSkip {
		case "", SkipIgnore, SkipFire:
		default:
			return loaderr.Errorf(loaderr.Join(mPath, "onSkip"), "set onSkip to ignore or fire", "%s: unknown onSkip %q (want ignore or fire)", prefix, m.OnSkip)
		}
		if len(m.Args) > 0 {
			if err := checkScalarMap(loaderr.Join(mPath, "args"), prefix, m.Args); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkClip(ti, ci int, tr *Track, cl *Clip, length time.Duration, clipIDs map[string]bool, isCustom bool, customSpec TrackKindSpec) error {
	kind := tr.Kind
	cPath := loaderr.Path("tracks", ti, "clips", ci)
	prefix := fmt.Sprintf("cutscene: track %d clip %d", ti, ci)
	if cl.ID != "" {
		if strings.TrimSpace(cl.ID) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, "id"), "set a non-blank clip id or omit it", "%s: id cannot be blank", prefix)
		}
		if clipIDs[cl.ID] {
			return loaderr.Errorf(loaderr.Join(cPath, "id"), "give each clip a unique id", "%s: duplicate clip id %q", prefix, cl.ID)
		}
		clipIDs[cl.ID] = true
	}
	start := time.Duration(cl.Start)
	dur := time.Duration(cl.Duration)
	if start < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "start"), "set start to a non-negative duration", "%s: negative start %v", prefix, start)
	}
	if dur < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "duration"), "set duration to a non-negative duration", "%s: negative duration %v", prefix, dur)
	}
	if kind != TrackSound && dur == 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "duration"), "set duration to a positive duration", "%s (%s): duration must be positive", prefix, kind)
	}
	if start > length || dur > length-start {
		return loaderr.Errorf(loaderr.Join(cPath, "duration"), "keep start + duration within the cutscene length, or increase length", "%s: clip [%v, %v] extends past cutscene length %v", prefix, start, start+dur, length)
	}
	switch cl.Easing {
	case "", EaseLinear, EaseIn, EaseOut, EaseInOut, EaseHold:
	default:
		if !resource.Interp(cl.Easing).Eases() {
			return loaderr.Errorf(loaderr.Join(cPath, "easing"), "set easing to linear, easeIn, easeOut, easeInOut, hold, or a named key interp other than bezier such as back_out (see the curve interp list in the resource docs)", "%s: unknown easing %q (want linear, easeIn, easeOut, easeInOut, hold or a named key interp other than bezier)", prefix, cl.Easing)
		}
	}
	for _, fp := range []struct {
		name string
		p    *float32
	}{
		{"fromX", cl.FromX}, {"fromY", cl.FromY}, {"toX", cl.ToX}, {"toY", cl.ToY},
		{"zoom", cl.Zoom}, {"fov", cl.FOV}, {"fromFov", cl.FromFOV}, {"focalLength", cl.FocalLength}, {"fromFocalLength", cl.FromFocalLength}, {"sensorWidth", cl.SensorWidth}, {"sensorHeight", cl.SensorHeight},
		{"radius", cl.Radius}, {"height", cl.Height}, {"startAngle", cl.StartAngle}, {"endAngle", cl.EndAngle},
		{"fromYaw", cl.FromYaw}, {"toYaw", cl.ToYaw},
		{"speed", cl.Speed}, {"volume", cl.Volume}, {"influence", cl.Influence},
		{"distance", cl.Distance}, {"toDistance", cl.ToDistance},
		{"frequency", cl.ShakeFrequency}, {"decay", cl.ShakeDecay}, {"strength", cl.ShakeStrength},
		{"bulge", cl.Bulge},
	} {
		if err := checkFinitePtr(cPath, prefix, fp.name, fp.p); err != nil {
			return err
		}
	}
	if err := checkFinite(cPath, prefix, "offsetX", cl.OffsetX); err != nil {
		return err
	}
	if err := checkFinite(cPath, prefix, "offsetY", cl.OffsetY); err != nil {
		return err
	}
	for _, vp := range []struct {
		name string
		v    *[3]float32
	}{
		{"pos", cl.Pos}, {"lookAt", cl.LookAt}, {"euler", cl.Euler},
		{"fromPos", cl.FromPos}, {"toPos", cl.ToPos},
		{"fromLookAt", cl.FromLookAt}, {"toLookAt", cl.ToLookAt},
		{"fromEuler", cl.FromEuler}, {"toEuler", cl.ToEuler},
		{"offset", cl.Offset},
		{"fromRot", cl.FromRot}, {"toRot", cl.ToRot},
		{"fromScale", cl.FromScale}, {"toScale", cl.ToScale},
		{"targetPos", cl.TargetPos}, {"pole", cl.Pole}, {"velocity", cl.Velocity},
		{"posAmplitude", cl.ShakePosAmplitude}, {"rotAmplitude", cl.ShakeRotAmplitude},
	} {
		if err := checkFiniteVec3Ptr(cPath, prefix, vp.name, vp.v); err != nil {
			return err
		}
	}
	if cl.Crossfade < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "crossfade"), "set crossfade to a non-negative duration such as 200ms", "%s: negative crossfade %v", prefix, time.Duration(cl.Crossfade))
	}
	if tr.Kind != TrackAnimation {
		for _, f := range [...]struct{ name, v string }{{"gltfSource", cl.GLTFSource}, {"sourceBoneMap", cl.SourceBoneMap}, {"boneMap", cl.BoneMap}} {
			if f.v != "" {
				return loaderr.Errorf(loaderr.Join(cPath, f.name), "remove "+f.name+"; it belongs on an animation track's gltfClip clip", "%s: %s is only valid on an animation clip", prefix, f.name)
			}
		}
	}
	if cl.Target != "" && strings.TrimSpace(cl.Target) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to a non-blank scene object id or omit it", "%s: target cannot be blank", prefix)
	}
	if err := checkObjectIDPath(loaderr.Join(cPath, "target"), prefix, "target", cl.Target); err != nil {
		return err
	}
	if cl.PoleTarget != "" && strings.TrimSpace(cl.PoleTarget) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "poleTarget"), "set poleTarget to a non-blank scene object id or omit it", "%s: poleTarget cannot be blank", prefix)
	}
	if err := checkObjectIDPath(loaderr.Join(cPath, "poleTarget"), prefix, "poleTarget", cl.PoleTarget); err != nil {
		return err
	}
	if cl.Path != "" && strings.TrimSpace(cl.Path) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "path"), "set path to a non-blank Path3D scene object id or omit it", "%s: path cannot be blank", prefix)
	}
	if err := checkObjectIDPath(loaderr.Join(cPath, "path"), prefix, "path", cl.Path); err != nil {
		return err
	}
	if cl.Blend != "" && (isCustom || kind != TrackAnimation) {
		return loaderr.Errorf(loaderr.Join(cPath, "blend"), "remove blend; it is only valid on animation track clips", "%s (%s): blend is only valid on animation clips", prefix, kind)
	}
	if cl.Parent != "" && strings.TrimSpace(cl.Parent) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "parent"), "set parent to a non-blank scene object id or omit it", "%s: parent cannot be blank", prefix)
	}
	if err := checkObjectIDPath(loaderr.Join(cPath, "parent"), prefix, "parent", cl.Parent); err != nil {
		return err
	}

	if isCustom {
		return checkCustomClip(cPath, prefix, tr, cl, customSpec)
	}
	switch kind {
	case TrackCamera:
		return checkCameraClip(cPath, prefix, cl)
	case TrackActor:
		return checkActorClip(cPath, prefix, cl)
	case TrackDialogue:
		return checkDialogueClip(cPath, prefix, cl)
	case TrackSound:
		return checkSoundClip(cPath, prefix, cl)
	case TrackMusic:
		return checkMusicClip(cPath, prefix, cl)
	case TrackActivation:
		return checkActivationClip(cPath, prefix, cl)
	case TrackAnimation:
		return checkAnimationClip(cPath, prefix, cl)
	case TrackControl:
		return checkControlClip(cPath, prefix, cl)
	case TrackIK:
		return checkIKClip(cPath, prefix, tr, cl)
	case TrackAim:
		return checkAimClip(cPath, prefix, cl)
	case TrackSplineIK:
		return checkSplineIKClip(cPath, prefix, cl)
	case TrackRagdoll:
		return checkRagdollClip(cPath, prefix, cl)
	case TrackCopy:
		return checkCopyClip(cPath, prefix, tr, cl)
	case TrackDriver:
		return checkDriverClip(cPath, prefix, cl)
	case TrackParent:
		return checkParentClip(cPath, prefix, cl)
	case TrackSpring:
		return checkSpringClip(cPath, prefix, cl)
	case TrackSimulation:
		return checkSimulationClip(cPath, prefix, cl)
	case TrackStretch:
		return checkStretchClip(cPath, prefix, cl)
	}
	return nil
}

func checkSpringTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if tr.Target != "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "name the spring chain with root and tip, not target", "cutscene: track %d (spring): target is not valid on spring tracks", ti)
	}
	if strings.TrimSpace(tr.Root) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "root"), "set root to the first scene object in the spring chain", "cutscene: track %d (spring): requires root", ti)
	}
	if err := checkObjectIDPath(loaderr.Join(tPath, "root"), fmt.Sprintf("cutscene: track %d (spring)", ti), "root", tr.Root); err != nil {
		return err
	}
	if strings.TrimSpace(tr.Tip) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "tip"), "set tip to the final scene object in the spring chain", "cutscene: track %d (spring): requires tip", ti)
	}
	if err := checkObjectIDPath(loaderr.Join(tPath, "tip"), fmt.Sprintf("cutscene: track %d (spring)", ti), "tip", tr.Tip); err != nil {
		return err
	}
	if tr.Root == tr.Tip {
		return loaderr.Errorf(loaderr.Join(tPath, "tip"), "choose a descendant of root, not the same object", "cutscene: track %d (spring): root and tip must differ", ti)
	}
	if tr.Spring == nil {
		return loaderr.Errorf(loaderr.Join(tPath, "spring"), "set spring stiffness, drag and optional gravity, wind, radius and colliders", "cutscene: track %d (spring): requires spring settings", ti)
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use spring tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (spring): spring tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return checkSpringSettings(tPath, ti, tr.Spring)
}

func checkSpringSettings(path string, ti int, s *SpringSettings) error {
	if math.IsNaN(float64(s.Stiffness)) || math.IsInf(float64(s.Stiffness), 0) || s.Stiffness < 0 {
		return loaderr.Errorf(loaderr.Join(path, "spring", "stiffness"), "set a finite non-negative stiffness", "cutscene: track %d (spring): invalid stiffness %v", ti, s.Stiffness)
	}
	if math.IsNaN(float64(s.Drag)) || math.IsInf(float64(s.Drag), 0) || s.Drag < 0 || s.Drag > 1 {
		return loaderr.Errorf(loaderr.Join(path, "spring", "drag"), "set drag in [0, 1]", "cutscene: track %d (spring): invalid drag %v", ti, s.Drag)
	}
	if math.IsNaN(float64(s.Radius)) || math.IsInf(float64(s.Radius), 0) || s.Radius < 0 {
		return loaderr.Errorf(loaderr.Join(path, "spring", "radius"), "set a finite non-negative radius", "cutscene: track %d (spring): invalid radius %v", ti, s.Radius)
	}
	if err := checkFiniteVec3Ptr(loaderr.Join(path, "spring"), fmt.Sprintf("track %d (spring)", ti), "gravity", s.Gravity); err != nil {
		return err
	}
	if err := checkFiniteVec3Ptr(loaderr.Join(path, "spring"), fmt.Sprintf("track %d (spring)", ti), "wind", s.Wind); err != nil {
		return err
	}
	for i, c := range s.Colliders {
		cp := loaderr.Join(path, "spring", "colliders", i)
		if strings.TrimSpace(c.Object) == "" {
			return loaderr.Errorf(loaderr.Join(cp, "object"), "set the collider scene object id", "cutscene: track %d (spring): collider %d requires object", ti, i)
		}
		if err := checkObjectIDPath(loaderr.Join(cp, "object"), fmt.Sprintf("cutscene: track %d (spring) collider %d", ti, i), "object", c.Object); err != nil {
			return err
		}
		if math.IsNaN(float64(c.Radius)) || math.IsInf(float64(c.Radius), 0) || c.Radius < 0 {
			return loaderr.Errorf(loaderr.Join(cp, "radius"), "set a finite non-negative collider radius", "cutscene: track %d (spring): invalid collider radius %v", ti, c.Radius)
		}
		if err := checkFiniteVec3Ptr(cp, fmt.Sprintf("track %d (spring)", ti), "offset", c.Offset); err != nil {
			return err
		}
	}
	return nil
}

func checkSpringClip(cPath, prefix string, cl *Clip) error {
	if cl.Action != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Target != "" || hasIKClipFields(cl) || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || len(cl.Custom) > 0 || cl.Hold != nil || cl.Axis != "" || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only easing, easeIn and easeOut on a spring clip", "%s (spring): uses fields belonging to another track kind", prefix)
	}
	return checkEaseBlend(cPath, prefix, "spring", cl)
}

func has2DCameraFields(cl *Clip) bool {
	return cl.FromX != nil || cl.FromY != nil || cl.ToX != nil || cl.ToY != nil || cl.OffsetX != 0 || cl.OffsetY != 0 || cl.Zoom != nil
}

func has3DCameraFields(cl *Clip) bool {
	return cl.Pos != nil || cl.LookAt != nil || cl.Euler != nil ||
		cl.FromPos != nil || cl.ToPos != nil ||
		cl.FromLookAt != nil || cl.ToLookAt != nil ||
		cl.FromEuler != nil || cl.ToEuler != nil ||
		cl.Offset != nil || cl.FOV != nil || cl.FromFOV != nil ||
		cl.FocalLength != nil || cl.FromFocalLength != nil || cl.SensorWidth != nil || cl.SensorHeight != nil || cl.SensorFit != "" ||
		cl.Path != "" || cl.Orient != "" || cl.Radius != nil || cl.Height != nil ||
		cl.StartAngle != nil || cl.EndAngle != nil || hasShakeFields(cl)
}

// hasShakeFields reports whether cl sets any field that only a 3D camera "shake" clip uses.
func hasShakeFields(cl *Clip) bool {
	return cl.ShakePosAmplitude != nil || cl.ShakeRotAmplitude != nil || cl.ShakeFrequency != nil || cl.ShakeDecay != nil || cl.ShakeStrength != nil || cl.ShakeSeed != 0
}

func has3DActorFields(cl *Clip) bool {
	return cl.FromPos != nil || cl.ToPos != nil || cl.Path != "" || cl.Orient != "" || cl.FromYaw != nil || cl.ToYaw != nil || has3DActorTransformFields(cl)
}

func has3DActorTransformFields(cl *Clip) bool {
	return cl.FromRot != nil || cl.ToRot != nil || cl.FromScale != nil || cl.ToScale != nil
}

func hasAny3DFields(cl *Clip) bool {
	return has3DCameraFields(cl) || cl.FromYaw != nil || cl.ToYaw != nil || has3DActorTransformFields(cl) || cl.Crossfade != 0
}

func hasExtendedClipFields(cl *Clip) bool {
	return cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.EaseIn != 0 || cl.EaseOut != 0 || cl.Hold != nil || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || len(cl.Custom) > 0 || hasIKClipFields(cl) || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl)
}

// hasParentClipFields reports whether cl sets a field only parent clips use.
func hasParentClipFields(cl *Clip) bool {
	return cl.Parent != "" || cl.KeepWorld != nil
}

// hasIKClipFields reports whether cl sets a field only ik, aim, splineik or stretch clips use.
func hasIKClipFields(cl *Clip) bool {
	return cl.TargetPos != nil || cl.Pole != nil || cl.PoleTarget != "" || cl.Bulge != nil || hasSplineIKClipFields(cl)
}

// hasSplineIKClipFields reports whether cl sets a field only splineik clips use.
func hasSplineIKClipFields(cl *Clip) bool {
	return cl.Distance != nil || cl.ToDistance != nil
}

// hasCopyClipFields reports whether cl sets a field only "copy" clips use.
func hasCopyClipFields(cl *Clip) bool {
	return cl.Location != "" || cl.Rotation != "" || cl.Scale != "" || cl.Mix != "" || cl.Influence != nil
}

func checkAimTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if strings.TrimSpace(tr.Target) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object this aim track drives", "cutscene: track %d (aim): requires target", ti)
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use aim tracks only in a 3D cutscene", "cutscene: track %d (aim): aim tracks are 3D only", ti)
	}
	*seen3D = true
	return nil
}

func hasAimOther3DFields(cl *Clip) bool {
	return cl.Pos != nil || cl.LookAt != nil || cl.Euler != nil ||
		cl.FromPos != nil || cl.ToPos != nil || cl.FromLookAt != nil || cl.ToLookAt != nil ||
		cl.FromEuler != nil || cl.ToEuler != nil || cl.FOV != nil || cl.FromFOV != nil ||
		cl.FocalLength != nil || cl.FromFocalLength != nil || cl.SensorWidth != nil || cl.SensorHeight != nil || cl.SensorFit != "" ||
		cl.Path != "" || cl.Orient != "" || cl.Radius != nil || cl.Height != nil || cl.StartAngle != nil || cl.EndAngle != nil
}

func checkAimClip(cPath, prefix string, cl *Clip) error {
	if cl.Action != "" || has2DCameraFields(cl) || hasAimOther3DFields(cl) || hasShakeFields(cl) || has3DActorFields(cl) || cl.State != "" || cl.Crossfade != 0 || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Hold != nil || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || cl.Pole != nil || cl.PoleTarget != "" || cl.Bulge != nil || hasSplineIKClipFields(cl) || len(cl.Custom) > 0 || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only target or targetPos, offset, axis, easeIn, easeOut and easing on an aim clip", "%s (aim): uses fields belonging to another track kind", prefix)
	}
	hasTarget := strings.TrimSpace(cl.Target) != ""
	if hasTarget == (cl.TargetPos != nil) {
		return loaderr.Errorf(cPath, "set exactly one of target or targetPos on the aim clip", "%s (aim): requires exactly one of target or targetPos", prefix)
	}
	if cl.Axis != "" && cl.Axis != "full" && cl.Axis != "yaw" {
		return loaderr.Errorf(loaderr.Join(cPath, "axis"), "set axis to full or yaw", "%s (aim): unknown axis %q", prefix, cl.Axis)
	}
	return checkEaseBlend(cPath, prefix, "aim", cl)
}

// checkCopyTrack checks a copy track: it names the object it constrains, and the cutscene is not a 2D one. Whether the object exists in a 3D scene depends on the scene, which NewTimelinePlayer and game check check.
func checkCopyTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if strings.TrimSpace(tr.Target) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object this copy track constrains", "cutscene: track %d (copy): requires target", ti)
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use copy tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (copy): copy tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return nil
}

// checkCopyClip checks a copy clip: a source target other than the track's object, at least one channel, each channel's axes, mix, influence, offset only with location, no hold, optional easeIn and easeOut, and no field of another track kind.
func checkCopyClip(cPath, prefix string, tr *Track, cl *Clip) error {
	if cl.Hold != nil {
		return loaderr.Errorf(loaderr.Join(cPath, "hold"), "remove hold from the copy clip; outside its clips the object keeps the pose the other tracks give", "%s (copy): hold is not valid on copy clips", prefix)
	}
	if cl.Action != "" || has2DCameraFields(cl) || hasAimOther3DFields(cl) || hasShakeFields(cl) || has3DActorFields(cl) || cl.State != "" || cl.Crossfade != 0 || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || hasIKClipFields(cl) || cl.Axis != "" || len(cl.Custom) > 0 || cl.Velocity != nil || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only target, location, rotation, scale, mix, offset, influence, easeIn, easeOut and easing on a copy clip", "%s (copy): uses fields belonging to another track kind", prefix)
	}
	if strings.TrimSpace(cl.Target) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to the scene object id whose world transform the clip copies", "%s (copy): requires target", prefix)
	}
	if cl.Target == tr.Target {
		return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to another scene object than the one the track constrains", "%s (copy): target %q is the object the track constrains", prefix, cl.Target)
	}
	if cl.Location == "" && cl.Rotation == "" && cl.Scale == "" {
		return loaderr.Errorf(cPath, "set at least one of location, rotation or scale to the axes to copy, such as xz", "%s (copy): requires at least one of location, rotation or scale", prefix)
	}
	for _, ch := range []struct{ field, axes string }{{"location", cl.Location}, {"rotation", cl.Rotation}, {"scale", cl.Scale}} {
		if err := checkCopyAxes(cPath, prefix, ch.field, ch.axes); err != nil {
			return err
		}
	}
	switch cl.Mix {
	case "", "replace", "add":
	default:
		return loaderr.Errorf(loaderr.Join(cPath, "mix"), "set mix to replace or add", "%s (copy): unknown mix %q (want replace or add)", prefix, cl.Mix)
	}
	if cl.Influence != nil && (*cl.Influence <= 0 || *cl.Influence > 1) {
		return loaderr.Errorf(loaderr.Join(cPath, "influence"), "set influence to a number in (0, 1], or omit it for 1", "%s (copy): influence %v must be in (0, 1]", prefix, *cl.Influence)
	}
	if cl.Offset != nil && cl.Location == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "offset"), "remove offset, or set location to the axes the offset applies on", "%s (copy): offset is only valid with location", prefix)
	}
	return checkEaseBlend(cPath, prefix, "copy", cl)
}

// checkCopyAxes checks one copy clip channel: empty, or one to three distinct letters from "xyz".
func checkCopyAxes(cPath, prefix, field, axes string) error {
	var seen [3]bool
	for _, r := range axes {
		i := strings.IndexRune("xyz", r)
		if i < 0 || seen[i] {
			return loaderr.Errorf(loaderr.Join(cPath, field), fmt.Sprintf("set %s to distinct letters from xyz, such as xz, or omit it", field), "%s (copy): %s %q must hold only distinct letters from xyz", prefix, field, axes)
		}
		seen[i] = true
	}
	return nil
}

// driverChannels are the object channels a driver track writes or reads beside <component>.<field>, matching the numeric channels applyAnimNumeric blends.
var driverChannels = []string{"x", "y", "posZ", "originX", "originY", "rotation", "rotX", "rotY", "rotZ", "scaleX", "scaleY", "scaleZ", "alpha"}

// driverReservedVars are the variables every driver expression binds, so a vars alias cannot take their names.
var driverReservedVars = []string{"t", "local", "self", "pi"}

// isDriverChannel reports whether ch is a channel a driver track can write or read: one of driverChannels or a <component>.<field> pair.
func isDriverChannel(ch string) bool {
	if slices.Contains(driverChannels, ch) {
		return true
	}
	comp, field, ok := strings.Cut(ch, ".")
	return ok && isDriverIdent(comp) && isDriverIdent(field)
}

// isDriverIdent reports whether s is a pkg/expr identifier segment: a letter or underscore followed by letters, digits or underscores.
func isDriverIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		switch {
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		case i > 0 && c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// splitDriverVarRef splits a driver vars reference "<objectID>.<channel>" into its object ID and channel. Splitting from the end allows object IDs and glTF model node names that contain dots (such as "hero/Bone.001.rotX").
func splitDriverVarRef(ref string) (obj, ch string, ok bool) {
	last := strings.LastIndexByte(ref, '.')
	if last <= 0 {
		return "", "", false
	}
	tail := ref[last+1:]
	if slices.Contains(driverChannels, tail) {
		return ref[:last], tail, true
	}
	if prev := strings.LastIndexByte(ref[:last], '.'); prev > 0 {
		compField := ref[prev+1:]
		if isDriverChannel(compField) {
			return ref[:prev], compField, true
		}
	}
	return "", "", false
}

// checkObjectIDPath rejects malformed node paths: leading or trailing '/', or a blank segment before the first '/' or after the last '/'. Ordinary object IDs and valid "<objectID>/<nodeName>" or "<objectID>/#<nodeIndex>" paths pass.
func checkObjectIDPath(fieldPath, prefix, fieldName, id string) error {
	if id == "" {
		return nil
	}
	if strings.HasPrefix(id, "/") || strings.HasSuffix(id, "/") {
		return loaderr.Errorf(fieldPath, "write an object ID or <objectID>/<nodeName> (or <objectID>/#<nodeIndex>) without a leading or trailing '/'", "%s: invalid %s %q: node path cannot start or end with '/'", prefix, fieldName, id)
	}
	if i := strings.IndexByte(id, '/'); i >= 0 {
		if strings.TrimSpace(id[:i]) == "" || strings.TrimSpace(id[strings.LastIndexByte(id, '/')+1:]) == "" {
			return loaderr.Errorf(fieldPath, "write <objectID>/<nodeName> or <objectID>/#<nodeIndex> with non-blank segments", "%s: invalid %s %q: node path has a blank segment", prefix, fieldName, id)
		}
	}
	return nil
}

// checkDriverTrack checks a driver track's own fields: a target, a known property, an expression with valid syntax and well-formed vars aliases. Binding the expression's names against the scene happens when the player is built.
func checkDriverTrack(ti int, tr *Track) error {
	tPath := loaderr.Path("tracks", ti)
	if strings.TrimSpace(tr.Target) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object id this driver writes", "cutscene: track %d (driver): requires target", ti)
	}
	if strings.TrimSpace(tr.Property) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "property"), "set property to x, y, posZ, originX, originY, rotation, rotX, rotY, rotZ, scaleX, scaleY, scaleZ, alpha or <component>.<field>", "cutscene: track %d (driver): requires property", ti)
	}
	if !isDriverChannel(tr.Property) {
		return loaderr.Errorf(loaderr.Join(tPath, "property"), "set property to x, y, posZ, originX, originY, rotation, rotX, rotY, rotZ, scaleX, scaleY, scaleZ, alpha or <component>.<field>", "cutscene: track %d (driver): unknown property %q", ti, tr.Property)
	}
	if strings.TrimSpace(tr.Expr) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "expr"), "set expr to a number-valued expression such as \"-cart.x / 0.5\"", "cutscene: track %d (driver): requires expr", ti)
	}
	if err := expr.CheckSyntax(tr.Expr); err != nil {
		return loaderr.Errorf(loaderr.Join(tPath, "expr"), "fix the expression syntax", "cutscene: track %d (driver): invalid expr: %w", ti, err)
	}
	for _, alias := range slices.Sorted(maps.Keys(tr.Vars)) {
		vPath := loaderr.Join(tPath, "vars", alias)
		if !isDriverIdent(alias) {
			return loaderr.Errorf(vPath, "name each alias with a letter or underscore followed by letters, digits or underscores", "cutscene: track %d (driver): vars alias %q is not an identifier", ti, alias)
		}
		if slices.Contains(driverReservedVars, alias) {
			return loaderr.Errorf(vPath, "rename the alias; t, local, self and pi are bound by every driver", "cutscene: track %d (driver): vars alias %q is reserved", ti, alias)
		}
		ref := tr.Vars[alias]
		obj, ch, ok := splitDriverVarRef(ref)
		if !ok || strings.TrimSpace(obj) == "" || !isDriverChannel(ch) {
			return loaderr.Errorf(vPath, "set the alias to <objectID>.<channel>, such as front-hub.rotY", "cutscene: track %d (driver): vars alias %q: %q is not an <objectID>.<channel> reference", ti, alias, ref)
		}
		if err := checkObjectIDPath(vPath, fmt.Sprintf("cutscene: track %d (driver) vars alias %q", ti, alias), "object", obj); err != nil {
			return err
		}
	}
	return nil
}

// checkDriverClip checks a driver clip: only timing, easeIn, easeOut, easing and hold, and no field of another track kind.
func checkDriverClip(cPath, prefix string, cl *Clip) error {
	if cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || len(cl.Custom) > 0 || hasIKClipFields(cl) || cl.Axis != "" || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only start, duration, easeIn, easeOut, easing and hold on a driver clip", "%s (driver): uses fields belonging to another track kind", prefix)
	}
	return checkEaseBlend(cPath, prefix, "driver", cl)
}

func checkCameraClip(cPath, prefix string, cl *Clip) error {
	if cl.State != "" || cl.Crossfade != 0 || cl.Speed != nil || cl.FromYaw != nil || cl.ToYaw != nil || has3DActorTransformFields(cl) || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || hasExtendedClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on a camera clip", "%s (camera): uses fields belonging to another track kind", prefix)
	}
	if cl.Zoom != nil && *cl.Zoom <= 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "zoom"), "set zoom to a positive number", "%s (camera): zoom must be positive, got %v", prefix, *cl.Zoom)
	}
	if cl.FOV != nil && (*cl.FOV <= 0 || *cl.FOV >= 180) {
		return loaderr.Errorf(loaderr.Join(cPath, "fov"), "set fov to a vertical angle in degrees between 0 and 180", "%s (camera): fov must be in (0, 180), got %v", prefix, *cl.FOV)
	}
	if cl.FromFOV != nil && (*cl.FromFOV <= 0 || *cl.FromFOV >= 180) {
		return loaderr.Errorf(loaderr.Join(cPath, "fromFov"), "set fromFov to a vertical angle in degrees between 0 and 180", "%s (camera): fromFov must be in (0, 180), got %v", prefix, *cl.FromFOV)
	}
	if cl.FOV != nil && cl.FocalLength != nil {
		return loaderr.Errorf(loaderr.Join(cPath, "focalLength"), "set either fov or focalLength on a camera clip", "%s (camera): fov and focalLength are mutually exclusive", prefix)
	}
	if cl.FromFOV != nil && cl.FromFocalLength != nil {
		return loaderr.Errorf(loaderr.Join(cPath, "fromFocalLength"), "set either fromFov or fromFocalLength on a camera move clip", "%s (camera): fromFov and fromFocalLength are mutually exclusive", prefix)
	}
	if cl.SensorFit != "" && cl.SensorFit != scene3d.SensorFitAuto && cl.SensorFit != scene3d.SensorFitHorizontal && cl.SensorFit != scene3d.SensorFitVertical {
		return loaderr.Errorf(loaderr.Join(cPath, "sensorFit"), "set sensorFit to auto, horizontal or vertical", "%s (camera): unknown sensorFit %q", prefix, cl.SensorFit)
	}
	if (cl.SensorWidth != nil || cl.SensorHeight != nil || cl.SensorFit != "") && cl.FocalLength == nil {
		return loaderr.Errorf(loaderr.Join(cPath, "focalLength"), "set focalLength when sensor fields are present", "%s (camera): sensor fields require focalLength", prefix)
	}
	for _, fp := range []struct {
		name string
		p    *float32
	}{{"focalLength", cl.FocalLength}, {"fromFocalLength", cl.FromFocalLength}, {"sensorWidth", cl.SensorWidth}, {"sensorHeight", cl.SensorHeight}} {
		if fp.p != nil && *fp.p <= 0 {
			return loaderr.Errorf(loaderr.Join(cPath, fp.name), "set a finite positive value", "%s (camera): %s must be positive", prefix, fp.name)
		}
	}
	if cl.Radius != nil && *cl.Radius <= 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "radius"), "set radius to a positive number", "%s (camera): radius must be positive, got %v", prefix, *cl.Radius)
	}
	switch cl.Action {
	case ActionHold:
		if has3DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 3D camera fields from a 2D hold clip", "%s (camera hold): 3D fields are not valid on 2D hold", prefix)
		}
		if cl.FromX != nil || cl.FromY != nil {
			field := "fromX"
			if cl.FromX == nil {
				field = "fromY"
			}
			return loaderr.Errorf(loaderr.Join(cPath, field), "remove fromX and fromY from a hold clip, or change action to pan", "%s (camera hold): fromX and fromY are only valid on pan", prefix)
		}
		if strings.TrimSpace(cl.Target) == "" && cl.ToX == nil && cl.ToY == nil {
			return loaderr.Errorf(cPath, "set target or toX/toY on the camera hold clip", "%s (camera hold): requires target or toX/toY", prefix)
		}
	case ActionPan:
		if has3DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 3D camera fields from a 2D pan clip", "%s (camera pan): 3D fields are not valid on 2D pan", prefix)
		}
		if strings.TrimSpace(cl.Target) == "" && cl.ToX == nil && cl.ToY == nil && cl.Zoom == nil {
			return loaderr.Errorf(cPath, "set target, toX/toY or zoom on the camera pan clip", "%s (camera pan): requires target, toX/toY or zoom", prefix)
		}
	case ActionFollow:
		if has3DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 3D camera fields from a 2D follow clip", "%s (camera follow): 3D fields are not valid on 2D follow", prefix)
		}
		if cl.FromX != nil || cl.FromY != nil || cl.ToX != nil || cl.ToY != nil {
			return loaderr.Errorf(cPath, "remove fromX, fromY, toX and toY from a follow clip", "%s (camera follow): coordinate fields are not valid on follow", prefix)
		}
		if strings.TrimSpace(cl.Target) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to the scene object id to follow", "%s (camera follow): requires target", prefix)
		}
	case ActionShake:
		if has2DCameraFields(cl) || hasAimOther3DFields(cl) || cl.Offset != nil || strings.TrimSpace(cl.Target) != "" {
			return loaderr.Errorf(cPath, "keep only posAmplitude, rotAmplitude, frequency, decay, strength, seed and easing on a camera shake clip", "%s (camera shake): pose fields are not valid on shake", prefix)
		}
		if cl.ShakeFrequency != nil && *cl.ShakeFrequency <= 0 {
			return loaderr.Errorf(loaderr.Join(cPath, "frequency"), "set frequency to a positive number of cycles per second, or omit it for the default 18", "%s (camera shake): frequency must be positive, got %v", prefix, *cl.ShakeFrequency)
		}
		for _, fp := range []struct {
			name string
			p    *float32
		}{{"decay", cl.ShakeDecay}, {"strength", cl.ShakeStrength}} {
			if fp.p != nil && *fp.p < 0 {
				return loaderr.Errorf(loaderr.Join(cPath, fp.name), "set "+fp.name+" to zero or a positive number", "%s (camera shake): %s must not be negative, got %v", prefix, fp.name, *fp.p)
			}
		}
		for _, vp := range []struct {
			name string
			v    *[3]float32
		}{{"posAmplitude", cl.ShakePosAmplitude}, {"rotAmplitude", cl.ShakeRotAmplitude}} {
			if vp.v != nil && (vp.v[0] < 0 || vp.v[1] < 0 || vp.v[2] < 0) {
				return loaderr.Errorf(loaderr.Join(cPath, vp.name), "set every "+vp.name+" component to zero or a positive number", "%s (camera shake): %s components must not be negative, got %v", prefix, vp.name, *vp.v)
			}
		}
	case ActionShot:
		if has2DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 2D camera fields from a 3D shot clip", "%s (camera shot): 2D fields are not valid on 3D shot", prefix)
		}
		if hasShakeFields(cl) {
			return loaderr.Errorf(cPath, "remove posAmplitude, rotAmplitude, frequency, decay, strength and seed, or change action to shake", "%s (camera shot): shake fields are only valid on shake", prefix)
		}
		if cl.FromPos != nil || cl.ToPos != nil || cl.FromLookAt != nil || cl.ToLookAt != nil || cl.FromEuler != nil || cl.ToEuler != nil || cl.FromFOV != nil || cl.FromFocalLength != nil || cl.Path != "" || cl.Orient != "" || cl.Radius != nil || cl.Height != nil || cl.StartAngle != nil || cl.EndAngle != nil {
			return loaderr.Errorf(cPath, "remove fields that do not belong on a camera shot clip", "%s (camera shot): uses fields belonging to another camera action", prefix)
		}
		if cl.Pos == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "pos"), "set pos to [x, y, z] on the camera shot clip", "%s (camera shot): requires pos", prefix)
		}
		hasTarget := strings.TrimSpace(cl.Target) != ""
		hasLookAt := cl.LookAt != nil
		hasEuler := cl.Euler != nil
		orientModes := 0
		if hasTarget {
			orientModes++
		}
		if hasLookAt {
			orientModes++
		}
		if hasEuler {
			orientModes++
		}
		if orientModes != 1 {
			return loaderr.Errorf(cPath, "set exactly one of target, lookAt or euler on the camera shot clip", "%s (camera shot): requires exactly one of target, lookAt or euler", prefix)
		}
		if cl.Offset != nil && !hasTarget {
			return loaderr.Errorf(loaderr.Join(cPath, "offset"), "remove offset when target is omitted", "%s (camera shot): offset is only valid with target", prefix)
		}
	case ActionMove:
		if has2DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 2D camera fields from a 3D move clip", "%s (camera move): 2D fields are not valid on 3D move", prefix)
		}
		if hasShakeFields(cl) {
			return loaderr.Errorf(cPath, "remove posAmplitude, rotAmplitude, frequency, decay, strength and seed, or change action to shake", "%s (camera move): shake fields are only valid on shake", prefix)
		}
		if cl.Pos != nil || cl.LookAt != nil || cl.Euler != nil || cl.Path != "" || cl.Orient != "" || cl.Radius != nil || cl.Height != nil || cl.StartAngle != nil || cl.EndAngle != nil {
			return loaderr.Errorf(cPath, "use fromPos/toPos, fromLookAt/toLookAt, fromEuler/toEuler, target and fromFov/fov or fromFocalLength/focalLength on a camera move clip", "%s (camera move): uses fields belonging to another camera action", prefix)
		}
		hasTarget := strings.TrimSpace(cl.Target) != ""
		hasLookAt := cl.FromLookAt != nil || cl.ToLookAt != nil
		hasEuler := cl.FromEuler != nil || cl.ToEuler != nil
		orientModes := 0
		if hasTarget {
			orientModes++
		}
		if hasLookAt {
			orientModes++
		}
		if hasEuler {
			orientModes++
		}
		if orientModes > 1 {
			return loaderr.Errorf(cPath, "choose only one orientation mode (target, fromLookAt/toLookAt, or fromEuler/toEuler)", "%s (camera move): cannot mix target, lookAt and euler", prefix)
		}
		if cl.Offset != nil && !hasTarget {
			return loaderr.Errorf(loaderr.Join(cPath, "offset"), "remove offset when target is omitted", "%s (camera move): offset is only valid with target", prefix)
		}
		if cl.FromLookAt != nil && cl.ToLookAt == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "toLookAt"), "set toLookAt when fromLookAt is set", "%s (camera move): fromLookAt requires toLookAt", prefix)
		}
		if cl.FromEuler != nil && cl.ToEuler == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "toEuler"), "set toEuler when fromEuler is set", "%s (camera move): fromEuler requires toEuler", prefix)
		}
		if cl.FromFOV != nil && cl.FOV == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "fov"), "set fov when fromFov is set", "%s (camera move): fromFov requires fov", prefix)
		}
		if cl.FromFocalLength != nil && cl.FocalLength == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "focalLength"), "set focalLength when fromFocalLength is set", "%s (camera move): fromFocalLength requires focalLength", prefix)
		}
		if cl.ToPos == nil && cl.ToLookAt == nil && cl.ToEuler == nil && !hasTarget && cl.FOV == nil && cl.FocalLength == nil {
			return loaderr.Errorf(cPath, "set toPos, toLookAt, toEuler, target, fov or focalLength on the camera move clip", "%s (camera move): requires toPos, toLookAt, toEuler, target, fov or focalLength", prefix)
		}
	case ActionOrbit:
		if has2DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 2D camera fields from a 3D orbit clip", "%s (camera orbit): 2D fields are not valid on 3D orbit", prefix)
		}
		if hasShakeFields(cl) {
			return loaderr.Errorf(cPath, "remove posAmplitude, rotAmplitude, frequency, decay, strength and seed, or change action to shake", "%s (camera orbit): shake fields are only valid on shake", prefix)
		}
		if cl.Pos != nil || cl.Euler != nil || cl.FromPos != nil || cl.ToPos != nil || cl.FromLookAt != nil || cl.ToLookAt != nil || cl.FromEuler != nil || cl.ToEuler != nil || cl.FromFOV != nil || cl.FromFocalLength != nil || cl.Path != "" || cl.Orient != "" {
			return loaderr.Errorf(cPath, "remove fields that do not belong on a camera orbit clip", "%s (camera orbit): uses fields belonging to another camera action", prefix)
		}
		hasTarget := strings.TrimSpace(cl.Target) != ""
		hasLookAt := cl.LookAt != nil
		if hasTarget == hasLookAt {
			return loaderr.Errorf(cPath, "set either target or lookAt as the orbit center", "%s (camera orbit): requires exactly one of target or lookAt", prefix)
		}
		if cl.Offset != nil && !hasTarget {
			return loaderr.Errorf(loaderr.Join(cPath, "offset"), "remove offset when target is omitted", "%s (camera orbit): offset is only valid with target", prefix)
		}
		if cl.Radius == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "radius"), "set radius to a positive orbit distance", "%s (camera orbit): requires radius", prefix)
		}
		if cl.EndAngle == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "endAngle"), "set endAngle in degrees on the camera orbit clip", "%s (camera orbit): requires endAngle", prefix)
		}
	case ActionDolly:
		if has2DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 2D camera fields from a 3D dolly clip", "%s (camera dolly): 2D fields are not valid on 3D dolly", prefix)
		}
		if hasShakeFields(cl) {
			return loaderr.Errorf(cPath, "remove posAmplitude, rotAmplitude, frequency, decay, strength and seed, or change action to shake", "%s (camera dolly): shake fields are only valid on shake", prefix)
		}
		if cl.Pos != nil || cl.Euler != nil || cl.FromPos != nil || cl.ToPos != nil || cl.FromLookAt != nil || cl.ToLookAt != nil || cl.FromEuler != nil || cl.ToEuler != nil || cl.FromFOV != nil || cl.FromFocalLength != nil || cl.Radius != nil || cl.Height != nil || cl.StartAngle != nil || cl.EndAngle != nil {
			return loaderr.Errorf(cPath, "remove fields that do not belong on a camera dolly clip", "%s (camera dolly): uses fields belonging to another camera action", prefix)
		}
		if strings.TrimSpace(cl.Path) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, "path"), "set path to the Path3D scene object id to follow", "%s (camera dolly): requires path", prefix)
		}
		switch cl.Orient {
		case "", "level", "tangent":
		default:
			return loaderr.Errorf(loaderr.Join(cPath, "orient"), "set orient to level or tangent on a camera dolly clip", "%s (camera dolly): unknown orient %q (want level or tangent)", prefix, cl.Orient)
		}
		hasTarget := strings.TrimSpace(cl.Target) != ""
		if hasTarget && cl.LookAt != nil {
			return loaderr.Errorf(cPath, "set at most one of target or lookAt on the camera dolly clip", "%s (camera dolly): cannot set both target and lookAt", prefix)
		}
		if cl.Offset != nil && !hasTarget {
			return loaderr.Errorf(loaderr.Join(cPath, "offset"), "remove offset when target is omitted", "%s (camera dolly): offset is only valid with target", prefix)
		}
		if cl.Orient != "" && (hasTarget || cl.LookAt != nil) {
			return loaderr.Errorf(loaderr.Join(cPath, "orient"), "remove target and lookAt when orient is set on a camera dolly clip", "%s (camera dolly): orient cannot be combined with target or lookAt", prefix)
		}
	case ActionUseCamera:
		if has2DCameraFields(cl) {
			return loaderr.Errorf(cPath, "remove 2D camera fields from a 3D useCamera clip", "%s (camera useCamera): 2D fields are not valid on useCamera", prefix)
		}
		if hasShakeFields(cl) {
			return loaderr.Errorf(cPath, "remove posAmplitude, rotAmplitude, frequency, decay, strength and seed, or change action to shake", "%s (camera useCamera): shake fields are only valid on shake", prefix)
		}
		if cl.Pos != nil || cl.LookAt != nil || cl.Euler != nil || cl.FromPos != nil || cl.ToPos != nil || cl.FromLookAt != nil || cl.ToLookAt != nil || cl.FromEuler != nil || cl.ToEuler != nil || cl.Offset != nil || cl.FromFOV != nil || cl.FromFocalLength != nil || cl.Path != "" || cl.Orient != "" || cl.Radius != nil || cl.Height != nil || cl.StartAngle != nil || cl.EndAngle != nil {
			return loaderr.Errorf(cPath, "remove fields other than target and optional fov or focalLength from a useCamera clip", "%s (camera useCamera): uses fields belonging to another camera action", prefix)
		}
		if strings.TrimSpace(cl.Target) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to the 3D camera object id in the scene", "%s (camera useCamera): requires target", prefix)
		}
	default:
		return loaderr.Errorf(loaderr.Join(cPath, "action"), "set action to hold, pan, follow, shot, move, orbit, dolly, useCamera or shake", "%s (camera): unknown action %q (want hold, pan, follow, shot, move, orbit, dolly, useCamera or shake)", prefix, cl.Action)
	}
	return nil
}

func checkActorClip(cPath, prefix string, cl *Clip) error {
	if cl.Target != "" || cl.OffsetX != 0 || cl.OffsetY != 0 || cl.Zoom != nil ||
		cl.Pos != nil || cl.LookAt != nil || cl.Euler != nil ||
		cl.FromLookAt != nil || cl.ToLookAt != nil || cl.FromEuler != nil || cl.ToEuler != nil ||
		cl.Offset != nil || cl.FOV != nil || cl.FromFOV != nil ||
		cl.FocalLength != nil || cl.FromFocalLength != nil || cl.SensorWidth != nil || cl.SensorHeight != nil || cl.SensorFit != "" ||
		cl.Radius != nil || cl.Height != nil || cl.StartAngle != nil || cl.EndAngle != nil || hasShakeFields(cl) ||
		cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || hasExtendedClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on an actor clip", "%s (actor): uses fields belonging to another track kind", prefix)
	}
	if cl.Speed != nil && *cl.Speed <= 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "speed"), "set speed to a positive number", "%s (actor): speed must be positive, got %v", prefix, *cl.Speed)
	}
	switch cl.Action {
	case ActionWalk:
		if has3DActorFields(cl) || cl.Crossfade != 0 {
			return loaderr.Errorf(cPath, "remove 3D fields from a 2D walk clip", "%s (actor walk): 3D fields are not valid on 2D walk", prefix)
		}
		if cl.Speed != nil {
			return loaderr.Errorf(loaderr.Join(cPath, "speed"), "remove speed from a walk clip, or change action to patrol", "%s (actor walk): speed is only valid on patrol", prefix)
		}
		if cl.ToX == nil && cl.ToY == nil {
			return loaderr.Errorf(cPath, "set toX or toY on the actor walk clip", "%s (actor walk): requires toX or toY", prefix)
		}
	case ActionState:
		if cl.FromX != nil || cl.FromY != nil || cl.ToX != nil || cl.ToY != nil || cl.Speed != nil || has3DActorFields(cl) {
			return loaderr.Errorf(cPath, "remove motion fields from a state clip", "%s (actor state): motion fields are not valid on state", prefix)
		}
		if strings.TrimSpace(cl.State) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, "state"), "set state to an animation state name", "%s (actor state): requires state", prefix)
		}
	case ActionDrop:
		if has3DActorFields(cl) || cl.Crossfade != 0 {
			return loaderr.Errorf(cPath, "remove 3D fields from a 2D drop clip", "%s (actor drop): 3D fields are not valid on 2D drop", prefix)
		}
		if cl.Speed != nil {
			return loaderr.Errorf(loaderr.Join(cPath, "speed"), "remove speed from a drop clip, or change action to patrol", "%s (actor drop): speed is only valid on patrol", prefix)
		}
		if cl.ToY == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "toY"), "set toY on the actor drop clip", "%s (actor drop): requires toY", prefix)
		}
	case ActionPatrol:
		if has3DActorFields(cl) || cl.Crossfade != 0 {
			return loaderr.Errorf(cPath, "remove 3D fields from a 2D patrol clip", "%s (actor patrol): 3D fields are not valid on 2D patrol", prefix)
		}
		if cl.ToX == nil && cl.ToY == nil {
			return loaderr.Errorf(cPath, "set toX or toY on the actor patrol clip", "%s (actor patrol): requires toX or toY", prefix)
		}
	case ActionMove3D:
		switch cl.Orient {
		case "", "yaw", "level", "tangent":
		default:
			return loaderr.Errorf(loaderr.Join(cPath, "orient"), "set orient to yaw, level or tangent on a move3d clip", "%s (actor move3d): unknown orient %q (want yaw, level or tangent)", prefix, cl.Orient)
		}
		if cl.Orient != "" && strings.TrimSpace(cl.Path) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, "orient"), "set path when orient is used on a move3d clip", "%s (actor move3d): orient requires path", prefix)
		}
		if cl.Orient != "" && (cl.ToYaw != nil || cl.FromYaw != nil || cl.ToRot != nil || cl.FromRot != nil) {
			return loaderr.Errorf(loaderr.Join(cPath, "orient"), "remove yaw and rotation fields when orient is set on a move3d clip", "%s (actor move3d): orient cannot be combined with fromYaw, toYaw, fromRot or toRot", prefix)
		}
		if cl.FromX != nil || cl.FromY != nil || cl.ToX != nil || cl.ToY != nil || cl.Speed != nil {
			return loaderr.Errorf(cPath, "remove 2D motion fields (fromX, fromY, toX, toY, speed) from a move3d clip", "%s (actor move3d): 2D motion fields are not valid on move3d", prefix)
		}
		if strings.TrimSpace(cl.Path) != "" {
			if cl.FromPos != nil || cl.ToPos != nil {
				return loaderr.Errorf(cPath, "remove fromPos and toPos when path is set on a move3d clip", "%s (actor move3d): cannot combine path with fromPos or toPos", prefix)
			}
		} else if cl.ToPos == nil {
			if cl.FromPos != nil {
				return loaderr.Errorf(loaderr.Join(cPath, "toPos"), "set toPos when fromPos is set on a move3d clip", "%s (actor move3d): fromPos requires toPos", prefix)
			}
			if cl.ToYaw == nil && cl.ToRot == nil && cl.ToScale == nil {
				return loaderr.Errorf(cPath, "set toPos, path, toYaw, toRot or toScale on the actor move3d clip", "%s (actor move3d): requires toPos, path, toYaw, toRot or toScale", prefix)
			}
		}
		if cl.FromYaw != nil && cl.ToYaw == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "toYaw"), "set toYaw when fromYaw is set on a move3d clip", "%s (actor move3d): fromYaw requires toYaw", prefix)
		}
		if cl.FromRot != nil && cl.ToRot == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "toRot"), "set toRot when fromRot is set on a move3d clip", "%s (actor move3d): fromRot requires toRot", prefix)
		}
		if cl.ToRot != nil && (cl.FromYaw != nil || cl.ToYaw != nil) {
			return loaderr.Errorf(loaderr.Join(cPath, "toRot"), "key the yaw inside toRot, or remove toRot and keep fromYaw/toYaw", "%s (actor move3d): cannot combine toRot with fromYaw or toYaw", prefix)
		}
		if cl.FromScale != nil && cl.ToScale == nil {
			return loaderr.Errorf(loaderr.Join(cPath, "toScale"), "set toScale when fromScale is set on a move3d clip", "%s (actor move3d): fromScale requires toScale", prefix)
		}
	default:
		return loaderr.Errorf(loaderr.Join(cPath, "action"), "set action to walk, state, drop, patrol or move3d", "%s (actor): unknown action %q (want walk, state, drop, patrol or move3d)", prefix, cl.Action)
	}
	return nil
}

func checkDialogueClip(cPath, prefix string, cl *Clip) error {
	if cl.Easing != "" || cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || hasExtendedClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on a dialogue clip", "%s (dialogue): uses fields belonging to another track kind", prefix)
	}
	if strings.TrimSpace(cl.Line) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "line"), "set line to a non-empty localization key", "%s (dialogue): requires line id", prefix)
	}
	return nil
}

func checkSoundClip(cPath, prefix string, cl *Clip) error {
	if cl.Easing != "" || cl.Action != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || hasExtendedClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on a sound clip", "%s (sound): uses fields belonging to another track kind", prefix)
	}
	if cl.Target != "" && strings.TrimSpace(cl.Target) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to a non-blank scene object id or omit it", "%s (sound): target cannot be blank", prefix)
	}
	if strings.TrimSpace(cl.Source) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "source"), "set source to an audio file path or URI", "%s (sound): requires source", prefix)
	}
	if cl.Volume != nil && (*cl.Volume < 0 || *cl.Volume > 1) {
		return loaderr.Errorf(loaderr.Join(cPath, "volume"), "set volume to a number in [0, 1]", "%s (sound): volume %v must be in [0, 1]", prefix, *cl.Volume)
	}
	return nil
}

func checkMusicClip(cPath, prefix string, cl *Clip) error {
	if cl.Easing != "" || cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || hasExtendedClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on a music clip", "%s (music): uses fields belonging to another track kind", prefix)
	}
	if strings.TrimSpace(cl.Source) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "source"), "set source to an audio file path or URI", "%s (music): requires source", prefix)
	}
	if cl.Volume != nil && (*cl.Volume < 0 || *cl.Volume > 1) {
		return loaderr.Errorf(loaderr.Join(cPath, "volume"), "set volume to a number in [0, 1]", "%s (music): volume %v must be in [0, 1]", prefix, *cl.Volume)
	}
	if cl.FadeIn < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "fadeIn"), "set fadeIn to a non-negative duration", "%s (music): negative fadeIn %v", prefix, time.Duration(cl.FadeIn))
	}
	if cl.FadeOut < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "fadeOut"), "set fadeOut to a non-negative duration", "%s (music): negative fadeOut %v", prefix, time.Duration(cl.FadeOut))
	}
	dur := time.Duration(cl.Duration)
	fadeIn := time.Duration(cl.FadeIn)
	fadeOut := time.Duration(cl.FadeOut)
	if fadeIn > dur || fadeOut > dur-fadeIn {
		return loaderr.Errorf(loaderr.Join(cPath, "fadeOut"), "shorten fadeIn and fadeOut so their sum does not exceed duration", "%s (music): fadeIn (%v) + fadeOut (%v) exceeds duration (%v)", prefix, fadeIn, fadeOut, dur)
	}
	return nil
}

func checkActivationClip(cPath, prefix string, cl *Clip) error {
	if cl.Easing != "" || cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || hasExtendedClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on an activation clip", "%s (activation): uses fields belonging to another track kind", prefix)
	}
	return nil
}

func checkEaseBlend(cPath, prefix, kindLabel string, cl *Clip) error {
	if cl.EaseIn < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "easeIn"), "set easeIn to a non-negative duration", "%s (%s): negative easeIn %v", prefix, kindLabel, time.Duration(cl.EaseIn))
	}
	if cl.EaseOut < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "easeOut"), "set easeOut to a non-negative duration", "%s (%s): negative easeOut %v", prefix, kindLabel, time.Duration(cl.EaseOut))
	}
	dur := time.Duration(cl.Duration)
	easeIn := time.Duration(cl.EaseIn)
	easeOut := time.Duration(cl.EaseOut)
	if easeIn > dur || easeOut > dur-easeIn {
		return loaderr.Errorf(loaderr.Join(cPath, "easeOut"), "shorten easeIn and easeOut so their sum does not exceed duration", "%s (%s): easeIn (%v) + easeOut (%v) exceeds duration (%v)", prefix, kindLabel, easeIn, easeOut, dur)
	}
	return nil
}

// checkGLTFSource checks an animation clip's gltfSource, sourceBoneMap and boneMap: none of them is blank, gltfSource is set together with gltfClip and both bone maps, and the bone maps only with gltfSource. Whether the files exist and fit the rigs depends on the project, which NewTimelinePlayer and game check check.
func checkGLTFSource(cPath, prefix string, cl *Clip) error {
	for _, f := range [...]struct{ name, v string }{{"gltfSource", cl.GLTFSource}, {"sourceBoneMap", cl.SourceBoneMap}, {"boneMap", cl.BoneMap}} {
		if f.v != "" && strings.TrimSpace(f.v) == "" {
			return loaderr.Errorf(loaderr.Join(cPath, f.name), "set "+f.name+" to a project-relative path or omit it", "%s (animation): %s cannot be blank", prefix, f.name)
		}
	}
	if cl.GLTFSource == "" {
		if cl.SourceBoneMap != "" || cl.BoneMap != "" {
			field := "boneMap"
			if cl.SourceBoneMap != "" {
				field = "sourceBoneMap"
			}
			return loaderr.Errorf(loaderr.Join(cPath, field), "set gltfSource to the glTF file the clip comes from, or remove sourceBoneMap and boneMap", "%s (animation): %s is only used with gltfSource", prefix, field)
		}
		return nil
	}
	if strings.TrimSpace(cl.GLTFClip) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "gltfClip"), "set gltfClip to the name of the animation in gltfSource", "%s (animation): gltfSource requires gltfClip", prefix)
	}
	if cl.SourceBoneMap == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "sourceBoneMap"), "set sourceBoneMap to the bone map of gltfSource's skeleton", "%s (animation): gltfSource requires sourceBoneMap", prefix)
	}
	if cl.BoneMap == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "boneMap"), "set boneMap to the bone map of the target model's skeleton", "%s (animation): gltfSource requires boneMap", prefix)
	}
	return nil
}

func checkAnimationClip(cPath, prefix string, cl *Clip) error {
	if cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || len(cl.Custom) > 0 || hasIKClipFields(cl) || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on an animation clip", "%s (animation): uses fields belonging to another track kind", prefix)
	}
	if cl.Blend != "" && cl.Blend != BlendReplace && cl.Blend != BlendAdd {
		return loaderr.Errorf(loaderr.Join(cPath, "blend"), "set blend to replace or add", "%s (animation): unknown blend %q (want replace or add)", prefix, cl.Blend)
	}
	hasAnim := strings.TrimSpace(cl.Animation) != ""
	hasGLTF := strings.TrimSpace(cl.GLTFClip) != ""
	if cl.Animation != "" && !hasAnim {
		return loaderr.Errorf(loaderr.Join(cPath, "animation"), "set animation to a project-relative animation resource path or omit it", "%s (animation): animation path cannot be blank", prefix)
	}
	if cl.GLTFClip != "" && !hasGLTF {
		return loaderr.Errorf(loaderr.Join(cPath, "gltfClip"), "set gltfClip to a non-blank glTF animation name or omit it", "%s (animation): gltfClip cannot be blank", prefix)
	}
	if hasAnim && hasGLTF {
		return loaderr.Errorf(loaderr.Join(cPath, "gltfClip"), "set only one of animation or gltfClip on an animation clip", "%s (animation): cannot set both animation and gltfClip", prefix)
	}
	if !hasAnim && !hasGLTF {
		return loaderr.Errorf(loaderr.Join(cPath, "animation"), "set animation (a resource path) or gltfClip (a glTF animation name) on the animation clip", "%s (animation): requires animation or gltfClip", prefix)
	}
	if err := checkGLTFSource(cPath, prefix, cl); err != nil {
		return err
	}
	if hasGLTF && cl.Blend == BlendAdd {
		return loaderr.Errorf(loaderr.Join(cPath, "blend"), "remove blend: add from a gltfClip clip; glTF clips always replace the pose", "%s (animation): blend: add is not supported with gltfClip", prefix)
	}
	if cl.Speed != nil && *cl.Speed <= 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "speed"), "set speed to a positive number", "%s (animation): speed must be positive, got %v", prefix, *cl.Speed)
	}
	if cl.ClipOffset < 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "clipOffset"), "set clipOffset to a non-negative duration", "%s (animation): negative clipOffset %v", prefix, time.Duration(cl.ClipOffset))
	}
	return checkEaseBlend(cPath, prefix, "animation", cl)
}

func checkControlClip(cPath, prefix string, cl *Clip) error {
	other3D := *cl
	other3D.Offset = nil
	if cl.Easing != "" || cl.Action != "" || cl.FromX != nil || cl.FromY != nil || cl.ToX != nil || cl.ToY != nil || cl.Zoom != nil || hasAny3DFields(&other3D) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.EaseIn != 0 || cl.EaseOut != 0 || cl.Hold != nil || len(cl.Custom) > 0 || hasIKClipFields(cl) || cl.Axis != "" || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "remove fields that do not belong on a control clip", "%s (control): uses fields belonging to another track kind", prefix)
	}
	hasCut := strings.TrimSpace(cl.Cutscene) != ""
	hasPart := strings.TrimSpace(cl.Particles) != ""
	hasPart3D := strings.TrimSpace(cl.Particles3D) != ""
	if cl.Cutscene != "" && !hasCut {
		return loaderr.Errorf(loaderr.Join(cPath, "cutscene"), "set cutscene to a project-relative cutscene path or omit it", "%s (control): cutscene path cannot be blank", prefix)
	}
	if cl.Particles != "" && !hasPart {
		return loaderr.Errorf(loaderr.Join(cPath, "particles"), "set particles to a project-relative particle definition path or omit it", "%s (control): particles path cannot be blank", prefix)
	}
	if cl.Particles3D != "" && !hasPart3D {
		return loaderr.Errorf(loaderr.Join(cPath, "particles3d"), "set particles3d to a project-relative 3D particle definition path or omit it", "%s (control): particles3d path cannot be blank", prefix)
	}
	kindCount := 0
	if hasCut {
		kindCount++
	}
	if hasPart {
		kindCount++
	}
	if hasPart3D {
		kindCount++
	}
	if kindCount == 0 {
		return loaderr.Errorf(cPath, "set one of cutscene, particles or particles3d on the control clip", "%s (control): requires cutscene, particles or particles3d", prefix)
	}
	if kindCount > 1 {
		return loaderr.Errorf(cPath, "set only one of cutscene, particles or particles3d on a control clip", "%s (control): cannot combine cutscene, particles and particles3d", prefix)
	}
	if hasCut {
		if cl.Offset != nil {
			return loaderr.Errorf(loaderr.Join(cPath, "offset"), "remove offset from a nested cutscene control clip; offset is only valid on particles3d clips", "%s (control cutscene): offset is only valid on particles3d control clips", prefix)
		}
		if cl.Target != "" || cl.OffsetX != 0 || cl.OffsetY != 0 {
			return loaderr.Errorf(cPath, "remove target, offsetX and offsetY from a nested cutscene control clip", "%s (control cutscene): target and offset are only valid on particle control clips", prefix)
		}
	}
	if hasPart && cl.Offset != nil {
		return loaderr.Errorf(loaderr.Join(cPath, "offset"), "use offsetX and offsetY on 2D particles control clips; offset is only valid on particles3d clips", "%s (control particles): offset is only valid on particles3d control clips", prefix)
	}
	if hasPart3D {
		if cl.OffsetX != 0 {
			return loaderr.Errorf(loaderr.Join(cPath, "offsetX"), "use offset: [x, y, z] instead of offsetX on a particles3d control clip", "%s (control particles3d): offsetX is not valid on particles3d control clips", prefix)
		}
		if cl.OffsetY != 0 {
			return loaderr.Errorf(loaderr.Join(cPath, "offsetY"), "use offset: [x, y, z] instead of offsetY on a particles3d control clip", "%s (control particles3d): offsetY is not valid on particles3d control clips", prefix)
		}
	}
	if cl.Target != "" && strings.TrimSpace(cl.Target) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "target"), "set target to a non-blank scene object id or omit it", "%s (control): target cannot be blank", prefix)
	}
	return nil
}

// checkIKTrack checks an ik track's chain fields: upper, lower and end are set, non-blank and distinct, the track names no target of its own, and the cutscene is not a 2D one. Whether they exist and form a parent chain depends on the scene, which NewTimelinePlayer and game check check.
func checkIKTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if tr.Target != "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "name the goal on each ik clip's target or targetPos, and the chain with upper, lower and end", "cutscene: track %d (ik): target is not valid on ik tracks", ti)
	}
	if len(tr.Chain) > 0 {
		if tr.Upper != "" || tr.Lower != "" || tr.End != "" {
			return loaderr.Errorf(loaderr.Join(tPath, "chain"), "use chain by itself, or remove it and set upper, lower and end", "cutscene: track %d (ik): chain cannot be combined with upper, lower or end", ti)
		}
		if len(tr.Limits) > 0 {
			return loaderr.Errorf(loaderr.Join(tPath, "limits"), "remove limits from a chain ik track, or name the joints with upper, lower and end", "cutscene: track %d (ik): limits apply only to the two-bone form, not to chain", ti)
		}
		if len(tr.Chain) < 3 {
			return loaderr.Errorf(loaderr.Join(tPath, "chain"), "set at least three direct-child scene object IDs from root to tip", "cutscene: track %d (ik): chain requires at least three objects", ti)
		}
		seen := make(map[string]bool, len(tr.Chain))
		for i, id := range tr.Chain {
			if strings.TrimSpace(id) == "" {
				return loaderr.Errorf(loaderr.Join(tPath, "chain", i), "set a non-blank scene object ID", "cutscene: track %d (ik): chain object %d is blank", ti, i)
			}
			if err := checkObjectIDPath(loaderr.Join(tPath, "chain", i), fmt.Sprintf("cutscene: track %d (ik)", ti), fmt.Sprintf("chain[%d]", i), id); err != nil {
				return err
			}
			if seen[id] {
				return loaderr.Errorf(loaderr.Join(tPath, "chain", i), "name each chain object once", "cutscene: track %d (ik): chain repeats %q", ti, id)
			}
			seen[id] = true
		}
		if tr.Solver != "" && tr.Solver != "fabrik" && tr.Solver != "ccd" {
			return loaderr.Errorf(loaderr.Join(tPath, "solver"), "set solver to fabrik or ccd", "cutscene: track %d (ik): unknown chain solver %q", ti, tr.Solver)
		}
		if tr.Iterations < 0 || tr.Iterations > 64 {
			return loaderr.Errorf(loaderr.Join(tPath, "iterations"), "set iterations to 1..64 or omit it", "cutscene: track %d (ik): invalid iterations %d", ti, tr.Iterations)
		}
		if tr.Tolerance < 0 || math.IsNaN(float64(tr.Tolerance)) || math.IsInf(float64(tr.Tolerance), 0) {
			return loaderr.Errorf(loaderr.Join(tPath, "tolerance"), "set tolerance to a finite non-negative distance", "cutscene: track %d (ik): invalid tolerance %v", ti, tr.Tolerance)
		}
	} else {
		if tr.Solver != "" || tr.Iterations != 0 || tr.Tolerance != 0 {
			field := "solver"
			if tr.Iterations != 0 {
				field = "iterations"
			} else if tr.Tolerance != 0 {
				field = "tolerance"
			}
			return loaderr.Errorf(loaderr.Join(tPath, field), "set chain before configuring its solver", "cutscene: track %d (ik): chain solver settings require chain", ti)
		}
	}
	joints := []struct{ field, id string }{{"upper", tr.Upper}, {"lower", tr.Lower}, {"end", tr.End}}
	if len(tr.Chain) > 0 {
		joints = nil
	}
	for i, j := range joints {
		if strings.TrimSpace(j.id) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, j.field), fmt.Sprintf("set %s to a scene object id of the ik chain", j.field), "cutscene: track %d (ik): requires %s", ti, j.field)
		}
		if err := checkObjectIDPath(loaderr.Join(tPath, j.field), fmt.Sprintf("cutscene: track %d (ik)", ti), j.field, j.id); err != nil {
			return err
		}
		for _, prev := range joints[:i] {
			if prev.id == j.id {
				return loaderr.Errorf(loaderr.Join(tPath, j.field), "name three different objects in upper, lower and end", "cutscene: track %d (ik): %s %q is also %s", ti, j.field, j.id, prev.field)
			}
		}
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use ik tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (ik): ik tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return checkIKLimits(ti, tr)
}

// checkIKLimits checks an ik track's limits: each names upper or lower once, a hinge (with axis) has a non-zero finite axis and -180 <= min <= max <= 180 degrees, and a swing cone (without axis) has 0 < max <= 180 degrees and no min.
func checkIKLimits(ti int, tr *Track) error {
	seen := map[string]bool{}
	for i := range tr.Limits {
		lim := &tr.Limits[i]
		path := loaderr.Path("tracks", ti, "limits", i)
		prefix := fmt.Sprintf("cutscene: track %d (ik) limit %d", ti, i)
		if strings.TrimSpace(lim.Joint) == "" {
			return loaderr.Errorf(loaderr.Join(path, "joint"), "set joint to the track's upper or lower joint", "%s: requires joint", prefix)
		}
		if lim.Joint != tr.Upper && lim.Joint != tr.Lower {
			return loaderr.Errorf(loaderr.Join(path, "joint"), "use the track's upper or lower joint", "%s: joint %q must be upper %q or lower %q", prefix, lim.Joint, tr.Upper, tr.Lower)
		}
		if seen[lim.Joint] {
			return loaderr.Errorf(loaderr.Join(path, "joint"), "keep one limit per joint", "%s: duplicate limit for joint %q", prefix, lim.Joint)
		}
		seen[lim.Joint] = true
		if err := checkFiniteVec3Ptr(path, prefix, "axis", lim.Axis); err != nil {
			return err
		}
		if lim.Axis != nil {
			ax, ay, az := float64(lim.Axis[0]), float64(lim.Axis[1]), float64(lim.Axis[2])
			if ax*ax+ay*ay+az*az <= 1e-12 {
				return loaderr.Errorf(loaderr.Join(path, "axis"), "set axis to a non-zero vector, or omit it for a swing cone", "%s: axis must be non-zero", prefix)
			}
		}
		if lim.Max == nil {
			return loaderr.Errorf(loaderr.Join(path, "max"), "set max in degrees", "%s: requires max", prefix)
		}
		if err := checkFinitePtr(path, prefix, "max", lim.Max); err != nil {
			return err
		}
		if err := checkFinitePtr(path, prefix, "min", lim.Min); err != nil {
			return err
		}
		if lim.Axis == nil {
			if lim.Min != nil {
				return loaderr.Errorf(loaderr.Join(path, "min"), "omit min on a swing cone, or set axis for a hinge", "%s: a swing cone cannot set min", prefix)
			}
			if *lim.Max <= 0 || *lim.Max > 180 {
				return loaderr.Errorf(loaderr.Join(path, "max"), "set a swing cone's max in (0, 180] degrees", "%s: cone max %g is outside (0, 180]", prefix, *lim.Max)
			}
			continue
		}
		if *lim.Max < -180 || *lim.Max > 180 {
			return loaderr.Errorf(loaderr.Join(path, "max"), "set a hinge's max in [-180, 180] degrees", "%s: hinge max %g is outside [-180, 180]", prefix, *lim.Max)
		}
		if lim.Min != nil && (*lim.Min < -180 || *lim.Min > *lim.Max) {
			return loaderr.Errorf(loaderr.Join(path, "min"), "set a hinge's min between -180 degrees and max", "%s: hinge min %g is outside [-180, max]", prefix, *lim.Min)
		}
	}
	return nil
}

// checkSplineIKTrack checks a splineik track's chain field: at least two non-blank, distinct scene object ids, no target of the track's own, and a cutscene that is not a 2D one. Whether the objects exist and each is the direct child of the one before depends on the scene, which NewTimelinePlayer and game check check.
func checkSplineIKTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if tr.Target != "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "name the chain with chain and the curve with each clip's path", "cutscene: track %d (splineik): target is not valid on splineik tracks", ti)
	}
	if len(tr.Chain) < 2 {
		return loaderr.Errorf(loaderr.Join(tPath, "chain"), "set chain to at least two scene object ids, root first", "cutscene: track %d (splineik): chain needs at least two objects, got %d", ti, len(tr.Chain))
	}
	for i, id := range tr.Chain {
		if strings.TrimSpace(id) == "" {
			return loaderr.Errorf(loaderr.Join(tPath, "chain", i), "set each chain entry to a scene object id", "cutscene: track %d (splineik): chain[%d] is blank", ti, i)
		}
		if err := checkObjectIDPath(loaderr.Join(tPath, "chain", i), fmt.Sprintf("cutscene: track %d (splineik)", ti), fmt.Sprintf("chain[%d]", i), id); err != nil {
			return err
		}
		if j := slices.Index(tr.Chain[:i], id); j >= 0 {
			return loaderr.Errorf(loaderr.Join(tPath, "chain", i), "name each chain object once", "cutscene: track %d (splineik): chain[%d] %q is also chain[%d]", ti, i, id, j)
		}
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use splineik tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (splineik): splineik tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return nil
}

// checkIKClip checks an ik clip: exactly one of target or targetPos, exactly one of pole or poleTarget on the two-bone form and at most one on the chain form, optional easeIn and easeOut, and no field of another track kind.
func checkIKClip(cPath, prefix string, tr *Track, cl *Clip) error {
	if cl.Action != "" || cl.Axis != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Hold != nil || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || cl.Bulge != nil || hasSplineIKClipFields(cl) || len(cl.Custom) > 0 || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only target or targetPos, pole or poleTarget, easeIn, easeOut and easing on an ik clip", "%s (ik): uses fields belonging to another track kind", prefix)
	}
	hasTarget := strings.TrimSpace(cl.Target) != ""
	if hasTarget == (cl.TargetPos != nil) {
		return loaderr.Errorf(cPath, "set exactly one of target (a scene object id) or targetPos ([x, y, z]) on the ik clip", "%s (ik): requires exactly one of target or targetPos", prefix)
	}
	hasPoleTarget := strings.TrimSpace(cl.PoleTarget) != ""
	if cl.Pole != nil && hasPoleTarget {
		return loaderr.Errorf(loaderr.Join(cPath, "poleTarget"), "keep only one of pole (a world point) or poleTarget (a scene object id)", "%s (ik): pole and poleTarget are mutually exclusive", prefix)
	}
	if cl.Pole == nil && !hasPoleTarget && len(tr.Chain) == 0 {
		return loaderr.Errorf(loaderr.Join(cPath, "pole"), "set pole to the world point [x, y, z] the middle joint bends towards, or poleTarget to a scene object id whose position it bends towards", "%s (ik): requires pole or poleTarget", prefix)
	}
	return checkEaseBlend(cPath, prefix, "ik", cl)
}

// checkSplineIKClip checks a splineik clip: a path, optional distance, toDistance, easing other than hold, easeIn and easeOut, and no field of another track kind. Whether path names a Path3D depends on the scene, which NewTimelinePlayer and game check check.
func checkSplineIKClip(cPath, prefix string, cl *Clip) error {
	other3D := *cl
	other3D.Path = ""
	if cl.Action != "" || cl.Target != "" || cl.TargetPos != nil || cl.Pole != nil || cl.PoleTarget != "" || cl.Axis != "" || cl.Bulge != nil || has2DCameraFields(cl) || hasAny3DFields(&other3D) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Hold != nil || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || len(cl.Custom) > 0 || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only path, distance, toDistance, easeIn, easeOut and easing on a splineik clip", "%s (splineik): uses fields belonging to another track kind", prefix)
	}
	if strings.TrimSpace(cl.Path) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "path"), "set path to a Path3D scene object id", "%s (splineik): requires path", prefix)
	}
	if cl.Easing == EaseHold {
		return loaderr.Errorf(loaderr.Join(cPath, "easing"), "use linear, easeIn, easeOut or easeInOut on a splineik clip", "%s (splineik): easing hold is not valid on splineik clips", prefix)
	}
	return checkEaseBlend(cPath, prefix, "splineik", cl)
}

// checkParentTrack checks a parent track's target field and that the cutscene is not a 2D one. Whether target and each clip's parent exist, avoid cycles and decompose cleanly depends on the scene, which NewTimelinePlayer and game check check.
func checkParentTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if strings.TrimSpace(tr.Target) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object id this parent track attaches", "cutscene: track %d (parent): requires target", ti)
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use parent tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (parent): parent tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return nil
}

// checkParentClip checks a parent clip: a parent object id, optional keepWorld (default true), optional pos and euler only when keepWorld is false, optional hold, and no field of another track kind.
func checkParentClip(cPath, prefix string, cl *Clip) error {
	other3D := *cl
	other3D.Pos = nil
	other3D.Euler = nil
	if cl.Easing != "" || cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(&other3D) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.EaseIn != 0 || cl.EaseOut != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || cl.Axis != "" || hasIKClipFields(cl) || cl.Velocity != nil || hasCopyClipFields(cl) || len(cl.Custom) > 0 {
		return loaderr.Errorf(cPath, "keep only parent, keepWorld, pos, euler and hold on a parent clip", "%s (parent): uses fields belonging to another track kind", prefix)
	}
	if strings.TrimSpace(cl.Parent) == "" {
		return loaderr.Errorf(loaderr.Join(cPath, "parent"), "set parent to the scene object id the child follows during the clip", "%s (parent): requires parent", prefix)
	}
	if cl.EffectiveKeepWorld() {
		if cl.Pos != nil {
			return loaderr.Errorf(loaderr.Join(cPath, "pos"), "set keepWorld: false to use pos, or remove pos", "%s (parent): pos is only valid with keepWorld: false", prefix)
		}
		if cl.Euler != nil {
			return loaderr.Errorf(loaderr.Join(cPath, "euler"), "set keepWorld: false to use euler, or remove euler", "%s (parent): euler is only valid with keepWorld: false", prefix)
		}
	}
	return nil
}

// checkSimulationTrack checks a simulation track: no target, and only in 3D cutscenes.
func checkSimulationTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if tr.Target != "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "remove target from simulation tracks", "cutscene: track %d (simulation): target is not valid on simulation tracks", ti)
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use simulation tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (simulation): simulation tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return nil
}

// checkSimulationClip checks a simulation clip: duration at most 60s, optional hold, and no field of another track kind.
func checkSimulationClip(cPath, prefix string, cl *Clip) error {
	if cl.Easing != "" || cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.EaseIn != 0 || cl.EaseOut != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || cl.Axis != "" || hasIKClipFields(cl) || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) || len(cl.Custom) > 0 {
		return loaderr.Errorf(cPath, "keep only start, duration and optional hold on a simulation clip", "%s (simulation): uses fields belonging to another track kind", prefix)
	}
	if time.Duration(cl.Duration) > maxSimulationClipDuration {
		return loaderr.Errorf(loaderr.Join(cPath, "duration"), "set simulation clip duration to at most 60s", "%s (simulation): duration %v exceeds maximum %v", prefix, time.Duration(cl.Duration), maxSimulationClipDuration)
	}
	return nil
}

// checkStretchTrack checks a stretch track's fields: a non-blank object, optional axis ("x", "y", "z", "-x", "-y" or "-z"), optional volume ("xz", "x", "z" or "none"), optional finite positive restLength, no track-level target, and a 3D cutscene. Whether object exists depends on the scene, which NewTimelinePlayer and game check check.
func checkStretchTrack(ti int, tr *Track, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if tr.Target != "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "name the stretched object with object and each clip's goal with target or targetPos", "cutscene: track %d (stretch): target is not valid on stretch tracks", ti)
	}
	if strings.TrimSpace(tr.Object) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "object"), "set object to the scene object id this stretch track drives", "cutscene: track %d (stretch): requires object", ti)
	}
	if err := checkObjectIDPath(loaderr.Join(tPath, "object"), fmt.Sprintf("cutscene: track %d (stretch)", ti), "object", tr.Object); err != nil {
		return err
	}
	switch tr.Axis {
	case "", "x", "y", "z", "-x", "-y", "-z":
	default:
		return loaderr.Errorf(loaderr.Join(tPath, "axis"), "set axis to x, y, z, -x, -y or -z", "cutscene: track %d (stretch): unknown axis %q (want x, y, z, -x, -y or -z)", ti, tr.Axis)
	}
	switch tr.Volume {
	case "", "xz", "x", "z", "none":
	default:
		return loaderr.Errorf(loaderr.Join(tPath, "volume"), "set volume to xz, x, z or none", "cutscene: track %d (stretch): unknown volume %q (want xz, x, z or none)", ti, tr.Volume)
	}
	if tr.RestLength != nil {
		if err := checkFinitePtr(tPath, fmt.Sprintf("cutscene: track %d (stretch)", ti), "restLength", tr.RestLength); err != nil {
			return err
		}
		if *tr.RestLength <= 0 {
			return loaderr.Errorf(loaderr.Join(tPath, "restLength"), "set restLength to a positive number or omit it to capture the initial distance", "cutscene: track %d (stretch): restLength must be positive, got %g", ti, *tr.RestLength)
		}
	}
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use stretch tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (stretch): stretch tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return nil
}

// checkStretchClip checks a stretch clip: exactly one of target or targetPos, optional finite bulge, optional easeIn, easeOut and easing, no hold, and no field of another track kind.
func checkStretchClip(cPath, prefix string, cl *Clip) error {
	if cl.Hold != nil {
		return loaderr.Errorf(loaderr.Join(cPath, "hold"), "remove hold from stretch clips", "%s (stretch): hold is not valid on stretch clips", prefix)
	}
	if cl.Action != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || cl.Pole != nil || cl.PoleTarget != "" || cl.Axis != "" || hasSplineIKClipFields(cl) || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) || len(cl.Custom) > 0 {
		return loaderr.Errorf(cPath, "keep only target or targetPos, bulge, easeIn, easeOut and easing on a stretch clip", "%s (stretch): uses fields belonging to another track kind", prefix)
	}
	hasTarget := strings.TrimSpace(cl.Target) != ""
	if hasTarget == (cl.TargetPos != nil) {
		return loaderr.Errorf(cPath, "set exactly one of target (a scene object id) or targetPos ([x, y, z]) on the stretch clip", "%s (stretch): requires exactly one of target or targetPos", prefix)
	}
	return checkEaseBlend(cPath, prefix, "stretch", cl)
}
func checkCustomClip(cPath, prefix string, tr *Track, cl *Clip, spec TrackKindSpec) error {
	if cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || hasIKClipFields(cl) || cl.Velocity != nil || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, fmt.Sprintf("put custom track parameters under custom: and remove built-in fields on %s clips", tr.Kind), "%s (%s): uses fields belonging to a built-in track kind", prefix, tr.Kind)
	}
	if err := checkEaseBlend(cPath, prefix, string(tr.Kind), cl); err != nil {
		return err
	}
	customPath := loaderr.Join(cPath, "custom")
	if len(cl.Custom) > 0 {
		if err := checkCustomValueFinite(customPath, prefix, cl.Custom, 0); err != nil {
			return err
		}
	}
	ev, err := spec.New(TrackClipContext{
		Track: *tr,
		Clip:  cloneClipForFactory(*cl),
	})
	if err != nil {
		var le *loaderr.Error
		if errors.As(err, &le) {
			field := customPath
			if le.Field != "" {
				field = loaderr.Join(customPath, le.Field)
			}
			fix := le.Fix
			if fix == "" {
				fix = fmt.Sprintf("fix the custom fields for track kind %q", tr.Kind)
			}
			return loaderr.Errorf(field, fix, "%s (%s): %s", prefix, tr.Kind, le.Problem)
		}
		return loaderr.Errorf(customPath, fmt.Sprintf("fix the custom fields for track kind %q", tr.Kind), "%s (%s): %v", prefix, tr.Kind, err)
	}
	if ev == nil {
		return loaderr.Errorf(customPath, fmt.Sprintf("return a non-nil TrackEvaluator from %q factory", tr.Kind), "%s (%s): factory returned nil evaluator", prefix, tr.Kind)
	}
	return nil
}

func checkFinite(cPath, prefix, field string, v float32) error {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return loaderr.Errorf(loaderr.Join(cPath, field), fmt.Sprintf("set %s to a finite number", field), "%s: %s must be finite", prefix, field)
	}
	return nil
}

func checkFinitePtr(cPath, prefix, field string, p *float32) error {
	if p == nil {
		return nil
	}
	return checkFinite(cPath, prefix, field, *p)
}

func checkFiniteVec3Ptr(cPath, prefix, field string, p *[3]float32) error {
	if p == nil {
		return nil
	}
	for i := range 3 {
		if math.IsNaN(float64(p[i])) || math.IsInf(float64(p[i]), 0) {
			return loaderr.Errorf(loaderr.Join(cPath, field, i), fmt.Sprintf("set %s to three finite numbers", field), "%s: %s[%d] must be finite", prefix, field, i)
		}
	}
	return nil
}

// checkRagdollTrack checks a ragdoll track: a non-blank unique target naming the root of the ragdoll hierarchy, and a cutscene that is not a 2D one. Whether the target exists and carries a ragdoll depends on the scene.
func checkRagdollTrack(ti int, tr *Track, ragdollTargets map[string]bool, seen2D, seen3D *bool) error {
	tPath := loaderr.Path("tracks", ti)
	if strings.TrimSpace(tr.Target) == "" {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "set target to the scene object at the root of the ragdoll hierarchy", "cutscene: track %d (ragdoll): requires target", ti)
	}
	if ragdollTargets[tr.Target] {
		return loaderr.Errorf(loaderr.Join(tPath, "target"), "keep one ragdoll track per target object id", "cutscene: track %d (ragdoll): duplicate ragdoll track for target %q", ti, tr.Target)
	}
	ragdollTargets[tr.Target] = true
	if *seen2D {
		return loaderr.Errorf(loaderr.Join(tPath, "kind"), "use ragdoll tracks only in a 3D cutscene, or remove the 2D actions", "cutscene: track %d (ragdoll): ragdoll tracks are 3D only and the cutscene uses 2D actions", ti)
	}
	*seen3D = true
	return nil
}

// checkRagdollClip checks a ragdoll clip: optional velocity, easeIn, easeOut, hold and easing, and no field of another track kind.
func checkRagdollClip(cPath, prefix string, cl *Clip) error {
	if cl.Action != "" || cl.Target != "" || has2DCameraFields(cl) || hasAny3DFields(cl) || cl.State != "" || cl.Speed != nil || cl.Line != "" || cl.Speaker != "" || cl.Source != "" || cl.Group != "" || cl.Volume != nil || cl.FadeIn != 0 || cl.FadeOut != 0 || cl.Loop || cl.Animation != "" || cl.GLTFClip != "" || cl.ClipOffset != 0 || cl.Cutscene != "" || cl.Particles != "" || cl.Particles3D != "" || len(cl.Custom) > 0 || hasIKClipFields(cl) || cl.Axis != "" || hasCopyClipFields(cl) || hasParentClipFields(cl) {
		return loaderr.Errorf(cPath, "keep only velocity, easeIn, easeOut, hold and easing on a ragdoll clip", "%s (ragdoll): uses fields belonging to another track kind", prefix)
	}
	return checkEaseBlend(cPath, prefix, "ragdoll", cl)
}
