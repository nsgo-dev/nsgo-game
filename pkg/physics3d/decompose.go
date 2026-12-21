package physics3d

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// DefaultDecomposeMaxHulls is the default maximum number of convex hulls
	// returned by DecomposeMesh when DecomposeOptions.MaxHulls <= 0.
	DefaultDecomposeMaxHulls = 16
	// MaxDecomposeHulls is the largest MaxHulls accepted by DecomposeMesh.
	MaxDecomposeHulls = 64
	// DefaultDecomposeResolution is the default voxel grid resolution along the
	// mesh's longest axis when DecomposeOptions.Resolution <= 0.
	DefaultDecomposeResolution = 24
	// MaxDecomposeResolution is the largest Resolution accepted by DecomposeMesh.
	MaxDecomposeResolution = 64
	// DefaultDecomposeConcavity is the default normalized concavity threshold
	// when DecomposeOptions.Concavity <= 0.
	DefaultDecomposeConcavity = 0.01
	// DefaultDecomposeMinVolumeRatio is the default minimum solid volume fraction
	// kept by DecomposeMesh when DecomposeOptions.MinVolumeRatio <= 0.
	DefaultDecomposeMinVolumeRatio = 0.001
)

// DecomposeOptions configures approximate 3D convex decomposition in
// DecomposeMesh and CompoundFromMesh. Zero fields select sensible defaults.
type DecomposeOptions struct {
	// MaxHulls caps the number of output convex hulls (default 16, max 64). When the mesh has more separate solid pieces than MaxHulls, each extra piece joins the hull of the nearest kept piece instead of being dropped.
	MaxHulls int
	// MaxVerticesPerHull caps the vertices of each output hull as
	// NewConvexHull's maxVertices does (default DefaultHullVertices, max MaxHullVertices).
	MaxVerticesPerHull int
	// Resolution sets the voxel grid subdivisions along the mesh's longest axis
	// (default 24, min 4, max 64).
	Resolution int
	// Concavity stops splitting a part once its normalized concavity
	// ((hullVolume - solidVolume) / totalSolidVolume) is at or below this
	// threshold (default 0.01).
	Concavity float32
	// MinVolumeRatio skips tiny sliver fragments whose solid volume is smaller
	// than this fraction of the mesh's total solid volume (default 0.001).
	MinVolumeRatio float32
}

// CompoundFromMesh decomposes a possibly concave 3D triangle mesh into convex
// hulls using DecomposeMesh and wraps them into a ShapeCompound whose children
// sit at each hull's local centroid offset.
func CompoundFromMesh(positions []math3d.Vec3, indices []uint32, opts DecomposeOptions) (Shape, error) {
	hulls, err := DecomposeMesh(positions, indices, opts)
	if err != nil {
		return Shape{}, err
	}
	children := make([]CompoundChild, len(hulls))
	for i, h := range hulls {
		off := h.Center
		h.Center = Vec3{}
		children[i] = CompoundChild{
			Shape:  ConvexHullShape(h),
			Offset: off,
		}
	}
	return CompoundShape(children...), nil
}

