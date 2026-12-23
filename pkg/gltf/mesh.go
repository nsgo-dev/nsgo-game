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
		for i := range m {
			out[i] = out[i].Add(deltas[i].Scale(w))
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
		if m > 0 {
			morphed = true
		}
		for i := range m {
			out[i] = out[i].Add(deltas[i].Scale(w))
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
	box := math3d.AABBEmpty()
	for _, p := range positions {
		box = box.ExpandPoint(p)
	}
	return box
}

// DrawableTriangles returns the geometry of the default scene's drawable nodes (see [Document.DrawableNodes]) as one indexed triangle list in world space, with triangle strips and fans expanded and the winding of mirrored nodes reversed so every triangle keeps its outward front face. Points and lines are left out, and a document without triangles returns nil slices.
func (d *Document) DrawableTriangles() (positions []math3d.Vec3, indices []uint32) {
	for _, ni := range d.DrawableNodes() {
		node := &d.Nodes[ni]
		world := node.WorldMatrix
		flip := world.Det() < 0
		for _, prim := range d.Meshes[node.Mesh].Primitives {
			count := len(prim.Positions)
			if prim.Indices != nil {
				count = len(prim.Indices)
			}
			at := func(i int) uint32 {
				if prim.Indices != nil {
					return prim.Indices[i]
				}
				return uint32(i)
			}
			base := uint32(len(positions))
			n := uint32(len(prim.Positions))
			added := false
			emit := func(a, b, c uint32) {
				if a >= n || b >= n || c >= n {
					return
				}
				if flip {
					b, c = c, b
				}
				indices = append(indices, base+a, base+b, base+c)
				added = true
			}
			switch prim.Mode {
			case ModeTriangles:
				for i := 0; i+2 < count; i += 3 {
					emit(at(i), at(i+1), at(i+2))
				}
			case ModeTriangleStrip:
				for i := 0; i+2 < count; i++ {
					if i%2 == 0 {
						emit(at(i), at(i+1), at(i+2))
					} else {
						emit(at(i+1), at(i), at(i+2))
					}
				}
			case ModeTriangleFan:
				for i := 1; i+1 < count; i++ {
					emit(at(0), at(i), at(i+1))
				}
			}
			if !added {
				continue
			}
			for _, p := range prim.Positions {
				positions = append(positions, world.TransformPoint(p))
			}
		}
	}
	return positions, indices
}
