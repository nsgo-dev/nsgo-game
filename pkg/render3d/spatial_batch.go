package render3d

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type spatialCellKey struct{ gx, gz int64 }

func compareSpatialCellKey(a, b spatialCellKey) int {
	if a.gz != b.gz {
		if a.gz < b.gz {
			return -1
		}
		return 1
	}
	if a.gx != b.gx {
		if a.gx < b.gx {
			return -1
		}
		return 1
	}
	return 0
}

// SpatialMeshChunk holds a spatially bucketed sub-mesh and its tight local-space AABB.
type SpatialMeshChunk struct {
	Mesh     Mesh
	LocalMin math3d.Vec3
	LocalMax math3d.Vec3
}

// SplitMeshSpatialXZ splits a large world-spanning [Mesh] into XZ grid cells of cellSize world units
// so each chunk receives a tight AABB for view-frustum and shadow-cascade culling.
// Meshes with fewer than minTriangles triangles or smaller horizontal extent than 1.25*cellSize
// are returned intact as a single chunk. Each chunk keeps its vertices' per-vertex attributes, Mesh.ExtraUVs, Mesh.ExtraColors and Mesh.Custom included.
func SplitMeshSpatialXZ(mesh Mesh, lmin, lmax math3d.Vec3, cellSize float32, minTriangles int) []SpatialMeshChunk {
	if !finite(cellSize) || cellSize <= 0 {
		return []SpatialMeshChunk{{Mesh: mesh, LocalMin: lmin, LocalMax: lmax}}
	}
	if minTriangles <= 0 {
		minTriangles = 2000
	}
	pos := mesh.Positions
	idx := mesh.Indices
	var triCount int
	if len(idx) > 0 {
		triCount = len(idx) / 3
	} else {
		triCount = len(pos) / 3
	}
	spanX := lmax.X - lmin.X
	spanZ := lmax.Z - lmin.Z
	if triCount < minTriangles || (spanX <= cellSize*1.25 && spanZ <= cellSize*1.25) {
		return []SpatialMeshChunk{{Mesh: mesh, LocalMin: lmin, LocalMax: lmax}}
	}

	invCell := 1.0 / float64(cellSize)
	buckets := make(map[spatialCellKey][]uint32, 64)

	for t := range triCount {
		var i0, i1, i2 uint32
		if len(idx) > 0 {
			i0, i1, i2 = idx[t*3], idx[t*3+1], idx[t*3+2]
		} else {
			i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
		}
		if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
			continue
		}
		p0, p1, p2 := pos[i0], pos[i1], pos[i2]
		cx := (float64(p0.X) + float64(p1.X) + float64(p2.X)) * (1.0 / 3.0)
		cz := (float64(p0.Z) + float64(p1.Z) + float64(p2.Z)) * (1.0 / 3.0)
		fx := math.Floor(cx * invCell)
		fz := math.Floor(cz * invCell)
		if math.IsNaN(fx) || math.IsInf(fx, 0) || math.IsNaN(fz) || math.IsInf(fz, 0) {
			return []SpatialMeshChunk{{Mesh: mesh, LocalMin: lmin, LocalMax: lmax}}
		}
		key := spatialCellKey{
			gx: int64(fx),
			gz: int64(fz),
		}
		buckets[key] = append(buckets[key], i0, i1, i2)
	}
	if len(buckets) <= 1 {
		return []SpatialMeshChunk{{Mesh: mesh, LocalMin: lmin, LocalMax: lmax}}
	}

	keys := make([]spatialCellKey, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareSpatialCellKey)

	hasNorm := len(mesh.Normals) == len(pos)
	hasUV := len(mesh.UVs) == len(pos)
	hasColor := len(mesh.Colors) == len(pos)
	hasLinearColor := len(mesh.LinearColors) == len(pos)
	hasTangent := len(mesh.Tangents) == len(pos)
	hasUV2 := len(mesh.UV2s) == len(pos)
	remapStamp := make([]uint32, len(pos))
	remapIdx := make([]uint32, len(pos))
	var curStamp uint32

	chunks := make([]SpatialMeshChunk, 0, len(keys))
	for _, key := range keys {
		triIdx := buckets[key]
		if len(triIdx) == 0 {
			continue
		}
		curStamp++
		cPos := make([]math3d.Vec3, 0, min(len(triIdx), len(pos)))
		var cNorm []math3d.Vec3
		if hasNorm {
			cNorm = make([]math3d.Vec3, 0, cap(cPos))
		}
		var cUV []math3d.Vec2
		if hasUV {
			cUV = make([]math3d.Vec2, 0, cap(cPos))
		}
		var cColor []core.Color
		if hasColor {
			cColor = make([]core.Color, 0, cap(cPos))
		}
		var cLinearColor []math3d.Vec4
		if hasLinearColor {
			cLinearColor = make([]math3d.Vec4, 0, cap(cPos))
		}
		var cTangent []math3d.Vec4
		if hasTangent {
			cTangent = make([]math3d.Vec4, 0, cap(cPos))
		}
		var cUV2 []math3d.Vec2
		if hasUV2 {
			cUV2 = make([]math3d.Vec2, 0, cap(cPos))
		}
		var cSrc []uint32
		if len(mesh.Custom) > 0 || len(mesh.ExtraUVs) > 0 || len(mesh.ExtraColors) > 0 {
			cSrc = make([]uint32, 0, cap(cPos))
		}
		cIdx := make([]uint32, len(triIdx))
		cmin := math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32}
		cmax := math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32}

		for j, vi := range triIdx {
			if remapStamp[vi] != curStamp {
				remapStamp[vi] = curStamp
				newIdx := uint32(len(cPos))
				remapIdx[vi] = newIdx
				p := pos[vi]
				cPos = append(cPos, p)
				if hasNorm {
					cNorm = append(cNorm, mesh.Normals[vi])
				}
				if hasUV {
					cUV = append(cUV, mesh.UVs[vi])
				}
				if hasColor {
					cColor = append(cColor, mesh.Colors[vi])
				}
				if hasLinearColor {
					cLinearColor = append(cLinearColor, mesh.LinearColors[vi])
				}
				if hasTangent {
					cTangent = append(cTangent, mesh.Tangents[vi])
				}
				if hasUV2 {
					cUV2 = append(cUV2, mesh.UV2s[vi])
				}
				if cSrc != nil {
					cSrc = append(cSrc, vi)
				}
				if p.X < cmin.X {
					cmin.X = p.X
				}
				if p.Y < cmin.Y {
					cmin.Y = p.Y
				}
				if p.Z < cmin.Z {
					cmin.Z = p.Z
				}
				if p.X > cmax.X {
					cmax.X = p.X
				}
				if p.Y > cmax.Y {
					cmax.Y = p.Y
				}
				if p.Z > cmax.Z {
					cmax.Z = p.Z
				}
			}
			cIdx[j] = remapIdx[vi]
		}
		chunks = append(chunks, SpatialMeshChunk{
			Mesh: Mesh{
				Positions:    cPos,
				Normals:      cNorm,
				UVs:          cUV,
				Indices:      cIdx,
				Colors:       cColor,
				LinearColors: cLinearColor,
				Tangents:     cTangent,
				UV2s:         cUV2,
				ExtraUVs:     gatherExtraUVs(mesh.ExtraUVs, len(pos), cSrc),
				ExtraColors:  gatherExtraColors(mesh.ExtraColors, len(pos), cSrc),
				Custom:       gatherCustom(mesh.Custom, len(pos), cSrc),
			},
			LocalMin: cmin,
			LocalMax: cmax,
		})
	}
	return chunks
}

