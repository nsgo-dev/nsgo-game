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
// Renderer uploads the instances when it registers the drawable and again whenever the node's world matrix changes. Instanced parts draw with their material's base color, metallic-roughness, occlusion and emissive maps, alpha mode and unlit flag, but without vertex colors, normal maps, lightmaps, coarser LODs, toon, rim, backlight, anisotropy, transmission or custom shaders, and they cast no shadows; a skinned glTF node cannot be instanced.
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

// matrix returns instance i's matrix in the space of the drawable's node, with its rotation normalized, as glTF requires of the stored quaternion.
func (in *Instances) matrix(i int) math3d.Mat4 {
	t := in.Transforms[i]
	t.Rot = t.Rot.Norm()
	return t.ToMat4()
}

// bounds returns the union of local, the bounds of the drawable's parts, placed at every instance.
func (in *Instances) bounds(local math3d.AABB) math3d.AABB {
	out := math3d.AABBEmpty()
	if local.Empty() {
		return out
	}
	for i := range in.Transforms {
		out = out.Union(local.Transform(in.matrix(i)))
	}
	return out
}

// colors returns each instance's InstanceColorAttribute value as an 8-bit color with sRGB-encoded red, green and blue and linear alpha, which the instanced shaders decode back to linear, or nil when the instances have no three- or four-component color.
func (in *Instances) colors(dst []core.Color) []core.Color {
	a, ok := in.Custom[InstanceColorAttribute]
	if !ok || (a.Components != 3 && a.Components != 4) || len(a.Data) < a.Components*len(in.Transforms) {
		return nil
	}
	dst = dst[:0]
	for i := range in.Transforms {
		v := a.Data[i*a.Components:]
		alpha := byte(255)
		if a.Components == 4 {
			alpha = byte(min(max(v[3], 0), 1)*255 + 0.5)
		}
		dst = append(dst, core.Color(uint32(linearChannelToSRGBByte(v[0]))<<24|uint32(linearChannelToSRGBByte(v[1]))<<16|uint32(linearChannelToSRGBByte(v[2]))<<8|uint32(alpha)))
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
