package lightbake

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// lightTreeThreshold is the maximum number of local lights evaluated exhaustively
// in RenderCamera's directLight. Scenes at or below this count skip the tree so
// small-light renders stay byte-identical and avoid traversal overhead.
const lightTreeThreshold = 8

// lightTreeBins is the number of spatial buckets per axis evaluated during SAOH construction.
const lightTreeBins = 12

// lightCone bounds the emission directions of a light or subtree, following
// Conty Estevez and Kulla (2018), "Importance Sampling of Many Lights with Adaptive Tree Splitting".
// axis is the unit mean emission direction, thetaO is the half-angle bounding all
// member axes around axis, and thetaE is the maximum emission half-angle around each axis.
type lightCone struct {
	axis   math3d.Vec3
	thetaO float32
	thetaE float32
}

// coneUnion returns the tightest orientation cone enclosing both a and b.
func coneUnion(a, b lightCone) lightCone {
	if b.thetaO > a.thetaO {
		a, b = b, a
	}
	cosD := float64(math3d.Clamp(a.axis.Dot(b.axis), -1, 1))
	thetaD := math.Acos(cosD)
	thetaE := max(a.thetaE, b.thetaE)
	if min(thetaD+float64(b.thetaO), math.Pi) <= float64(a.thetaO) {
		return lightCone{axis: a.axis, thetaO: a.thetaO, thetaE: thetaE}
	}
	thetaO := (float64(a.thetaO) + thetaD + float64(b.thetaO)) * 0.5
	if thetaO >= math.Pi {
		return lightCone{axis: a.axis, thetaO: float32(math.Pi), thetaE: thetaE}
	}
	thetaR := thetaO - float64(a.thetaO)
	// Rotate a.axis toward b.axis by thetaR in the plane they span.
	perp := b.axis.Sub(a.axis.Scale(float32(cosD)))
	if perp.LenSq() <= 1e-12 {
		// Opposite or nearly collinear axes: pick any unit orthogonal vector.
		ref := math3d.Vec3{Y: 1}
		if math.Abs(float64(a.axis.Y)) > 0.9 {
			ref = math3d.Vec3{X: 1}
		}
		perp = ref.Cross(a.axis)
	}
	perp = perp.Norm()
	axis := a.axis.Scale(float32(math.Cos(thetaR))).Add(perp.Scale(float32(math.Sin(thetaR)))).Norm()
	return lightCone{axis: axis, thetaO: float32(thetaO), thetaE: thetaE}
}

// coneMeasure returns the orientation measure M_omega of c (Conty Estevez & Kulla 2018, Eq. 2).
func coneMeasure(c lightCone) float32 {
	thetaO := float64(c.thetaO)
	thetaW := min(thetaO+float64(c.thetaE), math.Pi)
	sinO := math.Sin(thetaO)
	cosO := math.Cos(thetaO)
	m := 2*math.Pi*(1-cosO) + 0.5*math.Pi*(2*thetaW*sinO-math.Cos(thetaO-2*thetaW)-2*thetaO*sinO+cosO)
	if m < 0 {
		return 0
	}
	return float32(m)
}

type lightTreeNode struct {
	bounds    math3d.AABB
	cone      lightCone
	energy    float32
	lightMask uint32 // bitwise OR of effective LightMask across this subtree
	parent    int32  // -1 for root
	left      int32  // left child node index for interior; index into rt.lights for leaf
	right     int32  // right child node index for interior; -1 for leaf
}

// lightTree is a binary SAOH BVH over local lights (point, spot, and area lights)
// for importance sampling many lights in RenderCamera. Distant (directional) lights
// stay outside the tree in distant and are evaluated separately.
type lightTree struct {
	nodes           []lightTreeNode
	lights          []StaticLight
	lightToLeaf     []int32 // rt.lights index -> leaf node index, or -1
	distant         []int   // rt.lights indices of LightDirectional lights
	hasMasks        bool
	hasExtentLights bool
}

