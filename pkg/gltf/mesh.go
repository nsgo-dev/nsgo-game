package gltf

import (
	"encoding/json"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PrimitiveMode specifies the topology of a mesh primitive.
type PrimitiveMode int

const (
	ModePoints        PrimitiveMode = 0
	ModeLines         PrimitiveMode = 1
	ModeLineLoop      PrimitiveMode = 2
	ModeLineStrip     PrimitiveMode = 3
	ModeTriangles     PrimitiveMode = 4
	ModeTriangleStrip PrimitiveMode = 5
	ModeTriangleFan   PrimitiveMode = 6
)

// MorphTarget holds vertex attribute displacement deltas for a single morph target.
type MorphTarget struct {
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	Tangents  []math3d.Vec3
	// TexCoords holds the target's TEXCOORD_n deltas at index n, with a nil entry for each lower set it does not move; it is nil when the target has no TEXCOORD_n.
	TexCoords [][]math3d.Vec2
	// Colors holds the target's COLOR_n deltas at index n as RGBA, a VEC3 delta leaving alpha unchanged (W 0), with a nil entry for each lower set it does not change; it is nil when the target has no COLOR_n.
	Colors [][]math3d.Vec4
}

// Primitive holds decoded geometry attributes, indices, bounding volume,
// morph targets, and KHR_materials_variants mappings for a single draw primitive.
// Material is -1 when no default material is assigned.
type Primitive struct {
	Mode       PrimitiveMode
	Material   int
	Positions  []math3d.Vec3
	Normals    []math3d.Vec3
	Tangents   []math3d.Vec4
	TexCoords0 []math3d.Vec2
	TexCoords1 []math3d.Vec2
	// TexCoords holds every UV set, TEXCOORD_n at index n, for n from 0 up to the last set of an unbroken run from TEXCOORD_0, as glTF 2.0 §3.7.2.1 numbers them. TexCoords[0] and TexCoords[1] are the same slices as TexCoords0 and TexCoords1, which remain for code that reads only those sets. It is nil when the primitive has no TEXCOORD_0.
	TexCoords [][]math3d.Vec2
	Colors0   []math3d.Vec4
	// Colors holds every vertex color set, COLOR_n at index n, for n from 0 up to the last set of an unbroken run from COLOR_0, as glTF 2.0 §3.7.2.1 numbers them. Colors[0] is the same slice as Colors0, which remains for code that reads only the first set. It is nil when the primitive has no COLOR_0.
	Colors   [][]math3d.Vec4
	Joints0  [][4]uint16
	Weights0 []math3d.Vec4
	// Joints and Weights hold every skinning set, JOINTS_n and WEIGHTS_n at index n, for n from 0 up to the last set of an unbroken run from JOINTS_0 / WEIGHTS_0; a set with only one of the two attributes has a nil entry for the other. Joints[0] and Weights[0] are the same slices as Joints0 and Weights0, which remain for code that reads only the first set. Both are nil when the primitive has neither JOINTS_0 nor WEIGHTS_0.
	Joints          [][][4]uint16
	Weights         [][]math3d.Vec4
	Indices         []uint32
	Bounds          math3d.AABB
	Targets         []MorphTarget
	VariantMappings map[int]int
	Attributes      map[string]int
	// Custom holds the primitive's application-specific attributes, those whose names start with an underscore (glTF 2.0 §3.7.2.1), by name. SCALAR, VEC2, VEC3, VEC4 and MAT4 accessors are decoded (MAT4 as 16 column-major float32 values per element); MAT2 and MAT3 stay in Attributes only. It is nil when the primitive has none.
	Custom map[string]CustomAttribute
	// Faces holds the polygons the triangles were split from, as render3d.Mesh.Faces does: the corner count of each face, face f being the next Faces[f]-2 triangles. It comes from the extras [ExtrasFaces], which scenemodel.ExportGLB and the OBJ and PLY importers write, or from the triangle order of a primitive marked with FB_ngon_encoding. It is nil when every triangle is a face, when the file keeps none, and when what it keeps does not take exactly the primitive's triangles, as after an edit by a tool that does not know it.
	Faces  []uint32
	Extras json.RawMessage
}

// CustomAttribute is an application-specific vertex attribute of a [Primitive], decoded to float32 with normalized integers unpacked as glTF specifies.
type CustomAttribute struct {
	ComponentType ComponentType
	Normalized    bool
	Components    int // 1 to 4, or 16 for MAT4, from the accessor's type
	Data          []float32
}

// Mesh groups one or more geometry primitives and optional default morph weights.
type Mesh struct {
	Name       string
	Primitives []Primitive
	Weights    []float32
	Extras     json.RawMessage
	Extensions map[string]json.RawMessage
	// accessorTargetNames holds optional morph target names read from target accessor names when extras.targetNames omits them.
	accessorTargetNames []string
}

// TargetNames returns the names of the mesh's morph targets from its extras.targetNames, the convention Blender and most exporters write, in target order, or nil when its extras give none.
func (m *Mesh) TargetNames() []string {
	if len(m.Extras) == 0 {
		return nil
	}
	var extras struct {
		TargetNames []string `json:"targetNames"`
	}
	// Extras is free-form application data, so a value of another shape names no targets.
	if json.Unmarshal(m.Extras, &extras) != nil {
		return nil
	}
	return extras.TargetNames
}

// Skin defines skeletal joints and their inverse bind matrices.
// Skeleton is -1 when unset.
type Skin struct {
	Name                string
	Joints              []int
	Skeleton            int
	InverseBindMatrices []math3d.Mat4
	Extras              json.RawMessage
}

// EvaluateMorphPositions computes the morphed vertex positions for prim given
// morph target weights:
//
//	out[i] = prim.Positions[i] + sum_k(weights[k] * prim.Targets[k].Positions[i])
//
// If out has sufficient capacity it is reused without allocation; otherwise a
// new slice is allocated and returned.
func EvaluateMorphPositions(prim Primitive, weights []float32, out []math3d.Vec3) []math3d.Vec3 {
	n := len(prim.Positions)
	if n == 0 {
		return out[:0]
	}
	if cap(out) >= n {
		out = out[:n]
	} else {
		out = make([]math3d.Vec3, n)
	}
	copy(out, prim.Positions)

	limit := min(len(weights), len(prim.Targets))
	for k := range limit {
		w := weights[k]
		if w == 0 {
			continue
		}
		deltas := prim.Targets[k].Positions
		m := min(n, len(deltas))
		if m == 0 {
			continue
		}
		dst := out[:m]
		src := deltas[:m]
		for i := range dst {
			d := src[i]
			dst[i].X += d.X * w
			dst[i].Y += d.Y * w
			dst[i].Z += d.Z * w
		}
	}
	return out
}

// EvaluateMorphNormals computes the morphed and re-normalized vertex normals
// for prim given morph target weights. If out has sufficient capacity it is
// reused without allocation.
func EvaluateMorphNormals(prim Primitive, weights []float32, out []math3d.Vec3) []math3d.Vec3 {
	n := len(prim.Normals)
	if n == 0 {
		return out[:0]
	}
	if cap(out) >= n {
		out = out[:n]
	} else {
		out = make([]math3d.Vec3, n)
	}
	copy(out, prim.Normals)

	limit := min(len(weights), len(prim.Targets))
	morphed := false
	for k := range limit {
		w := weights[k]
		if w == 0 {
			continue
		}
		deltas := prim.Targets[k].Normals
		m := min(n, len(deltas))
		if m == 0 {
			continue
		}
		morphed = true
		dst := out[:m]
		src := deltas[:m]
		for i := range dst {
			d := src[i]
			dst[i].X += d.X * w
			dst[i].Y += d.Y * w
			dst[i].Z += d.Z * w
		}
	}
	if morphed {
		for i := range out {
			out[i] = out[i].Norm()
		}
	}
	return out
}

func computeAABB(positions []math3d.Vec3) math3d.AABB {
	if len(positions) == 0 {
		return math3d.AABBEmpty()
	}
	minV := positions[0]
	maxV := positions[0]
	for _, p := range positions[1:] {
		if p.X < minV.X {
			minV.X = p.X
		}
		if p.Y < minV.Y {
			minV.Y = p.Y
		}
		if p.Z < minV.Z {
			minV.Z = p.Z
		}
		if p.X > maxV.X {
			maxV.X = p.X
		}
		if p.Y > maxV.Y {
			maxV.Y = p.Y
		}
		if p.Z > maxV.Z {
			maxV.Z = p.Z
		}
	}
	return math3d.AABB{Min: minV, Max: maxV}
}

// DrawableTriangles returns the geometry of the default scene's drawable nodes (see [Document.DrawableNodes]) as one indexed triangle list in world space, with triangle strips and fans expanded and the winding of mirrored nodes reversed so every triangle keeps its outward front face. Points and lines are left out, and a document without triangles returns nil slices.
func (d *Document) DrawableTriangles() (positions []math3d.Vec3, indices []uint32) {
	nodes := d.DrawableNodes()
	if len(nodes) == 0 {
		return nil, nil
	}
	// Pre-calculate upper-bound vertex and index capacities to avoid repeated slice reallocations.
	var estPos, estIdx int
	for _, ni := range nodes {
		for pi := range d.Meshes[d.Nodes[ni].Mesh].Primitives {
			prim := &d.Meshes[d.Nodes[ni].Mesh].Primitives[pi]
			count := len(prim.Positions)
			if prim.Indices != nil {
				count = len(prim.Indices)
			}
			var triIdx int
			switch prim.Mode {
			case ModeTriangles:
				triIdx = (count / 3) * 3
			case ModeTriangleStrip, ModeTriangleFan:
				if count >= 3 {
					triIdx = (count - 2) * 3
				}
			}
			if triIdx > 0 {
				estPos += len(prim.Positions)
				estIdx += triIdx
			}
		}
	}
	if estIdx == 0 {
		return nil, nil
	}
	positions = make([]math3d.Vec3, 0, estPos)
	indices = make([]uint32, 0, estIdx)

	for _, ni := range nodes {
		node := &d.Nodes[ni]
		world := node.WorldMatrix
		flip := world.Det() < 0
		prims := d.Meshes[node.Mesh].Primitives
		for pi := range prims {
			prim := &prims[pi]
			n := uint32(len(prim.Positions))
			base := uint32(len(positions))
			prevIdxLen := len(indices)

			if prim.Indices != nil {
				src := prim.Indices
				count := len(src)
				switch prim.Mode {
				case ModeTriangles:
					if !flip {
						for i := 0; i+2 < count; i += 3 {
							a, b, c := src[i], src[i+1], src[i+2]
							if a < n && b < n && c < n {
								indices = append(indices, base+a, base+b, base+c)
							}
						}
					} else {
						for i := 0; i+2 < count; i += 3 {
							a, b, c := src[i], src[i+1], src[i+2]
							if a < n && b < n && c < n {
								indices = append(indices, base+a, base+c, base+b)
							}
						}
					}
				case ModeTriangleStrip:
					for i := 0; i+2 < count; i++ {
						var a, b, c uint32
						if i%2 == 0 {
							a, b, c = src[i], src[i+1], src[i+2]
						} else {
							a, b, c = src[i+1], src[i], src[i+2]
						}
						if a < n && b < n && c < n {
							if flip {
								b, c = c, b
							}
							indices = append(indices, base+a, base+b, base+c)
						}
					}
				case ModeTriangleFan:
					if count >= 3 {
						a := src[0]
						if a < n {
							for i := 1; i+1 < count; i++ {
								b, c := src[i], src[i+1]
								if b < n && c < n {
									if flip {
										b, c = c, b
									}
									indices = append(indices, base+a, base+b, base+c)
								}
							}
						}
					}
				}
			} else {
				count := len(prim.Positions)
				switch prim.Mode {
				case ModeTriangles:
					if !flip {
						for i := 0; i+2 < count; i += 3 {
							indices = append(indices, base+uint32(i), base+uint32(i+1), base+uint32(i+2))
						}
					} else {
						for i := 0; i+2 < count; i += 3 {
							indices = append(indices, base+uint32(i), base+uint32(i+2), base+uint32(i+1))
						}
					}
				case ModeTriangleStrip:
					for i := 0; i+2 < count; i++ {
						var a, b, c uint32
						if i%2 == 0 {
							a, b, c = uint32(i), uint32(i+1), uint32(i+2)
						} else {
							a, b, c = uint32(i+1), uint32(i), uint32(i+2)
						}
						if flip {
							b, c = c, b
						}
						indices = append(indices, base+a, base+b, base+c)
					}
				case ModeTriangleFan:
					for i := 1; i+1 < count; i++ {
						b, c := uint32(i), uint32(i+1)
						if flip {
							b, c = c, b
						}
						indices = append(indices, base, base+b, base+c)
					}
				}
			}

			if len(indices) == prevIdxLen {
				continue
			}
			for _, p := range prim.Positions {
				positions = append(positions, world.TransformPoint(p))
			}
		}
	}
	if len(indices) == 0 {
		return nil, nil
	}
	return positions, indices
}
