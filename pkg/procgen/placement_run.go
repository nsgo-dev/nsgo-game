package procgen

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// poissonAttempts is how many candidates Bridson's algorithm tries around an active point before retiring it, and shapeAttempts how many darts per requested point a shape step throws before giving up on reaching its count.
const (
	poissonAttempts = 30
	shapeAttempts   = 30
)

// placed is a point while the steps run, in float64 so chained steps do not round through float32.
type placed struct {
	x, y, height, rot, scale, align float64
	tilt, tiltAxis, heightOffset    float64
	normal                          math3d.Vec3
	prefab                          string
	mesh                            string
	tile                            uint32
	// key names the world anchor a seamless sampler sampled the point at, such as "4,8" for a grid cell or "3,-1-7" for a poisson tile's eighth point; it is empty for a point whose sampler is not seamless.
	key string
}

// PlacementInput is what Placement.Points and Placement.PointsForCell run a placement over.
type PlacementInput struct {
	// Width and Height are the size in cells of the area that grid and poisson steps fill, [0, Width) × [0, Height); an area with no cells gives them no points.
	Width, Height int
	// Tilemap is the map whose tile layers tiles steps sample and attribute steps read, with one cell of the placement per tile; required when the placement has either.
	Tilemap *tilemap.Tilemap
	// Heightmap is the 3D terrain surface that surface steps sample, slope and height filters read, and alignToNormal aligns points to; required when the placement has a surface, slope or height step.
	Heightmap *world3d.Heightmap
	// DensityMaps holds named grayscale density maps read by density filters that set densityMap; a density filter falls back to Heightmap.FoliageDensity when not found here.
	DensityMaps map[string]*world3d.DensityMap
	// Paths holds named 2D Bezier paths read by path steps; required when the placement has a path step.
	Paths map[string]*tween.BezierPath
}

// Points runs p's steps over in and returns the points of the steps that spawn (those with a prefab, mesh, tile or a spawn list): the steps' points in step order, and each step's points ordered by Y and then X.
//
// Every step samples from a random.Stream forked from Seed by the step's ID and draws the rest of its randomness from children of that stream forked by purpose (density, noise, transform, tilt, heightOffset, spawn), so the same file and input give the same points on every machine, and adding a transform or a spawn list to a step does not move its points. Grid and poisson steps sample the area, tiles steps their layer, surface steps the heightmap footprint, path steps their BezierPath, and shape steps their shapes wherever they lie. A surface step with foliageSeed draws its points' positions, rotations and scales from world3d.FoliageCandidates seeded by it rather than from its stream.
//
// The area is a window onto an unbounded world: a seamless step (see PointsForCell) whose points come from a grid or poisson sampler returns its points inside the area, but the steps it reads are evaluated far enough beyond it that a distanceTo filter or jitter near the edge sees the same neighbours a PointsForCell run would, so Points over an area returns the same points as PointsForCell over cells that tile it.
//
// Points follows the steps' arithmetic without fused multiply-add, so a file gives bit-identical points on amd64 and arm64.
//
// Points returns Validate's error when p is invalid, which a Placement built in code can be, and an error naming the step's field when a step's required input (tilemap, layer, attribute, heightmap, density map or path) is missing or invalid.
func (p *Placement) Points(in PlacementInput) ([]PlacementPoint, error) {
	return p.run(in, nil)
}