// lightTreeContext holds the shading-point parameters that determine each node's
// importance and selection probability. Both directLight and BSDF-hit MIS pass
// identical contexts so sampled pmf and pdf(lightIdx, ctx) match exactly.
type lightTreeContext struct {
	pos       math3d.Vec3
	n         math3d.Vec3
	hasNormal bool
	layer     uint32
}

func makeLightTreeContext(pos, n, fn math3d.Vec3, s *surface, ms *microsurface) lightTreeContext {
	// Wrapped/thin subsurface lobes accept light from both sides of the surface.
	if ms == nil && s.pSub > 0 && !s.randomWalkSub {
		return lightTreeContext{pos: pos, hasNormal: false, layer: s.layer}
	}
	normal := n
	if ms != nil {
		// Microsurface shading can catch light below n via the perturbed diffuse normal,
		// but directLight still requires it to come from outside the triangle.
		if !ms.edge.curved {
			normal = fn
		}
	}
	return lightTreeContext{pos: pos, n: normal, hasNormal: true, layer: s.layer}
}

type lightTreeItem struct {
	lightIdx  int32
	bounds    math3d.AABB
	centroid  math3d.Vec3
	cone      lightCone
	energy    float32
	lightMask uint32
}

// buildLightTree builds a light tree over lights when the number of active local
// lights exceeds lightTreeThreshold; otherwise it returns nil.
func buildLightTree(lights []StaticLight, links *lightLinks) *lightTree {
	return buildLightTreeWithThreshold(lights, links, lightTreeThreshold)
}

func buildLightTreeWithThreshold(lights []StaticLight, links *lightLinks, threshold int) *lightTree {
	var distant []int
	var items []lightTreeItem
	hasExtent := false
	for i := range lights {
		l := &lights[i]
		if l.Kind == LightDirectional {
			distant = append(distant, i)
			continue
		}
		item, ok := makeLightTreeItem(i, l, links)
		if !ok {
			continue
		}
		if l.hasExtent() {
			hasExtent = true
		}
		items = append(items, item)
	}
	if len(items) <= threshold {
		return nil
	}
	t := &lightTree{
		nodes:           make([]lightTreeNode, 0, 2*len(items)-1),
		lights:          lights,
		lightToLeaf:     make([]int32, len(lights)),
		distant:         distant,
		hasMasks:        links != nil,
		hasExtentLights: hasExtent,
	}
	for i := range t.lightToLeaf {
		t.lightToLeaf[i] = -1
	}
	t.buildNode(items, -1)
	return t
}