// DecomposeMesh performs deterministic volumetric approximate convex
// decomposition (V-HACD) on a 3D triangle mesh, returning bounded, recentered
// ConvexHulls in the mesh's coordinate frame.
//
// When indices is empty, positions are interpreted as a non-indexed triangle
// list (len(positions) / 3 triangles). When the input mesh is already convex
// within opts.Concavity or opts.MaxHulls == 1, DecomposeMesh returns the single
// exact mesh convex hull directly. All arithmetic avoids fused multiply-add
// contraction and map-order iteration so results are deterministic across runs
// and architectures.
func DecomposeMesh(positions []math3d.Vec3, indices []uint32, opts DecomposeOptions) ([]ConvexHull, error) {
	tris, usedVerts, err := extractDecomposeTriangles(positions, indices)
	if err != nil {
		return nil, err
	}

	maxHulls := opts.MaxHulls
	if maxHulls <= 0 {
		maxHulls = DefaultDecomposeMaxHulls
	}
	maxHulls = max(min(maxHulls, MaxDecomposeHulls), 1)

	maxVerts := opts.MaxVerticesPerHull
	if maxVerts <= 0 {
		maxVerts = DefaultHullVertices
	}
	maxVerts = max(min(maxVerts, MaxHullVertices), 4)

	resolution := opts.Resolution
	if resolution <= 0 {
		resolution = DefaultDecomposeResolution
	}
	resolution = max(min(resolution, MaxDecomposeResolution), 4)

	concavity := float64(opts.Concavity)
	if !isFinite32(opts.Concavity) || concavity <= 0 {
		concavity = DefaultDecomposeConcavity
	}
	minVolRatio := float64(opts.MinVolumeRatio)
	if !isFinite32(opts.MinVolumeRatio) || minVolRatio <= 0 {
		minVolRatio = DefaultDecomposeMinVolumeRatio
	}

	// Build the full single hull first: validates volume and serves as fast path
	// for convex meshes or MaxHulls == 1.
	fullGeom, err := buildHull(usedVerts, maxVerts)
	if err != nil {
		return nil, err
	}
	fullHull := ConvexHull{geom: fullGeom}.Recentered()
	if maxHulls == 1 {
		return []ConvexHull{fullHull}, nil
	}

	// 1. Conservative voxelization + exterior flood-fill.
	vg, ok := voxelizeTriangles(tris, resolution)
	if !ok || len(vg.solid) == 0 {
		return []ConvexHull{fullHull}, nil
	}

	// 2. Build initial part(s) and split any disconnected components.
	ws := newDecompWorkspace(vg)
	rootPart, ok := ws.makePart(vg.solid, 32)
	if !ok {
		return []ConvexHull{fullHull}, nil
	}
	parts := ws.splitComponents(rootPart, maxHulls, minVolRatio)
	if len(parts) == 1 && parts[0].concavity/vg.totalSolidVol <= concavity {
		return []ConvexHull{fullHull}, nil
	}

	// 3. Recursively split the highest-concavity part along the best axis-aligned plane.
	for len(parts) < maxHulls {
		bestIdx := -1
		bestConc := 0.0
		for i := range parts {
			if parts[i].cannotSplit {
				continue
			}
			if parts[i].concavity/vg.totalSolidVol <= concavity {
				continue
			}
			if bestIdx < 0 || parts[i].concavity > bestConc {
				bestIdx = i
				bestConc = parts[i].concavity
			}
		}
		if bestIdx < 0 {
			break
		}
		left, right, splitOK := ws.splitBestPlane(parts[bestIdx])
		if !splitOK {
			parts[bestIdx].cannotSplit = true
			continue
		}
		// Replace parts[bestIdx] with left and append right; expand disconnected
		// components while budget permits.
		parts[bestIdx] = left
		parts = append(parts, right)
		if len(parts) < maxHulls {
			parts = ws.expandDisconnected(parts, maxHulls, minVolRatio)
		}
	}

	// 4. Post-split merge pass: recombine co-convex neighbor parts that add
	// negligible concavity (e.g. a split lintel or co-planar block).
	parts = ws.mergeCoConvexParts(parts, concavity)

	// 5. Filter tiny slivers (always keeping at least the largest part).
	minVol := float64(minVolRatio * vg.totalSolidVol)
	largestIdx := 0
	for i := 1; i < len(parts); i++ {
		if parts[i].solidVol > parts[largestIdx].solidVol {
			largestIdx = i
		}
	}
	kept := parts[:0]
	for i, p := range parts {
		if i == largestIdx || p.solidVol >= minVol {
			kept = append(kept, p)
		}
	}
	parts = kept
	if len(parts) == 0 {
		return []ConvexHull{fullHull}, nil
	}
	if len(parts) == 1 {
		return []ConvexHull{fullHull}, nil
	}

	// 6. Assign final part IDs and clip original mesh triangles against each part's
	// voxels so hulls stay flush with the original mesh surface without voxel bloat.
	hulls := buildFinalDecomposedHulls(vg, tris, parts, maxVerts)
	if len(hulls) == 0 {
		return []ConvexHull{fullHull}, nil
	}
	return hulls, nil
}

type decompTri struct {
	a, b, c dv
}

func extractDecomposeTriangles(positions []math3d.Vec3, indices []uint32) ([]decompTri, []dv, error) {
	if len(positions) == 0 {
		return nil, nil, fmt.Errorf("%w: no positions", ErrDegenerateHull)
	}
	var tris []decompTri
	used := make([]bool, len(positions))
	if len(indices) == 0 {
		if len(positions) < 3 {
			return nil, nil, fmt.Errorf("%w: %d positions", ErrDegenerateHull, len(positions))
		}
		for i := 0; i+2 < len(positions); i += 3 {
			for k := range 3 {
				p := positions[i+k]
				if !isFinite32(p.X) || !isFinite32(p.Y) || !isFinite32(p.Z) {
					return nil, nil, fmt.Errorf("%w: position %d is not finite", ErrDegenerateHull, i+k)
				}
				used[i+k] = true
			}
			a := dv{float64(positions[i].X), float64(positions[i].Y), float64(positions[i].Z)}
			b := dv{float64(positions[i+1].X), float64(positions[i+1].Y), float64(positions[i+1].Z)}
			c := dv{float64(positions[i+2].X), float64(positions[i+2].Y), float64(positions[i+2].Z)}
			if b.sub(a).cross(c.sub(a)).lenSq() > 1e-24 {
				tris = append(tris, decompTri{a: a, b: b, c: c})
			}
		}
	} else {
		if len(indices) < 3 || len(indices)%3 != 0 {
			return nil, nil, fmt.Errorf("physics3d: decompose indices length %d must be a positive multiple of 3", len(indices))
		}
		for i, ix := range indices {
			if uint64(ix) >= uint64(len(positions)) {
				return nil, nil, fmt.Errorf("physics3d: index %d (%d) is out of range for %d positions", i, ix, len(positions))
			}
			p := positions[ix]
			if !isFinite32(p.X) || !isFinite32(p.Y) || !isFinite32(p.Z) {
				return nil, nil, fmt.Errorf("%w: position %d is not finite", ErrDegenerateHull, ix)
			}
			used[ix] = true
		}
		tris = make([]decompTri, 0, len(indices)/3)
		for i := 0; i+2 < len(indices); i += 3 {
			pa := positions[indices[i]]
			pb := positions[indices[i+1]]
			pc := positions[indices[i+2]]
			a := dv{float64(pa.X), float64(pa.Y), float64(pa.Z)}
			b := dv{float64(pb.X), float64(pb.Y), float64(pb.Z)}
			c := dv{float64(pc.X), float64(pc.Y), float64(pc.Z)}
			if b.sub(a).cross(c.sub(a)).lenSq() > 1e-24 {
				tris = append(tris, decompTri{a: a, b: b, c: c})
			}
		}
	}
	if len(tris) == 0 {
		return nil, nil, fmt.Errorf("%w: no non-degenerate triangles", ErrDegenerateHull)
	}
	usedVerts := make([]dv, 0, len(positions))
	for i, u := range used {
		if u {
			p := positions[i]
			usedVerts = append(usedVerts, dv{float64(p.X), float64(p.Y), float64(p.Z)})
		}
	}
	return tris, usedVerts, nil
}