func (p *Placement) run(in PlacementInput, cell *PlacementCell) ([]PlacementPoint, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var cellR rect
	if cell != nil {
		if err := cell.validate(); err != nil {
			return nil, err
		}
		cellR = cellRect(*cell)
	}
	area := rect{0, 0, float64(in.Width), float64(in.Height)}
	plans := planPlacement(p.Steps)
	var out []PlacementPoint
	sets := make(map[string][]placed, len(p.Steps))
	root := random.New(p.Seed)
	hasHM := validHeightmap(in.Heightmap)
	for i := range p.Steps {
		s := &p.Steps[i]
		plan := plans[i]
		// A seamless step draws from the same stream in every run; any other step's PointsForCell run forks its own by the cell, as its points are the cell's alone.
		stepKey := s.ID
		if cell != nil && !plan.seamless {
			stepKey = fmt.Sprintf("%s@%d,%d", s.ID, cell.X, cell.Y)
		}
		base := root.Fork(s.ID)
		stream := root.Fork(stepKey)
		// region is where a sampler samples: nil for its whole domain, the cell grown by the step's margin when the step is seamless, or the cell itself when it is not.
		var region *rect
		if cell != nil {
			r := cellR
			if plan.seamless {
				r = r.grow(plan.margin)
			}
			region = &r
		}
		// window is where a grid or poisson sampler samples: region in a PointsForCell run, the area grown by the step's margin in Points.
		window := area.grow(plan.margin)
		if region != nil {
			window = *region
		} else if in.Width <= 0 || in.Height <= 0 {
			window = rect{}
		}
		var pts []placed
		var err error
		switch {
		case s.Sampler == SamplerGrid:
			if cell == nil && !plan.seamless {
				pts = sampleGrid(stream, s, in.Width, in.Height)
			} else {
				pts = sampleGridRect(stream, s, window)
			}
		case s.Sampler == SamplerPoisson:
			if !window.empty() {
				pts = newPoissonTiler(base, s.MinDistance, everywhere).points(window)
			}
		case s.Sampler == SamplerShape:
			if cell != nil {
				pts = sampleShapesCell(stream, s, *cell)
			} else {
				pts = sampleShapes(stream, s)
			}
		case s.Sampler == SamplerTiles:
			pts, err = sampleTiles(stream, s, i, in.Tilemap, region)
		case s.Sampler == SamplerSurface && s.FoliageSeed != nil:
			pts, err = sampleFoliageSurface(stream, s, i, in, cell)
		case s.Sampler == SamplerSurface:
			pts, err = sampleSurface(base, stream, s, i, in.Heightmap, region)
		case s.Sampler == SamplerPath:
			pts, err = samplePath(stream, s, i, in.Paths, region)
		case s.Filter == FilterDensity:
			pts, err = filterDensity(stream, base, s, i, in, sets[s.Input])
		case s.Filter == FilterDistanceTo:
			pts = filterDistanceTo(s, sets[s.Input], sets[s.To])
		case s.Filter == FilterSubtract:
			pts = slices.DeleteFunc(slices.Clone(sets[s.Input]), func(pt placed) bool { return insideAny(s.Shapes, pt.x, pt.y) })
		case s.Filter == FilterAttribute:
			pts, err = filterAttribute(s, i, in.Tilemap, sets[s.Input])
		case s.Filter == FilterSlope:
			pts, err = filterSlope(s, i, in.Heightmap, sets[s.Input])
		case s.Filter == FilterHeight:
			pts, err = filterHeight(s, i, in.Heightmap, sets[s.Input])
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		if s.Sampler != "" && !plan.seamless {
			for j := range pts {
				pts[j].key = ""
			}
		}
		pts = transform(stream, s, pts, in.Heightmap, hasHM)
		if s.spawns() {
			assignSpawns(stream.Fork("spawn"), s, pts)
			j := 0
			for _, pt := range pts {
				if plan.anchored && ((cell != nil && !cellR.contains(pt.x, pt.y)) || (cell == nil && plan.windowed && !area.contains(pt.x, pt.y))) {
					continue
				}
				var id string
				if plan.seamless {
					id = s.ID + "@" + pt.key
				} else {
					id = fmt.Sprintf("%s-%d", stepKey, j)
				}
				j++
				out = append(out, PlacementPoint{
					X:            float32(pt.x),
					Y:            float32(pt.y),
					Height:       float32(pt.height),
					Rotation:     float32(pt.rot),
					Tilt:         float32(pt.tilt),
					TiltAxis:     float32(pt.tiltAxis),
					HeightOffset: float32(pt.heightOffset),
					Scale:        float32(pt.scale),
					Normal:       pt.normal,
					ID:           id,
					Step:         s.ID,
					Prefab:       pt.prefab,
					Mesh:         pt.mesh,
					Tile:         pt.tile,
				})
			}
		}
		sets[s.ID] = pts
	}
	return out, nil
}

func newPlaced(x, y float64) placed { return placed{x: x, y: y, scale: 1} }

func sortPlaced(pts []placed) {
	slices.SortStableFunc(pts, func(a, b placed) int {
		if c := cmp.Compare(a.y, b.y); c != 0 {
			return c
		}
		return cmp.Compare(a.x, b.x)
	})
}

// sampleGrid places a point at every cell whose coordinates are multiples of the step's spacing, then keeps Count of them chosen with the step's own stream; this order of draws is what the grid sampler has always used, so existing files keep their points.
func sampleGrid(stream *random.Stream, s *PlacementStep, width, height int) []placed {
	if width <= 0 || height <= 0 {
		return nil
	}
	spacing := max(int(s.Spacing), 1)
	var cells [][2]int
	for y := 0; y < height; y += spacing {
		for x := 0; x < width; x += spacing {
			cells = append(cells, [2]int{x, y})
		}
	}
	if s.Count > 0 && s.Count < len(cells) {
		random.Shuffle(stream, cells)
		cells = cells[:s.Count]
	}
	pts := make([]placed, len(cells))
	for i, c := range cells {
		pts[i] = newPlaced(float64(c[0]), float64(c[1]))
	}
	sortPlaced(pts)
	return pts
}

// pointHash buckets points into square cells of side cell, so "is any point within r" looks at a few buckets instead of every point.
type pointHash struct {
	cell    float64
	buckets map[[2]int][]placed
}

func newPointHash(cell float64) *pointHash {
	return &pointHash{cell: cell, buckets: make(map[[2]int][]placed)}
}

func (h *pointHash) key(x, y float64) [2]int {
	return [2]int{int(math.Floor(x / h.cell)), int(math.Floor(y / h.cell))}
}

func (h *pointHash) add(pt placed) {
	k := h.key(pt.x, pt.y)
	h.buckets[k] = append(h.buckets[k], pt)
}

// within reports whether a point lies closer than r to (x, y), or at exactly r when inclusive is set.
func (h *pointHash) within(x, y, r float64, inclusive bool) bool {
	r2 := float64(r * r)
	span := int(math.Ceil(r / h.cell))
	k := h.key(x, y)
	for by := k[1] - span; by <= k[1]+span; by++ {
		for bx := k[0] - span; bx <= k[0]+span; bx++ {
			for _, q := range h.buckets[[2]int{bx, by}] {
				d2 := dist2(q.x, q.y, x, y)
				if d2 < r2 || (inclusive && d2 == r2) {
					return true
				}
			}
		}
	}
	return false
}

func dist2(ax, ay, bx, by float64) float64 {
	dx, dy := ax-bx, ay-by
	return float64(dx*dx) + float64(dy*dy)
}

// sampleShapes throws darts uniformly over the shapes' bounding box and keeps those inside a shape and, with a minDistance, far enough from the points kept so far, until it has Count points or has thrown shapeAttempts darts per point.
func sampleShapes(stream *random.Stream, s *PlacementStep) []placed {
	minX, minY, maxX, maxY := shapesBounds(s.Shapes)
	var grid *pointHash
	if s.MinDistance > 0 {
		grid = newPointHash(s.MinDistance)
	}
	var pts []placed
	for range s.Count * shapeAttempts {
		if len(pts) == s.Count {
			break
		}
		x, y := stream.InRect(minX, minY, maxX-minX, maxY-minY)
		if !insideAny(s.Shapes, x, y) {
			continue
		}
		pt := newPlaced(x, y)
		if grid != nil {
			if grid.within(x, y, s.MinDistance, false) {
				continue
			}
			grid.add(pt)
		}
		pts = append(pts, pt)
	}
	sortPlaced(pts)
	return pts
}

func shapesBounds(shapes []PlacementShape) (minX, minY, maxX, maxY float64) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	grow := func(x0, y0, x1, y1 float64) {
		minX, minY = min(minX, x0), min(minY, y0)
		maxX, maxY = max(maxX, x1), max(maxY, y1)
	}
	for _, sh := range shapes {
		if c := sh.Circle; c != nil {
			grow(c.X-c.Radius, c.Y-c.Radius, c.X+c.Radius, c.Y+c.Radius)
		}
		for _, v := range sh.Polygon {
			grow(v[0], v[1], v[0], v[1])
		}
	}
	return minX, minY, maxX, maxY
}