func makeLightTreeItem(i int, l *StaticLight, links *lightLinks) (lightTreeItem, bool) {
	if !(l.Intensity > 0) || !isFinite32(l.Intensity) || !isFiniteVec3(l.Color) || !isFiniteVec3(l.Position) {
		return lightTreeItem{}, false
	}
	lum := luminance(l.Color)
	if !(lum > 0) || !isFinite32(lum) {
		return lightTreeItem{}, false
	}
	energy := lum * l.Intensity
	if !(energy > 0) || !isFinite32(energy) {
		return lightTreeItem{}, false
	}
	mask := uint32(0xffffffff)
	if links != nil {
		mask = render3d.EffectiveLightMask(l.LightMask)
	}
	var bounds math3d.AABB
	var cone lightCone
	switch l.Kind {
	case LightPoint:
		if !isFinite32(l.Radius) || l.Radius < 0 {
			return lightTreeItem{}, false
		}
		r := l.Radius
		ext := math3d.Vec3{X: r, Y: r, Z: r}
		bounds = math3d.AABB{Min: l.Position.Sub(ext), Max: l.Position.Add(ext)}
		cone = lightCone{axis: math3d.Vec3{Y: 1}, thetaO: float32(math.Pi), thetaE: float32(math.Pi * 0.5)}
	case LightSpot:
		if !isFinite32(l.Radius) || l.Radius < 0 || !isFiniteVec3(l.Direction) || !isFinite32(l.OuterConeAngle) || !(l.OuterConeAngle > 0) {
			return lightTreeItem{}, false
		}
		sl := l.Direction.Len()
		if !(sl > 1e-8) || !isFinite32(sl) {
			return lightTreeItem{}, false
		}
		spotDir := l.Direction.Scale(1 / sl)
		outer := min(l.OuterConeAngle, float32(math.Pi*0.5))
		r := l.Radius
		ext := math3d.Vec3{X: r, Y: r, Z: r}
		bounds = math3d.AABB{Min: l.Position.Sub(ext), Max: l.Position.Add(ext)}
		cone = lightCone{axis: spotDir, thetaO: 0, thetaE: outer}
	case LightArea:
		if !(l.Width > 0) || !(l.Height > 0) || !isFinite32(l.Width) || !isFinite32(l.Height) ||
			!isFiniteVec3(l.Direction) || !isFiniteVec3(l.Right) || !isFinite32(l.Spread) {
			return lightTreeItem{}, false
		}
		dir, right := areaLightAxes(l.Direction, l.Right)
		up := right.Cross(dir)
		hw, hh := 0.5*l.Width, 0.5*l.Height
		ext := math3d.Vec3{
			X: float32(math.Abs(float64(right.X)))*hw + float32(math.Abs(float64(up.X)))*hh,
			Y: float32(math.Abs(float64(right.Y)))*hw + float32(math.Abs(float64(up.Y)))*hh,
			Z: float32(math.Abs(float64(right.Z)))*hw + float32(math.Abs(float64(up.Z)))*hh,
		}
		bounds = math3d.AABB{Min: l.Position.Sub(ext), Max: l.Position.Add(ext)}
		thetaE := float32(math.Pi * 0.5)
		if l.narrowed() {
			thetaE = 0.5 * l.Spread
		}
		cone = lightCone{axis: dir, thetaO: 0, thetaE: thetaE}
	default:
		return lightTreeItem{}, false
	}
	centroid := bounds.Min.Add(bounds.Max).Scale(0.5)
	if !isFiniteVec3(bounds.Min) || !isFiniteVec3(bounds.Max) || !isFiniteVec3(centroid) {
		return lightTreeItem{}, false
	}
	return lightTreeItem{
		lightIdx:  int32(i),
		bounds:    bounds,
		centroid:  centroid,
		cone:      cone,
		energy:    energy,
		lightMask: mask,
	}, true
}

func (t *lightTree) buildNode(items []lightTreeItem, parent int32) int32 {
	nodeIdx := int32(len(t.nodes))
	if len(items) == 1 {
		it := items[0]
		t.nodes = append(t.nodes, lightTreeNode{
			bounds:    it.bounds,
			cone:      it.cone,
			energy:    it.energy,
			lightMask: it.lightMask,
			parent:    parent,
			left:      it.lightIdx,
			right:     -1,
		})
		t.lightToLeaf[it.lightIdx] = nodeIdx
		return nodeIdx
	}

	// Reserve interior node slot before building children.
	t.nodes = append(t.nodes, lightTreeNode{parent: parent})

	mid := len(items) / 2
	if len(items) > 2 {
		mid = partitionLightTreeItems(items)
	}

	leftIdx := t.buildNode(items[:mid], nodeIdx)
	rightIdx := t.buildNode(items[mid:], nodeIdx)

	lNode := &t.nodes[leftIdx]
	rNode := &t.nodes[rightIdx]
	t.nodes[nodeIdx] = lightTreeNode{
		bounds:    lNode.bounds.Union(rNode.bounds),
		cone:      coneUnion(lNode.cone, rNode.cone),
		energy:    lNode.energy + rNode.energy,
		lightMask: lNode.lightMask | rNode.lightMask,
		parent:    parent,
		left:      leftIdx,
		right:     rightIdx,
	}
	return nodeIdx
}

type lightTreeBin struct {
	bounds math3d.AABB
	cone   lightCone
	energy float32
	count  int
}

// aabbSpatialMeasure returns surface area plus a small linear term so collinear 1D
// light arrays (e.g. street lamps along one axis) still have a non-zero spatial cost.
func aabbSpatialMeasure(b math3d.AABB) float32 {
	d := b.Max.Sub(b.Min)
	dx, dy, dz := max(d.X, 0), max(d.Y, 0), max(d.Z, 0)
	return 2*(dx*dy+dy*dz+dz*dx) + 1e-3*(dx+dy+dz)
}

