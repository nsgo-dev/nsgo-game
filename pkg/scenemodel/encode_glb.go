package scenemodel

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// GLBPath identifies which node property a GLBChannel animates: a local transform property or the morph target weights of the node's mesh.
type GLBPath string

const (
	// GLBPathTranslation targets a glTF node's local translation (VEC3).
	GLBPathTranslation GLBPath = "translation"
	// GLBPathRotation targets a glTF node's local rotation quaternion (VEC4, XYZW).
	GLBPathRotation GLBPath = "rotation"
	// GLBPathScale targets a glTF node's local scale (VEC3).
	GLBPathScale GLBPath = "scale"
	// GLBPathWeights targets the morph target weights of the mesh on a glTF node (SCALAR, one per target per key). ExportGLB writes it only for a node whose mesh has exported morph targets.
	GLBPathWeights GLBPath = "weights"
)

// GLBChannel is one sampled glTF 2.0 animation track targeting a single node property.
// Node identifies a scene3d.Node inside the exported Built scene; when Node is nil, NodeName
// selects a synthetic node (such as "cutscene_camera") or a built node by its exported name.
// Exactly one of Translations, Rotations, Scales, or Weights must match Path and hold one entry per key time (len(Times), or len(GLBAnimation.Times) when Times is empty), three per key time with CUBICSPLINE.
type GLBChannel struct {
	Node         *scene3d.Node
	NodeName     string
	Path         GLBPath
	Translations []math3d.Vec3
	Rotations    []math3d.Quat
	Scales       []math3d.Vec3
	// Weights holds, for a GLBPathWeights channel, one slice of morph target weights per key, each as long as the node's mesh has targets.
	Weights [][]float32
	// Times, when non-empty, holds the channel's own key times in seconds, which replace GLBAnimation.Times for it and follow the same rules, so a held channel can keep two keys beside channels keyed every frame. Channels and pointers of a clip with equal times share one input accessor.
	Times []float32
	// Interpolation is written to the channel's sampler: "" or gltf.InterpolationLinear for LINEAR, gltf.InterpolationStep, or gltf.InterpolationCubicSpline, which needs at least two keys and holds an in-tangent, the value and an out-tangent for each, in that order as glTF stores them. Only a rotation value is normalized; its tangents are written as given.
	Interpolation gltf.Interpolation
}

// GLBPointerChannel is one sampled KHR_animation_pointer track. Pointer is the JSON pointer of the animated property in the exported GLB, such as "/materials/0/emissiveFactor", so its index counts the materials, cameras or nodes ExportGLB writes; Target instead names the animated object in the Built and lets ExportGLB fill in its index, and exactly one of the two must be set. A Pointer string never changes which nodes ExportGLB writes, so a transform track for a skinned node needs Target to move it off the skinned mesh node, whose transform glTF ignores. Values holds the property's components for each key time (Times, or GLBAnimation.Times when Times is empty), key after key: one to four per key, or any number for a morph weights array such as "/nodes/0/weights", which is written as a SCALAR output. With CUBICSPLINE each key holds the in-tangent, value and out-tangent components in that order.
type GLBPointerChannel struct {
	Pointer string
	Target  *GLBPointerTarget
	Values  []float32
	// Times, when non-empty, holds the track's own key times, as GLBChannel.Times does.
	Times []float32
	// Interpolation is written to the track's sampler, as GLBChannel.Interpolation is, except on a node's KHR_node_visibility visible, a bool that KHR_animation_pointer keys with STEP and an unsigned byte output: such a track, named by Target or Pointer, needs one value per key, is written as STEP with 0 for a zero value and 1 for any other, keeping a LINEAR track's keys, and cannot be CUBICSPLINE.
	Interpolation gltf.Interpolation
}

// GLBPointerTarget names the object a GLBPointerChannel animates by the Built's own objects, so the caller need not know the indices ExportGLB gives them. Exactly one of Node, MaterialID, Camera and Light must be set; a Camera or Light, from Built.Cameras or Built.Lights, is written only with ExportOptions.Cameras or ExportOptions.Lights. Path is the property's JSON pointer after the object's index, with ~0 and ~1 escapes, such as "emissiveFactor", "extensions/KHR_materials_emissive_strength/emissiveStrength", "intensity" or "perspective/yfov". A Node is exported with its ancestors as a GLBChannel's node is; a "translation", "rotation" or "scale" Path splits a skinned Node as a GLBChannel on it does and animates the node keeping its transform, a "weights" Path on a split skinned node animates the root node carrying its mesh, and an "extensions/KHR_node_visibility/visible" Path is also written for every node outside the Node's subtree that carries its geometry or that of a node under it (a skinned mesh moved or split off onto a scene root and coarser LOD level nodes), except geometry ExportOptions.NodeVisibility already writes hidden because a node other than the Node hides it, without splitting a glTF-skinned Node by itself, so hiding the Node hides everything it and its descendants draw; where such a copy and another visibility track write the same node, they are written as one track visible only while all of them are. ExportReport.NodeIndex, MaterialIndex, CameraIndex and LightIndex list the indices targets resolve to.
type GLBPointerTarget struct {
	Node       *scene3d.Node
	MaterialID *uint32
	Camera     *Camera
	Light      *Light
	Path       string
}