func insideAny(shapes []PlacementShape, x, y float64) bool {
	for _, sh := range shapes {
		if sh.contains(x, y) {
			return true
		}
	}
	return false
}

// contains reports whether (x, y) is inside the shape: within a circle's radius, edge included, or inside a polygon by the even-odd rule.
func (sh PlacementShape) contains(x, y float64) bool {
	if c := sh.Circle; c != nil {
		return dist2(x, y, c.X, c.Y) <= float64(c.Radius*c.Radius)
	}
	inside := false
	n := len(sh.Polygon)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		xi, yi := sh.Polygon[i][0], sh.Polygon[i][1]
		xj, yj := sh.Polygon[j][0], sh.Polygon[j][1]
		if (yi > y) == (yj > y) {
			continue
		}
		t := float64((y-yi)*(xj-xi)) / (yj - yi)
		if x < xi+t {
			inside = !inside
		}
	}
	return inside
}

// stepLayer returns the index of the tile layer the step at index i of the placement names, with an error naming the step's field when there is no map or no such layer.
func stepLayer(s *PlacementStep, i int, m *tilemap.Tilemap) (int, error) {
	at := loaderr.Join(loaderr.Path("steps", i), "layer")
	if m == nil {
		return 0, loaderr.Errorf(at, "pass the tilemap in PlacementInput.Tilemap", "procgen: placement step %q reads tile layer %q but no tilemap was given", s.ID, s.Layer)
	}
	for li := range m.Layers {
		if m.Layers[li].Name == s.Layer {
			return li, nil
		}
	}
	return 0, loaderr.Errorf(at, "name a tile layer of the tilemap", "procgen: placement step %q names tile layer %q, which the tilemap does not have", s.ID, s.Layer)
}