func lightTreeAxis(v math3d.Vec3, axis int) float32 {
	switch axis {
	case 0:
		return v.X
	case 1:
		return v.Y
	default:
		return v.Z
	}
}

func partitionLightTreeItems(items []lightTreeItem) int {
	pBounds := math3d.AABBEmpty()
	cBounds := math3d.AABBEmpty()
	for i := range items {
		pBounds = pBounds.Union(items[i].bounds)
		cBounds = cBounds.ExpandPoint(items[i].centroid)
	}
	diag := pBounds.Max.Sub(pBounds.Min)
	maxExtent := max(diag.X, max(diag.Y, diag.Z))

	bestCost := float32(math.Inf(1))
	bestAxis := -1
	bestSplit := -1

	var bins [lightTreeBins]lightTreeBin
	var leftArea [lightTreeBins - 1]float32
	var leftCone [lightTreeBins - 1]float32
	var leftEnergy [lightTreeBins - 1]float32
	var leftCount [lightTreeBins - 1]int

	for axis := range 3 {
		cMin := lightTreeAxis(cBounds.Min, axis)
		cMax := lightTreeAxis(cBounds.Max, axis)
		cSpan := cMax - cMin
		if !(cSpan > 1e-6) {
			continue
		}
		for b := range bins {
			bins[b] = lightTreeBin{bounds: math3d.AABBEmpty()}
		}
		invSpan := float32(lightTreeBins) / cSpan
		for i := range items {
			bi := int((lightTreeAxis(items[i].centroid, axis) - cMin) * invSpan)
			bi = min(max(bi, 0), lightTreeBins-1)
			bin := &bins[bi]
			if bin.count == 0 {
				bin.bounds = items[i].bounds
				bin.cone = items[i].cone
			} else {
				bin.bounds = bin.bounds.Union(items[i].bounds)
				bin.cone = coneUnion(bin.cone, items[i].cone)
			}
			bin.energy += items[i].energy
			bin.count++
		}

		// Forward prefix sweep.
		var accBounds math3d.AABB
		var accCone lightCone
		var accEnergy float32
		accCount := 0
		for s := range lightTreeBins - 1 {
			if bins[s].count > 0 {
				if accCount == 0 {
					accBounds = bins[s].bounds
					accCone = bins[s].cone
				} else {
					accBounds = accBounds.Union(bins[s].bounds)
					accCone = coneUnion(accCone, bins[s].cone)
				}
				accEnergy += bins[s].energy
				accCount += bins[s].count
			}
			leftCount[s] = accCount
			if accCount > 0 {
				leftArea[s] = aabbSpatialMeasure(accBounds)
				leftCone[s] = max(coneMeasure(accCone), 1e-4)
				leftEnergy[s] = accEnergy
			}
		}

		// Regularization factor Kr penalizes splitting thin axes (Conty Estevez & Kulla 2018).
		axisExtent := lightTreeAxis(diag, axis)
		kr := float32(1)
		if axisExtent > 1e-6 && maxExtent > 0 {
			kr = maxExtent / axisExtent
		}

		// Backward suffix sweep and SAOH cost evaluation.
		accBounds = math3d.AABBEmpty()
		accEnergy = 0
		accCount = 0
		for s := lightTreeBins - 2; s >= 0; s-- {
			b := &bins[s+1]
			if b.count > 0 {
				if accCount == 0 {
					accBounds = b.bounds
					accCone = b.cone
				} else {
					accBounds = accBounds.Union(b.bounds)
					accCone = coneUnion(accCone, b.cone)
				}
				accEnergy += b.energy
				accCount += b.count
			}
			if leftCount[s] == 0 || accCount == 0 {
				continue
			}
			rArea := aabbSpatialMeasure(accBounds)
			rCone := max(coneMeasure(accCone), 1e-4)
			cost := kr * (leftEnergy[s]*leftArea[s]*leftCone[s] + accEnergy*rArea*rCone)
			if cost < bestCost {
				bestCost = cost
				bestAxis = axis
				bestSplit = s
			}
		}
	}

	if bestAxis < 0 {
		return len(items) / 2
	}
	cMin := lightTreeAxis(cBounds.Min, bestAxis)
	cSpan := lightTreeAxis(cBounds.Max, bestAxis) - cMin
	invSpan := float32(lightTreeBins) / cSpan
	i, j := 0, len(items)-1
	for i <= j {
		bi := int((lightTreeAxis(items[i].centroid, bestAxis) - cMin) * invSpan)
		bi = min(max(bi, 0), lightTreeBins-1)
		if bi <= bestSplit {
			i++
		} else {
			items[i], items[j] = items[j], items[i]
			j--
		}
	}
	if i == 0 || i == len(items) {
		return len(items) / 2
	}
	return i
}

