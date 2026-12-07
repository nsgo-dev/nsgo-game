package scenemodel

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

type pendingEnvelopeSkin struct {
	obj      *sceneformat.ObjectDoc
	drawable *Drawable
	layer    string
	docPath  []string
}

// finalizeEnvelopeSkins computes inverse bind matrices, rest world-space geometry, and automatic envelope weights for every object declaring ObjectDoc.Skin once all scene nodes are attached under the caller's parent node.
func (b *builder) finalizeEnvelopeSkins() error {
	if len(b.pendingEnvelopeSkins) == 0 {
		return nil
	}
	for _, ps := range b.pendingEnvelopeSkins {
		skin, err := b.buildEnvelopeSkin(ps)
		if err != nil {
			if ps.docPath != nil {
				err = locateBuildError(err, ps.docPath)
			}
			if ps.layer != "" {
				return fmt.Errorf("scenemodel: layer %q object %q: %w", ps.layer, ps.obj.ID, err)
			}
			return fmt.Errorf("scenemodel: object %q: %w", ps.obj.ID, err)
		}
		ps.drawable.Skin = skin
		b.built.Skins = append(b.built.Skins, skin)
	}
	b.pendingEnvelopeSkins = nil
	return nil
}

func (b *builder) buildEnvelopeSkin(ps pendingEnvelopeSkin) (*Skin, error) {
	spec := ps.obj.Skin
	nJoints := len(spec.Joints)
	joints := make([]*scene3d.Node, nJoints)
	restWorld := make([]math3d.Mat4, nJoints)
	invBind := make([]math3d.Mat4, nJoints)
	jointPos := make([][3]float64, nJoints)

	for i, jid := range spec.Joints {
		jn := b.built.Objects[jid]
		if jn == nil {
			return nil, &objectFieldError{field: "skin", path: []string{"joints", strconv.Itoa(i)}, err: fmt.Errorf("skin joint %q not found", jid)}
		}
		w := jn.WorldMatrix()
		inv, ok := w.Inverse()
		if !ok {
			return nil, &objectFieldError{field: "skin", path: []string{"joints", strconv.Itoa(i)}, err: fmt.Errorf("skin joint %q has a singular rest transform", jid)}
		}
		joints[i] = jn
		restWorld[i] = w
		invBind[i] = inv
		p := w.TransformPoint(math3d.Vec3{})
		jointPos[i] = [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
	}

	// Build one bone segment per joint: from the joint's rest world position to the next listed joint that is its descendant in the scene tree, or a point bone when none is.
	segA := make([][3]float64, nJoints)
	segB := make([][3]float64, nJoints)
	for i := range nJoints {
		segA[i] = jointPos[i]
		segB[i] = jointPos[i]
		for j := i + 1; j < nJoints; j++ {
			if isNodeDescendant(joints[j], joints[i]) {
				segB[i] = jointPos[j]
				break
			}
		}
	}

	objWorld := ps.drawable.Node.WorldMatrix()
	normalMat, hasNormalMat := math3d.NormalMatrix(objWorld)
	flipWinding := objWorld.Mat3().Det() < 0

	// Bake each part into world space at rest pose and compute the union bounds for auto radius.
	partCount := len(ps.drawable.Parts)
	worldPosParts := make([][]math3d.Vec3, partCount)
	worldNrmParts := make([][]math3d.Vec3, partCount)
	indicesParts := make([][]uint32, partCount)
	bindBounds := make([]math3d.AABB, partCount)
	totalBounds := math3d.AABBEmpty()

	for pi := range partCount {
		src := &ps.drawable.Parts[pi].Mesh
		n := len(src.Positions)
		pos := make([]math3d.Vec3, n)
		bounds := math3d.AABBEmpty()
		for v := range n {
			wp := objWorld.TransformPoint(src.Positions[v])
			pos[v] = wp
			bounds = bounds.ExpandPoint(wp)
		}
		var nrm []math3d.Vec3
		if len(src.Normals) == n {
			nrm = make([]math3d.Vec3, n)
			for v := range n {
				var wn math3d.Vec3
				if hasNormalMat {
					wn = normalMat.MulVec3(src.Normals[v])
				} else {
					wn = objWorld.TransformDir(src.Normals[v])
				}
				if wn.LenSq() > 1e-12 {
					wn = wn.Norm()
				}
				nrm[v] = wn
			}
		}
		idx := slices.Clone(src.Indices)
		if flipWinding {
			if len(idx) > 0 {
				for k := 0; k+2 < len(idx); k += 3 {
					idx[k+1], idx[k+2] = idx[k+2], idx[k+1]
				}
			} else {
				for k := 0; k+2 < n; k += 3 {
					pos[k+1], pos[k+2] = pos[k+2], pos[k+1]
					if len(nrm) == n {
						nrm[k+1], nrm[k+2] = nrm[k+2], nrm[k+1]
					}
				}
			}
		}
		worldPosParts[pi] = pos
		worldNrmParts[pi] = nrm
		indicesParts[pi] = idx
		bindBounds[pi] = bounds
		totalBounds = totalBounds.Union(bounds)
	}

	radius := spec.Radius
	if radius <= 0 || math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) {
		radius = autoEnvelopeRadius(totalBounds)
	}

	for pi := range partCount {
		part := &ps.drawable.Parts[pi]
		src := &part.Mesh
		uvs := slices.Clone(src.UVs)
		uv2s := slices.Clone(src.UV2s)
		vcols := slices.Clone(part.VertexColors)
		if flipWinding && len(src.Indices) == 0 {
			if len(uvs) == len(worldPosParts[pi]) {
				for k := 0; k+2 < len(uvs); k += 3 {
					uvs[k+1], uvs[k+2] = uvs[k+2], uvs[k+1]
				}
			}
			if len(uv2s) == len(worldPosParts[pi]) {
				for k := 0; k+2 < len(uv2s); k += 3 {
					uv2s[k+1], uv2s[k+2] = uv2s[k+2], uv2s[k+1]
				}
			}
			if len(vcols) == len(worldPosParts[pi]) {
				for k := 0; k+2 < len(vcols); k += 3 {
					vcols[k+1], vcols[k+2] = vcols[k+2], vcols[k+1]
				}
			}
		}
		vJoints, vWeights := EnvelopeWeights(worldPosParts[pi], segA, segB, float64(radius))
		sm := render3d.SkinnedMesh{
			Positions:  worldPosParts[pi],
			Normals:    worldNrmParts[pi],
			UVs:        uvs,
			Joints:     vJoints,
			Weights:    vWeights,
			Indices:    indicesParts[pi],
			JointCount: nJoints,
		}
		if len(sm.Positions) > 0 {
			if err := sm.Validate(); err != nil {
				return nil, fmt.Errorf("skin mesh part %d: %w", pi, err)
			}
		}
		// Replace the drawable part's mesh with its world-space rest mesh, attach PartSkin, clear LODs (skinned parts never have LODs), and assign a unique unshared MeshID.
		bakedMesh := render3d.Mesh{
			Positions: worldPosParts[pi],
			Normals:   worldNrmParts[pi],
			UVs:       uvs,
			UV2s:      uv2s,
			Indices:   indicesParts[pi],
		}
		if len(bakedMesh.Positions) > 0 {
			var err error
			if bakedMesh, _, err = withNormalMapTangents(bakedMesh, &part.Material, nil); err != nil {
				return nil, fmt.Errorf("skin mesh part %d tangents: %w", pi, err)
			}
		}
		part.Mesh = bakedMesh
		part.VertexColors = vcols
		part.Skin = &PartSkin{
			Joints:  vJoints,
			Weights: vWeights,
		}
		part.LODs = nil
		part.lodLevels = nil
		part.MeshID = b.allocUniqueMeshID()
		part.meshKey = meshKey{}
	}

	return &Skin{
		Name:        ps.obj.ID,
		Object:      ps.obj.ID,
		Node:        ps.drawable.Node,
		Drawable:    ps.drawable,
		Doc:         spec.Clone(),
		Joints:      joints,
		InverseBind: invBind,
		Radius:      radius,
		WorldSpace:  true,
		restWorld:   restWorld,
		bindBounds:  bindBounds,
	}, nil
}