// sampleTiles places a point at each cell of the step's layer that holds a tile, or one of the step's Tiles when it lists them, at the cell's coordinates as a grid step does, then keeps Count of them chosen with the step's own stream. A layer covers [0, Width) × [0, Height) of its own size, or the map's where its own is unset; a chunked layer's cells start at its StartX and StartY instead, which a Tiled infinite map sets to its first chunk and which may be negative. When region is non-nil, only tile cells inside it are scanned. Each point is keyed by its column and row.
func sampleTiles(stream *random.Stream, s *PlacementStep, i int, m *tilemap.Tilemap, region *rect) ([]placed, error) {
	li, err := stepLayer(s, i, m)
	if err != nil {
		return nil, err
	}
	l := &m.Layers[li]
	w, h := l.Width, l.Height
	if w <= 0 {
		w = m.Width
	}
	if h <= 0 {
		h = m.Height
	}
	if w <= 0 || h <= 0 {
		return nil, loaderr.Errorf(loaderr.Join(loaderr.Path("steps", i), "layer"), "give the tilemap or the layer a width and height", "procgen: placement step %q samples tile layer %q, which has no bounded size", s.ID, s.Layer)
	}
	x0, y0 := 0, 0
	if l.IsChunked() {
		x0, y0 = l.StartX, l.StartY
	}
	x1, y1 := x0+w, y0+h
	if region != nil {
		x0 = max(x0, int(math.Ceil(region.minX)))
		y0 = max(y0, int(math.Ceil(region.minY)))
		x1 = min(x1, int(math.Ceil(region.maxX)))
		y1 = min(y1, int(math.Ceil(region.maxY)))
	}
	var cells [][2]int
	for row := y0; row < y1; row++ {
		for col := x0; col < x1; col++ {
			if region != nil && !region.contains(float64(col), float64(row)) {
				continue
			}
			gid := m.TileAt(li, col, row) & tilemap.TileIDMask
			if gid == 0 || (len(s.Tiles) > 0 && !slices.Contains(s.Tiles, gid)) {
				continue
			}
			cells = append(cells, [2]int{col, row})
		}
	}
	if s.Count > 0 && s.Count < len(cells) {
		random.Shuffle(stream, cells)
		cells = cells[:s.Count]
	}
	pts := make([]placed, len(cells))
	for j, c := range cells {
		pts[j] = newPlaced(float64(c[0]), float64(c[1]))
		pts[j].key = fmt.Sprintf("%d,%d", c[0], c[1])
	}
	sortPlaced(pts)
	return pts, nil
}

