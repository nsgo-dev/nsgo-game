package csg

import (
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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
	// VertexColors writes the vertex colors of this material's faces as COLOR_0 (float VEC4, linear RGBA) when the result carries LinearColors, as a scene material's vertexColors: true draws them. glTF viewers multiply COLOR_0 into the base color whether or not a material asks for it, so colors are written only for the materials that set this.
	VertexColors bool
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

// EncodeGLB encodes res into a deterministic binary glTF 2.0 (.glb) document with one primitive per distinct material ID, POSITION/NORMAL/TEXCOORD_0 attributes, COLOR_0 on the primitives of materials that set GLBMaterial.VertexColors when res has LinearColors, and optional extras.collider metadata. A result without LinearColors, or materials without VertexColors, encode exactly as they did before COLOR_0 was written.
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
		Accessors   []glb.Accessor   `json:"accessors"`
		BufferViews []glb.BufferView `json:"bufferViews"`
		Buffers     []glb.Buffer     `json:"buffers"`
	}

	var bb glb.BufferBuilder
	var materials []gltfMaterial
	var primitives []gltfPrimitive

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
			mat.VertexColors = src.VertexColors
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

		posAcc := bb.AddVec3(m.Positions, glb.TargetArrayBuffer, true)
		attrs := map[string]int{"POSITION": posAcc}

		if len(m.Normals) == len(m.Positions) {
			attrs["NORMAL"] = bb.AddVec3(m.Normals, glb.TargetArrayBuffer, false)
		}
		if len(m.UVs) == len(m.Positions) {
			attrs["TEXCOORD_0"] = bb.AddVec2(m.UVs, glb.TargetArrayBuffer)
		}
		if mat.VertexColors && len(m.LinearColors) == len(m.Positions) {
			attrs["COLOR_0"] = bb.AddVec4(m.LinearColors, glb.TargetArrayBuffer)
		}
		idxAcc := bb.AddIndicesCompact(m.Indices, len(m.Positions))

		primitives = append(primitives, gltfPrimitive{
			Attributes: attrs,
			Indices:    idxAcc,
			Material:   matIdx,
			Mode:       glb.ModeTriangles,
		})
	}
	binBytes := bb.Bytes()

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
		Accessors:   bb.Accessors(),
		BufferViews: bb.BufferViews(),
		Buffers:     []glb.Buffer{{ByteLength: len(binBytes)}},
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("csg: encode GLB JSON: %w", err)
	}
	out, err := glb.Encode(jsonBytes, binBytes)
	if err != nil {
		return nil, fmt.Errorf("csg: %w", err)
	}
	return out, nil
}
