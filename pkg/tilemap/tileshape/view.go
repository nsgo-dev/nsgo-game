package tileshape

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// chunkSize is the width and height, in cells, of the blocks a View caches and rebuilds.
const (
	chunkSize  = 16
	chunkShift = 4
	chunkMask  = chunkSize - 1
)

// Compile-time checks that *View implements the optional physics tile grid interfaces.
var (
	_ physics.TileGrid        = (*View)(nil)
	_ physics.TileGridOrigin  = (*View)(nil)
	_ physics.TileGridLayers  = (*View)(nil)
	_ physics.TileGridSurface = (*View)(nil)
)

// Options choose which layers of a map a View reads and how it reports shaped cells.
type Options struct {
	// Layers are indices in Tilemap.Layers of the tile layers that collide. When Layers and LayerNames are both empty, every tile layer collides; a View notices a layer added to or removed from Tilemap.Layers after New on its next call and rebuilds every cell.
	Layers []int
	// LayerNames adds the tile layers with these names, looked up when New is called.
	LayerNames []string
	// ShapedSolid makes a cell whose tiles collide only through shapes that do not fill it report TileSolid (or TileOneWay, for a one-way tile) from TileFlagsAt, for code that knows only whole cells, such as physics.MoveAndSlide and physics.World's queries. By default such a cell reports neither, and collides through Slopes.
	ShapedSolid bool
	// PhysicsLayer selects one named physics layer declared on the map's tilesets (Tileset.PhysicsLayers / Tileset.TilePhysics).
	// When empty, View reads the implicit default collision layer (TileSolid/TileOneWay flags and Tileset.Shapes).
	PhysicsLayer string
}

// Segment is one straight edge of a View's outline, from A to B, with the solid geometry on its right as seen walking from A to B on screen (Y down), so its outward normal is (B.Y-A.Y, A.X-B.X) normalized.
type Segment struct {
	A, B core.Point
}

// Normal returns the unit normal of s pointing out of the solid geometry, or (0, 0) for a segment with no length.
func (s Segment) Normal() core.Point {
	dx, dy := float64(s.B.X-s.A.X), float64(s.B.Y-s.A.Y)
	l := math.Hypot(dx, dy)
	if l == 0 {
		return core.Point{}
	}
	return core.Point{X: core.Points(dy / l), Y: core.Points(-dx / l)}
}

// View is the collision and lighting geometry of a tilemap's chosen layers, in world coordinates that honour the map's Origin. It satisfies physics.TileGrid and physics.TileGridOrigin, so it is passed directly to physics.MoveAndSlide, physics.CharacterBody.Move, platformer.Controller.Step and physics.World.Tiles.
//
// A View is not safe for concurrent use, and the slices it returns are shared with its cache: they stay valid, and must not be modified, until the map changes.
type View struct {
	m            *tilemap.Tilemap
	all          bool
	layers       []int
	selected     map[int]bool
	shapedSolid  bool
	physicsLayer string

	// Cached grid, rebuilt from scratch when the map's size, orientation or layer count changes.
	sparse        bool
	cols, rows    int
	tw, th        float64
	ox, oy        float64 // the map's Origin, where cell (0, 0) starts
	orient        tilemap.Orientation
	staggerAxis   tilemap.StaggerAxis
	staggerIndex  tilemap.StaggerIndex
	hexSide       float32
	cellPoly      []vec
	nlayers       int
	ccols, crows  int
	chunks        []chunk
	sparseChunks  map[tilemap.ChunkCoord]*chunk
	sparseOrder   []tilemap.ChunkCoord
	sparseOrderOK bool
	rev           uint64 // the Tilemap.TileRevision the chunks reflect

	// Cached metadata for physicsLayer (when non-empty).
	colLayer         physics.LayerMask
	colMask          physics.LayerMask
	baseMaterial     tilemap.TileMaterial
	baseMaterialPath string

	// reachC and reachR are how many whole cells, across and down or up, the geometry of a tile placed in a cell can reach past that cell, such as a tile taller than the map's cells.
	reachC, reachR int

	shapes map[tilemap.TileCell]*tileGeom // the geometry of each TileCell's shapes, nil for none

	// Whole-map results, each rebuilt on use after any chunk changes.
	aggOK        aggregates
	outline      []Segment
	slopes       []physics.Slope
	boxes        []physics.Box
	staticShapes []physics.Shape
	occluders    []lights2d.Occluder

	// Scratch space reused by every chunk build.
	rawBuf  []edge
	keys    []keyedEdge
	order   []int32
	cutters [][2]vec
	keep    [][2]float64
	cuts    [][2]float64
}

// aggregates is a set of whole-map results that are up to date.
type aggregates uint8

const (
	aggOutline aggregates = 1 << iota
	aggSlopes
	aggBoxes
	aggStaticShapes
	aggOccluders
)

// New returns a View of m's layers chosen by opts. A View of a nil map, or of a bounded map with non-positive dimensions, has no cells; unbounded maps (Tilemap.Infinite or sparse chunked layers) are backed by a sparse chunk map supporting arbitrary negative and positive coordinates.
//
// A View follows the map through Tilemap.TileRectChangesSince: on its next call after SetTile, SetTileAlt, SetTileCell, FillRect, PutChunk, RemoveChunk, SetCellFlags, ClearCellFlags or SetFlags it rebuilds only the chunks around the cells or loaded/unloaded chunks that changed, or every cell when the change log cannot say which (a SetFlags call or more edits than the log holds).
func New(m *tilemap.Tilemap, opts Options) *View {
	v := &View{m: m, shapedSolid: opts.ShapedSolid, physicsLayer: opts.PhysicsLayer}
	if m == nil {
		return v
	}
	if len(opts.Layers) == 0 && len(opts.LayerNames) == 0 {
		v.all = true
	} else {
		v.selected = make(map[int]bool)
		add := func(i int) {
			if i >= 0 && i < len(m.Layers) && !v.selected[i] {
				v.selected[i] = true
				v.layers = append(v.layers, i)
			}
		}
		for _, i := range opts.Layers {
			add(i)
		}
		for _, name := range opts.LayerNames {
			for i := range m.Layers {
				if m.Layers[i].Name == name {
					add(i)
				}
			}
		}
	}
	return v
}