// StaticDepthSource describes a static mesh instance to bake into a [StaticDepthGrid].
type StaticDepthSource struct {
	Mesh  Mesh
	World math3d.Mat4
}

// StaticDepthGridOptions configures [BuildStaticDepthGrid].
type StaticDepthGridOptions struct {
	// Label sets an optional GPU debug label prefix for uploaded cell meshes.
	Label string
	// CellSize sets the horizontal XZ grid cell size in world units; <= 0 defaults to 64.0.
	CellSize float32
	// MinTriangleArea skips world-space triangles smaller than this area (in world^2 units); <= 0 keeps all triangles.
	MinTriangleArea float32
	// WorldBounds optionally restricts inclusion to triangles whose centroid lies inside this AABB (ignored when Empty()).
	WorldBounds math3d.AABB
	Retained    bool
}

// StaticDepthFilter selects which [StaticBatchSource] entries are extracted by [FilterStaticDepthSources].
type StaticDepthFilter struct {
	RequireFlags     StaticBatchFlags // all bits must be set on src.Flags
	ExcludeFlags     StaticBatchFlags // none of these bits may be set on src.Flags
	ExcludePipelines uint32           // bitmask of (1 << src.Pipeline) to skip
	MinBoundsDiag    float32          // optional minimum world-space AABB diagonal length; <= 0 keeps all
}

