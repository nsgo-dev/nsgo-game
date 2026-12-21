package procgen

import (
	"fmt"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// surfaceChunkSize is the world-aligned tile side length used by density/spacing surface sampling so per-cell runs produce identical candidates within shared chunks.
const surfaceChunkSize = 16.0

// validHeightmap reports whether hm has at least 2×2 samples and a positive cell size.
func validHeightmap(hm *world3d.Heightmap) bool {
	return hm != nil && hm.Cols >= 2 && hm.Rows >= 2 && hm.CellSize > 0 && len(hm.Heights) >= hm.Cols*hm.Rows
}

func requireHeightmap(s *PlacementStep, stepIdx int, field string, hm *world3d.Heightmap) error {
	if validHeightmap(hm) {
		return nil
	}
	return loaderr.Errorf(
		loaderr.Join(loaderr.Path("steps", stepIdx), field),
		"pass a valid terrain heightmap in PlacementInput.Heightmap",
		"procgen: placement step %q requires a terrain heightmap but none was given",
		s.ID,
	)
}

// heightmapBoundsXZ returns the world XZ footprint [minX, maxX] × [minZ, maxZ] of hm without FMA.
func heightmapBoundsXZ(hm *world3d.Heightmap) (minX, minZ, maxX, maxZ float64) {
	minX = float64(hm.Origin.X)
	minZ = float64(hm.Origin.Z)
	cs := float64(hm.CellSize)
	maxX = detmath.MulAdd64(float64(hm.Cols-1), cs, minX)
	maxZ = detmath.MulAdd64(float64(hm.Rows-1), cs, minZ)
	return minX, minZ, maxX, maxZ
}

// sampleHeightmap64 evaluates hm's triangulated elevation and unit surface normal at world (x, z) using FMA-safe float64 arithmetic matching world3d.Heightmap's cell triangulation.
func sampleHeightmap64(hm *world3d.Heightmap, x, z float64) (height float64, normal math3d.Vec3, ok bool) {
	if !validHeightmap(hm) {
		return 0, math3d.Vec3{X: 0, Y: 1, Z: 0}, false
	}
	cs := float64(hm.CellSize)
	gx := (x - float64(hm.Origin.X)) / cs
	gz := (z - float64(hm.Origin.Z)) / cs
	maxC := float64(hm.Cols - 1)
	maxR := float64(hm.Rows - 1)
	if gx < 0 || gz < 0 || gx > maxC || gz > maxR {
		return 0, math3d.Vec3{X: 0, Y: 1, Z: 0}, false
	}
	cx := int(math.Floor(gx))
	cz := int(math.Floor(gz))
	if cx >= hm.Cols-1 {
		cx = hm.Cols - 2
	}
	if cz >= hm.Rows-1 {
		cz = hm.Rows - 2
	}
	fx := max(0.0, min(1.0, gx-float64(cx)))
	fz := max(0.0, min(1.0, gz-float64(cz)))

	originY := float64(hm.Origin.Y)
	hs := float64(hm.HeightScale)
	hAt := func(c, r int) float64 {
		return detmath.MulAdd64(float64(hm.Heights[r*hm.Cols+c]), hs, originY)
	}
	h00 := hAt(cx, cz)
	h10 := hAt(cx+1, cz)
	h01 := hAt(cx, cz+1)
	h11 := hAt(cx+1, cz+1)

	invS := 1.0 / cs
	var nx, nz float64
	if fx+fz <= 1.0 {
		w00 := 1.0 - fx - fz
		height = float64(w00*h00) + float64(fx*h10) + float64(fz*h01)
		nx = -(h10 - h00) * invS
		nz = -(h01 - h00) * invS
	} else {
		w10 := 1.0 - fz
		w01 := 1.0 - fx
		w11 := fx + fz - 1.0
		height = float64(w10*h10) + float64(w01*h01) + float64(w11*h11)
		nx = -(h11 - h01) * invS
		nz = -(h11 - h10) * invS
	}
	invLen := 1.0 / math.Sqrt(float64(nx*nx)+1.0+float64(nz*nz))
	normal = math3d.Vec3{
		X: float32(nx * invLen),
		Y: float32(invLen),
		Z: float32(nz * invLen),
	}
	return height, normal, true
}

// blendNormal64 blends upright (0, 1, 0) toward n by align in [0, 1] and normalizes without FMA.
func blendNormal64(n math3d.Vec3, align float64) math3d.Vec3 {
	if align <= 0 {
		return math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	if align >= 1 {
		return n
	}
	bx := float64(n.X) * align
	by := detmath.MulAdd64(float64(n.Y)-1.0, align, 1.0)
	bz := float64(n.Z) * align
	l2 := float64(bx*bx) + float64(by*by) + float64(bz*bz)
	if l2 <= 1e-18 {
		return math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	invLen := 1.0 / math.Sqrt(l2)
	return math3d.Vec3{
		X: float32(bx * invLen),
		Y: float32(by * invLen),
		Z: float32(bz * invLen),
	}
}

// sampleSurface scatters points across hm's XZ footprint (clipped to region when non-nil) using density, spacing or minDistance, then optionally keeps Count of them. Density and spacing draw candidates per world-aligned chunk from baseStream, keyed "cx,cz-k" for the chunk's k-th candidate; minDistance fills a world-anchored poisson tiling clipped to the footprint. Both give a region the points a run over the whole footprint has there.
func sampleSurface(baseStream, stepStream *random.Stream, s *PlacementStep, stepIdx int, hm *world3d.Heightmap, region *rect) ([]placed, error) {
	if err := requireHeightmap(s, stepIdx, "sampler", hm); err != nil {
		return nil, err
	}
	minX, minZ, maxX, maxZ := heightmapBoundsXZ(hm)
	footprint := rect{minX, minZ, maxX, maxZ}
	if region != nil {
		minX = max(minX, region.minX)
		minZ = max(minZ, region.minY)
		maxX = min(maxX, region.maxX)
		maxZ = min(maxZ, region.maxY)
	}
	if minX >= maxX || minZ >= maxZ {
		return nil, nil
	}

	var pts []placed
	if s.MinDistance > 0 {
		pts = newPoissonTiler(baseStream, s.MinDistance, footprint).points(rect{minX, minZ, maxX, maxZ})
	} else {
		effDensity := s.Density
		if effDensity <= 0 && s.Spacing > 0 {
			effDensity = 1.0 / float64(s.Spacing*s.Spacing)
		}
		cx0 := int(math.Floor(minX / surfaceChunkSize))
		cz0 := int(math.Floor(minZ / surfaceChunkSize))
		cx1 := int(math.Floor(math.Nextafter(maxX, math.Inf(-1)) / surfaceChunkSize))
		cz1 := int(math.Floor(math.Nextafter(maxZ, math.Inf(-1)) / surfaceChunkSize))
		for cz := cz0; cz <= cz1; cz++ {
			z0 := float64(cz) * surfaceChunkSize
			z1 := z0 + surfaceChunkSize
			for cx := cx0; cx <= cx1; cx++ {
				x0 := float64(cx) * surfaceChunkSize
				x1 := x0 + surfaceChunkSize
				chunkStream := baseStream.Fork(fmt.Sprintf("%d,%d", cx, cz))
				expected := float64(surfaceChunkSize*surfaceChunkSize) * effDensity
				n := int(math.Floor(expected))
				if chunkStream.Float64() < expected-float64(n) {
					n++
				}
				for k := range n {
					x := detmath.MulAdd64(chunkStream.Float64(), x1-x0, x0)
					z := detmath.MulAdd64(chunkStream.Float64(), z1-z0, z0)
					if x < minX || x >= maxX || z < minZ || z >= maxZ {
						continue
					}
					pt := newPlaced(x, z)
					pt.key = fmt.Sprintf("%d,%d-%d", cx, cz, k)
					pts = append(pts, pt)
				}
			}
		}
	}
	if s.Count > 0 && s.Count < len(pts) {
		random.Shuffle(stepStream, pts)
		pts = pts[:s.Count]
	}
	for j := range pts {
		h, n, ok := sampleHeightmap64(hm, pts[j].x, pts[j].y)
		if ok {
			pts[j].height = h
			pts[j].normal = n
		}
	}
	sortPlaced(pts)
	return pts, nil
}

// sampleFoliageSurface places a surface step with foliageSeed where world3d.Scatter places a foliage layer with that seed, density or spacing, scale range and density map, clipped to cell when non-nil, then optionally keeps Count of them. Each point's rotation and scale come from the candidate.
func sampleFoliageSurface(stepStream *random.Stream, s *PlacementStep, stepIdx int, pin PlacementInput, cell *PlacementCell) ([]placed, error) {
	hm := pin.Heightmap
	if err := requireHeightmap(s, stepIdx, "sampler", hm); err != nil {
		return nil, err
	}
	layer := world3d.FoliageLayer{
		Density: world3d.FoliageLayerDoc{Density: float32(s.Density), Spacing: float32(s.Spacing)}.EffectiveDensity(),
		Seed:    *s.FoliageSeed,
	}
	if len(s.Scale) == 2 {
		layer.MinScale, layer.MaxScale = float32(s.Scale[0]), float32(s.Scale[1])
	}
	if s.DensityMap != "" {
		dm, err := resolveDensityMap(s, stepIdx, pin)
		if err != nil {
			return nil, err
		}
		layer.DensityMap = dm
	}
	var clip math3d.AABB
	if cell != nil {
		clip.Min = math3d.Vec3{X: float32Below(cell.MinX), Z: float32Below(cell.MinY)}
		clip.Max = math3d.Vec3{X: float32Above(cell.MaxX), Z: float32Above(cell.MaxY)}
	}
	var pts []placed
	for _, c := range world3d.FoliageCandidates(hm, layer, clip) {
		x, z := float64(c.X), float64(c.Z)
		if cell != nil && !cell.contains(x, z) {
			continue
		}
		pt := newPlaced(x, z)
		pt.rot = float64(c.Yaw) * (180 / math.Pi)
		pt.scale = float64(c.Scale)
		pts = append(pts, pt)
	}
	if s.Count > 0 && s.Count < len(pts) {
		random.Shuffle(stepStream, pts)
		pts = pts[:s.Count]
	}
	for j := range pts {
		h, n, ok := sampleHeightmap64(hm, pts[j].x, pts[j].y)
		if ok {
			pts[j].height = h
			pts[j].normal = n
		}
	}
	sortPlaced(pts)
	return pts, nil
}

// float32Below returns the largest float32 at or below v.
func float32Below(v float64) float32 {
	f := float32(v)
	if float64(f) > v {
		f = math.Nextafter32(f, float32(math.Inf(-1)))
	}
	return f
}

// float32Above returns the smallest float32 at or above v.
func float32Above(v float64) float32 {
	f := float32(v)
	if float64(f) < v {
		f = math.Nextafter32(f, float32(math.Inf(1)))
	}
	return f
}

// filterSlope keeps points whose terrain surface slope angle in degrees lies within [MinSlope, MaxSlope]. Points outside the heightmap are dropped.
func filterSlope(s *PlacementStep, stepIdx int, hm *world3d.Heightmap, in []placed) ([]placed, error) {
	if err := requireHeightmap(s, stepIdx, "filter", hm); err != nil {
		return nil, err
	}
	var minSlopeDeg, maxSlopeDeg float64 = 0, 90
	if s.MinSlope != nil {
		minSlopeDeg = *s.MinSlope
	}
	if s.MaxSlope != nil {
		maxSlopeDeg = *s.MaxSlope
	}
	// normal.Y == cos(slopeAngle), which decreases monotonically from 1 at 0° to 0 at 90°.
	minNormalY := math.Cos(maxSlopeDeg*(math.Pi/180.0)) - 1e-6
	maxNormalY := math.Cos(minSlopeDeg*(math.Pi/180.0)) + 1e-6
	var out []placed
	for _, pt := range in {
		h, n, ok := sampleHeightmap64(hm, pt.x, pt.y)
		if !ok {
			continue
		}
		ny := float64(n.Y)
		if ny >= minNormalY && ny <= maxNormalY {
			pt.height = h
			pt.normal = n
			out = append(out, pt)
		}
	}
	return out, nil
}

// filterHeight keeps points whose terrain elevation lies within [MinHeight, MaxHeight]. Points outside the heightmap are dropped.
func filterHeight(s *PlacementStep, stepIdx int, hm *world3d.Heightmap, in []placed) ([]placed, error) {
	if err := requireHeightmap(s, stepIdx, "filter", hm); err != nil {
		return nil, err
	}
	var out []placed
	for _, pt := range in {
		h, n, ok := sampleHeightmap64(hm, pt.x, pt.y)
		if !ok {
			continue
		}
		if s.MinHeight != nil && h < *s.MinHeight {
			continue
		}
		if s.MaxHeight != nil && h > *s.MaxHeight {
			continue
		}
		pt.height = h
		pt.normal = n
		out = append(out, pt)
	}
	return out, nil
}

// resolveDensityMap looks up s.DensityMap in pin.DensityMaps, falling back to pin.Heightmap.FoliageDensity.
func resolveDensityMap(s *PlacementStep, stepIdx int, pin PlacementInput) (*world3d.DensityMap, error) {
	at := loaderr.Join(loaderr.Path("steps", stepIdx), "densityMap")
	var dm *world3d.DensityMap
	if pin.DensityMaps != nil {
		dm = pin.DensityMaps[s.DensityMap]
	}
	if dm == nil && pin.Heightmap != nil && pin.Heightmap.FoliageDensity != nil {
		dm = pin.Heightmap.FoliageDensity[s.DensityMap]
	}
	if dm == nil || dm.Width <= 0 || dm.Height <= 0 || len(dm.Data) < dm.Width*dm.Height {
		return nil, loaderr.Errorf(at, "provide the named density map in PlacementInput.DensityMaps or Heightmap.FoliageDensity", "procgen: placement step %q reads densityMap %q, which was not provided or is empty", s.ID, s.DensityMap)
	}
	return dm, nil
}

// sampleDensityMap64 bilinearly samples dm at world/cell (x, y) mapped to [0, 1] over the heightmap XZ footprint (or the placement area when no heightmap is given) without FMA.
func sampleDensityMap64(dm *world3d.DensityMap, pin PlacementInput, x, y float64) float64 {
	var u, v float64
	if validHeightmap(pin.Heightmap) {
		minX, minZ, maxX, maxZ := heightmapBoundsXZ(pin.Heightmap)
		spanX := maxX - minX
		spanZ := maxZ - minZ
		if spanX <= 0 || spanZ <= 0 {
			return 0
		}
		u = (x - minX) / spanX
		v = (y - minZ) / spanZ
	} else if pin.Width > 0 && pin.Height > 0 {
		u = x / float64(pin.Width)
		v = y / float64(pin.Height)
	} else {
		return 0
	}
	if math.IsNaN(u) || math.IsNaN(v) || u < 0 || u > 1 || v < 0 || v > 1 {
		return 0
	}
	fx := u * float64(dm.Width-1)
	fy := v * float64(dm.Height-1)
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := min(x0+1, dm.Width-1)
	y1 := min(y0+1, dm.Height-1)
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	v00 := float64(dm.Data[y0*dm.Width+x0])
	v10 := float64(dm.Data[y0*dm.Width+x1])
	v01 := float64(dm.Data[y1*dm.Width+x0])
	v11 := float64(dm.Data[y1*dm.Width+x1])

	top := detmath.MulAdd64(v10-v00, tx, v00)
	bot := detmath.MulAdd64(v11-v01, tx, v01)
	val := detmath.MulAdd64(bot-top, ty, top)
	return max(0.0, min(1.0, val))
}

// detBezierSeg is one cubic Bezier segment evaluated strictly without FMA so path sampling is bit-identical on amd64 and arm64.
type detBezierSeg struct {
	p0x, p0y float64
	p1x, p1y float64
	p2x, p2y float64
	p3x, p3y float64
	linear   bool
}

func (seg detBezierSeg) eval(u float64) (float64, float64) {
	if seg.linear {
		return detmath.MulAdd64(seg.p3x-seg.p0x, u, seg.p0x), detmath.MulAdd64(seg.p3y-seg.p0y, u, seg.p0y)
	}
	om := 1.0 - u
	om2 := float64(om * om)
	om3 := float64(om2 * om)
	u2 := float64(u * u)
	u3 := float64(u2 * u)
	c1 := float64(3.0 * float64(om2*u))
	c2 := float64(3.0 * float64(om*u2))
	x := float64(om3*seg.p0x) + float64(c1*seg.p1x) + float64(c2*seg.p2x) + float64(u3*seg.p3x)
	y := float64(om3*seg.p0y) + float64(c1*seg.p1y) + float64(c2*seg.p2y) + float64(u3*seg.p3y)
	return x, y
}

func (seg detBezierSeg) deriv(u float64) (float64, float64) {
	if seg.linear {
		return seg.p3x - seg.p0x, seg.p3y - seg.p0y
	}
	om := 1.0 - u
	a := float64(3.0 * float64(om*om))
	b := float64(6.0 * float64(om*u))
	c := float64(3.0 * float64(u*u))
	dx := float64(a*(seg.p1x-seg.p0x)) + float64(b*(seg.p2x-seg.p1x)) + float64(c*(seg.p3x-seg.p2x))
	dy := float64(a*(seg.p1y-seg.p0y)) + float64(b*(seg.p2y-seg.p1y)) + float64(c*(seg.p3y-seg.p2y))
	return dx, dy
}

func (seg detBezierSeg) unitTangent(u float64) (float64, float64) {
	tryNorm := func(dx, dy float64) (float64, float64, bool) {
		l2 := float64(dx*dx) + float64(dy*dy)
		if l2 <= 1e-24 {
			return 0, 0, false
		}
		inv := 1.0 / math.Sqrt(l2)
		return dx * inv, dy * inv, true
	}
	if tx, ty, ok := tryNorm(seg.deriv(u)); ok {
		return tx, ty
	}
	if tx, ty, ok := tryNorm(seg.p3x-seg.p0x, seg.p3y-seg.p0y); ok {
		return tx, ty
	}
	return 1, 0
}

// samplePath places points at regular arc-length Spacing intervals along the BezierPath named by s.Path in paths, shifted laterally by s.Offset along the path's right-hand normal (-ty, tx), each keyed by its sample index along the path. When region is non-nil, only points inside it are kept.
func samplePath(stream *random.Stream, s *PlacementStep, stepIdx int, paths map[string]*tween.BezierPath, region *rect) ([]placed, error) {
	at := loaderr.Join(loaderr.Path("steps", stepIdx), "path")
	if paths == nil {
		return nil, loaderr.Errorf(at, "pass the named BezierPath in PlacementInput.Paths", "procgen: placement step %q samples path %q but no paths were given", s.ID, s.Path)
	}
	bp := paths[s.Path]
	if bp == nil {
		return nil, loaderr.Errorf(at, "name a path present in PlacementInput.Paths", "procgen: placement step %q names path %q, which is not in PlacementInput.Paths", s.ID, s.Path)
	}
	bpts := bp.Points()
	if len(bpts) == 0 {
		return nil, nil
	}
	if len(bpts) == 1 {
		x, y := float64(bpts[0].Pos.X), float64(bpts[0].Pos.Y)
		if region != nil && !region.contains(x, y) {
			return nil, nil
		}
		pt := newPlaced(x, y)
		pt.key = "0"
		return []placed{pt}, nil
	}

	nSeg := len(bpts) - 1
	if bp.Closed() {
		nSeg = len(bpts)
	}
	const subPerSeg = 64
	segs := make([]detBezierSeg, nSeg)
	cum := make([]float64, nSeg*subPerSeg+1)
	totalLen := 0.0
	for i := range nSeg {
		j := i + 1
		if j == len(bpts) {
			j = 0
		}
		a, b := bpts[i], bpts[j]
		p0x, p0y := float64(a.Pos.X), float64(a.Pos.Y)
		p3x, p3y := float64(b.Pos.X), float64(b.Pos.Y)
		seg := detBezierSeg{
			p0x: p0x, p0y: p0y,
			p1x: p0x + float64(a.Out.X), p1y: p0y + float64(a.Out.Y),
			p2x: p3x + float64(b.In.X), p2y: p3y + float64(b.In.Y),
			p3x: p3x, p3y: p3y,
			linear: a.Out.X == 0 && a.Out.Y == 0 && b.In.X == 0 && b.In.Y == 0,
		}
		segs[i] = seg
		prevX, prevY := p0x, p0y
		for k := 1; k <= subPerSeg; k++ {
			u := float64(k) / float64(subPerSeg)
			px, py := seg.eval(u)
			dx := px - prevX
			dy := py - prevY
			totalLen += math.Sqrt(float64(dx*dx) + float64(dy*dy))
			cum[i*subPerSeg+k] = totalLen
			prevX, prevY = px, py
		}
	}
	if totalLen == 0 {
		x, y := segs[0].p0x, segs[0].p0y
		if region != nil && !region.contains(x, y) {
			return nil, nil
		}
		pt := newPlaced(x, y)
		pt.key = "0"
		return []placed{pt}, nil
	}

	evalAtDist := func(dist float64) (x, y float64) {
		if dist <= 0 {
			tx, ty := segs[0].unitTangent(0)
			return detmath.MulAdd64(-ty, s.Offset, segs[0].p0x), detmath.MulAdd64(tx, s.Offset, segs[0].p0y)
		}
		if dist >= totalLen {
			last := segs[len(segs)-1]
			tx, ty := last.unitTangent(1)
			return detmath.MulAdd64(-ty, s.Offset, last.p3x), detmath.MulAdd64(tx, s.Offset, last.p3y)
		}
		// Binary search in cum.
		lo, hi := 0, len(cum)-1
		for lo+1 < hi {
			mid := (lo + hi) >> 1
			if cum[mid] <= dist {
				lo = mid
			} else {
				hi = mid
			}
		}
		segIdx := lo / subPerSeg
		subIdx := lo % subPerSeg
		d0, d1 := cum[lo], cum[hi]
		frac := 0.0
		if d1 > d0 {
			frac = (dist - d0) / (d1 - d0)
		}
		u := (float64(subIdx) + frac) / float64(subPerSeg)
		px, py := segs[segIdx].eval(u)
		tx, ty := segs[segIdx].unitTangent(u)
		// Right-hand normal in 2D is (-ty, tx).
		return detmath.MulAdd64(-ty, s.Offset, px), detmath.MulAdd64(tx, s.Offset, py)
	}

	const maxPathSamples = 1 << 20
	var pts []placed
	limit := totalLen
	if bp.Closed() {
		limit = totalLen - s.Spacing*1e-4
	}
	for k := 0; k < maxPathSamples; k++ {
		d := float64(k) * s.Spacing
		if d > limit+1e-9 {
			break
		}
		if d > totalLen {
			d = totalLen
		}
		x, y := evalAtDist(d)
		if region != nil && !region.contains(x, y) {
			continue
		}
		pt := newPlaced(x, y)
		pt.key = strconv.Itoa(k)
		pts = append(pts, pt)
	}
	if s.Count > 0 && s.Count < len(pts) {
		random.Shuffle(stream, pts)
		pts = pts[:s.Count]
	}
	sortPlaced(pts)
	return pts, nil
}

// Euler3D returns deterministic 3D Euler angles (rotX, rotY, rotZ) in radians in fixed-axis Rz * Ry * Rx order (matching sceneformat.ObjectDoc) for the point's full orientation: a yaw of pt.Rotation degrees about local +Y, then a lean of pt.Tilt degrees about the horizontal axis pt.TiltAxis degrees from +X toward +Z, then the rotation that carries +Y to pt.Normal (when non-zero).
func (pt PlacementPoint) Euler3D() (rotX, rotY, rotZ float32) {
	yaw := float64(pt.Rotation) * (math.Pi / 180.0)
	// Yaw quaternion around +Y: (0, sy, 0, cy).
	sy, cy := math.Sincos(yaw * 0.5)
	q := [4]float64{0, sy, 0, cy}

	if pt.Tilt != 0 {
		// Lean about the horizontal unit axis (cos a, 0, sin a).
		sa, ca := math.Sincos(float64(pt.TiltAxis) * (math.Pi / 180.0))
		st, ct := math.Sincos(float64(pt.Tilt) * (math.Pi / 360.0))
		q = quatMul([4]float64{ca * st, 0, sa * st, ct}, q)
	}

	nx, ny, nz := float64(pt.Normal.X), float64(pt.Normal.Y), float64(pt.Normal.Z)
	l2 := float64(nx*nx) + float64(ny*ny) + float64(nz*nz)
	if l2 > 1e-12 {
		invLen := 1.0 / math.Sqrt(l2)
		nx, ny, nz = nx*invLen, ny*invLen, nz*invLen
		// Shortest-arc quaternion from (0, 1, 0) to (nx, ny, nz): cross((0,1,0), n) = (nz, 0, -nx), dot = ny.
		var ax, az, aw float64
		if ny > 0.999999 {
			aw = 1
		} else if ny < -0.999999 {
			ax = 1
		} else {
			ax = nz
			az = -nx
			aw = 1.0 + ny
			al := math.Sqrt(float64(ax*ax) + float64(az*az) + float64(aw*aw))
			ax, az, aw = ax/al, az/al, aw/al
		}
		q = quatMul([4]float64{ax, 0, az, aw}, q)
	}
	qx, qy, qz, qw := q[0], q[1], q[2], q[3]

	// Extract Rz * Ry * Rx Euler angles matching sceneformat.ObjectDoc.
	sinp := 2.0 * (float64(qw*qy) - float64(qz*qx))
	var rx, ry, rz float64
	if math.Abs(sinp) >= 1.0-1e-12 {
		if sinp > 0 {
			ry = math.Pi / 2
		} else {
			ry = -math.Pi / 2
		}
		rx = math.Atan2(2.0*(float64(qw*qx)-float64(qy*qz)), 1.0-2.0*(float64(qx*qx)+float64(qz*qz)))
		rz = 0
	} else {
		ry = math.Asin(sinp)
		rx = math.Atan2(2.0*(float64(qw*qx)+float64(qy*qz)), 1.0-2.0*(float64(qx*qx)+float64(qy*qy)))
		rz = math.Atan2(2.0*(float64(qw*qz)+float64(qx*qy)), 1.0-2.0*(float64(qy*qy)+float64(qz*qz)))
	}
	return float32(rx), float32(ry), float32(rz)
}

// quatMul returns the Hamilton product a * b of quaternions stored as (x, y, z, w), rounding each product so no multiply-add fuses.
func quatMul(a, b [4]float64) [4]float64 {
	ax, ay, az, aw := a[0], a[1], a[2], a[3]
	bx, by, bz, bw := b[0], b[1], b[2], b[3]
	return [4]float64{
		float64(aw*bx) + float64(ax*bw) + float64(ay*bz) - float64(az*by),
		float64(aw*by) - float64(ax*bz) + float64(ay*bw) + float64(az*bx),
		float64(aw*bz) + float64(ax*by) - float64(ay*bx) + float64(az*bw),
		float64(aw*bw) - float64(ax*bx) - float64(ay*by) - float64(az*bz),
	}
}