// NewPhysicsLayers returns one View per physics layer declared on m's tilesets (m.PhysicsLayers()), in declaration order,
// each configured with opts and its PhysicsLayer name. Returns nil when m is nil or declares no physics layers.
func NewPhysicsLayers(m *tilemap.Tilemap, opts Options) []*View {
	if m == nil {
		return nil
	}
	pls := m.PhysicsLayers()
	if len(pls) == 0 {
		return nil
	}
	out := make([]*View, len(pls))
	for i, pl := range pls {
		o := opts
		o.PhysicsLayer = pl.Name
		out[i] = New(m, o)
	}
	return out
}

// Layer returns a sibling View on the same tilemap and tile-layer options for the named physics layer (or "" for the implicit default layer).
func (v *View) Layer(physicsLayer string) *View {
	if v == nil {
		return nil
	}
	opts := Options{
		ShapedSolid:  v.shapedSolid,
		PhysicsLayer: physicsLayer,
	}
	if !v.all {
		opts.Layers = append([]int(nil), v.layers...)
	}
	return New(v.m, opts)
}

// PhysicsLayer returns the named physics layer v reads, or "" for the implicit default collision layer.
func (v *View) PhysicsLayer() string {
	if v == nil {
		return ""
	}
	return v.physicsLayer
}

// TileLayers returns the collision layer and filter mask of v's physics layer, satisfying physics.TileGridLayers.
// For the implicit default layer (or when unset), returns (0, 0) which defaults to physics.LayerAll.
func (v *View) TileLayers() (layer, mask physics.LayerMask) {
	if v == nil || v.physicsLayer == "" || !v.sync() {
		return 0, 0
	}
	return v.colLayer, v.colMask
}

// TileSurfaceAt returns the resolved surface material (friction, restitution, material path) and constant surface velocity
// of cell (col, row) on v's physics layer, satisfying physics.TileGridSurface.
func (v *View) TileSurfaceAt(col, row int) physics.TileSurface {
	if v == nil || v.physicsLayer == "" || !v.sync() {
		return physics.TileSurface{}
	}
	if !v.sparse && (col < 0 || row < 0 || col >= v.cols || row >= v.rows) {
		return physics.TileSurface{}
	}
	ch := v.cellChunk(col, row)
	if ch == nil || len(ch.surfaces) == 0 {
		return physics.TileSurface{}
	}
	return ch.surfaces[(row&chunkMask)*chunkSize+(col&chunkMask)]
}

// Map returns the tilemap v reads.
func (v *View) Map() *tilemap.Tilemap { return v.m }

// TileSize returns the map's tile width and height.
func (v *View) TileSize() (width, height float32) {
	if v.m == nil {
		return 0, 0
	}
	return v.m.TileWidth, v.m.TileHeight
}

// GridOrigin returns the map's Origin, the world position of cell (0, 0), implementing physics.TileGridOrigin so physics places v's cells where the map draws them. Every segment, slope and box v returns is in the same world coordinates.
func (v *View) GridOrigin() (x, y float32) {
	if v.m == nil {
		return 0, 0
	}
	return float32(v.m.Origin.X), float32(v.m.Origin.Y)
}

// GridSize returns the map's size in cells. For sparse/infinite maps, it returns a conservative upper bound
// over currently tracked non-negative chunks (without forcing a buildCells pass, so recently unloaded chunks
// remain included until rebuilt and pruned) and at least the map's Width and Height, while TileFlagsAt,
// TileSurfaceAt, and geometry export methods cover all loaded chunks including negative coordinates.
func (v *View) GridSize() (cols, rows int) {
	if v.m == nil {
		return 0, 0
	}
	if !unbounded(v.m) {
		return v.m.Width, v.m.Height
	}
	if !v.sync() {
		return 0, 0
	}
	cols, rows = max(v.m.Width, 0), max(v.m.Height, 0)
	for coord := range v.sparseChunks {
		if coord.X >= 0 {
			cols = max(cols, (coord.X+1)*chunkSize)
		}
		if coord.Y >= 0 {
			rows = max(rows, (coord.Y+1)*chunkSize)
		}
	}
	return cols, rows
}

// TileFlagsAt returns the collision flags of the cell at (col, row) across v's layers, or 0 out of bounds or unloaded. A cell that collides only through partial shapes reports neither TileSolid nor TileOneWay unless Options.ShapedSolid is set; every other flag bit of its tiles is kept.
func (v *View) TileFlagsAt(col, row int) physics.TileFlags {
	if !v.sync() {
		return 0
	}
	if !v.sparse && (col < 0 || row < 0 || col >= v.cols || row >= v.rows) {
		return 0
	}
	ch := v.cellChunk(col, row)
	if ch == nil {
		return 0
	}
	return ch.flags[(row&chunkMask)*chunkSize+(col&chunkMask)]
}