const (
	voxelEmpty    uint8 = 0
	voxelSurface  uint8 = 1
	voxelExterior uint8 = 2
)

type voxelCoord struct {
	x, y, z uint16
}

func (v voxelCoord) axis(ax int) int {
	switch ax {
	case 0:
		return int(v.x)
	case 1:
		return int(v.y)
	default:
		return int(v.z)
	}
}

type voxelGrid struct {
	lo, hi        dv
	vs            float64
	voxelVol      float64
	nx, ny, nz    int
	gx, gy, gz    int // padded dimensions (nx+2, ny+2, nz+2)
	cells         []uint8
	solid         []voxelCoord
	totalSolidVol float64
}

func (g *voxelGrid) padIdx(ix, iy, iz int) int {
	return (iz*g.gy+iy)*g.gx + ix
}

func (g *voxelGrid) innerIdx(x, y, z int) int {
	return (z*g.ny+y)*g.nx + x
}

func voxelizeTriangles(tris []decompTri, resolution int) (*voxelGrid, bool) {
	lo := tris[0].a
	hi := tris[0].a
	for _, t := range tris {
		for _, p := range [3]dv{t.a, t.b, t.c} {
			lo = dv{min(lo.x, p.x), min(lo.y, p.y), min(lo.z, p.z)}
			hi = dv{max(hi.x, p.x), max(hi.y, p.y), max(hi.z, p.z)}
		}
	}
	ext := hi.sub(lo)
	maxExt := max(ext.x, ext.y, ext.z)
	if maxExt <= 1e-9 {
		return nil, false
	}
	vs := maxExt / float64(resolution)
	nx := max(1, int(math.Ceil(ext.x/vs)))
	ny := max(1, int(math.Ceil(ext.y/vs)))
	nz := max(1, int(math.Ceil(ext.z/vs)))
	gx, gy, gz := nx+2, ny+2, nz+2
	cells := make([]uint8, gx*gy*gz)
	vg := &voxelGrid{
		lo:       lo,
		hi:       hi,
		vs:       vs,
		voxelVol: float64(vs * vs * vs),
		nx:       nx,
		ny:       ny,
		nz:       nz,
		gx:       gx,
		gy:       gy,
		gz:       gz,
		cells:    cells,
	}

	invVS := 1.0 / vs
	// Slightly expand each cell half-extent so triangles lying exactly on a
	// voxel boundary plane are never dropped by 1-ULP rounding.
	padHalf := float64(vs * 0.5)
	padEps := float64(1e-9 * max(vs, 1.0))
	half := dv{padHalf + padEps, padHalf + padEps, padHalf + padEps}
	for _, t := range tris {
		tMin := dv{min(t.a.x, t.b.x, t.c.x), min(t.a.y, t.b.y, t.c.y), min(t.a.z, t.b.z, t.c.z)}
		tMax := dv{max(t.a.x, t.b.x, t.c.x), max(t.a.y, t.b.y, t.c.y), max(t.a.z, t.b.z, t.c.z)}
		x0 := clampInt(int(math.Floor((tMin.x-lo.x)*invVS)), 0, nx-1)
		x1 := clampInt(int(math.Floor((tMax.x-lo.x)*invVS)), 0, nx-1)
		y0 := clampInt(int(math.Floor((tMin.y-lo.y)*invVS)), 0, ny-1)
		y1 := clampInt(int(math.Floor((tMax.y-lo.y)*invVS)), 0, ny-1)
		z0 := clampInt(int(math.Floor((tMin.z-lo.z)*invVS)), 0, nz-1)
		z1 := clampInt(int(math.Floor((tMax.z-lo.z)*invVS)), 0, nz-1)
		for iz := z0; iz <= z1; iz++ {
			cz := lo.z + float64((float64(iz)+0.5)*vs)
			for iy := y0; iy <= y1; iy++ {
				cy := lo.y + float64((float64(iy)+0.5)*vs)
				for ix := x0; ix <= x1; ix++ {
					pidx := vg.padIdx(ix+1, iy+1, iz+1)
					if cells[pidx] == voxelSurface {
						continue
					}
					cx := lo.x + float64((float64(ix)+0.5)*vs)
					if triOverlapsBox(t.a, t.b, t.c, dv{cx, cy, cz}, half) {
						cells[pidx] = voxelSurface
					}
				}
			}
		}
	}

	// BFS flood-fill exterior from the 6 outer padding faces.
	queue := make([]int, 0, gx*gy*gz/2)
	push := func(ix, iy, iz int) {
		idx := vg.padIdx(ix, iy, iz)
		if cells[idx] == voxelEmpty {
			cells[idx] = voxelExterior
			queue = append(queue, idx)
		}
	}
	for iz := range gz {
		for iy := range gy {
			push(0, iy, iz)
			push(gx-1, iy, iz)
		}
	}
	for iz := range gz {
		for ix := range gx {
			push(ix, 0, iz)
			push(ix, gy-1, iz)
		}
	}
	for iy := range gy {
		for ix := range gx {
			push(ix, iy, 0)
			push(ix, iy, gz-1)
		}
	}

	strideY := gx
	strideZ := gx * gy
	for head := 0; head < len(queue); head++ {
		idx := queue[head]
		iz := idx / strideZ
		rem := idx - iz*strideZ
		iy := rem / strideY
		ix := rem - iy*strideY
		if ix > 0 && cells[idx-1] == voxelEmpty {
			cells[idx-1] = voxelExterior
			queue = append(queue, idx-1)
		}
		if ix+1 < gx && cells[idx+1] == voxelEmpty {
			cells[idx+1] = voxelExterior
			queue = append(queue, idx+1)
		}
		if iy > 0 && cells[idx-strideY] == voxelEmpty {
			cells[idx-strideY] = voxelExterior
			queue = append(queue, idx-strideY)
		}
		if iy+1 < gy && cells[idx+strideY] == voxelEmpty {
			cells[idx+strideY] = voxelExterior
			queue = append(queue, idx+strideY)
		}
		if iz > 0 && cells[idx-strideZ] == voxelEmpty {
			cells[idx-strideZ] = voxelExterior
			queue = append(queue, idx-strideZ)
		}
		if iz+1 < gz && cells[idx+strideZ] == voxelEmpty {
			cells[idx+strideZ] = voxelExterior
			queue = append(queue, idx+strideZ)
		}
	}

	// Collect all solid (surface + enclosed interior) voxels in fixed order.
	for iz := range nz {
		for iy := range ny {
			for ix := range nx {
				if cells[vg.padIdx(ix+1, iy+1, iz+1)] != voxelExterior {
					vg.solid = append(vg.solid, voxelCoord{x: uint16(ix), y: uint16(iy), z: uint16(iz)})
				}
			}
		}
	}
	vg.totalSolidVol = float64(len(vg.solid)) * vg.voxelVol
	return vg, len(vg.solid) > 0
}