// FilterStaticDepthSources extracts [StaticDepthSource] entries from static batch sources matching filter.
func FilterStaticDepthSources(sources []StaticBatchSource, filter StaticDepthFilter) []StaticDepthSource {
	out := make([]StaticDepthSource, 0, len(sources))
	minDiagSq := filter.MinBoundsDiag * filter.MinBoundsDiag
	for i := range sources {
		src := &sources[i]
		if len(src.Mesh.Positions) < 3 {
			continue
		}
		if filter.RequireFlags != 0 && (src.Flags&filter.RequireFlags) != filter.RequireFlags {
			continue
		}
		if filter.ExcludeFlags != 0 && (src.Flags&filter.ExcludeFlags) != 0 {
			continue
		}
		if filter.ExcludePipelines != 0 && (filter.ExcludePipelines&(uint32(1)<<uint(src.Pipeline))) != 0 {
			continue
		}
		if filter.MinBoundsDiag > 0 {
			lb := src.LocalBounds
			if lb == (math3d.AABB{}) || lb.Empty() {
				lb = math3d.AABBEmpty()
				for _, p := range src.Mesh.Positions {
					lb = lb.ExpandPoint(p)
				}
			}
			world := src.World
			if world == (math3d.Mat4{}) {
				world = math3d.Mat4Identity()
			}
			wb := lb.Transform(world)
			if wb.Max.Sub(wb.Min).LenSq() < minDiagSq {
				continue
			}
		}
		out = append(out, StaticDepthSource{
			Mesh:  src.Mesh,
			World: src.World,
		})
	}
	return out
}

// StaticDepthCell describes one spatially merged world-space cell inside a [StaticDepthGrid].
type StaticDepthCell struct {
	Mesh     *GPUMesh
	TriCount int
	WorldMin math3d.Vec3
	WorldMax math3d.Vec3
}

// StaticDepthGrid holds position-only static geometry pre-merged into world-space XZ cells.
// Each cell is drawn with an identity transform and tight AABB frustum culling, turning thousands of static depth or shadow draw calls into a handful of batched draws.
type StaticDepthGrid struct {
	cells    []StaticDepthCell
	triCount int
	closed   bool
}

