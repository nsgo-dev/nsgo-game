package gltf

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ExtAnimationPointer is the KHR_animation_pointer extension, whose channels animate any property a JSON pointer names, such as a material's emissive factor or a light's intensity.
const ExtAnimationPointer = "KHR_animation_pointer"

// PointerChannel holds a single decoded KHR_animation_pointer keyframe track. Values stores Stride floats per keyframe, or 3*Stride for InterpolationCubicSpline in glTF order: [inTangent, value, outTangent].
type PointerChannel struct {
	// Pointer is the JSON pointer (RFC 6901) of the animated property, such as "/materials/0/emissiveFactor".
	Pointer       string
	Interpolation Interpolation
	Times         []float32
	Values        []float32
	// Stride is the number of components of the property: 2 to 4 for VEC2 to VEC4 output, and for SCALAR output the values per keyframe, 1 for a scalar property or the array length for an array property such as weights.
	Stride int
}

// PointerSample holds the evaluated value of one pointer channel at time t.
type PointerSample struct {
	Pointer string
	Values  []float32
}

// Sample evaluates the channel at time t (in seconds), clamping to the first and last keyframes outside the channel's time range, and returns Stride values. A pointer to a node's rotation is interpolated as a unit quaternion (slerp), a node's KHR_node_visibility visible, a bool, steps whatever Interpolation says, as KHR_animation_pointer requires STEP for bool properties, and any other property is interpolated component by component. It returns nil when the channel holds no complete keyframe.
func (p *PointerChannel) Sample(t float32) []float32 {
	ch := AnimationChannel{
		TargetNode:    -1,
		Path:          PathWeights,
		Interpolation: p.Interpolation,
		Times:         p.Times,
		Values:        p.Values,
		Stride:        p.Stride,
	}
	if IsNodeVisibilityPointer(p.Pointer) {
		if p.Interpolation == InterpolationCubicSpline {
			// Step through the key values alone: a CUBICSPLINE key is in-tangent, value, out-tangent.
			n := len(p.Times)
			if p.Stride <= 0 || len(p.Values) < n*3*p.Stride {
				return nil
			}
			vals := make([]float32, n*p.Stride)
			for k := range n {
				copy(vals[k*p.Stride:(k+1)*p.Stride], p.Values[(k*3+1)*p.Stride:])
			}
			ch.Values = vals
		}
		ch.Interpolation = InterpolationStep
	}
	if p.Stride == 4 && isNodeRotationPointer(p.Pointer) {
		ch.Path = PathRotation
		s := ch.Sample(t)
		if s.Rotation == (math3d.Quat{}) {
			return nil
		}
		q := s.Rotation.Norm()
		return []float32{q.X, q.Y, q.Z, q.W}
	}
	return ch.Sample(t).Weights
}

// SamplePointers evaluates every pointer channel of the animation at time t (in seconds), in the order of Pointers.
func (a *Animation) SamplePointers(t float32) []PointerSample {
	if len(a.Pointers) == 0 {
		return nil
	}
	out := make([]PointerSample, len(a.Pointers))
	for i := range a.Pointers {
		out[i] = PointerSample{Pointer: a.Pointers[i].Pointer, Values: a.Pointers[i].Sample(t)}
	}
	return out
}

// IsNodeVisibilityPointer reports whether pointer names a node's KHR_node_visibility visible property, a bool that KHR_animation_pointer keys as unsigned bytes, 0 for false and any other value for true, and samples with STEP.
// It does not allocate, so samplers may call it every frame; whether the node index exists is left to the caller.
func IsNodeVisibilityPointer(pointer string) bool {
	rest, ok := strings.CutSuffix(pointer, "/extensions/"+ExtNodeVisibility+"/visible")
	if !ok {
		return false
	}
	idx, ok := strings.CutPrefix(rest, "/nodes/")
	return ok && idx != "" && !strings.ContainsAny(idx, "/~")
}

func isNodeRotationPointer(pointer string) bool {
	seg, err := splitPointer(pointer)
	return err == nil && len(seg) == 3 && seg[0] == "nodes" && seg[2] == "rotation"
}

// pointerUnescaper decodes RFC 6901 escapes, "~1" before "~0" so "~01" reads as "~1".
var pointerUnescaper = strings.NewReplacer("~1", "/", "~0", "~")