// triOverlapsBox performs an exact 13-axis SAT test between triangle (a, b, c)
// and the axis-aligned box centered at center with half-extents half.
func triOverlapsBox(a, b, c, center, half dv) bool {
	v0 := a.sub(center)
	v1 := b.sub(center)
	v2 := c.sub(center)

	// 1. Box face axes (X, Y, Z).
	if min(v0.x, v1.x, v2.x) > half.x || max(v0.x, v1.x, v2.x) < -half.x {
		return false
	}
	if min(v0.y, v1.y, v2.y) > half.y || max(v0.y, v1.y, v2.y) < -half.y {
		return false
	}
	if min(v0.z, v1.z, v2.z) > half.z || max(v0.z, v1.z, v2.z) < -half.z {
		return false
	}

	e0 := v1.sub(v0)
	e1 := v2.sub(v1)
	e2 := v0.sub(v2)

	// 2. Triangle normal axis.
	n := e0.cross(v2.sub(v0))
	r := float64(float64(half.x*math.Abs(n.x))+float64(half.y*math.Abs(n.y))) + float64(half.z*math.Abs(n.z))
	if math.Abs(n.dot(v0)) > r {
		return false
	}

	// 3. Nine cross-product axes (triangle edges x box axes).
	testAxis := func(ax dv) bool {
		if ax.lenSq() <= 1e-24 {
			return true
		}
		p0 := v0.dot(ax)
		p1 := v1.dot(ax)
		p2 := v2.dot(ax)
		mn := min(p0, p1, p2)
		mx := max(p0, p1, p2)
		rad := float64(float64(half.x*math.Abs(ax.x))+float64(half.y*math.Abs(ax.y))) + float64(half.z*math.Abs(ax.z))
		return !(mn > rad || mx < -rad)
	}
	for _, e := range [3]dv{e0, e1, e2} {
		if !testAxis(dv{0, -e.z, e.y}) || !testAxis(dv{e.z, 0, -e.x}) || !testAxis(dv{-e.y, e.x, 0}) {
			return false
		}
	}
	return true
}

type decompPart struct {
	voxels      []voxelCoord
	hull        *hullGeom
	solidVol    float64
	concavity   float64
	minV        [3]int
	maxV        [3]int
	cannotSplit bool
}

type decompWorkspace struct {
	vg          *voxelGrid
	voxStamp    []uint32
	voxGen      uint32
	cornerStamp []uint32
	cornerGen   uint32
	cornerPts   []dv
	leftBuf     []voxelCoord
	rightBuf    []voxelCoord
	compQueue   []voxelCoord
}

func newDecompWorkspace(vg *voxelGrid) *decompWorkspace {
	nInner := vg.nx * vg.ny * vg.nz
	nCorners := (vg.nx + 1) * (vg.ny + 1) * (vg.nz + 1)
	return &decompWorkspace{
		vg:          vg,
		voxStamp:    make([]uint32, nInner),
		cornerStamp: make([]uint32, nCorners),
		cornerPts:   make([]dv, 0, 512),
	}
}

func (ws *decompWorkspace) nextVoxGen() uint32 {
	ws.voxGen++
	if ws.voxGen == 0 {
		clear(ws.voxStamp)
		ws.voxGen = 1
	}
	return ws.voxGen
}

func (ws *decompWorkspace) nextCornerGen() uint32 {
	ws.cornerGen++
	if ws.cornerGen == 0 {
		clear(ws.cornerStamp)
		ws.cornerGen = 1
	}
	return ws.cornerGen
}

