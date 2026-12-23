package gltf

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ExtMeshGPUInstancing is the EXT_mesh_gpu_instancing node extension: per-instance TRANSLATION, ROTATION and SCALE accessors (plus application-specific attributes named with a leading underscore) that draw the node's mesh once per instance.
const ExtMeshGPUInstancing = "EXT_mesh_gpu_instancing"

// NodeInstances holds the instances of a node's EXT_mesh_gpu_instancing extension. Instance i draws the node's mesh with the node's world matrix times the instance's own translation, rotation and scale (Transform); the node's children and its camera or light are not instanced.
type NodeInstances struct {
	// Count is the number of instances, the count every attribute accessor shares.
	Count int
	// Translations, Rotations and Scales hold the TRANSLATION, ROTATION and SCALE attributes, one per instance, decoded to float32 with normalized integers unpacked. Each is nil when the extension does not give its attribute, which then defaults to zero, the identity rotation and one.
	Translations []math3d.Vec3
	Rotations    []math3d.Quat
	Scales       []math3d.Vec3
	// Custom holds the application-specific per-instance attributes, those whose names start with an underscore (such as _COLOR or _ID), by name, decoded as Primitive.Custom decodes vertex attributes. SCALAR, VEC2, VEC3, VEC4 and MAT4 accessors are decoded (MAT4 as 16 column-major float32 values per element); MAT2 and MAT3 stay in Attributes only. It is nil when the extension has none.
	Custom map[string]CustomAttribute
	// Attributes maps each attribute name of the extension to its accessor index, including names that are neither standard nor underscore-prefixed, which are not decoded.
	Attributes map[string]int
}

// Transform returns instance i's local transform, with the defaults for the attributes the extension does not give. Its rotation is the ROTATION value as stored, which the glTF specification requires to be a unit quaternion.
func (in *NodeInstances) Transform(i int) math3d.Transform {
	t := math3d.TransformIdentity()
	if in.Translations != nil {
		t.Pos = in.Translations[i]
	}
	if in.Rotations != nil {
		t.Rot = in.Rotations[i]
	}
	if in.Scales != nil {
		t.Scale = in.Scales[i]
	}
	return t
}

type rawMeshGPUInstancing struct {
	Attributes map[string]int `json:"attributes"`
}

// loadNodeInstancing decodes the EXT_mesh_gpu_instancing extension of each node into Node.Instances, once the accessors, meshes and nodes are loaded.
func (d *Document) loadNodeInstancing(decodedBytes *uint64) error {
	for ni := range d.Nodes {
		raw, ok := d.Nodes[ni].Extensions[ExtMeshGPUInstancing]
		// The extension defines no behavior for a node without a mesh, so such a node keeps the payload in Extensions only.
		if !ok || d.Nodes[ni].Mesh < 0 {
			continue
		}
		in, err := d.nodeInstances(ni, raw, decodedBytes)
		if err != nil {
			return itemError(err, "nodes", ni)
		}
		d.Nodes[ni].Instances = in
	}
	return nil
}