// filterAttribute keeps the points of in whose cell, the one whose column and row are the point's coordinates rounded down, holds a tile in the step's layer whose custom data Attribute equals one of the step's Values. A cell that is empty or whose tile has no value for the attribute drops its point.
func filterAttribute(s *PlacementStep, i int, m *tilemap.Tilemap, in []placed) ([]placed, error) {
	li, err := stepLayer(s, i, m)
	if err != nil {
		return nil, err
	}
	if _, ok := m.CustomDataLayer(s.Attribute); !ok {
		return nil, loaderr.Errorf(loaderr.Join(loaderr.Path("steps", i), "attribute"), "name a custom data layer the tilemap's tilesets declare", "procgen: placement step %q compares attribute %q, which no tileset of the tilemap declares", s.ID, s.Attribute)
	}
	var out []placed
	for _, pt := range in {
		v, ok := m.TileDataAt(li, int(math.Floor(pt.x)), int(math.Floor(pt.y)), s.Attribute)
		if ok && slices.ContainsFunc(s.Values, func(want any) bool { return attributeEqual(v, want) }) {
			out = append(out, pt)
		}
	}
	return out, nil
}

// attributeEqual reports whether a tile's custom data value equals a value from a placement file: strings and booleans by equality, and integers and floats by numeric value, since YAML writes 2.0 as 2 and a float custom data layer may hold either.
func attributeEqual(got, want any) bool {
	if g, ok := number(got); ok {
		w, ok := number(want)
		return ok && g == w
	}
	return got == want
}

