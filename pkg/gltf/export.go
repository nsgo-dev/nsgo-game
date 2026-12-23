package gltf

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

type exportInstance struct {
	name        string
	meshIdx     int
	worldMat    math3d.Mat4
	normalMat   math3d.Mat3
	flipWinding bool
}

// collectExportInstances validates doc's scene graph and returns all mesh
// instances to export in deterministic pre-order traversal, computing world
// matrices without mutating doc.
func collectExportInstances(doc *Document) ([]exportInstance, error) {
	if doc == nil {
		return nil, errors.New("gltf: nil document")
	}
	if len(doc.Nodes) == 0 {
		if len(doc.Meshes) == 0 {
			return nil, errors.New("gltf: cannot export empty document")
		}
		out := make([]exportInstance, len(doc.Meshes))
		id4 := math3d.Mat4Identity()
		id3 := math3d.Mat3Identity()
		for i, m := range doc.Meshes {
			out[i] = exportInstance{
				name:      m.Name,
				meshIdx:   i,
				worldMat:  id4,
				normalMat: id3,
			}
		}
		return out, nil
	}

	n := len(doc.Nodes)
	parents := make([]int, n)
	locals := make([]math3d.Mat4, n)
	for i := range n {
		parents[i] = -1
		node := doc.Nodes[i]
		if node.HasMatrix {
			locals[i] = node.LocalMatrix
		} else if node.Rotation == (math3d.Quat{}) && node.Scale == (math3d.Vec3{}) {
			// Support zero-value hand-constructed Node structs without forcing zero scale.
			locals[i] = math3d.TRS(node.Translation, math3d.QuatIdentity(), math3d.Vec3One())
		} else {
			locals[i] = math3d.TRS(node.Translation, node.Rotation, node.Scale)
		}
		if !mat4Finite(locals[i]) {
			return nil, fmt.Errorf("gltf: node %d has non-finite transform", i)
		}
	}

	for parentIdx := range n {
		for _, childIdx := range doc.Nodes[parentIdx].Children {
			if childIdx < 0 || childIdx >= n {
				return nil, fmt.Errorf("gltf: node %d references out-of-range child %d", parentIdx, childIdx)
			}
			if childIdx == parentIdx {
				return nil, fmt.Errorf("gltf: node %d is a child of itself (cycle)", parentIdx)
			}
			if parents[childIdx] != -1 {
				return nil, fmt.Errorf("gltf: node %d has multiple parents (%d and %d)", childIdx, parents[childIdx], parentIdx)
			}
			parents[childIdx] = parentIdx
		}
	}

	// Verify the whole node graph is acyclic and compute world matrices.
	worlds := make([]math3d.Mat4, n)
	state := make([]uint8, n)
	var compute func(idx int, parentWorld math3d.Mat4) error
	compute = func(idx int, parentWorld math3d.Mat4) error {
		switch state[idx] {
		case 1:
			return fmt.Errorf("gltf: cycle detected involving node %d", idx)
		case 2:
			return fmt.Errorf("gltf: node %d visited more than once", idx)
		}
		state[idx] = 1
		world := parentWorld.Mul(locals[idx])
		if !mat4Finite(world) {
			return fmt.Errorf("gltf: node %d world matrix is non-finite", idx)
		}
		worlds[idx] = world
		for _, childIdx := range doc.Nodes[idx].Children {
			if err := compute(childIdx, world); err != nil {
				return err
			}
		}
		state[idx] = 2
		return nil
	}
	id4 := math3d.Mat4Identity()
	for i := range n {
		if parents[i] == -1 {
			if err := compute(i, id4); err != nil {
				return nil, err
			}
		}
	}
	for i, s := range state {
		if s != 2 {
			return nil, fmt.Errorf("gltf: cycle detected in node hierarchy at node %d", i)
		}
	}

	// Select scene roots.
	var roots []int
	if len(doc.Scenes) > 0 {
		sceneIdx := doc.Scene
		if sceneIdx < 0 {
			sceneIdx = 0
		}
		if sceneIdx >= len(doc.Scenes) {
			return nil, fmt.Errorf("gltf: default scene index %d out of range [0, %d)", sceneIdx, len(doc.Scenes))
		}
		roots = doc.Scenes[sceneIdx].Roots
	} else {
		if doc.Scene > 0 {
			return nil, fmt.Errorf("gltf: default scene index %d out of range (document has no scenes)", doc.Scene)
		}
		for i := range n {
			if parents[i] == -1 {
				roots = append(roots, i)
			}
		}
	}

	var instances []exportInstance
	visited := make([]bool, n)
	var walk func(idx int) error
	walk = func(idx int) error {
		if idx < 0 || idx >= n {
			return fmt.Errorf("gltf: scene root node %d out of range [0, %d)", idx, n)
		}
		if visited[idx] {
			return nil
		}
		visited[idx] = true
		node := doc.Nodes[idx]
		if node.Mesh >= 0 {
			if node.Mesh >= len(doc.Meshes) {
				return fmt.Errorf("gltf: node %d references out-of-range mesh %d", idx, node.Mesh)
			}
			world := worlds[idx]
			m3 := world.Mat3()
			det := m3.Det()
			normMat := m3
			if inv, ok := m3.Inverse(); ok {
				normMat = inv.Transpose()
			}
			name := node.Name
			if name == "" {
				name = doc.Meshes[node.Mesh].Name
			}
			instances = append(instances, exportInstance{
				name:        name,
				meshIdx:     node.Mesh,
				worldMat:    world,
				normalMat:   normMat,
				flipWinding: det < 0,
			})
		}
		for _, childIdx := range node.Children {
			if err := walk(childIdx); err != nil {
				return err
			}
		}
		return nil
	}
	for _, r := range roots {
		if err := walk(r); err != nil {
			return nil, err
		}
	}
	if len(instances) == 0 {
		return nil, errors.New("gltf: document has no meshes to export")
	}
	return instances, nil
}