// Slopes returns the segments physics.CharacterBody walks for every tile shape of the map: the upward-facing and vertical edges of solid shapes, the upward-facing edges of one-way shapes, and every polyline, with edges shared by neighbouring tiles removed and collinear edges merged within each 16 by 16 chunk.
func (v *View) Slopes() []physics.Slope {
	if v.aggregate(aggSlopes) {
		v.slopes = v.slopes[:0]
		v.eachChunk(func(ch *chunk) { v.slopes = append(v.slopes, ch.slopes...) })
		if len(v.slopes) == 0 {
			v.slopes = nil
		}
	}
	return v.slopes
}

// AppendSlopesIn appends to dst the slopes of the chunks that r, grown by one cell, overlaps, and returns the extended slice: a superset of the slopes in r that is cheaper to pass to physics.CharacterBody.Move on a large map than Slopes.
func (v *View) AppendSlopesIn(dst []physics.Slope, r core.Bounds) []physics.Slope {
	c0, r0, c1, r1, ok := v.chunkRange(r)
	if !ok {
		return dst
	}
	v.forEachGeomChunkInRange(c0, r0, c1, r1, func(ch *chunk) {
		dst = append(dst, ch.slopes...)
	})
	return dst
}

// Outline returns the boundary of the solid geometry, whole cells and solid tile shapes together, as segments with the solid side on their right: edges shared by neighbouring solid cells or shapes are removed, and collinear edges are merged within each 16 by 16 chunk. One-way cells and shapes are not part of it.
func (v *View) Outline() []Segment {
	if v.aggregate(aggOutline) {
		v.outline = v.outline[:0]
		v.eachChunk(func(ch *chunk) { v.outline = append(v.outline, ch.outline...) })
		if len(v.outline) == 0 {
			v.outline = nil
		}
	}
	return v.outline
}

// Boxes returns the solid whole cells and axis-aligned rectangular solid tile shapes (such as half tiles), merged across neighbours into maximal rectangles, as static physics boxes; pass each to physics.NewStaticRigidBox for a physics.RigidWorld. For non-rectangular partial shapes such as slopes, rounded corners, and ellipses, use StaticShapes, Outline, or Slopes.
func (v *View) Boxes() []physics.Box {
	if v.aggregate(aggBoxes) {
		v.boxes = v.boxes[:0]
		v.eachChunk(func(ch *chunk) { v.boxes = append(v.boxes, ch.boxes...) })
		v.eachChunk(func(ch *chunk) { v.boxes = append(v.boxes, ch.shapeBoxes...) })
		if len(v.boxes) == 0 {
			v.boxes = nil
		} else {
			v.boxes = mergeRects(v.boxes, 1e-4*max(v.tw, v.th))
		}
	}
	return v.boxes
}

// StaticShapes returns static physics.Shape colliders for every solid whole cell and solid partial tile shape,
// merged across neighbours where possible: maximal physics.Box shapes for solid cells and axis-aligned rectangular
// partial tiles, merged convex physics.Polygon shapes for adjacent convex partial tiles (such as multi-tile slopes
// and bevels), and closed physics.Chain shapes for concave or high-vertex partial shapes (such as ellipses).
// Pass each shape to physics.NewStaticRigidBody or &physics.Body{Shape: s} to collide in RigidWorld or World.
func (v *View) StaticShapes() []physics.Shape {
	if v.aggregate(aggStaticShapes) {
		v.staticShapes = v.staticShapes[:0]
		boxes := v.Boxes()
		for _, b := range boxes {
			v.staticShapes = append(v.staticShapes, physics.BoxShape(b))
		}
		var polys []poly
		v.eachChunk(func(ch *chunk) {
			polys = append(polys, ch.shapePolys...)
		})
		eps := 1e-4 * max(v.tw, v.th)
		for _, p := range mergeConvexPolys(polys, eps) {
			if s, ok := polyToPhysicsShape(p, eps); ok {
				v.staticShapes = append(v.staticShapes, s)
			}
		}
		if len(v.staticShapes) == 0 {
			v.staticShapes = nil
		}
	}
	return v.staticShapes
}

// AppendStaticShapesIn appends to dst the static physics shapes of the chunks that r, grown by one cell and oversized-tile reach, overlaps, merged across those chunks.
func (v *View) AppendStaticShapesIn(dst []physics.Shape, r core.Bounds) []physics.Shape {
	c0, r0, c1, r1, ok := v.chunkRange(r)
	if !ok {
		return dst
	}
	var boxes []physics.Box
	var polys []poly
	v.forEachGeomChunkInRange(c0, r0, c1, r1, func(ch *chunk) {
		boxes = append(boxes, ch.boxes...)
		boxes = append(boxes, ch.shapeBoxes...)
		polys = append(polys, ch.shapePolys...)
	})
	eps := 1e-4 * max(v.tw, v.th)
	for _, b := range mergeRects(boxes, eps) {
		dst = append(dst, physics.BoxShape(b))
	}
	for _, p := range mergeConvexPolys(polys, eps) {
		if s, ok := polyToPhysicsShape(p, eps); ok {
			dst = append(dst, s)
		}
	}
	return dst
}