func number(v any) (float64, bool) {
	switch v := v.(type) {
	case int:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

// filterDensity keeps each point with probability Density, scaled by a named density map when DensityMap is set and by noise mapped to [0, 1] when NoiseFrequency is set. It draws one number per input point, in the input's order for points without a key and from a stream forked by the key for the others. The noise field is seeded from base, the step's stream in Points, so every run of the placement sees the same field.
func filterDensity(stream, base *random.Stream, s *PlacementStep, stepIdx int, pin PlacementInput, in []placed) ([]placed, error) {
	var dm *world3d.DensityMap
	if s.DensityMap != "" {
		var err error
		dm, err = resolveDensityMap(s, stepIdx, pin)
		if err != nil {
			return nil, err
		}
	}
	draws := pointDraws{stream.Fork("density")}
	var noise *random.Noise
	if s.NoiseFrequency > 0 {
		noise = random.NewNoise(base.Fork("noise").Uint64())
	}
	var out []placed
	for _, pt := range in {
		keep := s.Density
		if dm != nil {
			factor := sampleDensityMap64(dm, pin, pt.x, pt.y)
			keep = float64(keep * factor)
		}
		if noise != nil {
			n := noise.Simplex2D(float64(pt.x*s.NoiseFrequency), float64(pt.y*s.NoiseFrequency))
			keep = float64(keep * float64((n+1)*0.5))
		}
		if draws.of(&pt).Float64() < keep {
			out = append(out, pt)
		}
	}
	return out, nil
}

// filterDistanceTo keeps the points of in whose nearest point in to is at least MinDistance away and, with a MaxDistance, at most MaxDistance away. An empty to set keeps every point when only MinDistance is set and none when MaxDistance is set.
func filterDistanceTo(s *PlacementStep, in, to []placed) []placed {
	var near, far *pointHash
	if s.MinDistance > 0 {
		near = newPointHash(s.MinDistance)
	}
	if s.MaxDistance > 0 {
		far = newPointHash(s.MaxDistance)
	}
	for _, q := range to {
		if near != nil {
			near.add(q)
		}
		if far != nil {
			far.add(q)
		}
	}
	var out []placed
	for _, pt := range in {
		if near != nil && near.within(pt.x, pt.y, s.MinDistance, false) {
			continue
		}
		if far != nil && !far.within(pt.x, pt.y, s.MaxDistance, true) {
			continue
		}
		out = append(out, pt)
	}
	return out
}

// transform applies the step's rotation, scale, jitter, tilt, height offset and terrain surface alignment to a copy of its points, and sorts the result again when jitter moved the points. A point without a key draws rotation, scale and jitter in turn from one transform stream shared in point order, and tilt and height offset from streams of their own; a point with a key draws each from a child of those streams forked by its key.
func transform(stream *random.Stream, s *PlacementStep, in []placed, hm *world3d.Heightmap, hasHM bool) []placed {
	if len(s.Rotation) == 0 && len(s.Scale) == 0 && s.Jitter == 0 && s.AlignToNormal == 0 && len(s.Tilt) == 0 && len(s.HeightOffset) == 0 && !hasHM {
		return in
	}
	out := slices.Clone(in)
	moves := len(s.Rotation) == 2 || len(s.Scale) == 2 || s.Jitter > 0
	draws := pointDraws{stream.Fork("transform")}
	var tilts, offsets pointDraws
	if len(s.Tilt) == 2 {
		tilts = pointDraws{stream.Fork("tilt")}
	}
	if len(s.HeightOffset) == 2 {
		offsets = pointDraws{stream.Fork("heightOffset")}
	}
	for i := range out {
		pt := &out[i]
		if moves {
			r := draws.of(pt)
			if len(s.Rotation) == 2 {
				pt.rot = r.Range(s.Rotation[0], s.Rotation[1])
			}
			// A surface step with foliageSeed already drew each point's scale from its scale range.
			if len(s.Scale) == 2 && s.FoliageSeed == nil {
				pt.scale = r.Range(s.Scale[0], s.Scale[1])
			}
			if s.Jitter > 0 {
				dx, dy := r.InCircle(s.Jitter)
				// The explicit conversions keep an inlined InCircle product from fusing with the add.
				pt.x += float64(dx)
				pt.y += float64(dy)
			}
		}
		if len(s.Tilt) == 2 {
			r := tilts.of(pt)
			pt.tilt = r.Range(s.Tilt[0], s.Tilt[1])
			pt.tiltAxis = r.Range(0, 360)
		}
		if len(s.HeightOffset) == 2 {
			pt.heightOffset = offsets.of(pt).Range(s.HeightOffset[0], s.HeightOffset[1])
		}
		if s.AlignToNormal > 0 {
			pt.align = s.AlignToNormal
		}
	}
	if s.Jitter > 0 {
		sortPlaced(out)
	}
	if hasHM {
		for i := range out {
			pt := &out[i]
			h, n, ok := sampleHeightmap64(hm, pt.x, pt.y)
			if ok {
				pt.height = h
				pt.normal = blendNormal64(n, pt.align)
			} else if pt.normal == (math3d.Vec3{}) {
				pt.normal = math3d.Vec3{X: 0, Y: 1, Z: 0}
			}
		}
	}
	return out
}

// assignSpawns sets each point's spawn target: the step's Prefab, Mesh or Tile, or one of its Spawn entries drawn by weight for each point, in order for points without a key and from a stream forked by the key for the others.
func assignSpawns(stream *random.Stream, s *PlacementStep, pts []placed) {
	switch {
	case s.Prefab != "":
		for i := range pts {
			pts[i].prefab = s.Prefab
			pts[i].mesh = ""
			pts[i].tile = 0
		}
		return
	case s.Mesh != "":
		for i := range pts {
			pts[i].prefab = ""
			pts[i].mesh = s.Mesh
			pts[i].tile = 0
		}
		return
	case s.Tile != 0:
		for i := range pts {
			pts[i].prefab = ""
			pts[i].mesh = ""
			pts[i].tile = s.Tile
		}
		return
	}
	weights := make([]float64, len(s.Spawn))
	for i, e := range s.Spawn {
		weights[i] = e.Weight
		if weights[i] == 0 {
			weights[i] = 1
		}
	}
	draws := pointDraws{stream}
	for i := range pts {
		e := s.Spawn[draws.of(&pts[i]).WeightedIndex(weights)]
		pts[i].prefab = e.Prefab
		pts[i].mesh = e.Mesh
		pts[i].tile = e.Tile
	}
}