func mat4Finite(m math3d.Mat4) bool {
	for _, v := range m {
		if !finite32(v) {
			return false
		}
	}
	return true
}

func validateExportPrimitive(doc *Document, meshIdx, primIdx int, prim Primitive) error {
	if prim.Mode < ModePoints || prim.Mode > ModeTriangleFan {
		return fmt.Errorf("gltf: mesh %d primitive %d has invalid mode %d", meshIdx, primIdx, prim.Mode)
	}
	if prim.Material >= len(doc.Materials) || prim.Material < -1 {
		return fmt.Errorf("gltf: mesh %d primitive %d has out-of-range material %d", meshIdx, primIdx, prim.Material)
	}
	// Validate any explicit accessor metadata attached to the primitive.
	for attrName, accIdx := range prim.Attributes {
		if accIdx < 0 || accIdx >= len(doc.Accessors) {
			return fmt.Errorf("gltf: mesh %d primitive %d attribute %q references out-of-range accessor %d", meshIdx, primIdx, attrName, accIdx)
		}
		acc := doc.Accessors[accIdx]
		if acc.Count < 0 {
			return fmt.Errorf("gltf: mesh %d primitive %d accessor %d has negative count %d", meshIdx, primIdx, accIdx, acc.Count)
		}
		if acc.BufferView >= 0 {
			if acc.BufferView >= len(doc.BufferViews) {
				return fmt.Errorf("gltf: mesh %d primitive %d accessor %d references out-of-range bufferView %d", meshIdx, primIdx, accIdx, acc.BufferView)
			}
			bv := doc.BufferViews[acc.BufferView]
			if bv.ByteOffset < 0 || bv.ByteLength < 0 || acc.ByteOffset < 0 || acc.ByteOffset > bv.ByteLength {
				return fmt.Errorf("gltf: mesh %d primitive %d accessor %d has invalid byte bounds", meshIdx, primIdx, accIdx)
			}
			if bv.Buffer < 0 || bv.Buffer >= len(doc.Buffers) {
				return fmt.Errorf("gltf: mesh %d primitive %d accessor %d references out-of-range buffer %d", meshIdx, primIdx, accIdx, bv.Buffer)
			}
			if uint64(bv.ByteOffset)+uint64(bv.ByteLength) > uint64(len(doc.Buffers[bv.Buffer].Data)) {
				return fmt.Errorf("gltf: mesh %d primitive %d accessor %d bufferView exceeds buffer size", meshIdx, primIdx, accIdx)
			}
		}
	}

	vcount := len(prim.Positions)
	for i, p := range prim.Positions {
		if !finite32(p.X) || !finite32(p.Y) || !finite32(p.Z) {
			return fmt.Errorf("gltf: mesh %d primitive %d position %d is not finite", meshIdx, primIdx, i)
		}
	}
	if len(prim.Normals) > 0 {
		if len(prim.Normals) != vcount {
			return fmt.Errorf("gltf: mesh %d primitive %d has %d normals for %d positions", meshIdx, primIdx, len(prim.Normals), vcount)
		}
		for i, n := range prim.Normals {
			if !finite32(n.X) || !finite32(n.Y) || !finite32(n.Z) {
				return fmt.Errorf("gltf: mesh %d primitive %d normal %d is not finite", meshIdx, primIdx, i)
			}
		}
	}
	if len(prim.TexCoords0) > 0 {
		if len(prim.TexCoords0) != vcount {
			return fmt.Errorf("gltf: mesh %d primitive %d has %d texcoords for %d positions", meshIdx, primIdx, len(prim.TexCoords0), vcount)
		}
		for i, uv := range prim.TexCoords0 {
			if !finite32(uv.X) || !finite32(uv.Y) {
				return fmt.Errorf("gltf: mesh %d primitive %d texcoord %d is not finite", meshIdx, primIdx, i)
			}
		}
	}
	if len(prim.Colors0) > 0 {
		if len(prim.Colors0) != vcount {
			return fmt.Errorf("gltf: mesh %d primitive %d has %d colors for %d positions", meshIdx, primIdx, len(prim.Colors0), vcount)
		}
		for i, c := range prim.Colors0 {
			if !finite32(c.X) || !finite32(c.Y) || !finite32(c.Z) || !finite32(c.W) {
				return fmt.Errorf("gltf: mesh %d primitive %d color %d is not finite", meshIdx, primIdx, i)
			}
		}
	}
	for name, ca := range prim.Custom {
		if (ca.Components < 1 || ca.Components > 4) && ca.Components != 16 {
			return fmt.Errorf("gltf: mesh %d primitive %d custom attribute %q has invalid component count %d", meshIdx, primIdx, name, ca.Components)
		}
		if len(ca.Data) != vcount*ca.Components {
			return fmt.Errorf("gltf: mesh %d primitive %d custom attribute %q has %d values for %d vertices", meshIdx, primIdx, name, len(ca.Data), vcount)
		}
		for i, v := range ca.Data {
			if !finite32(v) {
				return fmt.Errorf("gltf: mesh %d primitive %d custom attribute %q element %d is not finite", meshIdx, primIdx, name, i)
			}
		}
	}
	for i, idx := range prim.Indices {
		if uint64(idx) >= uint64(vcount) {
			return fmt.Errorf("gltf: mesh %d primitive %d index %d (%d) out of range [0, %d)", meshIdx, primIdx, i, idx, vcount)
		}
	}
	return nil
}