func (ws *decompWorkspace) voxelHull(voxels []voxelCoord, maxVerts int) (*hullGeom, bool) {
	if len(voxels) == 0 {
		return nil, false
	}
	vg := ws.vg
	vgen := ws.nextVoxGen()
	for _, v := range voxels {
		ws.voxStamp[vg.innerIdx(int(v.x), int(v.y), int(v.z))] = vgen
	}

	cgen := ws.nextCornerGen()
	cxStride := vg.nx + 1
	cyStride := vg.ny + 1
	pts := ws.cornerPts[:0]
	addCorner := func(cx, cy, cz int) {
		cidx := (cz*cyStride+cy)*cxStride + cx
		if ws.cornerStamp[cidx] == cgen {
			return
		}
		ws.cornerStamp[cidx] = cgen
		pts = append(pts, dv{
			x: vg.lo.x + float64(float64(cx)*vg.vs),
			y: vg.lo.y + float64(float64(cy)*vg.vs),
			z: vg.lo.z + float64(float64(cz)*vg.vs),
		})
	}

	checkBoundary := len(voxels) > 64
	for _, v := range voxels {
		ix, iy, iz := int(v.x), int(v.y), int(v.z)
		if checkBoundary {
			if ix > 0 && ix+1 < vg.nx && iy > 0 && iy+1 < vg.ny && iz > 0 && iz+1 < vg.nz &&
				ws.voxStamp[vg.innerIdx(ix-1, iy, iz)] == vgen &&
				ws.voxStamp[vg.innerIdx(ix+1, iy, iz)] == vgen &&
				ws.voxStamp[vg.innerIdx(ix, iy-1, iz)] == vgen &&
				ws.voxStamp[vg.innerIdx(ix, iy+1, iz)] == vgen &&
				ws.voxStamp[vg.innerIdx(ix, iy, iz-1)] == vgen &&
				ws.voxStamp[vg.innerIdx(ix, iy, iz+1)] == vgen {
				continue
			}
		}
		addCorner(ix, iy, iz)
		addCorner(ix+1, iy, iz)
		addCorner(ix, iy+1, iz)
		addCorner(ix+1, iy+1, iz)
		addCorner(ix, iy, iz+1)
		addCorner(ix+1, iy, iz+1)
		addCorner(ix, iy+1, iz+1)
		addCorner(ix+1, iy+1, iz+1)
	}
	ws.cornerPts = pts
	g, err := buildHull(pts, maxVerts)
	if err != nil {
		return nil, false
	}
	return g, true
}

func (ws *decompWorkspace) makePart(voxels []voxelCoord, maxVerts int) (decompPart, bool) {
	h, ok := ws.voxelHull(voxels, maxVerts)
	if !ok {
		return decompPart{}, false
	}
	minV := [3]int{int(voxels[0].x), int(voxels[0].y), int(voxels[0].z)}
	maxV := minV
	for _, v := range voxels[1:] {
		minV[0], maxV[0] = min(minV[0], int(v.x)), max(maxV[0], int(v.x))
		minV[1], maxV[1] = min(minV[1], int(v.y)), max(maxV[1], int(v.y))
		minV[2], maxV[2] = min(minV[2], int(v.z)), max(maxV[2], int(v.z))
	}
	solidVol := float64(float64(len(voxels)) * ws.vg.voxelVol)
	conc := max(0.0, h.volume-solidVol)
	return decompPart{
		voxels:    voxels,
		hull:      h,
		solidVol:  solidVol,
		concavity: conc,
		minV:      minV,
		maxV:      maxV,
	}, true
}