// GLBCameraNode describes an extra root camera node emitted alongside the scene's own nodes,
// such as the "cutscene_camera" node produced by cutscene.SampleGLTFAnimation.
type GLBCameraNode struct {
	Name        string
	Translation math3d.Vec3
	Rotation    math3d.Quat
	Projection  scene3d.Projection
}

// GLBAnimation is one sampled glTF 2.0 animation clip embedded by ExportGLB.
type GLBAnimation struct {
	// Name is written to the glTF animation's name field.
	Name string
	// Times holds strictly increasing, finite, non-negative keyframe timestamps in seconds
	// shared by every channel and pointer in the animation that has no Times of its own. It may be empty when every one has.
	Times []float32
	// Channels lists the animated node TRS tracks in deterministic order.
	Channels []GLBChannel
	// Pointers lists KHR_animation_pointer tracks, such as material factors and camera properties, in deterministic order. ExportGLB writes them.
	Pointers []GLBPointerChannel
	// CameraNode optionally adds a root camera node to the exported glTF scene so camera
	// animation channels can target it by name.
	CameraNode *GLBCameraNode
	// Events holds the clip's timed events, such as footsteps or hit frames, in seconds from the clip's start. ExportGLB writes them, sorted by time, to the glTF animation's extras.nsgo_events in the form anim3d.ClipFromGLTF and anim3d.LoadEventsFromGLTFExtras read, and leave extras out when Events is empty. A time must be finite and non-negative and a name non-empty. glTF has no animation without channels, so the events of a clip that writes none are recorded in ExportOptions.Report.Skipped as "animation_events".
	Events []anim3d.ClipEvent
	// Extras, when not empty, is written as the glTF animation's extras and must be valid JSON, where JSON null writes no extras; with Events any other value must be a JSON object, and ExportGLB sets its "nsgo_events" key to them. A clip that writes no channels drops it with its events.
	Extras json.RawMessage
	// Skipped lists the source animation's tracks that the channels do not carry, such as
	// those cutscene.SampleGLTFAnimation cannot represent, in deterministic order. ExportGLB
	// appends them to ExportOptions.Report.Skipped; they do not change the exported bytes.
	Skipped []ExportSkipped
}

// GLBExportOptions configures EncodeGLB.
//
// Deprecated: Use ExportOptions with ExportGLB.
type GLBExportOptions struct {
	// Generator overrides asset.generator when non-empty (defaults to "nsgo-dev/game scenemodel").
	Generator string
	// Animations holds optional sampled animations (for example from cutscene.SampleGLTFAnimation)
	// to embed in the exported GLB.
	Animations []GLBAnimation
	// Meshopt, when non-nil, compresses the GLB with gltf.CompressGLB and these options, so viewers need EXT_meshopt_compression (or KHR_meshopt_compression) support to read it.
	Meshopt *gltf.MeshoptOptions
}

// EncodeGLB encodes b into a deterministic binary glTF 2.0 (.glb) document with ExportGLB, keeping every scene3d.Node reached from b.Layers, hidden ones included. Each layer node is a scene root named after its layer, an object node is named after its object ID, and any other node inside an object is named "<object ID>/<node name>" ("<object ID>/node_<index>" when unnamed). It writes b.Cameras on their nodes and opts.Animations and, like ExportGLB, embeds textures, skins and morph targets and writes weights and KHR_animation_pointer channels.
//
// Deprecated: Use ExportGLB with ExportOptions.Cameras, which writes the same scene but leaves out nodes that do not draw, skin, carry a camera or light, or animate.
func EncodeGLB(b *Built, opts GLBExportOptions) ([]byte, error) {
	if b == nil {
		return nil, errors.New("scenemodel: EncodeGLB requires a non-nil Built scene")
	}
	exp := newGLBExporter(b, ExportOptions{
		IncludeHidden: true,
		Cameras:       true,
		Animations:    opts.Animations,
		Meshopt:       opts.Meshopt,
		Generator:     opts.Generator,
	})
	exp.keepLayerTree = true
	var buf bytes.Buffer
	if err := exp.export(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