func isTriangleMode(mode PrimitiveMode) bool {
	return mode == ModeTriangles || mode == ModeTriangleStrip || mode == ModeTriangleFan
}

func isLineMode(mode PrimitiveMode) bool {
	return mode == ModeLines || mode == ModeLineLoop || mode == ModeLineStrip
}

func primitiveVertexIndex(prim Primitive, i int) uint32 {
	if len(prim.Indices) > 0 {
		return prim.Indices[i]
	}
	return uint32(i)
}

func primitiveIndexCount(prim Primitive) int {
	if len(prim.Indices) > 0 {
		return len(prim.Indices)
	}
	return len(prim.Positions)
}

// primitiveTriangles expands a triangle-topology primitive into triangle vertex index triples.
func primitiveTriangles(prim Primitive, flipWinding bool) [][3]uint32 {
	n := primitiveIndexCount(prim)
	var tris [][3]uint32
	switch prim.Mode {
	case ModeTriangles:
		tris = make([][3]uint32, 0, n/3)
		for i := 0; i+2 < n; i += 3 {
			a, b, c := primitiveVertexIndex(prim, i), primitiveVertexIndex(prim, i+1), primitiveVertexIndex(prim, i+2)
			if flipWinding {
				b, c = c, b
			}
			tris = append(tris, [3]uint32{a, b, c})
		}
	case ModeTriangleStrip:
		if n >= 3 {
			tris = make([][3]uint32, 0, n-2)
			for i := 0; i+2 < n; i++ {
				a, b, c := primitiveVertexIndex(prim, i), primitiveVertexIndex(prim, i+1), primitiveVertexIndex(prim, i+2)
				if i%2 == 1 {
					b, c = c, b
				}
				if flipWinding {
					b, c = c, b
				}
				tris = append(tris, [3]uint32{a, b, c})
			}
		}
	case ModeTriangleFan:
		if n >= 3 {
			tris = make([][3]uint32, 0, n-2)
			v0 := primitiveVertexIndex(prim, 0)
			for i := 1; i+1 < n; i++ {
				b, c := primitiveVertexIndex(prim, i), primitiveVertexIndex(prim, i+1)
				if flipWinding {
					b, c = c, b
				}
				tris = append(tris, [3]uint32{v0, b, c})
			}
		}
	}
	return tris
}