// StaticRigidBodies returns static *physics.RigidBody colliders for every solid whole cell and solid partial tile shape,
// stamped with v's physics layer Layer and Mask, and with each tile's resolved material (Friction, Restitution) and
// constant surface velocity (SurfaceVX, SurfaceVY, SurfaceAngularVel). Adjacent shapes sharing the same surface
// properties (and zero angular surface velocity) are merged into maximal boxes or convex polygons.
func (v *View) StaticRigidBodies() []*physics.RigidBody {
	if !v.sync() {
		return nil
	}
	v.buildAllGeom()
	layer, mask := v.TileLayers()
	eps := 1e-4 * max(v.tw, v.th)
	makeBody := func(s physics.Shape, surf physics.TileSurface) *physics.RigidBody {
		rb := physics.NewStaticRigidBody(s)
		rb.Layer = layer
		rb.Mask = mask
		if surf.HasFriction {
			rb.Friction = surf.Friction
		} else {
			rb.Friction = physics.DefaultTileFriction
		}
		if surf.HasRestitution {
			rb.Restitution = surf.Restitution
		}
		rb.SurfaceVX = surf.VelocityX
		rb.SurfaceVY = surf.VelocityY
		rb.SurfaceAngularVel = surf.AngularVelocity
		return rb
	}

	// Fast path for the implicit default layer where every tile has zero TileSurface.
	if v.physicsLayer == "" {
		shapes := v.StaticShapes()
		if len(shapes) == 0 {
			return nil
		}
		out := make([]*physics.RigidBody, len(shapes))
		for i, s := range shapes {
			out[i] = makeBody(s, physics.TileSurface{})
		}
		return out
	}

	// Group solid shapes by identical TileSurface (keeping non-zero angular velocity cells unmerged so each turns about its own center).
	type surfGroup struct {
		surf  physics.TileSurface
		boxes []physics.Box
		polys []poly
	}
	var groups []surfGroup
	groupIdx := make(map[physics.TileSurface]int)
	addGroup := func(surf physics.TileSurface) *surfGroup {
		if idx, ok := groupIdx[surf]; ok {
			return &groups[idx]
		}
		groupIdx[surf] = len(groups)
		groups = append(groups, surfGroup{surf: surf})
		return &groups[len(groups)-1]
	}

	var out []*physics.RigidBody
	v.forEachChunkWithCoords(func(cx, cy, w, h int, ch *chunk) {
		for r := range h {
			row := cy*chunkSize + r
			for c := range w {
				col := cx*chunkSize + c
				i := r*chunkSize + c
				var surf physics.TileSurface
				if len(ch.surfaces) > 0 {
					surf = ch.surfaces[i]
				}
				if ch.solid[i] {
					ox, oy := v.cellOrigin(col, row)
					if v.orient == tilemap.OrientationOrthogonal {
						b := physics.Box{X: float32(ox), Y: float32(oy), W: float32(v.tw), H: float32(v.th)}
						if surf.AngularVelocity != 0 {
							out = append(out, makeBody(physics.BoxShape(b), surf))
						} else {
							g := addGroup(surf)
							g.boxes = append(g.boxes, b)
						}
					} else {
						pts := make([]vec, len(v.cellPoly))
						for k, p := range v.cellPoly {
							pts[k] = vec{ox + p.x, oy + p.y}
						}
						if surf.AngularVelocity != 0 {
							if s, ok := polyToPhysicsShape(poly{pts: pts}, eps); ok {
								out = append(out, makeBody(s, surf))
							}
						} else {
							g := addGroup(surf)
							g.polys = append(g.polys, poly{pts: pts})
						}
					}
					continue
				}
				own := ch.placed[ch.start[i]:ch.start[i+1]]
				for _, pl := range own {
					if pl.cls != classSolid {
						continue
					}
					for pi := range pl.g.polys {
						p := &pl.g.polys[pi]
						if p.rect {
							b := rectBox(p.pts, pl.ox, pl.oy)
							if surf.AngularVelocity != 0 {
								out = append(out, makeBody(physics.BoxShape(b), surf))
							} else {
								g := addGroup(surf)
								g.boxes = append(g.boxes, b)
							}
						} else {
							pts := make([]vec, len(p.pts))
							for k, pt := range p.pts {
								pts[k] = vec{pl.ox + pt.x, pl.oy + pt.y}
							}
							if surf.AngularVelocity != 0 {
								if s, ok := polyToPhysicsShape(poly{pts: pts}, eps); ok {
									out = append(out, makeBody(s, surf))
								}
							} else {
								g := addGroup(surf)
								g.polys = append(g.polys, poly{pts: pts})
							}
						}
					}
				}
			}
		}
	})
	for i := range groups {
		g := &groups[i]
		for _, b := range mergeRects(g.boxes, eps) {
			out = append(out, makeBody(physics.BoxShape(b), g.surf))
		}
		for _, p := range mergeConvexPolys(g.polys, eps) {
			if s, ok := polyToPhysicsShape(p, eps); ok {
				out = append(out, makeBody(s, g.surf))
			}
		}
	}
	return out
}

// Occluders returns Outline as lights2d occluders, one per 16 by 16 chunk with solid geometry, which cast the same shadows as a rectangle occluder per solid cell and a polygon occluder per solid shape. Assign the result to lights2d.Scene.Occluders again after the map changes: a change rebuilds only the chunks around it, and the others' segments are reused.
func (v *View) Occluders() []lights2d.Occluder {
	if v.aggregate(aggOccluders) {
		v.occluders = v.occluders[:0]
		v.eachChunk(func(ch *chunk) {
			if len(ch.occ) > 0 {
				v.occluders = append(v.occluders, lights2d.Occluder{Segments: ch.occ})
			}
		})
		if len(v.occluders) == 0 {
			v.occluders = nil
		}
	}
	return v.occluders
}

