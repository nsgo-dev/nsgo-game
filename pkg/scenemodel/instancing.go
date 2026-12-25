package scenemodel

import (
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

// InstanceColorAttribute is the per-instance attribute (Instances.Custom) whose linear RGB or RGBA value Renderer multiplies each instance's base color and alpha by.
const InstanceColorAttribute = "_COLOR"

// Instances holds the copies a Drawable draws of its parts, read from its glTF node's EXT_mesh_gpu_instancing extension. Renderer draws each part once for every instance with one instanced draw call (two when some instances are mirrored by a negative scale), at the drawable's node world matrix times the instance's transform; the node's children are not instanced.
//
// Renderer reads the instances and their bounds when it registers the drawable and uploads them again, placed at the node, whenever the node's world matrix changes, so treat Instances as read-only once a Renderer holds the drawable. All instances share the drawable's morph weights (Drawable.SetMorphWeights). Instanced parts draw with their material's base color, metallic-roughness, occlusion and emissive maps, alpha mode and unlit flag, but without vertex colors, normal maps, lightmaps, coarser LODs, toon, rim, backlight, anisotropy, transmission or custom shaders, and they cast no shadows, make no model occluders (sceneformat.OccluderModel) and keep their objects out of BakeSceneHLOD proxies; a skinned glTF node cannot be instanced.
type Instances struct {
	// Transforms holds each instance's translation, rotation and scale in the space of the drawable's node.
	Transforms []math3d.Transform
	// Custom holds the application-specific per-instance attributes by name, such as _COLOR or _ID, with Components values per instance, decoded as glTF's underscore-prefixed instance attributes are; ExportGLB writes each back under its name keeping its format. Renderer reads InstanceColorAttribute from it.
	Custom map[string]render3d.VertexAttribute

	// translations, rotations and scales record which of TRANSLATION, ROTATION and SCALE the glTF node gave, so ExportGLB writes them back even when every instance holds the default.
	translations, rotations, scales bool
}

// instancesFromGLTF converts a glTF node's EXT_mesh_gpu_instancing instances into Instances.
func instancesFromGLTF(in *gltf.NodeInstances) *Instances {
	out := &Instances{
		Transforms:   make([]math3d.Transform, in.Count),
		Custom:       customAttributesFromGLTF(in.Custom),
		translations: in.Translations != nil,
		rotations:    in.Rotations != nil,
		scales:       in.Scales != nil,
	}
	for i := range out.Transforms {
		out.Transforms[i] = in.Transform(i)
	}
	return out
}

// validate reports why the instances cannot be drawn: a custom attribute without Components values for every instance, or a transform that is not finite.
func (in *Instances) validate() error {
	n := len(in.Transforms)
	for _, name := range slices.Sorted(maps.Keys(in.Custom)) {
		if err := in.Custom[name].Validate(n); err != nil {
			return fmt.Errorf("instance attribute %q: %w", name, err)
		}
	}
	for i, t := range in.Transforms {
		for _, v := range [...]float32{t.Pos.X, t.Pos.Y, t.Pos.Z, t.Rot.X, t.Rot.Y, t.Rot.Z, t.Rot.W, t.Scale.X, t.Scale.Y, t.Scale.Z} {
			if !isFinite32(v) {
				return fmt.Errorf("instance %d transform is not finite", i)
			}
		}
	}
	return nil
}

// Matrix returns instance i's matrix in the space of the drawable's node, with its rotation normalized, as glTF requires of the stored quaternion. Renderer draws the instance at the node's world matrix times it.
func (in *Instances) Matrix(i int) math3d.Mat4 {
	t := in.Transforms[i]
	t.Rot = t.Rot.Norm()
	return t.ToMat4()
}

// Color returns the linear RGBA color Renderer multiplies instance i's base color and alpha by: its InstanceColorAttribute value clamped to [0, 1], with alpha 1 for a three-component color and a non-finite channel read as 0. It reports false, meaning white, when the instances have no three- or four-component color for every instance.
func (in *Instances) Color(i int) (math3d.Vec4, bool) {
	a, ok := in.Custom[InstanceColorAttribute]
	if !ok || (a.Components != 3 && a.Components != 4) || len(a.Data) < a.Components*len(in.Transforms) || i < 0 || i >= len(in.Transforms) {
		return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, false
	}
	v := a.Data[i*a.Components:]
	unit := func(c float32) float32 {
		if !isFinite32(c) {
			return 0
		}
		return min(max(c, 0), 1)
	}
	c := math3d.Vec4{X: unit(v[0]), Y: unit(v[1]), Z: unit(v[2]), W: 1}
	if a.Components == 4 {
		c.W = unit(v[3])
	}
	return c, true
}

// bounds returns the union of local, the bounds of the drawable's parts, placed at every instance.
func (in *Instances) bounds(local math3d.AABB) math3d.AABB {
	out := math3d.AABBEmpty()
	if local.Empty() {
		return out
	}
	for i := range in.Transforms {
		out = out.Union(local.Transform(in.Matrix(i)))
	}
	return out
}

// colors returns each instance's Color as an 8-bit color with sRGB-encoded red, green and blue and linear alpha, which the instanced shaders decode back to linear, or nil when the instances have no color.
func (in *Instances) colors(dst []core.Color) []core.Color {
	if _, ok := in.Color(0); !ok {
		return nil
	}
	dst = dst[:0]
	for i := range in.Transforms {
		c, _ := in.Color(i)
		dst = append(dst, core.Color(uint32(linearChannelToSRGBByte(c.X))<<24|uint32(linearChannelToSRGBByte(c.Y))<<16|uint32(linearChannelToSRGBByte(c.Z))<<8|uint32(byte(c.W*255+0.5))))
	}
	return dst
}

// setInstances makes d draw its parts at every instance of in and widens its node's LocalBounds to all of them.
func (d *Drawable) setInstances(in *Instances) {
	d.Instances = in
	local := math3d.AABBEmpty()
	for i := range d.Parts {
		local = local.Union(d.Parts[i].Mesh.Bounds())
	}
	d.Node.SetLocalBounds(in.bounds(local))
}