// closestDistSqToAABB returns the squared Euclidean distance from p to box (0 if inside).
func closestDistSqToAABB(p math3d.Vec3, box math3d.AABB) float64 {
	dx := float64(max(box.Min.X-p.X, max(0, p.X-box.Max.X)))
	dy := float64(max(box.Min.Y-p.Y, max(0, p.Y-box.Max.Y)))
	dz := float64(max(box.Min.Z-p.Z, max(0, p.Z-box.Max.Z)))
	return dx*dx + dy*dy + dz*dz
}

// nodeImportance estimates the radiant contribution bound of nodeIdx at ctx,
// following Conty Estevez and Kulla (2018), Section 5.
func (t *lightTree) nodeImportance(nodeIdx int32, ctx *lightTreeContext) float64 {
	nd := &t.nodes[nodeIdx]
	if !(nd.energy > 0) {
		return 0
	}
	if t.hasMasks && nd.lightMask&ctx.layer == 0 {
		return 0
	}

	closestSq := closestDistSqToAABB(ctx.pos, nd.bounds)
	rangeWeight := 1.0
	if nd.right < 0 {
		l := &t.lights[nd.left]
		if l.Range > 0 && isFinite32(l.Range) {
			r := float64(l.Range) + 1e-3
			if closestSq >= r*r {
				return 0
			}
			w := float64(pointRangeWindow(float32(math.Sqrt(closestSq)), l.Range))
			rangeWeight = max(w, 1e-3)
		}
	}

	center := nd.bounds.Min.Add(nd.bounds.Max).Scale(0.5)
	half := nd.bounds.Max.Sub(nd.bounds.Min).Scale(0.5)
	radius := float64(half.Len())
	delta := center.Sub(ctx.pos)
	distSq := float64(delta.LenSq())
	dist := math.Sqrt(distSq)

	thetaU := math.Pi
	if dist > radius && dist > 0 {
		thetaU = math.Asin(min(radius/dist, 1))
	}

	// Surface normal term: cull subtrees entirely below the shading plane.
	cosSurf := 1.0
	if ctx.hasNormal && thetaU < math.Pi && dist > 0 {
		dirToLight := delta.Scale(float32(1 / dist))
		thetaI := math.Acos(float64(math3d.Clamp(ctx.n.Dot(dirToLight), -1, 1)))
		thetaIPrime := max(thetaI-thetaU, 0)
		if thetaIPrime >= 0.5*math.Pi+1e-3 {
			return 0
		}
		cosSurf = max(math.Cos(min(thetaIPrime, 0.5*math.Pi)), 1e-3)
	}

	// Emitter orientation cone term: cull subtrees whose emission cones cannot reach ctx.pos.
	cosEmit := 1.0
	if thetaU < math.Pi && float64(nd.cone.thetaO) < math.Pi && dist > 0 {
		dirToPoint := delta.Scale(float32(-1 / dist))
		theta := math.Acos(float64(math3d.Clamp(nd.cone.axis.Dot(dirToPoint), -1, 1)))
		thetaPrime := max(theta-float64(nd.cone.thetaO)-thetaU, 0)
		if thetaPrime >= float64(nd.cone.thetaE)+1e-3 {
			return 0
		}
		cosEmit = max(math.Cos(min(thetaPrime, 0.5*math.Pi)), 1e-3)
	}

	d2 := max(closestSq, max(0.25*radius*radius, 1e-4))
	return float64(nd.energy) * rangeWeight * cosSurf * cosEmit / d2
}