// Invalidate rebuilds the cells of the rectangle [col, col+w) x [row, row+h), and the geometry around them, on next use. Call it after writing a layer's Data directly; the map's own setters need no call. After editing a tileset's Shapes call InvalidateAll instead, since Invalidate keeps the geometry v has derived from each tile's shapes.
func (v *View) Invalidate(col, row, w, h int) {
	if (v.chunks == nil && v.sparseChunks == nil) || w <= 0 || h <= 0 {
		return
	}
	v.markCellRect(col, row, w, h)
}

// InvalidateAll rebuilds every cell on next use.
//
// Call it after changing a tileset's Shapes, TilePhysics or TileAlternatives, which every cell showing the tile may depend on.
func (v *View) InvalidateAll() {
	v.chunks = nil
	v.sparseChunks = nil
	v.sparseOrder = nil
	v.sparseOrderOK = false
	v.shapes = nil
	v.reachC, v.reachR = 0, 0
	v.aggOK = 0
}

func addClamped(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	if b < 0 && a < math.MinInt-b {
		return math.MinInt
	}
	return a + b
}

func subClamped(a, b int) int {
	if b > 0 && a < math.MinInt+b {
		return math.MinInt
	}
	if b < 0 && a > math.MaxInt+b {
		return math.MaxInt
	}
	return a - b
}

// markCellRect marks the cells of [col, col+w) x [row, row+h) for rebuilding and the geometry of every chunk whose edges can meet them: within one cell, grown by twice the reach of oversized tiles, since an edge depends on its neighbours and a tile's geometry can reach past its cell.
func (v *View) markCellRect(col, row, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	maxC := addClamped(col, w-1)
	maxR := addClamped(row, h-1)
	if !v.sparse {
		c0, r0 := max(col, 0), max(row, 0)
		c1, r1 := min(maxC, v.cols-1), min(maxR, v.rows-1)
		if c0 > c1 || r0 > r1 {
			return
		}
		for cy := r0 >> chunkShift; cy <= r1>>chunkShift; cy++ {
			for cx := c0 >> chunkShift; cx <= c1>>chunkShift; cx++ {
				v.chunks[cy*v.ccols+cx].cellsOK = false
			}
		}
		mc, mr := 1+2*v.reachC, 1+2*v.reachR
		gc0, gr0 := max(subClamped(c0, mc), 0), max(subClamped(r0, mr), 0)
		gc1, gr1 := min(addClamped(c1, mc), v.cols-1), min(addClamped(r1, mr), v.rows-1)
		for cy := gr0 >> chunkShift; cy <= gr1>>chunkShift; cy++ {
			for cx := gc0 >> chunkShift; cx <= gc1>>chunkShift; cx++ {
				v.chunks[cy*v.ccols+cx].geomOK = false
			}
		}
		v.aggOK = 0
		return
	}
	cx0, cx1 := col>>chunkShift, maxC>>chunkShift
	cy0, cy1 := row>>chunkShift, maxR>>chunkShift
	cw := int64(cx1) - int64(cx0) + 1
	ch := int64(cy1) - int64(cy0) + 1
	if cw <= 0 || ch <= 0 {
		return
	}
	if cw > 256 || ch > 256 || cw*ch > 256 {
		v.seedSparseChunks()
		v.aggOK = 0
		return
	}
	for cy := cy0; cy <= cy1; cy++ {
		for cx := cx0; cx <= cx1; cx++ {
			coord := tilemap.ChunkCoord{X: cx, Y: cy}
			if c := v.sparseChunks[coord]; c != nil {
				c.cellsOK = false
				c.geomOK = false
			} else {
				v.sparseChunks[coord] = &chunk{}
				v.sparseOrderOK = false
			}
		}
	}
	mc, mr := 1+2*v.reachC, 1+2*v.reachR
	gcx0 := subClamped(col, mc) >> chunkShift
	gcy0 := subClamped(row, mr) >> chunkShift
	gcx1 := addClamped(maxC, mc) >> chunkShift
	gcy1 := addClamped(maxR, mr) >> chunkShift
	gcw := int64(gcx1) - int64(gcx0) + 1
	gch := int64(gcy1) - int64(gcy0) + 1
	if gcw > 0 && gch > 0 && gcw <= 64 && gch <= 64 && int(gcw*gch) <= len(v.sparseChunks) {
		for cy := gcy0; cy <= gcy1; cy++ {
			for cx := gcx0; cx <= gcx1; cx++ {
				if c := v.sparseChunks[tilemap.ChunkCoord{X: cx, Y: cy}]; c != nil {
					c.geomOK = false
				}
			}
		}
	} else {
		for coord, c := range v.sparseChunks {
			if coord.X >= gcx0 && coord.X <= gcx1 && coord.Y >= gcy0 && coord.Y <= gcy1 {
				c.geomOK = false
			}
		}
	}
	v.aggOK = 0
}