// splitPointer returns the unescaped reference tokens of a JSON pointer, which must name a property below the document root.
func splitPointer(pointer string) ([]string, error) {
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("pointer %q must start with /", pointer)
	}
	seg := strings.Split(pointer[1:], "/")
	for i, s := range seg {
		for j := 0; j < len(s); j++ {
			if s[j] == '~' && (j+1 == len(s) || (s[j+1] != '0' && s[j+1] != '1')) {
				return nil, fmt.Errorf("pointer %q has an invalid ~ escape", pointer)
			}
		}
		seg[i] = pointerUnescaper.Replace(s)
	}
	return seg, nil
}

// pointerIndex parses a reference token as an index below n: decimal digits without a leading zero.
func pointerIndex(s string, n int) (int, bool) {
	i, err := strconv.Atoi(s)
	if err != nil || i < 0 || i >= n || strconv.Itoa(i) != s {
		return 0, false
	}
	return i, true
}

// SetPointer writes values to the property the KHR_animation_pointer JSON pointer names and reports whether it did. It knows node translation, rotation, scale, weights and KHR_node_visibility visible, which sets Node.Hidden when its single value is 0; material baseColorFactor, metallicFactor, roughnessFactor, emissiveFactor, alphaCutoff, normalTexture scale, occlusionTexture strength, KHR_materials_emissive_strength and the KHR_texture_transform offset, scale and rotation of each core texture slot the material has; KHR_lights_punctual color, intensity, range and spot cone angles; and perspective camera yfov, aspectRatio, znear and zfar and orthographic camera xmag, ymag, znear and zfar. It leaves the document unchanged and returns false for any other property, an index out of range, or a value count that does not match the property.
func (d *Document) SetPointer(pointer string, values []float32) bool {
	seg, err := splitPointer(pointer)
	if err != nil || len(seg) < 3 {
		return false
	}
	switch seg[0] {
	case "nodes":
		i, ok := pointerIndex(seg[1], len(d.Nodes))
		if !ok {
			return false
		}
		if len(seg) == 5 && seg[2] == "extensions" && seg[3] == ExtNodeVisibility && seg[4] == "visible" {
			if len(values) != 1 || math.IsNaN(float64(values[0])) || math.IsInf(float64(values[0]), 0) {
				return false
			}
			d.Nodes[i].Hidden = values[0] == 0
			return true
		}
		if len(seg) != 3 {
			return false
		}
		return setNodePointer(&d.Nodes[i], seg[2], values)
	case "materials":
		i, ok := pointerIndex(seg[1], len(d.Materials))
		if !ok {
			return false
		}
		return setMaterialPointer(&d.Materials[i], seg[2:], values)
	case "cameras":
		i, ok := pointerIndex(seg[1], len(d.Cameras))
		if !ok || len(seg) != 4 {
			return false
		}
		return setCameraPointer(&d.Cameras[i], seg[2], seg[3], values)
	case "extensions":
		if len(seg) < 5 || seg[1] != extLightsPunctual || seg[2] != "lights" {
			return false
		}
		i, ok := pointerIndex(seg[3], len(d.Lights))
		if !ok {
			return false
		}
		return setLightPointer(&d.Lights[i], seg[4:], values)
	}
	return false
}

func setNodePointer(n *Node, prop string, v []float32) bool {
	switch {
	case prop == "translation" && len(v) == 3:
		n.Translation = math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
	case prop == "rotation" && len(v) == 4:
		n.Rotation = math3d.Quat{X: v[0], Y: v[1], Z: v[2], W: v[3]}.Norm()
	case prop == "scale" && len(v) == 3:
		n.Scale = math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
	case prop == "weights" && len(v) > 0:
		n.Weights = append(n.Weights[:0], v...)
		return true
	default:
		return false
	}
	n.HasMatrix = false
	return true
}