func (t *lightTree) childProb(nd *lightTreeNode, ctx *lightTreeContext) (pLeft float64, ok bool) {
	wL := t.nodeImportance(nd.left, ctx)
	wR := t.nodeImportance(nd.right, ctx)
	sum := wL + wR
	if !(sum > 0) {
		return 0, false
	}
	if wR == 0 {
		return 1, true
	}
	if wL == 0 {
		return 0, true
	}
	return wL / sum, true
}

// sample stochastically traverses the light tree using u in [0, 1), returning the
// chosen index into rt.lights, its exact selection probability pmf, and whether
// a contributing light was found.
func (t *lightTree) sample(ctx *lightTreeContext, u float32) (lightIdx int, pmf float32, ok bool) {
	if t == nil || len(t.nodes) == 0 {
		return -1, 0, false
	}
	nodeIdx := int32(0)
	pmf64 := 1.0
	u64 := float64(u)
	for {
		nd := &t.nodes[nodeIdx]
		if nd.right < 0 {
			if t.nodeImportance(nodeIdx, ctx) <= 0 {
				return -1, 0, false
			}
			pmf := float32(pmf64)
			if !(pmf > 0) || !isFinite32(pmf) {
				return -1, 0, false
			}
			return int(nd.left), pmf, true
		}
		pLeft, valid := t.childProb(nd, ctx)
		if !valid {
			return -1, 0, false
		}
		if pLeft >= 1 {
			nodeIdx = nd.left
		} else if pLeft <= 0 {
			nodeIdx = nd.right
		} else if u64 < pLeft {
			pmf64 *= pLeft
			u64 = min(u64/pLeft, math.Nextafter(1, 0))
			nodeIdx = nd.left
		} else {
			pRight := 1 - pLeft
			pmf64 *= pRight
			u64 = min((u64-pLeft)/pRight, math.Nextafter(1, 0))
			nodeIdx = nd.right
		}
	}
}

// pdf returns the exact discrete selection probability with which sample would
// choose lightIdx at ctx, or 0 if lightIdx is not in the tree or is culled.
func (t *lightTree) pdf(lightIdx int, ctx *lightTreeContext) float32 {
	if t == nil || lightIdx < 0 || lightIdx >= len(t.lightToLeaf) {
		return 0
	}
	nodeIdx := t.lightToLeaf[lightIdx]
	if nodeIdx < 0 {
		return 0
	}
	if t.nodeImportance(nodeIdx, ctx) <= 0 {
		return 0
	}
	pmf64 := 1.0
	for nodeIdx != 0 {
		pIdx := t.nodes[nodeIdx].parent
		parent := &t.nodes[pIdx]
		pLeft, valid := t.childProb(parent, ctx)
		if !valid {
			return 0
		}
		if nodeIdx == parent.left {
			if pLeft <= 0 {
				return 0
			}
			pmf64 *= pLeft
		} else {
			pRight := 1 - pLeft
			if pRight <= 0 {
				return 0
			}
			pmf64 *= pRight
		}
		nodeIdx = pIdx
	}
	pmf := float32(pmf64)
	if !(pmf > 0) || !isFinite32(pmf) {
		return 0
	}
	return pmf
}

// lightTreePMF returns the light-tree selection probability of light i at ctx, or 1
// when no light tree is active or i moves while the shutter is open, which keeps it outside the tree.
func (rt *rayTracer) lightTreePMF(i int, ctx *lightTreeContext) float32 {
	if rt.lightTree == nil {
		return 1
	}
	if ctx == nil || rt.motion.movesLight(i) {
		return 1
	}
	return rt.lightTree.pdf(i, ctx)
}