// seedSparseChunks populates v.sparseChunks with every 16x16 view chunk overlapping loaded chunks of v's layers,
// any dense selected layers with data, and (on the default physics layer) any per-cell flag overrides.
func (v *View) seedSparseChunks() {
	m := v.m
	v.sparseChunks = make(map[tilemap.ChunkCoord]*chunk)
	v.sparseOrder = v.sparseOrder[:0]
	v.sparseOrderOK = false
	addRect := func(c0, r0, c1, r1 int) {
		if c0 > c1 || r0 > r1 {
			return
		}
		for cy := r0 >> chunkShift; cy <= r1>>chunkShift; cy++ {
			for cx := c0 >> chunkShift; cx <= c1>>chunkShift; cx++ {
				coord := tilemap.ChunkCoord{X: cx, Y: cy}
				if _, ok := v.sparseChunks[coord]; !ok {
					v.sparseChunks[coord] = &chunk{}
				}
			}
		}
	}
	visitLayer := func(li int) {
		if li < 0 || li >= len(m.Layers) {
			return
		}
		l := &m.Layers[li]
		if l.IsChunked() {
			sz := l.EffectiveChunkSize()
			for _, lc := range l.ChunkCoords() {
				c0, r0 := lc.X*sz, lc.Y*sz
				addRect(c0, r0, c0+sz-1, r0+sz-1)
			}
			return
		}
		if len(l.Data) == 0 {
			return
		}
		lw, lh := l.Width, l.Height
		if lw <= 0 {
			lw = m.Width
		}
		if lh <= 0 {
			lh = m.Height
		}
		if lw > 0 && lh > 0 {
			addRect(0, 0, lw-1, lh-1)
		}
	}
	if v.all {
		for li := range m.Layers {
			visitLayer(li)
		}
	} else {
		for _, li := range v.layers {
			visitLayer(li)
		}
	}
	if v.physicsLayer == "" {
		m.ForEachCellFlags(func(col, row int, _ tilemap.TileFlags) {
			addRect(col, row, col, row)
		})
	}
}

// sync resets the cache when the map's size, tile size, Origin, orientation or layer count has changed, applies the map's tile changes since the last call, and reports whether the map has a valid grid.
func (v *View) sync() bool {
	m := v.m
	if m == nil || !(m.TileWidth > 0) || !(m.TileHeight > 0) || math.IsInf(float64(m.TileWidth), 0) || math.IsInf(float64(m.TileHeight), 0) {
		v.chunks = nil
		v.sparseChunks = nil
		v.sparseOrder = nil
		v.sparseOrderOK = false
		v.cols, v.rows = 0, 0
		return false
	}
	isSparse := unbounded(m)
	if !isSparse && (m.Width <= 0 || m.Height <= 0) {
		v.chunks = nil
		v.sparseChunks = nil
		v.sparseOrder = nil
		v.sparseOrderOK = false
		v.cols, v.rows = 0, 0
		return false
	}
	hasCache := (!isSparse && v.chunks != nil) || (isSparse && v.sparseChunks != nil)
	if hasCache && v.sparse == isSparse && v.cols == m.Width && v.rows == m.Height && v.tw == float64(m.TileWidth) && v.th == float64(m.TileHeight) && v.ox == float64(m.Origin.X) && v.oy == float64(m.Origin.Y) && v.nlayers == len(m.Layers) && v.orient == m.Orientation && v.staggerAxis == m.StaggerAxis && v.staggerIndex == m.StaggerIndex && v.hexSide == m.HexSideLength {
		if m.TileRevision() == v.rev {
			return true
		}
		rev, ok := m.TileRectChangesSince(v.rev, func(col, row, w, h int) { v.markCellRect(col, row, w, h) })
		v.rev = rev
		if !ok {
			if v.sparse {
				v.seedSparseChunks()
			} else {
				for i := range v.chunks {
					v.chunks[i].cellsOK = false
					v.chunks[i].geomOK = false
				}
			}
			v.aggOK = 0
		}
		return true
	}
	v.sparse = isSparse
	v.cols, v.rows = m.Width, m.Height
	v.tw, v.th = float64(m.TileWidth), float64(m.TileHeight)
	v.ox, v.oy = float64(m.Origin.X), float64(m.Origin.Y)
	v.orient = m.Orientation
	v.staggerAxis = m.StaggerAxis
	v.staggerIndex = m.StaggerIndex
	v.hexSide = m.HexSideLength
	v.cellPoly = buildCellPoly(m.Orientation, m.StaggerAxis, v.tw, v.th, float64(m.HexSideLength))
	v.nlayers = len(m.Layers)
	v.rev = m.TileRevision()
	v.colLayer, v.colMask = 0, 0
	v.baseMaterial = tilemap.TileMaterial{}
	v.baseMaterialPath = ""
	if v.physicsLayer != "" {
		if pl, ok := m.PhysicsLayer(v.physicsLayer); ok {
			v.colLayer = pl.Layer
			v.colMask = pl.Mask
			v.baseMaterial = pl.Material
			v.baseMaterialPath = pl.MaterialPath
		}
	}
	if isSparse {
		v.chunks = nil
		v.ccols, v.crows = 0, 0
		v.seedSparseChunks()
	} else {
		v.sparseChunks = nil
		v.sparseOrder = nil
		v.sparseOrderOK = false
		v.ccols = (v.cols + chunkSize - 1) / chunkSize
		v.crows = (v.rows + chunkSize - 1) / chunkSize
		v.chunks = make([]chunk, v.ccols*v.crows)
	}
	v.shapes = nil
	v.reachC, v.reachR = v.reach()
	v.aggOK = 0
	return true
}

