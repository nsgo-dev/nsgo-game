package navbake3d

import (
	"math"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// SourceID identifies the triangles and off-mesh links one Add call added to a Geometry. IDs start at 1 and are never reused by one Geometry; the zero value is invalid.
type SourceID uint64

// geometrySource records the ranges one Add call appended to the triangle and off-mesh link stores.
type geometrySource struct {
	id        SourceID
	start     int // first triangle index
	end       int // one past the last triangle index
	linkStart int // first off-mesh link index
	linkEnd   int // one past the last off-mesh link index
}

// beginSource starts a named source, or reuses the call's enclosing source when another Add method is already adding. It returns the source ID, the first triangle and link index the call may append, and whether the caller opened the source and must close it with endSource.
func (g *Geometry) beginSource() (id SourceID, triStart, linkStart int, outer bool) {
	if g.sourceDepth > 0 {
		return g.sourceOpen, 0, 0, false
	}
	g.nextSource++
	g.sourceOpen = g.nextSource
	g.sourceDepth = 1
	return g.sourceOpen, len(g.layers), len(g.links), true
}

// endSource closes the source beginSource opened for an outer Add call, recording the triangles and links it appended; a nested Add call's endSource does nothing.
func (g *Geometry) endSource(id SourceID, triStart, linkStart int, outer bool) {
	if !outer || g.sourceDepth == 0 || id != g.sourceOpen {
		return
	}
	g.sourceDepth = 0
	g.sourceOpen = 0
	g.sources = append(g.sources, geometrySource{
		id:        id,
		start:     triStart,
		end:       len(g.layers),
		linkStart: linkStart,
		linkEnd:   len(g.links),
	})
}

// source returns the source with id, or nil.
func (g *Geometry) source(id SourceID) *geometrySource {
	if g == nil || id == 0 {
		return nil
	}
	for i := range g.sources {
		if g.sources[i].id == id {
			return &g.sources[i]
		}
	}
	return nil
}

// Remove removes the triangles and off-mesh links source id added and rebuilds Geometry's spatial index around them. It reports whether id named a source of g; the bake output of the remaining triangles does not change.
//
// Remove takes time proportional to the geometry's triangle count, so a game that changes one object per frame should collect its changes and remove them between frames. The tiles a removed source overlapped need a rebake; ask TilesAffected for them before calling Remove.
func (g *Geometry) Remove(id SourceID) bool {
	if g == nil {
		return false
	}
	si := -1
	for i := range g.sources {
		if g.sources[i].id == id {
			si = i
			break
		}
	}
	if si < 0 {
		return false
	}
	removed := g.sources[si]
	n := removed.end - removed.start
	ln := removed.linkEnd - removed.linkStart

	verts := make([]math3d.Vec3, 0, len(g.verts)-3*n)
	layers := make([]uint32, 0, len(g.layers)-n)
	bounds := make([]math3d.AABB, 0, len(g.triBounds)-n)
	for t := range g.layers {
		if t >= removed.start && t < removed.end {
			continue
		}
		verts = append(verts, g.verts[t*3], g.verts[t*3+1], g.verts[t*3+2])
		layers = append(layers, g.layers[t])
		bounds = append(bounds, g.triBounds[t])
	}
	solids := make([][2]int, 0, len(g.solids))
	for _, r := range g.solids {
		if n > 0 && r[0] < removed.end && removed.start < r[1] {
			continue
		}
		// A solid's end is exclusive, so a range ending exactly at removed.start is adjacent to the removed range, not overlapping it, and keeps that end; a range starting at removed.end moves down by the removed triangle count. Mapping the end with a triangle index would turn the adjacent end into -1 and drop the solid.
		lo, hi := r[0], r[1]
		if lo >= removed.end {
			lo -= n
		}
		if hi >= removed.end {
			hi -= n
		}
		solids = append(solids, [2]int{lo, hi})
	}
	links := make([]OffMeshLink, 0, len(g.links)-ln)
	for i, l := range g.links {
		if i >= removed.linkStart && i < removed.linkEnd {
			continue
		}
		links = append(links, l)
	}
	surviving := make([]geometrySource, 0, len(g.sources)-1)
	for i := range g.sources {
		if i == si {
			continue
		}
		s := g.sources[i]
		if s.start >= removed.end {
			s.start -= n
			s.end -= n
		}
		if s.linkStart >= removed.linkEnd {
			s.linkStart -= ln
			s.linkEnd -= ln
		}
		surviving = append(surviving, s)
	}

	g.verts = verts
	g.layers = layers
	g.triBounds = bounds
	g.solids = solids
	g.links = links
	g.sources = surviving
	g.rebuildIndex()
	return true
}

// Replace removes the triangles and off-mesh links of source id and adds the geometry build adds to g in their place as one new source, returning the new source's ID, or zero when id is not a source of g or build is nil. build may call the Add methods of g; their additions form the replacement source.
//
// Ask TilesAffected for the tiles of id before calling Replace and for the tiles of the returned source after it; the tiles both cover need a rebake.
func (g *Geometry) Replace(id SourceID, build func(*Geometry)) SourceID {
	if g == nil || build == nil || g.source(id) == nil {
		return 0
	}
	if !g.Remove(id) {
		return 0
	}
	newID, triStart, linkStart, outer := g.beginSource()
	if !outer {
		return 0
	}
	defer g.endSource(newID, triStart, linkStart, outer)
	build(g)
	return newID
}

// TilesAffected returns the sorted coordinates of the tiles whose BakeTile bounds, padded by the same erosion border BakeTile uses, the triangles of source id overlap on the layers settings selects. An unknown or removed source affects no tiles, so ask before Remove or Replace. The tile size and origin must be the ones the tiles are baked with.
func (g *Geometry) TilesAffected(id SourceID, settings Settings, agent AgentType, tileSize float32, origin math3d.Vec3) ([]world3d.ChunkCoord, error) {
	if g == nil {
		return nil, nil
	}
	settings, agent, err := tileArgs(settings, agent, tileSize, origin)
	if err != nil {
		return nil, err
	}
	src := g.source(id)
	if src == nil {
		return nil, nil
	}
	cs := float64(settings.CellSize)
	border := (math.Ceil(float64(agent.Radius)/cs) + 3) * cs
	ts := float64(tileSize)
	ox, oz := float64(origin.X), float64(origin.Z)
	seen := make(map[world3d.ChunkCoord]struct{})
	for t := src.start; t < src.end; t++ {
		if g.layers[t]&settings.LayerMask == 0 {
			continue
		}
		b := g.triBounds[t]
		minX := math.Floor((float64(b.Min.X) - border - ox) / ts)
		maxX := math.Floor((float64(b.Max.X) + border - ox) / ts)
		minZ := math.Floor((float64(b.Min.Z) - border - oz) / ts)
		maxZ := math.Floor((float64(b.Max.Z) + border - oz) / ts)
		if !finite64(minX) || !finite64(maxX) || !finite64(minZ) || !finite64(maxZ) {
			continue
		}
		loX, hiX := clampTileCoord(minX), clampTileCoord(maxX)
		loZ, hiZ := clampTileCoord(minZ), clampTileCoord(maxZ)
		// int64 counters so a range ending at the int32 limit cannot wrap around.
		for x := int64(loX); x <= int64(hiX); x++ {
			for z := int64(loZ); z <= int64(hiZ); z++ {
				seen[world3d.ChunkCoord{X: int32(x), Z: int32(z)}] = struct{}{}
			}
		}
	}
	out := make([]world3d.ChunkCoord, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].X != out[j].X {
			return out[i].X < out[j].X
		}
		return out[i].Z < out[j].Z
	})
	return out, nil
}

func finite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// clampTileCoord turns a float tile coordinate into an int32 one, clamping values beyond the coordinate range.
func clampTileCoord(v float64) int32 {
	if v < math.MinInt32 {
		return math.MinInt32
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(v)
}

// rebuildIndex rebuilds the triangle spatial index from the current triangle bounds.
func (g *Geometry) rebuildIndex() {
	g.grid = nil
	g.large = nil
	for t := range g.layers {
		g.indexTriangle(t)
	}
}

// indexTriangle registers triangle t in the XZ grid cells its bounds overlap, or in the large list when it spans too many.
func (g *Geometry) indexTriangle(t int) {
	b := g.triBounds[t]
	lo, hi, n := geometryCellRange(b.Min, b.Max)
	if n > geometryIndexMaxCells {
		g.large = append(g.large, t)
		return
	}
	if g.grid == nil {
		g.grid = make(map[geometryCell][]int)
	}
	for x := lo[0]; x <= hi[0]; x++ {
		for z := lo[1]; z <= hi[1]; z++ {
			k := geometryCell{X: int32(x), Z: int32(z)}
			g.grid[k] = append(g.grid[k], t)
		}
	}
}