func setMaterialPointer(m *Material, seg []string, v []float32) bool {
	key := strings.Join(seg, "/")
	switch {
	case key == "pbrMetallicRoughness/baseColorFactor" && len(v) == 4:
		m.BaseColorFactor = math3d.Vec4{X: v[0], Y: v[1], Z: v[2], W: v[3]}
	case key == "pbrMetallicRoughness/metallicFactor" && len(v) == 1:
		m.MetallicFactor = v[0]
	case key == "pbrMetallicRoughness/roughnessFactor" && len(v) == 1:
		m.RoughnessFactor = v[0]
	case key == "emissiveFactor" && len(v) == 3:
		m.EmissiveFactor = math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
	case key == "alphaCutoff" && len(v) == 1:
		m.AlphaCutoff = v[0]
	case key == "normalTexture/scale" && len(v) == 1 && m.NormalTexture != nil:
		m.NormalTexture.Scale = v[0]
	case key == "occlusionTexture/strength" && len(v) == 1 && m.OcclusionTexture != nil:
		m.OcclusionTexture.Strength = v[0]
	case key == "extensions/KHR_materials_emissive_strength/emissiveStrength" && len(v) == 1:
		return setEmissiveStrength(m, v[0])
	default:
		return setTextureTransformPointer(m, key, v)
	}
	return true
}

// setEmissiveStrength rewrites the material's KHR_materials_emissive_strength payload, which Material.EmissiveStrength reads, keeping its other members.
func setEmissiveStrength(m *Material, s float32) bool {
	const name = "KHR_materials_emissive_strength"
	ext := map[string]json.RawMessage{}
	if raw := m.Extensions[name]; len(raw) > 0 && json.Unmarshal(raw, &ext) != nil {
		return false
	}
	if ext == nil {
		// A JSON null payload unmarshals to a nil map.
		ext = map[string]json.RawMessage{}
	}
	val, err := json.Marshal(s)
	if err != nil {
		return false
	}
	ext["emissiveStrength"] = val
	out, err := json.Marshal(ext)
	if err != nil {
		return false
	}
	if m.Extensions == nil {
		m.Extensions = make(map[string]json.RawMessage, 1)
	}
	m.Extensions[name] = out
	return true
}

func setTextureTransformPointer(m *Material, key string, v []float32) bool {
	slot, prop, ok := strings.Cut(key, "/extensions/"+extTextureTransform+"/")
	if !ok {
		return false
	}
	var ref *TextureRef
	switch slot {
	case "pbrMetallicRoughness/baseColorTexture":
		ref = m.BaseColorTexture
	case "pbrMetallicRoughness/metallicRoughnessTexture":
		ref = m.MetallicRoughnessTexture
	case "normalTexture":
		ref = m.NormalTexture
	case "occlusionTexture":
		ref = m.OcclusionTexture
	case "emissiveTexture":
		ref = m.EmissiveTexture
	}
	if ref == nil {
		return false
	}
	tr := DefaultTextureTransform()
	if ref.Transform != nil {
		tr = *ref.Transform
	}
	switch {
	case prop == "offset" && len(v) == 2:
		tr.Offset = [2]float32{v[0], v[1]}
	case prop == "scale" && len(v) == 2:
		tr.Scale = [2]float32{v[0], v[1]}
	case prop == "rotation" && len(v) == 1:
		tr.Rotation = v[0]
	default:
		return false
	}
	ref.Transform = &tr
	return true
}

func setCameraPointer(c *Camera, projection, prop string, v []float32) bool {
	if len(v) != 1 || string(c.Type) != projection {
		return false
	}
	switch projection + "/" + prop {
	case "perspective/yfov":
		c.YFOV = v[0]
	case "perspective/aspectRatio":
		c.AspectRatio = v[0]
	case "orthographic/xmag":
		c.XMag = v[0]
	case "orthographic/ymag":
		c.YMag = v[0]
	case "perspective/znear", "orthographic/znear":
		c.ZNear = v[0]
	case "perspective/zfar", "orthographic/zfar":
		c.ZFar = v[0]
	default:
		return false
	}
	return true
}

func setLightPointer(l *Light, seg []string, v []float32) bool {
	switch key := strings.Join(seg, "/"); {
	case key == "color" && len(v) == 3:
		l.Color = [3]float32{v[0], v[1], v[2]}
	case key == "intensity" && len(v) == 1:
		l.Intensity = v[0]
	case key == "range" && len(v) == 1:
		l.Range = v[0]
	case key == "spot/innerConeAngle" && len(v) == 1 && l.Type == LightSpot:
		l.InnerCone = v[0]
	case key == "spot/outerConeAngle" && len(v) == 1 && l.Type == LightSpot:
		l.OuterCone = v[0]
	default:
		return false
	}
	return true
}