// reach returns how many whole cells, across and down or up, the shapes of any tile (or alternative tile) of the map's tilesets reach past the cell the tile is placed in, under every flip, as makeTileGeom places them.
func (v *View) reach() (cols, rows int) {
	cells := func(lo, hi, size float64) int {
		eps := 1e-4 * size
		return max(int(math.Ceil((-lo-eps)/size)), int(math.Ceil((hi-size-eps)/size)), 0)
	}
	scanShapes := func(gid uint32, shapes []tilemap.TileShape) {
		_, th := v.m.TileBox(gid)
		oy := v.th - float64(th)
		for _, s := range shapes {
			for _, p := range s.Points {
				x, y := float64(p.X), oy+float64(p.Y)
				if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
					continue
				}
				cols = max(cols, cells(x, x, v.tw))
				rows = max(rows, cells(y, y, v.th))
			}
		}
	}
	for _, ts := range v.m.Tilesets {
		if ts == nil {
			continue
		}
		if v.physicsLayer != "" {
			for id, byLayer := range ts.TilePhysics {
				tp, ok := byLayer[v.physicsLayer]
				if !ok {
					continue
				}
				gid := max(ts.FirstGID, 1) + id
				if len(tp.Shapes) > 0 {
					for flags := range uint32(8) {
						if flipped, ok := v.m.TilePhysics(gid|flags<<29, v.physicsLayer); ok {
							scanShapes(gid, flipped.Shapes)
						}
					}
				}
				if byAlt, ok := ts.TileAlternatives[id]; ok {
					for altID, alt := range byAlt {
						if len(alt.Shapes) == 0 {
							continue
						}
						for flags := range uint32(8) {
							if flipped, ok := v.m.TileCellPhysics(tilemap.TileCell{GID: gid | flags<<29, Alt: altID}, v.physicsLayer); ok {
								scanShapes(gid, flipped.Shapes)
							}
						}
					}
				}
			}
			continue
		}
		for id, shapes := range ts.Shapes {
			if len(shapes) == 0 {
				continue
			}
			gid := max(ts.FirstGID, 1) + id
			for flags := range uint32(8) {
				scanShapes(gid, v.m.TileShapes(gid|flags<<29)) // the three flip bits, tilemap.FlipMask
			}
		}
		for id, byAlt := range ts.TileAlternatives {
			gid := max(ts.FirstGID, 1) + id
			for altID, alt := range byAlt {
				if len(alt.Shapes) == 0 {
					continue
				}
				for flags := range uint32(8) {
					scanShapes(gid, v.m.TileCellShapes(tilemap.TileCell{GID: gid | flags<<29, Alt: altID}))
				}
			}
		}
	}
	return cols, rows
}

// unbounded reports whether m has no fixed grid: Infinite is set or a tile layer is sparse and chunked, so its cells can lie at negative coordinates or past Width and Height.
func unbounded(m *tilemap.Tilemap) bool {
	if m.Infinite {
		return true
	}
	for i := range m.Layers {
		if m.Layers[i].IsChunked() {
			return true
		}
	}
	return false
}

// chunkRange returns the chunks r, grown by one cell and by the reach of oversized tiles, overlaps.
func (v *View) chunkRange(r core.Bounds) (c0, r0, c1, r1 int, ok bool) {
	if !v.sync() {
		return 0, 0, 0, 0, false
	}
	var minCX, minCY, maxCX, maxCY int
	if v.sparse {
		if len(v.sparseChunks) == 0 {
			return 0, 0, 0, 0, false
		}
		minCX, minCY = math.MaxInt, math.MaxInt
		maxCX, maxCY = math.MinInt, math.MinInt
		for coord := range v.sparseChunks {
			minCX = min(minCX, coord.X)
			minCY = min(minCY, coord.Y)
			maxCX = max(maxCX, coord.X)
			maxCY = max(maxCY, coord.Y)
		}
	}
	if v.orient != tilemap.OrientationOrthogonal {
		if r.Size.Width < 0 || r.Size.Height < 0 {
			return 0, 0, 0, 0, false
		}
		x0, y0 := float64(r.Origin.X), float64(r.Origin.Y)
		x1, y1 := x0+float64(r.Size.Width), y0+float64(r.Size.Height)
		if math.IsNaN(x0+y0+x1+y1) || math.IsInf(x0+y0+x1+y1, 0) {
			return 0, 0, 0, 0, false
		}
		corners := [4]core.Point{
			{X: core.Points(x0), Y: core.Points(y0)},
			{X: core.Points(x1), Y: core.Points(y0)},
			{X: core.Points(x1), Y: core.Points(y1)},
			{X: core.Points(x0), Y: core.Points(y1)},
		}
		minC, minR := math.MaxInt, math.MaxInt
		maxC, maxR := math.MinInt, math.MinInt
		for _, pt := range corners {
			cc, rr := v.m.WorldToTile(pt)
			minC = min(minC, cc)
			maxC = max(maxC, cc)
			minR = min(minR, rr)
			maxR = max(maxR, rr)
		}
		padC, padR := 2+v.reachC, 2+v.reachR
		minC = subClamped(minC, padC)
		maxC = addClamped(maxC, padC)
		minR = subClamped(minR, padR)
		maxR = addClamped(maxR, padR)
		if v.sparse {
			c0, r0 = minC>>chunkShift, minR>>chunkShift
			c1, r1 = maxC>>chunkShift, maxR>>chunkShift
			if c1 < minCX || r1 < minCY || c0 > maxCX || r0 > maxCY {
				return 0, 0, 0, 0, false
			}
			return max(c0, minCX), max(r0, minCY), min(c1, maxCX), min(r1, maxCY), true
		}
		if maxC < 0 || maxR < 0 || minC >= v.cols || minR >= v.rows {
			return 0, 0, 0, 0, false
		}
		minC = max(minC, 0)
		minR = max(minR, 0)
		maxC = min(maxC, v.cols-1)
		maxR = min(maxR, v.rows-1)
		return minC >> chunkShift, minR >> chunkShift, maxC >> chunkShift, maxR >> chunkShift, true
	}
	if r.Size.Width < 0 || r.Size.Height < 0 {
		return 0, 0, 0, 0, false
	}
	gc, gr := float64(1+v.reachC), float64(1+v.reachR)
	rx, ry := float64(r.Origin.X)-v.ox, float64(r.Origin.Y)-v.oy
	x0 := math.Floor(rx/v.tw) - gc
	y0 := math.Floor(ry/v.th) - gr
	x1 := math.Floor((rx+float64(r.Size.Width))/v.tw) + gc
	y1 := math.Floor((ry+float64(r.Size.Height))/v.th) + gr
	if math.IsNaN(x0+y0+x1+y1) || math.IsInf(x0+y0+x1+y1, 0) {
		return 0, 0, 0, 0, false
	}
	if v.sparse {
		loC, loR := float64(minCX*chunkSize), float64(minCY*chunkSize)
		hiC, hiR := float64(maxCX*chunkSize+chunkSize-1), float64(maxCY*chunkSize+chunkSize-1)
		if x1 < loC || y1 < loR || x0 > hiC || y0 > hiR {
			return 0, 0, 0, 0, false
		}
		clamp := func(f, lo, hi float64) int { return int(min(max(f, lo), hi)) }
		return clamp(x0, loC, hiC) >> chunkShift, clamp(y0, loR, hiR) >> chunkShift, clamp(x1, loC, hiC) >> chunkShift, clamp(y1, loR, hiR) >> chunkShift, true
	}
	if x1 < 0 || y1 < 0 || x0 >= float64(v.cols) || y0 >= float64(v.rows) {
		return 0, 0, 0, 0, false
	}
	clamp := func(f float64, n int) int { return int(min(max(f, 0), float64(n-1))) }
	return clamp(x0, v.cols) >> chunkShift, clamp(y0, v.rows) >> chunkShift, clamp(x1, v.cols) >> chunkShift, clamp(y1, v.rows) >> chunkShift, true
}