// BuildStaticDepthGrid bakes static geometry into world-space XZ cells according to opts.
// Call [StaticDepthGrid.Close] to release the uploaded cell meshes when the grid is no longer needed.
func BuildStaticDepthGrid(cx *core.Scope, dev *gpu.Device, sources []StaticDepthSource, opts StaticDepthGridOptions) (*StaticDepthGrid, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	cellSize := opts.CellSize
	if !finite(cellSize) || cellSize <= 0 {
		cellSize = 64.0
	}
	labelPrefix := opts.Label
	if labelPrefix == "" {
		labelPrefix = "render3d.depth_cell"
	}
	// |cross| = 2 * area => |cross|^2 = 4 * area^2
	var minCrossSq float32
	if finite(opts.MinTriangleArea) && opts.MinTriangleArea > 0 {
		minCrossSq = 4.0 * opts.MinTriangleArea * opts.MinTriangleArea
	}
	checkBounds := opts.WorldBounds != (math3d.AABB{}) && !opts.WorldBounds.Empty()

	type cellAccum struct {
		positions []math3d.Vec3
		indices   []uint32
		wmin      math3d.Vec3
		wmax      math3d.Vec3
	}
	invCell := 1.0 / float64(cellSize)
	accum := make(map[spatialCellKey]*cellAccum, 128)

	for _, src := range sources {
		pos := src.Mesh.Positions
		idx := src.Mesh.Indices
		if len(pos) == 0 {
			continue
		}
		world := src.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		var triCount int
		if len(idx) > 0 {
			triCount = len(idx) / 3
		} else {
			triCount = len(pos) / 3
		}
		for t := range triCount {
			var i0, i1, i2 uint32
			if len(idx) > 0 {
				i0, i1, i2 = idx[t*3], idx[t*3+1], idx[t*3+2]
			} else {
				i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
			}
			if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
				continue
			}
			wp0 := world.TransformPoint(pos[i0])
			wp1 := world.TransformPoint(pos[i1])
			wp2 := world.TransformPoint(pos[i2])
			if !finite3(wp0) || !finite3(wp1) || !finite3(wp2) {
				return nil, fmt.Errorf("%w: non-finite static depth vertex", ErrInvalidMesh)
			}
			if minCrossSq > 0 {
				crossSq := wp1.Sub(wp0).Cross(wp2.Sub(wp0)).LenSq()
				if crossSq < minCrossSq {
					continue
				}
			}
			cxp := (float64(wp0.X) + float64(wp1.X) + float64(wp2.X)) * (1.0 / 3.0)
			cyp := (float64(wp0.Y) + float64(wp1.Y) + float64(wp2.Y)) * (1.0 / 3.0)
			czp := (float64(wp0.Z) + float64(wp1.Z) + float64(wp2.Z)) * (1.0 / 3.0)
			if checkBounds {
				c3 := math3d.Vec3{X: float32(cxp), Y: float32(cyp), Z: float32(czp)}
				if !opts.WorldBounds.Contains(c3) {
					continue
				}
			}
			fx := math.Floor(cxp * invCell)
			fz := math.Floor(czp * invCell)
			if math.IsNaN(fx) || math.IsInf(fx, 0) || math.IsNaN(fz) || math.IsInf(fz, 0) {
				return nil, fmt.Errorf("%w: static depth centroid out of range", ErrInvalidMesh)
			}
			key := spatialCellKey{
				gx: int64(fx),
				gz: int64(fz),
			}
			acc := accum[key]
			if acc == nil {
				acc = &cellAccum{
					wmin: math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32},
					wmax: math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32},
				}
				accum[key] = acc
			}
			base := uint32(len(acc.positions))
			acc.positions = append(acc.positions, wp0, wp1, wp2)
			acc.indices = append(acc.indices, base, base+1, base+2)
			for _, wp := range [3]math3d.Vec3{wp0, wp1, wp2} {
				if wp.X < acc.wmin.X {
					acc.wmin.X = wp.X
				}
				if wp.Y < acc.wmin.Y {
					acc.wmin.Y = wp.Y
				}
				if wp.Z < acc.wmin.Z {
					acc.wmin.Z = wp.Z
				}
				if wp.X > acc.wmax.X {
					acc.wmax.X = wp.X
				}
				if wp.Y > acc.wmax.Y {
					acc.wmax.Y = wp.Y
				}
				if wp.Z > acc.wmax.Z {
					acc.wmax.Z = wp.Z
				}
			}
		}
	}

	keys := make([]spatialCellKey, 0, len(accum))
	for k := range accum {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareSpatialCellKey)

	grid := &StaticDepthGrid{cells: make([]StaticDepthCell, 0, len(keys))}
	for _, key := range keys {
		acc := accum[key]
		if len(acc.indices) == 0 {
			continue
		}
		gm, err := UploadMesh(cx, dev, Mesh{
			Positions: acc.positions,
			Indices:   acc.indices,
		}, MeshUpload{
			Label:    fmt.Sprintf("%s_%d_%d", labelPrefix, key.gx, key.gz),
			Retained: opts.Retained,
		})
		if err != nil {
			_ = grid.Close()
			return nil, err
		}
		tris := len(acc.indices) / 3
		grid.cells = append(grid.cells, StaticDepthCell{
			Mesh:     gm,
			TriCount: tris,
			WorldMin: acc.wmin,
			WorldMax: acc.wmax,
		})
		grid.triCount += tris
	}
	return grid, nil
}