// primitiveEdges expands a line-topology primitive into edge vertex index pairs.
func primitiveEdges(prim Primitive) [][2]uint32 {
	n := primitiveIndexCount(prim)
	var edges [][2]uint32
	switch prim.Mode {
	case ModeLines:
		edges = make([][2]uint32, 0, n/2)
		for i := 0; i+1 < n; i += 2 {
			edges = append(edges, [2]uint32{primitiveVertexIndex(prim, i), primitiveVertexIndex(prim, i+1)})
		}
	case ModeLineStrip:
		if n >= 2 {
			edges = make([][2]uint32, 0, n-1)
			for i := 0; i+1 < n; i++ {
				edges = append(edges, [2]uint32{primitiveVertexIndex(prim, i), primitiveVertexIndex(prim, i+1)})
			}
		}
	case ModeLineLoop:
		if n >= 2 {
			edges = make([][2]uint32, 0, n)
			for i := 0; i+1 < n; i++ {
				edges = append(edges, [2]uint32{primitiveVertexIndex(prim, i), primitiveVertexIndex(prim, i+1)})
			}
			edges = append(edges, [2]uint32{primitiveVertexIndex(prim, n-1), primitiveVertexIndex(prim, 0)})
		}
	}
	return edges
}

func transformExportPoint(m math3d.Mat4, p math3d.Vec3) (math3d.Vec3, error) {
	tp := m.TransformPoint(p)
	if !finite32(tp.X) || !finite32(tp.Y) || !finite32(tp.Z) {
		return math3d.Vec3{}, errors.New("gltf: transformed vertex position is not finite")
	}
	return tp, nil
}

func transformExportNormal(normMat math3d.Mat3, n math3d.Vec3) (math3d.Vec3, error) {
	tn := normMat.MulVec3(n)
	if !finite32(tn.X) || !finite32(tn.Y) || !finite32(tn.Z) {
		return math3d.Vec3{}, errors.New("gltf: transformed vertex normal is not finite")
	}
	if tn.LenSq() > 0 {
		tn = tn.Norm()
	}
	if !finite32(tn.X) || !finite32(tn.Y) || !finite32(tn.Z) {
		return math3d.Vec3{}, errors.New("gltf: normalized vertex normal is not finite")
	}
	return tn, nil
}

func formatFloat32(v float32) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(float64(v), 'g', -1, 32)
}

func sanitizeExportName(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		return fallback
	}
	return out
}