// sortedSparseCoords returns the keys of v.sparseChunks in deterministic row-major (Y, X) order.
func (v *View) sortedSparseCoords() []tilemap.ChunkCoord {
	if !v.sparseOrderOK {
		v.sparseOrder = v.sparseOrder[:0]
		for coord := range v.sparseChunks {
			v.sparseOrder = append(v.sparseOrder, coord)
		}
		slices.SortFunc(v.sparseOrder, func(a, b tilemap.ChunkCoord) int {
			if c := cmp.Compare(a.Y, b.Y); c != 0 {
				return c
			}
			return cmp.Compare(a.X, b.X)
		})
		v.sparseOrderOK = true
	}
	return v.sparseOrder
}

func (v *View) buildAllGeom() {
	if !v.sparse {
		for cy := range v.crows {
			for cx := range v.ccols {
				v.geomChunk(cx, cy)
			}
		}
		return
	}
	for _, coord := range v.sortedSparseCoords() {
		v.geomChunk(coord.X, coord.Y)
	}
}

func (v *View) forEachGeomChunkInRange(c0, r0, c1, r1 int, fn func(*chunk)) {
	if !v.sparse {
		for cy := r0; cy <= r1; cy++ {
			for cx := c0; cx <= c1; cx++ {
				fn(v.geomChunk(cx, cy))
			}
		}
		return
	}
	if len(v.sparseChunks) == 0 {
		return
	}
	cw := int64(c1) - int64(c0) + 1
	ch := int64(r1) - int64(r0) + 1
	if cw > 0 && ch > 0 && cw <= 64 && ch <= 64 && int(cw*ch) <= len(v.sparseChunks) {
		for cy := r0; cy <= r1; cy++ {
			for cx := c0; cx <= c1; cx++ {
				if c := v.geomChunk(cx, cy); c != nil {
					fn(c)
				}
			}
		}
		return
	}
	for _, coord := range v.sortedSparseCoords() {
		if coord.X >= c0 && coord.X <= c1 && coord.Y >= r0 && coord.Y <= r1 {
			if c := v.geomChunk(coord.X, coord.Y); c != nil {
				fn(c)
			}
		}
	}
}

func (v *View) forEachChunkWithCoords(fn func(cx, cy, w, h int, ch *chunk)) {
	if !v.sparse {
		for cy := range v.crows {
			for cx := range v.ccols {
				w := min(chunkSize, v.cols-cx*chunkSize)
				h := min(chunkSize, v.rows-cy*chunkSize)
				fn(cx, cy, w, h, &v.chunks[cy*v.ccols+cx])
			}
		}
		return
	}
	for _, coord := range v.sortedSparseCoords() {
		if ch := v.sparseChunks[coord]; ch != nil {
			fn(coord.X, coord.Y, chunkSize, chunkSize, ch)
		}
	}
}

// aggregate reports whether the whole-map result kind must be rebuilt, and marks it up to date; it clears every result when the map has no cells.
func (v *View) aggregate(kind aggregates) bool {
	if !v.sync() {
		v.outline, v.slopes, v.boxes, v.staticShapes, v.occluders = nil, nil, nil, nil, nil
		return false
	}
	if v.aggOK&kind != 0 {
		return false
	}
	// Build every chunk first, since a build resets aggOK.
	v.buildAllGeom()
	v.aggOK |= kind
	return true
}

// eachChunk calls fn with every chunk in row-major order; aggregate has built them.
func (v *View) eachChunk(fn func(*chunk)) {
	if !v.sparse {
		for i := range v.chunks {
			fn(&v.chunks[i])
		}
		return
	}
	for _, coord := range v.sortedSparseCoords() {
		if ch := v.sparseChunks[coord]; ch != nil {
			fn(ch)
		}
	}
}