// isNodeDescendant reports whether child is a strict descendant of ancestor in the scene3d node hierarchy.
func isNodeDescendant(child, ancestor *scene3d.Node) bool {
	if child == nil || ancestor == nil || child == ancestor {
		return false
	}
	for p := child.Parent(); p != nil; p = p.Parent() {
		if p == ancestor {
			return true
		}
	}
	return false
}

// autoEnvelopeRadius chooses a deterministic envelope falloff radius in meters from the mesh's rest world bounds. It scales with 15% of the bounding-box diagonal for slender limbs and at least 60% of the median axis extent so stout shapes still lie within the smooth envelope.
func autoEnvelopeRadius(bounds math3d.AABB) float32 {
	if bounds.Empty() {
		return 1e-4
	}
	sz := bounds.Size()
	diag := sz.Len()
	mid := median3(sz.X, sz.Y, sz.Z)
	r := max(0.15*diag, 0.6*mid)
	if math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) || r < 1e-4 {
		return 1e-4
	}
	return r
}

func median3(a, b, c float32) float32 {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b = c
	}
	if a > b {
		return a
	}
	return b
}

// EnvelopeWeights computes up to 4 normalized deterministic envelope skinning weights per vertex from the bone segments [segA[j], segB[j]] and falloff radius, matching the automatic weighting used by scene envelope skins.
//
// For each vertex, distances to every bone segment are evaluated (zero-length segments act as point bones). When radius is finite and positive, bones strictly closer than radius contribute smooth cubic Hermite weights (1-t)^2*(1+2t) where t = d / radius. When radius is non-positive or non-finite, or when no bone produces a usable in-radius weight (farther than radius or underflowing near the boundary), weights fall back to inverse-square distance 1/(d^2+1e-12), scaled in float64 before narrowing to float32 so no vertex is left unweighted. If no finite positive weight is produced, the vertex is rigidly weighted to its nearest joint (or joint 0). Up to 4 largest weights are kept in descending order (ties break on ascending joint index) and normalized with [render3d.NormalizeSkinWeights].
//
// If segA and segB have different lengths, only the first min(len(segA), len(segB)) segments are used (capped at 65536 joints to fit uint16 indices). When positions or the bone list is empty, zero-valued slices of length len(positions) are returned.
func EnvelopeWeights(positions []math3d.Vec3, segA, segB [][3]float64, radius float64) ([][4]uint16, []math3d.Vec4) {
	nVerts := len(positions)
	nJoints := min(len(segA), len(segB), math.MaxUint16+1)
	vJoints := make([][4]uint16, nVerts)
	vWeights := make([]math3d.Vec4, nVerts)
	if nVerts == 0 || nJoints == 0 {
		return vJoints, vWeights
	}
	dists := make([]float64, nJoints)
	validRadius := !math.IsNaN(radius) && !math.IsInf(radius, 0) && radius > 0

	for vi, vp := range positions {
		p := [3]float64{float64(vp.X), float64(vp.Y), float64(vp.Z)}
		var topIdx [4]uint16
		var topW [4]float64

		for j := range nJoints {
			d := pointToSegmentDist(p, segA[j], segB[j])
			dists[j] = d
			if validRadius && d < radius {
				t := d / radius
				w := (1 - t) * (1 - t) * (1 + 2*t)
				if w > 0 {
					insertTop4(&topIdx, &topW, uint16(j), w)
				}
			}
		}

		if topW[0] <= 1e-30 {
			topIdx = [4]uint16{}
			topW = [4]float64{}
			for j := range nJoints {
				d := dists[j]
				if math.IsNaN(d) || math.IsInf(d, 0) {
					continue
				}
				w := 1.0 / (d*d + 1e-12)
				if w > 0 && !math.IsNaN(w) && !math.IsInf(w, 0) {
					insertTop4(&topIdx, &topW, uint16(j), w)
				}
			}
		}

		if topW[0] <= 0 || math.IsNaN(topW[0]) || math.IsInf(topW[0], 0) {
			bestJ := uint16(0)
			bestD := math.Inf(1)
			for j := range nJoints {
				d := dists[j]
				if d < bestD {
					bestD = d
					bestJ = uint16(j)
				}
			}
			vJoints[vi] = [4]uint16{bestJ, 0, 0, 0}
			vWeights[vi] = math3d.Vec4{X: 1}
			continue
		}

		// Scale in float64 before narrowing to float32 so small positive fallback weights never underflow to zero before NormalizeSkinWeights.
		scale := 1.0 / topW[0]
		vJoints[vi] = topIdx
		vWeights[vi] = render3d.NormalizeSkinWeights(math3d.Vec4{
			X: float32(topW[0] * scale),
			Y: float32(topW[1] * scale),
			Z: float32(topW[2] * scale),
			W: float32(topW[3] * scale),
		})
	}
	return vJoints, vWeights
}

// insertTop4 maintains the 4 largest positive weights in descending order; because joints are scanned in ascending index order, strict > preserves earlier joint indices on ties.
func insertTop4(idx *[4]uint16, w *[4]float64, joint uint16, weight float64) {
	if weight <= w[3] {
		return
	}
	pos := 3
	for pos > 0 && weight > w[pos-1] {
		idx[pos] = idx[pos-1]
		w[pos] = w[pos-1]
		pos--
	}
	idx[pos] = joint
	w[pos] = weight
}

func pointToSegmentDist(p, a, b [3]float64) float64 {
	ab0, ab1, ab2 := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	ap0, ap1, ap2 := p[0]-a[0], p[1]-a[1], p[2]-a[2]
	abLenSq := ab0*ab0 + ab1*ab1 + ab2*ab2
	if abLenSq <= 1e-24 {
		return math.Sqrt(ap0*ap0 + ap1*ap1 + ap2*ap2)
	}
	t := (ap0*ab0 + ap1*ab1 + ap2*ab2) / abLenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	dx := ap0 - t*ab0
	dy := ap1 - t*ab1
	dz := ap2 - t*ab2
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}