// Valid reports whether g is open and every uploaded cell mesh is live.
func (g *StaticDepthGrid) Valid() bool {
	if g == nil || g.closed {
		return false
	}
	for i := range g.cells {
		if !g.cells[i].Mesh.Valid() {
			return false
		}
	}
	return true
}

// Close releases every GPU cell mesh owned by g. Calling Close on a nil or already closed grid is safe.
func (g *StaticDepthGrid) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	var firstErr error
	for i := range g.cells {
		if g.cells[i].Mesh != nil {
			if err := g.cells[i].Mesh.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
			g.cells[i].Mesh = nil
		}
	}
	g.cells = nil
	g.triCount = 0
	return firstErr
}

// CellCount returns the number of merged GPU cells in g.
func (g *StaticDepthGrid) CellCount() int {
	if g == nil || g.closed {
		return 0
	}
	return len(g.cells)
}

// TriCount returns the total number of triangles across all cells in g.
func (g *StaticDepthGrid) TriCount() int {
	if g == nil || g.closed {
		return 0
	}
	return g.triCount
}

// ForEachVisible frustum-culls g's cells against viewProj and calls fn for each visible cell.
// Cells for which fn returns true are counted in the returned draws and tris totals.
// When frustumNO is true, [-1, 1] OpenGL clip-Z frustum extraction is used instead of [0, 1].
func (g *StaticDepthGrid) ForEachVisible(viewProj math3d.Mat4, frustumNO bool, fn func(cell StaticDepthCell) bool) (draws, tris int) {
	if g == nil || g.closed || fn == nil || len(g.cells) == 0 {
		return 0, 0
	}
	var frustum math3d.Frustum
	if frustumNO {
		frustum = math3d.FrustumFromMat4NO(viewProj)
	} else {
		frustum = math3d.FrustumFromMat4(viewProj)
	}
	for i := range g.cells {
		c := &g.cells[i]
		if !shadowAABBInFrustum(&frustum, c.WorldMin, c.WorldMax) {
			continue
		}
		if fn(*c) {
			draws++
			tris += c.TriCount
		}
	}
	return draws, tris
}

// StaticShadowSource describes a static mesh instance to bake into a [StaticShadowGrid].
type StaticShadowSource struct {
	Mesh  Mesh
	World math3d.Mat4
}

// StaticShadowGrid holds static shadow-casting geometry pre-merged into world-space XZ cells.
// Each cell is drawn with an identity transform (zero per-frame uniform writes) and tight AABB culling, turning thousands of static shadow draw calls into a handful of depth-only draws per cascade.
type StaticShadowGrid struct {
	depth *StaticDepthGrid
}

// BuildStaticShadowGrid bakes static shadow casters into world-space cells of size cellSize.
// Call [StaticShadowGrid.Close] to release the uploaded cell meshes when the grid is no longer needed.
func BuildStaticShadowGrid(cx *core.Scope, dev *gpu.Device, sources []StaticShadowSource, cellSize float32, retained bool) (*StaticShadowGrid, error) {
	depthSources := make([]StaticDepthSource, len(sources))
	for i, s := range sources {
		depthSources[i] = StaticDepthSource(s)
	}
	depth, err := BuildStaticDepthGrid(cx, dev, depthSources, StaticDepthGridOptions{
		Label:    "render3d.shadow_cell",
		CellSize: cellSize,
		Retained: retained,
	})
	if err != nil {
		return nil, err
	}
	return &StaticShadowGrid{depth: depth}, nil
}

// Valid reports whether g is open and every uploaded shadow cell mesh is live.
func (g *StaticShadowGrid) Valid() bool {
	return g != nil && g.depth.Valid()
}

// Close releases every GPU cell mesh owned by g. Calling Close on a nil or already closed grid is safe.
func (g *StaticShadowGrid) Close() error {
	if g == nil {
		return nil
	}
	return g.depth.Close()
}

// CellCount returns the number of merged GPU shadow cells in g.
func (g *StaticShadowGrid) CellCount() int {
	if g == nil {
		return 0
	}
	return g.depth.CellCount()
}