// nodeInstances decodes node ni's EXT_mesh_gpu_instancing payload raw.
func (d *Document) nodeInstances(ni int, raw json.RawMessage, decodedBytes *uint64) (*NodeInstances, error) {
	// p is the JSON path of a field of the extension object.
	p := func(field ...any) string {
		return loaderr.Path(append([]any{"nodes", ni, "extensions", ExtMeshGPUInstancing}, field...)...)
	}
	var ext rawMeshGPUInstancing
	if err := json.Unmarshal(raw, &ext); err != nil {
		return nil, loaderr.Errorf(p(), fixGLTF, "gltf: parse %s: %w", ExtMeshGPUInstancing, err)
	}
	if len(ext.Attributes) == 0 {
		return nil, loaderr.Errorf(p("attributes"), "give the extension at least one of TRANSLATION, ROTATION and SCALE, or remove it", "gltf: %s has no attributes", ExtMeshGPUInstancing)
	}
	names := slices.Sorted(maps.Keys(ext.Attributes))
	in := &NodeInstances{Count: -1, Attributes: make(map[string]int, len(names))}
	for _, name := range names {
		accIdx := ext.Attributes[name]
		if accIdx < 0 || accIdx >= len(d.Accessors) {
			return nil, loaderr.Errorf(p("attributes", name), fixGLTF, "gltf: %s attribute %s references invalid accessor %d", ExtMeshGPUInstancing, name, accIdx)
		}
		acc := d.Accessors[accIdx]
		if in.Count < 0 {
			in.Count = acc.Count
		} else if acc.Count != in.Count {
			return nil, loaderr.Errorf(p("attributes", name), "give every instance attribute the same number of elements", "gltf: %s attribute %s has %d elements, want %d", ExtMeshGPUInstancing, name, acc.Count, in.Count)
		}
		in.Attributes[name] = accIdx
	}
	for _, name := range names {
		accIdx := ext.Attributes[name]
		acc := d.Accessors[accIdx]
		var err error
		switch {
		case name == "TRANSLATION" || name == "SCALE":
			if acc.Type != AccessorVec3 {
				return nil, loaderr.Errorf(p("attributes", name), fixGLTF, "gltf: %s attribute %s must be VEC3, got %s", ExtMeshGPUInstancing, name, acc.Type)
			}
			if err = d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*12); err != nil {
				return nil, err
			}
			var vs []math3d.Vec3
			if vs, err = d.ReadVec3(accIdx); err == nil {
				for i, v := range vs {
					if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) {
						err = fmt.Errorf("element %d is not finite", i)
						break
					}
				}
			}
			if name == "TRANSLATION" {
				in.Translations = vs
			} else {
				in.Scales = vs
			}
		case name == "ROTATION":
			if acc.Type != AccessorVec4 {
				return nil, loaderr.Errorf(p("attributes", name), fixGLTF, "gltf: %s attribute ROTATION must be VEC4, got %s", ExtMeshGPUInstancing, acc.Type)
			}
			// A unit quaternion needs FLOAT or normalized BYTE or SHORT components (EXT_mesh_gpu_instancing, KHR_mesh_quantization).
			if acc.ComponentType != ComponentFloat && !(acc.Normalized && (acc.ComponentType == ComponentByte || acc.ComponentType == ComponentShort)) {
				return nil, loaderr.Errorf(p("attributes", name), "store ROTATION as FLOAT, or as normalized BYTE or SHORT", "gltf: %s attribute ROTATION has component type %d", ExtMeshGPUInstancing, acc.ComponentType)
			}
			if err = d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*16); err != nil {
				return nil, err
			}
			var vs []math3d.Vec4
			if vs, err = d.ReadVec4(accIdx); err == nil {
				in.Rotations = make([]math3d.Quat, len(vs))
				for i, v := range vs {
					if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) || !finite32(v.W) {
						err = fmt.Errorf("element %d is not finite", i)
						break
					}
					in.Rotations[i] = math3d.Quat{X: v.X, Y: v.Y, Z: v.Z, W: v.W}
				}
			}
		case strings.HasPrefix(name, "_"):
			comps := acc.Type.Components()
			if acc.Type != AccessorScalar && acc.Type != AccessorVec2 && acc.Type != AccessorVec3 && acc.Type != AccessorVec4 && acc.Type != AccessorMat4 {
				continue
			}
			if err = d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*uint64(comps)*4); err != nil {
				return nil, err
			}
			var data []float32
			if data, err = d.readFloats(accIdx); err == nil {
				if in.Custom == nil {
					in.Custom = make(map[string]CustomAttribute)
				}
				in.Custom[name] = CustomAttribute{ComponentType: acc.ComponentType, Normalized: acc.Normalized, Components: comps, Data: data}
			}
		}
		if err != nil {
			return nil, loaderr.Errorf(p("attributes", name), fixGLTF, "gltf: %s attribute %s: %w", ExtMeshGPUInstancing, name, err)
		}
	}
	return in, nil
}
