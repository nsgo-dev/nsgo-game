package skeletal

import (
	"fmt"
	"math"
)

// MeshAttachment is a CPU-deformed weighted triangle mesh in attachment space.
type MeshAttachment struct {
	Frame     string
	UVs       []float32
	Vertices  []float32
	Triangles []uint16
	Weights   [][]MeshWeight
}

// MeshWeight is how strongly one bone moves a mesh vertex.
type MeshWeight struct {
	Bone   string
	Weight float32
}

// Validate reports an error unless the mesh has one UV per vertex, finite vertex and UV values, whole triangles indexing existing vertices, and for each vertex one to four finite, non-negative weights on bones in bones that sum to 1.
func (m MeshAttachment) Validate(bones map[string]bool) error {
	if err := m.validateGeometry(); err != nil {
		return err
	}
	for _, ws := range m.Weights {
		if len(ws) == 0 || len(ws) > 4 {
			return fmt.Errorf("skeletal: mesh vertices need one to four weights")
		}
		var sum float32
		for _, w := range ws {
			if !bones[w.Bone] || !finite(w.Weight) || w.Weight < 0 {
				return fmt.Errorf("skeletal: invalid mesh weight %q", w.Bone)
			}
			sum += w.Weight
		}
		if sum < .999 || sum > 1.001 {
			return fmt.Errorf("skeletal: mesh weights must sum to 1")
		}
	}
	return nil
}

func (m MeshAttachment) validateGeometry() error {
	if len(m.Vertices)%2 != 0 || len(m.UVs) != len(m.Vertices) {
		return fmt.Errorf("skeletal: mesh vertices and uvs must have equal x/y pairs")
	}
	for i := range m.Vertices {
		if !finite(m.Vertices[i]) || !finite(m.UVs[i]) {
			return fmt.Errorf("skeletal: mesh vertex or uv value %d is not finite", i)
		}
	}
	if len(m.Triangles)%3 != 0 {
		return fmt.Errorf("skeletal: mesh triangles must be groups of three")
	}
	for _, i := range m.Triangles {
		if int(i) >= len(m.Vertices)/2 {
			return fmt.Errorf("skeletal: mesh triangle index %d out of range", i)
		}
	}
	if len(m.Weights) != len(m.Vertices)/2 {
		return fmt.Errorf("skeletal: mesh weights must match vertices")
	}
	return nil
}

// ValidateDeformOffsets checks optional per-vertex offsets before deformation.
// Offsets must contain one finite x/y pair per vertex or be empty. A partial or
// oversized offset slice is rejected rather than silently producing a partial
// deformation.
func (m MeshAttachment) ValidateDeformOffsets(offsets []float32) error {
	if len(offsets) != 0 && len(offsets) != len(m.Vertices) {
		return fmt.Errorf("skeletal: mesh deform offsets must contain one x/y pair per vertex")
	}
	for i, v := range offsets {
		if !finite(v) {
			return fmt.Errorf("skeletal: mesh deform offset %d is not finite", i)
		}
	}
	return nil
}

const stackBoneAffines = 32

type namedAffine struct {
	name string
	mat  affine2D
}