func (ws *decompWorkspace) splitComponents(p decompPart, maxOut int, minVolRatio float64) []decompPart {
	if len(p.voxels) <= 1 || maxOut <= 1 {
		return []decompPart{p}
	}
	vg := ws.vg
	vgen := ws.nextVoxGen()
	for _, v := range p.voxels {
		ws.voxStamp[vg.innerIdx(int(v.x), int(v.y), int(v.z))] = vgen
	}
	visitedGen := ws.nextVoxGen()
	// Re-stamp with vgen after nextVoxGen? Wait: vgen and visitedGen are distinct,
	// so keep membership as vgen and mark visited by overwriting with visitedGen!
	// Wait: nextVoxGen incremented voxGen once more so visitedGen == vgen+1 (unless wrapped).
	if visitedGen == vgen {
		return []decompPart{p}
	}
	// If nextVoxGen wrapped to 1 and cleared voxStamp, re-stamp membership.
	if visitedGen == 1 {
		vgen = 1
		visitedGen = 2
		ws.voxGen = 2
		for _, v := range p.voxels {
			ws.voxStamp[vg.innerIdx(int(v.x), int(v.y), int(v.z))] = vgen
		}
	}

	var comps [][]voxelCoord
	for _, seed := range p.voxels {
		sidx := vg.innerIdx(int(seed.x), int(seed.y), int(seed.z))
		if ws.voxStamp[sidx] != vgen {
			continue
		}
		ws.voxStamp[sidx] = visitedGen
		q := append(ws.compQueue[:0], seed)
		for head := 0; head < len(q); head++ {
			cur := q[head]
			ix, iy, iz := int(cur.x), int(cur.y), int(cur.z)
			tryNB := func(nx, ny, nz int) {
				nidx := vg.innerIdx(nx, ny, nz)
				if ws.voxStamp[nidx] == vgen {
					ws.voxStamp[nidx] = visitedGen
					q = append(q, voxelCoord{x: uint16(nx), y: uint16(ny), z: uint16(nz)})
				}
			}
			if ix > 0 {
				tryNB(ix-1, iy, iz)
			}
			if ix+1 < vg.nx {
				tryNB(ix+1, iy, iz)
			}
			if iy > 0 {
				tryNB(ix, iy-1, iz)
			}
			if iy+1 < vg.ny {
				tryNB(ix, iy+1, iz)
			}
			if iz > 0 {
				tryNB(ix, iy, iz-1)
			}
			if iz+1 < vg.nz {
				tryNB(ix, iy, iz+1)
			}
		}
		ws.compQueue = q
		comps = append(comps, slices.Clone(q))
	}
	if len(comps) <= 1 {
		return []decompPart{p}
	}

	// Sort deterministically: largest component first, then smallest seed coordinate.
	slices.SortFunc(comps, func(a, b []voxelCoord) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		if a[0].z != b[0].z {
			return int(a[0].z) - int(b[0].z)
		}
		if a[0].y != b[0].y {
			return int(a[0].y) - int(b[0].y)
		}
		return int(a[0].x) - int(b[0].x)
	})

	minVox := max(1, int(math.Floor(float64(minVolRatio*float64(len(vg.solid))))))
	// The largest maxOut components become parts. Every further component above the sliver threshold joins the kept part whose voxel bounds center is nearest, so a full hull budget widens a hull instead of dropping solid geometry.
	var kept, extra [][]voxelCoord
	for i, c := range comps {
		if i > 0 && len(c) < minVox {
			continue
		}
		if len(kept) < maxOut {
			kept = append(kept, c)
		} else {
			extra = append(extra, c)
		}
	}
	if len(extra) > 0 {
		keptCenters := make([][3]int, len(kept))
		for i, c := range kept {
			keptCenters[i] = voxelBoundsCenter2(c)
		}
		for _, c := range extra {
			ec := voxelBoundsCenter2(c)
			best, bestD := 0, int64(-1)
			for i, kc := range keptCenters {
				var d int64
				for ax := range 3 {
					diff := int64(ec[ax] - kc[ax])
					d += diff * diff
				}
				if bestD < 0 || d < bestD {
					best, bestD = i, d
				}
			}
			kept[best] = append(kept[best], c...)
		}
	}
	var out []decompPart
	for _, c := range kept {
		if cp, ok := ws.makePart(c, 32); ok {
			out = append(out, cp)
		}
	}
	if len(out) == 0 {
		return []decompPart{p}
	}
	return out
}

// voxelBoundsCenter2 returns twice the center of voxels' bounding box in voxel coordinates, kept integral so nearest-part merging is exact and deterministic.
func voxelBoundsCenter2(voxels []voxelCoord) [3]int {
	lo := [3]int{int(voxels[0].x), int(voxels[0].y), int(voxels[0].z)}
	hi := lo
	for _, v := range voxels[1:] {
		for ax := range 3 {
			c := v.axis(ax)
			lo[ax], hi[ax] = min(lo[ax], c), max(hi[ax], c)
		}
	}
	return [3]int{lo[0] + hi[0], lo[1] + hi[1], lo[2] + hi[2]}
}

func (ws *decompWorkspace) expandDisconnected(parts []decompPart, maxHulls int, minVolRatio float64) []decompPart {
	for i := 0; i < len(parts) && len(parts) < maxHulls; i++ {
		budget := maxHulls - len(parts) + 1
		split := ws.splitComponents(parts[i], budget, minVolRatio)
		if len(split) > 1 {
			parts[i] = split[0]
			parts = append(parts, split[1:]...)
		}
	}
	return parts
}

func (ws *decompWorkspace) splitBestPlane(p decompPart) (decompPart, decompPart, bool) {
	if len(p.voxels) < 2 {
		return decompPart{}, decompPart{}, false
	}
	minC := [3]int{int(p.voxels[0].x), int(p.voxels[0].y), int(p.voxels[0].z)}
	maxC := minC
	for _, v := range p.voxels[1:] {
		minC[0], maxC[0] = min(minC[0], int(v.x)), max(maxC[0], int(v.x))
		minC[1], maxC[1] = min(minC[1], int(v.y)), max(maxC[1], int(v.y))
		minC[2], maxC[2] = min(minC[2], int(v.z)), max(maxC[2], int(v.z))
	}

	const maxPlanesPerAxis = 16
	const balanceWeight = 0.05

	found := false
	bestScore := math.Inf(1)
	bestAxis := -1
	bestCut := 0

	var candCuts [maxPlanesPerAxis]int
	for ax := range 3 {
		span := maxC[ax] - minC[ax]
		if span < 1 {
			continue
		}
		nCuts := 0
		if span <= maxPlanesPerAxis {
			for c := minC[ax] + 1; c <= maxC[ax]; c++ {
				candCuts[nCuts] = c
				nCuts++
			}
		} else {
			prev := minC[ax]
			for k := 1; k <= maxPlanesPerAxis; k++ {
				c := minC[ax] + (k*span)/(maxPlanesPerAxis+1)
				if c <= prev {
					c = prev + 1
				}
				if c > maxC[ax] {
					break
				}
				candCuts[nCuts] = c
				nCuts++
				prev = c
			}
		}

		for ci := range nCuts {
			cut := candCuts[ci]
			left := ws.leftBuf[:0]
			right := ws.rightBuf[:0]
			for _, v := range p.voxels {
				if v.axis(ax) < cut {
					left = append(left, v)
				} else {
					right = append(right, v)
				}
			}
			ws.leftBuf = left
			ws.rightBuf = right
			if len(left) == 0 || len(right) == 0 {
				continue
			}
			hL, okL := ws.voxelHull(left, 32)
			if !okL {
				continue
			}
			hR, okR := ws.voxelHull(right, 32)
			if !okR {
				continue
			}
			sL := float64(float64(len(left)) * ws.vg.voxelVol)
			sR := float64(float64(len(right)) * ws.vg.voxelVol)
			cL := max(0.0, hL.volume-sL)
			cR := max(0.0, hR.volume-sR)
			balance := math.Abs(sL-sR) / (sL + sR)
			score := (cL+cR)/ws.vg.totalSolidVol + float64(balanceWeight*balance)
			if !found || score < bestScore {
				found = true
				bestScore = score
				bestAxis = ax
				bestCut = cut
			}
		}
	}

	if !found {
		return decompPart{}, decompPart{}, false
	}

	var leftVox, rightVox []voxelCoord
	for _, v := range p.voxels {
		if v.axis(bestAxis) < bestCut {
			leftVox = append(leftVox, v)
		} else {
			rightVox = append(rightVox, v)
		}
	}
	lp, okL := ws.makePart(leftVox, 32)
	rp, okR := ws.makePart(rightVox, 32)
	if !okL || !okR {
		return decompPart{}, decompPart{}, false
	}
	return lp, rp, true
}