// DrawCascade culls g's cells against lightViewProj and submits visible cells to csm inside pass.
// Returns the number of draw calls and triangles submitted.
func (g *StaticShadowGrid) DrawCascade(csm *CascadedShadowMap, pass *gpu.RenderPass, lightViewProj math3d.Mat4) (draws, tris int) {
	if g == nil || csm == nil || pass == nil {
		return 0, 0
	}
	ident := math3d.Mat4Identity()
	return g.depth.ForEachVisible(lightViewProj, false, func(c StaticDepthCell) bool {
		return csm.DrawCaster(pass, c.Mesh, ident)
	})
}

// VisibleByScreenRatio reports whether a bounding sphere at center with radius projects large enough
// from eye to be drawn (or is closer than minDist).
func VisibleByScreenRatio(center math3d.Vec3, radius float32, eye math3d.Vec3, minRatio, minDist float32) bool {
	if !finite3(center) || !finite3(eye) || !finite(radius) || !finite(minRatio) || !finite(minDist) {
		return false
	}
	if minRatio <= 0 {
		return true
	}
	if radius < 0 {
		radius = 0
	}
	if minDist < 0 {
		minDist = 0
	}
	maxDist := radius / minRatio
	if maxDist < minDist {
		maxDist = minDist
	}
	return center.Sub(eye).LenSq() <= maxDist*maxDist
}

func shadowAABBInFrustum(f *math3d.Frustum, bmin, bmax math3d.Vec3) bool {
	{
		p := f.Planes[0]
		px, py, pz := bmin.X, bmin.Y, bmin.Z
		if p.Normal.X >= 0 {
			px = bmax.X
		}
		if p.Normal.Y >= 0 {
			py = bmax.Y
		}
		if p.Normal.Z >= 0 {
			pz = bmax.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < 0 {
			return false
		}
	}
	{
		p := f.Planes[1]
		px, py, pz := bmin.X, bmin.Y, bmin.Z
		if p.Normal.X >= 0 {
			px = bmax.X
		}
		if p.Normal.Y >= 0 {
			py = bmax.Y
		}
		if p.Normal.Z >= 0 {
			pz = bmax.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < 0 {
			return false
		}
	}
	{
		p := f.Planes[2]
		px, py, pz := bmin.X, bmin.Y, bmin.Z
		if p.Normal.X >= 0 {
			px = bmax.X
		}
		if p.Normal.Y >= 0 {
			py = bmax.Y
		}
		if p.Normal.Z >= 0 {
			pz = bmax.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < 0 {
			return false
		}
	}
	{
		p := f.Planes[3]
		px, py, pz := bmin.X, bmin.Y, bmin.Z
		if p.Normal.X >= 0 {
			px = bmax.X
		}
		if p.Normal.Y >= 0 {
			py = bmax.Y
		}
		if p.Normal.Z >= 0 {
			pz = bmax.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < 0 {
			return false
		}
	}
	{
		p := f.Planes[4]
		px, py, pz := bmin.X, bmin.Y, bmin.Z
		if p.Normal.X >= 0 {
			px = bmax.X
		}
		if p.Normal.Y >= 0 {
			py = bmax.Y
		}
		if p.Normal.Z >= 0 {
			pz = bmax.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < 0 {
			return false
		}
	}
	{
		p := f.Planes[5]
		px, py, pz := bmin.X, bmin.Y, bmin.Z
		if p.Normal.X >= 0 {
			px = bmax.X
		}
		if p.Normal.Y >= 0 {
			py = bmax.Y
		}
		if p.Normal.Z >= 0 {
			pz = bmax.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < 0 {
			return false
		}
	}
	return true
}

// gatherCustom returns attrs with each attribute gathered from src (see [VertexAttribute.Gather]), leaving out any whose length does not match the vertex count, or nil when none remains. It is a copy of pkg/mesh3d's, which [Mesh.GenerateNormals] uses the same way.
func gatherCustom(attrs map[string]VertexAttribute, vertices int, src []uint32) map[string]VertexAttribute {
	var out map[string]VertexAttribute
	for name, a := range attrs {
		if a.Components < 1 || len(a.Data) != a.Components*vertices {
			continue
		}
		if out == nil {
			out = make(map[string]VertexAttribute, len(attrs))
		}
		out[name] = a.Gather(src)
	}
	return out
}