func deformMeshValidated(dst []float32, allocOut bool, m MeshAttachment, bones map[string]BoneTransform, offsets []float32) ([]float32, error) {
	if err := m.ValidateDeformOffsets(offsets); err != nil {
		return nil, err
	}
	if err := m.validateGeometry(); err != nil {
		return nil, err
	}

	var stackBuf [stackBoneAffines]namedAffine
	var stackN int
	var affineMap map[string]affine2D
	useMap := len(bones) > stackBoneAffines
	if useMap {
		affineMap = make(map[string]affine2D, len(bones))
	}
	for name, b := range bones {
		if !finite(b.X) || !finite(b.Y) || !finite(b.Rotation) || !finite(b.ScaleX) || !finite(b.ScaleY) {
			return nil, fmt.Errorf("skeletal: non-finite bone transform %q", name)
		}
		mat := affineFromBone(b)
		if useMap {
			affineMap[name] = mat
		} else {
			stackBuf[stackN] = namedAffine{name: name, mat: mat}
			stackN++
		}
	}

	var out []float32
	if allocOut {
		out = make([]float32, len(m.Vertices))
	} else {
		out = dst[:len(m.Vertices)]
	}

	nVerts := len(m.Vertices) / 2
	hasOff := len(offsets) != 0
	var cName0, cName1 string
	var cMat0, cMat1 affine2D
	var hasC0, hasC1 bool

	for i := range nVerts {
		ws := m.Weights[i]
		if len(ws) == 0 || len(ws) > 4 {
			return nil, fmt.Errorf("skeletal: mesh vertices need one to four weights")
		}
		x, y := m.Vertices[2*i], m.Vertices[2*i+1]
		if hasOff {
			x += offsets[2*i]
			y += offsets[2*i+1]
		}
		var sum, ox, oy float32
		for _, w := range ws {
			var mat affine2D
			if hasC0 && w.Bone == cName0 {
				mat = cMat0
			} else if hasC1 && w.Bone == cName1 {
				mat = cMat1
			} else {
				var ok bool
				if useMap {
					mat, ok = affineMap[w.Bone]
				} else {
					for k := range stackN {
						if stackBuf[k].name == w.Bone {
							mat = stackBuf[k].mat
							ok = true
							break
						}
					}
				}
				if !ok {
					return nil, fmt.Errorf("skeletal: missing mesh bone %q for vertex %d", w.Bone, i)
				}
				cName1, cMat1, hasC1 = cName0, cMat0, hasC0
				cName0, cMat0, hasC0 = w.Bone, mat, true
			}
			if !finite(w.Weight) || w.Weight < 0 {
				return nil, fmt.Errorf("skeletal: invalid mesh weight %q", w.Bone)
			}
			sum += w.Weight
			ox += w.Weight * (mat.tx + x*mat.a + y*mat.c)
			oy += w.Weight * (mat.ty + x*mat.b + y*mat.d)
		}
		if sum < .999 || sum > 1.001 {
			return nil, fmt.Errorf("skeletal: mesh weights must sum to 1")
		}
		out[2*i] = ox
		out[2*i+1] = oy
	}
	return out, nil
}

// DeformMeshChecked applies linear blend skinning from local vertex positions
// and bone transforms. It validates the attachment, every referenced bone and
// optional deform offsets before returning the output.
func DeformMeshChecked(m MeshAttachment, bones map[string]BoneTransform, offsets []float32) ([]float32, error) {
	return deformMeshValidated(nil, true, m, bones, offsets)
}

// DeformMesh applies linear blend skinning from local vertex positions and
// bone transforms. Invalid input returns nil. Call DeformMeshChecked when the
// caller needs the validation error.
func DeformMesh(m MeshAttachment, bones map[string]BoneTransform, offsets []float32) []float32 {
	out, err := DeformMeshChecked(m, bones, offsets)
	if err != nil {
		return nil
	}
	return out
}

// DeformMeshInto writes skinned positions into dst and returns the written
// prefix. dst must have room for len(m.Vertices) values. It avoids per-frame
// allocation for callers that retain a mesh scratch buffer.
func DeformMeshInto(dst []float32, m MeshAttachment, bones map[string]BoneTransform, offsets []float32) ([]float32, error) {
	if len(dst) < len(m.Vertices) {
		return nil, fmt.Errorf("skeletal: destination is too small for mesh vertices")
	}
	return deformMeshValidated(dst, false, m, bones, offsets)
}

// affine2D is a 2D affine transform mapping (x, y) to (a*x + c*y + tx, b*x + d*y + ty).
type affine2D struct {
	a, b, c, d, tx, ty float32
}