func (ws *decompWorkspace) mergeCoConvexParts(parts []decompPart, concavity float64) []decompPart {
	for len(parts) > 1 {
		bestI, bestJ := -1, -1
		bestAdd := math.Inf(1)
		var bestMerged decompPart

		for i := 0; i < len(parts); i++ {
			for j := i + 1; j < len(parts); j++ {
				if parts[i].maxV[0]+1 < parts[j].minV[0] || parts[j].maxV[0]+1 < parts[i].minV[0] ||
					parts[i].maxV[1]+1 < parts[j].minV[1] || parts[j].maxV[1]+1 < parts[i].minV[1] ||
					parts[i].maxV[2]+1 < parts[j].minV[2] || parts[j].maxV[2]+1 < parts[i].minV[2] {
					continue
				}
				mergedVox := make([]voxelCoord, 0, len(parts[i].voxels)+len(parts[j].voxels))
				mergedVox = append(mergedVox, parts[i].voxels...)
				mergedVox = append(mergedVox, parts[j].voxels...)
				mp, ok := ws.makePart(mergedVox, 32)
				if !ok {
					continue
				}
				if mp.concavity/ws.vg.totalSolidVol > concavity {
					continue
				}
				added := mp.concavity - (parts[i].concavity + parts[j].concavity)
				if added/ws.vg.totalSolidVol > float64(concavity*0.5) {
					continue
				}
				if added < bestAdd {
					bestAdd = added
					bestI, bestJ = i, j
					bestMerged = mp
				}
			}
		}
		if bestI < 0 {
			break
		}
		parts[bestI] = bestMerged
		parts = slices.Delete(parts, bestJ, bestJ+1)
	}
	return parts
}

