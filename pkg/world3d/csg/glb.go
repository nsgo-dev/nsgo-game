package csg

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"

	"github.com/nsgo-dev/game/internal/glb"
	"github.com/nsgo-dev/game/pkg/math3d"
)

// GLBMaterial describes one PBR metallic-roughness material written into a
// baked .glb by EncodeGLB.
type GLBMaterial struct {
	Name        string
	BaseColor   math3d.Vec4
	Metallic    float32
	Roughness   float32
	Emissive    math3d.Vec3
	DoubleSided bool
}

// GLBCollider records optional extras.collider metadata on the baked GLB node
// so physics3d.BuildGLTFColliders recreates a TriMeshCollider after baking.
type GLBCollider struct {
	Enabled bool
	Tag     string
	Layer   uint32
	Mask    uint32
}

// GLBOptions configures EncodeGLB.
type GLBOptions struct {
	// Name is the glTF node and mesh name (defaults to "csg").
	Name string
	// Materials maps each Result MaterialID (by slice index) to its PBR surface.
	// Missing entries default to white, non-metallic, roughness 1.
	Materials []GLBMaterial
	// Collider optionally attaches extras.collider metadata for a trimesh collider.
	Collider GLBCollider
}

// EncodeGLB encodes res into a deterministic binary glTF 2.0 (.glb) document
// with one primitive per distinct material ID, POSITION/NORMAL/TEXCOORD_0
// attributes, and optional extras.collider metadata.
func EncodeGLB(res Result, opts GLBOptions) ([]byte, error) {
	submeshes := res.SubMeshes()
	if len(submeshes) == 0 {
		return nil, fmt.Errorf("%w: cannot encode empty CSG result to GLB", ErrInvalidInput)
	}
	name := opts.Name
	if name == "" {
		name = "csg"
	}

	type gltfAsset struct {
		Version   string `json:"version"`
		Generator string `json:"generator"`
	}
	type gltfBuffer struct {
		ByteLength int `json:"byteLength"`
	}
	type gltfBufferView struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		Target     int `json:"target,omitempty"`
	}
	type gltfAccessor struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	type gltfPBR struct {
		BaseColorFactor [4]float32 `json:"baseColorFactor"`
		MetallicFactor  float32    `json:"metallicFactor"`
		RoughnessFactor float32    `json:"roughnessFactor"`
	}
	type gltfMaterial struct {
		Name                 string     `json:"name,omitempty"`
		PBRMetallicRoughness gltfPBR    `json:"pbrMetallicRoughness"`
		EmissiveFactor       [3]float32 `json:"emissiveFactor,omitempty"`
		DoubleSided          bool       `json:"doubleSided,omitempty"`
	}
	type gltfPrimitive struct {
		Attributes map[string]int `json:"attributes"`
		Indices    int            `json:"indices"`
		Material   int            `json:"material"`
		Mode       int            `json:"mode"`
	}
	type gltfMesh struct {
		Name       string          `json:"name"`
		Primitives []gltfPrimitive `json:"primitives"`
	}
	type gltfColliderExtras struct {
		Shape string `json:"shape"`
		Tag   string `json:"tag,omitempty"`
		Layer uint32 `json:"layer,omitempty"`
		Mask  uint32 `json:"mask,omitempty"`
	}
	type gltfNodeExtras struct {
		Collider *gltfColliderExtras `json:"collider,omitempty"`
	}
	type gltfNode struct {
		Name   string          `json:"name"`
		Mesh   int             `json:"mesh"`
		Extras *gltfNodeExtras `json:"extras,omitempty"`
	}
	type gltfScene struct {
		Nodes []int `json:"nodes"`
	}
	type gltfRoot struct {
		Asset       gltfAsset        `json:"asset"`
		Scene       int              `json:"scene"`
		Scenes      []gltfScene      `json:"scenes"`
		Nodes       []gltfNode       `json:"nodes"`
		Meshes      []gltfMesh       `json:"meshes"`
		Materials   []gltfMaterial   `json:"materials"`
		Accessors   []gltfAccessor   `json:"accessors"`
		BufferViews []gltfBufferView `json:"bufferViews"`
		Buffers     []gltfBuffer     `json:"buffers"`
	}

	var bin bytes.Buffer
	align4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}

	var bufferViews []gltfBufferView
	var accessors []gltfAccessor
	var materials []gltfMaterial
	var primitives []gltfPrimitive

	addBufferView := func(data []byte, target int) int {
		align4()
		off := bin.Len()
		bin.Write(data)
		idx := len(bufferViews)
		bufferViews = append(bufferViews, gltfBufferView{
			Buffer:     0,
			ByteOffset: off,
			ByteLength: len(data),
			Target:     target,
		})
		return idx
	}

	for matIdx, sm := range submeshes {
		m := sm.Mesh
		if err := m.Validate(); err != nil {
			return nil, fmt.Errorf("%w: submesh %d: %w", ErrInvalidInput, sm.MaterialID, err)
		}

		// Material entry.
		mat := GLBMaterial{
			Name:      fmt.Sprintf("mat_%d", sm.MaterialID),
			BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			Roughness: 1,
		}
		if sm.MaterialID >= 0 && sm.MaterialID < len(opts.Materials) {
			src := opts.Materials[sm.MaterialID]
			if src.Name != "" {
				mat.Name = src.Name
			}
			if src.BaseColor != (math3d.Vec4{}) {
				mat.BaseColor = src.BaseColor
			}
			mat.Metallic = src.Metallic
			mat.Roughness = src.Roughness
			mat.Emissive = src.Emissive
			mat.DoubleSided = src.DoubleSided
		}
		gm := gltfMaterial{
			Name: mat.Name,
			PBRMetallicRoughness: gltfPBR{
				BaseColorFactor: [4]float32{mat.BaseColor.X, mat.BaseColor.Y, mat.BaseColor.Z, mat.BaseColor.W},
				MetallicFactor:  mat.Metallic,
				RoughnessFactor: mat.Roughness,
			},
			EmissiveFactor: [3]float32{mat.Emissive.X, mat.Emissive.Y, mat.Emissive.Z},
			DoubleSided:    mat.DoubleSided,
		}
		materials = append(materials, gm)

		// POSITION buffer + bounds.
		posBuf := make([]byte, len(m.Positions)*12)
		minP := m.Positions[0]
		maxP := m.Positions[0]
		for i, p := range m.Positions {
			if p.X < minP.X {
				minP.X = p.X
			}
			if p.Y < minP.Y {
				minP.Y = p.Y
			}
			if p.Z < minP.Z {
				minP.Z = p.Z
			}
			if p.X > maxP.X {
				maxP.X = p.X
			}
			if p.Y > maxP.Y {
				maxP.Y = p.Y
			}
			if p.Z > maxP.Z {
				maxP.Z = p.Z
			}
			binary.LittleEndian.PutUint32(posBuf[i*12+0:], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(posBuf[i*12+4:], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(posBuf[i*12+8:], math.Float32bits(p.Z))
		}
		posBV := addBufferView(posBuf, 34962) // ARRAY_BUFFER
		posAcc := len(accessors)
		accessors = append(accessors, gltfAccessor{
			BufferView:    posBV,
			ComponentType: 5126, // FLOAT
			Count:         len(m.Positions),
			Type:          "VEC3",
			Min:           []float32{minP.X, minP.Y, minP.Z},
			Max:           []float32{maxP.X, maxP.Y, maxP.Z},
		})

		attrs := map[string]int{"POSITION": posAcc}

		// NORMAL buffer.
		if len(m.Normals) == len(m.Positions) {
			nrmBuf := make([]byte, len(m.Normals)*12)
			for i, n := range m.Normals {
				binary.LittleEndian.PutUint32(nrmBuf[i*12+0:], math.Float32bits(n.X))
				binary.LittleEndian.PutUint32(nrmBuf[i*12+4:], math.Float32bits(n.Y))
				binary.LittleEndian.PutUint32(nrmBuf[i*12+8:], math.Float32bits(n.Z))
			}
			nrmBV := addBufferView(nrmBuf, 34962)
			nrmAcc := len(accessors)
			accessors = append(accessors, gltfAccessor{
				BufferView:    nrmBV,
				ComponentType: 5126,
				Count:         len(m.Normals),
				Type:          "VEC3",
			})
			attrs["NORMAL"] = nrmAcc
		}

		// TEXCOORD_0 buffer.
		if len(m.UVs) == len(m.Positions) {
			uvBuf := make([]byte, len(m.UVs)*8)
			for i, uv := range m.UVs {
				binary.LittleEndian.PutUint32(uvBuf[i*8+0:], math.Float32bits(uv.X))
				binary.LittleEndian.PutUint32(uvBuf[i*8+4:], math.Float32bits(uv.Y))
			}
			uvBV := addBufferView(uvBuf, 34962)
			uvAcc := len(accessors)
			accessors = append(accessors, gltfAccessor{
				BufferView:    uvBV,
				ComponentType: 5126,
				Count:         len(m.UVs),
				Type:          "VEC2",
			})
			attrs["TEXCOORD_0"] = uvAcc
		}

		// Indices buffer (uint16 when every index < 0xFFFF, else uint32).
		var idxBuf []byte
		idxCompType := 5125 // UNSIGNED_INT
		if len(m.Positions) <= math.MaxUint16 {
			idxCompType = 5123 // UNSIGNED_SHORT
			idxBuf = make([]byte, len(m.Indices)*2)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint16(idxBuf[i*2:], uint16(idx))
			}
		} else {
			idxBuf = make([]byte, len(m.Indices)*4)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint32(idxBuf[i*4:], idx)
			}
		}
		idxBV := addBufferView(idxBuf, 34963) // ELEMENT_ARRAY_BUFFER
		idxAcc := len(accessors)
		accessors = append(accessors, gltfAccessor{
			BufferView:    idxBV,
			ComponentType: idxCompType,
			Count:         len(m.Indices),
			Type:          "SCALAR",
		})

		primitives = append(primitives, gltfPrimitive{
			Attributes: attrs,
			Indices:    idxAcc,
			Material:   matIdx,
			Mode:       4, // TRIANGLES
		})
	}
	align4()

	var nodeExtras *gltfNodeExtras
	if opts.Collider.Enabled {
		tag := opts.Collider.Tag
		if tag == "" {
			tag = name
		}
		nodeExtras = &gltfNodeExtras{
			Collider: &gltfColliderExtras{
				Shape: "trimesh",
				Tag:   tag,
				Layer: opts.Collider.Layer,
				Mask:  opts.Collider.Mask,
			},
		}
	}

	root := gltfRoot{
		Asset: gltfAsset{
			Version:   "2.0",
			Generator: "nsgo-dev/game world3d/csg",
		},
		Scene:  0,
		Scenes: []gltfScene{{Nodes: []int{0}}},
		Nodes: []gltfNode{{
			Name:   name,
			Mesh:   0,
			Extras: nodeExtras,
		}},
		Meshes: []gltfMesh{{
			Name:       name,
			Primitives: primitives,
		}},
		Materials:   materials,
		Accessors:   accessors,
		BufferViews: bufferViews,
		Buffers:     []gltfBuffer{{ByteLength: bin.Len()}},
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("csg: encode GLB JSON: %w", err)
	}
	out, err := glb.Encode(jsonBytes, bin.Bytes())
	if err != nil {
		return nil, fmt.Errorf("csg: %w", err)
	}
	return out, nil
}