func affineFromBone(bt BoneTransform) affine2D {
	if bt.Rotation == 0 {
		return affine2D{
			a:  bt.ScaleX,
			d:  bt.ScaleY,
			tx: bt.X,
			ty: bt.Y,
		}
	}
	sn, cs := math.Sincos(float64(bt.Rotation))
	sin, cos := float32(sn), float32(cs)
	return affine2D{
		a:  cos * bt.ScaleX,
		b:  sin * bt.ScaleX,
		c:  -sin * bt.ScaleY,
		d:  cos * bt.ScaleY,
		tx: bt.X,
		ty: bt.Y,
	}
}

func invertBoneAffine(bt BoneTransform) affine2D {
	sn, cs := math.Sincos(float64(bt.Rotation))
	sin, cos := float32(sn), float32(cs)
	var invSX, invSY float32
	if bt.ScaleX != 0 {
		invSX = 1 / bt.ScaleX
	}
	if bt.ScaleY != 0 {
		invSY = 1 / bt.ScaleY
	}
	ia := cos * invSX
	ic := sin * invSX
	ib := -sin * invSY
	id := cos * invSY
	return affine2D{
		a:  ia,
		b:  ib,
		c:  ic,
		d:  id,
		tx: -(ia*bt.X + ic*bt.Y),
		ty: -(ib*bt.X + id*bt.Y),
	}
}

func mulAffine(p, q affine2D) affine2D {
	return affine2D{
		a:  p.a*q.a + p.c*q.b,
		b:  p.b*q.a + p.d*q.b,
		c:  p.a*q.c + p.c*q.d,
		d:  p.b*q.c + p.d*q.d,
		tx: p.a*q.tx + p.c*q.ty + p.tx,
		ty: p.b*q.tx + p.d*q.ty + p.ty,
	}
}

type compiledWeight struct {
	boneIdx int
	weight  float32
}

type compiledMesh struct {
	mesh          *MeshAttachment
	bindSlot      affine2D
	weights       []compiledWeight
	weightOffsets []int
}

type compiledSlotAttach struct {
	present bool
	att     Attachment
	mesh    *compiledMesh
}

func deformCompiledMesh(dst []float32, cm *compiledMesh, skin []affine2D, offsets []float32) []float32 {
	verts := cm.mesh.Vertices
	n := len(verts) / 2
	out := dst[:len(verts)]
	if n == 0 {
		return out
	}
	bs := cm.bindSlot
	hasOff := len(offsets) >= len(verts)
	weights := cm.weights
	wOffs := cm.weightOffsets
	_ = verts[2*n-1]
	_ = out[2*n-1]
	_ = wOffs[n]
	if hasOff {
		_ = offsets[2*n-1]
	}
	for i := range n {
		lx, ly := verts[2*i], verts[2*i+1]
		if hasOff {
			lx += offsets[2*i]
			ly += offsets[2*i+1]
		}
		bx := bs.a*lx + bs.c*ly + bs.tx
		by := bs.b*lx + bs.d*ly + bs.ty
		start, end := wOffs[i], wOffs[i+1]
		if end-start == 1 {
			cw := weights[start]
			m := skin[cw.boneIdx]
			out[2*i] = cw.weight * (m.a*bx + m.c*by + m.tx)
			out[2*i+1] = cw.weight * (m.b*bx + m.d*by + m.ty)
			continue
		}
		var wx, wy float32
		for _, cw := range weights[start:end] {
			m := skin[cw.boneIdx]
			wx += cw.weight * (m.a*bx + m.c*by + m.tx)
			wy += cw.weight * (m.b*bx + m.d*by + m.ty)
		}
		out[2*i] = wx
		out[2*i+1] = wy
	}
	return out
}

func pointInTriangle(px, py, ax, ay, bx, by, cx, cy float32) bool {
	area := float64(bx-ax)*float64(cy-ay) - float64(cx-ax)*float64(by-ay)
	if area == 0 {
		return false
	}
	d1 := float64(px-bx)*float64(ay-by) - float64(ax-bx)*float64(py-by)
	d2 := float64(px-cx)*float64(by-cy) - float64(bx-cx)*float64(py-cy)
	d3 := float64(px-ax)*float64(cy-ay) - float64(cx-ax)*float64(py-ay)
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}

func finite(v float32) bool { return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) }