func buildFinalDecomposedHulls(vg *voxelGrid, tris []decompTri, parts []decompPart, maxVerts int) []ConvexHull {
	partID := make([]uint16, vg.nx*vg.ny*vg.nz)
	for pi, p := range parts {
		id := uint16(pi + 1)
		for _, v := range p.voxels {
			partID[vg.innerIdx(int(v.x), int(v.y), int(v.z))] = id
		}
	}

	partPts := make([][]dv, len(parts))
	invVS := 1.0 / vg.vs
	var polyA, polyB [16]dv

	for _, t := range tris {
		tMin := dv{min(t.a.x, t.b.x, t.c.x), min(t.a.y, t.b.y, t.c.y), min(t.a.z, t.b.z, t.c.z)}
		tMax := dv{max(t.a.x, t.b.x, t.c.x), max(t.a.y, t.b.y, t.c.y), max(t.a.z, t.b.z, t.c.z)}
		x0 := clampInt(int(math.Floor((tMin.x-vg.lo.x)*invVS)), 0, vg.nx-1)
		x1 := clampInt(int(math.Floor((tMax.x-vg.lo.x)*invVS)), 0, vg.nx-1)
		y0 := clampInt(int(math.Floor((tMin.y-vg.lo.y)*invVS)), 0, vg.ny-1)
		y1 := clampInt(int(math.Floor((tMax.y-vg.lo.y)*invVS)), 0, vg.ny-1)
		z0 := clampInt(int(math.Floor((tMin.z-vg.lo.z)*invVS)), 0, vg.nz-1)
		z1 := clampInt(int(math.Floor((tMax.z-vg.lo.z)*invVS)), 0, vg.nz-1)

		for iz := z0; iz <= z1; iz++ {
			bMinZ := vg.lo.z + float64(float64(iz)*vg.vs)
			bMaxZ := min(vg.hi.z, vg.lo.z+float64(float64(iz+1)*vg.vs))
			for iy := y0; iy <= y1; iy++ {
				bMinY := vg.lo.y + float64(float64(iy)*vg.vs)
				bMaxY := min(vg.hi.y, vg.lo.y+float64(float64(iy+1)*vg.vs))
				for ix := x0; ix <= x1; ix++ {
					pid := partID[vg.innerIdx(ix, iy, iz)]
					if pid == 0 {
						continue
					}
					bMinX := vg.lo.x + float64(float64(ix)*vg.vs)
					bMaxX := min(vg.hi.x, vg.lo.x+float64(float64(ix+1)*vg.vs))
					clipped := clipTriangleToAABB(
						polyA[:0], polyB[:0],
						t.a, t.b, t.c,
						dv{bMinX, bMinY, bMinZ},
						dv{bMaxX, bMaxY, bMaxZ},
					)
					if len(clipped) > 0 {
						partPts[pid-1] = append(partPts[pid-1], clipped...)
					}
				}
			}
		}
	}

	// Include corners of strictly interior voxels lying on an internal cut plane
	// between two different parts so solid interiors stay sealed along split planes.
	for pi, p := range parts {
		pid := uint16(pi + 1)
		for _, v := range p.voxels {
			ix, iy, iz := int(v.x), int(v.y), int(v.z)
			if vg.cells[vg.padIdx(ix+1, iy+1, iz+1)] != voxelEmpty {
				continue
			}
			onCut := (ix > 0 && partID[vg.innerIdx(ix-1, iy, iz)] != pid && partID[vg.innerIdx(ix-1, iy, iz)] != 0) ||
				(ix+1 < vg.nx && partID[vg.innerIdx(ix+1, iy, iz)] != pid && partID[vg.innerIdx(ix+1, iy, iz)] != 0) ||
				(iy > 0 && partID[vg.innerIdx(ix, iy-1, iz)] != pid && partID[vg.innerIdx(ix, iy-1, iz)] != 0) ||
				(iy+1 < vg.ny && partID[vg.innerIdx(ix, iy+1, iz)] != pid && partID[vg.innerIdx(ix, iy+1, iz)] != 0) ||
				(iz > 0 && partID[vg.innerIdx(ix, iy, iz-1)] != pid && partID[vg.innerIdx(ix, iy, iz-1)] != 0) ||
				(iz+1 < vg.nz && partID[vg.innerIdx(ix, iy, iz+1)] != pid && partID[vg.innerIdx(ix, iy, iz+1)] != 0)
			if !onCut {
				continue
			}
			x0, x1 := vg.lo.x+float64(float64(ix)*vg.vs), min(vg.hi.x, vg.lo.x+float64(float64(ix+1)*vg.vs))
			y0, y1 := vg.lo.y+float64(float64(iy)*vg.vs), min(vg.hi.y, vg.lo.y+float64(float64(iy+1)*vg.vs))
			z0, z1 := vg.lo.z+float64(float64(iz)*vg.vs), min(vg.hi.z, vg.lo.z+float64(float64(iz+1)*vg.vs))
			partPts[pi] = append(partPts[pi],
				dv{x0, y0, z0}, dv{x1, y0, z0}, dv{x0, y1, z0}, dv{x1, y1, z0},
				dv{x0, y0, z1}, dv{x1, y0, z1}, dv{x0, y1, z1}, dv{x1, y1, z1},
			)
		}
	}

	hulls := make([]ConvexHull, 0, len(parts))
	for pi, p := range parts {
		pts := partPts[pi]
		g, err := buildHull(pts, maxVerts)
		if err != nil {
			// Fallback for open thin shells whose clipped triangles in this part are coplanar:
			// include the part's voxel corners clamped to the mesh AABB.
			for _, v := range p.voxels {
				ix, iy, iz := int(v.x), int(v.y), int(v.z)
				x0, x1 := vg.lo.x+float64(float64(ix)*vg.vs), min(vg.hi.x, vg.lo.x+float64(float64(ix+1)*vg.vs))
				y0, y1 := vg.lo.y+float64(float64(iy)*vg.vs), min(vg.hi.y, vg.lo.y+float64(float64(iy+1)*vg.vs))
				z0, z1 := vg.lo.z+float64(float64(iz)*vg.vs), min(vg.hi.z, vg.lo.z+float64(float64(iz+1)*vg.vs))
				pts = append(pts,
					dv{x0, y0, z0}, dv{x1, y0, z0}, dv{x0, y1, z0}, dv{x1, y1, z0},
					dv{x0, y0, z1}, dv{x1, y0, z1}, dv{x0, y1, z1}, dv{x1, y1, z1},
				)
			}
			g, err = buildHull(pts, maxVerts)
		}
		if err == nil {
			hulls = append(hulls, ConvexHull{geom: g}.Recentered())
		}
	}
	return hulls
}

// clipTriangleToAABB clips triangle (a, b, c) against the 6 planes of [bMin, bMax].
func clipTriangleToAABB(bufA, bufB []dv, a, b, c, bMin, bMax dv) []dv {
	poly := append(bufA[:0], a, b, c)
	scratch := bufB[:0]
	clip := func(axis int, limit float64, keepLess bool) {
		scratch = scratch[:0]
		n := len(poly)
		if n == 0 {
			return
		}
		coord := func(p dv) float64 {
			switch axis {
			case 0:
				return p.x
			case 1:
				return p.y
			default:
				return p.z
			}
		}
		for i := range n {
			p0 := poly[i]
			p1 := poly[(i+1)%n]
			d0 := coord(p0) - limit
			d1 := coord(p1) - limit
			if !keepLess {
				d0, d1 = -d0, -d1
			}
			if d0 <= 1e-12 {
				scratch = append(scratch, p0)
			}
			if (d0 < -1e-12 && d1 > 1e-12) || (d0 > 1e-12 && d1 < -1e-12) {
				t := d0 / (d0 - d1)
				scratch = append(scratch, p0.lerp(p1, t))
			}
		}
		poly, scratch = scratch, poly
	}
	clip(0, bMin.x, false)
	clip(0, bMax.x, true)
	clip(1, bMin.y, false)
	clip(1, bMax.y, true)
	clip(2, bMin.z, false)
	clip(2, bMax.z, true)
	return poly
}
